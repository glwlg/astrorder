package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderProcessTimeline draws a collapsible 1:1 WebView activity pack summary bar
// ("> 💡 思考 · 🔍 搜索 · 📖 读取 (共 N 项 · 用时 X 分 Y 秒) 有失败项") with:
// - Soft neutral bordered card (no harsh red box on failure — red "有失败项" text instead)
// - Categorized distinct step icons & Chinese labels (up to 3 categories)
// - Vertical rail + crisp SVG status icons (checkmark / LiveSpinner / error — zero tofu)
// - Live expanding preview of current running tool/command
// - Bounded scroll container (<= 340px) when > 10 steps
// - Expandable per-step detail cards
func (v *View) renderProcessTimeline(c *ui.Context, p theme.Palette, timelineID string, steps []state.ProcessStep) {
	if len(steps) == 0 {
		return
	}
	var runningStep *state.ProcessStep
	hasFailed := false
	hasWaiting := false
	toolTotal := 0
	toolDone := 0
	for i := range steps {
		if strings.ToLower(strings.TrimSpace(steps[i].Kind)) != "thinking" {
			toolTotal++
			if steps[i].Status == "completed" || steps[i].Status == "failed" || steps[i].Status == "error" {
				toolDone++
			}
		}
		switch steps[i].Status {
		case "running":
			runningStep = &steps[i]
		case "failed", "error":
			hasFailed = true
		case "waiting_approval":
			hasWaiting = true
		}
	}
	isRunning := runningStep != nil
	expanded := v.expandedTimelines[timelineID]
	singleStep := len(steps) == 1 && !isRunning

	elapsedSec := computeStepsElapsedSeconds(steps)
	durationText := formatElapsedDuration(elapsedSec)
	cats := distinctStepCategories(steps)

	countText := fmt.Sprintf("(共 %d 项)", len(steps))
	if durationText != "" {
		countText = fmt.Sprintf("(共 %d 项 · 用时 %s)", len(steps), durationText)
	}

	catLabels := make([]string, 0, len(cats))
	for _, cat := range cats {
		catLabels = append(catLabels, cat.label)
	}
	summaryLabel := strings.Join(catLabels, " · ") + " " + countText
	if singleStep {
		summaryLabel = steps[0].Title
		if durationText != "" {
			summaryLabel += " · " + durationText
		}
	}
	if hasFailed {
		if singleStep {
			summaryLabel += " 失败"
		} else {
			summaryLabel += " 有失败项"
		}
	}

	cardBg := ui.Hex("#F9F9F7")
	if p.Dark {
		cardBg = p.CardBg
	}
	cardBorder := p.Border
	if isRunning {
		cardBorder = p.Blue
	} else if hasWaiting {
		cardBorder = p.Amber
	}

	ui.Column(c).
		WidthPercent(100).
		Radius(11).
		Background(cardBg).
		Border(1, cardBorder).
		Clip().
		Children(func() {
			// Clickable header bar matching WebView ActivityPackSection 1:1:
			// > 💡 思考 · 🔍 搜索 · 📖 读取  (共 36 项 · 用时 6 分 41 秒)  有失败项
			hdr := ui.Row(c).
				WidthPercent(100).
				Padding(8, 12).
				Gap(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(summaryLabel)
			if hdr.Hovered() {
				hdr.Background(p.CardHover)
			}
			hdr.Children(func() {
				// Leading chevron (matches Screenshot 2's left-side disclosure arrow!)
				if isRunning {
					theme.LiveSpinner(c, p, 14)
				} else {
					chev := "chevron-right"
					if expanded {
						chev = "chevron-down"
					}
					svgIcon(c, chev, 13.5, p.Muted)
				}

				if isRunning {
					runLabel := "正在执行…"
					if len(cats) == 1 && cats[0].key == "thinking" {
						runLabel = "正在思考…"
					}
					ui.Box(c).Padding(1, 7).Radius(99).Background(p.BlueSoft).Shrink(0).Children(func() {
						ui.Text(c, runLabel).FontSize(11.5).FontWeight(700).TextColor(p.Blue).SingleLine()
					})
					if toolTotal > 0 {
						ui.Text(c, fmt.Sprintf("%d / %d", toolDone, toolTotal)).
							Font("monospace").
							FontSize(11.5).
							TextColor(p.Muted).
							SingleLine().
							Shrink(0)
					}
				}

				if singleStep {
					cat := classifyTimelineStep(steps[0])
					svgIcon(c, cat.svgIcon, 13.5, p.Muted)
					ui.Text(c, steps[0].Title).
						FontSize(12.5).
						FontWeight(550).
						TextColor(p.Muted).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)
					if durationText != "" {
						ui.Text(c, "· "+durationText).FontSize(11.5).TextColor(p.Subtle).SingleLine().Shrink(0)
					}
				} else {
					// Distinct step category chips with icons: 💡 思考 · 🔍 搜索 · 📖 读取
					for idx, cat := range cats {
						if idx > 0 {
							ui.Text(c, "·").FontSize(12).TextColor(p.Subtle).SingleLine().Shrink(0)
						}
						ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
							svgIcon(c, cat.svgIcon, 13.5, p.Muted)
							ui.Text(c, cat.label).
								FontSize(12.5).
								FontWeight(550).
								TextColor(p.Muted).
								SingleLine()
						})
					}

					// "(共 N 项 · 用时 X 分 Y 秒)"
					ui.Text(c, countText).
						FontSize(12).
						TextColor(p.Subtle).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)
				}

				// Red "有失败项" / "失败" indicator (matching Screenshot 2!)
				if hasFailed {
					failLbl := "有失败项"
					if singleStep {
						failLbl = "失败"
					}
					ui.Text(c, failLbl).
						FontSize(12).
						FontWeight(600).
						TextColor(p.Red).
						SingleLine().
						Shrink(0)
				} else if hasWaiting {
					ui.Text(c, "等待确认").
						FontSize(12).
						FontWeight(600).
						TextColor(p.Amber).
						SingleLine().
						Shrink(0)
				}

				ui.Spacer(c)
			})
			if hdr.Clicked() {
				if expanded {
					v.expandedTimelines[timelineID] = false
					v.collapsedTimeline[timelineID] = true
				} else {
					v.expandedTimelines[timelineID] = true
					v.collapsedTimeline[timelineID] = false
				}
			}

			// Live expanding preview strip when running and collapsed.
			if isRunning && !expanded && runningStep != nil {
				previewText := strings.TrimSpace(runningStep.Command)
				if previewText == "" {
					previewText = firstLineSnippet(runningStep.Detail, 120)
				}
				ui.Row(c).
					WidthPercent(100).
					Padding(6, 12, 9, 34).
					Gap(8).
					AlignItems(ui.Center).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Background(p.CardActive).
					Children(func() {
						svgIcon(c, stepKindIcon(runningStep.Kind), 13, p.Blue)
						ui.Text(c, runningStep.Title).
							FontSize(12).
							FontWeight(600).
							TextColor(p.Ink).
							Shrink(0)
						if previewText != "" {
							ui.Text(c, previewText).
								Font("monospace").
								FontSize(11.5).
								TextColor(p.Muted).
								SingleLine().
								Ellipsis("…").
								Grow(1).
								MinWidth(0)
						}
					})
			}

			// Expanded timeline body with vertical rail & bounded scroll (>10 steps -> <= 340px).
			if expanded {
				bodyContent := func() {
					ui.Column(c).WidthPercent(100).Padding(8, 12, 10, 12).Gap(2).Children(func() {
						for i, step := range steps {
							v.renderTimelineStep(c, p, timelineID, step, i == len(steps)-1)
						}
					})
				}

				if len(steps) > 10 {
					ui.Scroll(c).
						WidthPercent(100).
						MaxHeight(340).
						BorderWidth(1, 0, 0, 0).
						BorderColor(p.Border).
						Children(bodyContent)
				} else {
					ui.Box(c).
						WidthPercent(100).
						BorderWidth(1, 0, 0, 0).
						BorderColor(p.Border).
						Children(bodyContent)
				}
			}
		})
}

