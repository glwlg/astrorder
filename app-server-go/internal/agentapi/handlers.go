package agentapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/blackboard"
	"astrorder.dev/app-server/internal/connections"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/sessions"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func newCommandMeta(operationID, commandID string) *sessiondv1.CommandMeta {
	if operationID == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		operationID = "op-" + hex.EncodeToString(b)
	}
	meta := &sessiondv1.CommandMeta{
		OperationId:      operationID,
		Canonicalization: sessiondv1.CanonicalizationVersion_CANONICALIZATION_VERSION_LEGACY_JSON_V1,
	}
	if commandID != "" {
		meta.CommandId = &commandID
	}
	return meta
}

func buildSessionRef(agentID, sessionID, connectionID string) *sessiondv1.SessionRef {
	ref := &sessiondv1.SessionRef{
		SessionId: sessionID,
	}
	if agentID != "" {
		ref.AgentId = &agentID
	}
	if connectionID != "" && connectionID != "local" {
		ref.ConnectionId = &connectionID
	}
	return ref
}

func (h *Handler) resolveRuntimeTarget(ctx context.Context, agent map[string]any) (*sessiondv1.RuntimeTarget, error) {
	aid, _ := agent["id"].(string)
	kind, _ := agent["kind"].(string)
	connID, _ := agent["connection_id"].(string)

	target := &sessiondv1.RuntimeTarget{
		AgentId: &aid,
	}
	if connID != "" && connID != "local" {
		target.ConnectionId = &connID
	}

	isSSH := connID != "" && connID != "local"
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "codex", "codex-ssh":
		if isSSH || kind == "codex-ssh" {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX_SSH
		} else {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX
		}
	case "hermes", "ssh":
		if isSSH || kind == "ssh" {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_SSH_HERMES
		} else {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_HERMES
		}
	case "antigravity", "antigravity-ssh":
		if isSSH || kind == "antigravity-ssh" {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH
		} else {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY
		}
	case "grok", "grok-ssh":
		if isSSH || kind == "grok-ssh" {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_GROK_SSH
		} else {
			target.Runtime = sessiondv1.RuntimeKind_RUNTIME_KIND_GROK
		}
	default:
		return nil, fmt.Errorf("unsupported agent kind: %s", kind)
	}

	if isSSH {
		sshRow, err := h.options.Store.GetSSHConnection(ctx, connID)
		if err != nil || sshRow == nil {
			return nil, fmt.Errorf("ssh connection %s not found: %w", connID, err)
		}
		settings, _ := sshRow["settings"].(map[string]any)
		host, _ := settings["host"].(string)
		portNum := 22
		if pVal, ok := settings["port"]; ok {
			switch p := pVal.(type) {
			case int:
				portNum = p
			case float64:
				if p < 1 || p > 65535 || p != float64(int(p)) {
					return nil, fmt.Errorf("invalid SSH port")
				}
				portNum = int(p)
			case int64:
				if p < 1 || p > 65535 {
					return nil, fmt.Errorf("invalid SSH port")
				}
				portNum = int(p)
			case json.Number:
				if n, err := strconv.Atoi(p.String()); err == nil {
					portNum = n
				} else {
					return nil, fmt.Errorf("invalid SSH port")
				}
			case string:
				if n, err := strconv.Atoi(p); err == nil {
					portNum = n
				} else {
					return nil, fmt.Errorf("invalid SSH port")
				}
			default:
				return nil, fmt.Errorf("invalid SSH port")
			}
		}
		if portNum < 1 || portNum > 65535 {
			return nil, fmt.Errorf("invalid SSH port")
		}
		sshConf := &sessiondv1.SshConnectConfig{
			Host: host,
			Port: uint32(portNum),
		}
		if u, ok := settings["user"].(string); ok && u != "" {
			sshConf.User = &u
		}
		if a, ok := settings["ssh_config_alias"].(string); ok && a != "" {
			sshConf.SshConfigAlias = &a
		}
		if idf, ok := settings["identity_file"].(string); ok && idf != "" {
			sshConf.IdentityFile = &idf
		}
		if ws, ok := settings["workspace"].(string); ok && ws != "" {
			sshConf.Workspace = &ws
		}
		if ce, ok := settings["codex_executable"].(string); ok && ce != "" {
			sshConf.CodexExecutable = &ce
		}
		if ge, ok := settings["grok_executable"].(string); ok && ge != "" {
			sshConf.GrokExecutable = &ge
		}
		if hp, ok := settings["hermes_path"].(string); ok && hp != "" {
			sshConf.HermesPath = &hp
		}
		switch strings.TrimSuffix(kind, "-ssh") {
		case "codex":
			sshConf.CodexExecutable = connections.RuntimeExecutable(ctx, h.options.RemoteExecutable, "codex", sshRow)
		case "grok":
			sshConf.GrokExecutable = connections.RuntimeExecutable(ctx, h.options.RemoteExecutable, "grok", sshRow)
		case "antigravity":
			sshConf.AntigravityExecutable = connections.RuntimeExecutable(ctx, h.options.RemoteExecutable, "antigravity", sshRow)
		}
		if profile, ok := sshRow["profile_name"].(string); ok && profile != "" {
			sshConf.ProfileName = &profile
		}
		target.Ssh = sshConf
	}
	return target, nil
}

// SessionSender sends instructions to sessions.
func (h *Handler) Send(ctx context.Context, sessionKey, text string) error {
	_, err := h.invokeSessionsSend(ctx, map[string]any{
		"key":  sessionKey,
		"text": text,
	})
	return err
}

func parseSessionKey(payload map[string]any) (string, string, error) {
	if k, ok := payload["key"].(string); ok && strings.Contains(k, "::") {
		parts := strings.SplitN(k, "::", 2)
		aid, sid := parts[0], parts[1]
		if aid != "" && sid != "" {
			return aid, sid, nil
		}
	}
	aid, _ := payload["agent_id"].(string)
	sid, _ := payload["session_id"].(string)
	if aid != "" && sid != "" {
		return aid, sid, nil
	}
	return "", "", NewAgentApiError("invalid_input", "Provide key (agent_id::session_id) or agent_id and session_id")
}

func sessionKey(session map[string]any) string {
	aid, _ := session["agent_id"].(string)
	id, _ := session["id"].(string)
	return aid + "::" + id
}

func publicSession(session map[string]any) map[string]any {
	var parentKey any
	parentAid, _ := session["parent_agent_id"].(string)
	parentSid, _ := session["parent_session_id"].(string)
	if parentAid != "" && parentSid != "" {
		parentKey = parentAid + "::" + parentSid
	} else if parentSid != "" {
		aid, _ := session["agent_id"].(string)
		parentKey = aid + "::" + parentSid
	}

	var delegationParentKey any
	delParentAid, _ := session["delegation_parent_agent_id"].(string)
	delParentSid, _ := session["delegation_parent_session_id"].(string)
	if delParentAid != "" && delParentSid != "" {
		delegationParentKey = delParentAid + "::" + delParentSid
	}

	title, _ := session["title"].(string)
	ephemeral, _ := session["ephemeral"].(bool)
	archived, _ := session["archived"].(bool)

	return map[string]any{
		"key":                           sessionKey(session),
		"id":                            session["id"],
		"agent_id":                      session["agent_id"],
		"title":                         title,
		"status":                        session["status"],
		"updated_at":                    session["updated_at"],
		"project_name":                  session["project_name"],
		"parent_session_key":            parentKey,
		"parent_session_id":             session["parent_session_id"],
		"parent_agent_id":               session["parent_agent_id"],
		"delegation_parent_agent_id":    session["delegation_parent_agent_id"],
		"delegation_parent_session_id":  session["delegation_parent_session_id"],
		"delegation_parent_session_key": delegationParentKey,
		"ephemeral":                     ephemeral,
		"archived":                      archived,
		"archived_at":                   session["archived_at"],
	}
}

func publicAgent(agent map[string]any) map[string]any {
	caps, _ := agent["capabilities"].([]any)
	if caps == nil {
		caps = []any{}
	}
	return map[string]any{
		"id":            agent["id"],
		"kind":          agent["kind"],
		"name":          agent["name"],
		"status":        agent["status"],
		"source_id":     agent["source_id"],
		"connection_id": agent["connection_id"],
		"runtime_id":    agent["runtime_id"],
		"capabilities":  caps,
	}
}

func publicMessage(item map[string]any) map[string]any {
	text, _ := item["text"].(string)
	runes := []rune(text)
	if len(runes) > 8000 {
		text = string(runes[:8000]) + "... (truncated)"
	}
	return map[string]any{
		"id":         item["id"],
		"role":       item["role"],
		"kind":       item["kind"],
		"text":       text,
		"created_at": item["created_at"],
	}
}

// currentAgents implements current_agents filtering:
// filters out agents if connection_id is set but not in list_ssh_connections,
// status is 'disconnected', and agent id is not used in any session.
func (h *Handler) currentAgents(ctx context.Context) ([]map[string]any, error) {
	agents, err := h.options.Store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	connections, err := h.options.Store.ListSSHConnections(ctx)
	if err != nil {
		return nil, err
	}
	connIDs := make(map[string]bool, len(connections))
	for _, c := range connections {
		if id, ok := c["id"].(string); ok {
			connIDs[id] = true
		}
	}

	allSessions, err := h.options.Store.ListSessions(ctx, "")
	if err != nil {
		return nil, err
	}
	usedAgentIDs := make(map[string]bool, len(allSessions))
	for _, s := range allSessions {
		if aid, ok := s["agent_id"].(string); ok {
			usedAgentIDs[aid] = true
		}
	}

	var result []map[string]any
	for _, a := range agents {
		aid, _ := a["id"].(string)
		cid, _ := a["connection_id"].(string)
		status, _ := a["status"].(string)

		if cid != "" && !connIDs[cid] && status == "disconnected" && !usedAgentIDs[aid] {
			continue
		}
		result = append(result, a)
	}
	return result, nil
}

// ---------------- Handlers for 40 capabilities ---------------- //

func (h *Handler) invokeCatalogList(ctx context.Context, payload map[string]any) (any, error) {
	return map[string]any{"items": AllCapabilities}, nil
}

func (h *Handler) invokeSessionsList(ctx context.Context, payload map[string]any) (any, error) {
	var agentIDFilter string
	if aid, ok := payload["agent_id"]; ok && aid != nil {
		s, ok := aid.(string)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "agent_id must be a string")
		}
		agentIDFilter = s
	}

	limit := 30
	if rawLimit, ok := payload["limit"]; ok && rawLimit != nil {
		n, err := toInt(rawLimit)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", "limit must be an integer")
		}
		limit = n
	}
	if limit < 1 {
		limit = 1
	} else if limit > 200 {
		limit = 200
	}

	offset := 0
	if rawOffset, ok := payload["offset"]; ok && rawOffset != nil {
		n, err := toInt(rawOffset)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", "offset must be an integer")
		}
		offset = n
	}
	if offset < 0 {
		offset = 0
	}

	var ephemeralFilter *bool
	if rawEph, ok := payload["ephemeral"]; ok && rawEph != nil {
		switch v := rawEph.(type) {
		case bool:
			ephemeralFilter = &v
		case string:
			low := strings.ToLower(v)
			if low == "true" || low == "1" {
				b := true
				ephemeralFilter = &b
			} else if low == "false" || low == "0" {
				b := false
				ephemeralFilter = &b
			} else {
				return nil, NewAgentApiError("invalid_input", "ephemeral must be a boolean")
			}
		default:
			return nil, NewAgentApiError("invalid_input", "ephemeral must be a boolean")
		}
	}

	rows, err := h.options.Store.ListSessions(ctx, agentIDFilter)
	if err != nil {
		return nil, err
	}

	includeArchived := false
	if rawInc, ok := payload["include_archived"]; ok && rawInc != nil {
		switch v := rawInc.(type) {
		case bool:
			includeArchived = v
		case string:
			low := strings.ToLower(strings.TrimSpace(v))
			includeArchived = low == "true" || low == "1"
		}
	}

	var filtered []map[string]any
	for _, r := range rows {
		if !includeArchived {
			if arch, _ := r["archived"].(bool); arch {
				continue
			}
		}
		if ephemeralFilter != nil {
			eph, _ := r["ephemeral"].(bool)
			if eph != *ephemeralFilter {
				continue
			}
		}
		filtered = append(filtered, r)
	}

	total := len(filtered)
	sliced := []map[string]any{}
	if offset < total {
		end := offset + limit
		if end > total {
			end = total
		}
		sliced = filtered[offset:end]
	}

	items := make([]map[string]any, len(sliced))
	for i, r := range sliced {
		items[i] = publicSession(r)
	}

	return map[string]any{
		"items":    items,
		"total":    total,
		"offset":   offset,
		"limit":    limit,
		"has_more": total > (offset + limit),
	}, nil
}

