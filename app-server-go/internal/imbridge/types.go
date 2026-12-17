package imbridge

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"astrorder.dev/app-server/internal/pluginhost"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	PluginID           = "im-bridge"
	PagePath           = "/im-bridge"
	PanelID            = "im-bridge-panel"
	MediaType          = "application/x-im-bridge"
	SignalKindIMAlerts = "im.alerts"

	ChannelWeChat   = "wechat"
	ChannelDingTalk = "dingtalk"
	ChannelTelegram = "telegram"

	SendKindAuto  = "auto"
	SendKindText  = "text"
	SendKindImage = "image"
	SendKindVideo = "video"
	SendKindQR    = "qr"
	SendKindFile  = "file"

	DefaultWeChatBaseURL    = "https://ilinkai.weixin.qq.com"
	DefaultWeChatCDNBaseURL = "https://novac2c.cdn.weixin.qq.com/c2c"
	DefaultDingTalkAPIBase  = "https://api.dingtalk.com"
	DefaultDingTalkOAPIBase = "https://oapi.dingtalk.com"
	DefaultTelegramAPIBase  = "https://api.telegram.org"

	maxMessageLogs       = 100
	maxPendingWeChatPush = 12
)

var (
	maxImageBytes       = 20 << 20  // 20 MiB for inline images & QR codes
	maxVideoInlineBytes = 20 << 20  // 20 MiB threshold for inline video; larger videos automatically fall back to file
	maxFileBytes        = 100 << 20 // 100 MiB for file attachments (including large videos sent as files)
)

var (
	ErrNotFound              = errors.New("im-bridge resource not found")
	ErrInvalid               = errors.New("invalid im-bridge request")
	ErrDisabled              = errors.New("im-bridge plugin is disabled")
	ErrNotificationsDisabled = errors.New("im proactive notifications are disabled")
	ErrNotConnected          = errors.New("im channel is not connected")
	ErrNeedsContext          = errors.New("wechat context_token is missing or expired")
)

// SessionSubmitter submits a user message (with optional attachment IDs) into an Astrorder session.
type SessionSubmitter func(ctx context.Context, payload map[string]any) (map[string]any, error)

// SessionHistoryReader returns recent transcript messages for a session.
type SessionHistoryReader func(ctx context.Context, agentID, sessionID string, limit int) ([]map[string]any, error)

// EventSubscriber subscribes to real-time Astrorder store events.
type EventSubscriber interface {
	Subscribe() (<-chan *store.Event, func())
}

// EventPublisher publishes events into Astrorder's real-time EventHub.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// BotInfo summarizes an Astrorder specialist Bot available for IM channel binding and /bots, /new, /bot commands.
type BotInfo struct {
	ID             string `json:"id"`
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	Workspace      string `json:"workspace,omitempty"`
	ConnectionID   string `json:"connection_id,omitempty"`
	DefaultAgentID string `json:"default_agent_id,omitempty"`
}

// BotDispatchRequest spawns a clean session under a Specialist Bot with an initial prompt and optional attachments.
type BotDispatchRequest struct {
	OperationID   string
	Bot           string
	Prompt        string
	Title         string
	AgentID       string
	AttachmentIDs []string
}

// BotDispatchResult captures the spawned session created when dispatching a specialist Bot from IM.
type BotDispatchResult struct {
	BotID        string
	BotSlug      string
	BotName      string
	BotWorkspace string
	SessionKey   string
	SessionID    string
	AgentID      string
	SessionTitle string
}

// BotDispatcher integrates im-bridge Bot bindings and slash commands (/bots, /bind, /new, /bot) with Astrorder's Bots service.
type BotDispatcher interface {
	ListBots(ctx context.Context) ([]BotInfo, error)
	DispatchBot(ctx context.Context, req BotDispatchRequest) (*BotDispatchResult, error)
}

// Options wires dependencies into the builtin IM Bridge plugin service.
type Options struct {
	Store          *store.Store
	Resolver       *targetfs.Resolver
	AttachmentsDir string
	SessionSubmit  SessionSubmitter
	HistoryReader  SessionHistoryReader
	BotDispatcher  BotDispatcher
	EventSub       EventSubscriber
	EventPub       EventPublisher
	HTTPClient     *http.Client
	Logger         *slog.Logger
	Context        context.Context
}

// WeChatConfig stores non-secret configuration for the official WeChat iLink Bot channel.
type WeChatConfig struct {
	Enabled           bool     `json:"enabled"`
	BaseURL           string   `json:"base_url,omitempty"`
	CDNBaseURL        string   `json:"cdn_base_url,omitempty"`
	BotID             string   `json:"bot_id,omitempty"`
	DefaultUserID     string   `json:"default_user_id,omitempty"`
	AllowedUsers      []string `json:"allowed_users,omitempty"`
	AutoFlushQueued   bool     `json:"auto_flush_queued"`
	MuteNotifications bool     `json:"mute_notifications"`
}

