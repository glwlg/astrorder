package settingsapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/store"
)

const (
	prefTodoFeedbacksKey  = "office:todo_feedbacks"
	maxTodoFeedbacksCount = 500
	maxFeedbackReasonLen  = 1000

	TodoDecisionAccepted       = "accepted"
	TodoDecisionFixInExecution = "fix_in_execution"
	TodoDecisionOutOfScope     = "out_of_scope"
)

var ErrTodoInvalidDecision = errors.New("decision 必须为 accepted（采纳执行）/ fix_in_execution（降级落地调）/ out_of_scope（非我职责）")

// TodoFeedbackRecord persists one decision-calibration event for a todo item.
type TodoFeedbackRecord struct {
	ID               string `json:"id"`
	TodoID           string `json:"todo_id"`
	TodoText         string `json:"todo_text"`
	ProjectKey       string `json:"project_key,omitempty"`
	LinkedSessionKey string `json:"linked_session_key,omitempty"`
	SourcePath       string `json:"source_path,omitempty"`
	Decision         string `json:"decision"`
	DecisionLabel    string `json:"decision_label"`
	Reason           string `json:"reason,omitempty"`
	Source           string `json:"source,omitempty"`
	NotifiedSession  string `json:"notified_session,omitempty"`
	CreatedAt        string `json:"created_at"`
}

// TodoFeedbackRequest describes a calibration feedback submission.
type TodoFeedbackRequest struct {
	TodoID           string
	Decision         string
	Reason           string
	Source           string // "ui" | "agent"
	ApplyTodoEffect  *bool  // default true
	NotifyHub        *bool  // default true
	TargetSessionKey string // optional override
}

// TodoFeedbackResult returns the recorded feedback, updated todo, and delivery details.
type TodoFeedbackResult struct {
	Feedback        TodoFeedbackRecord `json:"feedback"`
	Item            OfficeTodoItem     `json:"item"`
	NotifiedSession string             `json:"notified_session,omitempty"`
	NotifyError     string             `json:"notify_error,omitempty"`
}

// TodoFeedbackFilter narrows listed feedback history.
type TodoFeedbackFilter struct {
	TodoID   string
	Decision string
	Limit    int
}

func randomFeedbackID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "tfb_" + hex.EncodeToString(b[:])
}

// NormalizeTodoDecision normalizes decision values and returns canonical id + Chinese label.
func NormalizeTodoDecision(raw string) (canonical string, label string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "accepted", "accept", "采纳", "采纳执行":
		return TodoDecisionAccepted, "采纳执行", true
	case "fix_in_execution", "downgrade", "l2", "降级", "降级落地调", "落地调":
		return TodoDecisionFixInExecution, "降级落地调", true
	case "out_of_scope", "not_my_scope", "ignore", "非我职责", "不归我", "归档忽略":
		return TodoDecisionOutOfScope, "非我职责", true
	default:
		return "", "", false
	}
}

func loadTodoFeedbacksFromStore(ctx context.Context, st *store.Store) ([]TodoFeedbackRecord, error) {
	if st == nil {
		return []TodoFeedbackRecord{}, nil
	}
	pref, err := st.GetPreference(ctx, prefTodoFeedbacksKey)
	if err != nil {
		return nil, err
	}
	if !pref.Exists || pref.Value == nil {
		return []TodoFeedbackRecord{}, nil
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return []TodoFeedbackRecord{}, nil
	}
	var list []TodoFeedbackRecord
	if err := json.Unmarshal(raw, &list); err != nil {
		return []TodoFeedbackRecord{}, nil
	}
	return list, nil
}

func saveTodoFeedbacksToStore(ctx context.Context, st *store.Store, list []TodoFeedbackRecord) error {
	if st == nil {
		return errors.New("store unavailable")
	}
	if len(list) > maxTodoFeedbacksCount {
		list = list[:maxTodoFeedbacksCount]
	}
	return st.SetPreference(ctx, prefTodoFeedbacksKey, list, true)
}

func readDefaultOfficeHubSessionKey(ctx context.Context, st *store.Store) string {
	if st == nil {
		return ""
	}
	pref, err := st.GetPreference(ctx, prefOfficeCommandCenter)
	if err != nil || !pref.Exists || pref.Value == nil {
		return ""
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return ""
	}
	var cfg OfficeCommandCenterSettings
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return ""
	}
	return strings.TrimSpace(cfg.SessionKey)
}