func (h *Handler) invokeSessionsSearch(ctx context.Context, payload map[string]any) (any, error) {
	q, _ := payload["q"].(string)
	if strings.TrimSpace(q) == "" {
		return nil, NewAgentApiError("invalid_input", "q is required")
	}
	needle := strings.ToLower(strings.TrimSpace(q))

	var agentIDFilter string
	if aid, ok := payload["agent_id"].(string); ok {
		agentIDFilter = aid
	}

	limit := 20
	if rawLimit, ok := payload["limit"]; ok && rawLimit != nil {
		n, err := toInt(rawLimit)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", "limit must be an integer")
		}
		limit = n
	}
	if limit < 1 {
		limit = 1
	} else if limit > 50 {
		limit = 50
	}

	rows, err := h.options.Store.ListSessions(ctx, agentIDFilter)
	if err != nil {
		return nil, err
	}

	var matched []map[string]any
	for _, r := range rows {
		hay := strings.ToLower(fmt.Sprintf("%v %v %v %v %v %v",
			r["title"], r["id"], r["agent_id"], r["workspace"], r["project_name"], r["source_id"]))
		if strings.Contains(hay, needle) {
			matched = append(matched, publicSession(r))
		}
	}

	total := len(matched)
	sliced := matched
	if len(sliced) > limit {
		sliced = sliced[:limit]
	}

	return map[string]any{
		"items":    sliced,
		"q":        strings.TrimSpace(q),
		"total":    total,
		"has_more": total > limit,
	}, nil
}

func (h *Handler) invokeSessionsRead(ctx context.Context, payload map[string]any) (any, error) {
	agentID, sessionID, err := parseSessionKey(payload)
	if err != nil {
		return nil, err
	}

	sess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || store.IsPrivateNoosphereSelfSession(sess) {
		return nil, NewAgentApiError("not_found", "Session was not found")
	}

	limit := 20
	if rawLimit, ok := payload["limit"]; ok && rawLimit != nil {
		n, err := toInt(rawLimit)
		if err != nil {
			return nil, NewAgentApiError("invalid_input", "limit must be an integer")
		}
		limit = n
	}
	if limit < 1 {
		limit = 1
	} else if limit > 50 {
		limit = 50
	}

	var beforeStr *string
	if b, ok := payload["before"].(string); ok && strings.TrimSpace(b) != "" {
		trimmed := strings.TrimSpace(b)
		beforeStr = &trimmed
	}

	items := []map[string]any{}
	var nextCursor any
	nativeRead := false
	nativeID, _ := sess["source_session_id"].(string)
	if nativeID == "" {
		nativeID = sessionID
	}
	connectionID, _ := sess["connection_id"].(string)
	source, _ := sess["source_id"].(string)
	if source == "" {
		source = agentID
	}
	agent, err := h.options.Store.GetAgent(ctx, agentID)
	if err != nil {
		return nil, err
	}
	kind, _ := agent["kind"].(string)

	controlState, _ := sess["control_state"].(string)

	// For external Hermes sessions, strictly use read-only QueryNative history without AttachSession
	if controlState == "external" && kind == "hermes" {
		b := ""
		if beforeStr != nil {
			b = *beforeStr
		}
		unboundItems, next, err := h.readHermesHistoryUnbound(ctx, sess, agent, nativeID, b, limit)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"session":     publicSession(sess),
			"items":       unboundItems,
			"next_cursor": next,
			"has_more":    next != nil && next != "",
			"count":       len(unboundItems),
		}, nil
	}

	// Reading from unbound cursor (e.g. Codex thread/items/list path)
	if beforeStr != nil && strings.HasPrefix(*beforeStr, unboundCursorPrefix) {
		unboundItems, next, err := h.readCodexHistoryUnbound(ctx, sess, agent, nativeID, *beforeStr, limit)
		if err != nil {
			return nil, NewAgentApiError("runtime_error", "Native history read failed: "+err.Error())
		}
		return map[string]any{
			"session":     publicSession(sess),
			"items":       unboundItems,
			"next_cursor": next,
			"has_more":    next != nil && next != "",
			"count":       len(unboundItems),
		}, nil
	}

	// Try reading via gRPC Runtime.GetHistoryPage if Client is present
	if h.options.Client != nil && h.options.Client.Runtime != nil {

		var reqBefore *sessiondv1.NullableString
		if beforeStr != nil {
			reqBefore = &sessiondv1.NullableString{State: &sessiondv1.NullableString_Value{Value: *beforeStr}}
		}
		ref := buildSessionRef(agentID, nativeID, connectionID)
		resp, rErr := h.options.Client.Runtime.GetHistoryPage(ctx, &sessiondv1.HistoryPageRequest{
			Session: ref,
			Limit:   uint32(limit),
			Before:  reqBefore,
		})
		if rErr != nil && (kind == "antigravity" || kind == "antigravity-ssh") && h.options.Client.Session != nil && (status.Code(rErr) == codes.NotFound || strings.Contains(rErr.Error(), "not owned")) {
			if target, tErr := h.resolveRuntimeTarget(ctx, agent); tErr == nil {
				attachReq := &sessiondv1.AttachSessionRequest{Session: ref, Target: target}
				if ws, ok := sess["workspace"].(string); ok && ws != "" {
					attachReq.Cwd = &ws
				}
				if receipt, aErr := h.options.Client.Session.AttachSession(ctx, attachReq); aErr == nil && receipt != nil && receipt.Attached {
					resp, rErr = h.options.Client.Runtime.GetHistoryPage(ctx, &sessiondv1.HistoryPageRequest{
						Session: ref,
						Limit:   uint32(limit),
						Before:  reqBefore,
					})
				}
			}
		}
		if rErr == nil && resp != nil {
			if resp.Session == nil || resp.Session.SessionId != ref.SessionId || resp.Session.GetAgentId() != ref.GetAgentId() || resp.Session.GetConnectionId() != ref.GetConnectionId() {
				return nil, NewAgentApiError("runtime_error", "Native history identity mismatch")
			}
			nativeRead = true
			for _, it := range resp.Items {
				if it != nil && it.Utf8Json != nil {
					var itemMap map[string]any
					decoder := json.NewDecoder(strings.NewReader(string(it.Utf8Json)))
					decoder.UseNumber()
					if err := decoder.Decode(&itemMap); err != nil {
						return nil, NewAgentApiError("runtime_error", "Invalid native history item")
					}
					for _, projected := range sessions.ProjectNativeHistoryItem(itemMap, agentID, sessionID, nativeID, source, kind) {
						items = append(items, publicMessage(projected))
					}
				}
			}
			if resp.NextCursor != nil && resp.NextCursor.GetValue() != "" {
				nextCursor = resp.NextCursor.GetValue()
			}
		} else {
			// Do NOT swallow identity mismatch errors
			if status.Code(rErr) == codes.FailedPrecondition && strings.Contains(rErr.Error(), "identity") {
				return nil, NewAgentApiError("runtime_error", "Native history identity mismatch: "+rErr.Error())
			}
			if kind == "codex" {
				b := ""
				if beforeStr != nil {
					b = *beforeStr
				}
				if unboundItems, next, readErr := h.readCodexHistoryUnbound(ctx, sess, agent, nativeID, b, limit); readErr == nil {
					items = unboundItems
					nextCursor = next
					nativeRead = true
				}
			}
		}
	}

	if !nativeRead {
		return nil, NewAgentApiError("runtime_error", "Native history is unavailable")
	}

	return map[string]any{
		"session":     publicSession(sess),
		"items":       items,
		"next_cursor": nextCursor,
		"has_more":    nextCursor != nil && nextCursor != "",
		"count":       len(items),
	}, nil
}

func (h *Handler) invokeAgentsList(ctx context.Context, payload map[string]any) (any, error) {
	agents, err := h.currentAgents(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]map[string]any, len(agents))
	for i, a := range agents {
		items[i] = publicAgent(a)
	}
	return map[string]any{"items": items}, nil
}

func (h *Handler) invokeMachinesList(ctx context.Context, payload map[string]any) (any, error) {
	local := map[string]any{
		"id":           "local",
		"kind":         "local",
		"display_name": "本机",
		"state":        "ready",
	}

	var remote []map[string]any
	conns, err := h.options.Store.ListSSHConnections(ctx)
	if err == nil {
		for _, row := range conns {
			settings, _ := row["settings"].(map[string]any)
			var host any
			if settings != nil {
				host = settings["host"]
			}
			remote = append(remote, map[string]any{
				"id":           row["id"],
				"kind":         "ssh",
				"display_name": row["display_name"],
				"state":        row["state"],
				"host":         host,
				"agent_id":     row["agent_id"],
			})
		}
	}

	items := []map[string]any{local}
	items = append(items, remote...)
	return map[string]any{"items": items}, nil
}

func isAbsoluteProjectWorkspace(ws string) bool {
	if ws == "" || strings.ContainsAny(ws, "\x00\r\n") {
		return false
	}
	if strings.HasPrefix(ws, "/") || strings.HasPrefix(ws, "\\\\") {
		return true
	}
	if len(ws) >= 3 &&
		((ws[0] >= 'a' && ws[0] <= 'z') || (ws[0] >= 'A' && ws[0] <= 'Z')) &&
		ws[1] == ':' &&
		(ws[2] == '/' || ws[2] == '\\') {
		return true
	}
	return false
}

func normalizeProjectWorkspaceKey(ws string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/"), "/")
	if norm == "" && strings.HasPrefix(strings.TrimSpace(ws), "/") {
		return "/"
	}
	if len(norm) >= 2 &&
		((norm[0] >= 'a' && norm[0] <= 'z') || (norm[0] >= 'A' && norm[0] <= 'Z')) &&
		norm[1] == ':' {
		return strings.ToLower(norm)
	}
	return norm
}

func isRootWorkspacePath(norm string) bool {
	if norm == "" || norm == "/" {
		return true
	}
	if len(norm) == 2 &&
		((norm[0] >= 'a' && norm[0] <= 'z') || (norm[0] >= 'A' && norm[0] <= 'Z')) &&
		norm[1] == ':' {
		return true
	}
	return false
}

