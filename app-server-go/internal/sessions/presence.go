package sessions

import (
	"context"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

type presenceSessionRef struct {
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
}

type presenceWireResponse struct {
	Items   []store.PresenceActivityItem `json:"items"`
	Open    []presenceSessionRef         `json:"open"`
	Live    []presenceSessionRef         `json:"live"`
	Viewers []ActiveViewer               `json:"viewers,omitempty"`
}

type userActivityWireResponse struct {
	Items []store.PresenceActivityItem `json:"items"`
	Live  []presenceSessionRef         `json:"live"`
}

type presenceProjection struct {
	items []store.PresenceActivityItem
	open  []presenceSessionRef
	live  []presenceSessionRef
}

type presenceFlightCall struct {
	done       chan struct{}
	projection presenceProjection
	err        error
}

type presenceLookupKey struct {
	agentID  string
	nativeID string
	connID   string
}

// Presence wire shape is preserved from the existing contract:
// {"items":[{agent_id,id,last_user_at}],"open":[{agent_id,id}],"live":[{agent_id,id}]}.
func (h *Handler) handlePresence(w http.ResponseWriter, r *http.Request) {
	projection, err := h.collectPresenceCoalesced(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Presence is unavailable: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, presenceWireResponse{
		Items:   projection.items,
		Open:    projection.open,
		Live:    projection.live,
		Viewers: h.views.activeViewers(time.Now()),
	})
}

// handleUserActivity preserves {"items":[...],"live":[...]} without the
// open-session subset.
func (h *Handler) handleUserActivity(w http.ResponseWriter, r *http.Request) {
	projection, err := h.collectPresenceCoalesced(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "User activity is unavailable: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, userActivityWireResponse{
		Items: projection.items,
		Live:  projection.live,
	})
}

// collectPresenceCoalesced deduplicates concurrent /presence and /user-activity
// polls into a single in-flight store + daemon query without introducing stale
// caching, preserving strict fail-closed semantics.
func (h *Handler) collectPresenceCoalesced(ctx context.Context) (presenceProjection, error) {
	h.presenceFlightMu.Lock()
	if flight := h.presenceFlight; flight != nil {
		h.presenceFlightMu.Unlock()
		select {
		case <-flight.done:
			return flight.projection, flight.err
		case <-ctx.Done():
			return presenceProjection{}, ctx.Err()
		}
	}
	flight := &presenceFlightCall{done: make(chan struct{})}
	h.presenceFlight = flight
	h.presenceFlightMu.Unlock()

	runCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	go func() {
		defer cancel()
		proj, err := h.collectPresence(runCtx)
		h.presenceFlightMu.Lock()
		flight.projection = proj
		flight.err = err
		if h.presenceFlight == flight {
			h.presenceFlight = nil
		}
		close(flight.done)
		h.presenceFlightMu.Unlock()
	}()

	select {
	case <-flight.done:
		return flight.projection, flight.err
	case <-ctx.Done():
		return presenceProjection{}, ctx.Err()
	}
}

// collectPresence projects App-owned metadata only: the last projected user
// message per exact (agent, session) composite, plus open/live ownership read
// from the daemon's authoritative GetStatus. A daemon read that cannot be
// trusted (failure, epoch mismatch, storage error) fails closed with an error
// instead of being reported as known-idle. Native Hermes full history is not
// read here; the coverage limit is that this reflects only App-projected rows.
func (h *Handler) collectPresence(ctx context.Context) (presenceProjection, error) {
	projection := presenceProjection{
		items: []store.PresenceActivityItem{},
		open:  []presenceSessionRef{},
		live:  []presenceSessionRef{},
	}

	if h.client == nil || h.client.Daemon == nil {
		return projection, errDaemonPresenceUnavailable
	}

	// Run the daemon GetStatus RPC concurrently with SQLite metadata reads.
	type daemonRes struct {
		status *sessiondv1.GetStatusResponse
		err    error
	}
	statusCh := make(chan daemonRes, 1)
	go func() {
		st, err := h.client.Daemon.GetStatus(ctx, &sessiondv1.GetStatusRequest{})
		statusCh <- daemonRes{status: st, err: err}
	}()

	rows, err := h.store.PresenceActivityTyped(ctx)
	if err != nil {
		return projection, err
	}
	if len(rows) > 0 {
		projection.items = rows
	}

	agentKinds, err := h.store.ListAgentKinds(ctx)
	if err != nil {
		return projection, err
	}
	sessionRefs, err := h.store.ListPresenceSessionRefs(ctx)
	if err != nil {
		return projection, err
	}

	res := <-statusCh
	if res.err != nil || res.status == nil {
		return projection, errDaemonPresenceUnavailable
	}
	if res.status.GetDaemonId() != h.client.DaemonID() {
		return projection, errDaemonPresenceUnavailable
	}
	if res.status.GetStorageError() != nil {
		return projection, errDaemonPresenceUnavailable
	}

	// Build O(1) lookup index by (agent_id, native_id, normalized_connection_id)
	// instead of O(N*M) nested scanning across all snapshots and sessions.
	sessionIndex := make(map[presenceLookupKey][]store.PresenceSessionRef, len(sessionRefs))
	for _, sref := range sessionRefs {
		rowNative := sref.SourceSessionID
		if rowNative == "" {
			rowNative = sref.ID
		}
		key := presenceLookupKey{
			agentID:  sref.AgentID,
			nativeID: rowNative,
			connID:   normalizeConnectionID(sref.ConnectionID),
		}
		sessionIndex[key] = append(sessionIndex[key], sref)
	}

	for _, snapshot := range res.status.Sessions {
		if snapshot == nil || snapshot.Session == nil {
			continue
		}
		if isControlSessionID(snapshot.Session.SessionId) {
			continue
		}
		if snapshot.RuntimeOwned == nil || !snapshot.GetRuntimeOwned() || snapshot.Runtime == nil {
			continue
		}
		agentID := snapshot.Session.GetAgentId()
		if agentID == "" {
			continue
		}
		agentKind, ok := agentKinds[agentID]
		if !ok {
			continue
		}
		key := presenceLookupKey{
			agentID:  agentID,
			nativeID: snapshot.Session.SessionId,
			connID:   normalizeConnectionID(snapshot.Session.GetConnectionId()),
		}
		matched, found := matchIndexedLiveSession(sessionIndex[key], agentKind, snapshot.GetRuntime())
		if !found {
			continue
		}
		ref := presenceSessionRef{AgentID: agentID, ID: matched.ID}
		switch snapshot.GetStatus() {
		case sessiondv1.SessionStatus_SESSION_STATUS_RUNNING, sessiondv1.SessionStatus_SESSION_STATUS_WAITING_APPROVAL:
			// Confirmed active work; never inferred from updated_at.
			projection.open = append(projection.open, ref)
			projection.live = append(projection.live, ref)
		case sessiondv1.SessionStatus_SESSION_STATUS_IDLE:
			projection.open = append(projection.open, ref)
		default:
			// An unconfirmed status must not be reported as open or live.
		}
	}
	return projection, nil
}

