package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/audio"
	"astrorder.dev/app-server/internal/buildinfo"
	"github.com/coder/websocket"
)

type CompanionState string

const (
	StateUnconfigured CompanionState = "unconfigured"
	StateConnecting   CompanionState = "connecting"
	StateConnected    CompanionState = "connected"
	StateCapturing    CompanionState = "capturing"
	StateError        CompanionState = "error"
)

type StatusSnapshot struct {
	State                CompanionState `json:"state"`
	DeviceID             string         `json:"device_id"`
	DeviceName           string         `json:"device_name"`
	ServerURL            string         `json:"server_url"`
	HasToken             bool           `json:"has_token"`
	Connected            bool           `json:"connected"`
	Capturing            bool           `json:"capturing"`
	CaptureMode          string         `json:"capture_mode,omitempty"`
	LastError            string         `json:"last_error,omitempty"`
	RMS                  float64        `json:"rms"`
	SystemAudioSupported bool           `json:"system_audio_supported"`
	MicSupported         bool           `json:"mic_supported"`
	AutostartAvailable   bool           `json:"autostart_available"`
	AutostartEnabled     bool           `json:"autostart_enabled"`
	Version              string         `json:"version"`
}

type CaptureStarter func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error)

type CompanionAgent struct {
	configPath string
	captureFn  CaptureStarter
	onChange   func(StatusSnapshot)

	mu            sync.RWMutex
	cfg           CompanionConfig
	state         CompanionState
	capturing     bool
	captureMode   string
	lastError     string
	rmsBits       atomic.Uint64
	reconnectCh   chan struct{}
	connectedChMu sync.Mutex
	connectedWait []chan error
	stopOnce      sync.Once
	cancelRoot    context.CancelFunc
	done          chan struct{}
}

func NewCompanionAgent(configPath string, initial CompanionConfig, onChange func(StatusSnapshot)) *CompanionAgent {
	return &CompanionAgent{
		configPath:  configPath,
		captureFn:   audio.StartWASAPICapture,
		onChange:    onChange,
		cfg:         initial,
		state:       StateUnconfigured,
		reconnectCh: make(chan struct{}, 1),
		done:        make(chan struct{}),
	}
}

func (a *CompanionAgent) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	a.mu.Lock()
	a.cancelRoot = cancel
	a.mu.Unlock()

	go func() {
		defer close(a.done)
		a.runLoop(ctx)
	}()
}

func (a *CompanionAgent) Stop() {
	a.stopOnce.Do(func() {
		a.mu.RLock()
		cancel := a.cancelRoot
		a.mu.RUnlock()
		if cancel != nil {
			cancel()
		}
	})
	<-a.done
}

func (a *CompanionAgent) Config() CompanionConfig {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

func (a *CompanionAgent) ApplyConfig(cfg CompanionConfig, persist bool) error {
	if persist && a.configPath != "" {
		if err := saveConfig(a.configPath, cfg); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.cfg = cfg
	a.lastError = ""
	a.mu.Unlock()
	a.TriggerReconnect()
	return nil
}

func (a *CompanionAgent) TriggerReconnect() {
	select {
	case a.reconnectCh <- struct{}{}:
	default:
	}
}

// WaitConnected waits up to timeout for the next connection attempt result.
func (a *CompanionAgent) WaitConnected(timeout time.Duration) error {
	ch := make(chan error, 1)
	a.connectedChMu.Lock()
	a.connectedWait = append(a.connectedWait, ch)
	a.connectedChMu.Unlock()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-ch:
		return err
	case <-timer.C:
		return errors.New("连接超时，请检查星序地址、网络或访问令牌")
	}
}

func (a *CompanionAgent) notifyConnectResult(err error) {
	a.connectedChMu.Lock()
	waiters := a.connectedWait
	a.connectedWait = nil
	a.connectedChMu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- err:
		default:
		}
	}
}

func (a *CompanionAgent) Snapshot() StatusSnapshot {
	a.mu.RLock()
	cfg := a.cfg
	state := a.state
	capturing := a.capturing
	capMode := a.captureMode
	lastErr := a.lastError
	a.mu.RUnlock()

	autoAvail, autoEnabled := getAutostartStatus()
	return StatusSnapshot{
		State:                state,
		DeviceID:             cfg.DeviceID,
		DeviceName:           cfg.DeviceName,
		ServerURL:            cfg.ServerURL,
		HasToken:             strings.TrimSpace(cfg.Token) != "",
		Connected:            state == StateConnected || state == StateCapturing,
		Capturing:            capturing,
		CaptureMode:          capMode,
		LastError:            lastErr,
		RMS:                  math.Float64frombits(a.rmsBits.Load()),
		SystemAudioSupported: audio.IsSystemAudioCaptureSupported(),
		MicSupported:         true,
		AutostartAvailable:   autoAvail,
		AutostartEnabled:     autoEnabled,
		Version:              buildinfo.Version,
	}
}

