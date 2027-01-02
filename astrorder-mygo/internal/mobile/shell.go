package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/biometrics"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/lightbox"
	"astrorder.dev/mygo/internal/features/shareinbox"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type mobChatRowKind uint8

const (
	mobRowLoadMore mobChatRowKind = iota
	mobRowUser
	mobRowAssistant
	mobRowProcessOnly
	mobRowApproval
)

// mobChatRowRef is the lightweight comparable key passed to ui.List so streaming
// deltas update per-row markdown.Stream bindings without remounting rows.
type mobChatRowRef struct {
	Key  string
	Kind mobChatRowKind
}

// MobileApp owns the iOS Native Braun ET66 shell, navigation state, live
// backend lifecycle, smart LAN/WAN route management, and shared feature caches.
type MobileApp struct {
	store      *state.Store
	client     *api.Client
	shareModal *shareinbox.Modal
	lightbox   *lightbox.Overlay
	webHost    *bridge.WebHost

	// MyGo 1.0 domain-scoped local revision hubs (thread-safe via AttachUIContext/Notify).
	uiRev     *state.LocalRev
	voiceRev  *state.LocalRev
	chatUIRev *state.LocalRev
	drawerRev *state.LocalRev
	sheetRev  *state.LocalRev

	mu             sync.RWMutex
	win            *mygo.Window
	activeCtx      *ui.Context
	cfg            ServerConfig
	routeKind      string // "lan" | "wan" | "local"
	routeProbeBusy bool
	routeProbeMsg  string
	invalidateFn   func()
	unsubStore     func()
	cancel         context.CancelFunc
	sessionLoadSeq atomic.Uint64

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
	drawerPanelOffsetSig       *ui.Signal[ui.Point]
	edgeDragOffsetSig          *ui.Signal[ui.Point]
	setupOpen                  bool
	moreSubPage                string // "" | "accounts" | "analytics" | "meetings" | "bots" | "server"
	modelSheetOpen             bool
	attachSheetOpen            bool
	globalMenuOpen             bool
	sessionMenuOpen            bool
	activeSessionSheet         string // "" | "apps" | "ai-wizard" | "plugins" | "qr-login" | "kernels" | "connections" | "gateway" | "outline" | "expanded-editor" | "status" | "swarm" | "schedules" | "tasks" | "goal" | "workbench" | "checkpoints" | "blackboard" | "browser" | "rename" | "handoff" | "draft-shelf" | "new-session" | "new-noosphere-session"
	renameDraftSig             *ui.Signal[string]
	goalDraftSig               *ui.Signal[string]
	goalObjective              string
	goalStatus                 string
	wbTab                      string // "git" | "files"
	bbKeyDraftSig              *ui.Signal[string]
	bbValDraftSig              *ui.Signal[string]
	qrInputDraftSig            *ui.Signal[string]
	themeMode                  string // "auto" | "light" | "dark"
	notificationsEnabled       bool
	notificationsSig           *ui.Signal[bool]
	officeMode                 bool
	officeModeSig              *ui.Signal[bool]
	oledDark                   bool
	oledDarkSig                *ui.Signal[bool]
	voiceHolding               bool
	voiceStatus                string
	voiceTranscript            string
	voiceLevel                 float32
	voiceHoldDown              bool
	voiceHoldActive            bool
	voiceHoldMovedFar          bool
	voiceHoldOrigin            string // "capture" | "bar" | "toggle"
	voiceHoldZone              string // "draft" | "cancel" | "edit"
	voiceHoldStartX            float32
	voiceHoldStartY            float32
	voiceHoldSplitX            float32
	voiceHoldOriginX           float32
	voiceHoldOriginY           float32
	voiceHoldWellW             float32
	voiceHoldTimer             *time.Timer
	voiceHoldDelay             time.Duration
	voiceHoldGen               uint64
	voiceSessionGen            uint64
	voiceSubmitOnDone          bool
	voiceTargetSnap            *mobileSnap
	voiceCtrl                  *mobileVoiceStreamController
	focusComposerNextFrame     bool
	composerInput              string
	composerInputSig           *ui.Signal[string]
	composerFocusedSig         *ui.Signal[bool]
	lastSyncedStoreInput       string
	composerTA                 *ui.TextAreaElement
	voiceCaptureEl             ui.Element
	voiceBarEl                 ui.Element
	voiceToggleEl              ui.Element
	drawerSearchSig            *ui.Signal[string]
	setupLANSig                *ui.Signal[string]
	setupWANSig                *ui.Signal[string]
	setupTokenSig              *ui.Signal[string]
	setupVoiceKeepAliveSig     *ui.Signal[bool]
	setupBiometricLockSig      *ui.Signal[bool]
	setupInit                  bool
	todoDraftSig               *ui.Signal[string]
	inboxFilter                string // "all" | "today" | "personal" | "meetings" | "approvals"
	noosphereRealmID           string
	chatListEl                 *ui.ListElement[mobChatRowRef, string]
	chatPullRefreshingSig      *ui.Signal[bool]
	chatPullBusy               atomic.Bool
	mdOpts                     markdown.Options
	mdPreviewOpts              markdown.Options
	mdDark                     bool
	mdOled                     bool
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

	// Older-messages pagination guard + exponential backoff
	loadingOlderMu     sync.Mutex
	loadingOlder       bool
	loadingOlderCursor string
	olderFailCursor    string
	olderFailCount     int
	olderRetryNotAfter time.Time

	// Route readiness & network change re-probe state (guarded by mu)
	routeReady            bool
	netDebounceTimer      *time.Timer
	lastNetProbeAt        time.Time
	consecutiveWSFailures atomic.Int32

	// Native biometric lock gate & capability hooks (guarded by mu)
	biometricsChecked        bool
	biometricsKind           biometrics.Kind
	biometricLocked          bool
	biometricAuthenticating  bool
	biometricErr             string
	biometricLockRev         uint64
	biometricsAvailableFn    func(context.Context) (biometrics.Kind, error)
	biometricsAuthenticateFn func(context.Context, string) error

	// Native system notifications throttle & test hooks (guarded by mu)
	notificationsSupportedFn func() bool
	showNotificationFn       func(mygo.NotificationOptions)
	lastNotifAt              map[string]time.Time
	lastNotifApprovalIDs     map[string]bool

	// Approval submission dedup (guarded by approvalBusyMu)
	approvalBusyMu     sync.Mutex
	approvalSubmitting map[string]bool

	// Codex synchronous requestUserInput & async msg.Questions forms (guarded by userInputMu)
	userInputMu        sync.RWMutex
	syncUserInputForms map[string]*mobSyncUserInputFormState
	asyncQuestionForms map[string]*mobAsyncQuestionFormState

	// Unread message badge while scrolled away from bottom of chat list (UI thread)
	chatAwayUnreadSig    *ui.Signal[int]
	chatLastAtEndCount   int
	chatLastAtEndSessKey string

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
	newSessWorkspaceSig   *ui.Signal[string]
	newSessWorkspaceEdit  bool
	newSessProjPickerOpen bool
	newSessConnID         string
	newSessAgentID        string
	newSessTitleSig       *ui.Signal[string]
	newSessApprovalMode   string // "" (default) | "manual" | "auto" | "full_access"
	newSessSearchSig      *ui.Signal[string]
	newSessBusy           bool
	newSessErr            string
	newSessRev            uint64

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
	pendingScrollToEnd     atomic.Bool
	pendingVoiceEditText   string
	pendingVoiceEditReady  bool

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

type mobSyncUserInputOption struct {
	Label       string
	Description string
}

type mobSyncUserInputQuestion struct {
	ID       string
	Header   string
	Question string
	IsOther  bool
	IsSecret bool
	Options  []mobSyncUserInputOption
}

type mobSyncUserInputFormState struct {
	Choices          map[string]string
	CustomValues     map[string]string
	CustomSigs       map[string]*ui.Signal[string]
	Busy             bool
	Sent             bool
	Skipped          bool
	Error            string
	SubmittedSummary map[string]string
	SubmissionID     string
	SubmittedSkip    bool
	SubmittedAnswers map[string]api.UserInputAnswer
}

type mobAsyncQuestionFormState struct {
	SingleValues map[int]string
	MultiValues  map[int][]string
	CustomValues map[int]string
	CustomSigs   map[int]*ui.Signal[string]
	Busy         bool
	Error        string
	Sent         bool
	SentText     string
	PriorFailed  bool
	SubmittedID  string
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
	StoreVersion           uint64
	Dark                   bool
	Connected              bool
	ConnectionError        string
	RouteKind              string
	ActiveTab              string
	MoreSubPage            string
	ActiveSessionKey       string
	Session                api.Session
	HasSession             bool
	ProjectName            string
	ProjectID              string
	Project                api.Project
	DraftScope             string
	DraftLabel             string
	Drafts                 []state.DraftItem
	Agent                  api.Agent
	Agents                 []api.Agent
	Messages               []api.Message
	MessagesLoading        bool
	MessagesLoaded         bool
	NextCursor             string
	IsPinned               bool
	Commands               []api.Command
	QueuedCommands         []api.Command
	ProcessSteps           []state.ProcessStep
	Approvals              []api.Approval
	PendingApprovals       int
	PendingInboxCount      int
	PendingNoosphere       int
	UnreadCount            int
	DraftCount             int
	OfficeMode             bool
	OledDark               bool
	ThemeMode              string
	NotificationsEnabled   bool
	Usage                  api.SessionUsage
	Composer               state.ComposerState
	ApprovalMode           string
	ApprovalModeLoaded     bool
	ApprovalModeLoading    bool
	ApprovalModeSaving     bool
	ApprovalModeErr        string
	NoosphereGlance        api.NoosphereGlance
	NoosphereOverview      *api.NoosphereOverview
	NoosphereConcierge     *api.ConciergeLiveState
	NoosphereChatActive    bool
	NoosphereActiveRealmID string
	LightboxOpen           bool
	Toasts                 []state.Toast
	SafeTop                float32
	SafeBottom             float32
	SafeLeft               float32
	SafeRight              float32
	ViewportW              float32
	ViewportH              float32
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

	themeMode := normalizeMobileThemeMode(norm.ThemeMode)
	if themeMode == "" {
		themeMode = "auto"
	}
	oledDark := norm.OledDark && themeMode != "light"
	userThemeSet := themeMode == "light" || themeMode == "dark"
	if themeMode == "dark" {
		store.SetDark(true)
	} else if themeMode == "light" {
		store.SetDark(false)
	}

	app := &MobileApp{
		store:                  store,
		client:                 client,
		uiRev:                  state.NewLocalRev(),
		voiceRev:               state.NewLocalRev(),
		chatUIRev:              state.NewLocalRev(),
		drawerRev:              state.NewLocalRev(),
		sheetRev:               state.NewLocalRev(),
		cfg:                    norm,
		routeKind:              inferRouteKind(norm),
		activeTab:              TabChat,
		inboxFilter:            "all",
		themeMode:              themeMode,
		userThemeSet:           userThemeSet,
		oledDark:               oledDark,
		officeMode:             norm.OfficeMode,
		notificationsEnabled:   norm.NotificationsEnabled,
		expandedTimelines:      make(map[string]bool),
		drawerExpandedProjects: make(map[string]bool),
		agyQuotas:              make(map[string]*api.AgyQuota),
		imgCache:               make(map[string]*ui.Bitmap),
		imgBytes:               make(map[string][]byte),
		imgFetching:            make(map[string]bool),
		imgFailed:              make(map[string]bool),
		attUploads:             make(map[string]*mobPendingUpload),
		lastNotifAt:            make(map[string]time.Time),
		lastNotifApprovalIDs:   make(map[string]bool),
		approvalSubmitting:     make(map[string]bool),
		syncUserInputForms:     make(map[string]*mobSyncUserInputFormState),
		asyncQuestionForms:     make(map[string]*mobAsyncQuestionFormState),
		drawerPanelOffsetSig:   ui.NewSignal(ui.Point{}).OwnedWrite(),
		edgeDragOffsetSig:      ui.NewSignal(ui.Point{}).OwnedWrite(),
		renameDraftSig:         ui.NewSignal("").OwnedWrite(),
		goalDraftSig:           ui.NewSignal("").OwnedWrite(),
		bbKeyDraftSig:          ui.NewSignal("").OwnedWrite(),
		bbValDraftSig:          ui.NewSignal("").OwnedWrite(),
		qrInputDraftSig:        ui.NewSignal("").OwnedWrite(),
		notificationsSig:       ui.NewSignal(norm.NotificationsEnabled).OwnedWrite(),
		officeModeSig:          ui.NewSignal(norm.OfficeMode).OwnedWrite(),
		oledDarkSig:            ui.NewSignal(oledDark).OwnedWrite(),
		composerInputSig:       ui.NewSignal("").OwnedWrite(),
		composerFocusedSig:     ui.NewSignal(false).OwnedWrite(),
		drawerSearchSig:        ui.NewSignal("").OwnedWrite(),
		setupLANSig:            ui.NewSignal("").OwnedWrite(),
		setupWANSig:            ui.NewSignal("").OwnedWrite(),
		setupTokenSig:          ui.NewSignal("").OwnedWrite(),
		setupVoiceKeepAliveSig: ui.NewSignal(norm.VoiceKeepAlive).OwnedWrite(),
		setupBiometricLockSig:  ui.NewSignal(norm.BiometricLock).OwnedWrite(),
		todoDraftSig:           ui.NewSignal("").OwnedWrite(),
		chatPullRefreshingSig:  ui.NewSignal(false).OwnedWrite(),
		chatAwayUnreadSig:      ui.NewSignal(0).OwnedWrite(),
		newSessWorkspaceSig:    ui.NewSignal("").OwnedWrite(),
		newSessTitleSig:        ui.NewSignal("").OwnedWrite(),
		newSessSearchSig:       ui.NewSignal("").OwnedWrite(),
	}
	app.lightbox = lightbox.New(store, client)
	app.webHost = bridge.NewWebHost()
	app.syncWebHostAuth(firstNonEmpty(norm.ActiveURL, norm.LANURL, norm.WANURL), norm.Token)
	app.webHost.SetOnCloseRequest(func() {
		app.mu.Lock()
		app.pendingCloseWebOverlay = true
		app.mu.Unlock()
		app.scheduleFlushPendingUI()
	})
	app.webHost.SetOnOpenNoosphere(func(_ string) {
		app.mu.Lock()
		app.pendingCloseWebOverlay = true
		app.pendingSwitchTab = TabNoosphere
		app.mu.Unlock()
		app.scheduleFlushPendingUI()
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
		app.mu.RLock()
		fn := app.invalidateFn
		app.mu.RUnlock()
		if fn != nil {
			fn()
		}
	})
	// Pre-hydrate last active session from local disk transcript cache immediately so
	// warm launches paint the last transcript in <5ms before network even connects.
	var lastKey string
	store.Read(func(st *state.State) {
		if st.ActiveSessionKey == "" {
			lastKey = strings.TrimSpace(st.LastActiveSessionKey)
		}
	})
	if aid, sid, ok := strings.Cut(lastKey, "::"); ok && aid != "" && sid != "" {
		if store.HasCachedMessages(aid, sid) {
			store.SetActiveSession(aid, sid)
			store.HydrateCachedMessages(aid, sid)
		}
	}

	// Restore any pending iOS external shares persisted before server setup or cold-start probe.
	if persisted := loadPendingSharesFromDisk(); len(persisted) > 0 {
		for _, entry := range persisted {
			switch entry.Kind {
			case "file":
				app.pendingShareFiles = append(app.pendingShareFiles, entry.FilePath)
			case "text":
				app.pendingShareTexts = append(app.pendingShareTexts, [3]string{entry.Title, entry.Text, entry.URL})
			}
		}
		pruneStalePendingShareFiles(persisted, 24*time.Hour)
	} else {
		pruneStalePendingShareFiles(nil, 24*time.Hour)
	}

	// Engage biometric lock immediately on iOS cold start if enabled so zero private UI flashes.
	if norm.BiometricLock && runtime.GOOS == "ios" {
		app.biometricLocked = true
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

// Invalidate notifies mounted reactive UI subtrees and triggers any attached window invalidator.
// Safe to call from both the UI thread and background goroutines.
func (m *MobileApp) Invalidate() {
	m.uiRev.Notify()
	m.voiceRev.Notify()
	m.chatUIRev.Notify()
	m.drawerRev.Notify()
	m.sheetRev.Notify()
	m.mu.RLock()
	fn := m.invalidateFn
	m.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (m *MobileApp) invalidate() {
	m.Invalidate()
}

func (m *MobileApp) notifyUI()     { m.uiRev.Notify() }
func (m *MobileApp) notifyVoice()  { m.voiceRev.Notify(); m.chatUIRev.Notify() }
func (m *MobileApp) notifyChatUI() { m.chatUIRev.Notify() }
func (m *MobileApp) notifyDrawer() { m.drawerRev.Notify(); m.uiRev.Notify() }
func (m *MobileApp) notifySheet()  { m.sheetRev.Notify(); m.uiRev.Notify() }

func (m *MobileApp) currentCtx() *ui.Context {
	m.mu.RLock()
	c := m.activeCtx
	m.mu.RUnlock()
	return c
}

var mobileHeadlessUIMu sync.Mutex

// postUI runs fn on the UI thread via c.Post when mounted, or executes fn serialized when no UI context is mounted.
func (m *MobileApp) postUI(fn func()) {
	if fn == nil {
		return
	}
	if c := m.currentCtx(); c != nil {
		c.Post(fn)
		return
	}
	mobileHeadlessUIMu.Lock()
	defer mobileHeadlessUIMu.Unlock()
	fn()
}

func (m *MobileApp) scheduleFlushPendingUI() {
	m.uiRev.Notify()
	if c := m.currentCtx(); c != nil {
		c.Post(m.flushPendingUIActions)
	}
}

func (m *MobileApp) composerText() string {
	if m.composerInputSig != nil {
		return m.composerInputSig.Peek()
	}
	return m.composerInput
}

// setComposerText updates both the reactive TextArea signal and legacy composerInput mirror on the UI thread.
func (m *MobileApp) setComposerText(next string) {
	m.composerInput = next
	if m.composerInputSig != nil {
		m.composerInputSig.Set(next)
	}
	m.chatUIRev.Notify()
}

func (m *MobileApp) syncComposerMirrorFromField() {
	if m.composerInputSig != nil && m.composerInputSig.Peek() != m.composerInput {
		m.composerInputSig.Set(m.composerInput)
	}
}

func (m *MobileApp) focusComposer() {
	if m.composerTA != nil && m.composerTA.Valid() {
		m.focusComposerNextFrame = false
		m.composerTA.Focus()
		return
	}
	m.focusComposerNextFrame = true
	m.chatUIRev.Notify()
}

func (m *MobileApp) scrollChatToEnd() {
	if m.chatListEl != nil && m.chatListEl.Valid() {
		m.pendingScrollToEnd.Store(false)
		m.chatListEl.ScrollToEnd()
		return
	}
	m.pendingScrollToEnd.Store(true)
	m.chatUIRev.Notify()
}

func (m *MobileApp) scrollChatToRowIndex(rowIdx int) {
	if m.chatListEl != nil && m.chatListEl.Valid() && rowIdx >= 0 {
		m.chatListEl.ScrollTo(rowIdx, style.Start)
	}
}

// IsSameOriginServerURL reports whether rawURL shares the same scheme and host
// as any configured/active Astrorder server endpoint.
func (m *MobileApp) IsSameOriginServerURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if u.Scheme == "" && u.Host == "" {
		return strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//")
	}
	if u.Host == "" {
		return false
	}
	var candidates []string
	if cl := m.Client(); cl != nil {
		if base, _ := cl.Endpoint(); strings.TrimSpace(base) != "" {
			candidates = append(candidates, base)
		}
	}
	m.mu.RLock()
	candidates = append(candidates, m.cfg.ActiveURL, m.cfg.LANURL, m.cfg.WANURL)
	m.mu.RUnlock()
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		cu, err := url.Parse(cand)
		if err != nil || cu.Host == "" {
			continue
		}
		if strings.EqualFold(u.Scheme, cu.Scheme) && strings.EqualFold(u.Host, cu.Host) {
			return true
		}
	}
	return false
}

// ResolveSafeExternalURL resolves a relative Astrorder path or external URL for
// external browser opening WITHOUT ever appending plaintext ?token= credentials.
func (m *MobileApp) ResolveSafeExternalURL(rawPath string) string {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	if u.Scheme != "" {
		lowScheme := strings.ToLower(u.Scheme)
		if lowScheme == "javascript" || lowScheme == "data" || lowScheme == "vbscript" {
			return ""
		}
		return m.stripSecretTokenFromURL(u)
	}
	var base string
	if cl := m.Client(); cl != nil {
		base, _ = cl.Endpoint()
	}
	if strings.TrimSpace(base) == "" {
		m.mu.RLock()
		base = firstNonEmpty(m.cfg.ActiveURL, m.cfg.LANURL, m.cfg.WANURL)
		m.mu.RUnlock()
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	pathPart := m.stripSecretTokenFromURL(u)
	if base == "" {
		return pathPart
	}
	if !strings.HasPrefix(pathPart, "/") {
		pathPart = "/" + pathPart
	}
	return base + pathPart
}

func (m *MobileApp) activeSecretToken() string {
	var tok string
	if cl := m.Client(); cl != nil {
		_, tok = cl.Endpoint()
	}
	if strings.TrimSpace(tok) == "" {
		m.mu.RLock()
		tok = m.cfg.Token
		m.mu.RUnlock()
	}
	return strings.TrimSpace(tok)
}

func (m *MobileApp) stripSecretTokenFromURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	if cp.RawQuery != "" {
		q := cp.Query()
		secret := m.activeSecretToken()
		if tokVal := strings.TrimSpace(q.Get("token")); tokVal != "" {
			if (secret != "" && tokVal == secret) || !m.IsSameOriginServerURL(cp.String()) {
				q.Del("token")
			}
		}
		if m.IsSameOriginServerURL(cp.String()) && secret != "" && q.Get("token") == secret {
			q.Del("token")
		}
		cp.RawQuery = q.Encode()
	}
	return cp.String()
}

func (m *MobileApp) openExternalURL(targetURL string) {
	safeURL := m.ResolveSafeExternalURL(targetURL)
	if safeURL == "" {
		return
	}
	c := m.currentCtx()
	if !mygo.App.IsReady() {
		_ = bridge.OpenExternal(safeURL, c)
		return
	}
	go func(u string) {
		_ = bridge.OpenExternal(u, c)
	}(safeURL)
}

// --- Shared Mobile Preferences, Biometrics & Notifications API ---

// SaveMobilePreferences syncs current mobile UI preferences into ServerConfig and persists them to disk.
func (m *MobileApp) SaveMobilePreferences() error {
	m.mu.Lock()
	m.cfg.ThemeMode = normalizeMobileThemeMode(m.themeMode)
	m.cfg.OledDark = m.oledDark && m.cfg.ThemeMode != "light"
	m.cfg.OfficeMode = m.officeMode
	m.cfg.NotificationsEnabled = m.notificationsEnabled
	snapshot := m.cfg
	m.mu.Unlock()
	return SaveServerConfig(snapshot)
}

// SetThemePreference updates themeMode ("auto"|"light"|"dark") and OLED dark preference,
// syncs store.Dark, and persists to disk.
func (m *MobileApp) SetThemePreference(mode string, oled bool) {
	normMode := normalizeMobileThemeMode(mode)
	if normMode == "" {
		normMode = "auto"
	}
	if normMode != "dark" {
		oled = false
	}
	m.themeMode = normMode
	m.oledDark = oled
	if m.oledDarkSig != nil {
		m.postUI(func() { m.oledDarkSig.Set(oled) })
	}
	m.mu.Lock()
	m.userThemeSet = normMode == "light" || normMode == "dark"
	m.cfg.ThemeMode = normMode
	m.cfg.OledDark = oled
	cfgSnap := m.cfg
	m.mu.Unlock()

	if m.store != nil {
		switch normMode {
		case "dark":
			m.store.SetDark(true)
		case "light":
			m.store.SetDark(false)
		default:
			if mygo.App.IsReady() {
				m.store.SetDark(mygo.Theme.IsDark())
			}
		}
	}
	if err := SaveServerConfig(cfgSnap); err != nil {
		m.pushToast("保存主题设置失败："+err.Error(), state.ToastWarning)
	}
	m.Invalidate()
}

// SetDarkMode switches between light and dark theme modes and persists the preference.
func (m *MobileApp) SetDarkMode(dark bool) {
	if dark {
		m.SetThemePreference("dark", m.oledDark)
		return
	}
	m.SetThemePreference("light", false)
}

// SetOfficeMode updates and persists mobile Office Mode preference.
func (m *MobileApp) SetOfficeMode(enabled bool) {
	m.officeMode = enabled
	if m.officeModeSig != nil {
		m.postUI(func() { m.officeModeSig.Set(enabled) })
	}
	m.mu.Lock()
	m.cfg.OfficeMode = enabled
	cfgSnap := m.cfg
	m.mu.Unlock()
	if err := SaveServerConfig(cfgSnap); err != nil {
		m.pushToast("保存办公模式设置失败："+err.Error(), state.ToastWarning)
	}
	m.Invalidate()
}

// NotificationsSupported reports whether native OS notifications are available on this platform.
func (m *MobileApp) NotificationsSupported() bool {
	m.mu.RLock()
	fn := m.notificationsSupportedFn
	m.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	if !mygo.App.IsReady() {
		return runtime.GOOS == "ios" || runtime.GOOS == "android" || runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	}
	return mygo.NotificationsSupported()
}

// SetNotificationsEnabled toggles and persists native system notification delivery.
// On unsupported platforms (e.g. Web WASM), enabling is rejected rather than keeping a fake toggle.
func (m *MobileApp) SetNotificationsEnabled(enabled bool) {
	if enabled && !m.NotificationsSupported() {
		m.notificationsEnabled = false
		if m.notificationsSig != nil {
			m.postUI(func() { m.notificationsSig.Set(false) })
		}
		m.pushToast("当前平台暂不支持原生系统通知", state.ToastWarning)
		m.Invalidate()
		return
	}
	m.notificationsEnabled = enabled
	if m.notificationsSig != nil {
		m.postUI(func() { m.notificationsSig.Set(enabled) })
	}
	m.mu.Lock()
	m.cfg.NotificationsEnabled = enabled
	cfgSnap := m.cfg
	m.mu.Unlock()
	if err := SaveServerConfig(cfgSnap); err != nil {
		m.pushToast("保存通知设置失败："+err.Error(), state.ToastWarning)
	}
	m.Invalidate()
}

// BiometricsSupported reports whether real device biometric / passcode lock authentication
// (Face ID / Touch ID / Optic ID / Device Passcode via plugins/biometrics) is supported.
func (m *MobileApp) BiometricsSupported() bool {
	m.mu.RLock()
	checked := m.biometricsChecked
	kind := m.biometricsKind
	availFn := m.biometricsAvailableFn
	m.mu.RUnlock()
	if checked {
		return kind != biometrics.None
	}
	if availFn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		k, err := availFn(ctx)
		cancel()
		m.mu.Lock()
		m.biometricsChecked = true
		if err == nil {
			m.biometricsKind = k
		} else {
			m.biometricsKind = biometrics.None
		}
		m.mu.Unlock()
		return err == nil && k != biometrics.None
	}
	if !mygo.App.IsReady() {
		return false
	}
	return runtime.GOOS == "ios" || runtime.GOOS == "android"
}

// BiometricsKind returns the detected device biometric authenticator kind.
func (m *MobileApp) BiometricsKind() biometrics.Kind {
	if !m.BiometricsSupported() {
		return biometrics.None
	}
	m.mu.RLock()
	kind := m.biometricsKind
	m.mu.RUnlock()
	return kind
}

func (m *MobileApp) biometricsLabel() string {
	switch m.BiometricsKind() {
	case biometrics.FaceID:
		return "面容 ID"
	case biometrics.TouchID:
		return "触控 ID"
	case biometrics.Iris:
		return "虹膜 / Optic ID"
	case biometrics.DeviceCode:
		return "设备密码"
	default:
		return "生物识别"
	}
}

func (m *MobileApp) refreshBiometricsAvailability() {
	m.mu.RLock()
	availFn := m.biometricsAvailableFn
	m.mu.RUnlock()
	if availFn == nil {
		if !mygo.App.IsReady() {
			return
		}
		availFn = biometrics.Available
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	kind, err := availFn(ctx)
	cancel()
	if err != nil {
		kind = biometrics.None
	}
	var shouldPrompt bool
	m.mu.Lock()
	m.biometricsChecked = true
	m.biometricsKind = kind
	if kind == biometrics.None {
		// Device does not support biometrics or passcode: never trap user on lock screen.
		m.biometricLocked = false
		m.biometricErr = ""
		m.biometricLockRev++
	} else if m.cfg.BiometricLock && m.biometricLocked {
		shouldPrompt = true
	}
	m.mu.Unlock()
	m.notifyUI()
	if shouldPrompt {
		m.triggerBiometricUnlock()
	}
}

// SetBiometricLock enables or disables real native biometric lock protection.
// Refuses to turn on a fake switch on unsupported devices.
func (m *MobileApp) SetBiometricLock(enabled bool) {
	if enabled && !m.BiometricsSupported() {
		m.mu.Lock()
		m.cfg.BiometricLock = false
		m.biometricLocked = false
		cfgSnap := m.cfg
		m.mu.Unlock()
		if m.setupBiometricLockSig != nil {
			m.postUI(func() { m.setupBiometricLockSig.Set(false) })
		}
		_ = SaveServerConfig(cfgSnap)
		m.pushToast("当前设备不支持面容 ID / 生物识别锁", state.ToastWarning)
		m.Invalidate()
		return
	}
	m.mu.Lock()
	m.cfg.BiometricLock = enabled
	if !enabled {
		m.biometricLocked = false
		m.biometricErr = ""
		m.biometricLockRev++
	}
	cfgSnap := m.cfg
	m.mu.Unlock()
	if m.setupBiometricLockSig != nil {
		m.postUI(func() { m.setupBiometricLockSig.Set(enabled) })
	}
	if err := SaveServerConfig(cfgSnap); err != nil {
		m.pushToast("保存生物识别设置失败："+err.Error(), state.ToastWarning)
	}
	m.Invalidate()
}

// SetVoiceKeepAlive enables or disables keeping an active voice capture session alive in background.
func (m *MobileApp) SetVoiceKeepAlive(enabled bool) {
	m.mu.Lock()
	m.cfg.VoiceKeepAlive = enabled
	cfgSnap := m.cfg
	m.mu.Unlock()
	if m.setupVoiceKeepAliveSig != nil {
		m.postUI(func() { m.setupVoiceKeepAliveSig.Set(enabled) })
	}
	if err := SaveServerConfig(cfgSnap); err != nil {
		m.pushToast("保存后台语音设置失败："+err.Error(), state.ToastWarning)
	}
	m.Invalidate()
}

func (m *MobileApp) isBiometricLocked() bool {
	m.mu.RLock()
	locked := m.biometricLocked
	m.mu.RUnlock()
	return locked
}

func (m *MobileApp) triggerBiometricUnlock() {
	m.mu.Lock()
	if !m.biometricLocked || m.biometricAuthenticating {
		m.mu.Unlock()
		return
	}
	authFn := m.biometricsAuthenticateFn
	if authFn == nil {
		if !mygo.App.IsReady() {
			m.mu.Unlock()
			return
		}
		authFn = biometrics.Authenticate
	}
	m.biometricAuthenticating = true
	m.biometricErr = ""
	m.biometricLockRev++
	m.mu.Unlock()
	m.notifyUI()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := authFn(ctx, "解锁星序移动工作台")
		m.mu.Lock()
		m.biometricAuthenticating = false
		if err == nil {
			m.biometricLocked = false
			m.biometricErr = ""
		} else {
			switch {
			case errors.Is(err, biometrics.ErrCanceled):
				m.biometricErr = "已取消身份验证，请点击下方按钮重试"
			case errors.Is(err, biometrics.ErrFailed):
				m.biometricErr = "未能识别身份，请重试"
			case errors.Is(err, biometrics.ErrLockedOut):
				m.biometricErr = "尝试次数过多，生物识别已被系统暂时锁定"
			case errors.Is(err, biometrics.ErrUnavailable), errors.Is(err, biometrics.ErrNotEnrolled), errors.Is(err, biometrics.ErrPasscodeNotSet), errors.Is(err, errors.ErrUnsupported):
				// Never trap user if device capability was disabled while app was suspended.
				m.biometricLocked = false
				m.biometricErr = ""
			default:
				m.biometricErr = "身份验证失败：" + err.Error()
			}
		}
		m.biometricLockRev++
		m.mu.Unlock()
		m.notifyUI()
	}()
}

func (m *MobileApp) renderBiometricLockView() {
	ui.Dynamic(func() {
		m.uiRev.Track()
		p := m.currentPalette()
		m.mu.RLock()
		authBusy := m.biometricAuthenticating
		errMsg := m.biometricErr
		m.mu.RUnlock()
		bioName := m.biometricsLabel()

		ui.Column().Key("mobile-biometric-lock-root").
			Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Background(p.CanvasBg),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Padding(24),
				style.Gap(16),
			).
			Children(func() {
				if bmp := theme.BrandLogo(p.Dark); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(64), style.Height(64), style.Radius(16))
				}
				ui.Text("星序已锁定").Style(style.FontSize(20), style.FontWeight(750), style.TextColor(p.Ink))
				ui.Text("请使用 "+bioName+" 验证身份以继续访问会话与审批").
					Style(style.FontSize(13), style.TextColor(p.Muted))
				if errMsg != "" {
					ui.Box().
						Style(style.Padding(8, 12), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).
						Children(func() {
							ui.Text(errMsg).Style(style.FontSize(12.5), style.TextColor(p.Red))
						})
				}
				btnLabel := "使用 " + bioName + " 解锁"
				if authBusy {
					btnLabel = "正在验证身份…"
				}
				btn := ui.ButtonBase().Key("mobile-biometric-unlock-btn").
					Style(
						style.MinWidth(200),
						style.Height(48),
						style.Padding(0, 22),
						style.Gap(8),
						style.Radius(13),
						style.Background(p.Orange),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					).
					Label(btnLabel)
				btn.Children(func() {
					if authBusy {
						theme.LiveSpinner(p, 15)
					} else {
						mobSVGIcon("shield", 16, style.Hex("#FFFFFF"))
					}
					ui.Text(btnLabel).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
				btn.OnClick(func() {
					m.triggerHaptic()
					m.triggerBiometricUnlock()
				})
			})
	})
}

