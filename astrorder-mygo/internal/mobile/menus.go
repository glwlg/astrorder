package mobile

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// =============================================================================
// 1. Top-Right Global Overflow Menu ("⋮" in Top Nav Bar — 1:1 MobileWorkspace.tsx:2254-2276)
// =============================================================================

func (m *MobileApp) renderGlobalOverflowMenu(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.globalMenuOpen {
		return
	}
	menuTop := max(snap.SafeTop, float32(6)) + 46
	maxH := max(float32(260), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(16))-12)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("mob-global-menu-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.14)).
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
			Width(228).
			MaxHeight(maxH).
			Radius(14).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 28, -6, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		panel.Children(func() {
			ui.Scroll(c.Key("mob-global-menu-scroll")).WidthPercent(100).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(5, 0).Children(func() {
					mobMenuSectionLabel(c, p, "星序")

					m.renderOverflowMenuItem(c, p, "g-apps", "layout-dashboard", "工作台导航", "", false, false, func() {
						m.globalMenuOpen = false
						m.activeSessionSheet = "apps"
						m.Invalidate()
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

					m.renderOverflowMenuItem(c, p, "g-ai-wizard", "sparkle", "AI 快速配置向导", "", false, false, func() {
						m.globalMenuOpen = false
						m.activeSessionSheet = "ai-wizard"
						m.loadMobileGatewayAsync()
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "g-settings", "settings", "应用设置", "", false, false, func() {
						m.globalMenuOpen = false
						m.moreSubPage = ""
						m.SetTab(TabMore)
					})

					m.renderOverflowMenuItem(c, p, "g-ios-native", "sliders", "iOS 原生设置", routeKindDisplayLabel(snap.RouteKind), false, false, func() {
						m.globalMenuOpen = false
						m.OpenSetup()
					})

					m.renderOverflowMenuItem(c, p, "g-plugins", "puzzle", "功能与插件", "", false, false, func() {
						m.globalMenuOpen = false
						m.activeSessionSheet = "plugins"
						m.loadMobilePluginsAsync()
						m.Invalidate()
					})

					mobMenuDivider(c, p)

					m.renderOverflowMenuItem(c, p, "g-qr-login", "camera", "扫码登录电脑", "", false, false, func() {
						m.globalMenuOpen = false
						m.activeSessionSheet = "qr-login"
						m.Invalidate()
					})

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "g-kernels", "cpu", "内核管理", "", false, false, func() {
							m.globalMenuOpen = false
							m.activeSessionSheet = "kernels"
							m.loadMobileKernelsAsync()
							m.Invalidate()
						})

						m.renderOverflowMenuItem(c, p, "g-accounts", "key", "账号切换", "", false, false, func() {
							m.globalMenuOpen = false
							m.moreSubPage = "accounts"
							m.activeTab = TabMore
							m.Invalidate()
						})

						m.renderOverflowMenuItem(c, p, "g-connections", "network", "连接管理", "", false, false, func() {
							m.globalMenuOpen = false
							m.activeSessionSheet = "connections"
							m.loadMobileConnectionsAsync()
							m.Invalidate()
						})

						m.renderOverflowMenuItem(c, p, "g-gateway", "sliders", "模型网关", "", false, false, func() {
							m.globalMenuOpen = false
							m.activeSessionSheet = "gateway"
							m.loadMobileGatewayAsync()
							m.Invalidate()
						})
					}

					themeIcon := "sliders"
					themeBadge := "跟随系统"
					switch snap.ThemeMode {
					case "light":
						themeIcon = "theme-sun"
						themeBadge = "浅色"
					case "dark":
						themeIcon = "theme-moon"
						themeBadge = "深色"
					}
					m.renderOverflowMenuItem(c, p, "g-theme", themeIcon, "切换主题", themeBadge, false, false, func() {
						m.globalMenuOpen = false
						m.cycleMobileThemeMode()
					})

					oledLabel := "开启 OLED 纯黑"
					if snap.OledDark {
						oledLabel = "关闭 OLED 纯黑"
					}
					m.renderOverflowMenuItem(c, p, "g-oled", "theme-moon", oledLabel, "", false, false, func() {
						m.globalMenuOpen = false
						m.oledDark = !m.oledDark
						if m.oledDark {
							m.themeMode = "dark"
							m.mu.Lock()
							m.userThemeSet = true
							m.mu.Unlock()
							m.store.SetDark(true)
							m.pushToast("已开启 OLED 纯黑深色", state.ToastInfo)
						} else {
							m.pushToast("已关闭 OLED 纯黑深色", state.ToastInfo)
						}
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "g-refresh", "refresh", "刷新", "", false, false, func() {
						m.globalMenuOpen = false
						m.refreshAllAsync()
					})

					mobMenuDivider(c, p)
					mobMenuSectionLabel(c, p, "通知")

					if !snap.NotificationsEnabled {
						m.renderOverflowMenuItem(c, p, "g-notif-enable", "bolt", "启用系统通知", "", false, false, func() {
							m.globalMenuOpen = false
							m.notificationsEnabled = true
							if mygo.App.IsReady() {
								mygo.NewNotification(mygo.NotificationOptions{
									Title: "星序通知已启用",
									Body:  "会话回复与审批提醒将实时推送到系统通知中心。",
								}).Show()
							}
							m.pushToast("已启用 iOS 系统通知", state.ToastSuccess)
							m.Invalidate()
						})
					} else {
						m.renderOverflowMenuItem(c, p, "g-notif-test", "bolt", "测试系统通知", "", false, false, func() {
							m.globalMenuOpen = false
							if mygo.App.IsReady() {
								mygo.NewNotification(mygo.NotificationOptions{
									Title: "星序通知测试",
									Body:  "iOS 原生通知通道工作正常。",
								}).Show()
							}
							m.pushToast("已发送测试通知", state.ToastSuccess)
							m.Invalidate()
						})
						m.renderOverflowMenuItem(c, p, "g-notif-disable", "x-circle", "停用系统通知", "", false, false, func() {
							m.globalMenuOpen = false
							m.notificationsEnabled = false
							m.pushToast("已停用系统通知", state.ToastInfo)
							m.Invalidate()
						})
					}
				})
			})
		})
	})
}

// =============================================================================
// 2. Session Sub-Bar Overflow Menu ("⋮" in Session Bar — 1:1 MobileWorkspace.tsx:2542-2579)
// =============================================================================

