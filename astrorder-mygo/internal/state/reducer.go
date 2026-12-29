package state

import (
	"encoding/json"
	"strings"
	"time"

	"astrorder.dev/mygo/internal/api"
)

const maxSeenEvents = 2048

// ApplyBootstrap hydrates the Store from GET /api/v1/bootstrap.
func (s *Store) ApplyBootstrap(b api.BootstrapPayload) {
	s.Update(func(st *State) {
		if b.Cursor > st.Cursor {
			st.Cursor = b.Cursor
		}
		st.ResyncRequired = false

		st.Agents = make(map[string]api.Agent, len(b.Agents))
		for _, ag := range b.Agents {
			if ag.ID != "" {
				st.Agents[ag.ID] = ag
			}
		}

		st.Projects = append([]api.Project(nil), b.Projects...)

		prevSessions := st.Sessions
		st.Sessions = make(map[string]api.Session, len(b.Sessions))
		for _, sess := range b.Sessions {
			if sess.ID != "" && sess.AgentID != "" {
				key := sess.Key()
				st.Sessions[key] = sess
				if prev, hadPrev := prevSessions[key]; hadPrev && st.SessionLastMessageAt != nil && !st.MessagesLoaded[key] {
					if CompareSessionTime(sess.UpdatedAt, prev.UpdatedAt) > 0 {
						delete(st.SessionLastMessageAt, key)
					}
				}
			}
		}
		for k := range st.SessionLastMessageAt {
			if _, ok := st.Sessions[k]; !ok {
				delete(st.SessionLastMessageAt, k)
			}
		}

		st.ReadMarkers = b.SessionReadMarkers()

		if st.LatestNotifications == nil {
			st.LatestNotifications = make(map[string]api.EventNotification)
		}
		if st.UnreadSessions == nil {
			st.UnreadSessions = make(map[string]bool)
		}
		// Hydrate latest non-silent, non-group notifications per session and compute
		// initial UnreadSessions against persisted ReadMarkers (1:1 useSessionUnread.ts).
		if len(b.Notifications) > 0 {
			for _, notice := range b.Notifications {
				if notice.SilentInApp || strings.TrimSpace(notice.GroupID) != "" {
					continue
				}
				aid := strings.TrimSpace(notice.AgentID)
				sid := strings.TrimSpace(notice.SessionID)
				if aid == "" || sid == "" {
					continue
				}
				key := api.ScopeKey(aid, sid)
				if prev, exists := st.LatestNotifications[key]; !exists || notice.Cursor >= prev.Cursor {
					st.LatestNotifications[key] = notice
				}
			}
		}
		for key, notice := range st.LatestNotifications {
			sess, exists := st.Sessions[key]
			if !exists || sess.Archived || IsHiddenRailSession(sess) {
				delete(st.UnreadSessions, key)
				continue
			}
			if key == st.ActiveSessionKey && !st.Noosphere.ChatHomeActive {
				delete(st.UnreadSessions, key)
				continue
			}
			if isNotificationReadLocked(st.ReadMarkers, key, notice) {
				delete(st.UnreadSessions, key)
			} else {
				st.UnreadSessions[key] = true
			}
		}
		// Drop stale unread flags for deleted/archived sessions.
		for k := range st.UnreadSessions {
			sess, ok := st.Sessions[k]
			if !ok || sess.Archived || IsHiddenRailSession(sess) {
				delete(st.UnreadSessions, k)
			}
		}

		if b.Cursor == 0 || b.Cursor >= st.Cursor {
			bySession := make(map[string][]api.Command)
			// Preserve only terminal historical commands that are not active enqueues, then apply live snapshot.
			for key, existingList := range st.Commands {
				for _, existing := range existingList {
					if existing.Action != "enqueue" || isTerminalCommandState(existing.State) {
						if existing.State != "failed" {
							bySession[key] = append(bySession[key], existing)
						}
					}
				}
			}
			for _, cmd := range b.Commands {
				if cmd.ID == "" || cmd.AgentID == "" || cmd.SessionID == "" {
					continue
				}
				key := api.ScopeKey(cmd.AgentID, cmd.SessionID)
				bySession[key] = mergeCommandInSlice(bySession[key], cmd)
			}
			st.Commands = bySession
		}

		if len(b.Tasks) > 0 {
			bySession := make(map[string][]api.Task)
			for _, task := range b.Tasks {
				key := api.ScopeKey(task.AgentID, task.SessionID)
				bySession[key] = append(bySession[key], task)
			}
			st.Tasks = bySession
			for key, tasks := range bySession {
				st.ProcessSteps[key] = deriveProcessSteps(st.Messages[key], tasks)
			}
		}

		if len(b.Approvals) > 0 {
			st.Approvals = make(map[string]api.Approval, len(b.Approvals))
			for _, ap := range b.Approvals {
				if ap.ID != "" {
					st.Approvals[ap.ID] = ap
					if (ap.State == "" || ap.State == "pending") && ap.AgentID != "" && ap.SessionID != "" {
						key := api.ScopeKey(ap.AgentID, ap.SessionID)
						if key != st.ActiveSessionKey || st.Noosphere.ChatHomeActive {
							st.UnreadSessions[key] = true
						}
					}
				}
			}
		}
	})
}

