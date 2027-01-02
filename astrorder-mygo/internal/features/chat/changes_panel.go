package chat

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	changesTabSwarm     = "swarm"
	changesTabSchedules = "schedules"
	changesTabOutputs   = "outputs"
)

type changesHeaderStatus struct {
	ShowSwarm        bool
	IsHermes         bool
	SwarmTerm        string
	SwarmActive      bool
	WorkingSubagents int
	EnabledSchedules int
	TotalBadgeCount  int
	Tooltip          string
}

func isAntigravityAgent(ag api.Agent) bool {
	k := strings.ToLower(strings.TrimSpace(ag.Kind))
	return k == "antigravity" || k == "antigravity-ssh"
}

func isHermesAgent(ag api.Agent) bool {
	return strings.EqualFold(strings.TrimSpace(ag.Kind), "hermes")
}

func supportsSessionSwarm(ag api.Agent) bool {
	return isAntigravityAgent(ag) || isHermesAgent(ag)
}

func (v *View) currentChangesData(sessionKey string) (
	swarm api.SessionSwarmDetail,
	swarmLoading bool,
	swarmErr string,
	schedules []api.SessionSchedule,
	schedLoading bool,
	schedErr string,
) {
	v.changesMu.RLock()
	defer v.changesMu.RUnlock()
	swarm = v.swarmBySession[sessionKey]
	swarmLoading = v.swarmLoading[sessionKey]
	swarmErr = v.swarmErr[sessionKey]
	if list := v.schedulesBySession[sessionKey]; len(list) > 0 {
		schedules = append([]api.SessionSchedule(nil), list...)
	}
	schedLoading = v.schedulesLoading[sessionKey]
	schedErr = v.schedulesErr[sessionKey]
	return
}

func (v *View) changesHeaderStatus(snap viewSnapshot) changesHeaderStatus {
	swarm, _, _, schedules, _, _ := v.currentChangesData(snap.SessionKey)
	members := mergedSwarmMembers(swarm, snap.Session, snap.Tasks)

	working := 0
	for _, m := range members {
		if m.State == "working" {
			working++
		}
	}
	enabledScheds := 0
	for _, s := range schedules {
		if s.Enabled {
			enabledScheds++
		}
	}

	isHermes := isHermesAgent(snap.Agent)
	showSwarm := supportsSessionSwarm(snap.Agent) || swarm.Available || len(members) > 0
	term := "Swarm"
	if isHermes || swarm.Kind == "subagents" || (!swarm.Available && len(members) > 0) {
		term = "子代理"
	}
	swarmActive := working > 0 || (swarm.Available && swarm.Active)

	var tooltip string
	switch {
	case showSwarm && swarmActive:
		tooltip = term + "运行中 · 定时 · 产物"
	case showSwarm && enabledScheds > 0:
		tooltip = fmt.Sprintf("%s · %d 个定时运行中 · 产物", term, enabledScheds)
	case showSwarm:
		tooltip = term + " · 定时任务 · 产物"
	case enabledScheds > 0:
		tooltip = fmt.Sprintf("%d 个定时运行中 · 产物", enabledScheds)
	default:
		tooltip = "子代理 · 定时任务 · 产物"
	}

	return changesHeaderStatus{
		ShowSwarm:        showSwarm,
		IsHermes:         isHermes,
		SwarmTerm:        term,
		SwarmActive:      swarmActive,
		WorkingSubagents: working,
		EnabledSchedules: enabledScheds,
		TotalBadgeCount:  working + enabledScheds,
		Tooltip:          tooltip,
	}
}

func (v *View) toggleChangesPanel(snap viewSnapshot) {
	if v.changesPanelOpen {
		v.changesPanelOpen = false
		v.schedFormOpen = false
		v.schedConfirmDeleteID = ""
		v.changesRev.Bump()
		return
	}
	v.closeAllPopovers()
	v.changesPanelOpen = true
	v.ensureDefaultChangesTab(snap)
	v.refreshChangesPanelData(snap, true)
	v.changesRev.Bump()
}

func (v *View) ensureDefaultChangesTab(snap viewSnapshot) {
	if v.changesTabPickedFor == snap.SessionKey && v.changesTab != "" {
		return
	}
	swarm, _, _, schedules, _, _ := v.currentChangesData(snap.SessionKey)
	members := mergedSwarmMembers(swarm, snap.Session, snap.Tasks)
	switch {
	case swarm.Available || len(members) > 0:
		v.changesTab = changesTabSwarm
	case len(schedules) > 0:
		v.changesTab = changesTabSchedules
	case supportsSessionSwarm(snap.Agent):
		v.changesTab = changesTabSwarm
	default:
		v.changesTab = changesTabSchedules
	}
}

func (v *View) ensureChangesPanelData(snap viewSnapshot) {
	if v.client == nil || !snap.HasSession {
		return
	}
	key := snap.SessionKey
	v.changesMu.Lock()
	already := v.fetchedChanges[key]
	if !already {
		v.fetchedChanges[key] = true
	}
	v.changesMu.Unlock()
	// Fetch at most once automatically per session; opening the panel via toggleChangesPanel
	// explicitly triggers an on-demand refresh so we NEVER spam /swarm on every render frame.
	if !already {
		v.refreshChangesPanelData(snap, false)
	}
}

func (v *View) refreshChangesPanelData(snap viewSnapshot, force bool) {
	if v.client == nil || !snap.HasSession {
		return
	}
	key := snap.SessionKey
	sess := snap.Session
	ag := snap.Agent

	// Fetch Swarm / Subagents
	if supportsSessionSwarm(ag) || force {
		v.changesMu.Lock()
		inFlight := v.swarmLoading[key]
		if !inFlight {
			v.swarmLoading[key] = true
			if force {
				delete(v.swarmErr, key)
			}
		}
		v.changesMu.Unlock()

		if !inFlight {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				res, err := v.client.GetSessionSwarmDetail(ctx, sess.ID, sess.AgentID)
				v.changesMu.Lock()
				v.swarmLoading[key] = false
				if err != nil {
					v.swarmErr[key] = err.Error()
				} else {
					v.swarmBySession[key] = res
					delete(v.swarmErr, key)
				}
				v.changesMu.Unlock()
				v.changesRev.Notify()
			}()
		}
	}

	// Fetch Session Schedules
	if !sess.Archived {
		v.changesMu.Lock()
		inFlight := v.schedulesLoading[key]
		if !inFlight {
			v.schedulesLoading[key] = true
			if force {
				delete(v.schedulesErr, key)
			}
		}
		v.changesMu.Unlock()

		if !inFlight {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				items, err := v.client.ListSessionSchedules(ctx, sess.ID, sess.AgentID)
				v.changesMu.Lock()
				v.schedulesLoading[key] = false
				if err != nil {
					v.schedulesErr[key] = err.Error()
				} else {
					v.schedulesBySession[key] = items
					delete(v.schedulesErr, key)
				}
				v.changesMu.Unlock()
				v.changesRev.Notify()
			}()
		}
	}
}