func (m *MobileApp) renderSessionOverflowMenu(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if !m.sessionMenuOpen {
		return
	}
	menuTop := max(snap.SafeTop, float32(6)) + 98
	maxH := max(float32(260), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(12))-8)

	turns := m.collectUserTurns(snap)
	hasSession := snap.HasSession

	m.mu.RLock()
	enabledSchedCount := 0
	if m.schedSessionKey == snap.ActiveSessionKey {
		for _, sc := range m.sessionSchedules {
			if sc.Enabled {
				enabledSchedCount++
			}
		}
	}
	cpCount := 0
	if m.cpSessionKey == snap.ActiveSessionKey {
		cpCount = len(m.checkpoints)
	}
	m.mu.RUnlock()

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("mob-session-menu-backdrop")).
			Absolute().
			Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, 0.14)).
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
			Width(236).
			MaxHeight(maxH).
			Radius(14).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 28, -6, ui.RGBA(0, 0, 0, 0.24)).
			Clip()

		panel.Children(func() {
			ui.Scroll(c.Key("mob-session-menu-scroll")).WidthPercent(100).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(5, 0).Children(func() {
					m.renderOverflowMenuItem(c, p, "s-continue", "send", "继续", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.sendQuickPrompt(snap, "继续")
					})

					apTrailing := ""
					if snap.ApprovalMode != "" {
						_, apTrailing, _, _ = mobApprovalModeMeta(p, snap.ApprovalMode)
					}
					m.renderOverflowMenuItem(c, p, "s-approval-mode", "approval-auto", "会话权限", apTrailing, false, !hasSession, func() {
						m.openMobileModelAndApprovalSheet(snap)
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

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "s-status", "info", "运行状态", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "status"
							m.Invalidate()
						})

						swarmLabel := "Swarm 团队"
						if strings.EqualFold(snap.Agent.Kind, "hermes") {
							swarmLabel = "子代理"
						}
						m.renderOverflowMenuItem(c, p, "s-swarm", "orbit", swarmLabel, "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "swarm"
							m.loadMobileSwarmAsync(snap)
							m.Invalidate()
						})
					}

					schedLabel := "定时任务"
					if enabledSchedCount > 0 {
						schedLabel = fmt.Sprintf("定时任务 (%d)", enabledSchedCount)
					}
					m.renderOverflowMenuItem(c, p, "s-schedules", "clock", schedLabel, "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "schedules"
						m.loadMobileSchedulesAsync(snap)
						m.Invalidate()
					})

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "s-tasks", "tasks", "任务与子代理", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "tasks"
							m.loadMobileSwarmAsync(snap)
							m.Invalidate()
						})

						m.renderOverflowMenuItem(c, p, "s-goal", "target", "目标管理", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "goal"
							m.Invalidate()
						})
					}

					m.renderOverflowMenuItem(c, p, "s-workbench", "folder-open", "工作区", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						if m.wbTab == "" {
							m.wbTab = "git"
						}
						m.activeSessionSheet = "workbench"
						m.loadMobileWorkbenchAsync(snap)
						m.Invalidate()
					})

					if !snap.OfficeMode && (!hasSession || strings.TrimSpace(snap.Session.Workspace) != "") {
						cpLabel := "代码检查点"
						if cpCount > 0 {
							cpLabel = fmt.Sprintf("代码检查点 (%d)", cpCount)
						}
						m.renderOverflowMenuItem(c, p, "s-checkpoints", "git-commit", cpLabel, "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "checkpoints"
							m.loadMobileCheckpointsAsync(snap)
							m.Invalidate()
						})
					}

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "s-accounts", "key", "账号切换", "", false, false, func() {
							m.sessionMenuOpen = false
							m.moreSubPage = "accounts"
							m.activeTab = TabMore
							m.Invalidate()
						})

						m.renderOverflowMenuItem(c, p, "s-blackboard", "blackboard", "黑板", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "blackboard"
							m.loadMobileBlackboardAsync(snap)
							m.Invalidate()
						})
					}

					m.renderOverflowMenuItem(c, p, "s-browser", "globe", "浏览器镜像", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.activeSessionSheet = "browser"
						m.loadMobileBrowserAsync()
						m.Invalidate()
					})

					m.renderOverflowMenuItem(c, p, "s-rename", "edit", "重命名", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.renameDraft = mobileDisplaySessionTitle(snap.Session)
						m.activeSessionSheet = "rename"
						m.Invalidate()
					})

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "s-copy-id", "copy", "复制 ID", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.copyActiveSessionID(snap)
						})
					}

					m.renderOverflowMenuItem(c, p, "s-summarize", "book", "总结进展", "", false, !hasSession, func() {
						m.sessionMenuOpen = false
						m.sendQuickPrompt(snap, "帮我总结当前会话的最新进展与遗留事项")
					})

					if !snap.OfficeMode {
						m.renderOverflowMenuItem(c, p, "s-handoff", "handoff", "交接", "", false, !hasSession, func() {
							m.sessionMenuOpen = false
							m.activeSessionSheet = "handoff"
							m.Invalidate()
						})
					}

					mobMenuSectionLabel(c, p, "内容区斜滑切换开放会话")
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
	ui.Box(c).WidthPercent(100).Padding(4, 14, 3, 14).Children(func() {
		ui.Text(c, title).FontSize(11).FontWeight(650).TextColor(p.Subtle).SingleLine()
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
		Height(33).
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
		mobSVGIcon(c, icon, 15.5, icCol)
		ui.Text(c, label).
			FontSize(13.5).
			FontWeight(560).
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
// 3. Backing Detail Bottom Sheets for Both Global & Session Menus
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
			Label("关闭详情弹窗")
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
			// Global Menu Sheets
			case "apps":
				m.renderAppsNavSheetBody(c, p, snap)
			case "ai-wizard":
				m.renderAIWizardSheetBody(c, p, snap)
			case "plugins":
				m.renderPluginsSheetBody(c, p, snap)
			case "qr-login":
				m.renderQRLoginSheetBody(c, p, snap)
			case "kernels":
				m.renderKernelsSheetBody(c, p, snap)
			case "connections":
				m.renderConnectionsSheetBody(c, p, snap)
			case "gateway":
				m.renderGatewaySheetBody(c, p, snap)

			// Session Menu Sheets
			case "draft-shelf":
				m.renderDraftShelfSheetBody(c, p, snap)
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
			case "tasks":
				m.renderTasksSheetBody(c, p, snap)
			case "goal":
				m.renderGoalSheetBody(c, p, snap)
			case "workbench":
				m.renderWorkbenchSheetBody(c, p, snap)
			case "checkpoints":
				m.renderCheckpointsSheetBody(c, p, snap)
			case "blackboard":
				m.renderBlackboardSheetBody(c, p, snap)
			case "browser":
				m.renderBrowserMirrorSheetBody(c, p, snap)
			case "rename":
				m.renderRenameSheetBody(c, p, snap)
			case "handoff":
				m.renderHandoffSheetBody(c, p, snap)
			case "new-session":
				m.renderNewSessionSheetBody(c, p, snap)
			case "new-noosphere-session":
				m.renderNewNoosphereSessionSheetBody(c, p, snap)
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

// --- Global Sheet 1: 工作台导航 (1:1 MobileWorkspace.tsx m-apps-grid) ---

func (m *MobileApp) renderAppsNavSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "layout-dashboard", "工作台导航")

	type appTile struct {
		key, skeuo, icon, label string
		badge                   int
		accent                  ui.Color
		active                  bool
		onTap                   func()
	}

	inNooChat := snap.ActiveTab == TabChat && mobIsNoosphereChat(snap)
	webID := m.WebOverlayID()

	tiles := []appTile{
		{key: "chat", skeuo: "chat", icon: "chat", label: "对话", active: snap.ActiveTab == TabChat && !inNooChat && webID == "", onTap: func() {
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					st.Noosphere.ChatHomeActive = false
				})
			}
			m.SetTab(TabChat)
		}},
		{key: "noosphere-chat", skeuo: "sparkle", icon: "sparkles", label: "识海对话", accent: p.Violet, active: inNooChat && webID == "", onTap: func() {
			m.openNoosphereChat(m.mobActiveNoosphereRealmID(snap))
		}},
		{key: "noosphere", skeuo: "noosphere", icon: "noosphere", label: "识海", badge: snap.PendingNoosphere, accent: p.Violet, active: snap.ActiveTab == TabNoosphere && webID == "", onTap: func() {
			m.SetTab(TabNoosphere)
		}},
		{key: "noosphere-avatar", skeuo: "brain", icon: "mic", label: "识海化身", accent: p.Violet, active: webID == "noosphere-avatar", onTap: func() {
			m.openNoosphereAvatar(m.mobActiveNoosphereRealmID(snap))
		}},
		{key: "inbox", skeuo: "inbox", icon: "tasks", label: "待办", badge: snap.PendingInboxCount, active: snap.ActiveTab == TabInbox && webID == "", onTap: func() {
			m.SetTab(TabInbox)
		}},
		{key: "meetings", skeuo: "meetings", icon: "mic", label: "会议", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "meetings" && webID == "", onTap: func() {
			m.CloseWebOverlay()
			m.activeSessionSheet = ""
			m.moreSubPage = "meetings"
			m.activeTab = TabMore
			m.Invalidate()
		}},
		{key: "digest", skeuo: "digest", icon: "book", label: "复盘", active: webID == "digest", onTap: func() {
			m.openMobileWebPage("digest", "复盘", "/digest?embed=1", false)
		}},
	}

	if !snap.OfficeMode {
		tiles = append(tiles,
			appTile{key: "groups", skeuo: "groups", icon: "orbit", label: "群聊", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "bots" && webID == "", onTap: func() {
				m.CloseWebOverlay()
				m.activeSessionSheet = ""
				m.moreSubPage = "bots"
				m.activeTab = TabMore
				m.Invalidate()
			}},
			appTile{key: "bots-studio", skeuo: "bot", icon: "bot", label: "Bot 工作室", active: webID == "bots-studio", onTap: func() {
				m.openMobileWebPage("bots-studio", "Bot 工作室", "/bots?embed=1", false)
			}},
			appTile{key: "learning", skeuo: "learning", icon: "compass", label: "成长雷达", active: webID == "learning", onTap: func() {
				m.openMobileWebPage("learning", "成长雷达", "/learning?embed=1", false)
			}},
			appTile{key: "analytics", skeuo: "analytics", icon: "chart-line", label: "用量统计", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "analytics" && webID == "", onTap: func() {
				m.CloseWebOverlay()
				m.activeSessionSheet = ""
				m.moreSubPage = "analytics"
				m.activeTab = TabMore
				m.Invalidate()
			}},
			appTile{key: "accounts", skeuo: "accounts", icon: "key", label: "账号与配额", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "accounts" && webID == "", onTap: func() {
				m.CloseWebOverlay()
				m.activeSessionSheet = ""
				m.moreSubPage = "accounts"
				m.activeTab = TabMore
				m.Invalidate()
			}},
			appTile{key: "backups", skeuo: "backups", icon: "archive", label: "备份同步", active: webID == "backups", onTap: func() {
				m.openMobileWebPage("backups", "备份同步", "/backups?embed=1", false)
			}},
			appTile{key: "im-bridge", skeuo: "channels", icon: "globe", label: "消息通道", active: webID == "im-bridge", onTap: func() {
				m.openMobileWebPage("im-bridge", "消息通道", "/im-bridge?embed=1", false)
			}},
			appTile{key: "web-sentinel", skeuo: "web-sentinel", icon: "eye", label: "网页哨兵", active: webID == "web-sentinel", onTap: func() {
				m.openMobileWebPage("web-sentinel", "网页哨兵", "/web-sentinel?embed=1", false)
			}},
			appTile{key: "colab-compute", skeuo: "compute", icon: "bolt", label: "Colab 算力", active: webID == "colab-compute", onTap: func() {
				m.openMobileWebPage("colab-compute", "Colab 算力台", "/colab-compute?embed=1", false)
			}},
			appTile{key: "studio", skeuo: "desktop", icon: "layout-dashboard", label: "工位大厅", active: webID == "studio", onTap: func() {
				m.openMobileWebPage("studio", "工位大厅", "/studio?embed=1", false)
			}},
		)
	}

	tiles = append(tiles,
		appTile{key: "plugins", skeuo: "plugins", icon: "puzzle", label: "功能与插件", onTap: func() {
			m.activeSessionSheet = "plugins"
			m.loadMobilePluginsAsync()
			m.Invalidate()
		}},
		appTile{key: "settings", skeuo: "settings", icon: "settings", label: "应用设置", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "" && webID == "", onTap: func() {
			m.moreSubPage = ""
			m.SetTab(TabMore)
		}},
	)

	gridMaxH := max(float32(280), snap.ViewportH*0.66)
	ui.Scroll(c.Key("mob-apps-scroll")).WidthPercent(100).MaxHeight(gridMaxH).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).PaddingBottom(4).Children(func() {
			for rowIdx := 0; rowIdx < len(tiles); rowIdx += 3 {
				end := min(rowIdx+3, len(tiles))
				rowTiles := tiles[rowIdx:end]
				ui.Row(c.Key(fmt.Sprintf("mob-apps-row-%d", rowIdx))).WidthPercent(100).Gap(8).Children(func() {
					for _, t := range rowTiles {
						t := t
						bg := p.CardActive
						border := p.Border
						icCol := p.Ink
						if t.accent.A > 0 {
							icCol = t.accent
						}
						if t.active {
							bg = p.OrangeSoft
							border = p.Orange
							icCol = p.Orange
							if t.accent.A > 0 {
								bg = p.VioletSoft
								border = p.Violet
								icCol = p.Violet
							}
						}
						card := ui.Column(c.Key("mob-app-tile-"+t.key)).
							Grow(1).
							MinWidth(0).
							Height(72).
							Padding(8, 4).
							Gap(5).
							Radius(13).
							Background(bg).
							Border(1, border).
							Justify(ui.Center).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label(t.label)
						if card.Hovered() || card.Pressed() {
							card.Background(p.CardHover)
						}
						card.Children(func() {
							mobSkeuoIcon(c, t.skeuo, t.icon, 24, icCol)
							ui.Text(c, t.label).FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
							if t.badge > 0 {
								ui.Box(c).
									Absolute().
									Top(5).Right(7).
									MinWidth(17).Height(17).
									Padding(0, 4).
									Radius(99).
									Background(p.Orange).
									Center().
									Children(func() {
										ui.Text(c, fmt.Sprintf("%d", t.badge)).Font("monospace").FontSize(9.5).FontWeight(750).TextColor(ui.Hex("#FFFFFF")).SingleLine()
									})
							}
						})
						if card.Clicked() {
							m.triggerHaptic()
							t.onTap()
						}
					}
					for pad := len(rowTiles); pad < 3; pad++ {
						ui.Box(c).Grow(1).MinWidth(0)
					}
				})
			}
		})
	})
}

