package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
)

type allowAllAuth struct{}

func (allowAllAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type denyAllAuth struct{}

func (denyAllAuth) AuthorizeBrowser(*http.Request) *auth.Error {
	return &auth.Error{Status: http.StatusUnauthorized, Detail: "Unauthorized"}
}

// NS-12: Verify Noosphere HTTP routes fail-closed when Authorizer is nil or rejects requests.
func TestNoosphereHTTPAuthFailClosed(t *testing.T) {
	st := openTestStore(t)

	// 1. Nil Authorizer MUST return 503 Service Unavailable (never fail-open).
	hNil := NewHandler(Options{Store: st, DataDir: t.TempDir()})
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, BasePath + "/overview", ""},
		{http.MethodGet, BasePath + "/self", ""},
		{http.MethodPost, BasePath + "/capture", `{"realm_id":"realm_work","title":"x","content":"y"}`},
	} {
		rec := httptest.NewRecorder()
		hNil.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s with nil authorizer: got %d (%s), want 503", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 2. Denying Authorizer returns 401 Unauthorized.
	hDeny := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: denyAllAuth{}})
	recDeny := httptest.NewRecorder()
	hDeny.ServeHTTP(recDeny, httptest.NewRequest(http.MethodGet, BasePath+"/overview", nil))
	if recDeny.Code != http.StatusUnauthorized {
		t.Fatalf("GET /overview with deny authorizer: got %d (%s), want 401", recDeny.Code, recDeny.Body.String())
	}

	// 3. Valid Authorizer succeeds with 200 OK.
	hOK := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	recOK := httptest.NewRecorder()
	hOK.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, BasePath+"/overview", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("GET /overview with allow authorizer: got %d (%s), want 200", recOK.Code, recOK.Body.String())
	}
}

