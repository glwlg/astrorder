package mobile

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func enableAllWorkspacePlugins(st *state.Store) {
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere":         true,
		"workspace-noosphere-avatar":  true,
		"workspace-groups":            true,
		"workspace-analytics-gateway": true,
		"workspace-meetings":          true,
		"workspace-agent-accounts":    true,
	})
}

func makeWave4TabTestApp(t *testing.T, handler http.Handler) (*MobileApp, *state.Store, *ui.Tester) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	st := state.NewStore()
	st.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{
			{ID: "agy-local", Kind: "antigravity", Name: "Antigravity"},
			{ID: "codex-ssh", Kind: "codex", Name: "Codex SSH", ConnectionID: "ssh-prod"},
		},
		Sessions: []api.Session{
			{ID: "sess-1", AgentID: "agy-local", Title: "主研发会话", Status: "idle", UpdatedAt: time.Now().UTC().Format(time.RFC3339)},
		},
	})
	st.SetActiveSession("agy-local", "sess-1")
	st.Update(func(s *state.State) { s.Connected = true })

	cfgPath := filepath.Join(t.TempDir(), "mobile-server-config.v1.json")
	t.Setenv("ASTRORDER_MOBILE_CONFIG_PATH", cfgPath)

	cfg := ServerConfig{
		LANURL:    srv.URL,
		ActiveURL: srv.URL,
		Token:     "w4-tok",
	}
	cl := api.NewClientWithHTTP(srv.URL, "w4-tok", srv.Client())
	app := NewMobileApp(st, cl, cfg)
	tt := newIPhone15ProTester(t, app)
	return app, st, tt
}

// [P0-8] Plugin gating hides disabled features in More menu, Noosphere tab, Avatar CTA, and Inbox.
func TestWave4TabsPluginGatingConsistency(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, `{"detail":"插件已停用"}`, http.StatusForbidden)
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere":         false,
		"workspace-noosphere-avatar":  false,
		"workspace-groups":            false,
		"workspace-analytics-gateway": false,
		"workspace-meetings":          false,
		"workspace-agent-accounts":    false,
	})

	// 1. Noosphere disabled -> shows plugin disabled gate, zero backend 403 hits.
	app.SetTab(TabNoosphere)
	tt.Frame()
	if !tt.HasText("识海模块已停用") || tt.HasText("进入识海对话") {
		t.Fatalf("expected noosphere disabled gate, texts=%v", tt.Texts())
	}

	// 2. More root hides accounts / analytics / meetings, and renames bots row (no groups).
	app.SetTab(TabMore)
	tt.Frame()
	for _, forbidden := range []string{"账号与配额", "用量统计", "会议与录音", "Bot 与群聊"} {
		if tt.HasText(forbidden) {
			t.Fatalf("expected disabled menu row %q hidden, texts=%v", forbidden, tt.Texts())
		}
	}
	if !tt.HasText("专属 Bot") || !tt.HasText("完整服务端设置") {
		t.Fatalf("expected 专属 Bot and 完整服务端设置 visible, texts=%v", tt.Texts())
	}

	// 3. Direct navigation to disabled subpage shows gate instead of calling 403 APIs.
	app.moreSubPage = "analytics"
	app.notifyUI()
	tt.Frame()
	if !tt.HasText("用量统计与网关插件已停用") {
		t.Fatalf("expected analytics disabled gate, texts=%v", tt.Texts())
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 API requests to disabled plugins, got %d", hits.Load())
	}

	// 4. Enabling Noosphere without Avatar shows 进入识海对话 but hides 识海化身.
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere":        true,
		"workspace-noosphere-avatar": false,
	})
	st.Update(func(s *state.State) {
		ov := sampleNoosphereOverview()
		s.Noosphere.Overview = &ov
	})
	app.SetTab(TabNoosphere)
	tt.Frame()
	if !tt.HasText("进入识海对话") {
		t.Fatalf("expected 进入识海对话 visible when noosphere enabled, texts=%v", tt.Texts())
	}
	if tt.HasText("识海化身") {
		t.Fatalf("expected 识海化身 hidden when workspace-noosphere-avatar disabled, texts=%v", tt.Texts())
	}
}

