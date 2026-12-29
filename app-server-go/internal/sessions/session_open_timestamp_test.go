package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestOpeningUnboundAntigravitySessionPreservesUpdatedAt(t *testing.T) {
	ctx := context.Background()
	attached := false
	attachCalls := 0
	provider := "antigravity"
	model := "gemini-3-pro"

	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(codes.NotFound, "session not attached")
			}
			return &pb.ModelState{Provider: &provider, Model: &model}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attachCalls++
			attached = true
			return &pb.SessionReceipt{
				Session:  r.Session,
				Attached: true,
				Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
			}, nil
		},
		queryCb: func(r *pb.NativeQueryRequest) (*pb.NativeQueryResponse, error) {
			raw, _ := json.Marshal(map[string]any{
				"supported":              true,
				"available":              true,
				"active":                 true,
				"kind":                   "swarm",
				"title":                  "Swarm History",
				"coordinator_session_id": "agy-old",
				"current_session_id":     "agy-old",
				"is_coordinator":         true,
				"members": []any{
					map[string]any{"name": "coordinator", "is_coordinator": true, "conversation_id": "agy-old", "state": "waiting"},
					map[string]any{"name": "worker-1", "is_coordinator": false, "conversation_id": "agy-worker-old", "state": "stopped"},
				},
				"board": []any{},
			})
			return &pb.NativeQueryResponse{
				Result: &pb.NativeJson{
					Schema:   "astrorder.session.swarm.v1",
					Utf8Json: raw,
				},
			}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":     "local-antigravity",
		"kind":   "antigravity",
		"name":   "Antigravity",
		"status": "ready",
	}); err != nil {
		t.Fatal(err)
	}
	const originalUpdatedAt = "2026-10-09T08:15:00.000Z"
	const workerOriginalUpdatedAt = "2026-10-09T08:10:00.000Z"
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":                     "agy-old",
		"agent_id":               "local-antigravity",
		"title":                  "Older Antigravity Chat",
		"workspace":              "C:/work",
		"status":                 "idle",
		"control_state":          "unbound",
		"history_state":          "available",
		"source_session_id":      "agy-old",
		"selected_approval_mode": "full_access",
		"updated_at":             originalUpdatedAt,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            "agy-worker-old",
		"agent_id":      "local-antigravity",
		"title":         "Worker Session",
		"workspace":     "C:/work",
		"status":        "idle",
		"control_state": "unbound",
		"ephemeral":     false,
		"updated_at":    workerOriginalUpdatedAt,
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate clicking/opening the dormant session in the UI without sending any message:
	// history load (which triggers native attach + control_state="owned"), view-lease, model read, and swarm check.
	for _, step := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/sessions/agy-old/messages?agent_id=local-antigravity"},
		{http.MethodPost, "/api/v1/sessions/agy-old/view-lease?agent_id=local-antigravity"},
		{http.MethodGet, "/api/v1/sessions/agy-old/model?agent_id=local-antigravity"},
		{http.MethodGet, "/api/v1/sessions/agy-old/swarm?agent_id=local-antigravity"},
	} {
		req := httptest.NewRequest(step.method, step.path, nil)
		req.Header.Set("Authorization", "Bearer browser-sec")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s -> %d %s", step.method, step.path, w.Code, w.Body.String())
		}
	}

	if attachCalls != 1 {
		t.Fatalf("expected 1 attach call for unbound antigravity history open, got %d", attachCalls)
	}

	after, err := st.GetSession(ctx, "local-antigravity", "agy-old")
	if err != nil || after == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got := stringValue(after, "control_state"); got != "owned" {
		t.Fatalf("control_state = %q, want owned", got)
	}
	if got := stringValue(after, "updated_at"); got != originalUpdatedAt {
		t.Fatalf("opening session bumped updated_at to %q, want %q", got, originalUpdatedAt)
	}

	workerAfter, err := st.GetSession(ctx, "local-antigravity", "agy-worker-old")
	if err != nil || workerAfter == nil {
		t.Fatalf("GetSession(worker): %v", err)
	}
	if got := stringValue(workerAfter, "updated_at"); got != workerOriginalUpdatedAt {
		t.Fatalf("swarm check bumped worker updated_at to %q, want %q", got, workerOriginalUpdatedAt)
	}
}
