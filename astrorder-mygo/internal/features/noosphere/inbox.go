package noosphere

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// InboxPage renders the native MyGo Action Inbox (RouteInbox):
// Personal Todos (priority/status/done filters & quick add), Scheduled Tasks (run now / delete),
// and Pending Agent Approvals & Concierge/Self Decisions quick-triage cards.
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
	schedules       []api.SessionSchedule
	concierge       api.ConciergeLiveState
	preflights      []api.NoospherePreFlightPack
	clearNewTodoBuf bool

	// UI-thread-only form & filter state
	activeFilter    string // all | today | todo | schedule | approvals | done
	prioFilter      string // all | high | medium | low
	searchQuery     string
	newTodoText     string
	newTodoPrio     string // high | medium | low
	newTodoDue      string
	editingTodoID   string
	editTodoTextBuf string
	editTodoNoteBuf string
	editTodoDueBuf  string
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
	}
}

type inboxSnapshot struct {
	dark            bool
	loading         bool
	lastErr         string
	todos           []api.OfficeTodoItem
	openTodoCount   int
	schedules       []api.SessionSchedule
	approvals       []api.Approval
	decisions       []api.ConciergePendingDecision
	preflights      []api.NoospherePreFlightPack
	runningSessions int
	sessionTitles   map[string]string
}

func (p *InboxPage) snapshot() inboxSnapshot {
	var snap inboxSnapshot
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			snap.dark = st.Dark
			snap.sessionTitles = make(map[string]string, len(st.Sessions))
			for k, sess := range st.Sessions {
				if sess.Status == "running" {
					snap.runningSessions++
				}
				if strings.TrimSpace(sess.Title) != "" {
					snap.sessionTitles[k] = strings.TrimSpace(sess.Title)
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
	snap.openTodoCount = p.openTodoCount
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

// Refresh reloads todos, scheduled tasks, concierge pending decisions, and pending preflights.
func (p *InboxPage) Refresh() {
	p.fetchAll(ui.Services{})
}

func (p *InboxPage) fetchAll(svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	seq := p.loadSeq.Add(1)
	p.mu.Lock()
	p.loading = true
	p.lastErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		todos, openCnt, tErr := p.client.ListTodos(ctx)
		scheds, sErr := p.client.ListAllSchedules(ctx)
		cs, cErr := p.client.GetConciergeState(ctx)
		pfs, pfErr := p.client.ListNoospherePreFlights(ctx, "", "pending", 20)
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
		if sErr == nil {
			p.schedules = scheds
		}
		if cErr == nil {
			p.concierge = cs
		}
		if pfErr == nil {
			p.preflights = pfs.Items
		}
		p.mu.Unlock()
		p.notifyUI(svc)
	}()
}

// View renders the complete Braun ET66 Action Inbox workbench.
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

	openTodos := 0
	doneTodos := 0
	todayOrOverdue := 0
	for _, td := range snap.todos {
		if td.Status == "done" {
			doneTodos++
		} else {
			openTodos++
			if isOverdueDate(td.DueDate, now) || isTodayDate(td.DueDate, now) {
				todayOrOverdue++
			}
		}
	}
	pendingPFCount := 0
	for _, pf := range snap.preflights {
		if pf.Status == "" || pf.Status == "pending" {
			pendingPFCount++
		}
	}
	triageTotal := len(snap.approvals) + len(snap.decisions) + pendingPFCount
	searchQ := strings.ToLower(strings.TrimSpace(p.searchQuery))

	ui.Column(c).
		Key("action-inbox-root").
		Fill().
		Background(pal.CanvasBg).
		Children(func() {
			// Top header bar (1:1 ActionInboxView.tsx)
			ui.Row(c).
				Key("inbox-header").
				FillWidth().
				MinHeight(56).
				Padding(8, 20).
				Gap(10).
				Background(pal.SidebarBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				AlignItems(ui.Center).
				Wrap().
				Shrink(0).
				Role(ui.RoleRegion).
				Label("行动收件箱顶栏").
				Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						if bmp := theme.UIIconBitmap("inbox"); bmp != nil {
							ui.Image(c, bmp).Size(24, 24).Fit(ui.Contain).Shrink(0)
						} else if ic := theme.Icon("tasks"); ic != nil {
							ui.Icon(c, ic).FontSize(17).TextColor(pal.Orange).Shrink(0)
						}
						ui.Column(c).Gap(0).Children(func() {
							ui.Text(c, "行动收件箱").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
							ui.Text(c, "ACTION INBOX · TODOS").Font("monospace").FontSize(8.5).FontWeight(600).TextColor(pal.Subtle).SingleLine()
						})
					})

					if snap.runningSessions > 0 {
						braunMonoBadge(c, fmt.Sprintf("● %d 个会话运行中", snap.runningSessions), pal.Blue, pal.BlueSoft)
					}

					// Filter segmented bar
					trough := ui.Row(c).Padding(3, 3).Gap(2).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Shrink(0)
					if !pal.Dark {
						trough.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.06))
					}
					trough.Children(func() {
						for _, f := range []struct {
							id, lbl string
							cnt     int
						}{
							{"all", "全部", openTodos + len(snap.schedules) + triageTotal},
							{"today", "今日/逾期", todayOrOverdue},
							{"approvals", "待审批与决策", triageTotal},
							{"todo", "个人待办", openTodos},
							{"schedule", "定时任务", len(snap.schedules)},
							{"done", "已完成", doneTodos},
						} {
							label := f.lbl
							if f.cnt > 0 {
								label = fmt.Sprintf("%s (%d)", f.lbl, f.cnt)
							}
							btn := braunFilterPill(c, pal, "inbox-flt-"+f.id, label, p.activeFilter == f.id)
							if btn.Clicked() {
								p.activeFilter = f.id
							}
						}
					})

					ui.Box(c).Grow(1)

					braunInput(c, pal, "inbox-search-in", &p.searchQuery, "搜索待办、定时任务或审批…").Width(200)

					if snap.loading {
						theme.LiveSpinner(c, pal, 14)
					}
					refBtn := braunBtn(c, pal, "inbox-refresh", "refresh", "刷新", toneNeutral, 28)
					if refBtn.Clicked() {
						p.fetchAll(svc)
					}
				})

			// Centered editorial reading column (1:1 ActionInboxView.tsx max-width container)
			ui.Scroll(c).Key("inbox-scroll").Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16, 20, 30, 20).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(1040).Gap(14).Children(func() {
						// 1. Quick Triage Strip: Pending Approvals & Self Decisions
						if p.activeFilter == "all" || p.activeFilter == "approvals" {
							p.renderTriageSection(c, pal, snap, searchQ, svc)
						}

						// 2. Personal Todos (with Quick Add + Priority/Status/Overdue filters + inline edit)
						if p.activeFilter == "all" || p.activeFilter == "today" || p.activeFilter == "todo" || p.activeFilter == "done" {
							p.renderTodosSection(c, pal, snap, searchQ, now, svc)
						}

						// 3. Scheduled Tasks
						if p.activeFilter == "all" || p.activeFilter == "schedule" {
							p.renderSchedulesSection(c, pal, snap, searchQ, svc)
						}
					})
				})
			})
		})
}

