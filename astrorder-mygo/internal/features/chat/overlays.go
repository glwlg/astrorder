package chat

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderAllOverlays renders every floating popover, the redesigned left-aligned
// Slash/Mention/Skill picker, and zero-shift Floating Overlay Toasts on ui.Overlay.
func (v *View) renderAllOverlays(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	// 1. Slash `/`, Mention `@`, and Skill Picker Popover (flush above composer)
	if snap.PickerOpen && len(snap.PickerItems) > 0 {
		v.renderPickerOverlay(c, p, snap)
	}

	// 2. Active Composer Popover (Draft Shelf / Grouped Model / Dedicated Effort / Worktree / Siblings / Approval)
	switch {
	case snap.DraftOpen || snap.Composer.ActivePopover == "draft":
		v.renderDraftShelfOverlay(c, p, snap)
	case snap.Composer.ActivePopover == "model":
		v.renderModelOverlay(c, p, snap)
	case snap.Composer.ActivePopover == "effort":
		v.renderEffortOverlay(c, p, snap)
	case snap.Composer.ActivePopover == "worktree":
		v.renderWorktreeOverlay(c, p, snap)
	case snap.Composer.ActivePopover == "siblings":
		v.renderSiblingsOverlay(c, p, snap)
	case snap.Composer.ActivePopover == "approval":
		v.renderApprovalModeOverlay(c, p, snap)
	}

	// 3. Centered SQL Execution Confirmation Modals (SqlBatchConfirmModal & SqlExecuteConfirmModal)
	v.renderSQLConfirmModals(c, p, snap)

	// 4. Zero-Shift Floating Overlay Toasts
	v.renderToastOverlay(c, p, snap)
}

// renderPickerOverlay draws the redesigned Braun `/` Command, `@` Mention & Skill Picker:
// - Anchored flush above composer, max height 268px
// - Strictly LEFT-ALIGNED rows:
//   [3px Braun orange left accent rail] [fixed 28px icon slot] [bold mono name] [single-line muted description] [right category pill]
func (v *View) renderPickerOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.composerHandle)
	winW, _ := c.Size()
	panelW := float32(640)
	if b := v.composerHandle.Bounds(c); b.W > 0 {
		panelW = min(b.W, 740)
	} else if winW > 64 {
		panelW = min(winW-48, 640)
	}

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("braun-picker-popover")).
			Width(panelW).
			MaxHeight(theme.PickerMaxHeight).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 28, -4, ui.RGBA(0, 0, 0, 0.22)).
			Clip()

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(6)
		} else {
			panel.Absolute().Left(24).Bottom(140)
		}

		panel.Children(func() {
			// Compact Braun header bar
			modeLabel := "命令面板 · /"
			switch snap.PickerMode {
			case state.PickerMention:
				modeLabel = "提及与文件 · @"
			case state.PickerSkill:
				modeLabel = "技能与系统能力"
			}
			ui.Row(c).
				WidthPercent(100).
				Height(32).
				Padding(0, 12).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					ui.Text(c, modeLabel).FontSize(11.5).FontWeight(700).TextColor(p.Ink).SingleLine()
					ui.Spacer(c)
					ui.Text(c, "↑↓ 选择 · Enter 确认 · Esc 关闭").Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine()
				})

			// Scrollable strictly left-aligned rows (max height <= 236px so total <= 268px)
			ui.Scroll(c).WidthPercent(100).MaxHeight(theme.PickerMaxHeight - 34).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(4, 0).Children(func() {
					for i, item := range snap.PickerItems {
						i := i
						item := item
						active := i == snap.PickerSelected
						row := ui.Row(c.Key("picker-row-"+item.ID)).
							WidthPercent(100).
							Height(38).
							Padding(0, 10, 0, 0).
							Gap(8).
							AlignItems(ui.Center).
							Justify(ui.Start).
							Cursor(ui.CursorPointer)
						if active {
							row.Background(p.SelectedBg)
						} else if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							// 3px Braun orange left accent rail on active row (transparent placeholder on inactive for pixel-exact alignment!)
							railCol := ui.Transparent
							if active {
								railCol = p.Orange
							}
							ui.Box(c).Width(3).Height(38).Background(railCol).Shrink(0)

							// Fixed icon slot (28px)
							ui.Row(c).Width(28).Justify(ui.Center).AlignItems(ui.Center).Shrink(0).Children(func() {
								ic := item.IconName
								if ic == "" {
									ic = "slash"
								}
								icCol := p.Muted
								if active {
									icCol = p.Orange
								}
								svgIcon(c, ic, 15, icCol)
							})

							// Bold monospace command/mention name (left-aligned)
							ui.Text(c, item.Name).
								Font("monospace").
								FontSize(13).
								FontWeight(700).
								TextColor(p.Ink).
								SingleLine().
								Shrink(0)

							// Single-line muted description
							ui.Text(c, item.Description).
								FontSize(12).
								TextColor(p.Muted).
								SingleLine().
								Ellipsis("…").
								Grow(1).
								MinWidth(0)

							// Right category pill
							if item.Category != "" {
								catBg := p.WellBg
								catFg := p.Muted
								if item.Category == "Bot" {
									catBg = p.OrangeSoft
									catFg = p.Orange
								}
								ui.Box(c).
									Padding(2, 7).
									Radius(5).
									Background(catBg).
									Shrink(0).
									Children(func() {
										ui.Text(c, item.Category).
											FontSize(10.5).
											FontWeight(600).
											TextColor(catFg).
											SingleLine()
									})
							}
						})
						if row.Clicked() {
							var next string
							v.store.Update(func(st *state.State) {
								next = st.Picker.ApplyItem(st.Composer.Input, item)
								st.Composer.Input = next
							})
							v.inputBuf = next
							v.lastSyncedStoreInput = next
							v.composerInputHandle.Focus(c)
						}
					}
				})
			})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.store.Update(func(st *state.State) {
				if st.Picker != nil {
					st.Picker.Close()
					st.Picker.DismissedText = st.Composer.Input
				}
			})
		}
	})
}

