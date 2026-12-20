package live

import (
	"context"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/concierge"
	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

func (h *Handler) execListTodos(ctx context.Context, args map[string]any) (map[string]any, bool) {
	if h.opts.Store == nil {
		return map[string]any{"ok": false, "error": "存储不可用"}, true
	}
	statusFilter := strings.ToLower(strings.TrimSpace(stringField(args, "status")))
	if statusFilter == "" {
		statusFilter = "open"
	}
	query := strings.ToLower(strings.TrimSpace(stringField(args, "query")))
	limit := intField(args, "limit", 12, 1, 30)

	todos, openPersonal, err := settingsapi.ListTodos(ctx, h.opts.Store)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, true
	}

	personalOut := make([]map[string]any, 0, minInt(len(todos), limit))
	for _, item := range todos {
		if statusFilter != "all" && !strings.EqualFold(item.Status, statusFilter) {
			continue
		}
		if query != "" && !matchesAnyText(query, item.Text, item.Note, item.ProjectKey, item.Owner) {
			continue
		}
		entry := map[string]any{
			"id":       item.ID,
			"title":    item.Text,
			"status":   item.Status,
			"priority": item.Priority,
		}
		if item.DueDate != "" {
			entry["due_date"] = item.DueDate
		}
		if item.ProjectKey != "" {
			entry["project"] = item.ProjectKey
		}
		if item.Note != "" {
			entry["note"] = trimRunesLive(item.Note, 80)
		}
		personalOut = append(personalOut, entry)
		if len(personalOut) >= limit {
			break
		}
	}

	meetingActions := make([]map[string]any, 0, 8)
	openMeetingCount := 0
	if recs, mErr := meetings.ListMeetings(ctx, h.opts.Store); mErr == nil {
		for _, rec := range recs {
			for _, ai := range rec.ActionItems {
				if ai.TrackInInbox != nil && !*ai.TrackInInbox {
					continue
				}
				if strings.EqualFold(ai.Status, "open") {
					openMeetingCount++
				}
				if statusFilter != "all" && !strings.EqualFold(ai.Status, statusFilter) {
					continue
				}
				if query != "" && !matchesAnyText(query, ai.Text, ai.Owner, rec.Title, ai.Note) {
					continue
				}
				if len(meetingActions) < limit {
					entry := map[string]any{
						"id":            ai.ID,
						"meeting_id":    rec.ID,
						"meeting_title": rec.Title,
						"title":         ai.Text,
						"status":        ai.Status,
						"priority":      ai.Priority,
					}
					if ai.Owner != "" {
						entry["owner"] = ai.Owner
					}
					if ai.DueDate != "" {
						entry["due_date"] = ai.DueDate
					}
					meetingActions = append(meetingActions, entry)
				}
			}
		}
	}

	return map[string]any{
		"ok":                        true,
		"status_filter":             statusFilter,
		"open_personal_count":       openPersonal,
		"open_meeting_action_count": openMeetingCount,
		"personal_todos":            personalOut,
		"meeting_action_items":      meetingActions,
	}, false
}

