package journal

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJournalWALNormalBusyTimeoutAndIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "perf.db")
	s, err := OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || strings.ToLower(mode) != "wal" {
		t.Fatalf("journal_mode=%q err=%v, want wal", mode, err)
	}
	var syncMode int
	if err := s.db.QueryRow(`PRAGMA synchronous`).Scan(&syncMode); err != nil || syncMode != 1 {
		t.Fatalf("synchronous=%d err=%v, want 1 (NORMAL)", syncMode, err)
	}
	var busyTimeout int
	if err := s.db.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil || busyTimeout < 5000 {
		t.Fatalf("busy_timeout=%d err=%v, want >= 5000", busyTimeout, err)
	}
	if s.readDB == nil || s.readDB == s.db {
		t.Fatal("expected dedicated readDB connection pool for file-backed journal")
	}

	// Verify stream_watermarks query uses ix_stream_watermarks_bytes index instead of full table scan.
	plan := explainQueryPlan(t, s.db, `SELECT daemon_id,session_id,bytes FROM stream_watermarks WHERE bytes>?`, 1024)
	if !strings.Contains(plan, "ix_stream_watermarks_bytes") || strings.Contains(plan, "SCAN stream_watermarks") {
		t.Fatalf("expected index scan on ix_stream_watermarks_bytes, got:\n%s", plan)
	}

	// Verify PendingOperations uses ix_operations_pending partial index.
	pendingPlan := explainQueryPlan(t, s.reader(), `SELECT COUNT(*) FROM operations WHERE response IS NULL`)
	if !strings.Contains(pendingPlan, "ix_operations_pending") {
		t.Fatalf("expected partial index scan on ix_operations_pending, got:\n%s", pendingPlan)
	}
}

func explainQueryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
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

func TestOperationsRetentionPrunesAgeAndCountPreservingPending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ops-retention.db")
	s, err := OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Seed 1 pending operation (must NEVER be pruned) and 6 completed operations.
	if fresh, _, err := s.ReserveOperation("scope", "pending-op", "d-pending"); err != nil || !fresh {
		t.Fatalf("reserve pending: fresh=%v err=%v", fresh, err)
	}
	for i := 1; i <= 6; i++ {
		id := fmt.Sprintf("op-%d", i)
		if fresh, _, err := s.ReserveOperation("scope", id, "d-"+id); err != nil || !fresh {
			t.Fatalf("reserve %s: fresh=%v err=%v", id, fresh, err)
		}
		if err := s.CompleteOperation("scope", id, []byte(`{"ok":true}`)); err != nil {
			t.Fatalf("complete %s: %v", id, err)
		}
	}

	// Age-expire op-1 and op-2 by backdating completed_at.
	oldStamp := float64(time.Now().Add(-10*24*time.Hour).UnixMicro()) / 1e6
	if _, err := s.db.Exec(`UPDATE operations SET completed_at=? WHERE id IN ('op-1','op-2')`, oldStamp); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.PruneOperations(time.Now())
	if err != nil || deleted != 2 {
		t.Fatalf("age prune deleted=%d err=%v, want 2", deleted, err)
	}
	for _, gone := range []string{"op-1", "op-2"} {
		if exists, _, err := s.ReadOperation("scope", gone); err != nil || exists {
			t.Fatalf("expired %s still exists: exists=%v err=%v", gone, exists, err)
		}
	}

	// Count-cap to 2 completed operations -> keeps op-5 and op-6, evicts op-3 and op-4, keeps pending-op.
	if err := s.SetOperationRetention(OperationRetention{MaxAge: 7 * 24 * time.Hour, MaxCount: 2}); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"op-3", "op-4"} {
		if exists, _, err := s.ReadOperation("scope", gone); err != nil || exists {
			t.Fatalf("excess %s still exists: exists=%v err=%v", gone, exists, err)
		}
	}
	for _, kept := range []string{"op-5", "op-6"} {
		if exists, resp, err := s.ReadOperation("scope", kept); err != nil || !exists || string(resp) != `{"ok":true}` {
			t.Fatalf("recent %s lost: exists=%v resp=%q err=%v", kept, exists, string(resp), err)
		}
	}
	// Pending operation MUST still exist and PendingOperations() == 1.
	if exists, resp, err := s.ReadOperation("scope", "pending-op"); err != nil || !exists || len(resp) != 0 {
		t.Fatalf("pending operation was pruned or corrupted: exists=%v resp=%q err=%v", exists, string(resp), err)
	}
	if pending, err := s.PendingOperations(); err != nil || pending != 1 {
		t.Fatalf("PendingOperations=%d err=%v, want 1", pending, err)
	}
}

func TestLegacyOperationsMigrationAddsTimestampColumns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-ops.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(`
		CREATE TABLE frames (daemon_id TEXT NOT NULL, session_id TEXT NOT NULL, seq_id INTEGER NOT NULL, event TEXT NOT NULL, payload TEXT NOT NULL, status TEXT NOT NULL, timestamp REAL NOT NULL DEFAULT 0, PRIMARY KEY (daemon_id,session_id,seq_id));
		CREATE TABLE catalog (daemon_id TEXT NOT NULL,session_id TEXT NOT NULL,status TEXT NOT NULL,retired INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(daemon_id,session_id));
		CREATE TABLE operations (scope TEXT NOT NULL,id TEXT NOT NULL,digest TEXT NOT NULL,response BLOB,PRIMARY KEY(scope,id));
		INSERT INTO operations(scope,id,digest,response) VALUES ('s','done','d',X'7b7d'),('s','pend','d2',NULL);
	`)
	if err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	s, err := OpenChecked(path)
	if err != nil {
		t.Fatalf("open legacy journal: %v", err)
	}
	defer s.Close()

	if exists, resp, err := s.ReadOperation("s", "done"); err != nil || !exists || string(resp) != "{}" {
		t.Fatalf("migrated done op=%v %q err=%v", exists, string(resp), err)
	}
	if pending, err := s.PendingOperations(); err != nil || pending != 1 {
		t.Fatalf("migrated pending=%d err=%v", pending, err)
	}
}