func isNotificationReadLocked(markers map[string]api.SessionReadMarker, key string, notice api.EventNotification) bool {
	if len(markers) == 0 {
		return false
	}
	marker, ok := markers[key]
	if !ok {
		// Support legacy single-colon "agent:session" marker keys as fallback.
		alt := strings.Replace(key, "::", ":", 1)
		marker, ok = markers[alt]
		if !ok {
			return false
		}
	}
	if notice.Key != "" && marker.NoticeKey == notice.Key {
		return true
	}
	if marker.Cursor > 0 && notice.Cursor > 0 && marker.Cursor >= notice.Cursor {
		return true
	}
	return false
}

// ApplyPreferences merges server WorkspacePreferences (pins, project order, project appearances).
func (s *Store) ApplyPreferences(p api.WorkspacePreferences) {
	s.Update(func(st *State) {
		if p.Appearance != nil {
			st.ProjectAppearances = make(map[string]api.ProjectAppearance, len(p.Appearance))
			for k, v := range p.Appearance {
				st.ProjectAppearances[k] = v
			}
		}
		if p.SessionPins != nil {
			st.SessionPins = make(map[string]bool, len(p.SessionPins))
			for k, v := range p.SessionPins {
				if v {
					st.SessionPins[k] = true
				}
			}
		}
		st.PinnedProjects = make(map[string]bool, len(p.PinnedProjects))
		for _, pk := range p.PinnedProjects {
			st.PinnedProjects[pk] = true
		}
		st.ProjectOrder = append([]string(nil), p.ProjectOrder...)
	})
}

// ApplyEvent reduces one real-time EventEnvelope into Store state mutations.
// Returns true if the store changed and subscribers were notified.
func (s *Store) ApplyEvent(ev api.EventEnvelope) bool {
	if ev.Type == "" {
		return false
	}
	s.mu.Lock()
	changed := reduceEventLocked(&s.state, ev)
	if !changed {
		s.mu.Unlock()
		return false
	}
	cbs := s.notifyLocked()
	s.mu.Unlock()
	fireListeners(cbs)
	return true
}

