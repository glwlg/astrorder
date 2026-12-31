package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/bastionssh"
	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/learning"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/websentinel"
	"astrorder.dev/app-server/internal/workspacewatch"
)

type stubNoosphereEventPub struct {
	mu     sync.Mutex
	events []struct {
		EventType string
		Data      map[string]any
	}
}

func (p *stubNoosphereEventPub) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, struct {
		EventType string
		Data      map[string]any
	}{EventType: eventType, Data: data})
	return nil
}

func (p *stubNoosphereEventPub) find(eventType string) (map[string]any, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, ev := range p.events {
		if ev.EventType == eventType {
			return ev.Data, true
		}
	}
	return nil, false
}

type allowTestBrowserAuth struct{}

func (allowTestBrowserAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

func openConnectorsTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	if err := st.SetPreference(context.Background(), store.PrefPluginsEnabled, map[string]any{
		PluginNoosphere: true,
	}, true); err != nil {
		_ = st.Close()
		t.Fatalf("enable %s: %v", PluginNoosphere, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestNoosphereConnectorsRegistrationAndHTTPDiscovery(t *testing.T) {
	st := openConnectorsTestStore(t)
	handler := NewHandler(Options{
		Config: testConfig(),
		Store:  st,
	})
	if closer, ok := handler.(interface{ Close(context.Context) error }); ok {
		t.Cleanup(func() { _ = closer.Close(context.Background()) })
	}

	rec := request(t, handler, http.MethodGet, "/api/v1/noosphere/connectors", nil, map[string]string{
		"Authorization": "Bearer browser-secret",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/noosphere/connectors status=%d body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Items []noosphere.ConnectorInfo `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode connectors response: %v (body=%s)", err, rec.Body.String())
	}

	expectedOrder := []string{
		"web_sentinel",
		"gitlab_ci",
		"im_bridge",
		"bastion_ssh",
		"todos",
		"meetings",
		"learning_radar",
		"workspace_watch",
	}
	if len(resp.Items) != len(expectedOrder) {
		t.Fatalf("expected %d connectors, got %d: %+v", len(expectedOrder), len(resp.Items), resp.Items)
	}

	byID := map[string]noosphere.ConnectorInfo{}
	for i, wantID := range expectedOrder {
		got := resp.Items[i]
		if got.ID != wantID {
			t.Fatalf("connector[%d].ID = %q, want %q", i, got.ID, wantID)
		}
		if strings.TrimSpace(got.Name) == "" || strings.TrimSpace(got.Icon) == "" {
			t.Fatalf("connector %q missing name or icon: %+v", got.ID, got)
		}
		if len(got.Resources) == 0 {
			t.Fatalf("connector %q expected at least 1 resource", got.ID)
		}
		byID[got.ID] = got
	}

	// Spot-check key resource IDs specified for todos, meetings, learning_radar
	todosIDs := map[string]bool{}
	for _, r := range byID["todos"].Resources {
		todosIDs[r.ID] = true
	}
	if !todosIDs["personal"] || !todosIDs["meeting"] {
		t.Fatalf("todos resources missing personal/meeting: %+v", byID["todos"].Resources)
	}
	if byID["meetings"].Resources[0].ID != "all" {
		t.Fatalf("meetings resource[0].ID = %q, want 'all'", byID["meetings"].Resources[0].ID)
	}
	if byID["learning_radar"].Resources[0].ID != "all" {
		t.Fatalf("learning_radar resource[0].ID = %q, want 'all'", byID["learning_radar"].Resources[0].ID)
	}
}

func TestWebSentinelConnectorCatalogAndExecuteRemoteAction(t *testing.T) {
	ctx := context.Background()
	st := openConnectorsTestStore(t)
	gate := NewPluginGate(st, 0)

	wsSvc := websentinel.NewService(websentinel.Options{
		Store: st,
	})
	rule := websentinel.WatchRuleCatalogEntry{
		ID:                   "rule_oa_approvals",
		Name:                 "OA 待审批中心",
		Enabled:              true,
		TargetURL:            "https://oa.internal/todo",
		URLPattern:           "https://oa.internal/*",
		CaptureMode:          "dom",
		AuthRedirectPatterns: "sso.internal/login",
		Subtypes: []websentinel.WatchDrilldownProfile{
			{
				ID:   "leave",
				Name: "请假单",
				Actions: []websentinel.SentinelActionTemplate{
					{
						ID:            "approve",
						Label:         "同意审批",
						Kind:          "dom_steps",
						Style:         "primary",
						SupportsInput: true,
						InputSelector: "textarea#comment",
						DefaultInput:  "同意",
						Steps: []websentinel.ActionStep{
							{Type: "fill", Selector: "textarea#comment", ValueFrom: "user_input"},
							{Type: "click", Selector: "button.btn-approve"},
						},
					},
					{
						ID:            "reject",
						Label:         "退回",
						Kind:          "dom_steps",
						Style:         "danger",
						HighRisk:      true,
						RequiresInput: true,
						Steps: []websentinel.ActionStep{
							{Type: "click", Selector: "button.btn-reject"},
						},
					},
				},
			},
		},
	}
	if err := wsSvc.SaveRuleCatalog(ctx, []websentinel.WatchRuleCatalogEntry{rule}); err != nil {
		t.Fatalf("SaveRuleCatalog: %v", err)
	}

	nooH := noosphere.NewHandler(noosphere.Options{Store: st})
	registerNoosphereConnectors(nooH, noosphereConnectorDeps{
		Store:       st,
		PluginGate:  gate,
		WebSentinel: wsSvc,
	})

	conn, ok := nooH.GetConnector("web_sentinel")
	if !ok {
		t.Fatal("web_sentinel connector not registered")
	}

	// 1. Info lists synced rule, subtype actions, ExecPayload, and wildcard "*"
	info := conn.Info(ctx)
	if !info.Available || info.Icon != "radar" || len(info.Resources) != 2 {
		t.Fatalf("unexpected web_sentinel Info: %+v", info)
	}
	resOA := info.Resources[0]
	if resOA.ID != "rule_oa_approvals" || len(resOA.Subtypes) != 1 || len(resOA.Subtypes[0].Actions) != 2 {
		t.Fatalf("unexpected OA resource: %+v", resOA)
	}
	approveOpt := resOA.Subtypes[0].Actions[0]
	if approveOpt.ID != "approve" || len(approveOpt.ExecPayload) == 0 {
		t.Fatalf("expected ExecPayload preserved on approve option: %+v", approveOpt)
	}
	if approveOpt.ExecPayload["kind"] != "dom_steps" || approveOpt.ExecPayload["auth_redirect_patterns"] != "sso.internal/login" {
		t.Fatalf("unexpected ExecPayload contents: %+v", approveOpt.ExecPayload)
	}

	// 2. ExecuteAction when extension is offline returns clean extension_offline result
	offlineRes, err := conn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_approvals",
		SubtypeID:   "leave",
		ItemID:      "oa-1001",
		ItemTitle:   "张三请假审批",
		SourceURL:   "https://oa.internal/detail/1001",
		Option:      approveOpt,
		UserInput:   "同意年假",
	})
	if err != nil {
		t.Fatalf("ExecuteAction offline returned error: %v", err)
	}
	if offlineRes.OK || offlineRes.ErrorCode != "extension_offline" {
		t.Fatalf("expected extension_offline, got %+v", offlineRes)
	}

	// 3. Simulate online extension polling and completing execute_action
	wsSvc.RecordExtensionHeartbeat([]websentinel.BrowserTabSummary{{ID: 1, Title: "OA", URL: "https://oa.internal/todo", Active: true}})
	var capturedPayload map[string]any
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		cmds := wsSvc.PollCommands(ctx, 2*time.Second)
		if len(cmds) != 1 {
			return
		}
		capturedPayload = cmds[0].Payload
		_ = wsSvc.CompleteRemoteCommand(websentinel.RemoteCommandResult{
			CommandID: cmds[0].ID,
			OK:        true,
			Data: map[string]any{
				"detail":         "OA 审批已提交",
				"page_url":       "https://oa.internal/detail/1001?done=1",
				"screenshot_url": "/api/v1/attachments/shot_oa_1",
			},
		})
	}()
	time.Sleep(30 * time.Millisecond)

	execRes, err := conn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_approvals",
		SubtypeID:   "leave",
		ItemID:      "oa-1001",
		ItemTitle:   "张三请假审批",
		SourceURL:   "https://oa.internal/detail/1001",
		Option:      approveOpt,
		UserInput:   "同意年假",
	})
	<-pollDone
	if err != nil {
		t.Fatalf("ExecuteAction online returned error: %v", err)
	}
	if !execRes.OK || execRes.Detail != "OA 审批已提交" || execRes.PageURL != "https://oa.internal/detail/1001?done=1" || execRes.ScreenshotURL != "/api/v1/attachments/shot_oa_1" {
		t.Fatalf("unexpected ExecuteAction online result: %+v", execRes)
	}
	if capturedPayload == nil || capturedPayload["user_input"] != "同意年假" || capturedPayload["auth_redirect_patterns"] != "sso.internal/login" {
		t.Fatalf("unexpected remote command payload: %+v", capturedPayload)
	}

	// 4. Fallback catalog lookup when ExecPayload is omitted
	pollDone2 := make(chan struct{})
	go func() {
		defer close(pollDone2)
		cmds := wsSvc.PollCommands(ctx, 2*time.Second)
		if len(cmds) != 1 {
			return
		}
		_ = wsSvc.CompleteRemoteCommand(websentinel.RemoteCommandResult{
			CommandID: cmds[0].ID,
			OK:        true,
			Data:      map[string]any{"detail": "已通过目录回查执行"},
		})
	}()
	time.Sleep(30 * time.Millisecond)

	fallbackRes, err := conn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa_approvals",
		SubtypeID:   "leave",
		ItemID:      "oa-1002",
		Option:      noosphere.DecisionOptionSpec{ID: "approve", Label: "同意审批"},
		UserInput:   "同意",
	})
	<-pollDone2
	if err != nil || !fallbackRes.OK {
		t.Fatalf("fallback catalog lookup ExecuteAction failed: res=%+v err=%v", fallbackRes, err)
	}

	// 5. Plugin disabled marks Available=false while still listing synced rules
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{websentinel.PluginID: false}, true); err != nil {
		t.Fatalf("disable web-sentinel plugin pref: %v", err)
	}
	gate.Invalidate()
	disabledInfo := conn.Info(ctx)
	if disabledInfo.Available || disabledInfo.UnavailableReason == "" || len(disabledInfo.Resources) != 2 {
		t.Fatalf("expected disabled web_sentinel with synced rules still listed, got %+v", disabledInfo)
	}
}

func TestAllOtherSevenConnectorsInfoAndExecuteAction(t *testing.T) {
	ctx := context.Background()
	st := openConnectorsTestStore(t)
	pub := &stubNoosphereEventPub{}

	// Seed a project for gitlab_ci
	if _, err := st.UpsertProject(ctx, map[string]any{
		"source_id":    "local",
		"project_id":   "proj-billing",
		"project_name": "billing-api",
		"workspace":    "/work/billing-api",
		"updated_at":   time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("UpsertProject: %v", err)
	}

	// Fake Telegram server for im_bridge
	var imMu sync.Mutex
	var imSentTexts []string
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			imMu.Lock()
			if txt, ok := body["text"].(string); ok {
				imSentTexts = append(imSentTexts, txt)
			}
			imMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
	}))
	defer tgSrv.Close()

	imSvc := imbridge.NewService(imbridge.Options{
		Store:      st,
		HTTPClient: tgSrv.Client(),
		EventPub:   pub,
	})
	defer func() { _ = imSvc.Close(context.Background()) }()
	enabled := true
	apiBase := tgSrv.URL
	tok := "12345:test-token"
	chatID := "998877"
	if err := imSvc.UpdateTelegramConfig(ctx, imbridge.TelegramConfigUpdate{
		Enabled:       &enabled,
		APIBaseURL:    &apiBase,
		BotToken:      &tok,
		DefaultChatID: &chatID,
	}); err != nil {
		t.Fatalf("UpdateTelegramConfig: %v", err)
	}

	// Real Bastion SSH service with registered client session
	bastionSvc := bastionssh.NewService(bastionssh.Options{
		Store:    st,
		DataDir:  t.TempDir(),
		EventPub: pub,
	})
	defer bastionSvc.Close()
	bastionSess, _, err := bastionSvc.RegisterClientSession(bastionssh.ClientRegisterRequest{
		ClientType: bastionssh.ClientXshell,
		Title:      "prod-db-01",
		Host:       "10.0.0.11",
		Username:   "ops",
	})
	if err != nil {
		t.Fatalf("RegisterClientSession: %v", err)
	}

	// Real WorkspaceWatch service with 1 watch rule
	watchDir := t.TempDir()
	wsWatchSvc := workspacewatch.NewService(workspacewatch.Options{
		Store:    st,
		EventPub: pub,
	})
	watchRule, err := wsWatchSvc.Add(ctx, workspacewatch.AddRequest{
		Name:        "合同归档目录",
		Path:        watchDir,
		ProjectName: "legal-docs",
	})
	if err != nil {
		t.Fatalf("workspacewatch.Add: %v", err)
	}

	// Seed 1 personal todo + 1 meeting with 1 open action item
	todoItem, err := settingsapi.CreateTodo(ctx, st, settingsapi.OfficeTodoItem{
		Text:       "提交季度预算审批",
		Priority:   "high",
		ProjectKey: "finance",
	})
	if err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}
	if err := st.SetPreference(ctx, meetings.PrefMeetingsRecords, []meetings.MeetingRecord{
		{
			ID:          "mtg_test_1",
			Title:       "周度架构评审",
			MeetingDate: "2026-12-09",
			Summary:     "明确 Q1 微服务拆分边界",
			ActionItems: []meetings.MeetingActionItem{
				{
					ID:        "act_test_1",
					MeetingID: "mtg_test_1",
					Text:      "输出接口变更文档",
					Status:    "open",
					Priority:  "high",
				},
			},
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}, true); err != nil {
		t.Fatalf("seed meetings pref: %v", err)
	}

	// Track concierge delegations
	var delMu sync.Mutex
	var delegated []concierge.DelegateRequest
	mockDelegate := func(_ context.Context, req concierge.DelegateRequest) (concierge.DelegateResult, error) {
		delMu.Lock()
		delegated = append(delegated, req)
		n := len(delegated)
		delMu.Unlock()
		return concierge.DelegateResult{
			AgentID:    "codex",
			SessionID:  "sess_" + req.RealmID,
			SessionKey: "codex::sess_mock_" + string(rune('0'+n)),
			Workspace:  req.Workspace,
		}, nil
	}

	nooH := noosphere.NewHandler(noosphere.Options{Store: st})
	registerNoosphereConnectors(nooH, noosphereConnectorDeps{
		Store:             st,
		NoosphereRepo:     nooH.Repository(),
		IMBridge:          imSvc,
		BastionSSH:        bastionSvc,
		WorkspaceWatch:    wsWatchSvc,
		ConciergeDelegate: mockDelegate,
		EventPub:          pub,
	})

	// --- 1. gitlab_ci ---
	glConn, _ := nooH.GetConnector("gitlab_ci")
	glInfo := glConn.Info(ctx)
	if !glInfo.Available || len(glInfo.Resources) < 2 || glInfo.Resources[0].ID != "billing-api" {
		t.Fatalf("unexpected gitlab_ci Info: %+v", glInfo)
	}
	glRes, err := glConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "gitlab_ci",
		ResourceID:  "billing-api",
		ItemID:      "98765",
		ItemTitle:   "GitLab CI 失败 · billing-api",
		SourceURL:   "https://gitlab.local/billing-api/-/pipelines/98765",
		Option:      noosphere.DecisionOptionSpec{ID: "dispatch_fix", Label: "派 Agent 排查修复"},
		UserInput:   "重点检查超时单测",
		Metadata: map[string]any{
			"project_name": "billing-api",
			"detail_fields": map[string]string{
				"分支":    "main",
				"阶段/任务": "test",
			},
		},
	})
	if err != nil || !glRes.OK || glRes.SessionKey == "" {
		t.Fatalf("gitlab_ci dispatch_fix failed: res=%+v err=%v", glRes, err)
	}

	// --- 2. im_bridge ---
	imConn, _ := nooH.GetConnector("im_bridge")
	imInfo := imConn.Info(ctx)
	if !imInfo.Available || len(imInfo.Resources) < 3 {
		t.Fatalf("unexpected im_bridge Info: %+v", imInfo)
	}
	imEmptyRes, _ := imConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "im_bridge",
		ResourceID:  "telegram",
		Option:      noosphere.DecisionOptionSpec{ID: "reply_im", Label: "发送回复"},
		UserInput:   "",
	})
	if imEmptyRes.OK || imEmptyRes.ErrorCode != "input_required" {
		t.Fatalf("expected input_required on empty reply_im, got %+v", imEmptyRes)
	}
	imRes, err := imConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "im_bridge",
		ResourceID:  "998877",
		SubtypeID:   "telegram",
		Option:      noosphere.DecisionOptionSpec{ID: "reply_im", Label: "发送回复"},
		UserInput:   "收到，下午三点同步进度",
	})
	if err != nil || !imRes.OK {
		t.Fatalf("im_bridge reply_im failed: res=%+v err=%v", imRes, err)
	}
	imMu.Lock()
	gotIM := append([]string(nil), imSentTexts...)
	imMu.Unlock()
	if len(gotIM) != 1 || gotIM[0] != "收到，下午三点同步进度" {
		t.Fatalf("expected Telegram sendMessage text, got %v", gotIM)
	}

	// --- 3. bastion_ssh ---
	bConn, _ := nooH.GetConnector("bastion_ssh")
	bInfo := bConn.Info(ctx)
	if !bInfo.Available || len(bInfo.Resources) < 2 || bInfo.Resources[0].ID != bastionSess.ID {
		t.Fatalf("unexpected bastion_ssh Info: %+v", bInfo)
	}
	// Spawn real pending approval by executing a write command in a goroutine, then reject via connector!
	agentExecDone := make(chan error, 1)
	go func() {
		_, execErr := bastionSvc.ExecuteForAgent(ctx, bastionSess.ID, "systemctl restart nginx", "codex", 10)
		agentExecDone <- execErr
	}()
	var pendingID string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if items := bastionSvc.ListPendingApprovals(); len(items) > 0 {
			pendingID = items[0].ID
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if pendingID == "" {
		t.Fatal("expected pending bastion approval to be created")
	}
	bRejRes, err := bConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "bastion_ssh",
		ResourceID:  bastionSess.ID,
		ItemID:      pendingID,
		Option:      noosphere.DecisionOptionSpec{ID: "reject_cmd", Label: "拒绝"},
		Metadata:    map[string]any{"approval_id": pendingID},
	})
	if err != nil || !bRejRes.OK {
		t.Fatalf("bastion_ssh reject_cmd failed: res=%+v err=%v", bRejRes, err)
	}
	select {
	case execErr := <-agentExecDone:
		if execErr == nil || !strings.Contains(execErr.Error(), "拒绝") {
			t.Fatalf("expected ExecuteForAgent rejected error, got %v", execErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for bastion ExecuteForAgent to unblock after rejection")
	}
	bDiagRes, err := bConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "bastion_ssh",
		ResourceID:  bastionSess.ID,
		ItemTitle:   "prod-db-01 磁盘告警",
		Option:      noosphere.DecisionOptionSpec{ID: "readonly_diag", Label: "派 Agent 只读排障"},
		UserInput:   "只看 df -h 和慢日志",
	})
	if err != nil || !bDiagRes.OK || bDiagRes.SessionKey == "" {
		t.Fatalf("bastion_ssh readonly_diag failed: res=%+v err=%v", bDiagRes, err)
	}

	// --- 4. todos ---
	tConn, _ := nooH.GetConnector("todos")
	tInfo := tConn.Info(ctx)
	if !tInfo.Available || len(tInfo.Resources) != 2 {
		t.Fatalf("unexpected todos Info: %+v", tInfo)
	}
	snoozeRes, err := tConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "todos",
		ResourceID:  "personal",
		ItemID:      todoItem.ID,
		ItemTitle:   todoItem.Text,
		Option:      noosphere.DecisionOptionSpec{ID: "snooze_tomorrow", Label: "延期至明日"},
	})
	if err != nil || !snoozeRes.OK {
		t.Fatalf("todos snooze_tomorrow failed: res=%+v err=%v", snoozeRes, err)
	}
	wantTomorrow := time.Now().AddDate(0, 0, 1).Format("2006-01-02")
	todosAfterSnooze, _, _ := settingsapi.ListTodos(ctx, st)
	if len(todosAfterSnooze) != 1 || todosAfterSnooze[0].DueDate != wantTomorrow || todosAfterSnooze[0].ReminderAt == "" {
		t.Fatalf("expected snoozed todo due=%s with reminder, got %+v", wantTomorrow, todosAfterSnooze)
	}
	compRes, err := tConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "todos",
		ResourceID:  "personal",
		ItemID:      todoItem.ID,
		Option:      noosphere.DecisionOptionSpec{ID: "complete_todo", Label: "标为完成"},
	})
	if err != nil || !compRes.OK {
		t.Fatalf("todos complete_todo failed: res=%+v err=%v", compRes, err)
	}
	todosAfterDone, openCnt, _ := settingsapi.ListTodos(ctx, st)
	if openCnt != 0 || todosAfterDone[0].Status != "done" {
		t.Fatalf("expected personal todo marked done, got open=%d items=%+v", openCnt, todosAfterDone)
	}
	// Complete meeting action item through todos connector
	compMtgActRes, err := tConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		ConnectorID: "todos",
		ResourceID:  "meeting",
		ItemID:      "act_test_1",
		Option:      noosphere.DecisionOptionSpec{ID: "complete_todo", Label: "标为完成"},
	})
	if err != nil || !compMtgActRes.OK {
		t.Fatalf("todos complete_todo on meeting action item failed: res=%+v err=%v", compMtgActRes, err)
	}
	_, openMtgActs, _ := meetings.ListActionItems(ctx, st, "open")
	if openMtgActs != 0 {
		t.Fatalf("expected 0 open meeting action items, got %d", openMtgActs)
	}
	todoDispRes, err := tConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "todos",
		ResourceID:  "personal",
		ItemTitle:   "梳理季度 OKR 草案",
		Option:      noosphere.DecisionOptionSpec{ID: "dispatch_agent", Label: "派 Agent 处理"},
	})
	if err != nil || !todoDispRes.OK || todoDispRes.SessionKey == "" {
		t.Fatalf("todos dispatch_agent failed: res=%+v err=%v", todoDispRes, err)
	}

	// --- 5. meetings ---
	mConn, _ := nooH.GetConnector("meetings")
	mInfo := mConn.Info(ctx)
	if !mInfo.Available || len(mInfo.Resources) != 1 || mInfo.Resources[0].ID != "all" {
		t.Fatalf("unexpected meetings Info: %+v", mInfo)
	}
	claimRes, err := mConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "meetings",
		ResourceID:  "all",
		ItemID:      "mtg_test_1",
		ItemTitle:   "跟进架构评审遗留接口",
		Option:      noosphere.DecisionOptionSpec{ID: "claim_todo", Label: "认领为待办"},
		UserInput:   "周五前确认",
	})
	if err != nil || !claimRes.OK {
		t.Fatalf("meetings claim_todo failed: res=%+v err=%v", claimRes, err)
	}
	_, openAfterClaim, _ := settingsapi.ListTodos(ctx, st)
	if openAfterClaim != 1 {
		t.Fatalf("expected 1 newly claimed open todo, got %d", openAfterClaim)
	}
	saveMtgMemRes, err := mConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "meetings",
		ResourceID:  "all",
		ItemID:      "mtg_test_1",
		ItemTitle:   "周度架构评审纪要",
		Option:      noosphere.DecisionOptionSpec{ID: "save_memory", Label: "沉淀进识海记忆"},
		UserInput:   "核心账务模块独立演进",
	})
	if err != nil || !saveMtgMemRes.OK {
		t.Fatalf("meetings save_memory failed: res=%+v err=%v", saveMtgMemRes, err)
	}

	// --- 6. learning_radar ---
	lConn, _ := nooH.GetConnector("learning_radar")
	lInfo := lConn.Info(ctx)
	if !lInfo.Available || len(lInfo.Resources) != 1 || lInfo.Resources[0].ID != "all" {
		t.Fatalf("unexpected learning_radar Info: %+v", lInfo)
	}
	saveLearnMemRes, err := lConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "learning_radar",
		ResourceID:  "all",
		ItemID:      "topic_1",
		ItemTitle:   "Go SQLite WAL 并发写入锁优化",
		SourceURL:   "https://example.local/sqlite-wal",
		Option:      noosphere.DecisionOptionSpec{ID: "save_memory", Label: "沉淀进识海记忆"},
		UserInput:   "适用于 App Server 高并发事件写入",
	})
	if err != nil || !saveLearnMemRes.OK {
		t.Fatalf("learning_radar save_memory failed: res=%+v err=%v", saveLearnMemRes, err)
	}
	deepReadRes, err := lConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "learning_radar",
		ResourceID:  "all",
		ItemID:      "topic_1",
		ItemTitle:   "Go SQLite WAL 并发写入锁优化",
		Option:      noosphere.DecisionOptionSpec{ID: "deep_read", Label: "派 Agent 深度精读"},
		UserInput:   "对比 busy_timeout 与单写锁",
	})
	if err != nil || !deepReadRes.OK || deepReadRes.SessionKey == "" {
		t.Fatalf("learning_radar deep_read failed: res=%+v err=%v", deepReadRes, err)
	}

	// Verify both saved memories exist in realm_work
	mems, err := nooH.Repository().ListMemories(ctx, "realm_work", 50)
	if err != nil {
		t.Fatalf("ListMemories: %v", err)
	}
	foundMtgMem, foundLearnMem := false, false
	for _, m := range mems {
		if m.Provenance.SourceType == "meeting" && strings.Contains(m.Title, "周度架构评审") {
			foundMtgMem = true
		}
		if m.Provenance.SourceType == "learning_radar" && strings.Contains(m.Title, "SQLite WAL") {
			foundLearnMem = true
		}
	}
	if !foundMtgMem || !foundLearnMem {
		t.Fatalf("expected meeting and learning memories in realm_work, got foundMtg=%v foundLearn=%v", foundMtgMem, foundLearnMem)
	}

	// --- 7. workspace_watch ---
	wConn, _ := nooH.GetConnector("workspace_watch")
	wInfo := wConn.Info(ctx)
	if !wInfo.Available || len(wInfo.Resources) < 2 || wInfo.Resources[0].ID != watchRule.ID {
		t.Fatalf("unexpected workspace_watch Info: %+v", wInfo)
	}
	wRes, err := wConn.ExecuteAction(ctx, noosphere.ActionExecutionRequest{
		RealmID:     "realm_work",
		ConnectorID: "workspace_watch",
		ResourceID:  watchRule.ID,
		ItemTitle:   "合同归档目录 · 2026-NDA.docx",
		Option:      noosphere.DecisionOptionSpec{ID: "analyze_change", Label: "派 Agent 分析变更"},
		UserInput:   "核查违约金条款变化",
		Metadata: map[string]any{
			"detail_fields": map[string]string{
				"文件路径": "2026-NDA.docx",
				"变更类型": "modified",
			},
		},
	})
	if err != nil || !wRes.OK || wRes.SessionKey == "" {
		t.Fatalf("workspace_watch analyze_change failed: res=%+v err=%v", wRes, err)
	}
}

func TestNoosphereFlagshipEvaluatorSafeLLMAndGuardrails(t *testing.T) {
	ctx := context.Background()
	st := openConnectorsTestStore(t)
	nooH := noosphere.NewHandler(noosphere.Options{Store: st})
	repo := nooH.Repository()
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	// 1. Unconfigured helper model falls back gracefully with error
	evalFn := newNoosphereFlagshipEvaluator(st, repo, nil, nil)
	if _, err := evalFn(ctx, noosphere.FlagshipEvalRequest{
		RealmID: "realm_work",
		Title:   "测试工单",
	}); err == nil {
		t.Fatal("expected error when helper LLM is unconfigured")
	}

	// 2. Unmasked external provider is strictly blocked on sensitive realm_work
	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "ext-unmasked",
		DefaultModel:      "gpt-external",
		Providers: []aiprovider.Provider{
			{
				ID:       "ext-unmasked",
				Name:     "External Unmasked",
				Protocol: "openai",
				BaseURL:  "https://api.external.invalid/v1",
				APIKey:   "sk-test",
				Models:   []string{"gpt-external"},
				Enabled:  true,
			},
		},
	}); err != nil {
		t.Fatalf("SaveConfig external: %v", err)
	}
	if _, err := evalFn(ctx, noosphere.FlagshipEvalRequest{
		RealmID: "realm_work",
		Title:   "内部核心数据审批",
	}); err == nil || !strings.Contains(err.Error(), "blocked") {
		t.Fatalf("expected sensitivity block error on unmasked external provider, got %v", err)
	}

	// 3. Verified safe private loopback flagship LLM receives enriched prompt & returns sanitized FlagshipEvalResult
	var receivedSystem, receivedUser string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		for _, m := range payload.Messages {
			if m.Role == "system" {
				receivedSystem = m.Content
			} else if m.Role == "user" {
				receivedUser = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "flagship-local-72b",
			"choices": [{
				"finish_reason": "stop",
				"message": {
					"role": "assistant",
					"content": "{\"recommended_option_id\":\"approve\",\"recommended_action\":\"approve\",\"confidence\":0.93,\"scope_relevance\":\"out_of_scope\",\"recommendation\":\"依据职责边界准则与过往纠偏，非主责常规发布可放行\",\"draft_input\":\"同意，按规范执行\",\"draft_reason\":\"合规常规变更\",\"matched_principles\":[\"非主责常规流程轻量放行\",\"编造的不存在原则\"],\"triggered_redlines\":[]}"
				}
			}]
		}`))
	}))
	defer mockLLM.Close()

	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "local-flagship",
		DefaultModel:      "flagship-local-72b",
		Providers: []aiprovider.Provider{
			{
				ID:       "local-flagship",
				Name:     "Local Flagship",
				Protocol: "openai",
				BaseURL:  mockLLM.URL + "/v1",
				Models:   []string{"flagship-local-72b"},
				Enabled:  true,
			},
		},
	}); err != nil {
		t.Fatalf("SaveConfig local: %v", err)
	}

	evalFn = newNoosphereFlagshipEvaluator(st, repo, mockLLM.Client(), nil)
	res, err := evalFn(ctx, noosphere.FlagshipEvalRequest{
		RealmID:     "realm_work",
		RealmName:   "工作",
		Title:       "外围报表系统常规版本发布",
		Summary:     "已完成测试回归与安全扫描",
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		SubtypeName: "发布审批",
		DetailFields: map[string]string{
			"系统": "报表平台",
		},
		Options: []noosphere.DecisionOptionSpec{
			{ID: "approve", Label: "同意发布", Style: "primary", SupportsInput: true},
			{ID: "reject", Label: "退回", Style: "danger", HighRisk: true},
		},
		Principles: []noosphere.Principle{
			{ID: "p1", Category: "redline", Title: "禁止跳过安全扫描直接上线", Statement: "所有生产发布必须通过安全扫描", Active: true},
			{ID: "p2", Category: "boundary", Title: "非主责常规流程轻量放行", Statement: "外围系统合规审批不卡流程", Active: true},
		},
		RecentCases: []noosphere.DecisionCase{
			{
				ItemTitle:       "报表平台上周例行发版",
				UserOptionID:    "approve",
				UserOptionLabel: "同意发布",
				UserReason:      "外围常规发版直接放行即可",
				Agreed:          false,
			},
		},
		FastEval: &noosphere.FlagshipFastHint{
			RecommendedAction: "review",
			Confidence:        0.61,
			Recommendation:    "置信度不足需复核",
		},
		EscalateReasons: []string{"low_confidence", "unseen_subtype"},
	})
	if err != nil {
		t.Fatalf("FlagshipEvaluator failed: %v", err)
	}
	if res.RecommendedOptionID != "approve" || res.RecommendedOptionLabel != "同意发布" || res.Confidence < 0.9 || res.DraftInput != "同意，按规范执行" {
		t.Fatalf("unexpected flagship result: %+v", res)
	}
	if res.Model != "flagship-local-72b" || res.SecurityChannel != "masked_gateway" {
		t.Fatalf("unexpected flagship model/channel: %+v", res)
	}
	// Fabricated principle must be filtered out!
	if len(res.MatchedPrinciples) != 1 || res.MatchedPrinciples[0] != "非主责常规流程轻量放行" {
		t.Fatalf("expected fabricated principle stripped, got %v", res.MatchedPrinciples)
	}
	if !strings.Contains(receivedSystem, "外围常规发版直接放行即可") || !strings.Contains(receivedUser, "low_confidence") {
		t.Fatalf("expected override precedent and fast escalation hint in flagship prompts")
	}
}

