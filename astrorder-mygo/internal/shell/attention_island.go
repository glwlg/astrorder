package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// attentionIslandResumeMin guarantees a minimum visible grace period after hover/expand ends
// before an active Dynamic Island toast auto-dismisses (1:1 NOTICE_RESUME_MIN_MS).
const attentionIslandResumeMin = 1500 * time.Millisecond

type attentionIslandItem struct {
	key              string
	itemKey          string
	agentID          string
	sessionID        string
	groupID          string
	agentKind        string
	title            string
	status           string // waiting_approval | running | group_running | unread
	updatedAt        string
	approvalID       string
	approvalTargetID string
	approvalDetail   string
	isUserInput      bool
}

type attentionIslandState struct {
	expanded        bool
	dismissedSig    string
	lastVisibleSign string
	shellHandle     ui.Handle
	hovered         bool
	toastPaused     bool

	mu            sync.Mutex
	busyApprovals map[string]bool
}

func (w *Workbench) isApprovalBusy(apID string) bool {
	if w == nil || apID == "" {
		return false
	}
	w.island.mu.Lock()
	defer w.island.mu.Unlock()
	return w.island.busyApprovals[apID]
}

func (w *Workbench) setApprovalBusy(apID string, busy bool) bool {
	if w == nil || apID == "" {
		return false
	}
	w.island.mu.Lock()
	defer w.island.mu.Unlock()
	if w.island.busyApprovals == nil {
		w.island.busyApprovals = make(map[string]bool)
	}
	if busy {
		if w.island.busyApprovals[apID] {
			return false
		}
		w.island.busyApprovals[apID] = true
		return true
	}
	delete(w.island.busyApprovals, apID)
	return true
}

// AttentionIslandBounds returns the committed window-space bounds of the top-center
// Dynamic Island capsule (or an empty rect when hidden).
func (w *Workbench) AttentionIslandBounds(c *ui.Context) ui.Rect {
	if w == nil || c == nil {
		return ui.Rect{}
	}
	return w.island.shellHandle.Bounds(c)
}

func isUserInputApproval(ap api.Approval) bool {
	if ap.Data == nil {
		return false
	}
	m, _ := ap.Data["method"].(string)
	return strings.TrimSpace(m) == "item/tool/requestUserInput"
}

func approvalSummaryText(ap api.Approval) string {
	title := strings.Join(strings.Fields(strings.TrimSpace(ap.Title)), " ")
	detail := strings.Join(strings.Fields(strings.TrimSpace(ap.Detail)), " ")
	raw := title
	if detail != "" {
		if raw == "" {
			raw = detail
		} else if detail != raw {
			raw = raw + " · " + detail
		}
	}
	if raw == "" {
		if isUserInputApproval(ap) {
			return "等待你的回答"
		}
		return "请求执行授权"
	}
	runes := []rune(raw)
	if len(runes) > 64 {
		return string(runes[:64]) + "…"
	}
	return raw
}

func isCollabGroupsSubTab(subTab string) bool {
	switch strings.ToLower(strings.TrimSpace(subTab)) {
	case state.CollabTabGroups, "group", "bot-groups", "bot_groups":
		return true
	default:
		return false
	}
}

func (w *Workbench) navigateToastTarget(target state.ToastTarget) {
	if w == nil {
		return
	}
	if gid := strings.TrimSpace(target.GroupID); gid != "" {
		w.OpenBotGroup(gid)
		return
	}
	aid := strings.TrimSpace(target.AgentID)
	sid := strings.TrimSpace(target.SessionID)
	if aid != "" && sid != "" {
		w.OpenSessionInChat(aid, sid)
		return
	}
	if target.Route != "" {
		w.Navigate(target.Route, target.SubTab)
	}
}