func TestPageEvictedBoundaryThroughEqualsMinSeqMinusOne(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "evicted-page.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetRetention(Retention{TotalBytes: 2048, SessionBytes: 600, MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err := s.AppendChecked("d", "s", "text", map[string]any{"text": strings.Repeat("x", 200)}, "running"); err != nil {
			t.Fatal(err)
		}
	}
	// Find MinSeq and max (Through).
	head, err := s.Page("d", "s", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if head.MinSeq <= 1 || head.MinSeq > head.Through {
		t.Fatalf("expected retention to evict early frames while keeping tail: %+v", head)
	}
	// Edge case: after == MinSeq-1 and through == after < max.
	// seq_id=through was already evicted, so Page must NOT return sql.ErrNoRows.
	boundary := head.MinSeq - 1
	p, err := s.Page("d", "s", boundary, boundary, 10)
	if err != nil {
		t.Fatalf("Page at evicted boundary failed: %v", err)
	}
	if len(p.Frames) != 0 || p.Next != boundary || p.Through != boundary || p.MinSeq != head.MinSeq {
		t.Fatalf("unexpected page at evicted boundary: %+v", p)
	}
	if p.Status == "" {
		t.Fatalf("expected fallback status from catalog, got empty status: %+v", p)
	}
}

func TestAppendBatchSnapshotIsolationAndNumericPreservation(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "snapshot.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	nested := map[string]any{"count": int64(9007199254740993), "items": []any{1, "orig"}}
	input := map[string]any{"nested": nested, "flag": true}
	frames, err := s.AppendBatch([]Frame{{
		Timestamp: 123.45,
		DaemonID:  "d",
		SessionID: "s",
		Event:     "msg",
		Payload:   input,
		Status:    "running",
	}})
	if err != nil || len(frames) != 1 {
		t.Fatalf("AppendBatch=%v len=%d", err, len(frames))
	}
	// Mutate caller input after commit; returned snapshot must remain untouched.
	nested["count"] = int64(0)
	nested["items"].([]any)[1] = "mutated"
	input["flag"] = false

	gotNested := frames[0].Payload["nested"].(map[string]any)
	if gotNested["count"] != json.Number("9007199254740993") {
		t.Fatalf("count=%#v (%T), want json.Number(9007199254740993)", gotNested["count"], gotNested["count"])
	}
	if gotNested["items"].([]any)[1] != "orig" || frames[0].Payload["flag"] != true {
		t.Fatalf("caller mutation leaked into committed frame snapshot: %#v", frames[0].Payload)
	}
}

func TestJournalConcurrentReadWriteAndOperationsRace(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "race.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetOperationRetention(OperationRetention{MaxAge: time.Hour, MaxCount: 20}); err != nil {
		t.Fatal(err)
	}

	const writers = 4
	const readers = 4
	const opsPerWriter = 15

	var wg sync.WaitGroup
	errCh := make(chan error, 64)

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-%d", w)
			for i := 0; i < opsPerWriter; i++ {
				if _, err := s.AppendBatch([]Frame{
					{
						Timestamp: float64(time.Now().UnixMicro()) / 1e6,
						DaemonID:  "d",
						SessionID: sid,
						Event:     "delta",
						Payload:   map[string]any{"n": i, "text": "hello"},
						Status:    "running",
					},
				}); err != nil {
					errCh <- fmt.Errorf("append w=%d i=%d: %w", w, i, err)
					return
				}
				opID := fmt.Sprintf("w%d-op%d", w, i)
				if fresh, _, err := s.ReserveOperation("send", opID, "dig"); err != nil || !fresh {
					errCh <- fmt.Errorf("reserve %s: fresh=%v err=%w", opID, fresh, err)
					return
				}
				if err := s.CompleteOperation("send", opID, []byte(`{"ok":1}`)); err != nil {
					errCh <- fmt.Errorf("complete %s: %w", opID, err)
					return
				}
			}
		}(w)
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-%d", r%writers)
			for i := 0; i < opsPerWriter*2; i++ {
				if _, err := s.Page("d", sid, 0, 0, 50); err != nil {
					errCh <- fmt.Errorf("page r=%d: %w", r, err)
					return
				}
				if _, err := s.Replay("d", sid, 0); err != nil {
					errCh <- fmt.Errorf("replay r=%d: %w", r, err)
					return
				}
				if _, err := s.Latest("d"); err != nil {
					errCh <- fmt.Errorf("latest r=%d: %w", r, err)
					return
				}
				if _, err := s.PendingOperations(); err != nil {
					errCh <- fmt.Errorf("pending r=%d: %w", r, err)
					return
				}
			}
		}(r)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	if _, err := s.PruneOperations(time.Now()); err != nil {
		t.Fatal(err)
	}
	var completedCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM operations WHERE response IS NOT NULL`).Scan(&completedCount); err != nil {
		t.Fatal(err)
	}
	if completedCount > 20 {
		t.Fatalf("completed operations exceeded MaxCount=20: got %d", completedCount)
	}
}
