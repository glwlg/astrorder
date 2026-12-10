package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestArchiveSessionPausesSchedulesAndBlocksExecution(t *testing.T) {
	ctx := context.Background()
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "agy", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "sess-sched-arch",
		"agent_id":   "agy",
		"title":      "Old Scheduled Session",
		"workspace":  t.TempDir(),
		"status":     "idle",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	})

	pastDue := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339)
	created, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:         "agy",
		SessionID:       "sess-sched-arch",
		Name:            "每日巡检",
		Prompt:          "执行巡检",
		Enabled:         true,
		ScheduleKind:    "interval",
		IntervalMinutes: 60,
		Timezone:        "Asia/Shanghai",
		WhenBusy:        "skip",
		MisfirePolicy:   "run_once",
		MisfireGraceSec: 900,
		NextRunAt:       pastDue,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Archiving session pauses its enabled schedules with pause_reason=session_archived.
	updatedSess, _, err := h.ArchiveSession(ctx, "agy", "sess-sched-arch")
	if err != nil {
		t.Fatalf("ArchiveSession failed: %v", err)
	}
	if arch, _ := updatedSess["archived"].(bool); !arch {
		t.Fatalf("expected archived=true")
	}

	afterArch, err := st.GetSessionSchedule(ctx, created.ID)
	if err != nil || afterArch == nil {
		t.Fatalf("GetSessionSchedule: %v", err)
	}
	if afterArch.Enabled {
		t.Fatalf("expected schedule to be disabled on session archive")
	}
	if afterArch.NextRunAt != "" {
		t.Fatalf("expected next_run_at cleared on archive, got %q", afterArch.NextRunAt)
	}
	if afterArch.PauseReason != "session_archived" {
		t.Fatalf("expected pause_reason=session_archived, got %q", afterArch.PauseReason)
	}

	// 2. Manual TriggerScheduleNow rejects archived session with errScheduleSessionArchived
	//    and never auto-unarchives the session.
	if _, trigErr := h.TriggerScheduleNow(ctx, created.ID); trigErr == nil || trigErr != errScheduleSessionArchived {
		t.Fatalf("expected errScheduleSessionArchived, got %v", trigErr)
	}
	sessAfterTrig, _ := st.GetSession(ctx, "agy", "sess-sched-arch")
	if arch, _ := sessAfterTrig["archived"].(bool); !arch {
		t.Fatalf("archived session must remain archived after blocked manual schedule run")
	}

	// 3. HTTP /run, create, enable all return 409 Conflict.
	doAuthed := func(method, url string, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer browser-sec")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := doAuthed(http.MethodPost, "/api/v1/schedules/"+created.ID+"/run", ""); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on /run for archived session, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doAuthed(http.MethodPost, "/api/v1/sessions/sess-sched-arch/schedules", `{"agent_id":"agy","name":"新任务","prompt":"hi","schedule_kind":"interval","interval_minutes":30}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 creating schedule on archived session, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doAuthed(http.MethodPatch, "/api/v1/schedules/"+created.ID, `{"enabled":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 enabling schedule on archived session, got %d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Even if a legacy DB row somehow still has enabled=1 on an archived session,
	//    ListDueSessionSchedules excludes it AND dispatchSchedulePrompt blocks+pauses it.
	_, err = st.DB().ExecContext(ctx, `UPDATE session_schedules SET enabled=1, next_run_at=?, pause_reason='' WHERE id=?`,
		time.Now().UTC().Add(-1*time.Minute).Format("2006-01-02 15:04:05.000000"), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	due, err := st.ListDueSessionSchedules(ctx, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 0 {
		t.Fatalf("expected 0 due schedules for archived session, got %d", len(due))
	}
	forced, _ := st.GetSessionSchedule(ctx, created.ID)
	resSched, outcome, _, dispErr := h.dispatchSchedulePrompt(ctx, *forced, time.Now().UTC(), false)
	if dispErr != errScheduleSessionArchived || outcome != "skipped_archived" || resSched.Enabled || resSched.PauseReason != "session_archived" {
		t.Fatalf("expected defense-in-depth archive block, got outcome=%q err=%v sched=%+v", outcome, dispErr, resSched)
	}
}

func TestMigrateSchedulesToActiveTargetRestoresArchivedPauseAndRejectsArchivedDest(t *testing.T) {
	ctx := context.Background()
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "agy", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "src", "agent_id": "agy", "title": "Src", "workspace": t.TempDir(), "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339)})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "dst-active", "agent_id": "agy", "title": "DstActive", "workspace": t.TempDir(), "status": "idle", "updated_at": time.Now().UTC().Format(time.RFC3339)})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "dst-archived", "agent_id": "agy", "title": "DstArchived", "workspace": t.TempDir(), "status": "idle", "archived": true, "updated_at": time.Now().UTC().Format(time.RFC3339)})

	sched, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:         "agy",
		SessionID:       "src",
		Name:            "周报提醒",
		Prompt:          "汇总本周进展",
		Enabled:         true,
		ScheduleKind:    "interval",
		IntervalMinutes: 120,
		Timezone:        "Asia/Shanghai",
		WhenBusy:        "skip",
		MisfirePolicy:   "grace_once",
		MisfireGraceSec: 900,
		NextRunAt:       time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reject migration to an archived destination.
	body, _ := json.Marshal(map[string]any{
		"from_agent_id":   "agy",
		"from_session_id": "src",
		"to_agent_id":     "agy",
		"to_session_id":   "dst-archived",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/schedules/migrate", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer browser-sec")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已归档") {
		t.Fatalf("expected 409 migrating to archived dest, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Archive source (pauses schedule), then migrate to active target (should move & restore enabled).
	if _, _, err := h.ArchiveSession(ctx, "agy", "src"); err != nil {
		t.Fatal(err)
	}
	migrated, err := h.migrateSessionSchedulesToActiveTarget(ctx, "agy", "src", "agy", "dst-active")
	if err != nil {
		t.Fatalf("migrateSessionSchedulesToActiveTarget: %v", err)
	}
	if len(migrated) != 1 || migrated[0].ID != sched.ID {
		t.Fatalf("expected 1 migrated schedule, got %+v", migrated)
	}
	if migrated[0].SessionID != "dst-active" || !migrated[0].Enabled || migrated[0].PauseReason != "" || migrated[0].NextRunAt == "" {
		t.Fatalf("expected migrated schedule active on dst-active, got %+v", migrated[0])
	}
}
