package concierge

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

// NS-10a: Concurrent Steward turns across multiple realms must NOT overwrite each other's
// watch IDs, pendingSource, busy state, or voice progress tracker.
func TestConcurrentMultiRealmStewardTurnsStateIsolation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

	var (
		mu       sync.Mutex
		requests []StewardTurnRequest
	)
	svc := NewService(Options{
		Store: st,
		Now:   func() time.Time { return now },
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			mu.Lock()
			requests = append(requests, req)
			mu.Unlock()
			switch req.RealmID {
			case "realm_work":
				return StewardTurnResult{
					AgentID:      "codex-1",
					SessionID:    "sess-work",
					SessionKey:   "codex-1::sess-work",
					SessionTitle: "工作会话",
					WatchID:      "watch-work",
				}, nil
			default:
				return StewardTurnResult{
					AgentID:      "codex-1",
					SessionID:    "sess-life",
					SessionKey:   "codex-1::sess-life",
					SessionTitle: "生活会话",
					WatchID:      "watch-life",
				}, nil
			}
		},
	})
	defer func() { _ = svc.Close(ctx) }()

	// Bind a masked/safe Steward agent (codex)
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "codex-1",
		"kind":          "codex",
		"name":          "Codex Gateway",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    now.Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	agentID := "codex-1"
	voicePol := VoicePolicyRemoteOnly
	svc.UpdateSettings(ctx, SettingsPatch{
		BoundAgentID: &agentID,
		VoicePolicy:  &voicePol,
	})

	// Turn 1: Voice utterance in realm_work (starts voiceProgressTracker for realm_work)
	if _, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:      "梳理今天工作域重点",
		Source:    "voice_web",
		RealmID:   "realm_work",
		VoiceMode: true,
	}); err != nil {
		t.Fatalf("work turn failed: %v", err)
	}

	// Turn 2: Concurrent text utterance in realm_life (must NOT cancel realm_work's voiceProgress!)
	if _, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:      "记一条家庭购物清单",
		Source:    "text",
		RealmID:   "realm_life",
		VoiceMode: false,
	}); err != nil {
		t.Fatalf("life turn failed: %v", err)
	}

	svc.mu.RLock()
	workVoiceActive := svc.voiceProgress != nil && svc.voiceProgress.watchID == "watch-work"
	turnCount := len(svc.stewardTurns)
	svc.mu.RUnlock()
	if !workVoiceActive || turnCount != 2 {
		t.Fatalf("expected 2 concurrent steward turns & realm_work voiceProgress intact, got turns=%d voiceActive=%v", turnCount, workVoiceActive)
	}

	// Complete realm_life FIRST -> realm_work MUST remain busy AND keep its voiceProgress active!
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "watch-life",
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     "codex-1::sess-life",
		ReplySummary: "已记入家庭购物清单。",
	})
	if !svc.IsStewardBusy() {
		t.Fatalf("realm_work turn is still running; IsStewardBusy() must remain true")
	}
	svc.mu.RLock()
	stillTrackingWork := svc.voiceProgress != nil && svc.voiceProgress.watchID == "watch-work"
	lifeReply := svc.lastReply
	svc.mu.RUnlock()
	if !stillTrackingWork {
		t.Fatalf("completing realm_life MUST NOT prematurely cancel realm_work's voiceProgressTracker")
	}
	if lifeReply == nil || lifeReply.ShouldSpeak {
		t.Fatalf("realm_life text turn must NOT speak under remote_voice_only, got %+v", lifeReply)
	}

	// Now complete realm_work -> should speak via voice_web and clear busy state
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "watch-work",
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     "codex-1::sess-work",
		ReplySummary: "今天工作域重点是完成性能治理。",
	})
	if svc.IsStewardBusy() {
		t.Fatalf("expected IsStewardBusy()==false after both turns finished")
	}
	svc.mu.RLock()
	workReply := svc.lastReply
	svc.mu.RUnlock()
	if workReply == nil || !workReply.ShouldSpeak || workReply.Source != "voice_web" {
		t.Fatalf("expected realm_work voice turn reply to speak with source=voice_web, got %+v", workReply)
	}
}

// NS-10b: Steward must guard high-sensitivity realms against unmasked external agents and
// never hardcode full_access (defaulting to auto, and manual for high-sensitivity/strict realms).
func TestStewardSensitivityGuardBlocksExternalAgentAndEnforcesSafeApprovalMode(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)

	for _, ag := range []map[string]any{
		{"id": "grok-ext", "kind": "grok", "name": "Grok External", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.Format(time.RFC3339)},
		{"id": "codex-safe", "kind": "codex", "name": "Codex Masked", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.Format(time.RFC3339)},
	} {
		if _, err := st.UpsertAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	gov := store.DefaultProjectGovernanceConfig()
	gov.AgentMasked = map[string]bool{
		"grok-ext":   false,
		"codex-safe": true,
	}
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatal(err)
	}

	var captured []StewardTurnRequest
	svc := NewService(Options{
		Store: st,
		Now:   func() time.Time { return now },
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			captured = append(captured, req)
			return StewardTurnResult{
				AgentID:    req.AgentID,
				SessionID:  "s-1",
				SessionKey: req.AgentID + "::s-1",
				WatchID:    "w-1",
			}, nil
		},
	})
	defer func() { _ = svc.Close(ctx) }()

	if err := svc.noosphere.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.noosphere.UpsertRealm(ctx, noosphere.Realm{
		ID:          "realm_public",
		Name:        "公开沙箱",
		Isolation:   "shared",
		Sensitivity: "normal",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Unmasked external agent + high-sensitivity realm_life -> BLOCKED
	extID := "grok-ext"
	svc.UpdateSettings(ctx, SettingsPatch{BoundAgentID: &extID})
	resp, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:    "帮我整理体检报告记录",
		Source:  "text",
		RealmID: "realm_life",
	})
	if err == nil || resp.OK || !strings.Contains(resp.SpokenReply, "高敏隐私保护") {
		t.Fatalf("expected high-sensitivity realm blocked on external agent, got resp=%+v err=%v", resp, err)
	}
	if len(captured) != 0 {
		t.Fatalf("SendToSteward must NOT be called when blocked by sensitivity guard")
	}

	// 2. Masked agent + high-sensitivity realm_life -> allowed with ApprovalMode="manual" (NOT full_access!)
	safeID := "codex-safe"
	svc.UpdateSettings(ctx, SettingsPatch{BoundAgentID: &safeID})
	if _, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:    "帮我整理体检报告记录",
		Source:  "text",
		RealmID: "realm_life",
	}); err != nil {
		t.Fatalf("expected masked agent allowed on realm_life: %v", err)
	}
	if len(captured) != 1 || captured[0].ApprovalMode != "manual" {
		t.Fatalf("expected ApprovalMode=manual for high-sensitivity/strict realm, got %+v", captured)
	}

	// 3. Shared normal realm -> ApprovalMode="auto" (still NEVER full_access!)
	if _, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:    "帮我总结公开技术文章",
		Source:  "text",
		RealmID: "realm_public",
	}); err != nil {
		t.Fatalf("expected shared normal realm allowed: %v", err)
	}
	if len(captured) != 2 || captured[1].ApprovalMode != "auto" {
		t.Fatalf("expected ApprovalMode=auto for shared normal realm, got %+v", captured)
	}
}
