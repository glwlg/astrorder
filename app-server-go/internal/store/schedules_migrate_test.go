package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateSessionSchedulesAtomicAndDeduplicated(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	ctx := context.Background()

	// Seed source schedules (2 schedules, one whose name collides case-insensitively with destination)
	s1, err := st.CreateSessionSchedule(ctx, SessionSchedule{
		AgentID:      "agent-old",
		SessionID:    "sess-old",
		Name:         "  每日早报  ",
		Prompt:       "生成早报",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "09:00",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	s2, err := st.CreateSessionSchedule(ctx, SessionSchedule{
		AgentID:      "agent-old",
		SessionID:    "sess-old",
		Name:         "Daily Patrol",
		Prompt:       "巡检任务",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "10:00",
		Timezone:     "Asia/Shanghai",
	})
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}
	// Seed existing colliding schedule on destination ("daily patrol" in lower case)
	if _, err := st.CreateSessionSchedule(ctx, SessionSchedule{
		AgentID:      "agent-new",
		SessionID:    "sess-new",
		Name:         "daily patrol",
		Prompt:       "已有巡检",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "10:30",
		Timezone:     "Asia/Shanghai",
	}); err != nil {
		t.Fatalf("create dest colliding schedule: %v", err)
	}

	// No-op checks: empty or identical
	if noop, err := st.MigrateSessionSchedules(ctx, "", "sess-old", "agent-new", "sess-new"); err != nil || len(noop) != 0 {
		t.Fatalf("expected empty noop, got len=%d err=%v", len(noop), err)
	}
	if noop, err := st.MigrateSessionSchedules(ctx, "agent-old", "sess-old", "agent-old", "sess-old"); err != nil || len(noop) != 0 {
		t.Fatalf("expected identical noop, got len=%d err=%v", len(noop), err)
	}

	// Migrate
	migrated, err := st.MigrateSessionSchedules(ctx, "agent-old", "sess-old", "agent-new", "sess-new")
	if err != nil {
		t.Fatalf("MigrateSessionSchedules: %v", err)
	}
	if len(migrated) != 1 {
		t.Fatalf("expected exactly 1 migrated schedule (non-colliding s1), got %d: %+v", len(migrated), migrated)
	}
	if migrated[0].ID != s1.ID || migrated[0].AgentID != "agent-new" || migrated[0].SessionID != "sess-new" {
		t.Fatalf("unexpected migrated record: %+v", migrated[0])
	}

	// Verify colliding s2 stayed on source session untouched
	remainingOld, err := st.ListSessionSchedules(ctx, "agent-old", "sess-old")
	if err != nil {
		t.Fatalf("ListSessionSchedules old: %v", err)
	}
	if len(remainingOld) != 1 || remainingOld[0].ID != s2.ID {
		t.Fatalf("expected colliding schedule s2 to remain on source, got %+v", remainingOld)
	}

	// Verify destination now has both its original and migrated s1
	destList, err := st.ListSessionSchedules(ctx, "agent-new", "sess-new")
	if err != nil {
		t.Fatalf("ListSessionSchedules new: %v", err)
	}
	if len(destList) != 2 {
		t.Fatalf("expected 2 schedules on destination, got %d: %+v", len(destList), destList)
	}
}
