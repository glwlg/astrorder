package chat

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderAnchoredPopover renders an overlay panel attached to anchor when anchor.Valid(),
// or falls back to an absolute-positioned ui.Overlay panel otherwise.
func renderAnchoredPopover(
	anchor ui.Element,
	place ui.Placement,
	fallbackPos style.Attr,
	panelKey string,
	panelStyle style.Attr,
	onDismiss func(),
	buildContent func(),
) {
	if anchor.Valid() {
		ui.AttachTo(anchor, place, func(panel ui.Element) {
			panel.Key(panelKey).
				Style(panelStyle).
				OnPressOutside(onDismiss).
				OverlayShortcut(0, ui.KeyEscape, onDismiss)
			buildContent()
		})
		return
	}
	ui.Overlay(func() {
		panel := ui.Column().Key(panelKey).
			Style(style.Position(style.Absolute), fallbackPos, panelStyle).
			OnPressOutside(onDismiss).
			OverlayShortcut(0, ui.KeyEscape, onDismiss)
		panel.Children(buildContent)
	})
}

// renderAllOverlays mounts independent reactive overlay zones for the Slash/Mention/Skill
// picker, active Composer popovers, SQL execution confirmation modals, and zero-shift toasts.
func (v *View) renderAllOverlays() {
	c := ui.Current()

	// 1. Slash `/`, Mention `@`, and Skill Picker Popover (flush above composer)
	ui.Dynamic(func() {
		_ = v.store.ComposerSig().Get()
		dark := v.store.DarkSig().Get()
		v.overlaysRev.Track()
		winSz := c.Size().Get()
		snap := v.snapshot()
		if !snap.PickerOpen || len(snap.PickerItems) == 0 {
			return
		}
		v.renderPickerOverlay(theme.For(dark), snap, winSz.Width)
	})

	// 2. Active Composer Popover (Draft Shelf / Grouped Model / Dedicated Effort / Worktree / Siblings / Approval).
	// Keyed via ui.DynamicOn by active popover kind so Model search TextInput and Effort SliderBase stay mounted!
	ui.DynamicOn(func() string {
		_ = v.store.ComposerSig().Get()
		_ = v.store.DraftsSig().Get()
		v.overlaysRev.Track()
		snap := v.snapshotPtr()
		switch {
		case snap.DraftOpen || snap.Composer.ActivePopover == "draft":
			return "draft"
		case snap.Composer.ActivePopover == "model":
			return "model"
		case snap.Composer.ActivePopover == "effort":
			return "effort"
		case snap.Composer.ActivePopover == "worktree":
			return "worktree"
		case snap.Composer.ActivePopover == "siblings":
			return "siblings"
		case snap.Composer.ActivePopover == "approval":
			return "approval"
		default:
			return ""
		}
	}, func(kind string) {
		switch kind {
		case "draft":
			v.renderDraftShelfOverlayHost(c)
		case "model":
			v.renderModelOverlayHost()
		case "effort":
			v.renderEffortOverlayHost(c)
		case "worktree":
			v.renderWorktreeOverlayHost()
		case "siblings":
			v.renderSiblingsOverlayHost()
		case "approval":
			v.renderApprovalModeOverlayHost()
		}
	})

	// 3. Centered SQL Execution Confirmation Modals (SqlBatchConfirmModal & SqlExecuteConfirmModal)
	ui.Dynamic(func() {
		v.linkagesRev.Track()
		dark := v.store.DarkSig().Get()
		_ = c.Size().Get()
		snap := v.snapshot()
		v.renderSQLConfirmModals(theme.For(dark), snap)
	})

	// 3b. Ask-WebAI message menu popover (CHAT-P0-06)
	ui.Dynamic(func() {
		v.overlaysRev.Track()
		dark := v.store.DarkSig().Get()
		v.renderAskWebAIMenuOverlay(theme.For(dark))
	})

	// 3c. Fork Session confirmation dialog (CHAT-P0-02)
	ui.Dynamic(func() {
		v.overlaysRev.Track()
		dark := v.store.DarkSig().Get()
		v.renderForkConfirmModal(theme.For(dark))
	})

	// 3d. Multi-Agent Parallel Review modal (CHAT-P1-04)
	ui.Dynamic(func() {
		_ = v.store.ActiveSessionSig().Get()
		_ = v.store.ComposerSig().Get()
		v.overlaysRev.Track()
		dark := v.store.DarkSig().Get()
		v.renderMultiReviewModal(theme.For(dark), v.snapshot())
	})

	// 3e. Worktree Main Sync & Conflict Resolution modal (CHAT-P1-21)
	ui.Dynamic(func() {
		_ = v.store.ActiveSessionSig().Get()
		v.overlaysRev.Track()
		dark := v.store.DarkSig().Get()
		v.renderWorktreeSyncModal(theme.For(dark), v.snapshot())
	})

	// 4. Zero-Shift Floating Overlay Toasts
	ui.Dynamic(func() {
		_ = v.store.ToastsSig().Get()
		dark := v.store.DarkSig().Get()
		v.localRev.Track()
		snap := v.snapshot()
		v.renderToastOverlay(theme.For(dark), snap)
	})
}

