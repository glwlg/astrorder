package websentinel

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"astrorder.dev/app-server/internal/imbridge"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

const (
	PluginID     = "web-sentinel"
	PagePath     = "/web-sentinel"
	BridgePrefix = "/api/v1/web-sentinel/bridge"

	kvEventsKey         = "events_v1"
	kvCatalogKey        = "catalog_v1"
	kvSyncConfigKey     = "sync_config_v1"
	kvTokenMetaKey      = "token_meta_v1"
	secretPairingToken  = "pairing_token_v1"
	secretPairingHash   = "pairing_token_hash_v1"
	maxPersistedEvents  = 200
	maxScreenshotBytes  = 8 << 20 // 8 MiB
	maxEventBodyBytes   = 12 << 20
)

var (
	ErrDisabled       = errors.New("web-sentinel plugin is disabled")
	ErrUnauthorized   = errors.New("invalid web-sentinel pairing token")
	ErrInvalid        = errors.New("invalid web-sentinel request")
	ErrConfigConflict = errors.New("web-sentinel synced config revision conflict")
)

// SessionSubmitter submits a message with optional attachments to an existing Astrorder session.
type SessionSubmitter func(ctx context.Context, payload map[string]any) (map[string]any, error)

// SessionSpawner creates a new Astrorder Agent session with an initial prompt.
type SessionSpawner func(ctx context.Context, req SpawnSessionRequest) (*SpawnSessionResult, error)

// AttachmentSaver saves binary data (such as a screenshot PNG) into Astrorder's attachment store.
type AttachmentSaver func(ctx context.Context, fileName, mediaType string, data []byte) (map[string]any, error)

// EventPublisher publishes real-time events into Astrorder's EventHub.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// IMSender pushes text or image messages to connected WeChat/DingTalk/Telegram channels.
type IMSender interface {
	Send(ctx context.Context, req imbridge.SendRequest) (*imbridge.SendResult, error)
	ShareTargets(ctx context.Context) []imbridge.ShareTarget
}

// BotDispatcher lists and invokes Astrorder specialist Bots.
type BotDispatcher interface {
	ListBots(ctx context.Context) ([]BotTarget, error)
	DispatchBot(ctx context.Context, bot, prompt, title string) (*BotDispatchResult, error)
}

// PluginBotInfo describes the builtin specialist Bot injected by this plugin.
type PluginBotInfo struct {
	ID               string `json:"id"`
	Slug             string `json:"slug"`
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	Workspace        string `json:"workspace"`
	DefaultWorkspace string `json:"default_workspace,omitempty"`
	DefaultAgentID   string `json:"default_agent_id,omitempty"`
}

// PluginBotController reads and updates the workspace of a plugin-injected Bot.
type PluginBotController interface {
	GetPluginBot(ctx context.Context, pluginID string) (*PluginBotInfo, error)
	UpdatePluginBotWorkspace(ctx context.Context, pluginID, newWorkspace, fallbackAgentsMD string) (*PluginBotInfo, error)
}

// TodoCreator creates a personal/office todo item inside Astrorder's Action Inbox.
type TodoCreator func(ctx context.Context, input settingsapi.OfficeTodoItem) (settingsapi.OfficeTodoItem, error)

// SpawnSessionRequest describes a programmatic new-session spawn triggered by a browser event.
type SpawnSessionRequest struct {
	OperationID string
	AgentID     string
	Title       string
	Workspace   string
	Prompt      string
}

// SpawnSessionResult holds the created session metadata.
type SpawnSessionResult struct {
	SessionID  string
	AgentID    string
	SessionKey string
	Workspace  string
}

// BotDispatchResult holds the session created by invoking a Bot.
type BotDispatchResult struct {
	BotID      string
	BotName    string
	SessionKey string
	SessionID  string
	AgentID    string
}

// Options configures the builtin Web Sentinel plugin service.
type Options struct {
	Store               *store.Store
	SessionSubmit       SessionSubmitter
	SessionSpawner      SessionSpawner
	AttachmentSaver     AttachmentSaver
	EventPub            EventPublisher
	IM                  IMSender
	BotDispatcher       BotDispatcher
	BotController       PluginBotController
	TodoCreator         TodoCreator
	SecretValueProvider func() map[string]string
	DefaultWorkspace    string
	ServerURL           string
	ExtensionDistDir    string
	Logger              *slog.Logger
}

