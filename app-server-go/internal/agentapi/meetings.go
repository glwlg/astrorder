package agentapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

const (
	defaultAgentMeetingsLimit = 50
	maxAgentMeetingsLimit     = 200
)

// AgentMeetingSummary is the lightweight list representation returned by meetings.list.
type AgentMeetingSummary struct {
	ID                   string   `json:"id"`
	Title                string   `json:"title"`
	MeetingDate          string   `json:"meeting_date"`
	CreatedAt            string   `json:"created_at"`
	UpdatedAt            string   `json:"updated_at"`
	ProjectKey           string   `json:"project_key,omitempty"`
	Workspace            string   `json:"workspace,omitempty"`
	Participants         []string `json:"participants,omitempty"`
	Status               string   `json:"status"`
	Summary              string   `json:"summary,omitempty"`
	DecisionsCount       int      `json:"decisions_count"`
	RisksCount           int      `json:"risks_count"`
	ActionItemsCount     int      `json:"action_items_count"`
	OpenActionItemsCount int      `json:"open_action_items_count"`
	DoneActionItemsCount int      `json:"done_action_items_count"`
}

// AgentMeetingActionItem enriches meetings.MeetingActionItem with source="meeting" for unified consumption.
type AgentMeetingActionItem struct {
	meetings.MeetingActionItem
	Source string `json:"source"`
}

func (h *Handler) invokeMeetingsList(ctx context.Context, payload map[string]any) (any, error) {
	records, err := meetings.ListMeetings(ctx, h.options.Store)
	if err != nil {
		return nil, fmt.Errorf("list meetings: %w", err)
	}

	projectFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "project_key")))
	if projectFilter == "" {
		projectFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "project")))
	}
	queryFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "query")))
	if queryFilter == "" {
		queryFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "q")))
	}
	statusFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "status")))
	if statusFilter != "" && statusFilter != "all" && statusFilter != "open_actions" && statusFilter != "completed" {
		return nil, NewAgentApiError("invalid_input", "status must be one of: all, open_actions, completed")
	}

	limit := defaultAgentMeetingsLimit
	if rawLimit, exists := payload["limit"]; exists && rawLimit != nil {
		n, ok := parseLooseInt(rawLimit)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "limit must be a positive integer")
		}
		if n > maxAgentMeetingsLimit {
			n = maxAgentMeetingsLimit
		}
		limit = n
	}

	items := make([]AgentMeetingSummary, 0, len(records))
	for _, rec := range records {
		openCount := 0
		doneCount := 0
		for _, act := range rec.ActionItems {
			if strings.EqualFold(strings.TrimSpace(act.Status), "done") {
				doneCount++
			} else {
				openCount++
			}
		}
		recStatus := "completed"
		if openCount > 0 {
			recStatus = "open_actions"
		}
		if statusFilter != "" && statusFilter != "all" && recStatus != statusFilter {
			continue
		}
		if projectFilter != "" && !strings.Contains(strings.ToLower(rec.ProjectKey), projectFilter) {
			continue
		}
		if queryFilter != "" {
			haystack := strings.ToLower(strings.Join([]string{
				rec.Title,
				rec.Summary,
				rec.ProjectKey,
				strings.Join(rec.Participants, " "),
			}, "\n"))
			if !strings.Contains(haystack, queryFilter) {
				continue
			}
		}
		items = append(items, AgentMeetingSummary{
			ID:                   rec.ID,
			Title:                rec.Title,
			MeetingDate:          rec.MeetingDate,
			CreatedAt:            rec.CreatedAt,
			UpdatedAt:            rec.UpdatedAt,
			ProjectKey:           rec.ProjectKey,
			Workspace:            rec.Workspace,
			Participants:         rec.Participants,
			Status:               recStatus,
			Summary:              rec.Summary,
			DecisionsCount:       len(rec.Decisions),
			RisksCount:           len(rec.Risks),
			ActionItemsCount:     len(rec.ActionItems),
			OpenActionItemsCount: openCount,
			DoneActionItemsCount: doneCount,
		})
		if len(items) >= limit {
			break
		}
	}

	return map[string]any{
		"ok":    true,
		"items": items,
		"total": len(items),
	}, nil
}

