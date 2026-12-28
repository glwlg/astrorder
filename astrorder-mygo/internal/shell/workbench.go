// Package shell composes the full Astrorder MyGo M2 workbench:
// Braun ET66 NavRail + full multi-route workspace switcher (Chat, Noosphere,
// Action Inbox, Meetings & Recording, Collaboration & IM, Ops & Dev Plugins,
// Plugins Marketplace, 13-Tab Native Settings, and lazy on-demand WebHost
// Plugin Pages) + Floating Recording Capsule + Quick Command HUD Spotlight +
// opt-in Desktop Tray & Global Hotkeys + Braun LCD Performance HUD.
package shell

import (
	"context"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/chat"
	"astrorder.dev/mygo/internal/features/collab"
	"astrorder.dev/mygo/internal/features/lightbox"
	"astrorder.dev/mygo/internal/features/meetings"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/features/ops"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/features/settings"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/features/sidecar"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
	"astrorder.dev/mygo/resources/icons"
)

// WindowTitle is the clean product window title (never includes framework branding).
const WindowTitle = "星序"

const (
	noosphereGlanceBarHeight float32 = 46
	perfSampleInterval               = 250 * time.Millisecond
)

// KernelController exposes packaged desktop kernel lifecycle authority (astrorderctl)
// to the Workbench and system tray without coupling shell to OS process internals.
type KernelController interface {
	Status(ctx context.Context) (map[string]any, error)
	Run(ctx context.Context, target, action string, confirmActive bool) (map[string]any, error)
	Login(ctx context.Context) (string, error)
}

// Workbench owns the composed Astrorder MyGo M2 UI tree, multi-route switcher,
// lazy WebView host, Floating Recording Capsule, Quick Command HUD, opt-in
// Desktop Tray/Hotkeys, live API/event lifecycle, and Braun Performance HUD.
type Workbench struct {
	store  *state.Store
	client *api.Client
	perf   *perf.Collector

	webHost    *bridge.WebHost
	pluginHost *plugins_host.Host

	navRail       *sidebar.NavRail
	sidebar       *sidebar.Sidebar
	glanceBar     *noosphere.GlanceBar
	noospherePage *noosphere.Page
	inboxPage     *noosphere.InboxPage
	meetingsPage  *meetings.Page
	settingsPage  *settings.Page
	collabPage    *collab.Page
	opsPage       *ops.Page
	chatView      *chat.View
	sidecar       *sidecar.Panel
	lightbox      *lightbox.Overlay

	capsule     *capsuleState
	hud         *hudState
	tray        *desktopTrayManager
	settingsWin *settingsWindowManager
	island      attentionIslandState

	mu                  sync.Mutex
	mainWin             *mygo.Window
	invalidateFn        func()
	fallbackInvalFn     func()
	unsubStore          func()
	unsubTheme          func()
	cancel              context.CancelFunc
	resyncing           bool
	userThemeSet        bool
	lastRenderedRt      state.Route
	lastRenderedChat    bool
	prevNonPluginRt     state.Route
	prevNonPluginSub    string
	prevNonSettingsRt   state.Route
	prevNonSettingsSub  string
	lastPerfSnap        perf.Snapshot
	lastPerfSampleAt    time.Time
	openExternalFn      func(string) error
	classicWailsFn      func() error
	classicWailsAvailFn func() bool
	kernelCtrl          KernelController
	quitFn              func()
	trayRefreshFn       func()

	sessionLoadSeq   atomic.Uint64
	quotaCacheMu     sync.Mutex
	quotaFetchedAt   map[string]time.Time
	prefetchInFlight atomic.Bool
	prefetchMu       sync.Mutex
	prefetchAt       map[string]time.Time
}

// NewWorkbench constructs a fully wired M2 Workbench bound to store, client, and collector.
// Any nil store or collector is initialized with sensible defaults.
func NewWorkbench(store *state.Store, client *api.Client, collector *perf.Collector) *Workbench {
	if store == nil {
		store = state.NewStore()
	}
	if collector == nil {
		collector = perf.NewCollector(256)
	}

	store.Update(func(st *state.State) {
		if st.PlatformTag == "" {
			st.PlatformTag = api.PlatformTag()
		}
		if st.ActiveRoute == "" {
			st.ActiveRoute = state.RouteChat
		}
	})

	webHost := bridge.NewWebHost()
	if client != nil {
		if base, tok := client.Endpoint(); base != "" && tok != "" {
			webHost.SetAuthCookie(base, tok)
		}
	}
	pluginHost := plugins_host.New(webHost, client, store)

	w := &Workbench{
		store:             store,
		client:            client,
		perf:              collector,
		webHost:           webHost,
		pluginHost:        pluginHost,
		prevNonPluginRt:   state.RouteChat,
		prevNonSettingsRt: state.RouteChat,
	}

	w.capsule = newCapsuleState(w)
	w.hud = newHUDState(w)
	w.tray = newDesktopTrayManager(w)
	w.settingsWin = newSettingsWindowManager(w)

	sbCallbacks := sidebar.Callbacks{
		OnSelectSession: func(agentID, sessionID string) {
			if w.navRail != nil {
				w.navRail.CloseHoverCards()
			}
			w.SelectSession(agentID, sessionID)
		},
		OnPrefetchSession: func(agentID, sessionID string) {
			w.PrefetchSession(agentID, sessionID)
		},
		OnNewSession: func(projectID string) {
			if w.navRail != nil {
				w.navRail.CloseHoverCards()
			}
			w.CreateNewSession(projectID)
		},
		OnOpenBot: func(botID string) {
			if w.navRail != nil {
				w.navRail.CloseHoverCards()
			}
			w.OpenBot(botID)
		},
		OnSwitchMode: func(mode string) {
			w.SwitchMode(mode)
		},
		OnNavigate: func(route state.Route, subTab string) {
			w.Navigate(route, subTab)
		},
		OnReturnChatHome: func() {
			w.ReturnChatHome()
		},
		OnOpenAccountTarget: func(platform, envID string) {
			if w.opsPage != nil {
				w.opsPage.SelectAccountTarget(platform, envID)
			}
		},
		OnOpenSettings: func(tab string) {
			w.OpenSettings(tab)
		},
		OnOpenIntegration: func(item api.IntegrationItem) {
			w.OpenIntegration(item)
		},
		OnOpenQuickHUD: func() {
			w.ToggleQuickHUD()
		},
		OnToggleCapsule: func() {
			w.ToggleRecordingCapsule()
		},
		OnOpenPerfHUD: func() {
			w.TogglePerfHUD()
		},
		OnToggleTheme: func() {
			w.ToggleTheme()
		},
		OnFocusSearch: func() {
			w.Invalidate()
		},
		OnRefresh: func() {
			w.refreshAsync()
		},
		IsMeetingRecording: func() bool {
			return w.meetingsPage != nil && w.meetingsPage.IsRecordingActive()
		},
		IsGroupsBusy: func() bool {
			return w.collabPage != nil && w.collabPage.HasActiveGroupTask()
		},
		RenderPeekContent: func(c *ui.Context) {
			if w.sidebar != nil {
				w.sidebar.ViewPeekContent(c)
			}
		},
	}

	w.navRail = sidebar.NewNavRail(store, client, sbCallbacks)
	w.sidebar = sidebar.NewSidebar(store, client, sbCallbacks)
	w.glanceBar = noosphere.NewGlanceBar(store, client, func(agentID, sessionID string) {
		w.selectNoosphereHomeSession(agentID, sessionID)
	})
	w.noospherePage = noosphere.NewPage(store, client, noosphere.PageCallbacks{
		OnOpenSession: func(agentID, sessionID string) {
			w.OpenSessionInChat(agentID, sessionID)
		},
		OnBackToChat: func() {
			w.Navigate(state.RouteChat, "")
		},
	})
	w.inboxPage = noosphere.NewInboxPage(store, client, func(agentID, sessionID string) {
		w.OpenSessionInChat(agentID, sessionID)
	})
	w.meetingsPage = meetings.NewPage(store, client)
	w.settingsPage = settings.NewPage(store, client, collector, settings.Callbacks{
		OnOpenPluginPage: func(pluginID, pageID, title, targetURL string) {
			w.OpenPluginPage(pluginID, pageID, title, targetURL)
		},
		OnToggleTheme: func() {
			w.ToggleTheme()
		},
		OnTogglePerfHUD: func() {
			w.TogglePerfHUD()
		},
		OnClose: func() {
			w.CloseSettings()
		},
	})
	w.collabPage = collab.NewPage(store, client, collab.Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			w.OpenSessionInChat(agentID, sessionID)
		},
	})
	w.opsPage = ops.NewPage(store, client, ops.Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			w.OpenSessionInChat(agentID, sessionID)
		},
		OnOpenWebViewer: func(title, targetURL string) {
			w.OpenPluginPage("web-viewer", "viewer", title, targetURL)
		},
	})
	w.chatView = chat.New(store, client, chat.Callbacks{
		OnOpenSidecar: func(tab state.SidecarTab) {
			if tab == state.SidecarFiles {
				var selFile string
				w.store.Read(func(st *state.State) { selFile = strings.TrimSpace(st.Sidecar.SelectedFilePath) })
				if selFile != "" {
					w.sidecar.OpenFile(selFile)
					w.Invalidate()
					return
				}
			}
			w.sidecar.OpenTab(tab)
			w.Invalidate()
		},
		OnSelectSession: func(agentID, sessionID string) {
			w.SelectSession(agentID, sessionID)
		},
		OnOpenLightbox: func(imgs []state.LightboxImage, idx int) {
			w.store.OpenLightbox(imgs, idx)
			w.Invalidate()
		},
		OnOpenStudio: func() {
			w.Navigate(state.RouteCollab, state.CollabTabStage)
		},
	})
	w.sidecar = sidecar.New(store, client)
	w.sidecar.SetPluginHost(w.pluginHost)
	w.sidecar.SetOpsPage(w.opsPage)
	w.sidecar.SetOnNavigate(func(route state.Route, subTab string) {
		w.Navigate(route, subTab)
	})
	w.lightbox = lightbox.New(store, client)

	w.unsubStore = store.Subscribe(func() {
		w.Invalidate()
	})

	return w
}

// Store returns the underlying reactive state store.
func (w *Workbench) Store() *state.Store { return w.store }

// Client returns the configured Astrorder API client (may be nil in offline tests).
func (w *Workbench) Client() *api.Client { return w.client }

// Perf returns the rolling frame & memory collector backing the Perf HUD.
func (w *Workbench) Perf() *perf.Collector { return w.perf }

// WebHost returns the lazy on-demand WebView host bridge.
func (w *Workbench) WebHost() *bridge.WebHost { return w.webHost }