func reduceEventLocked(st *State, ev api.EventEnvelope) bool {
	// Deduplicate by (agent_id, id) when an event ID is supplied.
	if ev.ID != "" {
		dedupKey := ev.AgentID + "\x00" + ev.ID
		if _, dup := st.seenEventSet[dedupKey]; dup {
			return false
		}
		st.seenEventSet[dedupKey] = struct{}{}
		st.seenEventOrder = append(st.seenEventOrder, dedupKey)
		if len(st.seenEventOrder) > maxSeenEvents {
			evict := st.seenEventOrder[0]
			st.seenEventOrder = st.seenEventOrder[1:]
			delete(st.seenEventSet, evict)
		}
	}

	if ev.Cursor > st.Cursor {
		st.Cursor = ev.Cursor
	}

	switch ev.Type {
	case "resync_required":
		st.ResyncRequired = true
		return true

	case "concierge.state":
		var cs api.ConciergeLiveState
		if json.Unmarshal(ev.Data, &cs) != nil {
			return false
		}
		cp := cs
		st.Noosphere.Concierge = &cp
		st.Noosphere.ConciergeBound = cs.BoundMode
		return true

	case "agent.upsert":
		var ag api.Agent
		if json.Unmarshal(ev.Data, &ag) != nil || ag.ID == "" {
			return false
		}
		st.Agents[ag.ID] = ag
		return true

	case "project.upsert":
		var proj api.Project
		if json.Unmarshal(ev.Data, &proj) != nil || proj.ID == "" {
			return false
		}
		for i, existing := range st.Projects {
			if existing.ID == proj.ID {
				st.Projects[i] = proj
				return true
			}
		}
		st.Projects = append(st.Projects, proj)
		return true

	case "project.delete":
		var data struct {
			ProjectKey      string `json:"project_key"`
			ProjectID       string `json:"project_id"`
			SourceID        string `json:"source_id"`
			Workspace       string `json:"workspace"`
			DeletedSessions []struct {
				AgentID string `json:"agent_id"`
				ID      string `json:"id"`
			} `json:"deleted_sessions"`
		}
		if json.Unmarshal(ev.Data, &data) != nil {
			return false
		}
		next := make([]api.Project, 0, len(st.Projects))
		for _, p := range st.Projects {
			matchKey := data.ProjectKey != "" && p.ID == data.ProjectKey
			matchID := data.ProjectID != "" && p.ProjectID == data.ProjectID && (data.SourceID == "" || p.SourceID == data.SourceID)
			matchWS := data.Workspace != "" && p.Workspace == data.Workspace
			if matchKey || matchID || matchWS {
				continue
			}
			next = append(next, p)
		}
		st.Projects = next
		for _, ds := range data.DeletedSessions {
			key := api.ScopeKey(ds.AgentID, ds.ID)
			delete(st.Sessions, key)
			delete(st.SessionLastMessageAt, key)
		}
		return true

	case "session.upsert":
		var sess api.Session
		if json.Unmarshal(ev.Data, &sess) != nil || sess.ID == "" || sess.AgentID == "" {
			return false
		}
		key := sess.Key()
		prev, hadPrev := st.Sessions[key]
		if hadPrev && prev.Ephemeral {
			sess.Ephemeral = true
		}
		// Protect an idle active session from metadata/attach session.upsert announcements
		// refreshing its timestamp to "刚刚" when no conversation turn occurred.
		activeTransition := sess.Status == "running" || sess.Status == "waiting_approval" ||
			(hadPrev && (prev.Status == "running" || prev.Status == "waiting_approval"))
		if hadPrev && key == st.ActiveSessionKey && !activeTransition && strings.TrimSpace(prev.UpdatedAt) != "" {
			sess.UpdatedAt = prev.UpdatedAt
		}
		st.Sessions[key] = sess
		if st.SessionLastMessageAt != nil {
			if activeTransition {
				if nextTS, ok := ParseSessionTime(sess.UpdatedAt); ok {
					if prevMsgTS, hasPrev := ParseSessionTime(st.SessionLastMessageAt[key]); !hasPrev || nextTS.After(prevMsgTS) {
						st.SessionLastMessageAt[key] = formatCanonicalSessionTime(nextTS)
					}
				}
			} else if hadPrev && key != st.ActiveSessionKey && CompareSessionTime(sess.UpdatedAt, prev.UpdatedAt) > 0 {
				delete(st.SessionLastMessageAt, key)
			}
		}
		if sess.Status != "running" {
			delete(st.StreamingMessageIDs, key)
		}
		// Mark unread when a non-active session finishes a run or transitions to error/waiting_approval.
		if key != st.ActiveSessionKey && hadPrev && prev.Status != sess.Status {
			if (prev.Status == "running" && (sess.Status == "idle" || sess.Status == "error")) || sess.Status == "waiting_approval" {
				st.UnreadSessions[key] = true
			}
		}
		return true

	case "session.delete":
		var data struct {
			ID      string `json:"id"`
			AgentID string `json:"agent_id"`
		}
		_ = json.Unmarshal(ev.Data, &data)
		sid := firstNonEmptyStr(data.ID, ev.SessionID)
		aid := firstNonEmptyStr(data.AgentID, ev.AgentID)
		if sid == "" || aid == "" {
			return false
		}
		key := api.ScopeKey(aid, sid)
		delete(st.Sessions, key)
		delete(st.Messages, key)
		delete(st.SessionLastMessageAt, key)
		delete(st.UnreadSessions, key)
		delete(st.ProcessSteps, key)
		if st.ActiveSessionKey == key {
			st.ActiveSessionKey = ""
		}
		return true

	case "notification.created":
		var notice api.EventNotification
		if json.Unmarshal(ev.Data, &notice) != nil {
			return false
		}
		if notice.Cursor == 0 && ev.Cursor > 0 {
			notice.Cursor = ev.Cursor
		}
		if notice.AgentID == "" {
			notice.AgentID = ev.AgentID
		}
		if notice.SessionID == "" {
			notice.SessionID = ev.SessionID
		}
		if notice.SilentInApp || strings.TrimSpace(notice.GroupID) != "" || notice.AgentID == "" || notice.SessionID == "" {
			return false
		}
		key := api.ScopeKey(notice.AgentID, notice.SessionID)
		if st.LatestNotifications == nil {
			st.LatestNotifications = make(map[string]api.EventNotification)
		}
		if prev, exists := st.LatestNotifications[key]; !exists || notice.Cursor >= prev.Cursor {
			st.LatestNotifications[key] = notice
		}
		if sess, ok := st.Sessions[key]; ok && (sess.Archived || IsHiddenRailSession(sess)) {
			return true
		}
		if key != st.ActiveSessionKey || st.Noosphere.ChatHomeActive {
			if !isNotificationReadLocked(st.ReadMarkers, key, notice) {
				st.UnreadSessions[key] = true
			}
		}
		return true

	case "session.read_markers":
		var data struct {
			Markers map[string]json.RawMessage `json:"markers"`
		}
		if json.Unmarshal(ev.Data, &data) != nil {
			return false
		}
		for k, raw := range data.Markers {
			if m, ok := api.DecodeReadMarker(raw); ok {
				st.ReadMarkers[k] = m
				delete(st.UnreadSessions, k)
			}
		}
		return true

	case "message.delta", "message.upsert":
		return reduceMessageLocked(st, ev)

	case "command.upsert":
		cmd, ok := decodeCommandEvent(ev)
		if !ok {
			return false
		}
		key := api.ScopeKey(cmd.AgentID, cmd.SessionID)
		next, changed := upsertCommandInSlice(st.Commands[key], cmd)
		if !changed {
			return false
		}
		st.Commands[key] = next
		return true

	case "task.upsert", "task.live":
		var task api.Task
		if json.Unmarshal(ev.Data, &task) != nil || task.ID == "" || task.SessionID == "" || task.AgentID == "" {
			return false
		}
		key := api.ScopeKey(task.AgentID, task.SessionID)
		list := st.Tasks[key]
		updated := false
		for i, existing := range list {
			if existing.ID == task.ID {
				list[i] = task
				updated = true
				break
			}
		}
		if !updated {
			list = append(list, task)
		}
		st.Tasks[key] = list
		st.ProcessSteps[key] = deriveProcessSteps(st.Messages[key], list)
		return true

	case "approval.upsert":
		var ap api.Approval
		if json.Unmarshal(ev.Data, &ap) != nil || ap.ID == "" {
			return false
		}
		if ap.AgentID == "" {
			ap.AgentID = ev.AgentID
		}
		if ap.SessionID == "" {
			ap.SessionID = ev.SessionID
		}
		st.Approvals[ap.ID] = ap
		if ap.AgentID != "" && ap.SessionID != "" {
			key := api.ScopeKey(ap.AgentID, ap.SessionID)
			if ap.State == "pending" && key != st.ActiveSessionKey {
				st.UnreadSessions[key] = true
			}
		}
		return true

	case "bot_group.upsert", "group.upsert":
		var grp api.BotGroup
		if json.Unmarshal(ev.Data, &grp) != nil || strings.TrimSpace(grp.ID) == "" {
			return false
		}
		if st.BotGroups == nil {
			st.BotGroups = make(map[string]api.BotGroup)
		}
		st.BotGroups[grp.ID] = grp
		var extra struct {
			Coordination *struct {
				Status string `json:"status"`
			} `json:"coordination"`
		}
		if json.Unmarshal(ev.Data, &extra) == nil && extra.Coordination != nil {
			if st.BotGroupCoordination == nil {
				st.BotGroupCoordination = make(map[string]string)
			}
			st.BotGroupCoordination[grp.ID] = strings.TrimSpace(extra.Coordination.Status)
		} else if st.BotGroupCoordination != nil {
			delete(st.BotGroupCoordination, grp.ID)
		}
		recomputeGroupsBusyLocked(st)
		return true

	case "bot_group.delete", "group.delete":
		var data struct {
			ID      string `json:"id"`
			GroupID string `json:"group_id"`
		}
		if json.Unmarshal(ev.Data, &data) != nil {
			return false
		}
		gid := firstNonEmptyStr(data.ID, data.GroupID)
		if gid == "" {
			return false
		}
		delete(st.BotGroups, gid)
		delete(st.BotGroupCoordination, gid)
		recomputeGroupsBusyLocked(st)
		return true

	case "git.branch.changed":
		var data struct {
			Workspace string `json:"workspace"`
			Branch    string `json:"branch"`
		}
		if json.Unmarshal(ev.Data, &data) != nil || data.Branch == "" {
			return false
		}
		if st.Sidecar.GitStatus.Workspace == "" || st.Sidecar.GitStatus.Workspace == data.Workspace {
			st.Sidecar.GitStatus.CurrentBranch = data.Branch
			st.Sidecar.GitStatus.Branch = data.Branch
		}
		if st.Composer.WorktreePath == "" || st.Composer.WorktreePath == data.Workspace {
			st.Composer.WorktreeBranch = data.Branch
		}
		return true

	default:
		return false
	}
}

