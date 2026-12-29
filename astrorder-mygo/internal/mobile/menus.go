package mobile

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

// =============================================================================
// 1. Top-Right Global Overflow Menu ("⋮" in Top Nav Bar — 1:1 MobileWorkspace.tsx)
// =============================================================================

func (m *MobileApp) renderGlobalOverflowMenu(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.globalMenuOpen {
		return
	}
	menuTop := max(snap.SafeTop, float32(6)) + 46
	maxH := max(float32(220), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(16))-16)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("mob-global-menu-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.12)).
			Cursor(ui.CursorPointer).
			Label("关闭应用菜单")
		if backdrop.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape) {
			m.globalMenuOpen = false
			m.Invalidate()
			return
		}

		panel := ui.Column(c.Key("mob-global-menu-panel")).
			Absolute().
			Top(menuTop).
			Right(8).
			Width(232).
			MaxHeight(maxH).
			Radius(14).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 28, -6, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		panel.Children(func() {
			ui.Scroll(c.Key("mob-global-menu-scroll")).WidthPercent(100).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6, 0).Children(func() {
					mobMenuSectionLabel(c, p, "星序")

					m.renderOverflowMenuItem(c, p, "g-apps", "layout-dashboard", "工作台导航", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = ""
						m.SetTab(TabMore)
					})

					profileLabel := "切换至办公模式"
					profileIcon := "briefcase"
					if snap.OfficeMode {
						profileLabel = "切换至研发模式"
						profileIcon = "terminal"
					}
					m.renderOverflowMenuItem(c, p, "g-profile", profileIcon, profileLabel, "", false, false, func() {
						m.globalMenuOpen = false
						m.officeMode = !m.officeMode
						if m.officeMode {
							m.pushToast("已切换至办公模式", state.ToastSuccess)
						} else {
							m.pushToast("已切换至研发模式", state.ToastSuccess)
						}
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "g-accounts", "sliders", "账号与配额", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = "accounts"
						m.activeTab = TabMore
						m.Invalidate()
					})
					m.renderOverflowMenuItem(c, p, "g-analytics", "chart-line", "用量统计", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = "analytics"
						m.activeTab = TabMore
						m.Invalidate()
					})
					m.renderOverflowMenuItem(c, p, "g-meetings", "mic", "会议与录音", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = "meetings"
						m.activeTab = TabMore
						m.Invalidate()
					})
					m.renderOverflowMenuItem(c, p, "g-bots", "bot", "Bot 与群聊", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = "bots"
						m.activeTab = TabMore
						m.Invalidate()
					})
					m.renderOverflowMenuItem(c, p, "g-server", "server", "服务器与线路", routeKindDisplayLabel(snap.RouteKind), false, false, func() {
						m.globalMenuOpen = false
						m.OpenSetup()
					})

					mobMenuDivider(c, p)
					mobMenuSectionLabel(c, p, "外观与同步")

					themeIcon := "theme-moon"
					themeBadge := "浅色"
					if snap.Dark {
						themeIcon = "theme-sun"
						themeBadge = "深色"
					}
					m.renderOverflowMenuItem(c, p, "g-theme", themeIcon, "切换主题", themeBadge, false, false, func() {
						m.globalMenuOpen = false
						m.mu.Lock()
						m.userThemeSet = true
						m.mu.Unlock()
						m.store.SetDark(!snap.Dark)
						m.Invalidate()
					})

					oledLabel := "开启 OLED 纯黑"
					if snap.OledDark {
						oledLabel = "关闭 OLED 纯黑"
					}
					m.renderOverflowMenuItem(c, p, "g-oled", "theme-moon", oledLabel, "", false, false, func() {
						m.globalMenuOpen = false
						m.oledDark = !m.oledDark
						if m.oledDark && !snap.Dark {
							m.mu.Lock()
							m.userThemeSet = true
							m.mu.Unlock()
							m.store.SetDark(true)
						}
						if m.oledDark {
							m.pushToast("已开启 OLED 纯黑深色", state.ToastInfo)
						} else {
							m.pushToast("已关闭 OLED 纯黑深色", state.ToastInfo)
						}
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "g-refresh", "refresh", "刷新同步", "", false, false, func() {
						m.globalMenuOpen = false
						m.refreshAllAsync()
					})
				})
			})
		})
	})
}