// NS-01: Verify selfBrainIsSelfHosted & three-tier trust classification never misclassify
// cloud/external native Agents as self-hosted and enforce strict/high-sensitivity realm isolation.
func TestSelfBrainTrustClassificationAndRealmIsolation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)

	for _, ag := range []map[string]any{
		{"id": "agent-grok", "kind": "grok", "name": "Grok Cloud", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.UTC().Format(time.RFC3339)},
		{"id": "agent-agy", "kind": "antigravity", "name": "Antigravity Cloud", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.UTC().Format(time.RFC3339)},
		{"id": "agent-hermes", "kind": "hermes", "name": "Hermes", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.UTC().Format(time.RFC3339)},
		{"id": "agent-codex", "kind": "codex", "name": "Codex Gateway", "status": "ready", "capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.UTC().Format(time.RFC3339)},
	} {
		if _, err := st.UpsertAgent(ctx, ag); err != nil {
			t.Fatalf("upsert agent: %v", err)
		}
	}

	gov := store.DefaultProjectGovernanceConfig()
	gov.SelfHostedModels = []string{"group/gl-max", "*local-qwen*"}
	gov.AgentMasked = map[string]bool{
		"agent-codex": true,
		"agent-agy":   false,
		"agent-grok":  false,
	}
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatalf("save governance: %v", err)
	}

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}})
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}
	// Add a shared normal realm (no company tag) and a shared company-tagged realm
	if _, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_public", Name: "公开研究", Isolation: "shared", Sensitivity: "normal"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{ID: "realm_corp_shared", Name: "公司共享", Isolation: "shared", Sensitivity: "normal", ProjectTags: []string{"公司"}}); err != nil {
		t.Fatal(err)
	}

	// 1. External cloud native agents (Grok / Antigravity / Hermes with cloud model) are NEVER self-hosted.
	for _, tc := range []struct {
		id, kind, model string
	}{
		{"agent-grok", "grok", "grok-4"},
		{"agent-agy", "antigravity", "gemini-4-neon-xhigh"},
		{"agent-hermes", "hermes", "claude-opus-4-6"},
	} {
		s := selfSession{attention: selfAttention{AgentID: tc.id, AgentKind: tc.kind, AgentModel: tc.model}}
		if got := h.repo.selfBrainTrust(ctx, &s); got != "external" {
			t.Fatalf("%s/%s: expected trust=external, got %q", tc.id, tc.model, got)
		}
		if h.repo.selfBrainIsSelfHosted(ctx, &s) {
			t.Fatalf("%s/%s: cloud native agent MUST NOT be classified as self-hosted", tc.id, tc.model)
		}
		if err := h.repo.selfSources(ctx, &s); err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"realm_work", "realm_life", "realm_invest", "realm_corp_shared"} {
			if s.Sources[forbidden] != "" {
				t.Fatalf("%s/%s: external agent must NOT unlock %s, got sources=%+v", tc.id, tc.model, forbidden, s.Sources)
			}
		}
		if s.Sources["realm_public"] == "" {
			t.Fatalf("%s/%s: expected realm_public shareable, got sources=%+v", tc.id, tc.model, s.Sources)
		}
	}

	// 2. Masked gateway native agent (Codex with cloud model) is masked_gateway (NOT self_hosted):
	//    keeps strict/high realms locked, allows shared+normal realms (including masked company shared realm).
	sMasked := selfSession{attention: selfAttention{AgentID: "agent-codex", AgentKind: "codex", AgentModel: "gpt-5.6"}}
	if got := h.repo.selfBrainTrust(ctx, &sMasked); got != "masked_gateway" || h.repo.selfBrainIsSelfHosted(ctx, &sMasked) {
		t.Fatalf("expected masked_gateway & !selfHosted, got trust=%q selfHosted=%v", got, h.repo.selfBrainIsSelfHosted(ctx, &sMasked))
	}
	if err := h.repo.selfSources(ctx, &sMasked); err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"realm_work", "realm_life", "realm_invest"} {
		if sMasked.Sources[forbidden] != "" {
			t.Fatalf("masked_gateway must NOT unlock strict/high realm %s, got sources=%+v", forbidden, sMasked.Sources)
		}
	}
	if sMasked.Sources["realm_public"] == "" || sMasked.Sources["realm_corp_shared"] == "" {
		t.Fatalf("masked_gateway expected shared normal realms available, got %+v", sMasked.Sources)
	}

	// 3. Self-hosted model on native Agent unlocks all unarchived realms.
	sHosted := selfSession{attention: selfAttention{AgentID: "agent-hermes", AgentKind: "hermes", AgentModel: "group/gl-max"}}
	if got := h.repo.selfBrainTrust(ctx, &sHosted); got != "self_hosted" || !h.repo.selfBrainIsSelfHosted(ctx, &sHosted) {
		t.Fatalf("expected self_hosted, got trust=%q", got)
	}
	if err := h.repo.selfSources(ctx, &sHosted); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"realm_work", "realm_life", "realm_invest", "realm_public"} {
		if sHosted.Sources[expected] == "" {
			t.Fatalf("self-hosted brain should unlock %s, got sources=%+v", expected, sHosted.Sources)
		}
	}

	// 4. HTTP default helper model listed in SelfHostedModels is recognized even when AgentModel override is empty.
	_, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "local",
		DefaultModel:      "vllm/local-qwen-32b",
		Providers: []aiprovider.Provider{{
			ID: "local", Name: "Local", Protocol: "openai", Enabled: true,
			Models: []string{"vllm/local-qwen-32b"}, BaseURL: "http://127.0.0.1:8000/v1",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sHTTP := selfSession{}
	if !h.repo.selfBrainIsSelfHosted(ctx, &sHTTP) {
		t.Fatalf("expected HTTP default model matching *local-qwen* to be self-hosted")
	}
}

// NS-01: Verify buildNativeWorldPulse enforces realm authorization and sensitivity filtering
// across active_projects, recent_sessions, and open_todos.
func TestBuildNativeWorldPulseRespectsRealmAuthAndSensitivity(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	now := time.Date(2026, 12, 26, 11, 0, 0, 0, time.Local)

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "agent-grok", "kind": "grok", "name": "Grok Cloud", "status": "ready",
		"capabilities": map[string]any{}, "control_state": "owned", "updated_at": now.UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }, Authorizer: allowAllAuth{}})
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{
		ID: "realm_open", Name: "开放研究", Isolation: "shared", Sensitivity: "normal",
		ProjectNames: []string{"OpenLab", "SecretLab", "CorpLab"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{
		ID: "realm_unauth", Name: "未授权共享域", Isolation: "shared", Sensitivity: "normal",
		ProjectNames: []string{"OtherLab"},
	}); err != nil {
		t.Fatal(err)
	}

	for _, proj := range []struct{ id, name, ws string }{
		{"p_open", "OpenLab", "/tmp/openlab"},
		{"p_secret", "SecretLab", "/tmp/secretlab"},
		{"p_corp", "CorpLab", "/tmp/corplab"},
		{"p_other", "OtherLab", "/tmp/otherlab"},
	} {
		if _, err := st.UpsertProject(ctx, map[string]any{
			"source_id": "local", "project_id": proj.id, "project_name": proj.name, "workspace": proj.ws,
			"updated_at": now.UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("upsert project %s: %v", proj.id, err)
		}
	}

	gov := store.DefaultProjectGovernanceConfig()
	gov.ProjectSensitivity["project:local\x00p_secret"] = "high"
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, store.PrefProjectTags, map[string][]string{
		"project:local\x00p_corp": {"公司"},
	}, true); err != nil {
		t.Fatal(err)
	}

	for _, sess := range []struct{ id, pid, name, ws, title string }{
		{"s_ok", "p_open", "OpenLab", "/tmp/openlab", "架构草图讨论"},
		{"s_rule", "p_open", "OpenLab", "/tmp/openlab", "生产密码轮换记录"},
		{"s_secret", "p_secret", "SecretLab", "/tmp/secretlab", "高敏客户核心数据"},
		{"s_corp", "p_corp", "CorpLab", "/tmp/corplab", "公司内部财务系统"},
		{"s_other", "p_other", "OtherLab", "/tmp/otherlab", "未授权域会话"},
	} {
		if _, err := st.UpsertSession(ctx, map[string]any{
			"agent_id": "agent-grok", "id": sess.id, "source_id": "local",
			"project_id": sess.pid, "project_name": sess.name, "workspace": sess.ws,
			"title": sess.title, "status": "idle", "updated_at": now.UTC().Format(time.RFC3339),
		}); err != nil {
			t.Fatalf("upsert session %s: %v", sess.id, err)
		}
	}

	if err := st.SetPreference(ctx, "office:todos", []map[string]any{
		{"text": "整理公开实验文档", "status": "open", "project_key": "p_open"},
		{"text": "修改系统密码清单", "status": "open", "project_key": "p_open"},
		{"text": "处理高敏项目告警", "status": "open", "project_key": "p_secret"},
		{"text": "公司内网审批待办", "status": "open", "project_key": "p_corp"},
		{"text": "未授权域待办", "status": "open", "project_key": "p_other"},
		{"text": "未绑定项目的私人待办", "status": "open"},
	}, true); err != nil {
		t.Fatal(err)
	}

	// Case 1: External agent with authorized realm_open ONLY sees OpenLab non-sensitive items.
	s := selfSession{
		Realms:    []string{"realm_open"},
		attention: selfAttention{AgentID: "agent-grok", AgentKind: "grok", AgentModel: "grok-4"},
	}
	pulse := h.repo.buildNativeWorldPulse(ctx, &s)
	rawBytes, _ := json.Marshal(pulse)
	raw := string(rawBytes)
	for _, want := range []string{"OpenLab", "架构草图讨论", "整理公开实验文档"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("expected authorized non-sensitive item %q in pulse, got: %s", want, raw)
		}
	}
	for _, forbidden := range []string{
		"SecretLab", "CorpLab", "OtherLab",
		"生产密码轮换记录", "高敏客户核心数据", "公司内部财务系统", "未授权域会话",
		"修改系统密码清单", "处理高敏项目告警", "公司内网审批待办", "未授权域待办", "未绑定项目的私人待办",
	} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("forbidden/sensitive/unauthorized item %q leaked into world_pulse: %s", forbidden, raw)
		}
	}

	// Case 2: Zero authorized realms -> zero projects, sessions, or todos exposed.
	sZero := selfSession{
		Realms:    []string{},
		attention: selfAttention{AgentID: "agent-grok", AgentKind: "grok", AgentModel: "grok-4"},
	}
	pulseZero := h.repo.buildNativeWorldPulse(ctx, &sZero)
	for _, key := range []string{"active_projects", "recent_sessions", "open_todos"} {
		if _, exists := pulseZero[key]; exists {
			t.Fatalf("zero-realm world_pulse must not contain %s, got: %+v", key, pulseZero)
		}
	}
}