// --- Global Sheet 2: AI 快速配置向导 ---

func (m *MobileApp) renderAIWizardSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "sparkle", "AI 快速配置向导")

	m.mu.RLock()
	gw := m.gatewayCfg
	m.mu.RUnlock()

	stepRow := func(key, title, desc, badge string, done bool, onTap func()) {
		row := ui.Row(c.Key("mob-wiz-"+key)).
			WidthPercent(100).
			Padding(11, 12).
			Gap(10).
			Radius(12).
			Background(p.CardActive).
			Border(1, p.Border).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(title)
		if row.Hovered() || row.Pressed() {
			row.Background(p.CardHover)
		}
		row.Children(func() {
			ic := "circle"
			icCol := p.Orange
			if done {
				ic = "check-circle"
				icCol = p.Emerald
			} else {
				ic = "sparkle"
			}
			mobSVGIcon(c, ic, 18, icCol)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine()
				ui.Text(c, desc).FontSize(11.5).TextColor(p.Muted).Wrap()
			})
			mobBadge(c, badge, icCol, p.WellBg)
		})
		if row.Clicked() && onTap != nil {
			m.triggerHaptic()
			onTap()
		}
	}

	ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
		connBadge := "未连接"
		if snap.Connected {
			connBadge = "已连接"
		}
		stepRow("server", "1. 服务器与智能路由", "配置内网 / 公网双通道与 Bearer Token", connBadge, snap.Connected, func() {
			m.activeSessionSheet = ""
			m.OpenSetup()
		})

		gwDesc := "配置 OpenCodex / Magpie 模型网关与推理端点"
		gwDone := false
		if gw != nil && (gw.InferenceURL != "" || gw.ManagementURL != "") {
			gwDesc = mobNonEmpty(gw.GatewayType, "gateway") + " · " + mobNonEmpty(gw.InferenceURL, gw.ManagementURL)
			gwDone = true
		}
		stepRow("gateway", "2. 模型网关与推理线路", gwDesc, mobTernary(gwDone, "已配置", "去配置"), gwDone, func() {
			m.activeSessionSheet = "gateway"
			m.loadMobileGatewayAsync()
			m.Invalidate()
		})

		stepRow("accounts", "3. Agent 多账号与配额", fmt.Sprintf("当前已接入 %d 个 Agent 运行时", len(snap.Agents)), "管理", len(snap.Agents) > 0, func() {
			m.activeSessionSheet = ""
			m.moreSubPage = "accounts"
			m.activeTab = TabMore
			m.Invalidate()
		})

		stepRow("plugins", "4. 扩展能力与插件开关", "按需启用识海、黑板、浏览器镜像与会议录音插件", "配置", false, func() {
			m.activeSessionSheet = "plugins"
			m.loadMobilePluginsAsync()
			m.Invalidate()
		})
	})
}