// WeChatConfigUpdate carries partial updates for WeChat channel settings.
type WeChatConfigUpdate struct {
	Enabled           *bool    `json:"enabled"`
	BaseURL           *string  `json:"base_url"`
	CDNBaseURL        *string  `json:"cdn_base_url"`
	BotToken          *string  `json:"bot_token"`
	BotID             *string  `json:"bot_id"`
	DefaultUserID     *string  `json:"default_user_id"`
	AllowedUsers      []string `json:"allowed_users"`
	AutoFlushQueued   *bool    `json:"auto_flush_queued"`
	MuteNotifications *bool    `json:"mute_notifications"`
}

// DingTalkConfig stores non-secret configuration for DingTalk Stream Mode Bot.
type DingTalkConfig struct {
	Enabled           bool     `json:"enabled"`
	APIBaseURL        string   `json:"api_base_url,omitempty"`
	OAPIBaseURL       string   `json:"oapi_base_url,omitempty"`
	ClientID          string   `json:"client_id,omitempty"`
	RobotCode         string   `json:"robot_code,omitempty"`
	DefaultTarget     string   `json:"default_target,omitempty"` // "user:<staffId>" or "group:<openConversationId>"
	AllowedSenders    []string `json:"allowed_senders,omitempty"`
	MuteNotifications bool     `json:"mute_notifications"`
}

// DingTalkConfigUpdate carries partial updates for DingTalk channel settings.
type DingTalkConfigUpdate struct {
	Enabled           *bool    `json:"enabled"`
	APIBaseURL        *string  `json:"api_base_url"`
	OAPIBaseURL       *string  `json:"oapi_base_url"`
	ClientID          *string  `json:"client_id"`
	ClientSecret      *string  `json:"client_secret"`
	RobotCode         *string  `json:"robot_code"`
	DefaultTarget     *string  `json:"default_target"`
	AllowedSenders    []string `json:"allowed_senders"`
	MuteNotifications *bool    `json:"mute_notifications"`
}

// TelegramConfig stores non-secret configuration for Telegram Bot API.
type TelegramConfig struct {
	Enabled           bool     `json:"enabled"`
	APIBaseURL        string   `json:"api_base_url,omitempty"`
	ProxyURL          string   `json:"proxy_url,omitempty"`
	BotUsername       string   `json:"bot_username,omitempty"`
	DefaultChatID     string   `json:"default_chat_id,omitempty"`
	AllowedChatIDs    []string `json:"allowed_chat_ids,omitempty"`
	MuteNotifications bool     `json:"mute_notifications"`
}

// TelegramConfigUpdate carries partial updates for Telegram channel settings.
type TelegramConfigUpdate struct {
	Enabled           *bool    `json:"enabled"`
	APIBaseURL        *string  `json:"api_base_url"`
	ProxyURL          *string  `json:"proxy_url"`
	BotToken          *string  `json:"bot_token"`
	DefaultChatID     *string  `json:"default_chat_id"`
	AllowedChatIDs    []string `json:"allowed_chat_ids"`
	MuteNotifications *bool    `json:"mute_notifications"`
}

// NotificationPolicy configures proactive Astrorder -> IM notification forwarding.
type NotificationPolicy struct {
	Enabled            *bool `json:"enabled,omitempty"`
	ForwardApprovals   bool  `json:"forward_approvals"`
	ForwardCompletions bool  `json:"forward_completions"`
	ForwardFailures    bool  `json:"forward_failures"`
}

// IsEnabled reports whether global proactive IM notification forwarding is enabled.
// A nil Enabled pointer defaults to true for backward compatibility with persisted configs.
func (p NotificationPolicy) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

// Settings holds bridge-wide routing and notification preferences.
type Settings struct {
	DefaultPushChannel string             `json:"default_push_channel,omitempty"` // wechat | dingtalk | telegram | all
	DefaultBotID       string             `json:"default_bot_id,omitempty"`       // Specialist Bot ID (primary project binding)
	DefaultSessionKey  string             `json:"default_session_key,omitempty"`  // legacy fallback: agent_id::session_id
	AutoForwardImages  bool               `json:"auto_forward_images"`
	Notifications      NotificationPolicy `json:"notifications"`
}

// Config is the persisted non-secret configuration for im-bridge.
type Config struct {
	WeChat   WeChatConfig   `json:"wechat"`
	DingTalk DingTalkConfig `json:"dingtalk"`
	Telegram TelegramConfig `json:"telegram"`
	Settings Settings       `json:"settings"`
}