// =============================================================================
// 2. Session Sub-Bar Overflow Menu ("⋮" in Session Bar — 1:1 MobileWorkspace.tsx)
// =============================================================================

func (m *MobileApp) renderSessionOverflowMenu(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.sessionMenuOpen {
		return
	}
	menuTop := max(snap.SafeTop, float32(6)) + 104
	maxH := max(float32(220), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(16))-16)

	turns := m.collectUserTurns(snap)
	hasSession := snap.HasSession

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("mob-session-menu-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.12)).
			Cursor(ui.CursorPointer).
			Label("关闭会话操作菜单")
		if backdrop.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape) {
			m.sessionMenuOpen = false
			m.Invalidate()
			return
		}

		panel := ui.Column(c.Key("mob-session-menu-panel")).
			Absolute().
			Top(menuTop).
			Right(8).
			Width(240).
			MaxHeight(maxH).
			Radius(14).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 28, -6, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		panel.Children(func() {
			ui.Scroll(c.Key("mob-session-menu-scroll")).WidthPercent(100).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(6, 0).Children(func() {
					mobMenuSectionLabel(c, p, "会话操作")

					m.renderOverflowMenuItem(c, p, "s-continue", "send", "继续", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.sendQuickPrompt(snap, "继续")
					})

					if len(turns) > 0 {
						m.renderOverflowMenuItem(c, p, "s-outline", "tasks", fmt.Sprintf("提问目录 (%d 轮)", len(turns)), "", false, false, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "outline"
							m.Invalidate()
						})
					}

					m.renderOverflowMenuItem(c, p, "s-expand-editor", "maximize", "展开长消息编辑", "", false, false, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "expanded-editor"
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "s-status", "info", "运行状态", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "status"
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "s-swarm", "orbit", "Swarm 团队与子代理", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "swarm"
						m.loadMobileSwarmAsync(snap)
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "s-schedules", "clock", "定时任务", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "schedules"
						m.loadMobileSchedulesAsync(snap)
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "s-accounts", "sliders", "账号切换", "", false, false, func() {
						m.sessionMenuOpen = false
						m.moreSubPage = "accounts"
						m.activeTab = TabMore
						m.Invalidate()
					})

					mobMenuDivider(c, p)

					m.renderOverflowMenuItem(c, p, "s-rename", "edit", "重命名", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.renameDraft = mobileDisplaySessionTitle(snap.Session)
						m.activeSessionSheet = "rename"
						m.Invalidate()
					})

					pinIcon := "pin"
					pinLabel := "置顶会话"
					if snap.IsPinned {
						pinIcon = "pin-off"
						pinLabel = "取消置顶"
					}
					m.renderOverflowMenuItem(c, p, "s-pin", pinIcon, pinLabel, "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.togglePinActiveSession(snap)
					})

					m.renderOverflowMenuItem(c, p, "s-copy-id", "copy", "复制 ID", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.copyActiveSessionID(snap)
					})

					m.renderOverflowMenuItem(c, p, "s-summarize", "book", "总结进展", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.sendQuickPrompt(snap, "帮我总结当前会话的最新进展与遗留事项")
					})

					archLabel := "归档会话"
					if snap.Session.Archived {
						archLabel = "取消归档"
					}
					m.renderOverflowMenuItem(c, p, "s-archive", "archive", archLabel, "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.toggleArchiveActiveSession(snap)
					})

					mobMenuDivider(c, p)

					m.renderOverflowMenuItem(c, p, "s-stop-all", "stop", "终止全部任务", "", true, !hasSession, func() {
						m.sessionMenuOpen = false
						m.stopActiveSession(snap)
					})
				})
			})
		})
	})
}

func mobMenuSectionLabel(c *ui.Context, p theme.Palette, title string) {
	ui.Box(c).WidthPercent(100).Padding(4, 14, 4, 14).Children(func() {
		ui.Text(c, title).FontSize(11).FontWeight(680).TextColor(p.Subtle).SingleLine()
	})
}

