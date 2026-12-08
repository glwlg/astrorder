package audio

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	bleRemoteEnabledPrefKey    = "plugin:ble_remote:enabled"
	bleRemoteAutoSubmitPrefKey = "plugin:ble_remote:auto_submit"
	bleRemoteProfilePrefKey    = "plugin:ble_remote:profile"
	bleRemoteRouteModePrefKey  = "plugin:ble_remote:route_mode"

	bleRemoteRouteModeConcierge    = "concierge"
	bleRemoteRouteModeAuto         = "auto"
	bleRemoteRouteModeFocusedInput = "focused_input"

	bleRemoteProfileAuto        = "auto"
	bleRemoteProfileXiaomiATVV  = "xiaomi-atvv"
	bleRemoteProfileGenericATVV = "generic-atvv"

	bleRemotePartialStepBytes  = 25600 // ~0.8s of 16kHz 16-bit mono PCM (32000 bytes/s)
	bleRemoteMinPartialBytes   = 16000 // ~0.5s before first interim transcript
	bleRemoteMinFinalBytes     = 3200  // ~0.1s minimum audio to run final ASR
	bleRemoteMaxAudioBytes     = 32000 * 60
	bleRemoteIdleAfterAudio    = 1600 * time.Millisecond
	bleRemoteNoAudioTimeout    = 10 * time.Second
	bleRemoteMaxRecordDuration = 60 * time.Second
	bleRemoteDefaultRetryWait  = 3 * time.Second
)

// BLERemoteProfileOption describes one selectable Bluetooth voice remote adapter/profile.
type BLERemoteProfileOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Protocol    string `json:"protocol"`
	Description string `json:"description,omitempty"`
}

func defaultBLERemoteProfiles() []BLERemoteProfileOption {
	return []BLERemoteProfileOption{
		{
			ID:          bleRemoteProfileAuto,
			Label:       "自动识别（全部兼容遥控器）",
			Protocol:    "atvv",
			Description: "自动发现并连接任意支持标准语音协议的已配对遥控器",
		},
		{
			ID:          bleRemoteProfileXiaomiATVV,
			Label:       "小米蓝牙语音遥控器（ATVV）",
			Protocol:    "atvv",
			Description: "优先连接小米蓝牙语音遥控器（VID 2717 / ATVV 16kHz ADPCM）",
		},
		{
			ID:          bleRemoteProfileGenericATVV,
			Label:       "通用 Android TV 语音遥控器（ATVV）",
			Protocol:    "atvv",
			Description: "支持 Chromecast / Google TV / Sony 等标准 ATVV 蓝牙遥控器",
		},
	}
}

func normalizeBLERemoteProfile(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", bleRemoteProfileAuto:
		return bleRemoteProfileAuto
	case bleRemoteProfileXiaomiATVV:
		return bleRemoteProfileXiaomiATVV
	case bleRemoteProfileGenericATVV:
		return bleRemoteProfileGenericATVV
	default:
		return bleRemoteProfileAuto
	}
}

func selectMatchingATVVDevice(devs []ATVVDeviceInfo, profile string) (ATVVDeviceInfo, bool) {
	if len(devs) == 0 {
		return ATVVDeviceInfo{}, false
	}
	switch normalizeBLERemoteProfile(profile) {
	case bleRemoteProfileXiaomiATVV:
		for _, d := range devs {
			if d.Profile == bleRemoteProfileXiaomiATVV || strings.EqualFold(d.VID, "2717") {
				return d, true
			}
		}
		return ATVVDeviceInfo{}, false
	case bleRemoteProfileGenericATVV:
		// Prefer non-vendor-specific ATVV devices if multiple are paired, else fall back to any ATVV remote.
		for _, d := range devs {
			if d.Profile != bleRemoteProfileXiaomiATVV && !strings.EqualFold(d.VID, "2717") {
				return d, true
			}
		}
		return devs[0], true
	default:
		return devs[0], true
	}
}

func normalizeBLERemoteRouteMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", bleRemoteRouteModeConcierge:
		return bleRemoteRouteModeConcierge
	case bleRemoteRouteModeAuto:
		return bleRemoteRouteModeAuto
	case bleRemoteRouteModeFocusedInput:
		return bleRemoteRouteModeFocusedInput
	default:
		return bleRemoteRouteModeConcierge
	}
}

