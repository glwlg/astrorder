//go:build js && wasm

package bridge

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"syscall/js"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

// HybridBuild reports whether this binary supports lazy embedded Web views
// (true for native Hybrid desktop and browser WASM DOM iframe builds).
const HybridBuild = true

// WebHost manages a single lazy, on-demand DOM <iframe> overlay in browser WASM
// builds, matching the exact exported API of webview_hybrid.go. Zero <iframe>
// nodes exist until Ensure or Render is called, geometry tracks the MyGo ui.Rect
// in logical CSS pixels, and Release immediately removes the <iframe> from the DOM.
type WebHost struct {
	mu sync.Mutex

	win               *mygo.Window
	iframe            js.Value
	currentURL        string
	currentBG         string
	lastErr           string
	scrollToContainer bool

	hasRect  bool
	lastRect ui.Rect

	authBaseURL string
	authToken   string

	fallbackTitle     string
	fallbackSubtitle  string
	fallbackLocalPath string

	openExternalFn  func(string, ui.Services) error
	openPathFn      func(string) error
	evalJSFn        func(context.Context, string) (any, error)
	onCloseRequest  func()
	onOpenNoosphere func(string)
	msgListener     js.Func
	msgListenerSet  bool
}

// NewWebHost creates an idle WASM WebHost with zero DOM <iframe> allocations.
func NewWebHost() *WebHost {
	return &WebHost{
		openExternalFn: OpenExternal,
		openPathFn:     OpenPath,
	}
}

func hasBrowserDOM() bool {
	doc := js.Global().Get("document")
	if doc.IsUndefined() || doc.IsNull() {
		return false
	}
	body := doc.Get("body")
	if body.IsUndefined() || body.IsNull() {
		return false
	}
	return doc.Get("createElement").Type() == js.TypeFunction
}

// isNestedEmbeddedFrame guards against recursive iframe nesting: if the WASM shell
// ever renders inside an iframe or with ?embed=1, refuse to spawn nested iframes.
func isNestedEmbeddedFrame() bool {
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return false
	}
	top := win.Get("top")
	self := win.Get("self")
	if !top.IsUndefined() && !top.IsNull() && !self.IsUndefined() && !self.IsNull() && !self.Equal(top) {
		return true
	}
	loc := win.Get("location")
	if !loc.IsUndefined() && !loc.IsNull() {
		search := strings.ToLower(strings.TrimSpace(loc.Get("search").String()))
		if strings.Contains(search, "embed=1") || strings.Contains(search, "embed=true") {
			return true
		}
	}
	return false
}

// SetWindow records the attached *mygo.Window.
func (h *WebHost) SetWindow(win *mygo.Window) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.win = win
	h.mu.Unlock()
}

// SetScrollToContainer records the ScrollToContainer preference (no-op for DOM iframe).
func (h *WebHost) SetScrollToContainer(enabled bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.scrollToContainer = enabled
	h.mu.Unlock()
}

// SetAuthCookie records backend endpoint metadata (browser WASM shares browser cookies
// and relies on same-origin / query-token auth on Astrorder routes).
func (h *WebHost) SetAuthCookie(baseURL, token string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.authBaseURL = strings.TrimSpace(baseURL)
	h.authToken = strings.TrimSpace(token)
	h.mu.Unlock()
}

// SetOnCloseRequest registers a callback invoked when the embedded iframe posts
// { type: 'astrorder:close-avatar' } to its parent window.
func (h *WebHost) SetOnCloseRequest(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onCloseRequest = fn
	h.mu.Unlock()
}

