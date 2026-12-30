package projection

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestCodexCommandExecutionEmitsLiveToolMessagesAndUniqueEventIDs(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":         "codex-s1",
		"agent_id":   "codex-a1",
		"title":      "Codex Live Test",
		"status":     "running",
		"updated_at": "2026-12-30T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	applyFrame := func(seq int64, payload map[string]any) []store.Event {
		t.Helper()
		projector, err := st.RegisterProjector(fmt.Sprintf("codex-live-%d", seq), func(tx *sql.Tx) ([]store.Event, error) {
			return projectCodexNotificationTx(ctx, tx, "codex-s1", "codex-a1", payload)
		})
		if err != nil {
			t.Fatal(err)
		}
		events, err := st.ApplyFrame(ctx, "epoch-live", "codex-s1", seq, projector)
		if err != nil {
			t.Fatal(err)
		}
		return events
	}

	started := applyFrame(1, map[string]any{
		"frame": map[string]any{
			"method": "item/started",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-1",
				"item": map[string]any{
					"id":      "cmd-item-1",
					"type":    "commandExecution",
					"command": "python analyze.py",
					"status":  "in_progress",
				},
			},
		},
	})
	var foundStartMsg bool
	for _, ev := range started {
		if ev.Type == "message.upsert" {
			if ev.Cursor != 0 {
				t.Fatalf("expected transient cursor=0 for live tool message.upsert, got %d", ev.Cursor)
			}
			if ev.Data["role"] != "tool" || ev.Data["kind"] != "tool" || ev.Data["id"] != "cmd-item-1" {
				t.Fatalf("unexpected started tool message: %+v", ev.Data)
			}
			tool, _ := ev.Data["tool"].(map[string]any)
			if tool["name"] != "commandExecution" || tool["status"] != "running" {
				t.Fatalf("unexpected started tool payload: %+v", tool)
			}
			foundStartMsg = true
		}
	}
	if !foundStartMsg {
		t.Fatalf("expected live message.upsert on item/started commandExecution, got %+v", started)
	}

	// Emit rapid outputDelta bursts and verify every single event gets a unique ID.
	seenIDs := make(map[string]bool)
	for i := int64(0); i < 64; i++ {
		evs := applyFrame(2+i, map[string]any{
			"frame": map[string]any{
				"method": "item/commandExecution/outputDelta",
				"params": map[string]any{
					"threadId": "codex-s1",
					"turnId":   "turn-1",
					"itemId":   "cmd-item-1",
					"delta":    "line chunk\n",
				},
			},
		})
		var gotDelta bool
		for _, ev := range evs {
			if ev.ID != "" {
				if seenIDs[ev.ID] {
					t.Fatalf("duplicate live event ID detected in burst: %q", ev.ID)
				}
				seenIDs[ev.ID] = true
			}
			if ev.Type == "message.delta" {
				if ev.Cursor != 0 {
					t.Fatalf("expected transient cursor=0 for outputDelta, got %d", ev.Cursor)
				}
				if ev.Data["id"] != "cmd-item-1" || ev.Data["role"] != "tool" || ev.Data["text"] != "line chunk\n" {
					t.Fatalf("unexpected outputDelta message.delta: %+v", ev.Data)
				}
				gotDelta = true
			}
		}
		if !gotDelta {
			t.Fatalf("expected message.delta on item/commandExecution/outputDelta, got %+v", evs)
		}
	}

	const sentinelOutput = "command stdout sentinel 9981"
	completed := applyFrame(66, map[string]any{
		"frame": map[string]any{
			"method": "item/completed",
			"params": map[string]any{
				"threadId": "codex-s1",
				"turnId":   "turn-1",
				"item": map[string]any{
					"id":               "cmd-item-1",
					"type":             "commandExecution",
					"command":          "python analyze.py",
					"aggregatedOutput": sentinelOutput,
					"exitCode":         0,
					"status":           "completed",
				},
			},
		},
	})
	var foundCompletedMsg bool
	for _, ev := range completed {
		if ev.Type == "message.upsert" && ev.Data["id"] == "cmd-item-1" {
			if ev.Cursor != 0 {
				t.Fatalf("expected transient cursor=0 for completed tool message.upsert, got %d", ev.Cursor)
			}
			raw, _ := json.Marshal(ev.Data)
			if !strings.Contains(string(raw), sentinelOutput) {
				t.Fatalf("completed tool message missing aggregated output: %s", string(raw))
			}
			if ev.Data["completed_at"] == "" || ev.Data["completed_at"] == nil {
				t.Fatalf("completed tool message missing completed_at: %+v", ev.Data)
			}
			foundCompletedMsg = true
		}
	}
	if !foundCompletedMsg {
		t.Fatalf("expected live message.upsert on item/completed commandExecution, got %+v", completed)
	}

	// Ensure transcript payload stayed strictly outside SQLite tables.
	for _, query := range []string{
		"SELECT COUNT(*) FROM messages",
		"SELECT COUNT(*) FROM events WHERE data LIKE '%" + sentinelOutput + "%'",
		"SELECT COUNT(*) FROM tasks WHERE progress LIKE '%" + sentinelOutput + "%' OR logs LIKE '%" + sentinelOutput + "%'",
	} {
		var count int
		if err := st.DB().QueryRowContext(ctx, query).Scan(&count); err != nil || count != 0 {
			t.Fatalf("transcript payload leaked to sqlite (%s): count=%d err=%v", query, count, err)
		}
	}
}
