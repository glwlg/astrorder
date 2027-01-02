//go:build !js && mygo_nowebview

package bridge

import (
	"context"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// HybridBuild reports whether this binary was compiled with lazy embedded WebView
// support enabled (false for -tags=mygo_nowebview zero-WebView2 desktop builds).
const HybridBuild = false

// WebHost implements the zero-WebView2 stub of the hybrid bridge with the exact
// same exported API as webview_hybrid.go and zero WebView2 references.
type WebHost struct {
	mu    sync.Mutex
	uiHub uiSubHub

	win               *mygo.Window
	currentURL        string
	currentBG         string
	lastErr           string
	scrollToContainer bool

	fallbackTitle     string
	fallbackSubtitle  string
	fallbackLocalPath string

	openExternalFn  func(string, *ui.Context) error
	openPathFn      func(string) error
	evalJSFn        func(context.Context, string) (any, error)
	onCloseRequest  func()
	onOpenNoosphere func(string)
	onNavigate      func(string)
	onOpenSettings  func(string, string)
	onEscape        func()
	overlayOccluded bool
}

// NewWebHost creates a stub WebHost with zero WebView2 references.
func NewWebHost() *WebHost {
	return &WebHost{
		openExternalFn: OpenExternal,
		openPathFn:     OpenPath,
	}
}

// SetWindow records the attached *mygo.Window (no WebView is ever created in stub mode).
func (h *WebHost) SetWindow(win *mygo.Window) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.win = win
	h.mu.Unlock()
}

// SetScrollToContainer records the ScrollToContainer preference (no-op in stub mode).
func (h *WebHost) SetScrollToContainer(enabled bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.scrollToContainer = enabled
	h.mu.Unlock()
}

// SetAuthCookie is a no-op in stub builds (zero cookie/WebView2 runtime dependencies).
func (h *WebHost) SetAuthCookie(_, _ string) {}

// SetOnCloseRequest registers a callback invoked when an embedded page requests collapse.
func (h *WebHost) SetOnCloseRequest(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onCloseRequest = fn
	h.mu.Unlock()
}

// SetOnOpenNoosphere registers an optional callback for navigating from Avatar to native Noosphere.
func (h *WebHost) SetOnOpenNoosphere(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenNoosphere = fn
	h.mu.Unlock()
}

// SetOnNavigate registers an optional callback for navigating the host shell.
func (h *WebHost) SetOnNavigate(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onNavigate = fn
	h.mu.Unlock()
}

// SetOnOpenSettings registers an optional callback for opening host settings tabs.
func (h *WebHost) SetOnOpenSettings(fn func(tab, pluginID string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenSettings = fn
	h.mu.Unlock()
}

// SetOnEscape registers an optional callback for Escape forwarding from embedded views.
func (h *WebHost) SetOnEscape(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onEscape = fn
	h.mu.Unlock()
}

// SetOverlayOccluded records overlay occlusion state (no-op in stub builds).
func (h *WebHost) SetOverlayOccluded(occluded bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.overlayOccluded = occluded
	h.mu.Unlock()
}

// OverlayOccluded reports the last recorded overlay occlusion state.
func (h *WebHost) OverlayOccluded() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.overlayOccluded
}

// TriggerCloseRequest invokes the registered onCloseRequest callback, if any.
func (h *WebHost) TriggerCloseRequest() {
	if h == nil {
		return
	}
	h.mu.Lock()
	fn := h.onCloseRequest
	h.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// SetFallbackMeta updates optional display metadata shown on the Braun fallback card.
func (h *WebHost) SetFallbackMeta(title, subtitle, localPath string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.fallbackTitle = strings.TrimSpace(title)
	h.fallbackSubtitle = strings.TrimSpace(subtitle)
	h.fallbackLocalPath = strings.TrimSpace(localPath)
	h.mu.Unlock()
	h.uiHub.notify()
}

// Supported always returns false in js and mygo_nowebview builds.
func (h *WebHost) Supported() bool { return false }

// SetEvalJSFn overrides JavaScript evaluation in headless unit tests.
func (h *WebHost) SetEvalJSFn(fn func(context.Context, string) (any, error)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.evalJSFn = fn
	h.mu.Unlock()
}

// EvalJS always returns ErrWebViewUnsupported in zero-WebView stub builds unless overridden in tests.
func (h *WebHost) EvalJS(ctx context.Context, code string) (any, error) {
	if h == nil {
		return nil, ErrWebViewUnsupported
	}
	h.mu.Lock()
	fn := h.evalJSFn
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, code)
	}
	return nil, ErrWebViewUnsupported
}

// Active always returns false in js and mygo_nowebview builds.
func (h *WebHost) Active() bool { return false }

// CurrentURL returns the last requested URL (or "" after Release).
func (h *WebHost) CurrentURL() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.currentURL
}

// LastError returns the most recent error message recorded by Ensure/Reload.
func (h *WebHost) LastError() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastErr
}

// Ensure always returns ErrWebViewUnsupported in stub builds without spawning any WebView.
func (h *WebHost) Ensure(targetURL, bgCSS string) error {
	if h == nil {
		return ErrWebViewUnsupported
	}
	h.mu.Lock()
	h.currentURL = strings.TrimSpace(targetURL)
	h.currentBG = strings.TrimSpace(bgCSS)
	h.lastErr = ErrWebViewUnsupported.Error()
	h.mu.Unlock()
	return ErrWebViewUnsupported
}

// Reload always returns ErrWebViewUnsupported in stub builds.
func (h *WebHost) Reload() error { return ErrWebViewUnsupported }

// Release clears tracked URL/error state cleanly and idempotently.
func (h *WebHost) Release() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.currentURL = ""
	h.currentBG = ""
	h.lastErr = ""
	h.mu.Unlock()
	h.uiHub.notify()
}

// Render displays the crisp Braun ET66 fallback card with "在浏览器中打开"
// (mygo.Shell.OpenExternal) and "用系统默认应用打开" (mygo.Shell.OpenPath) buttons.
func (h *WebHost) Render(targetURL, _ string) {
	c := ui.Current()
	if c == nil {
		return
	}
	rev := ui.NewSignal[uint64](0)
	if h != nil {
		unsub := h.uiHub.subscribe(c, rev)
		ui.OnCleanup(unsub)
	}
	cleanURL := strings.TrimSpace(targetURL)

	ui.Dynamic(func() {
		_ = rev.Get()
		dark := false
		if th := c.Theme(); th != nil {
			dark = th.Dark
		}

		var title, subtitle, localPath string
		openURLFn := OpenExternal
		openPathFn := OpenPath
		if h != nil {
			h.mu.Lock()
			title = h.fallbackTitle
			subtitle = h.fallbackSubtitle
			localPath = h.fallbackLocalPath
			if h.openExternalFn != nil {
				openURLFn = h.openExternalFn
			}
			if h.openPathFn != nil {
				openPathFn = h.openPathFn
			}
			h.mu.Unlock()
		}

		RenderFallbackCard(FallbackOptions{
			Title:      title,
			Subtitle:   subtitle,
			URL:        cleanURL,
			LocalPath:  localPath,
			Dark:       dark,
			OnOpenURL:  func(u string) { _ = openURLFn(u, c) },
			OnOpenPath: func(p string) { _ = openPathFn(p) },
		})
	})
}