func TestSubsystemEventHubSignalEmissions(t *testing.T) {
	ctx := context.Background()
	st := openConnectorsTestStore(t)
	hub := application.NewEventHub(st)
	ch, unsub := hub.Subscribe()
	defer unsub()

	collectUntil := func(wantType string) *store.Event {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case ev := <-ch:
				if ev != nil && ev.Type == wantType {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for EventHub event %q", wantType)
			}
		}
	}

	// 1. meetings -> "meeting.completed"
	mtgH := meetings.NewHandler(meetings.Options{
		Store:      st,
		Authorizer: allowTestBrowserAuth{},
		EventPub:   hub,
	})
	mtgBody, _ := json.Marshal(meetings.MeetingRecord{
		Title:      "季度复盘会",
		Summary:    "确定下一阶段核心交付节奏",
		ProjectKey: "astrorder",
	})
	mtgRec := httptest.NewRecorder()
	mtgH.ServeHTTP(mtgRec, httptest.NewRequest(http.MethodPost, meetings.BasePath, bytes.NewReader(mtgBody)))
	if mtgRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/meetings status=%d body=%s", mtgRec.Code, mtgRec.Body.String())
	}
	mtgEv := collectUntil("meeting.completed")
	if mtgEv.Data["title"] != "季度复盘会" {
		t.Fatalf("unexpected meeting.completed event payload: %+v", mtgEv.Data)
	}

	// 2. learning -> "learning.item.scored"
	learnSvc := learning.NewService(learning.Options{
		Store:      st,
		Authorizer: allowTestBrowserAuth{},
		Publisher:  hub,
	})
	if _, err := learnSvc.IngestFromAgent(ctx, learning.IngestRequest{
		Summary: "发现 1 个高优主题",
		Topics: []learning.IngestTopicInput{
			{
				Title:       "Go Context 取消传播机制",
				Category:    "blackbox_code",
				Priority:    "high",
				WhyNow:      "多处异步任务出现上下文泄露风险",
				ProjectName: "astrorder",
			},
		},
	}); err != nil {
		t.Fatalf("learning IngestFromAgent: %v", err)
	}
	learnEv := collectUntil("learning.item.scored")
	if learnEv.Data["title"] != "Go Context 取消传播机制" {
		t.Fatalf("unexpected learning.item.scored event payload: %+v", learnEv.Data)
	}
}

