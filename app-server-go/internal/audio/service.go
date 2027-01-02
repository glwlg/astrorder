package audio

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
)

type Publisher interface {
	Publish(context.Context, string, map[string]any) error
}

type Registration struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
	Owner  string `json:"owner"`
}

func Registrations() []Registration {
	return []Registration{
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/transcriptions", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/transcribe-meeting", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/tts", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/tts-config", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/tts-config", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/tts-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/tts-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/local-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/local-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/ble-remote", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/ble-remote", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/ble-remote/trigger", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/voiceprint-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/voiceprint-plugin", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/speaker-profiles", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/speaker-profiles", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPatch, Path: "/api/v1/audio/speaker-profiles", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodDelete, Path: "/api/v1/audio/speaker-profiles", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/companions", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/audio/companions/preference", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/companion/download", Auth: "browser", Owner: "go-app"},
		{Kind: "websocket", Method: http.MethodGet, Path: "/api/v1/audio/companion/ws", Auth: "browser", Owner: "go-app"},
		{Kind: "websocket", Method: http.MethodGet, Path: "/api/v1/audio/local-stream", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/audio/native-recording/status", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-recording/start", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-recording/pause", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-recording/resume", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-recording/bookmark", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-recording/stop", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-dictation/start", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/audio/native-dictation/stop", Auth: "browser", Owner: "go-app"},
	}
}

// Matches checks whether method and path match any audio route.
func Matches(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	switch clean {
	case "/api/v1/audio/transcriptions", "/api/v1/audio/transcribe-meeting", "/api/v1/audio/tts":
		return method == http.MethodPost
	case "/api/v1/audio/local-plugin", "/api/v1/audio/voiceprint-plugin", "/api/v1/audio/ble-remote", "/api/v1/audio/tts-config", "/api/v1/audio/tts-plugin":
		return method == http.MethodGet || method == http.MethodPut
	case "/api/v1/audio/ble-remote/trigger":
		return method == http.MethodPost
	case "/api/v1/audio/speaker-profiles":
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodPatch || method == http.MethodDelete
	case "/api/v1/audio/companions":
		return method == http.MethodGet || method == http.MethodHead || method == http.MethodPut
	case "/api/v1/audio/companions/preference":
		return method == http.MethodGet || method == http.MethodPut
	case "/api/v1/audio/companion/download":
		return method == http.MethodGet || method == http.MethodHead
	case "/api/v1/audio/companion/ws", "/api/v1/audio/local-stream":
		return method == http.MethodGet || method == "WS"
	case "/api/v1/audio/native-recording/status":
		return method == http.MethodGet
	case "/api/v1/audio/native-recording/start",
		"/api/v1/audio/native-recording/pause",
		"/api/v1/audio/native-recording/resume",
		"/api/v1/audio/native-recording/bookmark",
		"/api/v1/audio/native-recording/stop",
		"/api/v1/audio/native-dictation/start",
		"/api/v1/audio/native-dictation/stop":
		return method == http.MethodPost
	default:
		return false
	}
}

type Options struct {
	Context          context.Context // Optional app lifetime context. Defaults to context.Background().
	Store            *store.Store
	Authorizer       *auth.Authenticator
	Publisher        Publisher
	ResourceDir      string
	AttachmentsDir   string
	VoiceprintDir    string
	TTSDir           string
	HTTPClient       *http.Client
	ProcessFactory   ProcessFactory
	VoiceprintLoader VoiceprintEngineLoader
	TTSLoader        LocalTTSEngineLoader
	IdleTimeout      time.Duration // Optional idle sleep timeout for llama-server (0 = DefaultIdleTimeout, <0 = disable).
}

// MeetingWhisperHook evaluates live transcribed meeting utterances against Noosphere redlines/open loops
// and returns zero or more real-time tactical whispers to stream back to the meeting UI.
type MeetingWhisperHook func(ctx context.Context, meetingID, speaker, text string, seconds int) []map[string]any

