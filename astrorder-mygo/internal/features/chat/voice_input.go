package chat

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/plugins/audiocapture"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const (
	pcVoiceMaxPreReadyFrames = 120
	pcVoiceMaxBackupPCMBytes = 4 * 1024 * 1024 // ~2 min of 16kHz mono PCM16 for HTTP transcription fallback
	pcVoiceReadyTimeout      = 8 * time.Second
	pcVoiceFinalizeTimeout   = 6 * time.Second
)

const (
	voiceStateIdle         = "idle"
	voiceStateConnecting   = "connecting"
	voiceStateRecording    = "recording"
	voiceStateTranscribing = "transcribing"
)

type pcVoiceCaptureCallbacks struct {
	onPCM   func(pcm16 []byte, level float32)
	onError func(msg string)
}

type pcVoiceStreamCallbacks struct {
	onRecording  func()
	onLevel      func(level float32)
	onTranscript func(text string)
	onDone       func(text string)
	onError      func(msg string)
}

type pcVoiceStreamController struct {
	client      *api.Client
	companionID string
	cb          pcVoiceStreamCallbacks

	mu              sync.Mutex
	closed          bool
	audioStopped    bool
	wsReady         bool
	stopPending     bool
	stopRequested   bool
	wsFailedForHTTP bool
	latestText      string
	pendingFrames   [][]byte
	backupPCM       bytes.Buffer
	stopCaptureFn   func()
	conn            *websocket.Conn
	ctx             context.Context
	cancelCtx       context.CancelFunc
	sendCh          chan []byte
	doneOnce        sync.Once
	lastLevelAt     time.Time
}

func startPCVoiceCapture(cb pcVoiceCaptureCallbacks) (stop func(), err error) {
	pcmScratch := make([]byte, 0, 4096)
	rec, err := audiocapture.Open(audiocapture.Options{
		Format:        audiocapture.PresetSpeech,
		FrameDuration: 40 * time.Millisecond,
		HighPass:      true,
		OnSamples: func(samples []float32, info audiocapture.FrameInfo) {
			if len(samples) == 0 {
				return
			}
			need := len(samples) * 2
			if cap(pcmScratch) < need {
				pcmScratch = make([]byte, need)
			}
			buf := pcmScratch[:need]
			n := audiocapture.Float32ToPCM16(buf, samples)
			if n <= 0 {
				return
			}
			rms := info.Level.RMS
			if rms <= 0 {
				rms = audiocapture.ComputeLevel(samples).RMS
			}
			lvl := rms * 4.5
			if lvl < 0 {
				lvl = 0
			}
			if lvl > 1 {
				lvl = 1
			}
			if cb.onPCM != nil {
				cb.onPCM(buf[:n], lvl)
			}
		},
		OnError: func(capErr error) {
			if capErr != nil && cb.onError != nil {
				cb.onError(friendlyVoiceCaptureError(capErr))
			}
		},
	})
	if err != nil {
		return nil, err
	}
	if err := rec.Start(); err != nil {
		_ = rec.Close()
		return nil, err
	}
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() {
			_ = rec.Stop()
			_ = rec.Close()
		})
	}, nil
}

func friendlyVoiceCaptureError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, audiocapture.ErrNoDevice), errors.Is(err, audiocapture.ErrDeviceNotFound):
		return "未检测到可用的麦克风设备，请检查麦克风连接或系统声音输入设置。"
	case errors.Is(err, audiocapture.ErrPermissionDenied):
		return "麦克风权限被拒绝，请在系统或浏览器设置中允许访问麦克风。"
	default:
		msg := strings.TrimSpace(err.Error())
		if msg == "" {
			return "无法开启麦克风，请检查音频设备后重试。"
		}
		return "无法开启麦克风：" + msg
	}
}

func pickOnlineVoiceCompanion(cl *api.Client) string {
	if cl == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	resp, err := cl.ListAudioCompanions(ctx)
	if err != nil || len(resp.Companions) == 0 {
		return ""
	}
	pref := strings.TrimSpace(resp.PreferredVoiceCompanionID)
	if pref != "" {
		for _, c := range resp.Companions {
			if c.ID == pref && c.MicSupported && !c.Capturing {
				return c.ID
			}
		}
	}
	for _, c := range resp.Companions {
		if c.MicSupported && !c.Capturing {
			return c.ID
		}
	}
	for _, c := range resp.Companions {
		if c.MicSupported {
			return c.ID
		}
	}
	return ""
}

