package agentapi

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
)

// UnifiedTodoItem represents a todo from either personal todos (source="personal")
// or meeting action items (source="meeting") with full backward compatibility.
type UnifiedTodoItem struct {
	settingsapi.OfficeTodoItem
	Source       string `json:"source"`
	MeetingID    string `json:"meeting_id,omitempty"`
	MeetingTitle string `json:"meeting_title,omitempty"`
}

const (
	defaultAgentTodosLimit = 100
	maxAgentTodosLimit     = 500
	maxAgentTodoTextLen    = 2000
	maxAgentTodoNoteLen    = 8000
)

func parseAgentTodoStatus(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "open", "todo", "pending":
		return "open", true
	case "done", "completed", "closed":
		return "done", true
	default:
		return "", false
	}
}

func parseAgentTodoPriority(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high", "高", "p0", "p1":
		return "high", true
	case "medium", "normal", "中", "p2":
		return "medium", true
	case "low", "低", "p3":
		return "low", true
	default:
		return "", false
	}
}

func (h *Handler) publishTodosChanged(ctx context.Context, todoID, action string) {
	if h.options.Publisher == nil {
		return
	}
	// Intentionally publish only todos.changed (no notification.created) so
	// Action Inbox & badge refresh silently in real time without popping alerts.
	_ = h.options.Publisher.Publish(ctx, "todos.changed", map[string]any{
		"todo_id": todoID,
		"action":  action,
		"source":  "agent",
	})
}

func (h *Handler) invokeTodosList(ctx context.Context, payload map[string]any) (any, error) {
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

	includeMeetings := false
	if rawInc, exists := payload["include_meetings"]; exists && rawInc != nil {
		b, ok := parseLooseBool(rawInc)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "include_meetings must be a boolean")
		}
		includeMeetings = b
	}
	sourceFilter := strings.ToLower(strings.TrimSpace(payloadString(payload, "source")))
	includePersonal := true
	switch sourceFilter {
	case "", "personal":
		if sourceFilter == "personal" {
			includeMeetings = false
		}
	case "meeting", "meetings":
		includePersonal = false
		includeMeetings = true
	case "all":
		includePersonal = true
		includeMeetings = true
	default:
		return nil, NewAgentApiError("invalid_input", "source must be one of: personal, meeting, all")
	}

	meetingFilter := strings.TrimSpace(payloadString(payload, "meeting_id"))
	if meetingFilter != "" {
		includePersonal = false
		includeMeetings = true
	}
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

	combined := make([]UnifiedTodoItem, 0)
	personalOpenCount := 0
	meetingOpenCount := 0

	if includePersonal {
		items, openCount, err := settingsapi.ListTodos(ctx, h.options.Store)
		if err != nil {
			return nil, fmt.Errorf("list todos: %w", err)
		}
		personalOpenCount = openCount
		for _, it := range items {
			combined = append(combined, UnifiedTodoItem{
				OfficeTodoItem: it,
				Source:         "personal",
			})
		}
	}

	if includeMeetings {
		mItems, mOpen, err := meetings.ListActionItems(ctx, h.options.Store, "all")
		if err != nil {
			return nil, fmt.Errorf("list meeting action items: %w", err)
		}
		meetingOpenCount = mOpen
		for _, m := range mItems {
			if meetingFilter != "" && m.MeetingID != meetingFilter {
				continue
			}
			combined = append(combined, UnifiedTodoItem{
				OfficeTodoItem: settingsapi.OfficeTodoItem{
					ID:               m.ID,
					Text:             m.Text,
					Status:           m.Status,
					Priority:         m.Priority,
					DueDate:          m.DueDate,
					Owner:            m.Owner,
					ProjectKey:       m.ProjectKey,
					Note:             m.Note,
					LinkedSessionKey: m.LinkedSessionKey,
					SourcePath:       m.SourcePath,
					ReminderAt:       m.ReminderAt,
					ReminderChannel:  m.ReminderChannel,
					ReminderTarget:   m.ReminderTarget,
					ReminderSentAt:   m.ReminderSentAt,
					Recurrence:       m.Recurrence,
					LastDecision:     m.LastDecision,
					LastDecisionNote: m.LastDecisionNote,
					LastDecisionAt:   m.LastDecisionAt,
					CreatedAt:        m.CreatedAt,
					UpdatedAt:        m.UpdatedAt,
				},
				Source:       "meeting",
				MeetingID:    m.MeetingID,
				MeetingTitle: m.MeetingTitle,
			})
		}
	}

	if includePersonal && includeMeetings {
		sort.SliceStable(combined, func(i, j int) bool {
			if combined[i].Status != combined[j].Status {
				return combined[i].Status == "open"
			}
			if combined[i].DueDate != combined[j].DueDate {
				if combined[i].DueDate == "" {
					return false
				}
				if combined[j].DueDate == "" {
					return true
				}
				return combined[i].DueDate < combined[j].DueDate
			}
			return combined[i].UpdatedAt > combined[j].UpdatedAt
		})
	}

	filtered := make([]UnifiedTodoItem, 0, len(combined))
	for _, it := range combined {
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
			haystack := strings.ToLower(strings.Join([]string{it.Text, it.Note, it.Owner, it.ProjectKey, it.MeetingTitle}, "\n"))
			if !strings.Contains(haystack, queryFilter) {
				continue
			}
		}
		filtered = append(filtered, it)
		if len(filtered) >= limit {
			break
		}
	}

	resp := map[string]any{
		"ok":         true,
		"items":      filtered,
		"total":      len(filtered),
		"open_count": personalOpenCount + meetingOpenCount,
	}
	if includeMeetings {
		resp["personal_open_count"] = personalOpenCount
		resp["meeting_open_count"] = meetingOpenCount
	}
	return resp, nil
}

