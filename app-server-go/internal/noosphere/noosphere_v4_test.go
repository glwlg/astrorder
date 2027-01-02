package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func setupV4Fixture(t *testing.T) (*Handler, *Repository, Entity, Entity, Entity) {
	t.Helper()
	st := openTestStore(t)
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	h := NewHandler(Options{
		Store:      st,
		Now:        func() time.Time { return now },
		Authorizer: allowAllAuth{},
	})
	repo := h.Repository()
	ctx := context.Background()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}

	vendor, err := repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "org",
		Name:       "滴普科技",
		Aliases:    []string{"滴普", "Deepexi"},
		Summary:    "数据管理系统二开承建厂商",
		Status:     "watch",
		Importance: 4,
		Tags:       []string{"厂商", "交付"},
	})
	if err != nil {
		t.Fatalf("upsert vendor: %v", err)
	}
	proj, err := repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "project",
		Name:       "国联可信数据空间",
		Summary:    "集团级可信数据空间核心工程",
		Status:     "active",
		Importance: 5,
		Tags:       []string{"核心项目"},
	})
	if err != nil {
		t.Fatalf("upsert proj: %v", err)
	}
	leader, err := repo.UpsertEntity(ctx, Entity{
		RealmID:    "realm_work",
		Kind:       "person",
		Name:       "刘总",
		Summary:    "分管数字赋能中心拍板领导",
		Status:     "active",
		Importance: 5,
		Tags:       []string{"领导", "拍板"},
	})
	if err != nil {
		t.Fatalf("upsert leader: %v", err)
	}
	_, _ = repo.UpsertRelation(ctx, Relation{
		RealmID: "realm_work", FromID: vendor.ID, ToID: proj.ID, Rel: "delivers", Label: "承建交付", Weight: 5,
	})
	_, _ = repo.UpsertRelation(ctx, Relation{
		RealmID: "realm_work", FromID: proj.ID, ToID: leader.ID, Rel: "reports_to", Label: "汇报拍板", Weight: 5,
	})
	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "生产安全与可维护性不可妥协",
		Statement:  "绝不接受先上线演示后补安全评审、无高可用或明文外网直连。",
		Confidence: 0.96,
		Active:     true,
	})
	_, _ = repo.AddMemory(ctx, Memory{
		RealmID:    "realm_work",
		Kind:       "commitment",
		Title:      "滴普科技补齐数据管理二开验收材料",
		Content:    "滴普科技承诺 2026-12-01 前交付二开测试报告并补齐缺陷。",
		EntityIDs:  []string{vendor.ID, proj.ID},
		Impact:     "high",
		OccurredAt: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
	})
	return h, repo, vendor, proj, leader
}

