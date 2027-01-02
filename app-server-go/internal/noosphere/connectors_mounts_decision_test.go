package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

type mockToolConnector struct {
	id         string
	info       ConnectorInfo
	mu         sync.Mutex
	execCalls  []ActionExecutionRequest
	execResult ActionExecutionResult
	execErr    error
}

func (m *mockToolConnector) ID() string { return m.id }

func (m *mockToolConnector) Info(_ context.Context) ConnectorInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := m.info
	if info.ID == "" {
		info.ID = m.id
	}
	return info
}

func (m *mockToolConnector) ExecuteAction(_ context.Context, req ActionExecutionRequest) (ActionExecutionResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.execCalls = append(m.execCalls, req)
	return m.execResult, m.execErr
}

func (m *mockToolConnector) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.execCalls)
}

func (m *mockToolConnector) lastCall() ActionExecutionRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.execCalls[len(m.execCalls)-1]
}

func TestConnectorRegistryToolMountCRUDMatchingAndLegacyMigration(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	wsConn := &mockToolConnector{
		id: "web_sentinel",
		info: ConnectorInfo{
			ID:        "web_sentinel",
			Name:      "网页哨兵",
			Available: true,
			Resources: []ConnectorResource{
				{
					ID:   "rule_oa_approvals",
					Name: "OA待审批监控",
					Kind: "rule",
					Subtypes: []ConnectorSubtypeInfo{
						{
							ID:   "leave",
							Name: "请假单",
							Actions: []DecisionOptionSpec{
								{ID: "approve", Label: "同意", Style: "primary", DefaultInput: "同意"},
								{ID: "reject", Label: "退回", Style: "danger", HighRisk: true, RequiresInput: true},
							},
						},
					},
				},
				{
					ID:   "rule_price",
					Name: "显卡价格监控",
					Kind: "rule",
				},
			},
		},
	}
	h.RegisterConnector(wsConn)

	// Verify connector registry
	if got, ok := h.GetConnector("web_sentinel"); !ok || got.ID() != "web_sentinel" {
		t.Fatalf("expected web_sentinel connector registered")
	}
	conns := h.ListConnectors(ctx)
	if len(conns) != 1 || len(conns[0].Resources) != 2 {
		t.Fatalf("unexpected ListConnectors: %+v", conns)
	}

	// Legacy OA auto-migration should detect ONLY rule_oa_approvals (NOT rule_price)
	migrated, err := h.EnsureDefaultMountsMigrated(ctx)
	if err != nil {
		t.Fatalf("EnsureDefaultMountsMigrated: %v", err)
	}
	if len(migrated) != 1 || migrated[0].ResourceID != "rule_oa_approvals" || migrated[0].AutonomyMode != "manual" || migrated[0].ReasoningTier != "fast" || !migrated[0].EscalateToFlagship {
		t.Fatalf("unexpected migrated mounts: %+v", migrated)
	}

	// Second call is idempotent no-op
	migrated2, err := h.EnsureDefaultMountsMigrated(ctx)
	if err != nil || len(migrated2) != 0 {
		t.Fatalf("expected idempotent migration no-op, got len=%d err=%v", len(migrated2), err)
	}

	// Deleting migrated mount and re-running migration must NOT recreate it
	if err := repo.DeleteToolMount(ctx, migrated[0].ID); err != nil {
		t.Fatalf("DeleteToolMount: %v", err)
	}
	migrated3, _ := h.EnsureDefaultMountsMigrated(ctx)
	if len(migrated3) != 0 {
		t.Fatalf("expected migration marker to prevent recreating deleted default mount, got %+v", migrated3)
	}

	// ToolMount CRUD + defaults + clamping + specificity matching
	mWild, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:           "realm_work",
		ConnectorID:       "web_sentinel",
		ResourceID:        "*",
		Enabled:           true,
		AutoMinConfidence: 0.40, // clamps to 0.70
	})
	if err != nil {
		t.Fatalf("UpsertToolMount wildcard: %v", err)
	}
	if mWild.ReasoningTier != "fast" || !mWild.EscalateToFlagship || mWild.AutonomyMode != "manual" || mWild.AutoMinConfidence != 0.70 {
		t.Fatalf("unexpected defaults/clamping: %+v", mWild)
	}

	mSpecific, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:           "realm_work",
		ConnectorID:       "web_sentinel",
		ResourceID:        "rule_oa_approvals",
		SubtypeID:         "leave",
		Enabled:           true,
		ReasoningTier:     "flagship",
		AutonomyMode:      "auto_high_confidence",
		AutoMinConfidence: 1.50, // clamps to 0.99
	})
	if err != nil {
		t.Fatalf("UpsertToolMount specific: %v", err)
	}
	if mSpecific.ConnectorName != "网页哨兵" || mSpecific.ResourceName != "OA待审批监控" || mSpecific.SubtypeName != "请假单" || mSpecific.AutoMinConfidence != 0.99 {
		t.Fatalf("expected connector enrichment and 0.99 clamp, got %+v", mSpecific)
	}

	// Specific mount wins over wildcard inside realm_work for (rule_oa_approvals, leave)
	matched := repo.MatchToolMounts(ctx, "web_sentinel", "rule_oa_approvals", "OA待审批监控", "leave")
	if len(matched) != 1 || matched[0].ID != mSpecific.ID {
		t.Fatalf("expected specific mount to win in realm_work, got %+v", matched)
	}
	// Wildcard catches other subtypes in realm_work
	matchedOther := repo.MatchToolMounts(ctx, "web_sentinel", "rule_oa_approvals", "OA待审批监控", "procurement")
	if len(matchedOther) != 1 || matchedOther[0].ID != mWild.ID {
		t.Fatalf("expected wildcard mount for unmatched subtype, got %+v", matchedOther)
	}
	// Case-insensitive resource_name matching when resource_id is absent
	mByName, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:      "realm_invest",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_price",
		ResourceName: "显卡价格监控",
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("UpsertToolMount invest: %v", err)
	}
	matchedBothRealms := repo.MatchToolMounts(ctx, "web_sentinel", "", "显卡价格监控", "")
	if len(matchedBothRealms) != 2 {
		t.Fatalf("expected both realm_work(*) and realm_invest(name) matched, got %+v", matchedBothRealms)
	}
	_ = mByName

	// Legacy migration fallback from historical oa_sentinel PreFlightPack when web_sentinel connector isn't registered
	_, repo2, _ := openTestV3Repo(t, now)
	if _, _, err := repo2.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", Source: "oa_sentinel", Title: "历史 OA 工单", Summary: "历史记录",
	}); err != nil {
		t.Fatalf("seed historical oa pack: %v", err)
	}
	migHist, err := repo2.EnsureDefaultMountsMigrated(ctx)
	if err != nil || len(migHist) != 1 || migHist[0].ConnectorID != "web_sentinel" || migHist[0].ResourceID != "*" {
		t.Fatalf("expected historical oa_sentinel fallback migration, got %+v err=%v", migHist, err)
	}
}

