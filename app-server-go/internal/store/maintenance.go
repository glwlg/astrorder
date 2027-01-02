package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// DefaultMaxActiveToolTasksPerSession matches defaultListTasksMaxTerminal (120)
	// so live sessions never lose visible task history while preventing unbounded table bloat.
	DefaultMaxActiveToolTasksPerSession = 120
	// DefaultMaxArchivedToolTasksPerSession retains the most recent terminal tool tasks
	// on archived/orphan sessions while pruning tens of thousands of historical rows.
	DefaultMaxArchivedToolTasksPerSession = 20
	// DefaultMaxArchivedToolMessageBytes caps oversized raw tool stdout blobs stored on
	// archived sessions (never touching user/assistant dialogue or delegate_task entries).
	DefaultMaxArchivedToolMessageBytes = 16 * 1024

	compactTaskDeleteBatch = 5000
	compactMsgUpdateBatch  = 100
)

// CompactOptions configures safe storage retention and compaction for astrorder.sqlite3.
type CompactOptions struct {
	MaxActiveToolTasksPerSession   int
	MaxArchivedToolTasksPerSession int
	MaxArchivedToolMessageBytes    int
	Vacuum                         bool
}

// DefaultCompactOptions returns safe live-server defaults (no blocking VACUUM).
func DefaultCompactOptions() CompactOptions {
	return CompactOptions{
		MaxActiveToolTasksPerSession:   DefaultMaxActiveToolTasksPerSession,
		MaxArchivedToolTasksPerSession: DefaultMaxArchivedToolTasksPerSession,
		MaxArchivedToolMessageBytes:    DefaultMaxArchivedToolMessageBytes,
		Vacuum:                         false,
	}
}

// CompactResult summarizes storage maintenance work performed.
type CompactResult struct {
	PrunedTasks          int64 `json:"pruned_tasks"`
	PrunedEvents         int64 `json:"pruned_events"`
	PrunedApprovals      int64 `json:"pruned_approvals"`
	CompactedMessages    int64 `json:"compacted_messages"`
	ReclaimedMessageByte int64 `json:"reclaimed_message_bytes"`
	BeforeBytes          int64 `json:"before_bytes"`
	AfterBytes           int64 `json:"after_bytes"`
	Vacuumed             bool  `json:"vacuumed"`
	DurationMS           int64 `json:"duration_ms"`
}

// CompactStorage safely bounds historical terminal tool tasks and oversized archived tool outputs,
// updates SQLite query-planner statistics via PRAGMA optimize, and optionally runs VACUUM.
// It NEVER deletes user/assistant messages, thinking blocks, attachments, token metrics,
// todos, subagents, background tasks, delegate_task records, or any non-terminal tasks.
func (s *Store) CompactStorage(ctx context.Context, opts CompactOptions) (CompactResult, error) {
	start := time.Now()
	if opts.MaxActiveToolTasksPerSession <= 0 {
		opts.MaxActiveToolTasksPerSession = DefaultMaxActiveToolTasksPerSession
	}
	if opts.MaxArchivedToolTasksPerSession <= 0 {
		opts.MaxArchivedToolTasksPerSession = DefaultMaxArchivedToolTasksPerSession
	}
	if opts.MaxArchivedToolMessageBytes <= 0 {
		opts.MaxArchivedToolMessageBytes = DefaultMaxArchivedToolMessageBytes
	}

	var res CompactResult
	if info, err := os.Stat(s.path); err == nil {
		res.BeforeBytes = info.Size()
	}

	pruned, err := s.pruneExcessTerminalToolTasks(ctx, opts.MaxActiveToolTasksPerSession, opts.MaxArchivedToolTasksPerSession)
	if err != nil {
		return res, err
	}
	res.PrunedTasks = pruned

	compacted, reclaimed, err := s.compactOversizedArchivedToolMessages(ctx, opts.MaxArchivedToolMessageBytes)
	if err != nil {
		return res, err
	}
	res.CompactedMessages = compacted
	res.ReclaimedMessageByte = reclaimed

	prunedEvents, err := s.PruneEvents(ctx)
	if err != nil {
		return res, err
	}
	res.PrunedEvents = prunedEvents

	prunedApprovals, err := s.PruneResolvedApprovals(ctx, 200)
	if err != nil {
		return res, err
	}
	res.PrunedApprovals = prunedApprovals

	if _, err := s.db.ExecContext(ctx, "PRAGMA optimize"); err != nil {
		return res, fmt.Errorf("pragma optimize: %w", err)
	}

	if opts.Vacuum {
		if _, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return res, fmt.Errorf("wal checkpoint before vacuum: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, "VACUUM"); err != nil {
			return res, fmt.Errorf("vacuum: %w", err)
		}
		if _, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return res, fmt.Errorf("wal checkpoint after vacuum: %w", err)
		}
		var integrity string
		if err := s.db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&integrity); err != nil {
			return res, fmt.Errorf("integrity check: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(integrity), "ok") {
			return res, fmt.Errorf("integrity check failed: %s", integrity)
		}
		res.Vacuumed = true
	} else if res.PrunedTasks > 0 || res.CompactedMessages > 0 {
		_, _ = s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)")
	}

	if info, err := os.Stat(s.path); err == nil {
		res.AfterBytes = info.Size()
	}
	res.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