func reduceMessageLocked(st *State, ev api.EventEnvelope) bool {
	var msg api.Message
	if json.Unmarshal(ev.Data, &msg) != nil || msg.ID == "" {
		return false
	}
	if msg.SessionID == "" {
		msg.SessionID = ev.SessionID
	}
	if msg.AgentID == "" {
		msg.AgentID = ev.AgentID
	}
	if msg.SessionID == "" || msg.AgentID == "" {
		return false
	}

	key := api.ScopeKey(msg.AgentID, msg.SessionID)
	list := st.Messages[key]
	prevIdx := -1
	for i := range list {
		if list[i].ID == msg.ID {
			prevIdx = i
			break
		}
	}

	var prev *api.Message
	if prevIdx >= 0 {
		cp := list[prevIdx]
		prev = &cp
	}

	pending := ""
	if st.messageCatchUp[key] != nil {
		pending = st.messageCatchUp[key][msg.ID]
	}

	if prev != nil && ev.Type == "message.delta" {
		delta := msg.EffectiveText()
		combined := prev.EffectiveText() + delta
		if pending != "" {
			switch {
			case strings.HasPrefix(pending, delta):
				combined = prev.EffectiveText()
				pending = pending[len(delta):]
			case strings.HasPrefix(delta, pending):
				combined = prev.EffectiveText() + delta[len(pending):]
				pending = ""
			default:
				if len(pending) <= len(prev.EffectiveText()) {
					combined = prev.EffectiveText()[:len(prev.EffectiveText())-len(pending)] + delta
				}
				pending = ""
			}
		}
		merged := *prev
		merged.Text = combined
		if msg.Thinking != "" {
			merged.Thinking += msg.Thinking
		}
		if msg.Reasoning != "" {
			merged.Reasoning += msg.Reasoning
		}
		if msg.CommandID != "" {
			merged.CommandID = msg.CommandID
		}
		if msg.Kind != "" {
			merged.Kind = msg.Kind
		}
		if msg.Role != "" {
			merged.Role = msg.Role
		}
		if msg.Tool != nil {
			merged.Tool = msg.Tool
		}
		msg = merged
	} else if prev != nil && ev.Type == "message.upsert" {
		if msg.EffectiveText() == "" && prev.EffectiveText() != "" && msg.Role == "assistant" {
			// Guard against empty upsert clobbering already-streamed content before catch-up arrives.
			pending = prev.EffectiveText()
			msg.Text = prev.EffectiveText()
		} else {
			pending = ""
		}
		if msg.CreatedAt == "" {
			msg.CreatedAt = prev.CreatedAt
		}
		if msg.TurnID == "" {
			msg.TurnID = prev.TurnID
		}
		if msg.CommandID == "" {
			msg.CommandID = prev.CommandID
		}
	}

	if pending != "" {
		if st.messageCatchUp[key] == nil {
			st.messageCatchUp[key] = make(map[string]string)
		}
		st.messageCatchUp[key][msg.ID] = pending
	} else if st.messageCatchUp[key] != nil {
		delete(st.messageCatchUp[key], msg.ID)
	}

	if prevIdx >= 0 {
		list[prevIdx] = msg
	} else {
		// Reconcile optimistic user bubble once a real user message lands.
		if msg.Role == "user" && !strings.HasPrefix(msg.ID, "optimistic-") {
			filtered := make([]api.Message, 0, len(list)+1)
			for _, existing := range list {
				if strings.HasPrefix(existing.ID, "optimistic-") && existing.Role == "user" {
					if (msg.CommandID != "" && existing.CommandID == msg.CommandID) || strings.TrimSpace(existing.EffectiveText()) == strings.TrimSpace(msg.EffectiveText()) {
						continue
					}
				}
				filtered = append(filtered, existing)
			}
			list = filtered
		}
		list = append(list, msg)
	}
	st.Messages[key] = list

	// Advance session latest-message activity time when a live user/assistant message carries a valid timestamp.
	if msg.Role == "user" || msg.Role == "assistant" {
		if msgAt, ok := latestMessageTime([]api.Message{msg}); ok {
			if st.SessionLastMessageAt == nil {
				st.SessionLastMessageAt = make(map[string]string)
			}
			if CompareSessionTime(msgAt, st.SessionLastMessageAt[key]) > 0 {
				st.SessionLastMessageAt[key] = msgAt
			}
			if sess, okSess := st.Sessions[key]; okSess && CompareSessionTime(msgAt, sess.UpdatedAt) > 0 {
				sess.UpdatedAt = msgAt
				st.Sessions[key] = sess
			}
		}
	}

	// Reconcile any queued commands that match a real delivered user message
	// so dispatched messages never linger in "排队中".
	if msg.Role == "user" && !strings.HasPrefix(msg.ID, "optimistic-") {
		reconcileQueuedCommandsForUserMessageLocked(st, key, msg)
	}

	// Track live streaming status strictly on streaming assistant text deltas (never thinking/tool upserts).
	isActivity := msg.Kind == "thinking" || msg.Kind == "reasoning" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0
	if !isActivity && msg.Role == "assistant" {
		if ev.Type == "message.delta" {
			streams := st.StreamingMessageIDs[key]
			if streams == nil {
				streams = make(map[string]bool)
				st.StreamingMessageIDs[key] = streams
			}
			streams[msg.ID] = true
		} else if ev.Type == "message.upsert" && (msg.CompletedAt != "" || msg.EffectiveText() != "") {
			if streams := st.StreamingMessageIDs[key]; streams != nil {
				delete(streams, msg.ID)
			}
		}
	}

	// Rebuild ProcessStep timeline whenever thinking or tool activity arrives.
	if msg.Kind == "thinking" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0 {
		st.ProcessSteps[key] = deriveProcessSteps(list, st.Tasks[key])
	}

	// Mark unread dot on non-active sessions when new assistant content lands.
	if key != st.ActiveSessionKey && msg.Role == "assistant" && msg.Kind != "thinking" && msg.EffectiveText() != "" {
		st.UnreadSessions[key] = true
	}
	return true
}

