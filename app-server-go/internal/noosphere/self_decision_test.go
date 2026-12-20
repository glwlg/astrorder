package noosphere

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/browser"
	"astrorder.dev/app-server/internal/modelgateway"
	"astrorder.dev/app-server/internal/store"
)

func TestSelfDecisionGatesAndPlanARedaction(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir() + "/test.sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	var mu sync.Mutex
	var capturedBodies []string
	var nextAnswers map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		capturedBodies = append(capturedBodies, string(raw))
		ans := nextAnswers
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": ans})
	}))
	t.Cleanup(srv.Close)

	if _, err := modelgateway.SaveGatewayConfig(ctx, st, map[string]any{
		"gateway_type":  "magpie",
		"inference_url": srv.URL + "/v1",
		"api_key":       "sk-test-decision",
	}); err != nil {
		t.Fatalf("SaveGatewayConfig: %v", err)
	}
	if err := st.SetPreference(ctx, browser.JevConfigPreference, browser.JevConfig{
		Mode:  "gateway",
		Model: "google/gemini-decision-2",
	}, false); err != nil {
		t.Fatalf("set jev pref: %v", err)
	}
	if _, err := st.SaveProjectGovernance(ctx, store.ProjectGovernanceConfig{
		SelfHostedModels: []string{"group/gl-max"},
	}); err != nil {
		t.Fatalf("SaveProjectGovernance: %v", err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "wsl-hermes", "name": "WSL · Hermes", "kind": "hermes", "connection_id": "local",
		"status": "ready", "capabilities": map[string]any{}, "control_state": "owned",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	if _, err := st.UpsertProject(ctx, map[string]any{
		"project_id": "p-secret", "source_id": "local", "project_name": "可信空间", "workspace": "/tmp/ws",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.Local)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, HTTPClient: srv.Client()})
	h.SetSelfVoiceActive(func() bool { return false })
	if _, err := h.repo.ListRealms(ctx); err != nil {
		t.Fatalf("ListRealms: %v", err)
	}
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "郭路伟", Tagline: "架构师"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertPrinciple(ctx, Principle{
		Title: "可信空间绝密OA凭证10.64.16.32隔离要求", Statement: "郭路伟负责可信空间测试服务器10.64.16.32",
		RealmID: "realm_work", Active: true,
	}); err != nil {
		t.Fatal(err)
	}

	var brainCalls int
	var nextBrainReply string
	h.SetSelfNativeAgent(
		func(_ context.Context, _ SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			brainCalls++
			return SelfNativeTurnResult{SessionID: "twin-dec-1", Content: nextBrainReply, Model: "WSL · Hermes"}, nil
		},
		func(_ context.Context, _, _ string) error { return nil },
	)

	rev := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	s, _ := h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action: "set_agent", Revision: &rev, AgentID: "wsl-hermes",
		AgentProvider: "magpie", AgentModel: "group/gl-max", ApprovalMode: "auto",
	}); err != nil {
		t.Fatalf("set_agent: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "refresh", Revision: &rev, Realms: []string{"realm_work"}}); err != nil {
		t.Fatalf("refresh realm_work: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 10, Unmetered: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	// 1. Passive mood skipped by Wake Gate -> brain NOT invoked, daily turns NOT consumed, ZERO sensitive leak.
	mu.Lock()
	nextAnswers = map[string]any{"should_wake": map[string]any{"choice": "skip_silent", "confidence": 0.96}}
	mu.Unlock()
	s, _ = h.repo.loadSelf(ctx)
	s.attention.Day = now.Local().Format(time.DateOnly)
	s.attention.Remaining = 0
	s.attention.Rate = 1
	s.attention.Seen = s.evidenceHash
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("tickSelf wake skip: %v", err)
	}
	if brainCalls != 0 {
		t.Fatalf("expected wake gate to block brain call, got brainCalls=%d", brainCalls)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.Used != 0 || s.attention.Status != "决策模型判定暂无需唤醒" {
		t.Fatalf("expected used=0 and wake-skip status, got used=%d status=%q", s.attention.Used, s.attention.Status)
	}

	// 2. Output Gate drops empty filler card ("无新增可推进事项") when wake gate allows wake_deep.
	now = now.Add(2 * time.Hour)
	mu.Lock()
	nextAnswers = map[string]any{
		"should_wake":         map[string]any{"choice": "wake_deep", "confidence": 0.88},
		"card_worth_keeping":  map[string]any{"choice": "drop_filler", "confidence": 0.99},
		"draft_worth_sending": map[string]any{"choice": "suppress", "confidence": 0.95},
	}
	mu.Unlock()
	nextBrainReply = `{"topic":"无新增可推进事项","note":"郭路伟的可信空间10.64.16.32巡检无变化","revisit_hours":0}`
	s, _ = h.repo.loadSelf(ctx)
	s.attention.Remaining = 0
	s.attention.Rate = 1
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("tickSelf filler drop: %v", err)
	}
	if brainCalls != 1 {
		t.Fatalf("expected brain called once, got %d", brainCalls)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Topics) != 0 || s.attention.Status != "决策模型已过滤无增量卡片" {
		t.Fatalf("expected filler card dropped, got topics=%d status=%q", len(s.attention.Topics), s.attention.Status)
	}

	// 3. Output Gate keeps substantive topic (with project name scrubbed before external call!) and suppresses noisy draft.
	now = now.Add(2 * time.Hour)
	mu.Lock()
	nextAnswers = map[string]any{
		"should_wake":         map[string]any{"choice": "wake_deep", "confidence": 0.91},
		"card_worth_keeping":  map[string]any{"choice": "keep", "confidence": 0.93},
		"draft_worth_sending": map[string]any{"choice": "suppress", "confidence": 0.92},
	}
	mu.Unlock()
	nextBrainReply = `{"topic":"可信空间证书结构优化","note":"建议收口到2台主空间节点","draft":"要不要现在看看？","revisit_hours":24}`
	s, _ = h.repo.loadSelf(ctx)
	s.attention.Remaining = 0
	s.attention.Rate = 1
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("tickSelf keep+suppress: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Topics) != 1 || s.attention.Topics[0].Draft != "" {
		t.Fatalf("expected topic kept and noisy draft suppressed, got %+v", s.attention.Topics)
	}

	// 4. Plan A strict privacy verification: ZERO sensitive realm/owner/project/IP strings reached external decision model.
	mu.Lock()
	allPayloads := strings.Join(capturedBodies, "\n")
	mu.Unlock()
	for _, secret := range []string{"绝密OA凭证", "10.64.16.32", "可信空间", "郭路伟", "建议收口到2台主空间节点", "要不要现在看看"} {
		if strings.Contains(allPayloads, secret) {
			t.Fatalf("Plan A privacy violation: external decision payload contained %q\npayload=%s", secret, allPayloads)
		}
	}
}
