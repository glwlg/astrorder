//go:build !js && !mygo_nowebview

package bridge

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/theme"
)

const astrorderHostPreloadScript = `(function(){
  if (typeof window === 'undefined') return;
  if (window.__astrorderHostBridgeInstalled) return;
  window.__astrorderHostBridgeInstalled = true;
  function notifyClose() {
    try {
      if (window.mygo && typeof window.mygo.call === 'function') {
        window.mygo.call('AstrorderHost.CloseOverlay').catch(function(){});
        return true;
      }
    } catch (e) {}
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'astrorder:close-avatar' }, '*');
        return true;
      }
    } catch (e) {}
    try {
      window.location.hash = '#astrorder-close-avatar';
      return true;
    } catch (e) {}
    return false;
  }
  function notifyOpenNoosphere(path) {
    try {
      if (window.mygo && typeof window.mygo.call === 'function') {
        window.mygo.call('AstrorderHost.OpenNoosphere', String(path || '')).catch(function(){});
        return true;
      }
    } catch (e) {}
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'astrorder:open-noosphere', path: String(path || '') }, '*');
        return true;
      }
    } catch (e) {}
    return false;
  }
  function notifyNavigate(path) {
    try {
      if (window.mygo && typeof window.mygo.call === 'function') {
        window.mygo.call('AstrorderHost.Navigate', String(path || '')).catch(function(){});
        return true;
      }
    } catch (e) {}
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'astrorder:navigate', path: String(path || '') }, window.location.origin);
        return true;
      }
    } catch (e) {}
    return false;
  }
  function notifyOpenSettings(tab, pluginId) {
    try {
      if (window.mygo && typeof window.mygo.call === 'function') {
        window.mygo.call('AstrorderHost.OpenSettings', String(tab || ''), String(pluginId || '')).catch(function(){});
        return true;
      }
    } catch (e) {}
    try {
      if (window.parent && window.parent !== window) {
        window.parent.postMessage({ type: 'astrorder:open-settings', tab: String(tab || ''), pluginId: String(pluginId || '') }, window.location.origin);
        return true;
      }
    } catch (e) {}
    return false;
  }
  window.__astrorderCloseAvatar = notifyClose;
  window.__astrorderOpenNoosphere = notifyOpenNoosphere;
  window.__astrorderNavigate = notifyNavigate;
  window.__astrorderOpenSettings = notifyOpenSettings;
  try {
    var origClose = window.close;
    window.close = function() {
      if (notifyClose()) return;
      if (typeof origClose === 'function') return origClose.apply(window, arguments);
    };
  } catch (e) {}
})();`

type astrorderHostBridge struct{}

func (astrorderHostBridge) CloseOverlay(ctx context.Context) bool {
	return dispatchBridgeClose(mygo.CallerPage(ctx))
}

func (astrorderHostBridge) OpenNoosphere(ctx context.Context, targetPath string) bool {
	return dispatchBridgeOpenNoosphere(mygo.CallerPage(ctx), targetPath)
}

func (astrorderHostBridge) Navigate(ctx context.Context, targetPath string) bool {
	return dispatchBridgeNavigate(mygo.CallerPage(ctx), targetPath)
}

func (astrorderHostBridge) OpenSettings(ctx context.Context, tab, pluginID string) bool {
	return dispatchBridgeOpenSettings(mygo.CallerPage(ctx), tab, pluginID)
}

var (
	hostBridgeBindOnce sync.Once
	pageHostMu         sync.RWMutex
	pageHostRegistry   = make(map[*mygo.Page]*WebHost)
)

func ensureHostBridgeBound() {
	hostBridgeBindOnce.Do(func() {
		defer func() { _ = recover() }()
		mygo.BindAs("AstrorderHost", astrorderHostBridge{})
	})
}

func registerPageHost(pg *mygo.Page, h *WebHost) {
	if pg == nil || h == nil {
		return
	}
	pageHostMu.Lock()
	pageHostRegistry[pg] = h
	pageHostMu.Unlock()
}

