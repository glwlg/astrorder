package audio

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// NativeRecordingSegment is a finalized utterance captured by the backend-owned
// WASAPI / companion recording engine.
type NativeRecordingSegment struct {
	ID         string  `json:"id"`
	StartSec   float64 `json:"start_sec"`
	EndSec     float64 `json:"end_sec"`
	Text       string  `json:"text"`
	Speaker    string  `json:"speaker,omitempty"`
	ClusterID  string  `json:"cluster_id,omitempty"`
	ProfileID  string  `json:"profile_id,omitempty"`
	Track      string  `json:"track,omitempty"`
	Bookmarked bool    `json:"bookmarked,omitempty"`
}

// NativeRecordingStartRequest starts a backend-owned native recording session
// decoupled from WebView2 / browser WebSocket lifetime.
type NativeRecordingStartRequest struct {
	Mode        string `json:"mode,omitempty"` // dual | system | mic
	CompanionID string `json:"companion_id,omitempty"`
	MeetingID   string `json:"meeting_id,omitempty"`
	Title       string `json:"title,omitempty"`
	OffsetSec   int    `json:"offset_sec,omitempty"`
}

// NativeRecordingStatus is the canonical live snapshot returned by
// GET /api/v1/audio/native-recording/status and emitted on EventHub.
type NativeRecordingStatus struct {
	State          string                   `json:"state"` // idle | recording | paused | stopping
	SessionID      string                   `json:"session_id,omitempty"`
	MeetingID      string                   `json:"meeting_id,omitempty"`
	Title          string                   `json:"title,omitempty"`
	Mode           string                   `json:"mode,omitempty"`
	EffectiveMode  string                   `json:"effective_mode,omitempty"`
	CompanionID    string                   `json:"companion_id,omitempty"`
	CompanionName  string                   `json:"companion_name,omitempty"`
	VadEngine      string                   `json:"vad_engine,omitempty"`
	ElapsedSeconds int                      `json:"elapsed_seconds"`
	RMS            float64                  `json:"rms"`
	LiveText       string                   `json:"live_text,omitempty"`
	LiveStartSec   int                      `json:"live_start_sec,omitempty"`
	SegmentCount   int                      `json:"segment_count"`
	Segments       []NativeRecordingSegment `json:"segments,omitempty"`
	Notices        []string                 `json:"notices,omitempty"`
	Completed      bool                     `json:"completed,omitempty"`
	LastError      string                   `json:"last_error,omitempty"`
}

type nativeCaptureFunc func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error)
type nativeTranscribeFunc func(ctx context.Context, pcm16 []byte) (string, error)
type nativeListCompanionsFunc func() []AudioCompanionInfo
type nativeStartCompanionFunc func(ctx context.Context, companionID, mode string, onPCM func(track byte, pcm []byte)) (CompanionCaptureResult, error)

type nativeRecordingManager struct {
	svc              *Service
	captureFn        nativeCaptureFunc
	transcribeFn     nativeTranscribeFunc
	listCompanionsFn nativeListCompanionsFunc
	startCompanionFn nativeStartCompanionFunc
	persistInterval  time.Duration

	mu              sync.Mutex
	active          *nativeRecordingSession
	last            NativeRecordingStatus
	lastCompanionID string

	dictMu     sync.Mutex
	dictCancel context.CancelFunc
	dictDone   <-chan error
	dictBuf    []byte
	dictStart  time.Time
}

type nativeRecordingSession struct {
	mgr *nativeRecordingManager

	sessionID     string
	meetingID     string
	title         string
	mode          string
	effectiveMode string
	companionID   string
	companionName string
	vadEngine     string
	offsetSec     int

	ctx           context.Context
	cancel        context.CancelFunc
	captureCtx    context.Context
	cancelCapture context.CancelFunc
	unregister    func()
	unregisterD   func()
	diarizer      *MeetingDiarizer

	paused             atomic.Bool
	stopping           atomic.Bool
	pendingBookmark    atomic.Bool
	maxRMSBits         atomic.Uint64
	lastRMSBits        atomic.Uint64
	dirtySegVer        atomic.Uint64
	persistedSegVer    atomic.Uint64
	lastPersistElapsed atomic.Int64

	tracksMu          sync.Mutex
	tracksWg          sync.WaitGroup
	activeTracks      []chan diarizedTrackMsg
	captureDoneChans  []<-chan error
	companionWaitDone chan struct{}
	levelDone         chan struct{}
	elapsedDone       chan struct{}
	persistDone       chan struct{}
	closeTracksOnce   sync.Once

	stateMu        sync.Mutex
	state          string
	elapsedSeconds int
	liveText       string
	liveStartSec   int
	segments       []NativeRecordingSegment
	notices        []string
	lastError      string
	completed      bool
}

