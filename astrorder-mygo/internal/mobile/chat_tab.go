package mobile

import (
	"context"
	"fmt"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mobChatRowKind uint8

const (
	mobRowLoadMore mobChatRowKind = iota
	mobRowUser
	mobRowAssistant
	mobRowProcessOnly
	mobRowApproval
)

type mobChatRow struct {
	key        string
	kind       mobChatRowKind
	msg        api.Message
	steps      []state.ProcessStep
	timelineID string
	approval   api.Approval
}

type mobStepCategory struct {
	key     string
	svgIcon string
	label   string
}

func (m *MobileApp) ensureMobileMarkdown(p theme.Palette) {
	if m.mdInit && m.mdDark == p.Dark {
		return
	}
	m.mdInit = true
	m.mdDark = p.Dark

	mt := theme.MarkdownTheme(p)
	mt.FontSize = 14.0
	mt.LineHeight = 1.50
	mt.CodeBlockBackground = p.CodeBg
	mt.CodeBlockBorder = p.CodeBorder
	mt.CodeBlockRadius = 8
	mt.CodeBlockPadding = 0.55
	mt.BlockSpacing = 0.38
	mt.ItemSpacing = 0.16
	mt.QuoteBar = p.QuoteBar
	mt.QuoteText = p.Muted
	mt.TableBorder = p.Border
	mt.TableHeader = p.CardHover
	mt.TableStripe = p.CardActive
	mt.Rule = p.Border
	mt.Checkbox = p.Orange

	m.mdOpts.Theme = mt
	m.mdOpts.Extensions = parser.Default
	m.mdOpts.ShareSelection = true
	m.mdOpts.OnLink = func(dest string) {
		lower := strings.ToLower(strings.TrimSpace(dest))
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			go func(u string) {
				_ = mygo.Shell.OpenExternal(u)
			}(dest)
			return
		}
		m.pushToast("已复制链接："+dest, state.ToastInfo)
	}
}

func (m *MobileApp) buildMobileStreamRows(snap *mobileSnap) []mobChatRow {
	rows := make([]mobChatRow, 0, len(snap.Messages)+len(snap.Approvals)+3)
	if snap.NextCursor != "" && len(snap.Messages) > 0 {
		rows = append(rows, mobChatRow{
			key:  "mob-load-more-" + snap.NextCursor,
			kind: mobRowLoadMore,
		})
	}
	sessionRunning := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"

	lastUserIdx := -1
	lastVisibleAssistantIdx := -1
	for i, msg := range snap.Messages {
		if msg.Role == "user" {
			lastUserIdx = i
			continue
		}
		isAct := msg.Kind == "thinking" || msg.Kind == "reasoning" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0
		if !isAct && msg.Role == "assistant" && (strings.TrimSpace(msg.EffectiveText()) != "" || len(msg.Attachments) > 0 || len(msg.Questions) > 0) {
			lastVisibleAssistantIdx = i
		}
	}

	var pendingSteps []state.ProcessStep
	covered := make(map[string]bool)
	flushSteps := func(suffix string) {
		if len(pendingSteps) == 0 {
			return
		}
		tid := "mob-tl-" + pendingSteps[0].ID + "-" + suffix
		rows = append(rows, mobChatRow{
			key:        tid,
			kind:       mobRowProcessOnly,
			steps:      pendingSteps,
			timelineID: tid,
		})
		pendingSteps = nil
	}

	for i, msg := range snap.Messages {
		isAct := msg.Kind == "thinking" || msg.Kind == "reasoning" || msg.Kind == "tool" || msg.Role == "tool" || len(msg.Tool) > 0
		inLiveTail := sessionRunning && i > lastUserIdx && i > lastVisibleAssistantIdx

		if isAct {
			step := mobMessageToProcessStep(msg, inLiveTail)
			pendingSteps = append(pendingSteps, step)
			covered[step.ID] = true
			continue
		}
		if msg.Role == "user" {
			flushSteps("pre-" + msg.ID)
			rows = append(rows, mobChatRow{
				key:  "mob-u-" + msg.ID,
				kind: mobRowUser,
				msg:  msg,
			})
			continue
		}
		if msg.Role == "assistant" && strings.TrimSpace(msg.EffectiveText()) == "" && len(msg.Attachments) == 0 && len(msg.Questions) == 0 {
			if strings.TrimSpace(msg.Thinking) != "" || strings.TrimSpace(msg.Reasoning) != "" {
				cm := msg
				cm.Kind = "thinking"
				step := mobMessageToProcessStep(cm, inLiveTail)
				pendingSteps = append(pendingSteps, step)
				covered[step.ID] = true
			}
			continue
		}
		if msg.Role == "assistant" && (strings.TrimSpace(msg.Thinking) != "" || strings.TrimSpace(msg.Reasoning) != "") {
			cm := msg
			cm.ID = msg.ID + "-thinking"
			cm.Kind = "thinking"
			pendingSteps = append(pendingSteps, mobMessageToProcessStep(cm, false))
		}
		tid := ""
		var attached []state.ProcessStep
		if len(pendingSteps) > 0 {
			tid = "mob-tl-" + msg.ID
			attached = pendingSteps
			pendingSteps = nil
		}
		rows = append(rows, mobChatRow{
			key:        "mob-a-" + msg.ID,
			kind:       mobRowAssistant,
			msg:        msg,
			steps:      attached,
			timelineID: tid,
		})
	}

	if sessionRunning {
		for _, st := range snap.ProcessSteps {
			if !covered[st.ID] && (st.Status == "running" || st.Status == "waiting_approval") {
				pendingSteps = append(pendingSteps, st)
				covered[st.ID] = true
			}
		}
	}
	flushSteps("tail")

	for _, ap := range snap.Approvals {
		if ap.State != "" && ap.State != "pending" {
			continue
		}
		rows = append(rows, mobChatRow{
			key:      "mob-ap-" + ap.ID,
			kind:     mobRowApproval,
			approval: ap,
		})
	}

	return rows
}

func mobMessageToProcessStep(msg api.Message, allowRunning bool) state.ProcessStep {
	step := state.ProcessStep{
		ID:          msg.ID,
		Kind:        msg.Kind,
		StartedAt:   msg.CreatedAt,
		CompletedAt: msg.CompletedAt,
	}
	if step.Kind == "" {
		step.Kind = "tool"
	}
	if step.Kind == "thinking" || step.Kind == "reasoning" {
		step.Kind = "thinking"
		step.Title = "思考与推理"
		step.Detail = strings.TrimSpace(msg.Thinking)
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(msg.Reasoning)
		}
		if step.Detail == "" {
			step.Detail = strings.TrimSpace(msg.EffectiveText())
		}
		if msg.CompletedAt != "" {
			step.Status = "completed"
		} else if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "completed"
		}
		return step
	}
	var rawStatus string
	if msg.Tool != nil {
		step.ToolName, _ = msg.Tool["name"].(string)
		step.Command, _ = msg.Tool["command"].(string)
		title, _ := msg.Tool["title"].(string)
		rawStatus, _ = msg.Tool["status"].(string)
		if title != "" {
			step.Title = title
		} else {
			step.Title = step.ToolName
		}
	}
	if step.Title == "" {
		step.Title = "工具执行"
	}
	step.Detail = strings.TrimSpace(msg.EffectiveText())
	switch strings.ToLower(strings.TrimSpace(rawStatus)) {
	case "failed", "error":
		step.Status = "failed"
	case "running", "in_progress":
		if allowRunning {
			step.Status = "running"
		} else {
			step.Status = "completed"
		}
	default:
		if msg.Error != "" {
			step.Status = "failed"
		} else {
			step.Status = "completed"
		}
	}
	return step
}

