//go:build ios

package mobile

/*
#include <stdint.h>

typedef void (*astrorder_pcm_cb_t)(uint8_t *data, int32_t len);
typedef void (*astrorder_state_cb_t)(int32_t code, char *msg);

extern int32_t astrorder_ios_voice_start(astrorder_pcm_cb_t pcm_cb, astrorder_state_cb_t state_cb);
extern void astrorder_ios_voice_stop(void);

extern void astrorderGoVoicePCMBridge(uint8_t *data, int32_t len);
extern void astrorderGoVoiceStateBridge(int32_t code, char *msg);
*/
import "C"

import (
	"fmt"
	"net/http"
	"sync"
	"unsafe"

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
	iosVoiceMu     sync.RWMutex
	iosVoiceActive *voiceCaptureCallbacks
)

//export astrorderGoVoicePCMBridge
func astrorderGoVoicePCMBridge(data *C.uint8_t, length C.int32_t) {
	if data == nil || length <= 0 {
		return
	}
	iosVoiceMu.RLock()
	cb := iosVoiceActive
	iosVoiceMu.RUnlock()
	if cb == nil || cb.onPCM == nil {
		return
	}
	buf := C.GoBytes(unsafe.Pointer(data), C.int(length))
	cb.onPCM(buf)
}

//export astrorderGoVoiceStateBridge
func astrorderGoVoiceStateBridge(code C.int32_t, msg *C.char) {
	iosVoiceMu.RLock()
	cb := iosVoiceActive
	iosVoiceMu.RUnlock()
	if cb == nil {
		return
	}
	text := ""
	if msg != nil {
		text = C.GoString(msg)
	}
	switch int(code) {
	case 1:
		if cb.onRecording != nil {
			cb.onRecording()
		}
	case -1:
		if cb.onError != nil {
			if text == "" {
				text = "请在 iOS 设置中允许星序访问麦克风"
			}
			cb.onError(text)
		}
	case -2:
		if cb.onError != nil {
			if text == "" {
				text = "启动麦克风失败，请重试"
			}
			cb.onError(text)
		}
	}
}

func startPlatformVoiceCapture(cb voiceCaptureCallbacks) (stop func(), err error) {
	active := &cb
	iosVoiceMu.Lock()
	iosVoiceActive = active
	iosVoiceMu.Unlock()

	if rc := C.astrorder_ios_voice_start(
		C.astrorder_pcm_cb_t(C.astrorderGoVoicePCMBridge),
		C.astrorder_state_cb_t(C.astrorderGoVoiceStateBridge),
	); rc != 0 {
		iosVoiceMu.Lock()
		if iosVoiceActive == active {
			iosVoiceActive = nil
		}
		iosVoiceMu.Unlock()
		return nil, fmt.Errorf("启动 iOS 麦克风采集失败 (code=%d)", int(rc))
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			iosVoiceMu.Lock()
			isOwner := (iosVoiceActive == active)
			if isOwner {
				iosVoiceActive = nil
			}
			iosVoiceMu.Unlock()
			if isOwner {
				C.astrorder_ios_voice_stop()
			}
		})
	}, nil
}
