package concierge

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/llmcompat"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

// Options wires the Concierge control-plane service to Astrorder's subsystems.
type Options struct {
	Context           context.Context
	Store             *store.Store
	Resolver          *targetfs.Resolver
	Noosphere         *noosphere.Repository
	Authorizer        Authorizer
	Publisher         EventPublisher
	Delegate          SessionDelegator
	SendToSteward     StewardSender
	ListBots          BotLister
	InvokeBot         BotInvoker
	SessionSubmit     SessionSubmitter
	IsMeetingSilent   func() bool
	OnRouteModeChange func(mode string)
	HTTPClient        *http.Client
	Logger            *slog.Logger
	Now               func() time.Time
}

// Service implements Astrorder's lightweight, non-blocking Noosphere Avatar ("Jarvis") control plane.
type Service struct {
	appCtx            context.Context
	store             *store.Store
	resolver          *targetfs.Resolver
	noosphere         *noosphere.Repository
	authorizer        Authorizer
	publisher         EventPublisher
	delegate          SessionDelegator
	sendToSteward     StewardSender
	listBots          BotLister
	invokeBot         BotInvoker
	sessionSubmit     SessionSubmitter
	isMeetingSilentFn func() bool
	onRouteModeChange func(mode string)
	httpClient        *http.Client
	logger            *slog.Logger
	now               func() time.Time

	mu             sync.RWMutex
	loaded         bool
	settings       Settings
	jobs           []DispatchedJob
	decisions      []PendingDecision
	briefings      []BriefingNotice
	listeningText        string
	listeningPhase       string
	listeningUpdatedAt   time.Time
	listeningTimer       *time.Timer
	lastUserText         string
	lastReply            *ReplySnapshot
	progressCue          *ProgressCueSnapshot
	voiceProgress        *voiceProgressTracker
	voiceProgressTimings VoiceProgressTimings
	avatarDisplayMode    string
	avatarMiniCorner     string
	avatarDisplaySeq     uint64
	avatarDisplayReason  string
	avatarDisplaySource  string
	avatarDisplayAt      string
	onAvatarDisplayFn    func(mode string)
	stewardTurns         map[string]*stewardTurnState
	lastRoutedRealmID    string
	lastRoutedRealmName  string
	lastRoutingSource    string
	desktopInvoker       DesktopInvoker
	lastInstantScroll    instantScrollMemory
	wg                   sync.WaitGroup
}

// NewService creates a new Noosphere Concierge control-plane service.
func NewService(opts Options) *Service {
	appCtx := opts.Context
	if appCtx == nil {
		appCtx = context.Background()
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	repo := opts.Noosphere
	if repo == nil && opts.Store != nil {
		repo = noosphere.NewRepository(opts.Store, nowFn)
	}
	return &Service{
		appCtx:            appCtx,
		store:             opts.Store,
		resolver:          opts.Resolver,
		noosphere:         repo,
		authorizer:        opts.Authorizer,
		publisher:         opts.Publisher,
		delegate:          opts.Delegate,
		sendToSteward:     opts.SendToSteward,
		listBots:          opts.ListBots,
		invokeBot:         opts.InvokeBot,
		sessionSubmit:     opts.SessionSubmit,
		isMeetingSilentFn: opts.IsMeetingSilent,
		onRouteModeChange: opts.OnRouteModeChange,
		httpClient:        opts.HTTPClient,
		logger:            logger,
		now:               nowFn,
		settings:          DefaultSettings(),
	}
}

// Close waits briefly for any in-flight async voice dispatch goroutines to finish.
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.listeningTimer != nil {
		s.listeningTimer.Stop()
		s.listeningTimer = nil
	}
	s.stopVoiceProgressLocked()
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) nowRFC3339() string {
	return s.now().UTC().Format(time.RFC3339)
}

func (s *Service) isMeetingSilent() bool {
	if s.isMeetingSilentFn == nil {
		return false
	}
	return s.isMeetingSilentFn()
}

func (s *Service) shouldSpeakForSource(source string, settings Settings) bool {
	return shouldSpeakForSourceWithMeeting(source, settings, s.isMeetingSilent())
}

func shouldSpeakForSourceWithMeeting(source string, settings Settings, meetingSilent bool) bool {
	if meetingSilent {
		return false
	}
	switch settings.VoicePolicy {
	case VoicePolicyMuted:
		return false
	case VoicePolicyAlways:
		return true
	default: // remote_voice_only
		return source == "ble_remote" || source == "voice_web" || source == "holo_voice" || source == "mobile_pwa"
	}
}

type stewardTurnState struct {
	RealmKey      string
	SessionKey    string
	WatchID       string
	TurnID        string
	PendingSource string
	StartedAt     time.Time
}

func canonicalStewardTurnKey(realmID string) string {
	k := strings.TrimSpace(realmID)
	if k == "" {
		return "default"
	}
	return k
}

func (s *Service) isStewardBusyLocked() bool {
	return len(s.stewardTurns) > 0
}

func (s *Service) clearAllStewardTurnsLocked() {
	s.stewardTurns = nil
	s.stopVoiceProgressLocked()
}

func (s *Service) clearRealmStewardTurnLocked(realmID string) {
	key := canonicalStewardTurnKey(realmID)
	if s.stewardTurns != nil {
		if turn, ok := s.stewardTurns[key]; ok {
			delete(s.stewardTurns, key)
			if s.voiceProgress != nil && (s.voiceProgress.realmKey == key || (turn != nil && turn.TurnID != "" && s.voiceProgress.turnID == turn.TurnID)) {
				s.stopVoiceProgressLocked()
			}
			return
		}
	}
	if s.voiceProgress != nil && s.voiceProgress.realmKey == key {
		s.stopVoiceProgressLocked()
	}
}

func (s *Service) matchStewardTurnLocked(watch WatchCompletion) (string, *stewardTurnState) {
	if len(s.stewardTurns) == 0 {
		return "", nil
	}
	if watch.WatchID != "" {
		for k, tr := range s.stewardTurns {
			if tr != nil && tr.WatchID != "" && tr.WatchID == watch.WatchID {
				return k, tr
			}
		}
	}
	if watch.ChildKey != "" {
		for k, tr := range s.stewardTurns {
			if tr != nil && tr.SessionKey != "" && tr.SessionKey == watch.ChildKey {
				return k, tr
			}
		}
	}
	return "", nil
}

// IsStewardBusy reports whether any bound persistent Steward turn is currently running.
func (s *Service) IsStewardBusy() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.isStewardBusyLocked()
}

// SetOnAvatarDisplayChange registers a hook notified whenever the avatar display mode
// is explicitly changed (used by desktop-control overlay yield to respect Agent intent).
func (s *Service) SetOnAvatarDisplayChange(fn func(mode string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onAvatarDisplayFn = fn
	s.mu.Unlock()
}

// SetDesktopInvoker connects the desktop-control service for zero-model instant voice commands.
func (s *Service) SetDesktopInvoker(invoker DesktopInvoker) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.desktopInvoker = invoker
	s.mu.Unlock()
}

func normalizeAvatarDisplayMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fullscreen", "full", "stage", "expand", "max":
		return AvatarDisplayFullscreen, true
	case "mini", "compact", "corner", "small", "orb":
		return AvatarDisplayMini, true
	case "hidden", "hide", "invisible", "off", "none":
		return AvatarDisplayHidden, true
	default:
		return "", false
	}
}

func normalizeAvatarCorner(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "bottom_left", "bottom-left", "bl", "left":
		return AvatarCornerBottomLeft
	case "top_right", "top-right", "tr":
		return AvatarCornerTopRight
	case "top_left", "top-left", "tl":
		return AvatarCornerTopLeft
	default:
		return AvatarCornerBottomRight
	}
}