// BLERemoteVoiceStatus is returned by GET/PUT /api/v1/audio/ble-remote.
type BLERemoteVoiceStatus struct {
	Supported         bool                     `json:"supported"`
	Enabled           bool                     `json:"enabled"`
	AutoSubmit        bool                     `json:"auto_submit"`
	RouteMode         string                   `json:"route_mode"`
	Profile           string                   `json:"profile"`
	AvailableProfiles []BLERemoteProfileOption `json:"available_profiles"`
	State             string                   `json:"state"`
	Device            *ATVVDeviceInfo          `json:"device,omitempty"`
	ProtocolVersion   string                   `json:"protocol_version,omitempty"`
	InteractionModel  string                   `json:"interaction_model,omitempty"`
	LastTranscript    string                   `json:"last_transcript,omitempty"`
	Error             string                   `json:"error,omitempty"`
	DiscoveredCount   int                      `json:"discovered_count"`
	DiscoveredDevices []ATVVDeviceInfo         `json:"discovered_devices,omitempty"`
}

// BLERemoteVoiceManager supervises a paired ATVV BLE voice remote (such as the
// Xiaomi Bluetooth Voice Remote 2 Pro), decodes its ADPCM voice stream into
// 16kHz PCM16, runs local R2T2 ASR, and publishes live `audio.remote_voice`
// events to the EventHub for Astrorder's ChatComposer.
type BLERemoteVoiceManager struct {
	store     *store.Store
	plugin    *LocalR2T2Manager
	publisher Publisher
	appCtx    context.Context

	// Injectable hooks for deterministic unit testing
	supportedFn  func() bool
	discoverFn   func() ([]ATVVDeviceInfo, error)
	openFn       func(ctx context.Context, info ATVVDeviceInfo) (ATVVConn, error)
	transcribeFn func(ctx context.Context, pcm []byte) (string, error)
	warmUpFn     func(ctx context.Context) error
	retryWait    time.Duration
	idleAfterAud time.Duration
	noAudioWait  time.Duration

	mu              sync.RWMutex
	enabled         bool
	autoSubmit      bool
	routeMode       string
	profile         string
	remoteVoiceHook func(state string, payload map[string]any) bool
	state           string
	device          *ATVVDeviceInfo
	caps            ATVVCaps
	lastTranscript  string
	lastErr         string
	activeConn      ATVVConn
	loopCancel      context.CancelFunc
	triggerCh       chan string
	wg              sync.WaitGroup
	sessionCounter  uint64
}

func newBLERemoteVoiceManager(options Options, plugin *LocalR2T2Manager, appCtx context.Context) *BLERemoteVoiceManager {
	if appCtx == nil {
		appCtx = context.Background()
	}
	m := &BLERemoteVoiceManager{
		store:        options.Store,
		plugin:       plugin,
		publisher:    options.Publisher,
		appCtx:       appCtx,
		supportedFn:  isBLERemoteSupported,
		discoverFn:   DiscoverATVVDevices,
		openFn:       OpenATVVDevice,
		retryWait:    bleRemoteDefaultRetryWait,
		idleAfterAud: bleRemoteIdleAfterAudio,
		noAudioWait:  bleRemoteNoAudioTimeout,
		routeMode:    bleRemoteRouteModeConcierge,
		profile:      bleRemoteProfileAuto,
		state:        "disabled",
		triggerCh:    make(chan string, 8),
	}
	m.transcribeFn = func(ctx context.Context, pcm []byte) (string, error) {
		if m.plugin == nil {
			return "", errors.New("本地语音听写引擎未初始化。")
		}
		return m.plugin.TranscribePCM(ctx, pcm)
	}
	m.warmUpFn = func(ctx context.Context) error {
		if m.plugin == nil || !m.plugin.IsRunning() {
			return nil
		}
		return m.plugin.EnsureRunning(ctx)
	}
	return m
}

func readBoolPref(ctx context.Context, st *store.Store, key string) (bool, bool) {
	if st == nil {
		return false, false
	}
	pref, err := st.GetPreference(ctx, key)
	if err != nil || !pref.Exists || pref.Value == nil {
		return false, false
	}
	switch v := pref.Value.(type) {
	case bool:
		return v, true
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true"), true
	default:
		return false, false
	}
}