// SetOnOpenNoosphere registers an optional callback invoked when the embedded iframe
// posts { type: 'astrorder:open-noosphere', path } to its parent window.
func (h *WebHost) SetOnOpenNoosphere(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenNoosphere = fn
	h.mu.Unlock()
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

func (h *WebHost) triggerOpenNoosphere(targetPath string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	fn := h.onOpenNoosphere
	h.mu.Unlock()
	if fn != nil {
		fn(targetPath)
	}
}

func (h *WebHost) ensureMessageListener() {
	if h == nil || !hasBrowserDOM() {
		return
	}
	h.mu.Lock()
	if h.msgListenerSet {
		h.mu.Unlock()
		return
	}
	cb := js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 {
			return nil
		}
		data := args[0].Get("data")
		if data.IsUndefined() || data.IsNull() || data.Type() != js.TypeObject {
			return nil
		}
		typ := data.Get("type")
		if typ.Type() != js.TypeString {
			return nil
		}
		switch typ.String() {
		case "astrorder:close-avatar":
			go h.TriggerCloseRequest()
		case "astrorder:open-noosphere":
			p := ""
			if pv := data.Get("path"); pv.Type() == js.TypeString {
				p = pv.String()
			}
			go h.triggerOpenNoosphere(p)
		}
		return nil
	})
	h.msgListener = cb
	h.msgListenerSet = true
	h.mu.Unlock()
	js.Global().Call("addEventListener", "message", cb)
}

func (h *WebHost) releaseMessageListener() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.msgListenerSet {
		h.mu.Unlock()
		return
	}
	cb := h.msgListener
	h.msgListenerSet = false
	h.msgListener = js.Func{}
	h.mu.Unlock()
	if hasBrowserDOM() {
		js.Global().Call("removeEventListener", "message", cb)
	}
	cb.Release()
}

// SetFallbackMeta updates optional display metadata used for iframe title and fallback card.
func (h *WebHost) SetFallbackMeta(title, subtitle, localPath string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.fallbackTitle = strings.TrimSpace(title)
	h.fallbackSubtitle = strings.TrimSpace(subtitle)
	h.fallbackLocalPath = strings.TrimSpace(localPath)
	iframe := h.iframe
	t := h.fallbackTitle
	h.mu.Unlock()

	if !iframe.IsUndefined() && !iframe.IsNull() && t != "" {
		iframe.Set("title", t)
	}
}

// Supported reports true when running inside a top-level browser DOM with document.body available.
func (h *WebHost) Supported() bool {
	if h == nil {
		return false
	}
	return hasBrowserDOM() && !isNestedEmbeddedFrame()
}

// SetEvalJSFn overrides JavaScript evaluation in headless unit tests.
func (h *WebHost) SetEvalJSFn(fn func(context.Context, string) (any, error)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.evalJSFn = fn
	h.mu.Unlock()
}

// EvalJS evaluates a JavaScript expression inside the active same-origin DOM <iframe>.
func (h *WebHost) EvalJS(ctx context.Context, code string) (res any, err error) {
	if h == nil {
		return nil, ErrWebViewUnsupported
	}
	h.mu.Lock()
	fn := h.evalJSFn
	iframe := h.iframe
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, code)
	}
	if !hasBrowserDOM() || iframe.IsUndefined() || iframe.IsNull() {
		return nil, ErrWebViewUnsupported
	}
	defer func() {
		if r := recover(); r != nil {
			res = nil
			err = fmt.Errorf("iframe eval failed: %v", r)
		}
	}()
	win := iframe.Get("contentWindow")
	if win.IsUndefined() || win.IsNull() {
		return nil, ErrWebViewUnsupported
	}
	val := win.Call("eval", code)
	switch val.Type() {
	case js.TypeString:
		return val.String(), nil
	case js.TypeBoolean:
		return val.Bool(), nil
	case js.TypeNumber:
		return val.Float(), nil
	case js.TypeNull, js.TypeUndefined:
		return nil, nil
	default:
		jsonObj := js.Global().Get("JSON")
		if !jsonObj.IsUndefined() && !jsonObj.IsNull() {
			s := jsonObj.Call("stringify", val)
			if s.Type() == js.TypeString {
				return s.String(), nil
			}
		}
		return nil, nil
	}
}

