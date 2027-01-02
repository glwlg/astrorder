package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func waitUntilCondition(t *testing.T, tt *ui.Tester, timeout time.Duration, pred func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if tt != nil {
			tt.Frame()
		}
		if pred() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

// [CHAT-P1-17] Readonly SessionComposerGate, Archived Banner (with one-click unarchive),
// Agent Connection Notice (reconnect + plugin disabled), and Agent Capabilities enforcement.
func TestWave4GatesArchivedReconnectAndCapabilities(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var syncCalled, unarchiveCalled, connectCalled bool
	var sendCalled int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/sync"):
			mu.Lock()
			syncCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Session{
				ID: "sess-1", AgentID: "agy-wsl", Title: "重构聊天工作台", Workspace: "/home/luwei/workspace/astrorder",
				Status: "idle", ControlState: "writable",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/model"):
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider: "antigravity", Model: "gemini-neon", ReadOnly: false,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/unarchive"):
			mu.Lock()
			unarchiveCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"session": api.Session{
					ID: "sess-1", AgentID: "agy-wsl", Title: "重构聊天工作台", Workspace: "/home/luwei/workspace/astrorder",
					Status: "idle", Archived: false,
				},
			})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/environments/") && strings.HasSuffix(r.URL.Path, "/connect"):
			mu.Lock()
			connectCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Agents: []api.Agent{{
					ID: "agy-wsl", Kind: "antigravity", Name: "Antigravity", Status: "connected", ConnectionID: "wsl",
					Capabilities: []string{"chat", "attachments", "stop", "approvals"},
				}},
				Sessions: []api.Session{{
					ID: "sess-1", AgentID: "agy-wsl", Title: "重构聊天工作台", Workspace: "/home/luwei/workspace/astrorder",
					Status: "idle", ConnectionID: "wsl",
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			mu.Lock()
			sendCalled++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: "cmd-ok", State: "accepted"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.ControlState = "readonly"
		cur.Archived = true
		s.Sessions[sess.Key()] = cur
		ag := s.Agents[sess.AgentID]
		ag.Status = "disconnected"
		s.Agents[sess.AgentID] = ag
		s.Composer.Input = "尝试在锁定态发送"
	})

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 860)
	t.Cleanup(tt.Close)
	tt.Frame()

	// All three gates/notices must be rendered visibly above the composer.
	if !tt.HasText("已在另一个应用中打开（只读锁定）") {
		t.Fatalf("expected SessionComposerGate readonly banner, texts=%v", tt.Texts())
	}
	if !tt.HasText("此会话已归档") {
		t.Fatalf("expected Archived Session banner, texts=%v", tt.Texts())
	}
	if !tt.HasText("未连接") {
		t.Fatalf("expected SessionConnectionNotice disconnected banner, texts=%v", tt.Texts())
	}

	// Submitting while locked must be blocked and never hit /api/v1/commands.
	if v.submitComposer(false) {
		t.Fatal("submitComposer should be rejected while readonly/archived/disconnected")
	}
	mu.Lock()
	sc := sendCalled
	mu.Unlock()
	if sc != 0 {
		t.Fatalf("expected 0 /commands calls while gated, got %d", sc)
	}

	// 1. Click "取消归档" -> calls /unarchive and clears Archived flag.
	if err := tt.Click("取消归档"); err != nil {
		t.Fatalf("click 取消归档 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		var archived bool
		st.Read(func(s *state.State) { archived = s.Sessions[sess.Key()].Archived })
		return !archived
	}, "session unarchived")
	mu.Lock()
	if !unarchiveCalled {
		t.Fatal("expected /unarchive API call")
	}
	mu.Unlock()

	// 2. Click "连接 Agent" -> calls /environments/.../connect and updates agent status.
	if err := tt.Click("连接 Agent"); err != nil {
		t.Fatalf("click 连接 Agent failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		var status string
		st.Read(func(s *state.State) { status = s.Agents[sess.AgentID].Status })
		return status == "connected"
	}, "agent reconnected")
	mu.Lock()
	if !connectCalled {
		t.Fatal("expected /environments/.../connect API call")
	}
	mu.Unlock()

	// 3. Re-apply readonly lock and click "重试同步" -> calls /sync and unlocks.
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.ControlState = "readonly"
		s.Sessions[sess.Key()] = cur
	})
	tt.Frame()
	if err := tt.Click("重试同步"); err != nil {
		t.Fatalf("click 重试同步 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		var cs string
		st.Read(func(s *state.State) { cs = s.Sessions[sess.Key()].ControlState })
		return cs != "readonly"
	}, "readonly cleared by sync")
	mu.Lock()
	if !syncCalled {
		t.Fatal("expected /sync API call")
	}
	mu.Unlock()

	// 4. Capability checks: Grok rejects images; agent lacking "chat" blocks sending.
	grok := api.Agent{ID: "g1", Kind: "grok", Capabilities: []string{"chat", "attachments"}}
	if agentSupportsImages(grok) {
		t.Fatal("expected grok to report agentSupportsImages=false")
	}
	noChat := api.Agent{ID: "ro-1", Kind: "codex", Capabilities: []string{"read"}}
	if agentHasCapability(noChat, "chat") {
		t.Fatal("expected agent without 'chat' capability to fail agentHasCapability(chat)")
	}
}