// NS-01: Verify runSelfSleep NEVER falls back to realm_work when s.Realms is empty
// and NEVER touches realms unauthorized for the active brain.
func TestSelfSleepBlocksZeroOrUnauthorizedRealms(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	nightNow := time.Date(2026, 12, 26, 2, 30, 0, 0, time.Local)

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "agent-grok", "kind": "grok", "name": "Grok Cloud", "status": "ready",
		"capabilities": map[string]any{}, "control_state": "owned", "updated_at": nightNow.UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return nightNow }, Authorizer: allowAllAuth{}})
	mem, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work", Kind: "decision",
		Title: "绝密工作域决策", Content: "未授权时绝不可读取或改写。",
	})
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	h.SetSelfNativeAgent(func(_ context.Context, _ SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
		calls.Add(1)
		return SelfNativeTurnResult{SessionID: "bad", Content: `{}`}, nil
	}, nil)

	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatal(err)
	}

	// Case 1: Zero authorized realms (s.Realms == []) with a self-hosted model still MUST NOT touch realm_work!
	gov := store.DefaultProjectGovernanceConfig()
	gov.SelfHostedModels = []string{"group/gl-max"}
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatal(err)
	}
	s, _ := h.repo.loadSelf(ctx)
	s.Realms = []string{}
	s.attention.AgentID = "agent-grok"
	s.attention.AgentModel = "group/gl-max"
	s.attention.Enabled = true
	s.attention.SleepState.WantNow = true
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, nightNow); err != nil {
		t.Fatalf("tickSelf zero realms: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("zero-realm sleep must make 0 LLM calls, got %d", calls.Load())
	}
	after1, _ := h.repo.loadSelf(ctx)
	if !strings.Contains(after1.attention.SleepState.Status, "未授权任何共享域") {
		t.Fatalf("expected skip status for zero realms, got %q", after1.attention.SleepState.Status)
	}

	// Case 2: Authorize realm_work while self-hosted, then downgrade brain to external unmasked model ->
	// s.Realms persists ["realm_work"] but s.Sources["realm_work"] is now empty -> MUST skip without LLM call!
	revRefresh := after1.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "refresh", Revision: &revRefresh, Realms: []string{"realm_work"}}); err != nil {
		t.Fatalf("refresh realm_work while self-hosted: %v", err)
	}
	afterRefresh, _ := h.repo.loadSelf(ctx)
	afterRefresh.attention.AgentModel = "grok-4" // external cloud model
	afterRefresh.attention.SleepState.WantNow = true
	if err := h.repo.saveSelf(ctx, &afterRefresh, false); err != nil {
		t.Fatal(err)
	}
	if err := h.tickSelf(ctx, nightNow); err != nil {
		t.Fatalf("tickSelf unauthorized realm: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("unauthorized-realm sleep must make 0 LLM calls, got %d", calls.Load())
	}
	after2, _ := h.repo.loadSelf(ctx)
	if !strings.Contains(after2.attention.SleepState.Status, "无权访问") {
		t.Fatalf("expected unauthorized status, got %q", after2.attention.SleepState.Status)
	}
	mems, _ := h.repo.ListMemories(ctx, "realm_work", 20)
	if len(mems) != 1 || mems[0].ID != mem.ID || mems[0].Status != "active" {
		t.Fatalf("realm_work memory must remain untouched, got %+v", mems)
	}
}