func (h *Handler) invokeMeetingsGet(ctx context.Context, payload map[string]any) (any, error) {
	id := strings.TrimSpace(payloadString(payload, "id"))
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "meeting_id"))
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}

	includeTranscript := true
	if rawInc, exists := payload["include_transcript"]; exists && rawInc != nil {
		b, ok := parseLooseBool(rawInc)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "include_transcript must be a boolean")
		}
		includeTranscript = b
	}

	rec, err := meetings.GetMeeting(ctx, h.options.Store, id)
	if err != nil {
		if errors.Is(err, meetings.ErrMeetingNotFound) {
			return nil, NewAgentApiError("not_found", "Meeting not found")
		}
		return nil, fmt.Errorf("get meeting: %w", err)
	}
	if !includeTranscript {
		rec.Transcript = ""
		rec.Segments = nil
	}

	openCount := 0
	for _, act := range rec.ActionItems {
		if !strings.EqualFold(strings.TrimSpace(act.Status), "done") {
			openCount++
		}
	}
	recStatus := "completed"
	if openCount > 0 {
		recStatus = "open_actions"
	}

	return map[string]any{
		"ok":                      true,
		"meeting":                 rec,
		"status":                  recStatus,
		"action_items_count":      len(rec.ActionItems),
		"open_action_items_count": openCount,
	}, nil
}

func (h *Handler) invokeMeetingActionItemsList(ctx context.Context, payload map[string]any) (any, error) {
	statusFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "status")))
	if statusFilter == "" {
		statusFilter = "all"
	} else if statusFilter != "all" {
		norm, ok := parseAgentTodoStatus(statusFilter)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "status must be one of: all, open, done")
		}
		statusFilter = norm
	}

	priorityFilter := strings.TrimSpace(payloadString(payload, "priority"))
	if priorityFilter != "" {
		norm, ok := parseAgentTodoPriority(priorityFilter)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "priority must be one of: high, medium, low")
		}
		priorityFilter = norm
	}

	meetingFilter := strings.TrimSpace(payloadString(payload, "meeting_id"))
	ownerFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "owner")))
	projectFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "project_key")))
	if projectFilter == "" {
		projectFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "project")))
	}
	queryFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "query")))
	if queryFilter == "" {
		queryFilter = strings.ToLower(strings.TrimSpace(payloadString(payload, "q")))
	}

	limit := defaultAgentTodosLimit
	if rawLimit, exists := payload["limit"]; exists && rawLimit != nil {
		n, ok := parseLooseInt(rawLimit)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "limit must be a positive integer")
		}
		if n > maxAgentTodosLimit {
			n = maxAgentTodosLimit
		}
		limit = n
	}

	items, openCount, err := meetings.ListActionItems(ctx, h.options.Store, "all")
	if err != nil {
		return nil, fmt.Errorf("list meeting action items: %w", err)
	}

	filtered := make([]AgentMeetingActionItem, 0, len(items))
	matchedOpenCount := 0
	for _, it := range items {
		if meetingFilter != "" && it.MeetingID != meetingFilter {
			continue
		}
		if it.Status == "open" {
			matchedOpenCount++
		}
		if statusFilter != "all" && it.Status != statusFilter {
			continue
		}
		if priorityFilter != "" && it.Priority != priorityFilter {
			continue
		}
		if ownerFilter != "" && !strings.Contains(strings.ToLower(it.Owner), ownerFilter) {
			continue
		}
		if projectFilter != "" && !strings.Contains(strings.ToLower(it.ProjectKey), projectFilter) {
			continue
		}
		if queryFilter != "" {
			haystack := strings.ToLower(strings.Join([]string{
				it.Text,
				it.Note,
				it.Owner,
				it.ProjectKey,
				it.MeetingTitle,
			}, "\n"))
			if !strings.Contains(haystack, queryFilter) {
				continue
			}
		}
		filtered = append(filtered, AgentMeetingActionItem{
			MeetingActionItem: it,
			Source:            "meeting",
		})
		if len(filtered) >= limit {
			break
		}
	}

	effectiveOpen := openCount
	if meetingFilter != "" {
		effectiveOpen = matchedOpenCount
	}

	return map[string]any{
		"ok":         true,
		"items":      filtered,
		"total":      len(filtered),
		"open_count": effectiveOpen,
	}, nil
}