// [CHAT-P1-18] TranscriptFindBar: Ctrl+F opens, counts live matches ("当前第 X / 共 Y 条"),
// toggles case sensitivity, navigates Next/Prev + expands collapsed timelines, Esc closes.
func TestWave4TranscriptFindBarCtrlFAndNavigation(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "m1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "排查 Alpha 鉴权超时"},
		{ID: "m2", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "tool", Text: "grep alpha token", Tool: map[string]any{"name": "shell", "output": "found alpha in auth.go"}},
		{ID: "m3", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "已经定位到 Alpha 与 alpha 两处根因。"},
	}, "")

	v := New(st, nil, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1280, 860)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Ctrl+F opens the find bar.
	if !v.HandleKey(ui.Cmd, ui.KeyF) {
		t.Fatal("expected HandleKey(Cmd, KeyF) to open TranscriptFindBar")
	}
	tt.Frame()
	if !v.findOpen {
		t.Fatal("expected v.findOpen == true")
	}

	// Set search query "Alpha" (case-insensitive by default -> matches Alpha + alpha across m1, m2/steps, m3).
	v.findQuerySig.Set("Alpha")
	v.streamRev.Bump()
	tt.Frame()

	hitsInsensitive, _ := v.ensureFindMatches(v.snapshotPtr())
	if len(hitsInsensitive) < 4 {
		t.Fatalf("expected >=4 case-insensitive hits for Alpha, got %d", len(hitsInsensitive))
	}
	if !tt.HasText("当前第 1 / 共 ") {
		t.Fatalf("expected live match counter in TranscriptFindBar, texts=%v", tt.Texts())
	}

	// Navigate Next -> active index becomes 1.
	if err := tt.Click("下一条匹配"); err != nil {
		t.Fatalf("click 下一条匹配 failed: %v", err)
	}
	tt.Frame()
	if v.findActiveIdx != 1 {
		t.Fatalf("expected findActiveIdx=1 after Next, got %d", v.findActiveIdx)
	}

	// Navigate Prev -> wraps back to 0.
	if err := tt.Click("上一条匹配"); err != nil {
		t.Fatalf("click 上一条匹配 failed: %v", err)
	}
	tt.Frame()
	if v.findActiveIdx != 0 {
		t.Fatalf("expected findActiveIdx=0 after Prev, got %d", v.findActiveIdx)
	}

	// Toggle case-sensitivity ("区分大小写") -> fewer matches (only exact "Alpha").
	if err := tt.Click("区分大小写"); err != nil {
		t.Fatalf("click 区分大小写 failed: %v", err)
	}
	tt.Frame()
	hitsSensitive, _ := v.ensureFindMatches(v.snapshotPtr())
	if len(hitsSensitive) != 2 {
		t.Fatalf("expected exactly 2 case-sensitive hits for 'Alpha', got %d", len(hitsSensitive))
	}

	// Escape closes find bar cleanly.
	if !v.HandleKey(0, ui.KeyEscape) {
		t.Fatal("expected Esc to close TranscriptFindBar")
	}
	tt.Frame()
	if v.findOpen {
		t.Fatal("expected findOpen=false after Esc")
	}
}

