package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/store"
	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

const (
	scheduleTickInterval      = 15 * time.Second
	scheduleCircuitBreakerMax = 3
	maxSchedulePromptLen      = 100000
	maxScheduleNameLen        = 200
	maxAlertKeywordsLen       = 2000
	maxPatrolSummaryRunes     = 200

	patrolStatusOK           = "ok"
	patrolStatusAlert        = "alert"
	defaultPatrolKeywordsCSV = "失败,报错,异常,超时,缺口,中断,告警,failed,error,timeout,exception,critical"
)

type scheduleWire struct {
	store.SessionSchedule
	SessionTitle        string `json:"session_title,omitempty"`
	SessionStatus       string `json:"session_status,omitempty"`
	SessionArchived     bool   `json:"session_archived,omitempty"`
	SessionApprovalMode string `json:"session_approval_mode,omitempty"`
	AgentName           string `json:"agent_name,omitempty"`
	AgentKind           string `json:"agent_kind,omitempty"`
}

func scheduleToMap(item scheduleWire) map[string]any {
	raw, _ := json.Marshal(item)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out
}

func scheduleSpecFromStore(item store.SessionSchedule) ScheduleSpec {
	return ScheduleSpec{
		ScheduleKind:    item.ScheduleKind,
		CronExpr:        item.CronExpr,
		IntervalMinutes: item.IntervalMinutes,
		DailyTime:       item.DailyTime,
		WeekdayMask:     item.WeekdayMask,
		RunAt:           item.RunAt,
		Timezone:        item.Timezone,
		WhenBusy:        item.WhenBusy,
		MisfirePolicy:   item.MisfirePolicy,
		MisfireGraceSec: item.MisfireGraceSec,
	}
}

// DefaultScheduleName returns a bounded schedule title, falling back to the first line of prompt.
func DefaultScheduleName(name, prompt string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed != "" {
		runes := []rune(trimmed)
		if len(runes) > maxScheduleNameLen {
			return string(runes[:maxScheduleNameLen])
		}
		return trimmed
	}
	firstLine := strings.TrimSpace(prompt)
	if idx := strings.IndexAny(firstLine, "\r\n"); idx >= 0 {
		firstLine = strings.TrimSpace(firstLine[:idx])
	}
	runes := []rune(firstLine)
	if len(runes) > 36 {
		return string(runes[:36]) + "…"
	}
	if len(runes) == 0 {
		return "定时任务"
	}
	return firstLine
}

func defaultScheduleName(name, prompt string) string {
	return DefaultScheduleName(name, prompt)
}

// WakeSchedules nudges the background schedule loop to re-evaluate due tasks immediately.
func (h *Handler) WakeSchedules() {
	h.wakeScheduler()
}

func (h *Handler) wakeScheduler() {
	if h.scheduleWake == nil {
		return
	}
	select {
	case h.scheduleWake <- struct{}{}:
	default:
	}
}

func (h *Handler) enrichSchedules(ctx context.Context, items []store.SessionSchedule) []scheduleWire {
	out := make([]scheduleWire, 0, len(items))
	agentCache := map[string]map[string]any{}
	sessionCache := map[string]map[string]any{}
	for _, item := range items {
		w := scheduleWire{SessionSchedule: item}
		agent, ok := agentCache[item.AgentID]
		if !ok {
			agent, _ = h.store.GetAgent(ctx, item.AgentID)
			agentCache[item.AgentID] = agent
		}
		if agent != nil {
			w.AgentName = stringValue(agent, "name")
			w.AgentKind = stringValue(agent, "kind")
		}
		skey := item.AgentID + "\x00" + item.SessionID
		sess, ok := sessionCache[skey]
		if !ok {
			sess, _ = h.store.GetSession(ctx, item.AgentID, item.SessionID)
			sessionCache[skey] = sess
		}
		if sess != nil {
			w.SessionTitle = stringValue(sess, "title")
			w.SessionStatus = stringValue(sess, "status")
			w.SessionArchived, _ = sess["archived"].(bool)
			w.SessionApprovalMode = stringValue(sess, "selected_approval_mode")
		}
		out = append(out, w)
	}
	return out
}

func (h *Handler) publishScheduleUpsert(ctx context.Context, item store.SessionSchedule) {
	enriched := h.enrichSchedules(ctx, []store.SessionSchedule{item})
	if len(enriched) > 0 {
		h.publishEvent(ctx, "session_schedule.upsert", scheduleToMap(enriched[0]))
	}
}

func (h *Handler) handleListAllSchedules(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListSessionSchedules(r.Context(), "", "")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": h.enrichSchedules(r.Context(), items)})
}

func (h *Handler) handleListSessionSchedules(w http.ResponseWriter, r *http.Request, sid string) {
	ctx := r.Context()
	aid := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	if aid == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "agent_id is required")
		return
	}
	session, err := h.store.GetSession(ctx, aid, sid)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session == nil {
		writeJSONError(w, http.StatusNotFound, "Session was not found")
		return
	}
	if archived, _ := session["archived"].(bool); archived {
		writeJSONError(w, http.StatusConflict, "已归档会话不能创建定时任务，请先取消归档")
		return
	}
	items, err := h.store.ListSessionSchedules(ctx, aid, sid)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": h.enrichSchedules(ctx, items)})
}

type previewScheduleRequest struct {
	ScheduleKind    string `json:"schedule_kind"`
	CronExpr        string `json:"cron_expr"`
	IntervalMinutes int    `json:"interval_minutes"`
	DailyTime       string `json:"daily_time"`
	WeekdayMask     int    `json:"weekday_mask"`
	RunAt           string `json:"run_at"`
	Timezone        string `json:"timezone"`
	Count           int    `json:"count"`
}

