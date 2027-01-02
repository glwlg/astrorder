package mobile

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// =============================================================================
// 0. Per-MobileApp Extension State (isolated in menus.go — zero shell.go edits)
// =============================================================================

type mobMenusExt struct {
	// P0-1: Desktop QR Login + Native Camera Scanner
	qrStep         string // "" | "inspecting" | "confirm" | "submitting" | "done"
	qrParsedID     string
	qrParsedSecret string
	qrRawURL       string
	qrInspect      *api.QRLoginInspectResponse
	qrErr          string
	qrStatusMsg    string
	qrCameraActive bool
	qrCameraErr    string
	qrCam          *camera.Camera

	// P0-3: Session Handoff
	handoffSessionKey    string
	handoffTargetID      string
	handoffModelsAgentID string
	handoffModelsLoading bool
	handoffModelsErr     string
	handoffModels        []api.ModelChoice
	handoffProvider      string
	handoffModel         string
	handoffEffort        string
	handoffArchiveSource bool
	handoffMigrateScheds bool
	handoffOpID          string
	handoffErr           string
	handoffCancelling    bool

	// P0-4: Browser Mirror
	browserSessionKey string
	browserSnap       *api.BrowserSnapshot
	browserImgRev     int64
	browserImgData    string
	browserBmp        *ui.Bitmap
	browserUnowned    []api.BrowserTab
	browserDiag       []api.BrowserLogEntry
	browserShowDiag   bool
	browserURLSig     *ui.Signal[string]
	browserTextSig    *ui.Signal[string]
	browserBusy       bool
	browserActionErr  string

	// P0-5: Plugins & 409 Permission Consent
	pluginSettings          api.PluginSettingsView
	pluginSearchSig         *ui.Signal[string]
	pluginFilter            string // "all" | "enabled" | "builtin" | "extension"
	pluginPendingPermID     string
	pluginPendingPermName   string
	pluginPendingPerms      []string
	pluginPendingPermDetail string
	pluginBusyID            string

	// P1-2: Kernel Management (controlled Big Kernel restart only — AGENTS.md redline)
	kernelOpID          string
	kernelOpTarget      string
	kernelOpAction      string
	kernelOpStatus      string
	kernelOpMsg         string
	kernelOpErr         string
	kernelConfirmAppRst bool

	// P1-4: Code Checkpoints
	cpLabelSig            *ui.Signal[string]
	cpCreating            bool
	cpActionBusyID        string
	cpDiffTargetID        string
	cpDiffMode            string // "turn" | "working"
	cpDiffLoading         bool
	cpDiffErr             string
	cpDiff                *api.SessionCheckpointDiff
	cpConfirmRestoreID    string
	cpConfirmRestoreLabel string
	cpConfirmDeleteID     string
	cpConfirmDeleteLabel  string

	// P1-5: Connections & Model Gateway
	connBusyID    string
	connActionMsg string
	connActionErr string
	gwType        string
	gwInfURLSig   *ui.Signal[string]
	gwMgmtURLSig  *ui.Signal[string]
	gwAPIKeySig   *ui.Signal[string]
	gwMgmtKeySig  *ui.Signal[string]
	gwSaving      bool
	gwSyncing     bool
	gwMsg         string
	gwActionErr   string
	gwTargets     []api.CapabilityTarget
	gwJobs        []api.ModelSyncJob
	gwHydratedVer uint64

	// P1-7: Session-isolated Goal Manager
	goalSessionKey   string
	goalLoading      bool
	goalBusy         bool
	goalErr          string
	goalTask         *api.Task
	goalConfirmClear bool

	// P1-8: Schedules / Swarm / Tasks / Workbench
	schedBusyID       string
	schedNewOpen      bool
	schedNameSig      *ui.Signal[string]
	schedPromptSig    *ui.Signal[string]
	schedKind         string // "daily" | "weekly" | "interval" | "cron"
	schedCronSig      *ui.Signal[string]
	schedCreating     bool
	schedConfirmDelID string

	swarmSubTab         string // "members" | "board"
	swarmSelectedMember string
	swarmDetailErr      string
	swarmTasksErr       string

	taskExpandedID string
	taskBusyID     string

	wbGitErr       string
	wbFilesErr     string
	wbDiffPath     string
	wbDiffLoading  bool
	wbDiffText     string
	wbDiffErr      string
	wbSearchSig    *ui.Signal[string]
	wbExpandedDirs map[string]bool
	wbBranchOpen   bool
	wbBranchSig    *ui.Signal[string]
	wbBranchBusy   bool

	// P2-5: Blackboard actions
	bbBusyKey       string
	bbConfirmDelKey string

	// P1-1: Apps custom integrations
	appsIntegrations []api.IntegrationItem
	appsIntLoaded    bool
}

var (
	mobMenusExtMu    sync.Mutex
	mobMenusExtStore = make(map[*MobileApp]*mobMenusExt)
	mobMenusSigMu    sync.Mutex
)

// postMenusSignal updates UI signals safely on the UI thread when mounted, or
// serialized under mobMenusSigMu in headless unit tests so concurrent goroutines
// never race on MyGo's single-threaded reactive graph.
func (m *MobileApp) postMenusSignal(fn func()) {
	if fn == nil {
		return
	}
	if c := m.currentCtx(); c != nil {
		c.Post(fn)
		return
	}
	mobMenusSigMu.Lock()
	defer mobMenusSigMu.Unlock()
	fn()
}

func (m *MobileApp) menusExt() *mobMenusExt {
	mobMenusExtMu.Lock()
	defer mobMenusExtMu.Unlock()
	if ext, ok := mobMenusExtStore[m]; ok {
		return ext
	}
	ext := &mobMenusExt{
		handoffArchiveSource: true,
		handoffMigrateScheds: true,
		pluginFilter:         "all",
		schedKind:            "daily",
		swarmSubTab:          "members",
		gwType:               "opencodex",
		browserURLSig:        ui.NewSignal("").OwnedWrite(),
		browserTextSig:       ui.NewSignal("").OwnedWrite(),
		pluginSearchSig:      ui.NewSignal("").OwnedWrite(),
		cpLabelSig:           ui.NewSignal("").OwnedWrite(),
		gwInfURLSig:          ui.NewSignal("").OwnedWrite(),
		gwMgmtURLSig:         ui.NewSignal("").OwnedWrite(),
		gwAPIKeySig:          ui.NewSignal("").OwnedWrite(),
		gwMgmtKeySig:         ui.NewSignal("").OwnedWrite(),
		schedNameSig:         ui.NewSignal("").OwnedWrite(),
		schedPromptSig:       ui.NewSignal("").OwnedWrite(),
		schedCronSig:         ui.NewSignal("0 9 * * *").OwnedWrite(),
		wbSearchSig:          ui.NewSignal("").OwnedWrite(),
		wbBranchSig:          ui.NewSignal("").OwnedWrite(),
		wbExpandedDirs:       make(map[string]bool),
		pluginSettings: api.PluginSettingsView{
			Enabled: make(map[string]bool),
			Configs: make(map[string]map[string]any),
		},
	}
	mobMenusExtStore[m] = ext
	return ext
}

// mobSheetScrollMaxHeight computes a responsive inner scroll height accounting for
// viewport height, SafeTop, and SafeBottom (including software keyboard height, P1-15/P2-1).
func mobSheetScrollMaxHeight(snap *mobileSnap, reservedChrome float32) float32 {
	vh := float32(760)
	var st, sb float32
	if snap != nil {
		if snap.ViewportH > 0 {
			vh = snap.ViewportH
		}
		st = snap.SafeTop
		sb = snap.SafeBottom
	}
	avail := vh - st - sb - 36
	sheetCap := min(max(float32(220), vh*0.84), max(float32(220), avail))
	return max(float32(120), sheetCap-reservedChrome)
}

func mobFormatBadgeCount(n int) string {
	if n > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", n)
}

func (m *MobileApp) isMobilePluginEnabled(pluginID string) bool {
	if m == nil || m.store == nil || strings.TrimSpace(pluginID) == "" {
		return true
	}
	return m.store.IsPluginEnabled(pluginID)
}

func mobGoalSupportedForKind(kind string) bool {
	k := state.CanonicalAgentKind(kind)
	return k == "codex" || k == "hermes"
}

func mobSwarmSupportedForKind(kind string) bool {
	k := state.CanonicalAgentKind(kind)
	return k == "" || k == "antigravity" || k == "hermes"
}

func mobAgentSupportsStop(ag api.Agent) bool {
	if len(ag.Capabilities) == 0 {
		return true
	}
	for _, capName := range ag.Capabilities {
		if strings.EqualFold(strings.TrimSpace(capName), "stop") {
			return true
		}
	}
	return false
}

func mobSessionIsReadOnlyOrArchived(sess api.Session) bool {
	return mobSessionReadOnly(sess) || sess.Archived
}

func (m *MobileApp) destroyMobileQRCamera() {
	ext := m.menusExt()
	m.mu.Lock()
	cam := ext.qrCam
	ext.qrCam = nil
	ext.qrCameraActive = false
	m.mu.Unlock()
	if cam != nil {
		cam.Destroy()
	}
}

func (m *MobileApp) closeActiveSessionSheet() {
	m.destroyMobileQRCamera()
	m.activeSessionSheet = ""
	m.notifySheet()
}

// =============================================================================
// 1. Top-Right Global Overflow Menu ("⋮" in Top Nav Bar — 1:1 MobileWorkspace.tsx:2254-2276)
// =============================================================================

func (m *MobileApp) renderGlobalOverflowMenu() {
	isOpen := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		m.uiRev.Track()
		return m.globalMenuOpen
	})

	ui.Show(isOpen, func() {
		ui.Overlay(func() {
			ui.Dynamic(func() {
				m.sheetRev.Track()
				m.uiRev.Track()
				if m.officeModeSig != nil {
					_ = m.officeModeSig.Get()
				}
				if m.notificationsSig != nil {
					_ = m.notificationsSig.Get()
				}
				if m.store != nil {
					_ = m.store.DarkSig().Get()
					_ = m.store.ConnectionSig().Get()
					_ = m.store.PluginsSig().Get()
				}
				if !m.globalMenuOpen {
					return
				}

				snap, _ := m.captureSnapshot()
				p := m.currentPalette()
				menuTop := max(snap.SafeTop, float32(6)) + 46
				maxH := max(float32(240), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(16))-12)

				dismiss := func() {
					m.globalMenuOpen = false
					m.notifySheet()
				}
				ui.Box().Key("mob-global-menu-backdrop").
					Style(
						style.Position(style.Absolute),
						style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
						style.Background(style.RGBA(0, 0, 0, 0.14)),
						style.Cursor(style.CursorPointer),
					).
					Label("关闭应用菜单").
					OnClick(dismiss).
					OverlayShortcut(0, ui.KeyEscape, dismiss)

				panel := ui.Column().Key("mob-global-menu-panel").
					Style(
						style.Position(style.Absolute),
						style.Top(menuTop),
						style.Right(8),
						style.Width(236),
						style.MaxHeight(maxH),
						style.Radius(14),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -6, Color: style.RGBA(0, 0, 0, 0.24)}),
						style.Overflow(style.Clip),
					)

				panel.Children(func() {
					ui.ScrollView().Key("mob-global-menu-scroll").Style(style.Width(style.Percent(100))).Children(func() {
						ui.Column().Style(style.Width(style.Percent(100)), style.Padding(5, 0)).Children(func() {
							mobMenuSectionLabel(p, "星序")

							m.renderOverflowMenuItem(p, "g-apps", "layout-dashboard", "工作台导航", "", false, false, func() {
								m.globalMenuOpen = false
								m.activeSessionSheet = "apps"
								m.loadMobileIntegrationsAsync()
								m.notifySheet()
							})

							profileLabel := "切换至办公模式"
							profileIcon := "briefcase"
							if snap.OfficeMode {
								profileLabel = "切换至研发模式"
								profileIcon = "terminal"
							}
							m.renderOverflowMenuItem(p, "g-profile", profileIcon, profileLabel, "", false, false, func() {
								m.globalMenuOpen = false
								next := !m.officeMode
								m.SetOfficeMode(next)
								if next {
									m.pushToast("已切换至办公模式", state.ToastSuccess)
								} else {
									m.pushToast("已切换至研发模式", state.ToastSuccess)
								}
								m.notifySheet()
							})

							m.renderOverflowMenuItem(p, "g-ai-wizard", "sparkle", "AI 快速配置向导", "", false, false, func() {
								m.globalMenuOpen = false
								m.activeSessionSheet = "ai-wizard"
								m.loadMobileGatewayAsync()
								m.loadMobilePluginsAsync()
								m.notifySheet()
							})

							m.renderOverflowMenuItem(p, "g-settings", "settings", "应用设置", "", false, false, func() {
								m.globalMenuOpen = false
								m.moreSubPage = ""
								m.SetTab(TabMore)
							})

							nativeSettingsLabel := "iOS 原生设置"
							if runtime.GOOS == "js" {
								nativeSettingsLabel = "服务器与线路"
							}
							m.renderOverflowMenuItem(p, "g-ios-native", "sliders", nativeSettingsLabel, routeKindDisplayLabel(snap.RouteKind), false, false, func() {
								m.globalMenuOpen = false
								m.OpenSetup()
							})

							m.renderOverflowMenuItem(p, "g-plugins", "puzzle", "功能与插件", "", false, false, func() {
								m.globalMenuOpen = false
								m.activeSessionSheet = "plugins"
								m.loadMobilePluginsAsync()
								m.notifySheet()
							})

							mobMenuDivider(p)

							m.renderOverflowMenuItem(p, "g-qr-login", "camera", "扫码登录电脑", "", false, false, func() {
								m.globalMenuOpen = false
								m.resetMobileQRState()
								m.activeSessionSheet = "qr-login"
								m.notifySheet()
							})

							if !snap.OfficeMode {
								m.renderOverflowMenuItem(p, "g-kernels", "cpu", "内核管理", "", false, false, func() {
									m.globalMenuOpen = false
									m.activeSessionSheet = "kernels"
									m.loadMobileKernelsAsync()
									m.notifySheet()
								})

								if m.isMobilePluginEnabled("workspace-agent-accounts") {
									m.renderOverflowMenuItem(p, "g-accounts", "key", "账号切换", "", false, false, func() {
										m.globalMenuOpen = false
										m.moreSubPage = "accounts"
										m.activeTab = TabMore
										m.notifySheet()
									})
								}

								m.renderOverflowMenuItem(p, "g-connections", "network", "连接管理", "", false, false, func() {
									m.globalMenuOpen = false
									m.activeSessionSheet = "connections"
									m.loadMobileConnectionsAsync()
									m.notifySheet()
								})

								if m.isMobilePluginEnabled("workspace-analytics-gateway") {
									m.renderOverflowMenuItem(p, "g-gateway", "sliders", "模型网关", "", false, false, func() {
										m.globalMenuOpen = false
										m.activeSessionSheet = "gateway"
										m.loadMobileGatewayAsync()
										m.notifySheet()
									})
								}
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
							m.renderOverflowMenuItem(p, "g-theme", themeIcon, "切换主题", themeBadge, false, false, func() {
								m.globalMenuOpen = false
								m.cycleMobileThemeMode()
							})

							oledLabel := "开启 OLED 纯黑"
							if snap.OledDark {
								oledLabel = "关闭 OLED 纯黑"
							}
							m.renderOverflowMenuItem(p, "g-oled", "theme-moon", oledLabel, "", false, false, func() {
								m.globalMenuOpen = false
								nextOled := !m.oledDark
								nextMode := m.themeMode
								if nextOled {
									nextMode = "dark"
								}
								m.SetThemePreference(nextMode, nextOled)
								if nextOled {
									m.pushToast("已开启 OLED 纯黑深色", state.ToastInfo)
								} else {
									m.pushToast("已关闭 OLED 纯黑深色", state.ToastInfo)
								}
							})

							m.renderOverflowMenuItem(p, "g-refresh", "refresh", "刷新", "", false, false, func() {
								m.globalMenuOpen = false
								m.notifySheet()
								m.refreshAllAsync()
							})

							mobMenuDivider(p)
							mobMenuSectionLabel(p, "通知")

							notifSupported := m.NotificationsSupported()
							if !snap.NotificationsEnabled {
								trailing := ""
								if !notifSupported && runtime.GOOS == "js" {
									trailing = "浏览器受限"
								}
								m.renderOverflowMenuItem(p, "g-notif-enable", "bolt", "启用系统通知", trailing, false, false, func() {
									m.globalMenuOpen = false
									m.SetNotificationsEnabled(true)
									if m.notificationsEnabled {
										if mygo.App.IsReady() {
											mygo.NewNotification(mygo.NotificationOptions{
												Title: "星序通知已启用",
												Body:  "会话回复与审批提醒将实时推送到系统通知中心。",
											}).Show()
										}
										m.pushToast("已启用系统通知", state.ToastSuccess)
									}
									m.notifySheet()
								})
							} else {
								m.renderOverflowMenuItem(p, "g-notif-test", "bolt", "测试系统通知", "", false, false, func() {
									m.globalMenuOpen = false
									if mygo.App.IsReady() {
										mygo.NewNotification(mygo.NotificationOptions{
											Title: "星序通知测试",
											Body:  "原生系统通知通道工作正常。",
										}).Show()
									}
									m.pushToast("已发送测试通知", state.ToastSuccess)
									m.notifySheet()
								})
								m.renderOverflowMenuItem(p, "g-notif-disable", "x-circle", "停用系统通知", "", false, false, func() {
									m.globalMenuOpen = false
									m.SetNotificationsEnabled(false)
									m.pushToast("已停用系统通知", state.ToastInfo)
									m.notifySheet()
								})
							}
						})
					})
				})
			})
		})
	})
}

// =============================================================================
// 2. Session Sub-Bar Overflow Menu ("⋮" in Session Bar — 1:1 MobileWorkspace.tsx:2542-2579)
// =============================================================================

func (m *MobileApp) renderSessionOverflowMenu() {
	isOpen := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		m.uiRev.Track()
		return m.sessionMenuOpen
	})

	ui.Show(isOpen, func() {
		ui.Overlay(func() {
			ui.Dynamic(func() {
				m.sheetRev.Track()
				m.uiRev.Track()
				if m.officeModeSig != nil {
					_ = m.officeModeSig.Get()
				}
				if m.store != nil {
					_ = m.store.DarkSig().Get()
					_ = m.store.SessionsSig().Get()
					_ = m.store.ActiveSessionSig().Get()
					_ = m.store.MessagesSig().Get()
					_ = m.store.ComposerSig().Get()
					_ = m.store.PluginsSig().Get()
				}
				if !m.sessionMenuOpen {
					return
				}

				snap, _ := m.captureSnapshot()
				p := m.currentPalette()
				menuTop := max(snap.SafeTop, float32(6)) + 98
				maxH := max(float32(240), snap.ViewportH-menuTop-max(snap.SafeBottom, float32(12))-8)

				turns := m.collectUserTurns(&snap)
				hasSession := snap.HasSession
				readOnly := !hasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
				canStop := !readOnly && mobAgentSupportsStop(snap.Agent)
				goalSupported := hasSession && mobGoalSupportedForKind(snap.Agent.Kind)
				hasGoal := m.hasMobileSessionGoal(&snap)
				handoffTargets := m.eligibleMobileHandoffTargets(&snap)
				handoffCanRun := hasSession && snap.Session.Status == "idle" && len(handoffTargets) > 0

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

				dismiss := func() {
					m.sessionMenuOpen = false
					m.notifySheet()
				}
				ui.Box().Key("mob-session-menu-backdrop").
					Style(
						style.Position(style.Absolute),
						style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
						style.Background(style.RGBA(0, 0, 0, 0.14)),
						style.Cursor(style.CursorPointer),
					).
					Label("关闭会话操作菜单").
					OnClick(dismiss).
					OverlayShortcut(0, ui.KeyEscape, dismiss)

				panel := ui.Column().Key("mob-session-menu-panel").
					Style(
						style.Position(style.Absolute),
						style.Top(menuTop),
						style.Right(8),
						style.Width(244),
						style.MaxHeight(maxH),
						style.Radius(14),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -6, Color: style.RGBA(0, 0, 0, 0.24)}),
						style.Overflow(style.Clip),
					)

				panel.Children(func() {
					ui.ScrollView().Key("mob-session-menu-scroll").Style(style.Width(style.Percent(100))).Children(func() {
						ui.Column().Style(style.Width(style.Percent(100)), style.Padding(5, 0)).Children(func() {
							m.renderOverflowMenuItem(p, "s-continue", "send", "继续", "", false, readOnly, func() {
								m.sessionMenuOpen = false
								m.notifySheet()
								m.sendQuickPrompt(&snap, "继续")
							})

							apTrailing := ""
							if snap.ApprovalMode != "" {
								_, apTrailing, _, _ = mobApprovalModeMeta(p, snap.ApprovalMode)
							}
							m.renderOverflowMenuItem(p, "s-approval-mode", "approval-auto", "会话权限", apTrailing, false, !hasSession, func() {
								m.openMobileModelAndApprovalSheet(&snap)
							})

							if len(turns) > 0 {
								m.renderOverflowMenuItem(p, "s-outline", "tasks", fmt.Sprintf("提问目录 (%d 轮)", len(turns)), "", false, false, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "outline"
									m.notifySheet()
								})
							}

							m.renderOverflowMenuItem(p, "s-expand-editor", "maximize", "展开长消息编辑", "", false, readOnly, func() {
								m.sessionMenuOpen = false
								m.activeSessionSheet = "expanded-editor"
								m.notifySheet()
							})

							if !snap.OfficeMode {
								m.renderOverflowMenuItem(p, "s-status", "info", "运行状态", "", false, !hasSession, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "status"
									m.notifySheet()
								})

								if !hasSession || mobSwarmSupportedForKind(snap.Agent.Kind) {
									swarmLabel := "Swarm 团队"
									if state.CanonicalAgentKind(snap.Agent.Kind) == "hermes" {
										swarmLabel = "子代理"
									}
									m.renderOverflowMenuItem(p, "s-swarm", "orbit", swarmLabel, "", false, !hasSession, func() {
										m.sessionMenuOpen = false
										m.activeSessionSheet = "swarm"
										m.loadMobileSwarmAsync(&snap)
										m.notifySheet()
									})
								}
							}

							schedLabel := "定时任务"
							if enabledSchedCount > 0 {
								schedLabel = fmt.Sprintf("定时任务 (%d)", enabledSchedCount)
							}
							m.renderOverflowMenuItem(p, "s-schedules", "clock", schedLabel, "", false, !hasSession, func() {
								m.sessionMenuOpen = false
								m.activeSessionSheet = "schedules"
								m.loadMobileSchedulesAsync(&snap)
								m.notifySheet()
							})

							if !snap.OfficeMode {
								m.renderOverflowMenuItem(p, "s-tasks", "tasks", "任务与子代理", "", false, !hasSession, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "tasks"
									m.loadMobileSwarmAsync(&snap)
									m.notifySheet()
								})

								goalTrailing := ""
								goalDisabled := !hasSession
								if hasSession && !goalSupported && !hasGoal {
									goalTrailing = "仅 Codex/Hermes"
									goalDisabled = true
								}
								m.renderOverflowMenuItem(p, "s-goal", "target", "目标管理", goalTrailing, false, goalDisabled, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "goal"
									m.loadMobileGoalAsync(&snap)
									m.notifySheet()
								})
							}

							m.renderOverflowMenuItem(p, "s-workbench", "folder-open", "工作区", "", false, !hasSession, func() {
								m.sessionMenuOpen = false
								if m.wbTab == "" {
									m.wbTab = "git"
								}
								m.activeSessionSheet = "workbench"
								m.loadMobileWorkbenchAsync(&snap)
								m.notifySheet()
							})

							if !snap.OfficeMode && m.isMobilePluginEnabled("code-checkpoints") && (!hasSession || strings.TrimSpace(snap.Session.Workspace) != "") {
								cpLabel := "代码检查点"
								if cpCount > 0 {
									cpLabel = fmt.Sprintf("代码检查点 (%d)", cpCount)
								}
								m.renderOverflowMenuItem(p, "s-checkpoints", "git-commit", cpLabel, "", false, !hasSession, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "checkpoints"
									m.loadMobileCheckpointsAsync(&snap)
									m.notifySheet()
								})
							}

							if !snap.OfficeMode {
								if m.isMobilePluginEnabled("workspace-agent-accounts") {
									m.renderOverflowMenuItem(p, "s-accounts", "key", "账号切换", "", false, false, func() {
										m.sessionMenuOpen = false
										m.moreSubPage = "accounts"
										m.activeTab = TabMore
										m.notifySheet()
									})
								}

								if m.isMobilePluginEnabled("blackboard-viewer") {
									m.renderOverflowMenuItem(p, "s-blackboard", "blackboard", "黑板", "", false, !hasSession, func() {
										m.sessionMenuOpen = false
										m.activeSessionSheet = "blackboard"
										m.loadMobileBlackboardAsync(&snap)
										m.notifySheet()
									})
								}
							}

							if m.isMobilePluginEnabled("browser-mirror-viewer") {
								m.renderOverflowMenuItem(p, "s-browser", "globe", "浏览器镜像", "", false, !hasSession, func() {
									m.sessionMenuOpen = false
									m.activeSessionSheet = "browser"
									m.loadMobileBrowserAsync(&snap, true)
									m.notifySheet()
								})
							}

							m.renderOverflowMenuItem(p, "s-rename", "edit", "重命名", "", false, !hasSession, func() {
								m.sessionMenuOpen = false
								if m.renameDraftSig != nil {
									m.renameDraftSig.Set(mobileDisplaySessionTitle(snap.Session))
								}
								m.activeSessionSheet = "rename"
								m.notifySheet()
							})

							if !snap.OfficeMode {
								m.renderOverflowMenuItem(p, "s-copy-id", "copy", "复制 ID", "", false, !hasSession, func() {
									m.sessionMenuOpen = false
									m.notifySheet()
									m.copyActiveSessionID(&snap)
								})
							}

							m.renderOverflowMenuItem(p, "s-summarize", "book", "总结进展", "", false, readOnly, func() {
								m.sessionMenuOpen = false
								m.notifySheet()
								m.sendQuickPrompt(&snap, "帮我总结当前会话的最新进展与遗留事项")
							})

							if !snap.OfficeMode {
								hoTrailing := ""
								if hasSession && snap.Session.Status != "idle" {
									hoTrailing = "运行中"
								} else if hasSession && len(handoffTargets) == 0 {
									hoTrailing = "无目标"
								}
								m.renderOverflowMenuItem(p, "s-handoff", "handoff", "交接", hoTrailing, false, !handoffCanRun, func() {
									m.sessionMenuOpen = false
									m.openMobileHandoffSheet(&snap)
								})
							}

							mobMenuSectionLabel(p, "内容区斜滑切换开放会话")
							mobMenuDivider(p)

							m.renderOverflowMenuItem(p, "s-stop-all", "stop", "终止全部任务", "", true, !canStop, func() {
								m.sessionMenuOpen = false
								m.activeSessionSheet = "confirm-stop-all"
								m.notifySheet()
							})
						})
					})
				})
			})
		})
	})
}

func mobMenuSectionLabel(p theme.Palette, title string) {
	ui.Box().Style(style.Width(style.Percent(100)), style.Padding(5, 14, 3, 14)).Children(func() {
		ui.Text(title).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Subtle), style.SingleLine(true))
	})
}

func mobMenuDivider(p theme.Palette) {
	ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Margin(4, 0), style.Background(p.Border))
}

func (m *MobileApp) renderOverflowMenuItem(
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
	attrs := []style.Attr{
		style.Width(style.Percent(100)),
		style.MinHeight(42),
		style.Padding(4, 14),
		style.Gap(10),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
	}
	if !disabled {
		hoverBg := p.CardHover
		if danger {
			hoverBg = p.RedSoft
		}
		attrs = append(attrs,
			style.Hover(style.Background(hoverBg)),
			style.Pressed(style.Background(hoverBg)),
		)
	}
	row := ui.Row().Key("mob-menu-" + key).
		Style(attrs...).
		Label(label)
	row.Children(func() {
		mobSVGIcon(icon, 16, icCol)
		ui.Text(label).
			Style(style.FontSize(13.5), style.FontWeight(560), style.TextColor(fg), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		if trailing != "" {
			ui.Text(trailing).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
		}
	})
	if !disabled && onClick != nil {
		row.OnClick(func() {
			m.triggerHaptic()
			onClick()
		})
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

func (m *MobileApp) renderSessionDetailSheets() {
	activeSheet := ui.NewMemo(func() string {
		m.sheetRev.Track()
		m.uiRev.Track()
		return m.activeSessionSheet
	})
	sheetOpen := ui.NewMemo(func() bool {
		return activeSheet.Get() != ""
	})

	ui.Show(sheetOpen, func() {
		c := ui.Current()
		ui.Overlay(func() {
			dismiss := func() {
				m.closeActiveSessionSheet()
			}
			ui.Box().Key("mob-detail-sheet-backdrop").
				Style(
					style.Position(style.Absolute),
					style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
					style.Background(func() style.Color { return m.currentPalette().OverlayBackdrop }),
					style.Cursor(style.CursorPointer),
				).
				Label("关闭详情弹窗").
				OnClick(dismiss).
				OverlayShortcut(0, ui.KeyEscape, dismiss)

			sheet := ui.Column().Key("mob-detail-sheet").
				Style(
					style.Position(style.Absolute),
					style.Left(0), style.Right(0), style.Bottom(0),
					style.MaxHeight(func() style.Length {
						var vh, st float32
						if c != nil {
							vh = c.Size().Get().Height
							st = c.SafeArea().Get().Top
						}
						if vh <= 0 {
							return style.Px(560)
						}
						avail := vh - st - 16
						return style.Px(min(max(float32(240), vh*0.86), max(float32(240), avail)))
					}),
					style.Background(func() style.Color { return m.currentPalette().CardBg }),
					style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
					style.Padding(func() style.Edges {
						var sb float32
						if c != nil {
							sb = c.SafeArea().Get().Bottom
						}
						return style.Pad(10, 16, max(sb, float32(14)), 16)
					}),
					style.Gap(10),
					style.Shadow(style.BoxShadow{X: 0, Y: -8, Blur: 28, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
					style.BorderWidth(1, 0, 0, 0),
					style.Radius(18, 18, 0, 0),
				)

			sheet.Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(0, 0, 2, 0)).Children(func() {
					ui.Box().Style(
						style.Width(38), style.Height(4), style.Radius(2),
						style.Background(func() style.Color { return m.currentPalette().BorderStrong }),
					)
				})

				ui.DynamicOn(activeSheet.Get, func(sheetID string) {
					switch sheetID {
					// Stable input-bearing sheets: TextInputBase / TextAreaBase stay mounted across edits & refreshes.
					case "qr-login":
						m.renderQRLoginSheetBody()
					case "expanded-editor":
						m.renderExpandedEditorSheetBody()
					case "goal":
						m.renderGoalSheetBody()
					case "blackboard":
						m.renderBlackboardSheetBody()
					case "rename":
						m.renderRenameSheetBody()
					case "plugins":
						m.renderPluginsSheetBodyStable()
					case "gateway":
						m.renderGatewaySheetBodyStable()
					case "checkpoints":
						m.renderCheckpointsSheetBodyStable()
					case "browser":
						m.renderBrowserMirrorSheetBodyStable()
					case "schedules":
						m.renderSchedulesSheetBodyStable()
					case "workbench":
						m.renderWorkbenchSheetBodyStable()

					// External sheets keeping (p theme.Palette, snap *mobileSnap) signature.
					case "draft-shelf":
						ui.Dynamic(func() {
							m.sheetRev.Track()
							m.uiRev.Track()
							if m.store != nil {
								_ = m.store.DarkSig().Get()
								_ = m.store.DraftsSig().Get()
								_ = m.store.ComposerSig().Get()
								_ = m.store.ActiveSessionSig().Get()
							}
							snap, _ := m.captureSnapshot()
							p := m.currentPalette()
							m.renderDraftShelfSheetBody(p, &snap)
						})
					case "new-session":
						ui.Dynamic(func() {
							m.sheetRev.Track()
							m.uiRev.Track()
							if m.store != nil {
								_ = m.store.DarkSig().Get()
								_ = m.store.SessionsSig().Get()
								_ = m.store.ActiveSessionSig().Get()
							}
							snap, _ := m.captureSnapshot()
							p := m.currentPalette()
							m.renderNewSessionSheetBody(p, &snap)
						})
					case "new-noosphere-session":
						ui.Dynamic(func() {
							m.sheetRev.Track()
							m.uiRev.Track()
							if m.store != nil {
								_ = m.store.DarkSig().Get()
								_ = m.store.SessionsSig().Get()
								_ = m.store.NoosphereSig().Get()
							}
							snap, _ := m.captureSnapshot()
							p := m.currentPalette()
							m.renderNewNoosphereSessionSheetBody(p, &snap)
						})

					// Dynamic data/list sheets.
					default:
						ui.Dynamic(func() {
							m.sheetRev.Track()
							m.uiRev.Track()
							if m.officeModeSig != nil {
								_ = m.officeModeSig.Get()
							}
							if m.store != nil {
								_ = m.store.DarkSig().Get()
								switch sheetID {
								case "apps":
									_ = m.store.SessionsSig().Get()
									_ = m.store.NoosphereSig().Get()
									_ = m.store.ApprovalsSig().Get()
									_ = m.store.OverlaySig().Get()
									_ = m.store.PluginsSig().Get()
								case "ai-wizard":
									_ = m.store.SessionsSig().Get()
									_ = m.store.ConnectionSig().Get()
									_ = m.store.ConnectedSig().Get()
									_ = m.store.PluginsSig().Get()
								case "outline":
									_ = m.store.ActiveSessionSig().Get()
									_ = m.store.MessagesSig().Get()
								case "status":
									_ = m.store.ActiveSessionSig().Get()
									_ = m.store.MessagesSig().Get()
									_ = m.store.ComposerSig().Get()
									_ = m.store.ApprovalsSig().Get()
									_ = m.store.TasksSig().Get()
								case "tasks":
									_ = m.store.ActiveSessionSig().Get()
									_ = m.store.TasksSig().Get()
									_ = m.store.MessagesSig().Get()
								case "handoff":
									_ = m.store.SessionsSig().Get()
									_ = m.store.ActiveSessionSig().Get()
									_ = m.store.ComposerSig().Get()
								case "swarm", "confirm-stop-all":
									_ = m.store.ActiveSessionSig().Get()
								}
							}
							snap, _ := m.captureSnapshot()
							p := m.currentPalette()
							switch sheetID {
							case "apps":
								m.renderAppsNavSheetBody(p, &snap)
							case "ai-wizard":
								m.renderAIWizardSheetBody(p, &snap)
							case "kernels":
								m.renderKernelsSheetBody(p, &snap)
							case "connections":
								m.renderConnectionsSheetBody(p, &snap)
							case "outline":
								m.renderOutlineSheetBody(p, &snap)
							case "status":
								m.renderStatusSheetBody(p, &snap)
							case "swarm":
								m.renderSwarmSheetBody(p, &snap)
							case "tasks":
								m.renderTasksSheetBody(p, &snap)
							case "handoff":
								m.renderHandoffSheetBody(p, &snap)
							case "confirm-stop-all":
								m.renderConfirmStopAllSheetBody(p, &snap)
							}
						})
					}
				})
			})
		})
	})
}

func (m *MobileApp) renderDetailSheetHeader(p theme.Palette, icon, title string) {
	m.renderDetailSheetHeaderWithRefresh(p, icon, title, false, nil)
}

func (m *MobileApp) renderDetailSheetHeaderWithRefresh(p theme.Palette, icon, title string, loading bool, onRefresh func()) {
	ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
		mobSVGIcon(icon, 16, p.Orange)
		ui.Text(title).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		if onRefresh != nil {
			refBtn := ui.Box().Key("mob-detail-sheet-refresh-"+icon).
				Style(
					style.Width(40), style.Height(40), style.Radius(20),
					style.Background(p.WellBg),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
					style.Align(style.Center), style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				).
				Label("刷新")
			refBtn.Children(func() {
				if loading {
					theme.LiveSpinner(p, 14)
				} else {
					mobSVGIcon("refresh", 15, p.Orange)
				}
			})
			refBtn.OnClick(func() {
				m.triggerHaptic()
				onRefresh()
			})
		}
		closeBtn := ui.Box().Key("mob-detail-sheet-close").
			Style(
				style.Width(40), style.Height(40), style.Radius(20),
				style.Background(p.WellBg),
				style.Hover(style.Background(p.CardHover)),
				style.Pressed(style.Background(p.CardHover)),
				style.Align(style.Center), style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
			).
			Label("关闭")
		closeBtn.Children(func() { mobSVGIcon("x", 15, p.Muted) })
		closeBtn.OnClick(func() {
			m.closeActiveSessionSheet()
		})
	})
}

