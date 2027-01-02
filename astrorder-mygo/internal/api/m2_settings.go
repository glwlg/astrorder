package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// --- 13-Tab Settings Types (verified against app-server-go/internal/{settingsapi,office,officepersona,aiprovider,secrets,browser,integrations,pluginhost,telemetry,updater,connections,capabilities,toolchain}) ---

// OfficePersonaProfile matches GET/PUT /api/v1/office/profile.
type OfficePersonaProfile struct {
	DisplayName     string `json:"display_name"`
	Role            string `json:"role"`
	Department      string `json:"department"`
	DefaultAudience string `json:"default_audience"`
	WritingStyle    string `json:"writing_style"` // concise_exec | formal_doc | friendly_sync | client_facing
	ToneRules       string `json:"tone_rules"`
	Glossary        string `json:"glossary"`
	AvoidWords      string `json:"avoid_words"`
	AutoInjectChat  bool   `json:"auto_inject_chat"`
}

// OfficeCommandCenterSettings matches GET/PUT /api/v1/office/routing.
type OfficeCommandCenterSettings struct {
	Enabled        bool   `json:"enabled"`
	SessionKey     string `json:"session_key"`
	Silent         bool   `json:"silent"`
	OAOnly         bool   `json:"oa_only"`
	PromptTemplate string `json:"prompt_template,omitempty"`
}

// ProjectGovernanceConfig matches GET/PUT /api/v1/office/governance.
type ProjectGovernanceConfig struct {
	Enabled                bool           `json:"enabled,omitempty"`
	SensitivityRules       []string       `json:"sensitivity_rules,omitempty"`
	SelfHostedModels       []string       `json:"self_hosted_models,omitempty"`
	RequireDesensitization bool           `json:"require_desensitization,omitempty"`
	Extra                  map[string]any `json:"-"`
}

// AIProviderPublic matches PublicProvider in GET /api/v1/services/providers.
type AIProviderPublic struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Protocol            string            `json:"protocol"` // openai | gemini | agent
	Vendor              string            `json:"vendor,omitempty"`
	BaseURL             string            `json:"base_url"`
	APIKeySet           bool              `json:"api_key_set"`
	MaskedKey           string            `json:"masked_key,omitempty"`
	AgentID             string            `json:"agent_id,omitempty"`
	AgentKind           string            `json:"agent_kind,omitempty"`
	Models              []string          `json:"models"`
	Enabled             bool              `json:"enabled"`
	SensitiveSafe       bool              `json:"sensitive_safe"`
	ManagementURL       string            `json:"management_url,omitempty"`
	ManagementKeySet    bool              `json:"management_key_set,omitempty"`
	MaskedManagementKey string            `json:"masked_management_key,omitempty"`
	StatisticsURL       string            `json:"statistics_url,omitempty"`
	TargetOverrides     map[string]string `json:"target_overrides,omitempty"`
}

// AIProvidersConfig matches GET /api/v1/services/providers.
type AIProvidersConfig struct {
	Providers                      []AIProviderPublic `json:"providers"`
	DefaultProviderID              string             `json:"default_provider_id"`
	DefaultModel                   string             `json:"default_model"`
	DefaultReasoning               string             `json:"default_reasoning"`
	EffectiveConfigured            bool               `json:"effective_configured"`
	EffectiveModel                 string             `json:"effective_model,omitempty"`
	EffectiveProviderName          string             `json:"effective_provider_name,omitempty"`
	EmbeddingProviderID            string             `json:"embedding_provider_id,omitempty"`
	EmbeddingModel                 string             `json:"embedding_model,omitempty"`
	EffectiveEmbeddingConfigured   bool               `json:"effective_embedding_configured"`
	EffectiveEmbeddingModel        string             `json:"effective_embedding_model,omitempty"`
	EffectiveEmbeddingProviderName string             `json:"effective_embedding_provider_name,omitempty"`
}

// AIProviderPatch matches POST /api/v1/services/providers.
type AIProviderPatch struct {
	ID                 string            `json:"id,omitempty"`
	Name               string            `json:"name"`
	Protocol           string            `json:"protocol"`
	Vendor             string            `json:"vendor,omitempty"`
	BaseURL            string            `json:"base_url"`
	APIKey             *string           `json:"api_key,omitempty"`
	ClearAPIKey        bool              `json:"clear_api_key,omitempty"`
	AgentID            string            `json:"agent_id,omitempty"`
	AgentKind          string            `json:"agent_kind,omitempty"`
	Models             []string          `json:"models,omitempty"`
	Enabled            *bool             `json:"enabled,omitempty"`
	SensitiveSafe      *bool             `json:"sensitive_safe,omitempty"`
	ManagementURL      string            `json:"management_url,omitempty"`
	ManagementKey      *string           `json:"management_key,omitempty"`
	ClearManagementKey bool              `json:"clear_management_key,omitempty"`
	StatisticsURL      string            `json:"statistics_url,omitempty"`
	TargetOverrides    map[string]string `json:"target_overrides,omitempty"`
	SetAsDefault       bool              `json:"set_as_default,omitempty"`
	DefaultModel       string            `json:"default_model,omitempty"`
}

// HelperLLMConfig matches GET/POST /api/v1/services/llm/config.
type HelperLLMConfig struct {
	Configured bool   `json:"configured,omitempty"`
	MaskedKey  string `json:"masked_key,omitempty"`
	BaseURL    string `json:"base_url"`
	APIKey     string `json:"api_key,omitempty"`
	Model      string `json:"model"`
	Reasoning  string `json:"reasoning"`
}

// KernelServiceStatus matches GET /api/v1/services/kernels/status.
type KernelServiceStatus struct {
	App        map[string]any `json:"app,omitempty"`
	Daemon     map[string]any `json:"daemon,omitempty"`
	Operations map[string]any `json:"operations,omitempty"`
	Raw        map[string]any `json:"-"`
}

// SecretFieldMeta matches SecretFieldMeta in GET /api/v1/secrets.
type SecretFieldMeta struct {
	Key           string `json:"key"`
	Label         string `json:"label,omitempty"`
	Sensitive     bool   `json:"sensitive"`
	EnvName       string `json:"env_name,omitempty"`
	PublicValue   string `json:"public_value,omitempty"`
	MaskedPreview string `json:"masked_preview,omitempty"`
	HasValue      bool   `json:"has_value"`
}

// SecretTokenExchange matches TokenExchangeConfig in Secret Vault.
type SecretTokenExchange struct {
	URL           string            `json:"url"`
	Method        string            `json:"method,omitempty"`
	ContentType   string            `json:"content_type,omitempty"`
	Headers       map[string]string `json:"headers,omitempty"`
	BodyTemplate  string            `json:"body_template,omitempty"`
	TokenPath     string            `json:"token_path,omitempty"`
	ExpiresInPath string            `json:"expires_in_path,omitempty"`
	InjectIn      string            `json:"inject_in,omitempty"`
	InjectName    string            `json:"inject_name,omitempty"`
}

// SecretBoundBot matches BoundBotRef inside SecretView.
type SecretBoundBot struct {
	BotID        string `json:"bot_id"`
	BotName      string `json:"bot_name"`
	BotSlug      string `json:"bot_slug"`
	Alias        string `json:"alias"`
	AllowEnvExec bool   `json:"allow_env_exec,omitempty"`
}

// SecretView matches items returned by GET /api/v1/secrets.
type SecretView struct {
	ID            string               `json:"id"`
	Slug          string               `json:"slug"`
	Name          string               `json:"name"`
	ProviderID    string               `json:"provider_id,omitempty"`
	Description   string               `json:"description,omitempty"`
	Enabled       bool                 `json:"enabled"`
	AllowedHosts  []string             `json:"allowed_hosts"`
	Fields        []SecretFieldMeta    `json:"fields"`
	TokenExchange *SecretTokenExchange `json:"token_exchange,omitempty"`
	CreatedAt     string               `json:"created_at"`
	UpdatedAt     string               `json:"updated_at"`
	LastUsedAt    string               `json:"last_used_at,omitempty"`
	BoundBots     []SecretBoundBot     `json:"bound_bots,omitempty"`
}

// SecretProviderSpec matches providers returned by GET /api/v1/secrets.
type SecretProviderSpec struct {
	ID                  string   `json:"id"`
	PluginID            string   `json:"plugin_id"`
	PluginName          string   `json:"plugin_name"`
	Name                string   `json:"name"`
	Description         string   `json:"description,omitempty"`
	Icon                string   `json:"icon,omitempty"`
	DefaultSlug         string   `json:"default_slug,omitempty"`
	DefaultAllowedHosts []string `json:"default_allowed_hosts,omitempty"`
	UsageExamples       string   `json:"usage_examples,omitempty"`
}

// SecretsListResponse matches GET /api/v1/secrets.
type SecretsListResponse struct {
	Items     []SecretView         `json:"items"`
	Providers []SecretProviderSpec `json:"providers,omitempty"`
}

// SecretFieldInput is sent when creating or updating a secret field.
type SecretFieldInput struct {
	Key       string  `json:"key"`
	Label     string  `json:"label,omitempty"`
	Sensitive bool    `json:"sensitive"`
	EnvName   string  `json:"env_name,omitempty"`
	Value     *string `json:"value,omitempty"`
	Clear     bool    `json:"clear,omitempty"`
}

// CreateSecretRequest matches POST /api/v1/secrets.
type CreateSecretRequest struct {
	Name          string               `json:"name"`
	Slug          string               `json:"slug,omitempty"`
	ProviderID    string               `json:"provider_id,omitempty"`
	Description   string               `json:"description,omitempty"`
	Enabled       *bool                `json:"enabled,omitempty"`
	AllowedHosts  []string             `json:"allowed_hosts,omitempty"`
	Fields        []SecretFieldInput   `json:"fields"`
	TokenExchange *SecretTokenExchange `json:"token_exchange,omitempty"`
}

// UpdateSecretRequest matches PATCH /api/v1/secrets/{id}.
type UpdateSecretRequest struct {
	Name               *string              `json:"name,omitempty"`
	Slug               *string              `json:"slug,omitempty"`
	ProviderID         *string              `json:"provider_id,omitempty"`
	Description        *string              `json:"description,omitempty"`
	Enabled            *bool                `json:"enabled,omitempty"`
	AllowedHosts       *[]string            `json:"allowed_hosts,omitempty"`
	Fields             *[]SecretFieldInput  `json:"fields,omitempty"`
	TokenExchange      *SecretTokenExchange `json:"token_exchange,omitempty"`
	ClearTokenExchange bool                 `json:"clear_token_exchange,omitempty"`
}

// SecretAuditRecord matches GET /api/v1/secrets/audit items.
type SecretAuditRecord struct {
	ID         string `json:"id"`
	Timestamp  string `json:"timestamp"`
	SecretID   string `json:"secret_id,omitempty"`
	SecretName string `json:"secret_name,omitempty"`
	Alias      string `json:"alias,omitempty"`
	Action     string `json:"action"`
	BotID      string `json:"bot_id,omitempty"`
	BotName    string `json:"bot_name,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
	Target     string `json:"target,omitempty"`
	Allowed    bool   `json:"allowed"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
}

// RedactionBuiltinRules matches BuiltinRules inside GET/PUT /api/v1/browser/redaction/config.
type RedactionBuiltinRules struct {
	PasswordInputs   bool `json:"password_inputs"`
	SecretsAndTokens bool `json:"secrets_and_tokens"`
	VaultSecrets     bool `json:"vault_secrets"`
	Phone            bool `json:"phone"`
	IDCard           bool `json:"id_card"`
	BankCard         bool `json:"bank_card"`
	Email            bool `json:"email"`
	PrivateIP        bool `json:"private_ip"`
}

// RedactionCustomTerm represents a custom redaction term or regex.
type RedactionCustomTerm struct {
	ID            string `json:"id"`
	Pattern       string `json:"pattern"`
	Category      string `json:"category"` // company | project | person | domain | custom
	Label         string `json:"label,omitempty"`
	IsRegex       bool   `json:"is_regex"`
	CaseSensitive bool   `json:"case_sensitive"`
	Enabled       bool   `json:"enabled"`
	Note          string `json:"note,omitempty"`
}

// RedactionSiteRule defines per-host browser redaction rules.
type RedactionSiteRule struct {
	ID           string   `json:"id"`
	HostPattern  string   `json:"host_pattern"`
	Selectors    []string `json:"selectors"`
	FullPageMask bool     `json:"full_page_mask"`
	Disabled     bool     `json:"disabled"`
	Enabled      bool     `json:"enabled"`
	Note         string   `json:"note,omitempty"`
}

// BrowserRedactionConfig matches GET/PUT /api/v1/browser/redaction/config.
type BrowserRedactionConfig struct {
	ConfigVersion int                   `json:"config_version,omitempty"`
	Enabled       bool                  `json:"enabled"`
	Scope         string                `json:"scope"`       // model_only | all
	RenderMode    string                `json:"render_mode"` // inline | label | mask
	ShowBanner    bool                  `json:"show_banner"`
	BuiltinRules  RedactionBuiltinRules `json:"builtin_rules"`
	CustomTerms   []RedactionCustomTerm `json:"custom_terms"`
	SiteRules     []RedactionSiteRule   `json:"site_rules"`
	UpdatedAt     string                `json:"updated_at,omitempty"`
}

// BrowserRedactionTestResult matches POST /api/v1/browser/redaction/test.
type BrowserRedactionTestResult struct {
	Original   string           `json:"original,omitempty"`
	Redacted   string           `json:"redacted"`
	Changed    bool             `json:"changed"`
	HitCount   int              `json:"hit_count,omitempty"`
	Matches    []map[string]any `json:"matches,omitempty"`
	ByCategory map[string]int   `json:"by_category,omitempty"`
}

// IntegrationItem matches GET/POST/PUT /api/v1/integrations items.
type IntegrationItem struct {
	ID            string `json:"id,omitempty"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	IconType      string `json:"icon_type,omitempty"`
	IconValue     string `json:"icon_value,omitempty"`
	AutoIconValue string `json:"auto_icon_value,omitempty"`
	OpenMode      string `json:"open_mode,omitempty"` // embed | external
	Visible       bool   `json:"visible"`
	Order         int    `json:"order,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
}

// ShortcutActionSpec describes one keyboard shortcut binding.
type ShortcutActionSpec struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Group       string `json:"group"`
	DefaultKey  string `json:"default_key"`
	Binding     string `json:"binding"`
	Description string `json:"description"`
}