// mergedSwarmMembers reconciles and sorts Swarm members (matching SessionSwarmView.tsx)
// and appends any live subagent tasks from Store.Tasks that aren't already in Swarm.
func mergedSwarmMembers(swarm api.SessionSwarmDetail, sess api.Session, tasks []api.Task) []api.SessionSwarmMember {
	nativeWorking := 0
	for _, m := range swarm.Members {
		if m.State == "working" {
			nativeWorking++
		}
	}
	currentRunning := (sess.Status == "running" || sess.Status == "waiting_approval") &&
		(sess.ControlState == "" || sess.ControlState == "owned")

	type indexedMember struct {
		m   api.SessionSwarmMember
		idx int
	}
	seenConv := make(map[string]bool, len(swarm.Members))
	reconciled := make([]indexedMember, 0, len(swarm.Members)+len(tasks))

	for i, m := range swarm.Members {
		if m.ConversationID != "" {
			seenConv[m.ConversationID] = true
		}
		isCurrent := m.ConversationID != "" &&
			(m.ConversationID == sess.ID || (sess.SourceSessionID != "" && m.ConversationID == sess.SourceSessionID))
		if isCurrent && currentRunning && m.State != "killed" && m.State != "working" && (!m.IsCoordinator || nativeWorking == 0) {
			m.State = "working"
		}
		reconciled = append(reconciled, indexedMember{m: m, idx: i})
	}

	nextIdx := len(reconciled)
	for _, t := range tasks {
		if !strings.EqualFold(strings.TrimSpace(t.Kind), "subagent") {
			continue
		}
		convID := strings.TrimSpace(t.TargetID)
		if convID == "" {
			convID = strings.TrimSpace(t.ID)
		}
		if convID != "" && seenConv[convID] {
			continue
		}
		if convID != "" {
			seenConv[convID] = true
		}
		stateStr := "stopped"
		switch strings.ToLower(strings.TrimSpace(t.Status)) {
		case "running", "waiting_approval":
			stateStr = "working"
		case "pending":
			stateStr = "waiting"
		case "failed":
			stateStr = "killed"
		default:
			stateStr = "stopped"
		}
		name := strings.TrimSpace(t.Title)
		if name == "" {
			name = "子代理"
		}
		brief := strings.TrimSpace(t.Command)
		if brief == "" && len(t.Logs) > 0 {
			brief = strings.TrimSpace(t.Logs[len(t.Logs)-1].Text)
		}
		updated := t.UpdatedAt
		if updated == "" {
			updated = t.CreatedAt
		}
		agID := t.AgentID
		if agID == "" {
			agID = sess.AgentID
		}
		reconciled = append(reconciled, indexedMember{
			m: api.SessionSwarmMember{
				Name:           name,
				Role:           "subagent",
				ConversationID: convID,
				AgentID:        agID,
				State:          stateStr,
				Brief:          brief,
				UpdatedAt:      updated,
			},
			idx: nextIdx,
		})
		nextIdx++
	}

	stateRank := func(s string) int {
		switch s {
		case "working":
			return 0
		case "waiting":
			return 1
		case "stopped":
			return 2
		case "killed":
			return 3
		default:
			return 4
		}
	}

	sort.SliceStable(reconciled, func(i, j int) bool {
		a, b := reconciled[i].m, reconciled[j].m
		ra, rb := stateRank(a.State), stateRank(b.State)
		if ra != rb {
			return ra < rb
		}
		if a.IsCoordinator != b.IsCoordinator {
			return a.IsCoordinator
		}
		if a.UpdatedAt != b.UpdatedAt {
			return a.UpdatedAt > b.UpdatedAt
		}
		return reconciled[i].idx < reconciled[j].idx
	})

	out := make([]api.SessionSwarmMember, len(reconciled))
	for i, item := range reconciled {
		out[i] = item.m
	}
	return out
}

func collectAssistantOutputs(msgs []api.Message) []api.Attachment {
	seen := make(map[string]bool)
	var out []api.Attachment
	for _, msg := range msgs {
		if msg.Role != "assistant" {
			continue
		}
		for _, att := range msg.Attachments {
			if strings.TrimSpace(att.URL) == "" {
				continue
			}
			k := att.ID
			if k == "" {
				k = att.URL
			}
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, att)
		}
	}
	return out
}

func friendlyMediaTypeLabel(mimeType, name string) string {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(m, "wordprocessingml") || strings.HasSuffix(n, ".docx") || strings.HasSuffix(n, ".doc"):
		return "Word 文档"
	case strings.Contains(m, "spreadsheetml") || strings.HasSuffix(n, ".xlsx") || strings.HasSuffix(n, ".xls"):
		return "Excel 表格"
	case strings.Contains(m, "presentationml") || strings.HasSuffix(n, ".pptx") || strings.HasSuffix(n, ".ppt"):
		return "PPT 演示文稿"
	case m == "application/pdf" || strings.HasSuffix(n, ".pdf"):
		return "PDF 文档"
	case m == "text/markdown" || strings.HasSuffix(n, ".md"):
		return "Markdown 文档"
	case m == "text/csv" || strings.HasSuffix(n, ".csv"):
		return "CSV 数据表"
	case strings.HasPrefix(m, "image/") || strings.HasSuffix(n, ".png") || strings.HasSuffix(n, ".jpg") || strings.HasSuffix(n, ".jpeg") || strings.HasSuffix(n, ".webp") || strings.HasSuffix(n, ".gif"):
		return "图片"
	case strings.HasPrefix(m, "audio/") || strings.HasSuffix(n, ".mp3") || strings.HasSuffix(n, ".wav") || strings.HasSuffix(n, ".m4a"):
		return "音频"
	case strings.HasPrefix(m, "video/") || strings.HasSuffix(n, ".mp4") || strings.HasSuffix(n, ".webm") || strings.HasSuffix(n, ".mov"):
		return "视频"
	case strings.HasPrefix(m, "text/"):
		return "文本文档"
	case m != "":
		return mimeType
	default:
		return "文档附件"
	}
}

func shortSwarmModelName(model string) string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, "/")
	if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
		return last
	}
	return trimmed
}

func swarmStateMeta(st string, p theme.Palette) (label string, fg, bg style.Color) {
	switch st {
	case "working":
		return "运行中", p.Blue, p.BlueSoft
	case "waiting":
		return "等待中", p.Amber, p.AmberSoft
	case "killed":
		return "已回收", p.Subtle, p.WellBg
	default:
		return "已结束", p.Emerald, p.EmeraldSoft
	}
}

func swarmWorkspaceModeLabel(mode string) string {
	switch strings.TrimSpace(mode) {
	case "share":
		return "独立工作副本"
	case "branch":
		return "独立克隆"
	case "inherit":
		return "共享工作区"
	default:
		return mode
	}
}

func swarmBoardKindLabel(kind string, p theme.Palette) (label string, fg, bg style.Color) {
	switch kind {
	case "brief":
		return "分工", p.Orange, p.OrangeSoft
	case "message":
		return "消息", p.Blue, p.BlueSoft
	case "model_change":
		return "切模型", p.Violet, p.VioletSoft
	case "kill":
		return "回收", p.Red, p.RedSoft
	default:
		return "动态", p.Muted, p.WellBg
	}
}

func formatWeekdayMaskZh(mask int) string {
	switch mask {
	case 62:
		return "工作日"
	case 65:
		return "周末"
	case 127:
		return "每天"
	}
	days := []string{"日", "一", "二", "三", "四", "五", "六"}
	var picked []string
	for i := 0; i < 7; i++ {
		if mask&(1<<i) != 0 {
			picked = append(picked, "周"+days[i])
		}
	}
	if len(picked) == 0 {
		return "每周"
	}
	return strings.Join(picked, "、")
}

func formatScheduleSummaryZh(item api.SessionSchedule) string {
	switch item.ScheduleKind {
	case "daily":
		t := item.DailyTime
		if t == "" {
			t = "09:00"
		}
		return "每天 " + t
	case "weekly":
		t := item.DailyTime
		if t == "" {
			t = "09:00"
		}
		return formatWeekdayMaskZh(item.WeekdayMask) + " " + t
	case "interval":
		mins := item.IntervalMinutes
		if mins <= 0 {
			mins = 60
		}
		if mins >= 1440 && mins%1440 == 0 {
			return fmt.Sprintf("每 %d 天", mins/1440)
		}
		if mins >= 60 && mins%60 == 0 {
			return fmt.Sprintf("每 %d 小时", mins/60)
		}
		return fmt.Sprintf("每 %d 分钟", mins)
	case "once":
		if item.RunAt != "" {
			if t, err := parseScheduleTime(item.RunAt); err == nil {
				return "单次 " + t.Local().Format("01-02 15:04")
			}
		}
		return "一次性"
	case "cron":
		expr := item.EffectiveCron()
		if expr == "" {
			return "Cron"
		}
		return "Cron: " + expr
	default:
		if expr := item.EffectiveCron(); expr != "" {
			return "Cron: " + expr
		}
		if item.ScheduleKind != "" {
			return item.ScheduleKind
		}
		return "定时任务"
	}
}

func parseScheduleTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty time")
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time %q", raw)
}

