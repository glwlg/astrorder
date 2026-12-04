package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type idleReconnectFakeDaemon struct {
	pb.UnimplementedDaemonControlServer
	pb.UnimplementedRuntimeQueryServer
	pb.UnimplementedSessionControlServer

	mu               sync.Mutex
	daemonID         string
	sessions         []*pb.SessionSnapshot
	disconnectCalls  []string
	attachCalls      []string
	refuseDisconnect map[string]string
}

func (f *idleReconnectFakeDaemon) GetCapabilities(_ context.Context, _ *pb.GetCapabilitiesRequest) (*pb.GetCapabilitiesResponse, error) {
	return &pb.GetCapabilitiesResponse{
		ProtocolMajor: 1,
		ProtocolMinor: 0,
		DaemonId:      f.daemonID,
		Services: []string{
			"astrorder.sessiond.v1.ConnectorIngress",
			"astrorder.sessiond.v1.DaemonControl",
			"astrorder.sessiond.v1.EventStream",
			"astrorder.sessiond.v1.ModelConfig",
			"astrorder.sessiond.v1.OperationQuery",
			"astrorder.sessiond.v1.RuntimeQuery",
			"astrorder.sessiond.v1.SessionControl",
			"astrorder.sessiond.v1.TerminalStream",
		},
		CanonicalizationVersions: []pb.CanonicalizationVersion{
			pb.CanonicalizationVersion_CANONICALIZATION_VERSION_LEGACY_JSON_V1,
			pb.CanonicalizationVersion_CANONICALIZATION_VERSION_ASTRORDER_OPERATION_V1,
		},
		MaxWireBytes:       pb.ContractLimit_CONTRACT_LIMIT_MAX_GRPC_WIRE_BYTES,
		MaxBusinessBytes:   pb.ContractLimit_CONTRACT_LIMIT_MAX_COMPAT_BUSINESS_BYTES,
		EventStreamVersion: pb.EventStreamVersion_EVENT_STREAM_VERSION_V1,
		OperationLookup:    true,
	}, nil
}

func (f *idleReconnectFakeDaemon) GetStatus(_ context.Context, _ *pb.GetStatusRequest) (*pb.GetStatusResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := append([]*pb.SessionSnapshot(nil), f.sessions...)
	return &pb.GetStatusResponse{
		DaemonId: f.daemonID,
		Sessions: copied,
	}, nil
}

func (f *idleReconnectFakeDaemon) DisconnectRuntime(_ context.Context, r *pb.DisconnectRuntimeRequest) (*pb.DisconnectRuntimeResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.GetTarget().GetConnectionId()
	if key == "" {
		key = "local"
	}
	targetKey := key + ":" + r.GetTarget().GetRuntime().String()
	if reason, refuse := f.refuseDisconnect[targetKey]; refuse && !r.GetConfirmActive() {
		return nil, status.Error(codes.FailedPrecondition, reason)
	}
	f.disconnectCalls = append(f.disconnectCalls, targetKey)
	return &pb.DisconnectRuntimeResponse{
		DaemonId:       f.daemonID,
		OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
		Disconnected:   true,
	}, nil
}

func (f *idleReconnectFakeDaemon) AttachSession(_ context.Context, r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := r.GetTarget().GetConnectionId()
	if key == "" {
		key = "local"
	}
	targetKey := key + ":" + r.GetTarget().GetRuntime().String()
	f.attachCalls = append(f.attachCalls, targetKey)
	return &pb.SessionReceipt{
		DaemonId: f.daemonID,
		Session:  r.GetSession(),
		Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
		Attached: true,
	}, nil
}

type stubExecutableResolver struct {
	paths map[string]string
}

func (r *stubExecutableResolver) Resolve(_ context.Context, kind string, _ map[string]any) (string, error) {
	if p, ok := r.paths[kind]; ok {
		return p, nil
	}
	return "/usr/local/bin/" + kind, nil
}

func boolPtr(v bool) *bool { return &v }