// DefaultShortcuts returns the canonical 15 Astrorder shortcut actions matching frontend/src/features/shortcuts/shortcuts.ts.
func DefaultShortcuts() []ShortcutActionSpec {
	return []ShortcutActionSpec{
		{ID: "refresh", Label: "刷新页面", Group: "通用", DefaultKey: "Ctrl+R", Binding: "Ctrl+R", Description: "重新加载当前页面。"},
		{ID: "settings", Label: "打开设置", Group: "通用", DefaultKey: "Ctrl+,", Binding: "Ctrl+,", Description: "打开设置窗口。"},
		{ID: "sidebar", Label: "展开或收起左侧栏", Group: "通用", DefaultKey: "Ctrl+B", Binding: "Ctrl+B", Description: "切换左侧会话列表的固定展开或贴边收起状态。"},
		{ID: "startMeetingRecording", Label: "开始会议录音", Group: "通用", DefaultKey: "Ctrl+Alt+R", Binding: "Ctrl+Alt+R", Description: "随时一键发起会议录音。"},
		{ID: "chat", Label: "前往会话", Group: "导航", DefaultKey: "Ctrl+Alt+1", Binding: "Ctrl+Alt+1", Description: "打开会话工作台。"},
		{ID: "monitor", Label: "前往矩阵", Group: "导航", DefaultKey: "Ctrl+Alt+2", Binding: "Ctrl+Alt+2", Description: "打开矩阵监控。"},
		{ID: "quickOpen", Label: "快速打开文件", Group: "当前会话", DefaultKey: "Ctrl+P", Binding: "Ctrl+P", Description: "搜索当前工作区中的文件。"},
		{ID: "fileTree", Label: "打开文件树", Group: "当前会话", DefaultKey: "Ctrl+Shift+E", Binding: "Ctrl+Shift+E", Description: "显示当前工作区的文件树。"},
		{ID: "terminal", Label: "打开终端", Group: "当前会话", DefaultKey: "Ctrl+`", Binding: "Ctrl+`", Description: "打开当前会话的内置终端。"},
		{ID: "browser", Label: "打开浏览器", Group: "当前会话", DefaultKey: "Ctrl+T", Binding: "Ctrl+T", Description: "打开内置浏览器。"},
		{ID: "sideChat", Label: "打开侧边聊天", Group: "当前会话", DefaultKey: "Ctrl+Alt+S", Binding: "Ctrl+Alt+S", Description: "在侧边栏打开当前会话。"},
		{ID: "blackboard", Label: "打开黑板", Group: "当前会话", DefaultKey: "Ctrl+Alt+B", Binding: "Ctrl+Alt+B", Description: "显示当前会话黑板。"},
		{ID: "memory", Label: "打开知识记忆", Group: "当前会话", DefaultKey: "Ctrl+Alt+M", Binding: "Ctrl+Alt+M", Description: "显示当前会话的知识记忆。"},
		{ID: "agentGraph", Label: "打开决策与轨迹", Group: "当前会话", DefaultKey: "Ctrl+Alt+G", Binding: "Ctrl+Alt+G", Description: "显示当前会话的任务轨迹与决策中枢。"},
		{ID: "sidecar", Label: "展开或收起右侧栏", Group: "当前会话", DefaultKey: "Ctrl+Shift+B", Binding: "Ctrl+Shift+B", Description: "切换右侧文档与工具工作区的显示状态。"},
	}
}

// --- Plugins & Extensions Types (verified against app-server-go/internal/pluginhost & frontend/src/api/extensions.ts) ---

// PluginPageContribution describes a dynamic page contributed by an extension.
type PluginPageContribution struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Path             string `json:"path,omitempty"`
	MobilePath       string `json:"mobile_path,omitempty"`
	Icon             string `json:"icon,omitempty"`
	Category         string `json:"category,omitempty"`
	BadgeLabel       string `json:"badge_label,omitempty"`
	Order            int    `json:"order,omitempty"`
	HideInOfficeMode bool   `json:"hide_in_office_mode,omitempty"`
}

// PluginViewerContribution describes a document/heavy file viewer contributed by an extension.
type PluginViewerContribution struct {
	ID                   string   `json:"id"`
	Title                string   `json:"title"`
	Description          string   `json:"description,omitempty"`
	Extensions           []string `json:"extensions,omitempty"`
	MimeTypes            []string `json:"mime_types,omitempty"`
	BadgeLabel           string   `json:"badge_label,omitempty"`
	TabColor             string   `json:"tab_color,omitempty"`
	Category             string   `json:"category,omitempty"`
	Icon                 string   `json:"icon,omitempty"`
	Priority             int      `json:"priority,omitempty"`
	UIEntry              string   `json:"ui_entry,omitempty"`
	ReadOnly             bool     `json:"read_only,omitempty"`
	DefaultForExtensions bool     `json:"default_for_extensions,omitempty"`
}

// PluginSidecarPanelContribution describes a Sidecar tab contributed by an extension.
type PluginSidecarPanelContribution struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	BadgeLabel string `json:"badge_label,omitempty"`
	TabColor   string `json:"tab_color,omitempty"`
	MediaType  string `json:"media_type,omitempty"`
	UIEntry    string `json:"ui_entry,omitempty"`
	Icon       string `json:"icon,omitempty"`
}

// PluginMCPServerContribution mirrors pluginhost.MCPServerContribution.
type PluginMCPServerContribution struct {
	Slug          string            `json:"slug"`
	DisplayName   string            `json:"display_name,omitempty"`
	Description   string            `json:"description,omitempty"`
	URL           string            `json:"url"`
	Headers       map[string]string `json:"headers,omitempty"`
	StaticHeaders map[string]string `json:"static_headers,omitempty"`
	RequireAuth   *bool             `json:"require_auth,omitempty"`
	AutoDispatch  *bool             `json:"auto_dispatch,omitempty"`
	Agents        []string          `json:"agents,omitempty"`
}

// PluginContributesSpec aggregates manifest contributions for a plugin.
type PluginContributesSpec struct {
	Pages         []PluginPageContribution         `json:"pages,omitempty"`
	Viewers       []PluginViewerContribution       `json:"viewers,omitempty"`
	SidecarPanels []PluginSidecarPanelContribution `json:"sidecar_panels,omitempty"`
	MCPServers    []PluginMCPServerContribution    `json:"mcp_servers,omitempty"`
	AgentSkills   []string                         `json:"agent_skills,omitempty"`
}

// PluginFrontendSpec describes the frontend rendering mode of an extension.
type PluginFrontendSpec struct {
	Mode       string   `json:"mode,omitempty"` // esm | iframe | builtin
	Entry      string   `json:"entry,omitempty"`
	Styles     []string `json:"styles,omitempty"`
	SDKVersion string   `json:"sdk_version,omitempty"`
}

// PluginSettingOption represents one choice for a "select" plugin setting field.
type PluginSettingOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// PluginSettingField defines one declarative setting field for settings.mode == "schema".
type PluginSettingField struct {
	Key          string                `json:"key"`
	Label        string                `json:"label"`
	Description  string                `json:"description,omitempty"`
	Type         string                `json:"type"` // string | secret | boolean | number | select
	Required     bool                  `json:"required,omitempty"`
	Placeholder  string                `json:"placeholder,omitempty"`
	DefaultValue any                   `json:"default_value,omitempty"`
	Options      []PluginSettingOption `json:"options,omitempty"`
	Min          *float64              `json:"min,omitempty"`
	Max          *float64              `json:"max,omitempty"`
	Step         *float64              `json:"step,omitempty"`
}

// PluginSettingsSpec describes how a plugin's settings are rendered and persisted.
type PluginSettingsSpec struct {
	Mode         string               `json:"mode"` // none | schema | custom_ui
	Schema       []PluginSettingField `json:"schema,omitempty"`
	UIEntry      string               `json:"ui_entry,omitempty"`
	TestEndpoint string               `json:"test_endpoint,omitempty"`
}

// ExtensionTestResult matches POST /api/v1/ext/{id}/{test_endpoint}.
type ExtensionTestResult struct {
	OK      *bool  `json:"ok,omitempty"`
	Message string `json:"message,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// PluginSummary matches PluginView returned by GET /api/v1/extensions.
type PluginSummary struct {
	ID                 string                 `json:"id"`
	Name               string                 `json:"name"`
	Version            string                 `json:"version"`
	Category           string                 `json:"category"`
	Description        string                 `json:"description,omitempty"`
	Author             string                 `json:"author,omitempty"`
	Homepage           string                 `json:"homepage,omitempty"`
	Icon               string                 `json:"icon,omitempty"`
	Source             string                 `json:"source"` // builtin | official | external
	Enabled            bool                   `json:"enabled"`
	Permissions        []string               `json:"permissions,omitempty"`
	GrantedPermissions []string               `json:"granted_permissions,omitempty"`
	PendingPermissions []string               `json:"pending_permissions,omitempty"`
	PermissionsGranted bool                   `json:"permissions_granted,omitempty"`
	RuntimeState       string                 `json:"runtime_state"` // builtin | ready | stopped | starting | error
	RuntimeError       string                 `json:"runtime_error,omitempty"`
	BackendType        string                 `json:"backend_type"` // builtin | process | http | none
	Frontend           *PluginFrontendSpec    `json:"frontend,omitempty"`
	ContentDigest      string                 `json:"content_digest,omitempty"`
	SignatureVerified  bool                   `json:"signature_verified,omitempty"`
	DefaultEnabled     *bool                  `json:"default_enabled,omitempty"`
	DependsOn          []string               `json:"depends_on,omitempty"`
	Settings           *PluginSettingsSpec    `json:"settings,omitempty"`
	Contributes        *PluginContributesSpec `json:"contributes,omitempty"`
	UIBaseURL          string                 `json:"ui_base_url,omitempty"`
	ESMBaseURL         string                 `json:"esm_base_url,omitempty"`
	APIBaseURL         string                 `json:"api_base_url,omitempty"`
}

// SetExtensionEnabledResult matches POST /api/v1/extensions/{id}/enable (including HTTP 409 permission grant prompts).
type SetExtensionEnabledResult struct {
	Item                    *PluginSummary `json:"item,omitempty"`
	RequiresPermissionGrant bool           `json:"requires_permission_grant,omitempty"`
	PendingPermissions      []string       `json:"pending_permissions,omitempty"`
	Detail                  string         `json:"detail,omitempty"`
}

// ExtensionConfigResponse matches GET/PUT /api/v1/extensions/{id}/config.
type ExtensionConfigResponse struct {
	PluginID      string            `json:"plugin_id,omitempty"`
	Values        map[string]any    `json:"values,omitempty"`
	MaskedSecrets map[string]string `json:"masked_secrets,omitempty"`
	SecretsSet    map[string]bool   `json:"secrets_set,omitempty"`
}

// PluginSettingsView matches GET/PUT /api/v1/plugins/settings.
type PluginSettingsView struct {
	Enabled map[string]bool           `json:"enabled"`
	Configs map[string]map[string]any `json:"configs"`
}

// PluginSettingsPatch matches PUT /api/v1/plugins/settings.
type PluginSettingsPatch struct {
	Enabled    map[string]bool           `json:"enabled,omitempty"`
	Configs    map[string]map[string]any `json:"configs,omitempty"`
	ImportOnly bool                      `json:"import_only,omitempty"`
}

// MarketplacePluginEntry matches GET /api/v1/extensions/marketplace items.
type MarketplacePluginEntry struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Version          string   `json:"version"`
	Category         string   `json:"category"`
	Description      string   `json:"description,omitempty"`
	Author           string   `json:"author,omitempty"`
	DownloadURL      string   `json:"download_url,omitempty"`
	SHA256           string   `json:"sha256,omitempty"`
	Official         bool     `json:"official,omitempty"`
	Installed        bool     `json:"installed,omitempty"`
	InstalledVersion string   `json:"installed_version,omitempty"`
	UpdateAvailable  bool     `json:"update_available,omitempty"`
	Permissions      []string `json:"permissions,omitempty"`
}

// --- Diagnostics, Updates, Connections, Skills, Toolchain, RTK & Network Types ---

// ClientPerfSummary matches GET /api/v1/telemetry/client-perf.
type ClientPerfSummary struct {
	UpdatedAt     string           `json:"updated_at,omitempty"`
	ClientCount   int              `json:"client_count,omitempty"`
	ServerRuntime map[string]any   `json:"server_runtime,omitempty"`
	Clients       []map[string]any `json:"clients,omitempty"`
	Recent        []map[string]any `json:"recent,omitempty"`
}

// AppUpdateConfig matches Config inside GET /api/v1/services/updates/status.
type AppUpdateConfig struct {
	Repo              string `json:"repo"`
	APIBase           string `json:"api_base,omitempty"`
	DownloadMirror    string `json:"download_mirror,omitempty"`
	AutoCheck         bool   `json:"auto_check"`
	IncludePrerelease bool   `json:"include_prerelease"`
}

// AppReleaseInfo matches ReleaseInfo inside GET /api/v1/services/updates/status.
type AppReleaseInfo struct {
	Tag         string `json:"tag"`
	Version     string `json:"version"`
	Name        string `json:"name"`
	Notes       string `json:"notes"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at,omitempty"`
	Prerelease  bool   `json:"prerelease"`
}

// AppUpdateDownloadState matches DownloadState inside GET /api/v1/services/updates/status.
type AppUpdateDownloadState struct {
	State           string  `json:"state"` // idle | downloading | verifying | ready | applying | error
	Version         string  `json:"version,omitempty"`
	Filename        string  `json:"filename,omitempty"`
	FilePath        string  `json:"file_path,omitempty"`
	SHA256          string  `json:"sha256,omitempty"`
	DownloadedBytes int64   `json:"downloaded_bytes"`
	TotalBytes      int64   `json:"total_bytes"`
	Percent         float64 `json:"percent"`
	Error           string  `json:"error,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
}

// IdleReconnectSettings matches PUT /api/v1/connections/idle-reconnect and settings inside status.
type IdleReconnectSettings struct {
	Enabled     bool   `json:"enabled"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	MinIdleMin  int    `json:"min_idle_min"`
}

// IdleReconnectTargetResult matches per-Agent results inside IdleReconnectRunSummary.
type IdleReconnectTargetResult struct {
	ConnectionID string `json:"connection_id"`
	Kind         string `json:"kind"`
	Status       string `json:"status"` // reconnected | skipped_busy | failed
	Detail       string `json:"detail,omitempty"`
}

// IdleReconnectRunSummary matches last_run inside GET/PUT/POST /api/v1/connections/idle-reconnect*.
type IdleReconnectRunSummary struct {
	Trigger     string                      `json:"trigger"` // scheduled | manual
	StartedAt   string                      `json:"started_at"`
	FinishedAt  string                      `json:"finished_at"`
	Status      string                      `json:"status"` // completed | partial | skipped_busy | skipped_empty | failed
	Message     string                      `json:"message"`
	Reconnected int                         `json:"reconnected"`
	SkippedBusy int                         `json:"skipped_busy"`
	Failed      int                         `json:"failed"`
	Results     []IdleReconnectTargetResult `json:"results,omitempty"`
}

// IdleReconnectStatusResponse matches GET/PUT /api/v1/connections/idle-reconnect and POST /run.
type IdleReconnectStatusResponse struct {
	Settings     IdleReconnectSettings    `json:"settings"`
	Running      bool                     `json:"running"`
	LastRunDate  string                   `json:"last_run_date,omitempty"`
	LastRun      *IdleReconnectRunSummary `json:"last_run,omitempty"`
	NextWindowAt string                   `json:"next_window_at,omitempty"`
	BusyReason   string                   `json:"busy_reason,omitempty"`
}

