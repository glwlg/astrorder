//go:build !js

package shell

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/resources/icons"
)

const (
	trayAppServiceLabel    = "主服务"
	trayDaemonServiceLabel = "小内核"
	trayDaemonUpdateLabel  = "更新小内核"
)

// DesktopOptions controls desktop tray icon and OS global hotkey activation.
// In packaged primary-desktop mode both default to true; in dev preview mode
// they default to false so preview never conflicts with an installed client.
type DesktopOptions struct {
	EnableTray    bool
	EnableHotkeys bool
}

type kernelMenuState struct {
	Label      string
	Detail     string
	CanStart   bool
	CanStop    bool
	CanRestart bool
}

func normalizedServiceState(st map[string]any) string {
	if st == nil || st["ok"] == false {
		return "unknown"
	}
	value, _ := st["state"].(string)
	switch value {
	case "running", "stopped", "starting", "stopping", "conflict", "error", "unknown":
		return value
	default:
		return "unknown"
	}
}

func describeKernel(name string, st map[string]any) kernelMenuState {
	result := kernelMenuState{Label: name + " · 状态未知", Detail: "正在等待服务响应，可稍后刷新"}
	if st == nil {
		return result
	}
	value := normalizedServiceState(st)
	label := map[string]string{
		"running":  "运行中",
		"stopped":  "已停止",
		"starting": "启动中",
		"stopping": "停止中",
		"conflict": "状态冲突",
		"error":    "异常",
		"unknown":  "状态未知",
	}[value]
	if label == "" {
		label = "状态未知"
	}
	result.Label = name + " · " + label
	switch value {
	case "running":
		result.CanStop = true
		result.CanRestart = true
		result.Detail = "当前正常工作中"
		if port, ok := st["port"]; ok {
			result.Detail = fmt.Sprintf("当前正常工作中（本地端口 %v）", port)
		}
	case "stopped":
		result.CanStart = true
		result.Detail = "当前未运行，可随时重新启动"
	case "starting":
		result.Detail = "正在启动，请稍候…"
	case "stopping":
		result.Detail = "正在安全停止…"
	case "conflict":
		result.Detail = "检测到端口或旧实例占用，建议打开设置检查"
	case "error":
		result.Detail = "服务暂时未就绪，可尝试重启或打开设置排查"
	default:
		result.Detail = "暂未获取到服务状态，可点击刷新重试"
	}
	return result
}

func describeTrayTooltip(appState, daemonState map[string]any) string {
	appVal := normalizedServiceState(appState)
	daemonVal := normalizedServiceState(daemonState)
	switch {
	case appVal == "running" && daemonVal == "running":
		return "星序 · 运行正常"
	case appVal == "starting" || daemonVal == "starting":
		return "星序 · 正在启动服务…"
	case appVal == "stopping" || daemonVal == "stopping":
		return "星序 · 正在停止服务…"
	case appVal == "running" && daemonVal != "running":
		return "星序 · 界面已就绪（后台引擎连接中）"
	case appVal == "stopped" && daemonVal == "running":
		return "星序 · 后台任务持续运行中"
	case appVal == "stopped" && daemonVal == "stopped":
		return "星序 · 服务已暂停"
	case appVal == "conflict" || daemonVal == "conflict" || appVal == "error" || daemonVal == "error":
		return "星序 · 服务需要检查，点击打开查看"
	default:
		return "星序 · 正在同步服务状态"
	}
}

// daemonStopNeedsConfirmation guards user-initiated small-kernel stop/restart/update:
// active sessions or any non-running/non-stopped/unreadable state requires explicit user confirmation.
// When the daemon is already cleanly stopped (ok==true, state=="stopped"), no sessions can be interrupted.
func daemonStopNeedsConfirmation(daemon map[string]any) (bool, string) {
	if daemon == nil {
		return true, "无法读取小内核权威状态。"
	}
	stateVal, _ := daemon["state"].(string)
	if stateVal == "stopped" && daemon["ok"] == true {
		return false, ""
	}
	active, complete := daemon["active_sessions"].(map[string]any)
	if !complete {
		return true, "小内核状态未提供完整的活动会话明细。"
	}
	if len(active) > 0 {
		return true, fmt.Sprintf("当前有 %d 个运行中或等待审批的会话。", len(active))
	}
	if stateVal != "running" {
		return true, "无法确认小内核中的会话状态。"
	}
	return false, ""
}

