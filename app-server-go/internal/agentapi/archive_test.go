package agentapi

import (
	"context"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestSessionsArchiveAndUnarchiveBatch(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	_, _ = st.UpsertAgent(ctx, map[string]any{"id": "agy", "kind": "antigravity", "name": "agy", "status": "ready"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-idle", "agent_id": "agy", "title": "Idle Old", "workspace": t.TempDir(), "status": "idle", "updated_at": "2026-11-20T00:00:00Z"})
	_, _ = st.UpsertSession(ctx, map[string]any{"id": "s-run", "agent_id": "agy", "title": "Running Now", "workspace": t.TempDir(), "status": "running", "updated_at": "2026-12-10T00:00:00Z"})

	pub := &testPublisher{}
	handler, err := NewHandler(Options{Store: st, Publisher: pub, DefaultWorkspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h := handler.(*Handler)

	resRaw, err := h.Invoke(ctx, "sessions.archive", map[string]any{
		"keys": []any{"agy::s-idle", "agy::s-run"},
	})
	if err != nil {
		t.Fatalf("sessions.archive returned unexpected error: %v", err)
	}
	res := resRaw.(map[string]any)
	if res["ok"] != false {
		t.Fatalf("expected ok=false because running session fails, got %v", res)
	}
	if res["count"] != 1 {
		t.Fatalf("expected 1 archived session, got %v", res["count"])
	}
	failed, _ := res["failed"].([]map[string]any)
	if len(failed) != 1 || failed[0]["session_id"] != "s-run" {
		t.Fatalf("expected s-run failure, got %v", failed)
	}

	sIdle, _ := st.GetSession(ctx, "agy", "s-idle")
	if archived, _ := sIdle["archived"].(bool); !archived {
		t.Fatalf("expected s-idle to be archived in store")
	}

	unarchRaw, err := h.Invoke(ctx, "sessions.unarchive", map[string]any{
		"key": "agy::s-idle",
	})
	if err != nil {
		t.Fatalf("sessions.unarchive returned error: %v", err)
	}
	unarch := unarchRaw.(map[string]any)
	if unarch["ok"] != true || unarch["count"] != 1 {
		t.Fatalf("expected ok=true count=1, got %v", unarch)
	}
	sIdle, _ = st.GetSession(ctx, "agy", "s-idle")
	if archived, _ := sIdle["archived"].(bool); archived {
		t.Fatalf("expected s-idle to be unarchived in store")
	}
}

func TestSessionsHandoffCapability(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	handler, err := NewHandler(Options{Store: st, Publisher: &testPublisher{}, DefaultWorkspace: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h := handler.(*Handler)

	if _, err := h.Invoke(ctx, "sessions.handoff", map[string]any{"key": "agy::src-1"}); err == nil {
		t.Fatalf("expected handoff_unavailable error when SessionHandoff is unset")
	}

	var captured map[string]any
	h.SetSessionHandoff(func(_ context.Context, input map[string]any) (map[string]any, error) {
		captured = input
		return map[string]any{
			"ok":                true,
			"source_key":        "agy::src-1",
			"target_key":        "agy::dst-1",
			"target_agent_id":   "agy",
			"target_session_id": "dst-1",
			"archived_source":   true,
		}, nil
	})

	if _, err := h.Invoke(ctx, "sessions.handoff", map[string]any{"key": "invalid-key"}); err == nil {
		t.Fatalf("expected invalid_input error for malformed key")
	}

	resRaw, err := h.Invoke(ctx, "sessions.handoff", map[string]any{
		"key":               "agy::src-1",
		"target_agent_id":   "codex",
		"provider":          "openai",
		"model":             "gpt-5",
		"effort":            "high",
		"operation_id":      "op-h1",
		"archive_source":    false,
		"migrate_schedules": true,
	})
	if err != nil {
		t.Fatalf("sessions.handoff failed: %v", err)
	}
	res := resRaw.(map[string]any)
	if res["ok"] != true || res["target_key"] != "agy::dst-1" {
		t.Fatalf("unexpected handoff response: %+v", res)
	}
	if captured["source_agent_id"] != "agy" || captured["source_session_id"] != "src-1" ||
		captured["target_agent_id"] != "codex" || captured["provider"] != "openai" ||
		captured["model"] != "gpt-5" || captured["effort"] != "high" ||
		captured["operation_id"] != "op-h1" || captured["archive_source"] != false ||
		captured["migrate_schedules"] != true {
		t.Fatalf("unexpected captured handoff input: %+v", captured)
	}
}