func unregisterPageHost(pg *mygo.Page) {
	if pg == nil {
		return
	}
	pageHostMu.Lock()
	delete(pageHostRegistry, pg)
	pageHostMu.Unlock()
}

func lookupPageHost(pg *mygo.Page) *WebHost {
	pageHostMu.RLock()
	defer pageHostMu.RUnlock()
	if pg != nil {
		if h, ok := pageHostRegistry[pg]; ok {
			return h
		}
	}
	for _, h := range pageHostRegistry {
		if h != nil && h.hasCloseRequestHandler() {
			return h
		}
	}
	return nil
}

func dispatchBridgeClose(pg *mygo.Page) bool {
	h := lookupPageHost(pg)
	if h == nil || !h.hasCloseRequestHandler() {
		return false
	}
	go h.TriggerCloseRequest()
	return true
}

func dispatchBridgeOpenNoosphere(pg *mygo.Page, targetPath string) bool {
	h := lookupPageHost(pg)
	if h == nil {
		return false
	}
	if h.hasOpenNoosphereHandler() {
		go h.triggerOpenNoosphere(targetPath)
		return true
	}
	if h.hasCloseRequestHandler() {
		go h.TriggerCloseRequest()
		return true
	}
	return false
}

func dispatchBridgeNavigate(pg *mygo.Page, targetPath string) bool {
	h := lookupPageHost(pg)
	if h == nil || !h.hasNavigateHandler() {
		return false
	}
	go h.triggerNavigate(targetPath)
	return true
}

func dispatchBridgeOpenSettings(pg *mygo.Page, tab, pluginID string) bool {
	h := lookupPageHost(pg)
	if h == nil || !h.hasOpenSettingsHandler() {
		return false
	}
	go h.triggerOpenSettings(tab, pluginID)
	return true
}

func buildWebHostPreloadScript(localeScript string) string {
	localeScript = strings.TrimSpace(localeScript)
	if localeScript == "" {
		return astrorderHostPreloadScript
	}
	return localeScript + "\n" + astrorderHostPreloadScript
}

func trustedOriginsForHost(targetURL, authBaseURL string) []string {
	seen := make(map[string]bool, 2)
	out := make([]string, 0, 2)
	addOrigin := func(raw string, loopbackOnly bool) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			return
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			return
		}
		if loopbackOnly {
			host := strings.ToLower(parsed.Hostname())
			if host != "127.0.0.1" && host != "localhost" && host != "::1" {
				return
			}
		}
		origin := scheme + "://" + strings.ToLower(parsed.Host)
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	addOrigin(authBaseURL, false)
	addOrigin(targetURL, true)
	return out
}

func isCloseSignalURL(rawURL string) bool {
	s := strings.TrimSpace(strings.ToLower(rawURL))
	if s == "" {
		return false
	}
	return strings.HasPrefix(s, "astrorder://close-avatar") ||
		strings.Contains(s, "#astrorder-close-avatar")
}

func extractOpenNoosphereNavPath(currentURL, nextURL string) (string, bool) {
	cur, err1 := url.Parse(strings.TrimSpace(currentURL))
	next, err2 := url.Parse(strings.TrimSpace(nextURL))
	if err1 != nil || err2 != nil {
		return "", false
	}
	curPath := strings.ToLower(strings.TrimRight(cur.Path, "/"))
	if curPath != "/noosphere/voice" && curPath != "/noosphere-avatar" && curPath != "/mobile/noosphere/voice" {
		return "", false
	}
	nextPath := strings.ToLower(strings.TrimRight(next.Path, "/"))
	if nextPath == "/noosphere" || nextPath == "/mobile/noosphere" {
		return next.RequestURI(), true
	}
	return "", false
}