func isTerminalCommandState(state string) bool {
	return state == "completed" || state == "failed" || state == "cancelled"
}

func commandStateRank(state string) int {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued":
		return 1
	case "received":
		return 2
	case "accepted":
		return 3
	case "running":
		return 4
	case "unknown":
		return 5
	case "completed", "failed", "cancelled":
		return 6
	default:
		return 0
	}
}

func decodeCommandEvent(ev api.EventEnvelope) (api.Command, bool) {
	var cmd api.Command
	if err := json.Unmarshal(ev.Data, &cmd); err != nil {
		// Resilient fallback so malformed optional fields (e.g. non-object attachments)
		// never drop a queued -> received/running/completed state transition.
		var minimal struct {
			ID        string `json:"id"`
			SessionID string `json:"session_id"`
			AgentID   string `json:"agent_id"`
			Action    string `json:"action"`
			State     string `json:"state"`
			Text      string `json:"text"`
			CreatedAt string `json:"created_at"`
			Error     string `json:"error"`
		}
		if json.Unmarshal(ev.Data, &minimal) != nil {
			return api.Command{}, false
		}
		cmd = api.Command{
			ID:        minimal.ID,
			SessionID: minimal.SessionID,
			AgentID:   minimal.AgentID,
			Action:    minimal.Action,
			State:     minimal.State,
			Text:      minimal.Text,
			CreatedAt: minimal.CreatedAt,
			Error:     minimal.Error,
		}
	}
	if cmd.AgentID == "" {
		cmd.AgentID = ev.AgentID
	}
	if cmd.SessionID == "" {
		cmd.SessionID = ev.SessionID
	}
	if cmd.ID == "" || cmd.SessionID == "" || cmd.AgentID == "" {
		return api.Command{}, false
	}
	return cmd, true
}