func TestSensoryMountDrivenRoutingZeroHardcodingMultiItemSplitAndAutoReconcile(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	// 1. ZERO mounts configured -> ALL tool events across every subsystem MUST produce ZERO tickets!
	unmountedEvents := []*store.Event{
		{ID: "e1", Type: "web_sentinel.event", Data: map[string]any{"rule_id": "r_oa", "rule_name": "OA待审批监控", "summary": "新增 OA 审批"}},
		{ID: "e2", Type: "gitlab.pipeline.failed", Data: map[string]any{"pipeline_id": "p1", "project_name": "OpsCore", "title": "构建失败"}},
		{ID: "e3", Type: "notification.created", Data: map[string]any{"source": "gitlab", "title": "GitLab CI 构建失败", "message": "error"}},
		{ID: "e4", Type: "notification.created", Data: map[string]any{"source": "todos", "title": "待办提醒", "message": "提交周报"}},
		{ID: "e5", Type: "im.inbound.message", Data: map[string]any{"channel": "wechat", "sender": "张工", "text": "审批帮忙看下"}},
		{ID: "e6", Type: "bastion.approval.created", Data: map[string]any{"approval": map[string]any{"id": "ap1", "session_title": "prod-db", "command": "rm -rf /tmp/x"}}},
		{ID: "e7", Type: "todos.reminder", Data: map[string]any{"id": "td1", "title": "审核合同"}},
		{ID: "e8", Type: "meeting.completed", Data: map[string]any{"id": "m1", "title": "架构评审会"}},
		{ID: "e9", Type: "learning.item.scored", Data: map[string]any{"id": "l1", "title": "Go 1.24 性能分析", "score": 9.2}},
		{ID: "e10", Type: "workspace.watch.event", Data: map[string]any{"id": "w1", "rule_id": "wr1", "relative_path": "docs/spec.md", "event_type": "modified"}},
		{ID: "e11", Type: "session_watch.completed", Data: map[string]any{"watch_id": "sw1", "state": "failed", "child_title": "后台任务"}},
	}
	for _, ev := range unmountedEvents {
		if packs := h.HandleSensoryEventAll(ctx, ev); len(packs) != 0 {
			t.Fatalf("unmounted event %s MUST produce 0 tickets (zero hardcoding), got %+v", ev.Type, packs)
		}
	}

	// 2. Mount web_sentinel rule_oa and test structured multi-item split (3 items -> 3 independent tickets)
	_, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:     "realm_work",
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("mount web_sentinel: %v", err)
	}

	multiEv := &store.Event{
		ID:   "ev_multi_3",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":   "rule_oa",
			"rule_name": "OA待审批",
			"items": []any{
				map[string]any{
					"item_id":       "oa-101",
					"title":         "张三-年假申请 2天",
					"summary":       "12月10日-11日休年假",
					"subtype_id":    "leave",
					"subtype_name":  "请假单",
					"detail_url":    "https://oa.corp/flow/101",
					"detail_fields": map[string]any{"申请人": "张三", "天数": "2天"},
					"detail_body":   "工作已交接李四",
					"actions": []any{
						map[string]any{
							"id":             "approve",
							"label":          "同意",
							"style":          "primary",
							"kind":           "dom_steps",
							"input_selector": "#comment",
							"steps":          []any{map[string]any{"op": "click", "selector": "#btn-approve"}},
						},
						map[string]any{"id": "reject", "label": "退回", "style": "danger", "high_risk": true},
					},
				},
				map[string]any{
					"item_id":       "oa-102",
					"title":         "王五-测试环境扩容申请",
					"summary":       "申请2台8C16G虚机",
					"subtype_id":    "infra",
					"detail_fields": map[string]any{"申请人": "王五"},
					"actions": []any{
						map[string]any{"id": "approve", "label": "同意", "style": "primary"},
					},
				},
				map[string]any{
					"item_id": "oa-103",
					"title":   "李四-差旅报销单",
					"summary": "无锡往返上海高铁票",
				},
			},
		},
	}
	created := h.HandleSensoryEventAll(ctx, multiEv)
	if len(created) != 3 {
		t.Fatalf("expected 3 independent tickets from 3 items, got %d", len(created))
	}
	// Verify item details & auto-appended fallback ignore option
	if created[0].ItemID != "oa-101" || created[0].DetailFields["申请人"] != "张三" || created[0].SourceURL != "https://oa.corp/flow/101" {
		t.Fatalf("unexpected ticket[0] metadata: %+v", created[0])
	}
	if _, hasIgnore := findDecisionOption(created[0].Options, "ignore"); !hasIgnore {
		t.Fatalf("expected fallback ignore option appended to ticket[0], got %+v", created[0].Options)
	}
	if appOpt, ok := findDecisionOption(created[0].Options, "approve"); !ok || appOpt.ExecPayload["kind"] != "dom_steps" || appOpt.ExecPayload["input_selector"] != "#comment" {
		t.Fatalf("expected connector-specific action fields preserved in ExecPayload, got %+v", appOpt)
	}

	// 3. Removed items event -> auto_reconciled WITHOUT recording any DecisionCase!
	removalEv := &store.Event{
		ID:   "ev_remove_1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":             "rule_oa",
			"rule_name":           "OA待审批",
			"removed_item_ids":    []any{"oa-101"},
			"removed_item_titles": []any{"李四-差旅报销单"},
		},
	}
	if spawned := h.HandleSensoryEventAll(ctx, removalEv); len(spawned) != 0 {
		t.Fatalf("pure removal event must not spawn new tickets, got %d", len(spawned))
	}
	reconciledList, _ := repo.ListPreFlightPacks(ctx, "realm_work", "auto_reconciled")
	if len(reconciledList) != 2 {
		t.Fatalf("expected 2 tickets auto_reconciled (oa-101 and oa-103), got %d (%+v)", len(reconciledList), reconciledList)
	}
	pendingList, _ := repo.ListPreFlightPacks(ctx, "realm_work", "pending")
	if len(pendingList) != 1 || pendingList[0].ItemID != "oa-102" {
		t.Fatalf("expected only oa-102 remaining pending, got %+v", pendingList)
	}
	casesAfterReconcile, _ := repo.ListDecisionCases(ctx, "realm_work", "", 50)
	if len(casesAfterReconcile) != 0 {
		t.Fatalf("auto_reconciled tickets must NEVER record DecisionCases, got %d", len(casesAfterReconcile))
	}

	// 4. Legacy diff.added_items split (3 added strings -> 3 independent tickets)
	legacyDiffEv := &store.Event{
		ID:   "ev_diff_3",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":   "rule_oa",
			"rule_name": "OA待审批",
			"diff": map[string]any{
				"added_items": []any{"工单A", "工单B", "工单C"},
			},
		},
	}
	diffTickets := h.HandleSensoryEventAll(ctx, legacyDiffEv)
	if len(diffTickets) != 3 {
		t.Fatalf("expected 3 independent tickets from diff.added_items, got %d", len(diffTickets))
	}

	// 5. Mount bastion_ssh and workspace_watch and verify clean routing
	_, _ = repo.UpsertToolMount(ctx, ToolMount{RealmID: "realm_work", ConnectorID: "bastion_ssh", ResourceID: "*", Enabled: true})
	_, _ = repo.UpsertToolMount(ctx, ToolMount{RealmID: "realm_work", ConnectorID: "workspace_watch", ResourceID: "wr1", Enabled: true})
	bPacks := h.HandleSensoryEventAll(ctx, unmountedEvents[5])
	wPacks := h.HandleSensoryEventAll(ctx, unmountedEvents[9])
	if len(bPacks) != 1 || bPacks[0].ConnectorID != "bastion_ssh" || bPacks[0].ApprovalID != "ap1" {
		t.Fatalf("expected bastion ticket routed cleanly, got %+v", bPacks)
	}
	if len(wPacks) != 1 || wPacks[0].ConnectorID != "workspace_watch" {
		t.Fatalf("expected workspace_watch ticket routed cleanly, got %+v", wPacks)
	}
}

func TestDecisionCasesOverridePriorityAndAgreementStatsThreshold(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	_, repo, _ := openTestV3Repo(t, now)
	ctx := context.Background()

	// Seed 1 override case (older) + 7 agreed cases (newer) in realm_work + 1 override in realm_invest
	_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID:         "realm_work",
		MountID:         "mnt_oa",
		ConnectorID:     "web_sentinel",
		ResourceID:      "rule_oa",
		SubtypeID:       "firewall",
		ItemTitle:       "外网临时端口开放申请",
		UserOptionID:    "reject",
		UserOptionLabel: "退回",
		UserReason:      "任何公网明文端口一律先退回补走内网专线",
		Agreed:          false,
		CreatedAt:       now.Add(-10 * time.Hour).Format(time.RFC3339),
	})
	for i := 0; i < 7; i++ {
		_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID:         "realm_work",
			MountID:         "mnt_oa",
			ConnectorID:     "web_sentinel",
			ResourceID:      "rule_oa",
			SubtypeID:       "firewall",
			ItemTitle:       "常规内网防火墙开通",
			UserOptionID:    "approve",
			UserOptionLabel: "同意",
			Agreed:          true,
			CreatedAt:       now.Add(time.Duration(-9+i) * time.Hour).Format(time.RFC3339),
		})
	}
	_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID:      "realm_invest",
		MountID:      "mnt_inv",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_oa",
		SubtypeID:    "firewall",
		ItemTitle:    "投资域隐私案例",
		UserOptionID: "reject",
		UserReason:   "绝不能泄露到工作域",
		Agreed:       false,
		CreatedAt:    now.Format(time.RFC3339),
	})

	// RetrieveRelevantCases MUST prioritize human override with UserReason first & never leak realm_invest!
	rel := repo.RetrieveRelevantCases(ctx, "realm_work", "web_sentinel", "rule_oa", "firewall", "端口开放申请", 5)
	if len(rel) == 0 || rel[0].Agreed || !strings.Contains(rel[0].UserReason, "明文端口") {
		t.Fatalf("expected human override with UserReason prioritized first, got %+v", rel)
	}
	for _, c := range rel {
		if c.RealmID == "realm_invest" {
			t.Fatalf("cross-realm DecisionCase leaked into realm_work retrieval: %+v", c)
		}
	}

	// Agreement stats: 7/8 agreed (87.5%), streak=7 -> ReadyForAuto=false
	allCases, _ := repo.ListDecisionCases(ctx, "realm_work", "mnt_oa", 50)
	st7 := ComputeAgreementStats(allCases, "mnt_oa", "firewall")
	if st7.Total != 8 || st7.Agreed != 7 || st7.Overridden != 1 || st7.ConsecutiveAgreed != 7 || st7.ReadyForAuto {
		t.Fatalf("expected 7/8 streak=7 ReadyForAuto=false, got %+v", st7)
	}

	// Add 1 more agreed -> 8/9 (88.9% < 90%), streak=8 -> still ReadyForAuto=false!
	_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID: "realm_work", MountID: "mnt_oa", ConnectorID: "web_sentinel", SubtypeID: "firewall",
		ItemTitle: "内网策略 #8", UserOptionID: "approve", Agreed: true,
		CreatedAt: now.Add(-1 * time.Hour).Format(time.RFC3339),
	})
	allCases, _ = repo.ListDecisionCases(ctx, "realm_work", "mnt_oa", 50)
	st8 := ComputeAgreementStats(allCases, "mnt_oa", "firewall")
	if st8.ConsecutiveAgreed != 8 || st8.ReadyForAuto {
		t.Fatalf("expected 8/9 (88.9%%) ReadyForAuto=false, got %+v", st8)
	}

	// Add 9th consecutive agreed -> 9/10 (90.0%), streak=9 -> ReadyForAuto=true!
	_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID: "realm_work", MountID: "mnt_oa", ConnectorID: "web_sentinel", SubtypeID: "firewall",
		ItemTitle: "内网策略 #9", UserOptionID: "approve", Agreed: true,
		CreatedAt: now.Format(time.RFC3339),
	})
	allCases, _ = repo.ListDecisionCases(ctx, "realm_work", "mnt_oa", 50)
	st9 := ComputeAgreementStats(allCases, "mnt_oa", "firewall")
	if st9.Total != 10 || st9.ConsecutiveAgreed != 9 || st9.AgreementRate < 0.90 || !st9.ReadyForAuto {
		t.Fatalf("expected 9/10 (90%%) streak=9 ReadyForAuto=true, got %+v", st9)
	}
}