// Testable dialog & global-shortcut hooks for desktop tray kernel actions.
var (
	trayDialogMessageFn = func(opts mygo.MessageOptions) (mygo.MessageResult, error) {
		return mygo.Dialog.Message(opts)
	}
	trayAppReadyFn = func() bool {
		return mygo.App.IsReady()
	}
	trayAppActivateFn = func() {
		if mygo.App.IsReady() {
			mygo.App.Focus()
		}
	}
	trayGlobalShortcutRegisterFn = func(acc string, fn func()) error {
		return mygo.GlobalShortcut.Register(acc, fn)
	}
	trayGlobalShortcutUnregisterFn = func(acc string) {
		mygo.GlobalShortcut.Unregister(acc)
	}
	trayClipboardWriteConcealedFn = func(text string) error {
		return mygo.Clipboard.Write(transfer.TextData(text), mygo.ClipboardOptions{Concealed: true})
	}
)

const (
	trayStatusPollInterval      = 30 * time.Second
	trayUpdateCheckTickInterval = 20 // 20 * 30s = 10min (plus instant check on startup & manual refresh)
)

type desktopTrayManager struct {
	wb *Workbench

	mu                 sync.Mutex
	tray               *mygo.Tray
	hotkeysEnabled     bool
	registered         []string
	registeredByAction map[string]string
	menuItemQuickHUD   *mygo.MenuItem
	menuItemRecord     *mygo.MenuItem
	pollCancel         context.CancelFunc
	trayUnclick        func()
	requestRefresh     func()
	opWorking          atomic.Bool
}

func newDesktopTrayManager(wb *Workbench) *desktopTrayManager {
	return &desktopTrayManager{
		wb:                 wb,
		registeredByAction: make(map[string]string),
	}
}

// Setup activates system tray icon and OS global hotkeys when enabled and mygo.App is ready.
// Any OS registration error is logged and treated as non-fatal.
func (m *desktopTrayManager) Setup(opts DesktopOptions) {
	if m == nil || !trayAppReadyFn() {
		return
	}
	if opts.EnableTray {
		m.setupTray()
	}
	if opts.EnableHotkeys {
		m.mu.Lock()
		m.hotkeysEnabled = true
		m.mu.Unlock()
		m.setupHotkeys()
	}
}