func startPCVoiceStream(
	cl *api.Client,
	captureFn func(cb pcVoiceCaptureCallbacks) (stop func(), err error),
	cb pcVoiceStreamCallbacks,
) (*pcVoiceStreamController, error) {
	if cl == nil {
		return nil, errors.New("未连接到星序服务端，无法启用语音听写")
	}
	base, _ := cl.Endpoint()
	if strings.TrimSpace(base) == "" && runtime.GOOS != "js" {
		return nil, errors.New("请先配置星序服务端地址后再使用语音听写")
	}
	if captureFn == nil {
		captureFn = startPCVoiceCapture
	}

	ctx, cancel := context.WithCancel(context.Background())
	ctrl := &pcVoiceStreamController{
		client:    cl,
		cb:        cb,
		ctx:       ctx,
		cancelCtx: cancel,
		sendCh:    make(chan []byte, 160),
	}

	stopCap, capErr := captureFn(pcVoiceCaptureCallbacks{
		onPCM: func(pcm16 []byte, level float32) {
			ctrl.handleIncomingPCM(pcm16, level)
		},
		onError: func(msg string) {
			ctrl.fail(msg)
		},
	})
	if capErr != nil {
		// When local microphone hardware is absent, transparently fall back to an online
		// Remote Audio Companion microphone (matching frontend useVoiceInput.ts).
		if errors.Is(capErr, audiocapture.ErrNoDevice) || errors.Is(capErr, audiocapture.ErrDeviceNotFound) {
			if compID := pickOnlineVoiceCompanion(cl); compID != "" {
				ctrl.companionID = compID
				go ctrl.runSocket()
				return ctrl, nil
			}
		}
		cancel()
		return nil, errors.New(friendlyVoiceCaptureError(capErr))
	}

	ctrl.mu.Lock()
	if ctrl.closed {
		ctrl.mu.Unlock()
		stopCap()
		return ctrl, nil
	}
	ctrl.stopCaptureFn = stopCap
	ctrl.mu.Unlock()

	if ctrl.cb.onRecording != nil {
		ctrl.cb.onRecording()
	}
	go ctrl.runSocket()
	return ctrl, nil
}

func (c *pcVoiceStreamController) handleIncomingPCM(pcm16 []byte, level float32) {
	if len(pcm16) == 0 {
		return
	}
	if level <= 0 {
		level = computePCVoicePCM16RMS(pcm16)
	}
	now := time.Now()
	emitLevel := false
	cp := append([]byte(nil), pcm16...)

	c.mu.Lock()
	if c.closed || c.audioStopped {
		c.mu.Unlock()
		return
	}
	if now.Sub(c.lastLevelAt) >= 65*time.Millisecond {
		c.lastLevelAt = now
		emitLevel = true
	}
	if c.backupPCM.Len()+len(cp) <= pcVoiceMaxBackupPCMBytes {
		_, _ = c.backupPCM.Write(cp)
	}
	if c.wsReady {
		c.mu.Unlock()
		if emitLevel && c.cb.onLevel != nil {
			c.cb.onLevel(level)
		}
		select {
		case c.sendCh <- cp:
		default:
		}
		return
	}
	if len(c.pendingFrames) >= pcVoiceMaxPreReadyFrames {
		c.pendingFrames = c.pendingFrames[1:]
	}
	c.pendingFrames = append(c.pendingFrames, cp)
	c.mu.Unlock()

	if emitLevel && c.cb.onLevel != nil {
		c.cb.onLevel(level)
	}
}

func (c *pcVoiceStreamController) stopAudioOnly() {
	c.mu.Lock()
	if c.audioStopped {
		c.mu.Unlock()
		return
	}
	c.audioStopped = true
	stopCap := c.stopCaptureFn
	c.stopCaptureFn = nil
	c.mu.Unlock()

	if stopCap != nil {
		stopCap()
	}
}

func (c *pcVoiceStreamController) Stop() {
	c.stopAudioOnly()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.stopRequested = true
	wsReady := c.wsReady
	wsFailed := c.wsFailedForHTTP
	conn := c.conn
	if !wsReady && !wsFailed {
		c.stopPending = true
	}
	c.mu.Unlock()

	if wsFailed {
		go c.runHTTPTranscriptionFallback()
		return
	}
	if wsReady && conn != nil {
		go c.sendStopAndAwaitDone(conn)
	}
}

