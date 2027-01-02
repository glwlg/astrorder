package settings

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestSecretsRotatePreservesAllFieldsAndSensitiveFlags(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		gotPatchReq api.UpdateSecretRequest
		patchCount  int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretsListResponse{
				Items: []api.SecretView{
					{
						ID:           "sec-wx",
						Slug:         "wechat-mp",
						Name:         "微信公众号",
						ProviderID:   "wechat-mp",
						Description:  "公众号发布凭据",
						Enabled:      true,
						AllowedHosts: []string{"api.weixin.qq.com"},
						Fields: []api.SecretFieldMeta{
							{
								Key:         "app_id",
								Label:       "AppID",
								Sensitive:   false,
								EnvName:     "WECHAT_APP_ID",
								PublicValue: "wx1234567890",
								HasValue:    true,
							},
							{
								Key:           "app_secret",
								Label:         "AppSecret",
								Sensitive:     true,
								EnvName:       "WECHAT_APP_SECRET",
								MaskedPreview: "wx_••••99",
								HasValue:      true,
							},
							{
								Key:           "refresh_token",
								Label:         "RefreshToken",
								Sensitive:     true,
								EnvName:       "WECHAT_REFRESH_TOKEN",
								MaskedPreview: "rt_••••88",
								HasValue:      true,
							},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.SecretAuditRecord{}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/secrets/sec-wx":
			var req api.UpdateSecretRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			gotPatchReq = req
			patchCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.SecretView{ID: "sec-wx", Name: "微信公众号", Enabled: true})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	pg := NewPage(store, client, perf.NewCollector(16), Callbacks{})
	pg.SetTab(state.SettingsTabSecrets)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 1200)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("微信公众号") && tt.HasText("wx1234567890") && tt.HasText("wx_••••99")
	}, "multi-field secret hydration")

	if err := tt.Click("轮换密钥 微信公众号"); err != nil {
		t.Fatalf("click 轮换密钥 微信公众号: %v", err)
	}
	tt.Frame()

	if len(pg.secrets.formFields) != 3 {
		t.Fatalf("expected all 3 fields hydrated into rotate form, got %d: %+v", len(pg.secrets.formFields), pg.secrets.formFields)
	}
	if pg.secrets.formFields[0].Sensitive || pg.secrets.formFields[0].Value != "wx1234567890" {
		t.Fatalf("public field app_id must stay non-sensitive with original PublicValue, got %+v", pg.secrets.formFields[0])
	}
	if !pg.secrets.formFields[1].Sensitive || pg.secrets.formFields[1].Value != "" {
		t.Fatalf("sensitive field app_secret must start empty (zero-exposure), got %+v", pg.secrets.formFields[1])
	}
	if !pg.secrets.formFields[2].Sensitive || pg.secrets.formFields[2].Value != "" {
		t.Fatalf("sensitive field refresh_token must start empty (zero-exposure), got %+v", pg.secrets.formFields[2])
	}

	// Rotate ONLY field 1 (app_secret); leave field 0 (public app_id) and field 2 (refresh_token) untouched.
	pg.secrets.formFields[1].Value = "new-rotated-app-secret-2027"
	if err := tt.Click("确认轮换保存"); err != nil {
		t.Fatalf("click 确认轮换保存: %v", err)
	}

	// Zero-exposure check: sensitive plaintext must be wiped immediately on submit.
	if pg.secrets.formFields[1].Value != "" {
		t.Fatalf("sensitive field plaintext must be cleared immediately on submit, got %q", pg.secrets.formFields[1].Value)
	}

	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return patchCount > 0
	}, "PATCH /api/v1/secrets/sec-wx")

	mu.Lock()
	req := gotPatchReq
	mu.Unlock()
	if req.Fields == nil || len(*req.Fields) != 3 {
		t.Fatalf("expected complete 3-field payload on rotate, got %+v", req.Fields)
	}
	fields := *req.Fields
	if fields[0].Key != "app_id" || fields[0].Sensitive || fields[0].Value == nil || *fields[0].Value != "wx1234567890" {
		t.Fatalf("expected field[0] app_id preserved as non-sensitive public field, got %+v", fields[0])
	}
	if fields[1].Key != "app_secret" || !fields[1].Sensitive || fields[1].EnvName != "WECHAT_APP_SECRET" || fields[1].Value == nil || *fields[1].Value != "new-rotated-app-secret-2027" {
		t.Fatalf("expected field[1] app_secret rotated with new value, got %+v", fields[1])
	}
	if fields[2].Key != "refresh_token" || !fields[2].Sensitive || fields[2].EnvName != "WECHAT_REFRESH_TOKEN" || fields[2].Value != nil || fields[2].Clear {
		t.Fatalf("expected field[2] refresh_token preserved with nil Value (keep existing), got %+v", fields[2])
	}
	assertCleanUI(t, tt)
}

