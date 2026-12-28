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
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// MobileApp owns the iOS Native Braun ET66 shell, navigation state, live
// backend lifecycle, smart LAN/WAN route management, and shared feature caches.
type MobileApp struct {
	store  *state.Store
	client *api.Client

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
	drawerExpandedProjects map[string]bool

	// UI-thread navigation & sheet state
	activeTab            string // TabChat | TabNoosphere | TabInbox | TabMore
	drawerOpen           bool
	setupOpen            bool
	moreSubPage          string // "" | "accounts" | "analytics" | "meetings" | "bots" | "server"
	modelSheetOpen       bool
	attachSheetOpen      bool
	voiceHolding         bool
	voiceStatus          string
	composerInput        string
	lastSyncedStoreInput string
	composerHandle       ui.Handle
	drawerSearch         string
	setupLANBuf          string
	setupWANBuf          string
	setupTokenBuf        string
	setupInit            bool
	todoDraft            string
	inboxFilter          string // "all" | "today" | "personal" | "meetings" | "approvals"
	noosphereRealmID     string
	chatListState        ui.ListState
	drawerListState      ui.ListState
	mdOpts               markdown.Options
	mdDark               bool
	mdInit               bool
	expandedTimelines    map[string]bool
	pinnedExpanded       bool

	// Async caches (guarded by mu)
	todos        []api.OfficeTodoItem
	meetActions  []api.MeetingActionItem
	inboxLoaded  bool
	inboxLoading bool
	inboxErr     string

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
}

type mobileSnap struct {
	Dark              bool
	Connected         bool
	ConnectionError   string
	RouteKind         string
	ActiveTab         string
	MoreSubPage       string
	ActiveSessionKey  string
	Session           api.Session
	HasSession        bool
	Agent             api.Agent
	Messages          []api.Message
	ProcessSteps      []state.ProcessStep
	Approvals         []api.Approval
	PendingApprovals  int
	PendingInboxCount int
	PendingNoosphere  int
	UnreadCount       int
	Usage             api.SessionUsage
	Composer          state.ComposerState
	NoosphereGlance   api.NoosphereGlance
	NoosphereOverview *api.NoosphereOverview
	Toasts            []state.Toast
	SafeTop           float32
	SafeBottom        float32
	SafeLeft          float32
	SafeRight         float32
	ViewportW         float32
	ViewportH         float32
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
	}
	app.unsubStore = store.Subscribe(func() {
		app.Invalidate()
	})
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
	unsubTheme := m.unsubTheme
	m.unsubTheme = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if m.store != nil {
		_ = m.store.FlushComposerDrafts()
	}
	if unsubTheme != nil {
		unsubTheme()
	}
}

// HandleOpenURL processes astrorder:// deep links for server onboarding, tab switching, or session jumps.
func (m *MobileApp) HandleOpenURL(rawURL string) {
	parsed := parseDeepLinkURL(rawURL)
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

// SetTab switches the active bottom navigation tab.
func (m *MobileApp) SetTab(tab string) {
	norm := normalizeTabID(tab)
	if norm == "" {
		return
	}
	if norm == TabMore && m.activeTab == TabMore {
		m.moreSubPage = ""
	}
	m.activeTab = norm
	m.drawerOpen = false
	m.modelSheetOpen = false
	m.attachSheetOpen = false
	m.Invalidate()
}

// OpenDrawer opens the left slide-in Session Drawer.
func (m *MobileApp) OpenDrawer() {
	m.drawerOpen = true
	m.modelSheetOpen = false
	m.attachSheetOpen = false
	m.Invalidate()
}

// CloseDrawer dismisses the left slide-in Session Drawer.
func (m *MobileApp) CloseDrawer() {
	if !m.drawerOpen {
		return
	}
	m.drawerOpen = false
	m.Invalidate()
}

// OpenSetup opens the Server & Smart Route configuration screen.
func (m *MobileApp) OpenSetup() {
	m.setupInit = false
	m.setupOpen = true
	m.drawerOpen = false
	m.modelSheetOpen = false
	m.attachSheetOpen = false
	m.Invalidate()
}

// SelectSession selects a session, switches to Chat, closes the drawer, and loads session details.
func (m *MobileApp) SelectSession(agentID, sessionID string) {
	m.selectSession(agentID, sessionID)
}

func (m *MobileApp) selectSession(agentID, sessionID string) {
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return
	}

	var wasUnread bool
	var cursor int64
	key := api.ScopeKey(agentID, sessionID)
	m.store.Read(func(st *state.State) {
		wasUnread = st.UnreadSessions[key]
		cursor = st.Cursor
	})

	m.activeTab = TabChat
	m.drawerOpen = false
	m.modelSheetOpen = false
	m.attachSheetOpen = false
	m.store.SetActiveSession(agentID, sessionID)

	cl := m.Client()
	if cl == nil {
		m.Invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if wasUnread {
			_, _ = cl.MarkSessionRead(ctx, key, api.SessionReadMarker{
				NoticeKey: key,
				Cursor:    cursor,
			})
		}
		m.loadSessionDetails(ctx, cl, agentID, sessionID)
	}()
}