func (h *Handler) invokeTodosCreate(ctx context.Context, payload map[string]any) (any, error) {
	text := strings.TrimSpace(payloadString(payload, "text"))
	if text == "" {
		text = strings.TrimSpace(payloadString(payload, "title"))
	}
	if text == "" {
		return nil, NewAgentApiError("invalid_input", "text is required")
	}
	if len([]rune(text)) > maxAgentTodoTextLen {
		return nil, NewAgentApiError("invalid_input", "text is too long")
	}

	priority := "medium"
	if rawPriority := strings.TrimSpace(payloadString(payload, "priority")); rawPriority != "" {
		norm, ok := parseAgentTodoPriority(rawPriority)
		if !ok {
			return nil, NewAgentApiError("invalid_input", "priority must be one of: high, medium, low")
		}
		priority = norm
	}

	dueDate := strings.TrimSpace(payloadString(payload, "due_date"))
	if dueDate == "" {
		dueDate = strings.TrimSpace(payloadString(payload, "due"))
	}
	projectKey := strings.TrimSpace(payloadString(payload, "project_key"))
	if projectKey == "" {
		projectKey = strings.TrimSpace(payloadString(payload, "project"))
	}
	owner := strings.TrimSpace(payloadString(payload, "owner"))
	note := strings.TrimSpace(payloadString(payload, "note"))
	if len([]rune(note)) > maxAgentTodoNoteLen {
		return nil, NewAgentApiError("invalid_input", "note is too long")
	}
	linkedSessionKey := strings.TrimSpace(payloadString(payload, "linked_session_key"))
	if linkedSessionKey == "" {
		linkedSessionKey = strings.TrimSpace(payloadString(payload, "session_key"))
	}
	sourcePath := strings.TrimSpace(payloadString(payload, "source_path"))
	reminderAt := strings.TrimSpace(payloadString(payload, "reminder_at"))
	reminderChannel := strings.TrimSpace(payloadString(payload, "reminder_channel"))
	reminderTarget := strings.TrimSpace(payloadString(payload, "reminder_target"))
	recurrence := strings.TrimSpace(payloadString(payload, "recurrence"))

	created, err := settingsapi.CreateTodo(ctx, h.options.Store, settingsapi.OfficeTodoItem{
		Text:             text,
		Priority:         priority,
		DueDate:          dueDate,
		Owner:            owner,
		ProjectKey:       projectKey,
		Note:             note,
		LinkedSessionKey: linkedSessionKey,
		SourcePath:       sourcePath,
		ReminderAt:       reminderAt,
		ReminderChannel:  reminderChannel,
		ReminderTarget:   reminderTarget,
		Recurrence:       recurrence,
	})
	if err != nil {
		if errors.Is(err, settingsapi.ErrTodoTextEmpty) {
			return nil, NewAgentApiError("invalid_input", "text is required")
		}
		if errors.Is(err, settingsapi.ErrTodoInvalidReminderAt) || errors.Is(err, settingsapi.ErrTodoInvalidRecurrence) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("create todo: %w", err)
	}

	h.publishTodosChanged(ctx, created.ID, "created")
	return map[string]any{
		"ok":   true,
		"item": created,
	}, nil
}

func optionalStringField(payload map[string]any, keys ...string) (string, bool, error) {
	for _, key := range keys {
		raw, exists := payload[key]
		if !exists {
			continue
		}
		if raw == nil {
			return "", true, nil
		}
		str, ok := raw.(string)
		if !ok {
			return "", false, fmt.Errorf("%s must be a string", key)
		}
		return str, true, nil
	}
	return "", false, nil
}

