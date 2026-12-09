package noosphere

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func configureSafeDecisionModelForTest(t *testing.T, st *store.Store, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	ctx := context.Background()
	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-test-decision",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "typesafe/jev-preview",
	}, false); err != nil {
		t.Fatalf("set jev config: %v", err)
	}
}

func TestAssimilateDecisionModelNoiseDropAndRealmRouting(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}
	realms, err := repo.ListRealms(ctx)
	if err != nil || len(realms) < 2 {
		t.Fatalf("ListRealms: %v (%d)", err, len(realms))
	}
	workRealm := realms[0]
	investIdx := -1
	for i, rm := range realms {
		if rm.ID == "realm_invest" {
			investIdx = i
			break
		}
	}
	if investIdx < 0 {
		t.Fatalf("expected realm_invest in default realms")
	}

	configureSafeDecisionModelForTest(t, st, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		summary, _ := body.State["summary"].(string)

		w.Header().Set("Content-Type", "application/json")
		if summary == "测试一下哈，哈哈没事了" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"worthiness":  map[string]any{"choice": "noise", "confidence": 0.93},
					"memory_kind": map[string]any{"choice": "fact", "confidence": 0.70},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"worthiness":   map[string]any{"choice": "keep", "confidence": 0.92},
				"memory_kind":  map[string]any{"choice": "principle_candidate", "confidence": 0.88},
				"target_realm": map[string]any{"choice": "realm_" + string(rune('0'+investIdx)), "confidence": 0.90},
			},
		})
	})

	// 1. Noise excerpt -> dropped cleanly
	keep, _, _, _, decided := repo.screenSessionSignalWithDecisionModel(
		ctx,
		&workRealm,
		realms,
		"demo",
		"闲聊",
		sessionSignal{Kind: "fact", Body: "测试一下哈，哈哈没事了"},
		"agent::sess-noise-1",
		"2026-12-08",
	)
	if !decided || keep {
		t.Fatalf("expected noise excerpt to be dropped by Decision Model, got keep=%v decided=%v", keep, decided)
	}

	// 2. Real investment principle -> kept, classified as principle_candidate, routed to realm_invest
	keep2, kind2, routedRealm, principleHint, decided2 := repo.screenSessionSignalWithDecisionModel(
		ctx,
		&workRealm,
		realms,
		"stock",
		"仓位止损复盘",
		sessionSignal{Kind: "fact", Body: "单只标的仓位不超过总资金 15%，触发 8% 止损线无条件减仓"},
		"agent::sess-invest-2",
		"2026-12-08",
	)
	if !decided2 || !keep2 {
		t.Fatalf("expected investment rule to be kept, got keep=%v decided=%v", keep2, decided2)
	}
	if !principleHint || kind2 != "decision" && kind2 != "principle_candidate" && kind2 != "principle" {
		t.Fatalf("expected principle hint, got kind=%q principleHint=%v", kind2, principleHint)
	}
	if routedRealm != "realm_invest" {
		t.Fatalf("expected routedRealm=realm_invest, got %q", routedRealm)
	}
}

func TestOpenLoopsDecisionModelDisambiguationAndUserOverrideGuard(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	_ = repo.EnsureBootstrapped(ctx)
	realms, _ := repo.ListRealms(ctx)

	configureSafeDecisionModelForTest(t, st, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// Candidate 0 ("已完成验收报告") -> already_closed
		// Candidate 1 ("常规巡检脚本") -> delegated
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"loop_0": map[string]any{"choice": "already_closed", "confidence": 0.91},
				"loop_1": map[string]any{"choice": "delegated", "confidence": 0.87},
			},
		})
	})

	owed := []OpenLoop{
		{ID: "loop-closed-1", Category: "owed_to_me", Title: "提交验收报告", Counterparty: "合作方"},
		{ID: "loop-manual-pinned", Category: "owed_to_me", Title: "手工锁定追踪项", Counterparty: "负责人"},
	}
	mine := []OpenLoop{
		{ID: "loop-delegate-1", Category: "my_commitments", Title: "常规巡检脚本跟进", Context: "已交由运维团队日常负责"},
	}
	memories := []Memory{
		{ID: "mem-done-1", Title: "验收报告已签收", Content: "合作方已提交验收报告并完成签收"},
	}
	dispositions := loopDispositionMap{
		"loop-manual-pinned": "active",
	}

	nextOwed, nextMine, nextDelegated := repo.refineOpenLoopsWithDecisionModel(
		ctx,
		&realms[0],
		Identity{OwnerName: "张明"},
		owed,
		mine,
		nil,
		memories,
		dispositions,
	)

	// loop-closed-1 removed; loop-manual-pinned untouched!
	if len(nextOwed) != 1 || nextOwed[0].ID != "loop-manual-pinned" {
		t.Fatalf("expected only manually pinned loop in owed, got %+v", nextOwed)
	}
	// loop-delegate-1 moved from mine -> delegated
	if len(nextMine) != 0 {
		t.Fatalf("expected mine to be empty after delegation, got %+v", nextMine)
	}
	if len(nextDelegated) != 1 || nextDelegated[0].ID != "loop-delegate-1" || nextDelegated[0].Category != "delegated_loops" || nextDelegated[0].TrackingMode != "delegated" {
		t.Fatalf("expected loop-delegate-1 moved to delegated_loops, got %+v", nextDelegated)
	}
}

func TestSayDoGapDecisionModelBatchedClassification(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })
	_ = repo.EnsureBootstrapped(ctx)

	// Insert two ambiguous sessions whose titles wouldn't trigger firefight heuristics directly,
	// and verify the batched Decision Model shifts their classification cleanly.
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "codex-1",
		"kind":          "codex",
		"name":          "Codex",
		"connection_id": "local",
		"status":        "ready",
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	for _, s := range []struct {
		id    string
		title string
	}{
		{"saydo-s1", "线上网关凌晨突发抖动"},
		{"saydo-s2", "个人认知体系方法论整理"},
	} {
		if _, err := st.UpsertSession(ctx, map[string]any{
			"agent_id":     "codex-1",
			"id":           s.id,
			"title":        s.title,
			"project_name": "core",
			"status":       "idle",
			"updated_at":   now.Add(-2 * time.Hour).Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("UpsertSession %s: %v", s.id, err)
		}
	}

	called := 0
	configureSafeDecisionModelForTest(t, st, func(w http.ResponseWriter, r *http.Request) {
		called++
		var body struct {
			State map[string]any `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		answers := map[string]any{}
		if sessList, ok := body.State["sessions"].([]any); ok {
			for i, raw := range sessList {
				m, _ := raw.(map[string]any)
				title, _ := m["title"].(string)
				choice := "strategic"
				if title == "线上网关凌晨突发抖动" {
					choice = "firefight"
				} else if title == "个人认知体系方法论整理" {
					choice = "evolution"
				}
				answers["sess_"+string(rune('0'+i))] = map[string]any{"choice": choice, "confidence": 0.90}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	})

	resp, err := repo.ComputeSayDoGap(ctx, "realm_work", 7)
	if err != nil {
		t.Fatalf("ComputeSayDoGap: %v", err)
	}
	if called != 1 {
		t.Fatalf("expected single batched Decision Model call, got %d", called)
	}
	counts := map[string]int{}
	for _, sl := range resp.AttentionBreakdown {
		counts[sl.Category] = sl.Count
	}
	if counts["firefight"] != 1 || counts["evolution"] != 1 {
		t.Fatalf("expected firefight=1 and evolution=1 from Decision Model, got %+v", counts)
	}
}
