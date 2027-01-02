package settings

import (
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

type mockSettingsServer struct {
	srv *httptest.Server

	mu                     sync.Mutex
	calls                  map[string]int
	kernelOpCalls          int
	lastProfile            api.OfficePersonaProfile
	lastRouting            api.OfficeCommandCenterSettings
	lastGovernance         map[string]any
	lastRedaction          api.BrowserRedactionConfig
	lastShortcuts          map[string]any
	lastPluginCfgPatch     map[string]map[string]any
	lastPluginEnabledPatch map[string]bool
	lastExtConfigID        string
	lastExtConfigValues    map[string]any
	lastExtConfigSecrets   map[string]string
	lastNetPublic          string
	extGrantedPerms        []string
	rtkCodexEnabled        bool
	capDispatchJobs        []api.CapabilityDispatchJob
	capMCPEnabled          map[string]bool
	capPluginEnabled       map[string]bool
	gwActiveAccountID      string
}

func newMockSettingsServer(t *testing.T) *mockSettingsServer {
	t.Helper()
	m := &mockSettingsServer{
		calls:             make(map[string]int),
		rtkCodexEnabled:   true,
		capMCPEnabled:     map[string]bool{"antigravity::stitch": true, "codex::magpie-image": true, "hermes::filesystem": false},
		capPluginEnabled:  map[string]bool{"code-review-kit": true, "codex-lint": false},
		gwActiveAccountID: "acc-1",
		capDispatchJobs: []api.CapabilityDispatchJob{
			{
				ID:               "job-seed-1",
				Status:           "completed",
				CapabilityType:   "skill",
				SourceTargetID:   "local",
				SourceTargetName: "本机 Workstation",
				Items:            []api.CapabilityDispatchJobItem{{ItemID: "astrorder-browser", SourceAgent: "astrorder", Label: "浏览器控制"}},
				TargetMatrix:     []api.CapabilityDispatchTarget{{TargetID: "local", Agent: "antigravity"}},
				TotalSteps:       1,
				CompletedSteps:   1,
				SuccessCount:     1,
				Reports: []api.CapabilityDispatchJobReport{
					{ItemID: "astrorder-browser", ItemLabel: "浏览器控制", TargetID: "local", TargetName: "本机 Workstation", Agent: "antigravity", OK: true, Message: "写入并回读校验通过"},
				},
			},
		},
	}

	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		m.mu.Lock()
		m.calls[key]++
		m.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		// --- General ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/profile":
			_ = json.NewEncoder(w).Encode(api.OfficePersonaProfile{
				DisplayName:     "陆维",
				Role:            "首席架构师",
				Department:      "基础架构部",
				DefaultAudience: "技术委员会",
				WritingStyle:    "concise_exec",
				ToneRules:       "结论先行",
				Glossary:        "Astrorder, MyGo",
				AutoInjectChat:  true,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/office/profile":
			var prof api.OfficePersonaProfile
			_ = json.NewDecoder(r.Body).Decode(&prof)
			m.mu.Lock()
			m.lastProfile = prof
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(prof)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/routing":
			_ = json.NewEncoder(w).Encode(api.OfficeCommandCenterSettings{
				Enabled:    true,
				SessionKey: "agy-1::office-hub",
				Silent:     false,
				OAOnly:     true,
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/office/routing":
			var cfg api.OfficeCommandCenterSettings
			_ = json.NewDecoder(r.Body).Decode(&cfg)
			m.mu.Lock()
			m.lastRouting = cfg
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(cfg)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/office/governance":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"enabled":                 true,
				"require_desensitization": true,
				"sensitivity_rules":       []string{"finance/", "hr/"},
				"self_hosted_models":      []string{"qwen-intranet"},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/office/governance":
			var gov map[string]any
			_ = json.NewDecoder(r.Body).Decode(&gov)
			m.mu.Lock()
			m.lastGovernance = gov
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(gov)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspace-watches":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.WorkspaceWatchRule{
					{ID: "watch-1", Name: "财务报表收件目录", Workspace: "/srv/docs/finance", Patterns: []string{"*.pdf", "*.xlsx"}, Enabled: true},
				},
			})
		case r.URL.Path == "/api/v1/connections/idle-reconnect":
			_ = json.NewEncoder(w).Encode(idleReconnectStatus{
				Enabled:     true,
				WindowStart: "03:00",
				WindowEnd:   "06:00",
				IdleMinutes: 10,
				NextRunAt:   "明日 03:00",
				LastSummary: "上次巡检已平滑重连 2 个空闲 Agent",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/connections/idle-reconnect/run":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.URL.Path == "/api/v1/analytics/config":
			_ = json.NewEncoder(w).Encode(api.AnalyticsGatewayConfig{
				GatewayType:   "opencodex",
				ManagementURL: "http://127.0.0.1:8317",
				InferenceURL:  "http://127.0.0.1:8317/v1",
				MaskedKey:     "ocx-••••2201",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/model-sync/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"targets": []api.CapabilityTarget{{ID: "local", Name: "本机 Workstation"}},
			})
		case r.URL.Path == "/api/v1/services/browser-engine":
			_ = json.NewEncoder(w).Encode(map[string]any{"engine": "browser_use"})

		// --- Models & Services ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/providers":
			_ = json.NewEncoder(w).Encode(api.AIProvidersConfig{
				Providers: []api.AIProviderPublic{
					{
						ID:            "prov-openai",
						Name:          "OpenAI Primary",
						Protocol:      "openai",
						BaseURL:       "https://api.openai.com/v1",
						APIKeySet:     true,
						MaskedKey:     "sk-••••42a9",
						Models:        []string{"gpt-5", "text-embedding-3-small"},
						Enabled:       true,
						SensitiveSafe: false,
					},
					{
						ID:            "prov-local",
						Name:          "Intranet Qwen",
						Protocol:      "openai",
						BaseURL:       "http://10.0.0.10:8000/v1",
						APIKeySet:     true,
						MaskedKey:     "loc-••••8811",
						Models:        []string{"qwen3-coder"},
						Enabled:       true,
						SensitiveSafe: true,
					},
				},
				DefaultProviderID:       "prov-openai",
				DefaultModel:            "gpt-5",
				DefaultReasoning:        "high",
				EffectiveConfigured:     true,
				EffectiveProviderName:   "OpenAI Primary",
				EffectiveModel:          "gpt-5",
				EmbeddingProviderID:     "prov-openai",
				EmbeddingModel:          "text-embedding-3-small",
				EffectiveEmbeddingModel: "text-embedding-3-small",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/providers":
			var patch api.AIProviderPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			pub := api.AIProviderPublic{
				ID:       "prov-new",
				Name:     patch.Name,
				Protocol: patch.Protocol,
				BaseURL:  patch.BaseURL,
				Models:   patch.Models,
				Enabled:  true,
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"config": api.AIProvidersConfig{
					Providers:         []api.AIProviderPublic{pub},
					DefaultProviderID: "prov-openai",
					DefaultModel:      "gpt-5",
				},
				"provider": pub,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/providers/test":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "latency_ms": 42})
		case r.Method == http.MethodPut && (r.URL.Path == "/api/v1/services/providers/default" || r.URL.Path == "/api/v1/services/providers/embedding"):
			_ = json.NewEncoder(w).Encode(api.AIProvidersConfig{DefaultProviderID: "prov-openai", DefaultModel: "gpt-5"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/services/providers/"):
			_ = json.NewEncoder(w).Encode(api.AIProvidersConfig{})
		case r.URL.Path == "/api/v1/services/llm/config":
			_ = json.NewEncoder(w).Encode(api.HelperLLMConfig{
				Configured: true,
				MaskedKey:  "sk-hlp••••11",
				BaseURL:    "https://api.openai.com/v1",
				Model:      "gpt-4o-mini",
				Reasoning:  "low",
			})
		case r.URL.Path == "/api/v1/services/llm/test":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/services/kernels/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"app":    map[string]any{"running": true, "version": "0.2.0", "pid": 4120, "port": 30001},
				"daemon": map[string]any{"running": true, "version": "0.2.0", "pid": 3890},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/services/kernels/operations":
			m.mu.Lock()
			m.kernelOpCalls++
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "op-1", "status": "queued"})

		// --- Secrets Vault ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretsListResponse{
				Items: []api.SecretView{
					{
						ID:           "sec-1",
						Slug:         "github-prod",
						Name:         "GitHub Token",
						ProviderID:   "github",
						Description:  "Release automation token",
						Enabled:      true,
						AllowedHosts: []string{"api.github.com"},
						Fields: []api.SecretFieldMeta{
							{Key: "token", Sensitive: true, EnvName: "GITHUB_TOKEN", MaskedPreview: "ghp_••••9f2a", HasValue: true},
						},
						BoundBots: []api.SecretBoundBot{
							{BotID: "bot-1", BotName: "ReleaseBot", Alias: "gh"},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/secrets":
			_ = json.NewEncoder(w).Encode(api.SecretView{ID: "sec-2", Slug: "new-sec", Name: "Created Secret", Enabled: true})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/secrets/"):
			_ = json.NewEncoder(w).Encode(api.SecretView{ID: "sec-1", Slug: "github-prod", Name: "GitHub Token", Enabled: true})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/secrets/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/test") && strings.HasPrefix(r.URL.Path, "/api/v1/secrets/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/secrets/audit":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.SecretAuditRecord{
					{ID: "au-1", Timestamp: "2026-12-28T07:00:00Z", SecretName: "GitHub Token", BotName: "ReleaseBot", Action: "proxy_http", Target: "api.github.com", Allowed: true},
				},
			})

		// --- Redaction ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/browser/redaction/config":
			_ = json.NewEncoder(w).Encode(api.BrowserRedactionConfig{
				ConfigVersion: 2,
				Enabled:       true,
				Scope:         "model_only",
				RenderMode:    "inline",
				BuiltinRules: api.RedactionBuiltinRules{
					PasswordInputs:   true,
					SecretsAndTokens: true,
					VaultSecrets:     true,
					Phone:            true,
					Email:            true,
				},
				CustomTerms: []api.RedactionCustomTerm{
					{ID: "t-1", Pattern: "Project-Orion", Category: "project", Label: "PROJ", Enabled: true},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/browser/redaction/config":
			var rc api.BrowserRedactionConfig
			_ = json.NewDecoder(r.Body).Decode(&rc)
			m.mu.Lock()
			m.lastRedaction = rc
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(rc)
		case r.URL.Path == "/api/v1/browser/redaction/stats":
			_ = json.NewEncoder(w).Encode(map[string]any{"redacted_count": 37})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/browser/redaction/test":
			_ = json.NewEncoder(w).Encode(api.BrowserRedactionTestResult{
				Redacted:   "联系人 [EMAIL]，手机号 [PHONE]，内网 10.20.30.40，令牌 [SECRET]。",
				Changed:    true,
				HitCount:   3,
				ByCategory: map[string]int{"email": 1, "phone": 1, "secret": 1},
			})
		case r.URL.Path == "/api/v1/browser/redaction/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{}})

		// --- Integrations ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.IntegrationItem{
					{ID: "int-1", Name: "Linear", URL: "https://linear.app", OpenMode: "embed", Visible: true},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/integrations":
			_ = json.NewEncoder(w).Encode(map[string]any{"item": api.IntegrationItem{ID: "int-2", Name: "Grafana", URL: "https://grafana.local", Visible: true}})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/integrations/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"item": api.IntegrationItem{ID: "int-1", Name: "Linear", URL: "https://linear.app", Visible: false}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/integrations/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/integrations/fetch-meta":
			_ = json.NewEncoder(w).Encode(map[string]any{"title": "Linear Workspace"})

		// --- Plugins & Shortcuts ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/plugins/settings":
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{
				Enabled: map[string]bool{
					"workspace-noosphere": false,
					"drawio-viewer":       true,
					"excalidraw-viewer":   false,
					"three-viewer":        false,
					"command-compression": true,
				},
				Configs: map[string]map[string]any{
					"client:shortcuts": {
						"search": "Ctrl+K",
					},
					"command-compression": {
						"profile":   "balanced",
						"max_lines": "120",
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugins/settings":
			var patch api.PluginSettingsPatch
			_ = json.NewDecoder(r.Body).Decode(&patch)
			m.mu.Lock()
			if sc, ok := patch.Configs["client:shortcuts"]; ok {
				m.lastShortcuts = sc
			}
			if len(patch.Configs) > 0 {
				if m.lastPluginCfgPatch == nil {
					m.lastPluginCfgPatch = map[string]map[string]any{}
				}
				for k, v := range patch.Configs {
					m.lastPluginCfgPatch[k] = v
				}
			}
			if len(patch.Enabled) > 0 {
				if m.lastPluginEnabledPatch == nil {
					m.lastPluginEnabledPatch = map[string]bool{}
				}
				for k, v := range patch.Enabled {
					m.lastPluginEnabledPatch[k] = v
				}
			}
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.PluginSettingsView{Enabled: patch.Enabled, Configs: patch.Configs})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/extensions":
			minIdle := 0.0
			maxIdle := 3600.0
			stepIdle := 30.0
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.PluginSummary{
					{
						ID:           "desktop-control",
						Name:         "电脑控制",
						Version:      "1.1.0",
						Category:     "workspace",
						Description:  "通过统一抽象层查看与操控宿主机桌面应用，支持后台静默点击、窗口截图与安全护栏。",
						Author:       "Astrorder",
						Icon:         "device-desktop",
						Source:       "builtin",
						Enabled:      true,
						RuntimeState: "ready",
						BackendType:  "builtin",
						Permissions:  []string{"desktop:control", "storage:kv"},
						Settings: &api.PluginSettingsSpec{
							Mode:         "schema",
							TestEndpoint: "/test-connection",
							Schema: []api.PluginSettingField{
								{
									Key:          "mode",
									Label:        "控制模式",
									Description:  "「完整交互」允许点击输入；「仅观察」仅允许截图与查看控件树",
									Type:         "select",
									DefaultValue: "interactive",
									Options: []api.PluginSettingOption{
										{Label: "完整交互", Value: "interactive"},
										{Label: "仅观察", Value: "read_only"},
									},
								},
								{
									Key:          "cua_endpoint",
									Label:        "驱动服务地址",
									Description:  "本地或局域网桌面驱动 RPC 监听地址",
									Type:         "string",
									Required:     true,
									Placeholder:  "http://127.0.0.1:8765",
									DefaultValue: "http://127.0.0.1:8765",
								},
								{
									Key:          "idle_timeout_sec",
									Label:        "空闲回收时长（秒）",
									Description:  "无调用超时后自动回收驱动子进程（0 表示不回收）",
									Type:         "number",
									DefaultValue: 300,
									Min:          &minIdle,
									Max:          &maxIdle,
									Step:         &stepIdle,
								},
								{
									Key:          "high_risk_guard",
									Label:        "高危操作确定性门禁",
									Description:  "拦截破坏性快捷键与密码框操作并等待人工确认",
									Type:         "boolean",
									DefaultValue: true,
								},
								{
									Key:         "driver_token",
									Label:       "驱动鉴权令牌",
									Description: "用于验证本地桌面驱动调用身份（加密存储）",
									Type:        "secret",
									Required:    true,
									Placeholder: "输入驱动令牌",
								},
							},
						},
					},
					{
						ID:           "acme-board",
						Name:         "Acme 看板",
						Version:      "1.4.2",
						Category:     "workspace",
						Description:  "第三方动态 ESM 敏捷看板插件",
						Author:       "Acme Labs",
						Source:       "external",
						Enabled:      true,
						RuntimeState: "ready",
						BackendType:  "http",
						Frontend:     &api.PluginFrontendSpec{Mode: "esm", Entry: "ui/entry.js"},
						Contributes: &api.PluginContributesSpec{
							Pages: []api.PluginPageContribution{
								{ID: "dashboard", Title: "Acme 看板", Path: "/ext-page/acme-board/dashboard"},
							},
						},
					},
					{
						ID:           "acme-secure",
						Name:         "Acme 安全审计",
						Version:      "0.9.0",
						Category:     "workspace",
						Description:  "需显式权限授权的第三方插件",
						Source:       "external",
						Enabled:      false,
						RuntimeState: "stopped",
						BackendType:  "process",
						Permissions:  []string{"network:outbound", "secrets:read"},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/acme-secure/enable":
			var body struct {
				Enabled          bool     `json:"enabled"`
				GrantPermissions []string `json:"grant_permissions"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Enabled && len(body.GrantPermissions) == 0 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"requires_permission_grant": true,
					"pending_permissions":       []string{"network:outbound", "secrets:read"},
					"detail":                    "启用前需授予网络与密钥读取权限",
				})
				return
			}
			m.mu.Lock()
			m.extGrantedPerms = append([]string(nil), body.GrantPermissions...)
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.SetExtensionEnabledResult{
				Item: &api.PluginSummary{ID: "acme-secure", Name: "Acme 安全审计", Enabled: body.Enabled, RuntimeState: "ready"},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/extensions/") && strings.HasSuffix(r.URL.Path, "/enable"):
			var body struct {
				Enabled bool `json:"enabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(api.SetExtensionEnabledResult{
				Item: &api.PluginSummary{Enabled: body.Enabled, RuntimeState: "ready"},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/extensions/") && strings.HasSuffix(r.URL.Path, "/config"):
			pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/extensions/"), "/config")
			if pid == "desktop-control" {
				_ = json.NewEncoder(w).Encode(api.ExtensionConfigResponse{
					PluginID: "desktop-control",
					Values: map[string]any{
						"mode":             "interactive",
						"cua_endpoint":     "http://127.0.0.1:8765",
						"idle_timeout_sec": 300,
						"high_risk_guard":  true,
					},
					MaskedSecrets: map[string]string{"driver_token": "sk-••••99"},
					SecretsSet:    map[string]bool{"driver_token": true},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(api.ExtensionConfigResponse{
				PluginID:      pid,
				Values:        map[string]any{"webhook_port": "8090"},
				MaskedSecrets: map[string]string{"bot_token": "tok_••••11"},
				SecretsSet:    map[string]bool{"bot_token": true},
			})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/extensions/") && strings.HasSuffix(r.URL.Path, "/config"):
			pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/extensions/"), "/config")
			var body struct {
				Values  map[string]any    `json:"values"`
				Secrets map[string]string `json:"secrets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.lastExtConfigID = pid
			m.lastExtConfigValues = body.Values
			m.lastExtConfigSecrets = body.Secrets
			m.mu.Unlock()
			masked := map[string]string{}
			setMap := map[string]bool{}
			for k := range body.Secrets {
				masked[k] = "sk-••••new"
				setMap[k] = true
			}
			_ = json.NewEncoder(w).Encode(api.ExtensionConfigResponse{
				PluginID:      pid,
				Values:        body.Values,
				MaskedSecrets: masked,
				SecretsSet:    setMap,
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/ext/") && strings.HasSuffix(r.URL.Path, "/test-connection"):
			_ = json.NewEncoder(w).Encode(api.ExtensionTestResult{
				OK:      boolPtr(true),
				Message: "桌面驱动连接校验通过 (Cua Driver v1.1)",
			})
		case r.URL.Path == "/api/v1/extensions/marketplace":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.MarketplacePluginEntry{
					{ID: "community-jira", Name: "Jira 同步器", Version: "1.2.0", Official: false, Description: "同步 Jira 工单"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/extensions/reload":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []api.PluginSummary{}})

		// --- Diagnostics ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/telemetry/client-perf":
			_ = json.NewEncoder(w).Encode(api.ClientPerfSummary{
				UpdatedAt:     "2026-12-28T07:05:00Z",
				ClientCount:   2,
				ServerRuntime: map[string]any{"go_version": "go1.27", "goroutines": 42},
				Recent:        []map[string]any{{"fps": 60}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/telemetry/client-perf/dashboard":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"window_hours": 6,
				"sample_count": 12,
				"client_count": 2,
				"health":       map[string]any{"grade": "healthy", "reasons": []any{}},
				"loaf":         map[string]any{"per_hour": 2.0, "blocking_sec_per_hour": 0.4, "max_ms": 62.0},
				"inp":          map[string]any{"p95_ms": 48.0, "poor_count": 0},
				"api": map[string]any{
					"total_requests": 80,
					"total_errors":   0,
					"total_5xx":      0,
					"top_by_p95": []map[string]any{
						{"route": "GET /api/v1/bootstrap", "count": 20, "p50_ms": 18, "p95_ms": 42, "max_ms": 65, "error_count": 0, "count_5xx": 0},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/telemetry/client-perf":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/telemetry/client-perf":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// --- About & Updates ---
		case r.URL.Path == "/api/v1/services/updates/status" || r.URL.Path == "/api/v1/services/updates/check" || r.URL.Path == "/api/v1/services/updates/config":
			_ = json.NewEncoder(w).Encode(api.AppUpdateStatus{
				CurrentVersion:  "0.2.0",
				Commit:          "abc1234",
				BuildDate:       "2026-12-28T06:00:00Z",
				Platform:        "windows",
				Arch:            "amd64",
				Packaged:        true,
				UpdateAvailable: true,
				LastCheckedAt:   "2026-12-28T07:00:00Z",
				Config:          api.AppUpdateConfig{Repo: "glwlg/astrorder", AutoCheck: true},
				Release: &api.AppReleaseInfo{
					Tag:     "v0.3.0",
					Version: "0.3.0",
					Name:    "Astrorder v0.3.0 MyGo",
					Notes:   "## 新增特性\n\n- 完整 13 标签页原生设置工作台\n- 插件中心与重型 Web 预览器桥接",
				},
			})

		// --- Connections ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/connections":
			_ = json.NewEncoder(w).Encode(api.ConnectionsSnapshot{
				SSH: []api.SSHConnectionRecord{
					{ID: "ssh-1", DisplayName: "GPU Node", Host: "10.0.0.2", Port: 22, User: "ubuntu", Workspace: "/srv/gpu", State: "connected", Connected: true},
				},
				WSL: []map[string]any{{"name": "Ubuntu-24.04"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/environments":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.EnvironmentInfo{
					{
						ID: "local", Kind: "local", Name: "本机 Workstation", State: "connected", OS: "linux",
						Agents: []map[string]any{
							{"kind": "antigravity", "status": "connected"},
							{"kind": "codex", "status": "connected"},
						},
					},
					{ID: "ssh-1", Kind: "ssh", Name: "GPU Node", State: "connected", OS: "linux"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/api/v1/connections/ssh") || strings.HasPrefix(r.URL.Path, "/api/v1/environments/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		// --- Capability Center (/api/v1/capabilities/* + /api/v1/mcp-gateway/*) ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/targets":
			_ = json.NewEncoder(w).Encode([]api.CapabilityTarget{
				{ID: "local", Name: "本机 Workstation", Kind: "local"},
				{ID: "wsl-ubuntu", Name: "WSL Ubuntu", Kind: "wsl"},
				{ID: "ssh-debian", Name: "Debian GPU", Kind: "ssh"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/summary":
			tid := r.URL.Query().Get("target_id")
			if tid == "" {
				tid = "local"
			}
			tName, tKind := "本机 Workstation", "local"
			switch tid {
			case "wsl-ubuntu":
				tName, tKind = "WSL Ubuntu", "wsl"
			case "ssh-debian":
				tName, tKind = "Debian GPU", "ssh"
			}
			m.mu.Lock()
			stitchOn := m.capMCPEnabled["antigravity::stitch"]
			magpieOn := m.capMCPEnabled["codex::magpie-image"]
			fsOn := m.capMCPEnabled["hermes::filesystem"]
			plgReviewOn := m.capPluginEnabled["code-review-kit"]
			plgLintOn := m.capPluginEnabled["codex-lint"]
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.CapabilitySummary{
				TargetID:   tid,
				TargetName: tName,
				Kind:       tKind,
				Counts:     api.CapabilityCounts{Skills: 7, MCP: 3, Plugins: 2, Marketplaces: 2},
				SkillAgents: []api.CapabilitySkillAgent{
					{ID: "antigravity", Label: "Google Antigravity"},
					{ID: "codex", Label: "OpenAI Codex"},
					{ID: "hermes", Label: "Hermes Agent"},
					{ID: "grok", Label: "xAI Grok"},
				},
				Skills: []api.CapabilitySkill{
					{
						Name:            "astrorder-sessions",
						DisplayName:     "会话管理",
						Source:          "astrorder",
						Category:        "astrorder",
						Scope:           "builtin",
						InstalledAgents: []string{"antigravity", "codex"},
						Description:     "跨环境查询、恢复、派生与编排多 Agent 会话上下文，支持工作区拓扑追踪。",
						Content:         "# astrorder-sessions\n\n## 用途\n- 列举当前节点所有活跃会话与状态\n- 跨目录恢复或派生 Agent 对话上下文\n\n## 常用命令\n```bash\nastrorderctl session list --json\nastrorderctl session inspect <id>\n```",
					},
					{
						Name:            "astrorder-browser",
						DisplayName:     "浏览器控制",
						Source:          "astrorder",
						Category:        "astrorder",
						Scope:           "builtin",
						InstalledAgents: []string{"antigravity", "codex", "hermes", "grok"},
						Description:     "通过受控内置浏览器执行安全脱敏截图、DOM 检视与表单自动化操作。",
						Content:         "# astrorder-browser\n\n支持 CDP 浏览器自动化与本机敏感词截图脱敏。",
					},
					{
						Name:            "astrorder-swarm",
						DisplayName:     "Swarm 协同",
						Source:          "astrorder",
						Category:        "astrorder",
						Scope:           "builtin",
						InstalledAgents: []string{},
						Description:     "多智能体共享黑板与任务协同派发协议，适合复杂工程并行拆解。",
						Content:         "# astrorder-swarm\n\n提供多 Agent 共享黑板消息投递与状态同步原语。",
					},
					{
						Name:            "gitlab-ci-helper",
						DisplayName:     "GitLab CI 巡检",
						PluginID:        "gitlab-ci-viewer",
						Source:          "plugin",
						Scope:           "plugin",
						InstalledAgents: []string{"antigravity"},
						Description:     "由 GitLab CI 插件自动贡献的流水线日志定位与失败作业根因诊断技能。",
						Content:         "# gitlab-ci-helper\n\n自动拉取失败 Job 日志并定位编译或测试断点。",
					},
					{
						Name:            "damo-image-gen",
						Source:          "native",
						Scope:           "user",
						Path:            "~/.gemini/config/skills/damo-image-gen/SKILL.md",
						InstalledAgents: []string{"antigravity"},
						Agents:          []string{"antigravity"},
						Description:     "内部专有高精图标与透明图层资产生成规范，接入局域网 Magpie MCP。",
						Content:         "# damo-image-gen\n\n内部美术资产规范与 2K/4K 渲染参数约定。",
					},
					{
						Name:            "go-test",
						Source:          "local",
						Scope:           "workspace",
						Path:            "~/.agents/skills/go-test/SKILL.md",
						InstalledAgents: []string{"antigravity", "codex", "hermes"},
						Agents:          []string{"antigravity", "codex", "hermes"},
						Description:     "运行并分析 Go 测试套件、竞态检测 (-race) 与覆盖率热点。",
						Content:         "# go-test\n\n运行 `go test -race ./...` 并汇总失败堆栈。",
					},
					{
						Name:            "react-best-practices",
						Source:          "skills.sh",
						Scope:           "user",
						Path:            "~/.codex/skills/react-best-practices/SKILL.md",
						InstalledAgents: []string{"codex"},
						Agents:          []string{"codex"},
						Description:     "现代 React 19 状态管理、并发渲染与性能剖析最佳实践指南。",
						Content:         "# react-best-practices\n\n聚焦 hooks 依赖收敛与列表渲染优化。",
					},
				},
				MCPServers: []api.CapabilityMCPServer{
					{
						Name:      "stitch",
						Agent:     "antigravity",
						Enabled:   stitchOn,
						Transport: "sse/http",
						URL:       "https://stitch.googleapis.com/mcp",
						Tools:     []string{"generate_screen", "list_projects", "export_html"},
						Source:    "antigravity",
					},
					{
						Name:      "magpie-image",
						Agent:     "codex",
						Enabled:   magpieOn,
						Transport: "sse/http",
						URL:       "http://192.168.1.20:30001/mcp/magpie",
						Tools:     []string{"generate_image", "decompose_layers"},
						Source:    "codex",
					},
					{
						Name:      "filesystem",
						Agent:     "hermes",
						Enabled:   fsOn,
						Transport: "stdio",
						Command:   "npx",
						Args:      []string{"-y", "@modelcontextprotocol/server-filesystem", "/srv/workspace"},
						Source:    "hermes",
					},
				},
				Plugins: []api.CapabilityPlugin{
					{
						ID:          "antigravity::code-review-kit",
						Name:        "code-review-kit",
						FullName:    "code-review-kit@official",
						Agent:       "antigravity",
						Marketplace: "official",
						Enabled:     plgReviewOn,
						Config: map[string]any{
							"version":     "2.1.0",
							"description": "多维度 PR 代码审查、静态分析与自动安全扫描复合插件包",
							"skills":      []string{"pr-audit", "sec-check"},
							"mcp_servers": []string{"git-diff"},
							"has_hooks":   true,
						},
					},
					{
						ID:          "codex::codex-lint",
						Name:        "codex-lint",
						FullName:    "codex-lint@team-skills",
						Agent:       "codex",
						Marketplace: "team-skills",
						Enabled:     plgLintOn,
						Config: map[string]any{
							"version":     "1.0.4",
							"description": "面向 Go / TypeScript 项目的自动化风格检查插件",
						},
					},
				},
				Marketplaces: []api.CapabilityMarketplace{
					{
						ID:          "global::skills.sh",
						Name:        "skills.sh",
						Agent:       "all",
						SourceType:  "registry",
						Source:      "https://skills.sh",
						LastUpdated: "2026-12-28",
					},
					{
						ID:          "codex::team-skills",
						Name:        "team-skills",
						Agent:       "codex",
						SourceType:  "git",
						Source:      "https://github.com/astrorder/team-skills.git",
						LastUpdated: "2026-12-28 09:30",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/mcp/update":
			var req api.CapabilityMCPUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			name := mapString(req.Server, "name")
			if req.Action == "toggle" {
				en, _ := mapBool(req.Server, "enabled")
				m.mu.Lock()
				m.capMCPEnabled[req.Agent+"::"+name] = en
				m.mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(api.CapabilityMCPUpdateResult{OK: true, Action: req.Action, Agent: req.Agent, Server: name})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/mcp/ping":
			_ = json.NewEncoder(w).Encode(api.CapabilityMCPPingResult{OK: true, StatusCode: 200, LatencyMS: 38, Message: "HTTP 200 (38ms)"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/plugins/update":
			var req api.CapabilityPluginUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Action == "toggle" && req.Enabled != nil {
				base := strings.Split(req.PluginName, "@")[0]
				m.mu.Lock()
				m.capPluginEnabled[base] = *req.Enabled
				m.mu.Unlock()
			}
			_ = json.NewEncoder(w).Encode(api.CapabilityPluginUpdateResult{OK: true, Action: req.Action, Agent: req.Agent, Plugin: req.PluginName, Output: "操作成功"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/marketplaces/update":
			var req api.CapabilityMarketplaceUpdateRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(api.CapabilityMarketplaceUpdateResult{OK: true, Action: req.Action, Agent: req.Agent, Marketplace: mapString(req.Market, "name")})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/dispatch":
			var req api.CapabilityDispatchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			reps := make([]api.CapabilityDispatchReport, 0, len(req.TargetMatrix))
			for _, cell := range req.TargetMatrix {
				reps = append(reps, api.CapabilityDispatchReport{TargetID: cell.TargetID, Agent: cell.Agent, OK: true, Message: "写入并校验通过"})
			}
			_ = json.NewEncoder(w).Encode(api.CapabilityDispatchResult{OK: true, CapabilityType: req.CapabilityType, ItemID: req.ItemID, TotalTargets: len(reps), SuccessCount: len(reps), Reports: reps})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/capabilities/dispatch/jobs":
			m.mu.Lock()
			jobs := append([]api.CapabilityDispatchJob(nil), m.capDispatchJobs...)
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"jobs": jobs})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/dispatch/jobs":
			var req api.CapabilityDispatchJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			steps := len(req.Items) * len(req.TargetMatrix)
			reps := make([]api.CapabilityDispatchJobReport, 0, steps)
			for _, it := range req.Items {
				for _, tgt := range req.TargetMatrix {
					reps = append(reps, api.CapabilityDispatchJobReport{
						ItemID:    it.ItemID,
						ItemLabel: it.Label,
						TargetID:  tgt.TargetID,
						Agent:     tgt.Agent,
						OK:        true,
						Message:   "回读核验一致",
					})
				}
			}
			job := api.CapabilityDispatchJob{
				ID:               "job-batch-2",
				Status:           "completed",
				CapabilityType:   req.CapabilityType,
				SourceTargetID:   req.SourceTargetID,
				SourceTargetName: "本机 Workstation",
				Items:            req.Items,
				TargetMatrix:     req.TargetMatrix,
				TotalSteps:       steps,
				CompletedSteps:   steps,
				SuccessCount:     steps,
				Reports:          reps,
			}
			m.mu.Lock()
			m.capDispatchJobs = append([]api.CapabilityDispatchJob{job}, m.capDispatchJobs...)
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(job)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/capabilities/dispatch/jobs/clear":
			m.mu.Lock()
			m.capDispatchJobs = nil
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"cleared": 1, "jobs": []api.CapabilityDispatchJob{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/skills/search":
			q := r.URL.Query().Get("q")
			_ = json.NewEncoder(w).Encode(api.MarketSkillSearchResult{
				Query: q,
				Items: []api.MarketSkillItem{
					{Pkg: "anthropics/skills@react-hooks-pro", Name: "react-hooks-pro", Repo: "anthropics/skills", Installs: "18.4K installs", URL: "https://skills.sh/react-hooks-pro"},
					{Pkg: "vercel/agent-skills@github-pr-pilot", Name: "github-pr-pilot", Repo: "vercel/agent-skills", Installs: "9.2K installs", URL: "https://skills.sh/github-pr-pilot"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/skills/install":
			var req api.SkillInstallRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			results := make([]api.SkillInstallItemResult, 0, len(req.TargetIDs))
			for _, id := range req.TargetIDs {
				results = append(results, api.SkillInstallItemResult{TargetID: id, Success: true, Package: req.PackageSource})
			}
			_ = json.NewEncoder(w).Encode(api.SkillInstallResponse{Results: results})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/skills/remove":
			_ = json.NewEncoder(w).Encode(api.SkillRemoveResult{TargetID: "local", Success: true, Skill: "go-test"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/mcp-gateway/state":
			m.mu.Lock()
			activeAcc := m.gwActiveAccountID
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.MCPGatewayState{
				Settings: api.MCPGatewaySettings{CustomBaseURL: ""},
				Network: api.MCPGatewayNetworkInfo{
					ListenAddr:    "0.0.0.0:30001",
					Port:          "30001",
					LocalBaseURL:  "http://127.0.0.1:30001",
					LANBaseURL:    "http://192.168.1.20:30001",
					EffectiveLAN:  "http://192.168.1.20:30001",
					LANAccessible: true,
					LANIPs:        []string{"192.168.1.20"},
				},
				Services: []api.MCPGatewayService{
					{
						ID:                 "gw-stitch",
						Slug:               "stitch",
						DisplayName:        "Google Stitch",
						Description:        "UI 设计稿生成 MCP 统一网关代理",
						UpstreamURL:        "https://stitch.googleapis.com/mcp",
						Enabled:            true,
						RequireAuth:        true,
						AutoFailover:       true,
						ActiveAccountID:    activeAcc,
						GatewayTokenMasked: "agw_••••91cd",
						TotalCalls:         128,
						LastStatus:         200,
						LastLatencyMS:      84,
						LastCallAt:         "2026-12-28T07:20:00Z",
						Accounts: []api.MCPGatewayAccount{
							{ID: "acc-1", Name: "个人主号", Note: "高配额 Pro", Enabled: true, HeaderKeys: []string{"X-Goog-Api-Key"}, MaskedPreview: "X-Goog-Api-Key: AIza••••01", CallCount: 96, LastStatus: 200},
							{ID: "acc-2", Name: "团队备用号", Note: "429 自动故障切换", Enabled: true, HeaderKeys: []string{"X-Goog-Api-Key"}, MaskedPreview: "X-Goog-Api-Key: AIza••••99", CallCount: 32, LastStatus: 200},
						},
					},
				},
				Logs: []api.MCPGatewayCallLog{
					{ID: "log-1", Timestamp: "2026-12-28T07:20:00Z", ServiceID: "gw-stitch", ServiceSlug: "stitch", AccountID: "acc-1", AccountName: "个人主号", Method: "POST", RPCMethod: "tools/list", ClientHint: "antigravity", StatusCode: 200, LatencyMS: 84},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/mcp-gateway/settings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"settings": api.MCPGatewaySettings{CustomBaseURL: "http://192.168.1.50:30001"},
				"network":  api.MCPGatewayNetworkInfo{LocalBaseURL: "http://127.0.0.1:30001", EffectiveLAN: "http://192.168.1.50:30001", LANAccessible: true},
			})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/") && strings.HasSuffix(r.URL.Path, "/switch-account"):
			var body struct {
				AccountID string `json:"account_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.gwActiveAccountID = body.AccountID
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.MCPGatewayService{ID: "gw-stitch", Slug: "stitch", DisplayName: "Google Stitch", ActiveAccountID: body.AccountID, Enabled: true})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/") && strings.HasSuffix(r.URL.Path, "/probe"):
			_ = json.NewEncoder(w).Encode(api.MCPGatewayProbeResult{OK: true, LatencyMS: 62, ToolsCount: 5, Tools: []string{"generate_screen", "list_projects"}, Message: "MCP 握手成功"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/") && strings.HasSuffix(r.URL.Path, "/token"):
			_ = json.NewEncoder(w).Encode(api.MCPGatewayTokenInfo{ServiceID: "gw-stitch", Slug: "stitch", GatewayToken: "agw_live_token_1234", LocalURL: "http://127.0.0.1:30001/mcp/stitch", LANURL: "http://192.168.1.20:30001/mcp/stitch", RequireAuth: true})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/") && strings.HasSuffix(r.URL.Path, "/rotate-token"):
			_ = json.NewEncoder(w).Encode(api.MCPGatewayRotateTokenResult{GatewayToken: "agw_rotated_5678"})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/") && strings.HasSuffix(r.URL.Path, "/dispatch"):
			_ = json.NewEncoder(w).Encode(api.MCPGatewayDispatchResponse{OK: true, ServiceID: "gw-stitch", ServerName: "stitch", TotalTargets: 1, SuccessCount: 1, Reports: []api.MCPGatewayDispatchReport{{TargetID: "local", TargetName: "本机 Workstation", Agent: "antigravity", GatewayURL: "http://127.0.0.1:30001/mcp/stitch", OK: true, Message: "已下发"}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/mcp-gateway/import":
			_ = json.NewEncoder(w).Encode(api.MCPGatewayImportResponse{Service: api.MCPGatewayService{ID: "gw-stitch", Slug: "stitch", DisplayName: "Google Stitch"}, ReplacedSource: true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/mcp-gateway/logs/clear":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/mcp-gateway/services":
			_ = json.NewEncoder(w).Encode(api.MCPGatewayService{ID: "gw-new", Slug: "custom", DisplayName: "Custom MCP", Enabled: true})
		case (r.Method == http.MethodPatch || r.Method == http.MethodDelete) && strings.HasPrefix(r.URL.Path, "/api/v1/mcp-gateway/services/"):
			_ = json.NewEncoder(w).Encode(api.MCPGatewayService{ID: "gw-stitch", Slug: "stitch", DisplayName: "Google Stitch", Enabled: true})

		// --- Legacy Skills & Toolchain routes (kept for compatibility) ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/skills/targets":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"targets": []api.CapabilityTarget{{ID: "local", Name: "本机"}},
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/skills/target/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"target_id": "local",
				"skills": []api.SessionSkill{
					{Name: "go-test", Scope: "workspace", Source: "official", Description: "运行并分析 Go 测试套件", Path: "~/.agents/skills/go-test"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/toolchain/agent-engines":
			_ = json.NewEncoder(w).Encode(map[string]any{"antigravity": "ready", "codex": "ready"})

		// --- RTK ---
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/rtk/"):
			m.mu.Lock()
			codexOn := m.rtkCodexEnabled
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.RTKStatus{
				TargetID:  "local",
				Installed: true,
				Version:   "0.9.1",
				Path:      "/usr/local/bin/rtk",
				Agents: []api.RTKAgentStatus{
					{Agent: "codex", Installed: true, Enabled: codexOn, Detail: "OpenAI Codex CLI hook"},
					{Agent: "antigravity", Installed: true, Enabled: true, Detail: "Antigravity CLI hook"},
				},
				Stats: map[string]any{
					"summary": map[string]any{
						"total_saved":     128400,
						"total_commands":  412,
						"avg_savings_pct": 68.5,
					},
				},
			})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "/api/v1/rtk/") && strings.Contains(r.URL.Path, "/agents/"):
			var body struct {
				Enabled bool `json:"enabled"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.rtkCodexEnabled = body.Enabled
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.RTKStatus{
				TargetID:  "local",
				Installed: true,
				Version:   "0.9.1",
				Agents: []api.RTKAgentStatus{
					{Agent: "codex", Installed: true, Enabled: body.Enabled},
				},
			})

		// --- Network & Auth ---
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/network/config":
			_ = json.NewEncoder(w).Encode(api.NetworkConfig{
				PublicURL:      "https://my.astrorder.dev",
				AllowedOrigins: []string{"https://my.astrorder.dev", "http://192.168.1.20:30001"},
				LocalIP:        "192.168.1.20",
				Port:           30001,
				Token:          "super-secret-bearer-token-9988",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/network/config":
			var body struct {
				PublicURL      string   `json:"public_url"`
				AllowedOrigins []string `json:"allowed_origins"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.mu.Lock()
			m.lastNetPublic = body.PublicURL
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.NetworkConfig{
				PublicURL:      body.PublicURL,
				AllowedOrigins: body.AllowedOrigins,
				LocalIP:        "192.168.1.20",
				Port:           30001,
				Token:          "super-secret-bearer-token-9988",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/auth/session":
			_ = json.NewEncoder(w).Encode(map[string]any{"authenticated": true})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/health":
			_ = json.NewEncoder(w).Encode(api.HealthInfo{Status: "ok"})

		default:
			http.Error(w, "unhandled route: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *mockSettingsServer) callCount(methodPath string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[methodPath]
}

func waitUntil(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(12 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("timed out waiting for %s; rendered texts=%v", desc, tt.Texts())
	}
}

func assertCleanUI(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("unexpected Untracked signal reads (%d): %v", len(u), u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Errorf("unexpected OwnedWrites (%d): %v", len(ow), ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Errorf("unexpected StaticEffects (%d): %v", len(se), se)
	}
}

func TestNormalizeTabAndOfficialCatalogCounts(t *testing.T) {
	tabs := AllTabs()
	if len(tabs) != 13 {
		t.Fatalf("expected 13 official settings tabs, got %d", len(tabs))
	}

	aliases := map[string]string{
		"":                  state.SettingsTabGeneral,
		"appearance":        state.SettingsTabGeneral,
		"desktop":           state.SettingsTabGeneral,
		"office":            state.SettingsTabGeneral,
		"services":          state.SettingsTabModels,
		"vault":             state.SettingsTabSecrets,
		"credentials":       state.SettingsTabSecrets,
		"privacy":           state.SettingsTabRedaction,
		"browser-redaction": state.SettingsTabRedaction,
		"extensions":        state.SettingsTabPlugins,
		"perf":              state.SettingsTabDiagnostics,
		"telemetry":         state.SettingsTabDiagnostics,
		"updates":           state.SettingsTabAbout,
		"agents":            state.SettingsTabConnections,
		"toolchain":         state.SettingsTabSkills,
		"unknown-tab":       state.SettingsTabGeneral,
	}
	for in, want := range aliases {
		if got := NormalizeTab(in); got != want {
			t.Errorf("NormalizeTab(%q) = %q, want %q", in, got, want)
		}
	}

	catalog := OfficialPluginCatalog()
	if len(catalog) != 21 {
		t.Fatalf("expected 21 official plugins in catalog, got %d", len(catalog))
	}
	seen := map[string]bool{}
	for _, p := range catalog {
		if seen[p.ID] {
			t.Fatalf("duplicate official plugin ID: %q", p.ID)
		}
		seen[p.ID] = true
	}
	for _, must := range []string{"drawio-viewer", "excalidraw-viewer", "three-viewer", "workspace-noosphere", "workspace-meetings", "bastion-ssh", "colab-compute", "dbx-viewer", "gitlab-ci-viewer", "im-bridge", "web-sentinel", "wechat-mp-secret"} {
		if !seen[must] {
			t.Fatalf("missing required official plugin %q in catalog", must)
		}
	}
}

func TestAll13TabsLightAndDarkWithMockServer(t *testing.T) {
	mock := newMockSettingsServer(t)

	tabExpectText := map[string]string{
		state.SettingsTabGeneral:      "工作模式",
		state.SettingsTabModels:       "OpenAI Primary",
		state.SettingsTabSecrets:      "GitHub Token",
		state.SettingsTabRedaction:    "文字替换原理与实时试测",
		state.SettingsTabIntegrations: "https://linear.app",
		state.SettingsTabShortcuts:    "Alt+Space",
		state.SettingsTabPlugins:      "Acme 看板",
		state.SettingsTabDiagnostics:  "原生渲染引擎实时性能",
		state.SettingsTabAbout:        BuildTargetLabel(),
		state.SettingsTabConnections:  "GPU Node",
		state.SettingsTabSkills:       "go-test",
		state.SettingsTabRTK:          "128400",
		state.SettingsTabNetwork:      "192.168.1.20:30001",
	}

	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}
		t.Run(themeName, func(t *testing.T) {
			ui.TakeTurn(t)
			store := state.NewStore()
			store.SetDark(dark)
			store.Update(func(st *state.State) {
				st.Connected = true
			})
			client := api.NewClientWithHTTP(mock.srv.URL, "test-token", mock.srv.Client())
			collector := perf.NewCollector(64)
			collector.RecordFrame(8 * time.Millisecond)
			collector.RecordFrame(12 * time.Millisecond)

			closed := false
			pg := NewPage(store, client, collector, Callbacks{
				OnClose: func() { closed = true },
			})

			tt := ui.NewTester(func() {
				c := ui.Current()
				var isDark bool
				store.Read(func(st *state.State) { isDark = st.Dark })
				c.SetTheme(theme.UITheme(isDark))
				pg.View()
			}, 1440, 900)
			t.Cleanup(tt.Close)
			tt.Frame()

			// Verify 1:1 WebView rail starts in Basic mode with [一般配置 | 高级配置] + 展开高级与开发配置 (4).
			for _, want := range []string{"一般配置", "高级配置", "展开高级与开发配置 (4)", "常规与外观", "AI 供应商", "密钥管理", "隐私脱敏", "常用集成", "快捷键", "功能与插件", "诊断与性能", "关于与更新"} {
				if !tt.HasText(want) {
					t.Fatalf("missing basic rail text %q in %s theme; texts=%v", want, themeName, tt.Texts())
				}
			}

			// Click 展开高级与开发配置 (4) -> reveals 高级与开发配置 + all 4 Advanced Tabs!
			if err := tt.Click("展开高级与开发配置 (4)"); err != nil {
				t.Fatalf("click 展开高级与开发配置 (4): %v", err)
			}
			tt.Frame()
			for _, want := range []string{"高级与开发配置", "环境与 Agent 连接", "能力中心", "命令输出压缩", "网络与远程访问"} {
				if !tt.HasText(want) {
					t.Fatalf("missing expanded advanced rail text %q in %s theme; texts=%v", want, themeName, tt.Texts())
				}
			}

			// Iterate through ALL 13 tabs via rail clicks + SetTab, verifying hydration & zero panics.
			for _, spec := range AllTabs() {
				if err := tt.Click(spec.Label); err != nil {
					pg.SetTab(spec.ID)
				}
				if got := pg.ActiveTab(); got != spec.ID {
					t.Fatalf("[%s] expected ActiveTab=%q, got %q", themeName, spec.ID, got)
				}
				wantText := tabExpectText[spec.ID]
				waitUntil(t, tt, 2*time.Second, func() bool {
					return tt.HasText(wantText)
				}, themeName+" tab "+spec.ID+" text "+wantText)
			}

			// Verify Refresh() triggers fresh re-hydration on active tab.
			pg.SetTab(state.SettingsTabAbout)
			tt.Frame()
			beforeAbout := mock.callCount("GET /api/v1/services/updates/status")
			pg.Refresh()
			waitUntil(t, tt, 2*time.Second, func() bool {
				return mock.callCount("GET /api/v1/services/updates/status") > beforeAbout
			}, "Refresh() re-hydration")

			// Verify raw Bearer token never leaks in Network tab by default.
			pg.SetTab(state.SettingsTabNetwork)
			tt.Frame()
			for _, txt := range tt.Texts() {
				if strings.Contains(txt, "super-secret-bearer-token-9988") {
					t.Fatalf("raw network bearer token leaked without reveal click: %q", txt)
				}
			}

			// Verify Close callback works.
			if err := tt.Click("关闭设置"); err != nil {
				t.Fatalf("click 关闭设置: %v", err)
			}
			if !closed {
				t.Fatalf("expected OnClose callback to fire")
			}
			assertCleanUI(t, tt)
		})
	}

	// Kernels must NEVER be auto-restarted while browsing tabs.
	mock.mu.Lock()
	kOps := mock.kernelOpCalls
	mock.mu.Unlock()
	if kOps != 0 {
		t.Fatalf("expected 0 automatic kernel restart operations, got %d", kOps)
	}
}

func TestGeneralTabThemePerfHUDAndOfficePersistence(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())

	themeToggled := 0
	perfToggled := 0
	pg := NewPage(store, client, perf.NewCollector(32), Callbacks{
		OnToggleTheme: func() {
			themeToggled++
			store.ToggleTheme()
		},
		OnTogglePerfHUD: func() {
			perfToggled++
			store.TogglePerfHUD()
		},
	})

	tt := ui.NewTester(func() {
		c := ui.Current()
		var isDark bool
		store.Read(func(st *state.State) { isDark = st.Dark })
		c.SetTheme(theme.UITheme(isDark))
		pg.View()
	}, 1240, 2800)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("GET /api/v1/office/profile") > 0 && tt.HasText("财务报表收件目录")
	}, "general tab office profile & workspace watches hydration")

	// Verify 1:1 GeneralSettingsPage.tsx sections all render in order.
	for _, section := range []string{
		"工作模式",
		"初始化配置向导",
		"桌面与后台通知",
		"开机自动启动",
		"凌晨空闲自动重连 Agent",
		"个人办公画像",
		"办公指令中心",
		"工作区监听",
		"办公数据治理",
		"外观与主题",
	} {
		if !tt.HasText(section) {
			t.Fatalf("missing General tab section %q", section)
		}
	}

	if err := tt.Click("切换主题"); err != nil {
		t.Fatalf("click 切换主题: %v", err)
	}
	if themeToggled != 1 {
		t.Fatalf("expected OnToggleTheme called once, got %d", themeToggled)
	}
	var isDark bool
	store.Read(func(st *state.State) { isDark = st.Dark })
	if !isDark {
		t.Fatalf("expected store.Dark to flip true after toggling theme")
	}

	if err := tt.Click("切换性能 HUD"); err != nil {
		t.Fatalf("click 切换性能 HUD: %v", err)
	}
	if perfToggled != 1 {
		t.Fatalf("expected OnTogglePerfHUD called once, got %d", perfToggled)
	}
	var hudOn bool
	store.Read(func(st *state.State) { hudOn = st.PerfHUDVisible })
	if !hudOn {
		t.Fatalf("expected store.PerfHUDVisible == true")
	}

	if err := tt.Click("保存办公人格"); err != nil {
		t.Fatalf("click 保存办公人格: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("PUT /api/v1/office/profile") > 0
	}, "PUT /api/v1/office/profile")

	// Verify Office Mode locks settings mode to Basic.
	pg.SetSettingsMode(SettingsModeAdvanced)
	if pg.SettingsMode() != SettingsModeAdvanced {
		t.Fatalf("expected SettingsModeAdvanced in developer mode")
	}
	if err := tt.Click("办公模式"); err != nil {
		t.Fatalf("click 办公模式: %v", err)
	}
	tt.Frame()
	if pg.SettingsMode() != SettingsModeBasic {
		t.Fatalf("expected Office Mode to force SettingsModeBasic")
	}
	assertCleanUI(t, tt)
}

func TestPluginsHubTogglePermissionGrantConfigAndOpenPage(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())

	type openEvt struct {
		pluginID, pageID, title, url string
	}
	var opened []openEvt

	pg := NewPage(store, client, perf.NewCollector(32), Callbacks{
		OnOpenPluginPage: func(pluginID, pageID, title, url string) {
			opened = append(opened, openEvt{pluginID, pageID, title, url})
		},
	})

	// Test standalone ViewPluginsOnly (RoutePlugins) across Light & Dark.
	tt := ui.NewTester(func() {
		c := ui.Current()
		var isDark bool
		store.Read(func(st *state.State) { isDark = st.Dark })
		c.SetTheme(theme.UITheme(isDark))
		pg.ViewPluginsOnly()
	}, 1200, 1400)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Acme 看板") && tt.HasText("共 55 个插件")
	}, "standalone plugins hub hydration (21 official + 4 agents + 6 system/voice + 21 viewers + desktop-control + 2 external)")

	// 0. Verify 1:1 Config Button Gating: builtin workspace plugins with settings.mode=="none"
	//    MUST NOT render a fake KV 配置 button, and headless workspace-noosphere-avatar MUST NOT
	//    render a dead 打开页面 button!
	for _, noCfgID := range []string{
		"workspace-noosphere",
		"workspace-agent-accounts",
		"workspace-meetings",
		"workspace-collab-stage",
		"workspace-noosphere-avatar",
	} {
		pg.plugins.search = noCfgID
		pg.bumpUI()
		tt.Frame()
		if err := tt.Click("配置插件 " + noCfgID); err == nil {
			t.Fatalf("plugin %q must NOT render a fake KV 配置 button", noCfgID)
		}
	}
	pg.plugins.search = "workspace-noosphere-avatar"
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("打开页面 workspace-noosphere-avatar"); err == nil {
		t.Fatalf("disabled plugin workspace-noosphere-avatar must NOT render 打开页面 button before enabled")
	}

	// Verify all 5 low-frequency WebView-routed plugins open via OnOpenPluginPage with canonical ?embed=1 URLs.
	webViewOpenCases := []struct {
		id      string
		wantURL string
		enable  bool
	}{
		{"im-bridge", "/im-bridge?embed=1", false},
		{"workspace-collab-stage", "/studio?embed=1", true},
		{"web-sentinel", "/web-sentinel?embed=1", false},
		{"colab-compute", "/colab-compute?embed=1", true},
		{"workspace-noosphere-avatar", "/noosphere/voice?embed=1", true},
	}
	for _, wc := range webViewOpenCases {
		pg.plugins.search = wc.id
		pg.bumpUI()
		tt.Frame()
		if wc.enable {
			store.SetPluginEnabled(wc.id, true)
			tt.Frame()
		}
		before := len(opened)
		if err := tt.Click("打开页面 " + wc.id); err != nil {
			t.Fatalf("click 打开页面 %s: %v", wc.id, err)
		}
		if len(opened) != before+1 || opened[before].pluginID != wc.id || opened[before].url != wc.wantURL {
			t.Fatalf("Settings->Plugins 打开页面 for %q produced %+v, want plugin=%q url=%q",
				wc.id, opened[before:], wc.id, wc.wantURL)
		}
		if wc.enable {
			store.SetPluginEnabled(wc.id, false)
			tt.Frame()
		}
	}
	opened = nil

	// Verify code-checkpoints inline collapsible 参数配置 (2) right inside its card!
	pg.plugins.search = "code-checkpoints"
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("配置插件 code-checkpoints"); err == nil {
		t.Fatalf("code-checkpoints must use inline 参数配置, not a KV drawer 配置 button")
	}
	if !tt.HasText("参数配置 (2)") {
		t.Fatalf("expected inline 参数配置 (2) on code-checkpoints card; texts=%v", tt.Texts())
	}
	if err := tt.Click("参数配置 code-checkpoints"); err != nil {
		t.Fatalf("click inline 参数配置 toggle on code-checkpoints: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自动保留快照数") || !tt.HasText("每轮自动捕获快照") {
		t.Fatalf("expected expanded inline options inside code-checkpoints card; texts=%v", tt.Texts())
	}
	if err := tt.Click("切换 每轮自动捕获快照"); err != nil {
		t.Fatalf("toggle inline autoCapture option: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		cfg := mock.lastPluginCfgPatch["code-checkpoints"]
		return cfg != nil && cfg["autoCapture"] == false
	}, "PUT /api/v1/plugins/settings for code-checkpoints.autoCapture")

	// Verify workspace-analytics-gateway has settingsAction (配置网关同步) and routeAction (查看统计) when enabled.
	store.SetPluginEnabled("workspace-analytics-gateway", true)
	pg.plugins.search = "workspace-analytics-gateway"
	pg.bumpUI()
	tt.Frame()
	if !tt.HasText("配置网关同步") || !tt.HasText("查看统计") {
		t.Fatalf("expected 配置网关同步 & 查看统计 on workspace-analytics-gateway; texts=%v", tt.Texts())
	}
	store.SetPluginEnabled("workspace-analytics-gateway", false)
	pg.plugins.search = ""
	pg.bumpUI()
	tt.Frame()

	// 1. Filter to 可视化预览器 and click 打开页面 on drawio-viewer -> invokes OnOpenPluginPage.
	if err := tt.Click("可视化预览器"); err != nil {
		t.Fatalf("click 可视化预览器: %v", err)
	}
	tt.Frame()
	if !tt.HasText("流程图与架构图编辑器") || !tt.HasText("手绘白板") || !tt.HasText("3D 模型/CAD 预览") {
		t.Fatalf("expected all 3 official heavy viewers in 可视化预览器 filter; texts=%v", tt.Texts())
	}

	if err := tt.Click("打开页面 drawio-viewer"); err != nil {
		t.Fatalf("click 打开页面 drawio-viewer: %v", err)
	}
	if len(opened) != 1 || opened[0].pluginID != "drawio-viewer" || opened[0].url != "/ext-page/drawio-viewer/drawio-viewer" {
		t.Fatalf("unexpected OnOpenPluginPage event for drawio-viewer: %+v", opened)
	}

	// Enable excalidraw-viewer (default off) and open it -> invokes OnOpenPluginPage.
	if err := tt.Click("开关插件 excalidraw-viewer"); err != nil {
		t.Fatalf("click 开关插件 excalidraw-viewer: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开页面 excalidraw-viewer"); err != nil {
		t.Fatalf("click 打开页面 excalidraw-viewer: %v", err)
	}
	if len(opened) != 2 || opened[1].pluginID != "excalidraw-viewer" || opened[1].url != "/ext-page/excalidraw-viewer/excalidraw-viewer" {
		t.Fatalf("unexpected OnOpenPluginPage event for excalidraw-viewer: %+v", opened)
	}

	// Enable three-viewer (default off) and open it -> invokes OnOpenPluginPage.
	if err := tt.Click("开关插件 three-viewer"); err != nil {
		t.Fatalf("click 开关插件 three-viewer: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开页面 three-viewer"); err != nil {
		t.Fatalf("click 打开页面 three-viewer: %v", err)
	}
	if len(opened) != 3 || opened[2].pluginID != "three-viewer" || opened[2].url != "/ext-page/three-viewer/three-viewer" {
		t.Fatalf("unexpected OnOpenPluginPage event for three-viewer: %+v", opened)
	}

	// Toggle drawio-viewer off -> updates store.IsPluginEnabled immediately.
	if err := tt.Click("开关插件 drawio-viewer"); err != nil {
		t.Fatalf("click 开关插件 drawio-viewer: %v", err)
	}
	if store.IsPluginEnabled("drawio-viewer") {
		t.Fatalf("expected drawio-viewer disabled in store after switch click")
	}

	// 2. Filter to 第三方 -> open dynamic ESM page + test 409 permission-grant approval flow!
	if err := tt.Click("第三方"); err != nil {
		t.Fatalf("click 第三方: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开页面 acme-board"); err != nil {
		t.Fatalf("click 打开页面 acme-board: %v", err)
	}
	if len(opened) != 4 || opened[3].pluginID != "acme-board" || opened[3].pageID != "dashboard" || opened[3].url != "/ext-page/acme-board/dashboard" {
		t.Fatalf("unexpected OnOpenPluginPage event for acme-board: %+v", opened)
	}

	// Enabling acme-secure triggers HTTP 409 permission-grant banner -> click 授权并启用.
	if err := tt.Click("开关插件 acme-secure"); err != nil {
		t.Fatalf("click 开关插件 acme-secure: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("授权并启用")
	}, "permission grant prompt for acme-secure")

	if err := tt.Click("授权并启用"); err != nil {
		t.Fatalf("click 授权并启用: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mock.mu.Lock()
		n := len(mock.extGrantedPerms)
		mock.mu.Unlock()
		return n == 2 && store.IsPluginEnabled("acme-secure")
	}, "permission-granted enable for acme-secure")

	// 3. Switch to 官方工作台 -> enable opt-in workspace-noosphere, open native M2 page & Config Drawer (im-bridge).
	if err := tt.Click("官方工作台"); err != nil {
		t.Fatalf("click 官方工作台: %v", err)
	}
	tt.Frame()
	if err := tt.Click("开关插件 workspace-noosphere"); err != nil {
		t.Fatalf("click 开关插件 workspace-noosphere: %v", err)
	}
	tt.Frame()
	if err := tt.Click("打开页面 workspace-noosphere"); err != nil {
		t.Fatalf("click 打开页面 workspace-noosphere: %v", err)
	}
	route, sub := store.CurrentRoute()
	if route != state.RouteNoosphere || sub != state.NoosphereTabPulse {
		t.Fatalf("expected workspace-noosphere to navigate to (noosphere, pulse), got (%q, %q)", route, sub)
	}

	// Filter via search box to locate im-bridge cleanly in viewport, then open viewport-anchored Config Drawer.
	pg.plugins.search = "im-bridge"
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("配置插件 im-bridge"); err != nil {
		t.Fatalf("click 配置插件 im-bridge: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("微信 / 钉钉 / Telegram 消息通道配置") && tt.HasText("打开插件配置界面") && tt.HasText("webhook_port")
	}, "im-bridge floating custom_ui config drawer hydration")

	if err := tt.Click("保存配置"); err != nil {
		t.Fatalf("click 保存配置 in plugin drawer: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("PUT /api/v1/extensions/im-bridge/config") > 0
	}, "PUT /api/v1/extensions/im-bridge/config")
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("close im-bridge drawer via 取消: %v", err)
	}
	tt.Frame()

	// 4. Schema-based plugin (desktop-control, settings.mode=="schema"):
	//    Verify 配置 opens viewport-anchored floating drawer overlay with typed schema controls
	//    (select, string, number, boolean, secret with masked badge), test endpoint, and typed save!
	pg.plugins.search = "desktop-control"
	pg.bumpUI()
	tt.Frame()
	if !tt.HasText("配置") {
		t.Fatalf("expected schema plugin desktop-control to render 配置 button; texts=%v", tt.Texts())
	}
	if err := tt.Click("配置插件 desktop-control"); err != nil {
		t.Fatalf("click 配置插件 desktop-control: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("控制模式") &&
			tt.HasText("驱动服务地址") &&
			tt.HasText("空闲回收时长（秒）") &&
			tt.HasText("高危操作确定性门禁") &&
			tt.HasText("已配置: sk-••••99")
	}, "schema drawer hydration for desktop-control")

	// Toggle select -> 仅观察, toggle switch -> false, increment number (+30 -> 330), enter new secret.
	if err := tt.Click("仅观察"); err != nil {
		t.Fatalf("click schema select option 仅观察: %v", err)
	}
	if err := tt.Click("切换 高危操作确定性门禁"); err != nil {
		t.Fatalf("toggle schema boolean switch 高危操作确定性门禁: %v", err)
	}
	if err := tt.Click("增加 空闲回收时长（秒）"); err != nil {
		t.Fatalf("increment schema number 空闲回收时长（秒）: %v", err)
	}
	for i := range pg.plugins.drawerSchemaFields {
		if pg.plugins.drawerSchemaFields[i].Field.Key == "driver_token" {
			pg.plugins.drawerSchemaFields[i].SecretDraft = "sk-rotated-secret-xyz"
		}
	}
	pg.bumpUI()
	tt.Frame()

	// Test connection endpoint -> POST /api/v1/ext/desktop-control/test-connection
	if err := tt.Click("测试连接"); err != nil {
		t.Fatalf("click 测试连接 in schema drawer: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("桌面驱动连接校验通过") && mock.callCount("POST /api/v1/ext/desktop-control/test-connection") > 0
	}, "POST /api/v1/ext/desktop-control/test-connection")

	// Save typed values + non-empty secret -> PUT /api/v1/extensions/desktop-control/config
	if err := tt.Click("保存配置"); err != nil {
		t.Fatalf("click 保存配置 in schema drawer: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mock.mu.Lock()
		defer mock.mu.Unlock()
		return mock.lastExtConfigID == "desktop-control" &&
			mock.lastExtConfigValues["mode"] == "read_only" &&
			mock.lastExtConfigValues["high_risk_guard"] == false &&
			mock.lastExtConfigValues["idle_timeout_sec"] == float64(330) &&
			mock.lastExtConfigSecrets["driver_token"] == "sk-rotated-secret-xyz"
	}, "PUT /api/v1/extensions/desktop-control/config typed schema values & secrets")

	// Close drawer cleanly.
	if err := tt.Click("关闭插件配置抽屉"); err != nil {
		t.Fatalf("close desktop-control drawer: %v", err)
	}
	tt.Frame()
	if pg.plugins.drawerOpen {
		t.Fatalf("expected floating plugin drawer closed after clicking ×")
	}

	// 7. Verify 1:1 Native Agent Engine category, default-OFF voice/dev viewers, and Agent Disable Guard.
	pg.plugins.search = ""
	pg.plugins.category = PluginCatAgent
	pg.bumpUI()
	tt.Frame()
	for _, wantAgent := range []string{"Google Antigravity (agy)", "OpenAI Codex", "Hermes Agent", "xAI Grok"} {
		if !tt.HasText(wantAgent) {
			t.Fatalf("expected native Agent engine %q under Agent 引擎 tab; texts=%v", wantAgent, tt.Texts())
		}
	}
	if tt.HasText("决策与轨迹") {
		t.Fatalf("viewer plugin agent-graph-viewer (决策与轨迹) must NOT appear under Agent 引擎 tab")
	}
	// Verify curated defaults on voice & dev viewers (OFF) vs essential viewers (ON).
	for _, offID := range []string{"voice-input", "voice-tts", "mermaid-viewer", "diff-viewer", "git-diff-viewer", "xterm-viewer"} {
		if pg.isPluginEnabledLocal(offID) {
			t.Fatalf("expected %s to default OFF in curated-v2", offID)
		}
	}
	for _, onID := range []string{"filetree-viewer", "pdf-viewer", "image-viewer", "agent-codex"} {
		if !pg.isPluginEnabledLocal(onID) {
			t.Fatalf("expected %s to default ON in curated-v2", onID)
		}
	}

	// Seed a running Codex session so toggling agent-codex OFF triggers the Disable Guard banner!
	store.ApplyBootstrap(api.BootstrapPayload{
		Agents: []api.Agent{{ID: "codex-1", Kind: "codex", Name: "Codex"}},
		Sessions: []api.Session{
			{ID: "sess-run-codex", AgentID: "codex-1", Title: "Active Codex Task", Status: "running"},
		},
	})
	tt.Frame()
	if err := tt.Click("开关插件 agent-codex"); err != nil {
		t.Fatalf("click 开关插件 agent-codex: %v", err)
	}
	tt.Frame()
	if !tt.HasText("确认停用 Agent 引擎") || !tt.HasText("仍停用引擎") {
		t.Fatalf("expected Agent Disable Guard banner when disabling codex with running session; texts=%v", tt.Texts())
	}
	if !pg.isPluginEnabledLocal("agent-codex") {
		t.Fatalf("agent-codex must stay enabled until disable guard is confirmed")
	}
	if err := tt.Click("仍停用引擎"); err != nil {
		t.Fatalf("click 仍停用引擎: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mock.mu.Lock()
		v, ok := mock.lastPluginEnabledPatch["agent-codex"]
		mock.mu.Unlock()
		return ok && !v && !pg.isPluginEnabledLocal("agent-codex")
	}, "agent-codex disabled via PUT /api/v1/plugins/settings after confirming guard")

	// Render standalone Plugins Hub in Dark theme as well.
	pg.plugins.category = PluginCatAll
	pg.plugins.search = ""
	store.SetDark(true)
	pg.bumpUI()
	tt.Frame()
	if !tt.HasText("插件与扩展中心") {
		t.Fatalf("expected standalone plugins hub in dark mode")
	}
	assertCleanUI(t, tt)
}

// TestAuditPluginsFixedAndFloatingDrawerSnapshots captures 1100x760 visual audit PNGs:
// 1. audit_settings_plugins_fixed.png (clean cards without blanket config buttons)
// 2. audit_settings_plugin_drawer.png (viewport-anchored right-side floating schema drawer overlay)
func TestAuditPluginsFixedAndFloatingDrawerSnapshots(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	store.SetDark(false)
	store.Update(func(st *state.State) { st.Connected = true })
	client := api.NewClientWithHTTP(mock.srv.URL, "audit-token", mock.srv.Client())
	pg := NewPage(store, client, perf.NewCollector(32), Callbacks{OnClose: func() {}})
	pg.SetTab(state.SettingsTabPlugins)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1100, 760)
	t.Cleanup(tt.Close)

	snapDir := resolveAuditSnapshotDir(t)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("会议纪要与行动项") && tt.HasText("打开会议") && tt.HasText("共 55 个插件")
	}, "plugins tab hydration for 1100x760 visual audit")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_plugins_fixed.png", tt.Image())

	// Capture dedicated Agent 引擎 tab visual audit snapshot (all 4 native Agent cards + toggles).
	pg.plugins.category = PluginCatAgent
	pg.bumpUI()
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_plugins_agents.png", tt.Image())
	pg.plugins.category = PluginCatAll
	pg.bumpUI()
	tt.Frame()

	// Open the viewport-anchored floating schema drawer for desktop-control directly over the plugins grid!
	pg.plugins.search = "desktop-control"
	pg.bumpUI()
	tt.Frame()
	if err := tt.Click("配置插件 desktop-control"); err != nil {
		t.Fatalf("click 配置插件 desktop-control for drawer snapshot: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("已配置: sk-••••99") && tt.HasText("高危操作确定性门禁") && tt.HasText("保存配置")
	}, "floating schema drawer hydration for snapshot")
	// Clear search behind backdrop so the full 2-column plugins grid shows cleanly behind the semi-transparent overlay!
	pg.plugins.search = ""
	pg.bumpUI()
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_plugin_drawer.png", tt.Image())
}

func TestRedactionPreviewAndDiagnosticsMarkdownReport(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	collector := perf.NewCollector(64)
	collector.RecordFrame(6 * time.Millisecond)
	collector.RecordFrame(10 * time.Millisecond)
	collector.RecordFrame(14 * time.Millisecond)
	collector.RecordFrame(24 * time.Millisecond) // 1 jank (>16.7ms)
	collector.RecordFrame(55 * time.Millisecond) // 1 jank + 1 severe (>50ms)

	pg := NewPage(store, client, collector, Callbacks{})
	pg.SetTab(state.SettingsTabRedaction)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 1200)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Project-Orion")
	}, "redaction config hydration")

	// Run live redaction preview test box.
	if err := tt.Click("测试脱敏效果"); err != nil {
		t.Fatalf("click 测试脱敏效果: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("脱敏后输出") && tt.HasText("命中 3 处") && mock.callCount("POST /api/v1/browser/redaction/test") > 0
	}, "redaction preview output")

	// Toggle master redaction switch and confirm backend PUT.
	if err := tt.Click("启用隐私脱敏总开关"); err != nil {
		t.Fatalf("click 启用隐私脱敏总开关: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("PUT /api/v1/browser/redaction/config") > 0
	}, "PUT /api/v1/browser/redaction/config")

	// Switch to Diagnostics tab and verify perf metrics + Copy Markdown Report.
	pg.SetTab(state.SettingsTabDiagnostics)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("40.0%") && tt.HasText("自检评级: healthy") && tt.HasText("GET /api/v1/bootstrap")
	}, "diagnostics perf readout (2/5 = 40.0% jank + backend real telemetry & slow API)")

	if err := tt.Click("复制 Markdown 报告"); err != nil {
		t.Fatalf("click 复制 Markdown 报告: %v", err)
	}
	clip := tt.Clipboard()
	for _, needle := range []string{"# 星序性能与诊断报告", "Frame P50", "Frame P95", "Frame Max", "WorkingSet", "Go Heap", "Goroutines", "40.0%"} {
		if !strings.Contains(clip, needle) {
			t.Fatalf("expected copied Markdown report to contain %q; got:\n%s", needle, clip)
		}
	}
	assertCleanUI(t, tt)
}

func TestModelsSecretsShortcutsIntegrationsRTKAndNetworkActions(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	store.Update(func(st *state.State) { st.Connected = true })
	client := api.NewClientWithHTTP(mock.srv.URL, "tok", mock.srv.Client())
	pg := NewPage(store, client, perf.NewCollector(32), Callbacks{})

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		pg.View()
	}, 1240, 1280)
	t.Cleanup(tt.Close)

	// 1. Models: verify basic mode footer notice, expand Advanced, test provider connectivity.
	pg.SetTab(state.SettingsTabModels)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("OpenAI Primary") && tt.HasText("切换到高级配置")
	}, "models hydration in basic mode")
	if err := tt.Click("切换到高级配置"); err != nil {
		t.Fatalf("click 切换到高级配置: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("大内核 (astrorder-app)") && tt.HasText("LLM 网关与模型同步") && tt.HasText("浏览器自动任务引擎")
	}, "models advanced sections expanded")
	if err := tt.Click("测试供应商 OpenAI Primary"); err != nil {
		t.Fatalf("click 测试供应商 OpenAI Primary: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("连接正常 (42ms)")
	}, "provider connectivity test response")

	// 2. Secrets: test secret & open audit log.
	pg.SetTab(state.SettingsTabSecrets)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("ghp_••••9f2a")
	}, "secrets masked preview")
	if err := tt.Click("测试密钥 GitHub Token"); err != nil {
		t.Fatalf("click 测试密钥: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("密钥校验通过")
	}, "secret test response")
	if err := tt.Click("审计日志"); err != nil {
		t.Fatalf("click 审计日志: %v", err)
	}
	tt.Frame()
	if !tt.HasText("ReleaseBot") {
		t.Fatalf("expected audit log entry for ReleaseBot; texts=%v", tt.Texts())
	}

	// 3. Shortcuts: reset & save.
	pg.SetTab(state.SettingsTabShortcuts)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Alt+Space") && tt.HasText("Ctrl+Alt+R") && tt.HasText("F12")
	}, "shortcuts hydration")
	if err := tt.Click("保存快捷键"); err != nil {
		t.Fatalf("click 保存快捷键: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("PUT /api/v1/plugins/settings") > 0
	}, "shortcuts save")

	// 4. Integrations: test connection.
	pg.SetTab(state.SettingsTabIntegrations)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Linear") && tt.HasText("https://linear.app")
	}, "integrations hydration")
	if err := tt.Click("测试集成 Linear"); err != nil {
		t.Fatalf("click 测试集成 Linear: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Linear Workspace")
	}, "integration fetch-meta response")

	// 5. RTK: toggle agent hook.
	pg.SetTab(state.SettingsTabRTK)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("68.5%") && tt.HasText("codex")
	}, "rtk metrics hydration")
	if err := tt.Click("RTK 开关 codex"); err != nil {
		t.Fatalf("click RTK 开关 codex: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		mock.mu.Lock()
		en := mock.rtkCodexEnabled
		mock.mu.Unlock()
		return !en
	}, "RTK codex hook disabled via PUT")

	// 6. Network: save network config.
	pg.SetTab(state.SettingsTabNetwork)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("WebSocket 实时在线") && tt.HasText("会话已认证")
	}, "network hydration")
	if err := tt.Click("保存网络配置"); err != nil {
		t.Fatalf("click 保存网络配置: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/network/config") > 0
	}, "POST /api/v1/network/config")

	// 7. About: check updates & changelog markdown.
	store.OpenSettings(state.SettingsTabAbout)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return pg.ActiveTab() == state.SettingsTabAbout && tt.HasText("Astrorder v0.3.0 MyGo")
	}, "store.OpenSettings(about) sync and release notes hydration")
	if err := tt.Click("检查更新"); err != nil {
		t.Fatalf("click 检查更新: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/services/updates/check") > 0
	}, "POST /api/v1/services/updates/check")

	// 8. Connections: per-connection agents & SSH test.
	store.OpenSettings(state.SettingsTabConnections)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("GPU Node") && tt.HasText("antigravity") && tt.HasText("Ubuntu-24.04")
	}, "connections & environments hydration")
	if err := tt.Click("测试 SSH 10.0.0.2"); err != nil {
		t.Fatalf("click 测试 SSH 10.0.0.2: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("SSH 连通性测试通过")
	}, "SSH test response")

	// 9. Capability Center: verify targets, summary, 5 sub-tabs & footer status bar.
	store.OpenSettings(state.SettingsTabSkills)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("能力分发中心") && tt.HasText("会话管理") && tt.HasText("MCP 服务器") && tt.HasText("MCP 网关") && tt.HasText("复合插件") && tt.HasText("能力市场") && tt.HasText("本机 Workstation · 分发以目标文件回读核验为准")
	}, "capability center hydration")

	// 10. Secrets rotate form zero-exposure roundtrip.
	store.OpenSettings(state.SettingsTabSecrets)
	tt.Frame()
	if err := tt.Click("轮换密钥 GitHub Token"); err != nil {
		t.Fatalf("click 轮换密钥 GitHub Token: %v", err)
	}
	tt.Frame()
	if pg.secrets.formValue != "" {
		t.Fatalf("rotate form must start with empty secret value (zero-exposure), got %q", pg.secrets.formValue)
	}
	pg.secrets.formValue = "ghp_rotated_value_12345"
	if err := tt.Click("确认轮换保存"); err != nil {
		t.Fatalf("click 确认轮换保存: %v", err)
	}
	if pg.secrets.formValue != "" {
		t.Fatalf("rotate secret plaintext value must be cleared immediately after submit")
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("PATCH /api/v1/secrets/sec-1") > 0
	}, "PATCH /api/v1/secrets/sec-1")
	assertCleanUI(t, tt)
}

