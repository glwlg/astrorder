package agentapi

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type mockHistoryRuntimeServer struct {
	pb.UnimplementedRuntimeQueryServer
	bySession map[string][][]byte
}

func (m mockHistoryRuntimeServer) GetHistoryPage(_ context.Context, req *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
	sid := req.GetSession().GetSessionId()
	rawItems := m.bySession[sid]
	items := make([]*pb.NativeJson, 0, len(rawItems))
	for _, b := range rawItems {
		items = append(items, &pb.NativeJson{Utf8Json: b})
	}
	return &pb.HistoryPageResponse{
		Session: req.GetSession(),
		Items:   items,
	}, nil
}

func setupMockGRPCWithHistory(t *testing.T, srv *mockSessionControlServer, bySession map[string][][]byte) (*daemonclient.Client, func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	pb.RegisterSessionControlServer(s, srv)
	pb.RegisterRuntimeQueryServer(s, mockHistoryRuntimeServer{bySession: bySession})
	go s.Serve(l)

	conn, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		s.Stop()
		l.Close()
		t.Fatal(err)
	}
	cli := &daemonclient.Client{
		Session: pb.NewSessionControlClient(conn),
		Runtime: pb.NewRuntimeQueryClient(conn),
	}
	return cli, func() {
		conn.Close()
		s.Stop()
		l.Close()
	}
}

type testEventSub struct {
	mu   sync.Mutex
	subs map[chan *store.Event]struct{}
}

func newTestEventSub() *testEventSub {
	return &testEventSub{subs: map[chan *store.Event]struct{}{}}
}

func (b *testEventSub) Subscribe() (<-chan *store.Event, func()) {
	ch := make(chan *store.Event, 32)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}

