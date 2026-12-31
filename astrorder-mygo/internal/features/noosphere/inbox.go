package noosphere

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// InboxPage renders the native MyGo Action Inbox (RouteInbox), matching
// frontend/src/features/inbox/ActionInboxView.tsx 1:1:
//   - Clean centered 880px editorial column (Header + Quick-Add + Segmented Toolbar + Flat Card Stream)
//   - Default "全部" view strictly shows OPEN personal todos, OPEN meeting action items,
//     pinned patrol anomaly alerts, and pending agent approvals / decisions (NEVER done items
//     or normal recurring schedules!)
//   - Completed todos & completed meeting action items live exclusively under "已完成"
//     with muted styling and one-click "恢复未完成"
//   - Scheduled reminders & patrol tasks live exclusively under "定时提醒" (with enable/disable
//     toggle, run now, open session, delete), while patrol anomaly alerts also pin to "全部"
type InboxPage struct {
	store         *state.Store
	client        *api.Client
	onOpenSession func(agentID, sessionID string)

	loadSeq       atomic.Uint64
	initialLoaded atomic.Bool

	mu              sync.RWMutex
	loading         bool
	lastErr         string
	todos           []api.OfficeTodoItem
	openTodoCount   int
	meetingActions  []api.MeetingActionItem
	openMeetingCnt  int
	schedules       []api.SessionSchedule
	concierge       api.ConciergeLiveState
	preflights      []api.NoospherePreFlightPack
	clearNewTodoBuf bool

	// UI-thread-only form, filter & inline editor state
	activeFilter string // all | today | todo | meeting | schedule | approvals | done
	prioFilter   string // all | high | medium | low
	searchQuery  string

	newTodoText string
	newTodoPrio string // high | medium | low
	newTodoDue  string

	editingTodoID   string
	editTodoTextBuf string
	editTodoNoteBuf string
	editTodoDueBuf  string
	editTodoPrioBuf string

	editingMtgID    string
	editMtgTextBuf  string
	editMtgNoteBuf  string
	editMtgOwnerBuf string
	editMtgDueBuf   string
	editMtgPrioBuf  string

	calibratingKey  string // "todo:<id>" | "mtg:<id>"
	calibrationNote string
	expandedNotes   map[string]bool
}

// NewInboxPage constructs an Action Inbox page bound to store, client, and session-open callback.
func NewInboxPage(store *state.Store, client *api.Client, onOpenSession func(agentID, sessionID string)) *InboxPage {
	return &InboxPage{
		store:         store,
		client:        client,
		onOpenSession: onOpenSession,
		activeFilter:  "all",
		prioFilter:    "all",
		newTodoPrio:   "medium",
		expandedNotes: make(map[string]bool),
	}
}

type inboxSnapshot struct {
	dark             bool
	loading          bool
	lastErr          string
	todos            []api.OfficeTodoItem
	meetingActions   []api.MeetingActionItem
	schedules        []api.SessionSchedule
	approvals        []api.Approval
	decisions        []api.ConciergePendingDecision
	preflights       []api.NoospherePreFlightPack
	runningSessions  int
	sessionTitles    map[string]string
	projectNames     map[string]string
	meetingsEnabled  bool
	noosphereEnabled bool
	avatarEnabled    bool
}

func (p *InboxPage) snapshot() inboxSnapshot {
	snap := inboxSnapshot{
		meetingsEnabled:  true,
		noosphereEnabled: true,
		avatarEnabled:    true,
	}
	if p.store != nil {
		snap.meetingsEnabled = p.store.IsPluginEnabled("workspace-meetings")
		snap.noosphereEnabled = p.store.IsPluginEnabled("workspace-noosphere")
		snap.avatarEnabled = snap.noosphereEnabled && p.store.IsPluginEnabled("workspace-noosphere-avatar")

		p.store.Read(func(st *state.State) {
			snap.dark = st.Dark
			snap.sessionTitles = make(map[string]string, len(st.Sessions))
			for k, sess := range st.Sessions {
				if strings.TrimSpace(sess.Title) != "" {
					snap.sessionTitles[k] = strings.TrimSpace(sess.Title)
				}
				// Match attention_island.go: strictly exclude archived/ephemeral/hidden background sessions.
				if sess.Archived || state.IsHiddenRailSession(sess) {
					continue
				}
				if sess.Status == "running" {
					snap.runningSessions++
				}
			}
			snap.projectNames = make(map[string]string, len(st.Projects)*2)
			for _, proj := range st.Projects {
				label := strings.TrimSpace(proj.ProjectName)
				if label == "" {
					label = strings.TrimSpace(proj.Workspace)
				}
				if label == "" {
					label = strings.TrimSpace(proj.ProjectID)
				}
				if proj.ProjectID != "" && label != "" {
					snap.projectNames[proj.ProjectID] = label
				}
				if proj.Workspace != "" && label != "" {
					snap.projectNames[proj.Workspace] = label
				}
			}
			for _, ap := range st.Approvals {
				if ap.State == "" || ap.State == "pending" {
					snap.approvals = append(snap.approvals, ap)
				}
			}
		})
		sort.Slice(snap.approvals, func(i, j int) bool {
			return snap.approvals[i].ID < snap.approvals[j].ID
		})
	}

	p.mu.RLock()
	snap.loading = p.loading
	snap.lastErr = p.lastErr
	snap.todos = append([]api.OfficeTodoItem(nil), p.todos...)
	snap.meetingActions = append([]api.MeetingActionItem(nil), p.meetingActions...)
	snap.schedules = append([]api.SessionSchedule(nil), p.schedules...)
	snap.decisions = append([]api.ConciergePendingDecision(nil), p.concierge.PendingDecisions...)
	snap.preflights = append([]api.NoospherePreFlightPack(nil), p.preflights...)
	p.mu.RUnlock()
	return snap
}

func (p *InboxPage) notifyUI(svc ui.Services) {
	if p.store != nil {
		p.store.Update(func(st *state.State) {})
	}
	svc.Invalidate()
}

func (p *InboxPage) syncPendingBadge() {
	if p.store == nil {
		return
	}
	p.mu.RLock()
	openTodos := 0
	for _, td := range p.todos {
		if td.Status != "done" {
			openTodos++
		}
	}
	openMtgs := 0
	for _, act := range p.meetingActions {
		if act.Status != "done" {
			openMtgs++
		}
	}
	p.mu.RUnlock()
	p.store.Update(func(st *state.State) {
		st.PendingInboxCount = openTodos + openMtgs
	})
}

// Refresh reloads todos, meeting action items, scheduled tasks, concierge decisions, and preflights.
func (p *InboxPage) Refresh() {
	p.fetchAll(ui.Services{})
}

func (p *InboxPage) fetchAll(svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.loadSeq.Add(1)
	meetingsOn := p.store == nil || p.store.IsPluginEnabled("workspace-meetings")
	noosphereOn := p.store == nil || p.store.IsPluginEnabled("workspace-noosphere")
	avatarOn := noosphereOn && (p.store == nil || p.store.IsPluginEnabled("workspace-noosphere-avatar"))

	p.mu.Lock()
	p.loading = true
	p.lastErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		var (
			wg      sync.WaitGroup
			todos   []api.OfficeTodoItem
			openCnt int
			tErr    error

			mtgs      []api.MeetingActionItem
			openMtgs  int
			mErr      error
			mFetched  bool
			scheds    []api.SessionSchedule
			sErr      error
			cs        api.ConciergeLiveState
			cErr      error
			cFetched  bool
			pfs       api.NoospherePreFlightListResponse
			pfErr     error
			pfFetched bool
		)

		wg.Add(2)
		go func() {
			defer wg.Done()
			todos, openCnt, tErr = p.client.ListTodos(ctx)
		}()
		go func() {
			defer wg.Done()
			scheds, sErr = p.client.ListAllSchedules(ctx)
		}()
		if meetingsOn {
			mFetched = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				mtgs, openMtgs, mErr = p.client.ListMeetingActionItems(ctx, "all")
			}()
		}
		if avatarOn {
			cFetched = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				cs, cErr = p.client.GetConciergeState(ctx)
			}()
		}
		if noosphereOn {
			pfFetched = true
			wg.Add(1)
			go func() {
				defer wg.Done()
				pfs, pfErr = p.client.ListNoospherePreFlights(ctx, "", "pending", 20)
			}()
		}
		wg.Wait()

		if p.loadSeq.Load() != seq {
			return
		}

		p.mu.Lock()
		p.loading = false
		if tErr == nil {
			p.todos = todos
			p.openTodoCount = openCnt
		} else {
			p.lastErr = "加载待办失败: " + tErr.Error()
			if p.store != nil {
				p.store.PushToast(p.lastErr, state.ToastError, 3*time.Second)
			}
		}
		if mFetched {
			if mErr == nil {
				p.meetingActions = mtgs
				p.openMeetingCnt = openMtgs
			}
		} else {
			p.meetingActions = nil
			p.openMeetingCnt = 0
		}
		if sErr == nil {
			p.schedules = scheds
		}
		if cFetched {
			if cErr == nil {
				p.concierge = cs
			}
		} else {
			p.concierge = api.ConciergeLiveState{}
		}
		if pfFetched {
			if pfErr == nil {
				p.preflights = pfs.Items
			}
		} else {
			p.preflights = nil
		}
		p.mu.Unlock()

		if tErr == nil || (mFetched && mErr == nil) {
			p.syncPendingBadge()
		}
		p.notifyUI(svc)
	}()
}