// HandleNotificationClick routes taps on native OS notifications back to the target session or Inbox.
func (m *MobileApp) HandleNotificationClick(id string) {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return
	}
	if trimmed == "inbox" {
		m.mu.Lock()
		m.pendingSwitchTab = TabInbox
		m.mu.Unlock()
		m.scheduleFlushPendingUI()
		return
	}
	for _, prefix := range []string{"session:", "approval:"} {
		if strings.HasPrefix(trimmed, prefix) {
			rest := strings.TrimPrefix(trimmed, prefix)
			if aid, sid, ok := strings.Cut(rest, "::"); ok && aid != "" && sid != "" {
				m.scheduleSelectSession(aid, sid)
				return
			}
		}
	}
}

func (m *MobileApp) emitNativeNotification(throttleKey string, opts mygo.NotificationOptions) {
	m.mu.Lock()
	enabled := m.notificationsEnabled
	showFn := m.showNotificationFn
	now := time.Now()
	if m.lastNotifAt == nil {
		m.lastNotifAt = make(map[string]time.Time)
	}
	if throttleKey != "" {
		if last, ok := m.lastNotifAt[throttleKey]; ok && now.Sub(last) < 3*time.Second {
			m.mu.Unlock()
			return
		}
		m.lastNotifAt[throttleKey] = now
	}
	m.mu.Unlock()

	if !enabled || !m.NotificationsSupported() {
		return
	}
	if showFn != nil {
		showFn(opts)
		return
	}
	if !mygo.App.IsReady() {
		return
	}
	mygo.NewNotification(opts).Show()
}

