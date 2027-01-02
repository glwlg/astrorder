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

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// attentionIslandResumeMin guarantees a minimum visible grace period after hover/expand ends
// before an active Dynamic Island toast auto-dismisses (1:1 NOTICE_RESUME_MIN_MS).
const (
	attentionIslandResumeMin = 1500 * time.Millisecond
	maxIslandDropdownItems   = 30
)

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
	canInlineApprove bool
}

type attentionIslandState struct {
	expanded        bool
	dismissedSig    string
	lastVisibleSign string
	hovered         bool
	toastPaused     bool

	mu            sync.Mutex
	shellEl       ui.Element
	busyApprovals map[string]bool
	rev           *state.LocalRev
}

func (w *Workbench) islandRev() *state.LocalRev {
	if w == nil {
		return nil
	}
	w.island.mu.Lock()
	if w.island.rev == nil {
		w.island.rev = state.NewLocalRev()
	}
	r := w.island.rev
	w.island.mu.Unlock()
	return r
}

func (w *Workbench) islandExpanded() bool {
	if w == nil {
		return false
	}
	w.island.mu.Lock()
	exp := w.island.expanded
	w.island.mu.Unlock()
	return exp
}

func (w *Workbench) setIslandExpanded(expanded bool) {
	if w == nil {
		return
	}
	w.island.mu.Lock()
	w.island.expanded = expanded
	w.island.mu.Unlock()
}

func (w *Workbench) setIslandShellEl(el ui.Element) {
	if w == nil {
		return
	}
	w.island.mu.Lock()
	w.island.shellEl = el
	w.island.mu.Unlock()
}

func (w *Workbench) clearIslandShellEl(el ui.Element) {
	if w == nil {
		return
	}
	w.island.mu.Lock()
	if w.island.shellEl == el {
		w.island.shellEl = ui.Element{}
	}
	w.island.mu.Unlock()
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
	if w.island.busyApprovals == nil {
		w.island.busyApprovals = make(map[string]bool)
	}
	if busy {
		if w.island.busyApprovals[apID] {
			w.island.mu.Unlock()
			return false
		}
		w.island.busyApprovals[apID] = true
		w.island.mu.Unlock()
		w.islandRev().Notify()
		return true
	}
	delete(w.island.busyApprovals, apID)
	w.island.mu.Unlock()
	w.islandRev().Notify()
	return true
}