// renderPickerOverlay draws the redesigned Braun `/` Command, `@` Mention & Skill Picker:
//   - Anchored flush above composer, max height 268px
//   - Strictly LEFT-ALIGNED rows:
//     [3px Braun orange left accent rail] [fixed 28px icon slot] [bold mono name] [single-line muted description] [right category pill]
func (v *View) renderPickerOverlay(p theme.Palette, snap viewSnapshot, winW float32) {
	panelW := float32(640)
	if v.composerEl.Valid() {
		if sz := v.composerEl.Size().Get(); sz.Width > 0 {
			panelW = min(sz.Width, 740)
		} else if b := v.composerEl.Bounds(); b.W > 0 {
			panelW = min(b.W, 740)
		}
	} else if winW > 64 {
		panelW = min(winW-48, 640)
	}

	panelStyle := style.Of(
		style.Width(panelW),
		style.MaxHeight(theme.PickerMaxHeight),
		style.Radius(12),
		style.Background(p.CardBg),
		style.BorderWidth(1),
		style.BorderColor(p.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -4, Color: style.RGBA(0, 0, 0, 0.22)}),
		style.Overflow(style.Clip),
	)

	dismiss := func() {
		v.store.Update(func(st *state.State) {
			if st.Picker != nil {
				st.Picker.Close()
				st.Picker.DismissedText = st.Composer.Input
			}
		})
	}

	renderAnchoredPopover(
		v.composerEl,
		ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 6},
		style.Of(style.Left(24), style.Bottom(140)),
		"braun-picker-popover",
		panelStyle,
		dismiss,
		func() {
			// Compact Braun header bar
			modeLabel := "命令面板 · /"
			switch snap.PickerMode {
			case state.PickerMention:
				modeLabel = "提及与文件 · @"
			case state.PickerSkill:
				modeLabel = "技能与系统能力"
			}
			ui.Row().
				Style(style.Width(style.Percent(100)), style.Height(32), style.Padding(0, 12), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Text(modeLabel).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
					ui.Spacer()
					ui.Text("↑↓ 选择 · Enter 确认 · Esc 关闭").Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
				})

			// Scrollable strictly left-aligned rows (max height <= 236px so total <= 268px)
			ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(theme.PickerMaxHeight-34)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(4, 0)).Children(func() {
					for i, item := range snap.PickerItems {
						i := i
						item := item
						active := i == snap.PickerSelected
						rowStyle := style.Of(
							style.Width(style.Percent(100)),
							style.Height(38),
							style.Padding(0, 10, 0, 0),
							style.Gap(8),
							style.Align(style.Center),
							style.Justify(style.Start),
							style.Cursor(style.CursorPointer),
						)
						if active {
							rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
						} else {
							rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
						}
						row := ui.Row().Key("picker-row-" + item.ID).Style(rowStyle)
						row.Children(func() {
							// 3px Braun orange left accent rail on active row (transparent placeholder on inactive for pixel-exact alignment!)
							railCol := style.Transparent
							if active {
								railCol = p.Orange
							}
							ui.Box().Style(style.Width(3), style.Height(38), style.Background(railCol), style.NoShrink(true))

							// Fixed icon slot (28px)
							ui.Row().Style(style.Width(28), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								ic := item.IconName
								if ic == "" {
									ic = "slash"
								}
								icCol := p.Muted
								if active {
									icCol = p.Orange
								}
								svgIcon(ic, 15, icCol)
							})

							// Bold monospace command/mention name (left-aligned)
							ui.Text(item.Name).
								Style(style.Font("monospace"), style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.NoShrink(true))

							// Single-line muted description
							ui.Text(item.Description).
								Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

							// Right category pill
							if item.Category != "" {
								catBg := p.WellBg
								catFg := p.Muted
								if item.Category == "Bot" {
									catBg = p.OrangeSoft
									catFg = p.Orange
								}
								ui.Box().
									Style(style.Padding(2, 7), style.Radius(5), style.Background(catBg), style.NoShrink(true)).
									Children(func() {
										ui.Text(item.Category).
											Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(catFg), style.SingleLine(true))
									})
							}
						})
						row.OnClick(func() {
							var next string
							v.store.Update(func(st *state.State) {
								next = st.Picker.ApplyItem(st.Composer.Input, item)
								st.Composer.Input = next
							})
							v.setComposerInputText(next)
							v.focusComposerInput()
						})
					}
				})
			})
		},
	)
}

// renderDraftShelfOverlayHost draws the project-scoped Draft Shelf popover above composer.
func (v *View) renderDraftShelfOverlayHost(c *ui.Context) {
	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Dynamic(func() style.Attr {
			winW := c.Size().Get().Width
			panelW := float32(430)
			if winW > 32 && panelW > winW-32 {
				panelW = winW - 32
			}
			return style.Width(panelW)
		}),
		style.MaxHeight(360),
		style.Radius(12),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
		style.Overflow(style.Clip),
	)

	renderAnchoredPopover(
		v.draftBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8},
		style.Of(style.Left(24), style.Bottom(140)),
		"draft-shelf-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			ui.Dynamic(func() {
				_ = v.store.DraftsSig().Get()
				_ = v.store.ComposerSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.overlaysRev.Track()
				snap := v.snapshot()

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
				hasContent := strings.TrimSpace(snap.Composer.Input) != "" || len(snap.Composer.Attachments) > 0 || len(snap.Composer.SessionRefs) > 0

				// Popover header
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						svgIcon("draft-shelf-filled", 15, p.Orange)
						ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

						// "+ 暂存当前草稿" button
						stashNow := theme.Keycap(p, hasContent, 24, func() {
							svgIcon("plus", 12, p.Orange)
							ui.Text("暂存当前草稿").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						}).Disabled(!hasContent)
						stashNow.OnClick(func() {
							if !hasContent {
								return
							}
							var res state.DraftActionResult
							v.store.Update(func(st *state.State) {
								res = st.Drafts.ClickStashOrToggleWithRefs(pid, snap.Session.Title, st.Composer.Input, st.Composer.Attachments, st.Composer.SessionRefs)
								if res.Action == "stashed" {
									st.Composer.Input = res.NextText
									st.Composer.Attachments = res.NextAttachments
									st.Composer.SessionRefs = res.NextSessionRefs
									// Keep popover open when stashed from inside the popover so user sees it added!
									st.Drafts.OpenPopover()
									st.Composer.ActivePopover = "draft"
								}
							})
							if res.Action == "stashed" {
								v.setComposerInputText(res.NextText)
								v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
								v.syncDraftShelfAsync(pid)
							}
						})

						if len(snap.Drafts) > 0 {
							clearBtn := ui.Row().Style(
								style.Padding(2, 6),
								style.Radius(5),
								style.Hover(style.Background(p.RedSoft)),
								style.Cursor(style.CursorPointer),
							)
							clearBtn.Children(func() {
								ui.Text("清空").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
							})
							clearBtn.OnClick(func() {
								v.store.Update(func(st *state.State) {
									st.Drafts.ClearProject(pid)
								})
								v.store.PushToast("已清空项目草稿箱", state.ToastInfo, 2500*time.Millisecond)
								v.syncDraftShelfOpAsync(pid, "clear", "")
							})
						}

						closeBtn := ui.Box().Style(
							style.Width(22),
							style.Height(22),
							style.Radius(6),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Hover(style.Background(p.CardHover)),
							style.Cursor(style.CursorPointer),
						)
						closeBtn.Children(func() { svgIcon("x", 13, p.Muted) })
						closeBtn.OnClick(func() {
							v.closeAllPopovers()
						})
					})

				// Subtitle
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(6, 12, 2, 12)).Children(func() {
					ui.Text("同项目会话共享；恢复时若输入框非空，将自动互换暂存，永不丢字。").
						Style(style.FontSize(11), style.TextColor(p.Subtle))
				})

				// Draft items scroll area
				ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(260)).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6, 10, 10, 10), style.Gap(7)).Children(func() {
						if len(snap.Drafts) == 0 {
							ui.Column().
								Style(style.Width(style.Percent(100)), style.Padding(20, 12), style.Align(style.Center), style.Gap(6)).
								Children(func() {
									svgIcon("draft-shelf", 22, p.Subtle)
									ui.Text("项目草稿箱为空").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Muted))
									ui.Text("输入框有内容时，左键「草稿箱」即可一键暂存").Style(style.FontSize(11.5), style.TextColor(p.Subtle))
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
							if preview == "" && len(d.SessionRefs) > 0 {
								titles := make([]string, 0, len(d.SessionRefs))
								for _, sr := range d.SessionRefs {
									t := strings.TrimSpace(sr.Title)
									if t == "" {
										t = sr.Key
									}
									titles = append(titles, t)
								}
								preview = "[会话引用] " + strings.Join(titles, "、")
							}
							if preview == "" {
								preview = "（空草稿）"
							}

							card := ui.Column().Key("draft-item-"+d.ID).
								Style(style.Width(style.Percent(100)), style.Padding(9, 10), style.Gap(6), style.Radius(9), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border))

							card.Children(func() {
								txtEl := ui.Text(preview).
									Style(style.FontSize(12.5), style.LineHeight(1.45), style.TextColor(p.Ink), style.MaxLines(2), style.Ellipsis("…"), style.Cursor(style.CursorPointer))
								txtEl.OnPointer(func(ev ui.PointerEvent) {
									if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
										v.restoreDraft(snap, pid, d.ID)
									}
								})

								ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
									meta := formatCompactDateTime(d.SavedAt)
									if len(d.Attachments) > 0 {
										meta += fmt.Sprintf(" · %d 个附件", len(d.Attachments))
									}
									if len(d.SessionRefs) > 0 {
										meta += fmt.Sprintf(" · %d 个会话引用", len(d.SessionRefs))
									}
									if d.SourceSessionTitle != "" {
										meta += " · 来自 " + d.SourceSessionTitle
									}
									ui.Text(meta).Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

									restoreBtn := theme.Keycap(p, false, 24, func() {
										ui.Text("恢复").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
									}).Label("恢复草稿")
									restoreBtn.OnClick(func() {
										v.restoreDraft(snap, pid, d.ID)
									})

									delBtn := ui.Box().
										Style(
											style.Width(24),
											style.Height(24),
											style.Radius(6),
											style.Align(style.Center),
											style.Justify(style.Center),
											style.Hover(style.Background(p.RedSoft)),
											style.Cursor(style.CursorPointer),
										).
										Label("删除草稿")
									delBtn.Children(func() { svgIcon("trash", 13, p.Muted) })
									delBtn.OnClick(func() {
										v.store.Update(func(st *state.State) {
											st.Drafts.DeleteDraft(pid, d.ID)
										})
										v.store.PushToast("已删除草稿", state.ToastInfo, 2*time.Second)
										v.syncDraftShelfOpAsync(pid, "delete", d.ID)
									})
								})
							})
						}
					})
				})
			})
		},
	)
}