// AvatarDisplayStatus returns the current desktop holographic avatar display mode.
func (s *Service) AvatarDisplayStatus() AvatarDisplayState {
	if s == nil {
		return AvatarDisplayState{Mode: AvatarDisplayFullscreen, Corner: AvatarCornerBottomRight, KeepVoice: true}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	mode := s.avatarDisplayMode
	if mode == "" {
		mode = AvatarDisplayFullscreen
	}
	corner := s.avatarMiniCorner
	if corner == "" {
		corner = AvatarCornerBottomRight
	}
	return AvatarDisplayState{
		Mode:      mode,
		Corner:    corner,
		KeepVoice: true,
		Reason:    s.avatarDisplayReason,
		Source:    s.avatarDisplaySource,
		Seq:       s.avatarDisplaySeq,
		UpdatedAt: s.avatarDisplayAt,
	}
}

// SetAvatarDisplayMode switches the desktop holographic avatar between "fullscreen",
// "mini" (floating corner orb), and "hidden" (completely hidden with continuous voice standby),
// broadcasting a transient "concierge.avatar_display" command to desktop clients.
func (s *Service) SetAvatarDisplayMode(ctx context.Context, req AvatarDisplayRequest) (AvatarDisplayState, error) {
	if s == nil {
		return AvatarDisplayState{}, fmt.Errorf("concierge service unavailable")
	}
	rawMode := strings.ToLower(strings.TrimSpace(req.Mode))
	if rawMode == "" || rawMode == "status" || rawMode == "get" {
		return s.AvatarDisplayStatus(), nil
	}
	mode, ok := normalizeAvatarDisplayMode(rawMode)
	if !ok {
		return AvatarDisplayState{}, fmt.Errorf("invalid avatar display mode %q (want fullscreen, mini, or hidden)", req.Mode)
	}
	keepVoice := true
	if req.KeepVoice != nil {
		keepVoice = *req.KeepVoice
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "agent"
	}
	reason := strings.TrimSpace(req.Reason)
	nowStr := s.nowRFC3339()

	s.mu.Lock()
	s.avatarDisplayMode = mode
	if strings.TrimSpace(req.Corner) != "" {
		s.avatarMiniCorner = normalizeAvatarCorner(req.Corner)
	} else if s.avatarMiniCorner == "" {
		s.avatarMiniCorner = AvatarCornerBottomRight
	}
	corner := s.avatarMiniCorner
	s.avatarDisplaySeq++
	seq := s.avatarDisplaySeq
	s.avatarDisplayReason = reason
	s.avatarDisplaySource = source
	s.avatarDisplayAt = nowStr
	hook := s.onAvatarDisplayFn
	s.mu.Unlock()

	if hook != nil {
		hook(mode)
	}

	res := AvatarDisplayState{
		Mode:      mode,
		Corner:    corner,
		KeepVoice: keepVoice,
		Reason:    reason,
		Source:    source,
		Seq:       seq,
		UpdatedAt: nowStr,
	}
	if s.publisher != nil {
		pubCtx := ctx
		if pubCtx == nil || pubCtx.Err() != nil {
			pubCtx = s.appCtx
		}
		if pubCtx == nil || pubCtx.Err() != nil {
			pubCtx = context.Background()
		}
		_ = s.publisher.Publish(pubCtx, "concierge.avatar_display", map[string]any{
			"mode":       res.Mode,
			"corner":     res.Corner,
			"keep_voice": res.KeepVoice,
			"reason":     res.Reason,
			"source":     res.Source,
			"seq":        res.Seq,
			"updated_at": res.UpdatedAt,
		})
	}
	s.publishState(ctx)
	return res, nil
}

// GetSettings returns the current normalized, secret-masked concierge settings.
func (s *Service) GetSettings(ctx context.Context) Settings {
	s.loadPersistentState(ctx)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return publicSettings(s.settings)
}

// GetInternalSettings returns the full persisted settings including unmasked API keys for backend services only.
func (s *Service) GetInternalSettings(ctx context.Context) Settings {
	s.loadPersistentState(ctx)
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSettings(s.settings)
}

// UpdateSettings patches and persists concierge settings.
func (s *Service) UpdateSettings(ctx context.Context, patch SettingsPatch) Settings {
	s.loadPersistentState(ctx)
	s.mu.Lock()
	next := cloneSettings(s.settings)
	routeChanged := false
	if patch.Skin != nil {
		next.Skin = *patch.Skin
	}
	if patch.VoicePolicy != nil {
		next.VoicePolicy = *patch.VoicePolicy
	}
	if patch.TTSVoice != nil {
		next.TTSVoice = *patch.TTSVoice
	}
	if patch.TTSRate != nil {
		next.TTSRate = *patch.TTSRate
	}
	if patch.L1AutoExecute != nil {
		next.L1AutoExecute = *patch.L1AutoExecute
	}
	if patch.L2AutoDraft != nil {
		next.L2AutoDraft = *patch.L2AutoDraft
	}
	if patch.RouteRemoteToConcierge != nil && *patch.RouteRemoteToConcierge != next.RouteRemoteToConcierge {
		next.RouteRemoteToConcierge = *patch.RouteRemoteToConcierge
		routeChanged = true
	}
	if patch.AvatarEnabled != nil {
		next.AvatarEnabled = *patch.AvatarEnabled
	}
	if patch.VoiceprintGateEnabled != nil {
		next.VoiceprintGateEnabled = *patch.VoiceprintGateEnabled
	}
	if patch.OwnerVoiceprintID != nil {
		next.OwnerVoiceprintID = strings.TrimSpace(*patch.OwnerVoiceprintID)
	}
	if patch.OwnerVoiceprintName != nil {
		next.OwnerVoiceprintName = strings.TrimSpace(*patch.OwnerVoiceprintName)
	}
	bindingChanged := false
	if patch.BoundProjectKey != nil && strings.TrimSpace(*patch.BoundProjectKey) != next.BoundProjectKey {
		next.BoundProjectKey = strings.TrimSpace(*patch.BoundProjectKey)
		bindingChanged = true
	}
	if patch.BoundProjectName != nil {
		next.BoundProjectName = strings.TrimSpace(*patch.BoundProjectName)
	}
	if patch.BoundWorkspace != nil && strings.TrimSpace(*patch.BoundWorkspace) != next.BoundWorkspace {
		next.BoundWorkspace = strings.TrimSpace(*patch.BoundWorkspace)
		bindingChanged = true
	}
	if patch.BoundConnectionID != nil && strings.TrimSpace(*patch.BoundConnectionID) != next.BoundConnectionID {
		next.BoundConnectionID = strings.TrimSpace(*patch.BoundConnectionID)
		bindingChanged = true
	}
	if patch.BoundAgentID != nil && strings.TrimSpace(*patch.BoundAgentID) != next.BoundAgentID {
		next.BoundAgentID = strings.TrimSpace(*patch.BoundAgentID)
		bindingChanged = true
	}
	if patch.BoundModel != nil {
		next.BoundModel = strings.TrimSpace(*patch.BoundModel)
	}
	if patch.BoundProvider != nil {
		next.BoundProvider = strings.TrimSpace(*patch.BoundProvider)
	}
	if patch.BoundEffort != nil {
		next.BoundEffort = strings.TrimSpace(*patch.BoundEffort)
	}
	if bindingChanged {
		// Re-binding project/workspace/agent rotates cleanly to a fresh persistent Steward session.
		next.StewardSessionKey = ""
		next.StewardSessionTitle = ""
		next.RealmSessionKeys = nil
		next.RealmSessionTitles = nil
		s.clearAllStewardTurnsLocked()
	}
	if patch.RealmSessionKeys != nil {
		next.RealmSessionKeys = cloneStringMap(patch.RealmSessionKeys)
	}
	if patch.RealmSessionTitles != nil {
		next.RealmSessionTitles = cloneStringMap(patch.RealmSessionTitles)
	}
	if patch.ActiveRealmID != nil {
		rid := cleanRealmHint(*patch.ActiveRealmID)
		next.ActiveRealmID = rid
		if patch.StewardSessionKey == nil && rid != "" && next.RealmSessionKeys != nil {
			if mapped := strings.TrimSpace(next.RealmSessionKeys[rid]); mapped != "" {
				next.StewardSessionKey = mapped
				next.StewardSessionTitle = strings.TrimSpace(next.RealmSessionTitles[rid])
			}
		}
	}
	if patch.StewardSessionKey != nil {
		key := strings.TrimSpace(*patch.StewardSessionKey)
		next.StewardSessionKey = key
		if key == "" {
			next.StewardSessionTitle = ""
		}
		if patch.RealmSessionRealmID != nil && cleanRealmHint(*patch.RealmSessionRealmID) != "" {
			s.clearRealmStewardTurnLocked(cleanRealmHint(*patch.RealmSessionRealmID))
		} else {
			s.clearAllStewardTurnsLocked()
		}
		if patch.RealmSessionRealmID != nil {
			if targetRealm := cleanRealmHint(*patch.RealmSessionRealmID); targetRealm != "" {
				if next.RealmSessionKeys == nil {
					next.RealmSessionKeys = make(map[string]string)
				}
				if next.RealmSessionTitles == nil {
					next.RealmSessionTitles = make(map[string]string)
				}
				if key == "" {
					delete(next.RealmSessionKeys, targetRealm)
					delete(next.RealmSessionTitles, targetRealm)
				} else {
					next.RealmSessionKeys[targetRealm] = key
					next.ActiveRealmID = targetRealm
				}
			}
		}
	}
	if patch.StewardSessionTitle != nil {
		title := strings.TrimSpace(*patch.StewardSessionTitle)
		next.StewardSessionTitle = title
		if patch.RealmSessionRealmID != nil {
			if targetRealm := cleanRealmHint(*patch.RealmSessionRealmID); targetRealm != "" && title != "" {
				if next.RealmSessionTitles == nil {
					next.RealmSessionTitles = make(map[string]string)
				}
				next.RealmSessionTitles[targetRealm] = title
			}
		}
	}
	if patch.LiveDuplexEnabled != nil {
		next.LiveDuplexEnabled = *patch.LiveDuplexEnabled
	}
	if patch.LiveDuplexModel != nil {
		next.LiveDuplexModel = strings.TrimSpace(*patch.LiveDuplexModel)
	}
	if patch.LiveDuplexVoice != nil {
		next.LiveDuplexVoice = strings.TrimSpace(*patch.LiveDuplexVoice)
	}
	if patch.LiveDuplexThinkingLevel != nil {
		next.LiveDuplexThinkingLevel = strings.TrimSpace(*patch.LiveDuplexThinkingLevel)
	}
	if patch.LiveDuplexScreenVision != nil {
		next.LiveDuplexScreenVision = *patch.LiveDuplexScreenVision
	}
	if patch.LiveDuplexGoogleSearch != nil {
		next.LiveDuplexGoogleSearch = *patch.LiveDuplexGoogleSearch
	}
	if patch.LiveDuplexProviderID != nil {
		next.LiveDuplexProviderID = strings.TrimSpace(*patch.LiveDuplexProviderID)
	}
	if patch.LiveDuplexBaseURL != nil {
		next.LiveDuplexBaseURL = strings.TrimSpace(*patch.LiveDuplexBaseURL)
	}
	if patch.ClearLiveDuplexAPIKey {
		next.LiveDuplexAPIKey = ""
	} else if patch.LiveDuplexAPIKey != nil {
		if trimmed := strings.TrimSpace(*patch.LiveDuplexAPIKey); trimmed != "" {
			next.LiveDuplexAPIKey = trimmed
		}
	}
	next = normalizeSettings(next)
	s.settings = next
	s.persistLocked(ctx)
	s.mu.Unlock()

	if routeChanged && s.onRouteModeChange != nil {
		if next.RouteRemoteToConcierge {
			s.onRouteModeChange("concierge")
		} else {
			s.onRouteModeChange("focused_input")
		}
	}
	s.publishState(ctx)
	return publicSettings(next)
}

// HandleRemoteVoiceEvent is invoked directly from audio.BLERemoteVoiceManager
// whenever the paired Bluetooth voice remote emits recording/transcript/done events.
// Returns true when Concierge claims ownership of the event so ChatComposer skips duplicate insertion.
func (s *Service) HandleRemoteVoiceEvent(state string, payload map[string]any) bool {
	s.loadPersistentState(s.appCtx)
	s.mu.RLock()
	enabled := s.settings.RouteRemoteToConcierge
	s.mu.RUnlock()
	if !enabled {
		return false
	}

	text, _ := payload["text"].(string)
	text = strings.TrimSpace(text)

	switch state {
	case "recording":
		s.mu.Lock()
		s.listeningPhase = "recording"
		s.listeningText = ""
		s.mu.Unlock()
		s.publishState(s.appCtx)
		return true

	case "transcript":
		if text != "" {
			s.mu.Lock()
			s.listeningPhase = "recording"
			s.listeningText = text
			s.mu.Unlock()
			s.publishState(s.appCtx)
		}
		return true

	case "transcribing":
		s.mu.Lock()
		s.listeningPhase = "transcribing"
		s.mu.Unlock()
		s.publishState(s.appCtx)
		return true

	case "done":
		if text == "" {
			s.mu.Lock()
			s.listeningPhase = ""
			s.listeningText = ""
			s.mu.Unlock()
			s.publishState(s.appCtx)
			return true
		}
		s.mu.Lock()
		s.listeningPhase = "processing"
		s.listeningText = text
		s.mu.Unlock()
		s.publishState(s.appCtx)

		s.wg.Add(1)
		go func(spoken string) {
			defer s.wg.Done()
			ctx, cancel := context.WithTimeout(s.appCtx, 25*time.Second)
			defer cancel()
			_, _ = s.HandleUtterance(ctx, UtteranceRequest{
				Text:   spoken,
				Source: "ble_remote",
			})
		}(text)
		return true

	case "error", "disabled":
		s.mu.Lock()
		s.listeningPhase = ""
		s.listeningText = ""
		s.mu.Unlock()
		s.publishState(s.appCtx)
		return true

	default:
		return false
	}
}

// HandleUtterance processes a voice or text command in the fast control plane:
// resolves pending verbal approvals, runs UI shortcuts, splits multi-realm commands,
// enforces the L1/L2/L3 autonomy ladder, dispatches background jobs asynchronously,
// and returns a crisp spoken Chinese reply.
func (s *Service) HandleUtterance(ctx context.Context, req UtteranceRequest) (UtteranceResponse, error) {
	s.loadPersistentState(ctx)
	text := strings.TrimSpace(req.Text)
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "text"
	}
	defer func() {
		s.mu.Lock()
		s.listeningPhase = ""
		s.listeningText = ""
		s.mu.Unlock()
		s.publishState(ctx)
	}()

	if text == "" {
		state := s.Snapshot(ctx)
		return UtteranceResponse{
			OK:          false,
			SpokenReply: "没听清刚才的话，请再说一次。",
			ShouldSpeak: false,
			State:       state,
		}, fmt.Errorf("text is required")
	}

	s.mu.Lock()
	s.lastUserText = text
	s.listeningPhase = ""
	s.listeningText = ""
	s.listeningUpdatedAt = time.Time{}
	if s.listeningTimer != nil {
		s.listeningTimer.Stop()
		s.listeningTimer = nil
	}
	settings := cloneSettings(s.settings)
	s.mu.Unlock()

	shouldSpeak := s.shouldSpeakForSource(source, settings)

	// Stage 0: Fast verbal resolution of pending L3 / Agent approvals (0ms).
	if action, ok := detectVerbalDecisionAction(text); ok {
		snap := s.Snapshot(ctx)
		if len(snap.PendingDecisions) > 0 {
			target := matchDecisionByText(snap.PendingDecisions, text)
			res, err := s.ResolveDecisionWithSource(ctx, DecisionResolveRequest{
				DecisionID: target.ID,
				Action:     action,
				Note:       text,
			}, source)
			if err == nil {
				return UtteranceResponse{
					OK:          true,
					SpokenReply: res.SpokenReply,
					ShouldSpeak: res.ShouldSpeak,
					Actions: []PlannedAction{{
						Kind:   "resolve_decision",
						Level:  AutonomyL3,
						Title:  target.Title,
						Reason: action,
					}},
					State: res.State,
				}, nil
			}
		}
	}

	// Stage 1: Fast UI / voice control shortcuts & status briefing (0ms).
	if _, remainder, isNewSess := detectNewSessionCommand(text); isNewSess {
		voiceMode := req.VoiceMode || isVoiceAutoRouteSource(source)
		return s.newStewardSessionForRealm(ctx, req.RealmID, remainder, source, false, voiceMode)
	}
	if reply, planned, handled := s.tryFastControlCommand(ctx, text); handled {
		s.mu.RLock()
		latestSettings := s.settings
		s.mu.RUnlock()
		speakNow := s.shouldSpeakForSource(source, latestSettings)
		if planned.Reason == "muted" {
			speakNow = false
		}
		s.recordReply(ctx, reply, speakNow, source, 1)
		return UtteranceResponse{
			OK:          true,
			SpokenReply: reply,
			ShouldSpeak: speakNow,
			Actions:     []PlannedAction{planned},
			State:       s.Snapshot(ctx),
		}, nil
	}

	// Stage 1.5: Project/Agent-bound Persistent Steward Mode (special Bot that continues
	// the SAME session across turns instead of spawning a new session every time).
	if settings.HasBoundSteward() && s.sendToSteward != nil {
		// Always intercept L3 irreversible redline commands before forwarding to Steward.
		if redlineReason := detectL3Redline(strings.ToLower(text)); redlineReason != "" {
			plan := PlannedAction{
				Kind:      "request_l3_decision",
				Level:     AutonomyL3,
				Title:     trimRunes(text, 28),
				Summary:   fmt.Sprintf("触发 L3 红线保护（%s）：%s", redlineReason, text),
				Prompt:    text,
				Project:   firstNonEmpty(settings.BoundProjectName, settings.BoundProjectKey),
				Workspace: settings.BoundWorkspace,
				Reason:    redlineReason,
			}
			dec := s.holdDecision(ctx, plan)
			reply := fmt.Sprintf("「%s」属于高风险操作，已生成请示卡片等你确认。", plan.Title)
			s.recordReply(ctx, reply, shouldSpeak, source, 1)
			return UtteranceResponse{
				OK:               true,
				SpokenReply:      reply,
				ShouldSpeak:      shouldSpeak,
				Actions:          []PlannedAction{plan},
				PendingDecisions: []PendingDecision{dec},
				State:            s.Snapshot(ctx),
			}, nil
		}
		voiceMode := req.VoiceMode || isVoiceAutoRouteSource(source)
		return s.sendToBoundSteward(ctx, text, source, req.RealmID, req.AutoRouteRealm, voiceMode, false)
	}

	// Stage 2: Multi-clause multi-realm planning & execution.
	env := s.gatherWorldContext(ctx)
	clauses := splitUtteranceClauses(text)
	// For single-clause utterances in lightweight mode, invoke Decision Model intent routing
	// when requested or on voice channels; multi-clause commands keep per-clause isolation.
	var routed resolvedRealm
	effectiveRealmHint := cleanRealmHint(req.RealmID)
	if len(clauses) <= 1 {
		routed = s.resolveStewardRealm(ctx, text, source, req.RealmID, req.AutoRouteRealm, settings)
		if routed.Source == "decision_model" || routed.Source == "explicit" {
			effectiveRealmHint = routed.ID
		}
	}
	plannedActions := make([]PlannedAction, 0, len(clauses))
	dispatched := make([]DispatchedJob, 0)
	newDecisions := make([]PendingDecision, 0)
	replyParts := make([]string, 0, len(clauses))

	for _, clause := range clauses {
		plan := s.planSingleClause(ctx, clause, effectiveRealmHint, env, settings)
		plannedActions = append(plannedActions, plan)

		switch plan.Kind {
		case "request_l3_decision":
			dec := s.holdDecision(ctx, plan)
			newDecisions = append(newDecisions, dec)
			replyParts = append(replyParts, fmt.Sprintf("「%s」属于高风险操作，已生成请示卡片等你确认", plan.Title))

		case "create_todo":
			if s.store != nil {
				todo, err := settingsapi.CreateTodo(ctx, s.store, settingsapi.OfficeTodoItem{
					Text:       plan.Summary,
					Priority:   "medium",
					ProjectKey: plan.Project,
					Note:       "由识海化身语音创建",
				})
				if err == nil {
					job := s.recordInstantJob(ctx, plan, "todo", "个人待办", fmt.Sprintf("已记入待办：%s", todo.Text))
					dispatched = append(dispatched, job)
					replyParts = append(replyParts, fmt.Sprintf("已记待办「%s」", trimRunes(todo.Text, 24)))
				} else {
					replyParts = append(replyParts, fmt.Sprintf("记待办失败：%s", err.Error()))
				}
			} else {
				replyParts = append(replyParts, fmt.Sprintf("已记录待办「%s」", trimRunes(plan.Summary, 24)))
			}

		case "capture_memory":
			if s.noosphere != nil {
				realmID := plan.RealmID
				if realmID == "" {
					realmID = s.noosphere.ResolveRealmID(ctx, req.RealmID)
				}
				mem, err := s.noosphere.AddMemory(ctx, noosphere.Memory{
					RealmID: realmID,
					Kind:    "decision",
					Title:   trimRunes(plan.Title, 42),
					Content: plan.Summary,
					Pinned:  strings.Contains(clause, "拍板") || strings.Contains(clause, "红线") || strings.Contains(clause, "原则"),
					Provenance: noosphere.Provenance{
						SourceType:  "manual",
						SourceTitle: "识海化身语音录入",
						Quote:       clause,
					},
				})
				if err == nil {
					job := s.recordInstantJob(ctx, plan, "memory", plan.RealmName, fmt.Sprintf("已写入识海编年记忆：%s", mem.Title))
					dispatched = append(dispatched, job)
					replyParts = append(replyParts, fmt.Sprintf("已写入「%s」识海记忆", firstNonEmpty(plan.RealmName, "默认域")))
				} else {
					replyParts = append(replyParts, fmt.Sprintf("写入识海失败：%s", err.Error()))
				}
			}

		case "invoke_bot":
			if plan.Level == AutonomyL2 && !settings.L2AutoDraft {
				dec := s.holdDecision(ctx, plan)
				newDecisions = append(newDecisions, dec)
				replyParts = append(replyParts, fmt.Sprintf("「%s」需要你确认后再派给 %s", plan.Title, plan.BotName))
				continue
			}
			job, err := s.executeBotPlan(ctx, plan)
			if err != nil {
				replyParts = append(replyParts, fmt.Sprintf("派发 %s 失败：%s", plan.BotName, err.Error()))
			} else {
				dispatched = append(dispatched, job)
				replyParts = append(replyParts, fmt.Sprintf("已派给 %s 后台处理「%s」", plan.BotName, trimRunes(plan.Title, 20)))
			}

		case "delegate_session":
			if plan.Level == AutonomyL2 && !settings.L2AutoDraft {
				dec := s.holdDecision(ctx, plan)
				newDecisions = append(newDecisions, dec)
				replyParts = append(replyParts, fmt.Sprintf("「%s」已暂存，等你确认后派发执行", plan.Title))
				continue
			}
			job, err := s.executeDelegatePlan(ctx, plan)
			if err != nil {
				// Graceful degradation: if daemon/agent is offline, answer directly from Noosphere recall!
				fallback := s.answerFromNoosphere(ctx, clause, plan.RealmID)
				replyParts = append(replyParts, fallback)
			} else {
				dispatched = append(dispatched, job)
				realmPrefix := ""
				if plan.RealmName != "" {
					realmPrefix = plan.RealmName + "域的"
				}
				targetLabel := firstNonEmpty(job.TargetName, plan.Project, "后台执行体")
				channelNote := ""
				if job.ChannelTag == "脱敏通道" {
					channelNote = "（已走脱敏通道）"
				}
				replyParts = append(replyParts, fmt.Sprintf("已派%s「%s」后台处理%s", realmPrefix, trimRunes(targetLabel, 18), channelNote))
			}

		default: // reply_only
			answer := s.answerFromNoosphere(ctx, clause, plan.RealmID)
			replyParts = append(replyParts, answer)
		}
	}

	spokenReply := composeSpokenReply(replyParts, len(dispatched), len(newDecisions))
	s.recordReply(ctx, spokenReply, shouldSpeak, source, len(plannedActions))

	return UtteranceResponse{
		OK:                true,
		SpokenReply:       spokenReply,
		ShouldSpeak:       shouldSpeak,
		RoutedRealmID:     routed.ID,
		RoutedRealmName:   routed.Name,
		RoutingSource:     routed.Source,
		RoutingConfidence: routed.Confidence,
		Actions:           plannedActions,
		DispatchedJobs:    dispatched,
		PendingDecisions:  newDecisions,
		State:             s.Snapshot(ctx),
	}, nil
}