func (m *MobileApp) dispatchMobileEventNotification(ev api.EventEnvelope, prevActiveKey, prevActiveStatus, curActiveStatus string) {
	m.mu.RLock()
	enabled := m.notificationsEnabled
	inBg := m.inBackground
	m.mu.RUnlock()
	if !enabled {
		return
	}
	switch ev.Type {
	case "approval.upsert":
		var ap api.Approval
		if json.Unmarshal(ev.Data, &ap) != nil || ap.ID == "" {
			return
		}
		if ap.State != "" && ap.State != "pending" {
			return
		}
		m.mu.Lock()
		if m.lastNotifApprovalIDs == nil {
			m.lastNotifApprovalIDs = make(map[string]bool)
		}
		if m.lastNotifApprovalIDs[ap.ID] {
			m.mu.Unlock()
			return
		}
		if len(m.lastNotifApprovalIDs) > 256 {
			m.lastNotifApprovalIDs = make(map[string]bool)
		}
		m.lastNotifApprovalIDs[ap.ID] = true
		m.mu.Unlock()

		scopeKey := api.ScopeKey(ap.AgentID, ap.SessionID)
		if !inBg && scopeKey == prevActiveKey {
			return
		}
		id := "inbox"
		if ap.AgentID != "" && ap.SessionID != "" {
			id = "approval:" + scopeKey
		}
		m.emitNativeNotification("approval:"+ap.ID, mygo.NotificationOptions{
			ID:    id,
			Group: "astrorder-approvals",
			Title: "星序 · 待审批操作",
			Body:  mobNonEmpty(ap.Title, "有新的操作请求等待您的确认"),
		})

	case "notification.created":
		var payload struct {
			ID        string `json:"id"`
			Title     string `json:"title"`
			Body      string `json:"body"`
			Message   string `json:"message"`
			AgentID   string `json:"agent_id"`
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(ev.Data, &payload) != nil {
			return
		}
		title := mobNonEmpty(payload.Title, "星序提醒")
		body := mobNonEmpty(payload.Body, payload.Message)
		if body == "" {
			return
		}
		notifID := "inbox"
		aid := firstNonEmpty(payload.AgentID, ev.AgentID)
		sid := firstNonEmpty(payload.SessionID, ev.SessionID)
		if aid != "" && sid != "" {
			notifID = "session:" + api.ScopeKey(aid, sid)
		}
		m.emitNativeNotification("notice:"+mobNonEmpty(payload.ID, notifID), mygo.NotificationOptions{
			ID:    notifID,
			Group: "astrorder-notices",
			Title: title,
			Body:  body,
		})

	case "session.updated":
		var sess api.Session
		if json.Unmarshal(ev.Data, &sess) != nil || sess.ID == "" {
			return
		}
		aid := firstNonEmpty(sess.AgentID, ev.AgentID)
		if aid == "" {
			return
		}
		evKey := api.ScopeKey(aid, sess.ID)
		wasBusy := prevActiveKey == evKey && (prevActiveStatus == "running" || prevActiveStatus == "waiting_approval")
		nowIdle := sess.Status != "running" && sess.Status != "waiting_approval" && (curActiveStatus != "running" || evKey != prevActiveKey)
		if !inBg && evKey == prevActiveKey {
			return
		}
		if (wasBusy && nowIdle) || (inBg && sess.Status == "idle") {
			title := mobNonEmpty(sess.Title, "星序会话")
			m.emitNativeNotification("turn:"+evKey, mygo.NotificationOptions{
				ID:    "session:" + evKey,
				Group: "astrorder-turns",
				Title: "星序 · 任务已完成",
				Body:  title,
			})
		}
	}
}

func (m *MobileApp) copyToClipboard(text string) {
	if c := m.currentCtx(); c != nil {
		c.Clipboard().SetText(text)
		return
	}
	if mygo.App.IsReady() {
		mygo.Clipboard.WriteText(text)
	}
}

func (m *MobileApp) paletteFor(dark, oled bool) theme.Palette {
	p := theme.For(dark)
	if dark && oled {
		p.CanvasBg = style.Hex("#000000")
		p.SidebarBg = style.Hex("#08090B")
		p.CardBg = style.Hex("#111317")
		p.CardActive = style.Hex("#16191F")
	}
	return p
}

func (m *MobileApp) currentPalette() theme.Palette {
	dark := false
	if m.store != nil {
		dark = m.store.DarkSig().Get()
	}
	oled := false
	if m.oledDarkSig != nil {
		oled = m.oledDarkSig.Get()
	} else {
		oled = m.oledDark
	}
	return m.paletteFor(dark, oled)
}

func (m *MobileApp) peekPalette() theme.Palette {
	dark := false
	if m.store != nil {
		dark = m.store.DarkSig().Peek()
	}
	oled := m.oledDark
	if m.oledDarkSig != nil {
		oled = m.oledDarkSig.Peek()
	}
	return m.paletteFor(dark, oled)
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
		go m.refreshBiometricsAvailability()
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
	if m.netDebounceTimer != nil {
		m.netDebounceTimer.Stop()
		m.netDebounceTimer = nil
	}
	m.mu.Unlock()

	if resyncCancel != nil {
		resyncCancel()
	}
	m.cancelMobileVoiceSession()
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
	m.mu.RLock()
	keepVoice := m.cfg.VoiceKeepAlive
	bioEnabled := m.cfg.BiometricLock
	m.mu.RUnlock()

	activeVoice, voiceState, _, _, _ := m.voiceHoldSnapshot()
	if !(keepVoice && (activeVoice || voiceState == "recording" || voiceState == "connecting" || voiceState == "transcribing")) {
		m.cancelMobileVoiceSession()
	}

	lockNow := bioEnabled && m.BiometricsSupported()
	m.mu.Lock()
	m.inBackground = true
	m.suspendedAt = time.Now()
	if lockNow {
		m.biometricLocked = true
		m.biometricErr = ""
		m.biometricLockRev++
	}
	m.mu.Unlock()
	if lockNow {
		m.notifyUI()
	}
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
	bioEnabled := m.cfg.BiometricLock
	wasLocked := m.biometricLocked
	m.mu.Unlock()

	if bioEnabled && m.BiometricsSupported() {
		if !wasLocked {
			m.mu.Lock()
			m.biometricLocked = true
			m.biometricErr = ""
			m.biometricLockRev++
			m.mu.Unlock()
			m.notifyUI()
		}
		m.triggerBiometricUnlock()
	}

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

// HandleNetworkChanged responds to iOS/OS network transitions (e.g. Wi-Fi <-> 5G)
// with a 500ms debounce, automatically re-probing dual LAN/WAN routes and cycling the event stream.
func (m *MobileApp) HandleNetworkChanged(status mygo.NetworkStatus) {
	if !status.Online {
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Connected = false
				if st.ConnectionError == "" {
					st.ConnectionError = "网络已断开，等待恢复连接"
				}
			})
		}
		m.notifyUI()
		return
	}
	m.mu.Lock()
	if m.netDebounceTimer != nil {
		m.netDebounceTimer.Stop()
	}
	m.netDebounceTimer = time.AfterFunc(500*time.Millisecond, func() {
		m.reprobeRouteAndReconnect("network_changed")
	})
	m.mu.Unlock()
}