// DefaultConfig returns safe defaults (all channels disabled until configured).
func DefaultConfig() Config {
	notificationsEnabled := true
	return Config{
		WeChat: WeChatConfig{
			BaseURL:           DefaultWeChatBaseURL,
			CDNBaseURL:        DefaultWeChatCDNBaseURL,
			AutoFlushQueued:   true,
			MuteNotifications: true,
		},
		DingTalk: DingTalkConfig{
			APIBaseURL:  DefaultDingTalkAPIBase,
			OAPIBaseURL: DefaultDingTalkOAPIBase,
		},
		Telegram: TelegramConfig{
			APIBaseURL: DefaultTelegramAPIBase,
		},
		Settings: Settings{
			AutoForwardImages: true,
			Notifications: NotificationPolicy{
				Enabled:            &notificationsEnabled,
				ForwardApprovals:   true,
				ForwardCompletions: false,
				ForwardFailures:    true,
			},
		},
	}
}

// WeChatContextRecord caches the latest WeChat iLink context_token per user for replies & proactive pushes.
type WeChatContextRecord struct {
	UserID       string `json:"user_id"`
	ContextToken string `json:"context_token"`
	UpdatedAt    string `json:"updated_at"`
}

// KnownTarget tracks recently seen IM users/chats for easy selection in UI and Agent capabilities.
type KnownTarget struct {
	Channel       string `json:"channel"`
	TargetID      string `json:"target_id"`
	DisplayName   string `json:"display_name,omitempty"`
	ChatType      string `json:"chat_type,omitempty"` // direct | group
	HasContext    bool   `json:"has_context,omitempty"`
	LastMessageAt string `json:"last_message_at,omitempty"`
}