// OnWatchCompleted is called by agentapi.SessionWatchManager whenever a background
// session dispatched by Concierge (or the bound persistent Steward session) finishes its turn.
func (s *Service) OnWatchCompleted(ctx context.Context, watch WatchCompletion) {
	s.loadPersistentState(ctx)
	now := s.nowRFC3339()

	// Check if this completion belongs to any in-flight or bound persistent Steward session turn (across any realm)!
	s.mu.RLock()
	matchesRealmSession := false
	if watch.ChildKey != "" && len(s.settings.RealmSessionKeys) > 0 {
		for _, k := range s.settings.RealmSessionKeys {
			if k == watch.ChildKey {
				matchesRealmSession = true
				break
			}
		}
	}
	_, matchedTurn := s.matchStewardTurnLocked(watch)
	isSteward := watch.ParentKey == ParentKeySteward ||
		matchedTurn != nil ||
		(s.isStewardBusyLocked() && ((s.settings.StewardSessionKey != "" && watch.ChildKey == s.settings.StewardSessionKey) || matchesRealmSession))
	s.mu.RUnlock()
	if isSteward {
		s.handleStewardTurnCompleted(ctx, watch)
		return
	}

	summary := distillBriefSummary(watch.ReplySummary, 110)

	s.mu.Lock()
	var matched *DispatchedJob
	for i := range s.jobs {
		if (watch.WatchID != "" && s.jobs[i].WatchID == watch.WatchID) ||
			(watch.ChildKey != "" && s.jobs[i].SessionKey == watch.ChildKey) {
			matched = &s.jobs[i]
			break
		}
	}

	title := firstNonEmpty(watch.ChildTitle, "后台任务")
	realmID := ""
	realmName := ""
	realmAccent := ""
	jobID := ""
	if matched != nil {
		jobID = matched.ID
		title = firstNonEmpty(matched.Title, title)
		realmID = matched.RealmID
		realmName = matched.RealmName
		realmAccent = matched.RealmAccent
		matched.UpdatedAt = now
		matched.CompletedAt = now
		switch watch.State {
		case "completed":
			matched.Status = "completed"
			matched.BriefSummary = firstNonEmpty(summary, "任务已完成，可点击查看详情。")
		case "timed_out":
			matched.Status = "failed"
			matched.Error = "后台执行超时"
			matched.BriefSummary = "后台执行超时，请点击进入会话检查。"
		case "deleted", "canceled":
			matched.Status = "canceled"
			matched.BriefSummary = "后台任务已取消。"
		default:
			matched.Status = "failed"
			matched.Error = firstNonEmpty(watch.FinalStatus, "执行异常")
			matched.BriefSummary = firstNonEmpty(summary, "后台任务异常结束，请点击查看。")
		}
	}

	briefText := summary
	if briefText == "" {
		if watch.State == "completed" {
			briefText = fmt.Sprintf("「%s」已完成，点击可查看完整结果。", trimRunes(title, 24))
		} else {
			briefText = fmt.Sprintf("「%s」执行异常（%s），请点击查看。", trimRunes(title, 24), firstNonEmpty(watch.FinalStatus, watch.State))
		}
	}

	// Background long-task completions obey VoicePolicy:
	// - "remote_voice_only" (default): silent light toast (ShouldSpeak = false)
	// - "always": spoken briefing (unless active meeting is recording)
	// - "muted": silent
	shouldSpeak := s.settings.VoicePolicy == VoicePolicyAlways && !s.isMeetingSilent()
	notice := BriefingNotice{
		ID:          randomID("brief"),
		Kind:        "completion",
		JobID:       jobID,
		RealmID:     realmID,
		RealmName:   realmName,
		RealmAccent: realmAccent,
		SessionKey:  watch.ChildKey,
		Title:       trimRunes(title, 36),
		Summary:     briefText,
		SpokenText:  fmt.Sprintf("%s已完成。%s", trimRunes(title, 20), trimRunes(briefText, 64)),
		ShouldSpeak: shouldSpeak,
		CreatedAt:   now,
	}
	s.briefings = trimBriefings(append([]BriefingNotice{notice}, s.briefings...))
	s.persistLocked(ctx)
	s.mu.Unlock()

	s.publishState(ctx)
}

// ResolveDecision approves, rejects, or defers-to-todo a pending decision (HTTP API default source "text").
func (s *Service) ResolveDecision(ctx context.Context, req DecisionResolveRequest) (DecisionResolveResponse, error) {
	return s.ResolveDecisionWithSource(ctx, req, "text")
}

