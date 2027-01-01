package mobile

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/lightbox"
	"astrorder.dev/mygo/internal/features/shareinbox"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// MobileApp owns the iOS Native Braun ET66 shell, navigation state, live
// backend lifecycle, smart LAN/WAN route management, and shared feature caches.
type MobileApp struct {
	store      *state.Store
	client     *api.Client
	shareModal *shareinbox.Modal
	lightbox   *lightbox.Overlay
	webHost    *bridge.WebHost

	mu              sync.RWMutex
	win             *mygo.Window
	cfg             ServerConfig
	routeKind       string // "lan" | "wan" | "local"
	routeProbeBusy  bool
	routeProbeMsg   string
	invalidateFn    func()
	fallbackInvalFn func()
	unsubStore      func()
	cancel          context.CancelFunc
	sessionLoadSeq  atomic.Uint64

	// Internal lifecycle & drawer helper state
	unsubTheme             func()
	userThemeSet           bool
	resyncing              bool
	resyncSeq              uint64
	resyncCancel           context.CancelFunc
	lifecycleCtx           context.Context
	wsWakeCh               chan struct{}
	startedAt              time.Time
	inBackground           bool
	suspendedAt            time.Time
	lastResumeAt           time.Time
	drawerExpandedProjects map[string]bool

	// UI-thread navigation & sheet state
	activeTab                  string // TabChat | TabNoosphere | TabInbox | TabMore
	drawerOpen                 bool
	drawerPanelOffset          ui.Point
	edgeDragOffset             ui.Point
	setupOpen                  bool
	moreSubPage                string // "" | "accounts" | "analytics" | "meetings" | "bots" | "server"
	modelSheetOpen             bool
	attachSheetOpen            bool
	globalMenuOpen             bool
	sessionMenuOpen            bool
	activeSessionSheet         string // "" | "apps" | "ai-wizard" | "plugins" | "qr-login" | "kernels" | "connections" | "gateway" | "outline" | "expanded-editor" | "status" | "swarm" | "schedules" | "tasks" | "goal" | "workbench" | "checkpoints" | "blackboard" | "browser" | "rename" | "handoff"
	renameDraft                string
	goalDraft                  string
	goalObjective              string
	goalStatus                 string
	wbTab                      string // "git" | "files"
	bbKeyDraft                 string
	bbValDraft                 string
	qrInputDraft               string
	themeMode                  string // "auto" | "light" | "dark"
	notificationsEnabled       bool
	officeMode                 bool
	oledDark                   bool
	voiceHolding               bool
	voiceStatus                string
	composerInput              string
	lastSyncedStoreInput       string
	composerHandle             ui.Handle
	drawerSearch               string
	setupLANBuf                string
	setupWANBuf                string
	setupTokenBuf              string
	setupInit                  bool
	todoDraft                  string
	inboxFilter                string // "all" | "today" | "personal" | "meetings" | "approvals"
	noosphereRealmID           string
	chatListState              ui.ListState
	chatPullRefresh            ui.RefreshState
	chatPullBusy               atomic.Bool
	drawerListState            ui.ListState
	mdOpts                     markdown.Options
	mdDark                     bool
	mdInit                     bool
	expandedTimelines          map[string]bool
	pinnedExpanded             bool
	streamPaginationCheckedKey string

	// Per-version zero-alloc render caches (UI-thread only) so 120Hz scroll frames
	// never re-copy/sort 559+ sessions or rebuild chat stream rows when store is unchanged.
	snapCacheValid     bool
	snapCacheKey       mobileSnapCacheKey
	cachedSnap         mobileSnap
	cachedHasSeeded    bool
	streamRowsCacheVer uint64
	streamRowsCacheKey string
	cachedStreamRows   []mobChatRow
	cachedStreamTurns  int
	drawerCacheValid   bool
	drawerCacheVer     uint64
	drawerCacheMinute  int64
	drawerCacheSearch  string
	drawerCacheExpRev  uint64
	drawerExpRev       uint64
	cachedDrawerSnap   drawerSnapshot
	cachedDrawerRows   []drawerRow

	// Older-messages pagination guard
	loadingOlderMu     sync.Mutex
	loadingOlder       bool
	loadingOlderCursor string

	// Global & session detail sheet async caches (guarded by mu)
	approvalModeKey     string
	approvalModeLoaded  bool
	approvalModeLoading bool
	approvalModeSaving  bool
	approvalModeErr     string
	approvalModeRev     uint64

	// New Session sheet state (UI-thread + submitting state guarded by mu)
	newSessProjectKey     string // project group Key, or "__custom__" for manual workspace
	newSessProjectID      string
	newSessProjectName    string
	newSessWorkspace      string
	newSessWorkspaceEdit  bool
	newSessProjPickerOpen bool
	newSessConnID         string
	newSessAgentID       string
	newSessTitle         string
	newSessApprovalMode  string // "" (default) | "manual" | "auto" | "full_access"
	newSessSearch        string
	newSessBusy          bool
	newSessErr           string
	newSessRev           uint64

	// New Noosphere Realm Session sheet state
	nooNewRealmID      string
	nooNewAgentID      string
	nooNewApprovalMode string
	nooNewBusy         bool
	nooNewErr          string

	// On-demand WKWebView overlay state (fullscreen 识海化身 + low-frequency Web/Plugin/Media pages, guarded by mu)
	webOverlayOpen       bool
	webOverlayFullscreen bool
	webOverlayID         string
	webOverlayTitle      string
	webOverlayRelPath    string
	webOverlayExtra      map[string]string
	webOverlayURL        string
	webOverlayRev        uint64

	// Pure native mobile file / directory reader overlay (Markdown / SRT / TXT / Code / Folders, guarded by mu)
	filePreview *mobileFilePreviewState

	// Pending UI actions dispatched safely from background goroutines / WKWebView callbacks onto UI thread (guarded by mu)
	pendingSelectAgentID   string
	pendingSelectSessionID string
	pendingCloseWebOverlay bool
	pendingSwitchTab       string

	swarmSessionKey    string
	swarmLoading       bool
	swarmDetail        *api.SessionSwarmDetail
	swarmTasks         []api.Task
	swarmErr           string
	schedSessionKey    string
	schedLoading       bool
	sessionSchedules   []api.SessionSchedule
	schedErr           string
	pluginsLoaded      bool
	pluginsLoading     bool
	plugins            []api.PluginSummary
	pluginsErr         string
	kernelsLoading     bool
	kernelsStatus      map[string]any
	kernelsErr         string
	connectionsLoading bool
	connectionsSnap    *api.ConnectionsSnapshot
	connectionsErr     string
	gatewayLoading     bool
	gatewayCfg         *api.AnalyticsGatewayConfig
	gatewayErr         string
	wbSessionKey       string
	wbLoading          bool
	wbGitStatus        *api.GitStatus
	wbFiles            []api.FileTreeEntry
	wbErr              string
	cpSessionKey       string
	cpLoading          bool
	checkpoints        []api.SessionCheckpoint
	cpErr              string
	bbSessionKey       string
	bbLoading          bool
	blackboard         []api.BlackboardEntry
	bbErr              string
	browserLoading     bool
	browserCfg         map[string]any
	browserErr         string
	handoffBusy        bool

	// Async caches (guarded by mu)
	todos         []api.OfficeTodoItem
	meetActions   []api.MeetingActionItem
	inboxLoaded   bool
	inboxLoading  bool
	inboxErr      string
	inboxCacheRev uint64

	// Decoded attachment & timeline image thumbnail cache & in-flight uploads (iOS paste & file picker)
	imgMu       sync.RWMutex
	imgCache    map[string]*ui.Bitmap
	imgBytes    map[string][]byte
	imgOrder    []string
	imgFetching map[string]bool
	imgFailed   map[string]bool
	attUploadMu sync.Mutex
	attUploads  map[string]*mobPendingUpload
	attachSeq   atomic.Uint64

	agyAccounts       []api.AgyAccount
	agyState          api.AgyAccountState
	agyQuotas         map[string]*api.AgyQuota
	accountsLoaded    bool
	accountsLoading   bool
	accountsSwitching bool
	accountsErr       string

	todayUsage   *api.DirectUsageResponse
	usageLoaded  bool
	usageLoading bool
	usageErr     string

	meetings        []api.MeetingRecord
	meetingsLoaded  bool
	meetingsLoading bool

	bots          []api.BotSummary
	groups        []api.BotGroup
	collabLoaded  bool
	collabLoading bool

	// Pending iOS incoming share captured before server client is ready
	pendingShareFiles []string
	pendingShareTexts [][3]string // [title, text, url]
}

type mobPendingUpload struct {
	done       chan struct{}
	sessionKey string
	uploaded   api.Attachment
	err        error
}

type mobileSnapCacheKey struct {
	storeVer             uint64
	activeTab            string
	moreSubPage          string
	routeKind            string
	themeMode            string
	officeMode           bool
	oledDark             bool
	notificationsEnabled bool
	inboxRev             uint64
	approvalModeRev      uint64
	newSessRev           uint64
	webOverlayRev        uint64
}

type mobileSnap struct {
	StoreVersion         uint64
	Dark                 bool
	Connected            bool
	ConnectionError      string
	RouteKind            string
	ActiveTab            string
	MoreSubPage          string
	ActiveSessionKey     string
	Session              api.Session
	HasSession           bool
	ProjectName          string
	ProjectID            string
	Project              api.Project
	DraftScope           string
	DraftLabel           string
	Drafts               []state.DraftItem
	Agent                api.Agent
	Agents               []api.Agent
	Messages             []api.Message
	MessagesLoading      bool
	MessagesLoaded       bool
	NextCursor           string
	IsPinned             bool
	Commands             []api.Command
	QueuedCommands       []api.Command
	ProcessSteps         []state.ProcessStep
	Approvals            []api.Approval
	PendingApprovals     int
	PendingInboxCount    int
	PendingNoosphere     int
	UnreadCount          int
	DraftCount           int
	OfficeMode           bool
	OledDark             bool
	ThemeMode            string
	NotificationsEnabled bool
	Usage                api.SessionUsage
	Composer             state.ComposerState
	ApprovalMode         string
	ApprovalModeLoaded   bool
	ApprovalModeLoading  bool
	ApprovalModeSaving   bool
	ApprovalModeErr      string
	NoosphereGlance        api.NoosphereGlance
	NoosphereOverview      *api.NoosphereOverview
	NoosphereConcierge     *api.ConciergeLiveState
	NoosphereChatActive    bool
	NoosphereActiveRealmID string
	LightboxOpen           bool
	Toasts               []state.Toast
	SafeTop              float32
	SafeBottom           float32
	SafeLeft             float32
	SafeRight            float32
	ViewportW            float32
	ViewportH            float32
}

