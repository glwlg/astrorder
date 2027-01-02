// Package shell composes the full Astrorder MyGo M2 workbench:
// Braun ET66 NavRail + full multi-route workspace switcher (Chat, Noosphere,
// Action Inbox, Meetings & Recording, Collaboration & IM, Ops & Dev Plugins,
// Plugins Marketplace, 13-Tab Native Settings, and lazy on-demand WebHost
// Plugin Pages) + Floating Recording Capsule + Quick Command HUD Spotlight +
// opt-in Desktop Tray & Global Hotkeys + Braun LCD Performance HUD.
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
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
	"astrorder.dev/mygo/internal/features/shareinbox"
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

	webHost       *bridge.WebHost
	officePreview *bridge.OfficePreviewHost
	pluginHost    *plugins_host.Host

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
	shareModal    *shareinbox.Modal

	capsule     *capsuleState
	hud         *hudState
	tray        *desktopTrayManager
	settingsWin *settingsWindowManager
	island      attentionIslandState

	mu                  sync.Mutex
	mainWin             *mygo.Window
	invalidateFn        func()
	unsubStore          func()
	unsubTheme          func()
	shellRev            *state.LocalRev
	cancel              context.CancelFunc
	resyncing           bool
	userThemeSet        bool
	lastRenderedRt      state.Route
	lastRenderedChat    bool
	lastRenderedAvatar  bool
	avatarOpen          bool
	avatarRealmID       string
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
	appProfile          string // authoritative global work mode: "developer" | "office"
	appProfileSeq       atomic.Uint64
	themeMode           string // "system" | "light" | "dark"
	oledBlack           bool
	accentPreset        string
	desktopNotify       bool
	appearanceSeq       atomic.Uint64
	shellPrefsEnabled   atomic.Bool
	shortcutBindings    map[string]string
	shortcutRev         *state.LocalRev
	nativeHooks         desktopNativeHooks

	sessionLoadSeq   atomic.Uint64
	quotaCacheMu     sync.Mutex
	quotaFetchedAt   map[string]time.Time
	prefetchInFlight atomic.Bool
	prefetchMu       sync.Mutex
	prefetchAt       map[string]time.Time

	navMu               sync.Mutex
	navHist             historyStack[NavHistoryEntry]
	navApplying         bool
	navBatchDepth       int
	pendingURLSessionID string
	pendingURLAgentID   string
	browserURLUnreg     func()

	liveRefreshMu      sync.Mutex
	liveRefreshPending map[string]*pendingLiveRefresh
	liveUsageAt        map[string]time.Time
	wsHadConnected     atomic.Bool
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
	officePreview := bridge.NewOfficePreviewHost()
	pluginHost := plugins_host.New(webHost, client, store)

	w := &Workbench{
		store:             store,
		client:            client,
		perf:              collector,
		webHost:           webHost,
		officePreview:     officePreview,
		pluginHost:        pluginHost,
		shellRev:          state.NewLocalRev(),
		prevNonPluginRt:   state.RouteChat,
		prevNonSettingsRt: state.RouteChat,
		navHist:           newHistoryStack[NavHistoryEntry](maxNavHistoryEntries),
		themeMode:         "system",
		accentPreset:      theme.AccentPresetDefault,
		desktopNotify:     true,
		shortcutBindings:  DefaultWorkbenchShortcuts(),
		shortcutRev:       state.NewLocalRev(),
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
		OnQuoteSession: func(ref state.ComposerSessionRef) {
			if w.navRail != nil {
				w.navRail.CloseHoverCards()
			}
			var curRoute state.Route
			w.store.Read(func(st *state.State) {
				curRoute = st.ActiveRoute
			})
			if curRoute != state.RouteChat {
				w.Navigate(state.RouteChat, "")
			}
			if w.chatView != nil {
				w.chatView.AddSessionRef(ref)
				w.chatView.FocusComposer()
			} else {
				w.store.AddComposerSessionRef(ref)
			}
		},
		OnAddProject: func() {
			if w.navRail != nil {
				w.navRail.CloseHoverCards()
			}
			w.OpenAddProjectModal()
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
		OnOpenPluginPage: func(pluginID, pageID, title, targetURL string) {
			w.OpenPluginPage(pluginID, pageID, title, targetURL)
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
		OnAppProfileChange: func(mode string) {
			w.SetAppProfile(mode)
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
		RenderPeekContent: func() {
			if w.sidebar != nil {
				w.sidebar.ViewPeekContent()
			}
		},
	}

	w.navRail = sidebar.NewNavRail(store, client, sbCallbacks)
	w.sidebar = sidebar.NewSidebar(store, client, sbCallbacks)
	w.sidebar.SetExternalModalHost(true)
	w.glanceBar = noosphere.NewGlanceBar(store, client, func(agentID, sessionID string) {
		w.selectNoosphereHomeSession(agentID, sessionID)
	})
	w.glanceBar.SetOnNewChat(func(realmID string) {
		w.StartNoosphereRealmSession(realmID)
	})
	w.glanceBar.SetOnNewChatWithOptions(func(opts noosphere.NewChatOptions) {
		w.StartNoosphereRealmSessionWithOptions(opts)
	})
	w.glanceBar.SetOnOpenAvatar(func(realmID string) {
		w.OpenNoosphereAvatar(realmID)
	})
	if w.webHost != nil {
		w.webHost.SetOnCloseRequest(func() {
			w.CloseNoosphereAvatar()
		})
		w.webHost.SetOnOpenNoosphere(func(targetPath string) {
			w.handleAvatarOpenNoosphere(targetPath)
		})
		w.webHost.SetOnNavigate(func(targetPath string) {
			w.HandleNotificationDeepLink(targetPath)
		})
		w.webHost.SetOnOpenSettings(func(tab, _ string) {
			w.OpenSettings(tab)
		})
		w.webHost.SetOnEscape(func() {
			if w.NoosphereAvatarOpen() {
				w.CloseNoosphereAvatar()
			}
		})
	}
	w.noospherePage = noosphere.NewPage(store, client, noosphere.PageCallbacks{
		OnOpenSession: func(agentID, sessionID string) {
			w.OpenSessionInChat(agentID, sessionID)
		},
		OnBackToChat: func() {
			w.Navigate(state.RouteChat, "")
		},
		OnOpenExternal: func(targetURL string) {
			_ = w.openExternalURL(targetURL)
		},
	})
	w.inboxPage = noosphere.NewInboxPage(store, client, func(agentID, sessionID string) {
		w.OpenSessionInChat(agentID, sessionID)
	})
	w.inboxPage.SetOnOpenMeeting(func(meetingID string) {
		w.OpenMeeting(meetingID)
	})
	w.meetingsPage = meetings.NewPage(store, client)
	w.bindMeetingsCapsule()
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
		OnUpdateDaemon: func() {
			w.TriggerDaemonUpdate()
		},
	})
	w.settingsPage.SetMainPluginHost(w.pluginHost)
	w.settingsPage.SetAppProfileChangeCallback(func(mode string) {
		w.SetAppProfile(mode)
	})
	w.settingsPage.SetAppearanceChangeCallback(func(a settings.AppearanceState) {
		w.SetAppearance(a)
	})
	w.settingsPage.SetDesktopNotifyChangeCallback(func(enabled bool) {
		w.SetDesktopNotifyEnabled(enabled)
	})
	w.settingsPage.SetTestNotificationCallback(func() error {
		return w.SendTestDesktopNotification()
	})
	w.settingsPage.SetShortcutsChangeCallback(func(bindings map[string]string) {
		w.ApplyShortcutBindings(bindings, true)
	})
	w.appProfile = "developer"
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
	w.chatView.SetSuppressMainToasts(true)
	w.sidecar = sidecar.New(store, client)
	w.sidecar.SetPluginHost(w.pluginHost)
	w.sidecar.SetOfficePreviewHost(w.officePreview)
	w.sidecar.SetOpsPage(w.opsPage)
	w.sidecar.SetOnNavigate(func(route state.Route, subTab string) {
		w.Navigate(route, subTab)
	})
	w.lightbox = lightbox.New(store, client)
	w.shareModal = shareinbox.NewModal(store, client, shareinbox.Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			w.OpenSessionInChat(agentID, sessionID)
		},
		OnOpenTodos: func() {
			w.Navigate(state.RouteInbox, "")
		},
		OnOpenNoosphere: func(realmID string) {
			if strings.TrimSpace(realmID) != "" {
				w.store.Update(func(st *state.State) {
					st.Noosphere.ActiveRealmID = realmID
				})
			}
			w.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
		},
		OnInvalidate: func() {
			w.Invalidate()
		},
		OnItemChanged: func() {
			if w.collabPage != nil {
				w.collabPage.Refresh()
			}
		},
	})

	w.unsubStore = store.Subscribe(func() {
		w.Invalidate()
	})
	w.initBrowserURLSync()
	w.syncNavHistory()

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

// OfficePreviewHost returns the native OS Office IPreviewHandler embedding host.
func (w *Workbench) OfficePreviewHost() *bridge.OfficePreviewHost { return w.officePreview }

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

// ShareModal returns the global Share Inbox routing modal overlay.
func (w *Workbench) ShareModal() *shareinbox.Modal { return w.shareModal }

// SyncPendingShareInbox queries the backend share-inbox for any pending external shares
// (e.g. triggered after Windows ShareTarget wakes an existing single-instance window).
func (w *Workbench) SyncPendingShareInbox() {
	if w != nil && w.shareModal != nil {
		w.shareModal.LoadPending(true)
	}
}

func (w *Workbench) localRev() *state.LocalRev {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	if w.shellRev == nil {
		w.shellRev = state.NewLocalRev()
	}
	r := w.shellRev
	w.mu.Unlock()
	return r
}

// SetInvalidate binds an optional invalidation callback triggered on store updates.
func (w *Workbench) SetInvalidate(fn func()) {
	w.mu.Lock()
	w.invalidateFn = fn
	w.mu.Unlock()
}

// Invalidate invokes any explicitly bound invalidation callback (compatibility hook for tests).
func (w *Workbench) Invalidate() {
	w.mu.Lock()
	fn := w.invalidateFn
	w.mu.Unlock()
	if fn != nil {
		fn()
	}
	if w.hud != nil {
		w.hud.invalidatePlatformIfVisible()
	}
}

// AttachWindow binds a live mygo.Window to the Workbench, attaching the lazy WebHost,
// synchronizing persisted/system dark/light appearance, wiring file-drop handling,
// and activating OS network/power/display listeners.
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
	if w.officePreview != nil {
		w.officePreview.SetWindow(win)
	}
	w.localRev().Notify()
	w.bindWindowFileDrop(win)
	if win.Title() != WindowTitle {
		win.SetTitle(WindowTitle)
	}
	if iconBytes, err := icons.FS.ReadFile("raster/brand-logo.png"); err == nil && len(iconBytes) > 0 {
		_ = win.SetIcon(iconBytes)
	}
	if mygo.App.IsReady() {
		w.mu.Lock()
		mode := settings.NormalizeThemeMode(w.themeMode)
		w.mu.Unlock()
		w.applyThemeModeToStoreAndOS(mode)
		off := mygo.Theme.OnUpdated(func() {
			w.mu.Lock()
			curMode := settings.NormalizeThemeMode(w.themeMode)
			override := w.userThemeSet || curMode != "system"
			w.mu.Unlock()
			if !override && mygo.App.IsReady() {
				w.store.SetDark(mygo.Theme.IsDark())
				if w.capsule != nil {
					w.capsule.invalidate()
				}
				if w.hud != nil {
					w.hud.invalidatePlatformIfVisible()
				}
			}
		})
		w.mu.Lock()
		if w.unsubTheme != nil {
			w.unsubTheme()
		}
		w.unsubTheme = off
		w.mu.Unlock()
		w.setupDesktopNativeHooks()
	}
}

// OnMainWindowHidden releases idle embedded WebView2 / Office IPreviewHandler resources
// when the main window is hidden into the system tray so background memory drops cleanly
// without interrupting active meeting recordings or real-time event streams.
func (w *Workbench) OnMainWindowHidden() {
	if w == nil {
		return
	}
	w.mu.Lock()
	hadAvatar := w.avatarOpen
	w.avatarOpen = false
	w.avatarRealmID = ""
	w.mu.Unlock()
	if hadAvatar {
		w.localRev().Notify()
	}
	w.releasePluginWebView()
	if w.webHost != nil {
		w.webHost.Release()
	}
	if w.sidecar != nil {
		w.sidecar.ReleasePreview()
	}
	if w.settingsPage != nil {
		w.settingsPage.ReleaseRedactionWebView()
	}
	if w.officePreview != nil {
		w.officePreview.SetOverlayOccluded(true)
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
		w.localRev().Notify()
		w.Invalidate()
	}
}

