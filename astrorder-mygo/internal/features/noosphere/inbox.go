package noosphere

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Stable UI-thread text input signal keys for InboxPage forms & live search.
const (
	sigInboxSearch          = "search"
	sigInboxNewTodoText     = "new-todo-text"
	sigInboxNewTodoDue      = "new-todo-due"
	sigInboxEditTodoText    = "edit-todo-text"
	sigInboxEditTodoNote    = "edit-todo-note"
	sigInboxEditTodoDue     = "edit-todo-due"
	sigInboxEditMtgText     = "edit-mtg-text"
	sigInboxEditMtgNote     = "edit-mtg-note"
	sigInboxEditMtgOwner    = "edit-mtg-owner"
	sigInboxEditMtgDue      = "edit-mtg-due"
	sigInboxCalibrationNote = "calibration-note"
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
	onOpenMeeting func(meetingID string)
	rev           *state.LocalRev

	// UI-thread signal registry for form & search inputs (created lazily with OwnedWrite).
	textSigs map[string]*ui.Signal[string]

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

	// UI-thread-only filter & inline editor selection state
	activeFilter    string // all | today | todo | meeting | schedule | approvals | done
	prioFilter      string // all | high | medium | low
	newTodoPrio     string // high | medium | low
	editingTodoID   string
	editTodoPrioBuf string
	editingMtgID    string
	editMtgPrioBuf  string
	calibratingKey  string // "todo:<id>" | "mtg:<id>"
	expandedNotes   map[string]bool
}

// NewInboxPage constructs an Action Inbox page bound to store, client, and session-open callback.
func NewInboxPage(store *state.Store, client *api.Client, onOpenSession func(agentID, sessionID string)) *InboxPage {
	return &InboxPage{
		store:         store,
		client:        client,
		onOpenSession: onOpenSession,
		rev:           state.NewLocalRev(),
		textSigs:      make(map[string]*ui.Signal[string]),
		activeFilter:  "all",
		prioFilter:    "all",
		newTodoPrio:   "medium",
		expandedNotes: make(map[string]bool),
	}
}

// SetOnOpenMeeting registers an optional callback invoked when jumping to a specific meeting ID.
func (p *InboxPage) SetOnOpenMeeting(fn func(meetingID string)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.onOpenMeeting = fn
	p.mu.Unlock()
}

func (p *InboxPage) localRev() *state.LocalRev {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.rev == nil {
		p.rev = state.NewLocalRev()
	}
	r := p.rev
	p.mu.Unlock()
	return r
}

func (p *InboxPage) bump() {
	if p == nil {
		return
	}
	p.localRev().Bump()
}

func (p *InboxPage) textSig(key string) *ui.Signal[string] {
	if p.textSigs == nil {
		p.textSigs = make(map[string]*ui.Signal[string])
	}
	if sig, ok := p.textSigs[key]; ok {
		return sig
	}
	sig := ui.NewSignal("").OwnedWrite()
	p.textSigs[key] = sig
	return sig
}

func (p *InboxPage) textVal(key string) string {
	if p == nil || p.textSigs == nil {
		return ""
	}
	if sig, ok := p.textSigs[key]; ok {
		return sig.Peek()
	}
	return ""
}

func (p *InboxPage) setTextVal(key, val string) {
	if p == nil {
		return
	}
	p.textSig(key).Set(val)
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

func (p *InboxPage) notifyUI() {
	if p == nil {
		return
	}
	p.localRev().Notify()
	if p.store != nil {
		p.store.Update(func(st *state.State) {})
	}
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
	patrolAlerts := 0
	for _, sch := range p.schedules {
		if !sch.SessionArchived && isPatrolAlertSchedule(sch) {
			patrolAlerts++
		}
	}
	pendingDecisions := len(p.concierge.PendingDecisions)
	pendingPreFlights := 0
	for _, pf := range p.preflights {
		if pf.Status == "" || pf.Status == "pending" {
			pendingPreFlights++
		}
	}
	p.mu.RUnlock()
	// PendingApprovals is added by nav_rail/mobile on top of PendingInboxCount,
	// so keep PendingInboxCount strictly to non-approval inbox items to avoid double counting.
	p.store.Update(func(st *state.State) {
		st.PendingInboxCount = openTodos + openMtgs + patrolAlerts + pendingDecisions + pendingPreFlights
	})
}

// Refresh reloads todos, meeting action items, scheduled tasks, concierge decisions, and preflights.
func (p *InboxPage) Refresh() {
	p.fetchAll()
}

func (p *InboxPage) fetchAll() {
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
	p.localRev().Notify()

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

		var errs []string
		p.mu.Lock()
		p.loading = false
		if tErr == nil {
			p.todos = todos
			p.openTodoCount = openCnt
		} else {
			errs = append(errs, "待办: "+tErr.Error())
		}
		if mFetched {
			if mErr == nil {
				p.meetingActions = mtgs
				p.openMeetingCnt = openMtgs
			} else {
				errs = append(errs, "会议行动项: "+mErr.Error())
			}
		} else {
			p.meetingActions = nil
			p.openMeetingCnt = 0
		}
		if sErr == nil {
			p.schedules = scheds
		} else {
			errs = append(errs, "定时提醒: "+sErr.Error())
		}
		if cFetched {
			if cErr == nil {
				p.concierge = cs
			} else {
				errs = append(errs, "分身决策: "+cErr.Error())
			}
		} else {
			p.concierge = api.ConciergeLiveState{}
		}
		if pfFetched {
			if pfErr == nil {
				p.preflights = pfs.Items
			} else {
				errs = append(errs, "预检单: "+pfErr.Error())
			}
		} else {
			p.preflights = nil
		}
		if len(errs) > 0 {
			p.lastErr = "部分收件箱数据加载失败：" + strings.Join(errs, " · ")
			if tErr != nil && p.store != nil {
				p.store.PushToast("加载待办失败: "+tErr.Error(), state.ToastError, 3*time.Second)
			}
		} else {
			p.lastErr = ""
		}
		p.mu.Unlock()

		if tErr == nil || (mFetched && mErr == nil) || sErr == nil || (cFetched && cErr == nil) || (pfFetched && pfErr == nil) {
			p.syncPendingBadge()
		}
		p.notifyUI()
	}()
}

