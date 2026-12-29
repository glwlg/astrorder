package sessions

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

const archiveBusyMessage = "请先等待会话结束或停止后再归档"

func parseArchiveAgentID(r *http.Request) (string, error) {
	if aid := strings.TrimSpace(r.URL.Query().Get("agent_id")); aid != "" {
		return aid, nil
	}
	if r.Body == nil {
		return "", nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", nil
	}
	var payload struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.AgentID), nil
}

func (h *Handler) handleArchiveSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	agentID, err := parseArchiveAgentID(r)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
		return
	}
	if agentID == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "agent_id is required")
		return
	}
	updated, workerClosed, err := h.archiveSession(r.Context(), agentID, sessionID)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"session":       updated,
		"worker_closed": workerClosed,
	})
}

func (h *Handler) handleUnarchiveSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	agentID, err := parseArchiveAgentID(r)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
		return
	}
	if agentID == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "agent_id is required")
		return
	}
	updated, err := h.UnarchiveSession(r.Context(), agentID, sessionID)
	if err != nil {
		writeQueueError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"session": updated,
	})
}

// ArchiveSession closes any live daemon worker for the session, marks it
// archived without deleting native history or token stats, clears any
// idle-sleep marker, and broadcasts session.upsert.
func (h *Handler) ArchiveSession(ctx context.Context, agentID, sessionID string) (map[string]any, bool, error) {
	return h.archiveSession(ctx, agentID, sessionID)
}

// UnarchiveSession clears archived/archived_at and broadcasts session.upsert.
func (h *Handler) UnarchiveSession(ctx context.Context, agentID, sessionID string) (map[string]any, error) {
	existing, err := h.store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, commandFailure(http.StatusNotFound, "Session was not found")
	}
	updated, err := h.store.UpdateSession(ctx, agentID, sessionID, map[string]any{
		"archived":    false,
		"archived_at": nil,
		"updated_at":  time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, commandFailure(http.StatusNotFound, "Session was not found")
	}
	h.publishEvent(ctx, "session.upsert", updated)
	return updated, nil
}

// archiveSession closes any live daemon worker for the session (freeing RAM
// without deleting native history or token metrics), persists archived=1 and
// archived_at=now, clears any idle-sleep marker, and broadcasts session.upsert.
func (h *Handler) archiveSession(ctx context.Context, agentID, sessionID string) (map[string]any, bool, error) {
	session, err := h.store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, false, err
	}
	if session == nil {
		return nil, false, commandFailure(http.StatusNotFound, "Session was not found")
	}
	if st := stringValue(session, "status"); st == "running" || st == "waiting_approval" {
		return nil, false, commandFailure(http.StatusConflict, archiveBusyMessage)
	}

	lockVal, _ := nativeAttachLocks.LoadOrStore("handoff-send\x00"+agentID+"\x00"+sessionID, &sync.Mutex{})
	lock := lockVal.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	session, err = h.store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return nil, false, err
	}
	if session == nil {
		return nil, false, commandFailure(http.StatusNotFound, "Session was not found")
	}
	if st := stringValue(session, "status"); st == "running" || st == "waiting_approval" {
		return nil, false, commandFailure(http.StatusConflict, archiveBusyMessage)
	}

	workerClosed := false
	if h.client != nil && h.client.Session != nil {
		agent, _ := h.store.GetAgent(ctx, agentID)
		nativeID := stringValue(session, "source_session_id")
		if nativeID == "" {
			nativeID = sessionID
		}
		connID := stringValue(session, "connection_id")
		var targetRef *pb.SessionRef
		checkedLive := false
		if h.client.Daemon != nil {
			live, statusErr := h.client.Daemon.GetStatus(ctx, &pb.GetStatusRequest{})
			if statusErr == nil && live != nil && live.DaemonId == h.client.DaemonID() && live.StorageError == nil {
				checkedLive = true
				for _, snap := range live.Sessions {
					if snapshotMatchesOwnedSession(snap, agent, agentID, nativeID, connID) {
						if snap.Status == pb.SessionStatus_SESSION_STATUS_RUNNING || snap.Status == pb.SessionStatus_SESSION_STATUS_WAITING_APPROVAL {
							return nil, false, commandFailure(http.StatusConflict, archiveBusyMessage)
						}
						targetRef = snap.Session
						break
					}
				}
			}
		}
		if !checkedLive && stringValue(session, "control_state") == "owned" {
			targetRef = buildSessionRef(agentID, nativeID, connID)
		}
		if targetRef != nil {
			closeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			receipt, closeErr := h.client.Session.CloseSession(closeCtx, &pb.CloseSessionRequest{
				Meta:    newCommandMeta("", ""),
				Session: targetRef,
			})
			cancel()
			if closeErr == nil && confirmedReceipt(receipt) == nil {
				workerClosed = true
			} else {
				errDetail := closeErr
				if errDetail == nil {
					errDetail = confirmedReceipt(receipt)
				}
				slog.Warn("archive session worker close failed; continuing archive",
					"agent_id", agentID,
					"session_id", sessionID,
					"error", errDetail,
				)
			}
		}
	}

	archivedAt := time.Now().UTC().Format(time.RFC3339Nano)
	updated, err := h.store.UpdateSession(ctx, agentID, sessionID, map[string]any{
		"archived":    true,
		"archived_at": archivedAt,
	})
	if err != nil {
		return nil, workerClosed, err
	}
	if updated == nil {
		return nil, workerClosed, commandFailure(http.StatusNotFound, "Session was not found")
	}
	_, _ = h.store.DeletePreference(ctx, sleepPreferenceKey(agentID, sessionID))
	if paused, pErr := h.store.PauseArchivedSessionSchedules(ctx, agentID, sessionID); pErr != nil {
		slog.Warn("archive session failed to pause schedules",
			"agent_id", agentID,
			"session_id", sessionID,
			"error", pErr,
		)
	} else {
		for _, sched := range paused {
			h.publishScheduleUpsert(ctx, sched)
		}
	}
	h.publishEvent(ctx, "session.upsert", updated)
	if pruned, pruneErr := h.store.PruneSessionTerminalToolTasks(ctx, agentID, sessionID, store.DefaultMaxArchivedToolTasksPerSession); pruneErr != nil {
		slog.Warn("archive session failed to prune historical tool tasks",
			"agent_id", agentID,
			"session_id", sessionID,
			"error", pruneErr,
		)
	} else if pruned > 0 {
		slog.Info("archive session pruned historical tool tasks",
			"agent_id", agentID,
			"session_id", sessionID,
			"pruned", pruned,
		)
	}
	return updated, workerClosed, nil
}
