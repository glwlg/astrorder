package chat

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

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
		v.invalidate()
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
	v.invalidate()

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
		v.invalidate()
	}()
}

// renderSQLConfirmModals renders the centered floating SqlBatchConfirmModal or
// SqlExecuteConfirmModal inside ui.Overlay (1:1 SqlExecuteConfirmModal.tsx).
func (v *View) renderSQLConfirmModals(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	rt := linkagesFor(v)
	rt.mu.RLock()
	batchModal := rt.activeBatchModal
	singleModal := rt.activeSingleModal
	rt.mu.RUnlock()

	if batchModal != nil && len(batchModal.Prepared) > 0 {
		v.renderSQLBatchConfirmModalOverlay(c, p, rt, snap, batchModal)
		return
	}
	if singleModal != nil && strings.TrimSpace(singleModal.SQL) != "" {
		v.renderSQLSingleConfirmModalOverlay(c, p, rt, snap, singleModal)
	}
}

func (v *View) renderSQLBatchConfirmModalOverlay(
	c *ui.Context,
	p theme.Palette,
	rt *linkageRuntime,
	snap viewSnapshot,
	modal *activeSQLBatchModal,
) {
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
		v.invalidate()
	}

	winW, winH := c.Size()
	modalW := float32(920)
	if winW > 0 && winW-48 < modalW {
		modalW = max(340, winW-48)
	}
	modalMaxH := float32(780)
	if winH > 0 && winH-48 < modalMaxH {
		modalMaxH = max(360, winH-48)
	}

	ui.Overlay(c, func() {
		scrim := ui.Box(c.Key("sql-batch-modal-scrim")).
			Fill().
			Background(ui.RGBA(12, 13, 18, 0.48)).
			Center().
			Padding(20)
		if scrim.OverlayShortcut(0, ui.KeyEscape) {
			closeModal()
			return
		}

		scrim.Children(func() {
			card := ui.Column(c.Key("sql-batch-modal-card")).
				Width(modalW).
				MaxHeight(modalMaxH).
				Radius(14).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 18, 46, -6, ui.RGBA(0, 0, 0, 0.34)).
				Clip().
				Role(ui.RoleDialog).
				Label(fmt.Sprintf("确认按序执行 SQL 清单（%d 步）", len(prepared)))

			card.Children(func() {
				// 1. Modal Title Bar
				shieldCol := p.Amber
				if isProd || hasDestructive {
					shieldCol = p.Red
				}
				ui.Row(c).
					Key("sql-batch-modal-header").
					FillWidth().
					Padding(14, 18, 12, 18).
					Gap(8).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						ui.Icon(c, sqlModalShieldSVG).FontSize(18).TextColor(shieldCol)
						ui.Text(c, fmt.Sprintf("确认按序执行 SQL 清单（%d 步）", len(prepared))).
							FontSize(14.5).
							FontWeight(700).
							TextColor(p.Ink).
							SingleLine()
						if isProd {
							ui.Box(c).Padding(2, 7).Radius(5).Background(p.RedSoft).Shrink(0).Children(func() {
								ui.Text(c, "PROD").Font("monospace").FontSize(10.5).FontWeight(700).TextColor(p.Red).NoWrap()
							})
						}
						ui.Spacer(c)
						closeBtn := ui.ButtonBase(c.Key("sql-batch-modal-close")).
							Size(26, 26).
							Radius(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关闭弹窗").
							Tooltip("关闭")
						if closeBtn.Hovered() {
							closeBtn.Background(p.CardHover)
						}
						closeBtn.Children(func() {
							svgIcon(c, "x", 14, p.Muted)
						})
						if closeBtn.Clicked() {
							closeModal()
						}
					})

				// 2. Main Modal Body (top metadata + scrollable accordion step list)
				ui.Column(c).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Padding(0, 18, 12, 18).
					Gap(10).
					Children(func() {
						// PROD Protection Banner
						if isProd {
							ui.Row(c).
								Key("sql-batch-prod-banner").
								FillWidth().
								Padding(9, 12).
								Gap(8).
								AlignItems(ui.Center).
								Radius(9).
								Background(p.RedSoft).
								Border(1, p.Red.Alpha(0.45)).
								Shrink(0).
								Children(func() {
									svgIcon(c, "alert-triangle", 15, p.Red)
									ui.Text(c, fmt.Sprintf("生产环境保护：当前目标标记为 PROD，以下 %d 步 SQL 将按顺序依次在生产库执行，任一步骤失败会立即中止后续步骤。", len(prepared))).
										FontSize(12).
										FontWeight(550).
										TextColor(p.Red).
										Wrap().
										Grow(1).
										MinWidth(0)
								})
						}

						// Target DB selector row + summary badges
						ui.Row(c).
							FillWidth().
							Wrap().
							Gap(10).
							AlignItems(ui.End).
							Justify(ui.SpaceBetween).
							Shrink(0).
							Children(func() {
								ui.Column(c).Grow(1).MinWidth(260).Gap(4).Children(func() {
									ui.Text(c, "目标数据库").FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
									curDisp := target.FormatLabel()
									if target.IsProd {
										curDisp += " [PROD]"
									}
									if len(dbxTargets) > 1 {
										trig := ui.Row(c.Key("sql-batch-tgt-trigger")).
											FillWidth().
											Height(34).
											Padding(0, 11).
											Gap(8).
											AlignItems(ui.Center).
											Radius(8).
											Background(p.CardBg).
											Border(1, condModalColor(targetMenuOpen, p.Orange, p.BorderStrong)).
											Cursor(ui.CursorPointer).
											Label("切换目标数据库")
										if trig.Hovered() && !targetMenuOpen {
											trig.Background(p.CardHover)
										}
										trig.Children(func() {
											ui.Text(c, curDisp).FontSize(12.5).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
											svgIcon(c, condModalString(targetMenuOpen, "chevron-up", "chevron-down"), 13, p.Muted)
										})
										if trig.Clicked() {
											rt.mu.Lock()
											modal.TargetMenuOpen = !modal.TargetMenuOpen
											rt.mu.Unlock()
											v.invalidate()
										}
										if targetMenuOpen {
											ui.Column(c.Key("sql-batch-tgt-menu")).
												FillWidth().
												Padding(4).
												Gap(2).
												Radius(8).
												Background(p.CardBg).
												Border(1, p.BorderStrong).
												Children(func() {
													for _, t := range dbxTargets {
														t := t
														sel := t.ID == target.ID
														optLbl := t.FormatLabel()
														if t.IsProd {
															optLbl += " [PROD]"
														}
														opt := ui.Row(c.Key("sql-batch-tgt-opt-"+t.ID)).
															FillWidth().
															Padding(6, 10).
															Gap(6).
															AlignItems(ui.Center).
															Radius(6).
															Background(condModalColor(sel, p.SelectedBg, ui.Transparent)).
															Cursor(ui.CursorPointer).
															Label(optLbl)
														if !sel && opt.Hovered() {
															opt.Background(p.CardHover)
														}
														opt.Children(func() {
															svgIcon(c, "database", 12.5, condModalColor(t.IsProd, p.Red, p.Muted))
															ui.Text(c, optLbl).
																FontSize(12).
																FontWeight(condModalWeight(sel, 650, 500)).
																TextColor(condModalColor(t.IsProd, p.Red, p.Ink)).
																SingleLine().
																Ellipsis("…").
																Grow(1).
																MinWidth(0)
															if sel {
																svgIcon(c, "check", 12, p.Orange)
															}
														})
														if opt.Clicked() {
															rt.mu.Lock()
															rt.dbxTargetOverride[snap.SessionKey] = t.ID
															modal.Target = t
															modal.TargetMenuOpen = false
															if rb != nil && rb.BatchConfirm != nil {
																rb.BatchConfirm.Target = t
															}
															rt.mu.Unlock()
															v.invalidate()
														}
													}
												})
										}
									} else {
										ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(4, 0).Children(func() {
											svgIcon(c, "database", 14, condModalColor(isProd, p.Red, p.Blue))
											ui.Text(c, curDisp).FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
										})
									}
								})

								ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Padding(0, 0, 4, 0).Children(func() {
									if len(writeSteps) > 0 {
										wBg, wInk := p.AmberSoft, p.Amber
										if hasDestructive {
											wBg, wInk = p.RedSoft, p.Red
										}
										ui.Box(c).Padding(3, 8).Radius(6).Background(wBg).Shrink(0).Children(func() {
											ui.Text(c, fmt.Sprintf("写/DDL %d 步", len(writeSteps))).FontSize(11).FontWeight(650).TextColor(wInk).NoWrap()
										})
									}
									if readOnlyCount > 0 {
										ui.Box(c).Padding(3, 8).Radius(6).Background(p.EmeraldSoft).Shrink(0).Children(func() {
											ui.Text(c, fmt.Sprintf("只读 %d 步", readOnlyCount)).FontSize(11).FontWeight(650).TextColor(p.Emerald).NoWrap()
										})
									}
									ui.Box(c).Padding(3, 8).Radius(6).Background(p.WellBg).Border(1, p.Border).Shrink(0).Children(func() {
										ui.Text(c, "遇错立即中止").FontSize(11).FontWeight(550).TextColor(p.Muted).NoWrap()
									})
								})
							})

						// Write/DDL Warning Summary Alert
						if writeSummaryText != "" {
							aBg, aBd, aIcon := p.AmberSoft.Alpha(0.55), p.Amber.Alpha(0.35), p.Amber
							if hasDestructive || isProd {
								aBg, aBd, aIcon = p.WellBg, p.Border, p.Red
							}
							ui.Row(c).
								Key("sql-batch-write-summary").
								FillWidth().
								Padding(9, 12).
								Gap(8).
								AlignItems(ui.Center).
								Radius(9).
								Background(aBg).
								Border(1, aBd).
								Shrink(0).
								Children(func() {
									svgIcon(c, "alert-triangle", 15, aIcon)
									ui.Text(c, writeSummaryText).FontSize(12).TextColor(p.Ink).Wrap().Grow(1).MinWidth(0)
								})
						}

						// Accordion Toolbar: 点击步骤展开核对完整 SQL（已展开 K / N）  [恢复已移除 (M)]  [全部展开 / 全部收起]
						ui.Row(c).
							Key("sql-batch-step-toolbar").
							FillWidth().
							AlignItems(ui.Center).
							Justify(ui.SpaceBetween).
							Gap(8).
							Shrink(0).
							Children(func() {
								ui.Text(c, fmt.Sprintf("点击步骤展开核对完整 SQL（已展开 %d / %d）", expandedCount, len(prepared))).
									FontSize(12).
									TextColor(p.Muted).
									SingleLine()
								ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
									if len(removedSteps) > 0 {
										restoreLbl := fmt.Sprintf("恢复已移除 (%d)", len(removedSteps))
										restoreBtn := ui.Row(c.Key("sql-batch-restore-removed")).
											Padding(3, 8).
											Gap(4).
											AlignItems(ui.Center).
											Radius(6).
											Background(p.WellBg).
											Border(1, p.Border).
											Cursor(ui.CursorPointer).
											Role(ui.RoleButton).
											Label(restoreLbl).
											Tooltip("恢复本次已移除的 SQL 步骤")
										if restoreBtn.Hovered() {
											restoreBtn.Background(p.CardHover).Border(1, p.BorderStrong)
										}
										restoreBtn.Children(func() {
											svgIcon(c, "refresh", 11.5, p.Muted)
											ui.Text(c, restoreLbl).FontSize(11.5).FontWeight(550).TextColor(p.Ink).NoWrap()
										})
										if restoreBtn.Clicked() {
											rt.mu.Lock()
											modal.RemovedKeys = make(map[string]bool)
											rt.mu.Unlock()
											v.invalidate()
										}
									}
									if len(prepared) > 0 {
										toggleLbl := "全部展开"
										if allExpanded {
											toggleLbl = "全部收起"
										}
										togAll := ui.Row(c.Key("sql-batch-toggle-all")).
											Padding(4, 8).
											Radius(6).
											Cursor(ui.CursorPointer).
											Role(ui.RoleButton).
											Label(toggleLbl)
										if togAll.Hovered() {
											togAll.Background(p.CardHover)
										}
										togAll.Children(func() {
											ui.Text(c, toggleLbl).FontSize(12).FontWeight(650).TextColor(p.Ink).NoWrap()
										})
										if togAll.Clicked() {
											nextVal := !allExpanded
											rt.mu.Lock()
											if modal.ExpandedOverrides == nil {
												modal.ExpandedOverrides = make(map[string]bool, len(prepared))
											}
											for _, ps := range prepared {
												modal.ExpandedOverrides[ps.Step.RunKey] = nextVal
											}
											rt.mu.Unlock()
											v.invalidate()
										}
									}
								})
							})

						// Scrollable Accordion Step List
						ui.Scroll(c.Key("sql-batch-step-list-scroll")).
							Grow(1).
							FillWidth().
							MinHeight(0).
							Children(func() {
								if len(prepared) == 0 {
									ui.Column(c).
										WidthPercent(100).
										Padding(28, 16).
										Gap(8).
										Center().
										Radius(9).
										Background(p.WellBg).
										Border(1, p.Border).
										Children(func() {
											ui.Text(c, "已移除全部待执行步骤").FontSize(13).FontWeight(650).TextColor(p.Ink)
											ui.Text(c, "可点击上方「恢复已移除」重新纳入执行，或直接取消本次操作。").FontSize(11.5).TextColor(p.Muted)
										})
									return
								}
								ui.Column(c).WidthPercent(100).MinWidth(0).Gap(8).Padding(0, 2, 4, 0).Children(func() {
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

										ui.Row(c.Key("sql-batch-item-"+ps.Step.RunKey)).
											WidthPercent(100).
											MinWidth(0).
											Radius(9).
											Background(p.CardBg).
											Border(1, condModalColor(expanded, p.BorderStrong, p.Border)).
											Clip().
											Children(func() {
												// 3px tone rail on left edge matching .sql-batch-step-item.is-destructive / is-write / is-readonly
												ui.Box(c).Width(3).FillHeight().Background(accentCol).Shrink(0)

												ui.Column(c).Grow(1).MinWidth(0).Children(func() {
													// Header row: left clickable expand area + sibling right "×" remove button
													hdrBar := ui.Row(c.Key("sql-batch-hdrbar-"+ps.Step.RunKey)).
														FillWidth().
														Padding(0, 6, 0, 0).
														Gap(4).
														AlignItems(ui.Center).
														Background(condModalColor(expanded, p.WellBg.Alpha(0.75), p.WellBg.Alpha(0.45)))

													hdrBar.Children(func() {
														hdr := ui.Row(c.Key("sql-batch-hdr-"+ps.Step.RunKey)).
															Grow(1).
															MinWidth(0).
															Padding(9, 8, 9, 12).
															Gap(7).
															AlignItems(ui.Center).
															Cursor(ui.CursorPointer).
															Role(ui.RoleButton).
															Label(fmt.Sprintf("#%d %s", ps.Step.Order, ps.Step.Label))
														if hdr.Hovered() {
															hdr.Background(p.WellBg)
														}
														hdr.Children(func() {
															svgIcon(c, condModalString(expanded, "chevron-down", "chevron-right"), 13, p.Muted)
															ui.Text(c, fmt.Sprintf("#%d", ps.Step.Order)).
																Font("monospace").
																FontSize(12).
																FontWeight(700).
																TextColor(p.Muted).
																NoWrap().
																Shrink(0)
															if ps.Step.Kind == "file" {
																svgIcon(c, "file-code", 13.5, p.Muted)
															} else {
																svgIcon(c, "code", 13.5, p.Muted)
															}
															ui.Text(c, ps.Step.Label).
																Font("monospace").
																FontSize(12.5).
																FontWeight(650).
																TextColor(p.Ink).
																SingleLine().
																Ellipsis("…").
																Shrink(1).
																MinWidth(0)
															if ps.Step.Subtitle != "" {
																ui.Text(c, ps.Step.Subtitle).
																	Font("monospace").
																	FontSize(11).
																	TextColor(p.Subtle).
																	SingleLine().
																	Ellipsis("…").
																	Grow(1).
																	MinWidth(0)
															} else {
																ui.Spacer(c)
															}
															ui.Box(c).Padding(2, 7).Radius(5).Background(riskBg).Shrink(0).Children(func() {
																ui.Text(c, riskLbl).FontSize(10.5).FontWeight(650).TextColor(riskInk).NoWrap()
															})
															ui.Box(c).MinWidth(44).Padding(2, 7).Radius(5).Center().Background(p.CardBg).Border(1, p.Border).Shrink(0).Children(func() {
																ui.Text(c, fmt.Sprintf("%d 条", ps.Class.StatementCount)).Font("monospace").FontSize(10.5).FontWeight(550).TextColor(p.Muted).NoWrap()
															})
														})
														if hdr.Clicked() {
															rt.mu.Lock()
															if modal.ExpandedOverrides == nil {
																modal.ExpandedOverrides = make(map[string]bool)
															}
															modal.ExpandedOverrides[ps.Step.RunKey] = !expanded
															rt.mu.Unlock()
															v.invalidate()
														}

														// Right sibling "×" button to exclude this SQL step from execution
														rmBtn := ui.ButtonBase(c.Key("sql-batch-rm-"+ps.Step.RunKey)).
															Size(24, 24).
															Radius(6).
															AlignItems(ui.Center).
															Justify(ui.Center).
															Cursor(ui.CursorPointer).
															Label(fmt.Sprintf("移除步骤 #%d %s", ps.Step.Order, ps.Step.Label)).
															Tooltip("移除此步骤（本次不执行）").
															Shrink(0)
														rmCol := p.Subtle
														if rmBtn.Hovered() {
															rmBtn.Background(p.RedSoft)
															rmCol = p.Red
														}
														rmBtn.Children(func() {
															svgIcon(c, "x", 13, rmCol)
														})
														if rmBtn.Clicked() {
															rt.mu.Lock()
															if modal.RemovedKeys == nil {
																modal.RemovedKeys = make(map[string]bool)
															}
															modal.RemovedKeys[ps.Step.RunKey] = true
															delete(modal.ExpandedOverrides, ps.Step.RunKey)
															rt.mu.Unlock()
															v.invalidate()
														}
													})

													if expanded {
														if len(ps.Class.Warnings) > 0 {
															ui.Box(c).
																FillWidth().
																Padding(6, 12).
																Background(condModalColor(isDestructive, p.RedSoft.Alpha(0.7), p.AmberSoft.Alpha(0.65))).
																BorderWidth(1, 0, 0, 0).
																BorderColor(p.Border).
																Children(func() {
																	ui.Text(c, strings.Join(ps.Class.Warnings, "；")).
																		FontSize(11.5).
																		FontWeight(550).
																		TextColor(condModalColor(isDestructive, p.Red, p.Amber)).
																		Wrap()
																})
														}
														renderSQLCodePreview(c, p, "sql-batch-code-"+msgID+"-"+ps.Step.RunKey, ps.SQL, 500, 260)
													}
												})
											})
									}
								})
							})
					})

				// 3. Modal Footer Bar
				ui.Row(c).
					Key("sql-batch-modal-footer").
					FillWidth().
					Padding(10, 18, 14, 18).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.End).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Shrink(0).
					Children(func() {
						cancelBtn := ui.Row(c.Key("sql-batch-modal-cancel")).
							Height(34).
							Padding(0, 14).
							AlignItems(ui.Center).
							Radius(8).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Role(ui.RoleButton).
							Label("取消")
						if cancelBtn.Hovered() {
							cancelBtn.Background(p.CardHover)
						}
						cancelBtn.Children(func() {
							ui.Text(c, "取消").FontSize(12.5).FontWeight(600).TextColor(p.Ink).NoWrap()
						})
						if cancelBtn.Clicked() {
							closeModal()
						}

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
						confirmInk := ui.Hex("#FFFFFF")
						if confirmDisabled {
							confirmInk = p.Subtle
						}
						okBtn := ui.Row(c.Key("sql-batch-modal-confirm")).
							Height(34).
							Padding(0, 16).
							Gap(6).
							AlignItems(ui.Center).
							Radius(8).
							Background(confirmBg).
							Disabled(confirmDisabled).
							Role(ui.RoleButton).
							Label(confirmLbl)
						if !confirmDisabled {
							okBtn.Cursor(ui.CursorPointer)
							if okBtn.Hovered() {
								okBtn.Background(confirmBg.Alpha(0.9))
							}
						}
						okBtn.Children(func() {
							ui.Icon(c, sqlModalPlaySVG).FontSize(13.5).TextColor(confirmInk)
							ui.Text(c, confirmLbl).FontSize(12.5).FontWeight(650).TextColor(confirmInk).NoWrap()
						})
						if okBtn.Clicked() && !confirmDisabled {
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
							go v.executeSQLRunbookPipeline(rt, modalSnap, rb, msgID, scopeKey, tCopy, prepCopy, true)
						}
					})
			})
		})
	})
}

