package sessions

import (
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"context"
	"log/slog"
	"time"
)

// idleSleepThreshold returns the continuous idle duration after which a live
// owned runtime worker may be safely closed to reclaim memory.
func idleSleepThreshold(agentKind string) (time.Duration, bool) {
	switch agentKind {
	case "codex":
		return 10 * time.Minute, true
	case "antigravity", "antigravity-ssh":
		return 15 * time.Minute, true
	default:
		return 0, false
	}
}

// RunIdleSleep periodically reclaims idle Codex (10m) and Antigravity (15m)
// workers when the session has no active commands, active tasks, pending
// approvals, or active UI view leases.
func (h *Handler) RunIdleSleep(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	since := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			c, cancel := context.WithTimeout(ctx, 25*time.Second)
			if err := h.reclaimIdle(c, now, since); err != nil {
				slog.Debug("idle reclamation deferred", "error", err)
			}
			cancel()
		}
	}
}
func (h *Handler) reclaimIdle(ctx context.Context, now time.Time, since map[string]time.Time) error {
	caps, err := h.client.Daemon.GetCapabilities(ctx, &pb.GetCapabilitiesRequest{})
	if err != nil {
		return err
	}
	if caps.GetProtocolMinor() < 2 {
		return nil
	}
	live, err := h.client.Daemon.GetStatus(ctx, &pb.GetStatusRequest{})
	if err != nil {
		clear(since)
		return err
	}
	if live == nil || live.DaemonId != h.client.DaemonID() || live.StorageError != nil {
		clear(since)
		return nil
	}
	rows, err := h.store.ListSessions(ctx, "")
	if err != nil {
		return err
	}
	agents, err := h.store.ListAgents(ctx)
	if err != nil {
		return err
	}
	commands, err := h.store.ActiveCommands(ctx)
	if err != nil {
		return err
	}
	tasks, err := h.store.ActiveTasks(ctx)
	if err != nil {
		return err
	}
	approvals, err := h.store.PendingApprovals(ctx)
	if err != nil {
		return err
	}
	blocked := map[string]bool{}
	for _, row := range commands {
		action := stringValue(row, "action")
		state := stringValue(row, "state")
		// Historical stop/approve/cancel receipts stay "accepted" after acknowledgement
		// and do not represent an in-flight turn.
		if state == "accepted" && (action == "stop" || action == "approve" || action == "cancel") {
			continue
		}
		blocked[stringValue(row, "agent_id")+"::"+stringValue(row, "session_id")] = true
	}
	for _, list := range [][]map[string]any{tasks, approvals} {
		for _, row := range list {
			blocked[stringValue(row, "agent_id")+"::"+stringValue(row, "session_id")] = true
		}
	}
	byID := map[string]map[string]any{}
	for _, a := range agents {
		byID[stringValue(a, "id")] = a
	}
	seen := map[string]bool{}
	for _, s := range live.Sessions {
		if s == nil || s.Session == nil || isControlSessionID(s.Session.SessionId) {
			continue
		}
		aid := s.Session.GetAgentId()
		a := byID[aid]
		kind := stringValue(a, "kind")
		threshold, supported := idleSleepThreshold(kind)
		if !supported {
			continue
		}
		row := matchLiveOwnedSession(rows, a, s)
		if row == nil {
			continue
		}
		sid := stringValue(row, "id")
		key := aid + "::" + sid
		seen[key] = true
		if s.Status != pb.SessionStatus_SESSION_STATUS_IDLE || blocked[key] || h.views.active(key, now) {
			delete(since, key)
			continue
		}
		start, ok := since[key]
		if !ok {
			since[key] = now
			continue
		}
		if now.Sub(start) < threshold {
			continue
		}
		unlock, ok := nativeAttachLocks.TryLock("handoff-send\x00" + aid + "\x00" + sid)
		if !ok {
			delete(since, key)
			continue
		}
		// Snapshot lease state without holding the global view lock across SQLite or gRPC I/O.
		genBefore, inactive := h.views.checkInactiveAndGen(key, now)
		if !inactive {
			unlock()
			delete(since, key)
			continue
		}
		if err := h.store.SetPreference(ctx, sleepPreferenceKey(aid, sid), true, true); err != nil {
			unlock()
			return err
		}
		// Re-verify lease generation before closing so a concurrent view renewal aborts sleep.
		genCheck, stillInactive := h.views.checkInactiveAndGen(key, now)
		if !stillInactive || genCheck != genBefore {
			_, _ = h.store.DeletePreference(ctx, sleepPreferenceKey(aid, sid))
			unlock()
			delete(since, key)
			continue
		}
		receipt, closeErr := h.client.Session.CloseSession(ctx, &pb.CloseSessionRequest{Meta: newCommandMeta("", ""), Session: s.Session})
		genAfter, postInactive := h.views.checkInactiveAndGen(key, now)
		renewedDuringClose := !postInactive || genAfter != genBefore
		if closeErr != nil || confirmedReceipt(receipt) != nil || renewedDuringClose {
			_, _ = h.store.DeletePreference(ctx, sleepPreferenceKey(aid, sid))
		}
		unlock()
		delete(since, key)
		if closeErr == nil && confirmedReceipt(receipt) == nil && !renewedDuringClose {
			slog.Info("idle session suspended", "agent_id", aid, "session_id", sid, "kind", kind)
		}
	}
	for key := range since {
		if !seen[key] {
			delete(since, key)
		}
	}
	return nil
}