func readStringPref(ctx context.Context, st *store.Store, key string) (string, bool) {
	if st == nil {
		return "", false
	}
	pref, err := st.GetPreference(ctx, key)
	if err != nil || !pref.Exists || pref.Value == nil {
		return "", false
	}
	if s, ok := pref.Value.(string); ok {
		return strings.TrimSpace(s), true
	}
	return "", false
}

func (m *BLERemoteVoiceManager) Restore(ctx context.Context) error {
	if m.store == nil {
		return nil
	}
	if autoSub, ok := readBoolPref(ctx, m.store, bleRemoteAutoSubmitPrefKey); ok {
		m.mu.Lock()
		m.autoSubmit = autoSub
		m.mu.Unlock()
	}
	if prof, ok := readStringPref(ctx, m.store, bleRemoteProfilePrefKey); ok {
		m.mu.Lock()
		m.profile = normalizeBLERemoteProfile(prof)
		m.mu.Unlock()
	}
	if mode, ok := readStringPref(ctx, m.store, bleRemoteRouteModePrefKey); ok {
		m.mu.Lock()
		m.routeMode = normalizeBLERemoteRouteMode(mode)
		m.mu.Unlock()
	}
	if enabled, ok := readBoolPref(ctx, m.store, bleRemoteEnabledPrefKey); ok && enabled && m.supportedFn() {
		return m.SetConfig(true, nil, nil)
	}
	return nil
}