// JevConfigView matches GET/POST /api/v1/services/jev/config.
type JevConfigView struct {
	Mode              string `json:"mode"` // official | gateway
	Model             string `json:"model"`
	CustomURL         string `json:"custom_url"`
	CustomModel       string `json:"custom_model"`
	DefaultURL        string `json:"default_url"`
	DefaultModel      string `json:"default_model"`
	EffectiveURL      string `json:"effective_url"`
	EffectiveModel    string `json:"effective_model"`
	Configured        bool   `json:"configured"`
	MaskedKey         string `json:"masked_key"`
	GatewayType       string `json:"gateway_type"`
	GatewayURL        string `json:"gateway_url"`
	GatewayConfigured bool   `json:"gateway_configured"`
}

// JevModelItem matches items in GET /api/v1/services/jev/models.
type JevModelItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// JevModelsResponse matches GET /api/v1/services/jev/models.
type JevModelsResponse struct {
	Items       []JevModelItem `json:"items"`
	GatewayType string         `json:"gateway_type"`
	GatewayURL  string         `json:"gateway_url"`
}

// ModelSyncSelection selects target environments and agents for POST /api/v1/model-sync/{preview,jobs}.
type ModelSyncSelection struct {
	TargetID string   `json:"target_id"`
	Agents   []string `json:"agents"`
}

// ModelSyncTargetPlan matches targets[] in POST /api/v1/model-sync/preview.
type ModelSyncTargetPlan struct {
	TargetID           string           `json:"target_id"`
	Agents             []string         `json:"agents"`
	ModelDiff          map[string]any   `json:"model_diff,omitempty"`
	Changes            []map[string]any `json:"changes,omitempty"`
	CatalogFingerprint string           `json:"catalog_fingerprint,omitempty"`
	ReloadPending      bool             `json:"reload_pending,omitempty"`
	Hermes             map[string]any   `json:"hermes,omitempty"`
}

// ModelSyncPreview matches POST /api/v1/model-sync/preview.
type ModelSyncPreview struct {
	CatalogFingerprint string                `json:"catalog_fingerprint"`
	ModelCount         int                   `json:"model_count"`
	Targets            []ModelSyncTargetPlan `json:"targets"`
}

// ModelSyncJob matches items in GET/POST /api/v1/model-sync/jobs.
type ModelSyncJob struct {
	ID                 string           `json:"id"`
	Status             string           `json:"status"` // running | success | failed | cancelled
	Error              string           `json:"error,omitempty"`
	CatalogFingerprint string           `json:"catalog_fingerprint,omitempty"`
	CreatedAt          string           `json:"created_at,omitempty"`
	UpdatedAt          string           `json:"updated_at,omitempty"`
	Targets            []map[string]any `json:"targets,omitempty"`
}

// AppUpdateStatus matches GET /api/v1/services/updates/status.
type AppUpdateStatus struct {
	CurrentVersion      string                 `json:"current_version"`
	Commit              string                 `json:"commit"`
	BuildDate           string                 `json:"build_date"`
	Platform            string                 `json:"platform"`
	Arch                string                 `json:"arch"`
	Packaged            bool                   `json:"packaged"`
	CanSelfUpdate       bool                   `json:"can_self_update"`
	UnsupportedReason   string                 `json:"unsupported_reason,omitempty"`
	Config              AppUpdateConfig        `json:"config"`
	Checking            bool                   `json:"checking"`
	LastCheckedAt       string                 `json:"last_checked_at,omitempty"`
	CheckError          string                 `json:"check_error,omitempty"`
	UpdateAvailable     bool                   `json:"update_available"`
	Release             *AppReleaseInfo        `json:"release,omitempty"`
	Download            AppUpdateDownloadState `json:"download"`
	DaemonUpdatePending bool                   `json:"daemon_update_pending"`
	DaemonUpdateMessage string                 `json:"daemon_update_message,omitempty"`
}

// SSHConnectionRecord represents one SSH/WSL connection entry in GET /api/v1/connections.
type SSHConnectionRecord struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	ProfileName string `json:"profile_name,omitempty"`
	Kind        string `json:"kind,omitempty"` // ssh | wsl | local
	Host        string `json:"host,omitempty"`
	Port        int    `json:"port,omitempty"`
	User        string `json:"user,omitempty"`
	Username    string `json:"username,omitempty"`
	KeyPath     string `json:"key_path,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	State       string `json:"state,omitempty"`
	Connected   bool   `json:"connected,omitempty"`
	Detail      string `json:"detail,omitempty"`
	Error       string `json:"error,omitempty"`
}

// UnmarshalJSON supports both flat SSH records and app-server-go's nested settings object.
func (r *SSHConnectionRecord) UnmarshalJSON(data []byte) error {
	type rawSSHRecord struct {
		ID           string `json:"id"`
		DisplayName  string `json:"display_name,omitempty"`
		ProfileName  string `json:"profile_name,omitempty"`
		Kind         string `json:"kind,omitempty"`
		Host         string `json:"host,omitempty"`
		Port         int    `json:"port,omitempty"`
		User         string `json:"user,omitempty"`
		Username     string `json:"username,omitempty"`
		KeyPath      string `json:"key_path,omitempty"`
		IdentityFile string `json:"identity_file,omitempty"`
		Workspace    string `json:"workspace,omitempty"`
		State        string `json:"state,omitempty"`
		Connected    bool   `json:"connected,omitempty"`
		Detail       string `json:"detail,omitempty"`
		Error        string `json:"error,omitempty"`
		Settings     *struct {
			DisplayName  string `json:"display_name,omitempty"`
			ProfileName  string `json:"profile_name,omitempty"`
			Host         string `json:"host,omitempty"`
			Port         int    `json:"port,omitempty"`
			User         string `json:"user,omitempty"`
			Username     string `json:"username,omitempty"`
			KeyPath      string `json:"key_path,omitempty"`
			IdentityFile string `json:"identity_file,omitempty"`
			Workspace    string `json:"workspace,omitempty"`
		} `json:"settings,omitempty"`
	}
	var raw rawSSHRecord
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = SSHConnectionRecord{
		ID:          raw.ID,
		DisplayName: raw.DisplayName,
		ProfileName: raw.ProfileName,
		Kind:        raw.Kind,
		Host:        raw.Host,
		Port:        raw.Port,
		User:        raw.User,
		Username:    raw.Username,
		KeyPath:     raw.KeyPath,
		Workspace:   raw.Workspace,
		State:       raw.State,
		Connected:   raw.Connected,
		Detail:      raw.Detail,
		Error:       raw.Error,
	}
	if r.KeyPath == "" {
		r.KeyPath = raw.IdentityFile
	}
	if raw.Settings != nil {
		if r.DisplayName == "" {
			r.DisplayName = raw.Settings.DisplayName
		}
		if r.ProfileName == "" {
			r.ProfileName = raw.Settings.ProfileName
		}
		if r.Host == "" {
			r.Host = raw.Settings.Host
		}
		if r.Port == 0 {
			r.Port = raw.Settings.Port
		}
		if r.User == "" {
			r.User = raw.Settings.User
		}
		if r.Username == "" {
			r.Username = raw.Settings.Username
		}
		if r.KeyPath == "" {
			if raw.Settings.IdentityFile != "" {
				r.KeyPath = raw.Settings.IdentityFile
			} else {
				r.KeyPath = raw.Settings.KeyPath
			}
		}
		if r.Workspace == "" {
			r.Workspace = raw.Settings.Workspace
		}
	}
	return nil
}

// ConnectionsSnapshot matches GET /api/v1/connections.
type ConnectionsSnapshot struct {
	Local map[string]any        `json:"local,omitempty"`
	SSH   []SSHConnectionRecord `json:"ssh,omitempty"`
	WSL   []map[string]any      `json:"wsl,omitempty"`
	Codex map[string]any        `json:"codex,omitempty"`
}

// UnmarshalJSON accepts both flat `"ssh": [...]` arrays and app-server-go's `"ssh": {"items": [...]}` object.
func (s *ConnectionsSnapshot) UnmarshalJSON(data []byte) error {
	var raw struct {
		Local map[string]any   `json:"local,omitempty"`
		SSH   json.RawMessage  `json:"ssh,omitempty"`
		WSL   []map[string]any `json:"wsl,omitempty"`
		Codex map[string]any   `json:"codex,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Local = raw.Local
	s.WSL = raw.WSL
	s.Codex = raw.Codex
	s.SSH = nil
	trimmed := bytes.TrimSpace(raw.SSH)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	if trimmed[0] == '[' {
		var list []SSHConnectionRecord
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return err
		}
		s.SSH = list
		return nil
	}
	if trimmed[0] == '{' {
		var obj struct {
			Items []SSHConnectionRecord `json:"items"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return err
		}
		s.SSH = obj.Items
		return nil
	}
	return fmt.Errorf("unexpected ssh connections JSON: %s", string(trimmed))
}

// EnvironmentInfo matches items in GET /api/v1/environments.
type EnvironmentInfo struct {
	ID     string           `json:"id"`
	Kind   string           `json:"kind"` // local | wsl | ssh
	Name   string           `json:"name"`
	State  string           `json:"state,omitempty"`
	OS     string           `json:"os,omitempty"`
	Detail string           `json:"detail,omitempty"`
	Agents []map[string]any `json:"agents,omitempty"`
}

// AgentUpgradeTarget matches items in GET /api/v1/agents/upgrade/targets.
type AgentUpgradeTarget struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Status         string `json:"status,omitempty"`
	ConnectionID   string `json:"connection_id,omitempty"`
	CurrentVersion string `json:"current_version,omitempty"`
	LatestVersion  string `json:"latest_version,omitempty"`
	HasUpdate      bool   `json:"has_update"`
	VersionError   string `json:"version_error,omitempty"`
}

// AgentUpgradeJob matches POST/GET /api/v1/agents/upgrade/jobs items.
type AgentUpgradeJob struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"` // running | completed | failed | cancelled
	Detail    string `json:"detail,omitempty"`
	Log       string `json:"log,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	Current   int    `json:"current"`
	Total     int    `json:"total"`
	Target    string `json:"target,omitempty"`
}

// CapabilityTarget matches GET /api/v1/capabilities/targets & /api/v1/skills/targets items.
type CapabilityTarget struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Kind   string   `json:"kind,omitempty"`
	State  string   `json:"state,omitempty"`
	Agents []string `json:"agents,omitempty"`
}

// CapabilitySkillAgent describes an available destination agent runtime in CapabilitySummary.
type CapabilitySkillAgent struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// CapabilityCounts summarizes asset totals returned by GET /api/v1/capabilities/summary.
type CapabilityCounts struct {
	Skills       int `json:"skills"`
	MCP          int `json:"mcp"`
	Plugins      int `json:"plugins"`
	Marketplaces int `json:"marketplaces"`
}

// CapabilitySkill matches skills[] items returned by GET /api/v1/capabilities/summary.
type CapabilitySkill struct {
	Name            string   `json:"name"`
	DisplayName     string   `json:"display_name,omitempty"`
	PluginID        string   `json:"plugin_id,omitempty"`
	Path            string   `json:"path,omitempty"`
	Scope           string   `json:"scope,omitempty"`
	Agents          []string `json:"agents,omitempty"`
	InstalledAgents []string `json:"installed_agents,omitempty"`
	Agent           string   `json:"agent,omitempty"`
	Source          string   `json:"source,omitempty"`
	SourceURL       string   `json:"sourceUrl,omitempty"`
	Description     string   `json:"description,omitempty"`
	Category        string   `json:"category,omitempty"`
	Content         string   `json:"content,omitempty"`
}

// CapabilityMCPServer matches mcp_servers[] items returned by GET /api/v1/capabilities/summary.
type CapabilityMCPServer struct {
	Name      string            `json:"name"`
	Agent     string            `json:"agent"`
	Enabled   bool              `json:"enabled"`
	Transport string            `json:"transport"`
	URL       string            `json:"url,omitempty"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	Tools     []string          `json:"tools,omitempty"`
	Source    string            `json:"source,omitempty"`
}

// CapabilityPlugin matches plugins[] items returned by GET /api/v1/capabilities/summary.
type CapabilityPlugin struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	FullName    string         `json:"full_name,omitempty"`
	Agent       string         `json:"agent"`
	Marketplace string         `json:"marketplace,omitempty"`
	Enabled     bool           `json:"enabled"`
	Source      string         `json:"source,omitempty"`
	Config      map[string]any `json:"config,omitempty"`
}

// CapabilityMarketplace matches marketplaces[] items returned by GET /api/v1/capabilities/summary.
type CapabilityMarketplace struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Agent       string `json:"agent,omitempty"`
	SourceType  string `json:"source_type"`
	Source      string `json:"source"`
	LastUpdated string `json:"last_updated,omitempty"`
	Ref         string `json:"ref,omitempty"`
	Description string `json:"description,omitempty"`
}

// CapabilitySummary matches GET /api/v1/capabilities/summary?target_id=...
type CapabilitySummary struct {
	TargetID     string                  `json:"target_id"`
	TargetName   string                  `json:"target_name"`
	Kind         string                  `json:"kind"`
	Counts       CapabilityCounts        `json:"counts"`
	SkillAgents  []CapabilitySkillAgent  `json:"skill_agents,omitempty"`
	Skills       []CapabilitySkill       `json:"skills"`
	MCPServers   []CapabilityMCPServer   `json:"mcp_servers"`
	Plugins      []CapabilityPlugin      `json:"plugins"`
	Marketplaces []CapabilityMarketplace `json:"marketplaces"`
	Warnings     []string                `json:"warnings,omitempty"`
}

// CapabilityDispatchTarget identifies one (target_id, agent) destination cell.
type CapabilityDispatchTarget struct {
	TargetID string `json:"target_id"`
	Agent    string `json:"agent"`
}

// CapabilityDispatchRequest matches POST /api/v1/capabilities/dispatch.
type CapabilityDispatchRequest struct {
	CapabilityType string                     `json:"capability_type"` // skill | mcp | plugin
	SourceTargetID string                     `json:"source_target_id"`
	SourceAgent    string                     `json:"source_agent"`
	ItemID         string                     `json:"item_id"`
	TargetMatrix   []CapabilityDispatchTarget `json:"target_matrix"`
	ItemData       map[string]any             `json:"item_data,omitempty"`
}

// CapabilityDispatchReport matches reports[] entries in CapabilityDispatchResult.
type CapabilityDispatchReport struct {
	TargetID      string `json:"target_id"`
	TargetName    string `json:"target_name,omitempty"`
	Agent         string `json:"agent"`
	OK            bool   `json:"ok"`
	InstalledPath string `json:"installed_path,omitempty"`
	Message       string `json:"message"`
}