func (h *Handler) execUpdateTodo(ctx context.Context, args map[string]any) (map[string]any, bool) {
	if h.opts.Store == nil {
		return map[string]any{"ok": false, "error": "存储不可用"}, true
	}
	todoID := strings.TrimSpace(stringField(args, "todo_id", "id"))
	query := strings.ToLower(strings.TrimSpace(stringField(args, "query", "title")))

	if todoID == "" {
		if query == "" {
			return map[string]any{"ok": false, "error": "请提供 todo_id 或待办关键词 query"}, true
		}
		todos, _, err := settingsapi.ListTodos(ctx, h.opts.Store)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		var matches []settingsapi.OfficeTodoItem
		for _, it := range todos {
			if matchesAnyText(query, it.Text, it.Note, it.ProjectKey) {
				matches = append(matches, it)
			}
		}
		if len(matches) == 0 {
			return map[string]any{"ok": false, "error": "未找到匹配的个人待办"}, true
		}
		if len(matches) > 1 {
			cands := make([]map[string]any, 0, minInt(len(matches), 5))
			for _, m := range matches[:minInt(len(matches), 5)] {
				cands = append(cands, map[string]any{"id": m.ID, "title": m.Text, "status": m.Status})
			}
			return map[string]any{
				"ok":         false,
				"ambiguous":  true,
				"candidates": cands,
				"error":      "匹配到多条待办，请向用户确认具体是哪一条后再传 todo_id",
			}, true
		}
		todoID = matches[0].ID
	}

	var patch settingsapi.OfficeTodoPatch
	hasPatch := false
	if st := strings.ToLower(strings.TrimSpace(stringField(args, "status"))); st != "" {
		patch.Status = &st
		hasPatch = true
	}
	if pr := strings.ToLower(strings.TrimSpace(stringField(args, "priority"))); pr != "" {
		patch.Priority = &pr
		hasPatch = true
	}
	if due, ok := args["due_date"].(string); ok {
		d := strings.TrimSpace(due)
		patch.DueDate = &d
		hasPatch = true
	}
	if note, ok := args["note"].(string); ok {
		n := strings.TrimSpace(note)
		patch.Note = &n
		hasPatch = true
	}
	if !hasPatch {
		done := "done"
		patch.Status = &done
	}

	updated, err := settingsapi.UpdateTodo(ctx, h.opts.Store, todoID, patch)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, true
	}
	return map[string]any{
		"ok":       true,
		"id":       updated.ID,
		"title":    updated.Text,
		"status":   updated.Status,
		"priority": updated.Priority,
		"due_date": updated.DueDate,
	}, false
}

func (h *Handler) execListMeetings(ctx context.Context, args map[string]any) (map[string]any, bool) {
	if h.opts.Store == nil {
		return map[string]any{"ok": false, "error": "存储不可用"}, true
	}
	meetingID := strings.TrimSpace(stringField(args, "meeting_id", "id"))
	query := strings.ToLower(strings.TrimSpace(stringField(args, "query")))
	limit := intField(args, "limit", 6, 1, 15)
	includeDetail, _ := args["include_detail"].(bool)

	if meetingID != "" {
		rec, err := meetings.GetMeeting(ctx, h.opts.Store, meetingID)
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{
			"ok":      true,
			"meeting": formatMeetingDetail(rec),
		}, false
	}

	list, err := meetings.ListMeetings(ctx, h.opts.Store)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, true
	}

	matched := make([]meetings.MeetingRecord, 0, minInt(len(list), limit))
	for _, rec := range list {
		if query != "" && !matchesMeeting(query, rec) {
			continue
		}
		matched = append(matched, rec)
		if len(matched) >= limit {
			break
		}
	}

	// If user asked about a specific meeting by keyword and exactly 1 matched (or include_detail), return full detail!
	if (len(matched) == 1 && query != "") || (len(matched) > 0 && includeDetail) {
		if len(matched) == 1 {
			return map[string]any{
				"ok":          true,
				"total_count": len(list),
				"meeting":     formatMeetingDetail(matched[0]),
			}, false
		}
	}

	items := make([]map[string]any, 0, len(matched))
	for _, rec := range matched {
		if includeDetail {
			items = append(items, formatMeetingDetail(rec))
			continue
		}
		openActions := 0
		for _, ai := range rec.ActionItems {
			if strings.EqualFold(ai.Status, "open") {
				openActions++
			}
		}
		entry := map[string]any{
			"id":                      rec.ID,
			"title":                   rec.Title,
			"meeting_date":            rec.MeetingDate,
			"duration_minutes":        rec.DurationSeconds / 60,
			"participants":            rec.Participants,
			"summary":                 trimRunesLive(rec.Summary, 160),
			"decisions_count":         len(rec.Decisions),
			"open_action_items_count": openActions,
		}
		if len(rec.Decisions) > 0 {
			topN := minInt(len(rec.Decisions), 3)
			entry["top_decisions"] = rec.Decisions[:topN]
		}
		items = append(items, entry)
	}

	return map[string]any{
		"ok":          true,
		"total_count": len(list),
		"meetings":    items,
	}, false
}

