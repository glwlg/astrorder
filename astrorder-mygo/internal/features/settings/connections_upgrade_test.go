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

func TestConnectionsBatchAgentUpgradeFullFlow(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu         sync.Mutex
		targetHits int
		startCalls []struct {
			AgentIDs []string `json:"agent_ids"`
			Title    string   `json:"title"`
		}
		jobPolls        int
		cancelCalls     int
		forceCancelMode bool
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections":
			_ = json.NewEncoder(w).Encode(api.ConnectionsSnapshot{
				SSH: []api.SSHConnectionRecord{
					{ID: "ssh-debian", DisplayName: "Debian", Host: "192.168.1.100", Port: 22, User: "luwei", Connected: true, State: "connected"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/environments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.EnvironmentInfo{
					{
						ID:    "local",
						Kind:  "local",
						Name:  "本机",
						State: "connected",
						Agents: []map[string]any{
							{"kind": "codex", "status": "connected", "available": true, "detail": "本机运行时已连接。"},
							{"kind": "hermes", "status": "disconnected", "available": true, "detail": "已主动断联。"},
						},
					},
					{
						ID:    "ssh-debian",
						Kind:  "ssh",
						Name:  "Debian",
						State: "connected",
						Agents: []map[string]any{
							{"kind": "codex", "status": "connected", "available": true, "detail": "远程 SSH 已连接。"},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agents/upgrade/targets":
			mu.Lock()
			targetHits++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgentUpgradeTarget{
					{
						ID:             "local-codex",
						Name:           "本机 Codex",
						Kind:           "codex",
						Status:         "connected",
						ConnectionID:   "local",
						CurrentVersion: "0.21.0",
						LatestVersion:  "0.24.0",
						HasUpdate:      true,
					},
					{
						ID:             "local-hermes",
						Name:           "本机 Hermes",
						Kind:           "hermes",
						Status:         "disconnected",
						ConnectionID:   "local",
						CurrentVersion: "1.4.2",
						LatestVersion:  "1.4.2",
						HasUpdate:      false,
					},
					{
						ID:             "ssh-debian-codex",
						Name:           "Debian · Codex",
						Kind:           "codex",
						Status:         "connected",
						ConnectionID:   "ssh-debian",
						CurrentVersion: "0.20.1",
						LatestVersion:  "0.24.0",
						HasUpdate:      true,
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents/upgrade/jobs":
			var req struct {
				AgentIDs []string `json:"agent_ids"`
				Title    string   `json:"title"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			startCalls = append(startCalls, req)
			jobPolls = 0
			mu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(api.AgentUpgradeJob{
				ID:      "upgrade-job-1",
				Title:   req.Title,
				Status:  "running",
				Detail:  "正在升级：本机 Codex（1/2）",
				Log:     "[1/2] 本机 Codex\n[EXEC] npm install -g @openai/codex@latest\n",
				Current: 1,
				Total:   len(req.AgentIDs),
				Target:  "本机 Codex",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/agents/upgrade/jobs":
			mu.Lock()
			if len(startCalls) == 0 {
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.AgentUpgradeJob{}})
				return
			}
			jobPolls++
			polls := jobPolls
			cancelMode := forceCancelMode
			cancelled := cancelCalls > 0
			mu.Unlock()

			if cancelMode {
				st := "running"
				det := "正在升级：本机 Codex（1/2）"
				if cancelled {
					st = "cancelled"
					det = "升级已取消：成功 0，失败 0"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.AgentUpgradeJob{
						{
							ID:      "upgrade-job-1",
							Title:   "批量升级 Agent (2)",
							Status:  st,
							Detail:  det,
							Log:     "[1/2] 本机 Codex\n[EXEC] npm install -g @openai/codex@latest\n",
							Current: 1,
							Total:   2,
							Target:  "本机 Codex",
						},
					},
				})
				return
			}

			if polls < 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []api.AgentUpgradeJob{
						{
							ID:      "upgrade-job-1",
							Title:   "批量升级 Agent (2)",
							Status:  "running",
							Detail:  "正在升级：Debian · Codex（2/2）",
							Log:     "[1/2] 本机 Codex\n[DONE] 本机 Codex 升级成功\n[2/2] Debian · Codex\n[EXEC] ssh luwei@192.168.1.100 npm install -g @openai/codex@latest\n",
							Current: 2,
							Total:   2,
							Target:  "Debian · Codex",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.AgentUpgradeJob{
					{
						ID:      "upgrade-job-1",
						Title:   "批量升级 Agent (2)",
						Status:  "completed",
						Detail:  "升级结束：成功 2，失败 0",
						Log:     "[1/2] 本机 Codex\n[DONE] 本机 Codex 升级成功\n[2/2] Debian · Codex\n[DONE] Debian · Codex 升级成功\n",
						Current: 2,
						Total:   2,
						Target:  "Debian · Codex",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/agents/upgrade/jobs/upgrade-job-1/cancel":
			mu.Lock()
			cancelCalls++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"cancelled": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.ToolchainTarget{{ID: "local", Kind: "local", Name: "本机"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/status":
			_ = json.NewEncoder(w).Encode(api.ToolchainReport{EnvironmentID: "local", TargetKind: "local", TargetName: "本机"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/network":
			_ = json.NewEncoder(w).Encode(api.ToolchainNetworkSettings{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/install/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.ToolchainInstallJob{}})
		case r.Method == http.MethodGet && (r.URL.Path == "/api/v1/extensions" || r.URL.Path == "/api/v1/extensions/marketplace"):
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: map[string]bool{}, Configs: map[string]map[string]any{}})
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
	}, 1160, 860)
	t.Cleanup(tt.Close)

	// 1. Connections tab renders both 全节点升级 and 升级本节点 Agent + 初始化环境!
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("全节点升级") && tt.HasText("升级本节点 Agent") && tt.HasText("初始化环境") && tt.HasText("Debian")
	}, "connections tab hydrated with batch upgrade buttons")

	// 2. Click 全节点升级 -> loads targets, auto-selects only the 2 updatable Agents!
	if err := tt.Click("全节点升级"); err != nil {
		t.Fatalf("click 全节点升级: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("本机 Codex") && tt.HasText("Debian · Codex") && tt.HasText("0.21.0") && tt.HasText("0.24.0") && tt.HasText("已选中 2 / 3 个 Agent")
	}, "upgrade targets loaded with 2 updatable agents auto-selected")
	tt.Frame()
	writeAuditPNG(t, resolveAuditSnapshotDir(t), "audit_settings_connections_upgrade_list.png", tt.Image())

	// 3. Switch to 升级本节点 Agent (node scope for local) -> filters out Debian · Codex!
	if err := tt.Click("升级本节点 Agent"); err != nil {
		t.Fatalf("click 升级本节点 Agent: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("已选中 1 / 2 个 Agent") && !tt.HasText("Debian · Codex")
	}, "node scope filters targets strictly to local node")

	// Switch back to all nodes and start batch upgrade of the 2 updatable targets.
	if err := tt.Click("全节点升级"); err != nil {
		t.Fatalf("click 全节点升级 again: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("开始升级选中 Agent (2)")
	}, "all nodes scope restored")

	if err := tt.Click("开始升级选中 Agent (2)"); err != nil {
		t.Fatalf("click 开始升级选中 Agent (2): %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("总进度：1 / 2") && tt.HasText("正在升级: 本机 Codex")
	}, "batch upgrade started and shows live running log")
	tt.Frame()
	writeAuditPNG(t, resolveAuditSnapshotDir(t), "audit_settings_connections_upgrade_running.png", tt.Image())

	// Wait for polling to complete and refresh UI.
	waitUntil(t, tt, 4*time.Second, func() bool {
		return tt.HasText("升级结束：成功 2，失败 0") && tt.HasText("升级完成") && tt.HasText("返回列表")
	}, "batch upgrade polled to completed state")

	mu.Lock()
	if len(startCalls) != 1 || len(startCalls[0].AgentIDs) != 2 || startCalls[0].AgentIDs[0] != "local-codex" || startCalls[0].AgentIDs[1] != "ssh-debian-codex" {
		t.Fatalf("unexpected startUpgradeJob payload: %+v", startCalls)
	}
	if targetHits < 2 {
		t.Fatalf("expected target inspection calls >= 2, got %d", targetHits)
	}
	// Now test cancellation path!
	forceCancelMode = true
	mu.Unlock()

	if err := tt.Click("返回列表"); err != nil {
		t.Fatalf("click 返回列表: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("开始升级选中 Agent (2)")
	}, "returned to version inspection list")
	if err := tt.Click("开始升级选中 Agent (2)"); err != nil {
		t.Fatalf("start second upgrade job for cancel test: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("中止升级")
	}, "running job shows 中止升级 button")
	if err := tt.Click("中止升级"); err != nil {
		t.Fatalf("click 中止升级: %v", err)
	}
	waitUntil(t, tt, 3*time.Second, func() bool {
		mu.Lock()
		c := cancelCalls
		mu.Unlock()
		return c == 1 && tt.HasText("升级已取消：成功 0，失败 0")
	}, "cancel request sent and cancelled status reflected")

	// 4. Verify 初始化环境 jumps directly to 本地运行时与工具链!
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("close upgrade panel: %v", err)
	}
	tt.Frame()
	if err := tt.Click("初始化环境 本机"); err != nil {
		t.Fatalf("click 初始化环境 本机: %v", err)
	}
	tt.Frame()
	if !strings.EqualFold(pg.ActiveTab(), state.SettingsTabPlugins) || pg.plugins.category != PluginCatRuntime {
		t.Fatalf("expected 初始化环境 to jump to Plugins/Runtime, got tab=%q cat=%q", pg.ActiveTab(), pg.plugins.category)
	}
	assertCleanUI(t, tt)
}