// PluginHost returns the Dynamic Plugin & Heavy Web Viewer Host.
func (w *Workbench) PluginHost() *plugins_host.Host { return w.pluginHost }

// ChatView returns the composed chat view.
func (w *Workbench) ChatView() *chat.View { return w.chatView }

// Sidebar returns the composed session sidebar.
func (w *Workbench) Sidebar() *sidebar.Sidebar { return w.sidebar }

// NoospherePage returns the full Noosphere Unified Home page.
func (w *Workbench) NoospherePage() *noosphere.Page { return w.noospherePage }

// InboxPage returns the Action Inbox page.
func (w *Workbench) InboxPage() *noosphere.InboxPage { return w.inboxPage }

// MeetingsPage returns the Meetings & Recording page.
func (w *Workbench) MeetingsPage() *meetings.Page { return w.meetingsPage }

// SettingsPage returns the 13-Tab Native Settings Workbench page.
func (w *Workbench) SettingsPage() *settings.Page { return w.settingsPage }

// CollabPage returns the Collaboration & IM Suite page.
func (w *Workbench) CollabPage() *collab.Page { return w.collabPage }

// OpsPage returns the Ops & Developer Plugins Suite page.
func (w *Workbench) OpsPage() *ops.Page { return w.opsPage }

// Sidecar returns the right-hand Sidecar panel and launcher strip controller.
func (w *Workbench) Sidecar() *sidecar.Panel { return w.sidecar }

// SetInvalidate binds the window invalidation callback triggered on store updates.
func (w *Workbench) SetInvalidate(fn func()) {
	w.mu.Lock()
	w.invalidateFn = fn
	w.mu.Unlock()
}

// Invalidate requests a repaint of the attached window or headless UI surface.
func (w *Workbench) Invalidate() {
	w.mu.Lock()
	fn := w.invalidateFn
	if fn == nil {
		fn = w.fallbackInvalFn
	}
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
	if w.settingsWin != nil {
		w.settingsWin.Invalidate()
	}
}

// AttachWindow binds a live mygo.Window to the Workbench, attaching the lazy WebHost,
// synchronizing system dark/light appearance, and wiring window invalidation.
func (w *Workbench) AttachWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	w.mu.Lock()
	w.mainWin = win
	w.mu.Unlock()

	if w.webHost != nil {
		w.webHost.SetWindow(win)
	}
	w.SetInvalidate(win.Invalidate)
	if win.Title() != WindowTitle {
		win.SetTitle(WindowTitle)
	}
	if iconBytes, err := icons.FS.ReadFile("raster/brand-logo.png"); err == nil && len(iconBytes) > 0 {
		_ = win.SetIcon(iconBytes)
	}
	if mygo.App.IsReady() {
		w.SyncSystemTheme()
		off := mygo.Theme.OnUpdated(func() {
			w.mu.Lock()
			override := w.userThemeSet
			w.mu.Unlock()
			if !override && mygo.App.IsReady() {
				w.store.SetDark(mygo.Theme.IsDark())
			}
		})
		w.mu.Lock()
		if w.unsubTheme != nil {
			w.unsubTheme()
		}
		w.unsubTheme = off
		w.mu.Unlock()
	}
}

// SetupDesktop activates opt-in desktop tray icon and OS global hotkeys.
func (w *Workbench) SetupDesktop(opts DesktopOptions) {
	if w.tray != nil {
		w.tray.Setup(opts)
	}
}

// FocusMainWindow brings the attached desktop main window to the foreground,
// restoring it first if it was minimized or hidden in the system tray.
func (w *Workbench) FocusMainWindow() {
	w.mu.Lock()
	win := w.mainWin
	w.mu.Unlock()
	if win != nil {
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
	}
}

// OpenBot opens the Specialist Bots workspace and pre-selects botID.
func (w *Workbench) OpenBot(botID string) {
	botID = strings.TrimSpace(botID)
	if botID != "" {
		w.store.Update(func(st *state.State) {
			st.SelectedBotID = botID
		})
	}
	w.Navigate(state.RouteCollab, state.CollabTabBots)
}

// SetClassicWailsLauncher registers the platform callback that launches the preserved
// classic Wails WebView desktop edition (Astrorder-Wails.exe).
func (w *Workbench) SetClassicWailsLauncher(fn func() error) {
	w.mu.Lock()
	w.classicWailsFn = fn
	w.mu.Unlock()
}

// SetClassicWailsAvailable registers a probe reporting whether a classic Wails
// desktop binary is available next to this installation.
func (w *Workbench) SetClassicWailsAvailable(fn func() bool) {
	w.mu.Lock()
	w.classicWailsAvailFn = fn
	w.mu.Unlock()
}

// HasClassicWails reports whether a classic Wails desktop binary can be launched.
func (w *Workbench) HasClassicWails() bool {
	w.mu.Lock()
	avail := w.classicWailsAvailFn
	launcher := w.classicWailsFn
	w.mu.Unlock()
	if avail != nil {
		return avail()
	}
	return launcher != nil
}

// LaunchClassicWails launches the preserved classic Wails WebView client and
// surfaces toast feedback to the user.
func (w *Workbench) LaunchClassicWails() error {
	w.mu.Lock()
	fn := w.classicWailsFn
	w.mu.Unlock()
	if fn == nil {
		err := fmt.Errorf("当前环境未找到经典版客户端（Astrorder-Wails.exe）")
		w.store.PushToast(err.Error(), state.ToastWarning, 4*time.Second)
		return err
	}
	if err := fn(); err != nil {
		w.store.PushToast("无法打开经典版（Wails WebView）："+err.Error(), state.ToastError, 4500*time.Millisecond)
		return err
	}
	w.store.PushToast("正在启动经典版（Wails WebView）…", state.ToastSuccess, 3*time.Second)
	return nil
}

// SetKernelController attaches the packaged astrorderctl controller for tray status & actions.
func (w *Workbench) SetKernelController(ctrl KernelController) {
	w.mu.Lock()
	w.kernelCtrl = ctrl
	w.mu.Unlock()
}

func (w *Workbench) kernelController() KernelController {
	w.mu.Lock()
	ctrl := w.kernelCtrl
	w.mu.Unlock()
	return ctrl
}

// SetQuitHandler registers the explicit quit callback used by tray "退出星序".
func (w *Workbench) SetQuitHandler(fn func()) {
	w.mu.Lock()
	w.quitFn = fn
	w.mu.Unlock()
}

// RequestQuit performs an explicit application quit (bypassing close-to-tray).
func (w *Workbench) RequestQuit() {
	w.mu.Lock()
	fn := w.quitFn
	w.mu.Unlock()
	if fn != nil {
		fn()
		return
	}
	if mygo.App.IsReady() {
		mygo.App.Quit()
	}
}

func (w *Workbench) setTrayRefresh(fn func()) {
	w.mu.Lock()
	w.trayRefreshFn = fn
	w.mu.Unlock()
}

