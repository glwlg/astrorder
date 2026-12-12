package concierge

import (
	"context"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
)

// MobileStateSnapshot is the 1-shot aggregate payload powering Astrorder Mobile PWA (`/mobile/noosphere`),
// uniting the persistent Steward session with V3 Pre-Flight Packs, Battle Briefings, Open Loops, and Due Decisions.
type MobileStateSnapshot struct {
	OK             bool                               `json:"ok"`
	ActiveRealmID  string                             `json:"active_realm_id"`
	Realms         []noosphere.Realm                  `json:"realms"`
	State          LiveState                          `json:"state"`
	PreFlightPacks []noosphere.PreFlightPack          `json:"preflight_packs"`
	BattleBriefs   []noosphere.BattleBriefing         `json:"battle_briefs"`
	DueDecisions   []noosphere.DecisionRecord         `json:"due_decisions"`
	TopLoops       []noosphere.OpenLoop               `json:"top_loops"`
	LoopCounts     map[string]int                     `json:"loop_counts"`
	DecisionStats  noosphere.DecisionCalibrationStats `json:"decision_stats"`
	GeneratedAt    string                             `json:"generated_at"`
}

// MobileListeningRequest lets the Mobile PWA Push-to-Talk button mirror live listening state onto the home Desktop Avatar.
type MobileListeningRequest struct {
	Phase string `json:"phase"` // recording | transcribing | idle
	Text  string `json:"text,omitempty"`
}

// MobileSnapshot builds the unified Tri-Terminal Mobile PWA payload in one call.
func (s *Service) MobileSnapshot(ctx context.Context, realmRef string) MobileStateSnapshot {
	snap := s.Snapshot(ctx)
	out := MobileStateSnapshot{
		OK:             true,
		ActiveRealmID:  "realm_work",
		Realms:         []noosphere.Realm{},
		State:          snap,
		PreFlightPacks: []noosphere.PreFlightPack{},
		BattleBriefs:   []noosphere.BattleBriefing{},
		DueDecisions:   []noosphere.DecisionRecord{},
		TopLoops:       []noosphere.OpenLoop{},
		LoopCounts:     map[string]int{"owed_to_me": 0, "my_commitments": 0, "stalled_loops": 0, "total": 0},
		GeneratedAt:    s.nowRFC3339(),
	}
	if s.noosphere == nil {
		return out
	}

	_ = s.noosphere.EnsureBootstrapped(ctx)
	realmID := s.noosphere.ResolveRealmID(ctx, realmRef)
	if realmID == "" {
		realmID = "realm_work"
	}
	out.ActiveRealmID = realmID
	if realms, err := s.noosphere.ListRealms(ctx); err == nil && realms != nil {
		out.Realms = realms
	}
	if packs, err := s.noosphere.ListPreFlightPacks(ctx, realmID, "pending"); err == nil && packs != nil {
		out.PreFlightPacks = packs
	}
	if briefs, err := s.noosphere.ListBattleBriefings(ctx, realmID, 4); err == nil && briefs != nil {
		out.BattleBriefs = briefs
	}
	if due, err := s.noosphere.ListDecisions(ctx, realmID, "due"); err == nil && due != nil {
		out.DueDecisions = due
	}
	if stats, err := s.noosphere.ComputeDecisionStats(ctx, realmID); err == nil {
		out.DecisionStats = stats
	}
	if loops, err := s.noosphere.ComputeOpenLoops(ctx, realmID); err == nil {
		if loops.Counts != nil {
			out.LoopCounts = loops.Counts
		}
		combined := make([]noosphere.OpenLoop, 0, 8)
		combined = append(combined, loops.OwedToMe...)
		combined = append(combined, loops.MyCommitments...)
		combined = append(combined, loops.StalledLoops...)
		if len(combined) > 6 {
			combined = combined[:6]
		}
		out.TopLoops = combined
	}
	return out
}

