//go:build windows

package desktopcontrol

import "golang.org/x/sys/windows"

var (
	escUser32DLL         = windows.NewLazySystemDLL("user32.dll")
	procGetAsyncKeyState = escUser32DLL.NewProc("GetAsyncKeyState")
	procMouseEvent       = escUser32DLL.NewProc("mouse_event")
	procKeybdEvent       = escUser32DLL.NewProc("keybd_event")
)

const (
	vkLButton = 0x01
	vkRButton = 0x02
	vkShift   = 0x10
	vkControl = 0x11
	vkMenu    = 0x12
	vkEscape  = 0x1B

	mouseEventLeftUp  = 0x0004
	mouseEventRightUp = 0x0010
	keyEventKeyUp     = 0x0002
)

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

// releaseHostInputAfterAbort ensures mouse buttons or modifier keys are never left
// logically stuck down when a mid-drag / mid-hotkey desktop driver subprocess is killed.
func releaseHostInputAfterAbort() {
	if procMouseEvent.Find() == nil {
		if isVirtualKeyDown(vkLButton) {
			_, _, _ = procMouseEvent.Call(mouseEventLeftUp, 0, 0, 0, 0)
		}
		if isVirtualKeyDown(vkRButton) {
			_, _, _ = procMouseEvent.Call(mouseEventRightUp, 0, 0, 0, 0)
		}
	}
	if procKeybdEvent.Find() == nil {
		for _, vk := range []uintptr{vkControl, vkShift, vkMenu} {
			if isVirtualKeyDown(vk) {
				_, _, _ = procKeybdEvent.Call(vk, 0, keyEventKeyUp, 0)
			}
		}
	}
}
