package shell

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type attentionIslandItem struct {
	key       string
	agentID   string
	sessionID string
	agentKind string
	title     string
	status    string // waiting_approval | running | unread
	updatedAt string
}

type attentionIslandState struct {
	expanded        bool
	dismissedSig    string
	lastVisibleSign string
}

func (w *Workbench) collectAttentionItems(snap shellSnapshot) (items []attentionIslandItem, runningCount int, waitingCount int, unreadCount int) {
	var (
		activeKey string
		isChat    = w.isChatLayout(snap)
	)
	w.store.Read(func(st *state.State) {
		activeKey = st.ActiveSessionKey
		seen := make(map[string]bool)
		for k, s := range st.Sessions {
			if state.IsHiddenRailSession(s) {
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
				agentID:   s.AgentID,
				sessionID: s.ID,
				agentKind: agKind,
				title:     title,
				status:    status,
				updatedAt: s.UpdatedAt,
			})
		}
	})

	prio := func(st string) int {
		switch st {
		case "waiting_approval":
			return 0
		case "running":
			return 1
		default:
			return 2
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
		return items[i].key < items[j].key
	})
	return items, runningCount, waitingCount, unreadCount
}

// renderAttentionIsland renders the sleek top-center dark Dynamic Island pill
// matching original WebView's AttentionIsland.tsx (`● [A] 功能迭代 · 正在执行 · 1 未读 v ×`).
func (w *Workbench) renderAttentionIsland(c *ui.Context, pal theme.Palette, snap shellSnapshot) {
	items, runningCount, waitingCount, unreadCount := w.collectAttentionItems(snap)
	if len(items) == 0 {
		w.island.expanded = false
		w.island.dismissedSig = ""
		return
	}

	// Build stable signature so dismissal resets automatically when new activity arrives.
	sig := fmt.Sprintf("%d:%d:%d:%s", waitingCount, runningCount, unreadCount, items[0].key)
	if w.island.dismissedSig != "" && w.island.dismissedSig == sig {
		return
	}
	if w.island.dismissedSig != "" && w.island.dismissedSig != sig {
		w.island.dismissedSig = ""
	}
	w.island.lastVisibleSign = sig

	lead := items[0]
	dotCol := pal.Blue
	statusLabel := "有未读回复"
	switch {
	case waitingCount > 0:
		dotCol = pal.Amber
		statusLabel = fmt.Sprintf("%d 项待审批", waitingCount)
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

	headline := lead.title
	if runningCount > 1 && waitingCount == 0 {
		headline = fmt.Sprintf("%d 个会话运行中", runningCount)
	}
	if unreadCount > 0 && (runningCount > 0 || waitingCount > 0) {
		statusLabel = fmt.Sprintf("运行中 · %d 未读", unreadCount)
		if waitingCount > 0 {
			statusLabel = fmt.Sprintf("待审批 · %d 未读", unreadCount)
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

	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	pulseOn := (now.UnixMilli()/700)%2 == 1
	if runningCount > 0 || waitingCount > 0 {
		c.After(700 * time.Millisecond)
	}

	// Center Attention Island within the active main content pane (offset by NavRail + open Sidebar)
	// so it sits cleanly in the open header whitespace without overlapping left realm tabs or titles.
	hasSidebar := w.isChatLayout(snap) || (snap.ActiveRoute == state.RouteOps && (snap.ActiveSubTab == "" || snap.ActiveSubTab == state.OpsTabMonitor))
	leftOffset := theme.NavRailWidth
	if hasSidebar && !snap.SidebarCollapsed {
		leftOffset += theme.SidebarWidth
	}
	rightOffset := float32(0)
	if w.isChatLayout(snap) && snap.SidecarOpen && snap.SidecarWidth > 0 {
		rightOffset = snap.SidecarWidth
	}

	ui.Overlay(c, func() {
		ui.Column(c.Key("attention-island-wrap")).
			Absolute().
			Top(10).
			Left(leftOffset).
			Right(rightOffset).
			AlignItems(ui.Center).
			Gap(6).
			PassThrough().
			Children(func() {
				pill := ui.Row(c.Key("attention-island-pill")).
					Height(28).
					Padding(0, 8, 0, 10).
					Gap(6).
					Radius(99).
					Background(pillBg).
					Border(1, pillBorder).
					Shadow(0, 8, 22, -4, pillShadow).
					AlignItems(ui.Center).
					Role(ui.RoleStatus).
					Label("后台会话状态岛")

				pill.Children(func() {
					// Pulsing status dot
					dotAlpha := float32(0.95)
					if (runningCount > 0 || waitingCount > 0) && !pulseOn {
						dotAlpha = 0.45
					}
					ui.Box(c).Size(7, 7).Radius(4).Background(dotCol.Alpha(dotAlpha)).Shrink(0)

					// Main jump button: Agent icon + headline + status
					jumpBtn := ui.ButtonBase(c.Key("attention-island-jump")).
						Height(26).
						Gap(6).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("跳转到 " + lead.title).
						Tooltip("点击跳转到 " + lead.title)
					jumpBtn.Children(func() {
						if bmp := theme.AgentBrandBitmap(lead.agentKind, true); bmp != nil {
							ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Radius(3).Shrink(0)
						}
						ui.Text(c, headline).
							FontSize(11.5).
							FontWeight(650).
							TextColor(pillInk).
							MaxWidth(150).
							SingleLine().
							Ellipsis("…")
						ui.Text(c, "·").FontSize(11).TextColor(pillMuted).SingleLine()
						ui.Text(c, statusLabel).
							FontSize(11).
							TextColor(pillMuted).
							SingleLine()
					})
					if jumpBtn.Clicked() {
						w.island.expanded = false
						w.OpenSessionInChat(lead.agentID, lead.sessionID)
					}

					// Expand dropdown chevron button
					expIcon := "chevron-down"
					if w.island.expanded {
						expIcon = "chevron-up"
					}
					expBtn := ui.ButtonBase(c.Key("attention-island-expand")).
						Size(20, 20).
						Radius(10).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
						Label("展开活动会话列表").
						Tooltip("查看全部活动会话")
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

					// Dismiss X button
					closeBtn := ui.ButtonBase(c.Key("attention-island-dismiss")).
						Size(18, 18).
						Radius(9).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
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
				})

				// Expanded activity dropdown
				if w.island.expanded {
					ui.Column(c.Key("attention-island-dropdown")).
						Width(320).
						MaxHeight(260).
						Padding(6).
						Gap(2).
						Radius(12).
						Background(pillBg).
						Border(1, pillBorder).
						Shadow(0, 14, 32, -6, pillShadow).
						Children(func() {
							limit := len(items)
							if limit > 8 {
								limit = 8
							}
							for i := 0; i < limit; i++ {
								it := items[i]
								itDot := pal.Emerald
								itTag := "未读"
								switch it.status {
								case "waiting_approval":
									itDot = pal.Amber
									itTag = "待审批"
								case "running":
									itDot = pal.Orange
									itTag = "运行中"
								}
								row := ui.ButtonBase(c.Key("island-item-"+it.key)).
									FillWidth().
									Height(30).
									Padding(0, 8).
									Gap(7).
									Radius(7).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("切换到 " + it.title)
								if row.Hovered() {
									row.Background(ui.RGBA(255, 255, 255, 0.09))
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
									ui.Text(c, itTag).FontSize(10.5).TextColor(itDot).Shrink(0).SingleLine()
								})
								if row.Clicked() {
									w.island.expanded = false
									w.OpenSessionInChat(it.agentID, it.sessionID)
								}
							}
						})
				}
			})
	})
}