func isAvatarLeftVoiceRoute(currentURL, nextURL string) bool {
	cur, err1 := url.Parse(strings.TrimSpace(currentURL))
	next, err2 := url.Parse(strings.TrimSpace(nextURL))
	if err1 != nil || err2 != nil {
		return false
	}
	curPath := strings.ToLower(strings.TrimRight(cur.Path, "/"))
	if curPath != "/noosphere/voice" && curPath != "/noosphere-avatar" && curPath != "/mobile/noosphere/voice" {
		return false
	}
	nextPath := strings.ToLower(strings.TrimRight(next.Path, "/"))
	return nextPath == "/chat" || strings.HasPrefix(nextPath, "/chat/") ||
		nextPath == "/mobile/chat" || strings.HasPrefix(nextPath, "/mobile/chat/") ||
		nextPath == "/noosphere/chat" || nextPath == "/mobile/noosphere/chat" ||
		strings.EqualFold(next.Scheme, "about")
}

// HybridBuild reports whether this binary was compiled with lazy native WebView
// support enabled (false for GOOS=js and -tags=mygo_nowebview builds).
const HybridBuild = true

// WebHost manages a single lazy, on-demand *mygo.WebView bound to a live
// *mygo.Window. Zero WebView2/WebKit processes are created until Ensure or Render
// is invoked for the first time, and Release destroys the WebView immediately.
type WebHost struct {
	mu    sync.Mutex
	uiHub uiSubHub

	win               *mygo.Window
	wv                *mygo.WebView
	creating          bool
	gen               uint64
	currentURL        string
	currentBG         string
	pendingURL        string
	pendingBG         string
	lastErr           string
	scrollToContainer bool

	authBaseURL       string
	authToken         string
	cookieSyncedBase  string
	cookieSyncedToken string

	fallbackTitle     string
	fallbackSubtitle  string
	fallbackLocalPath string

	// Overridable hooks for deterministic headless unit tests & embedded page self-collapse.
	openExternalFn     func(string, *ui.Context) error
	openPathFn         func(string) error
	webViewAvailableFn func() bool
	evalJSFn           func(context.Context, string) (any, error)
	onDestroyHook      func()
	onCloseRequest     func()
	onOpenNoosphere    func(string)
	onNavigate         func(string)
	onOpenSettings     func(string, string)
	onEscape           func()
	overlayOccluded    bool
}

// NewWebHost creates an idle WebHost with zero WebView allocations.
func NewWebHost() *WebHost {
	return &WebHost{
		openExternalFn:     OpenExternal,
		openPathFn:         OpenPath,
		webViewAvailableFn: mygo.WebViewAvailable,
	}
}

// SetWindow attaches the host *mygo.Window used for lazy WebView creation.
// Replacing an existing window releases any previously active WebView first.
func (h *WebHost) SetWindow(win *mygo.Window) {
	if h == nil {
		return
	}
	h.mu.Lock()
	changed := h.win != win
	if !changed {
		h.mu.Unlock()
		return
	}
	h.gen++
	h.creating = false
	oldWV := h.wv
	h.wv = nil
	h.currentURL = ""
	h.currentBG = ""
	h.pendingURL = ""
	h.pendingBG = ""
	h.lastErr = ""
	h.win = win
	hook := h.onDestroyHook
	h.mu.Unlock()

	if oldWV != nil && !oldWV.IsDestroyed() {
		unregisterPageHost(oldWV.Page())
		oldWV.Destroy()
		if hook != nil {
			hook()
		}
	}
	h.uiHub.notify()
}

// SetOnCloseRequest registers a callback invoked when the embedded web page
// requests closing/collapsing itself (via window.__astrorderCloseAvatar,
// window.close, postMessage, or navigating back out of fullscreen Avatar).
func (h *WebHost) SetOnCloseRequest(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onCloseRequest = fn
	h.mu.Unlock()
}

// SetOnOpenNoosphere registers an optional callback invoked when fullscreen
// Avatar requests navigating to the native Noosphere workspace (e.g. "完整识海").
func (h *WebHost) SetOnOpenNoosphere(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenNoosphere = fn
	h.mu.Unlock()
}