// --- Global Sheet 1: 工作台导航 (1:1 MobileWorkspace.tsx m-apps-grid + P0-8/P1-1) ---

func (m *MobileApp) renderAppsNavSheetBody(p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(p, "layout-dashboard", "工作台导航")

	type appTile struct {
		key, skeuo, icon, label string
		badge                   int
		accent                  style.Color
		active                  bool
		onTap                   func()
	}

	inNooChat := snap.ActiveTab == TabChat && mobIsNoosphereChat(snap)
	webID := m.WebOverlayID()

	var tiles []appTile
	if snap.OfficeMode {
		tiles = append(tiles, appTile{
			key: "office-home", skeuo: "home", icon: "home", label: "办公首页",
			active: webID == "office-home",
			onTap: func() {
				m.openMobileWebPage("office-home", "办公首页", "/mobile/home?embed=1", false)
			},
		})
	}

	tiles = append(tiles, appTile{
		key: "chat", skeuo: "chat", icon: "chat", label: "对话",
		active: snap.ActiveTab == TabChat && !inNooChat && webID == "",
		onTap: func() {
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					st.Noosphere.ChatHomeActive = false
				})
			}
			m.SetTab(TabChat)
		},
	})

	if m.isMobilePluginEnabled("workspace-noosphere") {
		tiles = append(tiles,
			appTile{key: "noosphere-chat", skeuo: "sparkle", icon: "sparkles", label: "识海对话", accent: p.Violet, active: inNooChat && webID == "", onTap: func() {
				m.openNoosphereChat(m.mobActiveNoosphereRealmID(snap))
			}},
			appTile{key: "noosphere", skeuo: "noosphere", icon: "noosphere", label: "识海", badge: snap.PendingNoosphere, accent: p.Violet, active: snap.ActiveTab == TabNoosphere && webID == "", onTap: func() {
				m.SetTab(TabNoosphere)
			}},
		)
	}
	if m.isMobilePluginEnabled("workspace-noosphere-avatar") {
		tiles = append(tiles, appTile{
			key: "noosphere-avatar", skeuo: "brain", icon: "mic", label: "识海化身", accent: p.Violet,
			active: webID == "noosphere-avatar",
			onTap: func() {
				m.openNoosphereAvatar(m.mobActiveNoosphereRealmID(snap))
			},
		})
	}

	tiles = append(tiles, appTile{
		key: "inbox", skeuo: "inbox", icon: "tasks", label: "待办",
		badge: snap.PendingInboxCount, active: snap.ActiveTab == TabInbox && webID == "",
		onTap: func() {
			m.SetTab(TabInbox)
		},
	})

	if m.isMobilePluginEnabled("workspace-meetings") {
		tiles = append(tiles, appTile{
			key: "meetings", skeuo: "meetings", icon: "mic", label: "会议",
			active: snap.ActiveTab == TabMore && snap.MoreSubPage == "meetings" && webID == "",
			onTap: func() {
				m.CloseWebOverlay()
				m.activeSessionSheet = ""
				m.moreSubPage = "meetings"
				m.activeTab = TabMore
				m.notifySheet()
			},
		})
	}

	if m.isMobilePluginEnabled("workspace-digest") {
		tiles = append(tiles, appTile{
			key: "digest", skeuo: "digest", icon: "book", label: "复盘",
			active: webID == "digest",
			onTap: func() {
				m.openMobileWebPage("digest", "复盘", "/mobile/digest?embed=1", false)
			},
		})
	}

	if !snap.OfficeMode {
		if m.isMobilePluginEnabled("workspace-groups") {
			tiles = append(tiles, appTile{
				key: "groups", skeuo: "groups", icon: "orbit", label: "群聊",
				active: snap.ActiveTab == TabMore && snap.MoreSubPage == "bots" && webID == "",
				onTap: func() {
					m.CloseWebOverlay()
					m.activeSessionSheet = ""
					m.moreSubPage = "bots"
					m.activeTab = TabMore
					m.notifySheet()
				},
			})
		}
		tiles = append(tiles, appTile{
			key: "bots-studio", skeuo: "bot", icon: "bot", label: "Bot 工作室",
			active: webID == "bots-studio",
			onTap: func() {
				m.openMobileWebPage("bots-studio", "Bot 工作室", "/mobile/bots?embed=1", false)
			},
		})
		if m.isMobilePluginEnabled("workspace-learning-radar") {
			tiles = append(tiles, appTile{
				key: "learning", skeuo: "learning", icon: "compass", label: "成长雷达",
				active: webID == "learning",
				onTap: func() {
					m.openMobileWebPage("learning", "成长雷达", "/mobile/learning?embed=1", false)
				},
			})
		}
		if m.isMobilePluginEnabled("workspace-analytics-gateway") {
			tiles = append(tiles, appTile{
				key: "analytics", skeuo: "analytics", icon: "chart-line", label: "用量统计",
				active: snap.ActiveTab == TabMore && snap.MoreSubPage == "analytics" && webID == "",
				onTap: func() {
					m.CloseWebOverlay()
					m.activeSessionSheet = ""
					m.moreSubPage = "analytics"
					m.activeTab = TabMore
					m.notifySheet()
				},
			})
		}
		if m.isMobilePluginEnabled("workspace-agent-accounts") {
			tiles = append(tiles, appTile{
				key: "accounts", skeuo: "accounts", icon: "key", label: "账号与配额",
				active: snap.ActiveTab == TabMore && snap.MoreSubPage == "accounts" && webID == "",
				onTap: func() {
					m.CloseWebOverlay()
					m.activeSessionSheet = ""
					m.moreSubPage = "accounts"
					m.activeTab = TabMore
					m.notifySheet()
				},
			})
		}
		if m.isMobilePluginEnabled("workspace-backups") {
			tiles = append(tiles, appTile{
				key: "backups", skeuo: "backups", icon: "archive", label: "备份同步",
				active: webID == "backups",
				onTap: func() {
					m.openMobileWebPage("backups", "备份同步", "/mobile/backups?embed=1", false)
				},
			})
		}
		if m.isMobilePluginEnabled("im-bridge") {
			tiles = append(tiles, appTile{
				key: "im-bridge", skeuo: "channels", icon: "globe", label: "消息通道",
				active: webID == "im-bridge",
				onTap: func() {
					m.openMobileWebPage("im-bridge", "消息通道", "/im-bridge?embed=1", false)
				},
			})
		}
		if m.isMobilePluginEnabled("web-sentinel") {
			tiles = append(tiles, appTile{
				key: "web-sentinel", skeuo: "web-sentinel", icon: "eye", label: "网页哨兵",
				active: webID == "web-sentinel",
				onTap: func() {
					m.openMobileWebPage("web-sentinel", "网页哨兵", "/web-sentinel?embed=1", false)
				},
			})
		}
		if m.isMobilePluginEnabled("colab-compute") {
			tiles = append(tiles, appTile{
				key: "colab-compute", skeuo: "compute", icon: "bolt", label: "Colab 算力",
				active: webID == "colab-compute",
				onTap: func() {
					m.openMobileWebPage("colab-compute", "Colab 算力台", "/colab-compute?embed=1", false)
				},
			})
		}
		if m.isMobilePluginEnabled("workspace-collab-stage") {
			tiles = append(tiles, appTile{
				key: "studio", skeuo: "desktop", icon: "layout-dashboard", label: "工位大厅",
				active: webID == "studio",
				onTap: func() {
					m.openMobileWebPage("studio", "工位大厅", "/studio?embed=1", false)
				},
			})
		}
	}

	// Dynamic external extension pages (P1-1)
	if m.store != nil {
		knownIDs := map[string]bool{
			"im-bridge": true, "web-sentinel": true, "colab-compute": true,
			"workspace-noosphere": true, "workspace-digest": true, "workspace-groups": true,
			"workspace-learning-radar": true, "workspace-analytics-gateway": true,
			"workspace-backups": true, "workspace-meetings": true, "workspace-collab-stage": true,
			"workspace-agent-accounts": true,
		}
		var extPages []api.PluginSummary
		m.store.Read(func(st *state.State) {
			for _, pl := range st.PluginCatalog {
				if pl.Source == "builtin" || knownIDs[pl.ID] || !m.store.IsPluginEnabled(pl.ID) {
					continue
				}
				if pl.Contributes != nil && len(pl.Contributes.Pages) > 0 {
					extPages = append(extPages, pl)
				}
			}
		})
		for _, pl := range extPages {
			pl := pl
			pg := pl.Contributes.Pages[0]
			pgID := mobNonEmpty(pg.ID, pl.ID)
			pgLabel := mobNonEmpty(pg.Title, pl.Name, pl.ID)
			pgPath := fmt.Sprintf("/mobile/ext-page/%s/%s?embed=1", url.PathEscape(pl.ID), url.PathEscape(pgID))
			tileKey := "ext-" + pl.ID + "-" + pgID
			tiles = append(tiles, appTile{
				key: tileKey, skeuo: "plugins", icon: "puzzle", label: pgLabel,
				active: webID == tileKey,
				onTap: func() {
					m.openMobileWebPage(tileKey, pgLabel, pgPath, false)
				},
			})
		}
	}

	// Custom Sidebar Integrations (P1-1)
	if m.isMobilePluginEnabled("sidebar-integrations") {
		ext := m.menusExt()
		m.mu.RLock()
		ints := append([]api.IntegrationItem(nil), ext.appsIntegrations...)
		m.mu.RUnlock()
		for _, it := range ints {
			it := it
			if strings.TrimSpace(it.URL) == "" {
				continue
			}
			label := mobNonEmpty(it.Name, it.URL)
			tileKey := "int-" + mobNonEmpty(it.ID, label)
			tiles = append(tiles, appTile{
				key: tileKey, skeuo: "globe", icon: "external-link", label: label,
				active: webID == tileKey,
				onTap: func() {
					if m.IsSameOriginServerURL(it.URL) {
						m.openMobileWebPage(tileKey, label, it.URL, false)
					} else {
						m.closeActiveSessionSheet()
						m.openExternalURL(it.URL)
					}
				},
			})
		}
	}

	tiles = append(tiles,
		appTile{key: "plugins", skeuo: "plugins", icon: "puzzle", label: "功能与插件", onTap: func() {
			m.activeSessionSheet = "plugins"
			m.loadMobilePluginsAsync()
			m.notifySheet()
		}},
		appTile{key: "settings", skeuo: "settings", icon: "settings", label: "应用设置", active: snap.ActiveTab == TabMore && snap.MoreSubPage == "" && webID == "", onTap: func() {
			m.moreSubPage = ""
			m.SetTab(TabMore)
		}},
	)

	gridMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-apps-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(gridMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(0, 0, 4, 0)).Children(func() {
			for rowIdx := 0; rowIdx < len(tiles); rowIdx += 3 {
				end := min(rowIdx+3, len(tiles))
				rowTiles := tiles[rowIdx:end]
				ui.Row().Key(fmt.Sprintf("mob-apps-row-%d", rowIdx)).Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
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
						card := ui.Column().Key("mob-app-tile-"+t.key).
							Style(
								style.Grow(1), style.MinWidth(0), style.Height(74),
								style.Padding(8, 4), style.Gap(5), style.Radius(13),
								style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
								style.Hover(style.Background(p.CardHover)),
								style.Pressed(style.Background(p.CardHover)),
								style.Justify(style.Center), style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							).
							Label(t.label)
						card.Children(func() {
							mobSkeuoIcon(t.skeuo, t.icon, 24, icCol)
							ui.Text(t.label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
							if t.badge > 0 {
								ui.Box().
									Style(style.Position(style.Absolute), style.Top(5), style.Right(7), style.MinWidth(18), style.Height(18), style.Padding(0, 4), style.Radius(99), style.Background(p.Orange), style.Align(style.Center), style.Justify(style.Center)).
									Children(func() {
										ui.Text(mobFormatBadgeCount(t.badge)).Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(750), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
									})
							}
						})
						card.OnClick(func() {
							m.triggerHaptic()
							t.onTap()
						})
					}
					for pad := len(rowTiles); pad < 3; pad++ {
						ui.Box().Style(style.Grow(1), style.MinWidth(0))
					}
				})
			}
		})
	})
}

// --- Global Sheet 2: AI 快速配置向导 (P2-3) ---

func (m *MobileApp) renderAIWizardSheetBody(p theme.Palette, snap *mobileSnap) {
	m.mu.RLock()
	gw := m.gatewayCfg
	gwLoading := m.gatewayLoading
	gwErr := m.gatewayErr
	plList := append([]api.PluginSummary(nil), m.plugins...)
	m.mu.RUnlock()

	m.renderDetailSheetHeaderWithRefresh(p, "sparkle", "AI 快速配置向导", gwLoading, func() {
		m.loadMobileGatewayAsync()
		m.loadMobilePluginsAsync()
	})

	enabledPlugins := 0
	if len(plList) > 0 {
		for _, pl := range plList {
			if pl.Enabled {
				enabledPlugins++
			}
		}
	} else if m.store != nil {
		for _, pl := range mobBuiltinMobilePlugins() {
			if m.store.IsPluginEnabled(pl.ID) {
				enabledPlugins++
			}
		}
	}

	stepRow := func(key, title, desc, badge string, done bool, onTap func()) {
		row := ui.Row().Key("mob-wiz-"+key).
			Style(
				style.Width(style.Percent(100)), style.MinHeight(54), style.Padding(11, 12), style.Gap(10), style.Radius(12),
				style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border),
				style.Hover(style.Background(p.CardHover)),
				style.Pressed(style.Background(p.CardHover)),
				style.Align(style.Center), style.Cursor(style.CursorPointer),
			).
			Label(title)
		row.Children(func() {
			ic := "sparkle"
			icCol := p.Orange
			if done {
				ic = "check-circle"
				icCol = p.Emerald
			}
			mobSVGIcon(ic, 18, icCol)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				ui.Text(desc).Style(style.FontSize(11.5), style.TextColor(p.Muted))
			})
			mobBadge(badge, icCol, p.WellBg)
		})
		if onTap != nil {
			row.OnClick(func() {
				m.triggerHaptic()
				onTap()
			})
		}
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-wiz-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			if gwErr != "" {
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(8), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center)).Children(func() {
					ui.Text("读取配置状态失败："+gwErr).Style(style.FontSize(12), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
					retryBtn := ui.Row().Key("mob-wiz-retry").
						Style(style.Height(34), style.Padding(0, 10), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Red), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label("重试")
					retryBtn.Children(func() {
						ui.Text("重试").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
					})
					retryBtn.OnClick(func() { m.loadMobileGatewayAsync() })
				})
			}

			connBadge := "未连接"
			if snap.Connected {
				connBadge = "已连接"
			}
			stepRow("server", "1. 服务器与智能路由", "配置内网 / 公网双通道与 Bearer Token", connBadge, snap.Connected, func() {
				m.activeSessionSheet = ""
				m.OpenSetup()
			})

			gwDesc := "配置 OpenCodex / Magpie 模型网关与推理端点"
			gwBadge := "去配置"
			gwDone := false
			if gwLoading && gw == nil {
				gwDesc = "正在读取模型网关配置…"
				gwBadge = "读取中"
			} else if gw != nil && (gw.InferenceURL != "" || gw.ManagementURL != "") {
				gwDesc = mobNonEmpty(gw.GatewayType, "gateway") + " · " + mobNonEmpty(gw.InferenceURL, gw.ManagementURL)
				gwBadge = "已配置"
				gwDone = true
			}
			stepRow("gateway", "2. 模型网关与推理线路", gwDesc, gwBadge, gwDone, func() {
				m.activeSessionSheet = "gateway"
				m.loadMobileGatewayAsync()
				m.notifySheet()
			})

			stepRow("accounts", "3. Agent 多账号与配额", fmt.Sprintf("当前已接入 %d 个 Agent 运行时", len(snap.Agents)), mobTernary(len(snap.Agents) > 0, "已接入", "去管理"), len(snap.Agents) > 0, func() {
				m.activeSessionSheet = ""
				m.moreSubPage = "accounts"
				m.activeTab = TabMore
				m.notifySheet()
			})

			plDone := enabledPlugins > 0
			plBadge := "去配置"
			if plDone {
				plBadge = fmt.Sprintf("%d 已启用", enabledPlugins)
			}
			stepRow("plugins", "4. 扩展能力与插件开关", "按需启用识海、黑板、浏览器镜像与会议录音插件", plBadge, plDone, func() {
				m.activeSessionSheet = "plugins"
				m.loadMobilePluginsAsync()
				m.notifySheet()
			})
		})
	})
}

// --- Global Sheet 3: 功能与插件 (P0-5: 409 Permission Consent + Builtin Merge + Store Sync) ---

func (m *MobileApp) renderPluginsSheetBodyStable() {
	ext := m.menusExt()
	searchSig := ext.pluginSearchSig

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		m.mu.RLock()
		loading := m.pluginsLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "puzzle", "功能与插件", loading, func() {
			m.loadMobilePluginsAsync()
		})
	})

	// Stable search bar outside inner Dynamic so keyboard focus is preserved
	ui.Row().Style(
		style.Width(style.Percent(100)), style.Height(40), style.Padding(0, 10), style.Gap(8), style.Radius(10),
		style.Background(func() style.Color { return m.currentPalette().CardActive }),
		style.BorderWidth(1),
		style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		style.Align(style.Center),
	).Children(func() {
		mobSVGIcon("search", 14, m.currentPalette().Subtle)
		ui.TextInputBase(searchSig).
			Placeholder("搜索插件名称或 ID…").
			Key("mob-plugins-search").
			Style(
				style.Grow(1), style.MinWidth(0), style.FontSize(13),
				style.TextColor(func() style.Color { return m.currentPalette().Ink }),
				style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
			).
			FocusRing(false).
			Label("搜索插件")
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.PluginsSig().Get()
		}
		query := strings.ToLower(strings.TrimSpace(searchSig.Get()))
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		m.mu.RLock()
		loading := m.pluginsLoading
		items := append([]api.PluginSummary(nil), m.plugins...)
		errMsg := m.pluginsErr
		filter := ext.pluginFilter
		busyID := ext.pluginBusyID
		pendID := ext.pluginPendingPermID
		pendName := ext.pluginPendingPermName
		pendPerms := append([]string(nil), ext.pluginPendingPerms...)
		pendDetail := ext.pluginPendingPermDetail
		m.mu.RUnlock()

		// Category filter chips
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for _, f := range []struct{ id, lbl string }{
				{"all", "全部"},
				{"enabled", "已启用"},
				{"builtin", "内置"},
				{"extension", "扩展"},
			} {
				f := f
				active := filter == f.id
				bg := p.WellBg
				bd := p.Border
				fg := p.Muted
				if active {
					bg = p.OrangeSoft
					bd = p.Orange
					fg = p.Orange
				}
				chip := ui.Row().Key("mob-pl-flt-"+f.id).
					Style(style.Grow(1), style.Height(34), style.Radius(9), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Label("筛选插件 " + f.lbl)
				chip.Children(func() {
					ui.Text(f.lbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
				})
				chip.OnClick(func() {
					m.triggerHaptic()
					m.mu.Lock()
					ext.pluginFilter = f.id
					m.mu.Unlock()
					m.notifySheet()
				})
			}
		})

		// P0-5: HTTP 409 Permission Consent confirmation panel
		if pendID != "" {
			ui.Column().Key("mob-pl-perm-consent").
				Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(8), style.Radius(12), style.Background(p.AmberSoft), style.BorderWidth(1.5), style.BorderColor(p.Amber)).
				Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
						mobSVGIcon("alert-triangle", 16, p.Amber)
						ui.Text("需要授予插件权限："+mobNonEmpty(pendName, pendID)).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
					})
					if pendDetail != "" {
						ui.Text(pendDetail).Style(style.FontSize(12), style.TextColor(p.Muted))
					}
					if len(pendPerms) > 0 {
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							for _, perm := range pendPerms {
								mobBadge(perm, p.Amber, p.CardBg)
							}
						})
					} else {
						ui.Text("该扩展需要额外系统权限才能启用，确认后将授权并启用。").Style(style.FontSize(12), style.TextColor(p.Muted))
					}
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
						cancelBtn := ui.Row().Key("mob-pl-perm-cancel").
							Style(style.Grow(1), style.Height(42), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("拒绝权限")
						cancelBtn.Children(func() {
							ui.Text("拒绝").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						})
						cancelBtn.OnClick(func() {
							m.mu.Lock()
							ext.pluginPendingPermID = ""
							ext.pluginPendingPermName = ""
							ext.pluginPendingPerms = nil
							ext.pluginPendingPermDetail = ""
							m.mu.Unlock()
							m.pushToast("已取消插件授权，保持停用状态", state.ToastInfo)
							m.notifySheet()
						})

						grantBtn := ui.Row().Key("mob-pl-perm-grant").
							Style(style.Grow(1), style.Height(42), style.Radius(10), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Gap(5), style.Cursor(style.CursorPointer)).
							Label("授权并启用")
						grantBtn.Children(func() {
							mobSVGIcon("check", 14, style.Hex("#FFFFFF"))
							ui.Text("授权并启用").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
						})
						grantBtn.OnClick(func() {
							m.grantAndEnableMobilePluginAsync(pendID, pendPerms)
						})
					})
				})
		}

		if loading && len(items) == 0 {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				theme.LiveSpinner(p, 15)
				ui.Text("正在加载插件目录…").Style(style.FontSize(13), style.TextColor(p.Muted))
			})
			return
		}

		// Filter merged items
		filtered := make([]api.PluginSummary, 0, len(items))
		for _, pl := range items {
			isBuiltin := pl.Source == "builtin"
			switch filter {
			case "enabled":
				if !pl.Enabled {
					continue
				}
			case "builtin":
				if !isBuiltin {
					continue
				}
			case "extension":
				if isBuiltin {
					continue
				}
			}
			if query != "" {
				hay := strings.ToLower(pl.ID + " " + pl.Name + " " + pl.Description)
				if !strings.Contains(hay, query) {
					continue
				}
			}
			filtered = append(filtered, pl)
		}

		scrollMaxH := mobSheetScrollMaxHeight(&snap, 185)
		ui.ScrollView().Key("mob-plugins-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				if errMsg != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}
				if len(filtered) == 0 && errMsg == "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text("暂无匹配的插件").Style(style.FontSize(13), style.TextColor(p.Muted))
					})
					return
				}
				for _, pl := range filtered {
					pl := pl
					isBuiltin := pl.Source == "builtin"
					isBusy := busyID == pl.ID
					ui.Row().Key("mob-pl-"+pl.ID).
						Style(style.Width(style.Percent(100)), style.MinHeight(56), style.Padding(10, 12), style.Gap(10), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).
						Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text(mobNonEmpty(pl.Name, pl.ID)).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
									if isBuiltin {
										mobBadge("内置", p.Blue, p.BlueSoft)
									} else if pl.Version != "" {
										mobBadge("v"+pl.Version, p.Muted, p.WellBg)
									}
								})
								if pl.Description != "" {
									ui.Text(mobFirstLine(pl.Description, 72)).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							if isBusy {
								theme.LiveSpinner(p, 15)
							} else {
								trackBg := p.WellBg
								trackBorder := p.BorderStrong
								thumbAlign := style.Start
								if pl.Enabled {
									trackBg = p.Orange
									trackBorder = p.Orange
									thumbAlign = style.End
								}
								togBtn := ui.Row().
									Key("mob-pl-sw-" + pl.ID).
									Style(
										style.Width(46), style.Height(28), style.Padding(3),
										style.Radius(14), style.Background(trackBg),
										style.BorderWidth(1), style.BorderColor(trackBorder),
										style.Align(style.Center), style.Justify(thumbAlign),
										style.NoShrink(true), style.Cursor(style.CursorPointer),
									).
									Label("切换插件 " + mobNonEmpty(pl.Name, pl.ID))
								togBtn.Children(func() {
									ui.Box().Style(style.Width(20), style.Height(20), style.Radius(10), style.Background(style.Hex("#FFFFFF")))
								})
								togBtn.OnClick(func() {
									m.toggleMobilePluginAsync(pl.ID, isBuiltin, !pl.Enabled)
								})
							}
						})
				}
			})
		})
	})
}

// --- Global Sheet 4: 扫码登录电脑 (P0-1: plugins/camera + /api/v1/auth/qr/{inspect,approve}) ---

func (m *MobileApp) renderQRLoginSheetBody() {
	ext := m.menusExt()
	ui.OnCleanup(func() {
		m.destroyMobileQRCamera()
	})

	ui.Dynamic(func() {
		p := m.currentPalette()
		m.renderDetailSheetHeader(p, "camera", "扫码登录电脑")
	})

	qrSig := m.qrInputDraftSig
	if qrSig == nil {
		qrSig = ui.NewSignal("").OwnedWrite()
	}

	// Dynamic top section: Camera preview + Step 2 Confirmation + Error/Status banners
	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()

		m.mu.RLock()
		step := ext.qrStep
		inspect := ext.qrInspect
		errMsg := ext.qrErr
		statusMsg := ext.qrStatusMsg
		camActive := ext.qrCameraActive
		camErr := ext.qrCameraErr
		cam := ext.qrCam
		m.mu.RUnlock()

		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			if errMsg != "" {
				ui.Box().Key("mob-qr-err").Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if statusMsg != "" {
				ui.Box().Key("mob-qr-status").Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.EmeraldSoft), style.BorderWidth(1), style.BorderColor(p.Emerald)).Children(func() {
					ui.Text(statusMsg).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Emerald))
				})
			}

			// Step 2: Inspect confirmed -> show 6-digit confirmation code & device name
			if step == "confirm" && inspect != nil {
				ui.Column().Key("mob-qr-confirm-card").
					Style(style.Width(style.Percent(100)), style.Padding(14), style.Gap(10), style.Radius(14), style.Background(p.OrangeSoft), style.BorderWidth(1.5), style.BorderColor(p.Orange)).
					Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
							mobSVGIcon("check-circle", 18, p.Orange)
							ui.Text("请核对电脑端登录确认码").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1))
						})
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(10), style.Background(p.CardBg), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(inspect.ConfirmationCode, "------")).Style(style.Font("monospace"), style.FontSize(26), style.FontWeight(750), style.TextColor(p.Orange), style.SingleLine(true))
						})
						devText := fmt.Sprintf("目标设备：%s", mobNonEmpty(inspect.Device, "电脑浏览器"))
						if inspect.ExpiresAt != "" {
							devText += " · 有效至 " + mobFormatShortTime(inspect.ExpiresAt)
						}
						ui.Text(devText).Style(style.FontSize(12), style.TextColor(p.Muted))

						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							rejBtn := ui.Row().Key("mob-qr-reject").
								Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("拒绝登录")
							rejBtn.Children(func() {
								ui.Text("拒绝").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
							})
							rejBtn.OnClick(func() {
								m.triggerHaptic()
								m.decideMobileQRLoginAsync("reject")
							})

							okBtn := ui.Row().Key("mob-qr-approve").
								Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Gap(6), style.Cursor(style.CursorPointer)).
								Label("确认登录电脑")
							okBtn.Children(func() {
								mobSVGIcon("check", 15, style.Hex("#FFFFFF"))
								ui.Text("确认登录电脑").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
							})
							okBtn.OnClick(func() {
								m.triggerHaptic()
								m.decideMobileQRLoginAsync("approve")
							})
						})
					})
				return
			}

			if step == "inspecting" || step == "submitting" {
				lbl := "正在校验电脑端二维码…"
				if step == "submitting" {
					lbl = "正在提交授权结果…"
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(16), style.Justify(style.Center), style.Align(style.Center), style.Gap(8), style.Radius(12), style.Background(p.CardActive)).Children(func() {
					theme.LiveSpinner(p, 15)
					ui.Text(lbl).Style(style.FontSize(13), style.TextColor(p.Ink))
				})
				return
			}

			// Native Camera Viewfinder (iOS/Android via plugins/camera)
			if camActive && cam != nil {
				ui.Column().Key("mob-qr-camera-box").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(210), style.Radius(12), style.Overflow(style.Clip), style.BorderWidth(1.5), style.BorderColor(p.Orange)).Children(func() {
						ui.WebView(cam).Style(style.Width(style.Fill), style.Height(style.Fill))
					})
					ui.Text("请将镜头对准电脑端星序登录二维码，识别后将自动弹出 6 位确认码。").Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
			} else {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(5), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
					ui.Text("扫码授权电脑端登录 / 设备配对").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink))
					ui.Text("支持原生相机扫描或粘贴电脑端 /auth/qr 二维码链接（二次确认 6 位验证码），也兼容 astrorder://connect 配对链接。").Style(style.FontSize(12), style.TextColor(p.Muted))
					if camErr != "" {
						ui.Text(camErr).Style(style.FontSize(11.5), style.TextColor(p.Amber))
					}
				})
			}

			camBtnLabel := "开启原生相机扫码"
			camBtnBg := p.CardActive
			camBtnFg := p.Ink
			if camActive {
				camBtnLabel = "关闭相机取景"
				camBtnBg = p.WellBg
			}
			camBtn := ui.Row().Key("mob-qr-camera-toggle").
				Style(
					style.Width(style.Percent(100)), style.Height(44), style.Radius(11), style.Gap(6),
					style.Background(camBtnBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
					style.Hover(style.Background(p.CardHover)), style.Pressed(style.Background(p.CardHover)),
					style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer),
				).
				Label(camBtnLabel)
			camBtn.Children(func() {
				mobSVGIcon("camera", 15, p.Orange)
				ui.Text(camBtnLabel).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(camBtnFg), style.SingleLine(true))
			})
			camBtn.OnClick(func() {
				m.triggerHaptic()
				if camActive {
					m.destroyMobileQRCamera()
					m.notifySheet()
				} else {
					m.startMobileQRCamera()
				}
			})
		})
	})

	// Stable input + fallback buttons (kept outside inner Dynamic so paste/typing never loses focus)
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
		ui.Row().Style(
			style.Width(style.Percent(100)), style.Height(44), style.Padding(0, 12), style.Radius(11),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center),
		).Children(func() {
			ui.TextInputBase(qrSig).
				Placeholder("粘贴 https://.../auth/qr#id=... 或 astrorder://connect...").
				Key("mob-qr-input").
				Style(
					style.Width(style.Percent(100)),
					style.FontSize(13),
					style.TextColor(func() style.Color { return m.currentPalette().Ink }),
					style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
				).
				FocusRing(false).
				Label("扫码授权链接")
		})

		ui.Dynamic(func() {
			p := m.currentPalette()
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				pasteBtn := ui.Row().Key("mob-qr-paste").
					Style(
						style.Grow(1), style.Height(44), style.Radius(11),
						style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("读取剪贴板")
				pasteBtn.Children(func() {
					mobSVGIcon("copy", 14, p.Muted)
					ui.Text("读取剪贴板").Style(style.FontSize(13), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true))
				})
				pasteBtn.OnClick(func() {
					m.triggerHaptic()
					var txt string
					if c := m.currentCtx(); c != nil {
						txt = strings.TrimSpace(c.Clipboard().Text())
					} else if mygo.App.IsReady() {
						txt = strings.TrimSpace(mygo.Clipboard.ReadText())
					}
					if txt != "" {
						qrSig.Set(txt)
						m.notifySheet()
					} else {
						m.pushToast("剪贴板暂无链接", state.ToastInfo)
					}
				})

				applyBtn := ui.Row().Key("mob-qr-apply").
					Style(
						style.Grow(1), style.Height(44), style.Radius(11),
						style.Background(p.Orange),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("确认授权")
				applyBtn.Children(func() {
					mobSVGIcon("check", 14, style.Hex("#FFFFFF"))
					ui.Text("解析并验证").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
				applyBtn.OnClick(func() {
					m.triggerHaptic()
					m.submitMobileQRPayload(strings.TrimSpace(qrSig.Peek()))
				})
			})
		})
	})
}

