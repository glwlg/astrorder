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

func TestRunSelfAgentTurnAntigravityAutoApprovesHeadless(t *testing.T) {
	ctx := context.Background()
	var gotApprovalMode string
	var gotRespondID string
	var gotRespondDecision pb.ApprovalDecision
	var lastSendID string
	var daemonID string

	srv := &mockDaemonServer{
		createCb: func(r *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        &pb.SessionRef{AgentId: optString(r.GetTarget().GetAgentId()), SessionId: "self-agy-1"},
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		setApprovalCb: func(r *pb.SetApprovalModeRequest) (*pb.CommandReceipt, error) {
			gotApprovalMode = r.GetMode()
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			lastSendID = r.GetMeta().GetCommandId()
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.GetSession(),
				Status:         pb.SessionStatus_SESSION_STATUS_RUNNING,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		respondApprovalCb: func(r *pb.RespondApprovalRequest) (*pb.CommandReceipt, error) {
			gotRespondID = r.GetApprovalId().GetText()
			gotRespondDecision = r.GetDecision()
			return &pb.CommandReceipt{
				OperationId:    r.GetMeta().GetOperationId(),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Accepted:       true,
				Session:        r.GetSession(),
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		eventsCb: func(_ *pb.SubscribeRequest, stream grpc.ServerStreamingServer[pb.EventStreamFrame]) error {
			apprPayload, _ := json.Marshal(map[string]any{
				"agent_id":   "ssh-agy-1",
				"session_id": "self-agy-1",
				"type":       "approval.upsert",
				"data":       map[string]any{"id": "appr-headless-1", "state": "pending"},
			})
			_ = stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Live{Live: &pb.EventEnvelope{
				DaemonId:      daemonID,
				SeqId:         1,
				EventType:     "connector.event",
				Session:       &pb.SessionRef{SessionId: "self-agy-1", AgentId: optString("ssh-agy-1")},
				NativePayload: &pb.NativeJson{Schema: "connector.event.v1", Utf8Json: apprPayload},
			}}})
			time.Sleep(40 * time.Millisecond)
			donePayload, _ := json.Marshal(map[string]any{
				"agent_id":   "ssh-agy-1",
				"session_id": "self-agy-1",
				"type":       "command.upsert",
				"data":       map[string]any{"id": lastSendID, "state": "completed"},
			})
			return stream.Send(&pb.EventStreamFrame{Frame: &pb.EventStreamFrame_Live{Live: &pb.EventEnvelope{
				DaemonId:      daemonID,
				SeqId:         2,
				EventType:     "connector.event",
				Session:       &pb.SessionRef{SessionId: "self-agy-1", AgentId: optString("ssh-agy-1")},
				NativePayload: &pb.NativeJson{Schema: "connector.event.v1", Utf8Json: donePayload},
			}}})
		},
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			if lastSendID == "" {
				return &pb.HistoryPageResponse{Session: r.GetSession()}, nil
			}
			raw, _ := json.Marshal(map[string]any{
				"id":   "antigravity:self-agy-1:1",
				"role": "assistant",
				"kind": "message",
				"text": `{"silent":true}`,
			})
			return &pb.HistoryPageResponse{
				Session: r.GetSession(),
				Items:   []*pb.NativeJson{{Schema: "antigravity.message.v1", Utf8Json: raw}},
			}, nil
		},
	}

	sh, st, client, cleanup := setupTestServer(t, srv)
	defer cleanup()
	daemonID = client.DaemonID()

	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "ssh-agy-1",
		"kind":          "antigravity-ssh",
		"name":          "Antigravity · WSL",
		"status":        "ready",
		"capabilities":  map[string]any{},
		"control_state": "owned",
		"updated_at":    time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	res, err := sh.RunSelfAgentTurn(ctx, SelfAgentTurnRequest{
		AgentID:      "ssh-agy-1",
		Workspace:    filepath.Join(t.TempDir(), "noosphere-self"),
		Prompt:       "check",
		Model:        "gemini-4-neon-xhigh",
		ApprovalMode: "auto",
	})
	if err != nil {
		t.Fatalf("Antigravity turn failed: %v", err)
	}
	if gotApprovalMode != "full_access" {
		t.Fatalf("expected antigravity auto mode to escalate runtime approval mode to full_access, got %q", gotApprovalMode)
	}
	if gotRespondID != "appr-headless-1" || gotRespondDecision != pb.ApprovalDecision_APPROVAL_DECISION_ACCEPT {
		t.Fatalf("expected headless auto-approval ACCEPT for appr-headless-1, got id=%q decision=%v", gotRespondID, gotRespondDecision)
	}
	if !strings.Contains(res.Content, `"silent":true`) {
		t.Fatalf("unexpected reply: %+v", res)
	}
}
