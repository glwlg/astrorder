package settings

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func waitCondition(t *testing.T, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("condition did not become true within %s", timeout)
}

func assertNoReactiveWarnings(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Fatalf("reactive warnings detected: untracked=%v ownedWrites=%v staticEffects=%v",
			tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestP01IdleReconnectContractErrorsAndRender(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu        sync.Mutex
		putBodies []map[string]any
		rejectPut bool
		runCount  int
		rejectRun bool
		gotOrigin string
		gotAuth   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections/idle-reconnect":
			_ = json.NewEncoder(w).Encode(api.IdleReconnectStatusResponse{
				Settings: api.IdleReconnectSettings{
					Enabled:     true,
					WindowStart: "02:30",
					WindowEnd:   "05:30",
					MinIdleMin:  15,
				},
				NextWindowAt: "2027-01-03T02:30:00Z",
				BusyReason:   "会议录音进行中",
				LastRun: &api.IdleReconnectRunSummary{
					Trigger:     "scheduled",
					Status:      "completed",
					Message:     "已重连 2 个空闲 Agent",
					Reconnected: 2,
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/connections/idle-reconnect":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			putBodies = append(putBodies, body)
			shouldFail := rejectPut
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "空闲等待时长需在 1 到 120 分钟之间"})
				return
			}
			minIdle, _ := body["min_idle_min"].(float64)
			if minIdle < 1 || minIdle > 120 {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "missing min_idle_min"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.IdleReconnectStatusResponse{
				Settings: api.IdleReconnectSettings{
					Enabled:     body["enabled"] == true,
					WindowStart: body["window_start"].(string),
					WindowEnd:   body["window_end"].(string),
					MinIdleMin:  int(minIdle),
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/connections/idle-reconnect/run":
			mu.Lock()
			runCount++
			gotOrigin = r.Header.Get("Origin")
			gotAuth = r.Header.Get("Authorization")
			shouldFail := rejectRun
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "daemon unavailable"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.IdleReconnectStatusResponse{
				Settings: api.IdleReconnectSettings{Enabled: true, WindowStart: "03:00", WindowEnd: "06:00", MinIdleMin: 20},
				LastRun: &api.IdleReconnectRunSummary{
					Trigger:     "manual",
					Status:      "completed",
					Message:     "手动重连 1 个空闲 Agent",
					Reconnected: 1,
				},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	c := api.NewClientWithHTTP(srv.URL, "tok-123", srv.Client())
	pg := NewPage(st, c, perf.NewCollector(16), Callbacks{})

	// 1. Fetch nested contract and hydrate cleanly
	resp, err := pg.FetchIdleReconnectStatus(context.Background())
	if err != nil {
		t.Fatalf("FetchIdleReconnectStatus: %v", err)
	}
	pg.ApplyIdleReconnectResponseToInbox(resp)
	pg.drainAsync()
	if !pg.general.idleEnabled || pg.general.idleWindowStart != "02:30" || pg.general.idleWindowEnd != "05:30" || pg.general.idleMinutesText != "15" {
		t.Fatalf("failed to hydrate nested idle reconnect settings: %+v", pg.general)
	}
	if !strings.Contains(pg.general.idleNotice, "会议录音进行中") || !strings.Contains(pg.general.idleNotice, "已重连 2 个空闲 Agent") {
		t.Fatalf("expected busy_reason and last_run.message in notice, got %q", pg.general.idleNotice)
	}

	// 2. Save sends canonical min_idle_min (never idle_minutes)
	pg.SaveIdleReconnectSettingsAsync(api.IdleReconnectSettings{
		Enabled:     true,
		WindowStart: "03:00",
		WindowEnd:   "06:00",
		MinIdleMin:  20,
	})
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return len(putBodies) == 1 && pg.general.idleMinutesText == "20"
	})
	mu.Lock()
	firstBody := putBodies[0]
	mu.Unlock()
	if _, hasBadKey := firstBody["idle_minutes"]; hasBadKey {
		t.Fatalf("PUT sent legacy idle_minutes key: %v", firstBody)
	}
	if firstBody["min_idle_min"] != float64(20) {
		t.Fatalf("expected min_idle_min=20, got %v", firstBody)
	}

	// 3. Server 422 MUST surface error and NEVER report fake success
	mu.Lock()
	rejectPut = true
	mu.Unlock()
	pg.SaveIdleReconnectSettingsAsync(api.IdleReconnectSettings{
		Enabled:     true,
		WindowStart: "03:00",
		WindowEnd:   "06:00",
		MinIdleMin:  25,
	})
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.general.idleNotice, "保存凌晨空闲重连计划失败")
	})

	// 4. Manual Run uses api.Client (Origin + Authorization) and surfaces last_run.message
	pg.RunIdleReconnectSweepAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.general.idleNotice, "手动重连 1 个空闲 Agent")
	})
	mu.Lock()
	if runCount != 1 || gotOrigin == "" || gotAuth != "Bearer tok-123" {
		mu.Unlock()
		t.Fatalf("RunIdleReconnect headers invalid: count=%d origin=%q auth=%q", runCount, gotOrigin, gotAuth)
	}
	rejectRun = true
	mu.Unlock()

	// 5. Run error is surfaced, never swallowed
	pg.RunIdleReconnectSweepAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.general.idleNotice, "执行空闲 Agent 重连失败")
	})

	// 6. RenderIdleReconnectSection mounts cleanly with 0 reactive warnings
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.RenderIdleReconnectSection(theme.For(false))
	}, 900, 600)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if !tt.HasText("立即重连空闲 Agent") {
		t.Fatalf("expected RenderIdleReconnectSection to render run button")
	}
}

