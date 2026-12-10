package agentapi

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestAgentAPISessionsListAndDigestSkipArchivedSessions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "agentapi_archive.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "AGY", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-active", "agent_id": "agy", "title": "活跃会话",
		"project_name": "OpsCore", "workspace": "/work/OpsCore",
		"status": "idle", "updated_at": now,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-archived", "agent_id": "agy", "title": "已归档会话",
		"project_name": "OpsCore", "workspace": "/work/OpsCore",
		"status": "idle", "updated_at": now,
		"archived": true, "archived_at": now,
	}); err != nil {
		t.Fatal(err)
	}

	h := &Handler{options: Options{Store: st}}

	// 1. Default sessions.list skips archived sessions.
	listRaw, err := h.invokeSessionsList(ctx, map[string]any{})
	if err != nil {
		t.Fatalf("invokeSessionsList: %v", err)
	}
	listMap := listRaw.(map[string]any)
	items := listMap["items"].([]map[string]any)
	if len(items) != 1 || items[0]["id"] != "s-active" {
		t.Fatalf("expected only active session in default sessions.list, got %+v", items)
	}

	// 2. include_archived=true exposes both with archived metadata.
	listAllRaw, err := h.invokeSessionsList(ctx, map[string]any{"include_archived": true})
	if err != nil {
		t.Fatalf("invokeSessionsList include_archived: %v", err)
	}
	allItems := listAllRaw.(map[string]any)["items"].([]map[string]any)
	if len(allItems) != 2 {
		t.Fatalf("expected 2 sessions when include_archived=true, got %d", len(allItems))
	}

	// 3. sessions.digest skips archived sessions completely.
	digestRaw, err := h.invokeSessionsDigest(ctx, map[string]any{"since": "24h"})
	if err != nil {
		t.Fatalf("invokeSessionsDigest: %v", err)
	}
	digestMap := digestRaw.(map[string]any)
	if sessionCount, _ := digestMap["session_count"].(int); sessionCount != 1 {
		t.Fatalf("expected digest session_count=1 (archived skipped), got %+v", digestMap)
	}
}