// ResolveDecisionWithSource resolves a pending decision and computes TTS voice behavior from source.
func (s *Service) ResolveDecisionWithSource(ctx context.Context, req DecisionResolveRequest, source string) (DecisionResolveResponse, error) {
	s.loadPersistentState(ctx)
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "approve" && action != "reject" && action != "todo" {
		return DecisionResolveResponse{}, fmt.Errorf("unsupported action %q", req.Action)
	}

	snap := s.Snapshot(ctx)
	var target *PendingDecision
	for i := range snap.PendingDecisions {
		if snap.PendingDecisions[i].ID == req.DecisionID || (req.DecisionID == "" && i == 0) {
			cp := snap.PendingDecisions[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return DecisionResolveResponse{}, fmt.Errorf("未找到待确认项")
	}

	s.mu.RLock()
	settings := s.settings
	s.mu.RUnlock()
	shouldSpeak := s.shouldSpeakForSource(source, settings)

	var dispatched *DispatchedJob
	var spoken string

	if target.Source == "agent_approval" {
		if s.sessionSubmit == nil {
			return DecisionResolveResponse{}, fmt.Errorf("会话审批通道未就绪")
		}
		cmdAction := "approve"
		if action != "approve" {
			cmdAction = "cancel"
		}
		_, err := s.sessionSubmit(ctx, map[string]any{
			"agent_id":   target.AgentID,
			"session_id": target.SessionID,
			"action":     cmdAction,
			"target_id":  target.ApprovalID,
		})
		if err != nil {
			return DecisionResolveResponse{}, err
		}
		switch action {
		case "approve":
			spoken = fmt.Sprintf("已批准「%s」，后台会话继续执行。", trimRunes(target.Title, 22))
		case "todo":
			if s.store != nil {
				_, _ = settingsapi.CreateTodo(ctx, s.store, settingsapi.OfficeTodoItem{
					Text:             fmt.Sprintf("复核并处理：%s（%s）", target.Title, target.Summary),
					Priority:         "high",
					LinkedSessionKey: target.SessionKey,
				})
			}
			spoken = fmt.Sprintf("已暂缓「%s」并转入个人待办。", trimRunes(target.Title, 22))
		default:
			spoken = fmt.Sprintf("已退回「%s」。", trimRunes(target.Title, 22))
		}
	} else {
		// Remove from held concierge L3 decisions
		s.mu.Lock()
		filtered := make([]PendingDecision, 0, len(s.decisions))
		for _, d := range s.decisions {
			if d.ID != target.ID {
				filtered = append(filtered, d)
			}
		}
		s.decisions = filtered
		s.persistLocked(ctx)
		s.mu.Unlock()

		switch action {
		case "approve":
			if target.ProposedAction != nil {
				plan := *target.ProposedAction
				if plan.Kind == "invoke_bot" && plan.BotID != "" {
					job, err := s.executeBotPlan(ctx, plan)
					if err != nil {
						return DecisionResolveResponse{}, err
					}
					dispatched = &job
					spoken = fmt.Sprintf("已批准并派给 %s 执行「%s」。", plan.BotName, trimRunes(plan.Title, 20))
				} else {
					job, err := s.executeDelegatePlan(ctx, plan)
					if err != nil {
						return DecisionResolveResponse{}, err
					}
					dispatched = &job
					spoken = fmt.Sprintf("已批准「%s」，交给后台执行，完成后轻提示汇报你。", trimRunes(plan.Title, 20))
				}
			} else {
				spoken = fmt.Sprintf("已确认批准「%s」。", trimRunes(target.Title, 22))
			}
		case "todo":
			if s.store != nil {
				_, _ = settingsapi.CreateTodo(ctx, s.store, settingsapi.OfficeTodoItem{
					Text:     fmt.Sprintf("确认后执行：%s", target.Title),
					Priority: "high",
					Note:     target.Summary,
				})
			}
			spoken = fmt.Sprintf("已取消即时执行，并将「%s」记入待办。", trimRunes(target.Title, 22))
		default:
			spoken = fmt.Sprintf("已退回并取消「%s」。", trimRunes(target.Title, 22))
		}
	}

	s.recordReply(ctx, spoken, shouldSpeak, source, 1)
	state := s.Snapshot(ctx)
	s.publishState(ctx)

	return DecisionResolveResponse{
		OK:          true,
		SpokenReply: spoken,
		ShouldSpeak: shouldSpeak,
		Dispatched:  dispatched,
		State:       state,
	}, nil
}

// DismissBriefing marks one or all briefing notices dismissed.
func (s *Service) DismissBriefing(ctx context.Context, id string) LiveState {
	s.loadPersistentState(ctx)
	s.mu.Lock()
	for i := range s.briefings {
		if id == "" || id == "all" || s.briefings[i].ID == id {
			s.briefings[i].Dismissed = true
		}
	}
	s.persistLocked(ctx)
	s.mu.Unlock()
	s.publishState(ctx)
	return s.Snapshot(ctx)
}

// ClearCompletedJobs removes finished/failed recent jobs from the drawer history.
func (s *Service) ClearCompletedJobs(ctx context.Context) LiveState {
	s.loadPersistentState(ctx)
	s.mu.Lock()
	kept := make([]DispatchedJob, 0, len(s.jobs))
	for _, j := range s.jobs {
		if j.Status == "running" || j.Status == "waiting_approval" {
			kept = append(kept, j)
		}
	}
	s.jobs = kept
	s.persistLocked(ctx)
	s.mu.Unlock()
	s.publishState(ctx)
	return s.Snapshot(ctx)
}

// ListTargets returns bindable Projects and Agents from Astrorder's store.
func (s *Service) ListTargets(ctx context.Context) TargetsResponse {
	resp := TargetsResponse{
		OK:       true,
		Projects: []TargetProjectOption{},
		Agents:   []TargetAgentOption{},
	}
	if s.store == nil {
		return resp
	}
	if rawProjects, err := s.store.ListProjects(ctx); err == nil {
		tagsMap, officeReg, _ := s.store.ReadAllProjectTags(ctx)
		for _, p := range rawProjects {
			pKey := firstNonEmpty(stringVal(p, "id"), stringVal(p, "key"))
			pID := stringVal(p, "project_id")
			pName := firstNonEmpty(stringVal(p, "project_name"), stringVal(p, "name"), pKey)
			pWS := stringVal(p, "workspace")
			if pKey == "" && pName == "" {
				continue
			}
			tags, _ := store.ResolveProjectTags(tagsMap, officeReg, pKey, pID, stringVal(p, "source_id"), stringVal(p, "connection_id"), pWS)
			resp.Projects = append(resp.Projects, TargetProjectOption{
				Key:          firstNonEmpty(pKey, pID, pName),
				Name:         pName,
				Workspace:    pWS,
				ConnectionID: stringVal(p, "connection_id"),
				Tags:         tags,
			})
		}
		sort.SliceStable(resp.Projects, func(i, j int) bool {
			return strings.ToLower(resp.Projects[i].Name) < strings.ToLower(resp.Projects[j].Name)
		})
	}
	if rawAgents, err := s.store.ListAgents(ctx); err == nil {
		for _, a := range rawAgents {
			aid := stringVal(a, "id")
			if aid == "" {
				continue
			}
			resp.Agents = append(resp.Agents, TargetAgentOption{
				ID:           aid,
				Name:         firstNonEmpty(stringVal(a, "name"), aid),
				Kind:         stringVal(a, "kind"),
				ConnectionID: stringVal(a, "connection_id"),
				Status:       stringVal(a, "status"),
			})
		}
	}
	return resp
}

// NewStewardSession resets the active Realm's sticky Steward session so the next turn
// (or optional prompt) launches a fresh session without disturbing other Realms' sessions.
func (s *Service) NewStewardSession(ctx context.Context, openingPrompt string, source string, _ bool) (UtteranceResponse, error) {
	return s.NewStewardSessionForRealm(ctx, "", openingPrompt, source, false)
}

// NewStewardSessionForRealm rotates the persistent Steward session for a specific Noosphere Realm
// (or the currently active Realm when realmID is empty), preserving other Realms' ongoing sessions
// unless resetAll is true.
func (s *Service) NewStewardSessionForRealm(ctx context.Context, realmID string, openingPrompt string, source string, resetAll bool) (UtteranceResponse, error) {
	return s.newStewardSessionForRealm(ctx, realmID, openingPrompt, source, resetAll, isVoiceAutoRouteSource(source))
}

func (s *Service) newStewardSessionForRealm(ctx context.Context, realmID string, openingPrompt string, source string, resetAll bool, voiceMode bool) (UtteranceResponse, error) {
	s.loadPersistentState(ctx)
	if strings.TrimSpace(source) == "" {
		source = "text"
	}
	targetRealm := cleanRealmHint(realmID)
	openingPrompt = strings.TrimSpace(openingPrompt)

	s.mu.Lock()
	if resetAll {
		s.settings.StewardSessionKey = ""
		s.settings.StewardSessionTitle = ""
		s.settings.RealmSessionKeys = nil
		s.settings.RealmSessionTitles = nil
	} else if openingPrompt == "" {
		resetRealm := firstNonEmpty(targetRealm, s.settings.ActiveRealmID)
		if resetRealm != "" {
			if s.settings.RealmSessionKeys != nil {
				delete(s.settings.RealmSessionKeys, resetRealm)
			}
			if s.settings.RealmSessionTitles != nil {
				delete(s.settings.RealmSessionTitles, resetRealm)
			}
		}
		if resetRealm == "" || resetRealm == s.settings.ActiveRealmID || len(s.settings.RealmSessionKeys) == 0 {
			s.settings.StewardSessionKey = ""
			s.settings.StewardSessionTitle = ""
		}
		targetRealm = resetRealm
	}
	if resetAll {
		s.clearAllStewardTurnsLocked()
	} else {
		s.clearRealmStewardTurnLocked(firstNonEmpty(targetRealm, s.settings.ActiveRealmID))
	}
	settings := cloneSettings(s.settings)
	s.persistLocked(ctx)
	s.mu.Unlock()

	if openingPrompt != "" && settings.HasBoundSteward() && s.sendToSteward != nil {
		// Opening prompt with explicit realm honors it; otherwise auto-route via Decision Model!
		return s.sendToBoundSteward(ctx, openingPrompt, source, targetRealm, targetRealm == "", voiceMode, true)
	}

	realmName, _ := s.resolveRealmMeta(ctx, targetRealm)
	reply := "已为你重置识海化身会话，下一句对话将开启全新会话。"
	if resetAll {
		reply = "已为你重置所有识海域的常驻会话，下一句对话将开启全新会话。"
	} else if realmName != "" {
		reply = fmt.Sprintf("已为你重置「%s」域识海会话（其他域对话不受影响），下一句将开启全新会话。", realmName)
	}
	if !settings.HasBoundSteward() {
		reply = "已清空当前上下文；如需固定项目续聊，请点击化身面板绑定你的专属项目与执行体。"
	}
	shouldSpeak := s.shouldSpeakForSource(source, settings)
	s.recordReply(ctx, reply, shouldSpeak, source, 1)
	s.publishState(ctx)
	return UtteranceResponse{
		OK:              true,
		SpokenReply:     reply,
		ShouldSpeak:     shouldSpeak,
		RoutedRealmID:   targetRealm,
		RoutedRealmName: realmName,
		Actions: []PlannedAction{{
			Kind:      "control_ui",
			Level:     AutonomyL1,
			Title:     "开启新会话",
			RealmID:   targetRealm,
			RealmName: realmName,
			Reason:    "new_steward_session",
		}},
		State: s.Snapshot(ctx),
	}, nil
}

type resolvedRealm struct {
	ID         string
	Name       string
	Accent     string
	Source     string // explicit | decision_model | heuristic | default
	Confidence float64
}

func cleanRealmHint(raw string) string {
	v := strings.TrimSpace(raw)
	switch strings.ToLower(v) {
	case "", "auto", "all", "panorama":
		return ""
	default:
		return v
	}
}

func isVoiceAutoRouteSource(source string) bool {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "ble_remote", "holo_voice", "voice_web":
		return true
	default:
		return false
	}
}

// resolveStewardRealm determines which Noosphere Realm conversation an utterance belongs to.
//   - Desktop explicit selection (non-voice source with concrete realm_id and !autoRoute) is honored directly.
//   - Voice dialogues (ble_remote / holo_voice / voice_web), autoRoute=true, or empty/auto realm_id
//     invoke the unified Decision Model (System One / Jev, gated by sensitive_safe) to classify user intent
//     across the user's dynamic Realms, gracefully falling back to local heuristic matching when offline.
func (s *Service) resolveStewardRealm(ctx context.Context, text, source, hintRealmID string, autoRoute bool, settings Settings) resolvedRealm {
	hint := cleanRealmHint(hintRealmID)
	if s.noosphere == nil {
		return resolvedRealm{
			ID:     firstNonEmpty(hint, settings.ActiveRealmID),
			Source: "default",
		}
	}
	_ = s.noosphere.EnsureBootstrapped(ctx)
	allRealms, err := s.noosphere.ListRealms(ctx)
	if err != nil || len(allRealms) == 0 {
		return resolvedRealm{
			ID:     firstNonEmpty(hint, settings.ActiveRealmID),
			Source: "default",
		}
	}

	activeRealms := make([]noosphere.Realm, 0, len(allRealms))
	for _, r := range allRealms {
		if !r.Archived {
			activeRealms = append(activeRealms, r)
		}
	}
	if len(activeRealms) == 0 {
		activeRealms = allRealms
	}

	findRealm := func(ref string) *noosphere.Realm {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil
		}
		for i := range activeRealms {
			if strings.EqualFold(activeRealms[i].ID, ref) || strings.EqualFold(activeRealms[i].Slug, ref) || strings.EqualFold(activeRealms[i].Name, ref) {
				cp := activeRealms[i]
				return &cp
			}
		}
		return nil
	}

	// 1. Desktop explicit selection: honor directly without overriding.
	if hint != "" && !autoRoute && !isVoiceAutoRouteSource(source) {
		if r := findRealm(hint); r != nil {
			return resolvedRealm{
				ID:         r.ID,
				Name:       r.Name,
				Accent:     r.Accent,
				Source:     "explicit",
				Confidence: 1.0,
			}
		}
	}

	// Single realm: no routing ambiguity.
	if len(activeRealms) == 1 {
		r := activeRealms[0]
		return resolvedRealm{
			ID:         r.ID,
			Name:       r.Name,
			Accent:     r.Accent,
			Source:     "default",
			Confidence: 1.0,
		}
	}

	// Determine sticky fallback realm (active realm -> hint -> first realm) for follow-up continuity.
	fallbackRealm := findRealm(firstNonEmpty(hint, settings.ActiveRealmID))
	if fallbackRealm == nil {
		cp := activeRealms[0]
		fallbackRealm = &cp
	}

	// 2. Decision Model intent routing (fast System One / Jev, strictly generic over user's Realms).
	entities, _ := s.noosphere.ListEntities(ctx, "")
	if s.store != nil && strings.TrimSpace(text) != "" {
		entitiesByRealm := make(map[string][]string, len(activeRealms))
		for _, ent := range entities {
			if ent.Name == "" || ent.RealmID == "" {
				continue
			}
			if len(entitiesByRealm[ent.RealmID]) < 6 {
				entitiesByRealm[ent.RealmID] = append(entitiesByRealm[ent.RealmID], ent.Name)
			}
		}

		criteria := make(map[string]string, len(activeRealms))
		var realmLines []string
		for _, r := range activeRealms {
			var parts []string
			parts = append(parts, r.Name)
			if r.Description != "" {
				parts = append(parts, trimRunes(r.Description, 72))
			}
			if len(r.ProjectNames) > 0 {
				parts = append(parts, "关联项目:"+strings.Join(r.ProjectNames, "/"))
			}
			if len(r.ProjectTags) > 0 {
				parts = append(parts, "标签:"+strings.Join(r.ProjectTags, "/"))
			}
			if ents := entitiesByRealm[r.ID]; len(ents) > 0 {
				parts = append(parts, "常见实体:"+strings.Join(ents, "/"))
			}
			desc := strings.Join(parts, "；")
			criteria[r.ID] = desc
			realmLines = append(realmLines, fmt.Sprintf("- %s: %s", r.ID, desc))
		}

		res, evalErr := decision.Evaluate(ctx, s.store, decision.EvalRequest{
			Feature: "concierge.realm_route",
			State: map[string]any{
				"active_realm_id":   fallbackRealm.ID,
				"active_realm_name": fallbackRealm.Name,
				"source":            source,
				"available_realms":  realmLines,
				"utterance":         trimRunes(text, 400),
			},
			Questions: map[string]any{
				"target_realm": map[string]any{
					"type":         "choice",
					"instructions": "判断 state.utterance 最适合进入哪个识海域的专属对话会话。如果明显涉及某个领域的主题、项目、资产、人物或场景，请选择该域 ID；如果是对上一轮对话的简短追问、承接、指代（如'把刚才第二项转成待办'、'继续'、'展开讲讲'）或无明显领域特征，请选择当前活跃识海域（state.active_realm_id）。",
					"criteria":     criteria,
				},
			},
			CacheKey:           fmt.Sprintf("concierge:route:%s:%s", fallbackRealm.ID, strings.ToLower(trimRunes(text, 160))),
			CacheTTL:           2 * time.Minute,
			Timeout:            4 * time.Second,
			RequireSafeChannel: true,
			HTTPClient:         s.httpClient,
		})
		if evalErr == nil {
			ans := res.Choice("target_realm")
			if ans.Choice != "" && (!ans.HasConfidence || ans.Confidence >= 0.65) {
				if picked := findRealm(ans.Choice); picked != nil {
					conf := ans.Confidence
					if !ans.HasConfidence {
						conf = 0.8
					}
					return resolvedRealm{
						ID:         picked.ID,
						Name:       picked.Name,
						Accent:     picked.Accent,
						Source:     "decision_model",
						Confidence: conf,
					}
				}
			}
		}
	}

	// 3. Deterministic heuristic fallback (preserves follow-up continuity on active realm).
	matched := matchBestRealm(text, fallbackRealm.ID, worldContext{
		Realms:   activeRealms,
		Entities: entities,
	})
	if matched != nil {
		return resolvedRealm{
			ID:         matched.ID,
			Name:       matched.Name,
			Accent:     matched.Accent,
			Source:     "heuristic",
			Confidence: 0.6,
		}
	}
	return resolvedRealm{
		ID:         fallbackRealm.ID,
		Name:       fallbackRealm.Name,
		Accent:     fallbackRealm.Accent,
		Source:     "default",
		Confidence: 0.5,
	}
}