func formatNextRunChipZh(iso string, now time.Time) string {
	t, err := parseScheduleTime(iso)
	if err != nil {
		return ""
	}
	diff := t.Sub(now)
	if diff <= 0 {
		return "即将执行"
	}
	mins := int(diff.Minutes() + 0.5)
	if mins < 1 {
		return "<1 分钟后"
	}
	if mins < 60 {
		return fmt.Sprintf("%d 分钟后", mins)
	}
	lt := t.Local()
	ln := now.Local()
	if lt.Year() == ln.Year() && lt.YearDay() == ln.YearDay() {
		return "今天 " + lt.Format("15:04")
	}
	tmr := ln.AddDate(0, 0, 1)
	if lt.Year() == tmr.Year() && lt.YearDay() == tmr.YearDay() {
		return "明天 " + lt.Format("15:04")
	}
	return lt.Format("01-02 15:04")
}

func scheduleStatusBadge(status string, p theme.Palette) (label string, fg, bg style.Color) {
	switch status {
	case "sent":
		return "已发送", p.Emerald, p.EmeraldSoft
	case "queued":
		return "已排队", p.Emerald, p.EmeraldSoft
	case "skipped_busy":
		return "正忙跳过", p.Amber, p.AmberSoft
	case "skipped_offline":
		return "离线跳过", p.Amber, p.AmberSoft
	case "skipped_misfire":
		return "超时跳过", p.Amber, p.AmberSoft
	case "skipped_archived":
		return "已归档跳过", p.Muted, p.WellBg
	case "failed":
		return "失败", p.Red, p.RedSoft
	case "paused_circuit_breaker":
		return "连续失败已暂停", p.Red, p.RedSoft
	default:
		return "尚未触发", p.Subtle, p.WellBg
	}
}

func defaultScheduleTimezone() string {
	loc := time.Now().Location()
	if loc != nil {
		name := strings.TrimSpace(loc.String())
		if name != "" && name != "Local" && name != "UTC" {
			return name
		}
	}
	return "Asia/Shanghai"
}

func (v *View) openCreateScheduleForm() {
	v.schedFormOpen = true
	v.schedEditingID = ""
	v.schedFormNameSig.Set("")
	v.schedFormPromptSig.Set("")
	v.schedFormMode = "daily"
	v.schedFormDailyTimeSig.Set("09:00")
	v.schedFormIntervalSig.Set("60")
	v.schedFormCronSig.Set("0 9 * * 1-5")
	v.schedFormRunAtSig.Set(time.Now().Add(time.Hour).Local().Format("2006-01-02 15:04"))
	v.schedFormWhenBusy = "skip"
	v.schedConfirmDeleteID = ""
	v.changesRev.Bump()
}

func (v *View) openEditScheduleForm(item api.SessionSchedule) {
	v.schedFormOpen = true
	v.schedEditingID = item.ID
	v.schedFormNameSig.Set(item.DisplayName())
	v.schedFormPromptSig.Set(item.Prompt)
	switch item.ScheduleKind {
	case "weekly":
		v.schedFormMode = "weekdays"
	case "interval", "cron", "once":
		v.schedFormMode = item.ScheduleKind
	default:
		v.schedFormMode = "daily"
	}
	dailyTime := item.DailyTime
	if dailyTime == "" {
		dailyTime = "09:00"
	}
	v.schedFormDailyTimeSig.Set(dailyTime)
	if item.IntervalMinutes > 0 {
		v.schedFormIntervalSig.Set(strconv.Itoa(item.IntervalMinutes))
	} else {
		v.schedFormIntervalSig.Set("60")
	}
	cronExpr := item.EffectiveCron()
	if cronExpr == "" {
		cronExpr = "0 9 * * 1-5"
	}
	v.schedFormCronSig.Set(cronExpr)
	if t, err := parseScheduleTime(item.RunAt); err == nil {
		v.schedFormRunAtSig.Set(t.Local().Format("2006-01-02 15:04"))
	} else {
		v.schedFormRunAtSig.Set(time.Now().Add(time.Hour).Local().Format("2006-01-02 15:04"))
	}
	if item.WhenBusy == "queue" {
		v.schedFormWhenBusy = "queue"
	} else {
		v.schedFormWhenBusy = "skip"
	}
	v.schedConfirmDeleteID = ""
	v.changesRev.Bump()
}

// renderChangesPanel renders the top-right floating WorkspaceChangesPanel inside chat.View:
// 1:1 with WorkspaceChangesPanel.tsx, WorkspaceChangesContent.tsx, SessionSwarmView.tsx, SessionSchedulesView.tsx.
func (v *View) renderChangesPanel(p theme.Palette, snap viewSnapshot, availW, availH float32) {
	v.ensureDefaultChangesTab(snap)
	if v.swarmInnerTab == "" {
		v.swarmInnerTab = "roster"
	}

	swarm, swarmLoading, swarmErr, schedules, schedLoading, schedErr := v.currentChangesData(snap.SessionKey)
	members := mergedSwarmMembers(swarm, snap.Session, snap.Tasks)
	outputs := collectAssistantOutputs(snap.Messages)

	isHermes := isHermesAgent(snap.Agent)
	isSubagentView := isHermes || swarm.Kind == "subagents" || (!swarm.Available && len(members) > 0)

	panelW := float32(390)
	if availW > 32 && panelW > availW-32 {
		panelW = availW - 32
	}
	maxH := float32(620)
	if availH > 200 && availH-140 < maxH {
		maxH = availH - 140
	}
	if maxH < 280 {
		maxH = 280
	}
	bodyMaxH := maxH - 110
	if bodyMaxH < 160 {
		bodyMaxH = 160
	}

	var headingTitle string
	var headingCount int
	var headingIcon string
	switch v.changesTab {
	case changesTabSchedules:
		headingTitle = "定时任务"
		headingCount = len(schedules)
		headingIcon = "clock"
	case changesTabOutputs:
		headingTitle = "产物"
		headingCount = len(outputs)
		headingIcon = "package"
	default:
		if isSubagentView {
			headingTitle = "子代理"
		} else {
			headingTitle = "Swarm 团队"
		}
		headingCount = len(members)
		headingIcon = "layout-dashboard"
	}

	panel := ui.Column().Key("workspace-changes-panel").
		Style(style.Position(style.Absolute), style.Top(theme.ChatHeaderHeight+4), style.Right(16), style.Width(panelW), style.MaxHeight(maxH), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 34, Spread: -6, Color: style.RGBA(0, 0, 0, 0.24)}), style.Overflow(style.Clip))

	panel.Children(func() {
		// 1. Panel header bar
		ui.Row().Key("changes-panel-header").
			Style(style.Width(style.Percent(100)), style.Padding(11, 14), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				svgIcon(headingIcon, 15, p.Orange)
				ui.Text(headingTitle).
					Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))

				ui.Box().
					Style(style.Padding(1, 7), style.Radius(6), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).
					Children(func() {
						ui.Text(strconv.Itoa(headingCount)).
							Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
					})

				ui.Spacer()

				refreshBtn := ui.Box().Key("changes-panel-refresh").
					Style(
						style.Width(26),
						style.Height(26),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Tooltip("刷新状态").
					Label("刷新面板")
				refreshBtn.Children(func() {
					svgIcon("refresh", 13.5, p.Muted)
				})
				refreshBtn.OnClick(func() {
					v.refreshChangesPanelData(snap, true)
					v.changesRev.Bump()
				})

				closeBtn := ui.Box().Key("changes-panel-close").
					Style(
						style.Width(26),
						style.Height(26),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Tooltip("收起面板 (Esc)").
					Label("收起面板")
				closeBtn.Children(func() {
					svgIcon("x", 14, p.Muted)
				})
				closeBtn.OnClick(func() {
					v.changesPanelOpen = false
					v.schedFormOpen = false
					v.schedConfirmDeleteID = ""
					v.changesRev.Bump()
				})
			})

		// 2. Segmented control tabs (Swarm/子代理 · 定时 · 产物)
		swarmTabLabel := "Swarm"
		if isSubagentView {
			swarmTabLabel = "子代理"
		}
		tabs := []struct {
			id    string
			label string
		}{
			{id: changesTabSwarm, label: fmt.Sprintf("%s %d", swarmTabLabel, len(members))},
			{id: changesTabSchedules, label: fmt.Sprintf("定时 %d", len(schedules))},
			{id: changesTabOutputs, label: fmt.Sprintf("产物 %d", len(outputs))},
		}

		ui.Row().Key("changes-panel-tabs").
			Style(style.Width(style.Percent(100)), style.Padding(10, 14, 0, 14), style.NoShrink(true)).
			Children(func() {
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(3, 3), style.Gap(3), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
					Children(func() {
						for _, tab := range tabs {
							tab := tab
							active := v.changesTab == tab.id
							btnStyle := []style.Attr{
								style.Grow(1),
								style.Height(28),
								style.Justify(style.Center),
								style.Align(style.Center),
								style.Radius(6),
								style.Cursor(style.CursorPointer),
							}
							if active {
								btnStyle = append(btnStyle, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
							} else {
								btnStyle = append(btnStyle, style.Hover(style.Background(p.CardHover)))
							}
							btn := ui.Row().Key("changes-tab-" + tab.id).Style(btnStyle...)
							btn.Children(func() {
								col := p.Muted
								weight := 550
								if active {
									col = p.Ink
									weight = 650
								}
								ui.Text(tab.label).
									Style(style.FontSize(12), style.FontWeight(style.Weight(weight)), style.TextColor(col), style.SingleLine(true))
							})
							btn.OnClick(func() {
								v.changesTab = tab.id
								v.changesTabPickedFor = snap.SessionKey
								v.schedFormOpen = false
								v.schedConfirmDeleteID = ""
								v.changesRev.Bump()
							})
						}
					})
			})

		// 3. Active tab body
		switch v.changesTab {
		case changesTabSchedules:
			v.renderSchedulesTab(p, snap, schedules, schedLoading, schedErr, bodyMaxH)
		case changesTabOutputs:
			v.renderOutputsTab(p, snap, outputs, bodyMaxH)
		default:
			v.renderSwarmTab(p, snap, swarm, members, isSubagentView, swarmLoading, swarmErr, bodyMaxH)
		}
	})
}

