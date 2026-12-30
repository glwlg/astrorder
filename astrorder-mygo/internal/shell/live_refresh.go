package shell

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

const (
	liveTurnRefreshDelay  = 200 * time.Millisecond
	liveMsgRefreshDelay   = 250 * time.Millisecond
	liveUsageMinInterval  = 2500 * time.Millisecond
	liveRefreshReqTimeout = 12 * time.Second
)

type pendingLiveRefresh struct {
	timer        *time.Timer
	needCommands bool
	needUsage    bool
}

func (w *Workbench) stopLiveRefreshTimers() {
	if w == nil {
		return
	}
	w.liveRefreshMu.Lock()
	pending := w.liveRefreshPending
	w.liveRefreshPending = nil
	w.liveRefreshMu.Unlock()
	for _, entry := range pending {
		if entry != nil && entry.timer != nil {
			entry.timer.Stop()
		}
	}
}

func resolveEventSessionScope(ev api.EventEnvelope) (string, string) {
	aid := strings.TrimSpace(ev.AgentID)
	sid := strings.TrimSpace(ev.SessionID)
	if aid != "" && sid != "" {
		return aid, sid
	}
	if len(ev.Data) == 0 {
		return aid, sid
	}
	var payload struct {
		ID        string `json:"id"`
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(ev.Data, &payload) == nil {
		if aid == "" {
			aid = strings.TrimSpace(payload.AgentID)
		}
		if sid == "" {
			sid = strings.TrimSpace(payload.SessionID)
			if sid == "" && ev.Type == "session.upsert" {
				sid = strings.TrimSpace(payload.ID)
			}
		}
	}
	return aid, sid
}

// capturePreEventRefreshState snapshots the minimal pre-reduction state needed to
// detect running->idle transitions and new turn_id boundaries without extra allocations
// on unrelated events.
func (w *Workbench) capturePreEventRefreshState(ev api.EventEnvelope) (prevStatus string, newTurnID bool) {
	if w == nil || w.store == nil {
		return "", false
	}
	switch ev.Type {
	case "session.upsert":
		aid, sid := resolveEventSessionScope(ev)
		if aid == "" || sid == "" {
			return "", false
		}
		key := api.ScopeKey(aid, sid)
		w.store.Read(func(st *state.State) {
			if sess, ok := st.Sessions[key]; ok {
				prevStatus = sess.Status
			}
		})
		return prevStatus, false

	case "message.upsert", "message.delta":
		var meta struct {
			TurnID    string `json:"turn_id"`
			AgentID   string `json:"agent_id"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(ev.Data, &meta) != nil {
			return "", false
		}
		turnID := strings.TrimSpace(meta.TurnID)
		if turnID == "" {
			return "", false
		}
		aid := strings.TrimSpace(ev.AgentID)
		if aid == "" {
			aid = strings.TrimSpace(meta.AgentID)
		}
		sid := strings.TrimSpace(ev.SessionID)
		if sid == "" {
			sid = strings.TrimSpace(meta.SessionID)
		}
		if aid == "" || sid == "" {
			return "", false
		}
		key := api.ScopeKey(aid, sid)
		w.store.Read(func(st *state.State) {
			if st.ActiveSessionKey != key {
				return
			}
			msgs := st.Messages[key]
			if len(msgs) == 0 {
				return
			}
			for i := len(msgs) - 1; i >= 0; i-- {
				if msgs[i].TurnID == turnID {
					return
				}
			}
			newTurnID = true
		})
		return "", newTurnID

	default:
		return "", false
	}
}

func codexNotificationMethod(data json.RawMessage) string {
	if len(data) == 0 {
		return ""
	}
	var payload struct {
		Method string `json:"method"`
		Frame  struct {
			Method string `json:"method"`
		} `json:"frame"`
	}
	if json.Unmarshal(data, &payload) != nil {
		return ""
	}
	if m := strings.TrimSpace(payload.Frame.Method); m != "" {
		return m
	}
	return strings.TrimSpace(payload.Method)
}

func isActiveRunStatus(status string) bool {
	return status == "running" || status == "waiting_approval"
}

func isTerminalRunStatus(status string) bool {
	return status == "idle" || status == "error"
}

// handleLiveEventRefresh keeps native transcript messages, queued commands, and
// token usage synchronized during and after live Codex/Claude/Antigravity runs
// (mirroring frontend/src/hooks/useEventStream.ts).
func (w *Workbench) handleLiveEventRefresh(ctx context.Context, ev api.EventEnvelope, prevStatus string, newTurnID bool) {
	if w == nil || w.store == nil || w.client == nil {
		return
	}
	aid, sid := resolveEventSessionScope(ev)
	if aid == "" || sid == "" {
		return
	}
	key := api.ScopeKey(aid, sid)

	var activeKey string
	var curStatus string
	w.store.Read(func(st *state.State) {
		activeKey = st.ActiveSessionKey
		if sess, ok := st.Sessions[key]; ok {
			curStatus = sess.Status
		}
	})
	isActive := activeKey == key

	switch ev.Type {
	case "codex.notification":
		if codexNotificationMethod(ev.Data) != "turn/completed" {
			return
		}
		if isActive {
			w.scheduleLiveSessionRefresh(ctx, aid, sid, liveTurnRefreshDelay, true, true)
		} else {
			w.invalidateInactiveMessages(key)
		}

	case "hermes.command_complete":
		if isActive {
			w.scheduleLiveSessionRefresh(ctx, aid, sid, liveTurnRefreshDelay, true, true)
		} else {
			w.invalidateInactiveMessages(key)
		}

	case "session.upsert":
		if isActiveRunStatus(prevStatus) && isTerminalRunStatus(curStatus) {
			if isActive {
				w.scheduleLiveSessionRefresh(ctx, aid, sid, liveTurnRefreshDelay, true, true)
			} else {
				w.invalidateInactiveMessages(key)
			}
		}

	case "transcript.invalidate":
		if isActive {
			w.scheduleLiveSessionRefresh(ctx, aid, sid, liveMsgRefreshDelay, false, false)
		} else {
			w.invalidateInactiveMessages(key)
		}

	case "message.upsert", "message.delta":
		if isActive && newTurnID {
			w.scheduleLiveSessionRefresh(ctx, aid, sid, liveMsgRefreshDelay, false, true)
		}

	case "token.usage":
		if isActive {
			w.refreshLiveSessionUsageThrottled(ctx, aid, sid)
		}
	}
}

func (w *Workbench) invalidateInactiveMessages(key string) {
	if w == nil || w.store == nil || key == "" {
		return
	}
	w.store.Update(func(st *state.State) {
		if st.MessagesLoaded != nil {
			delete(st.MessagesLoaded, key)
		}
	})
}

func (w *Workbench) scheduleLiveSessionRefresh(ctx context.Context, agentID, sessionID string, delay time.Duration, needCommands, needUsage bool) {
	if w == nil || w.client == nil || agentID == "" || sessionID == "" {
		return
	}
	key := api.ScopeKey(agentID, sessionID)

	w.liveRefreshMu.Lock()
	if w.liveRefreshPending == nil {
		w.liveRefreshPending = make(map[string]*pendingLiveRefresh)
	}
	entry := w.liveRefreshPending[key]
	if entry == nil {
		entry = &pendingLiveRefresh{}
		w.liveRefreshPending[key] = entry
	}
	if needCommands {
		entry.needCommands = true
	}
	if needUsage {
		entry.needUsage = true
	}
	if entry.timer != nil {
		entry.timer.Stop()
	}
	entry.timer = time.AfterFunc(delay, func() {
		w.liveRefreshMu.Lock()
		cur := w.liveRefreshPending[key]
		if cur != entry {
			w.liveRefreshMu.Unlock()
			return
		}
		delete(w.liveRefreshPending, key)
		doCmds := cur.needCommands
		doUsage := cur.needUsage
		w.liveRefreshMu.Unlock()

		w.executeLiveSessionRefresh(ctx, agentID, sessionID, doCmds, doUsage)
	})
	w.liveRefreshMu.Unlock()
}

func (w *Workbench) executeLiveSessionRefresh(parentCtx context.Context, agentID, sessionID string, needCommands, needUsage bool) {
	if w == nil || w.client == nil || w.store == nil {
		return
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if parentCtx.Err() != nil {
		return
	}
	reqCtx, cancel := context.WithTimeout(parentCtx, liveRefreshReqTimeout)
	defer cancel()

	key := api.ScopeKey(agentID, sessionID)
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		msgs, nextCursor, err := w.client.ListMessages(reqCtx, sessionID, agentID, "", 50)
		if err != nil {
			return
		}
		w.store.SetMessages(agentID, sessionID, msgs, nextCursor)
	}()

	if needCommands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmds, err := w.client.ListCommands(reqCtx, sessionID, agentID)
			if err != nil {
				return
			}
			w.store.SetCommands(agentID, sessionID, cmds)
		}()
	}

	if needUsage {
		wg.Add(1)
		go func() {
			defer wg.Done()
			usage, err := w.client.GetSessionUsage(reqCtx, sessionID, agentID)
			if err != nil {
				return
			}
			if usage.ContextWindow > 0 || usage.TotalTokens > 0 || usage.LastInputTokens > 0 {
				w.store.Update(func(st *state.State) {
					st.UsageBySession[key] = usage
				})
			}
		}()
	}

	wg.Wait()
}

func (w *Workbench) refreshLiveSessionUsageThrottled(parentCtx context.Context, agentID, sessionID string) {
	if w == nil || w.client == nil || w.store == nil || agentID == "" || sessionID == "" {
		return
	}
	key := api.ScopeKey(agentID, sessionID)
	now := time.Now()
	w.liveRefreshMu.Lock()
	if w.liveUsageAt == nil {
		w.liveUsageAt = make(map[string]time.Time)
	}
	if last, ok := w.liveUsageAt[key]; ok && now.Sub(last) < liveUsageMinInterval {
		w.liveRefreshMu.Unlock()
		return
	}
	w.liveUsageAt[key] = now
	w.liveRefreshMu.Unlock()

	go func() {
		if parentCtx == nil {
			parentCtx = context.Background()
		}
		if parentCtx.Err() != nil {
			return
		}
		reqCtx, cancel := context.WithTimeout(parentCtx, 8*time.Second)
		defer cancel()
		usage, err := w.client.GetSessionUsage(reqCtx, sessionID, agentID)
		if err != nil {
			return
		}
		if usage.ContextWindow > 0 || usage.TotalTokens > 0 || usage.LastInputTokens > 0 {
			w.store.Update(func(st *state.State) {
				st.UsageBySession[key] = usage
			})
		}
	}()
}
