//go:build windows

package main

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

func desktopWindowsOptions(userDataPath string) (application.WindowsOptions, error) {

	// Wails beta.28 sets only ICON_BIG. With no class icon, Explorer can
	// display the default document icon. Keep a shared small icon alive for
	// the process and bind it before forwarding each large-icon assignment.
	small, err := w32.CreateSmallHIconFromImage(trayIcon)
	if err != nil {
		return application.WindowsOptions{}, fmt.Errorf("create taskbar icon: %w", err)
	}
	return application.WindowsOptions{
		WebviewUserDataPath: userDataPath,
		// Speed up embedded WebView2 loading behind HTTP/SOCKS proxies and avoid
		// Windows 11 Efficiency Mode throttling on warm Web AI tabs:
		// - --disable-quic avoids 3-6s UDP/443 QUIC fallback stalls on proxied sites.
		// - background throttling flags keep switched Web AI tabs immediately responsive.
		// - --enable-gpu-rasterization keeps rendering hardware-accelerated.
		AdditionalBrowserArgs: []string{
			"--disable-quic",
			"--disable-background-timer-throttling",
			"--disable-renderer-backgrounding",
			"--disable-backgrounding-occluded-windows",
			"--enable-gpu-rasterization",
		},
		WndProcInterceptor: func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool) {
			if reason, ok := isDisplayAdaptTriggerMessage(msg, wParam); ok {
				notifyDisplayChange(reason)
			}
			if msg == w32.WM_SETICON && wParam == w32.ICON_BIG && lParam != 0 {
				w32.SendMessage(hwnd, w32.WM_SETICON, w32.ICON_SMALL, small)
			}
			// Wails v3.0.0 calls MoveFocus (restoreWebviewFocus) while WM_ACTIVATE
			// is still being processed, which puts Windows Chinese IME candidate
			// windows at the top-left screen origin (0, 0) after Alt+Tab / window
			// switching. Forwarding WM_ACTIVATE directly to DefWindowProc on standard
			// captioned windows guarantees this fix holds even if someone runs raw
			// `go build` without scripts/wails-ime-fix.mjs, while preserving WM_SETFOCUS
			// restoration and frameless window DWM activation handling.
			if msg == w32.WM_ACTIVATE {
				state := int(wParam & 0xffff)
				if state == w32.WA_ACTIVE || state == w32.WA_CLICKACTIVE {
					style := uint32(w32.GetWindowLong(hwnd, w32.GWL_STYLE))
					if style&w32.WS_CAPTION == w32.WS_CAPTION {
						return w32.DefWindowProc(hwnd, msg, wParam, lParam), true
					}
				}
			}
			return 0, false
		},
	}, nil
}