func (c *pcVoiceStreamController) Cancel() {
	c.stopAudioOnly()

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.pendingFrames = nil
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()

	if conn != nil {
		wCtx, wCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = conn.Write(wCtx, websocket.MessageText, []byte(`{"type":"cancel"}`))
		wCancel()
		_ = conn.Close(websocket.StatusNormalClosure, "cancelled")
	}
	c.cancelCtx()
}

func (c *pcVoiceStreamController) finishDone(text string) {
	c.doneOnce.Do(func() {
		c.stopAudioOnly()
		c.mu.Lock()
		c.closed = true
		if strings.TrimSpace(text) == "" {
			text = c.latestText
		}
		conn := c.conn
		c.conn = nil
		c.pendingFrames = nil
		c.mu.Unlock()

		if conn != nil {
			_ = conn.Close(websocket.StatusNormalClosure, "done")
		}
		c.cancelCtx()
		if c.cb.onDone != nil {
			c.cb.onDone(strings.TrimSpace(text))
		}
	})
}

func (c *pcVoiceStreamController) fail(msg string) {
	c.doneOnce.Do(func() {
		c.stopAudioOnly()
		c.mu.Lock()
		c.closed = true
		conn := c.conn
		c.conn = nil
		c.pendingFrames = nil
		c.mu.Unlock()

		if conn != nil {
			_ = conn.CloseNow()
		}
		c.cancelCtx()
		if c.cb.onError != nil {
			c.cb.onError(msg)
		}
	})
}

func (c *pcVoiceStreamController) buildStreamWSURL() (string, http.Header, error) {
	base, tok := c.client.Endpoint()
	base = strings.TrimSpace(base)
	if base == "" {
		base = pcVoiceWSOriginFallback()
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", nil, errors.New("无效的星序服务端地址")
	}
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/audio/local-stream"
	q := u.Query()
	if c.companionID != "" {
		q.Set("companion_id", c.companionID)
		q.Set("mode", "mic")
	}
	hdr := http.Header{}
	if tok != "" {
		tCtx, tCancel := context.WithTimeout(c.ctx, 3*time.Second)
		ticket, tErr := c.client.IssueWSTicket(tCtx)
		tCancel()
		if tErr == nil && ticket != "" {
			q.Set("ticket", ticket)
		} else if runtime.GOOS == "js" {
			return "", nil, errors.New("获取实时语音鉴权票据失败，请刷新页面或重新登录后重试。")
		} else {
			q.Set("token", tok)
		}
		hdr.Set("Authorization", "Bearer "+tok)
	}
	if u.Scheme == "wss" {
		hdr.Set("Origin", "https://"+u.Host)
	} else {
		hdr.Set("Origin", "http://"+u.Host)
	}
	u.RawQuery = q.Encode()
	return u.String(), hdr, nil
}

func (c *pcVoiceStreamController) runSocket() {
	wsURL, hdr, err := c.buildStreamWSURL()
	if err != nil {
		c.handleWSFailure(err.Error())
		return
	}

	dialCtx, dialCancel := context.WithTimeout(c.ctx, pcVoiceReadyTimeout)
	conn, _, err := websocket.Dial(dialCtx, wsURL, pcVoiceDialOptions(hdr))
	dialCancel()
	if err != nil {
		c.handleWSFailure("无法连接实时语音听写服务：" + err.Error())
		return
	}
	conn.SetReadLimit(2 << 20)

	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = conn.CloseNow()
		return
	}
	c.conn = conn
	c.mu.Unlock()

	readyTimer := time.AfterFunc(pcVoiceReadyTimeout, func() {
		c.mu.Lock()
		isReady := c.wsReady
		isClosed := c.closed
		c.mu.Unlock()
		if !isReady && !isClosed {
			_ = conn.CloseNow()
			c.handleWSFailure("本地流式听写连接超时，请重试。")
		}
	})
	defer readyTimer.Stop()

	writerStop := make(chan struct{})
	defer close(writerStop)

	for {
		mt, raw, rErr := conn.Read(c.ctx)
		if rErr != nil {
			c.mu.Lock()
			isClosed := c.closed
			stopReq := c.stopRequested
			latest := c.latestText
			c.mu.Unlock()
			if isClosed {
				return
			}
			if stopReq && strings.TrimSpace(latest) != "" {
				c.finishDone(latest)
				return
			}
			c.handleWSFailure("实时语音听写连接已断开。")
			return
		}
		if mt != websocket.MessageText || len(raw) == 0 {
			continue
		}
		var msg struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ready":
			readyTimer.Stop()
			c.mu.Lock()
			c.wsReady = true
			buffered := c.pendingFrames
			c.pendingFrames = nil
			needStop := c.stopPending
			c.stopPending = false
			c.mu.Unlock()

			if c.companionID != "" && c.cb.onRecording != nil {
				c.cb.onRecording()
			}
			if c.companionID == "" {
				for _, frame := range buffered {
					wCtx, wCancel := context.WithTimeout(c.ctx, 3*time.Second)
					wErr := conn.Write(wCtx, websocket.MessageBinary, frame)
					wCancel()
					if wErr != nil {
						break
					}
				}
			}
			if needStop {
				go c.sendStopAndAwaitDone(conn)
			} else if c.companionID == "" {
				go c.pumpBinaryFrames(conn, writerStop)
			}

		case "transcript":
			txt := strings.TrimSpace(msg.Text)
			c.mu.Lock()
			changed := txt != c.latestText
			c.latestText = txt
			c.mu.Unlock()
			if changed && c.cb.onTranscript != nil {
				c.cb.onTranscript(txt)
			}

		case "done":
			c.finishDone(msg.Text)
			return

		case "error":
			errText := strings.TrimSpace(msg.Message)
			if errText == "" {
				errText = "实时语音听写失败。"
			}
			c.handleWSFailure(errText)
			return
		}
	}
}

