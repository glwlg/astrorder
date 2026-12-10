package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SessionSchedule persists one scheduled prompt attached to a session.
type SessionSchedule struct {
	ID                  string `json:"id"`
	AgentID             string `json:"agent_id"`
	SessionID           string `json:"session_id"`
	Name                string `json:"name"`
	Prompt              string `json:"prompt"`
	Enabled             bool   `json:"enabled"`
	ScheduleKind        string `json:"schedule_kind"`
	CronExpr            string `json:"cron_expr"`
	IntervalMinutes     int    `json:"interval_minutes"`
	DailyTime           string `json:"daily_time"`
	WeekdayMask         int    `json:"weekday_mask"`
	RunAt               string `json:"run_at,omitempty"`
	Timezone            string `json:"timezone"`
	WhenBusy            string `json:"when_busy"`
	MisfirePolicy       string `json:"misfire_policy"`
	MisfireGraceSec     int    `json:"misfire_grace_sec"`
	NextRunAt           string `json:"next_run_at,omitempty"`
	LastRunAt           string `json:"last_run_at,omitempty"`
	LastStatus          string `json:"last_status"`
	LastError           string `json:"last_error"`
	LastCommandID       string `json:"last_command_id"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	PauseReason         string `json:"pause_reason"`
	PatrolMode          bool   `json:"patrol_mode"`
	AlertKeywords       string `json:"alert_keywords"`
	LastPatrolStatus    string `json:"last_patrol_status"`
	LastPatrolSummary   string `json:"last_patrol_summary"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

func nullableDBTime(raw string) (any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	return databaseTime(trimmed)
}

func wireOptionalTime(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	if text, ok := raw.(string); ok && strings.TrimSpace(text) == "" {
		return "", nil
	}
	return wireTime(raw)
}

func decodeSessionScheduleRow(row map[string]any) (SessionSchedule, error) {
	enabled, err := boolValue(row["enabled"], true)
	if err != nil {
		return SessionSchedule{}, err
	}
	intervalMin, err := integer(row["interval_minutes"], 0)
	if err != nil {
		return SessionSchedule{}, err
	}
	weekdayMask, err := integer(row["weekday_mask"], 0)
	if err != nil {
		return SessionSchedule{}, err
	}
	misfireGrace, err := integer(row["misfire_grace_sec"], 900)
	if err != nil {
		return SessionSchedule{}, err
	}
	failures, err := integer(row["consecutive_failures"], 0)
	if err != nil {
		return SessionSchedule{}, err
	}
	patrolMode, err := boolValue(row["patrol_mode"], false)
	if err != nil {
		return SessionSchedule{}, err
	}
	runAt, err := wireOptionalTime(row["run_at"])
	if err != nil {
		return SessionSchedule{}, err
	}
	nextRunAt, err := wireOptionalTime(row["next_run_at"])
	if err != nil {
		return SessionSchedule{}, err
	}
	lastRunAt, err := wireOptionalTime(row["last_run_at"])
	if err != nil {
		return SessionSchedule{}, err
	}
	createdAt, err := wireTime(row["created_at"])
	if err != nil {
		return SessionSchedule{}, err
	}
	updatedAt, err := wireTime(row["updated_at"])
	if err != nil {
		return SessionSchedule{}, err
	}
	asStr := func(key string) string {
		v, ok := row[key]
		if !ok || v == nil {
			return ""
		}
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return SessionSchedule{
		ID:                  asStr("id"),
		AgentID:             asStr("agent_id"),
		SessionID:           asStr("session_id"),
		Name:                asStr("name"),
		Prompt:              asStr("prompt"),
		Enabled:             enabled,
		ScheduleKind:        asStr("schedule_kind"),
		CronExpr:            asStr("cron_expr"),
		IntervalMinutes:     int(intervalMin),
		DailyTime:           asStr("daily_time"),
		WeekdayMask:         int(weekdayMask),
		RunAt:               runAt,
		Timezone:            asStr("timezone"),
		WhenBusy:            asStr("when_busy"),
		MisfirePolicy:       asStr("misfire_policy"),
		MisfireGraceSec:     int(misfireGrace),
		NextRunAt:           nextRunAt,
		LastRunAt:           lastRunAt,
		LastStatus:          asStr("last_status"),
		LastError:           asStr("last_error"),
		LastCommandID:       asStr("last_command_id"),
		ConsecutiveFailures: int(failures),
		PauseReason:         asStr("pause_reason"),
		PatrolMode:          patrolMode,
		AlertKeywords:       asStr("alert_keywords"),
		LastPatrolStatus:    asStr("last_patrol_status"),
		LastPatrolSummary:   asStr("last_patrol_summary"),
		CreatedAt:           createdAt,
		UpdatedAt:           updatedAt,
	}, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// CreateSessionSchedule persists a new session schedule and returns the stored wire record.
func (s *Store) CreateSessionSchedule(ctx context.Context, item SessionSchedule) (SessionSchedule, error) {
	if strings.TrimSpace(item.ID) == "" {
		id, err := randomID("sched-", 16)
		if err != nil {
			return SessionSchedule{}, err
		}
		item.ID = id
	}
	runAtDB, err := nullableDBTime(item.RunAt)
	if err != nil {
		return SessionSchedule{}, err
	}
	nextRunAtDB, err := nullableDBTime(item.NextRunAt)
	if err != nil {
		return SessionSchedule{}, err
	}
	lastRunAtDB, err := nullableDBTime(item.LastRunAt)
	if err != nil {
		return SessionSchedule{}, err
	}
	now := nowDatabaseTime()
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx, `INSERT INTO session_schedules (
	id, agent_id, session_id, name, prompt, enabled, schedule_kind, cron_expr,
	interval_minutes, daily_time, weekday_mask, run_at, timezone,
	when_busy, misfire_policy, misfire_grace_sec,
	next_run_at, last_run_at, last_status, last_error, last_command_id,
	consecutive_failures, pause_reason,
	patrol_mode, alert_keywords, last_patrol_status, last_patrol_summary,
	created_at, updated_at
) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			item.ID, item.AgentID, item.SessionID, item.Name, item.Prompt,
			item.Enabled, item.ScheduleKind, item.CronExpr,
			item.IntervalMinutes, item.DailyTime, item.WeekdayMask, runAtDB, item.Timezone,
			item.WhenBusy, item.MisfirePolicy, item.MisfireGraceSec,
			nextRunAtDB, lastRunAtDB, item.LastStatus, item.LastError, item.LastCommandID,
			item.ConsecutiveFailures, item.PauseReason,
			boolToInt(item.PatrolMode), item.AlertKeywords, item.LastPatrolStatus, item.LastPatrolSummary,
			now, now,
		)
		return execErr
	})
	if err != nil {
		return SessionSchedule{}, err
	}
	stored, err := s.GetSessionSchedule(ctx, item.ID)
	if err != nil {
		return SessionSchedule{}, err
	}
	if stored == nil {
		return SessionSchedule{}, errors.New("created session schedule not found")
	}
	return *stored, nil
}

// GetSessionSchedule fetches one session schedule by ID, returning nil when absent.
func (s *Store) GetSessionSchedule(ctx context.Context, id string) (*SessionSchedule, error) {
	rows, err := s.QueryRows(ctx, `SELECT * FROM session_schedules WHERE id=?`, id)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	decoded, err := decodeSessionScheduleRow(rows[0])
	if err != nil {
		return nil, err
	}
	return &decoded, nil
}

// ListSessionSchedules returns schedules for one session, or all schedules when agentID and sessionID are empty.
func (s *Store) ListSessionSchedules(ctx context.Context, agentID, sessionID string) ([]SessionSchedule, error) {
	var (
		rows []map[string]any
		err  error
	)
	if strings.TrimSpace(agentID) != "" && strings.TrimSpace(sessionID) != "" {
		rows, err = s.QueryRows(ctx, `SELECT * FROM session_schedules WHERE agent_id=? AND session_id=? ORDER BY created_at DESC, id ASC`, agentID, sessionID)
	} else {
		rows, err = s.QueryRows(ctx, `SELECT * FROM session_schedules ORDER BY enabled DESC, COALESCE(next_run_at, '9999-12-31 23:59:59.000000') ASC, created_at DESC`)
	}
	if err != nil {
		return nil, err
	}
	items := make([]SessionSchedule, 0, len(rows))
	for _, row := range rows {
		decoded, err := decodeSessionScheduleRow(row)
		if err != nil {
			return nil, err
		}
		items = append(items, decoded)
	}
	return items, nil
}

// ListDueSessionSchedules returns enabled schedules whose next_run_at <= nowUTC
// and whose owning session is not archived.
func (s *Store) ListDueSessionSchedules(ctx context.Context, nowUTC time.Time) ([]SessionSchedule, error) {
	cutoff, err := databaseTime(nowUTC.UTC())
	if err != nil {
		return nil, err
	}
	rows, err := s.QueryRows(ctx, `SELECT sc.* FROM session_schedules sc
LEFT JOIN sessions s ON s.agent_id = sc.agent_id AND s.id = sc.session_id
WHERE sc.enabled=1
  AND sc.next_run_at IS NOT NULL AND sc.next_run_at != ''
  AND sc.next_run_at <= ?
  AND COALESCE(s.archived, 0) = 0
ORDER BY sc.next_run_at ASC, sc.id ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	items := make([]SessionSchedule, 0, len(rows))
	for _, row := range rows {
		decoded, err := decodeSessionScheduleRow(row)
		if err != nil {
			return nil, err
		}
		items = append(items, decoded)
	}
	return items, nil
}

// ListPendingPatrolSchedules returns patrol-mode schedules whose latest dispatched run has not yet been classified.
func (s *Store) ListPendingPatrolSchedules(ctx context.Context) ([]SessionSchedule, error) {
	rows, err := s.QueryRows(ctx, `SELECT * FROM session_schedules
WHERE patrol_mode=1 AND last_command_id != '' AND last_patrol_status = '' AND last_status IN ('sent', 'queued')
ORDER BY last_run_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	items := make([]SessionSchedule, 0, len(rows))
	for _, row := range rows {
		decoded, err := decodeSessionScheduleRow(row)
		if err != nil {
			return nil, err
		}
		items = append(items, decoded)
	}
	return items, nil
}

// UpdateSessionSchedulePatrolResult updates only the latest patrol classification status and summary.
func (s *Store) UpdateSessionSchedulePatrolResult(ctx context.Context, id, status, summary string) (*SessionSchedule, error) {
	now := nowDatabaseTime()
	var affected int64
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `UPDATE session_schedules SET
	last_patrol_status=?, last_patrol_summary=?, updated_at=?
WHERE id=?`, status, summary, now, id)
		if execErr != nil {
			return execErr
		}
		affected, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	return s.GetSessionSchedule(ctx, id)
}

// UpdateSessionSchedule replaces mutable fields of an existing schedule by ID.
func (s *Store) UpdateSessionSchedule(ctx context.Context, item SessionSchedule) (*SessionSchedule, error) {
	runAtDB, err := nullableDBTime(item.RunAt)
	if err != nil {
		return nil, err
	}
	nextRunAtDB, err := nullableDBTime(item.NextRunAt)
	if err != nil {
		return nil, err
	}
	lastRunAtDB, err := nullableDBTime(item.LastRunAt)
	if err != nil {
		return nil, err
	}
	now := nowDatabaseTime()
	var affected int64
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `UPDATE session_schedules SET
	name=?, prompt=?, enabled=?, schedule_kind=?, cron_expr=?,
	interval_minutes=?, daily_time=?, weekday_mask=?, run_at=?, timezone=?,
	when_busy=?, misfire_policy=?, misfire_grace_sec=?,
	next_run_at=?, last_run_at=?, last_status=?, last_error=?, last_command_id=?,
	consecutive_failures=?, pause_reason=?,
	patrol_mode=?, alert_keywords=?, last_patrol_status=?, last_patrol_summary=?,
	updated_at=?
WHERE id=?`,
			item.Name, item.Prompt, item.Enabled, item.ScheduleKind, item.CronExpr,
			item.IntervalMinutes, item.DailyTime, item.WeekdayMask, runAtDB, item.Timezone,
			item.WhenBusy, item.MisfirePolicy, item.MisfireGraceSec,
			nextRunAtDB, lastRunAtDB, item.LastStatus, item.LastError, item.LastCommandID,
			item.ConsecutiveFailures, item.PauseReason,
			boolToInt(item.PatrolMode), item.AlertKeywords, item.LastPatrolStatus, item.LastPatrolSummary,
			now, item.ID,
		)
		if execErr != nil {
			return execErr
		}
		affected, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, nil
	}
	return s.GetSessionSchedule(ctx, item.ID)
}

// DeleteSessionSchedule removes one schedule by ID.
func (s *Store) DeleteSessionSchedule(ctx context.Context, id string) (bool, error) {
	var affected int64
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		res, execErr := tx.ExecContext(ctx, `DELETE FROM session_schedules WHERE id=?`, id)
		if execErr != nil {
			return execErr
		}
		affected, _ = res.RowsAffected()
		return nil
	})
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// MigrateSessionSchedules atomically moves schedules from (fromAgentID, fromSessionID)
// to (toAgentID, toSessionID), skipping any source schedule whose normalized name already
// exists on the destination session.
func (s *Store) MigrateSessionSchedules(ctx context.Context, fromAgentID, fromSessionID, toAgentID, toSessionID string) ([]SessionSchedule, error) {
	fromAgentID = strings.TrimSpace(fromAgentID)
	fromSessionID = strings.TrimSpace(fromSessionID)
	toAgentID = strings.TrimSpace(toAgentID)
	toSessionID = strings.TrimSpace(toSessionID)
	if s == nil || fromAgentID == "" || fromSessionID == "" || toAgentID == "" || toSessionID == "" ||
		(fromAgentID == toAgentID && fromSessionID == toSessionID) {
		return []SessionSchedule{}, nil
	}

	migrated := make([]SessionSchedule, 0)
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		srcRows, err := queryRows(ctx, tx, `SELECT * FROM session_schedules WHERE agent_id=? AND session_id=? ORDER BY created_at ASC, id ASC`, fromAgentID, fromSessionID)
		if err != nil {
			return err
		}
		if len(srcRows) == 0 {
			return nil
		}
		dstRows, err := queryRows(ctx, tx, `SELECT name FROM session_schedules WHERE agent_id=? AND session_id=?`, toAgentID, toSessionID)
		if err != nil {
			return err
		}
		destNames := make(map[string]bool, len(dstRows))
		for _, row := range dstRows {
			if name, ok := row["name"].(string); ok {
				destNames[strings.ToLower(strings.TrimSpace(name))] = true
			}
		}

		now := nowDatabaseTime()
		for _, row := range srcRows {
			sched, decErr := decodeSessionScheduleRow(row)
			if decErr != nil {
				return decErr
			}
			normName := strings.ToLower(strings.TrimSpace(sched.Name))
			if destNames[normName] {
				continue
			}
			if _, execErr := tx.ExecContext(ctx, `UPDATE session_schedules SET agent_id=?, session_id=?, updated_at=? WHERE id=?`, toAgentID, toSessionID, now, sched.ID); execErr != nil {
				return execErr
			}
			destNames[normName] = true

			updatedRows, qErr := queryRows(ctx, tx, `SELECT * FROM session_schedules WHERE id=?`, sched.ID)
			if qErr != nil {
				return qErr
			}
			if len(updatedRows) > 0 {
				updatedSched, uErr := decodeSessionScheduleRow(updatedRows[0])
				if uErr != nil {
					return uErr
				}
				migrated = append(migrated, updatedSched)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return migrated, nil
}

// PauseArchivedSessionSchedules disables all currently enabled schedules bound to
// (agentID, sessionID) with pause_reason='session_archived' and clears next_run_at.
func (s *Store) PauseArchivedSessionSchedules(ctx context.Context, agentID, sessionID string) ([]SessionSchedule, error) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if s == nil || agentID == "" || sessionID == "" {
		return []SessionSchedule{}, nil
	}
	paused := make([]SessionSchedule, 0)
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		rows, err := queryRows(ctx, tx, `SELECT id FROM session_schedules WHERE agent_id=? AND session_id=? AND enabled=1 ORDER BY created_at ASC, id ASC`, agentID, sessionID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		now := nowDatabaseTime()
		for _, row := range rows {
			id, _ := row["id"].(string)
			if strings.TrimSpace(id) == "" {
				continue
			}
			if _, execErr := tx.ExecContext(ctx, `UPDATE session_schedules SET enabled=0, next_run_at=NULL, pause_reason='session_archived', updated_at=? WHERE id=?`, now, id); execErr != nil {
				return execErr
			}
			updatedRows, qErr := queryRows(ctx, tx, `SELECT * FROM session_schedules WHERE id=?`, id)
			if qErr != nil {
				return qErr
			}
			if len(updatedRows) > 0 {
				decoded, decErr := decodeSessionScheduleRow(updatedRows[0])
				if decErr != nil {
					return decErr
				}
				paused = append(paused, decoded)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return paused, nil
}