func TestTwoTierReasoningAndGuardedAutoExecutionGuardrails(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	st, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	_, _ = repo.UpsertPrinciple(ctx, Principle{
		RealmID:    "realm_work",
		Category:   "redline",
		Title:      "核心数据严禁外发",
		Statement:  "禁止未脱敏核心数据外发",
		Confidence: 0.96,
		Active:     true,
	})

	conn := &mockToolConnector{
		id: "web_sentinel",
		info: ConnectorInfo{
			ID:        "web_sentinel",
			Name:      "网页哨兵",
			Available: true,
		},
		execResult: ActionExecutionResult{
			OK:            true,
			Detail:        "已在 OA 页面点击同意",
			ScreenshotURL: "/api/v1/attachments/shot_auto_1",
		},
	}
	h.RegisterConnector(conn)

	// Mount with auto_high_confidence, min_confidence=0.90, fast tier with escalation OFF for clean guardrail tests
	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:            "realm_work",
		ConnectorID:        "web_sentinel",
		ResourceID:         "rule_oa",
		Enabled:            true,
		ReasoningTier:      "fast",
		EscalateToFlagship: false,
		AutonomyMode:       "auto_high_confidence",
		AutoMinConfidence:  0.90,
	})
	if err != nil {
		t.Fatalf("UpsertToolMount: %v", err)
	}

	var nextAnswers map[string]any
	var lastState map[string]any
	var lastQuestions map[string]any
	configureSafeDecisionModelForTest(t, st, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			State     map[string]any `json:"state"`
			Questions map[string]any `json:"questions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		lastState = body.State
		lastQuestions = body.Questions
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": nextAnswers})
	})

	opts := []DecisionOptionSpec{
		{ID: "approve", Label: "同意", Style: "primary", DefaultInput: "同意"},
		{ID: "reject", Label: "退回", Style: "danger", HighRisk: true, DefaultInput: "请补充材料"},
		{ID: "ignore", Label: "忽略", Style: "ghost", NoExternalExec: true},
	}

	// Guardrail 4: Brand-new unseen subtype ("leave" has 0 cases) -> MUST NOT auto-execute even at 0.96 conf!
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "out_of_scope", "confidence": 0.96},
		"recommended_option": map[string]any{"choice": "approve", "confidence": 0.96},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.99},
	}
	pUnseen, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		SubtypeID:   "leave",
		ItemID:      "oa-u1",
		Title:       "首次请假单",
		Summary:     "年假1天",
		Options:     opts,
	})
	if err != nil {
		t.Fatalf("create unseen ticket: %v", err)
	}
	if pUnseen.Status != "pending" || pUnseen.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("Guardrail 4 failed: unseen subtype must stay pending without auto-exec, got status=%s auto=%v calls=%d", pUnseen.Status, pUnseen.AutoExecuted, conn.callCount())
	}
	if _, hasDynQ := lastQuestions["recommended_option"]; !hasDynQ {
		t.Fatalf("expected dynamic recommended_option question sent to decision model, got %+v", lastQuestions)
	}

	// Seed defaultAutoReadyMinStreak (8) human-reviewed agreed cases for subtype "leave" so ReadyForAuto passes.
	for i := 0; i < defaultAutoReadyMinStreak; i++ {
		_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", ResourceID: "rule_oa", SubtypeID: "leave",
			ItemTitle: fmt.Sprintf("历史请假单 #%d", i+1), UserOptionID: "approve", UserOptionLabel: "同意", UserReason: "合规年假直接批", Agreed: true,
		})
	}

	// Guardrail 1: HighRisk option ("reject") -> MUST NOT auto-execute!
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "owned", "confidence": 0.97},
		"recommended_option": map[string]any{"choice": "reject", "confidence": 0.97},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.95},
	}
	pHighRisk, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", ResourceID: "rule_oa", SubtypeID: "leave",
		ItemID: "oa-hr1", Title: "高风险退回测试", Summary: "测试高风险护栏", Options: opts,
	})
	if err != nil || pHighRisk.Status != "pending" || pHighRisk.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("Guardrail 1 failed: high_risk option must stay pending, got status=%s auto=%v calls=%d err=%v", pHighRisk.Status, pHighRisk.AutoExecuted, conn.callCount(), err)
	}
	// Verify recent_cases was injected into decision model state
	if rc, ok := lastState["recent_cases"].([]any); !ok || len(rc) == 0 {
		t.Fatalf("expected recent_cases injected into decision model state, got %+v", lastState["recent_cases"])
	}

	// Guardrail 2: Low confidence (0.85 < 0.90) -> MUST NOT auto-execute!
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "out_of_scope", "confidence": 0.85},
		"recommended_option": map[string]any{"choice": "approve", "confidence": 0.85},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.95},
	}
	pLowConf, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", ResourceID: "rule_oa", SubtypeID: "leave",
		ItemID: "oa-lc1", Title: "低置信度测试", Summary: "测试置信度护栏", Options: opts,
	})
	if err != nil || pLowConf.Status != "pending" || pLowConf.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("Guardrail 2 failed: confidence < 0.90 must stay pending, got status=%s conf=%.2f calls=%d", pLowConf.Status, pLowConf.Confidence, conn.callCount())
	}

	// Guardrail 3: Triggered redline -> MUST NOT auto-execute!
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "owned", "confidence": 0.96},
		"recommended_option": map[string]any{"choice": "approve", "confidence": 0.96},
		"triggered_redline":  map[string]any{"choice": "redline_0", "confidence": 0.95},
	}
	pRedline, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", ResourceID: "rule_oa", SubtypeID: "leave",
		ItemID: "oa-rl1", Title: "红线触发测试", Summary: "测试红线护栏", Options: opts,
	})
	if err != nil || pRedline.Status != "pending" || pRedline.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("Guardrail 3 failed: redline hit must stay pending, got status=%s redlines=%v calls=%d", pRedline.Status, pRedline.TriggeredRedlines, conn.callCount())
	}

	// ALL 4 guardrails pass -> AUTO-EXECUTES cleanly with screenshot receipt!
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "out_of_scope", "confidence": 0.95},
		"recommended_option": map[string]any{"choice": "approve", "confidence": 0.95},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.99},
	}
	pAuto, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", ResourceID: "rule_oa", SubtypeID: "leave",
		ItemID: "oa-ok1", Title: "合规请假单自动批", Summary: "正常年假", Options: opts,
	})
	if err != nil {
		t.Fatalf("create auto-exec ticket: %v", err)
	}
	if pAuto.Status != "resolved" || !pAuto.AutoExecuted || pAuto.ExecutionStatus != "succeeded" || pAuto.ExecutionScreenshotURL != "/api/v1/attachments/shot_auto_1" || conn.callCount() != 1 {
		t.Fatalf("expected guarded auto-execution to succeed, got pack=%+v calls=%d", pAuto, conn.callCount())
	}

	// Two-Tier Escalation test: mount with fast + EscalateToFlagship=true escalates on low confidence (<0.78)
	flagshipCalls := 0
	h.SetFlagshipEvaluator(func(_ context.Context, req FlagshipEvalRequest) (FlagshipEvalResult, error) {
		flagshipCalls++
		return FlagshipEvalResult{
			RecommendedOptionID: "approve",
			Recommendation:      "旗舰复核通过：风险可控",
			DraftInput:          "旗舰复核同意",
			Confidence:          0.91,
			ScopeRelevance:      "related",
			Model:               "flagship-test",
		}, nil
	})
	mountEsc, _ := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:            "realm_work",
		ConnectorID:        "web_sentinel",
		ResourceID:         "rule_esc",
		Enabled:            true,
		ReasoningTier:      "fast",
		EscalateToFlagship: true,
		AutonomyMode:       "manual",
	})
	nextAnswers = map[string]any{
		"scope_relevance":    map[string]any{"choice": "related", "confidence": 0.62},
		"recommended_option": map[string]any{"choice": "approve", "confidence": 0.62},
		"triggered_redline":  map[string]any{"choice": "none", "confidence": 0.90},
	}
	pEsc, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID: "realm_work", MountID: mountEsc.ID, ConnectorID: "web_sentinel", ResourceID: "rule_esc", SubtypeID: "contract",
		ItemID: "oa-esc1", Title: "复杂合同会签", Summary: "低置信度且未见子类型", Options: opts,
	})
	if err != nil || flagshipCalls != 1 || pEsc.ReasoningTier != "escalated" || pEsc.EvaluationMode != "flagship" {
		t.Fatalf("expected fast->flagship escalation, got err=%v calls=%d tier=%s mode=%s", err, flagshipCalls, pEsc.ReasoningTier, pEsc.EvaluationMode)
	}
}

func TestActionExecutionFailureSafeHandlingRetryAndHTTPAPIs(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)
	ctx := context.Background()

	conn := &mockToolConnector{
		id: "web_sentinel",
		info: ConnectorInfo{
			ID:        "web_sentinel",
			Name:      "网页哨兵",
			Available: true,
		},
		execResult: ActionExecutionResult{
			OK:        false,
			Error:     "OA 登录态已失效，请在浏览器重新登录",
			ErrorCode: "auth_expired",
		},
	}
	h.RegisterConnector(conn)

	// Create mount via HTTP POST /api/v1/noosphere/mounts
	mountBody := `{"realm_id":"realm_work","connector_id":"web_sentinel","resource_id":"rule_oa","resource_name":"OA待审批"}`
	req := httptest.NewRequest(http.MethodPost, BasePath+"/mounts", strings.NewReader(mountBody))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /mounts failed: %d %s", rec.Code, rec.Body.String())
	}
	var mountResp struct {
		OK    bool      `json:"ok"`
		Mount ToolMount `json:"mount"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &mountResp); err != nil || !mountResp.OK || !mountResp.Mount.Enabled || !mountResp.Mount.EscalateToFlagship {
		t.Fatalf("unexpected POST /mounts response: %s", rec.Body.String())
	}

	// Create a pending ticket with detail fields & summary
	pack, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:      "realm_work",
		MountID:      mountResp.Mount.ID,
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_oa",
		ResourceName: "OA待审批",
		SubtypeID:    "release",
		ItemID:       "oa-fail-1",
		Title:        "数管系统版本发布审批",
		Summary:      "版本 v2.4.0 已完成全量安全漏扫与回归测试，申请今晚 22:00 发布",
		DetailFields: map[string]string{"系统": "数管系统", "申请人": "包桢"},
		Options: []DecisionOptionSpec{
			{ID: "approve", Label: "同意发布", Style: "primary", SupportsInput: true, DefaultInput: "同意"},
			{ID: "reject", Label: "退回", Style: "danger", HighRisk: true, RequiresInput: true},
		},
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack: err=%v created=%v", err, created)
	}

	// 1. Act via HTTP when connector fails -> HTTP 200, execution_ok=false, status stays "pending", ZERO DecisionCase & ZERO Chronicle memory!
	actBody, _ := json.Marshal(PreFlightActionRequest{
		OptionID:   "approve",
		UserInput:  "同意今晚窗口发布",
		UserReason: "已完成漏扫和回归验证，符合发布规范",
	})
	actReq := httptest.NewRequest(http.MethodPost, BasePath+"/preflight/"+pack.ID+"/act", bytes.NewReader(actBody))
	actRec := httptest.NewRecorder()
	h.ServeHTTP(actRec, actReq)
	if actRec.Code != http.StatusOK {
		t.Fatalf("POST /preflight/{id}/act should not return 500 on tool failure, got %d %s", actRec.Code, actRec.Body.String())
	}
	var actResp struct {
		OK          bool          `json:"ok"`
		ExecutionOK bool          `json:"execution_ok"`
		Pack        PreFlightPack `json:"pack"`
	}
	if err := json.Unmarshal(actRec.Body.Bytes(), &actResp); err != nil {
		t.Fatalf("decode act response: %v", err)
	}
	if !actResp.OK || actResp.ExecutionOK {
		t.Fatalf("expected ok=true execution_ok=false on connector failure, got %+v", actResp)
	}
	if actResp.Pack.Status != "pending" || actResp.Pack.ExecutionStatus != "failed" || actResp.Pack.ExecutionErrorCode != "auth_expired" {
		t.Fatalf("expected ticket preserved as pending with failed execution metadata, got %+v", actResp.Pack)
	}
	casesAfterFail, _ := repo.ListDecisionCases(ctx, "realm_work", "", 50)
	if len(casesAfterFail) != 0 {
		t.Fatalf("failed execution must NOT record DecisionCase, got %d", len(casesAfterFail))
	}
	memsAfterFail, _ := repo.ListMemories(ctx, "realm_work", 20)
	if len(memsAfterFail) != 0 {
		t.Fatalf("failed execution must NOT record Chronicle memory, got %d", len(memsAfterFail))
	}

	// 2. Connector recovers -> retry_only=true succeeds, resolves ticket, records DecisionCase & Chronicle memory with Summary + UserReason!
	conn.mu.Lock()
	conn.execResult = ActionExecutionResult{
		OK:            true,
		Detail:        "已提交 OA 审批意见",
		ScreenshotURL: "/api/v1/attachments/receipt_ok",
	}
	conn.mu.Unlock()

	retryReq := httptest.NewRequest(http.MethodPost, BasePath+"/preflight/"+pack.ID+"/act", strings.NewReader(`{"retry_only":true}`))
	retryRec := httptest.NewRecorder()
	h.ServeHTTP(retryRec, retryReq)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("retry act status=%d body=%s", retryRec.Code, retryRec.Body.String())
	}
	var retryResp struct {
		OK          bool          `json:"ok"`
		ExecutionOK bool          `json:"execution_ok"`
		Pack        PreFlightPack `json:"pack"`
	}
	_ = json.Unmarshal(retryRec.Body.Bytes(), &retryResp)
	if !retryResp.ExecutionOK || retryResp.Pack.Status != "approved" || retryResp.Pack.ExecutionStatus != "succeeded" || retryResp.Pack.ExecutionScreenshotURL != "/api/v1/attachments/receipt_ok" {
		t.Fatalf("unexpected retry success response: %+v", retryResp)
	}
	if conn.lastCall().UserInput != "同意今晚窗口发布" {
		t.Fatalf("expected retry to reuse stored user_input, got %q", conn.lastCall().UserInput)
	}

	// Verify DecisionCase recorded with full ItemSummary, DetailFields, UserReason
	casesAfterOK, _ := repo.ListDecisionCases(ctx, "realm_work", mountResp.Mount.ID, 50)
	if len(casesAfterOK) != 1 || !strings.Contains(casesAfterOK[0].ItemSummary, "v2.4.0") || casesAfterOK[0].DetailFields["申请人"] != "包桢" || !strings.Contains(casesAfterOK[0].UserReason, "漏扫") {
		t.Fatalf("unexpected recorded DecisionCase: %+v", casesAfterOK)
	}

	// Verify L3 Chronicle memory includes BOTH Summary and UserReason (fixes legacy memory bug!)
	memsAfterOK, _ := repo.ListMemories(ctx, "realm_work", 20)
	if len(memsAfterOK) != 1 || !strings.Contains(memsAfterOK[0].Content, "v2.4.0") || !strings.Contains(memsAfterOK[0].Content, "已完成漏扫") {
		t.Fatalf("expected Chronicle memory to retain ticket Summary and UserReason, got %+v", memsAfterOK)
	}

	// 3. Verify GET /connectors, GET /mounts, GET /decision-cases, GET /preflight?status=all, GET /overview, and nightly prompt
	for _, path := range []string{
		BasePath + "/connectors",
		BasePath + "/mounts?realm=work",
		BasePath + "/decision-cases?realm=work&limit=10",
		BasePath + "/preflight?realm=work&status=all&limit=40",
		BasePath + "/overview?realm_id=realm_work",
	} {
		gReq := httptest.NewRequest(http.MethodGet, path, nil)
		gRec := httptest.NewRecorder()
		h.ServeHTTP(gRec, gReq)
		if gRec.Code != http.StatusOK {
			t.Fatalf("GET %s failed: %d %s", path, gRec.Code, gRec.Body.String())
		}
		if strings.Contains(path, "/overview") {
			body := gRec.Body.String()
			for _, field := range []string{`"mounts"`, `"connectors_count":1`, `"preflight_packs"`, `"oa-fail-1"`} {
				if !strings.Contains(body, field) {
					t.Fatalf("GET /overview missing %s in body: %s", field, body)
				}
			}
		}
	}

	// Nightly prompt includes mind cases list instruction
	prompt := BuildRealmNightlyPrompt(Realm{ID: "realm_work", Slug: "work", Name: "工作"})
	if !strings.Contains(prompt, "aoa mind cases list --realm realm_work") {
		t.Fatalf("expected nightly prompt to instruct reviewing decision cases, got:\n%s", prompt)
	}
}

