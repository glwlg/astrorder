package shell

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

// TestWebViewFivePluginRoutesAndZeroIdleRelease verifies end-to-end WebView plugin routing
// plus Task #15 updates:
//  1. Clicking 通道/工位/哨兵/算力 in NavRail opens RoutePluginPage backed by bridge.WebHost
//     with exact ?embed=1&theme=light|dark URLs and highlights ONLY the active NavRail icon.
//  2. Task #15: 化身 MUST NOT appear in Left NavRail even when workspace-noosphere-avatar is enabled.
//  3. resolvePluginToRouteOrViewer resolves all 5 plugins cleanly; opening workspace-noosphere-avatar
//     via OpenPluginBySummary or Quick HUD launches the 100% fullscreen overlay (NOT RoutePluginPage).
//  4. Returning to Chat (or any native route) releases WebHost immediately (zero idle WebView2).
//  5. Core native workspaces (识海 Pulse/Flow/Self/Council/Constellation/Codex, 矩阵, 账号,
//     统计, 会议, 群聊, Bot) stay 100% native.
func TestWebViewFivePluginRoutesAndZeroIdleRelease(t *testing.T) {
	ui.TakeTurn(t)
	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.Dark = false
		s.PerfHUDVisible = false
		s.EnabledPlugins["workspace-noosphere"] = true
		s.EnabledPlugins["workspace-noosphere-avatar"] = true
		s.EnabledPlugins["workspace-collab-stage"] = true
		s.EnabledPlugins["colab-compute"] = true
	})

	client := api.NewClientWithHTTP("http://127.0.0.1:30001", "webview-route-token", nil)
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 0, 2)

	// Task #15: Left NavRail MUST NOT contain 化身 even when workspace-noosphere-avatar is enabled!
	if err := tt.Click("化身"); err == nil {
		t.Fatalf("Task #15: 化身 must NOT appear in Left NavRail")
	}

	// 1. NavRail clicks for the 4 NavRail WebView-routed plugins
	navCases := []struct {
		navLabel  string
		pluginID  string
		pageID    string
		wantPath  string
		wantTitle string
	}{
		{"通道", "im-bridge", "imBridge", "/im-bridge", "消息通道"},
		{"工位", "workspace-collab-stage", "studio", "/studio", "工位大厅"},
		{"哨兵", "web-sentinel", "webSentinel", "/web-sentinel", "网页哨兵"},
		{"算力", "colab-compute", "colabCompute", "/colab-compute", "Colab 算力台"},
	}

	isOrangeAccent := func(lbl string) bool {
		r, ok := tt.Find(lbl)
		if !ok {
			return false
		}
		img := tt.Image()
		yMin := max(0, int(r.Y)+10)
		yMax := min(img.Bounds().Max.Y-1, int(r.Y+r.H)-10)
		for y := yMin; y <= yMax; y++ {
			for x := 5; x <= 8; x++ {
				px := img.RGBAAt(x, y)
				if px.R > 190 && px.G > 60 && px.G < 120 && px.B < 60 {
					return true
				}
			}
		}
		return false
	}

	for _, tc := range navCases {
		if err := tt.Click(tc.navLabel); err != nil {
			t.Fatalf("click NavRail %q: %v", tc.navLabel, err)
		}
		settleFrames(tt, 0, 2)

		rt, sub := st.CurrentRoute()
		if rt != state.RoutePluginPage || sub != tc.pageID {
			t.Fatalf("NavRail %q -> route=(%q,%q), want (plugin_page,%q)", tc.navLabel, rt, sub, tc.pageID)
		}
		var activePG state.ActivePluginPage
		st.Read(func(s *state.State) { activePG = s.ActivePluginPage })
		if activePG.PluginID != tc.pluginID {
			t.Fatalf("NavRail %q ActivePluginPage.PluginID=%q, want %q", tc.navLabel, activePG.PluginID, tc.pluginID)
		}

		// Verify resolved WebHost URL includes canonical path, embed=1, theme=light, and backend token.
		spec := viewerSpecFromActivePluginPage(activePG)
		resolved := wb.PluginHost().ResolveTargetURL(spec)
		parsed, err := url.Parse(resolved)
		if err != nil {
			t.Fatalf("parse resolved URL %q: %v", resolved, err)
		}
		if parsed.Path != tc.wantPath || parsed.Query().Get("embed") != "1" || parsed.Query().Get("theme") != "light" || parsed.Query().Get("token") != "webview-route-token" {
			t.Fatalf("NavRail %q resolved URL = %q, want path=%q embed=1 theme=light token=...", tc.navLabel, resolved, tc.wantPath)
		}
		if !tt.HasText(tc.wantTitle) {
			t.Fatalf("NavRail %q plugins_host toolbar missing title %q; texts=%v", tc.navLabel, tc.wantTitle, tt.Texts())
		}

		// Verify ONLY this NavRail icon has the Braun orange active highlight!
		if !isOrangeAccent(tc.navLabel) {
			t.Fatalf("NavRail %q must show Braun orange active highlight on RoutePluginPage", tc.navLabel)
		}
		for _, peer := range navCases {
			if peer.navLabel != tc.navLabel && isOrangeAccent(peer.navLabel) {
				t.Fatalf("while %q is active, peer %q must NOT be highlighted", tc.navLabel, peer.navLabel)
			}
		}

		// Dark mode updates resolved URL to theme=dark immediately.
		st.SetDark(true)
		darkResolved := wb.PluginHost().ResolveTargetURL(spec)
		dp, _ := url.Parse(darkResolved)
		if dp.Query().Get("theme") != "dark" || dp.Query().Get("embed") != "1" {
			t.Fatalf("NavRail %q dark resolved URL = %q, want embed=1&theme=dark", tc.navLabel, darkResolved)
		}
		st.SetDark(false)
	}

	// Capture verification screenshots under our own brain dir when requested (or default env).
	if snapDir := os.Getenv("WEBVIEW_ROUTES_SNAPSHOT_DIR"); snapDir != "" {
		if err := os.MkdirAll(snapDir, 0o755); err == nil {
			_ = tt.Click("通道")
			settleFrames(tt, 0, 2)
			saveSnapshotPNG(t, snapDir, "webview_route_im_bridge_light.png", tt.Image())

			st.SetDark(true)
			_ = tt.Click("工位")
			settleFrames(tt, 0, 2)
			saveSnapshotPNG(t, snapDir, "webview_route_studio_dark.png", tt.Image())
			st.SetDark(false)
			settleFrames(tt, 0, 1)
		}
	}

	// 2. Returning to Chat releases WebHost immediately (zero idle WebView2 RAM).
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话 to return from RoutePluginPage: %v", err)
	}
	settleFrames(tt, 0, 2)
	if rt, _ := st.CurrentRoute(); rt != state.RouteChat {
		t.Fatalf("expected RouteChat after clicking 会话, got %q", rt)
	}
	if wb.WebHost().Active() || wb.WebHost().CurrentURL() != "" {
		t.Fatalf("WebHost must be completely released after returning to Chat (active=%v url=%q)",
			wb.WebHost().Active(), wb.WebHost().CurrentURL())
	}

	// 3. resolvePluginToRouteOrViewer resolves all 4 NavRail WebView plugins to RoutePluginPage,
	//    and workspace-noosphere-avatar to the fullscreen Avatar overlay (Task #15)!
	for _, tc := range navCases {
		rt, sub, viewer := resolvePluginToRouteOrViewer(api.PluginSummary{ID: tc.pluginID, Name: tc.wantTitle})
		if rt != "" || sub != "" || viewer == nil || viewer.PluginID != tc.pluginID {
			t.Fatalf("resolvePluginToRouteOrViewer(%q) = (%q,%q,%+v), want WebView viewer", tc.pluginID, rt, sub, viewer)
		}
		wb.OpenPluginBySummary(api.PluginSummary{ID: tc.pluginID, Name: tc.wantTitle})
		settleFrames(tt, 0, 1)
		if gotRt, _ := st.CurrentRoute(); gotRt != state.RoutePluginPage {
			t.Fatalf("OpenPluginBySummary(%q) route = %q, want RoutePluginPage", tc.pluginID, gotRt)
		}
	}
	wb.OpenPluginBySummary(api.PluginSummary{ID: "workspace-noosphere-avatar", Name: "识海化身"})
	settleFrames(tt, 0, 2)
	if !wb.NoosphereAvatarOpen() {
		t.Fatalf("OpenPluginBySummary(workspace-noosphere-avatar) must open fullscreen Noosphere Avatar overlay")
	}
	wb.CloseNoosphereAvatar()
	settleFrames(tt, 0, 1)

	nativeChecks := []struct {
		pluginID  string
		wantRoute state.Route
		wantSub   string
	}{
		{"workspace-noosphere", state.RouteNoosphere, state.NoosphereTabPulse},
		{"workspace-meetings", state.RouteMeetings, ""},
		{"workspace-monitor", state.RouteOps, state.OpsTabMonitor},
		{"workspace-agent-accounts", state.RouteOps, state.OpsTabAccounts},
		{"workspace-analytics-gateway", state.RouteOps, state.OpsTabAnalytics},
		{"workspace-groups", state.RouteCollab, state.CollabTabGroups},
	}
	for _, nc := range nativeChecks {
		rt, sub, viewer := resolvePluginToRouteOrViewer(api.PluginSummary{ID: nc.pluginID})
		if rt != nc.wantRoute || sub != nc.wantSub || viewer != nil {
			t.Fatalf("resolvePluginToRouteOrViewer(%q) = (%q,%q,%+v), want native (%q,%q,nil)",
				nc.pluginID, rt, sub, viewer, nc.wantRoute, nc.wantSub)
		}
	}

	// 4. Direct store.Navigate (simulating external callers like chat/view.go Studio button)
	//    normalizes into RoutePluginPage on next View frame.
	st.Navigate(state.RouteCollab, state.CollabTabStage)
	settleFrames(tt, 0, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RoutePluginPage || sub != "studio" {
		t.Fatalf("direct store.Navigate(collab,stage) normalized to (%q,%q), want (plugin_page,studio)", rt, sub)
	}

	// 5. All 5 native Noosphere tabs (including Flow/Self) remain 100% native.
	for _, nooTab := range []string{
		state.NoosphereTabPulse,
		state.NoosphereTabFlow,
		state.NoosphereTabSelf,
		state.NoosphereTabCouncil,
		state.NoosphereTabConstellation,
		state.NoosphereTabCodex,
	} {
		wb.Navigate(state.RouteNoosphere, nooTab)
		settleFrames(tt, 0, 1)
		if rt, _ := st.CurrentRoute(); rt != state.RouteNoosphere {
			t.Fatalf("Noosphere tab %q must stay native RouteNoosphere, got %q", nooTab, rt)
		}
	}

	// 6. Quick HUD search & execute for 识海化身 opens 100% fullscreen Avatar overlay cleanly!
	wb.OpenQuickHUD()
	wb.hud.SetQuery("识海化身")
	settleFrames(tt, 0, 2)
	tt.Key(0, ui.KeyEnter)
	settleFrames(tt, 0, 2)
	if !wb.NoosphereAvatarOpen() {
		t.Fatalf("Quick HUD 识海化身 must open fullscreen Noosphere Avatar overlay")
	}
	tt.Key(0, ui.KeyEscape)
	settleFrames(tt, 0, 2)
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("pressing Escape must collapse fullscreen Noosphere Avatar overlay")
	}

	_ = filepath.Join("", "")
	assertCleanShellReactivity(t, tt)
}

