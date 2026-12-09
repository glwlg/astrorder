package concierge

import (
	"context"
	"fmt"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func TestStewardSessionRotationMigratesSchedulesAndProvisionsNightly(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	repo := noosphere.NewRepository(st, func() time.Time { return now })
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("EnsureBootstrapped: %v", err)
	}

	seq := 0
	svc := NewService(Options{
		Store:     st,
		Noosphere: repo,
		Now:       func() time.Time { return now },
		SendToSteward: func(_ context.Context, req StewardTurnRequest) (StewardTurnResult, error) {
			seq++
			sid := fmt.Sprintf("steward-sess-%d", seq)
			return StewardTurnResult{
				AgentID:      "local-codex",
				SessionID:    sid,
				SessionKey:   "local-codex::" + sid,
				SessionTitle: "工作域常驻会话",
				WatchID:      "w-" + sid,
				CreatedNew:   true,
				ProjectName:  "识海 · 工作",
			}, nil
		},
	})

	aid := "local-codex"
	ws := "/tmp/noosphere"
	svc.UpdateSettings(ctx, SettingsPatch{
		BoundAgentID:   &aid,
		BoundWorkspace: &ws,
	})

	// Turn 1: creates steward-sess-1 for realm_work -> automatically gets default nightly schedule
	res1, err := svc.HandleUtterance(ctx, UtteranceRequest{
		Text:    "梳理本周工作重点",
		RealmID: "realm_work",
		Source:  "text",
	})
	if err != nil || !res1.OK {
		t.Fatalf("turn 1 failed: %v", err)
	}
	scheds1, err := st.ListSessionSchedules(ctx, "local-codex", "steward-sess-1")
	if err != nil {
		t.Fatalf("list schedules 1: %v", err)
	}
	if len(scheds1) != 1 || scheds1[0].Name != "识海 · 工作夜间整理" {
		t.Fatalf("expected default nightly schedule on steward-sess-1, got %+v", scheds1)
	}

	// Add a custom schedule on steward-sess-1 before rotating
	if _, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:      "local-codex",
		SessionID:    "steward-sess-1",
		Name:         "每日站会提醒",
		Prompt:       "准备站会同步",
		Enabled:      true,
		ScheduleKind: "daily",
		DailyTime:    "09:30",
		Timezone:     "Asia/Shanghai",
	}); err != nil {
		t.Fatalf("create custom schedule: %v", err)
	}

	// Rotate sticky session with opening prompt -> creates steward-sess-2 and migrates BOTH schedules!
	res2, err := svc.NewStewardSessionForRealm(ctx, "realm_work", "开启新的一周工作会话", "text", false)
	if err != nil || !res2.OK {
		t.Fatalf("rotate session failed: %v", err)
	}

	scheds2, err := st.ListSessionSchedules(ctx, "local-codex", "steward-sess-2")
	if err != nil {
		t.Fatalf("list schedules 2: %v", err)
	}
	if len(scheds2) != 2 {
		t.Fatalf("expected 2 schedules migrated onto steward-sess-2 (custom + nightly, no duplicate), got %d: %+v", len(scheds2), scheds2)
	}
	oldRemaining, _ := st.ListSessionSchedules(ctx, "local-codex", "steward-sess-1")
	if len(oldRemaining) != 0 {
		t.Fatalf("expected 0 schedules remaining on old session, got %d", len(oldRemaining))
	}
}
