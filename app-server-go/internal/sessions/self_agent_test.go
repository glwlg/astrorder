package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc"
)

func TestRunSelfAgentTurnIsolationAndPersistence(t *testing.T) {
	ctx := context.Background()
	var createNative map[string]any
	var createdModel, createdEffort string
	var sendPolicy *pb.SendPolicy
	var attachCalls int
	var deletedID string
	turnSeq := 0
	historyItems := []*pb.NativeJson{}
	var daemonID string

	srv := &mockDaemonServer{
		createCb: func(r *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			codexOpts := r.GetCodex()
			if codexOpts == nil {
				t.Fatalf("expected codex create options")
			}
			createdModel = codexOpts.GetModel()
			createdEffort = codexOpts.GetEffort()
			_ = json.Unmarshal(codexOpts.GetNativeOptions().GetUtf8Json(), &createNative)
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        &pb.SessionRef{AgentId: optString("local-codex"), SessionId: "self-codex-1"},
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attachCalls++
			return &pb.SessionReceipt{Attached: true, Session: r.GetSession()}, nil
		},
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			turnSeq++
			sendPolicy = r.GetPolicy()
			tid := "turn-" + string(rune('0'+turnSeq))
			itemBytes, _ := json.Marshal(map[string]any{
				"id":      "msg-" + tid,
				"turn_id": tid,
				"type":    "agentMessage",
				"text":    `{"ok":"reply-` + tid + `"}`,
			})
			historyItems = append(historyItems, &pb.NativeJson{Schema: "codex.item.v1", Utf8Json: itemBytes})
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				TurnId:         optString(tid),
				Session:        r.GetSession(),
				Status:         pb.SessionStatus_SESSION_STATUS_RUNNING,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		eventsCb: func(r *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			tid := "turn-" + string(rune('0'+turnSeq))
			payload, _ := json.Marshal(map[string]any{
				"method": "turn/completed",
				"params": map[string]any{"turn": map[string]any{"id": tid, "status": "completed"}},
			})
			return stream.Send(&pb.EventStreamFrame{
				Frame: &pb.EventStreamFrame_Live{
					Live: &pb.EventEnvelope{
						DaemonId:      daemonID,
						Session:       &pb.SessionRef{AgentId: optString("local-codex"), SessionId: "self-codex-1"},
						SeqId:         int64(turnSeq),
						EventType:     "codex.notification",
						NativePayload: &pb.NativeJson{Schema: "codex.notification.v1", Utf8Json: payload},
					},
				},
			})
		},
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			return &pb.HistoryPageResponse{
				Session: r.GetSession(),
				Items:   append([]*pb.NativeJson(nil), historyItems...),
			}, nil
		},
		deleteCb: func(r *pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
			deletedID = r.GetSession().GetSessionId()
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.GetSession(),
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}

	sh, st, client, cleanup := setupTestServer(t, srv)
	defer cleanup()
	daemonID = client.DaemonID()

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "local-codex",
		"kind":          "codex",
		"name":          "Codex 本地",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	// Guard: refuse any non-noosphere-self directory!
	if _, err := sh.RunSelfAgentTurn(ctx, SelfAgentTurnRequest{
		AgentID:   "local-codex",
		Workspace: filepath.Join(t.TempDir(), "prod-repo"),
		Prompt:    "hello",
	}); err == nil {
		t.Fatal("expected non-noosphere-self workspace to be rejected")
	}

	// Turn 1: creates persistent private Codex session with explicit model, effort, and read_only sandbox
	selfWS := filepath.Join(t.TempDir(), "noosphere-self")
	res1, err := sh.RunSelfAgentTurn(ctx, SelfAgentTurnRequest{
		AgentID:      "local-codex",
		Workspace:    selfWS,
		Prompt:       "turn 1",
		Provider:     "openai",
		Model:        "gpt-5.6-sol",
		Effort:       "high",
		ApprovalMode: "read_only",
	})
	if err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	if res1.SessionID != "self-codex-1" || !res1.Created || !strings.Contains(res1.Content, "reply-turn-1") {
		t.Fatalf("unexpected Turn 1 result: %+v", res1)
	}
	if createdModel != "gpt-5.6-sol" || createdEffort != "high" {
		t.Fatalf("expected model=gpt-5.6-sol effort=high, got model=%q effort=%q", createdModel, createdEffort)
	}
	if createNative["sandbox"] != "read-only" || createNative["approvalPolicy"] != "never" {
		t.Fatalf("expected codex sandbox=read-only & approvalPolicy=never, got %+v", createNative)
	}
	if sendPolicy.GetApprovalPolicy() != "never" {
		t.Fatalf("expected send approvalPolicy=never, got %q", sendPolicy.GetApprovalPolicy())
	}

	// Verify catalog isolation: hidden from ListSessions!
	listed, err := st.ListSessions(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 0 {
		t.Fatalf("private session leaked into ListSessions: %+v", listed)
	}

	// Verify HTTP isolation: authenticated external GET /messages & Submit return 404!
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/self-codex-1/messages?agent_id=local-codex", nil)
	req.Header.Set("Authorization", "Bearer browser-sec")
	rec := httptest.NewRecorder()
	sh.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for public HTTP read of private session, got %d %s", rec.Code, rec.Body.String())
	}
	if _, err := sh.Submit(ctx, map[string]any{
		"id":         "cmd-leak-1",
		"agent_id":   "local-codex",
		"session_id": "self-codex-1",
		"action":     "send",
		"text":       "peek",
	}); err == nil {
		t.Fatal("expected Submit to reject private noosphere_self session")
	}

	// Turn 2: reuses self-codex-1 via AttachSession and filters Turn 1 baseline
	res2, err := sh.RunSelfAgentTurn(ctx, SelfAgentTurnRequest{
		AgentID:    "local-codex",
		SessionID:  res1.SessionID,
		Workspace:  selfWS,
		Prompt:     "turn 2",
		AllowWrite: true,
	})
	if err != nil {
		t.Fatalf("Turn 2 failed: %v", err)
	}
	if attachCalls != 1 || res2.Created || !strings.Contains(res2.Content, "reply-turn-2") {
		t.Fatalf("unexpected Turn 2 reuse result: attach=%d res=%+v", attachCalls, res2)
	}

	// CloseSelfAgentSession deletes cleanly
	if err := sh.CloseSelfAgentSession(ctx, "local-codex", res1.SessionID); err != nil {
		t.Fatalf("CloseSelfAgentSession: %v", err)
	}
	if deletedID != "self-codex-1" {
		t.Fatalf("expected daemon DeleteSession for self-codex-1, got %q", deletedID)
	}
}
