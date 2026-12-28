package mobile

import (
	"context"
	"fmt"
	"math"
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
	mobRowUser mobChatRowKind = iota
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
	mt.FontSize = 13.8
	mt.LineHeight = 1.54
	mt.CodeBlockBackground = p.CodeBg
	mt.CodeBlockBorder = p.CodeBorder
	mt.CodeBlockRadius = 9
	mt.CodeBlockPadding = 0.65
	mt.BlockSpacing = 0.45
	mt.ItemSpacing = 0.18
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
	rows := make([]mobChatRow, 0, len(snap.Messages)+len(snap.Approvals)+2)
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

// renderChatTab renders the touch-friendly iOS mobile chat transcript,
// inline approval cards, collapsible process timeline, and bottom composer dock.
func (m *MobileApp) renderChatTab(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.ensureMobileMarkdown(p)
	if m.expandedTimelines == nil {
		m.expandedTimelines = make(map[string]bool)
	}

	rows := m.buildMobileStreamRows(snap)

	ui.Column(c).
		Key("mob-chat-tab").
		Fill().
		Background(p.CanvasBg).
		MinHeight(0).
		Children(func() {
			// 1. Scrollable touch-friendly message stream
			streamHost := ui.Box(c).
				Key("mob-chat-stream-host").
				Grow(1).
				WidthPercent(100).
				MinHeight(0).
				Clip()

			streamHost.Children(func() {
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

				ui.List(c, &m.chatListState, len(rows), func(i int) {
					row := rows[i]
					ui.Column(c).WidthPercent(100).Children(func() {
						switch row.kind {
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
				}).Fill().Padding(10, 14, 12, 14).Gap(10).Selectable()

				if !m.chatListState.AtEnd() {
					ui.Row(c).
						Absolute().
						Left(0).
						Right(0).
						Bottom(10).
						Justify(ui.Center).
						Children(func() {
							pill := ui.Row(c).
								Key("mob-scroll-end-pill").
								Height(34).
								Padding(0, 14).
								Gap(6).
								AlignItems(ui.Center).
								Radius(99).
								Background(p.CardBg).
								Border(1, p.BorderStrong).
								Shadow(0, 4, 14, 0, ui.RGBA(0, 0, 0, 0.16)).
								Cursor(ui.CursorPointer).
								Label("回到底部")
							pill.Children(func() {
								mobSVGIcon(c, "arrow-down", 14, p.Orange)
								ui.Text(c, "回到底部").FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
							})
							if pill.Clicked() {
								m.chatListState.ScrollToEnd()
								m.triggerHaptic()
							}
						})
				}
			})

			// 2. Bottom Mobile Composer Dock
			m.renderMobileComposerDock(c, p, snap)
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
	maxW := float32(296)
	if snap.ViewportW > 120 {
		maxW = min(312, snap.ViewportW*0.80)
	}
	text := strings.TrimSpace(msg.EffectiveText())
	ui.Column(c).WidthPercent(100).AlignItems(ui.End).Gap(4).Children(func() {
		if text != "" {
			ui.Box(c).
				MaxWidth(maxW).
				Padding(8, 12).
				Radius(14, 14, 4, 14).
				Background(p.UserBubbleBg).
				Border(1, p.UserBubbleBorder).
				Children(func() {
					ui.Text(c, text).
						FontSize(13.8).
						LineHeight(1.48).
						TextColor(p.Ink).
						Wrap()
				})
		}
		if len(msg.Attachments) > 0 {
			m.renderMobileAttachmentsRow(c, p, msg.Attachments, true)
		}
		if ts := mobFormatShortTime(msg.CreatedAt); ts != "" {
			ui.Text(c, ts).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
		}
	})
}

func (m *MobileApp) renderMobileAssistantCard(c *ui.Context, p theme.Palette, snap *mobileSnap, row mobChatRow) {
	msg := row.msg
	agentKind := snap.Agent.Kind
	if agentKind == "" {
		agentKind = msg.AgentID
	}
	agentName := mobAgentLabel(snap.Agent, msg.AgentID)

	ui.Column(c).WidthPercent(100).AlignItems(ui.Start).Gap(6).Children(func() {
		if len(row.steps) > 0 {
			m.renderMobileTimelineStrip(c, p, row.timelineID, row.steps)
		}

		// Agent brand header + timestamp
		ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
			if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
				ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Radius(5).Shrink(0)
			} else {
				mobSVGIcon(c, "bot", 14, p.Orange)
			}
			ui.Text(c, agentName).FontSize(12).FontWeight(680).TextColor(p.Ink).SingleLine()
			if msg.Model != "" {
				ui.Box(c).Padding(1, 6).Radius(5).Background(p.WellBg).Shrink(0).Children(func() {
					ui.Text(c, mobShortModelName(msg.Model)).Font("monospace").FontSize(10).TextColor(p.Muted).SingleLine()
				})
			}
			ui.Spacer(c)
			if ts := mobFormatShortTime(msg.CreatedAt); ts != "" {
				ui.Text(c, ts).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
			}
		})

		// Full-width markdown card
		body := strings.TrimSpace(msg.EffectiveText())
		if body != "" {
			ui.Column(c).
				WidthPercent(100).
				Padding(9, 12).
				Radius(13).
				Background(p.CardBg).
				Border(1, p.Border).
				Children(func() {
					markdown.View(c, body, &m.mdOpts)
				})
		}

		if strings.TrimSpace(msg.Error) != "" {
			ui.Row(c).
				WidthPercent(100).
				Padding(9, 11).
				Gap(8).
				AlignItems(ui.Center).
				Radius(10).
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
			ic := "file"
			if a.IsImage() {
				ic = "image"
			}
			ui.Row(c).
				Key("mob-att-"+a.ID+a.Name).
				Padding(5, 9).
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

	dockBg := p.SidebarBg
	if p.Dark {
		dockBg = ui.Hex("#181A1F")
	}

	ui.Column(c).
		Key("mob-composer-dock").
		WidthPercent(100).
		Background(dockBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		Padding(7, 10, 8, 10).
		Gap(7).
		Shrink(0).
		Children(func() {
			// Row 1: Quick telemetry bar (Model pill + Context usage pill + Voice Hold toggle)
			ui.Row(c).WidthPercent(100).Gap(5).AlignItems(ui.Center).Children(func() {
				modelLabel := state.FormatModelTriggerLabel(
					snap.Composer.ModelGroups,
					snap.Composer.SelectedProvider,
					snap.Composer.SelectedModel,
					snap.Composer.SelectedEffort,
				)
				modelBtn := ui.Row(c).
					Key("mob-model-pill").
					Height(28).
					Padding(0, 8).
					Gap(4).
					AlignItems(ui.Center).
					Radius(99).
					Background(p.CardBg).
					Border(1, p.Border).
					Cursor(ui.CursorPointer).
					Shrink(1).
					MinWidth(0).
					Label("选择模型")
				if modelBtn.Hovered() || modelBtn.Pressed() {
					modelBtn.Background(p.CardHover)
				}
				modelBtn.Children(func() {
					mobSVGIcon(c, "sparkles", 12, p.Orange)
					ui.Text(c, modelLabel).
						FontSize(11).
						FontWeight(650).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)
					mobSVGIcon(c, "chevron-down", 10.5, p.Subtle)
				})
				if modelBtn.Clicked() {
					m.modelSheetOpen = true
					m.attachSheetOpen = false
					m.triggerHaptic()
					m.Invalidate()
				}

				// Context usage pill (e.g. "140k / 1049k")
				usageText, usageCol := mobFormatContextUsage(p, snap.Usage)
				ui.Row(c).
					Key("mob-usage-pill").
					Height(28).
					Padding(0, 7).
					Gap(4).
					AlignItems(ui.Center).
					Radius(99).
					Background(p.WellBg).
					Shrink(0).
					Children(func() {
						mobSVGIcon(c, "brain", 11.5, p.Blue)
						ui.Text(c, usageText).
							Font("monospace").
							FontSize(10).
							FontWeight(600).
							TextColor(usageCol).
							SingleLine()
					})

				ui.Spacer(c)

				// Voice Hold toggle ("按住说话" / "键盘")
				voiceLabel := "按住说话"
				voiceIcon := "mic"
				voiceBg := p.CardBg
				voiceBorder := p.Border
				voiceFg := p.Ink
				if m.voiceHolding {
					voiceLabel = "键盘"
					voiceIcon = "edit"
					voiceBg = p.OrangeSoft
					voiceBorder = p.Orange
					voiceFg = p.Orange
				}
				voiceToggle := ui.Row(c).
					Key("mob-voice-toggle").
					Height(28).
					Padding(0, 8).
					Gap(4).
					AlignItems(ui.Center).
					Radius(99).
					Background(voiceBg).
					Border(1, voiceBorder).
					Cursor(ui.CursorPointer).
					Shrink(0).
					Label("语音输入模式")
				voiceToggle.Children(func() {
					if m.voiceHolding {
						mobSkeuoIcon(c, "keyboard", voiceIcon, 13, voiceFg)
					} else {
						mobSVGIcon(c, voiceIcon, 12, p.Orange)
					}
					ui.Text(c, voiceLabel).FontSize(11).FontWeight(620).TextColor(voiceFg).SingleLine()
				})
				if voiceToggle.Clicked() {
					m.voiceHolding = !m.voiceHolding
					m.voiceStatus = ""
					m.triggerHaptic()
					m.Invalidate()
				}
			})

			// Row 2: "+" attach + Input / Voice Hold bar + Send/Stop button
			isRunning := snap.Session.Status == "running"
			hasInput := strings.TrimSpace(m.composerInput) != ""

			ui.Row(c).WidthPercent(100).Gap(8).AlignItems(ui.Center).Children(func() {
				// "+" Attach / Slash Sheet button
				attachBtn := ui.Box(c).
					Key("mob-attach-btn").
					Size(38, 38).
					Radius(19).
					Background(p.CardBg).
					Border(1, p.BorderStrong).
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
					m.attachSheetOpen = true
					m.modelSheetOpen = false
					m.triggerHaptic()
					m.Invalidate()
				}

				if m.voiceHolding {
					m.renderMobileVoiceHoldBar(c, p)
				} else {
					lines := strings.Count(m.composerInput, "\n") + 1
					if rLen := len([]rune(m.composerInput)); rLen > 24 {
						est := (rLen + 23) / 24
						if est > lines {
							lines = est
						}
					}
					if lines > 4 {
						lines = 4
					}
					taH := float32(22 + (lines-1)*20)
					inputBox := ui.Row(c).
						Key("mob-composer-input-well").
						Grow(1).
						MinWidth(0).
						MinHeight(38).
						Radius(19).
						Background(p.CardBg).
						Border(1, p.BorderStrong).
						Padding(7, 13).
						AlignItems(ui.Center)
					inputBox.Children(func() {
						ta := ui.TextAreaBase(c.Key("mob-composer-textarea"), &m.composerInput).
							Bind(&m.composerHandle).
							WidthPercent(100).
							Height(taH).
							FontSize(14).
							LineHeight(1.40).
							TextColor(p.Ink).
							Placeholder("随心输入…").
							PlaceholderColor(p.Subtle).
							FocusRing(false).
							Label("消息输入框")
						ta.OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter && k.Mods == 0 {
								cur := strings.TrimSpace(k.Text())
								if cur != "" {
									m.composerInput = cur
									m.sendComposerMessage(snap)
									k.SetText("")
								}
								return true
							}
							return false
						})
					})
				}

				// 38x38 Send (#2563EB) or Stop (#EA580C) button
				if isRunning {
					stopBtn := ui.Box(c).
						Key("mob-stop-btn").
						Size(38, 38).
						Radius(19).
						Background(ui.Hex("#EA580C")).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("停止生成")
					stopBtn.Children(func() {
						mobSVGIcon(c, "stop", 16, ui.Hex("#FFFFFF"))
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
						Size(38, 38).
						Radius(19).
						Background(sendBg).
						Center().
						Cursor(ui.CursorPointer).
						Shrink(0).
						Label("发送消息")
					sendBtn.Children(func() {
						mobSVGIcon(c, "send", 16, sendIconCol)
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
	if text == "" {
		return
	}
	m.composerInput = ""
	m.lastSyncedStoreInput = ""
	if snap != nil {
		snap.Composer.Input = ""
	}
	m.triggerHaptic()

	agentID := snap.Session.AgentID
	sessionID := snap.Session.ID
	if agentID == "" {
		agentID = snap.Agent.ID
	}
	if m.store != nil {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		localMsg := api.Message{
			ID:        fmt.Sprintf("mob-local-%d", time.Now().UnixNano()),
			SessionID: sessionID,
			AgentID:   agentID,
			Role:      "user",
			Kind:      "message",
			Text:      text,
			CreatedAt: nowStr,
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
		})
	}
	m.chatListState.ScrollToEnd()
	m.Invalidate()

	if m.client == nil || sessionID == "" || agentID == "" {
		return
	}
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd, err := m.client.SendMessage(ctx, api.SendMessageRequest{
			SessionID: sessionID,
			AgentID:   agentID,
			Text:      text,
			Provider:  provider,
			Model:     model,
			Effort:    effort,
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
	}()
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
				m.renderAttachSheetBody(c, p)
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

func (m *MobileApp) renderAttachSheetBody(c *ui.Context, p theme.Palette) {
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

	// Native Camera / Photo Library placeholder hooks
	ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
		mediaTile := func(key, icon, title, subtitle, toastMsg string) {
			tile := ui.Column(c).
				Key("mob-media-"+key).
				Grow(1).
				MinHeight(64).
				Padding(11, 12).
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
				ui.Text(c, title).FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
				ui.Text(c, subtitle).FontSize(10.5).TextColor(p.Muted).SingleLine()
			})
			if tile.Clicked() {
				m.attachSheetOpen = false
				m.triggerHaptic()
				m.pushToast(toastMsg, state.ToastInfo)
				m.Invalidate()
			}
		}
		mediaTile("camera", "camera", "拍照", "拍摄现场与白板", "已准备调用系统相机采集图片")
		mediaTile("album", "image", "相册", "选取截图与图片", "已准备打开系统相册选取图片")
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