// SetOnNavigate registers an optional callback invoked when an embedded page
// requests navigating the host shell to another top-level route.
func (h *WebHost) SetOnNavigate(fn func(path string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onNavigate = fn
	h.mu.Unlock()
}

// SetOnOpenSettings registers an optional callback invoked when an embedded page
// requests opening a specific host settings tab.
func (h *WebHost) SetOnOpenSettings(fn func(tab, pluginID string)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onOpenSettings = fn
	h.mu.Unlock()
}

// SetOnEscape registers an optional callback invoked when an embedded page
// forwards an unhandled Escape keypress to the host shell.
func (h *WebHost) SetOnEscape(fn func()) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onEscape = fn
	h.mu.Unlock()
}

// SetOverlayOccluded records whether a host Canvas overlay currently sits above
// the embedded WebView (used primarily on browser WASM DOM iframes).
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

func (h *WebHost) hasNavigateHandler() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	ok := h.onNavigate != nil
	h.mu.Unlock()
	return ok
}

func (h *WebHost) hasOpenSettingsHandler() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	ok := h.onOpenSettings != nil
	h.mu.Unlock()
	return ok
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

func (h *WebHost) hasCloseRequestHandler() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	ok := h.onCloseRequest != nil
	h.mu.Unlock()
	return ok
}

func (h *WebHost) hasOpenNoosphereHandler() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	ok := h.onOpenNoosphere != nil
	h.mu.Unlock()
	return ok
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

// SetScrollToContainer configures WebViewOptions.ScrollToContainer for future
// lazy WebView instantiations (defaults to false for interactive web apps).
func (h *WebHost) SetScrollToContainer(enabled bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.scrollToContainer = enabled
	h.mu.Unlock()
}

// SetAuthCookie records Astrorder backend credentials so Ensure can lazily seed
// the astrorder_session cookie right before loading backend pages (never starting
// WebView2 eagerly before the first Ensure call).
func (h *WebHost) SetAuthCookie(baseURL, token string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.authBaseURL = strings.TrimSpace(baseURL)
	h.authToken = strings.TrimSpace(token)
	h.mu.Unlock()
}

// SetFallbackMeta updates optional display metadata used if Render falls back to
// the Braun external-open card.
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

func (h *WebHost) isWebViewAvailable() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	fn := h.webViewAvailableFn
	h.mu.Unlock()
	if fn == nil {
		fn = mygo.WebViewAvailable
	}
	return fn()
}

// Supported reports true when a live *mygo.Window is attached and the platform
// WebView runtime is available. In headless ui.NewTester tests (win == nil), this
// returns false without probing or starting WebView2.
func (h *WebHost) Supported() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	hasWin := h.win != nil
	h.mu.Unlock()
	if !hasWin {
		return false
	}
	return h.isWebViewAvailable()
}

// SetEvalJSFn overrides JavaScript evaluation in headless unit tests.
// Passing nil restores normal live WebView Page.EvalContext execution.
func (h *WebHost) SetEvalJSFn(fn func(context.Context, string) (any, error)) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.evalJSFn = fn
	h.mu.Unlock()
}

// EvalJS evaluates a JavaScript expression or statement inside the active embedded
// WebView page via mygo.Page.EvalContext and returns its decoded JSON result.
func (h *WebHost) EvalJS(ctx context.Context, code string) (any, error) {
	if h == nil {
		return nil, ErrWebViewUnsupported
	}
	h.mu.Lock()
	fn := h.evalJSFn
	wv := h.wv
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, code)
	}
	if wv == nil || wv.IsDestroyed() {
		return nil, ErrWebViewUnsupported
	}
	pg := wv.Page()
	if pg == nil {
		return nil, ErrWebViewUnsupported
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return pg.EvalContext(ctx, code)
}

// Active reports whether a live, non-destroyed *mygo.WebView is currently held.
func (h *WebHost) Active() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	wv := h.wv
	h.mu.Unlock()
	return wv != nil && !wv.IsDestroyed()
}

// CurrentURL returns the URL currently loaded in the active WebView (or "").
func (h *WebHost) CurrentURL() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.currentURL
}

// LastError returns the most recent WebView creation or navigation error message.
func (h *WebHost) LastError() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastErr
}