func (v *View) renderTimelineStep(c *ui.Context, p theme.Palette, timelineID string, step state.ProcessStep, isLast bool) {
	stepKey := timelineID + "::" + step.ID
	stepOpen := v.expandedSteps[stepKey]
	hasDetail := strings.TrimSpace(step.Command) != "" || strings.TrimSpace(step.Detail) != ""

	ui.Row(c.Key(stepKey)).WidthPercent(100).Gap(8).AlignItems(ui.Stretch).Children(func() {
		// Vertical rail column with crisp status icon node
		ui.Column(c).Width(18).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Box(c).Height(5)
			switch step.Status {
			case "running":
				theme.LiveSpinner(c, p, 13)
			case "failed", "error":
				svgIcon(c, "x-circle", 13, p.Red)
			case "waiting_approval":
				svgIcon(c, "alert-triangle", 13, p.Amber)
			case "pending":
				svgIcon(c, "clock", 13, p.Subtle)
			default:
				svgIcon(c, "check-circle", 13, p.Emerald)
			}
			if !isLast {
				ui.Box(c).Width(1.5).Grow(1).MinHeight(12).MarginTop(3).Background(p.Border)
			}
		})

		// Step card / expandable details
		ui.Column(c).Grow(1).MinWidth(0).PaddingBottom(6).Gap(4).Children(func() {
			row := ui.Row(c).
				WidthPercent(100).
				Padding(3, 6).
				Gap(6).
				AlignItems(ui.Center).
				Radius(6)
			if hasDetail {
				row.Cursor(ui.CursorPointer)
				if row.Hovered() {
					row.Background(p.CardHover)
				}
			}
			row.Children(func() {
				cat := classifyTimelineStep(step)
				svgIcon(c, cat.svgIcon, 12.5, p.Muted)
				ui.Text(c, step.Title).
					FontSize(12.5).
					FontWeight(600).
					TextColor(p.Ink).
					Shrink(0)
				if step.Command != "" && !stepOpen && step.Command != step.Title {
					ui.Text(c, step.Command).
						Font("monospace").
						FontSize(11.5).
						TextColor(p.Muted).
						SingleLine().
						Ellipsis("…").
						Grow(1).
						MinWidth(0)
				} else if step.Detail != "" && !stepOpen && strings.ToLower(step.Kind) != "thinking" {
					ui.Text(c, firstLineSnippet(step.Detail, 90)).
						FontSize(12).
						TextColor(p.Muted).
						SingleLine().
						Ellipsis("…").
						Grow(1).
						MinWidth(0)
				} else {
					ui.Spacer(c)
				}
				// Right-side per-step status & duration (Transcript.tsx lines 549-554)
				switch step.Status {
				case "failed", "error":
					ui.Text(c, "失败").FontSize(11).FontWeight(600).TextColor(p.Red).SingleLine().Shrink(0)
				case "running":
					ui.Text(c, "执行中").FontSize(11).FontWeight(600).TextColor(p.Blue).SingleLine().Shrink(0)
				case "completed":
					if strings.ToLower(step.Kind) != "thinking" {
						ui.Text(c, "已完成").FontSize(11).TextColor(p.Subtle).SingleLine().Shrink(0)
					}
				}
				if stepDur := formatStepDuration(step); stepDur != "" {
					ui.Text(c, "· "+stepDur).FontSize(11).TextColor(p.Subtle).SingleLine().Shrink(0)
				}
				if hasDetail {
					ch := "chevron-right"
					if stepOpen {
						ch = "chevron-down"
					}
					svgIcon(c, ch, 12, p.Subtle)
				}
			})
			if hasDetail && row.Clicked() {
				v.expandedSteps[stepKey] = !stepOpen
			}

			if stepOpen && hasDetail {
				fullOut := strings.TrimSpace(step.Detail)
				outExpanded := v.expandedStepOutputs[stepKey]
				displayOut, totalLines, truncated := truncateToolOutput(fullOut, outExpanded)

				ui.Column(c).
					WidthPercent(100).
					Padding(8, 10).
					Gap(6).
					Radius(7).
					Background(p.CodeBg).
					Border(1, p.CodeBorder).
					Children(func() {
						if strings.TrimSpace(step.Command) != "" {
							ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Start).Children(func() {
								ui.Text(c, "$ "+strings.TrimSpace(step.Command)).
									Font("monospace").
									FontSize(11.5).
									TextColor(p.Ink).
									Selectable().
									Wrap().
									Grow(1).
									MinWidth(0)
								cpBtn := ui.Box(c).Size(20, 20).Center().Radius(5).Cursor(ui.CursorPointer).Tooltip("复制命令与输出").Label("复制输出").Shrink(0)
								if cpBtn.Hovered() {
									cpBtn.Background(p.CardHover)
								}
								cpBtn.Children(func() {
									svgIcon(c, "copy", 11.5, p.Subtle)
								})
								if cpBtn.Clicked() {
									content := "$ " + strings.TrimSpace(step.Command)
									if fullOut != "" {
										content += "\n" + fullOut
									}
									mygo.Clipboard.WriteText(content)
									v.store.PushToast("已复制工具输出", state.ToastSuccess, 2*time.Second)
								}
							})
						}
						if displayOut != "" {
							ui.Text(c, displayOut).
								Font("monospace").
								FontSize(11.5).
								LineHeight(1.45).
								TextColor(p.Muted).
								Selectable().
								Wrap()
						}
						if truncated || outExpanded {
							toggleOut := ui.Row(c).Padding(2, 6).Gap(4).AlignItems(ui.Center).Radius(5).Cursor(ui.CursorPointer)
							if toggleOut.Hovered() {
								toggleOut.Background(p.CardHover)
							}
							toggleOut.Children(func() {
								lbl := fmt.Sprintf("展开全部输出 (共 %d 行)", totalLines)
								if outExpanded {
									lbl = "收起输出"
								}
								ui.Text(c, lbl).FontSize(11).FontWeight(600).TextColor(p.Blue).SingleLine()
							})
							if toggleOut.Clicked() {
								v.expandedStepOutputs[stepKey] = !outExpanded
							}
						}
					})
			}
		})
	})
}