// [CHAT-P1-19] SessionCheckpointsPanel: list, create manual snapshot, inspect diff,
// two-step confirmed safe restore, and two-step confirmed delete.
func TestWave4CheckpointsPanelCRUDDiffAndRestore(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var checkpoints = []api.SessionCheckpoint{
		{
			ID: "cp-2", TurnNumber: 2, Kind: "auto_after", CommandID: "cmd-turn-2",
			Label: "完成登录重构", Branch: "feat/auth", TreeSHA: "tree-2", PrevTreeSHA: "tree-1",
			FilesChanged: 2, Insertions: 25, Deletions: 6, CreatedAt: time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339),
		},
	}
	var createCalled, diffCalled, restoreCalled, deleteCalled atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/checkpoints"):
			mu.Lock()
			list := append([]api.SessionCheckpoint(nil), checkpoints...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"items": list})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/checkpoints"):
			createCalled.Store(true)
			var req api.CreateSessionCheckpointRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			cp := api.SessionCheckpoint{
				ID: "cp-3", TurnNumber: 3, Kind: "manual", Label: req.Label, Branch: "feat/auth",
				TreeSHA: "tree-3", PrevTreeSHA: "tree-2", FilesChanged: 1, Insertions: 5,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
			}
			mu.Lock()
			checkpoints = append([]api.SessionCheckpoint{cp}, checkpoints...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.CreateSessionCheckpointResponse{Checkpoint: cp, Created: true})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/checkpoints/diff"):
			diffCalled.Store(true)
			_ = json.NewEncoder(w).Encode(api.SessionCheckpointDiff{
				FromTree: "tree-2", ToTree: "working", FilesChanged: 1, Insertions: 3, Deletions: 1,
				Files: []api.SessionCheckpointFile{{Path: "auth.go", Status: "modified", Insertions: 3, Deletions: 1}},
				Diff:  "diff --git a/auth.go b/auth.go\n@@ -1,2 +1,4 @@\n-oldLine()\n+newLine()\n",
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restore"):
			restoreCalled.Store(true)
			backup := api.SessionCheckpoint{ID: "cp-bak", TurnNumber: 4, Kind: "pre_restore", Label: "回滚前备份"}
			_ = json.NewEncoder(w).Encode(api.SessionCheckpointRestoreResponse{OK: true, Backup: &backup})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/checkpoints/"):
			deleteCalled.Store(true)
			parts := strings.Split(r.URL.Path, "/")
			delID := parts[len(parts)-1]
			mu.Lock()
			next := checkpoints[:0]
			for _, c := range checkpoints {
				if c.ID != delID {
					next = append(next, c)
				}
			}
			checkpoints = next
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "asst-2", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "重构完成。", CommandID: "cmd-turn-2"},
	}, "")

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Click header "代码检查点" button to open panel and load checkpoints.
	if err := tt.Click("代码检查点"); err != nil {
		t.Fatalf("click 代码检查点 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return tt.HasText("完成登录重构")
	}, "checkpoints list loaded")

	// 1. Create manual snapshot.
	v.cpLabelSig.Set("发版前手动备份")
	tt.Frame()
	if err := tt.Click("创建快照"); err != nil {
		t.Fatalf("click 创建快照 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return createCalled.Load() && tt.HasText("发版前手动备份")
	}, "manual checkpoint created")

	// 2. View Diff.
	if err := tt.Click("查看 Diff"); err != nil {
		t.Fatalf("click 查看 Diff failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return diffCalled.Load() && tt.HasText("auth.go")
	}, "checkpoint diff loaded")

	// 3. Two-step confirmed safe restore.
	if err := tt.Click("回滚到此"); err != nil {
		t.Fatalf("click 回滚到此 failed: %v", err)
	}
	tt.Frame()
	if restoreCalled.Load() {
		t.Fatal("restore must require two-step confirmation before calling backend")
	}
	if err := tt.Click("确认安全回滚"); err != nil {
		t.Fatalf("click 确认安全回滚 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return restoreCalled.Load()
	}, "checkpoint restored")

	// 4. Two-step confirmed delete.
	if err := tt.Click("删除检查点 #2"); err != nil {
		t.Fatalf("click 删除检查点 #2 failed: %v", err)
	}
	tt.Frame()
	if deleteCalled.Load() {
		t.Fatal("delete must require two-step confirmation before calling backend")
	}
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return deleteCalled.Load()
	}, "checkpoint deleted")
}