func (c *pcVoiceStreamController) pumpBinaryFrames(conn *websocket.Conn, stopCh <-chan struct{}) {
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-stopCh:
			return
		case frame := <-c.sendCh:
			if len(frame) == 0 {
				continue
			}
			wCtx, wCancel := context.WithTimeout(c.ctx, 3*time.Second)
			err := conn.Write(wCtx, websocket.MessageBinary, frame)
			wCancel()
			if err != nil {
				return
			}
		}
	}
}

func (c *pcVoiceStreamController) sendStopAndAwaitDone(conn *websocket.Conn) {
	if c.companionID == "" {
		for {
			select {
			case frame := <-c.sendCh:
				if len(frame) > 0 {
					wCtx, wCancel := context.WithTimeout(c.ctx, 2*time.Second)
					_ = conn.Write(wCtx, websocket.MessageBinary, frame)
					wCancel()
				}
			default:
				goto sendStop
			}
		}
	}
sendStop:
	wCtx, wCancel := context.WithTimeout(c.ctx, 3*time.Second)
	_ = conn.Write(wCtx, websocket.MessageText, []byte(`{"type":"stop"}`))
	wCancel()

	time.AfterFunc(pcVoiceFinalizeTimeout, func() {
		c.mu.Lock()
		closed := c.closed
		latest := c.latestText
		c.mu.Unlock()
		if !closed {
			c.finishDone(latest)
		}
	})
}

func (c *pcVoiceStreamController) handleWSFailure(errMsg string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	stopReq := c.stopRequested
	hasLatest := strings.TrimSpace(c.latestText) != ""
	latest := c.latestText
	// When recording locally (not companion-only) and local R2T2 streaming isn't available yet,
	// keep capturing PCM locally and fall back to HTTP POST /api/v1/audio/transcriptions on stop.
	canFallback := c.companionID == "" && !c.wsReady
	if canFallback && !c.audioStopped {
		c.wsFailedForHTTP = true
		if c.conn != nil {
			_ = c.conn.CloseNow()
			c.conn = nil
		}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()

	if stopReq && hasLatest {
		c.finishDone(latest)
		return
	}
	if canFallback && stopReq {
		go c.runHTTPTranscriptionFallback()
		return
	}
	c.fail(errMsg)
}

func (c *pcVoiceStreamController) runHTTPTranscriptionFallback() {
	c.mu.Lock()
	pcm := append([]byte(nil), c.backupPCM.Bytes()...)
	c.mu.Unlock()

	if len(pcm) < 3200 { // < 0.1s of 16kHz mono PCM16
		c.fail("未识别到语音，请点击后稍长一点再说话。")
		return
	}
	wav := encodePCVoicePCM16WAV(pcm, 16000)

	reqCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	text, err := c.client.TranscribeAudioFile(reqCtx, "voice.wav", wav)
	if err != nil {
		var apiErr *api.APIError
		if errors.As(err, &apiErr) && strings.TrimSpace(apiErr.Detail) != "" {
			c.fail("语音转写失败：" + strings.TrimSpace(apiErr.Detail))
		} else {
			c.fail("语音转写失败：" + err.Error())
		}
		return
	}
	c.finishDone(text)
}

func encodePCVoicePCM16WAV(pcm16 []byte, sampleRate uint32) []byte {
	dataSize := uint32(len(pcm16))
	buf := make([]byte, 44+len(pcm16))
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // Mono
	binary.LittleEndian.PutUint32(buf[24:28], sampleRate)
	binary.LittleEndian.PutUint32(buf[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)
	copy(buf[44:], pcm16)
	return buf
}

func computePCVoicePCM16RMS(pcm16 []byte) float32 {
	n := len(pcm16) / 2
	if n == 0 {
		return 0
	}
	var sumSq float64
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm16[i*2:]))
		f := float64(s) / 32768.0
		sumSq += f * f
	}
	rms := math.Sqrt(sumSq / float64(n))
	lvl := float32(rms * 4.5)
	if lvl < 0 {
		lvl = 0
	}
	if lvl > 1 {
		lvl = 1
	}
	return lvl
}