func (m *MobileApp) createNewSession(projectID string) {
	cl := m.Client()
	if cl == nil {
		m.pushToast("离线模式下无法新建会话", state.ToastWarning)
		return
	}

	var req api.CreateSessionRequest
	m.store.Read(func(st *state.State) {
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
			if req.AgentID == "" {
				if _, ok := st.Agents[projectID]; ok {
					req.AgentID = projectID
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
		m.selectSession(created.AgentID, created.ID)
	}()
}

func (m *MobileApp) openNoosphereChat(realmID string) {
	realmID = strings.TrimSpace(realmID)
	var sessions []api.Session
	var liveLinks []api.NoosphereLiveSessionLink
	m.store.Read(func(st *state.State) {
		if realmID == "" {
			realmID = firstNonEmpty(st.Noosphere.ActiveRealmID, st.Noosphere.Glance.ActiveRealmID)
		}
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Glance.LiveSessions...)
		if st.Noosphere.Overview != nil && len(liveLinks) == 0 {
			liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Overview.LiveSessions...)
		}
	})

	m.store.Update(func(st *state.State) {
		if realmID != "" {
			st.Noosphere.ActiveRealmID = realmID
		}
		st.Noosphere.ChatHomeActive = true
	})
	m.activeTab = TabChat
	m.drawerOpen = false

	if cl := m.Client(); cl != nil {
		go func(rID string, sessList []api.Session, links []api.NoosphereLiveSessionLink) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if found, err := cl.LookupNoosphereChatSession(ctx, sessList, rID); err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				m.selectSession(found.AgentID, found.ID)
				return
			}
			if aid, sid, ok := findMobileNoosphereSession(links, sessList, rID); ok {
				m.selectSession(aid, sid)
				return
			}
			m.pushToast("当前域暂无活跃识海会话", state.ToastInfo)
		}(realmID, sessions, liveLinks)
		m.Invalidate()
		return
	}

	if aid, sid, ok := findMobileNoosphereSession(liveLinks, sessions, realmID); ok {
		m.selectSession(aid, sid)
		return
	}
	m.pushToast("当前域暂无活跃识海会话", state.ToastInfo)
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
	m.routeKind = inferRouteKind(norm)
	m.setupInit = false
	m.inboxLoaded = false
	m.inboxLoading = false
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

	cl.SubscribeEvents(
		ctx,
		func(ev api.EventEnvelope) {
			m.store.ApplyEvent(ev)
			var needResync bool
			m.store.Read(func(st *state.State) {
				needResync = st.ResyncRequired
			})
			if needResync {
				m.triggerResync(ctx, cl)
			}
		},
		api.WithInitialCursor(cursor),
		api.WithOnStatus(func(connected bool, err error) {
			errStr := ""
			if err != nil && !connected {
				errStr = err.Error()
			}
			m.store.Update(func(st *state.State) {
				st.Connected = connected
				st.ConnectionError = errStr
			})
		}),
	)
}