// [P0-2 + P1-12] Real Group Chat view (history, blackboard, send) + Real Bot Dispatch (InvokeBot, disabled guard) + retry.
func TestWave4BotsAndGroupChatRealFlowAndRetry(t *testing.T) {
	var (
		mu             sync.Mutex
		failCollabOnce = true
		sentGroupMsgs  []api.SendGroupMessageRequest
		invokedBots    []api.InvokeBotRequest
		createdSessCnt int
		bbWrites       int
	)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		createdSessCnt++
		mu.Unlock()
		http.Error(w, "must not call CreateSession for bot click", http.StatusBadRequest)
	})
	mux.HandleFunc("/api/v1/bots", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := failCollabOnce
		failCollabOnce = false
		mu.Unlock()
		if fail {
			http.Error(w, "temporary outage", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.BotSummary{
				{
					ID: "bot-guard", Name: "发布护航 Bot", Description: "版本风控检查",
					DefaultAgentID: "agy-local", DefaultModel: "gemini-neon-high",
					Presets: []api.BotPreset{{ID: "p1", Label: "跑发布前核验", Title: "发布核验", Prompt: "检查所有单测与构建状态"}},
				},
				{
					ID: "bot-off", Name: "停用插件 Bot", PluginDisabled: true,
				},
			},
		})
	})
	mux.HandleFunc("/api/v1/bots/bot-guard/invoke", func(w http.ResponseWriter, r *http.Request) {
		var req api.InvokeBotRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		invokedBots = append(invokedBots, req)
		mu.Unlock()
		writeJSON(w, map[string]any{
			"ok": true,
			"session": map[string]any{
				"id":       "sess-bot-job-1",
				"agent_id": "agy-local",
			},
		})
	})
	mux.HandleFunc("/api/v1/bot-groups", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.BotGroup{
				{
					ID: "grp-arch", Name: "架构攻坚群", Description: "多 Agent 协同",
					Members: []api.BotGroupMember{{ID: "m-1", AgentID: "agy-local"}},
				},
			},
		})
	})
	mux.HandleFunc("/api/v1/bot-groups/grp-arch", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"group": api.BotGroup{
				ID: "grp-arch", Name: "架构攻坚群",
				Members: []api.BotGroupMember{{ID: "m-1", AgentID: "agy-local"}},
			},
		})
	})
	mux.HandleFunc("/api/v1/bot-groups/grp-arch/messages", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req api.SendGroupMessageRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			sentGroupMsgs = append(sentGroupMsgs, req)
			mu.Unlock()
			writeJSON(w, map[string]any{
				"ok": true,
				"message": api.BotGroupMessage{
					ID: "gm-2", GroupID: "grp-arch", SenderType: "user", SenderName: "我", Text: req.Text,
				},
			})
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.BotGroupMessage{
				{ID: "gm-1", GroupID: "grp-arch", SenderType: "agent", SenderName: "架构师", Text: "群聊历史结论：安全区优先。"},
			},
		})
	})
	mux.HandleFunc("/api/v1/blackboard", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			mu.Lock()
			bbWrites++
			mu.Unlock()
			writeJSON(w, map[string]any{"ok": true})
			return
		}
		writeJSON(w, map[string]any{
			"namespace": r.URL.Query().Get("namespace"),
			"items":     map[string]any{"decision": "采用原生群聊视图"},
		})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	// Open Bots & Groups subpage -> first load fails -> shows error & 重试 button!
	app.SetTab(TabMore)
	app.moreSubPage = "bots"
	app.notifyUI()
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("重试")
	})

	// Retry recovers cleanly!
	fingerTap(t, tt, "重试")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("架构攻坚群") && tt.HasText("发布护航 Bot") && tt.HasText("停用插件 Bot")
	})

	// 1. Click Group -> enters real Group Chat view with history & blackboard & send!
	fingerTap(t, tt, "架构攻坚群")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("群聊历史结论：安全区优先。")
	})

	// Switch to 共享黑板 tab -> verifies group:<id> blackboard loaded
	fingerTap(t, tt, "共享黑板 (1)")
	tt.Frame()
	if !tt.HasText("decision") || !tt.HasText("采用原生群聊视图") {
		t.Fatalf("expected group blackboard items visible, texts=%v", tt.Texts())
	}

	// Switch back to messages and send a real group message
	fingerTap(t, tt, "群聊消息 (1)")
	tt.Frame()
	ext := app.wsExt()
	ext.groupMsgDraftSig.Set("请同步最新压测报告")
	app.notifyUI()
	tt.Frame()
	fingerTap(t, tt, "发送群消息")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(sentGroupMsgs) == 1 && sentGroupMsgs[0].Text == "请同步最新压测报告"
	})

	// Return to list
	fingerTap(t, tt, "返回群聊列表")
	tt.Frame()

	// 2. Clicking disabled bot must NOT open dispatch or create session
	fingerTap(t, tt, "停用插件 Bot")
	tt.Frame()
	if tt.HasText("向专才 Bot 派发新任务") {
		t.Fatalf("disabled bot must not open dispatch view")
	}

	// 3. Click enabled bot -> opens dispatch view, tap preset, invoke via /api/v1/bots/{id}/invoke
	fingerTap(t, tt, "发布护航 Bot")
	tt.Frame()
	if !tt.HasText("向专才 Bot 派发新任务") {
		t.Fatalf("expected bot dispatch view, texts=%v", tt.Texts())
	}
	fingerTap(t, tt, "模板 跑发布前核验")
	tt.Frame()
	fingerTap(t, tt, "派发任务并打开会话")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(invokedBots) == 1 && invokedBots[0].Prompt == "检查所有单测与构建状态"
	})

	mu.Lock()
	gotSessCreates := createdSessCnt
	mu.Unlock()
	if gotSessCreates != 0 {
		t.Fatalf("bot dispatch must NEVER call generic CreateSession, got %d calls", gotSessCreates)
	}
}