func (m *desktopTrayManager) setupTray() {
	m.mu.Lock()
	if m.tray != nil {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	iconBytes, _ := icons.FS.ReadFile("raster/brand-logo.png")
	ctrl := m.wb.kernelController()

	refreshCh := make(chan struct{}, 1)
	requestRefresh := func() {
		select {
		case refreshCh <- struct{}{}:
		default:
		}
	}

	quickHUDLabel := formatTrayShortcutLabel("快捷指挥", m.wb.ShortcutBinding("quickHud"))
	recordLabel := formatTrayShortcutLabel("开始 / 查看会议录音", m.wb.ShortcutBinding("startMeetingRecording"))
	quickHUDMenuItem := &mygo.MenuItem{
		Label: quickHUDLabel,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			m.wb.ToggleDesktopHUDPanel()
		},
	}
	recordMenuItem := &mygo.MenuItem{
		Label: recordLabel,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			m.wb.TriggerQuickRecordWithCapsule()
		},
	}
	items := []*mygo.MenuItem{
		{
			Label: "显示星序工作台",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.FocusMainWindow()
			},
		},
		quickHUDMenuItem,
		recordMenuItem,
	}

	if m.wb.HasClassicWails() {
		items = append(items, &mygo.MenuItem{
			Label: "打开经典版 (Wails WebView)",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				_ = m.wb.LaunchClassicWails()
			},
		})
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label: "新建会话",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.FocusMainWindow()
				m.wb.Navigate(state.RouteChat, "")
				m.wb.CreateNewSession("")
			},
		},
		&mygo.MenuItem{
			Label: "识海",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.FocusMainWindow()
				m.wb.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
			},
		},
		&mygo.MenuItem{
			Label: "待办收件箱",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.FocusMainWindow()
				m.wb.Navigate(state.RouteInbox, "")
			},
		},
		&mygo.MenuItem{
			Label: "会议与录音",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.FocusMainWindow()
				m.wb.Navigate(state.RouteMeetings, "")
			},
		},
		&mygo.MenuItem{
			Label: "设置",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.OpenSettings(state.SettingsTabGeneral)
			},
		},
	)

	type kernelControlItems struct {
		parent, detail, start, restart, stop, update *mygo.MenuItem
	}
	var kernelControls map[string]kernelControlItems

	if ctrl != nil {
		items = append(items, &mygo.MenuItem{
			Label: "复制网页登录口令",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go m.copyAccessToken(ctrl)
			},
		})
		items = append(items, mygo.Separator())

		kernelControls = make(map[string]kernelControlItems, 2)
		names := map[string]string{
			"app":    trayAppServiceLabel,
			"daemon": trayDaemonServiceLabel,
		}
		for _, target := range []string{"app", "daemon"} {
			target := target
			name := names[target]
			detailItem := &mygo.MenuItem{Label: "正在检查状态…", Disabled: true}
			startItem := &mygo.MenuItem{
				Label:    "启动" + name,
				Disabled: true,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					m.runKernelAction(ctrl, target, "start", requestRefresh)
				},
			}
			restartItem := &mygo.MenuItem{
				Label:    "重启" + name,
				Disabled: true,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					m.runKernelAction(ctrl, target, "restart", requestRefresh)
				},
			}
			stopItem := &mygo.MenuItem{
				Label:    "停止" + name,
				Disabled: true,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					m.runKernelAction(ctrl, target, "stop", requestRefresh)
				},
			}
			sub := []*mygo.MenuItem{
				detailItem,
				mygo.Separator(),
				startItem,
				restartItem,
				stopItem,
			}
			var updateItem *mygo.MenuItem
			if target == "daemon" {
				updateItem = &mygo.MenuItem{
					Label: trayDaemonUpdateLabel,
					Click: func(*mygo.MenuItem, *mygo.Window) {
						m.runKernelAction(ctrl, "daemon", "update", requestRefresh)
					},
				}
				sub = append(sub,
					mygo.Separator(),
					updateItem,
				)
			}
			parentItem := &mygo.MenuItem{
				Label:   name + " · 检查中",
				Submenu: sub,
			}
			items = append(items, parentItem)
			kernelControls[target] = kernelControlItems{
				parent:  parentItem,
				detail:  detailItem,
				start:   startItem,
				restart: restartItem,
				stop:    stopItem,
				update:  updateItem,
			}
		}

		items = append(items, &mygo.MenuItem{
			Label: "刷新服务状态",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				requestRefresh()
			},
		})
	}

	items = append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			Label: "退出星序（后台任务继续运行）",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				m.wb.RequestQuit()
			},
		},
	)

	menu := mygo.NewMenu(items)
	initialTooltip := WindowTitle
	if ctrl != nil {
		initialTooltip = "星序 · 正在查询内核状态"
	}

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "astrorder-mygo-tray",
		Icon:    iconBytes,
		ToolTip: initialTooltip,
		Menu:    menu,
	})
	if err != nil {
		log.Printf("astrorder-mygo: tray setup skipped: %v", err)
		return
	}

	unclick := tray.OnClick(func() {
		m.wb.FocusMainWindow()
	})

	var pollCancel context.CancelFunc
	if ctrl != nil {
		var pollCtx context.Context
		pollCtx, pollCancel = context.WithCancel(context.Background())
		m.wb.setTrayRefresh(requestRefresh)
		go func() {
			ticker := time.NewTicker(trayStatusPollInterval)
			defer ticker.Stop()
			names := map[string]string{
				"app":    trayAppServiceLabel,
				"daemon": trayDaemonServiceLabel,
			}
			tickCount := 0
			daemonUpdateAvail := false
			forceUpdateCheck := true
			for {
				readCtx, stop := context.WithTimeout(pollCtx, 8*time.Second)
				status, _ := ctrl.Status(readCtx)
				stop()
				if pollCtx.Err() != nil {
					return
				}
				if forceUpdateCheck || tickCount%trayUpdateCheckTickInterval == 0 {
					chkCtx, chkCancel := context.WithTimeout(pollCtx, 5*time.Second)
					if upInfo, upErr := ctrl.Run(chkCtx, "daemon", "update-check", false); upErr == nil && upInfo != nil {
						daemonUpdateAvail = upInfo["update_available"] == true
					}
					chkCancel()
					forceUpdateCheck = false
				}
				tickCount++
				if pollCtx.Err() != nil {
					return
				}
				var appRaw, daemonRaw map[string]any
				if status != nil {
					appRaw, _ = status["app"].(map[string]any)
					daemonRaw, _ = status["daemon"].(map[string]any)
				}
				appDesc := describeKernel(names["app"], appRaw)
				daemonDesc := describeKernel(names["daemon"], daemonRaw)
				tooltip := describeTrayTooltip(appRaw, daemonRaw)
				updateLabel := trayDaemonUpdateLabel
				if daemonUpdateAvail {
					updateLabel = trayDaemonUpdateLabel + " · 有新版本"
				}

				mygo.RunOnMain(func() {
					if pollCtx.Err() != nil {
						return
					}
					m.mu.Lock()
					alive := m.tray == tray
					m.mu.Unlock()
					if !alive {
						return
					}
					if c, ok := kernelControls["app"]; ok {
						c.parent.SetLabel(appDesc.Label)
						c.detail.SetLabel(appDesc.Detail)
						c.start.SetEnabled(appDesc.CanStart)
						c.restart.SetEnabled(appDesc.CanRestart)
						c.stop.SetEnabled(appDesc.CanStop)
					}
					if c, ok := kernelControls["daemon"]; ok {
						c.parent.SetLabel(daemonDesc.Label)
						c.detail.SetLabel(daemonDesc.Detail)
						c.start.SetEnabled(daemonDesc.CanStart)
						c.restart.SetEnabled(daemonDesc.CanRestart)
						c.stop.SetEnabled(daemonDesc.CanStop)
						if c.update != nil {
							c.update.SetLabel(updateLabel)
						}
					}
					tray.SetToolTip(tooltip)
				})

				select {
				case <-pollCtx.Done():
					return
				case <-refreshCh:
					forceUpdateCheck = true
				case <-ticker.C:
				}
			}
		}()
	}

	m.mu.Lock()
	m.tray = tray
	m.menuItemQuickHUD = quickHUDMenuItem
	m.menuItemRecord = recordMenuItem
	m.pollCancel = pollCancel
	m.trayUnclick = unclick
	m.requestRefresh = requestRefresh
	m.mu.Unlock()
}