// [CHAT-P1-20] SessionDetails Drawer, lazy HandoffSummaryCard (GetSessionHandoffContext),
// and compact SessionRuntimeBar (background tasks, todos, subagents).
func TestWave4SessionDetailsHandoffCardAndRuntimeBar(t *testing.T) {
	ui.TakeTurn(t)
	var handoffFetched atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/handoff-context") {
			handoffFetched.Store(true)
			_ = json.NewEncoder(w).Encode(api.SessionHandoffContext{
				Available:          true,
				Mode:               "native_summary",
				Summary:            "已完成数据库 Schema 迁移，下一步实现 API 层单测。",
				Consumed:           false,
				SourceAgentID:      "codex-1",
				SourceAgentKind:    "codex",
				SourceSessionID:    "s-parent",
				SourceSessionTitle: "父级架构设计会话",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	spd := 88.5
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.ParentSessionID = "s-parent"
		cur.ParentAgentID = "codex-1"
		cur.CreatedAt = time.Now().Add(-35 * time.Minute).UTC().Format(time.RFC3339)
		cur.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		s.Sessions[sess.Key()] = cur
		s.Sessions[api.ScopeKey("codex-1", "s-parent")] = api.Session{
			ID: "s-parent", AgentID: "codex-1", Title: "父级架构设计会话",
		}
		s.UsageBySession[sess.Key()] = api.SessionUsage{
			LastInputTokens: 42000, ContextWindow: 200000, UsedPercentage: 21, Speed: &spd,
		}
		s.Tasks[sess.Key()] = []api.Task{
			{
				ID: "bg-1", AgentID: sess.AgentID, SessionID: sess.ID, Kind: "background",
				Title: "go test ./...", Command: "go test -race ./...", Status: "running",
				Logs: []api.TaskLog{{ID: "l1", Text: "PASS ok astrorder.dev/mygo/chat"}},
			},
			{
				ID: "todo-1", AgentID: sess.AgentID, SessionID: sess.ID, Kind: "todo",
				Title: "补齐会话详情抽屉", Status: "completed",
			},
			{
				ID: "sub-1", AgentID: sess.AgentID, SessionID: sess.ID, Kind: "subagent",
				Title: "安全审查子代理", Status: "running",
			},
		}
	})

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. SessionRuntimeBar renders background task, todo, subagent summary and expands log terminal.
	if !tt.HasText("后台进程") || !tt.HasText("1 运行中") || !tt.HasText("1 / 1") {
		t.Fatalf("expected SessionRuntimeBar metrics, texts=%v", tt.Texts())
	}
	if err := tt.Click("展开运行详情"); err != nil {
		t.Fatalf("click 展开运行详情 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("后台任务 go test ./..."); err != nil {
		t.Fatalf("click background task row failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("PASS ok astrorder.dev/mygo/chat") {
		t.Fatalf("expected expanded background task terminal logs, texts=%v", tt.Texts())
	}

	// 2. Top HandoffSummaryCard expands and lazily loads GetSessionHandoffContext.
	if err := tt.Click("展开或收起交接摘要"); err != nil {
		t.Fatalf("click handoff banner toggle failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return handoffFetched.Load() && tt.HasText("源 Agent 原生交接摘要")
	}, "handoff context loaded and rendered")

	// 3. Header "会话详情" opens SessionDetails Inspector Drawer with metadata.
	if err := tt.Click("会话详情"); err != nil {
		t.Fatalf("click 会话详情 failed: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"INSPECTOR", "会话 ID", "Token 统计", "父级架构设计会话"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in SessionDetails drawer, texts=%v", want, tt.Texts())
		}
	}
}

// [CHAT-P1-21] SessionWorktreeBanner (shadow worktree detection + sync-main modal)
// AND GoalManager full lifecycle (Pause / Resume / Edit / Two-step confirmed Cancel).
func TestWave4WorktreeBannerSyncAndGoalManagerControls(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var syncDryRun, syncApply, goalPaused, goalResumed, goalCleared bool
	var sentDirectPrompt string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/git/worktrees/sync-status":
			_ = json.NewEncoder(w).Encode(worktreeMainSyncStatus{
				MainWorkspace: "/repo/main", Branch: "main", RemoteRef: "origin/main",
				HasRemote: true, BehindCount: 3, RemoteSHA: "abc999", CanFastForward: true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/git/worktrees/sync-main":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			dry, _ := body["dry_run"].(bool)
			mu.Lock()
			if dry {
				syncDryRun = true
			} else {
				syncApply = true
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(worktreeMainSyncResponse{
				Status: "dry_run", Synced: !dry, DryRun: dry,
				MainWorkspace: "/repo/main", Branch: "main", RemoteRef: "origin/main",
				BehindCount: 3, CanFastForward: true, Message: "可安全快进同步 3 个提交",
			})
		case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/goal"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			if stVal, _ := body["status"].(string); stVal == "paused" {
				goalPaused = true
			} else if stVal == "active" {
				goalResumed = true
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/goal"):
			mu.Lock()
			goalCleared = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands":
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			sentDirectPrompt = p.Text
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: p.ID, State: "accepted"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.Workspace = "/repo/main"
		s.Sessions[sess.Key()] = cur
		s.Agents[sess.AgentID] = api.Agent{ID: sess.AgentID, Kind: "codex", Name: "Codex", Status: "connected"}
		s.Sidecar.Worktrees = []api.GitWorktreeEntry{
			{Path: "/repo/main", Branch: "main", IsMain: true, IsCurrent: true},
			{Path: "/repo/.worktrees/shadow-fix", Branch: "feat/shadow-fix", IsMain: false, Dirty: true, ChangedFiles: 4, Ahead: 2},
		}
		s.Tasks[sess.Key()] = []api.Task{{
			ID: "codex:goal:current", AgentID: sess.AgentID, SessionID: sess.ID,
			Kind: "todo", Title: "目标: 达成 100% 单元测试通过", Status: "running",
			Progress: map[string]any{"type": "goal", "native_status": "active", "turns_used": float64(2), "max_turns": float64(10)},
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}}
	})

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 1. Shadow worktree detected banner visible.
	if !tt.HasText("检测到阴影 Worktree（feat/shadow-fix）存在改动") {
		t.Fatalf("expected shadow worktree detection banner, texts=%v", tt.Texts())
	}

	// Open Sync Modal -> calls dry_run preview -> click "安全快进同步".
	if err := tt.Click("同步到主工作区"); err != nil {
		t.Fatalf("click 同步到主工作区 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return syncDryRun && tt.HasText("可安全快进同步 3 个提交")
	}, "worktree sync dry-run preview")

	if err := tt.Click("安全快进同步"); err != nil {
		t.Fatalf("click 安全快进同步 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		applied := syncApply
		mu.Unlock()
		v.wtMu.RLock()
		modalClosed := !v.wtSyncModalOpen
		v.wtMu.RUnlock()
		return applied && modalClosed
	}, "worktree sync applied and modal closed")
	_ = sentDirectPrompt

	// 2. GoalManager: Pause -> Resume -> Two-step confirmed Cancel.
	if !tt.HasText("目标进行中 · 第 2/10 轮") || !tt.HasText("达成 100% 单元测试通过") {
		t.Fatalf("expected GoalManager active goal pill, texts=%v", tt.Texts())
	}
	if err := tt.Click("暂停目标"); err != nil {
		t.Fatalf("click 暂停目标 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return goalPaused && tt.HasText("恢复")
	}, "goal paused")

	if err := tt.Click("恢复目标"); err != nil {
		t.Fatalf("click 恢复目标 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return goalResumed && tt.HasText("暂停")
	}, "goal resumed")

	if err := tt.Click("取消目标"); err != nil {
		t.Fatalf("click 取消目标 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认取消目标"); err != nil {
		t.Fatalf("click 确认取消目标 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return goalCleared
	}, "goal cleared")
}

// [CHAT-P1-04] Multi-Agent Parallel Review Modal: preserves existing user composer draft 100%,
// lets user toggle review agents, add custom lens, and dispatch directly without touching draft.
func TestWave4MultiAgentParallelReviewPreservesUserDraft(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var dispatchedText string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/commands" {
			var p api.CommandPayload
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			dispatchedText = p.Text
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Command{ID: p.ID, State: "accepted"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, _ := makeSeededStore()
	const userDraft = "这是用户正在编写的宝贵草稿，绝对不能被并行审查覆盖！"
	st.Update(func(s *state.State) {
		s.Composer.Input = userDraft
	})

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	v.setComposerInputText(userDraft)
	render := func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}
	tt := ui.NewTester(render, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Clicking "并行审查" opens modal and MUST NOT touch composer draft!
	if err := tt.Click("并行审查"); err != nil {
		t.Fatalf("click 并行审查 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("多代理并行白盒审查") {
		t.Fatalf("expected Multi-Agent Parallel Review modal open, texts=%v", tt.Texts())
	}
	var curInput string
	st.Read(func(s *state.State) { curInput = s.Composer.Input })
	if curInput != userDraft {
		t.Fatalf("opening Parallel Review overwrote user draft! got=%q want=%q", curInput, userDraft)
	}

	// Add a custom review lens & switch execution mode.
	if err := tt.Click("添加自定义视角"); err != nil {
		t.Fatalf("click 添加自定义视角 failed: %v", err)
	}
	tt.Frame()
	v.reviewNewLensTitleSig.Set("WASM 内存边界")
	v.reviewNewLensFocusSig.Set("检查大文件加载与全局事件清理")
	tt.Frame()
	if err := tt.Click("确认添加视角"); err != nil {
		t.Fatalf("click 确认添加视角 failed: %v", err)
	}
	tt.Frame()

	// Dispatch directly -> sends 4-agent review prompt while keeping userDraft 100% untouched!
	if err := tt.Click("派发并行审查"); err != nil {
		t.Fatalf("click 派发并行审查 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return dispatchedText != ""
	}, "parallel review command dispatched")

	mu.Lock()
	gotPrompt := dispatchedText
	mu.Unlock()
	if !strings.Contains(gotPrompt, "并发启动 4 个只读审查子代理") || !strings.Contains(gotPrompt, "WASM 内存边界") {
		t.Fatalf("unexpected parallel review prompt: %q", gotPrompt)
	}
	st.Read(func(s *state.State) { curInput = s.Composer.Input })
	if curInput != userDraft {
		t.Fatalf("dispatching Parallel Review modified user draft! got=%q want=%q", curInput, userDraft)
	}
}

// [CHAT-P1-22 + P2-02 + P2-03]
// 1. Quick Noosphere Capture lets user select Target Realm & Entry Kind (no hardcoded realm_work/insight)
// 2. Gateway/Quota/Auth/Context Smart Diagnostic Card with Settings/Accounts quick actions
// 3. workspaceEnvBadge does NOT mislabel Linux/SSH `/home/...` as "WSL"
// 4. Empty Git branch does NOT hardcode fake "master" in composer Row 1
func TestWave4QuickCaptureDiagnosticCardEnvBadgeAndGitBranch(t *testing.T) {
	ui.TakeTurn(t)

	// Part A: workspaceEnvBadgeForOS (CHAT-P2-02)
	if got := workspaceEnvBadgeForOS("linux", api.Session{Workspace: "/home/luwei/workspace/astrorder"}, api.Agent{Kind: "codex"}); got == "WSL" {
		t.Fatalf("native Linux /home/ path must NOT be labeled WSL, got %q", got)
	}
	if got := workspaceEnvBadgeForOS("windows", api.Session{Workspace: "/home/ubuntu/app", ConnectionID: "ssh-prod"}, api.Agent{Kind: "codex"}); got != "SSH" {
		t.Fatalf("remote SSH /home/ path should be labeled SSH (not WSL), got %q", got)
	}
	if got := workspaceEnvBadgeForOS("windows", api.Session{Workspace: `\\wsl.localhost\Ubuntu\home\u\proj`}, api.Agent{Kind: "codex"}); got != "WSL" {
		t.Fatalf("real WSL UNC path must be labeled WSL, got %q", got)
	}
	if got := workspaceEnvBadgeForOS("windows", api.Session{Workspace: "/home/luwei/proj", ConnectionID: "local"}, api.Agent{Kind: "codex"}); got != "WSL" {
		t.Fatalf("Windows local /home/ path must be labeled WSL, got %q", got)
	}

	// Part B: Empty Git branch never hardcodes "master" (CHAT-P2-03)
	stEmpty, sessEmpty := makeSeededStore()
	stEmpty.Update(func(s *state.State) {
		cur := s.Sessions[sessEmpty.Key()]
		cur.WorktreeBranch = ""
		s.Sessions[sessEmpty.Key()] = cur
		s.Composer.WorktreeBranch = ""
		s.Sidecar.GitStatus = api.GitStatus{}
		s.Sidecar.Worktrees = nil
	})
	vEmpty := New(stEmpty, nil, Callbacks{})
	ttEmpty := ui.NewTester(func() {
		ui.Current().SetTheme(theme.UITheme(false))
		vEmpty.Render()
		vEmpty.RenderOverlays()
	}, 1280, 820)
	t.Cleanup(ttEmpty.Close)
	ttEmpty.Frame()
	if ttEmpty.HasText("master") {
		t.Fatalf("empty Git branch must NOT display hardcoded 'master', texts=%v", ttEmpty.Texts())
	}

	// Part C: Quick Noosphere Capture Realm & Kind selection + Gateway Diagnostic Card (CHAT-P1-22)
	var mu sync.Mutex
	var capturedReq api.NoosphereCaptureRequest
	var captureDone atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/noosphere/capture" {
			var req api.NoosphereCaptureRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			capturedReq = req
			mu.Unlock()
			captureDone.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "memory": api.NoosphereMemory{ID: "mem-1", Title: req.Title}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		s.Noosphere.Glance.ActiveRealmID = "realm_work"
		s.Noosphere.Glance.Realms = []api.NoosphereRealm{
			{ID: "realm_work", Name: "工作"},
			{ID: "realm_arch", Name: "架构研究"},
		}
	})
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "asst-cap", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "决定采用 SQLite WAL + 幂等事件流。"},
	}, "")

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	v.recordSendDiagnosticError(sess.Key(), "HTTP 429: insufficient_quota exceeded for current model")

	tt := ui.NewTester(func() {
		ui.Current().SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	// Gateway Diagnostic Card shows quota guidance & navigates to accounts on click.
	if !tt.HasText("当前模型额度已用完或请求受限") {
		t.Fatalf("expected quota diagnostic card, texts=%v", tt.Texts())
	}
	if err := tt.Click("切换账号与配额"); err != nil {
		t.Fatalf("click 切换账号与配额 failed: %v", err)
	}
	route, sub := st.CurrentRoute()
	if route != state.RouteOps || sub != state.OpsTabAccounts {
		t.Fatalf("expected RouteOps/%s, got %s/%s", state.OpsTabAccounts, route, sub)
	}

	// Quick Noosphere Capture: open, pick realm "架构研究" and kind "决策", then save.
	v.toggleNoosphereCapture("asst-cap", "决定采用 SQLite WAL + 幂等事件流。")
	tt.Frame()
	if err := tt.Click("选择领域 架构研究"); err != nil {
		t.Fatalf("click 选择领域 架构研究 failed: %v", err)
	}
	if err := tt.Click("选择类型 决策"); err != nil {
		t.Fatalf("click 选择类型 决策 failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 failed: %v", err)
	}
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return captureDone.Load()
	}, "noosphere capture submitted")

	mu.Lock()
	gotCap := capturedReq
	mu.Unlock()
	if gotCap.RealmID != "realm_arch" || gotCap.Kind != "decision" {
		t.Fatalf("expected RealmID=realm_arch Kind=decision, got %+v", gotCap)
	}
}