// [P0-7 + P1-11] PreFlight surfaces execution_ok=false error, fixes high-risk button copy,
// supports reject/dispatch_fix, removes fake realms, guards realm race seq, and adds Quick Capture.
func TestWave4NoospherePreFlightExecErrorAndQuickCapture(t *testing.T) {
	var (
		mu          sync.Mutex
		actCalls    []api.NoospherePreFlightActRequest
		captureReqs []api.NoosphereCaptureRequest
		failExec    = true
	)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/noosphere/preflight/pf-high/act", func(w http.ResponseWriter, r *http.Request) {
		var req api.NoospherePreFlightActRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		actCalls = append(actCalls, req)
		isFail := failExec
		failExec = false
		mu.Unlock()
		if isFail {
			// Backend HTTP 200 with execution_ok=false!
			writeJSON(w, map[string]any{
				"ok":           true,
				"execution_ok": false,
				"pack": api.NoospherePreFlightPack{
					ID:              "pf-high",
					Status:          "pending",
					ExecutionStatus: "failed",
					ExecutionError:  "OA 审批网关超时 (504)",
				},
			})
			return
		}
		writeJSON(w, map[string]any{
			"ok":           true,
			"execution_ok": true,
			"pack": api.NoospherePreFlightPack{
				ID:     "pf-high",
				Status: "dispatched",
			},
		})
	})
	mux.HandleFunc("/api/v1/noosphere/capture", func(w http.ResponseWriter, r *http.Request) {
		var req api.NoosphereCaptureRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		captureReqs = append(captureReqs, req)
		mu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})
	mux.HandleFunc("/api/v1/noosphere/overview", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.NoosphereOverview{
			OK:     true,
			Realms: []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}},
			Stats:  api.NoosphereOverviewStats{MemoryCount: 10, PrincipleCount: 2, PendingCount: 1, PendingPreFlightCount: 1},
		})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	// Verify collectMobileRealms returns NO fake hardcoded realms when overview/glance are empty.
	if realms := app.collectMobileRealms(&mobileSnap{}); len(realms) != 0 {
		t.Fatalf("expected empty realms instead of fake work/life/invest, got %+v", realms)
	}

	// Seed high-risk PreFlight pack with triggered redline.
	st.Update(func(s *state.State) {
		s.Noosphere.Overview = &api.NoosphereOverview{
			OK:     true,
			Realms: []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}},
			PreFlightPacks: []api.NoospherePreFlightPack{
				{
					ID:                "pf-high",
					RealmID:           "realm_work",
					AutonomyLevel:     "L3",
					Status:            "pending",
					Title:             "执行生产库 DDL 迁移",
					Summary:           "需要校验停机窗口",
					TriggeredRedlines: []string{"禁止未审批变更生产表结构"},
					RecommendedAction: "reject",
				},
			},
			Stats: api.NoosphereOverviewStats{MemoryCount: 9, PrincipleCount: 2, PendingCount: 1, PendingPreFlightCount: 1},
		}
		s.Noosphere.Glance.PendingCount = 1
	})

	app.SetTab(TabNoosphere)
	tt.Frame()
	if tt.HasText("同意入库") {
		t.Fatalf("PreFlight card must NOT display 同意入库, texts=%v", tt.Texts())
	}
	for _, want := range []string{"退回 / 拒绝", "派发修复", "强制放行", "禁止未审批变更生产表结构"} {
		if !tt.HasText(want) {
			t.Fatalf("expected high-risk PreFlight UI %q, texts=%v", want, tt.Texts())
		}
	}

	// Tap 退回 / 拒绝 -> server returns HTTP 200 with execution_ok=false -> error MUST be displayed & card stays visible!
	fingerTap(t, tt, "退回 / 拒绝")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("执行失败：OA 审批网关超时 (504)")
	})

	// Now tap 派发修复 -> succeeds and removes the PreFlight card!
	fingerTap(t, tt, "派发修复")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		n := len(actCalls)
		mu.Unlock()
		return n == 2 && tt.HasText("已派发修复任务")
	})
	tt.Frame()

	mu.Lock()
	if len(actCalls) != 2 || actCalls[0].Action != "reject" || actCalls[1].Action != "dispatch_fix" {
		mu.Unlock()
		t.Fatalf("unexpected PreFlight actions: %+v", actCalls)
	}
	mu.Unlock()

	// Test Quick Capture entry
	fingerTap(t, tt, "快捷记录")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("存入识海")
	})
	ext := app.wsExt()
	ext.nooCaptureTitleSig.Set("移动端规范")
	ext.nooCaptureBodySig.Set("所有高风险操作必须有二次确认与失败回滚")
	app.notifyUI()
	tt.Frame()
	fingerTap(t, tt, "存入识海")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(captureReqs) == 1 && captureReqs[0].Title == "移动端规范"
	})
}

