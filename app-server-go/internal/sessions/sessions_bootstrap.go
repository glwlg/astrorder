package sessions

import (
	"net/http"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/notifications"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

func (h *Handler) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	includeArchived := true
	if raw := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("include_archived"))); raw == "0" || raw == "false" {
		includeArchived = false
	}

	// Capture agents, projects, slim sessions (without heavy handoff_context blobs),
	// pending approvals, queued commands, disabled connections, read markers, and
	// event cursor in one consistent read-only SQLite WAL transaction snapshot.
	snap, err := h.store.BootstrapSnapshot(ctx, store.BootstrapSnapshotOptions{
		IncludeArchived: includeArchived,
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to read bootstrap snapshot: "+err.Error())
		return
	}

	// Enrich effective agents (ensure capabilities are sorted and present)
	effectiveAgents := make([]map[string]any, len(snap.Agents))
	for i, a := range snap.Agents {
		eff := make(map[string]any)
		for k, v := range a {
			eff[k] = v
		}
		caps := make([]string, 0)
		if rawCaps, ok := eff["capabilities"].([]any); ok {
			for _, rc := range rawCaps {
				if s, ok := rc.(string); ok {
					caps = append(caps, s)
				}
			}
		} else if rawCaps, ok := eff["capabilities"].([]string); ok {
			caps = append(caps, rawCaps...)
		}
		// Default agent capabilities by kind if not set
		kind, _ := eff["kind"].(string)
		hasCap := func(c string) bool {
			for _, item := range caps {
				if item == c {
					return true
				}
			}
			return false
		}
		if kind == "hermes" {
			for _, c := range []string{"history", "approvals", "launch", "delete", "queue", "stop"} {
				if !hasCap(c) {
					caps = append(caps, c)
				}
			}
		} else if kind == "grok" {
			for _, c := range []string{"history", "launch", "delete", "queue", "approvals", "task_events", "attachments"} {
				if !hasCap(c) {
					caps = append(caps, c)
				}
			}
		} else if kind == "codex" {
			for _, c := range []string{"launch", "task_events"} {
				if !hasCap(c) {
					caps = append(caps, c)
				}
			}
		} else if kind == "antigravity" || kind == "antigravity-ssh" {
			filtered := make([]string, 0, len(caps))
			for _, c := range caps {
				if c != "fork" {
					filtered = append(filtered, c)
				}
			}
			caps = filtered
			for _, c := range []string{"chat", "events", "history", "launch", "stop", "delete", "queue", "approvals", "task_events", "attachments"} {
				if !hasCap(c) {
					caps = append(caps, c)
				}
			}
		}
		sort.Strings(caps)
		eff["capabilities"] = caps
		effectiveAgents[i] = eff
	}

	// Only reconcile legacy Hermes attachment rejections when the single snapshot
	// actually contains a matching candidate (avoiding double commands scans & GET writes).
	commands := snap.Commands
	const legacyRejectionPrefix = "Native result is unconfirmed: native command outcome is uncertain: " + hermesAttachmentGuidanceRejection
	needsRejectionReconcile := false
	for _, row := range commands {
		if row["action"] == "enqueue" && row["state"] == "unknown" && row["error"] == legacyRejectionPrefix {
			needsRejectionReconcile = true
			break
		}
	}
	if needsRejectionReconcile {
		if err := h.reconcileHermesAttachmentRejections(ctx); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to reconcile queued commands: "+err.Error())
			return
		}
		commands, err = h.store.QueueCommands(ctx)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to read queued commands")
			return
		}
	}

	notices, err := notifications.Latest(ctx, h.store, snap.Cursor)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to read session notifications")
		return
	}
	readMarkers := map[string]SessionReadMarker{}
	if snap.ReadMarkersPref.Exists && snap.ReadMarkersPref.Value != nil {
		readMarkers = decodeSessionReadMarkers(snap.ReadMarkersPref.Value)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"disabled_agent_connections": snap.DisabledConnections,
		"notifications":              notices,
		"session_read_markers":       readMarkers,
		"commands":                   commands,
		"protocol_version":           1,
		"agents":                     effectiveAgents,
		"projects":                   snap.Projects,
		"sessions":                   snap.Sessions,
		"cursor":                     snap.Cursor,
		"approvals":                  snap.Approvals,
	})
}

func (h *Handler) handleOpenSessions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	agents, err := h.store.ListAgents(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to list agents: "+err.Error())
		return
	}

	knownAgentIDs := make([]string, 0, len(agents))
	for _, a := range agents {
		if id, ok := a["id"].(string); ok && id != "" {
			knownAgentIDs = append(knownAgentIDs, id)
		}
	}

	items := make([]map[string]string, 0)
	seen := make(map[string]bool)

	// Read active sessions from daemon if available
	if h.client != nil {
		status, err := h.client.Daemon.GetStatus(ctx, &sessiondv1.GetStatusRequest{})
		if err == nil && status != nil {
			for _, snap := range status.Sessions {
				if snap.Session == nil {
					continue
				}
				aid := ""
				if snap.Session.AgentId != nil {
					aid = *snap.Session.AgentId
				}
				sid := snap.Session.SessionId
				key := aid + "::" + sid
				if !seen[key] {
					seen[key] = true
					items = append(items, map[string]string{
						"agent_id": aid,
						"id":       sid,
					})
				}
			}
		}
	}

	// Query only active sessions via ix_sessions_status instead of loading all sessions.
	activeSessions, err := h.store.ListActiveSessionRefs(ctx)
	if err == nil {
		for _, s := range activeSessions {
			key := s.AgentID + "::" + s.ID
			if !seen[key] {
				seen[key] = true
				items = append(items, map[string]string{
					"agent_id": s.AgentID,
					"id":       s.ID,
				})
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"known_agent_ids": knownAgentIDs,
		"items":           items,
		"live":            []any{},
	})
}