func (h *Handler) invokeProjectsCreate(ctx context.Context, payload map[string]any) (any, error) {
	rawWS, _ := payload["workspace"].(string)
	ws := strings.TrimSpace(rawWS)
	if ws == "" {
		return nil, NewAgentApiError("invalid_input", "workspace is required")
	}
	if !isAbsoluteProjectWorkspace(ws) {
		return nil, NewAgentApiError("invalid_input", "workspace must be an absolute path")
	}

	rawName, _ := payload["name"].(string)
	explicitName := strings.TrimSpace(rawName)

	rawAgentID, _ := payload["agent_id"].(string)
	explicitAgentID := strings.TrimSpace(rawAgentID)

	rawConnID, _ := payload["connection_id"].(string)
	explicitConnID := strings.TrimSpace(rawConnID)

	createDir := false
	if rawCreateDir, exists := payload["create_dir"]; exists && rawCreateDir != nil {
		b, ok := rawCreateDir.(bool)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "create_dir must be a boolean")
		}
		createDir = b
	}

	var targetAgent map[string]any
	if explicitAgentID != "" {
		agent, err := h.options.Store.GetAgent(ctx, explicitAgentID)
		if err != nil {
			return nil, err
		}
		if agent == nil {
			return nil, NewAgentApiError("not_found", fmt.Sprintf("Agent '%s' was not found", explicitAgentID))
		}
		targetAgent = agent
	}

	// Resolve machine / connection_id:
	// 1. Explicit connection_id if supplied
	// 2. Explicit agent's connection_id if that agent is remote SSH
	// 3. Verified caller's connection_id (so WSL/SSH agents default to their own machine)
	// 4. "local"
	connID := explicitConnID
	if connID == "" && targetAgent != nil {
		if agentConn, _ := targetAgent["connection_id"].(string); strings.TrimSpace(agentConn) != "" {
			connID = strings.TrimSpace(agentConn)
		}
	}
	if connID == "" {
		if callerConn, _ := payload["caller_connection_id"].(string); strings.TrimSpace(callerConn) != "" {
			connID = strings.TrimSpace(callerConn)
		}
	}

	sourceID := "local"
	var connPtr any = nil
	if connID != "" && connID != "local" {
		conns, err := h.options.Store.ListSSHConnections(ctx)
		if err != nil {
			return nil, err
		}
		foundConn := false
		for _, c := range conns {
			if id, _ := c["id"].(string); id == connID {
				foundConn = true
				break
			}
		}
		if !foundConn {
			return nil, NewAgentApiError("not_found", fmt.Sprintf("Connection '%s' was not found", connID))
		}
		sourceID = connID
		connPtr = connID
	}

	agentID := explicitAgentID
	if agentID == "" {
		if callerAgent, _ := payload["caller_agent_id"].(string); strings.TrimSpace(callerAgent) != "" {
			agentID = strings.TrimSpace(callerAgent)
		}
	}
	if agentID == "" {
		agentID = "codex"
	}

	normWS := strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/")
	normKey := normalizeProjectWorkspaceKey(ws)
	folderName := normWS
	if idx := strings.LastIndex(normWS, "/"); idx >= 0 && idx+1 < len(normWS) {
		folderName = normWS[idx+1:]
	}
	if folderName == "" {
		folderName = ws
	}

	dirCreated := false
	if createDir {
		if sourceID != "local" {
			return nil, NewAgentApiError("invalid_input", "create_dir is only supported for local workspaces; create remote directories on the target machine first")
		}
		if isRootWorkspacePath(normKey) {
			return nil, NewAgentApiError("invalid_input", "create_dir cannot target a filesystem root")
		}
		if !filepath.IsAbs(ws) {
			return nil, NewAgentApiError("invalid_input", "create_dir requires a native absolute path for the local host OS")
		}
		info, statErr := os.Stat(ws)
		if statErr == nil {
			if !info.IsDir() {
				return nil, NewAgentApiError("invalid_input", "workspace path exists and is not a directory")
			}
		} else if os.IsNotExist(statErr) {
			if mkErr := os.MkdirAll(ws, 0o755); mkErr != nil {
				return nil, NewAgentApiError("internal_error", fmt.Sprintf("failed to create workspace directory: %v", mkErr))
			}
			dirCreated = true
		} else {
			return nil, NewAgentApiError("internal_error", fmt.Sprintf("failed to inspect workspace directory: %v", statErr))
		}
	}

	// Idempotent deduplication by (source_id, normalized workspace)
	existingList, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	var existing map[string]any
	for _, row := range existingList {
		rowSource, _ := row["source_id"].(string)
		rowWS, _ := row["workspace"].(string)
		if rowSource == sourceID && normalizeProjectWorkspaceKey(rowWS) == normKey {
			existing = row
			break
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if existing != nil {
		projectID, _ := existing["project_id"].(string)
		pName, _ := existing["project_name"].(string)
		if explicitName != "" {
			pName = explicitName
		} else if pName == "" {
			pName = folderName
		}
		keepAgentID, _ := existing["agent_id"].(string)
		if explicitAgentID != "" {
			keepAgentID = explicitAgentID
		} else if keepAgentID == "" {
			keepAgentID = agentID
		}
		projectData := map[string]any{
			"project_id":    projectID,
			"project_name":  pName,
			"workspace":     existing["workspace"],
			"source_id":     sourceID,
			"connection_id": connPtr,
			"agent_id":      keepAgentID,
			"profile_name":  existing["profile_name"],
			"session_count": existing["session_count"],
			"updated_at":    now,
		}
		canonical, err := h.options.Store.UpsertProject(ctx, projectData)
		if err != nil {
			return nil, err
		}
		if _, tagErr := h.applyProjectTagsFromPayload(ctx, canonical, payload); tagErr != nil {
			return nil, tagErr
		}
		if h.options.Publisher != nil {
			_ = h.options.Publisher.Publish(ctx, "project.upsert", canonical)
		}
		return map[string]any{
			"ok":          true,
			"created":     false,
			"dir_created": dirCreated,
			"project":     canonical,
		}, nil
	}

	pName := explicitName
	if pName == "" {
		pName = folderName
	}
	idBytes := make([]byte, 16)
	_, _ = rand.Read(idBytes)
	projectID := hex.EncodeToString(idBytes)
	projectData := map[string]any{
		"project_id":    projectID,
		"project_name":  pName,
		"workspace":     ws,
		"source_id":     sourceID,
		"connection_id": connPtr,
		"agent_id":      agentID,
		"session_count": 0,
		"updated_at":    now,
	}
	canonical, err := h.options.Store.UpsertProject(ctx, projectData)
	if err != nil {
		return nil, err
	}
	if _, tagErr := h.applyProjectTagsFromPayload(ctx, canonical, payload); tagErr != nil {
		return nil, tagErr
	}
	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "project.upsert", canonical)
	}
	return map[string]any{
		"ok":          true,
		"created":     true,
		"dir_created": dirCreated,
		"project":     canonical,
	}, nil
}

func projectLocationScope(sourceID, connID string) string {
	c := strings.TrimSpace(connID)
	if c != "" && c != "local" {
		return c
	}
	s := strings.TrimSpace(sourceID)
	if s == "" || s == "local" || strings.HasPrefix(s, "local-") || strings.HasPrefix(s, "hermes-local-") {
		return "local"
	}
	switch s {
	case "codex", "hermes", "antigravity", "grok":
		return "local"
	}
	return s
}

