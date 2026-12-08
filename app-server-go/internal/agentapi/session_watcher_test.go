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
