package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc"
)

type mockDigestRuntimeClient struct {
	sessiondv1.RuntimeQueryClient
	historyBySession map[string][]map[string]any
}

func (m *mockDigestRuntimeClient) GetHistoryPage(_ context.Context, req *sessiondv1.HistoryPageRequest, _ ...grpc.CallOption) (*sessiondv1.HistoryPageResponse, error) {
	sid := req.GetSession().GetSessionId()
	rawList := m.historyBySession[sid]
	items := make([]*sessiondv1.NativeJson, 0, len(rawList))
	for _, entry := range rawList {
		b, _ := json.Marshal(entry)
		items = append(items, &sessiondv1.NativeJson{Utf8Json: b})
	}
	return &sessiondv1.HistoryPageResponse{
		Session: req.GetSession(),
		Items:   items,
	}, nil
}

func TestPhase2SessionsDigestFiltersCompanyTagNotOfficeModeAndStripsNoise(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "digest.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "Agy", "status": "ready"})

	now := time.Now().UTC()
	recent := now.Add(-2 * time.Hour).Format(time.RFC3339)
	old := now.Add(-72 * time.Hour).Format(time.RFC3339)

	// Create 3 projects:
	// 1. OpsCore: development + tag "公司"
	// 2. 可信空间: office + tag "公司"
	// 3. 个人记账: office ONLY (NO "公司" tag!) -> MUST NOT be matched by --tag 公司!
	pDev, err := st.UpsertProject(ctx, map[string]any{"project_id": "p-dev", "project_name": "OpsCore", "workspace": "/ws/opscore", "source_id": "local", "agent_id": "local-antigravity", "updated_at": recent})
	if err != nil {
		t.Fatal(err)
	}
	pOff, err := st.UpsertProject(ctx, map[string]any{"project_id": "p-off", "project_name": "可信空间", "workspace": "/ws/trust", "source_id": "local", "agent_id": "local-antigravity", "updated_at": recent})
	if err != nil {
		t.Fatal(err)
	}
	pPersonal, err := st.UpsertProject(ctx, map[string]any{"project_id": "p-pers", "project_name": "个人记账", "workspace": "/ws/personal", "source_id": "local", "agent_id": "local-antigravity", "updated_at": recent})
	if err != nil {
		t.Fatal(err)
	}

	_, _, _, _ = st.SetProjectTags(ctx, pDev["id"].(string), "p-dev", "local", "", "/ws/opscore", []string{"公司"})
	_, _, _, _ = st.SetProjectTags(ctx, pOff["id"].(string), "p-off", "local", "", "/ws/trust", []string{"办公", "公司"})
	_, _, _, _ = st.SetProjectTags(ctx, pPersonal["id"].(string), "p-pers", "local", "", "/ws/personal", []string{"办公"})

	// Active company dev session
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-dev-1", "agent_id": "local-antigravity", "title": "网关重构拍板", "workspace": "/ws/opscore", "project_id": "p-dev", "project_name": "OpsCore", "status": "idle", "updated_at": recent, "ephemeral": false})
	// Ephemeral session in company dev project -> must be skipped
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-dev-eph", "agent_id": "local-antigravity", "title": "临时探针", "workspace": "/ws/opscore", "project_id": "p-dev", "project_name": "OpsCore", "status": "idle", "updated_at": recent, "ephemeral": true})
	// Stale session older than 24h -> must be skipped
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-dev-old", "agent_id": "local-antigravity", "title": "三天前老会话", "workspace": "/ws/opscore", "project_id": "p-dev", "project_name": "OpsCore", "status": "idle", "updated_at": old, "ephemeral": false})
	// Active company office session
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-off-1", "agent_id": "local-antigravity", "title": "可信空间方案评审", "workspace": "/ws/trust", "project_id": "p-off", "project_name": "可信空间", "status": "idle", "updated_at": recent, "ephemeral": false})
	// Personal office session (office_mode=true, NOT tagged 公司) -> must be excluded when filtering --tag 公司!
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-pers-1", "agent_id": "local-antigravity", "title": "家庭开销记录", "workspace": "/ws/personal", "project_id": "p-pers", "project_name": "个人记账", "status": "idle", "updated_at": recent, "ephemeral": false})

	longNoise := "确认采用方案B，先做灰度切流\n" + strings.Repeat("goroutine 123 [running]: stack frame noise line\n", 30)
	rtClient := &mockDigestRuntimeClient{
		historyBySession: map[string][]map[string]any{
			"s-dev-1": {
				{"id": "m1", "role": "user", "kind": "text", "text": longNoise},
				{"id": "m2", "role": "assistant", "kind": "thinking", "text": "内部冗长思考过程不应出现在摘要里"},
				{"id": "m3", "role": "tool", "kind": "tool_result", "text": "huge tool stdout dump 12345"},
				{"id": "m4", "role": "assistant", "kind": "text", "text": "<thinking>hidden thought</thinking>已完成方案B灰度配置，核心结论：切流比例 10%，P99 稳定在 42ms。"},
			},
			"s-off-1": {
				{"id": "m5", "role": "user", "kind": "text", "text": "拍板：把数据脱敏要求列为 L1 阻塞项，其他细节降级落地调"},
				{"id": "m6", "role": "assistant", "kind": "text", "text": "已按 L1/L2 分级输出评审清单并同步给项目组。"},
			},
			"s-pers-1": {
				{"id": "m7", "role": "user", "kind": "text", "text": "记一笔买菜 50 元"},
				{"id": "m8", "role": "assistant", "kind": "text", "text": "已记录个人消费。"},
			},
		},
	}

	rawH, err := NewHandler(Options{
		Store:  st,
		Client: &daemonclient.Client{Runtime: rtClient},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)

	resRaw, err := h.Invoke(ctx, "sessions.digest", map[string]any{
		"tag":                   "公司",
		"since":                 "24h",
		"limit":                 20,
		"max_chars_per_session": 600,
	})
	if err != nil {
		t.Fatalf("sessions.digest failed: %v", err)
	}
	res := resRaw.(map[string]any)
	if res["session_count"] != 2 || res["project_count"] != 2 {
		t.Fatalf("expected 2 company sessions across 2 projects (excluding personal office & ephemeral & stale), got %+v", res)
	}

	projs := res["projects"].([]map[string]any)
	byName := map[string]map[string]any{}
	for _, p := range projs {
		byName[p["project_name"].(string)] = p
	}
	if _, ok := byName["个人记账"]; ok {
		t.Fatal("personal office project must NOT appear under --tag 公司")
	}
	devProj := byName["OpsCore"]
	if devProj == nil || devProj["category"] != "development" {
		t.Fatalf("unexpected OpsCore group: %+v", devProj)
	}
	devSess := devProj["sessions"].([]map[string]any)[0]
	highlights := devSess["user_highlights"].([]string)
	if len(highlights) == 0 || !strings.Contains(highlights[0], "确认采用方案B") || strings.Contains(highlights[0], "goroutine 123") {
		t.Fatalf("expected clean decision highlight without pasted stack noise, got: %#v", highlights)
	}
	summary := devSess["assistant_summary"].(string)
	if !strings.Contains(summary, "已完成方案B灰度配置") || strings.Contains(summary, "hidden thought") || strings.Contains(summary, "huge tool stdout") {
		t.Fatalf("expected clean assistant summary without thinking/tool noise, got: %q", summary)
	}

	offProj := byName["可信空间"]
	if offProj == nil || offProj["category"] != "office" {
		t.Fatalf("unexpected 可信空间 group: %+v", offProj)
	}
}

func TestPhase2SharedProfilePackAndHighSensitivityGuardrail(t *testing.T) {
	ctx := context.Background()
	h, st, mockCtrl, _ := setupDelegationTestEnvWithPublisher(t)
	defer st.Close()

	// Add an Antigravity agent (non-masked) alongside existing child-codex-1 (codex)
	_, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-antigravity",
		"kind":          "antigravity",
		"name":          "Local Antigravity",
		"status":        "ready",
		"connection_id": "local",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create a local shared work preference pack Markdown file
	profDir := t.TempDir()
	profPath := filepath.Join(profDir, "决策偏好与磨合规则.md")
	if err := os.WriteFile(profPath, []byte("# 决策偏好\n- L1 仅保留阻塞项与安全底线\n- L2 降级落地调，不阻断评审\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Register a company project & bind shared_profile_paths via tag "公司"
	projWS := filepath.Join(t.TempDir(), "可信空间")
	_ = os.MkdirAll(projWS, 0o755)
	pRow, err := st.UpsertProject(ctx, map[string]any{
		"project_id":   "proj-trust",
		"project_name": "可信空间",
		"workspace":    projWS,
		"source_id":    "local",
		"agent_id":     "child-codex-1",
		"updated_at":   time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, _ = st.SetProjectTags(ctx, pRow["id"].(string), "proj-trust", "local", "", projWS, []string{"办公", "公司"})

	adminCtx := WithPrincipal(ctx, auth.PrincipalBrowser)
	_, err = h.Invoke(adminCtx, "governance.update", map[string]any{
		"tag":                  "公司",
		"shared_profile_paths": []string{profPath},
	})
	if err != nil {
		t.Fatalf("governance.update failed: %v", err)
	}

	caller := map[string]any{
		"agent_id":      "parent-hermes-default",
		"connection_id": "local",
		"profile_name":  "default",
		"runtime":       "hermes",
		"session_id":    "parent-session-1",
	}

	// 1. P1-4: Delegating into a "公司" project (even a subfolder!) auto-injects shared work preference pack
	subDir := filepath.Join(projWS, "子目录")
	_ = os.MkdirAll(subDir, 0o755)
	res1Raw, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id": "op-prof-inject-1",
		"agent_id":     "child-codex-1",
		"workspace":    subDir,
		"prompt":       "请审查架构方案",
		"caller":       caller,
	})
	if err != nil {
		t.Fatalf("delegate with shared profile failed: %v", err)
	}
	res1 := res1Raw.(map[string]any)
	if res1["shared_profile_injected"] != true {
		t.Fatalf("expected shared_profile_injected=true, got %+v", res1)
	}
	sentText := mockCtrl.sendReqSaved.Input[0].GetText().GetText()
	if !strings.Contains(sentText, "【工作偏好与决策尺度参考】") || !strings.Contains(sentText, "L1 仅保留阻塞项与安全底线") || !strings.Contains(sentText, "请审查架构方案") {
		t.Fatalf("expected shared profile injected into prompt, got:\n%s", sentText)
	}

	// 2. P1-4 opt-out: --no-shared-profile skips injection
	_, err = h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id":      "op-prof-optout-1",
		"agent_id":          "child-codex-1",
		"project":           "可信空间",
		"prompt":            "纯代码检查",
		"no_shared_profile": true,
		"caller":            caller,
	})
	if err != nil {
		t.Fatalf("delegate opt-out failed: %v", err)
	}
	sentOptOut := mockCtrl.sendReqSaved.Input[0].GetText().GetText()
	if strings.Contains(sentOptOut, "【工作偏好与决策尺度参考】") || sentOptOut != "纯代码检查" {
		t.Fatalf("expected raw prompt with no_shared_profile=true, got:\n%s", sentOptOut)
	}

	// 3. P1-5 Block: Explicit non-codex agent on high-sensitivity material MUST be blocked with rule + codex recommendation
	_, blockErr := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id": "op-sens-block-1",
		"agent_id":     "local-antigravity",
		"project":      "可信空间",
		"prompt":       "请审阅这份保密协议条款",
		"caller":       caller,
	})
	if blockErr == nil {
		t.Fatal("expected high-sensitivity guardrail to block non-codex agent without allow_non_masked")
	}
	if !strings.Contains(blockErr.Error(), "*保密协议*") || !strings.Contains(blockErr.Error(), "child-codex-1") {
		t.Fatalf("expected blocking error to cite matched rule and recommended codex agent, got: %v", blockErr)
	}

	// 4. P1-5 Auto-route: Omitting agent_id when high-sensitivity hits auto-routes to codex
	resAutoRaw, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id": "op-sens-auto-1",
		"project":      "可信空间",
		"prompt":       "核对这份材料",
		"attach_paths": []string{filepath.Join(projWS, "09_账号与凭证", "accounts.xlsx")},
		"caller":       caller,
	})
	if err != nil {
		t.Fatalf("expected high-sensitivity auto-route to codex to succeed, got: %v", err)
	}
	resAuto := resAutoRaw.(map[string]any)
	if resAuto["sensitivity"] != "high" || resAuto["hit_sensitivity"] != true || resAuto["auto_routed_agent"] != true {
		t.Fatalf("unexpected auto-route metadata: %+v", resAuto)
	}
	sessMap := resAuto["session"].(map[string]any)
	if sessMap["agent_id"] != "child-codex-1" {
		t.Fatalf("expected auto-routed agent child-codex-1, got %v", sessMap["agent_id"])
	}

	// 5. P1-5 Explicit override: allow_non_masked=true permits antigravity
	resOverrideRaw, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id":     "op-sens-override-1",
		"agent_id":         "local-antigravity",
		"project":          "可信空间",
		"prompt":           "讨论保密协议公开模板",
		"allow_non_masked": true,
		"caller":           caller,
	})
	if err != nil {
		t.Fatalf("expected allow_non_masked=true to succeed, got: %v", err)
	}
	resOverride := resOverrideRaw.(map[string]any)
	if resOverride["sensitivity"] != "high" {
		t.Fatalf("expected sensitivity=high even when overridden, got %+v", resOverride)
	}

	// 6. Channel trust tags: self_hosted_models and agent_masked allow high-sensitivity tasks without allow_non_masked
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "local-hermes", "name": "Local Hermes", "kind": "hermes", "status": "ready", "updated_at": time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Invoke(adminCtx, "governance.update", map[string]any{
		"agent_masked":       map[string]any{"local-codex": true, "local-antigravity": false},
		"self_hosted_models": []string{"group/gl-max"},
	}); err != nil {
		t.Fatalf("governance.update channel tags: %v", err)
	}
	// Self-hosted model permits high-sensitivity delegation on Hermes without allow_non_masked
	if _, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id": "op-sens-self-hosted-1",
		"agent_id":     "local-hermes",
		"model":        "group/gl-max",
		"project":      "可信空间",
		"prompt":       "请审阅这份保密协议条款",
		"caller":       caller,
	}); err != nil {
		t.Fatalf("expected self-hosted model group/gl-max to pass high-sensitivity guardrail, got: %v", err)
	}
	// External model on Hermes (not marked masked) still blocked
	if _, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id": "op-sens-hermes-ext-1",
		"agent_id":     "local-hermes",
		"model":        "group/pro",
		"project":      "可信空间",
		"prompt":       "请审阅这份保密协议条款",
		"caller":       caller,
	}); err == nil {
		t.Fatal("expected external model on unmasked hermes to be blocked by high-sensitivity guardrail")
	}
}

