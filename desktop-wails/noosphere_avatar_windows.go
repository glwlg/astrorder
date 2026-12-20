//go:build windows

package main

import (
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	avatarUser32              = syscall.NewLazyDLL("user32.dll")
	avatarGetForegroundWindow = avatarUser32.NewProc("GetForegroundWindow")
	avatarSetForegroundWindow = avatarUser32.NewProc("SetForegroundWindow")
	avatarGetWindowLongPtrW   = avatarUser32.NewProc("GetWindowLongPtrW")
	avatarSetWindowLongPtrW   = avatarUser32.NewProc("SetWindowLongPtrW")
)

const (
	avatarGWLExStyle    = ^uintptr(19) // -20 (GWL_EXSTYLE)
	avatarWSExLayered   = 0x00080000
	avatarWSExTransp    = 0x00000020
	avatarWSExNoAct     = 0x08000000
)

// showAvatarWithoutStealingFocus reveals the Wails avatar overlay after a temporary
// desktop-control yield or Guide annotation while immediately returning keyboard focus
// to whatever target desktop application was foregrounded beforehand.
func showAvatarWithoutStealingFocus(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	avatarHwnd := uintptr(win.NativeWindow())
	prevFg, _, _ := avatarGetForegroundWindow.Call()

	win.SetAlwaysOnTop(true)
	win.Show()

	if prevFg != 0 && prevFg != avatarHwnd {
		avatarSetForegroundWindow.Call(prevFg)
	}
}

// setAvatarClickThrough toggles WS_EX_TRANSPARENT so full-screen Guide annotations
// (boxes, circles, arrows, step badges) float over any app while letting real mouse clicks
// pass straight through unobstructed.
func setAvatarClickThrough(win *application.WebviewWindow, clickThrough bool) {
	if win == nil {
		return
	}
	hwnd := uintptr(win.NativeWindow())
	if hwnd == 0 || avatarGetWindowLongPtrW.Find() != nil || avatarSetWindowLongPtrW.Find() != nil {
		return
	}
	style, _, _ := avatarGetWindowLongPtrW.Call(hwnd, avatarGWLExStyle)
	if clickThrough {
		next := style | avatarWSExLayered | avatarWSExTransp | avatarWSExNoAct
		if next != style {
			_, _, _ = avatarSetWindowLongPtrW.Call(hwnd, avatarGWLExStyle, next)
		}
	} else {
		next := style &^ (avatarWSExTransp | avatarWSExNoAct)
		if next != style {
			_, _, _ = avatarSetWindowLongPtrW.Call(hwnd, avatarGWLExStyle, next)
		}
	}
}