// EventDiff summarizes what changed on a monitored webpage or API response.
type EventDiff struct {
	Before        string   `json:"before,omitempty"`
	After         string   `json:"after,omitempty"`
	AddedItems    []string `json:"added_items,omitempty"`
	RemovedItems  []string `json:"removed_items,omitempty"`
	NumericBefore *float64 `json:"numeric_before,omitempty"`
	NumericAfter  *float64 `json:"numeric_after,omitempty"`
	NumericDelta  *float64 `json:"numeric_delta,omitempty"`
	Summary       string   `json:"summary,omitempty"`
}

// AgentActionSpec configures submitting to an existing session, spawning a new session, or invoking a Bot.
type AgentActionSpec struct {
	Enabled          bool   `json:"enabled"`
	Mode             string `json:"mode,omitempty"` // existing | new_session | bot
	SessionKey       string `json:"session_key,omitempty"`
	AgentID          string `json:"agent_id,omitempty"`
	Workspace        string `json:"workspace,omitempty"`
	Bot              string `json:"bot,omitempty"`
	SessionTitle     string `json:"session_title,omitempty"`
	PromptTemplate   string `json:"prompt_template,omitempty"`
	AttachScreenshot bool   `json:"attach_screenshot,omitempty"`
}

// TodoActionSpec configures creating a personal todo inside Action Inbox ("待我决策").
type TodoActionSpec struct {
	Enabled       bool   `json:"enabled"`
	TitleTemplate string `json:"title_template,omitempty"`
	Priority      string `json:"priority,omitempty"` // high | medium | low
	DueToday      bool   `json:"due_today,omitempty"`
	Owner         string `json:"owner,omitempty"`
	ProjectKey    string `json:"project_key,omitempty"`
}

// DynamicIslandActionSpec configures pushing a real-time Dynamic Island / OS notification.
type DynamicIslandActionSpec struct {
	Enabled         bool   `json:"enabled"`
	Kind            string `json:"kind,omitempty"` // approval_pending | task_completed | task_failed
	TitleTemplate   string `json:"title_template,omitempty"`
	MessageTemplate string `json:"message_template,omitempty"`
}

// IMActionSpec configures forwarding an alert & optional screenshot to WeChat/DingTalk/Telegram.
type IMActionSpec struct {
	Enabled         bool   `json:"enabled"`
	Channel         string `json:"channel,omitempty"` // "" | wechat | dingtalk | telegram | all
	Target          string `json:"target,omitempty"`
	MessageTemplate string `json:"message_template,omitempty"`
	SendScreenshot  bool   `json:"send_screenshot,omitempty"`
}

// ActionSpec groups all Astrorder-side actions requested for a captured event.
type ActionSpec struct {
	Agent         *AgentActionSpec         `json:"agent,omitempty"`
	Todo          *TodoActionSpec          `json:"todo,omitempty"`
	DynamicIsland *DynamicIslandActionSpec `json:"dynamic_island,omitempty"`
	IM            *IMActionSpec            `json:"im,omitempty"`
}

// ActionStep describes a single DOM automation step inside a SentinelActionTemplate.
type ActionStep struct {
	Type        string `json:"type"` // fill | select | click | wait
	Selector    string `json:"selector,omitempty"`
	FieldKey    string `json:"field_key,omitempty"`
	ValueFrom   string `json:"value_from,omitempty"` // user_input | static | form_field
	StaticValue string `json:"static_value,omitempty"`
	MS          int    `json:"ms,omitempty"`
	Optional    bool   `json:"optional,omitempty"`
}

// SentinelFormField describes an editable interactive form control (e.g., OA dropdown)
// discovered on a detail page so Noosphere users and Agents can pick a value before acting.
type SentinelFormField struct {
	Key          string   `json:"key"`
	Label        string   `json:"label,omitempty"`
	Kind         string   `json:"kind,omitempty"` // select
	Selector     string   `json:"selector,omitempty"`
	Options      []string `json:"options,omitempty"`
	CurrentValue string   `json:"current_value,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
}

// ActionAPIReplay describes an authenticated API replay action executed from the extension context.
type ActionAPIReplay struct {
	URL          string            `json:"url"`
	Method       string            `json:"method,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	BodyTemplate string            `json:"body_template,omitempty"`
}