func (v *View) renderSQLSingleConfirmModalOverlay(
	c *ui.Context,
	p theme.Palette,
	rt *linkageRuntime,
	snap viewSnapshot,
	modal *activeSQLSingleModal,
) {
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
		v.invalidate()
	}

	winW, winH := c.Size()
	modalW := float32(900)
	if winW > 0 && winW-48 < modalW {
		modalW = max(340, winW-48)
	}
	modalMaxH := float32(760)
	if winH > 0 && winH-48 < modalMaxH {
		modalMaxH = max(360, winH-48)
	}

	lineCount := strings.Count(strings.TrimRight(strings.ReplaceAll(sqlText, "\r\n", "\n"), "\n"), "\n") + 1

	ui.Overlay(c, func() {
		scrim := ui.Box(c.Key("sql-single-modal-scrim")).
			Fill().
			Background(ui.RGBA(12, 13, 18, 0.48)).
			Center().
			Padding(20)
		if scrim.OverlayShortcut(0, ui.KeyEscape) {
			closeModal()
			return
		}

		scrim.Children(func() {
			card := ui.Column(c.Key("sql-single-modal-card")).
				Width(modalW).
				MaxHeight(modalMaxH).
				Radius(14).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				Shadow(0, 18, 46, -6, ui.RGBA(0, 0, 0, 0.34)).
				Clip().
				Role(ui.RoleDialog).
				Label("确认执行 SQL")

			card.Children(func() {
				// 1. Header Bar
				shieldCol := p.Amber
				if isProd || isDestructive {
					shieldCol = p.Red
				}
				ui.Row(c).
					FillWidth().
					Padding(14, 18, 12, 18).
					Gap(8).
					AlignItems(ui.Center).
					Shrink(0).
					Children(func() {
						ui.Icon(c, sqlModalShieldSVG).FontSize(18).TextColor(shieldCol)
						ui.Text(c, "确认执行 SQL").FontSize(14.5).FontWeight(700).TextColor(p.Ink).SingleLine()
						if isProd {
							ui.Box(c).Padding(2, 7).Radius(5).Background(p.RedSoft).Shrink(0).Children(func() {
								ui.Text(c, "PROD").Font("monospace").FontSize(10.5).FontWeight(700).TextColor(p.Red).NoWrap()
							})
						}
						ui.Spacer(c)
						closeBtn := ui.ButtonBase(c.Key("sql-single-modal-close")).
							Size(26, 26).
							Radius(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关闭弹窗")
						if closeBtn.Hovered() {
							closeBtn.Background(p.CardHover)
						}
						closeBtn.Children(func() {
							svgIcon(c, "x", 14, p.Muted)
						})
						if closeBtn.Clicked() {
							closeModal()
						}
					})

				// 2. Body
				ui.Column(c).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Padding(0, 18, 12, 18).
					Gap(10).
					Children(func() {
						if isProd {
							ui.Row(c).
								FillWidth().
								Padding(9, 12).
								Gap(8).
								AlignItems(ui.Center).
								Radius(9).
								Background(p.RedSoft).
								Border(1, p.Red.Alpha(0.45)).
								Shrink(0).
								Children(func() {
									svgIcon(c, "alert-triangle", 15, p.Red)
									ui.Text(c, "生产环境保护：当前目标标记为 PROD，请仔细核对库名与完整 SQL 后再执行。").
										FontSize(12).
										FontWeight(550).
										TextColor(p.Red).
										Wrap().
										Grow(1).
										MinWidth(0)
								})
						}

						// Target DB selector + Risk badges
						ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.End).Justify(ui.SpaceBetween).Shrink(0).Children(func() {
							ui.Column(c).Grow(1).MinWidth(260).Gap(4).Children(func() {
								ui.Text(c, "目标数据库").FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
								curDisp := target.FormatLabel()
								if target.IsProd {
									curDisp += " [PROD]"
								}
								if len(dbxTargets) > 1 {
									trig := ui.Row(c.Key("sql-single-tgt-trigger")).
										FillWidth().
										Height(34).
										Padding(0, 11).
										Gap(8).
										AlignItems(ui.Center).
										Radius(8).
										Background(p.CardBg).
										Border(1, condModalColor(targetMenuOpen, p.Orange, p.BorderStrong)).
										Cursor(ui.CursorPointer).
										Label("切换目标数据库")
									if trig.Hovered() && !targetMenuOpen {
										trig.Background(p.CardHover)
									}
									trig.Children(func() {
										ui.Text(c, curDisp).FontSize(12.5).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
										svgIcon(c, condModalString(targetMenuOpen, "chevron-up", "chevron-down"), 13, p.Muted)
									})
									if trig.Clicked() {
										rt.mu.Lock()
										modal.TargetMenuOpen = !modal.TargetMenuOpen
										rt.mu.Unlock()
										v.invalidate()
									}
									if targetMenuOpen {
										ui.Column(c.Key("sql-single-tgt-menu")).
											FillWidth().
											Padding(4).
											Gap(2).
											Radius(8).
											Background(p.CardBg).
											Border(1, p.BorderStrong).
											Children(func() {
												for _, t := range dbxTargets {
													t := t
													sel := t.ID == target.ID
													optLbl := t.FormatLabel()
													if t.IsProd {
														optLbl += " [PROD]"
													}
													opt := ui.Row(c.Key("sql-single-tgt-opt-"+t.ID)).
														FillWidth().
														Padding(6, 10).
														Gap(6).
														AlignItems(ui.Center).
														Radius(6).
														Background(condModalColor(sel, p.SelectedBg, ui.Transparent)).
														Cursor(ui.CursorPointer).
														Label(optLbl)
													if !sel && opt.Hovered() {
														opt.Background(p.CardHover)
													}
													opt.Children(func() {
														svgIcon(c, "database", 12.5, condModalColor(t.IsProd, p.Red, p.Muted))
														ui.Text(c, optLbl).
															FontSize(12).
															FontWeight(condModalWeight(sel, 650, 500)).
															TextColor(condModalColor(t.IsProd, p.Red, p.Ink)).
															SingleLine().
															Ellipsis("…").
															Grow(1).
															MinWidth(0)
														if sel {
															svgIcon(c, "check", 12, p.Orange)
														}
													})
													if opt.Clicked() {
														rt.mu.Lock()
														rt.dbxTargetOverride[snap.SessionKey] = t.ID
														modal.Target = t
														modal.TargetMenuOpen = false
														if cf := rt.dbxPendingConfirm[runKey]; cf != nil {
															cf.Target = t
														}
														rt.mu.Unlock()
														v.invalidate()
													}
												}
											})
									}
								} else {
									ui.Row(c).Gap(6).AlignItems(ui.Center).Padding(4, 0).Children(func() {
										svgIcon(c, "database", 14, condModalColor(isProd, p.Red, p.Blue))
										ui.Text(c, curDisp).FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
									})
								}
							})

							ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Padding(0, 0, 4, 0).Children(func() {
								ui.Box(c).Padding(3, 8).Radius(6).Background(riskBg).Shrink(0).Children(func() {
									ui.Text(c, riskLbl).FontSize(11).FontWeight(650).TextColor(riskInk).NoWrap()
								})
								ui.Box(c).Padding(3, 8).Radius(6).Background(p.WellBg).Border(1, p.Border).Shrink(0).Children(func() {
									ui.Text(c, fmt.Sprintf("%d 条语句", cls.StatementCount)).Font("monospace").FontSize(11).TextColor(p.Muted).NoWrap()
								})
							})
						})

						if len(cls.Warnings) > 0 {
							ui.Row(c).
								FillWidth().
								Padding(8, 12).
								Gap(8).
								AlignItems(ui.Center).
								Radius(8).
								Background(condModalColor(isDestructive || isProd, p.RedSoft.Alpha(0.65), p.AmberSoft.Alpha(0.6))).
								Border(1, condModalColor(isDestructive || isProd, p.Red.Alpha(0.35), p.Amber.Alpha(0.35))).
								Shrink(0).
								Children(func() {
									svgIcon(c, "alert-triangle", 14, condModalColor(isDestructive || isProd, p.Red, p.Amber))
									ui.Text(c, strings.Join(cls.Warnings, "；")).
										FontSize(12).
										TextColor(condModalColor(isDestructive || isProd, p.Red, p.Amber)).
										Wrap().
										Grow(1).
										MinWidth(0)
								})
						}

						// File / SQL Preview Header + Line-Numbered Code Block
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Shrink(0).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
								svgIcon(c, "file-code", 13.5, p.Muted)
								hdrText := "SQL 内容预览"
								if sourceKind == "file" {
									hdrText = "SQL 文件：" + nonEmptyModalStr(sourcePath, sourceLabel)
								}
								ui.Text(c, hdrText).Font("monospace").FontSize(11.5).FontWeight(550).TextColor(p.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							})
							ui.Text(c, fmt.Sprintf("%d 行", lineCount)).Font("monospace").FontSize(11).TextColor(p.Subtle).NoWrap().Shrink(0)
						})

						ui.Box(c).Grow(1).FillWidth().MinHeight(0).Radius(8).Border(1, p.Border).Clip().Children(func() {
							renderSQLCodePreview(c, p, "sql-single-code-"+runKey, sqlText, 1500, 380)
						})
					})

				// 3. Footer Bar
				ui.Row(c).
					FillWidth().
					Padding(10, 18, 14, 18).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Shrink(0).
					Children(func() {
						dbxBtn := ui.Row(c.Key("sql-single-modal-dbx")).
							Height(32).
							Padding(0, 12).
							Gap(6).
							AlignItems(ui.Center).
							Radius(7).
							Background(p.CardBg).
							Border(1, p.Border).
							Cursor(ui.CursorPointer).
							Role(ui.RoleButton).
							Label("改在 DBX 打开")
						if dbxBtn.Hovered() {
							dbxBtn.Background(p.CardHover)
						}
						dbxBtn.Children(func() {
							svgIcon(c, "database", 13, p.Muted)
							ui.Text(c, "改在 DBX 打开").FontSize(12).FontWeight(550).TextColor(p.Muted).NoWrap()
						})
						if dbxBtn.Clicked() {
							closeModal()
							v.openSQLInDBX(c, sourceLabel, sqlText)
						}

						ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
							cancelBtn := ui.Row(c.Key("sql-single-modal-cancel")).
								Height(34).
								Padding(0, 14).
								AlignItems(ui.Center).
								Radius(8).
								Background(p.CardBg).
								Border(1, p.Border).
								Cursor(ui.CursorPointer).
								Role(ui.RoleButton).
								Label("取消")
							if cancelBtn.Hovered() {
								cancelBtn.Background(p.CardHover)
							}
							cancelBtn.Children(func() {
								ui.Text(c, "取消").FontSize(12.5).FontWeight(600).TextColor(p.Ink).NoWrap()
							})
							if cancelBtn.Clicked() {
								closeModal()
							}

							confirmLbl := "确认执行"
							if isProd {
								confirmLbl = "确认在 PROD 执行"
							}
							confirmBg := p.Blue
							if isProd || isDestructive {
								confirmBg = p.Red
							}
							okBtn := ui.Row(c.Key("sql-single-modal-confirm")).
								Height(34).
								Padding(0, 16).
								Gap(6).
								AlignItems(ui.Center).
								Radius(8).
								Background(confirmBg).
								Cursor(ui.CursorPointer).
								Role(ui.RoleButton).
								Label(confirmLbl)
							if okBtn.Hovered() {
								okBtn.Background(confirmBg.Alpha(0.9))
							}
							okBtn.Children(func() {
								ui.Icon(c, sqlModalPlaySVG).FontSize(13.5).TextColor(ui.Hex("#FFFFFF"))
								ui.Text(c, confirmLbl).FontSize(12.5).FontWeight(650).TextColor(ui.Hex("#FFFFFF")).NoWrap()
							})
							if okBtn.Clicked() {
								tCopy := target
								rt.mu.Lock()
								rt.activeSingleModal = nil
								rt.mu.Unlock()
								v.triggerDBXSQLRun(rt, modalSnap, runKey, sqlText, sourceKind, sourceLabel, sourcePath, &tCopy, true)
							}
						})
					})
			})
		})
	})
}

