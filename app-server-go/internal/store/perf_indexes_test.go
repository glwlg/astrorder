package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func explainPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed for %q: %v", query, err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		b.WriteString(detail)
		b.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestHotPathQueryPlansUseIndexes(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "plans.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. PendingApprovals uses partial index ix_workspace_preferences_pending_approvals.
	plan := explainPlan(t, st.readPool(), `SELECT value FROM workspace_preferences WHERE "key" >= 'approval:' AND "key" < 'approval;' AND json_extract(value, '$.state') = 'pending' ORDER BY "key"`)
	if !strings.Contains(plan, "ix_workspace_preferences_pending_approvals") {
		t.Fatalf("expected ix_workspace_preferences_pending_approvals in plan, got:\n%s", plan)
	}

	// 2. Prefix query on workspace_preferences uses primary key B-Tree search (not full table scan).
	plan = explainPlan(t, st.readPool(), `SELECT "key", value FROM workspace_preferences WHERE "key" >= ? AND "key" < ? ORDER BY "key"`, "bot_group:", "bot_group;")
	if strings.Contains(plan, "SCAN workspace_preferences") {
		t.Fatalf("expected index range search on workspace_preferences, got:\n%s", plan)
	}

	// 3. QueueCommands & ActiveCommands use ix_commands_active_state partial index without temp sort.
	plan = explainPlan(t, st.readPool(), `SELECT * FROM commands WHERE state IN ('received','queued','accepted','running','unknown','failed') AND (state IN ('received','queued','accepted','running') OR action='enqueue') ORDER BY row_id`)
	if !strings.Contains(plan, "ix_commands_active_state") || strings.Contains(plan, "USE TEMP B-TREE") {
		t.Fatalf("expected ix_commands_active_state without temp sort for QueueCommands, got:\n%s", plan)
	}
	plan = explainPlan(t, st.readPool(), `SELECT * FROM commands WHERE state IN ('received','queued','accepted','running','unknown','failed') AND state IN ('received','queued','accepted','running') ORDER BY row_id`)
	if !strings.Contains(plan, "ix_commands_active_state") || strings.Contains(plan, "USE TEMP B-TREE") {
		t.Fatalf("expected ix_commands_active_state without temp sort for ActiveCommands, got:\n%s", plan)
	}

	// 4. Active session refs query uses ix_sessions_status.
	plan = explainPlan(t, st.readPool(), `SELECT agent_id, id, status FROM sessions WHERE status IN ('running','waiting_approval')`)
	if !strings.Contains(plan, "ix_sessions_status") {
		t.Fatalf("expected ix_sessions_status, got:\n%s", plan)
	}

	// 5. Event dedup lookup for system events (agent_id IS NULL) uses covering index, and single-column event_id lookup uses ix_events_event_id.
	plan = explainPlan(t, st.readPool(), `SELECT count(*) FROM events WHERE event_id=? AND agent_id IS NULL`, "ev-1")
	if strings.Contains(plan, "SCAN events") {
		t.Fatalf("expected index search for system event dedup, got:\n%s", plan)
	}
	plan = explainPlan(t, st.readPool(), `SELECT cursor FROM events WHERE event_id=?`, "ev-1")
	if !strings.Contains(plan, "ix_events_event_id") {
		t.Fatalf("expected ix_events_event_id for event_id lookup, got:\n%s", plan)
	}

	// 6. SearchMessages (3+ rune term) uses messages_fts virtual table index + primary key lookup on messages.
	plan = explainPlan(t, st.readPool(), `SELECT m.id FROM messages_fts f JOIN messages m ON m.row_id = f.rowid JOIN sessions s ON s.agent_id = m.agent_id AND s.id = m.session_id WHERE messages_fts MATCH ? AND m.kind = 'message' ORDER BY m.created_at DESC LIMIT 20`, `"alembic"`)
	if !strings.Contains(plan, "VIRTUAL TABLE INDEX") || strings.Contains(plan, "SCAN m") {
		t.Fatalf("expected messages_fts index search without full scan of messages, got:\n%s", plan)
	}

	// 7. Short-term SearchMessages (<3 runes) uses ix_messages_kind_created without temp B-Tree sort.
	plan = explainPlan(t, st.readPool(), `SELECT m.id FROM messages m JOIN sessions s ON s.agent_id = m.agent_id AND s.id = m.session_id WHERE m.kind = 'message' AND lower(m.text) LIKE lower(?) ESCAPE '\' ORDER BY m.created_at DESC LIMIT 20`, "%go%")
	if !strings.Contains(plan, "ix_messages_kind_created") || strings.Contains(plan, "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatalf("expected ix_messages_kind_created without temp sort, got:\n%s", plan)
	}
}