func (h *Handler) handlePreviewSchedule(w http.ResponseWriter, r *http.Request) {
	var req previewScheduleRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid schedule preview payload")
		return
	}
	spec := ScheduleSpec{
		ScheduleKind:    req.ScheduleKind,
		CronExpr:        req.CronExpr,
		IntervalMinutes: req.IntervalMinutes,
		DailyTime:       req.DailyTime,
		WeekdayMask:     req.WeekdayMask,
		RunAt:           req.RunAt,
		Timezone:        req.Timezone,
	}
	norm, err := NormalizeScheduleSpec(spec)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	count := req.Count
	if count <= 0 {
		count = 3
	}
	nextRuns, err := PreviewScheduleRuns(norm, time.Now().UTC(), count)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":     true,
		"timezone":  norm.Timezone,
		"next_runs": nextRuns,
	})
}

type createScheduleRequest struct {
	AgentID         string `json:"agent_id"`
	Name            string `json:"name"`
	Prompt          string `json:"prompt"`
	Enabled         *bool  `json:"enabled"`
	ScheduleKind    string `json:"schedule_kind"`
	CronExpr        string `json:"cron_expr"`
	IntervalMinutes int    `json:"interval_minutes"`
	DailyTime       string `json:"daily_time"`
	WeekdayMask     int    `json:"weekday_mask"`
	RunAt           string `json:"run_at"`
	Timezone        string `json:"timezone"`
	WhenBusy        string `json:"when_busy"`
	MisfirePolicy   string `json:"misfire_policy"`
	MisfireGraceSec int    `json:"misfire_grace_sec"`
	PatrolMode      bool   `json:"patrol_mode"`
	AlertKeywords   string `json:"alert_keywords"`
}

func (h *Handler) handleCreateSessionSchedule(w http.ResponseWriter, r *http.Request, sid string) {
	ctx := r.Context()
	var req createScheduleRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid schedule payload")
		return
	}
	aid := strings.TrimSpace(req.AgentID)
	if aid == "" {
		aid = strings.TrimSpace(r.URL.Query().Get("agent_id"))
	}
	if aid == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "agent_id is required")
		return
	}
	session, err := h.store.GetSession(ctx, aid, sid)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if session == nil {
		writeJSONError(w, http.StatusNotFound, "Session was not found")
		return
	}
	if archived, _ := session["archived"].(bool); archived {
		writeJSONError(w, http.StatusConflict, "已归档会话不能创建定时任务，请先取消归档")
		return
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "prompt is required")
		return
	}
	if len(prompt) > maxSchedulePromptLen {
		writeJSONError(w, http.StatusUnprocessableEntity, "prompt is too long")
		return
	}
	alertKeywords := strings.TrimSpace(req.AlertKeywords)
	if len(alertKeywords) > maxAlertKeywordsLen {
		writeJSONError(w, http.StatusUnprocessableEntity, "alert_keywords is too long")
		return
	}
	spec, err := NormalizeScheduleSpec(ScheduleSpec{
		ScheduleKind:    req.ScheduleKind,
		CronExpr:        req.CronExpr,
		IntervalMinutes: req.IntervalMinutes,
		DailyTime:       req.DailyTime,
		WeekdayMask:     req.WeekdayMask,
		RunAt:           req.RunAt,
		Timezone:        req.Timezone,
		WhenBusy:        req.WhenBusy,
		MisfirePolicy:   req.MisfirePolicy,
		MisfireGraceSec: req.MisfireGraceSec,
	})
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now().UTC()
	nextRunAt := ""
	if enabled {
		next, ok, err := NextScheduleRun(spec, now)
		if err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if !ok {
			writeJSONError(w, http.StatusUnprocessableEntity, "One-time schedule run_at must be in the future")
			return
		}
		nextRunAt = next.UTC().Format(time.RFC3339)
	}
	item := store.SessionSchedule{
		AgentID:         aid,
		SessionID:       sid,
		Name:            defaultScheduleName(req.Name, prompt),
		Prompt:          prompt,
		Enabled:         enabled,
		ScheduleKind:    spec.ScheduleKind,
		CronExpr:        spec.CronExpr,
		IntervalMinutes: spec.IntervalMinutes,
		DailyTime:       spec.DailyTime,
		WeekdayMask:     spec.WeekdayMask,
		RunAt:           spec.RunAt,
		Timezone:        spec.Timezone,
		WhenBusy:        spec.WhenBusy,
		MisfirePolicy:   spec.MisfirePolicy,
		MisfireGraceSec: spec.MisfireGraceSec,
		NextRunAt:       nextRunAt,
		PatrolMode:      req.PatrolMode,
		AlertKeywords:   alertKeywords,
	}
	created, err := h.store.CreateSessionSchedule(ctx, item)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	h.publishScheduleUpsert(ctx, created)
	h.wakeScheduler()
	enriched := h.enrichSchedules(ctx, []store.SessionSchedule{created})
	writeJSON(w, http.StatusCreated, enriched[0])
}

type updateScheduleRequest struct {
	Name            *string `json:"name"`
	Prompt          *string `json:"prompt"`
	Enabled         *bool   `json:"enabled"`
	ScheduleKind    *string `json:"schedule_kind"`
	CronExpr        *string `json:"cron_expr"`
	IntervalMinutes *int    `json:"interval_minutes"`
	DailyTime       *string `json:"daily_time"`
	WeekdayMask     *int    `json:"weekday_mask"`
	RunAt           *string `json:"run_at"`
	Timezone        *string `json:"timezone"`
	WhenBusy        *string `json:"when_busy"`
	MisfirePolicy   *string `json:"misfire_policy"`
	MisfireGraceSec *int    `json:"misfire_grace_sec"`
	PatrolMode      *bool   `json:"patrol_mode"`
	AlertKeywords   *string `json:"alert_keywords"`
}