// View renders the complete Braun ET66 Action Inbox workbench matching ActionInboxView.tsx.
func (p *InboxPage) View(c *ui.Context) {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.clearNewTodoBuf {
		p.clearNewTodoBuf = false
		p.newTodoText = ""
		p.newTodoDue = ""
	}
	p.mu.Unlock()

	snap := p.snapshot()
	pal := theme.For(snap.dark)
	svc := c.Services()

	if canFetchClient(p.client) && p.initialLoaded.CompareAndSwap(false, true) {
		p.fetchAll(svc)
	}

	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	// Partition open vs done todos & meeting action items (strict 1:1 with ActionInboxView.tsx).
	var openTodos, doneTodos []api.OfficeTodoItem
	for _, td := range snap.todos {
		if td.Status == "done" {
			doneTodos = append(doneTodos, td)
		} else {
			openTodos = append(openTodos, td)
		}
	}
	var openMeetings, doneMeetings []api.MeetingActionItem
	for _, act := range snap.meetingActions {
		if act.Status == "done" {
			doneMeetings = append(doneMeetings, act)
		} else {
			openMeetings = append(openMeetings, act)
		}
	}

	// Active schedules (exclude archived-session schedules matching useActionInbox.ts).
	var activeSchedules []api.SessionSchedule
	var patrolAlertSchedules []api.SessionSchedule
	enabledScheduleCount := 0
	for _, sch := range snap.schedules {
		if sch.SessionArchived {
			continue
		}
		activeSchedules = append(activeSchedules, sch)
		if sch.Enabled {
			enabledScheduleCount++
		}
		if isPatrolAlertSchedule(sch) {
			patrolAlertSchedules = append(patrolAlertSchedules, sch)
		}
	}

	// Today / Overdue / High-priority count (matching ActionInboxView.tsx:263-267).
	todayCount := 0
	for _, td := range openTodos {
		if isInboxTodayOrHigh(td.DueDate, td.Priority, now) {
			todayCount++
		}
	}
	for _, act := range openMeetings {
		if isInboxTodayOrHigh(act.DueDate, act.Priority, now) {
			todayCount++
		}
	}

	pendingPFCount := 0
	for _, pf := range snap.preflights {
		if pf.Status == "" || pf.Status == "pending" {
			pendingPFCount++
		}
	}
	triageTotal := len(snap.approvals) + len(snap.decisions) + pendingPFCount
	// "全部" count = open personal todos + open meeting action items + pending approvals/decisions + patrol alerts.
	// NEVER includes completed items or normal recurring schedules!
	allCount := len(openTodos) + len(openMeetings) + triageTotal + len(patrolAlertSchedules)
	doneCount := len(doneTodos) + len(doneMeetings)

	if p.activeFilter == "meeting" && !snap.meetingsEnabled && len(snap.meetingActions) == 0 {
		p.activeFilter = "all"
	}

	searchQ := strings.ToLower(strings.TrimSpace(p.searchQuery))

	matchesSearchAndPrio := func(text, extra, prio string) bool {
		effPrio := strings.ToLower(strings.TrimSpace(prio))
		if effPrio == "" {
			effPrio = "medium"
		}
		if p.prioFilter != "all" && effPrio != p.prioFilter {
			return false
		}
		if searchQ == "" {
			return true
		}
		return strings.Contains(strings.ToLower(text), searchQ) ||
			strings.Contains(strings.ToLower(extra), searchQ)
	}

	projectLabel := func(key string) string {
		if key == "" {
			return ""
		}
		if lbl := snap.projectNames[key]; lbl != "" {
			return lbl
		}
		return key
	}

	// Build strictly-scoped visible slices per active filter (1:1 ActionInboxView.tsx:324-398).
	var visiblePatrolAlerts []api.SessionSchedule
	if p.activeFilter == "all" {
		for _, sch := range patrolAlertSchedules {
			if searchQ != "" {
				hay := strings.ToLower(sch.DisplayName() + " " + sch.LastPatrolSummary + " " + sch.Prompt + " " + sch.SessionTitle)
				if !strings.Contains(hay, searchQ) {
					continue
				}
			}
			visiblePatrolAlerts = append(visiblePatrolAlerts, sch)
		}
	}

	var visibleOpenTodos []api.OfficeTodoItem
	if p.activeFilter == "all" || p.activeFilter == "today" || p.activeFilter == "todo" {
		for _, td := range openTodos {
			if p.activeFilter == "today" && !isInboxTodayOrHigh(td.DueDate, td.Priority, now) {
				continue
			}
			extra := td.Note + " " + projectLabel(td.ProjectKey) + " " + td.Owner
			if !matchesSearchAndPrio(td.Text, extra, td.Priority) {
				continue
			}
			visibleOpenTodos = append(visibleOpenTodos, td)
		}
	}

	var visibleOpenMeetings []api.MeetingActionItem
	if p.activeFilter == "all" || p.activeFilter == "today" || p.activeFilter == "meeting" {
		for _, act := range openMeetings {
			if p.activeFilter == "today" && !isInboxTodayOrHigh(act.DueDate, act.Priority, now) {
				continue
			}
			extra := act.Note + " " + act.MeetingTitle + " " + act.Owner + " " + projectLabel(act.ProjectKey)
			if !matchesSearchAndPrio(act.Text, extra, act.Priority) {
				continue
			}
			visibleOpenMeetings = append(visibleOpenMeetings, act)
		}
	}

	var visibleApprovals []api.Approval
	var visibleDecisions []api.ConciergePendingDecision
	var visiblePreFlights []api.NoospherePreFlightPack
	if p.activeFilter == "all" || p.activeFilter == "approvals" {
		for _, ap := range snap.approvals {
			if searchQ != "" && !strings.Contains(strings.ToLower(ap.Title+" "+ap.Detail+" "+ap.AgentID), searchQ) {
				continue
			}
			visibleApprovals = append(visibleApprovals, ap)
		}
		for _, d := range snap.decisions {
			if searchQ != "" && !strings.Contains(strings.ToLower(d.Title+" "+d.Summary+" "+d.Detail+" "+d.RealmName), searchQ) {
				continue
			}
			visibleDecisions = append(visibleDecisions, d)
		}
		for _, pf := range snap.preflights {
			if pf.Status != "" && pf.Status != "pending" {
				continue
			}
			if searchQ != "" && !strings.Contains(strings.ToLower(pf.Title+" "+pf.Summary), searchQ) {
				continue
			}
			visiblePreFlights = append(visiblePreFlights, pf)
		}
	}

	var visibleSchedules []api.SessionSchedule
	if p.activeFilter == "schedule" {
		sorted := sortSchedulesForInbox(activeSchedules)
		for _, sch := range sorted {
			if searchQ != "" {
				hay := strings.ToLower(sch.DisplayName() + " " + sch.Prompt + " " + sch.EffectiveCron() + " " + sch.SessionTitle + " " + sch.LastPatrolSummary)
				if !strings.Contains(hay, searchQ) {
					continue
				}
			}
			visibleSchedules = append(visibleSchedules, sch)
		}
	}

	var visibleDoneTodos []api.OfficeTodoItem
	var visibleDoneMeetings []api.MeetingActionItem
	if p.activeFilter == "done" {
		for _, td := range doneTodos {
			extra := td.Note + " " + projectLabel(td.ProjectKey) + " " + td.Owner
			if !matchesSearchAndPrio(td.Text, extra, td.Priority) {
				continue
			}
			visibleDoneTodos = append(visibleDoneTodos, td)
		}
		for _, act := range doneMeetings {
			extra := act.Note + " " + act.MeetingTitle + " " + act.Owner + " " + projectLabel(act.ProjectKey)
			if !matchesSearchAndPrio(act.Text, extra, act.Priority) {
				continue
			}
			visibleDoneMeetings = append(visibleDoneMeetings, act)
		}
	}

	isEmptyView := len(visiblePatrolAlerts) == 0 &&
		len(visibleOpenTodos) == 0 &&
		len(visibleOpenMeetings) == 0 &&
		len(visibleApprovals) == 0 &&
		len(visibleDecisions) == 0 &&
		len(visiblePreFlights) == 0 &&
		len(visibleSchedules) == 0 &&
		len(visibleDoneTodos) == 0 &&
		len(visibleDoneMeetings) == 0

	ui.Column(c).
		Key("action-inbox-root").
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			ui.Scroll(c).Key("inbox-scroll").Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 28, 44, 28).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(880).Gap(14).Children(func() {
						// 1. Editorial Page Header (1:1 ActionInboxView.tsx .action-inbox-header)
						p.renderHeader(c, pal, snap, allCount, svc)

						// 2. Quick-Add Personal Todo Bar (1:1 ActionInboxView.tsx .action-inbox-add-bar)
						p.renderQuickAddBar(c, pal, svc)

						// 3. Toolbar: Segmented Filter Tabs + Search + Priority Filter
						tabs := []struct {
							id, lbl string
							cnt     int
						}{
							{"all", "全部", allCount},
							{"today", "今天 / 逾期", todayCount},
							{"todo", "个人待办", len(openTodos)},
						}
						if snap.meetingsEnabled || len(snap.meetingActions) > 0 {
							tabs = append(tabs, struct {
								id, lbl string
								cnt     int
							}{"meeting", "会议行动项", len(openMeetings)})
						}
						tabs = append(tabs,
							struct {
								id, lbl string
								cnt     int
							}{"schedule", "定时提醒", enabledScheduleCount},
							struct {
								id, lbl string
								cnt     int
							}{"approvals", "待审批与决策", triageTotal},
							struct {
								id, lbl string
								cnt     int
							}{"done", "已完成", doneCount},
						)
						p.renderToolbar(c, pal, tabs)

						// 4. Schedule Sub-header Banner (ONLY on "定时提醒" tab)
						if p.activeFilter == "schedule" {
							ui.Row(c).
								Key("inbox-schedule-banner").
								FillWidth().
								Padding(10, 14).
								Radius(10).
								Background(pal.WellBg.Alpha(0.65)).
								Border(1, pal.Border).
								AlignItems(ui.Center).
								Justify(ui.SpaceBetween).
								Gap(10).
								Wrap().
								Children(func() {
									ui.Column(c).Gap(2).Grow(1).MinWidth(0).Children(func() {
										ui.Text(c, "定时提醒与巡检").FontSize(13).FontWeight(650).TextColor(pal.Ink).SingleLine()
										ui.Text(c, "巡检正常静默归档，异常自动置顶强提醒；可在任意会话右侧「定时任务」面板创建新提醒。").FontSize(11.5).TextColor(pal.Muted)
									})
								})
						}

						// 5. Flat Card Stream OR Clean Unified Empty State
						if isEmptyView {
							p.renderEmptyState(c, pal, snap.runningSessions)
							return
						}

						ui.Column(c).Key("inbox-list").FillWidth().Gap(8).Children(func() {
							// 5a. Pinned Patrol Anomaly Alerts (at top of "全部" tab)
							for _, sch := range visiblePatrolAlerts {
								p.renderPinnedPatrolAlertCard(c, pal, sch)
							}

							// 5b. Open Personal Todos (all / today / todo)
							for _, td := range visibleOpenTodos {
								p.renderOpenTodoCard(c, pal, snap, td, now, projectLabel(td.ProjectKey), svc)
							}

							// 5c. Open Meeting Action Items (all / today / meeting)
							for _, act := range visibleOpenMeetings {
								p.renderOpenMeetingActionCard(c, pal, snap, act, now, projectLabel(act.ProjectKey), svc)
							}

							// 5d. Pending Approvals, Concierge Decisions, & Noosphere PreFlights (all / approvals)
							for _, ap := range visibleApprovals {
								p.renderApprovalCard(c, pal, ap, svc)
							}
							for _, d := range visibleDecisions {
								p.renderConciergeDecisionCard(c, pal, d, svc)
							}
							for _, pf := range visiblePreFlights {
								p.renderPreFlightCard(c, pal, pf, svc)
							}

							// 5e. Scheduled Tasks (ONLY on "定时提醒" tab)
							for _, sch := range visibleSchedules {
								p.renderScheduleCard(c, pal, sch, svc)
							}

							// 5f. Completed Items (ONLY on "已完成" tab)
							for _, td := range visibleDoneTodos {
								p.renderDoneTodoCard(c, pal, snap, td, projectLabel(td.ProjectKey), svc)
							}
							for _, act := range visibleDoneMeetings {
								p.renderDoneMeetingActionCard(c, pal, snap, act, projectLabel(act.ProjectKey), svc)
							}
						})
					})
				})
			})
		})
}