func (v *View) renderSwarmTab(

	p theme.Palette,
	snap viewSnapshot,
	swarm api.SessionSwarmDetail,
	members []api.SessionSwarmMember,
	isSubagentView bool,
	loading bool,
	errMsg string,
	maxH float32,
) {
	ui.ScrollView().Key("changes-swarm-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(maxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14, 14, 14), style.Gap(10)).Children(func() {
			if loading && !swarm.Available && len(members) == 0 {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(28, 12), style.Align(style.Center), style.Gap(8)).Children(func() {
					theme.LiveSpinner(p, 18)
					ui.Text("正在读取子代理 / Swarm 状态…").Style(style.FontSize(12.5), style.TextColor(p.Muted))
				})
				return
			}

			if errMsg != "" && !swarm.Available && len(members) == 0 {
				v.renderChangesEmptyCard(p, "alert-triangle", "无法读取子代理状态", errMsg, "重试", func() {
					v.refreshChangesPanelData(snap, true)
					v.changesRev.Bump()
				})
				return
			}

			if swarm.NeedsDaemonUpgrade {
				v.renderChangesEmptyCard(
					p, "refresh",
					"需要更新小内核以读取 Swarm",
					"当前运行的小内核尚未激活原生 Swarm 查询能力。请在系统托盘点击「小内核 → 更新小内核」后刷新。",
					"重新检测",
					func() {
						v.refreshChangesPanelData(snap, true)
						v.changesRev.Bump()
					},
				)
				return
			}

			if !swarm.Available && len(members) == 0 {
				desc := "在对话中通过 /swarm、/teamwork 或子代理委派启动任务后，这里会实时展示成员状态、模型分工与协作黑板。"
				if isSubagentView {
					desc = "在对话中通过委派工具启动子代理后，这里会实时展示子代理状态、模型分工与委派动态。"
				}
				v.renderChangesEmptyCard(
					p, "bot",
					"当前会话暂无活跃子代理或 Swarm 成员",
					desc,
					"刷新状态",
					func() {
						v.refreshChangesPanelData(snap, true)
						v.changesRev.Bump()
					},
				)
				return
			}

			// Summary Card
			var working, waiting, stopped, killed int
			for _, m := range members {
				switch m.State {
				case "working":
					working++
				case "waiting":
					waiting++
				case "killed":
					killed++
				default:
					stopped++
				}
			}
			effectiveActive := working > 0 || (swarm.Available && swarm.Active)
			title := strings.TrimSpace(swarm.Title)
			if title == "" {
				if isSubagentView {
					title = "子代理协作"
				} else {
					title = "Antigravity Swarm"
				}
			}
			kindBadge := "Swarm"
			if isSubagentView {
				kindBadge = "Subagents"
			}

			ui.Column().Key("swarm-summary-card").
				Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(7), style.Radius(10), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).
				Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Text(title).
							Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						renderMiniChip(kindBadge, p.Muted, p.WellBg)
						if effectiveActive {
							renderMiniChip("运行中", p.Blue, p.BlueSoft)
						} else {
							renderMiniChip("已结束", p.Emerald, p.EmeraldSoft)
						}
					})

					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Textf("共 %d 名成员", len(members)).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true))
						if working > 0 {
							ui.Textf("%d 运行中", working).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Blue), style.SingleLine(true))
						}
						if waiting > 0 {
							ui.Textf("%d 等待中", waiting).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Amber), style.SingleLine(true))
						}
						if stopped > 0 {
							ui.Textf("%d 已结束", stopped).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true))
						}
						if killed > 0 {
							ui.Textf("%d 已回收", killed).Style(style.FontSize(11.5), style.TextColor(p.Subtle), style.SingleLine(true))
						}
					})

					if swarm.Available && !swarm.IsCoordinator && swarm.CoordinatorSessionID != "" {
						coordBtn := ui.Row().Key("swarm-back-coord").
							Style(style.Width(style.Percent(100)), style.Padding(6, 9), style.Radius(7), style.Background(p.OrangeSoft), style.Align(style.Center), style.Cursor(style.CursorPointer))
						coordBtn.Children(func() {
							ui.Text("当前为子成员视角 · 返回主协调者").
								Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Orange), style.Grow(1))
							svgIcon("external-link", 12, p.Orange)
						})
						coordBtn.OnClick(func() {
							v.selectSession(snap.Session.AgentID, swarm.CoordinatorSessionID)
							v.changesPanelOpen = false
							v.changesRev.Bump()
						})
					}
				})

			// Inner sub-tabs when board has items or swarm is available
			board := swarm.Board
			if len(board) > 0 || swarm.Available {
				ui.Row().Key("swarm-inner-tabs").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					rosterActive := v.swarmInnerTab != "board"
					rosterBtn := slimKeycap(p, rosterActive, 26, 10, 5, func() {
						col := p.Muted
						if rosterActive {
							col = p.Orange
						}
						ui.Textf("成员列表 %d", len(members)).
							Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
					})
					rosterBtn.OnClick(func() {
						v.swarmInnerTab = "roster"
						v.changesRev.Bump()
					})

					boardActive := v.swarmInnerTab == "board"
					boardTitle := "协作黑板"
					if isSubagentView {
						boardTitle = "委派动态"
					}
					boardBtn := slimKeycap(p, boardActive, 26, 10, 5, func() {
						col := p.Muted
						if boardActive {
							col = p.Orange
						}
						ui.Textf("%s %d", boardTitle, len(board)).
							Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
					})
					boardBtn.OnClick(func() {
						v.swarmInnerTab = "board"
						v.changesRev.Bump()
					})
				})
			}

			if v.swarmInnerTab == "board" && (len(board) > 0 || swarm.Available) {
				if len(board) == 0 {
					ui.Text("协作黑板暂无广播或分工记录。").
						Style(style.FontSize(12), style.TextColor(p.Muted), style.TextAlign(style.Center), style.Width(style.Percent(

							100)), style.Padding(18, 0))
					return
				}
				// Newest first (1:1 with SessionSwarmView.tsx)
				for i := len(board) - 1; i >= 0; i-- {
					item := board[i]
					kLabel, kFg, kBg := swarmBoardKindLabel(item.Kind, p)
					ui.Column().Key("swarm-board-"+item.ID+strconv.Itoa(i)).
						Style(style.Width(style.Percent(100)), style.Padding(9, 11), style.Gap(5), style.Radius(9), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).
						Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
								renderMiniChip(kLabel, kFg, kBg)
								ui.Text("@"+item.Author).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								if len(item.Targets) > 0 {
									targets := make([]string, len(item.Targets))
									for ti, tg := range item.Targets {
										targets[ti] = "@" + tg
									}
									ui.Text("→ "+strings.Join(targets, " ")).
										Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
								}
								ui.Spacer()
								if ts := formatShortTime(item.CreatedAt); ts != "" {
									ui.Text(ts).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
								}
							})
							ui.Text(item.Text).
								Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Ink))

						})
				}
				return
			}

			// Member roster
			for idx, member := range members {
				member := member
				stLabel, stFg, stBg := swarmStateMeta(member.State, p)
				isCurrent := member.ConversationID != "" && member.ConversationID == snap.Session.ID
				canJump := member.ConversationID != "" && !strings.HasPrefix(member.ConversationID, "subagent:") && !isCurrent

				cardKey := fmt.Sprintf("swarm-member-%s-%d", member.Name, idx)
				cardStyle := []style.Attr{
					style.Width(style.Percent(100)),
					style.Padding(10, 11),
					style.Gap(6),
					style.Radius(10),
					style.Background(p.CardActive),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
				}
				if canJump {
					cardStyle = append(
						cardStyle,
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
					)
				}
				card := ui.Column().Key(cardKey).Style(cardStyle...)

				card.Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
						theme.StatusDot(stFg, 7)
						ui.Text(member.Name).
							Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1))
						if member.IsCoordinator {
							renderMiniChip("协调者", p.Orange, p.OrangeSoft)
						} else if member.Role != "" && !strings.EqualFold(member.Role, member.Name) && member.Role != "worker" {
							renderMiniChip(member.Role, p.Muted, p.WellBg)
						}
						if isCurrent {
							renderMiniChip("当前", p.Blue, p.BlueSoft)
						}
						ui.Spacer()
						renderMiniChip(stLabel, stFg, stBg)
						if canJump {
							svgIcon("external-link", 12, p.Subtle)
						}
					})

					// Meta chips: model, workspace mode, updated time
					shortMod := shortSwarmModelName(member.Model)
					wsMode := swarmWorkspaceModeLabel(member.WorkspaceMode)
					ts := formatShortTime(member.UpdatedAt)
					if shortMod != "" || wsMode != "" || ts != "" {
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
							if shortMod != "" {
								renderMonoChip(shortMod, p.Muted, p.WellBg)
							}
							if wsMode != "" {
								renderMiniChip(wsMode, p.Muted, p.WellBg)
							}
							if ts != "" {
								ui.Text(ts).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
							}
						})
					}

					snippet := strings.TrimSpace(member.LastMessage)
					if snippet == "" {
						snippet = strings.TrimSpace(member.Brief)
					}
					if snippet == "" {
						snippet = strings.TrimSpace(member.Title)
					}
					if snippet != "" {
						ui.Text(snippet).
							Style(style.FontSize(11.5), style.LineHeight(1.42), style.TextColor(p.Muted), style.MaxLines(2), style.Ellipsis("…"))

					}
				})

				if canJump {
					card.OnClick(func() {
						targetAgent := member.AgentID
						if targetAgent == "" {
							targetAgent = snap.Session.AgentID
						}
						v.selectSession(targetAgent, member.ConversationID)
						v.changesPanelOpen = false
						v.changesRev.Bump()
						v.pushChangesToast("已切换到会话："+member.Name, state.ToastInfo, 2*time.Second)
					})
				}
			}
		})
	})
}