// applyVoiceTranscriptToInput merges incremental or final speech transcripts into the
// composer input without destroying pre-existing draft text (matching useVoiceInput.ts).
func applyVoiceTranscriptToInput(current, previousStream, transcript string) string {
	base := current
	if previousStream != "" && strings.HasSuffix(base, previousStream) {
		base = base[:len(base)-len(previousStream)]
		if transcript == "" && strings.HasSuffix(base, "\n") {
			base = base[:len(base)-1]
		}
	}
	if transcript == "" {
		return base
	}
	if previousStream == "" && strings.TrimSpace(base) != "" && !strings.HasSuffix(base, "\n") {
		return base + "\n" + transcript
	}
	return base + transcript
}

func (v *View) voiceSnapshot() (status string, level float32) {
	v.voiceMu.Lock()
	status = v.voiceStatus
	level = v.voiceLevel
	v.voiceMu.Unlock()
	if status == "" {
		status = voiceStateIdle
	}
	return status, level
}

func (v *View) toggleVoiceDictation() {
	if v == nil || v.store == nil {
		return
	}
	v.voiceMu.Lock()
	curStatus := v.voiceStatus
	if curStatus == "" {
		curStatus = voiceStateIdle
	}
	ctrl := v.voiceCtrl
	switch curStatus {
	case voiceStateRecording:
		v.voiceStatus = voiceStateTranscribing
		v.voiceLevel = 0
		v.voiceRecording = false
		v.voiceMu.Unlock()
		v.composerRev.Bump()
		if ctrl != nil {
			ctrl.Stop()
		}
		return
	case voiceStateConnecting, voiceStateTranscribing:
		v.voiceGen++
		v.voiceStatus = voiceStateIdle
		v.voiceLevel = 0
		v.voiceRecording = false
		v.voiceCtrl = nil
		v.voiceLastStream = ""
		v.voiceMu.Unlock()
		if ctrl != nil {
			ctrl.Cancel()
		}
		v.composerRev.Bump()
		return
	}

	var enabled bool
	var sessionKey string
	v.store.Read(func(st *state.State) {
		enabled = state.IsPluginEnabledInMap(st.EnabledPlugins, "voice-input")
		sessionKey = st.ActiveSessionKey
	})
	if !enabled {
		v.voiceMu.Unlock()
		v.store.PushToast("语音输入插件未启用，请在设置 → 插件中心开启", state.ToastWarning, 3500*time.Millisecond)
		v.composerRev.Bump()
		return
	}
	if v.client == nil {
		v.voiceMu.Unlock()
		v.store.PushToast("未连接到星序服务端，无法启用语音听写", state.ToastError, 3500*time.Millisecond)
		v.composerRev.Bump()
		return
	}
	base, _ := v.client.Endpoint()
	if strings.TrimSpace(base) == "" && runtime.GOOS != "js" {
		v.voiceMu.Unlock()
		v.store.PushToast("请先配置星序服务端地址后再使用语音听写", state.ToastError, 3500*time.Millisecond)
		v.composerRev.Bump()
		return
	}

	v.voiceGen++
	gen := v.voiceGen
	v.voiceStatus = voiceStateConnecting
	v.voiceLevel = 0
	v.voiceRecording = false
	v.voiceLastStream = ""
	v.voiceSessionKey = sessionKey
	captureFn := v.voiceCaptureStarter
	v.voiceMu.Unlock()
	v.composerRev.Bump()

	cl := v.client
	go func() {
		startedCtrl, err := startPCVoiceStream(cl, captureFn, pcVoiceStreamCallbacks{
			onRecording: func() {
				v.voiceMu.Lock()
				if v.voiceGen != gen {
					v.voiceMu.Unlock()
					return
				}
				v.voiceStatus = voiceStateRecording
				v.voiceRecording = true
				v.voiceMu.Unlock()
				v.composerRev.Notify()
			},
			onLevel: func(lvl float32) {
				v.voiceMu.Lock()
				if v.voiceGen != gen || v.voiceStatus != voiceStateRecording {
					v.voiceMu.Unlock()
					return
				}
				v.voiceLevel = lvl
				v.voiceMu.Unlock()
				v.composerRev.Notify()
			},
			onTranscript: func(text string) {
				v.applyVoiceTranscriptDelta(gen, text, false)
			},
			onDone: func(text string) {
				v.finishVoiceDictation(gen, text)
			},
			onError: func(msg string) {
				v.failVoiceDictation(gen, msg)
			},
		})
		if err != nil {
			v.failVoiceDictation(gen, err.Error())
			return
		}
		v.voiceMu.Lock()
		if v.voiceGen != gen {
			v.voiceMu.Unlock()
			startedCtrl.Cancel()
			return
		}
		v.voiceCtrl = startedCtrl
		v.voiceMu.Unlock()
	}()
}