// --- Global Sheet 3: 功能与插件 ---

func (m *MobileApp) renderPluginsSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "puzzle", "功能与插件")

	m.mu.RLock()
	loading := m.pluginsLoading
	items := append([]api.PluginSummary(nil), m.plugins...)
	errMsg := m.pluginsErr
	m.mu.RUnlock()

	if loading && len(items) == 0 {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在加载插件目录…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-plugins-scroll")).WidthPercent(100).MaxHeight(430).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(items) == 0 && errMsg == "" {
				ui.Box(c).WidthPercent(100).Padding(20).Center().Children(func() {
					ui.Text(c, "暂无可配置的扩展插件").FontSize(13).TextColor(p.Muted)
				})
				return
			}
			for _, pl := range items {
				pl := pl
				ui.Row(c.Key("mob-pl-"+pl.ID)).
					WidthPercent(100).
					Padding(10, 12).
					Gap(10).
					Radius(12).
					Background(p.CardActive).
					Border(1, p.Border).
					AlignItems(ui.Center).
					Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, mobNonEmpty(pl.Name, pl.ID)).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
								if pl.Version != "" {
									mobBadge(c, "v"+pl.Version, p.Muted, p.WellBg)
								}
							})
							if pl.Description != "" {
								ui.Text(c, mobFirstLine(pl.Description, 72)).FontSize(11.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
							}
						})
						enabled := pl.Enabled
						sw := ui.Switch(c.Key("mob-pl-sw-"+pl.ID), &enabled).Label("切换插件 " + mobNonEmpty(pl.Name, pl.ID))
						if sw.Changed() {
							m.toggleMobilePluginAsync(pl.ID, enabled)
						}
					})
			}
		})
	})
}

// --- Global Sheet 4: 扫码登录电脑 ---

func (m *MobileApp) renderQRLoginSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "camera", "扫码登录电脑")

	ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
		ui.Column(c).WidthPercent(100).Padding(12).Gap(5).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
			ui.Text(c, "桌面端快捷配对与授权").FontSize(13.5).FontWeight(650).TextColor(p.Ink)
			ui.Text(c, "扫描或粘贴电脑端星序显示的 astrorder:// 授权链接，即可直接完成登录配对。").FontSize(12).TextColor(p.Muted).Wrap()
		})

		ui.Row(c).WidthPercent(100).Height(44).Padding(0, 12).Radius(11).Background(p.CardActive).Border(1, p.BorderStrong).AlignItems(ui.Center).Children(func() {
			ui.TextInputBase(c.Key("mob-qr-input"), &m.qrInputDraft).
				WidthPercent(100).
				FontSize(13.5).
				TextColor(p.Ink).
				Placeholder("粘贴 astrorder:// 配对链接或登录码…").
				PlaceholderColor(p.Subtle).
				FocusRing(false).
				Label("扫码授权链接")
		})

		ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
			pasteBtn := ui.Row(c.Key("mob-qr-paste")).
				Grow(1).Height(42).Radius(11).Background(p.CardActive).Border(1, p.BorderStrong).
				Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("读取剪贴板")
			pasteBtn.Children(func() {
				mobSVGIcon(c, "copy", 14, p.Muted)
				ui.Text(c, "读取剪贴板").FontSize(13).FontWeight(620).TextColor(p.Ink).SingleLine()
			})
			if pasteBtn.Clicked() {
				m.triggerHaptic()
				if mygo.App.IsReady() {
					if txt := strings.TrimSpace(mygo.Clipboard.ReadText()); txt != "" {
						m.qrInputDraft = txt
						m.Invalidate()
					} else {
						m.pushToast("剪贴板暂无链接", state.ToastInfo)
					}
				}
			}

			applyBtn := ui.Row(c.Key("mob-qr-apply")).
				Grow(1).Height(42).Radius(11).Background(p.Orange).
				Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("确认授权")
			applyBtn.Children(func() {
				mobSVGIcon(c, "check", 14, ui.Hex("#FFFFFF"))
				ui.Text(c, "确认授权").FontSize(13).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			})
			if applyBtn.Clicked() {
				raw := strings.TrimSpace(m.qrInputDraft)
				if raw == "" {
					m.pushToast("请先输入或粘贴授权链接", state.ToastError)
				} else {
					m.activeSessionSheet = ""
					m.qrInputDraft = ""
					m.HandleOpenURL(raw)
					m.Invalidate()
				}
			}
		})
	})
}

// --- Global Sheet 5: 内核管理 ---

func (m *MobileApp) renderKernelsSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "cpu", "内核管理")

	m.mu.RLock()
	loading := m.kernelsLoading
	st := m.kernelsStatus
	errMsg := m.kernelsErr
	m.mu.RUnlock()

	if loading && st == nil {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在检测大小内核运行状态…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-kernels-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(st) == 0 && errMsg == "" {
				ui.Box(c).WidthPercent(100).Padding(20).Center().Children(func() {
					ui.Text(c, "暂未获取到内核状态").FontSize(13).TextColor(p.Muted)
				})
			} else if len(st) > 0 {
				keys := make([]string, 0, len(st))
				for k := range st {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					val := st[k]
					ui.Column(c.Key("mob-kern-"+k)).WidthPercent(100).Padding(11, 12).Gap(4).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
						if sub, ok := val.(map[string]any); ok {
							title := mobNonEmpty(mobAnyStr(sub["label"]), mobAnyStr(sub["name"]), k)
							statusStr := mobNonEmpty(mobAnyStr(sub["status"]), mobAnyStr(sub["state"]), "running")
							ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, title).FontSize(13.5).FontWeight(680).TextColor(p.Ink).Grow(1).SingleLine()
								mobBadge(c, statusStr, p.Emerald, p.EmeraldSoft)
							})
							var details []string
							if v := mobAnyStr(sub["version"]); v != "" {
								details = append(details, "版本 "+v)
							}
							if pid := mobAnyStr(sub["pid"]); pid != "" {
								details = append(details, "PID "+pid)
							}
							if addr := mobAnyStr(sub["url"]); addr != "" {
								details = append(details, addr)
							}
							if len(details) > 0 {
								ui.Text(c, strings.Join(details, " · ")).Font("monospace").FontSize(11).TextColor(p.Muted).Wrap()
							}
						} else {
							ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
								ui.Text(c, k).FontSize(13).FontWeight(620).TextColor(p.Ink).Grow(1).SingleLine()
								ui.Text(c, fmt.Sprintf("%v", val)).Font("monospace").FontSize(12).TextColor(p.Muted).SingleLine()
							})
						}
					})
				}
			}

			refBtn := ui.Row(c.Key("mob-kernels-refresh")).
				WidthPercent(100).Height(40).Radius(11).Background(p.CardActive).Border(1, p.BorderStrong).
				Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("刷新内核状态")
			refBtn.Children(func() {
				mobSVGIcon(c, "refresh", 14, p.Orange)
				ui.Text(c, "刷新内核状态").FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
			})
			if refBtn.Clicked() {
				m.triggerHaptic()
				m.loadMobileKernelsAsync()
			}
		})
	})
}

// --- Global Sheet 6: 连接管理 ---