// NativeRecordingPersistHook persists live/finalized native recording snapshots into meetings storage
// so long recordings can never be lost or duplicated even when the UI is closed or disconnected.
type NativeRecordingPersistHook func(ctx context.Context, status NativeRecordingStatus, finalized bool) error

type Service struct {
	options            Options
	authorizer         *auth.Authenticator
	plugin             *LocalR2T2Manager
	voiceprint         *VoiceprintManager
	localTTS           *LocalTTSManager
	bleRemote          *BLERemoteVoiceManager
	companions         *AudioCompanionManager
	nativeRec          *nativeRecordingManager
	speakerProfiles    *SpeakerProfileStore
	sessionCache       *SessionEmbeddingCache
	ttsSynthesize      TTSSynthesizer
	meetingWhisperHook MeetingWhisperHook
	nativePersistHook  NativeRecordingPersistHook
	hookMu             sync.RWMutex
	appCtx             context.Context
	activeStreamsMu             sync.Mutex
	activeStreams               map[int]context.CancelFunc
	activeMeetingStreams        int
	activeConciergeNativeID     int
	activeConciergeNativeCancel context.CancelFunc
	activeConciergeNativeDone   chan struct{}
	nextStreamID                int
	streamWg                    sync.WaitGroup
	activeDiarizersMu    sync.RWMutex
	activeDiarizers      map[string]*MeetingDiarizer
	prefVoiceCompMu      sync.RWMutex
	preferredVoiceCompID string
}

func NewService(options Options) (*Service, error) {
	appCtx := options.Context
	if appCtx == nil {
		appCtx = context.Background()
	}

	manager, err := newLocalR2T2Manager(options, appCtx)
	if err != nil {
		return nil, fmt.Errorf("init local r2t2 manager: %w", err)
	}

	vpManager := newVoiceprintManager(options, manager.resourceDir, appCtx)
	ttsManager := newLocalTTSManager(options, manager.resourceDir, appCtx)
	bleManager := newBLERemoteVoiceManager(options, manager, appCtx)

	service := &Service{
		options:         options,
		authorizer:      options.Authorizer,
		plugin:          manager,
		voiceprint:      vpManager,
		localTTS:        ttsManager,
		bleRemote:       bleManager,
		companions:      newAudioCompanionManager(options.Publisher, appCtx),
		speakerProfiles: newSpeakerProfileStore(options.Store),
		sessionCache:    newSessionEmbeddingCache(),
		appCtx:          appCtx,
		activeStreams:   make(map[int]context.CancelFunc),
		activeDiarizers: make(map[string]*MeetingDiarizer),
	}
	service.nativeRec = newNativeRecordingManager(service)
	if service.companions != nil {
		service.companions.preferredVoiceFn = func() string {
			return service.PreferredVoiceCompanionID(appCtx)
		}
	}
	service.restorePreferredVoiceCompanion(appCtx)

	// Restore startup state preserving user preference without implicit download
	if err := service.plugin.Restore(appCtx); err != nil {
		_ = err
	}
	if err := service.voiceprint.Restore(appCtx); err != nil {
		_ = err
	}
	if err := service.localTTS.Restore(appCtx); err != nil {
		_ = err
	}
	if err := service.bleRemote.Restore(appCtx); err != nil {
		_ = err
	}

	return service, nil
}

func (s *Service) Matches(method, path string) bool {
	return Matches(method, path)
}

func (s *Service) Handler() http.Handler {
	return s
}

// SetRemoteVoiceHook connects the BLE voice remote directly to the global
// Noosphere Concierge control plane.
func (s *Service) SetRemoteVoiceHook(fn func(state string, payload map[string]any) bool) {
	if s == nil || s.bleRemote == nil {
		return
	}
	s.bleRemote.SetRemoteVoiceHook(fn)
}

// SetMeetingWhisperHook connects the live meeting transcription stream to Noosphere's
// <20ms Redline Co-Pilot Ear without creating a circular package dependency.
func (s *Service) SetMeetingWhisperHook(fn MeetingWhisperHook) {
	if s == nil {
		return
	}
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.meetingWhisperHook = fn
}

