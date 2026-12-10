package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestHandoffSameAgentAntigravityMigratesSchedulesAndArchivesSource(t *testing.T) {
	ctx := context.Background()
	owned := true
	runtimeKind := pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY
	closedSource := false
	attached := false
	readModelCalls := 0

	srv := &mockDaemonServer{
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			attached = true
			return &pb.SessionReceipt{
				Session:  r.Session,
				Attached: true,
				Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
			}, nil
		},
		statusCb: func() (*pb.GetStatusResponse, error) {
			return &pb.GetStatusResponse{
				DaemonId: "test-daemon",
				Sessions: []*pb.SessionSnapshot{
					{
						Session:      buildSessionRef("agy-1", "src-agy", ""),
						Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
						RuntimeOwned: &owned,
						Runtime:      &runtimeKind,
					},
				},
			}, nil
		},
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			readModelCalls++
			if r.Session.GetSessionId() == "dst-agy-fresh" {
				return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
			}
			if !attached {
				return nil, errNotFoundRPC()
			}
			// Return empty ModelState for source after attach; Antigravity handoff must NOT fail on empty source model policy.
			return &pb.ModelState{}, nil
		},
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			return &pb.HistoryPageResponse{
				Session: r.Session,
				Items: []*pb.NativeJson{
					{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m1","role":"user","text":"实现塔防主循环"}`)},
					{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m2","role":"assistant","text":"已完成塔防波次系统"}`)},
				},
			}, nil
		},
		createCb: func(r *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Session:        buildSessionRef("agy-1", "dst-agy-fresh", ""),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
		setModelCb: func(r *pb.SetModelRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Session:        r.Session,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
		closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
			if r.Session.GetSessionId() == "src-agy" {
				closedSource = true
			}
			return &pb.CommandReceipt{
				Session:        r.Session,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "AGY", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":                "src-agy",
		"source_session_id": "src-agy",
		"agent_id":          "agy-1",
		"title":             "3D塔防游戏开发",
		"workspace":         "/repo/game",
		"status":            "idle",
		"control_state":     "owned",
		"updated_at":        time.Now().UTC().Format(time.RFC3339),
	})

	sched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:         "agy-1",
		SessionID:       "src-agy",
		Name:            "每晚构建检查",
		Prompt:          "检查构建结果",
		Enabled:         true,
		ScheduleKind:    "daily",
		DailyTime:       "22:00",
		Timezone:        "Asia/Shanghai",
		WhenBusy:        "skip",
		MisfirePolicy:   "grace_once",
		MisfireGraceSec: 900,
		NextRunAt:       time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	w := handoffPost(h, "/api/v1/sessions/src-agy/handoff", `{
		"operation_id":"op-same-agy-1",
		"source_agent_id":"agy-1",
		"target_agent_id":"agy-1",
		"provider":"antigravity",
		"model":"gemini-4-neon-xhigh",
		"effort":"",
		"archive_source":true,
		"migrate_schedules":true
	}`)
	if w.Code != http.StatusOK {
		t.Fatalf("same-Agent Antigravity handoff failed: %d %s", w.Code, w.Body.String())
	}
	if !attached || readModelCalls == 0 {
		t.Fatalf("expected bindNativeSession attach path exercised (attached=%v readModelCalls=%d)", attached, readModelCalls)
	}

	var created map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created["id"] != "dst-agy-fresh" {
		t.Fatalf("unexpected target id: %v", created["id"])
	}
	if created["migrated_schedules_count"] != float64(1) {
		t.Fatalf("expected migrated_schedules_count=1, got %v", created["migrated_schedules_count"])
	}

	// Source must be archived and worker closed.
	srcAfter, _ := st.GetSession(ctx, "agy-1", "src-agy")
	if arch, _ := srcAfter["archived"].(bool); !arch {
		t.Fatalf("expected source session archived=true")
	}
	if !closedSource {
		t.Fatalf("expected source worker closed")
	}

	// Schedule must have moved to dst-agy-fresh and STILL be enabled!
	movedSched, err := st.GetSessionSchedule(ctx, sched.ID)
	if err != nil || movedSched == nil {
		t.Fatalf("GetSessionSchedule: %v", err)
	}
	if movedSched.SessionID != "dst-agy-fresh" || !movedSched.Enabled || movedSched.PauseReason != "" {
		t.Fatalf("expected schedule enabled on dst-agy-fresh, got %+v", movedSched)
	}
}

func TestHandoffSessionAgentAPIDefaults(t *testing.T) {
	ctx := context.Background()
	owned := true
	runtimeKind := pb.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY

	srv := &mockDaemonServer{
		attachCb: func(r *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			return &pb.SessionReceipt{
				Session:  r.Session,
				Attached: true,
				Status:   pb.SessionStatus_SESSION_STATUS_IDLE,
			}, nil
		},
		statusCb: func() (*pb.GetStatusResponse, error) {
			return &pb.GetStatusResponse{
				DaemonId: "test-daemon",
				Sessions: []*pb.SessionSnapshot{
					{
						Session:      buildSessionRef("agy-1", "src-agy-2", ""),
						Status:       pb.SessionStatus_SESSION_STATUS_IDLE,
						RuntimeOwned: &owned,
						Runtime:      &runtimeKind,
					},
				},
			}, nil
		},
		readModelCb: func(r *pb.ReadModelRequest) (*pb.ModelState, error) {
			if r.Session.GetSessionId() == "dst-agy-2" {
				return &pb.ModelState{Provider: optString("antigravity"), Model: optString("gemini-4-neon-xhigh")}, nil
			}
			return &pb.ModelState{}, nil
		},
		getHistoryPageCb: func(r *pb.HistoryPageRequest) (*pb.HistoryPageResponse, error) {
			return &pb.HistoryPageResponse{
				Session: r.Session,
				Items: []*pb.NativeJson{
					{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m1","role":"user","text":"继续优化监控大屏"}`)},
					{Schema: "antigravity.message.v1", Utf8Json: []byte(`{"id":"m2","role":"assistant","text":"已接入新版指标"}`)},
				},
			}, nil
		},
		createCb: func(r *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Session:        buildSessionRef("agy-1", "dst-agy-2", ""),
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
		setModelCb: func(r *pb.SetModelRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Session:        r.Session,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
		closeCb: func(r *pb.CloseSessionRequest) (*pb.CommandReceipt, error) {
			return &pb.CommandReceipt{
				Session:        r.Session,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{}},
			}, nil
		},
	}

	h, st, _, cleanup := setupTestServer(t, srv)
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "AGY", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":                      "src-agy-2",
		"source_session_id":       "src-agy-2",
		"agent_id":                "agy-1",
		"title":                   "监控大屏",
		"workspace":               "/repo/dash",
		"status":                  "idle",
		"control_state":           "owned",
		"selected_model_provider": "antigravity",
		"selected_model":          "gemini-4-neon-xhigh",
		"updated_at":              time.Now().UTC().Format(time.RFC3339),
	})
	sched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:         "agy-1",
		SessionID:       "src-agy-2",
		Name:            "每日巡检",
		Prompt:          "巡检大屏接口",
		Enabled:         true,
		ScheduleKind:    "daily",
		DailyTime:       "09:00",
		Timezone:        "Asia/Shanghai",
		WhenBusy:        "skip",
		MisfirePolicy:   "grace_once",
		MisfireGraceSec: 900,
		NextRunAt:       time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Omit target_agent_id, provider, model, operation_id, archive_source, migrate_schedules to verify defaults.
	res, err := h.HandoffSession(ctx, map[string]any{
		"source_agent_id":   "agy-1",
		"source_session_id": "src-agy-2",
	})
	if err != nil {
		t.Fatalf("HandoffSession failed: %v", err)
	}
	if res["ok"] != true || res["target_key"] != "agy-1::dst-agy-2" || res["archived_source"] != true || res["migrated_schedules_count"] != 1 {
		t.Fatalf("unexpected HandoffSession result: %+v", res)
	}
	moved, _ := st.GetSessionSchedule(ctx, sched.ID)
	if moved == nil || moved.SessionID != "dst-agy-2" || !moved.Enabled {
		t.Fatalf("expected schedule migrated to dst-agy-2, got %+v", moved)
	}
}
