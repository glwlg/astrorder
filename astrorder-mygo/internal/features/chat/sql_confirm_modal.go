package chat

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

var (
	sqlModalShieldSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3a12 12 0 0 0 8.5 3a12 12 0 0 1 -8.5 15a12 12 0 0 1 -8.5 -15a12 12 0 0 0 8.5 -3"/><path d="M12 11m-1 0a1 1 0 1 0 2 0a1 1 0 1 0 -2 0"/><path d="M12 12l0 2.5"/></svg>`))
	sqlModalPlaySVG   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M7 4v16l13 -8z"/></svg>`))
)

type activeSQLBatchModal struct {
	MsgID             string
	ScopeKey          string
	Runbook           *runbookCardState
	Snap              viewSnapshot
	Target            api.DBXProjectTarget
	Prepared          []preparedPipelineStep
	ExpandedOverrides map[string]bool
	RemovedKeys       map[string]bool
	TargetMenuOpen    bool
}

type activeSQLSingleModal struct {
	RunKey         string
	SourceKind     string
	SourceLabel    string
	SourcePath     string
	SQL            string
	Target         api.DBXProjectTarget
	Class          api.DBXSQLClassification
	Detail         string
	Snap           viewSnapshot
	TargetMenuOpen bool
}

// HasActiveSQLModal reports whether a floating SQL execution confirmation modal
// (batch runbook or single SQL) is currently open on top of the chat view.
func (v *View) HasActiveSQLModal() bool {
	if v == nil {
		return false
	}
	rt := linkagesFor(v)
	rt.mu.RLock()
	open := rt.activeBatchModal != nil || rt.activeSingleModal != nil
	rt.mu.RUnlock()
	return open
}

// dismissActiveSQLModal closes any open SQL confirmation modal cleanly.
func (v *View) dismissActiveSQLModal() bool {
	if v == nil {
		return false
	}
	rt := linkagesFor(v)
	rt.mu.Lock()
	closed := false
	if rt.activeBatchModal != nil {
		if rt.activeBatchModal.Runbook != nil {
			rt.activeBatchModal.Runbook.BatchConfirm = nil
		}
		rt.activeBatchModal = nil
		closed = true
	}
	if rt.activeSingleModal != nil {
		delete(rt.dbxPendingConfirm, rt.activeSingleModal.RunKey)
		rt.activeSingleModal = nil
		closed = true
	}
	rt.mu.Unlock()
	if closed {
		v.linkagesRev.Bump()
	}
	return closed
}

func newActiveSQLBatchModal(msgID, scopeKey string, rb *runbookCardState, snap viewSnapshot, target api.DBXProjectTarget, prepared []preparedPipelineStep) *activeSQLBatchModal {
	overrides := make(map[string]bool, len(prepared))
	writeCount := 0
	firstWriteKey := ""
	for _, ps := range prepared {
		if !ps.Class.ReadOnlyAllowed {
			writeCount++
			if firstWriteKey == "" {
				firstWriteKey = ps.Step.RunKey
			}
		}
	}
	// Match SqlExecuteConfirmModal.tsx: auto-expand all write/DDL steps when <= 4,
	// and auto-expand the first write/DDL (or first) step when > 4 so SQL content is
	// immediately visible on open just like the reference modal.
	if writeCount <= 4 {
		for _, ps := range prepared {
			overrides[ps.Step.RunKey] = !ps.Class.ReadOnlyAllowed
		}
	} else if firstWriteKey != "" {
		overrides[firstWriteKey] = true
	} else if len(prepared) > 0 {
		overrides[prepared[0].Step.RunKey] = true
	}
	return &activeSQLBatchModal{
		MsgID:             msgID,
		ScopeKey:          scopeKey,
		Runbook:           rb,
		Snap:              snap,
		Target:            target,
		Prepared:          append([]preparedPipelineStep(nil), prepared...),
		ExpandedOverrides: overrides,
		RemovedKeys:       make(map[string]bool),
	}
}

// loadRunbookStepSQL lazily reads a single .sql workspace file so users can inspect
// full line-numbered SQL directly inside the Runbook card even before running.
func (v *View) loadRunbookStepSQL(rt *linkageRuntime, snap viewSnapshot, rb *runbookCardState, step sqlRunbookStep) {
	if v.client == nil || step.Kind != "file" || strings.TrimSpace(step.SourcePath) == "" {
		return
	}
	rt.mu.Lock()
	if rb.LoadingSQL == nil {
		rb.LoadingSQL = make(map[string]bool)
	}
	if rb.LoadSQLErr == nil {
		rb.LoadSQLErr = make(map[string]string)
	}
	if rb.LoadingSQL[step.RunKey] {
		rt.mu.Unlock()
		return
	}
	if existing, ok := rb.LoadedSQL[step.RunKey]; ok && strings.TrimSpace(existing.SQL) != "" {
		rt.mu.Unlock()
		return
	}
	rb.LoadingSQL[step.RunKey] = true
	delete(rb.LoadSQLErr, step.RunKey)
	rt.mu.Unlock()
	v.linkagesRev.Bump()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		raw, err := v.client.ReadFile(ctx, step.SourcePath, snap.Session.ID, snap.Session.ConnectionID)
		cancel()

		rt.mu.Lock()
		delete(rb.LoadingSQL, step.RunKey)
		if err != nil {
			rb.LoadSQLErr[step.RunKey] = fmt.Sprintf("读取 %s 失败：%v", step.Label, err)
		} else {
			clean := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
			cls := ClassifySQL(clean)
			rb.LoadedSQL[step.RunKey] = loadedRunbookSQL{SQL: clean, Class: cls}
			delete(rb.LoadSQLErr, step.RunKey)
		}
		rt.mu.Unlock()
		v.linkagesRev.Notify()
	}()
}

// renderSQLConfirmModals renders the centered floating SqlBatchConfirmModal or
// SqlExecuteConfirmModal inside ui.Overlay (1:1 SqlExecuteConfirmModal.tsx).
func (v *View) renderSQLConfirmModals(p theme.Palette, snap viewSnapshot) {
	rt := linkagesFor(v)
	rt.mu.RLock()
	batchModal := rt.activeBatchModal
	singleModal := rt.activeSingleModal
	rt.mu.RUnlock()

	if batchModal != nil && len(batchModal.Prepared) > 0 {
		v.renderSQLBatchConfirmModalOverlay(p, rt, snap, batchModal)
		return
	}
	if singleModal != nil && strings.TrimSpace(singleModal.SQL) != "" {
		v.renderSQLSingleConfirmModalOverlay(p, rt, snap, singleModal)
	}
}

