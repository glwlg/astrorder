package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type cachedTimelineStepMeta struct {
	stepKey    string
	cat        stepCategory
	snippet    string
	durText    string
	hasDetail  bool
	isThinking bool
}

type cachedTimelineMeta struct {
	stepCount       int
	firstID         string
	lastID          string
	lastStatus      string
	lastCompletedAt string
	isRunning       bool
	hasFailed       bool
	hasWaiting      bool
	singleStep      bool
	singleStepCat   stepCategory
	toolTotal       int
	toolDone        int
	durationText    string
	countText       string
	summaryLabel    string
	cats            []stepCategory
	stepMetas       []cachedTimelineStepMeta
}

func (m *cachedTimelineMeta) matches(steps []state.ProcessStep) bool {
	if m == nil || m.isRunning || m.stepCount != len(steps) || len(steps) == 0 {
		return false
	}
	last := steps[len(steps)-1]
	return m.firstID == steps[0].ID &&
		m.lastID == last.ID &&
		m.lastStatus == last.Status &&
		m.lastCompletedAt == last.CompletedAt
}

func (v *View) resolveTimelineMeta(timelineID string, steps []state.ProcessStep, slot **cachedTimelineMeta) (*cachedTimelineMeta, *state.ProcessStep) {
	if slot != nil && (*slot) != nil && !(*slot).isRunning && (*slot).stepCount == len(steps) {
		return *slot, nil
	}
	if v.timelineCache != nil && timelineID != "" {
		if cached, ok := v.timelineCache[timelineID]; ok && cached.matches(steps) {
			if slot != nil {
				*slot = cached
			}
			return cached, nil
		}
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
	singleStep := len(steps) == 1 && !isRunning
	var singleStepCat stepCategory
	if singleStep {
		singleStepCat = classifyTimelineStep(steps[0])
	}

	elapsedSec := computeStepsElapsedSeconds(steps)
	durationText := formatElapsedDuration(elapsedSec)
	cats := distinctStepCategories(steps)

	countText := fmt.Sprintf("(共 %d 项)", len(steps))
	if durationText != "" {
		countText = fmt.Sprintf("(共 %d 项 · 用时 %s)", len(steps), durationText)
	}

	var summaryLabel string
	if singleStep {
		summaryLabel = steps[0].Title
		if durationText != "" {
			summaryLabel += " · " + durationText
		}
	} else {
		var sb strings.Builder
		for i, cat := range cats {
			if i > 0 {
				sb.WriteString(" · ")
			}
			sb.WriteString(cat.label)
		}
		sb.WriteByte(' ')
		sb.WriteString(countText)
		summaryLabel = sb.String()
	}
	if hasFailed {
		if singleStep {
			summaryLabel += " 失败"
		} else {
			summaryLabel += " 有失败项"
		}
	}

	last := steps[len(steps)-1]
	meta := &cachedTimelineMeta{
		stepCount:       len(steps),
		firstID:         steps[0].ID,
		lastID:          last.ID,
		lastStatus:      last.Status,
		lastCompletedAt: last.CompletedAt,
		isRunning:       isRunning,
		hasFailed:       hasFailed,
		hasWaiting:      hasWaiting,
		singleStep:      singleStep,
		singleStepCat:   singleStepCat,
		toolTotal:       toolTotal,
		toolDone:        toolDone,
		durationText:    durationText,
		countText:       countText,
		summaryLabel:    summaryLabel,
		cats:            cats,
	}
	if !isRunning {
		if timelineID != "" {
			if v.timelineCache == nil {
				v.timelineCache = make(map[string]*cachedTimelineMeta)
			} else if len(v.timelineCache) >= 512 {
				clear(v.timelineCache)
			}
			v.timelineCache[timelineID] = meta
		}
		if slot != nil {
			*slot = meta
		}
	}
	return meta, runningStep
}

func ensureTimelineStepMetas(meta *cachedTimelineMeta, timelineID string, steps []state.ProcessStep, workspace string) []cachedTimelineStepMeta {
	if !meta.isRunning && len(meta.stepMetas) == len(steps) {
		return meta.stepMetas
	}
	out := make([]cachedTimelineStepMeta, len(steps))
	for i := range steps {
		st := steps[i]
		isThinking := strings.EqualFold(strings.TrimSpace(st.Kind), "thinking")
		var snippet string
		if !isThinking {
			snippet = summarizeTimelineStepSnippet(st, workspace)
		}
		out[i] = cachedTimelineStepMeta{
			stepKey:    timelineID + "::" + st.ID,
			cat:        classifyTimelineStep(st),
			snippet:    snippet,
			durText:    formatStepDuration(st),
			hasDetail:  strings.TrimSpace(st.Command) != "" || strings.TrimSpace(st.Detail) != "" || strings.TrimSpace(st.ImagePath) != "" || len(st.ToolPayload) > 0,
			isThinking: isThinking,
		}
	}
	if !meta.isRunning {
		meta.stepMetas = out
	}
	return out
}

// renderProcessTimeline draws a collapsible 1:1 WebView activity pack summary bar
// ("> 💡 思考 · 🔍 搜索 · 📖 读取 (共 N 项 · 用时 X 分 Y 秒) 有失败项") with:
// - Soft neutral bordered card (no harsh red box on failure — red "有失败项" text instead)
// - Categorized distinct step icons & Chinese labels (up to 3 categories)
// - Vertical rail + crisp SVG status icons (checkmark / LiveSpinner / error — zero tofu)
// - Live expanding preview of current running tool/command
// - Bounded scroll container (<= 340px) when > 10 steps
// - Expandable per-step detail cards
func (v *View) renderProcessTimeline(p theme.Palette, snap *viewSnapshot, timelineID string, steps []state.ProcessStep, slot **cachedTimelineMeta) {
	if len(steps) == 0 {
		return
	}
	meta, runningStep := v.resolveTimelineMeta(timelineID, steps, slot)
	isRunning := meta.isRunning
	hasFailed := meta.hasFailed
	hasWaiting := meta.hasWaiting
	toolTotal := meta.toolTotal
	toolDone := meta.toolDone
	expanded := v.expandedTimelines[timelineID]
	singleStep := meta.singleStep
	durationText := meta.durationText
	cats := meta.cats
	countText := meta.countText
	summaryLabel := meta.summaryLabel

	cardBg := style.Hex("#F9F9F7")
	if p.Dark {
		cardBg = p.CardBg
	}
	cardBorder := p.Border
	if isRunning {
		cardBorder = p.Blue
	} else if hasWaiting {
		cardBorder = p.Amber
	}

	ui.Column().
		Style(style.Width(style.Percent(100)), style.Radius(11), style.Background(cardBg), style.BorderWidth(1), style.BorderColor(cardBorder), style.Overflow(style.Clip)).
		Children(func() {
			// Clickable header bar matching WebView ActivityPackSection 1:1:
			// > 💡 思考 · 🔍 搜索 · 📖 读取  (共 36 项 · 用时 6 分 41 秒)  有失败项
			hdr := ui.Row().
				Style(
					style.Width(style.Percent(100)),
					style.Padding(8, 12),
					style.Gap(7),
					style.Align(style.Center),
					style.Hover(style.Background(p.CardHover)),
					style.Cursor(style.CursorPointer),
				).
				Label(summaryLabel)
			hdr.Children(func() {
				// Leading chevron (matches Screenshot 2's left-side disclosure arrow!)
				if isRunning {
					theme.LiveSpinner(p, 14)
				} else {
					chev := "chevron-right"
					if expanded {
						chev = "chevron-down"
					}
					svgIcon(chev, 13.5, p.Muted)
				}

				if isRunning {
					runLabel := "正在执行…"
					if len(cats) == 1 && cats[0].key == "thinking" {
						runLabel = "正在思考…"
					}
					ui.Box().Style(style.Padding(1, 7), style.Radius(99), style.Background(p.BlueSoft), style.NoShrink(true)).Children(func() {
						ui.Text(runLabel).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Blue), style.SingleLine(true))
					})
					if toolTotal > 0 {
						ui.Textf("%d / %d", toolDone, toolTotal).
							Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.NoShrink(true))
					}
				}

				if singleStep {
					cat := meta.singleStepCat
					svgIcon(cat.svgIcon, 13.5, p.Muted)
					ui.Text(steps[0].Title).
						Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					if durationText != "" {
						ui.Text("· "+durationText).Style(style.FontSize(11.5), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
					}
				} else {
					// Distinct step category chips with icons: 💡 思考 · 🔍 搜索 · 📖 读取
					for idx, cat := range cats {
						if idx > 0 {
							ui.Text("·").Style(style.FontSize(12), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
						}
						ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							svgIcon(cat.svgIcon, 13.5, p.Muted)
							ui.Text(cat.label).
								Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true))
						})
					}

					// "(共 N 项 · 用时 X 分 Y 秒)"
					ui.Text(countText).
						Style(style.FontSize(12), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
				}

				// Red "有失败项" / "失败" indicator (matching Screenshot 2!)
				if hasFailed {
					failLbl := "有失败项"
					if singleStep {
						failLbl = "失败"
					}
					ui.Text(failLbl).
						Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true), style.NoShrink(true))
				} else if hasWaiting {
					ui.Text("等待确认").
						Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Amber), style.SingleLine(true), style.NoShrink(true))
				}

				ui.Spacer()
			})
			hdr.OnClick(func() {
				if expanded {
					v.expandedTimelines[timelineID] = false
					v.collapsedTimeline[timelineID] = true
				} else {
					v.expandedTimelines[timelineID] = true
					v.collapsedTimeline[timelineID] = false
				}
				v.streamRev.Bump()
			})

			// Live expanding preview strip when running and collapsed.
			var ws string
			if snap != nil {
				ws = snap.Session.Workspace
			}
			if isRunning && !expanded && runningStep != nil {
				previewText := strings.TrimSpace(runningStep.Command)
				if previewText == "" {
					previewText = summarizeTimelineStepSnippet(*runningStep, ws)
				}
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(6, 12, 9, 34), style.Gap(8), style.Align(style.Center), style.BorderColor(p.Border), style.Background(p.CardActive), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						svgIcon(stepKindIcon(runningStep.Kind), 13, p.Blue)
						ui.Text(runningStep.Title).
							Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.NoShrink(true))
						if previewText != "" {
							ui.Text(previewText).
								Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
						}
					})
			}

			// Expanded timeline body with vertical rail & bounded scroll (>10 steps -> <= 340px).
			if expanded {
				stepMetas := ensureTimelineStepMetas(meta, timelineID, steps, ws)
				bodyContent := func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8, 12, 10, 12), style.Gap(2)).Children(func() {
						for i, step := range steps {
							v.renderTimelineStep(p, snap, step, &stepMetas[i], i == len(steps)-1)
						}
					})
				}

				if len(steps) > 10 {
					ui.ScrollView().
						Style(style.Width(style.Percent(100)), style.MaxHeight(340), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
						Children(bodyContent)
				} else {
					ui.Box().
						Style(style.Width(style.Percent(100)), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
						Children(bodyContent)
				}
			}
		})
}