func newNativeRecordingManager(svc *Service) *nativeRecordingManager {
	return &nativeRecordingManager{
		svc: svc,
		captureFn: func(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
			return startWASAPICapture(ctx, loopback, onPCM)
		},
		transcribeFn: func(ctx context.Context, pcm16 []byte) (string, error) {
			if svc == nil || svc.plugin == nil {
				return "", errors.New("本地语音转写引擎未初始化")
			}
			return svc.plugin.TranscribePCM(ctx, pcm16)
		},
		listCompanionsFn: func() []AudioCompanionInfo {
			if svc == nil || svc.companions == nil {
				return nil
			}
			return svc.companions.List()
		},
		startCompanionFn: func(ctx context.Context, companionID, mode string, onPCM func(track byte, pcm []byte)) (CompanionCaptureResult, error) {
			if svc == nil || svc.companions == nil {
				return CompanionCaptureResult{}, errors.New("音频伴侣管理器未初始化")
			}
			return svc.companions.StartCapture(ctx, companionID, mode, onPCM)
		},
		last: NativeRecordingStatus{State: "idle"},
	}
}

// pickAutoCompanion selects the best online remote Audio Companion when the
// caller didn't explicitly pin "local" or a specific companion_id (e.g. global
// hotkey Ctrl+Alt+R, Alt+Space HUD, or voice dictation on a mic-less RDP host).
func (m *nativeRecordingManager) pickAutoCompanion(requireMic bool) (AudioCompanionInfo, bool) {
	if m == nil || m.listCompanionsFn == nil {
		return AudioCompanionInfo{}, false
	}
	list := m.listCompanionsFn()
	if len(list) == 0 {
		return AudioCompanionInfo{}, false
	}
	m.mu.Lock()
	preferred := m.lastCompanionID
	m.mu.Unlock()

	var preferredMatch *AudioCompanionInfo
	var micMatch *AudioCompanionInfo
	var firstIdle *AudioCompanionInfo
	for i := range list {
		c := &list[i]
		if c.Capturing {
			continue
		}
		if requireMic && !c.MicSupported {
			continue
		}
		if preferred != "" && c.ID == preferred {
			preferredMatch = c
			break
		}
		if c.MicSupported && micMatch == nil {
			micMatch = c
		}
		if firstIdle == nil {
			firstIdle = c
		}
	}
	if preferredMatch != nil {
		return *preferredMatch, true
	}
	if micMatch != nil {
		return *micMatch, true
	}
	if firstIdle != nil {
		return *firstIdle, true
	}
	return AudioCompanionInfo{}, false
}

func (m *nativeRecordingManager) publish(eventType string, payload map[string]any) {
	if m == nil || m.svc == nil || m.svc.options.Publisher == nil {
		return
	}
	_ = m.svc.options.Publisher.Publish(m.svc.appCtx, eventType, payload)
}

func (m *nativeRecordingManager) Status() NativeRecordingStatus {
	m.mu.Lock()
	active := m.active
	last := m.last
	m.mu.Unlock()
	if active != nil {
		return active.snapshot()
	}
	return last
}

func (m *nativeRecordingManager) Close() {
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if active != nil {
		_, _ = m.Stop()
	}
	m.dictMu.Lock()
	cancel := m.dictCancel
	m.dictCancel = nil
	m.dictBuf = nil
	m.dictMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *nativeRecordingSession) snapshot() NativeRecordingStatus {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	segs := make([]NativeRecordingSegment, len(s.segments))
	copy(segs, s.segments)
	notices := make([]string, len(s.notices))
	copy(notices, s.notices)
	return NativeRecordingStatus{
		State:          s.state,
		SessionID:      s.sessionID,
		MeetingID:      s.meetingID,
		Title:          s.title,
		Mode:           s.mode,
		EffectiveMode:  s.effectiveMode,
		CompanionID:    s.companionID,
		CompanionName:  s.companionName,
		VadEngine:      s.vadEngine,
		ElapsedSeconds: s.elapsedSeconds,
		RMS:            math.Float64frombits(s.lastRMSBits.Load()),
		LiveText:       s.liveText,
		LiveStartSec:   s.liveStartSec,
		SegmentCount:   len(segs),
		Segments:       segs,
		Notices:        notices,
		Completed:      s.completed,
		LastError:      s.lastError,
	}
}

