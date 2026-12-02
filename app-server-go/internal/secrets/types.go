package secrets

import (
	"context"
	"net/http"

	"astrorder.dev/app-server/internal/auth"
)

const (
	BasePath      = "/api/v1/secrets"
	GatewayPrefix = "/api/v1/secrets/gw/"

	AuthModeNone   = "none"
	AuthModeBearer = "bearer"
	AuthModeToken  = "token"

	InjectInHeaderBearer = "header_bearer"
	InjectInHeader       = "header"
	InjectInQuery        = "query"
)

// BrowserAuthorizer validates browser/desktop management requests.
type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// BotBinding describes one secret referenced by a Specialist Bot.
type BotBinding struct {
	SecretID     string            `json:"secret_id"`
	Alias        string            `json:"alias"`
	AllowEnvExec bool              `json:"allow_env_exec,omitempty"`
	EnvMap       map[string]string `json:"env_map,omitempty"`
}

// BotRef is the minimal Bot metadata needed for authorization and UI cross-reference.
type BotRef struct {
	ID             string       `json:"id"`
	Slug           string       `json:"slug"`
	Name           string       `json:"name"`
	Workspace      string       `json:"workspace"`
	ConnectionID   string       `json:"connection_id,omitempty"`
	SecretBindings []BotBinding `json:"secret_bindings,omitempty"`
}

// BoundBotRef is returned in SecretView to show which Bots reference a secret.
type BoundBotRef struct {
	BotID        string `json:"bot_id"`
	BotName      string `json:"bot_name"`
	BotSlug      string `json:"bot_slug"`
	Alias        string `json:"alias"`
	AllowEnvExec bool   `json:"allow_env_exec,omitempty"`
}

// BotLookup lists registered Specialist Bots for authorization and cross-referencing.
type BotLookup func(ctx context.Context) ([]BotRef, error)