// renderDraftShelfOverlay draws the project-scoped Draft Shelf popover above composer.
func (v *View) renderDraftShelfOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.draftBtnHandle)
	pid := snap.DraftScope
	if pid == "" {
		pid = projectIDFor(snap.Session, snap.Project)
	}
	projLabel := snap.DraftLabel
	if projLabel == "" {
		projLabel = projectLabelFor(snap.Session, snap.Project)
	}
	title := "草稿箱"
	if projLabel != "" {
		title = "项目草稿箱 · " + projLabel
	}
	hasContent := strings.TrimSpace(snap.Composer.Input) != "" || len(snap.Composer.Attachments) > 0

	winW, _ := c.Size()
	panelW := float32(430)
	if winW > 32 && panelW > winW-32 {
		panelW = winW - 32
	}

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("draft-shelf-popover")).
			Width(panelW).
			MaxHeight(360).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(8)
		} else {
			panel.Absolute().Left(24).Bottom(140)
		}

		panel.Children(func() {
			// Popover header
			ui.Row(c).
				WidthPercent(100).
				Padding(10, 12).
				Gap(8).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					svgIcon(c, "draft-shelf-filled", 15, p.Orange)
					ui.Text(c, title).FontSize(12.5).FontWeight(700).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)

					// "+ 暂存当前草稿" button
					stashNow := theme.Keycap(c, p, hasContent, 24, func() {
						svgIcon(c, "plus", 12, p.Orange)
						ui.Text(c, "暂存当前草稿").FontSize(11).FontWeight(650).TextColor(p.Ink).SingleLine()
					}).Disabled(!hasContent)
					if stashNow.Clicked() && hasContent {
						var res state.DraftActionResult
						v.store.Update(func(st *state.State) {
							res = st.Drafts.ClickStashOrToggleWithSession(pid, snap.Session.Title, st.Composer.Input, st.Composer.Attachments)
							if res.Action == "stashed" {
								st.Composer.Input = res.NextText
								st.Composer.Attachments = res.NextAttachments
								// Keep popover open when stashed from inside the popover so user sees it added!
								st.Drafts.OpenPopover()
								st.Composer.ActivePopover = "draft"
							}
						})
						if res.Action == "stashed" {
							v.inputBuf = res.NextText
							v.lastSyncedStoreInput = res.NextText
							v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
							v.syncDraftShelfAsync(pid)
						}
					}

					if len(snap.Drafts) > 0 {
						clearBtn := ui.Row(c).Padding(2, 6).Radius(5).Cursor(ui.CursorPointer)
						if clearBtn.Hovered() {
							clearBtn.Background(p.RedSoft)
						}
						clearBtn.Children(func() {
							ui.Text(c, "清空").FontSize(11).TextColor(p.Muted).SingleLine()
						})
						if clearBtn.Clicked() {
							v.store.Update(func(st *state.State) {
								st.Drafts.ClearProject(pid)
							})
							v.store.PushToast("已清空项目草稿箱", state.ToastInfo, 2500*time.Millisecond)
							v.syncDraftShelfOpAsync(pid, "clear", "")
						}
					}

					closeBtn := ui.Box(c).Size(22, 22).Radius(6).Center().Cursor(ui.CursorPointer)
					if closeBtn.Hovered() {
						closeBtn.Background(p.CardHover)
					}
					closeBtn.Children(func() { svgIcon(c, "x", 13, p.Muted) })
					if closeBtn.Clicked() {
						v.closeAllPopovers()
					}
				})

			// Subtitle
			ui.Box(c).WidthPercent(100).Padding(6, 12, 2, 12).Children(func() {
				ui.Text(c, "同项目会话共享；恢复时若输入框非空，将自动互换暂存，永不丢字。").
					FontSize(11).
					TextColor(p.Subtle).
					Wrap()
			})

			// Draft items scroll area
			ui.Scroll(c).WidthPercent(100).MaxHeight(260).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6, 10, 10, 10).Gap(7).Children(func() {
					if len(snap.Drafts) == 0 {
						ui.Column(c).
							WidthPercent(100).
							Padding(20, 12).
							AlignItems(ui.Center).
							Gap(6).
							Children(func() {
								svgIcon(c, "draft-shelf", 22, p.Subtle)
								ui.Text(c, "项目草稿箱为空").FontSize(12.5).FontWeight(600).TextColor(p.Muted)
								ui.Text(c, "输入框有内容时，左键「草稿箱」即可一键暂存").FontSize(11.5).TextColor(p.Subtle)
							})
						return
					}

					for _, d := range snap.Drafts {
						d := d
						preview := strings.TrimSpace(d.Text)
						if preview == "" && len(d.Attachments) > 0 {
							names := make([]string, 0, len(d.Attachments))
							for _, a := range d.Attachments {
								names = append(names, a.Attachment.Name)
							}
							preview = "[附件] " + strings.Join(names, "、")
						}
						if preview == "" {
							preview = "（空草稿）"
						}

						card := ui.Column(c.Key("draft-item-"+d.ID)).
							WidthPercent(100).
							Padding(9, 10).
							Gap(6).
							Radius(9).
							Background(p.CardActive).
							Border(1, p.Border)

						card.Children(func() {
							txtEl := ui.Text(c, preview).
								FontSize(12.5).
								LineHeight(1.45).
								TextColor(p.Ink).
								MaxLines(2).
								Ellipsis("…").
								Cursor(ui.CursorPointer)
							if txtEl.DoubleClicked() {
								v.restoreDraft(snap, pid, d.ID)
							}

							ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
								meta := formatCompactDateTime(d.SavedAt)
								if len(d.Attachments) > 0 {
									meta += fmt.Sprintf(" · %d 个附件", len(d.Attachments))
								}
								if d.SourceSessionTitle != "" {
									meta += " · 来自 " + d.SourceSessionTitle
								}
								ui.Text(c, meta).FontSize(11).TextColor(p.Subtle).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)

								restoreBtn := theme.Keycap(c, p, false, 24, func() {
									ui.Text(c, "恢复").FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine()
								}).Label("恢复草稿")
								if restoreBtn.Clicked() {
									v.restoreDraft(snap, pid, d.ID)
								}

								delBtn := ui.Box(c).Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Label("删除草稿")
								if delBtn.Hovered() {
									delBtn.Background(p.RedSoft)
								}
								delBtn.Children(func() { svgIcon(c, "trash", 13, p.Muted) })
								if delBtn.Clicked() {
									v.store.Update(func(st *state.State) {
										st.Drafts.DeleteDraft(pid, d.ID)
									})
									v.store.PushToast("已删除草稿", state.ToastInfo, 2*time.Second)
									v.syncDraftShelfOpAsync(pid, "delete", d.ID)
								}
							})
						})
					}
				})
			})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

