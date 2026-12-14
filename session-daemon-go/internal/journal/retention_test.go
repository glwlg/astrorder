package journal

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRetentionReopenPrunesExpiredFrames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retention.db")
	s, err := OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendChecked("d", "s", "text", map[string]any{}, "idle"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE frame_retention SET received=0`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.Page("d", "s", 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Frames) != 0 || p.MinSeq != 2 || p.Through != 1 {
		t.Fatalf("expired data survived reopen: %+v", p)
	}
	next, err := s.AppendChecked("d", "s", "text", map[string]any{}, "idle")
	if err != nil || next.SeqID != 2 {
		t.Fatalf("reused sequence: %+v %v", next, err)
	}
}

func TestRetentionGlobalBudgetKeepsSessionSuffixes(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "retention.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.SetRetention(Retention{TotalBytes: 1200, SessionBytes: 900, MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		for _, id := range []string{"a", "b", "c"} {
			if _, err = s.AppendChecked("d", id, "text", map[string]any{"text": strings.Repeat("x", 200)}, "idle"); err != nil {
				t.Fatal(err)
			}
		}
	}
	var used, actual int64
	if err = s.db.QueryRow(`SELECT bytes FROM retention_usage`).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT COALESCE(SUM(bytes),0) FROM frame_retention`).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if used != actual || used > 1200 {
		t.Fatalf("budget/accounting: %d %d", used, actual)
	}
	for _, id := range []string{"a", "b", "c"} {
		frames, err := s.Replay("d", id, 0)
		if err != nil {
			t.Fatal(err)
		}
		for i, f := range frames {
			if f.SeqID != int64(10-len(frames)+i+1) {
				t.Fatalf("noncontiguous tail: %+v", frames)
			}
		}
	}
}

func TestRetentionExpiresPayloadWithoutResettingSequence(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "retention.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// Configure tiny limits to exercise production pruning without large fixtures.
	if err = s.SetRetention(Retention{TotalBytes: 2048, SessionBytes: 600, MaxAge: time.Hour}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if _, err = s.AppendChecked("d", "s", "text", map[string]any{"text": strings.Repeat("x", 200)}, "idle"); err != nil {
			t.Fatal(err)
		}
	}
	page, err := s.Page("d", "s", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if page.MinSeq <= 1 || page.Through != 6 || len(page.Frames) > 2 {
		t.Fatalf("retention not enforced: %+v", page)
	}
	if err = s.Prune(time.Now().Add(2 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	page, err = s.Page("d", "s", 0, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Frames) != 0 || page.Through != 6 || page.MinSeq != 7 {
		t.Fatalf("expired cursor metadata lost: %+v", page)
	}
	next, err := s.AppendChecked("d", "s", "text", map[string]any{}, "idle")
	if err != nil || next.SeqID != 7 {
		t.Fatalf("sequence reused: %+v %v", next, err)
	}
}

func TestRetentionGlobalEvictionUsesCoveringIndexAndPreservesLargeNumbers(t *testing.T) {
	s, err := OpenChecked(filepath.Join(t.TempDir(), "retention-plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// Verify global eviction query uses covering index without temp B-tree sort.
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT frame_rowid,bytes FROM frame_retention ORDER BY received ASC,frame_rowid ASC`)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	rows.Close()
	if !strings.Contains(plan.String(), "frame_retention_age_id") || strings.Contains(plan.String(), "USE TEMP B-TREE") {
		t.Fatalf("expected covering index scan on frame_retention_age_id, got:\n%s", plan.String())
	}

	// Verify json/v2 payload codec preserves 64-bit integer identifiers losslessly.
	frame, err := s.AppendChecked("d", "s", "text", map[string]any{"big_id": int64(9007199254740993)}, "idle")
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := s.Replay("d", "s", 0)
	if err != nil || len(replayed) != 1 {
		t.Fatalf("replay failed: %v len=%d", err, len(replayed))
	}
	if got := frame.Payload["big_id"]; got == nil || strings.TrimSpace(got.(interface{ String() string }).String()) != "9007199254740993" {
		t.Fatalf("append payload lost precision: %#v", got)
	}
	if got := replayed[0].Payload["big_id"]; got == nil || strings.TrimSpace(got.(interface{ String() string }).String()) != "9007199254740993" {
		t.Fatalf("replayed payload lost precision: %#v", got)
	}
}

func TestRetentionDefaultBudgetAndIncrementalVacuum(t *testing.T) {
	path := filepath.Join(t.TempDir(), "defaults.db")
	s, err := OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var total, perSession, autoVacuum int64
	if err := s.db.QueryRow(`SELECT total_bytes, session_bytes FROM retention_settings WHERE id=1`).Scan(&total, &perSession); err != nil {
		t.Fatal(err)
	}
	if total != defaultRetentionTotalBytes || perSession != defaultRetentionSessionBytes {
		t.Fatalf("unexpected default retention: total=%d session=%d want total=%d session=%d", total, perSession, defaultRetentionTotalBytes, defaultRetentionSessionBytes)
	}
	if err := s.db.QueryRow(`PRAGMA auto_vacuum`).Scan(&autoVacuum); err != nil {
		t.Fatal(err)
	}
	if autoVacuum != 2 {
		t.Fatalf("expected PRAGMA auto_vacuum=2 (INCREMENTAL), got %d", autoVacuum)
	}

	// Simulate an existing DB with the legacy 256MB default and verify reopen migrates it to 96MB.
	if _, err := s.db.Exec(`UPDATE retention_settings SET total_bytes=268435456, session_bytes=16777216, max_age=604800 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	s2, err := OpenChecked(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if err := s2.db.QueryRow(`SELECT total_bytes, session_bytes FROM retention_settings WHERE id=1`).Scan(&total, &perSession); err != nil {
		t.Fatal(err)
	}
	if total != defaultRetentionTotalBytes || perSession != defaultRetentionSessionBytes {
		t.Fatalf("legacy default was not migrated: total=%d session=%d", total, perSession)
	}
}