func (v *View) renderTimelineStep(p theme.Palette, snap *viewSnapshot, step state.ProcessStep, sm *cachedTimelineStepMeta, isLast bool) {
	stepKey := sm.stepKey
	stepOpen := v.expandedSteps[stepKey]
	hasDetail := sm.hasDetail

	ui.Row().Key(stepKey).Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Stretch)).Children(func() {
		// Vertical rail column with crisp status icon node
		ui.Column().Style(style.Width(18), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Box().Style(style.Height(5))
			switch step.Status {
			case "running":
				theme.LiveSpinner(p, 13)
			case "failed", "error":
				svgIcon("x-circle", 13, p.Red)
			case "waiting_approval":
				svgIcon("alert-triangle", 13, p.Amber)
			case "pending":
				svgIcon("clock", 13, p.Subtle)
			default:
				svgIcon("check-circle", 13, p.Emerald)
			}
			if !isLast {
				ui.Box().Style(style.Width(1.5), style.Grow(1), style.MinHeight(12), style.Margin(3, 0, 0, 0), style.Background(p.Border))
			}
		})

		// Step card / expandable details
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 0, 6, 0), style.Gap(4)).Children(func() {
			rowAttrs := []style.Attr{
				style.Width(style.Percent(100)),
				style.Padding(3, 6),
				style.Gap(6),
				style.Align(style.Center),
				style.Radius(6),
			}
			if hasDetail {
				rowAttrs = append(rowAttrs,
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
				)
			}
			row := ui.Row().Style(rowAttrs...)
			row.Children(func() {
				cat := sm.cat
				svgIcon(cat.svgIcon, 12.5, p.Muted)
				ui.Text(step.Title).
					Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.NoShrink(true))
				if step.Command != "" && !stepOpen && step.Command != step.Title {
					ui.Text(step.Command).
						Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				} else if sm.snippet != "" && !stepOpen {
					ui.Text(sm.snippet).
						Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				} else {
					ui.Spacer()
				}
				// Right-side per-step status & duration (Transcript.tsx lines 549-554)
				switch step.Status {
				case "failed", "error":
					ui.Text("失败").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true), style.NoShrink(true))
				case "running":
					ui.Text("执行中").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Blue), style.SingleLine(true), style.NoShrink(true))
				case "completed":
					if !sm.isThinking {
						ui.Text("已完成").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
					}
				}
				if sm.durText != "" {
					ui.Text("· "+sm.durText).Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
				}
				if hasDetail {
					ch := "chevron-right"
					if stepOpen {
						ch = "chevron-down"
					}
					svgIcon(ch, 12, p.Subtle)
				}
			})
			if hasDetail {
				row.OnClick(func() {
					v.expandedSteps[stepKey] = !stepOpen
					v.streamRev.Bump()
				})
			}

			if stepOpen && hasDetail {
				v.renderTimelineStepDetail(p, snap, stepKey, step, sm.isThinking)
			}
		})
	})
}