func (v *View) restoreDraft(snap viewSnapshot, pid, draftID string) {
	var res state.DraftActionResult
	var ok bool
	v.store.Update(func(st *state.State) {
		res, ok = st.Drafts.RestoreDraftWithRefs(pid, draftID, snap.Session.Title, st.Composer.Input, st.Composer.Attachments, st.Composer.SessionRefs)
		if ok {
			st.Composer.Input = res.NextText
			st.Composer.Attachments = res.NextAttachments
			st.Composer.SessionRefs = res.NextSessionRefs
			st.Composer.ActivePopover = ""
			if st.Picker != nil {
				st.Picker.UpdateFromInput(res.NextText, v.pickerSourcesFromState(st))
			}
		}
	})
	if ok {
		v.setComposerInputText(res.NextText)
		if res.ToastMessage != "" {
			v.store.PushToast(res.ToastMessage, state.ToastSuccess, 3*time.Second)
		}
		v.syncDraftShelfOpAsync(pid, "delete", draftID)
	}
}

// renderModelOverlayHost draws the collapsed Grouped Model Selector popover
// (state.ModelGroup rows with BaseName + 余XX% quota pill — NEVER flat 25-item dump!).
// The search TextInput stays mounted for the entire lifetime of the popover while only
// the filtered list below it re-runs on v.modelSearchSig / ComposerSig updates.
func (v *View) renderModelOverlayHost() {
	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Width(328),
		style.MaxHeight(380),
		style.Radius(12),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
		style.Overflow(style.Clip),
	)

	renderAnchoredPopover(
		v.modelBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.End, Offset: 8},
		style.Of(style.Right(24), style.Bottom(140)),
		"grouped-model-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			// Header + persistent search input (NEVER unmounted while typing!)
			ui.Column().
				Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Background(ap.CardActive), style.BorderColor(ap.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Text("选择模型").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(ap.Ink), style.SingleLine(true))
						ui.Dynamic(func() {
							_ = v.store.ComposerSig().Get()
							p := theme.For(v.store.DarkSig().Get())
							snap := v.snapshotPtr()
							if snap.Composer.ModelDeferred {
								ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(p.AmberSoft), style.NoShrink(true)).Children(func() {
									ui.Text("下轮生效").Style(style.FontSize(10), style.FontWeight(650), style.TextColor(p.Amber), style.SingleLine(true))
								})
							}
						})
						ui.Spacer()
						ui.Dynamic(func() {
							p := theme.For(v.store.DarkSig().Get())
							v.overlaysRev.Track()
							refreshing := v.modelsRefreshing.Load()
							refBtn := ui.Box().
								Style(
									style.Width(24),
									style.Height(24),
									style.Radius(6),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Hover(style.Background(p.CardHover)),
									style.Cursor(style.CursorPointer),
								).
								Disabled(refreshing).
								Tooltip("刷新模型列表与配额").
								Label("刷新模型列表")
							refBtn.Children(func() {
								if refreshing {
									theme.LiveSpinner(p, 12)
								} else {
									svgIcon("refresh", 13, p.Muted)
								}
							})
							if !refreshing {
								refBtn.OnClick(func() {
									snap := v.snapshot()
									if snap.HasSession {
										go v.refreshSessionModelsAsync(snap.Session, true)
									}
								})
							}
						})
					})
					ui.TextInput(v.modelSearchSig).
						Placeholder("搜索模型…").
						Style(style.Width(style.Percent(100)), style.Height(28), style.FontSize(12))
				})

			// Scrollable collapsed ModelGroup rows (reactive to v.modelSearchSig & ComposerSig)
			ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(288)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6), style.Gap(2)).Children(func() {
					ui.Dynamic(func() {
						query := strings.ToLower(strings.TrimSpace(v.modelSearchSig.Get()))
						_ = v.store.ComposerSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						v.overlaysRev.Track()
						snap := v.snapshot()
						activeGroup := state.FindModelGroup(snap.Composer.ModelGroups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
						modelReadOnly := snap.Composer.SessionModelReadOnly || snap.Composer.ModelReadOnly

						if modelReadOnly {
							detail := strings.TrimSpace(snap.Composer.ModelReadOnlyDetail)
							if detail == "" {
								detail = "当前会话模型为只读状态，暂不支持切换"
							}
							ui.Row().
								Style(style.Width(style.Percent(100)), style.Padding(6, 9), style.Margin(0, 0, 4, 0), style.Gap(6), style.Align(style.Center), style.Radius(7), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber.Alpha(0.45))).
								Children(func() {
									svgIcon("alert-triangle", 12.5, p.Amber)
									ui.Text(detail).Style(style.FontSize(11), style.TextColor(p.Amber), style.Grow(1), style.MinWidth(0))
								})
						}

						if len(snap.Composer.ModelGroups) == 0 {
							ui.Box().Style(style.Padding(16, 10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Text("暂无可选模型").Style(style.FontSize(12), style.TextColor(p.Muted))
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

							rowStyle := style.Of(
								style.Width(style.Percent(100)),
								style.Height(38),
								style.Padding(0, 10),
								style.Gap(8),
								style.Align(style.Center),
								style.Radius(8),
							)
							if !modelReadOnly {
								rowStyle = style.Of(rowStyle, style.Cursor(style.CursorPointer))
							}
							if selected {
								rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
							} else if !modelReadOnly {
								rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
							}
							row := ui.Row().Key("model-group-" + g.Key).Style(rowStyle).Disabled(modelReadOnly)
							row.Children(func() {
								nameCol := p.Ink
								if modelReadOnly && !selected {
									nameCol = p.Muted
								}
								ui.Text(g.BaseName).
									Style(style.FontSize(13), style.FontWeight(600), style.TextColor(nameCol), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

								// Quota badge ("余82%" / "已耗尽")
								if g.QuotaLabel != "" {
									qBg, qFg := p.EmeraldSoft, p.Emerald
									switch g.QuotaStatus {
									case "tight":
										qBg, qFg = p.AmberSoft, p.Amber
									case "exhausted":
										qBg, qFg = p.RedSoft, p.Red
									}
									ui.Box().Style(style.Padding(2, 7), style.Radius(99), style.Background(qBg), style.NoShrink(true)).Children(func() {
										ui.Text(g.QuotaLabel).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(qFg), style.SingleLine(true))
									})
								}

								if selected {
									svgIcon("check", 15, p.Orange)
								}
							})
							if !modelReadOnly {
								row.OnClick(func() {
									v.selectModelGroup(snap, g)
								})
							}
						}

						if shown == 0 {
							ui.Box().Style(style.Padding(16, 10), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Text("没有匹配的模型").Style(style.FontSize(12), style.TextColor(p.Muted))
							})
						}
					})
				})
			})
		},
	)
}