func mergeCommandFields(existing, incoming api.Command) api.Command {
	merged := incoming
	if merged.Action == "" {
		merged.Action = existing.Action
	}
	if merged.Text == "" {
		merged.Text = existing.Text
	}
	if len(merged.Attachments) == 0 && len(existing.Attachments) > 0 {
		merged.Attachments = existing.Attachments
	}
	if merged.CreatedAt == "" {
		merged.CreatedAt = existing.CreatedAt
	}
	return merged
}

func upsertCommandInSlice(list []api.Command, incoming api.Command) ([]api.Command, bool) {
	for i, existing := range list {
		if existing.ID == incoming.ID {
			if isTerminalCommandState(existing.State) && !isTerminalCommandState(incoming.State) {
				return list, false
			}
			// Never regress an already-claimed/running command back to "queued"
			// (e.g. when a slow POST /api/v1/commands response lands after WS command.upsert).
			if commandStateRank(existing.State) > commandStateRank(incoming.State) {
				return list, false
			}
			list[i] = mergeCommandFields(existing, incoming)
			return list, true
		}
	}
	return append(list, incoming), true
}

func mergeCommandInSlice(list []api.Command, incoming api.Command) []api.Command {
	next, _ := upsertCommandInSlice(list, incoming)
	return next
}