func (v *View) restoreDraft(snap viewSnapshot, pid, draftID string) {
	var res state.DraftActionResult
	var ok bool
	v.store.Update(func(st *state.State) {
		res, ok = st.Drafts.RestoreDraftWithSession(pid, draftID, snap.Session.Title, st.Composer.Input, st.Composer.Attachments)
		if ok {
			st.Composer.Input = res.NextText
			st.Composer.Attachments = res.NextAttachments
			st.Composer.ActivePopover = ""
			if st.Picker != nil {
				st.Picker.UpdateFromInput(res.NextText, v.pickerSourcesFromState(st))
			}
		}
	})
	if ok {
		v.inputBuf = res.NextText
		v.lastSyncedStoreInput = res.NextText
		if res.ToastMessage != "" {
			v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
		}
		v.syncDraftShelfOpAsync(pid, "delete", draftID)
	}
}

// renderModelOverlay draws the collapsed Grouped Model Selector popover
// (state.ModelGroup rows with BaseName + 余XX% quota pill — NEVER flat 25-item dump!).
func (v *View) renderModelOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.modelBtnHandle)
	activeGroup := state.FindModelGroup(snap.Composer.ModelGroups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
	query := strings.ToLower(strings.TrimSpace(v.modelSearchBuf))

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("grouped-model-popover")).
			Width(328).
			MaxHeight(380).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(8)
		} else {
			panel.Absolute().Right(24).Bottom(140)
		}

		panel.Children(func() {
			// Header + search input
			ui.Column(c).
				WidthPercent(100).
				Padding(10, 12).
				Gap(8).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "选择模型").FontSize(12.5).FontWeight(700).TextColor(p.Ink).SingleLine()
						ui.Spacer(c)
						refBtn := ui.Box(c).Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Tooltip("刷新模型列表")
						if refBtn.Hovered() {
							refBtn.Background(p.CardHover)
						}
						refBtn.Children(func() { svgIcon(c, "refresh", 13, p.Muted) })
						if refBtn.Clicked() && snap.HasSession {
							go v.fetchSessionMetadataAsync(snap.Session, snap.Agent)
						}
					})
					ui.TextInput(c, &v.modelSearchBuf).
						Placeholder("搜索模型…").
						WidthPercent(100).
						Height(28).
						FontSize(12)
				})

			// Scrollable collapsed ModelGroup rows
			ui.Scroll(c).WidthPercent(100).MaxHeight(288).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6).Gap(2).Children(func() {
					if len(snap.Composer.ModelGroups) == 0 {
						ui.Box(c).Padding(16, 10).Center().Children(func() {
							ui.Text(c, "暂无可选模型").FontSize(12).TextColor(p.Muted)
						})
						return
					}

					shown := 0
					for _, g := range snap.Composer.ModelGroups {
						g := g
						if query != "" &&
							!strings.Contains(strings.ToLower(g.BaseName), query) &&
							!strings.Contains(strings.ToLower(g.BaseModel), query) {
							continue
						}
						shown++
						selected := activeGroup != nil && activeGroup.Key == g.Key

						row := ui.Row(c.Key("model-group-"+g.Key)).
							WidthPercent(100).
							Height(38).
							Padding(0, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Cursor(ui.CursorPointer)
						if selected {
							row.Background(p.SelectedBg)
						} else if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							ui.Text(c, g.BaseName).
								FontSize(13).
								FontWeight(600).
								TextColor(p.Ink).
								SingleLine().
								Ellipsis("…").
								Grow(1).
								MinWidth(0)

							// Quota badge ("余82%" / "已耗尽")
							if g.QuotaLabel != "" {
								qBg, qFg := p.EmeraldSoft, p.Emerald
								switch g.QuotaStatus {
								case "tight":
									qBg, qFg = p.AmberSoft, p.Amber
								case "exhausted":
									qBg, qFg = p.RedSoft, p.Red
								}
								ui.Box(c).Padding(2, 7).Radius(99).Background(qBg).Shrink(0).Children(func() {
									ui.Text(c, g.QuotaLabel).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(qFg).SingleLine()
								})
							}

							if selected {
								svgIcon(c, "check", 15, p.Orange)
							}
						})
						if row.Clicked() {
							v.selectModelGroup(snap, g)
						}
					}

					if shown == 0 {
						ui.Box(c).Padding(16, 10).Center().Children(func() {
							ui.Text(c, "没有匹配的模型").FontSize(12).TextColor(p.Muted)
						})
					}
				})
			})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