func (b *testEventSub) Emit(ev *store.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func TestSessionWatchDelegateNotifyOnCompleteAndProjectGrouping(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	wsDir := filepath.Join(t.TempDir(), "trusted-space")
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "codex", "kind": "codex", "name": "Codex", "status": "ready", "capabilities": []string{"chat", "stop"}})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":           "parent-1",
		"agent_id":     "codex",
		"title":        "指挥中枢",
		"workspace":    t.TempDir(),
		"status":       "idle",
		"profile_name": "default",
		"updated_at":   "2026-12-07T00:00:00Z",
	})
	projRow, err := st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"agent_id":      "codex",
		"project_id":    "proj-trusted-space",
		"project_name":  "可信空间",
		"workspace":     wsDir,
		"session_count": 0,
		"updated_at":    "2026-12-07T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}

	receipt := func(sid string, st pb.SessionStatus) *pb.CommandReceipt {
		return &pb.CommandReceipt{
			Accepted:       true,
			Session:        &pb.SessionRef{SessionId: sid, AgentId: strptr("codex")},
			Status:         st,
			OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
			Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
		}
	}
	native := &mockSessionControlServer{
		createResp: receipt("child-review-1", pb.SessionStatus_SESSION_STATUS_IDLE),
		sendResp:   receipt("child-review-1", pb.SessionStatus_SESSION_STATUS_RUNNING),
	}
	client, closeClient := setupMockGRPC(t, native)
	defer closeClient()

	evBus := newTestEventSub()
	wakeupCh := make(chan map[string]any, 4)

	rawH, err := NewHandler(Options{
		Context:          ctx,
		Store:            st,
		Client:           client,
		Publisher:        &recordingPublisher{},
		EventSub:         evBus,
		DefaultWorkspace: t.TempDir(),
		CommandSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			wakeupCh <- payload
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)
	h.sessionWatcher.pollInterval = 25 * time.Millisecond

	caller := map[string]any{
		"agent_id":      "codex",
		"connection_id": "local",
		"profile_name":  "default",
		"runtime":       "codex",
		"session_id":    "parent-1",
	}

	// Delegate with --project 可信空间 (omitting workspace) AND --notify-on-complete
	res, err := h.Invoke(ctx, "sessions.delegate", map[string]any{
		"operation_id":       "op-watch-1",
		"agent_id":           "codex",
		"title":              "方案只读审查",
		"project":            "可信空间",
		"prompt":             "请只读审查可信空间网关方案",
		"notify_on_complete": true,
		"caller":             caller,
	})
	if err != nil {
		t.Fatalf("sessions.delegate failed: %v", err)
	}
	resMap := res.(map[string]any)
	sessMap := resMap["session"].(map[string]any)
	if sessMap["project_id"] != projRow["project_id"] || sessMap["project_name"] != "可信空间" || sessMap["workspace"] != wsDir {
		t.Fatalf("expected child session bound to project 可信空间 & workspace %q, got %#v", wsDir, sessMap)
	}
	if _, ok := resMap["watch"].(SessionWatch); !ok {
		t.Fatalf("expected active watch returned in delegate response, got %#v", resMap)
	}

	// Verify child session stored in SQLite has project_id & project_name
	storedChild, err := st.GetSession(ctx, "codex", "child-review-1")
	if err != nil || storedChild["project_id"] != "proj-trusted-space" || storedChild["project_name"] != "可信空间" {
		t.Fatalf("stored child missing project binding: %#v err=%v", storedChild, err)
	}

	// Simulate child running -> completing with final assistant message
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "child-review-1",
		"agent_id":   "codex",
		"title":      "方案只读审查",
		"workspace":  wsDir,
		"status":     "running",
		"updated_at": "2026-12-07T00:01:00Z",
	})
	evBus.Emit(&store.Event{Type: "session.upsert", Data: map[string]any{"id": "child-review-1", "agent_id": "codex", "status": "running"}})

	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id":         "msg-final-1",
			"agent_id":   "codex",
			"session_id": "child-review-1",
			"role":       "assistant",
			"text":       "审查结论：网关鉴权链路无高危缺陷，建议补充限流熔断。",
		},
	})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "child-review-1",
		"agent_id":   "codex",
		"title":      "方案只读审查",
		"workspace":  wsDir,
		"status":     "idle",
		"updated_at": "2026-12-07T00:02:01Z",
	})
	evBus.Emit(&store.Event{Type: "session.upsert", Data: map[string]any{"id": "child-review-1", "agent_id": "codex", "status": "idle"}})

	select {
	case wakeup := <-wakeupCh:
		if wakeup["agent_id"] != "codex" || wakeup["session_id"] != "parent-1" {
			t.Fatalf("wakeup sent to wrong session: %#v", wakeup)
		}
		text, _ := wakeup["text"].(string)
		for _, want := range []string{"[子会话完成回调 · sessions.watch]", "codex::child-review-1", "方案只读审查", "已完成 (idle)"} {
			if !strings.Contains(text, want) {
				t.Fatalf("wakeup text missing %q:\n%s", want, text)
			}
		}
		if !strings.Contains(text, "AUDIT_OK") && !strings.Contains(text, "网关鉴权链路无高危缺陷") {
			t.Fatalf("wakeup text missing assistant summary:\n%s", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for parent completion wakeup")
	}

	// Verify watch moved from active to recent
	wRes, err := h.Invoke(ctx, "sessions.watches", map[string]any{"caller": caller})
	if err != nil {
		t.Fatalf("sessions.watches failed: %v", err)
	}
	wMap := wRes.(map[string]any)
	if wMap["active_count"] != 0 {
		t.Fatalf("expected 0 active watches after completion, got %#v", wMap)
	}
	h.sessionWatcher.Close()
}

func TestSessionWatchStandaloneErrorAndUnwatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "codex", "kind": "codex", "name": "Codex", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "parent-1", "agent_id": "codex", "title": "主控", "workspace": t.TempDir(), "status": "idle", "profile_name": "default", "updated_at": "2026-12-07T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "child-err", "agent_id": "codex", "title": "日志巡检", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-07T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "child-cancel", "agent_id": "codex", "title": "可取消任务", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-07T00:00:00Z"})

	wakeupCh := make(chan map[string]any, 4)
	rawH, err := NewHandler(Options{
		Context:   ctx,
		Store:     st,
		Publisher: &recordingPublisher{},
		CommandSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			wakeupCh <- payload
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)
	h.sessionWatcher.pollInterval = 20 * time.Millisecond

	caller := map[string]any{"agent_id": "codex", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "parent-1"}

	// Deduplication check
	r1, err := h.Invoke(ctx, "sessions.watch", map[string]any{"key": "codex::child-cancel", "caller": caller})
	if err != nil || r1.(map[string]any)["reused"] != false {
		t.Fatalf("first watch failed: %#v err=%v", r1, err)
	}
	r2, err := h.Invoke(ctx, "sessions.watch", map[string]any{"key": "codex::child-cancel", "caller": caller})
	if err != nil || r2.(map[string]any)["reused"] != true {
		t.Fatalf("expected deduplicated watch reused=true, got %#v err=%v", r2, err)
	}
	if _, err := h.Invoke(ctx, "sessions.unwatch", map[string]any{"key": "codex::child-cancel", "caller": caller}); err != nil {
		t.Fatalf("sessions.unwatch failed: %v", err)
	}

	// Error termination triggers failure wakeup
	if _, err := h.Invoke(ctx, "sessions.watch", map[string]any{"key": "codex::child-err", "caller": caller}); err != nil {
		t.Fatalf("sessions.watch(child-err) failed: %v", err)
	}
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "child-err", "agent_id": "codex", "title": "日志巡检", "workspace": t.TempDir(), "status": "error", "updated_at": "2026-12-07T00:01:00Z"})

	select {
	case wakeup := <-wakeupCh:
		text, _ := wakeup["text"].(string)
		if !strings.Contains(text, "异常终止") || !strings.Contains(text, "codex::child-err") {
			t.Fatalf("unexpected error wakeup text:\n%s", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for error wakeup")
	}
	h.sessionWatcher.Close()
}

func TestSessionWatchPersistsAndRecoversAfterRestart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "watch_restart.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "codex", "kind": "codex", "name": "Codex", "status": "ready", "capabilities": []string{"chat"}})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "parent-r", "agent_id": "codex", "title": "主控分身", "workspace": t.TempDir(), "status": "idle", "updated_at": "2026-12-08T01:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "child-r", "agent_id": "codex", "title": "后台代码优化", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-08T01:00:01Z"})

	// Instance 1 starts watching child-r, then shuts down (simulating astrorder-app.exe hot restart)
	rawH1, err := NewHandler(Options{
		Context:   ctx,
		Store:     st,
		Publisher: &recordingPublisher{},
		CommandSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h1 := rawH1.(*Handler)
	h1.sessionWatcher.pollInterval = 25 * time.Millisecond

	caller := map[string]any{"agent_id": "codex", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "parent-r"}
	if _, err := h1.Invoke(ctx, "sessions.watch", map[string]any{"key": "codex::child-r", "caller": caller}); err != nil {
		t.Fatalf("sessions.watch on instance 1 failed: %v", err)
	}
	// Close instance 1 without canceling the watch (hot restart)
	h1.sessionWatcher.Close()

	// While app-server was down, sessiond finished the child session and wrote final assistant reply.
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id": "child-r", "agent_id": "codex", "title": "后台代码优化",
		"workspace": t.TempDir(), "status": "idle", "updated_at": "2026-12-08T01:02:01Z",
	})

	// Instance 2 boots against the same SQLite store (with mock gRPC returning final native history)
	// and should immediately recover & wake parent-r with the child's reply summary.
	native2 := &mockSessionControlServer{}
	client2, closeClient2 := setupMockGRPCWithHistory(t, native2, map[string][][]byte{
		"child-r": {
			[]byte(`{"item":{"id":"msg-child-final","type":"agentMessage","text":"全部 5 项优化已部署验证完毕。"}}`),
		},
	})
	defer closeClient2()

	wakeupCh := make(chan map[string]any, 4)
	rawH2, err := NewHandler(Options{
		Context:   ctx,
		Store:     st,
		Client:    client2,
		Publisher: &recordingPublisher{},
		CommandSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			wakeupCh <- payload
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h2 := rawH2.(*Handler)
	defer h2.sessionWatcher.Close()

	select {
	case wakeup := <-wakeupCh:
		text, _ := wakeup["text"].(string)
		if !strings.Contains(text, "[子会话完成回调 · sessions.watch]") || !strings.Contains(text, "全部 5 项优化已部署验证完毕") {
			t.Fatalf("unexpected recovered wakeup text:\n%s", text)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for recovered post-restart watch wakeup")
	}

	// Persisted active watch list should now be empty so a 3rd restart won't double-fire
	active, _ := h2.sessionWatcher.List("codex::parent-r")
	if len(active) != 0 {
		t.Fatalf("expected 0 active watches after recovered completion, got %d", len(active))
	}
}

func TestSessionWatchProgressExtractionAndDeduplication(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "watch_progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "antigravity", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "voice-child", "agent_id": "antigravity", "title": "语音管家", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-09T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "text-child", "agent_id": "antigravity", "title": "文字管家", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-09T00:00:00Z"})

	evBus := newTestEventSub()
	rawH, err := NewHandler(Options{
		Context:   ctx,
		Store:     st,
		Publisher: &recordingPublisher{},
		EventSub:  evBus,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)
	h.sessionWatcher.pollInterval = 200 * time.Millisecond
	defer h.sessionWatcher.Close()

	var mu sync.Mutex
	var got []SessionWatchActivity
	h.SetOnConciergeWatchProgress(func(_ context.Context, act SessionWatchActivity) {
		mu.Lock()
		got = append(got, act)
		mu.Unlock()
	})
	waitActivities := func(want int) []SessionWatchActivity {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(got)
			cp := append([]SessionWatchActivity(nil), got...)
			mu.Unlock()
			if n >= want {
				return cp
			}
			time.Sleep(10 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]SessionWatchActivity(nil), got...)
	}

	// Start one progress-enabled watch (voice mode) and one disabled watch (text mode)
	wVoice, _, err := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
		ParentKey:           "concierge_steward",
		ChildAgentID:        "antigravity",
		ChildSessionID:      "voice-child",
		ChildTitle:          "语音管家",
		TurnID:              "turn-voice-1",
		EmitProgress:        true,
		WaitForNewReplyOnly: true,
	})
	if err != nil {
		t.Fatalf("start voice watch: %v", err)
	}
	if _, _, err := h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
		ParentKey:           "concierge_steward",
		ChildAgentID:        "antigravity",
		ChildSessionID:      "text-child",
		ChildTitle:          "文字管家",
		TurnID:              "turn-text-1",
		EmitProgress:        false,
		WaitForNewReplyOnly: true,
	}); err != nil {
		t.Fatalf("start text watch: %v", err)
	}
	// Let subscriber goroutines attach
	time.Sleep(30 * time.Millisecond)

	// 0. Non-voice watch must NOT emit anything
	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id": "agy:tool:ignored-1", "agent_id": "antigravity", "session_id": "text-child",
			"role": "tool", "kind": "tool",
			"tool": map[string]any{"name": "run_command", "status": "running", "arguments": map[string]any{"CommandLine": "ls"}},
		},
	})

	// 1. Antigravity message.upsert (running, stringified JSON arguments) -> emitted
	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id": "agy:tool:call-1", "agent_id": "antigravity", "session_id": "voice-child",
			"role": "tool", "kind": "tool",
			"tool": map[string]any{
				"name":      "run_command",
				"status":    "running",
				"arguments": `{"CommandLine":"where chrome","toolSummary":"Check Chrome"}`,
			},
		},
	})
	// Duplicate with same normalized ID (without prefix) -> skipped
	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id": "call-1", "agent_id": "antigravity", "session_id": "voice-child",
			"role": "tool", "kind": "tool",
			"tool": map[string]any{
				"name":      "run_command",
				"status":    "running",
				"arguments": map[string]any{"CommandLine": "where chrome"},
			},
		},
	})
	// Terminal status on Antigravity tool -> skipped
	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id": "agy:tool:call-done", "agent_id": "antigravity", "session_id": "voice-child",
			"role": "tool", "kind": "tool",
			"tool": map[string]any{"name": "run_command", "status": "completed", "arguments": map[string]any{"CommandLine": "echo hi"}},
		},
	})

	// 2. Bare task.upsert (NO detail) followed by enriched task.live (WITH detail) -> BOTH emitted (enriched allowed once), 3rd duplicate skipped!
	evBus.Emit(&store.Event{
		Type: "task.upsert",
		Data: map[string]any{
			"id": "hermes:tool:call-2", "agent_id": "antigravity", "session_id": "voice-child",
			"kind": "tool", "title": "read_file", "status": "running",
			"progress": map[string]any{"source": "hermes"},
		},
	})
	evBus.Emit(&store.Event{
		Type: "task.live",
		Data: map[string]any{
			"id": "hermes:tool:call-2", "agent_id": "antigravity", "session_id": "voice-child",
			"kind": "tool", "title": "read_file", "status": "running",
			"progress": map[string]any{"tool": "read_file", "arguments": map[string]any{"Path": "/skills/astrorder-browser/SKILL.md"}},
		},
	})
	evBus.Emit(&store.Event{
		Type: "task.live",
		Data: map[string]any{
			"id": "call-2", "agent_id": "antigravity", "session_id": "voice-child",
			"kind": "tool", "title": "read_file", "status": "running",
			"progress": map[string]any{"tool": "read_file", "arguments": map[string]any{"Path": "/skills/astrorder-browser/SKILL.md"}},
		},
	})

	// 3. Codex task.live (subagent) and completed task.live (skipped)
	evBus.Emit(&store.Event{
		Type: "task.live",
		Data: map[string]any{
			"id": "codex:subagent:sub-1", "agent_id": "antigravity", "session_id": "voice-child",
			"kind": "subagent", "title": "调研架构", "status": "running",
			"progress": map[string]any{"agent_path": "researcher", "summary": "inspect codebase"},
		},
	})
	evBus.Emit(&store.Event{
		Type: "task.live",
		Data: map[string]any{
			"id": "codex:tool:done-1", "agent_id": "antigravity", "session_id": "voice-child",
			"kind": "tool", "title": "commandExecution", "status": "failed", "command": "go test",
		},
	})

	// 4. Codex notification item/started (webSearch)
	evBus.Emit(&store.Event{
		Type: "codex.notification",
		Data: map[string]any{
			"agent_id": "antigravity", "session_id": "voice-child",
			"frame": map[string]any{
				"method": "item/started",
				"params": map[string]any{
					"threadId": "voice-child",
					"item":     map[string]any{"id": "ws-1", "type": "webSearch", "query": "Go 1.24"},
				},
			},
		},
	})

	// 5. Approval upsert (pending emitted, approved skipped)
	evBus.Emit(&store.Event{
		Type: "approval.upsert",
		Data: map[string]any{
			"id": "appr-1", "agent_id": "antigravity", "session_id": "voice-child",
			"state": "pending", "title": "运行脚本", "summary": "确认执行桌面操作",
		},
	})
	evBus.Emit(&store.Event{
		Type: "approval.upsert",
		Data: map[string]any{
			"id": "appr-2", "agent_id": "antigravity", "session_id": "voice-child",
			"state": "approved", "title": "已批准项",
		},
	})

	// 6. Thinking signals emitted ONCE per watch
	evBus.Emit(&store.Event{
		Type: "message.delta",
		Data: map[string]any{
			"id": "think-1", "agent_id": "antigravity", "session_id": "voice-child",
			"role": "assistant", "kind": "thinking", "text": "step 1...",
		},
	})
	evBus.Emit(&store.Event{
		Type: "message.upsert",
		Data: map[string]any{
			"id": "think-2", "agent_id": "antigravity", "session_id": "voice-child",
			"role": "assistant", "kind": "message", "thinking": "step 2...",
		},
	})

	acts := waitActivities(7)
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	acts = append([]SessionWatchActivity(nil), got...)
	mu.Unlock()

	if len(acts) != 7 {
		t.Fatalf("expected exactly 7 extracted activities, got %d: %#v", len(acts), acts)
	}
	for _, a := range acts {
		if a.TurnID != "turn-voice-1" || a.WatchID != wVoice.ID || a.ChildSessionID != "voice-child" {
			t.Fatalf("unexpected activity metadata: %#v", a)
		}
	}

	// #0: Antigravity run_command
	if acts[0].ActivityID != "call-1" || acts[0].Kind != "command" || acts[0].Command != "where chrome" || acts[0].Summary != "Check Chrome" {
		t.Fatalf("unexpected activity[0]: %#v", acts[0])
	}
	// #1: bare task.upsert (normalized ID call-2, no detail)
	if acts[1].ActivityID != "call-2" || acts[1].Path != "" {
		t.Fatalf("unexpected activity[1]: %#v", acts[1])
	}
	// #2: enriched task.live (normalized ID call-2, with path)
	if acts[2].ActivityID != "call-2" || acts[2].Path != "/skills/astrorder-browser/SKILL.md" {
		t.Fatalf("unexpected activity[2]: %#v", acts[2])
	}
	// #3: subagent
	if acts[3].Kind != "subagent" || acts[3].SubagentRole != "researcher" {
		t.Fatalf("unexpected activity[3]: %#v", acts[3])
	}
	// #4: codex webSearch
	if acts[4].ActivityID != "ws-1" || acts[4].ToolName != "webSearch" || acts[4].Query != "Go 1.24" {
		t.Fatalf("unexpected activity[4]: %#v", acts[4])
	}
	// #5: approval
	if acts[5].Kind != "approval" || acts[5].ActivityID != "appr-1" || acts[5].Title != "运行脚本" {
		t.Fatalf("unexpected activity[5]: %#v", acts[5])
	}
	// #6: thinking (only once!)
	if acts[6].Kind != "thinking" {
		t.Fatalf("unexpected activity[6]: %#v", acts[6])
	}
}