// View renders the complete Braun ET66 Action Inbox workbench matching ActionInboxView.tsx.
func (p *InboxPage) View() {
	c := ui.Current()
	if p == nil {
		return
	}
	if p.store != nil {
		p.store.BindUIContext(c)
	}
	rev := p.localRev()
	rev.BindUIContext(c)

	ui.Column().
		Key("action-inbox-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).
		Children(func() {
			ui.Dynamic(func() {
				rev.Track()
				if p.store != nil {
					_ = p.store.DarkSig().Get()
					_ = p.store.SessionsSig().Get()
					_ = p.store.ApprovalsSig().Get()
					_ = p.store.PluginsSig().Get()
					_ = p.store.NoosphereSig().Get()
					_ = p.store.OverlaySig().Get()
				}

				p.mu.Lock()
				clearNew := p.clearNewTodoBuf
				p.clearNewTodoBuf = false
				p.mu.Unlock()
				if clearNew {
					p.setTextVal(sigInboxNewTodoText, "")
					p.setTextVal(sigInboxNewTodoDue, "")
				}

				snap := p.snapshot()
				pal := theme.For(snap.dark)

				if canFetchClient(p.client) && p.initialLoaded.CompareAndSwap(false, true) {
					p.fetchAll()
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
				activeFilter := p.activeFilter
				prioFilter := p.prioFilter

				projectLabel := func(key string) string {
					if key == "" {
						return ""
					}
					if lbl := snap.projectNames[key]; lbl != "" {
						return lbl
					}
					return key
				}

				ui.ScrollView().
					Key("inbox-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(pal.CanvasBg)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(24, 28, 44, 28)).Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.MaxWidth(880), style.Gap(14)).Children(func() {
								// 1. Editorial Page Header (1:1 ActionInboxView.tsx .action-inbox-header)
								p.renderHeader(pal, snap, allCount)

								if strings.TrimSpace(snap.lastErr) != "" {
									ui.Row().
										Key("inbox-error-banner").
										Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(10), style.Radius(10), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red), style.Align(style.Center)).
										Children(func() {
											if ic := theme.Icon("alert-triangle"); ic != nil {
												ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Red), style.NoShrink(true))
											}
											ui.Text(snap.lastErr).Style(style.FontSize(12), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(0))
											retryErrBtn := braunBtn(pal, "inbox-err-retry", "refresh", "重试", toneNeutral, 26)
											retryErrBtn.OnClick(func() {
												p.fetchAll()
											})
										})
								}

								// 2. Quick-Add Personal Todo Bar (1:1 ActionInboxView.tsx .action-inbox-add-bar)
								p.renderQuickAddBar(pal)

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
								p.renderToolbar(pal, tabs)

								// 4. Schedule Sub-header Banner (ONLY on "定时提醒" tab)
								if activeFilter == "schedule" {
									ui.Row().
										Key("inbox-schedule-banner").
										Style(style.Width(style.Fill), style.Padding(10, 14), style.Radius(10), style.Background(pal.WellBg.Alpha(0.65)), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(10), style.Wrap(true)).
										Children(func() {
											ui.Column().Style(style.Gap(2), style.Grow(1), style.MinWidth(0)).Children(func() {
												ui.Text("定时提醒与巡检").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
												ui.Text("巡检正常静默归档，异常自动置顶强提醒；可在任意会话右侧「定时任务」面板创建新提醒。").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
											})
										})
								}

								// 5. Flat Card Stream OR Clean Unified Empty State.
								// Wrapped in a child ui.Dynamic subscribed to search so live filtering
								// never remounts the toolbar or drops focus from the search input.
								ui.Dynamic(func() {
									searchQ := strings.ToLower(strings.TrimSpace(p.textSig(sigInboxSearch).Get()))

									matchesSearchAndPrio := func(text, extra, prio string) bool {
										effPrio := strings.ToLower(strings.TrimSpace(prio))
										if effPrio == "" {
											effPrio = "medium"
										}
										if prioFilter != "all" && effPrio != prioFilter {
											return false
										}
										if searchQ == "" {
											return true
										}
										return strings.Contains(strings.ToLower(text), searchQ) ||
											strings.Contains(strings.ToLower(extra), searchQ)
									}

									// Build strictly-scoped visible slices per active filter (1:1 ActionInboxView.tsx:324-398).
									var visiblePatrolAlerts []api.SessionSchedule
									if activeFilter == "all" {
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
									if activeFilter == "all" || activeFilter == "today" || activeFilter == "todo" {
										for _, td := range openTodos {
											if activeFilter == "today" && !isInboxTodayOrHigh(td.DueDate, td.Priority, now) {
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
									if activeFilter == "all" || activeFilter == "today" || activeFilter == "meeting" {
										for _, act := range openMeetings {
											if activeFilter == "today" && !isInboxTodayOrHigh(act.DueDate, act.Priority, now) {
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
									if activeFilter == "all" || activeFilter == "approvals" {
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
									if activeFilter == "schedule" {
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
									if activeFilter == "done" {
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

									if isEmptyView {
										p.renderEmptyState(pal, snap.runningSessions)
										return
									}

									ui.Column().Key("inbox-list").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
										// 5a. Pinned Patrol Anomaly Alerts (at top of "全部" tab)
										for _, sch := range visiblePatrolAlerts {
											p.renderPinnedPatrolAlertCard(pal, sch)
										}

										// 5b. Open Personal Todos (all / today / todo)
										for _, td := range visibleOpenTodos {
											p.renderOpenTodoCard(pal, snap, td, now, projectLabel(td.ProjectKey))
										}

										// 5c. Open Meeting Action Items (all / today / meeting)
										for _, act := range visibleOpenMeetings {
											p.renderOpenMeetingActionCard(pal, snap, act, now, projectLabel(act.ProjectKey))
										}

										// 5d. Pending Approvals, Concierge Decisions, & Noosphere PreFlights (all / approvals)
										for _, ap := range visibleApprovals {
											p.renderApprovalCard(pal, ap)
										}
										for _, d := range visibleDecisions {
											p.renderConciergeDecisionCard(pal, d)
										}
										for _, pf := range visiblePreFlights {
											p.renderPreFlightCard(pal, pf)
										}

										// 5e. Scheduled Tasks (ONLY on "定时提醒" tab)
										for _, sch := range visibleSchedules {
											p.renderScheduleCard(pal, sch)
										}

										// 5f. Completed Items (ONLY on "已完成" tab)
										for _, td := range visibleDoneTodos {
											p.renderDoneTodoCard(pal, snap, td, projectLabel(td.ProjectKey))
										}
										for _, act := range visibleDoneMeetings {
											p.renderDoneMeetingActionCard(pal, snap, act, projectLabel(act.ProjectKey))
										}
									})
								})
							})
						})
					})
			})
		})
}

func (p *InboxPage) renderHeader(pal theme.Palette, snap inboxSnapshot, allCount int) {
	ui.Row().
		Key("inbox-header").
		Style(style.Width(style.Fill), style.Align(style.Start), style.Justify(style.SpaceBetween), style.Gap(14), style.Wrap(true)).
		Role(ui.RoleRegion).
		Label("行动收件箱顶栏").
		Children(func() {
			ui.Column().Style(style.Gap(4), style.Grow(1), style.MinWidth(220)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					if bmp := theme.UIIconBitmap("inbox"); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(22), style.Height(22), style.NoShrink(true))
					} else if ic := theme.Icon("tasks"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(18), style.TextColor(pal.Ink), style.NoShrink(true))
					}
					ui.Text("待办与决策中心").Style(style.FontSize(19.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
					if allCount > 0 {
						ui.Box().
							Style(style.Padding(2, 8), style.Radius(99), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
							Children(func() {
								ui.Textf("%d", allCount).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
							})
					}
				})
				ui.Text("聚合个人待办、会议行动项、定时提醒与跨会话待审批及待决策。").Style(style.FontSize(12), style.TextColor(pal.Muted))
			})

			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if snap.runningSessions > 0 {
					ui.Row().
						Style(style.Padding(4, 10), style.Gap(5), style.Radius(99), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true)).
						Children(func() {
							if ic := theme.Icon("bolt"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Orange), style.NoShrink(true))
							}
							ui.Textf("%d 个后台运行中", snap.runningSessions).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(pal.Ink), style.SingleLine(true))
						})
				}
				if snap.loading {
					theme.LiveSpinner(pal, 14)
				}
				refBtn := braunBtn(pal, "inbox-refresh", "refresh", "刷新", toneNeutral, 28)
				refBtn.OnClick(func() {
					p.fetchAll()
				})
			})
		})
}