func TestP02AIProviderTestUsesProviderIDAndDraftFields(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu       sync.Mutex
		payloads []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/providers/test" {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			payloads = append(payloads, body)
			mu.Unlock()
			if _, hasOld := body["id"]; hasOld {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "请先填写 API Key"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "latency_ms": "42"})
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})

	// Saved provider test must send "provider_id" (NOT "id")
	pg.testProviderAsync(api.AIProviderPublic{
		ID:       "prov-openai-1",
		Name:     "OpenAI",
		Protocol: "openai",
		BaseURL:  "https://api.openai.com/v1",
		Models:   []string{"gpt-5"},
	})
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.models.testResults["prov-openai-1"], "连接正常 (42ms)")
	})

	// Editor unsaved draft test passes provider_id + unsaved api_key/model/base_url
	pg.models.editID = "prov-openai-1"
	pg.models.editProtocol = "openai"
	pg.models.editBaseURL = "https://custom.example/v1"
	pg.models.editAPIKey = "sk-draft-override"
	pg.models.editModels = "gpt-5-mini, gpt-4o"
	pg.testProviderEditorDraftAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.models.testResults["__editor__"], "连接正常")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(payloads) != 2 {
		t.Fatalf("expected 2 provider test calls, got %d", len(payloads))
	}
	if payloads[0]["provider_id"] != "prov-openai-1" || payloads[0]["id"] != nil {
		t.Fatalf("saved test payload wrong: %v", payloads[0])
	}
	if payloads[1]["provider_id"] != "prov-openai-1" || payloads[1]["api_key"] != "sk-draft-override" || payloads[1]["model"] != "gpt-5-mini" {
		t.Fatalf("draft test payload wrong: %v", payloads[1])
	}
}