func (h *Handler) handleUpdateSchedule(w http.ResponseWriter, r *http.Request, scheduleID string) {
	ctx := r.Context()
	existing, err := h.store.GetSessionSchedule(ctx, scheduleID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeJSONError(w, http.StatusNotFound, "Schedule was not found")
		return
	}
	var req updateScheduleRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid schedule update payload")
		return
	}
	updated := *existing
	timingChanged := false
	if req.Prompt != nil {
		prompt := strings.TrimSpace(*req.Prompt)
		if prompt == "" {
			writeJSONError(w, http.StatusUnprocessableEntity, "prompt is required")
			return
		}
		if len(prompt) > maxSchedulePromptLen {
			writeJSONError(w, http.StatusUnprocessableEntity, "prompt is too long")
			return
		}
		updated.Prompt = prompt
	}
	if req.Name != nil {
		updated.Name = defaultScheduleName(*req.Name, updated.Prompt)
	}
	if req.ScheduleKind != nil {
		updated.ScheduleKind = *req.ScheduleKind
		timingChanged = true
	}
	if req.CronExpr != nil {
		updated.CronExpr = *req.CronExpr
		timingChanged = true
	}
	if req.IntervalMinutes != nil {
		updated.IntervalMinutes = *req.IntervalMinutes
		timingChanged = true
	}
	if req.DailyTime != nil {
		updated.DailyTime = *req.DailyTime
		timingChanged = true
	}
	if req.WeekdayMask != nil {
		updated.WeekdayMask = *req.WeekdayMask
		timingChanged = true
	}
	if req.RunAt != nil {
		updated.RunAt = *req.RunAt
		timingChanged = true
	}
	if req.Timezone != nil {
		updated.Timezone = *req.Timezone
		timingChanged = true
	}
	if req.WhenBusy != nil {
		updated.WhenBusy = *req.WhenBusy
	}
	if req.MisfirePolicy != nil {
		updated.MisfirePolicy = *req.MisfirePolicy
	}
	if req.MisfireGraceSec != nil {
		updated.MisfireGraceSec = *req.MisfireGraceSec
	}
	if req.PatrolMode != nil {
		updated.PatrolMode = *req.PatrolMode
	}
	if req.AlertKeywords != nil {
		alertKeywords := strings.TrimSpace(*req.AlertKeywords)
		if len(alertKeywords) > maxAlertKeywordsLen {
			writeJSONError(w, http.StatusUnprocessableEntity, "alert_keywords is too long")
			return
		}
		updated.AlertKeywords = alertKeywords
	}
	enabledChanged := false
	if req.Enabled != nil {
		if *req.Enabled != updated.Enabled {
			enabledChanged = true
		}
		updated.Enabled = *req.Enabled
		if updated.Enabled {
			updated.ConsecutiveFailures = 0
			updated.PauseReason = ""
		}
	}

	spec, err := NormalizeScheduleSpec(scheduleSpecFromStore(updated))
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	updated.ScheduleKind = spec.ScheduleKind
	updated.CronExpr = spec.CronExpr
	updated.IntervalMinutes = spec.IntervalMinutes
	updated.DailyTime = spec.DailyTime
	updated.WeekdayMask = spec.WeekdayMask
	updated.RunAt = spec.RunAt
	updated.Timezone = spec.Timezone
	updated.WhenBusy = spec.WhenBusy
	updated.MisfirePolicy = spec.MisfirePolicy
	updated.MisfireGraceSec = spec.MisfireGraceSec

	if updated.Enabled {
		sess, sErr := h.store.GetSession(ctx, existing.AgentID, existing.SessionID)
		if sErr != nil {
			writeJSONError(w, http.StatusInternalServerError, sErr.Error())
			return
		}
		if sess != nil {
			if archived, _ := sess["archived"].(bool); archived {
				writeJSONError(w, http.StatusConflict, "已归档会话不能启用定时任务，请先取消归档")
				return
			}
		}
	}

	if !updated.Enabled {
		updated.NextRunAt = ""
	} else if timingChanged || enabledChanged || strings.TrimSpace(updated.NextRunAt) == "" {
		next, ok, err := NextScheduleRun(spec, time.Now().UTC())
		if err != nil {
			writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		if !ok {
			writeJSONError(w, http.StatusUnprocessableEntity, "One-time schedule run_at must be in the future")
			return
		}
		updated.NextRunAt = next.UTC().Format(time.RFC3339)
	}

	saved, err := h.store.UpdateSessionSchedule(ctx, updated)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if saved == nil {
		writeJSONError(w, http.StatusNotFound, "Schedule was not found")
		return
	}
	h.publishScheduleUpsert(ctx, *saved)
	h.wakeScheduler()
	enriched := h.enrichSchedules(ctx, []store.SessionSchedule{*saved})
	writeJSON(w, http.StatusOK, enriched[0])
}

func (h *Handler) handleDeleteSchedule(w http.ResponseWriter, r *http.Request, scheduleID string) {
	ctx := r.Context()
	existing, err := h.store.GetSessionSchedule(ctx, scheduleID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if existing == nil {
		writeJSONError(w, http.StatusNotFound, "Schedule was not found")
		return
	}
	deleted, err := h.store.DeleteSessionSchedule(ctx, scheduleID)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeJSONError(w, http.StatusNotFound, "Schedule was not found")
		return
	}
	h.publishEvent(ctx, "session_schedule.delete", map[string]any{
		"id":         existing.ID,
		"agent_id":   existing.AgentID,
		"session_id": existing.SessionID,
	})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": existing.ID})
}

var (
	errScheduleNotFound        = errors.New("Schedule was not found")
	errScheduleBusy            = errors.New("Schedule is already dispatching")
	errScheduleSessionArchived = errors.New("已归档会话不能执行定时任务，请先取消归档")
)

type migrateSchedulesRequest struct {
	FromAgentID   string `json:"from_agent_id"`
	FromSessionID string `json:"from_session_id"`
	ToAgentID     string `json:"to_agent_id"`
	ToSessionID   string `json:"to_session_id"`
}

