package concierge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/noosphere"
)

func TestPerRealmStewardSessionsAndDecisionModelVoiceRouting(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	repo := noosphere.NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	// Mock Decision Model server routing generic voice utterances across work / invest / life
	decisionCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decisionCalls++
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		utt, _ := body.State["utterance"].(string)

		target := "realm_work"
		switch {
		case strings.Contains(utt, "仓位") || strings.Contains(utt, "股票") || strings.Contains(utt, "ETF"):
			target = "realm_invest"
		case strings.Contains(utt, "周末") || strings.Contains(utt, "家人") || strings.Contains(utt, "体检"):
			target = "realm_life"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"target_realm": map[string]any{"choice": target, "confidence": 0.93},
			},
		})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-concierge-route",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}

	var calls []StewardTurnRequest
	seq := 0
	svc := NewService(Options{
		Store:     st,
		Noosphere: repo,
		Now:       func() time.Time { return now },
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			calls = append(calls, req)
			if !req.ForceNewSession && req.ExistingSessionKey != "" {
				return StewardTurnResult{
					AgentID:      "local-codex",
					SessionID:    strings.TrimPrefix(req.ExistingSessionKey, "local-codex::"),
					SessionKey:   req.ExistingSessionKey,
					SessionTitle: "续聊-" + req.RealmID,
					WatchID:      "w-cont",
					CreatedNew:   false,
					ProjectName:  "识海",
				}, nil
			}
			seq++
			sid := fmt.Sprintf("sess-%d", seq)
			return StewardTurnResult{
				AgentID:      "local-codex",
				SessionID:    sid,
				SessionKey:   "local-codex::" + sid,
				SessionTitle: "新会话-" + req.RealmID,
				WatchID:      "w-" + sid,
				CreatedNew:   true,
				ProjectName:  "识海",
			}, nil
		},
	})

	projKey, projName, ws, aid := "proj-noo", "识海", "/tmp/noosphere", "local-codex"
	svc.UpdateSettings(ctx, SettingsPatch{
		BoundProjectKey:  &projKey,
		BoundProjectName: &projName,
		BoundWorkspace:   &ws,
		BoundAgentID:     &aid,
	})

	// 1. Voice utterance (holo_voice) about work -> Decision Model routes to realm_work -> creates sess-1
	res1, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "帮我整理本周架构评审重点",
		Source: "holo_voice",
	})
	if err != nil || !res1.OK {
		t.Fatalf("turn 1 failed: %v", err)
	}
	if res1.RoutedRealmID != "realm_work" || res1.RoutingSource != "decision_model" {
		t.Fatalf("expected decision_model routing to realm_work, got realm=%q source=%q", res1.RoutedRealmID, res1.RoutingSource)
	}
	if res1.State.RealmSessionKeys["realm_work"] != "local-codex::sess-1" {
		t.Fatalf("expected realm_work bound to sess-1, got %+v", res1.State.RealmSessionKeys)
	}

	// 2. Voice utterance (ble_remote) about investing -> Decision Model routes to realm_invest -> creates SEPARATE sess-2!
	res2, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "复盘一下这周股票和 ETF 仓位配比",
		Source: "ble_remote",
	})
	if err != nil || !res2.OK {
		t.Fatalf("turn 2 failed: %v", err)
	}
	if res2.RoutedRealmID != "realm_invest" || res2.RoutingSource != "decision_model" {
		t.Fatalf("expected decision_model routing to realm_invest, got realm=%q source=%q", res2.RoutedRealmID, res2.RoutingSource)
	}
	if res2.State.RealmSessionKeys["realm_invest"] != "local-codex::sess-2" || res2.State.RealmSessionKeys["realm_work"] != "local-codex::sess-1" {
		t.Fatalf("expected isolated per-realm sessions, got %+v", res2.State.RealmSessionKeys)
	}

	// 3. Voice utterance returning to work -> CONTINUES sess-1 without opening a new session!
	res3, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:   "再补一条关于性能压测的评审项",
		Source: "voice_web",
	})
	if err != nil || !res3.OK {
		t.Fatalf("turn 3 failed: %v", err)
	}
	if calls[2].ExistingSessionKey != "local-codex::sess-1" || calls[2].ForceNewSession {
		t.Fatalf("expected turn 3 to continue realm_work sess-1, got %+v", calls[2])
	}

	// 4. Desktop explicit text selection -> honors explicit realm_life WITHOUT calling Decision Model!
	callsBeforeExplicit := decisionCalls
	res4, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:    "记一下下个月的计划",
		Source:  "text",
		RealmID: "realm_life",
	})
	if err != nil || !res4.OK {
		t.Fatalf("turn 4 failed: %v", err)
	}
	if res4.RoutedRealmID != "realm_life" || res4.RoutingSource != "explicit" {
		t.Fatalf("expected explicit realm_life routing, got realm=%q source=%q", res4.RoutedRealmID, res4.RoutingSource)
	}
	if decisionCalls != callsBeforeExplicit {
		t.Fatalf("expected desktop explicit selection to skip Decision Model call, before=%d after=%d", callsBeforeExplicit, decisionCalls)
	}
	if res4.State.RealmSessionKeys["realm_life"] != "local-codex::sess-3" {
		t.Fatalf("expected realm_life bound to sess-3, got %+v", res4.State.RealmSessionKeys)
	}

	// 5. Reset ONLY realm_invest -> realm_work & realm_life remain untouched!
	resetRes, err := svc.NewStewardSessionForRealm(ctx, "realm_invest", "", "text", false)
	if err != nil || !resetRes.OK {
		t.Fatalf("NewStewardSessionForRealm failed: %v", err)
	}
	if _, stillHasInvest := resetRes.State.RealmSessionKeys["realm_invest"]; stillHasInvest {
		t.Fatalf("expected realm_invest session cleared, got %+v", resetRes.State.RealmSessionKeys)
	}
	if resetRes.State.RealmSessionKeys["realm_work"] != "local-codex::sess-1" ||
		resetRes.State.RealmSessionKeys["realm_life"] != "local-codex::sess-3" {
		t.Fatalf("expected realm_work and realm_life sessions preserved, got %+v", resetRes.State.RealmSessionKeys)
	}

	// 6. Mobile PWA async Steward turn -> MobileShouldSpeak=true while Desktop ShouldSpeak=false (never hijacks PC!),
	// VoiceMode is propagated, and multi-line replies are preserved completely instead of cutting off after line 2.
	resMob, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:           "今晚吃什么好？",
		Source:         "mobile_pwa",
		AutoRouteRealm: true,
		VoiceMode:      true,
	})
	if err != nil || !resMob.OK {
		t.Fatalf("mobile turn failed: %v", err)
	}
	if !calls[len(calls)-1].VoiceMode {
		t.Fatalf("expected VoiceMode=true propagated to StewardTurnRequest")
	}
	svc.OnWatchCompleted(ctx, WatchCompletion{
		WatchID:      "w-cont",
		ParentKey:    ParentKeySteward,
		State:        "completed",
		ChildKey:     resMob.State.StewardSessionKey,
		ReplySummary: "清淡首推：**菌菇虾仁豆腐煲**。\n\n再给你 2 个备选：\n1. 潮汕海鲜砂锅粥配白灼生菜。\n2. 清蒸鲈鱼配娃娃菜。",
	})
	snapMob := svc.Snapshot(ctx)
	if snapMob.LastReply == nil {
		t.Fatalf("expected LastReply after mobile steward completion")
	}
	if snapMob.LastReply.ShouldSpeak {
		t.Fatalf("expected desktop ShouldSpeak=false for mobile_pwa reply so PC speakers stay silent")
	}
	if !snapMob.LastReply.MobileShouldSpeak {
		t.Fatalf("expected MobileShouldSpeak=true so Mobile PWA speaks the async Steward reply")
	}
	if strings.Contains(snapMob.LastReply.Text, "**") {
		t.Fatalf("expected markdown bold stripped from reply text, got %q", snapMob.LastReply.Text)
	}
	if !strings.Contains(snapMob.LastReply.Text, "潮汕海鲜砂锅粥") || !strings.Contains(snapMob.LastReply.Text, "清蒸鲈鱼") {
		t.Fatalf("expected multi-line spoken reply preserved past line 2, got %q", snapMob.LastReply.Text)
	}
}