// RefreshTrayStatus nudges the desktop tray status poller to query kernels immediately.
func (w *Workbench) RefreshTrayStatus() {
	w.mu.Lock()
	fn := w.trayRefreshFn
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// UpdateEndpoint updates the backend URL/token atomically (e.g. after packaged startup
// finishes booting kernels and fetching a live auth token) and reconnects cleanly.
func (w *Workbench) UpdateEndpoint(ctx context.Context, baseURL, token string) {
	if w.client == nil {
		return
	}
	prevURL, prevTok := w.client.Endpoint()
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	if baseURL == "" {
		baseURL = prevURL
	}
	if token == "" {
		token = prevTok
	}
	w.client.SetEndpoint(baseURL, token)
	if w.webHost != nil && baseURL != "" && token != "" {
		w.webHost.SetAuthCookie(baseURL, token)
	}
	var connected bool
	w.store.Read(func(st *state.State) {
		connected = st.Connected
	})
	if !connected || baseURL != prevURL || token != prevTok {
		w.Start(ctx)
	}
}

// SyncSystemTheme reads mygo.Theme.IsDark() when running inside a live mygo.App
// and applies it to store.Dark unless the user explicitly toggled theme already.
func (w *Workbench) SyncSystemTheme() {
	if !mygo.App.IsReady() {
		return
	}
	w.mu.Lock()
	override := w.userThemeSet
	w.mu.Unlock()
	if override {
		return
	}
	w.store.SetDark(mygo.Theme.IsDark())
}

// ToggleTheme switches Light/Dark mode and syncs the native window appearance if active.
func (w *Workbench) ToggleTheme() {
	w.mu.Lock()
	w.userThemeSet = true
	w.mu.Unlock()

	var dark bool
	w.store.Update(func(st *state.State) {
		st.Dark = !st.Dark
		dark = st.Dark
	})
	if mygo.App.IsReady() {
		if dark {
			mygo.Theme.SetSource(mygo.ThemeDark)
		} else {
			mygo.Theme.SetSource(mygo.ThemeLight)
		}
	}
	if w.capsule != nil {
		w.capsule.invalidate()
	}
}

// TogglePerfHUD toggles the floating Braun LCD Performance HUD badge.
func (w *Workbench) TogglePerfHUD() {
	w.store.TogglePerfHUD()
}

// ToggleQuickHUD toggles the in-window Braun Spotlight Quick Command HUD overlay.
func (w *Workbench) ToggleQuickHUD() {
	if w.hud != nil {
		w.hud.Toggle()
	}
}

// OpenQuickHUD opens the Braun Spotlight Quick Command HUD overlay.
func (w *Workbench) OpenQuickHUD() {
	if w.hud != nil {
		w.hud.openFresh()
	}
}

// CloseQuickHUD closes any open Quick Command HUD overlay or desktop panel.
func (w *Workbench) CloseQuickHUD() {
	if w.hud != nil {
		w.hud.Close()
	}
}

// QuickHUDOpen reports whether the in-window Quick Command HUD is open.
func (w *Workbench) QuickHUDOpen() bool {
	return w.hud != nil && w.hud.IsOpen()
}

// ToggleDesktopHUDPanel toggles the native desktop Spotlight panel (or in-window HUD fallback).
func (w *Workbench) ToggleDesktopHUDPanel() {
	if w.hud != nil {
		w.hud.ToggleDesktopPanel()
	}
}

// ToggleRecordingCapsule shows or hides the Floating Recording Capsule window/overlay.
func (w *Workbench) ToggleRecordingCapsule() {
	if w.capsule != nil {
		w.capsule.Toggle()
	}
}

// ShowRecordingCapsule ensures the Floating Recording Capsule is visible.
func (w *Workbench) ShowRecordingCapsule() {
	if w.capsule != nil {
		w.capsule.Show()
	}
}

// HideRecordingCapsule hides the Floating Recording Capsule without stopping recording.
func (w *Workbench) HideRecordingCapsule() {
	if w.capsule != nil {
		w.capsule.Hide()
	}
}

// CapsuleVisible reports whether the Floating Recording Capsule is currently visible.
func (w *Workbench) CapsuleVisible() bool {
	return w.capsule != nil && w.capsule.Visible()
}

// TriggerQuickRecordWithCapsule executes Ctrl+Alt+R quick-record toggle on Meetings
// and pops up the Floating Recording Capsule immediately.
func (w *Workbench) TriggerQuickRecordWithCapsule() {
	if w.meetingsPage != nil {
		w.meetingsPage.TriggerQuickRecord()
	}
	if w.capsule != nil {
		w.capsule.NotifyQuickRecordTriggered()
	}
}

// Navigate switches the top-level Astrorder route and sub-tab, automatically releasing
// any active embedded WebView2 process whenever leaving RoutePluginPage.
// If a shortcut/HUD opens one of the 5 developer plugins (bastion/colab/gitlab/sentinel/dbx),
// it automatically switches to RouteChat and opens that plugin directly in the Right Sidecar!
func (w *Workbench) Navigate(route state.Route, subTab string) {
	if route == "" {
		route = state.RouteChat
	}
	if route == state.RouteSettings {
		w.OpenSettings(subTab)
		return
	}
	if route == state.RouteOps {
		// Only pure Sidecar-only developer plugins (bastion, gitlab, dbx) redirect to
		// Right Sidecar on RouteChat; colab (算力) and web-sentinel (哨兵) are full
		// standalone Left NavRail pages matching plugins/official/*/plugin.json.
		if sidecarTab, ok := sidecar.SidecarOnlyPluginTabFromOpsTab(subTab); ok {
			curRoute, _ := w.store.CurrentRoute()
			if curRoute == state.RoutePluginPage {
				w.releasePluginWebView()
			}
			w.mu.Lock()
			w.prevNonPluginRt = state.RouteChat
			w.prevNonPluginSub = ""
			w.prevNonSettingsRt = state.RouteChat
			w.prevNonSettingsSub = ""
			w.mu.Unlock()
			w.store.Navigate(state.RouteChat, "")
			if w.sidecar != nil {
				w.sidecar.OpenTab(sidecarTab)
			}
			w.Invalidate()
			return
		}
	}

	curRoute, _ := w.store.CurrentRoute()
	if curRoute == state.RoutePluginPage && route != state.RoutePluginPage {
		w.releasePluginWebView()
	}
	if curRoute == state.RouteChat && route != state.RouteChat && route != state.RoutePluginPage && w.sidecar != nil {
		w.sidecar.ReleasePreview()
	}
	if route != state.RoutePluginPage {
		effSub := strings.TrimSpace(subTab)
		if effSub == "" {
			effSub = state.DefaultSubTab(route)
		}
		w.mu.Lock()
		w.prevNonPluginRt = route
		w.prevNonPluginSub = effSub
		if route != state.RouteSettings {
			w.prevNonSettingsRt = route
			w.prevNonSettingsSub = effSub
		}
		w.mu.Unlock()
	}

	w.store.Navigate(route, subTab)
	w.syncPageSubTab(route, subTab)
	w.Invalidate()
}

// OpenSettings opens the dedicated standalone native Settings window ("星序 · 设置")
// on Desktop when mygo.App is ready, or gracefully falls back to in-window RouteSettings
// on Browser WASM and headless ui.NewTester environments.
func (w *Workbench) OpenSettings(tab string) {
	tab = strings.TrimSpace(tab)
	if tab == "" {
		tab = state.SettingsTabGeneral
	}
	curRoute, curSub := w.store.CurrentRoute()
	if curRoute != state.RouteSettings && curRoute != state.RoutePluginPage {
		w.mu.Lock()
		w.prevNonSettingsRt = curRoute
		w.prevNonSettingsSub = curSub
		w.mu.Unlock()
	}

	// Desktop standalone native window path (when mygo.App.IsReady()).
	if w.settingsWin != nil && w.settingsWin.Open(tab) {
		if rt, _ := w.store.CurrentRoute(); rt == state.RouteSettings {
			w.mu.Lock()
			prevRt := w.prevNonSettingsRt
			prevSub := w.prevNonSettingsSub
			w.mu.Unlock()
			if prevRt == "" || prevRt == state.RouteSettings {
				prevRt = state.RouteChat
				prevSub = ""
			}
			w.store.Navigate(prevRt, prevSub)
		}
		w.Invalidate()
		return
	}

	// Browser WASM & headless test fallback: crisp in-window RouteSettings.
	if curRoute == state.RoutePluginPage {
		w.releasePluginWebView()
	}
	if curRoute == state.RouteChat && w.sidecar != nil {
		w.sidecar.ReleasePreview()
	}
	w.mu.Lock()
	w.prevNonPluginRt = state.RouteSettings
	w.prevNonPluginSub = tab
	w.mu.Unlock()
	w.store.OpenSettings(tab)
	if w.settingsPage != nil {
		w.settingsPage.SetTab(tab)
	}
	w.Invalidate()
}

// CloseSettings hides the standalone Desktop Settings window if open, or returns
// to the previous non-settings route when Settings is mounted in-window.
func (w *Workbench) CloseSettings() {
	if w.settingsWin != nil && w.settingsWin.IsOpen() {
		w.settingsWin.Hide()
		return
	}
	w.mu.Lock()
	prevRt := w.prevNonSettingsRt
	prevSub := w.prevNonSettingsSub
	w.mu.Unlock()
	if prevRt == "" || prevRt == state.RouteSettings || prevRt == state.RoutePluginPage {
		prevRt = state.RouteChat
		prevSub = ""
	}
	w.Navigate(prevRt, prevSub)
}

// OpenPluginPage mounts a heavy Web viewer or dynamic ESM extension page on RoutePluginPage.
func (w *Workbench) OpenPluginPage(pluginID, pageID, title, targetURL string) {
	curRoute, curSub := w.store.CurrentRoute()
	if curRoute != state.RoutePluginPage {
		w.mu.Lock()
		w.prevNonPluginRt = curRoute
		w.prevNonPluginSub = curSub
		w.mu.Unlock()
	}
	if w.sidecar != nil {
		w.sidecar.ClearPreviewActive()
	}
	w.store.OpenPluginPage(pluginID, pageID, title, targetURL)
	w.Invalidate()
}

// OpenIntegration launches an external sidebar integration either in the system browser
// (when open_mode == "external") or embedded live inside RoutePluginPage (Desktop WebView2 / WASM iframe).
func (w *Workbench) OpenIntegration(item api.IntegrationItem) {
	targetURL := strings.TrimSpace(item.URL)
	if targetURL == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(item.OpenMode), "external") {
		if err := w.openExternalURL(targetURL); err != nil {
			w.store.PushToast("无法在浏览器中打开: "+err.Error(), state.ToastWarning, 3*time.Second)
		}
		return
	}
	displayName := strings.TrimSpace(item.Name)
	if displayName == "" {
		if parsed, err := url.Parse(targetURL); err == nil && parsed.Hostname() != "" {
			displayName = parsed.Hostname()
		} else {
			displayName = targetURL
		}
	}
	id := strings.TrimSpace(item.ID)
	if id == "" {
		id = displayName
	}
	w.OpenPluginPage("integration-"+id, id, displayName, targetURL)
}

func (w *Workbench) openExternalURL(targetURL string) (err error) {
	w.mu.Lock()
	fn := w.openExternalFn
	w.mu.Unlock()
	if fn != nil {
		return fn(targetURL)
	}
	if !mygo.App.IsReady() {
		return nil
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return mygo.Shell.OpenExternal(targetURL)
}

// OpenPluginBySummary launches any official or third-party plugin via its native M2 route
// or on-demand RoutePluginPage host.
func (w *Workbench) OpenPluginBySummary(pl api.PluginSummary) {
	route, subTab, viewer := resolvePluginToRouteOrViewer(pl)
	if route != "" {
		w.Navigate(route, subTab)
		return
	}
	if viewer != nil {
		w.OpenPluginPage(viewer.PluginID, viewer.PageID, viewer.Title, viewer.TargetURL)
	}
}

// NavigateBackFromPluginPage releases any active WebView2 and returns to the prior route.
func (w *Workbench) NavigateBackFromPluginPage() {
	w.releasePluginWebView()
	w.mu.Lock()
	prevRt := w.prevNonPluginRt
	prevSub := w.prevNonPluginSub
	w.mu.Unlock()
	if prevRt == "" || prevRt == state.RoutePluginPage {
		prevRt = state.RoutePlugins
		prevSub = ""
	}
	w.Navigate(prevRt, prevSub)
}

func (w *Workbench) releasePluginWebView() {
	if w.pluginHost != nil {
		w.pluginHost.Release()
	} else if w.webHost != nil {
		w.webHost.Release()
	}
}

func (w *Workbench) syncPageSubTab(route state.Route, subTab string) {
	sub := strings.TrimSpace(subTab)
	switch route {
	case state.RouteNoosphere:
		if sub != "" && sub != state.NoosphereTabChat && w.noospherePage != nil {
			// Store already holds subTab; refresh overview cleanly if client connected.
			if w.client != nil {
				w.noospherePage.Refresh()
			}
		} else if w.glanceBar != nil && w.client != nil {
			w.glanceBar.Refresh()
		}
	case state.RouteInbox:
		if w.inboxPage != nil && w.client != nil {
			w.inboxPage.Refresh()
		}
	case state.RouteCollab:
		if sub != "" && w.collabPage != nil {
			w.collabPage.SetTab(sub)
		}
	case state.RouteOps:
		if sub != "" && w.opsPage != nil {
			w.opsPage.SetTab(sub)
		}
	case state.RouteSettings:
		if w.settingsPage != nil {
			if sub == "" {
				sub = state.SettingsTabGeneral
			}
			w.settingsPage.SetTab(sub)
		}
	}
}

// OpenSessionInChat navigates back to RouteChat and activates the specified session.
func (w *Workbench) OpenSessionInChat(agentID, sessionID string) {
	w.Navigate(state.RouteChat, "")
	w.SelectSession(agentID, sessionID)
}

// Start launches the live backend hydration and real-time event loop:
// Bootstrap -> Preferences / Noosphere Glance / Model Quota / Extensions / PluginSettings ->
// auto-select most recent active session -> load details -> SubscribeEvents.
func (w *Workbench) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)

	w.mu.Lock()
	if w.cancel != nil {
		w.cancel()
	}
	w.cancel = cancel
	w.mu.Unlock()

	if w.client == nil {
		return
	}

	go w.runLifecycle(runCtx)
}

