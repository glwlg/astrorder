package noosphere

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestSelfNativeAgentLifecycle(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"kind":          "codex",
		"name":          "Codex 本地",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	h := NewHandler(Options{
		Store:   st,
		DataDir: t.TempDir(),
		Now:     func() time.Time { return now },
	})
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "陆远", Tagline: "系统架构师"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{
		ID: "realm_lab", Name: "公开实验", Isolation: "shared", Sensitivity: "normal",
		ProjectNames: []string{"星序工作台"},
	}); err != nil {
		t.Fatalf("upsert shared realm: %v", err)
	}

	var calls []SelfNativeTurnRequest
	var closed []string
	h.SetSelfNativeAgent(
		func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			calls = append(calls, req)
			sid := req.SessionID
			if sid == "" {
				sid = "native-self-1"
			}
			if strings.Contains(req.Prompt, `"understanding"`) {
				return SelfNativeTurnResult{
					SessionID: sid,
					Content:   `{"understanding":"你是专注系统边界的架构师","question":"是否优先收敛外采系统？"}`,
					Model:     "原生 Agent · Codex 本地",
					Created:   req.SessionID == "",
				}, nil
			}
			return SelfNativeTurnResult{
				SessionID: sid,
				Content:   `{"topic":"外采交接清单","note":"先整理账号与告警归属","draft":"我梳理了一份最小交接清单，方便过一下吗？","revisit_hours":24}`,
				Model:     "原生 Agent · Codex 本地",
			}, nil
		},
		func(_ context.Context, agentID, sessionID string) error {
			closed = append(closed, agentID+"::"+sessionID)
			return nil
		},
	)

	// 1. Initialize chamber
	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatalf("initialize: %v", err)
	}

	// 2. GET /self exposes available_agents including local-codex
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	avail := h.repo.listAvailableSelfAgents(ctx)
	if len(avail) != 1 || avail[0].ID != "local-codex" || avail[0].Kind != "codex" {
		t.Fatalf("unexpected available_agents: %+v", avail)
	}

	// 3. Switch thinking engine to native Codex agent with explicit model, effort, and full_access permission
	rev := s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:        "set_agent",
		Revision:      &rev,
		AgentID:       "local-codex",
		AgentProvider: "openai",
		AgentModel:    "gpt-5.6-sol",
		AgentEffort:   "high",
		ApprovalMode:  "full_access",
	}); err != nil {
		t.Fatalf("set_agent: %v", err)
	}

	// 4. Reflect runs via persistent native Codex session inside noosphere-self/
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	m, ok := h.repo.selfModel(ctx, &s)
	if !ok || m.AgentID != "local-codex" || !strings.Contains(s.Model, "gpt-5.6-sol") {
		t.Fatalf("selfModel mismatch: ok=%v model=%+v label=%q", ok, m, s.Model)
	}
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "reflect", Revision: &rev, Preview: s.Preview}); err != nil {
		t.Fatalf("reflect via native agent: %v", err)
	}
	if len(calls) != 1 || calls[0].AgentID != "local-codex" || calls[0].Model != "gpt-5.6-sol" || calls[0].Effort != "high" || calls[0].ApprovalMode != "full_access" {
		t.Fatalf("unexpected reflect call: %+v", calls)
	}
	if !store.IsPrivateNoosphereSelfWorkspace(calls[0].Workspace) {
		t.Fatalf("expected private noosphere-self workspace, got %q", calls[0].Workspace)
	}

	// 5. Verify persistent NativeSession ID was saved atomically & enable works without unmetered flag
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.NativeSession != "native-self-1" {
		t.Fatalf("expected persisted NativeSession native-self-1, got %q", s.attention.NativeSession)
	}
	if !s.attention.view(now, false).NativeSessionActive {
		t.Fatalf("expected NativeSessionActive=true")
	}

	// Enable autonomous thinking without unmetered gate + study, add a due topic, run tickSelf
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 4}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "allow_study", Revision: &rev}); err != nil {
		t.Fatalf("allow_study: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &rev, Topic: "外采交接清单", Hours: 1}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("tickSelf: %v", err)
	}
	if len(calls) != 2 || calls[1].SessionID != "native-self-1" || !calls[1].AllowWrite {
		t.Fatalf("expected Turn 2 to reuse native-self-1 with AllowWrite=true, got %+v", calls[1])
	}

	// 6. Rotate closes the old persistent session and clears NativeSession
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "rotate", Revision: &rev}); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if len(closed) != 1 || closed[0] != "local-codex::native-self-1" {
		t.Fatalf("expected rotate to close native-self-1, got %+v", closed)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.NativeSession != "" {
		t.Fatalf("expected NativeSession cleared after rotate, got %q", s.attention.NativeSession)
	}

	// 7. Switching back to "" restores HTTP model cleanly (JSON check)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_agent", Revision: &rev, AgentID: ""}); err != nil {
		t.Fatalf("reset to HTTP model: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.AgentID != "" {
		t.Fatalf("expected empty AgentID, got %q", s.attention.AgentID)
	}
	_ = http.StatusOK
	_ = json.Valid
}