func (s *nativeRecordingSession) statusMap() map[string]any {
	snap := s.snapshot()
	raw, _ := json.Marshal(snap)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func (s *nativeRecordingSession) recordRMS(pcm []byte) {
	if len(pcm) == 0 || s.paused.Load() {
		return
	}
	rms := ComputePCM16RMS(pcm)
	for {
		oldBits := s.maxRMSBits.Load()
		if rms <= math.Float64frombits(oldBits) {
			return
		}
		if s.maxRMSBits.CompareAndSwap(oldBits, math.Float64bits(rms)) {
			return
		}
	}
}

func (s *nativeRecordingSession) enqueuePCM(ch chan diarizedTrackMsg, pcm []byte) {
	if len(pcm) == 0 || s.paused.Load() {
		return
	}
	copied := make([]byte, len(pcm))
	copy(copied, pcm)
	select {
	case ch <- diarizedTrackMsg{pcm: copied}:
	default:
	}
}

func (m *nativeRecordingManager) Start(req NativeRecordingStartRequest) (NativeRecordingStatus, error) {
	m.mu.Lock()
	if m.active != nil {
		snap := m.active.snapshot()
		m.mu.Unlock()
		return snap, nil
	}
	m.mu.Unlock()

	if m.svc != nil && m.svc.plugin != nil {
		st := m.svc.plugin.Status()
		pluginState, _ := st["state"].(string)
		if pluginState == "starting" || pluginState == "installing" {
			return NativeRecordingStatus{State: "idle"}, errors.New("本地语音转写引擎正在加载中，请稍候几秒再试")
		}
		if pluginState != "" && pluginState != "running" {
			return NativeRecordingStatus{State: "idle"}, errors.New("本地语音转写引擎未启动，请先启用本地语音转写")
		}
	}

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	companionID := strings.TrimSpace(req.CompanionID)
	autoCompanionNotice := ""
	if strings.EqualFold(companionID, "local") {
		companionID = ""
	} else if companionID == "" {
		if comp, ok := m.pickAutoCompanion(mode != "system"); ok {
			companionID = comp.ID
			autoCompanionNotice = "已自动连接远程音频伴侣「" + comp.Name + "」录制"
		}
	}
	if companionID != "" {
		mode = normalizeCompanionCaptureMode(mode)
		m.mu.Lock()
		m.lastCompanionID = companionID
		m.mu.Unlock()
	} else {
		switch mode {
		case "system", "mic", "dual":
		default:
			mode = "dual"
		}
	}
	offsetSec := req.OffsetSec
	if offsetSec < 0 {
		offsetSec = 0
	}

	parentCtx := context.Background()
	if m.svc != nil && m.svc.appCtx != nil {
		parentCtx = m.svc.appCtx
	}
	ctx, cancel := context.WithCancel(parentCtx)
	captureCtx, cancelCapture := context.WithCancel(ctx)

	var unregisterStream func()
	if m.svc != nil {
		_, unregisterStream = m.svc.registerMeetingStream(cancel)
	} else {
		unregisterStream = func() {}
	}

	var profiles []SpeakerProfile
	if m.svc != nil && m.svc.speakerProfiles != nil {
		profiles, _ = m.svc.speakerProfiles.List(ctx)
	}
	var vp *VoiceprintManager
	var sc *SessionEmbeddingCache
	if m.svc != nil {
		vp = m.svc.voiceprint
		sc = m.svc.sessionCache
	}
	diarizer := newMeetingDiarizer("", vp, sc, profiles)
	if m.svc != nil && m.svc.options.Store != nil {
		if pref, err := m.svc.options.Store.GetPreference(ctx, "noosphere:identity"); err == nil && pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				var id struct {
					OwnerName string `json:"owner_name"`
				}
				if json.Unmarshal(raw, &id) == nil && strings.TrimSpace(id.OwnerName) != "" {
					diarizer.SetSelfSpeakerName(id.OwnerName)
				}
			}
		}
	}
	var unregisterDiarizer func()
	if m.svc != nil {
		unregisterDiarizer = m.svc.registerDiarizer(diarizer)
	} else {
		unregisterDiarizer = func() {}
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "会议纪要 " + time.Now().Format("2006-01-02 15:04")
	}
	// Always bind a single canonical MeetingID at recording start so hotkey triggers,
	// periodic auto-save, incremental auto-summarize, and Stop all update ONE meeting.
	meetingID := strings.TrimSpace(req.MeetingID)
	if meetingID == "" {
		meetingID = randomAudioID("mtg")
	}

	sess := &nativeRecordingSession{
		mgr:            m,
		sessionID:      diarizer.SessionID(),
		meetingID:      meetingID,
		title:          title,
		mode:          mode,
		effectiveMode: mode,
		companionID:   companionID,
		offsetSec:     offsetSec,
		ctx:           ctx,
		cancel:        cancel,
		captureCtx:    captureCtx,
		cancelCapture: cancelCapture,
		unregister:    unregisterStream,
		unregisterD:   unregisterDiarizer,
		diarizer:      diarizer,
		state:         "recording",
		elapsedSeconds: offsetSec,
	}

	vadCfg := VADConfig{
		Threshold:          0.48,
		MinSilenceDuration: 0.35,
		MinSpeechDuration:  0.25,
		MaxSpeechDuration:  8.0,
		WindowSize:         vadFrameSize,
	}
	usedNeuralVAD := false

	spawnTrack := func(trackName string) chan diarizedTrackMsg {
		var vad VADSession
		if vp != nil {
			var neural bool
			vad, neural = vp.NewVAD(vadCfg)
			if neural {
				usedNeuralVAD = true
			}
		} else {
			vad = NewAdaptiveVAD(vadCfg)
		}
		ch := make(chan diarizedTrackMsg, 512)
		sess.tracksMu.Lock()
		sess.activeTracks = append(sess.activeTracks, ch)
		sess.tracksMu.Unlock()

		sess.tracksWg.Add(1)
		go func() {
			defer sess.tracksWg.Done()
			defer vad.Close()

			type queuedSpeechChunk struct {
				chunk      SpeechChunk
				bookmarked bool
			}

			var (
				preRollPCM        []byte
				previewPCM        []byte
				previewBytesSince int
				previewStart      int
				emitCh            = make(chan queuedSpeechChunk, 64)
				emitWg            sync.WaitGroup
				previewWg         sync.WaitGroup
				emitInFlight      atomic.Int32
				previewInFlight   atomic.Bool
				previewGen        atomic.Uint64
			)
			const (
				maxPreRollBytes    = VADSampleRate * 2 * 4 / 10
				maxPreviewBytes    = VADSampleRate * 2 * 10
				previewCadenceByte = VADSampleRate * 2 * 11 / 10
			)

			emitChunk := func(chunk SpeechChunk, bookmarked bool) {
				if len(chunk.PCM16) < (VADSampleRate/4)*2 {
					return
				}
				subChunks := diarizer.SplitChunkBySpeakerChange(chunk)
				for subIdx, sub := range subChunks {
					if len(sub.PCM16) < (VADSampleRate/4)*2 {
						continue
					}
					text, err := m.transcribeFn(ctx, sub.PCM16)
					if err != nil {
						if ctx.Err() == nil {
							log.Printf("[native-recording] TranscribePCM track=%s bytes=%d err=%v", trackName, len(sub.PCM16), err)
						}
						continue
					}
					text = strings.TrimSpace(text)
					if text == "" {
						continue
					}
					sess.stateMu.Lock()
					curElapsed := sess.elapsedSeconds
					sess.stateMu.Unlock()
					segStart := float64(offsetSec) + sub.StartSeconds()
					if segStart < float64(offsetSec) {
						segStart = float64(curElapsed)
					}
					segEnd := segStart + float64(len(sub.PCM16))/float64(VADSampleRate*2)
					segID := randomAudioID("seg")
					assign := diarizer.AssignUtterance(segID, trackName, segStart, sub.PCM16)
					segBookmarked := (bookmarked || sess.pendingBookmark.Swap(false)) && subIdx == len(subChunks)-1
					seg := NativeRecordingSegment{
						ID:         segID,
						StartSec:   math.Round(segStart*10) / 10,
						EndSec:     math.Round(segEnd*10) / 10,
						Text:       text,
						Speaker:    assign.Speaker,
						ClusterID:  assign.ClusterID,
						ProfileID:  assign.ProfileID,
						Track:      trackName,
						Bookmarked: segBookmarked,
					}
					sess.stateMu.Lock()
					sess.segments = append(sess.segments, seg)
					sess.liveText = ""
					segCount := len(sess.segments)
					sess.stateMu.Unlock()
					sess.dirtySegVer.Add(1)

					m.publish("audio.native_recording.segment", map[string]any{
						"session_id":    sess.sessionID,
						"meeting_id":    sess.meetingID,
						"segment":       seg,
						"segment_count": segCount,
					})

					if m.svc != nil {
						if whisperHook := m.svc.getMeetingWhisperHook(); whisperHook != nil {
							go func(mID, spk, txt string, sec int, sID string) {
								wCtx, wCancel := context.WithTimeout(ctx, 5*time.Second)
								defer wCancel()
								whispers := whisperHook(wCtx, mID, spk, txt, sec)
								if len(whispers) > 0 {
									m.publish("audio.native_recording.whisper", map[string]any{
										"session_id": sess.sessionID,
										"segment_id": sID,
										"whispers":   whispers,
									})
								}
							}(sess.sessionID, assign.Speaker, text, int(segStart), segID)
						}
					}
				}
			}

			emitWg.Add(1)
			go func() {
				defer emitWg.Done()
				for item := range emitCh {
					emitInFlight.Add(1)
					emitChunk(item.chunk, item.bookmarked)
					emitInFlight.Add(-1)
				}
			}()

			enqueueEmit := func(ck SpeechChunk, bookmarked bool) {
				if len(ck.PCM16) < (VADSampleRate/4)*2 {
					return
				}
				select {
				case emitCh <- queuedSpeechChunk{chunk: ck, bookmarked: bookmarked}:
				case <-ctx.Done():
				}
			}

			for msg := range ch {
				if msg.flush {
					chunks := vad.Flush()
					previewGen.Add(1)
					previewPCM = previewPCM[:0]
					previewBytesSince = 0
					for i, ck := range chunks {
						enqueueEmit(ck, msg.bookmarked && i == len(chunks)-1)
					}
					continue
				}
				if len(msg.pcm) == 0 {
					continue
				}
				chunks := vad.AcceptPCM16(msg.pcm)
				if len(chunks) > 0 {
					previewGen.Add(1)
					previewPCM = previewPCM[:0]
					previewBytesSince = 0
					for _, ck := range chunks {
						enqueueEmit(ck, false)
					}
					continue
				}
				if vad.IsSpeech() {
					if len(previewPCM) == 0 {
						sess.stateMu.Lock()
						previewStart = sess.elapsedSeconds
						sess.stateMu.Unlock()
						if len(preRollPCM) > 0 {
							previewPCM = append(previewPCM, preRollPCM...)
							preRollPCM = preRollPCM[:0]
						}
					}
					previewPCM = append(previewPCM, msg.pcm...)
					if len(previewPCM) > maxPreviewBytes {
						previewPCM = append(previewPCM[:0], previewPCM[len(previewPCM)-maxPreviewBytes:]...)
					}
					previewBytesSince += len(msg.pcm)
					if previewBytesSince >= previewCadenceByte && emitInFlight.Load() == 0 && len(emitCh) == 0 && previewInFlight.CompareAndSwap(false, true) {
						snap := append([]byte(nil), previewPCM...)
						gen := previewGen.Load()
						pStart := previewStart
						previewBytesSince = 0
						previewWg.Add(1)
						go func() {
							defer previewWg.Done()
							defer previewInFlight.Store(false)
							pCtx, pCancel := context.WithTimeout(ctx, 4*time.Second)
							defer pCancel()
							t, err := m.transcribeFn(pCtx, snap)
							if err != nil || previewGen.Load() != gen {
								return
							}
							t = strings.TrimSpace(t)
							if t == "" {
								return
							}
							sess.stateMu.Lock()
							sess.liveText = t
							sess.liveStartSec = pStart
							sess.stateMu.Unlock()
							m.publish("audio.native_recording.partial", map[string]any{
								"session_id": sess.sessionID,
								"text":       t,
								"start_sec":  pStart,
								"track":      trackName,
							})
						}()
					}
				} else {
					preRollPCM = append(preRollPCM, msg.pcm...)
					if len(preRollPCM) > maxPreRollBytes {
						preRollPCM = append(preRollPCM[:0], preRollPCM[len(preRollPCM)-maxPreRollBytes:]...)
					}
				}
			}

			for _, ck := range vad.Flush() {
				enqueueEmit(ck, false)
			}
			close(emitCh)
			previewWg.Wait()
			emitWg.Wait()
		}()
		return ch
	}

	cleanupOnError := func() {
		cancelCapture()
		cancel()
		sess.tracksMu.Lock()
		tracks := append([]chan diarizedTrackMsg(nil), sess.activeTracks...)
		sess.activeTracks = nil
		sess.tracksMu.Unlock()
		for _, ch := range tracks {
			close(ch)
		}
		sess.tracksWg.Wait()
		unregisterDiarizer()
		unregisterStream()
	}

	if companionID != "" {
		if m.startCompanionFn == nil {
			cleanupOnError()
			return NativeRecordingStatus{State: "idle"}, errors.New("音频伴侣管理器未初始化")
		}
		var sysCh, micCh chan diarizedTrackMsg
		if mode == "system" || mode == "dual" {
			sysCh = spawnTrack("system")
		}
		if mode == "mic" || mode == "dual" {
			micCh = spawnTrack("mic")
		}
		capRes, capErr := m.startCompanionFn(captureCtx, companionID, mode, func(track byte, pcm []byte) {
			sess.recordRMS(pcm)
			switch track {
			case CompanionTrackSystem:
				if sysCh != nil {
					sess.enqueuePCM(sysCh, pcm)
				} else if micCh != nil {
					sess.enqueuePCM(micCh, pcm)
				}
			default:
				if micCh != nil {
					sess.enqueuePCM(micCh, pcm)
				} else if sysCh != nil {
					sess.enqueuePCM(sysCh, pcm)
				}
			}
		})
		if capErr != nil {
			cleanupOnError()
			return NativeRecordingStatus{State: "idle"}, capErr
		}
		sess.companionName = capRes.CompanionName
		sess.effectiveMode = capRes.EffectiveMode
		if autoCompanionNotice != "" {
			sess.notices = append(sess.notices, autoCompanionNotice)
		}
		sess.notices = append(sess.notices, capRes.Notices...)
		sess.companionWaitDone = make(chan struct{})
		go func() {
			defer close(sess.companionWaitDone)
			if err, ok := <-capRes.Done; ok && err != nil && captureCtx.Err() == nil {
				sess.stateMu.Lock()
				sess.lastError = err.Error()
				sess.stateMu.Unlock()
				m.publish("audio.native_recording.state", sess.statusMap())
			}
		}()
	} else {
		switch mode {
		case "system":
			sysCh := spawnTrack("system")
			doneCh, err := m.captureFn(captureCtx, true, func(pcm []byte) {
				sess.recordRMS(pcm)
				sess.enqueuePCM(sysCh, pcm)
			})
			if err != nil {
				cleanupOnError()
				return NativeRecordingStatus{State: "idle"}, errors.New("无法开启系统声音采集：" + err.Error())
			}
			sess.captureDoneChans = append(sess.captureDoneChans, doneCh)

		case "mic":
			micCh := spawnTrack("mic")
			doneCh, err := m.captureFn(captureCtx, false, func(pcm []byte) {
				sess.recordRMS(pcm)
				sess.enqueuePCM(micCh, pcm)
			})
			if err != nil {
				cleanupOnError()
				return NativeRecordingStatus{State: "idle"}, errors.New("无法开启本机麦克风采集：" + err.Error())
			}
			sess.captureDoneChans = append(sess.captureDoneChans, doneCh)

		default: // dual
			sysCh := spawnTrack("system")
			sysDone, err := m.captureFn(captureCtx, true, func(pcm []byte) {
				sess.recordRMS(pcm)
				sess.enqueuePCM(sysCh, pcm)
			})
			if err != nil {
				cleanupOnError()
				return NativeRecordingStatus{State: "idle"}, errors.New("无法开启系统声音采集：" + err.Error())
			}
			sess.captureDoneChans = append(sess.captureDoneChans, sysDone)

			micCh := spawnTrack("mic")
			micDone, micErr := m.captureFn(captureCtx, false, func(pcm []byte) {
				sess.recordRMS(pcm)
				sess.enqueuePCM(micCh, pcm)
			})
			if micErr != nil {
				close(micCh)
				sess.tracksMu.Lock()
				for i, tc := range sess.activeTracks {
					if tc == micCh {
						sess.activeTracks = append(sess.activeTracks[:i], sess.activeTracks[i+1:]...)
						break
					}
				}
				sess.tracksMu.Unlock()
				sess.effectiveMode = "system"
				if errors.Is(micErr, ErrNoCaptureDevice) {
					sess.notices = append(sess.notices, "未检测到可用麦克风，已自动以「仅系统声音」模式录制")
				} else {
					sess.notices = append(sess.notices, "本地麦克风暂不可用，已自动以「仅系统声音」模式录制")
				}
			} else {
				sess.captureDoneChans = append(sess.captureDoneChans, micDone)
			}
		}
	}

	if usedNeuralVAD {
		sess.vadEngine = "silero"
	} else {
		sess.vadEngine = "adaptive"
	}

	// Elapsed ticker (1s)
	sess.elapsedDone = make(chan struct{})
	go func() {
		defer close(sess.elapsedDone)
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-captureCtx.Done():
				return
			case <-ticker.C:
				if !sess.paused.Load() {
					sess.stateMu.Lock()
					sess.elapsedSeconds++
					sess.stateMu.Unlock()
				}
			}
		}
	}()

	// Waveform level publisher (~12 fps)
	sess.levelDone = make(chan struct{})
	go func() {
		defer close(sess.levelDone)
		ticker := time.NewTicker(85 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-captureCtx.Done():
				return
			case <-ticker.C:
				rms := 0.0
				if !sess.paused.Load() {
					rms = math.Float64frombits(sess.maxRMSBits.Swap(0))
				}
				sess.lastRMSBits.Store(math.Float64bits(rms))
				sess.stateMu.Lock()
				elapsed := sess.elapsedSeconds
				st := sess.state
				sess.stateMu.Unlock()
				m.publish("audio.native_recording.level", map[string]any{
					"session_id":      sess.sessionID,
					"rms":             rms,
					"elapsed_seconds": elapsed,
					"state":           st,
				})
			}
		}
	}()

	// Crash-safe periodic backend auto-persistence (every 15s when new segments arrive)
	persistEvery := m.persistInterval
	if persistEvery <= 0 {
		persistEvery = 15 * time.Second
	}
	sess.persistDone = make(chan struct{})
	go func() {
		defer close(sess.persistDone)
		ticker := time.NewTicker(persistEvery)
		defer ticker.Stop()
		for {
			select {
			case <-captureCtx.Done():
				return
			case <-ticker.C:
				curVer := sess.dirtySegVer.Load()
				if curVer == 0 {
					continue
				}
				sess.stateMu.Lock()
				elapsed := sess.elapsedSeconds
				sess.stateMu.Unlock()
				if curVer > sess.persistedSegVer.Load() || int64(elapsed)-sess.lastPersistElapsed.Load() >= 15 {
					sess.persistSnapshot(parentCtx, false)
				}
			}
		}
	}()

	m.mu.Lock()
	m.active = sess
	m.mu.Unlock()

	snap := sess.snapshot()
	m.publish("audio.native_recording.state", sess.statusMap())
	return snap, nil
}