// Stop cancels active background loops, releases embedded WebViews, closes desktop overlays/tray,
// and releases audio/collab handles.
func (w *Workbench) Stop() {
	w.mu.Lock()
	cancel := w.cancel
	w.cancel = nil
	unsubTheme := w.unsubTheme
	w.unsubTheme = nil
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if w.store != nil {
		_ = w.store.FlushComposerDrafts()
	}
	if unsubTheme != nil {
		unsubTheme()
	}
	w.releasePluginWebView()
	if w.sidecar != nil {
		w.sidecar.Release()
	}
	if w.meetingsPage != nil {
		w.meetingsPage.Close()
	}
	if w.collabPage != nil {
		w.collabPage.Close()
	}
	if w.capsule != nil {
		w.capsule.Close()
	}
	if w.hud != nil {
		w.hud.ClosePlatform()
	}
	if w.tray != nil {
		w.tray.Close()
	}
	if w.settingsWin != nil {
		w.settingsWin.Close()
	}
}

func (w *Workbench) runLifecycle(ctx context.Context) {
	// 1. Initial hydration: Bootstrap + Preferences + Noosphere Glance + Model Quota + Plugins.
	cursor := w.hydrateInitial(ctx)

	if ctx.Err() != nil {
		return
	}

	// 2. Real-time WebSocket / SSE event stream feeding store.ApplyEvent -> win.Invalidate().
	w.client.SubscribeEvents(
		ctx,
		func(ev api.EventEnvelope) {
			w.store.ApplyEvent(ev)
			var needResync bool
			w.store.Read(func(st *state.State) {
				needResync = st.ResyncRequired
			})
			if needResync {
				w.triggerResync(ctx)
			}
		},
		api.WithInitialCursor(cursor),
		api.WithOnStatus(func(connected bool, err error) {
			errStr := ""
			if err != nil && !connected {
				errStr = err.Error()
			}
			w.store.Update(func(st *state.State) {
				st.Connected = connected
				st.ConnectionError = errStr
			})
		}),
	)
}

func (w *Workbench) hydrateInitial(ctx context.Context) int64 {
	// Fast Critical Path:
	// - Run Bootstrap + fast local SQLite metadata endpoints concurrently (NEVER wait on slow 8s+ GetModelQuota!).
	// - The INSTANT Bootstrap finishes, immediately apply it, pick the active session, show the loading skeleton,
	//   and fire loadSessionDetails(limit=50) without waiting for any other RPC!
	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var (
		realmID string
		nooMode bool
	)
	w.store.Read(func(st *state.State) {
		realmID = st.Noosphere.ActiveRealmID
		nooMode = st.ActiveRoute == state.RouteNoosphere || (st.Noosphere.ActiveView != "" && st.Noosphere.ActiveView != "chat")
	})

	// Detached slow external quota call (never blocks initial render, messages, or WS connect).
	go func() {
		qCtx, qCancel := context.WithTimeout(ctx, 12*time.Second)
		defer qCancel()
		if quotaResp, err := w.client.GetModelQuota(qCtx, "", ""); err == nil {
			if sum := api.SummarizeQuota(&quotaResp); sum != nil && quotaResp.Model != "" {
				w.store.SetModelQuota(quotaResp.Model, *sum)
			}
		}
	}()

	var (
		wg             sync.WaitGroup
		todosCnt       int
		todosErr       error
		meetCnt        int
		meetErr        error
		bootApplied    atomic.Bool
		sessionStarted atomic.Bool
	)

	wg.Add(10)
	go func() {
		defer wg.Done()
		boot, err := w.client.Bootstrap(reqCtx)
		if err != nil {
			w.store.Update(func(st *state.State) {
				st.Connected = false
				st.ConnectionError = err.Error()
			})
			return
		}
		w.store.ApplyBootstrap(boot)
		w.store.Update(func(st *state.State) {
			st.Connected = true
			st.ConnectionError = ""
		})
		bootApplied.Store(true)

		// Immediately select active session & start fetching messages (~50ms from cold start!).
		agentID, sessionID := w.ensureActiveSession(reqCtx, nooMode, realmID)
		if agentID != "" && sessionID != "" {
			sessionStarted.Store(true)
			w.markSessionLoadingIfUncached(agentID, sessionID)
			go w.loadSessionDetails(ctx, agentID, sessionID)
		}
	}()
	go func() {
		defer wg.Done()
		if prefs, err := w.client.GetPreferences(reqCtx); err == nil {
			w.store.ApplyPreferences(prefs)
		}
	}()
	go func() {
		defer wg.Done()
		if glance, err := w.client.GetNoosphereGlance(reqCtx, realmID); err == nil {
			w.store.Update(func(st *state.State) {
				st.Noosphere.Glance = glance
				if glance.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" {
					st.Noosphere.ActiveRealmID = glance.ActiveRealmID
				}
			})
		}
	}()
	go func() {
		defer wg.Done()
		if exts, err := w.client.ListExtensions(reqCtx); err == nil && len(exts) > 0 {
			w.store.SetPluginCatalog(exts)
		}
	}()
	go func() {
		defer wg.Done()
		if plugCfg, err := w.client.GetPluginSettings(reqCtx); err == nil {
			if len(plugCfg.Enabled) > 0 {
				w.store.SetEnabledPlugins(plugCfg.Enabled)
			}
			if officeKeys, officeWorkspaces, hasOfficeCfg := parseOfficeWorkspaceModeConfig(plugCfg.Configs); hasOfficeCfg {
				w.store.Update(func(st *state.State) {
					st.OfficeProjectKeys = officeKeys
					st.OfficeProjectWorkspaces = officeWorkspaces
				})
			}
		}
	}()
	go func() {
		defer wg.Done()
		if integrations, err := w.client.ListIntegrations(reqCtx); err == nil {
			w.store.SetIntegrations(integrations)
		}
	}()
	go func() {
		defer wg.Done()
		if conciergeState, err := w.client.GetConciergeState(reqCtx); err == nil {
			w.store.Update(func(st *state.State) {
				st.Noosphere.ConciergeBound = conciergeState.BoundMode
			})
		}
	}()
	go func() {
		defer wg.Done()
		_, todosCnt, todosErr = w.client.ListTodos(reqCtx)
	}()
	go func() {
		defer wg.Done()
		_, meetCnt, meetErr = w.client.ListMeetingActionItems(reqCtx, "open")
	}()
	go func() {
		defer wg.Done()
		if bots, err := w.client.ListBots(reqCtx); err == nil {
			w.store.Update(func(st *state.State) {
				st.Bots = append([]api.BotSummary(nil), bots...)
			})
		}
	}()
	wg.Wait()

	if todosErr == nil || meetErr == nil {
		totalOpen := 0
		if todosErr == nil && todosCnt > 0 {
			totalOpen += todosCnt
		}
		if meetErr == nil && meetCnt > 0 {
			totalOpen += meetCnt
		}
		w.store.Update(func(st *state.State) {
			st.PendingInboxCount = totalOpen
		})
	}

	if bootApplied.Load() && !sessionStarted.Load() {
		agentID, sessionID := w.ensureActiveSession(reqCtx, nooMode, realmID)
		if agentID != "" && sessionID != "" {
			w.markSessionLoadingIfUncached(agentID, sessionID)
			go w.loadSessionDetails(ctx, agentID, sessionID)
		}
	}

	// Refresh active non-chat route cleanly if user navigated during bootstrap.
	curRt, curSub := w.store.CurrentRoute()
	if curRt != state.RouteChat {
		w.syncPageSubTab(curRt, curSub)
	}

	var cursor int64
	w.store.Read(func(st *state.State) {
		cursor = st.Cursor
	})
	return cursor
}

func (w *Workbench) markSessionLoadingIfUncached(agentID, sessionID string) {
	if w.store.HydrateCachedMessages(agentID, sessionID) {
		return
	}
	key := api.ScopeKey(agentID, sessionID)
	var alreadyLoaded bool
	w.store.Read(func(st *state.State) {
		alreadyLoaded = st.MessagesLoaded[key] || len(st.Messages[key]) > 0
	})
	if !alreadyLoaded {
		w.store.SetMessagesLoading(agentID, sessionID, true)
	}
}

func (w *Workbench) ensureActiveSession(ctx context.Context, noosphereMode bool, realmID string) (string, string) {
	var curKey string
	var curSess api.Session
	var hasCur bool
	var lastSess api.Session
	var hasLast bool
	var allSessions []api.Session

	w.store.Read(func(st *state.State) {
		curKey = st.ActiveSessionKey
		curSess, hasCur = st.Sessions[curKey]
		if lastKey := strings.TrimSpace(st.LastActiveSessionKey); lastKey != "" {
			lastSess, hasLast = st.Sessions[lastKey]
		}
		allSessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			allSessions = append(allSessions, s)
		}
	})
	if hasCur && !curSess.Archived {
		return curSess.AgentID, curSess.ID
	}

	if noosphereMode && w.client != nil {
		if found, err := w.client.LookupNoosphereChatSession(ctx, allSessions, realmID); err == nil && found != nil && found.ID != "" && found.AgentID != "" {
			w.store.SetActiveSession(found.AgentID, found.ID)
			return found.AgentID, found.ID
		}
	}

	if hasLast && !lastSess.Archived && !state.IsHiddenRailSession(lastSess) && lastSess.AgentID != "" && lastSess.ID != "" {
		w.store.SetActiveSession(lastSess.AgentID, lastSess.ID)
		return lastSess.AgentID, lastSess.ID
	}

	filtered := w.store.FilteredSessions(time.Now())
	if len(filtered) == 0 {
		return "", ""
	}
	chosen := filtered[0]
	for _, s := range filtered {
		if s.Status == "running" || s.Status == "waiting_approval" {
			chosen = s
			break
		}
	}
	w.store.SetActiveSession(chosen.AgentID, chosen.ID)
	return chosen.AgentID, chosen.ID
}

// SelectSession switches the active session, marks it read, and loads its
// messages, models, model quotas, usage, git status, and project draft shelf.
func (w *Workbench) SelectSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}

	var wasUnread bool
	var cursor int64
	key := api.ScopeKey(agentID, sessionID)
	w.store.Read(func(st *state.State) {
		wasUnread = st.UnreadSessions[key]
		cursor = st.Cursor
	})

	w.store.SetActiveSession(agentID, sessionID)

	if w.client == nil {
		return
	}

	// Hydrate persisted client transcript cache immediately (<2ms instant paint) before
	// deciding whether to display the loading skeleton; background ListMessages still
	// revalidates silently right after!
	w.markSessionLoadingIfUncached(agentID, sessionID)

	// Mark read in a separate fire-and-forget goroutine so it NEVER delays ListMessages!
	if wasUnread {
		go func() {
			rCtx, rCancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer rCancel()
			_, _ = w.client.MarkSessionRead(rCtx, key, api.SessionReadMarker{
				NoticeKey: key,
				Cursor:    cursor,
			})
		}()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		w.loadSessionDetails(ctx, agentID, sessionID)
	}()
}

