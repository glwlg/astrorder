package sidebar_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/state"
)

func waitForTesterText(t *testing.T, tt *ui.Tester, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText(want) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for text %q; got %v", want, tt.Texts())
}

func TestNavRailHiddenClickChatEntersNoosphereChatHome(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	st.Update(func(s *state.State) {
		s.ActiveRoute = state.RouteChat
		s.Noosphere.ConciergeBound = true
	})

	var returnHomeCount int
	var navCalls []state.Route
	cb := sidebar.Callbacks{
		OnReturnChatHome: func() {
			returnHomeCount++
			st.Update(func(s *state.State) {
				s.Noosphere.ChatHomeActive = true
			})
		},
		OnNavigate: func(route state.Route, _ string) {
			navCalls = append(navCalls, route)
		},
	}

	rail := sidebar.NewNavRail(st, nil, cb)
	sb := sidebar.NewSidebar(st, nil, cb)
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere":         true,
		"workspace-analytics-gateway": true,
	})
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 900, 760, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 1. Clicking 会话 while already inside an active chat session invokes OnReturnChatHome.
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话: %v", err)
	}
	if returnHomeCount != 1 {
		t.Fatalf("expected OnReturnChatHome=1 when clicking 会话 inside chat session, got %d", returnHomeCount)
	}

	// 2. Navigate away to 统计, then click 会话 -> should navigate back to RouteChat without re-triggering ReturnChatHome.
	if err := tt.Click("统计"); err != nil {
		t.Fatalf("click 统计: %v", err)
	}
	st.Update(func(s *state.State) {
		s.Noosphere.ChatHomeActive = false
	})
	tt.Frame()

	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话 from analytics: %v", err)
	}
	if returnHomeCount != 1 {
		t.Fatalf("expected OnReturnChatHome still 1 when returning from another route, got %d", returnHomeCount)
	}
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat {
		t.Fatalf("expected active route RouteChat, got %q", rt)
	}
	if len(navCalls) == 0 || navCalls[len(navCalls)-1] != state.RouteChat {
		t.Fatalf("expected last navigation to RouteChat, got %v", navCalls)
	}
}