func (h *Handler) invokeProjectsRename(ctx context.Context, payload map[string]any) (any, error) {
	rawName, _ := payload["name"].(string)
	newName := strings.TrimSpace(rawName)
	if newName == "" {
		return nil, NewAgentApiError("invalid_input", "name is required")
	}
	if len(newName) > 256 || strings.ContainsAny(newName, "\x00\r\n") {
		return nil, NewAgentApiError("invalid_input", "invalid project name")
	}

	rawKey, _ := payload["project_key"].(string)
	projectKey := strings.TrimSpace(rawKey)
	rawPID, _ := payload["project_id"].(string)
	projectID := strings.TrimSpace(rawPID)
	rawSource, _ := payload["source_id"].(string)
	sourceID := strings.TrimSpace(rawSource)
	rawConn, _ := payload["connection_id"].(string)
	connID := strings.TrimSpace(rawConn)
	rawAgent, _ := payload["agent_id"].(string)
	agentID := strings.TrimSpace(rawAgent)
	rawWS, _ := payload["workspace"].(string)
	ws := strings.TrimSpace(rawWS)

	if strings.HasPrefix(projectKey, "workspace:") {
		rest := strings.TrimPrefix(projectKey, "workspace:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			loc := strings.TrimSpace(parts[0])
			loc = strings.TrimPrefix(loc, "connection:")
			loc = strings.TrimPrefix(loc, "source:")
			if connID == "" && sourceID == "" && loc != "" && loc != "local" {
				connID = loc
				sourceID = loc
			}
			if ws == "" {
				ws = strings.TrimSpace(parts[1])
			}
		}
	} else if strings.HasPrefix(projectKey, "project:") {
		rest := strings.TrimPrefix(projectKey, "project:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			if sourceID == "" {
				sourceID = parts[0]
			}
			if projectID == "" {
				projectID = parts[1]
			}
		}
	}

	if projectKey == "" && projectID == "" && ws == "" {
		return nil, NewAgentApiError("invalid_input", "project_key, project_id, or workspace is required")
	}

	// Default scope to caller's connection_id when matching by workspace without an explicit connection_id
	if connID == "" && sourceID == "" && projectKey == "" && ws != "" {
		if callerConn, _ := payload["caller_connection_id"].(string); strings.TrimSpace(callerConn) != "" {
			connID = strings.TrimSpace(callerConn)
		}
	}

	if connID != "" && connID != "local" {
		conns, err := h.options.Store.ListSSHConnections(ctx)
		if err != nil {
			return nil, err
		}
		foundConn := false
		for _, c := range conns {
			if id, _ := c["id"].(string); id == connID {
				foundConn = true
				break
			}
		}
		if !foundConn {
			return nil, NewAgentApiError("not_found", fmt.Sprintf("Connection '%s' was not found", connID))
		}
	}

	allProjects, err := h.options.Store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}

	normWS := normalizeProjectWorkspaceKey(ws)
	hasScopeFilter := connID != "" || sourceID != ""
	wantScope := projectLocationScope(sourceID, connID)

	matched := make([]map[string]any, 0)
	seenIDs := map[string]bool{}
	addMatch := func(row map[string]any) {
		id, _ := row["id"].(string)
		if id != "" && !seenIDs[id] {
			seenIDs[id] = true
			matched = append(matched, row)
		}
	}

	for _, p := range allProjects {
		pIDKey, _ := p["id"].(string)
		pShortID, _ := p["project_id"].(string)
		pSource, _ := p["source_id"].(string)
		pConn, _ := p["connection_id"].(string)
		pWS, _ := p["workspace"].(string)

		if projectKey != "" && pIDKey == projectKey {
			addMatch(p)
			continue
		}
		if projectID != "" && pShortID == projectID {
			if !hasScopeFilter || projectLocationScope(pSource, pConn) == wantScope {
				addMatch(p)
				continue
			}
		}
		if normWS != "" && normalizeProjectWorkspaceKey(pWS) == normWS {
			if !hasScopeFilter || projectLocationScope(pSource, pConn) == wantScope {
				addMatch(p)
			}
		}
	}

	if !hasScopeFilter && projectKey == "" && len(matched) > 1 {
		s0, _ := matched[0]["source_id"].(string)
		c0, _ := matched[0]["connection_id"].(string)
		firstScope := projectLocationScope(s0, c0)
		for _, p := range matched[1:] {
			ps, _ := p["source_id"].(string)
			pc, _ := p["connection_id"].(string)
			if projectLocationScope(ps, pc) != firstScope {
				return nil, NewAgentApiError("conflict", "project identity is ambiguous across machines; provide project_key or connection_id")
			}
		}
	}

	if len(matched) > 0 {
		p0 := matched[0]
		s0, _ := p0["source_id"].(string)
		c0, _ := p0["connection_id"].(string)
		w0, _ := p0["workspace"].(string)
		primaryScope := projectLocationScope(s0, c0)
		primaryWS := normalizeProjectWorkspaceKey(w0)
		if primaryWS != "" {
			for _, p := range allProjects {
				ps, _ := p["source_id"].(string)
				pc, _ := p["connection_id"].(string)
				pw, _ := p["workspace"].(string)
				if normalizeProjectWorkspaceKey(pw) == primaryWS && projectLocationScope(ps, pc) == primaryScope {
					addMatch(p)
				}
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	updatedRows := make([]map[string]any, 0, len(matched)+1)

	if len(matched) == 0 {
		if ws == "" {
			return nil, NewAgentApiError("not_found", "project not found")
		}
		if !isAbsoluteProjectWorkspace(ws) {
			return nil, NewAgentApiError("invalid_input", "workspace must be an absolute path")
		}
		effSource := "local"
		var effConn any = nil
		if connID != "" && connID != "local" {
			effSource = connID
			effConn = connID
		} else if sourceID != "" && sourceID != "local" {
			effSource = sourceID
			if !strings.HasPrefix(sourceID, "local-") {
				effConn = sourceID
			}
		}
		effAgent := agentID
		if effAgent == "" {
			if callerAgent, _ := payload["caller_agent_id"].(string); strings.TrimSpace(callerAgent) != "" {
				effAgent = strings.TrimSpace(callerAgent)
			}
		}
		if effAgent == "" {
			effAgent = "codex"
		}
		idBytes := make([]byte, 16)
		_, _ = rand.Read(idBytes)
		projectData := map[string]any{
			"project_id":    hex.EncodeToString(idBytes),
			"project_name":  newName,
			"workspace":     ws,
			"source_id":     effSource,
			"connection_id": effConn,
			"agent_id":      effAgent,
			"session_count": 0,
			"updated_at":    now,
		}
		canonical, err := h.options.Store.UpsertProject(ctx, projectData)
		if err != nil {
			return nil, err
		}
		if h.options.Publisher != nil {
			_ = h.options.Publisher.Publish(ctx, "project.upsert", canonical)
		}
		cConn, _ := canonical["connection_id"].(string)
		cPID, _ := canonical["project_id"].(string)
		_, _ = h.options.Store.UpdateSessionsProjectName(ctx, effSource, cConn, cPID, ws, newName)
		updatedRows = append(updatedRows, canonical)
	} else {
		for _, p := range matched {
			projectData := map[string]any{
				"project_id":    p["project_id"],
				"project_name":  newName,
				"workspace":     p["workspace"],
				"source_id":     p["source_id"],
				"connection_id": p["connection_id"],
				"agent_id":      p["agent_id"],
				"profile_name":  p["profile_name"],
				"session_count": p["session_count"],
				"updated_at":    now,
			}
			canonical, err := h.options.Store.UpsertProject(ctx, projectData)
			if err != nil {
				return nil, err
			}
			if h.options.Publisher != nil {
				_ = h.options.Publisher.Publish(ctx, "project.upsert", canonical)
			}
			cSource, _ := canonical["source_id"].(string)
			cConn, _ := canonical["connection_id"].(string)
			cPID, _ := canonical["project_id"].(string)
			cWS, _ := canonical["workspace"].(string)
			_, _ = h.options.Store.UpdateSessionsProjectName(ctx, cSource, cConn, cPID, cWS, newName)
			updatedRows = append(updatedRows, canonical)
		}
	}

	return map[string]any{
		"ok":       true,
		"project":  updatedRows[0],
		"projects": updatedRows,
	}, nil
}

func (h *Handler) invokeSessionsCreate(ctx context.Context, payload map[string]any) (any, error) {
	rawAid, _ := payload["agent_id"].(string)
	agentID := strings.TrimSpace(rawAid)

	rawWorkspace, _ := payload["workspace"].(string)
	projectRef := strings.TrimSpace(payloadString(payload, "project"))
	if projectRef == "" {
		projectRef = strings.TrimSpace(payloadString(payload, "project_key"))
	}
	initialPrompt, _ := payload["prompt"].(string)
	allowNonMasked := false
	if rawAllow, exists := payload["allow_non_masked"]; exists && rawAllow != nil {
		b, ok := parseLooseBool(rawAllow)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "allow_non_masked must be a boolean")
		}
		allowNonMasked = b
	}
	noSharedProfile := false
	if rawNoProf, exists := payload["no_shared_profile"]; exists && rawNoProf != nil {
		b, ok := parseLooseBool(rawNoProf)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "no_shared_profile must be a boolean")
		}
		noSharedProfile = b
	}
	var attachPaths []string
	if rawAttach, exists := payload["attach_paths"]; exists && rawAttach != nil {
		parsedAttach, aErr := parseStringListValue(rawAttach, "attach_paths")
		if aErr != nil {
			return nil, NewAgentApiError("invalid_input", aErr.Error())
		}
		attachPaths = parsedAttach
	}

	var agent map[string]any
	if agentID != "" {
		var err error
		agent, err = h.options.Store.GetAgent(ctx, agentID)
		if err != nil {
			return nil, err
		}
		if agent == nil {
			return nil, NewAgentApiError("not_found", fmt.Sprintf("Agent '%s' was not found", agentID))
		}
	}

	callerAid, _ := payload["caller_agent_id"].(string)
	callerConn, _ := payload["caller_connection_id"].(string)
	targetModel, _ := payload["model"].(string)
	govRes, routedAgent, routedID, govErr := h.evaluateDelegationGovernance(
		ctx,
		projectRef,
		agent,
		targetModel,
		callerAid,
		callerConn,
		rawWorkspace,
		initialPrompt,
		attachPaths,
		allowNonMasked,
		noSharedProfile,
	)
	if govErr != nil {
		return nil, govErr
	}
	if agentID == "" {
		if routedAgent == nil || routedID == "" {
			return nil, NewAgentApiError("invalid_input", "agent_id is required")
		}
		agent = routedAgent
		agentID = routedID
	}

	title, _ := payload["title"].(string)
	if title == "" {
		title = "新会话"
	}
	resolvedProjID, resolvedProjName, workspace, projErr := h.resolveSessionProject(ctx, projectRef, agent, rawWorkspace)
	if projErr != nil {
		return nil, projErr
	}
	if workspace == "" && !connections.IsRemoteAgent(agent) {
		workspace = h.options.DefaultWorkspace
	}
	if workspace == "" && !connections.IsRemoteAgent(agent) {
		return nil, NewAgentApiError("invalid_input", "workspace is required and no default workspace configured")
	}
	if workspace != rawWorkspace {
		govRes2, _, _, govErr2 := h.evaluateDelegationGovernance(
			ctx,
			projectRef,
			agent,
			targetModel,
			callerAid,
			callerConn,
			workspace,
			initialPrompt,
			attachPaths,
			allowNonMasked,
			noSharedProfile,
		)
		if govErr2 != nil {
			return nil, govErr2
		}
		autoRouted := govRes.AutoRoutedAgent
		govRes = govRes2
		govRes.AutoRoutedAgent = autoRouted
	}

	var parentAid, parentSid string
	if parentKey, ok := payload["parent_key"].(string); ok && strings.Contains(parentKey, "::") {
		parts := strings.SplitN(parentKey, "::", 2)
		parentAid, parentSid = parts[0], parts[1]
	} else {
		parentAid, _ = payload["parent_agent_id"].(string)
		parentSid, _ = payload["parent_session_id"].(string)
	}

	ephemeral := false
	if rawEph, ok := payload["ephemeral"]; ok && rawEph != nil {
		switch v := rawEph.(type) {
		case bool:
			ephemeral = v
		case string:
			low := strings.ToLower(v)
			ephemeral = (low == "true" || low == "1")
		}
	}

	sid := ""
	sourceSessionID := ""
	status := "idle"
	controlState := "owned"

	if h.options.Client != nil && h.options.Client.Session != nil {
		target, rErr := h.resolveRuntimeTarget(ctx, agent)
		if rErr != nil {
			return nil, NewAgentApiError("runtime_error", rErr.Error())
		}
		if target.Ssh != nil {
			workspace = connections.RemoteWorkspace(workspace, target.Ssh.GetWorkspace())
			if workspace == "" {
				return nil, NewAgentApiError("invalid_input", "an absolute SSH workspace path is required")
			}
		}
		createReq := &sessiondv1.CreateSessionRequest{
			Meta:   newCommandMeta("", ""),
			Target: target,
		}
		var pSidPtr *string
		if parentSid != "" {
			pSidPtr = &parentSid
		}
		kind, _ := agent["kind"].(string)
		switch strings.ToLower(strings.TrimSpace(kind)) {
		case "codex", "codex-ssh":
			createReq.Options = &sessiondv1.CreateSessionRequest_Codex{
				Codex: &sessiondv1.CodexCreateOptions{
					Cwd:             workspace,
					ParentSessionId: pSidPtr,
				},
			}
		case "hermes", "ssh":
			createReq.Options = &sessiondv1.CreateSessionRequest_Hermes{
				Hermes: &sessiondv1.HermesCreateOptions{
					ParentSessionId: pSidPtr,
				},
			}
		case "antigravity", "antigravity-ssh":
			nativeParent := pSidPtr
			if parentAid != "" && parentAid != agentID {
				nativeParent = nil
			}
			createReq.Options = &sessiondv1.CreateSessionRequest_Antigravity{Antigravity: &sessiondv1.AntigravityCreateOptions{Cwd: workspace, ParentSessionId: nativeParent}}
		case "grok", "grok-ssh":
			createReq.Options = &sessiondv1.CreateSessionRequest_Grok{
				Grok: &sessiondv1.GrokCreateOptions{
					Cwd: workspace,
				},
			}
		}

		receipt, cErr := h.options.Client.Session.CreateSession(ctx, createReq)
		if cErr != nil {
			return nil, NewAgentApiError("command_rejected", cErr.Error())
		}
		if receipt == nil || receipt.OperationState != sessiondv1.OperationState_OPERATION_STATE_COMPLETED || receipt.GetCompleted() == nil || receipt.Session == nil || receipt.Session.SessionId == "" {
			return nil, NewAgentApiError("command_rejected", "daemon rejected session creation")
		}
		if receipt.Session.AgentId != nil && *receipt.Session.AgentId != "" && *receipt.Session.AgentId != agentID {
			return nil, NewAgentApiError("command_rejected", fmt.Sprintf("daemon returned foreign agent_id '%s' for requested '%s'", *receipt.Session.AgentId, agentID))
		}
		sid = receipt.Session.SessionId
		sourceSessionID = sid
		switch receipt.Status {
		case sessiondv1.SessionStatus_SESSION_STATUS_RUNNING:
			status = "running"
		case sessiondv1.SessionStatus_SESSION_STATUS_IDLE:
			status = "idle"
		case sessiondv1.SessionStatus_SESSION_STATUS_WAITING_APPROVAL:
			status = "waiting_approval"
		case sessiondv1.SessionStatus_SESSION_STATUS_ERROR:
			status = "error"
		default:
			return nil, NewAgentApiError("runtime_error", fmt.Sprintf("unknown daemon session status: %v", receipt.Status))
		}
	} else {
		return nil, NewAgentApiError("unavailable", "daemon client is required for session creation")
	}

	sourceID, _ := agent["source_id"].(string)
	if sourceID == "" {
		sourceID = agentID
	}

	connID, _ := agent["connection_id"].(string)
	kind, _ := agent["kind"].(string)

	sessData := map[string]any{
		"id":                sid,
		"agent_id":          agentID,
		"title":             title,
		"workspace":         workspace,
		"status":            status,
		"source_id":         sourceID,
		"connection_id":     connID,
		"native_kind":       kind,
		"source_session_id": sourceSessionID,
		"history_state":     "available",
		"control_state":     controlState,
		"updated_at":        time.Now().UTC().Format(time.RFC3339Nano),
		"ephemeral":         ephemeral,
	}

	if parentSid != "" {
		sessData["parent_session_id"] = parentSid
		sessData["handoff_from_session_id"] = parentSid
	}
	if parentAid != "" {
		sessData["parent_agent_id"] = parentAid
		sessData["handoff_from_agent_id"] = parentAid
	}
	if resolvedProjID != "" {
		sessData["project_id"] = resolvedProjID
	}
	if resolvedProjName != "" {
		sessData["project_name"] = resolvedProjName
	}

	canonical, err := h.options.Store.UpsertSession(ctx, sessData)
	if err != nil {
		return nil, err
	}

	sessionNamespace := fmt.Sprintf("session:%s::%s", agentID, sid)
	if parentSid != "" {
		rootAid := parentAid
		if rootAid == "" {
			rootAid = agentID
		}
		rootSid := parentSid
		visited := make(map[string]bool)
		for {
			rk := rootAid + "::" + rootSid
			if visited[rk] {
				break
			}
			visited[rk] = true
			parent, _ := h.options.Store.GetSession(ctx, rootAid, rootSid)
			if parent == nil || parent["parent_session_id"] == nil || parent["parent_session_id"] == "" {
				break
			}
			pAid, _ := parent["parent_agent_id"].(string)
			if pAid != "" {
				rootAid = pAid
			}
			rootSid, _ = parent["parent_session_id"].(string)
		}
		sessionNamespace = fmt.Sprintf("swarm:%s::%s", rootAid, rootSid)
		_ = h.options.Store.SetPreference(ctx, fmt.Sprintf("blackboard_scope:%s::%s", rootAid, rootSid), sessionNamespace, true)
		if parentAid != "" {
			_ = h.options.Store.SetPreference(ctx, fmt.Sprintf("blackboard_scope:%s::%s", parentAid, parentSid), sessionNamespace, true)
		}
	}
	_ = h.options.Store.SetPreference(ctx, fmt.Sprintf("blackboard_scope:%s::%s", agentID, sid), sessionNamespace, true)

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "session.upsert", canonical)
	}

	childKey := agentID + "::" + sid
	resp := map[string]any{
		"session":         publicSession(canonical),
		"sensitivity":     govRes.Sensitivity.Level,
		"hit_sensitivity": govRes.Sensitivity.Hit,
	}
	if len(govRes.Sensitivity.MatchedRules) > 0 {
		resp["matched_sensitivity_rules"] = govRes.Sensitivity.MatchedRules
	}
	if govRes.AutoRoutedAgent {
		resp["auto_routed_agent"] = true
	}
	if strings.TrimSpace(initialPrompt) != "" {
		sendText := govRes.EffectivePrompt
		if strings.TrimSpace(sendText) == "" {
			sendText = initialPrompt
		}
		if sendErr := h.Send(ctx, childKey, sendText); sendErr != nil {
			resp["initial_prompt_error"] = sendErr.Error()
		} else {
			resp["initial_prompt_sent"] = true
		}
		if govRes.SharedProfileInjected {
			resp["shared_profile_injected"] = true
			resp["shared_profile_paths"] = govRes.SharedProfilePaths
		}
	} else if govRes.SharedProfileInjected && strings.TrimSpace(govRes.EffectivePrompt) != "" {
		h.storePendingSharedProfile(childKey, govRes.EffectivePrompt, govRes.SharedProfilePaths)
		resp["shared_profile_pending"] = true
		resp["shared_profile_paths"] = govRes.SharedProfilePaths
	}
	if len(govRes.SharedProfileWarnings) > 0 {
		resp["shared_profile_warnings"] = govRes.SharedProfileWarnings
	}

	return resp, nil
}