func TestP03BrowserEngineSendsJevUltrafastNotFastDecision(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu         sync.Mutex
		gotEngines []string
		failNext   bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/services/browser/config" && r.Method == http.MethodPost {
			var body struct {
				Engine string `json:"engine"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotEngines = append(gotEngines, body.Engine)
			shouldFail := failNext
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "db error"})
				return
			}
			if body.Engine != "browser_use" && body.Engine != "jev_ultrafast" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "请选择浏览器引擎"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"engine": body.Engine})
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.saveBrowserEngineAsync("jev_ultrafast")
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return len(gotEngines) == 1 && pg.models.browserEngine == "jev_ultrafast"
	})
	if gotEngines[0] != "jev_ultrafast" {
		t.Fatalf("expected jev_ultrafast, got %q", gotEngines[0])
	}

	// Backend failure rolls back previous value
	mu.Lock()
	failNext = true
	mu.Unlock()
	pg.saveBrowserEngineAsync("browser_use")
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return pg.models.browserEngine == "jev_ultrafast"
	})
}

func TestP05RTKNoFrameBounceAndNoFakeStrategyCard(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu       sync.Mutex
		putCount int
		failPut  bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/rtk/"):
			_ = json.NewEncoder(w).Encode(api.RTKStatus{Installed: true, Version: "1.2.3"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{"command-compression": true},
				Configs: map[string]map[string]any{},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			putCount++
			shouldFail := failPut
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "save failed"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: patch.Enabled,
				Configs: map[string]map[string]any{},
			})
		default:
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	pg := NewPage(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.loadRTKAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return pg.rtk.status.Installed && pg.rtk.enabled
	})

	// Simulate stale plugin settings remaining in p.plugins.pluginSettings while user toggles off:
	// repeated drainAsync() frames MUST NOT bounce p.rtk.enabled back to true!
	pg.plugins.pluginSettings.Enabled["command-compression"] = true
	pg.saveRTKEnabledAsync(false)
	for i := 0; i < 5; i++ {
		pg.drainAsync()
		if pg.rtk.enabled {
			t.Fatalf("frame %d bounced p.rtk.enabled back to true", i)
		}
	}
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return putCount == 1 && !pg.rtk.saving && !pg.rtk.enabled
	})

	// Failed save rolls back cleanly
	mu.Lock()
	failPut = true
	mu.Unlock()
	pg.saveRTKEnabledAsync(true)
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return !pg.rtk.saving && !pg.rtk.enabled && !st.IsPluginEnabled("command-compression")
	})

	// Render RTK tab and verify no fake strategy card
	st.SetPluginEnabled("command-compression", true)
	pg.SetTab(state.SettingsTabRTK)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if tt.HasText("压缩策略与排除规则") {
		t.Fatalf("RTK tab must not render unconsumed fake strategy card")
	}
}

func TestP16PluginsMarketplaceSecretFailToggleRollbackAndReloadPreservesSettings(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu                 sync.Mutex
		remoteInstalledID  string
		uninstalledID      string
		pluginSettingsPuts int
		extConfigFail      = true
		extEnableFail      = true
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.PluginSummary{{ID: "ext-alpha", Name: "Alpha", Source: "external", Enabled: false}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/reload":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.PluginSummary{{ID: "ext-alpha", Name: "Alpha", Source: "external", Enabled: false}, {ID: "ext-beta", Name: "Beta", Source: "external"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions/marketplace":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.MarketplacePluginEntry{
					{ID: "ext-market", Name: "Market Ext", Version: "1.0.0", DownloadURL: "https://example.com/ext.zip", SHA256: "abc123"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/install-remote":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			remoteInstalledID, _ = body["plugin_id"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"item": api.PluginSummary{ID: remoteInstalledID, Name: "Market Ext", Source: "external"}})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/extensions/ext-market":
			mu.Lock()
			uninstalledID = "ext-market"
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/ext-alpha/enable":
			mu.Lock()
			shouldFail := extEnableFail
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "policy denied"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"item": api.PluginSummary{ID: "ext-alpha", Enabled: true}})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/extensions/ext-alpha/config":
			mu.Lock()
			shouldFail := extConfigFail
			mu.Unlock()
			if shouldFail {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "vault write failed"})
				return
			}
			_ = json.NewEncoder(w).Encode(api.ExtensionConfigResponse{PluginID: "ext-alpha"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			mu.Lock()
			pluginSettingsPuts++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: map[string]bool{}, Configs: map[string]map[string]any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{"ext-alpha": false},
				Configs: map[string]map[string]any{},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	pg := NewPage(st, api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.loadPluginsAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return len(pg.plugins.backendExts) == 1 && len(pg.plugins.marketplace) == 1
	})

	// 1. Toggle failure rolls back BOTH store and local pluginSettings, and NEVER falls back to UpdatePluginSettings
	pg.togglePluginAsync(api.PluginSummary{ID: "ext-alpha", Name: "Alpha", Source: "external"}, true, nil)
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return !pg.plugins.pluginSettings.Enabled["ext-alpha"] && !st.IsPluginEnabled("ext-alpha")
	})
	mu.Lock()
	if pluginSettingsPuts != 0 {
		mu.Unlock()
		t.Fatalf("failed SetExtensionEnabled must NOT fall back to UpdatePluginSettings (got %d puts)", pluginSettingsPuts)
	}
	mu.Unlock()

	// 2. Secret save failure surfaces drawerErr, preserves SecretDraft, NEVER sets SecretsSet=true, NEVER falls back
	pg.openPluginConfigDrawer(api.PluginSummary{
		ID:     "ext-alpha",
		Name:   "Alpha",
		Source: "external",
		Settings: &api.PluginSettingsSpec{
			Mode: "schema",
			Schema: []api.PluginSettingField{
				{Key: "api_secret", Label: "API Secret", Type: "secret", Required: true},
			},
		},
	})
	pg.plugins.drawerSchemaFields[0].SecretDraft = "super-secret-value"
	pg.savePluginDrawerConfigAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return !pg.plugins.drawerSaving && strings.Contains(pg.plugins.drawerErr, "vault write failed")
	})
	if pg.plugins.drawerSecretsSet["api_secret"] {
		t.Fatalf("secret save failure must NOT falsely mark SecretsSet=true")
	}
	if pg.plugins.drawerSchemaFields[0].SecretDraft != "super-secret-value" {
		t.Fatalf("secret save failure must preserve user's draft input")
	}
	mu.Lock()
	if pluginSettingsPuts != 0 {
		mu.Unlock()
		t.Fatalf("failed secret save must NOT fall back to UpdatePluginSettings (got %d puts)", pluginSettingsPuts)
	}
	mu.Unlock()

	// 3. ReloadExtensions only updates backendExts without clobbering existing pluginSettings
	pg.plugins.pluginSettings.Enabled["user-preserved"] = true
	pg.plugins.pluginSettings.Configs["user-preserved"] = map[string]any{"k": "v"}
	items, err := pg.client.ReloadExtensions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pg.mu.Lock()
	pg.inbox.extensions = items
	pg.inbox.hasExtensions = true
	pg.mu.Unlock()
	pg.drainAsync()
	if len(pg.plugins.backendExts) != 2 || !pg.plugins.pluginSettings.Enabled["user-preserved"] || pg.plugins.pluginSettings.Configs["user-preserved"]["k"] != "v" {
		t.Fatalf("reload clobbered pluginSettings: exts=%d settings=%+v", len(pg.plugins.backendExts), pg.plugins.pluginSettings)
	}

	// 4. Marketplace install & uninstall closure
	pg.installMarketplacePluginAsync(pg.plugins.marketplace[0])
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return remoteInstalledID == "ext-market" && pg.plugins.mpInstallingID == ""
	})
	pg.uninstallPluginAsync(api.PluginSummary{ID: "ext-market", Name: "Market Ext", Source: "external"})
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return uninstalledID == "ext-market" && pg.plugins.mpUninstallingID == ""
	})
}

func TestP17AboutUpdatePollingAndApplyConfirmWithoutTouchingDaemon(t *testing.T) {
	ui.TakeTurn(t)
	var (
		statusCalls  atomic.Int32
		applyConfirm atomic.Bool
		daemonCalled atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/updates/download":
			_ = json.NewEncoder(w).Encode(api.AppUpdateStatus{
				CurrentVersion:  "0.2.0",
				Packaged:        true,
				CanSelfUpdate:   true,
				UpdateAvailable: true,
				Download:        api.AppUpdateDownloadState{State: "downloading", Version: "0.3.0", Percent: 40, DownloadedBytes: 4000, TotalBytes: 10000},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/updates/status":
			statusCalls.Add(1)
			st := api.AppUpdateStatus{
				CurrentVersion:  "0.2.0",
				Packaged:        true,
				CanSelfUpdate:   true,
				UpdateAvailable: true,
			}
			if applyConfirm.Load() {
				st.Download = api.AppUpdateDownloadState{State: "applying", Version: "0.3.0", Percent: 100}
			} else {
				st.Download = api.AppUpdateDownloadState{State: "ready", Version: "0.3.0", Filename: "astrorder.exe", FilePath: "/tmp/astrorder.exe", SHA256: "abcdef1234567890", Percent: 100}
			}
			_ = json.NewEncoder(w).Encode(st)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/updates/apply":
			var body struct {
				Confirm    bool `json:"confirm"`
				DesktopPID int  `json:"desktop_pid"`
			}
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil || !body.Confirm {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"detail": "必须明确确认安装更新"})
				return
			}
			applyConfirm.Store(true)
			_ = json.NewEncoder(w).Encode(api.AppUpdateStatus{
				CurrentVersion: "0.2.0",
				Packaged:       true,
				CanSelfUpdate:  true,
				Download:       api.AppUpdateDownloadState{State: "applying", Version: "0.3.0", Percent: 100},
			})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{
		OnUpdateDaemon: func() { daemonCalled.Store(true) },
	})
	pg.downloadUpdateAsync()
	waitCondition(t, 3*time.Second, func() bool {
		pg.drainAsync()
		return pg.about.status.Download.State == "ready"
	})
	if statusCalls.Load() < 1 {
		t.Fatalf("expected download polling to hit /updates/status")
	}

	// Render ready state with armed confirmation & apply
	pg.about.armApply = true
	pg.SetTab(state.SettingsTabAbout)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if !tt.HasText("确认安装并重启") {
		t.Fatalf("expected About tab to render armed apply confirmation button")
	}

	pg.applyUpdateAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return applyConfirm.Load()
	})
	if daemonCalled.Load() {
		t.Fatalf("applyUpdateAsync must NEVER auto-activate small-kernel daemon")
	}
}

func TestP18ModelsJevSlotModelSyncAndDefaultModePersistence(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu             sync.Mutex
		gotDefaultID   string
		gotJevSaved    map[string]any
		gotJevTested   bool
		gotSyncPreview bool
		gotSyncStarted bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/providers":
			_ = json.NewEncoder(w).Encode(api.AIProvidersConfig{
				DefaultProviderID: "prov-api",
				DefaultModel:      "gpt-5",
				Providers: []api.AIProviderPublic{
					{ID: "prov-api", Name: "OpenAI", Protocol: "openai", Models: []string{"gpt-5"}, Enabled: true},
					{ID: "prov-agent", Name: "Local Codex", Protocol: "agent", AgentID: "codex-1", Models: []string{"codex-auto"}, Enabled: true},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/services/providers/default":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotDefaultID, _ = body["provider_id"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.AIProvidersConfig{
				DefaultProviderID: gotDefaultID,
				DefaultModel:      "codex-auto",
				Providers: []api.AIProviderPublic{
					{ID: "prov-api", Name: "OpenAI", Protocol: "openai", Models: []string{"gpt-5"}, Enabled: true},
					{ID: "prov-agent", Name: "Local Codex", Protocol: "agent", AgentID: "codex-1", Models: []string{"codex-auto"}, Enabled: true},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/jev/config":
			_ = json.NewEncoder(w).Encode(api.JevConfigView{
				Mode:         "gateway",
				Model:        "typesafe/jev-preview",
				Configured:   true,
				GatewayType:  "magpie",
				GatewayURL:   "http://127.0.0.1:8045/v1",
				DefaultURL:   defaultSystemOneURL,
				DefaultModel: defaultSystemOneModel,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/jev/models":
			_ = json.NewEncoder(w).Encode(api.JevModelsResponse{
				Items: []api.JevModelItem{{ID: "typesafe/jev-preview", Label: "JEV Preview"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/jev/config":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotJevSaved = body
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.JevConfigView{Mode: "gateway", Model: "typesafe/jev-preview", Configured: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/jev/test":
			mu.Lock()
			gotJevTested = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "details": map[string]any{"component": "StatusCard", "confidence": 0.94}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/model-sync/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.CapabilityTarget{{ID: "local", Name: "本机", Agents: []string{"codex", "grok"}}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/model-sync/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.ModelSyncJob{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/model-sync/preview":
			mu.Lock()
			gotSyncPreview = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.ModelSyncPreview{CatalogFingerprint: "fp-1", ModelCount: 7})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/model-sync/jobs":
			mu.Lock()
			gotSyncStarted = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.ModelSyncJob{ID: "model-sync-1", Status: "success"})
		case r.URL.Path == "/api/v1/analytics/config":
			_ = json.NewEncoder(w).Encode(api.AnalyticsGatewayConfig{GatewayType: "magpie", InferenceURL: "http://127.0.0.1:8045/v1"})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.loadModelsAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return pg.models.jevCfg.Configured && len(pg.models.jevModels) == 1 && len(pg.models.syncTargets) == 1
	})

	// Switch defaultMode -> persists to matching Agent provider!
	pg.switchDefaultMode("agent")
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return gotDefaultID == "prov-agent" && pg.models.defaultMode == "agent"
	})

	// JEV test, then save
	pg.testJevConnectionAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return gotJevTested && strings.Contains(pg.models.jevTestMsg, "StatusCard")
	})
	pg.saveJevConfigAsync(false)
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return gotJevSaved != nil && gotJevSaved["mode"] == "gateway"
	})

	// Model sync preview & start all
	pg.models.syncSelected["local"] = map[string]bool{"codex": true}
	pg.previewModelSyncAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return gotSyncPreview && pg.models.syncPreview != nil && pg.models.syncPreview.ModelCount == 7
	})
	pg.startModelSyncAsync(true)
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		mu.Lock()
		defer mu.Unlock()
		return gotSyncStarted && len(pg.models.syncJobs) > 0
	})

	// Render Advanced Models tab (JEV + Model Sync + Browser Engine) and assert zero reactive warnings.
	pg.SetSettingsMode(SettingsModeAdvanced)
	pg.SetTab(state.SettingsTabModels)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 1400)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if !tt.HasText("决策模型服务 (SystemOne / JEV)") || !tt.HasText("一键全同步") {
		t.Fatalf("expected Advanced Models tab to render JEV and Model Sync controls")
	}
}

func TestP19ConnectionsWSLPrefixPreservedAndSSHEditorTest(t *testing.T) {
	ui.TakeTurn(t)
	cases := map[string]string{
		"":           "local",
		"local":      "local",
		"wsl:Ubuntu": "wsl:Ubuntu",
		"ssh:gpu-1":  "ssh:gpu-1",
		"gpu-1":      "ssh:gpu-1",
	}
	for in, want := range cases {
		if got := canonicalToolchainEnvID(in); got != want {
			t.Fatalf("canonicalToolchainEnvID(%q) = %q, want %q", in, got, want)
		}
	}

	var gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "detail": "OpenSSH 配置已校验"})
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.connections.editID = "ssh-existing"
	pg.connections.editHost = "10.0.0.88"
	pg.connections.editPort = "2222"
	pg.connections.editUser = "dev"
	pg.testSSHConnAsync(pg.connections.editID, "__editor__", pg.sshEditorPayload())
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return strings.Contains(pg.connections.testResults["__editor__"], "OpenSSH 配置已校验")
	})
	if gotPath != "/api/v1/connections/ssh/ssh-existing/test" || gotBody["host"] != "10.0.0.88" {
		t.Fatalf("editor test did not send form payload: path=%q body=%v", gotPath, gotBody)
	}
}

func TestP110DiagnosticsWindowHoursNoFakeFPSAndSlowEndpoints(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu       sync.Mutex
		gotHours []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/telemetry/client-perf/dashboard":
			h := r.URL.Query().Get("hours")
			mu.Lock()
			gotHours = append(gotHours, h)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"window_hours": 24,
				"sample_count": 42,
				"client_count": 2,
				"health": map[string]any{
					"grade": "warning",
					"reasons": []map[string]any{
						{"code": "slow_api", "severity": "warning", "message": "部分接口 P95 偏高", "value": "850ms", "threshold": "500ms"},
					},
				},
				"loaf": map[string]any{"per_hour": 12.5, "blocking_sec_per_hour": 3.2, "max_ms": 180.0},
				"inp":  map[string]any{"p95_ms": 95.0, "poor_count": 1},
				"api": map[string]any{
					"total_requests": 120,
					"total_errors":   2,
					"total_5xx":      1,
					"top_by_p95": []map[string]any{
						{"route": "GET /api/v1/sessions", "count": 40, "p50_ms": 45, "p95_ms": 850, "max_ms": 1200, "error_count": 1, "count_5xx": 1},
					},
				},
			})
		case "/api/v1/telemetry/client-perf":
			_ = json.NewEncoder(w).Encode(api.ClientPerfSummary{ClientCount: 2, UpdatedAt: "2027-01-02T12:00:00Z"})
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()

	pg := NewPage(state.NewStore(), api.NewClientWithHTTP(srv.URL, "tok", srv.Client()), perf.NewCollector(16), Callbacks{})
	pg.diagnostics.window = "24h"
	pg.loadDiagnosticsAsync()
	waitCondition(t, 2*time.Second, func() bool {
		pg.drainAsync()
		return len(diagEndpointRows(pg.diagnostics.dashboard, "p95")) == 1
	})
	mu.Lock()
	if len(gotHours) == 0 || gotHours[len(gotHours)-1] != "24" {
		mu.Unlock()
		t.Fatalf("expected ?hours=24, got %v", gotHours)
	}
	mu.Unlock()

	md := pg.BuildDiagnosticsMarkdown(pg.collector.Snapshot())
	if strings.Contains(md, "平均帧率") || strings.Contains(md, "fps_avg") {
		t.Fatalf("markdown report still references non-existent fps_avg: %s", md)
	}
	if !strings.Contains(md, "GET /api/v1/sessions") || !strings.Contains(md, "部分接口 P95 偏高") {
		t.Fatalf("markdown report missing slow API or health reasons: %s", md)
	}

	pg.SetTab(state.SettingsTabDiagnostics)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if !tt.HasText("GET /api/v1/sessions") || !tt.HasText("慢接口与高频接口排行") {
		t.Fatalf("expected Diagnostics tab to render slow API leaderboard")
	}
}

func TestP15TabPluginGatingAndP115NoSandboxWording(t *testing.T) {
	ui.TakeTurn(t)
	st := state.NewStore()
	pg := NewPage(st, nil, perf.NewCollector(16), Callbacks{})

	if !pg.isTabPluginEnabled(state.SettingsTabIntegrations) || !pg.isTabPluginEnabled(state.SettingsTabRTK) {
		t.Fatalf("expected integrations and rtk tabs enabled by default")
	}
	st.SetPluginEnabled("sidebar-integrations", false)
	st.SetPluginEnabled("command-compression", false)
	if pg.isTabPluginEnabled(state.SettingsTabIntegrations) || pg.isTabPluginEnabled(state.SettingsTabRTK) {
		t.Fatalf("expected disabled plugins to hide corresponding settings tabs")
	}

	pg.SetTab(state.SettingsTabRedaction)
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 900)
	t.Cleanup(tt.Close)
	tt.Frame()
	assertNoReactiveWarnings(t, tt)
	if tt.HasText("文档沙箱") {
		t.Fatalf("Redaction tab still contains retired 文档沙箱 wording")
	}
}