func (m *MobileApp) hydrateInitial(ctx context.Context, cl *api.Client) int64 {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var (
		boot           api.BootstrapPayload
		bootErr        error
		prefs          api.WorkspacePreferences
		prefsErr       error
		glance         api.NoosphereGlance
		glanceErr      error
		overview       api.NoosphereOverview
		overviewErr    error
		quotaResp      api.ModelQuotaResponse
		quotaErr       error
		openTodosCount int
		openTodosErr   error
		openMeetCount  int
		openMeetErr    error
		realmID        string
	)

	m.store.Read(func(st *state.State) {
		realmID = st.Noosphere.ActiveRealmID
	})

	var wg sync.WaitGroup
	wg.Add(7)
	go func() { defer wg.Done(); boot, bootErr = cl.Bootstrap(reqCtx) }()
	go func() { defer wg.Done(); prefs, prefsErr = cl.GetPreferences(reqCtx) }()
	go func() { defer wg.Done(); glance, glanceErr = cl.GetNoosphereGlance(reqCtx, realmID) }()
	go func() { defer wg.Done(); overview, overviewErr = cl.GetNoosphereOverview(reqCtx, realmID) }()
	go func() { defer wg.Done(); quotaResp, quotaErr = cl.GetModelQuota(reqCtx, "", "") }()
	go func() { defer wg.Done(); _, openTodosCount, openTodosErr = cl.ListTodos(reqCtx) }()
	go func() { defer wg.Done(); _, openMeetCount, openMeetErr = cl.ListMeetingActionItems(reqCtx, "open") }()
	wg.Wait()

	if bootErr == nil {
		m.store.ApplyBootstrap(boot)
		m.store.Update(func(st *state.State) {
			st.Connected = true
			st.ConnectionError = ""
		})
	} else {
		m.store.Update(func(st *state.State) {
			st.Connected = false
			st.ConnectionError = bootErr.Error()
		})
	}

	if prefsErr == nil {
		m.store.ApplyPreferences(prefs)
	}
	if glanceErr == nil {
		m.store.Update(func(st *state.State) {
			st.Noosphere.Glance = glance
			if glance.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" {
				st.Noosphere.ActiveRealmID = glance.ActiveRealmID
			}
		})
	}
	if overviewErr == nil && overview.OK {
		ovCopy := overview
		m.store.Update(func(st *state.State) {
			st.Noosphere.Overview = &ovCopy
		})
	}
	if quotaErr == nil {
		if sum := api.SummarizeQuota(&quotaResp); sum != nil && quotaResp.Model != "" {
			m.store.SetModelQuota(quotaResp.Model, *sum)
		}
	}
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

	agentID, sessionID := m.ensureActiveSession()
	if agentID != "" && sessionID != "" {
		m.loadSessionDetails(ctx, cl, agentID, sessionID)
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

	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()

	var wg sync.WaitGroup

	// 1. Messages
	wg.Add(1)
	go func() {
		defer wg.Done()
		msgs, nextCursor, err := cl.ListMessages(ctx, sessionID, agentID, "", 100)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		m.store.SetMessages(agentID, sessionID, msgs, nextCursor)
	}()

	// 2. Models + current binding + quotas
	wg.Add(1)
	go func() {
		defer wg.Done()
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

	// 3. Session token usage
	wg.Add(1)
	go func() {
		defer wg.Done()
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

	// 4. Queued commands
	wg.Add(1)
	go func() {
		defer wg.Done()
		cmds, err := cl.ListCommands(ctx, sessionID, agentID)
		if err != nil || m.sessionLoadSeq.Load() != seq {
			return
		}
		m.store.SetCommands(agentID, sessionID, cmds)
	}()

	wg.Wait()
}

func (m *MobileApp) triggerResync(ctx context.Context, cl *api.Client) {
	m.mu.Lock()
	if m.resyncing {
		m.mu.Unlock()
		return
	}
	m.resyncing = true
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.resyncing = false
			m.mu.Unlock()
		}()
		m.hydrateInitial(ctx, cl)
	}()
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
	}()
}

// --- Snapshot & View Rendering ---