// renderEffortOverlay draws the dedicated Braun ET66 Reasoning Effort slider & segmented picker
// (inspired by examples/effort-slider: smooth cubic-bezier easing track, tick marks,
// theme.EffortColor gradient fill, plus tactile segmented quick-pick buttons).
func (v *View) renderEffortOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	efforts := v.activeEffortOptions(snap)
	if len(efforts) <= 1 {
		v.closeAllPopovers()
		return
	}
	anchor := c.Resolve(v.effortBtnHandle)

	curEff := v.effectiveEffort(snap)
	curIdx := 0
	for i, opt := range efforts {
		if opt.Value == curEff {
			curIdx = i
			break
		}
	}
	if !v.effortInitialized {
		v.effortTarget = curIdx
		v.effortFrom = float64(curIdx)
		v.effortSliderVal = float64(curIdx)
		v.effortInitialized = true
	} else if !v.effortHolding && v.effortTarget != curIdx {
		v.effortFrom = float64(v.effortTarget)
		v.effortTarget = curIdx
		v.effortMovedAt = c.Now()
		v.effortSliderVal = float64(curIdx)
	}

	maxIdx := len(efforts) - 1
	activeOpt := efforts[curIdx]
	activeCol := theme.EffortColor(activeOpt.Value)

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("effort-slider-popover")).
			Width(276).
			Padding(14).
			Gap(12).
			Radius(14).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.24))

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(8)
		} else {
			panel.Absolute().Right(24).Bottom(140)
		}

		panel.Children(func() {
			// Header: Bolt icon + "推理强度" + colored current level pill
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(7).Children(func() {
				svgIcon(c, "bolt", 15, activeCol)
				ui.Text(c, "思考与推理强度").FontSize(12.5).FontWeight(700).TextColor(p.Ink).SingleLine()
				ui.Spacer(c)
				ui.Box(c).Padding(2, 8).Radius(99).Background(activeCol.Alpha(0.16)).Children(func() {
					ui.Text(c, activeOpt.Label).FontSize(11.5).FontWeight(700).TextColor(activeCol).SingleLine()
				})
			})

			// Axis labels
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "更快响应").FontSize(11).TextColor(p.Subtle)
				ui.Spacer(c)
				ui.Text(c, "更深推理").FontSize(11).TextColor(p.Subtle)
			})

			// Custom GPU-drawn Braun ET66 slider track + interactive SliderBase overlay
			trackHost := ui.Box(c).WidthPercent(100).Height(30)
			trackHost.Children(func() {
				ui.Box(c).Fill().Draw(func(painter *ui.Painter, r ui.Rect) {
					now := painter.Now()
					pos := float64(v.effortTarget)
					if v.effortHolding {
						pos = v.effortHeld
					} else if !v.effortMovedAt.IsZero() {
						const animDur = 240 * time.Millisecond
						k := float64(now.Sub(v.effortMovedAt)) / float64(animDur)
						if k < 1 {
							// Smooth easeOutCubic (zero overshoot)
							e := 1 - math.Pow(1-max(0, k), 3)
							pos = v.effortFrom + (float64(v.effortTarget)-v.effortFrom)*e
							painter.AnimationFrame()
						}
					}

					trackH := float32(14)
					ty := r.Y + (r.H-trackH)/2
					padX := float32(10)
					spanW := max(1, r.W-padX*2)

					// Recessed Braun trough
					painter.Fill(ui.Rect{X: r.X, Y: ty, W: r.W, H: trackH}, p.WellBg, trackH/2)

					// Colored fill up to thumb
					ratio := float32(pos / float64(max(1, maxIdx)))
					thumbX := r.X + padX + spanW*ratio
					fillW := max(trackH, thumbX-r.X+4)
					painter.Fill(ui.Rect{X: r.X, Y: ty, W: min(r.W, fillW), H: trackH}, activeCol.Alpha(0.85), trackH/2)

					// Tick dots along track
					for i := 0; i <= maxIdx; i++ {
						tx := r.X + padX + spanW*float32(i)/float32(max(1, maxIdx))
						dotCol := p.Subtle.Alpha(0.5)
						if float64(i) <= pos+0.05 {
							dotCol = ui.Hex("#FFFFFF").Alpha(0.75)
						}
						painter.Fill(ui.Rect{X: tx - 2, Y: r.Y + r.H/2 - 2, W: 4, H: 4}, dotCol, 2)
					}

					// Tactile Braun thumb knob
					thumbR := float32(10.5)
					thumbRect := ui.Rect{X: thumbX - thumbR, Y: r.Y + r.H/2 - thumbR, W: thumbR * 2, H: thumbR * 2}
					painter.Shadow(thumbRect, thumbR, 0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.25))
					painter.Fill(thumbRect, p.CardBg, thumbR)
					painter.Stroke(thumbRect, activeCol, thumbR, 2.2)
				})

				sb := ui.SliderBase(c, &v.effortSliderVal, 0, float64(maxIdx)).
					Step(1).
					FocusRing(false).
					Fill().
					PaddingX(10).
					Label("思考强度滑块")
				if sb.Changed() && !v.effortHolding {
					idx := int(math.Round(v.effortSliderVal))
					if idx >= 0 && idx < len(efforts) && idx != curIdx {
						v.effortFrom = float64(curIdx)
						v.effortTarget = idx
						v.effortMovedAt = c.Now()
						v.selectEffort(snap, efforts[idx].Value)
					}
				}
				if _, _, held := sb.Dragged(); held {
					px, _, _ := sb.PointerPosition()
					bw := sb.Bounds().W
					if bw > 20 {
						frac := float64(px-10) / float64(bw-20)
						frac = min(max(frac, 0), 1)
						v.effortHolding = true
						v.effortHeld = frac * float64(maxIdx)
						nearest := int(math.Round(v.effortHeld))
						if nearest >= 0 && nearest < len(efforts) && nearest != v.effortTarget {
							v.effortTarget = nearest
							v.effortSliderVal = float64(nearest)
							v.selectEffort(snap, efforts[nearest].Value)
						}
					}
				} else if v.effortHolding {
					v.effortHolding = false
					v.effortFrom = v.effortHeld
					v.effortMovedAt = c.Now()
				}
			})

			// Segmented quick-pick buttons ("低 | 中 | 高 | 超高")
			ui.Row(c).
				WidthPercent(100).
				Padding(3).
				Gap(3).
				Radius(9).
				Background(p.WellBg).
				Children(func() {
					for i, opt := range efforts {
						i := i
						opt := opt
						selected := i == curIdx
						seg := ui.Row(c.Key("effort-seg-"+opt.Value)).
							Grow(1).
							Height(28).
							Justify(ui.Center).
							AlignItems(ui.Center).
							Radius(7).
							Cursor(ui.CursorPointer)
						if selected {
							seg.Background(p.CardBg).Border(1, theme.EffortColor(opt.Value))
						} else if seg.Hovered() {
							seg.Background(p.CardHover)
						}
						seg.Children(func() {
							col := p.Muted
							if selected {
								col = p.Ink
							}
							ui.Text(c, opt.Label).FontSize(12).FontWeight(650).TextColor(col).SingleLine()
						})
						if seg.Clicked() {
							v.effortFrom = float64(curIdx)
							v.effortTarget = i
							v.effortMovedAt = c.Now()
							v.effortSliderVal = float64(i)
							v.selectEffort(snap, opt.Value)
						}
					}
				})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