// --- Global Sheet 5: 内核管理 (P1-2: Typed JSON + Red/Amber/Green Badges + AGENTS.md Redline) ---

type mobKernelCard struct {
	Key        string
	Title      string
	StatusText string
	Tone       string // "healthy" | "warn" | "error"
	Details    []string
}

func parseMobileKernelCards(st map[string]any) (cards []mobKernelCard, hasTypedApp bool, updateAvail bool) {
	if len(st) == 0 {
		return nil, false, false
	}

	readNestedPID := func(m map[string]any) string {
		if proc, ok := m["process"].(map[string]any); ok {
			if pid := mobAnyStr(proc["pid"]); pid != "" && pid != "0" {
				return pid
			}
		}
		if pid := mobAnyStr(m["pid"]); pid != "" && pid != "0" {
			return pid
		}
		return ""
	}

	classifyTone := func(stateStr string, hasHealthy bool, healthy bool) (string, string) {
		low := strings.ToLower(strings.TrimSpace(stateStr))
		if hasHealthy {
			if healthy {
				return "运行正常", "healthy"
			}
			if low == "" {
				return "异常", "error"
			}
			return stateStr, "error"
		}
		switch low {
		case "running", "healthy", "ok", "online":
			return "运行正常", "healthy"
		case "starting", "restarting", "degraded", "updating", "queued", "staged":
			return mobNonEmpty(stateStr, "处理中"), "warn"
		case "stopped", "error", "failed", "unhealthy", "offline", "crashed":
			return mobNonEmpty(stateStr, "已停止"), "error"
		default:
			if low == "" {
				return "状态未知", "warn"
			}
			return stateStr, "warn"
		}
	}

	// Standard backend contract: {app, daemon, update}
	if appMap, ok := st["app"].(map[string]any); ok {
		hasTypedApp = true
		healthy, hasHealthy := appMap["healthy"].(bool)
		stateStr := mobNonEmpty(mobAnyStr(appMap["state"]), mobAnyStr(appMap["status"]))
		lbl, tone := classifyTone(stateStr, hasHealthy, healthy)
		var det []string
		if pid := readNestedPID(appMap); pid != "" {
			det = append(det, "PID "+pid)
		}
		if v := mobAnyStr(appMap["version"]); v != "" {
			det = append(det, "版本 "+v)
		}
		if addr := mobAnyStr(appMap["url"]); addr != "" {
			det = append(det, addr)
		}
		cards = append(cards, mobKernelCard{
			Key:        "app",
			Title:      mobNonEmpty(mobAnyStr(appMap["label"]), "大内核 app-server"),
			StatusText: lbl,
			Tone:       tone,
			Details:    det,
		})
	}

	if dMap, ok := st["daemon"].(map[string]any); ok {
		stateStr := mobNonEmpty(mobAnyStr(dMap["state"]), mobAnyStr(dMap["status"]))
		lbl, tone := classifyTone(stateStr, false, false)
		var det []string
		if pid := readNestedPID(dMap); pid != "" {
			det = append(det, "PID "+pid)
		}
		if v := mobAnyStr(dMap["version"]); v != "" {
			det = append(det, "版本 "+v)
		}
		switch active := dMap["active_sessions"].(type) {
		case map[string]any:
			det = append(det, fmt.Sprintf("活跃会话 %d", len(active)))
		case []any:
			det = append(det, fmt.Sprintf("活跃会话 %d", len(active)))
		case float64:
			det = append(det, fmt.Sprintf("活跃会话 %d", int(active)))
		}
		cards = append(cards, mobKernelCard{
			Key:        "daemon",
			Title:      mobNonEmpty(mobAnyStr(dMap["label"]), "小内核 sessiond"),
			StatusText: lbl,
			Tone:       tone,
			Details:    det,
		})
	}

	if uMap, ok := st["update"].(map[string]any); ok {
		avail, _ := uMap["update_available"].(bool)
		updateAvail = avail
		lbl := "已是最新"
		tone := "healthy"
		if avail {
			lbl = "有已暂存更新"
			tone = "warn"
		}
		var det []string
		if cur := mobAnyStr(uMap["current_version"]); cur != "" {
			det = append(det, "当前 "+cur)
		}
		if next := mobNonEmpty(mobAnyStr(uMap["staged_version"]), mobAnyStr(uMap["available_version"]), mobAnyStr(uMap["next_version"])); next != "" {
			det = append(det, "暂存 "+next)
		}
		if avail {
			det = append(det, "请在电脑托盘「小内核 → 更新小内核」手动激活")
		}
		cards = append(cards, mobKernelCard{
			Key:        "update",
			Title:      "小内核更新检测",
			StatusText: lbl,
			Tone:       tone,
			Details:    det,
		})
	}

	// Fallback for legacy/mock keys (e.g. app_server, sessiond)
	if len(cards) == 0 {
		keys := make([]string, 0, len(st))
		for k := range st {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			sub, ok := st[k].(map[string]any)
			if !ok {
				cards = append(cards, mobKernelCard{
					Key:        k,
					Title:      k,
					StatusText: mobAnyStr(st[k]),
					Tone:       "warn",
				})
				continue
			}
			healthy, hasHealthy := sub["healthy"].(bool)
			stateStr := mobNonEmpty(mobAnyStr(sub["status"]), mobAnyStr(sub["state"]))
			lbl, tone := classifyTone(stateStr, hasHealthy, healthy)
			var det []string
			if v := mobAnyStr(sub["version"]); v != "" {
				det = append(det, "版本 "+v)
			}
			if pid := readNestedPID(sub); pid != "" {
				det = append(det, "PID "+pid)
			}
			if addr := mobAnyStr(sub["url"]); addr != "" {
				det = append(det, addr)
			}
			cards = append(cards, mobKernelCard{
				Key:        k,
				Title:      mobNonEmpty(mobAnyStr(sub["label"]), mobAnyStr(sub["name"]), k),
				StatusText: lbl,
				Tone:       tone,
				Details:    det,
			})
		}
	}
	return cards, hasTypedApp, updateAvail
}

func (m *MobileApp) renderKernelsSheetBody(p theme.Palette, snap *mobileSnap) {
	ext := m.menusExt()
	m.mu.RLock()
	loading := m.kernelsLoading
	st := m.kernelsStatus
	errMsg := m.kernelsErr
	opID := ext.kernelOpID
	opMsg := ext.kernelOpMsg
	opErr := ext.kernelOpErr
	confirmAppRst := ext.kernelConfirmAppRst
	m.mu.RUnlock()

	m.renderDetailSheetHeaderWithRefresh(p, "cpu", "内核管理", loading, func() {
		m.loadMobileKernelsAsync()
	})

	if loading && st == nil {
		ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
			theme.LiveSpinner(p, 15)
			ui.Text("正在检测大小内核运行状态…").Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}

	cards, hasTypedApp, _ := parseMobileKernelCards(st)
	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-kernels-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			if errMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if opErr != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(opErr).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if opMsg != "" {
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(8), style.Radius(10), style.Background(p.BlueSoft), style.BorderWidth(1), style.BorderColor(p.Blue), style.Align(style.Center)).Children(func() {
					if opID != "" {
						theme.LiveSpinner(p, 13)
					}
					ui.Text(opMsg).Style(style.FontSize(12), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
				})
			}

			if len(cards) == 0 && errMsg == "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text("暂未获取到内核状态").Style(style.FontSize(13), style.TextColor(p.Muted))
				})
			} else {
				for _, card := range cards {
					card := card
					badgeFg, badgeBg := p.Emerald, p.EmeraldSoft
					switch card.Tone {
					case "warn":
						badgeFg, badgeBg = p.Amber, p.AmberSoft
					case "error":
						badgeFg, badgeBg = p.Red, p.RedSoft
					}
					ui.Column().Key("mob-kern-"+card.Key).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(4), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							ui.Text(card.Title).Style(style.FontSize(13.5), style.FontWeight(680), style.TextColor(p.Ink), style.Grow(1), style.SingleLine(true))
							mobBadge(card.StatusText, badgeFg, badgeBg)
						})
						if len(card.Details) > 0 {
							ui.Text(strings.Join(card.Details, " · ")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
						}
					})
				}
			}

			// AGENTS.md safety boundary notice: Small Kernel is never auto-activated from mobile
			ui.Column().Key("mob-kern-boundary-note").Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(4), style.Radius(11), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
				ui.Text("双内核运维边界说明").Style(style.FontSize(12), style.FontWeight(680), style.TextColor(p.Ink))
				ui.Text("小内核 (sessiond) 仅暂存更新包，为防止中断进行中的 Agent 与终端会话，须在电脑端托盘「小内核 → 更新小内核」手动激活。").Style(style.FontSize(11.5), style.TextColor(p.Muted))
			})

			// Controlled Big Kernel (app) restart with explicit 2-step confirmation
			if hasTypedApp {
				if confirmAppRst {
					ui.Column().Key("mob-kern-confirm-app").Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(8), style.Radius(12), style.Background(p.AmberSoft), style.BorderWidth(1.5), style.BorderColor(p.Amber)).Children(func() {
						ui.Text("确认受控重启大内核 (app-server)？").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink))
						ui.Text("重启大内核会短暂断开连接并可能中断进行中的会议录音（小内核托管的 Agent 会话不受影响）。请确认当前无会议录音。").Style(style.FontSize(12), style.TextColor(p.Muted))
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							cancelBtn := ui.Row().Key("mob-kern-app-cancel").
								Style(style.Grow(1), style.Height(42), style.Radius(10), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("取消")
							cancelBtn.Children(func() { ui.Text("取消").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink)) })
							cancelBtn.OnClick(func() {
								m.mu.Lock()
								ext.kernelConfirmAppRst = false
								m.mu.Unlock()
								m.notifySheet()
							})

							okBtn := ui.Row().Key("mob-kern-app-confirm").
								Style(style.Grow(1), style.Height(42), style.Radius(10), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("确认重启大内核")
							okBtn.Children(func() { ui.Text("确认重启大内核").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
							okBtn.OnClick(func() {
								m.mu.Lock()
								ext.kernelConfirmAppRst = false
								m.mu.Unlock()
								m.restartMobileAppKernelAsync()
							})
						})
					})
				} else if opID == "" {
					rstBtn := ui.Row().Key("mob-kern-app-restart").
						Style(
							style.Width(style.Percent(100)), style.Height(44), style.Radius(11),
							style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Amber),
							style.Hover(style.Background(p.AmberSoft)), style.Pressed(style.Background(p.AmberSoft)),
							style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
							style.Cursor(style.CursorPointer),
						).
						Label("受控重启大内核")
					rstBtn.Children(func() {
						mobSVGIcon("refresh", 14, p.Amber)
						ui.Text("受控重启大内核 (app-server)").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					})
					rstBtn.OnClick(func() {
						m.triggerHaptic()
						m.mu.Lock()
						ext.kernelConfirmAppRst = true
						m.mu.Unlock()
						m.notifySheet()
					})
				}
			}

			refBtn := ui.Row().Key("mob-kernels-refresh").
				Style(
					style.Width(style.Percent(100)), style.Height(44), style.Radius(11),
					style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
					style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
					style.Cursor(style.CursorPointer),
				).
				Label("刷新内核状态")
			refBtn.Children(func() {
				mobSVGIcon("refresh", 14, p.Orange)
				ui.Text("刷新内核状态").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
			})
			refBtn.OnClick(func() {
				m.triggerHaptic()
				m.loadMobileKernelsAsync()
			})
		})
	})
}

// --- Global Sheet 6: 连接管理 (P1-5: Refresh / Discover / Test / Connect / Disconnect) ---

func (m *MobileApp) renderConnectionsSheetBody(p theme.Palette, snap *mobileSnap) {
	ext := m.menusExt()
	m.mu.RLock()
	loading := m.connectionsLoading
	conn := m.connectionsSnap
	errMsg := m.connectionsErr
	busyID := ext.connBusyID
	actMsg := ext.connActionMsg
	actErr := ext.connActionErr
	m.mu.RUnlock()

	m.renderDetailSheetHeaderWithRefresh(p, "network", "连接管理", loading, func() {
		m.loadMobileConnectionsAsync()
	})

	if loading && conn == nil {
		ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
			theme.LiveSpinner(p, 15)
			ui.Text("正在读取 Local / WSL / SSH 环境连接…").Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}

	miniActionBtn := func(key, label string, fg, bg, bd style.Color, disabled bool, onClick func()) {
		btn := ui.Row().Key(key).
			Style(
				style.Height(34), style.Padding(0, 10), style.Radius(8),
				style.Background(bg), style.BorderWidth(1), style.BorderColor(bd),
				style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer),
			).
			Label(label)
		btn.Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
		})
		if !disabled && onClick != nil {
			btn.OnClick(func() {
				m.triggerHaptic()
				onClick()
			})
		}
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-conn-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			if errMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if actErr != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(actErr).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if actMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.EmeraldSoft), style.BorderWidth(1), style.BorderColor(p.Emerald)).Children(func() {
					ui.Text(actMsg).Style(style.FontSize(12), style.TextColor(p.Emerald))
				})
			}

			if conn != nil {
				if len(conn.Local) > 0 {
					ui.Column().Key("mob-conn-local").Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(8), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							theme.StatusDot(p.Emerald, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text("本机环境 (Local)").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								ui.Text(mobNonEmpty(mobAnyStr(conn.Local["workspace"]), mobAnyStr(conn.Local["platform"]), "已就绪")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
							mobBadge("online", p.Emerald, p.EmeraldSoft)
						})
						ui.Row().Style(style.Gap(6)).Children(func() {
							miniActionBtn("mob-conn-local-disc", mobTernary(busyID == "local", "探测中…", "探测 Agent"), p.Ink, p.WellBg, p.BorderStrong, busyID != "", func() {
								m.discoverMobileEnvironmentAsync("local", "本机环境")
							})
						})
					})
				}
				for idx, w := range conn.WSL {
					w := w
					name := mobNonEmpty(mobAnyStr(w["distro"]), mobAnyStr(w["name"]), fmt.Sprintf("WSL #%d", idx+1))
					envID := mobNonEmpty(mobAnyStr(w["id"]), "wsl:"+name)
					stateStr := mobNonEmpty(mobAnyStr(w["state"]), "connected")
					ui.Column().Key(fmt.Sprintf("mob-conn-wsl-%d", idx)).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(8), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							theme.StatusDot(p.Blue, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text("WSL · "+name).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								if ws := mobAnyStr(w["workspace"]); ws != "" {
									ui.Text(ws).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							mobBadge(stateStr, p.Blue, p.BlueSoft)
						})
						ui.Row().Style(style.Gap(6)).Children(func() {
							miniActionBtn(fmt.Sprintf("mob-conn-wsl-disc-%d", idx), mobTernary(busyID == envID, "探测中…", "探测环境"), p.Blue, p.BlueSoft, p.Blue.Alpha(0.35), busyID != "", func() {
								m.discoverMobileEnvironmentAsync(envID, "WSL "+name)
							})
						})
					})
				}
				for _, sc := range conn.SSH {
					sc := sc
					isConn := sc.Connected || strings.EqualFold(sc.State, "connected")
					dot := p.Subtle
					badgeFg, badgeBg := p.Ink, p.WellBg
					if isConn {
						dot = p.Emerald
						badgeFg, badgeBg = p.Emerald, p.EmeraldSoft
					} else if strings.EqualFold(sc.State, "error") || strings.EqualFold(sc.State, "failed") {
						dot = p.Red
						badgeFg, badgeBg = p.Red, p.RedSoft
					}
					label := mobNonEmpty(sc.DisplayName, sc.ProfileName, sc.Host, sc.ID)
					ui.Column().Key("mob-conn-ssh-"+sc.ID).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(8), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							theme.StatusDot(dot, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(label).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								hostLine := sc.Host
								if sc.User != "" {
									hostLine = sc.User + "@" + hostLine
								} else if sc.Username != "" {
									hostLine = sc.Username + "@" + hostLine
								}
								if sc.Port > 0 && sc.Port != 22 {
									hostLine = fmt.Sprintf("%s:%d", hostLine, sc.Port)
								}
								ui.Text(mobNonEmpty(hostLine, sc.Workspace, "SSH")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
							mobBadge(mobNonEmpty(sc.State, mobTernary(isConn, "connected", "idle")), badgeFg, badgeBg)
						})
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							if isConn {
								miniActionBtn("mob-ssh-dis-"+sc.ID, mobTernary(busyID == sc.ID, "处理中…", "断开"), p.Red, p.RedSoft, p.Red.Alpha(0.35), busyID != "", func() {
									m.sshConnectionActionAsync(sc.ID, label, "disconnect")
								})
							} else {
								miniActionBtn("mob-ssh-con-"+sc.ID, mobTernary(busyID == sc.ID, "连接中…", "连接"), p.Emerald, p.EmeraldSoft, p.Emerald.Alpha(0.35), busyID != "", func() {
									m.sshConnectionActionAsync(sc.ID, label, "connect")
								})
							}
							miniActionBtn("mob-ssh-tst-"+sc.ID, "测试连通", p.Ink, p.WellBg, p.BorderStrong, busyID != "", func() {
								m.sshConnectionActionAsync(sc.ID, label, "test")
							})
							miniActionBtn("mob-ssh-dsc-"+sc.ID, "探测 Agent", p.Orange, p.OrangeSoft, p.Orange.Alpha(0.35), busyID != "", func() {
								m.discoverMobileEnvironmentAsync(sc.ID, label)
							})
						})
					})
				}
				if len(conn.Local) == 0 && len(conn.WSL) == 0 && len(conn.SSH) == 0 {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(20), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text("暂无已配置的远程连接").Style(style.FontSize(13), style.TextColor(p.Muted))
					})
				}
			}
		})
	})
}

// --- Global Sheet 7: 模型网关 (P1-5 + P2-1: Scrollable Editable Form + Profile Switch + Model Sync) ---

func (m *MobileApp) renderGatewaySheetBodyStable() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		m.mu.RLock()
		loading := m.gatewayLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "sliders", "模型网关", loading, func() {
			m.loadMobileGatewayAsync()
		})
	})

	inputField := func(key, label, placeholder string, sig *ui.Signal[string], password bool) {
		ui.Column().Key(key).Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(func() style.Color { return m.currentPalette().Muted }), style.SingleLine(true))
			ui.Row().Style(
				style.Width(style.Percent(100)), style.Height(42), style.Padding(0, 10), style.Radius(10),
				style.Background(func() style.Color { return m.currentPalette().CardActive }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
				style.Align(style.Center),
			).Children(func() {
				in := ui.TextInputBase(sig).
					Placeholder(placeholder)
				if password {
					in.Password(true)
				}
				in.Key(key + "-in").
					Style(
						style.Width(style.Percent(100)),
						style.Font("monospace"),
						style.FontSize(12.5),
						style.TextColor(func() style.Color { return m.currentPalette().Ink }),
						style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
					).
					FocusRing(false).
					Label(label)
			})
		})
	}

	c := ui.Current()
	sizeReader := c.Size()
	safeReader := c.SafeArea()
	ui.ScrollView().Key("mob-gateway-scroll").
		Style(
			style.Width(style.Percent(100)),
			style.Dynamic(func() style.Attr {
				vh := sizeReader.Get().Height
				sa := safeReader.Get()
				if vh <= 0 {
					vh = 760
				}
				avail := vh - sa.Top - sa.Bottom - 110
				capH := min(max(float32(180), vh*0.66), max(float32(180), avail))
				return style.MaxHeight(capH)
			}),
		).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10), style.Padding(0, 0, 6, 0)).Children(func() {
				// Dynamic status banners & Gateway Type selector
				ui.Dynamic(func() {
					m.sheetRev.Track()
					m.uiRev.Track()
					p := m.currentPalette()
					m.mu.RLock()
					loading := m.gatewayLoading
					gw := m.gatewayCfg
					errMsg := m.gatewayErr
					gwType := ext.gwType
					actMsg := ext.gwMsg
					actErr := ext.gwActionErr
					m.mu.RUnlock()

					if loading && gw == nil {
						ui.Row().Style(style.Width(style.Percent(100)), style.Padding(14), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
							theme.LiveSpinner(p, 15)
							ui.Text("正在读取模型网关配置…").Style(style.FontSize(13), style.TextColor(p.Muted))
						})
					}
					if errMsg != "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
							ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
						})
					}
					if actErr != "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
							ui.Text(actErr).Style(style.FontSize(12), style.TextColor(p.Red))
						})
					}
					if actMsg != "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.EmeraldSoft), style.BorderWidth(1), style.BorderColor(p.Emerald)).Children(func() {
							ui.Text(actMsg).Style(style.FontSize(12), style.TextColor(p.Emerald))
						})
					}

					// Gateway type switcher
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
						ui.Text("网关类型").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted))
						ui.Row().Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(4), style.Radius(10), style.Background(p.WellBg)).Children(func() {
							for _, gt := range []struct{ id, lbl string }{
								{"opencodex", "OpenCodex"},
								{"magpie", "Magpie"},
							} {
								gt := gt
								sel := strings.EqualFold(gwType, gt.id)
								bg := style.Transparent
								fg := p.Muted
								if sel {
									bg = p.CardBg
									fg = p.Ink
								}
								seg := ui.Row().Key("mob-gw-type-"+gt.id).
									Style(style.Grow(1), style.Height(36), style.Radius(8), style.Background(bg), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("网关类型 " + gt.lbl)
								seg.Children(func() {
									ui.Text(gt.lbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
								})
								seg.OnClick(func() {
									m.triggerHaptic()
									m.mu.Lock()
									ext.gwType = gt.id
									m.mu.Unlock()
									m.notifySheet()
								})
							}
						})
					})

					if gw != nil && (gw.MaskedKey != "" || gw.MaskedManagementKey != "") {
						ui.Textf("当前密钥：推理 %s · 管理 %s", mobNonEmpty(gw.MaskedKey, "未设"), mobNonEmpty(gw.MaskedManagementKey, "未设")).
							Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle))
					}
				})

				// Stable editable inputs
				inputField("mob-gw-inf", "推理地址 (Inference URL)", "https://gw.example/v1", ext.gwInfURLSig, false)
				inputField("mob-gw-mgmt", "管理地址 (Management URL)", "https://gw.example/admin", ext.gwMgmtURLSig, false)
				inputField("mob-gw-key", "推理密钥（留空保持原密钥）", "sk-...", ext.gwAPIKeySig, true)
				inputField("mob-gw-mkey", "管理密钥（留空保持原密钥）", "管理端 API Key…", ext.gwMgmtKeySig, true)

				// Action buttons + Sync Jobs
				ui.Dynamic(func() {
					m.sheetRev.Track()
					m.uiRev.Track()
					p := m.currentPalette()
					m.mu.RLock()
					saving := ext.gwSaving
					syncing := ext.gwSyncing
					targets := append([]api.CapabilityTarget(nil), ext.gwTargets...)
					jobs := append([]api.ModelSyncJob(nil), ext.gwJobs...)
					m.mu.RUnlock()

					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
						saveBtn := ui.Row().Key("mob-gw-save").
							Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Gap(6), style.Cursor(style.CursorPointer)).
							Label("保存网关配置")
						saveBtn.Children(func() {
							if saving {
								theme.LiveSpinner(p, 14)
								ui.Text("保存中…").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
							} else {
								mobSVGIcon("check", 14, style.Hex("#FFFFFF"))
								ui.Text("保存配置").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
							}
						})
						saveBtn.OnClick(func() {
							if !saving {
								m.saveMobileGatewayConfigAsync()
							}
						})

						syncBtn := ui.Row().Key("mob-gw-sync").
							Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Hover(style.Background(p.CardHover)), style.Justify(style.Center), style.Align(style.Center), style.Gap(6), style.Cursor(style.CursorPointer)).
							Label("同步模型目录")
						syncBtn.Children(func() {
							if syncing {
								theme.LiveSpinner(p, 14)
								ui.Text("同步中…").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
							} else {
								mobSVGIcon("refresh", 14, p.Orange)
								ui.Text("同步模型").Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
							}
						})
						syncBtn.OnClick(func() {
							if !syncing {
								m.triggerMobileModelSyncAsync()
							}
						})
					})

					if len(targets) > 0 {
						ui.Textf("可同步节点：%d 个", len(targets)).Style(style.FontSize(11.5), style.TextColor(p.Muted))
					}
					if len(jobs) > 0 {
						mobSectionTitle(p, "最近模型同步任务", fmt.Sprintf("%d 条", len(jobs)))
						for idx, jb := range jobs {
							if idx >= 4 {
								break
							}
							fg, bg := p.Blue, p.BlueSoft
							switch strings.ToLower(jb.Status) {
							case "success", "completed":
								fg, bg = p.Emerald, p.EmeraldSoft
							case "failed", "error":
								fg, bg = p.Red, p.RedSoft
							}
							ui.Row().Key("mob-gw-job-"+jb.ID).Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(8), style.Radius(10), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text(mobNonEmpty(jb.ID, "模型同步")).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
									if jb.Error != "" {
										ui.Text(mobFirstLine(jb.Error, 64)).Style(style.FontSize(11), style.TextColor(p.Red), style.SingleLine(true), style.Ellipsis("…"))
									} else if jb.CreatedAt != "" {
										ui.Text(mobFormatShortTime(jb.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted))
									}
								})
								mobBadge(mobNonEmpty(jb.Status, "running"), fg, bg)
							})
						}
					}
				})
			})
		})
}

// --- Session Sheet 1: 提问目录 ---

func (m *MobileApp) renderOutlineSheetBody(p theme.Palette, snap *mobileSnap) {
	turns := m.collectUserTurns(snap)
	m.renderDetailSheetHeader(p, "tasks", fmt.Sprintf("提问目录 (%d 轮)", len(turns)))

	if len(turns) == 0 {
		ui.Box().Style(style.Width(style.Percent(100)), style.Padding(24, 12), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Text("当前会话暂无用户提问").Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-outline-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(7)).Children(func() {
			for _, item := range turns {
				item := item
				preview := mobFirstLine(item.msg.EffectiveText(), 68)
				if preview == "" && len(item.msg.Attachments) > 0 {
					preview = fmt.Sprintf("[图片/附件 ×%d]", len(item.msg.Attachments))
				}
				row := ui.Row().Key(fmt.Sprintf("mob-outline-t-%d", item.turnNum)).
					Style(
						style.Width(style.Percent(100)), style.MinHeight(46), style.Padding(9, 12), style.Gap(10),
						style.Align(style.Center), style.Radius(11),
						style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
					).
					Label(fmt.Sprintf("第 %d 轮 %s", item.turnNum, preview))
				row.Children(func() {
					ui.Box().
						Style(style.MinWidth(26), style.Height(22), style.Padding(0, 6), style.Radius(99), style.Background(p.OrangeSoft), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							ui.Textf("#%d", item.turnNum).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
						})
					ui.Text(preview).Style(style.FontSize(13), style.FontWeight(550), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					if ts := mobFormatShortTime(item.msg.CreatedAt); ts != "" {
						ui.Text(ts).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
					}
				})
				row.OnClick(func() {
					m.activeSessionSheet = ""
					m.scrollChatToRowIndex(item.rowIdx)
					m.triggerHaptic()
					m.notifySheet()
				})
			}
		})
	})
}

// --- Session Sheet 2: 展开长消息编辑 (P1-16 + P2-7) ---

func (m *MobileApp) renderExpandedEditorSheetBody() {
	compSig := m.composerInputSig
	if compSig == nil {
		compSig = ui.NewSignal(m.composerInput).OwnedWrite()
	}

	ui.Dynamic(func() {
		p := m.currentPalette()
		raw := compSig.Get()
		rCount := len([]rune(raw))
		lines := 1
		if raw != "" {
			lines = strings.Count(raw, "\n") + 1
		}
		m.renderDetailSheetHeader(p, "maximize", fmt.Sprintf("长消息编辑 · %d 行 · %d 字", lines, rCount))
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.ComposerSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()
		if snap.HasSession && mobSessionIsReadOnlyOrArchived(snap.Session) {
			ui.Box().Key("mob-exp-ro-banner").Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Radius(10), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber)).Children(func() {
				ui.Text("当前会话为只读或已归档状态，暂不可发送消息。").Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Amber))
			})
		}
		if len(snap.Composer.Attachments) > 0 {
			ui.Row().Key("mob-exp-att-row").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				mobBadge(fmt.Sprintf("已附带 %d 个附件", len(snap.Composer.Attachments)), p.Blue, p.BlueSoft)
				for idx, att := range snap.Composer.Attachments {
					if idx >= 4 {
						mobBadge(fmt.Sprintf("+%d", len(snap.Composer.Attachments)-idx), p.Muted, p.WellBg)
						break
					}
					mobBadge(mobNonEmpty(att.Attachment.Name, "附件"), p.Ink, p.WellBg)
				}
			})
		}
	})

	ui.Box().Key("mob-exp-editor-box").
		Style(
			style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(12),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		).
		Children(func() {
			ui.TextAreaBase(compSig).
				Lines(7, 13).
				Placeholder("在此编写较长的提示词、代码片段或粘贴图片…").
				OnChange(func() {
					next := compSig.Peek()
					m.composerInput = next
					if next != m.lastSyncedStoreInput {
						m.lastSyncedStoreInput = next
						if m.store != nil {
							m.store.Update(func(st *state.State) {
								st.Composer.Input = next
							})
						}
					}
				}).
				OnPaste(func(pastedText string) bool {
					if strings.TrimSpace(pastedText) == "" {
						curSnap, _ := m.peekSnapshot()
						return m.tryPasteClipboardImage(&curSnap)
					}
					return false
				}).
				Key("mob-exp-textarea").
				Style(
					style.Width(style.Percent(100)),
					style.FontSize(14.5),
					style.LineHeight(1.45),
					style.TextColor(func() style.Color { return m.currentPalette().Ink }),
					style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
				).
				FocusRing(false).
				Label("长消息输入框")
		})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ComposerSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		curText := compSig.Get()
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()
		readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
		hasContent := strings.TrimSpace(curText) != "" || len(snap.Composer.Attachments) > 0
		canSend := !readOnly && hasContent

		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			clearBtn := ui.Row().Key("mob-exp-clear").
				Style(
					style.Height(44), style.Padding(0, 14), style.Radius(11),
					style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
					style.Justify(style.Center), style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				).
				Label("清空")
			clearBtn.Children(func() {
				ui.Text("清空").Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(p.Muted), style.SingleLine(true))
			})
			clearBtn.OnClick(func() {
				m.setComposerText("")
				if compSig != m.composerInputSig {
					compSig.Set("")
				}
				m.lastSyncedStoreInput = ""
				if m.store != nil {
					m.store.Update(func(st *state.State) { st.Composer.Input = "" })
				}
				m.triggerHaptic()
				m.notifySheet()
			})

			stashLabel := "草稿箱"
			if hasContent {
				stashLabel = "暂存草稿"
			}
			stashBtn := ui.Row().Key("mob-exp-stash").
				Style(
					style.Height(44), style.Padding(0, 14), style.Radius(11),
					style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
					style.Justify(style.Center), style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				).
				Label(stashLabel)
			stashBtn.Children(func() {
				ui.Text(stashLabel).Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true))
			})
			stashBtn.OnClick(func() {
				txt := compSig.Peek()
				m.composerInput = txt
				curSnap, _ := m.peekSnapshot()
				hadContent := strings.TrimSpace(txt) != "" || len(curSnap.Composer.Attachments) > 0
				m.toggleMobileDraftStash(&curSnap)
				// P1-16: Only close editor when we actually stashed non-empty content;
				// empty composer opens "draft-shelf" which must stay open.
				if hadContent {
					m.activeSessionSheet = ""
					m.notifySheet()
				}
			})

			sendBg := p.SubmitDisabled
			sendFg := p.Subtle
			if canSend {
				sendBg = style.Hex("#2563EB")
				sendFg = style.Hex("#FFFFFF")
			}
			sendBtn := ui.Row().Key("mob-exp-send").
				Style(
					style.Grow(1), style.Height(44), style.Radius(11),
					style.Background(sendBg),
					style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
					style.Cursor(style.CursorPointer),
				).
				Label("发送消息")
			sendBtn.Children(func() {
				mobSVGIcon("send", 14, sendFg)
				ui.Text("发送消息").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(sendFg), style.SingleLine(true))
			})
			sendBtn.OnClick(func() {
				curSnap, _ := m.peekSnapshot()
				if !curSnap.HasSession || mobSessionIsReadOnlyOrArchived(curSnap.Session) {
					m.pushToast("当前会话不可发送消息", state.ToastWarning)
					return
				}
				txt := compSig.Peek()
				if strings.TrimSpace(txt) == "" && len(curSnap.Composer.Attachments) == 0 {
					return
				}
				m.composerInput = txt
				m.activeSessionSheet = ""
				m.notifySheet()
				m.sendComposerMessage(&curSnap)
			})
		})
	})
}