// NewMobileApp constructs an initialized MobileApp bound to store, client, and cfg.
func NewMobileApp(store *state.Store, client *api.Client, cfg ServerConfig) *MobileApp {
	if store == nil {
		store = state.NewStore()
	}
	norm := cfg.normalized()
	if norm.ActiveURL == "" && client != nil {
		if base, tok := client.Endpoint(); base != "" {
			norm.ActiveURL = normalizeServerURL(base)
			if norm.Token == "" {
				norm.Token = tok
			}
		}
	}

	store.Update(func(st *state.State) {
		if st.PlatformTag == "" {
			st.PlatformTag = api.PlatformTag()
		}
		if st.ActiveRoute == "" {
			st.ActiveRoute = state.RouteChat
		}
	})

	app := &MobileApp{
		store:                  store,
		client:                 client,
		cfg:                    norm,
		routeKind:              inferRouteKind(norm),
		activeTab:              TabChat,
		inboxFilter:            "all",
		expandedTimelines:      make(map[string]bool),
		drawerExpandedProjects: make(map[string]bool),
		agyQuotas:              make(map[string]*api.AgyQuota),
		imgCache:               make(map[string]*ui.Bitmap),
		imgBytes:               make(map[string][]byte),
		imgFetching:            make(map[string]bool),
		imgFailed:              make(map[string]bool),
		attUploads:             make(map[string]*mobPendingUpload),
	}
	app.lightbox = lightbox.New(store, client)
	app.webHost = bridge.NewWebHost()
	app.syncWebHostAuth(firstNonEmpty(norm.ActiveURL, norm.LANURL, norm.WANURL), norm.Token)
	app.webHost.SetOnCloseRequest(func() {
		app.mu.Lock()
		app.pendingCloseWebOverlay = true
		app.mu.Unlock()
		app.Invalidate()
	})
	app.webHost.SetOnOpenNoosphere(func(_ string) {
		app.mu.Lock()
		app.pendingCloseWebOverlay = true
		app.pendingSwitchTab = TabNoosphere
		app.mu.Unlock()
		app.Invalidate()
	})
	app.shareModal = shareinbox.NewModal(store, client, shareinbox.Callbacks{
		OnOpenSession: func(agentID, sessionID string) {
			app.SelectSession(agentID, sessionID)
		},
		OnOpenTodos: func() {
			app.SetTab(TabInbox)
		},
		OnOpenNoosphere: func(realmID string) {
			if strings.TrimSpace(realmID) != "" {
				app.noosphereRealmID = realmID
				app.store.Update(func(st *state.State) {
					st.Noosphere.ActiveRealmID = realmID
				})
			}
			app.SetTab(TabNoosphere)
		},
		OnInvalidate: func() {
			app.Invalidate()
		},
	})
	app.unsubStore = store.Subscribe(func() {
		app.Invalidate()
	})
	// Pre-hydrate last active session from local disk transcript cache immediately so
	// warm launches paint the last transcript in <5ms before network even connects.
	var lastKey string
	store.Read(func(st *state.State) {
		if st.ActiveSessionKey == "" {
			lastKey = strings.TrimSpace(st.LastActiveSessionKey)
		}
	})
	if aid, sid, ok := strings.Cut(lastKey, ":"); ok && aid != "" && sid != "" {
		if store.HasCachedMessages(aid, sid) {
			store.SetActiveSession(aid, sid)
			store.HydrateCachedMessages(aid, sid)
		}
	}
	return app
}

// Store returns the reactive application state store.
func (m *MobileApp) Store() *state.Store { return m.store }

// Client returns the currently active API client (may be nil in offline tests).
func (m *MobileApp) Client() *api.Client {
	m.mu.RLock()
	cl := m.client
	m.mu.RUnlock()
	return cl
}

// SetInvalidate binds a custom invalidation callback (e.g., win.Invalidate).
func (m *MobileApp) SetInvalidate(fn func()) {
	m.mu.Lock()
	m.invalidateFn = fn
	m.mu.Unlock()
}

// Invalidate triggers a redraw of the attached iOS window or headless UI surface.
func (m *MobileApp) Invalidate() {
	m.mu.RLock()
	fn := m.invalidateFn
	if fn == nil {
		fn = m.fallbackInvalFn
	}
	m.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (m *MobileApp) invalidate() {
	m.Invalidate()
}

// AttachWindow binds a live mygo.Window, wires invalidation, and syncs iOS Light/Dark appearance.
func (m *MobileApp) AttachWindow(win *mygo.Window) {
	if win == nil {
		return
	}
	m.mu.Lock()
	m.win = win
	m.mu.Unlock()

	if m.webHost != nil {
		m.webHost.SetWindow(win)
	}
	m.SetInvalidate(win.Invalidate)

	if mygo.App.IsReady() {
		m.mu.RLock()
		override := m.userThemeSet
		m.mu.RUnlock()
		if !override {
			m.store.SetDark(mygo.Theme.IsDark())
		}
		off := mygo.Theme.OnUpdated(func() {
			m.mu.RLock()
			ovr := m.userThemeSet
			m.mu.RUnlock()
			if !ovr && mygo.App.IsReady() {
				m.store.SetDark(mygo.Theme.IsDark())
			}
		})
		m.mu.Lock()
		if m.unsubTheme != nil {
			m.unsubTheme()
		}
		m.unsubTheme = off
		m.mu.Unlock()
	}
}

// Start launches the smart LAN/WAN route probe, backend hydration, and real-time event loop.
func (m *MobileApp) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)

	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.cancel = cancel
	m.lifecycleCtx = runCtx
	m.startedAt = time.Now()
	if m.wsWakeCh == nil {
		m.wsWakeCh = make(chan struct{}, 1)
	}
	cl := m.client
	cfg := m.cfg
	m.mu.Unlock()

	if cl == nil {
		return
	}
	base, _ := cl.Endpoint()
	if strings.TrimSpace(base) == "" && cfg.LANURL == "" && cfg.WANURL == "" && cfg.ActiveURL == "" {
		return
	}

	go m.runLifecycle(runCtx, cl, cfg)
}

// Stop cancels active background loops and releases theme listeners cleanly.
func (m *MobileApp) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.lifecycleCtx = nil
	resyncCancel := m.resyncCancel
	m.resyncCancel = nil
	unsubTheme := m.unsubTheme
	m.unsubTheme = nil
	m.mu.Unlock()

	if resyncCancel != nil {
		resyncCancel()
	}
	if cancel != nil {
		cancel()
	}
	if m.store != nil {
		_ = m.store.FlushComposerDrafts()
	}
	if m.webHost != nil {
		m.webHost.Release()
	}
	if unsubTheme != nil {
		unsubTheme()
	}
}

// HandleEnterBackground records iOS background suspension and flushes local caches
// so HandleForegroundResume knows the app returned from sleep and must recycle sockets.
func (m *MobileApp) HandleEnterBackground() {
	m.mu.Lock()
	m.inBackground = true
	m.suspendedAt = time.Now()
	m.mu.Unlock()
	if m.store != nil {
		_ = m.store.FlushComposerDrafts()
		_ = m.store.FlushMessageCache()
	}
}

// HandleForegroundResume recovers immediately when iOS returns from background/sleep:
// purges dead pooled HTTP sockets, forces the WebSocket subscriber to drop any zombie
// half-open connection and redial immediately, re-probes LAN/WAN route if dual-route
// is configured, and re-hydrates sessions, messages, queue, and draft shelf.
func (m *MobileApp) HandleForegroundResume(reason string) {
	now := time.Now()
	m.mu.Lock()
	wasBackground := m.inBackground
	startedAt := m.startedAt
	lastResume := m.lastResumeAt
	ctx := m.lifecycleCtx
	cl := m.client
	cfg := m.cfg
	wakeCh := m.wsWakeCh
	if !lastResume.IsZero() && now.Sub(lastResume) < 800*time.Millisecond {
		m.inBackground = false
		m.mu.Unlock()
		return
	}
	// Ignore the initial did_become_active callback fired immediately during cold launch.
	if !wasBackground && !startedAt.IsZero() && now.Sub(startedAt) < 1500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	m.inBackground = false
	m.lastResumeAt = now
	m.mu.Unlock()

	if ctx == nil || ctx.Err() != nil || cl == nil {
		return
	}
	base, _ := cl.Endpoint()
	if strings.TrimSpace(base) == "" && cfg.LANURL == "" && cfg.WANURL == "" && cfg.ActiveURL == "" {
		return
	}

	// 1. Immediately purge stale pooled TCP keep-alive sockets left over from before sleep.
	cl.CloseIdleConnections()

	// 2. Wake SubscribeEvents so any zombie half-open WebSocket closes and redials immediately.
	if wakeCh != nil {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}

	// 3. Re-probe LAN/WAN route (in case Wi-Fi <-> 5G changed during sleep) and force full resync.
	go func() {
		if (cfg.LANURL != "" && cfg.WANURL != "" && !strings.EqualFold(cfg.LANURL, cfg.WANURL)) ||
			(cfg.ActiveURL == "" && (cfg.LANURL != "" || cfg.WANURL != "")) {
			probeCtx, pCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
			bestURL, kind, err := ProbeBestServerURL(probeCtx, cfg)
			pCancel()
			if err == nil && bestURL != "" {
				curBase, curTok := cl.Endpoint()
				if !strings.EqualFold(strings.TrimRight(curBase, "/"), strings.TrimRight(bestURL, "/")) {
					cl.SetEndpoint(bestURL, curTok)
					m.syncWebHostAuth(bestURL, curTok)
					m.mu.Lock()
					if m.client == cl {
						m.cfg.ActiveURL = bestURL
						m.routeKind = kind
					}
					m.mu.Unlock()
					if wakeCh != nil {
						select {
						case wakeCh <- struct{}{}:
						default:
						}
					}
				}
			}
		}
		m.triggerResyncForce(ctx, cl, true)
		m.Invalidate()
	}()
}