// CapabilityDispatchResult matches the response of POST /api/v1/capabilities/dispatch.
type CapabilityDispatchResult struct {
	OK             bool                       `json:"ok"`
	CapabilityType string                     `json:"capability_type"`
	ItemID         string                     `json:"item_id"`
	TotalTargets   int                        `json:"total_targets"`
	SuccessCount   int                        `json:"success_count"`
	Reports        []CapabilityDispatchReport `json:"reports"`
}

// CapabilityDispatchJobItem describes one capability item in an async dispatch job.
type CapabilityDispatchJobItem struct {
	ItemID      string `json:"item_id"`
	SourceAgent string `json:"source_agent"`
	Label       string `json:"label,omitempty"`
}

// CapabilityDispatchJobReport describes one verified delivery step in a dispatch job.
type CapabilityDispatchJobReport struct {
	ItemID        string `json:"item_id"`
	ItemLabel     string `json:"item_label,omitempty"`
	TargetID      string `json:"target_id"`
	TargetName    string `json:"target_name,omitempty"`
	Agent         string `json:"agent"`
	OK            bool   `json:"ok"`
	InstalledPath string `json:"installed_path,omitempty"`
	Message       string `json:"message"`
}

// CapabilityDispatchJob matches GET/POST /api/v1/capabilities/dispatch/jobs items.
type CapabilityDispatchJob struct {
	ID               string                        `json:"id"`
	Status           string                        `json:"status"` // running | completed | partial | failed
	CapabilityType   string                        `json:"capability_type"`
	SourceTargetID   string                        `json:"source_target_id"`
	SourceTargetName string                        `json:"source_target_name,omitempty"`
	Items            []CapabilityDispatchJobItem   `json:"items"`
	TargetMatrix     []CapabilityDispatchTarget    `json:"target_matrix"`
	TotalSteps       int                           `json:"total_steps"`
	CompletedSteps   int                           `json:"completed_steps"`
	SuccessCount     int                           `json:"success_count"`
	FailedCount      int                           `json:"failed_count"`
	CurrentLabel     string                        `json:"current_label,omitempty"`
	Reports          []CapabilityDispatchJobReport `json:"reports"`
	CreatedAt        string                        `json:"created_at"`
	UpdatedAt        string                        `json:"updated_at"`
	FinishedAt       string                        `json:"finished_at,omitempty"`
}

// CapabilityDispatchJobRequest matches POST /api/v1/capabilities/dispatch/jobs.
type CapabilityDispatchJobRequest struct {
	CapabilityType string                      `json:"capability_type"` // skill | mcp | plugin
	SourceTargetID string                      `json:"source_target_id"`
	Items          []CapabilityDispatchJobItem `json:"items"`
	TargetMatrix   []CapabilityDispatchTarget  `json:"target_matrix"`
}

// CapabilityMCPUpdateRequest matches POST /api/v1/capabilities/mcp/update.
type CapabilityMCPUpdateRequest struct {
	TargetID string         `json:"target_id"`
	Agent    string         `json:"agent"`
	Action   string         `json:"action"` // save | toggle | delete
	Server   map[string]any `json:"server"`
}

// CapabilityMCPUpdateResult matches the response of POST /api/v1/capabilities/mcp/update.
type CapabilityMCPUpdateResult struct {
	OK     bool   `json:"ok"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Server string `json:"server"`
}

// CapabilityMCPPingResult matches POST /api/v1/capabilities/mcp/ping.
type CapabilityMCPPingResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Message    string `json:"message"`
}

// CapabilityPluginUpdateRequest matches POST /api/v1/capabilities/plugins/update.
type CapabilityPluginUpdateRequest struct {
	TargetID   string `json:"target_id"`
	Agent      string `json:"agent"`
	Action     string `json:"action"` // toggle | uninstall | install | import
	PluginName string `json:"plugin_name,omitempty"`
	Source     string `json:"source,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
}

// CapabilityPluginUpdateResult matches the response of POST /api/v1/capabilities/plugins/update.
type CapabilityPluginUpdateResult struct {
	OK     bool   `json:"ok"`
	Action string `json:"action"`
	Agent  string `json:"agent"`
	Plugin string `json:"plugin"`
	Output string `json:"output,omitempty"`
}

// CapabilityMarketplaceUpdateRequest matches POST /api/v1/capabilities/marketplaces/update.
type CapabilityMarketplaceUpdateRequest struct {
	TargetID string         `json:"target_id"`
	Agent    string         `json:"agent"`
	Action   string         `json:"action"` // add | pull | delete
	Market   map[string]any `json:"market"`
}

// CapabilityMarketplaceUpdateResult matches the response of POST /api/v1/capabilities/marketplaces/update.
type CapabilityMarketplaceUpdateResult struct {
	OK          bool   `json:"ok"`
	Action      string `json:"action"`
	Agent       string `json:"agent"`
	Marketplace string `json:"marketplace"`
}

// MarketSkillItem matches items[] in GET /api/v1/skills/search.
type MarketSkillItem struct {
	Pkg      string `json:"pkg"`
	Name     string `json:"name"`
	Repo     string `json:"repo"`
	Installs string `json:"installs"`
	URL      string `json:"url"`
}

// MarketSkillSearchResult matches GET /api/v1/skills/search.
type MarketSkillSearchResult struct {
	Query string            `json:"query"`
	Items []MarketSkillItem `json:"items"`
	Error string            `json:"error,omitempty"`
}

// SkillInstallRequest matches POST /api/v1/skills/install.
type SkillInstallRequest struct {
	TargetIDs     []string `json:"target_ids"`
	PackageSource string   `json:"package_source"`
	SkillName     string   `json:"skill_name,omitempty"`
}

// SkillInstallItemResult matches results[] in POST /api/v1/skills/install.
type SkillInstallItemResult struct {
	TargetID string `json:"target_id"`
	Success  bool   `json:"success"`
	Package  string `json:"package"`
	Skill    string `json:"skill,omitempty"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

// SkillInstallResponse matches POST /api/v1/skills/install.
type SkillInstallResponse struct {
	Results []SkillInstallItemResult `json:"results"`
}

// SkillRemoveResult matches POST /api/v1/skills/remove.
type SkillRemoveResult struct {
	TargetID string `json:"target_id"`
	Success  bool   `json:"success"`
	Skill    string `json:"skill"`
	Output   string `json:"output,omitempty"`
}

// --- MCP Gateway Types (/api/v1/mcp-gateway/*) ---

// MCPGatewaySettings holds user-level MCP gateway preferences.
type MCPGatewaySettings struct {
	CustomBaseURL string `json:"custom_base_url"`
}

// MCPGatewayNetworkInfo summarizes local & cross-machine reachability.
type MCPGatewayNetworkInfo struct {
	ListenAddr    string   `json:"listen_addr"`
	Port          string   `json:"port"`
	LocalBaseURL  string   `json:"local_base_url"`
	LANBaseURL    string   `json:"lan_base_url,omitempty"`
	PublicURL     string   `json:"public_url,omitempty"`
	CustomBaseURL string   `json:"custom_base_url,omitempty"`
	EffectiveLAN  string   `json:"effective_lan_base_url"`
	LANAccessible bool     `json:"lan_accessible"`
	LANIPs        []string `json:"lan_ips"`
}

// MCPGatewayAccount describes one masked upstream account profile.
type MCPGatewayAccount struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Note                string            `json:"note,omitempty"`
	Enabled             bool              `json:"enabled"`
	UpstreamURLOverride string            `json:"upstream_url_override,omitempty"`
	HeaderKeys          []string          `json:"header_keys"`
	MaskedHeaders       map[string]string `json:"masked_headers"`
	QueryParamKeys      []string          `json:"query_param_keys"`
	MaskedQueryParams   map[string]string `json:"masked_query_params"`
	MaskedPreview       string            `json:"masked_preview"`
	CallCount           int64             `json:"call_count"`
	ErrorCount          int64             `json:"error_count"`
	LastStatus          int               `json:"last_status,omitempty"`
	LastUsedAt          string            `json:"last_used_at,omitempty"`
	LastError           string            `json:"last_error,omitempty"`
	CreatedAt           string            `json:"created_at"`
	UpdatedAt           string            `json:"updated_at"`
}

// MCPGatewayService describes a managed upstream MCP proxy route.
type MCPGatewayService struct {
	ID                 string              `json:"id"`
	Slug               string              `json:"slug"`
	DisplayName        string              `json:"display_name"`
	Description        string              `json:"description,omitempty"`
	ManagedByPlugin    string              `json:"managed_by_plugin,omitempty"`
	UpstreamURL        string              `json:"upstream_url"`
	Enabled            bool                `json:"enabled"`
	RequireAuth        bool                `json:"require_auth"`
	AutoFailover       bool                `json:"auto_failover"`
	StaticHeaders      map[string]string   `json:"static_headers"`
	ActiveAccountID    string              `json:"active_account_id"`
	Accounts           []MCPGatewayAccount `json:"accounts"`
	GatewayTokenMasked string              `json:"gateway_token_masked"`
	TotalCalls         int64               `json:"total_calls"`
	TotalErrors        int64               `json:"total_errors"`
	LastCallAt         string              `json:"last_call_at,omitempty"`
	LastStatus         int                 `json:"last_status,omitempty"`
	LastLatencyMS      int64               `json:"last_latency_ms,omitempty"`
	CreatedAt          string              `json:"created_at"`
	UpdatedAt          string              `json:"updated_at"`
}

// MCPGatewayCallLog describes one proxied MCP call entry.
type MCPGatewayCallLog struct {
	ID             string `json:"id"`
	Timestamp      string `json:"timestamp"`
	ServiceID      string `json:"service_id"`
	ServiceSlug    string `json:"service_slug"`
	AccountID      string `json:"account_id,omitempty"`
	AccountName    string `json:"account_name,omitempty"`
	Method         string `json:"method"`
	RPCMethod      string `json:"rpc_method,omitempty"`
	ClientHint     string `json:"client_hint,omitempty"`
	StatusCode     int    `json:"status_code"`
	LatencyMS      int64  `json:"latency_ms"`
	Failover       bool   `json:"failover,omitempty"`
	FailoverDetail string `json:"failover_detail,omitempty"`
	Error          string `json:"error,omitempty"`
}

// MCPGatewayState matches GET /api/v1/mcp-gateway/state.
type MCPGatewayState struct {
	Settings MCPGatewaySettings    `json:"settings"`
	Network  MCPGatewayNetworkInfo `json:"network"`
	Services []MCPGatewayService   `json:"services"`
	Logs     []MCPGatewayCallLog   `json:"logs"`
}

// MCPGatewayAccountInput is used when creating or updating gateway upstream accounts.
type MCPGatewayAccountInput struct {
	ID                  string            `json:"id,omitempty"`
	Name                string            `json:"name"`
	Note                string            `json:"note,omitempty"`
	Enabled             *bool             `json:"enabled,omitempty"`
	UpstreamURLOverride string            `json:"upstream_url_override,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	QueryParams         map[string]string `json:"query_params,omitempty"`
}

// MCPGatewayCreateRequest matches POST /api/v1/mcp-gateway/services.
type MCPGatewayCreateRequest struct {
	Slug          string                   `json:"slug"`
	DisplayName   string                   `json:"display_name"`
	Description   string                   `json:"description,omitempty"`
	UpstreamURL   string                   `json:"upstream_url"`
	Enabled       *bool                    `json:"enabled,omitempty"`
	RequireAuth   *bool                    `json:"require_auth,omitempty"`
	AutoFailover  *bool                    `json:"auto_failover,omitempty"`
	StaticHeaders map[string]string        `json:"static_headers,omitempty"`
	Accounts      []MCPGatewayAccountInput `json:"accounts"`
	ActiveIndex   int                      `json:"active_index,omitempty"`
}

// MCPGatewayUpdateRequest matches PATCH /api/v1/mcp-gateway/services/{id}.
type MCPGatewayUpdateRequest struct {
	Slug            *string                  `json:"slug,omitempty"`
	DisplayName     *string                  `json:"display_name,omitempty"`
	Description     *string                  `json:"description,omitempty"`
	UpstreamURL     *string                  `json:"upstream_url,omitempty"`
	Enabled         *bool                    `json:"enabled,omitempty"`
	RequireAuth     *bool                    `json:"require_auth,omitempty"`
	AutoFailover    *bool                    `json:"auto_failover,omitempty"`
	StaticHeaders   map[string]string        `json:"static_headers,omitempty"`
	ActiveAccountID *string                  `json:"active_account_id,omitempty"`
	Accounts        []MCPGatewayAccountInput `json:"accounts,omitempty"`
}

// MCPGatewayProbeResult matches POST /api/v1/mcp-gateway/services/{id}/probe.
type MCPGatewayProbeResult struct {
	OK              bool     `json:"ok"`
	AccountID       string   `json:"account_id,omitempty"`
	AccountName     string   `json:"account_name,omitempty"`
	StatusCode      int      `json:"status_code,omitempty"`
	LatencyMS       int64    `json:"latency_ms"`
	ProtocolVersion string   `json:"protocol_version,omitempty"`
	ServerName      string   `json:"server_name,omitempty"`
	ServerVersion   string   `json:"server_version,omitempty"`
	ToolsCount      int      `json:"tools_count"`
	Tools           []string `json:"tools"`
	Message         string   `json:"message"`
}

// MCPGatewayTokenInfo matches GET /api/v1/mcp-gateway/services/{id}/token.
type MCPGatewayTokenInfo struct {
	ServiceID    string `json:"service_id"`
	Slug         string `json:"slug"`
	GatewayToken string `json:"gateway_token"`
	LocalURL     string `json:"local_url"`
	LANURL       string `json:"lan_url"`
	RequireAuth  bool   `json:"require_auth"`
}

// MCPGatewayRotateTokenResult matches POST /api/v1/mcp-gateway/services/{id}/rotate-token.
type MCPGatewayRotateTokenResult struct {
	Service      MCPGatewayService `json:"service"`
	GatewayToken string            `json:"gateway_token"`
}

// MCPGatewayDispatchRequest matches POST /api/v1/mcp-gateway/services/{id}/dispatch.
type MCPGatewayDispatchRequest struct {
	ServerName string                     `json:"server_name,omitempty"`
	Targets    []CapabilityDispatchTarget `json:"targets"`
}