// NS-03: Verify PreFlight Guardrail 4 enforces human sample size, agreement rate, zero recent overrides,
// and blocks self-reinforcing AutoExecuted Agreed=true loops.
func TestPreFlightGuardrail4StrictAlignmentAndNoSelfCertificationLoop(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	st, repo, h := openTestV3Repo(t, now)
	_ = st

	conn := &mockToolConnector{
		id:         "web_sentinel",
		info:       ConnectorInfo{ID: "web_sentinel", Name: "网页哨兵", Available: true},
		execResult: ActionExecutionResult{OK: true, Detail: "已自动提交"},
	}
	repo.RegisterConnector(conn)

	mount, err := repo.UpsertToolMount(ctx, ToolMount{
		RealmID:           "realm_work",
		ConnectorID:       "web_sentinel",
		ResourceID:        "rule_guard4",
		Enabled:           true,
		ReasoningTier:     "flagship",
		AutonomyMode:      "auto_high_confidence",
		AutoMinConfidence: 0.90,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.SetFlagshipEvaluator(func(_ context.Context, _ FlagshipEvalRequest) (FlagshipEvalResult, error) {
		return FlagshipEvalResult{
			RecommendedOptionID: "approve",
			Recommendation:      "高置信建议同意",
			DraftInput:          "同意",
			Confidence:          0.97,
			ScopeRelevance:      "owned",
			Model:               "flagship-test",
		}, nil
	})
	opts := []DecisionOptionSpec{
		{ID: "approve", Label: "同意", Style: "primary", DefaultInput: "同意"},
		{ID: "reject", Label: "退回", Style: "danger", HighRisk: true},
	}
	createTicket := func(itemID string) PreFlightPack {
		t.Helper()
		p, _, err := repo.CreatePreFlightPack(ctx, CreatePreFlightRequest{
			RealmID:     "realm_work",
			MountID:     mount.ID,
			ConnectorID: "web_sentinel",
			ResourceID:  "rule_guard4",
			SubtypeID:   "oa_perm",
			ItemID:      itemID,
			Title:       "权限申请 " + itemID,
			Summary:     "常规只读权限申请",
			Options:     opts,
		})
		if err != nil {
			t.Fatalf("create ticket %s: %v", itemID, err)
		}
		return p
	}

	// 1. Single human OVERRIDE (Total=1, Agreed=0, Rate=0%) MUST NEVER trigger auto-exec!
	if _, err := repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", SubtypeID: "oa_perm",
		ItemTitle: "被推翻的样例", BrainOptionID: "approve", UserOptionID: "reject", Agreed: false,
		CreatedAt: "2026-12-20T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	pOverridden := createTicket("after-override-1")
	if pOverridden.AutoExecuted || pOverridden.Status != "pending" || conn.callCount() != 0 {
		t.Fatalf("NS-03 regression: pack auto-executed after human override! pack=%+v calls=%d", pOverridden, conn.callCount())
	}

	// 2. 7 human agreed cases after 1 override -> HumanTotal=8, Agreed=7 (87.5% < 90%), ConsecutiveAgreed=7 < 8 -> BLOCKED!
	for i := 0; i < 7; i++ {
		if _, err := repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", SubtypeID: "oa_perm",
			ItemTitle: fmt.Sprintf("人工同意 #%d", i+1), BrainOptionID: "approve", UserOptionID: "approve", Agreed: true,
			CreatedAt: fmt.Sprintf("2026-12-21T0%d:00:00Z", i+1),
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Even injecting 10 legacy/auto-executed cases with Agreed=true MUST NOT inflate HumanTotal/Agreed/ConsecutiveAgreed!
	for i := 0; i < 10; i++ {
		rec, err := repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", SubtypeID: "oa_perm",
			ItemTitle: fmt.Sprintf("自动执行 #%d", i+1), BrainOptionID: "approve", UserOptionID: "approve",
			Agreed: true, AutoExecuted: true,
			CreatedAt: fmt.Sprintf("2026-12-22T%02d:00:00Z", i+1),
		})
		if err != nil {
			t.Fatal(err)
		}
		if rec.Agreed {
			t.Fatalf("RecordDecisionCase must never persist Agreed=true on AutoExecuted=true")
		}
	}
	allCases := repo.loadAllDecisionCases(ctx)
	statsBefore := ComputeAgreementStats(allCases, mount.ID, "oa_perm")
	if statsBefore.HumanTotal != 8 || statsBefore.Agreed != 7 || statsBefore.ConsecutiveAgreed != 7 || statsBefore.AutoExecutedCount != 10 || statsBefore.ReadyForAuto {
		t.Fatalf("auto-executed cases polluted stats: %+v", statsBefore)
	}
	// Also test ComputeAgreementStats directly with raw legacy {AutoExecuted: true, Agreed: true} slice
	rawLegacy := append([]DecisionCase{{
		MountID: mount.ID, SubtypeID: "oa_perm", Agreed: true, AutoExecuted: true, CreatedAt: "2026-12-23T00:00:00Z",
	}}, allCases...)
	statsLegacy := ComputeAgreementStats(rawLegacy, mount.ID, "oa_perm")
	if statsLegacy.Agreed != 7 || statsLegacy.ConsecutiveAgreed != 7 || statsLegacy.ReadyForAuto || statsLegacy.AutoExecutedCount != 11 {
		t.Fatalf("legacy AutoExecuted+Agreed row must be excluded from alignment stats: %+v", statsLegacy)
	}

	pNotReady := createTicket("not-ready-7-of-8")
	if pNotReady.AutoExecuted || conn.callCount() != 0 {
		t.Fatalf("7/8 human agreed (even with 10 auto-execs) must stay pending, got auto=%v calls=%d", pNotReady.AutoExecuted, conn.callCount())
	}

	// 3. Add 2 more human agreed cases -> 9/10 human agreed (90.0%), ConsecutiveAgreed=9 >= 8 -> ReadyForAuto=true -> AUTO-EXECUTES!
	for i := 0; i < 2; i++ {
		if _, err := repo.RecordDecisionCase(ctx, DecisionCase{
			RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", SubtypeID: "oa_perm",
			ItemTitle: fmt.Sprintf("人工同意补足 #%d", i+8), BrainOptionID: "approve", UserOptionID: "approve", Agreed: true,
			CreatedAt: fmt.Sprintf("2026-12-24T0%d:00:00Z", i+1),
		}); err != nil {
			t.Fatal(err)
		}
	}
	pAuto := createTicket("ready-9-of-10")
	if !pAuto.AutoExecuted || pAuto.Status != "resolved" || conn.callCount() != 1 {
		t.Fatalf("expected 9/10 human agreed streak=9 to auto-execute, got status=%s auto=%v calls=%d", pAuto.Status, pAuto.AutoExecuted, conn.callCount())
	}
	if pAuto.AgreedWithBrain != nil {
		t.Fatalf("auto-executed pack must NOT set AgreedWithBrain=true, got %v", *pAuto.AgreedWithBrain)
	}
	// Verify post-auto-exec DecisionCase has AutoExecuted=true, Agreed=false and does not inflate stats.
	afterCases := repo.loadAllDecisionCases(ctx)
	if len(afterCases) == 0 || !afterCases[0].AutoExecuted || afterCases[0].Agreed {
		t.Fatalf("expected recorded auto-exec case with AutoExecuted=true & Agreed=false, got %+v", afterCases[0])
	}
	statsAfter := ComputeAgreementStats(afterCases, mount.ID, "oa_perm")
	if statsAfter.HumanTotal != 10 || statsAfter.Agreed != 9 || statsAfter.ConsecutiveAgreed != 9 || statsAfter.AutoExecutedCount != 11 {
		t.Fatalf("auto-exec must not inflate human alignment stats, got %+v", statsAfter)
	}

	// 4. One recent human override breaks streak -> IMMEDIATELY revokes ReadyForAuto!
	if _, err := repo.RecordDecisionCase(ctx, DecisionCase{
		RealmID: "realm_work", MountID: mount.ID, ConnectorID: "web_sentinel", SubtypeID: "oa_perm",
		ItemTitle: "近期人工推翻", BrainOptionID: "approve", UserOptionID: "reject", Agreed: false,
		CreatedAt: "2026-12-25T10:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	pRevoked := createTicket("revoked-after-recent-override")
	if pRevoked.AutoExecuted || pRevoked.Status != "pending" || conn.callCount() != 1 {
		t.Fatalf("recent human override must immediately disable auto-exec, got status=%s auto=%v calls=%d", pRevoked.Status, pRevoked.AutoExecuted, conn.callCount())
	}
	_ = bytes.NewReader
}