// AttentionIslandBounds returns the committed window-space bounds of the top-center
// Dynamic Island capsule (or an empty rect when hidden).
func (w *Workbench) AttentionIslandBounds() ui.Rect {
	if w == nil {
		return ui.Rect{}
	}
	w.island.mu.Lock()
	el := w.island.shellEl
	w.island.mu.Unlock()
	if !el.Valid() {
		return ui.Rect{}
	}
	return el.Bounds()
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
	// Emit native OS desktop notification when main window is hidden/unfocused.
	emitOSNotice := func() {
		if !w.shouldEmitSystemNotification() {
			return
		}
		var notifID string
		if groupID != "" {
			notifID = EncodeNotificationID("group", groupID, "")
		} else if strings.TrimSpace(notice.AgentID) != "" && strings.TrimSpace(notice.SessionID) != "" {
			if notice.Kind == "approval_pending" {
				notifID = EncodeNotificationID("approval", notice.AgentID, notice.SessionID)
			} else {
				notifID = EncodeNotificationID("session", notice.AgentID, notice.SessionID)
			}
		} else {
			notifID = EncodeNotificationID("inbox", "", "")
		}
		urgent := notice.Kind == "approval_pending" || notice.Kind == "task_failed" || notice.Kind == "error"
		notifTitle := title
		notifBody := body
		if notifTitle == "" {
			notifTitle = WindowTitle
			notifBody = msg
		}
		_ = w.DispatchDesktopNotification(notifID, notifTitle, notifBody, urgent)
	}

	// Avoid popping a redundant task_completed banner when the user is already watching
	// that exact session stream live in Chat (still emit OS notification if window is hidden/inactive).
	if groupID == "" && notice.AgentID != "" && notice.SessionID != "" && notice.Kind == "task_completed" {
		targetKey := api.ScopeKey(notice.AgentID, notice.SessionID)
		var viewingTarget bool
		w.store.Read(func(st *state.State) {
			isChat := st.ActiveRoute == "" || st.ActiveRoute == state.RouteChat ||
				(st.ActiveRoute == state.RouteNoosphere && (st.Noosphere.ActiveView == "" || st.Noosphere.ActiveView == "chat"))
			viewingTarget = isChat && !st.Noosphere.ChatHomeActive && st.ActiveSessionKey == targetKey
		})
		if viewingTarget {
			emitOSNotice()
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
	emitOSNotice()
}

func agentSupportsInlineApprovals(ag api.Agent, hasAg bool) bool {
	if !hasAg || len(ag.Capabilities) == 0 {
		return true
	}
	for _, capName := range ag.Capabilities {
		if strings.EqualFold(strings.TrimSpace(capName), "approvals") {
			return true
		}
	}
	return false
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
			ag, hasAg := st.Agents[ap.AgentID]
			agKind := ag.Kind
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
				canInlineApprove: agentSupportsInlineApprovals(ag, hasAg),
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

func soonestToastDuration(toasts []state.Toast, now time.Time) time.Duration {
	if len(toasts) == 0 {
		return 0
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
	if soonest > 30*time.Second {
		soonest = 30 * time.Second
	}
	return soonest
}

type islandSnapshot struct {
	dark             bool
	mainToasts       []state.Toast
	items            []attentionIslandItem
	runningCount     int
	waitingCount     int
	unreadCount      int
	activeGroupCount int
	sig              string
	hasItems         bool
	hasToast         bool
	itemsVisible     bool
	visible          bool
	isExpanded       bool
	activeToast      state.Toast
}

func (w *Workbench) computeIslandSnapshot() islandSnapshot {
	snap := w.snapshot()
	var mainToasts []state.Toast
	w.store.Read(func(st *state.State) {
		mainToasts = state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain)
	})
	items, runningCount, waitingCount, unreadCount, activeGroupCount := w.collectAttentionItems(snap)
	hasItems := len(items) > 0
	var sig string
	if hasItems {
		sig = fmt.Sprintf("%d:%d:%d:%d:%s", waitingCount, runningCount, unreadCount, len(items), items[0].itemKey)
	}
	dismissed := w.island.dismissedSig
	if !hasItems || (dismissed != "" && dismissed != sig) {
		dismissed = ""
	}
	hasToast := len(mainToasts) > 0
	itemsVisible := hasItems && (waitingCount > 0 || dismissed == "" || dismissed != sig)
	visible := hasToast || itemsVisible
	isExpanded := w.islandExpanded() && hasItems && visible
	var activeToast state.Toast
	if hasToast {
		activeToast = mainToasts[len(mainToasts)-1]
	}
	return islandSnapshot{
		dark:             snap.Dark,
		mainToasts:       mainToasts,
		items:            items,
		runningCount:     runningCount,
		waitingCount:     waitingCount,
		unreadCount:      unreadCount,
		activeGroupCount: activeGroupCount,
		sig:              sig,
		hasItems:         hasItems,
		hasToast:         hasToast,
		itemsVisible:     itemsVisible,
		visible:          visible,
		isExpanded:       isExpanded,
		activeToast:      activeToast,
	}
}

type islandToastWatchKey struct {
	toastsVer   uint64
	islandVer   uint64
	itemsVer    uint64
	tick        uint64
	hovered     bool
	shouldPause bool
	hasItems    bool
	sig         string
	visible     bool
}

type islandRenderKey struct {
	dark             bool
	visible          bool
	isExpanded       bool
	hasToast         bool
	toastCount       int
	activeToastID    string
	activeToastMsg   string
	activeToastKind  state.ToastKind
	activeToastNav   bool
	hasItems         bool
	itemsVisible     bool
	runningCount     int
	waitingCount     int
	unreadCount      int
	activeGroupCount int
	itemsDetailSig   string
	winW             int
}

func (w *Workbench) buildIslandRenderKey(is islandSnapshot, winW float32) islandRenderKey {
	var b strings.Builder
	limit := len(is.items)
	if limit > maxIslandDropdownItems {
		limit = maxIslandDropdownItems
	}
	for i := 0; i < limit; i++ {
		it := is.items[i]
		b.WriteString(it.itemKey)
		b.WriteByte('|')
		b.WriteString(it.status)
		b.WriteByte('|')
		b.WriteString(it.title)
		b.WriteByte('|')
		b.WriteString(it.approvalDetail)
		b.WriteByte('|')
		b.WriteString(it.agentKind)
		if it.isUserInput {
			b.WriteString("|u")
		}
		if it.canInlineApprove {
			b.WriteString("|a")
		}
		if it.approvalID != "" && w.isApprovalBusy(it.approvalID) {
			b.WriteString("|b")
		}
		b.WriteByte(';')
	}
	return islandRenderKey{
		dark:             is.dark,
		visible:          is.visible,
		isExpanded:       is.isExpanded,
		hasToast:         is.hasToast,
		toastCount:       len(is.mainToasts),
		activeToastID:    is.activeToast.ID,
		activeToastMsg:   is.activeToast.Message,
		activeToastKind:  is.activeToast.Kind,
		activeToastNav:   is.activeToast.Target.Navigable(),
		hasItems:         is.hasItems,
		itemsVisible:     is.itemsVisible,
		runningCount:     is.runningCount,
		waitingCount:     is.waitingCount,
		unreadCount:      is.unreadCount,
		activeGroupCount: is.activeGroupCount,
		itemsDetailSig:   b.String(),
		winW:             int(winW),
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
func (w *Workbench) renderAttentionIsland() {
	c := ui.Current()
	if w == nil || c == nil {
		return
	}
	rev := w.islandRev()
	rev.BindUIContext(c)

	sizeReader := c.Size()
	titleBarReader := c.TitleBar()
	hoverSig := ui.NewSignal(false)
	toastTickSig := ui.NewSignal(uint64(0))

	trackIslandDeps := func() {
		rev.Track()
		_ = w.store.ToastsSig().Get()
		_ = w.store.ApprovalsSig().Get()
		_ = w.store.SessionsSig().Get()
		_ = w.store.ActiveSessionSig().Get()
		_ = w.store.RouteSig().Get()
		_ = w.store.CollabSig().Get()
		_ = w.store.NoosphereSig().Get()
	}

	// Reactive toast expiration, hover/expand pause-resume state machine, and dismissed-sig reset.
	ui.Watch(func() islandToastWatchKey {
		tv := w.store.ToastsSig().Get()
		iv := rev.Get()
		itemsVer := w.store.ApprovalsSig().Get() ^ w.store.SessionsSig().Get() ^ w.store.ActiveSessionSig().Get() ^ w.store.RouteSig().Get() ^ w.store.CollabSig().Get() ^ w.store.NoosphereSig().Get()
		tk := toastTickSig.Get()
		hovered := hoverSig.Get()
		is := w.computeIslandSnapshot()
		shouldPause := is.visible && (hovered || (w.islandExpanded() && is.hasItems))
		return islandToastWatchKey{
			toastsVer:   tv,
			islandVer:   iv,
			itemsVer:    itemsVer,
			tick:        tk,
			hovered:     hovered,
			shouldPause: shouldPause,
			hasItems:    is.hasItems,
			sig:         is.sig,
			visible:     is.visible,
		}
	}, func(k, _ islandToastWatchKey) {
		now := c.Now()
		if now.IsZero() {
			now = time.Now()
		}

		// Sync passive dismissal / collapse flags safely outside view body.
		islandDirty := false
		if !k.hasItems {
			if w.islandExpanded() {
				w.setIslandExpanded(false)
				islandDirty = true
			}
			if w.island.dismissedSig != "" {
				w.island.dismissedSig = ""
			}
		} else if w.island.dismissedSig != "" && w.island.dismissedSig != k.sig {
			w.island.dismissedSig = ""
			islandDirty = true
		}
		if !k.visible {
			if w.islandExpanded() {
				w.setIslandExpanded(false)
				islandDirty = true
			}
			w.island.hovered = false
			if k.hovered {
				hoverSig.Set(false)
			}
		} else if k.sig != "" {
			w.island.lastVisibleSign = k.sig
		}

		// Hover & expand countdown pause/resume state machine (1:1 AttentionIsland.tsx):
		// While pointer hovers the Dynamic Island OR the expanded tray is open, freeze
		// main-window toast expiration; upon leave + collapse, resume with >= 1500ms grace.
		var mainToasts []state.Toast
		w.store.Read(func(st *state.State) {
			mainToasts = state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain)
		})
		if len(mainToasts) > 0 {
			if k.shouldPause {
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
					w.store.ResumeWindowToasts(state.ToastWindowMain, now, attentionIslandResumeMin)
				}
			}
		} else {
			w.island.toastPaused = false
		}

		// Prune any already-expired (unpaused) toasts across all windows.
		w.store.PruneExpiredToasts(now)

		if islandDirty {
			rev.Bump()
		}

		// Schedule automatic wake-up for the soonest-expiring active (unpaused) toast across all windows.
		var allToasts []state.Toast
		w.store.Read(func(st *state.State) {
			allToasts = append([]state.Toast(nil), st.Toasts...)
		})
		if soonest := soonestToastDuration(allToasts, now); soonest > 0 {
			cancel := c.After(soonest, func() {
				pruneNow := c.Now()
				if pruneNow.IsZero() {
					pruneNow = time.Now()
				}
				w.store.PruneExpiredToasts(pruneNow)
				toastTickSig.Update(func(n uint64) uint64 { return n + 1 })
			})
			ui.OnCleanup(cancel)
		}
	})

	// Comparable render-key memo suppresses redundant DOM rebuilds when hover or
	// PauseWindowToasts/ResumeWindowToasts updates toast metadata without changing
	// visible island content (preserving pointer press/click continuity on buttons).
	renderKeyMemo := ui.NewMemo(func() islandRenderKey {
		trackIslandDeps()
		_ = w.store.DarkSig().Get()
		winW := sizeReader.Get().Width
		return w.buildIslandRenderKey(w.computeIslandSnapshot(), winW)
	})

	visibleMemo := ui.NewMemo(func() bool {
		return renderKeyMemo.Get().visible
	})

	ui.Show(visibleMemo, func() {
		ui.Overlay(func() {
			ui.Column().Key("attention-island-wrap").
				Style(
					style.Position(style.Absolute),
					style.Left(0),
					style.Right(0),
					style.Align(style.Center),
					style.Dynamic(func() style.Attr {
						w.localRev().Track()
						topOffset := float32(6)
						if w.mainWindow() != nil && runtime.GOOS != "js" {
							tbH := BraunTitleBarHeight
							if bar := titleBarReader.Get(); bar.Height > tbH {
								tbH = bar.Height
							}
							topOffset = (tbH - 28) / 2
							if topOffset < 3 {
								topOffset = 3
							}
						}
						return style.Top(topOffset)
					}),
				).
				PassThrough(true).
				Children(func() {
					var shellEl ui.Element
					shell := ui.Column().Key("attention-island-shell").
						Ref(&shellEl).
						Style(
							style.BorderWidth(1),
							style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 26, Spread: -4, Color: style.RGBA(0, 0, 0, 0.34)}),
							style.Dynamic(func() style.Attr {
								rk := renderKeyMemo.Get()
								winW := float32(rk.winW)

								pillBg := style.Hex("#181A20")
								pillBorder := style.RGBA(255, 255, 255, 0.14)
								if rk.dark {
									pillBg = style.Hex("#1E2028")
									pillBorder = style.RGBA(255, 255, 255, 0.18)
								}
								if rk.hasToast {
									_, toastAccent := islandToastTheme(rk.activeToastKind)
									pillBorder = toastAccent.Alpha(0.50)
								}

								maxCapsuleW := float32(460)
								if winW > 32 && winW-24 < maxCapsuleW {
									maxCapsuleW = winW - 24
								}
								expandedW := float32(404)
								if winW > 32 && winW-24 < expandedW {
									expandedW = winW - 24
								}
								if rk.hasToast && expandedW < 404 && winW > 440 {
									expandedW = 404
								}

								if rk.isExpanded {
									return style.Of(
										style.Background(pillBg),
										style.BorderColor(pillBorder),
										style.Width(expandedW),
										style.Padding(6, 8, 8, 8),
										style.Gap(6),
										style.Radius(16),
									)
								}
								if rk.hasToast {
									return style.Of(
										style.Background(pillBg),
										style.BorderColor(pillBorder),
										style.MaxWidth(maxCapsuleW),
										style.MinHeight(34),
										style.Padding(5, 9, 5, 10),
										style.Radius(18),
									)
								}
								return style.Of(
									style.Background(pillBg),
									style.BorderColor(pillBorder),
									style.MaxWidth(maxCapsuleW),
									style.Height(28),
									style.Padding(0, 8, 0, 10),
									style.Radius(99),
									style.Justify(style.Center),
								)
							}),
						).
						Role(ui.RoleStatus).
						Label("星序灵动岛").
						OnHover(func(in bool) {
							if w.island.hovered != in {
								w.island.hovered = in
								hoverSig.Set(in)
							}
						}).
						OnPressOutside(func() {
							if w.islandExpanded() {
								w.setIslandExpanded(false)
								rev.Bump()
							}
						})

					w.setIslandShellEl(shellEl)
					ui.OnCleanup(func() {
						w.clearIslandShellEl(shellEl)
					})

					shell.Children(func() {
						ui.Dynamic(func() {
							rk := renderKeyMemo.Get()
							if !rk.visible {
								return
							}
							pal := theme.For(rk.dark)
							winW := float32(rk.winW)
							is := w.computeIslandSnapshot()
							if !is.visible {
								return
							}

							pillInk := style.Hex("#F4F5F7")
							pillMuted := style.Hex("#9CA3AF")

							maxCapsuleW := float32(460)
							if winW > 32 && winW-24 < maxCapsuleW {
								maxCapsuleW = winW - 24
							}
							expandedW := float32(404)
							if winW > 32 && winW-24 < expandedW {
								expandedW = winW - 24
							}
							if is.hasToast && expandedW < 404 && winW > 440 {
								expandedW = 404
							}

							if is.hasToast {
								w.renderIslandToastRow(is, maxCapsuleW, expandedW, pillInk, pillMuted, rev)
							} else {
								w.renderIslandStatusRow(pal, is, pillInk, pillMuted, rev)
							}

							if is.isExpanded {
								w.renderIslandDropdown(pal, is, pillInk, pillMuted, rev)
							}
						})
					})
				})
		})
	})
}

func islandToastTheme(kind state.ToastKind) (iconName string, accent style.Color) {
	iconName = "info"
	accent = style.Hex("#60A5FA")
	switch kind {
	case state.ToastSuccess:
		iconName = "check-circle"
		accent = style.Hex("#5AC485")
	case state.ToastWarning:
		iconName = "alert-triangle"
		accent = style.Hex("#E5B25D")
	case state.ToastError:
		iconName = "x-circle"
		accent = style.Hex("#F07D4B")
	}
	return iconName, accent
}

func (w *Workbench) renderIslandToastRow(
	is islandSnapshot,
	maxCapsuleW, expandedW float32,
	pillInk, pillMuted style.Color,
	rev *state.LocalRev,
) {
	toastIconName, toastAccent := islandToastTheme(is.activeToast.Kind)
	toastMsgMaxW := maxCapsuleW - 110
	if is.isExpanded {
		toastMsgMaxW = expandedW - 110
	}
	if toastMsgMaxW < 120 {
		toastMsgMaxW = 120
	}

	rowAttrs := []style.Attr{style.Gap(8), style.Align(style.Center)}
	if is.isExpanded {
		rowAttrs = append(rowAttrs, style.Width(style.Fill))
	}
	ui.Row().Key("attention-island-toast").
		Style(rowAttrs...).
		Children(func() {
			// Semantic emblem badge
			ui.Box().
				Style(
					style.Width(22),
					style.Height(22),
					style.Radius(11),
					style.Background(toastAccent.Alpha(0.18)),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.NoShrink(true),
				).
				Children(func() {
					if ic := theme.Icon(toastIconName); ic != nil {
						ui.Icon(ic).Style(style.Width(12.5), style.Height(12.5), style.TextColor(toastAccent))
					} else {
						ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(toastAccent))
					}
				})

			if is.activeToast.Target.Navigable() {
				navAttrs := []style.Attr{
					style.Gap(5),
					style.Padding(2, 6),
					style.Radius(8),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(style.RGBA(255, 255, 255, 0.10))),
				}
				if is.isExpanded {
					navAttrs = append(navAttrs, style.Grow(1), style.MinWidth(0))
				}
				msgAttrs := []style.Attr{style.FontSize(12), style.FontWeight(550), style.TextColor(pillInk), style.MaxWidth(toastMsgMaxW)}
				if is.isExpanded {
					msgAttrs = append(msgAttrs, style.Grow(1), style.MinWidth(0))
				}
				target := is.activeToast.Target
				toastID := is.activeToast.ID
				ui.ButtonBase().Key("attention-island-toast-nav").
					Style(navAttrs...).
					Label("点击跳转").
					Tooltip("点击跳转").
					OnClick(func() {
						w.setIslandExpanded(false)
						w.island.toastPaused = false
						rev.Bump()
						w.store.DismissToast(toastID)
						w.navigateToastTarget(target)
					}).
					Children(func() {
						ui.Text(is.activeToast.Message).Style(msgAttrs...)
						if ic := theme.Icon("chevron-right"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pillMuted), style.NoShrink(true))
						}
					})
			} else {
				msgAttrs := []style.Attr{style.FontSize(12), style.FontWeight(550), style.TextColor(pillInk), style.MaxWidth(toastMsgMaxW)}
				if is.isExpanded {
					msgAttrs = append(msgAttrs, style.Grow(1), style.MinWidth(0))
				}
				ui.Text(is.activeToast.Message).Style(msgAttrs...)
			}

			if len(is.mainToasts) > 1 {
				ui.Box().
					Style(style.Padding(1, 6), style.Radius(99), style.Background(toastAccent.Alpha(0.20)), style.NoShrink(true)).
					Children(func() {
						ui.Textf("+%d", len(is.mainToasts)-1).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(toastAccent), style.SingleLine(true))
					})
			}

			if is.hasItems {
				expIcon := "chevron-down"
				expLabel := "展开活动会话列表"
				if is.isExpanded {
					expIcon = "chevron-up"
					expLabel = "收起活动会话列表"
				}
				ui.ButtonBase().Key("attention-island-expand").
					Style(
						style.Width(20),
						style.Height(20),
						style.Radius(10),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Hover(style.Background(style.RGBA(255, 255, 255, 0.12))),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Label(expLabel).
					Tooltip(expLabel).
					OnClick(func() {
						w.setIslandExpanded(!w.islandExpanded())
						rev.Bump()
					}).
					Children(func() {
						if ic := theme.Icon(expIcon); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pillMuted))
						}
					})
			}

			toastID := is.activeToast.ID
			ui.ButtonBase().Key("attention-island-toast-dismiss").
				Style(
					style.Width(20),
					style.Height(20),
					style.Radius(10),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Hover(style.Background(style.RGBA(255, 255, 255, 0.12))),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("关闭通知").
				Tooltip("关闭通知").
				OnClick(func() {
					w.store.DismissToast(toastID)
				}).
				Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pillMuted))
					}
				})
		})
}