func (p *InboxPage) renderHeader(c *ui.Context, pal theme.Palette, snap inboxSnapshot, allCount int, svc ui.Services) {
	ui.Row(c).
		Key("inbox-header").
		FillWidth().
		AlignItems(ui.Start).
		Justify(ui.SpaceBetween).
		Gap(14).
		Wrap().
		Role(ui.RoleRegion).
		Label("行动收件箱顶栏").
		Children(func() {
			ui.Column(c).Gap(4).Grow(1).MinWidth(220).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if bmp := theme.UIIconBitmap("inbox"); bmp != nil {
						ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain).Shrink(0)
					} else if ic := theme.Icon("tasks"); ic != nil {
						ui.Icon(c, ic).FontSize(18).TextColor(pal.Ink).Shrink(0)
					}
					ui.Text(c, "待办与决策中心").FontSize(19.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if allCount > 0 {
						ui.Box(c).
							Padding(2, 8).
							Radius(99).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Shrink(0).
							Children(func() {
								ui.Text(c, fmt.Sprintf("%d", allCount)).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Ink).SingleLine()
							})
					}
				})
				ui.Text(c, "聚合个人待办、会议行动项、定时提醒与跨会话待审批及待决策。").FontSize(12).TextColor(pal.Muted)
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if snap.runningSessions > 0 {
					ui.Row(c).
						Padding(4, 10).
						Gap(5).
						Radius(99).
						Background(pal.WellBg).
						Border(1, pal.Border).
						AlignItems(ui.Center).
						Shrink(0).
						Children(func() {
							if ic := theme.Icon("bolt"); ic != nil {
								ui.Icon(c, ic).FontSize(12).TextColor(pal.Orange).Shrink(0)
							}
							ui.Text(c, fmt.Sprintf("%d 个后台运行中", snap.runningSessions)).FontSize(11.5).FontWeight(550).TextColor(pal.Ink).SingleLine()
						})
				}
				if snap.loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := braunBtn(c, pal, "inbox-refresh", "refresh", "刷新", toneNeutral, 28)
				if refBtn.Clicked() {
					p.fetchAll(svc)
				}
			})
		})
}

func (p *InboxPage) renderQuickAddBar(c *ui.Context, pal theme.Palette, svc ui.Services) {
	ui.Row(c).
		Key("inbox-todo-quick-add").
		FillWidth().
		Padding(7, 10).
		Radius(11).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Gap(8).
		AlignItems(ui.Center).
		Wrap().
		Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(c, ic).FontSize(14).TextColor(pal.Subtle).Shrink(0)
			}
			in := ui.TextInput(c.Key("todo-new-text"), &p.newTodoText).
				Placeholder("输入待办事项，按 Enter 快速添加…").
				PlaceholderColor(pal.Subtle).
				Label("新增个人待办").
				Height(28).
				Padding(0, 6).
				Background(pal.CardBg).
				Border(0, ui.Color{}).
				FontSize(13).
				TextColor(pal.Ink).
				Grow(1).
				MinWidth(200)

			ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
				for _, pr := range []struct{ id, lbl string }{
					{"high", "高"},
					{"medium", "中"},
					{"low", "低"},
				} {
					btn := braunFilterPill(c, pal, "todo-new-prio-"+pr.id, pr.lbl, p.newTodoPrio == pr.id)
					if btn.Clicked() {
						p.newTodoPrio = pr.id
					}
				}
			})

			ui.TextInput(c.Key("todo-new-due"), &p.newTodoDue).
				Placeholder("YYYY-MM-DD").
				PlaceholderColor(pal.Subtle).
				Label("待办截止日期").
				Width(112).
				Height(28).
				Padding(0, 8).
				Radius(7).
				Background(pal.WellBg).
				Border(1, pal.Border).
				FontSize(11.5).
				TextColor(pal.Ink)

			addBtn := braunBtn(c, pal, "todo-add-btn", "", "添加", tonePrimary, 28)
			if addBtn.Clicked() || in.Submitted() {
				txt := strings.TrimSpace(p.newTodoText)
				if txt != "" {
					p.createTodo(api.OfficeTodoItem{
						Text:     txt,
						Status:   "open",
						Priority: p.newTodoPrio,
						DueDate:  strings.TrimSpace(p.newTodoDue),
					}, svc)
				}
			}
		})
}

func (p *InboxPage) renderToolbar(c *ui.Context, pal theme.Palette, tabs []struct {
	id, lbl string
	cnt     int
}) {
	ui.Column(c).
		Key("inbox-toolbar").
		FillWidth().
		Padding(0, 0, 10, 0).
		Gap(8).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
				// Braun segmented filter trough (1:1 .action-inbox-filters)
				trough := ui.Row(c).Padding(3, 3).Gap(2).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Wrap().Shrink(0)
				if !pal.Dark {
					trough.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.06))
				}
				trough.Children(func() {
					for _, f := range tabs {
						active := p.activeFilter == f.id
						lbl := f.lbl
						if f.cnt > 0 {
							lbl = fmt.Sprintf("%s (%d)", f.lbl, f.cnt)
						}
						btn := braunFilterPill(c, pal, "inbox-flt-"+f.id, lbl, active)
						if btn.Clicked() {
							p.activeFilter = f.id
						}
					}
				})

				// Right: compact search + priority filter
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Row(c).
						Height(28).
						Padding(0, 8).
						Gap(5).
						Radius(7).
						Background(pal.CardBg).
						Border(1, pal.Border).
						AlignItems(ui.Center).
						Children(func() {
							if ic := theme.Icon("search"); ic != nil {
								ui.Icon(c, ic).FontSize(12).TextColor(pal.Subtle).Shrink(0)
							}
							ui.TextInput(c.Key("inbox-search-in"), &p.searchQuery).
								Placeholder("搜索…").
								PlaceholderColor(pal.Subtle).
								Label("搜索待办").
								Width(124).
								Height(24).
								Background(pal.CardBg).
								Border(0, ui.Color{}).
								FontSize(12).
								TextColor(pal.Ink)
							if p.searchQuery != "" {
								clr := ui.ButtonBase(c.Key("inbox-search-clear")).
									Size(18, 18).
									Center().
									Radius(4).
									Cursor(ui.CursorPointer).
									Label("清空搜索")
								if clr.Hovered() {
									clr.Background(pal.WellBg)
								}
								clr.Children(func() {
									if ic := theme.Icon("x"); ic != nil {
										ui.Icon(c, ic).FontSize(11).TextColor(pal.Muted)
									}
								})
								if clr.Clicked() {
									p.searchQuery = ""
								}
							}
						})

					if p.activeFilter != "schedule" && p.activeFilter != "approvals" {
						ui.Row(c).Padding(2, 2).Gap(1).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
							for _, pf := range []struct{ id, lbl string }{
								{"all", "全部"},
								{"high", "高"},
								{"medium", "中"},
								{"low", "低"},
							} {
								btn := braunFilterPill(c, pal, "todo-prio-flt-"+pf.id, pf.lbl, p.prioFilter == pf.id)
								if btn.Clicked() {
									p.prioFilter = pf.id
								}
							}
						})
					}
				})
			})
		})
}

func (p *InboxPage) renderEmptyState(c *ui.Context, pal theme.Palette, runningSessions int) {
	title := "当前分类暂无条目"
	if p.activeFilter == "all" {
		title = "全部处理完毕"
	}
	subtitle := "没有待办事项、未完成会议行动项或待确认请求。"
	switch p.activeFilter {
	case "done":
		subtitle = "还没有已完成的待办或会议行动项记录。"
	case "schedule":
		subtitle = "暂无定时提醒，在任意会话右侧的「定时任务」面板即可快速创建。"
	case "today":
		subtitle = "今天及高优先级待办均已清零。"
	case "meeting":
		subtitle = "当前没有未完成的会议行动项。"
	case "approvals":
		subtitle = "所有智能体权限审批与识海待决事项均已处理完毕。"
	default:
		if runningSessions > 0 {
			subtitle = fmt.Sprintf("目前没有待你处理的事项，另有 %d 个任务正在后台执行。", runningSessions)
		}
	}

	ui.Column(c).
		Key("inbox-empty-state").
		FillWidth().
		Padding(36, 20).
		Gap(8).
		Center().
		Radius(12).
		Background(pal.WellBg.Alpha(0.5)).
		Border(1, pal.Border).
		Children(func() {
			ui.Box(c).
				Size(42, 42).
				Radius(21).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(c, ic).FontSize(20).TextColor(pal.Ink)
					}
				})
			ui.Text(c, title).FontSize(14.5).FontWeight(650).TextColor(pal.Ink)
			ui.Text(c, subtitle).FontSize(12.5).TextColor(pal.Muted)
		})
}