// renderChatTab renders the high-density 1:1 MobileWorkspace chat layout:
// compact 2-row session sub-bar (Title + Turn count + Model pill + Context usage),
// full-bleed edge-to-edge message stream, and floating pill composer with image paste.
func (m *MobileApp) renderChatTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.ensureMobileMarkdown(p)
	if m.expandedTimelines == nil {
		m.expandedTimelines = make(map[string]bool)
	}

	rows := m.buildMobileStreamRows(snap)
	userTurns := 0
	for _, r := range rows {
		if r.kind == mobRowUser {
			userTurns++
		}
	}

	ui.Column(c).
		Key("mob-chat-tab").
		Fill().
		Background(p.CanvasBg).
		MinHeight(0).
		Children(func() {
			// 0. Compact 2-row Session Sub-Bar (1:1 MobileWorkspace.tsx: Title + Turns + Model/Usage pills)
			m.renderMobileSessionSubBar(c, p, snap, userTurns)

			// 1. High-density full-bleed scrollable message stream
			// Horizontal swipe right on stream opens the Session Drawer smoothly without affecting vertical scroll.
			streamHost := ui.Box(c).
				Key("mob-chat-stream-host").
				Grow(1).
				WidthPercent(100).
				MinHeight(0).
				Clip()

			if !m.hasAnyOverlayOpen() {
				drawerW := m.drawerWidthFor(snap)
				bounds := ui.Rect{X: 0, W: drawerW}
				streamHost.Draggable(&m.edgeDragOffset, ui.DraggableOptions{
					Axis:   ui.Horizontal,
					Bounds: &bounds,
					Rigid:  true,
					Snap:   ui.Nearest(ui.Point{}, ui.Point{X: drawerW}),
				})
				if m.edgeDragOffset.X >= 52 || (!streamHost.Dragging() && m.edgeDragOffset.X >= drawerW*0.35) {
					m.triggerHaptic()
					m.OpenDrawer()
				}
			}

			streamHost.Children(func() {
				isLoadingInitial := snap.MessagesLoading ||
					(snap.HasSession && !snap.MessagesLoaded && m.Client() != nil) ||
					(!snap.HasSession && !snap.Connected && m.Client() != nil)
				if len(snap.Messages) == 0 && isLoadingInitial {
					m.renderMobileLoadingSkeleton(c, p, snap)
					return
				}
				if len(rows) == 0 {
					m.renderChatWelcome(c, p, snap)
					return
				}

				m.chatListState.Key = func(i int) any {
					if i >= 0 && i < len(rows) {
						return rows[i].key
					}
					return i
				}
				m.chatListState.FollowEnd = true
				m.chatListState.FollowAnimation = &ui.Animation{
					Duration: 180 * time.Millisecond,
					Ease:     ui.EaseOut,
				}

				// Auto-load older messages when user scrolls near the top (guarded so initial FollowEnd paint never triggers).
				if snap.NextCursor != "" && len(rows) > 1 {
					first, last := m.chatListState.Visible()
					if m.streamPaginationCheckedKey == snap.ActiveSessionKey && last >= first {
						fitsViewport := first == 0 && last >= len(rows)-1
						if first <= 1 && (!m.chatListState.AtEnd() || fitsViewport) {
							m.loadingOlderMu.Lock()
							loading := m.loadingOlder
							lastCur := m.loadingOlderCursor
							m.loadingOlderMu.Unlock()
							if !loading && lastCur != snap.NextCursor {
								m.loadOlderMessages(snap)
							}
						}
					}
				}
				m.streamPaginationCheckedKey = snap.ActiveSessionKey

				list := ui.List(c, &m.chatListState, len(rows), func(i int) {
					row := rows[i]
					ui.Column(c).WidthPercent(100).Children(func() {
						switch row.kind {
						case mobRowLoadMore:
							m.renderMobileLoadMoreRow(c, p, snap)
						case mobRowUser:
							m.renderMobileUserBubble(c, p, snap, row.msg)
						case mobRowAssistant:
							m.renderMobileAssistantCard(c, p, snap, row)
						case mobRowProcessOnly:
							m.renderMobileTimelineStrip(c, p, row.timelineID, row.steps)
						case mobRowApproval:
							m.renderMobileApprovalCard(c, p, snap, row.approval)
						}
					})
				}).Fill().Padding(6, 12, 8, 12).Gap(8).Selectable()

				// Sync background pull-to-refresh completion on UI thread (race-free)
				if m.chatPullRefresh.Refreshing && !m.chatPullBusy.Load() {
					m.chatPullRefresh.Refreshing = false
				}
				// Native iOS Pull-to-Load-Earlier / Pull-to-Refresh gesture!
				if list.PullToRefresh(&m.chatPullRefresh) {
					m.chatPullBusy.Store(true)
					if snap.NextCursor != "" {
						m.loadingOlderMu.Lock()
						m.loadingOlderCursor = ""
						m.loadingOlderMu.Unlock()
						m.loadOlderMessages(snap)
					} else {
						m.refreshActiveSessionFromPull(snap)
					}
				}

				if !m.chatListState.AtEnd() {
					ui.Row(c).
						Absolute().
						Left(0).
						Right(0).
						Bottom(8).
						Justify(ui.Center).
						Children(func() {
							pill := ui.Row(c).
								Key("mob-scroll-end-pill").
								Height(30).
								Padding(0, 12).
								Gap(5).
								AlignItems(ui.Center).
								Radius(99).
								Background(p.CardBg).
								Border(1, p.BorderStrong).
								Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.14)).
								Cursor(ui.CursorPointer).
								Label("回到底部")
							pill.Children(func() {
								mobSVGIcon(c, "arrow-down", 13, p.Orange)
								ui.Text(c, "回到底部").FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine()
							})
							if pill.Clicked() {
								m.chatListState.ScrollToEnd()
								m.triggerHaptic()
							}
						})
				}
			})

			// 2. Floating Compact Pill Composer + Staged Image Thumbnails
			m.renderMobileComposerDock(c, p, snap)
		})
}

func (m *MobileApp) renderMobileSessionSubBar(c *ui.Context, p theme.Palette, snap *mobileSnap, userTurns int) {
	titleText := "星序会话"
	if snap.HasSession {
		titleText = mobileDisplaySessionTitle(snap.Session)
	}
	modelLabel := state.FormatModelTriggerLabel(
		snap.Composer.ModelGroups,
		snap.Composer.SelectedProvider,
		snap.Composer.SelectedModel,
		snap.Composer.SelectedEffort,
	)
	usageText, usageCol := mobFormatContextUsage(p, snap.Usage)

	subBg := p.CanvasBg
	if p.Dark {
		subBg = ui.Hex("#16181D")
	}

	ui.Row(c.Key("mob-session-subbar")).
		WidthPercent(100).
		Padding(5, 8, 6, 12).
		Gap(6).
		AlignItems(ui.Center).
		Background(subBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				// Row 1: Session Title + Turn count pill + Running dot
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, titleText).
						FontSize(14).
						FontWeight(680).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)

					if userTurns > 0 {
						turnPill := ui.Row(c).
							Key("mob-turns-pill").
							Height(20).
							Padding(0, 7).
							Gap(2).
							AlignItems(ui.Center).
							Radius(99).
							Background(p.WellBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label(fmt.Sprintf("%d 轮", userTurns))
						turnPill.Children(func() {
							ui.Text(c, fmt.Sprintf("%d 轮", userTurns)).FontSize(10.5).FontWeight(600).TextColor(p.Muted).SingleLine()
							mobSVGIcon(c, "chevron-down", 9.5, p.Subtle)
						})
						if turnPill.Clicked() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "outline"
							m.triggerHaptic()
							m.Invalidate()
						}
					}

					if snap.HasSession && snap.Session.Status == "running" {
						ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
							theme.LiveSpinner(c, p, 11)
							ui.Text(c, "运行中").FontSize(10.5).FontWeight(650).TextColor(p.Blue).SingleLine()
						})
					} else if snap.HasSession && snap.Session.Status == "waiting_approval" {
						mobBadge(c, "待审批", p.Amber, p.AmberSoft)
					}
				})

				// Row 2: Model/Effort selector pill + Context usage pill (1:1 Image 2!)
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
					modelBtn := ui.Row(c).
						Key("mob-model-pill").
						Height(24).
						Padding(0, 8).
						Gap(4).
						AlignItems(ui.Center).
						Radius(99).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Cursor(ui.CursorPointer).
						Shrink(1).
						MinWidth(0).
						Label("选择模型")
					if modelBtn.Hovered() || modelBtn.Pressed() {
						modelBtn.Background(p.CardHover)
					}
					modelBtn.Children(func() {
						mobSVGIcon(c, "sparkles", 11.5, p.Orange)
						ui.Text(c, modelLabel).
							FontSize(11).
							FontWeight(640).
							TextColor(p.Ink).
							SingleLine().
							Ellipsis("…").
							Shrink(1).
							MinWidth(0)
					})
					if modelBtn.Clicked() {
						m.modelSheetOpen = true
						m.attachSheetOpen = false
						m.triggerHaptic()
						m.Invalidate()
					}

					usageBtn := ui.Row(c).
						Key("mob-usage-pill").
						Height(24).
						Padding(0, 8).
						Gap(4).
						AlignItems(ui.Center).
						Radius(99).
						Background(p.WellBg).
						Border(1, p.Border).
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("上下文用量")
					if usageBtn.Hovered() || usageBtn.Pressed() {
						usageBtn.Background(p.CardHover)
					}
					usageBtn.Children(func() {
						ui.Text(c, usageText).
							Font("monospace").
							FontSize(10.5).
							FontWeight(580).
							TextColor(usageCol).
							SingleLine()
					})
					if usageBtn.Clicked() {
						m.closeAllMenusAndSheets()
						m.activeSessionSheet = "status"
						m.triggerHaptic()
						m.Invalidate()
					}
				})
			})

			// Right compact session overflow "⋮" trigger (1:1 MobileWorkspace.tsx session operations menu!)
			moreBtn := ui.ButtonBase(c.Key("mob-session-more-btn")).
				Size(30, 34).
				Radius(8).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("会话操作").
				Shrink(0)
			if m.sessionMenuOpen {
				moreBtn.Background(p.OrangeSoft)
			} else if moreBtn.Pressed() || moreBtn.Hovered() {
				moreBtn.Background(p.CardHover)
			}
			moreBtn.Children(func() {
				icCol := p.Muted
				if m.sessionMenuOpen {
					icCol = p.Orange
				}
				mobSVGIcon(c, "more", 17, icCol)
			})
			if moreBtn.Clicked() {
				next := !m.sessionMenuOpen
				m.closeAllMenusAndSheets()
				m.drawerOpen = false
				m.sessionMenuOpen = next
				m.triggerHaptic()
				m.Invalidate()
			}
		})
}

func (m *MobileApp) renderMobileLoadMoreRow(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.loadingOlderMu.Lock()
	loading := m.loadingOlder
	m.loadingOlderMu.Unlock()

	ui.Row(c.Key("mob-load-more-row")).
		WidthPercent(100).
		Justify(ui.Center).
		Padding(4, 0, 6, 0).
		Children(func() {
			pill := ui.Row(c.Key("mob-load-earlier-btn")).
				Height(30).
				Padding(0, 12).
				Gap(6).
				AlignItems(ui.Center).
				Radius(99).
				Background(p.WellBg).
				Border(1, p.Border).
				Cursor(ui.CursorPointer).
				Label("加载更早消息")
			if pill.Hovered() || pill.Pressed() {
				pill.Background(p.CardHover)
			}
			pill.Children(func() {
				if loading {
					theme.LiveSpinner(c, p, 12)
					ui.Text(c, "正在加载更早消息…").FontSize(11.5).FontWeight(580).TextColor(p.Muted).SingleLine()
				} else {
					mobSVGIcon(c, "chevron-up", 12.5, p.Orange)
					ui.Text(c, "下拉或点此查看更早消息").FontSize(11.5).FontWeight(580).TextColor(p.Muted).SingleLine()
				}
			})
			if pill.Clicked() && !loading {
				m.loadingOlderMu.Lock()
				m.loadingOlderCursor = ""
				m.loadingOlderMu.Unlock()
				m.triggerHaptic()
				m.loadOlderMessages(snap)
			}
		})
}

