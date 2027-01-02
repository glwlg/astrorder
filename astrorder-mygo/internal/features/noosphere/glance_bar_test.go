package noosphere_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeGlanceView(st *state.Store, bar *noosphere.GlanceBar) func() {
	return func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			bar.View()
			ui.Box().Style(style.Grow(1))
		})
	}
}

func TestGlanceBarLightDarkAndRealmSwitch(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveView = "overview"
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Concierge = &api.ConciergeLiveState{
			BoundMode:         true,
			ActiveRealmID:     "realm_work",
			StewardSessionKey: "ag-agy::s-noo-1",
			RealmSessionKeys: map[string]string{
				"realm_work": "ag-agy::s-noo-1",
				"realm_life": "ag-agy::s-noo-2",
			},
		}
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作域",
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Name: "工作域"},
				{ID: "realm_life", Name: "生活域"},
			},
			LiveSessions: []api.NoosphereLiveSessionLink{
				{AgentID: "ag-agy", SessionID: "s-noo-1", RealmID: "realm_work", Title: "工作域简报"},
				{AgentID: "ag-agy", SessionID: "s-noo-2", RealmID: "realm_life", Title: "生活域简报"},
			},
			PendingCount:   4,
			MemoryCount:    12,
			PrincipleCount: 5,
			GeneratedAt:    "2026-12-28T12:00:00Z",
		}
	})

	var openedAgent, openedSession string
	bar := noosphere.NewGlanceBar(st, nil, func(agentID, sessionID string) {
		openedAgent, openedSession = agentID, sessionID
	})

	tt := ui.NewTester(makeGlanceView(st, bar), 960, 140)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})

	for _, want := range []string{"识海", "工作域", "在线", "待决决策", "4", "活跃简报", "2", "记忆 12 · 准则 5", "打开识海对话"} {
		if !tt.HasText(want) {
			t.Fatalf("light glance bar missing %q; texts=%v", want, tt.Texts())
		}
	}
	lightBg := tt.Image().RGBAAt(4, 4)

	// Switch to Dark mode
	st.SetDark(true)
	tt.Frame()
	darkBg := tt.Image().RGBAAt(4, 4)
	if lightBg == darkBg {
		t.Fatalf("expected distinct Light/Dark GlanceBar background, both %v", lightBg)
	}

	// Switch realm via realm popover menu
	if err := tt.Click("识海 · 工作域"); err != nil {
		t.Fatalf("open realm menu: %v", err)
	}
	if err := tt.ChooseMenuItem("生活域"); err != nil {
		t.Fatalf("choose 生活域: %v", err)
	}
	if !tt.HasText("生活域") {
		t.Fatalf("expected realm switched to 生活域; texts=%v", tt.Texts())
	}

	// Quick jump into offline local fallback Noosphere chat session for realm_life
	if err := tt.Click("打开识海对话"); err != nil {
		t.Fatalf("click 打开识海对话: %v", err)
	}
	if openedAgent != "ag-agy" || openedSession != "s-noo-2" {
		t.Fatalf("expected onOpenChat(ag-agy, s-noo-2), got (%q, %q)", openedAgent, openedSession)
	}
}