func (s *Service) sendToBoundSteward(ctx context.Context, text, source, realmID string, autoRoute bool, voiceMode bool, forceNew bool) (UtteranceResponse, error) {
	s.mu.RLock()
	settings := cloneSettings(s.settings)
	s.mu.RUnlock()

	routed := s.resolveStewardRealm(ctx, text, source, realmID, autoRoute, settings)

	// Look up the dedicated sticky session for the routed Realm (one conversation per Realm).
	existingSessionKey := ""
	if routed.ID != "" && settings.RealmSessionKeys != nil {
		existingSessionKey = strings.TrimSpace(settings.RealmSessionKeys[routed.ID])
	}
	// Seamless one-time migration from legacy single StewardSessionKey when no realm map exists yet.
	if existingSessionKey == "" && len(settings.RealmSessionKeys) == 0 && settings.StewardSessionKey != "" {
		if settings.ActiveRealmID == "" || settings.ActiveRealmID == routed.ID {
			existingSessionKey = settings.StewardSessionKey
		}
	}
	prevKey := existingSessionKey

	// Resolve (and auto-provision/rebuild if missing) this Realm's dedicated managed workspace
	// so every Realm has its own isolated Agent directory and AGENTS.md without manual folder management.
	effectiveWorkspace := settings.BoundWorkspace
	effectiveProjectName := settings.BoundProjectName
	effectiveProjectKey := settings.BoundProjectKey
	if s.noosphere != nil && routed.ID != "" {
		if wsStatus, wsErr := s.noosphere.EnsureRealmWorkspace(ctx, routed.ID, settings.BoundConnectionID, settings.BoundWorkspace, false); wsErr == nil && strings.TrimSpace(wsStatus.Workspace) != "" {
			effectiveWorkspace = wsStatus.Workspace
			effectiveProjectKey = ""
			if routed.Name != "" {
				effectiveProjectName = "识海 · " + routed.Name
			}
		}
	}

	// NS-10 Steward High-Sensitivity & Strict-Isolation Guard:
	// Inspect target Realm sensitivity/isolation before dispatching to the bound Steward Agent.
	var targetRealm *noosphere.Realm
	if s.noosphere != nil && routed.ID != "" {
		if realms, rErr := s.noosphere.ListRealms(ctx); rErr == nil {
			for i := range realms {
				if realms[i].ID == routed.ID {
					cp := realms[i]
					targetRealm = &cp
					break
				}
			}
		}
	}
	requiresSensitivityGuard := noosphere.RealmRequiresSensitivityGuard(ctx, s.store, targetRealm, text)
	strictIsolation := targetRealm != nil && strings.EqualFold(strings.TrimSpace(targetRealm.Isolation), "strict")
	if requiresSensitivityGuard && s.store != nil {
		if blocked, reason := s.checkStewardSensitivityGuard(ctx, settings, targetRealm); blocked {
			shouldSpeak := s.shouldSpeakForSource(source, settings)
			s.recordReply(ctx, reason, shouldSpeak, source, 0)
			return UtteranceResponse{
				OK:                false,
				SpokenReply:       reason,
				ShouldSpeak:       shouldSpeak,
				RoutedRealmID:     routed.ID,
				RoutedRealmName:   routed.Name,
				RoutingSource:     routed.Source,
				RoutingConfidence: routed.Confidence,
				State:             s.Snapshot(ctx),
			}, fmt.Errorf("sensitive_realm_guard: %s", reason)
		}
	}

	// Never hardcode full_access for Steward sessions: default to "auto", and enforce "manual"
	// approval guard for high-sensitivity or strict-isolation realms so writes require confirmation.
	approvalMode := "auto"
	if requiresSensitivityGuard || strictIsolation {
		approvalMode = "manual"
	}

	realmKey := canonicalStewardTurnKey(routed.ID)
	opID := randomID("stwd")
	if voiceMode && s.shouldSpeakForSource(source, settings) {
		s.startVoiceProgressTrackerForRealm(opID, realmKey, text, source, settings)
	} else {
		s.stopVoiceProgressForRealm(realmKey)
	}

	res, err := s.sendToSteward(ctx, StewardTurnRequest{
		OperationID:        opID,
		ExistingSessionKey: existingSessionKey,
		ForceNewSession:    forceNew,
		ProjectKey:         effectiveProjectKey,
		ProjectName:        effectiveProjectName,
		Workspace:          effectiveWorkspace,
		AgentID:            settings.BoundAgentID,
		Model:              settings.BoundModel,
		Provider:           settings.BoundProvider,
		Effort:             settings.BoundEffort,
		Prompt:             text,
		RealmID:            routed.ID,
		VoiceMode:          voiceMode,
		ApprovalMode:       approvalMode,
	})
	if err != nil {
		s.stopVoiceProgressForTurn(opID)
		fallback := fmt.Sprintf("连接绑定项目化身失败（%s），请检查执行体是否在线。", err.Error())
		shouldSpeak := s.shouldSpeakForSource(source, settings)
		s.recordReply(ctx, fallback, shouldSpeak, source, 0)
		return UtteranceResponse{
			OK:                false,
			SpokenReply:       fallback,
			ShouldSpeak:       shouldSpeak,
			RoutedRealmID:     routed.ID,
			RoutedRealmName:   routed.Name,
			RoutingSource:     routed.Source,
			RoutingConfidence: routed.Confidence,
			State:             s.Snapshot(ctx),
		}, err
	}

	title := firstNonEmpty(res.SessionTitle, trimRunes(text, 24), "新会话")
	s.mu.Lock()
	s.settings.StewardSessionKey = res.SessionKey
	s.settings.StewardSessionTitle = title
	if routed.ID != "" {
		if s.settings.RealmSessionKeys == nil {
			s.settings.RealmSessionKeys = make(map[string]string)
		}
		if s.settings.RealmSessionTitles == nil {
			s.settings.RealmSessionTitles = make(map[string]string)
		}
		s.settings.RealmSessionKeys[routed.ID] = res.SessionKey
		s.settings.RealmSessionTitles[routed.ID] = title
		s.settings.ActiveRealmID = routed.ID
	}
	s.lastRoutedRealmID = routed.ID
	s.lastRoutedRealmName = routed.Name
	s.lastRoutingSource = routed.Source
	if s.stewardTurns == nil {
		s.stewardTurns = make(map[string]*stewardTurnState)
	}
	s.stewardTurns[realmKey] = &stewardTurnState{
		RealmKey:      realmKey,
		SessionKey:    res.SessionKey,
		WatchID:       res.WatchID,
		TurnID:        opID,
		PendingSource: source,
		StartedAt:     s.now(),
	}
	if s.voiceProgress != nil && s.voiceProgress.turnID == opID {
		s.voiceProgress.watchID = res.WatchID
		s.voiceProgress.childKey = res.SessionKey
	}
	s.persistLocked(ctx)
	s.mu.Unlock()

	if res.CreatedNew && s.store != nil && routed.ID != "" {
		newAgentID := strings.TrimSpace(res.AgentID)
		newSessionID := strings.TrimSpace(res.SessionID)
		if (newAgentID == "" || newSessionID == "") && strings.Contains(res.SessionKey, "::") {
			if parts := strings.SplitN(res.SessionKey, "::", 2); len(parts) == 2 {
				if newAgentID == "" {
					newAgentID = strings.TrimSpace(parts[0])
				}
				if newSessionID == "" {
					newSessionID = strings.TrimSpace(parts[1])
				}
			}
		}
		if newAgentID != "" && newSessionID != "" {
			if prevKey != "" && prevKey != res.SessionKey {
				if parts := strings.SplitN(prevKey, "::", 2); len(parts) == 2 {
					prevAgentID := strings.TrimSpace(parts[0])
					prevSessionID := strings.TrimSpace(parts[1])
					if prevAgentID != "" && prevSessionID != "" && (prevAgentID != newAgentID || prevSessionID != newSessionID) {
						if migrated, mErr := s.store.MigrateSessionSchedules(ctx, prevAgentID, prevSessionID, newAgentID, newSessionID); mErr == nil {
							for _, item := range migrated {
								s.publishScheduleUpsert(ctx, item)
							}
						}
					}
				}
			}
			if sched, created, nErr := noosphere.EnsureRealmNightlySchedule(ctx, s.store, routed.ID, newAgentID, newSessionID); nErr == nil && created && sched != nil {
				s.publishScheduleUpsert(ctx, *sched)
			}
		}
	}

	projLabel := firstNonEmpty(res.ProjectName, settings.BoundProjectName, settings.BoundProjectKey, "绑定项目")
	var ackText string
	if routed.Name != "" {
		if res.CreatedNew {
			ackText = fmt.Sprintf("已路由至「%s」域并开启专属会话，正在思考回复…", trimRunes(routed.Name, 14))
		} else {
			ackText = fmt.Sprintf("已在「%s」域常驻会话中继续处理，稍候为你汇报…", trimRunes(routed.Name, 14))
		}
	} else if res.CreatedNew {
		ackText = fmt.Sprintf("已为「%s」开启识海化身常驻会话，正在思考回复…", trimRunes(projLabel, 18))
	} else {
		ackText = fmt.Sprintf("已在「%s」常驻会话中继续处理，稍候为你汇报…", trimRunes(projLabel, 18))
	}
	// Stay silent on interim ack so TTS speaks the Steward Agent's real reply as soon as the turn finishes!
	s.recordReply(ctx, ackText, false, source, 1)
	s.publishState(ctx)

	return UtteranceResponse{
		OK:                true,
		SpokenReply:       ackText,
		ShouldSpeak:       false,
		RoutedRealmID:     routed.ID,
		RoutedRealmName:   routed.Name,
		RoutingSource:     routed.Source,
		RoutingConfidence: routed.Confidence,
		Actions: []PlannedAction{{
			Kind:        "steward_turn",
			Level:       AutonomyL1,
			Title:       firstNonEmpty(res.SessionTitle, projLabel),
			RealmID:     routed.ID,
			RealmName:   routed.Name,
			RealmAccent: routed.Accent,
			Project:     projLabel,
			Workspace:   res.Workspace,
			Reason:      map[bool]string{true: "created_new_session", false: "continued_session"}[res.CreatedNew],
		}},
		State: s.Snapshot(ctx),
	}, nil
}