const (
	mobileRecordingTTL    = 12 * time.Second
	mobileTranscribingTTL = 8 * time.Second
)

// SetMobileListeningState synchronizes Mobile PWA Push-to-Talk state onto the Desktop Floating Avatar over SSE,
// armed with an automatic staleness TTL so a killed/disconnected mobile tab can never leave the desktop stuck.
func (s *Service) SetMobileListeningState(ctx context.Context, req MobileListeningRequest) LiveState {
	phase := strings.ToLower(strings.TrimSpace(req.Phase))
	text := strings.TrimSpace(req.Text)

	s.mu.Lock()
	if s.listeningTimer != nil {
		s.listeningTimer.Stop()
		s.listeningTimer = nil
	}
	switch phase {
	case "recording", "transcribing", "processing":
		now := s.now()
		s.listeningPhase = phase
		s.listeningUpdatedAt = now
		if text != "" {
			s.listeningText = "移动端：" + text
		} else if phase == "recording" {
			s.listeningText = "移动端语音输入中…"
		} else if phase == "transcribing" {
			s.listeningText = "移动端语音转写中…"
		}
		ttl := mobileRecordingTTL
		if phase != "recording" {
			ttl = mobileTranscribingTTL
		}
		stamp := now
		s.listeningTimer = time.AfterFunc(ttl, func() {
			s.mu.Lock()
			if s.listeningPhase == "" || !s.listeningUpdatedAt.Equal(stamp) {
				s.mu.Unlock()
				return
			}
			s.listeningPhase = ""
			s.listeningText = ""
			s.listeningUpdatedAt = time.Time{}
			s.listeningTimer = nil
			s.mu.Unlock()
			s.publishState(s.appCtx)
		})
	default:
		s.listeningPhase = ""
		s.listeningText = ""
		s.listeningUpdatedAt = time.Time{}
	}
	s.mu.Unlock()

	s.publishState(ctx)
	return s.Snapshot(ctx)
}

// PushProactiveNotice delivers a non-intrusive silent notice from Noosphere V3 Proactive Engines
// (OA/CI PreFlight Packs, Morning/Evening Battle Briefings, Nightly Dreamer) to the Desktop Avatar & Mobile PWA.
func (s *Service) PushProactiveNotice(ctx context.Context, kind, title, summary, realmID string, pack *noosphere.PreFlightPack) {
	if s == nil {
		return
	}
	s.loadPersistentState(ctx)
	realmName, realmAccent := s.resolveRealmMeta(ctx, realmID)

	noticeKind := "info"
	if kind == "preflight" && pack != nil && pack.AutonomyLevel == "L3" {
		noticeKind = "decision"
	} else if kind == "briefing" {
		noticeKind = "completion"
	}

	notice := BriefingNotice{
		ID:          randomID("pro"),
		Kind:        noticeKind,
		RealmID:     realmID,
		RealmName:   realmName,
		RealmAccent: realmAccent,
		Title:       strings.TrimSpace(title),
		Summary:     strings.TrimSpace(summary),
		ShouldSpeak: false, // Proactive notices stay gently silent by default per user preference
		CreatedAt:   s.nowRFC3339(),
	}

	s.mu.Lock()
	s.briefings = append([]BriefingNotice{notice}, s.briefings...)
	if len(s.briefings) > maxRetainedBriefings {
		s.briefings = s.briefings[:maxRetainedBriefings]
	}
	s.persistBriefingsLocked(ctx)
	s.mu.Unlock()

	s.publishState(ctx)
}

func (s *Service) resolveRealmMeta(ctx context.Context, realmID string) (string, string) {
	if s.noosphere == nil || strings.TrimSpace(realmID) == "" {
		return "", ""
	}
	if realms, err := s.noosphere.ListRealms(ctx); err == nil {
		for _, rm := range realms {
			if rm.ID == realmID {
				return rm.Name, rm.Accent
			}
		}
	}
	return "", ""
}