// --- Session Sheet 3: 运行状态 (P1-16 + P2-8) ---

func (m *MobileApp) renderStatusSheetBody(p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(p, "info", "运行状态")

	usageText, usageCol := mobFormatContextUsage(p, snap.Usage)
	modelLabel := state.FormatModelTriggerLabel(
		snap.Composer.ModelGroups,
		snap.Composer.SelectedProvider,
		snap.Composer.SelectedModel,
		snap.Composer.SelectedEffort,
	)

	var sessApprovals []api.Approval
	for _, ap := range snap.Approvals {
		if ap.State == "pending" && ap.AgentID == snap.Session.AgentID && ap.SessionID == snap.Session.ID {
			sessApprovals = append(sessApprovals, ap)
		}
	}

	kvRow := func(label, value string, valCol style.Color) {
		ui.Row().Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Muted), style.Width(88), style.NoShrink(true), style.SingleLine(true))
			ui.Text(value).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(valCol), style.Grow(1), style.MinWidth(0))
		})
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-status-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10), style.Padding(0, 0, 4, 0)).Children(func() {
			if len(sessApprovals) > 0 {
				mobSectionTitle(p, "当前会话待审批", fmt.Sprintf("%d 项", len(sessApprovals)))
				for _, ap := range sessApprovals {
					ap := ap
					ui.Column().Key("mob-status-ap-"+ap.ID).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(7), style.Radius(12), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.45))).Children(func() {
						ui.Text(mobNonEmpty(ap.Title, "权限审批请求")).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink))
						if ap.Detail != "" {
							ui.Text(mobFirstLine(ap.Detail, 120)).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted))
						}
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							rejBtn := ui.Row().Key("mob-status-ap-rej-"+ap.ID).
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("拒绝审批")
							rejBtn.Children(func() {
								ui.Text("拒绝").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
							})
							rejBtn.OnClick(func() {
								m.resolveApproval(snap, ap, false)
							})

							okBtn := ui.Row().Key("mob-status-ap-ok-"+ap.ID).
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("批准审批")
							okBtn.Children(func() {
								ui.Text("批准").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
							})
							okBtn.OnClick(func() {
								m.resolveApproval(snap, ap, true)
							})
						})
					})
				}
			}

			ui.Column().Style(style.Width(style.Percent(100)), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).Children(func() {
				kvRow("会话标题", mobileDisplaySessionTitle(snap.Session), p.Ink)
				kvRow("会话 ID", mobNonEmpty(snap.Session.ID, "-"), p.Muted)
				if snap.Session.SourceSessionID != "" {
					kvRow("来源会话", snap.Session.SourceSessionID, p.Muted)
				}
				kvRow("当前状态", mobNonEmpty(snap.Session.Status, "idle"), p.Blue)
				agentInfo := mobAgentLabel(snap.Agent, snap.Session.AgentID)
				if snap.Agent.Kind != "" {
					agentInfo += " (" + snap.Agent.Kind + ")"
				}
				kvRow("智能体", agentInfo, p.Ink)
				if snap.Session.ConnectionID != "" {
					kvRow("运行环境", snap.Session.ConnectionID, p.Muted)
				}
				if snap.ApprovalMode != "" {
					_, apLabel, _, _ := mobApprovalModeMeta(p, snap.ApprovalMode)
					kvRow("会话权限", mobNonEmpty(apLabel, snap.ApprovalMode), p.Ink)
				}
				if snap.Session.ControlState != "" || snap.Session.HistoryState != "" {
					kvRow("控制/历史", mobNonEmpty(snap.Session.ControlState, "live")+" / "+mobNonEmpty(snap.Session.HistoryState, "active"), p.Muted)
				}
				if snap.Session.WorktreeBranch != "" {
					kvRow("Worktree", snap.Session.WorktreeBranch, p.Orange)
				}
				if snap.Session.Archived {
					kvRow("归档状态", "已归档（只读）", p.Amber)
				}
				kvRow("模型与推理", modelLabel, p.Ink)
				kvRow("上下文用量", usageText, usageCol)
				if snap.Usage.Speed != nil && *snap.Usage.Speed > 0 {
					kvRow("生成速率", fmt.Sprintf("%.1f tok/s", *snap.Usage.Speed), p.Emerald)
				}
				if ws := strings.TrimSpace(snap.Session.Workspace); ws != "" {
					kvRow("工作区路径", ws, p.Muted)
				}
				kvRow("排队命令", fmt.Sprintf("%d 条", len(snap.Commands)), p.Ink)
				kvRow("待审批项", fmt.Sprintf("%d 项", len(sessApprovals)), p.Orange)
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				swModel := ui.Row().Key("mob-status-model-btn").
					Style(
						style.Grow(1), style.Height(44), style.Radius(11),
						style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("切换模型")
				swModel.Children(func() {
					mobSVGIcon("sparkles", 14, p.Orange)
					ui.Text("切换模型与权限").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				swModel.OnClick(func() {
					// P1-16: Always go through openMobileModelAndApprovalSheet so approval mode refreshes.
					m.activeSessionSheet = ""
					m.openMobileModelAndApprovalSheet(snap)
				})

				copyBtn := ui.Row().Key("mob-status-copy-id").
					Style(
						style.Grow(1), style.Height(44), style.Radius(11),
						style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("复制会话 ID")
				copyBtn.Children(func() {
					mobSVGIcon("copy", 14, p.Muted)
					ui.Text("复制会话 ID").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				copyBtn.OnClick(func() {
					m.copyActiveSessionID(snap)
				})
			})
		})
	})
}

// --- Session Sheet 4: Swarm 团队 (P1-6 + P1-8 + P2-6) ---

func (m *MobileApp) renderSwarmSheetBody(p theme.Palette, snap *mobileSnap) {
	ext := m.menusExt()
	title := "Swarm 团队"
	if state.CanonicalAgentKind(snap.Agent.Kind) == "hermes" {
		title = "子代理"
	}

	m.mu.RLock()
	sameSess := m.swarmSessionKey == snap.ActiveSessionKey
	loading := m.swarmLoading
	var detail *api.SessionSwarmDetail
	var tasks []api.Task
	var detailErr, tasksErr string
	if sameSess {
		detail = m.swarmDetail
		tasks = append([]api.Task(nil), m.swarmTasks...)
		detailErr = ext.swarmDetailErr
		tasksErr = ext.swarmTasksErr
		if detailErr == "" && tasksErr == "" && m.swarmErr != "" {
			detailErr = m.swarmErr
		}
	}
	subTab := ext.swarmSubTab
	if subTab == "" {
		subTab = "members"
	}
	selectedMember := ext.swarmSelectedMember
	m.mu.RUnlock()

	m.renderDetailSheetHeaderWithRefresh(p, "orbit", title, loading, func() {
		m.loadMobileSwarmAsync(snap)
	})

	// Sub-tab switcher: Members | Board
	boardCount := 0
	if detail != nil {
		boardCount = len(detail.Board)
	}
	ui.Row().Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(4), style.Radius(10), style.Background(p.WellBg)).Children(func() {
		for _, tab := range []struct{ id, lbl string }{
			{"members", "成员与任务"},
			{"board", fmt.Sprintf("留言板 (%d)", boardCount)},
		} {
			tab := tab
			active := subTab == tab.id
			bg := style.Transparent
			fg := p.Muted
			if active {
				bg = p.CardBg
				fg = p.Ink
			}
			b := ui.Row().Key("mob-swarm-tab-"+tab.id).
				Style(style.Grow(1), style.Height(36), style.Radius(8), style.Background(bg), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
				Label(tab.lbl)
			b.Children(func() {
				ui.Text(tab.lbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
			})
			b.OnClick(func() {
				m.triggerHaptic()
				m.mu.Lock()
				ext.swarmSubTab = tab.id
				m.mu.Unlock()
				m.notifySheet()
			})
		}
	})

	if loading && detail == nil && len(tasks) == 0 {
		ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
			theme.LiveSpinner(p, 15)
			ui.Text("正在读取 Swarm 团队与子代理状态…").Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 122)
	ui.ScrollView().Key("mob-swarm-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(9)).Children(func() {
			if detailErr != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text("Swarm 状态错误："+detailErr).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if tasksErr != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text("任务列表错误："+tasksErr).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}

			if subTab == "board" {
				if detail == nil || len(detail.Board) == 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(22, 12), style.Align(style.Center), style.Gap(6), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						mobSVGIcon("orbit", 20, p.Subtle)
						ui.Text("当前 Swarm 留言板暂无消息").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
					})
					return
				}
				for idx, item := range detail.Board {
					item := item
					key := fmt.Sprintf("mob-sw-bd-%d-%s", idx, item.ID)
					ui.Column().Key(key).Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(5), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(item.Author, "agent")).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
							if item.Kind != "" {
								mobBadge(item.Kind, p.Muted, p.WellBg)
							}
							ui.Box().Style(style.Grow(1))
							if ts := mobFormatShortTime(item.CreatedAt); ts != "" {
								ui.Text(ts).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
							}
						})
						if len(item.Targets) > 0 {
							ui.Text("→ "+strings.Join(item.Targets, ", ")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Blue))
						}
						if item.Text != "" {
							ui.Text(item.Text).Style(style.FontSize(12.5), style.TextColor(p.Ink))
						}
					})
				}
				return
			}

			if detail != nil && (detail.Active || len(detail.Members) > 0) {
				mobSectionTitle(p, "Swarm 成员", fmt.Sprintf("%d 人", len(detail.Members)))
				for idx, ag := range detail.Members {
					ag := ag
					// P2-6: Guaranteed unique key even when workers share names.
					memID := fmt.Sprintf("%d-%s", idx, mobNonEmpty(ag.ConversationID, ag.Name))
					expanded := selectedMember == memID
					dot := p.Subtle
					if ag.State == "working" || ag.State == "running" {
						dot = p.Emerald
					} else if ag.State == "waiting" {
						dot = p.Amber
					} else if ag.State == "killed" || ag.State == "stopped" {
						dot = p.Red
					}
					card := ui.Column().Key("mob-sw-ag-"+memID).
						Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(6), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Label("查看成员 " + mobNonEmpty(ag.Name, ag.Role, "Worker"))
					card.Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							theme.StatusDot(dot, 8)
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(mobNonEmpty(ag.Name, ag.Role, "Worker")).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								if sub := mobNonEmpty(ag.Role, ag.Model, ag.LastMessage); sub != "" {
									ui.Text(mobFirstLine(sub, 64)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							mobBadge(mobNonEmpty(ag.State, "idle"), p.Ink, p.WellBg)
						})
						if expanded {
							if ag.Model != "" || ag.WorkspaceMode != "" {
								ui.Text(strings.TrimSpace(ag.Model+" · "+ag.WorkspaceMode)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle))
							}
							if ag.Brief != "" {
								ui.Text("任务："+ag.Brief).Style(style.FontSize(12), style.TextColor(p.Ink))
							}
							if ag.LastMessage != "" {
								ui.Text("最新回复："+mobFirstLine(ag.LastMessage, 140)).Style(style.FontSize(11.5), style.TextColor(p.Muted))
							}
							if ag.ConversationID != "" && ag.ConversationID != snap.Session.ID {
								jumpBtn := ui.Row().Key("mob-sw-jump-"+memID).
									Style(style.Height(36), style.Padding(0, 12), style.Radius(9), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.4)), style.Align(style.Center), style.Justify(style.Center), style.Gap(5), style.Cursor(style.CursorPointer)).
									Label("切换到成员会话")
								jumpBtn.Children(func() {
									mobSVGIcon("chevron-right", 13, p.Orange)
									ui.Text("打开成员会话").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
								})
								jumpBtn.OnClick(func() {
									targetAgent := mobNonEmpty(ag.AgentID, snap.Session.AgentID)
									m.closeActiveSessionSheet()
									m.scheduleSelectSession(targetAgent, ag.ConversationID)
								})
							}
						}
					})
					card.OnClick(func() {
						m.triggerHaptic()
						m.mu.Lock()
						if ext.swarmSelectedMember == memID {
							ext.swarmSelectedMember = ""
						} else {
							ext.swarmSelectedMember = memID
						}
						m.mu.Unlock()
						m.notifySheet()
					})
				}
			}

			if len(tasks) > 0 {
				mobSectionTitle(p, "子代理与后台任务", fmt.Sprintf("%d 项", len(tasks)))
				for idx, tk := range tasks {
					tk := tk
					ui.Column().Key(fmt.Sprintf("mob-sw-tk-%d-%s", idx, tk.ID)).Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(4), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(tk.Title, tk.Kind, tk.ID)).Style(style.FontSize(13), style.FontWeight(620), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							mobBadge(mobNonEmpty(tk.Status, "running"), p.Blue, p.BlueSoft)
						})
						if d := strings.TrimSpace(tk.Command); d != "" {
							ui.Text(mobFirstLine(d, 90)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
						}
					})
				}
			}

			if (detail == nil || (!detail.Active && len(detail.Members) == 0)) && len(tasks) == 0 && detailErr == "" && tasksErr == "" {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(22, 12), style.Align(style.Center), style.Gap(6), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
					mobSVGIcon("orbit", 22, p.Subtle)
					ui.Text("当前会话暂无运行中的 Swarm 或子代理").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
				})
			}
		})
	})
}

// --- Session Sheet 5: 定时任务 (P1-6 + P1-8: Create / Toggle / RunNow / Delete / Refresh) ---

func (m *MobileApp) renderSchedulesSheetBodyStable() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := m.schedLoading
		newOpen := ext.schedNewOpen
		m.mu.RUnlock()

		m.renderDetailSheetHeaderWithRefresh(p, "clock", "定时任务", loading, func() {
			m.loadMobileSchedulesAsync(&snap)
		})

		readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
		if !readOnly {
			togLabel := "+ 新建定时任务"
			if newOpen {
				togLabel = "收起新建表单"
			}
			togBtn := ui.Row().Key("mob-sched-new-toggle").
				Style(style.Width(style.Percent(100)), style.Height(40), style.Radius(10), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.4)), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
				Label(togLabel)
			togBtn.Children(func() {
				ui.Text(togLabel).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
			})
			togBtn.OnClick(func() {
				m.triggerHaptic()
				m.mu.Lock()
				ext.schedNewOpen = !ext.schedNewOpen
				m.mu.Unlock()
				m.notifySheet()
			})
		}
	})

	// Stable Create Schedule form kept outside inner list Dynamic so TextInputBase never loses focus.
	showNewForm := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		m.uiRev.Track()
		m.mu.RLock()
		open := ext.schedNewOpen
		m.mu.RUnlock()
		return open
	})
	ui.Show(showNewForm, func() {
		ui.Column().Key("mob-sched-new-form").Style(
			style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(7), style.Radius(12),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		).Children(func() {
			ui.Row().Style(
				style.Width(style.Percent(100)), style.Height(40), style.Padding(0, 10), style.Radius(9),
				style.Background(func() style.Color { return m.currentPalette().CardBg }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return m.currentPalette().Border }),
				style.Align(style.Center),
			).Children(func() {
				ui.TextInputBase(ext.schedNameSig).
					Placeholder("任务名称（如：每日早报巡检）").
					Key("mob-sched-name-in").
					Style(style.Width(style.Percent(100)), style.FontSize(13), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
					FocusRing(false).
					Label("定时任务名称")
			})
			ui.Row().Style(
				style.Width(style.Percent(100)), style.Height(40), style.Padding(0, 10), style.Radius(9),
				style.Background(func() style.Color { return m.currentPalette().CardBg }),
				style.BorderWidth(1),
				style.BorderColor(func() style.Color { return m.currentPalette().Border }),
				style.Align(style.Center),
			).Children(func() {
				ui.TextInputBase(ext.schedPromptSig).
					Placeholder("触发时发送的 Prompt 指令（必填）…").
					Key("mob-sched-prompt-in").
					Style(style.Width(style.Percent(100)), style.FontSize(13), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
					FocusRing(false).
					Label("定时任务指令")
			})
			ui.Dynamic(func() {
				m.sheetRev.Track()
				p := m.currentPalette()
				m.mu.RLock()
				curKind := ext.schedKind
				m.mu.RUnlock()
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
					for _, kd := range []struct{ id, lbl, defExpr string }{
						{"daily", "每天", "09:00"},
						{"interval", "间隔(分)", "60"},
						{"cron", "Cron", "0 9 * * *"},
					} {
						kd := kd
						sel := curKind == kd.id
						bg, bd, fg := p.WellBg, p.Border, p.Muted
						if sel {
							bg, bd, fg = p.OrangeSoft, p.Orange, p.Orange
						}
						ch := ui.Row().Key("mob-sched-kind-"+kd.id).
							Style(style.Grow(1), style.Height(32), style.Radius(8), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("周期类型 " + kd.lbl)
						ch.Children(func() {
							ui.Text(kd.lbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
						})
						ch.OnClick(func() {
							m.triggerHaptic()
							m.mu.Lock()
							ext.schedKind = kd.id
							m.mu.Unlock()
							ext.schedCronSig.Set(kd.defExpr)
							m.notifySheet()
						})
					}
				})
			})
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Row().Style(
					style.Grow(1), style.MinWidth(0), style.Height(40), style.Padding(0, 10), style.Radius(9),
					style.Background(func() style.Color { return m.currentPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return m.currentPalette().Border }),
					style.Align(style.Center),
				).Children(func() {
					ui.TextInputBase(ext.schedCronSig).
						Placeholder("09:00 / 分钟数 / Cron 表达式").
						Key("mob-sched-expr-in").
						Style(style.Width(style.Percent(100)), style.Font("monospace"), style.FontSize(12.5), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
						FocusRing(false).
						Label("定时表达式")
				})
				ui.Dynamic(func() {
					m.sheetRev.Track()
					p := m.currentPalette()
					m.mu.RLock()
					creating := ext.schedCreating
					m.mu.RUnlock()
					subBtn := ui.Row().Key("mob-sched-create-submit").
						Style(style.Height(40), style.Padding(0, 14), style.Radius(9), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label("创建定时任务")
					subBtn.Children(func() {
						ui.Text(mobTernary(creating, "创建中…", "创建")).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
					})
					subBtn.OnClick(func() {
						if creating {
							return
						}
						curSnap, _ := m.peekSnapshot()
						m.createMobileScheduleAsync(&curSnap)
					})
				})
			})
		})
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		m.mu.RLock()
		sameSess := m.schedSessionKey == snap.ActiveSessionKey
		loading := m.schedLoading
		var scheds []api.SessionSchedule
		var errMsg string
		if sameSess {
			scheds = append([]api.SessionSchedule(nil), m.sessionSchedules...)
			errMsg = m.schedErr
		}
		busyID := ext.schedBusyID
		delConfirmID := ext.schedConfirmDelID
		newOpen := ext.schedNewOpen
		m.mu.RUnlock()

		if loading && len(scheds) == 0 {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				theme.LiveSpinner(p, 15)
				ui.Text("正在读取定时任务…").Style(style.FontSize(13), style.TextColor(p.Muted))
			})
			return
		}

		reserved := float32(126)
		if newOpen {
			reserved = 300
		}
		scrollMaxH := mobSheetScrollMaxHeight(&snap, reserved)
		ui.ScrollView().Key("mob-sched-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				if errMsg != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}
				if len(scheds) == 0 && errMsg == "" {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(22, 12), style.Align(style.Center), style.Gap(6), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						mobSVGIcon("clock", 22, p.Subtle)
						ui.Text("当前会话尚未配置定时任务").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
					})
					return
				}
				for _, sc := range scheds {
					sc := sc
					isBusy := busyID == sc.ID
					confirmDel := delConfirmID == sc.ID
					ui.Column().Key("mob-sc-"+sc.ID).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(7), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(sc.DisplayName(), sc.Prompt, sc.ID)).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if sc.Enabled {
								mobBadge("已启用", p.Emerald, p.EmeraldSoft)
							} else {
								mobBadge("已暂停", p.Muted, p.WellBg)
							}
						})
						if sc.Prompt != "" && sc.DisplayName() != "" {
							ui.Text(mobFirstLine(sc.Prompt, 80)).Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
						}
						metaParts := []string{}
						if expr := mobNonEmpty(sc.EffectiveCron(), sc.DailyTime, sc.ScheduleKind); expr != "" {
							metaParts = append(metaParts, expr)
						}
						if sc.NextRunAt != "" {
							metaParts = append(metaParts, "下次 "+mobFormatShortTime(sc.NextRunAt))
						}
						if sc.LastRunAt != "" {
							metaParts = append(metaParts, "上次 "+mobFormatShortTime(sc.LastRunAt))
						}
						if len(metaParts) > 0 {
							ui.Text(strings.Join(metaParts, " · ")).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
						}
						if sc.LastError != "" {
							ui.Text("上次错误："+mobFirstLine(sc.LastError, 90)).Style(style.FontSize(11.5), style.TextColor(p.Red))
						}

						if confirmDel {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Text("确认删除该定时任务？").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.Grow(1))
								cBtn := ui.Row().Key("mob-sc-del-no-"+sc.ID).
									Style(style.Height(36), style.Padding(0, 10), style.Radius(8), style.Background(p.WellBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("取消删除")
								cBtn.Children(func() { ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink)) })
								cBtn.OnClick(func() {
									m.mu.Lock()
									ext.schedConfirmDelID = ""
									m.mu.Unlock()
									m.notifySheet()
								})
								yBtn := ui.Row().Key("mob-sc-del-yes-"+sc.ID).
									Style(style.Height(36), style.Padding(0, 12), style.Radius(8), style.Background(p.Red), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("确认删除")
								yBtn.Children(func() { ui.Text("删除").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
								yBtn.OnClick(func() {
									m.deleteMobileScheduleAsync(&snap, sc.ID)
								})
							})
						} else {
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
								togLbl := mobTernary(sc.Enabled, "暂停", "启用")
								togBtn := ui.Row().Key("mob-sc-tog-"+sc.ID).
									Style(style.Height(36), style.Padding(0, 12), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label(togLbl + "定时任务")
								togBtn.Children(func() {
									ui.Text(togLbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								})
								togBtn.OnClick(func() {
									if !isBusy {
										m.toggleMobileScheduleEnabledAsync(&snap, sc.ID, !sc.Enabled)
									}
								})

								runBtn := ui.Row().Key("mob-sc-run-"+sc.ID).
									Style(style.Height(36), style.Padding(0, 12), style.Gap(5), style.Radius(8), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.35)), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
									Label("立即执行")
								runBtn.Children(func() {
									if isBusy {
										theme.LiveSpinner(p, 12)
										ui.Text("执行中…").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
									} else {
										mobSVGIcon("send", 12, p.Orange)
										ui.Text("立即执行").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
									}
								})
								runBtn.OnClick(func() {
									if !isBusy {
										m.runMobileScheduleNow(&snap, sc.ID)
									}
								})

								delBtn := ui.Row().Key("mob-sc-del-"+sc.ID).
									Style(style.Height(36), style.Padding(0, 10), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.3)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("删除定时任务")
								delBtn.Children(func() {
									ui.Text("删除").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
								})
								delBtn.OnClick(func() {
									if !isBusy {
										m.triggerHaptic()
										m.mu.Lock()
										ext.schedConfirmDelID = sc.ID
										m.mu.Unlock()
										m.notifySheet()
									}
								})
							})
						}
					})
				}
			})
		})
	})
}

// --- Session Sheet 6: 任务与子代理 (P1-6 + P1-8) ---

func (m *MobileApp) renderTasksSheetBody(p theme.Palette, snap *mobileSnap) {
	ext := m.menusExt()

	m.mu.RLock()
	sameSess := m.swarmSessionKey == snap.ActiveSessionKey
	loading := m.swarmLoading
	var tasks []api.Task
	var errMsg string
	if sameSess {
		tasks = append([]api.Task(nil), m.swarmTasks...)
		errMsg = mobNonEmpty(ext.swarmTasksErr, m.swarmErr)
	}
	expandedID := ext.taskExpandedID
	busyID := ext.taskBusyID
	m.mu.RUnlock()

	m.renderDetailSheetHeaderWithRefresh(p, "tasks", "任务与子代理", loading, func() {
		m.loadMobileSwarmAsync(snap)
	})

	queued := snap.QueuedCommands
	if len(queued) == 0 {
		for _, c := range snap.Commands {
			if c.State == "queued" || c.Action == "enqueue" {
				queued = append(queued, c)
			}
		}
	}

	if loading && len(tasks) == 0 && len(queued) == 0 {
		ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
			theme.LiveSpinner(p, 15)
			ui.Text("正在加载任务与子代理记录…").Style(style.FontSize(13), style.TextColor(p.Muted))
		})
		return
	}

	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-tasks-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
			if errMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}

			if len(queued) > 0 {
				mobSectionTitle(p, "排队命令", fmt.Sprintf("%d 条", len(queued)))
				for _, cmd := range queued {
					cmd := cmd
					isBusy := busyID == cmd.ID
					ui.Column().Key("mob-tk-cmd-"+cmd.ID).Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(7), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(mobFirstLine(cmd.Text, 72), cmd.Action)).Style(style.FontSize(13), style.FontWeight(580), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							mobBadge(mobNonEmpty(cmd.State, "queued"), p.Amber, p.AmberSoft)
						})
						ui.Row().Style(style.Gap(6)).Children(func() {
							sendNowBtn := ui.Row().Key("mob-tk-cmd-send-"+cmd.ID).
								Style(style.Height(34), style.Padding(0, 10), style.Radius(8), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.35)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("立即发送排队命令")
							sendNowBtn.Children(func() {
								ui.Text(mobTernary(isBusy, "处理中…", "立即发送")).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
							})
							sendNowBtn.OnClick(func() {
								if !isBusy {
									m.queuedCommandActionAsync(snap, cmd, "send")
								}
							})

							cancelBtn := ui.Row().Key("mob-tk-cmd-cancel-"+cmd.ID).
								Style(style.Height(34), style.Padding(0, 10), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.3)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("取消排队命令")
							cancelBtn.Children(func() {
								ui.Text("取消").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
							})
							cancelBtn.OnClick(func() {
								if !isBusy {
									m.queuedCommandActionAsync(snap, cmd, "cancel")
								}
							})
						})
					})
				}
			}

			if len(tasks) > 0 {
				mobSectionTitle(p, "运行任务与子代理", fmt.Sprintf("%d 项", len(tasks)))
				for idx, tk := range tasks {
					tk := tk
					badgeCol, badgeBg := p.Blue, p.BlueSoft
					switch tk.Status {
					case "completed":
						badgeCol, badgeBg = p.Emerald, p.EmeraldSoft
					case "failed":
						badgeCol, badgeBg = p.Red, p.RedSoft
					case "cancelled":
						badgeCol, badgeBg = p.Muted, p.WellBg
					case "waiting_approval":
						badgeCol, badgeBg = p.Amber, p.AmberSoft
					}
					expanded := expandedID == tk.ID
					card := ui.Column().Key(fmt.Sprintf("mob-tk-item-%d-%s", idx, tk.ID)).
						Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(5), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Label("查看任务详情 " + mobNonEmpty(tk.Title, tk.Kind, tk.ID))
					card.Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(mobNonEmpty(tk.Title, tk.Kind, tk.ID)).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							mobBadge(mobNonEmpty(tk.Status, "running"), badgeCol, badgeBg)
						})
						if tk.Command != "" {
							cmdTxt := mobFirstLine(tk.Command, 96)
							if expanded {
								cmdTxt = tk.Command
							}
							ui.Text(cmdTxt).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
						}
						if expanded && len(tk.Logs) > 0 {
							ui.Column().Style(style.Width(style.Percent(100)), style.Padding(8), style.Gap(3), style.Radius(8), style.Background(p.WellBg)).Children(func() {
								start := 0
								if len(tk.Logs) > 8 {
									start = len(tk.Logs) - 8
								}
								for lIdx, lg := range tk.Logs[start:] {
									col := p.Ink
									if strings.EqualFold(lg.Level, "error") {
										col = p.Red
									}
									ui.Text(lg.Text).Key(fmt.Sprintf("mob-tk-log-%s-%d", tk.ID, lIdx)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(col))
								}
							})
						}
					})
					card.OnClick(func() {
						m.triggerHaptic()
						m.mu.Lock()
						if ext.taskExpandedID == tk.ID {
							ext.taskExpandedID = ""
						} else {
							ext.taskExpandedID = tk.ID
						}
						m.mu.Unlock()
						m.notifySheet()
					})
				}
			}

			if snap.HasSession && (snap.Session.Status == "running" || snap.Session.Status == "waiting_approval") && !mobSessionIsReadOnlyOrArchived(snap.Session) && mobAgentSupportsStop(snap.Agent) {
				stopBtn := ui.Row().Key("mob-tasks-stop-btn").
					Style(style.Width(style.Percent(100)), style.Height(42), style.Radius(11), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red), style.Justify(style.Center), style.Align(style.Center), style.Gap(6), style.Cursor(style.CursorPointer)).
					Label("终止当前运行任务")
				stopBtn.Children(func() {
					mobSVGIcon("stop", 14, p.Red)
					ui.Text("终止全部任务").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Red), style.SingleLine(true))
				})
				stopBtn.OnClick(func() {
					m.activeSessionSheet = "confirm-stop-all"
					m.notifySheet()
				})
			}

			if len(tasks) == 0 && len(queued) == 0 && errMsg == "" {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(22, 12), style.Align(style.Center), style.Gap(6), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
					mobSVGIcon("tasks", 22, p.Subtle)
					ui.Text("当前会话暂无任务记录").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
				})
			}
		})
	})
}

// --- Session Sheet 7: 目标管理 (P1-7: Read Existing Goal + Per-Session Isolation + Engine Gate + Pause/Resume) ---