func (h *Handler) invokeSessionsDelete(ctx context.Context, payload map[string]any) (any, error) {
	var targets [][2]string
	if rawKeys, ok := payload["keys"].([]any); ok {
		for _, k := range rawKeys {
			if str, ok := k.(string); ok && strings.Contains(str, "::") {
				parts := strings.SplitN(str, "::", 2)
				targets = append(targets, [2]string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])})
			}
		}
	} else if payload["key"] != nil || (payload["agent_id"] != nil && payload["session_id"] != nil) {
		aid, sid, err := parseSessionKey(payload)
		if err != nil {
			return nil, err
		}
		targets = append(targets, [2]string{aid, sid})
	} else {
		return nil, NewAgentApiError("invalid_input", "key, keys, or agent_id+session_id is required")
	}

	var deleted []map[string]any
	var failed []map[string]any

	for _, target := range targets {
		aid, sid := target[0], target[1]
		if aid == "" || sid == "" {
			continue
		}
		existing, err := h.options.Store.GetSession(ctx, aid, sid)
		if err != nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": err.Error()})
			continue
		}
		if existing == nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": "not_found"})
			continue
		}

		// Daemon client is required for native session deletion
		if h.options.Client == nil || h.options.Client.Session == nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": "unavailable: daemon client is required for session deletion"})
			continue
		}
		connID, _ := existing["connection_id"].(string)
		ref := buildSessionRef(aid, sid, connID)
		if agent, aErr := h.options.Store.GetAgent(ctx, aid); aErr == nil && agent != nil {
			k, _ := agent["kind"].(string)
			if k == "antigravity" || k == "antigravity-ssh" {
				if target, tErr := h.resolveRuntimeTarget(ctx, agent); tErr == nil {
					attachReq := &sessiondv1.AttachSessionRequest{Session: ref, Target: target}
					if ws, ok := existing["workspace"].(string); ok && ws != "" {
						attachReq.Cwd = &ws
					}
					_, _ = h.options.Client.Session.AttachSession(ctx, attachReq)
				}
			}
		}
		delReceipt, delErr := h.options.Client.Session.DeleteSession(ctx, &sessiondv1.DeleteSessionRequest{
			Meta:    newCommandMeta("", ""),
			Session: ref,
		})
		if delErr != nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": delErr.Error()})
			continue
		}
		if delReceipt == nil || delReceipt.OperationState != sessiondv1.OperationState_OPERATION_STATE_COMPLETED || delReceipt.GetCompleted() == nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": "deletion rejected or uncertain by runtime daemon"})
			continue
		}

		ok, dErr := h.options.Store.DeleteSession(ctx, aid, sid)
		if dErr != nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": dErr.Error()})
		} else if ok {
			deleted = append(deleted, map[string]any{"agent_id": aid, "session_id": sid, "key": aid + "::" + sid})
			if h.options.Publisher != nil {
				_ = h.options.Publisher.Publish(ctx, "session.delete", map[string]any{
					"agent_id":   aid,
					"session_id": sid,
					"id":         sid,
				})
			}
		} else {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "error": "delete_failed"})
		}
	}

	return map[string]any{
		"ok":      len(failed) == 0,
		"deleted": deleted,
		"failed":  failed,
		"count":   len(deleted),
	}, nil
}

func parseBatchSessionTargets(payload map[string]any) ([][2]string, error) {
	var targets [][2]string
	if rawKeys, ok := payload["keys"].([]any); ok {
		for _, k := range rawKeys {
			if str, ok := k.(string); ok && strings.Contains(str, "::") {
				parts := strings.SplitN(str, "::", 2)
				aid, sid := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				if aid != "" && sid != "" {
					targets = append(targets, [2]string{aid, sid})
				}
			}
		}
	} else if rawKeysStr, ok := payload["keys"].([]string); ok {
		for _, str := range rawKeysStr {
			if strings.Contains(str, "::") {
				parts := strings.SplitN(str, "::", 2)
				aid, sid := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				if aid != "" && sid != "" {
					targets = append(targets, [2]string{aid, sid})
				}
			}
		}
	} else if payload["key"] != nil || (payload["agent_id"] != nil && payload["session_id"] != nil) {
		aid, sid, err := parseSessionKey(payload)
		if err != nil {
			return nil, err
		}
		targets = append(targets, [2]string{aid, sid})
	} else {
		return nil, NewAgentApiError("invalid_input", "key, keys, or agent_id+session_id is required")
	}
	if len(targets) == 0 {
		return nil, NewAgentApiError("invalid_input", "at least one valid session key (agent_id::session_id) is required")
	}
	return targets, nil
}

func (h *Handler) invokeSessionsArchive(ctx context.Context, payload map[string]any) (any, error) {
	targets, err := parseBatchSessionTargets(payload)
	if err != nil {
		return nil, err
	}

	var archived []map[string]any
	var failed []map[string]any

	for _, target := range targets {
		aid, sid := target[0], target[1]
		var updated map[string]any
		var workerClosed bool
		var aErr error

		if h.options.SessionArchiver != nil {
			updated, workerClosed, aErr = h.options.SessionArchiver(ctx, aid, sid)
		} else {
			existing, getErr := h.options.Store.GetSession(ctx, aid, sid)
			if getErr != nil {
				aErr = getErr
			} else if existing == nil {
				aErr = errors.New("not_found")
			} else if st, _ := existing["status"].(string); st == "running" || st == "waiting_approval" {
				aErr = errors.New("请先等待会话结束或停止后再归档")
			} else {
				if h.options.Client != nil && h.options.Client.Session != nil {
					if cs, _ := existing["control_state"].(string); cs == "owned" {
						nativeID, _ := existing["source_session_id"].(string)
						if nativeID == "" {
							nativeID = sid
						}
						connID, _ := existing["connection_id"].(string)
						closeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
						receipt, closeErr := h.options.Client.Session.CloseSession(closeCtx, &sessiondv1.CloseSessionRequest{
							Meta:    newCommandMeta("", ""),
							Session: buildSessionRef(aid, nativeID, connID),
						})
						cancel()
						if closeErr == nil && receipt != nil && receipt.OperationState == sessiondv1.OperationState_OPERATION_STATE_COMPLETED {
							workerClosed = true
						}
					}
				}
				updated, aErr = h.options.Store.UpdateSession(ctx, aid, sid, map[string]any{
					"archived":    true,
					"archived_at": time.Now().UTC().Format(time.RFC3339Nano),
				})
				if aErr == nil && updated != nil {
					if paused, pErr := h.options.Store.PauseArchivedSessionSchedules(ctx, aid, sid); pErr == nil {
						for _, sched := range paused {
							h.publishAgentScheduleUpsert(ctx, sched)
						}
					}
					if h.options.Publisher != nil {
						_ = h.options.Publisher.Publish(ctx, "session.upsert", updated)
					}
				}
			}
		}

		if aErr != nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "key": aid + "::" + sid, "error": aErr.Error()})
			continue
		}
		archived = append(archived, map[string]any{
			"agent_id":      aid,
			"session_id":    sid,
			"key":           aid + "::" + sid,
			"title":         updated["title"],
			"worker_closed": workerClosed,
			"archived_at":   updated["archived_at"],
		})
	}

	return map[string]any{
		"ok":       len(failed) == 0,
		"archived": archived,
		"failed":   failed,
		"count":    len(archived),
	}, nil
}

func (h *Handler) invokeSessionsUnarchive(ctx context.Context, payload map[string]any) (any, error) {
	targets, err := parseBatchSessionTargets(payload)
	if err != nil {
		return nil, err
	}

	var unarchived []map[string]any
	var failed []map[string]any

	for _, target := range targets {
		aid, sid := target[0], target[1]
		var updated map[string]any
		var uErr error

		if h.options.SessionUnarchiver != nil {
			updated, uErr = h.options.SessionUnarchiver(ctx, aid, sid)
		} else {
			existing, getErr := h.options.Store.GetSession(ctx, aid, sid)
			if getErr != nil {
				uErr = getErr
			} else if existing == nil {
				uErr = errors.New("not_found")
			} else {
				updated, uErr = h.options.Store.UpdateSession(ctx, aid, sid, map[string]any{
					"archived":    false,
					"archived_at": nil,
				})
				if uErr == nil && updated != nil && h.options.Publisher != nil {
					_ = h.options.Publisher.Publish(ctx, "session.upsert", updated)
				}
			}
		}

		if uErr != nil {
			failed = append(failed, map[string]any{"agent_id": aid, "session_id": sid, "key": aid + "::" + sid, "error": uErr.Error()})
			continue
		}
		unarchived = append(unarchived, map[string]any{
			"agent_id":   aid,
			"session_id": sid,
			"key":        aid + "::" + sid,
			"title":      updated["title"],
		})
	}

	return map[string]any{
		"ok":         len(failed) == 0,
		"unarchived": unarchived,
		"failed":     failed,
		"count":      len(unarchived),
	}, nil
}

func (h *Handler) invokeSessionsHandoff(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.SessionHandoff == nil {
		return nil, NewAgentApiError("handoff_unavailable", "session handoff handler is not configured")
	}
	var aid, sid string
	if rawKey, ok := payload["key"].(string); ok && strings.TrimSpace(rawKey) != "" {
		trimmed := strings.TrimSpace(rawKey)
		if !strings.Contains(trimmed, "::") {
			return nil, NewAgentApiError("invalid_input", "key must be in agent_id::session_id format")
		}
		parts := strings.SplitN(trimmed, "::", 2)
		aid, sid = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if aid == "" || sid == "" {
			return nil, NewAgentApiError("invalid_input", "key must be in agent_id::session_id format")
		}
	} else {
		if v, ok := payload["source_agent_id"].(string); ok && strings.TrimSpace(v) != "" {
			aid = strings.TrimSpace(v)
		} else if v, ok := payload["agent_id"].(string); ok {
			aid = strings.TrimSpace(v)
		}
		if v, ok := payload["source_session_id"].(string); ok && strings.TrimSpace(v) != "" {
			sid = strings.TrimSpace(v)
		} else if v, ok := payload["session_id"].(string); ok {
			sid = strings.TrimSpace(v)
		}
	}
	if aid == "" || sid == "" {
		return nil, NewAgentApiError("invalid_input", "key (agent_id::session_id) or agent_id+session_id is required")
	}

	req := map[string]any{
		"source_agent_id":   aid,
		"source_session_id": sid,
	}
	for _, field := range []string{"target_agent_id", "provider", "model", "effort", "operation_id"} {
		if v, ok := payload[field].(string); ok && strings.TrimSpace(v) != "" {
			req[field] = strings.TrimSpace(v)
		}
	}
	for _, field := range []string{"archive_source", "migrate_schedules"} {
		if raw, exists := payload[field]; exists && raw != nil {
			b, ok := raw.(bool)
			if !ok {
				return nil, NewAgentApiError("invalid_input", fmt.Sprintf("%s must be a boolean", field))
			}
			req[field] = b
		}
	}

	res, err := h.options.SessionHandoff(ctx, req)
	if err != nil {
		return nil, NewAgentApiError("handoff_failed", err.Error())
	}
	return res, nil
}