func (w *Workbench) renderIslandStatusRow(
	pal theme.Palette,
	is islandSnapshot,
	pillInk, pillMuted style.Color,
	rev *state.LocalRev,
) {
	var (
		lead                attentionIslandItem
		dotCol              = pal.Blue
		statusLabel         = "有未读回复"
		headline            string
		runningSessionCount = is.runningCount - is.activeGroupCount
	)
	if is.hasItems {
		lead = is.items[0]
		switch {
		case is.waitingCount > 0:
			dotCol = pal.Amber
			statusLabel = fmt.Sprintf("%d 项待审批", is.waitingCount)
		case lead.status == "group_running":
			dotCol = style.Hex("#A78BFA")
			statusLabel = "群聊 · 运行中"
		case is.runningCount > 1:
			dotCol = pal.Blue
			statusLabel = "正在执行"
		case is.runningCount == 1:
			dotCol = pal.Orange
			statusLabel = "正在执行"
		case is.unreadCount > 0:
			dotCol = pal.Emerald
			statusLabel = fmt.Sprintf("%d 条未读", is.unreadCount)
		}

		headline = lead.title
		if is.waitingCount == 0 {
			switch {
			case runningSessionCount > 1 && is.activeGroupCount == 0:
				headline = fmt.Sprintf("%d 个会话运行中", runningSessionCount)
			case runningSessionCount == 0 && is.activeGroupCount > 1:
				headline = fmt.Sprintf("%d 个群聊运行中", is.activeGroupCount)
			case runningSessionCount > 0 && is.activeGroupCount > 0:
				headline = fmt.Sprintf("%d 项运行中", is.runningCount)
			}
		}
		if is.unreadCount > 0 && (is.runningCount > 0 || is.waitingCount > 0) {
			switch {
			case is.waitingCount > 0:
				statusLabel = fmt.Sprintf("待审批 · %d 未读", is.unreadCount)
			case lead.status == "group_running":
				statusLabel = fmt.Sprintf("群聊运行中 · %d 未读", is.unreadCount)
			default:
				statusLabel = fmt.Sprintf("运行中 · %d 未读", is.unreadCount)
			}
		}
	}

	headerAttrs := []style.Attr{style.Height(26), style.Gap(6), style.Align(style.Center)}
	if is.isExpanded {
		headerAttrs = append(headerAttrs, style.Width(style.Fill), style.Padding(0, 2, 0, 4))
	}

	// Background session status header row: clicking the pill ONLY toggles expand/collapse!
	ui.Row().Key("attention-island-pill").
		Style(headerAttrs...).
		Children(func() {
			expIcon := "chevron-down"
			toggleLabel := "展开活动会话列表"
			toggleTip := "点击展开活动会话列表"
			if is.isExpanded {
				expIcon = "chevron-up"
				toggleLabel = "收起活动会话列表"
				toggleTip = "点击收起活动会话列表"
			}

			toggleAttrs := []style.Attr{style.Height(26), style.Gap(6), style.Align(style.Center), style.Cursor(style.CursorPointer)}
			if is.isExpanded {
				toggleAttrs = append(toggleAttrs, style.Grow(1), style.MinWidth(0))
			}

			ui.ButtonBase().Key("attention-island-toggle").
				Style(toggleAttrs...).
				Label(toggleLabel).
				Tooltip(toggleTip).
				OnClick(func() {
					w.setIslandExpanded(!w.islandExpanded())
					rev.Bump()
				}).
				Children(func() {
					// GPU-driven pulsing LED dot (zero Go timer wakeups, AnimationFrameRate(2))
					isPulsing := is.runningCount > 0 || is.waitingCount > 0
					baseDot := dotCol
					dot := ui.Box().Style(
						style.Width(7),
						style.Height(7),
						style.Radius(4),
						style.NoShrink(true),
					)
					if isPulsing {
						dot.Draw(func(painter *ui.Painter, r ui.Rect) {
							alpha := float32(0.95)
							if (painter.Now().UnixMilli()/700)%2 == 1 {
								alpha = 0.45
							}
							painter.Fill(r, baseDot.Alpha(alpha), r.W/2)
							painter.AnimationFrameRate(2)
						})
					} else {
						dot.Style(style.Background(baseDot.Alpha(0.95)))
					}

					if lead.groupID != "" {
						if ic := theme.Icon("orbit"); ic != nil {
							ui.Icon(ic).Style(style.Width(13), style.Height(13), style.TextColor(dotCol), style.NoShrink(true))
						}
					} else if bmp := theme.AgentBrandBitmap(lead.agentKind, true); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true))
					}

					titleAttrs := []style.Attr{style.FontSize(11.5), style.FontWeight(650), style.TextColor(pillInk), style.SingleLine(true), style.Ellipsis("…")}
					if is.isExpanded {
						titleAttrs = append(titleAttrs, style.MinWidth(0), style.Shrink(1))
					} else {
						titleAttrs = append(titleAttrs, style.MaxWidth(155))
					}
					ui.Text(headline).Style(titleAttrs...)
					ui.Text("·").Style(style.FontSize(11), style.TextColor(pillMuted), style.SingleLine(true), style.NoShrink(true))
					ui.Text(statusLabel).
						Style(style.FontSize(11), style.TextColor(pillMuted), style.SingleLine(true), style.NoShrink(true))
					if is.isExpanded {
						ui.Spacer()
					}
					if ic := theme.Icon(expIcon); ic != nil {
						ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pillMuted), style.NoShrink(true))
					}
				})

			// Dismiss × button (hides passive status pill until new activity arrives;
			// never suppresses pending approvals requiring explicit action).
			if is.waitingCount == 0 {
				sig := is.sig
				ui.ButtonBase().Key("attention-island-dismiss").
					Style(
						style.Width(18),
						style.Height(18),
						style.Radius(9),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Hover(style.Background(style.RGBA(255, 255, 255, 0.12))),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Label("暂时隐藏状态岛").
					Tooltip("暂时隐藏").
					OnClick(func() {
						w.setIslandExpanded(false)
						w.island.dismissedSig = sig
						rev.Bump()
					}).
					Children(func() {
						if ic := theme.Icon("x"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(10.5), style.TextColor(pillMuted))
						}
					})
			}
		})
}