func TestGlanceBarRefreshAndLookupNoosphereChatSession(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var overviewHits, selfHits int
	openCh := make(chan [2]string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "realm_work",
				StewardSessionKey: "ag-agy::s-live-noo",
				RealmSessionKeys: map[string]string{
					"realm_work": "ag-agy::s-live-noo",
				},
			})
		case "/api/v1/noosphere/overview":
			mu.Lock()
			overviewHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:            true,
				ActiveRealmID: "realm_work",
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Slug: "work", Name: "工作域", ManagedWorkspace: "/data/noosphere-realms/work"},
				},
				LiveSessions: []api.NoosphereLiveSessionLink{
					// Coding project session mounted into realm_work must NEVER be opened as Noosphere chat!
					{AgentID: "ag-agy", SessionID: "s-opscore-coding", RealmID: "realm_work", ProjectName: "OpsCore", Title: "bugfix"},
				},
				Stats: api.NoosphereOverviewStats{
					PendingProposals: 2,
					MemoryCount:      9,
					PrincipleCount:   3,
				},
				GeneratedAt: "2026-12-28T12:10:00Z",
			})
		case "/api/v1/noosphere/self":
			mu.Lock()
			selfHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereSelf{
				OK:          true,
				UnreadCount: 3,
				Summary:     "3 条待决事项",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveView = "overview"
		s.Noosphere.ActiveRealmID = "realm_work"
		// Pre-populate GeneratedAt so initial render doesn't race with explicit Refresh test.
		s.Noosphere.Concierge = &api.ConciergeLiveState{
			BoundMode:         true,
			ActiveRealmID:     "realm_work",
			StewardSessionKey: "ag-agy::s-noo-1",
			RealmSessionKeys: map[string]string{
				"realm_work": "ag-agy::s-noo-1",
				"realm_life": "ag-agy::s-noo-2",
			},
		}
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作域",
			GeneratedAt:     "initial",
		}
		s.Sessions[api.ScopeKey("ag-agy", "s-live-noo")] = api.Session{
			ID:        "s-live-noo",
			AgentID:   "ag-agy",
			Title:     "识海工作对话",
			Workspace: "/data/noosphere-realms/work",
			Status:    "idle",
			UpdatedAt: "2026-12-28T10:00:00Z",
		}
		s.Sessions[api.ScopeKey("ag-agy", "s-opscore-coding")] = api.Session{
			ID:          "s-opscore-coding",
			AgentID:     "ag-agy",
			Title:       "bugfix",
			ProjectName: "OpsCore",
			Workspace:   "/ws/OpsCore",
			Status:      "running",
			UpdatedAt:   "2026-12-28T12:09:00Z",
		}
	})

	bar := noosphere.NewGlanceBar(st, client, func(agentID, sessionID string) {
		openCh <- [2]string{agentID, sessionID}
	})
	tt := ui.NewTester(makeGlanceView(st, bar), 960, 140)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})

	// Trigger Refresh button and wait reactively on Store subscriber (no sleep polling)
	updatedCh := make(chan struct{}, 8)
	unsub := st.Subscribe(func() {
		select {
		case updatedCh <- struct{}{}:
		default:
		}
	})
	defer unsub()

	if err := tt.Click("刷新识海"); err != nil {
		t.Fatalf("click 刷新识海: %v", err)
	}

	timeout := time.After(3 * time.Second)
	for {
		tt.Frame()
		if tt.HasText("记忆 9 · 准则 3") && tt.HasText("5") {
			break
		}
		select {
		case <-updatedCh:
		case <-timeout:
			t.Fatalf("timed out waiting for refreshed GlanceBar state; texts=%v", tt.Texts())
		}
	}

	// Click 打开识海对话 -> wired to client.LookupNoosphereChatSession
	if err := tt.Click("打开识海对话"); err != nil {
		t.Fatalf("click 打开识海对话: %v", err)
	}
	select {
	case got := <-openCh:
		if got[0] != "ag-agy" || got[1] != "s-live-noo" {
			t.Fatalf("expected LookupNoosphereChatSession jump to (ag-agy, s-live-noo), got %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for LookupNoosphereChatSession callback")
	}

	mu.Lock()
	oh, sh := overviewHits, selfHits
	mu.Unlock()
	if oh < 2 || sh < 1 {
		t.Fatalf("expected overview>=2 and self>=1 hits, got overview=%d self=%d", oh, sh)
	}
}

func TestGlanceBarMissingSessionPushesToast(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	bar := noosphere.NewGlanceBar(st, nil, nil)
	tt := ui.NewTester(makeGlanceView(st, bar), 800, 120)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})

	if err := tt.Click("打开识海对话"); err != nil {
		t.Fatalf("click 打开识海对话: %v", err)
	}
	st.Read(func(s *state.State) {
		if len(s.Toasts) == 0 {
			t.Fatalf("expected toast when no Noosphere chat session exists")
		}
	})
}