type fakeRefreshableConnector struct {
	id        string
	refreshFn func(ctx context.Context, req DetailRefreshRequest) (DetailRefreshResult, error)
}

func (f *fakeRefreshableConnector) ID() string { return f.id }
func (f *fakeRefreshableConnector) Info(ctx context.Context) ConnectorInfo {
	return ConnectorInfo{ID: f.id, Name: "网页哨兵", Available: true}
}
func (f *fakeRefreshableConnector) ExecuteAction(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error) {
	return ActionExecutionResult{OK: true}, nil
}
func (f *fakeRefreshableConnector) RefreshDetail(ctx context.Context, req DetailRefreshRequest) (DetailRefreshResult, error) {
	return f.refreshFn(ctx, req)
}

type fakeNooPublisher struct {
	mu     sync.Mutex
	events []string
}

func (p *fakeNooPublisher) Publish(_ context.Context, typ string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if kind, _ := data["kind"].(string); kind != "" {
		p.events = append(p.events, typ+":"+kind)
	} else {
		p.events = append(p.events, typ)
	}
	return nil
}

func (p *fakeNooPublisher) count(tag string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.events {
		if e == tag {
			n++
		}
	}
	return n
}

func TestPendingPackDetailRefreshInPlaceAndLiveReevaluate(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)

	var refreshedResult DetailRefreshResult
	conn := &fakeRefreshableConnector{
		id: "web_sentinel",
		refreshFn: func(ctx context.Context, req DetailRefreshRequest) (DetailRefreshResult, error) {
			return refreshedResult, nil
		},
	}
	repo.RegisterConnector(conn)

	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:      "realm_work",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_oa_todo",
		ResourceName: "待审批接口监听",
		Enabled:      true,
		AutonomyMode: "recommend_only",
	})
	if err != nil {
		t.Fatalf("UpsertToolMount failed: %v", err)
	}

	pub := &fakeNooPublisher{}
	h.publisher = pub

	// 1. Initial sensory event creates 1 pending Decision Ticket
	created := h.HandleSensoryEventAll(ctx, &store.Event{
		ID:   "ev_1",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":   "rule_oa_todo",
			"rule_name": "待审批接口监听",
			"items": []map[string]any{
				{
					"item_id":      "wsi_oa_99",
					"title":        "系统（网络）变更-公令辉",
					"detail_url":   "http://oa.local/detail/99",
					"subtype_id":   "sub_change",
					"subtype_name": "OA-系统变更",
					"detail_fields": map[string]string{
						"发起人":  "公令辉",
						"流转意见": "公令辉 · [开始 / 提交]",
					},
					"detail_body": "初始正文",
				},
			},
		},
	})
	if len(created) != 1 {
		t.Fatalf("expected 1 created pack, got %d", len(created))
	}
	packID := created[0].ID

	// 2. Periodic detail_refresh event updates existing pending pack IN PLACE (no duplicate!)
	updatedLog := "公令辉 · [开始 / 提交]\n杨阳 · [运维管理人员评估 / 同意]"
	notifiedBefore := pub.count("noosphere.changed:preflight")
	refreshed := h.HandleSensoryEventAll(ctx, &store.Event{
		ID:   "ev_2",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":        "rule_oa_todo",
			"rule_name":      "待审批接口监听",
			"detail_refresh": true,
			"items": []map[string]any{
				{
					"item_id":      "wsi_oa_99",
					"title":        "系统（网络）变更-公令辉",
					"detail_url":   "http://oa.local/detail/99",
					"subtype_id":   "sub_change",
					"subtype_name": "OA-系统变更",
					"detail_fields": map[string]string{
						"流转意见": updatedLog,
					},
					"detail_body": "更新后正文",
				},
			},
		},
	})
	if len(refreshed) != 1 || refreshed[0].ID != packID {
		t.Fatalf("expected in-place update of %s, got %+v", packID, refreshed)
	}
	if pub.count("noosphere.changed:preflight") <= notifiedBefore {
		t.Fatalf("expected preflight SSE notification on detail refresh")
	}
	allPacks, _ := repo.ListPreFlightPacks(ctx, "realm_work", "all")
	if len(allPacks) != 1 {
		t.Fatalf("expected still 1 pack (no duplicate), got %d", len(allPacks))
	}
	if allPacks[0].DetailFields["发起人"] != "公令辉" {
		t.Fatalf("expected original 发起人 preserved, got %+v", allPacks[0].DetailFields)
	}
	if allPacks[0].DetailFields["流转意见"] != updatedLog {
		t.Fatalf("expected multiline 流转意见 updated, got %q", allPacks[0].DetailFields["流转意见"])
	}
	if allPacks[0].DetailRefreshedAt == "" {
		t.Fatalf("expected DetailRefreshedAt to be populated")
	}

	// 3. On-demand ReevaluatePreFlightPack with RefreshDetail=true calls DetailRefresher
	liveLog := updatedLog + "\n华铭 · [运维管理人员评估 / 同意]"
	refreshedResult = DetailRefreshResult{
		OK:           true,
		DetailURL:    "http://oa.local/detail/99?fresh=1",
		DetailFields: map[string]string{"流转意见": liveLog},
		DetailBody:   "实时重抓正文",
		RefreshedAt:  "2026-12-10T10:20:00Z",
	}
	reevalOK, err := repo.ReevaluatePreFlightPack(ctx, packID, ReevaluatePreFlightRequest{
		Mode:          "local",
		RefreshDetail: true,
	})
	if err != nil {
		t.Fatalf("ReevaluatePreFlightPack refresh ok failed: %v", err)
	}
	if reevalOK.DetailFields["流转意见"] != liveLog || reevalOK.DetailRefreshedAt != "2026-12-10T10:20:00Z" || reevalOK.DetailRefreshNote != "" {
		t.Fatalf("unexpected live-refreshed pack: %+v", reevalOK)
	}

	// 4. When extension is offline during RefreshDetail=true, fail-open preserves fields and sets DetailRefreshNote
	refreshedResult = DetailRefreshResult{
		OK:        false,
		ErrorCode: "extension_offline",
		Error:     "Chrome 网页哨兵扩展当前离线",
	}
	reevalOffline, err := repo.ReevaluatePreFlightPack(ctx, packID, ReevaluatePreFlightRequest{
		Mode:          "local",
		RefreshDetail: true,
	})
	if err != nil {
		t.Fatalf("ReevaluatePreFlightPack offline failed: %v", err)
	}
	if reevalOffline.DetailFields["流转意见"] != liveLog {
		t.Fatalf("expected cached fields preserved on offline refresh, got %+v", reevalOffline.DetailFields)
	}
	if !strings.Contains(reevalOffline.DetailRefreshNote, "离线") {
		t.Fatalf("expected DetailRefreshNote to explain offline status, got %q", reevalOffline.DetailRefreshNote)
	}

	// 5. Periodic detail_refresh with empty detail_url and severely truncated body must NOT overwrite
	// existing real detail SourceURL or rich DetailBody
	richBody := strings.Repeat("这是完整的泛微表单与流转意见正文内容，长度超过两百字。", 14)
	if _, ok, err := repo.RefreshPendingPreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:       "realm_work",
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa_todo",
		ItemID:        "wsi_oa_99",
		DetailBody:    richBody,
		DetailRefresh: true,
	}); err != nil || !ok {
		t.Fatalf("failed to seed rich body: ok=%v err=%v", ok, err)
	}
	partialSignals := extractWebSentinelSignals("ev_partial", map[string]any{
		"rule_id":        "rule_oa_todo",
		"rule_name":      "待审批接口监听",
		"page_url":       "http://oa.local/portal",
		"detail_refresh": true,
		"items": []any{
			map[string]any{
				"item_id":       "wsi_oa_99",
				"title":         "系统（网络）变更-公令辉",
				"detail_url":    "",
				"detail_fields": map[string]any{"发起人": "公令辉"},
				"detail_body":   "残缺正文",
			},
		},
	})
	if len(partialSignals) != 1 || partialSignals[0].SourceURL != "" {
		t.Fatalf("expected detail_refresh with empty detail_url not to fall back to portal page_url, got %+v", partialSignals)
	}
	afterPartial, _, err := repo.RefreshPendingPreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:       "realm_work",
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa_todo",
		ItemID:        "wsi_oa_99",
		SourceURL:     partialSignals[0].SourceURL,
		DetailFields:  partialSignals[0].DetailFields,
		DetailBody:    partialSignals[0].DetailBody,
		DetailRefresh: true,
	})
	if err != nil {
		t.Fatalf("RefreshPendingPreFlightPack partial failed: %v", err)
	}
	if afterPartial.SourceURL != "http://oa.local/detail/99?fresh=1" {
		t.Fatalf("expected real detail SourceURL preserved, got %q", afterPartial.SourceURL)
	}
	if afterPartial.DetailBody != richBody {
		t.Fatalf("expected rich DetailBody preserved against truncated partial render, got len=%d", len([]rune(afterPartial.DetailBody)))
	}
	_ = mount
}