// renderEffortOverlayHost draws the dedicated Braun ET66 Reasoning Effort slider & segmented picker
// (smooth easeOutCubic track, tick marks, theme.EffortColor gradient fill, plus tactile segmented quick-pick buttons).
// SliderBase and the track canvas stay mounted across drag/selection updates to preserve pointer capture.
func (v *View) renderEffortOverlayHost(c *ui.Context) {
	initSnap := v.snapshotPtr()
	if len(v.activeEffortOptionsPtr(initSnap)) <= 1 {
		c.Post(v.closeAllPopovers)
		return
	}

	// Keep effort animation targets & v.effortSliderSig in sync with external Composer effort changes.
	ui.Watch(func() string {
		_ = v.store.ComposerSig().Get()
		return v.effectiveEffortPtr(v.snapshotPtr())
	}, func(curEff, _ string) {
		snap := v.snapshotPtr()
		efforts := v.activeEffortOptionsPtr(snap)
		if len(efforts) <= 1 {
			v.closeAllPopovers()
			return
		}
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
			v.effortSliderSig.Set(float64(curIdx))
			v.effortInitialized = true
		} else if !v.effortHolding && v.effortTarget != curIdx {
			v.effortFrom = float64(v.effortTarget)
			v.effortTarget = curIdx
			v.effortMovedAt = c.Now()
			v.effortSliderSig.Set(float64(curIdx))
		}
	})

	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Width(276),
		style.Padding(14),
		style.Gap(12),
		style.Radius(14),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
	)

	renderAnchoredPopover(
		v.effortBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.End, Offset: 8},
		style.Of(style.Right(24), style.Bottom(140)),
		"effort-slider-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			// Header: Bolt icon + "推理强度" + colored current level pill
			ui.Dynamic(func() {
				_ = v.store.ComposerSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.overlaysRev.Track()
				snap := v.snapshotPtr()
				efforts := v.activeEffortOptionsPtr(snap)
				if len(efforts) == 0 {
					return
				}
				curEff := v.effectiveEffortPtr(snap)
				curIdx := 0
				for i, opt := range efforts {
					if opt.Value == curEff {
						curIdx = i
						break
					}
				}
				if v.effortHolding && v.effortTarget >= 0 && v.effortTarget < len(efforts) {
					curIdx = v.effortTarget
				}
				activeOpt := efforts[curIdx]
				activeCol := theme.EffortColor(activeOpt.Value)

				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(7)).Children(func() {
					svgIcon("bolt", 15, activeCol)
					ui.Text("思考与推理强度").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
					ui.Spacer()
					ui.Box().Style(style.Padding(2, 8), style.Radius(99), style.Background(activeCol.Alpha(0.16))).Children(func() {
						ui.Text(activeOpt.Label).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(activeCol), style.SingleLine(true))
					})
				})
			})

			// Axis labels
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
				ui.Text("更快响应").Style(style.FontSize(11), style.TextColor(ap.Subtle))
				ui.Spacer()
				ui.Text("更深推理").Style(style.FontSize(11), style.TextColor(ap.Subtle))
			})

			// Custom GPU-drawn Braun ET66 slider track + interactive SliderBase overlay (mounted once!)
			trackHost := ui.Box().Style(style.Width(style.Percent(100)), style.Height(30))
			trackHost.Children(func() {
				trackCanvas := ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
				trackCanvas.Draw(func(painter *ui.Painter, r ui.Rect) {
					p := theme.For(v.store.DarkSig().Peek())
					snap := v.snapshotPtr()
					efforts := v.activeEffortOptionsPtr(snap)
					if len(efforts) <= 1 {
						return
					}
					maxIdx := len(efforts) - 1
					curEff := v.effectiveEffortPtr(snap)
					curIdx := 0
					for i, opt := range efforts {
						if opt.Value == curEff {
							curIdx = i
							break
						}
					}
					if v.effortHolding && v.effortTarget >= 0 && v.effortTarget < len(efforts) {
						curIdx = v.effortTarget
					}
					activeCol := theme.EffortColor(efforts[curIdx].Value)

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
							painter.RepaintNext()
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
							dotCol = style.Hex("#FFFFFF").Alpha(0.75)
						}
						painter.Fill(ui.Rect{X: tx - 2, Y: r.Y + r.H/2 - 2, W: 4, H: 4}, dotCol, 2)
					}

					// Tactile Braun thumb knob
					thumbR := float32(10.5)
					thumbRect := ui.Rect{X: thumbX - thumbR, Y: r.Y + r.H/2 - thumbR, W: thumbR * 2, H: thumbR * 2}
					painter.Shadow(thumbRect, thumbR, 0, 2, 6, 0, style.RGBA(0, 0, 0, 0.25))
					painter.Fill(thumbRect, p.CardBg, thumbR)
					painter.Border(thumbRect, activeCol, 2.2, thumbR)
				})

				ui.Effect(func() {
					_ = v.store.ComposerSig().Get()
					_ = v.store.DarkSig().Get()
					_ = v.effortSliderSig.Get()
					v.overlaysRev.Track()
					trackCanvas.Repaint()
				})

				sb := ui.SliderBase(
					v.effortSliderSig,
					0.0,
					func() float64 {
						_ = v.store.ComposerSig().Get()
						n := len(v.activeEffortOptionsPtr(v.snapshotPtr()))
						if n <= 1 {
							return 1
						}
						return float64(n - 1)
					},
					ui.SliderOptions{Step: 1},
				).
					FocusRing(false).
					Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 10, 0, 10)).
					Label("思考强度滑块")

				sb.OnChange(func() {
					if v.effortHolding {
						return
					}
					snap := v.snapshot()
					if snap.Composer.SessionModelReadOnly || snap.Composer.ReasoningReadOnly {
						return
					}
					efforts := v.activeEffortOptions(snap)
					curEff := v.effectiveEffort(snap)
					curIdx := 0
					for i, opt := range efforts {
						if opt.Value == curEff {
							curIdx = i
							break
						}
					}
					idx := int(math.Round(v.effortSliderSig.Peek()))
					if idx >= 0 && idx < len(efforts) && idx != curIdx {
						v.effortFrom = float64(curIdx)
						v.effortTarget = idx
						v.effortMovedAt = c.Now()
						v.selectEffort(snap, efforts[idx].Value)
						v.overlaysRev.Bump()
					}
				})

				sb.OnPointer(func(ev ui.PointerEvent) {
					if ev.Button != 0 && (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) {
						return
					}
					snap := v.snapshot()
					if snap.Composer.SessionModelReadOnly || snap.Composer.ReasoningReadOnly {
						return
					}
					efforts := v.activeEffortOptions(snap)
					if len(efforts) <= 1 {
						return
					}
					maxIdx := len(efforts) - 1
					switch ev.Kind {
					case ui.PointerPress, ui.PointerMove:
						bw := sb.Bounds().W
						if bw > 20 {
							frac := float64(ev.X-10) / float64(bw-20)
							frac = min(max(frac, 0), 1)
							v.effortHolding = true
							v.effortHeld = frac * float64(maxIdx)
							nearest := int(math.Round(v.effortHeld))
							// Preview only during drag — never spam RPCs across intermediate ticks (CHAT-P1-10)!
							if nearest >= 0 && nearest < len(efforts) && nearest != v.effortTarget {
								v.effortTarget = nearest
								v.effortSliderSig.Set(float64(nearest))
							}
							v.overlaysRev.Bump()
						}
					case ui.PointerRelease:
						if v.effortHolding {
							v.effortHolding = false
							v.effortFrom = v.effortHeld
							v.effortMovedAt = c.Now()
							idx := v.effortTarget
							if idx >= 0 && idx < len(efforts) {
								curEff := v.effectiveEffort(snap)
								if efforts[idx].Value != curEff {
									v.selectEffort(snap, efforts[idx].Value)
								}
							}
							v.overlaysRev.Bump()
						}
					case ui.PointerCancel:
						if v.effortHolding {
							v.effortHolding = false
							curEff := v.effectiveEffort(snap)
							curIdx := 0
							for i, opt := range efforts {
								if opt.Value == curEff {
									curIdx = i
									break
								}
							}
							v.effortTarget = curIdx
							v.effortFrom = float64(curIdx)
							v.effortSliderSig.Set(float64(curIdx))
							v.overlaysRev.Bump()
						}
					}
				})
			})

			// Segmented quick-pick buttons ("低 | 中 | 高 | 超高")
			ui.Dynamic(func() {
				_ = v.store.ComposerSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.overlaysRev.Track()
				snap := v.snapshot()
				efforts := v.activeEffortOptions(snap)
				if len(efforts) <= 1 {
					return
				}
				curEff := v.effectiveEffort(snap)
				curIdx := 0
				for i, opt := range efforts {
					if opt.Value == curEff {
						curIdx = i
						break
					}
				}

				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(3), style.Radius(9), style.Background(p.WellBg)).
					Children(func() {
						for i, opt := range efforts {
							i := i
							opt := opt
							selected := i == curIdx
							segStyle := style.Of(
								style.Grow(1),
								style.Height(28),
								style.Justify(style.Center),
								style.Align(style.Center),
								style.Radius(7),
								style.Cursor(style.CursorPointer),
							)
							if selected {
								segStyle = style.Of(segStyle, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(theme.EffortColor(opt.Value)))
							} else {
								segStyle = style.Of(segStyle, style.Hover(style.Background(p.CardHover)))
							}
							seg := ui.Row().Key("effort-seg-" + opt.Value).Style(segStyle)
							seg.Children(func() {
								col := p.Muted
								if selected {
									col = p.Ink
								}
								ui.Text(opt.Label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(col), style.SingleLine(true))
							})
							seg.OnClick(func() {
								v.effortFrom = float64(curIdx)
								v.effortTarget = i
								v.effortMovedAt = c.Now()
								v.effortSliderSig.Set(float64(i))
								v.selectEffort(snap, opt.Value)
								v.overlaysRev.Bump()
							})
						}
					})
			})
		},
	)
}