// [P1-3] Meetings subpage pulls real native recording status, controls start/stop, handles errors, and opens meeting detail.
func TestWave4MeetingsRecordingControlAndDetailView(t *testing.T) {
	var (
		mu            sync.Mutex
		recState      = "idle"
		startedMode   string
		stoppedCalled bool
		failListOnce  = true
	)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/audio/native-recording/status", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		st := recState
		mu.Unlock()
		writeJSON(w, api.NativeRecordingStatus{State: st, ElapsedSeconds: 75, SegmentCount: 3, Mode: "dual"})
	})
	mux.HandleFunc("/api/v1/audio/native-recording/start", func(w http.ResponseWriter, r *http.Request) {
		var req api.NativeRecordingStartRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		recState = "recording"
		startedMode = req.Mode
		mu.Unlock()
		writeJSON(w, api.NativeRecordingStatus{State: "recording", Mode: req.Mode, EffectiveMode: req.Mode, ElapsedSeconds: 5, LiveText: "开始同步季度路线图"})
	})
	mux.HandleFunc("/api/v1/audio/native-recording/stop", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		recState = "idle"
		stoppedCalled = true
		mu.Unlock()
		writeJSON(w, api.NativeRecordingStatus{State: "idle", Completed: true})
	})
	mux.HandleFunc("/api/v1/meetings", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := failListOnce
		failListOnce = false
		mu.Unlock()
		if fail {
			http.Error(w, "db busy", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.MeetingRecord{
				{
					ID:              "mt-q1",
					Title:           "Q1 发布评审",
					MeetingDate:     "2026-12-29",
					DurationSeconds: 1800,
					Summary:         "确定移动端交付验收标准",
					Decisions:       []string{"全部二级页补齐错误重试"},
					Segments:        []api.MeetingTranscriptSegment{{ID: "s1", Timestamp: "00:12", Speaker: "陆微", Text: "我们先看安全区与录音控制。"}},
				},
			},
		})
	})
	mux.HandleFunc("/api/v1/meetings/mt-q1", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.MeetingRecord{
			ID:              "mt-q1",
			Title:           "Q1 发布评审",
			MeetingDate:     "2026-12-29",
			DurationSeconds: 1800,
			Summary:         "确定移动端交付验收标准",
			Decisions:       []string{"全部二级页补齐错误重试"},
			Segments:        []api.MeetingTranscriptSegment{{ID: "s1", Timestamp: "00:12", Speaker: "陆微", Text: "我们先看安全区与录音控制。"}},
		})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	app.SetTab(TabMore)
	app.moreSubPage = "meetings"
	app.notifyUI()

	// First load error surfaces with Retry button
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("重试")
	})
	fingerTap(t, tt, "重试")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Q1 发布评审")
	})

	// Start native recording -> updates store.MeetingRecording=true & shows live text + Stop button
	fingerTap(t, tt, "开始录音")
	waitUntil(t, tt, 2*time.Second, func() bool {
		var isRec bool
		st.Read(func(s *state.State) { isRec = s.MeetingRecording })
		return isRec && tt.HasText("停止录音") && tt.HasText("实时转写：开始同步季度路线图")
	})

	// Stop recording
	fingerTap(t, tt, "停止录音")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		var isRec bool
		st.Read(func(s *state.State) { isRec = s.MeetingRecording })
		return stoppedCalled && !isRec && startedMode == "dual"
	})

	// Click meeting card -> opens detail view -> inspect summary & transcript
	fingerTap(t, tt, "查看会议 Q1 发布评审")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("全部二级页补齐错误重试")
	})
	fingerTap(t, tt, "转写 (1)")
	tt.Frame()
	if !tt.HasText("我们先看安全区与录音控制。") {
		t.Fatalf("expected meeting transcript segment visible, texts=%v", tt.Texts())
	}
}

