package sidebar_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/sidebar"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

var fixedNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func seedWorkbenchStore() *state.Store {
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"ag-agy": {
				ID:           "ag-agy",
				Kind:         "antigravity",
				Name:         "Antigravity",
				Status:       "connected",
				ConnectionID: "local",
			},
			"ag-codex": {
				ID:           "ag-codex",
				Kind:         "codex",
				Name:         "Codex · LabGPU",
				Status:       "connected",
				ConnectionID: "ssh-lab",
			},
		}
		s.Projects = []api.Project{
			{
				ID:           "proj-1",
				ProjectID:    "proj-1",
				AgentID:      "ag-agy",
				ConnectionID: "local",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				UpdatedAt:    fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "proj-2",
				ProjectID:    "proj-2",
				AgentID:      "ag-codex",
				ConnectionID: "ssh-lab",
				ProjectName:  "Remote Lab",
				Workspace:    "/srv/lab",
				UpdatedAt:    fixedNow.Add(-3 * time.Hour).Format(time.RFC3339),
			},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-agy", "s-alpha"): {
				ID:           "s-alpha",
				AgentID:      "ag-agy",
				Title:        "会话 Alpha",
				ProjectID:    "proj-1",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "running",
				UpdatedAt:    fixedNow.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-agy", "s-beta"): {
				ID:           "s-beta",
				AgentID:      "ag-agy",
				Title:        "会话 Beta",
				ProjectID:    "proj-1",
				ProjectName:  "Astrorder Core",
				Workspace:    "/work/astrorder",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-40 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-codex", "s-remote"): {
				ID:           "s-remote",
				AgentID:      "ag-codex",
				Title:        "远程训练排查",
				ProjectID:    "proj-2",
				ProjectName:  "Remote Lab",
				Workspace:    "/srv/lab",
				ConnectionID: "ssh-lab",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-48 * time.Hour).Format(time.RFC3339),
			},
			api.ScopeKey("ag-agy", "s-bot-1"): {
				ID:           "s-bot-1",
				AgentID:      "ag-agy",
				Title:        "日报助手 Bot",
				NativeKind:   "bot",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-10 * time.Minute).Format(time.RFC3339),
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-agy", "s-alpha")
		s.UnreadSessions[api.ScopeKey("ag-agy", "s-beta")] = true
		s.SessionPins[api.ScopeKey("ag-codex", "s-remote")] = true
	})
	return st
}

func assertCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads (%d): %v", len(got), got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("unexpected owned signal writes (%d): %v", len(got), got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects (%d): %v", len(got), got)
	}
}

func makeCombinedView(st *state.Store, rail *sidebar.NavRail, sb *sidebar.Sidebar) func() {
	return func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			rail.View()
			sb.View()
			ui.Box().Style(style.Grow(1), style.Height(style.Fill))
		})
	}
}

