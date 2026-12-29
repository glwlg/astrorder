package projection

import (
	"context"
	"database/sql"
	"time"

	"astrorder.dev/app-server/internal/store"
)

type activityTimeKey struct{}

// updateSessionStatusTx keeps status projection separate from the clock used
// for activity. WAL replay uses the original envelope time, never replay time.
// No-op idle/error transitions (neither entering nor leaving an active turn)
// preserve the session's existing conversation activity timestamp.
func updateSessionStatusTx(ctx context.Context, tx *sql.Tx, agentID, sessionID, status string) error {
	var currentStatus string
	var current any
	if err := tx.QueryRowContext(ctx, "SELECT status, updated_at FROM sessions WHERE agent_id=? AND id=?", agentID, sessionID).Scan(&currentStatus, &current); err != nil {
		if err == sql.ErrNoRows {
			return nil
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE sessions SET status=? WHERE agent_id=? AND id=?", status, agentID, sessionID); err != nil {
		return err
	}
	activeBefore := currentStatus == "running" || currentStatus == "waiting_approval"
	activeAfter := status == "running" || status == "waiting_approval"
	if !activeBefore && !activeAfter {
		return nil
	}
	at, bound := ctx.Value(activityTimeKey{}).(time.Time)
	if !bound {
		at = time.Now().UTC()
	}
	if at.IsZero() {
		return nil
	}
	previous, err := store.ParseTime(current)
	if err == nil && !at.After(previous) {
		return nil
	}
	_, err = tx.ExecContext(ctx, "UPDATE sessions SET updated_at=? WHERE agent_id=? AND id=?", at.UTC().Format("2006-01-02 15:04:05.000000"), agentID, sessionID)
	return err
}