func isBinaryImagePlaceholder(out string) bool {
	low := strings.ToLower(strings.TrimSpace(out))
	return strings.HasPrefix(low, "showing binary file of type image/") ||
		strings.HasPrefix(low, "binary file of type image/")
}

func shortenStepImageDir(fullPath, workspace string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(fullPath), `\`, "/")
	idx := strings.LastIndexByte(norm, '/')
	if idx <= 0 {
		return ""
	}
	dir := norm[:idx]
	if ws := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), `\`, "/"), "/"); ws != "" {
		if dir == ws {
			return ""
		}
		if strings.HasPrefix(dir, ws+"/") {
			dir = dir[len(ws)+1:]
		}
	}
	if len(dir) > 52 {
		parts := strings.Split(strings.Trim(dir, "/"), "/")
		if len(parts) > 3 {
			dir = "…/" + strings.Join(parts[len(parts)-3:], "/")
		}
	}
	return dir
}

// renderTimelineStepImagePreview draws the 1:1 WebView ToolOutputBlock image preview card
// for read_file/view_file on images and imageView/vision_analyze steps, with Lightbox zoom.
func (v *View) renderTimelineStepImagePreview(p theme.Palette, snap *viewSnapshot, stepKey string, step state.ProcessStep, fullOut string) {
	var ws, sid, cid string
	var snapVal viewSnapshot
	if snap != nil {
		ws = snap.Session.Workspace
		sid = snap.Session.ID
		cid = snap.Session.ConnectionID
		snapVal = *snap
	}
	ref, ok := buildInlineImageRefForPath(step.ImagePath, ws, sid, cid)
	if !ok {
		return
	}
	bmp, loading, failed := v.getOrFetchInlineImageBitmap(ref, snapVal)
	resolvedURL := ref.URL
	if v.client != nil && resolvedURL != "" {
		resolvedURL = v.client.ResolveURL(resolvedURL)
	}
	openZoom := func() {
		gallery := []state.LightboxImage{
			{
				URL:     resolvedURL,
				Name:    ref.Filename,
				Caption: ref.Label,
				Bytes:   v.cachedBytesFor(ref.CacheKey, ref.URL),
			},
		}
		if v.cb.OnOpenLightbox != nil || v.store != nil {
			v.openLightbox(gallery, 0)
		} else if ref.FullPath != "" {
			v.openSidecarFile(ref.FullPath)
		}
	}

	subDir := ""
	if ref.FullPath != "" {
		subDir = shortenStepImageDir(ref.FullPath, ws)
	}
	stageBg := style.Hex("#F5F6F8")
	if p.Dark {
		stageBg = style.Hex("#15171C")
	}

	ui.Column().Key("step-img-card-"+stepKey).
		Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(7), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			// Header: image icon + filename + subpath + [大图] + [复制路径]
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
				svgIcon("image", 13, p.Muted)
				ui.Text(ref.Filename).
					Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
				if subDir != "" {
					ui.Text(subDir).
						Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				} else {
					ui.Spacer()
				}
				if !failed {
					zoomBtn := ui.Row().Key("step-img-zoom-"+stepKey).
						Style(
							style.Height(22), style.Padding(0, 7), style.Gap(4), style.Radius(6),
							style.Align(style.Center), style.Cursor(style.CursorPointer),
							style.BorderWidth(1), style.BorderColor(p.Border), style.Background(p.CodeBg),
							style.Hover(style.Background(p.CardHover)),
							style.NoShrink(true),
						).
						Label("放大查看 " + ref.Filename).
						Tooltip("查看大图")
					zoomBtn.Children(func() {
						svgIcon("zoom-in", 11.5, p.Muted)
						ui.Text("大图").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
					})
					zoomBtn.OnClick(func() {
						openZoom()
					})
				}
				cpBtn := ui.Box().Key("step-img-copy-"+stepKey).
					Style(
						style.Width(22), style.Height(22), style.Align(style.Center), style.Justify(style.Center),
						style.Radius(6), style.BorderWidth(1), style.BorderColor(p.Border), style.Background(p.CodeBg),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer), style.NoShrink(true),
					).
					Tooltip("复制文件路径").
					Label("复制路径")
				cpBtn.Children(func() {
					svgIcon("copy", 11.5, p.Muted)
				})
				cpBtn.OnClick(func() {
					writeClipboardText(step.ImagePath)
					v.store.PushToast("已复制图片路径", state.ToastSuccess, 2*time.Second)
				})
				if len(step.ToolPayload) > 0 || fullOut != "" {
					v.renderRichRawToggleBtn(p, stepKey, step.ID, false, func() {
						v.setStepOutputFlag("raw::"+stepKey, true)
					})
				}
			})

			// Image preview stage (clickable -> Lightbox) or clean path fallback on load error.
			if !failed {
				stage := ui.Box().Key("step-img-stage-"+stepKey).
					Style(
						style.Width(320), style.Height(196), style.Padding(8), style.Radius(7),
						style.Background(stageBg), style.BorderWidth(1), style.BorderColor(p.Border),
						style.Hover(style.BorderColor(p.Blue.Alpha(0.6))),
						style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
					).
					Tooltip("点击放大查看：" + ref.Filename).
					Label("查看图片 " + ref.Filename)
				stage.Children(func() {
					if bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(304), style.Height(180), style.Radius(5))
					} else if loading {
						ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
							theme.LiveSpinner(p, 18)
							ui.Text("加载图片预览…").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
						})
					} else {
						svgIcon("image", 24, p.Subtle)
					}
				})
				stage.OnClick(func() {
					openZoom()
				})
			} else {
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(6, 8), style.Gap(6), style.Radius(6), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder), style.Align(style.Center)).Children(func() {
					ui.Text("路径").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
					ui.Text(step.ImagePath).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0)).Selectable()
				})
			}

			if strings.TrimSpace(step.ImageQuestion) != "" {
				ui.Text("问题："+strings.TrimSpace(step.ImageQuestion)).
					Style(style.FontSize(11.5), style.TextColor(p.Muted)).
					Selectable()
			}
			if fullOut != "" && (failed || !isBinaryImagePlaceholder(fullOut)) {
				ui.Text(fullOut).
					Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.45), style.TextColor(p.Muted)).
					Selectable()
			}
		})
}

// renderApprovalCard draws an inline Braun ET66 approval card wired to client.Approve/Reject,
// or delegates Codex item/tool/requestUserInput prompts to the 1:1 UserInputCard.
func (v *View) renderApprovalCard(p theme.Palette, snap *viewSnapshot, ap api.Approval) {
	if isUserInputApproval(ap) {
		v.renderSyncUserInputCard(p, snap, ap)
		return
	}
	submittingAction, errMsg := v.approvalSubmitState(ap.ID)
	submitting := submittingAction != ""

	ui.Row().Key("approval-"+ap.ID).
		Style(style.Width(style.Percent(100)), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Amber), style.Overflow(style.Clip)).
		Children(func() {
			// Left Braun amber accent rail
			ui.Box().Style(style.Width(4), style.AlignSelf(style.Stretch), style.Background(p.Amber), style.NoShrink(true))

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(11, 14), style.Gap(8)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(7)).Children(func() {
					svgIcon("alert-triangle", 15, p.Amber)
					ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.AmberSoft)).Children(func() {
						ui.Text("需要批准").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(p.Amber), style.SingleLine(true))
					})
					title := strings.TrimSpace(ap.Title)
					if title == "" {
						title = "工具执行确认"
					}
					ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
				})

				if strings.TrimSpace(ap.Detail) != "" {
					ui.Box().
						Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).
						Children(func() {
							ui.Text(strings.TrimSpace(ap.Detail)).
								Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Ink)).
								Selectable()
						})
				} else if ap.Data != nil {
					if rawQs, ok := ap.Data["questions"].([]any); ok && len(rawQs) > 0 {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4), style.Padding(6, 10), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).Children(func() {
							for _, rq := range rawQs {
								if qm, ok := rq.(map[string]any); ok {
									qText, _ := qm["question"].(string)
									if qText == "" {
										qText, _ = qm["header"].(string)
									}
									if strings.TrimSpace(qText) != "" {
										ui.Text("• "+strings.TrimSpace(qText)).Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(p.Ink))
									}
								}
							}
						})
					}
				}

				if errMsg != "" {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Padding(6, 9), style.Gap(6), style.Align(style.Center), style.Radius(6), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.5))).
						Children(func() {
							svgIcon("x-circle", 13, p.Red)
							ui.Text("审批提交失败："+errMsg+"（请重试）").
								Style(style.FontSize(11.5), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
						})
				}

				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					approveBg := p.Emerald
					approveLbl := "批准"
					if submitting {
						approveBg = p.Emerald.Alpha(0.55)
						if submittingAction == "approve" {
							approveLbl = "批准中…"
						}
					}
					approveAttrs := []style.Attr{
						style.Height(30), style.Padding(0, 12), style.Gap(5), style.Align(style.Center),
						style.Radius(8), style.Background(approveBg),
					}
					if !submitting {
						approveAttrs = append(approveAttrs, style.Cursor(style.CursorPointer))
					}
					approveBtn := ui.Row().Key("approval-ok-"+ap.ID).
						Style(approveAttrs...).
						Disabled(submitting).
						Role(ui.RoleButton).
						Label(approveLbl)
					approveBtn.Children(func() {
						if submittingAction == "approve" {
							theme.LiveSpinner(p, 12)
						} else {
							svgIcon("check", 14, p.SubmitInk)
						}
						ui.Text(approveLbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
					})
					if !submitting {
						approveBtn.OnClick(func() {
							v.handleApprovalDecision(snap, ap, true)
						})
					}

					rejectLbl := "拒绝"
					rejectFg := p.Red
					rejectBd := p.Red
					if submitting {
						rejectFg = p.Red.Alpha(0.55)
						rejectBd = p.Red.Alpha(0.45)
						if submittingAction == "reject" {
							rejectLbl = "拒绝中…"
						}
					}
					rejectAttrs := []style.Attr{
						style.Height(30), style.Padding(0, 12), style.Gap(5), style.Align(style.Center),
						style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(rejectBd),
					}
					if !submitting {
						rejectAttrs = append(rejectAttrs, style.Hover(style.Background(p.RedSoft)), style.Cursor(style.CursorPointer))
					}
					rejectBtn := ui.Row().Key("approval-no-"+ap.ID).
						Style(rejectAttrs...).
						Disabled(submitting).
						Role(ui.RoleButton).
						Label(rejectLbl)
					rejectBtn.Children(func() {
						if submittingAction == "reject" {
							theme.LiveSpinner(p, 12)
						} else {
							svgIcon("x", 14, rejectFg)
						}
						ui.Text(rejectLbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(rejectFg), style.SingleLine(true))
					})
					if !submitting {
						rejectBtn.OnClick(func() {
							v.handleApprovalDecision(snap, ap, false)
						})
					}
				})
			})
		})
}

func (v *View) approvalSubmitState(approvalID string) (action, errMsg string) {
	v.approvalMu.RLock()
	action = v.submittingApprovals[approvalID]
	errMsg = v.approvalErrors[approvalID]
	v.approvalMu.RUnlock()
	return action, errMsg
}

func (v *View) handleApprovalDecision(snap *viewSnapshot, ap api.Approval, approve bool) {
	nextState := "rejected"
	actionKey := "reject"
	toastMsg := "已拒绝操作请求"
	if approve {
		nextState = "approved"
		actionKey = "approve"
		toastMsg = "已批准执行"
	}

	if v.client == nil {
		v.store.Update(func(st *state.State) {
			if cur, ok := st.Approvals[ap.ID]; ok {
				cur.State = nextState
				st.Approvals[ap.ID] = cur
			}
		})
		v.store.PushToast(toastMsg, state.ToastSuccess, 2500*time.Millisecond)
		v.streamRev.Bump()
		return
	}

	// Prevent double-submit while keeping the approval card visible until RPC confirms (CHAT-P0-03).
	v.approvalMu.Lock()
	if v.submittingApprovals == nil {
		v.submittingApprovals = make(map[string]string)
	}
	if v.approvalErrors == nil {
		v.approvalErrors = make(map[string]string)
	}
	if v.submittingApprovals[ap.ID] != "" {
		v.approvalMu.Unlock()
		return
	}
	v.submittingApprovals[ap.ID] = actionKey
	delete(v.approvalErrors, ap.ID)
	v.approvalMu.Unlock()
	v.streamRev.Bump()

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
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var err error
		if approve {
			_, err = v.client.Approve(ctx, sid, aid, target)
		} else {
			_, err = v.client.Reject(ctx, sid, aid, target)
		}
		if err != nil {
			v.approvalMu.Lock()
			delete(v.submittingApprovals, ap.ID)
			v.approvalErrors[ap.ID] = err.Error()
			v.approvalMu.Unlock()
			// Ensure approval remains pending & actionable if any optimistic change existed.
			v.store.Update(func(st *state.State) {
				if cur, ok := st.Approvals[ap.ID]; ok {
					cur.State = "pending"
					st.Approvals[ap.ID] = cur
				}
			})
			v.store.PushToast("审批提交失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.streamRev.Notify()
			return
		}
		v.approvalMu.Lock()
		delete(v.submittingApprovals, ap.ID)
		delete(v.approvalErrors, ap.ID)
		v.approvalMu.Unlock()
		v.store.Update(func(st *state.State) {
			if cur, ok := st.Approvals[ap.ID]; ok {
				cur.State = nextState
				st.Approvals[ap.ID] = cur
			}
		})
		v.store.PushToast(toastMsg, state.ToastSuccess, 2500*time.Millisecond)
		v.streamRev.Notify()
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
	case strings.Contains(name, "swarm") || strings.Contains(name, "board") ||
		strings.Contains(name, "subagent") || strings.Contains(name, "mcp:"):
		return stepCategory{key: "mcp", svgIcon: "lightning", label: "协同"}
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
