package concierge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func randomID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + hex.EncodeToString(b[:])
}

func normalizeSettings(in Settings) Settings {
	def := DefaultSettings()
	switch strings.ToLower(strings.TrimSpace(in.Skin)) {
	case SkinBot:
		in.Skin = SkinBot
	default:
		in.Skin = SkinOrb
	}
	switch strings.ToLower(strings.TrimSpace(in.VoicePolicy)) {
	case VoicePolicyAlways:
		in.VoicePolicy = VoicePolicyAlways
	case VoicePolicyMuted:
		in.VoicePolicy = VoicePolicyMuted
	default:
		in.VoicePolicy = VoicePolicyRemoteOnly
	}
	voice := strings.TrimSpace(in.TTSVoice)
	switch strings.ToLower(voice) {
	case "":
		in.TTSVoice = def.TTSVoice
	case "auto", "male", "female":
		in.TTSVoice = strings.ToLower(voice)
	default:
		runes := []rune(voice)
		if len(runes) > 64 {
			voice = string(runes[:64])
		}
		in.TTSVoice = voice
	}
	if in.TTSRate <= 0 || math.IsNaN(in.TTSRate) || math.IsInf(in.TTSRate, 0) {
		in.TTSRate = def.TTSRate
	}
	if in.TTSRate < 0.6 {
		in.TTSRate = 0.6
	}
	if in.TTSRate > 1.8 {
		in.TTSRate = 1.8
	}
	// L3 redline confirmation is always locked on for safety.
	in.L3AlwaysConfirm = true
	in.OwnerVoiceprintID = strings.TrimSpace(in.OwnerVoiceprintID)
	in.OwnerVoiceprintName = strings.TrimSpace(in.OwnerVoiceprintName)
	in.BoundProjectKey = strings.TrimSpace(in.BoundProjectKey)
	in.BoundProjectName = strings.TrimSpace(in.BoundProjectName)
	in.BoundWorkspace = strings.TrimSpace(in.BoundWorkspace)
	in.BoundConnectionID = strings.TrimSpace(in.BoundConnectionID)
	in.BoundAgentID = strings.TrimSpace(in.BoundAgentID)
	in.BoundModel = strings.TrimSpace(in.BoundModel)
	in.BoundProvider = strings.TrimSpace(in.BoundProvider)
	in.BoundEffort = strings.TrimSpace(in.BoundEffort)
	in.StewardSessionKey = strings.TrimSpace(in.StewardSessionKey)
	in.StewardSessionTitle = strings.TrimSpace(in.StewardSessionTitle)
	in.ActiveRealmID = strings.TrimSpace(in.ActiveRealmID)
	in.RealmSessionKeys = cloneStringMap(in.RealmSessionKeys)
	in.RealmSessionTitles = cloneStringMap(in.RealmSessionTitles)

	in.LiveDuplexModel = strings.TrimSpace(in.LiveDuplexModel)
	if in.LiveDuplexModel == "" {
		in.LiveDuplexModel = def.LiveDuplexModel
	}
	in.LiveDuplexVoice = strings.TrimSpace(in.LiveDuplexVoice)
	if in.LiveDuplexVoice == "" {
		in.LiveDuplexVoice = def.LiveDuplexVoice
	}
	switch strings.ToLower(strings.TrimSpace(in.LiveDuplexThinkingLevel)) {
	case "low", "medium", "high":
		in.LiveDuplexThinkingLevel = strings.ToLower(strings.TrimSpace(in.LiveDuplexThinkingLevel))
	default:
		in.LiveDuplexThinkingLevel = def.LiveDuplexThinkingLevel
	}
	in.LiveDuplexProviderID = strings.TrimSpace(in.LiveDuplexProviderID)
	in.LiveDuplexBaseURL = strings.TrimSpace(in.LiveDuplexBaseURL)
	in.LiveDuplexAPIKey = strings.TrimSpace(in.LiveDuplexAPIKey)
	return in
}