func (s *Service) getMeetingWhisperHook() MeetingWhisperHook {
	if s == nil {
		return nil
	}
	s.hookMu.RLock()
	defer s.hookMu.RUnlock()
	return s.meetingWhisperHook
}

// SetNativeRecordingPersistHook binds backend-owned crash-safe persistence for native meeting recordings.
func (s *Service) SetNativeRecordingPersistHook(fn NativeRecordingPersistHook) {
	if s == nil {
		return
	}
	s.hookMu.Lock()
	defer s.hookMu.Unlock()
	s.nativePersistHook = fn
}

func (s *Service) getNativeRecordingPersistHook() NativeRecordingPersistHook {
	if s == nil {
		return nil
	}
	s.hookMu.RLock()
	defer s.hookMu.RUnlock()
	return s.nativePersistHook
}

// SetBLERemoteRouteMode switches BLE voice remote routing ("concierge" | "auto" | "focused_input").
func (s *Service) SetBLERemoteRouteMode(mode string) error {
	if s == nil || s.bleRemote == nil {
		return nil
	}
	return s.bleRemote.SetRouteMode(mode)
}

// HasActiveLocalStream reports whether any live streaming transcription is active.
func (s *Service) HasActiveLocalStream() bool {
	if s == nil {
		return false
	}
	s.activeStreamsMu.Lock()
	defer s.activeStreamsMu.Unlock()
	return len(s.activeStreams) > 0
}

// HasActiveMeetingStream reports whether an actual meeting recording/diarization stream is active
// (excluding Concierge voice-orb streams so talking to the Avatar never silences its own replies).
func (s *Service) HasActiveMeetingStream() bool {
	if s == nil {
		return false
	}
	s.activeStreamsMu.Lock()
	defer s.activeStreamsMu.Unlock()
	return s.activeMeetingStreams > 0
}

func (s *Service) registerStream(cancel context.CancelFunc) (int, func()) {
	return s.registerStreamWithKind(cancel, false)
}

func (s *Service) registerMeetingStream(cancel context.CancelFunc) (int, func()) {
	return s.registerStreamWithKind(cancel, true)
}

func (s *Service) registerStreamWithKind(cancel context.CancelFunc, isMeeting bool) (int, func()) {
	s.activeStreamsMu.Lock()
	s.nextStreamID++
	id := s.nextStreamID
	s.activeStreams[id] = cancel
	var preemptConciergeCancel context.CancelFunc
	if isMeeting {
		s.activeMeetingStreams++
		preemptConciergeCancel = s.activeConciergeNativeCancel
	}
	s.streamWg.Add(1)
	s.activeStreamsMu.Unlock()

	if preemptConciergeCancel != nil {
		preemptConciergeCancel()
	}

	var once sync.Once
	return id, func() {
		once.Do(func() {
			s.activeStreamsMu.Lock()
			delete(s.activeStreams, id)
			if isMeeting && s.activeMeetingStreams > 0 {
				s.activeMeetingStreams--
			}
			s.activeStreamsMu.Unlock()
			s.streamWg.Done()
		})
	}
}

// claimNativeConciergeStream enforces single-slot ownership for native WASAPI
// concierge microphone capture: any prior/orphaned native concierge stream is
// cancelled and awaited before the new stream acquires the OS microphone.
func (s *Service) claimNativeConciergeStream(ctx context.Context, cancel context.CancelFunc) func() {
	s.activeStreamsMu.Lock()
	prevCancel := s.activeConciergeNativeCancel
	prevDone := s.activeConciergeNativeDone
	s.nextStreamID++
	myID := s.nextStreamID
	myDone := make(chan struct{})
	s.activeConciergeNativeID = myID
	s.activeConciergeNativeCancel = cancel
	s.activeConciergeNativeDone = myDone
	s.activeStreamsMu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if prevDone != nil {
		select {
		case <-prevDone:
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			s.activeStreamsMu.Lock()
			if s.activeConciergeNativeID == myID {
				s.activeConciergeNativeID = 0
				s.activeConciergeNativeCancel = nil
				s.activeConciergeNativeDone = nil
			}
			s.activeStreamsMu.Unlock()
			close(myDone)
		})
	}
}