func TestExtractMeetingSignalIgnoresDraftsAndIsolatesPrecedents(t *testing.T) {
	// 1. Empty shell meeting (just started recording, only title + ID) MUST return nil
	if sig := extractMeetingSignal("ev1", "meeting.completed", map[string]any{
		"meeting_id": "mtg_empty",
		"title":      "会议纪要 2026-12-10",
		"action":     "completed",
	}); sig != nil {
		t.Fatalf("expected empty meeting stub to be ignored, got %+v", sig)
	}

	// 2. Explicit draft/recording status MUST return nil even with partial summary
	if sig := extractMeetingSignal("ev2", "meeting.completed", map[string]any{
		"meeting_id": "mtg_live",
		"title":      "进行中的会议",
		"summary":    "增量片段",
		"status":     "recording",
	}); sig != nil {
		t.Fatalf("expected recording meeting to be ignored, got %+v", sig)
	}

	// 3. Finalized meeting with full summary/decisions/action items yields rich DetailFields + DetailBody
	sig := extractMeetingSignal("ev3", "meeting.completed", map[string]any{
		"meeting_id":           "mtg_done",
		"title":                "数管对接会",
		"summary":              "确定子企业工作单统一走治理审批",
		"meeting_date":         "2026-12-10",
		"duration_seconds":     1800,
		"participants":         "马总、张辉",
		"decisions":            "谁派单谁买单",
		"action_items_summary": "输出接口规范（负责人：张辉）",
		"action_items_count":   1,
	})
	if sig == nil {
		t.Fatalf("expected finalized meeting signal to be extracted")
	}
	if sig.DetailFields["参会人"] != "马总、张辉" || sig.DetailFields["行动项"] != "1 项" || !strings.Contains(sig.DetailBody, "谁派单谁买单") {
		t.Fatalf("expected rich meeting fields and body, got fields=%+v body=%q", sig.DetailFields, sig.DetailBody)
	}

	// 4. Cross-connector precedent isolation: OA approval cases MUST NOT leak into meetings
	now := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	_, repo, _ := openTestV3Repo(t, now)
	ctx := context.Background()
	_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID:         "realm_work",
		ConnectorID:     "oa_sentinel",
		ResourceID:      "rule_oa",
		ItemTitle:       "系统（网络）变更-2026-12-10",
		UserOptionID:    "approve",
		UserOptionLabel: "同意",
		Agreed:          true,
	})
	rel := repo.RetrieveRelevantCases(ctx, "realm_work", "meetings", "meetings", "", "会议纪要 2026-12-10", 5)
	if len(rel) != 0 {
		t.Fatalf("expected 0 cross-connector OA precedents for meetings, got %+v", rel)
	}
}

