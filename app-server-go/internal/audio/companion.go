package audio

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/buildinfo"
	"github.com/coder/websocket"
)

const (
	CompanionFrameVersion     byte = 1
	CompanionTrackMic         byte = 1
	CompanionTrackSystem      byte = 2
	CompanionFrameHeaderBytes      = 6 // [version:1][track:1][captureSeq:4 BE]

	companionHelloTimeout    = 8 * time.Second
	companionStartTimeout    = 6 * time.Second
	companionPingInterval    = 20 * time.Second
	companionIdleDisconnect  = 55 * time.Second
	companionReadLimitBytes  = 1024 * 1024
	companionStopDrainWindow = 400 * time.Millisecond

	PrefAudioPreferredVoiceCompanion = "audio:preferred_voice_companion"
)

// StartWASAPICapture exposes the platform WASAPI capture routine for reuse by
// the standalone astrorder-companion binary on Windows.
func StartWASAPICapture(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
	return startWASAPICapture(ctx, loopback, onPCM)
}

// IsSystemAudioCaptureSupported reports whether native WASAPI loopback capture
// is available on the current operating system.
func IsSystemAudioCaptureSupported() bool {
	return isSystemAudioCaptureSupported()
}

// EncodeCompanionPCMFrame wraps raw 16kHz 16-bit mono PCM bytes in the binary
// framing used between astrorder-companion and the App Server.
func EncodeCompanionPCMFrame(track byte, captureSeq uint32, pcm16 []byte) []byte {
	frame := make([]byte, CompanionFrameHeaderBytes+len(pcm16))
	frame[0] = CompanionFrameVersion
	frame[1] = track
	binary.BigEndian.PutUint32(frame[2:6], captureSeq)
	copy(frame[CompanionFrameHeaderBytes:], pcm16)
	return frame
}

// DecodeCompanionPCMFrame parses a binary PCM frame sent by astrorder-companion.
func DecodeCompanionPCMFrame(frame []byte) (track byte, captureSeq uint32, pcm16 []byte, ok bool) {
	if len(frame) < CompanionFrameHeaderBytes || frame[0] != CompanionFrameVersion {
		return 0, 0, nil, false
	}
	track = frame[1]
	if track != CompanionTrackMic && track != CompanionTrackSystem {
		return 0, 0, nil, false
	}
	captureSeq = binary.BigEndian.Uint32(frame[2:6])
	return track, captureSeq, frame[CompanionFrameHeaderBytes:], true
}

// AudioCompanionInfo describes a connected remote audio companion device.
type AudioCompanionInfo struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Hostname             string `json:"hostname,omitempty"`
	Platform             string `json:"platform,omitempty"`
	Version              string `json:"version,omitempty"`
	SystemAudioSupported bool   `json:"system_audio_supported"`
	MicSupported         bool   `json:"mic_supported"`
	ConnectedAt          string `json:"connected_at"`
	LastSeenAt           string `json:"last_seen_at"`
	Capturing            bool   `json:"capturing"`
	CaptureMode          string `json:"capture_mode,omitempty"`
}

// CompanionControlMessage is the JSON text envelope exchanged on /api/v1/audio/companion/ws.
type CompanionControlMessage struct {
	Type                 string   `json:"type"`
	ID                   string   `json:"id,omitempty"`
	Name                 string   `json:"name,omitempty"`
	Hostname             string   `json:"hostname,omitempty"`
	Platform             string   `json:"platform,omitempty"`
	Version              string   `json:"version,omitempty"`
	ServerVersion        string   `json:"server_version,omitempty"`
	SystemAudioSupported bool     `json:"system_audio_supported,omitempty"`
	MicSupported         bool     `json:"mic_supported,omitempty"`
	CaptureID            string   `json:"capture_id,omitempty"`
	CaptureSeq           uint32   `json:"capture_seq,omitempty"`
	Mode                 string   `json:"mode,omitempty"`
	EffectiveMode        string   `json:"effective_mode,omitempty"`
	Notices              []string `json:"notices,omitempty"`
	Message              string   `json:"message,omitempty"`
	Reason               string   `json:"reason,omitempty"`
}

// CompanionCaptureResult describes an active remote audio capture session.
type CompanionCaptureResult struct {
	CompanionID   string
	CompanionName string
	EffectiveMode string
	Notices       []string
	Done          <-chan error
}

