package store

import (
	"context"
	"database/sql"
	"fmt"
)

// PresenceActivityItem is a typed projection row for /api/v1/presence.
type PresenceActivityItem struct {
	AgentID    string `json:"agent_id"`
	ID         string `json:"id"`
	LastUserAt string `json:"last_user_at"`
}

// PresenceSessionRef holds the minimal columns needed to match live daemon
// session snapshots against projected sessions without decoding full row maps.
type PresenceSessionRef struct {
	AgentID         string
	ID              string
	SourceSessionID string
	ConnectionID    string
}

// PresenceActivityTyped returns the last submitted-input timestamp per exact
// (agent_id, session_id) composite as typed structs without map allocation.
func (s *Store) PresenceActivityTyped(ctx context.Context) ([]PresenceActivityItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.agent_id, m.session_id, MAX(m.created_at)
FROM commands m JOIN sessions s ON s.agent_id = m.agent_id AND s.id = m.session_id
WHERE m.action IN ('send','enqueue')
GROUP BY m.agent_id, m.session_id
ORDER BY m.agent_id, m.session_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]PresenceActivityItem, 0, 64)
	for rows.Next() {
		var agentID, sessionID string
		var rawTime any
		if err := rows.Scan(&agentID, &sessionID, &rawTime); err != nil {
			return nil, err
		}
		stamp, err := wireTime(rawTime)
		if err != nil {
			return nil, fmt.Errorf("last_user_at: %w", err)
		}
		result = append(result, PresenceActivityItem{
			AgentID:    agentID,
			ID:         sessionID,
			LastUserAt: stamp,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// ListPresenceSessionRefs scans only the 4 identity columns required for
// O(N+M) presence matching, skipping large titles/workspaces/metadata JSON.
func (s *Store) ListPresenceSessionRefs(ctx context.Context) ([]PresenceSessionRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT agent_id, id, source_session_id, connection_id FROM sessions`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]PresenceSessionRef, 0, 256)
	for rows.Next() {
		var agentID, id string
		var sourceID, connID sql.NullString
		if err := rows.Scan(&agentID, &id, &sourceID, &connID); err != nil {
			return nil, err
		}
		out = append(out, PresenceSessionRef{
			AgentID:         agentID,
			ID:              id,
			SourceSessionID: sourceID.String,
			ConnectionID:    connID.String,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListAgentKinds returns a compact id -> kind map for presence matching.
func (s *Store) ListAgentKinds(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind FROM agents`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string, 16)
	for rows.Next() {
		var id, kind string
		if err := rows.Scan(&id, &kind); err != nil {
			return nil, err
		}
		out[id] = kind
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// PresenceActivityRows returns the last submitted-input timestamp per exact
// (agent_id, session_id) composite. It joins the projected sessions table so
// orphaned, deleted, or different-agent rows are excluded, and it never reads
// message text or bodies.
func (s *Store) PresenceActivityRows(ctx context.Context) ([]map[string]any, error) {
	typed, err := s.PresenceActivityTyped(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]map[string]any, 0, len(typed))
	for _, item := range typed {
		result = append(result, map[string]any{
			"agent_id":     item.AgentID,
			"id":           item.ID,
			"last_user_at": item.LastUserAt,
		})
	}
	return result, nil
}