func TestNavRailAndSidebarLightDarkRendering(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere": true,
	})
	var switchedModes []string
	var perfToggled, themeToggled int

	cb := sidebar.Callbacks{
		OnSwitchMode: func(mode string) { switchedModes = append(switchedModes, mode) },
		OnOpenPerfHUD: func() {
			perfToggled++
			st.TogglePerfHUD()
		},
		OnToggleTheme: func() {
			themeToggled++
			st.ToggleTheme()
		},
	}
	rail := sidebar.NewNavRail(st, nil, cb)
	sb := sidebar.NewSidebar(st, nil, cb)

	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 680, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Light mode sanity check
	for _, want := range []string{"会话", "识海", "已连接", "Astrorder Core", "会话 Alpha", "Bot (1)"} {
		if !tt.HasText(want) {
			t.Fatalf("light mode missing expected text %q; got %v", want, tt.Texts())
		}
	}
	lightPx := tt.Image().RGBAAt(10, 10)

	// Switch to Dark mode via NavRail button
	if err := tt.Click("切换主题"); err != nil {
		t.Fatalf("click theme toggle: %v", err)
	}
	if themeToggled != 1 {
		t.Fatalf("expected OnToggleTheme called once, got %d", themeToggled)
	}
	darkPx := tt.Image().RGBAAt(10, 10)
	if lightPx == darkPx {
		t.Fatalf("expected Light and Dark nav rail background pixels to differ; both %v", lightPx)
	}

	// Switch modes: 会话 -> 识海 -> 会话
	if err := tt.Click("识海"); err != nil {
		t.Fatalf("click 识海: %v", err)
	}
	if len(switchedModes) != 1 || switchedModes[0] != "noosphere" {
		t.Fatalf("expected OnSwitchMode(noosphere), got %v", switchedModes)
	}
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话: %v", err)
	}
	if len(switchedModes) != 2 || switchedModes[1] != "chat" {
		t.Fatalf("expected OnSwitchMode(chat), got %v", switchedModes)
	}

	// Offline connection status sits at the bottom of the Session Rail footer (1:1 Sidebar.tsx)
	_ = perfToggled
	st.Update(func(s *state.State) { s.Connected = false })
	tt.Frame()
	if !tt.HasText("离线") {
		t.Fatalf("expected 离线 indicator when disconnected; texts=%v", tt.Texts())
	}

	// Collapse & expand sidebar smoothly
	if err := tt.Click("收起侧边栏"); err != nil {
		t.Fatalf("click collapse sidebar: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if tt.HasText("Astrorder Core") {
		t.Fatalf("expected sidebar content hidden after collapse; texts=%v", tt.Texts())
	}
	if err := tt.Click("展开侧边栏"); err != nil {
		t.Fatalf("click expand sidebar: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	if !tt.HasText("Astrorder Core") {
		t.Fatalf("expected sidebar content visible after expand; texts=%v", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}

func TestSidebarSearchAndQuickFilters(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	var refreshed int
	var selectedAgent, selectedSession string
	cb := sidebar.Callbacks{
		OnRefresh: func() { refreshed++ },
		OnSelectSession: func(agentID, sessionID string) {
			selectedAgent, selectedSession = agentID, sessionID
		},
	}
	rail := sidebar.NewNavRail(st, nil, cb)
	sb := sidebar.NewSidebar(st, nil, cb)

	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 720, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Quick filter: 运行中 -> only 会话 Alpha
	if err := tt.Click("运行中"); err != nil {
		t.Fatalf("click 运行中: %v", err)
	}
	if !tt.HasText("会话 Alpha") || tt.HasText("会话 Beta") {
		t.Fatalf("运行中 filter mismatch; texts=%v", tt.Texts())
	}

	// Quick filter: 未读 -> only 会话 Beta
	if err := tt.Click("未读"); err != nil {
		t.Fatalf("click 未读: %v", err)
	}
	if !tt.HasText("会话 Beta") || tt.HasText("会话 Alpha") {
		t.Fatalf("未读 filter mismatch; texts=%v", tt.Texts())
	}

	// Quick filter: 置顶 -> only 远程训练排查
	if err := tt.Click("置顶"); err != nil {
		t.Fatalf("click 置顶: %v", err)
	}
	if !tt.HasText("远程训练排查") || tt.HasText("会话 Alpha") {
		t.Fatalf("置顶 filter mismatch; texts=%v", tt.Texts())
	}

	// Quick filter: 24小时 -> excludes 远程训练排查 (48h ago)
	if err := tt.Click("24小时"); err != nil {
		t.Fatalf("click 24小时: %v", err)
	}
	if !tt.HasText("会话 Alpha") || tt.HasText("远程训练排查") {
		t.Fatalf("24小时 filter mismatch; texts=%v", tt.Texts())
	}

	// Reset to 全部
	if err := tt.Click("全部"); err != nil {
		t.Fatalf("click 全部: %v", err)
	}

	// FocusSearch & live search typing
	sb.FocusSearch()
	tt.Frame()
	if !tt.Focused("搜索会话") {
		t.Fatalf("expected FocusSearch to focus search input")
	}
	tt.Type("Beta")
	if !tt.HasText("会话 Beta") || tt.HasText("会话 Alpha") {
		t.Fatalf("search filter failed; texts=%v", tt.Texts())
	}
	if err := tt.Click("清空搜索"); err != nil {
		t.Fatalf("click clear search: %v", err)
	}
	if !tt.HasText("会话 Alpha") {
		t.Fatalf("expected clearing search to restore 会话 Alpha")
	}

	// Overflow menu: 全部标记已读 & 刷新会话列表
	if err := tt.Click("更多操作"); err != nil {
		t.Fatalf("open overflow menu: %v", err)
	}
	if err := tt.ChooseMenuItem("刷新会话列表"); err != nil {
		t.Fatalf("choose 刷新会话列表: %v", err)
	}
	if refreshed != 1 {
		t.Fatalf("expected OnRefresh called once, got %d", refreshed)
	}

	if err := tt.Click("更多操作"); err != nil {
		t.Fatalf("open overflow menu 2: %v", err)
	}
	if err := tt.ChooseMenuItem("全部标记已读"); err != nil {
		t.Fatalf("choose 全部标记已读: %v", err)
	}
	st.Read(func(s *state.State) {
		if len(s.UnreadSessions) != 0 {
			t.Fatalf("expected all unread cleared, got %v", s.UnreadSessions)
		}
	})

	// Select a session row
	if err := tt.Click("会话 Beta"); err != nil {
		t.Fatalf("click 会话 Beta: %v", err)
	}
	if selectedAgent != "ag-agy" || selectedSession != "s-beta" {
		t.Fatalf("expected OnSelectSession(ag-agy, s-beta), got (%q, %q)", selectedAgent, selectedSession)
	}

	// Verify all 5 quick filter pills sit inside the 272px sidebar without overlap or squeezing 3-char pills
	pillNames := []string{"全部", "运行中", "未读", "置顶", "24小时"}
	moreRect, hasMore := tt.Find("更多操作")
	if !hasMore || moreRect.W <= 0 {
		t.Fatalf("expected 更多操作 button visible; got %+v", moreRect)
	}
	var prevRight float32
	pillWidths := map[string]float32{}
	for _, name := range pillNames {
		r, ok := tt.Find(name)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("quick filter pill %q missing or zero-sized: %+v", name, r)
		}
		if r.X < prevRight-0.5 {
			t.Fatalf("quick filter pill %q overlaps previous pill: prevRight=%.1f curX=%.1f", name, prevRight, r.X)
		}
		if r.X+r.W > moreRect.X {
			t.Fatalf("quick filter pill %q overflows into 更多操作 button: right=%.1f moreX=%.1f", name, r.X+r.W, moreRect.X)
		}
		pillWidths[name] = r.W
		prevRight = r.X + r.W
	}
	if pillWidths["运行中"] <= pillWidths["全部"] || pillWidths["24小时"] <= pillWidths["全部"] {
		t.Fatalf("expected natural proportional pill widths (运行中/24小时 wider than 全部), got %v", pillWidths)
	}
	if outPath := os.Getenv("SIDEBAR_AUDIT_PNG"); outPath != "" {
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
	assertCleanReactivity(t, tt)
}

func TestSidebarConnectionAndAgentDropdowns(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	rail := sidebar.NewNavRail(st, nil, sidebar.Callbacks{})
	sb := sidebar.NewSidebar(st, nil, sidebar.Callbacks{})
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 720, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Filter by remote connection "LabGPU"
	if err := tt.Click("按连接筛选"); err != nil {
		t.Fatalf("open connection dropdown: %v", err)
	}
	if err := tt.Click("LabGPU"); err != nil {
		t.Fatalf("select LabGPU: %v", err)
	}
	if !tt.HasText("远程训练排查") || tt.HasText("会话 Alpha") {
		t.Fatalf("expected only remote LabGPU sessions; texts=%v", tt.Texts())
	}

	// Reset connection filter to 全部连接
	if err := tt.Click("按连接筛选"); err != nil {
		t.Fatalf("reopen connection dropdown: %v", err)
	}
	if err := tt.Click("全部连接"); err != nil {
		t.Fatalf("select 全部连接: %v", err)
	}

	// Filter by Agent "Antigravity"
	if err := tt.Click("按 Agent 筛选"); err != nil {
		t.Fatalf("open agent dropdown: %v", err)
	}
	if err := tt.Click("Antigravity"); err != nil {
		t.Fatalf("select Antigravity: %v", err)
	}
	if !tt.HasText("会话 Alpha") || tt.HasText("远程训练排查") {
		t.Fatalf("expected only Antigravity sessions; texts=%v", tt.Texts())
	}
}

func TestSidebarProjectCollapseExpandAndMoreToggle(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents["ag-1"] = api.Agent{ID: "ag-1", Kind: "antigravity", Name: "Antigravity"}
		s.Projects = []api.Project{
			{ID: "proj-many", ProjectID: "proj-many", AgentID: "ag-1", ProjectName: "大项目", Workspace: "/work/big"},
		}
		for i := 1; i <= 7; i++ {
			id := fmt.Sprintf("s-%d", i)
			s.Sessions[api.ScopeKey("ag-1", id)] = api.Session{
				ID:          id,
				AgentID:     "ag-1",
				Title:       fmt.Sprintf("任务会话 %d", i),
				ProjectID:   "proj-many",
				ProjectName: "大项目",
				Workspace:   "/work/big",
				Status:      "idle",
				UpdatedAt:   fixedNow.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339),
			}
		}
		// Add 2 bot sessions
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("bot-%d", i)
			s.Sessions[api.ScopeKey("ag-1", id)] = api.Session{
				ID:         id,
				AgentID:    "ag-1",
				Title:      fmt.Sprintf("值守 Bot %d", i),
				NativeKind: "bot",
				Status:     "idle",
				UpdatedAt:  fixedNow.Add(-time.Duration(i) * time.Minute).Format(time.RFC3339),
			}
		}
	})

	rail := sidebar.NewNavRail(st, nil, sidebar.Callbacks{})
	sb := sidebar.NewSidebar(st, nil, sidebar.Callbacks{})
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Initial: 5 sessions shown + 展开更多 (2)
	if !tt.HasText("任务会话 5") || tt.HasText("任务会话 6") {
		t.Fatalf("expected 5 sessions visible before expand-more; texts=%v", tt.Texts())
	}
	if !tt.HasText("展开更多 (2)") {
		t.Fatalf("expected 展开更多 (2); texts=%v", tt.Texts())
	}

	// Click 展开更多 (2) -> all 7 visible
	if err := tt.Click("展开更多 (2)"); err != nil {
		t.Fatalf("click 展开更多 (2): %v", err)
	}
	if !tt.HasText("任务会话 6") || !tt.HasText("任务会话 7") {
		t.Fatalf("expected 6th and 7th sessions visible after expand-more; texts=%v", tt.Texts())
	}

	// Collapse project
	if err := tt.Click("大项目"); err != nil {
		t.Fatalf("click project header to collapse: %v", err)
	}
	if tt.HasText("任务会话 1") {
		t.Fatalf("expected project sessions hidden when collapsed; texts=%v", tt.Texts())
	}

	// Expand project back
	if err := tt.Click("大项目"); err != nil {
		t.Fatalf("click project header to expand: %v", err)
	}
	if !tt.HasText("任务会话 1") {
		t.Fatalf("expected project sessions visible when re-expanded; texts=%v", tt.Texts())
	}

	// Collapse & expand Bot (2) section
	if !tt.HasText("Bot (2)") || !tt.HasText("值守 Bot 1") {
		t.Fatalf("expected Bot (2) expanded initially; texts=%v", tt.Texts())
	}
	if err := tt.Click("Bot (2)"); err != nil {
		t.Fatalf("click Bot (2) to collapse: %v", err)
	}
	if tt.HasText("值守 Bot 1") {
		t.Fatalf("expected bot sessions hidden after collapsing Bot (2)")
	}
}