func TestV4_GraphRAG_EntityPulse_And_Domino(t *testing.T) {
	_, repo, vendor, proj, leader := setupV4Fixture(t)
	ctx := context.Background()

	// Engine 4A: Graph-RAG multi-hop diffusion via alias "Deepexi" -> diffuses to proj and leader
	rag, err := repo.HybridSearch(ctx, GraphRAGRequest{
		RealmID: "realm_work",
		Query:   "Deepexi 二开验收风险",
		MaxHops: 2,
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("HybridSearch: %v", err)
	}
	if len(rag.Entities) < 2 {
		t.Fatalf("expected >=2 diffused entities, got %d", len(rag.Entities))
	}
	foundProj := false
	for _, hit := range rag.Entities {
		if hit.Entity.ID == proj.ID {
			foundProj = true
		}
	}
	if !foundProj {
		t.Fatalf("expected Graph-RAG 1-hop diffusion to surface project %s, hits=%+v", proj.Name, rag.Entities)
	}

	// Engine 4B: Entity Pulse
	pulse, err := repo.ComputeEntityPulse(ctx, vendor.ID)
	if err != nil {
		t.Fatalf("ComputeEntityPulse: %v", err)
	}
	if pulse.EntityID != vendor.ID || pulse.ReliabilityScore <= 0 || len(pulse.Timeline) == 0 {
		t.Fatalf("unexpected pulse: %+v", pulse)
	}

	// Engine 6A: Domino Risk Simulation (genuinely matching security redline, never fabricating unmatched redlines)
	domino, err := repo.SimulateDomino(ctx, DominoRequest{
		EntityID: vendor.ID,
		Scenario: "二开交付延期两周，厂商申请跳过安全评审先上线演示",
		RealmID:  "realm_work",
		MaxHops:  3,
	})
	if err != nil {
		t.Fatalf("SimulateDomino: %v", err)
	}
	if domino.BlastRadiusCount < 2 {
		t.Fatalf("expected domino blast radius >= 2 (proj + leader), got %+v", domino)
	}
	foundLeaderNotify := false
	for _, p := range domino.NotifyPeople {
		if p == leader.Name {
			foundLeaderNotify = true
		}
	}
	if !foundLeaderNotify {
		t.Fatalf("expected %s in NotifyPeople, got %v", leader.Name, domino.NotifyPeople)
	}
	if len(domino.TriggeredRedlines) == 0 || !strings.Contains(domino.HeadsUpScript, vendor.Name) {
		t.Fatalf("expected redline + heads-up script, got %+v", domino)
	}
	dominoBenign, err := repo.SimulateDomino(ctx, DominoRequest{
		EntityID: vendor.Name, // also verifies resolution by entity name
		Scenario: "普通周报模板字体调整",
		RealmID:  "realm_work",
		MaxHops:  2,
	})
	if err != nil {
		t.Fatalf("SimulateDomino by name: %v", err)
	}
	if len(dominoBenign.TriggeredRedlines) != 0 {
		t.Fatalf("domino MUST NOT fabricate redlines for unrelated scenario, got %v", dominoBenign.TriggeredRedlines)
	}
}

func TestV4_StandingOrders_IMPush_And_SayDoGap(t *testing.T) {
	h, repo, _, _, _ := setupV4Fixture(t)
	ctx := context.Background()

	var mu sync.Mutex
	var pushedMsgs []string
	h.SetIMBridgeSender(func(ctx context.Context, channel, text string) (string, error) {
		mu.Lock()
		pushedMsgs = append(pushedMsgs, text)
		mu.Unlock()
		return "wechat:ok", nil
	})

	orders, err := repo.ListStandingOrders(ctx, "realm_work")
	if err != nil || len(orders) < 4 {
		t.Fatalf("expected >=4 built-in standing orders, got %d (err=%v)", len(orders), err)
	}

	// Run weekly say-do digest order immediately and assert IM push + log recorded
	logEntry, err := repo.RunStandingOrderNow(ctx, "order_weekly_saydo", func(ctx context.Context, ch, text string) (string, error) {
		mu.Lock()
		pushedMsgs = append(pushedMsgs, text)
		mu.Unlock()
		return "wechat:ok", nil
	}, nil)
	if err != nil {
		t.Fatalf("RunStandingOrderNow: %v", err)
	}
	if !logEntry.IMPushed || !strings.Contains(logEntry.OutputSummary, "目标聚焦度") {
		t.Fatalf("expected IM pushed say-do digest, got %+v", logEntry)
	}

	// Mount web_sentinel on realm_work with NotifyIM opted in so sensory routing triggers Standing Orders IM push
	if _, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:     "realm_work",
		ConnectorID: "web_sentinel",
		ResourceID:  "*",
		Enabled:     true,
		NotifyIM:    true,
	}); err != nil {
		t.Fatalf("mount web_sentinel: %v", err)
	}

	// Trigger OA Sentinel event through Handler -> must fire order_oa_redline_guard + push IM
	ev := &store.Event{
		ID:   "ev_oa_1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"kind":    "oa_approval",
			"title":   "可信数据空间外网直连变更审批",
			"summary": "厂商申请临时跳过安全评审直接开通外网明文端口演示。",
		},
	}
	pack, created := h.HandleSensoryEvent(ctx, ev)
	if !created || pack.ID == "" {
		t.Fatalf("expected PreFlightPack created from OA event")
	}
	mu.Lock()
	pushedCount := len(pushedMsgs)
	mu.Unlock()
	if pushedCount < 2 {
		t.Fatalf("expected >=2 IM bridge pushes (weekly digest + OA redline guard), got %d", pushedCount)
	}

	// Engine 6B: Say-Do Gap direct check
	report, err := repo.ComputeSayDoGap(ctx, "realm_work", 14)
	if err != nil || !report.OK || report.AlignmentScore < 35 || report.AlignmentScore > 100 {
		t.Fatalf("unexpected SayDoGap report: %+v err=%v", report, err)
	}
}

