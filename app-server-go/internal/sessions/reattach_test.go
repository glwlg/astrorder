package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"encoding/json"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHistoryReattachesMissingHermesOwnerAfterDaemonRestart(t *testing.T) {
	testHistoryReattach(t, codes.NotFound)
}

func TestHistoryReattachesUnavailableHermesViewer(t *testing.T) {
	testHistoryReattach(t, codes.Unavailable)
}

func testHistoryReattach(t *testing.T, code codes.Code) {
	attached := false
	calls := 0
	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(code, "owner lost")
			}
			return &pb.ModelState{}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			calls++
			if r.Session.SessionId != "native" || r.Target.GetAgentId() != "a" || r.GetCwd() != "C:/work" || r.RuntimeControl {
				t.Errorf("incorrect resume: %+v", r)
			}
			attached = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "hermes", "name": "test", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "native", "agent_id": "a", "title": "resume", "workspace": "C:/work", "status": "idle", "control_state": "owned", "history_state": "available", "updated_at": "2026-10-09T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/native/messages?agent_id=a", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !attached || calls != 1 {
		t.Fatalf("history failed to resume: %d %s attach=%d", w.Code, w.Body.String(), calls)
	}
}

func TestReattachAntigravityFallsBackWhenSavedModelUnavailable(t *testing.T) {
	ctx := context.Background()
	attached := false
	attachCalls := 0
	fallbackProvider := "antigravity"
	fallbackModel := "gemini-4-hydrogen-xhigh"
	fallbackEffort := "xhigh"

	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(codes.NotFound, "owner lost")
			}
			return &pb.ModelState{
				Provider: &fallbackProvider,
				Model:    &fallbackModel,
				Effort:   &fallbackEffort,
			}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attachCalls++
			var opts map[string]any
			if r.GetNativeOptions() != nil && len(r.GetNativeOptions().GetUtf8Json()) > 0 {
				_ = json.Unmarshal(r.GetNativeOptions().GetUtf8Json(), &opts)
			}
			if m, _ := opts["model"].(string); m == "stale-ultra-only-model" {
				return nil, status.Error(codes.FailedPrecondition, "unknown Antigravity model")
			}
			attached = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "local-antigravity", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":                      "agy-stale",
		"agent_id":                "local-antigravity",
		"title":                   "stale model",
		"workspace":               "C:/work",
		"status":                  "idle",
		"control_state":           "owned",
		"history_state":           "available",
		"selected_model_provider": "antigravity",
		"selected_model":          "stale-ultra-only-model",
		"updated_at":              "2026-12-04T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/agy-stale/messages?agent_id=local-antigravity", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !attached || attachCalls != 2 {
		t.Fatalf("expected reattach fallback to succeed on 2nd attempt, got status=%d attached=%v calls=%d body=%s", w.Code, attached, attachCalls, w.Body.String())
	}

	updated, err := st.GetSession(ctx, "local-antigravity", "agy-stale")
	if err != nil || updated == nil {
		t.Fatalf("GetSession: %v", err)
	}
	if got := stringValue(updated, "selected_model"); got != fallbackModel {
		t.Fatalf("expected persisted selected_model to sync to %q, got %q", fallbackModel, got)
	}
}
