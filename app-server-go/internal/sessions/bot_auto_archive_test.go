package sessions

import (
	"context"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func setSessionUpdatedAtForTest(t *testing.T, st *store.Store, agentID, sessionID, updatedAt string) {
	t.Helper()
	if _, err := st.DB().ExecContext(context.Background(),
		`UPDATE sessions SET updated_at=? WHERE agent_id=? AND id=?`,
		updatedAt, agentID, sessionID,
	); err != nil {
		t.Fatalf("update session timestamp: %v", err)
	}
}

func TestSweepExpiredBotSessionsArchivesOldIdleBotSessionsOnly(t *testing.T) {
	ctx := context.Background()
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()

	seedRefreshAgent(t, st, "agy-local", "antigravity", "")
	seedRefreshAgent(t, st, "agy-ssh", "antigravity-ssh", "ssh-box-1")

	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	oldRFC := now.Add(-31 * 24 * time.Hour).Format(time.RFC3339Nano)
	oldSQLite := now.Add(-45 * 24 * time.Hour).Format("2006-01-02 15:04:05.000000")
	recentRFC := now.Add(-29 * 24 * time.Hour).Format(time.RFC3339Nano)
	tenDaysAgo := now.Add(-10 * 24 * time.Hour).Format(time.RFC3339Nano)
	fiveDaysAgo := now.Add(-5 * 24 * time.Hour).Format(time.RFC3339Nano)

	// 1. Old idle Bot session (Windows drive case + slash normalization) -> MUST archive.
	seedRefreshSession(t, st, "agy-local", "bot-old-win", map[string]any{
		"status":    "idle",
		"workspace": `p:/workspace/video/`,
		"title":     "31天前 Bot 会话",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "bot-old-win", oldRFC)

	// 2. Old idle SSH Bot session with legacy SQLite space timestamp -> MUST archive.
	seedRefreshSession(t, st, "agy-ssh", "bot-old-ssh", map[string]any{
		"status":        "idle",
		"workspace":     "/home/luwei/workspace/video",
		"connection_id": "ssh-box-1",
		"title":         "45天前 SSH Bot 会话",
	})
	setSessionUpdatedAtForTest(t, st, "agy-ssh", "bot-old-ssh", oldSQLite)

	// 3. Recent Bot session (29 days old < 30 days) -> MUST stay live.
	seedRefreshSession(t, st, "agy-local", "bot-recent", map[string]any{
		"status":    "idle",
		"workspace": `P:\workspace\video`,
		"title":     "29天前 Bot 会话",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "bot-recent", recentRFC)

	// 4. Old non-Bot session (45 days old) -> MUST stay live.
	seedRefreshSession(t, st, "agy-local", "regular-old", map[string]any{
		"status":    "idle",
		"workspace": `P:\workspace\normal-project`,
		"title":     "普通项目旧会话",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "regular-old", oldSQLite)

	// 5. Same workspace path as SSH Bot but different connection_id (local) -> MUST stay live.
	seedRefreshSession(t, st, "agy-local", "wrong-conn", map[string]any{
		"status":    "idle",
		"workspace": "/home/luwei/workspace/video",
		"title":     "不同连接同名目录",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "wrong-conn", oldSQLite)

	// 6. Bot with AutoArchiveDays=0 (disabled) -> MUST stay live.
	seedRefreshSession(t, st, "agy-local", "bot-disabled-old", map[string]any{
		"status":    "idle",
		"workspace": `P:\workspace\permanent-bot`,
		"title":     "关闭自动归档的 Bot",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "bot-disabled-old", oldSQLite)

	// 7. Bot with custom AutoArchiveDays=7 -> 10d old archives, 5d old stays live.
	seedRefreshSession(t, st, "agy-local", "bot-7d-expired", map[string]any{
		"status":    "idle",
		"workspace": `P:\workspace\short-bot`,
		"title":     "10天前（7天策略）",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "bot-7d-expired", tenDaysAgo)
	seedRefreshSession(t, st, "agy-local", "bot-7d-fresh", map[string]any{
		"status":    "idle",
		"workspace": `P:\workspace\short-bot`,
		"title":     "5天前（7天策略）",
	})
	setSessionUpdatedAtForTest(t, st, "agy-local", "bot-7d-fresh", fiveDaysAgo)

	h.SetBotAutoArchiveProvider(func(context.Context) ([]BotAutoArchiveTarget, error) {
		return []BotAutoArchiveTarget{
			{BotID: "b1", Slug: "win-video", Workspace: `P:\workspace\video`, ConnectionID: "", AutoArchiveDays: DefaultBotSessionAutoArchiveDays},
			{BotID: "b2", Slug: "ssh-video", Workspace: "/home/luwei/workspace/video", ConnectionID: "ssh-box-1", AutoArchiveDays: DefaultBotSessionAutoArchiveDays},
			{BotID: "b3", Slug: "permanent", Workspace: `P:\workspace\permanent-bot`, ConnectionID: "", AutoArchiveDays: 0},
			{BotID: "b4", Slug: "short-bot", Workspace: `P:\workspace\short-bot`, ConnectionID: "", AutoArchiveDays: 7},
		}, nil
	})

	count, err := h.SweepExpiredBotSessions(ctx, now)
	if err != nil {
		t.Fatalf("SweepExpiredBotSessions: %v", err)
	}
	if count != 3 {
		t.Fatalf("archived count = %d, want 3", count)
	}

	assertArchived := func(agentID, sessionID string, want bool) {
		t.Helper()
		row, err := st.GetSession(ctx, agentID, sessionID)
		if err != nil || row == nil {
			t.Fatalf("GetSession(%s, %s): %v", agentID, sessionID, err)
		}
		got, _ := row["archived"].(bool)
		if got != want {
			t.Errorf("session %s::%s archived=%v, want %v", agentID, sessionID, got, want)
		}
	}

	assertArchived("agy-local", "bot-old-win", true)
	assertArchived("agy-ssh", "bot-old-ssh", true)
	assertArchived("agy-local", "bot-7d-expired", true)
	assertArchived("agy-local", "bot-recent", false)
	assertArchived("agy-local", "regular-old", false)
	assertArchived("agy-local", "wrong-conn", false)
	assertArchived("agy-local", "bot-disabled-old", false)
	assertArchived("agy-local", "bot-7d-fresh", false)

	// Second sweep at same timestamp is idempotent (0 newly archived).
	count2, err := h.SweepExpiredBotSessions(ctx, now)
	if err != nil {
		t.Fatalf("second sweep: %v", err)
	}
	if count2 != 0 {
		t.Fatalf("expected 0 on idempotent second sweep, got %d", count2)
	}

	// Manually unarchiving bumps updated_at, so a sweep immediately after will not re-archive it.
	if _, err := h.UnarchiveSession(ctx, "agy-local", "bot-old-win"); err != nil {
		t.Fatalf("UnarchiveSession: %v", err)
	}
	count3, err := h.SweepExpiredBotSessions(ctx, time.Now().UTC())
	if err != nil {
		t.Fatalf("sweep after unarchive: %v", err)
	}
	if count3 != 0 {
		t.Fatalf("expected unarchived session to stay live, got archived=%d", count3)
	}
	assertArchived("agy-local", "bot-old-win", false)
}

func TestSweepExpiredBotSessionsRespectsSafetyGuards(t *testing.T) {
	ctx := context.Background()
	h, st, _, cleanup := setupTestServer(t, &mockDaemonServer{})
	defer cleanup()

	seedRefreshAgent(t, st, "agy", "antigravity", "")
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	oldRFC := now.Add(-40 * 24 * time.Hour).Format(time.RFC3339Nano)
	ws := `P:\workspace\guarded-bot`

	// Running session
	seedRefreshSession(t, st, "agy", "bot-running", map[string]any{"status": "running", "workspace": ws})
	setSessionUpdatedAtForTest(t, st, "agy", "bot-running", oldRFC)

	// Waiting approval session
	seedRefreshSession(t, st, "agy", "bot-waiting", map[string]any{"status": "waiting_approval", "workspace": ws})
	setSessionUpdatedAtForTest(t, st, "agy", "bot-waiting", oldRFC)

	// Active UI view lease
	seedRefreshSession(t, st, "agy", "bot-viewed", map[string]any{"status": "idle", "workspace": ws})
	setSessionUpdatedAtForTest(t, st, "agy", "bot-viewed", oldRFC)
	h.views.touch("agy::bot-viewed", now)

	// Enabled recurring schedule
	seedRefreshSession(t, st, "agy", "bot-scheduled", map[string]any{"status": "idle", "workspace": ws})
	setSessionUpdatedAtForTest(t, st, "agy", "bot-scheduled", oldRFC)
	if _, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		ID:              "sched-bot-1",
		AgentID:         "agy",
		SessionID:       "bot-scheduled",
		Name:            "月度巡检",
		Prompt:          "巡检",
		Enabled:         true,
		ScheduleKind:    "interval",
		IntervalMinutes: 60,
		Timezone:        "UTC",
		WhenBusy:        "skip",
		MisfirePolicy:   "skip",
	}); err != nil {
		t.Fatalf("CreateSessionSchedule: %v", err)
	}

	// Control candidate: idle and unblocked -> MUST archive.
	seedRefreshSession(t, st, "agy", "bot-ok", map[string]any{"status": "idle", "workspace": ws})
	setSessionUpdatedAtForTest(t, st, "agy", "bot-ok", oldRFC)

	h.SetBotAutoArchiveProvider(func(context.Context) ([]BotAutoArchiveTarget, error) {
		return []BotAutoArchiveTarget{
			{BotID: "b1", Slug: "guarded", Workspace: ws, AutoArchiveDays: 30},
		}, nil
	})

	count, err := h.SweepExpiredBotSessions(ctx, now)
	if err != nil {
		t.Fatalf("SweepExpiredBotSessions: %v", err)
	}
	if count != 1 {
		t.Fatalf("archived count = %d, want 1", count)
	}

	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"bot-running", false},
		{"bot-waiting", false},
		{"bot-viewed", false},
		{"bot-scheduled", false},
		{"bot-ok", true},
	} {
		row, err := st.GetSession(ctx, "agy", tc.id)
		if err != nil || row == nil {
			t.Fatalf("GetSession(%s): %v", tc.id, err)
		}
		got, _ := row["archived"].(bool)
		if got != tc.want {
			t.Errorf("session %s archived=%v, want %v", tc.id, got, tc.want)
		}
	}
}