// ProviderFieldSpec describes one field schema contributed by an enabled plugin.
type ProviderFieldSpec struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Sensitive   bool   `json:"sensitive"`
	EnvName     string `json:"env_name,omitempty"`
	Required    bool   `json:"required,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

// ProviderErrorHint maps a regex/substring pattern on upstream errors to a friendly hint ($1 capture supported).
type ProviderErrorHint struct {
	Match string `json:"match"`
	Hint  string `json:"hint"`
}

// ProviderSpec describes a secret preset & diagnostic capability dynamically contributed by an enabled plugin.
type ProviderSpec struct {
	ID                  string               `json:"id"`
	PluginID            string               `json:"plugin_id"`
	PluginName          string               `json:"plugin_name"`
	Name                string               `json:"name"`
	Description         string               `json:"description,omitempty"`
	Icon                string               `json:"icon,omitempty"`
	DefaultSlug         string               `json:"default_slug,omitempty"`
	DefaultAllowedHosts []string             `json:"default_allowed_hosts,omitempty"`
	Fields              []ProviderFieldSpec  `json:"fields"`
	TokenExchange       *TokenExchangeConfig `json:"token_exchange,omitempty"`
	TestEndpoint        string               `json:"test_endpoint,omitempty"`
	ErrorHints          []ProviderErrorHint  `json:"error_hints,omitempty"`
	UsageExamples       string               `json:"usage_examples,omitempty"`
}

// ProviderLookup returns secret providers contributed by currently enabled plugins.
type ProviderLookup func(ctx context.Context) []ProviderSpec

// PluginSecretTester delegates live SDK verification to an enabled plugin's backend test_endpoint.
type PluginSecretTester func(ctx context.Context, pluginID, endpoint string, payload map[string]any) (map[string]any, error)

// TokenExchangeConfig is a completely platform-agnostic, declarative HTTP rule
// that exchanges stored fields for a short-lived upstream token (cached in memory).
type TokenExchangeConfig struct {
	URL            string            `json:"url"`                        // e.g. https://api.example.com/oauth/token
	Method         string            `json:"method,omitempty"`           // default POST
	ContentType    string            `json:"content_type,omitempty"`     // "json" (default) or "form"
	Headers        map[string]string `json:"headers,omitempty"`          // optional headers supporting {{secret:field}}
	BodyTemplate   string            `json:"body_template,omitempty"`    // JSON or form body supporting {{secret:field}}
	TokenPath      string            `json:"token_path,omitempty"`       // dot-path in JSON response, default "access_token"
	ExpiresInPath  string            `json:"expires_in_path,omitempty"`  // dot-path in JSON response, default "expires_in"
	InjectIn       string            `json:"inject_in,omitempty"`        // header_bearer (default) | header | query
	InjectName     string            `json:"inject_name,omitempty"`      // header/query name when InjectIn is header or query
}

// SecretFieldMeta is the non-secret metadata persisted in index.json and returned to UI.
type SecretFieldMeta struct {
	Key           string `json:"key"`
	Label         string `json:"label,omitempty"`
	Sensitive     bool   `json:"sensitive"`
	EnvName       string `json:"env_name,omitempty"`
	PublicValue   string `json:"public_value,omitempty"`   // Populated ONLY when Sensitive == false
	MaskedPreview string `json:"masked_preview,omitempty"` // Populated when Sensitive == true && HasValue
	HasValue      bool   `json:"has_value"`
}

// SecretRecord is persisted in index.json without any sensitive plaintext.
type SecretRecord struct {
	ID            string               `json:"id"`
	Slug          string               `json:"slug"`
	Name          string               `json:"name"`
	ProviderID    string               `json:"provider_id,omitempty"`
	Description   string               `json:"description,omitempty"`
	Enabled       bool                 `json:"enabled"`
	AllowedHosts  []string             `json:"allowed_hosts"`
	Fields        []SecretFieldMeta    `json:"fields"`
	TokenExchange *TokenExchangeConfig `json:"token_exchange,omitempty"`
	CreatedAt     string               `json:"created_at"`
	UpdatedAt     string               `json:"updated_at"`
	LastUsedAt    string               `json:"last_used_at,omitempty"`
}

// SecretView enriches SecretRecord with live Bot bindings for browser UI display.
type SecretView struct {
	SecretRecord
	BoundBots []BoundBotRef `json:"bound_bots"`
}

// SecretFieldInput is supplied when creating or updating a secret field.
type SecretFieldInput struct {
	Key       string  `json:"key"`
	Label     string  `json:"label,omitempty"`
	Sensitive bool    `json:"sensitive"`
	EnvName   string  `json:"env_name,omitempty"`
	Value     *string `json:"value,omitempty"` // nil or empty on update preserves existing sensitive value unless Clear == true
	Clear     bool    `json:"clear,omitempty"`
}

// CreateSecretRequest creates a new encrypted secret entry.
type CreateSecretRequest struct {
	Name          string               `json:"name"`
	Slug          string               `json:"slug,omitempty"`
	ProviderID    string               `json:"provider_id,omitempty"`
	Description   string               `json:"description,omitempty"`
	Enabled       *bool                `json:"enabled,omitempty"`
	AllowedHosts  []string             `json:"allowed_hosts,omitempty"`
	Fields        []SecretFieldInput   `json:"fields"`
	TokenExchange *TokenExchangeConfig `json:"token_exchange,omitempty"`
}

// UpdateSecretRequest updates metadata and/or rotates field values on an existing secret.
type UpdateSecretRequest struct {
	Name               *string              `json:"name,omitempty"`
	Slug               *string              `json:"slug,omitempty"`
	ProviderID         *string              `json:"provider_id,omitempty"`
	Description        *string              `json:"description,omitempty"`
	Enabled            *bool                `json:"enabled,omitempty"`
	AllowedHosts       *[]string            `json:"allowed_hosts,omitempty"`
	Fields             *[]SecretFieldInput  `json:"fields,omitempty"`
	TokenExchange      *TokenExchangeConfig `json:"token_exchange,omitempty"`
	ClearTokenExchange bool                 `json:"clear_token_exchange,omitempty"`
}

// AuditRecord captures one brokered secret access or denial event.
type AuditRecord struct {
	ID         string `json:"id"`
	Timestamp  string `json:"timestamp"`
	SecretID   string `json:"secret_id,omitempty"`
	SecretName string `json:"secret_name,omitempty"`
	Alias      string `json:"alias,omitempty"`
	Action     string `json:"action"` // http, token, gateway_issue, gateway_proxy, exec_lease, test
	BotID      string `json:"bot_id,omitempty"`
	BotName    string `json:"bot_name,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
	Target     string `json:"target,omitempty"` // upstream host/path or action summary (never secret values)
	Allowed    bool   `json:"allowed"`
	Status     string `json:"status"` // ok, denied, error
	Detail     string `json:"detail,omitempty"`
}

// CallerContext identifies the verified Agent session invoking a secret capability.
type CallerContext struct {
	AgentID      string
	SessionID    string
	ConnectionID string
	Workspace    string
	WorktreeRoot string
}

// SessionKey returns canonical agent_id::session_id.
func (c CallerContext) SessionKey() string {
	if c.AgentID == "" && c.SessionID == "" {
		return ""
	}
	return c.AgentID + "::" + c.SessionID
}

// AuthorizedFieldView exposes field names and non-sensitive values to an authorized Agent.
type AuthorizedFieldView struct {
	Key         string `json:"key"`
	Label       string `json:"label,omitempty"`
	Sensitive   bool   `json:"sensitive"`
	EnvName     string `json:"env_name,omitempty"`
	PublicValue string `json:"public_value,omitempty"`
	Placeholder string `json:"placeholder"`
}