func TestOfflineLocalRedactionPreviewAndZeroPanics(t *testing.T) {
	ui.TakeTurn(t)
	store := state.NewStore()
	pg := NewPage(store, nil, nil, Callbacks{})
	pg.SetTab(state.SettingsTabRedaction)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1100, 1280)
	t.Cleanup(tt.Close)
	tt.Frame()

	if err := tt.Click("测试脱敏效果"); err != nil {
		t.Fatalf("offline click 测试脱敏效果: %v", err)
	}
	tt.Frame()
	if !tt.HasText("[EMAIL]") || !tt.HasText("[PHONE]") || !tt.HasText("[SECRET]") {
		t.Fatalf("expected offline local redaction preview to mask email/phone/secret; texts=%v", tt.Texts())
	}

	// Render every single tab completely offline (client == nil) to verify zero nil-deref panics.
	for _, spec := range AllTabs() {
		pg.SetTab(spec.ID)
		tt.Frame()
	}
	// Nil-receiver guard checks inside a window context.
	tt2 := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(true))
		var nilPage *Page
		nilPage.View()
		nilPage.ViewPluginsOnly()
		pg.ViewPluginsOnly()
	}, 1000, 760)
	t.Cleanup(tt2.Close)
	tt2.Frame()
	if !tt2.HasText("插件与扩展中心") {
		t.Fatalf("expected standalone plugins header offline")
	}
	assertCleanUI(t, tt)
	assertCleanUI(t, tt2)
}

