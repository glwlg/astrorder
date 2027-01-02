//go:build js && wasm

package api

import (
	"net/http"
	"net/url"
	"strings"
	"syscall/js"

	"github.com/coder/websocket"
)

const allowRelativeBaseURL = true

func safeReadBrowserLocation() (search, origin string) {
	defer func() {
		if recover() != nil {
			search = ""
			origin = ""
		}
	}()
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return "", ""
	}
	if s := loc.Get("search"); s.Type() == js.TypeString {
		search = s.String()
	}
	if o := loc.Get("origin"); o.Type() == js.TypeString {
		origin = strings.TrimRight(strings.TrimSpace(o.String()), "/")
	}
	return search, origin
}

func safeReadLocalStorageItem(key string) (val string) {
	defer func() {
		if recover() != nil {
			val = ""
		}
	}()
	ls := js.Global().Get("localStorage")
	if ls.IsUndefined() || ls.IsNull() {
		return ""
	}
	v := ls.Call("getItem", key)
	if v.IsNull() || v.IsUndefined() || v.Type() != js.TypeString {
		return ""
	}
	return strings.TrimSpace(v.String())
}

func scrubTokenQueryParamFromURL() {
	defer func() { _ = recover() }()
	win := js.Global().Get("window")
	if win.IsUndefined() || win.IsNull() {
		return
	}
	loc := win.Get("location")
	hist := win.Get("history")
	if loc.IsUndefined() || loc.IsNull() || hist.IsUndefined() || hist.IsNull() {
		return
	}
	rawSearch := ""
	if s := loc.Get("search"); s.Type() == js.TypeString {
		rawSearch = s.String()
	}
	q, err := url.ParseQuery(strings.TrimPrefix(rawSearch, "?"))
	if err != nil || !q.Has("token") {
		return
	}
	q.Del("token")
	nextPath := "/"
	if p := loc.Get("pathname"); p.Type() == js.TypeString && p.String() != "" {
		nextPath = p.String()
	}
	if enc := q.Encode(); enc != "" {
		nextPath += "?" + enc
	}
	if h := loc.Get("hash"); h.Type() == js.TypeString && h.String() != "" {
		nextPath += h.String()
	}
	hist.Call("replaceState", nil, "", nextPath)
}

// DiscoverConfig resolves the backend URL and optional token in browser WASM builds:
// - Defaults to same-origin relative requests ("") so reverse-proxied deployments work zero-config.
// - Supports ?api=<url> (or ?backend=<url>) strictly limited to same-origin or loopback addresses.
// - Reads optional ?token=<tok> and scrubs it from browser history; otherwise falls back to
//   localStorage ("astrorder:token" / "astrorder_token") with panic recovery.
func DiscoverConfig() Config {
	search, origin := safeReadBrowserLocation()
	cfg, hadQueryToken := DiscoverBrowserConfig(search, origin, safeReadLocalStorageItem)
	if hadQueryToken {
		scrubTokenQueryParamFromURL()
	}
	return cfg
}

func defaultHTTPClient() *http.Client {
	// Go's net/http under js/wasm automatically routes requests through browser fetch().
	// Per-request context deadlines (with a 25s fallback in Client.doRaw) bound each call
	// without truncating long-running LLM summarization or audio transcription requests.
	return &http.Client{}
}

func wsDialOptions(_, _ string) *websocket.DialOptions {
	// Browser WebSocket constructor does not accept custom headers; auth uses ticket/token query params or cookies.
	return nil
}

func browserOriginFallback() string {
	_, origin := safeReadBrowserLocation()
	return origin
}

// PlatformTag returns a short human-readable platform identifier.
func PlatformTag() string {
	return "Web · wasm/webgl2"
}