func stripFilesMentionedWrapperForMatch(text string) string {
	const header = "# Files mentioned by the user:"
	const reqMarker = "## My request:"
	if strings.Contains(text, header) {
		if idx := strings.Index(text, reqMarker); idx >= 0 {
			return strings.TrimSpace(text[idx+len(reqMarker):])
		}
	}
	return strings.TrimSpace(text)
}

func reconcileQueuedCommandsForUserMessageLocked(st *State, key string, msg api.Message) {
	cmds := st.Commands[key]
	if len(cmds) == 0 {
		return
	}
	msgText := stripFilesMentionedWrapperForMatch(msg.EffectiveText())
	msgTime, hasMsgTime := parseEventTime(msg.CreatedAt)
	changed := false
	for i := range cmds {
		cmd := cmds[i]
		if cmd.State != "queued" {
			continue
		}
		if msg.CommandID != "" && cmd.ID == msg.CommandID {
			cmds[i].State = "running"
			changed = true
			continue
		}
		cmdText := stripFilesMentionedWrapperForMatch(cmd.Text)
		if cmdText != "" && cmdText == msgText {
			cmdTime, hasCmdTime := parseEventTime(cmd.CreatedAt)
			if !hasMsgTime || !hasCmdTime || !msgTime.Before(cmdTime.Add(-15*time.Second)) {
				cmds[i].State = "running"
				changed = true
			}
		}
	}
	if changed {
		st.Commands[key] = cmds
	}
}