// inboxItemCard renders a flat clean Braun ET66 item card matching .action-inbox-card.
func inboxItemCard(c *ui.Context, pal theme.Palette, key string, accent ui.Color, bg ui.Color, border ui.Color, fn func()) {
	if bg.A == 0 {
		bg = pal.CardBg
	}
	if border.A == 0 {
		border = pal.Border
	}
	padLeft := float32(14)
	if accent.A > 0 {
		padLeft = 16
	}
	el := ui.Column(c)
	if key != "" {
		el.Key(key)
	}
	el.FillWidth().
		Radius(10).
		Background(bg).
		Border(1, border).
		Padding(11, 14, 11, padLeft).
		Gap(7).
		Children(func() {
			if accent.A > 0 {
				ui.Box(c).
					Absolute().
					Left(0).
					Top(0).
					Bottom(0).
					Width(3).
					Radius(10, 0, 0, 10).
					Background(accent)
			}
			fn()
		})
}

func (p *InboxPage) renderPinnedPatrolAlertCard(c *ui.Context, pal theme.Palette, sch api.SessionSchedule) {
	name := sch.DisplayName()
	if name == "" {
		name = "定时巡检"
	}
	summary := strings.TrimSpace(sch.LastPatrolSummary)
	if summary == "" {
		summary = strings.TrimSpace(sch.LastError)
	}
	if summary == "" {
		summary = strings.TrimSpace(sch.Prompt)
	}
	inboxItemCard(c, pal, "patrol-alert-"+sch.ID, pal.Red, pal.RedSoft.Alpha(0.35), pal.Red.Alpha(0.42), func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Grow(1).MinWidth(0).Children(func() {
				if ic := theme.Icon("alert-triangle"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(pal.Red).Shrink(0)
				}
				ui.Text(c, name).FontSize(13.5).FontWeight(650).TextColor(pal.Ink)
				braunBadge(c, "巡检异常", pal.SubmitInk, pal.Red)
				if cad := formatScheduleCadence(sch); cad != "" {
					braunBadge(c, cad, pal.Red, pal.RedSoft)
				}
				if sch.SessionTitle != "" {
					braunBadge(c, sch.SessionTitle, pal.Muted, pal.WellBg)
				}
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if sch.LastRunAt != "" {
					ui.Text(c, formatCompactTime(sch.LastRunAt)).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine()
				}
				if sch.AgentID != "" && sch.SessionID != "" {
					btn := braunBtn(c, pal, "patrol-open-"+sch.ID, "chat", "进入排查", toneDanger, 26)
					if btn.Clicked() {
						p.openSession(sch.AgentID, sch.SessionID)
					}
				}
			})
		})
		if summary != "" {
			ui.Box(c).FillWidth().Padding(6, 9).Radius(7).Background(pal.RedSoft.Alpha(0.7)).Children(func() {
				ui.Text(c, truncateRunes(summary, 220)).FontSize(12).FontWeight(550).TextColor(pal.Red)
			})
		}
	})
}

func (p *InboxPage) renderOpenTodoCard(c *ui.Context, pal theme.Palette, snap inboxSnapshot, td api.OfficeTodoItem, now time.Time, projLabel string, svc ui.Services) {
	overdue := isOverdueDate(td.DueDate, now)
	var acc ui.Color
	if overdue {
		acc = pal.Red
	} else if strings.EqualFold(td.Priority, "high") {
		acc = pal.Orange
	}
	calKey := "todo:" + td.ID

	inboxItemCard(c, pal, "todo-row-"+td.ID, acc, ui.Color{}, ui.Color{}, func() {
		if p.editingTodoID == td.ID {
			p.renderTodoInlineEditor(c, pal, td, svc)
			return
		}

		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
			// Circular completion checkbox
			chk := ui.ButtonBase(c.Key("todo-chk-"+td.ID)).
				Size(19, 19).
				Margin(2, 0, 0, 0).
				Center().
				Radius(10).
				Cursor(ui.CursorPointer).
				Label("完成待办 " + td.Text).
				Shrink(0)
			if chk.Hovered() {
				chk.Background(pal.EmeraldSoft).Border(1.5, pal.Emerald)
			} else {
				chk.Background(pal.CardBg).Border(1.5, pal.BorderStrong)
			}
			if chk.Clicked() {
				nextStatus := "done"
				p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &nextStatus}, svc)
			}

			// Main column: Title -> Clamped Note -> Metadata chips
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, td.Text).FontSize(13.5).FontWeight(580).TextColor(pal.Ink)
				if strings.TrimSpace(td.Note) != "" {
					p.renderExpandableNote(c, pal, "todo-note-"+td.ID, td.Note)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					// Priority chip (click to cycle high -> medium -> low)
					fg, bg := priorityColors(pal, td.Priority)
					prioBtn := ui.ButtonBase(c.Key("todo-prio-"+td.ID)).
						Padding(2, 7).
						Radius(99).
						Background(bg).
						Cursor(ui.CursorPointer).
						Label("切换优先级 " + td.ID).
						Shrink(0)
					prioBtn.Children(func() {
						ui.Text(c, priorityLabel(td.Priority)+"优先级").FontSize(10.5).FontWeight(620).TextColor(fg).SingleLine()
					})
					if prioBtn.Clicked() {
						nextP := nextPriority(td.Priority)
						p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Priority: &nextP}, svc)
					}

					if td.DueDate != "" {
						dueLbl := td.DueDate
						dueFg, dueBg := pal.Muted, pal.WellBg
						if overdue {
							dueLbl = "已逾期 " + td.DueDate
							dueFg, dueBg = pal.Red, pal.RedSoft
						} else if isTodayDate(td.DueDate, now) {
							dueLbl = "今天 " + td.DueDate
							dueFg, dueBg = pal.Orange, pal.OrangeSoft
						}
						braunMonoBadge(c, dueLbl, dueFg, dueBg)
					}
					if recLbl := formatRecurrenceLabel(td.Recurrence); recLbl != "" {
						braunBadge(c, recLbl, pal.Violet, pal.VioletSoft)
					}
					if td.ReminderAt != "" {
						remFg, remBg := pal.Orange, pal.OrangeSoft
						if td.ReminderSentAt != "" {
							remFg, remBg = pal.Subtle, pal.WellBg
						}
						braunMonoBadge(c, "提醒 "+formatCompactTime(td.ReminderAt), remFg, remBg)
					}
					if projLabel != "" {
						braunBadge(c, projLabel, pal.Muted, pal.WellBg)
					}
					if td.Owner != "" {
						braunBadge(c, td.Owner, pal.Blue, pal.BlueSoft)
					}
					if decLbl := formatDecisionCalibrationLabel(td.LastDecision); decLbl != "" {
						braunBadge(c, decLbl, pal.Violet, pal.VioletSoft)
					}
					if aid, sid, ok := parseScopeSessionKey(td.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[td.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(c, pal, "todo-sess-"+td.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						if jumpBtn.Clicked() {
							p.openSession(aid, sid)
						}
					}
				})
			})

			// Right compact action buttons
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				calTone := toneGhost
				if p.calibratingKey == calKey {
					calTone = toneAccentSoft
				}
				calBtn := braunBtn(c, pal, "todo-cal-"+td.ID, "shield-check", "", calTone, 24).
					Tooltip("决策校准反馈").
					Label("决策校准 " + td.Text)
				if calBtn.Clicked() {
					if p.calibratingKey == calKey {
						p.calibratingKey = ""
						p.calibrationNote = ""
					} else {
						p.calibratingKey = calKey
						p.calibrationNote = ""
					}
				}
				editBtn := braunBtn(c, pal, "todo-edit-"+td.ID, "edit", "", toneGhost, 24).
					Tooltip("编辑待办").
					Label("编辑待办 " + td.Text)
				if editBtn.Clicked() {
					p.editingMtgID = ""
					p.editingTodoID = td.ID
					p.editTodoTextBuf = td.Text
					p.editTodoNoteBuf = td.Note
					p.editTodoDueBuf = td.DueDate
					p.editTodoPrioBuf = normalizePrio(td.Priority)
				}
				delBtn := braunBtn(c, pal, "todo-del-"+td.ID, "trash", "", toneGhost, 24).
					Tooltip("删除待办").
					Label("删除待办 " + td.Text)
				if delBtn.Clicked() {
					p.deleteTodo(td.ID, svc)
				}
			})
		})

		if p.calibratingKey == calKey {
			p.renderCalibrationTray(c, pal, calKey, func(decision string) {
				note := strings.TrimSpace(p.calibrationNote)
				p.calibratingKey = ""
				p.calibrationNote = ""
				p.submitTodoFeedback(td.ID, decision, note, svc)
			})
		}
	})
}

func (p *InboxPage) renderTodoInlineEditor(c *ui.Context, pal theme.Palette, td api.OfficeTodoItem, svc ui.Services) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		braunInput(c, pal, "todo-edit-text-"+td.ID, &p.editTodoTextBuf, "待办标题").FillWidth()
		braunTextArea(c, pal, "todo-edit-note-"+td.ID, &p.editTodoNoteBuf, "详情 / 备注（可选）", 62)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					for _, pr := range []struct{ id, lbl string }{
						{"high", "高"},
						{"medium", "中"},
						{"low", "低"},
					} {
						btn := braunFilterPill(c, pal, "todo-edit-prio-"+td.ID+"-"+pr.id, pr.lbl, p.editTodoPrioBuf == pr.id)
						if btn.Clicked() {
							p.editTodoPrioBuf = pr.id
						}
					}
				})
				braunInput(c, pal, "todo-edit-due-"+td.ID, &p.editTodoDueBuf, "截止 YYYY-MM-DD").Width(136)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				cancel := braunBtn(c, pal, "todo-edit-cancel-"+td.ID, "", "取消", toneNeutral, 26)
				if cancel.Clicked() {
					p.editingTodoID = ""
				}
				save := braunBtn(c, pal, "todo-edit-save-"+td.ID, "check", "保存", tonePrimary, 26)
				if save.Clicked() {
					txt := strings.TrimSpace(p.editTodoTextBuf)
					note := strings.TrimSpace(p.editTodoNoteBuf)
					due := strings.TrimSpace(p.editTodoDueBuf)
					prio := normalizePrio(p.editTodoPrioBuf)
					p.editingTodoID = ""
					if txt != "" {
						p.patchTodo(td.ID, api.OfficeTodoPatchRequest{
							Text:     &txt,
							Note:     &note,
							DueDate:  &due,
							Priority: &prio,
						}, svc)
					}
				}
			})
		})
	})
}