// SentinelActionTemplate defines an executable remote action bound to a drilldown subtype or event item.
type SentinelActionTemplate struct {
	ID               string           `json:"id"`
	Label            string           `json:"label"`
	Kind             string           `json:"kind,omitempty"` // dom_steps | api_replay
	Style            string           `json:"style,omitempty"`
	HighRisk         bool             `json:"high_risk,omitempty"`
	SupportsInput    bool             `json:"supports_input,omitempty"`
	RequiresInput    bool             `json:"requires_input,omitempty"`
	InputSelector    string           `json:"input_selector,omitempty"`
	DefaultInput     string           `json:"default_input,omitempty"`
	InputPlaceholder string           `json:"input_placeholder,omitempty"`
	Steps            []ActionStep     `json:"steps,omitempty"`
	APIReplay        *ActionAPIReplay `json:"api_replay,omitempty"`
}

// DrilldownSubFieldSpec defines one relative sub-element inside a composite list detail field.
type DrilldownSubFieldSpec struct {
	Name        string `json:"name"`
	Selector    string `json:"selector"`
	ExtractType string `json:"extract_type,omitempty"`
	AttrName    string `json:"attr_name,omitempty"`
}

// DrilldownFieldSpec defines a single structured field extracted from a detail page.
type DrilldownFieldSpec struct {
	Name        string                  `json:"name"`
	Selector    string                  `json:"selector"`
	ExtractType string                  `json:"extract_type,omitempty"`
	AttrName    string                  `json:"attr_name,omitempty"`
	SubFields   []DrilldownSubFieldSpec `json:"sub_fields,omitempty"`
	Joiner      string                  `json:"joiner,omitempty"`
	MaxItems    int                     `json:"max_items,omitempty"`
}

// WatchDrilldownProfile describes a multi-type detail drilldown & action profile under a watch rule.
type WatchDrilldownProfile struct {
	ID                    string                   `json:"id"`
	Name                  string                   `json:"name"`
	MatchURLPattern       string                   `json:"match_url_pattern,omitempty"`
	MatchKeyword          string                   `json:"match_keyword,omitempty"`
	MatchField            string                   `json:"match_field,omitempty"`
	MatchFieldPattern     string                   `json:"match_field_pattern,omitempty"`
	DetailMode            string                   `json:"detail_mode,omitempty"`
	LinkField             string                   `json:"link_field,omitempty"`
	ClickTargetSelector   string                   `json:"click_target_selector,omitempty"`
	AutoExtractBody       bool                     `json:"auto_extract_body,omitempty"`
	RefreshPendingDetails bool                     `json:"refresh_pending_details,omitempty"`
	RefreshIntervalMin    int                      `json:"refresh_interval_min,omitempty"`
	Fields                []DrilldownFieldSpec     `json:"fields,omitempty"`
	Actions               []SentinelActionTemplate `json:"actions,omitempty"`
}

// WatchRuleCatalogEntry represents a watch rule and its drilldown subtype catalog synced from the extension.
type WatchRuleCatalogEntry struct {
	ID                   string                  `json:"id"`
	Name                 string                  `json:"name"`
	Enabled              bool                    `json:"enabled"`
	URLPattern           string                  `json:"url_pattern,omitempty"`
	TargetURL            string                  `json:"target_url,omitempty"`
	CaptureMode          string                  `json:"capture_mode,omitempty"`
	AuthRedirectPatterns string                  `json:"auth_redirect_patterns,omitempty"`
	Subtypes             []WatchDrilldownProfile `json:"subtypes,omitempty"`
	UpdatedAt            string                  `json:"updated_at,omitempty"`
}

// SyncCatalogRequest is submitted by the Chrome/Edge extension to POST /api/v1/web-sentinel/bridge/catalog.
type SyncCatalogRequest struct {
	Rules []WatchRuleCatalogEntry `json:"rules"`
}

type persistedCatalog struct {
	Rules     []WatchRuleCatalogEntry `json:"rules"`
	UpdatedAt string                  `json:"updated_at"`
}

