package settings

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
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestPluginsToolchainFullFlow(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu             sync.Mutex
		uvInstalled    bool
		uvExecPath     string
		savedProxy     string
		savedMirror    string
		installCalls   []api.ToolchainInstallRequest
		jobPolls       int
		validateCalls  int
		saveExecCalls  int
		networkPutHits int
		pluginEnabled  = map[string]bool{}
	)

	buildReport := func() api.ToolchainReport {
		mu.Lock()
		inst := uvInstalled
		execPath := uvExecPath
		mu.Unlock()
		uvReadiness := "missing"
		uvVer := ""
		if inst {
			uvReadiness = "ready"
			uvVer = "0.13.14"
		}
		return api.ToolchainReport{
			EnvironmentID: "local",
			TargetKind:    "local",
			TargetName:    "本机",
			OS:            "windows",
			Arch:          "amd64",
			Items: []api.ToolchainItemStatus{
				{
					ID:                  "codex",
					Kind:                "agent",
					Name:                "OpenAI Codex",
					Description:         "OpenAI Codex 原生命令行编程 Agent",
					Installed:           false,
					Readiness:           "missing",
					MissingDependencies: []string{"node"},
					Recipes: []api.ToolchainRecipe{
						{ID: "codex-npm-win", Label: "npm 安装", Mode: "background", Command: "npm install -g @openai/codex@latest"},
					},
				},
				{
					ID:          "uv",
					Kind:        "tool",
					Group:       "core",
					Name:        "uv",
					Description: "极速 Python 包与虚拟环境管理器（自带 uvx）",
					Installed:   inst,
					InPath:      inst,
					Readiness:   uvReadiness,
					Version:     uvVer,
					Executable:  execPath,
					Recipes: []api.ToolchainRecipe{
						{ID: "uv-portable", Label: "免 winget 便携版 uv", Mode: "background", Shell: "builtin", Command: "builtin:portable-uv"},
					},
				},
				{
					ID:          "node",
					Kind:        "tool",
					Group:       "core",
					Name:        "Node.js / npm",
					Description: "JavaScript 运行时与包管理器",
					Installed:   true,
					InPath:      true,
					Readiness:   "ready",
					Version:     "22.24.0",
					Executable:  `C:\Users\demo\AppData\Local\Astrorder\data\runtimes\node\node.exe`,
					Recipes: []api.ToolchainRecipe{
						{ID: "node-portable", Label: "便携版 Node.js", Mode: "background", Shell: "builtin", Command: "builtin:portable-node"},
					},
				},
				{
					ID:          "python",
					Kind:        "tool",
					Group:       "extra",
					Name:        "Python (uv 托管)",
					Description: "通过 uv 托管 Python 运行时",
					Installed:   false,
					Readiness:   "missing",
					Recipes: []api.ToolchainRecipe{
						{ID: "python-uv", Label: "uv python install", Mode: "background", Command: "uv python install 3.12"},
					},
				},
			},
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.PluginSummary{}})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/plugins/settings" || r.URL.Path == "/api/v1/plugin-settings"):
			mu.Lock()
			en := make(map[string]bool, len(pluginEnabled))
			for k, v := range pluginEnabled {
				en[k] = v
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: en, Configs: map[string]map[string]any{}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			for k, v := range patch.Enabled {
				pluginEnabled[k] = v
			}
			en := make(map[string]bool, len(pluginEnabled))
			for k, v := range pluginEnabled {
				en[k] = v
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: en, Configs: map[string]map[string]any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions/marketplace":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.MarketplacePluginEntry{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.ToolchainTarget{
					{ID: "local", Kind: "local", Name: "本机"},
					{ID: "ssh:dev-box", Kind: "ssh", Name: "dev-box"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/status":
			_ = json.NewEncoder(w).Encode(buildReport())
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/network":
			mu.Lock()
			netRes := api.ToolchainNetworkSettings{
				Default: api.ToolchainNetworkProfile{ProxyURL: savedProxy, Mirror: savedMirror},
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(netRes)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/toolchain/network":
			var body struct {
				ProxyURL string `json:"proxy_url"`
				Mirror   string `json:"mirror"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			savedProxy = body.ProxyURL
			savedMirror = body.Mirror
			networkPutHits++
			netRes := api.ToolchainNetworkSettings{
				Default: api.ToolchainNetworkProfile{ProxyURL: savedProxy, Mirror: savedMirror},
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(netRes)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/install/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.ToolchainInstallJob{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/toolchain/install/jobs":
			var req api.ToolchainInstallRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			installCalls = append(installCalls, req)
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(api.ToolchainInstallJob{
				ID:            "install-uv-1",
				Title:         req.Title,
				EnvironmentID: req.EnvironmentID,
				ToolIDs:       req.ToolIDs,
				Status:        "running",
				Detail:        "正在安装：uv（1/1）",
				Log:           "[DOWNLOAD] 正在下载便携版 uv…\n",
				Current:       1,
				Total:         1,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/install/jobs/install-uv-1":
			mu.Lock()
			jobPolls++
			uvInstalled = true
			uvExecPath = `C:\Users\demo\AppData\Local\Astrorder\data\runtimes\uv\uv.exe`
			mu.Unlock()
			rep := buildReport()
			_ = json.NewEncoder(w).Encode(api.ToolchainInstallJob{
				ID:            "install-uv-1",
				Title:         "安装 uv（本机）",
				EnvironmentID: "local",
				ToolIDs:       []string{"uv"},
				Status:        "completed",
				Detail:        "安装结束：成功 1，失败 0",
				Log:           "[DOWNLOAD] 正在下载便携版 uv…\n[DONE] uv 便携运行时安装完成\n",
				Current:       1,
				Total:         1,
				Report:        &rep,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/toolchain/validate":
			mu.Lock()
			validateCalls++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.ToolchainValidateResult{
				Valid:        true,
				ResolvedPath: `C:\Tools\uv.exe`,
				Version:      "0.13.14",
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/toolchain/executable":
			mu.Lock()
			saveExecCalls++
			uvInstalled = true
			uvExecPath = `C:\Tools\uv.exe`
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.ToolchainSaveExecutableResult{
				Saved:   true,
				Message: "已保存 uv 路径",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections":
			_ = json.NewEncoder(w).Encode(api.ConnectionsSnapshot{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/environments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.EnvironmentInfo{
					{
						ID:    "local",
						Kind:  "local",
						Name:  "本机",
						State: "connected",
						Agents: []map[string]any{
							{"kind": "codex", "status": "disconnected", "available": false, "detail": "未发现可用的本机运行时。"},
						},
					},
				},
			})
		default:
			http.Error(w, "unhandled "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) { s.Connected = true })
	client := api.NewClientWithHTTP(srv.URL, "test-token", srv.Client())
	pg := NewPage(st, client, perf.NewCollector(32), Callbacks{})
	pg.SetSettingsMode(SettingsModeAdvanced)
	pg.SetTab(state.SettingsTabConnections)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1160, 1400)
	t.Cleanup(tt.Close)

	// 1. Connections tab shows 一键安装 for unavailable local Codex -> clicking jumps to 本地运行时与工具链.
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("一键安装") && tt.HasText("未发现可用的本机运行时。")
	}, "connections tab renders 一键安装 for missing local codex")

	if err := tt.Click("一键安装 codex"); err != nil {
		t.Fatalf("click 一键安装 codex: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return pg.ActiveTab() == state.SettingsTabPlugins &&
			pg.plugins.category == PluginCatRuntime &&
			tt.HasText("AI Agent 引擎") &&
			tt.HasText("OpenAI Codex") &&
			tt.HasText("uv") &&
			tt.HasText("Node.js / npm")
	}, "toolchain section hydrated with Agent engines and core tools")

	// 1b. Toggle native Agent engine switch directly inside 本地运行时与工具链!
	if !tt.HasText("已启用") {
		t.Fatalf("expected OpenAI Codex agent card in Toolchain tab to show 已启用 pill")
	}
	if err := tt.Click("开关插件 agent-codex"); err != nil {
		t.Fatalf("click 开关插件 agent-codex in Toolchain tab: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		v, ok := pluginEnabled["agent-codex"]
		mu.Unlock()
		return ok && !v && tt.HasText("已停用") && !st.IsAgentKindEnabled("codex")
	}, "agent-codex toggled OFF directly from Toolchain card")
	// Capture visual audit snapshot of 本地运行时与工具链 with Agent engine switches!
	writeAuditPNG(t, resolveAuditSnapshotDir(t), "audit_settings_toolchain_agents.png", tt.Image())
	// Re-enable agent-codex so subsequent steps see clean state.
	if err := tt.Click("开关插件 agent-codex"); err != nil {
		t.Fatalf("re-enable 开关插件 agent-codex: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		v, ok := pluginEnabled["agent-codex"]
		mu.Unlock()
		return ok && v && st.IsAgentKindEnabled("codex")
	}, "agent-codex re-enabled directly from Toolchain card")

	// 2. One-click install uv -> streams log, polls to completed, updates uv badge to v0.13.14.
	if err := tt.Click("一键安装 uv"); err != nil {
		t.Fatalf("click 一键安装 uv: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, func() bool {
		mu.Lock()
		n := len(installCalls)
		polls := jobPolls
		mu.Unlock()
		return n == 1 && polls >= 1 && tt.HasText("安装完成") && tt.HasText("v0.13.14")
	}, "uv one-click install completed and updated status")

	mu.Lock()
	if len(installCalls) == 0 || !installCalls[0].IncludeDeps || len(installCalls[0].ToolIDs) != 1 || installCalls[0].ToolIDs[0] != "uv" {
		t.Fatalf("unexpected install request: %+v", installCalls)
	}
	mu.Unlock()

	// 3. Configure custom executable path (validate + save).
	if err := tt.Click("指定路径 uv"); err != nil {
		t.Fatalf("click 指定路径 uv: %v", err)
	}
	tt.Frame()
	pg.plugins.tc.pathDraft = `C:\Tools\uv.exe`
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("校验路径"); err != nil {
		t.Fatalf("click 校验路径: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("校验通过")
	}, "validate executable path")

	if err := tt.Click("校验并保存"); err != nil {
		t.Fatalf("click 校验并保存: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return validateCalls == 1 && saveExecCalls == 1 && pg.plugins.tc.pathTargetID == ""
	}, "save executable path")

	// 4. Configure persistent proxy & mirror network settings.
	if err := tt.Click("代理 / 镜像"); err != nil {
		t.Fatalf("click 代理 / 镜像: %v", err)
	}
	tt.Frame()
	pg.plugins.tc.netProxyDraft = "http://127.0.0.1:7890"
	pg.plugins.tc.netMirrorDraft = "cn"
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("保存默认设置"); err != nil {
		t.Fatalf("click 保存默认设置: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return networkPutHits == 1 && tt.HasText("已配默认代理/镜像")
	}, "save toolchain network settings")

	// 5. Verify extra tools sub-filter reveals Python.
	if err := tt.Click("扩展工具 (1)"); err != nil {
		t.Fatalf("click 扩展工具 (1): %v", err)
	}
	tt.Frame()
	if !tt.HasText("Python (uv 托管)") {
		t.Fatalf("expected extra tool Python under 扩展工具 filter; texts=%v", tt.Texts())
	}

	// 6. Verify plugin config drawer uvx error displays direct jump to 本地运行时与工具链.
	pg.plugins.category = PluginCatAll
	pg.plugins.drawerOpen = true
	pg.plugins.drawerPlugin = api.PluginSummary{ID: "desktop-control", Name: "电脑控制"}
	pg.plugins.drawerTestOK = false
	pg.plugins.drawerTestMsg = `未找到 uvx 命令（"uvx"）；请先在「设置 → 功能与插件 → 本地运行时与工具链」安装 uv`
	pg.bumpUI()
	tt.Frame()
	if !tt.HasText("前往安装 uv / 本地运行时") {
		t.Fatalf("expected quick jump button in drawer for uvx missing error")
	}
	if err := tt.Click("前往安装 uv / 本地运行时"); err != nil {
		t.Fatalf("click 前往安装 uv / 本地运行时: %v", err)
	}
	tt.Frame()
	if pg.plugins.drawerOpen || pg.plugins.category != PluginCatRuntime || !strings.EqualFold(pg.ActiveTab(), state.SettingsTabPlugins) {
		t.Fatalf("expected drawer closed and switched to PluginCatRuntime; drawerOpen=%v cat=%q tab=%q", pg.plugins.drawerOpen, pg.plugins.category, pg.ActiveTab())
	}
	assertCleanUI(t, tt)
}