func (s *Service) registerDiarizer(d *MeetingDiarizer) func() {
	if s == nil || d == nil || d.SessionID() == "" {
		return func() {}
	}
	sid := d.SessionID()
	s.activeDiarizersMu.Lock()
	if s.activeDiarizers == nil {
		s.activeDiarizers = make(map[string]*MeetingDiarizer)
	}
	s.activeDiarizers[sid] = d
	s.activeDiarizersMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.activeDiarizersMu.Lock()
			if cur, ok := s.activeDiarizers[sid]; ok && cur == d {
				delete(s.activeDiarizers, sid)
			}
			s.activeDiarizersMu.Unlock()
		})
	}
}

func (s *Service) notifySpeakerProfilesUpdated(ctx context.Context, targetSessionID, targetClusterID, targetSegmentID, targetName, targetProfileID string) {
	if s == nil || s.speakerProfiles == nil {
		return
	}
	profiles, err := s.speakerProfiles.List(ctx)
	if err != nil {
		return
	}

	s.activeDiarizersMu.RLock()
	active := make([]*MeetingDiarizer, 0, len(s.activeDiarizers))
	var targetDiarizer *MeetingDiarizer
	cleanTargetSession := strings.TrimSpace(targetSessionID)
	for sid, d := range s.activeDiarizers {
		active = append(active, d)
		if cleanTargetSession != "" && sid == cleanTargetSession {
			targetDiarizer = d
		}
	}
	s.activeDiarizersMu.RUnlock()

	for _, d := range active {
		d.ReloadProfiles(profiles)
	}
	if targetDiarizer != nil && strings.TrimSpace(targetName) != "" {
		if strings.TrimSpace(targetClusterID) != "" {
			targetDiarizer.RenameCluster(targetClusterID, targetName, targetProfileID)
		} else if strings.TrimSpace(targetSegmentID) != "" {
			targetDiarizer.ReassignSegment(targetSegmentID, targetName, targetProfileID)
		}
	}
}

func (s *Service) Close(ctx context.Context) error {
	if s.nativeRec != nil {
		s.nativeRec.Close()
	}
	// 1. Cancel all active streams
	s.activeStreamsMu.Lock()
	for _, cancel := range s.activeStreams {
		cancel()
	}
	s.activeStreamsMu.Unlock()

	// 2. Wait for streams to drain, bounded by ctx
	streamsDone := make(chan struct{})
	go func() {
		s.streamWg.Wait()
		close(streamsDone)
	}()

	select {
	case <-streamsDone:
	case <-ctx.Done():
		if s.plugin != nil {
			_ = s.plugin.Close(ctx)
		}
		return ctx.Err()
	}

	// 3. Close plugins and join all plugin workers before returning
	if s.bleRemote != nil {
		s.bleRemote.Close()
	}
	if s.companions != nil {
		s.companions.Close()
	}
	if s.voiceprint != nil {
		s.voiceprint.Close()
	}
	if s.localTTS != nil {
		s.localTTS.Close()
	}
	if s.plugin != nil {
		return s.plugin.Close(ctx)
	}
	return nil
}