func (v *View) schedOpsState() (busyID string, saving bool, closePending bool) {
	v.changesMu.Lock()
	defer v.changesMu.Unlock()
	busyID = v.schedBusyID
	saving = v.schedSaving
	if v.schedFormClosePending {
		closePending = true
		v.schedFormClosePending = false
	}
	return
}

func (v *View) renderSchedulesTab(

	p theme.Palette,
	snap viewSnapshot,
	schedules []api.SessionSchedule,
	loading bool,
	errMsg string,
	maxH float32,
) {
	c := ui.Current()
	busyID, saving, closePending := v.schedOpsState()
	if closePending {
		v.schedFormOpen = false
		v.schedEditingID = ""
	}
	if v.schedFormOpen {
		v.renderScheduleForm(p, snap, saving, maxH)
		return
	}

	isArchived := snap.Session.Archived
	ui.ScrollView().Key("changes-sched-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(maxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14, 14, 14), style.Gap(10)).Children(func() {
			// Toolbar row: "+ 新建定时任务"
			ui.Row().Key("sched-toolbar").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				newBtnBg := p.Orange
				newBtnCursor := style.CursorPointer
				if isArchived {
					newBtnBg = p.SubmitDisabled
					newBtnCursor = style.CursorDefault
				}
				newBtn := ui.Row().Key("sched-new-btn").
					Style(style.Height(30), style.Padding(0, 11), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(newBtnBg), style.Cursor(newBtnCursor)).
					Disabled(isArchived)
				newBtn.Children(func() {
					svgIcon("plus", 13, p.SubmitInk)
					ui.Text("新建定时任务").
						Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
				})
				newBtn.OnClick(func() {
					if !isArchived {
						v.openCreateScheduleForm()
					}
				})

				ui.Spacer()
				enabled := 0
				for _, s := range schedules {
					if s.Enabled {
						enabled++
					}
				}
				if enabled > 0 {
					ui.Textf("%d 个运行中", enabled).
						Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Emerald), style.SingleLine(true))
				}
			})

			if isArchived {
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Radius(8), style.Background(p.AmberSoft)).
					Children(func() {
						ui.Text("当前会话已归档，定时任务已暂停且不可新建。").
							Style(style.FontSize(11.5), style.TextColor(p.Amber))

					})
			}

			if loading && len(schedules) == 0 {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(26, 12), style.Align(style.Center), style.Gap(8)).Children(func() {
					theme.LiveSpinner(p, 18)
					ui.Text("正在读取定时任务…").Style(style.FontSize(12.5), style.TextColor(p.Muted))
				})
				return
			}

			if errMsg != "" && len(schedules) == 0 {
				v.renderChangesEmptyCard(p, "alert-triangle", "定时任务读取失败", errMsg, "重试", func() {
					v.refreshChangesPanelData(snap, true)
					v.changesRev.Bump()
				})
				return
			}

			if len(schedules) == 0 {
				v.renderChangesEmptyCard(
					p, "clock",
					"当前会话还没有定时任务",
					"到时间后自动把预设提示词发进当前会话，适合定时巡检、晨报总结或周期性任务提醒。",
					"新建定时任务",
					func() {
						if !isArchived {
							v.openCreateScheduleForm()
						}
					},
				)
				return
			}

			now := c.Now()
			for _, item := range schedules {
				item := item
				name := item.DisplayName()
				if name == "" {
					name = truncateRunesText(item.Prompt, 28)
				}
				isBusy := busyID == item.ID
				isConfirming := v.schedConfirmDeleteID == item.ID
				stLabel, stFg, stBg := scheduleStatusBadge(item.LastStatus, p)

				cardBg := p.CardActive
				if !item.Enabled {
					cardBg = p.CanvasBg
				}
				card := ui.Column().Key("sched-card-"+item.ID).
					Style(style.Width(style.Percent(100)), style.Padding(10, 11), style.Gap(7), style.Radius(10), style.Background(cardBg), style.BorderWidth(1), style.BorderColor(p.Border))

				card.Children(func() {
					// Top row: Name + enable/disable Switch
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
						dotCol := p.Subtle
						if item.Enabled {
							dotCol = p.Emerald
						}
						theme.StatusDot(dotCol, 6.5)
						ui.Text(name).
							Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

						enabledSig := ui.NewSignal(item.Enabled)
						sw := ui.Switch(enabledSig, "").Key("sched-toggle-" + item.ID).
							Label("切换定时任务 " + name).
							Disabled(isBusy)
						sw.OnChange(func() {
							if !isBusy {
								v.toggleSchedule(snap, item, enabledSig.Peek())
							}
						})
					})

					// Meta chips: schedule summary, next run time, when_busy
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
						renderMonoChip(formatScheduleSummaryZh(item), p.Ink, p.WellBg)
						if item.Enabled && item.NextRunAt != "" {
							if nextChip := formatNextRunChipZh(item.NextRunAt, now); nextChip != "" {
								renderMiniChip("下次 "+nextChip, p.Orange, p.OrangeSoft)
							}
						}
						busyLabel := "忙时跳过"
						if item.WhenBusy == "queue" {
							busyLabel = "忙时排队"
						}
						renderMiniChip(busyLabel, p.Muted, p.WellBg)
						if !item.Enabled && item.PauseReason == "completed" {
							renderMiniChip("已完成", p.Muted, p.WellBg)
						}
					})

					// Prompt preview
					if strings.TrimSpace(item.Prompt) != "" {
						ui.Text(strings.TrimSpace(item.Prompt)).
							Style(style.FontSize(11.5), style.LineHeight(1.42), style.TextColor(p.Muted), style.MaxLines(2), style.Ellipsis("…"))

					}

					// Delete confirm bar or normal footer
					if isConfirming {
						ui.Row().Key("sched-del-confirm-"+item.ID).
							Style(style.Width(style.Percent(100)), style.Padding(6, 8), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(p.RedSoft)).
							Children(func() {
								ui.Text("确认删除此定时任务？").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Red), style.Grow(1))
								cancelBtn := slimKeycap(p, false, 24, 8, 0, func() {
									ui.Text("取消").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
								})
								cancelBtn.OnClick(func() {
									v.schedConfirmDeleteID = ""
									v.changesRev.Bump()
								})
								confirmBtn := ui.Row().Key("sched-del-ok-"+item.ID).
									Style(style.Height(24), style.Padding(0, 9), style.Align(style.Center), style.Radius(7), style.Background(p.Red), style.Cursor(style.CursorPointer))
								confirmBtn.Children(func() {
									ui.Text("确认删除").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
								})
								confirmBtn.OnClick(func() {
									if !isBusy {
										v.deleteSchedule(snap, item)
									}
								})
							})
					} else {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							renderMiniChip(stLabel, stFg, stBg)
							ui.Spacer()

							runBtn := slimKeycap(p, false, 24, 8, 4, func() {
								svgIcon("bolt", 11.5, p.Orange)
								ui.Text("立即运行").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
							}).Tooltip("立即发一次").Label("立即运行 " + name).Disabled(isBusy || isArchived)
							runBtn.OnClick(func() {
								if !isBusy && !isArchived {
									v.runScheduleNow(snap, item)
								}
							})

							editBtn := ui.Box().Key("sched-edit-"+item.ID).
								Style(
									style.Width(24),
									style.Height(24),
									style.Radius(6),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.CardHover)),
								).
								Tooltip("编辑").
								Label("编辑 " + name)
							editBtn.Children(func() { svgIcon("edit", 12.5, p.Muted) })
							editBtn.OnClick(func() {
								if !isBusy {
									v.openEditScheduleForm(item)
								}
							})

							delBtn := ui.Box().Key("sched-del-"+item.ID).
								Style(
									style.Width(24),
									style.Height(24),
									style.Radius(6),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.RedSoft)),
								).
								Tooltip("删除").
								Label("删除 " + name)
							delBtn.Children(func() { svgIcon("trash", 12.5, p.Muted) })
							delBtn.OnClick(func() {
								if !isBusy {
									v.schedConfirmDeleteID = item.ID
									v.changesRev.Bump()
								}
							})
						})
					}
				})
			}
		})
	})
}