func (m *MobileApp) renderConnectionsSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "network", "连接管理")

	m.mu.RLock()
	loading := m.connectionsLoading
	conn := m.connectionsSnap
	errMsg := m.connectionsErr
	m.mu.RUnlock()

	if loading && conn == nil {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取 Local / WSL / SSH 环境连接…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-conn-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if conn != nil {
				if len(conn.Local) > 0 {
					ui.Row(c.Key("mob-conn-local")).WidthPercent(100).Padding(11, 12).Gap(8).Radius(12).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
						theme.StatusDot(c, p.Emerald, 8)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, "本机环境 (Local)").FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine()
							ui.Text(c, mobNonEmpty(mobAnyStr(conn.Local["workspace"]), mobAnyStr(conn.Local["platform"]), "已就绪")).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
						})
						mobBadge(c, "online", p.Emerald, p.EmeraldSoft)
					})
				}
				for idx, w := range conn.WSL {
					name := mobNonEmpty(mobAnyStr(w["distro"]), mobAnyStr(w["name"]), fmt.Sprintf("WSL #%d", idx+1))
					stateStr := mobNonEmpty(mobAnyStr(w["state"]), "connected")
					ui.Row(c.Key(fmt.Sprintf("mob-conn-wsl-%d", idx))).WidthPercent(100).Padding(11, 12).Gap(8).Radius(12).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
						theme.StatusDot(c, p.Blue, 8)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, "WSL · "+name).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine()
							if ws := mobAnyStr(w["workspace"]); ws != "" {
								ui.Text(c, ws).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
							}
						})
						mobBadge(c, stateStr, p.Blue, p.BlueSoft)
					})
				}
				for _, s := range conn.SSH {
					s := s
					dot := p.Subtle
					if s.Connected || s.State == "connected" {
						dot = p.Emerald
					}
					ui.Row(c.Key("mob-conn-ssh-"+s.ID)).WidthPercent(100).Padding(11, 12).Gap(8).Radius(12).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
						theme.StatusDot(c, dot, 8)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, mobNonEmpty(s.DisplayName, s.ProfileName, s.Host, s.ID)).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…")
							hostLine := s.Host
							if s.User != "" {
								hostLine = s.User + "@" + hostLine
							} else if s.Username != "" {
								hostLine = s.Username + "@" + hostLine
							}
							if s.Port > 0 && s.Port != 22 {
								hostLine = fmt.Sprintf("%s:%d", hostLine, s.Port)
							}
							ui.Text(c, mobNonEmpty(hostLine, s.Workspace, "SSH")).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…")
						})
						mobBadge(c, mobNonEmpty(s.State, mobTernary(s.Connected, "connected", "idle")), p.Ink, p.WellBg)
					})
				}
				if len(conn.Local) == 0 && len(conn.WSL) == 0 && len(conn.SSH) == 0 {
					ui.Box(c).WidthPercent(100).Padding(20).Center().Children(func() {
						ui.Text(c, "暂无已配置的远程连接").FontSize(13).TextColor(p.Muted)
					})
				}
			}
		})
	})
}

// --- Global Sheet 7: 模型网关 ---

func (m *MobileApp) renderGatewaySheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "sliders", "模型网关")

	m.mu.RLock()
	loading := m.gatewayLoading
	gw := m.gatewayCfg
	errMsg := m.gatewayErr
	m.mu.RUnlock()

	if loading && gw == nil {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取模型网关配置…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	if errMsg != "" {
		ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
			ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
		})
	}

	kvRow := func(label, val string) {
		ui.Row(c).WidthPercent(100).Padding(9, 12).Gap(8).BorderWidth(0, 0, 1, 0).BorderColor(p.Border).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(p.Muted).Width(84).Shrink(0).SingleLine()
			ui.Text(c, mobNonEmpty(val, "未配置")).Font("monospace").FontSize(12).TextColor(p.Ink).Grow(1).MinWidth(0).Wrap()
		})
	}

	ui.Column(c).WidthPercent(100).Radius(12).Background(p.CardActive).Border(1, p.Border).Clip().Children(func() {
		if gw != nil {
			kvRow("网关类型", gw.GatewayType)
			kvRow("推理地址", gw.InferenceURL)
			kvRow("管理地址", gw.ManagementURL)
			kvRow("统计地址", gw.StatisticsURL)
			kvRow("推理密钥", gw.MaskedKey)
			kvRow("管理密钥", gw.MaskedManagementKey)
		} else {
			kvRow("网关状态", "尚未配置模型网关")
		}
	})
}

// --- Session Sheet 1: 提问目录 ---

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

// --- Session Sheet 2: 展开长消息编辑 ---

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

// --- Session Sheet 3: 运行状态 ---

func (m *MobileApp) renderStatusSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "info", "运行状态")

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

// --- Session Sheet 4: Swarm 团队 ---

func (m *MobileApp) renderSwarmSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	title := "Swarm 团队"
	if strings.EqualFold(snap.Agent.Kind, "hermes") {
		title = "子代理"
	}
	m.renderDetailSheetHeader(c, p, "orbit", title)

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

// --- Session Sheet 5: 定时任务 ---

func (m *MobileApp) renderSchedulesSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "clock", "定时任务")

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

// --- Session Sheet 6: 任务与子代理 ---

func (m *MobileApp) renderTasksSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "tasks", "任务与子代理")

	m.mu.RLock()
	loading := m.swarmLoading
	tasks := append([]api.Task(nil), m.swarmTasks...)
	errMsg := m.swarmErr
	m.mu.RUnlock()

	if loading && len(tasks) == 0 && len(snap.Commands) == 0 {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在加载任务与子代理记录…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-tasks-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(snap.Commands) > 0 {
				mobSectionTitle(c, p, "排队命令", fmt.Sprintf("%d 条", len(snap.Commands)))
				for _, cmd := range snap.Commands {
					cmd := cmd
					ui.Row(c.Key("mob-tk-cmd-"+cmd.ID)).WidthPercent(100).Padding(9, 12).Gap(8).Radius(11).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
						ui.Text(c, mobNonEmpty(mobFirstLine(cmd.Text, 64), cmd.Action)).FontSize(13).FontWeight(580).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						mobBadge(c, mobNonEmpty(cmd.State, "queued"), p.Amber, p.AmberSoft)
					})
				}
			}
			if len(tasks) > 0 {
				mobSectionTitle(c, p, "运行任务与子代理", fmt.Sprintf("%d 项", len(tasks)))
				for _, tk := range tasks {
					tk := tk
					badgeCol := p.Blue
					badgeBg := p.BlueSoft
					if tk.Status == "completed" {
						badgeCol = p.Emerald
						badgeBg = p.EmeraldSoft
					} else if tk.Status == "failed" {
						badgeCol = p.Red
						badgeBg = p.RedSoft
					}
					ui.Column(c.Key("mob-tk-item-"+tk.ID)).WidthPercent(100).Padding(10, 12).Gap(4).Radius(11).Background(p.CardActive).Border(1, p.Border).Children(func() {
						ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, mobNonEmpty(tk.Title, tk.Kind, tk.ID)).FontSize(13.5).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							mobBadge(c, mobNonEmpty(tk.Status, "running"), badgeCol, badgeBg)
						})
						if tk.Command != "" {
							ui.Text(c, mobFirstLine(tk.Command, 96)).Font("monospace").FontSize(11).TextColor(p.Muted).Wrap()
						}
					})
				}
			}
			if len(tasks) == 0 && len(snap.Commands) == 0 && errMsg == "" {
				ui.Column(c).WidthPercent(100).Padding(22, 12).AlignItems(ui.Center).Gap(6).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					mobSVGIcon(c, "tasks", 22, p.Subtle)
					ui.Text(c, "当前会话暂无任务记录").FontSize(13).FontWeight(600).TextColor(p.Muted)
				})
			}
		})
	})
}

// --- Session Sheet 7: 目标管理 ---

