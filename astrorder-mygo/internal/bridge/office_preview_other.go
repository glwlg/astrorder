//go:build !windows

package bridge

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type officePreviewPlatform struct{}

func probeWindowsWSLDistro() string { return "" }

// HasOfficePreviewHandler always reports false on non-Windows platforms.
func HasOfficePreviewHandler(_ string) (string, bool) {
	return "", false
}

// Supported reports whether native OS Office IPreviewHandler embedding is available.
func (h *OfficePreviewHost) Supported() bool { return false }

// SetWindow binds the host mygo.Window (no-op on non-Windows).
func (h *OfficePreviewHost) SetWindow(_ *mygo.Window) {}

// SetOverlayOccluded hides or restores the native child preview window when modals open.
func (h *OfficePreviewHost) SetOverlayOccluded(_ bool) {}

// State returns the current lifecycle status of the native Office preview host.
func (h *OfficePreviewHost) State() OfficePreviewStageState {
	return OfficePreviewStageState{Supported: false}
}

// Render mounts a placeholder viewport box on non-Windows (callers fall back to native/WebView).
func (h *OfficePreviewHost) Render(_ OfficePreviewRequest) OfficePreviewStageState {
	if ui.Current() != nil {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
	}
	return OfficePreviewStageState{Supported: false}
}

// Reload is a no-op on non-Windows.
func (h *OfficePreviewHost) Reload() {}

// Release is a no-op on non-Windows.
func (h *OfficePreviewHost) Release() {}

// Close is a no-op on non-Windows.
func (h *OfficePreviewHost) Close() {}