func (w *Workbench) renderIslandDropdown(
	pal theme.Palette,
	is islandSnapshot,
	pillInk, pillMuted style.Color,
	rev *state.LocalRev,
) {
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.RGBA(255, 255, 255, 0.10)))

	// Collapse expanded tray cleanly on Escape (only active while expanded dropdown is mounted).
	ui.Column().Key("attention-island-dropdown").
		Style(style.Width(style.Fill), style.MaxHeight(320), style.Gap(4)).
		OverlayShortcut(0, ui.KeyEscape, func() {
			if w.islandExpanded() {
				w.setIslandExpanded(false)
				rev.Bump()
			}
		}).
		Children(func() {
			// Compact tray header with count & optional "全部已读" action
			ui.Row().Style(style.Width(style.Fill), style.Padding(0, 4, 2, 4), style.Align(style.Center)).Children(func() {
				ui.Textf("活动会话 (%d)", len(is.items)).
					Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pillMuted), style.SingleLine(true))
				ui.Spacer()
				if is.unreadCount > 0 {
					itemsCopy := append([]attentionIslandItem(nil), is.items...)
					runningCount := is.runningCount
					waitingCount := is.waitingCount
					ui.ButtonBase().Key("attention-island-mark-all-read").
						Style(
							style.Height(20),
							style.Padding(0, 6),
							style.Radius(6),
							style.Align(style.Center),
							style.Hover(style.Background(style.RGBA(255, 255, 255, 0.10))),
							style.Cursor(style.CursorPointer),
						).
						Label("全部已读").
						OnClick(func() {
							markers := make(map[string]api.SessionReadMarker)
							w.store.Update(func(st *state.State) {
								if st.ReadMarkers == nil {
									st.ReadMarkers = make(map[string]api.SessionReadMarker)
								}
								for _, it := range itemsCopy {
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
								w.setIslandExpanded(false)
								rev.Bump()
							}
						}).
						Children(func() {
							ui.Text("全部已读").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pillMuted), style.SingleLine(true))
						})
				}
			})

			ui.ScrollView().Key("attention-island-dropdown-scroll").
				Style(style.Width(style.Fill), style.MaxHeight(276), style.Overflow(style.Clip)).
				Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						limit := len(is.items)
						if limit > maxIslandDropdownItems {
							limit = maxIslandDropdownItems
						}
						for i := 0; i < limit; i++ {
							it := is.items[i]
							if it.approvalID != "" && !it.isUserInput {
								w.renderIslandApprovalRow(pal, it, pillInk, pillMuted, rev)
								continue
							}
							if it.groupID != "" {
								groupDot := style.Hex("#A78BFA")
								gid := it.groupID
								ui.ButtonBase().Key("island-item-"+it.itemKey).
									Style(
										style.Width(style.Fill),
										style.Height(32),
										style.Padding(0, 8),
										style.Gap(7),
										style.Radius(8),
										style.Align(style.Center),
										style.Hover(style.Background(style.RGBA(255, 255, 255, 0.10))),
										style.Cursor(style.CursorPointer),
									).
									Label("切换到 " + it.title).
									OnClick(func() {
										w.setIslandExpanded(false)
										rev.Bump()
										w.OpenBotGroup(gid)
									}).
									Children(func() {
										ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(groupDot), style.NoShrink(true))
										if ic := theme.Icon("orbit"); ic != nil {
											ui.Icon(ic).Style(style.Width(13.5), style.Height(13.5), style.TextColor(groupDot), style.NoShrink(true))
										}
										ui.Text(it.title).
											Style(style.FontSize(12), style.TextColor(pillInk), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										ui.Box().
											Style(style.Padding(2, 6), style.Radius(99), style.Background(groupDot.Alpha(0.18)), style.NoShrink(true)).
											Children(func() {
												ui.Text("群聊 · 运行中").Style(style.FontSize(10), style.FontWeight(650), style.TextColor(groupDot), style.SingleLine(true))
											})
									})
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
							aid := it.agentID
							sid := it.sessionID
							ui.ButtonBase().Key("island-item-"+it.itemKey).
								Style(
									style.Width(style.Fill),
									style.Height(32),
									style.Padding(0, 8),
									style.Gap(7),
									style.Radius(8),
									style.Align(style.Center),
									style.Hover(style.Background(style.RGBA(255, 255, 255, 0.10))),
									style.Cursor(style.CursorPointer),
								).
								Label("切换到 " + it.title).
								OnClick(func() {
									w.setIslandExpanded(false)
									rev.Bump()
									w.OpenSessionInChat(aid, sid)
								}).
								Children(func() {
									ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(itDot), style.NoShrink(true))
									if bmp := theme.AgentBrandBitmap(it.agentKind, true); bmp != nil {
										ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true))
									}
									ui.Text(it.title).
										Style(style.FontSize(12), style.TextColor(pillInk), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									ui.Box().
										Style(style.Padding(2, 6), style.Radius(99), style.Background(itDot.Alpha(0.16)), style.NoShrink(true)).
										Children(func() {
											ui.Text(itTag).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(itDot), style.SingleLine(true))
										})
								})
						}
						if len(is.items) > limit {
							remaining := len(is.items) - limit
							ui.ButtonBase().Key("attention-island-more-inbox").
								Style(
									style.Width(style.Fill),
									style.Height(28),
									style.Padding(0, 8),
									style.Radius(7),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Hover(style.Background(style.RGBA(255, 255, 255, 0.08))),
									style.Cursor(style.CursorPointer),
								).
								Label("前往待办与审批收件箱查看全部").
								OnClick(func() {
									w.setIslandExpanded(false)
									rev.Bump()
									w.Navigate(state.RouteInbox, "")
								}).
								Children(func() {
									ui.Textf("还有 %d 项，前往收件箱查看全部 →", remaining).
										Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pillMuted), style.SingleLine(true))
								})
						}
					})
				})
		})
}

