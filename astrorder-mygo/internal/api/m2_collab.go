package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
)

// --- Collab Types (verified against app-server-go/internal/{bots,botgroups,imbridge,shareinbox} & wechat-mp-secret) ---

// BotPreset represents a quick-dispatch prompt preset on a Specialist Bot.
type BotPreset struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Title  string `json:"title,omitempty"`
	Prompt string `json:"prompt"`
}

// BotSecretBinding links a Secret Vault entry to a Specialist Bot.
type BotSecretBinding struct {
	SecretID     string            `json:"secret_id"`
	Alias        string            `json:"alias"`
	AllowEnvExec bool              `json:"allow_env_exec,omitempty"`
	EnvMap       map[string]string `json:"env_map,omitempty"`
}

// BotAgentConfig binds an executable Agent and default model to a Bot.
type BotAgentConfig struct {
	AgentID   string `json:"agent_id"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
}

// BotSkillSummary is lightweight metadata about a Bot's workspace skill.
type BotSkillSummary struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
}

// BotDeliverableItem describes one classified output artifact from GET /api/v1/bots/{id}/jobs/{job_id}/deliverables.
type BotDeliverableItem struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	RelativePath string `json:"relative_path"`
	Size         int64  `json:"size"`
	Kind         string `json:"kind"` // video | image | subtitle | document | archive | other
	Mime         string `json:"mime"`
	RawURL       string `json:"raw_url"`
}

// BotJobDeliverablesResponse matches GET /api/v1/bots/{id}/jobs/{job_id}/deliverables.
type BotJobDeliverablesResponse struct {
	JobID     string               `json:"job_id"`
	OutputDir string               `json:"output_dir"`
	Items     []BotDeliverableItem `json:"items"`
}

// BotShareBrief summarizes an active Tailcat share link for a Bot.
type BotShareBrief struct {
	ID         string `json:"id"`
	BotID      string `json:"bot_id,omitempty"`
	BotName    string `json:"bot_name,omitempty"`
	PublicURL  string `json:"public_url,omitempty"`
	Mode       string `json:"mode,omitempty"`
	State      string `json:"state,omitempty"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
	VisitCount int    `json:"visit_count,omitempty"`
}

// BotSummary matches GET /api/v1/bots items.
type BotSummary struct {
	ID                   string             `json:"id"`
	Slug                 string             `json:"slug"`
	Name                 string             `json:"name"`
	Description          string             `json:"description"`
	Icon                 string             `json:"icon,omitempty"`
	Workspace            string             `json:"workspace"`
	ConnectionID         string             `json:"connection_id,omitempty"`
	DefaultAgentID       string             `json:"default_agent_id"`
	DefaultProvider      string             `json:"default_provider,omitempty"`
	DefaultModel         string             `json:"default_model,omitempty"`
	DefaultEffort        string             `json:"default_effort,omitempty"`
	AgentConfigs         []BotAgentConfig   `json:"agent_configs,omitempty"`
	DefaultApprovalMode  string             `json:"default_approval_mode,omitempty"`
	Presets              []BotPreset        `json:"presets,omitempty"`
	SecretBindings       []BotSecretBinding `json:"secret_bindings,omitempty"`
	OfficeMode           bool               `json:"office_mode,omitempty"`
	Tags                 []string           `json:"tags,omitempty"`
	SourcePluginID       string             `json:"source_plugin_id,omitempty"`
	PluginDisabled       bool               `json:"plugin_disabled,omitempty"`
	HasAgentsMD          bool               `json:"has_agents_md,omitempty"`
	AgentsMDExcerpt      string             `json:"agents_md_excerpt,omitempty"`
	Skills               []BotSkillSummary  `json:"skills,omitempty"`
	SessionCount         int                `json:"session_count,omitempty"`
	ArchivedSessionCount int                `json:"archived_session_count,omitempty"`
	RunningCount         int                `json:"running_count,omitempty"`
	LastActiveAt         string             `json:"last_active_at,omitempty"`
	ActiveShare          *BotShareBrief     `json:"active_share,omitempty"`
	ActiveShares         []BotShareBrief    `json:"active_shares,omitempty"`
	ActiveShareCount     int                `json:"active_share_count,omitempty"`
	CreatedAt            string             `json:"created_at,omitempty"`
	UpdatedAt            string             `json:"updated_at,omitempty"`
}