func (s *Service) checkStewardSensitivityGuard(ctx context.Context, settings Settings, targetRealm *noosphere.Realm) (bool, string) {
	if s == nil || s.store == nil {
		return false, ""
	}
	agentID := strings.TrimSpace(settings.BoundAgentID)
	if agentID == "" {
		return false, ""
	}
	ag, err := s.store.GetAgent(ctx, agentID)
	if err != nil || ag == nil {
		return false, ""
	}
	kind, _ := ag["kind"].(string)
	govCfg, gErr := s.store.ReadProjectGovernance(ctx)
	if gErr != nil {
		return false, ""
	}
	trust := govCfg.ChannelTrust(agentID, kind, strings.TrimSpace(settings.BoundModel))
	if trust == "self_hosted" || trust == "masked_gateway" {
		return false, ""
	}
	realmLabel := "高敏识海域"
	if targetRealm != nil && strings.TrimSpace(targetRealm.Name) != "" {
		realmLabel = targetRealm.Name + "域"
	}
	agentLabel := firstNonEmpty(stringVal(ag, "name"), agentID)
	return true, fmt.Sprintf("当前「%s」受高敏隐私保护，已拦截向未脱敏外部执行体「%s」发送消息；请改用内网自建模型或已脱敏通道后再试。", realmLabel, agentLabel)
}

func (s *Service) handleStewardTurnCompleted(ctx context.Context, watch WatchCompletion) {
	s.mu.Lock()
	matchedKey, matchedTurn := s.matchStewardTurnLocked(watch)
	pendingSource := ""
	if matchedTurn != nil {
		pendingSource = matchedTurn.PendingSource
		delete(s.stewardTurns, matchedKey)
	} else if len(s.stewardTurns) == 1 && watch.ParentKey == ParentKeySteward {
		// Fallback when a legacy caller didn't populate WatchID/ChildKey on a single active turn.
		for k, tr := range s.stewardTurns {
			if tr != nil {
				pendingSource = tr.PendingSource
				matchedTurn = tr
			}
			delete(s.stewardTurns, k)
		}
	}
	if pendingSource == "" {
		pendingSource = "text"
	}
	// Only cancel the active voice progress tracker if it belongs to this completing turn,
	// preserving concurrent turns running in other Realms.
	if s.voiceProgress != nil {
		tr := s.voiceProgress
		sameTurn := (matchedTurn != nil && matchedTurn.TurnID != "" && tr.turnID == matchedTurn.TurnID) ||
			(watch.WatchID != "" && tr.watchID != "" && tr.watchID == watch.WatchID) ||
			(watch.ChildKey != "" && tr.childKey != "" && tr.childKey == watch.ChildKey) ||
			(matchedKey != "" && tr.realmKey == matchedKey)
		if sameTurn {
			s.stopVoiceProgressLocked()
		}
	}
	settings := cloneSettings(s.settings)
	s.mu.Unlock()

	replyText := distillSpokenReply(watch.ReplySummary, 420)
	if replyText == "" {
		if watch.State == "completed" {
			replyText = "已完成处理，点击化身可查看完整对话。"
		} else {
			replyText = fmt.Sprintf("常驻化身本轮执行异常（%s），请点击查看会话。", firstNonEmpty(watch.FinalStatus, watch.State))
		}
	}

	shouldSpeak := s.shouldSpeakForSource(pendingSource, settings)
	s.recordReply(ctx, replyText, shouldSpeak, pendingSource, 1)
	s.publishState(ctx)
}

var newSessionPrefixRe = regexp.MustCompile(`^(?:请)?(?:帮我)?(?:开启新会话|新开一个会话|新开会话|重新开一个会话|重开一个会话|重开会话|换个新会话|重置会话|新建会话)[，,。、:\s]*`)

func detectNewSessionCommand(text string) (bool, string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false, "", false
	}
	if newSessionPrefixRe.MatchString(trimmed) {
		rem := strings.TrimSpace(newSessionPrefixRe.ReplaceAllString(trimmed, ""))
		return true, rem, true
	}
	lower := strings.ToLower(trimmed)
	if len([]rune(lower)) <= 16 && containsAny(lower, "开启新会话", "新开会话", "新开一个会话", "重开会话", "重置化身会话") {
		return true, "", true
	}
	return false, "", false
}

// --- Internal planning, matching & execution helpers ---

type worldContext struct {
	Realms   []noosphere.Realm
	Entities []noosphere.Entity
	Projects []projectInfo
	Bots     []BotSummary
}

type projectInfo struct {
	Key       string
	Name      string
	Workspace string
	Tags      []string
	RealmID   string
}

func (s *Service) gatherWorldContext(ctx context.Context) worldContext {
	var env worldContext
	if s.noosphere != nil {
		_ = s.noosphere.EnsureBootstrapped(ctx)
		if realms, err := s.noosphere.ListRealms(ctx); err == nil {
			env.Realms = realms
		}
		if entities, err := s.noosphere.ListEntities(ctx, ""); err == nil {
			env.Entities = entities
		}
	}
	if s.store != nil {
		if rawProjects, err := s.store.ListProjects(ctx); err == nil {
			tagsMap, officeReg, _ := s.store.ReadAllProjectTags(ctx)
			for _, p := range rawProjects {
				pKey := firstNonEmpty(stringVal(p, "id"), stringVal(p, "key"))
				pID := stringVal(p, "project_id")
				pName := firstNonEmpty(stringVal(p, "project_name"), stringVal(p, "name"), pKey)
				pWS := stringVal(p, "workspace")
				pSource := stringVal(p, "source_id")
				pConn := stringVal(p, "connection_id")
				tags, _ := store.ResolveProjectTags(tagsMap, officeReg, pKey, pID, pSource, pConn, pWS)
				realmID := ""
				if s.noosphere != nil {
					if r, ok := s.noosphere.ResolveRealmForProject(ctx, pName, tags, pWS); ok {
						realmID = r.ID
					}
				}
				env.Projects = append(env.Projects, projectInfo{
					Key:       pKey,
					Name:      pName,
					Workspace: pWS,
					Tags:      tags,
					RealmID:   realmID,
				})
			}
		}
	}
	if s.listBots != nil {
		if bots, err := s.listBots(ctx); err == nil {
			env.Bots = bots
		}
	}
	return env
}

var (
	clauseSplitRe = regexp.MustCompile(`[；;\n]+|\s*(?:顺便|另外|还有就是|同时帮我|再帮我|然后再|并顺便)\s*`)
	todoStripRe   = regexp.MustCompile(`^(?:请)?(?:帮我)?(?:记个待办|加个待办|新建待办|建个待办|添加待办|提醒我|别忘了|待办[:：]?)[，,、:\s]*`)
	memStripRe    = regexp.MustCompile(`^(?:请)?(?:帮我)?(?:记住|记入识海|写进识海|记录一下|记一下|拍板一下)[，,、:\s]*`)
)

func splitUtteranceClauses(raw string) []string {
	parts := clauseSplitRe.Split(strings.TrimSpace(raw), -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := strings.TrimSpace(strings.Trim(p, "，,。！？!? "))
		if len([]rune(clean)) >= 2 {
			out = append(out, clean)
		}
	}
	if len(out) == 0 && strings.TrimSpace(raw) != "" {
		out = append(out, strings.TrimSpace(raw))
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

func detectVerbalDecisionAction(text string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if len([]rune(lower)) > 26 {
		return "", false
	}
	for _, kw := range []string{"先记待办", "转待办", "改待办", "以后再说"} {
		if strings.Contains(lower, kw) {
			return "todo", true
		}
	}
	for _, kw := range []string{"退回", "拒绝", "取消", "不同意", "别发", "不批准", "驳回", "先别"} {
		if strings.Contains(lower, kw) {
			return "reject", true
		}
	}
	for _, kw := range []string{"同意", "批准", "通过", "准了", "放行", "可以执行", "执行吧", "发出吧", "发吧", "ok", "approve"} {
		if strings.Contains(lower, kw) {
			return "approve", true
		}
	}
	return "", false
}

func matchDecisionByText(decisions []PendingDecision, text string) PendingDecision {
	lower := strings.ToLower(text)
	for _, d := range decisions {
		if d.Title != "" && strings.Contains(lower, strings.ToLower(d.Title)) {
			return d
		}
		if d.RealmName != "" && strings.Contains(lower, strings.ToLower(d.RealmName)) {
			return d
		}
	}
	return decisions[0]
}

func (s *Service) tryFastControlCommand(ctx context.Context, text string) (string, PlannedAction, bool) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if len([]rune(lower)) > 30 {
		return "", PlannedAction{}, false
	}

	if containsAny(lower, "缩小化身", "迷你化身", "缩到角落", "切到迷你", "迷你模式", "角落模式", "变小圆球", "变成小圆球") {
		_, _ = s.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{
			Mode:   AvatarDisplayMini,
			Source: "voice_shortcut",
			Reason: "user voice shortcut",
		})
		return "好的，已缩到屏幕角落，语音继续待命。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "切换角落迷你化身", Reason: "avatar_mini"}, true
	}
	if containsAny(lower, "全屏化身", "放大化身", "展开化身", "切回全屏", "全屏语音球", "回到全屏") {
		_, _ = s.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{
			Mode:   AvatarDisplayFullscreen,
			Source: "voice_shortcut",
			Reason: "user voice shortcut",
		})
		return "好的，已恢复全屏全息化身。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "恢复全屏化身", Reason: "avatar_fullscreen"}, true
	}
	if containsAny(lower, "隐藏化身", "藏起化身", "把化身藏起来", "收起化身", "先藏起来") {
		_, _ = s.SetAvatarDisplayMode(ctx, AvatarDisplayRequest{
			Mode:   AvatarDisplayHidden,
			Source: "voice_shortcut",
			Reason: "user voice shortcut",
		})
		return "好的，我先藏起来不挡画面，随时叫我都听得到。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "隐藏化身保持语音待命", Reason: "avatar_hidden"}, true
	}
	if containsAny(lower, "切换星核", "换成星核", "用星核", "星核皮肤", "切回星核") {
		skin := SkinOrb
		s.UpdateSettings(ctx, SettingsPatch{Skin: &skin})
		return "已切换为全息识海星核皮肤。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "切换星核皮肤", Reason: "skin_orb"}, true
	}
	if containsAny(lower, "切换管家", "换成管家", "用管家", "小机器人", "机器人皮肤", "切换机器人") {
		skin := SkinBot
		s.UpdateSettings(ctx, SettingsPatch{Skin: &skin})
		return "已切换为 Braun 3D 迷你管家皮肤。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "切换迷你管家皮肤", Reason: "skin_bot"}, true
	}
	if containsAny(lower, "闭嘴", "静音模式", "关闭语音播报", "化身静音") || lower == "静音" {
		mode := VoicePolicyMuted
		s.UpdateSettings(ctx, SettingsPatch{VoicePolicy: &mode})
		return "已进入静音模式，后续仅以轻卡片汇报。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "静音模式", Reason: "muted"}, true
	}
	if containsAny(lower, "恢复语音", "开启语音", "取消静音") {
		mode := VoicePolicyRemoteOnly
		s.UpdateSettings(ctx, SettingsPatch{VoicePolicy: &mode})
		return "已恢复遥控器语音回应，后台长任务完工保持静默轻提示。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "恢复语音回应", Reason: "remote_voice_only"}, true
	}
	if containsAny(lower, "全程语音", "全程播报", "完工也播报") {
		mode := VoicePolicyAlways
		s.UpdateSettings(ctx, SettingsPatch{VoicePolicy: &mode})
		return "已切换为全程语音播报模式，非会议时段完工也会语音向你汇报。", PlannedAction{Kind: "control_ui", Level: AutonomyL1, Title: "全程语音播报", Reason: "always"}, true
	}
	if containsAny(lower, "汇报进度", "现在进度", "在忙什么", "后台有几个任务", "任务状态", "当前状态") {
		snap := s.Snapshot(ctx)
		openTodos := 0
		if s.store != nil {
			if _, cnt, err := settingsapi.ListTodos(ctx, s.store); err == nil {
				openTodos = cnt
			}
		}
		reply := fmt.Sprintf("当前有 %d 个后台任务在运转，%d 项待你拍板请示，个人待办剩余 %d 项。",
			snap.Counts.ActiveJobs, snap.Counts.PendingDecisions, openTodos)
		if len(snap.ActiveJobs) > 0 {
			names := make([]string, 0, 2)
			for i := 0; i < len(snap.ActiveJobs) && i < 2; i++ {
				names = append(names, trimRunes(snap.ActiveJobs[i].Title, 14))
			}
			reply += " 正在进行：" + strings.Join(names, "、") + "。"
		}
		return reply, PlannedAction{Kind: "reply_only", Level: AutonomyL1, Title: "全局状态汇报"}, true
	}
	if reply, planned, handled := s.tryInstantDesktopCommand(ctx, text); handled {
		return reply, planned, true
	}
	return "", PlannedAction{}, false
}