func (v *View) renderWorktreeOverlayHost() {
	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Width(320),
		style.MaxHeight(300),
		style.Radius(12),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.22)}),
		style.Overflow(style.Clip),
	)

	renderAnchoredPopover(
		v.worktreeBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8},
		style.Of(style.Left(24), style.Bottom(140)),
		"worktree-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Align(style.Center), style.Background(ap.CardActive), style.BorderColor(ap.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				svgIcon("git-branch", 14, ap.Orange)
				ui.Text("工作树与分支").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(ap.Ink), style.Margin(0, 0, 0, 6))
			})
			ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(250)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6), style.Gap(2)).Children(func() {
					ui.Dynamic(func() {
						_ = v.store.SidecarSig().Get()
						_ = v.store.ComposerSig().Get()
						_ = v.store.ActiveSessionSig().Get()
						p := theme.For(v.store.DarkSig().Get())
						v.overlaysRev.Track()
						snap := v.snapshot()

						if len(snap.Worktrees) == 0 && len(snap.GitStatus.Branches) == 0 {
							ui.Box().Style(style.Padding(14), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Text("当前工作区暂无其他分支或工作树").Style(style.FontSize(12), style.TextColor(p.Muted))
							})
							return
						}
						for _, wt := range snap.Worktrees {
							wt := wt
							active := wt.IsCurrent || sameWorkspace(wt.Path, snap.Composer.WorktreePath)
							rowStyle := style.Of(
								style.Width(style.Percent(100)),
								style.Padding(7, 10),
								style.Gap(8),
								style.Align(style.Center),
								style.Radius(8),
								style.Cursor(style.CursorPointer),
							)
							if active {
								rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
							} else {
								rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
							}
							row := ui.Row().Key("wt-" + wt.Path).Style(rowStyle)
							row.Children(func() {
								svgIcon("git-branch", 13.5, p.Muted)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									br := wt.Branch
									if br == "" {
										br = wt.Head
									}
									ui.Text(br).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
									ui.Text(wt.Path).Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
								})
								if wt.IsMain {
									ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(p.WellBg)).Children(func() {
										ui.Text("main").Style(style.Font("monospace"), style.FontSize(10), style.TextColor(p.Muted))
									})
								}
								if active {
									svgIcon("check", 14, p.Orange)
								}
							})
							row.OnClick(func() {
								prevPath := snap.Composer.WorktreePath
								prevBranch := snap.Composer.WorktreeBranch
								sessKey := snap.SessionKey
								v.store.Update(func(st *state.State) {
									st.Composer.WorktreePath = wt.Path
									st.Composer.WorktreeBranch = wt.Branch
									st.Composer.ActivePopover = ""
								})
								if v.client == nil || !snap.HasSession {
									v.store.PushToast("已切换工作树："+wt.Branch, state.ToastSuccess, 2500*time.Millisecond)
									return
								}
								go func(sKey, sid, aid, wp, wb, oldP, oldB string) {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if _, err := v.client.SwitchWorktree(ctx, sid, aid, wp); err != nil {
										v.store.Update(func(st *state.State) {
											if st.ActiveSessionKey == sKey && st.Composer.WorktreePath == wp {
												st.Composer.WorktreePath = oldP
												st.Composer.WorktreeBranch = oldB
											}
										})
										v.store.PushToast("切换工作树失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
										v.invalidate()
										return
									}
									v.store.PushToast("已切换工作树："+wb, state.ToastSuccess, 2500*time.Millisecond)
									v.invalidate()
								}(sessKey, snap.Session.ID, snap.Session.AgentID, wt.Path, wt.Branch, prevPath, prevBranch)
							})
						}
						for _, br := range snap.GitStatus.Branches {
							br := br
							active := br == snap.GitStatus.EffectiveBranch()
							rowStyle := style.Of(
								style.Width(style.Percent(100)),
								style.Padding(6, 10),
								style.Gap(8),
								style.Align(style.Center),
								style.Radius(8),
								style.Cursor(style.CursorPointer),
							)
							if active {
								rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
							} else {
								rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
							}
							row := ui.Row().Key("br-" + br).Style(rowStyle)
							row.Children(func() {
								svgIcon("git-commit", 13, p.Muted)
								ui.Text(br).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(p.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
								if active {
									svgIcon("check", 14, p.Orange)
								}
							})
							row.OnClick(func() {
								prevBranch := snap.Composer.WorktreeBranch
								sessKey := snap.SessionKey
								v.store.Update(func(st *state.State) {
									st.Composer.WorktreeBranch = br
									st.Composer.ActivePopover = ""
								})
								if v.client == nil || !snap.HasSession {
									v.store.PushToast("已切换分支："+br, state.ToastSuccess, 2500*time.Millisecond)
									return
								}
								go func(sKey, ws, sid, cid, branch, oldB string) {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if err := v.client.SwitchGitBranch(ctx, ws, sid, cid, branch, false); err != nil {
										v.store.Update(func(st *state.State) {
											if st.ActiveSessionKey == sKey && st.Composer.WorktreeBranch == branch {
												st.Composer.WorktreeBranch = oldB
											}
										})
										v.store.PushToast("切换分支失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
										v.invalidate()
										return
									}
									v.store.PushToast("已切换分支："+branch, state.ToastSuccess, 2500*time.Millisecond)
									v.invalidate()
								}(sessKey, snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID, br, prevBranch)
							})
						}
					})
				})
			})
		},
	)
}