// HandleOpenURL processes astrorder:// deep links and incoming iOS file:// shares ("Open in Astrorder").
func (m *MobileApp) HandleOpenURL(rawURL string) {
	parsed := parseDeepLinkURL(rawURL)
	if parsed.isShareFile && parsed.filePath != "" {
		cl := m.Client()
		hasBase := false
		if cl != nil {
			base, _ := cl.Endpoint()
			hasBase = strings.TrimSpace(base) != ""
		}
		if hasBase && m.shareModal != nil {
			m.pushToast("正在接收外部分享文件…", state.ToastInfo)
			m.shareModal.IngestFile(context.Background(), "iOS 外部应用", parsed.filePath)
		} else {
			m.mu.Lock()
			m.pendingShareFiles = append(m.pendingShareFiles, parsed.filePath)
			m.mu.Unlock()
		}
		return
	}
	if parsed.isShareText {
		cl := m.Client()
		hasBase := false
		if cl != nil {
			base, _ := cl.Endpoint()
			hasBase = strings.TrimSpace(base) != ""
		}
		if hasBase && m.shareModal != nil {
			m.pushToast("正在接收外部分享内容…", state.ToastInfo)
			m.shareModal.IngestText(context.Background(), "iOS 快捷转发", parsed.shareTitle, parsed.shareText, parsed.shareURL)
		} else {
			m.mu.Lock()
			m.pendingShareTexts = append(m.pendingShareTexts, [3]string{parsed.shareTitle, parsed.shareText, parsed.shareURL})
			m.mu.Unlock()
		}
		return
	}
	if parsed.hasConfig {
		m.mu.RLock()
		next := m.cfg
		m.mu.RUnlock()
		if parsed.lanURL != "" {
			next.LANURL = parsed.lanURL
		}
		if parsed.wanURL != "" {
			next.WANURL = parsed.wanURL
		}
		if parsed.activeURL != "" {
			next.ActiveURL = parsed.activeURL
		} else if parsed.lanURL != "" {
			next.ActiveURL = parsed.lanURL
		} else if parsed.wanURL != "" {
			next.ActiveURL = parsed.wanURL
		}
		if parsed.token != "" {
			next.Token = parsed.token
		}
		m.setupOpen = false
		m.applyServerConfig(next)
		m.pushToast("已导入服务器配置", state.ToastSuccess)
	} else if parsed.openSetup {
		m.OpenSetup()
	}

	if parsed.tab != "" {
		m.SetTab(parsed.tab)
	}
	if parsed.agentID != "" && parsed.sessionID != "" {
		m.SelectSession(parsed.agentID, parsed.sessionID)
	}
}

func (m *MobileApp) closeAllMenusAndSheets() {
	m.modelSheetOpen = false
	m.attachSheetOpen = false
	m.globalMenuOpen = false
	m.sessionMenuOpen = false
	m.activeSessionSheet = ""
}

func (m *MobileApp) hasAnyOverlayOpen() bool {
	return m.drawerOpen || m.setupOpen || m.modelSheetOpen || m.attachSheetOpen ||
		m.globalMenuOpen || m.sessionMenuOpen || m.activeSessionSheet != "" ||
		m.WebOverlayOpen() || m.FilePreviewOpen() ||
		m.cachedSnap.LightboxOpen ||
		(m.shareModal != nil && m.shareModal.IsOpen())
}

// SetTab switches the active top-level view tab.
func (m *MobileApp) SetTab(tab string) {
	norm := normalizeTabID(tab)
	if norm == "" {
		return
	}
	if norm == TabMore && m.activeTab == TabMore {
		m.moreSubPage = ""
	}
	m.CloseWebOverlay()
	m.activeTab = norm
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}
	m.closeAllMenusAndSheets()
	m.Invalidate()
}

// OpenDrawer opens the left slide-in Session Drawer.
func (m *MobileApp) OpenDrawer() {
	m.CloseWebOverlay()
	m.drawerOpen = true
	m.drawerPanelOffset = ui.Point{}
	m.edgeDragOffset = ui.Point{}
	m.closeAllMenusAndSheets()
	m.Invalidate()
}

// CloseDrawer dismisses the left slide-in Session Drawer.
func (m *MobileApp) CloseDrawer() {
	if !m.drawerOpen {
		return
	}
	m.drawerOpen = false
	m.drawerPanelOffset = ui.Point{}
	m.edgeDragOffset = ui.Point{}
	m.Invalidate()
}

// OpenSetup opens the Server & Smart Route configuration screen.
func (m *MobileApp) OpenSetup() {
	m.CloseWebOverlay()
	m.setupInit = false
	m.setupOpen = true
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}
	m.closeAllMenusAndSheets()
	m.Invalidate()
}

// scheduleSelectSession safely queues a session switch from a background goroutine
// to be executed on the UI thread on the next View() frame (zero UI-state data races).
func (m *MobileApp) scheduleSelectSession(agentID, sessionID string) {
	m.mu.Lock()
	m.pendingSelectAgentID = strings.TrimSpace(agentID)
	m.pendingSelectSessionID = strings.TrimSpace(sessionID)
	m.mu.Unlock()
	m.Invalidate()
}

// SelectSession selects a session, switches to Chat, closes the drawer, and loads session details.
func (m *MobileApp) SelectSession(agentID, sessionID string) {
	m.selectSession(agentID, sessionID)
}

func (m *MobileApp) markSessionLoadingIfUncached(agentID, sessionID string) {
	if m.store.HydrateCachedMessages(agentID, sessionID) {
		return
	}
	key := api.ScopeKey(agentID, sessionID)
	var alreadyLoaded bool
	m.store.Read(func(st *state.State) {
		alreadyLoaded = st.MessagesLoaded[key] || len(st.Messages[key]) > 0
	})
	if !alreadyLoaded {
		m.store.SetMessagesLoading(agentID, sessionID, true)
	}
}

func (m *MobileApp) selectSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}

	var wasUnread bool
	var hasNotice bool
	var cursor int64
	var noticeKey string
	key := api.ScopeKey(agentID, sessionID)
	m.store.Read(func(st *state.State) {
		wasUnread = st.UnreadSessions[key]
		cursor = st.Cursor
		noticeKey = key
		if n, ok := st.LatestNotifications[key]; ok {
			hasNotice = true
			if n.Cursor > cursor {
				cursor = n.Cursor
			}
			if strings.TrimSpace(n.Key) != "" {
				noticeKey = strings.TrimSpace(n.Key)
			}
		}
	})

	m.activeTab = TabChat
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}
	m.closeAllMenusAndSheets()
	m.streamPaginationCheckedKey = ""
	m.chatPullBusy.Store(false)
	m.chatPullRefresh.Refreshing = false
	m.loadingOlderMu.Lock()
	m.loadingOlder = false
	m.loadingOlderCursor = ""
	m.loadingOlderMu.Unlock()

	m.mu.Lock()
	if m.approvalModeKey != key {
		m.approvalModeKey = key
		m.approvalModeLoaded = false
		m.approvalModeLoading = false
		m.approvalModeSaving = false
		m.approvalModeErr = ""
		m.approvalModeRev++
	}
	m.mu.Unlock()

	m.store.SetActiveSession(agentID, sessionID)
	m.store.Update(func(st *state.State) {
		if sess, ok := st.Sessions[key]; ok {
			if isNoosphereSession(sess) {
				wasChatHome := st.Noosphere.ChatHomeActive
				st.Noosphere.ChatHomeActive = true
				realms := st.Noosphere.Glance.Realms
				if len(realms) == 0 && st.Noosphere.Overview != nil {
					realms = st.Noosphere.Overview.Realms
				}
				if !wasChatHome {
					if inferred := inferNoosphereRealmFromSession(sess, realms); inferred != "" {
						st.Noosphere.ActiveRealmID = inferred
					}
				}
			} else {
				st.Noosphere.ChatHomeActive = false
			}
		}
	})
	marker := api.SessionReadMarker{
		NoticeKey: noticeKey,
		Cursor:    cursor,
	}
	if wasUnread || hasNotice {
		m.store.Update(func(st *state.State) {
			delete(st.UnreadSessions, key)
			if st.ReadMarkers == nil {
				st.ReadMarkers = make(map[string]api.SessionReadMarker)
			}
			st.ReadMarkers[key] = marker
		})
	}
	m.markSessionLoadingIfUncached(agentID, sessionID)

	cl := m.Client()
	if cl == nil {
		m.Invalidate()
		return
	}

	if wasUnread {
		go func(k string, mk api.SessionReadMarker) {
			rCtx, rCancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer rCancel()
			if updated, err := cl.MarkSessionRead(rCtx, k, mk); err == nil && len(updated) > 0 {
				m.store.Update(func(st *state.State) {
					if st.ReadMarkers == nil {
						st.ReadMarkers = make(map[string]api.SessionReadMarker)
					}
					for mkKey, mkVal := range updated {
						st.ReadMarkers[mkKey] = mkVal
					}
				})
			}
		}(key, marker)
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		m.loadSessionDetails(ctx, cl, agentID, sessionID)
	}()
}