func (w *Workbench) mainWindow() *mygo.Window {
	if w == nil {
		return nil
	}
	w.mu.Lock()
	win := w.mainWin
	w.mu.Unlock()
	return win
}

// TriggerDaemonUpdate initiates the user-confirmed small-kernel update flow.
func (w *Workbench) TriggerDaemonUpdate() {
	if w == nil || w.tray == nil {
		return
	}
	w.tray.TriggerDaemonUpdate()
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

// OpenBotGroup opens the Bot Groups workspace (RouteCollab / CollabTabGroups) and records SelectedBotGroupID.
func (w *Workbench) OpenBotGroup(groupID string) {
	groupID = strings.TrimSpace(groupID)
	if groupID != "" {
		w.store.Update(func(st *state.State) {
			st.SelectedBotGroupID = groupID
		})
	}
	w.Navigate(state.RouteCollab, state.CollabTabGroups)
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
	if w.shareModal != nil {
		w.shareModal.SetClient(w.client)
	}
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
// and applies it to store.Dark unless the user explicitly configured light/dark mode.
func (w *Workbench) SyncSystemTheme() {
	if !mygo.App.IsReady() {
		return
	}
	w.mu.Lock()
	override := w.userThemeSet || settings.NormalizeThemeMode(w.themeMode) != "system"
	w.mu.Unlock()
	if override {
		return
	}
	w.store.SetDark(mygo.Theme.IsDark())
}

// ToggleTheme switches Light/Dark mode, syncs native window appearance across all windows,
// and persists the choice locally and to backend preferences.
func (w *Workbench) ToggleTheme() {
	var curDark bool
	w.store.Read(func(st *state.State) {
		curDark = st.Dark
	})
	appear := w.Appearance()
	if curDark {
		appear.ThemeMode = "light"
	} else {
		appear.ThemeMode = "dark"
	}
	w.SetAppearance(appear)
}

// AppProfile returns the authoritative global work mode ("developer" or "office").
func (w *Workbench) AppProfile() string {
	if w == nil {
		return "developer"
	}
	w.mu.Lock()
	mode := w.appProfile
	w.mu.Unlock()
	return normalizeWorkbenchAppProfile(mode)
}

// SetAppProfile updates the single authoritative global work mode ("developer" | "office"),
// synchronizes Sidebar, NavRail, Settings, and QuickHUD, and persists it to backend plugin config
// configs["app-profile"]["mode"].
func (w *Workbench) SetAppProfile(mode string) {
	if w == nil {
		return
	}
	w.appProfileSeq.Add(1)
	w.applyAppProfile(mode, true)
}

func normalizeWorkbenchAppProfile(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "office") {
		return "office"
	}
	return "developer"
}

func (w *Workbench) applyAppProfile(mode string, persist bool) {
	norm := normalizeWorkbenchAppProfile(mode)
	w.mu.Lock()
	w.appProfile = norm
	w.mu.Unlock()

	if w.sidebar != nil {
		w.sidebar.SetAppProfile(norm)
	}
	if w.navRail != nil {
		w.navRail.SetAppProfile(norm)
	}
	if w.settingsPage != nil {
		w.settingsPage.SyncAppProfile(norm)
	}
	w.localRev().Notify()
	if w.hud != nil {
		w.hud.notify()
	}
	w.Invalidate()

	if persist && w.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := w.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{
					"app-profile": {
						"mode": norm,
					},
				},
			})
			if err != nil && w.store != nil {
				w.store.PushToast("保存工作模式失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
			}
		}()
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
	if w.NoosphereAvatarOpen() {
		w.CloseNoosphereAvatar()
	}
	if route == "" {
		route = state.RouteChat
	}
	if route == state.RouteSettings {
		w.OpenSettings(subTab)
		return
	}
	if spec, ok := plugins_host.LookupWebViewPluginByRoute(route, subTab); ok {
		w.OpenPluginPage(spec.PluginID, spec.PageID, spec.Title, spec.TargetURL)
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
			w.syncNavHistory()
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
	w.syncNavHistory()
	w.Invalidate()
}

// OpenSettings opens the dedicated standalone native Settings window ("星序 · 设置")
// on Desktop when mygo.App is ready, or gracefully falls back to in-window RouteSettings
// on Browser WASM and headless ui.NewTester environments.
func (w *Workbench) OpenSettings(tab string) {
	if w.NoosphereAvatarOpen() {
		w.CloseNoosphereAvatar()
	}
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
	w.syncNavHistory()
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
// workspace-noosphere-avatar always launches in 100% fullscreen overlay mode (Task #15).
func (w *Workbench) OpenPluginPage(pluginID, pageID, title, targetURL string) {
	if strings.EqualFold(strings.TrimSpace(pluginID), "workspace-noosphere-avatar") {
		w.OpenNoosphereAvatar("")
		return
	}
	if w.NoosphereAvatarOpen() {
		w.CloseNoosphereAvatar()
	}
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
	if w.settingsWin != nil && w.settingsWin.IsOpen() {
		w.FocusMainWindow()
	}
	w.syncNavHistory()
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
	return bridge.OpenExternal(targetURL, ui.Current())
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

// OpenNoosphereAvatar launches the Noosphere Avatar (/noosphere/voice?embed=1&fullscreen=1)
// in a 100% fullscreen overlay (below the 34px desktop Braun titlebar, with zero NavRail,
// zero Sidebar, and zero PluginHost toolbar). The Avatar can collapse itself via
// window.__astrorderCloseAvatar() / postMessage / Esc / Mouse Back (Task #15).
func (w *Workbench) OpenNoosphereAvatar(realmID string) {
	// NS-13: Respect workspace-noosphere-avatar plugin disable gate.
	if w.store != nil && !w.store.IsPluginEnabled("workspace-noosphere-avatar") {
		w.store.PushToast("「识海化身」插件已停用，请在设置中启用后再打开", state.ToastWarning, 3*time.Second)
		return
	}
	realmID = strings.TrimSpace(realmID)
	if realmID == "" && w.store != nil {
		w.store.Read(func(st *state.State) {
			realmID = strings.TrimSpace(st.Noosphere.ActiveRealmID)
		})
	}
	if w.webHost != nil && w.client != nil {
		base, tok := w.client.Endpoint()
		w.webHost.SetAuthCookie(base, tok)
	}
	if w.hud != nil && w.hud.IsOpen() {
		w.hud.Close()
	}
	if w.glanceBar != nil && w.glanceBar.NewChatDialogOpen() {
		w.glanceBar.CloseNewChatDialog()
	}
	if w.sidecar != nil {
		w.sidecar.ClearPreviewActive()
	}
	w.mu.Lock()
	w.avatarOpen = true
	w.avatarRealmID = realmID
	w.mu.Unlock()
	if w.settingsWin != nil && w.settingsWin.IsOpen() {
		w.FocusMainWindow()
	}
	w.localRev().Notify()
	w.Invalidate()
}

// CloseNoosphereAvatar collapses the fullscreen Noosphere Avatar overlay, immediately
// destroys its WebView2/iframe instance (0 MB idle RAM), and returns to the underlying view.
func (w *Workbench) CloseNoosphereAvatar() {
	w.mu.Lock()
	wasOpen := w.avatarOpen
	w.avatarOpen = false
	w.avatarRealmID = ""
	w.mu.Unlock()
	if !wasOpen {
		return
	}
	if w.webHost != nil {
		w.webHost.Release()
	}
	w.localRev().Notify()
	w.Invalidate()
}

// NoosphereAvatarOpen reports whether the fullscreen Noosphere Avatar overlay is open.
func (w *Workbench) NoosphereAvatarOpen() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	open := w.avatarOpen
	w.mu.Unlock()
	return open
}

// NoosphereAvatarURL returns the resolved URL for the fullscreen Noosphere Avatar WebView.
func (w *Workbench) NoosphereAvatarURL() string {
	var dark bool
	var realmID string
	w.mu.Lock()
	realmID = w.avatarRealmID
	w.mu.Unlock()
	if w.store != nil {
		w.store.Read(func(st *state.State) {
			dark = st.Dark
			if realmID == "" {
				realmID = strings.TrimSpace(st.Noosphere.ActiveRealmID)
			}
		})
	}
	return w.resolveNoosphereAvatarURL(realmID, dark)
}

func (w *Workbench) resolveNoosphereAvatarURL(realmID string, dark bool) string {
	q := url.Values{}
	q.Set("embed", "1")
	q.Set("fullscreen", "1")
	if dark {
		q.Set("theme", "dark")
	} else {
		q.Set("theme", "light")
	}
	if realmID = strings.TrimSpace(realmID); realmID != "" {
		q.Set("realm", realmID)
	}
	rel := "/noosphere/voice?" + q.Encode()
	if w.client == nil {
		return rel
	}
	// NS-13: Never put plaintext Bearer token into URL query parameters; authentication is
	// established via WebHost SetAuthCookie (HttpOnly session cookie on Desktop) or same-origin cookies on WASM.
	base, _ := w.client.Endpoint()
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return rel
	}
	return base + rel
}