type companionStartAck struct {
	effectiveMode string
	notices       []string
	err           error
}

type companionActiveCapture struct {
	id        string
	seq       uint32
	mode      string
	onPCM     func(track byte, pcm16 []byte)
	startedCh chan companionStartAck
	stoppedCh chan struct{}
	done      chan error
	finishMu  sync.Mutex
	finished  bool
}

func (c *companionActiveCapture) finish(err error) {
	c.finishMu.Lock()
	if c.finished {
		c.finishMu.Unlock()
		return
	}
	c.finished = true
	c.finishMu.Unlock()
	if err != nil {
		select {
		case c.done <- err:
		default:
		}
	}
	close(c.done)
}

func (c *companionActiveCapture) signalStopped() {
	select {
	case <-c.stoppedCh:
	default:
		close(c.stoppedCh)
	}
}

type companionPeer struct {
	id                   string
	name                 string
	hostname             string
	platform             string
	version              string
	systemAudioSupported bool
	micSupported         bool
	connectedAt      time.Time
	lastSeenAt       time.Time
	lastActivityNano atomic.Int64

	conn    *websocket.Conn
	writeMu sync.Mutex

	capMu  sync.RWMutex
	active *companionActiveCapture
}

func (p *companionPeer) sendJSON(msg CompanionControlMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.conn.Write(ctx, websocket.MessageText, data)
}

func (p *companionPeer) snapshot() AudioCompanionInfo {
	p.capMu.RLock()
	capturing := p.active != nil
	capMode := ""
	if p.active != nil {
		capMode = p.active.mode
	}
	name := p.name
	lastSeen := p.lastSeenAt
	p.capMu.RUnlock()
	return AudioCompanionInfo{
		ID:                   p.id,
		Name:                 name,
		Hostname:             p.hostname,
		Platform:             p.platform,
		Version:              p.version,
		SystemAudioSupported: p.systemAudioSupported,
		MicSupported:         p.micSupported,
		ConnectedAt:          p.connectedAt.UTC().Format(time.RFC3339),
		LastSeenAt:           lastSeen.UTC().Format(time.RFC3339),
		Capturing:            capturing,
		CaptureMode:          capMode,
	}
}

// AudioCompanionManager supervises remote Windows audio companion connections
// and bridges their live WASAPI PCM16 streams into local-stream sessions.
type AudioCompanionManager struct {
	publisher        Publisher
	appCtx           context.Context
	preferredVoiceFn func() string
	mu               sync.RWMutex
	peers            map[string]*companionPeer
	seqCounter       atomic.Uint32
}

func newAudioCompanionManager(publisher Publisher, appCtx context.Context) *AudioCompanionManager {
	if appCtx == nil {
		appCtx = context.Background()
	}
	return &AudioCompanionManager{
		publisher: publisher,
		appCtx:    appCtx,
		peers:     make(map[string]*companionPeer),
	}
}