// Ensure lazily creates the single *mygo.WebView on first call, reuses and
// navigates it via Page().LoadURL(targetURL) on URL changes, and updates its
// background via SetBackgroundColor(bgCSS) on theme changes.
func (h *WebHost) Ensure(targetURL, bgCSS string) error {
	if h == nil {
		return ErrNoWindow
	}
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return ErrEmptyURL
	}
	bgCSS = strings.TrimSpace(bgCSS)
	if bgCSS == "" {
		bgCSS = LightDarkBackgroundCSS()
	}

	h.mu.Lock()
	win := h.win
	wv := h.wv
	curURL := h.currentURL
	curBG := h.currentBG
	gen := h.gen
	scrollToContainer := h.scrollToContainer
	authBase := h.authBaseURL
	authToken := h.authToken
	needCookie := authBase != "" && authToken != "" &&
		(h.cookieSyncedBase != authBase || h.cookieSyncedToken != authToken)
	h.mu.Unlock()

	if win == nil {
		h.mu.Lock()
		h.lastErr = ErrNoWindow.Error()
		h.mu.Unlock()
		return ErrNoWindow
	}
	if !h.isWebViewAvailable() {
		h.mu.Lock()
		h.lastErr = ErrWebViewUnsupported.Error()
		h.mu.Unlock()
		return ErrWebViewUnsupported
	}

	if needCookie {
		if syncSessionCookie(authBase, authToken) {
			h.mu.Lock()
			if h.gen == gen {
				h.cookieSyncedBase = authBase
				h.cookieSyncedToken = authToken
			}
			h.mu.Unlock()
		}
	}

	// Reuse existing live WebView: update background on theme change & navigate on URL change.
	if wv != nil && !wv.IsDestroyed() {
		if bgCSS != curBG {
			_ = wv.SetBackgroundColor(bgCSS)
			h.mu.Lock()
			if h.gen == gen && h.wv == wv {
				h.currentBG = bgCSS
			}
			h.mu.Unlock()
		}
		if targetURL != curURL {
			if err := wv.Page().LoadURL(targetURL); err != nil {
				h.mu.Lock()
				if h.gen == gen {
					h.lastErr = err.Error()
				}
				h.mu.Unlock()
				h.uiHub.notify()
				win.Invalidate()
				return err
			}
			h.mu.Lock()
			if h.gen == gen && h.wv == wv {
				h.currentURL = targetURL
				h.lastErr = ""
			}
			h.mu.Unlock()
		}
		h.uiHub.notify()
		win.Invalidate()
		return nil
	}

	// Ensure OS system language pass-through & JS->Go close bridge are configured
	// before creating the WebView2/WebKit environment.
	ensureHostBridgeBound()
	locale := SyncWebViewLocaleFromApp()
	pageOpts := mygo.PageOptions{
		PreloadScript:    buildWebHostPreloadScript(locale.PreloadScript),
		PreloadAllFrames: locale.PreloadScript != "",
		TrustedOrigins:   trustedOriginsForHost(targetURL, authBase),
	}

	// First-time lazy instantiation: zero WebView2 process existed before this line.
	created, err := win.NewWebView(mygo.WebViewOptions{
		URL:               targetURL,
		BackgroundColor:   bgCSS,
		ScrollToContainer: scrollToContainer,
		Page:              pageOpts,
	})
	if err != nil {
		h.mu.Lock()
		if h.gen == gen {
			h.creating = false
			h.lastErr = err.Error()
		}
		h.mu.Unlock()
		h.uiHub.notify()
		win.Invalidate()
		return err
	}

	h.mu.Lock()
	if h.gen != gen || h.win != win {
		// Release() or SetWindow() ran while NewWebView was in flight: destroy immediately.
		h.mu.Unlock()
		created.Destroy()
		return nil
	}
	h.wv = created
	h.creating = false
	h.currentURL = targetURL
	h.currentBG = bgCSS
	h.lastErr = ""
	h.mu.Unlock()

	if pg := created.Page(); pg != nil {
		registerPageHost(pg, h)
		pg.OnWillNavigate(func(ev *mygo.NavigateEvent) {
			if ev == nil {
				return
			}
			if isCloseSignalURL(ev.URL) {
				ev.PreventDefault()
				go h.TriggerCloseRequest()
				return
			}
			cur := h.CurrentURL()
			if navPath, ok := extractOpenNoosphereNavPath(cur, ev.URL); ok && h.hasOpenNoosphereHandler() {
				ev.PreventDefault()
				go h.triggerOpenNoosphere(navPath)
				return
			}
			if h.hasCloseRequestHandler() && isAvatarLeftVoiceRoute(cur, ev.URL) {
				ev.PreventDefault()
				go h.TriggerCloseRequest()
			}
		})
		pg.OnDidNavigate(func(navURL string) {
			if isCloseSignalURL(navURL) {
				go h.TriggerCloseRequest()
			}
			win.Invalidate()
		})
		pg.OnDidFailLoad(func(loadErr *mygo.LoadError) {
			if loadErr == nil {
				return
			}
			h.mu.Lock()
			if h.gen == gen && h.wv == created {
				h.lastErr = loadErr.Description
			}
			h.mu.Unlock()
			h.uiHub.notify()
			win.Invalidate()
		})
	}

	h.uiHub.notify()
	win.Invalidate()
	return nil
}