// CreateBotRequest matches POST /api/v1/bots.
type CreateBotRequest struct {
	Name                string             `json:"name"`
	Slug                string             `json:"slug,omitempty"`
	Description         string             `json:"description,omitempty"`
	Icon                string             `json:"icon,omitempty"`
	Workspace           string             `json:"workspace"`
	ConnectionID        string             `json:"connection_id,omitempty"`
	DefaultAgentID      string             `json:"default_agent_id"`
	DefaultProvider     string             `json:"default_provider,omitempty"`
	DefaultModel        string             `json:"default_model,omitempty"`
	DefaultEffort       string             `json:"default_effort,omitempty"`
	AgentConfigs        []BotAgentConfig   `json:"agent_configs,omitempty"`
	DefaultApprovalMode string             `json:"default_approval_mode,omitempty"`
	Presets             []BotPreset        `json:"presets,omitempty"`
	SecretBindings      []BotSecretBinding `json:"secret_bindings,omitempty"`
	OfficeMode          bool               `json:"office_mode,omitempty"`
	Tags                []string           `json:"tags,omitempty"`
	WriteAgentsMD       bool               `json:"write_agents_md,omitempty"`
	AgentsMD            string             `json:"agents_md,omitempty"`
}

// BotDocsResponse matches GET /api/v1/bots/{id}/docs.
type BotDocsResponse struct {
	Bot            BotSummary        `json:"bot"`
	AgentsMDPath   string            `json:"agents_md_path"`
	AgentsMDExists bool              `json:"agents_md_exists"`
	AgentsMD       string            `json:"agents_md"`
	Skills         []BotSkillSummary `json:"skills,omitempty"`
}

// InvokeBotRequest matches POST /api/v1/bots/{id}/invoke.
type InvokeBotRequest struct {
	OperationID   string   `json:"operation_id,omitempty"`
	Title         string   `json:"title,omitempty"`
	Prompt        string   `json:"prompt"`
	AgentID       string   `json:"agent_id,omitempty"`
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
}

// BotGroupMember matches Member in GET/POST/PATCH /api/v1/bot-groups.
type BotGroupMember struct {
	ID               string  `json:"id,omitempty"`
	MachineID        string  `json:"machine_id"`
	AgentID          string  `json:"agent_id"`
	Name             *string `json:"name"`
	Alias            *string `json:"alias"`
	SystemRolePrompt *string `json:"system_role_prompt,omitempty"`
	ModelProvider    *string `json:"model_provider,omitempty"`
	ModelName        *string `json:"model_name,omitempty"`
	ThinkingEffort   *string `json:"thinking_effort,omitempty"`
	ApprovalPolicy   *string `json:"approval_policy,omitempty"`
	Workspace        *string `json:"workspace,omitempty"`
	SourceSessionID  *string `json:"source_session_id,omitempty"`
	ForkSessionID    *string `json:"fork_session_id,omitempty"`
}