func (v *View) renderSiblingsOverlayHost() {
	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Width(320),
		style.MaxHeight(300),
		style.Radius(12),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.22)}),
		style.Overflow(style.Clip),
	)

	renderAnchoredPopover(
		v.siblingsBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8},
		style.Of(style.Left(120), style.Bottom(140)),
		"siblings-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			ui.Dynamic(func() {
				_ = v.store.SessionsSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.overlaysRev.Track()
				snap := v.snapshot()

				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					svgIcon("layers", 14, p.Orange)
					ui.Textf("同项目会话 (%d)", len(snap.Siblings)).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.Margin(0, 0, 0, 6))
				})
				ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(250)).Children(func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6), style.Gap(2)).Children(func() {
						for _, s := range snap.Siblings {
							s := s
							active := s.Key() == snap.SessionKey
							rowStyle := style.Of(
								style.Width(style.Percent(100)),
								style.Padding(7, 10),
								style.Gap(8),
								style.Align(style.Center),
								style.Radius(8),
								style.Cursor(style.CursorPointer),
							)
							if active {
								rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
							} else {
								rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
							}
							row := ui.Row().Key("sib-" + s.Key()).Style(rowStyle)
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
								theme.StatusDot(dotCol, 6)
								title := strings.TrimSpace(s.Title)
								if title == "" {
									title = s.ID
								}
								ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
								if active {
									svgIcon("check", 14, p.Orange)
								}
							})
							row.OnClick(func() {
								v.closeAllPopovers()
								v.selectSession(s.AgentID, s.ID)
							})
						}
					})
				})
			})
		},
	)
}