// Reload reloads the active WebView page, or re-triggers Ensure if a URL is known.
func (h *WebHost) Reload() error {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	wv := h.wv
	curURL := h.currentURL
	curBG := h.currentBG
	if curURL == "" {
		curURL = h.pendingURL
		curBG = h.pendingBG
	}
	h.lastErr = ""
	h.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		if pg := wv.Page(); pg != nil {
			pg.Reload()
		}
		return nil
	}
	if curURL != "" {
		return h.Ensure(curURL, curBG)
	}
	return nil
}

// Release destroys the active *mygo.WebView immediately (freeing the underlying
// WebView2 / WebKit process) and cancels any in-flight lazy instantiation.
func (h *WebHost) Release() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.gen++
	h.creating = false
	wv := h.wv
	win := h.win
	hook := h.onDestroyHook
	h.wv = nil
	h.currentURL = ""
	h.currentBG = ""
	h.pendingURL = ""
	h.pendingBG = ""
	h.lastErr = ""
	h.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		unregisterPageHost(wv.Page())
		wv.Destroy()
		if hook != nil {
			hook()
		}
	}
	h.uiHub.notify()
	if win != nil {
		win.Invalidate()
	}
}

func (h *WebHost) ensureAsync(gen uint64, targetURL, bgCSS string) {
	if err := h.Ensure(targetURL, bgCSS); err != nil {
		h.mu.Lock()
		if h.gen == gen {
			h.creating = false
			h.lastErr = err.Error()
		}
		h.mu.Unlock()
		h.uiHub.notify()
	}
}