// PrefetchSession silently warms an inactive session's first 50 messages on sidebar hover
// (max 1 concurrent in-flight request, skipped if already in memory or local disk cache).
func (w *Workbench) PrefetchSession(agentID, sessionID string) {
	if w == nil || w.client == nil || w.store == nil {
		return
	}
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	key := api.ScopeKey(agentID, sessionID)
	if w.store.HasCachedMessages(agentID, sessionID) {
		return
	}
	w.prefetchMu.Lock()
	if w.prefetchAt == nil {
		w.prefetchAt = make(map[string]time.Time)
	}
	if last, ok := w.prefetchAt[key]; ok && time.Since(last) < 60*time.Second {
		w.prefetchMu.Unlock()
		return
	}
	if !w.prefetchInFlight.CompareAndSwap(false, true) {
		w.prefetchMu.Unlock()
		return
	}
	w.prefetchAt[key] = time.Now()
	w.prefetchMu.Unlock()

	go func() {
		defer w.prefetchInFlight.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		msgs, nextCursor, err := w.client.ListMessages(ctx, sessionID, agentID, "", 50)
		if err != nil {
			return
		}
		var alreadyLoaded bool
		w.store.Read(func(st *state.State) {
			alreadyLoaded = st.MessagesLoaded[key] && len(st.Messages[key]) > 0
		})
		if !alreadyLoaded {
			w.store.SetMessages(agentID, sessionID, msgs, nextCursor)
		}
	}()
}

// loadSessionDetails fetches messages, models, active quota, usage, git status, and draft shelf
// for the given session, ignoring stale responses if the user switched sessions mid-flight.
func (w *Workbench) loadSessionDetails(parentCtx context.Context, agentID, sessionID string) {
	if w.client == nil || agentID == "" || sessionID == "" {
		return
	}
	seq := w.sessionLoadSeq.Add(1)
	key := api.ScopeKey(agentID, sessionID)

	var sess api.Session
	var hasSess bool
	var projectID string
	w.store.Read(func(st *state.State) {
		sess, hasSess = st.Sessions[key]
		projectID = resolveProjectIDLocked(st, sess)
	})
	if !hasSess {
		sess = api.Session{ID: sessionID, AgentID: agentID}
	}
	isDormant := sess.Status != "running" && sess.Status != "waiting_approval"

	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	// Renew backend view lease asynchronously so app-server keeps this session warm.
	go func() {
		vCtx, vCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer vCancel()
		_ = w.client.RenewSessionView(vCtx, sessionID, agentID)
	}()

	var wg sync.WaitGroup
	msgsDone := make(chan struct{})

	// 1. Transcript messages (Priority #0: limit=50; completes before dormant model RPCs
	// so dormant native sessions NEVER contend on backend nativeAttachLocks!)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(msgsDone)
		defer w.store.SetMessagesLoading(agentID, sessionID, false)
		msgs, nextCursor, err := w.client.ListMessages(ctx, sessionID, agentID, "", 50)
		if err != nil || w.sessionLoadSeq.Load() != seq {
			return
		}
		w.store.SetMessages(agentID, sessionID, msgs, nextCursor)
	}()

	// 2. Models + current binding (sequenced behind msgsDone on dormant sessions to avoid
	// nativeAttachLocks contention; fetches active model quota at most once per 60s).
	wg.Add(1)
	go func() {
		defer wg.Done()
		if isDormant {
			select {
			case <-msgsDone:
			case <-ctx.Done():
				return
			}
			if w.sessionLoadSeq.Load() != seq {
				return
			}
		}
		choices, err := w.client.ListSessionModels(ctx, sessionID, agentID)
		if err != nil || w.sessionLoadSeq.Load() != seq {
			return
		}
		var bindingPtr *api.SessionModelBinding
		if b, bErr := w.client.GetSessionModel(ctx, sessionID, agentID); bErr == nil {
			bindingPtr = &b
		}
		if w.sessionLoadSeq.Load() != seq {
			return
		}
		w.store.SetSessionModels(choices, bindingPtr)

		// Refresh ONLY the active Antigravity model quota in the background (60s TTL cache).
		var activeProvider, activeModel string
		w.store.Read(func(st *state.State) {
			activeProvider = st.Composer.SelectedProvider
			activeModel = st.Composer.SelectedModel
		})
		if state.IsAntigravityProvider(activeProvider) && activeModel != "" {
			route := activeProvider + "/" + activeModel
			if w.shouldFetchQuota(route) {
				go func(rt, aid string) {
					qCtx, qCancel := context.WithTimeout(context.Background(), 8*time.Second)
					defer qCancel()
					if mq, qErr := w.client.GetModelQuota(qCtx, rt, aid); qErr == nil {
						if sum := api.SummarizeQuota(&mq); sum != nil {
							w.store.SetModelQuota(rt, *sum)
						}
					}
				}(route, agentID)
			}
		}
	}()

	// 3. Session context usage
	wg.Add(1)
	go func() {
		defer wg.Done()
		usage, err := w.client.GetSessionUsage(ctx, sessionID, agentID)
		if err != nil || w.sessionLoadSeq.Load() != seq {
			return
		}
		if usage.ContextWindow > 0 || usage.TotalTokens > 0 || usage.LastInputTokens > 0 {
			w.store.Update(func(st *state.State) {
				st.UsageBySession[key] = usage
			})
		}
	}()

	// 4. Workspace Git status
	if strings.TrimSpace(sess.Workspace) != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			gs, err := w.client.GetGitStatus(ctx, sess.Workspace, sess.ID, sess.ConnectionID, false)
			if err != nil || w.sessionLoadSeq.Load() != seq {
				return
			}
			w.store.Update(func(st *state.State) {
				st.Sidecar.GitStatus = gs
				if gs.EffectiveBranch() != "" && st.Composer.WorktreeBranch == "" {
					st.Composer.WorktreeBranch = gs.EffectiveBranch()
				}
			})
		}()
	}

	// 5. Project Draft Shelf
	if projectID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			scope := state.ScopeForProject(projectID)
			shelf, err := w.client.GetDraftShelf(ctx, scope)
			if err != nil || w.sessionLoadSeq.Load() != seq {
				return
			}
			w.store.Update(func(st *state.State) {
				if st.Drafts != nil {
					st.Drafts.Load(projectID, shelf.Revision, shelf.Entries)
				}
			})
		}()
	}

	// 6. Queued / pending commands for this session
	wg.Add(1)
	go func() {
		defer wg.Done()
		cmds, err := w.client.ListCommands(ctx, sessionID, agentID)
		if err != nil || w.sessionLoadSeq.Load() != seq {
			return
		}
		w.store.SetCommands(agentID, sessionID, cmds)
	}()

	wg.Wait()
}

func (w *Workbench) shouldFetchQuota(route string) bool {
	w.quotaCacheMu.Lock()
	defer w.quotaCacheMu.Unlock()
	if w.quotaFetchedAt == nil {
		w.quotaFetchedAt = make(map[string]time.Time)
	}
	if last, ok := w.quotaFetchedAt[route]; ok && time.Since(last) < 60*time.Second {
		return false
	}
	w.quotaFetchedAt[route] = time.Now()
	return true
}

// ReturnChatHome handles clicking "会话" in the Left NavRail while already inside a chat session
// (1:1 Sidebar.tsx -> ChatPage { welcome: true } -> NoosphereUnifiedHome / WelcomeView).
// When Noosphere is enabled/bound it enters the 识海会话页 directly inside RouteChat (keeping 会话 active
// in NavRail), displays the Noosphere realm GlanceBar, and loads the active realm's live Noosphere chat
// session. When Noosphere is disabled it returns to the clean Welcome screen.
func (w *Workbench) ReturnChatHome() {
	var (
		nooEnabled bool
		realmID    string
		sessions   []api.Session
		liveLinks  []api.NoosphereLiveSessionLink
	)
	w.store.Read(func(st *state.State) {
		nooEnabled = true
		if flag, ok := st.EnabledPlugins["workspace-noosphere"]; ok {
			nooEnabled = flag
		}
		if st.Noosphere.ConciergeBound {
			nooEnabled = true
		}
		realmID = st.Noosphere.ActiveRealmID
		if realmID == "" {
			realmID = st.Noosphere.Glance.ActiveRealmID
		}
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Glance.LiveSessions...)
	})

	if !nooEnabled {
		w.store.Update(func(st *state.State) {
			st.ActiveRoute = state.RouteChat
			st.ActiveSessionKey = ""
			st.Noosphere.ChatHomeActive = false
		})
		w.Invalidate()
		return
	}

	w.store.Update(func(st *state.State) {
		st.ActiveRoute = state.RouteChat
		st.ActiveSubTab = ""
		st.Noosphere.ActiveView = state.NoosphereTabChat
		st.Noosphere.ChatHomeActive = true
	})
	if w.glanceBar != nil {
		w.glanceBar.Refresh()
	}

	if w.client != nil {
		go func(rID string, sessList []api.Session, links []api.NoosphereLiveSessionLink) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			found, err := w.client.LookupNoosphereChatSession(ctx, sessList, rID)
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				w.selectNoosphereHomeSession(found.AgentID, found.ID)
				return
			}
			if aid, sid, ok := findLocalNoosphereSession(links, sessList, rID); ok {
				w.selectNoosphereHomeSession(aid, sid)
				return
			}
			// No live Noosphere session found yet: show Noosphere Welcome / Starter state.
			w.store.Update(func(st *state.State) {
				if st.Noosphere.ChatHomeActive {
					st.ActiveSessionKey = ""
				}
			})
			w.Invalidate()
		}(realmID, sessions, liveLinks)
		return
	}

	if aid, sid, ok := findLocalNoosphereSession(liveLinks, sessions, realmID); ok {
		w.selectNoosphereHomeSession(aid, sid)
		return
	}
	w.store.Update(func(st *state.State) {
		st.ActiveSessionKey = ""
	})
	w.Invalidate()
}