// AuthorizedSecretSummary describes one secret authorized for the caller's Bot.
type AuthorizedSecretSummary struct {
	Alias               string                `json:"alias"`
	Name                string                `json:"name"`
	Description         string                `json:"description,omitempty"`
	AllowedHosts        []string              `json:"allowed_hosts"`
	SupportsTokenBroker bool                  `json:"supports_token_broker"`
	AllowEnvExec        bool                  `json:"allow_env_exec"`
	SecurityLevel       string                `json:"security_level"` // "L1_zero_exposure" or "L2_env_exec_enabled"
	Fields              []AuthorizedFieldView `json:"fields"`
}

// MultipartFilePart describes one file part for proxied multipart/form-data upload.
type MultipartFilePart struct {
	Field         string `json:"field"`
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64"`
}

// HTTPProxyRequest asks the broker to execute an outbound HTTP request with secret injection.
type HTTPProxyRequest struct {
	Alias           string              `json:"alias"`
	Method          string              `json:"method,omitempty"`
	URL             string              `json:"url"`
	Headers         map[string]string   `json:"headers,omitempty"`
	Query           map[string]string   `json:"query,omitempty"`
	Body            string              `json:"body,omitempty"`
	BodyBase64      string              `json:"body_base64,omitempty"`
	MultipartFields map[string]string   `json:"multipart_fields,omitempty"`
	MultipartFiles  []MultipartFilePart `json:"multipart_files,omitempty"`
	AuthMode        string              `json:"auth_mode,omitempty"` // none, bearer, token
	TimeoutSeconds  int                 `json:"timeout_seconds,omitempty"`
}

// HTTPProxyResponse returns the sanitized upstream HTTP response to the Agent.
type HTTPProxyResponse struct {
	OK          bool              `json:"ok"`
	StatusCode  int               `json:"status_code"`
	Headers     map[string]string `json:"headers,omitempty"`
	Body        string            `json:"body"`
	Truncated   bool              `json:"truncated,omitempty"`
	Redacted    bool              `json:"redacted,omitempty"`
	UpstreamURL string            `json:"upstream_url"`
}

// TokenRequest exchanges a bound secret for a short-lived upstream access token via its declarative TokenExchange rule.
type TokenRequest struct {
	Alias        string `json:"alias"`
	ForceRefresh bool   `json:"force_refresh,omitempty"`
}

// TokenResponse returns a short-lived token obtained via TokenExchange (never permanent secrets).
type TokenResponse struct {
	OK          bool              `json:"ok"`
	Alias       string            `json:"alias"`
	AccessToken string            `json:"access_token"`
	ExpiresIn   int               `json:"expires_in"`
	ExpiresAt   string            `json:"expires_at"`
	Cached      bool              `json:"cached"`
	PublicMeta  map[string]string `json:"public_meta,omitempty"`
}

// GatewayRequest mints an ephemeral local reverse proxy base URL bound to an allowlisted upstream.
type GatewayRequest struct {
	Alias           string `json:"alias"`
	UpstreamBaseURL string `json:"upstream_base_url,omitempty"`
	AuthMode        string `json:"auth_mode,omitempty"` // none, bearer, token
	TTLSeconds      int    `json:"ttl_seconds,omitempty"`
}

// GatewayResponse returns the ephemeral local gateway URL and safe placeholder references.
type GatewayResponse struct {
	OK              bool              `json:"ok"`
	Alias           string            `json:"alias"`
	GatewayURL      string            `json:"gateway_url"`
	GatewayPath     string            `json:"gateway_path"`
	UpstreamBaseURL string            `json:"upstream_base_url"`
	AuthMode        string            `json:"auth_mode"`
	ExpiresAt       string            `json:"expires_at"`
	Placeholders    map[string]string `json:"placeholders"`
	PublicMeta      map[string]string `json:"public_meta,omitempty"`
}

// ExecLeaseResponse carries scoped environment variables and redaction targets for astrorder-agent secrets exec.
// Only issued when the Bot binding explicitly enables AllowEnvExec.
type ExecLeaseResponse struct {
	OK           bool              `json:"ok"`
	Alias        string            `json:"alias"`
	BotName      string            `json:"bot_name"`
	Env          map[string]string `json:"env"`
	RedactValues []string          `json:"redact_values"`
}

// TestResult reports live verification from the Secrets settings UI.
type TestResult struct {
	OK        bool              `json:"ok"`
	Message   string            `json:"message"`
	Hint      string            `json:"hint,omitempty"`
	ExpiresIn int               `json:"expires_in,omitempty"`
	Meta      map[string]string `json:"meta,omitempty"`
}

// Options configures the Secrets Vault & Broker Service.
type Options struct {
	DataDir               string
	Authorizer            BrowserAuthorizer
	BotLookup             BotLookup
	ProviderLookup        ProviderLookup
	PluginSecretTester    PluginSecretTester
	HTTPClient            *http.Client
	LocalBaseURL          func() string
	AllowLoopbackUpstream bool // test-only override for httptest upstreams
}