func (m *MobileApp) renderGoalSheetBody() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := ext.goalLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "target", "目标管理", loading, func() {
			m.loadMobileGoalAsync(&snap)
		})
	})

	goalSig := m.goalDraftSig
	if goalSig == nil {
		goalSig = ui.NewSignal("").OwnedWrite()
	}

	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
		ui.Dynamic(func() {
			m.sheetRev.Track()
			m.uiRev.Track()
			if m.store != nil {
				_ = m.store.DarkSig().Get()
				_ = m.store.ActiveSessionSig().Get()
				_ = m.store.TasksSig().Get()
			}
			snap, _ := m.captureSnapshot()
			p := m.currentPalette()

			supported := snap.HasSession && mobGoalSupportedForKind(snap.Agent.Kind)
			readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
			isHermesRunning := state.CanonicalAgentKind(snap.Agent.Kind) == "hermes" && snap.Session.Status != "idle"

			m.mu.RLock()
			sameSess := ext.goalSessionKey == snap.ActiveSessionKey
			loading := ext.goalLoading
			busy := ext.goalBusy
			errMsg := ext.goalErr
			confirmClear := ext.goalConfirmClear
			var goalTask *api.Task
			if sameSess {
				goalTask = ext.goalTask
			}
			m.mu.RUnlock()

			if goalTask == nil && m.store != nil && snap.ActiveSessionKey != "" {
				m.store.Read(func(st *state.State) {
					goalTask = selectMobileSessionGoal(st.Tasks[snap.ActiveSessionKey])
				})
			}

			if loading && goalTask == nil {
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(12), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
					theme.LiveSpinner(p, 14)
					ui.Text("正在读取会话目标状态…").Style(style.FontSize(12.5), style.TextColor(p.Muted))
				})
			}
			if errMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}
			if !supported {
				ui.Box().Key("mob-goal-unsupported").Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber)).Children(func() {
					ui.Text("当前智能体不支持长程目标模式（仅 Codex / Hermes 支持）。").Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Amber))
				})
			} else if isHermesRunning {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber)).Children(func() {
					ui.Text("Hermes 会话正在运行中，修改或清除目标需等待当前轮次进入空闲状态。").Style(style.FontSize(12), style.TextColor(p.Amber))
				})
			}

			if goalTask != nil {
				objective := mobGoalObjective(goalTask)
				statusStr := mobGoalStatusLabel(goalTask)
				isPaused := strings.EqualFold(statusStr, "paused")
				ui.Column().Key("mob-goal-active-card").Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(7), style.Radius(12), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.4))).Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Text("当前长程目标").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(p.Orange), style.Grow(1), style.SingleLine(true))
						mobBadge(statusStr, p.Orange, p.CardBg)
					})
					ui.Text(objective).Style(style.FontSize(13), style.TextColor(p.Ink))
					if supported && !readOnly {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							nextStatus := "paused"
							togLbl := "暂停推进"
							if isPaused {
								nextStatus = "active"
								togLbl = "恢复推进"
							}
							prBtn := ui.Row().Key("mob-goal-pause-resume").
								Style(style.Grow(1), style.Height(38), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label(togLbl)
							prBtn.Children(func() {
								ui.Text(mobTernary(busy, "处理中…", togLbl)).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
							})
							prBtn.OnClick(func() {
								if !busy {
									m.setMobileGoalStatusAsync(&snap, nextStatus)
								}
							})

							editBtn := ui.Row().Key("mob-goal-prefill").
								Style(style.Height(38), style.Padding(0, 12), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("载入编辑")
							editBtn.Children(func() {
								ui.Text("编辑").Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(p.Muted), style.SingleLine(true))
							})
							editBtn.OnClick(func() {
								goalSig.Set(objective)
								m.notifySheet()
							})
						})
					}
				})
			}

			if confirmClear {
				ui.Column().Key("mob-goal-confirm-clear").Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(8), style.Radius(11), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text("确认清除当前会话的长程目标？").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Red))
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
						noBtn := ui.Row().Key("mob-goal-clear-no").
							Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("取消")
						noBtn.Children(func() { ui.Text("取消").Style(style.FontSize(12.5), style.TextColor(p.Ink)) })
						noBtn.OnClick(func() {
							m.mu.Lock()
							ext.goalConfirmClear = false
							m.mu.Unlock()
							m.notifySheet()
						})
						yesBtn := ui.Row().Key("mob-goal-clear-yes").
							Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.Red), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("确认清除目标")
						yesBtn.Children(func() { ui.Text("确认清除").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
						yesBtn.OnClick(func() {
							m.clearMobileGoalAsync(&snap)
						})
					})
				})
			}
		})

		ui.Box().Style(
			style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(12),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		).Children(func() {
			ui.TextAreaBase(goalSig).
				Lines(3, 6).
				Placeholder("输入本会话的长程自动推进目标（Goal Mode）…").
				Key("mob-goal-input").
				Style(
					style.Width(style.Percent(100)),
					style.FontSize(13.5),
					style.LineHeight(1.42),
					style.TextColor(func() style.Color { return m.currentPalette().Ink }),
					style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
				).
				FocusRing(false).
				Label("会话目标内容")
		})

		ui.Dynamic(func() {
			m.sheetRev.Track()
			m.uiRev.Track()
			if m.store != nil {
				_ = m.store.ActiveSessionSig().Get()
			}
			snap, _ := m.captureSnapshot()
			p := m.currentPalette()
			m.mu.RLock()
			busy := ext.goalBusy
			hasGoal := ext.goalSessionKey == snap.ActiveSessionKey && ext.goalTask != nil
			m.mu.RUnlock()

			supported := snap.HasSession && mobGoalSupportedForKind(snap.Agent.Kind)
			readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
			canWrite := supported && !readOnly && !busy

			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				clearBtn := ui.Row().Key("mob-goal-clear").
					Style(
						style.Height(44), style.Padding(0, 14), style.Radius(11),
						style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border),
						style.Justify(style.Center), style.Align(style.Center),
						style.Cursor(style.CursorPointer),
					).
					Label("清除目标")
				clearBtn.Children(func() {
					ui.Text("清除目标").Style(style.FontSize(13), style.FontWeight(620), style.TextColor(mobTernaryColor(canWrite && hasGoal, p.Red, p.Subtle)), style.SingleLine(true))
				})
				if canWrite && hasGoal {
					clearBtn.OnClick(func() {
						m.triggerHaptic()
						m.mu.Lock()
						ext.goalConfirmClear = true
						m.mu.Unlock()
						m.notifySheet()
					})
				}

				saveBg := p.SubmitDisabled
				saveFg := p.Subtle
				if canWrite {
					saveBg = p.Orange
					saveFg = style.Hex("#FFFFFF")
				}
				saveBtn := ui.Row().Key("mob-goal-save").
					Style(
						style.Grow(1), style.Height(44), style.Radius(11),
						style.Background(saveBg),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("保存并启用目标")
				saveBtn.Children(func() {
					if busy {
						theme.LiveSpinner(p, 14)
						ui.Text("保存中…").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(saveFg), style.SingleLine(true))
					} else {
						mobSVGIcon("target", 14, saveFg)
						ui.Text("保存并启用目标").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(saveFg), style.SingleLine(true))
					}
				})
				if canWrite {
					saveBtn.OnClick(func() {
						obj := strings.TrimSpace(goalSig.Peek())
						if obj == "" {
							m.pushToast("请输入目标描述", state.ToastWarning)
							return
						}
						curSnap, _ := m.peekSnapshot()
						m.saveMobileGoalAsync(&curSnap, obj)
					})
				}
			})
		})
	})
}

func mobTernaryColor(cond bool, a, b style.Color) style.Color {
	if cond {
		return a
	}
	return b
}

// --- Session Sheet 8: 工作区 (P1-6 + P1-8: Refresh / Git Diff / Branch Switch / File Search & Tree) ---

func (m *MobileApp) renderWorkbenchSheetBodyStable() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := m.wbLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "folder-open", "工作区", loading, func() {
			m.loadMobileWorkbenchAsync(&snap)
		})

		wbTab := m.wbTab
		if wbTab == "" {
			wbTab = "git"
		}
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Padding(3), style.Radius(10), style.Background(p.WellBg)).Children(func() {
			for _, seg := range []struct{ id, lbl string }{
				{"git", "Git 变更"},
				{"files", "工作区文件"},
			} {
				seg := seg
				active := wbTab == seg.id
				bg, fg := style.Transparent, p.Muted
				if active {
					bg, fg = p.CardBg, p.Ink
				}
				b := ui.Row().Key("mob-wb-seg-"+seg.id).
					Style(style.Grow(1), style.Height(36), style.Radius(8), style.Background(bg), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Label(seg.lbl)
				b.Children(func() {
					ui.Text(seg.lbl).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
				})
				b.OnClick(func() {
					m.wbTab = seg.id
					m.triggerHaptic()
					m.notifySheet()
				})
			}
		})
	})

	// Stable Branch Switcher input (shown only on Git tab when branch switch is open)
	showBranchInput := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		m.uiRev.Track()
		wbTab := m.wbTab
		if wbTab == "" {
			wbTab = "git"
		}
		m.mu.RLock()
		open := ext.wbBranchOpen
		m.mu.RUnlock()
		return wbTab == "git" && open
	})
	ui.Show(showBranchInput, func() {
		ui.Column().Key("mob-wb-branch-panel").Style(
			style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(7), style.Radius(11),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Row().Style(
					style.Grow(1), style.MinWidth(0), style.Height(38), style.Padding(0, 10), style.Radius(9),
					style.Background(func() style.Color { return m.currentPalette().CardBg }),
					style.BorderWidth(1),
					style.BorderColor(func() style.Color { return m.currentPalette().Border }),
					style.Align(style.Center),
				).Children(func() {
					ui.TextInputBase(ext.wbBranchSig).
						Placeholder("输入分支名…").
						Key("mob-wb-branch-in").
						Style(style.Width(style.Percent(100)), style.Font("monospace"), style.FontSize(12.5), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
						FocusRing(false).
						Label("Git 分支名")
				})
				ui.Dynamic(func() {
					m.sheetRev.Track()
					p := m.currentPalette()
					m.mu.RLock()
					busy := ext.wbBranchBusy
					m.mu.RUnlock()
					swBtn := ui.Row().Key("mob-wb-branch-go").
						Style(style.Height(38), style.Padding(0, 12), style.Radius(9), style.Background(p.Orange), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label("切换分支")
					swBtn.Children(func() {
						ui.Text(mobTernary(busy, "切换中…", "切换")).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
					})
					swBtn.OnClick(func() {
						if !busy {
							curSnap, _ := m.peekSnapshot()
							m.switchMobileGitBranchAsync(&curSnap, strings.TrimSpace(ext.wbBranchSig.Peek()), false)
						}
					})
					newBtn := ui.Row().Key("mob-wb-branch-new").
						Style(style.Height(38), style.Padding(0, 10), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label("新建并切换分支")
					newBtn.Children(func() {
						ui.Text("新建").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					})
					newBtn.OnClick(func() {
						if !busy {
							curSnap, _ := m.peekSnapshot()
							m.switchMobileGitBranchAsync(&curSnap, strings.TrimSpace(ext.wbBranchSig.Peek()), true)
						}
					})
				})
			})
		})
	})

	// Stable File Search bar (shown only on Files tab)
	showFileSearch := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		m.uiRev.Track()
		return m.wbTab == "files"
	})
	ui.Show(showFileSearch, func() {
		ui.Row().Style(
			style.Width(style.Percent(100)), style.Height(40), style.Padding(0, 10), style.Gap(8), style.Radius(10),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center),
		).Children(func() {
			mobSVGIcon("search", 14, m.currentPalette().Subtle)
			ui.TextInputBase(ext.wbSearchSig).
				Placeholder("搜索工作区文件名或路径…").
				Key("mob-wb-search-in").
				Style(style.Grow(1), style.MinWidth(0), style.FontSize(13), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
				FocusRing(false).
				Label("搜索工作区文件")
		})
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		searchQ := strings.ToLower(strings.TrimSpace(ext.wbSearchSig.Get()))
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		wbTab := m.wbTab
		if wbTab == "" {
			wbTab = "git"
		}

		m.mu.RLock()
		sameSess := m.wbSessionKey == snap.ActiveSessionKey
		loading := m.wbLoading
		var gitSt *api.GitStatus
		var files []api.FileTreeEntry
		var gitErr, filesErr string
		var diffPath, diffText, diffErr string
		var diffLoading bool
		expandedDirs := make(map[string]bool, len(ext.wbExpandedDirs))
		if sameSess {
			gitSt = m.wbGitStatus
			files = append([]api.FileTreeEntry(nil), m.wbFiles...)
			gitErr = ext.wbGitErr
			filesErr = ext.wbFilesErr
			if gitErr == "" && filesErr == "" && m.wbErr != "" {
				gitErr = m.wbErr
			}
			diffPath = ext.wbDiffPath
			diffText = ext.wbDiffText
			diffErr = ext.wbDiffErr
			diffLoading = ext.wbDiffLoading
			for k, v := range ext.wbExpandedDirs {
				expandedDirs[k] = v
			}
		}
		branchOpen := ext.wbBranchOpen
		m.mu.RUnlock()

		if loading && gitSt == nil && len(files) == 0 {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				theme.LiveSpinner(p, 15)
				ui.Text("正在读取工作区 Git 与文件树…").Style(style.FontSize(13), style.TextColor(p.Muted))
			})
			return
		}

		reserved := float32(138)
		if wbTab == "files" || branchOpen {
			reserved = 188
		}
		scrollMaxH := mobSheetScrollMaxHeight(&snap, reserved)
		ui.ScrollView().Key("mob-wb-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(7)).Children(func() {
				if ws := strings.TrimSpace(snap.Session.Workspace); ws != "" {
					ui.Text(ws).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Subtle))
				}

				if wbTab == "git" {
					if gitErr != "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
							ui.Text("Git 状态获取失败："+gitErr).Style(style.FontSize(12), style.TextColor(p.Red))
						})
					}
					if gitSt != nil {
						ui.Column().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Gap(7), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
								mobSVGIcon("git-branch", 14, p.Orange)
								ui.Text(mobNonEmpty(gitSt.EffectiveBranch(), "HEAD")).Style(style.Font("monospace"), style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
								if gitSt.Insertions > 0 || gitSt.Deletions > 0 {
									ui.Textf("+%d -%d", gitSt.Insertions, gitSt.Deletions).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Emerald), style.SingleLine(true))
								}
								brBtn := ui.Row().Key("mob-wb-branch-toggle").
									Style(style.Height(30), style.Padding(0, 9), style.Radius(7), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("切换分支")
								brBtn.Children(func() {
									ui.Text(mobTernary(branchOpen, "收起", "切换分支")).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
								})
								brBtn.OnClick(func() {
									m.triggerHaptic()
									m.mu.Lock()
									ext.wbBranchOpen = !ext.wbBranchOpen
									m.mu.Unlock()
									m.notifySheet()
								})
							})
							if branchOpen && len(gitSt.Branches) > 0 {
								ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(5)).Children(func() {
									for idx, br := range gitSt.Branches {
										if idx >= 8 {
											break
										}
										br := br
										cur := br == gitSt.EffectiveBranch()
										ch := ui.Row().Key("mob-wb-br-chip-"+br).
											Style(style.Height(28), style.Padding(0, 9), style.Radius(7), style.Background(mobTernaryColor(cur, p.OrangeSoft, p.WellBg)), style.BorderWidth(1), style.BorderColor(mobTernaryColor(cur, p.Orange, p.Border)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
											Label("切换到分支 " + br)
										ch.Children(func() {
											ui.Text(br).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(mobTernaryColor(cur, p.Orange, p.Ink)), style.SingleLine(true))
										})
										ch.OnClick(func() {
											ext.wbBranchSig.Set(br)
											if !cur {
												m.switchMobileGitBranchAsync(&snap, br, false)
											}
										})
									}
								})
							}
						})

						if diffPath != "" {
							ui.Column().Key("mob-wb-diff-viewer").Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(6), style.Radius(11), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).Children(func() {
								ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text("Diff · "+diffPath).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Orange), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									openBtn := ui.Row().Key("mob-wb-diff-open").
										Style(style.Height(28), style.Padding(0, 8), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Cursor(style.CursorPointer)).
										Label("打开文件")
									openBtn.Children(func() { ui.Text("打开").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink)) })
									openBtn.OnClick(func() { m.openMobileFileLink(diffPath, &snap) })
									clsBtn := ui.Row().Key("mob-wb-diff-close").
										Style(style.Height(28), style.Padding(0, 8), style.Radius(7), style.Background(p.CardBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
										Label("关闭 Diff")
									clsBtn.Children(func() { ui.Text("收起").Style(style.FontSize(11), style.TextColor(p.Muted)) })
									clsBtn.OnClick(func() {
										m.mu.Lock()
										ext.wbDiffPath = ""
										ext.wbDiffText = ""
										ext.wbDiffErr = ""
										m.mu.Unlock()
										m.notifySheet()
									})
								})
								if diffLoading {
									ui.Row().Style(style.Padding(8), style.Gap(6), style.Align(style.Center)).Children(func() {
										theme.LiveSpinner(p, 13)
										ui.Text("正在加载 Diff…").Style(style.FontSize(12), style.TextColor(p.Muted))
									})
								} else if diffErr != "" {
									ui.Text(diffErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
								} else {
									renderMobileDiffLines(p, diffText, 80)
								}
							})
						}

						if len(gitSt.Files) == 0 {
							ui.Box().Style(style.Width(style.Percent(100)), style.Padding(18), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Text("工作区干净，暂无未提交变更").Style(style.FontSize(12.5), style.TextColor(p.Muted))
							})
						} else {
							for _, f := range gitSt.Files {
								f := f
								active := diffPath == f.Path
								row := ui.Row().Key("mob-git-f-"+f.Path).
									Style(
										style.Width(style.Percent(100)), style.MinHeight(42), style.Padding(8, 11), style.Gap(8), style.Radius(10),
										style.Background(mobTernaryColor(active, p.OrangeSoft, p.CardActive)),
										style.BorderWidth(1), style.BorderColor(mobTernaryColor(active, p.Orange, p.Border)),
										style.Hover(style.Background(p.CardHover)), style.Align(style.Center), style.Cursor(style.CursorPointer),
									).
									Label("查看变更 Diff " + f.Path)
								row.Children(func() {
									mobBadge(mobNonEmpty(f.Status, "M"), p.Orange, p.OrangeSoft)
									ui.Text(f.Path).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									if f.Insertions > 0 || f.Deletions > 0 {
										ui.Textf("+%d/-%d", f.Insertions, f.Deletions).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.NoShrink(true))
									}
									mobSVGIcon("chevron-right", 13, p.Subtle)
								})
								row.OnClick(func() {
									m.triggerHaptic()
									if active {
										m.mu.Lock()
										ext.wbDiffPath = ""
										ext.wbDiffText = ""
										m.mu.Unlock()
										m.notifySheet()
									} else {
										m.loadMobileGitDiffAsync(&snap, f.Path)
									}
								})
							}
						}
					} else if gitErr == "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(18), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Text("当前会话未绑定 Git 仓库").Style(style.FontSize(12.5), style.TextColor(p.Muted))
						})
					}
				} else {
					if filesErr != "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
							ui.Text("文件树读取失败："+filesErr).Style(style.FontSize(12), style.TextColor(p.Red))
						})
					}
					flat := flattenMobileFileTree(files, expandedDirs, searchQ, 0)
					if len(flat) == 0 && filesErr == "" {
						ui.Box().Style(style.Width(style.Percent(100)), style.Padding(18), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Text(mobTernary(searchQ != "", "没有匹配的工作区文件", "暂无可展示的工作区文件")).Style(style.FontSize(12.5), style.TextColor(p.Muted))
						})
					} else {
						for _, item := range flat {
							item := item
							e := item.entry
							ic, icCol := "file", p.Muted
							if e.IsDir {
								ic, icCol = "folder", p.Orange
							} else {
								switch mobClassifyFileKind(e.Path) {
								case mobFileKindVideo:
									ic, icCol = "video", p.Orange
								case mobFileKindImage:
									ic, icCol = "image", p.Blue
								case mobFileKindAudio:
									ic, icCol = "music", p.Orange
								}
							}
							indent := float32(item.depth) * 14
							rowBtn := ui.ButtonBase().Key("mob-file-"+e.Path).
								Style(
									style.Width(style.Percent(100)), style.MinHeight(42), style.Padding(8, 11, 8, 11+indent), style.Gap(8), style.Radius(10),
									style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border),
									style.Hover(style.Background(p.CardHover)), style.Pressed(style.Background(p.CardHover)),
									style.Align(style.Center), style.Cursor(style.CursorPointer),
								).
								Label(mobTernary(e.IsDir, "展开目录 ", "打开文件 ") + mobNonEmpty(e.Name, e.Path))
							rowBtn.Children(func() {
								mobSVGIcon(ic, 14, icCol)
								ui.Text(mobNonEmpty(e.Name, e.Path)).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if e.IsDir {
									dirArrow := mobTernary(expandedDirs[e.Path], "chevron-down", "chevron-right")
									mobSVGIcon(dirArrow, 13, p.Subtle)
								} else {
									mobSVGIcon("chevron-right", 13, p.Subtle)
								}
							})
							rowBtn.OnClick(func() {
								m.triggerHaptic()
								if e.IsDir {
									m.mu.Lock()
									if ext.wbExpandedDirs == nil {
										ext.wbExpandedDirs = make(map[string]bool)
									}
									ext.wbExpandedDirs[e.Path] = !ext.wbExpandedDirs[e.Path]
									m.mu.Unlock()
									m.notifySheet()
								} else {
									m.openMobileFileLink(e.Path, &snap)
								}
							})
						}
					}
				}
			})
		})
	})
}

type mobFlatFileEntry struct {
	entry api.FileTreeEntry
	depth int
}

func flattenMobileFileTree(entries []api.FileTreeEntry, expanded map[string]bool, searchQ string, depth int) []mobFlatFileEntry {
	var out []mobFlatFileEntry
	for _, e := range entries {
		if searchQ != "" {
			matchSelf := strings.Contains(strings.ToLower(e.Name+" "+e.Path), searchQ)
			var childMatches []mobFlatFileEntry
			if e.Children != nil && len(*e.Children) > 0 {
				childMatches = flattenMobileFileTree(*e.Children, expanded, searchQ, depth+1)
			}
			if matchSelf || len(childMatches) > 0 {
				out = append(out, mobFlatFileEntry{entry: e, depth: depth})
				out = append(out, childMatches...)
			}
			continue
		}
		out = append(out, mobFlatFileEntry{entry: e, depth: depth})
		if e.IsDir && expanded[e.Path] && e.Children != nil && len(*e.Children) > 0 {
			out = append(out, flattenMobileFileTree(*e.Children, expanded, "", depth+1)...)
		}
	}
	return out
}

func renderMobileDiffLines(p theme.Palette, diffText string, maxLines int) {
	trimmed := strings.TrimSpace(diffText)
	if trimmed == "" {
		ui.Text("（无文本差异）").Style(style.FontSize(11.5), style.TextColor(p.Muted))
		return
	}
	lines := strings.Split(trimmed, "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = append(lines[:maxLines], fmt.Sprintf("… 还有 %d 行已折叠", len(lines)-maxLines))
	}
	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(1)).Children(func() {
		for idx, ln := range lines {
			col := p.Ink
			switch {
			case strings.HasPrefix(ln, "+") && !strings.HasPrefix(ln, "+++"):
				col = p.Emerald
			case strings.HasPrefix(ln, "-") && !strings.HasPrefix(ln, "---"):
				col = p.Red
			case strings.HasPrefix(ln, "@@"):
				col = p.Blue
			}
			ui.Text(ln).Key(fmt.Sprintf("mob-diff-ln-%d", idx)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(col))
		}
	})
}

// --- Session Sheet 9: 代码检查点 (P1-4 + P1-6: Create / Diff / Restore / Delete / Refresh) ---

func (m *MobileApp) renderCheckpointsSheetBodyStable() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := m.cpLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "git-commit", "代码检查点", loading, func() {
			m.loadMobileCheckpointsAsync(&snap)
		})
	})

	// Stable Create Checkpoint row outside inner Dynamic so keyboard focus is preserved.
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Row().Style(
			style.Grow(1), style.MinWidth(0), style.Height(42), style.Padding(0, 10), style.Radius(10),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center),
		).Children(func() {
			ui.TextInputBase(ext.cpLabelSig).
				Placeholder("快照说明（可选，如：重构前保存）…").
				Key("mob-cp-label-in").
				Style(style.Width(style.Percent(100)), style.FontSize(13), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
				FocusRing(false).
				Label("检查点备注")
		})
		ui.Dynamic(func() {
			m.sheetRev.Track()
			p := m.currentPalette()
			snap, _ := m.captureSnapshot()
			m.mu.RLock()
			creating := ext.cpCreating
			m.mu.RUnlock()
			readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)
			btnBg := p.Orange
			btnFg := style.Hex("#FFFFFF")
			if readOnly {
				btnBg = p.SubmitDisabled
				btnFg = p.Subtle
			}
			createBtn := ui.Row().Key("mob-cp-create").
				Style(style.Height(42), style.Padding(0, 14), style.Radius(10), style.Background(btnBg), style.Justify(style.Center), style.Align(style.Center), style.Gap(5), style.Cursor(style.CursorPointer)).
				Label("保存代码快照")
			createBtn.Children(func() {
				if creating {
					theme.LiveSpinner(p, 13)
					ui.Text("保存中…").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(btnFg), style.SingleLine(true))
				} else {
					ui.Text("保存快照").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(btnFg), style.SingleLine(true))
				}
			})
			if !readOnly && !creating {
				createBtn.OnClick(func() {
					m.triggerHaptic()
					curSnap, _ := m.peekSnapshot()
					m.createMobileCheckpointAsync(&curSnap, strings.TrimSpace(ext.cpLabelSig.Peek()))
				})
			}
		})
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()
		readOnly := !snap.HasSession || mobSessionIsReadOnlyOrArchived(snap.Session)

		m.mu.RLock()
		sameSess := m.cpSessionKey == snap.ActiveSessionKey
		loading := m.cpLoading
		var items []api.SessionCheckpoint
		var errMsg string
		var diffTargetID, diffMode, diffErr string
		var diffLoading bool
		var diffObj *api.SessionCheckpointDiff
		var confirmRestoreID, confirmRestoreLbl, confirmDeleteID, confirmDeleteLbl, busyID string
		if sameSess {
			items = append([]api.SessionCheckpoint(nil), m.checkpoints...)
			errMsg = m.cpErr
			diffTargetID = ext.cpDiffTargetID
			diffMode = ext.cpDiffMode
			diffLoading = ext.cpDiffLoading
			diffErr = ext.cpDiffErr
			diffObj = ext.cpDiff
			confirmRestoreID = ext.cpConfirmRestoreID
			confirmRestoreLbl = ext.cpConfirmRestoreLabel
			confirmDeleteID = ext.cpConfirmDeleteID
			confirmDeleteLbl = ext.cpConfirmDeleteLabel
			busyID = ext.cpActionBusyID
		}
		m.mu.RUnlock()

		if loading && len(items) == 0 {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				theme.LiveSpinner(p, 15)
				ui.Text("正在读取代码检查点历史…").Style(style.FontSize(13), style.TextColor(p.Muted))
			})
			return
		}

		scrollMaxH := mobSheetScrollMaxHeight(&snap, 130)
		ui.ScrollView().Key("mob-cp-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				if errMsg != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}

				if confirmRestoreID != "" {
					ui.Column().Key("mob-cp-confirm-restore").Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(8), style.Radius(12), style.Background(p.AmberSoft), style.BorderWidth(1.5), style.BorderColor(p.Amber)).Children(func() {
						ui.Text("确认回滚工作区到检查点「"+mobNonEmpty(confirmRestoreLbl, confirmRestoreID)+"」？").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Ink))
						ui.Text("系统将在回滚前自动保护当前变更，但工作区文件会被恢复到该快照状态。").Style(style.FontSize(12), style.TextColor(p.Muted))
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							noBtn := ui.Row().Key("mob-cp-rst-no").
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("取消回滚")
							noBtn.Children(func() { ui.Text("取消").Style(style.FontSize(13), style.TextColor(p.Ink)) })
							noBtn.OnClick(func() {
								m.mu.Lock()
								ext.cpConfirmRestoreID = ""
								ext.cpConfirmRestoreLabel = ""
								m.mu.Unlock()
								m.notifySheet()
							})
							yesBtn := ui.Row().Key("mob-cp-rst-yes").
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.Orange), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("确认回滚")
							yesBtn.Children(func() { ui.Text("确认回滚").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
							yesBtn.OnClick(func() {
								m.restoreMobileCheckpointAsync(&snap, confirmRestoreID)
							})
						})
					})
				}

				if confirmDeleteID != "" {
					ui.Column().Key("mob-cp-confirm-delete").Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(8), style.Radius(12), style.Background(p.RedSoft), style.BorderWidth(1.5), style.BorderColor(p.Red)).Children(func() {
						ui.Text("确认删除检查点「"+mobNonEmpty(confirmDeleteLbl, confirmDeleteID)+"」？").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Red))
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							noBtn := ui.Row().Key("mob-cp-del-no").
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("取消删除")
							noBtn.Children(func() { ui.Text("取消").Style(style.FontSize(13), style.TextColor(p.Ink)) })
							noBtn.OnClick(func() {
								m.mu.Lock()
								ext.cpConfirmDeleteID = ""
								ext.cpConfirmDeleteLabel = ""
								m.mu.Unlock()
								m.notifySheet()
							})
							yesBtn := ui.Row().Key("mob-cp-del-yes").
								Style(style.Grow(1), style.Height(40), style.Radius(9), style.Background(p.Red), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("确认删除检查点")
							yesBtn.Children(func() { ui.Text("确认删除").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
							yesBtn.OnClick(func() {
								m.deleteMobileCheckpointAsync(&snap, confirmDeleteID)
							})
						})
					})
				}

				if diffTargetID != "" {
					var targetCP *api.SessionCheckpoint
					for i := range items {
						if items[i].ID == diffTargetID {
							cpCopy := items[i]
							targetCP = &cpCopy
							break
						}
					}
					ui.Column().Key("mob-cp-diff-panel").Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(6), style.Radius(11), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text("快照 Diff").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Orange), style.Grow(1))
							if targetCP != nil {
								turnBtn := ui.Row().Key("mob-cp-diff-turn").
									Style(style.Height(28), style.Padding(0, 8), style.Radius(7), style.Background(mobTernaryColor(diffMode != "working", p.OrangeSoft, p.CardBg)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("本轮差异")
								turnBtn.Children(func() { ui.Text("本轮").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink)) })
								turnBtn.OnClick(func() { m.diffMobileCheckpointAsync(&snap, *targetCP, "turn") })

								workBtn := ui.Row().Key("mob-cp-diff-work").
									Style(style.Height(28), style.Padding(0, 8), style.Radius(7), style.Background(mobTernaryColor(diffMode == "working", p.OrangeSoft, p.CardBg)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("对比当前工作区")
								workBtn.Children(func() { ui.Text("对比当前").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink)) })
								workBtn.OnClick(func() { m.diffMobileCheckpointAsync(&snap, *targetCP, "working") })
							}
							clsBtn := ui.Row().Key("mob-cp-diff-close").
								Style(style.Height(28), style.Padding(0, 8), style.Radius(7), style.Background(p.CardBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("收起 Diff")
							clsBtn.Children(func() { ui.Text("收起").Style(style.FontSize(11), style.TextColor(p.Muted)) })
							clsBtn.OnClick(func() {
								m.mu.Lock()
								ext.cpDiffTargetID = ""
								ext.cpDiff = nil
								ext.cpDiffErr = ""
								m.mu.Unlock()
								m.notifySheet()
							})
						})
						if diffLoading {
							ui.Row().Style(style.Padding(8), style.Gap(6), style.Align(style.Center)).Children(func() {
								theme.LiveSpinner(p, 13)
								ui.Text("正在计算快照差异…").Style(style.FontSize(12), style.TextColor(p.Muted))
							})
						} else if diffErr != "" {
							ui.Text(diffErr).Style(style.FontSize(11.5), style.TextColor(p.Red))
						} else if diffObj != nil {
							if len(diffObj.Files) > 0 {
								ui.Textf("变更文件：%d 个", len(diffObj.Files)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted))
							}
							renderMobileDiffLines(p, diffObj.Diff, 80)
						}
					})
				}

				if len(items) == 0 && errMsg == "" {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(22, 12), style.Align(style.Center), style.Gap(6), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						mobSVGIcon("git-commit", 22, p.Subtle)
						ui.Text("当前会话暂无代码检查点").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(p.Muted))
					})
					return
				}

				for _, cp := range items {
					cp := cp
					title := mobNonEmpty(cp.Label, cp.Summary, fmt.Sprintf("检查点 #%d", cp.TurnNumber), cp.ID)
					isBusy := busyID == cp.ID
					ui.Column().Key("mob-cp-"+cp.ID).Style(style.Width(style.Percent(100)), style.Padding(11, 12), style.Gap(7), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if cp.FilesChanged > 0 {
								mobBadge(fmt.Sprintf("%d 文件", cp.FilesChanged), p.Orange, p.OrangeSoft)
							}
						})
						meta := fmt.Sprintf("+%d -%d", cp.Insertions, cp.Deletions)
						if cp.Branch != "" {
							meta = cp.Branch + " · " + meta
						}
						if ts := mobFormatShortTime(cp.CreatedAt); ts != "" {
							meta += " · " + ts
						}
						ui.Text(meta).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))

						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							diffBtn := ui.Row().Key("mob-cp-diff-"+cp.ID).
								Style(style.Height(36), style.Padding(0, 12), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("查看检查点 Diff")
							diffBtn.Children(func() {
								ui.Text("查看 Diff").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
							})
							diffBtn.OnClick(func() {
								m.triggerHaptic()
								m.diffMobileCheckpointAsync(&snap, cp, "turn")
							})

							if !readOnly {
								rstBtn := ui.Row().Key("mob-cp-rst-"+cp.ID).
									Style(style.Height(36), style.Padding(0, 12), style.Radius(8), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.35)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("回滚到此检查点")
								rstBtn.Children(func() {
									ui.Text(mobTernary(isBusy, "处理中…", "回滚")).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
								})
								rstBtn.OnClick(func() {
									if !isBusy {
										m.triggerHaptic()
										m.mu.Lock()
										ext.cpConfirmRestoreID = cp.ID
										ext.cpConfirmRestoreLabel = title
										ext.cpConfirmDeleteID = ""
										m.mu.Unlock()
										m.notifySheet()
									}
								})

								delBtn := ui.Row().Key("mob-cp-del-"+cp.ID).
									Style(style.Height(36), style.Padding(0, 10), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.3)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("删除检查点")
								delBtn.Children(func() {
									ui.Text("删除").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.SingleLine(true))
								})
								delBtn.OnClick(func() {
									if !isBusy {
										m.triggerHaptic()
										m.mu.Lock()
										ext.cpConfirmDeleteID = cp.ID
										ext.cpConfirmDeleteLabel = title
										ext.cpConfirmRestoreID = ""
										m.mu.Unlock()
										m.notifySheet()
									}
								})
							}
						})
					})
				}
			})
		})
	})
}

// --- Session Sheet 10: 黑板 (P1-6 + P1-16 + P2-5) ---