// IngestItemDetail describes granular per-item drilldown details captured for a list/workflow event.
type IngestItemDetail struct {
	ItemID           string                   `json:"item_id,omitempty"`
	Title            string                   `json:"title,omitempty"`
	Summary          string                   `json:"summary,omitempty"`
	DetailURL        string                   `json:"detail_url,omitempty"`
	SubtypeID        string                   `json:"subtype_id,omitempty"`
	SubtypeName      string                   `json:"subtype_name,omitempty"`
	DetailFields     map[string]string        `json:"detail_fields,omitempty"`
	FormFields       []SentinelFormField      `json:"form_fields,omitempty"`
	DetailBody       string                   `json:"detail_body,omitempty"`
	DetailDiagnostic string                   `json:"detail_diagnostic,omitempty"`
	ScreenshotBase64 string                   `json:"screenshot_base64,omitempty"`
	ScreenshotURL    string                   `json:"screenshot_url,omitempty"`
	Actions          []SentinelActionTemplate `json:"actions,omitempty"`
}

// IngestEventRequest is submitted by the Chrome/Edge extension to POST /api/v1/web-sentinel/bridge/events.
type IngestEventRequest struct {
	RuleID            string             `json:"rule_id,omitempty"`
	RuleName          string             `json:"rule_name,omitempty"`
	Source            string             `json:"source,omitempty"` // dom | xhr | scheduled | clip | auth_expired | test
	PageURL           string             `json:"page_url,omitempty"`
	PageTitle         string             `json:"page_title,omitempty"`
	Selector          string             `json:"selector,omitempty"`
	MatchedCount      int                `json:"matched_count,omitempty"`
	Diff              EventDiff          `json:"diff,omitempty"`
	Fields            map[string]string  `json:"fields,omitempty"`
	Items             []IngestItemDetail `json:"items,omitempty"`
	DetailRefresh     bool               `json:"detail_refresh,omitempty"`
	RemovedItemIDs    []string           `json:"removed_item_ids,omitempty"`
	RemovedItemTitles []string           `json:"removed_item_titles,omitempty"`
	ActiveSnapshot    bool               `json:"active_snapshot,omitempty"`
	ActiveItemIDs     []string           `json:"active_item_ids,omitempty"`
	ActiveItemTitles  []string           `json:"active_item_titles,omitempty"`
	ReconcileOnly     bool               `json:"reconcile_only,omitempty"`
	RawText           string             `json:"raw_text,omitempty"`
	ScreenshotBase64  string             `json:"screenshot_base64,omitempty"`
	DataFileName      string             `json:"data_file_name,omitempty"`
	DataFileType      string             `json:"data_file_type,omitempty"`
	DataFileContent   string             `json:"data_file_content,omitempty"`
	ScrapeRows        int                `json:"scrape_rows,omitempty"`
	ScrapePages       int                `json:"scrape_pages,omitempty"`
	AuthExpired       bool               `json:"auth_expired,omitempty"`
	Fingerprint       string             `json:"fingerprint,omitempty"`
	Timestamp         string             `json:"timestamp,omitempty"`
	Actions           ActionSpec         `json:"actions,omitempty"`
}

// ActionOutcome records the execution result of one requested downstream action.
type ActionOutcome struct {
	Kind         string `json:"kind"` // agent | todo | dynamic_island | im
	Status       string `json:"status"` // ok | skipped | error
	Detail       string `json:"detail,omitempty"`
	SessionKey   string `json:"session_key,omitempty"`
	TodoID       string `json:"todo_id,omitempty"`
	AttachmentID string `json:"attachment_id,omitempty"`
	Error        string `json:"error,omitempty"`
}

// EventRecord is a persisted capture/trigger record shown in Astrorder's Web Sentinel timeline.
type EventRecord struct {
	ID            string             `json:"id"`
	RuleID        string             `json:"rule_id,omitempty"`
	RuleName      string             `json:"rule_name"`
	Source        string             `json:"source"`
	PageURL       string             `json:"page_url,omitempty"`
	PageTitle     string             `json:"page_title,omitempty"`
	Summary       string             `json:"summary"`
	Diff          EventDiff          `json:"diff,omitempty"`
	Fields        map[string]string  `json:"fields,omitempty"`
	Items         []IngestItemDetail `json:"items,omitempty"`
	DetailRefresh bool               `json:"detail_refresh,omitempty"`
	AuthExpired   bool               `json:"auth_expired,omitempty"`
	AttachmentID  string             `json:"attachment_id,omitempty"`
	ScreenshotURL string             `json:"screenshot_url,omitempty"`
	DataFileID    string             `json:"data_file_id,omitempty"`
	DataFileName  string             `json:"data_file_name,omitempty"`
	DataFileURL   string             `json:"data_file_url,omitempty"`
	ScrapeRows    int                `json:"scrape_rows,omitempty"`
	ScrapePages   int                `json:"scrape_pages,omitempty"`
	Actions       []ActionOutcome    `json:"actions,omitempty"`
	Timestamp     string             `json:"timestamp"`
}