// BotGroupMemberState tracks one group member's live status.
type BotGroupMemberState struct {
	Status    string `json:"status"`
	Muted     bool   `json:"muted,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	LastError string `json:"last_error,omitempty"`
	UpdatedAt string `json:"updated_at"`
}

// BotGroup matches GET /api/v1/bot-groups items.
type BotGroup struct {
	ID             string                         `json:"id"`
	Name           string                         `json:"name"`
	Description    string                         `json:"description"`
	Members        []BotGroupMember               `json:"members"`
	MaxHops        int                            `json:"max_hops"`
	ActiveHop      int                            `json:"active_hop"`
	ActiveSpeaker  *string                        `json:"active_speaker_agent_id,omitempty"`
	ActiveSpeakers []string                       `json:"active_speakers,omitempty"`
	MemberStates   map[string]BotGroupMemberState `json:"member_states,omitempty"`
	CreatedAt      string                         `json:"created_at"`
	UpdatedAt      string                         `json:"updated_at"`
	StoppedAt      string                         `json:"stopped_at,omitempty"`
}

// BotGroupMessage matches GET/POST /api/v1/bot-groups/{id}/messages.
type BotGroupMessage struct {
	ID             string           `json:"id"`
	GroupID        string           `json:"group_id"`
	SenderType     string           `json:"sender_type"`
	SenderID       string           `json:"sender_id"`
	SenderMemberID string           `json:"sender_member_id,omitempty"`
	SenderName     string           `json:"sender_name"`
	Text           string           `json:"text"`
	Mentions       []string         `json:"mentions,omitempty"`
	HopCount       int              `json:"hop_count"`
	CreatedAt      string           `json:"created_at"`
	SessionID      string           `json:"session_id,omitempty"`
	Attachments    []map[string]any `json:"attachments,omitempty"`
}

// SendGroupMessageRequest matches POST /api/v1/bot-groups/{id}/messages.
type SendGroupMessageRequest struct {
	Text           string   `json:"text"`
	AttachmentIDs  []string `json:"attachment_ids,omitempty"`
	TargetAgentID  string   `json:"target_agent_id,omitempty"`
	TargetMemberID string   `json:"target_member_id,omitempty"`
	Mentions       []string `json:"mentions,omitempty"`
}

// --- IM Bridge Types (/api/v1/ext/im-bridge/*) ---

// IMChannelStatus matches ChannelRuntimeStatus inside GET /api/v1/ext/im-bridge/overview.
type IMChannelStatus struct {
	Channel           string `json:"channel"` // wechat | dingtalk | telegram
	Label             string `json:"label"`
	Enabled           bool   `json:"enabled"`
	Configured        bool   `json:"configured"`
	MuteNotifications bool   `json:"mute_notifications,omitempty"`
	State             string `json:"state"`
	StatusDetail      string `json:"status_detail,omitempty"`
	AccountLabel      string `json:"account_label,omitempty"`
	DefaultTarget     string `json:"default_target,omitempty"`
	ContextPrimed     bool   `json:"context_primed,omitempty"`
	PendingPushes     int    `json:"pending_pushes,omitempty"`
	LastActivityAt    string `json:"last_activity_at,omitempty"`
	LastError         string `json:"last_error,omitempty"`
	SecretSet         bool   `json:"secret_set"`
	MaskedSecret      string `json:"masked_secret,omitempty"`
}

// IMKnownTarget matches KnownTarget inside GET /api/v1/ext/im-bridge/overview.
type IMKnownTarget struct {
	Channel       string `json:"channel"`
	TargetID      string `json:"target_id"`
	DisplayName   string `json:"display_name,omitempty"`
	ChatType      string `json:"chat_type,omitempty"`
	HasContext    bool   `json:"has_context,omitempty"`
	LastMessageAt string `json:"last_message_at,omitempty"`
}

// IMChatBinding matches ChatBinding inside GET /api/v1/ext/im-bridge/overview.
type IMChatBinding struct {
	Key          string `json:"key"`
	Channel      string `json:"channel"`
	TargetID     string `json:"target_id"`
	DisplayName  string `json:"display_name,omitempty"`
	BotID        string `json:"bot_id,omitempty"`
	BotSlug      string `json:"bot_slug,omitempty"`
	BotName      string `json:"bot_name,omitempty"`
	BotWorkspace string `json:"bot_workspace,omitempty"`
	SessionKey   string `json:"session_key,omitempty"`
	SessionTitle string `json:"session_title,omitempty"`
	UpdatedAt    string `json:"updated_at"`
}

// IMMessageLogEntry matches MessageLogEntry inside GET /api/v1/ext/im-bridge/overview.
type IMMessageLogEntry struct {
	ID         string `json:"id"`
	Direction  string `json:"direction"`
	Channel    string `json:"channel"`
	TargetID   string `json:"target_id"`
	Kind       string `json:"kind"`
	Summary    string `json:"summary"`
	SessionKey string `json:"session_key,omitempty"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	Timestamp  string `json:"timestamp"`
}