func (m *MobileApp) renderBlackboardSheetBody() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := m.bbLoading
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "blackboard", "会话黑板", loading, func() {
			m.loadMobileBlackboardAsync(&snap)
		})
	})

	keySig := m.bbKeyDraftSig
	if keySig == nil {
		keySig = ui.NewSignal("").OwnedWrite()
	}
	valSig := m.bbValDraftSig
	if valSig == nil {
		valSig = ui.NewSignal("").OwnedWrite()
	}

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		m.mu.RLock()
		sameSess := m.bbSessionKey == snap.ActiveSessionKey
		loading := m.bbLoading
		var entries []api.BlackboardEntry
		var errMsg string
		if sameSess {
			entries = append([]api.BlackboardEntry(nil), m.blackboard...)
			errMsg = m.bbErr
		}
		busyKey := ext.bbBusyKey
		delConfirmKey := ext.bbConfirmDelKey
		m.mu.RUnlock()

		if loading && len(entries) == 0 {
			ui.Row().Style(style.Width(style.Percent(100)), style.Padding(22), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
				theme.LiveSpinner(p, 15)
				ui.Text("正在读取会话黑板键值…").Style(style.FontSize(13), style.TextColor(p.Muted))
			})
			return
		}

		scrollMaxH := mobSheetScrollMaxHeight(&snap, 140)
		ui.ScrollView().Key("mob-bb-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(7)).Children(func() {
				if errMsg != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}
				if len(entries) == 0 && errMsg == "" {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(18, 12), style.Align(style.Center), style.Gap(5), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						mobSVGIcon("blackboard", 20, p.Subtle)
						ui.Text("当前会话黑板暂无键值记录").Style(style.FontSize(13), style.TextColor(p.Muted))
					})
				}
				for _, e := range entries {
					e := e
					isBusy := busyKey == e.Key
					confirmDel := delConfirmKey == e.Key
					ui.Column().Key("mob-bb-"+e.Key).Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(6), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Text(e.Key).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true), style.Ellipsis("…"))
						ui.Text(e.Value).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Ink))
						if confirmDel {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Text("确认删除该键？").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Red), style.Grow(1))
								noBtn := ui.Row().Key("mob-bb-del-no-"+e.Key).
									Style(style.Height(32), style.Padding(0, 10), style.Radius(7), style.Background(p.WellBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("取消")
								noBtn.Children(func() { ui.Text("取消").Style(style.FontSize(11.5), style.TextColor(p.Ink)) })
								noBtn.OnClick(func() {
									m.mu.Lock()
									ext.bbConfirmDelKey = ""
									m.mu.Unlock()
									m.notifySheet()
								})
								yesBtn := ui.Row().Key("mob-bb-del-yes-"+e.Key).
									Style(style.Height(32), style.Padding(0, 10), style.Radius(7), style.Background(p.Red), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("确认删除黑板键")
								yesBtn.Children(func() { ui.Text("删除").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF"))) })
								yesBtn.OnClick(func() {
									m.deleteMobileBlackboardAsync(&snap, e.Key)
								})
							})
						} else {
							ui.Row().Style(style.Gap(6)).Children(func() {
								cpBtn := ui.Row().Key("mob-bb-copy-"+e.Key).
									Style(style.Height(32), style.Padding(0, 9), style.Radius(7), style.Background(p.WellBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("复制黑板值")
								cpBtn.Children(func() { ui.Text("复制").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(p.Ink)) })
								cpBtn.OnClick(func() {
									m.copyToClipboard(e.Value)
									m.pushToast("已复制 "+e.Key, state.ToastSuccess)
								})

								edBtn := ui.Row().Key("mob-bb-edit-"+e.Key).
									Style(style.Height(32), style.Padding(0, 9), style.Radius(7), style.Background(p.WellBg), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("编辑黑板键值")
								edBtn.Children(func() { ui.Text("编辑").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(p.Ink)) })
								edBtn.OnClick(func() {
									keySig.Set(e.Key)
									valSig.Set(e.Value)
									m.notifySheet()
								})

								dlBtn := ui.Row().Key("mob-bb-del-"+e.Key).
									Style(style.Height(32), style.Padding(0, 9), style.Radius(7), style.Background(p.RedSoft), style.Align(style.Center), style.Cursor(style.CursorPointer)).
									Label("删除黑板键")
								dlBtn.Children(func() { ui.Text(mobTernary(isBusy, "处理中…", "删除")).Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(p.Red)) })
								dlBtn.OnClick(func() {
									if !isBusy {
										m.mu.Lock()
										ext.bbConfirmDelKey = e.Key
										m.mu.Unlock()
										m.notifySheet()
									}
								})
							})
						}
					})
				}
			})
		})
	})

	// Quick write key/value row kept outside async entries Dynamic so inputs never lose focus.
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Box().Style(
			style.Width(104), style.Height(42), style.Padding(0, 8), style.Radius(9),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			ui.TextInputBase(keySig).
				Placeholder("Key").
				Key("mob-bb-key-in").
				Style(
					style.Width(style.Percent(100)),
					style.FontSize(12.5),
					style.TextColor(func() style.Color { return m.currentPalette().Ink }),
					style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
				).
				FocusRing(false).
				Label("黑板键名")
		})
		ui.Box().Style(
			style.Grow(1), style.MinWidth(0), style.Height(42), style.Padding(0, 8), style.Radius(9),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			ui.TextInputBase(valSig).
				Placeholder("Value…").
				Key("mob-bb-val-in").
				Style(
					style.Width(style.Percent(100)),
					style.FontSize(12.5),
					style.TextColor(func() style.Color { return m.currentPalette().Ink }),
					style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
				).
				FocusRing(false).
				Label("黑板键值")
		})
		addBtn := ui.Row().Key("mob-bb-add").
			Style(
				style.Height(42), style.Padding(0, 14), style.Radius(9),
				style.Background(func() style.Color { return m.currentPalette().Orange }),
				style.Justify(style.Center), style.Align(style.Center),
				style.Cursor(style.CursorPointer),
			).
			Label("写入")
		addBtn.Children(func() {
			ui.Text("写入").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
		})
		addBtn.OnClick(func() {
			k := strings.TrimSpace(keySig.Peek())
			v := strings.TrimSpace(valSig.Peek())
			if k == "" {
				m.pushToast("请输入黑板键名", state.ToastWarning)
				return
			}
			curSnap, _ := m.peekSnapshot()
			// P1-16: Never clear draft signals before API succeeds; cleared inside writeMobileBlackboardAsync on success.
			m.writeMobileBlackboardAsync(&curSnap, k, v, keySig, valSig)
		})
	})
}

// --- Session Sheet 11: 浏览器镜像 (P0-4: Live Screenshot + Navigate + Tap/Scroll/Text Interact + Tabs + Diagnostics) ---

func (m *MobileApp) renderBrowserMirrorSheetBodyStable() {
	ext := m.menusExt()

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		p := m.currentPalette()
		snap, _ := m.captureSnapshot()
		m.mu.RLock()
		loading := m.browserLoading || ext.browserBusy
		m.mu.RUnlock()
		m.renderDetailSheetHeaderWithRefresh(p, "globe", "浏览器镜像", loading, func() {
			m.loadMobileBrowserAsync(&snap, true)
		})
	})

	// Stable URL address bar outside inner Dynamic
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Row().Style(
			style.Grow(1), style.MinWidth(0), style.Height(42), style.Padding(0, 10), style.Radius(10),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center),
		).Children(func() {
			ui.TextInputBase(ext.browserURLSig).
				Placeholder("输入网址 https://…").
				OnSubmit(func() {
					curSnap, _ := m.peekSnapshot()
					m.navigateMobileBrowserAsync(&curSnap, strings.TrimSpace(ext.browserURLSig.Peek()))
				}).
				Key("mob-br-url-in").
				Style(style.Width(style.Percent(100)), style.Font("monospace"), style.FontSize(12.5), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
				FocusRing(false).
				Label("浏览器网址")
		})
		goBtn := ui.Row().Key("mob-br-url-go").
			Style(style.Height(42), style.Padding(0, 14), style.Radius(10), style.Background(func() style.Color { return m.currentPalette().Orange }), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label("打开网址")
		goBtn.Children(func() {
			ui.Text("前往").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
		})
		goBtn.OnClick(func() {
			m.triggerHaptic()
			curSnap, _ := m.peekSnapshot()
			m.navigateMobileBrowserAsync(&curSnap, strings.TrimSpace(ext.browserURLSig.Peek()))
		})
	})

	ui.Dynamic(func() {
		m.sheetRev.Track()
		m.uiRev.Track()
		if m.store != nil {
			_ = m.store.DarkSig().Get()
			_ = m.store.ActiveSessionSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		m.mu.RLock()
		sameSess := ext.browserSessionKey == snap.ActiveSessionKey
		loading := m.browserLoading
		busy := ext.browserBusy
		cfg := m.browserCfg
		errMsg := m.browserErr
		actErr := ext.browserActionErr
		var bSnap *api.BrowserSnapshot
		var bmp *ui.Bitmap
		var unowned []api.BrowserTab
		var diag []api.BrowserLogEntry
		showDiag := ext.browserShowDiag
		if sameSess {
			bSnap = ext.browserSnap
			bmp = ext.browserBmp
			unowned = append([]api.BrowserTab(nil), ext.browserUnowned...)
			diag = append([]api.BrowserLogEntry(nil), ext.browserDiag...)
		}
		m.mu.RUnlock()

		scrollMaxH := mobSheetScrollMaxHeight(&snap, 185)
		ui.ScrollView().Key("mob-br-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
				if errMsg != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}
				if actErr != "" {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
						ui.Text(actErr).Style(style.FontSize(12), style.TextColor(p.Red))
					})
				}

				// Toolbar controls
				toolBtn := func(key, lbl string, onTap func()) {
					b := ui.Row().Key(key).
						Style(style.Height(34), style.Padding(0, 10), style.Radius(8), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Hover(style.Background(p.CardHover)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label(lbl)
					b.Children(func() {
						ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					})
					b.OnClick(func() {
						if !busy {
							m.triggerHaptic()
							onTap()
						}
					})
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
					toolBtn("mob-br-back", "← 后退", func() {
						m.interactMobileBrowserAsync(&snap, api.BrowserInteractRequest{Action: "back"})
					})
					toolBtn("mob-br-fwd", "前进 →", func() {
						m.interactMobileBrowserAsync(&snap, api.BrowserInteractRequest{Action: "forward"})
					})
					toolBtn("mob-br-scup", "上滚", func() {
						dy := -360.0
						m.interactMobileBrowserAsync(&snap, api.BrowserInteractRequest{Action: "wheel", DeltaY: &dy})
					})
					toolBtn("mob-br-scdn", "下滚", func() {
						dy := 360.0
						m.interactMobileBrowserAsync(&snap, api.BrowserInteractRequest{Action: "wheel", DeltaY: &dy})
					})
					toolBtn("mob-br-newtab", "+ 新标签", func() {
						m.browserTabActionAsync(&snap, "new", "", "")
					})
					toolBtn("mob-br-diag", mobTernary(showDiag, "隐藏日志", "诊断日志"), func() {
						m.mu.Lock()
						ext.browserShowDiag = !ext.browserShowDiag
						open := ext.browserShowDiag
						m.mu.Unlock()
						if open {
							m.loadMobileBrowserDiagnosticsAsync(&snap)
						} else {
							m.notifySheet()
						}
					})
				})

				// Live screenshot viewport with pointer tap-to-click coordinate mapping
				if loading && bmp == nil && bSnap == nil {
					ui.Row().Style(style.Width(style.Percent(100)), style.Height(180), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 15)
						ui.Text("正在拉取浏览器实时画面…").Style(style.FontSize(13), style.TextColor(p.Muted))
					})
				} else if bmp != nil {
					var shotBox ui.Element
					shotBox = ui.Box().Key("mob-br-viewport").
						Style(
							style.Width(style.Percent(100)), style.Height(220), style.Radius(12),
							style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong),
							style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
						).
						Label("浏览器镜像画面（轻点可点击页面）")
					shotBox.Children(func() {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
					})
					shotBox.OnPointer(func(ev ui.PointerEvent) {
						if ev.Kind != ui.PointerPress || busy {
							return
						}
						bounds := shotBox.LayoutBounds()
						if bounds.W <= 0 || bounds.H <= 0 {
							return
						}
						rx := float64(ev.X / bounds.W)
						ry := float64(ev.Y / bounds.H)
						if rx < 0 {
							rx = 0
						} else if rx > 1 {
							rx = 1
						}
						if ry < 0 {
							ry = 0
						} else if ry > 1 {
							ry = 1
						}
						m.triggerHaptic()
						m.interactMobileBrowserAsync(&snap, api.BrowserInteractRequest{
							Action: "click",
							RatioX: &rx,
							RatioY: &ry,
						})
					})
					if bSnap != nil && (bSnap.Title != "" || bSnap.URL != "") {
						ui.Text(mobNonEmpty(bSnap.Title, bSnap.URL)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
					}
					ui.Text("提示：直接轻点画面任意位置可向远端浏览器发送点击事件。").Style(style.FontSize(11), style.TextColor(p.Subtle))
				} else {
					ui.Column().Key("mob-br-empty").Style(style.Width(style.Percent(100)), style.Padding(16, 12), style.Gap(8), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).Children(func() {
						engineName := "Astrorder Browser"
						if cfg != nil {
							engineName = mobNonEmpty(mobAnyStr(cfg["mode"]), mobAnyStr(cfg["engine"]), engineName)
						}
						mobSVGIcon("globe", 22, p.Blue)
						ui.Text("当前会话尚未打开镜像标签页").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(p.Ink))
						ui.Text("引擎："+engineName).Style(style.FontSize(11.5), style.TextColor(p.Muted))
						ui.Text("在上方输入网址点击「前往」或点击「+ 新标签」即可启动浏览器镜像。").Style(style.FontSize(11.5), style.TextColor(p.Subtle))
					})
				}

				// Active session tabs strip
				if bSnap != nil && len(bSnap.Tabs) > 0 {
					mobSectionTitle(p, "当前标签页", fmt.Sprintf("%d 个", len(bSnap.Tabs)))
					activeTID := mobNonEmpty(bSnap.ActiveTargetID, bSnap.TargetID)
					for _, tb := range bSnap.Tabs {
						tb := tb
						active := tb.Active || (activeTID != "" && tb.ID == activeTID)
						ui.Row().Key("mob-br-tab-"+tb.ID).Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(8), style.Radius(10), style.Background(mobTernaryColor(active, p.OrangeSoft, p.CardActive)), style.BorderWidth(1), style.BorderColor(mobTernaryColor(active, p.Orange, p.Border)), style.Align(style.Center)).Children(func() {
							selBtn := ui.Column().Key("mob-br-tab-sel-"+tb.ID).Style(style.Grow(1), style.MinWidth(0), style.Gap(2), style.Cursor(style.CursorPointer)).Label("切换标签 " + mobNonEmpty(tb.Title, tb.URL))
							selBtn.Children(func() {
								ui.Text(mobNonEmpty(tb.Title, tb.URL, tb.ID)).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								if tb.URL != "" {
									ui.Text(tb.URL).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							selBtn.OnClick(func() {
								m.browserTabActionAsync(&snap, "select", tb.ID, "")
							})
							clsBtn := ui.Box().Key("mob-br-tab-cls-"+tb.ID).
								Style(style.Width(32), style.Height(32), style.Radius(8), style.Background(p.WellBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
								Label("关闭标签页")
							clsBtn.Children(func() { mobSVGIcon("x", 13, p.Muted) })
							clsBtn.OnClick(func() {
								m.browserTabActionAsync(&snap, "close", tb.ID, "")
							})
						})
					}
				}

				// Unowned browser tabs available to adopt
				if len(unowned) > 0 {
					mobSectionTitle(p, "可接管浏览器标签", fmt.Sprintf("%d 个", len(unowned)))
					for _, tb := range unowned {
						tb := tb
						ui.Row().Key("mob-br-unowned-"+tb.ID).Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Gap(8), style.Radius(10), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(mobNonEmpty(tb.Title, tb.URL, tb.ID)).Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
								if tb.URL != "" {
									ui.Text(tb.URL).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
							adBtn := ui.Row().Key("mob-br-adopt-"+tb.ID).
								Style(style.Height(32), style.Padding(0, 10), style.Radius(8), style.Background(p.BlueSoft), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("接管标签页")
							adBtn.Children(func() { ui.Text("接管").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Blue)) })
							adBtn.OnClick(func() {
								m.browserTabActionAsync(&snap, "adopt", tb.ID, "")
							})
						})
					}
				}

				// Collapsible diagnostics logs
				if showDiag {
					mobSectionTitle(p, "浏览器诊断日志", fmt.Sprintf("%d 条", len(diag)))
					if len(diag) == 0 {
						ui.Text("暂无控制台或网络错误日志").Style(style.FontSize(12), style.TextColor(p.Muted))
					} else {
						for idx, lg := range diag {
							if idx >= 12 {
								break
							}
							col := p.Ink
							lowTyp := strings.ToLower(lg.Type)
							if strings.Contains(lowTyp, "error") || strings.Contains(lowTyp, "exception") {
								col = p.Red
							} else if strings.Contains(lowTyp, "warn") {
								col = p.Amber
							}
							ui.Text(fmt.Sprintf("[%s] %s", mobNonEmpty(lg.Type, "log"), mobFirstLine(lg.Text, 120))).
								Key(fmt.Sprintf("mob-br-diag-%d", idx)).
								Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(col))
						}
					}
				}
			})
		})
	})

	// Stable text-input injection row outside inner Dynamic
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Row().Style(
			style.Grow(1), style.MinWidth(0), style.Height(42), style.Padding(0, 10), style.Radius(10),
			style.Background(func() style.Color { return m.currentPalette().CardActive }),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
			style.Align(style.Center),
		).Children(func() {
			ui.TextInputBase(ext.browserTextSig).
				Placeholder("向当前聚焦输入框键入文字…").
				OnSubmit(func() {
					txt := ext.browserTextSig.Peek()
					if strings.TrimSpace(txt) != "" {
						curSnap, _ := m.peekSnapshot()
						m.interactMobileBrowserAsync(&curSnap, api.BrowserInteractRequest{Action: "text", Text: &txt})
					}
				}).
				Key("mob-br-text-in").
				Style(style.Width(style.Percent(100)), style.FontSize(13), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle })).
				FocusRing(false).
				Label("向浏览器输入文本")
		})
		sendBtn := ui.Row().Key("mob-br-text-send").
			Style(style.Height(42), style.Padding(0, 14), style.Radius(10), style.Background(func() style.Color { return m.currentPalette().CardActive }), style.BorderWidth(1), style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label("发送文本")
		sendBtn.Children(func() {
			ui.Text("输入").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(func() style.Color { return m.currentPalette().Ink }), style.SingleLine(true))
		})
		sendBtn.OnClick(func() {
			txt := ext.browserTextSig.Peek()
			if strings.TrimSpace(txt) == "" {
				return
			}
			m.triggerHaptic()
			curSnap, _ := m.peekSnapshot()
			m.interactMobileBrowserAsync(&curSnap, api.BrowserInteractRequest{Action: "text", Text: &txt})
		})
	})
}

// --- Session Sheet 12: 重命名 ---

func (m *MobileApp) renderRenameSheetBody() {
	ui.Dynamic(func() {
		p := m.currentPalette()
		m.renderDetailSheetHeader(p, "edit", "重命名会话")
	})

	renameSig := m.renameDraftSig
	if renameSig == nil {
		renameSig = ui.NewSignal("").OwnedWrite()
	}

	submitRename := func() {
		draft := strings.TrimSpace(renameSig.Peek())
		if draft == "" {
			return
		}
		curSnap, _ := m.peekSnapshot()
		m.commitRenameActiveSession(&curSnap, draft)
	}

	ui.Row().Style(
		style.Width(style.Percent(100)), style.Height(44), style.Padding(0, 12), style.Radius(11),
		style.Background(func() style.Color { return m.currentPalette().CardActive }),
		style.BorderWidth(1),
		style.BorderColor(func() style.Color { return m.currentPalette().BorderStrong }),
		style.Align(style.Center),
	).Children(func() {
		ui.TextInputBase(renameSig).
			Placeholder("输入新会话标题…").
			OnSubmit(submitRename).
			Key("mob-rename-input").
			Style(
				style.Width(style.Percent(100)),
				style.FontSize(14),
				style.TextColor(func() style.Color { return m.currentPalette().Ink }),
				style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
			).
			FocusRing(false).
			Label("会话新标题")
	})

	ui.Dynamic(func() {
		p := m.currentPalette()
		canSave := strings.TrimSpace(renameSig.Get()) != ""

		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			cancelBtn := ui.Row().Key("mob-rename-cancel").
				Style(
					style.Grow(1), style.Height(44), style.Radius(11),
					style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
					style.Justify(style.Center), style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				).
				Label("取消")
			cancelBtn.Children(func() {
				ui.Text("取消").Style(style.FontSize(14), style.FontWeight(620), style.TextColor(p.Muted), style.SingleLine(true))
			})
			cancelBtn.OnClick(func() {
				m.activeSessionSheet = ""
				m.notifySheet()
			})

			saveBg := p.SubmitDisabled
			saveFg := p.Subtle
			if canSave {
				saveBg = p.Orange
				saveFg = style.Hex("#FFFFFF")
			}
			saveBtn := ui.Row().Key("mob-rename-save").
				Style(
					style.Grow(1), style.Height(44), style.Radius(11),
					style.Background(saveBg),
					style.Justify(style.Center), style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				).
				Label("保存")
			saveBtn.Children(func() {
				ui.Text("保存").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(saveFg), style.SingleLine(true))
			})
			saveBtn.OnClick(submitRename)
		})
	})
}

// --- Session Sheet 13: 交接 (P0-3: Cross-Engine Model/Effort Reset + >=90s Timeout + Cancel + Error Display) ---

func (m *MobileApp) renderHandoffSheetBody(p theme.Palette, snap *mobileSnap) {
	ext := m.menusExt()
	m.renderDetailSheetHeader(p, "handoff", "交接会话")

	m.mu.RLock()
	busy := m.handoffBusy
	targetID := ext.handoffTargetID
	modelsLoading := ext.handoffModelsLoading
	modelsErr := ext.handoffModelsErr
	models := append([]api.ModelChoice(nil), ext.handoffModels...)
	selModel := ext.handoffModel
	selEffort := ext.handoffEffort
	archiveSrc := ext.handoffArchiveSource
	migrateScheds := ext.handoffMigrateScheds
	hoErr := ext.handoffErr
	cancelling := ext.handoffCancelling
	m.mu.RUnlock()

	targets := m.eligibleMobileHandoffTargets(snap)
	var selectedTarget *api.Agent
	for i := range targets {
		if targets[i].ID == targetID {
			cp := targets[i]
			selectedTarget = &cp
			break
		}
	}

	sourceIdle := snap.HasSession && snap.Session.Status == "idle"
	scrollMaxH := mobSheetScrollMaxHeight(snap, 76)
	ui.ScrollView().Key("mob-ho-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(9), style.Padding(0, 0, 4, 0)).Children(func() {
			if !sourceIdle {
				ui.Box().Key("mob-ho-not-idle").Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber)).Children(func() {
					ui.Text("当前会话尚未空闲（状态："+mobNonEmpty(snap.Session.Status, "unknown")+"），请等待当前轮次完成后再执行交接。").Style(style.FontSize(12), style.FontWeight(620), style.TextColor(p.Amber))
				})
			}
			if hoErr != "" {
				ui.Box().Key("mob-ho-err").Style(style.Width(style.Percent(100)), style.Padding(9, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text("交接失败："+hoErr).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}

			ui.Text("1. 选择同环境目标智能体（自动重置跨引擎模型与思考强度）：").Style(style.FontSize(12.5), style.TextColor(p.Muted))

			if len(targets) == 0 {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(18), style.Radius(12), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text("当前环境下暂无其他可交接的目标智能体").Style(style.FontSize(13), style.TextColor(p.Muted))
				})
				return
			}

			for _, ag := range targets {
				ag := ag
				sel := selectedTarget != nil && selectedTarget.ID == ag.ID
				row := ui.Row().Key("mob-ho-"+ag.ID).
					Style(
						style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(10), style.Radius(12),
						style.Background(mobTernaryColor(sel, p.OrangeSoft, p.CardActive)),
						style.BorderWidth(1), style.BorderColor(mobTernaryColor(sel, p.Orange, p.Border)),
						style.Hover(style.Background(p.CardHover)), style.Align(style.Center), style.Cursor(style.CursorPointer),
					).
					Label("选择交接目标 " + mobNonEmpty(ag.Name, ag.ID))
				row.Children(func() {
					mobSVGIcon("handoff", 16, p.Orange)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(mobNonEmpty(ag.Name, ag.ID)).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						ui.Text(mobNonEmpty(ag.Kind, ag.ID)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					})
					if sel {
						mobBadge("已选择", p.Orange, p.CardBg)
					}
				})
				row.OnClick(func() {
					if !busy {
						m.triggerHaptic()
						m.selectMobileHandoffTarget(snap, ag)
					}
				})
			}

			if selectedTarget != nil {
				targetKind := state.CanonicalAgentKind(selectedTarget.Kind)
				mobSectionTitle(p, "2. 目标模型", mobNonEmpty(selectedTarget.Name, selectedTarget.ID))
				if modelsLoading {
					ui.Row().Style(style.Padding(8), style.Gap(6), style.Align(style.Center)).Children(func() {
						theme.LiveSpinner(p, 13)
						ui.Text("正在拉取目标引擎可用模型…").Style(style.FontSize(12), style.TextColor(p.Muted))
					})
				} else if modelsErr != "" {
					ui.Text("模型目录读取失败（将使用目标默认模型）："+modelsErr).Style(style.FontSize(11.5), style.TextColor(p.Amber))
				} else if len(models) > 0 {
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
						for idx, mc := range models {
							if idx >= 10 {
								break
							}
							mc := mc
							isSel := mc.Model == selModel
							ch := ui.Row().Key("mob-ho-mdl-"+mc.Provider+"-"+mc.Model).
								Style(style.Height(34), style.Padding(0, 10), style.Radius(9), style.Background(mobTernaryColor(isSel, p.OrangeSoft, p.WellBg)), style.BorderWidth(1), style.BorderColor(mobTernaryColor(isSel, p.Orange, p.Border)), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("目标模型 " + mobNonEmpty(mc.Label, mc.Model))
							ch.Children(func() {
								ui.Text(mobNonEmpty(mc.Label, mc.Model)).Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(mobTernaryColor(isSel, p.Orange, p.Ink)), style.SingleLine(true))
							})
							ch.OnClick(func() {
								if !busy {
									m.triggerHaptic()
									m.mu.Lock()
									ext.handoffProvider = mc.Provider
									ext.handoffModel = mc.Model
									m.mu.Unlock()
									m.notifySheet()
								}
							})
						}
					})
				} else {
					ui.Text("将自动采用目标智能体的默认模型配置。").Style(style.FontSize(12), style.TextColor(p.Muted))
				}

				if targetKind != "antigravity" {
					mobSectionTitle(p, "3. 思考强度", mobNonEmpty(selEffort, "medium"))
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						for _, ef := range []struct{ id, lbl string }{
							{"low", "低"},
							{"medium", "中"},
							{"high", "高"},
							{"xhigh", "极高"},
						} {
							ef := ef
							isSel := strings.EqualFold(selEffort, ef.id)
							ch := ui.Row().Key("mob-ho-ef-"+ef.id).
								Style(style.Grow(1), style.Height(36), style.Radius(9), style.Background(mobTernaryColor(isSel, p.OrangeSoft, p.WellBg)), style.BorderWidth(1), style.BorderColor(mobTernaryColor(isSel, p.Orange, p.Border)), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Label("思考强度 " + ef.lbl)
							ch.Children(func() {
								ui.Text(ef.lbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(mobTernaryColor(isSel, p.Orange, p.Ink)), style.SingleLine(true))
							})
							ch.OnClick(func() {
								if !busy {
									m.triggerHaptic()
									m.mu.Lock()
									ext.handoffEffort = ef.id
									m.mu.Unlock()
									m.notifySheet()
								}
							})
						}
					})
				}

				// Options
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
					optBtn := func(key, lbl string, active bool, onTap func()) {
						b := ui.Row().Key(key).
							Style(style.Grow(1), style.Height(38), style.Padding(0, 10), style.Radius(9), style.Background(mobTernaryColor(active, p.OrangeSoft, p.WellBg)), style.BorderWidth(1), style.BorderColor(mobTernaryColor(active, p.Orange, p.Border)), style.Justify(style.Center), style.Align(style.Center), style.Gap(5), style.Cursor(style.CursorPointer)).
							Label(lbl)
						b.Children(func() {
							ui.Text(mobTernary(active, "✓ ", "")+lbl).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(mobTernaryColor(active, p.Orange, p.Muted)), style.SingleLine(true))
						})
						b.OnClick(func() {
							if !busy {
								m.triggerHaptic()
								onTap()
							}
						})
					}
					optBtn("mob-ho-archive", "归档源会话", archiveSrc, func() {
						m.mu.Lock()
						ext.handoffArchiveSource = !ext.handoffArchiveSource
						m.mu.Unlock()
						m.notifySheet()
					})
					optBtn("mob-ho-scheds", "迁移定时任务", migrateScheds, func() {
						m.mu.Lock()
						ext.handoffMigrateScheds = !ext.handoffMigrateScheds
						m.mu.Unlock()
						m.notifySheet()
					})
				})
			}

			// Submit / Cancel button row
			if busy {
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Row().Style(style.Grow(1), style.Height(44), style.Padding(0, 12), style.Radius(11), style.Background(p.CardActive), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 15)
						ui.Text("正在提炼上下文并交接（最长 120s）…").Style(style.FontSize(12.5), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
					})
					cBtn := ui.Row().Key("mob-ho-cancel").
						Style(style.Height(44), style.Padding(0, 14), style.Radius(11), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
						Label("取消交接")
					cBtn.Children(func() {
						ui.Text(mobTernary(cancelling, "取消中…", "取消交接")).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(p.Red), style.SingleLine(true))
					})
					cBtn.OnClick(func() {
						if !cancelling {
							m.cancelMobileHandoffAsync()
						}
					})
				})
			} else {
				canRun := sourceIdle && selectedTarget != nil
				goBtn := ui.Row().Key("mob-ho-submit").
					Style(
						style.Width(style.Percent(100)), style.Height(44), style.Radius(11),
						style.Background(mobTernaryColor(canRun, p.Orange, p.SubmitDisabled)),
						style.Justify(style.Center), style.Align(style.Center), style.Gap(6),
						style.Cursor(style.CursorPointer),
					).
					Label("开始交接会话")
				goBtn.Children(func() {
					fg := mobTernaryColor(canRun, style.Hex("#FFFFFF"), p.Subtle)
					mobSVGIcon("handoff", 15, fg)
					ui.Text("开始交接会话").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(fg), style.SingleLine(true))
				})
				if canRun {
					goBtn.OnClick(func() {
						m.triggerHaptic()
						m.handoffMobileSessionAsync(snap, *selectedTarget)
					})
				}
			}
		})
	})
}

// --- Session Sheet 14: 终止全部任务二次确认 (P1-13) ---

func (m *MobileApp) renderConfirmStopAllSheetBody(p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(p, "stop", "终止全部任务")

	ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(6), style.Radius(12), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
			ui.Text("确认立即终止当前会话的所有运行中任务？").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Red))
			ui.Text("将向智能体发送停止信号，正在执行的命令、工具调用与回复流会立即中断。").Style(style.FontSize(12), style.TextColor(p.Ink))
		})
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			cancelBtn := ui.Row().Key("mob-stopall-cancel").
				Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
				Label("取消")
			cancelBtn.Children(func() {
				ui.Text("取消").Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
			})
			cancelBtn.OnClick(func() {
				m.closeActiveSessionSheet()
			})

			confirmBtn := ui.Row().Key("mob-stopall-confirm").
				Style(style.Grow(1), style.Height(44), style.Radius(11), style.Background(p.Red), style.Justify(style.Center), style.Align(style.Center), style.Gap(6), style.Cursor(style.CursorPointer)).
				Label("确认终止全部任务")
			confirmBtn.Children(func() {
				mobSVGIcon("stop", 14, style.Hex("#FFFFFF"))
				ui.Text("确认终止").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
			})
			confirmBtn.OnClick(func() {
				m.closeActiveSessionSheet()
				m.stopActiveSession(snap)
			})
		})
	})
}

// =============================================================================
// 4. Action & Async Loader Helpers (Wave 4 Complete Interactive Implementations)
// =============================================================================

func (m *MobileApp) cycleMobileThemeMode() {
	switch m.themeMode {
	case "", "auto":
		m.SetThemePreference("light", false)
		m.pushToast("已切换至浅色主题", state.ToastInfo)
	case "light":
		m.SetThemePreference("dark", m.oledDark)
		m.pushToast("已切换至深色主题", state.ToastInfo)
	default:
		m.SetThemePreference("auto", false)
		m.pushToast("主题已跟随系统外观", state.ToastInfo)
	}
	m.notifySheet()
}