// PruneSessionTerminalToolTasks trims excess finished kind='tool' tasks for a single session
// (for example right after archiving), keeping delegate_task and non-tool tasks intact.
func (s *Store) PruneSessionTerminalToolTasks(ctx context.Context, agentID, sessionID string, keep int) (int64, error) {
	if agentID == "" || sessionID == "" {
		return 0, nil
	}
	if keep < 0 {
		keep = 0
	}
	var total int64
	for {
		var batchDeleted int64
		err := s.WithTx(ctx, func(tx *sql.Tx) error {
			res, err := tx.ExecContext(ctx, `
				DELETE FROM tasks WHERE row_id IN (
					SELECT row_id FROM (
						SELECT row_id,
						       ROW_NUMBER() OVER (ORDER BY updated_at DESC, row_id DESC) AS rn
						FROM tasks
						WHERE agent_id = ? AND session_id = ?
						  AND kind = 'tool'
						  AND status IN ('completed','failed','cancelled','canceled','done')
						  AND LOWER(COALESCE(title, '')) != 'delegate_task'
					)
					WHERE rn > ?
					LIMIT ?
				)`, agentID, sessionID, keep, compactTaskDeleteBatch)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			batchDeleted = n
			return nil
		})
		if err != nil {
			return total, fmt.Errorf("prune session tool tasks: %w", err)
		}
		total += batchDeleted
		if batchDeleted < compactTaskDeleteBatch {
			break
		}
	}
	return total, nil
}