func (w *Workbench) handleIslandApprovalDecision(it attentionIslandItem, approve bool) {
	if w == nil || w.store == nil || strings.TrimSpace(it.approvalID) == "" {
		return
	}
	apID := strings.TrimSpace(it.approvalID)
	if !w.setApprovalBusy(apID, true) {
		return
	}

	nextState := "rejected"
	nextSessStatus := "idle"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		nextSessStatus = "running"
		toastMsg = "已批准执行"
	}

	sessionKey := api.ScopeKey(it.agentID, it.sessionID)
	var (
		prevApState   string
		hadAp         bool
		prevSessState string
		updatedSess   bool
	)
	w.store.Update(func(st *state.State) {
		if cur, ok := st.Approvals[apID]; ok {
			prevApState = cur.State
			hadAp = true
			cur.State = nextState
			st.Approvals[apID] = cur
		}
		if sessionKey != "" {
			hasOtherPending := false
			for id, other := range st.Approvals {
				if id == apID {
					continue
				}
				if (other.State == "" || other.State == "pending") &&
					api.ScopeKey(other.AgentID, other.SessionID) == sessionKey {
					hasOtherPending = true
					break
				}
			}
			if !hasOtherPending {
				if sess, ok := st.Sessions[sessionKey]; ok && sess.Status == "waiting_approval" {
					prevSessState = sess.Status
					sess.Status = nextSessStatus
					st.Sessions[sessionKey] = sess
					updatedSess = true
				}
			}
		}
	})
	w.store.PushWindowToast(state.ToastWindowMain, toastMsg, state.ToastSuccess, 2500*time.Millisecond)
	w.Invalidate()

	if w.client == nil {
		w.setApprovalBusy(apID, false)
		return
	}

	sid := strings.TrimSpace(it.sessionID)
	aid := strings.TrimSpace(it.agentID)
	target := strings.TrimSpace(it.approvalTargetID)
	if target == "" {
		target = apID
	}

	go func() {
		defer func() {
			w.setApprovalBusy(apID, false)
			w.Invalidate()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var (
			cmd api.Command
			err error
		)
		if approve {
			cmd, err = w.client.Approve(ctx, sid, aid, target)
		} else {
			cmd, err = w.client.Reject(ctx, sid, aid, target)
		}
		if err != nil {
			w.store.Update(func(st *state.State) {
				if hadAp {
					if cur, ok := st.Approvals[apID]; ok && cur.State == nextState {
						cur.State = prevApState
						st.Approvals[apID] = cur
					}
				}
				if updatedSess && sessionKey != "" {
					if sess, ok := st.Sessions[sessionKey]; ok && sess.Status == nextSessStatus {
						sess.Status = prevSessState
						st.Sessions[sessionKey] = sess
					}
				}
			})
			w.store.PushWindowToast(state.ToastWindowMain, "审批提交失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			return
		}
		if cmd.ID != "" {
			w.store.UpsertCommand(cmd)
		}
	}()
}

// surfaceLiveNotificationInIsland forwards live non-silent backend notification.created
// events (background completions/failures/approvals, Bot Groups, GitLab CI, todo reminders,
// Colab, Web Sentinel) into the main window's Dynamic Island toast queue (1:1 useEventStream.ts).
func (w *Workbench) surfaceLiveNotificationInIsland(ev api.EventEnvelope) {
	if w == nil || w.store == nil || len(ev.Data) == 0 {
		return
	}
	var notice api.EventNotification
	if err := json.Unmarshal(ev.Data, &notice); err != nil {
		return
	}
	if notice.SilentInApp {
		return
	}
	if notice.AgentID == "" {
		notice.AgentID = ev.AgentID
	}
	if notice.SessionID == "" {
		notice.SessionID = ev.SessionID
	}
	groupID := strings.TrimSpace(notice.GroupID)
	title := strings.TrimSpace(notice.Title)
	body := strings.TrimSpace(notice.Message)
	if groupID != "" && title == "" {
		title = "群聊通知"
	}
	msg := title
	if body != "" && body != title {
		if msg != "" {
			msg += " · " + body
		} else {
			msg = body
		}
	}
	if msg == "" {
		return
	}
	// Avoid popping a redundant task_completed banner when the user is already watching
	// that exact session stream live in Chat.
	if groupID == "" && notice.AgentID != "" && notice.SessionID != "" && notice.Kind == "task_completed" {
		targetKey := api.ScopeKey(notice.AgentID, notice.SessionID)
		var viewingTarget bool
		w.store.Read(func(st *state.State) {
			isChat := st.ActiveRoute == "" || st.ActiveRoute == state.RouteChat ||
				(st.ActiveRoute == state.RouteNoosphere && (st.Noosphere.ActiveView == "" || st.Noosphere.ActiveView == "chat"))
			viewingTarget = isChat && !st.Noosphere.ChatHomeActive && st.ActiveSessionKey == targetKey
		})
		if viewingTarget {
			return
		}
	}
	kind := state.ToastInfo
	dur := 5 * time.Second
	switch notice.Kind {
	case "task_failed", "error":
		kind = state.ToastError
		dur = 7 * time.Second
	case "approval_pending", "warning":
		kind = state.ToastWarning
		dur = 8 * time.Second
	case "task_completed", "success":
		kind = state.ToastSuccess
		dur = 5 * time.Second
	}

	var target state.ToastTarget
	if groupID != "" {
		target = state.ToastTarget{
			Route:   state.RouteCollab,
			SubTab:  state.CollabTabGroups,
			GroupID: groupID,
		}
	} else if strings.TrimSpace(notice.AgentID) != "" && strings.TrimSpace(notice.SessionID) != "" {
		target = state.ToastTarget{
			AgentID:   strings.TrimSpace(notice.AgentID),
			SessionID: strings.TrimSpace(notice.SessionID),
		}
	}
	w.store.PushWindowNavToast(state.ToastWindowMain, msg, kind, dur, target)
}

func (w *Workbench) collectAttentionItems(snap shellSnapshot) (items []attentionIslandItem, runningCount int, waitingCount int, unreadCount int, activeGroupCount int) {
	var (
		activeKey    string
		isChat       = w.isChatLayout(snap)
		onGroupsPage = snap.ActiveRoute == state.RouteCollab && isCollabGroupsSubTab(snap.ActiveSubTab)
	)
	w.store.Read(func(st *state.State) {
		activeKey = st.ActiveSessionKey
		coveredApprovalSessions := make(map[string]bool)

		// 1. Pending approvals outside the currently open chat session (with approval metadata for inline approve/reject).
		approvalIDs := make([]string, 0, len(st.Approvals))
		for id := range st.Approvals {
			approvalIDs = append(approvalIDs, id)
		}
		sort.Strings(approvalIDs)

		for _, apID := range approvalIDs {
			ap := st.Approvals[apID]
			if (ap.State != "" && ap.State != "pending") || ap.AgentID == "" || ap.SessionID == "" {
				continue
			}
			k := api.ScopeKey(ap.AgentID, ap.SessionID)
			onThisSession := isChat && !st.Noosphere.ChatHomeActive && k == activeKey
			if onThisSession {
				continue
			}
			sess, hasSess := st.Sessions[k]
			if hasSess && (sess.Archived || state.IsHiddenRailSession(sess)) {
				continue
			}
			coveredApprovalSessions[k] = true
			waitingCount++

			title := ""
			updatedAt := ""
			if hasSess {
				title = strings.TrimSpace(sess.Title)
				if title == "" {
					title = strings.TrimSpace(sess.ProjectName)
				}
				updatedAt = sess.UpdatedAt
			}
			if title == "" {
				title = strings.TrimSpace(ap.Title)
			}
			if title == "" {
				title = "待审批会话"
			}
			agKind := ""
			if ag, ok := st.Agents[ap.AgentID]; ok {
				agKind = ag.Kind
			}
			targetID := strings.TrimSpace(ap.TargetID)
			if targetID == "" {
				targetID = ap.ID
			}
			items = append(items, attentionIslandItem{
				key:              k,
				itemKey:          "ap:" + ap.ID,
				agentID:          ap.AgentID,
				sessionID:        ap.SessionID,
				agentKind:        agKind,
				title:            title,
				status:           "waiting_approval",
				updatedAt:        updatedAt,
				approvalID:       ap.ID,
				approvalTargetID: targetID,
				approvalDetail:   approvalSummaryText(ap),
				isUserInput:      isUserInputApproval(ap),
			})
		}

		// 2. Remaining background sessions (waiting_approval without approval item, running, unread).
		seen := make(map[string]bool)
		for k, s := range st.Sessions {
			if s.Archived || state.IsHiddenRailSession(s) {
				continue
			}
			if coveredApprovalSessions[k] {
				continue
			}
			// Hide the currently visible active session when already viewing it in Chat (unless in Noosphere Chat Home).
			onThisSession := isChat && !st.Noosphere.ChatHomeActive && k == activeKey
			isWaiting := s.Status == "waiting_approval"
			isRunning := s.Status == "running"
			isUnread := st.UnreadSessions[k]

			if isRunning && !onThisSession {
				runningCount++
			}
			if isWaiting && !onThisSession {
				waitingCount++
			}
			if isUnread && !onThisSession {
				unreadCount++
			}
			if onThisSession || (!isWaiting && !isRunning && !isUnread) {
				continue
			}
			if seen[k] {
				continue
			}
			seen[k] = true

			status := "unread"
			if isWaiting {
				status = "waiting_approval"
			} else if isRunning {
				status = "running"
			}
			title := strings.TrimSpace(s.Title)
			if title == "" {
				title = strings.TrimSpace(s.ProjectName)
			}
			if title == "" {
				title = "未命名会话"
			}
			agKind := ""
			if ag, ok := st.Agents[s.AgentID]; ok {
				agKind = ag.Kind
			}
			items = append(items, attentionIslandItem{
				key:       k,
				itemKey:   k,
				agentID:   s.AgentID,
				sessionID: s.ID,
				agentKind: agKind,
				title:     title,
				status:    status,
				updatedAt: s.UpdatedAt,
			})
		}

		// 3. Active running Bot Groups (suppressed while already viewing RouteCollab / CollabTabGroups).
		if !onGroupsPage && len(st.BotGroups) > 0 {
			for _, g := range st.BotGroups {
				if strings.TrimSpace(g.ID) == "" || !state.BotGroupIsActive(st, g) {
					continue
				}
				runningCount++
				activeGroupCount++
				name := strings.TrimSpace(g.Name)
				if name == "" {
					name = "群聊协作"
				}
				gKey := "group:" + g.ID
				items = append(items, attentionIslandItem{
					key:       gKey,
					itemKey:   gKey,
					groupID:   g.ID,
					title:     name,
					status:    "group_running",
					updatedAt: g.UpdatedAt,
				})
			}
		}
	})

	prio := func(st string) int {
		switch st {
		case "waiting_approval":
			return 0
		case "running":
			return 1
		case "group_running":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(items, func(i, j int) bool {
		pi, pj := prio(items[i].status), prio(items[j].status)
		if pi != pj {
			return pi < pj
		}
		if items[i].updatedAt != items[j].updatedAt {
			return items[i].updatedAt > items[j].updatedAt
		}
		return items[i].itemKey < items[j].itemKey
	})
	return items, runningCount, waitingCount, unreadCount, activeGroupCount
}

func scheduleToastWakeup(c *ui.Context, toasts []state.Toast, now time.Time) {
	if c == nil || len(toasts) == 0 {
		return
	}
	var soonest time.Duration
	for _, t := range toasts {
		if t.Paused || t.ExpiresAt.IsZero() {
			continue
		}
		rem := t.ExpiresAt.Sub(now)
		if rem <= 0 {
			rem = 16 * time.Millisecond
		}
		if soonest == 0 || rem < soonest {
			soonest = rem
		}
	}
	if soonest > 0 {
		if soonest > 30*time.Second {
			soonest = 30 * time.Second
		}
		c.After(soonest)
	}
}

// renderAttentionIsland renders the top-center Braun Matte-Charcoal Dynamic Island
// matching original WebView's AttentionIsland.tsx & attentionIsland.css 1:1:
//   - Strictly horizontally centered relative to the FULL window width (Left(0).Right(0) -> winW/2)
//   - Foregrounds main-window in-app notifications (ToastWindowMain) cleanly inside the island
//   - Clickable notification toasts jump directly to the target session/route and dismiss
//   - Hovering or expanding pauses active toast auto-dismiss countdown (resumes with >= 1500ms grace)
//   - Clicking the collapsed status pill ONLY toggles expand/collapse of the session list (never jumps!)
//   - Expanded tray supports inline Approve/Reject on pending approvals without switching active chat,
//     plus active Bot Groups navigation to RouteCollab / CollabTabGroups
//   - Outside click and Escape cleanly collapse the expanded tray; × dismisses toast or passive pill
func (w *Workbench) renderAttentionIsland(c *ui.Context, pal theme.Palette, snap shellSnapshot) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	// If the tray is already expanded, freeze main-window toasts before pruning so an open tray
	// never loses a toast mid-inspection.
	if w.island.expanded {
		w.store.PauseWindowToasts(state.ToastWindowMain, now)
	}

	// Prune expired (unpaused) toasts and read active main-window notifications.
	w.store.PruneExpiredToasts(now)
	var mainToasts []state.Toast
	w.store.Read(func(st *state.State) {
		mainToasts = state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain)
	})

	// Schedule automatic wake-up for the soonest-expiring active (unpaused) toast.
	scheduleToastWakeup(c, mainToasts, now)

	items, runningCount, waitingCount, unreadCount, activeGroupCount := w.collectAttentionItems(snap)
	hasItems := len(items) > 0
	var sig string
	if !hasItems {
		w.island.expanded = false
		w.island.dismissedSig = ""
	} else {
		// Build stable signature so passive dismissal resets automatically when new activity arrives.
		sig = fmt.Sprintf("%d:%d:%d:%d:%s", waitingCount, runningCount, unreadCount, len(items), items[0].itemKey)
		if w.island.dismissedSig != "" && w.island.dismissedSig != sig {
			w.island.dismissedSig = ""
		}
	}

	hasToast := len(mainToasts) > 0
	itemsVisible := hasItems && (waitingCount > 0 || w.island.dismissedSig == "" || w.island.dismissedSig != sig)
	if !hasToast && !itemsVisible {
		w.island.expanded = false
		w.island.hovered = false
		w.island.toastPaused = false
		return
	}
	if itemsVisible {
		w.island.lastVisibleSign = sig
	}

	var activeToast state.Toast
	if hasToast {
		activeToast = mainToasts[len(mainToasts)-1]
	}

	var (
		lead                attentionIslandItem
		dotCol              = pal.Blue
		statusLabel         = "有未读回复"
		headline            string
		runningSessionCount = runningCount - activeGroupCount
	)
	if hasItems {
		lead = items[0]
		switch {
		case waitingCount > 0:
			dotCol = pal.Amber
			statusLabel = fmt.Sprintf("%d 项待审批", waitingCount)
		case lead.status == "group_running":
			dotCol = ui.Hex("#A78BFA")
			statusLabel = "群聊 · 运行中"
		case runningCount > 1:
			dotCol = pal.Blue
			statusLabel = "正在执行"
		case runningCount == 1:
			dotCol = pal.Orange
			statusLabel = "正在执行"
		case unreadCount > 0:
			dotCol = pal.Emerald
			statusLabel = fmt.Sprintf("%d 条未读", unreadCount)
		}

		headline = lead.title
		if waitingCount == 0 {
			switch {
			case runningSessionCount > 1 && activeGroupCount == 0:
				headline = fmt.Sprintf("%d 个会话运行中", runningSessionCount)
			case runningSessionCount == 0 && activeGroupCount > 1:
				headline = fmt.Sprintf("%d 个群聊运行中", activeGroupCount)
			case runningSessionCount > 0 && activeGroupCount > 0:
				headline = fmt.Sprintf("%d 项运行中", runningCount)
			}
		}
		if unreadCount > 0 && (runningCount > 0 || waitingCount > 0) {
			switch {
			case waitingCount > 0:
				statusLabel = fmt.Sprintf("待审批 · %d 未读", unreadCount)
			case lead.status == "group_running":
				statusLabel = fmt.Sprintf("群聊运行中 · %d 未读", unreadCount)
			default:
				statusLabel = fmt.Sprintf("运行中 · %d 未读", unreadCount)
			}
		}
	}

	pillBg := ui.Hex("#181A20")
	pillBorder := ui.RGBA(255, 255, 255, 0.14)
	pillInk := ui.Hex("#F4F5F7")
	pillMuted := ui.Hex("#9CA3AF")
	pillShadow := ui.RGBA(0, 0, 0, 0.34)
	if pal.Dark {
		pillBg = ui.Hex("#1E2028")
		pillBorder = ui.RGBA(255, 255, 255, 0.18)
	}

	// Semantic accent for active toast notification.
	toastIconName := "info"
	toastAccent := ui.Hex("#60A5FA")
	if hasToast {
		switch activeToast.Kind {
		case state.ToastSuccess:
			toastIconName = "check-circle"
			toastAccent = ui.Hex("#5AC485")
		case state.ToastWarning:
			toastIconName = "alert-triangle"
			toastAccent = ui.Hex("#E5B25D")
		case state.ToastError:
			toastIconName = "x-circle"
			toastAccent = ui.Hex("#F07D4B")
		}
		pillBorder = toastAccent.Alpha(0.50)
	}

	pulseOn := (now.UnixMilli()/700)%2 == 1
	if !hasToast && itemsVisible && (runningCount > 0 || waitingCount > 0) {
		c.After(700 * time.Millisecond)
	}

	winW, _ := c.Size()
	maxCapsuleW := float32(460)
	if winW > 32 && winW-24 < maxCapsuleW {
		maxCapsuleW = winW - 24
	}
	expandedW := float32(404)
	if winW > 32 && winW-24 < expandedW {
		expandedW = winW - 24
	}
	if hasToast && expandedW < 404 && winW > 440 {
		expandedW = 404
	}

	isExpanded := w.island.expanded && hasItems
	topOffset := float32(6)
	w.mu.Lock()
	hasTitleBar := w.mainWin != nil && runtime.GOOS != "js"
	w.mu.Unlock()
	if hasTitleBar {
		tbH := BraunTitleBarHeight
		if bar := c.TitleBar(); bar.Height > tbH {
			tbH = bar.Height
		}
		topOffset = (tbH - 28) / 2 // docks centered inside the 34px Braun custom titlebar bezel
		if topOffset < 3 {
			topOffset = 3
		}
	}

	// Strictly centered relative to FULL window width (1:1 attentionIsland.css left: 50%).
	ui.Overlay(c, func() {
		ui.Column(c.Key("attention-island-wrap")).
			Absolute().
			Top(topOffset).
			Left(0).
			Right(0).
			AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				shell := ui.Column(c.Key("attention-island-shell")).
					Bind(&w.island.shellHandle).
					Background(pillBg).
					Border(1, pillBorder).
					Shadow(0, 10, 26, -4, pillShadow).
					Role(ui.RoleStatus).
					Label("星序灵动岛")

				if isExpanded {
					shell.Width(expandedW).
						Padding(6, 8, 8, 8).
						Gap(6).
						Radius(16)
				} else if hasToast {
					shell.MaxWidth(maxCapsuleW).
						MinHeight(34).
						Padding(5, 9, 5, 10).
						Radius(18)
				} else {
					shell.MaxWidth(maxCapsuleW).
						Height(28).
						Padding(0, 8, 0, 10).
						Radius(99).
						Justify(ui.Center)
				}

				shell.Children(func() {
					if hasToast {
						// Foregrounded in-app notification row popping directly out of the Dynamic Island.
						toastMsgMaxW := maxCapsuleW - 110
						if isExpanded {
							toastMsgMaxW = expandedW - 110
						}
						if toastMsgMaxW < 120 {
							toastMsgMaxW = 120
						}

						toastRow := ui.Row(c.Key("attention-island-toast")).
							Gap(8).
							AlignItems(ui.Center)
						if isExpanded {
							toastRow.FillWidth()
						}
						toastRow.Children(func() {
							// Semantic emblem badge
							ui.Box(c).
								Size(22, 22).
								Radius(11).
								Background(toastAccent.Alpha(0.18)).
								Center().
								Shrink(0).
								Children(func() {
									if ic := theme.Icon(toastIconName); ic != nil {
										ui.Icon(c, ic).Size(12.5, 12.5).TextColor(toastAccent)
									} else {
										ui.Box(c).Size(7, 7).Radius(4).Background(toastAccent)
									}
								})

							if activeToast.Target.Navigable() {
								navBtn := ui.ButtonBase(c.Key("attention-island-toast-nav")).
									Gap(5).
									Padding(2, 6).
									Radius(8).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("点击跳转").
									Tooltip("点击跳转")
								if isExpanded {
									navBtn.Grow(1).MinWidth(0)
								}
								if navBtn.Hovered() {
									navBtn.Background(ui.RGBA(255, 255, 255, 0.10))
								}
								chevronCol := pillMuted
								if navBtn.Hovered() {
									chevronCol = pillInk
								}
								navBtn.Children(func() {
									msgTxt := ui.Text(c, activeToast.Message).
										FontSize(12).
										FontWeight(550).
										TextColor(pillInk).
										MaxWidth(toastMsgMaxW).
										Wrap()
									if isExpanded {
										msgTxt.Grow(1).MinWidth(0)
									}
									if ic := theme.Icon("chevron-right"); ic != nil {
										ui.Icon(c, ic).FontSize(11).TextColor(chevronCol).Shrink(0)
									}
								})
								if navBtn.Clicked() {
									target := activeToast.Target
									w.island.expanded = false
									w.island.toastPaused = false
									w.store.DismissToast(activeToast.ID)
									w.navigateToastTarget(target)
								}
							} else {
								msgTxt := ui.Text(c, activeToast.Message).
									FontSize(12).
									FontWeight(550).
									TextColor(pillInk).
									MaxWidth(toastMsgMaxW).
									Wrap()
								if isExpanded {
									msgTxt.Grow(1).MinWidth(0)
								}
							}

							if len(mainToasts) > 1 {
								ui.Box(c).
									Padding(1, 6).
									Radius(99).
									Background(toastAccent.Alpha(0.20)).
									Shrink(0).
									Children(func() {
										ui.Text(c, fmt.Sprintf("+%d", len(mainToasts)-1)).
											Font("monospace").
											FontSize(10.5).
											FontWeight(700).
											TextColor(toastAccent).
											SingleLine()
									})
							}

							if hasItems {
								expIcon := "chevron-down"
								expLabel := "展开活动会话列表"
								if isExpanded {
									expIcon = "chevron-up"
									expLabel = "收起活动会话列表"
								}
								expBtn := ui.ButtonBase(c.Key("attention-island-expand")).
									Size(20, 20).
									Radius(10).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Shrink(0).
									Label(expLabel).
									Tooltip(expLabel)
								if expBtn.Hovered() {
									expBtn.Background(ui.RGBA(255, 255, 255, 0.12))
								}
								expBtn.Children(func() {
									if ic := theme.Icon(expIcon); ic != nil {
										ui.Icon(c, ic).FontSize(11).TextColor(pillMuted)
									}
								})
								if expBtn.Clicked() {
									w.island.expanded = !w.island.expanded
								}
							}

							dismissBtn := ui.ButtonBase(c.Key("attention-island-toast-dismiss")).
								Size(20, 20).
								Radius(10).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Cursor(ui.CursorPointer).
								Shrink(0).
								Label("关闭通知").
								Tooltip("关闭通知")
							if dismissBtn.Hovered() {
								dismissBtn.Background(ui.RGBA(255, 255, 255, 0.12))
							}
							dismissBtn.Children(func() {
								if ic := theme.Icon("x"); ic != nil {
									ui.Icon(c, ic).FontSize(11).TextColor(pillMuted)
								}
							})
							if dismissBtn.Clicked() {
								w.store.DismissToast(activeToast.ID)
							}
						})
					} else {
						// Background session status header row: clicking the pill ONLY toggles expand/collapse!
						headerRow := ui.Row(c.Key("attention-island-pill")).
							Height(26).
							Gap(6).
							AlignItems(ui.Center)
						if isExpanded {
							headerRow.FillWidth().Padding(0, 2, 0, 4)
						}
						headerRow.Children(func() {
							expIcon := "chevron-down"
							toggleLabel := "展开活动会话列表"
							toggleTip := "点击展开活动会话列表"
							if isExpanded {
								expIcon = "chevron-up"
								toggleLabel = "收起活动会话列表"
								toggleTip = "点击收起活动会话列表"
							}

							toggleBtn := ui.ButtonBase(c.Key("attention-island-toggle")).
								Height(26).
								Gap(6).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label(toggleLabel).
								Tooltip(toggleTip)
							if isExpanded {
								toggleBtn.Grow(1).MinWidth(0)
							}
							toggleBtn.Children(func() {
								// Pulsing status dot
								dotAlpha := float32(0.95)
								if (runningCount > 0 || waitingCount > 0) && !pulseOn {
									dotAlpha = 0.45
								}
								ui.Box(c).Size(7, 7).Radius(4).Background(dotCol.Alpha(dotAlpha)).Shrink(0)

								if lead.groupID != "" {
									if ic := theme.Icon("orbit"); ic != nil {
										ui.Icon(c, ic).Size(13, 13).TextColor(dotCol).Shrink(0)
									}
								} else if bmp := theme.AgentBrandBitmap(lead.agentKind, true); bmp != nil {
									ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Radius(3).Shrink(0)
								}
								titleTxt := ui.Text(c, headline).
									FontSize(11.5).
									FontWeight(650).
									TextColor(pillInk).
									SingleLine().
									Ellipsis("…")
								if isExpanded {
									titleTxt.MinWidth(0).Shrink(1)
								} else {
									titleTxt.MaxWidth(155)
								}
								ui.Text(c, "·").FontSize(11).TextColor(pillMuted).SingleLine().Shrink(0)
								ui.Text(c, statusLabel).
									FontSize(11).
									TextColor(pillMuted).
									SingleLine().
									Shrink(0)
								if isExpanded {
									ui.Spacer(c)
								}
								if ic := theme.Icon(expIcon); ic != nil {
									ui.Icon(c, ic).FontSize(11).TextColor(pillMuted).Shrink(0)
								}
							})
							if toggleBtn.Clicked() {
								w.island.expanded = !w.island.expanded
							}

							// Dismiss × button (hides passive status pill until new activity arrives;
							// never suppresses pending approvals requiring explicit action).
							if waitingCount == 0 {
								closeBtn := ui.ButtonBase(c.Key("attention-island-dismiss")).
									Size(18, 18).
									Radius(9).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Shrink(0).
									Label("暂时隐藏状态岛").
									Tooltip("暂时隐藏")
								if closeBtn.Hovered() {
									closeBtn.Background(ui.RGBA(255, 255, 255, 0.12))
								}
								closeBtn.Children(func() {
									if ic := theme.Icon("x"); ic != nil {
										ui.Icon(c, ic).FontSize(10.5).TextColor(pillMuted)
									}
								})
								if closeBtn.Clicked() {
									w.island.expanded = false
									w.island.dismissedSig = sig
								}
							}
						})
					}

					// Integrated expanded session tray (morphs directly inside the centered island card)
					if isExpanded {
						ui.Box(c).FillWidth().Height(1).Background(ui.RGBA(255, 255, 255, 0.10))

						ui.Column(c.Key("attention-island-dropdown")).
							FillWidth().
							MaxHeight(320).
							Gap(4).
							Children(func() {
								// Compact tray header with count & optional "全部已读" action
								ui.Row(c).FillWidth().Padding(0, 4, 2, 4).AlignItems(ui.Center).Children(func() {
									ui.Text(c, fmt.Sprintf("活动会话 (%d)", len(items))).
										FontSize(10.5).
										FontWeight(650).
										TextColor(pillMuted).
										SingleLine()
									ui.Spacer(c)
									if unreadCount > 0 {
										markAll := ui.ButtonBase(c.Key("attention-island-mark-all-read")).
											Height(20).
											Padding(0, 6).
											Radius(6).
											AlignItems(ui.Center).
											Cursor(ui.CursorPointer).
											Label("全部已读")
										if markAll.Hovered() {
											markAll.Background(ui.RGBA(255, 255, 255, 0.10))
										}
										markAll.Children(func() {
											ui.Text(c, "全部已读").FontSize(10.5).FontWeight(600).TextColor(pillMuted).SingleLine()
										})
										if markAll.Clicked() {
											markers := make(map[string]api.SessionReadMarker)
											w.store.Update(func(st *state.State) {
												if st.ReadMarkers == nil {
													st.ReadMarkers = make(map[string]api.SessionReadMarker)
												}
												for _, it := range items {
													if it.groupID != "" || !st.UnreadSessions[it.key] {
														continue
													}
													delete(st.UnreadSessions, it.key)
													cur := st.Cursor
													nKey := it.key
													if n, ok := st.LatestNotifications[it.key]; ok {
														if n.Cursor > cur {
															cur = n.Cursor
														}
														if strings.TrimSpace(n.Key) != "" {
															nKey = strings.TrimSpace(n.Key)
														}
													}
													m := api.SessionReadMarker{NoticeKey: nKey, Cursor: cur}
													st.ReadMarkers[it.key] = m
													markers[it.key] = m
												}
											})
											if w.client != nil && len(markers) > 0 {
												go func(batch map[string]api.SessionReadMarker) {
													rCtx, rCancel := context.WithTimeout(context.Background(), 8*time.Second)
													defer rCancel()
													_, _ = w.client.MarkAllSessionsRead(rCtx, batch)
												}(markers)
											}
											if runningCount == 0 && waitingCount == 0 {
												w.island.expanded = false
											}
										}
									}
								})

								limit := len(items)
								if limit > 8 {
									limit = 8
								}
								for i := 0; i < limit; i++ {
									it := items[i]
									if it.approvalID != "" && !it.isUserInput {
										w.renderIslandApprovalRow(c, pal, it, pillInk, pillMuted)
										continue
									}
									if it.groupID != "" {
										groupDot := ui.Hex("#A78BFA")
										row := ui.ButtonBase(c.Key("island-item-"+it.itemKey)).
											FillWidth().
											Height(32).
											Padding(0, 8).
											Gap(7).
											Radius(8).
											AlignItems(ui.Center).
											Cursor(ui.CursorPointer).
											Label("切换到 " + it.title)
										if row.Hovered() {
											row.Background(ui.RGBA(255, 255, 255, 0.10))
										}
										row.Children(func() {
											ui.Box(c).Size(6, 6).Radius(3).Background(groupDot).Shrink(0)
											if ic := theme.Icon("orbit"); ic != nil {
												ui.Icon(c, ic).Size(13.5, 13.5).TextColor(groupDot).Shrink(0)
											}
											ui.Text(c, it.title).
												FontSize(12).
												TextColor(pillInk).
												Grow(1).
												MinWidth(0).
												SingleLine().
												Ellipsis("…")
											ui.Box(c).
												Padding(2, 6).
												Radius(99).
												Background(groupDot.Alpha(0.18)).
												Shrink(0).
												Children(func() {
													ui.Text(c, "群聊 · 运行中").FontSize(10).FontWeight(650).TextColor(groupDot).SingleLine()
												})
										})
										if row.Clicked() {
											w.island.expanded = false
											w.OpenBotGroup(it.groupID)
										}
										continue
									}

									itDot := pal.Emerald
									itTag := "未读"
									switch it.status {
									case "waiting_approval":
										itDot = pal.Amber
										itTag = "待审批"
										if it.isUserInput {
											itTag = "待回答"
										}
									case "running":
										itDot = pal.Orange
										itTag = "运行中"
									}
									row := ui.ButtonBase(c.Key("island-item-"+it.itemKey)).
										FillWidth().
										Height(32).
										Padding(0, 8).
										Gap(7).
										Radius(8).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("切换到 " + it.title)
									if row.Hovered() {
										row.Background(ui.RGBA(255, 255, 255, 0.10))
									}
									row.Children(func() {
										ui.Box(c).Size(6, 6).Radius(3).Background(itDot).Shrink(0)
										if bmp := theme.AgentBrandBitmap(it.agentKind, true); bmp != nil {
											ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Radius(3).Shrink(0)
										}
										ui.Text(c, it.title).
											FontSize(12).
											TextColor(pillInk).
											Grow(1).
											MinWidth(0).
											SingleLine().
											Ellipsis("…")
										ui.Box(c).
											Padding(2, 6).
											Radius(99).
											Background(itDot.Alpha(0.16)).
											Shrink(0).
											Children(func() {
												ui.Text(c, itTag).FontSize(10).FontWeight(650).TextColor(itDot).SingleLine()
											})
									})
									if row.Clicked() {
										w.island.expanded = false
										w.OpenSessionInChat(it.agentID, it.sessionID)
									}
								}
							})
					}
				})

				// Collapse expanded tray cleanly on Escape or outside click (never interferes when collapsed).
				if isExpanded {
					if shell.OverlayShortcut(0, ui.KeyEscape) || shell.PressedOutside() {
						w.island.expanded = false
					}
				}

				// Hover & expand countdown pause/resume state machine (1:1 AttentionIsland.tsx):
				// While pointer hovers the Dynamic Island OR the expanded tray is open, freeze
				// main-window toast expiration; upon leave + collapse, resume with >= 1500ms grace.
				hovered := shell.Hovered()
				w.island.hovered = hovered
				shouldPause := hovered || (w.island.expanded && hasItems)
				if hasToast {
					if shouldPause {
						w.store.PauseWindowToasts(state.ToastWindowMain, now)
						w.island.toastPaused = true
					} else {
						wasPaused := w.island.toastPaused
						if !wasPaused {
							for _, t := range mainToasts {
								if t.Paused {
									wasPaused = true
									break
								}
							}
						}
						if wasPaused {
							w.island.toastPaused = false
							if w.store.ResumeWindowToasts(state.ToastWindowMain, now, attentionIslandResumeMin) > 0 {
								var refreshed []state.Toast
								w.store.Read(func(st *state.State) {
									refreshed = state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain)
								})
								scheduleToastWakeup(c, refreshed, now)
							}
						}
					}
				} else {
					w.island.toastPaused = false
				}
			})
	})
}