func (m *MobileApp) renderGoalSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "target", "目标管理")

	ui.Column(c).WidthPercent(100).Gap(10).Children(func() {
		if m.goalObjective != "" {
			ui.Column(c).WidthPercent(100).Padding(11, 12).Gap(4).Radius(12).Background(p.OrangeSoft).Border(1, p.Orange.Alpha(0.35)).Children(func() {
				ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "当前长程目标").FontSize(12).FontWeight(700).TextColor(p.Orange).Grow(1).SingleLine()
					mobBadge(c, mobNonEmpty(m.goalStatus, "active"), p.Orange, p.CardBg)
				})
				ui.Text(c, m.goalObjective).FontSize(13).TextColor(p.Ink).Wrap()
			})
		}

		ui.Box(c).WidthPercent(100).Padding(10, 12).Radius(12).Background(p.CardActive).Border(1, p.BorderStrong).Children(func() {
			ui.TextAreaBase(c.Key("mob-goal-input"), &m.goalDraft).
				WidthPercent(100).
				Lines(3, 6).
				FontSize(13.5).
				LineHeight(1.42).
				TextColor(p.Ink).
				Placeholder("输入本会话的长程自动推进目标（Goal Mode）…").
				PlaceholderColor(p.Subtle).
				FocusRing(false).
				Label("会话目标内容")
		})

		ui.Row(c).WidthPercent(100).Gap(8).Children(func() {
			clearBtn := ui.Row(c.Key("mob-goal-clear")).
				Height(42).Padding(0, 14).Radius(11).Background(p.WellBg).Border(1, p.Border).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("清除目标")
			clearBtn.Children(func() {
				ui.Text(c, "清除目标").FontSize(13).FontWeight(620).TextColor(p.Muted).SingleLine()
			})
			if clearBtn.Clicked() {
				m.clearMobileGoalAsync(snap)
			}

			saveBtn := ui.Row(c.Key("mob-goal-save")).
				Grow(1).Height(42).Radius(11).Background(p.Orange).
				Justify(ui.Center).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Label("保存并启用目标")
			saveBtn.Children(func() {
				mobSVGIcon(c, "target", 14, ui.Hex("#FFFFFF"))
				ui.Text(c, "保存并启用目标").FontSize(13.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			})
			if saveBtn.Clicked() {
				obj := strings.TrimSpace(m.goalDraft)
				if obj == "" {
					m.pushToast("请输入目标描述", state.ToastError)
				} else {
					m.saveMobileGoalAsync(snap, obj)
				}
			}
		})
	})
}

// --- Session Sheet 8: 工作区 (Git 变更 + 工作区文件树) ---

func (m *MobileApp) renderWorkbenchSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "folder-open", "工作区")

	m.mu.RLock()
	loading := m.wbLoading
	gitSt := m.wbGitStatus
	files := append([]api.FileTreeEntry(nil), m.wbFiles...)
	errMsg := m.wbErr
	m.mu.RUnlock()

	if m.wbTab == "" {
		m.wbTab = "git"
	}

	// Segment selector: Git 变更 | 文件树
	ui.Row(c).WidthPercent(100).Gap(6).Padding(3).Radius(10).Background(p.WellBg).Children(func() {
		segBtn := func(id, label string) {
			active := m.wbTab == id
			bg := ui.Transparent
			fg := p.Muted
			if active {
				bg = p.CardBg
				fg = p.Ink
			}
			b := ui.Row(c.Key("mob-wb-seg-"+id)).
				Grow(1).Height(32).Radius(8).Background(bg).
				Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(label)
			b.Children(func() {
				ui.Text(c, label).FontSize(12.5).FontWeight(650).TextColor(fg).SingleLine()
			})
			if b.Clicked() {
				m.wbTab = id
				m.triggerHaptic()
				m.Invalidate()
			}
		}
		segBtn("git", "Git 变更")
		segBtn("files", "工作区文件")
	})

	if loading && gitSt == nil && len(files) == 0 {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取工作区 Git 与文件树…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-wb-scroll")).WidthPercent(100).MaxHeight(390).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}

			if ws := strings.TrimSpace(snap.Session.Workspace); ws != "" {
				ui.Text(c, ws).Font("monospace").FontSize(11).TextColor(p.Subtle).Wrap()
			}

			if m.wbTab == "git" {
				if gitSt != nil {
					ui.Row(c).WidthPercent(100).Padding(9, 12).Gap(8).Radius(11).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
						mobSVGIcon(c, "git-branch", 14, p.Orange)
						ui.Text(c, mobNonEmpty(gitSt.EffectiveBranch(), "HEAD")).Font("monospace").FontSize(12.5).FontWeight(700).TextColor(p.Ink).Grow(1).SingleLine().Ellipsis("…")
						if gitSt.Insertions > 0 || gitSt.Deletions > 0 {
							ui.Text(c, fmt.Sprintf("+%d -%d", gitSt.Insertions, gitSt.Deletions)).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(p.Emerald).SingleLine()
						}
					})
					if len(gitSt.Files) == 0 {
						ui.Box(c).WidthPercent(100).Padding(18).Center().Children(func() {
							ui.Text(c, "工作区干净，暂无未提交变更").FontSize(12.5).TextColor(p.Muted)
						})
					} else {
						for _, f := range gitSt.Files {
							f := f
							ui.Row(c.Key("mob-git-f-"+f.Path)).WidthPercent(100).Padding(8, 11).Gap(8).Radius(10).Background(p.CardActive).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
								mobBadge(c, mobNonEmpty(f.Status, "M"), p.Orange, p.OrangeSoft)
								ui.Text(c, f.Path).Font("monospace").FontSize(11.5).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							})
						}
					}
				} else if errMsg == "" {
					ui.Box(c).WidthPercent(100).Padding(18).Center().Children(func() {
						ui.Text(c, "当前会话未绑定 Git 仓库").FontSize(12.5).TextColor(p.Muted)
					})
				}
			} else {
				if len(files) == 0 {
					ui.Box(c).WidthPercent(100).Padding(18).Center().Children(func() {
						ui.Text(c, "暂无可展示的工作区文件").FontSize(12.5).TextColor(p.Muted)
					})
				} else {
					for _, e := range files {
						e := e
						ic := "file"
						icCol := p.Muted
						if e.IsDir {
							ic = "folder"
							icCol = p.Orange
						} else {
							switch mobClassifyFileKind(e.Path) {
							case mobFileKindVideo:
								ic = "video"
								icCol = p.Orange
							case mobFileKindImage:
								ic = "image"
								icCol = p.Blue
							case mobFileKindAudio:
								ic = "music"
								icCol = p.Orange
							}
						}
						rowBtn := ui.ButtonBase(c.Key("mob-file-"+e.Path)).
							WidthPercent(100).
							Padding(8, 11).
							Gap(8).
							Radius(10).
							Background(p.CardActive).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("打开文件 " + mobNonEmpty(e.Name, e.Path))
						if rowBtn.Pressed() || rowBtn.Hovered() {
							rowBtn.Background(p.CardHover)
						}
						rowBtn.Children(func() {
							mobSVGIcon(c, ic, 14, icCol)
							ui.Text(c, mobNonEmpty(e.Name, e.Path)).Font("monospace").FontSize(12).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							mobSVGIcon(c, "chevron-right", 13, p.Subtle)
						})
						if rowBtn.Clicked() {
							m.openMobileFileLink(e.Path, snap)
						}
					}
				}
			}
		})
	})
}

// --- Session Sheet 9: 代码检查点 ---