func setupIdleReconnectFixture(t *testing.T, fake *idleReconnectFakeDaemon) (*Handler, *store.Store) {
	t.Helper()
	if fake.daemonID == "" {
		fake.daemonID = "daemon-maint-test"
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "app.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	pb.RegisterDaemonControlServer(srv, fake)
	pb.RegisterRuntimeQueryServer(srv, fake)
	pb.RegisterSessionControlServer(srv, fake)
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = ln.Close()
	})

	client, err := daemonclient.Dial(t.Context(), daemonclient.Config{
		Target:     ln.Addr().String(),
		Credential: "test-token",
	})
	if err != nil {
		t.Fatalf("dial daemon: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	h, err := NewHandler(Options{
		Store:            st,
		Client:           client,
		RemoteExecutable: &stubExecutableResolver{paths: map[string]string{"antigravity": "/home/u/.local/bin/agy", "codex": "/usr/bin/codex"}},
	})
	if err != nil {
		t.Fatalf("new handler: %v", err)
	}
	return h, st
}

func TestIdleReconnectWindowStateSameDayAndOvernight(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)

	// Same-day 03:00-06:00
	in, key, next := idleReconnectWindowState(time.Date(2026, 12, 4, 2, 30, 0, 0, loc), "03:00", "06:00")
	if in || key != "" || next.Hour() != 3 || next.Day() != 4 {
		t.Fatalf("before same-day window unexpected: in=%v key=%q next=%v", in, key, next)
	}
	in, key, _ = idleReconnectWindowState(time.Date(2026, 12, 4, 3, 15, 0, 0, loc), "03:00", "06:00")
	if !in || key != "2026-12-04" {
		t.Fatalf("inside same-day window unexpected: in=%v key=%q", in, key)
	}
	in, _, next = idleReconnectWindowState(time.Date(2026, 12, 4, 6, 0, 0, 0, loc), "03:00", "06:00")
	if in || next.Day() != 5 || next.Hour() != 3 {
		t.Fatalf("at window end should be outside and schedule tomorrow: in=%v next=%v", in, next)
	}

	// Overnight 23:00-05:00
	in, key, _ = idleReconnectWindowState(time.Date(2026, 12, 4, 23, 30, 0, 0, loc), "23:00", "05:00")
	if !in || key != "2026-12-04" {
		t.Fatalf("overnight pre-midnight unexpected: in=%v key=%q", in, key)
	}
	in, key, _ = idleReconnectWindowState(time.Date(2026, 12, 5, 1, 20, 0, 0, loc), "23:00", "05:00")
	if !in || key != "2026-12-04" {
		t.Fatalf("overnight post-midnight must keep same window key 2026-12-04: in=%v key=%q", in, key)
	}
	in, _, next = idleReconnectWindowState(time.Date(2026, 12, 5, 5, 0, 0, 0, loc), "23:00", "05:00")
	if in || next.Day() != 5 || next.Hour() != 23 {
		t.Fatalf("after overnight end unexpected: in=%v next=%v", in, next)
	}
}