func TestSidebarContextMenusAndProjectAppearanceModal(t *testing.T) {
	ui.TakeTurn(t)
	var mu sync.Mutex
	var lastAppearance map[string]*api.ProjectAppearance
	var pinCalls int
	var renamedProject, renamedSession string
	var archivedPaths, deletedPaths []string
	appearanceCh := make(chan struct{}, 4)
	renameProjCh := make(chan struct{}, 2)
	renameSessCh := make(chan struct{}, 2)
	archiveCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/preferences":
			var patch api.PreferencePatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			if patch.Appearance != nil {
				lastAppearance = patch.Appearance
				appearanceCh <- struct{}{}
			}
			if patch.SessionPins != nil {
				pinCalls++
			}
			mu.Unlock()
			resp := api.WorkspacePreferences{
				Appearance:  map[string]api.ProjectAppearance{},
				SessionPins: map[string]bool{},
			}
			for k, v := range patch.Appearance {
				if v != nil {
					resp.Appearance[k] = *v
				}
			}
			for k, v := range patch.SessionPins {
				if v {
					resp.SessionPins[k] = true
				}
			}
			_ = json.NewEncoder(w).Encode(resp)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/rename":
			var req api.RenameProjectRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			renamedProject = req.Name
			mu.Unlock()
			renameProjCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPatch && len(r.URL.Path) > len("/api/v1/sessions/"):
			var req api.UpdateSessionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			if req.Title != nil {
				renamedSession = *req.Title
			}
			mu.Unlock()
			renameSessCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && len(r.URL.Path) > len("/api/v1/sessions/"):
			mu.Lock()
			archivedPaths = append(archivedPaths, r.URL.Path)
			mu.Unlock()
			archiveCh <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete:
			mu.Lock()
			deletedPaths = append(deletedPaths, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	st := seedWorkbenchStore()
	var addedProjectCount int
	var createdTargets []string
	cb := sidebar.Callbacks{
		OnAddProject: func() { addedProjectCount++ },
		OnNewSession: func(projectID string) { createdTargets = append(createdTargets, projectID) },
	}
	rail := sidebar.NewNavRail(st, client, cb)
	sb := sidebar.NewSidebar(st, client, cb)

	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 720, 720, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// 0. Top bar "+" button opens Add Project ("新增项目"), and project inline "+" opens New Session
	if err := tt.Click("新增项目"); err != nil {
		t.Fatalf("click top + button (新增项目): %v", err)
	}
	if err := tt.Click("在 Astrorder Core 中新建会话"); err != nil {
		t.Fatalf("click project + button: %v", err)
	}
	if addedProjectCount != 1 {
		t.Fatalf("expected OnAddProject count 1, got %d", addedProjectCount)
	}
	if len(createdTargets) != 1 || createdTargets[0] != "proj-1" {
		t.Fatalf("expected OnNewSession calls ['proj-1'], got %v", createdTargets)
	}

	// 1. Project right-click -> 自定义图标与颜色 -> pick icon & color -> Save
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click project: %v", err)
	}
	menu := tt.Menu()
	if len(menu) < 3 {
		t.Fatalf("expected 3 project menu items, got %v", menu)
	}
	if err := tt.ChooseMenuItem("自定义图标与颜色"); err != nil {
		t.Fatalf("choose 自定义图标与颜色: %v", err)
	}
	if !tt.HasText("项目图标") || !tt.HasText("主题色") {
		t.Fatalf("expected appearance modal visible; texts=%v", tt.Texts())
	}
	for _, iconOpt := range sidebar.ProjectIconOptions {
		if !tt.HasText(iconOpt.Label) {
			t.Fatalf("appearance modal missing glass icon option %q", iconOpt.Label)
		}
	}
	for _, lineOpt := range sidebar.ProjectLineIconOptions {
		if !tt.HasText(lineOpt.Label) {
			t.Fatalf("appearance modal missing Lucide icon option %q", lineOpt.Label)
		}
	}
	if err := tt.Click("启航"); err != nil {
		t.Fatalf("click icon 启航: %v", err)
	}
	if err := tt.Click("颜色：翡翠"); err != nil {
		t.Fatalf("click color 翡翠: %v", err)
	}
	if err := tt.Click("保存外观"); err != nil {
		t.Fatalf("click 保存外观: %v", err)
	}

	const wantProj1Key = "project:local\x00proj-1"

	// Verify optimistic Store update under canonical sessionRailModel key
	st.Read(func(s *state.State) {
		ap := s.ProjectAppearances[wantProj1Key]
		if ap.Icon != "glass-rocket" || ap.Color != "emerald" {
			t.Fatalf("expected Store appearance glass-rocket/emerald at %q, got %+v (all=%+v)", wantProj1Key, ap, s.ProjectAppearances)
		}
	})

	// Verify HTTP wiring to client.UpdateProjectAppearance
	select {
	case <-appearanceCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for UpdateProjectAppearance HTTP PATCH")
	}
	mu.Lock()
	gotAp := lastAppearance[wantProj1Key]
	mu.Unlock()
	if gotAp == nil || gotAp.Icon != "glass-rocket" || gotAp.Color != "emerald" {
		t.Fatalf("expected PATCH appearance glass-rocket/emerald at %q, got %+v", wantProj1Key, gotAp)
	}

	// Re-open appearance modal, pick a Lucide icon ("咖啡" -> "coffee") and save!
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click project for Lucide icon: %v", err)
	}
	if err := tt.ChooseMenuItem("自定义图标与颜色"); err != nil {
		t.Fatalf("reopen appearance modal for Lucide icon: %v", err)
	}
	if err := tt.Click("咖啡"); err != nil {
		t.Fatalf("click Lucide icon 咖啡: %v", err)
	}
	if err := tt.Click("保存外观"); err != nil {
		t.Fatalf("click 保存外观 for coffee: %v", err)
	}
	select {
	case <-appearanceCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for Lucide icon UpdateProjectAppearance")
	}
	st.Read(func(s *state.State) {
		ap := s.ProjectAppearances[wantProj1Key]
		if ap.Icon != "coffee" || ap.Color != "emerald" {
			t.Fatalf("expected Store appearance coffee/emerald, got %+v", ap)
		}
	})

	// Re-open appearance modal and test 重置默认
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click project for reset: %v", err)
	}
	if err := tt.ChooseMenuItem("自定义图标与颜色"); err != nil {
		t.Fatalf("reopen appearance modal: %v", err)
	}
	if err := tt.Click("重置默认"); err != nil {
		t.Fatalf("click 重置默认: %v", err)
	}
	select {
	case <-appearanceCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for reset UpdateProjectAppearance")
	}
	st.Read(func(s *state.State) {
		if _, exists := s.ProjectAppearances[wantProj1Key]; exists {
			t.Fatalf("expected %q appearance cleared after reset", wantProj1Key)
		}
	})

	// 2. Project right-click -> 重命名项目
	if err := tt.RightClick("Astrorder Core"); err != nil {
		t.Fatalf("right-click project for rename: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名项目"); err != nil {
		t.Fatalf("choose 重命名项目: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("Astrorder Prime")
	if err := tt.Click("确认重命名"); err != nil {
		t.Fatalf("confirm project rename: %v", err)
	}
	select {
	case <-renameProjCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for RenameProject HTTP call")
	}
	if !tt.HasText("Astrorder Prime") {
		t.Fatalf("expected renamed project Astrorder Prime in sidebar; texts=%v", tt.Texts())
	}
	mu.Lock()
	rp := renamedProject
	mu.Unlock()
	if rp == "" {
		t.Fatalf("expected non-empty RenameProject payload")
	}

	// 3. Session right-click -> 置顶, 重命名, 归档, 删除
	if err := tt.RightClick("会话 Alpha"); err != nil {
		t.Fatalf("right-click session: %v", err)
	}
	if err := tt.ChooseMenuItem("置顶"); err != nil {
		t.Fatalf("choose 置顶: %v", err)
	}
	st.Read(func(s *state.State) {
		if !s.SessionPins[api.ScopeKey("ag-agy", "s-alpha")] {
			t.Fatalf("expected 会话 Alpha to be pinned")
		}
	})

	// Rename pinned session
	if err := tt.RightClick("会话 Alpha"); err != nil {
		t.Fatalf("right-click pinned session for rename: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名"); err != nil {
		t.Fatalf("choose 重命名: %v", err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("核心架构讨论")
	if err := tt.Click("确认重命名"); err != nil {
		t.Fatalf("confirm session rename: %v", err)
	}
	select {
	case <-renameSessCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for RenameSession HTTP call")
	}
	if !tt.HasText("核心架构讨论") {
		t.Fatalf("expected renamed session in sidebar; texts=%v", tt.Texts())
	}
	mu.Lock()
	rs := renamedSession
	mu.Unlock()
	if rs == "" {
		t.Fatalf("expected non-empty RenameSession payload")
	}

	// Archive session
	if err := tt.RightClick("远程训练排查"); err != nil {
		t.Fatalf("right-click session for archive: %v", err)
	}
	if err := tt.ChooseMenuItem("归档"); err != nil {
		t.Fatalf("choose 归档: %v", err)
	}
	select {
	case <-archiveCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for ArchiveSession HTTP call")
	}
	if tt.HasText("远程训练排查") {
		t.Fatalf("expected archived session hidden from sidebar")
	}

	// Delete session (SHELL-P0-01: non-worktree sessions MUST require explicit confirmation modal)
	if err := tt.RightClick("会话 Beta"); err != nil {
		t.Fatalf("right-click 会话 Beta: %v", err)
	}
	if err := tt.ChooseMenuItem("删除"); err != nil {
		t.Fatalf("choose 删除: %v", err)
	}
	if !sb.DeleteSessionModalOpen() {
		t.Fatalf("expected DeleteSessionModal open for non-worktree session")
	}
	if !tt.HasText("会话 Beta") {
		t.Fatalf("expected 会话 Beta to remain in sidebar before confirmation")
	}
	if err := tt.Click("确认删除会话"); err != nil {
		t.Fatalf("click 确认删除会话: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if !sb.DeleteSessionModalOpen() && !tt.HasText("会话 Beta") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if tt.HasText("会话 Beta") {
		t.Fatalf("expected 会话 Beta removed after confirmed delete")
	}
	assertCleanReactivity(t, tt)
}

func TestSidebarLiveProjectAppearanceKeysAndCustomIcons(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"ag-ssh-a": {
				ID:           "ag-ssh-a",
				Kind:         "antigravity",
				Name:         "Antigravity · GPU-A",
				SourceID:     "ssh-c5f75ce2e7c847daabe75ea7",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
			},
			"ag-ssh-b": {
				ID:           "ag-ssh-b",
				Kind:         "codex",
				Name:         "Codex · GPU-B",
				SourceID:     "ssh-1a32825b625d4eb4a7b729d5",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
			},
			"ag-local": {
				ID:           "ag-local",
				Kind:         "antigravity",
				Name:         "Antigravity",
				ConnectionID: "local",
			},
		}
		s.Projects = []api.Project{
			{
				ID:           "cat-orbit",
				SourceID:     "ssh-c5f75ce2e7c847daabe75ea7",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				AgentID:      "ag-ssh-a",
				ProjectID:    "57e845bf0fc698489151bfa42023566e",
				ProjectName:  "OrbitLab",
				Workspace:    "/srv/orbit",
				UpdatedAt:    fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-dash",
				SourceID:     "ssh-c5f75ce2e7c847daabe75ea7",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				AgentID:      "ag-ssh-a",
				ProjectID:    "169bc80fedbe88db5f3bf8cb5b115319",
				ProjectName:  "DashBoard",
				Workspace:    "/srv/dash",
				UpdatedAt:    fixedNow.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-cafe",
				SourceID:     "ssh-1a32825b625d4eb4a7b729d5",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
				AgentID:      "ag-ssh-b",
				ProjectID:    "5c998ca0-f050-4c96-ad4f-2c20b181ab82",
				ProjectName:  "CoffeeSvc",
				Workspace:    "/srv/coffee",
				UpdatedAt:    fixedNow.Add(-3 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-fallback",
				AgentID:      "ag-local",
				ConnectionID: "local",
				ProjectID:    "proj-fallback-99",
				ProjectName:  "FallbackProj",
				Workspace:    "/work/fallback",
				UpdatedAt:    fixedNow.Add(-4 * time.Minute).Format(time.RFC3339),
			},
		}
		// Workspace-only local session (no catalog project entry) matching Windows workspace key!
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-local", "s-win-ws"): {
				ID:           "s-win-ws",
				AgentID:      "ag-local",
				Title:        "Windows Packager",
				ConnectionID: "local",
				ProjectName:  "WinPkg",
				Workspace:    `C:\Users\luwei\demo`,
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
			},
		}
		s.ProjectAppearances = map[string]api.ProjectAppearance{
			"project:ssh-c5f75ce2e7c847daabe75ea7\x0057e845bf0fc698489151bfa42023566e":     {Color: "blue", Icon: "glass-orbit"},
			"project:ssh-c5f75ce2e7c847daabe75ea7\x00169bc80fedbe88db5f3bf8cb5b115319":     {Color: "blue", Icon: "dashboard"},
			"project:ssh-1a32825b625d4eb4a7b729d5\x005c998ca0-f050-4c96-ad4f-2c20b181ab82": {Color: "emerald", Icon: "coffee"},
			"workspace:connection:local\x00c:/users/luwei/demo":                            {Color: "orange", Icon: "package"},
			"project:different-source-prefix\x00proj-fallback-99":                          {Color: "violet", Icon: "terminal"},
		}
	})

	rail := sidebar.NewNavRail(st, nil, sidebar.Callbacks{})
	sb := sidebar.NewSidebar(st, nil, sidebar.Callbacks{})
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 720, 820, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	for _, projLabel := range []string{"OrbitLab", "DashBoard", "CoffeeSvc", "FallbackProj", "WinPkg"} {
		if !tt.HasText(projLabel) {
			t.Fatalf("expected project %q rendered in sidebar, texts=%v", projLabel, tt.Texts())
		}
	}

	// Verify opening "自定义图标与颜色" on WinPkg loads the exact matched workspace appearance ("软件包" / "颜色：橙色")!
	if err := tt.RightClick("WinPkg"); err != nil {
		t.Fatalf("right-click WinPkg: %v", err)
	}
	if err := tt.ChooseMenuItem("自定义图标与颜色"); err != nil {
		t.Fatalf("open appearance modal for WinPkg: %v", err)
	}
	if !tt.HasText("软件包") {
		t.Fatalf("expected appearance modal with Lucide icon 软件包, texts=%v", tt.Texts())
	}
	// Saving without changes must preserve the exact "workspace:connection:local\x00c:/users/luwei/demo" key!
	if err := tt.Click("保存外观"); err != nil {
		t.Fatalf("save WinPkg appearance: %v", err)
	}
	st.Read(func(s *state.State) {
		ap := s.ProjectAppearances["workspace:connection:local\x00c:/users/luwei/demo"]
		if ap.Icon != "package" || ap.Color != "orange" {
			t.Fatalf("expected WinPkg appearance preserved under exact workspace key, got %+v", ap)
		}
	})

	// Also verify CoffeeSvc opens & preserves its exact ssh project key.
	if err := tt.RightClick("CoffeeSvc"); err != nil {
		t.Fatalf("right-click CoffeeSvc: %v", err)
	}
	if err := tt.ChooseMenuItem("自定义图标与颜色"); err != nil {
		t.Fatalf("open appearance modal for CoffeeSvc: %v", err)
	}
	if err := tt.Click("保存外观"); err != nil {
		t.Fatalf("save CoffeeSvc appearance: %v", err)
	}
	st.Read(func(s *state.State) {
		ap := s.ProjectAppearances["project:ssh-1a32825b625d4eb4a7b729d5\x005c998ca0-f050-4c96-ad4f-2c20b181ab82"]
		if ap.Icon != "coffee" || ap.Color != "emerald" {
			t.Fatalf("expected CoffeeSvc appearance preserved under exact ssh project key, got %+v", ap)
		}
	})

	// Verify Dark theme rendering of all 5 custom project icons produces clean frame with zero panics.
	st.SetDark(true)
	tt.SetDark(true)
	tt.Frame()
}

func TestNavRailM2DestinationsBadgesAndUtilities(t *testing.T) {
	ui.TakeTurn(t)
	st := seedWorkbenchStore()
	st.Update(func(s *state.State) {
		s.Noosphere.Glance.PendingCount = 4
		s.Approvals["ap-1"] = api.Approval{
			ID:    "ap-1",
			Title: "确认部署",
			State: "pending",
		}
	})

	type navCall struct {
		route  state.Route
		subTab string
	}
	var navCalls []navCall
	var legacyModes []string
	var settingsTabs []string
	var quickHUDClicks, capsuleClicks int

	cb := sidebar.Callbacks{
		OnNavigate: func(route state.Route, subTab string) {
			navCalls = append(navCalls, navCall{route: route, subTab: subTab})
		},
		OnSwitchMode: func(mode string) {
			legacyModes = append(legacyModes, mode)
		},
		OnOpenSettings: func(tab string) {
			settingsTabs = append(settingsTabs, tab)
		},
		OnOpenQuickHUD: func() {
			quickHUDClicks++
		},
		OnToggleCapsule: func() {
			capsuleClicks++
		},
	}

	rail := sidebar.NewNavRail(st, nil, cb)
	sb := sidebar.NewSidebar(st, nil, cb)

	// Verify ALL Braun Skeuo WebP icons used by the Left NavRail decode non-nil!
	for _, skeuoName := range []string{
		"chat", "noosphere", "bot", "inbox", "monitor", "groups", "analytics",
		"accounts", "meetings", "compute", "channels", "web-sentinel", "desktop",
		"digest", "learning", "backups", "sidebar-collapse", "sidebar-expand",
		"theme-sun", "theme-moon", "settings",
	} {
		if theme.UIIconBitmap(skeuoName) == nil {
			t.Fatalf("expected non-nil Braun Skeuo WebP icon %q for Left NavRail", skeuoName)
		}
	}

	// Verify fresh-install Left NavRail only shows the 7 default destinations and hides opt-in modules!
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 900, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Artificial mega-bucket labels "协作" and "运维" MUST NOT exist on the Left NavRail!
	for _, forbidden := range []string{"协作", "运维", "分享"} {
		if tt.HasText(forbidden) {
			t.Fatalf("Left NavRail must NOT contain %q; texts=%v", forbidden, tt.Texts())
		}
	}

	// Fresh-install minimal NavRail: 3 core + 4 default-enabled workspace plugins.
	freshNavLabels := []string{"会话", "Bot", "待办", "账号", "会议", "通道", "哨兵"}
	for _, lbl := range freshNavLabels {
		if r, ok := tt.Find(lbl); !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("expected fresh-install NavRail destination %q visible, got %+v (texts=%v)", lbl, r, tt.Texts())
		}
	}
	for _, hiddenDefaultOff := range []string{"识海", "矩阵", "群聊", "统计", "算力", "工位", "复盘", "成长", "备份"} {
		if tt.HasText(hiddenDefaultOff) {
			t.Fatalf("opt-in workspace plugin %q should be hidden on fresh install; texts=%v", hiddenDefaultOff, tt.Texts())
		}
	}

	// Enable the 6 opt-in main-rail plugins and verify full 13-destination ordering, badges, and zero overlap.
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere":         true,
		"workspace-monitor":           true,
		"workspace-groups":            true,
		"workspace-analytics-gateway": true,
		"colab-compute":               true,
		"workspace-collab-stage":      true,
	})
	tt.Frame()

	// Exact 1:1 original Astrorder Left NavRail order & labels (Sidebar.tsx + live /chat)
	expectedNavLabels := []string{"会话", "识海", "Bot", "待办", "矩阵", "群聊", "统计", "账号", "会议", "算力", "通道", "哨兵", "工位"}
	var prevBottom float32
	for _, lbl := range expectedNavLabels {
		r, ok := tt.Find(lbl)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("expected direct NavRail destination %q visible, got %+v (texts=%v)", lbl, r, tt.Texts())
		}
		if r.Y < prevBottom-0.5 {
			t.Fatalf("NavRail destination %q overlaps previous item: prevBottom=%.1f curY=%.1f", lbl, prevBottom, r.Y)
		}
		prevBottom = r.Y + r.H
	}

	// Opt-in plugins stay hidden until enabled in store.EnabledPlugins!
	for _, hiddenOptIn := range []string{"复盘", "成长", "备份"} {
		if tt.HasText(hiddenOptIn) {
			t.Fatalf("opt-in workspace plugin %q should be hidden before enabled; texts=%v", hiddenOptIn, tt.Texts())
		}
	}

	// Verify pending orange badge count rendered for 识海 ("4") and 待办 ("1").
	if !tt.HasText("4") {
		t.Fatalf("expected 识海 pending count badge '4'; texts=%v", tt.Texts())
	}
	if !tt.HasText("1") {
		t.Fatalf("expected 待办 pending approval badge '1'; texts=%v", tt.Texts())
	}

	// Verify exact 3 bottom utility tools sit cleanly inside 900px viewport (收起/展开, 主题, 设置)
	// and connection footer ("已连接" + "研发") lives in the Session Rail footer.
	for _, utilLbl := range []string{"收起侧边栏", "切换主题", "设置"} {
		r, ok := tt.Find(utilLbl)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("expected bottom utility %q visible; got %+v", utilLbl, r)
		}
		if r.Y+r.H > 900.5 {
			t.Fatalf("bottom utility %q clipped past 900px viewport: bottom=%.1f", utilLbl, r.Y+r.H)
		}
	}
	if !tt.HasText("已连接") || !tt.HasText("研发") {
		t.Fatalf("expected Session Rail footer with 已连接 + 研发; texts=%v", tt.Texts())
	}

	// Verify Fold/Expand ("收起导航按钮" / "展开更多导航") folds down to 4 items + active and expands back.
	if err := tt.Click("收起导航按钮"); err != nil {
		t.Fatalf("click fold nav button: %v", err)
	}
	if tt.HasText("工位") {
		t.Fatalf("expected 工位 folded away after clicking 收起导航按钮")
	}
	if err := tt.Click("展开更多导航（9项）"); err != nil {
		t.Fatalf("click expand nav button: %v", err)
	}
	if !tt.HasText("工位") {
		t.Fatalf("expected 工位 restored after expanding nav")
	}

	// Optional visual audit PNG export.
	if outPath := os.Getenv("NAVRAIL_AUDIT_LIGHT_PNG"); outPath != "" {
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Click direct workspace destinations and assert exact (Route, SubTab) + OnNavigate + legacy OnSwitchMode.
	// Low-frequency plugin pages (算力, 通道, 哨兵, 工位) route to RoutePluginPage via bridge.WebHost
	// while preserving exclusive Braun orange active highlight on the clicked NavRail icon.
	routeCases := []struct {
		label      string
		wantRoute  state.Route
		wantSubTab string
		wantPlugID string
		wantURL    string
	}{
		{"识海", state.RouteNoosphere, state.NoosphereTabPulse, "", ""},
		{"Bot", state.RouteCollab, state.CollabTabBots, "", ""},
		{"待办", state.RouteInbox, state.DefaultSubTab(state.RouteInbox), "", ""},
		{"矩阵", state.RouteOps, state.OpsTabMonitor, "", ""},
		{"群聊", state.RouteCollab, state.CollabTabGroups, "", ""},
		{"统计", state.RouteOps, state.OpsTabAnalytics, "", ""},
		{"账号", state.RouteOps, state.OpsTabAccounts, "", ""},
		{"会议", state.RouteMeetings, state.DefaultSubTab(state.RouteMeetings), "", ""},
		{"算力", state.RoutePluginPage, "colabCompute", "colab-compute", "/colab-compute?embed=1"},
		{"通道", state.RoutePluginPage, "imBridge", "im-bridge", "/im-bridge?embed=1"},
		{"哨兵", state.RoutePluginPage, "webSentinel", "web-sentinel", "/web-sentinel?embed=1"},
		{"工位", state.RoutePluginPage, "studio", "workspace-collab-stage", "/studio?embed=1"},
		{"会话", state.RouteChat, state.DefaultSubTab(state.RouteChat), "", ""},
	}

	isBraunOrange := func(lbl string) bool {
		r, ok := tt.Find(lbl)
		if !ok {
			return false
		}
		img := tt.Image()
		yMin := int(r.Y) + 10
		yMax := int(r.Y+r.H) - 10
		if yMin < 0 {
			yMin = 0
		}
		if yMax >= img.Bounds().Max.Y {
			yMax = img.Bounds().Max.Y - 1
		}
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

	for _, tc := range routeCases {
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click NavRail %q: %v", tc.label, err)
		}
		gotRoute, gotSub := st.CurrentRoute()
		if gotRoute != tc.wantRoute || gotSub != tc.wantSubTab {
			t.Fatalf("after clicking %q: got route=(%q,%q), want (%q,%q)", tc.label, gotRoute, gotSub, tc.wantRoute, tc.wantSubTab)
		}
		if tc.wantPlugID != "" {
			var pg state.ActivePluginPage
			st.Read(func(s *state.State) { pg = s.ActivePluginPage })
			if pg.PluginID != tc.wantPlugID || pg.PageID != tc.wantSubTab || pg.URL != tc.wantURL {
				t.Fatalf("after clicking %q: ActivePluginPage=%+v, want plugin=%q page=%q url=%q",
					tc.label, pg, tc.wantPlugID, tc.wantSubTab, tc.wantURL)
			}
			// Verify ONLY the clicked WebView plugin icon has the Braun orange left accent bar!
			if !isBraunOrange(tc.label) {
				t.Fatalf("expected clicked WebView NavRail item %q to show Braun orange active highlight", tc.label)
			}
			for _, peer := range []string{"算力", "通道", "哨兵", "工位", "会话"} {
				if peer != tc.label && isBraunOrange(peer) {
					t.Fatalf("while %q is active on RoutePluginPage, peer %q must NOT be highlighted", tc.label, peer)
				}
			}
		}
		// Sidebar collapse toggle is visible on RouteChat and RouteOps/monitor (矩阵).
		_, hasCollapse := tt.Find("收起侧边栏")
		wantCollapse := tc.wantRoute == state.RouteChat || (tc.wantRoute == state.RouteOps && tc.wantSubTab == state.OpsTabMonitor)
		if hasCollapse != wantCollapse {
			t.Fatalf("on route (%q,%q): collapse button visible=%v, want %v", tc.wantRoute, tc.wantSubTab, hasCollapse, wantCollapse)
		}
		if tc.label == "群聊" {
			if !isBraunOrange("群聊") || isBraunOrange("Bot") || isBraunOrange("工位") {
				t.Fatalf("expected ONLY 群聊 highlighted on (RouteCollab, groups): 群聊=%v Bot=%v 工位=%v",
					isBraunOrange("群聊"), isBraunOrange("Bot"), isBraunOrange("工位"))
			}
		}
		if tc.label == "账号" {
			if !isBraunOrange("账号") || isBraunOrange("矩阵") || isBraunOrange("统计") {
				t.Fatalf("expected ONLY 账号 highlighted on (RouteOps, accounts): 账号=%v 矩阵=%v 统计=%v",
					isBraunOrange("账号"), isBraunOrange("矩阵"), isBraunOrange("统计"))
			}
		}
	}

	if len(navCalls) != len(routeCases) {
		t.Fatalf("expected %d OnNavigate callbacks, got %d: %+v", len(routeCases), len(navCalls), navCalls)
	}
	if len(legacyModes) != 2 || legacyModes[0] != "noosphere" || legacyModes[1] != "chat" {
		t.Fatalf("expected legacy OnSwitchMode ['noosphere', 'chat'], got %v", legacyModes)
	}

	// Dynamic plugin gating: enabling opt-in plugins reveals 复盘 / 成长 / 备份, disabling 会议 hides it!
	// Task #15: 识海化身 (化身) MUST NOT appear in Left NavRail even when enabled — it launches from 识海会话页.
	st.SetEnabledPlugins(map[string]bool{
		"workspace-noosphere-avatar": true,
		"workspace-digest":           true,
		"workspace-learning-radar":   true,
		"workspace-backups":          true,
		"workspace-meetings":         false,
	})
	tt.Frame()
	if tt.HasText("会议") {
		t.Fatalf("expected 会议 hidden when workspace-meetings is disabled; texts=%v", tt.Texts())
	}
	if tt.HasText("化身") {
		t.Fatalf("Task #15: 化身 must NOT appear in Left NavRail even when workspace-noosphere-avatar is enabled; texts=%v", tt.Texts())
	}
	if err := tt.Click("化身"); err == nil {
		t.Fatalf("Task #15: clicking 化身 in Left NavRail must fail because it is removed from Left NavRail")
	}
	for _, enabledLbl := range []string{"复盘", "成长", "备份"} {
		if !tt.HasText(enabledLbl) {
			t.Fatalf("expected enabled workspace plugin %q visible; texts=%v", enabledLbl, tt.Texts())
		}
	}
	// Restore RouteChat so the bottom utility collapse check below matches RouteChat.
	if err := tt.Click("会话"); err != nil {
		t.Fatalf("click 会话 to restore chat: %v", err)
	}

	// Verify short 680px viewport still keeps the 3 bottom utility tools completely inside viewport.
	tt.Resize(640, 680)
	tt.Frame()
	for _, utilLbl := range []string{"收起侧边栏", "切换主题", "设置"} {
		r, ok := tt.Find(utilLbl)
		if !ok || r.Y+r.H > 680.5 {
			t.Fatalf("at 680px height: bottom utility %q missing or clipped: ok=%v rect=%+v", utilLbl, ok, r)
		}
	}

	_ = quickHUDClicks
	_ = capsuleClicks

	// Click Settings button -> invokes OnOpenSettings WITHOUT changing main window route away from RouteChat!
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click 设置: %v", err)
	}
	gotRoute, _ := st.CurrentRoute()
	if gotRoute != state.RouteChat {
		t.Fatalf("with OnOpenSettings callback, main window route should stay RouteChat; got %q", gotRoute)
	}
	if len(settingsTabs) != 1 || settingsTabs[0] != state.SettingsTabGeneral {
		t.Fatalf("expected OnOpenSettings([general]), got %v", settingsTabs)
	}

	// Without OnOpenSettings callback, clicking 设置 falls back to store.OpenSettings(RouteSettings, general).
	railNoCB := sidebar.NewNavRail(st, nil, sidebar.Callbacks{})
	sbNoCB := sidebar.NewSidebar(st, nil, sidebar.Callbacks{})
	ttNoCB := ui.NewTesterWith(makeCombinedView(st, railNoCB, sbNoCB), 640, 900, ui.TesterOptions{Now: fixedNow})
	if err := ttNoCB.Click("设置"); err != nil {
		ttNoCB.Close()
		t.Fatalf("click 设置 (nil cb): %v", err)
	}
	ttNoCB.Close()
	gotRoute, gotSub := st.CurrentRoute()
	if gotRoute != state.RouteSettings || gotSub != state.SettingsTabGeneral {
		t.Fatalf("without OnOpenSettings callback: got (%q,%q), want (%q,%q)", gotRoute, gotSub, state.RouteSettings, state.SettingsTabGeneral)
	}

	// Dark mode visual audit PNG export (with Settings active & 99+ overflow badge).
	st.Update(func(s *state.State) {
		s.Dark = true
		s.Noosphere.Glance.PendingCount = 120
	})
	tt.SetDark(true)
	tt.Resize(640, 900)
	tt.Frame()
	if !tt.HasText("99+") {
		t.Fatalf("expected 识海 pending count > 99 capped at '99+'; texts=%v", tt.Texts())
	}
	if outPath := os.Getenv("NAVRAIL_AUDIT_DARK_PNG"); outPath != "" {
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
	assertCleanReactivity(t, tt)
}