func (v *View) renderSQLBatchConfirmModalOverlay(

	p theme.Palette,
	rt *linkageRuntime,
	snap viewSnapshot,
	modal *activeSQLBatchModal,
) {
	c := ui.Current()
	dbxTargets, _, _ := resolveDBXTargets(rt, snap)

	rt.mu.RLock()
	target := modal.Target
	allPrepared := append([]preparedPipelineStep(nil), modal.Prepared...)
	expandedCopy := make(map[string]bool, len(modal.ExpandedOverrides))
	for k, val := range modal.ExpandedOverrides {
		expandedCopy[k] = val
	}
	removedCopy := make(map[string]bool, len(modal.RemovedKeys))
	for k, val := range modal.RemovedKeys {
		if val {
			removedCopy[k] = true
		}
	}
	targetMenuOpen := modal.TargetMenuOpen
	rb := modal.Runbook
	msgID := modal.MsgID
	scopeKey := modal.ScopeKey
	modalSnap := modal.Snap
	executing := rb != nil && rb.Running
	rt.mu.RUnlock()

	prepared := make([]preparedPipelineStep, 0, len(allPrepared))
	var removedSteps []preparedPipelineStep
	for _, ps := range allPrepared {
		if removedCopy[ps.Step.RunKey] {
			removedSteps = append(removedSteps, ps)
			continue
		}
		prepared = append(prepared, ps)
	}

	isProd := target.IsProd
	var writeSteps []preparedPipelineStep
	hasDestructive := false
	for _, ps := range prepared {
		if !ps.Class.ReadOnlyAllowed {
			writeSteps = append(writeSteps, ps)
		}
		if ps.Class.RiskLevel == "destructive" {
			hasDestructive = true
		}
	}
	readOnlyCount := len(prepared) - len(writeSteps)

	expandedCount := 0
	for _, ps := range prepared {
		if expandedCopy[ps.Step.RunKey] {
			expandedCount++
		}
	}
	allExpanded := expandedCount == len(prepared) && len(prepared) > 0

	var writeSummaryText string
	if len(writeSteps) > 0 {
		if len(writeSteps) <= 4 {
			names := make([]string, 0, len(writeSteps))
			for _, ws := range writeSteps {
				names = append(names, fmt.Sprintf("%d. %s", ws.Step.Order, ws.Step.Label))
			}
			writeSummaryText = fmt.Sprintf("本次流水线包含 %d 个写入/DDL 步骤：%s", len(writeSteps), strings.Join(names, "、"))
		} else {
			writeSummaryText = fmt.Sprintf(
				"本次流水线包含 %d 个写入/DDL 步骤（含 #%d %s、#%d %s 等），请展开下方步骤核对完整 SQL。",
				len(writeSteps),
				writeSteps[0].Step.Order, writeSteps[0].Step.Label,
				writeSteps[1].Step.Order, writeSteps[1].Step.Label,
			)
		}
	}

	closeModal := func() {
		if executing {
			return
		}
		rt.mu.Lock()
		if rb != nil {
			rb.BatchConfirm = nil
		}
		rt.activeBatchModal = nil
		rt.mu.Unlock()
		v.linkagesRev.Bump()
	}

	winSz := c.Size().Get()
	winW, winH := winSz.Width, winSz.Height
	modalW := float32(920)
	if winW > 0 && winW-48 < modalW {
		modalW = max(340, winW-48)
	}
	modalMaxH := float32(780)
	if winH > 0 && winH-48 < modalMaxH {
		modalMaxH = max(360, winH-48)
	}

	ui.Overlay(func() {
		scrim := ui.Box().Key("sql-batch-modal-scrim").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGBA(12, 13, 18, 0.48)), style.Align(style.Center), style.Justify(style.Center), style.Padding(20)).
			OverlayShortcut(0, ui.KeyEscape, closeModal)

		scrim.Children(func() {
			card := ui.Column().Key("sql-batch-modal-card").
				Style(style.Width(modalW), style.MaxHeight(modalMaxH), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 46, Spread: -6, Color: style.RGBA(0, 0, 0, 0.34)}), style.Overflow(style.Clip)).
				Role(ui.RoleDialog).
				Label(fmt.Sprintf("确认按序执行 SQL 清单（%d 步）", len(prepared)))

			card.Children(func() {
				// 1. Modal Title Bar
				shieldCol := p.Amber
				if isProd || hasDestructive {
					shieldCol = p.Red
				}
				ui.Row().
					Key("sql-batch-modal-header").
					Style(style.Width(style.Fill), style.Padding(14, 18, 12, 18), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						ui.Icon(sqlModalShieldSVG).Style(style.FontSize(18), style.TextColor(shieldCol))
						ui.Textf("确认按序执行 SQL 清单（%d 步）", len(prepared)).
							Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
						if isProd {
							ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(p.RedSoft), style.NoShrink(true)).Children(func() {
								ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(p.Red), style.NoWrap(true))
							})
						}
						ui.Spacer()
						closeBtn := ui.ButtonBase().Key("sql-batch-modal-close").
							Style(
								style.Width(26),
								style.Height(26),
								style.Radius(6),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							).
							Label("关闭弹窗").
							Tooltip("关闭")
						closeBtn.Children(func() {
							svgIcon("x", 14, p.Muted)
						})
						closeBtn.OnClick(func() {
							closeModal()
						})
					})

				// 2. Main Modal Body (top metadata + scrollable accordion step list)
				ui.Column().
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(0, 18, 12, 18), style.Gap(10)).
					Children(func() {
						// PROD Protection Banner
						if isProd {
							ui.Row().
								Key("sql-batch-prod-banner").
								Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.45)), style.NoShrink(true)).
								Children(func() {
									svgIcon("alert-triangle", 15, p.Red)
									ui.Textf("生产环境保护：当前目标标记为 PROD，以下 %d 步 SQL 将按顺序依次在生产库执行，任一步骤失败会立即中止后续步骤。", len(prepared)).
										Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
								})
						}

						// Target DB selector row + summary badges
						ui.Row().
							Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.End), style.Justify(style.SpaceBetween), style.NoShrink(true)).
							Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(260), style.Gap(4)).Children(func() {
									ui.Text("目标数据库").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
									curDisp := target.FormatLabel()
									if target.IsProd {
										curDisp += " [PROD]"
									}
									if len(dbxTargets) > 1 {
										trigStyle := []style.Attr{
											style.Width(style.Fill),
											style.Height(34),
											style.Padding(0, 11),
											style.Gap(8),
											style.Align(style.Center),
											style.Radius(8),
											style.Background(p.CardBg),
											style.BorderWidth(1),
											style.BorderColor(condModalColor(targetMenuOpen, p.Orange, p.BorderStrong)),
											style.Cursor(style.CursorPointer),
										}
										if !targetMenuOpen {
											trigStyle = append(trigStyle, style.Hover(style.Background(p.CardHover)))
										}
										trig := ui.Row().Key("sql-batch-tgt-trigger").
											Style(trigStyle...).
											Label("切换目标数据库")
										trig.Children(func() {
											ui.Text(curDisp).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
											svgIcon(condModalString(targetMenuOpen, "chevron-up", "chevron-down"), 13, p.Muted)
										})
										trig.OnClick(func() {
											rt.mu.Lock()
											modal.TargetMenuOpen = !modal.TargetMenuOpen
											rt.mu.Unlock()
											v.linkagesRev.Bump()
										})
										if targetMenuOpen {
											ui.Column().Key("sql-batch-tgt-menu").
												Style(style.Width(style.Fill), style.Padding(4), style.Gap(2), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
												Children(func() {
													for _, t := range dbxTargets {
														t := t
														sel := t.ID == target.ID
														optLbl := t.FormatLabel()
														if t.IsProd {
															optLbl += " [PROD]"
														}
														optStyle := []style.Attr{
															style.Width(style.Fill),
															style.Padding(6, 10),
															style.Gap(6),
															style.Align(style.Center),
															style.Radius(6),
															style.Background(condModalColor(sel, p.SelectedBg, style.Transparent)),
															style.Cursor(style.CursorPointer),
														}
														if !sel {
															optStyle = append(optStyle, style.Hover(style.Background(p.CardHover)))
														}
														opt := ui.Row().Key("sql-batch-tgt-opt-" + t.ID).
															Style(optStyle...).
															Label(optLbl)
														opt.Children(func() {
															svgIcon("database", 12.5, condModalColor(t.IsProd, p.Red, p.Muted))
															ui.Text(optLbl).
																Style(style.FontSize(12), style.FontWeight(style.Weight(
																	condModalWeight(sel, 650, 500))), style.TextColor(condModalColor(t.IsProd, p.Red, p.Ink)), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
															if sel {
																svgIcon("check", 12, p.Orange)
															}
														})
														opt.OnClick(func() {
															rt.mu.Lock()
															rt.dbxTargetOverride[snap.SessionKey] = t.ID
															modal.Target = t
															modal.TargetMenuOpen = false
															if rb != nil && rb.BatchConfirm != nil {
																rb.BatchConfirm.Target = t
															}
															rt.mu.Unlock()
															v.linkagesRev.Bump()
														})
													}
												})
										}
									} else {
										ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
											svgIcon("database", 14, condModalColor(isProd, p.Red, p.Blue))
											ui.Text(curDisp).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
										})
									}
								})

								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true), style.Padding(0, 0, 4, 0)).Children(func() {
									if len(writeSteps) > 0 {
										wBg, wInk := p.AmberSoft, p.Amber
										if hasDestructive {
											wBg, wInk = p.RedSoft, p.Red
										}
										ui.Box().Style(style.Padding(3, 8), style.Radius(6), style.Background(wBg), style.NoShrink(true)).Children(func() {
											ui.Textf("写/DDL %d 步", len(writeSteps)).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(wInk), style.NoWrap(true))
										})
									}
									if readOnlyCount > 0 {
										ui.Box().Style(style.Padding(3, 8), style.Radius(6), style.Background(p.EmeraldSoft), style.NoShrink(true)).Children(func() {
											ui.Textf("只读 %d 步", readOnlyCount).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Emerald), style.NoWrap(true))
										})
									}
									ui.Box().Style(style.Padding(3, 8), style.Radius(6), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).Children(func() {
										ui.Text("遇错立即中止").Style(style.FontSize(11), style.FontWeight(550), style.TextColor(p.Muted), style.NoWrap(true))
									})
								})
							})

						// Write/DDL Warning Summary Alert
						if writeSummaryText != "" {
							aBg, aBd, aIcon := p.AmberSoft.Alpha(0.55), p.Amber.Alpha(0.35), p.Amber
							if hasDestructive || isProd {
								aBg, aBd, aIcon = p.WellBg, p.Border, p.Red
							}
							ui.Row().
								Key("sql-batch-write-summary").
								Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(aBg), style.BorderWidth(1), style.BorderColor(aBd), style.NoShrink(true)).
								Children(func() {
									svgIcon("alert-triangle", 15, aIcon)
									ui.Text(writeSummaryText).Style(style.FontSize(12), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
								})
						}

						// Accordion Toolbar: 点击步骤展开核对完整 SQL（已展开 K / N）  [恢复已移除 (M)]  [全部展开 / 全部收起]
						ui.Row().
							Key("sql-batch-step-toolbar").
							Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8), style.NoShrink(true)).
							Children(func() {
								ui.Textf("点击步骤展开核对完整 SQL（已展开 %d / %d）", expandedCount, len(prepared)).
									Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true))
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									if len(removedSteps) > 0 {
										restoreLbl := fmt.Sprintf("恢复已移除 (%d)", len(removedSteps))
										restoreBtn := ui.Row().Key("sql-batch-restore-removed").
											Style(
												style.Padding(3, 8),
												style.Gap(4),
												style.Align(style.Center),
												style.Radius(6),
												style.Background(p.WellBg),
												style.BorderWidth(1),
												style.BorderColor(p.Border),
												style.Cursor(style.CursorPointer),
												style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
											).
											Role(ui.RoleButton).
											Label(restoreLbl).
											Tooltip("恢复本次已移除的 SQL 步骤")
										restoreBtn.Children(func() {
											svgIcon("refresh", 11.5, p.Muted)
											ui.Text(restoreLbl).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(p.Ink), style.NoWrap(true))
										})
										restoreBtn.OnClick(func() {
											rt.mu.Lock()
											modal.RemovedKeys = make(map[string]bool)
											rt.mu.Unlock()
											v.linkagesRev.Bump()
										})
									}
									if len(prepared) > 0 {
										toggleLbl := "全部展开"
										if allExpanded {
											toggleLbl = "全部收起"
										}
										togAll := ui.Row().Key("sql-batch-toggle-all").
											Style(
												style.Padding(4, 8),
												style.Radius(6),
												style.Cursor(style.CursorPointer),
												style.Hover(style.Background(p.CardHover)),
											).
											Role(ui.RoleButton).
											Label(toggleLbl)
										togAll.Children(func() {
											ui.Text(toggleLbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.NoWrap(true))
										})
										togAll.OnClick(func() {
											nextVal := !allExpanded
											rt.mu.Lock()
											if modal.ExpandedOverrides == nil {
												modal.ExpandedOverrides = make(map[string]bool, len(prepared))
											}
											for _, ps := range prepared {
												modal.ExpandedOverrides[ps.Step.RunKey] = nextVal
											}
											rt.mu.Unlock()
											v.linkagesRev.Bump()
										})
									}
								})
							})

						// Scrollable Accordion Step List
						ui.ScrollView().Key("sql-batch-step-list-scroll").
							Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
							Children(func() {
								if len(prepared) == 0 {
									ui.Column().
										Style(style.Width(style.Percent(100)), style.Padding(28, 16), style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
										Children(func() {
											ui.Text("已移除全部待执行步骤").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink))
											ui.Text("可点击上方「恢复已移除」重新纳入执行，或直接取消本次操作。").Style(style.FontSize(11.5), style.TextColor(p.Muted))
										})
									return
								}
								ui.Column().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Gap(8), style.Padding(0, 2, 4, 0)).Children(func() {
									for _, ps := range prepared {
										ps := ps
										isDestructive := ps.Class.RiskLevel == "destructive"
										isWrite := !ps.Class.ReadOnlyAllowed
										expanded := expandedCopy[ps.Step.RunKey]

										accentCol := p.Emerald
										riskLbl, riskBg, riskInk := "只读", p.EmeraldSoft, p.Emerald
										if isDestructive {
											accentCol = p.Red
											riskLbl, riskBg, riskInk = "高危 DDL", p.RedSoft, p.Red
										} else if isWrite {
											accentCol = p.Amber
											riskLbl, riskBg, riskInk = "写/DDL", p.AmberSoft, p.Amber
										}

										ui.Row().Key("sql-batch-item-"+ps.Step.RunKey).
											Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(condModalColor(expanded, p.BorderStrong, p.Border)), style.Overflow(style.Clip)).
											Children(func() {
												// 3px tone rail on left edge matching .sql-batch-step-item.is-destructive / is-write / is-readonly
												ui.Box().Style(style.Width(3), style.Height(style.Fill), style.Background(accentCol), style.NoShrink(true))

												ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
													// Header row: left clickable expand area + sibling right "×" remove button
													hdrBar := ui.Row().Key("sql-batch-hdrbar-"+ps.Step.RunKey).
														Style(style.Width(style.Fill), style.Padding(0, 6, 0, 0), style.Gap(4), style.Align(style.Center), style.Background(condModalColor(expanded, p.WellBg.Alpha(0.75), p.WellBg.Alpha(0.45))))

													hdrBar.Children(func() {
														hdr := ui.Row().Key("sql-batch-hdr-"+ps.Step.RunKey).
															Style(
																style.Grow(1),
																style.MinWidth(0),
																style.Padding(9, 8, 9, 12),
																style.Gap(7),
																style.Align(style.Center),
																style.Cursor(style.CursorPointer),
																style.Hover(style.Background(p.WellBg)),
															).
															Role(ui.RoleButton).
															Label(fmt.Sprintf("#%d %s", ps.Step.Order, ps.Step.Label))
														hdr.Children(func() {
															svgIcon(condModalString(expanded, "chevron-down", "chevron-right"), 13, p.Muted)
															ui.Textf("#%d", ps.Step.Order).
																Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(700), style.TextColor(p.Muted), style.NoWrap(true), style.NoShrink(true))
															if ps.Step.Kind == "file" {
																svgIcon("file-code", 13.5, p.Muted)
															} else {
																svgIcon("code", 13.5, p.Muted)
															}
															ui.Text(ps.Step.Label).
																Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
															if ps.Step.Subtitle != "" {
																ui.Text(ps.Step.Subtitle).
																	Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
															} else {
																ui.Spacer()
															}
															ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(riskBg), style.NoShrink(true)).Children(func() {
																ui.Text(riskLbl).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(riskInk), style.NoWrap(true))
															})
															ui.Box().Style(style.MinWidth(44), style.Padding(2, 7), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).Children(func() {
																ui.Textf("%d 条", ps.Class.StatementCount).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(550), style.TextColor(p.Muted), style.NoWrap(true))
															})
														})
														hdr.OnClick(func() {
															rt.mu.Lock()
															if modal.ExpandedOverrides == nil {
																modal.ExpandedOverrides = make(map[string]bool)
															}
															modal.ExpandedOverrides[ps.Step.RunKey] = !expanded
															rt.mu.Unlock()
															v.linkagesRev.Bump()
														})

														// Right sibling "×" button to exclude this SQL step from execution
														rmBtn := ui.ButtonBase().Key("sql-batch-rm-"+ps.Step.RunKey).
															Group().
															Style(
																style.Width(24),
																style.Height(24),
																style.Radius(6),
																style.Align(style.Center),
																style.Justify(style.Center),
																style.Cursor(style.CursorPointer),
																style.NoShrink(true),
																style.Hover(style.Background(p.RedSoft)),
															).
															Label(fmt.Sprintf("移除步骤 #%d %s", ps.Step.Order, ps.Step.Label)).
															Tooltip("移除此步骤（本次不执行）")
														rmBtn.Children(func() {
															if svg := theme.Icon("x"); svg != nil {
																ui.Icon(svg).Style(
																	style.Width(13),
																	style.Height(13),
																	style.TextColor(p.Subtle),
																	style.GroupHover(style.TextColor(p.Red)),
																	style.NoShrink(true),
																)
															}
														})
														rmBtn.OnClick(func() {
															rt.mu.Lock()
															if modal.RemovedKeys == nil {
																modal.RemovedKeys = make(map[string]bool)
															}
															modal.RemovedKeys[ps.Step.RunKey] = true
															delete(modal.ExpandedOverrides, ps.Step.RunKey)
															rt.mu.Unlock()
															v.linkagesRev.Bump()
														})
													})

													if expanded {
														if len(ps.Class.Warnings) > 0 {
															ui.Box().
																Style(style.Width(style.Fill), style.Padding(6, 12), style.Background(condModalColor(isDestructive, p.RedSoft.Alpha(0.7), p.AmberSoft.Alpha(0.65))), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
																Children(func() {
																	ui.Text(strings.Join(ps.Class.Warnings, "；")).
																		Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(condModalColor(isDestructive, p.Red, p.Amber)))

																})
														}
														renderSQLCodePreview(p, "sql-batch-code-"+msgID+"-"+ps.Step.RunKey, ps.SQL, 500, 260)
													}
												})
											})
									}
								})
							})
					})

				// 3. Modal Footer Bar
				ui.Row().
					Key("sql-batch-modal-footer").
					Style(style.Width(style.Fill), style.Padding(10, 18, 14, 18), style.Gap(8), style.Align(style.Center), style.Justify(style.End), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						cancelBtn := ui.Row().Key("sql-batch-modal-cancel").
							Style(
								style.Height(34),
								style.Padding(0, 14),
								style.Align(style.Center),
								style.Radius(8),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							).
							Role(ui.RoleButton).
							Label("取消")
						cancelBtn.Children(func() {
							ui.Text("取消").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.NoWrap(true))
						})
						cancelBtn.OnClick(func() {
							closeModal()
						})

						confirmDisabled := executing || len(prepared) == 0
						confirmLbl := fmt.Sprintf("确认按序执行 (%d 步)", len(prepared))
						if isProd {
							confirmLbl = fmt.Sprintf("确认在 PROD 按序执行 (%d 步)", len(prepared))
						}
						confirmBg := p.Blue
						if isProd || hasDestructive {
							confirmBg = p.Red
						}
						if confirmDisabled {
							confirmBg = p.WellBg
						}
						confirmInk := style.Hex("#FFFFFF")
						if confirmDisabled {
							confirmInk = p.Subtle
						}
						okStyle := []style.Attr{
							style.Height(34),
							style.Padding(0, 16),
							style.Gap(6),
							style.Align(style.Center),
							style.Radius(8),
							style.Background(confirmBg),
						}
						if !confirmDisabled {
							okStyle = append(okStyle, style.Cursor(style.CursorPointer), style.Hover(style.Background(confirmBg.Alpha(0.9))))
						}
						okBtn := ui.Row().Key("sql-batch-modal-confirm").
							Style(okStyle...).
							Disabled(confirmDisabled).
							Role(ui.RoleButton).
							Label(confirmLbl)
						okBtn.Children(func() {
							ui.Icon(sqlModalPlaySVG).Style(style.FontSize(13.5), style.TextColor(confirmInk))
							ui.Text(confirmLbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(confirmInk), style.NoWrap(true))
						})
						okBtn.OnClick(func() {
							if confirmDisabled {
								return
							}
							tCopy := target
							prepCopy := append([]preparedPipelineStep(nil), prepared...)
							removedCopySlice := append([]preparedPipelineStep(nil), removedSteps...)
							nowMs := time.Now().UnixMilli()
							rt.mu.Lock()
							if rb != nil {
								rb.BatchConfirm = nil
								for _, rm := range removedCopySlice {
									rb.StepStates[rm.Step.PersistKey] = &persistedRunbookStepState{
										Status:      runbookStatusSkipped,
										SummaryText: "已跳过",
										CompletedAt: nowMs,
									}
								}
							}
							rt.activeBatchModal = nil
							rt.mu.Unlock()
							v.linkagesRev.Bump()
							go v.executeSQLRunbookPipeline(rt, modalSnap, rb, msgID, scopeKey, tCopy, prepCopy, true)
						})
					})
			})
		})
	})
}