func mobMenuDivider(c *ui.Context, p theme.Palette) {
	ui.Box(c).WidthPercent(100).Height(1).Margin(4, 0).Background(p.Border)
}

func (m *MobileApp) renderOverflowMenuItem(
	c *ui.Context,
	p theme.Palette,
	key, icon, label, trailing string,
	danger, disabled bool,
	onClick func(),
) {
	fg := p.Ink
	icCol := p.Muted
	if danger {
		fg = p.Red
		icCol = p.Red
	}
	if disabled {
		fg = p.Subtle
		icCol = p.Subtle
	}
	row := ui.Row(c.Key("mob-menu-"+key)).
		WidthPercent(100).
		Height(40).
		Padding(0, 14).
		Gap(10).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label)
	if !disabled && (row.Hovered() || row.Pressed()) {
		if danger {
			row.Background(p.RedSoft)
		} else {
			row.Background(p.CardHover)
		}
	}
	row.Children(func() {
		mobSVGIcon(c, icon, 16, icCol)
		ui.Text(c, label).
			FontSize(13.5).
			FontWeight(580).
			TextColor(fg).
			Grow(1).
			MinWidth(0).
			SingleLine().
			Ellipsis("…")
		if trailing != "" {
			ui.Text(c, trailing).FontSize(11).FontWeight(600).TextColor(p.Subtle).SingleLine().Shrink(0)
		}
	})
	if row.Clicked() && !disabled && onClick != nil {
		m.triggerHaptic()
		onClick()
	}
}

// =============================================================================
// 3. Dedicated Session Detail Bottom Sheets (Outline / Expanded Editor / Status /
//    Swarm & Tasks / Schedules / Rename)
// =============================================================================

type mobUserTurnItem struct {
	turnNum int
	rowIdx  int
	msg     api.Message
}

func (m *MobileApp) collectUserTurns(snap *mobileSnap) []mobUserTurnItem {
	rows := m.buildMobileStreamRows(snap)
	var out []mobUserTurnItem
	turn := 0
	for idx, r := range rows {
		if r.kind == mobRowUser {
			turn++
			out = append(out, mobUserTurnItem{
				turnNum: turn,
				rowIdx:  idx,
				msg:     r.msg,
			})
		}
	}
	return out
}

func (m *MobileApp) renderSessionDetailSheets(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if m.activeSessionSheet == "" {
		return
	}
	padBottom := max(snap.SafeBottom, float32(14))

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("mob-detail-sheet-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(p.OverlayBackdrop).
			Cursor(ui.CursorPointer).
			Label("关闭会话详情弹窗")
		if backdrop.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape) {
			m.activeSessionSheet = ""
			m.Invalidate()
			return
		}

		maxH := max(float32(280), snap.ViewportH*0.84)
		sheet := ui.Column(c.Key("mob-detail-sheet")).
			Absolute().
			Left(0).Right(0).Bottom(0).
			MaxHeight(maxH).
			Radius(18, 18, 0, 0).
			Background(p.CardBg).
			BorderWidth(1, 0, 0, 0).
			BorderColor(p.BorderStrong).
			Padding(10, 16, padBottom, 16).
			Gap(12).
			Shadow(0, -8, 28, -4, ui.RGBA(0, 0, 0, 0.24))

		sheet.Children(func() {
			ui.Row(c).WidthPercent(100).Justify(ui.Center).PaddingBottom(2).Children(func() {
				ui.Box(c).Width(38).Height(4).Radius(2).Background(p.BorderStrong)
			})

			switch m.activeSessionSheet {
			case "outline":
				m.renderOutlineSheetBody(c, p, snap)
			case "expanded-editor":
				m.renderExpandedEditorSheetBody(c, p, snap)
			case "status":
				m.renderStatusSheetBody(c, p, snap)
			case "swarm":
				m.renderSwarmSheetBody(c, p, snap)
			case "schedules":
				m.renderSchedulesSheetBody(c, p, snap)
			case "rename":
				m.renderRenameSheetBody(c, p, snap)
			}
		})
	})
}

