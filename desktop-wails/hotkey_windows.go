//go:build windows

package main

import (
	"log"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmQuit              = 0x0012
	wmHotkey            = 0x0312
	wmHotkeyReconfigure = 0x8001 // WM_APP + 1
	pmNoRemove          = 0x0000
)

var (
	hotkeyUser32           = syscall.NewLazyDLL("user32.dll")
	hotkeyRegisterHotKey   = hotkeyUser32.NewProc("RegisterHotKey")
	hotkeyUnregisterHotKey = hotkeyUser32.NewProc("UnregisterHotKey")
	hotkeyGetMessageW      = hotkeyUser32.NewProc("GetMessageW")
	hotkeyPeekMessageW     = hotkeyUser32.NewProc("PeekMessageW")
	hotkeyPostThreadMsgW   = hotkeyUser32.NewProc("PostThreadMessageW")
	hotkeyKernel32         = syscall.NewLazyDLL("kernel32.dll")
	hotkeyGetCurrentTID    = hotkeyKernel32.NewProc("GetCurrentThreadId")
)

type win32Point struct {
	X int32
	Y int32
}

type win32Msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      win32Point
}

type hotkeySlot struct {
	spec   string
	onFire func()
}

type globalHotkeyManager struct {
	mu       sync.Mutex
	slots    map[uintptr]hotkeySlot
	stopped  bool
	threadID uint32
	ready    chan struct{}
	done     chan struct{}
}

func newGlobalHotkeyManager(initialSpec string, onFire func()) *globalHotkeyManager {
	m := &globalHotkeyManager{
		slots: map[uintptr]hotkeySlot{
			meetingHotkeyID: {
				spec:   strings.TrimSpace(initialSpec),
				onFire: onFire,
			},
		},
		ready: make(chan struct{}),
		done:  make(chan struct{}),
	}
	go m.loop()
	<-m.ready
	return m
}

func (m *globalHotkeyManager) applyAllOnThread(registered map[uintptr]bool) {
	m.mu.Lock()
	snapshot := make(map[uintptr]hotkeySlot, len(m.slots))
	for id, slot := range m.slots {
		snapshot[id] = slot
	}
	m.mu.Unlock()

	for id := range registered {
		_, _, _ = hotkeyUnregisterHotKey.Call(0, id)
		delete(registered, id)
	}
	for id, slot := range snapshot {
		if slot.spec == "" {
			continue
		}
		mods, vk, ok := parseGlobalHotkey(slot.spec)
		if !ok {
			log.Printf("[hotkey] unsupported global hotkey id=%d spec=%q", id, slot.spec)
			continue
		}
		r, _, err := hotkeyRegisterHotKey.Call(0, id, uintptr(mods), uintptr(vk))
		if r == 0 {
			log.Printf("[hotkey] RegisterHotKey(id=%d, %q) failed: %v", id, slot.spec, err)
			continue
		}
		registered[id] = true
	}
}

func (m *globalHotkeyManager) loop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(m.done)

	var msg win32Msg
	// Force Windows to allocate this thread's message queue before accepting PostThreadMessageW.
	_, _, _ = hotkeyPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmNoRemove)
	tid, _, _ := hotkeyGetCurrentTID.Call()

	m.mu.Lock()
	m.threadID = uint32(tid)
	m.mu.Unlock()

	registered := make(map[uintptr]bool)
	m.applyAllOnThread(registered)
	close(m.ready)

	defer func() {
		for id := range registered {
			_, _, _ = hotkeyUnregisterHotKey.Call(0, id)
		}
	}()

	for {
		ret, _, _ := hotkeyGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		// GetMessageW returns 0 on WM_QUIT and -1 (^uintptr(0)) on error.
		if ret == 0 || int32(ret) == -1 {
			return
		}
		switch msg.Message {
		case wmHotkey:
			m.mu.Lock()
			slot, ok := m.slots[msg.WParam]
			m.mu.Unlock()
			if ok && slot.onFire != nil {
				go slot.onFire()
			}
		case wmHotkeyReconfigure:
			m.applyAllOnThread(registered)
		}
	}
}

func (m *globalHotkeyManager) SetBinding(id uintptr, spec string, onFire func()) {
	if m == nil {
		return
	}
	next := strings.TrimSpace(spec)
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	prev := m.slots[id]
	if onFire == nil {
		onFire = prev.onFire
	}
	if prev.spec == next && onFire != nil && prev.onFire != nil {
		m.slots[id] = hotkeySlot{spec: next, onFire: onFire}
		m.mu.Unlock()
		return
	}
	m.slots[id] = hotkeySlot{spec: next, onFire: onFire}
	tid := m.threadID
	m.mu.Unlock()
	if tid != 0 {
		_, _, _ = hotkeyPostThreadMsgW.Call(uintptr(tid), wmHotkeyReconfigure, 0, 0)
	}
}

func (m *globalHotkeyManager) SetSpec(spec string) {
	m.SetBinding(meetingHotkeyID, spec, nil)
}

func (m *globalHotkeyManager) Stop() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return
	}
	m.stopped = true
	tid := m.threadID
	m.mu.Unlock()
	if tid != 0 {
		_, _, _ = hotkeyPostThreadMsgW.Call(uintptr(tid), wmQuit, 0, 0)
		<-m.done
	}
}