func (s *nativeRecordingSession) persistSnapshot(parentCtx context.Context, finalized bool) {
	if s == nil || s.mgr == nil || s.mgr.svc == nil {
		return
	}
	hook := s.mgr.svc.getNativeRecordingPersistHook()
	if hook == nil {
		return
	}
	curVer := s.dirtySegVer.Load()
	snap := s.snapshot()
	if len(snap.Segments) == 0 {
		return
	}
	if parentCtx == nil || parentCtx.Err() != nil {
		parentCtx = context.Background()
	}
	pCtx, cancel := context.WithTimeout(parentCtx, 8*time.Second)
	defer cancel()
	if err := hook(pCtx, snap, finalized); err != nil {
		log.Printf("[native-recording] auto-persist meeting=%s finalized=%v segs=%d err=%v", snap.MeetingID, finalized, len(snap.Segments), err)
		return
	}
	s.persistedSegVer.Store(curVer)
	s.lastPersistElapsed.Store(int64(snap.ElapsedSeconds))
}

func (m *nativeRecordingManager) Pause() (NativeRecordingStatus, error) {
	m.mu.Lock()
	sess := m.active
	m.mu.Unlock()
	if sess == nil {
		return m.Status(), errors.New("当前没有进行中的原生录音")
	}
	sess.paused.Store(true)
	sess.lastRMSBits.Store(0)
	sess.stateMu.Lock()
	if sess.state == "recording" {
		sess.state = "paused"
	}
	sess.stateMu.Unlock()
	snap := sess.snapshot()
	if len(snap.Segments) > 0 {
		go sess.persistSnapshot(context.Background(), false)
	}
	m.publish("audio.native_recording.state", sess.statusMap())
	return snap, nil
}