func (m *MobileApp) renderDetailSheetHeader(c *ui.Context, p theme.Palette, icon, title string) {
	ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(8).Children(func() {
		mobSVGIcon(c, icon, 16, p.Orange)
		ui.Text(c, title).FontSize(16).FontWeight(700).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		closeBtn := ui.Box(c.Key("mob-detail-sheet-close")).
			Size(34, 34).
			Radius(17).
			Background(p.WellBg).
			Center().
			Cursor(ui.CursorPointer).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon(c, "x", 15, p.Muted) })
		if closeBtn.Clicked() {
			m.activeSessionSheet = ""
			m.Invalidate()
		}
	})
}

func (m *MobileApp) renderOutlineSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	turns := m.collectUserTurns(snap)
	m.renderDetailSheetHeader(c, p, "tasks", fmt.Sprintf("提问目录 (%d 轮)", len(turns)))

	if len(turns) == 0 {
		ui.Box(c).WidthPercent(100).Padding(24, 12).Center().Children(func() {
			ui.Text(c, "当前会话暂无用户提问").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-outline-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
			for _, item := range turns {
				item := item
				preview := mobFirstLine(item.msg.EffectiveText(), 68)
				if preview == "" && len(item.msg.Attachments) > 0 {
					preview = fmt.Sprintf("[图片/附件 ×%d]", len(item.msg.Attachments))
				}
				row := ui.Row(c.Key(fmt.Sprintf("mob-outline-t-%d", item.turnNum))).
					WidthPercent(100).
					MinHeight(46).
					Padding(9, 12).
					Gap(10).
					AlignItems(ui.Center).
					Radius(11).
					Background(p.CardActive).
					Border(1, p.Border).
					Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("第 %d 轮 %s", item.turnNum, preview))
				if row.Hovered() || row.Pressed() {
					row.Background(p.CardHover)
				}
				row.Children(func() {
					ui.Box(c).
						MinWidth(26).Height(22).
						Padding(0, 6).
						Radius(99).
						Background(p.OrangeSoft).
						Center().
						Shrink(0).
						Children(func() {
							ui.Text(c, fmt.Sprintf("#%d", item.turnNum)).Font("monospace").FontSize(11).FontWeight(700).TextColor(p.Orange).SingleLine()
						})
					ui.Text(c, preview).FontSize(13).FontWeight(550).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					if ts := mobFormatShortTime(item.msg.CreatedAt); ts != "" {
						ui.Text(c, ts).Font("monospace").FontSize(10.5).TextColor(p.Subtle).SingleLine().Shrink(0)
					}
				})
				if row.Clicked() {
					m.activeSessionSheet = ""
					m.chatListState.ScrollTo(item.rowIdx, ui.Start)
					m.triggerHaptic()
					m.Invalidate()
				}
			}
		})
	})
}

