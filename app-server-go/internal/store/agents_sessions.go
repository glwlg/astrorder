package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// GetAgent returns one agent by its exact ID, or nil when absent.
func (s *Store) GetAgent(ctx context.Context, agentID string) (map[string]any, error) {
	row, err := s.QueryRow(ctx, "SELECT * FROM agents WHERE id=?", agentID)
	if err != nil {
		return nil, err
	}
	return agentWire(row)
}

// ListAgents returns all agents ordered by exact ID.
func (s *Store) ListAgents(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.QueryRows(ctx, "SELECT * FROM agents ORDER BY id")
	if err != nil {
		return nil, err
	}
	return wireRows(rows, agentWire)
}

// UpsertAgent inserts or replaces mutable agent projection fields from payload.
func (s *Store) UpsertAgent(ctx context.Context, payload map[string]any) (map[string]any, error) {
	id, err := stringValue(payload, "id", true)
	if err != nil {
		return nil, err
	}
	kind, err := stringValue(payload, "kind", true)
	if err != nil {
		return nil, err
	}
	name, err := stringValue(payload, "name", true)
	if err != nil {
		return nil, err
	}
	status, err := stringValue(payload, "status", true)
	if err != nil {
		return nil, err
	}
	capabilities := payload["capabilities"]
	if capabilities == nil {
		capabilities = []any{}
	}
	capabilitiesJSON, err := encodeJSON(capabilities)
	if err != nil {
		return nil, fmt.Errorf("capabilities: %w", err)
	}
	sourceID := optionalString(payload, "source_id")
	if sourceID == nil || *sourceID == "" {
		sourceID = &id
	}
	runtimeID := optionalString(payload, "runtime_id")
	if runtimeID == nil || *runtimeID == "" {
		runtimeID = &id
	}
	controlState := "unknown"
	if value := optionalString(payload, "control_state"); value != nil && *value != "" {
		controlState = *value
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO agents
(id,kind,name,status,capabilities,limitation,source_id,connection_id,profile_name,runtime_id,control_state,updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET kind=excluded.kind,name=excluded.name,status=excluded.status,
capabilities=excluded.capabilities,limitation=excluded.limitation,source_id=excluded.source_id,
connection_id=excluded.connection_id,profile_name=excluded.profile_name,runtime_id=excluded.runtime_id,
control_state=excluded.control_state,updated_at=excluded.updated_at`,
		id, kind, name, status, capabilitiesJSON, nullablePayload(payload, "limitation"), *sourceID,
		nullablePayload(payload, "connection_id"), nullablePayload(payload, "profile_name"), *runtimeID,
		controlState, nowDatabaseTime())
	if err != nil {
		return nil, err
	}
	return s.GetAgent(ctx, id)
}

// SetAgentStatus updates one exact agent status and returns nil when absent.
func (s *Store) SetAgentStatus(ctx context.Context, agentID, status string) (map[string]any, error) {
	result, err := s.db.ExecContext(ctx, "UPDATE agents SET status=?,updated_at=? WHERE id=?", status, nowDatabaseTime(), agentID)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, nil
	}
	return s.GetAgent(ctx, agentID)
}

func setAgentConnectionChoice(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, id string, enabled bool) error {
	if id == "" {
		return errors.New("choice ID is required")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO agent_connection_choices(id,enabled) VALUES(?,?)
ON CONFLICT(id) DO UPDATE SET enabled=excluded.enabled`, id, enabled)
	return err
}

// SetAgentConnectionChoice stores an enabled/disabled environment choice.
func (s *Store) SetAgentConnectionChoice(ctx context.Context, id string, enabled bool) error {
	return setAgentConnectionChoice(ctx, s.db, id, enabled)
}

// RecordAgentConnectionChoice commits the user's choice and its event together.
func (s *Store) RecordAgentConnectionChoice(ctx context.Context, id string, enabled bool) ([]Event, error) {
	eventID, err := randomID("agent-choice-", 32)
	if err != nil {
		return nil, err
	}
	var events []Event
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		if err := setAgentConnectionChoice(ctx, tx, id, enabled); err != nil {
			return err
		}
		event, err := insertEventTx(ctx, tx, Event{
			ID: eventID, Type: "agent.connection_choice",
			Data: map[string]any{"key": id, "enabled": enabled},
		}, s.eventRetention)
		if event != nil {
			events = append(events, *event)
		}
		return err
	})
	return events, err
}

