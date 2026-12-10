package noosphere

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestNoosphereSkipsArchivedSessionsInSayDoAndLiveScan(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere_archive.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-active", "agent_id": "agy", "title": "OpsCore 架构评审",
		"project_name": "OpsCore", "workspace": "/work/OpsCore",
		"status": "idle", "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-archived", "agent_id": "agy", "title": "OpsCore 已归档历史会话",
		"project_name": "OpsCore", "workspace": "/work/OpsCore",
		"status": "idle", "updated_at": now,
		"archived": true, "archived_at": now,
	}); err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(st, nil)
	realms, err := repo.ListRealms(ctx)
	if err != nil || len(realms) == 0 {
		t.Fatalf("expected default realms, err=%v", err)
	}
	workRealm := realms[0]
	workRealm.ProjectNames = append(workRealm.ProjectNames, "OpsCore")
	if _, err := repo.UpsertRealm(ctx, workRealm); err != nil {
		t.Fatal(err)
	}

	report, err := repo.ComputeSayDoGap(ctx, workRealm.ID, 30)
	if err != nil {
		t.Fatalf("ComputeSayDoGap: %v", err)
	}
	if report.ScannedSessions != 1 {
		t.Fatalf("expected archived session to be skipped in Say-Do scan (want 1 active session), got %d", report.ScannedSessions)
	}
}