func (s *Service) planSingleClause(ctx context.Context, clause string, hintRealmID string, env worldContext, settings Settings) PlannedAction {
	lower := strings.ToLower(clause)
	matchedRealm := matchBestRealm(clause, hintRealmID, env)
	matchedProj := matchBestProject(clause, matchedRealm, env)
	matchedBot := matchBestBot(clause, env)

	// If project matched and implies a specific realm, prefer the project's realm for strict domain isolation!
	if matchedProj != nil && matchedProj.RealmID != "" {
		for i := range env.Realms {
			if env.Realms[i].ID == matchedProj.RealmID {
				r := env.Realms[i]
				matchedRealm = &r
				break
			}
		}
	}

	realmID, realmName, realmAccent := "", "", ""
	if matchedRealm != nil {
		realmID = matchedRealm.ID
		realmName = matchedRealm.Name
		realmAccent = matchedRealm.Accent
	}
	projName, projWS := "", ""
	if matchedProj != nil {
		projName = matchedProj.Name
		projWS = matchedProj.Workspace
	}

	// 1. L3 Redline Guardrail — ALWAYS intercept irreversible / production / external comms / live trading actions!
	if redlineReason := detectL3Redline(lower); redlineReason != "" {
		plan := PlannedAction{
			Kind:        "request_l3_decision",
			Level:       AutonomyL3,
			Title:       trimRunes(clause, 28),
			Summary:     fmt.Sprintf("触发 L3 红线保护（%s）：%s", redlineReason, clause),
			Prompt:      clause,
			RealmID:     realmID,
			RealmName:   realmName,
			RealmAccent: realmAccent,
			Project:     projName,
			Workspace:   projWS,
			Reason:      redlineReason,
		}
		if matchedBot != nil {
			plan.BotID = matchedBot.ID
			plan.BotName = matchedBot.Name
		}
		return plan
	}

	// 2. Personal Todo Creation (L1)
	if containsAny(lower, "记个待办", "加个待办", "新建待办", "建个待办", "添加待办", "提醒我", "别忘了", "记待办") ||
		strings.HasPrefix(lower, "待办") {
		todoText := strings.TrimSpace(todoStripRe.ReplaceAllString(clause, ""))
		if todoText == "" {
			todoText = clause
		}
		return PlannedAction{
			Kind:        "create_todo",
			Level:       AutonomyL1,
			Title:       trimRunes(todoText, 24),
			Summary:     todoText,
			RealmID:     realmID,
			RealmName:   realmName,
			RealmAccent: realmAccent,
			Project:     projName,
		}
	}

	// 3. Memory / Principle Capture into Noosphere (L1)
	if containsAny(lower, "记入识海", "写进识海", "记住这个原则", "以后原则", "记住一下", "记住，", "记住,", "记录一下") ||
		strings.HasPrefix(lower, "记住") {
		memBody := strings.TrimSpace(memStripRe.ReplaceAllString(clause, ""))
		if memBody == "" {
			memBody = clause
		}
		return PlannedAction{
			Kind:        "capture_memory",
			Level:       AutonomyL1,
			Title:       trimRunes(memBody, 28),
			Summary:     memBody,
			RealmID:     realmID,
			RealmName:   realmName,
			RealmAccent: realmAccent,
		}
	}

	// 4. Bot Invocation
	if matchedBot != nil {
		level := AutonomyL1
		if isMutatingOrDraftVerb(lower) {
			level = AutonomyL2
		}
		return PlannedAction{
			Kind:        "invoke_bot",
			Level:       level,
			Title:       trimRunes(clause, 28),
			Summary:     clause,
			Prompt:      clause,
			RealmID:     realmID,
			RealmName:   realmName,
			RealmAccent: realmAccent,
			BotID:       matchedBot.ID,
			BotName:     matchedBot.Name,
		}
	}

	// 5. Background Session Delegation (when a project/workspace matches OR user asks for heavy execution work)
	isHeavyWork := containsAny(lower,
		"帮我查", "帮我看看", "看一下", "看看", "查一下", "排查", "梳理", "整理", "分析",
		"起草", "拟一份", "写一份", "写个", "改一下", "修一下", "修复", "重构", "调研",
		"复盘", "汇总", "巡检", "跑一下", "测试一下", "跟进", "派人", "交给人", "派发",
	)
	isPureNoosphereRecall := containsAny(lower, "怎么拍板", "我的原则", "上次怎么说", "我怎么看", "识海里", "我之前的决定", "是谁")

	if (matchedProj != nil && !isPureNoosphereRecall) || (isHeavyWork && !isPureNoosphereRecall) {
		level := AutonomyL1
		if isMutatingOrDraftVerb(lower) {
			level = AutonomyL2
		}
		return PlannedAction{
			Kind:        "delegate_session",
			Level:       level,
			Title:       trimRunes(clause, 28),
			Summary:     clause,
			Prompt:      clause,
			RealmID:     realmID,
			RealmName:   realmName,
			RealmAccent: realmAccent,
			Project:     projName,
			Workspace:   projWS,
		}
	}

	// 6. Fast Direct Noosphere Answer (reply_only)
	return PlannedAction{
		Kind:        "reply_only",
		Level:       AutonomyL1,
		Title:       trimRunes(clause, 28),
		Summary:     clause,
		Prompt:      clause,
		RealmID:     realmID,
		RealmName:   realmName,
		RealmAccent: realmAccent,
	}
}

func detectL3Redline(lower string) string {
	checks := []struct {
		reason string
		terms  []string
	}{
		{"生产环境变更", []string{"改生产", "生产库", "删库", "删除生产", "覆盖生产", "直接改线上", "改线上"}},
		{"正式发布上线", []string{"正式发版", "发版上线", "立刻发版", "直接上线", "推送到生产", "push到main", "强推"}},
		{"对外发送消息/邮件", []string{"直接发给客户", "直接发送邮件", "群发微信", "发给客户", "发微信给", "发邮件给"}},
		{"实盘资金/交易操作", []string{"实盘下单", "实盘买入", "实盘卖出", "真金白银", "直接转账", "执行付款"}},
	}
	for _, c := range checks {
		for _, t := range c.terms {
			if strings.Contains(lower, t) {
				return c.reason
			}
		}
	}
	return ""
}

func isMutatingOrDraftVerb(lower string) bool {
	return containsAny(lower, "起草", "拟一份", "写一份", "写个", "改一下", "修一下", "修复", "重构", "修改", "提交", "创建", "生成")
}

func matchBestRealm(clause string, hintRealmID string, env worldContext) *noosphere.Realm {
	if len(env.Realms) == 0 {
		return nil
	}
	lower := strings.ToLower(clause)
	bestScore := 0
	var best *noosphere.Realm

	// Explicit realm keywords / names / tags / project names
	for i := range env.Realms {
		r := env.Realms[i]
		if r.Archived {
			continue
		}
		sc := 0
		if hintRealmID != "" && (r.ID == hintRealmID || strings.EqualFold(r.Slug, hintRealmID)) {
			sc += 25
		}
		if r.Name != "" && strings.Contains(lower, strings.ToLower(r.Name)) {
			sc += 80
		}
		if r.Slug != "" && strings.Contains(lower, strings.ToLower(r.Slug)) {
			sc += 50
		}
		for _, pn := range r.ProjectNames {
			if pn != "" && strings.Contains(lower, strings.ToLower(pn)) {
				sc += 95
			}
		}
		for _, tag := range r.ProjectTags {
			if tag != "" && strings.Contains(lower, strings.ToLower(tag)) {
				sc += 45
			}
		}
		// Semantic realm hint words
		switch strings.ToLower(r.Slug) {
		case "invest", "investment", "stock":
			if containsAny(lower, "炒股", "股票", "持仓", "投资", "仓位", "大盘", "a股", "stock", "策略回测", "模拟盘") {
				sc += 90
			}
		case "life", "family", "health":
			if containsAny(lower, "家里", "家人", "旅游", "体检", "健身", "生活", "假期", "买菜") {
				sc += 75
			}
		case "work":
			if containsAny(lower, "项目", "汇报", "公司", "监管", "架构", "运维", "集群", "周报", "会议", "合同", "甲方") {
				sc += 40
			}
		}
		if sc > bestScore {
			bestScore = sc
			cp := r
			best = &cp
		}
	}

	// Entity name / alias match across realms
	for _, ent := range env.Entities {
		if ent.Name == "" {
			continue
		}
		hit := strings.Contains(lower, strings.ToLower(ent.Name))
		if !hit {
			for _, al := range ent.Aliases {
				if len([]rune(al)) >= 2 && strings.Contains(lower, strings.ToLower(al)) {
					hit = true
					break
				}
			}
		}
		if hit {
			for i := range env.Realms {
				if env.Realms[i].ID == ent.RealmID {
					sc := 100 + ent.Importance*5
					if sc > bestScore {
						bestScore = sc
						cp := env.Realms[i]
						best = &cp
					}
					break
				}
			}
		}
	}

	if best == nil {
		cp := env.Realms[0]
		return &cp
	}
	return best
}

func matchBestProject(clause string, realm *noosphere.Realm, env worldContext) *projectInfo {
	if len(env.Projects) == 0 {
		return nil
	}
	lower := strings.ToLower(clause)
	bestScore := 0
	var best *projectInfo

	for i := range env.Projects {
		p := env.Projects[i]
		sc := 0
		if p.Name != "" && len([]rune(p.Name)) >= 2 && strings.Contains(lower, strings.ToLower(p.Name)) {
			sc += 120
		}
		if p.Key != "" && len([]rune(p.Key)) >= 2 && strings.Contains(lower, strings.ToLower(p.Key)) {
			sc += 90
		}
		// Match meaningful path basename (e.g. "stock", "opscore", "pm", "astrorder")
		if p.Workspace != "" {
			wsNorm := strings.TrimRight(strings.ReplaceAll(p.Workspace, "\\", "/"), "/")
			if idx := strings.LastIndex(wsNorm, "/"); idx >= 0 && idx+1 < len(wsNorm) {
				base := strings.ToLower(wsNorm[idx+1:])
				if len(base) >= 2 && strings.Contains(lower, base) {
					sc += 100
				}
			}
		}
		// Special Chinese alias matching for stock / 模拟炒股
		if containsAny(lower, "模拟炒股", "炒股", "股票", "量化") &&
			(strings.Contains(strings.ToLower(p.Name), "stock") || strings.Contains(strings.ToLower(p.Workspace), "stock")) {
			sc += 110
		}
		if sc > 0 && realm != nil && p.RealmID == realm.ID {
			sc += 20
		}
		if sc > bestScore {
			bestScore = sc
			cp := p
			best = &cp
		}
	}

	// If no direct project name hit, check if an entity with LinkedProject hit!
	if best == nil {
		for _, ent := range env.Entities {
			if ent.LinkedProject == "" {
				continue
			}
			if ent.Name != "" && strings.Contains(lower, strings.ToLower(ent.Name)) {
				for i := range env.Projects {
					p := env.Projects[i]
					if strings.EqualFold(p.Name, ent.LinkedProject) || strings.EqualFold(p.Key, ent.LinkedProject) {
						cp := p
						return &cp
					}
				}
			}
		}
	}

	if bestScore < 60 {
		return nil
	}
	return best
}