func (p *InboxPage) renderQuickAddBar(pal theme.Palette) {
	submitFn := func() {
		txt := strings.TrimSpace(p.textVal(sigInboxNewTodoText))
		if txt != "" {
			p.createTodo(api.OfficeTodoItem{
				Text:     txt,
				Status:   "open",
				Priority: p.newTodoPrio,
				DueDate:  strings.TrimSpace(p.textVal(sigInboxNewTodoDue)),
			})
		}
	}

	ui.Row().
		Key("inbox-todo-quick-add").
		Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(11), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center), style.Wrap(true)).
		Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Subtle), style.NoShrink(true))
			}
			ui.TextInput(p.textSig(sigInboxNewTodoText)).
				Placeholder("输入待办事项，按 Enter 快速添加…").
				OnSubmit(submitFn).
				Key("todo-new-text").
				Style(
					style.PlaceholderColor(pal.Subtle),
					style.Height(28),
					style.Padding(0, 6),
					style.Background(pal.CardBg),
					style.BorderWidth(0),
					style.BorderColor(style.Transparent),
					style.FontSize(13),
					style.TextColor(pal.Ink),
					style.Grow(1),
					style.MinWidth(200),
				).
				Label("新增个人待办")

			ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
				for _, pr := range []struct{ id, lbl string }{
					{"high", "高"},
					{"medium", "中"},
					{"low", "低"},
				} {
					pr := pr
					btn := braunFilterPill(pal, "todo-new-prio-"+pr.id, pr.lbl, p.newTodoPrio == pr.id)
					btn.OnClick(func() {
						p.newTodoPrio = pr.id
						p.bump()
					})
				}
			})

			ui.TextInput(p.textSig(sigInboxNewTodoDue)).
				Placeholder("YYYY-MM-DD").
				OnSubmit(submitFn).
				Key("todo-new-due").
				Style(
					style.PlaceholderColor(pal.Subtle),
					style.Width(112),
					style.Height(28),
					style.Padding(0, 8),
					style.Radius(7),
					style.Background(pal.WellBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.FontSize(11.5),
					style.TextColor(pal.Ink),
				).
				Label("待办截止日期")

			addBtn := braunBtn(pal, "todo-add-btn", "", "添加", tonePrimary, 28)
			addBtn.OnClick(submitFn)
		})
}

func (p *InboxPage) renderToolbar(pal theme.Palette, tabs []struct {
	id, lbl string
	cnt     int
}) {
	searchSig := p.textSig(sigInboxSearch)

	ui.Column().
		Key("inbox-toolbar").
		Style(style.Width(style.Fill), style.Padding(0, 0, 10, 0), style.Gap(8), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
				// Braun segmented filter trough (1:1 .action-inbox-filters)
				troughAttrs := []style.Attr{
					style.Padding(3, 3),
					style.Gap(2),
					style.Radius(9),
					style.Background(pal.WellBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Wrap(true),
					style.NoShrink(true),
				}
				if !pal.Dark {
					troughAttrs = append(troughAttrs, style.Shadow(style.BoxShadow{
						X:     0,
						Y:     1,
						Blur:  2,
						Color: style.RGBA(24, 23, 19, 0.06),
						Inset: true,
					}))
				}
				ui.Row().Style(troughAttrs...).Children(func() {
					for _, f := range tabs {
						f := f
						active := p.activeFilter == f.id
						lbl := f.lbl
						if f.cnt > 0 {
							lbl = fmt.Sprintf("%s (%d)", f.lbl, f.cnt)
						}
						btn := braunFilterPill(pal, "inbox-flt-"+f.id, lbl, active)
						btn.OnClick(func() {
							p.activeFilter = f.id
							p.bump()
						})
					}
				})

				// Right: compact search + priority filter
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Row().
						Style(style.Height(28), style.Padding(0, 8), style.Gap(5), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).
						Children(func() {
							if ic := theme.Icon("search"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(12), style.TextColor(pal.Subtle), style.NoShrink(true))
							}
							ui.TextInput(searchSig).
								Placeholder("搜索…").
								Key("inbox-search-in").
								Style(
									style.PlaceholderColor(pal.Subtle),
									style.Width(124),
									style.Height(24),
									style.Background(pal.CardBg),
									style.BorderWidth(0),
									style.BorderColor(style.Transparent),
									style.FontSize(12),
									style.TextColor(pal.Ink),
								).
								Label("搜索待办")

							ui.Show(func() bool { return searchSig.Get() != "" }, func() {
								clr := ui.ButtonBase().Key("inbox-search-clear").
									Style(
										style.Width(18),
										style.Height(18),
										style.Hover(style.Background(pal.WellBg)),
										style.Align(style.Center),
										style.Justify(style.Center),
										style.Radius(4),
										style.Cursor(style.CursorPointer),
									).
									Label("清空搜索")
								clr.Children(func() {
									if ic := theme.Icon("x"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Muted))
									}
								})
								clr.OnClick(func() {
									searchSig.Set("")
								})
							})
						})

					if p.activeFilter != "schedule" && p.activeFilter != "approvals" {
						ui.Row().Style(style.Padding(2, 2), style.Gap(1), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
							for _, pf := range []struct{ id, lbl string }{
								{"all", "全部"},
								{"high", "高"},
								{"medium", "中"},
								{"low", "低"},
							} {
								pf := pf
								btn := braunFilterPill(pal, "todo-prio-flt-"+pf.id, pf.lbl, p.prioFilter == pf.id)
								btn.OnClick(func() {
									p.prioFilter = pf.id
									p.bump()
								})
							}
						})
					}
				})
			})
		})
}

func (p *InboxPage) renderEmptyState(pal theme.Palette, runningSessions int) {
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

	ui.Column().
		Key("inbox-empty-state").
		Style(style.Width(style.Fill), style.Padding(36, 20), style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Radius(12), style.Background(pal.WellBg.Alpha(0.5)), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Box().
				Style(style.Width(42), style.Height(42), style.Radius(21), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(20), style.TextColor(pal.Ink))
					}
				})
			ui.Text(title).Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(pal.Ink))
			ui.Text(subtitle).Style(style.FontSize(12.5), style.TextColor(pal.Muted))
		})
}

// inboxItemCard renders a flat clean Braun ET66 item card matching .action-inbox-card.
func inboxItemCard(pal theme.Palette, key string, accent style.Color, bg style.Color, border style.Color, fn func()) {
	if !bg.IsSet() || bg.A == 0 {
		bg = pal.CardBg
	}
	if !border.IsSet() || border.A == 0 {
		border = pal.Border
	}
	padLeft := float32(14)
	if accent.IsSet() && accent.A > 0 {
		padLeft = 16
	}
	el := ui.Column()
	if key != "" {
		el.Key(key)
	}
	el.Style(
		style.Width(style.Fill),
		style.Radius(10),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Padding(11, 14, 11, padLeft),
		style.Gap(7),
	).Children(func() {
		if accent.IsSet() && accent.A > 0 {
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(3), style.Background(accent), style.Radius(10, 0, 0, 10))
		}
		fn()
	})
}

