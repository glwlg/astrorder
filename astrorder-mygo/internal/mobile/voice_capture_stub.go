//go:build !ios && !js

package mobile

import (
	"errors"
	"net/http"
	"sync"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/netproxy"
)

func voiceOriginFallback() string {
	return ""
}

func preparePlatformVoiceGesture() {}

func releaseUnusedPlatformVoiceGesture() {}

func voiceWSDialOptions(hdr http.Header) *websocket.DialOptions {
	opts := &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: netproxy.Transport().Clone()},
	}
	if len(hdr) > 0 {
		opts.HTTPHeader = hdr
	}
	return opts
}

type voiceCaptureCallbacks struct {
	onPCM       func(pcm16 []byte)
	onRecording func()
	onError     func(msg string)
}

var (
	voiceCaptureTestMu      sync.RWMutex
	testVoiceCaptureFactory func(cb voiceCaptureCallbacks) (stop func(), err error)
)

func setTestVoiceCaptureFactory(fn func(cb voiceCaptureCallbacks) (stop func(), err error)) func() {
	voiceCaptureTestMu.Lock()
	prev := testVoiceCaptureFactory
	testVoiceCaptureFactory = fn
	voiceCaptureTestMu.Unlock()
	return func() {
		voiceCaptureTestMu.Lock()
		testVoiceCaptureFactory = prev
		voiceCaptureTestMu.Unlock()
	}
}

func startPlatformVoiceCapture(cb voiceCaptureCallbacks) (stop func(), err error) {
	voiceCaptureTestMu.RLock()
	fn := testVoiceCaptureFactory
	voiceCaptureTestMu.RUnlock()
	if fn != nil {
		return fn(cb)
	}
	return nil, errors.New("当前桌面模拟器环境未接入原生麦克风，请在 iOS 真机或 Web 浏览器中使用实时语音输入")
}