func (m *MobileApp) captureSnapshot(c *ui.Context) (mobileSnap, bool) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	m.store.PruneExpiredToasts(now)

	safeTop, safeRight, safeBottom, safeLeft := c.SafeArea()
	vw, vh := c.Size()

	m.mu.RLock()
	routeKind := m.routeKind
	inboxLoaded := m.inboxLoaded
	todosCopy := append([]api.OfficeTodoItem(nil), m.todos...)
	meetCopy := append([]api.MeetingActionItem(nil), m.meetActions...)
	m.mu.RUnlock()

	snap := mobileSnap{
		RouteKind:   routeKind,
		ActiveTab:   m.activeTab,
		MoreSubPage: m.moreSubPage,
		SafeTop:     safeTop,
		SafeBottom:  safeBottom,
		SafeLeft:    safeLeft,
		SafeRight:   safeRight,
		ViewportW:   vw,
		ViewportH:   vh,
	}
	if snap.ActiveTab == "" {
		snap.ActiveTab = TabChat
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
		}
		if msgs := st.Messages[st.ActiveSessionKey]; len(msgs) > 0 {
			snap.Messages = append([]api.Message(nil), msgs...)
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
		snap.NoosphereGlance = st.Noosphere.Glance
		snap.NoosphereOverview = st.Noosphere.Overview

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
	m.mu.Unlock()

	snap, hasSeededSessions := m.captureSnapshot(c)
	p := theme.For(snap.Dark)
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

	// Main full-screen Braun ET66 iOS native column: Top Nav Bar + Content + Bottom Tab Bar.
	ui.Column(c.Key("mobile-shell-root")).
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			m.renderTopNavBar(c, p, &snap)

			ui.Box(c.Key("mobile-main-content")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				MinWidth(0).
				Children(func() {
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
				})

			m.renderBottomTabBar(c, p, &snap)
		})

	// Overlays (strict z-order, zero layout shift)
	m.renderSessionDrawer(c, p, &snap)
	m.renderChatSheets(c, p, &snap)
	m.renderMobileToasts(c, p, &snap)
}