func (v *View) renderScheduleForm(p theme.Palette, snap viewSnapshot, saving bool, maxH float32) {
	formTitle := "新建定时任务"
	if v.schedEditingID != "" {
		formTitle = "编辑定时任务"
	}
	if v.schedFormMode == "" {
		v.schedFormMode = "daily"
	}
	if v.schedFormWhenBusy == "" {
		v.schedFormWhenBusy = "skip"
	}

	ui.ScrollView().Key("changes-sched-form-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(maxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14, 14, 14), style.Gap(10)).Children(func() {
			// Top nav
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				backBtn := slimKeycap(p, false, 26, 8, 4, func() {
					svgIcon("arrow-left", 12.5, p.Muted)
					ui.Text("返回列表").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				})
				backBtn.OnClick(func() {
					if !saving {
						v.schedFormOpen = false
						v.schedEditingID = ""
						v.changesRev.Bump()
					}
				})
				ui.Spacer()
				ui.Text(formTitle).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
			})

			// Name
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
				ui.Text("任务名称（可选）").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
				ui.TextInput(v.schedFormNameSig).
					Placeholder("例如：每日晨报巡检（留空取提示词首行）").Key("sched-input-name").
					Style(style.Width(style.Percent(100)), style.Height(32), style.FontSize(12.5)).
					Label("任务名称")
			})

			// Prompt
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
				ui.Text("到点发送的提示词").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
				ui.Box().
					Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Padding(4, 8)).
					Children(func() {
						ui.TextAreaBase(v.schedFormPromptSig).
							Placeholder("到时间后将作为一条消息发进当前会话…").Key("sched-input-prompt").
							Style(style.Width(style.Percent(100)), style.MinHeight(58), style.MaxHeight(96), style.FontSize(12.5), style.LineHeight(1.45), style.TextColor(p.Ink), style.PlaceholderColor(p.Subtle)).
							FocusRing(false).
							Label("定时提示词")
					})
			})

			// Mode selector: 每天 / 工作日 / 间隔 / Cron / 单次
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
				ui.Text("触发频率").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
				modes := []struct {
					id    string
					label string
				}{
					{"daily", "每天"},
					{"weekdays", "工作日"},
					{"interval", "间隔"},
					{"cron", "Cron"},
					{"once", "单次"},
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5)).Children(func() {
					for _, m := range modes {
						m := m
						active := v.schedFormMode == m.id
						pill := slimKeycap(p, active, 26, 9, 0, func() {
							col := p.Muted
							if active {
								col = p.Orange
							}
							ui.Text(m.label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
						})
						if active {
							pill.Style(style.BorderWidth(1), style.BorderColor(p.Orange))
						}
						pill.OnClick(func() {
							v.schedFormMode = m.id
							v.changesRev.Bump()
						})
					}
				})
			})

			// Mode-specific input
			switch v.schedFormMode {
			case "daily", "weekdays":
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					ui.Text("触发时间 (HH:MM)").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.TextInput(v.schedFormDailyTimeSig).
						Placeholder("09:00").Key("sched-input-daily-time").
						Style(style.Width(140), style.Height(32), style.Font("monospace"), style.FontSize(12.5)).
						Label("触发时间")
				})
			case "interval":
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					ui.Text("间隔分钟数").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.Dynamic(func() {
						curInterval := strings.TrimSpace(v.schedFormIntervalSig.Get())
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5)).Children(func() {
							for _, preset := range []struct {
								val   string
								label string
							}{
								{"15", "15 分钟"},
								{"30", "30 分钟"},
								{"60", "1 小时"},
								{"360", "6 小时"},
							} {
								preset := preset
								active := curInterval == preset.val
								chip := slimKeycap(p, active, 24, 8, 0, func() {
									col := p.Muted
									if active {
										col = p.Orange
									}
									ui.Text(preset.label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
								})
								chip.OnClick(func() {
									v.schedFormIntervalSig.Set(preset.val)
								})
							}
						})
					})
					ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Text("每隔").Style(style.FontSize(12), style.TextColor(p.Muted))
						ui.TextInput(v.schedFormIntervalSig).
							Placeholder("60").Key("sched-input-interval").
							Style(style.Width(84), style.Height(30), style.Font("monospace"), style.FontSize(12.5)).
							Label("间隔分钟")
						ui.Text("分钟触发一次").Style(style.FontSize(12), style.TextColor(p.Muted))
					})
				})
			case "cron":
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					ui.Text("Cron 表达式（分 时 日 月 周）").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.TextInput(v.schedFormCronSig).
						Placeholder("0 9 * * 1-5").Key("sched-input-cron").
						Style(style.Width(style.Percent(100)), style.Height(32), style.Font("monospace"), style.FontSize(12.5)).
						Label("Cron 表达式")
				})
			case "once":
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					ui.Text("单次触发时间 (YYYY-MM-DD HH:MM)").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.TextInput(v.schedFormRunAtSig).
						Placeholder("2026-05-01 09:00").Key("sched-input-once").
						Style(style.Width(style.Percent(100)), style.Height(32), style.Font("monospace"), style.FontSize(12.5)).
						Label("单次触发时间")
				})
			}

			// Busy behavior: 跳过 / 排队
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
				ui.Text("正忙时").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					for _, opt := range []struct {
						id    string
						label string
					}{
						{"skip", "跳过（推荐）"},
						{"queue", "排队等待空闲"},
					} {
						opt := opt
						active := v.schedFormWhenBusy == opt.id
						pill := slimKeycap(p, active, 26, 10, 0, func() {
							col := p.Muted
							if active {
								col = p.Orange
							}
							ui.Text(opt.label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
						})
						if active {
							pill.Style(style.BorderWidth(1), style.BorderColor(p.Orange))
						}
						pill.OnClick(func() {
							v.schedFormWhenBusy = opt.id
							v.changesRev.Bump()
						})
					}
				})
			})

			// Footer actions: 取消 / 保存
			ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
				cancelBtn := slimKeycap(p, false, 30, 12, 0, func() {
					ui.Text("取消").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				}).Disabled(saving)
				cancelBtn.OnClick(func() {
					if !saving {
						v.schedFormOpen = false
						v.schedEditingID = ""
						v.changesRev.Bump()
					}
				})

				saveLabel := "保存"
				if saving {
					saveLabel = "保存中…"
				}
				saveBtn := ui.Row().Key("sched-form-save").
					Style(
						style.Height(30),
						style.Padding(0, 14),
						style.Align(style.Center),
						style.Radius(8),
						style.Background(p.Orange),
						style.Cursor(style.CursorPointer),
						style.Disabled(style.Background(p.SubmitDisabled), style.Cursor(style.CursorDefault)),
					).
					Disabled(func() bool {
						return saving || strings.TrimSpace(v.schedFormPromptSig.Get()) == ""
					})
				saveBtn.Children(func() {
					ui.Text(saveLabel).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
				})
				saveBtn.OnClick(func() {
					if !saving && strings.TrimSpace(v.schedFormPromptSig.Peek()) != "" {
						v.submitScheduleForm(snap)
					}
				})
			})
		})
	})
}