func (v *View) renderWorktreeOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.worktreeBtnHandle)
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("worktree-popover")).
			Width(320).
			MaxHeight(300).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.22)).
			Clip()

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(8)
		} else {
			panel.Absolute().Left(24).Bottom(140)
		}

		panel.Children(func() {
			ui.Row(c).WidthPercent(100).Padding(9, 12).AlignItems(ui.Center).Background(p.CardActive).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				svgIcon(c, "git-branch", 14, p.Orange)
				ui.Text(c, "工作树与分支").FontSize(12.5).FontWeight(700).TextColor(p.Ink).MarginLeft(6)
			})
			ui.Scroll(c).WidthPercent(100).MaxHeight(250).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6).Gap(2).Children(func() {
					if len(snap.Worktrees) == 0 && len(snap.GitStatus.Branches) == 0 {
						ui.Box(c).Padding(14).Center().Children(func() {
							ui.Text(c, "当前工作区暂无其他分支或工作树").FontSize(12).TextColor(p.Muted)
						})
						return
					}
					for _, wt := range snap.Worktrees {
						wt := wt
						active := wt.IsCurrent || sameWorkspace(wt.Path, snap.Composer.WorktreePath)
						row := ui.Row(c.Key("wt-"+wt.Path)).
							WidthPercent(100).
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Cursor(ui.CursorPointer)
						if active {
							row.Background(p.SelectedBg)
						} else if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							svgIcon(c, "git-branch", 13.5, p.Muted)
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								br := wt.Branch
								if br == "" {
									br = wt.Head
								}
								ui.Text(c, br).Font("monospace").FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
								ui.Text(c, wt.Path).FontSize(11).TextColor(p.Subtle).SingleLine().Ellipsis("…")
							})
							if wt.IsMain {
								ui.Box(c).Padding(1, 5).Radius(4).Background(p.WellBg).Children(func() {
									ui.Text(c, "main").Font("monospace").FontSize(10).TextColor(p.Muted)
								})
							}
							if active {
								svgIcon(c, "check", 14, p.Orange)
							}
						})
						if row.Clicked() {
							v.store.Update(func(st *state.State) {
								st.Composer.WorktreePath = wt.Path
								st.Composer.WorktreeBranch = wt.Branch
								st.Composer.ActivePopover = ""
							})
							v.store.PushToast("已切换工作树："+wt.Branch, state.ToastSuccess, 2500*time.Millisecond)
							if v.client != nil && snap.HasSession {
								go func(sid, aid, wp string) {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if _, err := v.client.SwitchWorktree(ctx, sid, aid, wp); err != nil {
										v.store.PushToast("切换工作树失败："+err.Error(), state.ToastError, 3*time.Second)
										v.invalidate()
									}
								}(snap.Session.ID, snap.Session.AgentID, wt.Path)
							}
						}
					}
					for _, br := range snap.GitStatus.Branches {
						br := br
						active := br == snap.GitStatus.EffectiveBranch()
						row := ui.Row(c.Key("br-"+br)).WidthPercent(100).Padding(6, 10).Gap(8).AlignItems(ui.Center).Radius(8).Cursor(ui.CursorPointer)
						if active {
							row.Background(p.SelectedBg)
						} else if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							svgIcon(c, "git-commit", 13, p.Muted)
							ui.Text(c, br).Font("monospace").FontSize(12).TextColor(p.Ink).Grow(1).SingleLine().Ellipsis("…")
							if active {
								svgIcon(c, "check", 14, p.Orange)
							}
						})
						if row.Clicked() {
							v.store.Update(func(st *state.State) {
								st.Composer.WorktreeBranch = br
								st.Composer.ActivePopover = ""
							})
							if v.client != nil && snap.HasSession {
								go func(ws, sid, cid, branch string) {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if err := v.client.SwitchGitBranch(ctx, ws, sid, cid, branch, false); err != nil {
										v.store.PushToast("切换分支失败："+err.Error(), state.ToastError, 3*time.Second)
										v.invalidate()
									}
								}(snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID, br)
							}
						}
					}
				})
			})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