// TriggerDaemonUpdate invokes the same user-confirmed small-kernel update flow used
// by the system tray "小内核 → 更新小内核" menu item (e.g., from Settings → 关于与更新).
func (m *desktopTrayManager) TriggerDaemonUpdate() {
	if m == nil || m.wb == nil {
		return
	}
	ctrl := m.wb.kernelController()
	if ctrl == nil {
		if m.wb.store != nil {
			m.wb.store.PushToast("当前运行模式未连接本机内核控制器，无法直接更新小内核", state.ToastWarning, 4*time.Second)
		}
		return
	}
	m.mu.Lock()
	reqRefresh := m.requestRefresh
	m.mu.Unlock()
	if reqRefresh == nil {
		reqRefresh = func() {}
	}
	m.runKernelAction(ctrl, "daemon", "update", reqRefresh)
}

func (m *desktopTrayManager) copyAccessToken(ctrl KernelController) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tok, err := ctrl.Login(ctx)
	if err != nil {
		m.wb.store.PushToast("复制网页登录口令失败："+err.Error(), state.ToastError, 4*time.Second)
		return
	}
	if err := trayClipboardWriteConcealedFn(tok); err != nil {
		m.wb.store.PushToast("写入剪贴板失败："+err.Error(), state.ToastError, 4*time.Second)
		return
	}
	m.wb.store.PushToast("已隐私复制网页登录口令（不写入剪贴板历史）", state.ToastSuccess, 3*time.Second)
}