func TestLevelTriggeredActiveSnapshotAndItemNotFoundAutoReconcile(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)

	_, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:      "realm_work",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_oa",
		ResourceName: "待审批接口监听",
		Enabled:      true,
		AutonomyMode: "recommend_only",
	})
	if err != nil {
		t.Fatalf("UpsertToolMount failed: %v", err)
	}

	// Seed 2 pending tickets from rule_oa and 1 from another rule (must stay isolated)
	_, _ = repo.UpsertToolMount(ctx, ToolMount{
		RealmID:      "realm_work",
		ConnectorID:  "web_sentinel",
		ResourceID:   "rule_other",
		ResourceName: "其他列表",
		Enabled:      true,
		AutonomyMode: "recommend_only",
	})
	h.HandleSensoryEventAll(ctx, &store.Event{
		ID:   "ev_seed_oa",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":   "rule_oa",
			"rule_name": "待审批接口监听",
			"items": []any{
				map[string]any{"item_id": "wsi_keep", "title": "IT基础设施权限申请-张宗凯"},
				map[string]any{"item_id": "wsi_zombie", "title": "IT基础设施权限申请-季凯伦"},
			},
		},
	})
	h.HandleSensoryEventAll(ctx, &store.Event{
		ID:   "ev_seed_other",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":   "rule_other",
			"rule_name": "其他列表",
			"items": []any{
				map[string]any{"item_id": "wsi_other", "title": "其他待办事项"},
			},
		},
	})

	// 1. Quiet reconcile_only active_snapshot with only wsi_keep -> auto-reconciles wsi_zombie without touching wsi_keep or rule_other
	if spawned := h.HandleSensoryEventAll(ctx, &store.Event{
		ID:   "ev_reconcile_active",
		Type: "web_sentinel.event",
		Data: map[string]any{
			"rule_id":            "rule_oa",
			"rule_name":          "待审批接口监听",
			"reconcile_only":     true,
			"active_snapshot":    true,
			"active_item_ids":    []any{"wsi_keep"},
			"active_item_titles": []any{"IT基础设施权限申请-张宗凯"},
		},
	}); len(spawned) != 0 {
		t.Fatalf("reconcile_only event must not spawn tickets, got %d", len(spawned))
	}

	pending, _ := repo.ListPreFlightPacks(ctx, "realm_work", "pending")
	if len(pending) != 2 {
		t.Fatalf("expected 2 remaining pending tickets (wsi_keep + wsi_other), got %d (%+v)", len(pending), pending)
	}
	reconciled, _ := repo.ListPreFlightPacks(ctx, "realm_work", "auto_reconciled")
	if len(reconciled) != 1 || reconciled[0].ItemID != "wsi_zombie" {
		t.Fatalf("expected wsi_zombie auto_reconciled, got %+v", reconciled)
	}
	if cases, _ := repo.ListDecisionCases(ctx, "realm_work", "", 20); len(cases) != 0 {
		t.Fatalf("auto_reconciled must never record DecisionCase, got %d", len(cases))
	}

	// 2. RefreshDetail returning item_not_found immediately auto-reconciles the remaining pending ticket
	repo.RegisterConnector(&fakeRefreshableConnector{
		id: "web_sentinel",
		refreshFn: func(ctx context.Context, req DetailRefreshRequest) (DetailRefreshResult, error) {
			return DetailRefreshResult{OK: false, ErrorCode: "item_not_found", Error: "源站待办列表中已不存在该条目"}, nil
		},
	})
	var keepPackID string
	for _, p := range pending {
		if p.ItemID == "wsi_keep" {
			keepPackID = p.ID
		}
	}
	updated, err := repo.ReevaluatePreFlightPack(ctx, keepPackID, ReevaluatePreFlightRequest{RefreshDetail: true})
	if err != nil {
		t.Fatalf("ReevaluatePreFlightPack failed: %v", err)
	}
	if updated.Status != "auto_reconciled" {
		t.Fatalf("expected item_not_found refresh to auto_reconciled, got %q", updated.Status)
	}
}