func formatMeetingDetail(rec meetings.MeetingRecord) map[string]any {
	actions := make([]map[string]any, 0, len(rec.ActionItems))
	for _, ai := range rec.ActionItems {
		item := map[string]any{
			"id":       ai.ID,
			"text":     ai.Text,
			"status":   ai.Status,
			"priority": ai.Priority,
		}
		if ai.Owner != "" {
			item["owner"] = ai.Owner
		}
		if ai.DueDate != "" {
			item["due_date"] = ai.DueDate
		}
		actions = append(actions, item)
	}
	topics := make([]map[string]any, 0, len(rec.Topics))
	for _, tp := range rec.Topics {
		topics = append(topics, map[string]any{
			"title":  tp.Title,
			"detail": trimRunesLive(tp.Detail, 160),
		})
	}
	return map[string]any{
		"id":               rec.ID,
		"title":            rec.Title,
		"meeting_date":     rec.MeetingDate,
		"duration_minutes": rec.DurationSeconds / 60,
		"project":          rec.ProjectKey,
		"participants":     rec.Participants,
		"summary":          rec.Summary,
		"topics":           topics,
		"decisions":        rec.Decisions,
		"risks":            rec.Risks,
		"action_items":     actions,
		"minutes_excerpt":  trimRunesLive(rec.MinutesMarkdown, 1800),
	}
}

func matchesMeeting(query string, rec meetings.MeetingRecord) bool {
	if matchesAnyText(query, rec.Title, rec.Summary, rec.ProjectKey, rec.MeetingDate, rec.MinutesMarkdown) {
		return true
	}
	for _, p := range rec.Participants {
		if strings.Contains(strings.ToLower(p), query) {
			return true
		}
	}
	for _, d := range rec.Decisions {
		if strings.Contains(strings.ToLower(d), query) {
			return true
		}
	}
	for _, ai := range rec.ActionItems {
		if matchesAnyText(query, ai.Text, ai.Owner) {
			return true
		}
	}
	return false
}

func (h *Handler) execListApprovals(ctx context.Context, args map[string]any) (map[string]any, bool) {
	realm := strings.TrimSpace(stringField(args, "realm_id"))
	limit := intField(args, "limit", 12, 1, 25)

	agentDecisions := make([]map[string]any, 0)
	if h.opts.Concierge != nil {
		snap := h.opts.Concierge.Snapshot(ctx)
		for _, d := range snap.PendingDecisions {
			if realm != "" && d.RealmID != "" && !strings.EqualFold(d.RealmID, realm) && !strings.EqualFold(d.RealmName, realm) {
				continue
			}
			agentDecisions = append(agentDecisions, map[string]any{
				"decision_id":         d.ID,
				"source":              d.Source,
				"title":               d.Title,
				"summary":             trimRunesLive(d.Summary, 180),
				"realm":               d.RealmName,
				"agent_id":            d.AgentID,
				"session_id":          d.SessionID,
				"created_at":          d.CreatedAt,
				"resolvable_by_voice": true,
			})
			if len(agentDecisions) >= limit {
				break
			}
		}
	}

	preflightPacks := make([]map[string]any, 0)
	pendingProposalsCount := 0
	var topProposalTitles []string
	if h.opts.Noosphere != nil {
		if packs, err := h.opts.Noosphere.ListPreFlightPacks(ctx, realm, "pending"); err == nil {
			for _, p := range packs {
				entry := map[string]any{
					"pack_id":             p.ID,
					"source":              p.Source,
					"autonomy_level":      p.AutonomyLevel,
					"title":               p.Title,
					"summary":             trimRunesLive(p.Summary, 160),
					"recommended_action":  p.RecommendedAction,
					"recommendation":      trimRunesLive(p.Recommendation, 140),
					"confidence":          p.Confidence,
					"created_at":          p.CreatedAt,
					"resolvable_by_voice": false,
				}
				if p.WaitCondition != "" {
					entry["wait_condition"] = trimRunesLive(p.WaitCondition, 120)
				}
				if len(p.TriggeredRedlines) > 0 {
					entry["redlines"] = p.TriggeredRedlines
				}
				if len(p.DetailFields) > 0 {
					compactFields := make(map[string]string, minInt(len(p.DetailFields), 6))
					count := 0
					for k, v := range p.DetailFields {
						if count >= 6 {
							break
						}
						compactFields[k] = trimRunesLive(v, 80)
						count++
					}
					entry["detail_fields"] = compactFields
				}
				preflightPacks = append(preflightPacks, entry)
				if len(preflightPacks) >= limit {
					break
				}
			}
		}
		if props, err := h.opts.Noosphere.ListProposals(ctx, realm, "pending"); err == nil {
			pendingProposalsCount = len(props)
			for i := 0; i < len(props) && i < 3; i++ {
				topProposalTitles = append(topProposalTitles, props[i].Title)
			}
		}
	}

	return map[string]any{
		"ok":                             true,
		"agent_and_concierge_count":      len(agentDecisions),
		"agent_and_concierge_decisions":  agentDecisions,
		"oa_and_preflight_count":         len(preflightPacks),
		"oa_and_preflight_packs":         preflightPacks,
		"pending_knowledge_proposals":    pendingProposalsCount,
		"top_knowledge_proposal_titles":  topProposalTitles,
	}, false
}