func TestNavRailExternalIntegrationsAndAddButton(t *testing.T) {
	ui.TakeTurn(t)
	// Generate a tiny real PNG data URI to exercise data:image/png;base64 decoding in NavRail.
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 220, G: 85, B: 30, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	pngDataURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	st := seedWorkbenchStore()
	st.SetIntegrations([]api.IntegrationItem{
		{
			ID:        "int-linear",
			Name:      "Linear",
			URL:       "https://linear.app/team",
			IconType:  "image",
			IconValue: pngDataURI,
			OpenMode:  "embed",
			Visible:   true,
			Order:     2,
		},
		{
			ID:        "int-grafana",
			Name:      "",
			URL:       "https://grafana.internal/d/ops",
			IconType:  "builtin",
			IconValue: "chart",
			OpenMode:  "embed",
			Visible:   true,
			Order:     1,
		},
		{
			ID:        "int-docs",
			Name:      "文档",
			URL:       "https://docs.example.com",
			IconType:  "auto",
			IconValue: "",
			OpenMode:  "external",
			Visible:   true,
			Order:     3,
		},
		{
			ID:       "int-hidden",
			Name:     "隐藏项",
			URL:      "https://hidden.local",
			OpenMode: "embed",
			Visible:  false,
			Order:    4,
		},
	})

	var opened []api.IntegrationItem
	var settingsTabs []string
	cb := sidebar.Callbacks{
		OnOpenIntegration: func(item api.IntegrationItem) {
			opened = append(opened, item)
			if item.OpenMode != "external" {
				name := item.Name
				if name == "" {
					name = "grafana.internal"
				}
				st.OpenPluginPage("integration-"+item.ID, item.ID, name, item.URL)
			}
		},
		OnOpenSettings: func(tab string) {
			settingsTabs = append(settingsTabs, tab)
		},
	}

	rail := sidebar.NewNavRail(st, nil, cb)
	sb := sidebar.NewSidebar(st, nil, cb)
	tt := ui.NewTesterWith(makeCombinedView(st, rail, sb), 640, 960, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Fold primary nav so all integrations & "+" add button are comfortably within the 960px scroll viewport.
	if err := tt.Click("收起导航按钮"); err != nil {
		t.Fatalf("click fold nav button: %v", err)
	}
	tt.Frame()

	// Hidden integration must NOT appear; visible ones and "+" add button MUST appear.
	if tt.HasText("隐藏项") {
		t.Fatalf("hidden integration should not be rendered; texts=%v", tt.Texts())
	}
	rGrafana, hasGrafana := tt.Find("grafana.internal")
	rLinear, hasLinear := tt.Find("Linear")
	rDocs, hasDocs := tt.Find("文档")
	rAdd, hasAdd := tt.Find("添加集成")
	if !hasGrafana || !hasLinear || !hasDocs || !hasAdd {
		t.Fatalf("missing integration buttons: grafana=%v linear=%v docs=%v add=%v texts=%v",
			hasGrafana, hasLinear, hasDocs, hasAdd, tt.Texts())
	}
	// Verify Order sorting: grafana (Order 1) above Linear (Order 2) above 文档 (Order 3) above 添加集成.
	if !(rGrafana.Y < rLinear.Y && rLinear.Y < rDocs.Y && rDocs.Y < rAdd.Y) {
		t.Fatalf("unexpected integration vertical order: grafana=%.1f linear=%.1f docs=%.1f add=%.1f",
			rGrafana.Y, rLinear.Y, rDocs.Y, rAdd.Y)
	}

	// Click Linear (embed) -> fires OnOpenIntegration + highlights Linear active with Braun orange bar!
	if err := tt.Click("Linear"); err != nil {
		t.Fatalf("click Linear integration: %v", err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0].ID != "int-linear" {
		t.Fatalf("expected OnOpenIntegration(int-linear), got %+v", opened)
	}
	isBraunOrange := func(lbl string) bool {
		r, ok := tt.Find(lbl)
		if !ok {
			return false
		}
		im := tt.Image()
		yMin := int(r.Y) + 8
		yMax := int(r.Y+r.H) - 8
		if yMin < 0 {
			yMin = 0
		}
		if yMax >= im.Bounds().Max.Y {
			yMax = im.Bounds().Max.Y - 1
		}
		for y := yMin; y <= yMax; y++ {
			for x := 5; x <= 8; x++ {
				px := im.RGBAAt(x, y)
				if px.R > 190 && px.G > 60 && px.G < 120 && px.B < 60 {
					return true
				}
			}
		}
		return false
	}
	if !isBraunOrange("Linear") || isBraunOrange("grafana.internal") || isBraunOrange("文档") {
		t.Fatalf("expected ONLY Linear highlighted on RoutePluginPage(int-linear): linear=%v grafana=%v docs=%v",
			isBraunOrange("Linear"), isBraunOrange("grafana.internal"), isBraunOrange("文档"))
	}

	// Click icon-only integration (grafana.internal) and external integration (文档).
	if err := tt.Click("grafana.internal"); err != nil {
		t.Fatalf("click grafana.internal integration: %v", err)
	}
	if err := tt.Click("文档"); err != nil {
		t.Fatalf("click 文档 integration: %v", err)
	}
	if len(opened) != 3 || opened[1].ID != "int-grafana" || opened[2].ID != "int-docs" || opened[2].OpenMode != "external" {
		t.Fatalf("unexpected opened integrations: %+v", opened)
	}

	// Click "+" 添加集成 -> invokes OnOpenSettings(SettingsTabIntegrations).
	if err := tt.Click("添加集成"); err != nil {
		t.Fatalf("click 添加集成: %v", err)
	}
	if len(settingsTabs) != 1 || settingsTabs[0] != state.SettingsTabIntegrations {
		t.Fatalf("expected OnOpenSettings(%q), got %v", state.SettingsTabIntegrations, settingsTabs)
	}

	// Dark theme renders cleanly.
	st.SetDark(true)
	tt.SetDark(true)
	tt.Frame()

	// Disabling sidebar-integrations plugin hides integrations and "+" button cleanly.
	st.SetEnabledPlugins(map[string]bool{"sidebar-integrations": false})
	tt.Frame()
	if _, ok := tt.Find("Linear"); ok {
		t.Fatal("expected integrations hidden when sidebar-integrations plugin is disabled")
	}
	if _, ok := tt.Find("添加集成"); ok {
		t.Fatal("expected 添加集成 button hidden when sidebar-integrations plugin is disabled")
	}
}

func saveSidebarBadgesSnapshot(t *testing.T, img image.Image) string {
	t.Helper()
	candidates := []string{
		"/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots/audit_sidebar_badges.png",
	}
	if envOut := strings.TrimSpace(os.Getenv("SIDEBAR_BADGES_AUDIT_PNG")); envOut != "" {
		candidates = append([]string{envOut}, candidates...)
	}
	candidates = append(candidates, filepath.Join(t.TempDir(), "audit_sidebar_badges.png"))

	for _, target := range candidates {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			continue
		}
		f, err := os.Create(target)
		if err != nil {
			continue
		}
		encErr := png.Encode(f, img)
		closeErr := f.Close()
		if encErr == nil && closeErr == nil {
			return target
		}
	}
	t.Fatalf("failed to write audit_sidebar_badges.png to any candidate path")
	return ""
}

func TestSidebarProjectBadgesAndHideBotToggle(t *testing.T) {
	ui.TakeTurn(t)
	prefsPath := filepath.Join(t.TempDir(), "Astrorder", "mygo-ui-prefs.json")
	restore := state.SetUIPrefsPathForTest(prefsPath)
	defer restore()

	st := state.NewStore()
	st.EnableUIPrefsPersistence(true)
	st.Update(func(s *state.State) {
		s.Connected = true
		s.Agents = map[string]api.Agent{
			"ag-local": {
				ID:           "ag-local",
				Kind:         "antigravity",
				Name:         "Antigravity",
				Status:       "connected",
				ConnectionID: "local",
			},
			"ag-wsl": {
				ID:           "ag-wsl",
				Kind:         "antigravity",
				Name:         "Antigravity · WSL",
				Status:       "connected",
				SourceID:     "ssh-c5f75ce2e7c847daabe75ea7",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
			},
			"ag-debian": {
				ID:           "ag-debian",
				Kind:         "codex",
				Name:         "Codex · Debian",
				Status:       "connected",
				SourceID:     "ssh-1a32825b625d4eb4a7b729d5",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
			},
		}
		s.Bots = []api.BotSummary{
			{
				ID:           "bot-wsl",
				Slug:         "astrorder-builder",
				Name:         "星序构建助手",
				Workspace:    "/home/luwei/workspace/astrorder/",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				OfficeMode:   true,
			},
			{
				ID:           "bot-daily",
				Slug:         "daily-bot",
				Name:         "日报小助手",
				Workspace:    "c:/users/luwei/dailybot",
				ConnectionID: "",
			},
			{
				ID:           "bot-long",
				Slug:         "enterprise-long",
				Name:         "企服超长名称 Bot",
				Workspace:    "/srv/enterprise/long-project",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
			},
		}
		s.Projects = []api.Project{
			{
				ID:           "cat-astrorder",
				ProjectID:    "proj-astrorder",
				SourceID:     "ssh-c5f75ce2e7c847daabe75ea7",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				AgentID:      "", // Intentionally blank to verify cross-agent friendly name ("WSL") lookup!
				ProjectName:  "astrorder",
				Workspace:    "/home/luwei/workspace/astrorder",
				SessionCount: 4,
				UpdatedAt:    fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-daily",
				ProjectID:    "proj-daily",
				ConnectionID: "local",
				AgentID:      "ag-local",
				ProjectName:  "日报助手",
				Workspace:    `C:\Users\luwei\DailyBot\`,
				SessionCount: 2,
				UpdatedAt:    fixedNow.Add(-2 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-long",
				ProjectID:    "proj-long",
				SourceID:     "ssh-1a32825b625d4eb4a7b729d5",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
				AgentID:      "ag-debian",
				ProjectName:  "astrorder-enterprise-super-long-workspace-name-2026",
				Workspace:    "/srv/enterprise/long-project/",
				SessionCount: 12,
				UpdatedAt:    fixedNow.Add(-3 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-invest",
				ProjectID:    "proj-invest",
				ConnectionID: "local",
				AgentID:      "ag-local",
				ProjectName:  "投资复盘",
				Workspace:    `C:\Users\luwei\Invest\`,
				SessionCount: 3,
				UpdatedAt:    fixedNow.Add(-4 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-orphan-ssh",
				ProjectID:    "proj-orphan",
				SourceID:     "ssh-9f8e7d6c5b4a3210",
				ConnectionID: "ssh-9f8e7d6c5b4a3210",
				ProjectName:  "ops-scripts",
				Workspace:    "/srv/ops",
				SessionCount: 1,
				UpdatedAt:    fixedNow.Add(-5 * time.Minute).Format(time.RFC3339),
			},
			{
				ID:           "cat-demo",
				ProjectID:    "proj-demo",
				ConnectionID: "local",
				AgentID:      "ag-local",
				ProjectName:  "demo-core",
				Workspace:    "/work/demo-core",
				SessionCount: 2,
				UpdatedAt:    fixedNow.Add(-6 * time.Minute).Format(time.RFC3339),
			},
		}
		s.OfficeProjectKeys = map[string]bool{
			"project:local\x00proj-daily": true,
		}
		s.OfficeProjectWorkspaces = map[string]bool{
			"/srv/enterprise/long-project": true,
			"c:/users/luwei/invest":        true,
		}
		s.ProjectAppearances = map[string]api.ProjectAppearance{
			"project:ssh-c5f75ce2e7c847daabe75ea7\x00proj-astrorder": {Icon: "glass-orbit", Color: "blue"},
			"project:local\x00proj-invest":                           {Icon: "briefcase", Color: "amber"},
			"project:local\x00proj-demo":                             {Icon: "coffee", Color: "emerald"},
		}
		s.Sessions = map[string]api.Session{
			api.ScopeKey("ag-wsl", "s-wsl-1"): {
				ID:           "s-wsl-1",
				AgentID:      "ag-wsl",
				Title:        "MyGo 侧边栏徽章与持久化",
				ProjectID:    "proj-astrorder",
				ProjectName:  "astrorder",
				Workspace:    "/home/luwei/workspace/astrorder",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				Status:       "running",
				UpdatedAt:    fixedNow.Add(-1 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-wsl", "s-wsl-2"): {
				ID:           "s-wsl-2",
				AgentID:      "ag-wsl",
				Title:        "发布校验脚本排查",
				ProjectID:    "proj-astrorder",
				ProjectName:  "astrorder",
				Workspace:    "/home/luwei/workspace/astrorder",
				ConnectionID: "ssh-c5f75ce2e7c847daabe75ea7",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-15 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-local", "s-daily-1"): {
				ID:           "s-daily-1",
				AgentID:      "ag-local",
				Title:        "今日研发日报汇总",
				ProjectID:    "proj-daily",
				ProjectName:  "日报助手",
				Workspace:    `C:\Users\luwei\DailyBot`,
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-20 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-debian", "s-long-1"): {
				ID:           "s-long-1",
				AgentID:      "ag-debian",
				Title:        "企服节点联调",
				ProjectID:    "proj-long",
				ProjectName:  "astrorder-enterprise-super-long-workspace-name-2026",
				Workspace:    "/srv/enterprise/long-project",
				ConnectionID: "ssh-1a32825b625d4eb4a7b729d5",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-35 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-local", "s-invest-1"): {
				ID:           "s-invest-1",
				AgentID:      "ag-local",
				Title:        "Q4 资产配置复盘",
				ProjectID:    "proj-invest",
				ProjectName:  "投资复盘",
				Workspace:    `C:\Users\luwei\Invest`,
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-50 * time.Minute).Format(time.RFC3339),
			},
			api.ScopeKey("ag-local", "s-demo-1"): {
				ID:           "s-demo-1",
				AgentID:      "ag-local",
				Title:        "核心引擎单元测试",
				ProjectID:    "proj-demo",
				ProjectName:  "demo-core",
				Workspace:    "/work/demo-core",
				ConnectionID: "local",
				Status:       "idle",
				UpdatedAt:    fixedNow.Add(-90 * time.Minute).Format(time.RFC3339),
			},
		}
		s.ActiveSessionKey = api.ScopeKey("ag-wsl", "s-wsl-1")
		s.UnreadSessions[api.ScopeKey("ag-wsl", "s-wsl-2")] = true
		// Collapse a couple projects so all 6 project headers fit cleanly inside 320x720 snapshot.
		s.Sidebar.CollapsedProjects = map[string]bool{
			"project:local\x00proj-daily":                       true,
			"project:ssh-1a32825b625d4eb4a7b729d5\x00proj-long": true,
			"project:local\x00proj-invest":                      true,
			"project:ssh-9f8e7d6c5b4a3210\x00proj-orphan":       true,
		}
	})

	var openedBots []string
	sb := sidebar.NewSidebar(st, nil, sidebar.Callbacks{
		OnOpenBot: func(botID string) {
			openedBots = append(openedBots, botID)
		},
	})

	view := func() {
		c := ui.Current()
		st.BindUIContext(c)
		theme.BindWindowTheme(c, st.DarkSig())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(theme.ColorCanvasBg)).Children(func() {
			sb.View()
			ui.Box().Style(style.Grow(1), style.Height(style.Fill))
		})
	}

	tt := ui.NewTesterWith(view, 320, 720, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(tt.Close)

	// Export 320x720 visual audit PNG of the sidebar badges and Hide Bot toggle.
	snapPath := saveSidebarBadgesSnapshot(t, tt.Image())
	t.Logf("saved sidebar badges snapshot to %s", snapPath)

	// Verify raw SSH hashes NEVER leak anywhere in the rendered sidebar!
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "ssh-c5f75ce2") || strings.Contains(txt, "ssh-1a32825b") || strings.Contains(txt, "ssh-9f8e7d6c") {
			t.Fatalf("raw ssh hash leaked into sidebar text %q; all texts=%v", txt, tt.Texts())
		}
	}

	// Verify header, Hide Bot toggle, count, and all 3 badge types (Bot, 办公, WSL/Debian/远程).
	for _, want := range []string{"项目", "隐藏 Bot", "6", "Bot", "办公", "WSL", "Debian", "远程", "astrorder", "投资复盘", "demo-core"} {
		if !tt.HasText(want) {
			t.Fatalf("expected text %q in sidebar; texts=%v", want, tt.Texts())
		}
	}

	// Verify layout geometry on the ultra-long project row with Bot + 办公 + Debian + 12:
	// badges and count MUST stay strictly on the same row and inside the 272px sidebar width.
	longRowRect, hasLongRow := tt.Find("astrorder-enterprise-super-long-workspace-name-2026")
	debianRect, hasDebian := tt.Find("Debian")
	count12Rect, hasCount12 := tt.Find("12")
	if !hasLongRow || !hasDebian || !hasCount12 {
		t.Fatalf("expected long row geometry present: long=%v debian=%v count12=%v", hasLongRow, hasDebian, hasCount12)
	}
	if debianRect.W <= 0 || debianRect.H <= 0 || count12Rect.W <= 0 || count12Rect.H <= 0 {
		t.Fatalf("expected positive badge/count dimensions: debian=%+v count12=%+v", debianRect, count12Rect)
	}
	if debianRect.X+debianRect.W > theme.SidebarWidth+0.5 || count12Rect.X+count12Rect.W > theme.SidebarWidth+0.5 {
		t.Fatalf("badge or count overflowed 272px sidebar: debian=%+v count12=%+v", debianRect, count12Rect)
	}
	if debianRect.Y < longRowRect.Y-1 || debianRect.Y+debianRect.H > longRowRect.Y+longRowRect.H+1 {
		t.Fatalf("Debian badge wrapped outside project header row: row=%+v debian=%+v", longRowRect, debianRect)
	}
	if count12Rect.Y < longRowRect.Y-1 || count12Rect.Y+count12Rect.H > longRowRect.Y+longRowRect.H+1 {
		t.Fatalf("session count wrapped outside project header row: row=%+v count12=%+v", longRowRect, count12Rect)
	}
	if debianRect.X+debianRect.W > count12Rect.X+0.5 {
		t.Fatalf("Debian badge overlaps session count: debian=%+v count12=%+v", debianRect, count12Rect)
	}

	// Verify clicking "隐藏 Bot" hides the 3 Bot projects, updates button to "显示 Bot (3)", updates count to 3, and persists UIPrefs.
	if err := tt.Click("隐藏 Bot"); err != nil {
		t.Fatalf("click 隐藏 Bot: %v", err)
	}
	if !tt.HasText("显示 Bot (3)") {
		t.Fatalf("expected 显示 Bot (3) after hiding bot projects; texts=%v", tt.Texts())
	}
	if tt.HasText("astrorder") || tt.HasText("日报助手") || tt.HasText("astrorder-enterprise-super-long-workspace-name-2026") {
		t.Fatalf("expected bot projects hidden when HideBotProjects=true; texts=%v", tt.Texts())
	}
	for _, kept := range []string{"投资复盘", "ops-scripts", "demo-core", "办公", "远程"} {
		if !tt.HasText(kept) {
			t.Fatalf("expected non-bot project/badge %q visible after hiding bots; texts=%v", kept, tt.Texts())
		}
	}

	// Verify HideBotProjects persisted to disk and reloads cleanly into a new Store.
	reloaded := state.NewStore()
	reloaded.EnableUIPrefsPersistence(true)
	if err := reloaded.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs into reloaded store: %v", err)
	}
	reloaded.Read(func(s *state.State) {
		if !s.Sidebar.HideBotProjects {
			t.Fatalf("expected HideBotProjects=true persisted in UIPrefs")
		}
	})

	// Click "显示 Bot (3)" to restore all Bot projects and persist false.
	if err := tt.Click("显示 Bot (3)"); err != nil {
		t.Fatalf("click 显示 Bot (3): %v", err)
	}
	if !tt.HasText("隐藏 Bot") || !tt.HasText("astrorder") || !tt.HasText("WSL") {
		t.Fatalf("expected bot projects restored after clicking 显示 Bot (3); texts=%v", tt.Texts())
	}
	reloaded2 := state.NewStore()
	reloaded2.EnableUIPrefsPersistence(true)
	if err := reloaded2.LoadUIPrefs(); err != nil {
		t.Fatalf("LoadUIPrefs into reloaded2: %v", err)
	}
	reloaded2.Read(func(s *state.State) {
		if s.Sidebar.HideBotProjects {
			t.Fatalf("expected HideBotProjects=false persisted after restoring bot projects")
		}
	})

	// Hover astrorder project header to reveal Bot jump button and click it!
	astrRect, hasAstr := tt.Find("astrorder")
	if !hasAstr {
		t.Fatalf("expected astrorder row visible before hover")
	}
	tt.MoveTo(ui.Point{X: astrRect.X + 12, Y: astrRect.Y + astrRect.H/2})
	if err := tt.Click("打开 Bot 工作台：星序构建助手"); err != nil {
		t.Fatalf("click hover Bot jump button: %v", err)
	}
	st.Read(func(s *state.State) {
		if s.SelectedBotID != "bot-wsl" {
			t.Fatalf("expected SelectedBotID=bot-wsl after Bot jump click, got %q", s.SelectedBotID)
		}
	})
	if gotRoute, gotSub := st.CurrentRoute(); gotRoute != state.RouteCollab || gotSub != state.CollabTabBots {
		t.Fatalf("expected route (collab, bots) after Bot jump click, got (%q, %q)", gotRoute, gotSub)
	}
	if len(openedBots) != 1 || openedBots[0] != "bot-wsl" {
		t.Fatalf("expected OnOpenBot([bot-wsl]), got %v", openedBots)
	}

	// Verify footer office-profile toggle changes "项目" header to "工作空间".
	if err := tt.Click("研发"); err != nil {
		t.Fatalf("click 研发 footer toggle: %v", err)
	}
	if !tt.HasText("工作空间") {
		t.Fatalf("expected 工作空间 section heading in office profile; texts=%v", tt.Texts())
	}
	if err := tt.Click("办公"); err != nil {
		t.Fatalf("click 办公 footer toggle to restore: %v", err)
	}

	// Edge case: when ALL projects are Bot projects, hiding them MUST keep "显示 Bot (N)" visible so user can un-hide!
	stAllBots := state.NewStore()
	stAllBots.Update(func(s *state.State) {
		s.Connected = true
		s.Agents["ag-local"] = api.Agent{ID: "ag-local", Kind: "antigravity", Name: "Antigravity", ConnectionID: "local"}
		s.Projects = []api.Project{
			{ID: "p-only-bot", ProjectID: "p-only-bot", AgentID: "ag-local", ConnectionID: "local", ProjectName: "OnlyBotProj", Workspace: "/work/only-bot"},
		}
		s.Bots = []api.BotSummary{
			{ID: "bot-only", Name: "OnlyBot", Workspace: "/work/only-bot"},
		}
	})
	sbAllBots := sidebar.NewSidebar(stAllBots, nil, sidebar.Callbacks{})
	ttAllBots := ui.NewTesterWith(func() {
		c := ui.Current()
		stAllBots.BindUIContext(c)
		theme.BindWindowTheme(c, stAllBots.DarkSig())
		sbAllBots.View()
	}, 320, 480, ui.TesterOptions{Now: fixedNow})
	t.Cleanup(ttAllBots.Close)
	if err := ttAllBots.Click("隐藏 Bot"); err != nil {
		t.Fatalf("click 隐藏 Bot on all-bots store: %v", err)
	}
	if ttAllBots.HasText("OnlyBotProj") {
		t.Fatalf("expected OnlyBotProj hidden")
	}
	if !ttAllBots.HasText("显示 Bot (1)") {
		t.Fatalf("expected 显示 Bot (1) to stay visible when all projects are hidden; texts=%v", ttAllBots.Texts())
	}
	if err := ttAllBots.Click("显示 Bot (1)"); err != nil {
		t.Fatalf("click 显示 Bot (1) to un-hide all-bots store: %v", err)
	}
	if !ttAllBots.HasText("OnlyBotProj") {
		t.Fatalf("expected OnlyBotProj restored after un-hiding")
	}

	// Dark theme rendering sanity check.
	st.SetDark(true)
	tt.SetDark(true)
	tt.Frame()
	if !tt.HasText("Bot") || !tt.HasText("办公") || !tt.HasText("WSL") {
		t.Fatalf("expected badges rendered cleanly in dark theme; texts=%v", tt.Texts())
	}
	if darkOut := strings.TrimSpace(os.Getenv("SIDEBAR_BADGES_AUDIT_DARK_PNG")); darkOut != "" {
		if err := os.MkdirAll(filepath.Dir(darkOut), 0o755); err == nil {
			if f, err := os.Create(darkOut); err == nil {
				_ = png.Encode(f, tt.Image())
				_ = f.Close()
			}
		}
	}
}