// renderApprovalCard draws an inline Braun ET66 approval card wired to client.Approve/Reject.
func (v *View) renderApprovalCard(c *ui.Context, p theme.Palette, snap viewSnapshot, ap api.Approval) {
	ui.Row(c.Key("approval-"+ap.ID)).
		WidthPercent(100).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Amber).
		Clip().
		Children(func() {
			// Left Braun amber accent rail
			ui.Box(c).Width(4).AlignSelf(ui.Stretch).Background(p.Amber).Shrink(0)

			ui.Column(c).Grow(1).MinWidth(0).Padding(11, 14).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
					svgIcon(c, "alert-triangle", 15, p.Amber)
					ui.Box(c).Padding(1, 6).Radius(5).Background(p.AmberSoft).Children(func() {
						ui.Text(c, "需要批准").FontSize(11).FontWeight(700).TextColor(p.Amber).SingleLine()
					})
					title := strings.TrimSpace(ap.Title)
					if title == "" {
						title = "工具执行确认"
					}
					ui.Text(c, title).FontSize(13.5).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).Wrap()
				})

				if strings.TrimSpace(ap.Detail) != "" {
					ui.Box(c).
						WidthPercent(100).
						Padding(8, 10).
						Radius(7).
						Background(p.CodeBg).
						Border(1, p.CodeBorder).
						Children(func() {
							ui.Text(c, strings.TrimSpace(ap.Detail)).
								Font("monospace").
								FontSize(12).
								LineHeight(1.45).
								TextColor(p.Ink).
								Selectable().
								Wrap()
						})
				} else if ap.Data != nil {
					if rawQs, ok := ap.Data["questions"].([]any); ok && len(rawQs) > 0 {
						ui.Column(c).WidthPercent(100).Gap(4).Padding(6, 10).Radius(7).Background(p.CodeBg).Border(1, p.CodeBorder).Children(func() {
							for _, rq := range rawQs {
								if qm, ok := rq.(map[string]any); ok {
									qText, _ := qm["question"].(string)
									if qText == "" {
										qText, _ = qm["header"].(string)
									}
									if strings.TrimSpace(qText) != "" {
										ui.Text(c, "• "+strings.TrimSpace(qText)).FontSize(12).LineHeight(1.45).TextColor(p.Ink).Wrap()
									}
								}
							}
						})
					}
				}

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					approveBtn := ui.Row(c).
						Height(30).
						Padding(0, 12).
						Gap(5).
						AlignItems(ui.Center).
						Radius(8).
						Background(p.Emerald).
						Cursor(ui.CursorPointer)
					approveBtn.Children(func() {
						svgIcon(c, "check", 14, p.SubmitInk)
						ui.Text(c, "批准").FontSize(12.5).FontWeight(650).TextColor(p.SubmitInk).SingleLine()
					})
					if approveBtn.Clicked() {
						v.handleApprovalDecision(snap, ap, true)
					}

					rejectBtn := ui.Row(c).
						Height(30).
						Padding(0, 12).
						Gap(5).
						AlignItems(ui.Center).
						Radius(8).
						Background(p.CardBg).
						Border(1, p.Red).
						Cursor(ui.CursorPointer)
					if rejectBtn.Hovered() {
						rejectBtn.Background(p.RedSoft)
					}
					rejectBtn.Children(func() {
						svgIcon(c, "x", 14, p.Red)
						ui.Text(c, "拒绝").FontSize(12.5).FontWeight(650).TextColor(p.Red).SingleLine()
					})
					if rejectBtn.Clicked() {
						v.handleApprovalDecision(snap, ap, false)
					}
				})
			})
		})
}