func TestMCPGatewayEditPreservesAccountQueryParams(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu          sync.Mutex
		gotPatchReq api.MCPGatewayUpdateRequest
		patchCount  int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"targets": []api.CapabilityTarget{{ID: "local", Name: "本机", Kind: "local"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/summary":
			_ = json.NewEncoder(w).Encode(api.CapabilitySummary{TargetID: "local", TargetName: "本机"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/dispatch/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": []api.CapabilityDispatchJob{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/mcp-gateway/state":
			_ = json.NewEncoder(w).Encode(api.MCPGatewayState{
				Services: []api.MCPGatewayService{
					{
						ID:           "gw-qp",
						Slug:         "search-mcp",
						DisplayName:  "Search MCP",
						Description:  "Old desc",
						UpstreamURL:  "https://mcp.example.com/sse",
						Enabled:      true,
						RequireAuth:  true,
						AutoFailover: true,
						Accounts: []api.MCPGatewayAccount{
							{
								ID:                "acc-1",
								Name:              "主账号",
								Enabled:           true,
								HeaderKeys:        []string{"Authorization"},
								MaskedHeaders:     map[string]string{"Authorization": "Be••••99"},
								QueryParamKeys:    []string{"api_key", "tenant_id"},
								MaskedQueryParams: map[string]string{"api_key": "sk••••11", "tenant_id": "tn••••22"},
							},
							{
								ID:                "acc-2",
								Name:              "备用账号",
								Enabled:           true,
								QueryParamKeys:    []string{"token"},
								MaskedQueryParams: map[string]string{"token": "tk••••33"},
							},
						},
					},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/mcp-gateway/services/gw-qp":
			var req api.MCPGatewayUpdateRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			gotPatchReq = req
			patchCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.MCPGatewayService{ID: "gw-qp", Slug: "search-mcp", DisplayName: "Search MCP", Enabled: true})
		default:
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
	defer srv.Close()

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	pg := NewPage(store, client, perf.NewCollector(16), Callbacks{})
	pg.SetTab(state.SettingsTabSkills)
	pg.skills.activeSubTab = capSubTabMCPGateway

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1440, 1000)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return pg.skills.gatewayLoaded && len(pg.skills.gateway.Services) == 1
	}, "MCP gateway state hydration")

	pg.openGatewayEditModal(pg.skills.gateway.Services[0], false)
	pg.skills.gwFormDescription = "Updated description only"
	pg.bumpUI()
	tt.Frame()

	if len(pg.skills.gwFormAccounts) != 2 {
		t.Fatalf("expected 2 accounts hydrated, got %d", len(pg.skills.gwFormAccounts))
	}
	if len(pg.skills.gwFormAccounts[0].QueryParams) != 2 || len(pg.skills.gwFormAccounts[1].QueryParams) != 1 {
		t.Fatalf("expected QueryParams hydrated from QueryParamKeys, got acc0=%+v acc1=%+v",
			pg.skills.gwFormAccounts[0].QueryParams, pg.skills.gwFormAccounts[1].QueryParams)
	}

	// Add a new query parameter to account 2 to verify editing works alongside preserved redacted keys.
	pg.skills.gwFormAccounts[1].QueryParams = append(pg.skills.gwFormAccounts[1].QueryParams, gwHeaderKV{
		Key:   "region",
		Value: "cn-east",
	})

	if err := tt.Click("保存修改"); err != nil {
		t.Fatalf("click 保存修改: %v", err)
	}

	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return patchCount > 0
	}, "PATCH /api/v1/mcp-gateway/services/gw-qp")

	mu.Lock()
	req := gotPatchReq
	mu.Unlock()
	if len(req.Accounts) != 2 {
		t.Fatalf("expected 2 accounts in PATCH payload, got %d", len(req.Accounts))
	}
	acc0 := req.Accounts[0]
	if acc0.Headers["Authorization"] != gatewayRedactedSentinel {
		t.Fatalf("expected acc0 Authorization header preserved with sentinel, got %+v", acc0.Headers)
	}
	if acc0.QueryParams["api_key"] != gatewayRedactedSentinel || acc0.QueryParams["tenant_id"] != gatewayRedactedSentinel {
		t.Fatalf("expected acc0 QueryParams preserved with sentinel, got %+v", acc0.QueryParams)
	}
	acc1 := req.Accounts[1]
	if acc1.QueryParams["token"] != gatewayRedactedSentinel || acc1.QueryParams["region"] != "cn-east" {
		t.Fatalf("expected acc1 QueryParams to preserve token and include region=cn-east, got %+v", acc1.QueryParams)
	}
	assertCleanUI(t, tt)
}

func TestGeneralTabAppProfileHydratesAndPersists(t *testing.T) {
	ui.TakeTurn(t)
	var (
		mu             sync.Mutex
		savedMode      string
		putPluginCount int
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Configs: map[string]map[string]any{
					"app-profile": {"mode": "office"},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			mu.Lock()
			if cfg, ok := patch.Configs["app-profile"]; ok {
				if mode, okM := cfg["mode"].(string); okM {
					savedMode = mode
				}
			}
			putPluginCount++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Configs: patch.Configs})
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

	store := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	pg := NewPage(store, client, perf.NewCollector(16), Callbacks{})
	pg.SetTab(state.SettingsTabGeneral)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 1200)
	t.Cleanup(tt.Close)

	// 1. Hydrates "office" from backend plugin settings and locks SettingsMode to Basic.
	waitUntil(t, tt, 2*time.Second, func() bool {
		return pg.AppProfile() == "office" && pg.SettingsMode() == SettingsModeBasic
	}, "general tab app-profile hydration from GET /api/v1/plugins/settings")

	// 2. Switching to 研发模式 persists "developer" via PUT /api/v1/plugins/settings.
	if err := tt.Click("研发模式"); err != nil {
		t.Fatalf("click 研发模式: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return putPluginCount > 0 && savedMode == "developer"
	}, "PUT /api/v1/plugins/settings app-profile=developer")

	// 3. When host callback is wired, Settings delegates changes to authoritative host callback.
	var cbModes []string
	pg.SetAppProfileChangeCallback(func(mode string) {
		cbModes = append(cbModes, mode)
	})
	if err := tt.Click("办公模式"); err != nil {
		t.Fatalf("click 办公模式: %v", err)
	}
	tt.Frame()
	if len(cbModes) != 1 || cbModes[0] != "office" || pg.SettingsMode() != SettingsModeBasic {
		t.Fatalf("expected host callback invoked with office and basic mode enforced, got cbModes=%v settingsMode=%s", cbModes, pg.SettingsMode())
	}
	assertCleanUI(t, tt)
}
