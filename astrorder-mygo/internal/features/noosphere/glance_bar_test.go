package noosphere_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/noosphere"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func makeGlanceView(st *state.Store, bar *noosphere.GlanceBar) func(*ui.Context) {
	return func(c *ui.Context) {
		var dark bool
		st.Read(func(s *state.State) { dark = s.Dark })
		c.SetTheme(theme.UITheme(dark))
		p := theme.For(dark)
		ui.Column(c).Fill().Background(p.CanvasBg).Children(func() {
			bar.View(c)
			ui.Box(c).Grow(1)
		})
	}
}

func TestGlanceBarLightDarkAndRealmSwitch(t *testing.T) {
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Noosphere.ActiveView = "overview"
		s.Noosphere.ActiveRealmID = "realm_work"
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
	var mu sync.Mutex
	var overviewHits, selfHits int
	openCh := make(chan [2]string, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/noosphere/overview":
			mu.Lock()
			overviewHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NoosphereOverview{
				OK:            true,
				ActiveRealmID: "realm_work",
				Realms: []api.NoosphereRealm{
					{ID: "realm_work", Name: "工作域", ManagedWorkspace: "/data/noosphere-realms/work"},
				},
				LiveSessions: []api.NoosphereLiveSessionLink{
					{AgentID: "ag-agy", SessionID: "s-live-noo", RealmID: "realm_work", Title: "识海工作对话"},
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
		}
	})

	bar := noosphere.NewGlanceBar(st, client, func(agentID, sessionID string) {
		openCh <- [2]string{agentID, sessionID}
	})
	tt := ui.NewTester(makeGlanceView(st, bar), 960, 140)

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
	st := state.NewStore()
	bar := noosphere.NewGlanceBar(st, nil, nil)
	tt := ui.NewTester(makeGlanceView(st, bar), 800, 120)

	if err := tt.Click("打开识海对话"); err != nil {
		t.Fatalf("click 打开识海对话: %v", err)
	}
	st.Read(func(s *state.State) {
		if len(s.Toasts) == 0 {
			t.Fatalf("expected toast when no Noosphere chat session exists")
		}
	})
}