func (h *Handler) handleMigrateSchedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req migrateSchedulesRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid schedule migration payload")
		return
	}
	fromAgent := strings.TrimSpace(req.FromAgentID)
	fromSess := strings.TrimSpace(req.FromSessionID)
	toAgent := strings.TrimSpace(req.ToAgentID)
	toSess := strings.TrimSpace(req.ToSessionID)
	if fromAgent == "" || fromSess == "" || toAgent == "" || toSess == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "from_agent_id, from_session_id, to_agent_id, and to_session_id are required")
		return
	}
	dest, err := h.store.GetSession(ctx, toAgent, toSess)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if dest == nil {
		writeJSONError(w, http.StatusNotFound, "Destination session was not found")
		return
	}
	if archived, _ := dest["archived"].(bool); archived {
		writeJSONError(w, http.StatusConflict, "不能将定时任务迁移到已归档会话")
		return
	}
	items, err := h.migrateSessionSchedulesToActiveTarget(ctx, fromAgent, fromSess, toAgent, toSess)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	enriched := h.enrichSchedules(ctx, items)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"migrated": len(items),
		"items":    enriched,
	})
}

// migrateSessionSchedulesToActiveTarget moves schedules from source to target,
// restores schedules that were only paused because the source session was
// archived (when their next run is valid on the active target), publishes
// upsert events, and wakes the scheduler.
func (h *Handler) migrateSessionSchedulesToActiveTarget(ctx context.Context, fromAgent, fromSess, toAgent, toSess string) ([]store.SessionSchedule, error) {
	items, err := h.store.MigrateSessionSchedules(ctx, fromAgent, fromSess, toAgent, toSess)
	if err != nil || len(items) == 0 {
		return items, err
	}
	nowUTC := time.Now().UTC()
	for i := range items {
		item := items[i]
		if !item.Enabled && item.PauseReason == "session_archived" {
			spec := scheduleSpecFromStore(item)
			if next, ok, nextErr := NextScheduleRun(spec, nowUTC); nextErr == nil && ok {
				item.Enabled = true
				item.PauseReason = ""
				item.NextRunAt = next.UTC().Format(time.RFC3339)
				if saved, saveErr := h.store.UpdateSessionSchedule(ctx, item); saveErr == nil && saved != nil {
					items[i] = *saved
				}
			}
		}
		h.publishScheduleUpsert(ctx, items[i])
	}
	h.wakeScheduler()
	return items, nil
}

// TriggerScheduleNow dispatches an existing schedule immediately using the same execution path as POST /api/v1/schedules/{id}/run.
func (h *Handler) TriggerScheduleNow(ctx context.Context, scheduleID string) (map[string]any, error) {
	scheduleID = strings.TrimSpace(scheduleID)
	if scheduleID == "" {
		return nil, errScheduleNotFound
	}
	existing, err := h.store.GetSessionSchedule(ctx, scheduleID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, errScheduleNotFound
	}
	if _, busy := h.scheduleBusy.LoadOrStore(scheduleID, struct{}{}); busy {
		return nil, errScheduleBusy
	}
	defer h.scheduleBusy.Delete(scheduleID)

	updated, outcome, cmdID, dispatchErr := h.dispatchSchedulePrompt(ctx, *existing, time.Now().UTC(), true)
	if errors.Is(dispatchErr, errScheduleSessionArchived) {
		return nil, errScheduleSessionArchived
	}
	enriched := h.enrichSchedules(ctx, []store.SessionSchedule{updated})
	resp := map[string]any{
		"schedule":   enriched[0],
		"outcome":    outcome,
		"command_id": cmdID,
	}
	if dispatchErr != nil {
		resp["detail"] = dispatchErr.Error()
	}
	return resp, nil
}