func (m *MobileApp) loadOlderMessages(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || snap.NextCursor == "" {
		m.chatPullBusy.Store(false)
		return
	}
	m.loadingOlderMu.Lock()
	if m.loadingOlder || m.loadingOlderCursor == snap.NextCursor {
		m.loadingOlderMu.Unlock()
		m.chatPullBusy.Store(false)
		return
	}
	m.loadingOlder = true
	m.loadingOlderCursor = snap.NextCursor
	m.loadingOlderMu.Unlock()
	m.Invalidate()

	sess := snap.Session
	cursor := snap.NextCursor
	go func() {
		defer m.chatPullBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		older, nextCursor, err := cl.ListMessages(ctx, sess.ID, sess.AgentID, cursor, 50)
		m.loadingOlderMu.Lock()
		m.loadingOlder = false
		if err != nil {
			m.loadingOlderCursor = ""
		}
		m.loadingOlderMu.Unlock()

		if err != nil {
			m.pushToast("加载更早消息失败："+err.Error(), state.ToastWarning)
			m.Invalidate()
			return
		}
		key := sess.Key()
		m.store.Update(func(st *state.State) {
			existing := st.Messages[key]
			seen := make(map[string]bool, len(existing))
			for _, em := range existing {
				seen[em.ID] = true
			}
			merged := make([]api.Message, 0, len(older)+len(existing))
			for _, om := range older {
				if !seen[om.ID] {
					seen[om.ID] = true
					merged = append(merged, om)
				}
			}
			merged = append(merged, existing...)
			st.Messages[key] = merged
			st.MessageNextCursor[key] = nextCursor
		})
		m.Invalidate()
	}()
}

func (m *MobileApp) refreshActiveSessionFromPull(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		m.chatPullBusy.Store(false)
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		defer m.chatPullBusy.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		m.loadSessionDetails(ctx, cl, aid, sid)
		m.pushToast("已同步最新消息", state.ToastSuccess)
		m.Invalidate()
	}()
}

// renderMobileLoadingSkeleton draws a live pulsing Braun ET66 skeleton transition while
// the first transcript page is loading, preventing any jarring flash of empty starter cards.
func (m *MobileApp) renderMobileLoadingSkeleton(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	c.AnimationFrame()
	t := float64(now.UnixNano()) / 1e9
	wave := float32(0.55 + 0.45*math.Sin(t*3.2))
	wave2 := float32(0.55 + 0.45*math.Sin(t*3.2-1.1))

	shimmerA := ui.Hex("#EAE7DF").Alpha(0.55 + 0.45*wave)
	shimmerB := ui.Hex("#F2EFE8").Alpha(0.55 + 0.45*wave2)
	if p.Dark {
		shimmerA = ui.Hex("#252831").Alpha(0.55 + 0.45*wave)
		shimmerB = ui.Hex("#1C1E26").Alpha(0.55 + 0.45*wave2)
	}

	statusLabel := "正在加载对话记录…"
	if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
		statusLabel = fmt.Sprintf("正在加载「%s」…", mobileDisplaySessionTitle(snap.Session))
	} else if !snap.Connected {
		statusLabel = "正在连接星序服务…"
	}

	ui.Column(c.Key("mob-chat-loading-skeleton")).
		Fill().
		Padding(18, 14, 20, 14).
		Gap(16).
		Children(func() {
			ui.Row(c).WidthPercent(100).Justify(ui.Center).AlignItems(ui.Center).Gap(7).Padding(2, 0).Children(func() {
				theme.LiveSpinner(c, p, 14)
				ui.Text(c, statusLabel).FontSize(12.5).FontWeight(580).TextColor(p.Muted).SingleLine().Ellipsis("…")
			})

			// Turn 1: User bubble skeleton (right-aligned)
			ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
				ui.Column(c).
					WidthPercent(68).
					Padding(11, 13).
					Gap(7).
					Radius(14, 14, 4, 14).
					Background(shimmerA).
					Children(func() {
						ui.Box(c).WidthPercent(100).Height(11).Radius(5).Background(shimmerB)
						ui.Box(c).WidthPercent(62).Height(11).Radius(5).Background(shimmerB)
					})
			})

			// Turn 2: Assistant full-bleed markdown skeleton
			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				ui.Box(c).WidthPercent(46).Height(26).Radius(10).Background(shimmerB)
				ui.Box(c).WidthPercent(96).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(88).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(74).Height(12).Radius(5).Background(shimmerB)
				ui.Box(c).WidthPercent(84).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(52).Height(12).Radius(5).Background(shimmerB)
			})

			// Turn 3: Compact user + assistant follow-up skeleton
			ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
				ui.Box(c).WidthPercent(52).Height(34).Radius(14, 14, 4, 14).Background(shimmerA)
			})
			ui.Column(c).WidthPercent(100).Gap(9).Children(func() {
				ui.Box(c).WidthPercent(90).Height(12).Radius(5).Background(shimmerA)
				ui.Box(c).WidthPercent(68).Height(12).Radius(5).Background(shimmerB)
			})
		})
}

func (m *MobileApp) renderChatWelcome(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	ui.Scroll(c).
		Key("mob-chat-welcome-scroll").
		Fill().
		Children(func() {
			ui.Column(c).
				WidthPercent(100).
				Padding(36, 20, 24, 20).
				AlignItems(ui.Center).
				Gap(14).
				Children(func() {
					if logo := theme.BrandLogo(p.Dark); logo != nil {
						ui.Box(c).
							Padding(8).
							Radius(18).
							Background(p.CardBg).
							Border(1, p.Border).
							Shadow(0, 6, 18, -4, ui.RGBA(0, 0, 0, 0.10)).
							Children(func() {
								ui.Image(c, logo).Size(48, 48).Radius(12)
							})
					}

					title := "星序 · 移动控制台"
					if snap.HasSession && strings.TrimSpace(snap.Session.Title) != "" {
						title = strings.TrimSpace(snap.Session.Title)
					}
					ui.Text(c, title).
						FontSize(19).
						FontWeight(700).
						TextColor(p.Ink).
						Wrap()

					ui.Text(c, "随时随地操控工程会话、审批关键操作、连接识海记忆与多智能体协同。").
						FontSize(13).
						LineHeight(1.55).
						TextColor(p.Muted).
						Wrap()

					starters := []struct {
						id     string
						icon   string
						label  string
						prompt string
					}{
						{"swarm", "orbit", "启动 /swarm 协同", "/swarm "},
						{"plan", "tasks", "先制定 /plan 方案", "/plan "},
						{"review", "file-diff", "审查当前工作区变更", "请审查当前工作区的最新变更并列出关键风险。"},
					}

					ui.Column(c).WidthPercent(100).Gap(8).PaddingTop(8).Children(func() {
						for _, st := range starters {
							st := st
							chip := ui.Row(c).
								Key("mob-starter-"+st.id).
								WidthPercent(100).
								MinHeight(46).
								Padding(10, 14).
								Gap(10).
								AlignItems(ui.Center).
								Radius(12).
								Background(p.CardBg).
								Border(1, p.Border).
								Cursor(ui.CursorPointer).
								Label(st.label)
							if chip.Hovered() || chip.Pressed() {
								chip.Background(p.CardHover)
							}
							chip.Children(func() {
								ui.Box(c).
									Size(28, 28).
									Radius(8).
									Background(p.OrangeSoft).
									Center().
									Shrink(0).
									Children(func() {
										mobSVGIcon(c, st.icon, 15, p.Orange)
									})
								ui.Text(c, st.label).
									FontSize(13.5).
									FontWeight(620).
									TextColor(p.Ink).
									Grow(1).
									MinWidth(0).
									SingleLine().
									Ellipsis("…")
								mobSVGIcon(c, "chevron-right", 14, p.Subtle)
							})
							if chip.Clicked() {
								m.composerInput = st.prompt
								m.lastSyncedStoreInput = st.prompt
								snap.Composer.Input = st.prompt
								if m.store != nil {
									prompt := st.prompt
									m.store.Update(func(s *state.State) {
										s.Composer.Input = prompt
									})
								}
								m.voiceHolding = false
								m.composerHandle.Focus(c)
								m.triggerHaptic()
								m.Invalidate()
							}
						}
					})
				})
		})
}

func (m *MobileApp) renderMobileUserBubble(c *ui.Context, p theme.Palette, snap *mobileSnap, msg api.Message) {
	maxW := float32(316)
	if snap.ViewportW > 120 {
		maxW = min(332, snap.ViewportW*0.84)
	}
	text := strings.TrimSpace(msg.EffectiveText())
	ui.Column(c).WidthPercent(100).AlignItems(ui.End).Gap(4).Children(func() {
		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(c, p, msg.Attachments, true)
		}
		if text != "" {
			ui.Box(c).
				MaxWidth(maxW).
				Padding(7, 11).
				Radius(14, 14, 4, 14).
				Background(p.UserBubbleBg).
				Border(1, p.UserBubbleBorder).
				Children(func() {
					ui.Text(c, text).
						FontSize(13.8).
						LineHeight(1.46).
						TextColor(p.Ink).
						Wrap()
				})
		}
	})
}

func (m *MobileApp) renderMobileAssistantCard(c *ui.Context, p theme.Palette, snap *mobileSnap, row mobChatRow) {
	msg := row.msg

	// Full-bleed edge-to-edge assistant turn (1:1 Image 2: NO boxed border/padding overhead!).
	ui.Column(c).WidthPercent(100).AlignItems(ui.Start).Gap(5).Children(func() {
		if len(row.steps) > 0 {
			m.renderMobileTimelineStrip(c, p, row.timelineID, row.steps)
		}

		body := strings.TrimSpace(msg.EffectiveText())
		if body != "" {
			ui.Column(c).WidthPercent(100).Padding(0, 2).Children(func() {
				markdown.View(c, body, &m.mdOpts)
			})
		}

		if strings.TrimSpace(msg.Error) != "" {
			ui.Row(c).
				WidthPercent(100).
				Padding(8, 10).
				Gap(7).
				AlignItems(ui.Center).
				Radius(9).
				Background(p.RedSoft).
				Border(1, p.Red).
				Children(func() {
					mobSVGIcon(c, "x-circle", 14, p.Red)
					ui.Text(c, msg.Error).FontSize(12.5).TextColor(p.Red).Wrap().Grow(1).MinWidth(0)
				})
		}

		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(c, p, msg.Attachments, false)
		}
	})
}

func (m *MobileApp) renderMobileAttachmentsRow(c *ui.Context, p theme.Palette, atts []api.Attachment, alignEnd bool) {
	row := ui.Row(c).WidthPercent(100).Wrap().Gap(6)
	if alignEnd {
		row.Justify(ui.End)
	}
	row.Children(func() {
		for _, a := range atts {
			a := a
			if a.IsImage() {
				if bmp := m.cachedMobileBitmap(a.ID, a.URL); bmp != nil {
					ui.Box(c).
						Key("mob-att-img-"+a.ID+a.Name).
						Size(88, 88).
						Radius(10).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Clip().
						Children(func() {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						})
					continue
				}
			}
			ic := "file"
			if a.IsImage() {
				ic = "image"
			}
			ui.Row(c).
				Key("mob-att-"+a.ID+a.Name).
				Padding(4, 8).
				Gap(5).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.CardBg).
				Border(1, p.Border).
				Children(func() {
					mobSVGIcon(c, ic, 13, p.Muted)
					ui.Text(c, mobNonEmpty(a.Name, "附件")).FontSize(11.5).TextColor(p.Ink).SingleLine().MaxWidth(180).Ellipsis("…")
				})
		}
	})
}