func (h *Handler) invokeSessionsTree(ctx context.Context, payload map[string]any) (any, error) {
	rootKey, _ := payload["key"].(string)

	rows, err := h.options.Store.ListSessions(ctx, "")
	if err != nil {
		return nil, err
	}

	sessions := make([]map[string]any, len(rows))
	byKey := make(map[string]map[string]any, len(rows))
	childrenMap := make(map[string][]map[string]any)

	for i, r := range rows {
		pub := publicSession(r)
		sessions[i] = pub
		k, _ := pub["key"].(string)
		byKey[k] = pub
	}

	for _, s := range sessions {
		if delPkey, ok := s["delegation_parent_session_key"].(string); ok && delPkey != "" {
			childrenMap[delPkey] = append(childrenMap[delPkey], s)
		}
	}

	var attachChildren func(node map[string]any, depth int) map[string]any
	attachChildren = func(node map[string]any, depth int) map[string]any {
		k, _ := node["key"].(string)
		children := childrenMap[k]
		var subNodes []map[string]any
		if depth < 10 {
			for _, c := range children {
				copyC := make(map[string]any, len(c))
				for ck, cv := range c {
					copyC[ck] = cv
				}
				subNodes = append(subNodes, attachChildren(copyC, depth+1))
			}
		}
		if subNodes == nil {
			subNodes = []map[string]any{}
		}
		node["children"] = subNodes
		node["satellite_count"] = len(children)
		return node
	}

	if rootKey != "" {
		root, exists := byKey[rootKey]
		if !exists {
			return nil, NewAgentApiError("not_found", fmt.Sprintf("Session '%s' was not found", rootKey))
		}
		copyRoot := make(map[string]any, len(root))
		for k, v := range root {
			copyRoot[k] = v
		}
		return map[string]any{
			"ok":   true,
			"tree": attachChildren(copyRoot, 0),
		}, nil
	}

	var roots []map[string]any
	for _, s := range sessions {
		delPkey, _ := s["delegation_parent_session_key"].(string)
		if delPkey == "" || byKey[delPkey] == nil {
			roots = append(roots, s)
		}
	}

	var trees []map[string]any
	var swarmTrees []map[string]any
	for _, r := range roots {
		copyR := make(map[string]any, len(r))
		for k, v := range r {
			copyR[k] = v
		}
		tree := attachChildren(copyR, 0)
		trees = append(trees, tree)
		if sat, ok := tree["satellite_count"].(int); ok && sat > 0 {
			swarmTrees = append(swarmTrees, tree)
		}
	}

	return map[string]any{
		"ok":          true,
		"trees":       trees,
		"swarm_trees": swarmTrees,
		"total_trees": len(trees),
		"swarm_count": len(swarmTrees),
	}, nil
}

func (h *Handler) invokeSessionsSend(ctx context.Context, payload map[string]any) (any, error) {
	agentID, sessionID, err := parseSessionKey(payload)
	if err != nil {
		return nil, err
	}

	sess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || store.IsPrivateNoosphereSelfSession(sess) {
		return nil, NewAgentApiError("not_found", "Session was not found")
	}

	text, _ := payload["text"].(string)
	if text == "" {
		return nil, NewAgentApiError("invalid_input", "text is required")
	}
	// Inject queued shared work preference pack on the first turn of a sessions.create child session.
	if bundle, _ := h.consumePendingSharedProfile(agentID + "::" + sessionID); bundle != "" {
		text = bundle + "\n\n" + text
	}

	commandID := ""
	if cid, ok := payload["command_id"].(string); ok && cid != "" {
		if strings.TrimSpace(cid) != cid {
			return nil, NewAgentApiError("invalid_input", "command_id must not contain leading or trailing whitespace")
		}
		commandID = cid
	} else if opid, ok := payload["operation_id"].(string); ok && opid != "" {
		if strings.TrimSpace(opid) != opid {
			return nil, NewAgentApiError("invalid_input", "operation_id must not contain leading or trailing whitespace")
		}
		commandID = opid
	} else {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		commandID = "cmd-" + hex.EncodeToString(b)
	}

	operationID := ""
	if opid, ok := payload["operation_id"].(string); ok && opid != "" {
		operationID = opid
	} else {
		operationID = commandID
	}

	// If shared CommandSubmit callback is provided by parent, use it
	if h.options.CommandSubmit != nil {
		if operationID != "" && operationID != commandID {
			return nil, NewAgentApiError("invalid_input", "operation_id conflicts with command_id")
		}
		submitPayload := map[string]any{
			"id":             commandID,
			"agent_id":       agentID,
			"session_id":     sessionID,
			"action":         "send",
			"text":           text,
			"attachment_ids": []any{},
			"target_id":      nil,
		}
		res, sErr := h.options.CommandSubmit(ctx, submitPayload)
		if sErr != nil {
			return nil, sErr
		}
		cmdState := "accepted"
		if st, ok := res["state"].(string); ok && st != "" {
			cmdState = st
		}
		retID := commandID
		if cid, ok := res["id"].(string); ok && cid != "" {
			retID = cid
		}
		return map[string]any{
			"command_id":  retID,
			"state":       cmdState,
			"session_key": sessionKey(sess),
		}, nil
	}

	cmdPayload := map[string]any{
		"id":             commandID,
		"agent_id":       agentID,
		"session_id":     sessionID,
		"action":         "send",
		"text":           text,
		"attachment_ids": []any{},
		"target_id":      nil,
	}

	// Persist command before dispatching
	existingCmd, created, cErr := h.options.Store.CreateCommand(ctx, cmdPayload, "received")
	if cErr != nil {
		return nil, cErr
	}
	if !created {
		// Command was already submitted earlier, do not re-dispatch to daemon
		existingState := "received"
		if existingCmd != nil {
			if st, ok := existingCmd["state"].(string); ok && st != "" {
				existingState = st
			}
		}
		return map[string]any{
			"command_id":  commandID,
			"state":       existingState,
			"session_key": sessionKey(sess),
		}, nil
	}

	if h.options.Client == nil || h.options.Client.Session == nil {
		return nil, NewAgentApiError("unavailable", "daemon client is required to send instruction to session")
	}

	connID, _ := sess["connection_id"].(string)
	if connID == "" {
		if agentRow, aErr := h.options.Store.GetAgent(ctx, agentID); aErr == nil && agentRow != nil {
			connID, _ = agentRow["connection_id"].(string)
		}
	}

	opID := operationID
	if opID == "" {
		opID = commandID
	}

	receipt, sendErr := h.options.Client.Session.Send(ctx, &sessiondv1.SendRequest{
		Meta:    newCommandMeta(opID, commandID),
		Session: buildSessionRef(agentID, sessionID, connID),
		Input: []*sessiondv1.InputPart{
			{Part: &sessiondv1.InputPart_Text{Text: &sessiondv1.TextInput{Text: text}}},
		},
	})
	if sendErr != nil {
		_, _ = h.options.Store.SetCommandState(ctx, agentID, sessionID, commandID, "unknown", sendErr.Error(), true)
		if h.options.Publisher != nil {
			_ = h.options.Publisher.Publish(ctx, "command.committed", map[string]any{
				"agent_id":   agentID,
				"session_id": sessionID,
				"command_id": commandID,
				"state":      "unknown",
				"error":      sendErr.Error(),
			})
		}
		return nil, NewAgentApiError("command_rejected", sendErr.Error())
	}
	if receipt != nil && (!receipt.Accepted || receipt.OperationState == sessiondv1.OperationState_OPERATION_STATE_UNCERTAIN) {
		_, _ = h.options.Store.SetCommandState(ctx, agentID, sessionID, commandID, "rejected", "runtime daemon rejected send command or outcome is uncertain", true)
		return nil, NewAgentApiError("command_rejected", "runtime daemon rejected send command or outcome is uncertain")
	}

	state := "accepted"
	if receipt != nil && receipt.Status == sessiondv1.SessionStatus_SESSION_STATUS_RUNNING {
		state = "running"
	}

	updatedCmd, scErr := h.options.Store.SetCommandState(ctx, agentID, sessionID, commandID, state, nil, true)
	if scErr != nil {
		return nil, scErr
	}
	if updatedCmd != nil {
		if st, ok := updatedCmd["state"].(string); ok && st != "" {
			state = st
		}
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "command.committed", map[string]any{
			"agent_id":   agentID,
			"session_id": sessionID,
			"command_id": commandID,
			"state":      state,
		})
	}

	return map[string]any{
		"command_id":  commandID,
		"state":       state,
		"session_key": sessionKey(sess),
	}, nil
}

func (h *Handler) invokeSessionsStop(ctx context.Context, payload map[string]any) (any, error) {
	agentID, sessionID, err := parseSessionKey(payload)
	if err != nil {
		return nil, err
	}

	sess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	if sess == nil || store.IsPrivateNoosphereSelfSession(sess) {
		return nil, NewAgentApiError("not_found", "Session was not found")
	}

	commandID := ""
	if cid, ok := payload["command_id"].(string); ok && cid != "" {
		commandID = cid
	} else {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		commandID = "cmd-" + hex.EncodeToString(b)
	}

	// If shared CommandSubmit callback is provided by parent, use it
	if h.options.CommandSubmit != nil {
		submitPayload := map[string]any{
			"id":             commandID,
			"agent_id":       agentID,
			"session_id":     sessionID,
			"action":         "stop",
			"text":           "",
			"attachment_ids": []any{},
			"target_id":      sessionID,
		}
		res, sErr := h.options.CommandSubmit(ctx, submitPayload)
		if sErr != nil {
			return nil, sErr
		}
		cmdState := "accepted"
		if st, ok := res["state"].(string); ok && st != "" {
			cmdState = st
		}
		retID := commandID
		if cid, ok := res["id"].(string); ok && cid != "" {
			retID = cid
		}
		return map[string]any{
			"command_id":  retID,
			"state":       cmdState,
			"session_key": sessionKey(sess),
		}, nil
	}

	if h.options.Client == nil || h.options.Client.Session == nil {
		return nil, NewAgentApiError("unavailable", "daemon client is required to stop session")
	}

	agentRow, _ := h.options.Store.GetAgent(ctx, agentID)
	var connID string
	if agentRow != nil {
		connID, _ = agentRow["connection_id"].(string)
	}

	var turnID string
	if tid, ok := payload["turn_id"].(string); ok && tid != "" {
		turnID = tid
	} else {
		if actTurn, aErr := h.options.Store.ActiveTurn(ctx, agentID, sessionID); aErr == nil && actTurn != "" {
			turnID = actTurn
		}
	}

	cmdPayload := map[string]any{
		"id":             commandID,
		"agent_id":       agentID,
		"session_id":     sessionID,
		"action":         "stop",
		"text":           "",
		"attachment_ids": []any{},
		"target_id":      sessionID,
	}

	_, _, cErr := h.options.Store.CreateCommand(ctx, cmdPayload, "received")
	if cErr != nil {
		return nil, cErr
	}

	intReq := &sessiondv1.InterruptRequest{
		Meta:    newCommandMeta("", commandID),
		Session: buildSessionRef(agentID, sessionID, connID),
	}
	if turnID != "" {
		intReq.TurnId = &turnID
	}

	receipt, intErr := h.options.Client.Session.Interrupt(ctx, intReq)
	if intErr != nil {
		return nil, NewAgentApiError("command_rejected", intErr.Error())
	}
	if receipt != nil && (!receipt.Accepted || receipt.OperationState == sessiondv1.OperationState_OPERATION_STATE_UNCERTAIN) {
		return nil, NewAgentApiError("command_rejected", "runtime daemon rejected interrupt command or outcome is uncertain")
	}

	state := "completed"
	if receipt != nil && receipt.OperationState != sessiondv1.OperationState_OPERATION_STATE_COMPLETED {
		state = "accepted"
	}

	updatedCmd, scErr := h.options.Store.SetCommandState(ctx, agentID, sessionID, commandID, state, nil, true)
	if scErr == nil && updatedCmd != nil {
		if st, ok := updatedCmd["state"].(string); ok && st != "" {
			state = st
		}
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "command.update", map[string]any{
			"agent_id":   agentID,
			"session_id": sessionID,
			"command_id": commandID,
			"state":      state,
		})
	}

	return map[string]any{
		"command_id":  commandID,
		"state":       state,
		"session_key": sessionKey(sess),
	}, nil
}