func (m *MobileApp) renderExpandedEditorSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	rCount := len([]rune(m.composerInput))
	m.renderDetailSheetHeader(c, p, "maximize", fmt.Sprintf("长消息编辑 · %d 字", rCount))

	ui.Box(c.Key("mob-exp-editor-box")).
		WidthPercent(100).
		Padding(10, 12).
		Radius(12).
		Background(p.CardActive).
		Border(1, p.BorderStrong).
		Children(func() {
			ta := ui.TextAreaBase(c.Key("mob-exp-textarea"), &m.composerInput).
				WidthPercent(100).
				Lines(7, 13).
				FontSize(14.5).
				LineHeight(1.45).
				TextColor(p.Ink).
				Placeholder("在此编写较长的提示词、代码片段或粘贴图片…").
				PlaceholderColor(p.Subtle).
				FocusRing(false).
				Label("长消息输入框")
			ta.OnPaste(func(pastedText string) bool {
				if strings.TrimSpace(pastedText) == "" {
					return m.tryPasteClipboardImage(snap)
				}
				return false
			})
		})

	if m.composerInput != m.lastSyncedStoreInput {
		next := m.composerInput
		m.lastSyncedStoreInput = next
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Composer.Input = next
			})
		}
	}

	canSend := strings.TrimSpace(m.composerInput) != "" || len(snap.Composer.Attachments) > 0
	ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
		clearBtn := ui.Row(c.Key("mob-exp-clear")).
			Height(42).
			Padding(0, 14).
			Radius(11).
			Background(p.WellBg).
			Border(1, p.Border).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label("清空")
		clearBtn.Children(func() {
			ui.Text(c, "清空").FontSize(13.5).FontWeight(620).TextColor(p.Muted).SingleLine()
		})
		if clearBtn.Clicked() {
			m.composerInput = ""
			m.lastSyncedStoreInput = ""
			if m.store != nil {
				m.store.Update(func(st *state.State) { st.Composer.Input = "" })
			}
			m.triggerHaptic()
			m.Invalidate()
		}

		stashBtn := ui.Row(c.Key("mob-exp-stash")).
			Height(42).
			Padding(0, 14).
			Radius(11).
			Background(p.CardActive).
			Border(1, p.BorderStrong).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label("暂存草稿")
		stashBtn.Children(func() {
			ui.Text(c, "暂存草稿").FontSize(13.5).FontWeight(620).TextColor(p.Ink).SingleLine()
		})
		if stashBtn.Clicked() {
			m.toggleMobileDraftStash(snap)
			m.activeSessionSheet = ""
			m.Invalidate()
		}

		sendBg := p.SubmitDisabled
		sendFg := p.Subtle
		if canSend {
			sendBg = ui.Hex("#2563EB")
			sendFg = ui.Hex("#FFFFFF")
		}
		sendBtn := ui.Row(c.Key("mob-exp-send")).
			Grow(1).
			Height(42).
			Radius(11).
			Background(sendBg).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Gap(6).
			Cursor(ui.CursorPointer).
			Label("发送消息")
		sendBtn.Children(func() {
			mobSVGIcon(c, "send", 14, sendFg)
			ui.Text(c, "发送消息").FontSize(13.5).FontWeight(700).TextColor(sendFg).SingleLine()
		})
		if sendBtn.Clicked() && canSend {
			m.activeSessionSheet = ""
			m.sendComposerMessage(snap)
		}
	})
}

func (m *MobileApp) renderStatusSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "info", "会话运行状态")

	usageText, usageCol := mobFormatContextUsage(p, snap.Usage)
	modelLabel := state.FormatModelTriggerLabel(
		snap.Composer.ModelGroups,
		snap.Composer.SelectedProvider,
		snap.Composer.SelectedModel,
		snap.Composer.SelectedEffort,
	)

	kvRow := func(label, value string, valCol ui.Color) {
		ui.Row(c).WidthPercent(100).Padding(8, 12).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(p.Muted).Width(88).Shrink(0).SingleLine()
			ui.Text(c, value).Font("monospace").FontSize(12).TextColor(valCol).Grow(1).MinWidth(0).Wrap()
		})
	}

	ui.Column(c).WidthPercent(100).Radius(12).Background(p.CardActive).Border(1, p.Border).Clip().Children(func() {
		kvRow("会话标题", mobileDisplaySessionTitle(snap.Session), p.Ink)
		kvRow("当前状态", mobNonEmpty(snap.Session.Status, "idle"), p.Blue)
		kvRow("智能体", mobAgentLabel(snap.Agent, snap.Session.AgentID), p.Ink)
		kvRow("模型与推理", modelLabel, p.Ink)
		kvRow("上下文用量", usageText, usageCol)
		if snap.Usage.Speed != nil && *snap.Usage.Speed > 0 {
			kvRow("生成速率", fmt.Sprintf("%.1f tok/s", *snap.Usage.Speed), p.Emerald)
		}
		if ws := strings.TrimSpace(snap.Session.Workspace); ws != "" {
			kvRow("工作区路径", ws, p.Muted)
		}
		kvRow("排队命令", fmt.Sprintf("%d 条", len(snap.Commands)), p.Ink)
		kvRow("待审批项", fmt.Sprintf("%d 项", snap.PendingApprovals), p.Orange)
	})

	ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
		swModel := ui.Row(c.Key("mob-status-model-btn")).
			Grow(1).Height(40).Radius(10).Background(p.CardActive).Border(1, p.BorderStrong).
			Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("切换模型")
		swModel.Children(func() {
			mobSVGIcon(c, "sparkles", 14, p.Orange)
			ui.Text(c, "切换模型").FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
		})
		if swModel.Clicked() {
			m.activeSessionSheet = ""
			m.modelSheetOpen = true
			m.Invalidate()
		}

		copyBtn := ui.Row(c.Key("mob-status-copy-id")).
			Grow(1).Height(40).Radius(10).Background(p.CardActive).Border(1, p.BorderStrong).
			Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("复制会话 ID")
		copyBtn.Children(func() {
			mobSVGIcon(c, "copy", 14, p.Muted)
			ui.Text(c, "复制会话 ID").FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
		})
		if copyBtn.Clicked() {
			m.copyActiveSessionID(snap)
		}
	})
}