func (v *View) renderSQLSingleConfirmModalOverlay(

	p theme.Palette,
	rt *linkageRuntime,
	snap viewSnapshot,
	modal *activeSQLSingleModal,
) {
	c := ui.Current()
	dbxTargets, _, _ := resolveDBXTargets(rt, snap)

	rt.mu.RLock()
	target := modal.Target
	cls := modal.Class
	sqlText := modal.SQL
	runKey := modal.RunKey
	sourceKind := modal.SourceKind
	sourceLabel := modal.SourceLabel
	sourcePath := modal.SourcePath
	targetMenuOpen := modal.TargetMenuOpen
	modalSnap := modal.Snap
	rt.mu.RUnlock()

	if cls.RiskLevel == "" {
		cls = ClassifySQL(sqlText)
	}
	isProd := target.IsProd
	isDestructive := cls.RiskLevel == "destructive"
	isWrite := cls.RiskLevel == "write"

	riskLbl, riskBg, riskInk := "生产环境只读查询", p.AmberSoft, p.Amber
	if isDestructive {
		riskLbl, riskBg, riskInk = "高危 DDL / 无条件变更", p.RedSoft, p.Red
	} else if isWrite {
		if cls.StatementCount > 1 {
			riskLbl = fmt.Sprintf("多语句脚本 (%d 条)", cls.StatementCount)
		} else {
			riskLbl = "写入 / 变更语句"
		}
		riskBg, riskInk = p.AmberSoft, p.Amber
	}

	closeModal := func() {
		rt.mu.Lock()
		delete(rt.dbxPendingConfirm, runKey)
		rt.activeSingleModal = nil
		rt.mu.Unlock()
		v.linkagesRev.Bump()
	}

	winSz := c.Size().Get()
	winW, winH := winSz.Width, winSz.Height
	modalW := float32(900)
	if winW > 0 && winW-48 < modalW {
		modalW = max(340, winW-48)
	}
	modalMaxH := float32(760)
	if winH > 0 && winH-48 < modalMaxH {
		modalMaxH = max(360, winH-48)
	}

	lineCount := strings.Count(strings.TrimRight(strings.ReplaceAll(sqlText, "\r\n", "\n"), "\n"), "\n") + 1

	ui.Overlay(func() {
		scrim := ui.Box().Key("sql-single-modal-scrim").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGBA(12, 13, 18, 0.48)), style.Align(style.Center), style.Justify(style.Center), style.Padding(20)).
			OverlayShortcut(0, ui.KeyEscape, closeModal)

		scrim.Children(func() {
			card := ui.Column().Key("sql-single-modal-card").
				Style(style.Width(modalW), style.MaxHeight(modalMaxH), style.Radius(14), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 46, Spread: -6, Color: style.RGBA(0, 0, 0, 0.34)}), style.Overflow(style.Clip)).
				Role(ui.RoleDialog).
				Label("确认执行 SQL")

			card.Children(func() {
				// 1. Header Bar
				shieldCol := p.Amber
				if isProd || isDestructive {
					shieldCol = p.Red
				}
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(14, 18, 12, 18), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).
					Children(func() {
						ui.Icon(sqlModalShieldSVG).Style(style.FontSize(18), style.TextColor(shieldCol))
						ui.Text("确认执行 SQL").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
						if isProd {
							ui.Box().Style(style.Padding(2, 7), style.Radius(5), style.Background(p.RedSoft), style.NoShrink(true)).Children(func() {
								ui.Text("PROD").Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(p.Red), style.NoWrap(true))
							})
						}
						ui.Spacer()
						closeBtn := ui.ButtonBase().Key("sql-single-modal-close").
							Style(
								style.Width(26),
								style.Height(26),
								style.Radius(6),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							).
							Label("关闭弹窗")
						closeBtn.Children(func() {
							svgIcon("x", 14, p.Muted)
						})
						closeBtn.OnClick(func() {
							closeModal()
						})
					})

				// 2. Body
				ui.Column().
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(0, 18, 12, 18), style.Gap(10)).
					Children(func() {
						if isProd {
							ui.Row().
								Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(9), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.45)), style.NoShrink(true)).
								Children(func() {
									svgIcon("alert-triangle", 15, p.Red)
									ui.Text("生产环境保护：当前目标标记为 PROD，请仔细核对库名与完整 SQL 后再执行。").
										Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
								})
						}

						// Target DB selector + Risk badges
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.End), style.Justify(style.SpaceBetween), style.NoShrink(true)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(260), style.Gap(4)).Children(func() {
								ui.Text("目标数据库").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								curDisp := target.FormatLabel()
								if target.IsProd {
									curDisp += " [PROD]"
								}
								if len(dbxTargets) > 1 {
									trigStyle := []style.Attr{
										style.Width(style.Fill),
										style.Height(34),
										style.Padding(0, 11),
										style.Gap(8),
										style.Align(style.Center),
										style.Radius(8),
										style.Background(p.CardBg),
										style.BorderWidth(1),
										style.BorderColor(condModalColor(targetMenuOpen, p.Orange, p.BorderStrong)),
										style.Cursor(style.CursorPointer),
									}
									if !targetMenuOpen {
										trigStyle = append(trigStyle, style.Hover(style.Background(p.CardHover)))
									}
									trig := ui.Row().Key("sql-single-tgt-trigger").
										Style(trigStyle...).
										Label("切换目标数据库")
									trig.Children(func() {
										ui.Text(curDisp).Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
										svgIcon(condModalString(targetMenuOpen, "chevron-up", "chevron-down"), 13, p.Muted)
									})
									trig.OnClick(func() {
										rt.mu.Lock()
										modal.TargetMenuOpen = !modal.TargetMenuOpen
										rt.mu.Unlock()
										v.linkagesRev.Bump()
									})
									if targetMenuOpen {
										ui.Column().Key("sql-single-tgt-menu").
											Style(style.Width(style.Fill), style.Padding(4), style.Gap(2), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).
											Children(func() {
												for _, t := range dbxTargets {
													t := t
													sel := t.ID == target.ID
													optLbl := t.FormatLabel()
													if t.IsProd {
														optLbl += " [PROD]"
													}
													optStyle := []style.Attr{
														style.Width(style.Fill),
														style.Padding(6, 10),
														style.Gap(6),
														style.Align(style.Center),
														style.Radius(6),
														style.Background(condModalColor(sel, p.SelectedBg, style.Transparent)),
														style.Cursor(style.CursorPointer),
													}
													if !sel {
														optStyle = append(optStyle, style.Hover(style.Background(p.CardHover)))
													}
													opt := ui.Row().Key("sql-single-tgt-opt-" + t.ID).
														Style(optStyle...).
														Label(optLbl)
													opt.Children(func() {
														svgIcon("database", 12.5, condModalColor(t.IsProd, p.Red, p.Muted))
														ui.Text(optLbl).
															Style(style.FontSize(12), style.FontWeight(style.Weight(
																condModalWeight(sel, 650, 500))), style.TextColor(condModalColor(t.IsProd, p.Red, p.Ink)), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
														if sel {
															svgIcon("check", 12, p.Orange)
														}
													})
													opt.OnClick(func() {
														rt.mu.Lock()
														rt.dbxTargetOverride[snap.SessionKey] = t.ID
														modal.Target = t
														modal.TargetMenuOpen = false
														if cf := rt.dbxPendingConfirm[runKey]; cf != nil {
															cf.Target = t
														}
														rt.mu.Unlock()
														v.linkagesRev.Bump()
													})
												}
											})
									}
								} else {
									ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
										svgIcon("database", 14, condModalColor(isProd, p.Red, p.Blue))
										ui.Text(curDisp).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
									})
								}
							})

							ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true), style.Padding(0, 0, 4, 0)).Children(func() {
								ui.Box().Style(style.Padding(3, 8), style.Radius(6), style.Background(riskBg), style.NoShrink(true)).Children(func() {
									ui.Text(riskLbl).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(riskInk), style.NoWrap(true))
								})
								ui.Box().Style(style.Padding(3, 8), style.Radius(6), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.NoShrink(true)).Children(func() {
									ui.Textf("%d 条语句", cls.StatementCount).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.NoWrap(true))
								})
							})
						})

						if len(cls.Warnings) > 0 {
							ui.Row().
								Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(condModalColor(isDestructive || isProd, p.RedSoft.Alpha(0.65), p.AmberSoft.Alpha(0.6))), style.BorderWidth(1), style.BorderColor(condModalColor(isDestructive || isProd, p.Red.Alpha(0.35), p.Amber.Alpha(0.35))), style.NoShrink(true)).
								Children(func() {
									svgIcon("alert-triangle", 14, condModalColor(isDestructive || isProd, p.Red, p.Amber))
									ui.Text(strings.Join(cls.Warnings, "；")).
										Style(style.FontSize(12), style.TextColor(condModalColor(isDestructive || isProd, p.Red, p.Amber)), style.Grow(1), style.MinWidth(0))
								})
						}

						// File / SQL Preview Header + Line-Numbered Code Block
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.NoShrink(true)).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
								svgIcon("file-code", 13.5, p.Muted)
								hdrText := "SQL 内容预览"
								if sourceKind == "file" {
									hdrText = "SQL 文件：" + nonEmptyModalStr(sourcePath, sourceLabel)
								}
								ui.Text(hdrText).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							})
							ui.Textf("%d 行", lineCount).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.NoWrap(true), style.NoShrink(true))
						})

						ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Radius(8), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).Children(func() {
							renderSQLCodePreview(p, "sql-single-code-"+runKey, sqlText, 1500, 380)
						})
					})

				// 3. Footer Bar
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(10, 18, 14, 18), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						dbxBtn := ui.Row().Key("sql-single-modal-dbx").
							Style(
								style.Height(32),
								style.Padding(0, 12),
								style.Gap(6),
								style.Align(style.Center),
								style.Radius(7),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							).
							Role(ui.RoleButton).
							Label("改在 DBX 打开")
						dbxBtn.Children(func() {
							svgIcon("database", 13, p.Muted)
							ui.Text("改在 DBX 打开").Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Muted), style.NoWrap(true))
						})
						dbxBtn.OnClick(func() {
							closeModal()
							v.openSQLInDBX(sourceLabel, sqlText)
						})

						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							cancelBtn := ui.Row().Key("sql-single-modal-cancel").
								Style(
									style.Height(34),
									style.Padding(0, 14),
									style.Align(style.Center),
									style.Radius(8),
									style.Background(p.CardBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(p.CardHover)),
								).
								Role(ui.RoleButton).
								Label("取消")
							cancelBtn.Children(func() {
								ui.Text("取消").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.NoWrap(true))
							})
							cancelBtn.OnClick(func() {
								closeModal()
							})

							confirmLbl := "确认执行"
							if isProd {
								confirmLbl = "确认在 PROD 执行"
							}
							confirmBg := p.Blue
							if isProd || isDestructive {
								confirmBg = p.Red
							}
							okBtn := ui.Row().Key("sql-single-modal-confirm").
								Style(
									style.Height(34),
									style.Padding(0, 16),
									style.Gap(6),
									style.Align(style.Center),
									style.Radius(8),
									style.Background(confirmBg),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(confirmBg.Alpha(0.9))),
								).
								Role(ui.RoleButton).
								Label(confirmLbl)
							okBtn.Children(func() {
								ui.Icon(sqlModalPlaySVG).Style(style.FontSize(13.5), style.TextColor(style.Hex("#FFFFFF")))
								ui.Text(confirmLbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(style.Hex("#FFFFFF")), style.NoWrap(true))
							})
							okBtn.OnClick(func() {
								tCopy := target
								rt.mu.Lock()
								rt.activeSingleModal = nil
								rt.mu.Unlock()
								v.linkagesRev.Bump()
								v.triggerDBXSQLRun(rt, modalSnap, runKey, sqlText, sourceKind, sourceLabel, sourcePath, &tCopy, true)
							})
						})
					})
			})
		})
	})
}

