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

// DiscoverConfig resolves the backend URL and optional token in browser WASM builds:
// - Defaults to same-origin relative requests ("") so reverse-proxied deployments work zero-config.
// - Supports ?api=<url> (or ?backend=<url>) and ?token=<tok> query parameters.
// - Falls back to localStorage ("astrorder:token" / "astrorder_token").
func DiscoverConfig() Config {
	loc := js.Global().Get("location")
	search := ""
	if !loc.IsUndefined() && !loc.IsNull() {
		search = loc.Get("search").String()
	}
	baseURL := "" // empty => relative same-origin "/"
	token := ""
	if q, err := url.ParseQuery(strings.TrimPrefix(search, "?")); err == nil {
		if u := firstNonEmpty(q.Get("api"), q.Get("backend")); u != "" {
			baseURL = strings.TrimRight(strings.TrimSpace(u), "/")
		}
		if t := strings.TrimSpace(q.Get("token")); t != "" {
			token = t
		}
	}
	if token == "" {
		ls := js.Global().Get("localStorage")
		if !ls.IsUndefined() && !ls.IsNull() {
			for _, key := range []string{"astrorder:token", "astrorder_token"} {
				v := ls.Call("getItem", key)
				if !v.IsNull() && !v.IsUndefined() {
					if s := strings.TrimSpace(v.String()); s != "" {
						token = s
						break
					}
				}
			}
		}
	}
	return Config{
		BaseURL: baseURL,
		Token:   token,
	}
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
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	return strings.TrimRight(loc.Get("origin").String(), "/")
}

// PlatformTag returns a short human-readable platform identifier.
func PlatformTag() string {
	return "Web · wasm/webgl2"
}