func (h *Handler) invokeTodosUpdate(ctx context.Context, payload map[string]any) (any, error) {
	id := strings.TrimSpace(payloadString(payload, "id"))
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "todo_id"))
	}
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}

	sourceHint := strings.ToLower(strings.TrimSpace(payloadString(payload, "source")))
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))
	if sourceHint == "meeting" || sourceHint == "meetings" || meetingID != "" {
		return h.invokeMeetingActionItemsUpdate(ctx, payload)
	}

	var patch settingsapi.OfficeTodoPatch
	changed := false

	if rawText, ok, err := optionalStringField(payload, "text", "title"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawText)
		if clean == "" {
			return nil, NewAgentApiError("invalid_input", "text must not be empty")
		}
		if len([]rune(clean)) > maxAgentTodoTextLen {
			return nil, NewAgentApiError("invalid_input", "text is too long")
		}
		patch.Text = &clean
		changed = true
	}

	if rawStatus, ok, err := optionalStringField(payload, "status"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		norm, valid := parseAgentTodoStatus(rawStatus)
		if !valid {
			return nil, NewAgentApiError("invalid_input", "status must be one of: open, done")
		}
		patch.Status = &norm
		changed = true
	}

	if rawPriority, ok, err := optionalStringField(payload, "priority"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		norm, valid := parseAgentTodoPriority(rawPriority)
		if !valid {
			return nil, NewAgentApiError("invalid_input", "priority must be one of: high, medium, low")
		}
		patch.Priority = &norm
		changed = true
	}

	if rawDue, ok, err := optionalStringField(payload, "due_date", "due"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawDue)
		patch.DueDate = &clean
		changed = true
	}

	if rawOwner, ok, err := optionalStringField(payload, "owner"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawOwner)
		patch.Owner = &clean
		changed = true
	}

	if rawProject, ok, err := optionalStringField(payload, "project_key", "project"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawProject)
		patch.ProjectKey = &clean
		changed = true
	}

	if rawNote, ok, err := optionalStringField(payload, "note"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawNote)
		if len([]rune(clean)) > maxAgentTodoNoteLen {
			return nil, NewAgentApiError("invalid_input", "note is too long")
		}
		patch.Note = &clean
		changed = true
	}

	if rawLinked, ok, err := optionalStringField(payload, "linked_session_key", "session_key"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawLinked)
		patch.LinkedSessionKey = &clean
		changed = true
	}

	if rawSource, ok, err := optionalStringField(payload, "source_path"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawSource)
		patch.SourcePath = &clean
		changed = true
	}

	if rawRemAt, ok, err := optionalStringField(payload, "reminder_at"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean, normErr := settingsapi.NormalizeTodoReminderAt(rawRemAt)
		if normErr != nil {
			return nil, NewAgentApiError("invalid_input", normErr.Error())
		}
		patch.ReminderAt = &clean
		changed = true
	}

	if rawRemCh, ok, err := optionalStringField(payload, "reminder_channel"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawRemCh)
		patch.ReminderChannel = &clean
		changed = true
	}

	if rawRemTgt, ok, err := optionalStringField(payload, "reminder_target"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean := strings.TrimSpace(rawRemTgt)
		patch.ReminderTarget = &clean
		changed = true
	}

	if rawRec, ok, err := optionalStringField(payload, "recurrence"); err != nil {
		return nil, NewAgentApiError("invalid_input", err.Error())
	} else if ok {
		clean, normErr := settingsapi.NormalizeTodoRecurrence(rawRec)
		if normErr != nil {
			return nil, NewAgentApiError("invalid_input", normErr.Error())
		}
		patch.Recurrence = &clean
		changed = true
	}

	if !changed {
		return nil, NewAgentApiError("invalid_input", "at least one field to update is required")
	}

	updated, nextItem, err := settingsapi.UpdateTodoWithResult(ctx, h.options.Store, id, patch)
	if err != nil {
		if errors.Is(err, settingsapi.ErrTodoNotFound) {
			// Seamless fallback: transparently operate on meeting action items when ID belongs to a meeting.
			if mtgResp, mtgErr := h.invokeMeetingActionItemsUpdate(ctx, payload); mtgErr == nil {
				return mtgResp, nil
			}
			return nil, NewAgentApiError("not_found", "Todo not found")
		}
		if errors.Is(err, settingsapi.ErrTodoInvalidReminderAt) || errors.Is(err, settingsapi.ErrTodoInvalidRecurrence) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("update todo: %w", err)
	}

	h.publishTodosChanged(ctx, updated.ID, "updated")
	resp := map[string]any{
		"ok":     true,
		"source": "personal",
		"item":   updated,
	}
	if nextItem != nil {
		resp["next_item"] = *nextItem
	}
	return resp, nil
}