func (p *InboxPage) renderPinnedPatrolAlertCard(pal theme.Palette, sch api.SessionSchedule) {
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
	inboxItemCard(pal, "patrol-alert-"+sch.ID, pal.Red, pal.RedSoft.Alpha(0.35), pal.Red.Alpha(0.42), func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				if ic := theme.Icon("alert-triangle"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Red), style.NoShrink(true))
				}
				ui.Text(name).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(pal.Ink))
				braunBadge("巡检异常", pal.SubmitInk, pal.Red)
				if cad := formatScheduleCadence(sch); cad != "" {
					braunBadge(cad, pal.Red, pal.RedSoft)
				}
				if sch.SessionTitle != "" {
					braunBadge(sch.SessionTitle, pal.Muted, pal.WellBg)
				}
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if sch.LastRunAt != "" {
					ui.Text(formatCompactTime(sch.LastRunAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
				}
				if sch.AgentID != "" && sch.SessionID != "" {
					btn := braunBtn(pal, "patrol-open-"+sch.ID, "chat", "进入排查", toneDanger, 26)
					btn.OnClick(func() {
						p.openSession(sch.AgentID, sch.SessionID)
					})
				}
			})
		})
		if summary != "" {
			ui.Box().Style(style.Width(style.Fill), style.Padding(6, 9), style.Radius(7), style.Background(pal.RedSoft.Alpha(0.7))).Children(func() {
				ui.Text(truncateRunes(summary, 220)).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Red))
			})
		}
	})
}

func (p *InboxPage) renderOpenTodoCard(pal theme.Palette, snap inboxSnapshot, td api.OfficeTodoItem, now time.Time, projLabel string) {
	overdue := isOverdueDate(td.DueDate, now)
	var acc style.Color
	if overdue {
		acc = pal.Red
	} else if strings.EqualFold(td.Priority, "high") {
		acc = pal.Orange
	}
	calKey := "todo:" + td.ID

	inboxItemCard(pal, "todo-row-"+td.ID, acc, style.Color{}, style.Color{}, func() {
		if p.editingTodoID == td.ID {
			p.renderTodoInlineEditor(pal, td)
			return
		}

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(10)).Children(func() {
			// Circular completion checkbox
			chk := ui.ButtonBase().Key("todo-chk-"+td.ID).
				Style(
					style.Width(19),
					style.Height(19),
					style.Margin(2, 0, 0, 0),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Radius(10),
					style.Background(pal.CardBg),
					style.BorderWidth(1.5),
					style.BorderColor(pal.BorderStrong),
					style.Hover(style.Background(pal.EmeraldSoft), style.BorderColor(pal.Emerald)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("完成待办 " + td.Text)
			chk.OnClick(func() {
				nextStatus := "done"
				p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &nextStatus})
			})

			// Main column: Title -> Clamped Note -> Metadata chips
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(td.Text).Style(style.FontSize(13.5), style.FontWeight(580), style.TextColor(pal.Ink))
				if strings.TrimSpace(td.Note) != "" {
					p.renderExpandableNote(pal, "todo-note-"+td.ID, td.Note)
				}
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					// Priority chip (click to cycle high -> medium -> low)
					fg, bg := priorityColors(pal, td.Priority)
					prioBtn := ui.ButtonBase().Key("todo-prio-"+td.ID).
						Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Label("切换优先级 " + td.ID)
					prioBtn.Children(func() {
						ui.Text(priorityLabel(td.Priority)+"优先级").Style(style.FontSize(10.5), style.FontWeight(620), style.TextColor(fg), style.SingleLine(true))
					})
					prioBtn.OnClick(func() {
						nextP := nextPriority(td.Priority)
						p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Priority: &nextP})
					})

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
						braunMonoBadge(dueLbl, dueFg, dueBg)
					}
					if recLbl := formatRecurrenceLabel(td.Recurrence); recLbl != "" {
						braunBadge(recLbl, pal.Violet, pal.VioletSoft)
					}
					if td.ReminderAt != "" {
						remFg, remBg := pal.Orange, pal.OrangeSoft
						if td.ReminderSentAt != "" {
							remFg, remBg = pal.Subtle, pal.WellBg
						}
						braunMonoBadge("提醒 "+formatCompactTime(td.ReminderAt), remFg, remBg)
					}
					if projLabel != "" {
						braunBadge(projLabel, pal.Muted, pal.WellBg)
					}
					if td.Owner != "" {
						braunBadge(td.Owner, pal.Blue, pal.BlueSoft)
					}
					if decLbl := formatDecisionCalibrationLabel(td.LastDecision); decLbl != "" {
						braunBadge(decLbl, pal.Violet, pal.VioletSoft)
					}
					if aid, sid, ok := parseScopeSessionKey(td.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[td.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(pal, "todo-sess-"+td.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						jumpBtn.OnClick(func() {
							p.openSession(aid, sid)
						})
					}
				})
			})

			// Right compact action buttons
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				calTone := toneGhost
				if p.calibratingKey == calKey {
					calTone = toneAccentSoft
				}
				calBtn := braunBtn(pal, "todo-cal-"+td.ID, "shield-check", "", calTone, 24).
					Tooltip("决策校准反馈").
					Label("决策校准 " + td.Text)
				calBtn.OnClick(func() {
					if p.calibratingKey == calKey {
						p.calibratingKey = ""
					} else {
						p.calibratingKey = calKey
					}
					p.setTextVal(sigInboxCalibrationNote, "")
					p.bump()
				})
				editBtn := braunBtn(pal, "todo-edit-"+td.ID, "edit", "", toneGhost, 24).
					Tooltip("编辑待办").
					Label("编辑待办 " + td.Text)
				editBtn.OnClick(func() {
					p.editingMtgID = ""
					p.editingTodoID = td.ID
					p.setTextVal(sigInboxEditTodoText, td.Text)
					p.setTextVal(sigInboxEditTodoNote, td.Note)
					p.setTextVal(sigInboxEditTodoDue, td.DueDate)
					p.editTodoPrioBuf = normalizePrio(td.Priority)
					p.bump()
				})
				delBtn := braunBtn(pal, "todo-del-"+td.ID, "trash", "", toneGhost, 24).
					Tooltip("删除待办").
					Label("删除待办 " + td.Text)
				delBtn.OnClick(func() {
					p.deleteTodo(td.ID)
				})
			})
		})

		if p.calibratingKey == calKey {
			p.renderCalibrationTray(pal, calKey, func(decision string) {
				note := strings.TrimSpace(p.textVal(sigInboxCalibrationNote))
				p.calibratingKey = ""
				p.setTextVal(sigInboxCalibrationNote, "")
				p.bump()
				p.submitTodoFeedback(td.ID, decision, note)
			})
		}
	})
}