func (v *View) renderOutputsTab(

	p theme.Palette,
	snap viewSnapshot,
	outputs []api.Attachment,
	maxH float32,
) {
	ui.ScrollView().Key("changes-outputs-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(maxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14, 14, 14), style.Gap(8)).Children(func() {
			if len(outputs) == 0 {
				v.renderChangesEmptyCard(
					p, "package",
					"当前会话暂无产物附件",
					"Agent 在回复中生成的文档、图片或报告附件会集中列在这里，点击即可快速预览。",
					"",
					nil,
				)
				return
			}

			for idx, out := range outputs {
				out := out
				typeLabel := friendlyMediaTypeLabel(out.MediaType, out.Name)
				icName := "file"
				icCol := p.Orange
				if out.IsImage() {
					icName = "image"
					icCol = p.Blue
				} else if strings.HasSuffix(strings.ToLower(out.Name), ".md") {
					icName = "file-code"
					icCol = p.Emerald
				}

				row := ui.Row().Key(fmt.Sprintf("output-item-%s-%d", out.ID, idx)).
					Style(
						style.Width(style.Percent(100)),
						style.Padding(10, 11),
						style.Gap(9),
						style.Align(style.Center),
						style.Radius(10),
						style.Background(p.CardActive),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
					).
					Label("打开产物 " + out.Name)
				row.Children(func() {
					ui.Box().Style(style.Width(30), style.Height(30), style.Radius(8), style.Background(p.WellBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						svgIcon(icName, 15, icCol)
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(out.Name).
							Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
						sub := typeLabel
						if out.Size > 0 {
							sub += " · " + formatByteSize(out.Size)
						}
						ui.Text(sub).
							Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
					})
					svgIcon("chevron-right", 14, p.Subtle)
				})
				row.OnClick(func() {
					v.openAssistantOutput(snap, out)
				})
			}
		})
	})
}

func (v *View) openAssistantOutput(snap viewSnapshot, att api.Attachment) {
	resolvedURL := att.URL
	if v.client != nil && resolvedURL != "" {
		resolvedURL = v.client.ResolveURL(resolvedURL)
	}
	v.changesPanelOpen = false
	v.changesRev.Bump()
	if att.IsImage() {
		raw := v.cachedBytesFor(att.ID, resolvedURL)
		v.openLightbox([]state.LightboxImage{{
			URL:     resolvedURL,
			Name:    att.Name,
			Caption: att.Name,
			Bytes:   raw,
		}}, 0)
		return
	}
	if strings.TrimSpace(att.SourcePath) != "" {
		v.openSidecarForPath(att.SourcePath)
		return
	}
	target := strings.TrimSpace(resolvedURL)
	if target != "" {
		v.store.Update(func(st *state.State) {
			if st.Sidecar.SelectedFilePath != target {
				st.Sidecar.SelectedFileContent = ""
			}
			st.Sidecar.SelectedFilePath = target
			st.Sidecar.Error = ""
		})
		v.openSidecar(state.SidecarPreview)
	}
}

func (v *View) pushChangesToast(msg string, kind state.ToastKind, ttl time.Duration) {
	v.changesMu.Lock()
	prev := v.lastChangesToastID
	v.changesMu.Unlock()
	if prev != "" {
		v.store.DismissToast(prev)
	}
	id := v.store.PushToast(msg, kind, ttl)
	v.changesMu.Lock()
	v.lastChangesToastID = id
	v.changesMu.Unlock()
}

func (v *View) submitScheduleForm(snap viewSnapshot) {
	prompt := strings.TrimSpace(v.schedFormPromptSig.Peek())
	if prompt == "" {
		v.pushChangesToast("请填写定时发送的提示词", state.ToastWarning, 2500*time.Millisecond)
		return
	}
	name := strings.TrimSpace(v.schedFormNameSig.Peek())
	whenBusy := v.schedFormWhenBusy
	if whenBusy != "queue" {
		whenBusy = "skip"
	}
	tz := defaultScheduleTimezone()

	var kind, dailyTime, cronExpr, runAt string
	var weekdayMask, intervalMinutes int

	switch v.schedFormMode {
	case "weekdays":
		kind = "weekly"
		dailyTime = strings.TrimSpace(v.schedFormDailyTimeSig.Peek())
		if dailyTime == "" {
			dailyTime = "09:00"
		}
		weekdayMask = 62
	case "interval":
		kind = "interval"
		n, err := strconv.Atoi(strings.TrimSpace(v.schedFormIntervalSig.Peek()))
		if err != nil || n < 1 {
			v.store.PushToast("请输入有效的间隔分钟数（>= 1）", state.ToastWarning, 2500*time.Millisecond)
			return
		}
		intervalMinutes = n
	case "cron":
		kind = "cron"
		cronExpr = strings.TrimSpace(v.schedFormCronSig.Peek())
		if cronExpr == "" {
			v.store.PushToast("请输入有效的 Cron 表达式", state.ToastWarning, 2500*time.Millisecond)
			return
		}
	case "once":
		kind = "once"
		t, err := parseScheduleTime(v.schedFormRunAtSig.Peek())
		if err != nil {
			v.store.PushToast("请按 YYYY-MM-DD HH:MM 格式填写触发时间", state.ToastWarning, 2500*time.Millisecond)
			return
		}
		runAt = t.UTC().Format(time.RFC3339)
	default:
		kind = "daily"
		dailyTime = strings.TrimSpace(v.schedFormDailyTimeSig.Peek())
		if dailyTime == "" {
			dailyTime = "09:00"
		}
	}

	if v.client == nil {
		v.store.PushToast("未连接后端服务，无法保存定时任务", state.ToastWarning, 2500*time.Millisecond)
		return
	}

	editID := v.schedEditingID
	v.changesMu.Lock()
	v.schedSaving = true
	v.changesMu.Unlock()
	sess := snap.Session
	key := snap.SessionKey
	v.changesRev.Bump()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var saved api.SessionSchedule
		var err error
		if editID != "" {
			patch := api.SessionSchedulePatch{
				Name:         &name,
				Prompt:       &prompt,
				ScheduleKind: &kind,
				Timezone:     &tz,
				WhenBusy:     &whenBusy,
			}
			if dailyTime != "" {
				patch.DailyTime = &dailyTime
			}
			if weekdayMask > 0 {
				patch.WeekdayMask = &weekdayMask
			}
			if intervalMinutes > 0 {
				patch.IntervalMinutes = &intervalMinutes
			}
			if cronExpr != "" {
				patch.CronExpr = &cronExpr
			}
			if runAt != "" {
				patch.RunAt = &runAt
			}
			saved, err = v.client.UpdateSessionSchedule(ctx, editID, patch)
		} else {
			enabled := true
			saved, err = v.client.CreateSessionSchedule(ctx, sess.ID, api.SessionScheduleInput{
				AgentID:         sess.AgentID,
				Name:            name,
				Prompt:          prompt,
				Enabled:         &enabled,
				ScheduleKind:    kind,
				CronExpr:        cronExpr,
				IntervalMinutes: intervalMinutes,
				DailyTime:       dailyTime,
				WeekdayMask:     weekdayMask,
				RunAt:           runAt,
				Timezone:        tz,
				WhenBusy:        whenBusy,
			})
		}

		v.changesMu.Lock()
		v.schedSaving = false
		if err == nil {
			list := append([]api.SessionSchedule(nil), v.schedulesBySession[key]...)
			if editID != "" {
				for i := range list {
					if list[i].ID == editID {
						list[i] = saved
						break
					}
				}
			} else {
				list = append([]api.SessionSchedule{saved}, list...)
			}
			v.schedulesBySession[key] = list
			delete(v.schedulesErr, key)
			v.schedFormClosePending = true
		}
		v.changesMu.Unlock()

		if err != nil {
			v.pushChangesToast("保存定时任务失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			if editID != "" {
				v.pushChangesToast("已更新定时任务", state.ToastSuccess, 2500*time.Millisecond)
			} else {
				v.pushChangesToast("已创建定时任务", state.ToastSuccess, 2500*time.Millisecond)
			}
		}
		v.changesRev.Notify()
	}()
}

