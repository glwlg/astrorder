//go:build js

package chat

import (
	"net/http"
	"strings"
	"syscall/js"

	"github.com/coder/websocket"
)

func pcVoiceDialOptions(_ http.Header) *websocket.DialOptions {
	// Browser WebSocket API does not allow custom headers; auth uses ticket query param or cookies.
	return nil
}

func pcVoiceWSOriginFallback() (origin string) {
	defer func() {
		if recover() != nil {
			origin = ""
		}
	}()
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	orig := loc.Get("origin")
	if orig.IsUndefined() || orig.IsNull() {
		return ""
	}
	return strings.TrimRight(orig.String(), "/")
}