// Stats aggregates recent Web Sentinel activity metrics.
type Stats struct {
	TotalEvents  int `json:"total_events"`
	TodayEvents  int `json:"today_events"`
	AuthAlerts   int `json:"auth_alerts"`
	AgentRuns    int `json:"agent_runs"`
	TodosCreated int `json:"todos_created"`
	IMPushes     int `json:"im_pushes"`
}

// Overview is returned by GET /api/v1/ext/web-sentinel/overview.
type Overview struct {
	PluginEnabled         bool          `json:"plugin_enabled"`
	TokenConfigured       bool          `json:"token_configured"`
	TokenPreview          string        `json:"token_preview,omitempty"`
	TokenCreatedAt        string        `json:"token_created_at,omitempty"`
	ServerURL             string              `json:"server_url,omitempty"`
	BridgeBasePath        string              `json:"bridge_base_path"`
	ExtensionUnpackedPath string              `json:"extension_unpacked_path,omitempty"`
	ExtensionZipReady     bool                `json:"extension_zip_ready"`
	ExtensionOnline       bool                `json:"extension_online"`
	ExtensionTransport    string              `json:"extension_transport,omitempty"`
	ExtensionLastSeen     string              `json:"extension_last_seen,omitempty"`
	ExtensionTabs         []BrowserTabSummary `json:"extension_tabs,omitempty"`
	TrackedSeriesCount    int                 `json:"tracked_series_count"`
	Bot                   *PluginBotInfo      `json:"bot,omitempty"`
	Stats                 Stats               `json:"stats"`
	RecentEvents          []EventRecord       `json:"recent_events"`
}

// AgentTarget describes an Astrorder Agent selectable from the browser extension.
type AgentTarget struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind,omitempty"`
	Workspace string `json:"workspace,omitempty"`
}

// SessionTarget describes an existing Astrorder session selectable from the browser extension.
type SessionTarget struct {
	Key       string `json:"key"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Workspace string `json:"workspace,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// BotTarget describes a specialist Bot selectable from the browser extension.
type BotTarget struct {
	ID          string `json:"id"`
	Slug        string `json:"slug,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
}

// IMChannelTarget describes a connected IM channel selectable from the browser extension.
type IMChannelTarget struct {
	Channel       string `json:"channel"`
	Label         string `json:"label"`
	Ready         bool   `json:"ready"`
	State         string `json:"state"`
	DefaultTarget string `json:"default_target,omitempty"`
}

// TargetsResponse is returned by GET /api/v1/web-sentinel/bridge/targets.
type TargetsResponse struct {
	DefaultWorkspace string            `json:"default_workspace,omitempty"`
	Agents           []AgentTarget     `json:"agents"`
	Sessions         []SessionTarget   `json:"sessions"`
	Bots             []BotTarget       `json:"bots"`
	IMChannels       []IMChannelTarget `json:"im_channels"`
}

type tokenMeta struct {
	Preview   string `json:"preview"`
	CreatedAt string `json:"created_at"`
}

// SyncedConfig stores the browser extension's portable configuration snapshot
// (preferences excluding pairing/connection fields, full watch rules, scrape tasks, and auto-click rules).
// Array fields stay opaque JSON arrays so new extension fields round-trip losslessly.
type SyncedConfig struct {
	Revision       int64           `json:"revision"`
	UpdatedAt      string          `json:"updated_at"`
	Settings       map[string]any  `json:"settings"`
	Rules          json.RawMessage `json:"rules"`
	ScrapeTasks    json.RawMessage `json:"scrape_tasks"`
	AutoClickRules json.RawMessage `json:"auto_click_rules,omitempty"`
}

// SaveSyncedConfigRequest is submitted by the extension to POST /api/v1/web-sentinel/bridge/config.
type SaveSyncedConfigRequest struct {
	BaseRevision   int64           `json:"base_revision"`
	Force          bool            `json:"force,omitempty"`
	Settings       map[string]any  `json:"settings"`
	Rules          json.RawMessage `json:"rules"`
	ScrapeTasks    json.RawMessage `json:"scrape_tasks"`
	AutoClickRules json.RawMessage `json:"auto_click_rules,omitempty"`
}