func (m *nativeRecordingManager) Resume() (NativeRecordingStatus, error) {
	m.mu.Lock()
	sess := m.active
	m.mu.Unlock()
	if sess == nil {
		return m.Status(), errors.New("当前没有进行中的原生录音")
	}
	sess.paused.Store(false)
	sess.stateMu.Lock()
	if sess.state == "paused" {
		sess.state = "recording"
	}
	sess.stateMu.Unlock()
	snap := sess.snapshot()
	m.publish("audio.native_recording.state", sess.statusMap())
	return snap, nil
}

func (m *nativeRecordingManager) Bookmark() (NativeRecordingStatus, error) {
	m.mu.Lock()
	sess := m.active
	m.mu.Unlock()
	if sess == nil {
		return m.Status(), errors.New("当前没有进行中的原生录音")
	}
	sess.pendingBookmark.Store(true)
	sess.tracksMu.Lock()
	tracks := append([]chan diarizedTrackMsg(nil), sess.activeTracks...)
	sess.tracksMu.Unlock()
	for _, ch := range tracks {
		select {
		case ch <- diarizedTrackMsg{flush: true, bookmarked: true}:
		default:
		}
	}
	return sess.snapshot(), nil
}

func (m *nativeRecordingManager) Stop() (NativeRecordingStatus, error) {
	m.mu.Lock()
	sess := m.active
	m.mu.Unlock()
	if sess == nil {
		return m.Status(), nil
	}
	if !sess.stopping.CompareAndSwap(false, true) {
		return sess.snapshot(), nil
	}

	sess.stateMu.Lock()
	sess.state = "stopping"
	sess.stateMu.Unlock()
	m.publish("audio.native_recording.state", sess.statusMap())

	sess.closeTracksOnce.Do(func() {
		sess.cancelCapture()
		for _, d := range sess.captureDoneChans {
			<-d
		}
		if sess.companionWaitDone != nil {
			<-sess.companionWaitDone
		}
		if sess.levelDone != nil {
			<-sess.levelDone
		}
		if sess.elapsedDone != nil {
			<-sess.elapsedDone
		}
		if sess.persistDone != nil {
			<-sess.persistDone
		}
		sess.tracksMu.Lock()
		tracks := append([]chan diarizedTrackMsg(nil), sess.activeTracks...)
		sess.activeTracks = nil
		sess.tracksMu.Unlock()
		for _, ch := range tracks {
			close(ch)
		}
		sess.tracksWg.Wait()
	})

	if refined := sess.diarizer.RefineAll(); len(refined) > 0 {
		bySeg := make(map[string]SpeakerRefinement, len(refined))
		for _, r := range refined {
			bySeg[r.SegmentID] = r
		}
		sess.stateMu.Lock()
		for i := range sess.segments {
			if r, ok := bySeg[sess.segments[i].ID]; ok {
				sess.segments[i].Speaker = r.Speaker
				sess.segments[i].ClusterID = r.ClusterID
				sess.segments[i].ProfileID = r.ProfileID
			}
		}
		sess.stateMu.Unlock()
		m.publish("audio.native_recording.speakers", map[string]any{
			"session_id":  sess.sessionID,
			"assignments": refined,
		})
	}

	sess.cancel()
	sess.unregisterD()
	sess.unregister()

	sess.stateMu.Lock()
	sess.state = "idle"
	sess.completed = true
	sess.liveText = ""
	sess.stateMu.Unlock()
	sess.lastRMSBits.Store(0)

	// Unconditionally persist the full finalized transcript + refined speakers + duration
	// directly on the backend before returning so no UI disconnect or empty meeting_id can ever lose it.
	sess.persistSnapshot(context.Background(), true)

	finalSnap := sess.snapshot()
	m.mu.Lock()
	if m.active == sess {
		m.active = nil
	}
	m.last = finalSnap
	m.mu.Unlock()

	m.publish("audio.native_recording.state", sess.statusMap())
	return finalSnap, nil
}