func (h *Handler) handleRunScheduleNow(w http.ResponseWriter, r *http.Request, scheduleID string) {
	resp, err := h.TriggerScheduleNow(r.Context(), scheduleID)
	if err != nil {
		switch {
		case errors.Is(err, errScheduleNotFound):
			writeJSONError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, errScheduleBusy), errors.Is(err, errScheduleSessionArchived):
			writeJSONError(w, http.StatusConflict, err.Error())
		default:
			writeJSONError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// RunSchedules drives scheduled session prompt dispatches on a wall-clock ticker.
func (h *Handler) RunSchedules(ctx context.Context) {
	// Wait briefly for startup initialization before the first sweep.
	timer := time.NewTimer(2 * time.Second)
	select {
	case <-ctx.Done():
		timer.Stop()
		return
	case <-timer.C:
	}

	ticker := time.NewTicker(scheduleTickInterval)
	defer ticker.Stop()

	for {
		if ctx.Err() != nil {
			return
		}
		attempt, cancel := context.WithTimeout(ctx, 45*time.Second)
		if err := h.TickSchedules(attempt, time.Now().UTC()); err != nil && ctx.Err() == nil {
			slog.Warn("session schedule tick failed", "error", err)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-h.scheduleWake:
		}
	}
}

// TickSchedules evaluates all due schedules as of `now` and dispatches eligible prompts.
func (h *Handler) TickSchedules(ctx context.Context, now time.Time) error {
	h.reconcilePendingPatrolRuns(ctx)

	nowUTC := now.UTC()
	due, err := h.store.ListDueSessionSchedules(ctx, nowUTC)
	if err != nil {
		return err
	}
	for _, item := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, busy := h.scheduleBusy.LoadOrStore(item.ID, struct{}{}); busy {
			continue
		}
		func(sched store.SessionSchedule) {
			defer h.scheduleBusy.Delete(sched.ID)
			h.executeDueSchedule(ctx, sched, nowUTC)
		}(item)
	}
	return nil
}

func (h *Handler) executeDueSchedule(ctx context.Context, sched store.SessionSchedule, nowUTC time.Time) {
	fresh, err := h.store.GetSessionSchedule(ctx, sched.ID)
	if err != nil || fresh == nil || !fresh.Enabled || strings.TrimSpace(fresh.NextRunAt) == "" {
		return
	}
	dueAt, err := parseRFC3339Time(fresh.NextRunAt)
	if err != nil || dueAt.After(nowUTC) {
		return
	}
	lag := nowUTC.Sub(dueAt)

	// Advance next_run_at atomically BEFORE dispatching to prevent double-fires across ticks/restarts.
	claimed := *fresh
	spec := scheduleSpecFromStore(claimed)
	if claimed.ScheduleKind == scheduleKindOnce {
		claimed.Enabled = false
		claimed.NextRunAt = ""
		claimed.PauseReason = "completed"
	} else {
		next, ok, nextErr := NextScheduleRun(spec, nowUTC)
		if nextErr != nil || !ok {
			claimed.Enabled = false
			claimed.NextRunAt = ""
			claimed.PauseReason = "invalid_schedule"
			claimed.LastStatus = "failed"
			if nextErr != nil {
				claimed.LastError = nextErr.Error()
			}
			if saved, saveErr := h.store.UpdateSessionSchedule(ctx, claimed); saveErr == nil && saved != nil {
				h.publishScheduleUpsert(ctx, *saved)
			}
			return
		}
		claimed.NextRunAt = next.UTC().Format(time.RFC3339)
	}

	// Check misfire policy before sending.
	misfired := false
	switch claimed.MisfirePolicy {
	case misfireSkip:
		misfired = lag > 60*time.Second
	case misfireGraceOnce, "":
		grace := claimed.MisfireGraceSec
		if grace <= 0 {
			grace = defaultMisfireGraceSec
		}
		misfired = lag > time.Duration(grace)*time.Second
	case misfireRunOnce:
		misfired = false
	}

	if misfired {
		claimed.LastRunAt = nowUTC.Format(time.RFC3339)
		claimed.LastStatus = "skipped_misfire"
		claimed.LastError = fmt.Sprintf("missed window by %s", lag.Truncate(time.Second))
		if saved, saveErr := h.store.UpdateSessionSchedule(ctx, claimed); saveErr == nil && saved != nil {
			h.publishScheduleUpsert(ctx, *saved)
		}
		return
	}

	savedClaim, err := h.store.UpdateSessionSchedule(ctx, claimed)
	if err != nil || savedClaim == nil {
		return
	}

	_, _, _, _ = h.dispatchSchedulePrompt(ctx, *savedClaim, nowUTC, false)
}

func (h *Handler) isSessionBusyForSchedule(ctx context.Context, agent, session map[string]any) bool {
	statusStr := stringValue(session, "status")
	if statusStr == "running" || statusStr == "waiting_approval" {
		return true
	}
	if h.client != nil && h.client.Daemon != nil {
		ref := buildSessionRef(stringValue(agent, "id"), stringValue(session, "id"), stringValue(session, "connection_id"))
		if busy, err := h.runningGuidance(ctx, ref); err == nil && busy {
			return true
		}
	}
	return false
}

func (h *Handler) ensureScheduleFullAccessApproval(ctx context.Context, agent, session map[string]any) {
	if h.store == nil || h.client == nil || h.client.Runtime == nil || agent == nil || session == nil {
		return
	}
	if strings.TrimSpace(stringValue(session, "selected_approval_mode")) != "" {
		return
	}
	kind := canonicalAgentKind(stringValue(agent, "kind"))
	if kind != "antigravity" && kind != "codex" {
		return
	}
	aid := stringValue(session, "agent_id")
	sid := stringValue(session, "id")
	if aid == "" || sid == "" {
		return
	}
	if err := h.bindNativeSessionWithOptions(ctx, session, map[string]any{
		"lazy_open":       true,
		"permission_mode": "always-proceed",
	}); err != nil {
		return
	}
	nativeID := stringValue(session, "source_session_id")
	if nativeID == "" {
		nativeID = sid
	}
	ref := buildSessionRef(aid, nativeID, stringValue(session, "connection_id"))
	lock := h.approvalSelectionLock(aid, sid)
	lock.Lock()
	defer lock.Unlock()
	if current, err := h.store.GetSession(ctx, aid, sid); err == nil && current != nil && strings.TrimSpace(stringValue(current, "selected_approval_mode")) != "" {
		return
	}
	appCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	receipt, err := h.client.Runtime.SetApprovalMode(appCtx, &pb.SetApprovalModeRequest{
		Meta:    newCommandMeta("", ""),
		Session: ref,
		Mode:    "full_access",
	})
	if err != nil || confirmedReceipt(receipt) != nil {
		return
	}
	if updated, err := h.store.SetSessionApprovalModeBinding(ctx, aid, sid, "full_access"); err == nil && updated != nil {
		h.publishEvent(ctx, "session.upsert", updated)
	}
}

func (h *Handler) dispatchSchedulePrompt(ctx context.Context, sched store.SessionSchedule, nowUTC time.Time, manual bool) (store.SessionSchedule, string, string, error) {
	updated := sched
	saveAndPublish := func() store.SessionSchedule {
		if saved, err := h.store.UpdateSessionSchedule(ctx, updated); err == nil && saved != nil {
			h.publishScheduleUpsert(ctx, *saved)
			return *saved
		}
		return updated
	}
	recordDispatchPatrolAlert := func(cause error) store.SessionSchedule {
		if updated.PatrolMode && cause != nil {
			status, summary := ClassifyPatrolResult("", cause, updated.AlertKeywords)
			updated.LastPatrolStatus = status
			updated.LastPatrolSummary = summary
			saved := saveAndPublish()
			if status == patrolStatusAlert {
				h.publishPatrolAlert(ctx, saved, summary)
			}
			return saved
		}
		return saveAndPublish()
	}

	session, err := h.store.GetSession(ctx, sched.AgentID, sched.SessionID)
	if err != nil {
		updated.LastRunAt = nowUTC.Format(time.RFC3339)
		updated.LastStatus = "failed"
		updated.LastError = err.Error()
		return recordDispatchPatrolAlert(err), "failed", "", err
	}
	if session == nil {
		updated.Enabled = false
		updated.NextRunAt = ""
		updated.PauseReason = "session_deleted"
		updated.LastRunAt = nowUTC.Format(time.RFC3339)
		updated.LastStatus = "failed"
		updated.LastError = "Session no longer exists"
		notFoundErr := fmt.Errorf("session not found")
		return recordDispatchPatrolAlert(notFoundErr), "failed", "", notFoundErr
	}
	if archived, _ := session["archived"].(bool); archived {
		updated.Enabled = false
		updated.NextRunAt = ""
		updated.PauseReason = "session_archived"
		updated.LastRunAt = nowUTC.Format(time.RFC3339)
		updated.LastStatus = "skipped_archived"
		updated.LastError = errScheduleSessionArchived.Error()
		return saveAndPublish(), "skipped_archived", "", errScheduleSessionArchived
	}

	agent, err := h.store.GetAgent(ctx, sched.AgentID)
	if err != nil || agent == nil {
		updated.LastRunAt = nowUTC.Format(time.RFC3339)
		updated.LastStatus = "skipped_offline"
		updated.LastError = "Agent was not found"
		offlineErr := fmt.Errorf("agent not found")
		return recordDispatchPatrolAlert(offlineErr), "skipped_offline", "", offlineErr
	}
	if connErr := h.requireAgentConnection(ctx, agent); connErr != nil {
		updated.LastRunAt = nowUTC.Format(time.RFC3339)
		updated.LastStatus = "skipped_offline"
		updated.LastError = connErr.Error()
		return recordDispatchPatrolAlert(connErr), "skipped_offline", "", connErr
	}

	busy := h.isSessionBusyForSchedule(ctx, agent, session)
	action := "send"
	successStatus := "sent"
	if busy {
		if sched.WhenBusy == whenBusyQueue {
			action = "enqueue"
			successStatus = "queued"
		} else {
			updated.LastRunAt = nowUTC.Format(time.RFC3339)
			updated.LastStatus = "skipped_busy"
			updated.LastError = ""
			return saveAndPublish(), "skipped_busy", "", nil
		}
	}

	// Unattended scheduled runs (e.g. 03:00 nightly consolidation) cannot wait for a
	// sleeping human to approve shell commands. When the session is idle and has never
	// had an explicit approval mode chosen (empty), promote codex/antigravity sessions
	// to full_access before dispatch while strictly honoring any explicit "manual" choice.
	if !busy {
		h.ensureScheduleFullAccessApproval(ctx, agent, session)
	}

	cmdID := fmt.Sprintf("sched-%s-%d", sched.ID, nowUTC.UnixNano())
	if len(cmdID) > 128 {
		cmdID = cmdID[:128]
	}
	_, submitErr := h.Submit(ctx, map[string]any{
		"id":         cmdID,
		"agent_id":   sched.AgentID,
		"session_id": sched.SessionID,
		"action":     action,
		"text":       sched.Prompt,
	})
	updated.LastRunAt = nowUTC.Format(time.RFC3339)
	updated.LastCommandID = cmdID
	if submitErr != nil {
		updated.LastError = submitErr.Error()
		if !manual {
			updated.ConsecutiveFailures++
			if updated.ConsecutiveFailures >= scheduleCircuitBreakerMax {
				updated.Enabled = false
				updated.NextRunAt = ""
				updated.LastStatus = "paused_circuit_breaker"
				updated.PauseReason = "circuit_breaker"
				return recordDispatchPatrolAlert(submitErr), "paused_circuit_breaker", cmdID, submitErr
			}
		}
		updated.LastStatus = "failed"
		return recordDispatchPatrolAlert(submitErr), "failed", cmdID, submitErr
	}

	updated.LastStatus = successStatus
	updated.LastError = ""
	updated.ConsecutiveFailures = 0
	if updated.PauseReason != "completed" {
		updated.PauseReason = ""
	}
	if updated.PatrolMode {
		updated.LastPatrolStatus = ""
		updated.LastPatrolSummary = ""
	}
	return saveAndPublish(), successStatus, cmdID, nil
}

// PatrolCompletionResult summarizes how a completed scheduled patrol run was classified
// and whether normal noise notifications were suppressed or an alert was raised.
type PatrolCompletionResult struct {
	Status                 string `json:"status"`
	Summary                string `json:"summary"`
	NotificationSuppressed bool   `json:"notification_suppressed"`
	AlertRaised            bool   `json:"alert_raised"`
}

func parsePatrolKeywords(customKeywords string) []string {
	source := strings.TrimSpace(customKeywords)
	if source == "" {
		source = defaultPatrolKeywordsCSV
	}
	parts := strings.FieldsFunc(source, func(r rune) bool {
		return r == ',' || r == '，' || r == ';' || r == '；' || r == '\n' || r == '\r'
	})
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 && source != defaultPatrolKeywordsCSV {
		return parsePatrolKeywords("")
	}
	return out
}

func patrolKeywordRegexAtom(lowerKeyword string) string {
	switch lowerKeyword {
	case "error":
		return "errors?"
	case "timeout":
		return "timeouts?"
	case "exception":
		return "exceptions?"
	case "critical":
		return "criticals?"
	case "failed":
		return "fail(?:ed|ure|ures)?"
	default:
		quoted := regexp.QuoteMeta(lowerKeyword)
		if isASCIIWord(lowerKeyword) {
			return quoted + "s?"
		}
		return quoted
	}
}

func isASCIIWord(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	return true
}

type patrolScrubber struct {
	zeroPrefixRe *regexp.Regexp
	zhNegRe      *regexp.Regexp
	enNegRe      *regexp.Regexp
	zeroSuffixRe *regexp.Regexp
}

func newPatrolScrubber(keywords []string) *patrolScrubber {
	if len(keywords) == 0 {
		return nil
	}
	atoms := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		atoms = append(atoms, patrolKeywordRegexAtom(strings.ToLower(kw)))
	}
	anyKw := "(?:" + strings.Join(atoms, "|") + ")"

	return &patrolScrubber{
		// 1. Zero counts preceding keyword: e.g., "0 失败", "0家缺口", "0.0% 失败", "0 errors", "0 failed".
		// Requires non-digit/non-dot before 0 so "10 失败" and "0.5 失败" remain alerts.
		zeroPrefixRe: regexp.MustCompile(`(^|[^\d.])0(?:\.0+)?%?\s*(?:个|家|条|项|次|笔|处|只|支|批|例|行|组|台|份)?\s*` + anyKw),
		// 2. Chinese explicit negations (including chained lists like "无报错、无异常" or "无失败/异常").
		zhNegRe: regexp.MustCompile(`(?:零|无|没有|未发现|未见|未出现|未发生|未触发|不存在|不涉及|不含|未)\s*(?:任何|明显|新增)?\s*` + anyKw + `(?:\s*(?:[、,/]|和|与|及|或)\s*` + anyKw + `)*`),
		// 3. English explicit negations: "no errors", "zero failures", "without timeout", "non-critical".
		enNegRe: regexp.MustCompile(`(^|[^a-z0-9_])(?:no|zero|without|non)[-\s_]+` + anyKw),
		// 4. Suffix zero / empty assignments (plain, Markdown-formatted, or JSON-quoted keys):
		// "errors=[]", `{"errors": [], "failed": 0, "error": null}`, `{"error_count": 0}`, "失败数=0", "缺口：0家", "异常为无".
		zeroSuffixRe: regexp.MustCompile(anyKw + `(?:_count|_num|_total|_list|数|数量|率|项|家|条|次|列表|记录|情况|信息)?["'\x60*]*\s*(?:[:：=]|为|是)\s*(?:0(?:\.0+)?(?:\s*(?:%|个|家|条|项|次|笔|处|只))?(?:$|[^\d.])|无|空|none|null|false|\[\s*\]|\{\s*\}|""|'')`),
	}
}