// TestTask15FullscreenAvatarFromNoosphereChatHomeAndSelfCollapse verifies Task #15 end-to-end:
//  1. 识海化身 is removed from Left NavRail and appears as a `化身` button inside 识海会话页.
//  2. Clicking `化身` launches a 100% fullscreen overlay (NO NavRail, NO Sidebar, NO PluginHost chrome)
//     loading `/noosphere/voice?embed=1&fullscreen=1&theme=...`.
//  3. Self-collapse works via: (a) clicking `收起化身` (routing through WebHost.TriggerCloseRequest),
//     (b) direct JS->Go `WebHost.TriggerCloseRequest()`, (c) `Esc`, and (d) Mouse Back (`ui.KeyBack`),
//     immediately releasing WebHost and returning smoothly to 识海会话页!
func TestTask15FullscreenAvatarFromNoosphereChatHomeAndSelfCollapse(t *testing.T) {
	ui.TakeTurn(t)
	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.Dark = false
		s.PerfHUDVisible = false
		s.EnabledPlugins["workspace-noosphere-avatar"] = true
		s.Noosphere.ChatHomeActive = true
		s.Noosphere.ActiveView = state.NoosphereTabChat
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作",
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Slug: "work", Name: "工作", ManagedWorkspace: "/data/noosphere-realms/work"},
				{ID: "realm_life", Slug: "life", Name: "生活", ManagedWorkspace: "/data/noosphere-realms/life"},
			},
			MemoryCount:    120,
			PrincipleCount: 42,
			GeneratedAt:    "2026-12-29T00:00:00Z",
		}
	})

	client := api.NewClientWithHTTP("http://127.0.0.1:30001", "avatar-tok", nil)
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 0, 2)

	// Verify 化身 is NOT in Left NavRail (x < 60), while 识海会话页 header DOES show `识海化身` (x > 200)!
	avatarBtnRect, ok := tt.Find("识海化身")
	if !ok {
		t.Fatalf("expected 识海化身 button inside 识海会话页 header; texts=%v", tt.Texts())
	}
	if avatarBtnRect.X < 200 {
		t.Fatalf("expected 识海化身 button inside 识海会话页 top bar (x>=200), got rect=%+v", avatarBtnRect)
	}
	if r, navHasAvatar := tt.Find("化身"); navHasAvatar && r.X < 80 {
		t.Fatalf("Left NavRail (x<80) must NOT have 化身 menu item; found at rect=%+v", r)
	}

	snapDir := os.Getenv("TASK15_16_SNAPSHOT_DIR")
	if snapDir != "" {
		if err := os.MkdirAll(snapDir, 0o755); err == nil {
			saveSnapshotPNG(t, snapDir, "task15_noosphere_chat_home_avatar_btn.png", tt.Image())
		}
	}

	// Click `化身` button -> opens 100% fullscreen overlay!
	if err := tt.Click("识海化身"); err != nil {
		t.Fatalf("click 识海化身: %v", err)
	}
	settleFrames(tt, 0, 2)

	if !wb.NoosphereAvatarOpen() {
		t.Fatalf("expected Workbench.NoosphereAvatarOpen() == true after clicking 识海化身")
	}
	avatarURL := wb.NoosphereAvatarURL()
	parsed, err := url.Parse(avatarURL)
	if err != nil {
		t.Fatalf("parse avatar URL %q: %v", avatarURL, err)
	}
	if parsed.Path != "/noosphere/voice" ||
		parsed.Query().Get("embed") != "1" ||
		parsed.Query().Get("fullscreen") != "1" ||
		parsed.Query().Get("theme") != "light" ||
		parsed.Query().Get("realm") != "realm_work" ||
		parsed.Query().Get("token") != "" {
		t.Fatalf("unexpected fullscreen Avatar URL (must NOT carry plaintext ?token=): %q", avatarURL)
	}

	// Fullscreen overlay MUST fill 100% of window (1440x900) with ZERO NavRail / Sidebar / PluginHost toolbar!
	fsRect, hasFS := tt.Find("识海化身全屏视图")
	if !hasFS || fsRect.W < 1430 || fsRect.H < 890 {
		t.Fatalf("expected 100%% fullscreen Avatar container (~1440x900), got has=%v rect=%+v", hasFS, fsRect)
	}
	for _, forbidden := range []string{"会话", "通道", "工位", "在浏览器中打开", "返回工作台"} {
		if _, found := tt.Find(forbidden); found {
			t.Fatalf("fullscreen Avatar must NOT show shell/chrome item %q", forbidden)
		}
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "avatar-tok") {
			t.Fatalf("fullscreen Avatar fallback UI must NEVER leak raw auth token: %q", txt)
		}
	}

	if snapDir != "" {
		saveSnapshotPNG(t, snapDir, "task15_fullscreen_avatar_overlay.png", tt.Image())
	}

	// Collapse path (a): Click `收起化身` self-collapse button inside fullscreen view -> returns to 识海会话页!
	if err := tt.Click("收起化身"); err != nil {
		t.Fatalf("click 收起化身: %v", err)
	}
	settleFrames(tt, 0, 2)
	// NS-13: Disabling workspace-noosphere-avatar plugin blocks OpenNoosphereAvatar cleanly.
	st.SetPluginEnabled("workspace-noosphere-avatar", false)
	wb.OpenNoosphereAvatar("realm_work")
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("OpenNoosphereAvatar MUST be blocked when workspace-noosphere-avatar plugin is disabled")
	}
	st.SetPluginEnabled("workspace-noosphere-avatar", true)
	settleFrames(tt, 0, 2)
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("expected Avatar collapsed after clicking 收起化身")
	}
	if wb.WebHost().Active() || wb.WebHost().CurrentURL() != "" {
		t.Fatalf("WebHost must be released immediately after Avatar self-collapse")
	}
	var stillChatHome bool
	st.Read(func(s *state.State) { stillChatHome = s.Noosphere.ChatHomeActive })
	if !stillChatHome {
		t.Fatalf("expected smooth return to 识海会话页 (ChatHomeActive=true) after Avatar collapse")
	}

	// Collapse path (b): Direct JS->Go bridge `WebHost.TriggerCloseRequest()`
	wb.OpenNoosphereAvatar("realm_work")
	settleFrames(tt, 0, 1)
	wb.WebHost().TriggerCloseRequest()
	settleFrames(tt, 0, 1)
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("expected WebHost.TriggerCloseRequest() to collapse Avatar immediately")
	}

	// Collapse path (c): Escape key
	wb.OpenNoosphereAvatar("realm_work")
	settleFrames(tt, 0, 1)
	tt.Key(0, ui.KeyEscape)
	settleFrames(tt, 0, 1)
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("expected Escape key to collapse Avatar immediately")
	}

	// Collapse path (d): Mouse Back (`ui.KeyBack`)
	wb.OpenNoosphereAvatar("realm_work")
	settleFrames(tt, 0, 1)
	tt.Key(0, ui.KeyBack)
	settleFrames(tt, 0, 1)
	if wb.NoosphereAvatarOpen() {
		t.Fatalf("expected ui.KeyBack to collapse Avatar immediately")
	}
	assertCleanShellReactivity(t, tt)
}