// [P1-9] Action Inbox: retry on first-load error, CRUD edit/delete with rollback, inline user-input Q&A.
func TestWave4InboxCRUDRollbackAndUserInputApproval(t *testing.T) {
	var (
		mu             sync.Mutex
		failInitial    = true
		failPatch      = true
		deletedIDs     []string
		userInputCalls []api.RespondUserInputPayload
	)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/todos", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := failInitial
		failInitial = false
		mu.Unlock()
		if fail {
			http.Error(w, "offline", http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.OfficeTodoItem{
				{ID: "td-1", Text: "审查移动端单测", Status: "open", Priority: "medium"},
			},
			"open_count": 1,
		})
	})
	mux.HandleFunc("/api/v1/todos/td-1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			mu.Lock()
			deletedIDs = append(deletedIDs, "td-1")
			mu.Unlock()
			writeJSON(w, map[string]any{"ok": true})
			return
		}
		mu.Lock()
		shouldFail := failPatch
		failPatch = false
		mu.Unlock()
		if shouldFail {
			http.Error(w, "write rejected", http.StatusInternalServerError)
			return
		}
		var patch api.OfficeTodoPatchRequest
		_ = json.NewDecoder(r.Body).Decode(&patch)
		txt := "审查移动端单测"
		if patch.Text != nil {
			txt = *patch.Text
		}
		writeJSON(w, api.OfficeTodoItem{ID: "td-1", Text: txt, Status: "open", Priority: "high"})
	})
	mux.HandleFunc("/api/v1/meetings/action-items", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": []api.MeetingActionItem{}, "open_count": 0})
	})
	mux.HandleFunc("/api/v1/sessions/sess-1/user-input", func(w http.ResponseWriter, r *http.Request) {
		var p api.RespondUserInputPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		mu.Lock()
		userInputCalls = append(userInputCalls, p)
		mu.Unlock()
		writeJSON(w, map[string]any{"accepted": true, "request_id": p.RequestID})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	// Seed a Codex requestUserInput approval in store.
	st.Update(func(s *state.State) {
		s.Approvals["ap-ui-1"] = api.Approval{
			ID:        "ap-ui-1",
			AgentID:   "agy-local",
			SessionID: "sess-1",
			Title:     "请选择发布渠道",
			State:     "pending",
			TargetID:  "req-ui-1",
			Data: map[string]any{
				"method": "item/tool/requestUserInput",
				"questions": []any{
					map[string]any{
						"id":       "channel",
						"header":   "渠道",
						"question": "发布到哪个通道？",
						"options": []any{
							map[string]any{"label": "Beta 预发", "description": "先灰度测试"},
							map[string]any{"label": "Stable 正式"},
						},
					},
				},
			},
		}
	})

	app.SetTab(TabInbox)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("重试")
	})

	// Retry recovers from initial failure!
	fingerTap(t, tt, "重试")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("审查移动端单测") && tt.HasText("发布到哪个通道？")
	})

	// Answer inline UserInput approval in Inbox
	fingerTap(t, tt, "Beta 预发")
	fingerTap(t, tt, "提交回答")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(userInputCalls) == 1 && len(userInputCalls[0].Answers["channel"].Answers) == 1 && userInputCalls[0].Answers["channel"].Answers[0] == "Beta 预发"
	})

	// Toggle todo fails -> MUST roll back to open!
	fingerTap(t, tt, "切换待办完成 审查移动端单测")
	waitUntil(t, tt, 2*time.Second, func() bool {
		app.mu.RLock()
		defer app.mu.RUnlock()
		return len(app.todos) == 1 && app.todos[0].Status == "open" && tt.HasText("更新待办失败")
	})

	// Edit todo -> save succeeds
	fingerTap(t, tt, "编辑待办 审查移动端单测")
	tt.Frame()
	app.wsExt().todoEditTextSig.Set("审查移动端全部单测")
	fingerTap(t, tt, "优先级 高")
	fingerTap(t, tt, "保存待办修改")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("已保存待办修改") && tt.HasText("删除待办 审查移动端全部单测")
	})
	tt.Frame()

	// Delete todo with 2-step confirmation
	fingerTap(t, tt, "删除待办 审查移动端全部单测")
	tt.Frame()
	fingerTap(t, tt, "确认删除待办")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(deletedIDs) == 1 && deletedIDs[0] == "td-1"
	})
}