func (p *InboxPage) renderTodoInlineEditor(pal theme.Palette, td api.OfficeTodoItem) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		braunInput(pal, "todo-edit-text-"+td.ID, p.textSig(sigInboxEditTodoText), "待办标题").Style(style.Width(style.Fill))
		braunTextArea(pal, "todo-edit-note-"+td.ID, p.textSig(sigInboxEditTodoNote), "详情 / 备注（可选）", 62)
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					for _, pr := range []struct{ id, lbl string }{
						{"high", "高"},
						{"medium", "中"},
						{"low", "低"},
					} {
						pr := pr
						btn := braunFilterPill(pal, "todo-edit-prio-"+td.ID+"-"+pr.id, pr.lbl, p.editTodoPrioBuf == pr.id)
						btn.OnClick(func() {
							p.editTodoPrioBuf = pr.id
							p.bump()
						})
					}
				})
				braunInput(pal, "todo-edit-due-"+td.ID, p.textSig(sigInboxEditTodoDue), "截止 YYYY-MM-DD").Style(style.Width(136))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				cancel := braunBtn(pal, "todo-edit-cancel-"+td.ID, "", "取消", toneNeutral, 26)
				cancel.OnClick(func() {
					p.editingTodoID = ""
					p.bump()
				})
				save := braunBtn(pal, "todo-edit-save-"+td.ID, "check", "保存", tonePrimary, 26)
				save.OnClick(func() {
					txt := strings.TrimSpace(p.textVal(sigInboxEditTodoText))
					note := strings.TrimSpace(p.textVal(sigInboxEditTodoNote))
					due := strings.TrimSpace(p.textVal(sigInboxEditTodoDue))
					prio := normalizePrio(p.editTodoPrioBuf)
					p.editingTodoID = ""
					p.bump()
					if txt != "" {
						p.patchTodo(td.ID, api.OfficeTodoPatchRequest{
							Text:     &txt,
							Note:     &note,
							DueDate:  &due,
							Priority: &prio,
						})
					}
				})
			})
		})
	})
}

func (p *InboxPage) renderOpenMeetingActionCard(pal theme.Palette, snap inboxSnapshot, act api.MeetingActionItem, now time.Time, projLabel string) {
	overdue := isOverdueDate(act.DueDate, now)
	acc := pal.Orange
	if overdue {
		acc = pal.Red
	}
	calKey := "mtg:" + act.ID

	inboxItemCard(pal, "mtg-row-"+act.ID, acc, style.Color{}, style.Color{}, func() {
		if p.editingMtgID == act.ID {
			p.renderMeetingActionInlineEditor(pal, act)
			return
		}

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(10)).Children(func() {
			chk := ui.ButtonBase().Key("mtg-chk-"+act.ID).
				Style(
					style.Width(19),
					style.Height(19),
					style.Margin(2, 0, 0, 0),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Radius(10),
					style.Background(pal.CardBg),
					style.BorderWidth(1.5),
					style.BorderColor(pal.BorderStrong),
					style.Hover(style.Background(pal.EmeraldSoft), style.BorderColor(pal.Emerald)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("完成会议行动项 " + act.Text)
			chk.OnClick(func() {
				p.toggleMeetingAction(act, true)
			})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(act.Text).Style(style.FontSize(13.5), style.FontWeight(580), style.TextColor(pal.Ink))
				if strings.TrimSpace(act.Note) != "" {
					p.renderExpandableNote(pal, "mtg-note-"+act.ID, act.Note)
				}
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					// Priority chip (click to cycle)
					fg, bg := priorityColors(pal, act.Priority)
					prioBtn := ui.ButtonBase().Key("mtg-prio-"+act.ID).
						Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Label("切换会议行动项优先级 " + act.ID)
					prioBtn.Children(func() {
						ui.Text(priorityLabel(act.Priority)+"优先级").Style(style.FontSize(10.5), style.FontWeight(620), style.TextColor(fg), style.SingleLine(true))
					})
					prioBtn.OnClick(func() {
						nextP := nextPriority(act.Priority)
						p.patchMeetingAction(api.MeetingActionItemPatchRequest{
							MeetingID: act.MeetingID,
							ItemID:    act.ID,
							Priority:  &nextP,
						})
					})

					// Clickable Meeting source chip -> jumps to RouteMeetings
					mtgTitle := strings.TrimSpace(act.MeetingTitle)
					if mtgTitle == "" {
						mtgTitle = "会议纪要"
					}
					mtgChip := ui.ButtonBase().Key("mtg-src-"+act.ID).
						Style(style.Padding(2, 8), style.Gap(4), style.Radius(99), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange.Alpha(0.3)), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Tooltip("查看会议纪要：" + mtgTitle).
						Label("打开会议 " + mtgTitle)
					mtgChip.Children(func() {
						if ic := theme.Icon("mic"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Orange), style.NoShrink(true))
						}
						ui.Text(truncateRunes(mtgTitle, 24)).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pal.Orange), style.SingleLine(true))
					})
					mtgChip.OnClick(func() {
						p.openMeeting(act.MeetingID)
					})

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
						braunMonoBadge(dueLbl, dueFg, dueBg)
					}
					if act.Owner != "" {
						braunBadge(act.Owner, pal.Blue, pal.BlueSoft)
					}
					if recLbl := formatRecurrenceLabel(act.Recurrence); recLbl != "" {
						braunBadge(recLbl, pal.Violet, pal.VioletSoft)
					}
					if act.ReminderAt != "" {
						remFg, remBg := pal.Orange, pal.OrangeSoft
						if act.ReminderSentAt != "" {
							remFg, remBg = pal.Subtle, pal.WellBg
						}
						braunMonoBadge("提醒 "+formatCompactTime(act.ReminderAt), remFg, remBg)
					}
					if projLabel != "" {
						braunBadge(projLabel, pal.Muted, pal.WellBg)
					}
					if decLbl := formatDecisionCalibrationLabel(act.LastDecision); decLbl != "" {
						braunBadge(decLbl, pal.Violet, pal.VioletSoft)
					}
					if aid, sid, ok := parseScopeSessionKey(act.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[act.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(pal, "mtg-sess-"+act.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						jumpBtn.OnClick(func() {
							p.openSession(aid, sid)
						})
					}
				})
			})

			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				calTone := toneGhost
				if p.calibratingKey == calKey {
					calTone = toneAccentSoft
				}
				calBtn := braunBtn(pal, "mtg-cal-"+act.ID, "shield-check", "", calTone, 24).
					Tooltip("决策校准反馈").
					Label("决策校准 " + act.Text)
				calBtn.OnClick(func() {
					if p.calibratingKey == calKey {
						p.calibratingKey = ""
					} else {
						p.calibratingKey = calKey
					}
					p.setTextVal(sigInboxCalibrationNote, "")
					p.bump()
				})
				editBtn := braunBtn(pal, "mtg-edit-"+act.ID, "edit", "", toneGhost, 24).
					Tooltip("编辑会议行动项").
					Label("编辑会议行动项 " + act.Text)
				editBtn.OnClick(func() {
					p.editingTodoID = ""
					p.editingMtgID = act.ID
					p.setTextVal(sigInboxEditMtgText, act.Text)
					p.setTextVal(sigInboxEditMtgNote, act.Note)
					p.setTextVal(sigInboxEditMtgOwner, act.Owner)
					p.setTextVal(sigInboxEditMtgDue, act.DueDate)
					p.editMtgPrioBuf = normalizePrio(act.Priority)
					p.bump()
				})
				delBtn := braunBtn(pal, "mtg-del-"+act.ID, "trash", "", toneGhost, 24).
					Tooltip("删除会议行动项").
					Label("删除会议行动项 " + act.Text)
				delBtn.OnClick(func() {
					p.deleteMeetingAction(act.MeetingID, act.ID)
				})
			})
		})

		if p.calibratingKey == calKey {
			p.renderCalibrationTray(pal, calKey, func(decision string) {
				note := strings.TrimSpace(p.textVal(sigInboxCalibrationNote))
				p.calibratingKey = ""
				p.setTextVal(sigInboxCalibrationNote, "")
				p.bump()
				p.submitMeetingActionFeedback(act.MeetingID, act.ID, decision, note)
			})
		}
	})
}

