package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCompactStoragePrunesTasksCompactsArchivedToolOutputsAndVacuums(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "compact.sqlite3")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "ag1", "name": "AG1", "kind": "codex", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-active", "agent_id": "ag1", "title": "Active", "status": "idle", "updated_at": "2026-12-14T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s-arch", "agent_id": "ag1", "title": "Archived", "status": "idle", "archived": true, "archived_at": "2026-12-13T00:00:00Z", "updated_at": "2026-12-13T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}

	// Seed 150 completed tool tasks on active session + 1 running tool + 1 todo + 1 delegate_task.
	for i := 0; i < 150; i++ {
		ts := fmt.Sprintf("2026-12-14T00:%02d:%02dZ", i/60, i%60)
		if _, err := st.UpsertTask(ctx, map[string]any{
			"id": fmt.Sprintf("active-tool-%03d", i), "agent_id": "ag1", "session_id": "s-active",
			"kind": "tool", "title": "run_command", "status": "completed",
			"progress": map[string]any{"output": strings.Repeat("a", 512)}, "logs": []any{},
			"created_at": ts, "updated_at": ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, extra := range []map[string]any{
		{"id": "active-run", "agent_id": "ag1", "session_id": "s-active", "kind": "tool", "title": "run", "status": "running", "logs": []any{}, "created_at": "2026-12-14T01:00:00Z", "updated_at": "2026-12-14T01:00:00Z"},
		{"id": "active-todo", "agent_id": "ag1", "session_id": "s-active", "kind": "todo", "title": "keep todo", "status": "completed", "logs": []any{}, "created_at": "2026-12-14T01:00:01Z", "updated_at": "2026-12-14T01:00:01Z"},
		{"id": "active-del", "agent_id": "ag1", "session_id": "s-active", "kind": "tool", "title": "delegate_task", "status": "completed", "logs": []any{}, "created_at": "2026-12-14T01:00:02Z", "updated_at": "2026-12-14T01:00:02Z"},
	} {
		if _, err := st.UpsertTask(ctx, extra); err != nil {
			t.Fatal(err)
		}
	}

	// Seed 60 completed tool tasks + 1 subagent on archived session.
	for i := 0; i < 60; i++ {
		ts := fmt.Sprintf("2026-12-13T00:%02d:%02dZ", i/60, i%60)
		if _, err := st.UpsertTask(ctx, map[string]any{
			"id": fmt.Sprintf("arch-tool-%03d", i), "agent_id": "ag1", "session_id": "s-arch",
			"kind": "tool", "title": "read_file", "status": "completed",
			"progress": map[string]any{"output": strings.Repeat("b", 2048)}, "logs": []any{},
			"created_at": ts, "updated_at": ts,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.UpsertTask(ctx, map[string]any{
		"id": "arch-sub", "agent_id": "ag1", "session_id": "s-arch",
		"kind": "subagent", "title": "worker", "status": "completed", "logs": []any{},
		"created_at": "2026-12-13T01:00:00Z", "updated_at": "2026-12-13T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// Seed messages: huge archived tool output (CJK multibyte!), huge archived user message (MUST NOT truncate),
	// huge active tool output (MUST NOT truncate), archived delegate_task tool output (MUST NOT truncate).
	bigCJK := strings.Repeat("日志数据测试内容ABCD\n", 4000) // ~108 KB
	for _, msg := range []map[string]any{
		{"id": "m-arch-tool", "agent_id": "ag1", "session_id": "s-arch", "role": "tool", "kind": "tool", "text": bigCJK, "attachments": []any{}, "tool": map[string]any{"name": "run_command"}, "created_at": "2026-12-13T00:10:00Z"},
		{"id": "m-arch-user", "agent_id": "ag1", "session_id": "s-arch", "role": "user", "kind": "message", "text": bigCJK, "attachments": []any{}, "created_at": "2026-12-13T00:10:01Z"},
		{"id": "m-arch-del", "agent_id": "ag1", "session_id": "s-arch", "role": "tool", "kind": "tool", "text": bigCJK, "attachments": []any{}, "tool": map[string]any{"name": "delegate_task"}, "created_at": "2026-12-13T00:10:02Z"},
		{"id": "m-act-tool", "agent_id": "ag1", "session_id": "s-active", "role": "tool", "kind": "tool", "text": bigCJK, "attachments": []any{}, "tool": map[string]any{"name": "run_command"}, "created_at": "2026-12-14T00:10:00Z"},
	} {
		if _, err := st.UpsertMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}

	// Seed additional sessions and messages so sqlite_stat1 reflects realistic multi-session selectivity.
	for sIdx := 0; sIdx < 5; sIdx++ {
		sid := fmt.Sprintf("s-other-%d", sIdx)
		if _, err := st.UpsertSession(ctx, map[string]any{
			"id": sid, "agent_id": "ag1", "title": sid, "status": "idle",
			"updated_at": fmt.Sprintf("2026-12-10T00:00:%02dZ", sIdx),
		}); err != nil {
			t.Fatal(err)
		}
		for mIdx := 0; mIdx < 10; mIdx++ {
			if _, err := st.UpsertMessage(ctx, map[string]any{
				"id": fmt.Sprintf("m-%d-%d", sIdx, mIdx), "agent_id": "ag1", "session_id": sid,
				"role": "assistant", "kind": "message", "text": "hello", "attachments": []any{},
				"created_at": fmt.Sprintf("2026-12-10T00:%02d:%02dZ", sIdx, mIdx),
			}); err != nil {
				t.Fatal(err)
			}
		}
	}

	opts := DefaultCompactOptions()
	opts.Vacuum = true
	res, err := st.CompactStorage(ctx, opts)
	if err != nil {
		t.Fatalf("CompactStorage: %v", err)
	}
	// Active pruned: 150 - 120 = 30; Archived pruned: 60 - 20 = 40 -> total 70.
	if res.PrunedTasks != 70 {
		t.Fatalf("expected 70 pruned tasks, got %+v", res)
	}
	if res.CompactedMessages != 1 || res.ReclaimedMessageByte <= 50000 {
		t.Fatalf("expected 1 compacted archived tool message reclaiming >50KB, got %+v", res)
	}
	if !res.Vacuumed || res.AfterBytes >= res.BeforeBytes {
		t.Fatalf("expected VACUUM to shrink file: before=%d after=%d", res.BeforeBytes, res.AfterBytes)
	}

	// Verify active session kept 120 terminal tools + 3 protected rows = 123.
	activeTasks, err := st.ListTasks(ctx, "ag1", "s-active")
	if err != nil {
		t.Fatal(err)
	}
	if len(activeTasks) != 123 {
		t.Fatalf("active tasks=%d want 123", len(activeTasks))
	}
	// Verify archived session kept 20 terminal tools + 1 subagent = 21.
	archTasks, err := st.ListTasks(ctx, "ag1", "s-arch")
	if err != nil {
		t.Fatal(err)
	}
	if len(archTasks) != 21 {
		t.Fatalf("archived tasks=%d want 21", len(archTasks))
	}

	// Verify archived tool message is valid UTF-8 and compacted, while user/delegate/active messages are untouched.
	checkMsg := func(sid, id string) string {
		row, err := st.QueryRow(ctx, "SELECT text FROM messages WHERE agent_id='ag1' AND session_id=? AND id=?", sid, id)
		if err != nil || row == nil {
			t.Fatalf("missing message %s/%s: %v", sid, id, err)
		}
		return row["text"].(string)
	}
	compacted := checkMsg("s-arch", "m-arch-tool")
	if !utf8.ValidString(compacted) || len(compacted) > opts.MaxArchivedToolMessageBytes || !strings.Contains(compacted, "已归档工具输出已精简") {
		t.Fatalf("unexpected compacted tool message len=%d validUTF8=%v", len(compacted), utf8.ValidString(compacted))
	}
	if got := checkMsg("s-arch", "m-arch-user"); got != bigCJK {
		t.Fatalf("archived user message must never be modified")
	}
	if got := checkMsg("s-arch", "m-arch-del"); got != bigCJK {
		t.Fatalf("archived delegate_task message must never be modified")
	}
	if got := checkMsg("s-active", "m-act-tool"); got != bigCJK {
		t.Fatalf("active tool message must never be modified")
	}

	// Verify new composite indexes are actively chosen by SQLite query planner.
	for name, q := range map[string]string{
		"ix_messages_scope_row":     "EXPLAIN QUERY PLAN SELECT * FROM messages WHERE agent_id='ag1' AND session_id='s-active' ORDER BY row_id ASC",
		"ix_sessions_updated_row":   "EXPLAIN QUERY PLAN SELECT * FROM sessions ORDER BY updated_at DESC, row_id DESC",
		"ix_tasks_scope_updated_row": "EXPLAIN QUERY PLAN SELECT * FROM tasks WHERE agent_id='ag1' AND session_id='s-active' ORDER BY updated_at DESC, row_id DESC LIMIT 120",
	} {
		planRows, err := st.QueryRows(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var combined strings.Builder
		for _, r := range planRows {
			combined.WriteString(fmt.Sprint(r["detail"]))
			combined.WriteByte('\n')
		}
		if !strings.Contains(combined.String(), name) {
			t.Fatalf("expected query plan to use %s, got:\n%s", name, combined.String())
		}
		if strings.Contains(combined.String(), "USE TEMP B-TREE FOR ORDER BY") {
			t.Fatalf("expected %s to eliminate temp B-tree sort, got:\n%s", name, combined.String())
		}
	}
}
