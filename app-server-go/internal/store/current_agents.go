package store

import "context"

// ListCurrentAgents excludes disconnected orphan registrations without sessions.
// Keep their rows intact for diagnostics; configured or historically used agents remain visible.
func (s *Store) ListCurrentAgents(ctx context.Context) ([]map[string]any, error) {
	return listCurrentAgentsQuery(ctx, s.readPool())
}

func listCurrentAgentsQuery(ctx context.Context, db queryer) ([]map[string]any, error) {
	rows, err := queryRows(ctx, db, `SELECT a.* FROM agents a WHERE NOT (
 COALESCE(a.connection_id,'') != '' AND a.status='disconnected'
 AND NOT EXISTS (SELECT 1 FROM ssh_connections c WHERE c.id=a.connection_id)
 AND NOT EXISTS (SELECT 1 FROM sessions s WHERE s.agent_id=a.id)
 ) ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	items, err := wireRows(rows, agentWire)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return items, nil
	}
	choiceRows, err := queryRows(ctx, db, `SELECT id, enabled FROM agent_connection_choices`)
	if err != nil {
		return nil, err
	}
	choices := make(map[string]bool, len(choiceRows))
	for _, row := range choiceRows {
		id, _ := row["id"].(string)
		if id == "" {
			continue
		}
		enabled, convErr := boolValue(row["enabled"], false)
		if convErr != nil {
			return nil, convErr
		}
		choices[id] = enabled
	}
	for _, item := range items {
		connection, _ := item["connection_id"].(string)
		if connection == "" {
			connection = "local"
		}
		kind, _ := item["kind"].(string)
		if canonical := CanonicalAgentKind(kind); canonical != "" {
			kind = canonical
		}
		if enabled, present := choices[connection+":"+kind]; present && !enabled {
			item["status"] = "disconnected"
			item["limitation"] = "已主动断联，请在连接管理中重新接入"
		}
	}
	return items, nil
}
