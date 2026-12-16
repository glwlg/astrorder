//go:build windows

package main

import (
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	previewUser32            = syscall.NewLazyDLL("user32.dll")
	previewGetWindow         = previewUser32.NewProc("GetWindow")
	previewSetWindowLongPtrW = previewUser32.NewProc("SetWindowLongPtrW")
)

const (
	win32GwOwner         = 4
	win32GwlpHwndParent  = ^uintptr(7) // -8 (GWLP_HWNDPARENT)
)

// attachPreviewOwnerPlatform sets the main window as the Win32 owner of the
// image preview overlay so Windows keeps the preview strictly above the main
// window across Alt-Tab / taskbar window switches without forcing AlwaysOnTop
// over unrelated applications.
func attachPreviewOwnerPlatform(preview, owner *application.WebviewWindow) {
	if preview == nil || owner == nil {
		return
	}
	hwnd := uintptr(preview.NativeWindow())
	ownerHwnd := uintptr(owner.NativeWindow())
	if hwnd == 0 || ownerHwnd == 0 || hwnd == ownerHwnd {
		return
	}
	currentOwner, _, _ := previewGetWindow.Call(hwnd, win32GwOwner)
	if currentOwner == ownerHwnd {
		return
	}
	_, _, _ = previewSetWindowLongPtrW.Call(hwnd, win32GwlpHwndParent, ownerHwnd)
}