func (m *BLERemoteVoiceManager) Status() BLERemoteVoiceStatus {
	supported := m.supportedFn()
	var discovered []ATVVDeviceInfo
	if supported {
		if list, err := m.discoverFn(); err == nil {
			discovered = list
		}
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	var devCopy *ATVVDeviceInfo
	if m.device != nil {
		d := *m.device
		devCopy = &d
	}
	protoVer := ""
	model := ""
	if m.device != nil && (m.caps.MajorVersion > 0 || m.caps.MinorVersion > 0) {
		protoVer = m.caps.VersionString()
		switch m.caps.InteractionModel {
		case atvvModelHTT:
			model = "HTT"
		case atvvModelPTT:
			model = "PTT"
		default:
			model = "on_request"
		}
	}

	return BLERemoteVoiceStatus{
		Supported:         supported,
		Enabled:           m.enabled,
		AutoSubmit:        m.autoSubmit,
		RouteMode:         normalizeBLERemoteRouteMode(m.routeMode),
		Profile:           normalizeBLERemoteProfile(m.profile),
		AvailableProfiles: defaultBLERemoteProfiles(),
		State:             m.state,
		Device:            devCopy,
		ProtocolVersion:   protoVer,
		InteractionModel:  model,
		LastTranscript:    m.lastTranscript,
		Error:             m.lastErr,
		DiscoveredCount:   len(discovered),
		DiscoveredDevices: discovered,
	}
}

func (m *BLERemoteVoiceManager) SetConfig(enabled bool, autoSubmit *bool, profile *string) error {
	if enabled && !m.supportedFn() {
		return errors.New("当前系统不支持原生蓝牙语音遥控器对接（仅 Windows 支持）。")
	}

	m.mu.Lock()
	if autoSubmit != nil {
		m.autoSubmit = *autoSubmit
	}
	profileChanged := false
	if profile != nil {
		nextProf := normalizeBLERemoteProfile(*profile)
		if nextProf != m.profile {
			m.profile = nextProf
			profileChanged = true
		}
	}
	newAutoSubmit := m.autoSubmit
	newProfile := normalizeBLERemoteProfile(m.profile)
	wasEnabled := m.enabled
	m.enabled = enabled
	if !enabled {
		m.state = "disabled"
		m.lastErr = ""
		m.device = nil
		cancel := m.loopCancel
		m.loopCancel = nil
		conn := m.activeConn
		m.activeConn = nil
		m.mu.Unlock()

		if m.store != nil {
			_ = m.store.SetPreference(m.appCtx, bleRemoteEnabledPrefKey, false, true)
			if autoSubmit != nil {
				_ = m.store.SetPreference(m.appCtx, bleRemoteAutoSubmitPrefKey, newAutoSubmit, true)
			}
			if profile != nil {
				_ = m.store.SetPreference(m.appCtx, bleRemoteProfilePrefKey, newProfile, true)
			}
		}
		if cancel != nil {
			cancel()
		}
		if conn != nil {
			_ = conn.Close()
		}
		m.wg.Wait()
		m.publishEvent("disabled", map[string]any{})
		return nil
	}

	// If switching remote profile while already running, restart the supervisor loop cleanly
	// so it binds to a device matching the newly chosen profile.
	var restartCancel context.CancelFunc
	var restartConn ATVVConn
	if wasEnabled && profileChanged && m.loopCancel != nil {
		restartCancel = m.loopCancel
		m.loopCancel = nil
		restartConn = m.activeConn
		m.activeConn = nil
		m.device = nil
	}
	m.mu.Unlock()

	if restartCancel != nil {
		restartCancel()
		if restartConn != nil {
			_ = restartConn.Close()
		}
		m.wg.Wait()
	}

	// Wait briefly (up to 2.5s) for the initial discover+connect handshake to settle so
	// PUT /api/v1/audio/ble-remote returns "connected" immediately when the remote is already paired.
	var firstAttemptDone chan struct{}
	var startLoop bool
	var loopCtx context.Context
	m.mu.Lock()
	if m.enabled && m.loopCancel == nil {
		m.state = "scanning"
		m.lastErr = ""
		loopCtx, m.loopCancel = context.WithCancel(m.appCtx)
		firstAttemptDone = make(chan struct{})
		m.wg.Add(1)
		startLoop = true
	}
	m.mu.Unlock()

	if m.store != nil {
		_ = m.store.SetPreference(m.appCtx, bleRemoteEnabledPrefKey, true, true)
		if autoSubmit != nil {
			_ = m.store.SetPreference(m.appCtx, bleRemoteAutoSubmitPrefKey, newAutoSubmit, true)
		}
		if profile != nil {
			_ = m.store.SetPreference(m.appCtx, bleRemoteProfilePrefKey, newProfile, true)
		}
	}

	if startLoop {
		go func() {
			defer m.wg.Done()
			m.superviseLoop(loopCtx, firstAttemptDone)
		}()
		select {
		case <-firstAttemptDone:
		case <-time.After(2500 * time.Millisecond):
		case <-m.appCtx.Done():
		}
	}
	return nil
}

// Trigger sends a software "start" or "stop" command to the connected remote.
func (m *BLERemoteVoiceManager) Trigger(action string) error {
	act := strings.ToLower(strings.TrimSpace(action))
	if act != "start" && act != "stop" {
		return fmt.Errorf("不支持的操作: %q (仅支持 start / stop)", action)
	}
	m.mu.RLock()
	enabled := m.enabled
	hasConn := m.activeConn != nil
	m.mu.RUnlock()
	if !enabled {
		return errors.New("蓝牙语音遥控器未启用。")
	}
	if !hasConn {
		return errors.New("蓝牙语音遥控器尚未连接。")
	}
	select {
	case m.triggerCh <- act:
		return nil
	default:
		return errors.New("遥控器控制队列繁忙，请稍后再试。")
	}
}

func (m *BLERemoteVoiceManager) Close() {
	m.mu.Lock()
	cancel := m.loopCancel
	m.loopCancel = nil
	conn := m.activeConn
	m.activeConn = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if conn != nil {
		_ = conn.Close()
	}
	m.wg.Wait()
}

func (m *BLERemoteVoiceManager) superviseLoop(ctx context.Context, firstAttemptDone chan struct{}) {
	retryWait := m.retryWait
	if retryWait <= 0 {
		retryWait = bleRemoteDefaultRetryWait
	}
	signalFirstDone := func() {
		if firstAttemptDone != nil {
			close(firstAttemptDone)
			firstAttemptDone = nil
		}
	}
	defer signalFirstDone()

	for {
		if ctx.Err() != nil {
			return
		}

		m.mu.RLock()
		activeProfile := m.profile
		m.mu.RUnlock()

		devs, err := m.discoverFn()
		target, matched := selectMatchingATVVDevice(devs, activeProfile)
		if err != nil || !matched {
			m.mu.Lock()
			m.state = "scanning"
			m.device = nil
			if err != nil {
				m.lastErr = err.Error()
			} else {
				m.lastErr = ""
			}
			m.mu.Unlock()
			signalFirstDone()

			select {
			case <-ctx.Done():
				return
			case <-time.After(retryWait):
				continue
			}
		}

		openCtx, openCancel := context.WithTimeout(ctx, 8*time.Second)
		conn, err := m.openFn(openCtx, target)
		openCancel()
		if err != nil {
			m.mu.Lock()
			m.state = "scanning"
			m.device = nil
			m.lastErr = err.Error()
			m.mu.Unlock()
			signalFirstDone()

			select {
			case <-ctx.Done():
				return
			case <-time.After(retryWait):
				continue
			}
		}

		caps := conn.Caps()
		dev := conn.Device()
		m.mu.Lock()
		m.activeConn = conn
		m.device = &dev
		m.caps = caps
		m.state = "connected"
		m.lastErr = ""
		m.mu.Unlock()
		signalFirstDone()

		log.Printf("[ble-remote] connected to %s (%s) ATVV v%s frame=%d model=%d",
			dev.Name, dev.MAC, caps.VersionString(), caps.BytesPerFrame, caps.InteractionModel)
		m.publishEvent("connected", map[string]any{
			"device":           dev.Name,
			"mac":              dev.MAC,
			"protocol_version": caps.VersionString(),
		})

		m.readLoop(ctx, conn)

		m.mu.Lock()
		if m.activeConn == conn {
			m.activeConn = nil
		}
		if m.enabled {
			m.state = "scanning"
		} else {
			m.state = "disabled"
		}
		m.device = nil
		m.mu.Unlock()

		_ = conn.Close()

		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryWait):
		}
	}
}