func (m *MobileApp) reprobeRouteAndReconnect(reason string) {
	m.mu.Lock()
	ctx := m.lifecycleCtx
	cl := m.client
	cfg := m.cfg
	wakeCh := m.wsWakeCh
	m.lastNetProbeAt = time.Now()
	m.mu.Unlock()

	if ctx == nil || ctx.Err() != nil || cl == nil {
		return
	}
	base, _ := cl.Endpoint()
	if strings.TrimSpace(base) == "" && cfg.LANURL == "" && cfg.WANURL == "" && cfg.ActiveURL == "" {
		return
	}

	cl.CloseIdleConnections()

	routeChanged := false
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
				routeChanged = true
				m.mu.Lock()
				if m.client == cl {
					m.cfg.ActiveURL = bestURL
					m.routeKind = kind
				}
				m.mu.Unlock()
			}
		}
	}

	if wakeCh != nil {
		select {
		case wakeCh <- struct{}{}:
		default:
		}
	}
	if routeChanged || reason == "network_changed" {
		m.triggerResyncForce(ctx, cl, true)
		m.Invalidate()
	}
}

// HandleMemoryWarning frees decoded image caches, non-active session message buffers,
// and idle embedded WebView resources when iOS signals memory pressure.
func (m *MobileApp) HandleMemoryWarning() {
	m.imgMu.Lock()
	m.imgCache = make(map[string]*ui.Bitmap)
	m.imgBytes = make(map[string][]byte)
	m.imgOrder = nil
	m.imgFailed = make(map[string]bool)
	m.imgMu.Unlock()

	if m.store != nil {
		_ = m.store.FlushComposerDrafts()
		_ = m.store.FlushMessageCache()
		m.store.Update(func(st *state.State) {
			active := st.ActiveSessionKey
			for k := range st.Messages {
				if k != active {
					delete(st.Messages, k)
					delete(st.MessagesLoaded, k)
					delete(st.MessageNextCursor, k)
				}
			}
		})
	}

	if !m.WebOverlayOpen() && m.webHost != nil {
		m.webHost.Release()
	}

	m.postUI(func() {
		m.snapCacheValid = false
		m.drawerCacheValid = false
		m.cachedStreamRows = nil
		m.streamRowsCacheVer = 0
		m.Invalidate()
	})
}