func TestStartupOrderMigratesWebSentinelAfterRegistration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := openConnectorsTestStore(t)

	// Pre-seed a synced OA rule in web-sentinel's KV store BEFORE NewHandler starts.
	seedWS := websentinel.NewService(websentinel.Options{Store: st})
	if err := seedWS.SaveRuleCatalog(ctx, []websentinel.WatchRuleCatalogEntry{
		{
			ID:      "rule_oa_startup",
			Name:    "OA 待审批流程",
			Enabled: true,
		},
	}); err != nil {
		t.Fatalf("seed SaveRuleCatalog: %v", err)
	}

	handler := NewHandler(Options{
		Context: ctx,
		Config:  testConfig(),
		Store:   st,
	})
	if closer, ok := handler.(interface{ Close(context.Context) error }); ok {
		t.Cleanup(func() { _ = closer.Close(context.Background()) })
	}

	// Because Start() now runs AFTER registerNoosphereConnectors, startup migration must detect rule_oa_startup!
	deadline := time.Now().Add(3 * time.Second)
	var found bool
	for time.Now().Before(deadline) {
		rec := request(t, handler, http.MethodGet, "/api/v1/noosphere/mounts?realm_id=realm_work", nil, map[string]string{
			"Authorization": "Bearer browser-secret",
		})
		if rec.Code == http.StatusOK {
			var resp struct {
				Items []noosphere.ToolMount `json:"items"`
			}
			if json.Unmarshal(rec.Body.Bytes(), &resp) == nil {
				for _, m := range resp.Items {
					if m.ConnectorID == "web_sentinel" && m.ResourceID == "rule_oa_startup" {
						found = true
						break
					}
				}
			}
		}
		if found {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !found {
		t.Fatal("expected startup EnsureDefaultMountsMigrated to auto-migrate web_sentinel OA rule after connector registration")
	}
}

func TestFlagshipEvaluatorEndToEndOnFlagshipMount(t *testing.T) {
	ctx := context.Background()
	st := openConnectorsTestStore(t)

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model": "flagship-e2e",
			"choices": [{
				"finish_reason": "stop",
				"message": {
					"role": "assistant",
					"content": "{\"recommended_option_id\":\"approve\",\"recommended_action\":\"approve\",\"confidence\":0.94,\"scope_relevance\":\"related\",\"recommendation\":\"旗舰推理复核通过，可正常放行\",\"draft_input\":\"同意\",\"draft_reason\":\"合规\"}"
				}
			}]
		}`))
	}))
	defer mockLLM.Close()

	if _, err := aiprovider.SaveConfig(ctx, st, aiprovider.Config{
		DefaultProviderID: "local-flagship-e2e",
		DefaultModel:      "flagship-e2e",
		Providers: []aiprovider.Provider{
			{
				ID:       "local-flagship-e2e",
				Name:     "Local Flagship E2E",
				Protocol: "openai",
				BaseURL:  mockLLM.URL + "/v1",
				Models:   []string{"flagship-e2e"},
				Enabled:  true,
			},
		},
	}); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	nooH := noosphere.NewHandler(noosphere.Options{Store: st})
	nooH.SetFlagshipEvaluator(newNoosphereFlagshipEvaluator(st, nooH.Repository(), mockLLM.Client(), nil))

	mount, err := nooH.Repository().UpsertToolMount(ctx, noosphere.ToolMount{
		RealmID:       "realm_work",
		ConnectorID:   "web_sentinel",
		ResourceID:    "rule_oa",
		Enabled:       true,
		ReasoningTier: "flagship",
		AutonomyMode:  "manual",
	})
	if err != nil {
		t.Fatalf("UpsertToolMount: %v", err)
	}

	pack, created, err := nooH.Repository().CreatePreFlightPack(ctx, noosphere.CreatePreFlightRequest{
		RealmID:     "realm_work",
		MountID:     mount.ID,
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		ItemID:      "oa-e2e-1",
		Title:       "例行权限续期审批",
		Summary:     "申请延长只读查询权限 30 天",
		Options: []noosphere.DecisionOptionSpec{
			{ID: "approve", Label: "同意", Style: "primary", SupportsInput: true},
			{ID: "reject", Label: "退回", Style: "danger", HighRisk: true},
		},
	})
	if err != nil || !created {
		t.Fatalf("CreatePreFlightPack: err=%v created=%v", err, created)
	}
	if pack.ReasoningTier != "flagship" || pack.EvaluationMode != "flagship" || pack.RecommendedOptionID != "approve" || pack.EvaluationModel != "flagship-e2e" {
		t.Fatalf("expected flagship evaluation result on pack, got tier=%q mode=%q opt=%q model=%q",
			pack.ReasoningTier, pack.EvaluationMode, pack.RecommendedOptionID, pack.EvaluationModel)
	}
}

func TestBuildFlagshipPromptsUsesConnectorSpecificItemNoun(t *testing.T) {
	sys, user := buildFlagshipPrompts("路伟", noosphere.FlagshipEvalRequest{
		ConnectorID: "meetings",
		ResourceID:  "meetings",
		Title:       "数据治理对接会",
		Summary:     "讨论子企业派单与费用承担机制",
	})
	if !strings.Contains(sys, "对该【会议纪要】") {
		t.Fatalf("expected meeting-specific noun in flagship system prompt, got: %s", sys)
	}
	if !strings.Contains(user, "【待旗舰深度研判：会议纪要】") {
		t.Fatalf("expected meeting-specific header in flagship user prompt, got: %s", user)
	}
	if strings.Contains(user, "待旗舰深度预审工单") {
		t.Fatalf("meeting flagship prompt must not hardcode 工单 header: %s", user)
	}
}

func TestBuildFlagshipPromptsIncludesCaseDetailFieldsAndPreconditionWaitContract(t *testing.T) {
	sys, _ := buildFlagshipPrompts("路伟", noosphere.FlagshipEvalRequest{
		ConnectorID: "web_sentinel",
		ResourceID:  "rule_oa",
		Title:       "系统（网络）变更-商旅平台",
		Summary:     "申请开通数据库访问",
		DetailFields: map[string]string{
			"发起人":  "包桢",
			"流转意见": "包桢 · [开始 / 提交]",
		},
		RecentCases: []noosphere.DecisionCase{
			{
				ItemTitle:       "系统（网络）变更-旧单",
				DetailFields:    map[string]string{"流转意见": "高磊 · [同意]\n包桢 · [提交]"},
				UserOptionID:    "approve",
				UserOptionLabel: "同意",
				Agreed:          true,
			},
			{
				ItemTitle:       "系统（网络）变更-未会签单",
				DetailFields:    map[string]string{"流转意见": "包桢 · [开始 / 提交]"},
				UserOptionID:    "wait",
				UserOptionLabel: "暂缓等待",
				UserReason:      "等待其他小组长在流转意见中同意后再放行",
				Agreed:          false,
			},
		},
	})
	if !strings.Contains(sys, "precondition_met") || !strings.Contains(sys, "wait_condition") {
		t.Fatalf("expected precondition_met / wait_condition contract in flagship system prompt: %s", sys)
	}
	if !strings.Contains(sys, "流转意见=高磊 · [同意]") || !strings.Contains(sys, "流转意见=包桢 · [开始 / 提交]") {
		t.Fatalf("expected flagship few-shot cases to include DetailFields (流转意见), got: %s", sys)
	}

	precondFalse := false
	sanitized := sanitizeFlagshipResult(rawFlagshipJSON{
		RecommendedAction:   "approve",
		RecommendedOptionID: "approve",
		PreconditionMet:     &precondFalse,
		WaitCondition:       "等待其他兄弟小组长在流转意见中同意",
		Confidence:          0.86,
		ScopeRelevance:      "out_of_scope",
		Recommendation:      "当前仅提交记录，待其他小组长同意",
	}, noosphere.FlagshipEvalRequest{
		Options: []noosphere.DecisionOptionSpec{{ID: "approve", Label: "同意"}},
	}, "flagship-test", "local")
	if sanitized.RecommendedAction != "wait" || sanitized.RecommendedOptionID != "" {
		t.Fatalf("precondition_met=false must coerce action to wait and clear approve option, got %+v", sanitized)
	}
}