func (h *Handler) execResolveApproval(ctx context.Context, args map[string]any) (map[string]any, bool) {
	if h.opts.Concierge == nil {
		return map[string]any{"ok": false, "error": "识海管家未就绪"}, true
	}
	action := strings.ToLower(strings.TrimSpace(stringField(args, "action")))
	if action == "" {
		action = "approve"
	}
	if action != "approve" && action != "reject" && action != "todo" {
		return map[string]any{"ok": false, "error": "action 必须是 approve、reject 或 todo"}, true
	}

	decisionID := strings.TrimSpace(stringField(args, "decision_id", "id"))
	query := strings.ToLower(strings.TrimSpace(stringField(args, "query")))
	snap := h.opts.Concierge.Snapshot(ctx)
	if len(snap.PendingDecisions) == 0 {
		return map[string]any{"ok": false, "error": "当前没有待处理的 Agent 或管家审批"}, true
	}

	var target *concierge.PendingDecision
	if decisionID != "" {
		for i := range snap.PendingDecisions {
			if snap.PendingDecisions[i].ID == decisionID {
				cp := snap.PendingDecisions[i]
				target = &cp
				break
			}
		}
	} else if query != "" {
		var matches []concierge.PendingDecision
		for _, d := range snap.PendingDecisions {
			if matchesAnyText(query, d.Title, d.Summary, d.RealmName, d.AgentID) {
				matches = append(matches, d)
			}
		}
		if len(matches) == 1 {
			cp := matches[0]
			target = &cp
		} else if len(matches) > 1 {
			cands := make([]map[string]any, 0, minInt(len(matches), 5))
			for _, m := range matches[:minInt(len(matches), 5)] {
				cands = append(cands, map[string]any{"decision_id": m.ID, "title": m.Title, "realm": m.RealmName})
			}
			return map[string]any{
				"ok":         false,
				"ambiguous":  true,
				"candidates": cands,
				"error":      "匹配到多条待审批项，请先向用户确认具体哪一条后再传 decision_id",
			}, true
		}
	} else if len(snap.PendingDecisions) == 1 {
		cp := snap.PendingDecisions[0]
		target = &cp
	} else {
		cands := make([]map[string]any, 0, minInt(len(snap.PendingDecisions), 5))
		for _, m := range snap.PendingDecisions[:minInt(len(snap.PendingDecisions), 5)] {
			cands = append(cands, map[string]any{"decision_id": m.ID, "title": m.Title, "realm": m.RealmName})
		}
		return map[string]any{
			"ok":         false,
			"ambiguous":  true,
			"candidates": cands,
			"error":      "当前有多条待审批项，请先调用 list_approvals 确认并指定 decision_id",
		}, true
	}

	if target == nil {
		return map[string]any{"ok": false, "error": "未找到对应的待审批项（注意 OA 网页哨兵审批需在识海界面操作）"}, true
	}

	confirmed, _ := args["confirmed"].(bool)
	if !confirmed {
		return map[string]any{
			"ok":                    false,
			"requires_confirmation": true,
			"decision": map[string]any{
				"decision_id": target.ID,
				"title":       target.Title,
				"summary":     trimRunesLive(target.Summary, 160),
				"realm":       target.RealmName,
				"action":      action,
			},
			"error": fmt.Sprintf("审批操作需要二次口头确认：请先向用户复述「%s」并确认是否执行 %s，用户明确同意后再传 confirmed=true。", target.Title, action),
		}, true
	}

	res, err := h.opts.Concierge.ResolveDecisionWithSource(ctx, concierge.DecisionResolveRequest{
		DecisionID: target.ID,
		Action:     action,
		Note:       stringField(args, "note"),
	}, "live_duplex")
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, true
	}
	return map[string]any{
		"ok":           true,
		"decision_id":  target.ID,
		"title":        target.Title,
		"action":       action,
		"spoken_reply": res.SpokenReply,
	}, false
}