// MCPGatewayDispatchReport matches reports[] in MCPGatewayDispatchResponse.
type MCPGatewayDispatchReport struct {
	TargetID   string `json:"target_id"`
	TargetName string `json:"target_name,omitempty"`
	Agent      string `json:"agent"`
	GatewayURL string `json:"gateway_url,omitempty"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
}

// MCPGatewayDispatchResponse matches POST /api/v1/mcp-gateway/services/{id}/dispatch.
type MCPGatewayDispatchResponse struct {
	OK           bool                       `json:"ok"`
	ServiceID    string                     `json:"service_id"`
	ServerName   string                     `json:"server_name"`
	TotalTargets int                        `json:"total_targets"`
	SuccessCount int                        `json:"success_count"`
	Reports      []MCPGatewayDispatchReport `json:"reports"`
}

// MCPGatewayImportRequest matches POST /api/v1/mcp-gateway/import.
type MCPGatewayImportRequest struct {
	TargetID         string `json:"target_id"`
	Agent            string `json:"agent"`
	ServerName       string `json:"server_name"`
	Slug             string `json:"slug,omitempty"`
	DisplayName      string `json:"display_name,omitempty"`
	AccountName      string `json:"account_name,omitempty"`
	AppendToService  string `json:"append_to_service_id,omitempty"`
	ReplaceSourceMCP bool   `json:"replace_source_mcp,omitempty"`
}

// MCPGatewayImportResponse matches POST /api/v1/mcp-gateway/import.
type MCPGatewayImportResponse struct {
	Service        MCPGatewayService `json:"service"`
	ReplacedSource bool              `json:"replaced_source"`
	ReplaceMessage string            `json:"replace_message,omitempty"`
}

// RTKAgentStatus describes per-agent RTK hook state inside RTKStatus.
type RTKAgentStatus struct {
	Agent     string `json:"agent"`
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Detail    string `json:"detail,omitempty"`
}

// RTKStatus matches GET /api/v1/rtk/{target_id}.
type RTKStatus struct {
	TargetID  string           `json:"target_id,omitempty"`
	Installed bool             `json:"installed"`
	Version   string           `json:"version,omitempty"`
	Path      string           `json:"path,omitempty"`
	Available bool             `json:"available,omitempty"`
	Agents    []RTKAgentStatus `json:"agents,omitempty"`
	Stats     map[string]any   `json:"stats,omitempty"`
	Days      int              `json:"days,omitempty"`
	Error     string           `json:"error,omitempty"`
}

// NetworkConfig matches GET/POST /api/v1/network/config.
type NetworkConfig struct {
	PublicURL      string   `json:"public_url"`
	AllowedOrigins []string `json:"allowed_origins"`
	LocalIP        string   `json:"local_ip,omitempty"`
	Port           int      `json:"port,omitempty"`
	Token          string   `json:"token,omitempty"`
}

// --- Settings API Methods ---

// GetOfficeProfile fetches GET /api/v1/office/profile.
func (c *Client) GetOfficeProfile(ctx context.Context) (OfficePersonaProfile, error) {
	var res OfficePersonaProfile
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/office/profile", nil, &res)
	return res, err
}

// SaveOfficeProfile saves PUT /api/v1/office/profile.
func (c *Client) SaveOfficeProfile(ctx context.Context, profile OfficePersonaProfile) (OfficePersonaProfile, error) {
	var res OfficePersonaProfile
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/office/profile", profile, &res)
	return res, err
}

// GetOfficeRouting fetches GET /api/v1/office/routing.
func (c *Client) GetOfficeRouting(ctx context.Context) (OfficeCommandCenterSettings, error) {
	var res OfficeCommandCenterSettings
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/office/routing", nil, &res)
	return res, err
}

// SaveOfficeRouting saves PUT /api/v1/office/routing.
func (c *Client) SaveOfficeRouting(ctx context.Context, cfg OfficeCommandCenterSettings) (OfficeCommandCenterSettings, error) {
	var res OfficeCommandCenterSettings
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/office/routing", cfg, &res)
	return res, err
}

// GetOfficeGovernance fetches GET /api/v1/office/governance.
func (c *Client) GetOfficeGovernance(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/office/governance", nil, &res)
	return res, err
}

// SaveOfficeGovernance saves PUT /api/v1/office/governance.
func (c *Client) SaveOfficeGovernance(ctx context.Context, cfg map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/office/governance", cfg, &res)
	return res, err
}

// GetAIProviders fetches GET /api/v1/services/providers.
func (c *Client) GetAIProviders(ctx context.Context) (AIProvidersConfig, error) {
	var res AIProvidersConfig
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/providers", nil, &res)
	return res, err
}

// UpsertAIProvider creates or updates an AI provider via POST /api/v1/services/providers.
func (c *Client) UpsertAIProvider(ctx context.Context, patch AIProviderPatch) (AIProvidersConfig, *AIProviderPublic, error) {
	var res struct {
		Config   AIProvidersConfig `json:"config"`
		Provider *AIProviderPublic `json:"provider"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/providers", patch, &res)
	return res.Config, res.Provider, err
}

// DeleteAIProvider deletes an AI provider via DELETE /api/v1/services/providers/{id}.
func (c *Client) DeleteAIProvider(ctx context.Context, id string) (AIProvidersConfig, error) {
	var res AIProvidersConfig
	err := c.doJSON(ctx, http.MethodDelete, "/api/v1/services/providers/"+url.PathEscape(id), nil, &res)
	return res, err
}

// SetDefaultAIProvider sets the global default model via PUT /api/v1/services/providers/default.
func (c *Client) SetDefaultAIProvider(ctx context.Context, providerID, model, reasoning string) (AIProvidersConfig, error) {
	var res AIProvidersConfig
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/services/providers/default", map[string]any{
		"provider_id": providerID,
		"model":       model,
		"reasoning":   reasoning,
	}, &res)
	return res, err
}

// SetEmbeddingAIProvider sets the global embedding model via PUT /api/v1/services/providers/embedding.
func (c *Client) SetEmbeddingAIProvider(ctx context.Context, providerID, model string) (AIProvidersConfig, error) {
	var res AIProvidersConfig
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/services/providers/embedding", map[string]any{
		"provider_id": providerID,
		"model":       model,
	}, &res)
	return res, err
}