// GetAgentConnectionChoice returns value, presence, and any query error.
func (s *Store) GetAgentConnectionChoice(ctx context.Context, id string) (bool, bool, error) {
	row, err := s.QueryRow(ctx, "SELECT enabled FROM agent_connection_choices WHERE id=?", id)
	if err != nil || row == nil {
		return false, false, err
	}
	enabled, err := boolValue(row["enabled"], false)
	return enabled, true, err
}

// DisabledAgentConnectionsAtCursor reads the explicit disconnects and the event cursor from one snapshot.
func (s *Store) DisabledAgentConnectionsAtCursor(ctx context.Context) ([]string, int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT choices.id, snapshot.cursor
FROM (SELECT coalesce(max(cursor),0) AS cursor FROM events) AS snapshot
LEFT JOIN agent_connection_choices AS choices ON choices.enabled=0
ORDER BY choices.id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	ids := []string{}
	var cursor int64
	for rows.Next() {
		var id sql.NullString
		if err := rows.Scan(&id, &cursor); err != nil {
			return nil, 0, err
		}
		if id.Valid {
			ids = append(ids, id.String)
		}
	}
	return ids, cursor, rows.Err()
}

const sessionSelectJoin = `SELECT s.*, e.parent_agent_id AS delegation_parent_agent_id, e.parent_session_id AS delegation_parent_session_id,
w.root_workspace AS worktree_root_workspace, w.branch AS worktree_branch, COALESCE(w.managed, 0) AS worktree_managed
FROM sessions s
LEFT JOIN delegation_edges e ON s.agent_id=e.child_agent_id AND s.id=e.child_session_id
LEFT JOIN session_worktrees w ON s.agent_id=w.agent_id AND s.id=w.session_id`

// sessionListSelectJoin projects list/bootstrap rows without reading or transmitting
// large handoff_context text blobs (served on demand via /sessions/{id}/handoff-context).
const sessionListSelectJoin = `SELECT
s.row_id, s.id, s.agent_id, s.title, s.workspace, s.status, s.source_id, s.connection_id,
s.source_session_id, s.project_id, s.project_name, s.history_state, s.native_kind,
s.ephemeral, s.control_state, s.runtime_owner, s.selected_model_provider, s.selected_model,
s.selected_reasoning_effort, s.selected_approval_mode, s.handoff_from_agent_id,
s.handoff_from_session_id,
CASE WHEN s.handoff_context IS NOT NULL AND trim(s.handoff_context) != '' THEN 1 ELSE 0 END AS has_handoff_context,
s.handoff_context_consumed, s.updated_at, s.archived, s.archived_at,
e.parent_agent_id AS delegation_parent_agent_id, e.parent_session_id AS delegation_parent_session_id,
w.root_workspace AS worktree_root_workspace, w.branch AS worktree_branch, COALESCE(w.managed, 0) AS worktree_managed
FROM sessions s
LEFT JOIN delegation_edges e ON s.agent_id=e.child_agent_id AND s.id=e.child_session_id
LEFT JOIN session_worktrees w ON s.agent_id=w.agent_id AND s.id=w.session_id`

// ActiveSessionRef identifies a session currently in running or waiting_approval status.
type ActiveSessionRef struct {
	AgentID string
	ID      string
	Status  string
}