func (m *MobileApp) renderMobileTimelineStrip(c *ui.Context, p theme.Palette, timelineID string, steps []state.ProcessStep) {
	if len(steps) == 0 {
		return
	}
	isRunning := false
	hasFailed := false
	for _, st := range steps {
		switch st.Status {
		case "running":
			isRunning = true
		case "failed", "error":
			hasFailed = true
		}
	}
	expanded := m.expandedTimelines[timelineID]
	cats := mobDistinctStepCategories(steps)
	catLabels := make([]string, 0, len(cats))
	for _, cat := range cats {
		catLabels = append(catLabels, cat.label)
	}
	summaryText := fmt.Sprintf("%s (%d 项)", strings.Join(catLabels, " · "), len(steps))

	cardBg := p.CardActive
	if p.Dark {
		cardBg = p.CardBg
	}
	borderCol := p.Border
	if isRunning {
		borderCol = p.Blue
	} else if hasFailed {
		borderCol = p.Red.Alpha(0.55)
	}

	ui.Column(c).
		Key("mob-tl-card-"+timelineID).
		WidthPercent(100).
		Radius(11).
		Background(cardBg).
		Border(1, borderCol).
		Clip().
		Children(func() {
			hdr := ui.Row(c).
				Key("mob-tl-hdr-"+timelineID).
				WidthPercent(100).
				MinHeight(34).
				Padding(6, 10).
				Gap(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(summaryText)
			if hdr.Hovered() || hdr.Pressed() {
				hdr.Background(p.CardHover)
			}
			hdr.Children(func() {
				if isRunning {
					theme.LiveSpinner(c, p, 14)
				} else {
					chev := "chevron-right"
					if expanded {
						chev = "chevron-down"
					}
					mobSVGIcon(c, chev, 13, p.Muted)
				}
				ui.Text(c, summaryText).
					FontSize(12.5).
					FontWeight(600).
					TextColor(p.Muted).
					SingleLine().
					Ellipsis("…").
					Grow(1).
					MinWidth(0)
				if hasFailed {
					ui.Text(c, "有失败").FontSize(11).FontWeight(650).TextColor(p.Red).SingleLine().Shrink(0)
				} else if isRunning {
					ui.Text(c, "运行中").FontSize(11).FontWeight(650).TextColor(p.Blue).SingleLine().Shrink(0)
				}
			})
			if hdr.Clicked() {
				m.expandedTimelines[timelineID] = !expanded
				m.triggerHaptic()
				m.Invalidate()
			}

			if expanded {
				ui.Column(c).
					WidthPercent(100).
					Padding(6, 11, 10, 11).
					Gap(6).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Children(func() {
						for idx, st := range steps {
							st := st
							ui.Row(c).
								Key(fmt.Sprintf("%s-s-%d-%s", timelineID, idx, st.ID)).
								WidthPercent(100).
								Gap(8).
								AlignItems(ui.Start).
								Children(func() {
									ui.Box(c).PaddingTop(2).Shrink(0).Children(func() {
										switch st.Status {
										case "running":
											theme.LiveSpinner(c, p, 13)
										case "failed", "error":
											mobSVGIcon(c, "x-circle", 13, p.Red)
										case "waiting_approval":
											mobSVGIcon(c, "alert-triangle", 13, p.Amber)
										default:
											mobSVGIcon(c, "check-circle", 13, p.Emerald)
										}
									})
									ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
										ui.Text(c, mobNonEmpty(st.Title, "执行步骤")).
											FontSize(12.5).
											FontWeight(600).
											TextColor(p.Ink).
											SingleLine().
											Ellipsis("…")
										snippet := strings.TrimSpace(st.Command)
										if snippet == "" {
											snippet = mobFirstLine(st.Detail, 96)
										}
										if snippet != "" {
											ui.Text(c, snippet).
												Font("monospace").
												FontSize(11).
												TextColor(p.Muted).
												Wrap()
										}
									})
								})
						}
					})
			}
		})
}

func (m *MobileApp) renderMobileApprovalCard(c *ui.Context, p theme.Palette, snap *mobileSnap, ap api.Approval) {
	ui.Column(c).
		Key("mob-approval-"+ap.ID).
		WidthPercent(100).
		Padding(11, 12).
		Gap(8).
		Radius(14).
		Background(p.CardBg).
		Border(1.5, p.Orange).
		Shadow(0, 4, 14, -4, ui.RGBA(217, 83, 30, 0.16)).
		Children(func() {
			ui.Row(c).WidthPercent(100).Gap(7).AlignItems(ui.Center).Children(func() {
				mobSkeuoIcon(c, "approval-strict", "alert-triangle", 17, p.Orange)
				mobBadge(c, "待审批", p.Orange, p.OrangeSoft)
				ui.Text(c, mobNonEmpty(ap.Title, "操作需要授权确认")).
					FontSize(13).
					FontWeight(700).
					TextColor(p.Ink).
					Grow(1).
					MinWidth(0).
					Wrap()
			})

			if detail := strings.TrimSpace(ap.Detail); detail != "" {
				ui.Box(c).
					WidthPercent(100).
					Padding(7, 9).
					Radius(9).
					Background(p.CodeBg).
					Border(1, p.CodeBorder).
					Children(func() {
						ui.Text(c, detail).
							Font("monospace").
							FontSize(11).
							LineHeight(1.42).
							TextColor(p.Ink).
							Wrap()
					})
			}

			ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
				approveBtn := ui.Row(c).
					Key("mob-ap-ok-"+ap.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.Orange).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("同意")
				if approveBtn.Pressed() {
					approveBtn.Background(p.Orange.Alpha(0.85))
				}
				approveBtn.Children(func() {
					mobSVGIcon(c, "check", 16, ui.Hex("#FFFFFF"))
					ui.Text(c, "同意").FontSize(14).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
				if approveBtn.Clicked() {
					m.resolveApproval(snap, ap, true)
				}

				rejectBtn := ui.Row(c).
					Key("mob-ap-no-"+ap.ID).
					Grow(1).
					Height(44).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.Red).
					Justify(ui.Center).
					AlignItems(ui.Center).
					Gap(6).
					Cursor(ui.CursorPointer).
					Label("拒绝")
				if rejectBtn.Hovered() || rejectBtn.Pressed() {
					rejectBtn.Background(p.RedSoft)
				}
				rejectBtn.Children(func() {
					mobSVGIcon(c, "x", 16, p.Red)
					ui.Text(c, "拒绝").FontSize(14).FontWeight(700).TextColor(p.Red).SingleLine()
				})
				if rejectBtn.Clicked() {
					m.resolveApproval(snap, ap, false)
				}
			})
		})
}