func (v *View) handleApprovalDecision(snap viewSnapshot, ap api.Approval, approve bool) {
	nextState := "rejected"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		toastMsg = "已批准执行"
	}
	v.store.Update(func(st *state.State) {
		if cur, ok := st.Approvals[ap.ID]; ok {
			cur.State = nextState
			st.Approvals[ap.ID] = cur
		}
	})
	v.store.PushToast(toastMsg, state.ToastSuccess, 2500*time.Millisecond)
	v.invalidate()

	if v.client == nil {
		return
	}
	sid := ap.SessionID
	if sid == "" {
		sid = snap.Session.ID
	}
	aid := ap.AgentID
	if aid == "" {
		aid = snap.Session.AgentID
	}
	target := ap.TargetID
	if target == "" {
		target = ap.ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var err error
		if approve {
			_, err = v.client.Approve(ctx, sid, aid, target)
		} else {
			_, err = v.client.Reject(ctx, sid, aid, target)
		}
		if err != nil {
			v.store.PushToast("审批提交失败："+err.Error(), state.ToastError, 3*time.Second)
			v.invalidate()
		}
	}()
}

type stepCategory struct {
	key     string
	svgIcon string
	label   string
}

func classifyTimelineStep(st state.ProcessStep) stepCategory {
	kind := strings.ToLower(strings.TrimSpace(st.Kind))
	if kind == "thinking" || kind == "reasoning" {
		return stepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"}
	}
	name := strings.ToLower(strings.TrimSpace(st.ToolName))
	title := strings.ToLower(strings.TrimSpace(st.Title))
	combined := name + " " + title

	switch {
	case strings.Contains(combined, "grep") || strings.Contains(combined, "search") ||
		strings.Contains(combined, "find") || strings.Contains(combined, "glob") ||
		strings.Contains(combined, "rg ") || strings.Contains(combined, "搜索"):
		return stepCategory{key: "search", svgIcon: "search", label: "搜索"}
	case strings.Contains(combined, "read") || strings.Contains(combined, "view_file") ||
		strings.Contains(combined, "list_dir") || strings.Contains(combined, "inspect") ||
		strings.Contains(combined, "读取") || strings.Contains(combined, "查看"):
		return stepCategory{key: "read", svgIcon: "book", label: "读取"}
	case strings.Contains(combined, "edit") || strings.Contains(combined, "write") ||
		strings.Contains(combined, "replace") || strings.Contains(combined, "patch") ||
		strings.Contains(combined, "修改") || strings.Contains(combined, "编辑"):
		return stepCategory{key: "edit", svgIcon: "edit", label: "修改"}
	case strings.Contains(combined, "image") || strings.Contains(combined, "screenshot") ||
		strings.Contains(combined, "图片"):
		return stepCategory{key: "image", svgIcon: "image", label: "图片"}
	case st.Command != "" || strings.Contains(combined, "command") || strings.Contains(combined, "shell") ||
		strings.Contains(combined, "bash") || strings.Contains(combined, "exec") ||
		strings.Contains(combined, "terminal") || strings.Contains(combined, "运行"):
		return stepCategory{key: "terminal", svgIcon: "terminal", label: "运行"}
	case strings.Contains(combined, "swarm") || strings.Contains(combined, "board") ||
		strings.Contains(combined, "subagent") || strings.Contains(combined, "mcp:"):
		return stepCategory{key: "mcp", svgIcon: "lightning", label: "协同"}
	default:
		return stepCategory{key: "tool", svgIcon: "wrench", label: "工具"}
	}
}