type partialTranscriptResult struct {
	sessionID string
	text      string
}

func (m *BLERemoteVoiceManager) readLoop(ctx context.Context, conn ATVVConn) {
	caps := conn.Caps()
	dev := conn.Device()
	decoder := NewATVVAudioDecoder(caps)

	var (
		recording        bool
		sessionID        string
		streamID         byte
		pcmBuf           []byte
		lastPartialBytes int
		partialInFlight  bool
		lastPartialText  string
		startedAt        time.Time
		lastAudioAt      time.Time
		audioPackets     int
		lastPresenceChk  = time.Now()
	)

	partialResCh := make(chan partialTranscriptResult, 2)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()

	idleAfterAudio := m.idleAfterAud
	if idleAfterAudio <= 0 {
		idleAfterAudio = bleRemoteIdleAfterAudio
	}
	noAudioWait := m.noAudioWait
	if noAudioWait <= 0 {
		noAudioWait = bleRemoteNoAudioTimeout
	}

	beginRecording := func(sendMicOpen bool) bool {
		if sendMicOpen {
			if err := conn.WriteTX(BuildATVVMicOpen(caps)); err != nil {
				log.Printf("[ble-remote] MIC_OPEN failed (%v); reconnecting", err)
				return false
			}
		}
		if recording {
			return true
		}
		m.mu.Lock()
		m.sessionCounter++
		sessionID = fmt.Sprintf("ble-%d-%d", time.Now().UnixMilli(), m.sessionCounter)
		m.state = "recording"
		m.lastErr = ""
		m.mu.Unlock()

		recording = true
		streamID = 0
		decoder.Reset()
		pcmBuf = pcmBuf[:0]
		lastPartialBytes = 0
		partialInFlight = false
		lastPartialText = ""
		startedAt = time.Now()
		lastAudioAt = time.Time{}
		audioPackets = 0

		m.publishEvent("recording", map[string]any{
			"session_id": sessionID,
			"device":     dev.Name,
			"mac":        dev.MAC,
		})

		// Pre-warm R2T2 in background while user is speaking so final transcription is instant.
		if m.warmUpFn != nil {
			go func() {
				wCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				_ = m.warmUpFn(wCtx)
			}()
		}
		return true
	}

	finishRecording := func(sendMicClose bool, reason string) {
		if !recording {
			return
		}
		if sendMicClose {
			_ = conn.WriteTX(BuildATVVMicClose(caps, streamID))
		}
		if tail := decoder.Flush(); len(tail) > 0 && len(pcmBuf) < bleRemoteMaxAudioBytes {
			pcmBuf = append(pcmBuf, tail...)
		}

		curSession := sessionID
		pcmCopy := make([]byte, len(pcmBuf))
		copy(pcmCopy, pcmBuf)
		pkts := audioPackets
		audioMs := (len(pcmCopy) * 1000) / (VADSampleRate * 2)
		log.Printf("[ble-remote] session %s finished reason=%s packets=%d audio_ms=%d", curSession, reason, pkts, audioMs)

		recording = false
		pcmBuf = pcmBuf[:0]
		lastPartialBytes = 0
		partialInFlight = false
		audioPackets = 0

		m.mu.Lock()
		autoSubmit := m.autoSubmit
		if len(pcmCopy) >= bleRemoteMinFinalBytes {
			m.state = "transcribing"
		} else {
			m.state = "connected"
		}
		m.mu.Unlock()

		if len(pcmCopy) < bleRemoteMinFinalBytes {
			m.publishEvent("done", map[string]any{
				"session_id":  curSession,
				"device":      dev.Name,
				"text":        "",
				"auto_submit": false,
				"audio_ms":    audioMs,
			})
			return
		}

		m.publishEvent("transcribing", map[string]any{
			"session_id": curSession,
			"device":     dev.Name,
			"audio_ms":   audioMs,
		})

		tCtx, tCancel := context.WithTimeout(ctx, 45*time.Second)
		text, err := m.transcribeFn(tCtx, pcmCopy)
		tCancel()

		m.mu.Lock()
		if m.enabled && m.activeConn == conn {
			m.state = "connected"
		}
		if err != nil {
			msg := err.Error()
			if strings.Contains(msg, "未运行") {
				msg = "请先在「插件管理 → 语音输入」中开启本地语音听写引擎。"
			}
			m.lastErr = msg
			m.mu.Unlock()
			m.publishEvent("error", map[string]any{
				"session_id": curSession,
				"device":     dev.Name,
				"error":      msg,
			})
			return
		}
		trimmed := strings.TrimSpace(text)
		if trimmed != "" {
			m.lastTranscript = trimmed
		}
		m.lastErr = ""
		m.mu.Unlock()

		m.publishEvent("done", map[string]any{
			"session_id":  curSession,
			"device":      dev.Name,
			"text":        trimmed,
			"auto_submit": autoSubmit && trimmed != "",
			"audio_ms":    audioMs,
		})
	}

	maybeStartPartial := func() {
		if !recording || partialInFlight {
			return
		}
		if len(pcmBuf) < bleRemoteMinPartialBytes || len(pcmBuf)-lastPartialBytes < bleRemotePartialStepBytes {
			return
		}
		partialInFlight = true
		lastPartialBytes = len(pcmBuf)
		curSession := sessionID
		snapshot := make([]byte, len(pcmBuf))
		copy(snapshot, pcmBuf)

		go func() {
			pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			text, err := m.transcribeFn(pCtx, snapshot)
			if err != nil {
				partialResCh <- partialTranscriptResult{sessionID: curSession, text: ""}
				return
			}
			partialResCh <- partialTranscriptResult{sessionID: curSession, text: strings.TrimSpace(text)}
		}()
	}

	for {
		select {
		case <-ctx.Done():
			if recording {
				_ = conn.WriteTX(BuildATVVMicClose(caps, streamID))
			}
			return

		case pres := <-partialResCh:
			partialInFlight = false
			if recording && pres.sessionID == sessionID && pres.text != "" && pres.text != lastPartialText {
				lastPartialText = pres.text
				m.publishEvent("transcript", map[string]any{
					"session_id": sessionID,
					"device":     dev.Name,
					"text":       pres.text,
				})
			}

		case act := <-m.triggerCh:
			switch act {
			case "start":
				if !beginRecording(true) {
					return
				}
			case "stop":
				finishRecording(true, "manual_stop")
			}

		case ev, ok := <-conn.Events():
			if !ok {
				if recording {
					finishRecording(false, "conn_closed")
				}
				return
			}
			if ev.IsAudio {
				if !recording {
					beginRecording(false)
				}
				pcm := decoder.PushNotification(ev.Data)
				if len(pcm) > 0 && len(pcmBuf) < bleRemoteMaxAudioBytes {
					pcmBuf = append(pcmBuf, pcm...)
				}
				audioPackets++
				lastAudioAt = time.Now()
				maybeStartPartial()
				continue
			}

			if len(ev.Data) == 0 {
				continue
			}
			switch ev.Data[0] {
			case atvvCtlStartSearch:
				if recording && time.Since(startedAt) > 600*time.Millisecond {
					finishRecording(true, "button_toggle")
					continue
				}
				if !beginRecording(true) {
					return
				}
			case atvvCtlAudioStart:
				_, _, sid, _ := ParseATVVAudioStart(ev.Data)
				if !recording {
					beginRecording(false)
				}
				streamID = sid
			case atvvCtlAudioSync:
				if pred, step, ok := ParseATVVAudioSync(ev.Data); ok {
					decoder.SyncState(pred, step)
				}
			case atvvCtlAudioStop:
				finishRecording(false, "audio_stop")
			case atvvCtlMicOpenError:
				if recording {
					curSession := sessionID
					recording = false
					pcmBuf = pcmBuf[:0]
					m.mu.Lock()
					m.state = "connected"
					m.lastErr = "遥控器麦克风打开失败"
					m.mu.Unlock()
					m.publishEvent("error", map[string]any{
						"session_id": curSession,
						"device":     dev.Name,
						"error":      "遥控器麦克风打开失败",
					})
				}
			case atvvCtlCapsResp:
				if parsed, ok := ParseATVVCapsResp(ev.Data); ok {
					caps = parsed
					decoder = NewATVVAudioDecoder(caps)
					m.mu.Lock()
					m.caps = caps
					m.mu.Unlock()
				}
			}

		case <-tick.C:
			if recording {
				now := time.Now()
				if audioPackets > 0 && now.Sub(lastAudioAt) >= idleAfterAudio {
					finishRecording(true, "audio_idle")
				} else if audioPackets == 0 && now.Sub(startedAt) >= noAudioWait {
					finishRecording(true, "no_audio_timeout")
				} else if now.Sub(startedAt) >= bleRemoteMaxRecordDuration {
					finishRecording(true, "max_duration")
				}
			} else if time.Since(lastPresenceChk) >= 15*time.Second {
				lastPresenceChk = time.Now()
				if devs, err := m.discoverFn(); err == nil && dev.MAC != "" {
					found := false
					for _, d := range devs {
						if d.MAC == dev.MAC || d.DevicePath == dev.DevicePath {
							found = true
							break
						}
					}
					if !found {
						log.Printf("[ble-remote] device %s (%s) disappeared; reconnecting", dev.Name, dev.MAC)
						return
					}
				}
			}
		}
	}
}