func TestSelfNativeDigitalTwinUpgrades(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"name":          "Codex",
		"kind":          "codex",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	// Seed a real project + open todo + AGENDA.md inside an explicitly authorized shared realm so world_pulse populates
	if _, err := st.UpsertProject(ctx, map[string]any{
		"project_id": "proj-1", "source_id": "local", "project_name": "星序工作台", "workspace": "/tmp/ws",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if err := st.SetPreference(ctx, "office:todos", []map[string]any{
		{"text": "优化会议纪要导出", "status": "open", "project": "星序工作台", "project_key": "proj-1"},
	}, false); err != nil {
		t.Fatalf("set todos: %v", err)
	}

	var nowMu sync.Mutex
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.Local)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	setNow := func(v time.Time) {
		nowMu.Lock()
		now = v
		nowMu.Unlock()
	}

	dataDir := t.TempDir()
	h := NewHandler(Options{
		Store:   st,
		DataDir: dataDir,
		Now:     getNow,
	})
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "陆远", Tagline: "系统架构师"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.repo.UpsertRealm(ctx, Realm{
		ID: "realm_lab", Name: "公开实验", Isolation: "shared", Sensitivity: "normal",
		ProjectNames: []string{"星序工作台"},
	}); err != nil {
		t.Fatalf("upsert shared realm: %v", err)
	}

	var callMu sync.Mutex
	var prompts []string
	var closed []string
	turnDone := make(chan struct{}, 4)
	h.SetSelfNativeAgent(
		func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			callMu.Lock()
			prompts = append(prompts, req.Prompt)
			callMu.Unlock()
			select {
			case turnDone <- struct{}{}:
			default:
			}
			return SelfNativeTurnResult{
				SessionID: "native-twin-1",
				Content:   `{"topic":"星序会议纪要自动化方案","note":"已分析导出链路并在工作区起草原型脚本","draft":"我把会议纪要导出的原型放进工作区了，要不要看下？","revisit_hours":24,"deliverables":[{"kind":"file","label":"导出原型脚本","target":"noosphere-self/export_proto.py"}]}`,
				Model:     "原生 Agent · Codex",
				Created:   req.SessionID == "",
			}, nil
		},
		func(_ context.Context, agentID, sessionID string) error {
			callMu.Lock()
			closed = append(closed, agentID+"::"+sessionID)
			callMu.Unlock()
			return nil
		},
	)

	// 1. Initialize & bind native agent -> AGENTS.md mentions aoa & defaults to 100M token budget
	rev := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev, Realms: []string{"realm_lab"}}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	s, _ := h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_agent", Revision: &rev, AgentID: "local-codex", ApprovalMode: "auto"}); err != nil {
		t.Fatalf("set_agent: %v", err)
	}
	guideBytes, err := os.ReadFile(filepath.Join(dataDir, "noosphere-self", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	guideStr := string(guideBytes)
	if !strings.Contains(guideStr, "aoa") || strings.Contains(guideStr, "不执行命令") {
		t.Fatalf("expected upgraded native AGENTS.md with aoa guidance, got: %s", guideStr)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "noosphere-self", "AGENDA.md"), []byte("- 关注星序项目自动化杠杆"), 0o600); err != nil {
		t.Fatalf("write AGENDA.md: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.effectiveTokenBudget() != defaultDailyTokenBudget {
		t.Fatalf("expected default 100M token budget, got %d", s.attention.effectiveTokenBudget())
	}

	// 2. Enable + set_budget (custom daily_token_budget)
	if err := h.repo.selfEvidence(ctx, &s); err != nil {
		t.Fatalf("selfEvidence: %v", err)
	}
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 24, Unmetered: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_budget", Revision: &rev, TokenBudget: 50_000_000, Limit: 40}); err != nil {
		t.Fatalf("set_budget: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.TokenBudget != 50_000_000 || s.attention.Limit != 40 {
		t.Fatalf("expected budget 50M and limit 40, got budget=%d limit=%d", s.attention.TokenBudget, s.attention.Limit)
	}

	// 3. Immediate task delegation (hours=0, immediate=true) wakes automatically even at night (23:30)
	setNow(time.Date(2026, 12, 18, 23, 30, 0, 0, time.Local))
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &rev, Topic: "梳理会议纪要导出方案", Hours: 0, Immediate: true}); err != nil {
		t.Fatalf("remember immediate: %v", err)
	}
	select {
	case <-turnDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected triggerSelfNow() to execute immediate task even at 23:30")
	}
	// Wait until background tickSelf releases selfMu and finishes saving
	h.selfMu.Lock()
	h.selfMu.Unlock()

	callMu.Lock()
	firstPrompt := ""
	if len(prompts) > 0 {
		firstPrompt = prompts[0]
	}
	callMu.Unlock()
	if !strings.Contains(firstPrompt, "星序工作台") || !strings.Contains(firstPrompt, "优化会议纪要导出") || !strings.Contains(firstPrompt, "关注星序项目自动化杠杆") {
		t.Fatalf("expected world_pulse (project, todo, AGENDA.md) in native prompt, got: %s", firstPrompt)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Topics) == 0 || len(s.attention.Topics[0].Deliverables) != 1 || s.attention.Topics[0].Deliverables[0].Target != "noosphere-self/export_proto.py" {
		t.Fatalf("expected deliverables saved on topic, got %+v", s.attention.Topics)
	}

	// 4. Child session token aggregation + daily token budget gate (next daytime tick)
	setNow(time.Date(2026, 12, 19, 10, 0, 0, 0, time.Local))
	day := getNow().Local().Format(time.DateOnly)
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO delegation_edges(parent_agent_id, parent_session_id, child_agent_id, child_session_id, created_at) VALUES (?, ?, ?, ?, ?)`,
		"local-codex", "native-twin-1", "local-codex", "child-1", getNow().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("insert delegation_edge: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO token_metrics(agent_id, session_id, model, date, input_tokens, output_tokens, cached_tokens, reasoning_tokens, total_tokens, context_window, last_input_tokens, updated_at) VALUES (?, ?, ?, ?, ?, ?, 0, 0, ?, 200000, 0, ?)`,
		"local-codex", "child-1", "gpt-5", day, 30_000_000, 25_000_000, 55_000_000, getNow().UTC().Format(time.RFC3339)); err != nil {
		t.Fatalf("insert token_metrics: %v", err)
	}
	used := h.repo.selfTodayTokenUsage(ctx, &s.attention, getNow())
	if used != 55_000_000 {
		t.Fatalf("expected aggregated child+self tokens = 55000000, got %d", used)
	}
	callMu.Lock()
	beforeCount := len(prompts)
	callMu.Unlock()
	h.selfMu.Lock()
	if err := h.tickSelf(ctx, getNow()); err != nil {
		h.selfMu.Unlock()
		t.Fatalf("tickSelf over budget: %v", err)
	}
	h.selfMu.Unlock()
	callMu.Lock()
	afterCount := len(prompts)
	callMu.Unlock()
	if afterCount != beforeCount {
		t.Fatalf("expected tickSelf to skip when daily token budget exceeded")
	}
	s, _ = h.repo.loadSelf(ctx)
	if !strings.Contains(s.attention.Status, "Token 预算") {
		t.Fatalf("expected budget exhausted status, got %q", s.attention.Status)
	}

	// 5. clear_topics wipes stale topics, callbacks, non-kept study artifacts, and closes NativeSession
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "clear_topics", Revision: &rev}); err != nil {
		t.Fatalf("clear_topics: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Topics) != 0 || s.attention.NativeSession != "" || !s.attention.Enabled || s.attention.TokenBudget != 50_000_000 {
		t.Fatalf("expected topics & native session cleared while preserving enabled/budget, got %+v", s.attention)
	}
	callMu.Lock()
	closedSnap := append([]string(nil), closed...)
	callMu.Unlock()
	if len(closedSnap) != 1 || closedSnap[0] != "local-codex::native-twin-1" {
		t.Fatalf("expected clear_topics to close old native session, got %+v", closedSnap)
	}

	// 6. Tiered delegation routes (L1/L2/L3) + channel trust tags (masked_agents & self_hosted_models)
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "wsl-hermes", "name": "WSL · Hermes", "kind": "hermes", "status": "ready",
		"capabilities": map[string]any{}, "control_state": "owned", "updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert hermes: %v", err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "wsl-agy", "name": "WSL · Antigravity", "kind": "antigravity", "status": "ready",
		"capabilities": map[string]any{}, "control_state": "owned", "updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert agy: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:           "set_channel_tags",
		Revision:         &rev,
		AgentMasked:      map[string]bool{"local-codex": true, "wsl-agy": false},
		SelfHostedModels: []string{"group/gl-max", "*guolian*"},
	}); err != nil {
		t.Fatalf("set_channel_tags: %v", err)
	}
	govCfg, err := st.ReadProjectGovernance(ctx)
	if err != nil {
		t.Fatalf("ReadProjectGovernance: %v", err)
	}
	if govCfg.ChannelTrust("wsl-hermes", "hermes", "group/gl-max") != "self_hosted" {
		t.Fatalf("expected group/gl-max classified as self_hosted")
	}
	if govCfg.ChannelTrust("local-codex", "codex", "group/pro") != "masked_gateway" {
		t.Fatalf("expected local-codex classified as masked_gateway")
	}
	if govCfg.ChannelTrust("wsl-agy", "antigravity", "claude-opus-4-6") != "external" {
		t.Fatalf("expected wsl-agy classified as external")
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:        "set_agent",
		Revision:      &rev,
		AgentID:       "wsl-hermes",
		AgentProvider: "magpie",
		AgentModel:    "group/gl-max",
		ApprovalMode:  "auto",
	}); err != nil {
		t.Fatalf("set_agent hermes gl-max: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:   "set_routes",
		Revision: &rev,
		DelegationRoutes: []selfDelegationRoute{
			{Tier: "l1_private", AgentID: "wsl-hermes", Provider: "magpie", Model: "group/gl-max", Purpose: "涉密资料与日常轻量任务"},
			{Tier: "l2_standard", AgentID: "local-codex", Provider: "magpie", Model: "group/pro", Effort: "medium", Purpose: "常规代码开发与调研"},
			{Tier: "l3_complex", AgentID: "wsl-agy", Model: "claude-opus-4-6-thinking", Effort: "high", Purpose: "复杂架构攻坚"},
		},
	}); err != nil {
		t.Fatalf("set_routes: %v", err)
	}
	guide2Bytes, err := os.ReadFile(filepath.Join(dataDir, "noosphere-self", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read refreshed AGENTS.md: %v", err)
	}
	guide2 := string(guide2Bytes)
	if !strings.Contains(guide2, "自建模型 · 数据不出域") || !strings.Contains(guide2, "脱敏网关通道") || !strings.Contains(guide2, "外部云端通道（外派前必须脱敏）") || !strings.Contains(guide2, "group/gl-max") || !strings.Contains(guide2, "wsl-agy") {
		t.Fatalf("expected tiered routes & trust labels in AGENTS.md, got: %s", guide2)
	}

	// 7. Self-hosted native brain (group/gl-max in SelfHostedModels) unlocks all unarchived realms
	// (including work/life/invest), while switching to an unmasked external native Agent (wsl-agy)
	// MUST revoke high-sensitivity/strict realms and pause autonomous thinking until reconfirmed.
	if _, err := h.repo.ListRealms(ctx); err != nil {
		t.Fatalf("ListRealms seed: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if err := h.repo.selfEvidence(ctx, &s); err != nil {
		t.Fatalf("selfEvidence native self-hosted: %v", err)
	}
	if s.Sources["realm_work"] == "" || s.Sources["realm_life"] == "" || s.Sources["realm_invest"] == "" {
		t.Fatalf("expected self-hosted native brain to unlock work/life/invest realms, got sources=%+v", s.Sources)
	}
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "refresh", Revision: &rev, Realms: []string{"realm_work", "realm_life"}}); err != nil {
		t.Fatalf("refresh with work+life realms: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 24, Unmetered: true}); err != nil {
		t.Fatalf("re-enable with work+life: %v", err)
	}
	// Switching to an external unmasked native Agent (wsl-agy / gemini-4-neon-xhigh) MUST revoke work/life realms
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:        "set_agent",
		Revision:      &rev,
		AgentID:       "wsl-agy",
		AgentProvider: "antigravity",
		AgentModel:    "gemini-4-neon-xhigh",
		ApprovalMode:  "auto",
	}); err != nil {
		t.Fatalf("switch to antigravity native agent: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if s.attention.Enabled {
		t.Fatalf("expected autonomous thinking to be disabled when switching to external unmasked native agent with work/life realms")
	}
	if err := h.repo.selfEvidence(ctx, &s); err != nil {
		t.Fatalf("selfEvidence antigravity: %v", err)
	}
	if !s.scopeLost || s.Sources["realm_work"] != "" || s.Sources["realm_life"] != "" {
		t.Fatalf("expected external native Antigravity brain to revoke work/life realms, got scopeLost=%v sources=%+v", s.scopeLost, s.Sources)
	}
	// Switch back to self-hosted Hermes + re-enable before testing transient failure backoff below.
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action:        "set_agent",
		Revision:      &rev,
		AgentID:       "wsl-hermes",
		AgentProvider: "magpie",
		AgentModel:    "group/gl-max",
		ApprovalMode:  "auto",
	}); err != nil {
		t.Fatalf("switch back to self-hosted hermes: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 24, Unmetered: true}); err != nil {
		t.Fatalf("re-enable self-hosted hermes: %v", err)
	}

	// 8. Transient native agent failures back off for 30 min and only disable after 3 consecutive failures
	h.SetSelfNativeAgent(
		func(_ context.Context, _ SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			return SelfNativeTurnResult{}, context.DeadlineExceeded
		},
		func(_ context.Context, _, _ string) error { return nil },
	)
	for attempt := 1; attempt <= 3; attempt++ {
		setNow(time.Date(2026, 12, 19, 10+attempt, 0, 0, 0, time.Local))
		s, _ = h.repo.loadSelf(ctx)
		s.attention.Day = getNow().Local().Format(time.DateOnly)
		s.attention.Remaining = 0
		s.attention.Rate = 1
		if err := h.repo.saveSelf(ctx, &s, false); err != nil {
			t.Fatal(err)
		}
		if err := h.tickSelf(ctx, getNow()); err != nil {
			t.Fatalf("attempt %d tickSelf: %v", attempt, err)
		}
		s, _ = h.repo.loadSelf(ctx)
		wantEnabled := attempt < 3
		if s.attention.Enabled != wantEnabled || s.attention.FailStreak != attempt {
			t.Fatalf("attempt %d: expected enabled=%v streak=%d, got enabled=%v streak=%d status=%q",
				attempt, wantEnabled, attempt, s.attention.Enabled, s.attention.FailStreak, s.attention.Status)
		}
	}
}