func (w *Workbench) renderIslandApprovalRow(pal theme.Palette, it attentionIslandItem, pillInk, pillMuted style.Color, rev *state.LocalRev) {
	busy := w.isApprovalBusy(it.approvalID)

	ui.Row().Key("island-approval-row-"+it.approvalID).
		Style(
			style.Width(style.Fill),
			style.Padding(6, 7, 6, 7),
			style.Gap(6),
			style.Radius(9),
			style.Background(style.RGBA(255, 255, 255, 0.05)),
			style.BorderWidth(1),
			style.BorderColor(pal.Amber.Alpha(0.32)),
			style.Align(style.Center),
		).
		Children(func() {
			aid := it.agentID
			sid := it.sessionID
			ui.ButtonBase().Key("island-item-"+it.itemKey).
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Padding(2, 4),
					style.Radius(6),
					style.Hover(style.Background(style.RGBA(255, 255, 255, 0.08))),
					style.Cursor(style.CursorPointer),
				).
				Label("切换到 " + it.title).
				Tooltip("点击跳转到会话").
				OnClick(func() {
					w.setIslandExpanded(false)
					rev.Bump()
					w.OpenSessionInChat(aid, sid)
				}).
				Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(2), style.MinWidth(0)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
							ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(pal.Amber), style.NoShrink(true))
							if bmp := theme.AgentBrandBitmap(it.agentKind, true); bmp != nil {
								ui.Image(bmp).Fit(ui.Contain).Style(style.Width(13), style.Height(13), style.Radius(3), style.NoShrink(true))
							}
							ui.Text(it.title).
								Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pillInk), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						})
						if it.approvalDetail != "" {
							ui.Text(it.approvalDetail).
								Style(style.FontSize(10.5), style.TextColor(pillMuted), style.Width(style.Fill), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
				})

			if !it.canInlineApprove {
				ui.ButtonBase().Key("island-open-approval-"+it.approvalID).
					Style(
						style.Height(24),
						style.Padding(0, 9),
						style.Radius(6),
						style.Background(pal.Amber.Alpha(0.18)),
						style.BorderWidth(1),
						style.BorderColor(pal.Amber.Alpha(0.45)),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(pal.Amber.Alpha(0.28))),
						style.NoShrink(true),
					).
					Label("前往处理 " + it.title).
					Tooltip("该引擎不支持快捷审批，前往会话处理").
					OnClick(func() {
						w.setIslandExpanded(false)
						rev.Bump()
						w.OpenSessionInChat(aid, sid)
					}).
					Children(func() {
						ui.Text("前往处理").
							Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Amber), style.SingleLine(true))
					})
				return
			}

			ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				approveBg := style.Hex("#1E8452")
				approveLabel := "批准"
				if busy {
					approveBg = approveBg.Alpha(0.55)
					approveLabel = "处理中"
				}
				approveAttrs := []style.Attr{
					style.Height(24),
					style.Padding(0, 8),
					style.Gap(3),
					style.Radius(6),
					style.Background(approveBg),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.NoShrink(true),
				}
				if !busy {
					approveAttrs = append(approveAttrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Hex("#259B61"))))
				}
				ui.ButtonBase().Key("island-approve-" + it.approvalID).
					Style(approveAttrs...).
					Label("批准 " + it.title).
					Tooltip("批准执行").
					Disabled(busy).
					OnClick(func() {
						if !busy {
							w.handleIslandApprovalDecision(it, true)
						}
					}).
					Children(func() {
						if !busy {
							if ic := theme.Icon("check"); ic != nil {
								ui.Icon(ic).Style(style.Width(10.5), style.Height(10.5), style.TextColor(style.Hex("#FFFFFF")), style.NoShrink(true))
							}
						}
						ui.Text(approveLabel).
							Style(style.FontSize(11), style.FontWeight(650), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
					})

				rejectBg := style.RGBA(239, 68, 68, 0.16)
				rejectBorder := style.Hex("#EF4444").Alpha(0.55)
				rejectInk := style.Hex("#FCA5A5")
				if busy {
					rejectBg = rejectBg.Alpha(0.50)
					rejectBorder = rejectBorder.Alpha(0.45)
					rejectInk = rejectInk.Alpha(0.55)
				}
				rejectAttrs := []style.Attr{
					style.Height(24),
					style.Padding(0, 8),
					style.Gap(3),
					style.Radius(6),
					style.Background(rejectBg),
					style.BorderWidth(1),
					style.BorderColor(rejectBorder),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.NoShrink(true),
				}
				if !busy {
					rejectAttrs = append(rejectAttrs, style.Cursor(style.CursorPointer), style.Hover(style.Background(style.RGBA(239, 68, 68, 0.28))))
				}
				ui.ButtonBase().Key("island-reject-" + it.approvalID).
					Style(rejectAttrs...).
					Label("拒绝 " + it.title).
					Tooltip("拒绝执行").
					Disabled(busy).
					OnClick(func() {
						if !busy {
							w.handleIslandApprovalDecision(it, false)
						}
					}).
					Children(func() {
						if ic := theme.Icon("x"); ic != nil {
							ui.Icon(ic).Style(style.Width(10.5), style.Height(10.5), style.TextColor(rejectInk), style.NoShrink(true))
						}
						ui.Text("拒绝").
							Style(style.FontSize(11), style.FontWeight(650), style.TextColor(rejectInk), style.SingleLine(true))
					})
			})
		})
}