func (p *InboxPage) renderTriageSection(c *ui.Context, pal theme.Palette, snap inboxSnapshot, searchQ string, svc ui.Services) {
	var approvals []api.Approval
	for _, ap := range snap.approvals {
		if searchQ != "" && !strings.Contains(strings.ToLower(ap.Title+" "+ap.Detail), searchQ) {
			continue
		}
		approvals = append(approvals, ap)
	}
	var decisions []api.ConciergePendingDecision
	for _, d := range snap.decisions {
		if searchQ != "" && !strings.Contains(strings.ToLower(d.Title+" "+d.Summary+" "+d.Detail), searchQ) {
			continue
		}
		decisions = append(decisions, d)
	}
	var preflights []api.NoospherePreFlightPack
	for _, pf := range snap.preflights {
		if pf.Status != "" && pf.Status != "pending" {
			continue
		}
		if searchQ != "" && !strings.Contains(strings.ToLower(pf.Title+" "+pf.Summary), searchQ) {
			continue
		}
		preflights = append(preflights, pf)
	}

	total := len(approvals) + len(decisions) + len(preflights)
	if total == 0 && p.activeFilter == "all" {
		return
	}

	braunCard(c, pal, "inbox-triage-card", func() {
		braunSkeuoSectionHeader(c, pal, "approval-strict", "approval-strict", "待审批与分身决策快处", fmt.Sprintf("%d 项等待你拍板", total), nil)

		if total == 0 {
			braunEmpty(c, pal, "check-circle", "暂无待审批或分身决策", "所有智能体权限请求与 L2/L3 识海决策均已处理完毕。")
			return
		}

		ui.Column(c).FillWidth().Gap(9).Children(func() {
			// Agent Pending Approvals
			for _, ap := range approvals {
				ap := ap
				braunAccentCard(c, pal, "inbox-ap-"+ap.ID, pal.Amber, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						braunBadge(c, "待审批", pal.Amber, pal.AmberSoft)
						if ap.AgentID != "" {
							braunMonoBadge(c, ap.AgentID, pal.Muted, pal.WellBg)
						}
						ui.Text(c, ap.Title).FontSize(13.2).FontWeight(650).TextColor(pal.Ink).Grow(1)
					})
					if ap.Detail != "" {
						ui.Text(c, ap.Detail).FontSize(12).TextColor(pal.Muted)
					}
					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
						if ap.AgentID != "" && ap.SessionID != "" {
							openBtn := braunBtn(c, pal, "ap-open-"+ap.ID, "chat", "查看会话", toneNeutral, 26)
							if openBtn.Clicked() {
								p.openSession(ap.AgentID, ap.SessionID)
							}
						}
						okBtn := braunBtn(c, pal, "ap-approve-"+ap.ID, "check", "允许执行", toneSuccess, 26)
						if okBtn.Clicked() {
							p.decideApproval(ap, true, svc)
						}
						rejBtn := braunBtn(c, pal, "ap-reject-"+ap.ID, "x", "拒绝", toneDanger, 26)
						if rejBtn.Clicked() {
							p.decideApproval(ap, false, svc)
						}
					})
				})
			}

			// Concierge / Self Pending Decisions
			for _, d := range decisions {
				d := d
				braunAccentCard(c, pal, "inbox-dec-"+d.ID, pal.Violet, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						braunBadge(c, "分身待决", pal.Violet, pal.VioletSoft)
						if d.Level != "" {
							braunMonoBadge(c, d.Level, pal.Orange, pal.OrangeSoft)
						}
						if d.RealmName != "" {
							braunBadge(c, d.RealmName, pal.Blue, pal.BlueSoft)
						}
						ui.Text(c, d.Title).FontSize(13.2).FontWeight(650).TextColor(pal.Ink).Grow(1)
					})
					if d.Summary != "" {
						ui.Text(c, d.Summary).FontSize(12).TextColor(pal.Muted)
					}
					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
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
						okBtn := braunBtn(c, pal, "cdec-approve-"+d.ID, "check", "批准", toneSuccess, 26)
						if okBtn.Clicked() {
							p.resolveConciergeDecision(d.ID, "approve", svc)
						}
						rejBtn := braunBtn(c, pal, "cdec-reject-"+d.ID, "x", "驳回", toneDanger, 26)
						if rejBtn.Clicked() {
							p.resolveConciergeDecision(d.ID, "reject", svc)
						}
					})
				})
			}

			// Pending Noosphere PreFlight quick cards
			for _, pf := range preflights {
				pf := pf
				pfAcc := pal.Orange
				if len(pf.TriggeredRedlines) > 0 || pf.AutonomyLevel == "L3" {
					pfAcc = pal.Red
				}
				braunAccentCard(c, pal, "inbox-pf-"+pf.ID, pfAcc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						braunBadge(c, "识海预审", pal.Orange, pal.OrangeSoft)
						if pf.AutonomyLevel != "" {
							braunMonoBadge(c, pf.AutonomyLevel, pal.Violet, pal.VioletSoft)
						}
						if len(pf.TriggeredRedlines) > 0 {
							braunBadge(c, fmt.Sprintf("红线 %d", len(pf.TriggeredRedlines)), pal.Red, pal.RedSoft)
						}
						ui.Text(c, pf.Title).FontSize(13.2).FontWeight(650).TextColor(pal.Ink).Grow(1)
					})
					if pf.Summary != "" {
						ui.Text(c, pf.Summary).FontSize(12).TextColor(pal.Muted)
					}
					ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
						okBtn := braunBtn(c, pal, "ipf-approve-"+pf.ID, "check", "预审通过", toneSuccess, 26)
						if okBtn.Clicked() {
							p.actInboxPreFlight(pf.ID, "approve", svc)
						}
						rejBtn := braunBtn(c, pal, "ipf-reject-"+pf.ID, "x", "预审驳回", toneDanger, 26)
						if rejBtn.Clicked() {
							p.actInboxPreFlight(pf.ID, "reject", svc)
						}
					})
				})
			}
		})
	})
}