const auditSnapshotDir = "/home/luwei/.gemini/antigravity-cli/brain/3585f94c-84bd-49ef-8cab-8ae9a602189d/snapshots"

func resolveAuditSnapshotDir(t *testing.T) string {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("ASTRORDER_SNAPSHOT_DIR"))
	if dir == "" {
		dir = auditSnapshotDir
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fallback := filepath.Join(t.TempDir(), "snapshots")
		if mkErr := os.MkdirAll(fallback, 0o755); mkErr != nil {
			t.Fatalf("mkdir fallback snapshot dir: %v", mkErr)
		}
		return fallback
	}
	// Verify directory is writable; fall back to t.TempDir() if read-only in sandbox.
	probe := filepath.Join(dir, ".write-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		fallback := filepath.Join(t.TempDir(), "snapshots")
		if mkErr := os.MkdirAll(fallback, 0o755); mkErr != nil {
			t.Fatalf("mkdir fallback snapshot dir: %v", mkErr)
		}
		return fallback
	}
	_ = os.Remove(probe)
	return dir
}

func writeAuditPNG(t *testing.T, dir, filename string, img *image.RGBA) {
	t.Helper()
	if img == nil {
		t.Fatalf("%s: Tester.Image() returned nil", filename)
	}
	outPath := filepath.Join(dir, filename)
	f, err := os.Create(outPath)
	if err != nil {
		t.Fatalf("create %s: %v", outPath, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", outPath, err)
	}
	t.Logf("captured visual audit snapshot: %s (%dx%d)", outPath, img.Bounds().Dx(), img.Bounds().Dy())
}

// TestAuditSettingsVisualSnapshots renders 1440x900 visual audit PNGs for:
// 1. audit_settings_general_advanced.png (常规与外观 + 高级配置 expanded in 236px left rail)
// 2. audit_settings_models.png (AI 供应商)
// 3. audit_settings_plugins.png (功能与插件)
// 4. audit_settings_connections.png (环境与 Agent 连接)
func TestAuditSettingsVisualSnapshots(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	store.SetDark(false)
	store.Update(func(st *state.State) {
		st.Connected = true
	})
	client := api.NewClientWithHTTP(mock.srv.URL, "audit-token", mock.srv.Client())
	collector := perf.NewCollector(64)
	collector.RecordFrame(7 * time.Millisecond)
	collector.RecordFrame(10 * time.Millisecond)

	pg := NewPage(store, client, collector, Callbacks{
		OnClose: func() {},
	})
	pg.SetSettingsMode(SettingsModeAdvanced)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1440, 900)
	t.Cleanup(tt.Close)

	snapDir := resolveAuditSnapshotDir(t)

	// 1. 常规与外观 (with 高级配置 expanded!)
	pg.SetTab(state.SettingsTabGeneral)
	pg.SetSettingsMode(SettingsModeAdvanced)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("常规与外观") && tt.HasText("高级与开发配置") && (tt.HasText("陆维") || mock.callCount("GET /api/v1/office/profile") > 0)
	}, "general snapshot hydration")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_general_advanced.png", tt.Image())

	// 2. AI 供应商
	pg.SetTab(state.SettingsTabModels)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("OpenAI Primary") && tt.HasText("默认通用模型")
	}, "models snapshot hydration")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_models.png", tt.Image())

	// 3. 功能与插件
	pg.SetTab(state.SettingsTabPlugins)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("Acme 看板") && tt.HasText("识海 · 个人认知中枢")
	}, "plugins snapshot hydration")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_plugins.png", tt.Image())

	// 4. 环境与 Agent 连接
	pg.SetTab(state.SettingsTabConnections)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("本机 Workstation") && tt.HasText("GPU Node") && tt.HasText("antigravity")
	}, "connections snapshot hydration")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_connections.png", tt.Image())

	// 5. 能力中心 (1:1 CapabilitiesSettingsCard.tsx 3-column workbench)
	pg.SetTab(state.SettingsTabSkills)
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("能力分发中心") && tt.HasText("会话管理") && tt.HasText("SKILL.md 规范与定义") && tt.HasText("本机 Workstation · 分发以目标文件回读核验为准")
	}, "capabilities center snapshot hydration")
	tt.Frame()
	tt.Frame()
	writeAuditPNG(t, snapDir, "audit_settings_capabilities.png", tt.Image())
}