func TestIdleReconnectHTTPSettingsValidationAndManualRun(t *testing.T) {
	wslID := "wsl"
	fake := &idleReconnectFakeDaemon{
		sessions: []*pb.SessionSnapshot{
			{
				Session:      &pb.SessionRef{SessionId: "probe-codex-local"},
				Runtime:      pb.RuntimeKind_RUNTIME_KIND_CODEX.Enum(),
				Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
				RuntimeOwned: boolPtr(true),
			},
			{
				Session:      &pb.SessionRef{SessionId: "probe-antigravity-wsl", ConnectionId: &wslID},
				Runtime:      pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH.Enum(),
				Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
				RuntimeOwned: boolPtr(true),
			},
		},
	}
	h, st := setupIdleReconnectFixture(t, fake)
	if _, err := st.SaveSSHConnection(t.Context(), map[string]any{"id": "wsl", "host": "127.0.0.1", "user": "luwei"}); err != nil {
		t.Fatal(err)
	}

	// Default GET returns enabled=true 03:00-06:00 10m
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, idleReconnectPath, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET default failed: %d %s", w.Code, w.Body.String())
	}
	var got IdleReconnectStatusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Settings.Enabled || got.Settings.WindowStart != "03:00" || got.Settings.WindowEnd != "06:00" || got.Settings.MinIdleMin != 10 {
		t.Fatalf("unexpected default settings: %+v", got.Settings)
	}

	// Invalid PUT (same start & end) -> 422
	badBody, _ := json.Marshal(IdleReconnectSettings{Enabled: true, WindowStart: "04:00", WindowEnd: "04:00", MinIdleMin: 10})
	wBad := httptest.NewRecorder()
	h.ServeHTTP(wBad, httptest.NewRequest(http.MethodPut, idleReconnectPath, bytes.NewReader(badBody)))
	if wBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for equal start/end, got %d %s", wBad.Code, wBad.Body.String())
	}

	// Valid PUT updates policy
	okBody, _ := json.Marshal(IdleReconnectSettings{Enabled: true, WindowStart: "02:30", WindowEnd: "05:30", MinIdleMin: 15})
	wOK := httptest.NewRecorder()
	h.ServeHTTP(wOK, httptest.NewRequest(http.MethodPut, idleReconnectPath, bytes.NewReader(okBody)))
	if wOK.Code != http.StatusOK {
		t.Fatalf("valid PUT failed: %d %s", wOK.Code, wOK.Body.String())
	}

	// Manual run when completely idle reconnects BOTH local codex and remote wsl antigravity.
	wRun := httptest.NewRecorder()
	h.ServeHTTP(wRun, httptest.NewRequest(http.MethodPost, idleReconnectRunPath, nil))
	if wRun.Code != http.StatusOK {
		t.Fatalf("manual run failed: %d %s", wRun.Code, wRun.Body.String())
	}
	var runResp IdleReconnectStatusResponse
	if err := json.Unmarshal(wRun.Body.Bytes(), &runResp); err != nil {
		t.Fatal(err)
	}
	if runResp.LastRun == nil || runResp.LastRun.Status != "completed" || runResp.LastRun.Reconnected != 2 {
		t.Fatalf("expected 2 reconnected agents, got %+v", runResp.LastRun)
	}
	if len(fake.disconnectCalls) != 2 || len(fake.attachCalls) != 2 {
		t.Fatalf("expected 2 disconnect & 2 attach calls, got disc=%v attach=%v", fake.disconnectCalls, fake.attachCalls)
	}
}