func buildMeetingActionPatchFromPayload(itemID, meetingID string, payload map[string]any) (meetings.ActionItemPatchRequest, bool, error) {
	req := meetings.ActionItemPatchRequest{
		MeetingID: meetingID,
		ItemID:    itemID,
	}
	changed := false

	if rawText, ok, err := optionalStringField(payload, "text", "title"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawText)
		if clean == "" {
			return req, false, NewAgentApiError("invalid_input", "text must not be empty")
		}
		if len([]rune(clean)) > maxAgentTodoTextLen {
			return req, false, NewAgentApiError("invalid_input", "text is too long")
		}
		req.Text = &clean
		changed = true
	}

	if rawStatus, ok, err := optionalStringField(payload, "status"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		norm, valid := parseAgentTodoStatus(rawStatus)
		if !valid {
			return req, false, NewAgentApiError("invalid_input", "status must be one of: open, done")
		}
		req.Status = &norm
		changed = true
	}

	if rawPriority, ok, err := optionalStringField(payload, "priority"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		norm, valid := parseAgentTodoPriority(rawPriority)
		if !valid {
			return req, false, NewAgentApiError("invalid_input", "priority must be one of: high, medium, low")
		}
		req.Priority = &norm
		changed = true
	}

	if rawDue, ok, err := optionalStringField(payload, "due_date", "due"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawDue)
		req.DueDate = &clean
		changed = true
	}

	if rawOwner, ok, err := optionalStringField(payload, "owner"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawOwner)
		req.Owner = &clean
		changed = true
	}

	if rawProject, ok, err := optionalStringField(payload, "project_key", "project"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawProject)
		req.ProjectKey = &clean
		changed = true
	}

	if rawNote, ok, err := optionalStringField(payload, "note"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawNote)
		if len([]rune(clean)) > maxAgentTodoNoteLen {
			return req, false, NewAgentApiError("invalid_input", "note is too long")
		}
		req.Note = &clean
		changed = true
	}

	if rawLinked, ok, err := optionalStringField(payload, "linked_session_key", "session_key"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawLinked)
		req.LinkedSessionKey = &clean
		changed = true
	}

	if rawSource, ok, err := optionalStringField(payload, "source_path"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawSource)
		req.SourcePath = &clean
		changed = true
	}

	if rawRemAt, ok, err := optionalStringField(payload, "reminder_at"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean, normErr := settingsapi.NormalizeTodoReminderAt(rawRemAt)
		if normErr != nil {
			return req, false, NewAgentApiError("invalid_input", normErr.Error())
		}
		req.ReminderAt = &clean
		changed = true
	}

	if rawRemCh, ok, err := optionalStringField(payload, "reminder_channel"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawRemCh)
		req.ReminderChannel = &clean
		changed = true
	}

	if rawRemTgt, ok, err := optionalStringField(payload, "reminder_target"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawRemTgt)
		req.ReminderTarget = &clean
		changed = true
	}

	if rawRec, ok, err := optionalStringField(payload, "recurrence"); err != nil {
		return req, false, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean, normErr := settingsapi.NormalizeTodoRecurrence(rawRec)
		if normErr != nil {
			return req, false, NewAgentApiError("invalid_input", normErr.Error())
		}
		req.Recurrence = &clean
		changed = true
	}

	return req, changed, nil
}