func TestPhase2TodoDecisionCalibrationFeedbackAndHTTP(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "todos_fb.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Set default office command center session
	_ = st.SetPreference(ctx, "office:command_center", map[string]any{
		"enabled":     true,
		"session_key": "local-antigravity::pm-hub-1",
		"silent":      true,
	}, true)

	var pushed []map[string]any
	submitFn := func(_ context.Context, payload map[string]any) (map[string]any, error) {
		pushed = append(pushed, payload)
		return map[string]any{"state": "accepted"}, nil
	}

	rawH, err := NewHandler(Options{
		Store:         st,
		Publisher:     &mockPublisher{},
		CommandSubmit: submitFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)

	// Create two todos
	c1, err := h.Invoke(ctx, "todos.create", map[string]any{
		"text":        "梳理限流参数细节",
		"priority":    "high",
		"project_key": "可信空间",
	})
	if err != nil {
		t.Fatal(err)
	}
	todo1 := c1.(map[string]any)["item"].(settingsapi.OfficeTodoItem)

	c2, err := h.Invoke(ctx, "todos.create", map[string]any{
		"text":        "代办行政采购报销",
		"priority":    "medium",
		"project_key": "综合",
	})
	if err != nil {
		t.Fatal(err)
	}
	todo2 := c2.(map[string]any)["item"].(settingsapi.OfficeTodoItem)

	// 1. Agent API: fix_in_execution -> downgrades priority to low & notifies command center
	fb1Raw, err := h.Invoke(ctx, "todos.feedback", map[string]any{
		"id":       todo1.ID,
		"decision": "fix_in_execution",
		"reason":   "降级为 L2 落地调优",
	})
	if err != nil {
		t.Fatalf("todos.feedback failed: %v", err)
	}
	fb1 := fb1Raw.(map[string]any)
	updated1 := fb1["item"].(settingsapi.OfficeTodoItem)
	if updated1.Priority != "low" || updated1.Status != "open" || updated1.LastDecision != "fix_in_execution" {
		t.Fatalf("expected priority downgraded to low & status open, got %+v", updated1)
	}
	if fb1["notified_session"] != "local-antigravity::pm-hub-1" || len(pushed) != 1 {
		t.Fatalf("expected silent push to pm-hub-1, got fb=%+v pushed=%d", fb1, len(pushed))
	}

	// 2. Browser HTTP API: POST /api/v1/todos/{id}/feedback with out_of_scope -> marks done
	settingsH := settingsapi.NewHandler(settingsapi.Options{
		Store:         st,
		SessionSubmit: submitFn,
	})
	body, _ := json.Marshal(map[string]any{
		"decision": "out_of_scope",
		"note":     "由行政团队负责",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/todos/"+todo2.ID+"/feedback", bytes.NewReader(body))
	w := httptest.NewRecorder()
	settingsH.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP POST feedback status=%d body=%s", w.Code, w.Body.String())
	}
	var httpResp struct {
		OK   bool                       `json:"ok"`
		Item settingsapi.OfficeTodoItem `json:"item"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &httpResp); err != nil {
		t.Fatal(err)
	}
	if !httpResp.OK || httpResp.Item.Status != "done" || httpResp.Item.LastDecision != "out_of_scope" {
		t.Fatalf("expected out_of_scope to archive todo done, got %+v", httpResp.Item)
	}

	// 3. List feedback history via both Agent API and Browser HTTP
	listRaw, err := h.Invoke(ctx, "todos.feedback.list", map[string]any{"limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	listMap := listRaw.(map[string]any)
	if listMap["total"] != 2 {
		t.Fatalf("expected 2 feedback records, got %+v", listMap)
	}

	reqList := httptest.NewRequest(http.MethodGet, "/api/v1/todos/feedback?decision=out_of_scope", nil)
	wList := httptest.NewRecorder()
	settingsH.ServeHTTP(wList, reqList)
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), todo2.ID) {
		t.Fatalf("GET /api/v1/todos/feedback failed: status=%d body=%s", wList.Code, wList.Body.String())
	}
}