func (p *InboxPage) renderOpenMeetingActionCard(c *ui.Context, pal theme.Palette, snap inboxSnapshot, act api.MeetingActionItem, now time.Time, projLabel string, svc ui.Services) {
	overdue := isOverdueDate(act.DueDate, now)
	acc := pal.Orange
	if overdue {
		acc = pal.Red
	}
	calKey := "mtg:" + act.ID

	inboxItemCard(c, pal, "mtg-row-"+act.ID, acc, ui.Color{}, ui.Color{}, func() {
		if p.editingMtgID == act.ID {
			p.renderMeetingActionInlineEditor(c, pal, act, svc)
			return
		}

		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
			chk := ui.ButtonBase(c.Key("mtg-chk-"+act.ID)).
				Size(19, 19).
				Margin(2, 0, 0, 0).
				Center().
				Radius(10).
				Cursor(ui.CursorPointer).
				Label("完成会议行动项 " + act.Text).
				Shrink(0)
			if chk.Hovered() {
				chk.Background(pal.EmeraldSoft).Border(1.5, pal.Emerald)
			} else {
				chk.Background(pal.CardBg).Border(1.5, pal.BorderStrong)
			}
			if chk.Clicked() {
				p.toggleMeetingAction(act, true, svc)
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, act.Text).FontSize(13.5).FontWeight(580).TextColor(pal.Ink)
				if strings.TrimSpace(act.Note) != "" {
					p.renderExpandableNote(c, pal, "mtg-note-"+act.ID, act.Note)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					// Priority chip (click to cycle)
					fg, bg := priorityColors(pal, act.Priority)
					prioBtn := ui.ButtonBase(c.Key("mtg-prio-"+act.ID)).
						Padding(2, 7).
						Radius(99).
						Background(bg).
						Cursor(ui.CursorPointer).
						Label("切换会议行动项优先级 " + act.ID).
						Shrink(0)
					prioBtn.Children(func() {
						ui.Text(c, priorityLabel(act.Priority)+"优先级").FontSize(10.5).FontWeight(620).TextColor(fg).SingleLine()
					})
					if prioBtn.Clicked() {
						nextP := nextPriority(act.Priority)
						p.patchMeetingAction(api.MeetingActionItemPatchRequest{
							MeetingID: act.MeetingID,
							ItemID:    act.ID,
							Priority:  &nextP,
						}, svc)
					}

					// Clickable Meeting source chip -> jumps to RouteMeetings
					mtgTitle := strings.TrimSpace(act.MeetingTitle)
					if mtgTitle == "" {
						mtgTitle = "会议纪要"
					}
					mtgChip := ui.ButtonBase(c.Key("mtg-src-"+act.ID)).
						Padding(2, 8).
						Gap(4).
						Radius(99).
						Background(pal.OrangeSoft).
						Border(1, pal.Orange.Alpha(0.3)).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Tooltip("查看会议纪要：" + mtgTitle).
						Label("打开会议 " + mtgTitle).
						Shrink(0)
					mtgChip.Children(func() {
						if ic := theme.Icon("mic"); ic != nil {
							ui.Icon(c, ic).FontSize(11).TextColor(pal.Orange).Shrink(0)
						}
						ui.Text(c, truncateRunes(mtgTitle, 24)).FontSize(10.5).FontWeight(600).TextColor(pal.Orange).SingleLine()
					})
					if mtgChip.Clicked() {
						p.openMeeting(act.MeetingID)
					}

					if act.DueDate != "" {
						dueLbl := act.DueDate
						dueFg, dueBg := pal.Muted, pal.WellBg
						if overdue {
							dueLbl = "已逾期 " + act.DueDate
							dueFg, dueBg = pal.Red, pal.RedSoft
						} else if isTodayDate(act.DueDate, now) {
							dueLbl = "今天 " + act.DueDate
							dueFg, dueBg = pal.Orange, pal.OrangeSoft
						}
						braunMonoBadge(c, dueLbl, dueFg, dueBg)
					}
					if act.Owner != "" {
						braunBadge(c, act.Owner, pal.Blue, pal.BlueSoft)
					}
					if recLbl := formatRecurrenceLabel(act.Recurrence); recLbl != "" {
						braunBadge(c, recLbl, pal.Violet, pal.VioletSoft)
					}
					if act.ReminderAt != "" {
						remFg, remBg := pal.Orange, pal.OrangeSoft
						if act.ReminderSentAt != "" {
							remFg, remBg = pal.Subtle, pal.WellBg
						}
						braunMonoBadge(c, "提醒 "+formatCompactTime(act.ReminderAt), remFg, remBg)
					}
					if projLabel != "" {
						braunBadge(c, projLabel, pal.Muted, pal.WellBg)
					}
					if decLbl := formatDecisionCalibrationLabel(act.LastDecision); decLbl != "" {
						braunBadge(c, decLbl, pal.Violet, pal.VioletSoft)
					}
					if aid, sid, ok := parseScopeSessionKey(act.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[act.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(c, pal, "mtg-sess-"+act.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						if jumpBtn.Clicked() {
							p.openSession(aid, sid)
						}
					}
				})
			})

			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				calTone := toneGhost
				if p.calibratingKey == calKey {
					calTone = toneAccentSoft
				}
				calBtn := braunBtn(c, pal, "mtg-cal-"+act.ID, "shield-check", "", calTone, 24).
					Tooltip("决策校准反馈").
					Label("决策校准 " + act.Text)
				if calBtn.Clicked() {
					if p.calibratingKey == calKey {
						p.calibratingKey = ""
						p.calibrationNote = ""
					} else {
						p.calibratingKey = calKey
						p.calibrationNote = ""
					}
				}
				editBtn := braunBtn(c, pal, "mtg-edit-"+act.ID, "edit", "", toneGhost, 24).
					Tooltip("编辑会议行动项").
					Label("编辑会议行动项 " + act.Text)
				if editBtn.Clicked() {
					p.editingTodoID = ""
					p.editingMtgID = act.ID
					p.editMtgTextBuf = act.Text
					p.editMtgNoteBuf = act.Note
					p.editMtgOwnerBuf = act.Owner
					p.editMtgDueBuf = act.DueDate
					p.editMtgPrioBuf = normalizePrio(act.Priority)
				}
				delBtn := braunBtn(c, pal, "mtg-del-"+act.ID, "trash", "", toneGhost, 24).
					Tooltip("删除会议行动项").
					Label("删除会议行动项 " + act.Text)
				if delBtn.Clicked() {
					p.deleteMeetingAction(act.MeetingID, act.ID, svc)
				}
			})
		})

		if p.calibratingKey == calKey {
			p.renderCalibrationTray(c, pal, calKey, func(decision string) {
				note := strings.TrimSpace(p.calibrationNote)
				p.calibratingKey = ""
				p.calibrationNote = ""
				p.submitMeetingActionFeedback(act.MeetingID, act.ID, decision, note, svc)
			})
		}
	})
}

func (p *InboxPage) renderMeetingActionInlineEditor(c *ui.Context, pal theme.Palette, act api.MeetingActionItem, svc ui.Services) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		braunInput(c, pal, "mtg-edit-text-"+act.ID, &p.editMtgTextBuf, "行动项内容").FillWidth()
		braunTextArea(c, pal, "mtg-edit-note-"+act.ID, &p.editMtgNoteBuf, "详情 / 备注（可选）", 62)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				braunInput(c, pal, "mtg-edit-owner-"+act.ID, &p.editMtgOwnerBuf, "负责人").Width(104)
				ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					for _, pr := range []struct{ id, lbl string }{
						{"high", "高"},
						{"medium", "中"},
						{"low", "低"},
					} {
						btn := braunFilterPill(c, pal, "mtg-edit-prio-"+act.ID+"-"+pr.id, pr.lbl, p.editMtgPrioBuf == pr.id)
						if btn.Clicked() {
							p.editMtgPrioBuf = pr.id
						}
					}
				})
				braunInput(c, pal, "mtg-edit-due-"+act.ID, &p.editMtgDueBuf, "截止 YYYY-MM-DD").Width(136)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				cancel := braunBtn(c, pal, "mtg-edit-cancel-"+act.ID, "", "取消", toneNeutral, 26)
				if cancel.Clicked() {
					p.editingMtgID = ""
				}
				save := braunBtn(c, pal, "mtg-edit-save-"+act.ID, "check", "保存", tonePrimary, 26)
				if save.Clicked() {
					txt := strings.TrimSpace(p.editMtgTextBuf)
					note := strings.TrimSpace(p.editMtgNoteBuf)
					owner := strings.TrimSpace(p.editMtgOwnerBuf)
					due := strings.TrimSpace(p.editMtgDueBuf)
					prio := normalizePrio(p.editMtgPrioBuf)
					p.editingMtgID = ""
					if txt != "" {
						p.patchMeetingAction(api.MeetingActionItemPatchRequest{
							MeetingID: act.MeetingID,
							ItemID:    act.ID,
							Text:      &txt,
							Note:      &note,
							Owner:     &owner,
							DueDate:   &due,
							Priority:  &prio,
						}, svc)
					}
				}
			})
		})
	})
}