func TestIdleReconnectSchedulerDefersWhenBusyAndRunsOncePerWindow(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	wslID := "wsl"
	fake := &idleReconnectFakeDaemon{
		sessions: []*pb.SessionSnapshot{
			{
				Session:      &pb.SessionRef{SessionId: "probe-antigravity-wsl", ConnectionId: &wslID},
				Runtime:      pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH.Enum(),
				Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
				RuntimeOwned: boolPtr(true),
			},
			{
				Session:      &pb.SessionRef{SessionId: "active-work-1", ConnectionId: &wslID},
				Runtime:      pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH.Enum(),
				Status:       pb.SessionStatus_SESSION_STATUS_RUNNING,
				RuntimeOwned: boolPtr(true),
			},
		},
	}
	h, st := setupIdleReconnectFixture(t, fake)
	if _, err := st.SaveSSHConnection(t.Context(), map[string]any{"id": "wsl", "host": "127.0.0.1", "user": "luwei"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 3, 0, 0, 0, loc)
	h.idleReconnect.location = loc
	h.idleReconnect.nowFn = func() time.Time { return now }

	// 1. Inside window, but live session is RUNNING -> must NOT disconnect or start cooldown.
	h.tickIdleReconnect(t.Context())
	now = now.Add(15 * time.Minute)
	h.tickIdleReconnect(t.Context())
	if len(fake.disconnectCalls) != 0 {
		t.Fatalf("must not reconnect while a live session is running: %v", fake.disconnectCalls)
	}

	// 2. Live session finishes (IDLE), but an active task exists in store -> still blocked!
	fake.mu.Lock()
	fake.sessions[1].Status = pb.SessionStatus_SESSION_STATUS_IDLE
	fake.mu.Unlock()
	if _, err := st.UpsertTask(t.Context(), map[string]any{
		"id": "task-1", "agent_id": "antigravity-wsl", "session_id": "active-work-1",
		"kind": "subagent", "title": "sub", "status": "running",
		"created_at": "2026-12-04T03:00:00Z", "updated_at": "2026-12-04T03:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	h.tickIdleReconnect(t.Context())
	now = now.Add(15 * time.Minute)
	h.tickIdleReconnect(t.Context())
	if len(fake.disconnectCalls) != 0 {
		t.Fatalf("must not reconnect while an active task exists: %v", fake.disconnectCalls)
	}

	// 3. Task completes -> first tick records idleSince, 5 min later still waiting, 10 min later executes!
	if _, err := st.UpsertTask(t.Context(), map[string]any{
		"id": "task-1", "agent_id": "antigravity-wsl", "session_id": "active-work-1",
		"kind": "subagent", "title": "sub", "status": "completed",
		"created_at": "2026-12-04T03:00:00Z", "updated_at": "2026-12-04T03:20:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	h.tickIdleReconnect(t.Context()) // starts cooldown
	now = now.Add(5 * time.Minute)
	h.tickIdleReconnect(t.Context()) // only 5m elapsed < 10m
	if len(fake.disconnectCalls) != 0 {
		t.Fatalf("reconnected before min_idle_min cooldown elapsed: %v", fake.disconnectCalls)
	}
	now = now.Add(5 * time.Minute)
	h.tickIdleReconnect(t.Context()) // 10m elapsed -> runs!
	if len(fake.disconnectCalls) != 1 || len(fake.attachCalls) != 1 {
		t.Fatalf("expected exactly 1 scheduled reconnect after cooldown, got disc=%v attach=%v", fake.disconnectCalls, fake.attachCalls)
	}

	// 4. Subsequent ticks in the same window must NOT run again.
	now = now.Add(30 * time.Minute)
	h.tickIdleReconnect(t.Context())
	now = now.Add(15 * time.Minute)
	h.tickIdleReconnect(t.Context())
	if len(fake.disconnectCalls) != 1 {
		t.Fatalf("ran more than once in same window: %v", fake.disconnectCalls)
	}

	// 5. Next day's 03:00 window runs cleanly once more after cooldown.
	now = time.Date(2026, 12, 5, 3, 0, 0, 0, loc)
	h.tickIdleReconnect(t.Context())
	now = now.Add(10 * time.Minute)
	h.tickIdleReconnect(t.Context())
	if len(fake.disconnectCalls) != 2 {
		t.Fatalf("expected next day window to run once, got disc=%v", fake.disconnectCalls)
	}
}

func TestIdleReconnectRespectsDaemonDisconnectRefusal(t *testing.T) {
	fake := &idleReconnectFakeDaemon{
		sessions: []*pb.SessionSnapshot{
			{
				Session:      &pb.SessionRef{SessionId: "probe-antigravity-local"},
				Runtime:      pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY.Enum(),
				Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
				RuntimeOwned: boolPtr(true),
			},
		},
		refuseDisconnect: map[string]string{
			"local:RUNTIME_KIND_ANTIGRAVITY": "Antigravity still has a session that is not confirmed idle",
		},
	}
	h, _ := setupIdleReconnectFixture(t, fake)
	summary := h.runIdleReconnect(t.Context(), "manual", "")
	if summary.Status != "skipped_busy" || summary.SkippedBusy != 1 || summary.Reconnected != 0 {
		t.Fatalf("expected daemon refusal to be recorded as skipped_busy, got %+v", summary)
	}
	if len(fake.attachCalls) != 0 {
		t.Fatalf("must not call attach after refused disconnect: %v", fake.attachCalls)
	}
}