func TestSearchMessagesFTS5TrigramCJKShortTermsAndSyncTriggers(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "search-fts.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a1", "kind": "codex", "name": "Codex", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s1", "agent_id": "a1", "title": "性能调优", "status": "idle", "updated_at": "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertMessage(ctx, map[string]any{
		"id": "m1", "agent_id": "a1", "session_id": "s1", "role": "assistant", "kind": "message",
		"text": "完成 SQLite 索引优化与全文检索升级", "created_at": "2026-12-01T00:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// 3+ rune CJK trigram match.
	hits, err := st.SearchMessages(ctx, "全文检索", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "m1" {
		t.Fatalf("CJK 4-rune search hits=%+v err=%v", hits, err)
	}
	// Mixed 3+ rune ASCII + 2-rune CJK term.
	hits, err = st.SearchMessages(ctx, "sqlite 索引", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "m1" {
		t.Fatalf("mixed search hits=%+v err=%v", hits, err)
	}
	// Pure 2-rune CJK fallback via ix_messages_kind_created.
	hits, err = st.SearchMessages(ctx, "升级", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != "m1" {
		t.Fatalf("2-rune search hits=%+v err=%v", hits, err)
	}

	// Update text -> FTS5 update triggers keep index consistent (old term gone, new term found).
	if _, err := st.UpsertMessage(ctx, map[string]any{
		"id": "m1", "agent_id": "a1", "session_id": "s1", "role": "assistant", "kind": "message",
		"text": "已切换至 WAL 增量归档策略", "created_at": "2026-12-01T00:01:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if oldHits, err := st.SearchMessages(ctx, "全文检索", 10); err != nil || len(oldHits) != 0 {
		t.Fatalf("stale FTS entry survived update: hits=%+v err=%v", oldHits, err)
	}
	if newHits, err := st.SearchMessages(ctx, "增量归档", 10); err != nil || len(newHits) != 1 {
		t.Fatalf("updated FTS entry missing: hits=%+v err=%v", newHits, err)
	}

	// Delete session -> deletes message -> FTS5 delete trigger clears index.
	if ok, err := st.DeleteSession(ctx, "a1", "s1"); err != nil || !ok {
		t.Fatalf("DeleteSession=%v err=%v", ok, err)
	}
	if afterDel, err := st.SearchMessages(ctx, "增量归档", 10); err != nil || len(afterDel) != 0 {
		t.Fatalf("deleted message remained in FTS: hits=%+v err=%v", afterDel, err)
	}
}

func TestBatchedEventPruningRespectsLogicalRetentionAndPruneEvents(t *testing.T) {
	ctx := context.Background()
	st, err := OpenWithOptions(filepath.Join(t.TempDir(), "batch-prune.sqlite3"), Options{EventRetention: 50})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Append 65 events (eventPruneBatch(50) == 16 -> physical prune runs at cursor 64, not 65).
	for i := 1; i <= 65; i++ {
		if _, err := st.AppendEvent(ctx, Event{
			ID:   fmt.Sprintf("ev-%d", i),
			Type: "fixture",
			Data: map[string]any{"n": i},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Logical retention window is cursors 16..65 (50 events).
	resync, _, err := st.ReplayEvents(ctx, 14)
	if err != nil || !resync {
		t.Fatalf("expected resync=true for after=14 with retention=50 at latest=65, got resync=%v err=%v", resync, err)
	}
	resync, evs, err := st.ReplayEvents(ctx, 15)
	if err != nil || resync || len(evs) != 50 || evs[0].ID != "ev-16" || evs[49].ID != "ev-65" {
		t.Fatalf("retained replay mismatch: resync=%v len=%d err=%v", resync, len(evs), err)
	}
	// Append 5 more events (66..70, none divisible by 16) -> PruneEvents physically cleans up trailing excess.
	for i := 66; i <= 70; i++ {
		if _, err := st.AppendEvent(ctx, Event{
			ID:   fmt.Sprintf("ev-%d", i),
			Type: "fixture",
			Data: map[string]any{"n": i},
		}); err != nil {
			t.Fatal(err)
		}
	}
	deleted, err := st.PruneEvents(ctx)
	if err != nil || deleted == 0 {
		t.Fatalf("expected PruneEvents to physically trim batched excess rows, deleted=%d err=%v", deleted, err)
	}
	var physicalCount int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&physicalCount); err != nil || physicalCount != 50 {
		t.Fatalf("physical event count=%d err=%v, want 50", physicalCount, err)
	}
}

func TestWorkspacePreferencesPrefixQuerySessionCleanupAndApprovalPruning(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "prefs.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Seed large unrelated blob and prefixed keys.
	if err := st.SetPreference(ctx, "meetings:records:v1", strings.Repeat("M", 64*1024), true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, "bot_group:g1", map[string]any{"name": "Alpha"}, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, "bot_group:g2", map[string]any{"name": "Beta"}, true); err != nil {
		t.Fatal(err)
	}
	// Identical overwrite is a safe no-op.
	if err := st.SetPreference(ctx, "bot_group:g1", map[string]any{"name": "Alpha"}, true); err != nil {
		t.Fatal(err)
	}
	byPrefix, err := st.ListPreferencesByPrefix(ctx, "bot_group:")
	if err != nil || len(byPrefix) != 2 || byPrefix["bot_group:g1"].(map[string]any)["name"] != "Alpha" {
		t.Fatalf("ListPreferencesByPrefix=%#v err=%v", byPrefix, err)
	}

	// Verify DeleteSession cleans ALL per-session preference keys including sleep/speed/plan_revision.
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s1", "agent_id": "a1", "title": "t", "status": "idle", "updated_at": "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	pairJSON, _ := json.Marshal([]string{"a1", "s1"})
	perSessionKeys := []string{
		"session_sleep:" + string(pairJSON),
		"session_speed:a1\x00s1",
		"native_plan_revision:" + string(pairJSON),
		SessionTitleKey("a1", "s1"),
		"blackboard_scope:a1::s1",
		"blackboard:session:a1::s1:k1",
		"blackboard:swarm:a1::s1:k2",
	}
	for _, k := range perSessionKeys {
		if err := st.SetPreference(ctx, k, true, true); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := st.DeleteSession(ctx, "a1", "s1"); err != nil || !ok {
		t.Fatalf("DeleteSession=%v err=%v", ok, err)
	}
	for _, k := range perSessionKeys {
		pref, err := st.GetPreference(ctx, k)
		if err != nil || pref.Exists {
			t.Fatalf("per-session preference %q leaked after DeleteSession: %+v err=%v", k, pref, err)
		}
	}

	// Verify PruneResolvedApprovals trims excess resolved approvals while preserving pending ones.
	for i := 1; i <= 5; i++ {
		ts := time.Date(2026, 12, 1, 0, i, 0, 0, time.UTC).Format(time.RFC3339Nano)
		if _, err := st.AppendEvent(ctx, Event{
			ID:        fmt.Sprintf("ap-res-%d", i),
			Type:      "approval.upsert",
			AgentID:   "a2",
			SessionID: "s2",
			Data: map[string]any{
				"id":         fmt.Sprintf("ap-%d", i),
				"agent_id":   "a2",
				"session_id": "s2",
				"state":      "approved",
				"updated_at": ts,
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AppendEvent(ctx, Event{
		ID:        "ap-pend-1",
		Type:      "approval.upsert",
		AgentID:   "a2",
		SessionID: "s2",
		Data:      map[string]any{"id": "ap-pending", "agent_id": "a2", "session_id": "s2", "state": "pending"},
	}); err != nil {
		t.Fatal(err)
	}
	pruned, err := st.PruneResolvedApprovals(ctx, 2)
	if err != nil || pruned != 3 {
		t.Fatalf("PruneResolvedApprovals pruned=%d err=%v, want 3", pruned, err)
	}
	pending, err := st.PendingApprovals(ctx)
	if err != nil || len(pending) != 1 || pending[0]["id"] != "ap-pending" {
		t.Fatalf("pending approval affected by pruning: %+v err=%v", pending, err)
	}
	if kept, err := st.Approval(ctx, "a2", "s2", "ap-5"); err != nil || kept == nil {
		t.Fatalf("newest resolved approval lost: %+v err=%v", kept, err)
	}
	if evicted, err := st.Approval(ctx, "a2", "s2", "ap-1"); err != nil || evicted != nil {
		t.Fatalf("oldest resolved approval not pruned: %+v err=%v", evicted, err)
	}
}

func TestBootstrapSnapshotAtomicConsistencyAndStripsHandoffContext(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "bootstrap.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hugeHandoff := strings.Repeat("HandoffContextLine\n", 4096)
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a1", "kind": "codex", "name": "Codex", "status": "ready"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-active", "agent_id": "a1", "title": "Active", "status": "running",
		"handoff_context": hugeHandoff, "updated_at": "2026-12-01T01:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id": "s-arch", "agent_id": "a1", "title": "Archived", "status": "idle",
		"archived": true, "archived_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	ev, err := st.AppendEvent(ctx, Event{
		ID:        "ev-upsert",
		Type:      "session.upsert",
		AgentID:   "a1",
		SessionID: "s-active",
		Data:      map[string]any{"id": "s-active", "agent_id": "a1", "handoff_context": hugeHandoff},
	})
	if err != nil || ev == nil {
		t.Fatalf("AppendEvent session.upsert: ev=%+v err=%v", ev, err)
	}
	if _, hasBlob := ev.Data["handoff_context"]; hasBlob || ev.Data["has_handoff_context"] != true {
		t.Fatalf("session.upsert event must strip handoff_context and set has_handoff_context: %+v", ev.Data)
	}

	// Single-session GetSession MUST preserve handoff_context for internal handoff delivery / endpoint.
	full, err := st.GetSession(ctx, "a1", "s-active")
	if err != nil || full["handoff_context"] != hugeHandoff || full["has_handoff_context"] != true {
		t.Fatalf("GetSession lost handoff_context: len=%d has=%v err=%v", len(fmt.Sprint(full["handoff_context"])), full["has_handoff_context"], err)
	}

	// Hold an open write transaction that inserts a NEW session + event; BootstrapSnapshot
	// must NOT block on the writer and must return a consistent pre-commit snapshot.
	txStarted := make(chan struct{})
	releaseTx := make(chan struct{})
	txErrCh := make(chan error, 1)
	go func() {
		txErrCh <- st.WithTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (id,agent_id,title,status,history_state,ephemeral,control_state,handoff_context_consumed,updated_at,archived)
VALUES ('s-inflight','a1','InFlight','idle','local',0,'owned',0,'2026-12-01T02:00:00.000000',0)`); err != nil {
				return err
			}
			if _, err := insertEventTx(ctx, tx, Event{ID: "ev-inflight", Type: "fixture", Data: map[string]any{}}, st.eventRetention); err != nil {
				return err
			}
			close(txStarted)
			<-releaseTx
			return nil
		})
	}()
	<-txStarted

	snapCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	snap, err := st.BootstrapSnapshot(snapCtx, BootstrapSnapshotOptions{IncludeArchived: true})
	close(releaseTx)
	if txErr := <-txErrCh; txErr != nil {
		t.Fatalf("writer tx failed: %v", txErr)
	}
	if err != nil {
		t.Fatalf("BootstrapSnapshot blocked or failed during active writer tx: %v", err)
	}
	if snap.Cursor != ev.Cursor {
		t.Fatalf("snapshot cursor=%d want pre-commit %d", snap.Cursor, ev.Cursor)
	}
	if len(snap.Sessions) != 2 {
		t.Fatalf("snapshot saw uncommitted session: len=%d", len(snap.Sessions))
	}
	for _, s := range snap.Sessions {
		if _, hasBlob := s["handoff_context"]; hasBlob {
			t.Fatalf("BootstrapSnapshot leaked handoff_context blob on session %v", s["id"])
		}
		if s["id"] == "s-active" && s["has_handoff_context"] != true {
			t.Fatalf("expected has_handoff_context=true on s-active, got %+v", s)
		}
	}

	// IncludeArchived: false excludes archived sessions.
	activeOnly, err := st.BootstrapSnapshot(ctx, BootstrapSnapshotOptions{IncludeArchived: false})
	if err != nil || len(activeOnly.Sessions) != 2 { // s-active + s-inflight (now committed), excluding s-arch
		t.Fatalf("IncludeArchived=false got len=%d err=%v", len(activeOnly.Sessions), err)
	}
	for _, s := range activeOnly.Sessions {
		if s["id"] == "s-arch" {
			t.Fatalf("archived session leaked when IncludeArchived=false")
		}
	}

	// ListActiveSessionRefs returns only running/waiting_approval sessions.
	refs, err := st.ListActiveSessionRefs(ctx)
	if err != nil || len(refs) != 1 || refs[0].ID != "s-active" {
		t.Fatalf("ListActiveSessionRefs=%+v err=%v", refs, err)
	}
}

func BenchmarkSearchMessagesFTS5(b *testing.B) {
	ctx := context.Background()
	st, err := Open(filepath.Join(b.TempDir(), "bench.sqlite3"))
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()

	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "a1", "kind": "codex", "name": "Codex", "status": "ready"}); err != nil {
		b.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{"id": "s1", "agent_id": "a1", "title": "Bench", "status": "idle", "updated_at": "2026-12-01T00:00:00Z"}); err != nil {
		b.Fatal(err)
	}
	batch := make([]map[string]any, 0, 2000)
	for i := 0; i < 2000; i++ {
		text := fmt.Sprintf("常规对话日志条目编号 %d 包含一些普通的工程讨论内容", i)
		if i == 1500 {
			text = "排查关键目标：完成 alembic_fts5_needle 索引迁移验收 100%"
		}
		batch = append(batch, map[string]any{
			"id":         fmt.Sprintf("m-%04d", i),
			"agent_id":   "a1",
			"session_id": "s1",
			"role":       "assistant",
			"kind":       "message",
			"text":       text,
			"created_at": fmt.Sprintf("2026-12-01T00:%02d:%02dZ", (i/60)%60, i%60),
		})
	}
	if _, err := st.UpsertMessages(ctx, batch); err != nil {
		b.Fatal(err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := st.SearchMessages(ctx, "alembic_fts5_needle 100%", 20)
		if err != nil || len(hits) != 1 {
			b.Fatalf("SearchMessages hits=%d err=%v", len(hits), err)
		}
	}
}