func TestHandoffSummaryBannerHiddenAfterFirstTaskOrPaginatedHistory(t *testing.T) {
	ui.TakeTurn(t)
	st, sess := makeSeededStore()
	st.Update(func(s *state.State) {
		cur := s.Sessions[sess.Key()]
		cur.HandoffFromAgentID = "agy-wsl"
		cur.HandoffFromSessionID = "s-origin"
		cur.HasHandoffContext = true
		cur.HandoffContextConsumed = true
		s.Sessions[sess.Key()] = cur
	})
	v := New(st, nil, Callbacks{})
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1400, 900)
	t.Cleanup(tt.Close)

	// 1. First task after handoff (1 user message, no older history cursor) -> visible.
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "继续第一个交接任务"},
		{ID: "a1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "好的，正在继续。"},
	}, "")
	tt.Frame()
	if !tt.HasText("交接摘要") {
		t.Fatalf("expected handoff summary banner on first handed-off task, texts=%v", tt.Texts())
	}

	// 2. Second user turn -> banner must disappear permanently.
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "继续第一个交接任务"},
		{ID: "a1", AgentID: sess.AgentID, SessionID: sess.ID, Role: "assistant", Kind: "message", Text: "好的，正在继续。"},
		{ID: "u2", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "第二个任务"},
	}, "")
	tt.Frame()
	if tt.HasText("交接摘要") {
		t.Fatalf("expected handoff summary banner hidden after 2nd user turn, texts=%v", tt.Texts())
	}

	// 3. Even with only 1 user turn in current page, if NextCursor != "" (older history exists), hide it.
	st.SetMessages(sess.AgentID, sess.ID, []api.Message{
		{ID: "u50", AgentID: sess.AgentID, SessionID: sess.ID, Role: "user", Kind: "message", Text: "十天后的消息"},
	}, "cursor-older-page")
	tt.Frame()
	if tt.HasText("交接摘要") {
		t.Fatalf("expected handoff summary banner hidden when paginated older history exists, texts=%v", tt.Texts())
	}
}