func (h *Handler) execListSessions(ctx context.Context, args map[string]any, tracker *liveSessionTracker) (map[string]any, bool) {
	statusFilter := strings.ToLower(strings.TrimSpace(stringField(args, "status")))
	if statusFilter == "" {
		statusFilter = "active"
	}
	query := strings.ToLower(strings.TrimSpace(stringField(args, "query")))
	limit := intField(args, "limit", 10, 1, 25)
	includeArchived, _ := args["include_archived"].(bool)

	sessionsOut := make([]map[string]any, 0, limit)
	runningCount := 0
	waitingCount := 0
	if h.opts.Store != nil {
		rows, err := h.opts.Store.ListSessions(ctx, "")
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		for _, row := range rows {
			archived, _ := row["archived"].(bool)
			if archived && !includeArchived {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(stringField(row, "status")))
			if st == "running" || st == "streaming" || st == "busy" {
				runningCount++
			}
			if st == "waiting_approval" || st == "approval" {
				waitingCount++
			}
			switch statusFilter {
			case "running":
				if st != "running" && st != "streaming" && st != "busy" {
					continue
				}
			case "waiting_approval":
				if st != "waiting_approval" && st != "approval" {
					continue
				}
			case "active", "all":
				// include all non-archived sessions newest-first
			default:
				if st != statusFilter {
					continue
				}
			}
			aid := stringField(row, "agent_id")
			sid := stringField(row, "id")
			title := firstNonEmptyLive(stringField(row, "title"), sid)
			ws := stringField(row, "workspace")
			if query != "" && !matchesAnyText(query, title, ws, aid, sid) {
				continue
			}
			if len(sessionsOut) < limit {
				sessionsOut = append(sessionsOut, map[string]any{
					"session_key": aid + "::" + sid,
					"agent_id":    aid,
					"session_id":  sid,
					"title":       trimRunesLive(title, 60),
					"status":      st,
					"workspace":   ws,
					"updated_at":  stringField(row, "updated_at"),
				})
			}
		}
	}

	var activeJobs, recentJobs []map[string]any
	stewardBusy := false
	if h.opts.Concierge != nil {
		snap := h.opts.Concierge.Snapshot(ctx)
		stewardBusy = snap.StewardBusy
		for _, j := range snap.ActiveJobs {
			activeJobs = append(activeJobs, map[string]any{
				"job_id":      j.ID,
				"title":       j.Title,
				"status":      j.Status,
				"realm":       j.RealmName,
				"target":      j.TargetName,
				"session_key": j.SessionKey,
			})
		}
		for i, j := range snap.RecentJobs {
			if i >= 6 {
				break
			}
			recentJobs = append(recentJobs, map[string]any{
				"job_id":        j.ID,
				"title":         j.Title,
				"status":        j.Status,
				"realm":         j.RealmName,
				"brief_summary": trimRunesLive(j.BriefSummary, 120),
				"session_key":   j.SessionKey,
				"completed_at":  j.CompletedAt,
			})
		}
	}

	result := map[string]any{
		"ok":                  true,
		"running_count":       runningCount,
		"waiting_count":       waitingCount,
		"steward_busy":        stewardBusy,
		"sessions":            sessionsOut,
		"active_jobs":         activeJobs,
		"recent_jobs":         recentJobs,
	}
	if tracker != nil {
		if recent := tracker.RecentUpdates(); len(recent) > 0 {
			result["recent_completed_updates"] = recent
		}
	}
	return result, false
}