// List returns all currently connected companion devices in deterministic order.
func (m *AudioCompanionManager) List() []AudioCompanionInfo {
	if m == nil {
		return []AudioCompanionInfo{}
	}
	m.mu.RLock()
	out := make([]AudioCompanionInfo, 0, len(m.peers))
	for _, p := range m.peers {
		out = append(out, p.snapshot())
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a single connected companion's info.
func (m *AudioCompanionManager) Get(id string) (AudioCompanionInfo, bool) {
	if m == nil {
		return AudioCompanionInfo{}, false
	}
	m.mu.RLock()
	p := m.peers[strings.TrimSpace(id)]
	m.mu.RUnlock()
	if p == nil {
		return AudioCompanionInfo{}, false
	}
	return p.snapshot(), true
}

func (m *AudioCompanionManager) publishChanged() {
	if m == nil || m.publisher == nil {
		return
	}
	payload := map[string]any{
		"companions":       m.List(),
		"binary_available": findCompanionBinaryPath() != "",
	}
	if m.preferredVoiceFn != nil {
		payload["preferred_voice_companion_id"] = m.preferredVoiceFn()
	}
	_ = m.publisher.Publish(m.appCtx, "audio.companions_changed", payload)
}

// Close terminates all connected companion WebSockets cleanly on shutdown.
func (m *AudioCompanionManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	peers := make([]*companionPeer, 0, len(m.peers))
	for _, p := range m.peers {
		peers = append(peers, p)
	}
	m.peers = make(map[string]*companionPeer)
	m.mu.Unlock()

	for _, p := range peers {
		p.capMu.Lock()
		act := p.active
		p.active = nil
		p.capMu.Unlock()
		if act != nil {
			act.finish(errors.New("星序服务正在关闭"))
		}
		_ = p.conn.Close(websocket.StatusGoingAway, "Server shutting down")
	}
}

// StartCapture instructs a connected companion to start WASAPI capture and stream
// 16kHz mono PCM16 frames into onPCM until ctx is cancelled or the companion disconnects.
func (m *AudioCompanionManager) StartCapture(
	ctx context.Context,
	companionID string,
	mode string,
	onPCM func(track byte, pcm16 []byte),
) (CompanionCaptureResult, error) {
	if m == nil {
		return CompanionCaptureResult{}, errors.New("远程音频伴侣服务未初始化")
	}
	cleanID := strings.TrimSpace(companionID)
	m.mu.RLock()
	peer := m.peers[cleanID]
	m.mu.RUnlock()
	if peer == nil {
		return CompanionCaptureResult{}, errors.New("远程音频伴侣未在线，请确认公司电脑上的星序音频伴侣已运行并保持连接")
	}

	normMode := normalizeCompanionCaptureMode(mode)
	captureID := randomAudioID("cap")
	seq := m.seqCounter.Add(1)
	if seq == 0 {
		seq = m.seqCounter.Add(1)
	}

	act := &companionActiveCapture{
		id:        captureID,
		seq:       seq,
		mode:      normMode,
		onPCM:     onPCM,
		startedCh: make(chan companionStartAck, 1),
		stoppedCh: make(chan struct{}),
		done:      make(chan error, 1),
	}

	// Preempt any orphaned/prior active capture on this companion.
	peer.capMu.Lock()
	prev := peer.active
	peer.active = act
	companionName := peer.name
	peer.capMu.Unlock()

	if prev != nil {
		_ = peer.sendJSON(CompanionControlMessage{
			Type:       "stop_capture",
			CaptureID:  prev.id,
			CaptureSeq: prev.seq,
		})
		prev.finish(errors.New("远程采音已被新的录音任务接管"))
	}

	if err := peer.sendJSON(CompanionControlMessage{
		Type:       "start_capture",
		CaptureID:  captureID,
		CaptureSeq: seq,
		Mode:       normMode,
	}); err != nil {
		peer.capMu.Lock()
		if peer.active == act {
			peer.active = nil
		}
		peer.capMu.Unlock()
		return CompanionCaptureResult{}, fmt.Errorf("向远程音频伴侣发送开始采音指令失败：%w", err)
	}

	startTimer := time.NewTimer(companionStartTimeout)
	defer startTimer.Stop()

	var ack companionStartAck
	select {
	case ack = <-act.startedCh:
	case <-ctx.Done():
		_ = peer.sendJSON(CompanionControlMessage{
			Type:       "stop_capture",
			CaptureID:  captureID,
			CaptureSeq: seq,
		})
		peer.capMu.Lock()
		if peer.active == act {
			peer.active = nil
		}
		peer.capMu.Unlock()
		return CompanionCaptureResult{}, ctx.Err()
	case <-startTimer.C:
		_ = peer.sendJSON(CompanionControlMessage{
			Type:       "stop_capture",
			CaptureID:  captureID,
			CaptureSeq: seq,
		})
		peer.capMu.Lock()
		if peer.active == act {
			peer.active = nil
		}
		peer.capMu.Unlock()
		return CompanionCaptureResult{}, fmt.Errorf("等待远程音频伴侣「%s」响应超时，请检查网络连接", companionName)
	}

	if ack.err != nil {
		peer.capMu.Lock()
		if peer.active == act {
			peer.active = nil
		}
		peer.capMu.Unlock()
		return CompanionCaptureResult{}, ack.err
	}

	effective := normalizeCompanionCaptureMode(ack.effectiveMode)
	peer.capMu.Lock()
	if peer.active == act {
		act.mode = effective
	}
	peer.capMu.Unlock()
	m.publishChanged()

	// Supervise context cancellation so stop_capture is delivered cleanly on Stop/Pause/disconnect.
	go func() {
		select {
		case <-ctx.Done():
			_ = peer.sendJSON(CompanionControlMessage{
				Type:       "stop_capture",
				CaptureID:  captureID,
				CaptureSeq: seq,
			})
			select {
			case <-act.stoppedCh:
			case <-time.After(companionStopDrainWindow):
			}
			peer.capMu.Lock()
			if peer.active == act {
				peer.active = nil
			}
			peer.capMu.Unlock()
			act.finish(nil)
			m.publishChanged()
		case <-act.done:
			m.publishChanged()
		}
	}()

	return CompanionCaptureResult{
		CompanionID:   peer.id,
		CompanionName: companionName,
		EffectiveMode: effective,
		Notices:       ack.notices,
		Done:          act.done,
	}, nil
}

func normalizeCompanionCaptureMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "dual":
		return "dual"
	case "system":
		return "system"
	case "mic", "browser":
		return "mic"
	default:
		return "dual"
	}
}