func (m *MobileApp) createNewSession(targetID string) {
	cl := m.Client()
	if cl == nil {
		m.pushToast("离线模式下无法新建会话", state.ToastWarning)
		return
	}

	targetID = strings.TrimSpace(targetID)
	var req api.CreateSessionRequest
	m.store.Read(func(st *state.State) {
		if targetID != "" {
			// 1. Direct agent/bot target ID (e.g. from Bot cards)
			if ag, ok := st.Agents[targetID]; ok {
				req.AgentID = ag.ID
			}
			// 2. Match against all resolved project groups (catalog + workspace-inferred sessions!)
			if req.AgentID == "" {
				projects := collectAllMobileProjectsLocked(st)
				for i := range projects {
					g := &projects[i]
					if g.Key == targetID || g.CatalogID == targetID || g.ProjectID == targetID ||
						(g.Workspace != "" && strings.EqualFold(normalizeWS(g.Workspace), normalizeWS(targetID))) {
						if g.ProjectID != "" && g.ProjectID != "__no_project__" {
							req.ProjectID = g.ProjectID
						}
						req.ProjectName = g.Label
						req.Workspace = g.effectiveWorkspace()
						envConn := g.effectiveConnectionID(st.Agents)
						req.AgentID = pickBestMobileAgentForEnv(st.Agents, g.preferredAgentID(st.Agents), envConn)
						break
					}
				}
			}
		} else {
			// Unspecified target: inherit active session's project/workspace/agent if available.
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				req.AgentID = sess.AgentID
				req.Workspace = firstNonEmpty(sess.WorktreeRootWorkspace, sess.Workspace)
				if sess.ProjectID != "" && sess.ProjectID != "__no_project__" {
					req.ProjectID = sess.ProjectID
				}
				req.ProjectName = sess.ProjectName
			}
		}
		if req.AgentID == "" {
			req.AgentID = pickBestMobileAgentForEnv(st.Agents, "", "")
		}
	})

	if req.AgentID == "" {
		m.pushToast("未检测到可用智能体", state.ToastWarning)
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.CreateSession(ctx, req)
		if err != nil {
			m.pushToast("新建会话失败："+err.Error(), state.ToastError)
			return
		}
		m.store.Update(func(st *state.State) {
			st.Sessions[created.Key()] = created
		})
		m.scheduleSelectSession(created.AgentID, created.ID)
	}()
}

func (m *MobileApp) openNoosphereChat(realmID string) {
	realmID = strings.TrimSpace(realmID)
	m.CloseWebOverlay()
	m.closeAllMenusAndSheets()

	var (
		sessions  []api.Session
		realms    []api.NoosphereRealm
		concierge *api.ConciergeLiveState
	)
	m.store.Read(func(st *state.State) {
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
		if st.Noosphere.Overview != nil && len(realms) == 0 {
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
		}
		if st.Noosphere.Concierge != nil {
			cp := *st.Noosphere.Concierge
			concierge = &cp
		}
	})

	m.store.Update(func(st *state.State) {
		st.Noosphere.ActiveRealmID = realmID
		st.Noosphere.ChatHomeActive = true
	})
	m.activeTab = TabChat
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}

	if cl := m.Client(); cl != nil {
		go func(rID string, sessList []api.Session, cachedRealms []api.NoosphereRealm, cachedCS *api.ConciergeLiveState) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			found, csPtr, ovRealms, err := cl.LookupNoosphereChatSessionWithState(ctx, sessList, rID)
			if csPtr != nil || len(ovRealms) > 0 {
				m.store.Update(func(st *state.State) {
					if csPtr != nil {
						cp := *csPtr
						st.Noosphere.Concierge = &cp
						st.Noosphere.ConciergeBound = csPtr.BoundMode
					}
					if len(ovRealms) > 0 {
						st.Noosphere.Glance.Realms = ovRealms
					}
				})
			}
			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				m.store.Update(func(st *state.State) {
					st.Sessions[found.Key()] = *found
				})
				m.scheduleSelectSession(found.AgentID, found.ID)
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
				m.scheduleSelectSession(local.AgentID, local.ID)
				return
			}
			// Clear active session so the empty realm welcome ("识海 · <领域>") displays cleanly
			// instead of leaving a previous realm's transcript on screen.
			m.store.Update(func(st *state.State) {
				st.ActiveSessionKey = ""
				st.Noosphere.ChatHomeActive = true
				st.Noosphere.ActiveRealmID = rID
			})
			m.pushToast("当前域暂无活跃识海会话，可点右上角「新对话」开启", state.ToastInfo)
		}(realmID, sessions, realms, concierge)
		m.Invalidate()
		return
	}

	if local := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID); local != nil {
		m.selectSession(local.AgentID, local.ID)
		return
	}
	m.store.Update(func(st *state.State) {
		st.ActiveSessionKey = ""
		st.Noosphere.ChatHomeActive = true
		st.Noosphere.ActiveRealmID = realmID
	})
	m.pushToast("当前域暂无活跃识海会话，可点右上角「新对话」开启", state.ToastInfo)
	m.Invalidate()
}

func (m *MobileApp) pushToast(msg string, kind state.ToastKind) {
	if m.store == nil {
		return
	}
	m.store.PushToast(msg, kind, 3*time.Second)
	m.Invalidate()
}

func (m *MobileApp) triggerHaptic() {
	if !mygo.App.IsReady() {
		return
	}
	defer func() { _ = recover() }()
	mygo.Haptics.Selection()
}

func (m *MobileApp) applyServerConfig(cfg ServerConfig) {
	norm := cfg.normalized()
	_ = SaveServerConfig(norm)

	targetURL := firstNonEmpty(norm.ActiveURL, norm.LANURL, norm.WANURL)
	newClient := api.NewClient(api.Config{
		BaseURL: targetURL,
		Token:   norm.Token,
	})

	m.mu.Lock()
	m.cfg = norm
	m.client = newClient
	if m.shareModal != nil {
		m.shareModal.SetClient(newClient)
	}
	m.lightbox = lightbox.New(m.store, newClient)
	m.routeKind = inferRouteKind(norm)
	m.syncWebHostAuth(targetURL, norm.Token)
	m.setupInit = false
	m.inboxLoaded = false
	m.inboxLoading = false
	m.inboxCacheRev++
	m.accountsLoaded = false
	m.accountsLoading = false
	m.usageLoaded = false
	m.usageLoading = false
	m.meetingsLoaded = false
	m.meetingsLoading = false
	m.collabLoaded = false
	m.collabLoading = false
	m.mu.Unlock()

	m.store.Update(func(st *state.State) {
		st.Connected = false
		st.ConnectionError = ""
	})

	if targetURL != "" {
		m.Start(context.Background())
	}
	m.Invalidate()
}

// saveUIPrefs persists sidebar/drawer collapse preferences via state.Store.
func (m *MobileApp) saveUIPrefs() {
	if m.store == nil {
		return
	}
	_ = m.store.SaveUIPrefs()
}

// --- Background Lifecycle & Hydration ---

func (m *MobileApp) runLifecycle(ctx context.Context, cl *api.Client, cfg ServerConfig) {
	// Smart LAN/WAN auto-routing when dual routes or unprobed config is present.
	if (cfg.LANURL != "" && cfg.WANURL != "" && !strings.EqualFold(cfg.LANURL, cfg.WANURL)) ||
		(cfg.ActiveURL == "" && (cfg.LANURL != "" || cfg.WANURL != "")) {
		probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		bestURL, kind, err := ProbeBestServerURL(probeCtx, cfg)
		cancel()
		if err == nil && bestURL != "" {
			cl.SetEndpoint(bestURL, cfg.Token)
			m.syncWebHostAuth(bestURL, cfg.Token)
			m.mu.Lock()
			if m.client == cl {
				m.cfg.ActiveURL = bestURL
				m.routeKind = kind
			}
			m.mu.Unlock()
			m.Invalidate()
		}
	}

	if ctx.Err() != nil {
		return
	}

	cursor := m.hydrateInitial(ctx, cl)
	if ctx.Err() != nil {
		return
	}

	// Flush any iOS cold-launch incoming shares and sync pending share-inbox items.
	if m.shareModal != nil {
		m.shareModal.SetClient(cl)
		m.mu.Lock()
		pendingFiles := append([]string(nil), m.pendingShareFiles...)
		m.pendingShareFiles = nil
		pendingTexts := append([][3]string(nil), m.pendingShareTexts...)
		m.pendingShareTexts = nil
		m.mu.Unlock()
		for _, fp := range pendingFiles {
			m.shareModal.IngestFile(ctx, "iOS 外部应用", fp)
		}
		for _, pt := range pendingTexts {
			m.shareModal.IngestText(ctx, "iOS 快捷转发", pt[0], pt[1], pt[2])
		}
		m.shareModal.LoadPending(true)
	}

	m.mu.RLock()
	wakeCh := m.wsWakeCh
	m.mu.RUnlock()

	var everConnected atomic.Bool
	var sawDisconnect atomic.Bool

	cl.SubscribeEvents(
		ctx,
		func(ev api.EventEnvelope) {
			var prevActiveKey string
			var prevActiveStatus string
			if m.store != nil {
				m.store.Read(func(st *state.State) {
					prevActiveKey = st.ActiveSessionKey
					if s, ok := st.Sessions[prevActiveKey]; ok {
						prevActiveStatus = s.Status
					}
				})
			}

			m.store.ApplyEvent(ev)
			if m.shareModal != nil {
				m.shareModal.HandleEvent(ev)
			}

			var needResync bool
			var activeKey string
			var curActiveStatus string
			var activeAgentID string
			var activeSessionID string
			m.store.Read(func(st *state.State) {
				needResync = st.ResyncRequired
				activeKey = st.ActiveSessionKey
				if s, ok := st.Sessions[activeKey]; ok {
					curActiveStatus = s.Status
					activeAgentID = s.AgentID
					activeSessionID = s.ID
				}
			})
			if needResync {
				m.triggerResync(ctx, cl)
				return
			}
			// Refresh active session transcript/commands/usage when a running turn finishes
			// or Codex emits turn/completed so iOS never stays stuck on stale bubbles.
			if activeKey != "" && activeAgentID != "" && activeSessionID != "" {
				evKey := ""
				if ev.AgentID != "" && ev.SessionID != "" {
					evKey = api.ScopeKey(ev.AgentID, ev.SessionID)
				}
				wasBusy := prevActiveKey == activeKey && (prevActiveStatus == "running" || prevActiveStatus == "waiting_approval")
				nowIdle := curActiveStatus != "running" && curActiveStatus != "waiting_approval"
				if (wasBusy && nowIdle) || (ev.Type == "codex.notification" && (evKey == "" || evKey == activeKey) && strings.Contains(string(ev.Data), "turn/completed")) {
					go m.loadSessionDetails(ctx, cl, activeAgentID, activeSessionID)
				}
			}
		},
		api.WithInitialCursor(cursor),
		api.WithWake(wakeCh),
		api.WithOnStatus(func(connected bool, err error) {
			errStr := ""
			if err != nil && !connected {
				errStr = err.Error()
			}
			m.store.Update(func(st *state.State) {
				st.Connected = connected
				st.ConnectionError = errStr
			})
			if connected {
				if everConnected.Swap(true) && sawDisconnect.Swap(false) {
					// Reconnected after a drop or iOS sleep: immediately resync missed sessions & messages.
					m.triggerResync(ctx, cl)
				}
			} else {
				sawDisconnect.Store(true)
			}
		}),
	)
}