// SetRouteMode configures whether BLE voice remote transcripts route directly to
// the global Noosphere Concierge ("concierge" / "auto") or to the focused chat textarea ("focused_input").
func (m *BLERemoteVoiceManager) SetRouteMode(mode string) error {
	normalized := normalizeBLERemoteRouteMode(mode)
	m.mu.Lock()
	m.routeMode = normalized
	m.mu.Unlock()
	if m.store != nil {
		_ = m.store.SetPreference(m.appCtx, bleRemoteRouteModePrefKey, normalized, true)
	}
	return nil
}

// SetRemoteVoiceHook installs a server-side listener invoked on every BLE remote
// voice event when route_mode is "concierge" or "auto". Returning true marks the
// event as handled by Concierge so ChatComposer does not duplicate-insert text.
func (m *BLERemoteVoiceManager) SetRemoteVoiceHook(fn func(state string, payload map[string]any) bool) {
	m.mu.Lock()
	m.remoteVoiceHook = fn
	m.mu.Unlock()
}

func (m *BLERemoteVoiceManager) publishEvent(state string, extra map[string]any) {
	m.mu.RLock()
	routeMode := normalizeBLERemoteRouteMode(m.routeMode)
	hook := m.remoteVoiceHook
	m.mu.RUnlock()

	payload := map[string]any{
		"state":      state,
		"route_mode": routeMode,
	}
	for k, v := range extra {
		payload[k] = v
	}
	handledByConcierge := false
	if hook != nil && routeMode != bleRemoteRouteModeFocusedInput {
		// Pass a shallow copy so the hook cannot race with EventHub JSON serialization.
		hookCopy := make(map[string]any, len(payload))
		for k, v := range payload {
			hookCopy[k] = v
		}
		handledByConcierge = hook(state, hookCopy)
	}
	payload["handled_by_concierge"] = handledByConcierge

	if m.publisher == nil {
		return
	}
	_ = m.publisher.Publish(m.appCtx, "audio.remote_voice", payload)
}