func TestCapabilitiesCenterFullWorkflow(t *testing.T) {
	ui.TakeTurn(t)
	mock := newMockSettingsServer(t)
	store := state.NewStore()
	client := api.NewClientWithHTTP(mock.srv.URL, "cap-token", mock.srv.Client())
	pg := NewPage(store, client, perf.NewCollector(32), Callbacks{})
	pg.SetTab(state.SettingsTabSkills)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1440, 900)
	t.Cleanup(tt.Close)

	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("GET /api/v1/capabilities/targets") > 0 &&
			mock.callCount("GET /api/v1/capabilities/summary") > 0 &&
			tt.HasText("能力分发中心") &&
			tt.HasText("会话管理") &&
			tt.HasText("本机 Workstation · 分发以目标文件回读核验为准")
	}, "initial capabilities center hydration")

	// 1. Switch target environment -> triggers fresh summary fetch for WSL Ubuntu.
	beforeSummary := mock.callCount("GET /api/v1/capabilities/summary")
	if err := tt.Click("切换目标环境 WSL Ubuntu"); err != nil {
		t.Fatalf("click target WSL Ubuntu: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("GET /api/v1/capabilities/summary") > beforeSummary &&
			tt.HasText("WSL Ubuntu · 分发以目标文件回读核验为准")
	}, "switch target to WSL Ubuntu")

	// Switch back to local.
	if err := tt.Click("切换目标环境 本机 Workstation"); err != nil {
		t.Fatalf("click target local: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("本机 Workstation · 分发以目标文件回读核验为准")
	}, "switch back to local")

	// 2. Filter skills by Agent view, install status, and category.
	if err := tt.Click("Agent 视点 Codex"); err != nil {
		t.Fatalf("click Agent 视点 Codex: %v", err)
	}
	tt.Frame()
	if !tt.HasText("安装状态 · Codex") {
		t.Fatalf("expected left filter rail to reflect Codex agent view; texts=%v", tt.Texts())
	}
	if err := tt.Click("Agent 视点 全部 Agent"); err != nil {
		t.Fatalf("click Agent 视点 全部 Agent: %v", err)
	}
	tt.Frame()

	if err := tt.Click("星序技能"); err != nil {
		t.Fatalf("click 星序技能: %v", err)
	}
	tt.Frame()
	if !tt.HasText("会话管理") || !tt.HasText("Swarm 协同") {
		t.Fatalf("expected Astrorder skills under 星序技能 filter; texts=%v", tt.Texts())
	}
	if err := tt.Click("未安装"); err != nil {
		t.Fatalf("click 未安装: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Swarm 协同") {
		t.Fatalf("expected uninstalled Swarm 协同 under 未安装 filter; texts=%v", tt.Texts())
	}
	if err := tt.Click("全部状态"); err != nil {
		t.Fatalf("click 全部状态: %v", err)
	}
	if err := tt.Click("全部技能"); err != nil {
		t.Fatalf("click 全部技能: %v", err)
	}
	tt.Frame()

	// 3. Select a skill card and inspect both SKILL.md & 安装分布与来源 inspector tabs.
	if err := tt.Click("查看技能 浏览器控制"); err != nil {
		t.Fatalf("click 查看技能 浏览器控制: %v", err)
	}
	tt.Frame()
	if !tt.HasText("模块标识: astrorder-browser") {
		t.Fatalf("expected right inspector to display astrorder-browser; texts=%v", tt.Texts())
	}
	if err := tt.Click("安装分布与来源"); err != nil {
		t.Fatalf("click 安装分布与来源: %v", err)
	}
	tt.Frame()
	if !tt.HasText("节点「本机 Workstation」各 Agent 安装详情") {
		t.Fatalf("expected install distribution tab in inspector; texts=%v", tt.Texts())
	}
	if err := tt.Click("SKILL.md 规范与定义"); err != nil {
		t.Fatalf("click SKILL.md 规范与定义: %v", err)
	}
	tt.Frame()

	// 4. Multi-select checkboxes -> Batch Dispatch Bar -> Dispatch Matrix Modal -> Submit job -> Jobs Drawer.
	if err := tt.Click("选择技能 会话管理"); err != nil {
		t.Fatalf("check 会话管理: %v", err)
	}
	if err := tt.Click("选择技能 Swarm 协同"); err != nil {
		t.Fatalf("check Swarm 协同: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已勾选 2 个技能") || !tt.HasText("批量分发 (2)") {
		t.Fatalf("expected batch dispatch bar for 2 checked skills; texts=%v", tt.Texts())
	}
	if err := tt.Click("批量分发 (2)"); err != nil {
		t.Fatalf("click 批量分发 (2): %v", err)
	}
	tt.Frame()
	if !tt.HasText("批量分发矩阵（2 项能力）") {
		t.Fatalf("expected batch dispatch matrix modal open; texts=%v", tt.Texts())
	}
	if err := tt.Click("分发目标 本机 Workstation Hermes"); err != nil {
		t.Fatalf("select dispatch target cell: %v", err)
	}
	tt.Frame()
	if err := tt.Click("分发到目标环境"); err != nil {
		t.Fatalf("submit batch dispatch: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/capabilities/dispatch/jobs") > 0
	}, "POST /api/v1/capabilities/dispatch/jobs")

	if err := tt.Click("后台分发任务"); err != nil {
		t.Fatalf("open dispatch jobs drawer: %v", err)
	}
	tt.Frame()
	if !tt.HasText("后台分发任务队列") || !tt.HasText("回读核验一致") {
		t.Fatalf("expected dispatch jobs drawer with verified report; texts=%v", tt.Texts())
	}
	if err := tt.Click("关闭 后台分发任务队列"); err != nil {
		t.Fatalf("close dispatch jobs drawer: %v", err)
	}
	tt.Frame()

	// 5. Sub-Tab 2: MCP 服务器 (ping + toggle + edit modal)
	if err := tt.Click("MCP 服务器"); err != nil {
		t.Fatalf("click MCP 服务器 sub-tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("MCP 服务器管理") || !tt.HasText("stitch") || !tt.HasText("magpie-image") || !tt.HasText("filesystem") {
		t.Fatalf("expected MCP server cards; texts=%v", tt.Texts())
	}
	if err := tt.Click("探活测试 stitch"); err != nil {
		t.Fatalf("click 探活测试 stitch: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("HTTP 200 (38ms)")
	}, "MCP ping result")
	if err := tt.Click("切换 MCP 服务 stitch"); err != nil {
		t.Fatalf("toggle stitch MCP: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/capabilities/mcp/update") > 0
	}, "POST /api/v1/capabilities/mcp/update")

	// 6. Sub-Tab 3: MCP 网关 (account hot-switch, probe, snippets modal, logs drawer)
	if err := tt.Click("MCP 网关"); err != nil {
		t.Fatalf("click MCP 网关 sub-tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("星序 MCP 网关") || !tt.HasText("Google Stitch") || !tt.HasText("个人主号") || !tt.HasText("团队备用号") {
		t.Fatalf("expected MCP Gateway banner & multi-account service card; texts=%v", tt.Texts())
	}
	if err := tt.Click("切换到账号 团队备用号"); err != nil {
		t.Fatalf("switch gateway account: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/mcp-gateway/services/gw-stitch/switch-account") > 0
	}, "gateway switch account")
	if err := tt.Click("连通测试 Google Stitch"); err != nil {
		t.Fatalf("probe gateway service: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("MCP 握手成功")
	}, "gateway probe response")
	if err := tt.Click("配置片段 Google Stitch"); err != nil {
		t.Fatalf("open snippets modal: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("客户端配置片段 · Google Stitch") && tt.HasText("agw_live_token_1234")
	}, "gateway token snippets modal")
	if err := tt.Click("关闭 客户端配置片段 · Google Stitch"); err != nil {
		t.Fatalf("close snippets modal: %v", err)
	}
	tt.Frame()

	// 7. Sub-Tab 4: 复合插件 (toggle enabled)
	if err := tt.Click("复合插件"); err != nil {
		t.Fatalf("click 复合插件 sub-tab: %v", err)
	}
	tt.Frame()
	if !tt.HasText("复合插件包 (Plugins)") || !tt.HasText("code-review-kit") || !tt.HasText("Skill: pr-audit") {
		t.Fatalf("expected composite plugin cards; texts=%v", tt.Texts())
	}
	if err := tt.Click("切换插件 code-review-kit"); err != nil {
		t.Fatalf("toggle code-review-kit plugin: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/capabilities/plugins/update") > 0
	}, "POST /api/v1/capabilities/plugins/update")

	// 8. Sub-Tab 5: 能力市场 (subscribed marketplaces + pull sync + global market search)
	if err := tt.Click("能力市场"); err != nil {
		t.Fatalf("click 能力市场 sub-tab: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return tt.HasText("已接入的能力订阅源 (Marketplaces)") && tt.HasText("team-skills") && tt.HasText("react-hooks-pro")
	}, "marketplaces hydration & initial search")
	if err := tt.Click("同步市场源 team-skills"); err != nil {
		t.Fatalf("pull team-skills marketplace: %v", err)
	}
	waitUntil(t, tt, 2*time.Second, func() bool {
		return mock.callCount("POST /api/v1/capabilities/marketplaces/update") > 0
	}, "POST /api/v1/capabilities/marketplaces/update")
	assertCleanUI(t, tt)
}