// HandleWS accepts a persistent WebSocket connection from astrorder-companion.
func (m *AudioCompanionManager) HandleWS(w http.ResponseWriter, r *http.Request, authorizer *auth.Authenticator) {
	if authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := authorizer.AuthorizeBrowserWebSocket(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin validated by AuthorizeBrowserWebSocket
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(companionReadLimitBytes)
	defer conn.CloseNow()

	// Wait for initial "hello" handshake.
	helloCtx, helloCancel := context.WithTimeout(r.Context(), companionHelloTimeout)
	msgType, rawHello, err := conn.Read(helloCtx)
	helloCancel()
	if err != nil || msgType != websocket.MessageText {
		_ = conn.Close(websocket.StatusPolicyViolation, "hello required")
		return
	}

	var hello CompanionControlMessage
	if err := json.Unmarshal(rawHello, &hello); err != nil || hello.Type != "hello" {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid hello")
		return
	}

	peerID := strings.TrimSpace(hello.ID)
	if peerID == "" {
		peerID = randomAudioID("comp")
	}
	peerName := strings.TrimSpace(hello.Name)
	if peerName == "" {
		peerName = strings.TrimSpace(hello.Hostname)
	}
	if peerName == "" {
		peerName = "远程音频伴侣"
	}
	now := time.Now().UTC()
	peer := &companionPeer{
		id:                   peerID,
		name:                 peerName,
		hostname:             strings.TrimSpace(hello.Hostname),
		platform:             strings.TrimSpace(hello.Platform),
		version:              strings.TrimSpace(hello.Version),
		systemAudioSupported: hello.SystemAudioSupported,
		micSupported:         hello.MicSupported,
		connectedAt:          now,
		lastSeenAt:           now,
		conn:                 conn,
	}
	peer.lastActivityNano.Store(now.UnixNano())

	m.mu.Lock()
	replaced := m.peers[peerID]
	m.peers[peerID] = peer
	m.mu.Unlock()

	if replaced != nil && replaced != peer {
		replaced.capMu.Lock()
		prevAct := replaced.active
		replaced.active = nil
		replaced.capMu.Unlock()
		if prevAct != nil {
			prevAct.finish(errors.New("远程音频伴侣已重新连接"))
		}
		_ = replaced.conn.Close(websocket.StatusNormalClosure, "superseded by reconnect")
	}

	if err := peer.sendJSON(CompanionControlMessage{
		Type:          "welcome",
		ID:            peerID,
		ServerVersion: buildinfo.Version,
	}); err != nil {
		m.unregisterPeer(peer)
		return
	}

	log.Printf("[audio-companion] connected id=%s name=%q platform=%s system_audio=%v mic=%v",
		peer.id, peer.name, peer.platform, peer.systemAudioSupported, peer.micSupported)
	m.publishChanged()

	loopCtx, loopCancel := context.WithCancel(r.Context())
	defer loopCancel()

	// Periodic application-level keepalive ping so NAT/proxy idle timeouts never drop the tunnel.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(companionPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-ticker.C:
				if lastNano := peer.lastActivityNano.Load(); lastNano > 0 && time.Since(time.Unix(0, lastNano)) > companionIdleDisconnect {
					log.Printf("[audio-companion] keepalive timeout id=%s name=%q", peer.id, peer.name)
					loopCancel()
					return
				}
				if err := peer.sendJSON(CompanionControlMessage{Type: "ping"}); err != nil {
					loopCancel()
					return
				}
			}
		}
	}()

	defer func() {
		loopCancel()
		<-pingDone
		m.unregisterPeer(peer)
	}()

	for {
		mt, data, readErr := conn.Read(loopCtx)
		if readErr != nil {
			return
		}
		if mt == websocket.MessageBinary {
			peer.lastActivityNano.Store(time.Now().UTC().UnixNano())
			track, seq, pcm, ok := DecodeCompanionPCMFrame(data)
			if !ok || len(pcm) == 0 {
				continue
			}
			peer.capMu.RLock()
			act := peer.active
			peer.capMu.RUnlock()
			if act != nil && act.seq == seq && act.onPCM != nil {
				act.onPCM(track, pcm)
			}
			continue
		}
		if mt == websocket.MessageText {
			peer.lastActivityNano.Store(time.Now().UTC().UnixNano())
			var msg CompanionControlMessage
			if err := json.Unmarshal(data, &msg); err != nil {
				continue
			}
			peer.capMu.Lock()
			peer.lastSeenAt = time.Now().UTC()
			peer.capMu.Unlock()

			switch msg.Type {
			case "pong":
				// Keepalive acknowledged.
			case "hello":
				changed := false
				peer.capMu.Lock()
				if n := strings.TrimSpace(msg.Name); n != "" && n != peer.name {
					peer.name = n
					changed = true
				}
				peer.capMu.Unlock()
				if changed {
					m.publishChanged()
				}
			case "capture_started":
				peer.capMu.RLock()
				act := peer.active
				peer.capMu.RUnlock()
				if act != nil && (msg.CaptureSeq == 0 || msg.CaptureSeq == act.seq) && (msg.CaptureID == "" || msg.CaptureID == act.id) {
					select {
					case act.startedCh <- companionStartAck{
						effectiveMode: msg.EffectiveMode,
						notices:       msg.Notices,
					}:
					default:
					}
				}
			case "capture_error":
				errText := strings.TrimSpace(msg.Message)
				if errText == "" {
					errText = "远程音频伴侣采音异常"
				}
				peer.capMu.Lock()
				act := peer.active
				if act != nil && (msg.CaptureSeq == 0 || msg.CaptureSeq == act.seq) && (msg.CaptureID == "" || msg.CaptureID == act.id) {
					peer.active = nil
				} else {
					act = nil
				}
				peer.capMu.Unlock()
				if act != nil {
					select {
					case act.startedCh <- companionStartAck{err: errors.New(errText)}:
					default:
					}
					act.signalStopped()
					act.finish(errors.New(errText))
				}
			case "capture_stopped":
				peer.capMu.Lock()
				act := peer.active
				if act != nil && (msg.CaptureSeq == 0 || msg.CaptureSeq == act.seq) && (msg.CaptureID == "" || msg.CaptureID == act.id) {
					peer.active = nil
				} else {
					act = nil
				}
				peer.capMu.Unlock()
				if act != nil {
					act.signalStopped()
					var stopErr error
					if reason := strings.TrimSpace(msg.Reason); reason != "" && reason != "requested" {
						stopErr = errors.New(reason)
					}
					act.finish(stopErr)
				}
			}
		}
	}
}