// Active reports whether a live DOM <iframe> is currently mounted.
func (h *WebHost) Active() bool {
	if h == nil || !hasBrowserDOM() {
		return false
	}
	h.mu.Lock()
	iframe := h.iframe
	h.mu.Unlock()
	if iframe.IsUndefined() || iframe.IsNull() {
		return false
	}
	conn := iframe.Get("isConnected")
	if conn.Type() == js.TypeBoolean {
		return conn.Bool()
	}
	return true
}

// CurrentURL returns the URL currently loaded in the active DOM <iframe> (or "").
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

// Ensure lazily creates the single fixed-position DOM <iframe> on first call,
// updates its src when targetURL changes, and updates its CSS background on theme changes.
func (h *WebHost) Ensure(targetURL, bgCSS string) error {
	if h == nil {
		return ErrWebViewUnsupported
	}
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return ErrEmptyURL
	}
	bgCSS = strings.TrimSpace(bgCSS)
	if bgCSS == "" {
		bgCSS = BackgroundCSS(false)
	}
	if !hasBrowserDOM() {
		h.mu.Lock()
		h.currentURL = targetURL
		h.currentBG = bgCSS
		h.lastErr = ErrWebViewUnsupported.Error()
		h.mu.Unlock()
		return ErrWebViewUnsupported
	}

	h.mu.Lock()
	iframe := h.iframe
	curURL := h.currentURL
	curBG := h.currentBG
	title := h.fallbackTitle
	hasRect := h.hasRect
	lastRect := h.lastRect
	h.mu.Unlock()

	doc := js.Global().Get("document")
	body := doc.Get("body")

	if iframe.IsUndefined() || iframe.IsNull() {
		iframe = doc.Call("createElement", "iframe")
		if title == "" {
			title = "星序内嵌视图"
		}
		iframe.Set("title", title)
		iframe.Call("setAttribute", "allow", "clipboard-read; clipboard-write; fullscreen; microphone")
		iframe.Call("setAttribute", "referrerpolicy", "no-referrer-when-downgrade")

		style := iframe.Get("style")
		style.Set("position", "fixed")
		style.Set("border", "0")
		style.Set("zIndex", "20")
		style.Set("background", bgCSS)
		style.Set("display", "block")
		if hasRect && lastRect.W > 0 && lastRect.H > 0 {
			applyIframeRect(style, lastRect)
		} else {
			style.Set("left", "0px")
			style.Set("top", "0px")
			style.Set("width", "0px")
			style.Set("height", "0px")
			style.Set("visibility", "hidden")
		}

		iframe.Set("src", targetURL)
		body.Call("appendChild", iframe)

		h.mu.Lock()
		h.iframe = iframe
		h.currentURL = targetURL
		h.currentBG = bgCSS
		h.lastErr = ""
		h.mu.Unlock()
		h.ensureMessageListener()
		return nil
	}

	// Re-attach if detached externally.
	if conn := iframe.Get("isConnected"); conn.Type() == js.TypeBoolean && !conn.Bool() {
		body.Call("appendChild", iframe)
	}

	if bgCSS != curBG {
		iframe.Get("style").Set("background", bgCSS)
		h.mu.Lock()
		h.currentBG = bgCSS
		h.mu.Unlock()
	}
	if targetURL != curURL {
		iframe.Set("src", targetURL)
		h.mu.Lock()
		h.currentURL = targetURL
		h.lastErr = ""
		h.mu.Unlock()
	}
	return nil
}

// Reload reloads the active DOM <iframe> safely across both same-origin and cross-origin URLs.
func (h *WebHost) Reload() error {
	if h == nil || !hasBrowserDOM() {
		return ErrWebViewUnsupported
	}
	h.mu.Lock()
	iframe := h.iframe
	curURL := h.currentURL
	curBG := h.currentBG
	h.lastErr = ""
	h.mu.Unlock()

	h.releaseMessageListener()
	if !iframe.IsUndefined() && !iframe.IsNull() {
		if curURL != "" {
			iframe.Set("src", curURL)
		} else if src := iframe.Get("src"); src.Type() == js.TypeString && src.String() != "" {
			iframe.Set("src", src.String())
		}
		return nil
	}
	if curURL != "" {
		return h.Ensure(curURL, curBG)
	}
	return nil
}