func (m *MobileApp) resolveApproval(snap *mobileSnap, ap api.Approval, approve bool) {
	nextState := "rejected"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		toastMsg = "已同意执行操作"
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			if cur, ok := st.Approvals[ap.ID]; ok {
				cur.State = nextState
				st.Approvals[ap.ID] = cur
			}
		})
	}
	m.triggerHaptic()
	m.pushToast(toastMsg, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil {
		return
	}
	sid := ap.SessionID
	if sid == "" && snap != nil {
		sid = snap.Session.ID
	}
	aid := ap.AgentID
	if aid == "" && snap != nil {
		aid = snap.Session.AgentID
	}
	target := ap.TargetID
	if target == "" {
		target = ap.ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var err error
		if approve {
			_, err = m.client.Approve(ctx, sid, aid, target)
		} else {
			_, err = m.client.Reject(ctx, sid, aid, target)
		}
		if err != nil {
			m.pushToast("审批提交失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) renderMobileComposerDock(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	// Keep persistent TextArea buffer synchronized with external Store mutations
	// (e.g. session switch or persisted composer draft hydration).
	if snap.Composer.Input != m.lastSyncedStoreInput {
		m.composerInput = snap.Composer.Input
		m.lastSyncedStoreInput = snap.Composer.Input
	}

	isRunning := snap.Session.Status == "running"
	hasAttachments := len(snap.Composer.Attachments) > 0
	hasInput := strings.TrimSpace(m.composerInput) != "" || hasAttachments

	pillShadow := ui.RGBA(15, 23, 42, 0.08)
	if p.Dark {
		pillShadow = ui.RGBA(0, 0, 0, 0.36)
	}

	// Floating high-density bottom dock (1:1 Image 2):
	// Staged image thumbnails float right above left edge + single rounded pill composer.
	ui.Column(c).
		Key("mob-composer-dock").
		WidthPercent(100).
		Padding(2, 10, 6, 10).
		Gap(6).
		Shrink(0).
		Children(func() {
			// Floating staged attachment thumbnails strip (1:1 Image 2 bottom-left thumbnail with dark × badge!)
			if hasAttachments {
				ui.Row(c.Key("mob-staged-attachments")).
					WidthPercent(100).
					Wrap().
					Gap(8).
					Padding(2, 2, 0, 2).
					Children(func() {
						for _, att := range snap.Composer.Attachments {
							att := att
							m.renderStagedAttachmentThumb(c, p, att)
						}
					})
			}

			// Compact "展开编辑 · N 字" utility chip when composing longer/multi-line text (1:1 MobileWorkspace.tsx)
			if rCount := len([]rune(m.composerInput)); rCount >= 24 || strings.Contains(m.composerInput, "\n") {
				ui.Row(c.Key("mob-expand-editor-row")).
					WidthPercent(100).
					Justify(ui.End).
					Padding(0, 2).
					Children(func() {
						expBtn := ui.Row(c.Key("mob-expand-editor-chip")).
							Height(24).
							Padding(0, 9).
							Gap(4).
							AlignItems(ui.Center).
							Radius(99).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Label("展开长消息编辑")
						if expBtn.Hovered() || expBtn.Pressed() {
							expBtn.Background(p.CardHover)
						}
						expBtn.Children(func() {
							mobSVGIcon(c, "maximize", 11.5, p.Orange)
							ui.Text(c, fmt.Sprintf("展开编辑 · %d 字", rCount)).FontSize(11).FontWeight(600).TextColor(p.Muted).SingleLine()
						})
						if expBtn.Clicked() {
							m.closeAllMenusAndSheets()
							m.activeSessionSheet = "expanded-editor"
							m.triggerHaptic()
							m.Invalidate()
						}
					})
			}

			// Single floating pill composer: [+] [草稿箱] [Auto-Grow TextArea / VoiceHold] [🎤] [Send/Stop]
			// Bottom-aligned controls stay anchored as the TextArea auto-grows from 1 to 6 real wrapped lines!
			ui.Row(c.Key("mob-composer-pill")).
				WidthPercent(100).
				MinHeight(44).
				Padding(4, 6).
				Gap(3).
				AlignItems(ui.End).
				Radius(22).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 3, 12, -2, pillShadow).
				Children(func() {
					// 1. "+" Attach / Photo / Camera / Paste / Slash Sheet button
					attachBtn := ui.Box(c).
						Key("mob-attach-btn").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("快捷命令与附件")
					if attachBtn.Hovered() || attachBtn.Pressed() {
						attachBtn.Background(p.CardHover)
					}
					attachBtn.Children(func() {
						mobSVGIcon(c, "plus", 18, p.Ink)
					})
					if attachBtn.Clicked() {
						m.closeAllMenusAndSheets()
						m.attachSheetOpen = true
						m.triggerHaptic()
						m.Invalidate()
					}

					// 2. Compact Draft Shelf icon button (1:1 Image 2!)
					draftBtn := ui.Box(c).
						Key("mob-draft-btn").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("草稿箱")
					if draftBtn.Hovered() || draftBtn.Pressed() {
						draftBtn.Background(p.CardHover)
					}
					draftBtn.Children(func() {
						mobSkeuoIcon(c, "inbox", "archive", 18, p.Muted)
						if snap.DraftCount > 0 {
							ui.Box(c).
								Absolute().
								Top(4).Right(3).
								Size(7, 7).
								Radius(4).
								Background(p.Orange)
						}
					})
					if draftBtn.Clicked() {
						m.toggleMobileDraftStash(snap)
					}

					// 3. Center auto-growing TextArea using MyGo's real wrapped Lines(1, 6) shaping (incl. CJK & IME!)
					if m.voiceHolding {
						m.renderMobileVoiceHoldBar(c, p)
					} else {
						ui.Box(c.Key("mob-composer-input-well")).
							Grow(1).
							MinWidth(0).
							Padding(1, 2, 1, 2).
							Children(func() {
								ta := ui.TextAreaBase(c.Key("mob-composer-textarea"), &m.composerInput).
									Bind(&m.composerHandle).
									WidthPercent(100).
									Lines(1, 6).
									Padding(6, 2, 7, 2).
									FontSize(14.5).
									LineHeight(1.42).
									TextColor(p.Ink).
									Placeholder("随心输入…").
									PlaceholderColor(p.Subtle).
									FocusRing(false).
									Label("消息输入框")
								ta.OnTextKey(func(k ui.TextKey) bool {
									if k.Key == ui.KeyEnter && k.Mods == 0 {
										cur := strings.TrimSpace(k.Text())
										if cur != "" || hasAttachments {
											m.composerInput = cur
											m.sendComposerMessage(snap)
											k.SetText("")
										}
										return true
									}
									return false
								})
								ta.OnPaste(func(pastedText string) bool {
									if strings.TrimSpace(pastedText) == "" {
										if m.tryPasteClipboardImage(snap) {
											m.composerHandle.Focus(c)
											return true
										}
									}
									return false
								})
							})
					}

					// 4. Compact Mic / Voice toggle icon inside pill (1:1 Image 2!)
					voiceBtn := ui.Box(c).
						Key("mob-voice-toggle").
						Size(32, 34).
						Radius(16).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("按住说话")
					if m.voiceHolding {
						voiceBtn.Background(p.OrangeSoft)
					} else if voiceBtn.Hovered() || voiceBtn.Pressed() {
						voiceBtn.Background(p.CardHover)
					}
					voiceBtn.Children(func() {
						if m.voiceHolding {
							mobSVGIcon(c, "edit", 16, p.Orange)
						} else {
							mobSVGIcon(c, "mic", 17, p.Muted)
						}
					})
					if voiceBtn.Clicked() {
						m.voiceHolding = !m.voiceHolding
						m.voiceStatus = ""
						m.triggerHaptic()
						m.Invalidate()
					}

					// 5. Circular 36x36 Send (#2563EB) or Stop (#EA580C) button
					if isRunning && !hasInput {
						stopBtn := ui.Box(c).
							Key("mob-stop-btn").
							Size(36, 36).
							Radius(18).
							Background(ui.Hex("#EA580C")).
							Center().
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("停止生成")
						stopBtn.Children(func() {
							mobSVGIcon(c, "stop", 15, ui.Hex("#FFFFFF"))
						})
						if stopBtn.Clicked() {
							m.stopActiveSession(snap)
						}
					} else {
						sendBg := p.SubmitDisabled
						sendIconCol := p.Subtle
						if hasInput {
							sendBg = ui.Hex("#2563EB")
							sendIconCol = ui.Hex("#FFFFFF")
						}
						sendBtn := ui.Box(c).
							Key("mob-send-btn").
							Size(36, 36).
							Radius(18).
							Background(sendBg).
							Center().
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("发送消息")
						sendBtn.Children(func() {
							mobSVGIcon(c, "send", 15, sendIconCol)
						})
						if sendBtn.Clicked() && hasInput {
							m.sendComposerMessage(snap)
						}
					}
				})
		})

	// Sync user typing back into Store so session-scoped composer drafts stay live and persisted.
	if m.composerInput != m.lastSyncedStoreInput {
		next := m.composerInput
		m.lastSyncedStoreInput = next
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Composer.Input = next
			})
		}
	}
}

func (m *MobileApp) renderStagedAttachmentThumb(c *ui.Context, p theme.Palette, att state.ComposerAttachment) {
	if att.Attachment.IsImage() {
		bmp := m.cachedMobileBitmap(att.Key, att.Attachment.URL)
		if bmp == nil && len(att.RawBytes) > 0 {
			bmp = m.decodeAndCacheMobileBitmap(att.Key, att.RawBytes)
		}
		wrap := ui.Box(c).
			Key("mob-staged-"+att.Key).
			Size(58, 58).
			Shrink(0)
		wrap.Children(func() {
			ui.Box(c).
				Fill().
				Radius(10).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Clip().
				Center().
				Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					} else {
						mobSVGIcon(c, "image", 20, p.Subtle)
					}
				})

			rmBtn := ui.Box(c).
				Key("mob-staged-rm-"+att.Key).
				Absolute().
				Top(-5).
				Right(-5).
				Size(20, 20).
				Radius(10).
				Background(ui.Hex("#1F2329")).
				Border(1.5, p.CanvasBg).
				Center().
				Cursor(ui.CursorPointer).
				Label("移除附件 " + att.Attachment.Name)
			rmBtn.Children(func() {
				mobSVGIcon(c, "x", 11, ui.Hex("#FFFFFF"))
			})
			if rmBtn.Clicked() {
				m.removeStagedAttachment(att.Key)
			}
		})
		return
	}

	chip := ui.Row(c).
		Key("mob-staged-file-"+att.Key).
		Height(32).
		Padding(0, 8).
		Gap(5).
		AlignItems(ui.Center).
		Radius(9).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Shrink(0)
	chip.Children(func() {
		mobSVGIcon(c, "file", 13, p.Muted)
		ui.Text(c, mobNonEmpty(att.Attachment.Name, "文件")).FontSize(11.5).TextColor(p.Ink).SingleLine().MaxWidth(140).Ellipsis("…")
		rmBtn := ui.Box(c).
			Key("mob-staged-rm-"+att.Key).
			Size(18, 18).
			Radius(9).
			Center().
			Cursor(ui.CursorPointer).
			Label("移除附件 " + att.Attachment.Name)
		rmBtn.Children(func() { mobSVGIcon(c, "x", 11, p.Muted) })
		if rmBtn.Clicked() {
			m.removeStagedAttachment(att.Key)
		}
	})
}

func (m *MobileApp) cachedMobileBitmap(key, rawURL string) *ui.Bitmap {
	m.imgMu.RLock()
	defer m.imgMu.RUnlock()
	if key != "" {
		if b := m.imgCache[key]; b != nil {
			return b
		}
	}
	if rawURL != "" {
		if b := m.imgCache[rawURL]; b != nil {
			return b
		}
	}
	return nil
}

func (m *MobileApp) decodeAndCacheMobileBitmap(key string, raw []byte) *ui.Bitmap {
	if key == "" || len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmapScaled(raw, 256)
	if err != nil || bmp == nil {
		bmp, err = ui.DecodeBitmap(raw)
		if err != nil || bmp == nil {
			return nil
		}
	}
	m.imgMu.Lock()
	if m.imgCache == nil {
		m.imgCache = make(map[string]*ui.Bitmap)
	}
	if len(m.imgCache) >= 36 {
		clear(m.imgCache)
	}
	m.imgCache[key] = bmp
	m.imgMu.Unlock()
	return bmp
}

func (m *MobileApp) removeStagedAttachment(key string) {
	if key == "" || m.store == nil {
		return
	}
	m.store.Update(func(st *state.State) {
		next := make([]state.ComposerAttachment, 0, len(st.Composer.Attachments))
		for _, a := range st.Composer.Attachments {
			if a.Key != key {
				next = append(next, a)
			}
		}
		st.Composer.Attachments = next
	})
	m.triggerHaptic()
	m.Invalidate()
}