// selectNoosphereHomeSession activates a Noosphere realm chat session while preserving ChatHomeActive=true.
func (w *Workbench) selectNoosphereHomeSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	var preserveHome bool
	w.store.Read(func(st *state.State) {
		preserveHome = st.Noosphere.ChatHomeActive
	})
	w.SelectSession(agentID, sessionID)
	if preserveHome {
		w.store.Update(func(st *state.State) {
			st.Noosphere.ChatHomeActive = true
		})
	}
}

// SwitchMode handles backwards-compatible M1 "chat" / "noosphere" mode toggles.
// When called directly from Chat mode with "noosphere", activates RouteNoosphere's
// GlanceBar + ChatView sub-tab and jumps to the active Noosphere chat session.
// When already navigated to a full Noosphere sub-tab (e.g. pulse/constellation),
// preserves that sub-tab while refreshing telemetry.
func (w *Workbench) SwitchMode(mode string) {
	if mode != "noosphere" {
		w.Navigate(state.RouteChat, "")
		return
	}

	var realmID string
	var sessions []api.Session
	var liveLinks []api.NoosphereLiveSessionLink
	var alreadyOnFullNooPage bool

	w.store.Update(func(st *state.State) {
		if st.ActiveRoute == state.RouteNoosphere &&
			st.ActiveSubTab != "" &&
			st.ActiveSubTab != state.NoosphereTabChat &&
			st.ActiveSubTab != "overview" {
			alreadyOnFullNooPage = true
		} else {
			st.ActiveRoute = state.RouteNoosphere
			st.ActiveSubTab = state.NoosphereTabChat
			st.Noosphere.ActiveView = state.NoosphereTabChat
		}
		realmID = st.Noosphere.ActiveRealmID
		if realmID == "" {
			realmID = st.Noosphere.Glance.ActiveRealmID
		}
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Glance.LiveSessions...)
	})

	if w.glanceBar != nil {
		w.glanceBar.Refresh()
	}
	if alreadyOnFullNooPage {
		if w.noospherePage != nil && w.client != nil {
			w.noospherePage.Refresh()
		}
		return
	}

	if w.client != nil {
		go func(rID string, sessList []api.Session) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			found, err := w.client.LookupNoosphereChatSession(ctx, sessList, rID)
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				w.SelectSession(found.AgentID, found.ID)
				return
			}
			if aid, sid, ok := findLocalNoosphereSession(liveLinks, sessList, rID); ok {
				w.SelectSession(aid, sid)
			}
		}(realmID, sessions)
		return
	}

	if aid, sid, ok := findLocalNoosphereSession(liveLinks, sessions, realmID); ok {
		w.SelectSession(aid, sid)
	}
}

// CreateNewSession creates a new session in the specified project (or active project/agent).
func (w *Workbench) CreateNewSession(projectID string) {
	if w.client == nil {
		w.store.PushToast("离线模式下无法新建会话", state.ToastWarning, 3*time.Second)
		return
	}

	var req api.CreateSessionRequest
	w.store.Read(func(st *state.State) {
		if projectID != "" {
			for _, pr := range st.Projects {
				if pr.ID == projectID || pr.ProjectID == projectID {
					req.ProjectID = pr.ProjectID
					req.ProjectName = pr.ProjectName
					req.Workspace = pr.Workspace
					req.AgentID = pr.AgentID
					break
				}
			}
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			if req.AgentID == "" {
				req.AgentID = sess.AgentID
			}
			if req.Workspace == "" {
				req.Workspace = sess.Workspace
			}
			if req.ProjectID == "" {
				req.ProjectID = sess.ProjectID
				req.ProjectName = sess.ProjectName
			}
		}
		if req.AgentID == "" {
			for id := range st.Agents {
				req.AgentID = id
				break
			}
		}
		req.Provider = st.Composer.SelectedProvider
		req.Model = st.Composer.SelectedModel
		req.Effort = st.Composer.SelectedEffort
	})

	if req.AgentID == "" {
		w.store.PushToast("未检测到可用智能体", state.ToastWarning, 3*time.Second)
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := w.client.CreateSession(ctx, req)
		if err != nil {
			w.store.PushToast("新建会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			return
		}
		w.store.Update(func(st *state.State) {
			st.Sessions[created.Key()] = created
		})
		w.SelectSession(created.AgentID, created.ID)
	}()
}

func (w *Workbench) refreshAsync() {
	if w.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		w.hydrateInitial(ctx)
	}()
}

// RefreshWindow handles global Ctrl+R / Cmd+R refresh: re-hydrates bootstrap, bots,
// plugins/office-mode, active session details, refreshes the active workspace page,
// shows a main-window toast, and triggers an immediate repaint.
func (w *Workbench) RefreshWindow() {
	if w.client != nil {
		w.refreshAsync()
		curRt, curSub := w.store.CurrentRoute()
		switch curRt {
		case state.RouteNoosphere:
			if curSub == state.NoosphereTabChat {
				if w.glanceBar != nil {
					w.glanceBar.Refresh()
				}
			} else if w.noospherePage != nil {
				w.noospherePage.Refresh()
			}
		case state.RouteInbox:
			if w.inboxPage != nil {
				w.inboxPage.Refresh()
			}
		case state.RouteCollab:
			if w.collabPage != nil {
				w.collabPage.Refresh()
			}
		case state.RouteSettings:
			if w.settingsPage != nil {
				w.settingsPage.Refresh()
			}
		case state.RouteChat:
			var aid, sid string
			var nooHome bool
			w.store.Read(func(st *state.State) {
				if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
					aid = sess.AgentID
					sid = sess.ID
				}
				nooHome = st.Noosphere.ChatHomeActive
			})
			if nooHome && w.glanceBar != nil {
				w.glanceBar.Refresh()
			}
			if aid != "" && sid != "" {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					w.loadSessionDetails(ctx, aid, sid)
				}()
			}
		}
	}
	w.store.PushWindowToast(state.ToastWindowMain, "已刷新当前窗口", state.ToastInfo, 2*time.Second)
	w.Invalidate()
}

func (w *Workbench) triggerResync(ctx context.Context) {
	w.mu.Lock()
	if w.resyncing {
		w.mu.Unlock()
		return
	}
	w.resyncing = true
	w.mu.Unlock()

	go func() {
		defer func() {
			w.mu.Lock()
			w.resyncing = false
			w.mu.Unlock()
		}()
		w.hydrateInitial(ctx)
	}()
}

type shellSnapshot struct {
	Dark             bool
	ActiveRoute      state.Route
	ActiveSubTab     string
	ActivePluginPage state.ActivePluginPage
	NoosphereMode    bool
	SidebarCollapsed bool
	SidecarOpen      bool
	SidecarWidth     float32
	PerfHUDVisible   bool
	LightboxOpen     bool
	PickerOpen       bool
	QuickHUDOpen     bool
	ToastCount       int
}

func (w *Workbench) snapshot() shellSnapshot {
	var snap shellSnapshot
	w.store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.ActiveRoute = st.ActiveRoute
		if snap.ActiveRoute == "" {
			snap.ActiveRoute = state.RouteChat
		}
		snap.ActiveSubTab = strings.TrimSpace(st.ActiveSubTab)
		snap.ActivePluginPage = st.ActivePluginPage
		snap.NoosphereMode = (snap.ActiveRoute == state.RouteNoosphere && snap.ActiveSubTab == state.NoosphereTabChat) ||
			(snap.ActiveRoute == state.RouteChat && st.Noosphere.ChatHomeActive) ||
			(snap.ActiveRoute == state.RouteChat && st.Noosphere.ActiveView != "" && st.Noosphere.ActiveView != state.NoosphereTabChat)
		snap.SidebarCollapsed = st.Sidebar.Collapsed
		snap.SidecarOpen = st.Sidecar.Open
		snap.SidecarWidth = st.Sidecar.Width
		if snap.SidecarWidth <= 0 {
			snap.SidecarWidth = theme.SidecarDefaultWidth
		}
		snap.PerfHUDVisible = st.PerfHUDVisible
		snap.LightboxOpen = st.Lightbox.Open && len(st.Lightbox.Images) > 0
		snap.PickerOpen = st.Picker != nil && st.Picker.Open && len(st.Picker.Items) > 0
		snap.ToastCount = len(state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain))
	})
	snap.QuickHUDOpen = w.QuickHUDOpen()
	return snap
}

func (w *Workbench) isChatLayout(snap shellSnapshot) bool {
	if snap.ActiveRoute == state.RouteChat || snap.ActiveRoute == "" {
		return true
	}
	if snap.ActiveRoute == state.RouteNoosphere && snap.ActiveSubTab == state.NoosphereTabChat {
		return true
	}
	return false
}

