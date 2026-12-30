package mcpgateway

import (
	"context"
	"log/slog"
	"net/http"

	"astrorder.dev/app-server/internal/auth"
)

const (
	BasePath         = "/api/v1/mcp-gateway"
	ProxyPrefix      = "/mcp/"
	RedactedSentinel = "••••••••"
)

// BrowserAuthorizer enforces browser session/token authentication on management endpoints.
type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// RawAgentMCP is an unredacted MCP server snapshot read server-side from an existing agent config.
type RawAgentMCP struct {
	TargetID   string
	TargetName string
	Agent      string
	Name       string
	Transport  string
	URL        string
	Headers    map[string]string
	Enabled    bool
}

// CapabilitiesBridge abstracts cross-machine MCP reading, host address resolution, and writing.
type CapabilitiesBridge interface {
	ReadRawMCP(ctx context.Context, targetID, agent, name string) (*RawAgentMCP, error)
	ResolveReachableBaseURL(ctx context.Context, targetID, port, preferredPublicURL string) (baseURL string, targetName string, err error)
	WriteGatewayMCP(ctx context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (targetName string, err error)
}

// TargetMCPInfo describes one reachable machine and its installed agents for MCP auto-sync.
type TargetMCPInfo struct {
	TargetID        string
	TargetName      string
	InstalledAgents []string
}

// PluginMCPTargetBridge optionally extends CapabilitiesBridge with multi-machine target
// discovery and safe gateway-only sync/cleanup for plugin-managed MCP servers.
type PluginMCPTargetBridge interface {
	ListMCPTargets(ctx context.Context) ([]TargetMCPInfo, error)
	SyncPluginGatewayMCP(ctx context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (status string, err error)
	RemovePluginGatewayMCP(ctx context.Context, targetID, agent, name, slug string) (removed bool, err error)
}

// Options configures the MCP Gateway service.
type Options struct {
	DataDir      string
	Authorizer   BrowserAuthorizer
	ListenAddr   string
	Port         string
	PublicURLFn  func(context.Context) string
	Capabilities CapabilitiesBridge
	HTTPClient   *http.Client
	Logger       *slog.Logger
}

// AccountSecrets holds the sealed credentials for one upstream account profile.
type AccountSecrets struct {
	Headers     map[string]string `json:"headers,omitempty"`
	QueryParams map[string]string `json:"query_params,omitempty"`
}

// AccountMeta holds the non-secret metadata and masked previews for one upstream account profile.
type AccountMeta struct {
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

// ServiceRecord holds the non-secret metadata for a managed MCP gateway route.
type ServiceRecord struct {
	ID                 string            `json:"id"`
	Slug               string            `json:"slug"`
	DisplayName        string            `json:"display_name"`
	Description        string            `json:"description,omitempty"`
	ManagedByPlugin    string            `json:"managed_by_plugin,omitempty"`
	UpstreamURL        string            `json:"upstream_url"`
	Enabled            bool              `json:"enabled"`
	RequireAuth        bool              `json:"require_auth"`
	AutoFailover       bool              `json:"auto_failover"`
	StaticHeaders      map[string]string `json:"static_headers"`
	ActiveAccountID    string            `json:"active_account_id"`
	Accounts           []AccountMeta     `json:"accounts"`
	GatewayTokenMasked string            `json:"gateway_token_masked"`
	TotalCalls         int64             `json:"total_calls"`
	TotalErrors        int64             `json:"total_errors"`
	LastCallAt         string            `json:"last_call_at,omitempty"`
	LastStatus         int               `json:"last_status,omitempty"`
	LastLatencyMS      int64             `json:"last_latency_ms,omitempty"`
	CreatedAt          string            `json:"created_at"`
	UpdatedAt          string            `json:"updated_at"`
}

// ServiceVaultPayload is sealed on disk per service (never written into index.json).
type ServiceVaultPayload struct {
	GatewayToken   string                    `json:"gateway_token"`
	AccountSecrets map[string]AccountSecrets `json:"account_secrets"`
}

// GatewaySettings holds user-level MCP gateway preferences.
type GatewaySettings struct {
	CustomBaseURL string `json:"custom_base_url"`
}

// CallLogEntry records one proxied MCP request without exposing upstream keys.
type CallLogEntry struct {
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

// AccountInput is used when creating or updating an account profile via the REST API.
type AccountInput struct {
	ID                  string            `json:"id,omitempty"`
	Name                string            `json:"name"`
	Note                string            `json:"note,omitempty"`
	Enabled             *bool             `json:"enabled,omitempty"`
	UpstreamURLOverride string            `json:"upstream_url_override,omitempty"`
	Headers             map[string]string `json:"headers,omitempty"`
	QueryParams         map[string]string `json:"query_params,omitempty"`
}

// CreateServiceRequest creates a managed MCP gateway service.
type CreateServiceRequest struct {
	Slug          string            `json:"slug"`
	DisplayName   string            `json:"display_name"`
	Description   string            `json:"description,omitempty"`
	UpstreamURL   string            `json:"upstream_url"`
	Enabled       *bool             `json:"enabled,omitempty"`
	RequireAuth   *bool             `json:"require_auth,omitempty"`
	AutoFailover  *bool             `json:"auto_failover,omitempty"`
	StaticHeaders map[string]string `json:"static_headers,omitempty"`
	Accounts      []AccountInput    `json:"accounts"`
	ActiveIndex   int               `json:"active_index,omitempty"`
}

// UpdateServiceRequest partially updates a managed MCP gateway service.
type UpdateServiceRequest struct {
	Slug            *string           `json:"slug,omitempty"`
	DisplayName     *string           `json:"display_name,omitempty"`
	Description     *string           `json:"description,omitempty"`
	UpstreamURL     *string           `json:"upstream_url,omitempty"`
	Enabled         *bool             `json:"enabled,omitempty"`
	RequireAuth     *bool             `json:"require_auth,omitempty"`
	AutoFailover    *bool             `json:"auto_failover,omitempty"`
	StaticHeaders   map[string]string `json:"static_headers,omitempty"`
	ActiveAccountID *string           `json:"active_account_id,omitempty"`
	Accounts        []AccountInput    `json:"accounts,omitempty"`
}

// ProbeResult reports a live MCP handshake + tools/list probe against an upstream account.
type ProbeResult struct {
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

// DispatchTarget identifies one (machine, agent) destination.
type DispatchTarget struct {
	TargetID string `json:"target_id"`
	Agent    string `json:"agent"`
}

// DispatchRequest pushes a gateway MCP entry to multiple (machine, agent) configs.
type DispatchRequest struct {
	ServerName string           `json:"server_name,omitempty"`
	Targets    []DispatchTarget `json:"targets"`
}

// DispatchReport records the outcome for one (machine, agent) target.
type DispatchReport struct {
	TargetID   string `json:"target_id"`
	TargetName string `json:"target_name,omitempty"`
	Agent      string `json:"agent"`
	GatewayURL string `json:"gateway_url,omitempty"`
	OK         bool   `json:"ok"`
	Message    string `json:"message"`
}

// DispatchResponse summarizes a batch dispatch operation.
type DispatchResponse struct {
	OK           bool             `json:"ok"`
	ServiceID    string           `json:"service_id"`
	ServerName   string           `json:"server_name"`
	TotalTargets int              `json:"total_targets"`
	SuccessCount int              `json:"success_count"`
	Reports      []DispatchReport `json:"reports"`
}

// ImportRequest imports an existing HTTP MCP from an agent config into the gateway.
type ImportRequest struct {
	TargetID         string `json:"target_id"`
	Agent            string `json:"agent"`
	ServerName       string `json:"server_name"`
	Slug             string `json:"slug,omitempty"`
	DisplayName      string `json:"display_name,omitempty"`
	AccountName      string `json:"account_name,omitempty"`
	AppendToService  string `json:"append_to_service_id,omitempty"`
	ReplaceSourceMCP bool   `json:"replace_source_mcp,omitempty"`
}

// NetworkInfo summarizes local & cross-machine reachability for the MCP gateway.
type NetworkInfo struct {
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