func (m *MobileApp) toggleMobileDraftStash(snap *mobileSnap) {
	if m.store == nil {
		return
	}
	curText := strings.TrimSpace(m.composerInput)
	hasAtts := len(snap.Composer.Attachments) > 0
	if curText != "" || hasAtts {
		var res state.DraftActionResult
		m.store.Update(func(st *state.State) {
			if st.Drafts != nil {
				res = st.Drafts.ClickStashOrToggleWithSession(snap.ProjectID, snap.Session.Title, m.composerInput, st.Composer.Attachments)
				if res.Action == "stashed" {
					st.Composer.Input = res.NextText
					st.Composer.Attachments = res.NextAttachments
				}
			}
		})
		if res.Action == "stashed" {
			m.composerInput = ""
			m.lastSyncedStoreInput = ""
			m.triggerHaptic()
			m.pushToast("已暂存到草稿箱", state.ToastSuccess)
		}
		return
	}
	var restored state.DraftActionResult
	var ok bool
	m.store.Update(func(st *state.State) {
		if st.Drafts != nil {
			list := st.Drafts.List(snap.ProjectID)
			if len(list) > 0 {
				restored, ok = st.Drafts.RestoreDraftWithSession(snap.ProjectID, list[0].ID, snap.Session.Title, "", nil)
				if ok {
					st.Composer.Input = restored.NextText
					st.Composer.Attachments = restored.NextAttachments
				}
			}
		}
	})
	if ok {
		m.composerInput = restored.NextText
		m.lastSyncedStoreInput = restored.NextText
		m.triggerHaptic()
		m.pushToast("已恢复最近一条草稿", state.ToastInfo)
	} else {
		m.pushToast("草稿箱为空，输入文字或粘贴图片后点击即可暂存", state.ToastInfo)
	}
}

// tryPasteClipboardImage reads native iOS/desktop clipboard images (UIPasteboard.general via MyGo)
// or files and stages them directly as composer attachments with live thumbnails.
func (m *MobileApp) tryPasteClipboardImage(snap *mobileSnap) bool {
	if !mygo.App.IsReady() {
		return false
	}
	if files, err := mygo.Clipboard.ReadFiles(); err == nil && len(files) > 0 {
		attached := 0
		for _, path := range files {
			if raw, rErr := os.ReadFile(path); rErr == nil && len(raw) > 0 {
				name := filepath.Base(path)
				m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, raw), path, raw)
				attached++
			}
		}
		if attached > 0 {
			m.triggerHaptic()
			m.pushToast(fmt.Sprintf("已粘贴 %d 个附件", attached), state.ToastSuccess)
			return true
		}
	}
	if imgBytes := mygo.Clipboard.ReadImage(); len(imgBytes) > 0 {
		name := fmt.Sprintf("clipboard-%s.png", time.Now().Format("150405"))
		m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, imgBytes), "", imgBytes)
		m.triggerHaptic()
		m.pushToast("已粘贴剪贴板图片", state.ToastSuccess)
		return true
	}
	return false
}

func (m *MobileApp) stageMobileAttachmentBytes(snap *mobileSnap, name, mediaType, sourcePath string, raw []byte) {
	if len(raw) == 0 || m.store == nil {
		return
	}
	seq := m.attachSeq.Add(1)
	key := fmt.Sprintf("mob-att-%d-%d", time.Now().UnixNano(), seq)
	cp := append([]byte(nil), raw...)
	if mediaType == "" {
		mediaType = mobDetectMediaType(name, cp)
	}
	ca := state.ComposerAttachment{
		Key: key,
		Attachment: api.Attachment{
			Name:       name,
			MediaType:  mediaType,
			Size:       int64(len(cp)),
			SourcePath: sourcePath,
		},
		RawBytes: cp,
	}
	if ca.Attachment.IsImage() {
		_ = m.decodeAndCacheMobileBitmap(key, cp)
	}

	originKey := ""
	if snap != nil {
		originKey = snap.ActiveSessionKey
	}
	m.store.Update(func(st *state.State) {
		st.Composer.Attachments = append(st.Composer.Attachments, ca)
	})
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	pending := &mobPendingUpload{
		done:       make(chan struct{}),
		sessionKey: originKey,
	}
	m.attUploadMu.Lock()
	if m.attUploads == nil {
		m.attUploads = make(map[string]*mobPendingUpload)
	}
	m.attUploads[key] = pending
	m.attUploadMu.Unlock()

	go func(attKey, sessKey, fName, mType string, payload []byte, pnd *mobPendingUpload) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		uploaded, err := cl.UploadAttachment(ctx, fName, mType, payload)
		m.attUploadMu.Lock()
		pnd.uploaded = uploaded
		pnd.err = err
		close(pnd.done)
		m.attUploadMu.Unlock()
		if err != nil {
			m.pushToast("上传图片失败："+err.Error(), state.ToastError)
			return
		}
		if uploaded.ID != "" {
			if bmp := m.cachedMobileBitmap(attKey, ""); bmp != nil {
				m.imgMu.Lock()
				m.imgCache[uploaded.ID] = bmp
				if uploaded.URL != "" {
					m.imgCache[uploaded.URL] = bmp
				}
				m.imgMu.Unlock()
			}
			m.store.UpdateComposerAttachment(sessKey, attKey, uploaded)
		}
		m.Invalidate()
	}(key, originKey, name, mediaType, cp, pending)
}

func (m *MobileApp) pickMobilePhotos(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("相册选择器仅在真机运行时可用", state.ToastInfo)
		return
	}
	exts := []string{"png", "jpg", "jpeg", "webp", "gif", "heic", "mov", "mp4"}
	if runtime.GOOS == "ios" {
		// Routed to native iOS PHPickerViewController by Host.swift + AstrorderMediaPicker.swift
		exts = []string{"astrorder-photo-library"}
	}
	m.openMobileDialogAndStage(snap, "从相册选择图片", true, exts)
}

func (m *MobileApp) pickMobileCamera(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("相机仅在真机运行时可用", state.ToastInfo)
		return
	}
	exts := []string{"jpg", "jpeg", "png"}
	if runtime.GOOS == "ios" {
		// Routed to native iOS UIImagePickerController (.camera) by Host.swift + AstrorderMediaPicker.swift
		exts = []string{"astrorder-camera"}
	}
	m.openMobileDialogAndStage(snap, "拍摄照片", false, exts)
}

func (m *MobileApp) pickMobileFiles(snap *mobileSnap) {
	if !mygo.App.IsReady() {
		m.pushToast("文件选择器仅在真机运行时可用", state.ToastInfo)
		return
	}
	m.openMobileDialogAndStage(snap, "选择文件", true, []string{"png", "jpg", "jpeg", "webp", "gif", "heic", "pdf", "txt", "md", "json", "csv", "zip"})
}

func (m *MobileApp) openMobileDialogAndStage(snap *mobileSnap, title string, multiple bool, extensions []string) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:    title,
			Multiple: multiple,
			Filters: []mygo.FileFilter{
				{Name: title, Extensions: extensions},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		attached := 0
		for _, pth := range paths {
			if raw, rErr := os.ReadFile(pth); rErr == nil && len(raw) > 0 {
				name := filepath.Base(pth)
				m.stageMobileAttachmentBytes(snap, name, mobDetectMediaType(name, raw), pth, raw)
				attached++
			}
		}
		if attached > 0 {
			m.triggerHaptic()
			m.pushToast(fmt.Sprintf("已添加 %d 个附件", attached), state.ToastSuccess)
		}
	}()
}

func mobDetectMediaType(name string, raw []byte) string {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			if semi := strings.IndexByte(mt, ';'); semi >= 0 {
				mt = strings.TrimSpace(mt[:semi])
			}
			return mt
		}
	}
	if len(raw) > 0 {
		return http.DetectContentType(raw)
	}
	return "application/octet-stream"
}

func (m *MobileApp) renderMobileVoiceHoldBar(c *ui.Context, p theme.Palette) {
	bar := ui.Row(c).
		Key("mob-voice-hold-bar").
		Grow(1).
		Height(42).
		Radius(14).
		Padding(0, 14).
		Gap(8).
		Justify(ui.Center).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label("按住说话")

	pressed := bar.Pressed()
	if pressed {
		if m.voiceStatus != "recording" {
			m.voiceStatus = "recording"
			m.triggerHaptic()
		}
		bar.Background(p.Orange).Border(1.5, p.Orange)
	} else {
		if m.voiceStatus == "recording" {
			m.voiceStatus = "captured"
			m.triggerHaptic()
			m.pushToast("语音采集完成，已准备识别发送", state.ToastInfo)
		}
		bar.Background(p.CardBg).Border(1.5, p.BorderStrong)
	}

	bar.Children(func() {
		if pressed {
			mobSVGIcon(c, "mic", 17, ui.Hex("#FFFFFF"))
			ui.Text(c, "正在聆听 · 松手完成").
				FontSize(13.5).
				FontWeight(700).
				TextColor(ui.Hex("#FFFFFF")).
				SingleLine()
		} else {
			mobSVGIcon(c, "mic", 16, p.Orange)
			label := "按住说话"
			if m.voiceStatus == "captured" {
				label = "按住继续说话"
			}
			ui.Text(c, label).
				FontSize(13.5).
				FontWeight(650).
				TextColor(p.Ink).
				SingleLine()
		}
	})
}