// View renders the complete Astrorder MyGo M2 workbench into c.
func (w *Workbench) View(c *ui.Context) {
	frameStart := time.Now()
	defer func() {
		if w.perf != nil {
			w.perf.RecordFrame(time.Since(frameStart))
		}
	}()

	// Capture ui.Services().Invalidate as a fallback invalidator for headless tests.
	svc := c.Services()
	w.mu.Lock()
	if w.fallbackInvalFn == nil {
		w.fallbackInvalFn = svc.Invalidate
	}
	w.mu.Unlock()

	snap := w.snapshot()

	// Release WebView2 / WASM iframe immediately whenever any store mutation leaves
	// RoutePluginPage or leaves the Chat layout (where Sidecar Preview/DBX may be mounted).
	isChat := w.isChatLayout(snap)
	w.mu.Lock()
	prevRendered := w.lastRenderedRt
	prevChat := w.lastRenderedChat
	w.lastRenderedRt = snap.ActiveRoute
	w.lastRenderedChat = isChat
	w.mu.Unlock()
	if prevRendered == state.RoutePluginPage && snap.ActiveRoute != state.RoutePluginPage {
		w.releasePluginWebView()
	}
	if prevChat && !isChat && w.sidecar != nil {
		if snap.ActiveRoute == state.RoutePluginPage {
			w.sidecar.ClearPreviewActive()
		} else {
			w.sidecar.ReleasePreview()
		}
	}

	pal := theme.For(snap.Dark)
	c.SetTheme(theme.UITheme(snap.Dark))

	// Global window shortcuts (yield automatically when modal Lightbox handles them).
	w.handleShortcuts(c, snap)

	// Main horizontal Braun ET66 M2 workbench shell: optional 34px custom Braun desktop
	// titlebar (only when a live native desktop window is attached; browser WASM & headless
	// tests keep full-bleed layout) + NavRail + Active Route Workspace.
	w.mu.Lock()
	win := w.mainWin
	w.mu.Unlock()

	if win != nil && runtime.GOOS != "js" {
		ui.Column(c.Key("workbench-window-frame")).
			Fill().
			Background(pal.CanvasBg).
			Children(func() {
				renderBraunTitleBar(c, pal, titleBarActions{
					KeyPrefix:    "main-tb",
					Tag:          "ASTRORDER",
					ShowControls: true,
					IsMaximized: func() bool {
						return win.IsMaximized()
					},
					OnMinimize: func() {
						win.Minimize()
					},
					OnToggleMax: func() {
						win.ToggleMaximize()
					},
					OnClose: func() {
						win.Close()
					},
				})
				ui.Row(c).
					Key("workbench-root").
					Grow(1).
					MinHeight(0).
					FillWidth().
					Background(pal.CanvasBg).
					Children(func() {
						// 1. Far-left 56px Braun NavRail (persistent across all routes)
						w.navRail.View(c)

						// 2. Active Route Workspace
						w.renderActiveRoute(c, pal, snap)
					})
			})
	} else {
		ui.Row(c).
			Key("workbench-root").
			Fill().
			Background(pal.CanvasBg).
			Children(func() {
				// 1. Far-left 56px Braun NavRail (persistent across all routes)
				w.navRail.View(c)

				// 2. Active Route Workspace
				w.renderActiveRoute(c, pal, snap)
			})
	}

	// Floating Overlay Stack (strict z-order, zero layout shift):
	// 0. Top-center Floating Attention Island (1:1 AttentionIsland.tsx for running/waiting/unread background sessions)
	w.renderAttentionIsland(c, pal, snap)
	// 1. Braun LCD Performance HUD badge
	if snap.PerfHUDVisible {
		w.renderPerfHUD(c, pal, snap)
	}
	// 2. In-window Floating Recording Capsule fallback (WASM / headless)
	if w.capsule != nil {
		w.capsule.ViewOverlay(c, pal)
	}
	// 3. Chat Popovers (when on chat/noosphere-chat) + Main Window Toasts
	if w.isChatLayout(snap) {
		w.chatView.RenderOverlays(c)
	} else if snap.ToastCount > 0 {
		w.renderWindowToasts(c, pal, state.ToastWindowMain)
	}
	// 4. Quick Command HUD Spotlight Overlay (Alt+Space)
	if w.hud != nil && snap.QuickHUDOpen {
		w.hud.ViewOverlay(c, pal)
	}
	// 5. Full-viewport Lightbox modal (topmost)
	w.lightbox.View(c)
}

func (w *Workbench) renderActiveRoute(c *ui.Context, pal theme.Palette, snap shellSnapshot) {
	switch snap.ActiveRoute {
	case state.RouteNoosphere:
		if snap.ActiveSubTab == state.NoosphereTabChat {
			w.renderChatWorkspace(c, pal, true)
			return
		}
		ui.Box(c.Key("route-noosphere-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.noospherePage.View(c)
			})

	case state.RouteInbox:
		ui.Box(c.Key("route-inbox-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.inboxPage.View(c)
			})

	case state.RouteMeetings:
		ui.Box(c.Key("route-meetings-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.meetingsPage.View(c)
			})

	case state.RouteCollab:
		sub := snap.ActiveSubTab
		if sub == "" {
			sub = state.CollabTabBots
		}
		ui.Box(c.Key("route-collab-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.collabPage.ViewSingleTab(c, sub)
			})

	case state.RouteOps:
		sub := snap.ActiveSubTab
		if sub == "" {
			sub = state.OpsTabMonitor
		}
		if sub == state.OpsTabMonitor {
			// Match real Astrorder builtinWorkspacePages.ts (矩阵 hasSecondaryPanel: true).
			w.sidebar.View(c)
		}
		ui.Box(c.Key("route-ops-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.opsPage.ViewSingleTab(c, sub)
			})

	case state.RoutePlugins:
		ui.Box(c.Key("route-plugins-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.settingsPage.ViewPluginsOnly(c)
			})

	case state.RouteSettings:
		ui.Box(c.Key("route-settings-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.settingsPage.View(c)
			})

	case state.RoutePluginPage:
		spec := viewerSpecFromActivePluginPage(snap.ActivePluginPage)
		ui.Box(c.Key("route-plugin-page-host")).
			Grow(1).
			FillHeight().
			MinWidth(0).
			Children(func() {
				w.pluginHost.View(c, spec, func() {
					w.NavigateBackFromPluginPage()
				})
			})

	default:
		w.renderChatWorkspace(c, pal, snap.NoosphereMode)
	}
}

func (w *Workbench) renderChatWorkspace(c *ui.Context, pal theme.Palette, showGlanceBar bool) {
	// Collapsible 272px Session & Project Sidebar
	w.sidebar.View(c)

	// Central Column: optional Noosphere GlanceBar + centered 1280px reading-column Chat View
	ui.Column(c).
		Key("workbench-center").
		Grow(1).
		FillHeight().
		MinWidth(0).
		Background(pal.CanvasBg).
		Children(func() {
			if showGlanceBar {
				w.glanceBar.View(c)
			}
			ui.Box(c).
				Key("workbench-chat-host").
				Grow(1).
				FillWidth().
				MinHeight(0).
				MinWidth(0).
				Children(func() {
					w.chatView.Render(c)
				})
		})

	// Resizable Right Sidecar body (Tabbed Welcome Launcher + Files / Changes / Blackboard / Preview / Terminal / 5 Dev Plugins)
	w.sidecar.View(c)
}

func viewerSpecFromActivePluginPage(pg state.ActivePluginPage) plugins_host.ViewerSpec {
	pid := strings.TrimSpace(pg.PluginID)
	for _, ov := range plugins_host.OfficialHeavyViewers() {
		if pid != "" && ov.PluginID == pid {
			spec := ov
			if t := strings.TrimSpace(pg.Title); t != "" {
				spec.Title = t
			}
			if u := strings.TrimSpace(pg.URL); u != "" {
				spec.TargetURL = u
			}
			return spec
		}
	}
	spec := plugins_host.ViewerSpecForPluginPage(pg.PluginID, pg.PageID, pg.Title, "")
	if u := strings.TrimSpace(pg.URL); u != "" {
		spec.TargetURL = u
	}
	if pid == "web-viewer" {
		spec.Kind = plugins_host.KindBrowserMirror
		if spec.Subtitle == "" || strings.HasPrefix(spec.Subtitle, "动态 ESM") {
			spec.Subtitle = "按需内嵌 Web 视图"
		}
	} else if strings.HasPrefix(pid, "integration-") {
		spec.Kind = plugins_host.KindBrowserMirror
		if parsed, err := url.Parse(spec.TargetURL); err == nil && parsed.Hostname() != "" {
			spec.Subtitle = parsed.Hostname()
		} else {
			spec.Subtitle = "外部集成网页"
		}
	}
	return spec
}

func (w *Workbench) handleShortcuts(c *ui.Context, snap shellSnapshot) {
	// Lightbox modal handles Esc / Left / Right / + / - / 0 natively via OverlayShortcut.
	if snap.LightboxOpen {
		return
	}

	// Alt+Space: toggle Braun Spotlight Quick Command HUD
	if c.Shortcut(ui.Alt, ui.KeySpace) && !c.ShortcutRepeated() {
		w.ToggleQuickHUD()
		return
	}

	// While Quick HUD is open, let Quick HUD handle Up/Down/Enter/Esc exclusively.
	if snap.QuickHUDOpen {
		return
	}

	// Ctrl+Alt+R: Quick Record toggle + Floating Recording Capsule
	if c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyR) && !c.ShortcutRepeated() {
		w.TriggerQuickRecordWithCapsule()
		return
	}

	// Cmd/Ctrl+R: refresh current window & active workspace data
	if c.Shortcut(ui.Cmd, ui.KeyR) && !c.ShortcutRepeated() {
		w.RefreshWindow()
		return
	}

	// Cmd/Ctrl+1..7: instant top-level route switching
	routeKeys := []struct {
		key    ui.Key
		route  state.Route
		subTab string
	}{
		{ui.Key1, state.RouteChat, ""},
		{ui.Key2, state.RouteNoosphere, state.NoosphereTabPulse},
		{ui.Key3, state.RouteInbox, ""},
		{ui.Key4, state.RouteMeetings, ""},
		{ui.Key5, state.RouteCollab, state.CollabTabBots},
		{ui.Key6, state.RouteOps, state.OpsTabMonitor},
		{ui.Key7, state.RoutePlugins, ""},
	}
	for _, rk := range routeKeys {
		if c.Shortcut(ui.Cmd, rk.key) && !c.ShortcutRepeated() {
			w.Navigate(rk.route, rk.subTab)
			return
		}
	}

	// Cmd/Ctrl+,: open native 13-Tab Settings Workbench
	if c.Shortcut(ui.Cmd, ui.KeyComma) && !c.ShortcutRepeated() {
		w.OpenSettings(state.SettingsTabGeneral)
		return
	}

	// CmdOrCtrl+K: focus sidebar session search (switching to Chat if on another route)
	if c.Shortcut(ui.Cmd, ui.KeyK) && !c.ShortcutRepeated() {
		if !w.isChatLayout(snap) {
			w.Navigate(state.RouteChat, "")
		}
		w.sidebar.FocusSearch()
		return
	}
	// CmdOrCtrl+B: toggle collapsible sidebar
	if c.Shortcut(ui.Cmd, ui.KeyB) && !c.ShortcutRepeated() {
		w.store.Update(func(st *state.State) {
			st.Sidebar.Collapsed = !st.Sidebar.Collapsed
		})
		return
	}
	// CmdOrCtrl+\: toggle right Sidecar panel
	if c.Shortcut(ui.Cmd, ui.KeyBackslash) && !c.ShortcutRepeated() {
		w.store.ToggleSidecar()
		return
	}
	// CmdOrCtrl+Shift+D: toggle Braun Dark / Light theme
	if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyD) && !c.ShortcutRepeated() {
		w.ToggleTheme()
		return
	}
	// F12 or CmdOrCtrl+Shift+P: toggle Braun Perf HUD
	if (c.Shortcut(0, ui.KeyF12) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyP)) && !c.ShortcutRepeated() {
		w.TogglePerfHUD()
		return
	}

	if w.isChatLayout(snap) {
		// Route media paste & picker navigation keys to chatView.HandleKey when not swallowed by text focus.
		if c.Shortcut(ui.Cmd, ui.KeyV) && !c.ShortcutRepeated() {
			w.chatView.HandleKey(c, ui.Cmd, ui.KeyV)
			return
		}
		if snap.PickerOpen {
			for _, k := range []ui.Key{ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyTab, ui.KeyEscape} {
				if c.Shortcut(0, k) {
					if w.chatView.HandleKey(c, 0, k) {
						return
					}
				}
			}
		}
	}
}