// FetchAIProviderModels lists available models for a provider via POST /api/v1/services/providers/models.
func (c *Client) FetchAIProviderModels(ctx context.Context, payload map[string]any) ([]string, error) {
	var res struct {
		OK     bool     `json:"ok"`
		Models []string `json:"models"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/providers/models", payload, &res)
	return res.Models, err
}

// TestAIProvider verifies provider connectivity via POST /api/v1/services/providers/test.
func (c *Client) TestAIProvider(ctx context.Context, payload map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/providers/test", payload, &res)
	return res, err
}

// GetHelperLLMConfig fetches GET /api/v1/services/llm/config.
func (c *Client) GetHelperLLMConfig(ctx context.Context) (HelperLLMConfig, error) {
	var res HelperLLMConfig
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/llm/config", nil, &res)
	return res, err
}

// SaveHelperLLMConfig saves POST /api/v1/services/llm/config.
func (c *Client) SaveHelperLLMConfig(ctx context.Context, cfg HelperLLMConfig) (HelperLLMConfig, error) {
	var res HelperLLMConfig
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/llm/config", cfg, &res)
	return res, err
}

// TestHelperLLM tests helper LLM connectivity via POST /api/v1/services/llm/test.
func (c *Client) TestHelperLLM(ctx context.Context, cfg HelperLLMConfig) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/llm/test", cfg, &res)
	return res, err
}

// GetKernelsStatus fetches kernel health/version state via GET /api/v1/services/kernels/status.
func (c *Client) GetKernelsStatus(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/kernels/status", nil, &res)
	return res, err
}

// StartKernelOperation starts a user-confirmed kernel operation via POST /api/v1/services/kernels/operations.
func (c *Client) StartKernelOperation(ctx context.Context, target, action string, confirmActive bool) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/kernels/operations", map[string]any{
		"target":         target,
		"action":         action,
		"confirm_active": confirmActive,
	}, &res)
	return res, err
}

// GetKernelOperation polls a kernel operation via GET /api/v1/services/kernels/operations/{id}.
func (c *Client) GetKernelOperation(ctx context.Context, operationID string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/kernels/operations/"+url.PathEscape(operationID), nil, &res)
	return res, err
}

// GetBrowserEngineConfig fetches GET /api/v1/services/browser/config.
func (c *Client) GetBrowserEngineConfig(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/browser/config", nil, &res)
	return res, err
}

// SaveBrowserEngineConfig saves POST /api/v1/services/browser/config.
func (c *Client) SaveBrowserEngineConfig(ctx context.Context, cfg map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/browser/config", cfg, &res)
	return res, err
}

// GetCodexDesktopStatus fetches GET /api/v1/codex-desktop/status.
func (c *Client) GetCodexDesktopStatus(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/codex-desktop/status", nil, &res)
	return res, err
}

// --- Secret Vault APIs ---

// ListSecrets fetches GET /api/v1/secrets.
func (c *Client) ListSecrets(ctx context.Context) (SecretsListResponse, error) {
	var res SecretsListResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/secrets", nil, &res)
	return res, err
}

// GetSecret fetches GET /api/v1/secrets/{id}.
func (c *Client) GetSecret(ctx context.Context, id string) (SecretView, error) {
	var res SecretView
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/secrets/"+url.PathEscape(id), nil, &res)
	return res, err
}

// CreateSecret creates an encrypted secret via POST /api/v1/secrets.
func (c *Client) CreateSecret(ctx context.Context, req CreateSecretRequest) (SecretView, error) {
	var res SecretView
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/secrets", req, &res)
	return res, err
}

// UpdateSecret updates a secret via PATCH /api/v1/secrets/{id}.
func (c *Client) UpdateSecret(ctx context.Context, id string, req UpdateSecretRequest) (SecretView, error) {
	var res SecretView
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/secrets/"+url.PathEscape(id), req, &res)
	return res, err
}

// DeleteSecret removes a secret via DELETE /api/v1/secrets/{id}.
func (c *Client) DeleteSecret(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/secrets/"+url.PathEscape(id), nil, nil)
}

// TestSecret verifies a secret's token exchange or plugin diagnostic via POST /api/v1/secrets/{id}/test.
func (c *Client) TestSecret(ctx context.Context, id string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/secrets/"+url.PathEscape(id)+"/test", map[string]any{}, &res)
	return res, err
}

// ListSecretAudit fetches secret access audit logs via GET /api/v1/secrets/audit.
func (c *Client) ListSecretAudit(ctx context.Context, limit int, secretID string) ([]SecretAuditRecord, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if secretID != "" {
		q.Set("secret_id", secretID)
	}
	pathStr := "/api/v1/secrets/audit"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		Items []SecretAuditRecord `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// --- Browser Redaction APIs ---

// GetBrowserRedactionConfig fetches GET /api/v1/browser/redaction/config.
func (c *Client) GetBrowserRedactionConfig(ctx context.Context) (BrowserRedactionConfig, error) {
	var res BrowserRedactionConfig
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/browser/redaction/config", nil, &res)
	return res, err
}

// SaveBrowserRedactionConfig persists PUT /api/v1/browser/redaction/config.
func (c *Client) SaveBrowserRedactionConfig(ctx context.Context, cfg BrowserRedactionConfig) (BrowserRedactionConfig, error) {
	var res BrowserRedactionConfig
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/browser/redaction/config", cfg, &res)
	return res, err
}

// GetBrowserRedactionStats fetches GET /api/v1/browser/redaction/stats.
func (c *Client) GetBrowserRedactionStats(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/browser/redaction/stats", nil, &res)
	return res, err
}

// TestBrowserRedaction previews redaction rules on sample text via POST /api/v1/browser/redaction/test.
func (c *Client) TestBrowserRedaction(ctx context.Context, text, host string, cfg *BrowserRedactionConfig) (BrowserRedactionTestResult, error) {
	body := map[string]any{"text": text}
	if host != "" {
		body["host"] = host
	}
	if cfg != nil {
		body["config"] = cfg
	}
	var res BrowserRedactionTestResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/redaction/test", body, &res)
	return res, err
}

// ListBrowserRedactionEvents fetches GET /api/v1/browser/redaction/events.
func (c *Client) ListBrowserRedactionEvents(ctx context.Context, limit int) ([]map[string]any, error) {
	pathStr := "/api/v1/browser/redaction/events"
	if limit > 0 {
		pathStr += "?limit=" + strconv.Itoa(limit)
	}
	var res struct {
		Items []map[string]any `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// ClearBrowserRedactionEvents clears redaction event history via DELETE /api/v1/browser/redaction/events.
func (c *Client) ClearBrowserRedactionEvents(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/browser/redaction/events", nil, nil)
}

// --- Integrations (External Web Links) APIs ---

// ListIntegrations fetches GET /api/v1/integrations.
func (c *Client) ListIntegrations(ctx context.Context) ([]IntegrationItem, error) {
	var res struct {
		Items []IntegrationItem `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/integrations", nil, &res)
	return res.Items, err
}

// CreateIntegration adds a sidebar web integration via POST /api/v1/integrations.
func (c *Client) CreateIntegration(ctx context.Context, item IntegrationItem) (IntegrationItem, error) {
	var res struct {
		Item IntegrationItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/integrations", item, &res)
	return res.Item, err
}

// UpdateIntegration updates an integration via PUT /api/v1/integrations/{id}.
func (c *Client) UpdateIntegration(ctx context.Context, id string, item IntegrationItem) (IntegrationItem, error) {
	var res struct {
		Item IntegrationItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/integrations/"+url.PathEscape(id), item, &res)
	return res.Item, err
}

// DeleteIntegration removes an integration via DELETE /api/v1/integrations/{id}.
func (c *Client) DeleteIntegration(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/integrations/"+url.PathEscape(id), nil, nil)
}

// FetchIntegrationMeta probes URL metadata & favicon via POST /api/v1/integrations/fetch-meta.
func (c *Client) FetchIntegrationMeta(ctx context.Context, rawURL string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/integrations/fetch-meta", map[string]any{"url": rawURL}, &res)
	return res, err
}

// --- Shortcuts Sync (persisted via /api/v1/plugins/settings configs["client:shortcuts"]) ---

// GetShortcutBindings reads persisted shortcut overrides merged over DefaultShortcuts.
func (c *Client) GetShortcutBindings(ctx context.Context) ([]ShortcutActionSpec, error) {
	specs := DefaultShortcuts()
	ps, err := c.GetPluginSettings(ctx)
	if err != nil {
		return specs, err
	}
	saved, ok := ps.Configs["client:shortcuts"]
	if !ok {
		return specs, nil
	}
	for i := range specs {
		if raw, exists := saved[specs[i].ID]; exists {
			if str, ok := raw.(string); ok {
				specs[i].Binding = str
			} else if raw == nil {
				specs[i].Binding = ""
			}
		}
	}
	return specs, nil
}

// SaveShortcutBindings persists shortcut bindings via PUT /api/v1/plugins/settings under configs["client:shortcuts"].
func (c *Client) SaveShortcutBindings(ctx context.Context, bindings map[string]string) error {
	cfg := make(map[string]any, len(bindings))
	for k, v := range bindings {
		cfg[k] = v
	}
	_, err := c.UpdatePluginSettings(ctx, PluginSettingsPatch{
		Configs: map[string]map[string]any{
			"client:shortcuts": cfg,
		},
	})
	return err
}

// --- Plugins & Extensions APIs ---

// ListExtensions fetches the full plugin catalog & dynamic page/viewer manifests via GET /api/v1/extensions.
func (c *Client) ListExtensions(ctx context.Context) ([]PluginSummary, error) {
	var res struct {
		Items []PluginSummary `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/extensions", nil, &res)
	return res.Items, err
}

// SetExtensionEnabled enables or disables an extension via POST /api/v1/extensions/{id}/enable.
// Handles HTTP 409 permission-grant responses without losing pending_permissions.
func (c *Client) SetExtensionEnabled(ctx context.Context, id string, enabled bool, grantPermissions []string) (SetExtensionEnabledResult, error) {
	payload := map[string]any{"enabled": enabled}
	if len(grantPermissions) > 0 {
		payload["grant_permissions"] = grantPermissions
	}
	var res SetExtensionEnabledResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/extensions/"+url.PathEscape(id)+"/enable", payload, &res)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict {
			if len(apiErr.RawBody) > 0 {
				_ = json.Unmarshal(apiErr.RawBody, &res)
			}
			res.RequiresPermissionGrant = true
			if res.Detail == "" {
				res.Detail = apiErr.Detail
			}
			return res, nil
		}
		return res, err
	}
	return res, nil
}

// RestartExtension restarts a process-backed extension via POST /api/v1/extensions/{id}/restart.
func (c *Client) RestartExtension(ctx context.Context, id string) (PluginSummary, error) {
	var res struct {
		Item PluginSummary `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/extensions/"+url.PathEscape(id)+"/restart", map[string]any{}, &res)
	return res.Item, err
}

// ReloadExtensions rescans installed extensions via POST /api/v1/extensions/reload.
func (c *Client) ReloadExtensions(ctx context.Context) ([]PluginSummary, error) {
	var res struct {
		Items []PluginSummary `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/extensions/reload", map[string]any{}, &res)
	return res.Items, err
}

// UninstallExtension removes an external extension via DELETE /api/v1/extensions/{id}.
func (c *Client) UninstallExtension(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/extensions/"+url.PathEscape(id), nil, nil)
}

// InstallExtensionFromPath installs an extension from a local directory via POST /api/v1/extensions/install.
func (c *Client) InstallExtensionFromPath(ctx context.Context, sourcePath string) (PluginSummary, error) {
	var res struct {
		Item PluginSummary `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/extensions/install", map[string]any{"source_path": sourcePath}, &res)
	return res.Item, err
}

// InstallExtensionFromRemote installs or upgrades an extension from a remote archive URL via POST /api/v1/extensions/install-remote.
func (c *Client) InstallExtensionFromRemote(ctx context.Context, downloadURL, sha256Hex, pluginID string) (PluginSummary, error) {
	payload := map[string]any{
		"download_url": strings.TrimSpace(downloadURL),
	}
	if s := strings.TrimSpace(sha256Hex); s != "" {
		payload["sha256"] = s
	}
	if pid := strings.TrimSpace(pluginID); pid != "" {
		payload["plugin_id"] = pid
	}
	var res struct {
		Item PluginSummary `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/extensions/install-remote", payload, &res)
	return res.Item, err
}

// InstallExtensionFromZipBytes uploads a .zip archive via multipart POST /api/v1/extensions/install.
func (c *Client) InstallExtensionFromZipBytes(ctx context.Context, filename string, data []byte) (PluginSummary, error) {
	if len(data) == 0 {
		return PluginSummary{}, errors.New("插件安装包为空")
	}
	name := strings.TrimSpace(filename)
	if name == "" {
		name = "plugin.zip"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		return PluginSummary{}, err
	}
	if _, err := io.Copy(fw, bytes.NewReader(data)); err != nil {
		return PluginSummary{}, err
	}
	if err := mw.Close(); err != nil {
		return PluginSummary{}, err
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/extensions/install", &buf, mw.FormDataContentType(), 64<<20)
	if err != nil {
		return PluginSummary{}, err
	}
	var res struct {
		Item PluginSummary `json:"item"`
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &res); err != nil {
			return PluginSummary{}, err
		}
	}
	return res.Item, nil
}

// GetExtensionConfig fetches GET /api/v1/extensions/{id}/config.
func (c *Client) GetExtensionConfig(ctx context.Context, id string) (ExtensionConfigResponse, error) {
	var res ExtensionConfigResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/extensions/"+url.PathEscape(id)+"/config", nil, &res)
	return res, err
}

// UpdateExtensionConfig saves PUT /api/v1/extensions/{id}/config.
func (c *Client) UpdateExtensionConfig(ctx context.Context, id string, values map[string]any, secrets map[string]string) (ExtensionConfigResponse, error) {
	body := map[string]any{}
	if values != nil {
		body["values"] = values
	}
	if len(secrets) > 0 {
		body["secrets"] = secrets
	}
	var res ExtensionConfigResponse
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/extensions/"+url.PathEscape(id)+"/config", body, &res)
	return res, err
}

// TestExtensionEndpoint invokes a plugin's declarative settings.test_endpoint via POST /api/v1/ext/{id}/{endpoint}.
func (c *Client) TestExtensionEndpoint(ctx context.Context, id, endpoint string, values map[string]any, secrets map[string]string) (ExtensionTestResult, error) {
	cleanEP := strings.TrimLeft(strings.TrimSpace(endpoint), "/")
	pathStr := "/api/v1/ext/" + url.PathEscape(id)
	if cleanEP != "" {
		pathStr += "/" + cleanEP
	}
	body := map[string]any{}
	if values != nil {
		body["values"] = values
	}
	if len(secrets) > 0 {
		body["secrets"] = secrets
	}
	var res ExtensionTestResult
	err := c.doJSON(ctx, http.MethodPost, pathStr, body, &res)
	return res, err
}

// GetExtensionMarketplace fetches GET /api/v1/extensions/marketplace.
func (c *Client) GetExtensionMarketplace(ctx context.Context) ([]MarketplacePluginEntry, error) {
	var res struct {
		Items []MarketplacePluginEntry `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/extensions/marketplace", nil, &res)
	return res.Items, err
}

// GetPluginSettings fetches built-in plugin toggles & configs via GET /api/v1/plugins/settings.
func (c *Client) GetPluginSettings(ctx context.Context) (PluginSettingsView, error) {
	var res PluginSettingsView
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/settings", nil, &res)
	if res.Enabled == nil {
		res.Enabled = map[string]bool{}
	}
	if res.Configs == nil {
		res.Configs = map[string]map[string]any{}
	}
	return res, err
}

// UpdatePluginSettings persists built-in plugin toggles & configs via PUT /api/v1/plugins/settings.
func (c *Client) UpdatePluginSettings(ctx context.Context, patch PluginSettingsPatch) (PluginSettingsView, error) {
	var res PluginSettingsView
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/plugins/settings", patch, &res)
	if res.Enabled == nil {
		res.Enabled = map[string]bool{}
	}
	if res.Configs == nil {
		res.Configs = map[string]map[string]any{}
	}
	return res, err
}

// --- Diagnostics & Telemetry APIs ---

// GetClientPerfSummary fetches client/server performance diagnostics via GET /api/v1/telemetry/client-perf.
func (c *Client) GetClientPerfSummary(ctx context.Context, limit int) (ClientPerfSummary, error) {
	pathStr := "/api/v1/telemetry/client-perf"
	if limit > 0 {
		pathStr += "?limit=" + strconv.Itoa(limit)
	}
	var res ClientPerfSummary
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// SubmitClientPerf reports client telemetry via POST /api/v1/telemetry/client-perf.
func (c *Client) SubmitClientPerf(ctx context.Context, payload map[string]any) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/telemetry/client-perf", payload, nil)
}

// ResetClientPerf clears stored performance telemetry via DELETE /api/v1/telemetry/client-perf.
func (c *Client) ResetClientPerf(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/telemetry/client-perf", nil, nil)
}

// GetClientPerfDashboard fetches the rich diagnostics dashboard via GET /api/v1/telemetry/client-perf/dashboard.
func (c *Client) GetClientPerfDashboard(ctx context.Context) (map[string]any, error) {
	return c.GetClientPerfDashboardWithHours(ctx, 0)
}

// GetClientPerfDashboardWithHours fetches GET /api/v1/telemetry/client-perf/dashboard?hours=N.
func (c *Client) GetClientPerfDashboardWithHours(ctx context.Context, hours int) (map[string]any, error) {
	pathStr := "/api/v1/telemetry/client-perf/dashboard"
	if hours > 0 {
		pathStr += "?hours=" + strconv.Itoa(hours)
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// --- App Version & Updates APIs ---

// GetUpdateStatus fetches current build info and update state via GET /api/v1/services/updates/status.
func (c *Client) GetUpdateStatus(ctx context.Context) (AppUpdateStatus, error) {
	var res AppUpdateStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/updates/status", nil, &res)
	return res, err
}

// CheckForUpdates checks GitHub Releases via POST /api/v1/services/updates/check.
func (c *Client) CheckForUpdates(ctx context.Context) (AppUpdateStatus, error) {
	var res AppUpdateStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/updates/check", map[string]any{}, &res)
	return res, err
}

// DownloadUpdate initiates update package download via POST /api/v1/services/updates/download.
func (c *Client) DownloadUpdate(ctx context.Context) (AppUpdateStatus, error) {
	var res AppUpdateStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/updates/download", map[string]any{}, &res)
	return res, err
}

// ApplyUpdate applies a verified staged update and restarts the app kernel via POST /api/v1/services/updates/apply.
// Backend strictly validates {"confirm": true, "desktop_pid"?: int} with DisallowUnknownFields.
func (c *Client) ApplyUpdate(ctx context.Context, desktopPID int) (AppUpdateStatus, error) {
	body := map[string]any{"confirm": true}
	if desktopPID > 0 {
		body["desktop_pid"] = desktopPID
	}
	var res AppUpdateStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/updates/apply", body, &res)
	return res, err
}

// SaveUpdateConfig updates release check configuration via PUT /api/v1/services/updates/config.
func (c *Client) SaveUpdateConfig(ctx context.Context, cfg AppUpdateConfig) (AppUpdateStatus, error) {
	var res AppUpdateStatus
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/services/updates/config", cfg, &res)
	return res, err
}

// --- Connections (SSH / WSL / Local) APIs ---

// GetConnections fetches GET /api/v1/connections.
func (c *Client) GetConnections(ctx context.Context) (ConnectionsSnapshot, error) {
	var res ConnectionsSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/connections", nil, &res)
	return res, err
}

// ListEnvironments fetches local, WSL, and SSH environments via GET /api/v1/environments.
func (c *Client) ListEnvironments(ctx context.Context) ([]EnvironmentInfo, error) {
	var res struct {
		Items []EnvironmentInfo `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/environments", nil, &res)
	return res.Items, err
}

// DiscoverEnvironment probes installed agents on an environment via POST /api/v1/environments/{id}/discover.
func (c *Client) DiscoverEnvironment(ctx context.Context, envID string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/environments/"+url.PathEscape(envID)+"/discover", map[string]any{}, &res)
	return res, err
}

// EnvironmentAgentAction connects or disconnects an agent on an environment via POST /api/v1/environments/{envID}/agents/{kind}/{action}.
func (c *Client) EnvironmentAgentAction(ctx context.Context, envID, kind, action string, confirmActive bool) (map[string]any, error) {
	var res map[string]any
	pathStr := "/api/v1/environments/" + url.PathEscape(envID) + "/agents/" + url.PathEscape(kind) + "/" + url.PathEscape(action)
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{"confirm_active": confirmActive}, &res)
	return res, err
}

// SaveSSHConnection creates or updates an SSH connection via PUT /api/v1/connections/ssh or PUT /api/v1/connections/ssh/{id}.
func (c *Client) SaveSSHConnection(ctx context.Context, connID string, payload map[string]any) (map[string]any, error) {
	pathStr := "/api/v1/connections/ssh"
	if strings.TrimSpace(connID) != "" {
		pathStr += "/" + url.PathEscape(connID)
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPut, pathStr, payload, &res)
	return res, err
}

// TestSSHConnection tests SSH connectivity via POST /api/v1/connections/ssh/test or POST /api/v1/connections/ssh/{id}/test.
func (c *Client) TestSSHConnection(ctx context.Context, connID string, payload map[string]any) (map[string]any, error) {
	pathStr := "/api/v1/connections/ssh/test"
	if strings.TrimSpace(connID) != "" {
		pathStr = "/api/v1/connections/ssh/" + url.PathEscape(connID) + "/test"
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, pathStr, payload, &res)
	return res, err
}

// ConnectSSHConnection connects an SSH target via POST /api/v1/connections/ssh/{id}/connect.
func (c *Client) ConnectSSHConnection(ctx context.Context, connID string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/connections/ssh/"+url.PathEscape(connID)+"/connect", map[string]any{}, &res)
	return res, err
}

// DisconnectSSHConnection disconnects an SSH target via POST /api/v1/connections/ssh/{id}/disconnect.
func (c *Client) DisconnectSSHConnection(ctx context.Context, connID string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/connections/ssh/"+url.PathEscape(connID)+"/disconnect", map[string]any{}, &res)
	return res, err
}

// DeleteSSHConnection removes an SSH target via DELETE /api/v1/connections/ssh/{id}.
func (c *Client) DeleteSSHConnection(ctx context.Context, connID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/connections/ssh/"+url.PathEscape(connID), nil, nil)
}

// GetAgentUpgradeTargets inspects installed Agent versions across local & SSH nodes via GET /api/v1/agents/upgrade/targets.
func (c *Client) GetAgentUpgradeTargets(ctx context.Context) ([]AgentUpgradeTarget, error) {
	var res struct {
		Items []AgentUpgradeTarget `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agents/upgrade/targets", nil, &res)
	return res.Items, err
}

// StartAgentUpgradeJob starts a batch Agent CLI upgrade job via POST /api/v1/agents/upgrade/jobs.
func (c *Client) StartAgentUpgradeJob(ctx context.Context, agentIDs []string, title string) (AgentUpgradeJob, error) {
	var res AgentUpgradeJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agents/upgrade/jobs", map[string]any{
		"agent_ids": agentIDs,
		"title":     title,
	}, &res)
	return res, err
}

// ListAgentUpgradeJobs lists server-side Agent upgrade jobs via GET /api/v1/agents/upgrade/jobs.
func (c *Client) ListAgentUpgradeJobs(ctx context.Context) ([]AgentUpgradeJob, error) {
	var res struct {
		Items []AgentUpgradeJob `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agents/upgrade/jobs", nil, &res)
	return res.Items, err
}

// CancelAgentUpgradeJob cancels a running Agent upgrade job via POST /api/v1/agents/upgrade/jobs/{id}/cancel.
func (c *Client) CancelAgentUpgradeJob(ctx context.Context, jobID string) (bool, error) {
	var res struct {
		Cancelled bool `json:"cancelled"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agents/upgrade/jobs/"+url.PathEscape(jobID)+"/cancel", map[string]any{}, &res)
	return res.Cancelled, err
}

// --- Skills, Toolchain & RTK APIs ---

// ListSkillTargets fetches GET /api/v1/skills/targets.
func (c *Client) ListSkillTargets(ctx context.Context) ([]CapabilityTarget, error) {
	var res struct {
		Targets []CapabilityTarget `json:"targets"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/targets", nil, &res)
	return res.Targets, err
}

// ListTargetSkills fetches installed skills on a target via GET /api/v1/skills/target/{id}.
func (c *Client) ListTargetSkills(ctx context.Context, targetID string) ([]SessionSkill, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res struct {
		TargetID string         `json:"target_id"`
		Skills   []SessionSkill `json:"skills"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/target/"+url.PathEscape(targetID), nil, &res)
	return res.Skills, err
}

// SearchSkills searches installable skills via GET /api/v1/skills/search?q=...
func (c *Client) SearchSkills(ctx context.Context, query string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/search?q="+url.QueryEscape(query), nil, &res)
	return res, err
}

// InstallSkill installs a skill onto targets via POST /api/v1/skills/install.
func (c *Client) InstallSkill(ctx context.Context, targetIDs []string, packageSource, skillName string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/install", map[string]any{
		"target_ids":     targetIDs,
		"package_source": packageSource,
		"skill_name":     skillName,
	}, &res)
	return res, err
}

// RemoveSkill removes a skill from a target via POST /api/v1/skills/remove.
func (c *Client) RemoveSkill(ctx context.Context, targetID, skillName string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/remove", map[string]any{
		"target_id":  targetID,
		"skill_name": skillName,
	}, &res)
	return res, err
}

// --- Capability Center (/api/v1/capabilities/*) & MCP Gateway (/api/v1/mcp-gateway/*) ---

// ListCapabilityTargets fetches managed capability environments via GET /api/v1/capabilities/targets.
func (c *Client) ListCapabilityTargets(ctx context.Context) ([]CapabilityTarget, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/capabilities/targets", nil, &raw); err != nil {
		return nil, err
	}
	var list []CapabilityTarget
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Targets []CapabilityTarget `json:"targets"`
		Items   []CapabilityTarget `json:"items"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, err
	}
	if len(wrapped.Targets) > 0 {
		return wrapped.Targets, nil
	}
	return wrapped.Items, nil
}

// GetCapabilitySummary fetches GET /api/v1/capabilities/summary?target_id=...
func (c *Client) GetCapabilitySummary(ctx context.Context, targetID string) (CapabilitySummary, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res CapabilitySummary
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/capabilities/summary?target_id="+url.QueryEscape(targetID), nil, &res)
	return res, err
}

// DispatchCapabilities executes a synchronous capability dispatch via POST /api/v1/capabilities/dispatch.
func (c *Client) DispatchCapabilities(ctx context.Context, req CapabilityDispatchRequest) (CapabilityDispatchResult, error) {
	var res CapabilityDispatchResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/dispatch", req, &res)
	return res, err
}

// StartCapabilityDispatchJob enqueues an asynchronous multi-item dispatch job via POST /api/v1/capabilities/dispatch/jobs.
func (c *Client) StartCapabilityDispatchJob(ctx context.Context, req CapabilityDispatchJobRequest) (CapabilityDispatchJob, error) {
	var res CapabilityDispatchJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/dispatch/jobs", req, &res)
	return res, err
}

// ListCapabilityDispatchJobs lists recent & running dispatch jobs via GET /api/v1/capabilities/dispatch/jobs.
func (c *Client) ListCapabilityDispatchJobs(ctx context.Context) ([]CapabilityDispatchJob, error) {
	var res struct {
		Jobs []CapabilityDispatchJob `json:"jobs"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/capabilities/dispatch/jobs", nil, &res)
	return res.Jobs, err
}

// ClearCapabilityDispatchJobs clears finished dispatch jobs via POST /api/v1/capabilities/dispatch/jobs/clear.
func (c *Client) ClearCapabilityDispatchJobs(ctx context.Context) ([]CapabilityDispatchJob, error) {
	var res struct {
		Cleared int                     `json:"cleared"`
		Jobs    []CapabilityDispatchJob `json:"jobs"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/dispatch/jobs/clear", map[string]any{}, &res)
	return res.Jobs, err
}

// SearchMarketCapabilities searches global skills via GET /api/v1/skills/search?q=...
func (c *Client) SearchMarketCapabilities(ctx context.Context, query string) (MarketSkillSearchResult, error) {
	var res MarketSkillSearchResult
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/skills/search?q="+url.QueryEscape(query), nil, &res)
	return res, err
}

// InstallCapabilitySkill installs a skill package onto one or more target nodes via POST /api/v1/skills/install.
func (c *Client) InstallCapabilitySkill(ctx context.Context, req SkillInstallRequest) (SkillInstallResponse, error) {
	var res SkillInstallResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/install", req, &res)
	return res, err
}

// UninstallCapabilitySkill removes a skill from a target node via POST /api/v1/skills/remove.
func (c *Client) UninstallCapabilitySkill(ctx context.Context, targetID, skillName string) (SkillRemoveResult, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res SkillRemoveResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/skills/remove", map[string]any{
		"target_id":  targetID,
		"skill_name": skillName,
	}, &res)
	return res, err
}

// UpdateCapabilityMCP updates (save/toggle/delete) an agent MCP server via POST /api/v1/capabilities/mcp/update.
func (c *Client) UpdateCapabilityMCP(ctx context.Context, req CapabilityMCPUpdateRequest) (CapabilityMCPUpdateResult, error) {
	var res CapabilityMCPUpdateResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/mcp/update", req, &res)
	return res, err
}

// UpsertCapabilityMCP creates or edits an agent MCP server configuration.
func (c *Client) UpsertCapabilityMCP(ctx context.Context, targetID, agent string, server map[string]any) (CapabilityMCPUpdateResult, error) {
	return c.UpdateCapabilityMCP(ctx, CapabilityMCPUpdateRequest{
		TargetID: targetID,
		Agent:    agent,
		Action:   "save",
		Server:   server,
	})
}

// ToggleCapabilityMCP enables or disables an agent MCP server configuration.
func (c *Client) ToggleCapabilityMCP(ctx context.Context, targetID, agent, name string, enabled bool) (CapabilityMCPUpdateResult, error) {
	return c.UpdateCapabilityMCP(ctx, CapabilityMCPUpdateRequest{
		TargetID: targetID,
		Agent:    agent,
		Action:   "toggle",
		Server:   map[string]any{"name": name, "enabled": enabled},
	})
}

// DeleteCapabilityMCP deletes an agent MCP server configuration.
func (c *Client) DeleteCapabilityMCP(ctx context.Context, targetID, agent, name string) (CapabilityMCPUpdateResult, error) {
	return c.UpdateCapabilityMCP(ctx, CapabilityMCPUpdateRequest{
		TargetID: targetID,
		Agent:    agent,
		Action:   "delete",
		Server:   map[string]any{"name": name},
	})
}

// PingCapabilityMCP probes an agent MCP server via POST /api/v1/capabilities/mcp/ping.
func (c *Client) PingCapabilityMCP(ctx context.Context, targetID string, server map[string]any) (CapabilityMCPPingResult, error) {
	var res CapabilityMCPPingResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/mcp/ping", map[string]any{
		"target_id": targetID,
		"server":    server,
	}, &res)
	return res, err
}

// UpdateCapabilityPlugin toggles, installs, imports, or uninstalls an Agent plugin via POST /api/v1/capabilities/plugins/update.
func (c *Client) UpdateCapabilityPlugin(ctx context.Context, req CapabilityPluginUpdateRequest) (CapabilityPluginUpdateResult, error) {
	var res CapabilityPluginUpdateResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/plugins/update", req, &res)
	return res, err
}

// UpdateCapabilityMarketplace adds, pulls, or deletes a marketplace source via POST /api/v1/capabilities/marketplaces/update.
func (c *Client) UpdateCapabilityMarketplace(ctx context.Context, req CapabilityMarketplaceUpdateRequest) (CapabilityMarketplaceUpdateResult, error) {
	var res CapabilityMarketplaceUpdateResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/capabilities/marketplaces/update", req, &res)
	return res, err
}

// GetMCPGatewayState fetches full MCP gateway state (settings, network, services, logs) via GET /api/v1/mcp-gateway/state.
func (c *Client) GetMCPGatewayState(ctx context.Context) (MCPGatewayState, error) {
	var res MCPGatewayState
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/mcp-gateway/state", nil, &res)
	return res, err
}

// ListMCPGatewayServers returns all configured upstream MCP gateway services.
func (c *Client) ListMCPGatewayServers(ctx context.Context) ([]MCPGatewayService, error) {
	st, err := c.GetMCPGatewayState(ctx)
	return st.Services, err
}

// UpdateMCPGatewaySettings updates custom cross-machine base URL via PATCH /api/v1/mcp-gateway/settings.
func (c *Client) UpdateMCPGatewaySettings(ctx context.Context, customBaseURL string) (MCPGatewaySettings, MCPGatewayNetworkInfo, error) {
	var res struct {
		Settings MCPGatewaySettings    `json:"settings"`
		Network  MCPGatewayNetworkInfo `json:"network"`
	}
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/mcp-gateway/settings", map[string]any{
		"custom_base_url": customBaseURL,
	}, &res)
	return res.Settings, res.Network, err
}

// CreateMCPGatewayService creates a managed MCP gateway route via POST /api/v1/mcp-gateway/services.
func (c *Client) CreateMCPGatewayService(ctx context.Context, req MCPGatewayCreateRequest) (MCPGatewayService, error) {
	var res MCPGatewayService
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/services", req, &res)
	return res, err
}

// UpdateMCPGatewayService updates a managed MCP gateway route via PATCH /api/v1/mcp-gateway/services/{id}.
func (c *Client) UpdateMCPGatewayService(ctx context.Context, id string, req MCPGatewayUpdateRequest) (MCPGatewayService, error) {
	var res MCPGatewayService
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/mcp-gateway/services/"+url.PathEscape(id), req, &res)
	return res, err
}

// DeleteMCPGatewayService deletes a managed MCP gateway route via DELETE /api/v1/mcp-gateway/services/{id}.
func (c *Client) DeleteMCPGatewayService(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/mcp-gateway/services/"+url.PathEscape(id), nil, nil)
}

// SwitchMCPGatewayAccount hot-switches the active upstream account via POST /api/v1/mcp-gateway/services/{id}/switch-account.
func (c *Client) SwitchMCPGatewayAccount(ctx context.Context, serviceID, accountID string) (MCPGatewayService, error) {
	var res MCPGatewayService
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/services/"+url.PathEscape(serviceID)+"/switch-account", map[string]any{
		"account_id": accountID,
	}, &res)
	return res, err
}

// RotateMCPGatewayToken rotates a gateway service bearer token via POST /api/v1/mcp-gateway/services/{id}/rotate-token.
func (c *Client) RotateMCPGatewayToken(ctx context.Context, serviceID string) (MCPGatewayRotateTokenResult, error) {
	var res MCPGatewayRotateTokenResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/services/"+url.PathEscape(serviceID)+"/rotate-token", map[string]any{}, &res)
	return res, err
}

// GetMCPGatewayToken retrieves token and snippet URLs via GET /api/v1/mcp-gateway/services/{id}/token.
func (c *Client) GetMCPGatewayToken(ctx context.Context, serviceID string) (MCPGatewayTokenInfo, error) {
	var res MCPGatewayTokenInfo
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/mcp-gateway/services/"+url.PathEscape(serviceID)+"/token", nil, &res)
	return res, err
}

// ProbeMCPGatewayService probes an upstream gateway service (optionally a specific account) via POST /api/v1/mcp-gateway/services/{id}/probe.
func (c *Client) ProbeMCPGatewayService(ctx context.Context, serviceID, accountID string) (MCPGatewayProbeResult, error) {
	payload := map[string]any{}
	if strings.TrimSpace(accountID) != "" {
		payload["account_id"] = accountID
	}
	var res MCPGatewayProbeResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/services/"+url.PathEscape(serviceID)+"/probe", payload, &res)
	return res, err
}

// DispatchMCPGatewayService writes a gateway MCP entry onto target agents via POST /api/v1/mcp-gateway/services/{id}/dispatch.
func (c *Client) DispatchMCPGatewayService(ctx context.Context, serviceID string, req MCPGatewayDispatchRequest) (MCPGatewayDispatchResponse, error) {
	var res MCPGatewayDispatchResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/services/"+url.PathEscape(serviceID)+"/dispatch", req, &res)
	return res, err
}

// ImportMCPGatewayService imports an existing HTTP MCP from an agent config via POST /api/v1/mcp-gateway/import.
func (c *Client) ImportMCPGatewayService(ctx context.Context, req MCPGatewayImportRequest) (MCPGatewayImportResponse, error) {
	var res MCPGatewayImportResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/import", req, &res)
	return res, err
}

// ClearMCPGatewayLogs clears MCP gateway proxy call logs via POST /api/v1/mcp-gateway/logs/clear.
func (c *Client) ClearMCPGatewayLogs(ctx context.Context, serviceID string) error {
	payload := map[string]any{}
	if strings.TrimSpace(serviceID) != "" {
		payload["service_id"] = serviceID
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/mcp-gateway/logs/clear", payload, nil)
}

// --- Toolchain / Local Runtimes Types & APIs (/api/v1/toolchain/*) ---

// ToolchainTarget describes a local, WSL, or SSH environment target for toolchain inspection/installation.
type ToolchainTarget struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // local | wsl | ssh
	Name         string `json:"name"`
	OS           string `json:"os,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	Distro       string `json:"distro,omitempty"`
}

// ToolchainRecipe describes an official or built-in install recipe for one tool or Agent.
type ToolchainRecipe struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Mode         string `json:"mode"` // background | interactive
	Command      string `json:"command"`
	Shell        string `json:"shell,omitempty"`
	RequiresSudo bool   `json:"requires_sudo,omitempty"`
	Note         string `json:"note,omitempty"`
}

// ToolchainItemStatus represents one detected tool or Agent runtime in EnvironmentReport.
type ToolchainItemStatus struct {
	ID                    string            `json:"id"`
	Kind                  string            `json:"kind"`            // tool | agent
	Group                 string            `json:"group,omitempty"` // core | extra
	PluginID              string            `json:"plugin_id,omitempty"`
	Name                  string            `json:"name"`
	Description           string            `json:"description"`
	Installed             bool              `json:"installed"`
	InPath                bool              `json:"in_path"`
	PathHint              string            `json:"path_hint,omitempty"`
	Readiness             string            `json:"readiness"` // missing | needs_setup | ready | broken
	ReadinessDetail       string            `json:"readiness_detail,omitempty"`
	AuthConfigured        *bool             `json:"auth_configured,omitempty"`
	Version               string            `json:"version,omitempty"`
	Executable            string            `json:"executable,omitempty"`
	CustomExecutable      string            `json:"custom_executable,omitempty"`
	ConfiguredExecutable  string            `json:"configured_executable,omitempty"`
	RegisteredInDaemon    *bool             `json:"registered_in_daemon,omitempty"`
	RequiresDaemonRestart bool              `json:"requires_daemon_restart,omitempty"`
	Dependencies          []string          `json:"dependencies,omitempty"`
	MissingDependencies   []string          `json:"missing_dependencies,omitempty"`
	AuthCommand           string            `json:"auth_command,omitempty"`
	AuthHint              string            `json:"auth_hint,omitempty"`
	DocsURL               string            `json:"docs_url,omitempty"`
	Recipes               []ToolchainRecipe `json:"recipes"`
	Detail                string            `json:"detail,omitempty"`
}

// ToolchainReport matches GET /api/v1/toolchain/status.
type ToolchainReport struct {
	EnvironmentID string                `json:"environment_id"`
	TargetKind    string                `json:"target_kind"`
	TargetName    string                `json:"target_name"`
	OS            string                `json:"os"`
	Arch          string                `json:"arch,omitempty"`
	CheckedAt     string                `json:"checked_at"`
	Items         []ToolchainItemStatus `json:"items"`
}

// ToolchainNetworkProfile stores persistent proxy & mirror settings for toolchain downloads.
type ToolchainNetworkProfile struct {
	ProxyURL string `json:"proxy_url"`
	Mirror   string `json:"mirror"`
}

// ToolchainNetworkSettings matches GET/PUT /api/v1/toolchain/network.
type ToolchainNetworkSettings struct {
	Default       ToolchainNetworkProfile            `json:"default"`
	ByEnvironment map[string]ToolchainNetworkProfile `json:"by_environment,omitempty"`
}

// ToolchainInstallRequest matches POST /api/v1/toolchain/install/jobs.
type ToolchainInstallRequest struct {
	EnvironmentID string   `json:"environment_id"`
	ToolIDs       []string `json:"tool_ids"`
	RecipeID      string   `json:"recipe_id,omitempty"`
	CustomCommand string   `json:"custom_command,omitempty"`
	IncludeDeps   bool     `json:"include_deps"`
	ProxyURL      string   `json:"proxy_url,omitempty"`
	Mirror        string   `json:"mirror,omitempty"`
	SaveNetwork   bool     `json:"save_network,omitempty"`
	Title         string   `json:"title,omitempty"`
}

// ToolchainInstallJob matches GET/POST /api/v1/toolchain/install/jobs responses.
type ToolchainInstallJob struct {
	ID            string           `json:"id"`
	Title         string           `json:"title"`
	EnvironmentID string           `json:"environment_id"`
	ToolIDs       []string         `json:"tool_ids"`
	Status        string           `json:"status"` // running | completed | failed | cancelled
	Detail        string           `json:"detail"`
	Log           string           `json:"log"`
	CreatedAt     string           `json:"created_at"`
	Current       int              `json:"current"`
	Total         int              `json:"total"`
	Target        string           `json:"target"`
	Report        *ToolchainReport `json:"report,omitempty"`
}

// ToolchainValidateResult matches POST /api/v1/toolchain/validate.
type ToolchainValidateResult struct {
	Valid        bool   `json:"valid"`
	ResolvedPath string `json:"resolved_path,omitempty"`
	Version      string `json:"version,omitempty"`
	Output       string `json:"output,omitempty"`
	Error        string `json:"error,omitempty"`
}

// ToolchainSaveExecutableResult matches PUT /api/v1/toolchain/executable.
type ToolchainSaveExecutableResult struct {
	Saved                 bool                `json:"saved"`
	DaemonReloaded        bool                `json:"daemon_reloaded,omitempty"`
	RequiresDaemonRestart bool                `json:"requires_daemon_restart"`
	Message               string              `json:"message"`
	Item                  ToolchainItemStatus `json:"item"`
}

// ListToolchainTargets fetches GET /api/v1/toolchain/targets.
func (c *Client) ListToolchainTargets(ctx context.Context) (json.RawMessage, error) {
	var res json.RawMessage
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/targets", nil, &res)
	return res, err
}

// ListToolchainTargetItems fetches GET /api/v1/toolchain/targets and decodes typed targets.
func (c *Client) ListToolchainTargetItems(ctx context.Context) ([]ToolchainTarget, error) {
	raw, err := c.ListToolchainTargets(ctx)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Items []ToolchainTarget `json:"items"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Items != nil {
		return wrapped.Items, nil
	}
	var direct []ToolchainTarget
	if err := json.Unmarshal(raw, &direct); err == nil {
		return direct, nil
	}
	return nil, nil
}

// GetToolchainStatus fetches GET /api/v1/toolchain/status?environment=...
func (c *Client) GetToolchainStatus(ctx context.Context, envID string) (map[string]any, error) {
	pathStr := "/api/v1/toolchain/status"
	if strings.TrimSpace(envID) != "" {
		pathStr += "?environment=" + url.QueryEscape(strings.TrimSpace(envID))
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetToolchainReport fetches typed environment toolchain status via GET /api/v1/toolchain/status.
func (c *Client) GetToolchainReport(ctx context.Context, envID string, refresh bool) (ToolchainReport, error) {
	q := url.Values{}
	if id := strings.TrimSpace(envID); id != "" {
		q.Set("environment", id)
	} else {
		q.Set("environment", "local")
	}
	if refresh {
		q.Set("refresh", "1")
	}
	var res ToolchainReport
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/status?"+q.Encode(), nil, &res)
	return res, err
}

// GetToolchainAgentEngines fetches GET /api/v1/toolchain/agent-engines.
func (c *Client) GetToolchainAgentEngines(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/agent-engines", nil, &res)
	return res, err
}

// GetToolchainNetwork fetches GET /api/v1/toolchain/network.
func (c *Client) GetToolchainNetwork(ctx context.Context) (ToolchainNetworkSettings, error) {
	var res ToolchainNetworkSettings
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/network", nil, &res)
	return res, err
}

// SaveToolchainNetwork saves default or per-environment proxy/mirror via PUT /api/v1/toolchain/network.
func (c *Client) SaveToolchainNetwork(ctx context.Context, envID, proxyURL, mirror string) (ToolchainNetworkSettings, error) {
	if strings.TrimSpace(envID) == "" {
		envID = "default"
	}
	var res ToolchainNetworkSettings
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/toolchain/network", map[string]any{
		"environment_id": envID,
		"proxy_url":      strings.TrimSpace(proxyURL),
		"mirror":         strings.TrimSpace(mirror),
	}, &res)
	return res, err
}

// StartToolchainInstallJob launches an install job via POST /api/v1/toolchain/install/jobs.
func (c *Client) StartToolchainInstallJob(ctx context.Context, req ToolchainInstallRequest) (ToolchainInstallJob, error) {
	if strings.TrimSpace(req.EnvironmentID) == "" {
		req.EnvironmentID = "local"
	}
	var res ToolchainInstallJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/toolchain/install/jobs", req, &res)
	return res, err
}

// ListToolchainInstallJobs lists recent install jobs via GET /api/v1/toolchain/install/jobs.
func (c *Client) ListToolchainInstallJobs(ctx context.Context) ([]ToolchainInstallJob, error) {
	var res struct {
		Items []ToolchainInstallJob `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/install/jobs", nil, &res)
	return res.Items, err
}

// GetToolchainInstallJob polls one install job via GET /api/v1/toolchain/install/jobs/{id}.
func (c *Client) GetToolchainInstallJob(ctx context.Context, jobID string) (ToolchainInstallJob, error) {
	var res ToolchainInstallJob
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/toolchain/install/jobs/"+url.PathEscape(jobID), nil, &res)
	return res, err
}

// CancelToolchainInstallJob cancels a running install job via POST /api/v1/toolchain/install/jobs/{id}/cancel.
func (c *Client) CancelToolchainInstallJob(ctx context.Context, jobID string) (ToolchainInstallJob, error) {
	var res ToolchainInstallJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/toolchain/install/jobs/"+url.PathEscape(jobID)+"/cancel", map[string]any{}, &res)
	return res, err
}

// ValidateToolchainExecutable checks an executable path via POST /api/v1/toolchain/validate.
func (c *Client) ValidateToolchainExecutable(ctx context.Context, envID, toolID, execPath string) (ToolchainValidateResult, error) {
	if strings.TrimSpace(envID) == "" {
		envID = "local"
	}
	var res ToolchainValidateResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/toolchain/validate", map[string]any{
		"environment_id": envID,
		"tool_id":        toolID,
		"path":           strings.TrimSpace(execPath),
	}, &res)
	return res, err
}

// SaveToolchainExecutable validates and persists a custom executable path via PUT /api/v1/toolchain/executable.
func (c *Client) SaveToolchainExecutable(ctx context.Context, envID, toolID, execPath string) (ToolchainSaveExecutableResult, error) {
	if strings.TrimSpace(envID) == "" {
		envID = "local"
	}
	var res ToolchainSaveExecutableResult
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/toolchain/executable", map[string]any{
		"environment_id": envID,
		"tool_id":        toolID,
		"path":           strings.TrimSpace(execPath),
	}, &res)
	return res, err
}

// GetRTKStatus fetches RTK installation, hooks, and token-savings stats via GET /api/v1/rtk/{target_id}?days=...
func (c *Client) GetRTKStatus(ctx context.Context, targetID string, days int) (RTKStatus, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	pathStr := "/api/v1/rtk/" + url.PathEscape(targetID)
	if days > 0 {
		pathStr += "?days=" + strconv.Itoa(days)
	}
	var res RTKStatus
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// InstallRTK installs RTK on a target via POST /api/v1/rtk/{target_id}/install.
func (c *Client) InstallRTK(ctx context.Context, targetID string) (RTKStatus, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res RTKStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/rtk/"+url.PathEscape(targetID)+"/install", map[string]any{}, &res)
	return res, err
}

// UpgradeRTK upgrades RTK on a target via POST /api/v1/rtk/{target_id}/upgrade.
func (c *Client) UpgradeRTK(ctx context.Context, targetID string) (RTKStatus, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res RTKStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/rtk/"+url.PathEscape(targetID)+"/upgrade", map[string]any{}, &res)
	return res, err
}

// SetRTKAgentEnabled toggles RTK for a specific agent via PUT /api/v1/rtk/{target_id}/agents/{agent}.
func (c *Client) SetRTKAgentEnabled(ctx context.Context, targetID, agent string, enabled bool) (RTKStatus, error) {
	if strings.TrimSpace(targetID) == "" {
		targetID = "local"
	}
	var res RTKStatus
	pathStr := "/api/v1/rtk/" + url.PathEscape(targetID) + "/agents/" + url.PathEscape(agent)
	err := c.doJSON(ctx, http.MethodPut, pathStr, map[string]any{"enabled": enabled}, &res)
	return res, err
}

// --- Network & Auth APIs ---

// GetNetworkConfig fetches GET /api/v1/network/config.
func (c *Client) GetNetworkConfig(ctx context.Context) (NetworkConfig, error) {
	var res NetworkConfig
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/network/config", nil, &res)
	return res, err
}

// SaveNetworkConfig updates POST /api/v1/network/config.
func (c *Client) SaveNetworkConfig(ctx context.Context, publicURL string, allowedOrigins []string) (NetworkConfig, error) {
	var res NetworkConfig
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/network/config", map[string]any{
		"public_url":      publicURL,
		"allowed_origins": allowedOrigins,
	}, &res)
	return res, err
}

// GetAuthSession checks whether the current browser/client session is authenticated via GET /api/v1/auth/session.
func (c *Client) GetAuthSession(ctx context.Context) (bool, error) {
	var res struct {
		Authenticated bool `json:"authenticated"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/auth/session", nil, &res)
	return res.Authenticated, err
}

// --- Idle Reconnect APIs (/api/v1/connections/idle-reconnect*) ---

// GetIdleReconnect fetches GET /api/v1/connections/idle-reconnect via standard c.doJSON
// (supports both desktop absolute URLs and WASM same-origin relative URLs).
func (c *Client) GetIdleReconnect(ctx context.Context) (IdleReconnectStatusResponse, error) {
	var res IdleReconnectStatusResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/connections/idle-reconnect", nil, &res)
	return res, err
}

// SaveIdleReconnect updates PUT /api/v1/connections/idle-reconnect with canonical min_idle_min JSON.
func (c *Client) SaveIdleReconnect(ctx context.Context, cfg IdleReconnectSettings) (IdleReconnectStatusResponse, error) {
	var res IdleReconnectStatusResponse
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/connections/idle-reconnect", cfg, &res)
	return res, err
}

// RunIdleReconnect triggers an immediate manual idle-reconnect sweep via POST /api/v1/connections/idle-reconnect/run.
func (c *Client) RunIdleReconnect(ctx context.Context) (IdleReconnectStatusResponse, error) {
	var res IdleReconnectStatusResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/connections/idle-reconnect/run", map[string]any{}, &res)
	return res, err
}

// --- Decision Model (JEV / SystemOne) & Model Sync APIs ---

// GetJevConfig fetches GET /api/v1/services/jev/config.
func (c *Client) GetJevConfig(ctx context.Context) (JevConfigView, error) {
	var res JevConfigView
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/jev/config", nil, &res)
	return res, err
}

// SaveJevConfig updates POST /api/v1/services/jev/config.
func (c *Client) SaveJevConfig(ctx context.Context, patch map[string]any) (JevConfigView, error) {
	var res JevConfigView
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/jev/config", patch, &res)
	return res, err
}

// TestJevConnection tests decision model connectivity via POST /api/v1/services/jev/test.
func (c *Client) TestJevConnection(ctx context.Context, patch map[string]any) (map[string]any, error) {
	if patch == nil {
		patch = map[string]any{}
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/jev/test", patch, &res)
	return res, err
}

// GetJevModels fetches decision models from the configured LLM gateway via GET /api/v1/services/jev/models.
func (c *Client) GetJevModels(ctx context.Context) (JevModelsResponse, error) {
	var res JevModelsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/services/jev/models", nil, &res)
	return res, err
}

// PreviewModelSync builds a dry-run sync plan via POST /api/v1/model-sync/preview.
func (c *Client) PreviewModelSync(ctx context.Context, targets []ModelSyncSelection) (ModelSyncPreview, error) {
	var res ModelSyncPreview
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/model-sync/preview", map[string]any{"targets": targets}, &res)
	return res, err
}

// StartModelSync starts an asynchronous model sync job via POST /api/v1/model-sync/jobs.
func (c *Client) StartModelSync(ctx context.Context, targets []ModelSyncSelection) (ModelSyncJob, error) {
	var res ModelSyncJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/model-sync/jobs", map[string]any{"targets": targets}, &res)
	return res, err
}

// ListModelSyncJobs fetches recent model sync jobs via GET /api/v1/model-sync/jobs.
func (c *Client) ListModelSyncJobs(ctx context.Context) ([]ModelSyncJob, error) {
	var res struct {
		Items []ModelSyncJob `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/model-sync/jobs", nil, &res)
	return res.Items, err
}

// CancelModelSyncJob cancels a running model sync job via POST /api/v1/model-sync/jobs/{id}/cancel.
func (c *Client) CancelModelSyncJob(ctx context.Context, opID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/model-sync/jobs/"+url.PathEscape(opID)+"/cancel", map[string]any{}, nil)
}