func (p *InboxPage) renderDoneTodoCard(c *ui.Context, pal theme.Palette, snap inboxSnapshot, td api.OfficeTodoItem, projLabel string, svc ui.Services) {
	inboxItemCard(c, pal, "done-todo-"+td.ID, ui.Color{}, pal.WellBg.Alpha(0.55), pal.Border, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
			chk := ui.ButtonBase(c.Key("done-todo-chk-"+td.ID)).
				Size(19, 19).
				Margin(2, 0, 0, 0).
				Center().
				Radius(10).
				Background(pal.Ink.Alpha(0.75)).
				Border(1, pal.Ink.Alpha(0.75)).
				Cursor(ui.CursorPointer).
				Label("恢复待办 " + td.Text).
				Shrink(0)
			chk.Children(func() {
				if ic := theme.Icon("check"); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(pal.SubmitInk)
				}
			})
			if chk.Clicked() {
				openStatus := "open"
				p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &openStatus}, svc)
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, td.Text).FontSize(13.2).FontWeight(520).TextColor(pal.Subtle)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					braunBadge(c, "个人待办", pal.Subtle, pal.CardBg)
					if recLbl := formatRecurrenceLabel(td.Recurrence); recLbl != "" {
						braunBadge(c, recLbl, pal.Subtle, pal.CardBg)
					}
					if projLabel != "" {
						braunBadge(c, projLabel, pal.Subtle, pal.CardBg)
					}
					if aid, sid, ok := parseScopeSessionKey(td.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[td.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(c, pal, "done-todo-sess-"+td.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						if jumpBtn.Clicked() {
							p.openSession(aid, sid)
						}
					}
				})
			})

			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				restoreBtn := braunBtn(c, pal, "done-todo-restore-"+td.ID, "refresh", "恢复未完成", toneGhost, 24).
					Label("恢复未完成 " + td.Text)
				if restoreBtn.Clicked() {
					openStatus := "open"
					p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &openStatus}, svc)
				}
				delBtn := braunBtn(c, pal, "done-todo-del-"+td.ID, "trash", "", toneGhost, 24).
					Tooltip("删除已完成待办").
					Label("删除已完成待办 " + td.Text)
				if delBtn.Clicked() {
					p.deleteTodo(td.ID, svc)
				}
			})
		})
	})
}

func (p *InboxPage) renderDoneMeetingActionCard(c *ui.Context, pal theme.Palette, snap inboxSnapshot, act api.MeetingActionItem, projLabel string, svc ui.Services) {
	inboxItemCard(c, pal, "done-mtg-"+act.ID, pal.Orange.Alpha(0.45), pal.WellBg.Alpha(0.55), pal.Border, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
			chk := ui.ButtonBase(c.Key("done-mtg-chk-"+act.ID)).
				Size(19, 19).
				Margin(2, 0, 0, 0).
				Center().
				Radius(10).
				Background(pal.Ink.Alpha(0.75)).
				Border(1, pal.Ink.Alpha(0.75)).
				Cursor(ui.CursorPointer).
				Label("恢复会议行动项 " + act.Text).
				Shrink(0)
			chk.Children(func() {
				if ic := theme.Icon("check"); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(pal.SubmitInk)
				}
			})
			if chk.Clicked() {
				p.toggleMeetingAction(act, false, svc)
			}

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, act.Text).FontSize(13.2).FontWeight(520).TextColor(pal.Subtle)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					mtgTitle := strings.TrimSpace(act.MeetingTitle)
					if mtgTitle == "" {
						mtgTitle = "会议纪要"
					}
					mtgChip := ui.ButtonBase(c.Key("done-mtg-src-"+act.ID)).
						Padding(2, 8).
						Gap(4).
						Radius(99).
						Background(pal.OrangeSoft.Alpha(0.7)).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("打开会议 " + mtgTitle).
						Shrink(0)
					mtgChip.Children(func() {
						if ic := theme.Icon("mic"); ic != nil {
							ui.Icon(c, ic).FontSize(11).TextColor(pal.Orange).Shrink(0)
						}
						ui.Text(c, truncateRunes(mtgTitle, 24)).FontSize(10.5).FontWeight(580).TextColor(pal.Orange).SingleLine()
					})
					if mtgChip.Clicked() {
						p.openMeeting(act.MeetingID)
					}
					if act.Owner != "" {
						braunBadge(c, act.Owner, pal.Subtle, pal.CardBg)
					}
					if projLabel != "" {
						braunBadge(c, projLabel, pal.Subtle, pal.CardBg)
					}
					if aid, sid, ok := parseScopeSessionKey(act.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[act.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(c, pal, "done-mtg-sess-"+act.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						if jumpBtn.Clicked() {
							p.openSession(aid, sid)
						}
					}
				})
			})

			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				restoreBtn := braunBtn(c, pal, "done-mtg-restore-"+act.ID, "refresh", "恢复未完成", toneGhost, 24).
					Label("恢复未完成 " + act.Text)
				if restoreBtn.Clicked() {
					p.toggleMeetingAction(act, false, svc)
				}
				delBtn := braunBtn(c, pal, "done-mtg-del-"+act.ID, "trash", "", toneGhost, 24).
					Tooltip("删除已完成会议行动项").
					Label("删除已完成会议行动项 " + act.Text)
				if delBtn.Clicked() {
					p.deleteMeetingAction(act.MeetingID, act.ID, svc)
				}
			})
		})
	})
}

func (p *InboxPage) renderApprovalCard(c *ui.Context, pal theme.Palette, ap api.Approval, svc ui.Services) {
	inboxItemCard(c, pal, "inbox-ap-"+ap.ID, pal.Amber, ui.Color{}, ui.Color{}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Grow(1).MinWidth(0).Children(func() {
				braunBadge(c, "待审批", pal.Amber, pal.AmberSoft)
				if ap.AgentID != "" {
					braunMonoBadge(c, ap.AgentID, pal.Muted, pal.WellBg)
				}
				ui.Text(c, ap.Title).FontSize(13.5).FontWeight(620).TextColor(pal.Ink)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if ap.AgentID != "" && ap.SessionID != "" {
					openBtn := braunBtn(c, pal, "ap-open-"+ap.ID, "chat", "查看会话", toneNeutral, 26)
					if openBtn.Clicked() {
						p.openSession(ap.AgentID, ap.SessionID)
					}
				}
				rejBtn := braunBtn(c, pal, "ap-reject-"+ap.ID, "x", "拒绝", toneDanger, 26)
				if rejBtn.Clicked() {
					p.decideApproval(ap, false, svc)
				}
				okBtn := braunBtn(c, pal, "ap-approve-"+ap.ID, "check", "允许执行", toneSuccess, 26)
				if okBtn.Clicked() {
					p.decideApproval(ap, true, svc)
				}
			})
		})
		if ap.Detail != "" {
			ui.Text(c, truncateRunes(ap.Detail, 260)).FontSize(12).TextColor(pal.Muted)
		}
	})
}

func (p *InboxPage) renderConciergeDecisionCard(c *ui.Context, pal theme.Palette, d api.ConciergePendingDecision, svc ui.Services) {
	inboxItemCard(c, pal, "inbox-dec-"+d.ID, pal.Violet, ui.Color{}, ui.Color{}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Grow(1).MinWidth(0).Children(func() {
				braunBadge(c, "分身待决", pal.Violet, pal.VioletSoft)
				if d.Level != "" {
					braunMonoBadge(c, d.Level, pal.Orange, pal.OrangeSoft)
				}
				if d.RealmName != "" {
					braunBadge(c, d.RealmName, pal.Blue, pal.BlueSoft)
				}
				ui.Text(c, d.Title).FontSize(13.5).FontWeight(620).TextColor(pal.Ink)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				aid, sid := d.AgentID, d.SessionID
				if aid == "" || sid == "" {
					if a, s, ok := parseScopeSessionKey(d.SessionKey); ok {
						aid, sid = a, s
					}
				}
				if aid != "" && sid != "" {
					openBtn := braunBtn(c, pal, "cdec-open-"+d.ID, "chat", "跳转会话", toneNeutral, 26)
					if openBtn.Clicked() {
						p.openSession(aid, sid)
					}
				}
				rejBtn := braunBtn(c, pal, "cdec-reject-"+d.ID, "x", "驳回", toneDanger, 26)
				if rejBtn.Clicked() {
					p.resolveConciergeDecision(d.ID, "reject", svc)
				}
				okBtn := braunBtn(c, pal, "cdec-approve-"+d.ID, "check", "批准", toneSuccess, 26)
				if okBtn.Clicked() {
					p.resolveConciergeDecision(d.ID, "approve", svc)
				}
			})
		})
		if d.Summary != "" {
			ui.Text(c, truncateRunes(d.Summary, 240)).FontSize(12).TextColor(pal.Muted)
		}
	})
}

func (p *InboxPage) renderPreFlightCard(c *ui.Context, pal theme.Palette, pf api.NoospherePreFlightPack, svc ui.Services) {
	pfAcc := pal.Orange
	if len(pf.TriggeredRedlines) > 0 || pf.AutonomyLevel == "L3" {
		pfAcc = pal.Red
	}
	inboxItemCard(c, pal, "inbox-pf-"+pf.ID, pfAcc, ui.Color{}, ui.Color{}, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Grow(1).MinWidth(0).Children(func() {
				braunBadge(c, "识海预审", pal.Orange, pal.OrangeSoft)
				if pf.AutonomyLevel != "" {
					braunMonoBadge(c, pf.AutonomyLevel, pal.Violet, pal.VioletSoft)
				}
				if len(pf.TriggeredRedlines) > 0 {
					braunBadge(c, fmt.Sprintf("红线 %d", len(pf.TriggeredRedlines)), pal.Red, pal.RedSoft)
				}
				ui.Text(c, pf.Title).FontSize(13.5).FontWeight(620).TextColor(pal.Ink)
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				rejBtn := braunBtn(c, pal, "ipf-reject-"+pf.ID, "x", "预审驳回", toneDanger, 26)
				if rejBtn.Clicked() {
					p.actInboxPreFlight(pf.ID, "reject", svc)
				}
				okBtn := braunBtn(c, pal, "ipf-approve-"+pf.ID, "check", "预审通过", toneSuccess, 26)
				if okBtn.Clicked() {
					p.actInboxPreFlight(pf.ID, "approve", svc)
				}
			})
		})
		if pf.Summary != "" {
			ui.Text(c, truncateRunes(pf.Summary, 240)).FontSize(12).TextColor(pal.Muted)
		}
	})
}