func (v *View) renderApprovalModeOverlayHost() {
	ap := theme.Adaptive()
	panelStyle := style.Of(
		style.Width(296),
		style.Padding(6),
		style.Gap(3),
		style.Radius(12),
		style.Background(ap.CardBg),
		style.BorderWidth(1),
		style.BorderColor(ap.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 30, Spread: -4, Color: style.RGBA(0, 0, 0, 0.22)}),
	)

	renderAnchoredPopover(
		v.approvalBtnEl,
		ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8},
		style.Of(style.Left(64), style.Bottom(140)),
		"approval-mode-popover",
		panelStyle,
		v.closeAllPopovers,
		func() {
			ui.Dynamic(func() {
				_ = v.store.ComposerSig().Get()
				_ = v.store.ActiveSessionSig().Get()
				p := theme.For(v.store.DarkSig().Get())
				v.overlaysRev.Track()
				snap := v.snapshot()

				modes := []struct {
					id    string
					icon  string
					title string
					desc  string
					col   style.Color
				}{
					{"auto", "approval-auto", "自动审批", "常规读写与安全命令自动放行，危险操作请求确认", p.Emerald},
					{"manual", "approval-strict", "手动确认", "每次命令或文件修改均需要人工点击批准", p.Amber},
					{"full_access", "approval-full", "完全访问", "完全自主执行，跳过工具审批拦截", p.Orange},
				}

				for _, m := range modes {
					m := m
					active := snap.Composer.ApprovalMode == m.id || (snap.Composer.ApprovalMode == "" && m.id == "auto")
					rowStyle := style.Of(
						style.Width(style.Percent(100)),
						style.Padding(8, 10),
						style.Gap(9),
						style.Align(style.Center),
						style.Radius(8),
						style.Cursor(style.CursorPointer),
					)
					if active {
						rowStyle = style.Of(rowStyle, style.Background(p.SelectedBg))
					} else {
						rowStyle = style.Of(rowStyle, style.Hover(style.Background(p.CardHover)))
					}
					row := ui.Row().Key("ap-opt-" + m.id).Style(rowStyle)
					row.Children(func() {
						svgIcon(m.icon, 16, m.col)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(m.title).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink))
							ui.Text(m.desc).Style(style.FontSize(11), style.TextColor(p.Muted))
						})
						if active {
							svgIcon("check", 14, p.Orange)
						}
					})
					row.OnClick(func() {
						prevMode := snap.Composer.ApprovalMode
						sessKey := snap.SessionKey
						v.store.Update(func(st *state.State) {
							st.Composer.ApprovalMode = m.id
							st.Composer.ActivePopover = ""
						})
						if v.client == nil || !snap.HasSession {
							v.store.PushToast("审批策略："+m.title, state.ToastInfo, 2500*time.Millisecond)
							return
						}
						go func(sKey, sid, aid, mode, title, oldMode string) {
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
							defer cancel()
							if err := v.client.SetSessionApprovalMode(ctx, sid, aid, mode); err != nil {
								v.store.Update(func(st *state.State) {
									if st.ActiveSessionKey == sKey && st.Composer.ApprovalMode == mode {
										st.Composer.ApprovalMode = oldMode
									}
								})
								v.store.PushToast("审批策略同步失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
								v.invalidate()
								return
							}
							v.store.Update(func(st *state.State) {
								if s, ok := st.Sessions[sKey]; ok {
									s.SelectedApprovalMode = mode
									st.Sessions[sKey] = s
								}
							})
							v.store.PushToast("审批策略："+title, state.ToastInfo, 2500*time.Millisecond)
							v.invalidate()
						}(sessKey, snap.Session.ID, snap.Session.AgentID, m.id, m.title, prevMode)
					})
				}
			})
		},
	)
}

// renderToastOverlay draws Main-window store.Toasts on ui.Overlay floating at top-right (zero layout shift!).
// Suppressed when hosted inside Workbench so main-window toasts pop exclusively from the Dynamic Island.
func (v *View) renderToastOverlay(p theme.Palette, snap viewSnapshot) {
	c := ui.Current()
	if v.suppressMainToasts {
		return
	}
	now := c.Now()
	allMain := state.FilterToastsForWindow(snap.Toasts, state.ToastWindowMain)
	if len(allMain) == 0 {
		return
	}

	var (
		toasts     = make([]state.Toast, 0, len(allMain))
		hasExpired bool
		soonest    time.Duration
	)
	for _, t := range allMain {
		if !t.ExpiresAt.IsZero() {
			rem := t.ExpiresAt.Sub(now)
			if rem <= 0 {
				hasExpired = true
				continue
			}
			if soonest == 0 || rem < soonest {
				soonest = rem
			}
		}
		toasts = append(toasts, t)
	}
	if hasExpired {
		c.Post(func() {
			v.store.PruneExpiredToasts(c.Now())
		})
	}
	if len(toasts) == 0 {
		return
	}

	// Schedule next prune wake-up for the soonest-expiring toast and cancel on re-run/unmount.
	if soonest > 0 {
		if soonest > 30*time.Second {
			soonest = 30 * time.Second
		}
		cancel := c.After(soonest, func() {
			v.store.PruneExpiredToasts(c.Now())
			v.localRev.Bump()
		})
		ui.OnCleanup(cancel)
	}

	ui.Overlay(func() {
		ui.Column().Key("floating-toast-stack").
			Style(style.Position(style.Absolute), style.Top(theme.ChatHeaderHeight+12), style.Right(20), style.Gap(8), style.Align(style.End)).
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
					toastEl := ui.Row().Key("toast-"+t.ID).
						Style(style.MaxWidth(380), style.Padding(9, 12), style.Gap(8), style.Align(style.Center), style.Radius(10), style.Background(p.ToastBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: -4, Color: style.RGBA(0, 0, 0, 0.28)}))

					toastEl.Children(func() {
						svgIcon(iconName, 15, accent)
						ui.Text(t.Message).
							Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.ToastInk), style.Shrink(1))
						dismiss := ui.Box().Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label("关闭提示")
						dismiss.Children(func() { svgIcon("x", 11.5, p.LCDMuted) })
						dismiss.OnClick(func() {
							v.store.DismissToast(t.ID)
						})
					})
				}
			})
	})
}

// renderAskWebAIMenuOverlay draws the message-level "问 AI 网页台" provider selection popover
// (1:1 Transcript.tsx:681-740), delivering the message text to SidecarWebAI (CHAT-P0-06).
func (v *View) renderAskWebAIMenuOverlay(p theme.Palette) {
	v.webAIMenuMu.Lock()
	open := v.webAIMenuOpen
	body := v.webAIMenuBody
	anchor := v.webAIMenuAnchor
	v.webAIMenuMu.Unlock()
	if !open {
		return
	}

	panelStyle := style.Of(
		style.Width(238),
		style.Padding(6),
		style.Gap(2),
		style.Radius(11),
		style.Background(p.CardBg),
		style.BorderWidth(1),
		style.BorderColor(p.BorderStrong),
		style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 26, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
	)

	renderAnchoredPopover(
		anchor,
		ui.Placement{Side: ui.SideTop, Align: style.End, Offset: 6},
		style.Of(style.Right(40), style.Bottom(160)),
		"ask-webai-menu",
		panelStyle,
		v.closeAskWebAIMenu,
		func() {
			ui.Box().Style(style.Padding(4, 8, 6, 8)).Children(func() {
				ui.Text("投递到右侧网页 AI 输入框").
					Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Subtle), style.SingleLine(true))
			})
			addItem := func(key, label string, accent style.Color, providerID string, providerIDs []string) {
				row := ui.Row().Key(key).
					Style(
						style.Width(style.Percent(100)),
						style.Height(30),
						style.Padding(0, 9),
						style.Gap(7),
						style.Align(style.Center),
						style.Radius(7),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
					).
					Label(label)
				row.Children(func() {
					icCol := p.Muted
					if accent.A > 0 {
						icCol = accent
					}
					svgIcon("sparkles", 13, icCol)
					ui.Text(label).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
				})
				row.OnClick(func() {
					v.closeAskWebAIMenu()
					v.openWebAI(providerID, providerIDs, body)
				})
			}

			addItem("webai-ask-cur", "填入当前网页 AI", p.Orange, "", nil)
			ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Margin(3, 4), style.Background(p.Border))
			addItem("webai-ask-chatgpt", "问 ChatGPT", p.Emerald, "chatgpt", []string{"chatgpt"})
			addItem("webai-ask-gemini", "问 Gemini", p.Blue, "gemini", []string{"gemini"})
			addItem("webai-ask-grok", "问 Grok", p.Ink, "grok", []string{"grok"})
			addItem("webai-ask-notebooklm", "发到 NotebookLM", p.Violet, "notebooklm", []string{"notebooklm"})
			ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Margin(3, 4), style.Background(p.Border))
			addItem("webai-ask-multi", "一问多答（ChatGPT + Gemini + Grok）", p.Orange, "chatgpt", []string{"chatgpt", "gemini", "grok"})
		},
	)
}