func TestV4_StyleDNA_Ghostwrite_WarRoom_And_MeetingCoPilot(t *testing.T) {
	h, repo, vendor, _, leader := setupV4Fixture(t)
	ctx := context.Background()

	// Engine 5: Counterparty-aware Ghostwrite for leadership vs vendor
	gwLeader, err := repo.DraftGhostwrite(ctx, nil, GhostwriteRequest{
		RealmID:        "realm_work",
		TargetEntityID: leader.ID,
		Intent:         "同步可信数据空间二开验收延期的两套兜底方案",
		Channel:        "wechat",
	}, nil)
	if err != nil {
		t.Fatalf("DraftGhostwrite leader: %v", err)
	}
	if gwLeader.InferredRole != "leadership" || len(gwLeader.Variants) != 3 {
		t.Fatalf("expected leadership role + 3 variants, got role=%s variants=%d", gwLeader.InferredRole, len(gwLeader.Variants))
	}

	gwVendor, err := repo.DraftGhostwrite(ctx, nil, GhostwriteRequest{
		RealmID:        "realm_work",
		TargetEntityID: vendor.ID,
		Intent:         "督促本周交付达标的二开验收报告",
	}, nil)
	if err != nil {
		t.Fatalf("DraftGhostwrite vendor: %v", err)
	}
	if gwVendor.InferredRole != "vendor" || len(gwVendor.Variants) != 3 {
		t.Fatalf("expected vendor role + 3 variants, got role=%s", gwVendor.InferredRole)
	}

	// Engine 3: War Room parallel DAG orchestrator (including mock live agent delegator)
	delegated := false
	mission, err := repo.LaunchWarRoomMission(ctx, LaunchWarRoomRequest{
		RealmID:      "realm_work",
		Objective:    "应对滴普科技二开延期对国联可信数据空间上线的影响",
		AutoDispatch: true,
	}, func(ctx context.Context, title, prompt, realmID string) (string, string, error) {
		delegated = true
		return "codex::war_sess_1", "codex", nil
	}, nil)
	if err != nil {
		t.Fatalf("LaunchWarRoomMission: %v", err)
	}
	if !delegated || len(mission.Tracks) != 4 || mission.ExecutiveBrief == "" || mission.SpokenSummary == "" {
		t.Fatalf("unexpected warroom mission: %+v", mission)
	}

	// Engine 1: Live Meeting Redline Co-Pilot (<20ms)
	whispers := h.EvaluateMeetingWhisper(ctx, "mtg_live_1", "滴普科技", "为了赶进度要不先上线演示，安全评审下周我来跟进补齐", 125)
	if len(whispers) < 2 {
		t.Fatalf("expected redline_alert + commitment_detected whispers, got %+v", whispers)
	}
	hasRedline, hasCommit := false, false
	for _, w := range whispers {
		if w.Kind == "redline_alert" {
			hasRedline = true
		}
		if w.Kind == "commitment_detected" {
			hasCommit = true
		}
	}
	if !hasRedline || !hasCommit {
		t.Fatalf("expected both redline_alert and commitment_detected, got %+v", whispers)
	}

	// HTTP smoke tests for key V4 endpoints
	reqBody, _ := json.Marshal(DominoRequest{EntityID: vendor.ID, Scenario: "延期测试", RealmID: "realm_work"})
	req := httptest.NewRequest(http.MethodPost, BasePath+"/domino", bytes.NewReader(reqBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /domino status=%d body=%s", rec.Code, rec.Body.String())
	}

	req2 := httptest.NewRequest(http.MethodGet, BasePath+"/say-do-gap?realm_id=realm_work&days=14", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "alignment_score") {
		t.Fatalf("GET /say-do-gap status=%d body=%s", rec2.Code, rec2.Body.String())
	}
}

func TestV4_SensoryIMRespectsMountAndScheduleGates(t *testing.T) {
	h, repo, _, _, _ := setupV4Fixture(t)
	ctx := context.Background()

	var mu sync.Mutex
	var pushedMsgs []string
	h.SetIMBridgeSender(func(ctx context.Context, channel, text string) (string, error) {
		mu.Lock()
		pushedMsgs = append(pushedMsgs, text)
		mu.Unlock()
		return "telegram:ok", nil
	})

	// Even if global schedule has IMBridgeEnabled + IMPushL3 enabled, a ToolMount with
	// NotifyIM=false MUST suppress all automatic IM notifications (including order_oa_redline_guard).
	cfg := DefaultProactiveScheduleConfig()
	cfg.IMBridgeEnabled = true
	cfg.IMPushL3 = true
	if _, err := repo.SaveScheduleConfig(ctx, cfg); err != nil {
		t.Fatalf("SaveScheduleConfig: %v", err)
	}

	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:     "realm_work",
		ConnectorID: "web_sentinel",
		ResourceID:  "*",
		Enabled:     true,
		NotifyIM:    false,
	})
	if err != nil {
		t.Fatalf("mount web_sentinel: %v", err)
	}

	ev1 := &store.Event{
		ID:   "ev_oa_muted_1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"kind":    "oa_approval",
			"title":   "IT基础设施权限申请-测试静音",
			"summary": "申请开通生产VPN账号与堡垒机权限。",
		},
	}
	pack, created := h.HandleSensoryEvent(ctx, ev1)
	if !created || pack.ID == "" {
		t.Fatalf("expected PreFlightPack created even when NotifyIM=false")
	}
	mu.Lock()
	mutedCount := len(pushedMsgs)
	mu.Unlock()
	if mutedCount != 0 {
		t.Fatalf("expected 0 IM pushes when mount.NotifyIM=false, got %d (%v)", mutedCount, pushedMsgs)
	}

	// Turning mount.NotifyIM=true enables IM push for new events on that mount.
	mount.NotifyIM = true
	if _, err := repo.UpsertToolMount(ctx, mount); err != nil {
		t.Fatalf("enable NotifyIM on mount: %v", err)
	}
	ev2 := &store.Event{
		ID:   "ev_oa_unmuted_2",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"kind":    "oa_approval",
			"title":   "IT基础设施权限申请-测试开启",
			"summary": "申请跳过评审临时开放外网明文端口。",
		},
	}
	pack2, created2 := h.HandleSensoryEvent(ctx, ev2)
	if !created2 || pack2.ID == "" {
		t.Fatalf("expected second PreFlightPack created")
	}
	mu.Lock()
	afterOptIn := len(pushedMsgs)
	mu.Unlock()
	if afterOptIn != 1 {
		t.Fatalf("expected exactly 1 IM push when mount.NotifyIM=true, got %d (%v)", afterOptIn, pushedMsgs)
	}

	// Scheduled standing orders must also send 0 IM messages when cfg.IMBridgeEnabled=false.
	cfg.IMBridgeEnabled = false
	cfg.EnableDreamer = false
	cfg.EnableBriefings = false
	if _, err := repo.SaveScheduleConfig(ctx, cfg); err != nil {
		t.Fatalf("disable IMBridgeEnabled: %v", err)
	}
	// Friday 16:05 matches built-in order_weekly_saydo ("FRI 16:00").
	friAfternoon := time.Date(2026, 12, 18, 16, 5, 0, 0, time.Local)
	h.checkProactiveClock(ctx, friAfternoon)
	mu.Lock()
	afterSched := len(pushedMsgs)
	mu.Unlock()
	if afterSched != 1 {
		t.Fatalf("expected scheduled standing orders to push 0 IM messages when IMBridgeEnabled=false, got %d (%v)", afterSched-1, pushedMsgs)
	}
}

