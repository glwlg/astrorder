package mobile

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"astrorder.dev/mygo/internal/api"
)

const (
	mobVoiceMaxPreReadyFrames = 120
	mobVoiceMaxBackupPCMBytes = 4 * 1024 * 1024 // ~2 min of 16kHz mono PCM16 for HTTP fallback
	mobVoiceReadyTimeout      = 8 * time.Second
	mobVoiceFinalizeTimeout   = 6 * time.Second
)

type mobileVoiceStreamCallbacks struct {
	onRecording  func()
	onLevel      func(level float32)
	onTranscript func(text string)
	onDone       func(text string)
	onError      func(msg string)
}

type mobileVoiceStreamController struct {
	client *api.Client
	cb     mobileVoiceStreamCallbacks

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
}

func startMobileVoiceStream(cl *api.Client, cb mobileVoiceStreamCallbacks) (*mobileVoiceStreamController, error) {
	if cl == nil {
		return nil, fmt.Errorf("未连接到星序服务端，无法启用实时语音识别")
	}
	base, _ := cl.Endpoint()
	if strings.TrimSpace(base) == "" {
		base = voiceOriginFallback()
	}
	if strings.TrimSpace(base) == "" {
		return nil, fmt.Errorf("请先配置星序服务端地址后再使用语音输入")
	}

	ctx, cancel := context.WithCancel(context.Background())
	ctrl := &mobileVoiceStreamController{
		client:    cl,
		cb:        cb,
		ctx:       ctx,
		cancelCtx: cancel,
		sendCh:    make(chan []byte, 160),
	}

	// Start capturing microphone PCM16 immediately into a bounded ring buffer so
	// zero syllables are dropped while the WebSocket & STT sidecar handshake completes.
	stopCap, err := startPlatformVoiceCapture(voiceCaptureCallbacks{
		onRecording: func() {
			if ctrl.cb.onRecording != nil {
				ctrl.cb.onRecording()
			}
		},
		onPCM: func(pcm16 []byte) {
			ctrl.handleIncomingPCM(pcm16)
		},
		onError: func(msg string) {
			ctrl.fail(msg)
		},
	})
	if err != nil {
		cancel()
		return nil, err
	}

	ctrl.mu.Lock()
	if ctrl.closed {
		ctrl.mu.Unlock()
		stopCap()
		return ctrl, nil
	}
	ctrl.stopCaptureFn = stopCap
	ctrl.mu.Unlock()

	go ctrl.runSocket()
	return ctrl, nil
}

func (c *mobileVoiceStreamController) handleIncomingPCM(pcm16 []byte) {
	if len(pcm16) == 0 {
		return
	}
	if c.cb.onLevel != nil {
		c.cb.onLevel(computePCM16RMSLevel(pcm16))
	}

	cp := append([]byte(nil), pcm16...)
	c.mu.Lock()
	if c.closed || c.audioStopped {
		c.mu.Unlock()
		return
	}
	if c.backupPCM.Len()+len(cp) <= mobVoiceMaxBackupPCMBytes {
		_, _ = c.backupPCM.Write(cp)
	}
	if c.wsReady {
		c.mu.Unlock()
		select {
		case c.sendCh <- cp:
		default:
			// Drop oldest frame if network stalls rather than blocking the iOS audio render thread.
		}
		return
	}
	if len(c.pendingFrames) >= mobVoiceMaxPreReadyFrames {
		c.pendingFrames = c.pendingFrames[1:]
	}
	c.pendingFrames = append(c.pendingFrames, cp)
	c.mu.Unlock()
}