// sendQuickPrompt sends a quick action prompt ("继续" / "总结进展") directly via
// API without overwriting or clearing the user's composer draft or staged attachments (P1-13).
func (m *MobileApp) sendQuickPrompt(snap *mobileSnap, prompt string) {
	text := strings.TrimSpace(prompt)
	if text == "" || snap == nil || !snap.HasSession {
		return
	}
	if mobSessionIsReadOnlyOrArchived(snap.Session) {
		m.pushToast("当前会话为只读或已归档状态，无法发送指令", state.ToastWarning)
		return
	}
	agentID := mobNonEmpty(snap.Session.AgentID, snap.Agent.ID)
	sessionID := snap.Session.ID
	if agentID == "" || sessionID == "" {
		return
	}
	m.triggerHaptic()

	enqueue := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	var tempQueueID, localMsgID string
	key := api.ScopeKey(agentID, sessionID)
	if m.store != nil {
		nowStr := time.Now().UTC().Format(time.RFC3339)
		if enqueue {
			tempQueueID = fmt.Sprintf("mob-qp-q-%d", time.Now().UnixNano())
			m.store.UpsertCommand(api.Command{
				ID:        tempQueueID,
				SessionID: sessionID,
				AgentID:   agentID,
				Action:    "enqueue",
				State:     "queued",
				Text:      text,
				CreatedAt: nowStr,
			})
			m.pushToast("已将快捷指令加入发送队列", state.ToastSuccess)
		} else {
			localMsgID = fmt.Sprintf("optimistic-mob-qp-%d", time.Now().UnixNano())
			m.store.Update(func(st *state.State) {
				st.Messages[key] = append(st.Messages[key], api.Message{
					ID:        localMsgID,
					SessionID: sessionID,
					AgentID:   agentID,
					Role:      "user",
					Kind:      "message",
					Text:      text,
					CreatedAt: nowStr,
				})
			})
			m.scrollChatToEnd()
		}
	}
	m.notifyChatUI()

	cl := m.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd, err := cl.SendMessage(ctx, api.SendMessageRequest{
			SessionID: sessionID,
			AgentID:   agentID,
			Text:      text,
			Enqueue:   enqueue,
		})
		if err != nil {
			// Roll back ONLY the optimistic quick-prompt entry; never touch composer draft!
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					if localMsgID != "" {
						msgs := st.Messages[key]
						filtered := msgs[:0]
						for _, msg := range msgs {
							if msg.ID != localMsgID {
								filtered = append(filtered, msg)
							}
						}
						st.Messages[key] = filtered
					}
					if tempQueueID != "" {
						cmds := st.Commands[key]
						filtered := cmds[:0]
						for _, c := range cmds {
							if c.ID != tempQueueID {
								filtered = append(filtered, c)
							}
						}
						st.Commands[key] = filtered
					}
				})
			}
			m.pushToast("发送快捷指令失败："+err.Error(), state.ToastError)
			m.notifyChatUI()
			return
		}
		if enqueue && m.store != nil && cmd.ID != "" {
			m.store.Update(func(st *state.State) {
				cmds := st.Commands[key]
				filtered := cmds[:0]
				for _, c := range cmds {
					if c.ID != tempQueueID {
						filtered = append(filtered, c)
					}
				}
				st.Commands[key] = filtered
			})
			m.store.UpsertCommand(cmd)
		}
		m.notifyChatUI()
	}()
}

func (m *MobileApp) copyActiveSessionID(snap *mobileSnap) {
	if snap == nil || !snap.HasSession || snap.Session.ID == "" {
		return
	}
	m.copyToClipboard(snap.Session.ID)
	m.pushToast("已复制会话 ID："+snap.Session.ID, state.ToastSuccess)
}

func (m *MobileApp) commitRenameActiveSession(snap *mobileSnap, title string) {
	title = strings.TrimSpace(title)
	if title == "" || snap == nil || !snap.HasSession {
		return
	}
	key := snap.ActiveSessionKey
	prevTitle := snap.Session.Title
	if m.store != nil && key != "" {
		m.store.Update(func(st *state.State) {
			if s, ok := st.Sessions[key]; ok {
				prevTitle = s.Title
				s.Title = title
				st.Sessions[key] = s
			}
		})
	}
	m.activeSessionSheet = ""
	m.triggerHaptic()
	m.notifySheet()
	m.Invalidate()

	cl := m.Client()
	if cl == nil {
		m.pushToast("已重命名为："+title, state.ToastSuccess)
		return
	}
	aid, sid := snap.Session.AgentID, snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if updated, err := cl.RenameSession(ctx, sid, aid, title); err != nil {
			// P1-16: Roll back optimistic session title on API failure.
			if m.store != nil && key != "" {
				m.store.Update(func(st *state.State) {
					if s, ok := st.Sessions[key]; ok && s.Title == title {
						s.Title = prevTitle
						st.Sessions[key] = s
					}
				})
			}
			m.pushToast("同步重命名失败，已恢复原标题："+err.Error(), state.ToastError)
			m.Invalidate()
		} else {
			if m.store != nil && key != "" && updated.ID != "" {
				m.store.Update(func(st *state.State) {
					if s, ok := st.Sessions[key]; ok {
						if updated.Title != "" {
							s.Title = updated.Title
						}
						st.Sessions[key] = s
					}
				})
			}
			m.pushToast("已重命名为："+title, state.ToastSuccess)
		}
	}()
}

// --- Integrations (P1-1 Apps Nav) ---

func (m *MobileApp) loadMobileIntegrationsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, err := cl.ListIntegrations(ctx)
		if err != nil {
			return
		}
		m.mu.Lock()
		ext.appsIntegrations = items
		ext.appsIntLoaded = true
		m.mu.Unlock()
		m.notifySheet()
	}()
}

// --- Plugins & Extensions (P0-5 + P0-8) ---

func mobBuiltinMobilePlugins() []api.PluginSummary {
	return []api.PluginSummary{
		{ID: "workspace-noosphere", Name: "识海工作台", Description: "个人认知档案、意图捕获、知识库与识海对话", Source: "builtin"},
		{ID: "workspace-noosphere-avatar", Name: "识海化身", Description: "识海双工语音与数字化身交互空间", Source: "builtin"},
		{ID: "workspace-meetings", Name: "会议录音与纪要", Description: "会议转写、智能纪要与行动项追踪", Source: "builtin"},
		{ID: "workspace-digest", Name: "每日复盘", Description: "会话复盘、进展日报与决策沉淀", Source: "builtin"},
		{ID: "workspace-groups", Name: "多 Agent 群聊", Description: "多智能体协作群组讨论与分工", Source: "builtin"},
		{ID: "workspace-learning-radar", Name: "成长雷达", Description: "能力成长轨迹、学习洞察与技能盲区", Source: "builtin"},
		{ID: "workspace-analytics-gateway", Name: "用量统计与模型网关", Description: "Token 成本统计、模型网关配置与多端同步", Source: "builtin"},
		{ID: "workspace-agent-accounts", Name: "多账号与配额", Description: "Agent 凭据账号切换与额度监控", Source: "builtin"},
		{ID: "workspace-backups", Name: "备份与同步", Description: "工作区数据备份与恢复管理", Source: "builtin"},
		{ID: "workspace-collab-stage", Name: "工位大厅", Description: "协作工位总览与运行态舞台", Source: "builtin"},
		{ID: "code-checkpoints", Name: "代码检查点", Description: "按轮次自动/手动快照、Diff 对比与安全回滚", Source: "builtin"},
		{ID: "blackboard-viewer", Name: "会话黑板", Description: "会话级共享键值存储与跨 Agent 协作黑板", Source: "builtin"},
		{ID: "browser-mirror-viewer", Name: "浏览器镜像", Description: "远端浏览器实时画面预览与交互操控", Source: "builtin"},
		{ID: "sidebar-integrations", Name: "自定义集成入口", Description: "在工作台导航中展示自定义链接与外部工具", Source: "builtin"},
		{ID: "voice-input", Name: "语音输入", Description: "移动端语音听写与实时转录", Source: "builtin"},
		{ID: "voice-tts", Name: "语音播报 (TTS)", Description: "助手回复语音朗读能力", Source: "builtin"},
	}
}

func mobMergeMobilePlugins(extensions []api.PluginSummary, settings api.PluginSettingsView) []api.PluginSummary {
	seen := make(map[string]bool, len(extensions)+16)
	out := make([]api.PluginSummary, 0, len(extensions)+16)

	for _, b := range mobBuiltinMobilePlugins() {
		b.Source = "builtin"
		b.Enabled = state.IsPluginEnabledInMap(settings.Enabled, b.ID)
		seen[b.ID] = true
		out = append(out, b)
	}
	for _, ex := range extensions {
		if ex.ID == "" {
			continue
		}
		if seen[ex.ID] {
			// Update existing builtin entry with server metadata if returned
			for i := range out {
				if out[i].ID == ex.ID {
					if ex.Name != "" {
						out[i].Name = ex.Name
					}
					if ex.Description != "" {
						out[i].Description = ex.Description
					}
					if ex.Contributes != nil {
						out[i].Contributes = ex.Contributes
					}
					if flag, ok := settings.Enabled[ex.ID]; ok {
						out[i].Enabled = flag
					} else {
						out[i].Enabled = ex.Enabled
					}
					break
				}
			}
			continue
		}
		if ex.Source == "" {
			ex.Source = "extension"
		}
		seen[ex.ID] = true
		out = append(out, ex)
	}
	return out
}

func (m *MobileApp) loadMobilePluginsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	m.pluginsLoading = true
	m.pluginsErr = ""
	m.mu.Unlock()
	m.notifySheet()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var (
			wg      sync.WaitGroup
			exts    []api.PluginSummary
			extErr  error
			plugCfg api.PluginSettingsView
			cfgErr  error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			exts, extErr = cl.ListExtensions(ctx)
		}()
		go func() {
			defer wg.Done()
			plugCfg, cfgErr = cl.GetPluginSettings(ctx)
		}()
		wg.Wait()

		// Preserve existing store plugin toggles if /api/v1/plugins/settings failed
		// so a transient settings fetch error never wipes user-enabled built-in plugins.
		if cfgErr != nil && m.store != nil {
			m.store.Read(func(st *state.State) {
				if len(st.EnabledPlugins) > 0 {
					fallback := make(map[string]bool, len(st.EnabledPlugins))
					for k, v := range st.EnabledPlugins {
						fallback[k] = v
					}
					plugCfg.Enabled = fallback
				}
			})
		}
		merged := mobMergeMobilePlugins(exts, plugCfg)
		m.mu.Lock()
		m.pluginsLoading = false
		m.pluginsLoaded = true
		if cfgErr == nil {
			ext.pluginSettings = plugCfg
		}
		if extErr == nil || cfgErr == nil {
			m.plugins = merged
		}
		if extErr != nil && cfgErr != nil {
			m.pluginsErr = extErr.Error()
		} else if extErr != nil {
			m.pluginsErr = "扩展列表读取部分失败：" + extErr.Error()
		} else if cfgErr != nil {
			m.pluginsErr = "内置插件配置读取失败：" + cfgErr.Error()
		}
		m.mu.Unlock()

		if m.store != nil {
			if len(merged) > 0 {
				m.store.SetPluginCatalog(merged)
			}
			if cfgErr == nil && len(plugCfg.Enabled) > 0 {
				m.store.SetEnabledPlugins(plugCfg.Enabled)
			}
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) setLocalPluginEnabled(pluginID string, enabled bool) {
	m.mu.Lock()
	for i := range m.plugins {
		if m.plugins[i].ID == pluginID {
			m.plugins[i].Enabled = enabled
		}
	}
	m.mu.Unlock()
	if m.store != nil {
		m.store.SetPluginEnabled(pluginID, enabled)
	}
}

func (m *MobileApp) toggleMobilePluginAsync(pluginID string, isBuiltin bool, enabled bool) {
	cl := m.Client()
	if cl == nil || pluginID == "" {
		return
	}
	ext := m.menusExt()
	prevEnabled := !enabled
	pluginName := pluginID
	m.mu.Lock()
	for i := range m.plugins {
		if m.plugins[i].ID == pluginID {
			prevEnabled = m.plugins[i].Enabled
			pluginName = mobNonEmpty(m.plugins[i].Name, pluginID)
			m.plugins[i].Enabled = enabled
			break
		}
	}
	ext.pluginBusyID = pluginID
	if !enabled && ext.pluginPendingPermID == pluginID {
		ext.pluginPendingPermID = ""
		ext.pluginPendingPerms = nil
		ext.pluginPendingPermDetail = ""
	}
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		if isBuiltin {
			view, err := cl.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Enabled: map[string]bool{pluginID: enabled},
			})
			m.mu.Lock()
			if ext.pluginBusyID == pluginID {
				ext.pluginBusyID = ""
			}
			if err == nil {
				ext.pluginSettings = view
			}
			m.mu.Unlock()
			if err != nil {
				m.setLocalPluginEnabled(pluginID, prevEnabled)
				m.pushToast("更新内置插件失败："+err.Error(), state.ToastError)
			} else {
				m.setLocalPluginEnabled(pluginID, enabled)
				if m.store != nil && len(view.Enabled) > 0 {
					m.store.SetEnabledPlugins(view.Enabled)
				}
				if enabled {
					m.pushToast("已启用 "+pluginName, state.ToastSuccess)
				} else {
					m.pushToast("已停用 "+pluginName, state.ToastInfo)
				}
			}
			m.notifySheet()
			return
		}

		res, err := cl.SetExtensionEnabled(ctx, pluginID, enabled, nil)
		m.mu.Lock()
		if ext.pluginBusyID == pluginID {
			ext.pluginBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.setLocalPluginEnabled(pluginID, prevEnabled)
			m.pushToast("更新插件状态失败："+err.Error(), state.ToastError)
			m.notifySheet()
			return
		}
		// P0-5: Handle HTTP 409 permission_consent_required — NEVER report enabled!
		if res.RequiresPermissionGrant {
			m.setLocalPluginEnabled(pluginID, false)
			m.mu.Lock()
			ext.pluginPendingPermID = pluginID
			ext.pluginPendingPermName = pluginName
			ext.pluginPendingPerms = append([]string(nil), res.PendingPermissions...)
			ext.pluginPendingPermDetail = res.Detail
			m.mu.Unlock()
			m.pushToast("扩展「"+pluginName+"」需要确认权限后才能启用", state.ToastWarning)
			m.notifySheet()
			return
		}
		actualEnabled := enabled
		if res.Item != nil {
			actualEnabled = res.Item.Enabled
		}
		m.setLocalPluginEnabled(pluginID, actualEnabled)
		if actualEnabled {
			m.pushToast("已启用插件 "+pluginName, state.ToastSuccess)
		} else {
			m.pushToast("已停用插件 "+pluginName, state.ToastInfo)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) grantAndEnableMobilePluginAsync(pluginID string, perms []string) {
	cl := m.Client()
	if cl == nil || pluginID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.pluginBusyID = pluginID
	pluginName := mobNonEmpty(ext.pluginPendingPermName, pluginID)
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		grant := append([]string(nil), perms...)
		if len(grant) == 0 {
			grant = []string{"*"}
		}
		res, err := cl.SetExtensionEnabled(ctx, pluginID, true, grant)
		m.mu.Lock()
		if ext.pluginBusyID == pluginID {
			ext.pluginBusyID = ""
		}
		if err == nil && !res.RequiresPermissionGrant {
			ext.pluginPendingPermID = ""
			ext.pluginPendingPermName = ""
			ext.pluginPendingPerms = nil
			ext.pluginPendingPermDetail = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.setLocalPluginEnabled(pluginID, false)
			m.pushToast("授权启用插件失败："+err.Error(), state.ToastError)
		} else if res.RequiresPermissionGrant {
			m.setLocalPluginEnabled(pluginID, false)
			m.mu.Lock()
			ext.pluginPendingPerms = append([]string(nil), res.PendingPermissions...)
			ext.pluginPendingPermDetail = res.Detail
			m.mu.Unlock()
			m.pushToast("仍有未授予的权限，请确认后重试", state.ToastWarning)
		} else {
			m.setLocalPluginEnabled(pluginID, true)
			m.pushToast("已授权并启用插件 "+pluginName, state.ToastSuccess)
		}
		m.notifySheet()
	}()
}

// --- Desktop QR Login & Native Camera Scanner (P0-1) ---

type mobParsedQRPayload struct {
	Kind       string // "qr-login" | "deeplink"
	ID         string
	ScanSecret string
	Raw        string
}

func isLowerOrUpperHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func (m *MobileApp) parseMobileQRPayload(raw string) (mobParsedQRPayload, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return mobParsedQRPayload{}, errors.New("请扫描二维码或粘贴电脑端授权链接")
	}
	low := strings.ToLower(raw)
	if strings.HasPrefix(low, "astrorder://") {
		return mobParsedQRPayload{Kind: "deeplink", Raw: raw}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return mobParsedQRPayload{}, errors.New("无法识别的二维码链接，请扫描星序 /auth/qr 或 astrorder:// 二维码")
	}
	if u.Query().Get("token") != "" {
		return mobParsedQRPayload{}, errors.New("安全拦截：二维码链接不允许携带 ?token= 明文参数")
	}
	cleanPath := strings.TrimSuffix(u.Path, "/")
	if cleanPath != "/auth/qr" && cleanPath != "/auth/qr/scan" {
		return mobParsedQRPayload{}, errors.New("不是有效的电脑端登录二维码（路径需为 /auth/qr）")
	}
	// Check same origin when server base URL is configured
	if m != nil && !m.IsSameOriginServerURL(raw) {
		m.mu.RLock()
		hasBase := strings.TrimSpace(m.cfg.ActiveURL) != ""
		m.mu.RUnlock()
		if !hasBase && m.Client() != nil {
			base, _ := m.Client().Endpoint()
			hasBase = strings.TrimSpace(base) != ""
		}
		if hasBase {
			return mobParsedQRPayload{}, errors.New("二维码服务器地址与当前已连接服务器不一致，请先切换对应服务器")
		}
	}
	fragParams, err := url.ParseQuery(strings.TrimPrefix(u.Fragment, "#"))
	if err != nil {
		return mobParsedQRPayload{}, errors.New("二维码载荷格式损坏")
	}
	id := strings.ToLower(strings.TrimSpace(fragParams.Get("id")))
	secret := strings.ToLower(strings.TrimSpace(fragParams.Get("scan_secret")))
	if id == "" || secret == "" {
		// Fallback to query params only if fragment omitted
		id = strings.ToLower(strings.TrimSpace(u.Query().Get("id")))
		secret = strings.ToLower(strings.TrimSpace(u.Query().Get("scan_secret")))
	}
	if !isLowerOrUpperHex64(id) || !isLowerOrUpperHex64(secret) {
		return mobParsedQRPayload{}, errors.New("二维码缺少合法的 64 位 id 或 scan_secret 参数")
	}
	return mobParsedQRPayload{
		Kind:       "qr-login",
		ID:         id,
		ScanSecret: secret,
		Raw:        raw,
	}, nil
}

func (m *MobileApp) resetMobileQRState() {
	m.destroyMobileQRCamera()
	ext := m.menusExt()
	m.mu.Lock()
	ext.qrStep = ""
	ext.qrParsedID = ""
	ext.qrParsedSecret = ""
	ext.qrRawURL = ""
	ext.qrInspect = nil
	ext.qrErr = ""
	ext.qrStatusMsg = ""
	ext.qrCameraErr = ""
	m.mu.Unlock()
}

func (m *MobileApp) startMobileQRCamera() {
	ext := m.menusExt()
	m.mu.RLock()
	win := m.win
	m.mu.RUnlock()
	if win == nil {
		m.mu.Lock()
		ext.qrCameraErr = "当前环境无原生窗口，无法启动相机取景，请使用下方链接粘贴兜底。"
		m.mu.Unlock()
		m.notifySheet()
		return
	}
	m.destroyMobileQRCamera()
	cam, err := camera.New(win, camera.Options{
		Front: false,
		OnCode: func(code camera.Code) {
			raw := strings.TrimSpace(code.Text)
			if raw == "" {
				return
			}
			m.destroyMobileQRCamera()
			if m.qrInputDraftSig != nil {
				m.qrInputDraftSig.Set(raw)
			}
			m.submitMobileQRPayload(raw)
		},
	})
	if err != nil {
		m.mu.Lock()
		ext.qrCameraActive = false
		ext.qrCameraErr = "原生相机不可用（可改用下方粘贴二维码链接）：" + err.Error()
		m.mu.Unlock()
		m.notifySheet()
		return
	}
	m.mu.Lock()
	ext.qrCam = cam
	ext.qrCameraActive = true
	ext.qrCameraErr = ""
	ext.qrErr = ""
	m.mu.Unlock()
	m.notifySheet()
}

func (m *MobileApp) submitMobileQRPayload(raw string) {
	ext := m.menusExt()
	parsed, err := m.parseMobileQRPayload(raw)
	if err != nil {
		m.mu.Lock()
		ext.qrErr = err.Error()
		ext.qrStatusMsg = ""
		m.mu.Unlock()
		m.pushToast(err.Error(), state.ToastError)
		m.notifySheet()
		return
	}
	if parsed.Kind == "deeplink" {
		m.destroyMobileQRCamera()
		m.activeSessionSheet = ""
		if m.qrInputDraftSig != nil {
			m.qrInputDraftSig.Set("")
		}
		m.HandleOpenURL(parsed.Raw)
		m.notifySheet()
		return
	}

	cl := m.Client()
	if cl == nil {
		m.mu.Lock()
		ext.qrErr = "当前尚未连接服务器，无法完成电脑端扫码授权"
		m.mu.Unlock()
		m.notifySheet()
		return
	}

	m.destroyMobileQRCamera()
	m.mu.Lock()
	ext.qrStep = "inspecting"
	ext.qrParsedID = parsed.ID
	ext.qrParsedSecret = parsed.ScanSecret
	ext.qrRawURL = parsed.Raw
	ext.qrInspect = nil
	ext.qrErr = ""
	ext.qrStatusMsg = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		info, iErr := cl.InspectQRLogin(ctx, parsed.ID, parsed.ScanSecret)
		m.mu.Lock()
		if iErr != nil {
			ext.qrStep = ""
			ext.qrErr = "校验二维码失败：" + iErr.Error()
		} else {
			cp := info
			ext.qrInspect = &cp
			ext.qrStep = "confirm"
			ext.qrErr = ""
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) decideMobileQRLoginAsync(decision string) {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	id := ext.qrParsedID
	secret := ext.qrParsedSecret
	if id == "" || secret == "" {
		m.mu.Unlock()
		return
	}
	ext.qrStep = "submitting"
	ext.qrErr = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		st, err := cl.ApproveQRLogin(ctx, id, secret, decision)
		m.mu.Lock()
		if err != nil {
			ext.qrStep = "confirm"
			ext.qrErr = "提交授权失败：" + err.Error()
		} else {
			ext.qrStep = "done"
			ext.qrInspect = nil
			ext.qrParsedID = ""
			ext.qrParsedSecret = ""
			if decision == "approve" {
				ext.qrStatusMsg = "已授权电脑端登录（状态：" + mobNonEmpty(st, "approved") + "）"
			} else {
				ext.qrStatusMsg = "已拒绝本次电脑端登录请求"
			}
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("电脑端扫码授权失败："+err.Error(), state.ToastError)
		} else if decision == "approve" {
			m.postMenusSignal(func() {
				if m.qrInputDraftSig != nil {
					m.qrInputDraftSig.Set("")
				}
			})
			m.pushToast("电脑端扫码登录已授权", state.ToastSuccess)
		} else {
			m.pushToast("已拒绝电脑端登录请求", state.ToastInfo)
		}
		m.notifySheet()
	}()
}

// --- Kernels Management (P1-2: AGENTS.md Compliant — Controlled App Restart Only) ---

func (m *MobileApp) loadMobileKernelsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.kernelsLoading = true
	m.kernelsErr = ""
	m.mu.Unlock()
	m.notifySheet()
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
		m.notifySheet()
	}()
}

func (m *MobileApp) restartMobileAppKernelAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.kernelOpTarget = "app"
	ext.kernelOpAction = "restart"
	ext.kernelOpErr = ""
	ext.kernelOpMsg = "正在发起大内核 (app-server) 受控重启…"
	ext.kernelOpID = "pending"
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		// STRICT AGENTS.md boundary: target is ALWAYS "app", NEVER "daemon".
		res, err := cl.StartKernelOperation(ctx, "app", "restart", true)
		if err != nil {
			m.mu.Lock()
			ext.kernelOpID = ""
			ext.kernelOpMsg = ""
			ext.kernelOpErr = "启动大内核重启失败：" + err.Error()
			m.mu.Unlock()
			m.pushToast("大内核重启失败："+err.Error(), state.ToastError)
			m.notifySheet()
			return
		}
		opID := mobNonEmpty(mobAnyStr(res["operation_id"]), mobAnyStr(res["id"]))
		m.mu.Lock()
		ext.kernelOpID = opID
		ext.kernelOpMsg = "大内核重启任务已受理，正在等待恢复…"
		m.mu.Unlock()
		m.notifySheet()

		if opID != "" {
			for attempt := 0; attempt < 10; attempt++ {
				time.Sleep(1500 * time.Millisecond)
				pCtx, pCancel := context.WithTimeout(context.Background(), 6*time.Second)
				opRes, pErr := cl.GetKernelOperation(pCtx, opID)
				pCancel()
				if pErr != nil {
					continue
				}
				st := strings.ToLower(mobNonEmpty(mobAnyStr(opRes["status"]), mobAnyStr(opRes["state"])))
				if st == "succeeded" || st == "completed" || st == "done" {
					m.mu.Lock()
					ext.kernelOpID = ""
					ext.kernelOpMsg = "大内核受控重启完成"
					m.mu.Unlock()
					m.pushToast("大内核重启完成", state.ToastSuccess)
					m.loadMobileKernelsAsync()
					return
				}
				if st == "failed" || st == "error" {
					m.mu.Lock()
					ext.kernelOpID = ""
					ext.kernelOpMsg = ""
					ext.kernelOpErr = mobNonEmpty(mobAnyStr(opRes["error"]), "大内核重启失败")
					m.mu.Unlock()
					m.notifySheet()
					return
				}
			}
		}
		m.mu.Lock()
		ext.kernelOpID = ""
		ext.kernelOpMsg = "已触发大内核重启，可点击刷新确认最新状态"
		m.mu.Unlock()
		m.loadMobileKernelsAsync()
	}()
}

// --- Connections & Model Gateway (P1-5) ---

func (m *MobileApp) loadMobileConnectionsAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	m.mu.Lock()
	m.connectionsLoading = true
	m.connectionsErr = ""
	m.mu.Unlock()
	m.notifySheet()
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
		m.notifySheet()
	}()
}

func (m *MobileApp) discoverMobileEnvironmentAsync(envID, label string) {
	cl := m.Client()
	if cl == nil || envID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.connBusyID = envID
	ext.connActionErr = ""
	ext.connActionMsg = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := cl.DiscoverEnvironment(ctx, envID)
		m.mu.Lock()
		if ext.connBusyID == envID {
			ext.connBusyID = ""
		}
		if err != nil {
			ext.connActionErr = fmt.Sprintf("探测「%s」失败：%s", label, err.Error())
		} else {
			ext.connActionMsg = fmt.Sprintf("已完成「%s」环境探测", label)
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("探测失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已完成环境探测："+label, state.ToastSuccess)
			m.loadMobileConnectionsAsync()
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) sshConnectionActionAsync(connID, label, action string) {
	cl := m.Client()
	if cl == nil || connID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.connBusyID = connID
	ext.connActionErr = ""
	ext.connActionMsg = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var err error
		var okMsg string
		switch action {
		case "connect":
			_, err = cl.ConnectSSHConnection(ctx, connID)
			okMsg = "已连接 SSH：" + label
		case "disconnect":
			_, err = cl.DisconnectSSHConnection(ctx, connID)
			okMsg = "已断开 SSH：" + label
		case "test":
			_, err = cl.TestSSHConnection(ctx, connID, nil)
			okMsg = "SSH 连通性测试通过：" + label
		}
		m.mu.Lock()
		if ext.connBusyID == connID {
			ext.connBusyID = ""
		}
		if err != nil {
			ext.connActionErr = fmt.Sprintf("%s 失败：%s", label, err.Error())
		} else {
			ext.connActionMsg = okMsg
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast(err.Error(), state.ToastError)
		} else {
			m.pushToast(okMsg, state.ToastSuccess)
			if action == "connect" || action == "disconnect" {
				m.loadMobileConnectionsAsync()
			}
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) loadMobileGatewayAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	m.gatewayLoading = true
	m.gatewayErr = ""
	m.mu.Unlock()
	m.notifySheet()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := cl.GetAnalyticsConfig(ctx)
		targets, _ := cl.GetModelSyncTargets(ctx)
		jobs, _ := cl.ListModelSyncJobs(ctx)

		m.mu.Lock()
		m.gatewayLoading = false
		if err == nil {
			cp := res
			m.gatewayCfg = &cp
			if res.GatewayType != "" {
				ext.gwType = res.GatewayType
			}
			ext.gwHydratedVer++
		} else {
			m.gatewayErr = err.Error()
		}
		if len(targets) > 0 {
			ext.gwTargets = targets
		}
		if len(jobs) > 0 {
			ext.gwJobs = jobs
		}
		m.mu.Unlock()

		if err == nil {
			infURL := res.InferenceURL
			mgmtURL := res.ManagementURL
			m.postMenusSignal(func() {
				if ext.gwInfURLSig != nil {
					ext.gwInfURLSig.Set(infURL)
				}
				if ext.gwMgmtURLSig != nil {
					ext.gwMgmtURLSig.Set(mgmtURL)
				}
			})
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) saveMobileGatewayConfigAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	infURL := strings.TrimSpace(ext.gwInfURLSig.Peek())
	mgmtURL := strings.TrimSpace(ext.gwMgmtURLSig.Peek())
	apiKey := strings.TrimSpace(ext.gwAPIKeySig.Peek())
	mgmtKey := strings.TrimSpace(ext.gwMgmtKeySig.Peek())
	m.mu.Lock()
	gwType := mobNonEmpty(ext.gwType, "opencodex")
	ext.gwSaving = true
	ext.gwMsg = ""
	ext.gwActionErr = ""
	m.mu.Unlock()
	m.notifySheet()

	payload := map[string]any{
		"gateway_type":   gwType,
		"inference_url":  infURL,
		"management_url": mgmtURL,
	}
	if apiKey != "" {
		payload["api_key"] = apiKey
	}
	if mgmtKey != "" {
		payload["management_key"] = mgmtKey
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		updated, err := cl.UpdateAnalyticsConfig(ctx, payload)
		m.mu.Lock()
		ext.gwSaving = false
		if err != nil {
			ext.gwActionErr = "保存网关配置失败：" + err.Error()
		} else {
			cp := updated
			m.gatewayCfg = &cp
			ext.gwMsg = "模型网关配置已保存"
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("保存网关配置失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				ext.gwAPIKeySig.Set("")
				ext.gwMgmtKeySig.Set("")
			})
			m.pushToast("模型网关配置已保存", state.ToastSuccess)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) triggerMobileModelSyncAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.gwSyncing = true
	ext.gwMsg = ""
	ext.gwActionErr = ""
	targets := append([]api.CapabilityTarget(nil), ext.gwTargets...)
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if len(targets) == 0 {
			if fetched, tErr := cl.GetModelSyncTargets(ctx); tErr == nil {
				targets = fetched
			}
		}
		sels := make([]api.ModelSyncSelection, 0, len(targets))
		for _, t := range targets {
			if t.ID != "" {
				sels = append(sels, api.ModelSyncSelection{
					TargetID: t.ID,
					Agents:   t.Agents,
				})
			}
		}
		job, err := cl.StartModelSync(ctx, sels)
		jobs, _ := cl.ListModelSyncJobs(ctx)
		m.mu.Lock()
		ext.gwSyncing = false
		if err != nil {
			ext.gwActionErr = "触发模型同步失败：" + err.Error()
		} else {
			ext.gwMsg = "已触发模型目录同步（任务 " + mobNonEmpty(job.ID, "running") + "）"
		}
		if len(jobs) > 0 {
			ext.gwJobs = jobs
		} else if err == nil && job.ID != "" {
			ext.gwJobs = append([]api.ModelSyncJob{job}, ext.gwJobs...)
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("触发模型同步失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已触发模型目录同步", state.ToastSuccess)
		}
		m.notifySheet()
	}()
}

// --- Swarm & Tasks (P1-6 Session Isolation + P1-8 Separate Errors & Queued Actions) ---

func (m *MobileApp) loadMobileSwarmAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	if m.swarmSessionKey != key {
		// P1-6: Clear stale cross-session cache immediately on session change.
		m.swarmDetail = nil
		m.swarmTasks = nil
		ext.swarmSelectedMember = ""
		ext.taskExpandedID = ""
	}
	m.swarmSessionKey = key
	m.swarmLoading = true
	m.swarmErr = ""
	ext.swarmDetailErr = ""
	ext.swarmTasksErr = ""
	m.mu.Unlock()
	m.notifySheet()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var (
			wg    sync.WaitGroup
			det   api.SessionSwarmDetail
			sErr  error
			tasks []api.Task
			tErr  error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			det, sErr = cl.GetSessionSwarmDetail(ctx, sid, aid)
		}()
		go func() {
			defer wg.Done()
			tasks, tErr = cl.ListTasks(ctx, sid, aid)
		}()
		wg.Wait()

		m.mu.Lock()
		if m.swarmSessionKey == key {
			m.swarmLoading = false
			if sErr == nil {
				cp := det
				m.swarmDetail = &cp
			} else {
				ext.swarmDetailErr = sErr.Error()
			}
			if tErr == nil {
				m.swarmTasks = tasks
				if ext.goalSessionKey == key {
					ext.goalTask = selectMobileSessionGoal(tasks)
				}
			} else {
				ext.swarmTasksErr = tErr.Error()
			}
			if sErr != nil && tErr != nil {
				m.swarmErr = sErr.Error()
			}
		}
		m.mu.Unlock()
		if tErr == nil && m.store != nil {
			m.store.Update(func(st *state.State) {
				if st.Tasks == nil {
					st.Tasks = make(map[string][]api.Task)
				}
				st.Tasks[key] = tasks
			})
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) queuedCommandActionAsync(snap *mobileSnap, cmd api.Command, action string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || cmd.ID == "" {
		return
	}
	ext := m.menusExt()
	aid := mobNonEmpty(cmd.AgentID, snap.Session.AgentID)
	sid := mobNonEmpty(cmd.SessionID, snap.Session.ID)
	m.mu.Lock()
	ext.taskBusyID = cmd.ID
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var err error
		if action == "send" {
			_, err = cl.SendQueuedCommand(ctx, cmd.ID, sid, aid)
		} else {
			err = cl.CancelCommand(ctx, cmd.ID, sid, aid)
		}
		m.mu.Lock()
		if ext.taskBusyID == cmd.ID {
			ext.taskBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("操作排队命令失败："+err.Error(), state.ToastError)
		} else {
			if action == "send" {
				m.pushToast("已立即发送排队命令", state.ToastSuccess)
			} else {
				m.pushToast("已取消排队命令", state.ToastInfo)
			}
			m.loadSessionDetails(ctx, cl, aid, sid)
		}
		m.notifySheet()
	}()
}