// HandleOpenFile processes incoming local files delivered by iOS via mygo.App.OnOpenFile
// ("Open in Astrorder" / WeChat document forward), unescaping percent-encoded CJK/space paths
// and safely staging them until dual-route server connectivity is ready.
func (m *MobileApp) HandleOpenFile(rawPath string) {
	resolved := resolveIncomingLocalFilePath(rawPath)
	if resolved == "" {
		return
	}
	m.enqueueOrIngestShareFile(resolved)
}

func (m *MobileApp) persistPendingShareQueueLocked() {
	entries := make([]pendingShareEntry, 0, len(m.pendingShareFiles)+len(m.pendingShareTexts))
	now := time.Now().UTC().Format(time.RFC3339)
	for _, fp := range m.pendingShareFiles {
		if strings.TrimSpace(fp) != "" {
			entries = append(entries, pendingShareEntry{
				Kind:      "file",
				FilePath:  fp,
				CreatedAt: now,
			})
		}
	}
	for _, pt := range m.pendingShareTexts {
		if pt[0] != "" || pt[1] != "" || pt[2] != "" {
			entries = append(entries, pendingShareEntry{
				Kind:      "text",
				Title:     pt[0],
				Text:      pt[1],
				URL:       pt[2],
				CreatedAt: now,
			})
		}
	}
	_ = savePendingSharesToDisk(entries)
}

func (m *MobileApp) enqueueOrIngestShareFile(filePath string) {
	resolved := resolveIncomingLocalFilePath(filePath)
	if resolved == "" {
		return
	}
	// Always copy incoming share out of ephemeral /tmp into persistent App Support first
	// so neither OS tmp pruning nor an unreachable pre-probe LAN IP can destroy the user's file.
	persistedPath, err := stagePendingShareFileToDisk(resolved)
	if err == nil && persistedPath != "" {
		resolved = persistedPath
	}

	cl := m.Client()
	hasBase := false
	if cl != nil {
		base, _ := cl.Endpoint()
		hasBase = strings.TrimSpace(base) != ""
	}
	m.mu.RLock()
	ready := m.routeReady
	m.mu.RUnlock()

	if ready && hasBase && m.shareModal != nil {
		m.pushToast("正在接收外部分享文件…", state.ToastInfo)
		m.shareModal.IngestFile(context.Background(), "iOS 外部应用", resolved)
		return
	}

	m.mu.Lock()
	m.pendingShareFiles = append(m.pendingShareFiles, resolved)
	m.persistPendingShareQueueLocked()
	m.mu.Unlock()
	m.pushToast("已暂存外部分享文件，连接服务器后自动处理", state.ToastInfo)
}

func (m *MobileApp) enqueueOrIngestShareText(title, text, shareURL string) {
	cl := m.Client()
	hasBase := false
	if cl != nil {
		base, _ := cl.Endpoint()
		hasBase = strings.TrimSpace(base) != ""
	}
	m.mu.RLock()
	ready := m.routeReady
	m.mu.RUnlock()

	if ready && hasBase && m.shareModal != nil {
		m.pushToast("正在接收外部分享内容…", state.ToastInfo)
		m.shareModal.IngestText(context.Background(), "iOS 快捷转发", title, text, shareURL)
		return
	}

	m.mu.Lock()
	m.pendingShareTexts = append(m.pendingShareTexts, [3]string{title, text, shareURL})
	m.persistPendingShareQueueLocked()
	m.mu.Unlock()
	m.pushToast("已暂存外部分享内容，连接服务器后自动处理", state.ToastInfo)
}