func (v *View) toggleSchedule(snap viewSnapshot, item api.SessionSchedule, nextEnabled bool) {
	if v.client == nil {
		return
	}
	key := snap.SessionKey
	prev := item.Enabled

	// Optimistic update
	v.changesMu.Lock()
	v.schedBusyID = item.ID
	list := append([]api.SessionSchedule(nil), v.schedulesBySession[key]...)
	for i := range list {
		if list[i].ID == item.ID {
			list[i].Enabled = nextEnabled
			break
		}
	}
	v.schedulesBySession[key] = list
	v.changesMu.Unlock()
	v.changesRev.Bump()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := v.client.UpdateSessionSchedule(ctx, item.ID, api.SessionSchedulePatch{
			Enabled: &nextEnabled,
		})
		v.changesMu.Lock()
		if v.schedBusyID == item.ID {
			v.schedBusyID = ""
		}
		cur := append([]api.SessionSchedule(nil), v.schedulesBySession[key]...)
		for i := range cur {
			if cur[i].ID == item.ID {
				if err != nil {
					cur[i].Enabled = prev
				} else if updated.ID != "" {
					cur[i] = updated
				}
				break
			}
		}
		v.schedulesBySession[key] = cur
		v.changesMu.Unlock()
		if err != nil {
			v.pushChangesToast("切换定时任务失败："+err.Error(), state.ToastError, 3*time.Second)
		}
		v.changesRev.Notify()
	}()
}

func (v *View) runScheduleNow(snap viewSnapshot, item api.SessionSchedule) {
	if v.client == nil {
		return
	}
	key := snap.SessionKey
	name := item.DisplayName()
	v.changesMu.Lock()
	v.schedBusyID = item.ID
	v.changesMu.Unlock()
	v.changesRev.Bump()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := v.client.RunSessionScheduleNow(ctx, item.ID)
		v.changesMu.Lock()
		if v.schedBusyID == item.ID {
			v.schedBusyID = ""
		}
		if err == nil && res.Schedule.ID != "" {
			cur := append([]api.SessionSchedule(nil), v.schedulesBySession[key]...)
			for i := range cur {
				if cur[i].ID == res.Schedule.ID {
					cur[i] = res.Schedule
					break
				}
			}
			v.schedulesBySession[key] = cur
		}
		v.changesMu.Unlock()
		if err != nil {
			v.pushChangesToast("立即运行失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.changesRev.Notify()
			return
		}
		switch res.Outcome {
		case "sent":
			v.pushChangesToast(fmt.Sprintf("已立即发送「%s」", name), state.ToastSuccess, 2500*time.Millisecond)
		case "queued":
			v.pushChangesToast(fmt.Sprintf("会话正忙，「%s」已加入待发队列", name), state.ToastInfo, 3*time.Second)
		case "skipped_busy":
			v.pushChangesToast("会话正在运行，按当前忙时策略已跳过", state.ToastWarning, 3*time.Second)
		case "skipped_offline":
			v.pushChangesToast("环境离线已跳过："+res.Detail, state.ToastWarning, 3*time.Second)
		case "":
			v.pushChangesToast(fmt.Sprintf("已触发「%s」", name), state.ToastSuccess, 2500*time.Millisecond)
		default:
			v.pushChangesToast("发送失败："+firstNonEmptyStr(res.Detail, res.Outcome), state.ToastError, 3500*time.Millisecond)
		}
		v.changesRev.Notify()
	}()
}

func (v *View) deleteSchedule(snap viewSnapshot, item api.SessionSchedule) {
	if v.client == nil {
		return
	}
	key := snap.SessionKey
	name := item.DisplayName()
	v.schedConfirmDeleteID = ""
	v.changesMu.Lock()
	v.schedBusyID = item.ID
	v.changesMu.Unlock()
	v.changesRev.Bump()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := v.client.DeleteSchedule(ctx, item.ID)
		v.changesMu.Lock()
		if v.schedBusyID == item.ID {
			v.schedBusyID = ""
		}
		if err == nil {
			cur := v.schedulesBySession[key]
			next := make([]api.SessionSchedule, 0, len(cur))
			for _, s := range cur {
				if s.ID != item.ID {
					next = append(next, s)
				}
			}
			v.schedulesBySession[key] = next
		}
		v.changesMu.Unlock()
		if err != nil {
			v.pushChangesToast("删除定时任务失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.changesRev.Notify()
			return
		}
		v.pushChangesToast(fmt.Sprintf("已删除定时任务「%s」", name), state.ToastSuccess, 2500*time.Millisecond)
		v.changesRev.Notify()
	}()
}

func (v *View) renderChangesEmptyCard(

	p theme.Palette,
	iconName, title, desc, actionLabel string,
	onAction func(),
) {
	ui.Column().
		Style(style.Width(style.Percent(100)), style.Padding(22, 16), style.Align(style.Center), style.Gap(8), style.Radius(10), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			ui.Box().Style(style.Width(36), style.Height(36), style.Radius(10), style.Background(p.WellBg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				svgIcon(iconName, 18, p.Muted)
			})
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.TextAlign(style.Center))
			if desc != "" {
				ui.Text(desc).Style(style.FontSize(11.5), style.LineHeight(1.5), style.TextColor(p.Muted), style.TextAlign(style.Center))
			}
			if actionLabel != "" && onAction != nil {
				btn := slimKeycap(p, false, 28, 12, 5, func() {
					ui.Text(actionLabel).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				btn.OnClick(func() {
					onAction()
				})
			}
		})
}

func renderMiniChip(text string, fg, bg style.Color) {
	ui.Box().
		Style(style.Padding(2, 6), style.Radius(5), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(text).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
		})
}

func renderMonoChip(text string, fg, bg style.Color) {
	ui.Box().
		Style(style.Padding(2, 6), style.Radius(5), style.Background(bg), style.NoShrink(true)).
		Children(func() {
			ui.Text(text).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
		})
}

func truncateRunesText(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func firstNonEmptyStr(vals ...string) string {
	for _, s := range vals {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}