// IMQRLoginSession matches QRLoginSession inside IM Bridge WeChat QR login.
type IMQRLoginSession struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	QRCode     string `json:"qrcode,omitempty"`
	QRContent  string `json:"qr_content,omitempty"`
	QRImageURL string `json:"qr_image_url,omitempty"`
	BotID      string `json:"bot_id,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
}

// IMBridgeOverview matches GET /api/v1/ext/im-bridge/overview.
type IMBridgeOverview struct {
	PluginEnabled bool                `json:"plugin_enabled"`
	Config        map[string]any      `json:"config,omitempty"`
	Channels      []IMChannelStatus   `json:"channels"`
	QRLogin       *IMQRLoginSession   `json:"qr_login,omitempty"`
	Targets       []IMKnownTarget     `json:"targets"`
	Bindings      []IMChatBinding     `json:"bindings"`
	RecentLogs    []IMMessageLogEntry `json:"recent_logs"`
}

// IMNotificationPolicy matches NotificationPolicy inside config.settings.notifications.
type IMNotificationPolicy struct {
	Enabled            *bool `json:"enabled,omitempty"`
	ForwardApprovals   bool  `json:"forward_approvals"`
	ForwardCompletions bool  `json:"forward_completions"`
	ForwardFailures    bool  `json:"forward_failures"`
}

// IMBridgeSettings matches PUT /api/v1/ext/im-bridge/settings.
type IMBridgeSettings struct {
	DefaultPushChannel string               `json:"default_push_channel,omitempty"`
	DefaultBotID       string               `json:"default_bot_id,omitempty"`
	DefaultSessionKey  string               `json:"default_session_key,omitempty"`
	AutoForwardImages  bool                 `json:"auto_forward_images"`
	Notifications      IMNotificationPolicy `json:"notifications"`
}

// IMSendRequest matches POST /api/v1/ext/im-bridge/send.
type IMSendRequest struct {
	Channel      string `json:"channel,omitempty"` // wechat | dingtalk | telegram | all | ""
	Target       string `json:"target,omitempty"`
	Kind         string `json:"kind,omitempty"` // auto | text | image | qr | file
	Text         string `json:"text,omitempty"`
	Caption      string `json:"caption,omitempty"`
	Content      string `json:"content,omitempty"`   // raw QR payload text/URL for kind=qr
	FilePath     string `json:"file_path,omitempty"` // workspace-relative or absolute path
	ImageURL     string `json:"image_url,omitempty"` // optional http(s) URL for kind=image
	FileName     string `json:"file_name,omitempty"`
	AttachmentID string `json:"attachment_id,omitempty"`
	SessionKey   string `json:"session_key,omitempty"`
	QueueOnMiss  bool   `json:"queue_on_miss,omitempty"`
}

// --- Share Inbox Types (/api/v1/share-inbox/*) ---

// ShareInboxFile matches ShareFile inside ShareInboxItem.
type ShareInboxFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MediaType   string `json:"media_type"`
	Size        int64  `json:"size"`
	IsImage     bool   `json:"is_image"`
	FromArchive bool   `json:"from_archive,omitempty"`
	ArchiveName string `json:"archive_name,omitempty"`
	SourcePath  string `json:"source_path,omitempty"`
	URL         string `json:"url"`
}

// ShareInboxItem matches GET /api/v1/share-inbox items.
type ShareInboxItem struct {
	ID               string           `json:"id"`
	SourceApp        string           `json:"source_app"`
	Title            string           `json:"title,omitempty"`
	Description      string           `json:"description,omitempty"`
	Text             string           `json:"text,omitempty"`
	URL              string           `json:"url,omitempty"`
	ExtractedText    string           `json:"extracted_text,omitempty"`
	Files            []ShareInboxFile `json:"files"`
	AvailableFormats []string         `json:"available_formats,omitempty"`
	Status           string           `json:"status"` // pending | routed | dismissed
	RoutedTarget     string           `json:"routed_target,omitempty"`
	CreatedAt        string           `json:"created_at"`
	UpdatedAt        string           `json:"updated_at"`
}

// ShareTargetStatus matches GET /api/v1/share-inbox/status.
type ShareTargetStatus struct {
	Platform        string `json:"platform"`
	Supported       bool   `json:"supported"`
	Registered      bool   `json:"registered"`
	PackageFullName string `json:"package_full_name,omitempty"`
	ExecutablePath  string `json:"executable_path,omitempty"`
	Message         string `json:"message,omitempty"`
}

// ShareInboxNotice represents an operational notice returned by GET /api/v1/share-inbox
// or pushed via WS share_inbox.notice (e.g. WeChat shareSender self-heal prompt).
type ShareInboxNotice struct {
	ID        string `json:"id"`
	Kind      string `json:"kind,omitempty"`
	Title     string `json:"title,omitempty"`
	Message   string `json:"message"`
	SourceApp string `json:"source_app,omitempty"`
	Repaired  bool   `json:"repaired,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// ShareInboxListResponse matches GET /api/v1/share-inbox.
type ShareInboxListResponse struct {
	OK           bool              `json:"ok"`
	Items        []ShareInboxItem  `json:"items"`
	PendingCount int               `json:"pending_count"`
	Notice       *ShareInboxNotice `json:"notice,omitempty"`
}

// WeChatMPStatus summarizes wechat-mp-secret configuration via Secret Vault.
type WeChatMPStatus struct {
	Configured bool                `json:"configured"`
	Secrets    []SecretView        `json:"secrets"`
	Audit      []SecretAuditRecord `json:"audit,omitempty"`
}

// --- Bots API Methods ---