func (m *MobileApp) renderSwarmSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "orbit", "Swarm 团队与子代理")

	m.mu.RLock()
	loading := m.swarmLoading
	detail := m.swarmDetail
	tasks := append([]api.Task(nil), m.swarmTasks...)
	errMsg := m.swarmErr
	m.mu.RUnlock()

	if loading {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取 Swarm 团队与子代理状态…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-swarm-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}

			if detail != nil && (detail.Active || len(detail.Members) > 0) {
				mobSectionTitle(c, p, "Swarm 成员", fmt.Sprintf("%d 人", len(detail.Members)))
				for _, ag := range detail.Members {
					ag := ag
					ui.Row(c.Key("mob-sw-ag-"+ag.Name)).WidthPercent(100).Padding(9, 12).Gap(8).AlignItems(ui.Center).Radius(11).Background(p.CardActive).Border(1, p.Border).Children(func() {
						dot := p.Subtle
						if ag.State == "working" || ag.State == "running" {
							dot = p.Emerald
						} else if ag.State == "waiting" {
							dot = p.Amber
						}
						theme.StatusDot(c, dot, 8)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, mobNonEmpty(ag.Name, ag.Role, "Worker")).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
							if sub := mobNonEmpty(ag.Role, ag.Model, ag.LastMessage); sub != "" {
								ui.Text(c, mobFirstLine(sub, 64)).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
							}
						})
						mobBadge(c, mobNonEmpty(ag.State, "idle"), p.Ink, p.WellBg)
					})
				}
			}

			if len(tasks) > 0 {
				mobSectionTitle(c, p, "子代理与后台任务", fmt.Sprintf("%d 项", len(tasks)))
				for _, tk := range tasks {
					tk := tk
					ui.Column(c.Key("mob-sw-tk-"+tk.ID)).WidthPercent(100).Padding(9, 12).Gap(4).Radius(11).Background(p.CardActive).Border(1, p.Border).Children(func() {
						ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, mobNonEmpty(tk.Title, tk.Kind, tk.ID)).FontSize(13).FontWeight(620).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							mobBadge(c, mobNonEmpty(tk.Status, "running"), p.Blue, p.BlueSoft)
						})
						if d := strings.TrimSpace(tk.Command); d != "" {
							ui.Text(c, mobFirstLine(d, 90)).Font("monospace").FontSize(11).TextColor(p.Muted).Wrap()
						}
					})
				}
			}

			if (detail == nil || (!detail.Active && len(detail.Members) == 0)) && len(tasks) == 0 && errMsg == "" {
				ui.Column(c).WidthPercent(100).Padding(22, 12).AlignItems(ui.Center).Gap(6).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					mobSVGIcon(c, "orbit", 22, p.Subtle)
					ui.Text(c, "当前会话暂无运行中的 Swarm 或子代理").FontSize(13).FontWeight(600).TextColor(p.Muted)
				})
			}
		})
	})
}