func (w *Workbench) handleAvatarOpenNoosphere(targetPath string) {
	realmID := ""
	if parsed, err := url.Parse(strings.TrimSpace(targetPath)); err == nil {
		realmID = strings.TrimSpace(parsed.Query().Get("realm"))
	}
	w.CloseNoosphereAvatar()
	if realmID != "" && w.store != nil {
		w.store.Update(func(st *state.State) {
			st.Noosphere.ActiveRealmID = realmID
		})
	}
	w.Navigate(state.RouteNoosphere, state.NoosphereTabPulse)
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
	case state.RouteMeetings:
		if sub != "" && w.meetingsPage != nil {
			w.meetingsPage.SelectMeetingByID(sub)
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
	w.beginNavBatch()
	defer w.endNavBatch()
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
	unsubStore := w.unsubStore
	w.unsubStore = nil
	w.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if unsubStore != nil {
		unsubStore()
	}
	if w.store != nil {
		_ = w.store.FlushComposerDrafts()
		_ = w.store.FlushMessageCache()
	}
	if unsubTheme != nil {
		unsubTheme()
	}
	w.closeDesktopNativeHooks()
	w.stopLiveRefreshTimers()
	w.closeBrowserURLSync()
	w.mu.Lock()
	w.avatarOpen = false
	w.avatarRealmID = ""
	w.mu.Unlock()
	w.releasePluginWebView()
	if w.sidecar != nil {
		w.sidecar.Release()
	}
	if w.officePreview != nil {
		w.officePreview.Close()
	}
	if w.opsPage != nil {
		w.opsPage.Close()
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

	// Check for any pending external shares (e.g. cold launch from Windows WeChat ShareTarget).
	if w.shareModal != nil {
		w.shareModal.LoadPending(true)
	}

	// Keep active session view lease & bastion-ssh active-chat registration warm every 30s
	// so Native MyGo stays authoritative over background WebView clients.
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var aid, sid, title string
				w.store.Read(func(st *state.State) {
					if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
						aid, sid, title = sess.AgentID, sess.ID, sess.Title
					}
				})
				if aid != "" && sid != "" {
					hbCtx, hbCancel := context.WithTimeout(ctx, 4*time.Second)
					_ = w.client.RenewSessionView(hbCtx, sid, aid)
					if w.opsPage != nil {
						w.opsPage.ReportBastionActiveChat(hbCtx, aid, sid, title)
					}
					hbCancel()
				}
			}
		}
	}()

	// 2. Real-time WebSocket / SSE event stream feeding store.ApplyEvent -> win.Invalidate().
	w.client.SubscribeEvents(
		ctx,
		func(ev api.EventEnvelope) {
			prevStatus, newTurnID := w.capturePreEventRefreshState(ev)
			w.store.ApplyEvent(ev)
			w.handleLiveEventRefresh(ctx, ev, prevStatus, newTurnID)
			if ev.Type == "draft_shelf.updated" {
				w.handleDraftShelfUpdatedEvent(ctx, ev)
			}
			if ev.Type == "notification.created" {
				w.surfaceLiveNotificationInIsland(ev)
			}
			if w.shareModal != nil && w.shareModal.HandleEvent(ev) {
				if ev.Type == "share_inbox.received" {
					w.FocusMainWindow()
				}
			}
			if w.noospherePage != nil && strings.HasPrefix(ev.Type, "noosphere.") {
				w.noospherePage.HandleEvent(ev)
			}
			if w.opsPage != nil && strings.HasPrefix(ev.Type, "bastion.") {
				if _, openSidecar, focusWin := w.opsPage.HandleBastionEvent(ev); openSidecar {
					w.Navigate(state.RouteOps, state.OpsTabBastion)
					if focusWin {
						w.FocusMainWindow()
					}
				}
			}
			if w.capsule != nil && strings.HasPrefix(ev.Type, "audio.native_recording.") {
				w.capsule.HandleRecordingEvent(ev)
			}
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
			if connected && w.wsHadConnected.Swap(true) {
				// Reconnected after disconnect or OS sleep/wake: transient cursor==0
				// live events (e.g. Codex deltas/tool items) are never replayed from
				// the cursor log, so resync bootstrap + active transcript immediately.
				w.triggerResync(ctx)
			}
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

	wg.Add(11)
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
			w.syncNavHistory()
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
		profileSeq := w.appProfileSeq.Load()
		appearSeq := w.appearanceSeq.Load()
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
			if profile, hasProfile := parseAppProfileConfig(plugCfg.Configs); hasProfile && w.appProfileSeq.Load() == profileSeq {
				w.applyAppProfile(profile, false)
			}
			if appear, desktopNotify, hasAppear := parseAppearanceConfig(plugCfg.Configs); hasAppear && w.appearanceSeq.Load() == appearSeq {
				w.applyAppearance(appear, false)
				if desktopNotify != nil {
					w.mu.Lock()
					w.desktopNotify = *desktopNotify
					w.mu.Unlock()
					if w.settingsPage != nil {
						w.settingsPage.SyncDesktopNotify(*desktopNotify)
					}
				}
				_ = w.SaveShellPrefs()
			}
			if sc, hasSC := parseShortcutBindingsConfig(plugCfg.Configs); hasSC {
				w.ApplyShortcutBindings(sc, false)
				if w.settingsPage != nil {
					w.settingsPage.SyncShortcutBindings(sc)
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		if integrations, err := w.client.ListIntegrations(reqCtx); err == nil {
			w.store.SetIntegrations(integrations)
			w.hydratePendingIntegrationPage(integrations)
		}
	}()
	go func() {
		defer wg.Done()
		if conciergeState, err := w.client.GetConciergeState(reqCtx); err == nil {
			w.store.Update(func(st *state.State) {
				cp := conciergeState
				st.Noosphere.Concierge = &cp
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
	go func() {
		defer wg.Done()
		if groups, err := w.client.ListBotGroups(reqCtx); err == nil {
			w.store.SetBotGroups(groups)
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
			w.syncNavHistory()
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
	pendingAID, pendingSID := w.consumePendingURLSession()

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
	if pendingSID != "" {
		for _, s := range allSessions {
			if s.ID == pendingSID && (pendingAID == "" || s.AgentID == pendingAID) && s.AgentID != "" {
				w.store.SetActiveSession(s.AgentID, s.ID)
				return s.AgentID, s.ID
			}
		}
	}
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
	var noticeKey string
	key := api.ScopeKey(agentID, sessionID)
	w.store.Read(func(st *state.State) {
		wasUnread = st.UnreadSessions[key]
		cursor = st.Cursor
		noticeKey = key
		if n, ok := st.LatestNotifications[key]; ok {
			if n.Cursor > cursor {
				cursor = n.Cursor
			}
			if strings.TrimSpace(n.Key) != "" {
				noticeKey = strings.TrimSpace(n.Key)
			}
		}
	})

	w.store.SetActiveSession(agentID, sessionID)
	w.syncNavHistory()

	if w.client == nil {
		return
	}

	// Hydrate persisted client transcript cache immediately (<2ms instant paint) before
	// deciding whether to display the loading skeleton; background ListMessages still
	// revalidates silently right after!
	w.markSessionLoadingIfUncached(agentID, sessionID)

	// Mark read in a separate fire-and-forget goroutine so it NEVER delays ListMessages!
	if wasUnread {
		go func(nk string, cur int64) {
			rCtx, rCancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer rCancel()
			_, _ = w.client.MarkSessionRead(rCtx, key, api.SessionReadMarker{
				NoticeKey: nk,
				Cursor:    cur,
			})
		}(noticeKey, cursor)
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
	var proj api.Project
	var ag api.Agent
	w.store.Read(func(st *state.State) {
		sess, hasSess = st.Sessions[key]
		ag = st.Agents[sess.AgentID]
		for _, p := range st.Projects {
			if (sess.ProjectID != "" && (p.ProjectID == sess.ProjectID || p.ID == sess.ProjectID)) ||
				(sess.Workspace != "" && strings.EqualFold(strings.TrimRight(strings.ReplaceAll(p.Workspace, `\`, "/"), "/"), strings.TrimRight(strings.ReplaceAll(sess.Workspace, `\`, "/"), "/"))) {
				proj = p
				break
			}
		}
	})
	if !hasSess {
		sess = api.Session{ID: sessionID, AgentID: agentID}
	}
	isDormant := sess.Status != "running" && sess.Status != "waiting_approval"

	loadTimeout := 15 * time.Second
	if isDormant {
		loadTimeout = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(parentCtx, loadTimeout)
	defer cancel()

	// Renew backend view lease asynchronously so app-server keeps this session warm.
	go func() {
		vCtx, vCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer vCancel()
		_ = w.client.RenewSessionView(vCtx, sessionID, agentID)
		if w.opsPage != nil {
			w.opsPage.ReportBastionActiveChat(vCtx, agentID, sessionID, sess.Title)
		}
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

	// 5. Project Draft Shelf (canonical scope shared across PC, Mobile, and Web;
	//    transparently migrates any pre-unification legacy project:<id> drafts).
	draftScope, _, _ := state.ResolveProjectDraftShelf(sess, proj, ag)
	if draftScope != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			shelf, err := w.client.GetDraftShelf(ctx, draftScope)
			if err != nil || w.sessionLoadSeq.Load() != seq {
				return
			}
			if shelf.Revision == 0 && len(shelf.Entries) == 0 {
				for _, legacyScope := range state.LegacyProjectDraftScopes(sess, proj, draftScope) {
					leg, lErr := w.client.GetDraftShelf(ctx, legacyScope)
					if lErr == nil && len(leg.Entries) > 0 {
						if migrated, mErr := w.client.SaveDraftShelf(ctx, draftScope, 0, leg.Entries); mErr == nil {
							shelf = migrated
							_, _ = w.client.SaveDraftShelf(ctx, legacyScope, leg.Revision, []api.DraftShelfEntry{})
						} else {
							shelf.Entries = leg.Entries
						}
						break
					}
				}
			}
			if w.sessionLoadSeq.Load() != seq {
				return
			}
			w.store.Update(func(st *state.State) {
				if st.Drafts != nil {
					st.Drafts.Load(draftScope, shelf.Revision, shelf.Entries)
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

func (w *Workbench) handleDraftShelfUpdatedEvent(ctx context.Context, ev api.EventEnvelope) {
	if w.client == nil || w.store == nil || len(ev.Data) == 0 {
		return
	}
	var meta struct {
		Scope    string          `json:"scope"`
		ScopeKey string          `json:"scope_key"`
		Revision int64           `json:"revision"`
		Version  int64           `json:"version"`
		Entries  json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(ev.Data, &meta) != nil {
		return
	}
	// If entries were already embedded, reducer.go hydrated Store.Drafts directly.
	if len(meta.Entries) > 0 && string(meta.Entries) != "null" {
		return
	}
	scope := strings.TrimSpace(meta.Scope)
	if scope == "" {
		scope = strings.TrimSpace(meta.ScopeKey)
	}
	if scope == "" {
		return
	}
	rev := meta.Revision
	if rev == 0 && meta.Version > 0 {
		rev = meta.Version
	}
	var shouldFetch bool
	w.store.Read(func(st *state.State) {
		if st.Drafts == nil {
			return
		}
		curRev := st.Drafts.Revision(scope)
		if rev > 0 && curRev >= rev {
			return
		}
		if curRev > 0 {
			shouldFetch = true
			return
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			var proj api.Project
			for _, pr := range st.Projects {
				if sess.ProjectID != "" && (pr.ProjectID == sess.ProjectID || pr.ID == sess.ProjectID) {
					proj = pr
					break
				}
			}
			ag := st.Agents[sess.AgentID]
			activeScope, _, _ := state.ResolveProjectDraftShelf(sess, proj, ag)
			if activeScope == scope {
				shouldFetch = true
			}
		}
	})
	if !shouldFetch {
		return
	}
	go func() {
		fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		shelf, err := w.client.GetDraftShelf(fetchCtx, scope)
		if err != nil {
			return
		}
		w.store.Update(func(st *state.State) {
			if st.Drafts != nil && shelf.Revision >= st.Drafts.Revision(scope) {
				st.Drafts.Load(scope, shelf.Revision, shelf.Entries)
			}
		})
		w.Invalidate()
	}()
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
		realms     []api.NoosphereRealm
		concierge  *api.ConciergeLiveState
	)
	w.store.Read(func(st *state.State) {
		nooEnabled = state.IsPluginEnabledInMap(st.EnabledPlugins, "workspace-noosphere")
		if st.Noosphere.ConciergeBound {
			nooEnabled = true
		}
		realmID = st.Noosphere.ActiveRealmID
		if realmID == "" && st.Noosphere.Concierge != nil {
			realmID = api.ConciergeActiveRealmID(st.Noosphere.Concierge)
		}
		if realmID == "" {
			realmID = st.Noosphere.Glance.ActiveRealmID
		}
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
		if len(realms) == 0 && st.Noosphere.Overview != nil {
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
		}
		if st.Noosphere.Concierge != nil {
			cp := *st.Noosphere.Concierge
			concierge = &cp
		}
	})

	if !nooEnabled {
		w.store.Update(func(st *state.State) {
			st.ActiveRoute = state.RouteChat
			st.ActiveSessionKey = ""
			st.Noosphere.ChatHomeActive = false
		})
		w.syncNavHistory()
		w.Invalidate()
		return
	}

	w.store.Update(func(st *state.State) {
		st.ActiveRoute = state.RouteChat
		st.ActiveSubTab = ""
		st.Noosphere.ActiveView = state.NoosphereTabChat
		st.Noosphere.ChatHomeActive = true
	})
	w.syncNavHistory()
	if w.glanceBar != nil {
		w.glanceBar.Refresh()
	}

	if w.client != nil {
		go func(rID string, sessList []api.Session, cachedRealms []api.NoosphereRealm, cachedCS *api.ConciergeLiveState) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			found, csPtr, ovRealms, err := w.client.LookupNoosphereChatSessionWithState(ctx, sessList, rID)
			if csPtr != nil {
				w.store.Update(func(st *state.State) {
					cp := *csPtr
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = csPtr.BoundMode
				})
			}
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				w.selectNoosphereHomeSession(found.AgentID, found.ID)
				return
			}
			effRealms := ovRealms
			if len(effRealms) == 0 {
				effRealms = cachedRealms
			}
			effCS := csPtr
			if effCS == nil {
				effCS = cachedCS
			}
			if local := api.ResolveNoosphereChatSession(sessList, effRealms, effCS, rID); local != nil {
				w.selectNoosphereHomeSession(local.AgentID, local.ID)
				return
			}
			// No bound Noosphere session found yet for this realm: show clean empty/starter state.
			w.store.Update(func(st *state.State) {
				if st.Noosphere.ChatHomeActive {
					st.ActiveSessionKey = ""
				}
			})
			w.Invalidate()
		}(realmID, sessions, realms, concierge)
		return
	}

	if local := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID); local != nil {
		w.selectNoosphereHomeSession(local.AgentID, local.ID)
		return
	}
	w.store.Update(func(st *state.State) {
		st.ActiveSessionKey = ""
	})
	w.Invalidate()
}

// StartNoosphereRealmSession creates a fresh managed Noosphere realm session using default
// options while preserving old conversation turns in-page above the new session.
func (w *Workbench) StartNoosphereRealmSession(realmID string) {
	w.StartNoosphereRealmSessionWithOptions(noosphere.NewChatOptions{
		RealmID: strings.TrimSpace(realmID),
	})
}

// StartNoosphereRealmSessionWithOptions archives the outgoing Noosphere session's messages
// into state.NoosphereState.ArchivedHistory (preserving old chat history in-page above a
// crisp divider — Task #16), creates a fresh managed Noosphere realm session with the user's
// chosen Agent, Model, Reasoning Effort (思考度), and Permission (权限) policy, migrates
// schedules from the realm's previous bound session, persists Concierge bindings, and
// activates it inside the 识海会话页.
func (w *Workbench) StartNoosphereRealmSessionWithOptions(opts noosphere.NewChatOptions) {
	if w.client == nil {
		w.store.PushToast("离线模式下无法新建识海对话", state.ToastWarning, 3*time.Second)
		return
	}

	var (
		sessions    []api.Session
		realms      []api.NoosphereRealm
		concierge   *api.ConciergeLiveState
		agents      []api.Agent
		agentsByID  = make(map[string]api.Agent)
		curSess     api.Session
		hasCurSess  bool
		curKey      string
		curMsgs     []api.Message
		realmID     = strings.TrimSpace(opts.RealmID)
		activeRealm string
	)
	w.store.Read(func(st *state.State) {
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		for _, a := range st.Agents {
			agents = append(agents, a)
			agentsByID[a.ID] = a
		}
		curKey = strings.TrimSpace(st.ActiveSessionKey)
		curSess, hasCurSess = st.Sessions[curKey]
		if curKey != "" && len(st.Messages[curKey]) > 0 {
			curMsgs = append([]api.Message(nil), st.Messages[curKey]...)
		}
		realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
		if len(realms) == 0 && st.Noosphere.Overview != nil {
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
		}
		if st.Noosphere.Concierge != nil {
			cp := *st.Noosphere.Concierge
			concierge = &cp
		}
		activeRealm = strings.TrimSpace(st.Noosphere.ActiveRealmID)
		if realmID == "" {
			realmID = activeRealm
		}
	})

	// Synchronously preserve already-loaded messages of the outgoing session right away so
	// there is zero blank flash before the async create finishes.
	if hasCurSess && len(curMsgs) > 0 {
		ag := agentsByID[curSess.AgentID]
		w.store.ArchiveNoosphereSessionHistory(realmID, state.NoospherePriorSegment{
			RealmID:    realmID,
			SessionKey: curKey,
			SessionID:  curSess.ID,
			AgentID:    curSess.AgentID,
			AgentKind:  ag.Kind,
			AgentName:  ag.Name,
			Title:      curSess.Title,
			UpdatedAt:  firstNonEmptyShellStr(curSess.UpdatedAt, curSess.CreatedAt),
			Messages:   curMsgs,
		})
	}

	w.store.PushToast("正在开启新的识海对话…", state.ToastInfo, 2*time.Second)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		// Refresh authoritative concierge state & realms first so workspace/binding is never stale.
		if cs, err := w.client.GetConciergeState(ctx); err == nil {
			cp := cs
			concierge = &cp
			w.store.Update(func(st *state.State) {
				st.Noosphere.Concierge = &cp
				st.Noosphere.ConciergeBound = cs.BoundMode
			})
		}
		if len(realms) == 0 {
			if ov, err := w.client.GetNoosphereOverview(ctx, ""); err == nil {
				realms = ov.Realms
			}
		}

		targetRealmID := strings.TrimSpace(realmID)
		if targetRealmID == "" && concierge != nil {
			targetRealmID = api.ConciergeActiveRealmID(concierge)
		}
		if targetRealmID == "" {
			for _, r := range realms {
				if r.ID == "realm_work" || strings.EqualFold(r.Slug, "work") {
					targetRealmID = r.ID
					break
				}
			}
		}
		if targetRealmID == "" && len(realms) > 0 {
			targetRealmID = realms[0].ID
		}

		var targetRealm *api.NoosphereRealm
		for i := range realms {
			if realms[i].ID == targetRealmID || strings.EqualFold(realms[i].Slug, targetRealmID) {
				targetRealm = &realms[i]
				targetRealmID = realms[i].ID
				break
			}
		}

		// Pick agent: explicit user selection > concierge bound_agent_id > active session's agent > first ready agent.
		var agentID, agentConnID string
		if wanted := strings.TrimSpace(opts.AgentID); wanted != "" {
			for _, a := range agents {
				if a.ID == wanted {
					agentID = a.ID
					agentConnID = a.ConnectionID
					break
				}
			}
			if agentID == "" {
				agentID = wanted
			}
		}
		if agentID == "" && concierge != nil && concierge.Settings != nil {
			if bid, ok := concierge.Settings["bound_agent_id"].(string); ok && strings.TrimSpace(bid) != "" {
				for _, a := range agents {
					if a.ID == strings.TrimSpace(bid) {
						agentID = a.ID
						agentConnID = a.ConnectionID
						break
					}
				}
			}
		}
		if agentID == "" && curSess.AgentID != "" {
			for _, a := range agents {
				if a.ID == curSess.AgentID && a.Status == "ready" {
					agentID = a.ID
					agentConnID = a.ConnectionID
					break
				}
			}
		}
		if agentID == "" {
			for _, a := range agents {
				if a.Status == "ready" {
					agentID = a.ID
					agentConnID = a.ConnectionID
					break
				}
			}
		}
		if agentID == "" && len(agents) > 0 {
			agentID = agents[0].ID
			agentConnID = agents[0].ConnectionID
		}
		if agentID == "" {
			w.store.PushToast("当前没有可用的 Agent 引擎，无法新建识海对话", state.ToastError, 3500*time.Millisecond)
			return
		}

		var boundConnID, boundWorkspace string
		if concierge != nil && concierge.Settings != nil {
			if s, ok := concierge.Settings["bound_connection_id"].(string); ok {
				boundConnID = strings.TrimSpace(s)
			}
			if s, ok := concierge.Settings["bound_workspace"].(string); ok {
				boundWorkspace = strings.TrimSpace(s)
			}
		}
		if boundConnID == "" {
			boundConnID = agentConnID
		}

		targetWorkspace := ""
		if targetRealm != nil {
			targetWorkspace = strings.TrimSpace(targetRealm.ManagedWorkspace)
			if wsInfo, err := w.client.GetNoosphereRealmWorkspace(ctx, targetRealm.ID, boundConnID, boundWorkspace); err == nil && strings.TrimSpace(wsInfo.Workspace) != "" {
				targetWorkspace = strings.TrimSpace(wsInfo.Workspace)
			}
		}
		if targetWorkspace == "" {
			targetWorkspace = boundWorkspace
		}
		projectName := "识海"
		if targetRealm != nil && strings.TrimSpace(targetRealm.Name) != "" {
			projectName = "识海 · " + strings.TrimSpace(targetRealm.Name)
		}

		prevSess := api.ResolveNoosphereChatSession(sessions, realms, concierge, targetRealmID)
		// Ensure the outgoing realm session's transcript is archived under targetRealmID (fetching from
		// backend if it hadn't been loaded into memory yet) BEFORE switching to the new session!
		archiveTarget := prevSess
		if archiveTarget == nil && hasCurSess {
			cp := curSess
			archiveTarget = &cp
		}
		if archiveTarget != nil && archiveTarget.AgentID != "" && archiveTarget.ID != "" {
			archKey := api.ScopeKey(archiveTarget.AgentID, archiveTarget.ID)
			var archMsgs []api.Message
			w.store.Read(func(st *state.State) {
				if ms := st.Messages[archKey]; len(ms) > 0 {
					archMsgs = append([]api.Message(nil), ms...)
				}
			})
			if len(archMsgs) == 0 {
				if fetched, _, mErr := w.client.ListMessages(ctx, archiveTarget.ID, archiveTarget.AgentID, "", 50); mErr == nil && len(fetched) > 0 {
					archMsgs = fetched
				}
			}
			if len(archMsgs) > 0 {
				ag := agentsByID[archiveTarget.AgentID]
				w.store.ArchiveNoosphereSessionHistory(targetRealmID, state.NoospherePriorSegment{
					RealmID:    targetRealmID,
					SessionKey: archKey,
					SessionID:  archiveTarget.ID,
					AgentID:    archiveTarget.AgentID,
					AgentKind:  ag.Kind,
					AgentName:  ag.Name,
					Title:      archiveTarget.Title,
					UpdatedAt:  firstNonEmptyShellStr(archiveTarget.UpdatedAt, archiveTarget.CreatedAt),
					Messages:   archMsgs,
				})
			}
		}
		// If the user started from "全部" (activeRealm == "") and had curMsgs loaded, make sure
		// they are also filed under targetRealmID so switching into targetRealmID preserves them!
		if hasCurSess && len(curMsgs) > 0 && targetRealmID != "" && targetRealmID != realmID {
			ag := agentsByID[curSess.AgentID]
			w.store.ArchiveNoosphereSessionHistory(targetRealmID, state.NoospherePriorSegment{
				RealmID:    targetRealmID,
				SessionKey: curKey,
				SessionID:  curSess.ID,
				AgentID:    curSess.AgentID,
				AgentKind:  ag.Kind,
				AgentName:  ag.Name,
				Title:      curSess.Title,
				UpdatedAt:  firstNonEmptyShellStr(curSess.UpdatedAt, curSess.CreatedAt),
				Messages:   curMsgs,
			})
		}

		req := api.CreateSessionRequest{
			AgentID:          agentID,
			Workspace:        targetWorkspace,
			ProjectName:      projectName,
			Provider:         strings.TrimSpace(opts.Provider),
			Model:            strings.TrimSpace(opts.Model),
			Effort:           strings.TrimSpace(opts.Effort),
			NoosphereRealmID: targetRealmID,
		}
		if req.NoosphereRealmID == "" {
			req.NoosphereRealmID = "auto"
		}
		if prevSess != nil && prevSess.AgentID != "" && prevSess.ID != "" {
			req.MigrateSchedulesFromAgentID = prevSess.AgentID
			req.MigrateSchedulesFromSessionID = prevSess.ID
		}

		created, err := w.client.CreateSession(ctx, req)
		if err != nil {
			w.store.PushToast("新建识海对话失败："+err.Error(), state.ToastError, 4*time.Second)
			return
		}

		approvalMode := strings.TrimSpace(opts.ApprovalMode)
		if approvalMode != "" {
			if aErr := w.client.SetSessionApprovalMode(ctx, created.ID, created.AgentID, approvalMode); aErr == nil {
				created.SelectedApprovalMode = approvalMode
			}
		}
		if req.Provider != "" && created.SelectedModelProvider == "" {
			created.SelectedModelProvider = req.Provider
		}
		if req.Model != "" && created.SelectedModel == "" {
			created.SelectedModel = req.Model
		}
		if req.Effort != "" && created.SelectedReasoningEffort == "" {
			created.SelectedReasoningEffort = req.Effort
		}

		createdKey := api.ScopeKey(created.AgentID, created.ID)
		w.store.Update(func(st *state.State) {
			st.Sessions[createdKey] = created
			st.Messages[createdKey] = nil
			st.MessagesLoaded[createdKey] = true
			st.MessagesLoading[createdKey] = false
			st.ActiveRoute = state.RouteChat
			st.Noosphere.ChatHomeActive = true
			st.Noosphere.ActiveView = state.NoosphereTabChat
			if targetRealmID != "" {
				st.Noosphere.ActiveRealmID = targetRealmID
			}
			if req.Provider != "" {
				st.Composer.SelectedProvider = req.Provider
			}
			if req.Model != "" {
				st.Composer.SelectedModel = req.Model
			}
			if req.Effort != "" {
				st.Composer.SelectedEffort = req.Effort
			}
			if approvalMode != "" {
				st.Composer.ApprovalMode = approvalMode
			}
		})

		titleHint := strings.TrimSpace(created.Title)
		if titleHint == "" {
			titleHint = projectName
		}
		patch := map[string]any{
			"steward_session_key":   createdKey,
			"steward_session_title": titleHint,
			"bound_agent_id":        created.AgentID,
		}
		if targetRealmID != "" {
			patch["active_realm_id"] = targetRealmID
			patch["realm_session_realm_id"] = targetRealmID
		}
		if updatedCS, uErr := w.client.UpdateConciergeSettings(ctx, patch); uErr == nil {
			w.store.Update(func(st *state.State) {
				cp := updatedCS
				st.Noosphere.Concierge = &cp
				st.Noosphere.ConciergeBound = updatedCS.BoundMode
			})
		}

		w.selectNoosphereHomeSession(created.AgentID, created.ID)
		w.store.PushToast("已开启新的"+projectName+"对话（旧对话已保留在上方）", state.ToastSuccess, 2800*time.Millisecond)
		w.Invalidate()
	}()
}

// hydrateNoospherePriorHistoryAsync warms up to 2 recent prior sessions in the same Noosphere
// realm into state.NoosphereState.ArchivedHistory so entering or switching realms keeps
// prior turns visible in-page above the current session.
func (w *Workbench) hydrateNoospherePriorHistoryAsync(realmID, activeKey string) {
	if w == nil || w.store == nil {
		return
	}
	realmID = strings.TrimSpace(realmID)
	activeKey = strings.TrimSpace(activeKey)

	var (
		candidates []api.Session
		agentsByID = make(map[string]api.Agent)
		existing   = make(map[string]bool)
		realmWS    string
		realmSlug  string
		inMemMsgs  = make(map[string][]api.Message)
	)
	w.store.Read(func(st *state.State) {
		if !st.Noosphere.ChatHomeActive {
			return
		}
		for _, ag := range st.Agents {
			agentsByID[ag.ID] = ag
		}
		for _, seg := range st.Noosphere.ArchivedHistory[realmID] {
			existing[seg.SessionKey] = true
		}
		for _, r := range st.Noosphere.Glance.Realms {
			if realmID != "" && (r.ID == realmID || strings.EqualFold(r.Slug, realmID)) {
				realmWS = api.NormalizeWorkspacePath(r.ManagedWorkspace)
				realmSlug = strings.ToLower(strings.TrimSpace(r.Slug))
				break
			}
		}
		for k, s := range st.Sessions {
			if k == activeKey || s.Archived || s.Ephemeral || existing[k] {
				continue
			}
			if !api.IsManagedNoosphereWorkspace(s.Workspace) {
				continue
			}
			if realmID != "" {
				wsNorm := strings.ToLower(api.NormalizeWorkspacePath(s.Workspace))
				matched := false
				if realmWS != "" && (wsNorm == strings.ToLower(realmWS) || strings.HasPrefix(wsNorm, strings.ToLower(realmWS)+"/")) {
					matched = true
				}
				if !matched && realmSlug != "" && strings.Contains(wsNorm, "/noosphere-realms/"+realmSlug) {
					matched = true
				}
				if !matched {
					continue
				}
			}
			candidates = append(candidates, s)
			if ms := st.Messages[k]; len(ms) > 0 {
				inMemMsgs[k] = append([]api.Message(nil), ms...)
			}
		}
	})
	if len(candidates) == 0 {
		return
	}
	sort.Slice(candidates, func(i, j int) bool {
		ti := firstNonEmptyShellStr(candidates[i].UpdatedAt, candidates[i].CreatedAt)
		tj := firstNonEmptyShellStr(candidates[j].UpdatedAt, candidates[j].CreatedAt)
		return ti > tj
	})
	if len(candidates) > 2 {
		candidates = candidates[:2]
	}
	// Insert chronological oldest -> newest so prior turns read naturally top-to-bottom.
	for i := len(candidates) - 1; i >= 0; i-- {
		s := candidates[i]
		k := s.Key()
		if ms := inMemMsgs[k]; len(ms) > 0 {
			ag := agentsByID[s.AgentID]
			w.store.ArchiveNoosphereSessionHistory(realmID, state.NoospherePriorSegment{
				RealmID:    realmID,
				SessionKey: k,
				SessionID:  s.ID,
				AgentID:    s.AgentID,
				AgentKind:  ag.Kind,
				AgentName:  ag.Name,
				Title:      s.Title,
				UpdatedAt:  firstNonEmptyShellStr(s.UpdatedAt, s.CreatedAt),
				Messages:   ms,
			})
		} else if w.client != nil {
			go func(sess api.Session, ag api.Agent, rID string) {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				fetched, _, err := w.client.ListMessages(ctx, sess.ID, sess.AgentID, "", 20)
				if err != nil || len(fetched) == 0 {
					return
				}
				w.store.ArchiveNoosphereSessionHistory(rID, state.NoospherePriorSegment{
					RealmID:    rID,
					SessionKey: sess.Key(),
					SessionID:  sess.ID,
					AgentID:    sess.AgentID,
					AgentKind:  ag.Kind,
					AgentName:  ag.Name,
					Title:      sess.Title,
					UpdatedAt:  firstNonEmptyShellStr(sess.UpdatedAt, sess.CreatedAt),
					Messages:   fetched,
				})
			}(s, agentsByID[s.AgentID], realmID)
		}
	}
}

func firstNonEmptyShellStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// selectNoosphereHomeSession activates a Noosphere realm chat session while preserving ChatHomeActive=true.
func (w *Workbench) selectNoosphereHomeSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}
	w.beginNavBatch()
	defer w.endNavBatch()
	key := api.ScopeKey(agentID, sessionID)
	var preserveHome bool
	w.store.Update(func(st *state.State) {
		preserveHome = st.Noosphere.ChatHomeActive
		if _, exists := st.Sessions[key]; !exists {
			title := sessionID
			if st.Noosphere.Concierge != nil {
				if st.Noosphere.ActiveRealmID != "" && st.Noosphere.Concierge.RealmSessionTitles != nil {
					if t := strings.TrimSpace(st.Noosphere.Concierge.RealmSessionTitles[st.Noosphere.ActiveRealmID]); t != "" {
						title = t
					}
				}
				if title == sessionID && strings.TrimSpace(st.Noosphere.Concierge.StewardSessionTitle) != "" {
					title = strings.TrimSpace(st.Noosphere.Concierge.StewardSessionTitle)
				}
			}
			st.Sessions[key] = api.Session{
				ID:      sessionID,
				AgentID: agentID,
				Title:   title,
				Status:  "idle",
			}
		}
	})
	w.SelectSession(agentID, sessionID)
	if preserveHome {
		var realmID string
		w.store.Update(func(st *state.State) {
			st.Noosphere.ChatHomeActive = true
			realmID = st.Noosphere.ActiveRealmID
		})
		w.hydrateNoospherePriorHistoryAsync(realmID, key)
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
	var realms []api.NoosphereRealm
	var concierge *api.ConciergeLiveState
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
		if realmID == "" && st.Noosphere.Concierge != nil {
			realmID = api.ConciergeActiveRealmID(st.Noosphere.Concierge)
		}
		if realmID == "" {
			realmID = st.Noosphere.Glance.ActiveRealmID
		}
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
		if len(realms) == 0 && st.Noosphere.Overview != nil {
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
		}
		if st.Noosphere.Concierge != nil {
			cp := *st.Noosphere.Concierge
			concierge = &cp
		}
	})
	w.syncNavHistory()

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
		go func(rID string, sessList []api.Session, cachedRealms []api.NoosphereRealm, cachedCS *api.ConciergeLiveState) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			found, csPtr, ovRealms, err := w.client.LookupNoosphereChatSessionWithState(ctx, sessList, rID)
			if csPtr != nil {
				w.store.Update(func(st *state.State) {
					cp := *csPtr
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = csPtr.BoundMode
				})
			}
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				w.SelectSession(found.AgentID, found.ID)
				return
			}
			effRealms := ovRealms
			if len(effRealms) == 0 {
				effRealms = cachedRealms
			}
			effCS := csPtr
			if effCS == nil {
				effCS = cachedCS
			}
			if local := api.ResolveNoosphereChatSession(sessList, effRealms, effCS, rID); local != nil {
				w.SelectSession(local.AgentID, local.ID)
			}
		}(realmID, sessions, realms, concierge)
		return
	}

	if local := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID); local != nil {
		w.SelectSession(local.AgentID, local.ID)
	}
}

// OpenAddProjectModal opens the native Braun "新增项目" / "新建办公空间" dialog.
func (w *Workbench) OpenAddProjectModal() {
	if w.sidebar != nil {
		w.sidebar.OpenAddProjectModal()
	}
	w.Invalidate()
}

// CreateNewSession opens the native Braun "新建会话" dialog targeted at the given project
// (or the active project when projectID is empty), letting the user choose Agent, title,
// workspace, and optional Git Worktree without leaking another session's provider/model.
func (w *Workbench) CreateNewSession(projectID string) {
	if w.sidebar != nil {
		w.sidebar.OpenNewSessionDialog(projectID)
	}
	w.Invalidate()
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
		case state.RoutePluginPage:
			if w.webHost != nil && w.webHost.Supported() {
				_ = w.webHost.Reload()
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
	AvatarOpen       bool
	AvatarRealmID    string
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
	w.mu.Lock()
	snap.AvatarOpen = w.avatarOpen
	snap.AvatarRealmID = w.avatarRealmID
	w.mu.Unlock()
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

type routeLifecycleKey struct {
	route      state.Route
	subTab     string
	avatarOpen bool
	pluginPage state.ActivePluginPage
	activeSess string
	chatHome   bool
	realmID    string
}

type routeViewKey struct {
	route      state.Route
	subTab     string
	pluginPage state.ActivePluginPage
}

type sidecarSplitKey struct {
	winW             float32
	sidebarCollapsed bool
	isChat           bool
}

// View mounts the retained Astrorder MyGo M2 workbench tree once into the active window.
// All top-level chrome (Titlebar, NavRail, Sidebar, ChatView, Sidecar, and route pages)
// stay stably mounted and react cleanly to domain-scoped signals without rebuilding the shell.
func (w *Workbench) View() {
	c := ui.Current()
	if w == nil || c == nil {
		return
	}
	frameStart := time.Now()
	defer func() {
		if w.perf != nil {
			w.perf.RecordFrame(time.Since(frameStart))
		}
	}()

	// Bind store and shell-local reactive contexts + window theme once on mount.
	w.store.BindUIContext(c)
	w.localRev().BindUIContext(c)
	w.shortcutLocalRev().BindUIContext(c)
	w.islandRev().BindUIContext(c)
	if w.hud != nil {
		w.hud.localRev().BindUIContext(c)
	}
	if w.capsule != nil {
		w.capsule.localRev().BindUIContext(c)
	}
	theme.BindWindowTheme(c, w.store.DarkSig())

	// 1. Route / WebView / Sidecar lifecycle & browser navigation history Watch.
	ui.Watch(func() routeLifecycleKey {
		_ = w.store.RouteSig().Get()
		_ = w.store.ActiveSessionSig().Get()
		_ = w.store.NoosphereSig().Get()
		w.localRev().Track()

		var k routeLifecycleKey
		w.store.Read(func(st *state.State) {
			k.route = st.ActiveRoute
			if k.route == "" {
				k.route = state.RouteChat
			}
			k.subTab = strings.TrimSpace(st.ActiveSubTab)
			k.pluginPage = st.ActivePluginPage
			k.activeSess = st.ActiveSessionKey
			k.chatHome = st.Noosphere.ChatHomeActive
			k.realmID = strings.TrimSpace(st.Noosphere.ActiveRealmID)
		})
		k.avatarOpen = w.NoosphereAvatarOpen()
		return k
	}, func(cur, _ routeLifecycleKey) {
		snap := w.snapshot()

		// Normalize any direct store.Navigate calls targeting WebView-routed plugins
		// (e.g. Studio/IM Bridge/Colab/Web Sentinel) into RoutePluginPage cleanly.
		if spec, ok := plugins_host.LookupWebViewPluginByRoute(snap.ActiveRoute, snap.ActiveSubTab); ok {
			w.store.OpenPluginPage(spec.PluginID, spec.PageID, spec.Title, spec.TargetURL)
			snap = w.snapshot()
		}

		// Release WebView2 / WASM iframe immediately whenever any store mutation leaves
		// RoutePluginPage or leaves the Chat layout (where Sidecar Preview/DBX may be mounted).
		isChat := w.isChatLayout(snap)
		w.mu.Lock()
		prevRendered := w.lastRenderedRt
		prevChat := w.lastRenderedChat
		prevAvatar := w.lastRenderedAvatar
		w.lastRenderedRt = snap.ActiveRoute
		w.lastRenderedChat = isChat
		w.lastRenderedAvatar = snap.AvatarOpen
		w.mu.Unlock()

		if prevRendered == state.RoutePluginPage && snap.ActiveRoute != state.RoutePluginPage && !snap.AvatarOpen {
			w.releasePluginWebView()
		}
		if prevRendered == state.RouteSettings && snap.ActiveRoute != state.RouteSettings && !snap.AvatarOpen && w.settingsPage != nil {
			w.settingsPage.ReleaseRedactionWebView()
		}
		if prevAvatar && !snap.AvatarOpen && snap.ActiveRoute != state.RoutePluginPage && w.webHost != nil {
			w.webHost.Release()
		}
		if prevChat && !isChat && w.sidecar != nil {
			if snap.ActiveRoute == state.RoutePluginPage || snap.AvatarOpen {
				w.sidecar.ClearPreviewActive()
			} else {
				w.sidecar.ReleasePreview()
			}
		}

		// Keep browser-style navigation history synced with any direct route/session state changes.
		w.syncNavHistory()
	})

	// 2. Native OS Office IPreviewHandler & embedded WebHost occlusion sync Watch.
	if w.officePreview != nil {
		ui.Watch(func() bool {
			_ = w.store.RouteSig().Get()
			_ = w.store.SidecarSig().Get()
			_ = w.store.OverlaySig().Get()
			w.localRev().Track()
			w.islandRev().Track()
			if w.hud != nil {
				w.hud.localRev().Track()
			}
			snap := w.snapshot()
			isChat := w.isChatLayout(snap)
			return !isChat || !snap.SidecarOpen || snap.LightboxOpen || snap.QuickHUDOpen || snap.AvatarOpen ||
				(w.sidebar != nil && w.sidebar.HasOpenModal()) ||
				(w.shareModal != nil && w.shareModal.IsOpen()) ||
				(w.chatView != nil && w.chatView.HasActiveSQLModal()) ||
				w.islandExpanded()
		}, func(occluded, _ bool) {
			w.officePreview.SetOverlayOccluded(occluded)
		})
	}
	if w.webHost != nil {
		ui.Watch(func() bool {
			_ = w.store.OverlaySig().Get()
			w.localRev().Track()
			w.islandRev().Track()
			if w.hud != nil {
				w.hud.localRev().Track()
			}
			snap := w.snapshot()
			return snap.LightboxOpen || snap.QuickHUDOpen ||
				(w.sidebar != nil && w.sidebar.HasOpenModal()) ||
				(w.shareModal != nil && w.shareModal.IsOpen()) ||
				(w.chatView != nil && w.chatView.HasActiveSQLModal()) ||
				w.islandExpanded()
		}, func(occluded, _ bool) {
			w.webHost.SetOverlayOccluded(occluded)
		})
	}

	// 3. Global window keyboard & mouse navigation shortcuts (declarative 1.0 bindings).
	w.registerShortcuts()

	// 4. Retained main horizontal Braun ET66 M2 workbench shell:
	//    optional 34px custom Braun desktop titlebar + NavRail + Active Route Workspace.
	//    When Noosphere Avatar is open (Task #15), it fills 100% of the window below the 34px
	//    titlebar with ZERO NavRail, ZERO Sidebar, and ZERO PluginHost toolbar chrome!
	hasTitleBarMemo := ui.NewMemo(func() bool {
		w.localRev().Track()
		return w.mainWindow() != nil && runtime.GOOS != "js"
	})
	avatarOpenMemo := ui.NewMemo(func() bool {
		w.localRev().Track()
		return w.NoosphereAvatarOpen()
	})
	notAvatarOpenMemo := ui.NewMemo(func() bool {
		return !avatarOpenMemo.Get()
	})
	perfHUDVisibleMemo := ui.NewMemo(func() bool {
		_ = w.store.OverlaySig().Get()
		var vis bool
		w.store.Read(func(st *state.State) { vis = st.PerfHUDVisible })
		return vis
	})
	chatOverlaysMemo := ui.NewMemo(func() bool {
		_ = w.store.RouteSig().Get()
		if avatarOpenMemo.Get() {
			return false
		}
		return w.isChatLayout(w.snapshot())
	})

	ui.Column().Key("workbench-window-frame").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).
		Children(func() {
			ui.Show(hasTitleBarMemo, func() {
				w.renderMainTitleBar()
			})

			ui.Show(avatarOpenMemo, func() {
				w.renderFullscreenAvatar(hasTitleBarMemo.Peek())
			}, func() {
				ui.Row().
					Key("workbench-root").
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Background(theme.ColorCanvasBg)).
					Children(func() {
						// 1. Far-left 56px Braun NavRail (stably mounted across all routes)
						w.navRail.View()

						// 2. Active Route Workspace (remounts only when route key changes)
						w.renderActiveRouteHost()
					})
			})
		})

	// Floating Overlay Stack (strict z-order, each independently reactive, zero layout shift):
	// 0. Top-center Floating Attention Island (suppressed during fullscreen Avatar immersion)
	ui.Show(notAvatarOpenMemo, func() {
		w.renderAttentionIsland()
	})
	// 1. Braun LCD Performance HUD badge
	ui.Show(perfHUDVisibleMemo, func() {
		w.renderPerfHUD()
	})
	// 2. In-window Floating Recording Capsule fallback (WASM / headless)
	if w.capsule != nil {
		w.capsule.ViewOverlay()
	}
	// 3. Chat Popovers (when on chat/noosphere-chat; main-window toasts route via Attention Island)
	ui.Show(chatOverlaysMemo, func() {
		w.chatView.RenderOverlays()
	})
	// 4. Quick Command HUD Spotlight Overlay (Alt+Space)
	if w.hud != nil {
		w.hud.ViewOverlay()
	}
	// 4.5. Sidebar Braun Modals (Add Project, New Session + Worktree, Rename, Appearance)
	if w.sidebar != nil {
		w.sidebar.RenderModals()
	}
	// 5. Global Share Inbox Routing Modal (Windows ShareTarget / WeChat / iOS forwards)
	if w.shareModal != nil {
		w.shareModal.View(theme.Adaptive(), false)
	}
	// 6. Full-viewport Lightbox modal (topmost)
	w.lightbox.View()
}

func (w *Workbench) renderMainTitleBar() {
	win := w.mainWindow()
	if win == nil {
		return
	}
	renderBraunTitleBar(w.store.DarkSig(), titleBarActions{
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
}

func (w *Workbench) renderFullscreenAvatar(underTitlebar bool) {
	c := ui.Current()
	cosmicBg := style.RGB(2, 8, 20)

	// Esc collapses fullscreen Avatar while mounted (yields to Lightbox/ShareModal if open).
	ui.Shortcut(0, ui.KeyEscape, func() {
		if c != nil && c.ShortcutRepeated() {
			return
		}
		snap := w.snapshot()
		if snap.LightboxOpen || (w.shareModal != nil && w.shareModal.IsOpen()) {
			return
		}
		w.CloseNoosphereAvatar()
	})

	hostAttrs := []style.Attr{style.Background(cosmicBg)}
	if underTitlebar {
		hostAttrs = append(hostAttrs, style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	} else {
		hostAttrs = append(hostAttrs, style.Width(style.Fill), style.Height(style.Fill))
	}

	ui.Column().Key("noosphere-avatar-fullscreen").
		Style(hostAttrs...).
		Role(ui.RoleRegion).
		Label("识海化身全屏视图").
		Children(func() {
			ui.Dynamic(func() {
				w.localRev().Track()
				dark := w.store.DarkSig().Get()
				_ = w.store.NoosphereSig().Get()
				snap := w.snapshot()
				avatarURL := w.resolveNoosphereAvatarURL(snap.AvatarRealmID, dark)

				if w.webHost != nil && w.webHost.Supported() {
					ui.Box().Key("noosphere-avatar-webview-host").
						Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Background(cosmicBg)).
						Children(func() {
							w.webHost.Render(avatarURL, "#020814")
						})
					return
				}

				// Headless / no-webview fallback preview: full-bleed cosmic holographic canvas
				// with self-collapse button invoking WebHost.TriggerCloseRequest() so the exact
				// JS->Go collapse pipeline is exercised cleanly in headless tests & previews.
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(16, 20), style.Align(style.Center)).
					Children(func() {
						ui.ButtonBase().Key("avatar-self-collapse-btn").
							Style(
								style.Height(34),
								style.Padding(0, 14),
								style.Gap(6),
								style.Radius(99),
								style.Background(style.RGBA(255, 255, 255, 0.08)),
								style.Hover(style.Background(style.RGBA(255, 255, 255, 0.16))),
								style.BorderWidth(1),
								style.BorderColor(style.RGBA(255, 255, 255, 0.16)),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							).
							Label("收起化身").
							Tooltip("收起全屏识海化身并返回识海会话 (Esc)").
							OnClick(func() {
								if w.webHost != nil {
									w.webHost.TriggerCloseRequest()
								} else {
									w.CloseNoosphereAvatar()
								}
							}).
							Children(func() {
								if ic := theme.Icon("x"); ic != nil {
									ui.Icon(ic).Style(style.FontSize(14), style.TextColor(style.RGB(236, 244, 255)))
								}
								ui.Text("收起化身").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(style.RGB(236, 244, 255)), style.SingleLine(true))
							})

						ui.Spacer()

						ui.ButtonBase().Key("avatar-open-noosphere-btn").
							Style(
								style.Height(34),
								style.Padding(0, 14),
								style.Gap(6),
								style.Radius(99),
								style.Background(style.RGBA(124, 92, 255, 0.18)),
								style.Hover(style.Background(style.RGBA(124, 92, 255, 0.28))),
								style.BorderWidth(1),
								style.BorderColor(style.RGBA(124, 92, 255, 0.45)),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							).
							Label("打开完整识海").
							OnClick(func() {
								w.handleAvatarOpenNoosphere("/mobile/noosphere")
							}).
							Children(func() {
								ui.Text("完整识海").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(style.RGB(220, 214, 255)), style.SingleLine(true))
							})
					})

				ui.Column().
					Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(16)).
					Children(func() {
						// Luminous holographic concentric orb
						ui.Box().
							Style(style.Width(176), style.Height(176), style.Radius(88), style.Background(style.RGBA(88, 128, 255, 0.12)), style.BorderWidth(1.5), style.BorderColor(style.RGBA(124, 168, 255, 0.42)), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() {
								ui.Box().
									Style(style.Width(116), style.Height(116), style.Radius(58), style.Background(style.RGBA(124, 92, 255, 0.24)), style.BorderWidth(1.5), style.BorderColor(style.RGBA(164, 142, 255, 0.65)), style.Align(style.Center), style.Justify(style.Center)).
									Children(func() {
										ui.Box().
											Style(style.Width(52), style.Height(52), style.Radius(26), style.Background(style.RGBA(110, 231, 255, 0.78)))
									})
							})
						ui.Text("识海化身 · 全屏语音沉浸模式").
							Style(style.FontSize(18), style.FontWeight(700), style.TextColor(style.RGB(240, 246, 255)), style.SingleLine(true))
						ui.Text("无侧栏 · 无导航轨 · 支持化身自主收起或按 Esc 退回识海会话").
							Style(style.FontSize(12.5), style.TextColor(style.RGBA(205, 220, 248, 0.75)), style.SingleLine(true))
						ui.Box().
							Style(style.Padding(5, 12), style.Radius(99), style.Background(style.RGBA(255, 255, 255, 0.06)), style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.12))).
							Children(func() {
								ui.Text(bridge.RedactURLForDisplay(avatarURL)).
									Style(style.Font("monospace"), style.FontSize(11), style.TextColor(style.RGBA(168, 206, 255, 0.85)), style.SingleLine(true))
							})
					})
			})
		})
}

func (w *Workbench) currentRouteViewKey() routeViewKey {
	_ = w.store.RouteSig().Get()
	var (
		rt  state.Route
		sub string
		pg  state.ActivePluginPage
	)
	w.store.Read(func(st *state.State) {
		rt = st.ActiveRoute
		sub = strings.TrimSpace(st.ActiveSubTab)
		pg = st.ActivePluginPage
	})
	if rt == "" {
		rt = state.RouteChat
	}
	if rt == state.RouteNoosphere && sub == state.NoosphereTabChat {
		return routeViewKey{route: state.RouteChat}
	}
	switch rt {
	case state.RouteChat:
		return routeViewKey{route: state.RouteChat}
	case state.RouteCollab:
		if sub == "" {
			sub = state.CollabTabBots
		}
		return routeViewKey{route: state.RouteCollab, subTab: sub}
	case state.RouteOps:
		if sub == "" {
			sub = state.OpsTabMonitor
		}
		return routeViewKey{route: state.RouteOps, subTab: sub}
	case state.RoutePluginPage:
		return routeViewKey{route: state.RoutePluginPage, pluginPage: pg}
	default:
		return routeViewKey{route: rt}
	}
}

func (w *Workbench) renderActiveRouteHost() {
	ui.DynamicOn(w.currentRouteViewKey, func(k routeViewKey) {
		switch k.route {
		case state.RouteNoosphere:
			ui.Box().Key("route-noosphere-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.noospherePage.View()
				})

		case state.RouteInbox:
			ui.Box().Key("route-inbox-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.inboxPage.View()
				})

		case state.RouteMeetings:
			ui.Box().Key("route-meetings-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.meetingsPage.View()
				})

		case state.RouteCollab:
			sub := k.subTab
			if sub == "" {
				sub = state.CollabTabBots
			}
			ui.Box().Key("route-collab-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.collabPage.ViewSingleTab(sub)
				})

		case state.RouteOps:
			sub := k.subTab
			if sub == "" {
				sub = state.OpsTabMonitor
			}
			if sub == state.OpsTabMonitor {
				// Match real Astrorder builtinWorkspacePages.ts (矩阵 hasSecondaryPanel: true).
				w.sidebar.View()
			}
			ui.Box().Key("route-ops-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.opsPage.ViewSingleTab(sub)
				})

		case state.RoutePlugins:
			ui.Box().Key("route-plugins-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.settingsPage.ViewPluginsOnly()
				})

		case state.RouteSettings:
			ui.Box().Key("route-settings-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.settingsPage.View()
				})

		case state.RoutePluginPage:
			spec := viewerSpecFromActivePluginPage(k.pluginPage)
			ui.Box().Key("route-plugin-page-host").
				Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).
				Children(func() {
					w.pluginHost.View(spec, func() {
						w.NavigateBackFromPluginPage()
					})
				})

		default:
			w.renderChatWorkspace()
		}
	})
}

func (w *Workbench) renderChatWorkspace() {
	c := ui.Current()
	sizeReader := c.Size()

	// Collapsible 272px Session & Project Sidebar (stably mounted)
	w.sidebar.View()

	showGlanceBarMemo := ui.NewMemo(func() bool {
		_ = w.store.RouteSig().Get()
		_ = w.store.NoosphereSig().Get()
		snap := w.snapshot()
		return (snap.ActiveRoute == state.RouteNoosphere && snap.ActiveSubTab == state.NoosphereTabChat) || snap.NoosphereMode
	})

	// Central Column: optional Noosphere GlanceBar + centered 1280px reading-column Chat View
	ui.Column().
		Key("workbench-center").
		Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.Background(theme.ColorCanvasBg)).
		Children(func() {
			ui.Show(showGlanceBarMemo, func() {
				w.glanceBar.View()
			})
			ui.Box().
				Key("workbench-chat-host").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0)).
				Children(func() {
					w.chatView.Render()
				})
		})

	// Compute live window-aware split ceiling reactively whenever window width or sidebar collapse changes
	// so Sidecar can expand flexibly up to ~80% of the workspace on wide monitors while preserving a clean usable Chat column.
	ui.Watch(func() sidecarSplitKey {
		winW := sizeReader.Get().Width
		_ = w.store.SidebarSig().Get()
		var sidebarCollapsed bool
		w.store.Read(func(st *state.State) {
			sidebarCollapsed = st.Sidebar.Collapsed
		})
		return sidecarSplitKey{
			winW:             winW,
			sidebarCollapsed: sidebarCollapsed,
			isChat:           true,
		}
	}, func(k, _ sidecarSplitKey) {
		leftChrome := theme.NavRailWidth
		if !k.sidebarCollapsed {
			leftChrome += theme.SidebarWidth
		}
		availSplitW := k.winW - leftChrome
		if availSplitW > 0 {
			minChatW := theme.ChatMinSplitWidth
			if availSplitW < theme.SidecarMinWidth+minChatW {
				minChatW = max(float32(280), availSplitW-theme.SidecarMinWidth)
			}
			maxSidecarW := availSplitW - minChatW
			if maxSidecarW < theme.SidecarMinWidth {
				maxSidecarW = theme.SidecarMinWidth
			}
			if maxSidecarW > theme.SidecarMaxWidth {
				maxSidecarW = theme.SidecarMaxWidth
			}
			w.sidecar.SetViewportSplitBounds(availSplitW, maxSidecarW)
		} else {
			w.sidecar.SetViewportSplitBounds(0, 0)
		}
	})

	// Resizable Right Sidecar body (Tabbed Welcome Launcher + Files / Changes / Blackboard / Preview / Terminal / 5 Dev Plugins)
	w.sidecar.View()
}

func viewerSpecFromActivePluginPage(pg state.ActivePluginPage) plugins_host.ViewerSpec {
	pid := strings.TrimSpace(pg.PluginID)
	if spec, ok := plugins_host.LookupWebViewPluginPage(pid); ok {
		if t := strings.TrimSpace(pg.Title); t != "" {
			spec.Title = t
		}
		if u := strings.TrimSpace(pg.URL); u != "" {
			spec.TargetURL = u
		}
		return spec
	}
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

func (w *Workbench) canNavigateShortcutRoute(route state.Route) bool {
	if w == nil || w.store == nil {
		return true
	}
	if route == state.RouteOps && w.AppProfile() == "office" {
		return false
	}
	pluginID := ""
	switch route {
	case state.RouteNoosphere:
		pluginID = "workspace-noosphere"
	case state.RouteMeetings:
		pluginID = "workspace-meetings"
	case state.RouteOps:
		pluginID = "workspace-monitor"
	}
	if pluginID == "" {
		return true
	}
	allowed := true
	w.store.Read(func(st *state.State) {
		if enabled, explicit := st.EnabledPlugins[pluginID]; explicit && !enabled {
			allowed = false
		}
	})
	return allowed
}

func (w *Workbench) registerShortcuts() {
	c := ui.Current()
	if c == nil {
		return
	}
	modalBlocked := func(snap shellSnapshot) bool {
		return snap.LightboxOpen || (w.shareModal != nil && w.shareModal.IsOpen())
	}
	runGlobal := func(fn func(snap shellSnapshot)) func() {
		return func() {
			if c.ShortcutRepeated() {
				return
			}
			snap := w.snapshot()
			if modalBlocked(snap) || snap.AvatarOpen || snap.QuickHUDOpen {
				return
			}
			fn(snap)
		}
	}

	// Mouse Back / Forward side buttons (ui.KeyBack / ui.KeyForward) and browser
	// keyboard equivalents (Alt+Left / Alt+Right on Windows/Linux, Cmd+[ / Cmd+] on macOS).
	registerNavShortcuts(
		func() {
			snap := w.snapshot()
			if modalBlocked(snap) {
				return
			}
			if snap.AvatarOpen {
				w.CloseNoosphereAvatar()
				return
			}
			if snap.QuickHUDOpen {
				return
			}
			w.GoBack()
		},
		func() {
			snap := w.snapshot()
			if modalBlocked(snap) || snap.AvatarOpen || snap.QuickHUDOpen {
				return
			}
			w.GoForward()
		},
	)

	// Cmd/Ctrl+1..7: instant top-level route switching (respects explicit plugin & office gates).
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
		rk := rk
		ui.Shortcut(ui.Cmd, rk.key, runGlobal(func(_ shellSnapshot) {
			if !w.canNavigateShortcutRoute(rk.route) {
				return
			}
			w.Navigate(rk.route, rk.subTab)
		}))
	}

	// CmdOrCtrl+Shift+F: expand sidebar (if collapsed) and focus sidebar session filter.
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyF, runGlobal(func(snap shellSnapshot) {
		if !w.isChatLayout(snap) {
			w.Navigate(state.RouteChat, "")
		}
		if w.sidebar != nil {
			w.sidebar.FocusSearch()
		}
	}))

	// Secondary Perf HUD fallback shortcut (CmdOrCtrl+Shift+P).
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, runGlobal(func(_ shellSnapshot) {
		w.TogglePerfHUD()
	}))

	// CmdOrCtrl+V: route media paste to chatView when on chat layout.
	ui.Shortcut(ui.Cmd, ui.KeyV, runGlobal(func(snap shellSnapshot) {
		if w.isChatLayout(snap) {
			w.chatView.HandleKey(ui.Cmd, ui.KeyV)
		}
	}))

	// Live customizable shortcuts (synchronized from Settings -> 快捷键 & ShellPrefs).
	// Rebinds automatically whenever ApplyShortcutBindings or OS global hotkey registration changes.
	ui.Dynamic(func() {
		w.shortcutLocalRev().Track()

		bindCustom := func(actionID string, handler func()) {
			mods, key, ok := ParseShortcutAccelerator(w.ShortcutBinding(actionID))
			if !ok {
				return
			}
			ui.Shortcut(mods, key, handler)
		}

		// Quick Command HUD (default Alt+Space): only register window-level binding when
		// OS-level GlobalShortcut is NOT active so a single press never double-toggles.
		if w.tray == nil || !w.tray.IsActionGloballyRegistered("quickHud") {
			bindCustom("quickHud", func() {
				if c.ShortcutRepeated() {
					return
				}
				snap := w.snapshot()
				if modalBlocked(snap) || snap.AvatarOpen {
					return
				}
				w.ToggleQuickHUD()
			})
		}

		// MT-04: Quick Record toggle + Floating Recording Capsule (default Ctrl+Alt+R).
		// Strictly skip window-level binding whenever OS GlobalShortcut is active so pressing
		// Ctrl+Alt+R with the window focused NEVER triggers duplicate recordings!
		if w.tray == nil || !w.tray.IsActionGloballyRegistered("startMeetingRecording") {
			bindCustom("startMeetingRecording", runGlobal(func(_ shellSnapshot) {
				w.TriggerQuickRecordWithCapsule()
			}))
		}

		// Command Palette / Global Search (default Ctrl+K — SHELL-P1-02): toggles Quick Command HUD.
		bindCustom("search", func() {
			if c.ShortcutRepeated() {
				return
			}
			snap := w.snapshot()
			if modalBlocked(snap) || snap.AvatarOpen {
				return
			}
			w.ToggleQuickHUD()
		})

		// New Session dialog (default Ctrl+N).
		bindCustom("newSession", runGlobal(func(_ shellSnapshot) {
			w.Navigate(state.RouteChat, "")
			w.CreateNewSession("")
		}))

		// Refresh current window & active workspace (default Ctrl+R).
		bindCustom("refresh", runGlobal(func(_ shellSnapshot) {
			w.RefreshWindow()
		}))

		// Open Settings Workbench (default Ctrl+,).
		bindCustom("settings", runGlobal(func(_ shellSnapshot) {
			w.OpenSettings(state.SettingsTabGeneral)
		}))

		// Toggle collapsible sidebar and persist collapse preference (default Ctrl+B — SHELL-P1-05).
		bindCustom("sidebar", runGlobal(func(_ shellSnapshot) {
			w.store.Update(func(st *state.State) {
				st.Sidebar.Collapsed = !st.Sidebar.Collapsed
			})
			_ = w.store.SaveUIPrefs()
		}))

		// Toggle right Sidecar panel (default Ctrl+\).
		bindCustom("sidecar", runGlobal(func(_ shellSnapshot) {
			w.store.ToggleSidecar()
		}))

		// Toggle Light / Dark theme (default Ctrl+Shift+D).
		bindCustom("toggleTheme", runGlobal(func(_ shellSnapshot) {
			w.ToggleTheme()
		}))

		// Toggle Braun Perf HUD (default F12).
		bindCustom("togglePerfHud", runGlobal(func(_ shellSnapshot) {
			w.TogglePerfHUD()
		}))

		// Auxiliary workspace shortcuts from Settings -> 快捷键.
		bindCustom("chat", runGlobal(func(_ shellSnapshot) {
			w.Navigate(state.RouteChat, "")
		}))
		bindCustom("monitor", runGlobal(func(_ shellSnapshot) {
			if !w.canNavigateShortcutRoute(state.RouteOps) {
				return
			}
			w.Navigate(state.RouteOps, state.OpsTabMonitor)
		}))
		bindCustom("fileTree", runGlobal(func(snap shellSnapshot) {
			if !w.isChatLayout(snap) {
				w.Navigate(state.RouteChat, "")
			}
			if w.sidecar != nil {
				w.sidecar.OpenTab(state.SidecarFiles)
			}
		}))
		bindCustom("terminal", runGlobal(func(snap shellSnapshot) {
			if w.AppProfile() == "office" {
				return
			}
			if !w.isChatLayout(snap) {
				w.Navigate(state.RouteChat, "")
			}
			if w.sidecar != nil {
				w.sidecar.OpenTab(state.SidecarTerminal)
			}
		}))
		bindCustom("blackboard", runGlobal(func(snap shellSnapshot) {
			if !w.isChatLayout(snap) {
				w.Navigate(state.RouteChat, "")
			}
			if w.sidecar != nil {
				w.sidecar.OpenTab(state.SidecarBlackboard)
			}
		}))
	})

	// Chat slash/mention picker navigation keys: mounted ONLY while PickerOpen is true.
	pickerActiveMemo := ui.NewMemo(func() bool {
		_ = w.store.RouteSig().Get()
		_ = w.store.ComposerSig().Get()
		_ = w.store.OverlaySig().Get()
		w.localRev().Track()
		if w.hud != nil {
			w.hud.localRev().Track()
		}
		snap := w.snapshot()
		return !modalBlocked(snap) && !snap.AvatarOpen && !snap.QuickHUDOpen && w.isChatLayout(snap) && snap.PickerOpen
	})
	ui.Show(pickerActiveMemo, func() {
		for _, k := range []ui.Key{ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyTab, ui.KeyEscape} {
			key := k
			ui.Shortcut(0, key, func() {
				w.chatView.HandleKey(0, key)
			})
		}
	})
}

func (w *Workbench) renderGlobalToasts() {
	w.renderWindowToasts(state.ToastWindowMain)
}

type windowToastWatchKey struct {
	toastsVer uint64
	tick      uint64
}

func (w *Workbench) renderWindowToasts(windowID string) {
	c := ui.Current()
	if w == nil || c == nil {
		return
	}
	toastTickSig := ui.NewSignal(uint64(0))

	ui.Watch(func() windowToastWatchKey {
		return windowToastWatchKey{
			toastsVer: w.store.ToastsSig().Get(),
			tick:      toastTickSig.Get(),
		}
	}, func(_, _ windowToastWatchKey) {
		now := c.Now()
		if now.IsZero() {
			now = time.Now()
		}
		w.store.PruneExpiredToasts(now)
		var toasts []state.Toast
		w.store.Read(func(st *state.State) {
			toasts = state.FilterToastsForWindow(st.Toasts, windowID)
		})
		if soonest := soonestToastDuration(toasts, now); soonest > 0 {
			cancel := c.After(soonest, func() {
				pruneNow := c.Now()
				if pruneNow.IsZero() {
					pruneNow = time.Now()
				}
				w.store.PruneExpiredToasts(pruneNow)
				toastTickSig.Update(func(n uint64) uint64 { return n + 1 })
			})
			ui.OnCleanup(cancel)
		}
	})

	hasToastsMemo := ui.NewMemo(func() bool {
		_ = w.store.ToastsSig().Get()
		var has bool
		w.store.Read(func(st *state.State) {
			has = len(state.FilterToastsForWindow(st.Toasts, windowID)) > 0
		})
		return has
	})

	ui.Show(hasToastsMemo, func() {
		ui.Overlay(func() {
			ui.Column().Key("global-toasts").
				Style(style.Position(style.Absolute), style.Top(14), style.Right(18), style.Gap(6), style.Align(style.End)).
				PassThrough(true).
				Children(func() {
					ui.Dynamic(func() {
						_ = w.store.ToastsSig().Get()
						var toasts []state.Toast
						w.store.Read(func(st *state.State) {
							toasts = state.FilterToastsForWindow(st.Toasts, windowID)
						})
						for _, t := range toasts {
							dotCol := theme.ColorBlue
							switch t.Kind {
							case state.ToastSuccess:
								dotCol = theme.ColorEmerald
							case state.ToastWarning:
								dotCol = theme.ColorAmber
							case state.ToastError:
								dotCol = theme.ColorRed
							}
							ui.Row().Key("toast-"+t.ID).
								Style(
									style.Padding(8, 12),
									style.Gap(8),
									style.Align(style.Center),
									style.Radius(9),
									style.Background(theme.ColorToastBg),
									style.BorderWidth(1),
									style.BorderColor(theme.ColorBorderStrong),
									style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: -4, Color: style.RGBA(0, 0, 0, 0.28)}),
								).
								Children(func() {
									theme.StatusDot(dotCol, 7)
									ui.Text(t.Message).Style(style.FontSize(12), style.TextColor(theme.ColorToastInk), style.SingleLine(true))
								})
						}
					})
				})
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
		// FastSnapshot never invokes STW runtime.ReadMemStats on the UI thread;
		// heap/WS values are refreshed asynchronously off the UI thread.
		snap = w.perf.FastSnapshot()
		w.mu.Lock()
		w.lastPerfSnap = snap
		w.lastPerfSampleAt = now
		w.mu.Unlock()
	}
	return snap
}

// renderPerfHUD draws a sleek floating Braun ET66 dark LCD Performance HUD badge.
// Memory/runtime telemetry is sampled on a background goroutine (never STW on the UI thread)
// and pushed into perfSnapSig via c.Post so measuring performance never causes frame drops.
func (w *Workbench) renderPerfHUD() {
	c := ui.Current()
	if w == nil || c == nil {
		return
	}
	initialSnap := w.samplePerf(c.Now())
	perfSnapSig := ui.NewSignal(initialSnap).OwnedWrite()

	stopCh := make(chan struct{})
	var alive atomic.Bool
	alive.Store(true)
	var stopOnce sync.Once
	ui.OnCleanup(func() {
		alive.Store(false)
		stopOnce.Do(func() { close(stopCh) })
	})
	if w.perf != nil {
		collector := w.perf
		go func() {
			postSnap := func() {
				if !alive.Load() {
					return
				}
				sampled := collector.Snapshot()
				c.Post(func() {
					if alive.Load() {
						perfSnapSig.Set(sampled)
					}
				})
			}
			postSnap()
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					postSnap()
				}
			}
		}()
	}

	ui.Overlay(func() {
		ui.Dynamic(func() {
			ps := perfSnapSig.Get()
			_ = w.store.RouteSig().Get()
			_ = w.store.SidebarSig().Get()
			_ = w.store.NoosphereSig().Get()
			dark := w.store.DarkSig().Get()

			snap := w.snapshot()

			ledColor := theme.ColorEmerald
			if ps.FrameP95Ms >= 50 {
				ledColor = theme.ColorRed
			} else if ps.FrameP95Ms >= 16.7 {
				ledColor = theme.ColorAmber
			}

			shadow := style.RGBA(0, 0, 0, 0.22)
			if dark {
				shadow = style.RGBA(0, 0, 0, 0.50)
			}

			chatWithSidebar := w.isChatLayout(snap) && !snap.SidebarCollapsed
			if chatWithSidebar {
				// Dock cleanly ABOVE the 38px sidebar connection/mode footer so "● 已连接 | </> 研发" is never obscured.
				hud := ui.Column().Key("braun-perf-hud").
					Style(
						style.Position(style.Absolute),
						style.Left(theme.NavRailWidth+10),
						style.Bottom(44),
						style.Width(theme.SidebarWidth-20),
						style.Padding(7, 9),
						style.Gap(4),
						style.Radius(9),
						style.Background(theme.ColorLCDBg),
						style.BorderWidth(1),
						style.BorderColor(theme.ColorBorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: -4, Color: shadow}),
					).
					Role(ui.RoleStatus).
					Label("性能监控 HUD")

				hud.Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						theme.StatusDot(ledColor, 6)
						ui.Text("PERF").
							Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(theme.ColorOrange), style.SingleLine(true))
						ui.Box().Style(style.Width(1), style.Height(10), style.Background(style.RGBA(255, 255, 255, 0.14)))
						hudMetric("P50", fmt.Sprintf("%.1fms", ps.FrameP50Ms))
						hudMetric("P95", fmt.Sprintf("%.1fms", ps.FrameP95Ms))
						ui.Spacer()
						w.renderPerfCloseBtn()
					})
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						hudMetric("Heap", fmt.Sprintf("%.1fM", ps.GoHeapMB))
						if ps.WorkingSetMB > 0 {
							hudMetric("WS", fmt.Sprintf("%.1fM", ps.WorkingSetMB))
						}
						ui.Spacer()
						hudMetric("G", fmt.Sprintf("%d", ps.Goroutines))
					})
				})
				return
			}

			// Compact single-row Braun LCD strip (bottom-right on non-chat pages; top-left on collapsed Chat)
			hudAttrs := []style.Attr{
				style.Position(style.Absolute),
				style.Height(28),
				style.Padding(0, 8, 0, 10),
				style.Gap(8),
				style.Align(style.Center),
				style.Radius(8),
				style.Background(theme.ColorLCDBg),
				style.BorderWidth(1),
				style.BorderColor(theme.ColorBorderStrong),
				style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: -4, Color: shadow}),
			}
			if w.isChatLayout(snap) {
				topOffset := theme.ChatHeaderHeight + 10
				if snap.NoosphereMode {
					topOffset += noosphereGlanceBarHeight
				}
				hudAttrs = append(hudAttrs, style.Top(topOffset), style.Left(theme.NavRailWidth+16))
			} else {
				hudAttrs = append(hudAttrs, style.Bottom(12), style.Right(16))
			}

			ui.Row().Key("braun-perf-hud").
				Style(hudAttrs...).
				Role(ui.RoleStatus).
				Label("性能监控 HUD").
				Children(func() {
					theme.StatusDot(ledColor, 6.5)
					ui.Text("PERF").
						Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(theme.ColorOrange), style.SingleLine(true))
					ui.Box().Style(style.Width(1), style.Height(12), style.Background(style.RGBA(255, 255, 255, 0.14)))
					hudMetric("P50", fmt.Sprintf("%.1fms", ps.FrameP50Ms))
					hudMetric("P95", fmt.Sprintf("%.1fms", ps.FrameP95Ms))
					hudMetric("Heap", fmt.Sprintf("%.1fMB", ps.GoHeapMB))
					if ps.WorkingSetMB > 0 {
						hudMetric("WS", fmt.Sprintf("%.1fMB", ps.WorkingSetMB))
					}
					hudMetric("G", fmt.Sprintf("%d", ps.Goroutines))
					w.renderPerfCloseBtn()
				})
		})
	})
}

func (w *Workbench) renderPerfCloseBtn() {
	ui.Box().
		Key("perf-hud-close").
		Style(
			style.Width(18),
			style.Height(18),
			style.Radius(5),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Hover(style.Background(style.RGBA(255, 255, 255, 0.12))),
			style.Cursor(style.CursorPointer),
		).
		Role(ui.RoleButton).
		Label("关闭性能面板").
		Tooltip("关闭性能监控 HUD (F12)").
		OnClick(func() {
			w.store.TogglePerfHUD()
		}).
		Children(func() {
			if ic := theme.Icon("x"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(11), style.TextColor(theme.ColorLCDMuted))
			}
		})
}

func hudMetric(label, val string) {
	ui.Row().Style(style.Gap(3), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Text(label).
			Style(style.Font("monospace"), style.FontSize(10), style.TextColor(theme.ColorLCDMuted), style.SingleLine(true))
		ui.Text(val).
			Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(650), style.TextColor(theme.ColorLCDInk), style.SingleLine(true))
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

// parseAppProfileConfig extracts the persisted global work profile ("developer" | "office")
// from GET /api/v1/plugins/settings (configs["app-profile"]["mode"]).
func parseAppProfileConfig(configs map[string]map[string]any) (string, bool) {
	if len(configs) == 0 {
		return "", false
	}
	cfg, exists := configs["app-profile"]
	if !exists || cfg == nil {
		return "", false
	}
	raw, ok := cfg["mode"].(string)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "office":
		return "office", true
	case "developer":
		return "developer", true
	default:
		return "", false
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