// renderSQLCodePreview renders line-numbered, syntax-highlighted SQL matching
// BatchStepSqlPreview & SqlExecuteConfirmModal in SqlExecuteConfirmModal.tsx.
func renderSQLCodePreview(c *ui.Context, p theme.Palette, key, sqlText string, maxLines int, maxHeight float32) {
	norm := strings.TrimRight(strings.ReplaceAll(sqlText, "\r\n", "\n"), "\n")
	lines := strings.Split(norm, "\n")
	totalLines := len(lines)
	truncatedLines := 0
	if maxLines > 0 && len(lines) > maxLines {
		truncatedLines = len(lines) - maxLines
		lines = lines[:maxLines]
	}

	ui.Box(c).
		WidthPercent(100).
		Background(p.CodeBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border.Alpha(0.65)).
		Children(func() {
			sc := ui.Scroll(c.Key(key)).WidthPercent(100)
			if maxHeight > 0 {
				sc.MaxHeight(maxHeight)
			}
			sc.Children(func() {
				ui.Column(c).WidthPercent(100).Padding(8, 10, 10, 0).Gap(1).Children(func() {
					for i, line := range lines {
						ui.Row(c).WidthPercent(100).AlignItems(ui.Start).Gap(10).Children(func() {
							ui.Box(c).Width(38).Padding(0, 6, 0, 8).Justify(ui.End).Shrink(0).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", i+1)).
									Font("monospace").
									FontSize(11.5).
									LineHeight(1.5).
									TextColor(p.Subtle).
									NoWrap()
							})
							spans := sqlHighlightLineSpans(line, p)
							if len(spans) == 0 {
								ui.Text(c, " ").Font("monospace").FontSize(12).LineHeight(1.5).Grow(1).MinWidth(0)
							} else {
								ui.RichText(c, spans...).
									Font("monospace").
									FontSize(12).
									LineHeight(1.5).
									TextColor(p.Ink).
									Wrap().
									Grow(1).
									MinWidth(0)
							}
						})
					}
					if truncatedLines > 0 {
						ui.Box(c).Padding(6, 12, 2, 48).Children(func() {
							ui.Text(c, fmt.Sprintf("… 已省略后续 %d 行（共 %d 行）", truncatedLines, totalLines)).
								Font("monospace").
								FontSize(11).
								TextColor(p.Subtle)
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
	kwColor := ui.Hex("#6D28D9")
	strColor := ui.Hex("#15803D")
	numColor := ui.Hex("#C2410C")
	cmtColor := p.Muted
	if p.Dark {
		kwColor = ui.Hex("#C4B5FD")
		strColor = ui.Hex("#86EFAC")
		numColor = ui.Hex("#FDBA74")
	}

	var spans []ui.Span
	appendPlain := func(s string) {
		if s == "" {
			return
		}
		if n := len(spans); n > 0 && spans[n-1].Color == (ui.Color{}) && spans[n-1].Weight == 0 && !spans[n-1].Italic {
			spans[n-1].Text += s
			return
		}
		spans = append(spans, ui.Span{Text: s})
	}

	n := len(line)
	i := 0
	for i < n {
		// Line comment: -- ...
		if line[i] == '-' && i+1 < n && line[i+1] == '-' {
			spans = append(spans, ui.Span{Text: line[i:], Color: cmtColor, Italic: true})
			break
		}
		// Inline block comment: /* ... */
		if line[i] == '/' && i+1 < n && line[i+1] == '*' {
			end := strings.Index(line[i+2:], "*/")
			if end >= 0 {
				spans = append(spans, ui.Span{Text: line[i : i+2+end+2], Color: cmtColor, Italic: true})
				i = i + 2 + end + 2
				continue
			}
			spans = append(spans, ui.Span{Text: line[i:], Color: cmtColor, Italic: true})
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
			spans = append(spans, ui.Span{Text: line[i:j], Color: strColor})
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
				spans = append(spans, ui.Span{Text: word, Color: kwColor, Weight: 600})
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
			spans = append(spans, ui.Span{Text: line[i:j], Color: numColor})
			i = j
			continue
		}
		// Regular character
		appendPlain(line[i : i+1])
		i++
	}
	return spans
}

func condModalColor(cond bool, a, b ui.Color) ui.Color {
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