func (m *AudioCompanionManager) unregisterPeer(peer *companionPeer) {
	if m == nil || peer == nil {
		return
	}
	removed := false
	m.mu.Lock()
	if cur, ok := m.peers[peer.id]; ok && cur == peer {
		delete(m.peers, peer.id)
		removed = true
	}
	m.mu.Unlock()

	peer.capMu.Lock()
	act := peer.active
	peer.active = nil
	peer.capMu.Unlock()
	if act != nil {
		select {
		case act.startedCh <- companionStartAck{err: fmt.Errorf("远程音频伴侣「%s」连接已断开", peer.name)}:
		default:
		}
		act.signalStopped()
		act.finish(fmt.Errorf("远程音频伴侣「%s」连接已断开", peer.name))
	}
	if removed {
		log.Printf("[audio-companion] disconnected id=%s name=%q", peer.id, peer.name)
		m.publishChanged()
	}
}

func findCompanionBinaryPath() string {
	if explicit := strings.TrimSpace(os.Getenv("ASTRORDER_COMPANION_BIN")); explicit != "" {
		if info, err := os.Stat(explicit); err == nil && info.Mode().IsRegular() {
			return explicit
		}
	}
	candidates := []string{}
	if exe, err := os.Executable(); err == nil && exe != "" {
		dir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(dir, "astrorder-companion.exe"),
			filepath.Join(dir, "..", "bin", "astrorder-companion.exe"),
		)
	}
	candidates = append(candidates,
		filepath.Join("app-server-go", "bin", "astrorder-companion.exe"),
		filepath.Join("bin", "astrorder-companion.exe"),
	)
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			return candidate
		}
	}
	return ""
}