func (v *View) renderSiblingsOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.siblingsBtnHandle)
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("siblings-popover")).
			Width(320).
			MaxHeight(300).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.22)).
			Clip()

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(8)
		} else {
			panel.Absolute().Left(120).Bottom(140)
		}

		panel.Children(func() {
			ui.Row(c).WidthPercent(100).Padding(9, 12).AlignItems(ui.Center).Background(p.CardActive).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
				svgIcon(c, "layers", 14, p.Orange)
				ui.Text(c, fmt.Sprintf("同项目会话 (%d)", len(snap.Siblings))).FontSize(12.5).FontWeight(700).TextColor(p.Ink).MarginLeft(6)
			})
			ui.Scroll(c).WidthPercent(100).MaxHeight(250).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6).Gap(2).Children(func() {
					for _, s := range snap.Siblings {
						s := s
						active := s.Key() == snap.SessionKey
						row := ui.Row(c.Key("sib-"+s.Key())).
							WidthPercent(100).
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Cursor(ui.CursorPointer)
						if active {
							row.Background(p.SelectedBg)
						} else if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							dotCol := p.Emerald
							switch s.Status {
							case "running":
								dotCol = p.Blue
							case "waiting_approval":
								dotCol = p.Amber
							case "error":
								dotCol = p.Red
							}
							theme.StatusDot(c, dotCol, 6)
							title := strings.TrimSpace(s.Title)
							if title == "" {
								title = s.ID
							}
							ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
							if active {
								svgIcon(c, "check", 14, p.Orange)
							}
						})
						if row.Clicked() {
							v.closeAllPopovers()
							v.selectSession(s.AgentID, s.ID)
						}
					}
				})
			})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

