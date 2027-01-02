//go:build js && wasm

package mobile

import (
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"strings"
	"sync"
	"syscall/js"

	"github.com/coder/websocket"
)

func voiceOriginFallback() string {
	loc := js.Global().Get("location")
	if loc.IsUndefined() || loc.IsNull() {
		return ""
	}
	return strings.TrimRight(loc.Get("origin").String(), "/")
}

func voiceWSDialOptions(_ http.Header) *websocket.DialOptions {
	return nil
}

type voiceCaptureCallbacks struct {
	onPCM       func(pcm16 []byte)
	onRecording func()
	onError     func(msg string)
}

var (
	wasmVoiceGestureMu  sync.Mutex
	wasmPrewarmedActx   js.Value
)

func getAudioContextCtor() js.Value {
	ctor := js.Global().Get("AudioContext")
	if !ctor.Truthy() {
		ctor = js.Global().Get("webkitAudioContext")
	}
	return ctor
}

// preparePlatformVoiceGesture synchronously creates and resumes an AudioContext
// directly inside the browser pointerdown user gesture so iOS Safari unlocks
// Web Audio even when press-and-hold activates after a 350ms timer or async getUserMedia.
func preparePlatformVoiceGesture() {
	defer func() { _ = recover() }()
	ctor := getAudioContextCtor()
	if !ctor.Truthy() {
		return
	}
	wasmVoiceGestureMu.Lock()
	actx := wasmPrewarmedActx
	if actx.Truthy() && actx.Get("state").String() == "closed" {
		actx = js.Undefined()
		wasmPrewarmedActx = js.Undefined()
	}
	if !actx.Truthy() {
		actx = ctor.New()
		wasmPrewarmedActx = actx
	}
	wasmVoiceGestureMu.Unlock()

	if actx.Truthy() && actx.Get("state").String() == "suspended" {
		actx.Call("resume")
	}
}

// releaseUnusedPlatformVoiceGesture closes any prewarmed AudioContext that was
// created on pointerdown for a quick tap that did not start recording.
func releaseUnusedPlatformVoiceGesture() {
	defer func() { _ = recover() }()
	wasmVoiceGestureMu.Lock()
	actx := wasmPrewarmedActx
	wasmPrewarmedActx = js.Undefined()
	wasmVoiceGestureMu.Unlock()

	if actx.Truthy() && actx.Get("state").String() != "closed" {
		actx.Call("close")
	}
}

func takeOrCreateAudioContext(ctor js.Value) js.Value {
	wasmVoiceGestureMu.Lock()
	actx := wasmPrewarmedActx
	wasmPrewarmedActx = js.Undefined()
	wasmVoiceGestureMu.Unlock()

	if actx.Truthy() && actx.Get("state").String() != "closed" {
		if actx.Get("state").String() == "suspended" {
			actx.Call("resume")
		}
		return actx
	}
	actx = ctor.New()
	if actx.Truthy() && actx.Get("state").String() == "suspended" {
		actx.Call("resume")
	}
	return actx
}

func downsampleFloat32ToPCM16(samples []float32, inputRate float64) []byte {
	if len(samples) == 0 || inputRate <= 0 {
		return nil
	}
	const targetRate = 16000.0
	if inputRate <= targetRate {
		out := make([]byte, len(samples)*2)
		for i, v := range samples {
			s := math.Max(-1, math.Min(1, float64(v)))
			var i16 int16
			if s < 0 {
				i16 = int16(s * 32768)
			} else {
				i16 = int16(s * 32767)
			}
			binary.LittleEndian.PutUint16(out[i*2:], uint16(i16))
		}
		return out
	}
	ratio := inputRate / targetRate
	outLen := int(math.Floor(float64(len(samples)) / ratio))
	if outLen <= 0 {
		return nil
	}
	out := make([]byte, outLen*2)
	for t := 0; t < outLen; t++ {
		start := int(math.Floor(float64(t) * ratio))
		end := int(math.Floor(float64(t+1) * ratio))
		if end > len(samples) {
			end = len(samples)
		}
		if end <= start {
			end = start + 1
		}
		var sum float64
		for i := start; i < end && i < len(samples); i++ {
			sum += float64(samples[i])
		}
		avg := math.Max(-1, math.Min(1, sum/float64(end-start)))
		var i16 int16
		if avg < 0 {
			i16 = int16(avg * 32768)
		} else {
			i16 = int16(avg * 32767)
		}
		binary.LittleEndian.PutUint16(out[t*2:], uint16(i16))
	}
	return out
}

func stopMediaTracks(media js.Value) {
	if !media.Truthy() {
		return
	}
	tracks := media.Call("getTracks")
	for i := 0; i < tracks.Length(); i++ {
		tracks.Index(i).Call("stop")
	}
}

