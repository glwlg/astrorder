package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func TestMigrateSchedulesHTTPAndAutoMigrationOnCreateSession(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	movedWS := ""
	sentPrompt := ""
	daemon := &mockDaemonServer{
		createCb: func(req *pb.CreateSessionRequest) (*pb.CommandReceipt, error) {
			aid := req.Target.GetAgentId()
			cid := req.Target.GetConnectionId()
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Session: &pb.SessionRef{
					AgentId:      strPtr(aid),
					ConnectionId: strPtr(cid),
					SessionId:    "sess-created-realm",
				},
				Outcome: &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
		attachCb: func(req *pb.AttachSessionRequest) (*pb.SessionReceipt, error) {
			return &pb.SessionReceipt{
				Session: req.Session,
				Status:  pb.SessionStatus_SESSION_STATUS_IDLE,
			}, nil
		},
		moveWorkspaceCb: func(req *pb.MoveSessionWorkspaceRequest) (*pb.CommandReceipt, error) {
			movedWS = req.GetWorkspace()
			native, _ := encodeNativeJSON("move.v1", map[string]any{"workspace": movedWS})
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_IDLE,
				Session:        req.Session,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true, Native: native}},
			}, nil
		},
		sendCb: func(req *pb.SendRequest) (*pb.CommandReceipt, error) {
			for _, part := range req.GetInput() {
				if part.GetText() != nil {
					sentPrompt += part.GetText().GetText()
				}
			}
			return &pb.CommandReceipt{
				Accepted:       true,
				OperationState: pb.OperationState_OPERATION_STATE_COMPLETED,
				Status:         pb.SessionStatus_SESSION_STATUS_RUNNING,
				Session:        req.Session,
				Outcome:        &pb.CommandReceipt_Completed{Completed: &pb.CommandResult{Accepted: true}},
			}, nil
		},
	}
	h, st, _, cleanup := setupTestServer(t, daemon)
	defer cleanup()
	ctx := context.Background()
	if err := st.SetPreference(ctx, store.PrefPluginsEnabled, map[string]any{"workspace-noosphere": true}, true); err != nil {
		t.Fatalf("enable workspace-noosphere: %v", err)
	}

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy-1", "kind": "antigravity", "name": "Antigravity", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-old", "agent_id": "agy-1", "title": "Old Work", "workspace": t.TempDir(), "status": "idle", "control_state": "owned", "updated_at": "2026-12-08T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "sess-dest", "agent_id": "agy-1", "title": "Dest Work", "workspace": t.TempDir(), "status": "idle", "control_state": "owned", "updated_at": "2026-12-08T00:00:00Z"})

	// 1. Direct POST /api/v1/schedules/migrate
	createdSched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:      "agy-1",
		SessionID:    "sess-old",
		Name:         "晨间巡检",
		Prompt:       "执行晨间巡检",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "08:45",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create schedule: %v", err)
	}

	// Missing destination returns 404
	missReq := httptest.NewRequest(http.MethodPost, "/api/v1/schedules/migrate", strings.NewReader(`{"from_agent_id":"agy-1","from_session_id":"sess-old","to_agent_id":"agy-1","to_session_id":"does-not-exist"}`))
	missReq.Header.Set("Authorization", "Bearer browser-sec")
	missRec := httptest.NewRecorder()
	h.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing dest session, got %d: %s", missRec.Code, missRec.Body.String())
	}

	migReq := httptest.NewRequest(http.MethodPost, "/api/v1/schedules/migrate", strings.NewReader(`{"from_agent_id":"agy-1","from_session_id":"sess-old","to_agent_id":"agy-1","to_session_id":"sess-dest"}`))
	migReq.Header.Set("Authorization", "Bearer browser-sec")
	migRec := httptest.NewRecorder()
	h.ServeHTTP(migRec, migReq)
	if migRec.Code != http.StatusOK {
		t.Fatalf("migrate failed: %d %s", migRec.Code, migRec.Body.String())
	}
	var migResp struct {
		OK       bool             `json:"ok"`
		Migrated int              `json:"migrated"`
		Items    []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(migRec.Body.Bytes(), &migResp); err != nil {
		t.Fatalf("decode migrate resp: %v", err)
	}
	if !migResp.OK || migResp.Migrated != 1 || len(migResp.Items) != 1 {
		t.Fatalf("unexpected migrate response: %+v", migResp)
	}
	if migResp.Items[0]["id"] != createdSched.ID || migResp.Items[0]["session_id"] != "sess-dest" {
		t.Fatalf("unexpected migrated schedule wire: %+v", migResp.Items[0])
	}

	// 2. Auto-migration + default nightly schedule provisioning on POST /api/v1/sessions for a Realm workspace
	if err := st.SetPreference(ctx, "concierge:settings", map[string]any{
		"realm_session_keys": map[string]string{
			"realm_work": "agy-1::sess-dest",
		},
	}, true); err != nil {
		t.Fatalf("set concierge:settings: %v", err)
	}

	managedWorkWS := filepath.Join(t.TempDir(), "noosphere-realms", "work")
	body := map[string]any{
		"agent_id":  "agy-1",
		"workspace": managedWorkWS,
		"title":     "工作域新会话",
	}
	rawBody, _ := json.Marshal(body)
	createReq := httptest.NewRequest(http.MethodPost, "/api/v1/sessions", strings.NewReader(string(rawBody)))
	createReq.Header.Set("Authorization", "Bearer browser-sec")
	createRec := httptest.NewRecorder()
	h.ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create session failed: %d %s", createRec.Code, createRec.Body.String())
	}
	var createdSess map[string]any
	if err := json.Unmarshal(createRec.Body.Bytes(), &createdSess); err != nil {
		t.Fatalf("decode created session: %v", err)
	}
	if cnt, ok := createdSess["migrated_schedules_count"].(float64); !ok || int(cnt) != 1 {
		t.Fatalf("expected migrated_schedules_count=1, got %v", createdSess["migrated_schedules_count"])
	}

	// Verify both the migrated "晨间巡检" AND the newly provisioned "识海 · 工作夜间整理" exist on sess-created-realm!
	newScheds, err := st.ListSessionSchedules(ctx, "agy-1", "sess-created-realm")
	if err != nil {
		t.Fatalf("ListSessionSchedules new session: %v", err)
	}
	if len(newScheds) != 2 {
		t.Fatalf("expected 2 schedules (1 migrated + 1 nightly), got %d: %+v", len(newScheds), newScheds)
	}
	hasMigrated := false
	hasNightly := false
	var nightlyID string
	for _, s := range newScheds {
		if s.Name == "晨间巡检" {
			hasMigrated = true
		}
		if noosphere.IsRealmNightlySchedule(s.Name, noosphere.Realm{ID: "realm_work", Slug: "work", Name: "工作"}) {
			hasNightly = true
			nightlyID = s.ID
		}
	}
	if !hasMigrated || !hasNightly {
		t.Fatalf("expected both migrated and nightly schedules, hasMigrated=%v hasNightly=%v list=%+v", hasMigrated, hasNightly, newScheds)
	}

	// 3. Test exported TriggerScheduleNow helper
	trigResp, err := h.TriggerScheduleNow(ctx, nightlyID)
	if err != nil {
		t.Fatalf("TriggerScheduleNow: %v", err)
	}
	if trigResp["outcome"] != "sent" || !strings.Contains(sentPrompt, "mind realms projects") {
		t.Fatalf("unexpected TriggerScheduleNow result: %+v sentPrompt=%q", trigResp, sentPrompt)
	}

	// 4. Test exported MoveSessionToWorkspace helper
	targetRealmWS := filepath.Join(t.TempDir(), "noosphere-realms", "life")
	moved, err := h.MoveSessionToWorkspace(ctx, "agy-1", "sess-old", targetRealmWS)
	if err != nil {
		t.Fatalf("MoveSessionToWorkspace: %v", err)
	}
	if movedWS != targetRealmWS || moved["workspace"] != targetRealmWS {
		t.Fatalf("expected moved workspace %q, got movedWS=%q row=%+v", targetRealmWS, movedWS, moved)
	}

	// Verify session_schedule.upsert events were published
	pub := h.publisher.(*mockPublisher)
	pub.mu.Lock()
	foundScheduleEvent := false
	for _, ev := range pub.events {
		if ev["type"] == "session_schedule.upsert" {
			foundScheduleEvent = true
			break
		}
	}
	pub.mu.Unlock()
	if !foundScheduleEvent {
		t.Fatal("expected session_schedule.upsert events to be published")
	}
}
