//go:build windows

package desktopcontrol

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	escUser32DLL           = windows.NewLazySystemDLL("user32.dll")
	escKernel32DLL         = windows.NewLazySystemDLL("kernel32.dll")
	procGetAsyncKeyState   = escUser32DLL.NewProc("GetAsyncKeyState")
	procMouseEvent         = escUser32DLL.NewProc("mouse_event")
	procKeybdEvent         = escUser32DLL.NewProc("keybd_event")
	procSetWindowsHookExW  = escUser32DLL.NewProc("SetWindowsHookExW")
	procUnhookWindowsHook  = escUser32DLL.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx     = escUser32DLL.NewProc("CallNextHookEx")
	procGetMessageW        = escUser32DLL.NewProc("GetMessageW")
	procPostThreadMessageW = escUser32DLL.NewProc("PostThreadMessageW")
	procGetCurrentThreadID = escKernel32DLL.NewProc("GetCurrentThreadId")
)

const (
	vkLButton  = 0x01
	vkRButton  = 0x02
	vkMButton  = 0x04
	vkShift    = 0x10
	vkControl  = 0x11
	vkMenu     = 0x12
	vkEscape   = 0x1B
	vkLWin     = 0x5B
	vkRWin     = 0x5C
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5

	mouseEventLeftUp   = 0x0004
	mouseEventRightUp  = 0x0010
	mouseEventMiddleUp = 0x0040
	keyEventKeyUp      = 0x0002

	whKeyboardLL = 13
	whMouseLL    = 14

	wmQuit        = 0x0012
	wmKeyDown     = 0x0100
	wmSysKeyDown  = 0x0104
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmRButtonDown = 0x0204
	wmMButtonDown = 0x0207
	wmMouseWheel  = 0x020A
	wmMouseHWheel = 0x020E

	llkhfInjected        = 0x00000010
	llkhfLowerILInjected = 0x00000002
	llmhfInjected        = 0x00000001
	llmhfLowerILInjected = 0x00000002
)

type winPoint struct {
	X int32
	Y int32
}