func maskSecretKey(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

func publicSettings(in Settings) Settings {
	cp := cloneSettings(in)
	if cp.LiveDuplexAPIKey != "" {
		cp.LiveDuplexAPIKeySet = true
		cp.LiveDuplexMaskedKey = maskSecretKey(cp.LiveDuplexAPIKey)
		cp.LiveDuplexAPIKey = ""
	} else {
		cp.LiveDuplexAPIKeySet = false
		cp.LiveDuplexMaskedKey = ""
	}
	return cp
}

func marshalCompact(v any) ([]byte, error) {
	return json.Marshal(v)
}

func unmarshalJSON(b []byte, dst any) error {
	return json.Unmarshal(b, dst)
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck != "" && cv != "" {
			out[ck] = cv
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneSettings(in Settings) Settings {
	cp := in
	cp.RealmSessionKeys = cloneStringMap(in.RealmSessionKeys)
	cp.RealmSessionTitles = cloneStringMap(in.RealmSessionTitles)
	return cp
}

func decodePref(ctx context.Context, st *store.Store, key string, dst any) (bool, error) {
	if st == nil {
		return false, nil
	}
	pref, err := st.GetPreference(ctx, key)
	if err != nil {
		return false, err
	}
	if !pref.Exists || pref.Value == nil {
		return false, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, err
	}
	return true, nil
}

func savePref(ctx context.Context, st *store.Store, key string, val any) error {
	if st == nil {
		return nil
	}
	return st.SetPreference(ctx, key, val, true)
}

func (s *Service) loadPersistentState(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return
	}
	if s.store == nil {
		s.loaded = true
		return
	}
	allOK := true
	cfg := DefaultSettings()
	if ok, err := decodePref(ctx, s.store, PrefSettings, &cfg); err != nil {
		allOK = false
	} else if ok {
		s.settings = normalizeSettings(cfg)
	}
	var jobs []DispatchedJob
	if ok, err := decodePref(ctx, s.store, PrefJobs, &jobs); err != nil {
		allOK = false
	} else if ok {
		s.jobs = trimJobs(jobs)
	}
	var decisions []PendingDecision
	if ok, err := decodePref(ctx, s.store, PrefDecisions, &decisions); err != nil {
		allOK = false
	} else if ok {
		s.decisions = trimDecisions(decisions)
	}
	var briefings []BriefingNotice
	if ok, err := decodePref(ctx, s.store, PrefBriefings, &briefings); err != nil {
		allOK = false
	} else if ok {
		s.briefings = trimBriefings(briefings)
	}
	// Never mark loaded if any SQLite read failed (e.g. startup/shutdown busy or canceled ctx),
	// otherwise a later persistLocked would overwrite durable concierge:settings with defaults.
	if allOK {
		s.loaded = true
	}
}

func trimJobs(jobs []DispatchedJob) []DispatchedJob {
	if len(jobs) <= maxRetainedRecentJobs*2 {
		return jobs
	}
	active := make([]DispatchedJob, 0, len(jobs))
	recent := make([]DispatchedJob, 0, len(jobs))
	for _, j := range jobs {
		if j.Status == "running" || j.Status == "waiting_approval" {
			active = append(active, j)
		} else {
			recent = append(recent, j)
		}
	}
	if len(recent) > maxRetainedRecentJobs {
		recent = recent[:maxRetainedRecentJobs]
	}
	return append(active, recent...)
}

func trimDecisions(items []PendingDecision) []PendingDecision {
	if len(items) > maxRetainedDecisions {
		return items[:maxRetainedDecisions]
	}
	return items
}

func trimBriefings(items []BriefingNotice) []BriefingNotice {
	if len(items) > maxRetainedBriefings {
		return items[:maxRetainedBriefings]
	}
	return items
}

func (s *Service) persistLocked(ctx context.Context) {
	if s.store == nil || !s.loaded {
		return
	}
	bgCtx := ctx
	if bgCtx == nil || bgCtx.Err() != nil {
		bgCtx = context.Background()
	}
	_ = savePref(bgCtx, s.store, PrefSettings, s.settings)
	_ = savePref(bgCtx, s.store, PrefJobs, trimJobs(s.jobs))
	_ = savePref(bgCtx, s.store, PrefDecisions, trimDecisions(s.decisions))
	_ = savePref(bgCtx, s.store, PrefBriefings, trimBriefings(s.briefings))
}

func (s *Service) persistBriefingsLocked(ctx context.Context) {
	if s.store == nil || !s.loaded {
		return
	}
	bgCtx := ctx
	if bgCtx == nil || bgCtx.Err() != nil {
		bgCtx = context.Background()
	}
	_ = savePref(bgCtx, s.store, PrefBriefings, trimBriefings(s.briefings))
}

func (s *Service) collectLiveAgentApprovals(ctx context.Context) []PendingDecision {
	if s.store == nil {
		return nil
	}
	rawList, err := s.store.PendingApprovals(ctx)
	if err != nil || len(rawList) == 0 {
		return nil
	}
	out := make([]PendingDecision, 0, len(rawList))
	for _, item := range rawList {
		method, _ := item["method"].(string)
		// Skip interactive multi-question forms; only include approve/cancel decisions.
		if method == "item/tool/requestUserInput" {
			continue
		}
		aid, _ := item["agent_id"].(string)
		sid, _ := item["session_id"].(string)
		apprID, _ := item["id"].(string)
		if strings.TrimSpace(aid) == "" || strings.TrimSpace(sid) == "" || strings.TrimSpace(apprID) == "" {
			continue
		}
		title := firstNonEmpty(
			stringVal(item, "title"),
			stringVal(item, "tool_name"),
			stringVal(item, "command"),
			"后台执行权限请示",
		)
		summary := firstNonEmpty(
			stringVal(item, "summary"),
			stringVal(item, "reason"),
			stringVal(item, "command"),
			fmt.Sprintf("会话 %s 请求确认执行高影响操作", shortSessionID(sid)),
		)
		createdAt := firstNonEmpty(stringVal(item, "created_at"), stringVal(item, "updated_at"), s.nowRFC3339())
		out = append(out, PendingDecision{
			ID:         "agent_appr::" + aid + "::" + sid + "::" + apprID,
			Source:     "agent_approval",
			Level:      AutonomyL3,
			Title:      trimRunes(title, 48),
			Summary:    trimRunes(summary, 140),
			Detail:     method,
			AgentID:    aid,
			SessionID:  sid,
			SessionKey: aid + "::" + sid,
			ApprovalID: apprID,
			CreatedAt:  createdAt,
		})
	}
	return out
}

// VoiceActive exposes only activity, not transcripts or the full approval snapshot.
func (s *Service) VoiceActive() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.listeningPhase != "" && s.now().Sub(s.listeningUpdatedAt) <= 15*time.Second
}

// Snapshot returns the full live state for GET /api/v1/concierge/state and SSE broadcasts.
func (s *Service) Snapshot(ctx context.Context) LiveState {
	s.loadPersistentState(ctx)
	liveApprovals := s.collectLiveAgentApprovals(ctx)
	meetingSilent := s.isMeetingSilent()

	s.mu.RLock()
	defer s.mu.RUnlock()

	activeJobs := make([]DispatchedJob, 0)
	recentJobs := make([]DispatchedJob, 0)
	for _, j := range s.jobs {
		if j.Status == "running" || j.Status == "waiting_approval" {
			activeJobs = append(activeJobs, j)
		} else {
			recentJobs = append(recentJobs, j)
		}
	}
	if len(recentJobs) > maxRetainedRecentJobs {
		recentJobs = recentJobs[:maxRetainedRecentJobs]
	}

	// Merge held concierge L3 decisions + live Agent approvals.
	decisions := make([]PendingDecision, 0, len(s.decisions)+len(liveApprovals))
	decisions = append(decisions, s.decisions...)
	decisions = append(decisions, liveApprovals...)
	sort.SliceStable(decisions, func(i, j int) bool {
		return decisions[i].CreatedAt > decisions[j].CreatedAt
	})

	briefings := make([]BriefingNotice, 0, len(s.briefings))
	unreadBriefings := 0
	for _, b := range s.briefings {
		if b.Dismissed {
			continue
		}
		briefings = append(briefings, b)
		unreadBriefings++
	}

	var lastReplyCopy *ReplySnapshot
	if s.lastReply != nil {
		cp := *s.lastReply
		lastReplyCopy = &cp
	}

	stewardBusy := s.isStewardBusyLocked()
	var progressCueCopy *ProgressCueSnapshot
	if stewardBusy && s.progressCue != nil {
		cp := *s.progressCue
		progressCueCopy = &cp
	}

	listeningPhase := s.listeningPhase
	listeningText := s.listeningText
	if listeningPhase != "" && !s.listeningUpdatedAt.IsZero() && s.now().Sub(s.listeningUpdatedAt) > 15*time.Second {
		listeningPhase = ""
		listeningText = ""
	}

	avatarState := AvatarStateIdle
	switch {
	case listeningPhase == "recording" || listeningPhase == "transcribing" || listeningPhase == "processing":
		avatarState = AvatarStateListening
	case len(decisions) > 0:
		avatarState = AvatarStateApproval
	case stewardBusy || len(activeJobs) > 0:
		avatarState = AvatarStateWorking
	case unreadBriefings > 0 && s.hasFreshBriefingLocked():
		avatarState = AvatarStateBriefing
	}

	settingsCopy := publicSettings(s.settings)
	displayMode := s.avatarDisplayMode
	if displayMode == "" {
		displayMode = AvatarDisplayFullscreen
	}
	miniCorner := s.avatarMiniCorner
	if miniCorner == "" {
		miniCorner = AvatarCornerBottomRight
	}
	return LiveState{
		AvatarState:         avatarState,
		AvatarDisplayMode:   displayMode,
		AvatarMiniCorner:    miniCorner,
		ListeningText:       listeningText,
		ListeningPhase:      listeningPhase,
		LastUserText:        s.lastUserText,
		LastReply:           lastReplyCopy,
		ProgressCue:         progressCueCopy,
		Settings:            settingsCopy,
		ActiveJobs:          activeJobs,
		RecentJobs:          recentJobs,
		PendingDecisions:    decisions,
		Briefings:           briefings,
		Counts: LiveCounts{
			ActiveJobs:       len(activeJobs),
			PendingDecisions: len(decisions),
			UnreadBriefings:  unreadBriefings,
		},
		MeetingSilent:       meetingSilent,
		BoundMode:           settingsCopy.HasBoundSteward(),
		StewardBusy:         stewardBusy,
		StewardSessionKey:   settingsCopy.StewardSessionKey,
		StewardSessionTitle: settingsCopy.StewardSessionTitle,
		ActiveRealmID:       settingsCopy.ActiveRealmID,
		RealmSessionKeys:    cloneStringMap(settingsCopy.RealmSessionKeys),
		RealmSessionTitles:  cloneStringMap(settingsCopy.RealmSessionTitles),
		LastRoutedRealmID:   s.lastRoutedRealmID,
		LastRoutedRealmName: s.lastRoutedRealmName,
		LastRoutingSource:   s.lastRoutingSource,
		UpdatedAt:           s.nowRFC3339(),
	}
}

func (s *Service) hasFreshBriefingLocked() bool {
	now := s.now()
	for _, b := range s.briefings {
		if b.Dismissed {
			continue
		}
		if t, err := time.Parse(time.RFC3339, b.CreatedAt); err == nil {
			if now.Sub(t) <= 30*time.Second {
				return true
			}
		}
	}
	return false
}

func (s *Service) publishState(ctx context.Context) {
	if s.publisher == nil {
		return
	}
	state := s.Snapshot(ctx)
	raw, err := json.Marshal(state)
	if err != nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	pubCtx := ctx
	if pubCtx == nil || pubCtx.Err() != nil {
		pubCtx = context.Background()
	}
	_ = s.publisher.Publish(pubCtx, "concierge.state", payload)
}

func (s *Service) publishScheduleUpsert(ctx context.Context, item store.SessionSchedule) {
	if s.publisher == nil {
		return
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	pubCtx := ctx
	if pubCtx == nil || pubCtx.Err() != nil {
		pubCtx = context.Background()
	}
	_ = s.publisher.Publish(pubCtx, "session_schedule.upsert", payload)
}

// ReloadSettings refreshes cached Concierge settings from SQLite after external updates
// (such as mind.realms.migrate_session) and broadcasts the live state.
func (s *Service) ReloadSettings(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	s.mu.Lock()
	cfg := DefaultSettings()
	if ok, err := decodePref(ctx, s.store, PrefSettings, &cfg); err == nil && ok {
		s.settings = normalizeSettings(cfg)
		s.loaded = true
	}
	s.mu.Unlock()
	s.publishState(ctx)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func stringVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return strings.TrimSpace(v)
}

func shortSessionID(sid string) string {
	if len(sid) <= 10 {
		return sid
	}
	return sid[:8]
}

func trimRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if max <= 0 || len(r) <= max {
		return string(r)
	}
	if max <= 1 {
		return string(r[:max])
	}
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