func (m *MobileApp) sendComposerMessage(snap *mobileSnap) {
	text := strings.TrimSpace(m.composerInput)
	var staged []state.ComposerAttachment
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			staged = append([]state.ComposerAttachment(nil), st.Composer.Attachments...)
		})
	}
	if text == "" && len(staged) == 0 {
		return
	}
	m.composerInput = ""
	m.lastSyncedStoreInput = ""
	if snap != nil {
		snap.Composer.Input = ""
		snap.Composer.Attachments = nil
	}
	m.triggerHaptic()

	agentID := snap.Session.AgentID
	sessionID := snap.Session.ID
	if agentID == "" {
		agentID = snap.Agent.ID
	}
	optimisticAtts := make([]api.Attachment, 0, len(staged))
	for _, sa := range staged {
		a := sa.Attachment
		if a.ID == "" {
			a.ID = sa.Key
		}
		optimisticAtts = append(optimisticAtts, a)
	}
	if m.store != nil {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		localMsg := api.Message{
			ID:          fmt.Sprintf("mob-local-%d", time.Now().UnixNano()),
			SessionID:   sessionID,
			AgentID:     agentID,
			Role:        "user",
			Kind:        "message",
			Text:        text,
			Attachments: optimisticAtts,
			CreatedAt:   nowStr,
		}
		m.store.Update(func(st *state.State) {
			key := st.ActiveSessionKey
			if key == "" && agentID != "" && sessionID != "" {
				key = api.ScopeKey(agentID, sessionID)
				st.ActiveSessionKey = key
			}
			if key != "" {
				st.Messages[key] = append(st.Messages[key], localMsg)
			}
			st.Composer.Input = ""
			st.Composer.Attachments = nil
		})
	}
	m.chatListState.ScrollToEnd()
	m.Invalidate()

	cl := m.Client()
	if cl == nil || sessionID == "" || agentID == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func(stagedCopy []state.ComposerAttachment) {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		var finalAttIDs []string
		for _, sa := range stagedCopy {
			att := sa.Attachment
			if att.ID == "" {
				m.attUploadMu.Lock()
				pnd := m.attUploads[sa.Key]
				m.attUploadMu.Unlock()
				if pnd != nil {
					select {
					case <-pnd.done:
						if pnd.err == nil && pnd.uploaded.ID != "" {
							att = pnd.uploaded
						}
					case <-ctx.Done():
					}
				}
			}
			if att.ID == "" && len(sa.RawBytes) > 0 {
				if uploaded, upErr := cl.UploadAttachment(ctx, att.Name, att.MediaType, sa.RawBytes); upErr == nil && uploaded.ID != "" {
					att = uploaded
				}
			}
			if att.ID != "" {
				finalAttIDs = append(finalAttIDs, att.ID)
			}
		}

		cmd, err := cl.SendMessage(ctx, api.SendMessageRequest{
			SessionID:     sessionID,
			AgentID:       agentID,
			Text:          text,
			AttachmentIDs: finalAttIDs,
			Provider:      provider,
			Model:         model,
			Effort:        effort,
		})
		if err != nil {
			m.pushToast("发送失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		if m.store != nil {
			m.store.UpsertCommand(cmd)
		}
		m.Invalidate()
	}(staged)
}

func (m *MobileApp) stopActiveSession(snap *mobileSnap) {
	m.triggerHaptic()
	if m.store != nil && snap.ActiveSessionKey != "" {
		m.store.Update(func(st *state.State) {
			if s, ok := st.Sessions[snap.ActiveSessionKey]; ok {
				s.Status = "idle"
				st.Sessions[snap.ActiveSessionKey] = s
			}
		})
	}
	m.pushToast("已发送停止指令", state.ToastInfo)
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := m.client.StopSession(ctx, sid, aid); err != nil {
			m.pushToast("停止会话失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

// renderChatSheets draws crisp iOS-style bottom sheets for Model/Effort selection
// and Quick Attachments / Slash Commands on ui.Overlay.
func (m *MobileApp) renderChatSheets(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.modelSheetOpen && !m.attachSheetOpen {
		return
	}
	padBottom := max(snap.SafeBottom, float32(14))

	ui.Overlay(c, func() {
		backdrop := ui.Box(c).
			Key("mob-sheet-backdrop").
			Absolute().
			Left(0).
			Top(0).
			Right(0).
			Bottom(0).
			Background(p.OverlayBackdrop).
			Cursor(ui.CursorPointer).
			Label("关闭弹窗遮罩")
		if backdrop.Clicked() {
			m.modelSheetOpen = false
			m.attachSheetOpen = false
			m.Invalidate()
		}

		sheet := ui.Column(c).
			Key("mob-bottom-sheet").
			Absolute().
			Left(0).
			Right(0).
			Bottom(0).
			Radius(18, 18, 0, 0).
			Background(p.CardBg).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.BorderStrong).
			Padding(10, 16, padBottom, 16).
			Gap(12).
			Shadow(0, -8, 28, -4, ui.RGBA(0, 0, 0, 0.24))

		sheet.Children(func() {
			// Grabber pill
			ui.Row(c).WidthPercent(100).Justify(ui.Center).PaddingBottom(2).Children(func() {
				ui.Box(c).Width(38).Height(4).Radius(2).Background(p.BorderStrong)
			})

			if m.modelSheetOpen {
				m.renderModelSheetBody(c, p, snap)
			} else if m.attachSheetOpen {
				m.renderAttachSheetBody(c, p, snap)
			}
		})

		if sheet.OverlayShortcut(0, ui.KeyEscape) {
			m.modelSheetOpen = false
			m.attachSheetOpen = false
			m.Invalidate()
		}
	})
}

func (m *MobileApp) renderModelSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	groups := snap.Composer.ModelGroups
	if len(groups) == 0 {
		groups = state.GroupModels([]api.ModelChoice{
			{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
			{Provider: "antigravity", Model: "gemini-neon-medium", Label: "Gemini Neon (medium)"},
			{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
			{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
			{Provider: "antigravity", Model: "claude-opus-5.5-high", Label: "Claude Opus 5.5 (high)"},
			{Provider: "codex", Model: "gpt-5.4", Label: "GPT-5.4"},
		}, snap.Composer.ModelQuotas)
	}

	activeGroup := state.FindModelGroup(groups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
	curEffort := state.NormalizeEffort(snap.Composer.SelectedEffort)
	if curEffort == "" && state.IsAntigravityProvider(snap.Composer.SelectedProvider) {
		_, curEffort = state.ParseAntigravityModelID(snap.Composer.SelectedModel)
	}
	if curEffort == "" {
		curEffort = "high"
	}

	// Sheet title bar
	ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
		mobSVGIcon(c, "sparkles", 16, p.Orange)
		ui.Box(c).Width(7)
		ui.Text(c, "模型与推理强度").FontSize(16).FontWeight(700).TextColor(p.Ink).Grow(1).SingleLine()
		closeBtn := ui.Box(c).
			Key("mob-model-sheet-close").
			Size(34, 34).
			Radius(17).
			Background(p.WellBg).
			Center().
			Cursor(ui.CursorPointer).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon(c, "x", 15, p.Muted) })
		if closeBtn.Clicked() {
			m.modelSheetOpen = false
			m.Invalidate()
		}
	})

	// Segmented Reasoning Effort Picker (低 / 中 / 高 / 超高)
	efforts := []state.EffortOption{
		{Value: "low", Label: "低"},
		{Value: "medium", Label: "中"},
		{Value: "high", Label: "高"},
		{Value: "xhigh", Label: "超高"},
	}
	if activeGroup != nil && activeGroup.IsGrouped && len(activeGroup.Variants) > 1 {
		efforts = state.AvailableEffortsForModel(activeGroup, nil)
	}

	ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
		ui.Text(c, "推理强度").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
		ui.Row(c).
			WidthPercent(100).
			Padding(4).
			Gap(4).
			Radius(12).
			Background(p.WellBg).
			Children(func() {
				for _, opt := range efforts {
					opt := opt
					selected := opt.Value == curEffort
					effCol := theme.EffortColor(opt.Value)
					seg := ui.Row(c).
						Key("mob-effort-"+opt.Value).
						Grow(1).
						Height(38).
						Radius(9).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("推理强度 " + opt.Label)
					if selected {
						seg.Background(p.CardBg).Border(1.5, effCol)
					}
					seg.Children(func() {
						txtCol := p.Muted
						if selected {
							txtCol = p.Ink
						}
						ui.Text(c, opt.Label).FontSize(13).FontWeight(680).TextColor(txtCol).SingleLine()
					})
					if seg.Clicked() {
						m.applyMobileEffortSelection(snap, activeGroup, opt.Value)
					}
				}
			})
	})

	// Grouped Model List
	ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
		ui.Text(c, "可用模型").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
		ui.Scroll(c).WidthPercent(100).MaxHeight(310).Children(func() {
			ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
				for _, g := range groups {
					g := g
					isSelected := activeGroup != nil && activeGroup.Key == g.Key
					rowBg := p.CardActive
					rowBorder := p.Border
					if isSelected {
						rowBg = p.SelectedBg
						rowBorder = p.Orange
					}
					row := ui.Row(c).
						Key("mob-model-row-"+g.Key).
						WidthPercent(100).
						MinHeight(50).
						Padding(9, 12).
						Gap(10).
						AlignItems(ui.Center).
						Radius(12).
						Background(rowBg).
						Border(1, rowBorder).
						Cursor(ui.CursorPointer).
						Label(g.BaseName)
					row.Children(func() {
						if bmp := theme.AgentBrandBitmap(g.Provider, p.Dark); bmp != nil {
							ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain).Radius(5).Shrink(0)
						} else {
							mobSVGIcon(c, "sparkles", 16, p.Orange)
						}
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, g.BaseName).FontSize(14).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
							meta := strings.TrimSpace(g.Provider)
							if g.IsGrouped && len(g.EffortLevels) > 0 {
								meta += fmt.Sprintf(" · %d 档推理", len(g.EffortLevels))
							}
							ui.Text(c, meta).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
						})
						if g.QuotaLabel != "" {
							qBg, qFg := p.EmeraldSoft, p.Emerald
							switch g.QuotaStatus {
							case "tight":
								qBg, qFg = p.AmberSoft, p.Amber
							case "exhausted":
								qBg, qFg = p.RedSoft, p.Red
							}
							mobBadge(c, g.QuotaLabel, qFg, qBg)
						}
						if isSelected {
							mobSVGIcon(c, "check", 16, p.Orange)
						}
					})
					if row.Clicked() {
						m.applyMobileModelSelection(snap, g, curEffort)
					}
				}
			})
		})
	})
}

func (m *MobileApp) applyMobileModelSelection(snap *mobileSnap, group state.ModelGroup, curEffort string) {
	provider, modelID, resolvedEffort := state.ResolveModelID(group, curEffort)
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			st.Composer.SelectedProvider = provider
			st.Composer.SelectedModel = modelID
			if resolvedEffort != "" {
				st.Composer.SelectedEffort = resolvedEffort
			}
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				sess.SelectedModelProvider = provider
				sess.SelectedModel = modelID
				if resolvedEffort != "" {
					sess.SelectedReasoningEffort = resolvedEffort
				}
				st.Sessions[st.ActiveSessionKey] = sess
			}
		})
	}
	m.modelSheetOpen = false
	m.triggerHaptic()
	m.pushToast("已切换模型："+group.BaseName, state.ToastSuccess)
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := m.client.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
			m.pushToast("同步模型失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		if resolvedEffort != "" && !state.IsAntigravityProvider(provider) {
			_ = m.client.SetSessionReasoning(ctx, sid, aid, resolvedEffort)
		}
	}()
}