func startPlatformVoiceCapture(cb voiceCaptureCallbacks) (stop func(), err error) {
	nav := js.Global().Get("navigator")
	if !nav.Truthy() || !nav.Get("mediaDevices").Truthy() || !nav.Get("mediaDevices").Get("getUserMedia").Truthy() {
		releaseUnusedPlatformVoiceGesture()
		return nil, errors.New("当前浏览器不支持麦克风采集（需 HTTPS 或本地访问）")
	}
	audioCtxCtor := getAudioContextCtor()
	if !audioCtxCtor.Truthy() {
		releaseUnusedPlatformVoiceGesture()
		return nil, errors.New("当前浏览器不支持 Web Audio 采集")
	}

	// Acquire or construct+resume AudioContext synchronously before awaiting getUserMedia
	// so iOS Safari preserves user-gesture activation instead of suspending the audio graph.
	actx := takeOrCreateAudioContext(audioCtxCtor)
	u8Ctor := js.Global().Get("Uint8Array")

	var (
		mu                 sync.Mutex
		stopped            bool
		streamObj          js.Value
		ctxObj             = actx
		procObj            js.Value
		srcObj             js.Value
		muteObj            js.Value
		procFn             js.Func
		thenFn             js.Func
		catchFn            js.Func
		releasePromiseOnce sync.Once
	)

	// Promise callbacks MUST only be released once the Promise settles (inside thenFn/catchFn),
	// never prematurely during cleanup(), otherwise a late resolve/reject panics the WASM runtime
	// and leaks the browser MediaStreamTrack.
	releasePromiseFns := func() {
		releasePromiseOnce.Do(func() {
			if thenFn.Value.Truthy() {
				thenFn.Release()
			}
			if catchFn.Value.Truthy() {
				catchFn.Release()
			}
		})
	}

	cleanup := func() {
		defer func() { _ = recover() }()
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		stopped = true
		p := procObj
		s := srcObj
		m := muteObj
		c := ctxObj
		st := streamObj
		pf := procFn
		procObj, srcObj, muteObj, ctxObj, streamObj = js.Undefined(), js.Undefined(), js.Undefined(), js.Undefined(), js.Undefined()
		procFn = js.Func{}
		mu.Unlock()

		if p.Truthy() {
			p.Set("onaudioprocess", js.Null())
			p.Call("disconnect")
		}
		if s.Truthy() {
			s.Call("disconnect")
		}
		if m.Truthy() {
			m.Call("disconnect")
		}
		stopMediaTracks(st)
		if c.Truthy() && c.Get("state").String() != "closed" {
			c.Call("close")
		}
		if pf.Value.Truthy() {
			pf.Release()
		}
	}

	constraints := js.Global().Get("Object").New()
	constraints.Set("audio", true)
	promise := nav.Get("mediaDevices").Call("getUserMedia", constraints)

	var (
		rawBuf []byte
		f32Buf []float32
	)

	thenFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer releasePromiseFns()
		if len(args) == 0 || !args[0].Truthy() {
			return nil
		}
		media := args[0]
		mu.Lock()
		if stopped {
			mu.Unlock()
			stopMediaTracks(media)
			return nil
		}
		streamObj = media
		curCtx := ctxObj
		if !curCtx.Truthy() || curCtx.Get("state").String() == "closed" {
			curCtx = audioCtxCtor.New()
			ctxObj = curCtx
		}
		if curCtx.Get("state").String() == "suspended" {
			curCtx.Call("resume")
		}
		sampleRate := curCtx.Get("sampleRate").Float()
		src := curCtx.Call("createMediaStreamSource", media)
		proc := curCtx.Call("createScriptProcessor", 4096, 1, 1)
		mute := curCtx.Call("createGain")
		mute.Get("gain").Set("value", 0)
		srcObj, procObj, muteObj = src, proc, mute

		procFn = js.FuncOf(func(_ js.Value, evArgs []js.Value) any {
			mu.Lock()
			isStopped := stopped
			mu.Unlock()
			if isStopped || len(evArgs) == 0 {
				return nil
			}
			chData := evArgs[0].Get("inputBuffer").Call("getChannelData", 0)
			n := chData.Length()
			if n <= 0 {
				return nil
			}
			byteLen := n * 4
			if len(rawBuf) < byteLen {
				rawBuf = make([]byte, byteLen)
			}
			if len(f32Buf) < n {
				f32Buf = make([]float32, n)
			}
			// Bulk copy Float32Array backing bytes in a single JS->WASM transfer instead of
			// per-sample chData.Index(i).Float() (~49k boundary crossings/sec).
			u8View := u8Ctor.New(chData.Get("buffer"), chData.Get("byteOffset"), byteLen)
			copied := js.CopyBytesToGo(rawBuf[:byteLen], u8View)
			count := copied / 4
			if count <= 0 {
				return nil
			}
			for i := 0; i < count; i++ {
				f32Buf[i] = math.Float32frombits(binary.LittleEndian.Uint32(rawBuf[i*4:]))
			}
			pcm := downsampleFloat32ToPCM16(f32Buf[:count], sampleRate)
			if len(pcm) > 0 && cb.onPCM != nil {
				cb.onPCM(pcm)
			}
			return nil
		})
		proc.Set("onaudioprocess", procFn)
		src.Call("connect", proc)
		proc.Call("connect", mute)
		mute.Call("connect", curCtx.Get("destination"))
		mu.Unlock()

		if cb.onRecording != nil {
			cb.onRecording()
		}
		return nil
	})

	catchFn = js.FuncOf(func(_ js.Value, args []js.Value) any {
		defer releasePromiseFns()
		mu.Lock()
		wasStopped := stopped
		mu.Unlock()
		msg := "无法访问麦克风，请检查浏览器权限"
		if len(args) > 0 && args[0].Truthy() {
			if m := args[0].Get("message"); m.Truthy() && m.String() != "" {
				msg = "无法访问麦克风：" + m.String()
			}
		}
		cleanup()
		if !wasStopped && cb.onError != nil {
			cb.onError(msg)
		}
		return nil
	})

	promise.Call("then", thenFn).Call("catch", catchFn)
	return cleanup, nil
}