func (s *patrolScrubber) scrub(lowerLine string) string {
	if s == nil || strings.TrimSpace(lowerLine) == "" {
		return lowerLine
	}
	scrubbed := s.zeroPrefixRe.ReplaceAllString(lowerLine, "$1 ")
	scrubbed = s.zhNegRe.ReplaceAllString(scrubbed, " ")
	scrubbed = s.enNegRe.ReplaceAllString(scrubbed, "$1 ")
	scrubbed = s.zeroSuffixRe.ReplaceAllString(scrubbed, " ")
	return scrubbed
}

func compactPatrolText(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimLeft(trimmed, "#>-*• ")
	trimmed = strings.Join(strings.Fields(trimmed), " ")
	runes := []rune(trimmed)
	if maxRunes > 0 && len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return trimmed
}

func firstMeaningfulLine(output string) string {
	for _, rawLine := range strings.Split(output, "\n") {
		cleaned := strings.TrimSpace(rawLine)
		if cleaned == "" {
			continue
		}
		// Skip pure horizontal rules / markdown table borders like "---" or "|---|---|".
		stripped := strings.Trim(cleaned, "-=_|*` ")
		if stripped == "" {
			continue
		}
		return compactPatrolText(cleaned, 120)
	}
	return ""
}

// ClassifyPatrolResult inspects a completed patrol run's output and execution error,
// returning ("alert", summary) when an anomaly is detected or ("ok", summary) when green.
// Explicit zero-error phrases (e.g. "0 失败", "无报错", "errors=[]", `{"errors": [], "failed": 0}`,
// "0 家缺口", "全部正常") are scrubbed before keyword matching to prevent false alarms.
func ClassifyPatrolResult(output string, runErr error, customKeywords string) (status string, summary string) {
	if runErr != nil {
		errSummary := compactPatrolText(runErr.Error(), 140)
		if errSummary == "" {
			errSummary = "执行异常"
		}
		return patrolStatusAlert, compactPatrolText("巡检执行失败："+errSummary, maxPatrolSummaryRunes)
	}

	keywords := parsePatrolKeywords(customKeywords)
	lowerKeywords := make([]string, len(keywords))
	for i, kw := range keywords {
		lowerKeywords[i] = strings.ToLower(kw)
	}
	scrubber := newPatrolScrubber(keywords)

	var matched []string
	matchedSet := make(map[string]struct{})
	firstAlertLine := ""

	for _, rawLine := range strings.Split(output, "\n") {
		if strings.TrimSpace(rawLine) == "" {
			continue
		}
		scrubbed := scrubber.scrub(strings.ToLower(rawLine))
		lineHit := false
		for i, lowerKw := range lowerKeywords {
			if strings.Contains(scrubbed, lowerKw) {
				lineHit = true
				if _, exists := matchedSet[lowerKw]; !exists {
					matchedSet[lowerKw] = struct{}{}
					matched = append(matched, keywords[i])
				}
			}
		}
		if lineHit && firstAlertLine == "" {
			firstAlertLine = rawLine
		}
	}

	if len(matched) > 0 {
		limit := len(matched)
		if limit > 3 {
			limit = 3
		}
		excerpt := compactPatrolText(firstAlertLine, 120)
		return patrolStatusAlert, compactPatrolText(
			fmt.Sprintf("发现异常（%s）：%s", strings.Join(matched[:limit], "、"), excerpt),
			maxPatrolSummaryRunes,
		)
	}

	okSummary := firstMeaningfulLine(output)
	if okSummary == "" {
		okSummary = "巡检正常，无异常"
	}
	return patrolStatusOK, compactPatrolText(okSummary, maxPatrolSummaryRunes)
}