// GetSession resolves only the exact (agentID, sessionID) composite identity.
func (s *Store) GetSession(ctx context.Context, agentID, sessionID string) (map[string]any, error) {
	row, err := s.QueryRow(ctx, sessionSelectJoin+`
WHERE s.agent_id=? AND s.id=?`, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	return sessionWire(row)
}

// FindSessionByID provides the legacy ambiguous lookup, choosing newest row_id.
// Callers that know an agent must use GetSession instead.
func (s *Store) FindSessionByID(ctx context.Context, sessionID string) (map[string]any, error) {
	row, err := s.QueryRow(ctx, sessionSelectJoin+`
WHERE s.id=? ORDER BY s.row_id DESC LIMIT 1`, sessionID)
	if err != nil {
		return nil, err
	}
	return sessionWire(row)
}

// ListSessions returns public sessions newest-first without heavy handoff_context blobs;
// an empty agentID lists all agents. Private Noosphere digital twin chamber sessions
// (native_kind='noosphere_self') are excluded.
func (s *Store) ListSessions(ctx context.Context, agentID string) ([]map[string]any, error) {
	return listSessionsQuery(ctx, s.readPool(), agentID, true)
}

func listSessionsQuery(ctx context.Context, db queryer, agentID string, includeArchived bool) ([]map[string]any, error) {
	query := sessionListSelectJoin + " WHERE COALESCE(s.native_kind, '') != ?"
	args := []any{PrivateNoosphereSelfKind}
	if !includeArchived {
		query += " AND COALESCE(s.archived, 0) = 0"
	}
	if agentID != "" {
		query += " AND s.agent_id=?"
		args = append(args, agentID)
	}
	query += " ORDER BY s.updated_at DESC,s.row_id DESC"
	rows, err := queryRows(ctx, db, query, args...)
	if err != nil {
		return nil, err
	}
	return wireRows(rows, sessionWire)
}

// ListActiveSessionRefs returns sessions currently in running or waiting_approval
// status using ix_sessions_status instead of scanning all sessions.
func (s *Store) ListActiveSessionRefs(ctx context.Context) ([]ActiveSessionRef, error) {
	rows, err := s.readPool().QueryContext(ctx, `SELECT agent_id, id, status FROM sessions WHERE status IN ('running','waiting_approval')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ActiveSessionRef, 0, 16)
	for rows.Next() {
		var ref ActiveSessionRef
		if err := rows.Scan(&ref.AgentID, &ref.ID, &ref.Status); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// CountOtherSessionsUsingWorkspace counts sessions other than (excludeAgentID, excludeSessionID)
// bound to the same connection and workspace path.
func (s *Store) CountOtherSessionsUsingWorkspace(ctx context.Context, excludeAgentID, excludeSessionID, connectionID, workspace string) (int, error) {
	normWS := strings.TrimSpace(workspace)
	if normWS == "" {
		return 0, nil
	}
	normConn := strings.TrimSpace(connectionID)
	if normConn == "local" {
		normConn = ""
	}
	rows, err := s.QueryRows(ctx, `SELECT agent_id, id, connection_id, workspace FROM sessions WHERE workspace IS NOT NULL AND workspace != ''`)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, row := range rows {
		aid := fmt.Sprint(row["agent_id"])
		sid := fmt.Sprint(row["id"])
		if aid == excludeAgentID && sid == excludeSessionID {
			continue
		}
		rowConn := ""
		if row["connection_id"] != nil {
			rowConn = strings.TrimSpace(fmt.Sprint(row["connection_id"]))
			if rowConn == "local" {
				rowConn = ""
			}
		}
		if rowConn != normConn {
			continue
		}
		rowWS := strings.TrimSpace(fmt.Sprint(row["workspace"]))
		if sameNormalizedWorkspace(rowWS, normWS) {
			count++
		}
	}
	return count, nil
}

func sameNormalizedWorkspace(left, right string) bool {
	norm := func(v string) string {
		s := strings.TrimSpace(strings.ReplaceAll(v, "\\", "/"))
		s = strings.TrimRight(s, "/")
		if len(s) >= 2 && s[1] == ':' {
			return strings.ToLower(s)
		}
		return s
	}
	return norm(left) == norm(right)
}

// UpsertSession inserts or updates an exact composite session projection.
func (s *Store) UpsertSession(ctx context.Context, payload map[string]any) (map[string]any, error) {
	id, err := stringValue(payload, "id", true)
	if err != nil {
		return nil, err
	}
	agentID, err := stringValue(payload, "agent_id", true)
	if err != nil {
		return nil, err
	}
	status, err := stringValue(payload, "status", true)
	if err != nil {
		return nil, err
	}
	title, _ := stringValue(payload, "title", false)
	title = truncateCodepoints(title, 512)
	updatedAt, err := databaseTime(payload["updated_at"])
	if err != nil {
		return nil, fmt.Errorf("updated_at: %w", err)
	}
	ephemeral, err := boolValue(payload["ephemeral"], false)
	if err != nil {
		return nil, err
	}
	archived, err := boolValue(payload["archived"], false)
	if err != nil {
		return nil, err
	}
	worktreeManaged, err := boolValue(payload["worktree_managed"], false)
	if err != nil {
		return nil, err
	}
	worktreeRoot := ""
	if v := optionalString(payload, "worktree_root_workspace"); v != nil {
		worktreeRoot = strings.TrimSpace(*v)
	}
	worktreeBranch := ""
	if v := optionalString(payload, "worktree_branch"); v != nil {
		worktreeBranch = strings.TrimSpace(*v)
	}
	sourceID := payloadStringDefault(payload, "source_id", agentID)
	sourceSessionID := payloadStringDefault(payload, "source_session_id", id)
	historyState := payloadStringDefault(payload, "history_state", "local")
	controlState := payloadStringDefault(payload, "control_state", "unknown")
	var result map[string]any
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		existingRows, queryErr := queryRows(ctx, tx, "SELECT * FROM sessions WHERE agent_id=? AND id=?", agentID, id)
		if queryErr != nil {
			return queryErr
		}
		if len(existingRows) == 0 {
			runtimeOwner, marshalErr := nullableJSON(payload, "runtime_owner")
			if marshalErr != nil {
				return marshalErr
			}
			_, execErr := tx.ExecContext(ctx, `INSERT INTO sessions
(id,agent_id,title,workspace,status,source_id,connection_id,source_session_id,project_id,project_name,
history_state,native_kind,ephemeral,control_state,runtime_owner,selected_model_provider,selected_model,
selected_reasoning_effort,selected_approval_mode,handoff_from_agent_id,handoff_from_session_id,handoff_context,
handoff_context_consumed,updated_at,archived,archived_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
				id, agentID, title, nullablePayload(payload, "workspace"), status, sourceID,
				nullablePayload(payload, "connection_id"), sourceSessionID, nullablePayload(payload, "project_id"),
				nullablePayload(payload, "project_name"), historyState, nullablePayload(payload, "native_kind"),
				ephemeral, controlState, runtimeOwner, nullablePayload(payload, "selected_model_provider"),
				nullablePayload(payload, "selected_model"), nullablePayload(payload, "selected_reasoning_effort"),
				nullablePayload(payload, "selected_approval_mode"), nullablePayload(payload, "handoff_from_agent_id"),
				nullablePayload(payload, "handoff_from_session_id"), nullablePayload(payload, "handoff_context"),
				false, updatedAt, archived, nullablePayload(payload, "archived_at"))
			if execErr != nil {
				return execErr
			}
		} else {
			existing := existingRows[0]
			if isPlaceholderTitle(title, id) && !isPlaceholderTitle(fmt.Sprint(existing["title"]), id) {
				title = fmt.Sprint(existing["title"])
			}
			workspace := preserveNilPayload(payload, "workspace", existing["workspace"])
			projectID := preserveNilPayload(payload, "project_id", existing["project_id"])
			projectName := preserveNilPayload(payload, "project_name", existing["project_name"])
			handoffAgent := preserveEmptyPayload(payload, "handoff_from_agent_id", existing["handoff_from_agent_id"])
			handoffSession := preserveEmptyPayload(payload, "handoff_from_session_id", existing["handoff_from_session_id"])
			existingEphemeral, _ := boolValue(existing["ephemeral"], false)
			nativeKind := existing["native_kind"]
			if _, present := payload["native_kind"]; present {
				nativeKind = payload["native_kind"]
			}
			_, execErr := tx.ExecContext(ctx, `UPDATE sessions SET title=?,workspace=?,status=?,source_id=?,connection_id=?,source_session_id=?,
project_id=?,project_name=?,history_state=?,native_kind=?,ephemeral=?,control_state=?,handoff_from_agent_id=?,handoff_from_session_id=?,updated_at=?
WHERE agent_id=? AND id=?`, title, workspace, status, sourceID, nullablePayload(payload, "connection_id"), sourceSessionID,
				projectID, projectName, historyState, nativeKind, existingEphemeral || ephemeral, controlState,
				handoffAgent, handoffSession, updatedAt, agentID, id)
			if execErr != nil {
				return execErr
			}
		}
		if worktreeRoot != "" || worktreeBranch != "" || worktreeManaged {
			_, wtErr := tx.ExecContext(ctx, `INSERT INTO session_worktrees (agent_id, session_id, root_workspace, branch, managed, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(agent_id, session_id) DO UPDATE SET
  root_workspace = CASE WHEN excluded.root_workspace != '' THEN excluded.root_workspace ELSE session_worktrees.root_workspace END,
  branch = CASE WHEN excluded.branch != '' THEN excluded.branch ELSE session_worktrees.branch END,
  managed = CASE WHEN excluded.managed != 0 THEN 1 ELSE session_worktrees.managed END,
  updated_at = excluded.updated_at`,
				agentID, id, worktreeRoot, worktreeBranch, worktreeManaged, updatedAt)
			if wtErr != nil {
				return wtErr
			}
		}
		rows, queryErr := queryRows(ctx, tx, sessionSelectJoin+`
WHERE s.agent_id=? AND s.id=?`, agentID, id)
		if queryErr != nil {
			return queryErr
		}
		result, queryErr = sessionWire(rows[0])
		return queryErr
	})
	return result, err
}

