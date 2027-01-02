package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"
)

const (
	approvalKeyPrefix = "approval:"
	approvalKeyUpper  = "approval;"
)

// PendingApprovals returns durable native approvals independently of event retention,
// using the partial index ix_workspace_preferences_pending_approvals instead of scanning workspace_preferences.
func (s *Store) PendingApprovals(ctx context.Context) ([]map[string]any, error) {
	return pendingApprovalsQuery(ctx, s.readPool())
}

// PendingApprovalsTx reads all pending native approvals within an existing SQL transaction.
func PendingApprovalsTx(ctx context.Context, tx *sql.Tx) ([]map[string]any, error) {
	return pendingApprovalsQuery(ctx, tx)
}

// PendingApprovalsForSessionTx returns pending native approvals for one exact (agentID, sessionID)
// using the partial pending-approval index inside an existing transaction.
func PendingApprovalsForSessionTx(ctx context.Context, tx *sql.Tx, agentID, sessionID string) ([]map[string]any, error) {
	rows, err := queryRows(ctx, tx, `SELECT value FROM workspace_preferences
WHERE "key" >= ? AND "key" < ? AND json_extract(value, '$.state') = 'pending'
  AND json_extract(value, '$.agent_id') = ? AND json_extract(value, '$.session_id') = ?
ORDER BY "key"`, approvalKeyPrefix, approvalKeyUpper, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		value, ok := row["value"].(map[string]any)
		if !ok {
			return nil, errors.New("persisted approval must be an object")
		}
		result = append(result, value)
	}
	return result, nil
}

func pendingApprovalsQuery(ctx context.Context, db queryer) ([]map[string]any, error) {
	rows, err := queryRows(ctx, db, `SELECT value FROM workspace_preferences
WHERE "key" >= ? AND "key" < ? AND json_extract(value, '$.state') = 'pending'
ORDER BY "key"`, approvalKeyPrefix, approvalKeyUpper)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		value, ok := row["value"].(map[string]any)
		if !ok {
			return nil, errors.New("persisted approval must be an object")
		}
		if value["state"] == "pending" {
			result = append(result, value)
		}
	}
	return result, nil
}

// Approval returns the exact durable request, including resolved requests so a
// lost HTTP receipt can retry the same daemon operation without redispatch.
func (s *Store) Approval(ctx context.Context, agentID, sessionID, id string) (map[string]any, error) {
	scope, err := encodeJSON([]string{agentID, sessionID, id})
	if err != nil {
		return nil, err
	}
	rows, err := s.QueryRows(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, approvalKeyPrefix+scope)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	value, ok := rows[0]["value"].(map[string]any)
	if !ok {
		return nil, errors.New("persisted approval must be an object")
	}
	return value, nil
}

// PruneResolvedApprovals trims historical terminal (non-pending) approval:* rows
// from workspace_preferences, keeping the newest keepRecent resolved rows for
// idempotent HTTP retry receipts while never touching pending approvals.
func (s *Store) PruneResolvedApprovals(ctx context.Context, keepRecent int) (int64, error) {
	if keepRecent < 0 {
		keepRecent = 0
	}
	rows, err := queryRows(ctx, s.readPool(), `SELECT "key", value FROM workspace_preferences
WHERE "key" >= ? AND "key" < ? AND COALESCE(json_extract(value, '$.state'), '') != 'pending'`, approvalKeyPrefix, approvalKeyUpper)
	if err != nil {
		return 0, err
	}
	if len(rows) <= keepRecent {
		return 0, nil
	}
	type resolvedItem struct {
		key       string
		updatedAt string
	}
	items := make([]resolvedItem, 0, len(rows))
	for _, row := range rows {
		key, _ := row["key"].(string)
		if key == "" {
			continue
		}
		updatedAt := ""
		if obj, ok := row["value"].(map[string]any); ok {
			if ts, ok := obj["updated_at"].(string); ok {
				updatedAt = ts
			} else if ts, ok := obj["created_at"].(string); ok {
				updatedAt = ts
			}
		}
		items = append(items, resolvedItem{key: key, updatedAt: updatedAt})
	}
	if len(items) <= keepRecent {
		return 0, nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].updatedAt != items[j].updatedAt {
			return items[i].updatedAt > items[j].updatedAt
		}
		return items[i].key > items[j].key
	})
	toDelete := items[keepRecent:]
	var deleted int64
	err = s.WithTx(ctx, func(tx *sql.Tx) error {
		stmt, prepErr := tx.PrepareContext(ctx, `DELETE FROM workspace_preferences WHERE "key"=? AND COALESCE(json_extract(value, '$.state'), '') != 'pending'`)
		if prepErr != nil {
			return prepErr
		}
		defer stmt.Close()
		for _, item := range toDelete {
			res, execErr := stmt.ExecContext(ctx, item.key)
			if execErr != nil {
				return execErr
			}
			if n, _ := res.RowsAffected(); n > 0 {
				deleted += n
			}
		}
		return nil
	})
	return deleted, err
}

func persistApprovalTx(ctx context.Context, tx *sql.Tx, event Event) error {
	if event.Type != "approval.upsert" {
		return nil
	}
	value := event.Data
	id, _ := value["id"].(string)
	aid, _ := value["agent_id"].(string)
	sid, _ := value["session_id"].(string)
	if aid == "" {
		aid = event.AgentID
	}
	if sid == "" {
		sid = event.SessionID
	}
	if id == "" || aid == "" || sid == "" {
		return errors.New("approval requires exact agent, session and approval identity")
	}
	if (event.AgentID != "" && event.AgentID != aid) || (event.SessionID != "" && event.SessionID != sid) {
		return errors.New("approval identity conflicts with event scope")
	}
	scope, err := encodeJSON([]string{aid, sid, id})
	if err != nil {
		return err
	}
	key := approvalKeyPrefix + scope
	merged := map[string]any{}
	var previous string
	err = tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"=?`, key).Scan(&previous)
	if err == nil {
		decoded, decodeErr := decodeJSON(previous)
		if decodeErr != nil {
			return decodeErr
		}
		object, ok := decoded.(map[string]any)
		if !ok {
			return errors.New("persisted approval must be an object")
		}
		for k, v := range object {
			merged[k] = v
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for k, v := range value {
		merged[k] = v
	}
	merged["id"] = id
	merged["agent_id"] = aid
	merged["session_id"] = sid
	if _, hasUpdated := merged["updated_at"]; !hasUpdated {
		merged["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)
	}
	encoded, err := encodeJSON(merged)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key",value) VALUES(?,?) ON CONFLICT("key") DO UPDATE SET value=excluded.value WHERE workspace_preferences.value IS NOT excluded.value`, key, encoded)
	if err != nil {
		return fmt.Errorf("persist native approval: %w", err)
	}
	return nil
}