// --- Schedules (P1-6 + P1-8: Create / Toggle / RunNow / Delete) ---

func (m *MobileApp) loadMobileSchedulesAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	if m.schedSessionKey != key {
		m.sessionSchedules = nil
		ext.schedConfirmDelID = ""
		ext.schedNewOpen = false
	}
	m.schedSessionKey = key
	m.schedLoading = true
	m.schedErr = ""
	m.mu.Unlock()
	m.notifySheet()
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
		m.notifySheet()
	}()
}

func (m *MobileApp) createMobileScheduleAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	name := strings.TrimSpace(ext.schedNameSig.Peek())
	prompt := strings.TrimSpace(ext.schedPromptSig.Peek())
	expr := strings.TrimSpace(ext.schedCronSig.Peek())
	if prompt == "" {
		m.pushToast("请填写定时任务 Prompt 指令", state.ToastWarning)
		return
	}
	m.mu.Lock()
	kind := mobNonEmpty(ext.schedKind, "daily")
	ext.schedCreating = true
	m.mu.Unlock()
	m.notifySheet()

	enabled := true
	req := api.SessionScheduleInput{
		AgentID:      snap.Session.AgentID,
		Name:         name,
		Prompt:       prompt,
		Enabled:      &enabled,
		ScheduleKind: kind,
		WhenBusy:     "queue",
	}
	switch kind {
	case "daily":
		req.DailyTime = mobNonEmpty(expr, "09:00")
	case "interval":
		mins := 60
		if _, sErr := fmt.Sscanf(expr, "%d", &mins); sErr != nil || mins <= 0 {
			mins = 60
		}
		req.IntervalMinutes = mins
	default:
		req.CronExpr = mobNonEmpty(expr, "0 9 * * *")
	}

	sid := snap.Session.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		_, err := cl.CreateSessionSchedule(ctx, sid, req)
		m.mu.Lock()
		ext.schedCreating = false
		if err == nil {
			ext.schedNewOpen = false
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("创建定时任务失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				ext.schedNameSig.Set("")
				ext.schedPromptSig.Set("")
			})
			m.pushToast("已创建定时任务", state.ToastSuccess)
			m.loadMobileSchedulesAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) toggleMobileScheduleEnabledAsync(snap *mobileSnap, scheduleID string, enabled bool) {
	cl := m.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.schedBusyID = scheduleID
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		_, err := cl.UpdateSessionSchedule(ctx, scheduleID, api.SessionSchedulePatch{Enabled: &enabled})
		m.mu.Lock()
		if ext.schedBusyID == scheduleID {
			ext.schedBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("更新定时任务状态失败："+err.Error(), state.ToastError)
		} else {
			if enabled {
				m.pushToast("已启用定时任务", state.ToastSuccess)
			} else {
				m.pushToast("已暂停定时任务", state.ToastInfo)
			}
			m.loadMobileSchedulesAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) runMobileScheduleNow(snap *mobileSnap, scheduleID string) {
	cl := m.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	if ext.schedBusyID == scheduleID {
		m.mu.Unlock()
		return
	}
	ext.schedBusyID = scheduleID
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := cl.RunSessionScheduleNow(ctx, scheduleID)
		m.mu.Lock()
		if ext.schedBusyID == scheduleID {
			ext.schedBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("触发定时任务失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("定时任务已触发执行", state.ToastSuccess)
			m.loadMobileSchedulesAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) deleteMobileScheduleAsync(snap *mobileSnap, scheduleID string) {
	cl := m.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	ext := m.menusExt()
	m.mu.Lock()
	ext.schedBusyID = scheduleID
	ext.schedConfirmDelID = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := cl.DeleteSchedule(ctx, scheduleID)
		m.mu.Lock()
		if ext.schedBusyID == scheduleID {
			ext.schedBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("删除定时任务失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已删除定时任务", state.ToastSuccess)
			m.loadMobileSchedulesAsync(snap)
		}
		m.notifySheet()
	}()
}

// --- Session Goal Management (P1-7: Read Existing Goal + Per-Session Isolation + Engine Gate) ---

func selectMobileSessionGoal(tasks []api.Task) *api.Task {
	for i := len(tasks) - 1; i >= 0; i-- {
		tk := tasks[i]
		if tk.Status == "cancelled" {
			continue
		}
		if tk.Progress != nil && strings.EqualFold(mobAnyStr(tk.Progress["type"]), "goal") {
			cp := tk
			return &cp
		}
	}
	return nil
}

func mobGoalObjective(tk *api.Task) string {
	if tk == nil {
		return ""
	}
	if tk.Progress != nil {
		if obj := mobAnyStr(tk.Progress["objective"]); obj != "" {
			return obj
		}
		if obj := mobAnyStr(tk.Progress["goal"]); obj != "" {
			return obj
		}
	}
	return mobNonEmpty(tk.Title, tk.Command)
}

func mobGoalStatusLabel(tk *api.Task) string {
	if tk == nil {
		return ""
	}
	if tk.Progress != nil {
		if st := mobAnyStr(tk.Progress["goal_status"]); st != "" {
			return st
		}
		if st := mobAnyStr(tk.Progress["status"]); st != "" {
			return st
		}
	}
	return mobNonEmpty(tk.Status, "active")
}

func (m *MobileApp) hasMobileSessionGoal(snap *mobileSnap) bool {
	if snap == nil || !snap.HasSession {
		return false
	}
	ext := m.menusExt()
	m.mu.RLock()
	if ext.goalSessionKey == snap.ActiveSessionKey && ext.goalTask != nil {
		m.mu.RUnlock()
		return true
	}
	m.mu.RUnlock()
	if m.store != nil && snap.ActiveSessionKey != "" {
		found := false
		m.store.Read(func(st *state.State) {
			found = selectMobileSessionGoal(st.Tasks[snap.ActiveSessionKey]) != nil
		})
		return found
	}
	return false
}

func (m *MobileApp) loadMobileGoalAsync(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID

	var cachedGoal *api.Task
	if m.store != nil && key != "" {
		m.store.Read(func(st *state.State) {
			cachedGoal = selectMobileSessionGoal(st.Tasks[key])
		})
	}
	cl := m.Client()
	m.mu.Lock()
	if ext.goalSessionKey != key {
		ext.goalTask = cachedGoal
		ext.goalConfirmClear = false
		ext.goalErr = ""
	} else if cachedGoal != nil && ext.goalTask == nil {
		ext.goalTask = cachedGoal
	}
	ext.goalSessionKey = key
	if cl == nil {
		ext.goalLoading = false
		m.mu.Unlock()
		m.notifySheet()
		return
	}
	ext.goalLoading = true
	ext.goalErr = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		tasks, err := cl.ListTasks(ctx, sid, aid)
		m.mu.Lock()
		if ext.goalSessionKey == key {
			ext.goalLoading = false
			if err == nil {
				ext.goalTask = selectMobileSessionGoal(tasks)
			} else {
				ext.goalErr = err.Error()
			}
		}
		m.mu.Unlock()
		if err == nil && m.store != nil {
			m.store.Update(func(st *state.State) {
				if st.Tasks == nil {
					st.Tasks = make(map[string][]api.Task)
				}
				st.Tasks[key] = tasks
			})
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) saveMobileGoalAsync(snap *mobileSnap, objective string) {
	if snap == nil || !snap.HasSession {
		return
	}
	if !mobGoalSupportedForKind(snap.Agent.Kind) {
		m.pushToast("当前智能体不支持目标模式（仅 Codex / Hermes）", state.ToastWarning)
		return
	}
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.goalSessionKey = key
	ext.goalBusy = true
	ext.goalErr = ""
	ext.goalConfirmClear = false
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := cl.SetSessionGoal(ctx, sid, aid, objective)
		m.mu.Lock()
		ext.goalBusy = false
		if err != nil {
			ext.goalErr = err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("保存目标失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				if m.goalDraftSig != nil {
					m.goalDraftSig.Set("")
				}
			})
			m.pushToast("已保存并启用会话目标", state.ToastSuccess)
			m.loadMobileGoalAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) setMobileGoalStatusAsync(snap *mobileSnap, status string) {
	if snap == nil || !snap.HasSession {
		return
	}
	if !mobGoalSupportedForKind(snap.Agent.Kind) {
		return
	}
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.goalBusy = true
	ext.goalErr = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := cl.SetSessionGoalStatus(ctx, sid, aid, status)
		m.mu.Lock()
		ext.goalBusy = false
		if err != nil {
			ext.goalErr = err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("更新目标状态失败："+err.Error(), state.ToastError)
		} else {
			if status == "paused" {
				m.pushToast("已暂停目标自动推进", state.ToastInfo)
			} else {
				m.pushToast("已恢复目标自动推进", state.ToastSuccess)
			}
			m.loadMobileGoalAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) clearMobileGoalAsync(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	if !mobGoalSupportedForKind(snap.Agent.Kind) {
		return
	}
	cl := m.Client()
	if cl == nil {
		return
	}
	ext := m.menusExt()
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.goalBusy = true
	ext.goalConfirmClear = false
	ext.goalErr = ""
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := cl.ClearSessionGoal(ctx, sid, aid)
		m.mu.Lock()
		ext.goalBusy = false
		if err == nil {
			if ext.goalSessionKey == snap.ActiveSessionKey {
				ext.goalTask = nil
			}
		} else {
			ext.goalErr = err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("清除目标失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				if m.goalDraftSig != nil {
					m.goalDraftSig.Set("")
				}
			})
			m.pushToast("已清除会话目标", state.ToastInfo)
			m.loadMobileGoalAsync(snap)
		}
		m.notifySheet()
	}()
}

// --- Workbench (P1-6 + P1-8: Git Diff / Branch Switch / File Tree) ---

func (m *MobileApp) loadMobileWorkbenchAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	ws, sid, cid := snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID
	m.mu.Lock()
	if m.wbSessionKey != key {
		m.wbGitStatus = nil
		m.wbFiles = nil
		ext.wbDiffPath = ""
		ext.wbDiffText = ""
		ext.wbDiffErr = ""
		ext.wbBranchOpen = false
		ext.wbExpandedDirs = make(map[string]bool)
	}
	m.wbSessionKey = key
	m.wbLoading = true
	m.wbErr = ""
	ext.wbGitErr = ""
	ext.wbFilesErr = ""
	m.mu.Unlock()
	m.notifySheet()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		var (
			wg   sync.WaitGroup
			gs   api.GitStatus
			gErr error
			ft   api.FileTree
			fErr error
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			gs, gErr = cl.GetGitStatus(ctx, ws, sid, cid, false)
		}()
		go func() {
			defer wg.Done()
			ft, fErr = cl.GetFileTree(ctx, ws, "", sid, cid, 3)
		}()
		wg.Wait()

		m.mu.Lock()
		if m.wbSessionKey == key {
			m.wbLoading = false
			if gErr == nil {
				cp := gs
				m.wbGitStatus = &cp
			} else {
				ext.wbGitErr = gErr.Error()
			}
			if fErr == nil {
				m.wbFiles = ft.Items
			} else {
				ext.wbFilesErr = fErr.Error()
			}
			if gErr != nil && fErr != nil {
				m.wbErr = gErr.Error()
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) loadMobileGitDiffAsync(snap *mobileSnap, filePath string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || filePath == "" {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	ws, sid, cid := snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID
	m.mu.Lock()
	ext.wbDiffPath = filePath
	ext.wbDiffLoading = true
	ext.wbDiffText = ""
	ext.wbDiffErr = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		diffText, err := cl.GetGitDiff(ctx, ws, filePath, sid, cid, "")
		m.mu.Lock()
		if m.wbSessionKey == key && ext.wbDiffPath == filePath {
			ext.wbDiffLoading = false
			if err != nil {
				ext.wbDiffErr = err.Error()
			} else {
				ext.wbDiffText = diffText
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) switchMobileGitBranchAsync(snap *mobileSnap, branch string, create bool) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	if branch == "" {
		m.pushToast("请输入分支名称", state.ToastWarning)
		return
	}
	ext := m.menusExt()
	ws, sid, cid := snap.Session.Workspace, snap.Session.ID, snap.Session.ConnectionID
	m.mu.Lock()
	ext.wbBranchBusy = true
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := cl.SwitchGitBranch(ctx, ws, sid, cid, branch, create)
		m.mu.Lock()
		ext.wbBranchBusy = false
		if err == nil {
			ext.wbBranchOpen = false
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("切换分支失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已切换至分支 "+branch, state.ToastSuccess)
			m.loadMobileWorkbenchAsync(snap)
		}
		m.notifySheet()
	}()
}

// --- Code Checkpoints (P1-4 + P1-6 + D4-05) ---

func (m *MobileApp) loadMobileCheckpointsAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	if m.cpSessionKey != key {
		m.checkpoints = nil
		ext.cpDiffTargetID = ""
		ext.cpDiff = nil
		ext.cpDiffErr = ""
		ext.cpConfirmRestoreID = ""
		ext.cpConfirmDeleteID = ""
	}
	m.cpSessionKey = key
	m.cpLoading = true
	m.cpErr = ""
	m.mu.Unlock()
	m.notifySheet()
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
		m.notifySheet()
	}()
}

func (m *MobileApp) createMobileCheckpointAsync(snap *mobileSnap, label string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.cpCreating = true
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.CreateSessionCheckpoint(ctx, sid, api.CreateSessionCheckpointRequest{
			AgentID: aid,
			Label:   label,
		})
		m.mu.Lock()
		ext.cpCreating = false
		m.mu.Unlock()
		if err != nil {
			m.pushToast("创建检查点失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				ext.cpLabelSig.Set("")
			})
			if !res.Created {
				m.pushToast("工作区无新变更，未重复创建检查点", state.ToastInfo)
			} else {
				m.pushToast("已保存代码检查点快照", state.ToastSuccess)
			}
			m.loadMobileCheckpointsAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) diffMobileCheckpointAsync(snap *mobileSnap, cp api.SessionCheckpoint, mode string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	fromTree := cp.PrevTreeSHA
	toTree := cp.TreeSHA
	if mode == "working" {
		fromTree = cp.TreeSHA
		toTree = ""
	}
	if fromTree == "" && toTree == "" {
		fromTree = cp.ID
	}
	m.mu.Lock()
	ext.cpDiffTargetID = cp.ID
	ext.cpDiffMode = mode
	ext.cpDiffLoading = true
	ext.cpDiffErr = ""
	ext.cpDiff = nil
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		diffRes, err := cl.DiffSessionCheckpoint(ctx, sid, aid, fromTree, toTree, "")
		m.mu.Lock()
		if m.cpSessionKey == key && ext.cpDiffTargetID == cp.ID {
			ext.cpDiffLoading = false
			if err != nil {
				ext.cpDiffErr = err.Error()
			} else {
				cpDiff := diffRes
				ext.cpDiff = &cpDiff
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) restoreMobileCheckpointAsync(snap *mobileSnap, checkpointID string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || checkpointID == "" {
		return
	}
	ext := m.menusExt()
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.cpActionBusyID = checkpointID
	ext.cpConfirmRestoreID = ""
	ext.cpConfirmRestoreLabel = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.RestoreSessionCheckpoint(ctx, sid, checkpointID, aid, "")
		m.mu.Lock()
		if ext.cpActionBusyID == checkpointID {
			ext.cpActionBusyID = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("回滚检查点失败："+err.Error(), state.ToastError)
		} else {
			msg := "已回滚工作区到所选检查点"
			if res.Backup != nil {
				msg += "（已自动备份回滚前快照）"
			}
			m.pushToast(msg, state.ToastSuccess)
			m.loadMobileCheckpointsAsync(snap)
		}
		m.notifySheet()
	}()
}

func (m *MobileApp) deleteMobileCheckpointAsync(snap *mobileSnap, checkpointID string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || checkpointID == "" {
		return
	}
	ext := m.menusExt()
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.cpActionBusyID = checkpointID
	ext.cpConfirmDeleteID = ""
	ext.cpConfirmDeleteLabel = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := cl.DeleteSessionCheckpoint(ctx, sid, checkpointID, aid)
		m.mu.Lock()
		if ext.cpActionBusyID == checkpointID {
			ext.cpActionBusyID = ""
		}
		if ext.cpDiffTargetID == checkpointID {
			ext.cpDiffTargetID = ""
			ext.cpDiff = nil
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("删除检查点失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已删除检查点", state.ToastSuccess)
			m.loadMobileCheckpointsAsync(snap)
		}
		m.notifySheet()
	}()
}

// --- Blackboard (P1-6 + P1-16 + P2-5) ---

func (m *MobileApp) loadMobileBlackboardAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	ns := "session:" + snap.Session.AgentID + "::" + snap.Session.ID
	m.mu.Lock()
	if m.bbSessionKey != key {
		m.blackboard = nil
		ext.bbConfirmDelKey = ""
	}
	m.bbSessionKey = key
	m.bbLoading = true
	m.bbErr = ""
	m.mu.Unlock()
	m.notifySheet()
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
		m.notifySheet()
	}()
}

func (m *MobileApp) writeMobileBlackboardAsync(snap *mobileSnap, k, v string, keySig, valSig *ui.Signal[string]) {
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
			// P1-16: Preserve input drafts on failure so user does not lose typed content.
			m.pushToast("写入黑板失败："+err.Error(), state.ToastError)
		} else {
			m.postMenusSignal(func() {
				if keySig != nil {
					keySig.Set("")
				}
				if valSig != nil {
					valSig.Set("")
				}
			})
			m.pushToast("已写入黑板 "+k, state.ToastSuccess)
			m.loadMobileBlackboardAsync(snap)
		}
	}()
}

func (m *MobileApp) deleteMobileBlackboardAsync(snap *mobileSnap, entryKey string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession || entryKey == "" {
		return
	}
	ext := m.menusExt()
	ns := "session:" + snap.Session.AgentID + "::" + snap.Session.ID
	m.mu.Lock()
	ext.bbBusyKey = entryKey
	ext.bbConfirmDelKey = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBlackboard(ctx, ns, entryKey)
		m.mu.Lock()
		if ext.bbBusyKey == entryKey {
			ext.bbBusyKey = ""
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("删除黑板键失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已删除黑板键 "+entryKey, state.ToastInfo)
			m.loadMobileBlackboardAsync(snap)
		}
		m.notifySheet()
	}()
}

// --- Browser Mirror (P0-4 + P1-6) ---

func decodeMobileBrowserBitmap(dataURL string) (*ui.Bitmap, error) {
	raw := strings.TrimSpace(dataURL)
	if raw == "" {
		return nil, nil
	}
	if idx := strings.Index(raw, ","); idx >= 0 && strings.HasPrefix(raw, "data:") {
		raw = raw[idx+1:]
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return nil, err
		}
	}
	img, _, err := image.Decode(bytes.NewReader(decoded))
	if err != nil {
		return nil, err
	}
	return ui.NewBitmap(img), nil
}

func (m *MobileApp) applyBrowserSnapshotLocked(ext *mobMenusExt, key string, bSnap api.BrowserSnapshot) {
	cp := bSnap
	ext.browserSessionKey = key
	ext.browserSnap = &cp
	if bSnap.Screenshot != "" && bSnap.Screenshot != ext.browserImgData {
		if bmp, err := decodeMobileBrowserBitmap(bSnap.Screenshot); err == nil && bmp != nil {
			ext.browserBmp = bmp
			ext.browserImgData = bSnap.Screenshot
			ext.browserImgRev++
		}
	} else if bSnap.Screenshot == "" {
		ext.browserBmp = nil
		ext.browserImgData = ""
	}
}

func (m *MobileApp) loadMobileBrowserAsync(snap *mobileSnap, refresh bool) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	if ext.browserSessionKey != key {
		ext.browserSnap = nil
		ext.browserBmp = nil
		ext.browserImgData = ""
		ext.browserUnowned = nil
		ext.browserDiag = nil
		ext.browserShowDiag = false
		ext.browserActionErr = ""
	}
	ext.browserSessionKey = key
	m.browserLoading = true
	m.browserErr = ""
	targetID := ""
	if ext.browserSnap != nil {
		targetID = ext.browserSnap.TargetID
	}
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var (
			wg      sync.WaitGroup
			bSnap   api.BrowserSnapshot
			sErr    error
			cfg     map[string]any
			cErr    error
			unowned []api.BrowserTab
		)
		wg.Add(3)
		go func() {
			defer wg.Done()
			bSnap, sErr = cl.GetBrowserScreenshot(ctx, aid, sid, refresh, targetID)
		}()
		go func() {
			defer wg.Done()
			cfg, cErr = cl.GetBrowserEngineConfig(ctx)
		}()
		go func() {
			defer wg.Done()
			unowned, _ = cl.ListUnownedBrowserTabs(ctx)
		}()
		wg.Wait()

		if sErr == nil && bSnap.URL != "" {
			u := bSnap.URL
			m.postMenusSignal(func() {
				if ext.browserURLSig != nil {
					ext.browserURLSig.Set(u)
				}
			})
		}
		m.mu.Lock()
		if ext.browserSessionKey == key {
			m.browserLoading = false
			if cErr == nil {
				m.browserCfg = cfg
			}
			ext.browserUnowned = unowned
			if sErr == nil {
				m.applyBrowserSnapshotLocked(ext, key, bSnap)
			} else if cErr != nil {
				m.browserErr = sErr.Error()
			} else {
				m.browserErr = sErr.Error()
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) navigateMobileBrowserAsync(snap *mobileSnap, rawURL string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	targetURL := strings.TrimSpace(rawURL)
	if targetURL == "" {
		m.pushToast("请输入目标网址", state.ToastWarning)
		return
	}
	if !strings.Contains(targetURL, "://") {
		targetURL = "https://" + targetURL
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.browserBusy = true
	ext.browserActionErr = ""
	targetID := ""
	if ext.browserSnap != nil {
		targetID = ext.browserSnap.TargetID
	}
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		bSnap, err := cl.NavigateBrowser(ctx, aid, sid, targetURL, targetID)
		if err == nil && bSnap.URL != "" {
			u := bSnap.URL
			m.postMenusSignal(func() { ext.browserURLSig.Set(u) })
		}
		m.mu.Lock()
		ext.browserBusy = false
		if err != nil {
			ext.browserActionErr = "导航失败：" + err.Error()
		} else if ext.browserSessionKey == key {
			m.applyBrowserSnapshotLocked(ext, key, bSnap)
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) interactMobileBrowserAsync(snap *mobileSnap, req api.BrowserInteractRequest) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	req.AgentID = snap.Session.AgentID
	req.SessionID = snap.Session.ID
	m.mu.Lock()
	ext.browserBusy = true
	ext.browserActionErr = ""
	if req.TargetID == nil && ext.browserSnap != nil {
		tid := mobNonEmpty(ext.browserSnap.ActiveTargetID, ext.browserSnap.TargetID)
		if tid != "" {
			req.TargetID = &tid
		}
	}
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		bSnap, err := cl.InteractBrowser(ctx, req)
		if err == nil {
			if req.Action == "text" {
				m.postMenusSignal(func() { ext.browserTextSig.Set("") })
			}
			if bSnap.URL != "" {
				u := bSnap.URL
				m.postMenusSignal(func() { ext.browserURLSig.Set(u) })
			}
		}
		m.mu.Lock()
		ext.browserBusy = false
		if err != nil {
			ext.browserActionErr = "浏览器交互失败：" + err.Error()
		} else if ext.browserSessionKey == key {
			m.applyBrowserSnapshotLocked(ext, key, bSnap)
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) browserTabActionAsync(snap *mobileSnap, action, targetID, targetURL string) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.Lock()
	ext.browserBusy = true
	ext.browserActionErr = ""
	m.mu.Unlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var bSnap api.BrowserSnapshot
		var err error
		switch action {
		case "select":
			bSnap, err = cl.SelectBrowserTab(ctx, aid, sid, targetID)
		case "new":
			bSnap, err = cl.NewBrowserTab(ctx, aid, sid, targetURL)
		case "close":
			bSnap, err = cl.CloseBrowserTab(ctx, aid, sid, targetID)
		case "adopt":
			bSnap, err = cl.AdoptBrowserTab(ctx, aid, sid, targetID)
		}
		unowned, _ := cl.ListUnownedBrowserTabs(ctx)
		if err == nil && bSnap.URL != "" {
			u := bSnap.URL
			m.postMenusSignal(func() { ext.browserURLSig.Set(u) })
		}
		m.mu.Lock()
		ext.browserBusy = false
		if err != nil {
			ext.browserActionErr = "标签页操作失败：" + err.Error()
		} else if ext.browserSessionKey == key {
			m.applyBrowserSnapshotLocked(ext, key, bSnap)
			ext.browserUnowned = unowned
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) loadMobileBrowserDiagnosticsAsync(snap *mobileSnap) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	key := snap.ActiveSessionKey
	aid, sid := snap.Session.AgentID, snap.Session.ID
	m.mu.RLock()
	targetID := ""
	if ext.browserSnap != nil {
		targetID = ext.browserSnap.TargetID
	}
	m.mu.RUnlock()
	m.notifySheet()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		diag, err := cl.GetBrowserDiagnostics(ctx, aid, sid, targetID)
		m.mu.Lock()
		if ext.browserSessionKey == key {
			if err == nil {
				ext.browserDiag = append([]api.BrowserLogEntry(nil), diag.Logs...)
			} else {
				ext.browserActionErr = "读取诊断日志失败：" + err.Error()
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

// --- Session Handoff (P0-3: Eligible Targets + Cross-Engine Model/Effort Reset + >=90s Timeout + Cancel) ---

func mobNormalizeEnvID(connID string) string {
	c := strings.TrimSpace(strings.ToLower(connID))
	if c == "" || c == "local" {
		return "local"
	}
	return c
}

func (m *MobileApp) eligibleMobileHandoffTargets(snap *mobileSnap) []api.Agent {
	if snap == nil || !snap.HasSession {
		return nil
	}
	srcKind := state.CanonicalAgentKind(snap.Agent.Kind)
	if srcKind != "" && srcKind != "hermes" && srcKind != "codex" && srcKind != "antigravity" {
		return nil
	}
	srcEnv := mobNormalizeEnvID(mobNonEmpty(snap.Session.ConnectionID, snap.Agent.ConnectionID))

	var out []api.Agent
	for _, ag := range snap.Agents {
		if ag.ID == "" || ag.ID == snap.Session.AgentID {
			continue
		}
		// Exclude bot agents
		if strings.HasPrefix(strings.ToLower(ag.ID), "bot:") || strings.EqualFold(ag.Kind, "bot") {
			continue
		}
		// Exclude unhealthy/disconnected agents
		st := strings.ToLower(strings.TrimSpace(ag.Status))
		if st == "disconnected" || st == "offline" || st == "error" || st == "unavailable" || st == "disabled" {
			continue
		}
		// Target engine must support handoff
		tKind := state.CanonicalAgentKind(ag.Kind)
		if tKind != "" && tKind != "hermes" && tKind != "codex" && tKind != "grok" && tKind != "antigravity" {
			continue
		}
		// Must belong to same execution environment
		if mobNormalizeEnvID(ag.ConnectionID) != srcEnv {
			continue
		}
		out = append(out, ag)
	}
	return out
}

func mobDefaultHandoffEffortForKind(targetKind string) string {
	if state.CanonicalAgentKind(targetKind) == "antigravity" {
		return ""
	}
	// Backend handoff.go requires non-empty effort for codex/hermes/grok targets.
	return "medium"
}

func (m *MobileApp) openMobileHandoffSheet(snap *mobileSnap) {
	if snap == nil || !snap.HasSession {
		return
	}
	ext := m.menusExt()
	targets := m.eligibleMobileHandoffTargets(snap)
	m.mu.Lock()
	ext.handoffSessionKey = snap.ActiveSessionKey
	ext.handoffErr = ""
	ext.handoffCancelling = false
	ext.handoffTargetID = ""
	ext.handoffModels = nil
	ext.handoffModelsErr = ""
	ext.handoffProvider = ""
	ext.handoffModel = ""
	ext.handoffEffort = ""
	m.mu.Unlock()
	m.activeSessionSheet = "handoff"
	if len(targets) > 0 {
		m.selectMobileHandoffTarget(snap, targets[0])
	} else {
		m.notifySheet()
	}
}

func (m *MobileApp) selectMobileHandoffTarget(snap *mobileSnap, target api.Agent) {
	ext := m.menusExt()
	// P0-3: Immediately clear incompatible source provider/model/effort and set target-safe defaults!
	defEffort := mobDefaultHandoffEffortForKind(target.Kind)
	cl := m.Client()
	m.mu.Lock()
	ext.handoffTargetID = target.ID
	ext.handoffModelsAgentID = target.ID
	ext.handoffModels = nil
	ext.handoffModelsErr = ""
	ext.handoffProvider = ""
	ext.handoffModel = ""
	ext.handoffEffort = defEffort
	ext.handoffErr = ""
	ext.handoffModelsLoading = cl != nil
	m.mu.Unlock()
	m.notifySheet()

	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		models, err := cl.ListSessionModels(ctx, "__probe__", target.ID)
		m.mu.Lock()
		if ext.handoffModelsAgentID == target.ID {
			ext.handoffModelsLoading = false
			if err != nil {
				ext.handoffModelsErr = err.Error()
			} else {
				ext.handoffModels = models
				if len(models) > 0 && ext.handoffModel == "" {
					ext.handoffProvider = models[0].Provider
					ext.handoffModel = models[0].Model
				}
			}
		}
		m.mu.Unlock()
		m.notifySheet()
	}()
}

func (m *MobileApp) handoffMobileSessionAsync(snap *mobileSnap, target api.Agent) {
	cl := m.Client()
	if cl == nil || snap == nil || !snap.HasSession {
		return
	}
	if snap.Session.Status != "idle" {
		m.pushToast("请等待当前会话空闲后再执行交接", state.ToastWarning)
		return
	}
	ext := m.menusExt()
	opID := fmt.Sprintf("mob-ho-%d", time.Now().UnixNano())

	m.mu.Lock()
	provider := ext.handoffProvider
	model := ext.handoffModel
	effort := ext.handoffEffort
	// Guarantee non-empty effort for non-antigravity target engines (P0-3: prevents HTTP 422).
	if state.CanonicalAgentKind(target.Kind) != "antigravity" && strings.TrimSpace(effort) == "" {
		effort = mobDefaultHandoffEffortForKind(target.Kind)
		ext.handoffEffort = effort
	}
	archiveSrc := ext.handoffArchiveSource
	migrateScheds := ext.handoffMigrateScheds
	m.handoffBusy = true
	ext.handoffOpID = opID
	ext.handoffErr = ""
	ext.handoffCancelling = false
	m.mu.Unlock()

	m.pushToast("正在交接给 "+mobNonEmpty(target.Name, target.ID)+"…", state.ToastInfo)
	m.notifySheet()

	sid, aid := snap.Session.ID, snap.Session.AgentID

	go func() {
		// P0-3: Widen handoff timeout to 120s (>=90s) so LLM context distillation never aborts prematurely.
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		created, err := cl.HandoffSessionWithOptions(ctx, sid, api.HandoffSessionRequest{
			OperationID:      opID,
			SourceAgentID:    aid,
			TargetAgentID:    target.ID,
			Provider:         provider,
			Model:            model,
			Effort:           effort,
			ArchiveSource:    archiveSrc,
			MigrateSchedules: migrateScheds,
		})
		m.mu.Lock()
		m.handoffBusy = false
		if ext.handoffOpID == opID {
			ext.handoffOpID = ""
		}
		ext.handoffCancelling = false
		if err != nil {
			ext.handoffErr = err.Error()
		}
		m.mu.Unlock()
		if err != nil {
			m.pushToast("交接失败："+err.Error(), state.ToastError)
			m.notifySheet()
			return
		}
		if m.store != nil && created.ID != "" {
			m.store.Update(func(st *state.State) {
				if st.Sessions == nil {
					st.Sessions = make(map[string]api.Session)
				}
				st.Sessions[api.ScopeKey(created.AgentID, created.ID)] = created.Session
			})
			m.store.SetActiveSession(created.AgentID, created.ID)
		}
		m.postMenusSignal(func() {
			if m.activeSessionSheet == "handoff" {
				m.activeSessionSheet = ""
			}
		})
		msg := "已交接给 " + mobNonEmpty(target.Name, target.ID)
		if created.MigratedSchedulesCount > 0 {
			msg += fmt.Sprintf("（迁移 %d 条定时任务）", created.MigratedSchedulesCount)
		}
		m.pushToast(msg, state.ToastSuccess)
		if created.ID != "" {
			loadCtx, loadCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer loadCancel()
			m.loadSessionDetails(loadCtx, cl, created.AgentID, created.ID)
		}
		m.notifySheet()
		m.Invalidate()
	}()
}

func (m *MobileApp) cancelMobileHandoffAsync() {
	cl := m.Client()
	ext := m.menusExt()
	m.mu.Lock()
	opID := ext.handoffOpID
	if opID == "" {
		m.mu.Unlock()
		return
	}
	ext.handoffCancelling = true
	m.mu.Unlock()
	m.notifySheet()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.CancelHandoff(ctx, opID)
		if err != nil {
			m.pushToast("取消交接失败："+err.Error(), state.ToastError)
		} else {
			m.pushToast("已请求取消交接", state.ToastInfo)
		}
		m.notifySheet()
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