func (p *InboxPage) renderScheduleCard(c *ui.Context, pal theme.Palette, sch api.SessionSchedule, svc ui.Services) {
	isAlert := isPatrolAlertSchedule(sch)
	isOk := isPatrolOkSchedule(sch)

	acc := pal.Subtle
	bg := pal.CardBg
	border := pal.Border
	if isAlert {
		acc = pal.Red
		bg = pal.RedSoft.Alpha(0.35)
		border = pal.Red.Alpha(0.45)
	} else if isOk {
		acc = pal.Emerald
		bg = pal.EmeraldSoft.Alpha(0.28)
	} else if sch.Enabled {
		acc = pal.Emerald
	}

	title := sch.DisplayName()
	if title == "" {
		title = truncateRunes(sch.Prompt, 36)
	}
	if title == "" {
		title = "定时提醒"
	}
	cadence := formatScheduleCadence(sch)

	inboxItemCard(c, pal, "sched-"+sch.ID, acc, bg, border, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Wrap().Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Grow(1).MinWidth(0).Children(func() {
				if isAlert {
					if ic := theme.Icon("alert-triangle"); ic != nil {
						ui.Icon(c, ic).FontSize(14).TextColor(pal.Red).Shrink(0)
					}
				} else if isOk {
					if ic := theme.Icon("shield-check"); ic != nil {
						ui.Icon(c, ic).FontSize(14).TextColor(pal.Emerald).Shrink(0)
					}
				} else if ic := theme.Icon("clock"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(pal.Muted).Shrink(0)
				}
				ui.Text(c, title).FontSize(13.5).FontWeight(620).TextColor(pal.Ink)
				if isAlert {
					braunBadge(c, "巡检异常", pal.SubmitInk, pal.Red)
				} else if isOk {
					braunBadge(c, "巡检正常", pal.Emerald, pal.EmeraldSoft)
				} else if sch.PatrolMode {
					braunBadge(c, "巡检模式", pal.Muted, pal.WellBg)
				}
				if cadence != "" {
					cFg, cBg := pal.Muted, pal.WellBg
					if isAlert {
						cFg, cBg = pal.Red, pal.RedSoft
					} else if sch.Enabled {
						cFg, cBg = pal.Emerald, pal.EmeraldSoft
					}
					braunMonoBadge(c, cadence, cFg, cBg)
				}
				if sch.SessionTitle != "" {
					braunBadge(c, sch.SessionTitle, pal.Muted, pal.WellBg)
				}
			})

			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if sch.NextRunAt != "" {
					ui.Text(c, "下次 "+formatCompactTime(sch.NextRunAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
				}
				toggleLbl := "已暂停"
				toggleTone := toneNeutral
				if sch.Enabled {
					toggleLbl = "已启用"
					toggleTone = toneSuccess
				}
				togBtn := braunBtn(c, pal, "sched-toggle-"+sch.ID, "", toggleLbl, toggleTone, 24).
					Label("开关定时提醒 " + title)
				if togBtn.Clicked() {
					p.toggleSchedule(sch, !sch.Enabled, svc)
				}
				runBtn := braunBtn(c, pal, "sched-run-"+sch.ID, "bolt", "立即执行", toneAccentSoft, 24)
				if runBtn.Clicked() {
					p.runScheduleNow(sch.ID, svc)
				}
				if sch.AgentID != "" && sch.SessionID != "" {
					openLbl := "进入对话"
					if isAlert {
						openLbl = "进入排查"
					}
					sessBtn := braunBtn(c, pal, "sched-open-"+sch.ID, "chat", openLbl, toneNeutral, 24)
					if sessBtn.Clicked() {
						p.openSession(sch.AgentID, sch.SessionID)
					}
				}
				delBtn := braunBtn(c, pal, "sched-del-"+sch.ID, "trash", "", toneGhost, 24).
					Tooltip("删除定时提醒").
					Label("删除任务 " + title)
				if delBtn.Clicked() {
					p.deleteSchedule(sch.ID, svc)
				}
			})
		})

		if isAlert && (strings.TrimSpace(sch.LastPatrolSummary) != "" || strings.TrimSpace(sch.LastError) != "") {
			msg := strings.TrimSpace(sch.LastPatrolSummary)
			if msg == "" {
				msg = strings.TrimSpace(sch.LastError)
			}
			ui.Box(c).FillWidth().Padding(6, 9).Radius(7).Background(pal.RedSoft.Alpha(0.7)).Children(func() {
				ui.Text(c, truncateRunes(msg, 220)).FontSize(12).FontWeight(550).TextColor(pal.Red)
			})
		} else if isOk {
			summary := strings.TrimSpace(sch.LastPatrolSummary)
			if summary == "" {
				summary = "巡检正常，已静默归档"
			}
			ui.Text(c, truncateRunes(summary, 180)).FontSize(12).TextColor(pal.Muted)
		} else if strings.TrimSpace(sch.Prompt) != "" && strings.TrimSpace(sch.Prompt) != title {
			ui.Text(c, truncateRunes(strings.TrimSpace(sch.Prompt), 150)).FontSize(12).TextColor(pal.Muted)
		}
	})
}

func (p *InboxPage) renderExpandableNote(c *ui.Context, pal theme.Palette, key, rawNote string) {
	expanded := p.expandedNotes[key]
	if expanded {
		ui.Text(c, strings.TrimSpace(rawNote)).FontSize(12).TextColor(pal.Muted)
		btn := ui.ButtonBase(c.Key(key + "-fold")).Padding(1, 0).Cursor(ui.CursorPointer).Label("收起详情")
		btn.Children(func() {
			ui.Text(c, "收起").FontSize(11).FontWeight(600).TextColor(pal.Blue).SingleLine()
		})
		if btn.Clicked() {
			p.expandedNotes[key] = false
		}
		return
	}

	preview, truncated := formatInboxNotePreview(rawNote)
	ui.Text(c, preview).FontSize(12).TextColor(pal.Muted)
	if truncated {
		btn := ui.ButtonBase(c.Key(key + "-expand")).Padding(1, 0).Cursor(ui.CursorPointer).Label("展开详情")
		btn.Children(func() {
			ui.Text(c, "展开详情").FontSize(11).FontWeight(600).TextColor(pal.Blue).SingleLine()
		})
		if btn.Clicked() {
			p.expandedNotes[key] = true
		}
	}
}

func (p *InboxPage) renderCalibrationTray(c *ui.Context, pal theme.Palette, key string, onDecide func(decision string)) {
	ui.Column(c).
		Key("cal-tray-"+key).
		FillWidth().
		Padding(8, 10).
		Gap(7).
		Radius(8).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Children(func() {
			braunInput(c, pal, "cal-note-"+key, &p.calibrationNote, "可选一句批注（如：该项属于落地调优 / 不在我职责范围）…").FillWidth()
			ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Wrap().Children(func() {
				b1 := braunBtn(c, pal, "cal-acc-"+key, "check", "采纳执行", toneSuccess, 24)
				if b1.Clicked() {
					onDecide("accepted")
				}
				b2 := braunBtn(c, pal, "cal-fix-"+key, "", "降级落地调", toneAccentSoft, 24)
				if b2.Clicked() {
					onDecide("fix_in_execution")
				}
				b3 := braunBtn(c, pal, "cal-oos-"+key, "", "非我职责", toneDanger, 24)
				if b3.Clicked() {
					onDecide("out_of_scope")
				}
			})
		})
}

// --- Pure Inbox Helpers ---

func isInboxTodayOrHigh(dueDate, priority string, now time.Time) bool {
	return isOverdueDate(dueDate, now) || isTodayDate(dueDate, now) || strings.EqualFold(strings.TrimSpace(priority), "high")
}

func isPatrolAlertSchedule(sch api.SessionSchedule) bool {
	return sch.PatrolMode && strings.EqualFold(strings.TrimSpace(sch.LastPatrolStatus), "alert")
}

func isPatrolOkSchedule(sch api.SessionSchedule) bool {
	return sch.PatrolMode && strings.EqualFold(strings.TrimSpace(sch.LastPatrolStatus), "ok")
}

func sortSchedulesForInbox(list []api.SessionSchedule) []api.SessionSchedule {
	out := append([]api.SessionSchedule(nil), list...)
	rank := func(s api.SessionSchedule) int {
		if isPatrolAlertSchedule(s) {
			return 0
		}
		if s.Enabled {
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i]), rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i].NextRunAt < out[j].NextRunAt
	})
	return out
}

func formatScheduleCadence(sch api.SessionSchedule) string {
	switch strings.ToLower(strings.TrimSpace(sch.ScheduleKind)) {
	case "interval":
		if sch.IntervalMinutes > 0 {
			if sch.IntervalMinutes%60 == 0 && sch.IntervalMinutes >= 60 {
				return fmt.Sprintf("每 %d 小时", sch.IntervalMinutes/60)
			}
			return fmt.Sprintf("每 %d 分钟", sch.IntervalMinutes)
		}
	case "daily":
		if t := strings.TrimSpace(sch.DailyTime); t != "" {
			return "每天 " + t
		}
		return "每天"
	case "weekly":
		days := formatWeekdayMask(sch.WeekdayMask)
		t := strings.TrimSpace(sch.DailyTime)
		if days != "" && t != "" {
			return days + " " + t
		}
		if days != "" {
			return days
		}
		return "每周"
	case "once":
		if r := strings.TrimSpace(sch.RunAt); r != "" {
			return "单次 " + formatCompactTime(r)
		}
		return "单次"
	}
	return sch.EffectiveCron()
}

