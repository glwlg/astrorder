package shell

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/sidecar"
	"astrorder.dev/mygo/internal/state"
)

const polishSnapshotDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

// TestWorkbenchPolishRoutingSidecarAndSettings verifies 1:1 original Web parity:
//  1. ZERO artificial right-edge 40px vertical strip; clicking Chat Header "工作台" opens the centered
//     Sidecar Welcome Launcher Menu (matching SidecarWelcomeMenu.tsx).
//  2. Sidecar-only plugins (bastion/gitlab/dbx) open directly as tabs in Right Sidecar on RouteChat,
//     while 算力 (colab) and 哨兵 (web-sentinel) open as direct full-width Left NavRail pages.
//  3. 矩阵 (RouteOps/monitor) preserves the left Session Rail (hasSecondaryPanel: true), while
//     账号 (RouteOps/accounts) renders full-width directly (zero redundant inner sub-rail).
//  4. OpenSettings falls back gracefully to RouteSettings in headless tests and CloseSettings returns cleanly.
func TestWorkbenchPolishRoutingSidecarAndSettings(t *testing.T) {
	ui.TakeTurn(t)
	srv := newM2ShowcaseServer(t)
	defer srv.Close()

	st, pc, _ := makeRichWorkbenchStore(t)
	st.Update(func(s *state.State) {
		s.Dark = false
		s.PerfHUDVisible = false
		s.Sidecar.Open = false
		s.Sidecar.Tab = state.SidecarWelcome
		s.Sidecar.OpenTabs = nil
		s.Sidecar.Width = 540
		s.EnabledPlugins["web-ai-viewer"] = true
		s.EnabledPlugins["blackboard-viewer"] = true
		s.EnabledPlugins["memory-viewer"] = true
		s.EnabledPlugins["workspace-noosphere"] = true
		s.EnabledPlugins["bastion-ssh"] = true
		s.EnabledPlugins["colab-compute"] = true
		s.EnabledPlugins["gitlab-ci-viewer"] = true
		s.EnabledPlugins["dbx-viewer"] = true
	})
	client := api.NewClientWithHTTP(srv.URL, "polish-test-token", srv.Client())
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 20*time.Millisecond, 2)

	// 1. ZERO artificial right-edge vertical strip!
	if _, hasStrip := tt.Find("右侧工具栏"); hasStrip {
		t.Fatal("artificial right-edge 40px launcher strip must NOT exist")
	}

	// Clicking Chat Header "工作台" opens the centered Sidecar Welcome Launcher Menu!
	if err := tt.Click("工作台"); err != nil {
		t.Fatalf("click 工作台 toggle: %v", err)
	}
	settleFrames(tt, 20*time.Millisecond, 2)
	for _, want := range []string{"AI 网页台", "黑板", "知识记忆", "文件", "SSH 桥接", "Colab 算力台", "GitLab CI 流水线", "数据库", "推荐工作区"} {
		if !tt.HasText(want) {
			t.Fatalf("Sidecar Welcome Launcher Menu missing %q; texts=%v", want, tt.Texts())
		}
	}

	// 2. Sidecar-only plugins (bastion/gitlab/dbx) redirect to Right Sidecar tabs on RouteChat.
	sidecarOnlyTargets := []struct {
		opsTab     string
		sidecarTab state.SidecarTab
	}{
		{state.OpsTabBastion, sidecar.SidecarBastion},
		{state.OpsTabGitLab, sidecar.SidecarGitLab},
		{state.OpsTabDBX, sidecar.SidecarDBX},
	}
	for _, tc := range sidecarOnlyTargets {
		wb.Navigate(state.RouteOps, tc.opsTab)
		settleFrames(tt, 20*time.Millisecond, 2)
		rt, _ := st.CurrentRoute()
		var scOpen bool
		var scTab state.SidecarTab
		var scW float32
		st.Read(func(s *state.State) {
			scOpen = s.Sidecar.Open
			scTab = s.Sidecar.Tab
			scW = s.Sidecar.Width
		})
		if rt != state.RouteChat {
			t.Fatalf("Navigate(ops,%s) route = %q, want RouteChat", tc.opsTab, rt)
		}
		if !scOpen || scTab != tc.sidecarTab || scW < 520 {
			t.Fatalf("Navigate(ops,%s) sidecar = (open=%v tab=%q w=%.0f), want (true %q >=520)", tc.opsTab, scOpen, scTab, scW, tc.sidecarTab)
		}
	}

	// 3. 算力 (colab), 哨兵 (web-sentinel), 通道 (im-bridge), and 工位 (studio) open via on-demand WebView RoutePluginPage.
	webViewNavCases := []struct {
		route      state.Route
		subTab     string
		wantPlugID string
		wantURL    string
	}{
		{state.RouteOps, state.OpsTabColab, "colab-compute", "/colab-compute?embed=1"},
		{state.RouteOps, state.OpsTabWebSentinel, "web-sentinel", "/web-sentinel?embed=1"},
		{state.RouteCollab, state.CollabTabIMBridge, "im-bridge", "/im-bridge?embed=1"},
		{state.RouteCollab, state.CollabTabStage, "workspace-collab-stage", "/studio?embed=1"},
	}
	for _, tc := range webViewNavCases {
		wb.Navigate(tc.route, tc.subTab)
		settleFrames(tt, 20*time.Millisecond, 2)
		rt, _ := st.CurrentRoute()
		var pg state.ActivePluginPage
		st.Read(func(s *state.State) { pg = s.ActivePluginPage })
		if rt != state.RoutePluginPage || pg.PluginID != tc.wantPlugID || pg.URL != tc.wantURL {
			t.Fatalf("Navigate(%s,%s) = (route=%q, pg=%+v), want (plugin_page, plugin=%q, url=%q)",
				tc.route, tc.subTab, rt, pg, tc.wantPlugID, tc.wantURL)
		}
	}

	// 4. Direct full-width Ops Accounts page has NO inner left Ops sub-rail.
	wb.Navigate(state.RouteOps, state.OpsTabAccounts)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("AGY 主力账号")
	}, "direct Ops Accounts render")
	if tt.HasText("堡垒机 SSH") {
		t.Fatalf("direct Ops Accounts page should NOT render redundant inner Ops sub-rail; texts=%v", tt.Texts())
	}

	// 5. OpenSettings falls back to RouteSettings in headless test, and CloseSettings returns to Ops Accounts.
	wb.OpenSettings(state.SettingsTabModels)
	settleFrames(tt, 30*time.Millisecond, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RouteSettings || sub != state.SettingsTabModels {
		t.Fatalf("headless OpenSettings(models) = (%q,%q), want (settings,models)", rt, sub)
	}
	wb.CloseSettings()
	settleFrames(tt, 20*time.Millisecond, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RouteOps || sub != state.OpsTabAccounts {
		t.Fatalf("CloseSettings() returned to (%q,%q), want (ops,accounts)", rt, sub)
	}

	// 6. SidecarDBX mounts real live embedded plugins_host targeting /api/v1/plugins/dbx/.
	wb.Navigate(state.RouteOps, state.OpsTabDBX)
	settleFrames(tt, 20*time.Millisecond, 2)
	if !tt.HasText("DBX 数据库工作台") {
		t.Fatalf("expected real DBX plugins_host in SidecarDBX; texts=%v", tt.Texts())
	}

	// 7. External Integrations in Left NavRail: embed opens RoutePluginPage, external opens browser, "+" opens Settings integrations tab.
	st.SetIntegrations([]api.IntegrationItem{
		{ID: "int-linear", Name: "Linear", URL: "https://linear.app/astrorder", IconType: "builtin", IconValue: "dashboard", OpenMode: "embed", Visible: true, Order: 1},
		{ID: "int-wiki", Name: "Wiki", URL: "https://wiki.example.com", IconType: "builtin", IconValue: "book", OpenMode: "external", Visible: true, Order: 2},
	})
	var externalOpened []string
	wb.openExternalFn = func(u string) error {
		externalOpened = append(externalOpened, u)
		return nil
	}
	settleFrames(tt, 20*time.Millisecond, 2)
	// Fold primary nav so integrations are inside viewport at 900px height.
	if err := tt.Click("收起导航按钮"); err != nil {
		t.Fatalf("fold nav rail: %v", err)
	}
	settleFrames(tt, 20*time.Millisecond, 2)
	if err := tt.Click("Linear"); err != nil {
		t.Fatalf("click embedded Linear integration: %v", err)
	}
	settleFrames(tt, 20*time.Millisecond, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RoutePluginPage || sub != "int-linear" {
		t.Fatalf("after clicking Linear: route=(%q,%q), want (plugin_page, int-linear)", rt, sub)
	}
	var activePG state.ActivePluginPage
	st.Read(func(s *state.State) { activePG = s.ActivePluginPage })
	if activePG.PluginID != "integration-int-linear" || activePG.URL != "https://linear.app/astrorder" {
		t.Fatalf("unexpected ActivePluginPage for Linear: %+v", activePG)
	}
	if err := tt.Click("Wiki"); err != nil {
		t.Fatalf("click external Wiki integration: %v", err)
	}
	if len(externalOpened) != 1 || externalOpened[0] != "https://wiki.example.com" {
		t.Fatalf("expected external Wiki URL opened, got %v", externalOpened)
	}
	if err := tt.Click("添加集成"); err != nil {
		t.Fatalf("click 添加集成 button: %v", err)
	}
	settleFrames(tt, 20*time.Millisecond, 2)
	if rt, sub := st.CurrentRoute(); rt != state.RouteSettings || sub != state.SettingsTabIntegrations {
		t.Fatalf("after clicking 添加集成: route=(%q,%q), want (settings, integrations)", rt, sub)
	}
	assertCleanShellReactivity(t, tt)
}

func TestWorkbenchHydrateIntegrationsFromAPI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{Cursor: 7})
		case "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.IntegrationItem{
					{ID: "int-2", Name: "Grafana", URL: "https://grafana.local", OpenMode: "embed", Visible: true, Order: 2},
					{ID: "int-1", Name: "Linear", URL: "https://linear.app", OpenMode: "embed", Visible: true, Order: 1},
				},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	wb := NewWorkbench(st, client, nil)
	defer wb.Stop()

	cursor := wb.hydrateInitial(context.Background())
	if cursor != 7 {
		t.Fatalf("expected bootstrap cursor 7, got %d", cursor)
	}
	var got []api.IntegrationItem
	st.Read(func(s *state.State) { got = append([]api.IntegrationItem(nil), s.Integrations...) })
	if len(got) != 2 || got[0].ID != "int-1" || got[1].ID != "int-2" {
		t.Fatalf("expected hydrated & ordered integrations [int-1 int-2], got %+v", got)
	}
}