// Render mounts ui.WebView(h.wv) when Supported() and active, lazily initiating
// creation off the frame stack on first render, and gracefully falling back to
// the Braun external-open card when no window or runtime is available.
func (h *WebHost) Render(targetURL, bgCSS string) {
	c := ui.Current()
	if c == nil {
		return
	}
	rev := ui.NewSignal[uint64](0)
	if h != nil {
		unsub := h.uiHub.subscribe(c, rev)
		ui.OnCleanup(unsub)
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
			h.renderFallback(c, rev, targetURL, dark, "")
			return
		}

		h.mu.Lock()
		wv := h.wv
		creating := h.creating
		curURL := h.currentURL
		curBG := h.currentBG
		pendURL := h.pendingURL
		pendBG := h.pendingBG
		lastErr := h.lastErr
		gen := h.gen
		h.mu.Unlock()

		if wv == nil || wv.IsDestroyed() {
			if lastErr != "" && pendURL == targetURL {
				h.renderFallback(c, rev, targetURL, dark, lastErr)
				return
			}
			if !creating && targetURL != "" {
				h.mu.Lock()
				if h.gen == gen && !h.creating {
					h.creating = true
					h.pendingURL = targetURL
					h.pendingBG = effBG
					h.lastErr = ""
					go h.ensureAsync(gen, targetURL, effBG)
				}
				h.mu.Unlock()
			}
			h.renderLoadingState(c, targetURL, dark)
			return
		}

		// WebView exists: asynchronously apply URL navigation or theme background changes
		// off the frame paint stack while immediately mounting the live surface.
		if (targetURL != "" && targetURL != curURL) || (effBG != "" && effBG != curBG) {
			if pendURL != targetURL || pendBG != effBG {
				h.mu.Lock()
				if h.gen == gen {
					h.pendingURL = targetURL
					h.pendingBG = effBG
					go h.ensureAsync(gen, targetURL, effBG)
				}
				h.mu.Unlock()
			}
		}

		ui.WebView(wv).Key("bridge-native-webview").Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

func (h *WebHost) renderLoadingState(c *ui.Context, targetURL string, dark bool) {
	pal := theme.For(dark)
	openURL := h.openExternalCallback(c)

	ui.Column().
		Key("bridge-webview-loading").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24), style.Background(pal.CanvasBg)).
		Children(func() {
			theme.LiveSpinner(pal, 24)
			ui.Text("正在按需启动内嵌视图…").Style(style.FontSize(13.5), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
			if disp := RedactURLForDisplay(targetURL); disp != "" {
				ui.Text(disp).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.MaxWidth(480)).TruncateMiddle()
			}
			if targetURL != "" {
				btn := renderFallbackSecondaryButton(pal, "external-link", "在浏览器中打开", false)
				btn.OnClick(func() {
					openURL(targetURL)
				})
			}
		})
}

func (h *WebHost) renderFallback(c *ui.Context, rev *ui.Signal[uint64], targetURL string, dark bool, reason string) {
	var title, subtitle, localPath string
	var onRetry func()
	if h != nil {
		h.mu.Lock()
		title = h.fallbackTitle
		subtitle = h.fallbackSubtitle
		localPath = h.fallbackLocalPath
		hasWin := h.win != nil
		h.mu.Unlock()
		if reason != "" && hasWin {
			onRetry = func() {
				h.mu.Lock()
				h.lastErr = ""
				h.pendingURL = ""
				h.creating = false
				win := h.win
				h.mu.Unlock()
				if rev != nil {
					rev.Update(func(v uint64) uint64 { return v + 1 })
				}
				h.uiHub.notify()
				if win != nil {
					win.Invalidate()
				}
			}
		}
	}

	RenderFallbackCard(FallbackOptions{
		Title:      title,
		Subtitle:   subtitle,
		URL:        targetURL,
		LocalPath:  localPath,
		Reason:     reason,
		Dark:       dark,
		OnRetry:    onRetry,
		OnOpenURL:  h.openExternalCallback(c),
		OnOpenPath: h.openPathCallback(),
	})
}

func (h *WebHost) openExternalCallback(c *ui.Context) func(string) {
	fn := OpenExternal
	if h != nil {
		h.mu.Lock()
		if h.openExternalFn != nil {
			fn = h.openExternalFn
		}
		h.mu.Unlock()
	}
	return func(u string) { _ = fn(u, c) }
}

func (h *WebHost) openPathCallback() func(string) {
	fn := OpenPath
	if h != nil {
		h.mu.Lock()
		if h.openPathFn != nil {
			fn = h.openPathFn
		}
		h.mu.Unlock()
	}
	return func(p string) { _ = fn(p) }
}

func syncSessionCookie(baseURL, token string) (ok bool) {
	if !mygo.App.IsReady() || baseURL == "" || token == "" {
		return false
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	defer func() {
		if r := recover(); r != nil {
			ok = false
		}
	}()
	err = mygo.Cookies.Set(mygo.Cookie{
		Name:     "astrorder_session",
		Value:    token,
		Domain:   strings.ToLower(parsed.Hostname()),
		Path:     "/",
		Secure:   strings.EqualFold(parsed.Scheme, "https"),
		HTTPOnly: true,
		SameSite: mygo.CookieSameSiteLax,
	})
	return err == nil
}