func (w *Workbench) renderIslandApprovalRow(c *ui.Context, pal theme.Palette, it attentionIslandItem, pillInk, pillMuted ui.Color) {
	busy := w.isApprovalBusy(it.approvalID)

	ui.Row(c.Key("island-approval-row-"+it.approvalID)).
		FillWidth().
		Padding(6, 7, 6, 7).
		Gap(6).
		Radius(9).
		Background(ui.RGBA(255, 255, 255, 0.05)).
		Border(1, pal.Amber.Alpha(0.32)).
		AlignItems(ui.Center).
		Children(func() {
			navBtn := ui.ButtonBase(c.Key("island-item-"+it.itemKey)).
				Grow(1).
				MinWidth(0).
				Padding(2, 4).
				Radius(6).
				Cursor(ui.CursorPointer).
				Label("切换到 " + it.title).
				Tooltip("点击跳转到会话")
			if navBtn.Hovered() {
				navBtn.Background(ui.RGBA(255, 255, 255, 0.08))
			}
			navBtn.Children(func() {
				ui.Column(c).FillWidth().Gap(2).MinWidth(0).Children(func() {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(pal.Amber).Shrink(0)
						if bmp := theme.AgentBrandBitmap(it.agentKind, true); bmp != nil {
							ui.Image(c, bmp).Size(13, 13).Fit(ui.Contain).Radius(3).Shrink(0)
						}
						ui.Text(c, it.title).
							FontSize(12).
							FontWeight(600).
							TextColor(pillInk).
							Grow(1).
							MinWidth(0).
							SingleLine().
							Ellipsis("…")
					})
					if it.approvalDetail != "" {
						ui.Text(c, it.approvalDetail).
							FontSize(10.5).
							TextColor(pillMuted).
							FillWidth().
							MinWidth(0).
							SingleLine().
							Ellipsis("…")
					}
				})
			})
			if navBtn.Clicked() {
				w.island.expanded = false
				w.OpenSessionInChat(it.agentID, it.sessionID)
			}

			ui.Row(c).Gap(5).AlignItems(ui.Center).Shrink(0).Children(func() {
				approveBg := ui.Hex("#1E8452")
				approveLabel := "批准"
				if busy {
					approveBg = approveBg.Alpha(0.55)
					approveLabel = "处理中"
				}
				approveBtn := ui.ButtonBase(c.Key("island-approve-"+it.approvalID)).
					Height(24).
					Padding(0, 8).
					Gap(3).
					Radius(6).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Label("批准 " + it.title).
					Tooltip("批准执行").
					Shrink(0)
				if !busy {
					approveBtn.Cursor(ui.CursorPointer)
					if approveBtn.Hovered() {
						approveBg = ui.Hex("#259B61")
					}
				}
				approveBtn.Background(approveBg)
				approveBtn.Children(func() {
					if !busy {
						if ic := theme.Icon("check"); ic != nil {
							ui.Icon(c, ic).Size(10.5, 10.5).TextColor(ui.Hex("#FFFFFF")).Shrink(0)
						}
					}
					ui.Text(c, approveLabel).
						FontSize(11).
						FontWeight(650).
						TextColor(ui.Hex("#FFFFFF")).
						SingleLine()
				})
				if !busy && approveBtn.Clicked() {
					w.handleIslandApprovalDecision(it, true)
				}

				rejectBg := ui.RGBA(239, 68, 68, 0.16)
				rejectBorder := ui.Hex("#EF4444").Alpha(0.55)
				rejectInk := ui.Hex("#FCA5A5")
				if busy {
					rejectBg = rejectBg.Alpha(0.50)
					rejectBorder = rejectBorder.Alpha(0.45)
					rejectInk = rejectInk.Alpha(0.55)
				}
				rejectBtn := ui.ButtonBase(c.Key("island-reject-"+it.approvalID)).
					Height(24).
					Padding(0, 8).
					Gap(3).
					Radius(6).
					Border(1, rejectBorder).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Label("拒绝 " + it.title).
					Tooltip("拒绝执行").
					Shrink(0)
				if !busy {
					rejectBtn.Cursor(ui.CursorPointer)
					if rejectBtn.Hovered() {
						rejectBg = ui.RGBA(239, 68, 68, 0.28)
					}
				}
				rejectBtn.Background(rejectBg)
				rejectBtn.Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(c, ic).Size(10.5, 10.5).TextColor(rejectInk).Shrink(0)
					}
					ui.Text(c, "拒绝").
						FontSize(11).
						FontWeight(650).
						TextColor(rejectInk).
						SingleLine()
				})
				if !busy && rejectBtn.Clicked() {
					w.handleIslandApprovalDecision(it, false)
				}
			})
		})
}