func (m *MobileApp) renderSchedulesSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "clock", "会话定时任务")

	m.mu.RLock()
	loading := m.schedLoading
	scheds := append([]api.SessionSchedule(nil), m.sessionSchedules...)
	errMsg := m.schedErr
	m.mu.RUnlock()

	if loading {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取定时任务…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-sched-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(scheds) == 0 && errMsg == "" {
				ui.Column(c).WidthPercent(100).Padding(22, 12).AlignItems(ui.Center).Gap(6).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					mobSVGIcon(c, "clock", 22, p.Subtle)
					ui.Text(c, "当前会话尚未配置定时任务").FontSize(13).FontWeight(600).TextColor(p.Muted)
				})
				return
			}
			for _, sc := range scheds {
				sc := sc
				ui.Column(c.Key("mob-sc-"+sc.ID)).WidthPercent(100).Padding(11, 12).Gap(7).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, mobNonEmpty(sc.DisplayName(), sc.Prompt, sc.ID)).FontSize(13.5).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if sc.Enabled {
							mobBadge(c, "已启用", p.Emerald, p.EmeraldSoft)
						} else {
							mobBadge(c, "已暂停", p.Muted, p.WellBg)
						}
					})
					meta := mobNonEmpty(sc.EffectiveCron(), sc.ScheduleKind, sc.NextRunAt)
					if meta != "" {
						ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
					}
					runBtn := ui.Row(c.Key("mob-sc-run-"+sc.ID)).
						Height(32).Padding(0, 12).Gap(5).Radius(8).
						Background(p.OrangeSoft).Border(1, p.Orange.Alpha(0.35)).
						AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorPointer).Label("立即执行")
					runBtn.Children(func() {
						mobSVGIcon(c, "send", 12, p.Orange)
						ui.Text(c, "立即执行").FontSize(12).FontWeight(650).TextColor(p.Orange).SingleLine()
					})
					if runBtn.Clicked() {
						m.runMobileScheduleNow(sc.ID)
					}
				})
			}
		})
	})
}

func (m *MobileApp) renderRenameSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "edit", "重命名会话")

	ui.Row(c).WidthPercent(100).Height(44).Padding(0, 12).Radius(11).Background(p.CardActive).Border(1, p.BorderStrong).AlignItems(ui.Center).Children(func() {
		in := ui.TextInputBase(c.Key("mob-rename-input"), &m.renameDraft).
			WidthPercent(100).
			FontSize(14).
			TextColor(p.Ink).
			Placeholder("输入新会话标题…").
			PlaceholderColor(p.Subtle).
			FocusRing(false).
			Label("会话新标题")
		if in.Submitted() && strings.TrimSpace(m.renameDraft) != "" {
			m.commitRenameActiveSession(snap, m.renameDraft)
		}
	})

	canSave := strings.TrimSpace(m.renameDraft) != ""
	ui.Row(c).WidthPercent(100).Gap(10).Children(func() {
		cancelBtn := ui.Row(c.Key("mob-rename-cancel")).
			Grow(1).Height(42).Radius(11).Background(p.WellBg).Border(1, p.Border).
			Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("取消")
		cancelBtn.Children(func() {
			ui.Text(c, "取消").FontSize(14).FontWeight(620).TextColor(p.Muted).SingleLine()
		})
		if cancelBtn.Clicked() {
			m.activeSessionSheet = ""
			m.Invalidate()
		}

		saveBg := p.SubmitDisabled
		saveFg := p.Subtle
		if canSave {
			saveBg = p.Orange
			saveFg = ui.Hex("#FFFFFF")
		}
		saveBtn := ui.Row(c.Key("mob-rename-save")).
			Grow(1).Height(42).Radius(11).Background(saveBg).
			Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("保存")
		saveBtn.Children(func() {
			ui.Text(c, "保存").FontSize(14).FontWeight(700).TextColor(saveFg).SingleLine()
		})
		if saveBtn.Clicked() && canSave {
			m.commitRenameActiveSession(snap, m.renameDraft)
		}
	})
}

// =============================================================================
// 4. Session Action Helpers
// =============================================================================

func (m *MobileApp) sendQuickPrompt(snap *mobileSnap, prompt string) {
	if strings.TrimSpace(prompt) == "" {
		return
	}
	m.composerInput = prompt
	m.lastSyncedStoreInput = prompt
	m.sendComposerMessage(snap)
}