// TestWorkbenchPolishVisualSnapshots captures 5 1440x900 visual audit PNGs for 1:1 parity review:
// 0. parity_00_sidecar_welcome.png   — Chat + Expanded Sidecar Welcome Launcher Menu (NO right vertical strip!)
// 1. parity_01_chat_editor.png       — Restored 1:1 Left NavRail + Session Rail footer + Editable Sidecar File Tab
// 2. parity_02_sidecar_dbx_tab.png   — Multi-tab Sidecar ([文件 ×] [数据库 ×] [+]) cleanly beside Chat
// 3. parity_03_direct_sentinel.png   — Standalone Left NavRail 哨兵 full-width page (NO inner left rail)
// 4. parity_04_settings_window.png   — 13-tab Braun ET66 Settings Workbench
func TestWorkbenchPolishVisualSnapshots(t *testing.T) {
	ui.TakeTurn(t)
	snapDir := strings.TrimSpace(os.Getenv("ASTRORDER_POLISH_SNAPSHOT_DIR"))
	if snapDir == "" {
		snapDir = polishSnapshotDir
	}
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		snapDir = t.TempDir()
	}

	srv := newM2ShowcaseServer(t)
	defer srv.Close()

	st, pc, sessMain := makeRichWorkbenchStore(t)
	st.ApplyPreferences(api.WorkspacePreferences{
		Appearance: map[string]api.ProjectAppearance{
			"project:connection:wsl\x00proj-astrorder": {Icon: "glass-orbit", Color: "orange"},
			"project:connection:wsl\x00proj-noosphere": {Icon: "dashboard", Color: "blue"},
			"project:connection:ssh-lab\x00proj-lab":   {Icon: "coffee", Color: "emerald"},
		},
		SessionPins:    map[string]bool{sessMain.Key(): true},
		PinnedProjects: []string{"proj-astrorder"},
		ProjectOrder:   []string{"proj-astrorder", "proj-noosphere", "proj-lab"},
	})
	st.SetCommands(sessMain.AgentID, sessMain.ID, []api.Command{
		{
			ID:        "ancient-failed-cmd-1",
			SessionID: sessMain.ID,
			AgentID:   sessMain.AgentID,
			Action:    "send",
			State:     "failed",
			Text:      "ANCIENT_STALE_FAILED_COMMAND_MUST_NOT_APPEAR",
			Error:     "historical timeout from last week",
		},
	})

	sampleEditableGo := strings.Join([]string{
		"package sidecar",
		"",
		"import \"context\"",
		"",
		"// SaveFile persists live edits via POST /api/v1/system/write-file.",
		"func SaveFile(ctx context.Context, path, body string) error {",
		"\treturn writeWorkspaceFile(ctx, path, body)",
		"}",
		"",
	}, "\n")

	st.Update(func(s *state.State) {
		s.Dark = false
		s.PerfHUDVisible = false
		s.Sidecar.Open = true
		s.Sidecar.Tab = state.SidecarWelcome
		s.Sidecar.OpenTabs = nil
		s.Sidecar.Width = 560
		s.EnabledPlugins["web-ai-viewer"] = true
		s.EnabledPlugins["blackboard-viewer"] = true
		s.EnabledPlugins["memory-viewer"] = true
		s.EnabledPlugins["workspace-noosphere"] = true
		s.EnabledPlugins["bastion-ssh"] = true
		s.EnabledPlugins["colab-compute"] = true
		s.EnabledPlugins["gitlab-ci-viewer"] = true
		s.EnabledPlugins["dbx-viewer"] = true
		s.Sidecar.FileTree = api.FileTree{
			Root: sessMain.Workspace,
			Items: []api.FileTreeEntry{
				{Name: "internal", Path: sessMain.Workspace + "/internal", IsDir: true},
				{Name: "files.go", Path: sessMain.Workspace + "/internal/features/sidecar/files.go", IsDir: false, Size: 2480},
				{Name: "workbench.go", Path: sessMain.Workspace + "/internal/shell/workbench.go", IsDir: false, Size: 4120},
				{Name: "README.md", Path: sessMain.Workspace + "/README.md", IsDir: false, Size: 890},
			},
		}
		s.Sidecar.SelectedFilePath = sessMain.Workspace + "/internal/features/sidecar/files.go"
		s.Sidecar.SelectedFileContent = sampleEditableGo
		s.Approvals["ap-1"] = api.Approval{
			ID:        "ap-1",
			AgentID:   sessMain.AgentID,
			SessionID: sessMain.ID,
			Title:     "批准执行生产环境预检脚本",
			State:     "pending",
		}
	})

	client := api.NewClientWithHTTP(srv.URL, "polish-snap-token", srv.Client())
	wb := NewWorkbench(st, client, pc)
	defer wb.Stop()

	tt := ui.NewTesterWith(wb.View, 1440, 900, ui.TesterOptions{Now: fixedSnapshotNow})
	t.Cleanup(tt.Close)
	settleFrames(tt, 60*time.Millisecond, 3)

	// 0. parity_00_sidecar_welcome.png — Chat + Sidecar Welcome Launcher Menu (1:1 Screenshot 2!)
	if !tt.HasText("AI 网页台") || !tt.HasText("SSH 桥接") || !tt.HasText("推荐工作区") {
		t.Fatalf("parity_00_sidecar_welcome missing welcome menu items; texts=%v", tt.Texts())
	}
	if tt.HasText("ANCIENT_STALE_FAILED_COMMAND_MUST_NOT_APPEAR") {
		t.Fatal("leaked ancient failed command above composer")
	}
	saveSnapshotPNG(t, snapDir, "parity_00_sidecar_welcome.png", tt.Image())

	// 1. parity_01_chat_editor.png — Dedicated File Tree tab + Separate Full-Height Editable files.go tab!
	filesGoPath := sessMain.Workspace + "/internal/features/sidecar/files.go"
	wb.Sidecar().OpenTab(state.SidecarFiles)
	wb.Sidecar().OpenFile(filesGoPath)
	settleFrames(tt, 40*time.Millisecond, 2)
	editedGo := strings.Replace(
		sampleEditableGo,
		"\treturn writeWorkspaceFile(ctx, path, body)",
		"\t// Braun ET66 live editable Sidecar\n\treturn writeWorkspaceFile(ctx, path, body)",
		1,
	)
	wb.Sidecar().SetEditorContent(editedGo)
	settleFrames(tt, 20*time.Millisecond, 2)
	if !tt.HasText("保存") || !tt.HasText("● 未保存") || !tt.HasText("还原") {
		t.Fatalf("parity_01_chat_editor missing editable Sidecar dirty toolbar; texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "parity_01_chat_editor.png", tt.Image())

	// 8. parity_08_sidecar_markdown_toc.png — 1:1 Separate [文件 (astrorder) ×] + [</> AGENTS.md ×] in default Markdown Reading Mode with left 目录 TOC!
	agentsMDPath := sessMain.Workspace + "/AGENTS.md"
	sampleAgentsMD := strings.Join([]string{
		"# 项目操作约束",
		"",
		"## 本机发布前置审批（强制红线）",
		"",
		"- **严禁未经用户明确同意直接发布、同步或重启任何本机已安装组件**（包括 `node scripts/deploy-local.mjs`、`astrorderctl.exe service app stop|restart`、覆盖 `<InstallDir>`）。",
		"- 大内核重启或本机发布会中断进行中的会议录音与实时连接；即使此前已获准开发，也不可默认视为同意立即发布。",
		"- **默认流程**：仅在工作区内完成代码改动、测试与构建校验，完成后汇报结果并主动询问是否发布。",
		"",
		"## 小内核与服务边界",
		"",
		"- **小内核更新仅暂存不激活**：Agent 仅可构建、校验并暂存 `astrorder-sessiond.exe.new`，严禁自行停止、重启或更新小内核。",
		"- **受控启停大内核**：启停大内核必须经已安装的 `astrorderctl.exe service app` 或 `scripts/deploy-local.mjs`，禁止直接裸杀/裸起 `astrorder-app.exe`。",
	}, "\n")
	st.Update(func(s *state.State) {
		s.Sidecar.SelectedFilePath = agentsMDPath
		s.Sidecar.SelectedFileContent = sampleAgentsMD
	})
	wb.Sidecar().CloseTab(sidecar.SidecarFileTab(filesGoPath))
	wb.Sidecar().OpenFile(agentsMDPath)
	settleFrames(tt, 40*time.Millisecond, 2)
	if !tt.HasText("目录") || !tt.HasText("项目操作约束") || !tt.HasText("阅读") || !tt.HasText("源码") {
		t.Fatalf("parity_08_sidecar_markdown_toc missing Markdown TOC reading view; texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "parity_08_sidecar_markdown_toc.png", tt.Image())

	// 2. parity_02_sidecar_dbx_tab.png — Multi-tab Sidecar ([文件 ×] [数据库 ×] [+]) with real DBX plugins_host
	wb.Sidecar().OpenTab(sidecar.SidecarDBX)
	settleFrames(tt, 180*time.Millisecond, 4)
	if !tt.HasText("DBX 数据库工作台") {
		t.Fatalf("parity_02_sidecar_dbx_tab missing DBX 数据库工作台; texts=%v", tt.Texts())
	}
	saveSnapshotPNG(t, snapDir, "parity_02_sidecar_dbx_tab.png", tt.Image())

	// 3. parity_03_direct_sentinel.png — Left NavRail 哨兵 on-demand WebView RoutePluginPage!
	wb.Navigate(state.RouteOps, state.OpsTabWebSentinel)
	settleFrames(tt, 60*time.Millisecond, 3)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("网页哨兵") && tt.HasText("在浏览器中打开")
	}, "Direct WebView Web Sentinel RoutePluginPage hydration")
	settleFrames(tt, 30*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "parity_03_direct_sentinel.png", tt.Image())

	// 4. parity_04_settings_window.png — Dedicated Settings view render!
	wb.OpenSettings(state.SettingsTabGeneral)
	settleFrames(tt, 160*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("常规与外观") && tt.HasText("密钥管理") && tt.HasText("诊断与性能")
	}, "Dedicated Settings render hydration")
	settleFrames(tt, 30*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "parity_04_settings_window.png", tt.Image())

	// 5. parity_05_analytics_direct.png — 1:1 统计 (会话 Token) with live 2.72B tokens, GPU RingGauge & Daily Trend Bar Chart!
	wb.Navigate(state.RouteOps, state.OpsTabAnalytics)
	settleFrames(tt, 180*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("会话 Token 统计") && tt.HasText("2.72B") && tt.HasText("每日消耗趋势")
	}, "Analytics Direct Token Usage hydration")
	settleFrames(tt, 30*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "parity_05_analytics_direct.png", tt.Image())

	// 6. parity_06_analytics_cli.png — 1:1 统计 (CLI 使用) tab!
	if err := tt.Click("CLI 使用"); err != nil {
		t.Fatalf("click CLI 使用 tab: %v", err)
	}
	settleFrames(tt, 180*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("星序 CLI 使用统计") && tt.HasText("716") && tt.HasText("browser.cdp")
	}, "Analytics CLI Usage hydration")
	settleFrames(tt, 30*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "parity_06_analytics_cli.png", tt.Image())

	// 7. parity_07_monitor_matrix.png — 1:1 矩阵 (多会话实时监控矩阵 + left Session Rail)!
	wb.Navigate(state.RouteOps, state.OpsTabMonitor)
	settleFrames(tt, 180*time.Millisecond, 4)
	waitFor(t, 3*time.Second, func() bool {
		tt.Frame()
		return tt.HasText("多会话矩阵") && tt.HasText("星序原生工作台 M1 架构联调")
	}, "Monitor Multi-Session Matrix hydration")
	settleFrames(tt, 30*time.Millisecond, 2)
	saveSnapshotPNG(t, snapDir, "parity_07_monitor_matrix.png", tt.Image())
	assertCleanShellReactivity(t, tt)
}