// ListTodoFeedbacks returns persisted decision calibration records (newest first).
func ListTodoFeedbacks(ctx context.Context, st *store.Store, filter TodoFeedbackFilter) ([]TodoFeedbackRecord, error) {
	todosMu.Lock()
	list, err := loadTodoFeedbacksFromStore(ctx, st)
	todosMu.Unlock()
	if err != nil {
		return nil, err
	}
	wantTodo := strings.TrimSpace(filter.TodoID)
	wantDecision := ""
	if strings.TrimSpace(filter.Decision) != "" {
		norm, _, ok := NormalizeTodoDecision(filter.Decision)
		if !ok {
			return nil, ErrTodoInvalidDecision
		}
		wantDecision = norm
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > maxTodoFeedbacksCount {
		limit = maxTodoFeedbacksCount
	}
	out := make([]TodoFeedbackRecord, 0, min(limit, len(list)))
	for _, rec := range list {
		if wantTodo != "" && rec.TodoID != wantTodo {
			continue
		}
		if wantDecision != "" && rec.Decision != wantDecision {
			continue
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// SubmitTodoFeedback records a decision calibration on a todo item, applies the
// corresponding local todo adjustment (priority downgrade / archival), persists
// history in office:todo_feedbacks, and optionally pushes a silent calibration
// event to the command center (or linked session).
func SubmitTodoFeedback(
	ctx context.Context,
	st *store.Store,
	req TodoFeedbackRequest,
	sessionSubmit func(context.Context, map[string]any) (map[string]any, error),
) (TodoFeedbackResult, error) {
	cleanID := strings.TrimSpace(req.TodoID)
	if cleanID == "" {
		return TodoFeedbackResult{}, ErrTodoNotFound
	}
	decision, label, ok := NormalizeTodoDecision(req.Decision)
	if !ok {
		return TodoFeedbackResult{}, ErrTodoInvalidDecision
	}
	reason := strings.TrimSpace(req.Reason)
	if runes := []rune(reason); len(runes) > maxFeedbackReasonLen {
		reason = strings.TrimSpace(string(runes[:maxFeedbackReasonLen]))
	}
	applyEffect := true
	if req.ApplyTodoEffect != nil {
		applyEffect = *req.ApplyTodoEffect
	}
	notifyHub := true
	if req.NotifyHub != nil {
		notifyHub = *req.NotifyHub
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "ui"
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)

	todosMu.Lock()
	list, err := loadTodosFromStore(ctx, st)
	if err != nil {
		todosMu.Unlock()
		return TodoFeedbackResult{}, err
	}
	idx := -1
	for i := range list {
		if list[i].ID == cleanID {
			idx = i
			break
		}
	}
	if idx < 0 {
		todosMu.Unlock()
		return TodoFeedbackResult{}, ErrTodoNotFound
	}

	item := list[idx]
	item.LastDecision = decision
	item.LastDecisionNote = reason
	item.LastDecisionAt = nowStr
	item.UpdatedAt = nowStr
	if applyEffect {
		switch decision {
		case TodoDecisionFixInExecution:
			item.Priority = "low"
		case TodoDecisionOutOfScope:
			item.Status = "done"
		}
	}
	if reason != "" {
		tag := fmt.Sprintf("[校准·%s] %s", label, reason)
		if item.Note == "" {
			item.Note = tag
		} else if !strings.Contains(item.Note, tag) {
			item.Note = item.Note + "\n" + tag
		}
	}
	list[idx] = item
	if err := saveTodosToStore(ctx, st, list); err != nil {
		todosMu.Unlock()
		return TodoFeedbackResult{}, err
	}

	fb := TodoFeedbackRecord{
		ID:               randomFeedbackID(),
		TodoID:           item.ID,
		TodoText:         item.Text,
		ProjectKey:       item.ProjectKey,
		LinkedSessionKey: item.LinkedSessionKey,
		SourcePath:       item.SourcePath,
		Decision:         decision,
		DecisionLabel:    label,
		Reason:           reason,
		Source:           source,
		CreatedAt:        nowStr,
	}
	history, err := loadTodoFeedbacksFromStore(ctx, st)
	if err != nil {
		history = []TodoFeedbackRecord{}
	}
	history = append([]TodoFeedbackRecord{fb}, history...)
	if err := saveTodoFeedbacksToStore(ctx, st, history); err != nil {
		todosMu.Unlock()
		return TodoFeedbackResult{}, err
	}
	todosMu.Unlock()

	res := TodoFeedbackResult{
		Feedback: fb,
		Item:     item,
	}

	if notifyHub && sessionSubmit != nil {
		targetSK := strings.TrimSpace(req.TargetSessionKey)
		if targetSK == "" {
			targetSK = readDefaultOfficeHubSessionKey(ctx, st)
		}
		if targetSK == "" {
			targetSK = strings.TrimSpace(item.LinkedSessionKey)
		}
		if targetSK != "" {
			parts := strings.SplitN(targetSK, "::", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
				prompt := formatTodoFeedbackSilentPrompt(fb)
				payload := map[string]any{
					"id":         "todofb-" + fb.ID,
					"agent_id":   strings.TrimSpace(parts[0]),
					"session_id": strings.TrimSpace(parts[1]),
					"action":     "send",
					"text":       prompt,
				}
				if _, sErr := sessionSubmit(ctx, payload); sErr != nil {
					res.NotifyError = sErr.Error()
				} else {
					res.NotifiedSession = targetSK
					res.Feedback.NotifiedSession = targetSK
					// Best-effort update NotifiedSession on stored feedback record
					todosMu.Lock()
					if hist, hErr := loadTodoFeedbacksFromStore(ctx, st); hErr == nil {
						for i := range hist {
							if hist[i].ID == fb.ID {
								hist[i].NotifiedSession = targetSK
								_ = saveTodoFeedbacksToStore(ctx, st, hist)
								break
							}
						}
					}
					todosMu.Unlock()
				}
			}
		}
	}

	return res, nil
}

// ExternalFeedbackInput allows sibling todo domains (such as meeting action items)
// to share the unified office:todo_feedbacks history store and command-center push.
type ExternalFeedbackInput struct {
	TodoID           string
	TodoText         string
	ProjectKey       string
	LinkedSessionKey string
	SourcePath       string
	Decision         string
	Reason           string
	Source           string
	NotifyHub        *bool
	TargetSessionKey string
}

// RecordExternalTodoFeedback persists a calibration feedback entry from a sibling
// todo source into office:todo_feedbacks and optionally silently pushes it to the
// default command-center session.
func RecordExternalTodoFeedback(
	ctx context.Context,
	st *store.Store,
	req ExternalFeedbackInput,
	sessionSubmit func(context.Context, map[string]any) (map[string]any, error),
) (TodoFeedbackRecord, string, string, error) {
	decision, label, ok := NormalizeTodoDecision(req.Decision)
	if !ok {
		return TodoFeedbackRecord{}, "", "", ErrTodoInvalidDecision
	}
	reason := strings.TrimSpace(req.Reason)
	if runes := []rune(reason); len(runes) > maxFeedbackReasonLen {
		reason = strings.TrimSpace(string(runes[:maxFeedbackReasonLen]))
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		source = "meeting_ui"
	}
	notifyHub := true
	if req.NotifyHub != nil {
		notifyHub = *req.NotifyHub
	}
	fb := TodoFeedbackRecord{
		ID:               randomFeedbackID(),
		TodoID:           strings.TrimSpace(req.TodoID),
		TodoText:         strings.TrimSpace(req.TodoText),
		ProjectKey:       strings.TrimSpace(req.ProjectKey),
		LinkedSessionKey: strings.TrimSpace(req.LinkedSessionKey),
		SourcePath:       strings.TrimSpace(req.SourcePath),
		Decision:         decision,
		DecisionLabel:    label,
		Reason:           reason,
		Source:           source,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	}

	todosMu.Lock()
	history, err := loadTodoFeedbacksFromStore(ctx, st)
	if err != nil {
		history = []TodoFeedbackRecord{}
	}
	history = append([]TodoFeedbackRecord{fb}, history...)
	saveErr := saveTodoFeedbacksToStore(ctx, st, history)
	todosMu.Unlock()
	if saveErr != nil {
		return TodoFeedbackRecord{}, "", "", saveErr
	}

	notifiedSession := ""
	notifyErrStr := ""
	if notifyHub && sessionSubmit != nil {
		targetSK := strings.TrimSpace(req.TargetSessionKey)
		if targetSK == "" {
			targetSK = readDefaultOfficeHubSessionKey(ctx, st)
		}
		if targetSK == "" {
			targetSK = strings.TrimSpace(req.LinkedSessionKey)
		}
		if targetSK != "" {
			parts := strings.SplitN(targetSK, "::", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[0]) != "" && strings.TrimSpace(parts[1]) != "" {
				prompt := formatTodoFeedbackSilentPrompt(fb)
				payload := map[string]any{
					"id":         "todofb-" + fb.ID,
					"agent_id":   strings.TrimSpace(parts[0]),
					"session_id": strings.TrimSpace(parts[1]),
					"action":     "send",
					"text":       prompt,
				}
				if _, sErr := sessionSubmit(ctx, payload); sErr != nil {
					notifyErrStr = sErr.Error()
				} else {
					notifiedSession = targetSK
					fb.NotifiedSession = targetSK
					todosMu.Lock()
					if hist, hErr := loadTodoFeedbacksFromStore(ctx, st); hErr == nil {
						for i := range hist {
							if hist[i].ID == fb.ID {
								hist[i].NotifiedSession = targetSK
								_ = saveTodoFeedbacksToStore(ctx, st, hist)
								break
							}
						}
					}
					todosMu.Unlock()
				}
			}
		}
	}
	return fb, notifiedSession, notifyErrStr, nil
}

func formatTodoFeedbackSilentPrompt(fb TodoFeedbackRecord) string {
	lines := []string{
		fmt.Sprintf("【待办一键决策校准反馈】动作：%s（%s）", fb.DecisionLabel, fb.Decision),
		fmt.Sprintf("- 待办内容：%s（ID: %s）", fb.TodoText, fb.TodoID),
	}
	if fb.ProjectKey != "" {
		lines = append(lines, "- 所属项目："+fb.ProjectKey)
	}
	if fb.Reason != "" {
		lines = append(lines, "- 校准批注："+fb.Reason)
	}
	if fb.SourcePath != "" {
		lines = append(lines, "- 来源文档："+fb.SourcePath)
	}
	if fb.LinkedSessionKey != "" {
		lines = append(lines, "- 关联会话："+fb.LinkedSessionKey)
	}
	if rawJSON, err := json.Marshal(fb); err == nil {
		lines = append(lines, "```json\n"+string(rawJSON)+"\n```")
	}
	lines = append(lines, "请静默吸收上述决策校准信号并按需沉淀到用户的决策偏好规则文档中，无需额外打扰。")
	return strings.Join(lines, "\n")
}

func (h *handler) handleListTodoFeedbacks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
		if n, err := strconv.Atoi(rawLimit); err == nil && n > 0 {
			limit = n
		}
	}
	items, err := ListTodoFeedbacks(r.Context(), h.Store, TodoFeedbackFilter{
		TodoID:   q.Get("todo_id"),
		Decision: q.Get("decision"),
		Limit:    limit,
	})
	if err != nil {
		if errors.Is(err, ErrTodoInvalidDecision) {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "读取待办校准历史失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"total": len(items),
	})
}

func (h *handler) handleSubmitTodoFeedback(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Decision         string `json:"decision"`
		Reason           string `json:"reason"`
		Note             string `json:"note"`
		ApplyTodoEffect  *bool  `json:"apply_todo_effect"`
		NotifyHub        *bool  `json:"notify_hub"`
		TargetSessionKey string `json:"target_session_key"`
	}
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = strings.TrimSpace(req.Note)
	}
	res, err := SubmitTodoFeedback(r.Context(), h.Store, TodoFeedbackRequest{
		TodoID:           id,
		Decision:         req.Decision,
		Reason:           reason,
		Source:           "ui",
		ApplyTodoEffect:  req.ApplyTodoEffect,
		NotifyHub:        req.NotifyHub,
		TargetSessionKey: req.TargetSessionKey,
	}, h.SessionSubmit)
	if err != nil {
		if errors.Is(err, ErrTodoNotFound) {
			fail(w, http.StatusNotFound, err.Error())
			return
		}
		if errors.Is(err, ErrTodoInvalidDecision) {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "提交待办决策校准失败")
		return
	}
	if h.EventPub != nil {
		_ = h.EventPub.Publish(r.Context(), "todos.changed", map[string]any{
			"todo_id":  id,
			"action":   "feedback",
			"decision": res.Feedback.Decision,
			"source":   "ui",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"feedback":         res.Feedback,
		"item":             res.Item,
		"notified_session": res.NotifiedSession,
		"notify_error":     res.NotifyError,
	})
}