func (h *Handler) invokeTodosDelete(ctx context.Context, payload map[string]any) (any, error) {
	id := strings.TrimSpace(payloadString(payload, "id"))
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "todo_id"))
	}
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}

	sourceHint := strings.ToLower(strings.TrimSpace(payloadString(payload, "source")))
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))
	if sourceHint == "meeting" || sourceHint == "meetings" || meetingID != "" {
		return h.invokeMeetingActionItemsDelete(ctx, payload)
	}

	if err := settingsapi.DeleteTodo(ctx, h.options.Store, id); err != nil {
		if errors.Is(err, settingsapi.ErrTodoNotFound) {
			if mtgResp, mtgErr := h.invokeMeetingActionItemsDelete(ctx, payload); mtgErr == nil {
				return mtgResp, nil
			}
			return nil, NewAgentApiError("not_found", "Todo not found")
		}
		return nil, fmt.Errorf("delete todo: %w", err)
	}

	h.publishTodosChanged(ctx, id, "deleted")
	return map[string]any{
		"ok":     true,
		"source": "personal",
		"id":     id,
	}, nil
}

func (h *Handler) invokeTodosFeedback(ctx context.Context, payload map[string]any) (any, error) {
	id := strings.TrimSpace(payloadString(payload, "id"))
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "todo_id"))
	}
	if id == "" {
		id = strings.TrimSpace(payloadString(payload, "item_id"))
	}
	if id == "" {
		return nil, NewAgentApiError("invalid_input", "id is required")
	}
	sourceHint := strings.ToLower(strings.TrimSpace(payloadString(payload, "source")))
	meetingID := strings.TrimSpace(payloadString(payload, "meeting_id"))
	if sourceHint == "meeting" || sourceHint == "meetings" || meetingID != "" {
		return h.invokeMeetingActionItemsFeedback(ctx, payload)
	}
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

	res, err := settingsapi.SubmitTodoFeedback(ctx, h.options.Store, settingsapi.TodoFeedbackRequest{
		TodoID:           id,
		Decision:         decision,
		Reason:           reason,
		Source:           "agent",
		ApplyTodoEffect:  applyEffect,
		NotifyHub:        notifyHub,
		TargetSessionKey: targetSK,
	}, h.options.CommandSubmit)
	if err != nil {
		if errors.Is(err, settingsapi.ErrTodoNotFound) {
			if mtgResp, mtgErr := h.invokeMeetingActionItemsFeedback(ctx, payload); mtgErr == nil {
				return mtgResp, nil
			}
			return nil, NewAgentApiError("not_found", "Todo not found")
		}
		if errors.Is(err, settingsapi.ErrTodoInvalidDecision) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("submit todo feedback: %w", err)
	}

	h.publishTodosChanged(ctx, id, "feedback")
	out := map[string]any{
		"ok":       true,
		"source":   "personal",
		"feedback": res.Feedback,
		"item":     res.Item,
	}
	if res.NotifiedSession != "" {
		out["notified_session"] = res.NotifiedSession
	}
	if res.NotifyError != "" {
		out["notify_error"] = res.NotifyError
	}
	return out, nil
}

func (h *Handler) invokeTodosFeedbackList(ctx context.Context, payload map[string]any) (any, error) {
	todoID := strings.TrimSpace(payloadString(payload, "todo_id"))
	if todoID == "" {
		todoID = strings.TrimSpace(payloadString(payload, "id"))
	}
	decision := strings.TrimSpace(payloadString(payload, "decision"))
	limit := 50
	if rawLimit, exists := payload["limit"]; exists && rawLimit != nil {
		n, ok := parseLooseInt(rawLimit)
		if !ok || n <= 0 {
			return nil, NewAgentApiError("invalid_input", "limit must be a positive integer")
		}
		limit = n
	}
	items, err := settingsapi.ListTodoFeedbacks(ctx, h.options.Store, settingsapi.TodoFeedbackFilter{
		TodoID:   todoID,
		Decision: decision,
		Limit:    limit,
	})
	if err != nil {
		if errors.Is(err, settingsapi.ErrTodoInvalidDecision) {
			return nil, NewAgentApiError("invalid_input", err.Error())
		}
		return nil, fmt.Errorf("list todo feedbacks: %w", err)
	}
	return map[string]any{
		"ok":    true,
		"items": items,
		"total": len(items),
	}, nil
}