// --- Native WASAPI Mic Dictation (for FluidUI Chat & Command HUD) ---

func (m *nativeRecordingManager) StartDictation() error {
	m.dictMu.Lock()
	if m.dictCancel != nil {
		m.dictMu.Unlock()
		return nil
	}
	parentCtx := context.Background()
	if m.svc != nil && m.svc.appCtx != nil {
		parentCtx = m.svc.appCtx
	}
	ctx, cancel := context.WithCancel(parentCtx)
	m.dictBuf = m.dictBuf[:0]
	m.dictStart = time.Now()
	appendPCM := func(pcm []byte) {
		if len(pcm) == 0 {
			return
		}
		m.dictMu.Lock()
		// Cap at ~60s of 16kHz mono PCM16 (~1.92 MB)
		if len(m.dictBuf) < 16000*2*60 {
			m.dictBuf = append(m.dictBuf, pcm...)
		}
		m.dictMu.Unlock()
	}

	var done <-chan error
	var err error
	// If an online remote Audio Companion with a microphone is connected (e.g.
	// office laptop companion while RDPing into a mic-less home desktop), prefer
	// it cleanly and fall back to local WASAPI mic if unavailable.
	if comp, ok := m.pickAutoCompanion(true); ok && m.startCompanionFn != nil {
		if capRes, compErr := m.startCompanionFn(ctx, comp.ID, "mic", func(_ byte, pcm []byte) {
			appendPCM(pcm)
		}); compErr == nil {
			done = capRes.Done
		} else {
			done, err = m.captureFn(ctx, false, appendPCM)
		}
	} else {
		done, err = m.captureFn(ctx, false, appendPCM)
	}
	if err != nil {
		cancel()
		m.dictMu.Unlock()
		return errors.New("无法开启麦克风：" + err.Error())
	}
	m.dictCancel = cancel
	m.dictDone = done
	m.dictMu.Unlock()
	return nil
}