func TestAntigravityUnboundEffortSelectorAllowedAndSwitchesModel(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var switchedModel string
	var switchedProvider string
	var setModelCalled atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/model") {
			var body struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			switchedProvider = body.Provider
			switchedModel = body.Model
			mu.Unlock()
			setModelCalled.Store(true)
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider:          body.Provider,
				Model:             body.Model,
				Effort:            "xhigh",
				SupportedEfforts:  []string{"low", "medium", "high", "xhigh"},
				ReasoningReadOnly: false,
				ModelReadOnly:     false,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer srv.Close()

	st, sess := makeSeededStore()
	seedAntigravityModels(st)
	// Simulate backend unbound Antigravity GET /model response:
	// read_only=false, model_read_only=false, reasoning_read_only=true.
	st.SetSessionModels([]api.ModelChoice{
		{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
		{Provider: "antigravity", Model: "gemini-neon-medium", Label: "Gemini Neon (medium)"},
		{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
		{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
	}, &api.SessionModelBinding{
		Provider:          "antigravity",
		Model:             "gemini-neon-high",
		Effort:            "high",
		ReadOnly:          false,
		ModelReadOnly:     false,
		ReasoningReadOnly: true,
	})

	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	v := New(st, cl, Callbacks{})
	tt := ui.NewTester(func() {
		ui.Current().SetTheme(theme.UITheme(false))
		v.Render()
		v.RenderOverlays()
	}, 1400, 900)
	t.Cleanup(tt.Close)
	tt.Frame()

	efforts := v.activeEffortOptions(v.snapshot())
	if len(efforts) != 4 {
		t.Fatalf("expected 4 effort options for grouped unbound Antigravity model, got %+v", efforts)
	}
	if !tt.HasText("高") {
		t.Fatalf("expected effort trigger button visible for unbound Antigravity session, texts=%v", tt.Texts())
	}

	v.selectEffort(v.snapshot(), "xhigh")
	waitUntilCondition(t, tt, 2*time.Second, func() bool {
		return setModelCalled.Load()
	}, "SetSessionModel called for effort switch")

	mu.Lock()
	gotProv, gotMod := switchedProvider, switchedModel
	mu.Unlock()
	if gotProv != "antigravity" || gotMod != "gemini-neon-xhigh" {
		t.Fatalf("expected antigravity/gemini-neon-xhigh, got %s/%s", gotProv, gotMod)
	}
	_ = sess
}