func (m *desktopTrayManager) foregroundDialogParent() *mygo.Window {
	if m == nil || m.wb == nil {
		return nil
	}
	// Bring the Astrorder main window to the foreground BEFORE presenting any Windows
	// modal dialog from a tray menu click — otherwise Windows Foreground Lock leaves
	// unowned TaskDialogIndirect dialogs hidden behind maximized/other apps.
	m.wb.FocusMainWindow()
	trayAppActivateFn()
	return m.wb.mainWindow()
}

func (m *desktopTrayManager) showKernelDialog(msgType mygo.MessageType, title, message, detail string) {
	if !trayAppReadyFn() {
		return
	}
	parent := m.foregroundDialogParent()
	_, _ = trayDialogMessageFn(mygo.MessageOptions{
		Parent:  parent,
		Type:    msgType,
		Title:   title,
		Message: message,
		Detail:  detail,
	})
}

func formatRecordingStateLabel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "starting":
		return "正在启动录音"
	case "paused":
		return "录音已暂停（尚未结束保存）"
	case "stopping":
		return "正在结束并保存录音"
	default:
		return "正在录音"
	}
}

// appStopMeetingRecordingGuard checks local UI state, live native-recording backend status,
// and kernel status hints to protect active meeting recordings from being interrupted when
// stopping or restarting the main app kernel.
func (m *desktopTrayManager) appStopMeetingRecordingGuard(ctx context.Context, appRaw map[string]any) (bool, string) {
	var (
		active bool
		recSt  string
		title  string
	)
	recordFound := func(st, t string) {
		active = true
		if strings.TrimSpace(st) != "" && recSt == "" {
			recSt = strings.TrimSpace(st)
		}
		if strings.TrimSpace(t) != "" && title == "" {
			title = strings.TrimSpace(t)
		}
	}

	if appRaw != nil {
		if appRaw["recording"] == true || appRaw["meeting_recording"] == true || appRaw["active_recording"] == true {
			recordFound("recording", "")
		}
	}

	if m != nil && m.wb != nil {
		if m.wb.store != nil {
			var storeRec bool
			m.wb.store.Read(func(st *state.State) {
				storeRec = st.MeetingRecording
			})
			if storeRec {
				recordFound("recording", "")
			}
		}
		if m.wb.meetingsPage != nil && m.wb.meetingsPage.IsRecordingActive() {
			st := m.wb.meetingsPage.RecordingStatus()
			recordFound(st.State, st.Title)
		}
		if m.wb.capsule != nil {
			m.wb.capsule.mu.RLock()
			capSt := m.wb.capsule.status
			capOffline := m.wb.client == nil && m.wb.capsule.offlineActive
			m.wb.capsule.mu.RUnlock()
			if isCapsuleActiveState(capSt.State) {
				recordFound(capSt.State, capSt.Title)
			} else if capOffline {
				recordFound("recording", capSt.Title)
			}
		}
		if m.wb.client != nil {
			recCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			liveSt, err := m.wb.client.GetNativeRecordingStatus(recCtx)
			cancel()
			if err == nil && isCapsuleActiveState(liveSt.State) {
				recordFound(liveSt.State, liveSt.Title)
			}
		}
	}

	if !active {
		return false, ""
	}
	stateLbl := formatRecordingStateLabel(recSt)
	if title != "" {
		return true, fmt.Sprintf("当前会议「%s」%s。", title, stateLbl)
	}
	return true, fmt.Sprintf("当前检测到活动会议录音（%s）。", stateLbl)
}