// ListBots fetches all Specialist Bots via GET /api/v1/bots.
func (c *Client) ListBots(ctx context.Context) ([]BotSummary, error) {
	var res struct {
		Items []BotSummary `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bots", nil, &res)
	return res.Items, err
}

func decodeBotSummaryPayload(raw json.RawMessage) (BotSummary, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return BotSummary{}, nil
	}
	var env struct {
		Bot *BotSummary `json:"bot"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && env.Bot != nil && (env.Bot.ID != "" || env.Bot.Slug != "" || env.Bot.Name != "") {
		return *env.Bot, nil
	}
	var flat BotSummary
	if err := json.Unmarshal(raw, &flat); err != nil {
		return BotSummary{}, err
	}
	return flat, nil
}

// GetBot fetches a single Specialist Bot via GET /api/v1/bots/{id}.
func (c *Client) GetBot(ctx context.Context, idOrSlug string) (BotSummary, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/bots/"+url.PathEscape(idOrSlug), nil, &raw); err != nil {
		return BotSummary{}, err
	}
	return decodeBotSummaryPayload(raw)
}

// CreateBot creates a Specialist Bot via POST /api/v1/bots.
func (c *Client) CreateBot(ctx context.Context, req CreateBotRequest) (BotSummary, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/bots", req, &raw); err != nil {
		return BotSummary{}, err
	}
	return decodeBotSummaryPayload(raw)
}

// UpdateBot patches a Specialist Bot (including secret_bindings) via PATCH /api/v1/bots/{id}.
func (c *Client) UpdateBot(ctx context.Context, id string, patch map[string]any) (BotSummary, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodPatch, "/api/v1/bots/"+url.PathEscape(id), patch, &raw); err != nil {
		return BotSummary{}, err
	}
	return decodeBotSummaryPayload(raw)
}

// ListBotJobDeliverables fetches classified job output artifacts via GET /api/v1/bots/{id}/jobs/{job_id}/deliverables.
func (c *Client) ListBotJobDeliverables(ctx context.Context, botID, jobID, sessionID, agentID string) (BotJobDeliverablesResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(sessionID) != "" {
		q.Set("session_id", strings.TrimSpace(sessionID))
	}
	if strings.TrimSpace(agentID) != "" {
		q.Set("agent_id", strings.TrimSpace(agentID))
	}
	pathStr := "/api/v1/bots/" + url.PathEscape(botID) + "/jobs/" + url.PathEscape(jobID) + "/deliverables"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res BotJobDeliverablesResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// DeleteBot removes a Specialist Bot via DELETE /api/v1/bots/{id}.
func (c *Client) DeleteBot(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/bots/"+url.PathEscape(id), nil, nil)
}

// GetBotDocs fetches AGENTS.md and skills for a Bot via GET /api/v1/bots/{id}/docs.
func (c *Client) GetBotDocs(ctx context.Context, id string) (BotDocsResponse, error) {
	var res BotDocsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bots/"+url.PathEscape(id)+"/docs", nil, &res)
	return res, err
}

// SaveBotAgentsMD updates a Bot's AGENTS.md via PUT /api/v1/bots/{id}/agents-md.
func (c *Client) SaveBotAgentsMD(ctx context.Context, id, content string) error {
	return c.doJSON(ctx, http.MethodPut, "/api/v1/bots/"+url.PathEscape(id)+"/agents-md", map[string]any{"content": content}, nil)
}

// InvokeBot dispatches a new job session to a Specialist Bot via POST /api/v1/bots/{id}/invoke.
func (c *Client) InvokeBot(ctx context.Context, id string, req InvokeBotRequest) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bots/"+url.PathEscape(id)+"/invoke", req, &res)
	return res, err
}