func (a *CompanionAgent) setState(state CompanionState, capturing bool, captureMode, lastErr string) {
	a.mu.Lock()
	a.state = state
	a.capturing = capturing
	a.captureMode = captureMode
	a.lastError = lastErr
	a.mu.Unlock()
	if !capturing {
		a.rmsBits.Store(0)
	}
	if a.onChange != nil {
		a.onChange(a.Snapshot())
	}
}

func (a *CompanionAgent) runLoop(ctx context.Context) {
	backoff := time.Second
	const maxBackoff = 10 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		cfg := a.Config()
		if !cfg.IsConfigured() {
			a.setState(StateUnconfigured, false, "", "")
			select {
			case <-ctx.Done():
				return
			case <-a.reconnectCh:
				backoff = time.Second
				continue
			}
		}

		// Drain any queued reconnect signal before starting a fresh dial.
		select {
		case <-a.reconnectCh:
		default:
		}

		a.setState(StateConnecting, false, "", "")
		sessionCtx, sessionCancel := context.WithCancel(ctx)
		go func() {
			select {
			case <-sessionCtx.Done():
			case <-a.reconnectCh:
				sessionCancel()
			}
		}()

		connectedOnce, err := a.runSession(sessionCtx, cfg)
		sessionCancel()
		if ctx.Err() != nil {
			return
		}
		if connectedOnce {
			backoff = time.Second
		}
		errMsg := ""
		if err != nil && !errors.Is(err, context.Canceled) {
			errMsg = err.Error()
			log.Printf("[companion] disconnected: %v (retry in %s)", err, backoff)
		}
		a.setState(StateError, false, "", errMsg)

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-a.reconnectCh:
			timer.Stop()
			backoff = time.Second
		case <-timer.C:
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

func fetchWSTicket(ctx context.Context, serverURL, token string) (string, int, error) {
	norm := normalizeServerURL(serverURL)
	if norm == "" {
		return "", 0, errors.New("星序服务地址无效")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, norm+"/api/v1/auth/ws-ticket", nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", http.StatusUnauthorized, errors.New("访问令牌验证失败（401），请核对星序 Token")
	}
	if resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode, fmt.Errorf("ws-ticket status %d", resp.StatusCode)
	}
	var payload struct {
		Ticket string `json:"ticket"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", resp.StatusCode, err
	}
	return strings.TrimSpace(payload.Ticket), http.StatusOK, nil
}

func (a *CompanionAgent) runSession(ctx context.Context, cfg CompanionConfig) (bool, error) {
	wsURL, err := buildCompanionWSURL(cfg.ServerURL)
	if err != nil {
		a.notifyConnectResult(err)
		return false, err
	}

	// Many reverse proxies (Nginx/Cloudflare/FRP) strip the Authorization header on
	// HTTP/1.1 WebSocket Upgrade requests. Prefer a short-lived single-use ws-ticket
	// obtained over regular HTTPS POST, falling back to ?token=... when unavailable.
	ticket, ticketStatus, ticketErr := fetchWSTicket(ctx, cfg.ServerURL, cfg.Token)
	if ticketStatus == http.StatusUnauthorized {
		a.notifyConnectResult(ticketErr)
		return false, ticketErr
	}
	if ticket != "" {
		wsURL = appendQueryParam(wsURL, "ticket", ticket)
	} else {
		wsURL = appendQueryParam(wsURL, "token", cfg.Token)
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, 10*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Authorization": {"Bearer " + cfg.Token},
		},
	})
	dialCancel()
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			authErr := errors.New("访问令牌验证失败（401），请核对星序 Token")
			a.notifyConnectResult(authErr)
			return false, authErr
		}
		dialErr := fmt.Errorf("无法连接星序服务端：%w", err)
		a.notifyConnectResult(dialErr)
		return false, dialErr
	}
	defer conn.CloseNow()

	var writeMu sync.Mutex
	sendJSON := func(msg audio.CompanionControlMessage) error {
		data, mErr := json.Marshal(msg)
		if mErr != nil {
			return mErr
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
		defer wCancel()
		return conn.Write(wCtx, websocket.MessageText, data)
	}
	sendBinary := func(frame []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
		defer wCancel()
		return conn.Write(wCtx, websocket.MessageBinary, frame)
	}

	hostname, _ := os.Hostname()
	hello := audio.CompanionControlMessage{
		Type:                 "hello",
		ID:                   cfg.DeviceID,
		Name:                 cfg.DeviceName,
		Hostname:             hostname,
		Platform:             runtime.GOOS,
		Version:              buildinfo.Version,
		SystemAudioSupported: audio.IsSystemAudioCaptureSupported(),
		MicSupported:         true,
	}
	if err := sendJSON(hello); err != nil {
		a.notifyConnectResult(err)
		return false, fmt.Errorf("握手发送失败：%w", err)
	}

	helloReadCtx, helloReadCancel := context.WithTimeout(ctx, 8*time.Second)
	mt, rawWelcome, err := conn.Read(helloReadCtx)
	helloReadCancel()
	if err != nil || mt != websocket.MessageText {
		wErr := fmt.Errorf("未收到星序服务端握手确认：%v", err)
		a.notifyConnectResult(wErr)
		return false, wErr
	}
	var welcome audio.CompanionControlMessage
	if json.Unmarshal(rawWelcome, &welcome) != nil || welcome.Type != "welcome" {
		wErr := errors.New("服务端握手响应异常，请确认星序已更新到支持音频伴侣的版本")
		a.notifyConnectResult(wErr)
		return false, wErr
	}

	log.Printf("[companion] connected to %s as %q (%s)", cfg.ServerURL, cfg.DeviceName, cfg.DeviceID)
	a.setState(StateConnected, false, "", "")
	a.notifyConnectResult(nil)

	type localCapture struct {
		id     string
		seq    uint32
		cancel context.CancelFunc
		done   chan struct{}
	}
	var (
		capMu  sync.Mutex
		active *localCapture
	)

	stopActive := func(sendAck bool, reason string) {
		capMu.Lock()
		cur := active
		active = nil
		capMu.Unlock()
		if cur == nil {
			return
		}
		cur.cancel()
		<-cur.done
		a.setState(StateConnected, false, "", "")
		if sendAck {
			_ = sendJSON(audio.CompanionControlMessage{
				Type:       "capture_stopped",
				CaptureID:  cur.id,
				CaptureSeq: cur.seq,
				Reason:     reason,
			})
		}
	}
	defer stopActive(false, "")

	startCapture := func(captureID string, captureSeq uint32, mode string) {
		stopActive(false, "")

		capCtx, capCancel := context.WithCancel(ctx)
		pcmQueue := make(chan []byte, 256)
		enqueueFrame := func(track byte, pcm16 []byte) {
			if len(pcm16) == 0 {
				return
			}
			rms := audio.ComputePCM16RMS(pcm16)
			a.rmsBits.Store(math.Float64bits(rms))
			frame := audio.EncodeCompanionPCMFrame(track, captureSeq, pcm16)
			select {
			case pcmQueue <- frame:
			default:
				// Drop oldest-style overflow rather than stalling real-time WASAPI thread.
			}
		}

		reqMode := strings.ToLower(strings.TrimSpace(mode))
		if reqMode == "" || reqMode == "browser" {
			reqMode = "mic"
		}

		var (
			effectiveMode = reqMode
			notices       []string
			capDoneChans  []<-chan error
		)

		switch reqMode {
		case "system":
			sysDone, sysErr := a.captureFn(capCtx, true, func(pcm []byte) {
				enqueueFrame(audio.CompanionTrackSystem, pcm)
			})
			if sysErr != nil {
				capCancel()
				_ = sendJSON(audio.CompanionControlMessage{
					Type:       "capture_error",
					CaptureID:  captureID,
					CaptureSeq: captureSeq,
					Message:    "远程设备无法开启系统声音内录：" + sysErr.Error(),
				})
				return
			}
			capDoneChans = append(capDoneChans, sysDone)

		case "dual":
			sysDone, sysErr := a.captureFn(capCtx, true, func(pcm []byte) {
				enqueueFrame(audio.CompanionTrackSystem, pcm)
			})
			micDone, micErr := a.captureFn(capCtx, false, func(pcm []byte) {
				enqueueFrame(audio.CompanionTrackMic, pcm)
			})
			if sysErr != nil && micErr != nil {
				capCancel()
				_ = sendJSON(audio.CompanionControlMessage{
					Type:       "capture_error",
					CaptureID:  captureID,
					CaptureSeq: captureSeq,
					Message:    fmt.Sprintf("远程设备采音失败：系统声音(%v) / 麦克风(%v)", sysErr, micErr),
				})
				return
			}
			if sysErr != nil {
				effectiveMode = "mic"
				notices = append(notices, fmt.Sprintf("「%s」系统内录不可用，已自动切换为仅麦克风录制", cfg.DeviceName))
				capDoneChans = append(capDoneChans, micDone)
			} else if micErr != nil {
				effectiveMode = "system"
				notices = append(notices, fmt.Sprintf("「%s」未检测到可用麦克风，已自动以仅系统声音录制", cfg.DeviceName))
				capDoneChans = append(capDoneChans, sysDone)
			} else {
				capDoneChans = append(capDoneChans, sysDone, micDone)
			}

		default: // "mic"
			micDone, micErr := a.captureFn(capCtx, false, func(pcm []byte) {
				enqueueFrame(audio.CompanionTrackMic, pcm)
			})
			if micErr != nil {
				capCancel()
				_ = sendJSON(audio.CompanionControlMessage{
					Type:       "capture_error",
					CaptureID:  captureID,
					CaptureSeq: captureSeq,
					Message:    "远程设备无法打开麦克风：" + micErr.Error(),
				})
				return
			}
			effectiveMode = "mic"
			capDoneChans = append(capDoneChans, micDone)
		}

		doneCh := make(chan struct{})
		lc := &localCapture{
			id:     captureID,
			seq:    captureSeq,
			cancel: capCancel,
			done:   doneCh,
		}
		capMu.Lock()
		active = lc
		capMu.Unlock()

		a.setState(StateCapturing, true, effectiveMode, "")
		_ = sendJSON(audio.CompanionControlMessage{
			Type:          "capture_started",
			CaptureID:     captureID,
			CaptureSeq:    captureSeq,
			EffectiveMode: effectiveMode,
			Notices:       notices,
		})

		go func() {
			defer close(doneCh)
			writerDone := make(chan struct{})
			go func() {
				defer close(writerDone)
				for {
					select {
					case <-capCtx.Done():
						return
					case frame := <-pcmQueue:
						if err := sendBinary(frame); err != nil {
							capCancel()
							return
						}
					}
				}
			}()

			var firstErr error
			for _, d := range capDoneChans {
				if err := <-d; err != nil && firstErr == nil {
					firstErr = err
				}
			}
			capCancel()
			<-writerDone

			if firstErr != nil && ctx.Err() == nil {
				capMu.Lock()
				isCurrent := active == lc
				if isCurrent {
					active = nil
				}
				capMu.Unlock()
				if isCurrent {
					a.setState(StateConnected, false, "", firstErr.Error())
					_ = sendJSON(audio.CompanionControlMessage{
						Type:       "capture_error",
						CaptureID:  captureID,
						CaptureSeq: captureSeq,
						Message:    "远程采音意外中断：" + firstErr.Error(),
					})
				}
			}
		}()
	}

	for {
		mt, data, readErr := conn.Read(ctx)
		if readErr != nil {
			return true, readErr
		}
		if mt != websocket.MessageText {
			continue
		}
		var msg audio.CompanionControlMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "ping":
			_ = sendJSON(audio.CompanionControlMessage{Type: "pong"})
		case "start_capture":
			startCapture(msg.CaptureID, msg.CaptureSeq, msg.Mode)
		case "stop_capture":
			capMu.Lock()
			match := active != nil && (msg.CaptureID == "" || active.id == msg.CaptureID)
			capMu.Unlock()
			if match {
				stopActive(true, "requested")
			}
		}
	}
}

// SelfTestAudio runs a 1.5s local WASAPI capture test and reports peak RMS & frames received.
func (a *CompanionAgent) SelfTestAudio(parent context.Context, loopback bool) (peakRMS float64, bytesCaptured int, err error) {
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()

	var (
		mu    sync.Mutex
		peak  float64
		total int
	)
	doneCh, startErr := a.captureFn(ctx, loopback, func(pcm []byte) {
		r := audio.ComputePCM16RMS(pcm)
		mu.Lock()
		total += len(pcm)
		if r > peak {
			peak = r
		}
		mu.Unlock()
	})
	if startErr != nil {
		return 0, 0, startErr
	}
	<-doneCh
	mu.Lock()
	defer mu.Unlock()
	return peak, total, nil
}