func TestSettingsWindowScopedFloatingToastsZeroLayoutShift(t *testing.T) {
	ui.TakeTurn(t)
	store := state.NewStore()
	pg := NewPage(store, nil, perf.NewCollector(16), Callbacks{})

	// 1. Standalone Settings window routes toasts to ToastWindowSettings only (never Main window),
	//    and renders zero in-flow notice/error banners.
	ttStandalone := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.ViewStandalone(nil)
	}, 1200, 800)
	t.Cleanup(ttStandalone.Close)
	ttStandalone.Frame()

	pg.setTabStatus(state.SettingsTabGeneral, "", "独立设置窗口提示")
	ttStandalone.Frame()

	if ttStandalone.HasText("独立设置窗口提示") {
		t.Fatalf("expected zero in-flow notice banner in Settings page; texts=%v", ttStandalone.Texts())
	}
	var allToasts []state.Toast
	store.Read(func(st *state.State) {
		allToasts = append([]state.Toast(nil), st.Toasts...)
	})
	settingsToasts := state.FilterToastsForWindow(allToasts, state.ToastWindowSettings)
	mainToasts := state.FilterToastsForWindow(allToasts, state.ToastWindowMain)
	if len(settingsToasts) != 1 || settingsToasts[0].Message != "独立设置窗口提示" {
		t.Fatalf("expected 1 settings-window toast, got %+v", settingsToasts)
	}
	if len(mainToasts) != 0 {
		t.Fatalf("expected 0 main-window toasts from ViewStandalone, got %+v", mainToasts)
	}

	// 2. Embedded modal View routes toasts to ToastWindowMain only.
	ttMain := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		pg.View()
	}, 1200, 800)
	t.Cleanup(ttMain.Close)
	ttMain.Frame()

	pg.setTabStatus(state.SettingsTabSkills, "主窗口错误提示", "")
	ttMain.Frame()
	if ttMain.HasText("主窗口错误提示") {
		t.Fatalf("expected zero in-flow error banner in Settings page; texts=%v", ttMain.Texts())
	}
	store.Read(func(st *state.State) {
		allToasts = append([]state.Toast(nil), st.Toasts...)
	})
	mainToasts = state.FilterToastsForWindow(allToasts, state.ToastWindowMain)
	if len(mainToasts) != 1 || mainToasts[0].Message != "主窗口错误提示" || mainToasts[0].Kind != state.ToastError {
		t.Fatalf("expected 1 main-window error toast, got %+v", mainToasts)
	}
}