// ListBotShares lists all active Bot share links via GET /api/v1/bots/shares (or scoped to botID).
func (c *Client) ListBotShares(ctx context.Context, botID string) ([]BotShareBrief, error) {
	pathStr := "/api/v1/bots/shares"
	if strings.TrimSpace(botID) != "" {
		pathStr = "/api/v1/bots/" + url.PathEscape(botID) + "/shares"
	}
	var res struct {
		Items  []BotShareBrief `json:"items"`
		Shares []BotShareBrief `json:"shares"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	if len(res.Items) > 0 {
		return res.Items, err
	}
	return res.Shares, err
}

// CreateBotShare creates an ephemeral share link for a Bot via POST /api/v1/bots/{id}/shares.
func (c *Client) CreateBotShare(ctx context.Context, botID string, payload map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bots/"+url.PathEscape(botID)+"/shares", payload, &res)
	return res, err
}

// DeleteBotShare revokes a Bot share link via DELETE /api/v1/bots/{botID}/shares/{shareID}.
func (c *Client) DeleteBotShare(ctx context.Context, botID, shareID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/bots/"+url.PathEscape(botID)+"/shares/"+url.PathEscape(shareID), nil, nil)
}

// GetTailcatStatus fetches Tailcat share binary status via GET /api/v1/bots/tailcat/status.
func (c *Client) GetTailcatStatus(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bots/tailcat/status", nil, &res)
	return res, err
}

// --- Bot Groups & Collab Stage API Methods ---

// ListBotGroups fetches persistent Agent groups via GET /api/v1/bot-groups.
func (c *Client) ListBotGroups(ctx context.Context) ([]BotGroup, error) {
	var res struct {
		Items []BotGroup `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bot-groups", nil, &res)
	return res.Items, err
}

// GetBotGroup fetches one group via GET /api/v1/bot-groups/{id}.
func (c *Client) GetBotGroup(ctx context.Context, groupID string) (BotGroup, error) {
	var res struct {
		Group BotGroup `json:"group"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bot-groups/"+url.PathEscape(groupID), nil, &res)
	return res.Group, err
}

// CreateBotGroup creates a group via POST /api/v1/bot-groups.
func (c *Client) CreateBotGroup(ctx context.Context, name, description string, members []BotGroupMember, maxHops int) (BotGroup, error) {
	body := map[string]any{
		"name":        name,
		"description": description,
		"members":     members,
	}
	if maxHops > 0 {
		body["max_hops"] = maxHops
	}
	var res struct {
		OK    bool     `json:"ok"`
		Group BotGroup `json:"group"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bot-groups", body, &res)
	return res.Group, err
}

// UpdateBotGroup updates a group via PATCH /api/v1/bot-groups/{id}.
func (c *Client) UpdateBotGroup(ctx context.Context, groupID string, patch map[string]any) (BotGroup, error) {
	var res struct {
		OK    bool     `json:"ok"`
		Group BotGroup `json:"group"`
	}
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/bot-groups/"+url.PathEscape(groupID), patch, &res)
	return res.Group, err
}

// DeleteBotGroup deletes a group via DELETE /api/v1/bot-groups/{id}.
func (c *Client) DeleteBotGroup(ctx context.Context, groupID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/bot-groups/"+url.PathEscape(groupID), nil, nil)
}

// ListGroupMessages fetches group chat messages via GET /api/v1/bot-groups/{id}/messages.
func (c *Client) ListGroupMessages(ctx context.Context, groupID string) ([]BotGroupMessage, error) {
	var res struct {
		Items []BotGroupMessage `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bot-groups/"+url.PathEscape(groupID)+"/messages", nil, &res)
	return res.Items, err
}

// SendGroupMessage posts a message to a group via POST /api/v1/bot-groups/{id}/messages.
func (c *Client) SendGroupMessage(ctx context.Context, groupID string, req SendGroupMessageRequest) (BotGroupMessage, error) {
	var res struct {
		OK      bool            `json:"ok"`
		Message BotGroupMessage `json:"message"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bot-groups/"+url.PathEscape(groupID)+"/messages", req, &res)
	return res.Message, err
}

// StopBotGroup stops active speaker turns via POST /api/v1/bot-groups/{id}/stop.
func (c *Client) StopBotGroup(ctx context.Context, groupID string) (BotGroup, error) {
	var res struct {
		OK    bool     `json:"ok"`
		Group BotGroup `json:"group"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bot-groups/"+url.PathEscape(groupID)+"/stop", map[string]any{}, &res)
	return res.Group, err
}

// RetryBotGroup retries coordination via POST /api/v1/bot-groups/{id}/retry.
func (c *Client) RetryBotGroup(ctx context.Context, groupID string) (BotGroup, error) {
	var res struct {
		OK    bool     `json:"ok"`
		Group BotGroup `json:"group"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/bot-groups/"+url.PathEscape(groupID)+"/retry", map[string]any{}, &res)
	return res.Group, err
}

// --- IM Bridge API Methods (/api/v1/ext/im-bridge/*) ---

// GetIMBridgeOverview fetches channels, targets, bindings, and logs via GET /api/v1/ext/im-bridge/overview.
func (c *Client) GetIMBridgeOverview(ctx context.Context) (IMBridgeOverview, error) {
	var res IMBridgeOverview
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/im-bridge/overview", nil, &res)
	return res, err
}

// StartIMBridgeWeChatQR begins WeChat iLink QR login via POST /api/v1/ext/im-bridge/channels/wechat/qr-start.
func (c *Client) StartIMBridgeWeChatQR(ctx context.Context, baseURL string) (IMQRLoginSession, error) {
	var res IMQRLoginSession
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/im-bridge/channels/wechat/qr-start", map[string]any{"base_url": baseURL}, &res)
	return res, err
}

// GetIMBridgeWeChatQRStatus polls QR login via GET /api/v1/ext/im-bridge/channels/wechat/qr-status.
func (c *Client) GetIMBridgeWeChatQRStatus(ctx context.Context) (IMQRLoginSession, error) {
	var res IMQRLoginSession
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/im-bridge/channels/wechat/qr-status", nil, &res)
	return res, err
}

// UpdateIMBridgeChannelConfig updates WeChat, DingTalk, or Telegram config via PUT /api/v1/ext/im-bridge/channels/{channel}.
func (c *Client) UpdateIMBridgeChannelConfig(ctx context.Context, channel string, cfg map[string]any) (IMBridgeOverview, error) {
	var res IMBridgeOverview
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/ext/im-bridge/channels/"+url.PathEscape(channel), cfg, &res)
	return res, err
}

// TestIMBridgeChannel tests DingTalk or Telegram channel connectivity via POST /api/v1/ext/im-bridge/channels/{channel}/test.
func (c *Client) TestIMBridgeChannel(ctx context.Context, channel string) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/im-bridge/channels/"+url.PathEscape(channel)+"/test", map[string]any{}, &res)
	return res, err
}

// ReconnectIMBridgeChannel triggers channel reconnect via POST /api/v1/ext/im-bridge/channels/{channel}/reconnect.
func (c *Client) ReconnectIMBridgeChannel(ctx context.Context, channel string) (IMBridgeOverview, error) {
	var res IMBridgeOverview
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/im-bridge/channels/"+url.PathEscape(channel)+"/reconnect", map[string]any{}, &res)
	return res, err
}

// UpdateIMBridgeSettings updates global IM routing and notification settings via PUT /api/v1/ext/im-bridge/settings.
func (c *Client) UpdateIMBridgeSettings(ctx context.Context, settings IMBridgeSettings) (IMBridgeSettings, error) {
	var res IMBridgeSettings
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/ext/im-bridge/settings", settings, &res)
	return res, err
}

// SendIMBridgeMessage sends an outbound message via POST /api/v1/ext/im-bridge/send.
func (c *Client) SendIMBridgeMessage(ctx context.Context, req IMSendRequest) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/im-bridge/send", req, &res)
	return res, err
}

// UpsertIMBridgeBinding binds an IM target to a Bot or session via PUT /api/v1/ext/im-bridge/bindings.
func (c *Client) UpsertIMBridgeBinding(ctx context.Context, channel, targetID, botID, sessionKey string) (IMChatBinding, error) {
	var res IMChatBinding
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/ext/im-bridge/bindings", map[string]any{
		"channel":     channel,
		"target_id":   targetID,
		"bot_id":      botID,
		"session_key": sessionKey,
	}, &res)
	return res, err
}