// [P1-10 + P1-12 + P1-14 + P2-2] Multi-engine/multi-host Accounts with manual=1 & 409 switch confirmation,
// Analytics retry/range switch, More theme sync & real platform/version info.
func TestWave4AccountsMultiEngine409ConfirmAndMorePrefsVersion(t *testing.T) {
	var (
		mu              sync.Mutex
		sawManualQuota  bool
		switchConfirms  []bool
		codexEnvQueried string
		usageRanges     []string
		failUsageOnce   = true
	)
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, api.HealthInfo{Status: "ok", Version: "2.9.1", ProtocolVersion: 2, Platform: "linux", Arch: "amd64"})
	})
	mux.HandleFunc("/api/v1/agy-accounts/targets", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.AccountTarget{
				{ID: "local", Name: "本机"},
				{ID: "ssh-prod", Name: "生产 SSH"},
			},
		})
	})
	mux.HandleFunc("/api/v1/agy-accounts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			confirm, _ := body["confirm_active"].(bool)
			mu.Lock()
			switchConfirms = append(switchConfirms, confirm)
			mu.Unlock()
			if !confirm {
				http.Error(w, `{"code":"disconnect_refused","detail":"当前有活跃会话，请确认强制切换"}`, http.StatusConflict)
				return
			}
			writeJSON(w, api.AccountSwitchResult{AccountID: mobAnyStr(body["account_id"]), Restarted: true})
			return
		}
		q := r.URL.Query()
		if q.Get("account_id") != "" {
			if q.Get("manual") == "1" {
				mu.Lock()
				sawManualQuota = true
				mu.Unlock()
			}
			writeJSON(w, api.AgyQuota{
				Plan: "Ultra",
				Groups: []api.AgyQuotaGroup{
					{Name: "Gemini", Buckets: []api.AgyQuotaBucket{{ID: "b1", Window: "5h", RemainingFraction: 0.88}}},
				},
			})
			return
		}
		if q.Get("environment_id") != "" {
			writeJSON(w, api.AgyAccountState{CurrentAccountID: "acc-1", QuotaSupported: true, IsolatedQuotaSupported: true})
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.AgyAccount{
				{ID: "acc-1", Name: "主号", Current: true},
				{ID: "acc-2", Name: "备用号", Current: false},
			},
		})
	})
	mux.HandleFunc("/api/v1/agent-accounts/codex/targets", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{
			"items": []api.AccountTarget{
				{ID: "local", Name: "本机"},
				{ID: "ssh-prod", Name: "生产 SSH"},
			},
		})
	})
	mux.HandleFunc("/api/v1/agent-accounts/codex", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if env := q.Get("environment_id"); env != "" {
			mu.Lock()
			codexEnvQueried = env
			mu.Unlock()
			if q.Get("account_id") != "" {
				writeJSON(w, map[string]any{"plan": "Pro", "five_hour_pct": 91.0, "weekly_pct": 64.0})
				return
			}
			writeJSON(w, api.PlatformAccountState{CurrentAccountID: "cx-1", QuotaSupported: true})
			return
		}
		writeJSON(w, map[string]any{
			"items": []api.AgyAccount{{ID: "cx-1", Name: "Codex 主号", Current: true}},
		})
	})
	mux.HandleFunc("/api/v1/analytics/usage", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fail := failUsageOnce
		failUsageOnce = false
		usageRanges = append(usageRanges, r.URL.Query().Get("range"))
		mu.Unlock()
		if fail {
			http.Error(w, "analytics timeout", http.StatusGatewayTimeout)
			return
		}
		writeJSON(w, api.DirectUsageResponse{
			Range:   r.URL.Query().Get("range"),
			Summary: api.DirectUsageSummary{TotalTokens: 2_500_000, Requests: 88},
		})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	// 1. More Root: Dark switch syncs themeMode/userThemeSet & persists; About shows real platform & backend Health version!
	app.SetTab(TabMore)
	tt.Frame()
	if tt.HasText("关于星序 iOS 原生版") {
		t.Fatalf("non-iOS platform must not hardcode iOS 原生版 copy, texts=%v", tt.Texts())
	}
	fingerTap(t, tt, "深色模式开关")
	tt.Frame()
	if app.themeMode != "dark" || !app.userThemeSet || !st.DarkSig().Peek() {
		t.Fatalf("expected dark mode synced across themeMode=%q userThemeSet=%v storeDark=%v", app.themeMode, app.userThemeSet, st.DarkSig().Peek())
	}
	// Scroll More root down so About row is inside the 390x844 visible viewport before tapping.
	tt.Wheel(ui.Point{X: 195, Y: 420}, 0, 400, true, 0)
	tt.Frame()
	fingerTap(t, tt, "关于星序移动端")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText(mobClientVersionLabel) && tt.HasText("2.9.1 (proto v2)")
	})
	// Scroll all the way back to top so 账号与配额 is visible inside the viewport.
	tt.Wheel(ui.Point{X: 195, Y: 420}, 0, -1200, true, 0)
	tt.Frame()

	// 2. Accounts: manual=1 single refresh, 409 secondary confirm switch, switch to Codex + ssh-prod host!
	fingerTap(t, tt, "账号与配额")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("备用号") && tt.HasText("生产 SSH")
	})

	// Single-card refresh uses manual=1
	fingerTap(t, tt, "刷新 备用号")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		ok := sawManualQuota
		mu.Unlock()
		ext := app.wsExt()
		app.mu.RLock()
		refID := ext.accRefreshingID
		app.mu.RUnlock()
		return ok && refID == "" && tt.HasText("Ultra")
	})
	tt.Frame()

	// Switch triggers confirm_active=false -> 409 -> confirmation banner -> confirm -> confirm_active=true!
	fingerTap(t, tt, "切换 备用号")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("活跃会话切号确认") && tt.HasText("确认强制切换")
	})
	// Current account must NOT have been prematurely overwritten on 409!
	app.mu.RLock()
	curBeforeConfirm := app.agyState.CurrentAccountID
	app.mu.RUnlock()
	if curBeforeConfirm != "acc-1" {
		t.Fatalf("expected CurrentAccountID to remain acc-1 after 409, got %q", curBeforeConfirm)
	}
	fingerTap(t, tt, "确认强制切换")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(switchConfirms) == 2 && !switchConfirms[0] && switchConfirms[1]
	})

	// Switch to Codex engine + ssh-prod remote host!
	fingerTap(t, tt, "切换账号引擎 Codex")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Codex 主号") && tt.HasText("91%")
	})
	fingerTap(t, tt, "环境 生产 SSH")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return codexEnvQueried == "ssh-prod"
	})

	// 3. Analytics: first-load failure shows 重试, recovers cleanly, and switches to 7d range!
	app.moreSubPage = "analytics"
	app.notifyUI()
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("重试")
	})
	fingerTap(t, tt, "重试")
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("2.50M")
	})
	fingerTap(t, tt, "统计周期 近 7 天")
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, rg := range usageRanges {
			if rg == "7d" {
				return true
			}
		}
		return false
	})

	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("unexpected static effects: %v", got)
	}
}

