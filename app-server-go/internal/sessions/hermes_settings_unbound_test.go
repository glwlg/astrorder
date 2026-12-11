package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type hermesProbeRuntime struct {
	*mockDaemonServer
	readApprovalCb func(*pb.ReadApprovalModeRequest) (*pb.ApprovalModeState, error)
}

func (r *hermesProbeRuntime) ReadApprovalMode(_ context.Context, req *pb.ReadApprovalModeRequest) (*pb.ApprovalModeState, error) {
	if r.readApprovalCb != nil {
		return r.readApprovalCb(req)
	}
	return r.mockDaemonServer.ReadApprovalMode(context.Background(), req)
}

func TestUnboundHermesApprovalModeUsesControlProbeWithoutResumingSession(t *testing.T) {
	var attachedControlIDs []string
	var readApprovalSessionID string
	base := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			return nil, status.Error(codes.NotFound, "session not attached")
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			if !r.GetRuntimeControl() {
				t.Fatalf("unbound approval read must not attach conversation session: %+v", r)
			}
			attachedControlIDs = append(attachedControlIDs, r.Session.GetSessionId())
			return &pb.SessionReceipt{
				Attached: true,
				Session:  r.Session,
				Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
			}, nil
		},
	}
	rt := &hermesProbeRuntime{
		mockDaemonServer: base,
		readApprovalCb: func(r *pb.ReadApprovalModeRequest) (*pb.ApprovalModeState, error) {
			readApprovalSessionID = r.Session.GetSessionId()
			return &pb.ApprovalModeState{Mode: "full_access"}, nil
		},
	}
	h, st, _, cleanup := setupTestServerWithCustomRuntime(t, base, rt)
	defer cleanup()

	seedRefreshAgent(t, st, "ssh-hermes-1", "hermes", "")
	seedRefreshSession(t, st, "ssh-hermes-1", "local-abc", map[string]any{"status": "idle"})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/local-abc/approval-mode?agent_id=ssh-hermes-1", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for unbound hermes approval-mode, got %d: %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["mode"] != "full_access" {
		t.Fatalf("expected full_access, got %+v", body)
	}
	if len(attachedControlIDs) != 1 || readApprovalSessionID != attachedControlIDs[0] {
		t.Fatalf("expected probe control approval read, attached=%v read=%q", attachedControlIDs, readApprovalSessionID)
	}

	cmdReq := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/local-abc/agent-commands?agent_id=ssh-hermes-1", nil)
	cmdReq.Header.Set("Authorization", "Bearer browser-sec")
	cmdW := httptest.NewRecorder()
	h.ServeHTTP(cmdW, cmdReq)
	if cmdW.Code != http.StatusOK {
		t.Fatalf("expected 200 for unbound hermes agent-commands, got %d: %s", cmdW.Code, cmdW.Body.String())
	}
}

func TestBootstrapIncludesStopCapabilityForHermes(t *testing.T) {
	srv := &mockDaemonServer{}
	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	ctx := context.Background()
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":           "ssh-hermes-1",
		"kind":         "hermes",
		"name":         "WSL · Hermes",
		"status":       "ready",
		"capabilities": []string{"chat", "events", "attachments", "approvals"},
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("bootstrap failed: %d %s", w.Code, w.Body.String())
	}
	var payload struct {
		Agents []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
		} `json:"agents"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ag := range payload.Agents {
		if ag.ID == "ssh-hermes-1" {
			found = true
			if !slices.Contains(ag.Capabilities, "stop") {
				t.Fatalf("hermes missing stop capability: %v", ag.Capabilities)
			}
		}
	}
	if !found {
		t.Fatal("hermes agent missing from bootstrap")
	}
}