func (p *InboxPage) renderMeetingActionInlineEditor(pal theme.Palette, act api.MeetingActionItem) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		braunInput(pal, "mtg-edit-text-"+act.ID, p.textSig(sigInboxEditMtgText), "行动项内容").Style(style.Width(style.Fill))
		braunTextArea(pal, "mtg-edit-note-"+act.ID, p.textSig(sigInboxEditMtgNote), "详情 / 备注（可选）", 62)
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				braunInput(pal, "mtg-edit-owner-"+act.ID, p.textSig(sigInboxEditMtgOwner), "负责人").Style(style.Width(104))
				ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					for _, pr := range []struct{ id, lbl string }{
						{"high", "高"},
						{"medium", "中"},
						{"low", "低"},
					} {
						pr := pr
						btn := braunFilterPill(pal, "mtg-edit-prio-"+act.ID+"-"+pr.id, pr.lbl, p.editMtgPrioBuf == pr.id)
						btn.OnClick(func() {
							p.editMtgPrioBuf = pr.id
							p.bump()
						})
					}
				})
				braunInput(pal, "mtg-edit-due-"+act.ID, p.textSig(sigInboxEditMtgDue), "截止 YYYY-MM-DD").Style(style.Width(136))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				cancel := braunBtn(pal, "mtg-edit-cancel-"+act.ID, "", "取消", toneNeutral, 26)
				cancel.OnClick(func() {
					p.editingMtgID = ""
					p.bump()
				})
				save := braunBtn(pal, "mtg-edit-save-"+act.ID, "check", "保存", tonePrimary, 26)
				save.OnClick(func() {
					txt := strings.TrimSpace(p.textVal(sigInboxEditMtgText))
					note := strings.TrimSpace(p.textVal(sigInboxEditMtgNote))
					owner := strings.TrimSpace(p.textVal(sigInboxEditMtgOwner))
					due := strings.TrimSpace(p.textVal(sigInboxEditMtgDue))
					prio := normalizePrio(p.editMtgPrioBuf)
					p.editingMtgID = ""
					p.bump()
					if txt != "" {
						p.patchMeetingAction(api.MeetingActionItemPatchRequest{
							MeetingID: act.MeetingID,
							ItemID:    act.ID,
							Text:      &txt,
							Note:      &note,
							Owner:     &owner,
							DueDate:   &due,
							Priority:  &prio,
						})
					}
				})
			})
		})
	})
}

func (p *InboxPage) renderDoneTodoCard(pal theme.Palette, snap inboxSnapshot, td api.OfficeTodoItem, projLabel string) {
	inboxItemCard(pal, "done-todo-"+td.ID, style.Color{}, pal.WellBg.Alpha(0.55), pal.Border, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(10)).Children(func() {
			chk := ui.ButtonBase().Key("done-todo-chk-"+td.ID).
				Style(
					style.Width(19),
					style.Height(19),
					style.Margin(2, 0, 0, 0),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Radius(10),
					style.Background(pal.Ink.Alpha(0.75)),
					style.BorderWidth(1),
					style.BorderColor(pal.Ink.Alpha(0.75)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("恢复待办 " + td.Text)
			chk.Children(func() {
				if ic := theme.Icon("check"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.SubmitInk))
				}
			})
			chk.OnClick(func() {
				openStatus := "open"
				p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &openStatus})
			})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(td.Text).Style(style.FontSize(13.2), style.FontWeight(520), style.TextColor(pal.Subtle))
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					braunBadge("个人待办", pal.Subtle, pal.CardBg)
					if recLbl := formatRecurrenceLabel(td.Recurrence); recLbl != "" {
						braunBadge(recLbl, pal.Subtle, pal.CardBg)
					}
					if projLabel != "" {
						braunBadge(projLabel, pal.Subtle, pal.CardBg)
					}
					if aid, sid, ok := parseScopeSessionKey(td.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[td.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(pal, "done-todo-sess-"+td.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						jumpBtn.OnClick(func() {
							p.openSession(aid, sid)
						})
					}
				})
			})

			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				restoreBtn := braunBtn(pal, "done-todo-restore-"+td.ID, "refresh", "恢复未完成", toneGhost, 24).
					Label("恢复未完成 " + td.Text)
				restoreBtn.OnClick(func() {
					openStatus := "open"
					p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &openStatus})
				})
				delBtn := braunBtn(pal, "done-todo-del-"+td.ID, "trash", "", toneGhost, 24).
					Tooltip("删除已完成待办").
					Label("删除已完成待办 " + td.Text)
				delBtn.OnClick(func() {
					p.deleteTodo(td.ID)
				})
			})
		})
	})
}

func (p *InboxPage) renderDoneMeetingActionCard(pal theme.Palette, snap inboxSnapshot, act api.MeetingActionItem, projLabel string) {
	inboxItemCard(pal, "done-mtg-"+act.ID, pal.Orange.Alpha(0.45), pal.WellBg.Alpha(0.55), pal.Border, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(10)).Children(func() {
			chk := ui.ButtonBase().Key("done-mtg-chk-"+act.ID).
				Style(
					style.Width(19),
					style.Height(19),
					style.Margin(2, 0, 0, 0),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Radius(10),
					style.Background(pal.Ink.Alpha(0.75)),
					style.BorderWidth(1),
					style.BorderColor(pal.Ink.Alpha(0.75)),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("恢复会议行动项 " + act.Text)
			chk.Children(func() {
				if ic := theme.Icon("check"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.SubmitInk))
				}
			})
			chk.OnClick(func() {
				p.toggleMeetingAction(act, false)
			})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text(act.Text).Style(style.FontSize(13.2), style.FontWeight(520), style.TextColor(pal.Subtle))
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					mtgTitle := strings.TrimSpace(act.MeetingTitle)
					if mtgTitle == "" {
						mtgTitle = "会议纪要"
					}
					mtgChip := ui.ButtonBase().Key("done-mtg-src-"+act.ID).
						Style(style.Padding(2, 8), style.Gap(4), style.Radius(99), style.Background(pal.OrangeSoft.Alpha(0.7)), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Label("打开会议 " + mtgTitle)
					mtgChip.Children(func() {
						if ic := theme.Icon("mic"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Orange), style.NoShrink(true))
						}
						ui.Text(truncateRunes(mtgTitle, 24)).Style(style.FontSize(10.5), style.FontWeight(580), style.TextColor(pal.Orange), style.SingleLine(true))
					})
					mtgChip.OnClick(func() {
						p.openMeeting(act.MeetingID)
					})
					if act.Owner != "" {
						braunBadge(act.Owner, pal.Subtle, pal.CardBg)
					}
					if projLabel != "" {
						braunBadge(projLabel, pal.Subtle, pal.CardBg)
					}
					if aid, sid, ok := parseScopeSessionKey(act.LinkedSessionKey); ok {
						sessLbl := snap.sessionTitles[act.LinkedSessionKey]
						if sessLbl == "" {
							sessLbl = "跳转关联会话"
						}
						jumpBtn := braunBtn(pal, "done-mtg-sess-"+act.ID, "chat", truncateRunes(sessLbl, 18), toneNeutral, 22)
						jumpBtn.OnClick(func() {
							p.openSession(aid, sid)
						})
					}
				})
			})

			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				restoreBtn := braunBtn(pal, "done-mtg-restore-"+act.ID, "refresh", "恢复未完成", toneGhost, 24).
					Label("恢复未完成 " + act.Text)
				restoreBtn.OnClick(func() {
					p.toggleMeetingAction(act, false)
				})
				delBtn := braunBtn(pal, "done-mtg-del-"+act.ID, "trash", "", toneGhost, 24).
					Tooltip("删除已完成会议行动项").
					Label("删除已完成会议行动项 " + act.Text)
				delBtn.OnClick(func() {
					p.deleteMeetingAction(act.MeetingID, act.ID)
				})
			})
		})
	})
}

