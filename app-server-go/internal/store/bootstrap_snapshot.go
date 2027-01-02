package store

import (
	"context"
	"database/sql"
)

// BootstrapSnapshotOptions controls optional payload filtering for BootstrapSnapshot.
type BootstrapSnapshotOptions struct {
	IncludeArchived bool
}

// BootstrapSnapshotData contains all bootstrap collections captured atomically
// within a single read-only SQLite WAL transaction at Cursor.
type BootstrapSnapshotData struct {
	Cursor              int64
	DisabledConnections []string
	Agents              []map[string]any
	Projects            []map[string]any
	Sessions            []map[string]any
	Approvals           []map[string]any
	Commands            []map[string]any
	ReadMarkersPref     Preference
}

// BootstrapSnapshot reads agents, projects, slim sessions (omitting handoff_context
// blobs), pending approvals, active/queued commands, disabled connections, read markers,
// and the authoritative event cursor inside one consistent read-only WAL snapshot.
func (s *Store) BootstrapSnapshot(ctx context.Context, opts BootstrapSnapshotOptions) (*BootstrapSnapshotData, error) {
	snap := &BootstrapSnapshotData{
		DisabledConnections: []string{},
		Agents:              []map[string]any{},
		Projects:            []map[string]any{},
		Sessions:            []map[string]any{},
		Approvals:           []map[string]any{},
		Commands:            []map[string]any{},
	}
	err := s.WithReadTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, "SELECT coalesce(max(cursor),0) FROM events").Scan(&snap.Cursor); err != nil {
			return err
		}

		disabledRows, err := tx.QueryContext(ctx, "SELECT id FROM agent_connection_choices WHERE enabled=0 ORDER BY id")
		if err != nil {
			return err
		}
		for disabledRows.Next() {
			var id string
			if scanErr := disabledRows.Scan(&id); scanErr != nil {
				_ = disabledRows.Close()
				return scanErr
			}
			snap.DisabledConnections = append(snap.DisabledConnections, id)
		}
		if err := disabledRows.Err(); err != nil {
			_ = disabledRows.Close()
			return err
		}
		_ = disabledRows.Close()

		agents, err := listCurrentAgentsQuery(ctx, tx)
		if err != nil {
			return err
		}
		snap.Agents = agents

		projectRows, err := queryRows(ctx, tx, "SELECT * FROM projects ORDER BY updated_at DESC,id")
		if err != nil {
			return err
		}
		projects, err := wireRows(projectRows, projectWire)
		if err != nil {
			return err
		}
		snap.Projects = projects

		sessions, err := listSessionsQuery(ctx, tx, "", opts.IncludeArchived)
		if err != nil {
			return err
		}
		snap.Sessions = sessions

		approvals, err := pendingApprovalsQuery(ctx, tx)
		if err != nil {
			return err
		}
		snap.Approvals = approvals

		commands, err := queueCommandsQuery(ctx, tx)
		if err != nil {
			return err
		}
		snap.Commands = commands

		markerRows, err := queryRows(ctx, tx, `SELECT "key",value FROM workspace_preferences WHERE "key"=?`, "session_read_markers")
		if err != nil {
			return err
		}
		if len(markerRows) > 0 {
			snap.ReadMarkersPref = Preference{Value: markerRows[0]["value"], Exists: true}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}