func distinctStepCategories(steps []state.ProcessStep) []stepCategory {
	seen := make(map[string]bool, 4)
	out := make([]stepCategory, 0, 3)
	for _, st := range steps {
		cat := classifyTimelineStep(st)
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
		out = append(out, stepCategory{key: "thinking", svgIcon: "lightbulb", label: "思考"})
	}
	return out
}

// formatElapsedDuration formats duration >= 60s as "X 分 Y 秒" (matching WebView PackSummary)
// and < 60s as "Y 秒". Returns empty string when sec <= 0.
func formatElapsedDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec >= 60 {
		return fmt.Sprintf("%d 分 %d 秒", sec/60, sec%60)
	}
	return fmt.Sprintf("%d 秒", sec)
}

func stepKindIcon(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thinking":
		return "lightbulb"
	case "subagent":
		return "orbit"
	case "todo":
		return "tasks"
	case "background":
		return "layers"
	default:
		return "terminal"
	}
}

func firstLineSnippet(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexAny(s, "\r\n"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

func computeStepsElapsedSeconds(steps []state.ProcessStep) int {
	var earliest, latest time.Time
	running := false
	for _, st := range steps {
		if st.Status == "running" {
			running = true
		}
		if t, ok := parseISO(st.StartedAt); ok {
			if earliest.IsZero() || t.Before(earliest) {
				earliest = t
			}
			if latest.IsZero() || t.After(latest) {
				latest = t
			}
		}
		if t, ok := parseISO(st.CompletedAt); ok {
			if latest.IsZero() || t.After(latest) {
				latest = t
			}
		}
	}
	if earliest.IsZero() {
		return 0
	}
	if running {
		latest = time.Now()
	}
	sec := int(latest.Sub(earliest).Seconds())
	if sec < 0 {
		return 0
	}
	return sec
}

func parseISO(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func formatStepDuration(step state.ProcessStep) string {
	if step.CompletedAt == "" || step.StartedAt == "" {
		return ""
	}
	t0, ok0 := parseISO(step.StartedAt)
	t1, ok1 := parseISO(step.CompletedAt)
	if !ok0 || !ok1 || t1.Before(t0) {
		return ""
	}
	sec := int(t1.Sub(t0).Seconds() + 0.5)
	if sec < 1 {
		return "不到 1 秒"
	}
	return formatElapsedDuration(sec)
}

func truncateToolOutput(out string, expanded bool) (display string, totalLines int, truncated bool) {
	if out == "" {
		return "", 0, false
	}
	lines := strings.Split(out, "\n")
	totalLines = len(lines)
	if expanded {
		return out, totalLines, false
	}
	runes := []rune(out)
	if totalLines <= 24 && len(runes) <= 1200 {
		return out, totalLines, false
	}
	if totalLines > 24 {
		clipped := strings.Join(lines[:24], "\n")
		if r := []rune(clipped); len(r) > 1200 {
			clipped = string(r[:1200])
		}
		return clipped + "\n…", totalLines, true
	}
	return string(runes[:1200]) + "…", totalLines, true
}