// UpdateSession applies supported partial updates to an exact session.
func (s *Store) UpdateSession(ctx context.Context, agentID, sessionID string, updates map[string]any) (map[string]any, error) {
	sets := make([]string, 0, 8)
	args := make([]any, 0, 10)
	for _, key := range []string{"title", "status", "workspace", "project_id", "project_name", "control_state"} {
		if value, ok := updates[key]; ok {
			if key == "title" {
				text, ok := value.(string)
				if !ok {
					return nil, errors.New("title must be a string")
				}
				value = truncateCodepoints(strings.TrimSpace(text), 512)
			}
			sets = append(sets, key+"=?")
			args = append(args, value)
		}
	}
	clearWorktree, _ := updates["clear_worktree"].(bool)
	if value, ok := updates["ephemeral"]; ok {
		flag, err := boolValue(value, false)
		if err != nil {
			return nil, errors.New("ephemeral must be a boolean")
		}
		sets = append(sets, "ephemeral=?")
		args = append(args, flag)
	}
	if value, ok := updates["archived"]; ok {
		flag, err := boolValue(value, false)
		if err != nil {
			return nil, errors.New("archived must be a boolean")
		}
		archivedInt := 0
		if flag {
			archivedInt = 1
		}
		sets = append(sets, "archived=?")
		args = append(args, archivedInt)
	}
	if value, ok := updates["archived_at"]; ok {
		if value == nil || value == "" {
			sets = append(sets, "archived_at=NULL")
		} else {
			text, ok := value.(string)
			if !ok {
				return nil, errors.New("archived_at must be a string or nil")
			}
			sets = append(sets, "archived_at=?")
			args = append(args, strings.TrimSpace(text))
		}
	}
	if value, ok := updates["runtime_owner"]; ok {
		encoded, err := encodeJSON(value)
		if err != nil {
			return nil, err
		}
		sets = append(sets, "runtime_owner=?")
		args = append(args, encoded)
	}
	if value, ok := updates["updated_at"]; ok {
		updatedAt, err := databaseTime(value)
		if err != nil {
			return nil, fmt.Errorf("updated_at: %w", err)
		}
		sets = append(sets, "updated_at=?")
		args = append(args, updatedAt)
	}
	if len(sets) == 0 && !clearWorktree {
		return s.GetSession(ctx, agentID, sessionID)
	}
	if len(sets) > 0 {
		args = append(args, agentID, sessionID)
	}
	var affected int64
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		if _, renamed := updates["title"]; renamed {
			if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences WHERE "key"=?`, SessionTitleKey(agentID, sessionID)); err != nil {
				return err
			}
		}
		if clearWorktree {
			if _, err := tx.ExecContext(ctx, `DELETE FROM session_worktrees WHERE agent_id=? AND session_id=?`, agentID, sessionID); err != nil {
				return err
			}
		}
		if len(sets) > 0 {
			res, err := tx.ExecContext(ctx, "UPDATE sessions SET "+strings.Join(sets, ",")+" WHERE agent_id=? AND id=?", args...)
			if err != nil {
				return err
			}
			affected, _ = res.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(sets) > 0 && affected == 0 {
		return nil, nil
	}
	return s.GetSession(ctx, agentID, sessionID)
}

// DeleteSession removes a composite session and its application-owned children.
func (s *Store) DeleteSession(ctx context.Context, agentID, sessionID string) (bool, error) {
	deleted := false
	err := s.WithTx(ctx, func(tx *sql.Tx) error {
		var err error
		deleted, err = DeleteSessionTx(ctx, tx, agentID, sessionID)
		return err
	})
	return deleted, err
}

// DeleteSessionTx shares exact session cleanup with checkpointed event projection.
func DeleteSessionTx(ctx context.Context, tx *sql.Tx, agentID, sessionID string) (bool, error) {
	for _, table := range []string{"messages", "commands", "tasks", "session_schedules", "session_worktrees", "session_notifications"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE agent_id=? AND session_id=?", agentID, sessionID); err != nil {
			return false, err
		}
	}
	prefix := agentID + "::" + sessionID
	pairJSONBytes, _ := json.Marshal([]string{agentID, sessionID})
	pairJSON := string(pairJSONBytes)

	// Delete exact per-session preference keys via primary-key lookups.
	if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences WHERE "key" IN (?,?,?,?,?,?,?,?,?)`,
		"blackboard_scope:"+prefix,
		nativeTurnKey(agentID, sessionID),
		NativeTurnCommandKey(agentID, sessionID),
		SessionTitleKey(agentID, sessionID),
		"session_sleep:"+pairJSON,
		"session_sleep:"+agentID+":"+sessionID,
		"session_speed:"+agentID+"\x00"+sessionID,
		"native_plan_revision:"+pairJSON,
		"noosphere:session_"+prefix,
	); err != nil {
		return false, err
	}
	// Delete prefix-scoped per-session keys using primary-key B-Tree ranges instead of instr().
	for _, prefPrefix := range []string{
		"blackboard:session:" + prefix + ":",
		"blackboard:swarm:" + prefix + ":",
	} {
		if upper, ok := prefixUpperBound(prefPrefix); ok {
			if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences WHERE "key">=? AND "key"<?`, prefPrefix, upper); err != nil {
				return false, err
			}
		}
	}
	// Delete durable approval rows belonging to this session using the approval: B-Tree range.
	if _, err := tx.ExecContext(ctx, `DELETE FROM workspace_preferences
WHERE "key">=? AND "key"<? AND json_extract(value, '$.agent_id')=? AND json_extract(value, '$.session_id')=?`,
		approvalKeyPrefix, approvalKeyUpper, agentID, sessionID); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE agent_id=? AND id=?", agentID, sessionID)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM delegation_edges WHERE (child_agent_id=? AND child_session_id=?) OR (parent_agent_id=? AND parent_session_id=?)", agentID, sessionID, agentID, sessionID); err != nil {
		return false, err
	}
	// A session removed here may still exist in its native store. Remember that
	// it was removed on purpose so native discovery does not list it again.
	if _, err := tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO NOTHING`,
		nativeRemovedKey(agentID, sessionID), "true"); err != nil {
		return false, err
	}
	return true, nil
}

// SetSessionModelBinding stores the provider/model selection for an exact session.
func (s *Store) SetSessionModelBinding(ctx context.Context, agentID, sessionID, provider, model string) (map[string]any, error) {
	return s.updateBinding(ctx, agentID, sessionID, "selected_model_provider=?,selected_model=?", provider, model)
}

// GetSessionModelBinding returns nil unless both provider and model are present.
func (s *Store) GetSessionModelBinding(ctx context.Context, agentID, sessionID string) (map[string]any, error) {
	row, err := s.QueryRow(ctx, "SELECT selected_model_provider,selected_model,selected_reasoning_effort FROM sessions WHERE agent_id=? AND id=?", agentID, sessionID)
	if err != nil || row == nil || row["selected_model_provider"] == nil || row["selected_model"] == nil {
		return nil, err
	}
	result := map[string]any{"provider": row["selected_model_provider"], "model": row["selected_model"]}
	if row["selected_reasoning_effort"] != nil && row["selected_reasoning_effort"] != "" {
		result["effort"] = row["selected_reasoning_effort"]
	}
	return result, nil
}

// SetSessionReasoningBinding stores reasoning effort for an exact session.
func (s *Store) SetSessionReasoningBinding(ctx context.Context, agentID, sessionID, effort string) (map[string]any, error) {
	return s.updateBinding(ctx, agentID, sessionID, "selected_reasoning_effort=?", effort)
}

// SetSessionApprovalModeBinding stores approval mode for an exact session.
func (s *Store) SetSessionApprovalModeBinding(ctx context.Context, agentID, sessionID, mode string) (map[string]any, error) {
	return s.updateBinding(ctx, agentID, sessionID, "selected_approval_mode=?", mode)
}

func (s *Store) updateBinding(ctx context.Context, agentID, sessionID, set string, values ...any) (map[string]any, error) {
	args := append(values, agentID, sessionID)
	result, err := s.db.ExecContext(ctx, "UPDATE sessions SET "+set+" WHERE agent_id=? AND id=?", args...)
	if err != nil {
		return nil, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil, errNotFound
	}
	return s.GetSession(ctx, agentID, sessionID)
}

// SetSessionHandoffContext makes context available for one atomic claim.
func (s *Store) SetSessionHandoffContext(ctx context.Context, agentID, sessionID, value string) error {
	result, err := s.db.ExecContext(ctx, "UPDATE sessions SET handoff_context=?,handoff_context_consumed=0 WHERE agent_id=? AND id=?", value, agentID, sessionID)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return errNotFound
	}
	return nil
}