func (s *Service) restorePreferredVoiceCompanion(ctx context.Context) {
	if s == nil || s.options.Store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pref, err := s.options.Store.GetPreference(ctx, PrefAudioPreferredVoiceCompanion)
	if err != nil || !pref.Exists || pref.Value == nil {
		return
	}
	var id string
	switch v := pref.Value.(type) {
	case string:
		id = strings.TrimSpace(v)
	case map[string]any:
		if raw, ok := v["companion_id"].(string); ok {
			id = strings.TrimSpace(raw)
		}
	}
	s.prefVoiceCompMu.Lock()
	s.preferredVoiceCompID = id
	s.prefVoiceCompMu.Unlock()
}

// PreferredVoiceCompanionID returns the persisted preferred remote audio companion ID for voice input.
func (s *Service) PreferredVoiceCompanionID(ctx context.Context) string {
	if s == nil {
		return ""
	}
	s.prefVoiceCompMu.RLock()
	id := s.preferredVoiceCompID
	s.prefVoiceCompMu.RUnlock()
	return id
}

// SetPreferredVoiceCompanionID persists the preferred remote audio companion ID for voice dictation
// (empty string resets to automatic selection; "local" forces local microphone).
func (s *Service) SetPreferredVoiceCompanionID(ctx context.Context, companionID string) error {
	if s == nil {
		return errors.New("audio service unavailable")
	}
	clean := strings.TrimSpace(companionID)
	s.prefVoiceCompMu.Lock()
	s.preferredVoiceCompID = clean
	s.prefVoiceCompMu.Unlock()
	if s.options.Store != nil {
		if ctx == nil || ctx.Err() != nil {
			ctx = context.Background()
		}
		if err := s.options.Store.SetPreference(ctx, PrefAudioPreferredVoiceCompanion, map[string]any{
			"companion_id": clean,
			"updated_at":   time.Now().UTC().Format(time.RFC3339),
		}, true); err != nil {
			return err
		}
	}
	if s.companions != nil {
		s.companions.publishChanged()
	}
	return nil
}

func (s *Service) handleCompanionsList(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"companions":                   s.companions.List(),
		"binary_available":             findCompanionBinaryPath() != "",
		"preferred_voice_companion_id": s.PreferredVoiceCompanionID(r.Context()),
	})
}

func (s *Service) handleCompanionPreferenceGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"preferred_voice_companion_id": s.PreferredVoiceCompanionID(r.Context()),
	})
}

func (s *Service) handleCompanionPreferencePut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var req struct {
		CompanionID               string `json:"companion_id"`
		PreferredVoiceCompanionID string `json:"preferred_voice_companion_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	target := strings.TrimSpace(req.CompanionID)
	if target == "" {
		target = strings.TrimSpace(req.PreferredVoiceCompanionID)
	}
	if err := s.SetPreferredVoiceCompanionID(r.Context(), target); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                           true,
		"preferred_voice_companion_id": s.PreferredVoiceCompanionID(r.Context()),
	})
}

func (s *Service) handleCompanionWS(w http.ResponseWriter, r *http.Request) {
	s.companions.HandleWS(w, r, s.authorizer)
}

func (s *Service) handleCompanionDownload(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	binPath := findCompanionBinaryPath()
	if binPath == "" {
		writeJSONError(w, http.StatusNotFound, "当前服务端未内置 astrorder-companion.exe 安装包，请先构建或同步伴侣程序。")
		return
	}
	file, err := os.Open(binPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "无法读取音频伴侣程序文件。")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeJSONError(w, http.StatusNotFound, "音频伴侣程序文件不可用。")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="astrorder-companion.exe"`)
	http.ServeContent(w, r, "astrorder-companion.exe", info.ModTime(), file)
}