// HandleOpenURL processes astrorder:// deep links and incoming iOS file:// shares ("Open in Astrorder").
func (m *MobileApp) HandleOpenURL(rawURL string) {
	parsed := parseDeepLinkURL(rawURL)
	if parsed.isShareFile && parsed.filePath != "" {
		m.enqueueOrIngestShareFile(parsed.filePath)
		return
	}
	if parsed.isShareText {
		m.enqueueOrIngestShareText(parsed.shareTitle, parsed.shareText, parsed.shareURL)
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
	m.sheetRev.Notify()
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
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})
	m.closeAllMenusAndSheets()
	m.notifyDrawer()
	m.notifyUI()
}

// OpenDrawer opens the left slide-in Session Drawer.
func (m *MobileApp) OpenDrawer() {
	m.CloseWebOverlay()
	m.drawerOpen = true
	m.postUI(func() {
		if m.drawerPanelOffsetSig != nil {
			m.drawerPanelOffsetSig.Set(ui.Point{})
		}
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})
	m.closeAllMenusAndSheets()
	m.notifyDrawer()
}

// CloseDrawer dismisses the left slide-in Session Drawer.
func (m *MobileApp) CloseDrawer() {
	if !m.drawerOpen {
		return
	}
	m.drawerOpen = false
	m.postUI(func() {
		if m.drawerPanelOffsetSig != nil {
			m.drawerPanelOffsetSig.Set(ui.Point{})
		}
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})
	m.notifyDrawer()
}

// OpenSetup opens the Server & Smart Route configuration screen.
func (m *MobileApp) OpenSetup() {
	m.CloseWebOverlay()
	m.setupInit = false
	m.setupOpen = true
	m.drawerOpen = false
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})
	m.closeAllMenusAndSheets()
	m.notifyDrawer()
	m.notifyUI()
}

// scheduleSelectSession safely queues a session switch from a background goroutine
// to be executed on the UI thread (zero UI-state data races).
func (m *MobileApp) scheduleSelectSession(agentID, sessionID string) {
	m.mu.Lock()
	m.pendingSelectAgentID = strings.TrimSpace(agentID)
	m.pendingSelectSessionID = strings.TrimSpace(sessionID)
	m.mu.Unlock()
	m.scheduleFlushPendingUI()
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
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
		if m.chatPullRefreshingSig != nil {
			m.chatPullRefreshingSig.Set(false)
		}
	})
	m.closeAllMenusAndSheets()
	m.streamPaginationCheckedKey = ""
	m.chatPullBusy.Store(false)
	m.loadingOlderMu.Lock()
	m.loadingOlder = false
	m.loadingOlderCursor = ""
	m.olderFailCursor = ""
	m.olderFailCount = 0
	m.olderRetryNotAfter = time.Time{}
	m.loadingOlderMu.Unlock()
	m.postUI(func() {
		m.chatLastAtEndSessKey = key
		m.chatLastAtEndCount = 0
		if m.chatAwayUnreadSig != nil {
			m.chatAwayUnreadSig.Set(0)
		}
	})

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
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})
	m.notifyDrawer()
	m.notifyUI()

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
	m.notifyUI()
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
	m.routeReady = false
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
			m.notifyUI()
		}
	}

	if ctx.Err() != nil {
		return
	}

	cursor := m.hydrateInitial(ctx, cl)
	if ctx.Err() != nil {
		return
	}

	// Mark route as ready ONLY after dual-route probe + initial hydration succeeded (server reachable),
	// then flush any persisted/queued iOS incoming shares without risking premature file deletion.
	var connectedNow bool
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			connectedNow = st.Connected
		})
	}
	if connectedNow {
		m.mu.Lock()
		if m.client == cl {
			m.routeReady = true
		}
		m.mu.Unlock()
	}

	// Flush any iOS cold-launch incoming shares and sync pending share-inbox items once route is verified ready.
	if m.shareModal != nil && connectedNow {
		m.shareModal.SetClient(cl)
		m.mu.Lock()
		pendingFiles := append([]string(nil), m.pendingShareFiles...)
		m.pendingShareFiles = nil
		pendingTexts := append([][3]string(nil), m.pendingShareTexts...)
		m.pendingShareTexts = nil
		m.persistPendingShareQueueLocked()
		m.mu.Unlock()
		for _, fp := range pendingFiles {
			if _, statErr := os.Stat(fp); statErr == nil {
				m.shareModal.IngestFile(ctx, "iOS 外部应用", fp)
			}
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
	m.consecutiveWSFailures.Store(0)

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
			if ev.Type == "draft_shelf.updated" {
				m.handleDraftShelfUpdatedEvent(ctx, cl, ev)
			}
			if ev.Type == "extension.changed" || ev.Type == "extensions.changed" || ev.Type == "plugin_settings.updated" {
				go m.refreshMobilePluginsAsync(ctx, cl)
			}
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
			m.dispatchMobileEventNotification(ev, prevActiveKey, prevActiveStatus, curActiveStatus)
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
				m.consecutiveWSFailures.Store(0)
				m.mu.Lock()
				wasReady := m.routeReady
				if m.client == cl {
					m.routeReady = true
				}
				pendingFiles := []string(nil)
				pendingTexts := [][3]string(nil)
				if !wasReady && (len(m.pendingShareFiles) > 0 || len(m.pendingShareTexts) > 0) {
					pendingFiles = append(pendingFiles, m.pendingShareFiles...)
					m.pendingShareFiles = nil
					pendingTexts = append(pendingTexts, m.pendingShareTexts...)
					m.pendingShareTexts = nil
					m.persistPendingShareQueueLocked()
				}
				m.mu.Unlock()
				if m.shareModal != nil && (len(pendingFiles) > 0 || len(pendingTexts) > 0) {
					m.shareModal.SetClient(cl)
					for _, fp := range pendingFiles {
						if _, statErr := os.Stat(fp); statErr == nil {
							m.shareModal.IngestFile(ctx, "iOS 外部应用", fp)
						}
					}
					for _, pt := range pendingTexts {
						m.shareModal.IngestText(ctx, "iOS 快捷转发", pt[0], pt[1], pt[2])
					}
				}
				if everConnected.Swap(true) && sawDisconnect.Swap(false) {
					// Reconnected after a drop or iOS sleep: immediately resync missed sessions & messages.
					m.triggerResync(ctx, cl)
				}
			} else {
				sawDisconnect.Store(true)
				fails := m.consecutiveWSFailures.Add(1)
				if fails >= 2 {
					m.mu.RLock()
					lastProbe := m.lastNetProbeAt
					dual := m.cfg.LANURL != "" && m.cfg.WANURL != "" && !strings.EqualFold(m.cfg.LANURL, m.cfg.WANURL)
					m.mu.RUnlock()
					if dual && time.Since(lastProbe) >= 5*time.Second {
						go m.reprobeRouteAndReconnect("ws_consecutive_failures")
					}
				}
			}
		}),
	)
}

func (m *MobileApp) refreshMobilePluginsAsync(parentCtx context.Context, cl *api.Client) {
	if cl == nil || m.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()
	if exts, err := cl.ListExtensions(ctx); err == nil && len(exts) > 0 {
		m.store.SetPluginCatalog(exts)
	}
	if plugCfg, err := cl.GetPluginSettings(ctx); err == nil && len(plugCfg.Enabled) > 0 {
		m.store.SetEnabledPlugins(plugCfg.Enabled)
	}
}