// renderSQLCodePreview renders line-numbered, syntax-highlighted SQL matching
// BatchStepSqlPreview & SqlExecuteConfirmModal in SqlExecuteConfirmModal.tsx.
func renderSQLCodePreview(p theme.Palette, key, sqlText string, maxLines int, maxHeight float32) {
	norm := strings.TrimRight(strings.ReplaceAll(sqlText, "\r\n", "\n"), "\n")
	lines := strings.Split(norm, "\n")
	totalLines := len(lines)
	truncatedLines := 0
	if maxLines > 0 && len(lines) > maxLines {
		truncatedLines = len(lines) - maxLines
		lines = lines[:maxLines]
	}

	ui.Box().
		Style(style.Width(style.Percent(100)), style.Background(p.CodeBg), style.BorderColor(p.Border.Alpha(0.65)), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			scStyle := []style.Attr{style.Width(style.Percent(100))}
			if maxHeight > 0 {
				scStyle = append(scStyle, style.MaxHeight(maxHeight))
			}
			sc := ui.ScrollView().Key(key).Style(scStyle...)
			sc.Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8, 10, 10, 0), style.Gap(1)).Children(func() {
					for i, line := range lines {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Start), style.Gap(10)).Children(func() {
							ui.Box().Style(style.Width(38), style.Padding(0, 6, 0, 8), style.Justify(style.End), style.NoShrink(true)).Children(func() {
								ui.Textf("%d", i+1).
									Style(style.Font("monospace"), style.FontSize(11.5), style.LineHeight(1.5), style.TextColor(p.Subtle), style.NoWrap(true))
							})
							spans := sqlHighlightLineSpans(line, p)
							if len(spans) == 0 {
								ui.Text(" ").Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.5), style.Grow(1), style.MinWidth(0))
							} else {
								ui.Spans(spans).
									Style(style.Font("monospace"), style.FontSize(12), style.LineHeight(1.5), style.TextColor(p.Ink), style.Wrap(true), style.Grow(1), style.MinWidth(0))
							}
						})
					}
					if truncatedLines > 0 {
						ui.Box().Style(style.Padding(6, 12, 2, 48)).Children(func() {
							ui.Textf("… 已省略后续 %d 行（共 %d 行）", truncatedLines, totalLines).
								Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle))
						})
					}
				})
			})
		})
}

var sqlSyntaxKeywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "INSERT": true, "INTO": true, "VALUES": true,
	"UPDATE": true, "SET": true, "DELETE": true, "MERGE": true, "REPLACE": true,
	"CREATE": true, "ALTER": true, "DROP": true, "TRUNCATE": true, "RENAME": true,
	"TABLE": true, "VIEW": true, "INDEX": true, "SCHEMA": true, "DATABASE": true,
	"TRIGGER": true, "FUNCTION": true, "PROCEDURE": true, "SEQUENCE": true, "EXTENSION": true, "TYPE": true,
	"IF": true, "EXISTS": true, "NOT": true, "NULL": true, "DEFAULT": true,
	"PRIMARY": true, "KEY": true, "FOREIGN": true, "REFERENCES": true, "UNIQUE": true, "CONSTRAINT": true, "CHECK": true,
	"CASCADE": true, "RESTRICT": true, "ON": true, "AS": true, "USING": true,
	"BEGIN": true, "START": true, "TRANSACTION": true, "COMMIT": true, "ROLLBACK": true, "SAVEPOINT": true, "RELEASE": true,
	"GRANT": true, "REVOKE": true, "WITH": true, "RECURSIVE": true, "UNION": true, "ALL": true, "DISTINCT": true,
	"JOIN": true, "INNER": true, "LEFT": true, "RIGHT": true, "FULL": true, "OUTER": true, "CROSS": true,
	"AND": true, "OR": true, "IN": true, "IS": true, "LIKE": true, "ILIKE": true, "BETWEEN": true,
	"GROUP": true, "ORDER": true, "BY": true, "HAVING": true, "LIMIT": true, "OFFSET": true, "ASC": true, "DESC": true,
	"CASE": true, "WHEN": true, "THEN": true, "ELSE": true, "END": true,
	"RETURNING": true, "CONFLICT": true, "DO": true, "NOTHING": true, "EXCLUDED": true,
	"ADD": true, "COLUMN": true, "COMMENT": true, "EXPLAIN": true, "ANALYZE": true, "VACUUM": true,
	"TRUE": true, "FALSE": true, "CURRENT_TIMESTAMP": true, "NOW": true,
	"INT": true, "INTEGER": true, "BIGINT": true, "SMALLINT": true, "SERIAL": true, "BIGSERIAL": true,
	"TEXT": true, "VARCHAR": true, "CHAR": true, "BOOLEAN": true, "BOOL": true,
	"TIMESTAMP": true, "TIMESTAMPTZ": true, "DATE": true, "TIME": true, "INTERVAL": true,
	"JSON": true, "JSONB": true, "UUID": true, "NUMERIC": true, "DECIMAL": true, "FLOAT": true, "DOUBLE": true, "BYTEA": true,
}