func (h *Handler) invokePluginsList(ctx context.Context, payload map[string]any) (any, error) {
	settings := make(map[string]any)
	pref, err := h.options.Store.GetPreference(ctx, "plugins:settings")
	if err == nil && pref.Exists {
		if m, ok := pref.Value.(map[string]any); ok {
			settings = m
		}
	}

	items := make([]map[string]any, len(KnownPlugins))
	for i, p := range KnownPlugins {
		pid, _ := p["id"].(string)
		override, _ := settings[pid].(map[string]any)
		enabled := true
		var config any = map[string]any{}
		if override != nil {
			if e, ok := override["enabled"].(bool); ok {
				enabled = e
			}
			if c, ok := override["config"]; ok && c != nil {
				config = c
			}
		}

		cp := make(map[string]any, len(p)+2)
		for k, v := range p {
			cp[k] = v
		}
		cp["enabled"] = enabled
		cp["config"] = config
		items[i] = cp
	}

	return map[string]any{"items": items, "count": len(items)}, nil
}

func (h *Handler) invokePluginsConfigure(ctx context.Context, payload map[string]any) (any, error) {
	rawPid, _ := payload["plugin_id"].(string)
	pluginID := strings.TrimSpace(rawPid)
	if pluginID == "" {
		return nil, NewAgentApiError("invalid_input", "plugin_id is required")
	}

	var known map[string]any
	for _, p := range KnownPlugins {
		if p["id"] == pluginID {
			known = p
			break
		}
	}
	if known == nil {
		return nil, NewAgentApiError("not_found", fmt.Sprintf("Plugin '%s' was not found in registered plugins", pluginID))
	}

	settings := make(map[string]any)
	err := h.options.Store.WithTx(ctx, func(tx *sql.Tx) error {
		row := tx.QueryRowContext(ctx, `SELECT value FROM workspace_preferences WHERE "key"='plugins:settings'`)
		var stored string
		if scanErr := row.Scan(&stored); scanErr == nil {
			_ = json.Unmarshal([]byte(stored), &settings)
		}

		current, _ := settings[pluginID].(map[string]any)
		if current == nil {
			current = map[string]any{"enabled": true, "config": map[string]any{}}
		}
		if rawEn, ok := payload["enabled"]; ok && rawEn != nil {
			if b, ok := rawEn.(bool); ok {
				current["enabled"] = b
			}
		}
		if cfg, ok := payload["config"].(map[string]any); ok {
			curCfg, _ := current["config"].(map[string]any)
			if curCfg == nil {
				curCfg = make(map[string]any)
			}
			for k, v := range cfg {
				curCfg[k] = v
			}
			current["config"] = curCfg
		}
		settings[pluginID] = current

		encoded, mErr := json.Marshal(settings)
		if mErr != nil {
			return mErr
		}
		_, execErr := tx.ExecContext(ctx, `INSERT INTO workspace_preferences("key", value) VALUES('plugins:settings', ?) ON CONFLICT("key") DO UPDATE SET value=excluded.value`, string(encoded))
		return execErr
	})

	if err != nil {
		return nil, NewAgentApiError("database_error", fmt.Sprintf("Failed to persist plugin settings: %v", err))
	}

	current, _ := settings[pluginID].(map[string]any)
	pluginRes := make(map[string]any, len(known)+2)
	for k, v := range known {
		pluginRes[k] = v
	}
	for k, v := range current {
		pluginRes[k] = v
	}

	return map[string]any{"plugin": pluginRes, "ok": true}, nil
}

// pluginScopeFromPayload resolves the plugin event scope using the same
// precedence as plugins.open: explicit session_key, explicit session_id, then
// the verified caller identity. It keeps close events attached to the caller's
// session without requiring the UI to infer scope.
func pluginScopeFromPayload(payload map[string]any) (any, any) {
	if sessionKey, _ := payload["session_key"].(string); strings.Contains(sessionKey, "::") {
		parts := strings.SplitN(sessionKey, "::", 2)
		return parts[0], parts[1]
	}
	if payload["session_id"] != nil {
		agentID := payload["agent_id"]
		if agentID == nil {
			agentID = payload["caller_agent_id"]
		}
		return agentID, payload["session_id"]
	}
	callerAgent, _ := payload["caller_agent_id"].(string)
	callerSession, _ := payload["caller_session_id"].(string)
	if callerAgent != "" && callerSession != "" {
		return callerAgent, callerSession
	}
	if aid := payload["agent_id"]; aid != nil {
		return aid, nil
	}
	return nil, nil
}

func (h *Handler) invokePluginsOpen(ctx context.Context, payload map[string]any) (any, error) {
	rawPid, _ := payload["plugin_id"].(string)
	pluginID := strings.TrimSpace(rawPid)
	if pluginID == "" {
		return nil, NewAgentApiError("invalid_input", "plugin_id is required")
	}

	sessionKeyVal, _ := payload["session_key"].(string)
	var agentID, sessionID any
	if strings.Contains(sessionKeyVal, "::") {
		parts := strings.SplitN(sessionKeyVal, "::", 2)
		agentID, sessionID = parts[0], parts[1]
	} else if payload["session_id"] != nil {
		sessionID = fmt.Sprintf("%v", payload["session_id"])
		agentID = fmt.Sprintf("%v", payload["agent_id"])
	} else {
		aid := payload["agent_id"]
		if aid == nil {
			aid = payload["caller_agent_id"]
		}
		if aid != nil && fmt.Sprintf("%v", aid) != "" {
			agentID = fmt.Sprintf("%v", aid)
		}
	}

	var normPath any
	if rawPath, ok := payload["path"].(string); ok && rawPath != "" {
		normPath = strings.ReplaceAll(rawPath, "\\", "/")
	}

	urlVal := payload["url"]
	if normStr, ok := normPath.(string); ok && normStr != "" && urlVal == nil {
		low := strings.ToLower(normStr)
		if pluginID == "html" || strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm") {
			rawURL := "/api/v1/files/raw?path=" + url.QueryEscape(normStr)
			if sStr, ok := sessionID.(string); ok && sStr != "" {
				rawURL += "&session_id=" + url.QueryEscape(sStr)
				if aStr, ok := agentID.(string); ok && aStr != "" && h.options.Store != nil {
					if sess, err := h.options.Store.GetSession(ctx, aStr, sStr); err == nil && sess != nil {
						if cid, ok := sess["connection_id"].(string); ok && cid != "" && cid != "local" {
							rawURL += "&connection_id=" + url.QueryEscape(cid)
						}
					}
				}
			}
			urlVal = rawURL
		}
	}

	eventData := map[string]any{
		"action":     "open",
		"plugin_id":  pluginID,
		"agent_id":   agentID,
		"session_id": sessionID,
		"path":       normPath,
		"url":        urlVal,
		"title":      payload["title"],
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "sidecar.plugin.control", eventData)
	}

	return map[string]any{"ok": true, "event": eventData}, nil
}

func (h *Handler) invokePluginsClose(ctx context.Context, payload map[string]any) (any, error) {
	collapse, _ := payload["collapse"].(bool)
	agentID, sessionID := pluginScopeFromPayload(payload)
	eventData := map[string]any{
		"action":     "close",
		"plugin_id":  payload["plugin_id"],
		"tab_id":     payload["tab_id"],
		"agent_id":   agentID,
		"session_id": sessionID,
		"collapse":   collapse,
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "sidecar.plugin.control", eventData)
	}

	return map[string]any{"ok": true, "event": eventData}, nil
}

func (h *Handler) invokeMachinesDispatch(ctx context.Context, payload map[string]any) (any, error) {
	rawMid, _ := payload["machine_id"].(string)
	machineID := strings.TrimSpace(rawMid)
	if machineID == "" {
		return nil, NewAgentApiError("invalid_input", "machine_id is required")
	}

	var agentKind string
	if k, ok := payload["agent_kind"].(string); ok {
		agentKind = strings.ToLower(strings.TrimSpace(k))
	}

	agents, err := h.currentAgents(ctx)
	if err != nil {
		return nil, err
	}

	var candidate map[string]any
	if machineID == "local" {
		for _, a := range agents {
			idStr, _ := a["id"].(string)
			if !strings.HasPrefix(idStr, "ssh-") {
				kindStr, _ := a["kind"].(string)
				if agentKind == "" || kindStr == agentKind {
					candidate = a
					break
				}
			}
		}
	} else {
		for _, a := range agents {
			cid, _ := a["connection_id"].(string)
			aid, _ := a["id"].(string)
			if cid == machineID || aid == machineID || strings.HasSuffix(aid, machineID) {
				kindStr, _ := a["kind"].(string)
				if agentKind == "" || kindStr == agentKind {
					candidate = a
					break
				}
			}
		}
	}

	if candidate == nil {
		return nil, NewAgentApiError("not_found", fmt.Sprintf("No matching agent found on machine '%s'", machineID))
	}

	callerAid, _ := payload["caller_agent_id"].(string)
	callerSid, _ := payload["caller_session_id"].(string)
	parentSid, _ := payload["parent_session_id"].(string)
	if parentSid == "" {
		parentSid = callerSid
	}
	parentAid, _ := payload["parent_agent_id"].(string)
	if parentAid == "" {
		parentAid = callerAid
	}
	if pKey, ok := payload["parent_key"].(string); ok && strings.Contains(pKey, "::") {
		parts := strings.SplitN(pKey, "::", 2)
		parentAid, parentSid = parts[0], parts[1]
	}

	title, _ := payload["title"].(string)
	if title == "" {
		title = fmt.Sprintf("远程派生任务 (%s)", machineID)
	}

	candID, _ := candidate["id"].(string)
	createPayload := map[string]any{
		"agent_id":          candID,
		"title":             title,
		"workspace":         payload["workspace"],
		"parent_session_id": parentSid,
		"parent_agent_id":   parentAid,
		"parent_key":        payload["parent_key"],
	}

	createRes, err := h.invokeSessionsCreate(ctx, createPayload)
	if err != nil {
		return nil, err
	}

	var createdSession map[string]any
	if cm, ok := createRes.(map[string]any); ok {
		createdSession, _ = cm["session"].(map[string]any)
	}

	var sentResult any
	if prompt, ok := payload["prompt"].(string); ok && strings.TrimSpace(prompt) != "" {
		sKey, _ := createdSession["key"].(string)
		sentResult, _ = h.invokeSessionsSend(ctx, map[string]any{
			"key":  sKey,
			"text": strings.TrimSpace(prompt),
		})
	}

	return map[string]any{
		"ok":         true,
		"machine_id": machineID,
		"agent":      publicAgent(candidate),
		"session":    createdSession,
		"sent":       sentResult,
	}, nil
}