func TestGlanceBarUnifiedChatHomeAvatarAndNewChatConfigurator(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ChatHomeActive = true
		s.Noosphere.ActiveView = state.NoosphereTabChat
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作",
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Slug: "work", Name: "工作"},
				{ID: "realm_life", Slug: "life", Name: "生活"},
			},
			MemoryCount:    24,
			PrincipleCount: 9,
			GeneratedAt:    "2026-12-29T00:00:00Z",
		}
		s.Agents["ag-agy"] = api.Agent{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "ready"}
		s.Agents["ag-claude"] = api.Agent{ID: "ag-claude", Kind: "claude", Name: "Claude Code", Status: "ready"}
		s.Sessions[api.ScopeKey("ag-agy", "s-work-1")] = api.Session{
			ID:      "s-work-1",
			AgentID: "ag-agy",
			Title:   "识海 · 工作",
			Status:  "idle",
		}
		s.ActiveSessionKey = api.ScopeKey("ag-agy", "s-work-1")
		s.Composer.SelectedProvider = "antigravity"
		s.Composer.SelectedModel = "gemini-neon-high"
		s.Composer.SelectedEffort = "high"
		s.Composer.ApprovalMode = "auto"
		s.EnabledPlugins["workspace-noosphere-avatar"] = true
		s.Composer.ModelChoices = []api.ModelChoice{
			{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
			{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
			{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
		}
	})

	var avatarRealm string
	var gotOpts noosphere.NewChatOptions
	var gotNewChat bool

	bar := noosphere.NewGlanceBar(st, nil, nil)
	bar.SeedAgentModelsForTest("ag-claude", []api.ModelChoice{
		{Provider: "anthropic", Model: "claude-opus-4-6", Label: "Claude Opus 4.6"},
	})
	bar.SetOnOpenAvatar(func(realmID string) {
		avatarRealm = realmID
	})
	bar.SetOnNewChatWithOptions(func(opts noosphere.NewChatOptions) {
		gotNewChat = true
		gotOpts = opts
	})

	tt := ui.NewTester(makeGlanceView(st, bar), 1100, 660)
	t.Cleanup(func() {
		assertCleanSignals(t, tt)
		tt.Close()
	})
	tt.Frame()

	// Task #15: 化身 button must be rendered inside 识海会话页 top header.
	if !tt.HasText("化身") {
		t.Fatalf("expected 化身 button in 识海会话页 header; texts=%v", tt.Texts())
	}
	if err := tt.Click("识海化身"); err != nil {
		t.Fatalf("click 识海化身 button: %v", err)
	}
	if avatarRealm != "realm_work" {
		t.Fatalf("expected onOpenAvatar(realm_work), got %q", avatarRealm)
	}

	// Task #16: Clicking "+ 新对话" opens the Agent / Model / Effort / Permission configurator.
	if err := tt.Click("新建识海对话"); err != nil {
		t.Fatalf("click 新建识海对话: %v", err)
	}
	tt.Frame()
	if !bar.NewChatDialogOpen() {
		t.Fatalf("expected new-chat configurator popover to be open")
	}
	for _, want := range []string{"新建识海对话", "旧会话聊天记录将保留在当前页面上方", "Agent 引擎", "模型", "思考度", "权限策略"} {
		if !tt.HasText(want) {
			t.Fatalf("new-chat configurator missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Switch Agent -> Claude Code, pick Model -> Claude Opus 4.6, Effort -> 超高, Permission -> 需审批.
	if err := tt.Click("选择 Agent Claude Code"); err != nil {
		t.Fatalf("select Claude Code agent: %v", err)
	}
	tt.Frame()
	if err := tt.Click("选择模型 Claude Opus 4.6"); err != nil {
		t.Fatalf("select Claude Opus 4.6 model: %v", err)
	}
	tt.Frame()
	if err := tt.Click("思考度 超高"); err != nil {
		t.Fatalf("select effort 超高: %v", err)
	}
	tt.Frame()
	if err := tt.Click("权限 需审批"); err != nil {
		t.Fatalf("select permission 需审批: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认开启新对话"); err != nil {
		t.Fatalf("click 确认开启新对话: %v", err)
	}
	tt.Frame()

	if !gotNewChat {
		t.Fatalf("expected onNewChatWithOptions to be invoked")
	}
	if gotOpts.RealmID != "realm_work" || gotOpts.AgentID != "ag-claude" ||
		gotOpts.Provider != "anthropic" || gotOpts.Model != "claude-opus-4-6" ||
		gotOpts.Effort != "xhigh" || gotOpts.ApprovalMode != "manual" {
		t.Fatalf("unexpected NewChatOptions: %+v", gotOpts)
	}
	if bar.NewChatDialogOpen() {
		t.Fatalf("expected configurator popover to close after confirm")
	}
}