type kbdLLHookStruct struct {
	VKCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type msLLHookStruct struct {
	Pt          winPoint
	MouseData   uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

func hostEscMonitorSupported() bool { return true }

// sampleHostEscapeKey queries the physical Escape key state globally across all Windows
// foreground windows without installing any low-level keyboard hook.
func sampleHostEscapeKey() (down bool, pressedSinceLast bool) {
	if err := procGetAsyncKeyState.Find(); err != nil {
		return false, false
	}
	r1, _, _ := procGetAsyncKeyState.Call(uintptr(vkEscape))
	state := uint16(r1)
	return (state & 0x8000) != 0, (state & 0x0001) != 0
}

func isVirtualKeyDown(vk uintptr) bool {
	if err := procGetAsyncKeyState.Find(); err != nil {
		return false
	}
	r1, _, _ := procGetAsyncKeyState.Call(vk)
	return (uint16(r1) & 0x8000) != 0
}

// releaseHostInputAfterAbort ensures mouse buttons or modifier keys (including left/right
// variants and Win keys) are never left logically stuck down when a mid-drag / mid-hotkey
// desktop driver subprocess is killed or interrupted by user takeover.
func releaseHostInputAfterAbort() {
	if procMouseEvent.Find() == nil {
		if isVirtualKeyDown(vkLButton) {
			_, _, _ = procMouseEvent.Call(mouseEventLeftUp, 0, 0, 0, 0)
		}
		if isVirtualKeyDown(vkRButton) {
			_, _, _ = procMouseEvent.Call(mouseEventRightUp, 0, 0, 0, 0)
		}
		if isVirtualKeyDown(vkMButton) {
			_, _, _ = procMouseEvent.Call(mouseEventMiddleUp, 0, 0, 0, 0)
		}
	}
	if procKeybdEvent.Find() == nil {
		for _, vk := range []uintptr{
			vkLControl, vkRControl, vkControl,
			vkLShift, vkRShift, vkShift,
			vkLMenu, vkRMenu, vkMenu,
			vkLWin, vkRWin,
		} {
			if isVirtualKeyDown(vk) {
				_, _, _ = procKeybdEvent.Call(vk, 0, keyEventKeyUp, 0)
			}
		}
	}
}

// Global callback slots for Windows low-level hooks (Go syscall.NewCallback requires package-level
// functions with bounded count, so we create them once and route to the active handler safely).
var (
	takeoverHookMu      sync.RWMutex
	takeoverHookHandler func(kind string, x, y int32)
	takeoverOnce        sync.Once
	kbdHookProcPtr      uintptr
	mouseHookProcPtr    uintptr
)

func initTakeoverHookCallbacks() {
	takeoverOnce.Do(func() {
		kbdHookProcPtr = syscall.NewCallback(func(code int, wParam uintptr, lParam uintptr) uintptr {
			if code >= 0 && lParam != 0 {
				if wParam == wmKeyDown || wParam == wmSysKeyDown {
					kb := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
					// Ignore synthetic input from cua-driver / Windows-MCP / any SendInput caller.
					if (kb.Flags & (llkhfInjected | llkhfLowerILInjected)) == 0 {
						if kb.VKCode != vkEscape {
							takeoverHookMu.RLock()
							fn := takeoverHookHandler
							takeoverHookMu.RUnlock()
							if fn != nil {
								fn("keyboard", 0, 0)
							}
						}
					}
				}
			}
			ret, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
			return ret
		})

		mouseHookProcPtr = syscall.NewCallback(func(code int, wParam uintptr, lParam uintptr) uintptr {
			if code >= 0 && lParam != 0 {
				ms := (*msLLHookStruct)(unsafe.Pointer(lParam))
				// Ignore synthetic cursor moves/clicks from desktop drivers.
				if (ms.Flags & (llmhfInjected | llmhfLowerILInjected)) == 0 {
					var kind string
					switch wParam {
					case wmMouseMove:
						kind = "mouse_move"
					case wmLButtonDown, wmRButtonDown, wmMButtonDown:
						kind = "mouse_button"
					case wmMouseWheel, wmMouseHWheel:
						kind = "mouse_wheel"
					}
					if kind != "" {
						takeoverHookMu.RLock()
						fn := takeoverHookHandler
						takeoverHookMu.RUnlock()
						if fn != nil {
							fn(kind, ms.Pt.X, ms.Pt.Y)
						}
					}
				}
			}
			ret, _, _ := procCallNextHookEx.Call(0, uintptr(code), wParam, lParam)
			return ret
		})
	})
}

// startHostTakeoverHook installs read-only WH_KEYBOARD_LL and WH_MOUSE_LL hooks on a dedicated
// Win32 message-pump thread to detect physical user mouse/keyboard input while ignoring all
// injected driver input (LLKHF_INJECTED / LLMHF_INJECTED). Never swallows events.
func startHostTakeoverHook(onInput func(kind string, x, y int32)) (func(), bool) {
	if onInput == nil {
		return func() {}, false
	}
	if procSetWindowsHookExW.Find() != nil || procGetMessageW.Find() != nil || procGetCurrentThreadID.Find() != nil {
		return func() {}, false
	}
	initTakeoverHookCallbacks()

	takeoverHookMu.Lock()
	takeoverHookHandler = onInput
	takeoverHookMu.Unlock()

	ready := make(chan struct {
		tid uintptr
		ok  bool
	}, 1)
	done := make(chan struct{})

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		tid, _, _ := procGetCurrentThreadID.Call()
		hKbd, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, kbdHookProcPtr, 0, 0)
		hMouse, _, _ := procSetWindowsHookExW.Call(whMouseLL, mouseHookProcPtr, 0, 0)
		if hKbd == 0 && hMouse == 0 {
			ready <- struct {
				tid uintptr
				ok  bool
			}{tid: tid, ok: false}
			return
		}
		defer func() {
			if hKbd != 0 {
				_, _, _ = procUnhookWindowsHook.Call(hKbd)
			}
			if hMouse != 0 {
				_, _, _ = procUnhookWindowsHook.Call(hMouse)
			}
		}()

		ready <- struct {
			tid uintptr
			ok  bool
		}{tid: tid, ok: true}

		var msg winMsg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(ret) <= 0 {
				return
			}
		}
	}()

	st := <-ready
	if !st.ok {
		takeoverHookMu.Lock()
		takeoverHookHandler = nil
		takeoverHookMu.Unlock()
		return func() {}, false
	}

	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			takeoverHookMu.Lock()
			takeoverHookHandler = nil
			takeoverHookMu.Unlock()
			if st.tid != 0 && procPostThreadMessageW.Find() == nil {
				_, _, _ = procPostThreadMessageW.Call(st.tid, wmQuit, 0, 0)
			}
			<-done
		})
	}, true
}