func TestPreFlightAllPinsFailedExecutionsFirst(t *testing.T) {
	h, repo, _, _, _ := setupV4Fixture(t)
	ctx := context.Background()

	seed := []PreFlightPack{
		{
			ID:              "pf_ok_1",
			RealmID:         "realm_work",
			Status:          "approved",
			ExecutionStatus: "succeeded",
			Title:           "已成功审批-新",
			CreatedAt:       "2026-12-16T09:00:00Z",
		},
		{
			ID:              "pf_pending_2",
			RealmID:         "realm_work",
			Status:          "pending",
			Title:           "待判断审批",
			CreatedAt:       "2026-12-16T08:50:00Z",
		},
		{
			ID:              "pf_failed_3",
			RealmID:         "realm_work",
			Status:          "pending",
			ExecutionStatus: "failed",
			ExecutionError:  "OA 超时",
			Title:           "执行失败审批-旧",
			CreatedAt:       "2026-12-16T08:00:00Z",
		},
	}
	if err := repo.saveAllPreFlightPacks(ctx, seed); err != nil {
		t.Fatalf("saveAllPreFlightPacks: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, BasePath+"/preflight?realm_id=realm_work&status=all&limit=2", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /preflight status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK    bool            `json:"ok"`
		Items []PreFlightPack `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Items) != 2 || resp.Items[0].ID != "pf_failed_3" || resp.Items[1].ID != "pf_ok_1" {
		t.Fatalf("expected failed pack pinned first before limit slice, got %+v", resp.Items)
	}
}