func formatWeekdayMask(mask int) string {
	if mask <= 0 {
		return ""
	}
	names := []string{"日", "一", "二", "三", "四", "五", "六"}
	var parts []string
	for bit := 0; bit < 7; bit++ {
		if mask&(1<<bit) != 0 {
			parts = append(parts, "周"+names[bit])
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if len(parts) == 5 && mask == 0b0111110 {
		return "工作日"
	}
	return "每" + strings.Join(parts, "、")
}

func formatInboxNotePreview(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	lines := strings.Split(trimmed, "\n")
	var nonEmpty []string
	for _, ln := range lines {
		s := strings.TrimSpace(ln)
		if s != "" {
			nonEmpty = append(nonEmpty, s)
		}
	}
	truncated := len(nonEmpty) > 2
	if len(nonEmpty) > 2 {
		nonEmpty = nonEmpty[:2]
	}
	joined := strings.Join(nonEmpty, " · ")
	if utf8.RuneCountInString(joined) > 118 {
		joined = truncateRunes(joined, 118)
		truncated = true
	} else if truncated {
		joined += "…"
	}
	return joined, truncated
}

func formatDecisionCalibrationLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "accepted":
		return "已采纳执行"
	case "fix_in_execution":
		return "已降级落地调"
	case "out_of_scope":
		return "非我职责"
	case "":
		return ""
	default:
		return raw
	}
}

func normalizePrio(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high":
		return "high"
	case "low":
		return "low"
	default:
		return "medium"
	}
}

func nextPriority(cur string) string {
	switch strings.ToLower(strings.TrimSpace(cur)) {
	case "high":
		return "medium"
	case "medium", "":
		return "low"
	default:
		return "high"
	}
}

func (p *InboxPage) openSession(agentID, sessionID string) {
	if p.store != nil {
		p.store.Navigate(state.RouteChat, "")
		p.store.SetActiveSession(agentID, sessionID)
	}
	if p.onOpenSession != nil {
		p.onOpenSession(agentID, sessionID)
	}
}

func (p *InboxPage) openMeeting(meetingID string) {
	if p.store != nil {
		p.store.Navigate(state.RouteMeetings, "")
	}
	_ = meetingID
}

// --- Async Action Inbox Mutations ---

func (p *InboxPage) createTodo(item api.OfficeTodoItem, svc ui.Services) {
	if !canFetchClient(p.client) {
		item.ID = fmt.Sprintf("td-local-%d", time.Now().UnixNano())
		p.mu.Lock()
		p.todos = append([]api.OfficeTodoItem{item}, p.todos...)
		p.openTodoCount++
		p.clearNewTodoBuf = true
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		created, err := p.client.CreateTodo(ctx, item)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("新增待办失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.todos = append([]api.OfficeTodoItem{created}, p.todos...)
		p.clearNewTodoBuf = true
		p.mu.Unlock()
		p.syncPendingBadge()
		if p.store != nil {
			p.store.PushToast("已添加个人待办: "+created.Text, state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) patchTodo(id string, patch api.OfficeTodoPatchRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.todos {
			if p.todos[i].ID == id {
				if patch.Status != nil {
					p.todos[i].Status = *patch.Status
				}
				if patch.Priority != nil {
					p.todos[i].Priority = *patch.Priority
				}
				if patch.Text != nil {
					p.todos[i].Text = *patch.Text
				}
				if patch.Note != nil {
					p.todos[i].Note = *patch.Note
				}
				if patch.DueDate != nil {
					p.todos[i].DueDate = *patch.DueDate
				}
			}
		}
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.PatchTodo(ctx, id, patch)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新待办失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.todos {
			if p.todos[i].ID == id {
				p.todos[i] = updated
			}
		}
		p.mu.Unlock()
		p.syncPendingBadge()
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) deleteTodo(id string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.OfficeTodoItem, 0, len(p.todos))
		for _, td := range p.todos {
			if td.ID != id {
				next = append(next, td)
			}
		}
		p.todos = next
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteTodo(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除待办失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		next := make([]api.OfficeTodoItem, 0, len(p.todos))
		for _, td := range p.todos {
			if td.ID != id {
				next = append(next, td)
			}
		}
		p.todos = next
		p.mu.Unlock()
		p.syncPendingBadge()
		if p.store != nil {
			p.store.PushToast("已删除待办", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) submitTodoFeedback(id, decision, note string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		apply := true
		updated, err := p.client.SubmitTodoFeedback(ctx, id, api.TodoFeedbackRequest{
			Decision:        decision,
			Note:            note,
			ApplyTodoEffect: &apply,
		})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("提交校准失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.todos {
			if p.todos[i].ID == id {
				p.todos[i] = updated
			}
		}
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记录决策校准反馈", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) toggleMeetingAction(act api.MeetingActionItem, done bool, svc ui.Services) {
	nextStatus := "open"
	if done {
		nextStatus = "done"
	}
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.meetingActions {
			if p.meetingActions[i].ID == act.ID {
				p.meetingActions[i].Status = nextStatus
			}
		}
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.ToggleMeetingActionItem(ctx, act.MeetingID, act.ID, done)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新会议行动项失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.meetingActions {
			if p.meetingActions[i].ID == act.ID {
				p.meetingActions[i] = updated
			}
		}
		p.mu.Unlock()
		p.syncPendingBadge()
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) patchMeetingAction(req api.MeetingActionItemPatchRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.PatchMeetingActionItem(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新会议行动项失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.meetingActions {
			if p.meetingActions[i].ID == req.ItemID {
				p.meetingActions[i] = updated
			}
		}
		p.mu.Unlock()
		p.syncPendingBadge()
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) deleteMeetingAction(meetingID, itemID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.MeetingActionItem, 0, len(p.meetingActions))
		for _, a := range p.meetingActions {
			if a.ID != itemID {
				next = append(next, a)
			}
		}
		p.meetingActions = next
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteMeetingActionItem(ctx, meetingID, itemID); err != nil {
			if p.store != nil {
				p.store.PushToast("删除会议行动项失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		next := make([]api.MeetingActionItem, 0, len(p.meetingActions))
		for _, a := range p.meetingActions {
			if a.ID != itemID {
				next = append(next, a)
			}
		}
		p.meetingActions = next
		p.mu.Unlock()
		p.syncPendingBadge()
		if p.store != nil {
			p.store.PushToast("已删除会议行动项", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) submitMeetingActionFeedback(meetingID, itemID, decision, note string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		apply := true
		updated, err := p.client.SubmitMeetingActionFeedback(ctx, api.MeetingActionItemFeedbackRequest{
			MeetingID:       meetingID,
			ItemID:          itemID,
			Decision:        decision,
			Note:            note,
			ApplyTodoEffect: &apply,
		})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("提交校准失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.meetingActions {
			if p.meetingActions[i].ID == itemID {
				p.meetingActions[i] = updated
			}
		}
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记录决策校准反馈", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) toggleSchedule(sch api.SessionSchedule, enabled bool, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.schedules {
			if p.schedules[i].ID == sch.ID {
				p.schedules[i].Enabled = enabled
			}
		}
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.UpdateSessionSchedule(ctx, sch.ID, api.SessionSchedulePatch{Enabled: &enabled})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新定时任务失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.schedules {
			if p.schedules[i].ID == sch.ID {
				p.schedules[i] = updated
			}
		}
		p.mu.Unlock()
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) runScheduleNow(scheduleID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.RunScheduleNow(ctx, scheduleID); err != nil {
			if p.store != nil {
				p.store.PushToast("触发定时任务失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		if p.store != nil {
			p.store.PushToast("已触发定时任务执行", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) deleteSchedule(scheduleID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.SessionSchedule, 0, len(p.schedules))
		for _, s := range p.schedules {
			if s.ID != scheduleID {
				next = append(next, s)
			}
		}
		p.schedules = next
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteSchedule(ctx, scheduleID); err != nil {
			if p.store != nil {
				p.store.PushToast("删除定时任务失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		next := make([]api.SessionSchedule, 0, len(p.schedules))
		for _, s := range p.schedules {
			if s.ID != scheduleID {
				next = append(next, s)
			}
		}
		p.schedules = next
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已删除定时任务", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}

func (p *InboxPage) decideApproval(ap api.Approval, approve bool, svc ui.Services) {
	targetID := ap.TargetID
	if targetID == "" {
		targetID = ap.ID
	}
	prevState := ap.State
	setLocalState := func(nextState string) {
		if p.store != nil {
			p.store.Update(func(st *state.State) {
				if cur, ok := st.Approvals[ap.ID]; ok {
					cur.State = nextState
					st.Approvals[ap.ID] = cur
				}
			})
		}
	}
	nextState := "approved"
	if !approve {
		nextState = "rejected"
	}
	setLocalState(nextState)
	if !canFetchClient(p.client) {
		svc.Invalidate()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		var err error
		if approve {
			_, err = p.client.Approve(ctx, ap.SessionID, ap.AgentID, targetID)
		} else {
			_, err = p.client.Reject(ctx, ap.SessionID, ap.AgentID, targetID)
		}
		if err != nil {
			setLocalState(prevState)
			if p.store != nil {
				p.store.PushToast("审批操作失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		if p.store != nil {
			msg := "已批准执行"
			if !approve {
				msg = "已拒绝执行"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2*time.Second)
		}
		svc.Invalidate()
	}()
}

func (p *InboxPage) resolveConciergeDecision(decisionID, action string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.ConciergePendingDecision, 0, len(p.concierge.PendingDecisions))
		for _, d := range p.concierge.PendingDecisions {
			if d.ID != decisionID {
				next = append(next, d)
			}
		}
		p.concierge.PendingDecisions = next
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		cs, err := p.client.ResolveConciergeDecision(ctx, decisionID, action, "")
		if err != nil {
			if p.store != nil {
				p.store.PushToast("处理分身决策失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.concierge = cs
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已处理分身决策", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
	}()
}

func (p *InboxPage) actInboxPreFlight(id, action string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		next := make([]api.NoospherePreFlightPack, 0, len(p.preflights))
		for _, pf := range p.preflights {
			if pf.ID != id {
				next = append(next, pf)
			}
		}
		p.preflights = next
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.ActOnNoospherePreFlight(ctx, id, api.NoospherePreFlightActRequest{Action: action})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("处理预审单失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		if p.store != nil {
			p.store.PushToast("已处理预审单", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll(svc)
	}()
}
