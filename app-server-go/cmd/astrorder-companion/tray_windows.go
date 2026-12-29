//go:build windows

package main

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmAppRefresh  = wmApp + 2
	wmAppOpenUI   = wmApp + 3
	wmAppQuit     = wmApp + 4
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100

	dibRGBColors = 0
	biRGB        = 0

	menuIDOpenSetup   = 1001
	menuIDOpenServer  = 1002
	menuIDAutostart   = 1003
	menuIDReconnect   = 1004
	menuIDQuit        = 1005
	trayClassName     = "AstrorderCompanionTrayWindow"
	singleMutexName   = "Local\\AstrorderAudioCompanionSingleInstance"
	errorAlreadyExist = syscall.Errno(183)
)

var (
	modUser32               = windows.NewLazySystemDLL("user32.dll")
	modKernel32             = windows.NewLazySystemDLL("kernel32.dll")
	modGdi32                = windows.NewLazySystemDLL("gdi32.dll")
	modShell32              = windows.NewLazySystemDLL("shell32.dll")
	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procTranslateMessage    = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	procPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	procDestroyWindow       = modUser32.NewProc("DestroyWindow")
	procFindWindowW         = modUser32.NewProc("FindWindowW")
	procRegisterWindowMsgW  = modUser32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu     = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = modUser32.NewProc("AppendMenuW")
	procDestroyMenu         = modUser32.NewProc("DestroyMenu")
	procTrackPopupMenuEx    = modUser32.NewProc("TrackPopupMenuEx")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procCreateIconIndirect  = modUser32.NewProc("CreateIconIndirect")
	procDestroyIcon         = modUser32.NewProc("DestroyIcon")
	procGetModuleHandleW    = modKernel32.NewProc("GetModuleHandleW")
	procCreateDIBSection    = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap        = modGdi32.NewProc("CreateBitmap")
	procDeleteObject        = modGdi32.NewProc("DeleteObject")
	procShellNotifyIconW    = modShell32.NewProc("Shell_NotifyIconW")
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type point struct {
	X int32
	Y int32
}

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UTimeout         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

func checkSingleInstanceOrSignalExisting() (release func(), alreadyRunning bool) {
	namePtr, _ := syscall.UTF16PtrFromString(singleMutexName)
	h, err := windows.CreateMutex(nil, false, namePtr)
	if errorsIsAlreadyExists(err) {
		if h != 0 {
			_ = windows.CloseHandle(h)
		}
		clsPtr, _ := syscall.UTF16PtrFromString(trayClassName)
		existing, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(clsPtr)), 0)
		if existing != 0 {
			procPostMessageW.Call(existing, wmAppOpenUI, 0, 0)
		}
		return func() {}, true
	}
	if err != nil || h == 0 {
		return func() {}, false
	}
	return func() { _ = windows.CloseHandle(h) }, false
}

func errorsIsAlreadyExists(err error) bool {
	return err == errorAlreadyExist || err == windows.ERROR_ALREADY_EXISTS
}

type trayController struct {
	agent     *CompanionAgent
	setupURL  string
	mu        sync.Mutex
	hwnd      uintptr
	closed    bool
	taskbarWM uint32

	iconOffline   uintptr
	iconConnected uintptr
	iconCapturing uintptr
}

var (
	globalTrayMu sync.Mutex
	globalTray   *trayController
)