func (m *MobileApp) renderCheckpointsSheetBody(c *ui.Context, p theme.Palette, _ *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "git-commit", "代码检查点")

	m.mu.RLock()
	loading := m.cpLoading
	items := append([]api.SessionCheckpoint(nil), m.checkpoints...)
	errMsg := m.cpErr
	m.mu.RUnlock()

	if loading && len(items) == 0 {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取代码检查点历史…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-cp-scroll")).WidthPercent(100).MaxHeight(420).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(items) == 0 && errMsg == "" {
				ui.Column(c).WidthPercent(100).Padding(22, 12).AlignItems(ui.Center).Gap(6).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					mobSVGIcon(c, "git-commit", 22, p.Subtle)
					ui.Text(c, "当前会话暂无代码检查点").FontSize(13).FontWeight(600).TextColor(p.Muted)
				})
				return
			}
			for _, cp := range items {
				cp := cp
				ui.Column(c.Key("mob-cp-"+cp.ID)).WidthPercent(100).Padding(10, 12).Gap(4).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
						title := mobNonEmpty(cp.Label, cp.Summary, fmt.Sprintf("检查点 #%d", cp.TurnNumber), cp.ID)
						ui.Text(c, title).FontSize(13.5).FontWeight(650).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						if cp.FilesChanged > 0 {
							mobBadge(c, fmt.Sprintf("%d 文件", cp.FilesChanged), p.Orange, p.OrangeSoft)
						}
					})
					meta := fmt.Sprintf("+%d -%d", cp.Insertions, cp.Deletions)
					if ts := mobFormatShortTime(cp.CreatedAt); ts != "" {
						meta += " · " + ts
					}
					ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
				})
			}
		})
	})
}

// --- Session Sheet 10: 黑板 ---

func (m *MobileApp) renderBlackboardSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "blackboard", "会话黑板")

	m.mu.RLock()
	loading := m.bbLoading
	entries := append([]api.BlackboardEntry(nil), m.blackboard...)
	errMsg := m.bbErr
	m.mu.RUnlock()

	if loading && len(entries) == 0 {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取会话黑板键值…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Scroll(c.Key("mob-bb-scroll")).WidthPercent(100).MaxHeight(340).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(7).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}
			if len(entries) == 0 && errMsg == "" {
				ui.Column(c).WidthPercent(100).Padding(18, 12).AlignItems(ui.Center).Gap(5).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
					mobSVGIcon(c, "blackboard", 20, p.Subtle)
					ui.Text(c, "当前会话黑板暂无键值记录").FontSize(13).TextColor(p.Muted)
				})
			}
			for _, e := range entries {
				e := e
				ui.Column(c.Key("mob-bb-"+e.Key)).WidthPercent(100).Padding(10, 12).Gap(4).Radius(11).Background(p.CardActive).Border(1, p.Border).Children(func() {
					ui.Text(c, e.Key).Font("monospace").FontSize(12).FontWeight(700).TextColor(p.Orange).SingleLine().Ellipsis("…")
					ui.Text(c, e.Value).Font("monospace").FontSize(11.5).TextColor(p.Ink).Wrap()
				})
			}
		})
	})

	// Quick write key/value row
	ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(104).Height(38).Padding(0, 8).Radius(9).Background(p.CardActive).Border(1, p.BorderStrong).Center().Children(func() {
			ui.TextInputBase(c.Key("mob-bb-key-in"), &m.bbKeyDraft).WidthPercent(100).FontSize(12.5).TextColor(p.Ink).Placeholder("Key").PlaceholderColor(p.Subtle).FocusRing(false).Label("黑板键名")
		})
		ui.Box(c).Grow(1).MinWidth(0).Height(38).Padding(0, 8).Radius(9).Background(p.CardActive).Border(1, p.BorderStrong).Center().Children(func() {
			ui.TextInputBase(c.Key("mob-bb-val-in"), &m.bbValDraft).WidthPercent(100).FontSize(12.5).TextColor(p.Ink).Placeholder("Value…").PlaceholderColor(p.Subtle).FocusRing(false).Label("黑板键值")
		})
		addBtn := ui.Row(c.Key("mob-bb-add")).Height(38).Padding(0, 12).Radius(9).Background(p.Orange).Justify(ui.Center).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("写入")
		addBtn.Children(func() {
			ui.Text(c, "写入").FontSize(12.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
		})
		if addBtn.Clicked() {
			k := strings.TrimSpace(m.bbKeyDraft)
			v := strings.TrimSpace(m.bbValDraft)
			if k != "" {
				m.writeMobileBlackboardAsync(snap, k, v)
				m.bbKeyDraft = ""
				m.bbValDraft = ""
			}
		}
	})
}

// --- Session Sheet 11: 浏览器镜像 ---

func (m *MobileApp) renderBrowserMirrorSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "globe", "浏览器镜像")

	m.mu.RLock()
	loading := m.browserLoading
	cfg := m.browserCfg
	errMsg := m.browserErr
	m.mu.RUnlock()

	if loading && cfg == nil {
		ui.Row(c).WidthPercent(100).Padding(22).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Children(func() {
			theme.LiveSpinner(c, p, 15)
			ui.Text(c, "正在读取浏览器镜像引擎状态…").FontSize(13).TextColor(p.Muted)
		})
		return
	}

	ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
		if errMsg != "" {
			ui.Box(c).WidthPercent(100).Padding(9, 12).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
				ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
			})
		}
		ui.Column(c).WidthPercent(100).Padding(12).Gap(6).Radius(12).Background(p.CardActive).Border(1, p.Border).Children(func() {
			engineName := "Astrorder Browser"
			statusText := "就绪"
			if cfg != nil {
				if v := mobAnyStr(cfg["mode"]); v != "" {
					engineName = v
				} else if v := mobAnyStr(cfg["engine"]); v != "" {
					engineName = v
				}
				if v := mobAnyStr(cfg["status"]); v != "" {
					statusText = v
				}
			}
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "引擎模式："+engineName).FontSize(13.5).FontWeight(650).TextColor(p.Ink).Grow(1).SingleLine()
				mobBadge(c, statusText, p.Blue, p.BlueSoft)
			})
			ui.Text(c, fmt.Sprintf("关联会话：%s (%s)", mobileDisplaySessionTitle(snap.Session), snap.Session.ID)).Font("monospace").FontSize(11).TextColor(p.Muted).Wrap()
		})
	})
}

// --- Session Sheet 12: 重命名 ---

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

// --- Session Sheet 13: 交接 ---

func (m *MobileApp) renderHandoffSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "handoff", "交接会话")

	m.mu.RLock()
	busy := m.handoffBusy
	m.mu.RUnlock()

	var targets []api.Agent
	for _, ag := range snap.Agents {
		if ag.ID != "" && ag.ID != snap.Session.AgentID {
			targets = append(targets, ag)
		}
	}

	ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
		ui.Text(c, "选择目标智能体，将当前上下文平滑交接并创建接力会话：").FontSize(12.5).TextColor(p.Muted).Wrap()

		if len(targets) == 0 {
			ui.Box(c).WidthPercent(100).Padding(18).Radius(12).Background(p.CardActive).Border(1, p.Border).Center().Children(func() {
				ui.Text(c, "暂无其他可用的目标智能体").FontSize(13).TextColor(p.Muted)
			})
			return
		}

		for _, ag := range targets {
			ag := ag
			row := ui.Row(c.Key("mob-ho-"+ag.ID)).
				WidthPercent(100).
				Padding(11, 12).
				Gap(10).
				Radius(12).
				Background(p.CardActive).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("交接给 " + mobNonEmpty(ag.Name, ag.ID))
			if row.Hovered() || row.Pressed() {
				row.Background(p.CardHover)
			}
			row.Children(func() {
				mobSVGIcon(c, "handoff", 16, p.Orange)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, mobNonEmpty(ag.Name, ag.ID)).FontSize(14).FontWeight(650).TextColor(p.Ink).SingleLine()
					ui.Text(c, mobNonEmpty(ag.Kind, ag.ID)).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
				})
				if busy {
					theme.LiveSpinner(c, p, 14)
				} else {
					mobBadge(c, "交接", p.Orange, p.OrangeSoft)
				}
			})
			if row.Clicked() && !busy {
				m.triggerHaptic()
				m.handoffMobileSessionAsync(snap, ag)
			}
		}
	})
}

// =============================================================================
// 4. Action & Async Loader Helpers
// =============================================================================