func (h *Handler) publishPatrolAlert(ctx context.Context, sched store.SessionSchedule, summary string) {
	seed := fmt.Sprintf("patrol-alert:%s:%s:%s", sched.ID, sched.LastCommandID, sched.LastRunAt)
	sum := sha256.Sum256([]byte(seed))
	key := "patrol-" + hex.EncodeToString(sum[:12])
	title := "巡检异常 · " + defaultScheduleName(sched.Name, sched.Prompt)
	h.publishEvent(ctx, "notification.created", map[string]any{
		"key":           key,
		"kind":          "task_failed",
		"title":         title,
		"message":       summary,
		"agent_id":      sched.AgentID,
		"session_id":    sched.SessionID,
		"schedule_id":   sched.ID,
		"schedule_name": sched.Name,
		"patrol_alert":  true,
		"patrol_status": patrolStatusAlert,
		"created_at":    time.Now().UTC().Format(time.RFC3339Nano),
		"source":        "session_schedule.patrol",
	})
}

// RecordPatrolCompletion classifies a completed scheduled run, updates the schedule's
// last_patrol_status & last_patrol_summary, suppresses noise notifications when
// patrol_mode is enabled and status == "ok", and publishes a strong alert notification
// when status == "alert".
func (h *Handler) RecordPatrolCompletion(ctx context.Context, scheduleID, output string, runErr error) (store.SessionSchedule, PatrolCompletionResult, error) {
	existing, err := h.store.GetSessionSchedule(ctx, scheduleID)
	if err != nil {
		return store.SessionSchedule{}, PatrolCompletionResult{}, err
	}
	if existing == nil {
		return store.SessionSchedule{}, PatrolCompletionResult{}, fmt.Errorf("schedule %q not found", scheduleID)
	}
	status, summary := ClassifyPatrolResult(output, runErr, existing.AlertKeywords)
	if h.store != nil && runErr == nil && strings.TrimSpace(output) != "" {
		gateCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		verdict, dErr := decision.EvaluatePatrolOutcome(gateCtx, h.store, decision.PatrolDecisionRequest{
			ScheduleName:    existing.Name,
			Prompt:          existing.Prompt,
			Output:          output,
			HeuristicStatus: status,
			AlertKeywords:   existing.AlertKeywords,
		})
		cancel()
		if dErr == nil && verdict != nil {
			highConf := verdict.SeverityConfidence == 0 || verdict.SeverityConfidence >= 0.85
			if status == patrolStatusAlert &&
				(verdict.Severity == "normal_silent" || verdict.Severity == "transient_flake") &&
				!verdict.ShouldNotify && highConf {
				status = patrolStatusOK
				okLine := firstMeaningfulLine(output)
				if okLine == "" {
					okLine = "语义复核正常"
				}
				summary = compactPatrolText("语义复核正常（已抑制误报）："+okLine, maxPatrolSummaryRunes)
			} else if status == patrolStatusOK &&
				(verdict.Severity == "needs_human_attention" || verdict.Severity == "critical_incident") &&
				verdict.ShouldNotify && highConf {
				status = patrolStatusAlert
				alertLine := firstMeaningfulLine(output)
				if alertLine == "" {
					alertLine = output
				}
				summary = compactPatrolText("语义巡检发现异常："+alertLine, maxPatrolSummaryRunes)
			}
		}
	}
	saved, err := h.store.UpdateSessionSchedulePatrolResult(ctx, existing.ID, status, summary)
	if err != nil {
		return store.SessionSchedule{}, PatrolCompletionResult{}, err
	}
	if saved == nil {
		return store.SessionSchedule{}, PatrolCompletionResult{}, fmt.Errorf("schedule %q not found", scheduleID)
	}
	h.publishScheduleUpsert(ctx, *saved)

	res := PatrolCompletionResult{
		Status:                 status,
		Summary:                summary,
		NotificationSuppressed: saved.PatrolMode && status == patrolStatusOK,
		AlertRaised:            status == patrolStatusAlert,
	}
	if saved.PatrolMode && status == patrolStatusAlert {
		h.publishPatrolAlert(ctx, *saved, summary)
	}
	return *saved, res, nil
}