func TestSendToStewardSessionPassesVoiceModeAndTurnIDToWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "steward_voice_watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	wsDir := t.TempDir()
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "codex", "kind": "codex", "name": "Codex", "status": "ready", "capabilities": []string{"chat"}})
	receipt := func(sid string, st pb.SessionStatus) *pb.CommandReceipt {
		return &pb.CommandReceipt{
			Accepted:       true,
			Session:        &pb.SessionRef{SessionId: sid, AgentId: strptr("codex")},
			Status:         st,
			OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
			Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
		}
	}
	native := &mockSessionControlServer{
		createResp: receipt("stwd-sess-1", pb.SessionStatus_SESSION_STATUS_IDLE),
		sendResp:   receipt("stwd-sess-1", pb.SessionStatus_SESSION_STATUS_RUNNING),
	}
	client, closeClient := setupMockGRPCWithHistory(t, native, map[string][][]byte{})
	defer closeClient()
	client.Runtime = &mockBotRuntimeQuery{RuntimeQueryClient: client.Runtime}

	rawH, err := NewHandler(Options{
		Context:          ctx,
		Store:            st,
		Client:           client,
		Publisher:        &recordingPublisher{},
		EventSub:         newTestEventSub(),
		DefaultWorkspace: wsDir,
		CommandSubmit: func(_ context.Context, payload map[string]any) (map[string]any, error) {
			return map[string]any{"id": payload["id"], "state": "accepted"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)
	h.sessionWatcher.pollInterval = 200 * time.Millisecond
	defer h.sessionWatcher.Close()

	// Path B (create new session) with VoiceMode=true
	resB, err := h.SendToStewardSession(ctx, StewardTurnRequest{
		OperationID: "stwd-op-b",
		AgentID:     "codex",
		Workspace:   wsDir,
		Prompt:      "帮我打开哔哩哔哩",
		VoiceMode:   true,
	})
	if err != nil || resB.WatchID == "" {
		t.Fatalf("Path B SendToStewardSession failed: res=%#v err=%v", resB, err)
	}
	h.sessionWatcher.mu.Lock()
	entryB := h.sessionWatcher.watches[resB.WatchID]
	turnB, emitB := entryB.turnID, entryB.emitProgress
	h.sessionWatcher.mu.Unlock()
	if turnB != "stwd-op-b" || !emitB {
		t.Fatalf("Path B watch missing TurnID/EmitProgress: turnID=%q emitProgress=%v", turnB, emitB)
	}

	// Path A (continue existing session) with VoiceMode=false
	resA, err := h.SendToStewardSession(ctx, StewardTurnRequest{
		OperationID:        "stwd-op-a-text",
		ExistingSessionKey: resB.SessionKey,
		AgentID:            "codex",
		Workspace:          wsDir,
		Prompt:             "纯文字追问",
		VoiceMode:          false,
	})
	if err != nil || resA.WatchID == "" {
		t.Fatalf("Path A SendToStewardSession failed: res=%#v err=%v", resA, err)
	}
	h.sessionWatcher.mu.Lock()
	entryA := h.sessionWatcher.watches[resA.WatchID]
	turnA, emitA := entryA.turnID, entryA.emitProgress
	h.sessionWatcher.mu.Unlock()
	if turnA != "stwd-op-a-text" || emitA {
		t.Fatalf("Path A text watch expected turnID=stwd-op-a-text emitProgress=false, got turnID=%q emitProgress=%v", turnA, emitA)
	}

	// Path A (continue existing session) with VoiceMode=true
	resAVoice, err := h.SendToStewardSession(ctx, StewardTurnRequest{
		OperationID:        "stwd-op-a-voice",
		ExistingSessionKey: resB.SessionKey,
		AgentID:            "codex",
		Workspace:          wsDir,
		Prompt:             "语音追问",
		VoiceMode:          true,
	})
	if err != nil || resAVoice.WatchID == "" {
		t.Fatalf("Path A voice SendToStewardSession failed: res=%#v err=%v", resAVoice, err)
	}
	h.sessionWatcher.mu.Lock()
	entryAV := h.sessionWatcher.watches[resAVoice.WatchID]
	turnAV, emitAV := entryAV.turnID, entryAV.emitProgress
	h.sessionWatcher.mu.Unlock()
	if turnAV != "stwd-op-a-voice" || !emitAV {
		t.Fatalf("Path A voice watch expected turnID=stwd-op-a-voice emitProgress=true, got turnID=%q emitProgress=%v", turnAV, emitAV)
	}
}

func TestSessionWatchStewardCompletesWhenBackgroundKeepsSessionRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "steward_bg_running.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity-ssh", "name": "Antigravity", "status": "ready"})
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id":   "agy",
		"id":         "sess-life",
		"title":      "今晚吃什么",
		"workspace":  "/home/luwei/.astrorder/noosphere-realms/life",
		"status":     "running",
		"updated_at": "2026-12-09T11:03:13Z",
	}); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	evSub := newTestEventSub()
	rawH, err := NewHandler(Options{
		Context:   ctx,
		Store:     st,
		Publisher: &recordingPublisher{},
		EventSub:  evSub,
	})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)
	h.sessionWatcher.pollInterval = 25 * time.Millisecond
	h.sessionWatcher.settledUsageQuiet = 40 * time.Millisecond
	h.sessionWatcher.settledSilentQuiet = 200 * time.Millisecond
	defer h.sessionWatcher.Close()

	completedCh := make(chan SessionWatch, 1)
	h.SetOnConciergeWatchCompleted(func(_ context.Context, rec SessionWatch) {
		completedCh <- rec
	})

	var progressActs []SessionWatchActivity
	var progressMu sync.Mutex
	h.SetOnConciergeWatchProgress(func(_ context.Context, act SessionWatchActivity) {
		progressMu.Lock()
		progressActs = append(progressActs, act)
		progressMu.Unlock()
	})

	_, _, err = h.sessionWatcher.Start(ctx, sessionWatchStartOpts{
		ParentKey:              "concierge_steward",
		ChildAgentID:           "agy",
		ChildSessionID:         "sess-life",
		ChildTitle:             "今晚吃什么",
		TurnID:                 "stwd-dj",
		EmitProgress:           true,
		WaitForNewReplyOnly:    true,
		BaselineAssistantCount: 9,
		BaselineAssistantID:    "antigravity:sess-life:134",
	})
	if err != nil {
		t.Fatalf("Start watch: %v", err)
	}
	time.Sleep(15 * time.Millisecond)

	// 1. Antigravity emits rich message.upsert(role="tool") followed 4ms later by stripped task.live twin.
	evSub.Emit(&store.Event{
		Type:      "message.upsert",
		AgentID:   "agy",
		SessionID: "sess-life",
		Data: map[string]any{
			"id":   "antigravity:sess-life:live:64",
			"role": "tool",
			"kind": "tool",
			"tool": map[string]any{
				"id":     "antigravity:sess-life:live:64",
				"name":   "run_command",
				"status": "running",
				"arguments": map[string]any{
					"command":     "astrorder-agent ext call desktop-control click",
					"summary":     "点击播放劲爆DJ热播歌单",
					"toolSummary": "点击播放劲爆DJ热播歌单",
				},
			},
		},
	})
	evSub.Emit(&store.Event{
		Type:      "task.live",
		AgentID:   "agy",
		SessionID: "sess-life",
		Data: map[string]any{
			"id":     "agy:tool:call_13340998",
			"kind":   "tool",
			"title":  "astrorder-agent ext call desktop-control click",
			"status": "running",
			"progress": map[string]any{
				"source":        "antigravity",
				"tool":          "run_command",
				"native_status": "in_progress",
			},
		},
	})
	// Tool completes.
	evSub.Emit(&store.Event{
		Type:      "message.upsert",
		AgentID:   "agy",
		SessionID: "sess-life",
		Data: map[string]any{
			"id":   "antigravity:sess-life:live:64",
			"role": "tool",
			"kind": "tool",
			"tool": map[string]any{
				"id":     "antigravity:sess-life:live:64",
				"name":   "run_command",
				"status": "completed",
			},
		},
	})
	// Final assistant reply + post-turn token.usage arrive while sessions.status STAYS "running"!
	evSub.Emit(&store.Event{
		Type:      "message.upsert",
		AgentID:   "agy",
		SessionID: "sess-life",
		Data: map[string]any{
			"id":   "antigravity:sess-life:live:66",
			"role": "assistant",
			"kind": "message",
			"text": "已经帮你切到劲爆 DJ 热播歌单并放起来啦。",
		},
	})
	evSub.Emit(&store.Event{
		Type:      "token.usage",
		AgentID:   "agy",
		SessionID: "sess-life",
		Data: map[string]any{
			"agent_id":   "agy",
			"session_id": "sess-life",
			"source":     "acp_usage_update",
		},
	})

	select {
	case rec := <-completedCh:
		if rec.State != SessionWatchStateCompleted {
			t.Fatalf("expected completed watch state, got %+v", rec)
		}
		if rec.ReplySummary != "已经帮你切到劲爆 DJ 热播歌单并放起来啦。" {
			t.Fatalf("unexpected reply summary: %q", rec.ReplySummary)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("Steward watch hung forever while session remained running due to background app")
	}

	progressMu.Lock()
	defer progressMu.Unlock()
	if len(progressActs) != 1 || progressActs[0].Summary != "点击播放劲爆DJ热播歌单" {
		t.Fatalf("expected exactly 1 rich Antigravity progress activity (stripped task.live twin skipped), got %+v", progressActs)
	}
}
