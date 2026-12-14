package sessions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestPhase4HistoryL2DiskCacheSurvivesHandlerRestart(t *testing.T) {
	var historyCalls atomic.Int32
	srv := &mockDaemonServer{
		getHistoryPageCb: func(req *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			historyCalls.Add(1)
			return &pb.HistoryPageResponse{
				Session: req.Session,
				Items: []*pb.NativeJson{{
					Schema:   "hermes.message.v1",
					Utf8Json: []byte(`{"row_id":10,"role":"user","content":"persisted-l2-hello","created_at":"2026-12-14T00:00:00Z"}`),
				}},
			}, nil
		},
	}
	h1, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	ctx := context.Background()
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-hermes", "kind": "hermes", "name": "Hermes", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"agent_id": "local-hermes", "id": "sess-l2", "title": "L2 Cache Session",
		"status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T01:00:00Z",
	})

	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-l2/messages?agent_id=local-hermes", nil)
	req1.Header.Set("Authorization", "Bearer browser-sec")
	rec1 := httptest.NewRecorder()
	h1.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "persisted-l2-hello") {
		t.Fatalf("cold fetch failed: code=%d body=%s", rec1.Code, rec1.Body.String())
	}
	if historyCalls.Load() != 1 {
		t.Fatalf("expected 1 history RPC on cold fetch, got %d", historyCalls.Load())
	}

	// Wait briefly for async atomic L2 disk write to land.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := h1.loadHistoryDiskCache("local-hermes", "sess-l2", historyPageCacheKey("local-hermes", "sess-l2", "", 50), time.Minute); ok {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Construct a brand-new Handler (simulating big kernel restart with empty RAM cache) backed by the same SQLite store.
	rawH2, err := NewHandler(Options{
		Store:      st,
		Client:     h1.client,
		Authorizer: auth.New(config.Config{BrowserSecret: "browser-sec"}, nil),
		Publisher:  application.NewEventHub(st),
	})
	if err != nil {
		t.Fatal(err)
	}
	h2 := rawH2.(*Handler)

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-l2/messages?agent_id=local-hermes", nil)
	req2.Header.Set("Authorization", "Bearer browser-sec")
	rec2 := httptest.NewRecorder()
	h2.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), "persisted-l2-hello") {
		t.Fatalf("L2 restart hit failed: code=%d body=%s", rec2.Code, rec2.Body.String())
	}
	if historyCalls.Load() != 1 {
		t.Fatalf("expected 0 extra daemon RPCs on L2 disk hit after restart, got %d total", historyCalls.Load())
	}
}

func TestPhase4SessionMetaSkipsRedundantRPCs(t *testing.T) {
	var readModelCalls atomic.Int32
	var listCommandsCalls atomic.Int32
	srv := &mockDaemonServer{
		readModelCb: func(_ *pb.ReadModelRequest) (*pb.ModelState, error) {
			readModelCalls.Add(1)
			prov := "antigravity"
			mod := "gemini-pro-orchestrator"
			return &pb.ModelState{Provider: &prov, Model: &mod}, nil
		},
		listCommandsCb: func(_ *pb.ListCommandsRequest) (*pb.ListCommandsResponse, error) {
			listCommandsCalls.Add(1)
			desc := "Compact context"
			return &pb.ListCommandsResponse{
				Items: []*pb.CommandOption{{Name: "compact", Description: &desc}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "Agy", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id": "agy-1", "id": "s1", "title": "S1", "status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id": "agy-1", "id": "s2", "title": "S2", "status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Non-codex agent-mentions returns [] with ZERO daemon RPCs.
	reqMentions := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/s1/agent-mentions?agent_id=agy-1", nil)
	reqMentions.Header.Set("Authorization", "Bearer browser-sec")
	recMentions := httptest.NewRecorder()
	h.ServeHTTP(recMentions, reqMentions)
	if recMentions.Code != http.StatusOK || readModelCalls.Load() != 0 {
		t.Fatalf("expected zero ReadModel RPCs for antigravity agent-mentions, code=%d calls=%d", recMentions.Code, readModelCalls.Load())
	}

	// 2. GET /model makes only 1 ReadModel RPC (not 2).
	reqModel := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/s1/model?agent_id=agy-1", nil)
	reqModel.Header.Set("Authorization", "Bearer browser-sec")
	recModel := httptest.NewRecorder()
	h.ServeHTTP(recModel, reqModel)
	if recModel.Code != http.StatusOK || readModelCalls.Load() != 1 {
		t.Fatalf("expected exactly 1 ReadModel RPC for GET /model, code=%d calls=%d", recModel.Code, readModelCalls.Load())
	}

	// 3. GET /agent-commands is cached across sibling sessions on the same agent.
	for _, sid := range []string{"s1", "s2"} {
		reqCmd := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sid+"/agent-commands?agent_id=agy-1", nil)
		reqCmd.Header.Set("Authorization", "Bearer browser-sec")
		recCmd := httptest.NewRecorder()
		h.ServeHTTP(recCmd, reqCmd)
		if recCmd.Code != http.StatusOK || !strings.Contains(recCmd.Body.String(), "compact") {
			t.Fatalf("agent-commands %s failed: code=%d body=%s", sid, recCmd.Code, recCmd.Body.String())
		}
	}
	if listCommandsCalls.Load() != 1 {
		t.Fatalf("expected 1 ListCommands RPC shared across sibling sessions, got %d", listCommandsCalls.Load())
	}
}

func TestPhase5HistoryConnectionIDFallbackAndRunningThrottle(t *testing.T) {
	var seenConnID string
	var historyCalls atomic.Int32
	srv := &mockDaemonServer{
		getHistoryPageCb: func(req *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			historyCalls.Add(1)
			seenConnID = req.Session.GetConnectionId()
			return &pb.HistoryPageResponse{
				Session: req.Session,
				Items: []*pb.NativeJson{{
					Schema:   "hermes.message.v1",
					Utf8Json: []byte(`{"row_id":1,"role":"user","content":"running-ok","created_at":"2026-12-14T00:00:00Z"}`),
				}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "ssh-hermes-x", "kind": "hermes", "name": "Remote Hermes", "status": "ready", "connection_id": "ssh-host-1",
	}); err != nil {
		t.Fatal(err)
	}
	// Intentionally omit connection_id on the session row (reproducing @colab-3d-builder 503).
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id": "ssh-hermes-x", "id": "sess-missing-conn", "title": "@worker",
		"status": "running", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T05:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-missing-conn/messages?agent_id=ssh-hermes-x", nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "running-ok") {
			t.Fatalf("call %d failed: code=%d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}
	if seenConnID != "ssh-host-1" {
		t.Fatalf("expected fallback connection_id=ssh-host-1, got %q", seenConnID)
	}
	if historyCalls.Load() != 1 {
		t.Fatalf("expected 3s running throttle to serve 2nd identical read from cache (1 RPC), got %d", historyCalls.Load())
	}
}