func TestSelfNativeRevisitRunsImmediatelyAndRecordsStudyRun(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "local-hermes", "name": "WSL · Hermes", "kind": "hermes", "connection_id": "local",
		"status": "ready", "capabilities": map[string]any{}, "control_state": "owned",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.Local)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Now: func() time.Time { return now }})
	h.SetSelfVoiceActive(func() bool { return false })
	if _, err := h.repo.SaveIdentity(ctx, Identity{OwnerName: "陆远", Tagline: "架构师"}); err != nil {
		t.Fatal(err)
	}

	var gotPrompt string
	done := make(chan struct{}, 2)
	h.SetSelfNativeAgent(
		func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			gotPrompt = req.Prompt
			select {
			case done <- struct{}{}:
			default:
			}
			// Omit work.limits intentionally to verify native fallback fills default limits instead of discarding.
			return SelfNativeTurnResult{
				SessionID: "native-revisit-1",
				Content:   `{"topic":"论数字分身的自我学习能力","note":"已完成闭环学习机制拆解并归档研究笔记","work":{"kind":"note","method":"提出观察-实验-校准三层闭环自学习框架，结合书房沉淀与记忆校准。"},"revisit_hours":48}`,
				Model:     "原生 Agent · WSL · Hermes",
				Created:   true,
			}, nil
		},
		func(_ context.Context, _, _ string) error { return nil },
	)

	rev := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	s, _ := h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "set_agent", Revision: &rev, AgentID: "local-hermes", ApprovalMode: "auto"}); err != nil {
		t.Fatalf("set_agent: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	_ = h.repo.selfEvidence(ctx, &s)
	h.repo.selfModel(ctx, &s)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "enable", Revision: &rev, Preview: s.Preview, Limit: 10, Unmetered: true}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "allow_study", Revision: &rev}); err != nil {
		t.Fatalf("allow_study: %v", err)
	}
	// Seed a deferred topic with unchanged=1 and future due date (like the user's stuck topic)
	s, _ = h.repo.loadSelf(ctx)
	rev = s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "remember", Revision: &rev, Topic: "论数字分身的自我学习能力", Hours: 168}); err != nil {
		t.Fatalf("remember: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	tid := s.attention.Topics[0].ID
	rev = s.Revision
	// Click "继续思考" (revisit) -> must run immediately, set Research=true, save study book, record completed run with book_id
	if err := h.updateSelf(ctx, selfAction{Action: "revisit", Revision: &rev, TopicID: tid}); err != nil {
		t.Fatalf("revisit: %v", err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected revisit in native mode to trigger immediate execution")
	}
	h.selfMu.Lock()
	h.selfMu.Unlock()

	if !strings.Contains(gotPrompt, `"user_requested":true`) {
		t.Fatalf("expected user_requested:true in revisit prompt, got: %s", gotPrompt)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Shelf) != 1 {
		t.Fatalf("expected 1 study artifact in shelf, got %d (status=%s)", len(s.attention.Shelf), s.attention.Status)
	}
	if len(s.attention.Runs) == 0 || s.attention.Runs[0].State != "completed" || s.attention.Runs[0].BookID != s.attention.Shelf[0].ID || s.attention.Runs[0].Summary == "" {
		t.Fatalf("expected completed run audit with book_id & summary, got %+v", s.attention.Runs)
	}
	flow := s.mindstream("", now.Unix())
	runs, _ := flow["runs"].([]privateRun)
	if len(runs) == 0 || runs[0].BookID != s.attention.Shelf[0].ID {
		t.Fatalf("expected mindstream to expose topic runs with book_id, got %+v", flow["runs"])
	}

	// Explicit {"silent":true} contract must stay silent without creating a bogus status card
	h.SetSelfNativeAgent(
		func(_ context.Context, _ SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
			return SelfNativeTurnResult{SessionID: "native-revisit-1", Content: `{"silent":true}`, Model: "原生 Agent · WSL · Hermes"}, nil
		},
		func(_ context.Context, _, _ string) error { return nil },
	)
	now = now.Add(2 * time.Hour)
	s, _ = h.repo.loadSelf(ctx)
	s.attention.Remaining = 0
	s.attention.Rate = 1
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatalf("seed mood: %v", err)
	}
	if err := h.tickSelf(ctx, now); err != nil {
		t.Fatalf("silent mood tick: %v", err)
	}
	s, _ = h.repo.loadSelf(ctx)
	if len(s.attention.Topics) != 1 || s.attention.Status != "本轮保持静默" {
		t.Fatalf("expected silent turn to keep topic count=1 and status=本轮保持静默, got topics=%d status=%q", len(s.attention.Topics), s.attention.Status)
	}
}