func (p *InboxPage) renderTodosSection(c *ui.Context, pal theme.Palette, snap inboxSnapshot, searchQ string, now time.Time, svc ui.Services) {
	showDoneOnly := p.activeFilter == "done"
	var filtered []api.OfficeTodoItem
	for _, td := range snap.todos {
		isDone := td.Status == "done"
		if showDoneOnly && !isDone {
			continue
		}
		if p.activeFilter == "todo" && isDone {
			continue
		}
		if p.activeFilter == "today" {
			if isDone || (!isOverdueDate(td.DueDate, now) && !isTodayDate(td.DueDate, now)) {
				continue
			}
		}
		if p.prioFilter != "all" && !strings.EqualFold(td.Priority, p.prioFilter) {
			continue
		}
		if searchQ != "" {
			hay := strings.ToLower(td.Text + " " + td.Note + " " + td.ProjectKey + " " + td.Owner)
			if !strings.Contains(hay, searchQ) {
				continue
			}
		}
		filtered = append(filtered, td)
	}

	braunCard(c, pal, "inbox-todos-card", func() {
		braunSkeuoSectionHeader(c, pal, "tasks", "check-circle", "个人待办 (Todos)", fmt.Sprintf("显示 %d 条待办", len(filtered)), func() {
			// Priority filter pills
			ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
				for _, pf := range []struct{ id, lbl string }{
					{"all", "全部优先级"},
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
		})

		// Quick Add Todo bar
		if !showDoneOnly {
			ui.Row(c).
				Key("inbox-todo-quick-add").
				FillWidth().
				Padding(8, 10).
				Radius(9).
				Background(pal.CardActive).
				Border(1, pal.Border).
				Gap(8).
				AlignItems(ui.Center).
				Wrap().
				Children(func() {
					in := braunInput(c, pal, "todo-new-text", &p.newTodoText, "快速新增待办事项，按 Enter 创建…").Grow(1).MinWidth(200)
					braunInput(c, pal, "todo-new-due", &p.newTodoDue, "截止日期 (YYYY-MM-DD)").Width(182)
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
					addBtn := braunBtn(c, pal, "todo-add-btn", "plus", "添加待办", tonePrimary, 30)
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

		if len(filtered) == 0 {
			braunEmpty(c, pal, "check-circle", "暂无待办事项", "在上方输入框添加新待办，或切换筛选条件。")
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for _, td := range filtered {
				td := td
				done := td.Status == "done"
				overdue := !done && isOverdueDate(td.DueDate, now)
				acc := ui.Color{}
				if overdue {
					acc = pal.Red
				} else if !done && strings.EqualFold(td.Priority, "high") {
					acc = pal.Orange
				} else if done {
					acc = pal.Emerald.Alpha(0.55)
				}

				braunAccentCard(c, pal, "todo-row-"+td.ID, acc, func() {
					if p.editingTodoID == td.ID {
						ui.Column(c).FillWidth().Gap(7).Children(func() {
							braunInput(c, pal, "todo-edit-text-"+td.ID, &p.editTodoTextBuf, "待办内容").FillWidth()
							ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
								braunInput(c, pal, "todo-edit-note-"+td.ID, &p.editTodoNoteBuf, "备注（可选）").Grow(1).MinWidth(180)
								braunInput(c, pal, "todo-edit-due-"+td.ID, &p.editTodoDueBuf, "截止日期 YYYY-MM-DD").Width(155)
							})
							ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
								cancel := braunBtn(c, pal, "todo-edit-cancel-"+td.ID, "", "取消", toneNeutral, 25)
								if cancel.Clicked() {
									p.editingTodoID = ""
								}
								save := braunBtn(c, pal, "todo-edit-save-"+td.ID, "check", "保存修改", tonePrimary, 25)
								if save.Clicked() {
									txt := strings.TrimSpace(p.editTodoTextBuf)
									note := strings.TrimSpace(p.editTodoNoteBuf)
									due := strings.TrimSpace(p.editTodoDueBuf)
									p.editingTodoID = ""
									if txt != "" {
										p.patchTodo(td.ID, api.OfficeTodoPatchRequest{
											Text:    &txt,
											Note:    &note,
											DueDate: &due,
										}, svc)
									}
								}
							})
						})
						return
					}

					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
						// Circular checkbox toggle button (1:1 ActionInboxView.tsx)
						toggleLbl := "完成待办 " + td.Text
						if done {
							toggleLbl = "重开待办 " + td.Text
						}
						chk := ui.ButtonBase(c.Key("todo-chk-"+td.ID)).
							Size(21, 21).
							Center().
							Radius(11).
							Cursor(ui.CursorPointer).
							Label(toggleLbl).
							Shrink(0)
						if done {
							chk.Background(pal.Emerald).Border(1, pal.Emerald)
						} else if chk.Hovered() {
							chk.Background(pal.EmeraldSoft).Border(1.5, pal.Emerald)
						} else {
							chk.Background(pal.CardBg).Border(1.5, pal.BorderStrong)
						}
						chk.Children(func() {
							if done {
								if ic := theme.Icon("check"); ic != nil {
									ui.Icon(c, ic).FontSize(12).TextColor(pal.SubmitInk)
								}
							}
						})
						if chk.Clicked() {
							nextStatus := "done"
							if done {
								nextStatus = "open"
							}
							p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Status: &nextStatus}, svc)
						}

						// Priority badge (clickable to cycle high -> medium -> low)
						fg, bg := priorityColors(pal, td.Priority)
						prioBtn := ui.ButtonBase(c.Key("todo-prio-"+td.ID)).
							Padding(2, 7).
							Radius(99).
							Background(bg).
							Cursor(ui.CursorPointer).
							Label("切换优先级 " + td.ID).
							Shrink(0)
						prioBtn.Children(func() {
							ui.Text(c, priorityLabel(td.Priority)).FontSize(10.5).FontWeight(650).TextColor(fg).SingleLine()
						})
						if prioBtn.Clicked() {
							nextP := nextPriority(td.Priority)
							p.patchTodo(td.ID, api.OfficeTodoPatchRequest{Priority: &nextP}, svc)
						}

						// Todo title
						txtCol := pal.Ink
						if done {
							txtCol = pal.Subtle
						}
						ui.Text(c, td.Text).FontSize(13.2).FontWeight(600).TextColor(txtCol).Grow(1)

						// Metadata badges
						if td.DueDate != "" {
							dueLbl := td.DueDate
							dueFg, dueBg := pal.Orange, pal.OrangeSoft
							if overdue {
								dueLbl = "已逾期 " + td.DueDate
								dueFg, dueBg = pal.Red, pal.RedSoft
							} else if done {
								dueFg, dueBg = pal.Subtle, pal.WellBg
							}
							braunMonoBadge(c, dueLbl, dueFg, dueBg)
						}
						if td.ProjectKey != "" {
							braunMonoBadge(c, td.ProjectKey, pal.Muted, pal.WellBg)
						}
						if recLbl := formatRecurrenceLabel(td.Recurrence); recLbl != "" {
							braunBadge(c, recLbl, pal.Violet, pal.VioletSoft)
						}
						if td.ReminderAt != "" {
							braunMonoBadge(c, "提醒 "+formatCompactTime(td.ReminderAt), pal.Blue, pal.BlueSoft)
						}
						if aid, sid, ok := parseScopeSessionKey(td.LinkedSessionKey); ok {
							tip := "跳转关联会话"
							if stTitle := snap.sessionTitles[td.LinkedSessionKey]; stTitle != "" {
								tip = "打开会话：" + stTitle
							}
							jumpBtn := braunBtn(c, pal, "todo-sess-"+td.ID, "chat", "会话", toneNeutral, 24).Tooltip(tip)
							if jumpBtn.Clicked() {
								p.openSession(aid, sid)
							}
						}
						editBtn := braunBtn(c, pal, "todo-edit-"+td.ID, "edit", "编辑", toneNeutral, 24).Label("编辑待办 " + td.Text)
						if editBtn.Clicked() {
							p.editingTodoID = td.ID
							p.editTodoTextBuf = td.Text
							p.editTodoNoteBuf = td.Note
							p.editTodoDueBuf = td.DueDate
						}
						delBtn := braunBtn(c, pal, "todo-del-"+td.ID, "trash", "删除", toneDanger, 24).Label("删除待办 " + td.Text)
						if delBtn.Clicked() {
							p.deleteTodo(td.ID, svc)
						}
					})
					if td.Note != "" {
						ui.Text(c, td.Note).FontSize(11.8).TextColor(pal.Muted)
					}
					if td.Owner != "" || td.LastDecision != "" {
						ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
							if td.Owner != "" {
								braunBadge(c, "负责人: "+td.Owner, pal.Blue, pal.BlueSoft)
							}
							if td.LastDecision != "" {
								braunBadge(c, "校准: "+td.LastDecision, pal.Violet, pal.VioletSoft)
							}
						})
					}
				})
			}
		})
	})
}