func (p *InboxPage) renderApprovalCard(pal theme.Palette, ap api.Approval) {
	inboxItemCard(pal, "inbox-ap-"+ap.ID, pal.Amber, style.Color{}, style.Color{}, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				braunBadge("待审批", pal.Amber, pal.AmberSoft)
				if ap.AgentID != "" {
					braunMonoBadge(ap.AgentID, pal.Muted, pal.WellBg)
				}
				ui.Text(ap.Title).Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(pal.Ink))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if ap.AgentID != "" && ap.SessionID != "" {
					openBtn := braunBtn(pal, "ap-open-"+ap.ID, "chat", "查看会话", toneNeutral, 26)
					openBtn.OnClick(func() {
						p.openSession(ap.AgentID, ap.SessionID)
					})
				}
				rejBtn := braunBtn(pal, "ap-reject-"+ap.ID, "x", "拒绝", toneDanger, 26)
				rejBtn.OnClick(func() {
					p.decideApproval(ap, false)
				})
				okBtn := braunBtn(pal, "ap-approve-"+ap.ID, "check", "允许执行", toneSuccess, 26)
				okBtn.OnClick(func() {
					p.decideApproval(ap, true)
				})
			})
		})
		if ap.Detail != "" {
			ui.Text(truncateRunes(ap.Detail, 260)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		}
	})
}

func (p *InboxPage) renderConciergeDecisionCard(pal theme.Palette, d api.ConciergePendingDecision) {
	inboxItemCard(pal, "inbox-dec-"+d.ID, pal.Violet, style.Color{}, style.Color{}, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				braunBadge("分身待决", pal.Violet, pal.VioletSoft)
				if d.Level != "" {
					braunMonoBadge(d.Level, pal.Orange, pal.OrangeSoft)
				}
				if d.RealmName != "" {
					braunBadge(d.RealmName, pal.Blue, pal.BlueSoft)
				}
				ui.Text(d.Title).Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(pal.Ink))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				aid, sid := d.AgentID, d.SessionID
				if aid == "" || sid == "" {
					if a, s, ok := parseScopeSessionKey(d.SessionKey); ok {
						aid, sid = a, s
					}
				}
				if aid != "" && sid != "" {
					openBtn := braunBtn(pal, "cdec-open-"+d.ID, "chat", "跳转会话", toneNeutral, 26)
					openBtn.OnClick(func() {
						p.openSession(aid, sid)
					})
				}
				rejBtn := braunBtn(pal, "cdec-reject-"+d.ID, "x", "驳回", toneDanger, 26)
				rejBtn.OnClick(func() {
					p.resolveConciergeDecision(d.ID, "reject")
				})
				okBtn := braunBtn(pal, "cdec-approve-"+d.ID, "check", "批准", toneSuccess, 26)
				okBtn.OnClick(func() {
					p.resolveConciergeDecision(d.ID, "approve")
				})
			})
		})
		if d.Summary != "" {
			ui.Text(truncateRunes(d.Summary, 240)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		}
	})
}

func (p *InboxPage) renderPreFlightCard(pal theme.Palette, pf api.NoospherePreFlightPack) {
	pfAcc := pal.Orange
	if len(pf.TriggeredRedlines) > 0 || pf.AutonomyLevel == "L3" {
		pfAcc = pal.Red
	}
	inboxItemCard(pal, "inbox-pf-"+pf.ID, pfAcc, style.Color{}, style.Color{}, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				braunBadge("识海预审", pal.Orange, pal.OrangeSoft)
				if pf.AutonomyLevel != "" {
					braunMonoBadge(pf.AutonomyLevel, pal.Violet, pal.VioletSoft)
				}
				if len(pf.TriggeredRedlines) > 0 {
					braunBadge(fmt.Sprintf("红线 %d", len(pf.TriggeredRedlines)), pal.Red, pal.RedSoft)
				}
				ui.Text(pf.Title).Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(pal.Ink))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				rejBtn := braunBtn(pal, "ipf-reject-"+pf.ID, "x", "预审驳回", toneDanger, 26)
				rejBtn.OnClick(func() {
					p.actInboxPreFlight(pf.ID, "reject")
				})
				okBtn := braunBtn(pal, "ipf-approve-"+pf.ID, "check", "预审通过", toneSuccess, 26)
				okBtn.OnClick(func() {
					p.actInboxPreFlight(pf.ID, "approve")
				})
			})
		})
		if pf.Summary != "" {
			ui.Text(truncateRunes(pf.Summary, 240)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		}
	})
}