func (m *MobileApp) hydrateInitial(ctx context.Context, cl *api.Client) int64 {
	// Fast Critical Path (matching desktop workbench.go):
	// - NEVER block Bootstrap or ListMessages on slow external RPCs (GetModelQuota, GetNoosphereOverview).
	// - The INSTANT Bootstrap completes, apply it, pick the active session, show the animated skeleton
	//   (or hydrate disk LRU cache in <2ms), and fire Priority-0 ListMessages(limit=50) immediately!
	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	var realmID string
	m.store.Read(func(st *state.State) {
		realmID = st.Noosphere.ActiveRealmID
	})

	// Detached slow endpoints — never block first paint or event stream connect.
	go func() {
		qCtx, qCancel := context.WithTimeout(ctx, 12*time.Second)
		defer qCancel()
		if quotaResp, err := cl.GetModelQuota(qCtx, "", ""); err == nil {
			if sum := api.SummarizeQuota(&quotaResp); sum != nil && quotaResp.Model != "" {
				m.store.SetModelQuota(quotaResp.Model, *sum)
			}
		}
	}()
	go func(rID string) {
		oCtx, oCancel := context.WithTimeout(ctx, 12*time.Second)
		defer oCancel()
		if overview, err := cl.GetNoosphereOverview(oCtx, rID); err == nil && overview.OK {
			ovCopy := overview
			m.store.Update(func(st *state.State) {
				st.Noosphere.Overview = &ovCopy
			})
		}
		if cs, err := cl.GetConciergeState(oCtx); err == nil {
			csCopy := cs
			m.store.Update(func(st *state.State) {
				st.Noosphere.Concierge = &csCopy
				st.Noosphere.ConciergeBound = cs.BoundMode
			})
		}
	}(realmID)

	var (
		wg             sync.WaitGroup
		openTodosCount int
		openTodosErr   error
		openMeetCount  int
		openMeetErr    error
		bootApplied    atomic.Bool
		sessionStarted atomic.Bool
	)

	wg.Add(6)
	go func() {
		defer wg.Done()
		boot, err := cl.Bootstrap(reqCtx)
		if err != nil {
			m.store.Update(func(st *state.State) {
				st.Connected = false
				st.ConnectionError = err.Error()
			})
			return
		}
		m.store.ApplyBootstrap(boot)
		m.store.Update(func(st *state.State) {
			st.Connected = true
			st.ConnectionError = ""
		})
		bootApplied.Store(true)

		// Immediately select active session & start fetching messages without waiting for any other RPC!
		agentID, sessionID := m.ensureActiveSession()
		if agentID != "" && sessionID != "" {
			sessionStarted.Store(true)
			m.markSessionLoadingIfUncached(agentID, sessionID)
			go m.loadSessionDetails(m.sessionParentCtx(ctx), cl, agentID, sessionID)
		}
	}()
	go func() {
		defer wg.Done()
		if prefs, err := cl.GetPreferences(reqCtx); err == nil {
			m.store.ApplyPreferences(prefs)
		}
	}()
	go func() {
		defer wg.Done()
		if glance, err := cl.GetNoosphereGlance(reqCtx, realmID); err == nil {
			m.store.Update(func(st *state.State) {
				st.Noosphere.Glance = glance
				if glance.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" {
					st.Noosphere.ActiveRealmID = glance.ActiveRealmID
				}
			})
		}
	}()
	go func() {
		defer wg.Done()
		_, openTodosCount, openTodosErr = cl.ListTodos(reqCtx)
	}()
	go func() {
		defer wg.Done()
		_, openMeetCount, openMeetErr = cl.ListMeetingActionItems(reqCtx, "open")
	}()
	go func() {
		defer wg.Done()
		if cs, err := cl.GetConciergeState(reqCtx); err == nil {
			m.store.Update(func(st *state.State) {
				cp := cs
				st.Noosphere.Concierge = &cp
				st.Noosphere.ConciergeBound = cs.BoundMode
				if st.Noosphere.ActiveRealmID == "" {
					if rid := api.ConciergeActiveRealmID(&cp); rid != "" {
						st.Noosphere.ActiveRealmID = rid
					}
				}
			})
		}
	}()
	wg.Wait()

	if openTodosErr == nil || openMeetErr == nil {
		totalOpen := 0
		if openTodosErr == nil && openTodosCount > 0 {
			totalOpen += openTodosCount
		}
		if openMeetErr == nil && openMeetCount > 0 {
			totalOpen += openMeetCount
		}
		m.store.Update(func(st *state.State) {
			st.PendingInboxCount = totalOpen
		})
	}

	if bootApplied.Load() && !sessionStarted.Load() {
		agentID, sessionID := m.ensureActiveSession()
		if agentID != "" && sessionID != "" {
			m.markSessionLoadingIfUncached(agentID, sessionID)
			go m.loadSessionDetails(m.sessionParentCtx(ctx), cl, agentID, sessionID)
		}
	}

	var cursor int64
	m.store.Read(func(st *state.State) {
		cursor = st.Cursor
	})
	return cursor
}

func (m *MobileApp) ensureActiveSession() (string, string) {
	var curSess api.Session
	var hasCur bool
	var lastSess api.Session
	var hasLast bool
	m.store.Read(func(st *state.State) {
		curSess, hasCur = st.Sessions[st.ActiveSessionKey]
		if lastKey := strings.TrimSpace(st.LastActiveSessionKey); lastKey != "" {
			lastSess, hasLast = st.Sessions[lastKey]
		}
	})
	if hasCur && !curSess.Archived {
		return curSess.AgentID, curSess.ID
	}
	if hasLast && !lastSess.Archived && !state.IsHiddenRailSession(lastSess) && lastSess.AgentID != "" && lastSess.ID != "" {
		m.store.SetActiveSession(lastSess.AgentID, lastSess.ID)
		return lastSess.AgentID, lastSess.ID
	}
	filtered := m.store.FilteredSessions(time.Now())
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
	m.store.SetActiveSession(chosen.AgentID, chosen.ID)
	return chosen.AgentID, chosen.ID
}