func (p *InboxPage) renderSchedulesSection(c *ui.Context, pal theme.Palette, snap inboxSnapshot, searchQ string, svc ui.Services) {
	var filtered []api.SessionSchedule
	for _, sch := range snap.schedules {
		if searchQ != "" {
			hay := strings.ToLower(sch.Title + " " + sch.Prompt + " " + sch.Cron + " " + sch.SessionTitle)
			if !strings.Contains(hay, searchQ) {
				continue
			}
		}
		filtered = append(filtered, sch)
	}

	braunCard(c, pal, "inbox-schedules-card", func() {
		braunSkeuoSectionHeader(c, pal, "clock", "clock", "定时自动化任务 (Schedules)", fmt.Sprintf("%d 个会话定时任务", len(filtered)), nil)

		if len(filtered) == 0 {
			braunEmpty(c, pal, "clock", "暂无定时任务", "在任意对话会话中设置的定时巡检或提醒会集中展示在这里。")
			return
		}

		ui.Column(c).FillWidth().Gap(9).Children(func() {
			for _, sch := range filtered {
				sch := sch
				dotCol := pal.Subtle
				stTxt := "已暂停"
				if sch.Enabled {
					dotCol = pal.Emerald
					stTxt = "运行中"
				}
				braunAccentCard(c, pal, "sched-"+sch.ID, dotCol, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
						theme.StatusDot(c, dotCol, 6.5)
						title := strings.TrimSpace(sch.Title)
						if title == "" {
							title = truncateRunes(sch.Prompt, 36)
						}
						ui.Text(c, title).FontSize(13.2).FontWeight(640).TextColor(pal.Ink)
						braunBadge(c, stTxt, dotCol, dotCol.Alpha(0.14))
						if sch.Cron != "" {
							braunMonoBadge(c, sch.Cron, pal.Blue, pal.BlueSoft)
						}
						if sch.SessionTitle != "" {
							braunBadge(c, sch.SessionTitle, pal.Muted, pal.WellBg)
						}
						ui.Box(c).Grow(1)
						if sch.NextRunAt != "" {
							ui.Text(c, "下次 "+formatCompactTime(sch.NextRunAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
						}
					})
					if sch.Prompt != "" && sch.Prompt != sch.Title {
						ui.Text(c, truncateRunes(sch.Prompt, 140)).FontSize(12).TextColor(pal.Muted)
					}
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Wrap().Children(func() {
						if sch.LastRunAt != "" {
							ui.Text(c, "上次运行 "+formatCompactTime(sch.LastRunAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
						} else {
							ui.Box(c)
						}
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							if sch.AgentID != "" && sch.SessionID != "" {
								sessBtn := braunBtn(c, pal, "sched-open-"+sch.ID, "chat", "打开会话", toneNeutral, 26)
								if sessBtn.Clicked() {
									p.openSession(sch.AgentID, sch.SessionID)
								}
							}
							runBtn := braunBtn(c, pal, "sched-run-"+sch.ID, "bolt", "立即执行", toneAccentSoft, 26)
							if runBtn.Clicked() {
								p.runScheduleNow(sch.ID, svc)
							}
							delBtn := braunBtn(c, pal, "sched-del-"+sch.ID, "trash", "删除任务", toneDanger, 26)
							if delBtn.Clicked() {
								p.deleteSchedule(sch.ID, svc)
							}
						})
					})
				})
			}
		})
	})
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

// --- Async Action Inbox Mutations ---

func (p *InboxPage) createTodo(item api.OfficeTodoItem, svc ui.Services) {
	if !canFetchClient(p.client) {
		item.ID = fmt.Sprintf("td-local-%d", time.Now().UnixNano())
		p.mu.Lock()
		p.todos = append([]api.OfficeTodoItem{item}, p.todos...)
		p.openTodoCount++
		p.clearNewTodoBuf = true
		p.mu.Unlock()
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
		if p.store != nil {
			p.store.PushToast("已添加待办: "+created.Text, state.ToastSuccess, 2*time.Second)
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
			}
		}
		p.mu.Unlock()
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
		if p.store != nil {
			p.store.PushToast("已删除待办", state.ToastSuccess, 2*time.Second)
		}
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
	// Apply optimistic state immediately so the triage list layout stabilizes before subsequent clicks.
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