func (m *nativeRecordingManager) StopDictation(ctx context.Context) (string, float64, error) {
	m.dictMu.Lock()
	cancel := m.dictCancel
	done := m.dictDone
	started := m.dictStart
	m.dictCancel = nil
	m.dictDone = nil
	m.dictMu.Unlock()

	if cancel == nil {
		return "", 0, nil
	}
	cancel()
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}

	m.dictMu.Lock()
	pcm := append([]byte(nil), m.dictBuf...)
	m.dictBuf = nil
	m.dictMu.Unlock()

	dur := time.Since(started).Seconds()
	if len(pcm) < (VADSampleRate/5)*2 {
		return "", dur, nil
	}
	tCtx, tCancel := context.WithTimeout(ctx, 12*time.Second)
	defer tCancel()
	text, err := m.transcribeFn(tCtx, pcm)
	if err != nil {
		return "", dur, err
	}
	return strings.TrimSpace(text), dur, nil
}

// --- HTTP Handlers ---

func (s *Service) authorizeAudioBrowser(w http.ResponseWriter, r *http.Request) bool {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return false
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return false
	}
	return true
}

func (s *Service) handleNativeRecordingStatus(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAudioBrowser(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.nativeRec.Status())
}

func (s *Service) handleNativeRecordingStart(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAudioBrowser(w, r) {
		return
	}
	var req NativeRecordingStartRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	snap, err := s.nativeRec.Start(req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Service) handleNativeRecordingControl(w http.ResponseWriter, r *http.Request, action string) {
	if !s.authorizeAudioBrowser(w, r) {
		return
	}
	var (
		snap NativeRecordingStatus
		err  error
	)
	switch action {
	case "pause":
		snap, err = s.nativeRec.Pause()
	case "resume":
		snap, err = s.nativeRec.Resume()
	case "bookmark":
		snap, err = s.nativeRec.Bookmark()
	case "stop":
		snap, err = s.nativeRec.Stop()
	default:
		writeJSONError(w, http.StatusNotFound, "Unknown action")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Service) handleNativeDictationStart(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAudioBrowser(w, r) {
		return
	}
	if err := s.nativeRec.StartDictation(); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "recording": true})
}

func (s *Service) handleNativeDictationStop(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeAudioBrowser(w, r) {
		return
	}
	text, dur, err := s.nativeRec.StopDictation(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"text":         text,
		"duration_sec": math.Round(dur*10) / 10,
	})
}