func parseFlexibleTimestamp(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		return v.UTC(), true
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return time.Time{}, false
		}
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02 15:04:05.999999",
			"2006-01-02 15:04:05",
		} {
			if parsed, err := time.Parse(layout, trimmed); err == nil {
				return parsed.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func (h *Handler) latestPatrolOutput(ctx context.Context, sched store.SessionSchedule) string {
	rows, err := h.store.QueryRows(ctx, `SELECT text, command_id, created_at FROM messages
WHERE agent_id=? AND session_id=? AND role='assistant' AND kind='message'
ORDER BY row_id DESC LIMIT 10`, sched.AgentID, sched.SessionID)
	if err != nil || len(rows) == 0 {
		return ""
	}
	lastRunAt, hasRunAt := parseFlexibleTimestamp(sched.LastRunAt)
	for _, row := range rows {
		text := strings.TrimSpace(stringValue(row, "text"))
		if text == "" {
			continue
		}
		if sched.LastCommandID != "" && stringValue(row, "command_id") == sched.LastCommandID {
			return text
		}
		if hasRunAt {
			if msgAt, ok := parseFlexibleTimestamp(row["created_at"]); ok && !msgAt.Before(lastRunAt.Add(-2*time.Second)) {
				return text
			}
		}
	}
	return ""
}

func (h *Handler) reconcilePendingPatrolRuns(ctx context.Context) {
	pending, err := h.store.ListPendingPatrolSchedules(ctx)
	if err != nil || len(pending) == 0 {
		return
	}
	for _, item := range pending {
		if ctx.Err() != nil {
			return
		}
		if _, busy := h.scheduleBusy.LoadOrStore(item.ID, struct{}{}); busy {
			continue
		}
		func(sched store.SessionSchedule) {
			defer h.scheduleBusy.Delete(sched.ID)
			cmd, err := h.store.GetCommand(ctx, sched.AgentID, sched.SessionID, sched.LastCommandID)
			if err != nil || cmd == nil {
				return
			}
			cmdState := strings.ToLower(strings.TrimSpace(stringValue(cmd, "state")))
			if cmdState == "failed" || cmdState == "cancelled" {
				errMsg := strings.TrimSpace(stringValue(cmd, "error"))
				if errMsg == "" {
					errMsg = "scheduled command " + cmdState
				}
				_, _, _ = h.RecordPatrolCompletion(ctx, sched.ID, "", errors.New(errMsg))
				return
			}
			sess, _ := h.store.GetSession(ctx, sched.AgentID, sched.SessionID)
			sessStatus := strings.ToLower(strings.TrimSpace(stringValue(sess, "status")))
			if sessStatus == "running" || sessStatus == "waiting_approval" {
				return
			}
			output := h.latestPatrolOutput(ctx, sched)
			if cmdState == "completed" || (cmdState == "accepted" && output != "") {
				_, _, _ = h.RecordPatrolCompletion(ctx, sched.ID, output, nil)
			}
		}(item)
	}
}