func (m *MobileApp) applyMobileEffortSelection(snap *mobileSnap, activeGroup *state.ModelGroup, effort string) {
	norm := state.NormalizeEffort(effort)
	if norm == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	modelID := snap.Composer.SelectedModel
	if activeGroup != nil && activeGroup.IsGrouped {
		provider, modelID, norm = state.ResolveModelID(*activeGroup, norm)
	}
	if m.store != nil {
		m.store.Update(func(st *state.State) {
			st.Composer.SelectedEffort = norm
			if provider != "" {
				st.Composer.SelectedProvider = provider
			}
			if modelID != "" {
				st.Composer.SelectedModel = modelID
			}
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				sess.SelectedReasoningEffort = norm
				if modelID != "" {
					sess.SelectedModel = modelID
				}
				if provider != "" {
					sess.SelectedModelProvider = provider
				}
				st.Sessions[st.ActiveSessionKey] = sess
			}
		})
	}
	m.triggerHaptic()
	m.pushToast("推理强度已设为："+state.EffortLabel(norm), state.ToastSuccess)
	m.Invalidate()

	if m.client == nil || !snap.HasSession {
		return
	}
	sid, aid := snap.Session.ID, snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if activeGroup != nil && activeGroup.IsGrouped && modelID != "" {
			if _, err := m.client.SetSessionModel(ctx, sid, aid, provider, modelID); err != nil {
				m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
				m.Invalidate()
			}
			return
		}
		if err := m.client.SetSessionReasoning(ctx, sid, aid, norm); err != nil {
			m.pushToast("同步推理强度失败："+err.Error(), state.ToastError)
			m.Invalidate()
		}
	}()
}

func (m *MobileApp) renderAttachSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
		mobSVGIcon(c, "paperclip", 16, p.Orange)
		ui.Box(c).Width(7)
		ui.Text(c, "快捷指令与附件").FontSize(16).FontWeight(700).TextColor(p.Ink).Grow(1).SingleLine()
		closeBtn := ui.Box(c).
			Key("mob-attach-sheet-close").
			Size(34, 34).
			Radius(17).
			Background(p.WellBg).
			Center().
			Cursor(ui.CursorPointer).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon(c, "x", 15, p.Muted) })
		if closeBtn.Clicked() {
			m.attachSheetOpen = false
			m.Invalidate()
		}
	})

	// Native iOS Photo Library (PHPickerViewController) + Camera + Clipboard Image Paste + Files Browser
	ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
		mediaTile := func(key, icon, title, subtitle string, onClick func()) {
			tile := ui.Column(c).
				Key("mob-media-"+key).
				Grow(1).
				Basis(0).
				MinHeight(68).
				Padding(10, 6).
				Gap(5).
				Radius(12).
				Background(p.CardActive).
				Border(1, p.Border).
				Justify(ui.Center).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(title)
			if tile.Hovered() || tile.Pressed() {
				tile.Background(p.CardHover)
			}
			tile.Children(func() {
				mobSVGIcon(c, icon, 20, p.Orange)
				ui.Text(c, title).FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(10).TextColor(p.Muted).SingleLine().Ellipsis("…")
				}
			})
			if tile.Clicked() {
				m.attachSheetOpen = false
				m.triggerHaptic()
				if onClick != nil {
					onClick()
				}
				m.Invalidate()
			}
		}
		mediaTile("album", "image", "相册选图", "照片与视频", func() {
			m.pickMobilePhotos(snap)
		})
		mediaTile("camera", "camera", "拍照", "拍摄发送", func() {
			m.pickMobileCamera(snap)
		})
		mediaTile("paste-img", "copy", "粘贴图片", "读取剪贴板", func() {
			if !m.tryPasteClipboardImage(snap) {
				m.pushToast("剪贴板中暂无图片", state.ToastInfo)
			}
		})
		mediaTile("files", "file", "选择文件", "文件浏览器", func() {
			m.pickMobileFiles(snap)
		})
	})

	// Quick slash commands (/swarm, /plan, /compact)
	ui.Text(c, "快捷斜杠命令").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
	cmds := []struct {
		cmd  string
		icon string
		desc string
	}{
		{"/swarm ", "orbit", "启动多智能体并行协同作战"},
		{"/plan ", "tasks", "先制定可评审的分步执行方案"},
		{"/compact", "layers", "压缩当前上下文释放 Token 空间"},
	}
	ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
		for _, item := range cmds {
			item := item
			row := ui.Row(c).
				Key("mob-cmd-"+strings.TrimSpace(item.cmd)).
				WidthPercent(100).
				MinHeight(46).
				Padding(9, 12).
				Gap(10).
				AlignItems(ui.Center).
				Radius(11).
				Background(p.CardActive).
				Border(1, p.Border).
				Cursor(ui.CursorPointer).
				Label(strings.TrimSpace(item.cmd))
			if row.Hovered() || row.Pressed() {
				row.Background(p.CardHover)
			}
			row.Children(func() {
				mobSVGIcon(c, item.icon, 16, p.Orange)
				ui.Text(c, strings.TrimSpace(item.cmd)).
					Font("monospace").
					FontSize(13.5).
					FontWeight(700).
					TextColor(p.Ink).
					Shrink(0)
				ui.Text(c, item.desc).
					FontSize(12).
					TextColor(p.Muted).
					SingleLine().
					Ellipsis("…").
					Grow(1).
					MinWidth(0)
			})
			if row.Clicked() {
				m.composerInput = item.cmd
				m.lastSyncedStoreInput = item.cmd
				if m.store != nil {
					cmdText := item.cmd
					m.store.Update(func(st *state.State) {
						st.Composer.Input = cmdText
					})
				}
				m.voiceHolding = false
				m.attachSheetOpen = false
				m.composerHandle.Focus(c)
				m.triggerHaptic()
				m.Invalidate()
			}
		}
	})
}

// --- Shared Mobile Visual Helpers (prefixed mob* to avoid package collisions) ---

func mobSVGIcon(c *ui.Context, name string, size float32, col ui.Color) {
	if svg := theme.Icon(name); svg != nil {
		ui.Icon(c, svg).FontSize(size).TextColor(col).Shrink(0)
	}
}

func mobSkeuoIcon(c *ui.Context, skeuoName, fallbackSVG string, size float32, col ui.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Fit(ui.Contain).Shrink(0)
		return
	}
	mobSVGIcon(c, fallbackSVG, size*0.82, col)
}

func mobBadge(c *ui.Context, label string, fg, bg ui.Color) {
	ui.Box(c).Padding(2, 7).Radius(99).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, label).FontSize(10.5).FontWeight(680).TextColor(fg).SingleLine()
	})
}

func mobNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func mobAgentLabel(ag api.Agent, fallbackID string) string {
	if strings.TrimSpace(ag.Name) != "" {
		return strings.TrimSpace(ag.Name)
	}
	k := strings.ToLower(strings.TrimSpace(ag.Kind))
	if k == "" {
		k = strings.ToLower(strings.TrimSpace(fallbackID))
	}
	switch {
	case strings.Contains(k, "antigravity") || strings.Contains(k, "agy"):
		return "Antigravity"
	case strings.Contains(k, "codex"):
		return "Codex"
	case strings.Contains(k, "hermes"):
		return "Hermes"
	case strings.Contains(k, "grok"):
		return "Grok"
	case strings.Contains(k, "claude"):
		return "Claude"
	default:
		return "星序助手"
	}
}

func mobShortModelName(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	return s
}

func mobFormatShortTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.Local().Format("15:04")
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.Local().Format("15:04")
	}
	if len(raw) >= 16 && raw[10] == 'T' {
		return raw[11:16]
	}
	return raw
}

func mobFirstLine(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	r := []rune(s)
	if len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return s
}

func mobFormatContextUsage(p theme.Palette, u api.SessionUsage) (string, ui.Color) {
	used := u.LastInputTokens
	if used == 0 {
		used = u.TotalTokens
	}
	win := u.ContextWindow
	col := p.Muted
	if win > 0 {
		pct := u.UsedPercentage
		if pct == 0 {
			pct = float64(used) * 100 / float64(win)
		}
		if pct >= 90 {
			col = p.Red
		} else if pct >= 78 {
			col = p.Amber
		}
		return fmt.Sprintf("%s / %s", mobFormatTokensK(used), mobFormatTokensK(win)), col
	}
	if used > 0 {
		return mobFormatTokensK(used), col
	}
	return "-- / --", p.Subtle
}

func mobFormatTokensK(n int64) string {
	if n >= 1000 {
		return fmt.Sprintf("%.0fk", math.Round(float64(n)/1000.0))
	}
	return fmt.Sprintf("%d", n)
}

func mobClassifyStep(st state.ProcessStep) mobStepCategory {
	kind := strings.ToLower(strings.TrimSpace(st.Kind))
	if kind == "thinking" || kind == "reasoning" {
		return mobStepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"}
	}
	combined := strings.ToLower(st.ToolName + " " + st.Title)
	switch {
	case strings.Contains(combined, "search") || strings.Contains(combined, "grep") || strings.Contains(combined, "find") || strings.Contains(combined, "搜索"):
		return mobStepCategory{key: "search", svgIcon: "search", label: "搜索"}
	case strings.Contains(combined, "read") || strings.Contains(combined, "view") || strings.Contains(combined, "读取"):
		return mobStepCategory{key: "read", svgIcon: "book", label: "读取"}
	case strings.Contains(combined, "edit") || strings.Contains(combined, "write") || strings.Contains(combined, "修改"):
		return mobStepCategory{key: "edit", svgIcon: "edit", label: "修改"}
	case st.Command != "" || strings.Contains(combined, "command") || strings.Contains(combined, "bash") || strings.Contains(combined, "exec") || strings.Contains(combined, "运行"):
		return mobStepCategory{key: "run", svgIcon: "terminal", label: "运行"}
	default:
		return mobStepCategory{key: "tool", svgIcon: "wrench", label: "运行"}
	}
}

func mobDistinctStepCategories(steps []state.ProcessStep) []mobStepCategory {
	seen := make(map[string]bool, 4)
	out := make([]mobStepCategory, 0, 3)
	for _, st := range steps {
		cat := mobClassifyStep(st)
		if seen[cat.key] {
			continue
		}
		seen[cat.key] = true
		out = append(out, cat)
		if len(out) >= 3 {
			break
		}
	}
	if len(out) == 0 {
		out = append(out, mobStepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"})
	}
	return out
}