func (v *View) renderApprovalModeOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	anchor := c.Resolve(v.approvalBtnHandle)
	modes := []struct {
		id    string
		icon  string
		title string
		desc  string
		col   ui.Color
	}{
		{"auto", "approval-auto", "自动审批", "常规读写与安全命令自动放行，危险操作请求确认", p.Emerald},
		{"manual", "approval-strict", "手动确认", "每次命令或文件修改均需要人工点击批准", p.Amber},
		{"full_access", "approval-full", "完全访问", "完全自主执行，跳过工具审批拦截", p.Orange},
	}

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("approval-mode-popover")).
			Width(296).
			Padding(6).
			Gap(3).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 12, 30, -4, ui.RGBA(0, 0, 0, 0.22))

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(8)
		} else {
			panel.Absolute().Left(64).Bottom(140)
		}

		panel.Children(func() {
			for _, m := range modes {
				m := m
				active := snap.Composer.ApprovalMode == m.id || (snap.Composer.ApprovalMode == "" && m.id == "auto")
				row := ui.Row(c.Key("ap-opt-"+m.id)).
					WidthPercent(100).
					Padding(8, 10).
					Gap(9).
					AlignItems(ui.Center).
					Radius(8).
					Cursor(ui.CursorPointer)
				if active {
					row.Background(p.SelectedBg)
				} else if row.Hovered() {
					row.Background(p.CardHover)
				}
				row.Children(func() {
					svgIcon(c, m.icon, 16, m.col)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, m.title).FontSize(12.5).FontWeight(650).TextColor(p.Ink)
						ui.Text(c, m.desc).FontSize(11).TextColor(p.Muted).Wrap()
					})
					if active {
						svgIcon(c, "check", 14, p.Orange)
					}
				})
				if row.Clicked() {
					v.store.Update(func(st *state.State) {
						st.Composer.ApprovalMode = m.id
						st.Composer.ActivePopover = ""
					})
					v.store.PushToast("审批策略："+m.title, state.ToastInfo, 2500*time.Millisecond)
					if v.client != nil && snap.HasSession {
						go func(sid, aid, mode string) {
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							defer cancel()
							if err := v.client.SetSessionApprovalMode(ctx, sid, aid, mode); err != nil {
								v.store.PushToast("审批策略同步失败："+err.Error(), state.ToastWarning, 3*time.Second)
								v.invalidate()
							}
						}(snap.Session.ID, snap.Session.AgentID, m.id)
					}
				}
			}
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			v.closeAllPopovers()
		}
	})
}