func sqlHighlightLineSpans(line string, p theme.Palette) []ui.Span {
	if line == "" {
		return nil
	}
	kwColor := style.Hex("#6D28D9")
	strColor := style.Hex("#15803D")
	numColor := style.Hex("#C2410C")
	cmtColor := p.Muted
	if p.Dark {
		kwColor = style.Hex("#C4B5FD")
		strColor = style.Hex("#86EFAC")
		numColor = style.Hex("#FDBA74")
	}

	var spans []ui.Span
	lastPlain := false
	appendPlain := func(s string) {
		if s == "" {
			return
		}
		if lastPlain && len(spans) > 0 {
			spans[len(spans)-1].Text += s
			return
		}
		spans = append(spans, ui.Span{Text: s})
		lastPlain = true
	}
	appendStyled := func(text string, st style.Attr) {
		spans = append(spans, ui.Span{Text: text, Style: st})
		lastPlain = false
	}

	n := len(line)
	i := 0
	for i < n {
		// Line comment: -- ...
		if line[i] == '-' && i+1 < n && line[i+1] == '-' {
			appendStyled(line[i:], style.Of(style.TextColor(cmtColor), style.Italic(true)))
			break
		}
		// Inline block comment: /* ... */
		if line[i] == '/' && i+1 < n && line[i+1] == '*' {
			end := strings.Index(line[i+2:], "*/")
			if end >= 0 {
				appendStyled(line[i:i+2+end+2], style.Of(style.TextColor(cmtColor), style.Italic(true)))
				i = i + 2 + end + 2
				continue
			}
			appendStyled(line[i:], style.Of(style.TextColor(cmtColor), style.Italic(true)))
			break
		}
		// Single-quoted string literal
		if line[i] == '\'' {
			j := i + 1
			for j < n {
				if line[j] == '\'' {
					if j+1 < n && line[j+1] == '\'' {
						j += 2
						continue
					}
					j++
					break
				}
				j++
			}
			appendStyled(line[i:j], style.TextColor(strColor))
			i = j
			continue
		}
		// Word / keyword
		ch := line[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || ch == '_' {
			j := i + 1
			for j < n {
				c2 := line[j]
				if (c2 >= 'a' && c2 <= 'z') || (c2 >= 'A' && c2 <= 'Z') || (c2 >= '0' && c2 <= '9') || c2 == '_' {
					j++
				} else {
					break
				}
			}
			word := line[i:j]
			if sqlSyntaxKeywords[strings.ToUpper(word)] {
				appendStyled(word, style.Of(style.TextColor(kwColor), style.FontWeight(600)))
			} else {
				appendPlain(word)
			}
			i = j
			continue
		}
		// Number literal
		if ch >= '0' && ch <= '9' && (i == 0 || !unicode.IsLetter(rune(line[i-1]))) {
			j := i + 1
			for j < n && ((line[j] >= '0' && line[j] <= '9') || line[j] == '.') {
				j++
			}
			appendStyled(line[i:j], style.TextColor(numColor))
			i = j
			continue
		}
		// Regular character
		appendPlain(line[i : i+1])
		i++
	}
	return spans
}

func condModalColor(cond bool, a, b style.Color) style.Color {
	if cond {
		return a
	}
	return b
}

func condModalString(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func condModalWeight(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}

func nonEmptyModalStr(vals ...string) string {
	for _, s := range vals {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