func (m *MobileApp) loadSessionDetails(parentCtx context.Context, cl *api.Client, agentID, sessionID string) {
	if cl == nil || agentID == "" || sessionID == "" {
		return
	}
	seq := m.sessionLoadSeq.Add(1)
	key := api.ScopeKey(agentID, sessionID)
	var isDormant bool
	var sess api.Session
	var proj api.Project
	var ag api.Agent
	m.store.Read(func(st *state.State) {
		if s, ok := st.Sessions[key]; ok {
			sess = s
			isDormant = s.Status != "running" && s.Status != "waiting_approval"
		} else {
			sess = api.Session{ID: sessionID, AgentID: agentID}
		}
		ag = st.Agents[sess.AgentID]
		for _, pr := range st.Projects {
			if (sess.ProjectID != "" && (pr.ProjectID == sess.ProjectID || pr.ID == sess.ProjectID)) ||
				(sess.Workspace != "" && strings.EqualFold(strings.TrimRight(strings.ReplaceAll(pr.Workspace, `\`, "/"), "/"), strings.TrimRight(strings.ReplaceAll(sess.Workspace, `\`, "/"), "/"))) {
				proj = pr
				break
			}
		}
	})

	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	go func() {
		vCtx, vCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer vCancel()
		_ = cl.RenewSessionView(vCtx, sessionID, agentID)
	}()

	var wg sync.WaitGroup
	msgsDone := make(chan struct{})

	// 1. Messages (Priority 0, limit=50 matching WebView/desktop for fast first paint)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(msgsDone)
		defer m.store.SetMessagesLoading(agentID, sessionID, false)
		msgs, nextCursor, err := cl.ListMessages(ctx, sessionID, agentID, "", 50)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		m.store.SetMessages(agentID, sessionID, msgs, nextCursor)
	}()

	waitForDormantMessages := func() bool {
		if !isDormant {
			return true
		}
		select {
		case <-msgsDone:
		case <-ctx.Done():
			return false
		}
		return m.sessionLoadSeq.Load() == seq
	}

	// 2. Models + current binding (sequenced behind msgsDone on dormant sessions to avoid nativeAttachLocks contention)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !waitForDormantMessages() {
			return
		}
		choices, err := cl.ListSessionModels(ctx, sessionID, agentID)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		var bindingPtr *api.SessionModelBinding
		if b, bErr := cl.GetSessionModel(ctx, sessionID, agentID); bErr == nil {
			bindingPtr = &b
		}
		if m.sessionLoadSeq.Load() != seq {
			return
		}
		m.store.SetSessionModels(choices, bindingPtr)
	}()

	// 3. Session token usage (sequenced behind msgsDone on dormant sessions)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !waitForDormantMessages() {
			return
		}
		usage, err := cl.GetSessionUsage(ctx, sessionID, agentID)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		if usage.ContextWindow > 0 || usage.TotalTokens > 0 || usage.LastInputTokens > 0 {
			m.store.Update(func(st *state.State) {
				st.UsageBySession[key] = usage
			})
		}
	}()

	// 4. Queued commands (sequenced behind msgsDone on dormant sessions)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !waitForDormantMessages() {
			return
		}
		cmds, err := cl.ListCommands(ctx, sessionID, agentID)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		m.store.SetCommands(agentID, sessionID, cmds)
	}()

	// 5. Session approval / permission mode (sequenced behind msgsDone on dormant sessions)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if !waitForDormantMessages() {
			return
		}
		m.fetchSessionApprovalMode(ctx, cl, agentID, sessionID, seq)
	}()

	// 6. Project Draft Shelf (canonical scope shared with PC & Web, non-blocking)
	if draftScope, _, _ := state.ResolveProjectDraftShelf(sess, proj, ag); draftScope != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.fetchMobileDraftShelf(ctx, cl, sess, proj, ag, draftScope, seq)
		}()
	}

	wg.Wait()
}

func (m *MobileApp) refreshAllAsync() {
	cl := m.Client()
	if cl == nil {
		m.pushToast("当前处于离线模式", state.ToastWarning)
		return
	}
	m.pushToast("正在同步最新状态…", state.ToastInfo)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = m.hydrateInitial(ctx, cl)
		m.pushToast("已同步最新状态", state.ToastSuccess)
		m.Invalidate()
	}()
}

func (m *MobileApp) sessionParentCtx(fallback context.Context) context.Context {
	m.mu.RLock()
	lctx := m.lifecycleCtx
	m.mu.RUnlock()
	if lctx != nil && lctx.Err() == nil {
		return lctx
	}
	if fallback != nil {
		return fallback
	}
	return context.Background()
}

func (m *MobileApp) triggerResync(ctx context.Context, cl *api.Client) {
	m.triggerResyncForce(ctx, cl, false)
}

func (m *MobileApp) triggerResyncForce(ctx context.Context, cl *api.Client, force bool) {
	m.mu.Lock()
	if m.resyncing {
		if !force {
			m.mu.Unlock()
			return
		}
		if m.resyncCancel != nil {
			m.resyncCancel()
		}
	}
	m.resyncSeq++
	mySeq := m.resyncSeq
	syncCtx, syncCancel := context.WithCancel(ctx)
	m.resyncing = true
	m.resyncCancel = syncCancel
	m.mu.Unlock()

	go func(seq uint64) {
		defer func() {
			syncCancel()
			m.mu.Lock()
			if m.resyncSeq == seq {
				m.resyncing = false
				m.resyncCancel = nil
			}
			m.mu.Unlock()
		}()
		m.hydrateInitial(syncCtx, cl)
	}(mySeq)
}

func (m *MobileApp) refreshNoosphereAsync() {
	cl := m.Client()
	if cl == nil {
		return
	}
	realmID := m.noosphereRealmID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if g, err := cl.GetNoosphereGlance(ctx, realmID); err == nil {
			m.store.Update(func(st *state.State) {
				st.Noosphere.Glance = g
			})
		}
		if ov, err := cl.GetNoosphereOverview(ctx, realmID); err == nil && ov.OK {
			ovCopy := ov
			m.store.Update(func(st *state.State) {
				st.Noosphere.Overview = &ovCopy
			})
		}
		if cs, err := cl.GetConciergeState(ctx); err == nil {
			csCopy := cs
			m.store.Update(func(st *state.State) {
				st.Noosphere.Concierge = &csCopy
				st.Noosphere.ConciergeBound = cs.BoundMode
			})
		}
	}()
}

// --- Snapshot & View Rendering ---

func (m *MobileApp) captureSnapshot(c *ui.Context) (mobileSnap, bool) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	if !m.snapCacheValid || len(m.cachedSnap.Toasts) > 0 {
		m.store.PruneExpiredToasts(now)
	}

	safeTop, safeRight, safeBottom, safeLeft := c.SafeArea()
	vw, vh := c.Size()

	storeVer := m.store.Version()
	activeTab := m.activeTab
	if activeTab == "" {
		activeTab = TabChat
	}
	themeMode := m.themeMode
	if themeMode == "" {
		themeMode = "auto"
	}

	m.mu.RLock()
	routeKind := m.routeKind
	inboxRev := m.inboxCacheRev
	approvalModeRev := m.approvalModeRev
	newSessRev := m.newSessRev
	webOverlayRev := m.webOverlayRev
	m.mu.RUnlock()

	cacheKey := mobileSnapCacheKey{
		storeVer:             storeVer,
		activeTab:            activeTab,
		moreSubPage:          m.moreSubPage,
		routeKind:            routeKind,
		themeMode:            themeMode,
		officeMode:           m.officeMode,
		oledDark:             m.oledDark,
		notificationsEnabled: m.notificationsEnabled,
		inboxRev:             inboxRev,
		approvalModeRev:      approvalModeRev,
		newSessRev:           newSessRev,
		webOverlayRev:        webOverlayRev,
	}
	if m.snapCacheValid && m.snapCacheKey == cacheKey {
		snap := m.cachedSnap
		snap.SafeTop = safeTop
		snap.SafeBottom = safeBottom
		snap.SafeLeft = safeLeft
		snap.SafeRight = safeRight
		snap.ViewportW = vw
		snap.ViewportH = vh
		return snap, m.cachedHasSeeded
	}

	m.mu.RLock()
	inboxLoaded := m.inboxLoaded
	todosCopy := append([]api.OfficeTodoItem(nil), m.todos...)
	meetCopy := append([]api.MeetingActionItem(nil), m.meetActions...)
	apKey := m.approvalModeKey
	apLoaded := m.approvalModeLoaded
	apLoading := m.approvalModeLoading
	apSaving := m.approvalModeSaving
	apErr := m.approvalModeErr
	m.mu.RUnlock()

	snap := mobileSnap{
		StoreVersion: storeVer,
		RouteKind:    routeKind,
		ActiveTab:    activeTab,
		MoreSubPage:  m.moreSubPage,
		SafeTop:      safeTop,
		SafeBottom:   safeBottom,
		SafeLeft:     safeLeft,
		SafeRight:    safeRight,
		ViewportW:    vw,
		ViewportH:    vh,
	}

	var hasSeededSessions bool
	m.store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.Connected = st.Connected
		snap.ConnectionError = st.ConnectionError
		snap.ActiveSessionKey = st.ActiveSessionKey
		hasSeededSessions = len(st.Sessions) > 0

		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			snap.Session = sess
			snap.HasSession = true
			snap.Agent = st.Agents[sess.AgentID]
			snap.ProjectID = strings.TrimSpace(sess.ProjectID)
			snap.ProjectName = strings.TrimSpace(sess.ProjectName)
			if snap.ProjectName == "" {
				for _, pr := range st.Projects {
					if (sess.ProjectID != "" && (pr.ProjectID == sess.ProjectID || pr.ID == sess.ProjectID)) ||
						(sess.Workspace != "" && strings.EqualFold(strings.TrimRight(strings.ReplaceAll(pr.Workspace, `\`, "/"), "/"), strings.TrimRight(strings.ReplaceAll(sess.Workspace, `\`, "/"), "/"))) {
						snap.Project = pr
						snap.ProjectName = strings.TrimSpace(pr.ProjectName)
						if snap.ProjectID == "" {
							snap.ProjectID = pr.ProjectID
						}
						break
					}
				}
			} else {
				for _, pr := range st.Projects {
					if (sess.ProjectID != "" && (pr.ProjectID == sess.ProjectID || pr.ID == sess.ProjectID)) ||
						(sess.Workspace != "" && strings.EqualFold(strings.TrimRight(strings.ReplaceAll(pr.Workspace, `\`, "/"), "/"), strings.TrimRight(strings.ReplaceAll(sess.Workspace, `\`, "/"), "/"))) {
						snap.Project = pr
						break
					}
				}
			}
			if snap.ProjectName == "" && strings.TrimSpace(sess.Workspace) != "" {
				cleanWS := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(sess.Workspace), `\`, "/"), "/")
				if idx := strings.LastIndex(cleanWS, "/"); idx >= 0 && idx+1 < len(cleanWS) {
					snap.ProjectName = cleanWS[idx+1:]
				} else {
					snap.ProjectName = cleanWS
				}
			}
			snap.DraftScope, snap.DraftLabel, _ = state.ResolveProjectDraftShelf(snap.Session, snap.Project, snap.Agent)
		}
		if st.Drafts != nil {
			scope := snap.DraftScope
			if scope == "" {
				scope = state.ScopeForProject(snap.ProjectID)
			}
			snap.Drafts = st.Drafts.List(scope)
			snap.DraftCount = len(snap.Drafts)
		}
		if msgs := st.Messages[st.ActiveSessionKey]; len(msgs) > 0 {
			snap.Messages = append([]api.Message(nil), msgs...)
		}
		snap.MessagesLoading = st.MessagesLoading[st.ActiveSessionKey]
		snap.MessagesLoaded = st.MessagesLoaded[st.ActiveSessionKey]
		snap.NextCursor = st.MessageNextCursor[st.ActiveSessionKey]
		snap.IsPinned = st.SessionPins[st.ActiveSessionKey]
		if cmds := st.Commands[st.ActiveSessionKey]; len(cmds) > 0 {
			snap.Commands = append([]api.Command(nil), cmds...)
			for _, cmd := range cmds {
				if cmd.State == "queued" {
					snap.QueuedCommands = append(snap.QueuedCommands, cmd)
				}
			}
		}
		snap.OfficeMode = m.officeMode
		snap.OledDark = m.oledDark
		snap.ThemeMode = m.themeMode
		if snap.ThemeMode == "" {
			snap.ThemeMode = "auto"
		}
		snap.NotificationsEnabled = m.notificationsEnabled
		if len(st.Agents) > 0 {
			ags := make([]api.Agent, 0, len(st.Agents))
			for _, ag := range st.Agents {
				ags = append(ags, ag)
			}
			sort.Slice(ags, func(i, j int) bool { return ags[i].ID < ags[j].ID })
			snap.Agents = ags
		}
		if steps := st.ProcessSteps[st.ActiveSessionKey]; len(steps) > 0 {
			snap.ProcessSteps = append([]state.ProcessStep(nil), steps...)
		}

		// Collect approvals deterministically (pending first, active session prioritized).
		if len(st.Approvals) > 0 {
			aps := make([]api.Approval, 0, len(st.Approvals))
			for _, ap := range st.Approvals {
				if ap.State == "pending" {
					snap.PendingApprovals++
				}
				aps = append(aps, ap)
			}
			sort.Slice(aps, func(i, j int) bool {
				pi := aps[i].State == "pending"
				pj := aps[j].State == "pending"
				if pi != pj {
					return pi
				}
				ai := api.ScopeKey(aps[i].AgentID, aps[i].SessionID) == st.ActiveSessionKey
				aj := api.ScopeKey(aps[j].AgentID, aps[j].SessionID) == st.ActiveSessionKey
				if ai != aj {
					return ai
				}
				return aps[i].ID < aps[j].ID
			})
			snap.Approvals = aps
		}

		for _, u := range st.UnreadSessions {
			if u {
				snap.UnreadCount++
			}
		}

		snap.Usage = st.UsageBySession[st.ActiveSessionKey]
		snap.Composer = st.Composer
		snap.Composer.Attachments = append([]state.ComposerAttachment(nil), st.Composer.Attachments...)
		snap.Composer.ModelChoices = append([]api.ModelChoice(nil), st.Composer.ModelChoices...)
		snap.Composer.ModelGroups = append([]state.ModelGroup(nil), st.Composer.ModelGroups...)
		snap.ApprovalMode = mobNormalizeApprovalMode(firstNonEmpty(st.Composer.ApprovalMode, snap.Session.SelectedApprovalMode))
		if apKey == st.ActiveSessionKey {
			snap.ApprovalModeLoaded = apLoaded
			snap.ApprovalModeLoading = apLoading
			snap.ApprovalModeSaving = apSaving
			snap.ApprovalModeErr = apErr
		}
		if snap.ApprovalMode != "" {
			snap.ApprovalModeLoaded = true
		}
		snap.NoosphereGlance = st.Noosphere.Glance
		snap.NoosphereOverview = st.Noosphere.Overview
		if st.Noosphere.Concierge != nil {
			cp := *st.Noosphere.Concierge
			snap.NoosphereConcierge = &cp
		}
		snap.NoosphereChatActive = st.Noosphere.ChatHomeActive
		snap.NoosphereActiveRealmID = st.Noosphere.ActiveRealmID
		snap.LightboxOpen = st.Lightbox.Open && len(st.Lightbox.Images) > 0

		pendingNoo := st.Noosphere.Glance.PendingCount
		if st.Noosphere.Overview != nil {
			ov := st.Noosphere.Overview
			ovPending := max(ov.Stats.PendingProposals, ov.Stats.PendingCount) + ov.Stats.PendingPreFlightCount
			if ovPending == 0 {
				for _, prop := range ov.Proposals {
					if prop.Status == "" || prop.Status == "pending" {
						ovPending++
					}
				}
				for _, pf := range ov.PreFlightPacks {
					if pf.Status == "" || pf.Status == "pending" {
						ovPending++
					}
				}
			}
			if ovPending > pendingNoo {
				pendingNoo = ovPending
			}
		}
		snap.PendingNoosphere = pendingNoo

		pendingInbox := st.PendingInboxCount
		if inboxLoaded {
			openCnt := 0
			for _, t := range todosCopy {
				if t.Status != "done" {
					openCnt++
				}
			}
			for _, a := range meetCopy {
				if a.Status != "done" && a.Status != "completed" {
					openCnt++
				}
			}
			pendingInbox = openCnt
		}
		snap.PendingInboxCount = pendingInbox + snap.PendingApprovals

		if len(st.Toasts) > 0 {
			snap.Toasts = append([]state.Toast(nil), st.Toasts...)
		}
	})

	m.snapCacheValid = true
	m.snapCacheKey = cacheKey
	m.cachedSnap = snap
	m.cachedHasSeeded = hasSeededSessions
	return snap, hasSeededSessions
}

// View renders the complete iOS Native Braun ET66 mobile interface into c.
func (m *MobileApp) View(c *ui.Context) {
	// Capture fallback invalidator for headless ui.NewTester frames.
	svc := c.Services()
	m.mu.Lock()
	if m.fallbackInvalFn == nil {
		m.fallbackInvalFn = svc.Invalidate
	}
	cl := m.client
	cfg := m.cfg
	lb := m.lightbox
	pendingAID := m.pendingSelectAgentID
	pendingSID := m.pendingSelectSessionID
	m.pendingSelectAgentID = ""
	m.pendingSelectSessionID = ""
	pendingCloseWeb := m.pendingCloseWebOverlay
	pendingTab := m.pendingSwitchTab
	m.pendingCloseWebOverlay = false
	m.pendingSwitchTab = ""
	m.mu.Unlock()

	if pendingCloseWeb {
		m.CloseWebOverlay()
	}
	if pendingTab != "" {
		m.SetTab(pendingTab)
	}
	if pendingAID != "" && pendingSID != "" {
		m.selectSession(pendingAID, pendingSID)
	}

	snap, hasSeededSessions := m.captureSnapshot(c)
	p := theme.For(snap.Dark)
	if snap.Dark && snap.OledDark {
		p.CanvasBg = ui.Hex("#000000")
		p.SidebarBg = ui.Hex("#08090B")
		p.CardBg = ui.Hex("#111317")
		p.CardActive = ui.Hex("#16191F")
	}
	c.SetTheme(theme.UITheme(snap.Dark))

	hasEndpoint := false
	if cl != nil {
		base, _ := cl.Endpoint()
		hasEndpoint = strings.TrimSpace(base) != ""
	}
	if m.setupOpen || (!hasEndpoint && cfg.ActiveURL == "" && cfg.LANURL == "" && cfg.WANURL == "" && !hasSeededSessions) {
		m.renderSetupView(c, p, &snap)
		m.renderMobileToasts(c, p, &snap)
		return
	}

	if m.WebOverlayOpen() {
		m.renderWebOverlayView(c, p, &snap)
		m.renderMobileToasts(c, p, &snap)
		return
	}

	if m.FilePreviewOpen() {
		m.renderFilePreviewView(c, p, &snap)
		m.renderMobileToasts(c, p, &snap)
		return
	}

	// Main full-screen high-density iOS column (1:1 MobileWorkspace.tsx):
	// Single compact Top Header Bar + Full-Height Content (NO bottom tab bar -> +180px reading room!).
	// Note: MyGo's window root already applies SafeArea() padding, so the root column starts
	// right below Dynamic Island and ends right above the Home Indicator / software keyboard.
	ui.Column(c.Key("mobile-shell-root")).
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			m.renderTopNavBar(c, p, &snap)

			mainBox := ui.Box(c.Key("mobile-main-content")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				MinWidth(0)
			// While the Session Drawer or modal overlays are open, freeze the still background
			// screen into a single GPU-cached layer so scrolling the drawer never repaints the
			// entire Markdown chat stream underneath on every 120Hz frame!
			if m.drawerOpen || m.edgeDragOffset.X > 4 {
				mainBox.Cache()
			}
			mainBox.Children(func() {
				switch snap.ActiveTab {
				case TabNoosphere:
					m.renderNoosphereTab(c, p, &snap)
				case TabInbox:
					m.renderInboxTab(c, p, &snap)
				case TabMore:
					m.renderMoreTab(c, p, &snap)
				default:
					m.renderChatTab(c, p, &snap)
				}

				// Dedicated native iOS left-edge swipe-to-open-drawer handle on non-chat tabs
				// (TabChat mounts a 28pt left-bezel handle inside mob-chat-stream-host so it
				// never intercepts the bottom-left composer '+' button or center thumb scrolling).
				if snap.ActiveTab != TabChat && !m.hasAnyOverlayOpen() {
					m.renderLeftEdgeDrawerHandle(c, &snap, 18)
				}
			})
		})

	// Overlays (strict z-order, zero layout shift)
	m.renderSessionDrawer(c, p, &snap)
	m.renderGlobalOverflowMenu(c, p, &snap)
	m.renderSessionOverflowMenu(c, p, &snap)
	m.renderChatSheets(c, p, &snap)
	m.renderSessionDetailSheets(c, p, &snap)
	if m.shareModal != nil {
		m.shareModal.View(c, p, true)
	}
	if lb != nil {
		lb.View(c)
	}
	m.renderMobileToasts(c, p, &snap)
}

func (m *MobileApp) drawerWidthFor(snap *mobileSnap) float32 {
	vw := snap.ViewportW
	if vw <= 0 {
		vw = 390
	}
	w := min(vw*0.82, 320)
	if w < 240 {
		w = 240
	}
	return w
}

func (m *MobileApp) renderLeftEdgeDrawerHandle(c *ui.Context, snap *mobileSnap, width float32) {
	if width <= 0 {
		width = 24
	}
	drawerW := m.drawerWidthFor(snap)
	edge := ui.Box(c.Key("mob-left-edge-swipe")).
		Absolute().
		Left(0).Top(0).Bottom(0).
		Width(width)
	bounds := ui.Rect{X: 0, W: drawerW}
	edge.Draggable(&m.edgeDragOffset, ui.DraggableOptions{
		Axis:   ui.Horizontal,
		Bounds: &bounds,
		Rigid:  true,
		Snap:   ui.Nearest(ui.Point{}, ui.Point{X: drawerW}),
	})
	if m.edgeDragOffset.X >= 48 || (!edge.Dragging() && m.edgeDragOffset.X >= drawerW*0.35) {
		m.triggerHaptic()
		m.OpenDrawer()
	}
}

func (m *MobileApp) renderTopNavBar(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	// Extend bar background seamlessly behind the iOS status bar without adding double safe-area gap:
	// MyGo's root already insets content by SafeTop, so negative top margin + matching top padding
	// consumes exactly 44px of vertical layout height while filling y=[0..SafeTop+44]!
	barBg := p.CanvasBg
	if p.Dark {
		barBg = p.SidebarBg
	}
	bar := ui.Row(c.Key("mobile-top-nav")).
		FillWidth().
		Height(44+snap.SafeTop).
		Padding(snap.SafeTop, 6, 0, 8).
		Gap(2).
		AlignItems(ui.Center).
		Background(barBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0)
	if snap.SafeTop > 0 {
		bar.Margin(-snap.SafeTop, 0, 0, 0)
	}

	bar.Children(func() {
		// When viewing a More sub-page (Accounts / Analytics / Meetings / Bots), show compact Back + Title.
		if snap.ActiveTab == TabMore && snap.MoreSubPage != "" {
			backBtn := ui.ButtonBase(c.Key("mobile-more-back")).
				Height(34).
				Padding(0, 6).
				Gap(3).
				Radius(8).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("返回").
				Shrink(0)
			if backBtn.Pressed() || backBtn.Hovered() {
				backBtn.Background(p.CardHover)
			}
			backBtn.Children(func() {
				mobSVGIcon(c, "chevron-left", 16, p.Orange)
				ui.Text(c, "返回").FontSize(13.5).FontWeight(620).TextColor(p.Orange).SingleLine()
			})
			if backBtn.Clicked() {
				m.triggerHaptic()
				m.moreSubPage = ""
				m.Invalidate()
			}
			ui.Text(c, moreSubPageTitle(snap.MoreSubPage)).
				FontSize(15).
				FontWeight(700).
				TextColor(p.Ink).
				Grow(1).
				MinWidth(0).
				SingleLine().
				Ellipsis("…")
			return
		}

		// Left cluster: Drawer button + Project/Brand title + Live status dot (1:1 MobileWorkspace.tsx .m-brand)
		drawerBtn := ui.ButtonBase(c.Key("mobile-nav-drawer-btn")).
			Size(34, 34).
			Radius(9).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			Label("打开会话抽屉").
			Shrink(0)
		if drawerBtn.Pressed() || drawerBtn.Hovered() {
			drawerBtn.Background(p.CardHover)
		}
		drawerBtn.Children(func() {
			mobSkeuoIcon(c, "chat", "chat", 20, p.Ink)
			if snap.UnreadCount > 0 {
				ui.Box(c).
					Absolute().
					Top(4).Right(4).
					Size(8, 8).
					Radius(4).
					Background(p.Blue).
					Border(1.5, barBg)
			}
		})
		if drawerBtn.Clicked() {
			m.triggerHaptic()
			m.OpenDrawer()
		}

		brandTitle := "星序"
		switch snap.ActiveTab {
		case TabNoosphere:
			brandTitle = "识海"
		case TabInbox:
			brandTitle = "待办"
		case TabMore:
			brandTitle = "工作台"
		default:
			if mobIsNoosphereChat(snap) {
				brandTitle = "识海 · " + m.mobNoosphereRealmLabel(snap, m.mobActiveNoosphereRealmID(snap))
			} else if snap.ProjectName != "" {
				brandTitle = snap.ProjectName
			}
		}

		dotCol := p.Emerald
		if !snap.Connected && snap.ConnectionError != "" {
			dotCol = p.Red
		} else if !snap.Connected {
			dotCol = p.Amber
		}

		brandBtn := ui.ButtonBase(c.Key("mobile-nav-brand-btn")).
			Grow(1).
			MinWidth(0).
			Height(34).
			Padding(0, 4).
			Gap(6).
			Radius(8).
			AlignItems(ui.Center).
			Justify(ui.Start).
			Cursor(ui.CursorPointer).
			Label(brandTitle)
		if brandBtn.Pressed() || brandBtn.Hovered() {
			brandBtn.Background(p.CardHover)
		}
		brandBtn.Children(func() {
			ui.Text(c, brandTitle).
				FontSize(15).
				FontWeight(700).
				TextColor(p.Ink).
				SingleLine().
				Ellipsis("…").
				Shrink(1).
				MinWidth(0)
			theme.StatusDot(c, dotCol, 7)
		})
		if brandBtn.Clicked() {
			m.triggerHaptic()
			m.OpenDrawer()
		}

		// Right action cluster (1:1 MobileWorkspace.tsx .m-header-actions):
		// [对话 (when off chat)] [识海] [工作台/更多] [待办 + badge] [群聊] [+] [⋮]
		if snap.ActiveTab != TabChat {
			retBtn := ui.ButtonBase(c.Key("mobile-nav-return-chat")).
				Height(28).
				Padding(0, 8).
				Gap(4).
				Radius(99).
				Background(p.OrangeSoft).
				Border(1, p.Orange.Alpha(0.35)).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("对话").
				Shrink(0)
			retBtn.Children(func() {
				mobSVGIcon(c, "chat", 13, p.Orange)
				ui.Text(c, "对话").FontSize(11.5).FontWeight(650).TextColor(p.Orange).SingleLine()
			})
			if retBtn.Clicked() {
				m.triggerHaptic()
				m.SetTab(TabChat)
			}
		}

		// 1. Noosphere icon button
		m.renderCompactTopIconBtn(c, p, "mobile-tab-noosphere", "noosphere", "noosphere", "识海", snap.ActiveTab == TabNoosphere, snap.PendingNoosphere, func() {
			if snap.ActiveTab == TabNoosphere {
				m.SetTab(TabChat)
			} else {
				m.SetTab(TabNoosphere)
			}
		})

		// 2. Workspace Navigation Grid icon button (4-squares skeuomorphic icon — 1:1 MobileWorkspace.tsx setSheet('apps'))
		m.renderCompactTopIconBtn(c, p, "mobile-tab-more", "monitor", "layout-dashboard", "工作台导航", m.activeSessionSheet == "apps", 0, func() {
			next := m.activeSessionSheet != "apps"
			m.closeAllMenusAndSheets()
			m.drawerOpen = false
			if next {
				m.activeSessionSheet = "apps"
			}
			m.Invalidate()
		})

		// 3. Inbox / Todos icon button with orange counter badge
		m.renderCompactTopIconBtn(c, p, "mobile-tab-inbox", "inbox", "tasks", "待办", snap.ActiveTab == TabInbox, snap.PendingInboxCount, func() {
			if snap.ActiveTab == TabInbox {
				m.SetTab(TabChat)
			} else {
				m.SetTab(TabInbox)
			}
		})

		// 4. Bots & Groups icon button
		m.renderCompactTopIconBtn(c, p, "mobile-nav-groups-btn", "groups", "orbit", "群聊", snap.ActiveTab == TabMore && snap.MoreSubPage == "bots", 0, func() {
			m.moreSubPage = "bots"
			m.activeTab = TabMore
			m.drawerOpen = false
			m.modelSheetOpen = false
			m.attachSheetOpen = false
			m.Invalidate()
		})

		// 5. "+" New Session button (opens New Session sheet so user can pick ANY project & agent)
		m.renderCompactTopIconBtn(c, p, "mobile-nav-new-btn", "", "plus", "新建会话", m.activeSessionSheet == "new-session", 0, func() {
			m.openNewSessionSheet(nil)
		})

		// 6. Global Overflow / Settings Menu button ("⋮" -> 1:1 MobileWorkspace.tsx global dropdown!)
		m.renderCompactTopIconBtn(c, p, "mobile-nav-overflow-btn", "", "more", "应用设置", m.globalMenuOpen, 0, func() {
			next := !m.globalMenuOpen
			m.closeAllMenusAndSheets()
			m.drawerOpen = false
			m.globalMenuOpen = next
			m.Invalidate()
		})
	})
}

func (m *MobileApp) renderCompactTopIconBtn(c *ui.Context, p theme.Palette, key, skeuoName, svgName, label string, active bool, badge int, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(34, 34).
		Radius(9).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label).
		Shrink(0)
	if active {
		btn.Background(p.OrangeSoft)
	} else if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		icCol := p.Ink
		if active {
			icCol = p.Orange
		}
		if skeuoName != "" {
			mobSkeuoIcon(c, skeuoName, svgName, 19, icCol)
		} else {
			mobSVGIcon(c, svgName, 17, icCol)
		}
		if badge > 0 {
			cntText := fmt.Sprintf("%d", badge)
			if badge > 99 {
				cntText = "99+"
			}
			ui.Box(c).
				Absolute().
				Top(1).Right(0).
				MinWidth(15).Height(15).
				Padding(0, 3.5).
				Radius(8).
				Background(p.Orange).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Children(func() {
					ui.Text(c, cntText).FontSize(9).FontWeight(750).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
		}
	})
	if btn.Clicked() {
		m.triggerHaptic()
		if onClick != nil {
			onClick()
		}
	}
}

func (m *MobileApp) renderMobileToasts(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	if len(snap.Toasts) == 0 {
		return
	}
	c.After(500 * time.Millisecond)

	topOffset := max(snap.SafeTop, 10) + 56
	ui.Overlay(c, func() {
		ui.Column(c.Key("mobile-toasts")).
			Absolute().
			Top(topOffset).
			Left(16).
			Right(16).
			Gap(6).
			AlignItems(ui.Center).
			PassThrough().
			Children(func() {
				for _, t := range snap.Toasts {
					dotCol := p.Blue
					switch t.Kind {
					case state.ToastSuccess:
						dotCol = p.Emerald
					case state.ToastWarning:
						dotCol = p.Amber
					case state.ToastError:
						dotCol = p.Red
					}
					ui.Row(c.Key("m-toast-"+t.ID)).
						Padding(9, 14).
						Gap(8).
						Radius(99).
						Background(p.ToastBg).
						Border(1, p.BorderStrong).
						Shadow(0, 8, 22, -4, ui.RGBA(0, 0, 0, 0.28)).
						AlignItems(ui.Center).
						Children(func() {
							theme.StatusDot(c, dotCol, 7)
							ui.Text(c, t.Message).
								FontSize(12.5).
								FontWeight(550).
								TextColor(p.ToastInk).
								SingleLine().
								Ellipsis("…")
						})
				}
			})
	})
}

func moreSubPageTitle(sub string) string {
	switch sub {
	case "accounts":
		return "账号与配额"
	case "analytics":
		return "用量统计"
	case "meetings":
		return "会议与录音"
	case "bots":
		return "Bot 与群聊"
	case "server":
		return "服务器与线路"
	default:
		return "详情"
	}
}