func TestWaitPreconditionDeferTimingDriftAndResetDecisionCases(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 6, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)

	// Seed a mount with auto_high_confidence and a mock connector to verify auto-exec guardrails.
	mockConn := &mockToolConnector{
		id:         "web_sentinel",
		info:       ConnectorInfo{ID: "web_sentinel", Name: "网页哨兵", Available: true},
		execResult: ActionExecutionResult{OK: true, Detail: "executed"},
	}
	repo.RegisterConnector(mockConn)

	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:           "realm_work",
		ConnectorID:       "web_sentinel",
		ResourceID:        "rule_oa",
		Enabled:           true,
		ReasoningTier:     "flagship",
		AutonomyMode:      "auto_high_confidence",
		AutoMinConfidence: 0.80,
	})
	if err != nil {
		t.Fatalf("UpsertToolMount: %v", err)
	}

	// Seed 9 agreed cases so ReadyForAuto starts as true (simulating legacy inflated streak).
	for i := 0; i < 9; i++ {
		_, _ = repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID:          "realm_work",
			MountID:          mount.ID,
			ConnectorID:      "web_sentinel",
			ResourceID:       "rule_oa",
			SubtypeID:        "oa_change",
			ItemTitle:        "历史变更单",
			DetailFields:     map[string]string{"流转意见": "高磊 · [同意]\n包桢 · [提交]"},
			BrainOptionID:    "approve",
			BrainOptionLabel: "同意",
			UserOptionID:     "approve",
			UserOptionLabel:  "同意",
			Agreed:           true,
		})
	}

	// 1. Flagship returning precondition_met=false -> RecommendedAction="wait", MUST NOT auto-execute.
	precondFalse := false
	evalMode := "wait"
	h.SetFlagshipEvaluator(func(_ context.Context, req FlagshipEvalRequest) (FlagshipEvalResult, error) {
		if evalMode == "wait" {
			return FlagshipEvalResult{
				RecommendedAction:   "wait",
				RecommendedOptionID: "approve", // even if model mistakenly populates approve, contract enforces wait
				PreconditionMet:     &precondFalse,
				WaitCondition:       "等待其他小组长在流转意见中同意后再放行",
				Confidence:          0.95,
				ScopeRelevance:      "out_of_scope",
				Recommendation:      "流转意见仅有提交记录，暂缓等待兄弟小组长意见",
				Model:               "flagship-test",
			}, nil
		}
		precondTrue := true
		return FlagshipEvalResult{
			RecommendedAction:      "approve",
			RecommendedOptionID:    "approve",
			RecommendedOptionLabel: "同意",
			PreconditionMet:        &precondTrue,
			Confidence:             0.94,
			ScopeRelevance:         "out_of_scope",
			Recommendation:         "已有兄弟小组长同意，建议顺手放行",
			Model:                  "flagship-test",
		}, nil
	})

	packWait, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		SubtypeID:   "oa_change",
		ItemID:      "oa_wait_1",
		Title:       "系统（网络）变更-商旅平台",
		Summary:     "开通后端访问生产库",
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "包桢 · [开始 / 提交]",
		},
		Options: []DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary"},
			{ID: "reject", Label: "退回", Style: "danger", HighRisk: true},
		},
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack wait: err=%v created=%v", err, created)
	}
	if packWait.Status != "pending" || packWait.RecommendedAction != "wait" || packWait.RecommendedOptionID != "" || mockConn.callCount() != 0 {
		t.Fatalf("precondition_met=false must stay pending wait without auto-exec, got status=%q act=%q opt=%q execCalls=%d",
			packWait.Status, packWait.RecommendedAction, packWait.RecommendedOptionID, mockConn.callCount())
	}
	if packWait.WaitCondition == "" {
		t.Fatalf("expected WaitCondition populated on wait pack")
	}

	// 2. When Brain properly waited initially and later流转意见 updates -> approve, human approving is clean Agreed=true (TimingDrift=false).
	evalMode = "approve"
	refreshedWait, updatedOK, err := repo.RefreshPendingPreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:       "realm_work",
		MountID:       mount.ID,
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa",
		SubtypeID:     "oa_change",
		ItemID:        "oa_wait_1",
		DetailRefresh: true,
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "华铭 · [运维管理人员评估 / 同意]\n包桢 · [开始 / 提交]",
		},
	})
	if err != nil || !updatedOK || refreshedWait.RecommendedAction != "approve" {
		t.Fatalf("expected refreshed wait pack to become approve, err=%v ok=%v act=%q", err, updatedOK, refreshedWait.RecommendedAction)
	}
	actedClean, execOK, err := repo.ActOnTicket(ctx, packWait.ID, PreFlightActionRequest{OptionID: "approve"})
	if err != nil || !execOK {
		t.Fatalf("ActOnTicket approve: err=%v execOK=%v", err, execOK)
	}
	if actedClean.TimingDrift || actedClean.AgreedWithBrain == nil || !*actedClean.AgreedWithBrain {
		t.Fatalf("proper wait->approve transition must be Agreed=true TimingDrift=false, got drift=%v agreed=%v",
			actedClean.TimingDrift, actedClean.AgreedWithBrain)
	}

	// 3. Premature approve + silent wait until DetailFields change -> TimingDrift=true, breaks streak!
	_, _ = repo.UpsertToolMount(ctx, ToolMount{
		ID:            mount.ID,
		RealmID:       "realm_work",
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa",
		Enabled:       true,
		ReasoningTier: "flagship",
		AutonomyMode:  "manual",
	})
	packPremature, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		SubtypeID:   "oa_change",
		ItemID:      "oa_drift_1",
		Title:       "系统（网络）变更-过早推荐测试",
		Summary:     "测试时间错位防洗白",
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "包桢 · [开始 / 提交]",
		},
		Options: []DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary"},
		},
	})
	if err != nil || !created || packPremature.InitialRecommendedAction != "approve" {
		t.Fatalf("expected initial premature approve pack, err=%v init=%q", err, packPremature.InitialRecommendedAction)
	}
	// Detail refreshes later with peer approval; Brain still says approve
	_, _, err = repo.RefreshPendingPreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:       "realm_work",
		MountID:       mount.ID,
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa",
		SubtypeID:     "oa_change",
		ItemID:        "oa_drift_1",
		DetailRefresh: true,
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "高磊 · [同意]\n包桢 · [开始 / 提交]",
		},
	})
	if err != nil {
		t.Fatalf("RefreshPendingPreFlightPack drift: %v", err)
	}
	actedDrift, _, err := repo.ActOnTicket(ctx, packPremature.ID, PreFlightActionRequest{OptionID: "approve"})
	if err != nil {
		t.Fatalf("ActOnTicket drift: %v", err)
	}
	if !actedDrift.TimingDrift || actedDrift.AgreedWithBrain == nil || *actedDrift.AgreedWithBrain {
		t.Fatalf("expected TimingDrift=true and Agreed=false on premature approve + detail change, got drift=%v agreed=%v",
			actedDrift.TimingDrift, actedDrift.AgreedWithBrain)
	}
	allCases, _ := repo.ListDecisionCases(ctx, "realm_work", mount.ID, 50)
	driftStats := ComputeAgreementStats(allCases, mount.ID, "oa_change")
	if driftStats.ConsecutiveAgreed != 0 || driftStats.ReadyForAuto {
		t.Fatalf("TimingDrift must break ConsecutiveAgreed and disable ReadyForAuto, got %+v", driftStats)
	}

	// 4. Explicit owner "defer" / "wait" feedback keeps ticket pending, skips external exec, and records Agreed=false override!
	prevExecCalls := mockConn.callCount()
	packDefer, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		SubtypeID:   "oa_change",
		ItemID:      "oa_defer_1",
		Title:       "系统（网络）变更-手动暂缓测试",
		Summary:     "测试暂缓等待纠偏",
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "包桢 · [开始 / 提交]",
		},
		Options: []DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary"},
		},
	})
	if err != nil {
		t.Fatalf("CreatePreFlightPack defer: %v", err)
	}
	deferred, deferOK, err := repo.ActOnTicket(ctx, packDefer.ID, PreFlightActionRequest{
		Action:     "defer",
		OptionID:   "wait",
		UserReason: "等华铭或高磊先在流转意见里同意",
	})
	if err != nil || !deferOK {
		t.Fatalf("ActOnTicket defer: err=%v ok=%v", err, deferOK)
	}
	if deferred.Status != "pending" || deferred.RecommendedAction != "wait" || deferred.DeferCount != 1 || deferred.UserDeferredAt == "" {
		t.Fatalf("defer must keep pending + mark wait, got status=%q act=%q count=%d at=%q",
			deferred.Status, deferred.RecommendedAction, deferred.DeferCount, deferred.UserDeferredAt)
	}
	if mockConn.callCount() != prevExecCalls {
		t.Fatalf("defer must NOT call external connector, execCalls=%d want=%d", mockConn.callCount(), prevExecCalls)
	}
	latestCases, _ := repo.ListDecisionCases(ctx, "realm_work", mount.ID, 5)
	if len(latestCases) == 0 || latestCases[0].UserOptionID != "wait" || latestCases[0].Agreed {
		t.Fatalf("expected newest DecisionCase to be wait override (Agreed=false), got %+v", latestCases[0])
	}

	// 5. ResetDecisionCases clears all OA cases and refreshes pending pack's AgreementStats to 0.
	removed, err := repo.ResetDecisionCases(ctx, "realm_work", mount.ID, "web_sentinel")
	if err != nil || removed < 10 {
		t.Fatalf("ResetDecisionCases: removed=%d err=%v", removed, err)
	}
	afterResetCases, _ := repo.ListDecisionCases(ctx, "realm_work", mount.ID, 50)
	if len(afterResetCases) != 0 {
		t.Fatalf("expected 0 cases after reset, got %d", len(afterResetCases))
	}
	pendingAfterReset, _ := repo.ListPreFlightPacks(ctx, "realm_work", "pending")
	for _, p := range pendingAfterReset {
		if p.ID == packDefer.ID && (p.AgreementStats == nil || p.AgreementStats.Total != 0 || p.AgreementStats.ReadyForAuto) {
			t.Fatalf("expected pending pack AgreementStats reset to 0, got %+v", p.AgreementStats)
		}
	}
}