func (s *Store) pruneExcessTerminalToolTasks(ctx context.Context, keepActive, keepArchived int) (int64, error) {
	// Identify candidate scopes whose terminal tool task count exceeds the retention threshold,
	// avoiding full-table window scans on databases that are already clean.
	type scopeLimit struct {
		agentID   string
		sessionID string
		keep      int
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.agent_id, t.session_id,
		       CASE WHEN s.id IS NULL OR s.archived != 0 THEN ? ELSE ? END AS keep_limit,
		       COUNT(*) AS cnt
		FROM tasks t
		LEFT JOIN sessions s ON t.agent_id = s.agent_id AND t.session_id = s.id
		WHERE t.kind = 'tool'
		  AND t.status IN ('completed','failed','cancelled','canceled','done')
		  AND LOWER(COALESCE(t.title, '')) != 'delegate_task'
		GROUP BY t.agent_id, t.session_id
		HAVING cnt > keep_limit`, keepArchived, keepActive)
	if err != nil {
		return 0, fmt.Errorf("scan task retention scopes: %w", err)
	}
	var scopes []scopeLimit
	for rows.Next() {
		var sc scopeLimit
		var cnt int64
		if scanErr := rows.Scan(&sc.agentID, &sc.sessionID, &sc.keep, &cnt); scanErr != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("scan task retention row: %w", scanErr)
		}
		scopes = append(scopes, sc)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	var totalDeleted int64
	for _, sc := range scopes {
		if ctx.Err() != nil {
			return totalDeleted, ctx.Err()
		}
		n, err := s.PruneSessionTerminalToolTasks(ctx, sc.agentID, sc.sessionID, sc.keep)
		if err != nil {
			return totalDeleted, err
		}
		totalDeleted += n
	}
	return totalDeleted, nil
}

func (s *Store) compactOversizedArchivedToolMessages(ctx context.Context, maxBytes int) (int64, int64, error) {
	var totalCompacted int64
	var totalReclaimed int64
	var lastRowID int64

	for {
		if ctx.Err() != nil {
			return totalCompacted, totalReclaimed, ctx.Err()
		}
		rows, err := s.db.QueryContext(ctx, `
			SELECT m.row_id, m.text
			FROM messages m
			JOIN sessions s ON m.agent_id = s.agent_id AND m.session_id = s.id
			WHERE m.row_id > ?
			  AND s.archived != 0
			  AND m.kind = 'tool'
			  AND COALESCE(m.tool, '') NOT LIKE '%delegate_task%'
			  AND LENGTH(CAST(m.text AS BLOB)) > ?
			ORDER BY m.row_id ASC
			LIMIT ?`, lastRowID, maxBytes, compactMsgUpdateBatch)
		if err != nil {
			return totalCompacted, totalReclaimed, fmt.Errorf("scan archived tool messages: %w", err)
		}
		type msgPatch struct {
			rowID      int64
			compacted  string
			savedBytes int64
		}
		var batch []msgPatch
		for rows.Next() {
			var rowID int64
			var text string
			if scanErr := rows.Scan(&rowID, &text); scanErr != nil {
				_ = rows.Close()
				return totalCompacted, totalReclaimed, fmt.Errorf("scan archived tool message: %w", scanErr)
			}
			lastRowID = rowID
			trimmed := compactArchivedToolOutput(text, maxBytes)
			if len(trimmed) < len(text) {
				batch = append(batch, msgPatch{
					rowID:      rowID,
					compacted:  trimmed,
					savedBytes: int64(len(text) - len(trimmed)),
				})
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return totalCompacted, totalReclaimed, err
		}
		_ = rows.Close()

		if len(batch) == 0 {
			break
		}

		err = s.WithTx(ctx, func(tx *sql.Tx) error {
			stmt, err := tx.PrepareContext(ctx, `UPDATE messages SET text = ? WHERE row_id = ?`)
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, p := range batch {
				if _, err := stmt.ExecContext(ctx, p.compacted, p.rowID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return totalCompacted, totalReclaimed, fmt.Errorf("compact archived tool messages: %w", err)
		}
		for _, p := range batch {
			totalCompacted++
			totalReclaimed += p.savedBytes
		}
		if len(batch) < compactMsgUpdateBatch {
			break
		}
	}
	return totalCompacted, totalReclaimed, nil
}

func compactArchivedToolOutput(text string, maxBytes int) string {
	origLen := len(text)
	if origLen <= maxBytes || maxBytes < 1024 {
		return text
	}
	notice := fmt.Sprintf("\n\n... [已归档工具输出已精简，原长度 %.1f KB] ...\n\n", float64(origLen)/1024.0)
	budget := maxBytes - len(notice)
	if budget < 512 {
		return text
	}
	tailBudget := min(2048, budget/5)
	headBudget := budget - tailBudget

	head := utf8SafePrefix(text, headBudget)
	tail := utf8SafeSuffix(text, tailBudget)
	out := head + notice + tail
	if len(out) >= origLen {
		return text
	}
	return out
}

func utf8SafePrefix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func utf8SafeSuffix(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