// renderForkConfirmModal renders the centered confirmation modal for forking a session from
// a specific assistant message, supporting custom title and optional isolated Git Worktree (CHAT-P0-02).
func (v *View) renderForkConfirmModal(p theme.Palette) {
	v.forkMu.Lock()
	open := v.forkModalOpen
	snap := v.forkModalSnap
	targetMsg := v.forkTargetMsg
	mode := v.forkMode
	createWT := v.forkCreateWorktree
	submitting := v.forkSubmitting
	errText := v.forkError
	v.forkMu.Unlock()
	if !open {
		return
	}

	isCtxBranch := mode == "context_branch"
	heading := "从此回复分叉新会话"
	desc := "将保留截止当前回复的完整对话上下文，并创建一条独立分支会话。"
	confirmLbl := "确认分叉"
	if isCtxBranch {
		heading = "从此回复创建交接分支"
		desc = "将自动摘录截止当前回复的上下文摘要并注入到新会话中继续对话。"
		confirmLbl = "创建交接会话"
	}
	if submitting {
		confirmLbl = "创建中…"
	}
	canWorktree := strings.TrimSpace(snap.Session.Workspace) != ""

	ui.Overlay(func() {
		scrim := ui.Box().Key("fork-modal-scrim").
			Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Padding(24),
				style.Background(style.RGBA(12, 13, 18, 0.45)),
				style.Align(style.Center),
				style.Justify(style.Center),
			).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, func() {
				v.closeForkModal()
			})

		scrim.Children(func() {
			card := ui.Column().Key("fork-modal-card").
				Style(
					style.Width(440),
					style.MaxWidth(style.Percent(92)),
					style.Padding(18),
					style.Gap(12),
					style.Radius(14),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 40, Spread: -6, Color: style.RGBA(0, 0, 0, 0.34)}),
				).
				Role(ui.RoleDialog).
				Label(heading)

			card.Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
					svgIcon("git-branch", 16, p.Orange)
					ui.Text(heading).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
					closeBtn := ui.Box().
						Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Disabled(submitting).
						Label("关闭分叉窗口")
					closeBtn.Children(func() { svgIcon("x", 13, p.Muted) })
					if !submitting {
						closeBtn.OnClick(v.closeForkModal)
					}
				})

				ui.Text(desc).Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(p.Muted))

				// Custom session title
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
					ui.Text("新会话标题").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink))
					ui.TextInput(v.forkTitleSig).
						Key("fork-modal-title-input").
						Placeholder("输入分支会话标题…").
						Disabled(submitting).
						Style(style.Width(style.Percent(100)), style.Height(34), style.FontSize(13))
				})

				// Optional isolated Git Worktree toggle + branch name
				if canWorktree {
					toggleRow := ui.Row().Key("fork-modal-wt-toggle").
						Style(
							style.Width(style.Percent(100)),
							style.Padding(8, 10),
							style.Gap(8),
							style.Align(style.Center),
							style.Radius(8),
							style.Background(p.WellBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Cursor(style.CursorPointer),
						).
						Disabled(submitting).
						Label("在独立 Git Worktree 中创建分支")
					toggleRow.Children(func() {
						boxBg := p.CardBg
						boxBd := p.BorderStrong
						if createWT {
							boxBg = p.Orange
							boxBd = p.Orange
						}
						ui.Box().Style(
							style.Width(16), style.Height(16), style.Radius(4),
							style.Align(style.Center), style.Justify(style.Center),
							style.Background(boxBg), style.BorderWidth(1), style.BorderColor(boxBd),
							style.NoShrink(true),
						).Children(func() {
							if createWT {
								svgIcon("check", 11, p.SubmitInk)
							}
						})
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							ui.Text("在独立 Git Worktree 中创建分支").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink))
							ui.Text("隔离代码改动，不影响当前工作区文件").Style(style.FontSize(11), style.TextColor(p.Subtle))
						})
					})
					if !submitting {
						toggleRow.OnClick(func() {
							v.forkMu.Lock()
							v.forkCreateWorktree = !v.forkCreateWorktree
							v.forkMu.Unlock()
							v.overlaysRev.Bump()
						})
					}

					if createWT {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
							ui.Text("Worktree 分支名").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink))
							ui.TextInput(v.forkBranchSig).
								Key("fork-modal-branch-input").
								Placeholder("例如：fork-experiment").
								Disabled(submitting).
								Style(style.Width(style.Percent(100)), style.Height(32), style.Font("monospace"), style.FontSize(12))
						})
					}
				}

				if errText != "" {
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Gap(6), style.Align(style.Center), style.Radius(7), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.5))).
						Children(func() {
							svgIcon("x-circle", 13, p.Red)
							ui.Text(errText).Style(style.FontSize(11.5), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
						})
				}

				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
					cancelBtn := ui.Row().Key("fork-modal-cancel").
						Style(style.Height(32), style.Padding(0, 14), style.Align(style.Center), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Disabled(submitting).
						Label("取消")
					cancelBtn.Children(func() {
						ui.Text("取消").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
					})
					if !submitting {
						cancelBtn.OnClick(v.closeForkModal)
					}

					okBg := p.Orange
					if submitting {
						okBg = p.Orange.Alpha(0.55)
					}
					okBtn := ui.Row().Key("fork-modal-confirm").
						Style(style.Height(32), style.Padding(0, 16), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(okBg), style.Cursor(style.CursorPointer)).
						Disabled(submitting).
						Label(confirmLbl)
					okBtn.Children(func() {
						if submitting {
							theme.LiveSpinner(p, 12)
						} else {
							svgIcon("git-branch", 13, p.SubmitInk)
						}
						ui.Text(confirmLbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
					})
					if !submitting {
						okBtn.OnClick(func() {
							v.executeForkSession(snap, targetMsg, v.forkTitleSig.Peek(), createWT, v.forkBranchSig.Peek())
						})
					}
				})
			})
		})
	})
}