func (m *desktopTrayManager) confirmAppActionWithActiveRecording(action, detail string) bool {
	if !trayAppReadyFn() {
		return false
	}
	verb := "停止"
	if action == "restart" {
		verb = "重启"
	}
	parent := m.foregroundDialogParent()
	res, err := trayDialogMessageFn(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageWarning,
		Title:         "检测到正在进行会议录音",
		Message:       fmt.Sprintf("当前正在进行会议录音，确认%s%s？", verb, trayAppServiceLabel),
		Detail:        detail + "停止或重启主服务会立即中断会议音频采集与实时转写，可能导致录音内容丢失。建议先结束并保存会议录音后再操作。",
		Buttons:       []string{"仍然" + verb, "取消"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && res.Button == 0
}

func (m *desktopTrayManager) confirmDaemonAction(action, detail string) bool {
	if !trayAppReadyFn() {
		return false
	}
	verb := "停止"
	if action == "restart" {
		verb = "重启"
	} else if action == "update" {
		verb = "更新并重启"
	}
	parent := m.foregroundDialogParent()
	// Place Confirm at index 0 and Cancel at index 1 (with Cancel as DefaultButton & CancelButton)
	// so both Win32 TaskDialogIndirect AND legacy MessageBoxW (MB_OKCANCEL: IDOK=0, IDCANCEL=1)
	// map button 0 = confirm and button 1 = cancel consistently.
	res, err := trayDialogMessageFn(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageQuestion,
		Title:         "确认操作小内核",
		Message:       fmt.Sprintf("确认%s小内核？", verb),
		Detail:        detail + "此操作可能中断正在运行的任务。",
		Buttons:       []string{"确认继续", "取消"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && res.Button == 0
}

func (m *desktopTrayManager) runKernelAction(ctrl KernelController, target, action string, requestRefresh func()) {
	if requestRefresh == nil {
		requestRefresh = func() {}
	}
	if !m.opWorking.CompareAndSwap(false, true) {
		if m.wb != nil && m.wb.store != nil {
			m.wb.store.PushToast("另一个服务操作正在执行，请稍候", state.ToastWarning, 3*time.Second)
		}
		return
	}
	go func() {
		defer m.opWorking.Store(false)
		defer requestRefresh()

		name := trayAppServiceLabel
		if target == "daemon" {
			name = trayDaemonServiceLabel
		}
		pushToast := func(msg string, kind state.ToastKind, dur time.Duration) {
			if m.wb != nil && m.wb.store != nil {
				m.wb.store.PushToast(msg, kind, dur)
			}
		}

		if target == "daemon" && action == "update" {
			pushToast("正在检查小内核更新…", state.ToastInfo, 2500*time.Millisecond)
			checkCtx, cancelCheck := context.WithTimeout(context.Background(), 10*time.Second)
			updateInfo, err := ctrl.Run(checkCtx, "daemon", "update-check", false)
			cancelCheck()
			if err != nil {
				log.Printf("astrorder-mygo: daemon update-check failed: %v", err)
				pushToast("小内核更新检查失败："+err.Error(), state.ToastError, 5*time.Second)
				m.showKernelDialog(mygo.MessageError, "小内核更新检查失败", "小内核更新检查失败", err.Error())
				return
			}
			if updateInfo["update_available"] != true {
				msg, _ := updateInfo["message"].(string)
				if msg == "" {
					msg = "当前小内核已是最新版本，无需更新。"
				}
				log.Printf("astrorder-mygo: daemon update-check: no update available (%s)", msg)
				pushToast(msg, state.ToastInfo, 4*time.Second)
				m.showKernelDialog(mygo.MessageInfo, "小内核更新", msg, "")
				return
			}
		}

		confirmActive := false
		if target == "app" && (action == "stop" || action == "restart") {
			guardCtx, cancelGuard := context.WithTimeout(context.Background(), 5*time.Second)
			var appRaw map[string]any
			if status, err := ctrl.Status(guardCtx); err == nil && status != nil {
				appRaw, _ = status["app"].(map[string]any)
			}
			recording, detail := m.appStopMeetingRecordingGuard(guardCtx, appRaw)
			cancelGuard()
			if recording {
				if !m.confirmAppActionWithActiveRecording(action, detail) {
					verb := "停止"
					if action == "restart" {
						verb = "重启"
					}
					log.Printf("astrorder-mygo: blocked app %s due to active meeting recording (%s)", action, detail)
					pushToast("已取消"+verb+name+"：当前正在进行会议录音，请先结束录制", state.ToastWarning, 4*time.Second)
					return
				}
				confirmActive = true
			}
		}

		if target == "daemon" && (action == "stop" || action == "restart" || action == "update") {
			statusCtx, cancelStatus := context.WithTimeout(context.Background(), 10*time.Second)
			status, err := ctrl.Status(statusCtx)
			cancelStatus()
			var daemonRaw map[string]any
			if err == nil && status != nil {
				daemonRaw, _ = status["daemon"].(map[string]any)
			}
			if needed, detail := daemonStopNeedsConfirmation(daemonRaw); needed {
				if !m.confirmDaemonAction(action, detail) {
					log.Printf("astrorder-mygo: user cancelled daemon %s (%s)", action, detail)
					pushToast("已取消"+name+"操作", state.ToastInfo, 2500*time.Millisecond)
					return
				}
				confirmActive = true
			}
		}

		if target == "daemon" && action == "update" {
			pushToast("正在更新并重启小内核，请稍候…", state.ToastInfo, 8*time.Second)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		result, err := ctrl.Run(ctx, target, action, confirmActive)
		if err != nil {
			log.Printf("astrorder-mygo: kernel %s %s failed: %v", target, action, err)
			pushToast(name+"操作失败："+err.Error(), state.ToastError, 5*time.Second)
			m.showKernelDialog(mygo.MessageError, name+"操作未完成", name+"操作未完成", err.Error())
			return
		}
		if result["ok"] != true && result["state"] != "cancelled" {
			msg, _ := result["message"].(string)
			if msg == "" {
				msg = "操作尚未生效，请稍后刷新状态或重试"
			}
			log.Printf("astrorder-mygo: kernel %s %s not ok: %s", target, action, msg)
			pushToast(name+"操作未完成："+msg, state.ToastError, 5*time.Second)
			m.showKernelDialog(mygo.MessageError, name+"操作未完成", name+"操作未完成", msg)
			return
		}
		if action == "update" && result["ok"] == true {
			msg, _ := result["message"].(string)
			if msg == "" {
				msg = "小内核更新已完成。"
			}
			log.Printf("astrorder-mygo: daemon update succeeded: %s", msg)
			pushToast(msg, state.ToastSuccess, 4*time.Second)
			m.showKernelDialog(mygo.MessageInfo, "小内核更新", msg, "")
		} else {
			pushToast(name+"操作已完成", state.ToastSuccess, 3*time.Second)
		}
	}()
}

func formatTrayShortcutLabel(title, acc string) string {
	acc = strings.TrimSpace(acc)
	if acc == "" {
		return title
	}
	return fmt.Sprintf("%s (%s)", title, acc)
}

func (m *desktopTrayManager) setupHotkeys() {
	if m == nil || m.wb == nil {
		return
	}
	quickAcc := NormalizeGlobalHotkeyAccelerator(m.wb.ShortcutBinding("quickHud"))
	recAcc := NormalizeGlobalHotkeyAccelerator(m.wb.ShortcutBinding("startMeetingRecording"))
	_ = m.ReloadHotkeys(quickAcc, recAcc)
}

// ReloadHotkeys unregisters previously registered OS global hotkeys, registers the
// updated quickHud and startMeetingRecording accelerators, updates tray menu labels,
// and notifies Workbench so duplicate window-level shortcuts (MT-04) stay disabled.
func (m *desktopTrayManager) ReloadHotkeys(quickHudAcc, recordAcc string) map[string]error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	enabled := m.hotkeysEnabled
	oldKeys := append([]string(nil), m.registered...)
	m.registered = nil
	if m.registeredByAction == nil {
		m.registeredByAction = make(map[string]string)
	}
	clear(m.registeredByAction)
	hudItem := m.menuItemQuickHUD
	recItem := m.menuItemRecord
	m.mu.Unlock()

	if trayAppReadyFn() {
		for _, acc := range oldKeys {
			trayGlobalShortcutUnregisterFn(acc)
		}
		if hudItem != nil || recItem != nil {
			hudLbl := formatTrayShortcutLabel("快捷指挥", quickHudAcc)
			recLbl := formatTrayShortcutLabel("开始 / 查看会议录音", recordAcc)
			if mygo.App.IsReady() {
				mygo.RunOnMain(func() {
					if hudItem != nil {
						hudItem.SetLabel(hudLbl)
					}
					if recItem != nil {
						recItem.SetLabel(recLbl)
					}
				})
			}
		}
	}

	if !enabled || !trayAppReadyFn() {
		if m.wb != nil {
			m.wb.shortcutLocalRev().Notify()
		}
		return nil
	}

	bindings := []struct {
		actionID string
		acc      string
		fn       func()
	}{
		{
			actionID: "quickHud",
			acc:      strings.TrimSpace(quickHudAcc),
			fn: func() {
				m.wb.ToggleDesktopHUDPanel()
			},
		},
		{
			actionID: "startMeetingRecording",
			acc:      strings.TrimSpace(recordAcc),
			fn: func() {
				m.wb.TriggerQuickRecordWithCapsule()
			},
		},
	}

	var errs map[string]error
	seenAcc := make(map[string]bool, len(bindings))
	for _, b := range bindings {
		if b.acc == "" {
			continue
		}
		normKey := strings.ToLower(b.acc)
		if seenAcc[normKey] {
			continue
		}
		seenAcc[normKey] = true
		if err := trayGlobalShortcutRegisterFn(b.acc, b.fn); err != nil {
			log.Printf("astrorder-mygo: global hotkey %s (%s) unavailable (non-fatal): %v", b.acc, b.actionID, err)
			if errs == nil {
				errs = make(map[string]error)
			}
			errs[b.acc] = err
			continue
		}
		m.mu.Lock()
		m.registered = append(m.registered, b.acc)
		m.registeredByAction[b.actionID] = b.acc
		m.mu.Unlock()
	}
	if m.wb != nil {
		m.wb.shortcutLocalRev().Notify()
	}
	return errs
}

// IsActionGloballyRegistered reports whether actionID (e.g. "startMeetingRecording",
// "quickHud") currently has an active OS-level global hotkey registration.
// Used by Workbench.registerShortcuts to disable duplicate window-level bindings (MT-04).
func (m *desktopTrayManager) IsActionGloballyRegistered(actionID string) bool {
	if m == nil || strings.TrimSpace(actionID) == "" {
		return false
	}
	m.mu.Lock()
	acc := m.registeredByAction[actionID]
	m.mu.Unlock()
	return acc != ""
}

// Close tears down any active tray icon, kernel polling goroutine, and global shortcuts.
func (m *desktopTrayManager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	tray := m.tray
	m.tray = nil
	m.hotkeysEnabled = false
	m.menuItemQuickHUD = nil
	m.menuItemRecord = nil
	pollCancel := m.pollCancel
	m.pollCancel = nil
	unclick := m.trayUnclick
	m.trayUnclick = nil
	keys := append([]string(nil), m.registered...)
	m.registered = nil
	clear(m.registeredByAction)
	m.mu.Unlock()

	if pollCancel != nil {
		pollCancel()
	}
	if unclick != nil {
		unclick()
	}
	if tray != nil {
		tray.Destroy()
	}
	if trayAppReadyFn() {
		for _, acc := range keys {
			trayGlobalShortcutUnregisterFn(acc)
		}
	}
}