func (h *Handler) invokeMonitorSessionsAdd(ctx context.Context, payload map[string]any) (any, error) {
	var keysToAdd []string
	if rawKeys, ok := payload["keys"].([]any); ok {
		for _, k := range rawKeys {
			if str, ok := k.(string); ok && strings.TrimSpace(str) != "" {
				keysToAdd = append(keysToAdd, strings.TrimSpace(str))
			}
		}
	} else if rawKey, ok := payload["key"].(string); ok && strings.TrimSpace(rawKey) != "" {
		keysToAdd = append(keysToAdd, strings.TrimSpace(rawKey))
	} else if payload["agent_id"] != nil && payload["session_id"] != nil {
		keysToAdd = append(keysToAdd, fmt.Sprintf("%v::%v", payload["agent_id"], payload["session_id"]))
	} else {
		return nil, NewAgentApiError("invalid_input", "key or keys list is required")
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "monitor.control", map[string]any{
			"action": "add_sessions",
			"keys":   keysToAdd,
		})
	}

	return map[string]any{"ok": true, "added_keys": keysToAdd}, nil
}

func (h *Handler) invokeMonitorSessionsRemove(ctx context.Context, payload map[string]any) (any, error) {
	var key string
	aid, sid, err := parseSessionKey(payload)
	if err == nil {
		key = aid + "::" + sid
	} else if rawKey, ok := payload["key"].(string); ok && strings.TrimSpace(rawKey) != "" {
		key = strings.TrimSpace(rawKey)
	} else {
		return nil, NewAgentApiError("invalid_input", "key is required")
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "monitor.control", map[string]any{
			"action": "remove_session",
			"key":    key,
		})
	}

	return map[string]any{"ok": true, "removed_key": key}, nil
}

func (h *Handler) invokeMonitorLayoutSet(ctx context.Context, payload map[string]any) (any, error) {
	rawCols := payload["columns"]
	cols, err := toInt(rawCols)
	if err != nil {
		return nil, NewAgentApiError("invalid_input", "columns must be an integer (1-4)")
	}
	if cols < 1 {
		cols = 1
	} else if cols > 4 {
		cols = 4
	}

	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "monitor.control", map[string]any{
			"action":  "set_layout",
			"columns": cols,
		})
	}

	return map[string]any{"ok": true, "columns": cols}, nil
}

func (h *Handler) invokeBlackboardComponentSchema(ctx context.Context, payload map[string]any) (any, error) {
	rawCid, _ := payload["component_id"].(string)
	cid := strings.TrimSpace(rawCid)
	if cid == "" {
		return nil, NewAgentApiError("invalid_input", "component_id is required")
	}

	for k, v := range blackboard.Schemas {
		if strings.EqualFold(k, cid) {
			return map[string]any{
				"ok":           true,
				"component_id": v.ComponentID,
				"title":        v.Title,
				"schema":       v.Schema,
				"example":      v.Example,
			}, nil
		}
	}

	return nil, NewAgentApiError("not_found", fmt.Sprintf("Component '%s' not found. Call blackboard_components_list to see all valid IDs.", cid))
}

func (h *Handler) resolveBrowserSessionKey(ctx context.Context, payload map[string]any) (string, error) {
	rawKey, _ := payload["session_key"].(string)
	if strings.Contains(rawKey, "::") {
		parts := strings.SplitN(rawKey, "::", 2)
		sess, _ := h.options.Store.GetSession(ctx, parts[0], parts[1])
		if sess != nil {
			return rawKey, nil
		}
		return "", NewAgentApiError("not_found", fmt.Sprintf("Session '%s' was not found", rawKey))
	}

	aid, _ := payload["caller_agent_id"].(string)
	if aid == "" {
		aid, _ = payload["agent_id"].(string)
	}
	sid, _ := payload["caller_session_id"].(string)
	if sid == "" {
		sid, _ = payload["session_id"].(string)
	}

	if aid != "" && sid != "" {
		sess, _ := h.options.Store.GetSession(ctx, aid, sid)
		if sess != nil {
			return aid + "::" + sid, nil
		}
	}

	if aid != "" {
		sessions, _ := h.options.Store.ListSessions(ctx, aid)
		var active []map[string]any
		for _, s := range sessions {
			st, _ := s["status"].(string)
			if st == "running" || st == "waiting_approval" {
				active = append(active, s)
			}
		}
		if len(active) == 1 {
			idStr, _ := active[0]["id"].(string)
			return aid + "::" + idStr, nil
		}
	}

	return "", NewAgentApiError("invalid_input", "browser_run requires session_key because the calling session is ambiguous")
}

func (h *Handler) invokeBrowserRun(ctx context.Context, payload map[string]any) (any, error) {
	url, _ := payload["url"].(string)
	goal, _ := payload["goal"].(string)
	if strings.TrimSpace(url) == "" || strings.TrimSpace(goal) == "" {
		return nil, NewAgentApiError("invalid_input", "url and goal are required")
	}
	if h.options.BrowserInvoke != nil {
		return h.options.BrowserInvoke(ctx, "browser.run", payload)
	}

	if inputsRaw, ok := payload["inputs"]; ok && inputsRaw != nil {
		if _, ok := inputsRaw.(map[string]any); !ok {
			return nil, NewAgentApiError("invalid_input", "inputs must be an object mapping field labels to values")
		}
	}

	if incRaw, ok := payload["include_screenshot"]; ok && incRaw != nil {
		if _, ok := incRaw.(bool); !ok {
			return nil, NewAgentApiError("invalid_input", "include_screenshot must be a boolean")
		}
	}

	sessionKey, err := h.resolveBrowserSessionKey(ctx, payload)
	if err != nil {
		return nil, err
	}

	if h.options.BrowserManager == nil {
		return nil, NewAgentApiError("browser_task_failed", "Browser manager is not configured")
	}

	taskInput := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		taskInput[k] = v
	}
	taskInput["session_key"] = sessionKey

	res, err := h.options.BrowserManager.RunTask(ctx, taskInput)
	if err != nil {
		return nil, NewAgentApiError("browser_task_failed", err.Error())
	}

	if rev, ok := res["screenshot_revision"]; ok && rev != nil && h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(ctx, "browser.mirror.updated", map[string]any{
			"revision":    rev,
			"url":         res["url"],
			"title":       res["title"],
			"session_key": sessionKey,
		})
	}

	return res, nil
}

func (h *Handler) invokeBrowserScreenshot(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.BrowserInvoke != nil {
		return h.options.BrowserInvoke(ctx, "browser.screenshot", payload)
	}
	sessionKey, err := h.resolveBrowserSessionKey(ctx, payload)
	if err != nil {
		return nil, err
	}

	if h.options.BrowserManager == nil {
		return nil, NewAgentApiError("browser_task_failed", "Browser manager is not configured")
	}

	snap, err := h.options.BrowserManager.CaptureScreenshot(ctx, sessionKey, false, "")
	if err != nil {
		return nil, NewAgentApiError("browser_task_failed", err.Error())
	}

	return snap, nil
}

func (h *Handler) invokeBrowserVisualCheck(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.BrowserInvoke != nil {
		return h.options.BrowserInvoke(ctx, "browser.visual_check", payload)
	}
	if h.options.Store == nil {
		return nil, NewAgentApiError("browser_visual_check_failed", "Store is not configured for decision model evaluation")
	}

	inputs := make([]decision.ImageInput, 0, 4)
	labels := make([]string, 0, 4)
	if rawSingle, _ := payload["image_path"].(string); strings.TrimSpace(rawSingle) != "" {
		p := strings.TrimSpace(rawSingle)
		inputs = append(inputs, decision.ImageInput{FilePath: p})
		labels = append(labels, p)
	}
	if rawList, ok := payload["image_paths"]; ok && rawList != nil {
		switch v := rawList.(type) {
		case []string:
			for _, item := range v {
				if p := strings.TrimSpace(item); p != "" {
					inputs = append(inputs, decision.ImageInput{FilePath: p})
					labels = append(labels, p)
				}
			}
		case []any:
			for _, item := range v {
				if p, ok := item.(string); ok && strings.TrimSpace(p) != "" {
					inputs = append(inputs, decision.ImageInput{FilePath: strings.TrimSpace(p)})
					labels = append(labels, strings.TrimSpace(p))
				}
			}
		case string:
			for _, item := range strings.Split(v, ",") {
				if p := strings.TrimSpace(item); p != "" {
					inputs = append(inputs, decision.ImageInput{FilePath: p})
					labels = append(labels, p)
				}
			}
		}
	}

	var snapURL, snapTitle, sessionKey string
	if len(inputs) == 0 {
		var err error
		sessionKey, err = h.resolveBrowserSessionKey(ctx, payload)
		if err != nil {
			return nil, err
		}
		if h.options.BrowserManager == nil {
			return nil, NewAgentApiError("browser_visual_check_failed", "Browser manager is not configured")
		}
		snap, err := h.options.BrowserManager.CaptureScreenshot(ctx, sessionKey, false, "")
		if err != nil {
			return nil, NewAgentApiError("browser_visual_check_failed", err.Error())
		}
		if snap == nil || strings.TrimSpace(snap.Screenshot) == "" {
			return nil, NewAgentApiError("browser_visual_check_failed", "Captured browser screenshot is empty")
		}
		snapURL = snap.URL
		snapTitle = snap.Title
		inputs = append(inputs, decision.ImageInput{
			MediaType: snap.MimeType,
			DataURI:   snap.Screenshot,
		})
		labels = append(labels, snap.URL)
	}

	contextHint, _ := payload["context"].(string)
	viewportHint, _ := payload["viewport_hint"].(string)
	expectedGoal, _ := payload["expected_goal"].(string)

	uiVerdict, err := decision.EvaluateUIVisualHealth(ctx, h.options.Store, decision.UIVisualCheckRequest{
		Images:       inputs,
		Labels:       labels,
		Context:      contextHint,
		ViewportHint: viewportHint,
	})
	if err != nil {
		return nil, NewAgentApiError("browser_visual_check_failed", err.Error())
	}

	guardVerdict, _ := decision.EvaluateScreenGuard(ctx, h.options.Store, decision.ScreenGuardRequest{
		Source:       "browser",
		Image:        inputs[0],
		PageURL:      snapURL,
		Title:        snapTitle,
		ExpectedGoal: expectedGoal,
	})

	res := map[string]any{
		"ok":           uiVerdict.Passed,
		"visual_check": uiVerdict,
		"image_count":  len(inputs),
	}
	if guardVerdict != nil {
		res["visual_guard"] = guardVerdict
	}
	if snapURL != "" {
		res["url"] = snapURL
	}
	if snapTitle != "" {
		res["title"] = snapTitle
	}
	if sessionKey != "" {
		res["session_key"] = sessionKey
	}
	return res, nil
}

func (h *Handler) invokeBrowserCDP(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.BrowserInvoke != nil {
		return h.options.BrowserInvoke(ctx, "browser.cdp", payload)
	}
	method, _ := payload["method"].(string)
	if strings.TrimSpace(method) == "" {
		return nil, NewAgentApiError("invalid_input", "method is required")
	}

	params, _ := payload["params"].(map[string]any)
	if paramsRaw, ok := payload["params"]; ok && paramsRaw != nil {
		if params == nil {
			return nil, NewAgentApiError("invalid_input", "params must be an object")
		}
	}

	sessionKey, err := h.resolveBrowserSessionKey(ctx, payload)
	if err != nil {
		return nil, err
	}

	if h.options.BrowserManager == nil {
		return nil, NewAgentApiError("browser_cdp_failed", "Browser manager is not configured")
	}

	res, err := h.options.BrowserManager.CallCDP(ctx, sessionKey, method, params, "")
	if err != nil {
		return nil, NewAgentApiError("browser_cdp_failed", err.Error())
	}

	return res, nil
}

func (h *Handler) invokeBrowserAction(ctx context.Context, payload map[string]any) (any, error) {
	if h.options.BrowserInvoke != nil {
		return h.options.BrowserInvoke(ctx, "browser.action", payload)
	}
	return nil, NewAgentApiError("browser_action_failed", "Browser manager is not configured")
}

func toInt(v any) (int, error) {
	switch n := v.(type) {
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case float64:
		return int(n), nil
	case json.Number:
		i, err := n.Int64()
		return int(i), err
	case string:
		var i int
		_, err := fmt.Sscanf(n, "%d", &i)
		return i, err
	}
	return 0, errors.New("not an integer")
}