func (m *MobileApp) renderTopNavBar(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	topPad := max(snap.SafeTop, 8)
	leftPad := max(snap.SafeLeft, 8)
	rightPad := max(snap.SafeRight, 8)

	ui.Row(c.Key("mobile-top-nav")).
		FillWidth().
		Height(48+topPad).
		Padding(topPad, rightPad, 0, leftPad).
		Gap(6).
		AlignItems(ui.Center).
		Background(p.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			switch snap.ActiveTab {
			case TabNoosphere:
				ui.Row(c).Grow(1).MinWidth(0).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
					if ic := theme.Icon("noosphere"); ic != nil {
						ui.Icon(c, ic).FontSize(18).TextColor(p.Orange).Shrink(0)
					}
					ui.Text(c, "识海").FontSize(17).FontWeight(700).TextColor(p.Ink).SingleLine()
				})
				m.renderNavIconBtn(c, p, "mobile-nav-noosphere-refresh", "refresh", "刷新识海", func() {
					m.refreshNoosphereAsync()
					m.pushToast("正在刷新识海…", state.ToastInfo)
				})

			case TabInbox:
				ui.Row(c).Grow(1).MinWidth(0).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
					if ic := theme.Icon("tasks"); ic != nil {
						ui.Icon(c, ic).FontSize(18).TextColor(p.Orange).Shrink(0)
					}
					ui.Text(c, "待办与审批").FontSize(17).FontWeight(700).TextColor(p.Ink).SingleLine()
				})
				m.renderNavIconBtn(c, p, "mobile-nav-inbox-refresh", "refresh", "刷新待办", func() {
					m.mu.Lock()
					m.inboxLoaded = false
					m.mu.Unlock()
					m.Invalidate()
				})

			case TabMore:
				if snap.MoreSubPage != "" {
					backBtn := ui.ButtonBase(c.Key("mobile-more-back")).
						MinWidth(68).
						Height(44).
						Padding(0, 6).
						Gap(4).
						Radius(10).
						AlignItems(ui.Center).
						Justify(ui.Start).
						Cursor(ui.CursorPointer).
						Label("返回").
						Shrink(0)
					if backBtn.Pressed() || backBtn.Hovered() {
						backBtn.Background(p.CardHover)
					}
					backBtn.Children(func() {
						if ic := theme.Icon("chevron-left"); ic != nil {
							ui.Icon(c, ic).FontSize(18).TextColor(p.Orange)
						}
						ui.Text(c, "返回").FontSize(14.5).FontWeight(600).TextColor(p.Orange).SingleLine()
					})
					if backBtn.Clicked() {
						m.triggerHaptic()
						m.moreSubPage = ""
						m.Invalidate()
					}

					ui.Row(c).Grow(1).MinWidth(0).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
						ui.Text(c, moreSubPageTitle(snap.MoreSubPage)).
							FontSize(16).
							FontWeight(650).
							TextColor(p.Ink).
							SingleLine()
					})
					ui.Box(c).Width(68).Shrink(0)
				} else {
					ui.Row(c).Grow(1).MinWidth(0).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
						if ic := theme.Icon("sliders"); ic != nil {
							ui.Icon(c, ic).FontSize(17).TextColor(p.Orange).Shrink(0)
						}
						ui.Text(c, "更多").FontSize(17).FontWeight(700).TextColor(p.Ink).SingleLine()
					})
					dotCol := p.Red
					badgeText := "离线"
					if snap.Connected {
						dotCol = p.Emerald
						badgeText = routeKindDisplayLabel(snap.RouteKind)
					}
					routePill := ui.ButtonBase(c.Key("mobile-nav-route-badge")).
						Height(30).
						Padding(0, 10).
						Gap(5).
						Radius(99).
						Background(p.CardBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("服务器线路设置").
						Shrink(0)
					if routePill.Pressed() || routePill.Hovered() {
						routePill.Background(p.CardHover)
					}
					routePill.Children(func() {
						theme.StatusDot(c, dotCol, 6.5)
						ui.Text(c, badgeText).FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
					})
					if routePill.Clicked() {
						m.triggerHaptic()
						m.OpenSetup()
					}
				}

			default: // TabChat
				// Left: 44x44 hamburger / session drawer button + unread badge
				drawerBtn := ui.ButtonBase(c.Key("mobile-nav-drawer-btn")).
					Size(44, 44).
					Radius(11).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("打开会话抽屉").
					Shrink(0)
				if drawerBtn.Pressed() || drawerBtn.Hovered() {
					drawerBtn.Background(p.CardHover)
				}
				drawerBtn.Children(func() {
					if ic := theme.Icon("sidebar-expand"); ic != nil {
						ui.Icon(c, ic).FontSize(19).TextColor(p.Ink)
					}
					if snap.UnreadCount > 0 {
						ui.Box(c).
							Absolute().
							Top(7).Right(7).
							MinWidth(14).Height(14).
							Padding(0, 3.5).
							Radius(7).
							Background(p.Blue).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Children(func() {
								cntStr := fmt.Sprintf("%d", snap.UnreadCount)
								if snap.UnreadCount > 99 {
									cntStr = "99+"
								}
								ui.Text(c, cntStr).FontSize(9).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
							})
					}
				})
				if drawerBtn.Clicked() {
					m.triggerHaptic()
					m.OpenDrawer()
				}

				// Center: active session title + live status dot & subtitle
				titleText := "星序会话"
				if snap.HasSession {
					titleText = mobileDisplaySessionTitle(snap.Session)
				}
				subDot := p.Emerald
				subText := routeKindDisplayLabel(snap.RouteKind) + " · 已连接"
				if !snap.Connected && snap.ConnectionError != "" {
					subDot = p.Red
					subText = "连接断开"
				} else if snap.HasSession {
					switch snap.Session.Status {
					case "running":
						subDot = p.Blue
						subText = "运行中…"
					case "waiting_approval":
						subDot = p.Amber
						subText = "等待审批"
					case "error":
						subDot = p.Red
						subText = "执行异常"
					default:
						if agName := strings.TrimSpace(snap.Agent.Name); agName != "" {
							subText = agName
						} else if snap.Composer.SelectedModel != "" {
							subText = snap.Composer.SelectedModel
						}
					}
				} else if !snap.Connected {
					subDot = p.Subtle
					subText = "就绪"
				}

				titleBtn := ui.ButtonBase(c.Key("mobile-nav-title-btn")).
					Grow(1).
					MinWidth(0).
					Height(44).
					Padding(0, 6).
					Radius(10).
					Column().
					AlignItems(ui.Center).
					Justify(ui.Center).
					Gap(2).
					Cursor(ui.CursorPointer).
					Label(titleText)
				if titleBtn.Pressed() || titleBtn.Hovered() {
					titleBtn.Background(p.CardHover)
				}
				titleBtn.Children(func() {
					ui.Text(c, titleText).
						FontSize(14.5).
						FontWeight(650).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…")
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						theme.StatusDot(c, subDot, 6)
						ui.Text(c, subText).
							FontSize(11).
							TextColor(p.Muted).
							SingleLine().
							Ellipsis("…")
					})
				})
				if titleBtn.Clicked() {
					m.triggerHaptic()
					if snap.HasSession {
						m.modelSheetOpen = !m.modelSheetOpen
						m.attachSheetOpen = false
						m.Invalidate()
					} else {
						m.OpenDrawer()
					}
				}

				// Right: 44x44 "+" New Session button
				m.renderNavIconBtn(c, p, "mobile-nav-new-btn", "plus", "新建会话", func() {
					m.createNewSession("")
				})
			}
		})
}