// DeleteIMBridgeBinding deletes a binding via DELETE /api/v1/ext/im-bridge/bindings/{key}.
func (c *Client) DeleteIMBridgeBinding(ctx context.Context, key string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/ext/im-bridge/bindings/"+url.PathEscape(key), nil, nil)
}

// --- Share Inbox API Methods (/api/v1/share-inbox/*) ---

// ListShareInbox lists shared items via GET /api/v1/share-inbox?status=...
func (c *Client) ListShareInbox(ctx context.Context, status string) (ShareInboxListResponse, error) {
	pathStr := "/api/v1/share-inbox"
	if strings.TrimSpace(status) != "" {
		pathStr += "?status=" + url.QueryEscape(status)
	}
	var res ShareInboxListResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetShareInboxStatus fetches native OS Share Target registration status via GET /api/v1/share-inbox/status.
func (c *Client) GetShareInboxStatus(ctx context.Context) (ShareTargetStatus, error) {
	var res struct {
		OK     bool              `json:"ok"`
		Status ShareTargetStatus `json:"status"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/share-inbox/status", nil, &res)
	return res.Status, err
}

// PromoteShareInboxAttachments accepts a shared item's files into Astrorder attachments via POST /api/v1/share-inbox/{id}/promote-attachments.
func (c *Client) PromoteShareInboxAttachments(ctx context.Context, id string, fileIDs ...string) ([]Attachment, error) {
	body := map[string]any{}
	if len(fileIDs) > 0 {
		body["file_ids"] = fileIDs
	}
	var res struct {
		OK          bool         `json:"ok"`
		Attachments []Attachment `json:"attachments"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/share-inbox/"+url.PathEscape(id)+"/promote-attachments", body, &res)
	return res.Attachments, err
}

// DismissShareInboxItem marks a shared item dismissed via POST /api/v1/share-inbox/{id}/dismiss.
func (c *Client) DismissShareInboxItem(ctx context.Context, id string) error {
	return c.DismissShareInboxItemWithStatus(ctx, id, "dismissed", "")
}

// DismissShareInboxItemWithStatus marks a shared item dismissed or routed via POST /api/v1/share-inbox/{id}/dismiss.
func (c *Client) DismissShareInboxItemWithStatus(ctx context.Context, id, status, routedTarget string) error {
	body := map[string]any{}
	if s := strings.TrimSpace(status); s != "" {
		body["status"] = s
	}
	if rt := strings.TrimSpace(routedTarget); rt != "" {
		body["routed_target"] = rt
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/share-inbox/"+url.PathEscape(id)+"/dismiss", body, nil)
}

// IngestShareInboxText ingests shared text/URL into POST /api/v1/share-inbox/ingest.
func (c *Client) IngestShareInboxText(ctx context.Context, sourceApp, title, text, shareURL string) (ShareInboxItem, error) {
	body := map[string]any{}
	if s := strings.TrimSpace(sourceApp); s != "" {
		body["source_app"] = s
	}
	if t := strings.TrimSpace(title); t != "" {
		body["title"] = t
	}
	if tx := strings.TrimSpace(text); tx != "" {
		body["text"] = tx
	}
	if u := strings.TrimSpace(shareURL); u != "" {
		body["url"] = u
	}
	var res struct {
		OK   bool           `json:"ok"`
		Item ShareInboxItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/share-inbox/ingest", body, &res)
	return res.Item, err
}

// IngestShareInboxFile uploads a shared file via multipart POST /api/v1/share-inbox/ingest.
func (c *Client) IngestShareInboxFile(ctx context.Context, sourceApp, title, fileName, mediaType string, data []byte) (ShareInboxItem, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if s := strings.TrimSpace(sourceApp); s != "" {
		_ = mw.WriteField("source_app", s)
	}
	cleanName := filepath.Base(strings.TrimSpace(fileName))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		cleanName = "shared-file"
	}
	if t := strings.TrimSpace(title); t != "" {
		_ = mw.WriteField("title", t)
	} else {
		_ = mw.WriteField("title", cleanName)
	}
	ct := strings.TrimSpace(mediaType)
	if ct == "" {
		ct = "application/octet-stream"
	}
	safeName := strings.ReplaceAll(cleanName, `"`, "_")
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename="%s"`, safeName))
	h.Set("Content-Type", ct)
	fw, err := mw.CreatePart(h)
	if err != nil {
		return ShareInboxItem{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return ShareInboxItem{}, err
	}
	if err := mw.Close(); err != nil {
		return ShareInboxItem{}, err
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/share-inbox/ingest", &buf, mw.FormDataContentType(), 28<<20)
	if err != nil {
		return ShareInboxItem{}, err
	}
	var res struct {
		OK   bool           `json:"ok"`
		Item ShareInboxItem `json:"item"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return ShareInboxItem{}, err
	}
	return res.Item, nil
}

// DeleteShareInboxItem deletes a shared item via DELETE /api/v1/share-inbox/{id}.
func (c *Client) DeleteShareInboxItem(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/share-inbox/"+url.PathEscape(id), nil, nil)
}

// --- WeChat MP (wechat-mp-secret via Secret Vault + Zero-Plaintext Agent Broker) ---

// GetWeChatMPStatus inspects configured WeChat MP secrets (provider_id == "wechat-mp") and recent audit activity.
func (c *Client) GetWeChatMPStatus(ctx context.Context) (WeChatMPStatus, error) {
	list, err := c.ListSecrets(ctx)
	if err != nil {
		return WeChatMPStatus{}, err
	}
	var matched []SecretView
	for _, s := range list.Items {
		if s.ProviderID == "wechat-mp" || strings.Contains(strings.ToLower(s.Slug), "wechat_mp") {
			matched = append(matched, s)
		}
	}
	out := WeChatMPStatus{
		Configured: len(matched) > 0,
		Secrets:    matched,
	}
	if len(matched) > 0 {
		if audit, aErr := c.ListSecretAudit(ctx, 20, matched[0].ID); aErr == nil {
			out.Audit = audit
		}
	}
	return out, nil
}

// WeChatMPProxyHTTP executes a zero-plaintext WeChat MP API call (e.g. draft/batchget, material/batchget_material)
// through POST /api/v1/agent/invoke (capability: "secrets.http").
func (c *Client) WeChatMPProxyHTTP(ctx context.Context, alias, method, targetURL string, body any) (map[string]any, error) {
	input := map[string]any{
		"alias":  alias,
		"method": method,
		"url":    targetURL,
		"auth":   "token",
	}
	if body != nil {
		input["body"] = body
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "secrets.http",
		"input":      input,
	}, &res)
	return res, err
}