func (w *Workbench) renderGlobalToasts(c *ui.Context, pal theme.Palette) {
	w.renderWindowToasts(c, pal, state.ToastWindowMain)
}

func (w *Workbench) renderWindowToasts(c *ui.Context, pal theme.Palette, windowID string) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	w.store.PruneExpiredToasts(now)
	var toasts []state.Toast
	w.store.Read(func(st *state.State) {
		toasts = state.FilterToastsForWindow(st.Toasts, windowID)
	})
	if len(toasts) == 0 {
		return
	}
	c.After(500 * time.Millisecond)

	ui.Overlay(c, func() {
		ui.Column(c.Key("global-toasts")).
			Absolute().
			Top(14).
			Right(18).
			Gap(6).
			AlignItems(ui.End).
			PassThrough().
			Children(func() {
				for _, t := range toasts {
					dotCol := pal.Blue
					switch t.Kind {
					case state.ToastSuccess:
						dotCol = pal.Emerald
					case state.ToastWarning:
						dotCol = pal.Amber
					case state.ToastError:
						dotCol = pal.Red
					}
					ui.Row(c.Key("toast-"+t.ID)).
						Padding(8, 12).
						Gap(8).
						AlignItems(ui.Center).
						Radius(9).
						Background(pal.ToastBg).
						Border(1, pal.BorderStrong).
						Shadow(0, 8, 22, -4, ui.RGBA(0, 0, 0, 0.28)).
						Children(func() {
							theme.StatusDot(c, dotCol, 7)
							ui.Text(c, t.Message).FontSize(12).TextColor(pal.ToastInk).SingleLine()
						})
				}
			})
	})
}

func (w *Workbench) samplePerf(now time.Time) perf.Snapshot {
	if w.perf == nil {
		return perf.Snapshot{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	w.mu.Lock()
	need := w.lastPerfSampleAt.IsZero() || now.Sub(w.lastPerfSampleAt) >= perfSampleInterval
	snap := w.lastPerfSnap
	w.mu.Unlock()
	if need {
		snap = w.perf.Snapshot()
		w.mu.Lock()
		w.lastPerfSnap = snap
		w.lastPerfSampleAt = now
		w.mu.Unlock()
	}
	return snap
}

// renderPerfHUD draws a sleek floating Braun ET66 dark LCD Performance HUD badge.
// On Chat routes with Sidebar open it docks inside the 272px sidebar footer;
// on collapsed Sidebar or non-chat routes it floats cleanly without overlapping sub-rails.
func (w *Workbench) renderPerfHUD(c *ui.Context, pal theme.Palette, snap shellSnapshot) {
	ps := w.samplePerf(c.Now())
	c.After(time.Second)

	ledColor := pal.Emerald
	if ps.FrameP95Ms >= 50 {
		ledColor = pal.Red
	} else if ps.FrameP95Ms >= 16.7 {
		ledColor = pal.Amber
	}

	shadow := ui.RGBA(0, 0, 0, 0.22)
	if pal.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.50)
	}

	chatWithSidebar := w.isChatLayout(snap) && !snap.SidebarCollapsed

	ui.Overlay(c, func() {
		if chatWithSidebar {
			// Dock cleanly ABOVE the 38px sidebar connection/mode footer so "● 已连接 | </> 研发" is never obscured.
			hud := ui.Column(c.Key("braun-perf-hud")).
				Absolute().
				Left(theme.NavRailWidth + 10).
				Bottom(44).
				Width(theme.SidebarWidth - 20).
				Padding(7, 9).
				Gap(4).
				Radius(9).
				Background(pal.LCDBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 6, 18, -4, shadow).
				Role(ui.RoleStatus).
				Label("性能监控 HUD")

			hud.Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					theme.StatusDot(c, ledColor, 6)
					ui.Text(c, "PERF").
						Font("monospace").
						FontSize(10).
						FontWeight(700).
						TextColor(pal.Orange).
						SingleLine()
					ui.Box(c).Width(1).Height(10).Background(ui.RGBA(255, 255, 255, 0.14))
					hudMetric(c, pal, "P50", fmt.Sprintf("%.1fms", ps.FrameP50Ms))
					hudMetric(c, pal, "P95", fmt.Sprintf("%.1fms", ps.FrameP95Ms))
					ui.Spacer(c)
					w.renderPerfCloseBtn(c, pal)
				})
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					hudMetric(c, pal, "Heap", fmt.Sprintf("%.1fM", ps.GoHeapMB))
					if ps.WorkingSetMB > 0 {
						hudMetric(c, pal, "WS", fmt.Sprintf("%.1fM", ps.WorkingSetMB))
					}
					ui.Spacer(c)
					hudMetric(c, pal, "G", fmt.Sprintf("%d", ps.Goroutines))
				})
			})
			return
		}

		// Compact single-row Braun LCD strip (bottom-right on non-chat pages; top-left on collapsed Chat)
		hud := ui.Row(c.Key("braun-perf-hud")).
			Absolute().
			Height(28).
			Padding(0, 8, 0, 10).
			Gap(8).
			AlignItems(ui.Center).
			Radius(8).
			Background(pal.LCDBg).
			Border(1, pal.BorderStrong).
			Shadow(0, 6, 18, -4, shadow).
			Role(ui.RoleStatus).
			Label("性能监控 HUD")
		if w.isChatLayout(snap) {
			topOffset := theme.ChatHeaderHeight + 10
			if snap.NoosphereMode {
				topOffset += noosphereGlanceBarHeight
			}
			hud.Top(topOffset).Left(theme.NavRailWidth + 16)
		} else {
			hud.Bottom(12).Right(16)
		}

		hud.Children(func() {
			theme.StatusDot(c, ledColor, 6.5)
			ui.Text(c, "PERF").
				Font("monospace").
				FontSize(10).
				FontWeight(700).
				TextColor(pal.Orange).
				SingleLine()
			ui.Box(c).Width(1).Height(12).Background(ui.RGBA(255, 255, 255, 0.14))
			hudMetric(c, pal, "P50", fmt.Sprintf("%.1fms", ps.FrameP50Ms))
			hudMetric(c, pal, "P95", fmt.Sprintf("%.1fms", ps.FrameP95Ms))
			hudMetric(c, pal, "Heap", fmt.Sprintf("%.1fMB", ps.GoHeapMB))
			if ps.WorkingSetMB > 0 {
				hudMetric(c, pal, "WS", fmt.Sprintf("%.1fMB", ps.WorkingSetMB))
			}
			hudMetric(c, pal, "G", fmt.Sprintf("%d", ps.Goroutines))
			w.renderPerfCloseBtn(c, pal)
		})
	})
}

func (w *Workbench) renderPerfCloseBtn(c *ui.Context, pal theme.Palette) {
	closeBtn := ui.Box(c).
		Key("perf-hud-close").
		Size(18, 18).
		Radius(5).
		Center().
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label("关闭性能面板").
		Tooltip("关闭性能监控 HUD (F12)")
	if closeBtn.Hovered() {
		closeBtn.Background(ui.RGBA(255, 255, 255, 0.12))
	}
	closeBtn.Children(func() {
		if ic := theme.Icon("x"); ic != nil {
			ui.Icon(c, ic).FontSize(11).TextColor(pal.LCDMuted)
		}
	})
	if closeBtn.Clicked() {
		w.store.TogglePerfHUD()
	}
}

func hudMetric(c *ui.Context, pal theme.Palette, label, val string) {
	ui.Row(c).Gap(3).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, label).
			Font("monospace").
			FontSize(10).
			TextColor(pal.LCDMuted).
			SingleLine()
		ui.Text(c, val).
			Font("monospace").
			FontSize(10.5).
			FontWeight(650).
			TextColor(pal.LCDInk).
			SingleLine()
	})
}

func resolveProjectIDLocked(st *state.State, sess api.Session) string {
	if strings.TrimSpace(sess.ProjectID) != "" {
		return strings.TrimSpace(sess.ProjectID)
	}
	normWS := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(sess.Workspace), `\`, "/"), "/"))
	if normWS != "" {
		for _, pr := range st.Projects {
			pws := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(pr.Workspace), `\`, "/"), "/"))
			if pws != "" && pws == normWS {
				if pr.ProjectID != "" {
					return pr.ProjectID
				}
				if pr.ID != "" {
					return pr.ID
				}
			}
		}
	}
	return strings.TrimSpace(sess.Workspace)
}

func findLocalNoosphereSession(links []api.NoosphereLiveSessionLink, sessions []api.Session, realmID string) (agentID, sessionID string, ok bool) {
	for _, l := range links {
		if realmID != "" && l.RealmID != "" && l.RealmID != realmID {
			continue
		}
		if l.AgentID != "" && l.SessionID != "" {
			return l.AgentID, l.SessionID, true
		}
	}
	for _, l := range links {
		if l.AgentID != "" && l.SessionID != "" {
			return l.AgentID, l.SessionID, true
		}
	}
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		ws := strings.ToLower(strings.ReplaceAll(s.Workspace, `\`, "/"))
		if strings.Contains(ws, "noosphere-realms") {
			return s.AgentID, s.ID, true
		}
	}
	return "", "", false
}

func normalizeOfficeWorkspacePath(raw string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if strings.HasPrefix(norm, "//?/") && len(norm) >= 6 && norm[5] == ':' {
		norm = norm[4:]
	}
	return strings.ToLower(norm)
}

func extractStringSliceAny(raw any) []string {
	switch list := raw.(type) {
	case []string:
		out := make([]string, 0, len(list))
		for _, v := range list {
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out
	default:
		return nil
	}
}

// parseOfficeWorkspaceModeConfig extracts the persisted office-workspace-mode registry
// from GET /api/v1/plugins/settings (configs["office-workspace-mode"]["projects"]).
func parseOfficeWorkspaceModeConfig(configs map[string]map[string]any) (keys map[string]bool, workspaces map[string]bool, ok bool) {
	if len(configs) == 0 {
		return nil, nil, false
	}
	modCfg, exists := configs["office-workspace-mode"]
	if !exists || modCfg == nil {
		return nil, nil, false
	}
	projRaw, exists := modCfg["projects"]
	if !exists || projRaw == nil {
		return nil, nil, false
	}
	projMap, isMap := projRaw.(map[string]any)
	if !isMap {
		return nil, nil, false
	}
	keys = make(map[string]bool)
	for _, k := range extractStringSliceAny(projMap["keys"]) {
		keys[k] = true
	}
	workspaces = make(map[string]bool)
	for _, ws := range extractStringSliceAny(projMap["workspaces"]) {
		if norm := normalizeOfficeWorkspacePath(ws); norm != "" {
			workspaces[norm] = true
		}
	}
	return keys, workspaces, true
}