// Release immediately removes the DOM <iframe> from document.body and resets host state.
func (h *WebHost) Release() {
	if h == nil {
		return
	}
	h.mu.Lock()
	iframe := h.iframe
	h.iframe = js.Undefined()
	h.currentURL = ""
	h.currentBG = ""
	h.lastErr = ""
	h.hasRect = false
	h.lastRect = ui.Rect{}
	h.mu.Unlock()

	h.releaseMessageListener()
	if !iframe.IsUndefined() && !iframe.IsNull() {
		parent := iframe.Get("parentNode")
		if !parent.IsUndefined() && !parent.IsNull() {
			parent.Call("removeChild", iframe)
		} else if rm := iframe.Get("remove"); rm.Type() == js.TypeFunction {
			iframe.Call("remove")
		}
	}
}

// Render ensures the live DOM <iframe> is mounted for targetURL and syncs its fixed CSS
// bounding box to the MyGo layout rect inside Draw (logical CSS pixels matching window viewport).
// Falls back cleanly to RenderFallbackCard when running outside a browser DOM.
func (h *WebHost) Render(c *ui.Context, targetURL, bgCSS string) {
	if c == nil {
		return
	}
	dark := false
	if th := c.Theme(); th != nil {
		dark = th.Dark
	}
	targetURL = strings.TrimSpace(targetURL)
	bgCSS = strings.TrimSpace(bgCSS)
	if bgCSS == "" {
		bgCSS = BackgroundCSS(dark)
	}

	if h == nil || !h.Supported() {
		h.renderFallback(c, targetURL, dark, "")
		return
	}
	if targetURL == "" {
		h.Release()
		h.renderFallback(c, targetURL, dark, "")
		return
	}

	if err := h.Ensure(targetURL, bgCSS); err != nil {
		h.renderFallback(c, targetURL, dark, err.Error())
		return
	}

	pal := theme.For(dark)
	ui.Box(c).
		Key("bridge-wasm-iframe").
		Fill().
		Background(pal.CanvasBg).
		Draw(func(_ *ui.Painter, r ui.Rect) {
			h.syncFrameRect(r)
		})
}

func (h *WebHost) syncFrameRect(r ui.Rect) {
	if h == nil || !hasBrowserDOM() {
		return
	}
	h.mu.Lock()
	iframe := h.iframe
	if iframe.IsUndefined() || iframe.IsNull() {
		h.mu.Unlock()
		return
	}
	if h.hasRect && h.lastRect == r {
		h.mu.Unlock()
		return
	}
	h.hasRect = true
	h.lastRect = r
	h.mu.Unlock()

	applyIframeRect(iframe.Get("style"), r)
}

func applyIframeRect(style js.Value, r ui.Rect) {
	if style.IsUndefined() || style.IsNull() {
		return
	}
	if r.W <= 0 || r.H <= 0 {
		style.Set("width", "0px")
		style.Set("height", "0px")
		style.Set("visibility", "hidden")
		return
	}
	style.Set("left", fmt.Sprintf("%.1fpx", r.X))
	style.Set("top", fmt.Sprintf("%.1fpx", r.Y))
	style.Set("width", fmt.Sprintf("%.1fpx", r.W))
	style.Set("height", fmt.Sprintf("%.1fpx", r.H))
	style.Set("visibility", "visible")
}

func (h *WebHost) renderFallback(c *ui.Context, targetURL string, dark bool, reason string) {
	svc := c.Services()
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

	RenderFallbackCard(c, FallbackOptions{
		Title:      title,
		Subtitle:   subtitle,
		URL:        targetURL,
		LocalPath:  localPath,
		Reason:     reason,
		Dark:       dark,
		OnOpenURL:  func(u string) { _ = openURLFn(u, svc) },
		OnOpenPath: func(p string) { _ = openPathFn(p) },
	})
}
