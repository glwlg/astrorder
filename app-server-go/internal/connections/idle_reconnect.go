package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
)

const (
	idleReconnectPath    = "/api/v1/connections/idle-reconnect"
	idleReconnectRunPath = "/api/v1/connections/idle-reconnect/run"

	prefIdleReconnectPolicy = "connections:idle_reconnect_policy"
	prefIdleReconnectState  = "connections:idle_reconnect_state"

	defaultIdleReconnectStart = "03:00"
	defaultIdleReconnectEnd   = "06:00"
	defaultIdleReconnectMin   = 10
	minIdleReconnectMinutes   = 1
	maxIdleReconnectMinutes   = 120
	defaultIdleReconnectTick  = 60 * time.Second
)

// IdleReconnectSettings configures daily off-peak reconnection of all connected
// Agents when no tasks, commands, or approvals are active.
type IdleReconnectSettings struct {
	Enabled     bool   `json:"enabled"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	MinIdleMin  int    `json:"min_idle_min"`
}

// IdleReconnectTargetResult records the per-Agent outcome of one maintenance sweep.
type IdleReconnectTargetResult struct {
	ConnectionID string `json:"connection_id"`
	Kind         string `json:"kind"`
	Status       string `json:"status"` // reconnected | skipped_busy | failed
	Detail       string `json:"detail,omitempty"`
}

// IdleReconnectRunSummary summarizes one scheduled or manual idle-reconnect sweep.
type IdleReconnectRunSummary struct {
	Trigger     string                      `json:"trigger"` // scheduled | manual
	StartedAt   string                      `json:"started_at"`
	FinishedAt  string                      `json:"finished_at"`
	Status      string                      `json:"status"` // completed | partial | skipped_busy | skipped_empty | failed
	Message     string                      `json:"message"`
	Reconnected int                         `json:"reconnected"`
	SkippedBusy int                         `json:"skipped_busy"`
	Failed      int                         `json:"failed"`
	Results     []IdleReconnectTargetResult `json:"results,omitempty"`
}

type idleReconnectPersistedState struct {
	LastRunDate string                   `json:"last_run_date,omitempty"`
	LastRun     *IdleReconnectRunSummary `json:"last_run,omitempty"`
}

// IdleReconnectStatusResponse is returned by GET/PUT /api/v1/connections/idle-reconnect
// and POST /api/v1/connections/idle-reconnect/run.
type IdleReconnectStatusResponse struct {
	Settings     IdleReconnectSettings    `json:"settings"`
	Running      bool                     `json:"running"`
	LastRunDate  string                   `json:"last_run_date,omitempty"`
	LastRun      *IdleReconnectRunSummary `json:"last_run,omitempty"`
	NextWindowAt string                   `json:"next_window_at,omitempty"`
	BusyReason   string                   `json:"busy_reason,omitempty"`
}

type idleReconnectManager struct {
	mu        sync.Mutex
	running   bool
	idleSince time.Time
	nowFn     func() time.Time
	location  *time.Location
	tick      time.Duration
}

func defaultIdleReconnectSettings() IdleReconnectSettings {
	return IdleReconnectSettings{
		Enabled:     true,
		WindowStart: defaultIdleReconnectStart,
		WindowEnd:   defaultIdleReconnectEnd,
		MinIdleMin:  defaultIdleReconnectMin,
	}
}

func matchesIdleReconnect(path string) bool {
	return path == idleReconnectPath || path == idleReconnectRunPath
}

func parseClockMinutes(value string) (int, string, error) {
	trimmed := strings.TrimSpace(value)
	parts := strings.Split(trimmed, ":")
	if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 {
		return 0, "", fmt.Errorf("时间格式须为 HH:MM（例如 03:00）")
	}
	hour, err1 := strconv.Atoi(parts[0])
	minute, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, "", fmt.Errorf("时间范围无效（小时 00–23，分钟 00–59）")
	}
	return hour*60 + minute, fmt.Sprintf("%02d:%02d", hour, minute), nil
}

func validateIdleReconnectSettings(raw IdleReconnectSettings) (IdleReconnectSettings, error) {
	startMin, startNorm, err := parseClockMinutes(raw.WindowStart)
	if err != nil {
		return IdleReconnectSettings{}, fmt.Errorf("开始时间无效：%w", err)
	}
	endMin, endNorm, err := parseClockMinutes(raw.WindowEnd)
	if err != nil {
		return IdleReconnectSettings{}, fmt.Errorf("结束时间无效：%w", err)
	}
	if startMin == endMin {
		return IdleReconnectSettings{}, errors.New("维护窗口的开始时间与结束时间不能相同")
	}
	minIdle := raw.MinIdleMin
	if minIdle < minIdleReconnectMinutes || minIdle > maxIdleReconnectMinutes {
		return IdleReconnectSettings{}, fmt.Errorf("空闲等待时长需在 %d 到 %d 分钟之间", minIdleReconnectMinutes, maxIdleReconnectMinutes)
	}
	return IdleReconnectSettings{
		Enabled:     raw.Enabled,
		WindowStart: startNorm,
		WindowEnd:   endNorm,
		MinIdleMin:  minIdle,
	}, nil
}

// idleReconnectWindowState reports whether localNow lies inside [start, end)
// (supporting both same-day windows like 03:00-06:00 and overnight windows like
// 23:00-05:00) and returns the canonical YYYY-MM-DD key identifying that window.
func idleReconnectWindowState(localNow time.Time, startStr, endStr string) (inWindow bool, windowKey string, nextStart time.Time) {
	startMin, _, err1 := parseClockMinutes(startStr)
	endMin, _, err2 := parseClockMinutes(endStr)
	if err1 != nil || err2 != nil || startMin == endMin {
		return false, "", time.Time{}
	}
	loc := localNow.Location()
	y, m, d := localNow.Date()
	dayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	nowMin := localNow.Hour()*60 + localNow.Minute()

	todayWindowStart := dayStart.Add(time.Duration(startMin) * time.Minute)
	if startMin < endMin {
		// Same-day window, e.g. 03:00 - 06:00
		if nowMin >= startMin && nowMin < endMin {
			return true, dayStart.Format("2006-01-02"), todayWindowStart.AddDate(0, 0, 1)
		}
		if nowMin < startMin {
			return false, "", todayWindowStart
		}
		return false, "", todayWindowStart.AddDate(0, 0, 1)
	}

	// Overnight window, e.g. 23:00 - 05:00
	if nowMin >= startMin {
		return true, dayStart.Format("2006-01-02"), todayWindowStart.AddDate(0, 0, 1)
	}
	if nowMin < endMin {
		prevDay := dayStart.AddDate(0, 0, -1)
		return true, prevDay.Format("2006-01-02"), todayWindowStart
	}
	return false, "", todayWindowStart
}

func (h *Handler) maintNow() time.Time {
	nowFn := h.idleReconnect.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	loc := h.idleReconnect.location
	if loc == nil {
		loc = time.Local
	}
	return nowFn().In(loc)
}

func (h *Handler) readIdleReconnectSettings(ctx context.Context) IdleReconnectSettings {
	def := defaultIdleReconnectSettings()
	if h.store == nil {
		return def
	}
	pref, err := h.store.GetPreference(ctx, prefIdleReconnectPolicy)
	if err != nil || !pref.Exists || pref.Value == nil {
		return def
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return def
	}
	var parsed IdleReconnectSettings
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return def
	}
	validated, err := validateIdleReconnectSettings(parsed)
	if err != nil {
		return def
	}
	return validated
}

func (h *Handler) saveIdleReconnectSettings(ctx context.Context, settings IdleReconnectSettings) error {
	if h.store == nil {
		return errors.New("store unavailable")
	}
	return h.store.SetPreference(ctx, prefIdleReconnectPolicy, settings, true)
}

func (h *Handler) readIdleReconnectState(ctx context.Context) idleReconnectPersistedState {
	if h.store == nil {
		return idleReconnectPersistedState{}
	}
	pref, err := h.store.GetPreference(ctx, prefIdleReconnectState)
	if err != nil || !pref.Exists || pref.Value == nil {
		return idleReconnectPersistedState{}
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return idleReconnectPersistedState{}
	}
	var state idleReconnectPersistedState
	if err := json.Unmarshal(raw, &state); err != nil {
		return idleReconnectPersistedState{}
	}
	return state
}

func (h *Handler) saveIdleReconnectState(ctx context.Context, state idleReconnectPersistedState) {
	if h.store == nil {
		return
	}
	_ = h.store.SetPreference(ctx, prefIdleReconnectState, state, true)
}

func (h *Handler) hasRunningUpgradeJobs() bool {
	h.upgradeMu.Lock()
	defer h.upgradeMu.Unlock()
	for _, job := range h.upgradeJobs {
		if job != nil && (job.Status == "running" || job.Status == "queued") {
			return true
		}
	}
	return false
}

// checkGlobalIdleForReconnect verifies via daemon live status and store tables
// that no sessions, commands, tasks, approvals, or upgrades are currently active.
// Returns (snapshot, busyReason, error). When busyReason != "", reconnection must be deferred.
func (h *Handler) checkGlobalIdleForReconnect(ctx context.Context) (*sessiondv1.GetStatusResponse, string, error) {
	if h.client == nil || h.store == nil {
		return nil, "小内核或本地存储尚未就绪", nil
	}
	if h.hasRunningUpgradeJobs() {
		return nil, "正在执行 Agent 升级任务", nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	snapshot, err := h.client.Daemon.GetStatus(probeCtx, &sessiondv1.GetStatusRequest{})
	cancel()
	if err != nil {
		return nil, "", fmt.Errorf("读取小内核运行态失败: %w", err)
	}
	if snapshot == nil || snapshot.GetDaemonId() != h.client.DaemonID() || snapshot.StorageError != nil {
		return nil, "小内核状态暂未确认", nil
	}
	for _, s := range snapshot.Sessions {
		if s == nil || s.Session == nil {
			continue
		}
		sid := s.Session.GetSessionId()
		if strings.HasPrefix(sid, "probe-") {
			continue
		}
		if s.Status != sessiondv1.SessionStatus_SESSION_STATUS_IDLE {
			return snapshot, "存在正在运行或等待审批的活跃会话", nil
		}
	}
	if cmds, err := h.store.ActiveCommands(ctx); err != nil {
		return snapshot, "", fmt.Errorf("检查活跃指令失败: %w", err)
	} else if len(cmds) > 0 {
		return snapshot, fmt.Sprintf("存在 %d 条排队或执行中的指令", len(cmds)), nil
	}
	if tasks, err := h.store.ActiveTasks(ctx); err != nil {
		return snapshot, "", fmt.Errorf("检查活跃任务失败: %w", err)
	} else if len(tasks) > 0 {
		return snapshot, fmt.Sprintf("存在 %d 个运行中的子任务或后台任务", len(tasks)), nil
	}
	if approvals, err := h.store.PendingApprovals(ctx); err != nil {
		return snapshot, "", fmt.Errorf("检查待审批请求失败: %w", err)
	} else if len(approvals) > 0 {
		return snapshot, fmt.Sprintf("存在 %d 条待处理的审批请求", len(approvals)), nil
	}
	agents, err := h.store.ListCurrentAgents(ctx)
	if err != nil {
		return snapshot, "", fmt.Errorf("检查 Agent 状态失败: %w", err)
	}
	readyAgents := make(map[string]bool, len(agents))
	for _, a := range agents {
		if id, _ := a["id"].(string); id != "" && a["status"] == "ready" {
			readyAgents[id] = true
		}
	}
	if rows, err := h.store.ListSessions(ctx, ""); err != nil {
		return snapshot, "", fmt.Errorf("检查会话状态失败: %w", err)
	} else {
		for _, row := range rows {
			st, _ := row["status"].(string)
			if st != "running" && st != "waiting_approval" {
				continue
			}
			aid, _ := row["agent_id"].(string)
			liveFlag, _ := row["live"].(bool)
			if liveFlag || readyAgents[aid] {
				return snapshot, "存在状态为运行中或等待审批的会话", nil
			}
		}
	}
	return snapshot, "", nil
}

type connectedAgentTarget struct {
	connectionID string
	kind         string
}

func (h *Handler) listConnectedAgentTargets(ctx context.Context, snapshot *sessiondv1.GetStatusResponse) ([]connectedAgentTarget, error) {
	if snapshot == nil || h.store == nil {
		return nil, nil
	}
	rows, err := h.store.ListSSHConnections(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 SSH 连接失败: %w", err)
	}
	type nodeEntry struct {
		id  string
		row map[string]any
	}
	nodes := []nodeEntry{{id: "local"}}
	for _, row := range rows {
		if id, _ := row["id"].(string); id != "" {
			nodes = append(nodes, nodeEntry{id: id, row: row})
		}
	}
	enabledPlugins := h.store.ReadEnabledAgentKinds(ctx)
	targets := make([]connectedAgentTarget, 0, len(nodes)*len(environmentKinds))
	for _, node := range nodes {
		var connPtr *string
		expectedConn := ""
		if node.id != "local" {
			idCopy := node.id
			connPtr = &idCopy
			expectedConn = node.id
		}
		for _, kind := range environmentKinds {
			if enabled, ok := enabledPlugins[kind]; ok && !enabled {
				continue
			}
			choiceEnabled, present, err := h.store.GetAgentConnectionChoice(ctx, node.id+":"+kind)
			if err != nil {
				return nil, err
			}
			if present && !choiceEnabled {
				continue
			}
			runtimeKind := runtimeTarget(kind, connPtr, node.row).GetRuntime()
			probeID := "probe-" + kind + "-" + node.id
			owned := false
			for _, session := range snapshot.Sessions {
				if session.GetSession().GetSessionId() == probeID &&
					session.GetSession().GetConnectionId() == expectedConn &&
					session.GetRuntime() == runtimeKind &&
					session.GetRuntimeOwned() {
					owned = true
					break
				}
			}
			if owned {
				targets = append(targets, connectedAgentTarget{connectionID: node.id, kind: kind})
			}
		}
	}
	return targets, nil
}

// runIdleReconnect executes one safe idle-reconnect sweep across all currently
// connected Agents. It never forces a disconnect of an active session.
func (h *Handler) runIdleReconnect(ctx context.Context, trigger, windowKey string) IdleReconnectRunSummary {
	h.idleReconnect.mu.Lock()
	if h.idleReconnect.running {
		h.idleReconnect.mu.Unlock()
		nowStr := h.maintNow().UTC().Format(time.RFC3339)
		return IdleReconnectRunSummary{
			Trigger:    trigger,
			StartedAt:  nowStr,
			FinishedAt: nowStr,
			Status:     "skipped_busy",
			Message:    "已有重连维护正在进行中，已跳过重复执行",
		}
	}
	h.idleReconnect.running = true
	h.idleReconnect.mu.Unlock()
	defer func() {
		h.idleReconnect.mu.Lock()
		h.idleReconnect.running = false
		h.idleReconnect.mu.Unlock()
	}()

	started := h.maintNow().UTC()
	summary := IdleReconnectRunSummary{
		Trigger:   trigger,
		StartedAt: started.Format(time.RFC3339),
	}

	snapshot, busyReason, err := h.checkGlobalIdleForReconnect(ctx)
	if err != nil {
		summary.FinishedAt = h.maintNow().UTC().Format(time.RFC3339)
		summary.Status = "failed"
		summary.Message = err.Error()
		h.recordIdleReconnectOutcome(ctx, summary, "")
		return summary
	}
	if busyReason != "" {
		summary.FinishedAt = h.maintNow().UTC().Format(time.RFC3339)
		summary.Status = "skipped_busy"
		summary.Message = "当前不可重连：" + busyReason
		// Do not mark windowKey completed so scheduled mode can retry later in the same window.
		h.recordIdleReconnectOutcome(ctx, summary, "")
		return summary
	}

	targets, err := h.listConnectedAgentTargets(ctx, snapshot)
	if err != nil {
		summary.FinishedAt = h.maintNow().UTC().Format(time.RFC3339)
		summary.Status = "failed"
		summary.Message = err.Error()
		h.recordIdleReconnectOutcome(ctx, summary, "")
		return summary
	}
	if len(targets) == 0 {
		summary.FinishedAt = h.maintNow().UTC().Format(time.RFC3339)
		summary.Status = "skipped_empty"
		summary.Message = "当前没有已接入的 Agent，无需重连"
		h.recordIdleReconnectOutcome(ctx, summary, windowKey)
		return summary
	}

	results := make([]IdleReconnectTargetResult, 0, len(targets))
	abortedForNewWork := false
	for idx, target := range targets {
		if ctx.Err() != nil {
			break
		}
		if idx > 0 {
			// Re-verify global idle before moving on to the next Agent so any
			// freshly started user/scheduled task aborts the remainder immediately.
			if _, midBusy, midErr := h.checkGlobalIdleForReconnect(ctx); midErr == nil && midBusy != "" {
				abortedForNewWork = true
				results = append(results, IdleReconnectTargetResult{
					ConnectionID: target.connectionID,
					Kind:         target.kind,
					Status:       "skipped_busy",
					Detail:       midBusy,
				})
				summary.SkippedBusy++
				continue
			}
		}

		targetCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		h.restoreMu.Lock()
		actionErr := h.changeEnvironmentAgent(targetCtx, target.connectionID, target.kind, "restart", false)
		h.restoreMu.Unlock()
		cancel()

		if actionErr == nil {
			if target.kind == "antigravity" {
				h.agyReadCache.invalidate(target.connectionID)
			} else if target.kind == "codex" || target.kind == "grok" {
				h.platformReadCache.invalidate(target.kind, target.connectionID)
			}
			summary.Reconnected++
			results = append(results, IdleReconnectTargetResult{
				ConnectionID: target.connectionID,
				Kind:         target.kind,
				Status:       "reconnected",
			})
			continue
		}
		if actionErr.code == "disconnect_refused" {
			summary.SkippedBusy++
			results = append(results, IdleReconnectTargetResult{
				ConnectionID: target.connectionID,
				Kind:         target.kind,
				Status:       "skipped_busy",
				Detail:       actionErr.detail,
			})
			continue
		}
		summary.Failed++
		results = append(results, IdleReconnectTargetResult{
			ConnectionID: target.connectionID,
			Kind:         target.kind,
			Status:       "failed",
			Detail:       actionErr.detail,
		})
	}

	summary.Results = results
	summary.FinishedAt = h.maintNow().UTC().Format(time.RFC3339)

	completedWindowKey := windowKey
	switch {
	case summary.Reconnected > 0 && summary.Failed == 0 && summary.SkippedBusy == 0:
		summary.Status = "completed"
		summary.Message = fmt.Sprintf("已安全重连 %d 个 Agent", summary.Reconnected)
	case summary.Reconnected == 0 && summary.Failed == 0 && summary.SkippedBusy > 0:
		summary.Status = "skipped_busy"
		summary.Message = fmt.Sprintf("检测到活跃会话，已跳过 %d 个 Agent", summary.SkippedBusy)
		completedWindowKey = ""
	case summary.Reconnected > 0:
		summary.Status = "partial"
		summary.Message = fmt.Sprintf("已重连 %d 个 Agent，跳过 %d 个，失败 %d 个", summary.Reconnected, summary.SkippedBusy, summary.Failed)
		if abortedForNewWork {
			completedWindowKey = ""
		}
	default:
		summary.Status = "failed"
		summary.Message = fmt.Sprintf("重连失败 %d 个 Agent", summary.Failed)
	}

	h.recordIdleReconnectOutcome(ctx, summary, completedWindowKey)
	slog.Info("idle agent reconnect finished",
		"trigger", trigger,
		"status", summary.Status,
		"reconnected", summary.Reconnected,
		"skipped_busy", summary.SkippedBusy,
		"failed", summary.Failed,
	)
	return summary
}

func (h *Handler) recordIdleReconnectOutcome(ctx context.Context, summary IdleReconnectRunSummary, completedWindowKey string) {
	prev := h.readIdleReconnectState(ctx)
	copySummary := summary
	next := idleReconnectPersistedState{
		LastRunDate: prev.LastRunDate,
		LastRun:     &copySummary,
	}
	if completedWindowKey != "" {
		next.LastRunDate = completedWindowKey
	}
	h.saveIdleReconnectState(ctx, next)
}

// tickIdleReconnect evaluates one scheduler step. Exposed for deterministic tests.
func (h *Handler) tickIdleReconnect(ctx context.Context) {
	if ctx.Err() != nil || h.store == nil || h.client == nil {
		return
	}
	settings := h.readIdleReconnectSettings(ctx)
	if !settings.Enabled {
		h.idleReconnect.mu.Lock()
		h.idleReconnect.idleSince = time.Time{}
		h.idleReconnect.mu.Unlock()
		return
	}
	now := h.maintNow()
	inWindow, windowKey, _ := idleReconnectWindowState(now, settings.WindowStart, settings.WindowEnd)
	if !inWindow {
		h.idleReconnect.mu.Lock()
		h.idleReconnect.idleSince = time.Time{}
		h.idleReconnect.mu.Unlock()
		return
	}
	state := h.readIdleReconnectState(ctx)
	if state.LastRunDate == windowKey {
		return
	}

	_, busyReason, err := h.checkGlobalIdleForReconnect(ctx)
	if err != nil || busyReason != "" {
		h.idleReconnect.mu.Lock()
		h.idleReconnect.idleSince = time.Time{}
		h.idleReconnect.mu.Unlock()
		return
	}

	cooldown := time.Duration(settings.MinIdleMin) * time.Minute
	h.idleReconnect.mu.Lock()
	if h.idleReconnect.idleSince.IsZero() {
		h.idleReconnect.idleSince = now
		h.idleReconnect.mu.Unlock()
		return
	}
	elapsed := now.Sub(h.idleReconnect.idleSince)
	if elapsed < cooldown {
		h.idleReconnect.mu.Unlock()
		return
	}
	h.idleReconnect.idleSince = time.Time{}
	h.idleReconnect.mu.Unlock()

	h.runIdleReconnect(ctx, "scheduled", windowKey)
}

func (h *Handler) runIdleReconnectLoop(ctx context.Context) {
	tick := h.idleReconnect.tick
	if tick <= 0 {
		tick = defaultIdleReconnectTick
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.tickIdleReconnect(ctx)
		}
	}
}

func (h *Handler) buildIdleReconnectStatus(ctx context.Context) IdleReconnectStatusResponse {
	settings := h.readIdleReconnectSettings(ctx)
	state := h.readIdleReconnectState(ctx)
	now := h.maintNow()
	inWindow, windowKey, nextStart := idleReconnectWindowState(now, settings.WindowStart, settings.WindowEnd)

	h.idleReconnect.mu.Lock()
	running := h.idleReconnect.running
	h.idleReconnect.mu.Unlock()

	resp := IdleReconnectStatusResponse{
		Settings:    settings,
		Running:     running,
		LastRunDate: state.LastRunDate,
		LastRun:     state.LastRun,
	}
	if settings.Enabled {
		if inWindow && state.LastRunDate != windowKey {
			resp.NextWindowAt = now.Format(time.RFC3339)
		} else if !nextStart.IsZero() {
			resp.NextWindowAt = nextStart.Format(time.RFC3339)
		}
	}
	if _, busyReason, err := h.checkGlobalIdleForReconnect(ctx); err == nil && busyReason != "" {
		resp.BusyReason = busyReason
	}
	return resp
}

func (h *Handler) handleIdleReconnect(w http.ResponseWriter, r *http.Request, path string) {
	ctx := r.Context()
	switch {
	case path == idleReconnectPath && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, h.buildIdleReconnectStatus(ctx))
		return

	case path == idleReconnectPath && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		var body IdleReconnectSettings
		if !decodeAgyBody(w, r, 4096, &body) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_parameters", "定时重连设置参数无效")
			return
		}
		validated, err := validateIdleReconnectSettings(body)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_settings", err.Error())
			return
		}
		if err := h.saveIdleReconnectSettings(ctx, validated); err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "保存定时重连设置失败")
			return
		}
		h.idleReconnect.mu.Lock()
		h.idleReconnect.idleSince = time.Time{}
		h.idleReconnect.mu.Unlock()
		writeJSON(w, http.StatusOK, h.buildIdleReconnectStatus(ctx))
		return

	case path == idleReconnectRunPath && r.Method == http.MethodPost:
		summary := h.runIdleReconnect(ctx, "manual", "")
		statusResp := h.buildIdleReconnectStatus(ctx)
		statusResp.LastRun = &summary
		writeJSON(w, http.StatusOK, statusResp)
		return

	default:
		writeError(w, http.StatusMethodNotAllowed, "invalid_method", "请求方式无效")
		return
	}
}