func TestFormFieldsSanitizationAutoExecGuardrailAndActForwarding(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)

	conn := &mockToolConnector{
		id: "web_sentinel",
		info: ConnectorInfo{
			ID:        "web_sentinel",
			Name:      "网页哨兵",
			Available: true,
		},
		execResult: ActionExecutionResult{OK: true, Detail: "已选择表单并提交"},
	}
	repo.RegisterConnector(conn)

	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:           "realm_work",
		ConnectorID:       "web_sentinel",
		ResourceID:        "rule_oa_ff",
		ResourceName:      "OA 变更审批",
		Enabled:           true,
		ReasoningTier:     "flagship",
		AutonomyMode:      "auto_high_confidence",
		AutoMinConfidence: 0.90,
	})
	if err != nil {
		t.Fatalf("UpsertToolMount: %v", err)
	}
	// Seed defaultAutoReadyMinStreak (8) historical human-agreed cases so ReadyForAuto guardrail passes.
	for i := 0; i < defaultAutoReadyMinStreak; i++ {
		if _, err := repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID:         "realm_work",
			MountID:         mount.ID,
			ConnectorID:     "web_sentinel",
			SubtypeID:       "oa_change",
			ItemTitle:       fmt.Sprintf("历史变更 #%d", i+1),
			BrainOptionID:   "approve",
			BrainConfidence: 0.95,
			UserOptionID:    "approve",
			Agreed:          true,
		}); err != nil {
			t.Fatalf("seed case %d: %v", i, err)
		}
	}

	formFields := []FormFieldSpec{
		{
			Key:      "影响范围",
			Label:    "影响范围",
			Kind:     "select",
			Selector: "#field16025",
			Options:  []string{"一级", "二级", "三级", "紧急"},
			Required: true,
		},
	}
	opts := []DecisionOptionSpec{
		{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true, DefaultInput: "同意"},
		{ID: "reject", Label: "退回", Style: "danger"},
	}

	// 1. Flagship returns hallucinated dropdown value ("五级") -> SanitizeDraftFormValues strips it ->
	//    required dropdown is missing -> Guardrail MUST block auto execution!
	var nextDraftForm map[string]string
	h.SetFlagshipEvaluator(func(_ context.Context, req FlagshipEvalRequest) (FlagshipEvalResult, error) {
		if len(req.FormFields) != 1 || req.FormFields[0].Key != "影响范围" {
			t.Errorf("expected FormFields passed to flagship evaluator, got %+v", req.FormFields)
		}
		return FlagshipEvalResult{
			RecommendedOptionID: "approve",
			Recommendation:      "常规内网变更，建议放行",
			DraftInput:          "同意",
			DraftFormValues:     nextDraftForm,
			Confidence:          0.95,
			ScopeRelevance:      "owned",
			Model:               "flagship-test",
		}, nil
	})
	nextDraftForm = map[string]string{"影响范围": "五级（不存在）"}
	packBlocked, created, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_ff",
		SubtypeID:   "oa_change",
		ItemID:      "oa_ff_blocked",
		Title:       "必填下拉缺失阻断自动执行测试",
		Summary:     "测试必填下拉护栏",
		FormFields:  formFields,
		Options:     opts,
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack blocked: err=%v created=%v", err, created)
	}
	if packBlocked.Status != "pending" || packBlocked.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("expected required missing dropdown to block auto-exec, got status=%s auto=%v calls=%d", packBlocked.Status, packBlocked.AutoExecuted, conn.callCount())
	}
	if len(packBlocked.DraftFormValues) != 0 {
		t.Fatalf("expected hallucinated draft_form_values to be stripped, got %+v", packBlocked.DraftFormValues)
	}

	// 1b. When an earlier approver already filled DetailFields["影响范围"]="一级",
	//     hydrateFormFieldsFromDetailFields populates CurrentValue so the required field is satisfied.
	hydrated := hydrateFormFieldsFromDetailFields(formFields, map[string]string{"影响范围": "一级"})
	if len(hydrated) != 1 || hydrated[0].CurrentValue != "一级" {
		t.Fatalf("expected CurrentValue hydrated from DetailFields, got %+v", hydrated)
	}
	if hasMissingRequiredFormField(hydrated, nil) {
		t.Fatalf("expected required dropdown already filled on page not to be flagged as missing")
	}

	// 2. Human / Agent chooses 影响范围="三级" -> fails once -> retry_only reuses FormValues and succeeds -> DecisionCase records FormValues!
	conn.execResult = ActionExecutionResult{OK: false, Error: "网络瞬断"}
	failedPack, ok, err := repo.ActOnTicket(ctx, packBlocked.ID, PreFlightActionRequest{
		OptionID:   "approve",
		UserInput:  "同意按三级影响处理",
		FormValues: map[string]string{"影响范围": "三级"},
	})
	if err != nil || ok || failedPack.ExecutionStatus != "failed" || failedPack.FormValues["影响范围"] != "三级" {
		t.Fatalf("expected first attempt failed with stored FormValues, err=%v ok=%v pack=%+v", err, ok, failedPack)
	}
	if conn.lastCall().FormValues["影响范围"] != "三级" || len(conn.lastCall().FormFields) != 1 {
		t.Fatalf("expected connector call to receive FormValues and FormFields, got %+v", conn.lastCall())
	}

	conn.execResult = ActionExecutionResult{OK: true, Detail: "已选择表单并提交"}
	retriedPack, ok, err := repo.ActOnTicket(ctx, packBlocked.ID, PreFlightActionRequest{RetryOnly: true})
	if err != nil || !ok || retriedPack.Status != "approved" || retriedPack.ExecutionStatus != "succeeded" {
		t.Fatalf("expected retry_only to succeed, err=%v ok=%v pack=%+v", err, ok, retriedPack)
	}
	if conn.lastCall().FormValues["影响范围"] != "三级" {
		t.Fatalf("expected retry_only to reuse stored FormValues, got %+v", conn.lastCall().FormValues)
	}
	cases, _ := repo.ListDecisionCases(ctx, "realm_work", mount.ID, 20)
	if len(cases) == 0 || cases[0].FormValues["影响范围"] != "三级" {
		t.Fatalf("expected DecisionCase to persist FormValues, got %+v", cases[0])
	}

	// 3. When Flagship returns a VALID option ("二级") -> auto_high_confidence proceeds and passes FormValues to connector!
	nextDraftForm = map[string]string{"影响范围": "二级"}
	packAuto, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_ff",
		SubtypeID:   "oa_change",
		ItemID:      "oa_ff_auto",
		Title:       "有效预选下拉自动执行测试",
		Summary:     "测试必填下拉自动执行",
		FormFields:  formFields,
		Options:     opts,
	})
	if err != nil {
		t.Fatalf("CreatePreFlightPack auto: %v", err)
	}
	if !packAuto.AutoExecuted || packAuto.Status != "resolved" || packAuto.FormValues["影响范围"] != "二级" {
		t.Fatalf("expected valid DraftFormValues to allow auto-exec, got %+v", packAuto)
	}
	if conn.lastCall().FormValues["影响范围"] != "二级" {
		t.Fatalf("expected auto-exec connector call to receive FormValues=二级, got %+v", conn.lastCall().FormValues)
	}
}

type cancelAwareConnector struct {
	mu          sync.Mutex
	onExecute   func(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error)
	executeCall int
	lastReq     ActionExecutionRequest
}

func (c *cancelAwareConnector) ID() string { return "web_sentinel" }

func (c *cancelAwareConnector) Info(ctx context.Context) ConnectorInfo {
	return ConnectorInfo{ID: "web_sentinel", Name: "网页哨兵", Available: true}
}

func (c *cancelAwareConnector) ExecuteAction(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error) {
	c.mu.Lock()
	c.executeCall++
	c.lastReq = req
	fn := c.onExecute
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return ActionExecutionResult{OK: true}, nil
}

func TestActOnTicketCanceledContextPersistsWithoutSpurious404(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 45, 0, 0, time.UTC)
	_, repo, h := openTestV3Repo(t, now)
	baseCtx := context.Background()

	conn := &cancelAwareConnector{}
	h.RegisterConnector(conn)

	pack, created, err := repo.CreatePreFlightPack(baseCtx, CreatePreFlightRequest{
		RealmID:     "realm_work",
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_cancel",
		SubtypeID:   "oa_change",
		ItemID:      "oa_cancel_1",
		Title:       "系统（网络）变更-信创OA升级",
		Summary:     "客户端中途超时中断回归测试",
		FormFields: []FormFieldSpec{
			{Key: "影响范围", Label: "影响范围", Kind: "select", Options: []string{"一级", "二级", "三级"}, CurrentValue: "三级", Required: true},
		},
		Options: []DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true, DefaultInput: "同意"},
			{ID: "reject", Label: "退回", Style: "danger"},
		},
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack: err=%v created=%v", err, created)
	}

	// Case 1: Client cancels ctx while waiting on external web-sentinel execution.
	// Previously loadAllPreFlightPacks(ctx) failed silently on the canceled ctx and returned spurious ErrNotFound (HTTP 404).
	cancelCtx, cancel := context.WithCancel(baseCtx)
	conn.onExecute = func(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error) {
		cancel()
		<-ctx.Done()
		return ActionExecutionResult{OK: false, ErrorCode: "error", Error: ctx.Err().Error()}, nil
	}

	failedPack, execOK, err := repo.ActOnTicket(cancelCtx, pack.ID, PreFlightActionRequest{
		OptionID:   "approve",
		UserInput:  "同意",
		FormValues: map[string]string{"影响范围": "三级"},
	})
	if err != nil {
		t.Fatalf("ActOnTicket on canceled ctx must not return spurious ErrNotFound/error, got err=%v", err)
	}
	if execOK {
		t.Fatalf("expected execOK=false when execution aborted by canceled ctx")
	}
	if failedPack.Status != "pending" || failedPack.ExecutionStatus != "failed" || failedPack.ExecutionErrorCode != "client_canceled" {
		t.Fatalf("expected persisted client_canceled failure on pending pack, got %+v", failedPack)
	}
	if failedPack.ChosenOptionID != "approve" || failedPack.FormValues["影响范围"] != "三级" {
		t.Fatalf("expected ChosenOptionID & FormValues preserved for retry_only, got %+v", failedPack)
	}

	// Case 2: Subsequent retry_only succeeds even if client disconnects immediately after external execution succeeds.
	cancelAfterSuccessCtx, cancelAfterSuccess := context.WithCancel(baseCtx)
	conn.onExecute = func(ctx context.Context, req ActionExecutionRequest) (ActionExecutionResult, error) {
		cancelAfterSuccess()
		return ActionExecutionResult{OK: true, Detail: "OA 审批已提交"}, nil
	}

	resolvedPack, execOK, err := repo.ActOnTicket(cancelAfterSuccessCtx, pack.ID, PreFlightActionRequest{RetryOnly: true})
	if err != nil {
		t.Fatalf("ActOnTicket retry_only must persist succeeded external action even if ctx canceled right after execution, got err=%v", err)
	}
	if !execOK || resolvedPack.Status != "approved" || resolvedPack.ExecutionStatus != "succeeded" {
		t.Fatalf("expected approved + succeeded pack, got execOK=%v pack=%+v", execOK, resolvedPack)
	}
	conn.mu.Lock()
	retriedFormVal := conn.lastReq.FormValues["影响范围"]
	conn.mu.Unlock()
	if retriedFormVal != "三级" {
		t.Fatalf("expected retry_only to forward preserved FormValues=三级, got %q", retriedFormVal)
	}

	// Verify persisted state on disk reflects resolved status (prevents duplicate OA submission).
	listed, err := repo.ListPreFlightPacks(baseCtx, "realm_work", "approved")
	if err != nil || len(listed) != 1 || listed[0].ID != pack.ID {
		t.Fatalf("expected persisted approved pack in store, err=%v listed=%+v", err, listed)
	}
}