func (h *Handler) invokeMeetingActionItemsUpdate(ctx context.Context, payload map[string]any) (any, error) {
	itemID := strings.TrimSpace(payloadString(payload, "id"))
	if itemID == "" {
		itemID = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if itemID == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))

	patchReq, changed, err := buildMeetingActionPatchFromPayload(itemID, meetingID, payload)
	if err != nil {
		return nil, err
	}
	if !changed {
		return nil, NewAgentApiError("invalid_input", "at least one field to update is required")
	}

	updated, nextItem, err := meetings.PatchActionItem(ctx, h.options.Store, patchReq)
	if err != nil {
		if errors.Is(err, meetings.ErrActionItemNotFound) {
			return nil, NewAgentApiError("not_found", "Meeting action item not found")
		}
		if errors.Is(err, settingsapi.ErrTodoInvalidReminderAt) || errors.Is(err, settingsapi.ErrTodoInvalidRecurrence) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("update meeting action item: %w", err)
	}

	h.publishTodosChanged(ctx, updated.ID, "updated")
	resp := map[string]any{
		"ok":     true,
		"source": "meeting",
		"item": AgentMeetingActionItem{
			MeetingActionItem: updated,
			Source:            "meeting",
		},
	}
	if nextItem != nil {
		resp["next_item"] = AgentMeetingActionItem{
			MeetingActionItem: *nextItem,
			Source:            "meeting",
		}
	}
	return resp, nil
}

func (h *Handler) invokeMeetingActionItemsDelete(ctx context.Context, payload map[string]any) (any, error) {
	itemID := strings.TrimSpace(payloadString(payload, "id"))
	if itemID == "" {
		itemID = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if itemID == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))

	if err := meetings.DeleteActionItem(ctx, h.options.Store, meetingID, itemID); err != nil {
		if errors.Is(err, meetings.ErrActionItemNotFound) {
			return nil, NewAgentApiError("not_found", "Meeting action item not found")
		}
		return nil, fmt.Errorf("delete meeting action item: %w", err)
	}

	h.publishTodosChanged(ctx, itemID, "deleted")
	resp := map[string]any{
		"ok":     true,
		"source": "meeting",
		"id":     itemID,
	}
	if meetingID != "" {
		resp["meeting_id"] = meetingID
	}
	return resp, nil
}

func (h *Handler) invokeMeetingActionItemsFeedback(ctx context.Context, payload map[string]any) (any, error) {
	itemID := strings.TrimSpace(payloadString(payload, "id"))
	if itemID == "" {
		itemID = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if itemID == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))

	decision := strings.TrimSpace(payloadString(payload, "decision"))
	if decision == "" {
		return nil, NewAgentApiError("invalid_input", "decision is required (accepted | fix_in_execution | out_of_scope)")
	}
	reason := strings.TrimSpace(payloadString(payload, "reason"))
	if reason == "" {
		reason = strings.TrimSpace(payloadString(payload, "note"))
	}
	var applyEffect *bool
	if rawApply, exists := payload["apply_todo_effect"]; exists && rawApply != nil {
		b, ok := parseLooseBool(rawApply)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "apply_todo_effect must be a boolean")
		}
		applyEffect = &b
	}
	var notifyHub *bool
	if rawNotify, exists := payload["notify_hub"]; exists && rawNotify != nil {
		b, ok := parseLooseBool(rawNotify)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "notify_hub must be a boolean")
		}
		notifyHub = &b
	}
	targetSK := strings.TrimSpace(payloadString(payload, "target_session_key"))

	updated, fb, notified, notifyErr, err := meetings.FeedbackActionItem(ctx, h.options.Store, meetings.ActionItemFeedbackRequest{
		MeetingID:        meetingID,
		ItemID:           itemID,
		Decision:         decision,
		Reason:           reason,
		ApplyTodoEffect:  applyEffect,
		NotifyHub:        notifyHub,
		TargetSessionKey: targetSK,
	}, "meeting_agent", h.options.CommandSubmit)
	if err != nil {
		if errors.Is(err, meetings.ErrActionItemNotFound) {
			return nil, NewAgentApiError("not_found", "Meeting action item not found")
		}
		if errors.Is(err, settingsapi.ErrTodoInvalidDecision) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("submit meeting action item feedback: %w", err)
	}

	h.publishTodosChanged(ctx, itemID, "feedback")
	out := map[string]any{
		"ok":       true,
		"source":   "meeting",
		"feedback": fb,
		"item": AgentMeetingActionItem{
			MeetingActionItem: updated,
			Source:            "meeting",
		},
	}
	if notified != "" {
		out["notified_session"] = notified
	}
	if notifyErr != "" {
		out["notify_error"] = notifyErr
	}
	return out, nil
}