func (s *Service) Registrations() []Registration {
	return Registrations()
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	cleanPath := strings.TrimRight(r.URL.Path, "/")
	switch cleanPath {
	case "/api/v1/audio/transcriptions":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleTranscribe(w, r)
	case "/api/v1/audio/transcribe-meeting":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleTranscribeMeeting(w, r)
	case "/api/v1/audio/tts":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleTTS(w, r)
	case "/api/v1/audio/tts-config":
		switch r.Method {
		case http.MethodGet:
			s.handleTTSConfigGet(w, r)
		case http.MethodPut:
			s.handleTTSConfigPut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/tts-plugin":
		switch r.Method {
		case http.MethodGet:
			s.handleTTSPluginGet(w, r)
		case http.MethodPut:
			s.handleTTSPluginPut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/local-plugin":
		switch r.Method {
		case http.MethodGet:
			s.handleLocalPluginGet(w, r)
		case http.MethodPut:
			s.handleLocalPluginPut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/ble-remote":
		switch r.Method {
		case http.MethodGet:
			s.handleBLERemoteGet(w, r)
		case http.MethodPut:
			s.handleBLERemotePut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/ble-remote/trigger":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleBLERemoteTrigger(w, r)
	case "/api/v1/audio/voiceprint-plugin":
		switch r.Method {
		case http.MethodGet:
			s.handleVoiceprintPluginGet(w, r)
		case http.MethodPut:
			s.handleVoiceprintPluginPut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/speaker-profiles":
		s.handleSpeakerProfiles(w, r)
	case "/api/v1/audio/companions":
		switch r.Method {
		case http.MethodGet, http.MethodHead:
			s.handleCompanionsList(w, r)
		case http.MethodPut:
			s.handleCompanionPreferencePut(w, r)
		default:
			w.Header().Set("Allow", "GET, HEAD, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/companions/preference":
		switch r.Method {
		case http.MethodGet:
			s.handleCompanionPreferenceGet(w, r)
		case http.MethodPut:
			s.handleCompanionPreferencePut(w, r)
		default:
			w.Header().Set("Allow", "GET, PUT")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case "/api/v1/audio/companion/download":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleCompanionDownload(w, r)
	case "/api/v1/audio/companion/ws":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleCompanionWS(w, r)
	case "/api/v1/audio/local-stream":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleLocalStream(w, r)
	case "/api/v1/audio/native-recording/status":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingStatus(w, r)
	case "/api/v1/audio/native-recording/start":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingStart(w, r)
	case "/api/v1/audio/native-recording/pause":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingControl(w, r, "pause")
	case "/api/v1/audio/native-recording/resume":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingControl(w, r, "resume")
	case "/api/v1/audio/native-recording/bookmark":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingControl(w, r, "bookmark")
	case "/api/v1/audio/native-recording/stop":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeRecordingControl(w, r, "stop")
	case "/api/v1/audio/native-dictation/start":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeDictationStart(w, r)
	case "/api/v1/audio/native-dictation/stop":
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			return
		}
		s.handleNativeDictationStop(w, r)
	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
	}
}

func (s *Service) handleLocalPluginGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	status := s.plugin.Status()
	writeJSON(w, http.StatusOK, status)
}

type localPluginUpdateRequest struct {
	Enabled bool `json:"enabled"`
}

func (s *Service) handleLocalPluginPut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var req localPluginUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Enabled {
		if err := s.plugin.Enable(false, true); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		if err := s.plugin.Disable(); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	status := s.plugin.Status()
	writeJSON(w, http.StatusOK, status)
}

func (s *Service) handleBLERemoteGet(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	writeJSON(w, http.StatusOK, s.bleRemote.Status())
}

type bleRemoteUpdateRequest struct {
	Enabled    *bool   `json:"enabled"`
	AutoSubmit *bool   `json:"auto_submit"`
	Profile    *string `json:"profile"`
	RouteMode  *string `json:"route_mode"`
}

func (s *Service) handleBLERemotePut(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var req bleRemoteUpdateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	enabled := s.bleRemote.Status().Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	if req.RouteMode != nil {
		if err := s.bleRemote.SetRouteMode(*req.RouteMode); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := s.bleRemote.SetConfig(enabled, req.AutoSubmit, req.Profile); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.bleRemote.Status())
}

type bleRemoteTriggerRequest struct {
	Action string `json:"action"`
}

func (s *Service) handleBLERemoteTrigger(w http.ResponseWriter, r *http.Request) {
	if s.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	var req bleRemoteTriggerRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if err := s.bleRemote.Trigger(req.Action); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": s.bleRemote.Status()})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}
