//go:build !js

package chat

import (
	"net/http"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/netproxy"
)

func pcVoiceDialOptions(hdr http.Header) *websocket.DialOptions {
	opts := &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: netproxy.Transport().Clone()},
	}
	if len(hdr) > 0 {
		opts.HTTPHeader = hdr
	}
	return opts
}

func pcVoiceWSOriginFallback() string {
	return ""
}