func parseEventTime(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// deriveProcessSteps builds a clean execution timeline from thinking/tool messages and live Tasks.
func deriveProcessSteps(msgs []api.Message, tasks []api.Task) []ProcessStep {
	steps := make([]ProcessStep, 0, len(tasks)+4)
	seen := make(map[string]int)

	for _, m := range msgs {
		if m.Kind != "thinking" && m.Kind != "tool" && m.Role != "tool" && len(m.Tool) == 0 {
			continue
		}
		step := ProcessStep{
			ID:          m.ID,
			Kind:        m.Kind,
			StartedAt:   m.CreatedAt,
			CompletedAt: m.CompletedAt,
		}
		if step.Kind == "" {
			step.Kind = "tool"
		}
		if step.Kind == "thinking" || step.Kind == "reasoning" {
			step.Kind = "thinking"
			step.Title = "思考与推理"
			step.Detail = strings.TrimSpace(firstNonEmptyStr(m.Thinking, firstNonEmptyStr(m.Reasoning, m.EffectiveText())))
			if m.CompletedAt != "" {
				step.Status = "completed"
			} else {
				step.Status = "recorded"
			}
		} else {
			toolName, _ := m.Tool["name"].(string)
			toolStatus, _ := m.Tool["status"].(string)
			toolCmd, _ := m.Tool["command"].(string)
			toolTitle, _ := m.Tool["title"].(string)
			step.ToolName = toolName
			step.Command = toolCmd
			step.Title = firstNonEmptyStr(toolTitle, toolName)
			if step.Title == "" {
				step.Title = "工具调用"
			}
			step.Detail = strings.TrimSpace(m.EffectiveText())
			switch strings.ToLower(strings.TrimSpace(toolStatus)) {
			case "failed", "error":
				step.Status = "failed"
			case "running", "in_progress":
				step.Status = "running"
			case "completed", "succeeded":
				step.Status = "completed"
			default:
				if m.Error != "" {
					step.Status = "failed"
				} else if m.CompletedAt != "" {
					step.Status = "completed"
				} else {
					step.Status = "recorded"
				}
			}
		}
		seen[step.ID] = len(steps)
		steps = append(steps, step)
	}

	for _, t := range tasks {
		step := ProcessStep{
			ID:          t.ID,
			Kind:        t.Kind,
			Title:       firstNonEmptyStr(t.Title, t.Command),
			Status:      t.Status,
			Command:     t.Command,
			StartedAt:   t.CreatedAt,
			CompletedAt: t.UpdatedAt,
		}
		if step.Title == "" {
			step.Title = "后台任务"
		}
		if idx, exists := seen[step.ID]; exists {
			steps[idx] = step
		} else {
			seen[step.ID] = len(steps)
			steps = append(steps, step)
		}
	}
	return steps
}