func (m *MobileApp) handleDraftShelfUpdatedEvent(ctx context.Context, cl *api.Client, ev api.EventEnvelope) {
	if cl == nil || m.store == nil || len(ev.Data) == 0 {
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
	m.store.Read(func(st *state.State) {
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
		shelf, err := cl.GetDraftShelf(fetchCtx, scope)
		if err != nil {
			return
		}
		m.store.Update(func(st *state.State) {
			if st.Drafts != nil && shelf.Revision >= st.Drafts.Revision(scope) {
				st.Drafts.Load(scope, shelf.Revision, shelf.Entries)
			}
		})
		m.Invalidate()
	}()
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

	wg.Add(8)
	go func() {
		defer wg.Done()
		if exts, err := cl.ListExtensions(reqCtx); err == nil && len(exts) > 0 {
			m.store.SetPluginCatalog(exts)
		}
	}()
	go func() {
		defer wg.Done()
		if plugCfg, err := cl.GetPluginSettings(reqCtx); err == nil && len(plugCfg.Enabled) > 0 {
			m.store.SetEnabledPlugins(plugCfg.Enabled)
		}
	}()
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

func (m *MobileApp) captureSnapshot() (mobileSnap, bool) {
	return m.captureSnapshotMode(true)
}

func (m *MobileApp) peekSnapshot() (mobileSnap, bool) {
	return m.captureSnapshotMode(false)
}

func (m *MobileApp) captureSnapshotMode(trackWindow bool) (mobileSnap, bool) {
	c := m.currentCtx()
	var now time.Time
	var safeTop, safeRight, safeBottom, safeLeft float32
	var vw, vh float32
	if c != nil {
		now = c.Now()
		var sa ui.Insets
		var sz ui.Size
		if trackWindow {
			sa = c.SafeArea().Get()
			sz = c.Size().Get()
		} else {
			sa = c.SafeArea().Peek()
			sz = c.Size().Peek()
		}
		safeTop, safeRight, safeBottom, safeLeft = sa.Top, sa.Right, sa.Bottom, sa.Left
		vw, vh = sz.Width, sz.Height
	}
	if now.IsZero() {
		now = time.Now()
	}
	if !m.snapCacheValid || len(m.cachedSnap.Toasts) > 0 {
		m.store.PruneExpiredToasts(now)
	}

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

func (m *MobileApp) flushPendingUIActions() {
	m.mu.Lock()
	pendingAID := m.pendingSelectAgentID
	pendingSID := m.pendingSelectSessionID
	m.pendingSelectAgentID = ""
	m.pendingSelectSessionID = ""
	pendingCloseWeb := m.pendingCloseWebOverlay
	pendingTab := m.pendingSwitchTab
	m.pendingCloseWebOverlay = false
	m.pendingSwitchTab = ""
	pendingVoiceEdit := m.pendingVoiceEditReady
	pendingVoiceText := m.pendingVoiceEditText
	m.pendingVoiceEditReady = false
	m.pendingVoiceEditText = ""
	m.mu.Unlock()

	if pendingVoiceEdit {
		next := pendingVoiceText
		if cur := strings.TrimSpace(m.composerText()); cur != "" {
			next = cur + "\n" + pendingVoiceText
		}
		m.setComposerText(next)
		m.lastSyncedStoreInput = next
		m.voiceHolding = false
		m.notifyVoice()
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Composer.Input = next
			})
		}
		m.focusComposer()
	}
	if m.pendingScrollToEnd.Load() && m.chatListEl != nil && m.chatListEl.Valid() {
		m.pendingScrollToEnd.Store(false)
		m.chatListEl.ScrollToEnd()
	}
	if m.focusComposerNextFrame && m.composerTA != nil && m.composerTA.Valid() {
		m.focusComposerNextFrame = false
		m.composerTA.Focus()
	}
	if pendingCloseWeb {
		m.CloseWebOverlay()
	}
	if pendingTab != "" {
		m.SetTab(pendingTab)
	}
	if pendingAID != "" && pendingSID != "" {
		m.selectSession(pendingAID, pendingSID)
	}
}

// View renders the complete iOS Native Braun ET66 mobile interface into the current window.
func (m *MobileApp) View() {
	c := ui.Current()
	if c == nil {
		return
	}

	m.mu.Lock()
	m.activeCtx = c
	m.mu.Unlock()
	ui.OnCleanup(func() {
		m.mu.Lock()
		if m.activeCtx == c {
			m.activeCtx = nil
		}
		m.mu.Unlock()
	})

	if m.store != nil {
		m.store.BindUIContext(c)
		c.SetTheme(theme.UITheme(m.store.DarkSig().Peek()))
		theme.BindWindowTheme(c, m.store.DarkSig())
	}
	m.uiRev.BindUIContext(c)
	m.voiceRev.BindUIContext(c)
	m.chatUIRev.BindUIContext(c)
	m.drawerRev.BindUIContext(c)
	m.sheetRev.BindUIContext(c)

	// Flush pending cross-goroutine UI actions whenever uiRev/voiceRev/chatUIRev bump.
	ui.Watch(func() uint64 {
		return m.uiRev.Get() ^ (m.voiceRev.Get() << 16) ^ (m.chatUIRev.Get() << 32)
	}, func(_, _ uint64) {
		m.flushPendingUIActions()
	})
	c.Post(m.flushPendingUIActions)

	// Root full-screen mode switch: BiometricLock -> Setup -> WebOverlay -> FilePreview -> Main Shell.
	rootMode := ui.NewMemo(func() string {
		m.uiRev.Track()
		if m.isBiometricLocked() {
			return "biometric_lock"
		}
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
			_ = m.store.ConnectionSig().Get()
		}
		m.mu.RLock()
		cl := m.client
		cfg := m.cfg
		m.mu.RUnlock()

		hasEndpoint := false
		if cl != nil {
			base, _ := cl.Endpoint()
			hasEndpoint = strings.TrimSpace(base) != ""
		}
		hasSeededSessions := false
		if m.store != nil {
			m.store.Read(func(st *state.State) {
				hasSeededSessions = len(st.Sessions) > 0
			})
		}
		if m.setupOpen || (!hasEndpoint && cfg.ActiveURL == "" && cfg.LANURL == "" && cfg.WANURL == "" && !hasSeededSessions) {
			return "setup"
		}
		if m.WebOverlayOpen() {
			return "web"
		}
		if m.FilePreviewOpen() {
			return "file"
		}
		return "shell"
	})

	ui.DynamicOn(rootMode.Get, func(mode string) {
		switch mode {
		case "biometric_lock":
			m.renderBiometricLockView()
		case "setup":
			m.renderSetupView()
		case "web":
			m.renderWebOverlayView()
		case "file":
			m.renderFilePreviewView()
		default:
			m.renderMainShell()
		}
	})

	// Floating toasts stay mounted across all root modes (Setup / Web / File / Main Shell).
	m.renderMobileToasts()
}

func (m *MobileApp) renderMainShell() {
	activeTabMemo := ui.NewMemo(func() string {
		m.uiRev.Track()
		tab := m.activeTab
		if tab == "" {
			return TabChat
		}
		return tab
	})

	showNonChatEdgeHandle := ui.NewMemo(func() bool {
		m.uiRev.Track()
		m.chatUIRev.Track()
		m.drawerRev.Track()
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.OverlaySig().Get()
		}
		return activeTabMemo.Get() != TabChat && !m.hasAnyOverlayOpen()
	})

	// Main full-screen high-density iOS column (1:1 MobileWorkspace.tsx):
	// Single compact Top Header Bar + Full-Height Content (NO bottom tab bar -> +180px reading room!).
	// Note: MyGo's window root already applies SafeArea() padding, so the root column starts
	// right below Dynamic Island and ends right above the Home Indicator / software keyboard.
	ui.Column().Key("mobile-shell-root").
		Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Background(func() style.Color { return m.currentPalette().CanvasBg }),
		).
		Children(func() {
			m.renderTopNavBar()

			ui.Box().Key("mobile-main-content").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.MinWidth(0)).
				Children(func() {
					ui.DynamicOn(activeTabMemo.Get, func(tab string) {
						switch tab {
						case TabNoosphere:
							m.renderNoosphereTab()
						case TabInbox:
							m.renderInboxTab()
						case TabMore:
							m.renderMoreTab()
						default:
							m.renderChatTab()
						}
					})

					// Dedicated native iOS left-edge swipe-to-open-drawer handle on non-chat tabs
					// (TabChat mounts a narrow 14pt left-bezel handle inside mob-chat-stream-host so it
					// never intercepts left-aligned chat controls, timeline icons, or the composer '+' button).
					ui.Show(showNonChatEdgeHandle, func() {
						m.renderLeftEdgeDrawerHandle(14)
					})
				})
		})

	// Overlays (strict z-order, zero layout shift, each independently gated)
	m.renderSessionDrawer()
	m.renderGlobalOverflowMenu()
	m.renderSessionOverflowMenu()
	m.renderChatSheets()
	m.renderSessionDetailSheets()
	if m.shareModal != nil {
		m.shareModal.View(theme.Adaptive(), true)
	}
	ui.Dynamic(func() {
		m.uiRev.Track()
		m.mu.RLock()
		lb := m.lightbox
		m.mu.RUnlock()
		if lb != nil {
			lb.View()
		}
	})
	m.renderMobileVoiceOverlay()
}

func (m *MobileApp) drawerWidthFor(snap *mobileSnap) float32 {
	var vw float32
	if snap != nil {
		vw = snap.ViewportW
	}
	if vw <= 0 {
		if c := m.currentCtx(); c != nil {
			vw = c.Size().Peek().Width
		}
	}
	if vw <= 0 {
		vw = 390
	}
	w := min(vw*0.82, 320)
	if w < 240 {
		w = 240
	}
	return w
}

func (m *MobileApp) renderLeftEdgeDrawerHandle(width float32) {
	if width <= 0 {
		width = 24
	}
	c := ui.Current()
	sizeReader := c.Size()
	drawerW := m.drawerWidthFor(nil)
	if sz := sizeReader.Peek(); sz.Width > 0 {
		w := min(sz.Width*0.82, 320)
		if w < 240 {
			w = 240
		}
		drawerW = w
	}

	bounds := ui.Rect{X: 0, W: drawerW}
	edge := ui.Box().Key("mob-left-edge-swipe").
		Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(width))
	edge.Draggable(m.edgeDragOffsetSig, ui.DraggableOptions{
		Axis:   style.Horizontal,
		Bounds: &bounds,
		Rigid:  true,
		Snap:   ui.Nearest(ui.Point{}, ui.Point{X: drawerW}),
		OnSettle: func(at ui.Point) {
			if at.X >= drawerW*0.35 && !m.drawerOpen {
				m.triggerHaptic()
				m.OpenDrawer()
			}
		},
	})
	ui.Watch(m.edgeDragOffsetSig.Get, func(pt, _ ui.Point) {
		if pt.X >= 48 && !m.drawerOpen {
			m.triggerHaptic()
			m.OpenDrawer()
		}
	})
}