func runTrayLoop(agent *CompanionAgent, setupURL string, onReady func(quitFn func(), refreshFn func())) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	tc := &trayController{
		agent:         agent,
		setupURL:      setupURL,
		iconOffline:   createBadgeIcon([4]byte{0x64, 0x74, 0x8b, 0xff}, [4]byte{0x94, 0xa3, 0xb8, 0xff}),
		iconConnected: createBadgeIcon([4]byte{0x2b, 0x4c, 0xcb, 0xff}, [4]byte{0x10, 0xb9, 0x81, 0xff}),
		iconCapturing: createBadgeIcon([4]byte{0xd9, 0x30, 0x25, 0xff}, [4]byte{0xff, 0xd4, 0x3b, 0xff}),
	}
	defer func() {
		if tc.iconOffline != 0 {
			procDestroyIcon.Call(tc.iconOffline)
		}
		if tc.iconConnected != 0 {
			procDestroyIcon.Call(tc.iconConnected)
		}
		if tc.iconCapturing != 0 {
			procDestroyIcon.Call(tc.iconCapturing)
		}
	}()

	taskbarStr, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	tbMsg, _, _ := procRegisterWindowMsgW.Call(uintptr(unsafe.Pointer(taskbarStr)))
	tc.taskbarWM = uint32(tbMsg)

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsPtr, _ := syscall.UTF16PtrFromString(trayClassName)
	wndProc := syscall.NewCallback(trayWndProc)

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   wndProc,
		HInstance:     hInst,
		LpszClassName: clsPtr,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	globalTrayMu.Lock()
	globalTray = tc
	globalTrayMu.Unlock()
	defer func() {
		globalTrayMu.Lock()
		if globalTray == tc {
			globalTray = nil
		}
		globalTrayMu.Unlock()
	}()

	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsPtr)),
		uintptr(unsafe.Pointer(clsPtr)),
		0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW failed: %v", err)
	}
	tc.mu.Lock()
	tc.hwnd = hwnd
	tc.mu.Unlock()

	tc.syncTrayIcon(nimAdd)
	defer tc.removeTrayIcon()

	quitFn := func() {
		tc.mu.Lock()
		h := tc.hwnd
		closed := tc.closed
		tc.mu.Unlock()
		if h != 0 && !closed {
			procPostMessageW.Call(h, wmAppQuit, 0, 0)
		}
	}
	refreshFn := func() {
		tc.mu.Lock()
		h := tc.hwnd
		closed := tc.closed
		tc.mu.Unlock()
		if h != 0 && !closed {
			procPostMessageW.Call(h, wmAppRefresh, 0, 0)
		}
	}
	if onReady != nil {
		onReady(quitFn, refreshFn)
	}

	var m msg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	tc.mu.Lock()
	tc.closed = true
	tc.mu.Unlock()
	return nil
}

func trayWndProc(hwnd uintptr, uMsg uint32, wParam, lParam uintptr) uintptr {
	globalTrayMu.Lock()
	tc := globalTray
	globalTrayMu.Unlock()
	if tc == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
		return r
	}

	if tc.taskbarWM != 0 && uMsg == tc.taskbarWM {
		tc.syncTrayIcon(nimAdd)
		return 0
	}

	switch uMsg {
	case wmAppRefresh:
		tc.syncTrayIcon(nimModify)
		return 0
	case wmAppOpenUI:
		_ = openBrowserURL(tc.setupURL)
		return 0
	case wmAppQuit:
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	case wmTrayIcon:
		switch uint32(lParam & 0xffff) {
		case wmLButtonDbl:
			_ = openBrowserURL(tc.setupURL)
		case wmRButtonUp, wmContextMenu:
			tc.showContextMenu(hwnd)
		}
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(uMsg), wParam, lParam)
	return r
}

func (tc *trayController) syncTrayIcon(action uintptr) {
	snap := tc.agent.Snapshot()
	icon := tc.iconOffline
	tip := "星序音频伴侣 · 未连接"
	switch snap.State {
	case StateCapturing:
		icon = tc.iconCapturing
		modeText := "麦克风"
		if snap.CaptureMode == "dual" {
			modeText = "双轨"
		} else if snap.CaptureMode == "system" {
			modeText = "系统声音"
		}
		tip = fmt.Sprintf("星序音频伴侣 · 采音中（%s）", modeText)
	case StateConnected:
		icon = tc.iconConnected
		tip = fmt.Sprintf("星序音频伴侣 · 已连接（%s）", snap.DeviceName)
	case StateConnecting:
		icon = tc.iconOffline
		tip = "星序音频伴侣 · 连接中..."
	case StateUnconfigured:
		icon = tc.iconOffline
		tip = "星序音频伴侣 · 双击完成配对"
	}

	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = tc.hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTrayIcon
	nid.HIcon = icon
	copyUTF16(nid.SzTip[:], tip)
	procShellNotifyIconW.Call(action, uintptr(unsafe.Pointer(&nid)))
}

