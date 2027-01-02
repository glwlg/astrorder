//go:build js && wasm

package bridge

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"syscall/js"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"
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
	mu    sync.Mutex
	uiHub uiSubHub

	win               *mygo.Window
	iframe            js.Value
	currentURL        string
	currentBG         string
	currentSrcDoc     bool
	lastErr           string
	scrollToContainer bool

	hasRect         bool
	lastRect        ui.Rect
	overlayOccluded bool
	renderGen       uint64

	authBaseURL string
	authToken   string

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

func browserWindowOrigin() string {
	defer func() { _ = recover() }()
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	if o := loc.Get("origin"); o.Type() == js.TypeString {
		return strings.TrimSpace(o.String())
	}
	return ""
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

// SetOverlayOccluded hides or restores the DOM <iframe> when a MyGo Canvas modal,
// Spotlight HUD, Lightbox, or popup overlay is open above it so the DOM <iframe>
// never permanently obscures Canvas dialogs or hijacks keyboard focus.
func (h *WebHost) SetOverlayOccluded(occluded bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	changed := h.overlayOccluded != occluded
	h.overlayOccluded = occluded
	iframe := h.iframe
	hasRect := h.hasRect
	lastRect := h.lastRect
	h.mu.Unlock()

	if !changed || !hasBrowserDOM() || iframe.IsUndefined() || iframe.IsNull() {
		return
	}
	style := iframe.Get("style")
	if occluded {
		hideIframeDOM(iframe, style)
		return
	}
	if hasRect && lastRect.W > 0 && lastRect.H > 0 {
		applyIframeRect(style, lastRect, false)
	}
}

// OverlayOccluded reports whether the DOM <iframe> is currently hidden behind a
// MyGo Canvas overlay.
func (h *WebHost) OverlayOccluded() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.overlayOccluded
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

// SetOnNavigate registers a callback invoked when a trusted same-origin ?embed=1
// iframe posts { type: 'astrorder:navigate', path } so the host switches routes
// natively instead of nesting legacy React Chat inside the iframe.
func (h *WebHost) SetOnNavigate(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onNavigate = fn
	h.mu.Unlock()
}

// SetOnOpenSettings registers a callback invoked when a trusted same-origin ?embed=1
// iframe posts { type: 'astrorder:open-settings', tab, pluginId } so the host
// opens its native settings tab.
func (h *WebHost) SetOnOpenSettings(fn func(tab, pluginID string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenSettings = fn
	h.mu.Unlock()
}

// SetOnEscape registers an optional callback invoked when an embedded ?embed=1
// iframe forwards an unhandled Escape keypress to the host shell.
func (h *WebHost) SetOnEscape(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onEscape = fn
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

func (h *WebHost) triggerNavigate(targetPath string) {
	if h == nil {
		return
	}
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" || !strings.HasPrefix(targetPath, "/") || strings.HasPrefix(targetPath, "//") {
		return
	}
	h.mu.Lock()
	fn := h.onNavigate
	h.mu.Unlock()
	if fn != nil {
		fn(targetPath)
	}
}

func (h *WebHost) triggerOpenSettings(tab, pluginID string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	fn := h.onOpenSettings
	h.mu.Unlock()
	if fn != nil {
		fn(strings.TrimSpace(tab), strings.TrimSpace(pluginID))
	}
}

func (h *WebHost) triggerEscape() {
	if h == nil {
		return
	}
	h.mu.Lock()
	fn := h.onEscape
	closeFn := h.onCloseRequest
	h.mu.Unlock()
	if fn != nil {
		fn()
		return
	}
	if closeFn != nil {
		closeFn()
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
		defer func() { _ = recover() }()
		if len(args) == 0 {
			return nil
		}
		ev := args[0]

		// Strict origin check: reject cross-origin and opaque ("null") sandboxed frames.
		pageOrigin := browserWindowOrigin()
		evOrigin := ""
		if ov := ev.Get("origin"); ov.Type() == js.TypeString {
			evOrigin = ov.String()
		}
		if !IsTrustedPostMessageOrigin(evOrigin, pageOrigin) {
			return nil
		}

		// Strict source check: only accept messages originating from our mounted iframe.
		h.mu.Lock()
		iframe := h.iframe
		isSrcDoc := h.currentSrcDoc
		h.mu.Unlock()
		if isSrcDoc || iframe.IsUndefined() || iframe.IsNull() {
			return nil
		}
		cw := iframe.Get("contentWindow")
		src := ev.Get("source")
		if cw.IsUndefined() || cw.IsNull() || src.IsUndefined() || src.IsNull() || !src.Equal(cw) {
			return nil
		}

		data := ev.Get("data")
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
		case "astrorder:navigate":
			p := ""
			if pv := data.Get("path"); pv.Type() == js.TypeString && strings.TrimSpace(pv.String()) != "" {
				p = pv.String()
			} else if tv := data.Get("to"); tv.Type() == js.TypeString {
				p = tv.String()
			}
			go h.triggerNavigate(p)
		case "astrorder:open-settings":
			tab := ""
			pluginID := ""
			if tv := data.Get("tab"); tv.Type() == js.TypeString {
				tab = tv.String()
			}
			if pv := data.Get("pluginId"); pv.Type() == js.TypeString {
				pluginID = pv.String()
			}
			go h.triggerOpenSettings(tab, pluginID)
		case "astrorder:escape":
			go h.triggerEscape()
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
	h.uiHub.notify()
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
	isSrcDoc := h.currentSrcDoc
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, code)
	}
	if isSrcDoc || !hasBrowserDOM() || iframe.IsUndefined() || iframe.IsNull() {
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

func applyIframeSecurityAndContent(iframe js.Value, targetURL string, pageOrigin string) (isSrcDoc bool) {
	policy := ResolveIframeSecurityPolicy(targetURL, pageOrigin)

	// Always configure sandbox & allow BEFORE setting src/srcdoc so browsers apply
	// the exact security context to the new document navigation.
	if policy.Sandbox != "" {
		iframe.Call("setAttribute", "sandbox", policy.Sandbox)
	} else {
		iframe.Call("removeAttribute", "sandbox")
	}
	if policy.Allow != "" {
		iframe.Call("setAttribute", "allow", policy.Allow)
	} else {
		iframe.Call("removeAttribute", "allow")
	}
	iframe.Call("setAttribute", "referrerpolicy", "no-referrer-when-downgrade")

	if policy.IsSrcDoc {
		if htmlDoc, ok := LookupSrcDocHTML(targetURL); ok {
			iframe.Call("removeAttribute", "src")
			iframe.Call("setAttribute", "srcdoc", htmlDoc)
			return true
		}
	}
	iframe.Call("removeAttribute", "srcdoc")
	iframe.Set("src", targetURL)
	return false
}

// Ensure lazily creates the single fixed-position DOM <iframe> on first call,
// updates its src/srcdoc and security attributes when targetURL changes, and
// updates its CSS background on theme changes.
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
	occluded := h.overlayOccluded
	h.mu.Unlock()

	doc := js.Global().Get("document")
	body := doc.Get("body")
	pageOrigin := browserWindowOrigin()

	if iframe.IsUndefined() || iframe.IsNull() {
		iframe = doc.Call("createElement", "iframe")
		if title == "" {
			title = "星序内嵌视图"
		}
		iframe.Set("title", title)

		style := iframe.Get("style")
		style.Set("position", "fixed")
		style.Set("border", "0")
		style.Set("zIndex", "20")
		style.Set("background", bgCSS)
		style.Set("display", "block")
		if hasRect && lastRect.W > 0 && lastRect.H > 0 {
			applyIframeRect(style, lastRect, occluded)
		} else {
			style.Set("left", "0px")
			style.Set("top", "0px")
			style.Set("width", "0px")
			style.Set("height", "0px")
			style.Set("visibility", "hidden")
			style.Set("pointerEvents", "none")
		}

		isSrcDoc := applyIframeSecurityAndContent(iframe, targetURL, pageOrigin)
		body.Call("appendChild", iframe)

		h.mu.Lock()
		h.iframe = iframe
		h.currentURL = targetURL
		h.currentBG = bgCSS
		h.currentSrcDoc = isSrcDoc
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
		isSrcDoc := applyIframeSecurityAndContent(iframe, targetURL, pageOrigin)
		h.mu.Lock()
		h.currentURL = targetURL
		h.currentSrcDoc = isSrcDoc
		h.lastErr = ""
		h.mu.Unlock()
	}
	h.ensureMessageListener()
	return nil
}

// Reload reloads the active DOM <iframe> safely across same-origin, cross-origin,
// and sandboxed srcdoc views WITHOUT detaching the host message listener.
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

	// Ensure host message bridge remains active across reloads (never tear it down!).
	h.ensureMessageListener()

	if !iframe.IsUndefined() && !iframe.IsNull() {
		pageOrigin := browserWindowOrigin()
		if curURL != "" {
			isSrcDoc := applyIframeSecurityAndContent(iframe, curURL, pageOrigin)
			h.mu.Lock()
			h.currentSrcDoc = isSrcDoc
			h.mu.Unlock()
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
	h.currentSrcDoc = false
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
	h.uiHub.notify()
}

// Render ensures the live DOM <iframe> is mounted for targetURL and syncs its fixed CSS
// bounding box to the MyGo layout rect inside Draw (logical CSS pixels matching window viewport).
// Falls back cleanly to RenderFallbackCard when running outside a browser DOM.
func (h *WebHost) Render(targetURL, bgCSS string) {
	c := ui.Current()
	if c == nil {
		return
	}
	rev := ui.NewSignal[uint64](0)
	var myRenderGen uint64
	if h != nil {
		h.mu.Lock()
		h.renderGen++
		myRenderGen = h.renderGen
		h.mu.Unlock()
		unsub := h.uiHub.subscribe(c, rev)
		ui.OnCleanup(func() {
			unsub()
			h.hideIfRenderOwner(myRenderGen)
		})
	}
	targetURL = strings.TrimSpace(targetURL)
	rawBG := strings.TrimSpace(bgCSS)

	ui.Dynamic(func() {
		_ = rev.Get()
		dark := false
		if th := c.Theme(); th != nil {
			dark = th.Dark
		}
		effBG := rawBG
		if effBG == "" {
			effBG = BackgroundCSS(dark)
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

		if err := h.Ensure(targetURL, effBG); err != nil {
			h.renderFallback(c, targetURL, dark, err.Error())
			return
		}

		pal := theme.For(dark)
		ui.Box().
			Key("bridge-wasm-iframe").
			Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill), mygostyle.Background(pal.CanvasBg)).
			Draw(func(_ *ui.Painter, r ui.Rect) {
				h.syncFrameRect(r)
			})
	})
}

func (h *WebHost) hideIfRenderOwner(gen uint64) {
	if h == nil || !hasBrowserDOM() {
		return
	}
	h.mu.Lock()
	if h.renderGen != gen {
		h.mu.Unlock()
		return
	}
	iframe := h.iframe
	h.hasRect = false
	h.lastRect = ui.Rect{}
	h.mu.Unlock()

	if !iframe.IsUndefined() && !iframe.IsNull() {
		hideIframeDOM(iframe, iframe.Get("style"))
	}
}

func (h *WebHost) syncFrameRect(r ui.Rect) {
	if h == nil || !hasBrowserDOM() {
		return
	}
	h.mu.Lock()
	iframe := h.iframe
	occluded := h.overlayOccluded
	if iframe.IsUndefined() || iframe.IsNull() {
		h.mu.Unlock()
		return
	}
	if h.hasRect && h.lastRect == r && !occluded {
		h.mu.Unlock()
		return
	}
	h.hasRect = true
	h.lastRect = r
	h.mu.Unlock()

	applyIframeRect(iframe.Get("style"), r, occluded)
}

func hideIframeDOM(iframe, style js.Value) {
	defer func() { _ = recover() }()
	if !style.IsUndefined() && !style.IsNull() {
		style.Set("visibility", "hidden")
		style.Set("pointerEvents", "none")
	}
	// Release focus if the user was focused inside the iframe so Escape and
	// overlay inputs immediately work in the MyGo canvas.
	doc := js.Global().Get("document")
	if !doc.IsUndefined() && !doc.IsNull() {
		active := doc.Get("activeElement")
		if !active.IsUndefined() && !active.IsNull() && active.Equal(iframe) {
			if blur := iframe.Get("blur"); blur.Type() == js.TypeFunction {
				iframe.Call("blur")
			}
			if canvas := doc.Call("querySelector", ".mygo-window textarea, .mygo-window canvas"); !canvas.IsUndefined() && !canvas.IsNull() {
				if focus := canvas.Get("focus"); focus.Type() == js.TypeFunction {
					canvas.Call("focus")
				}
			}
		}
	}
}

func applyIframeRect(style js.Value, r ui.Rect, occluded bool) {
	if style.IsUndefined() || style.IsNull() {
		return
	}
	if occluded || r.W <= 0 || r.H <= 0 {
		style.Set("visibility", "hidden")
		style.Set("pointerEvents", "none")
		if r.W <= 0 || r.H <= 0 {
			style.Set("width", "0px")
			style.Set("height", "0px")
		}
		return
	}
	style.Set("left", fmt.Sprintf("%.1fpx", r.X))
	style.Set("top", fmt.Sprintf("%.1fpx", r.Y))
	style.Set("width", fmt.Sprintf("%.1fpx", r.W))
	style.Set("height", fmt.Sprintf("%.1fpx", r.H))
	style.Set("visibility", "visible")
	style.Set("pointerEvents", "auto")
}

func (h *WebHost) renderFallback(c *ui.Context, targetURL string, dark bool, reason string) {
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
		URL:        targetURL,
		LocalPath:  localPath,
		Reason:     reason,
		Dark:       dark,
		OnOpenURL:  func(u string) { _ = openURLFn(u, c) },
		OnOpenPath: func(p string) { _ = openPathFn(p) },
	})
}
