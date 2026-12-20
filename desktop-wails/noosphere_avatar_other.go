//go:build !windows

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func showAvatarWithoutStealingFocus(win *application.WebviewWindow) {
	if win == nil {
		return
	}
	win.SetAlwaysOnTop(true)
	win.Show()
}

func setAvatarClickThrough(_ *application.WebviewWindow, _ bool) {}