func (m *MobileApp) copyActiveSessionID(snap *mobileSnap) {
	if snap == nil || !snap.HasSession || snap.Session.ID == "" {
		return
	}
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(snap.Session.ID)
	}
	m.pushToast("已复制会话 ID："+snap.Session.ID, state.ToastSuccess)
}

func (m *MobileApp) togglePinActiveSession(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	nextPinned := !snap.IsPinned
	key := snap.ActiveSessionKey
	if m.store != nil && key != "" {
		m.store.Update(func(st *state.State) {
			if st.SessionPins == nil {
				st.SessionPins = make(map[string]bool)
			}
			if nextPinned {
				st.SessionPins[key] = true
			} else {
				delete(st.SessionPins, key)
			}
		})
	}
	if nextPinned {
		m.pushToast("已置顶会话", state.ToastSuccess)
	} else {
		m.pushToast("已取消置顶", state.ToastInfo)
	}
	cl := m.Client()
	if cl == nil {
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.PinSession(ctx, aid, sid, nextPinned); err != nil {
			m.pushToast("同步置顶状态失败："+err.Error(), state.ToastError)
		}
	}()
}

func (m *MobileApp) toggleArchiveActiveSession(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	nextArchived := !snap.Session.Archived
	key := snap.ActiveSessionKey
	if m.store != nil && key != "" {
		m.store.Update(func(st *state.State) {
			if s, ok := st.Sessions[key]; ok {
				s.Archived = nextArchived
				st.Sessions[key] = s
			}
		})
	}
	if nextArchived {
		m.pushToast("已归档会话", state.ToastInfo)
	} else {
		m.pushToast("已取消归档", state.ToastSuccess)
	}
	cl := m.Client()
	if cl == nil {
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.ArchiveSession(ctx, sid, aid, nextArchived); err != nil {
			m.pushToast("归档操作失败："+err.Error(), state.ToastError)
		}
	}()
}

func (m *MobileApp) commitRenameActiveSession(snap *mobileSnap, title string) {
	title = strings.TrimSpace(title)
	if title == "" || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	if m.store != nil && key != "" {
		m.store.Update(func(st *state.State) {
			if s, ok := st.Sessions[key]; ok {
				s.Title = title
				st.Sessions[key] = s
			}
		})
	}
	m.activeSessionSheet = ""
	m.triggerHaptic()
	m.pushToast("已重命名为："+title, state.ToastSuccess)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.RenameSession(ctx, sid, aid, title); err != nil {
			m.pushToast("同步重命名失败："+err.Error(), state.ToastError)
		}
	}()
}

func (m *MobileApp) loadMobileSwarmAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	m.swarmSessionKey = key
	m.swarmLoading = true
	m.swarmErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		det, sErr := cl.GetSessionSwarmDetail(ctx, sid, aid)
		tasks, tErr := cl.ListTasks(ctx, sid, aid)
		m.mu.Lock()
		if m.swarmSessionKey == key {
			m.swarmLoading = false
			if sErr == nil {
				cp := det
				m.swarmDetail = &cp
			}
			if tErr == nil {
				m.swarmTasks = tasks
			}
			if sErr != nil && tErr != nil {
				m.swarmErr = sErr.Error()
			}
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileSchedulesAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	m.schedSessionKey = key
	m.schedLoading = true
	m.schedErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := cl.ListSessionSchedules(ctx, sid, aid)
		m.mu.Lock()
		if m.schedSessionKey == key {
			m.schedLoading = false
			if err == nil {
				m.sessionSchedules = items
			} else {
				m.schedErr = err.Error()
			}
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) runMobileScheduleNow(scheduleID string) {
	cl := m.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	m.triggerHaptic()
	m.pushToast("已触发定时任务执行", state.ToastSuccess)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := cl.RunScheduleNow(ctx, scheduleID); err != nil {
			m.pushToast("触发定时任务失败："+err.Error(), state.ToastError)
		}
	}()
}