// ClaimSessionHandoffContext consumes and returns pending context atomically.
func (s *Store) ClaimSessionHandoffContext(ctx context.Context, agentID, sessionID string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `UPDATE sessions SET handoff_context_consumed=1
WHERE agent_id=? AND id=? AND handoff_context IS NOT NULL AND handoff_context_consumed=0
RETURNING handoff_context`, agentID, sessionID).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// RestoreSessionHandoffContext makes a previously claimed matching value pending.
func (s *Store) RestoreSessionHandoffContext(ctx context.Context, agentID, sessionID, value string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE sessions SET handoff_context_consumed=0 WHERE agent_id=? AND id=? AND handoff_context=?", agentID, sessionID, value)
	return err
}

func optionalString(payload map[string]any, key string) *string {
	value, ok := payload[key]
	if !ok || value == nil {
		return nil
	}
	text, ok := value.(string)
	if !ok {
		return nil
	}
	return &text
}

func payloadStringDefault(payload map[string]any, key, fallback string) string {
	if value := optionalString(payload, key); value != nil && *value != "" {
		return *value
	}
	return fallback
}

func nullablePayload(payload map[string]any, key string) any {
	value, ok := payload[key]
	if !ok || value == "" {
		return nil
	}
	return value
}

func nullableJSON(payload map[string]any, key string) (any, error) {
	value, ok := payload[key]
	if !ok || value == nil {
		return nil, nil
	}
	return encodeJSON(value)
}

func preserveNilPayload(payload map[string]any, key string, existing any) any {
	if value, ok := payload[key]; ok && value != nil {
		return value
	}
	return existing
}

func preserveEmptyPayload(payload map[string]any, key string, existing any) any {
	if value, ok := payload[key]; ok && value != nil && value != "" {
		return value
	}
	return existing
}

func isPlaceholderTitle(title, id string) bool {
	return IsPlaceholderSessionTitle(title, id)
}
