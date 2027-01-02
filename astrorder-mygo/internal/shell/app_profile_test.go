package shell

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/settings"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
)

func TestWorkbenchAppProfileUnifiedPersistenceAndSync(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		backendMode = "office"
		putHistory  []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bootstrap":
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Agents: []api.Agent{{ID: "ag-local", Kind: "antigravity", Name: "Antigravity", Status: "ready"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			mu.Lock()
			m := backendMode
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{
					"workspace-monitor":           true,
					"workspace-analytics-gateway": true,
					"workspace-agent-accounts":    true,
				},
				Configs: map[string]map[string]any{
					"app-profile": {"mode": m},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			if cfg, ok := patch.Configs["app-profile"]; ok {
				if mode, okM := cfg["mode"].(string); okM {
					backendMode = mode
					putHistory = append(putHistory, mode)
				}
			}
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Configs: patch.Configs})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/preferences":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.PluginSummary{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.IntegrationItem{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/bots":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.BotSummary{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/groups":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.BotGroup{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/todos":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}, "pending_count": 0})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/meetings/action-items":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.MeetingActionItem{}, "count": 0})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/profile":
			_ = json.NewEncoder(w).Encode(api.OfficePersonaProfile{DisplayName: "Tester"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/routing":
			_ = json.NewEncoder(w).Encode(api.OfficeCommandCenterSettings{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/governance":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspace-watches":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.WorkspaceWatchRule{}})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	st := state.NewStore()
	wb := NewWorkbench(st, client, perf.NewCollector(32))
	defer wb.Stop()

	// 1. Initial hydration loads "office" from backend across Workbench, Sidebar, NavRail, Settings, and QuickHUD.
	wb.hydrateInitial(context.Background())

	if wb.AppProfile() != "office" || wb.sidebar.AppProfile() != "office" || wb.navRail.AppProfile() != "office" || wb.settingsPage.AppProfile() != "office" {
		t.Fatalf("expected all components hydrated to office, got wb=%s sidebar=%s navRail=%s settings=%s",
			wb.AppProfile(), wb.sidebar.AppProfile(), wb.navRail.AppProfile(), wb.settingsPage.AppProfile())
	}
	if wb.settingsPage.SettingsMode() != settings.SettingsModeBasic {
		t.Fatalf("expected office profile to lock SettingsModeBasic, got %s", wb.settingsPage.SettingsMode())
	}
	for _, it := range wb.hud.buildAllItems(time.Now(), nil, nil) {
		if it.ID == "rt-ops" || it.ID == "rt-ops-bastion" || it.ID == "rt-ops-accounts" {
			t.Fatalf("expected dev-only HUD route %q filtered out in office mode", it.ID)
		}
	}

	tt := ui.NewTester(wb.View, 1280, 860)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 2. Clicking Sidebar footer "办公" switches to "developer" across Sidebar, NavRail, Settings, and persists to backend.
	if err := tt.Click("办公"); err != nil {
		t.Fatalf("click sidebar mode pill 办公: %v", err)
	}
	tt.Frame()

	if wb.AppProfile() != "developer" || wb.sidebar.AppProfile() != "developer" || wb.navRail.AppProfile() != "developer" || wb.settingsPage.AppProfile() != "developer" {
		t.Fatalf("expected sidebar pill toggle to sync developer everywhere, got wb=%s sidebar=%s navRail=%s settings=%s",
			wb.AppProfile(), wb.sidebar.AppProfile(), wb.navRail.AppProfile(), wb.settingsPage.AppProfile())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(putHistory)
		last := ""
		if n > 0 {
			last = putHistory[n-1]
		}
		mu.Unlock()
		if n >= 1 && last == "developer" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(putHistory) == 0 || putHistory[len(putHistory)-1] != "developer" {
		mu.Unlock()
		t.Fatalf("expected developer persisted to backend, got putHistory=%v", putHistory)
	}
	mu.Unlock()

	// 3. Switching via Settings -> 常规与外观 -> "办公模式" syncs back to Sidebar, NavRail, and persists to backend.
	wb.OpenSettings(state.SettingsTabGeneral)
	tt.Frame()
	if err := tt.Click("办公模式"); err != nil {
		t.Fatalf("click settings 办公模式: %v", err)
	}
	tt.Frame()

	if wb.AppProfile() != "office" || wb.sidebar.AppProfile() != "office" || wb.navRail.AppProfile() != "office" || wb.settingsPage.AppProfile() != "office" {
		t.Fatalf("expected settings switch to sync office everywhere, got wb=%s sidebar=%s navRail=%s settings=%s",
			wb.AppProfile(), wb.sidebar.AppProfile(), wb.navRail.AppProfile(), wb.settingsPage.AppProfile())
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(putHistory)
		last := ""
		if n > 0 {
			last = putHistory[n-1]
		}
		mu.Unlock()
		if n >= 2 && last == "office" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(putHistory) < 2 || putHistory[len(putHistory)-1] != "office" {
		mu.Unlock()
		t.Fatalf("expected office persisted to backend, got putHistory=%v", putHistory)
	}
	mu.Unlock()

	// 4. Fresh Workbench instance re-hydrates "office" from persisted backend preference.
	wb2 := NewWorkbench(state.NewStore(), client, perf.NewCollector(32))
	defer wb2.Stop()
	wb2.hydrateInitial(context.Background())
	if wb2.AppProfile() != "office" || wb2.sidebar.AppProfile() != "office" || wb2.settingsPage.AppProfile() != "office" {
		t.Fatalf("expected reloaded Workbench to preserve office mode, got wb=%s sidebar=%s settings=%s",
			wb2.AppProfile(), wb2.sidebar.AppProfile(), wb2.settingsPage.AppProfile())
	}
	assertCleanShellReactivity(t, tt)
}