func (h *Handler) execSendToSession(ctx context.Context, args map[string]any, tracker *liveSessionTracker) (map[string]any, bool) {
	if h.opts.SessionSubmit == nil {
		return map[string]any{"ok": false, "error": "会话发送通道未就绪"}, true
	}
	prompt := strings.TrimSpace(stringField(args, "prompt", "text", "message"))
	if prompt == "" {
		return map[string]any{"ok": false, "error": "prompt 不能为空"}, true
	}

	aid := strings.TrimSpace(stringField(args, "agent_id"))
	sid := strings.TrimSpace(stringField(args, "session_id"))
	if sk := strings.TrimSpace(stringField(args, "session_key")); sk != "" && (aid == "" || sid == "") {
		if parts := strings.SplitN(sk, "::", 2); len(parts) == 2 {
			aid = strings.TrimSpace(parts[0])
			sid = strings.TrimSpace(parts[1])
		}
	}

	title := ""
	if (aid == "" || sid == "") && h.opts.Store != nil {
		query := strings.ToLower(strings.TrimSpace(stringField(args, "session_query", "query", "title")))
		if query == "" {
			return map[string]any{"ok": false, "error": "请指定 session_key（或 agent_id + session_id）或 session_query"}, true
		}
		rows, err := h.opts.Store.ListSessions(ctx, "")
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		var matches []map[string]any
		for _, row := range rows {
			if archived, _ := row["archived"].(bool); archived {
				continue
			}
			if matchesAnyText(query, stringField(row, "title"), stringField(row, "workspace"), stringField(row, "agent_id"), stringField(row, "id")) {
				matches = append(matches, row)
			}
		}
		if len(matches) == 0 {
			return map[string]any{"ok": false, "error": "未找到匹配的活跃会话"}, true
		}
		if len(matches) > 1 {
			cands := make([]map[string]any, 0, minInt(len(matches), 5))
			for _, m := range matches[:minInt(len(matches), 5)] {
				ma := stringField(m, "agent_id")
				ms := stringField(m, "id")
				cands = append(cands, map[string]any{
					"session_key": ma + "::" + ms,
					"title":       stringField(m, "title"),
					"status":      stringField(m, "status"),
				})
			}
			return map[string]any{
				"ok":         false,
				"ambiguous":  true,
				"candidates": cands,
				"error":      "匹配到多个会话，请向用户确认具体要发给哪一个后再传 session_key",
			}, true
		}
		aid = stringField(matches[0], "agent_id")
		sid = stringField(matches[0], "id")
		title = stringField(matches[0], "title")
	}

	if aid == "" || sid == "" {
		return map[string]any{"ok": false, "error": "缺少有效的会话标识（agent_id / session_id）"}, true
	}

	if title == "" && h.opts.Store != nil {
		if sess, err := h.opts.Store.GetSession(ctx, aid, sid); err == nil && sess != nil {
			title = stringField(sess, "title")
		}
	}
	if title == "" {
		title = sid
	}

	cmdID := fmt.Sprintf("live_%d", time.Now().UnixNano())
	_, err := h.opts.SessionSubmit(ctx, map[string]any{
		"id":         cmdID,
		"agent_id":   aid,
		"session_id": sid,
		"action":     "send",
		"text":       prompt,
	})
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}, true
	}

	sessionKey := aid + "::" + sid
	watchRegistered := false
	if h.opts.WatchSession != nil {
		if watchID, wErr := h.opts.WatchSession(ctx, aid, sid, title); wErr == nil && watchID != "" {
			watchRegistered = true
		}
	}
	if tracker != nil {
		tracker.TrackSessionKey(sessionKey)
	}

	return map[string]any{
		"ok":               true,
		"command_id":       cmdID,
		"session_key":      sessionKey,
		"title":            trimRunesLive(title, 60),
		"watch_registered": watchRegistered,
		"message":          "已将指令发送到指定会话，执行完成后会自动回告。",
	}, false
}

func matchesAnyText(query string, fields ...string) bool {
	if query == "" {
		return true
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), query) {
			return true
		}
	}
	return false
}

func intField(m map[string]any, key string, fallback, minVal, maxVal int) int {
	if m == nil {
		return fallback
	}
	v, ok := m[key]
	if !ok || v == nil {
		return fallback
	}
	var n int
	switch t := v.(type) {
	case int:
		n = t
	case int64:
		n = int(t)
	case float64:
		n = int(t)
	default:
		return fallback
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
