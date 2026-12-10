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
)

// showAvatarWithoutStealingFocus reveals the Wails avatar overlay after a temporary
// desktop-control yield while immediately returning keyboard focus to whatever target
// desktop application (e.g. music player or browser) was foregrounded beforehand.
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