func matchBestBot(clause string, env worldContext) *BotSummary {
	if len(env.Bots) == 0 {
		return nil
	}
	lower := strings.ToLower(clause)
	bestScore := 0
	var best *BotSummary
	for i := range env.Bots {
		b := env.Bots[i]
		sc := 0
		if b.Name != "" && len([]rune(b.Name)) >= 2 && strings.Contains(lower, strings.ToLower(b.Name)) {
			sc += 120
		}
		if b.ID != "" && len([]rune(b.ID)) >= 2 && strings.Contains(lower, strings.ToLower(b.ID)) {
			sc += 100
		}
		if sc > bestScore {
			bestScore = sc
			cp := b
			best = &cp
		}
	}
	if bestScore < 90 {
		return nil
	}
	return best
}

func (s *Service) holdDecision(ctx context.Context, plan PlannedAction) PendingDecision {
	actionCopy := plan
	// When approved later, execute as delegate_session or invoke_bot.
	if actionCopy.Kind == "request_l3_decision" {
		if actionCopy.BotID != "" {
			actionCopy.Kind = "invoke_bot"
		} else {
			actionCopy.Kind = "delegate_session"
		}
	}
	dec := PendingDecision{
		ID:             randomID("dec"),
		Source:         "concierge_l3",
		Level:          plan.Level,
		Title:          firstNonEmpty(plan.Title, "高风险操作请示"),
		Summary:        firstNonEmpty(plan.Summary, plan.Prompt),
		Detail:         plan.Reason,
		RealmID:        plan.RealmID,
		RealmName:      plan.RealmName,
		ProposedAction: &actionCopy,
		CreatedAt:      s.nowRFC3339(),
	}
	s.mu.Lock()
	s.decisions = trimDecisions(append([]PendingDecision{dec}, s.decisions...))
	s.persistLocked(ctx)
	s.mu.Unlock()
	return dec
}

func (s *Service) recordInstantJob(ctx context.Context, plan PlannedAction, targetKind, targetName, brief string) DispatchedJob {
	now := s.nowRFC3339()
	job := DispatchedJob{
		ID:            randomID("job"),
		Title:         firstNonEmpty(plan.Title, targetName),
		Prompt:        plan.Summary,
		RealmID:       plan.RealmID,
		RealmName:     plan.RealmName,
		RealmAccent:   plan.RealmAccent,
		TargetKind:    targetKind,
		TargetName:    targetName,
		AutonomyLevel: plan.Level,
		ChannelTag:    "本地识海",
		Status:        "completed",
		BriefSummary:  brief,
		CreatedAt:     now,
		UpdatedAt:     now,
		CompletedAt:   now,
	}
	s.mu.Lock()
	s.jobs = trimJobs(append([]DispatchedJob{job}, s.jobs...))
	s.persistLocked(ctx)
	s.mu.Unlock()
	return job
}

func (s *Service) executeDelegatePlan(ctx context.Context, plan PlannedAction) (DispatchedJob, error) {
	if s.delegate == nil {
		return DispatchedJob{}, fmt.Errorf("delegator not configured")
	}
	approvalMode := "full_access"
	if plan.Level == AutonomyL2 || plan.Level == AutonomyL3 {
		approvalMode = "suggest"
	}
	res, err := s.delegate(ctx, DelegateRequest{
		OperationID:  randomID("conc"),
		Project:      plan.Project,
		Workspace:    plan.Workspace,
		Title:        "[识海化身] " + firstNonEmpty(plan.Title, "后台任务"),
		Prompt:       plan.Prompt,
		RealmID:      plan.RealmID,
		ApprovalMode: approvalMode,
	})
	if err != nil {
		return DispatchedJob{}, err
	}
	now := s.nowRFC3339()
	channelTag := "标准通道"
	if res.AutoRoutedCodex || res.SensitivityHit {
		channelTag = "脱敏通道"
	}
	job := DispatchedJob{
		ID:            randomID("job"),
		Title:         firstNonEmpty(plan.Title, res.ProjectName, "后台任务"),
		Prompt:        plan.Prompt,
		RealmID:       plan.RealmID,
		RealmName:     plan.RealmName,
		RealmAccent:   plan.RealmAccent,
		TargetKind:    "session",
		TargetName:    firstNonEmpty(res.ProjectName, plan.Project, res.AgentID),
		AgentID:       res.AgentID,
		SessionID:     res.SessionID,
		SessionKey:    res.SessionKey,
		WatchID:       res.WatchID,
		AutonomyLevel: plan.Level,
		ChannelTag:    channelTag,
		Status:        "running",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	s.mu.Lock()
	s.jobs = trimJobs(append([]DispatchedJob{job}, s.jobs...))
	s.persistLocked(ctx)
	s.mu.Unlock()
	return job, nil
}

func (s *Service) executeBotPlan(ctx context.Context, plan PlannedAction) (DispatchedJob, error) {
	if s.invokeBot == nil {
		return DispatchedJob{}, fmt.Errorf("bot invoker not configured")
	}
	res, err := s.invokeBot(ctx, BotInvokeRequest{
		Bot:         firstNonEmpty(plan.BotID, plan.BotName),
		OperationID: randomID("cbot"),
		Title:       "[识海化身] " + firstNonEmpty(plan.Title, plan.BotName),
		Prompt:      plan.Prompt,
	})
	if err != nil {
		return DispatchedJob{}, err
	}
	now := s.nowRFC3339()
	job := DispatchedJob{
		ID:            randomID("job"),
		Title:         firstNonEmpty(plan.Title, res.BotName),
		Prompt:        plan.Prompt,
		RealmID:       plan.RealmID,
		RealmName:     plan.RealmName,
		RealmAccent:   plan.RealmAccent,
		TargetKind:    "bot",
		TargetName:    firstNonEmpty(res.BotName, plan.BotName),
		AgentID:       res.AgentID,
		SessionID:     res.SessionID,
		SessionKey:    res.SessionKey,
		WatchID:       res.WatchID,
		BotID:         firstNonEmpty(res.BotID, plan.BotID),
		AutonomyLevel: plan.Level,
		ChannelTag:    "Bot 专员",
		Status:        "running",
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	s.mu.Lock()
	s.jobs = trimJobs(append([]DispatchedJob{job}, s.jobs...))
	s.persistLocked(ctx)
	s.mu.Unlock()
	return job, nil
}

func (s *Service) answerFromNoosphere(ctx context.Context, query string, realmID string) string {
	if s.noosphere == nil {
		return "收到，当前识海尚未初始化，你可以打开识海页面导入领域记忆。"
	}
	rid := s.noosphere.ResolveRealmID(ctx, realmID)
	capsule, err := s.noosphere.BuildMindCapsule(ctx, noosphere.CapsuleOptions{
		RealmID:      rid,
		Query:        query,
		MaxChars:     1800,
		IncludeItems: true,
	})
	if err != nil {
		return "收到，暂未检索到对应识海记忆。"
	}

	// Optional fast LLM reply strictly gated by sensitive-realm channel safety!
	var targetRealm *noosphere.Realm
	if realms, rErr := s.noosphere.ListRealms(ctx); rErr == nil {
		for i := range realms {
			if realms[i].ID == capsule.RealmID {
				cp := realms[i]
				targetRealm = &cp
				break
			}
		}
	}
	if s.store != nil {
		llmCfg := aiprovider.ResolveDefault(ctx, s.store)
		if llmCfg.IsConfigured() {
			safety := noosphere.EvaluateLLMChannelSafety(ctx, s.store, targetRealm, query, llmCfg)
			if !safety.RequiresGuard || safety.SafeForSensitive {
				client := s.httpClient
				if client == nil {
					client = &http.Client{Timeout: 8 * time.Second}
				}
				callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				sysPrompt := "你是星序「识海化身」数字管家（贾维斯式个人总调度）。请严格依据下方心智胶囊用口语化中文直接回答用户，禁止编造事实，不超过 2 句话（80 字以内），不要使用 Markdown 符号。\n\n" + capsule.Text
				res, callErr := llmcompat.CompleteChat(callCtx, client, llmCfg.ToChatRequest(160, []llmcompat.ChatMessage{
					{Role: "system", Content: sysPrompt},
					{Role: "user", Content: query},
				}))
				cancel()
				if callErr == nil && res.Status < 400 && strings.TrimSpace(res.Content) != "" {
					return trimRunes(strings.ReplaceAll(strings.TrimSpace(res.Content), "\n", " "), 120)
				}
			}
		}
	}

	// Deterministic local grounded synthesis from 1-hop Mind Capsule recall.
	var parts []string
	if len(capsule.Memories) > 0 {
		m := capsule.Memories[0]
		parts = append(parts, fmt.Sprintf("根据「%s」识海记忆「%s」：%s", capsule.RealmName, m.Title, trimRunes(m.Content, 56)))
	}
	if len(capsule.Principles) > 0 && len(parts) == 0 {
		p := capsule.Principles[0]
		parts = append(parts, fmt.Sprintf("按你的「%s」原则：%s", p.Title, trimRunes(p.Statement, 56)))
	}
	if len(capsule.Entities) > 0 && len(parts) == 0 {
		e := capsule.Entities[0]
		if e.Summary != "" {
			parts = append(parts, fmt.Sprintf("识海记录的「%s」：%s", e.Name, trimRunes(e.Summary, 56)))
		}
	}
	if len(parts) == 0 {
		return fmt.Sprintf("「%s」识海里暂未查到直接记录，如果需要我可以立刻派后台专员深入调研。", firstNonEmpty(capsule.RealmName, "当前"))
	}
	return strings.Join(parts, "；")
}

func (s *Service) recordReply(ctx context.Context, text string, shouldSpeak bool, source string, actionsCount int) {
	now := s.nowRFC3339()
	desktopSpeak := shouldSpeak
	mobileSpeak := false
	if strings.EqualFold(strings.TrimSpace(source), "mobile_pwa") {
		// Replies initiated from Mobile PWA must play on the phone, never hijack desktop PC speakers.
		desktopSpeak = false
		mobileSpeak = shouldSpeak
	}
	reply := &ReplySnapshot{
		ID:                randomID("rep"),
		Text:              text,
		ShouldSpeak:       desktopSpeak,
		MobileShouldSpeak: mobileSpeak,
		Source:            source,
		ActionsCount:      actionsCount,
		CreatedAt:         now,
	}
	s.mu.Lock()
	s.lastReply = reply
	s.persistLocked(ctx)
	s.mu.Unlock()
}

func composeSpokenReply(parts []string, dispatchedCount, decisionCount int) string {
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(strings.TrimRight(p, "。；; "))
		if t != "" {
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return "收到，我在候命。"
	}
	body := strings.Join(clean, "；") + "。"
	if dispatchedCount > 0 && decisionCount == 0 && !strings.Contains(body, "轻提示") && !strings.Contains(body, "已完成") {
		body += "有结果我再轻提示汇报你。"
	}
	return trimRunes(body, 150)
}

func distillBriefSummary(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	picked := make([]string, 0, 2)
	for _, line := range lines {
		l := strings.TrimSpace(strings.TrimLeft(line, "#*-•> "))
		if l == "" || strings.HasPrefix(l, "```") {
			continue
		}
		l = strings.NewReplacer("**", "", "__", "", "`", "").Replace(l)
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		picked = append(picked, l)
		if len(picked) >= 2 {
			break
		}
	}
	joined := strings.Join(picked, " ")
	return trimRunes(joined, maxRunes)
}

// distillSpokenReply cleans Markdown syntax from a Steward Agent reply while preserving
// complete multi-line answers up to maxRunes (ending cleanly on sentence punctuation rather
// than cutting off after 2 lines or right after a colon).
func distillSpokenReply(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	parts := make([]string, 0, len(lines))
	inCodeBlock := false
	replacer := strings.NewReplacer("**", "", "__", "", "`", "")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inCodeBlock = !inCodeBlock
			continue
		}
		if inCodeBlock || trimmed == "" {
			continue
		}
		l := strings.TrimSpace(strings.TrimLeft(trimmed, "#*-•> "))
		l = strings.TrimSpace(replacer.Replace(l))
		if l == "" {
			continue
		}
		parts = append(parts, l)
		if len(parts) >= 12 {
			break
		}
	}
	if len(parts) == 0 {
		return ""
	}
	joined := strings.Join(parts, " ")
	runes := []rune(joined)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return joined
	}
	// Prefer trimming cleanly at the last sentence boundary inside the budget.
	cut := runes[:maxRunes]
	for i := len(cut) - 1; i >= maxRunes/2; i-- {
		switch cut[i] {
		case '。', '！', '？', '!', '?', '；', ';':
			return strings.TrimSpace(string(cut[:i+1]))
		}
	}
	return strings.TrimSpace(string(cut)) + "…"
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if n != "" && strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

// SortBriefingsByTime keeps briefings newest-first.
func sortBriefingsDesc(items []BriefingNotice) {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].CreatedAt > items[j].CreatedAt
	})
}