func (v *View) applyVoiceTranscriptDelta(gen uint64, text string, isFinal bool) {
	v.voiceMu.Lock()
	if v.voiceGen != gen {
		v.voiceMu.Unlock()
		return
	}
	prevStream := v.voiceLastStream
	if text == prevStream && !isFinal {
		v.voiceMu.Unlock()
		return
	}
	targetSess := v.voiceSessionKey
	v.voiceLastStream = text
	v.voiceMu.Unlock()

	if v.store == nil {
		return
	}
	v.store.Update(func(st *state.State) {
		if targetSess != "" && st.ActiveSessionKey != targetSess {
			return
		}
		st.Composer.Input = applyVoiceTranscriptToInput(st.Composer.Input, prevStream, text)
	})
	v.composerRev.Notify()
}

func (v *View) finishVoiceDictation(gen uint64, finalText string) {
	v.voiceMu.Lock()
	if v.voiceGen != gen {
		v.voiceMu.Unlock()
		return
	}
	prevStream := v.voiceLastStream
	targetSess := v.voiceSessionKey
	v.voiceStatus = voiceStateIdle
	v.voiceLevel = 0
	v.voiceRecording = false
	v.voiceCtrl = nil
	v.voiceLastStream = ""
	v.voiceMu.Unlock()

	trimmed := strings.TrimSpace(finalText)
	if trimmed == "" && strings.TrimSpace(prevStream) == "" {
		if v.store != nil {
			v.store.PushToast("未识别到语音，请重试", state.ToastWarning, 2800*time.Millisecond)
		}
		v.composerRev.Notify()
		return
	}
	if trimmed != "" && trimmed != prevStream && v.store != nil {
		v.store.Update(func(st *state.State) {
			if targetSess != "" && st.ActiveSessionKey != targetSess {
				return
			}
			st.Composer.Input = applyVoiceTranscriptToInput(st.Composer.Input, prevStream, trimmed)
		})
	}
	v.pendingComposerFocus.Store(true)
	v.composerRev.Notify()
}

func (v *View) failVoiceDictation(gen uint64, msg string) {
	v.voiceMu.Lock()
	if v.voiceGen != gen {
		v.voiceMu.Unlock()
		return
	}
	v.voiceStatus = voiceStateIdle
	v.voiceLevel = 0
	v.voiceRecording = false
	v.voiceCtrl = nil
	v.voiceLastStream = ""
	v.voiceMu.Unlock()

	if v.store != nil {
		clean := strings.TrimSpace(msg)
		if clean == "" {
			clean = "语音听写失败，请重试"
		}
		v.store.PushToast(clean, state.ToastError, 4*time.Second)
	}
	v.composerRev.Notify()
}

func (v *View) cancelVoiceDictation() {
	if v == nil {
		return
	}
	v.voiceMu.Lock()
	ctrl := v.voiceCtrl
	wasActive := ctrl != nil || (v.voiceStatus != "" && v.voiceStatus != voiceStateIdle)
	v.voiceGen++
	v.voiceStatus = voiceStateIdle
	v.voiceLevel = 0
	v.voiceRecording = false
	v.voiceCtrl = nil
	v.voiceLastStream = ""
	v.voiceMu.Unlock()
	if ctrl != nil {
		ctrl.Cancel()
	}
	if wasActive {
		v.composerRev.Notify()
	}
}