func (m *MobileApp) cycleMobileThemeMode() {
	switch m.themeMode {
	case "", "auto":
		m.themeMode = "light"
		m.oledDark = false
		m.mu.Lock()
		m.userThemeSet = true
		m.mu.Unlock()
		m.store.SetDark(false)
		m.pushToast("已切换至浅色主题", state.ToastInfo)
	case "light":
		m.themeMode = "dark"
		m.mu.Lock()
		m.userThemeSet = true
		m.mu.Unlock()
		m.store.SetDark(true)
		m.pushToast("已切换至深色主题", state.ToastInfo)
	default:
		m.themeMode = "auto"
		m.oledDark = false
		m.mu.Lock()
		m.userThemeSet = false
		m.mu.Unlock()
		if mygo.App.IsReady() {
			m.store.SetDark(mygo.Theme.IsDark())
		}
		m.pushToast("主题已跟随系统外观", state.ToastInfo)
	}
	m.Invalidate()
}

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

func (m *MobileApp) loadMobilePluginsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.pluginsLoading = true
	m.pluginsErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := cl.ListExtensions(ctx)
		m.mu.Lock()
		m.pluginsLoading = false
		m.pluginsLoaded = true
		if err == nil {
			m.plugins = items
		} else {
			m.pluginsErr = err.Error()
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) toggleMobilePluginAsync(pluginID string, enabled bool) {
	cl := m.Client()
	if cl == nil || pluginID == "" {
		return
	}
	m.mu.Lock()
	for i := range m.plugins {
		if m.plugins[i].ID == pluginID {
			m.plugins[i].Enabled = enabled
		}
	}
	m.mu.Unlock()
	m.triggerHaptic()
	m.Invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := cl.SetExtensionEnabled(ctx, pluginID, enabled, nil); err != nil {
			m.pushToast("更新插件状态失败："+err.Error(), state.ToastError)
		} else if enabled {
			m.pushToast("已启用插件 "+pluginID, state.ToastSuccess)
		} else {
			m.pushToast("已停用插件 "+pluginID, state.ToastInfo)
		}
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileKernelsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.kernelsLoading = true
	m.kernelsErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetKernelsStatus(ctx)
		m.mu.Lock()
		m.kernelsLoading = false
		if err == nil {
			m.kernelsStatus = res
		} else {
			m.kernelsErr = err.Error()
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileConnectionsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.connectionsLoading = true
	m.connectionsErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetConnections(ctx)
		m.mu.Lock()
		m.connectionsLoading = false
		if err == nil {
			cp := res
			m.connectionsSnap = &cp
		} else {
			m.connectionsErr = err.Error()
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileGatewayAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.gatewayLoading = true
	m.gatewayErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetAnalyticsConfig(ctx)
		m.mu.Lock()
		m.gatewayLoading = false
		if err == nil {
			cp := res
			m.gatewayCfg = &cp
		} else {
			m.gatewayErr = err.Error()
		}
		m.mu.Unlock()
		m.Invalidate()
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

func (m *MobileApp) saveMobileGoalAsync(snap *mobileSnap, objective string) {
	if snap == nil || !snap.HasSession {
		return
	}
	m.goalObjective = objective
	m.goalStatus = "active"
	m.goalDraft = ""
	m.triggerHaptic()
	m.pushToast("已更新会话目标", state.ToastSuccess)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := cl.SetSessionGoal(ctx, sid, aid, objective); err != nil {
			m.pushToast("保存目标失败："+err.Error(), state.ToastError)
		}
	}()
}

func (m *MobileApp) clearMobileGoalAsync(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	m.goalObjective = ""
	m.goalStatus = ""
	m.goalDraft = ""
	m.triggerHaptic()
	m.pushToast("已清除会话目标", state.ToastInfo)
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := cl.ClearSessionGoal(ctx, sid, aid); err != nil {
			m.pushToast("清除目标失败："+err.Error(), state.ToastError)
		}
	}()
}

func (m *MobileApp) loadMobileWorkbenchAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	ws, sid, cid := snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID
	m.mu.Lock()
	m.wbSessionKey = key
	m.wbLoading = true
	m.wbErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		gs, gErr := cl.GetGitStatus(ctx, ws, sid, cid, false)
		ft, fErr := cl.GetFileTree(ctx, ws, "", sid, cid, 2)
		m.mu.Lock()
		if m.wbSessionKey == key {
			m.wbLoading = false
			if gErr == nil {
				cp := gs
				m.wbGitStatus = &cp
			}
			if fErr == nil {
				m.wbFiles = ft.Items
			}
			if gErr != nil && fErr != nil {
				m.wbErr = gErr.Error()
			}
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileCheckpointsAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	m.cpSessionKey = key
	m.cpLoading = true
	m.cpErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := cl.ListSessionCheckpoints(ctx, sid, aid)
		m.mu.Lock()
		if m.cpSessionKey == key {
			m.cpLoading = false
			if err == nil {
				m.checkpoints = items
			} else {
				m.cpErr = err.Error()
			}
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) loadMobileBlackboardAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	ns := "session:" + snap.Session.AgentID + "::" + snap.Session.ID
	m.mu.Lock()
	m.bbSessionKey = key
	m.bbLoading = true
	m.bbErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetBlackboard(ctx, ns)
		m.mu.Lock()
		if m.bbSessionKey == key {
			m.bbLoading = false
			if err == nil {
				m.blackboard = res.Entries
			} else {
				m.bbErr = err.Error()
			}
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) writeMobileBlackboardAsync(snap *mobileSnap, k, v string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ns := "session:" + snap.Session.AgentID + "::" + snap.Session.ID
	m.triggerHaptic()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.SetBlackboard(ctx, ns, k, v); err != nil {
			m.pushToast("写入黑板失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已写入黑板 "+k, state.ToastSuccess)
			m.loadMobileBlackboardAsync(snap)
		}
	}()
}

func (m *MobileApp) loadMobileBrowserAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.browserLoading = true
	m.browserErr = ""
	m.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetBrowserEngineConfig(ctx)
		m.mu.Lock()
		m.browserLoading = false
		if err == nil {
			m.browserCfg = res
		} else {
			m.browserErr = err.Error()
		}
		m.mu.Unlock()
		m.Invalidate()
	}()
}

func (m *MobileApp) handoffMobileSessionAsync(snap *mobileSnap, target api.Agent) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	m.activeSessionSheet = ""
	m.mu.Lock()
	m.handoffBusy = true
	m.mu.Unlock()
	m.pushToast("正在交接给 "+mobNonEmpty(target.Name, target.ID)+"…", state.ToastInfo)
	m.Invalidate()

	sid, aid := snap.Session.ID, snap.Session.AgentID
	provider := snap.Composer.SelectedProvider
	model := snap.Composer.SelectedModel
	effort := snap.Composer.SelectedEffort

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.HandoffSession(ctx, sid, aid, target.ID, provider, model, effort)
		m.mu.Lock()
		m.handoffBusy = false
		m.mu.Unlock()
		if err != nil {
			m.pushToast("交接失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}
		if m.store != nil && created.ID != "" {
			m.store.Update(func(st *state.State) {
				if st.Sessions == nil {
					st.Sessions = make(map[string]api.Session)
				}
				st.Sessions[api.ScopeKey(created.AgentID, created.ID)] = created
			})
			m.store.SetActiveSession(created.AgentID, created.ID)
		}
		m.pushToast("已交接给 "+mobNonEmpty(target.Name, target.ID), state.ToastSuccess)
		if created.ID != "" {
			m.loadSessionDetails(ctx, cl, created.AgentID, created.ID)
		}
		m.Invalidate()
	}()
}

func mobTernary(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func mobAnyStr(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprintf("%g", x)
	case int:
		return fmt.Sprintf("%d", x)
	case int64:
		return fmt.Sprintf("%d", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
}