func (c *mobileVoiceStreamController) stopAudioOnly() {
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

func (c *mobileVoiceStreamController) Stop() {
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

func (c *mobileVoiceStreamController) Cancel() {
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

func (c *mobileVoiceStreamController) finishDone(text string) {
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

func (c *mobileVoiceStreamController) fail(msg string) {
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

func (c *mobileVoiceStreamController) buildStreamWSURL() (string, http.Header, error) {
	base, tok := c.client.Endpoint()
	if strings.TrimSpace(base) == "" {
		base = voiceOriginFallback()
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return "", nil, fmt.Errorf("无效的星序服务端地址")
	}
	if strings.EqualFold(u.Scheme, "https") {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/audio/local-stream"
	q := u.Query()
	hdr := http.Header{}
	if tok != "" {
		tCtx, tCancel := context.WithTimeout(c.ctx, 3*time.Second)
		ticket, tErr := c.client.IssueWSTicket(tCtx)
		tCancel()
		if tErr == nil && ticket != "" {
			q.Set("ticket", ticket)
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

func (c *mobileVoiceStreamController) runSocket() {
	wsURL, hdr, err := c.buildStreamWSURL()
	if err != nil {
		c.handleWSFailure(err.Error())
		return
	}

	dialCtx, dialCancel := context.WithTimeout(c.ctx, mobVoiceReadyTimeout)
	conn, _, err := websocket.Dial(dialCtx, wsURL, voiceWSDialOptions(hdr))
	dialCancel()
	if err != nil {
		c.handleWSFailure("无法连接实时语音识别服务：" + err.Error())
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

	readyTimer := time.AfterFunc(mobVoiceReadyTimeout, func() {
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
			c.handleWSFailure("本地流式听写连接已断开。")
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

			// Flush pre-ready ring buffer in order before starting live frame pump.
			for _, frame := range buffered {
				wCtx, wCancel := context.WithTimeout(c.ctx, 3*time.Second)
				wErr := conn.Write(wCtx, websocket.MessageBinary, frame)
				wCancel()
				if wErr != nil {
					break
				}
			}
			if needStop {
				go c.sendStopAndAwaitDone(conn)
			} else {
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
				errText = "本地流式听写失败。"
			}
			c.handleWSFailure(errText)
			return
		}
	}
}

func (c *mobileVoiceStreamController) pumpBinaryFrames(conn *websocket.Conn, stopCh <-chan struct{}) {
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

func (c *mobileVoiceStreamController) sendStopAndAwaitDone(conn *websocket.Conn) {
	// Drain any queued binary frames already captured before sending stop.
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
sendStop:
	wCtx, wCancel := context.WithTimeout(c.ctx, 3*time.Second)
	_ = conn.Write(wCtx, websocket.MessageText, []byte(`{"type":"stop"}`))
	wCancel()

	// Safety deadline so release never hangs indefinitely if server misses "done".
	time.AfterFunc(mobVoiceFinalizeTimeout, func() {
		c.mu.Lock()
		closed := c.closed
		latest := c.latestText
		c.mu.Unlock()
		if !closed {
			c.finishDone(latest)
		}
	})
}

func (c *mobileVoiceStreamController) handleWSFailure(errMsg string) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	stopReq := c.stopRequested
	hasLatest := strings.TrimSpace(c.latestText) != ""
	latest := c.latestText
	// If local R2T2 isn't running yet, keep recording locally and transcribe via HTTP
	// POST /api/v1/audio/transcriptions (cloud Whisper) once the user releases!
	canFallback := strings.Contains(errMsg, "R2T2") || strings.Contains(errMsg, "听写插件未运行")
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

func (c *mobileVoiceStreamController) runHTTPTranscriptionFallback() {
	c.mu.Lock()
	pcm := append([]byte(nil), c.backupPCM.Bytes()...)
	c.mu.Unlock()

	if len(pcm) < 3200 { // < 0.1s audio
		c.fail("未识别到语音，请按住稍长一点再说话。")
		return
	}
	wav := encodePCM16MonoWAV(pcm, 16000)

	// Delegate to api.Client.TranscribeAudioFile so the multipart file part uses an explicit
	// Content-Type: audio/wav (avoiding HTTP 415 from CreateFormFile's application/octet-stream)
	// and reuses api.Client's proxy-aware HTTP client, Bearer token, and Origin header.
	reqCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	text, err := c.client.TranscribeAudioFile(reqCtx, "voice.wav", wav)
	if err != nil {
		var apiErr *api.APIError
		if errors.As(err, &apiErr) && strings.TrimSpace(apiErr.Detail) != "" {
			c.fail(strings.TrimSpace(apiErr.Detail))
		} else {
			c.fail("语音识别请求失败：" + err.Error())
		}
		return
	}
	c.finishDone(text)
}

func encodePCM16MonoWAV(pcm16 []byte, sampleRate uint32) []byte {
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

func computePCM16RMSLevel(pcm16 []byte) float32 {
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
	// Boost gentle speech RMS (~0.02..0.25) into lively 0.08..1.0 bar animation range.
	level := float32(rms * 4.2)
	if level < 0 {
		level = 0
	}
	if level > 1 {
		level = 1
	}
	return level
}