// renderToastOverlay draws Main-window store.Toasts on ui.Overlay floating at top-right (zero layout shift!).
// Suppressed when hosted inside Workbench so main-window toasts pop exclusively from the Dynamic Island.
func (v *View) renderToastOverlay(c *ui.Context, p theme.Palette, snap viewSnapshot) {
	if v.suppressMainToasts {
		return
	}
	now := c.Now()
	toasts := state.FilterToastsForWindow(snap.Toasts, state.ToastWindowMain)
	if len(toasts) == 0 {
		return
	}
	if removed := v.store.PruneExpiredToasts(now); removed > 0 {
		toasts = state.FilterToastsForWindow(v.snapshot().Toasts, state.ToastWindowMain)
		if len(toasts) == 0 {
			return
		}
	}

	// Schedule next prune wake-up for the soonest-expiring toast.
	var soonest time.Duration
	for _, t := range toasts {
		if !t.ExpiresAt.IsZero() {
			rem := t.ExpiresAt.Sub(now)
			if rem > 0 && (soonest == 0 || rem < soonest) {
				soonest = rem
			}
		}
	}
	if soonest > 0 {
		if soonest > 30*time.Second {
			soonest = 30 * time.Second
		}
		c.After(soonest)
	}

	ui.Overlay(c, func() {
		ui.Column(c.Key("floating-toast-stack")).
			Absolute().
			Top(theme.ChatHeaderHeight + 12).
			Right(20).
			Gap(8).
			AlignItems(ui.End).
			Children(func() {
				for _, t := range toasts {
					t := t
					iconName := "info"
					accent := p.Blue
					switch t.Kind {
					case state.ToastSuccess:
						iconName = "check-circle"
						accent = p.Emerald
					case state.ToastWarning:
						iconName = "alert-triangle"
						accent = p.Amber
					case state.ToastError:
						iconName = "x-circle"
						accent = p.Red
					}
					toastEl := ui.Row(c.Key("toast-"+t.ID)).
						MaxWidth(380).
						Padding(9, 12).
						Gap(8).
						AlignItems(ui.Center).
						Radius(10).
						Background(p.ToastBg).
						Border(1, p.BorderStrong).
						Shadow(0, 8, 22, -4, ui.RGBA(0, 0, 0, 0.28))

					toastEl.Children(func() {
						svgIcon(c, iconName, 15, accent)
						ui.Text(c, t.Message).
							FontSize(12.5).
							FontWeight(550).
							TextColor(p.ToastInk).
							Wrap().
							Shrink(1)
						dismiss := ui.Box(c).Size(18, 18).Radius(4).Center().Cursor(ui.CursorPointer).Label("关闭提示")
						dismiss.Children(func() { svgIcon(c, "x", 11.5, p.LCDMuted) })
						if dismiss.Clicked() {
							v.store.DismissToast(t.ID)
						}
					})
				}
			})
	})
}