// ChatBinding maps an IM conversation (channel + chat_id) to a Specialist Bot (project)
// and tracks its current active session (or holds a legacy direct session binding).
// When BotID is set and SessionKey is empty (e.g. freshly bound or right after /new),
// the next inbound message automatically spawns a clean new session under that Bot.
type ChatBinding struct {
	Key          string `json:"key"` // "<channel>:<target_id>"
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

// MessageLogEntry records recent inbound/outbound IM activity for observability.
type MessageLogEntry struct {
	ID         string `json:"id"`
	Direction  string `json:"direction"` // inbound | outbound
	Channel    string `json:"channel"`
	TargetID   string `json:"target_id"`
	Kind       string `json:"kind"` // text | image | qr | file | command | system
	Summary    string `json:"summary"`
	SessionKey string `json:"session_key,omitempty"`
	Status     string `json:"status"` // ok | queued | error
	Error      string `json:"error,omitempty"`
	Timestamp  string `json:"timestamp"`
}

// QRLoginSession tracks an active WeChat iLink Bot QR code login flow.
type QRLoginSession struct {
	ID         string `json:"id"`
	Status     string `json:"status"` // idle | wait | scaned | confirmed | expired | error
	QRCode     string `json:"qrcode,omitempty"`
	QRContent  string `json:"qr_content,omitempty"`
	QRImageURL string `json:"qr_image_url,omitempty"` // data:image/png;base64,...
	BotID      string `json:"bot_id,omitempty"`
	UserID     string `json:"user_id,omitempty"`
	BaseURL    string `json:"base_url,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
	StartedAt  string `json:"started_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
}

// ChannelRuntimeStatus summarizes live connection state for one IM channel.
type ChannelRuntimeStatus struct {
	Channel           string `json:"channel"`
	Label             string `json:"label"`
	Enabled           bool   `json:"enabled"`
	Configured        bool   `json:"configured"`
	MuteNotifications bool   `json:"mute_notifications,omitempty"`
	State             string `json:"state"` // disabled | unconfigured | connecting | connected | error | auth_expired
	StatusDetail   string `json:"status_detail,omitempty"`
	AccountLabel   string `json:"account_label,omitempty"`
	DefaultTarget  string `json:"default_target,omitempty"`
	ContextPrimed  bool   `json:"context_primed,omitempty"`
	PendingPushes  int    `json:"pending_pushes,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	LastError      string `json:"last_error,omitempty"`
	SecretSet      bool   `json:"secret_set"`
	MaskedSecret   string `json:"masked_secret,omitempty"`
}

// Overview is returned by GET /api/v1/ext/im-bridge/overview.
type Overview struct {
	PluginEnabled bool                   `json:"plugin_enabled"`
	Config        Config                 `json:"config"`
	Channels      []ChannelRuntimeStatus `json:"channels"`
	QRLogin       *QRLoginSession        `json:"qr_login,omitempty"`
	Targets       []KnownTarget          `json:"targets"`
	Bindings      []ChatBinding          `json:"bindings"`
	RecentLogs    []MessageLogEntry      `json:"recent_logs"`
}

// ShareTarget describes a compact IM channel entry surfaced in UI share/forward menus.
type ShareTarget struct {
	Channel       string `json:"channel"`
	Label         string `json:"label"`
	ShortLabel    string `json:"short_label"`
	Enabled       bool   `json:"enabled"`
	Configured    bool   `json:"configured"`
	Ready         bool   `json:"ready"`
	State         string `json:"state"`
	ContextPrimed bool   `json:"context_primed,omitempty"`
	DefaultTarget string `json:"default_target,omitempty"`
}

// SendRequest represents a unified outbound push request (from Agent capability or UI).
type SendRequest struct {
	Channel      string `json:"channel,omitempty"`       // wechat | dingtalk | telegram | all | "" (default)
	Target       string `json:"target,omitempty"`        // channel-specific user/chat ID (optional)
	Kind         string `json:"kind,omitempty"`          // auto | text | image | qr | file
	Text         string `json:"text,omitempty"`          // body text for kind=text
	Caption      string `json:"caption,omitempty"`       // optional caption for image/qr/file
	Content      string `json:"content,omitempty"`       // raw QR payload text/URL for kind=qr
	FilePath     string `json:"file_path,omitempty"`     // workspace-relative or absolute path
	AttachmentID string `json:"attachment_id,omitempty"` // Astrorder attachment ID
	SourceURL    string `json:"source_url,omitempty"`    // /api/v1/files/raw?..., /api/v1/attachments/..., data:..., or http(s)://...
	FileName     string `json:"file_name,omitempty"`     // optional override filename
	ImageURL     string `json:"image_url,omitempty"`     // optional http(s) URL to fetch image from
	DataBase64   string `json:"data_base64,omitempty"`   // optional raw base64 or data URL bytes
	Workspace    string `json:"workspace,omitempty"`     // caller workspace (for targetfs)
	ConnectionID string `json:"connection_id,omitempty"` // caller connection_id
	SessionID    string `json:"session_id,omitempty"`    // caller session_id
	AgentID      string `json:"agent_id,omitempty"`      // caller agent_id
	QRSize                int    `json:"qr_size,omitempty"`                // optional QR PNG pixel size (default 512)
	QueueOnMiss           bool   `json:"queue_on_miss,omitempty"`          // queue WeChat push if context_token missing
	ProactiveNotification bool   `json:"proactive_notification,omitempty"` // true for automated alerts (must honor global Notifications.Enabled and channel MuteNotifications)
}

// ChannelDeliveryResult captures one channel's delivery outcome.
type ChannelDeliveryResult struct {
	Channel          string `json:"channel"`
	Target           string `json:"target"`
	Kind             string `json:"kind"`
	OK               bool   `json:"ok"`
	Queued           bool   `json:"queued,omitempty"`
	NeedsWeChatPing  bool   `json:"needs_wechat_ping,omitempty"`
	Message          string `json:"message,omitempty"`
	Error            string `json:"error,omitempty"`
	GeneratedQRBytes int    `json:"generated_qr_bytes,omitempty"`
}

// SendResult aggregates delivery results across one or more channels.
type SendResult struct {
	OK          bool                    `json:"ok"`
	Queued      bool                    `json:"queued,omitempty"`
	Kind        string                  `json:"kind"`
	Deliveries  []ChannelDeliveryResult `json:"deliveries"`
	Hint        string                  `json:"hint,omitempty"`
}

// InboundAttachment carries a downloaded attachment received from an IM channel.
type InboundAttachment struct {
	FileName  string
	MediaType string
	Data      []byte
}

// InboundMessage normalizes an incoming message from WeChat, DingTalk, or Telegram.
type InboundMessage struct {
	Channel      string
	TargetID     string // canonical reply target ID (e.g. wx user_id, dingtalk user:<id>/group:<cid>, telegram chat_id)
	SenderID     string
	SenderName   string
	ChatType     string // direct | group
	MessageID    string
	ContextToken string // WeChat iLink context_token
	Text         string
	Attachments  []InboundAttachment
}

// PendingPush holds a deferred WeChat push waiting for the user to refresh context_token.
type PendingPush struct {
	ID        string
	UserID    string
	Kind      string
	Text      string
	Caption   string
	FileName  string
	Data      []byte
	CreatedAt int64
	ExpiresAt int64
}

// SessionOption is a lightweight session entry returned to the plugin UI for binding selection.
type SessionOption struct {
	Key         string `json:"key"`
	AgentID     string `json:"agent_id"`
	SessionID   string `json:"session_id"`
	Title       string `json:"title"`
	ProjectName string `json:"project_name,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	Status      string `json:"status,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// Ensure compile-time check helpers stay wired cleanly.
var (
	_ pluginhost.BuiltinPlugin        = (*Service)(nil)
	_ pluginhost.BuiltinSkillProvider = (*Service)(nil)
	_ pluginhost.BuiltinLifecycle     = (*Service)(nil)
)