// [P1-11 + P1-9] Verifies Noosphere realm switch anti-race sequence guard and quick-todo create rollback.
func TestWave4NoosphereRealmRaceGuardAndQuickTodoRollback(t *testing.T) {
	workGate := make(chan struct{})
	var workStarted atomic.Bool
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/noosphere/overview", func(w http.ResponseWriter, r *http.Request) {
		realm := r.URL.Query().Get("realm_id")
		if realm == "realm_work" {
			workStarted.Store(true)
			<-workGate
			writeJSON(w, api.NoosphereOverview{
				OK:       true,
				Identity: api.NoosphereIdentity{Name: "陈旧工作域响应"},
				Realms:   []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}, {ID: "realm_life", Name: "生活"}},
				Stats:    api.NoosphereOverviewStats{MemoryCount: 999},
			})
			return
		}
		writeJSON(w, api.NoosphereOverview{
			OK:       true,
			Identity: api.NoosphereIdentity{Name: "最新生活域响应"},
			Realms:   []api.NoosphereRealm{{ID: "realm_work", Name: "工作"}, {ID: "realm_life", Name: "生活"}},
			Stats:    api.NoosphereOverviewStats{MemoryCount: 42},
		})
	})
	mux.HandleFunc("/api/v1/todos", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "db locked", http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"items": []api.OfficeTodoItem{}, "open_count": 0})
	})
	mux.HandleFunc("/api/v1/meetings/action-items", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"items": []api.MeetingActionItem{}, "open_count": 0})
	})

	app, st, tt := makeWave4TabTestApp(t, mux)
	enableAllWorkspacePlugins(st)

	// Fire slow realm_work request, then faster realm_life request, then release workGate.
	app.refreshNoosphereOverviewAsync("realm_work")
	deadline := time.Now().Add(2 * time.Second)
	for !workStarted.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	app.noosphereRealmID = "realm_life"
	app.refreshNoosphereOverviewAsync("realm_life")
	waitUntil(t, tt, 2*time.Second, func() bool {
		var name string
		st.Read(func(s *state.State) {
			if s.Noosphere.Overview != nil {
				name = s.Noosphere.Overview.Identity.Name
			}
		})
		return name == "最新生活域响应"
	})
	close(workGate)
	time.Sleep(80 * time.Millisecond)
	tt.Frame()
	var finalName string
	st.Read(func(s *state.State) {
		if s.Noosphere.Overview != nil {
			finalName = s.Noosphere.Overview.Identity.Name
		}
	})
	if finalName != "最新生活域响应" {
		t.Fatalf("stale realm_work response overwrote newer realm_life overview: got %q", finalName)
	}

	// Quick-add todo failure MUST remove local-todo-* item and restore draft text.
	app.SetTab(TabInbox)
	tt.Frame()
	app.todoDraftSig.Set("需要回滚的失败待办")
	app.notifyUI()
	tt.Frame()
	fingerTap(t, tt, "添加")
	waitUntil(t, tt, 2*time.Second, func() bool {
		app.mu.RLock()
		emptyTodos := len(app.todos) == 0
		app.mu.RUnlock()
		return emptyTodos && app.todoDraftSig.Peek() == "需要回滚的失败待办"
	})
}