func (m *MobileApp) renderTopNavBar() {
	ui.Dynamic(func() {
		m.uiRev.Track()
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.ApprovalsSig().Get()
			_ = m.store.NoosphereSig().Get()
			_ = m.store.PluginsSig().Get()
			_ = m.store.ConnectedSig().Get()
			_ = m.store.ConnectionSig().Get()
			_ = m.store.DarkSig().Get()
		}
		snap, _ := m.captureSnapshot()
		p := m.currentPalette()

		// Extend bar background seamlessly behind the iOS status bar without adding double safe-area gap:
		// MyGo's root already insets content by SafeTop, so negative top margin + matching top padding
		// consumes exactly 44px of vertical layout height while filling y=[0..SafeTop+44]!
		barBg := p.CanvasBg
		if p.Dark {
			barBg = p.SidebarBg
		}
		barAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Height(44 + snap.SafeTop),
			style.Padding(snap.SafeTop, 6, 0, 8),
			style.Gap(2),
			style.Align(style.Center),
			style.Background(barBg),
			style.BorderColor(p.Border),
			style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0),
		}
		if snap.SafeTop > 0 {
			barAttrs = append(barAttrs, style.Margin(-snap.SafeTop, 0, 0, 0))
		}
		bar := ui.Row().Key("mobile-top-nav").Style(barAttrs...)

		bar.Children(func() {
			// When viewing a More sub-page (Accounts / Analytics / Meetings / Bots), show compact Back + Title.
			if snap.ActiveTab == TabMore && snap.MoreSubPage != "" {
				backBtn := ui.ButtonBase().Key("mobile-more-back").
					Style(
						style.Height(34),
						style.Padding(0, 6),
						style.Gap(3),
						style.Radius(8),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
					).
					Label("返回")
				backBtn.Children(func() {
					mobSVGIcon("chevron-left", 16, p.Orange)
					ui.Text("返回").Style(style.FontSize(13.5), style.FontWeight(620), style.TextColor(p.Orange), style.SingleLine(true))
				})
				backBtn.OnClick(func() {
					m.triggerHaptic()
					m.moreSubPage = ""
					m.notifyUI()
				})
				ui.Text(moreSubPageTitle(snap.MoreSubPage)).
					Style(style.FontSize(15), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				return
			}

			// Left cluster: Drawer button + Project/Brand title + Live status dot (1:1 MobileWorkspace.tsx .m-brand)
			drawerBtn := ui.ButtonBase().Key("mobile-nav-drawer-btn").
				Style(
					style.Width(34),
					style.Height(34),
					style.Radius(9),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				).
				Label("打开会话抽屉")
			drawerBtn.Children(func() {
				mobSkeuoIcon("chat", "chat", 20, p.Ink)
				if snap.UnreadCount > 0 {
					ui.Box().
						Style(style.Position(style.Absolute), style.Top(4), style.Right(4), style.Width(8), style.Height(8), style.Radius(4), style.Background(p.Blue), style.BorderWidth(1.5), style.BorderColor(barBg))
				}
			})
			drawerBtn.OnClick(func() {
				m.triggerHaptic()
				m.OpenDrawer()
			})

			brandTitle := "星序"
			switch snap.ActiveTab {
			case TabNoosphere:
				brandTitle = "识海"
			case TabInbox:
				brandTitle = "待办"
			case TabMore:
				brandTitle = "工作台"
			default:
				if mobIsNoosphereChat(&snap) {
					brandTitle = "识海 · " + m.mobNoosphereRealmLabel(&snap, m.mobActiveNoosphereRealmID(&snap))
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

			brandBtn := ui.ButtonBase().Key("mobile-nav-brand-btn").
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Height(34),
					style.Padding(0, 4),
					style.Gap(6),
					style.Radius(8),
					style.Align(style.Center),
					style.Justify(style.Start),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				).
				Label(brandTitle)
			brandBtn.Children(func() {
				ui.Text(brandTitle).
					Style(style.FontSize(15), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
				theme.StatusDot(dotCol, 7)
			})
			brandBtn.OnClick(func() {
				m.triggerHaptic()
				m.OpenDrawer()
			})

			// Right action cluster (1:1 MobileWorkspace.tsx .m-header-actions):
			// [对话 (when off chat)] [识海] [工作台/更多] [待办 + badge] [群聊] [+] [⋮]
			if snap.ActiveTab != TabChat {
				retBtn := ui.ButtonBase().Key("mobile-nav-return-chat").
					Style(style.Height(28), style.Padding(0, 8), style.Gap(4), style.Radius(99), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange.Alpha(0.35)), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Label("对话")
				retBtn.Children(func() {
					mobSVGIcon("chat", 13, p.Orange)
					ui.Text("对话").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
				})
				retBtn.OnClick(func() {
					m.triggerHaptic()
					m.SetTab(TabChat)
				})
			}

			// 1. Noosphere icon button (gated by workspace-noosphere plugin)
			if m.store == nil || m.store.IsPluginEnabled("workspace-noosphere") {
				m.renderCompactTopIconBtn(p, "mobile-tab-noosphere", "noosphere", "noosphere", "识海", snap.ActiveTab == TabNoosphere, snap.PendingNoosphere, func() {
					if m.activeTab == TabNoosphere {
						m.SetTab(TabChat)
					} else {
						m.SetTab(TabNoosphere)
					}
				})
			}

			// 2. Workspace Navigation Grid icon button (4-squares skeuomorphic icon — 1:1 MobileWorkspace.tsx setSheet('apps'))
			m.renderCompactTopIconBtn(p, "mobile-tab-more", "monitor", "layout-dashboard", "工作台导航", m.activeSessionSheet == "apps", 0, func() {
				next := m.activeSessionSheet != "apps"
				m.closeAllMenusAndSheets()
				m.drawerOpen = false
				if next {
					m.activeSessionSheet = "apps"
				}
				m.notifyDrawer()
				m.notifySheet()
			})

			// 3. Inbox / Todos icon button with orange counter badge
			m.renderCompactTopIconBtn(p, "mobile-tab-inbox", "inbox", "tasks", "待办", snap.ActiveTab == TabInbox, snap.PendingInboxCount, func() {
				if m.activeTab == TabInbox {
					m.SetTab(TabChat)
				} else {
					m.SetTab(TabInbox)
				}
			})

			// 4. Bots & Groups icon button (gated by workspace-groups plugin, closes any lingering menus/sheets)
			if m.store == nil || m.store.IsPluginEnabled("workspace-groups") {
				m.renderCompactTopIconBtn(p, "mobile-nav-groups-btn", "groups", "orbit", "群聊", snap.ActiveTab == TabMore && snap.MoreSubPage == "bots", 0, func() {
					m.closeAllMenusAndSheets()
					m.moreSubPage = "bots"
					m.activeTab = TabMore
					m.drawerOpen = false
					m.notifyDrawer()
					m.notifySheet()
					m.notifyUI()
				})
			}

			// 5. "+" New Session button (opens New Session sheet so user can pick ANY project & agent)
			m.renderCompactTopIconBtn(p, "mobile-nav-new-btn", "", "plus", "新建会话", m.activeSessionSheet == "new-session", 0, func() {
				m.openNewSessionSheet(nil)
			})

			// 6. Global Overflow / Settings Menu button ("⋮" -> 1:1 MobileWorkspace.tsx global dropdown!)
			m.renderCompactTopIconBtn(p, "mobile-nav-overflow-btn", "", "more", "应用设置", m.globalMenuOpen, 0, func() {
				next := !m.globalMenuOpen
				m.closeAllMenusAndSheets()
				m.drawerOpen = false
				m.globalMenuOpen = next
				m.notifyDrawer()
				m.notifySheet()
			})
		})
	})
}

func (m *MobileApp) renderCompactTopIconBtn(p theme.Palette, key, skeuoName, svgName, label string, active bool, badge int, onClick func()) {
	attrs := []style.Attr{
		style.Width(34),
		style.Height(34),
		style.Radius(9),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if active {
		attrs = append(attrs, style.Background(p.OrangeSoft))
	} else {
		attrs = append(attrs,
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		)
	}
	btn := ui.ButtonBase().Key(key).Style(attrs...).Label(label)
	btn.Children(func() {
		icCol := p.Ink
		if active {
			icCol = p.Orange
		}
		if skeuoName != "" {
			mobSkeuoIcon(skeuoName, svgName, 19, icCol)
		} else {
			mobSVGIcon(svgName, 17, icCol)
		}
		if badge > 0 {
			cntText := fmt.Sprintf("%d", badge)
			if badge > 99 {
				cntText = "99+"
			}
			ui.Box().
				Style(style.Position(style.Absolute), style.Top(1), style.Right(0), style.MinWidth(15), style.Height(15), style.Padding(0, 3.5), style.Radius(8), style.Background(p.Orange), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					ui.Text(cntText).Style(style.FontSize(9), style.FontWeight(750), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
		}
	})
	btn.OnClick(func() {
		m.triggerHaptic()
		if onClick != nil {
			onClick()
		}
	})
}

func (m *MobileApp) renderMobileToasts() {
	c := ui.Current()
	hasToasts := ui.NewMemo(func() bool {
		if m.store == nil {
			return false
		}
		_ = m.store.ToastsSig().Get()
		var n int
		m.store.Read(func(st *state.State) {
			n = len(st.Toasts)
		})
		return n > 0
	})

	ui.Show(hasToasts, func() {
		// Periodically prune expired toasts only while at least one toast is visible.
		ui.Effect(func() {
			if m.store == nil {
				return
			}
			_ = m.store.ToastsSig().Get()
			cancel := c.After(500*time.Millisecond, func() {
				now := c.Now()
				if now.IsZero() {
					now = time.Now()
				}
				m.store.PruneExpiredToasts(now)
			})
			ui.OnCleanup(cancel)
		})

		ui.Overlay(func() {
			ui.Dynamic(func() {
				if m.store == nil {
					return
				}
				_ = m.store.ToastsSig().Get()
				p := m.currentPalette()
				sa := c.SafeArea().Get()
				var toasts []state.Toast
				m.store.Read(func(st *state.State) {
					if len(st.Toasts) > 0 {
						toasts = append([]state.Toast(nil), st.Toasts...)
					}
				})
				if len(toasts) == 0 {
					return
				}
				topOffset := max(sa.Top, 10) + 56
				ui.Column().Key("mobile-toasts").
					Style(style.Position(style.Absolute), style.Top(topOffset), style.Left(16), style.Right(16), style.Gap(6), style.Align(style.Center)).
					PassThrough(true).
					Children(func() {
						for _, t := range toasts {
							dotCol := p.Blue
							switch t.Kind {
							case state.ToastSuccess:
								dotCol = p.Emerald
							case state.ToastWarning:
								dotCol = p.Amber
							case state.ToastError:
								dotCol = p.Red
							}
							ui.Row().Key("m-toast-"+t.ID).
								Style(style.Padding(9, 14), style.Gap(8), style.Radius(99), style.Background(p.ToastBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: -4, Color: style.RGBA(0, 0, 0, 0.28)}), style.Align(style.Center)).
								Children(func() {
									theme.StatusDot(dotCol, 7)
									ui.Text(t.Message).
										Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(p.ToastInk), style.SingleLine(true), style.Ellipsis("…"))
								})
						}
					})
			})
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
