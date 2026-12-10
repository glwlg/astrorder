package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func errNotFoundRPC() error {
	return status.Error(codes.NotFound, "session not owned")
}

func TestArchiveUnarchiveEndpointsReleaseWorkerPreserveTokensAndAutoUnarchiveOnSend(t *testing.T) {
	ctx := context.Background()
	closeCalls := 0
	deleteCalls := 0
	liveStatus := pb.SessionStatus_SESSION_STATUS_IDLE
	ownedInDaemon := true

	srv := &mockDaemonServer{
		statusCb: func() (*pb.GetStatusResponse, error) {
			if !ownedInDaemon {
				return &pb.GetStatusResponse{DaemonId: "test-daemon"}, nil
			}
			snap := refreshOwnedSnapshot("sess-arch-1", "agy", nil, pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY, liveStatus)
			return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: []*pb.SessionSnapshot{snap}}, nil
		},
		closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
			closeCalls++
			ownedInDaemon = false
			return &pb.CommandReceipt{
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		deleteCb: func(r *pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
			deleteCalls++
			return nil, errors.New("archive must never call DeleteSession")
		},
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if !ownedInDaemon {
				return nil, errNotFoundRPC()
			}
			return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			ownedInDaemon = true
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
		sendCb: func(r *pb.SendRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()
	pub := h.publisher.(*mockPublisher)

	seedRefreshAgent(t, st, "agy", "antigravity", "")
	seedRefreshSession(t, st, "agy", "sess-arch-1", map[string]any{
		"source_session_id": "sess-arch-1",
		"status":            "idle",
		"control_state":     "owned",
		"title":             "归档测试会话",
	})
	if err := st.SetPreference(ctx, sleepPreferenceKey("agy", "sess-arch-1"), true, true); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, `INSERT INTO token_metrics
(agent_id,session_id,model,provider,date,input_tokens,output_tokens,cached_tokens,reasoning_tokens,total_tokens,context_window,last_input_tokens,updated_at)
VALUES('agy','sess-arch-1','gemini-4-neon-xhigh','antigravity','2026-12-10',1000,500,200,0,1500,1048576,1000,'2026-12-10 01:00:00')`); err != nil {
		t.Fatal(err)
	}

	// 1. Reject archiving while running or waiting_approval (DB status & live daemon status).
	if _, err := st.UpdateSession(ctx, "agy", "sess-arch-1", map[string]any{"status": "running"}); err != nil {
		t.Fatal(err)
	}
	w := handoffPost(h, "/api/v1/sessions/sess-arch-1/archive?agent_id=agy", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), archiveBusyMessage) {
		t.Fatalf("expected 409 busy message for running session, got %d %s", w.Code, w.Body.String())
	}
	if _, err := st.UpdateSession(ctx, "agy", "sess-arch-1", map[string]any{"status": "waiting_approval"}); err != nil {
		t.Fatal(err)
	}
	w = handoffPost(h, "/api/v1/sessions/sess-arch-1/archive?agent_id=agy", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), archiveBusyMessage) {
		t.Fatalf("expected 409 busy message for waiting_approval session, got %d %s", w.Code, w.Body.String())
	}
	// Even if DB says idle, live daemon RUNNING must still return 409.
	if _, err := st.UpdateSession(ctx, "agy", "sess-arch-1", map[string]any{"status": "idle"}); err != nil {
		t.Fatal(err)
	}
	liveStatus = pb.SessionStatus_SESSION_STATUS_RUNNING
	w = handoffPost(h, "/api/v1/sessions/sess-arch-1/archive?agent_id=agy", "")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), archiveBusyMessage) {
		t.Fatalf("expected 409 busy message when daemon live status is running, got %d %s", w.Code, w.Body.String())
	}
	liveStatus = pb.SessionStatus_SESSION_STATUS_IDLE

	// 2. Archive idle session -> closes worker, preserves token_metrics, clears sleep pref, publishes session.upsert.
	w = handoffPost(h, "/api/v1/sessions/sess-arch-1/archive?agent_id=agy", "")
	if w.Code != http.StatusOK {
		t.Fatalf("archive failed: %d %s", w.Code, w.Body.String())
	}
	var archResp struct {
		OK           bool           `json:"ok"`
		WorkerClosed bool           `json:"worker_closed"`
		Session      map[string]any `json:"session"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &archResp); err != nil {
		t.Fatal(err)
	}
	if !archResp.OK || !archResp.WorkerClosed {
		t.Fatalf("expected ok=true worker_closed=true, got %+v", archResp)
	}
	if archResp.Session["archived"] != true || strings.TrimSpace(stringValue(archResp.Session, "archived_at")) == "" {
		t.Fatalf("expected archived=true and archived_at set, got %+v", archResp.Session)
	}
	if closeCalls != 1 || deleteCalls != 0 {
		t.Fatalf("expected closeCalls=1 deleteCalls=0, got close=%d delete=%d", closeCalls, deleteCalls)
	}
	if pref, _ := st.GetPreference(ctx, sleepPreferenceKey("agy", "sess-arch-1")); pref.Exists {
		t.Fatalf("expected sleep preference to be cleared on archive")
	}
	// Verify token_metrics are 100% intact.
	var metricCount int
	if err := st.DB().QueryRowContext(ctx, `SELECT count(*) FROM token_metrics WHERE agent_id='agy' AND session_id='sess-arch-1'`).Scan(&metricCount); err != nil || metricCount != 1 {
		t.Fatalf("expected token_metrics intact after archive, count=%d err=%v", metricCount, err)
	}
	// Verify bootstrap exposes archived=true and archived_at.
	bootReq := httptest.NewRequest(http.MethodGet, "/api/v1/bootstrap", nil)
	bootReq.Header.Set("Authorization", "Bearer browser-sec")
	bootW := httptest.NewRecorder()
	h.ServeHTTP(bootW, bootReq)
	if bootW.Code != http.StatusOK || !strings.Contains(bootW.Body.String(), `"archived":true`) {
		t.Fatalf("expected bootstrap to include archived=true, got %d %s", bootW.Code, bootW.Body.String())
	}

	// 3. Unarchive using agent_id in JSON body (no query param).
	w = handoffPost(h, "/api/v1/sessions/sess-arch-1/unarchive", `{"agent_id":"agy"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("unarchive failed: %d %s", w.Code, w.Body.String())
	}
	var unarchResp struct {
		OK      bool           `json:"ok"`
		Session map[string]any `json:"session"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &unarchResp); err != nil {
		t.Fatal(err)
	}
	if !unarchResp.OK || unarchResp.Session["archived"] != false || unarchResp.Session["archived_at"] != nil {
		t.Fatalf("expected archived=false archived_at=nil after unarchive, got %+v", unarchResp)
	}

	// 4. Re-archive via JSON body agent_id, then send a new message -> auto-unarchives cleanly.
	w = handoffPost(h, "/api/v1/sessions/sess-arch-1/archive", `{"agent_id":"agy"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("re-archive failed: %d %s", w.Code, w.Body.String())
	}
	sendW := handoffPost(h, "/api/v1/commands", `{"id":"cmd-wake-arch","agent_id":"agy","session_id":"sess-arch-1","action":"send","text":"继续处理"}`)
	if sendW.Code != http.StatusOK {
		t.Fatalf("send to archived session failed: %d %s", sendW.Code, sendW.Body.String())
	}
	afterSend, err := st.GetSession(ctx, "agy", "sess-arch-1")
	if err != nil || afterSend == nil || afterSend["archived"] != false || afterSend["archived_at"] != nil {
		t.Fatalf("expected send to auto-unarchive session, got %+v err=%v", afterSend, err)
	}
	pub.mu.Lock()
	eventCount := len(pub.events)
	pub.mu.Unlock()
	if eventCount == 0 {
		t.Fatalf("expected session.upsert events to be published")
	}
}

func TestReconnectRecoverySkipsArchivedSessions(t *testing.T) {
	ctx := context.Background()
	attachedIDs := map[string]int{}
	srv := &mockDaemonServer{
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if attachedIDs[r.Session.SessionId] > 0 {
				return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
			}
			return nil, errNotFoundRPC()
		},
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attachedIDs[r.Session.SessionId]++
			return &pb.SessionReceipt{Session: r.Session, Attached: true, Status: pb.SessionStatus_SESSION_STATUS_IDLE}, nil
		},
		statusCb: func() (*pb.GetStatusResponse, error) {
			var list []*pb.SessionSnapshot
			for sid := range attachedIDs {
				list = append(list, refreshOwnedSnapshot(sid, "agy", nil, pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY, pb.SessionStatus_SESSION_STATUS_IDLE))
			}
			return &pb.GetStatusResponse{DaemonId: "test-daemon", Sessions: list}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	seedRefreshAgent(t, st, "agy", "antigravity", "")
	seedRefreshSession(t, st, "agy", "sess-archived", map[string]any{
		"source_session_id": "sess-archived",
		"status":            "error",
		"control_state":     "owned",
		"archived":          true,
		"archived_at":       time.Now().UTC().Format(time.RFC3339Nano),
	})
	seedRefreshSession(t, st, "agy", "sess-active", map[string]any{
		"source_session_id": "sess-active",
		"status":            "error",
		"control_state":     "owned",
	})

	if err := h.RecoverDisconnectedSessions(ctx, "", "antigravity"); err != nil {
		t.Fatal(err)
	}
	if attachedIDs["sess-archived"] != 0 {
		t.Fatalf("archived session must never be re-attached during reconnect recovery")
	}
	if attachedIDs["sess-active"] != 1 {
		t.Fatalf("expected active disconnected session to recover once, got %d", attachedIDs["sess-active"])
	}
}

func TestHandoffArchiveSourceClosesAndArchivesSourceSession(t *testing.T) {
	ctx := context.Background()
	for _, failClose := range []bool{false, true} {
		name := "close_succeeds"
		if failClose {
			name = "close_fails_non_fatal"
		}
		t.Run(name, func(t *testing.T) {
			closeCalls := 0
			deleteCalls := 0
			srv := &mockDaemonServer{
				statusCb: func() (*pb.GetStatusResponse, error) {
					return &pb.GetStatusResponse{
						DaemonId: "test-daemon",
						Sessions: []*pb.SessionSnapshot{
							refreshOwnedSnapshot("agy-src", "source", nil, pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY, pb.SessionStatus_SESSION_STATUS_IDLE),
						},
					}, nil
				},
				readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
					if r.Session.GetAgentId() == "source" {
						return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
					}
					return &pb.ModelState{Provider: optString("openai"), Model: optString("gpt-5"), Effort: optString("high")}, nil
				},
				getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
					return &pb.HistoryPageResponse{
						Session: r.Session,
						Items: []*pb.NativeJson{
							{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m1","role":"user","kind":"message","text":"帮我设计归档功能"}`)},
							{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m2","role":"assistant","kind":"message","text":"已整理设计方案"}`)},
						},
					}, nil
				},
				createCb: func(r *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
					return &pb.CommandReceipt{
						Session:        buildSessionRef("target", "codex-target-1", ""),
						OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
						Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
						Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
					}, nil
				},
				closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
					if r.Session.SessionId == "agy-src" {
						closeCalls++
						if failClose {
							return nil, status.Error(codes.Unavailable, "worker already gone")
						}
					}
					return &pb.CommandReceipt{
						OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
						Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
					}, nil
				},
				deleteCb: func(r *pb.DeleteSessionRequest) (*pb.CommandReceipt, error) {
					deleteCalls++
					return nil, errors.New("must not delete archived source")
				},
			}

			h, st, _, cleanup := setupTestServer(t, srv)
			defer cleanup()
			pub := h.publisher.(*mockPublisher)

			seedRefreshAgent(t, st, "source", "antigravity", "")
			seedRefreshAgent(t, st, "target", "codex", "")
			seedRefreshSession(t, st, "source", "agy-src", map[string]any{
				"source_session_id": "agy-src",
				"status":            "idle",
				"control_state":     "owned",
				"workspace":         "/work/demo",
				"title":             "源会话",
			})

			w := handoffPost(h, "/api/v1/sessions/agy-src/handoff",
				`{"operation_id":"op-arch-`+name+`","source_agent_id":"source","target_agent_id":"target","provider":"openai","model":"gpt-5","effort":"high","archive_source":true}`)
			if w.Code != http.StatusOK {
				t.Fatalf("handoff with archive_source failed: %d %s", w.Code, w.Body.String())
			}
			if closeCalls != 1 || deleteCalls != 0 {
				t.Fatalf("expected closeCalls=1 deleteCalls=0, got close=%d delete=%d", closeCalls, deleteCalls)
			}
			srcAfter, err := st.GetSession(ctx, "source", "agy-src")
			if err != nil || srcAfter == nil {
				t.Fatalf("source session lost: %v", err)
			}
			if srcAfter["archived"] != true || strings.TrimSpace(stringValue(srcAfter, "archived_at")) == "" {
				t.Fatalf("expected source session archived=true after handoff, got %+v", srcAfter)
			}
			foundSourceUpsert := false
			pub.mu.Lock()
			for _, ev := range pub.events {
				data, _ := ev["data"].(map[string]any)
				if ev["type"] == "session.upsert" && data["id"] == "agy-src" && data["archived"] == true {
					foundSourceUpsert = true
					break
				}
			}
			pub.mu.Unlock()
			if !foundSourceUpsert {
				t.Fatalf("expected session.upsert broadcast for archived source session")
			}
		})
	}
}
