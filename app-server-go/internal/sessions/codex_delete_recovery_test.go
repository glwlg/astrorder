package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCodexDeleteReattachesExitedNativeOwner(t *testing.T) {
	attached, deleted := false, false
	srv := &mockDaemonServer{
		readModelCb: func(*pb.ReadModelRequest) (*pb.ModelState, error) {
			if !attached {
				return nil, status.Error(codes.NotFound, "confirmed exited owner")
			}
			return &pb.ModelState{}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			if r.Session.SessionId != "s" || r.Session.GetAgentId() != "a" || r.GetCwd() != "C:/work" || r.RuntimeControl {
				t.Errorf("wrong recovery identity: %+v", r)
			}
			attached = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
		deleteCb: func(r *pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
			if !attached {
				return nil, status.Error(codes.Unavailable, "codex runtime is closed")
			}
			deleted = true
			return &pb.CommandReceipt{OperationState: pb.OperationState_OPERATION_STATE_COMPLETED, Outcome: &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}}}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()
	_, err := st.UpsertAgent(ctx, map[string]any{"id": "a", "kind": "codex", "name": "fixture", "status": "ready"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.UpsertSession(ctx, map[string]any{"id": "s", "agent_id": "a", "status": "running", "workspace": "C:/work", "updated_at": "2026-10-15T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/s?agent_id=a", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	row, err := st.GetSession(ctx, "a", "s")
	if w.Code != 200 || !attached || !deleted || row != nil || err != nil {
		t.Fatalf("recovery/delete failed: %d %s attached=%v deleted=%v row=%v err=%v", w.Code, w.Body.String(), attached, deleted, row, err)
	}
}

func TestCodexSSHDeleteFallsBackWhenProjectDirWasRemoved(t *testing.T) {
	var seenCwds []string
	deleted := false
	srv := &mockDaemonServer{
		readModelCb: func(*pb.ReadModelRequest) (*pb.ModelState, error) {
			return nil, status.Error(codes.NotFound, "session is not daemon-owned")
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			cwd := "<nil>"
			if r.Cwd != nil {
				cwd = *r.Cwd
			}
			seenCwds = append(seenCwds, cwd)
			// 1st attempt: deleted project directory fails SSH `cd -- ...` with EOF.
			// 2nd attempt: default SSH workspace also missing -> fails with EOF.
			// 3rd attempt: "/" always exists -> succeeds!
			if cwd != "/" {
				return nil, status.Error(codes.FailedPrecondition, "daemon command was rejected before a confirmed receipt: EOF")
			}
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
		deleteCb: func(r *pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
			deleted = true
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()
	if _, err := st.SaveSSHConnection(ctx, map[string]any{"id": "ssh-wsl", "host": "127.0.0.1", "workspace": "/deleted/home", "state": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "ssh-codex-wsl", "kind": "codex-ssh", "connection_id": "ssh-wsl", "name": "WSL Codex", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	project, err := st.UpsertProject(ctx, map[string]any{
		"source_id":  "src-wsl",
		"project_id": "lemo-opuscar",
		"workspace":  "/home/luwei/workspace/lemo-opuscar",
		"updated_at": "2026-10-23T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            "01a167c7-7f64-7541-b275-36af2ba89c11",
		"agent_id":      "ssh-codex-wsl",
		"connection_id": "ssh-wsl",
		"source_id":     "src-wsl",
		"project_id":    "lemo-opuscar",
		"status":        "idle",
		"workspace":     "/home/luwei/workspace/lemo-opuscar",
		"updated_at":    "2026-10-23T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]any{
		"project_key":     project["id"],
		"project_id":      "lemo-opuscar",
		"source_id":       "src-wsl",
		"workspace":       "/home/luwei/workspace/lemo-opuscar",
		"delete_sessions": true,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/delete", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)

	if w.Code != http.StatusOK || !deleted {
		t.Fatalf("expected 200 project delete with cwd fallback, got code=%d deleted=%v cwds=%v body=%s", w.Code, deleted, seenCwds, w.Body.String())
	}
	wantCwds := []string{"/home/luwei/workspace/lemo-opuscar", "<nil>", "/"}
	if len(seenCwds) != len(wantCwds) || seenCwds[0] != wantCwds[0] || seenCwds[1] != wantCwds[1] || seenCwds[2] != wantCwds[2] {
		t.Fatalf("attach fallback cwds=%v, want %v", seenCwds, wantCwds)
	}
	if row, _ := st.GetSession(ctx, "ssh-codex-wsl", "01a167c7-7f64-7541-b275-36af2ba89c11"); row != nil {
		t.Fatalf("expected deleted session to be removed from store")
	}
	if proj, _ := st.GetProject(ctx, project["id"].(string)); proj != nil {
		t.Fatalf("expected deleted project to be removed from store")
	}
}

func TestCodexLocalDeleteFallsBackWhenWorkspaceInvalidAndDoesNotRetryPermissionErrors(t *testing.T) {
	var localCwds []string
	srv := &mockDaemonServer{
		readModelCb: func(*pb.ReadModelRequest) (*pb.ModelState, error) {
			return nil, status.Error(codes.NotFound, "session is not daemon-owned")
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			if r.Cwd != nil {
				localCwds = append(localCwds, *r.Cwd)
				return nil, status.Error(codes.FailedPrecondition, "codex workspace is invalid")
			}
			localCwds = append(localCwds, "<nil>")
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
		deleteCb: func(*pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	ctx := context.Background()
	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "local-codex", "kind": "codex", "name": "Local Codex", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-local", "agent_id": "local-codex", "status": "idle", "workspace": "C:/deleted-folder", "updated_at": "2026-10-23T00:00:00Z"})

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/s-local?agent_id=local-codex", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 local delete fallback, got %d %s", w.Code, w.Body.String())
	}
	if len(localCwds) != 2 || localCwds[0] != "C:/deleted-folder" || localCwds[1] != "<nil>" {
		t.Fatalf("unexpected local fallback cwds=%v", localCwds)
	}

	// Permission errors must NOT trigger fallback retry
	permAttempts := 0
	srv.attachCb = func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
		permAttempts++
		return nil, status.Error(codes.PermissionDenied, "access denied")
	}
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-denied", "agent_id": "local-codex", "status": "idle", "workspace": "C:/deleted-folder", "updated_at": "2026-10-23T00:00:00Z"})
	req2 := httptest.NewRequest(http.MethodDelete, "/api/v1/sessions/s-denied?agent_id=local-codex", nil)
	req2.Header.Set("Authorization", "Bearer browser-sec")
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if w2.Code != http.StatusBadGateway || permAttempts != 1 {
		t.Fatalf("expected single failed attach on PermissionDenied, got code=%d attempts=%d body=%s", w2.Code, permAttempts, w2.Body.String())
	}
}