func (m *MobileApp) renderNavIconBtn(c *ui.Context, p theme.Palette, key, iconName, label string, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).
		Size(44, 44).
		Radius(11).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label).
		Shrink(0)
	if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(c, ic).FontSize(19).TextColor(p.Ink)
		}
	})
	if btn.Clicked() {
		m.triggerHaptic()
		if onClick != nil {
			onClick()
		}
	}
}

func (m *MobileApp) renderBottomTabBar(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	botPad := max(snap.SafeBottom, 8)
	leftPad := max(snap.SafeLeft, 6)
	rightPad := max(snap.SafeRight, 6)

	type tabItem struct {
		ID         string
		Label      string
		Icon       string
		DotOnly    bool
		BadgeCount int
	}
	tabs := []tabItem{
		{ID: TabChat, Label: "会话", Icon: "chat", DotOnly: snap.UnreadCount > 0},
		{ID: TabNoosphere, Label: "识海", Icon: "noosphere", BadgeCount: snap.PendingNoosphere},
		{ID: TabInbox, Label: "待办", Icon: "tasks", BadgeCount: snap.PendingInboxCount},
		{ID: TabMore, Label: "更多", Icon: "sliders"},
	}

	ui.Row(c.Key("mobile-bottom-tabs")).
		FillWidth().
		Padding(4, rightPad, botPad, leftPad).
		Gap(2).
		AlignItems(ui.Center).
		Background(p.SidebarBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			for _, item := range tabs {
				active := snap.ActiveTab == item.ID
				fg := p.Muted
				if active {
					fg = p.Orange
				}

				btn := ui.ButtonBase(c.Key("mobile-tab-"+item.ID)).
					Grow(1).
					MinHeight(46).
					Padding(4, 2, 2, 2).
					Gap(3).
					Radius(10).
					Column().
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label(item.Label).
					Checked(active)
				if btn.Pressed() {
					btn.Background(p.CardHover)
				}
				btn.Children(func() {
					// Subtle Braun ET66 active orange pip centered on top edge
					if active {
						ui.Row(c).
							Absolute().
							Top(0).Left(0).Right(0).
							Justify(ui.Center).
							PassThrough().
							Children(func() {
								ui.Box(c).
									Width(22).Height(2.5).
									Radius(2).
									Background(p.Orange)
							})
					}

					ui.Box(c).
						Size(26, 22).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Children(func() {
							if ic := theme.Icon(item.Icon); ic != nil {
								ui.Icon(c, ic).FontSize(19).TextColor(fg)
							}
							if item.DotOnly {
								ui.Box(c).
									Absolute().
									Top(-1).Right(-2).
									Size(8, 8).
									Radius(4).
									Background(p.Blue).
									Border(1.5, p.SidebarBg)
							} else if item.BadgeCount > 0 {
								cntText := fmt.Sprintf("%d", item.BadgeCount)
								if item.BadgeCount > 99 {
									cntText = "99+"
								}
								ui.Box(c).
									Absolute().
									Top(-3).Right(-9).
									MinWidth(16).Height(15).
									Padding(0, 4).
									Radius(8).
									Background(p.Orange).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Children(func() {
										ui.Text(c, cntText).FontSize(9.5).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
									})
							}
						})

					txt := ui.Text(c, item.Label).FontSize(10.5).TextColor(fg).SingleLine()
					if active {
						txt.FontWeight(650)
					}
				})

				if btn.Clicked() {
					m.triggerHaptic()
					m.SetTab(item.ID)
				}
			}
		})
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

func findMobileNoosphereSession(links []api.NoosphereLiveSessionLink, sessions []api.Session, realmID string) (agentID, sessionID string, ok bool) {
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
		if isManagedNoosphereWS(s.Workspace) {
			return s.AgentID, s.ID, true
		}
	}
	return "", "", false
}