// TestTask16NoosphereNewChatPreservesHistoryAndConfiguresAgentModelEffortPermission verifies Task #16 end-to-end:
//  1. Clicking `+ 新对话` in 识海会话页 opens a Braun ET66 configurator allowing selection of
//     Agent, Model, Reasoning Effort (思考度), and Permission (权限).
//  2. Confirming sends exact `agent_id`, `provider`, `model`, `effort`, `noosphere_realm_id` to
//     `POST /api/v1/sessions` and exact permission `mode` to `POST /api/v1/sessions/{id}/approval-mode`.
//  3. Old conversation turns from the previous realm session stay visible in-page above a crisp
//     `"── 以上为上一轮识海对话记录 ──"` divider — NEVER replaced by a blank `New Session` view!
func TestTask16NoosphereNewChatPreservesHistoryAndConfiguresAgentModelEffortPermission(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu             sync.Mutex
		gotCreateReq   api.CreateSessionRequest
		gotApprovalReq map[string]any
		createCalled   bool
		approvalCalled bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/concierge/state":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "realm_work",
				StewardSessionKey: "ag-agy::s-old-work",
				RealmSessionKeys:  map[string]string{"realm_work": "ag-agy::s-old-work"},
				Settings: map[string]any{
					"bound_agent_id":  "ag-agy",
					"bound_workspace": "/data/noosphere-realms/work",
				},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/noosphere/realms/"):
			_ = json.NewEncoder(w).Encode(api.NoosphereRealmWorkspaceInfo{
				Workspace: "/data/noosphere-realms/work",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models"):
			aid := r.URL.Query().Get("agent_id")
			if aid == "ag-claude" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.ModelChoice{
						{Provider: "anthropic", Model: "claude-opus-4-6", Label: "Claude Opus 4.6"},
						{Provider: "anthropic", Model: "claude-sonnet-4-6", Label: "Claude Sonnet 4.6"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.ModelChoice{
					{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
					{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
					{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
				},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/model"):
			_ = json.NewEncoder(w).Encode(api.SessionModelBinding{
				Provider: "anthropic",
				Model:    "claude-opus-4-6",
				Effort:   "xhigh",
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.Message{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/sessions":
			var req api.CreateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			gotCreateReq = req
			createCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.Session{
				ID:                      "s-new-work-2",
				AgentID:                 req.AgentID,
				Title:                   "识海 · 工作（新轮次）",
				Workspace:               req.Workspace,
				ProjectName:             req.ProjectName,
				Status:                  "idle",
				SelectedModelProvider:   req.Provider,
				SelectedModel:           req.Model,
				SelectedReasoningEffort: req.Effort,
				UpdatedAt:               "2026-12-29T11:50:00Z",
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/approval-mode"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotApprovalReq = body
			approvalCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/concierge/settings":
			_ = json.NewEncoder(w).Encode(api.ConciergeLiveState{
				BoundMode:         true,
				ActiveRealmID:     "realm_work",
				StewardSessionKey: "ag-claude::s-new-work-2",
				RealmSessionKeys:  map[string]string{"realm_work": "ag-claude::s-new-work-2"},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Dark = false
		s.Connected = true
		s.ActiveRoute = state.RouteChat
		s.Noosphere.ChatHomeActive = true
		s.Noosphere.ActiveView = state.NoosphereTabChat
		s.Noosphere.ActiveRealmID = "realm_work"
		s.Noosphere.Glance = api.NoosphereGlance{
			ActiveRealmID:   "realm_work",
			ActiveRealmName: "工作",
			Realms: []api.NoosphereRealm{
				{ID: "realm_work", Slug: "work", Name: "工作", ManagedWorkspace: "/data/noosphere-realms/work"},
				{ID: "realm_life", Slug: "life", Name: "生活", ManagedWorkspace: "/data/noosphere-realms/life"},
			},
			MemoryCount:    120,
			PrincipleCount: 42,
			GeneratedAt:    "2026-12-29T10:00:00Z",
		}
		s.Noosphere.Concierge = &api.ConciergeLiveState{
			BoundMode:         true,
			ActiveRealmID:     "realm_work",
			StewardSessionKey: "ag-agy::s-old-work",
			RealmSessionKeys:  map[string]string{"realm_work": "ag-agy::s-old-work"},
		}
		s.Agents["ag-agy"] = api.Agent{ID: "ag-agy", Kind: "antigravity", Name: "Antigravity", Status: "ready"}
		s.Agents["ag-claude"] = api.Agent{ID: "ag-claude", Kind: "claude", Name: "Claude Code", Status: "ready"}
		s.Agents["ag-codex"] = api.Agent{ID: "ag-codex", Kind: "codex", Name: "Codex", Status: "ready"}

		oldKey := api.ScopeKey("ag-agy", "s-old-work")
		s.Sessions[oldKey] = api.Session{
			ID:        "s-old-work",
			AgentID:   "ag-agy",
			Title:     "识海 · 工作（Q4 架构复盘）",
			Workspace: "/data/noosphere-realms/work",
			Status:    "idle",
			UpdatedAt: "2026-12-29T10:30:00Z",
		}
		s.Sessions[api.ScopeKey("ag-claude", "s-claude-probe")] = api.Session{
			ID:        "s-claude-probe",
			AgentID:   "ag-claude",
			Title:     "Claude Probe",
			Workspace: "/ws/probe",
			Status:    "idle",
			UpdatedAt: "2026-12-29T09:00:00Z",
		}
		s.ActiveSessionKey = oldKey
		s.MessagesLoaded[oldKey] = true
		s.Messages[oldKey] = []api.Message{
			{
				ID:        "m-old-u1",
				SessionID: "s-old-work",
				AgentID:   "ag-agy",
				Role:      "user",
				Kind:      "message",
				Text:      "请帮我整理 Q4 架构升级路线图与关键里程碑。",
				CreatedAt: "2026-12-29T10:28:00Z",
			},
			{
				ID:        "m-old-a1",
				SessionID: "s-old-work",
				AgentID:   "ag-agy",
				Role:      "assistant",
				Kind:      "message",
				Text:      "已整理三阶段升级路线：1) 内核服务解耦；2) 识海跨轮次历史持久化；3) 灵动岛统一通知中心。",
				CreatedAt: "2026-12-29T10:29:00Z",
			},
		}
		s.Composer.SelectedProvider = "antigravity"
		s.Composer.SelectedModel = "gemini-neon-high"
		s.Composer.SelectedEffort = "high"
		s.Composer.ApprovalMode = "auto"
		s.Composer.ModelChoices = []api.ModelChoice{
			{Provider: "antigravity", Model: "gemini-neon-low", Label: "Gemini Neon (low)"},
			{Provider: "antigravity", Model: "gemini-neon-high", Label: "Gemini Neon (high)"},
			{Provider: "antigravity", Model: "gemini-neon-xhigh", Label: "Gemini Neon (xhigh)"},
		}
	})

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := NewWorkbench(st, client, nil)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 0, 2)

	// Open `+ 新对话` configurator popover
	if err := tt.Click("新建识海对话"); err != nil {
		t.Fatalf("click 新建识海对话: %v", err)
	}
	settleFrames(tt, 0, 2)

	// Switch Agent to Claude Code -> triggers async model fetch from mock backend
	updatedCh := make(chan struct{}, 16)
	unsub := st.Subscribe(func() {
		select {
		case updatedCh <- struct{}{}:
		default:
		}
	})
	defer unsub()

	if err := tt.Click("选择 Agent Claude Code"); err != nil {
		t.Fatalf("select Claude Code: %v", err)
	}
	deadline := time.After(3 * time.Second)
	for {
		tt.Frame()
		if tt.HasText("Claude Opus 4.6") {
			break
		}
		select {
		case <-updatedCh:
		case <-deadline:
			t.Fatalf("timed out waiting for Claude Code model list; texts=%v", tt.Texts())
		}
	}

	if err := tt.Click("选择模型 Claude Opus 4.6"); err != nil {
		t.Fatalf("select Claude Opus 4.6: %v", err)
	}
	if err := tt.Click("思考度 超高"); err != nil {
		t.Fatalf("select effort 超高: %v", err)
	}
	if err := tt.Click("权限 需审批"); err != nil {
		t.Fatalf("select permission 需审批: %v", err)
	}
	settleFrames(tt, 0, 2)

	snapDir := os.Getenv("TASK15_16_SNAPSHOT_DIR")
	if snapDir != "" {
		if err := os.MkdirAll(snapDir, 0o755); err == nil {
			saveSnapshotPNG(t, snapDir, "task16_new_chat_configurator_popover.png", tt.Image())
		}
	}

	// Confirm creating the new Noosphere conversation!
	if err := tt.Click("确认开启新对话"); err != nil {
		t.Fatalf("click 确认开启新对话: %v", err)
	}

	deadline = time.After(4 * time.Second)
	for {
		tt.Frame()
		var activeKey string
		st.Read(func(s *state.State) { activeKey = s.ActiveSessionKey })
		if activeKey == api.ScopeKey("ag-claude", "s-new-work-2") {
			break
		}
		select {
		case <-updatedCh:
		case <-deadline:
			t.Fatalf("timed out waiting for new session s-new-work-2 to activate")
		}
	}
	settleFrames(tt, 0, 3)

	// 1. Verify exact backend API payloads for Agent / Model / Effort / Permission
	mu.Lock()
	cCalled, cReq := createCalled, gotCreateReq
	aCalled, aReq := approvalCalled, gotApprovalReq
	mu.Unlock()
	if !cCalled {
		t.Fatalf("expected POST /api/v1/sessions to be called")
	}
	if cReq.AgentID != "ag-claude" || cReq.Provider != "anthropic" || cReq.Model != "claude-opus-4-6" ||
		cReq.Effort != "xhigh" || cReq.NoosphereRealmID != "realm_work" ||
		cReq.MigrateSchedulesFromSessionID != "s-old-work" {
		t.Fatalf("unexpected CreateSessionRequest: %+v", cReq)
	}
	if !aCalled || aReq["mode"] != "manual" || aReq["agent_id"] != "ag-claude" {
		t.Fatalf("expected SetSessionApprovalMode(manual, ag-claude), got called=%v body=%+v", aCalled, aReq)
	}

	// 2. Verify old conversation turns ARE PRESERVED IN-PAGE above the hairline divider (NOT blank New Session!)
	if !tt.HasText("请帮我整理 Q4 架构升级路线图与关键里程碑。") {
		t.Fatalf("old user message must stay visible in-page after + 新对话; texts=%v", tt.Texts())
	}
	if !tt.HasText("已整理三阶段升级路线") {
		t.Fatalf("old assistant reply must stay visible in-page after + 新对话; texts=%v", tt.Texts())
	}
	if !tt.HasText("以上为上一轮识海对话记录") {
		t.Fatalf("expected prior-session divider text in-page; texts=%v", tt.Texts())
	}
	if tt.HasText("New Session") {
		t.Fatalf("must NEVER replace prior Noosphere conversation with empty 'New Session' view")
	}

	if snapDir != "" {
		saveSnapshotPNG(t, snapDir, "task16_preserved_history_after_new_chat.png", tt.Image())
	}
	assertCleanShellReactivity(t, tt)
}