func matchIndexedLiveSession(candidates []store.PresenceSessionRef, agentKind string, runtimeKind sessiondv1.RuntimeKind) (store.PresenceSessionRef, bool) {
	for _, cand := range candidates {
		for _, expected := range expectedRuntimeKinds(agentKind, cand.ConnectionID) {
			if runtimeKind == expected {
				return cand, true
			}
		}
	}
	return store.PresenceSessionRef{}, false
}

var errDaemonPresenceUnavailable = &presenceError{"Daemon status is unavailable"}

type presenceError struct{ detail string }

func (e *presenceError) Error() string { return e.detail }

// matchLiveOwnedSession resolves the exact App composite for one live-owned
// snapshot: the snapshot's native id must equal the stored source_session_id
// (falling back to the row id), and ownership requires explicit
// RuntimeOwned=true with the typed runtime matching the agent kind and the
// connection identity agreeing on both sides. Two connections sharing one
// native id resolve independently by connection.
func matchLiveOwnedSession(sessions []map[string]any, agent map[string]any, snapshot *sessiondv1.SessionSnapshot) map[string]any {
	if snapshot.RuntimeOwned == nil || !snapshot.GetRuntimeOwned() || snapshot.Runtime == nil || agent == nil {
		return nil
	}
	agentID := snapshot.Session.GetAgentId()
	nativeID := snapshot.Session.SessionId
	for _, row := range sessions {
		if stringValue(row, "agent_id") != agentID {
			continue
		}
		rowNative := stringValue(row, "source_session_id")
		if rowNative == "" {
			rowNative = stringValue(row, "id")
		}
		if rowNative != nativeID {
			continue
		}
		connectionID := stringValue(row, "connection_id")
		if normalizeConnectionID(snapshot.Session.GetConnectionId()) != normalizeConnectionID(connectionID) {
			continue
		}
		for _, kind := range expectedRuntimeKinds(stringValue(agent, "kind"), connectionID) {
			if snapshot.GetRuntime() == kind {
				return row
			}
		}
	}
	return nil
}

// expectedRuntimeKinds maps an App agent kind to the typed runtime kinds that
// may own its sessions, honoring the local/SSH split.
func expectedRuntimeKinds(kind, connectionID string) []sessiondv1.RuntimeKind {
	ssh := connectionID != "" && connectionID != "local"
	switch kind {
	case "codex":
		if ssh {
			return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX_SSH}
		}
		return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX}
	case "hermes":
		if ssh {
			return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_SSH_HERMES}
		}
		return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_HERMES}
	case "antigravity", "antigravity-ssh":
		if ssh || kind == "antigravity-ssh" {
			return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH}
		}
		return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY}
	case "grok":
		if ssh {
			return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_GROK_SSH}
		}
		return []sessiondv1.RuntimeKind{sessiondv1.RuntimeKind_RUNTIME_KIND_GROK}
	default:
		return nil
	}
}

// normalizeConnectionID folds the local connection aliases so "local" and ""
// compare equal on both the store and daemon sides.
func normalizeConnectionID(value string) string {
	if value == "local" {
		return ""
	}
	return value
}

// isControlSessionID rejects daemon control/probe sessions; they are not chat
// sessions and must never be reported as user activity or live chat.
func isControlSessionID(sessionID string) bool {
	return strings.HasPrefix(sessionID, "probe-") || strings.HasPrefix(sessionID, "control-")
}