func (tc *trayController) removeTrayIcon() {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = tc.hwnd
	nid.UID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (tc *trayController) showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	snap := tc.agent.Snapshot()
	statusLine := "○ 未连接 · " + snap.DeviceName
	switch snap.State {
	case StateCapturing:
		statusLine = "● 采音中 · " + snap.DeviceName
	case StateConnected:
		statusLine = "● 已连接 · " + snap.DeviceName
	case StateConnecting:
		statusLine = "◌ 正在连接..."
	case StateUnconfigured:
		statusLine = "○ 尚未配置连接"
	}

	appendMenuString(menu, mfString|mfGrayed, 0, statusLine)
	appendMenuString(menu, mfSeparator, 0, "")
	appendMenuString(menu, mfString, menuIDOpenSetup, "配置与状态面板...")
	openServerFlags := uintptr(mfString)
	if snap.ServerURL == "" {
		openServerFlags |= mfGrayed
	}
	appendMenuString(menu, openServerFlags, menuIDOpenServer, "打开星序工作台")
	autoFlags := uintptr(mfString)
	if snap.AutostartEnabled {
		autoFlags |= mfChecked
	}
	appendMenuString(menu, autoFlags, menuIDAutostart, "开机自动启动")
	appendMenuString(menu, mfString, menuIDReconnect, "立即重连")
	appendMenuString(menu, mfSeparator, 0, "")
	appendMenuString(menu, mfString, menuIDQuit, "退出星序音频伴侣")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	cmd, _, _ := procTrackPopupMenuEx.Call(
		menu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd,
		uintptr(pt.X),
		uintptr(pt.Y),
		hwnd,
		0,
	)
	procPostMessageW.Call(hwnd, 0, 0, 0)

	switch cmd {
	case menuIDOpenSetup:
		_ = openBrowserURL(tc.setupURL)
	case menuIDOpenServer:
		if snap.ServerURL != "" {
			_ = openBrowserURL(snap.ServerURL)
		}
	case menuIDAutostart:
		_ = setAutostartEnabled(!snap.AutostartEnabled)
		tc.syncTrayIcon(nimModify)
	case menuIDReconnect:
		tc.agent.TriggerReconnect()
	case menuIDQuit:
		procDestroyWindow.Call(hwnd)
	}
}

func appendMenuString(menu, flags, id uintptr, label string) {
	if flags&mfSeparator != 0 {
		procAppendMenuW.Call(menu, mfSeparator, 0, 0)
		return
	}
	ptr, _ := syscall.UTF16PtrFromString(label)
	procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func copyUTF16(dst []uint16, s string) {
	u, err := syscall.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

// createBadgeIcon synthesizes a crisp 32x32 ARGB tray icon (rounded badge + white microphone silhouette + status dot).
func createBadgeIcon(bgRGBA, dotRGBA [4]byte) uintptr {
	const size = 32
	hdr := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       size,
		BiHeight:      -size, // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: biRGB,
	}
	var bitsPtr uintptr
	hbmColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&hdr)),
		dibRGBColors,
		uintptr(unsafe.Pointer(&bitsPtr)),
		0,
		0,
	)
	if hbmColor == 0 || bitsPtr == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmColor)

	pixels := unsafe.Slice((*byte)(unsafe.Pointer(bitsPtr)), size*size*4)
	setPixel := func(x, y int, r, g, b, a byte) {
		if x < 0 || y < 0 || x >= size || y >= size {
			return
		}
		off := (y*size + x) * 4
		// Pre-multiplied BGRA
		af := float64(a) / 255.0
		pixels[off+0] = byte(float64(b) * af)
		pixels[off+1] = byte(float64(g) * af)
		pixels[off+2] = byte(float64(r) * af)
		pixels[off+3] = a
	}

	cx, cy := 15.5, 15.5
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if dist <= 14.5 {
				alpha := byte(255)
				if dist > 13.5 {
					alpha = byte(math.Max(0, (14.5-dist)*255))
				}
				setPixel(x, y, bgRGBA[0], bgRGBA[1], bgRGBA[2], alpha)
			}
		}
	}

	// Draw white microphone capsule (center x=13..18, y=7..17) + stand + base
	for y := 7; y <= 17; y++ {
		for x := 13; x <= 18; x++ {
			if (y == 7 || y == 17) && (x == 13 || x == 18) {
				continue
			}
			setPixel(x, y, 255, 255, 255, 255)
		}
	}
	// Mic arc
	for y := 15; y <= 21; y++ {
		for x := 10; x <= 21; x++ {
			d := math.Hypot(float64(x)-15.5, float64(y)-15.5)
			if d >= 4.4 && d <= 6.1 && y >= 15 {
				setPixel(x, y, 255, 255, 255, 255)
			}
		}
	}
	// Stem & base
	for y := 21; y <= 24; y++ {
		setPixel(15, y, 255, 255, 255, 255)
		setPixel(16, y, 255, 255, 255, 255)
	}
	for x := 12; x <= 19; x++ {
		setPixel(x, 24, 255, 255, 255, 255)
		setPixel(x, 25, 255, 255, 255, 255)
	}

	// Bottom-right status indicator dot with white ring
	dotX, dotY := 24.5, 24.5
	for y := 18; y < size; y++ {
		for x := 18; x < size; x++ {
			d := math.Hypot(float64(x)-dotX, float64(y)-dotY)
			if d <= 5.5 {
				setPixel(x, y, 255, 255, 255, 255)
			}
			if d <= 4.1 {
				setPixel(x, y, dotRGBA[0], dotRGBA[1], dotRGBA[2], 255)
			}
		}
	}

	hbmMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, 0)
	if hbmMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmMask)

	ii := iconInfo{
		FIcon:    1,
		HbmMask:  hbmMask,
		HbmColor: hbmColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}