func (p *InboxPage) renderScheduleCard(pal theme.Palette, sch api.SessionSchedule) {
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

	inboxItemCard(pal, "sched-"+sch.ID, acc, bg, border, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true), style.Grow(1), style.MinWidth(0)).Children(func() {
				if isAlert {
					if ic := theme.Icon("alert-triangle"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Red), style.NoShrink(true))
					}
				} else if isOk {
					if ic := theme.Icon("shield-check"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Emerald), style.NoShrink(true))
					}
				} else if ic := theme.Icon("clock"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(pal.Muted), style.NoShrink(true))
				}
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(pal.Ink))
				if isAlert {
					braunBadge("巡检异常", pal.SubmitInk, pal.Red)
				} else if isOk {
					braunBadge("巡检正常", pal.Emerald, pal.EmeraldSoft)
				} else if sch.PatrolMode {
					braunBadge("巡检模式", pal.Muted, pal.WellBg)
				}
				if cadence != "" {
					cFg, cBg := pal.Muted, pal.WellBg
					if isAlert {
						cFg, cBg = pal.Red, pal.RedSoft
					} else if sch.Enabled {
						cFg, cBg = pal.Emerald, pal.EmeraldSoft
					}
					braunMonoBadge(cadence, cFg, cBg)
				}
				if sch.SessionTitle != "" {
					braunBadge(sch.SessionTitle, pal.Muted, pal.WellBg)
				}
			})

			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if sch.NextRunAt != "" {
					ui.Text("下次 "+formatCompactTime(sch.NextRunAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
				}
				toggleLbl := "已暂停"
				toggleTone := toneNeutral
				if sch.Enabled {
					toggleLbl = "已启用"
					toggleTone = toneSuccess
				}
				togBtn := braunBtn(pal, "sched-toggle-"+sch.ID, "", toggleLbl, toggleTone, 24).
					Label("开关定时提醒 " + title)
				togBtn.OnClick(func() {
					p.toggleSchedule(sch, !sch.Enabled)
				})
				runBtn := braunBtn(pal, "sched-run-"+sch.ID, "bolt", "立即执行", toneAccentSoft, 24)
				runBtn.OnClick(func() {
					p.runScheduleNow(sch.ID)
				})
				if sch.AgentID != "" && sch.SessionID != "" {
					openLbl := "进入对话"
					if isAlert {
						openLbl = "进入排查"
					}
					sessBtn := braunBtn(pal, "sched-open-"+sch.ID, "chat", openLbl, toneNeutral, 24)
					sessBtn.OnClick(func() {
						p.openSession(sch.AgentID, sch.SessionID)
					})
				}
				delBtn := braunBtn(pal, "sched-del-"+sch.ID, "trash", "", toneGhost, 24).
					Tooltip("删除定时提醒").
					Label("删除任务 " + title)
				delBtn.OnClick(func() {
					p.deleteSchedule(sch.ID)
				})
			})
		})

		if isAlert && (strings.TrimSpace(sch.LastPatrolSummary) != "" || strings.TrimSpace(sch.LastError) != "") {
			msg := strings.TrimSpace(sch.LastPatrolSummary)
			if msg == "" {
				msg = strings.TrimSpace(sch.LastError)
			}
			ui.Box().Style(style.Width(style.Fill), style.Padding(6, 9), style.Radius(7), style.Background(pal.RedSoft.Alpha(0.7))).Children(func() {
				ui.Text(truncateRunes(msg, 220)).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Red))
			})
		} else if isOk {
			summary := strings.TrimSpace(sch.LastPatrolSummary)
			if summary == "" {
				summary = "巡检正常，已静默归档"
			}
			ui.Text(truncateRunes(summary, 180)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		} else if strings.TrimSpace(sch.Prompt) != "" && strings.TrimSpace(sch.Prompt) != title {
			ui.Text(truncateRunes(strings.TrimSpace(sch.Prompt), 150)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		}
	})
}

func (p *InboxPage) renderExpandableNote(pal theme.Palette, key, rawNote string) {
	expanded := p.expandedNotes[key]
	if expanded {
		ui.Text(strings.TrimSpace(rawNote)).Style(style.FontSize(12), style.TextColor(pal.Muted))
		btn := ui.ButtonBase().Key(key+"-fold").Style(style.Padding(1, 0), style.Cursor(style.CursorPointer)).Label("收起详情")
		btn.Children(func() {
			ui.Text("收起").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Blue), style.SingleLine(true))
		})
		btn.OnClick(func() {
			p.expandedNotes[key] = false
			p.bump()
		})
		return
	}

	preview, truncated := formatInboxNotePreview(rawNote)
	ui.Text(preview).Style(style.FontSize(12), style.TextColor(pal.Muted))
	if truncated {
		btn := ui.ButtonBase().Key(key+"-expand").Style(style.Padding(1, 0), style.Cursor(style.CursorPointer)).Label("展开详情")
		btn.Children(func() {
			ui.Text("展开详情").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Blue), style.SingleLine(true))
		})
		btn.OnClick(func() {
			p.expandedNotes[key] = true
			p.bump()
		})
	}
}

func (p *InboxPage) renderCalibrationTray(pal theme.Palette, key string, onDecide func(decision string)) {
	ui.Column().
		Key("cal-tray-"+key).
		Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(7), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			braunInput(pal, "cal-note-"+key, p.textSig(sigInboxCalibrationNote), "可选一句批注（如：该项属于落地调优 / 不在我职责范围）…").Style(style.Width(style.Fill))
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(6), style.Wrap(true)).Children(func() {
				b1 := braunBtn(pal, "cal-acc-"+key, "check", "采纳执行", toneSuccess, 24)
				b1.OnClick(func() {
					onDecide("accepted")
				})
				b2 := braunBtn(pal, "cal-fix-"+key, "", "降级落地调", toneAccentSoft, 24)
				b2.OnClick(func() {
					onDecide("fix_in_execution")
				})
				b3 := braunBtn(pal, "cal-oos-"+key, "", "非我职责", toneDanger, 24)
				b3.OnClick(func() {
					onDecide("out_of_scope")
				})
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
	id := strings.TrimSpace(meetingID)
	if p.store != nil {
		p.store.Navigate(state.RouteMeetings, id)
	}
	p.mu.RLock()
	fn := p.onOpenMeeting
	p.mu.RUnlock()
	if fn != nil {
		fn(id)
	}
}

// --- Async Action Inbox Mutations ---

func (p *InboxPage) createTodo(item api.OfficeTodoItem) {
	if !canFetchClient(p.client) {
		item.ID = fmt.Sprintf("td-local-%d", time.Now().UnixNano())
		p.mu.Lock()
		p.todos = append([]api.OfficeTodoItem{item}, p.todos...)
		p.openTodoCount++
		p.clearNewTodoBuf = true
		p.mu.Unlock()
		p.syncPendingBadge()
		p.notifyUI()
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) patchTodo(id string, patch api.OfficeTodoPatchRequest) {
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
		p.notifyUI()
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) deleteTodo(id string) {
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
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteTodo(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("删除待办失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) submitTodoFeedback(id, decision, note string) {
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) toggleMeetingAction(act api.MeetingActionItem, done bool) {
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
		p.notifyUI()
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) patchMeetingAction(req api.MeetingActionItemPatchRequest) {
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) deleteMeetingAction(meetingID, itemID string) {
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
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteMeetingActionItem(ctx, meetingID, itemID); err != nil {
			if p.store != nil {
				p.store.PushToast("删除会议行动项失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) submitMeetingActionFeedback(meetingID, itemID, decision, note string) {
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
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) toggleSchedule(sch api.SessionSchedule, enabled bool) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.schedules {
			if p.schedules[i].ID == sch.ID {
				p.schedules[i].Enabled = enabled
			}
		}
		p.mu.Unlock()
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		p.mu.Lock()
		for i := range p.schedules {
			if p.schedules[i].ID == sch.ID {
				p.schedules[i] = updated
			}
		}
		p.mu.Unlock()
		p.fetchAll()
	}()
}

func (p *InboxPage) runScheduleNow(scheduleID string) {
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
			p.notifyUI()
			return
		}
		if p.store != nil {
			p.store.PushToast("已触发定时任务执行", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.fetchAll()
	}()
}

func (p *InboxPage) deleteSchedule(scheduleID string) {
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
		p.notifyUI()
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.DeleteSchedule(ctx, scheduleID); err != nil {
			if p.store != nil {
				p.store.PushToast("删除定时任务失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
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
		p.fetchAll()
	}()
}

func (p *InboxPage) decideApproval(ap api.Approval, approve bool) {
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
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		if p.store != nil {
			msg := "已批准执行"
			if !approve {
				msg = "已拒绝执行"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *InboxPage) resolveConciergeDecision(decisionID, action string) {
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
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.concierge = cs
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已处理分身决策", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *InboxPage) actInboxPreFlight(id, action string) {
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
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		if p.store != nil {
			p.store.PushToast("已处理预审单", state.ToastSuccess, 2*time.Second)
		}
		p.fetchAll()
	}()
}