func TestNavRailHiddenAnalyticsHoverCard(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	st.SetPluginEnabled("workspace-analytics-gateway", true)

	var usageHits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/analytics/usage" && r.URL.Query().Get("range") == "today" {
			mu.Lock()
			usageHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.DirectUsageResponse{
				Range:   "today",
				Surface: "all",
				Summary: api.DirectUsageSummary{
					Requests:    142,
					TotalTokens: 12_840_000,
				},
				Models: []api.DirectUsageModelRow{
					{Provider: "antigravity", Model: "gemini-3-pro", Requests: 78, TotalTokens: 7_420_000},
					{Provider: "antigravity", Model: "claude-opus-4-6", Requests: 44, TotalTokens: 4_120_000},
					{Provider: "codex", Model: "gpt-5.4", Requests: 20, TotalTokens: 1_300_000},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := api.NewClient(api.Config{BaseURL: srv.URL})
	cb := sidebar.Callbacks{}
	rail := sidebar.NewNavRail(st, client, cb)
	sb := sidebar.NewSidebar(st, client, cb)
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 960, 760, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	rect, ok := tt.Find("统计")
	if !ok {
		t.Fatalf("could not find 统计 button; texts=%v", tt.Texts())
	}

	// Hover over 统计 and advance past openDelay (140ms).
	tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Advance(180 * time.Millisecond)

	waitForTesterText(t, tt, "今日模型用量", 3*time.Second)
	waitForTesterText(t, tt, "gemini-3-pro", 3*time.Second)

	for _, want := range []string{"142 次请求", "1,284 万 Token", "claude-opus-4-6", "742 万"} {
		if !tt.HasText(want) {
			t.Fatalf("analytics hover card missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Move pointer inside the floating card and advance 500ms: card must stay open.
	cardRect, ok := tt.Find("今日模型用量")
	if !ok {
		t.Fatalf("could not locate 今日模型用量 inside hover card")
	}
	tt.MoveTo(ui.Point{X: cardRect.X + 20, Y: cardRect.Y + 20})
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("今日模型用量") {
		t.Fatalf("analytics hover card closed unexpectedly while pointer hovered inside card")
	}

	// Move pointer far away and advance past closeDelay (200ms): card must dismiss cleanly.
	tt.MoveTo(ui.Point{X: 820, Y: 680})
	tt.Advance(260 * time.Millisecond)
	if tt.HasText("今日模型用量") {
		t.Fatalf("analytics hover card should dismiss after pointer leaves")
	}

	mu.Lock()
	hits := usageHits
	mu.Unlock()
	if hits < 1 {
		t.Fatalf("expected GET /api/v1/analytics/usage?range=today to be called")
	}
	assertCleanReactivity(t, tt)
}

func TestNavRailHiddenAccountsHoverCardAndSwitch(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()

	var (
		mu             sync.Mutex
		switchedToID   string
		switchedForced bool
		currentAccID   = "acc-1"
	)
	resetTS := fixedNow.Add(3*time.Hour + 25*time.Minute).Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/agy-accounts" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			var body struct {
				Action        string `json:"action"`
				AccountID     string `json:"account_id"`
				ConfirmActive bool   `json:"confirm_active"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Action == "switch" {
				mu.Lock()
				switchedToID = body.AccountID
				switchedForced = body.ConfirmActive
				currentAccID = body.AccountID
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(api.AccountSwitchResult{AccountID: body.AccountID, Restarted: false})
				return
			}
		}

		q := r.URL.Query()
		envID := q.Get("environment_id")
		accID := q.Get("account_id")
		if envID != "" && accID != "" {
			if accID == "acc-1" {
				_ = json.NewEncoder(w).Encode(api.AgyQuota{
					Plan: "Google AI Ultra",
					AsOf: fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
					Groups: []api.AgyQuotaGroup{
						{
							Name: "Gemini Models",
							Buckets: []api.AgyQuotaBucket{
								{ID: "g-5h", Name: "5h", Window: "5h", RemainingFraction: 0.88, ResetAt: resetTS},
							},
						},
						{
							Name: "Claude and GPT models",
							Buckets: []api.AgyQuotaBucket{
								{ID: "c-5h", Name: "5h", Window: "5h", RemainingFraction: 0.64, ResetAt: resetTS},
							},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(api.AgyQuota{
				Plan: "Google AI Pro",
				AsOf: fixedNow.Add(-12 * time.Minute).Format(time.RFC3339),
				Groups: []api.AgyQuotaGroup{
					{
						Name: "Gemini Models",
						Buckets: []api.AgyQuotaBucket{
							{ID: "g-5h", Name: "5h", Window: "5h", RemainingFraction: 0.22, ResetAt: resetTS},
						},
					},
				},
			})
			return
		}
		if envID != "" {
			mu.Lock()
			cur := currentAccID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.AgyAccountState{
				CurrentAccountID:       cur,
				QuotaSupported:         true,
				IsolatedQuotaSupported: true,
			})
			return
		}
		mu.Lock()
		cur := currentAccID
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []api.AgyAccount{
				{ID: "acc-1", Name: "主工作账号", Current: cur == "acc-1"},
				{ID: "acc-2", Name: "备用 Ultra 账号", Current: cur == "acc-2"},
			},
		})
	}))
	defer srv.Close()

	client := api.NewClient(api.Config{BaseURL: srv.URL})
	var jumpedPlatform, jumpedEnv string
	cb := sidebar.Callbacks{
		OnOpenAccountTarget: func(platform, envID string) {
			jumpedPlatform = platform
			jumpedEnv = envID
		},
	}
	rail := sidebar.NewNavRail(st, client, cb)
	sb := sidebar.NewSidebar(st, client, cb)
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 1024, 780, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	rect, ok := tt.Find("账号")
	if !ok {
		t.Fatalf("could not find 账号 button; texts=%v", tt.Texts())
	}

	// Hover 账号 and advance past openDelay.
	tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Advance(180 * time.Millisecond)

	waitForTesterText(t, tt, "Antigravity 额度", 3*time.Second)
	waitForTesterText(t, tt, "主工作账号", 3*time.Second)
	waitForTesterText(t, tt, "88%", 3*time.Second)

	for _, want := range []string{"本机", "刷新额度", "Ultra", "当前使用", "备用 Ultra 账号", "5 小时", "Gemini", "Claude / GPT", "64%", "切换"} {
		if !tt.HasText(want) {
			t.Fatalf("accounts hover card missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Move pointer onto 切换 button inside the hover card & click it (active session is running -> triggers inline confirmation).
	swRect, ok := tt.Find("切换")
	if !ok {
		t.Fatalf("could not locate 切换 button inside accounts hover card")
	}
	tt.MoveTo(ui.Point{X: swRect.X + swRect.W/2, Y: swRect.Y + swRect.H/2})
	tt.Advance(240 * time.Millisecond)
	if !tt.HasText("Antigravity 额度") {
		t.Fatalf("accounts hover card dismissed while hovering 切换 button")
	}
	tt.ClickAt(ui.Point{X: swRect.X + swRect.W/2, Y: swRect.Y + swRect.H/2})
	tt.Frame()

	if !tt.HasText("确认切换") {
		t.Fatalf("expected inline confirmation strip when switching while session is running; texts=%v", tt.Texts())
	}
	if err := tt.Click("确认切换"); err != nil {
		t.Fatalf("click 确认切换: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		mu.Lock()
		got := switchedToID
		forced := switchedForced
		mu.Unlock()
		if got == "acc-2" && forced {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if switchedToID != "acc-2" || !switchedForced {
		t.Fatalf("expected switch POST for acc-2 (force=true), got id=%q force=%v", switchedToID, switchedForced)
	}
	mu.Unlock()

	// Clicking 账号 button itself jumps with active session platform & env.
	if err := tt.Click("账号"); err != nil {
		t.Fatalf("click 账号: %v", err)
	}
	if jumpedPlatform != "agy" || jumpedEnv != "local" {
		t.Fatalf("expected OnOpenAccountTarget(agy, local), got (%q, %q)", jumpedPlatform, jumpedEnv)
	}
	assertCleanReactivity(t, tt)
}

func TestNavRailHiddenCollapsedSidebarPeekAndLiveDots(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	st.Update(func(s *state.State) {
		s.Sidebar.Collapsed = true
	})

	var sb *sidebar.Sidebar
	cb := sidebar.Callbacks{
		IsMeetingRecording: func() bool { return true },
		IsGroupsBusy:       func() bool { return true },
		RenderPeekContent: func() {
			if sb != nil {
				sb.ViewPeekContent()
			}
		},
	}
	rail := sidebar.NewNavRail(st, nil, cb)
	sb = sidebar.NewSidebar(st, nil, cb)
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 960, 760, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)
	tt.Advance(220 * time.Millisecond) // finish sidebar collapse animation

	if tt.HasText("Astrorder Core") {
		t.Fatalf("collapsed sidebar should not display project tree before hover-peek")
	}

	// Hover 会话 button while sidebar is collapsed -> Peek Overlay opens!
	chatRect, ok := tt.Find("会话")
	if !ok {
		t.Fatalf("could not find 会话 button")
	}
	tt.MoveTo(ui.Point{X: chatRect.X + chatRect.W/2, Y: chatRect.Y + chatRect.H/2})
	tt.Advance(180 * time.Millisecond)

	for _, want := range []string{"项目会话", "固定侧栏", "Astrorder Core", "会话 Alpha"} {
		if !tt.HasText(want) {
			t.Fatalf("collapsed sidebar hover-peek missing %q; texts=%v", want, tt.Texts())
		}
	}

	// Click 固定侧栏 inside peek overlay -> uncollapses sidebar permanently!
	if err := tt.Click("固定侧栏"); err != nil {
		t.Fatalf("click 固定侧栏: %v", err)
	}
	var collapsed bool
	st.Read(func(s *state.State) { collapsed = s.Sidebar.Collapsed })
	if collapsed {
		t.Fatalf("expected clicking 固定侧栏 to uncollapse sidebar")
	}

	// Verify live indicator tooltips exist cleanly (sanity check via accessibility tree).
	st.SetPluginEnabled("workspace-groups", true)
	tt.Frame()
	accAll := tt.AccessAll()
	var foundMeetingRec, foundGroupsBusy bool
	for _, a := range accAll {
		if strings.Contains(a.Name, "会议") {
			foundMeetingRec = true
		}
		if strings.Contains(a.Name, "群聊") {
			foundGroupsBusy = true
		}
	}
	if !foundMeetingRec || !foundGroupsBusy {
		t.Fatalf("expected 会议 and 群聊 accessible buttons with live status indicators")
	}
	assertCleanReactivity(t, tt)
}
