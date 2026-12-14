package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestSwarmNegativeCachePreventsRepeatedRemoteRPCs(t *testing.T) {
	var rpcCalls atomic.Int32
	srv := &mockDaemonServer{
		queryCb: func(r *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
			rpcCalls.Add(1)
			raw, _ := json.Marshal(map[string]any{
				"supported":              true,
				"available":              false,
				"active":                 false,
				"kind":                   "swarm",
				"title":                  "",
				"coordinator_session_id": "conv-normal-1",
				"current_session_id":     "conv-normal-1",
				"is_coordinator":         true,
				"summary":                map[string]int{"total": 0, "working": 0, "waiting": 0, "stopped": 0, "killed": 0},
				"members":                []any{},
				"board":                  []any{},
				"updated_at":             "",
			})
			return &pb.NativeQueryResponse{Result: &pb.NativeJson{Schema: "antigravity.swarm.v1", Utf8Json: raw}}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id": "agy-1", "id": "conv-normal-1", "title": "Normal Chat",
		"status": "idle", "control_state": "owned", "updated_at": "2026-12-14T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	callSwarm := func(qs string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/conv-normal-1/swarm?agent_id=agy-1"+qs, nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := callSwarm(""); code != http.StatusOK {
		t.Fatalf("first swarm call = %d", code)
	}
	if code := callSwarm(""); code != http.StatusOK {
		t.Fatalf("second swarm call = %d", code)
	}
	if rpcCalls.Load() != 1 {
		t.Fatalf("expected negative cache hit on 2nd call (1 RPC), got %d RPCs", rpcCalls.Load())
	}

	// Explicit refresh=1 bypasses negative cache.
	if code := callSwarm("&refresh=1"); code != http.StatusOK {
		t.Fatalf("refresh swarm call = %d", code)
	}
	if rpcCalls.Load() != 2 {
		t.Fatalf("expected refresh=1 to bypass cache (2 RPCs), got %d", rpcCalls.Load())
	}
}

func TestHistorySingleflightAndImmutableCursorCache(t *testing.T) {
	var rpcCalls atomic.Int32
	gate := make(chan struct{})
	srv := &mockDaemonServer{
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			n := rpcCalls.Add(1)
			if n == 1 {
				<-gate
			}
			return &pb.HistoryPageResponse{
				Session: r.Session,
				Items: []*pb.NativeJson{{
					Schema:   "hermes.message.v1",
					Utf8Json: []byte(`{"row_id":10,"role":"user","content":"cached page","created_at":"2026-12-14T00:00:00Z"}`),
				}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-hermes", "kind": "hermes", "name": "Hermes", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"agent_id": "local-hermes", "id": "sess-1", "title": "Local Chat",
		"status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Two concurrent cold requests coalesce into a single daemon RPC.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/messages?agent_id=local-hermes", nil)
			req.Header.Set("Authorization", "Bearer browser-sec")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			codes[idx] = rec.Code
		}(i)
	}
	time.Sleep(25 * time.Millisecond)
	close(gate)
	wg.Wait()
	if codes[0] != 200 || codes[1] != 200 || rpcCalls.Load() != 1 {
		t.Fatalf("expected singleflight coalescing (1 RPC, 200/200), got codes=%v rpcCalls=%d", codes, rpcCalls.Load())
	}

	// 2. Subsequent read on idle local session hits cache (0 extra RPCs).
	reqWarm := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/messages?agent_id=local-hermes", nil)
	reqWarm.Header.Set("Authorization", "Bearer browser-sec")
	recWarm := httptest.NewRecorder()
	h.ServeHTTP(recWarm, reqWarm)
	if recWarm.Code != 200 || rpcCalls.Load() != 1 {
		t.Fatalf("expected warm local idle cache hit, got code=%d rpcCalls=%d", recWarm.Code, rpcCalls.Load())
	}

	// 3. Paginated older page (before != "") stays cached even when session switches to running.
	reqPage := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/messages?agent_id=local-hermes&before=cursor-99", nil)
	reqPage.Header.Set("Authorization", "Bearer browser-sec")
	recPage := httptest.NewRecorder()
	h.ServeHTTP(recPage, reqPage)
	if recPage.Code != 200 || rpcCalls.Load() != 2 {
		t.Fatalf("first paginated fetch failed: code=%d rpcCalls=%d", recPage.Code, rpcCalls.Load())
	}
	_, _ = st.UpsertSession(ctx, map[string]any{
		"agent_id": "local-hermes", "id": "sess-1", "title": "Local Chat",
		"status": "running", "control_state": "owned", "history_state": "available", "updated_at": "2026-12-14T00:05:00Z",
	})
	reqPage2 := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/sess-1/messages?agent_id=local-hermes&before=cursor-99", nil)
	reqPage2.Header.Set("Authorization", "Bearer browser-sec")
	recPage2 := httptest.NewRecorder()
	h.ServeHTTP(recPage2, reqPage2)
	if recPage2.Code != 200 || rpcCalls.Load() != 2 {
		t.Fatalf("expected immutable cursor page cache hit while running, got code=%d rpcCalls=%d", recPage2.Code, rpcCalls.Load())
	}
}

func TestPresenceCoalescesConcurrentRequestsAndScalesIndexed(t *testing.T) {
	var statusCalls atomic.Int32
	gate := make(chan struct{})
	srv := &refreshDaemonServer{}
	h, st, _, cleanup := setupRefreshServer(t, srv)
	defer cleanup()

	seedRefreshAgent(t, st, "ag-scale", "hermes", "")
	snapshots := make([]*pb.SessionSnapshot, 0, 50)
	for i := 0; i < 80; i++ {
		sid := fmt.Sprintf("sess-%03d", i)
		seedRefreshSession(t, st, "ag-scale", sid, nil)
		if i < 50 {
			stVal := pb.SessionStatus_SESSION_STATUS_IDLE
			if i%5 == 0 {
				stVal = pb.SessionStatus_SESSION_STATUS_RUNNING
			}
			snapshots = append(snapshots, refreshOwnedSnapshot(sid, "ag-scale", nil, pb.RuntimeKind_RUNTIME_KIND_HERMES, stVal))
		}
	}

	srv.statusCb = func() (*pb.GetStatusResponse, error) {
		if statusCalls.Add(1) == 1 {
			<-gate
		}
		return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: snapshots}, nil
	}

	var wg sync.WaitGroup
	results := make([]*httptest.ResponseRecorder, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = refreshCall(h, http.MethodGet, "/api/v1/presence", true)
		}(i)
	}
	time.Sleep(25 * time.Millisecond)
	close(gate)
	wg.Wait()

	if statusCalls.Load() != 1 {
		t.Fatalf("expected 4 concurrent /presence calls to coalesce into 1 GetStatus RPC, got %d", statusCalls.Load())
	}
	for i, rec := range results {
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d status=%d body=%s", i, rec.Code, rec.Body.String())
		}
		var body refreshPresenceBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Open) != 50 || len(body.Live) != 10 {
			t.Fatalf("call %d got open=%d live=%d, want 50/10", i, len(body.Open), len(body.Live))
		}
	}
}
