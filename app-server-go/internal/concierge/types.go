package concierge

import (
	"context"
	"net/http"
	"time"

	"astrorder.dev/app-server/internal/auth"
)

const (
	BasePath = "/api/v1/concierge"

	PrefSettings  = "concierge:settings"
	PrefJobs      = "concierge:jobs"
	PrefDecisions = "concierge:decisions"
	PrefBriefings = "concierge:briefings"

	SkinOrb = "orb"
	SkinBot = "bot"

	VoicePolicyRemoteOnly = "remote_voice_only"
	VoicePolicyAlways     = "always"
	VoicePolicyMuted      = "muted"

	AvatarStateIdle      = "idle"
	AvatarStateListening = "listening"
	AvatarStateWorking   = "working"
	AvatarStateApproval  = "approval"
	AvatarStateBriefing  = "briefing"

	AvatarDisplayFullscreen = "fullscreen" // 全屏沉浸态
	AvatarDisplayMini       = "mini"       // 角落迷你球态（无全屏暗底，不抢焦点）
	AvatarDisplayHidden     = "hidden"     // 完全隐藏态（画面不可见，语音收音与 TTS 播报保持待命）

	AvatarCornerBottomRight = "bottom_right"
	AvatarCornerBottomLeft  = "bottom_left"
	AvatarCornerTopRight    = "top_right"
	AvatarCornerTopLeft     = "top_left"

	AutonomyL1 = "L1"
	AutonomyL2 = "L2"
	AutonomyL3 = "L3"

	ParentKeyConcierge = "concierge"
	ParentKeySteward   = "concierge_steward"

	maxRetainedRecentJobs = 16
	maxRetainedBriefings  = 16
	maxRetainedDecisions  = 24
)

// Authorizer verifies browser/desktop API requests.
type Authorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// EventPublisher pushes live concierge state deltas over SSE.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// DelegateRequest requests an isolated background session execution through agentapi.
type DelegateRequest struct {
	OperationID  string
	AgentID      string
	Project      string
	Workspace    string
	Title        string
	Prompt       string
	RealmID      string
	ApprovalMode string
}

// DelegateResult describes the spawned background session and its completion watch.
type DelegateResult struct {
	AgentID         string
	SessionID       string
	SessionKey      string
	WatchID         string
	ProjectName     string
	Workspace       string
	AutoRoutedCodex bool
	SensitivityHit  bool
}

// SessionDelegator dispatches a background task via agentapi with governance & watch.
type SessionDelegator func(ctx context.Context, req DelegateRequest) (DelegateResult, error)

// BotSummary describes an available Astrorder Bot for dispatch matching.
type BotSummary struct {
	ID          string
	Name        string
	Description string
	Workspace   string
	Tags        []string
}

// BotInvokeRequest invokes a configured Bot asynchronously.
type BotInvokeRequest struct {
	Bot         string
	OperationID string
	Title       string
	Prompt      string
}

// BotInvokeResult returns the spawned Bot session metadata.
type BotInvokeResult struct {
	BotID      string
	BotName    string
	AgentID    string
	SessionID  string
	SessionKey string
	WatchID    string
}

// BotLister enumerates configured Bots.
type BotLister func(ctx context.Context) ([]BotSummary, error)

// BotInvoker dispatches work to a named Bot.
type BotInvoker func(ctx context.Context, req BotInvokeRequest) (BotInvokeResult, error)

// SessionSubmitter resolves pending Agent approvals via sessions.Handler.Submit.
type SessionSubmitter func(ctx context.Context, payload map[string]any) (map[string]any, error)

// StewardTurnRequest sends a turn to the persistent project/Agent-bound Steward session.
type StewardTurnRequest struct {
	OperationID        string
	ExistingSessionKey string
	ForceNewSession    bool
	ProjectKey         string
	ProjectName        string
	Workspace          string
	AgentID            string
	Model              string
	Provider           string
	Effort             string
	Prompt             string
	RealmID            string
	VoiceMode          bool
	ApprovalMode       string
}

// StewardTurnResult reports the persistent Steward session key and active reply watcher.
type StewardTurnResult struct {
	AgentID      string
	SessionID    string
	SessionKey   string
	SessionTitle string
	WatchID      string
	CreatedNew   bool
	Workspace    string
	ProjectName  string
}

// StewardSender dispatches a turn into the user's persistent bound project/Agent Steward session.
type StewardSender func(ctx context.Context, req StewardTurnRequest) (StewardTurnResult, error)

// WatchCompletion carries a finished child session summary back to Concierge.
type WatchCompletion struct {
	WatchID        string
	ParentKey      string
	State          string // completed | failed | deleted | timed_out | canceled
	ChildKey       string
	ChildAgentID   string
	ChildSessionID string
	ChildTitle     string
	FinalStatus    string
	ReplySummary   string
}

// WatchActivity mirrors agentapi.SessionWatchActivity for live voice-mode progress narration.
type WatchActivity struct {
	TurnID         string    `json:"turn_id,omitempty"`
	WatchID        string    `json:"watch_id"`
	ParentKey      string    `json:"parent_key"`
	ChildKey       string    `json:"child_key"`
	ChildAgentID   string    `json:"child_agent_id"`
	ChildSessionID string    `json:"child_session_id"`
	ActivityID     string    `json:"activity_id,omitempty"`
	Kind           string    `json:"kind"` // tool | command | subagent | thinking | approval
	ToolName       string    `json:"tool_name,omitempty"`
	Status         string    `json:"status,omitempty"`
	Title          string    `json:"title,omitempty"`
	Summary        string    `json:"summary,omitempty"`
	Command        string    `json:"command,omitempty"`
	Path           string    `json:"path,omitempty"`
	Query          string    `json:"query,omitempty"`
	URL            string    `json:"url,omitempty"`
	SubagentRole   string    `json:"subagent_role,omitempty"`
	Timestamp      time.Time `json:"timestamp"`
}

// Settings configures the Noosphere Avatar & Concierge behavior.
type Settings struct {
	Skin                   string  `json:"skin"`                      // orb | bot
	VoicePolicy            string  `json:"voice_policy"`              // remote_voice_only | always | muted
	TTSVoice               string  `json:"tts_voice"`                 // male | female
	TTSRate                float64 `json:"tts_rate"`                  // 0.6..1.8
	L1AutoExecute          bool    `json:"l1_auto_execute"`           // auto execute read-only/todo/memory
	L2AutoDraft            bool    `json:"l2_auto_draft"`             // auto dispatch draft/analysis tasks
	L3AlwaysConfirm        bool    `json:"l3_always_confirm"`         // always locked true for redline ops
	RouteRemoteToConcierge bool    `json:"route_remote_to_concierge"` // BLE remote talks to Concierge globally
	AvatarEnabled          bool    `json:"avatar_enabled"`                    // show desktop floating avatar
	VoiceprintGateEnabled  bool    `json:"voiceprint_gate_enabled"`           // gate open-mic voice to owner voiceprint only
	OwnerVoiceprintID      string  `json:"owner_voiceprint_id,omitempty"`     // enrolled speaker profile ID for owner
	OwnerVoiceprintName    string  `json:"owner_voiceprint_name,omitempty"`   // enrolled speaker profile display name
	BoundProjectKey        string  `json:"bound_project_key,omitempty"`
	BoundProjectName       string  `json:"bound_project_name,omitempty"`
	BoundWorkspace         string  `json:"bound_workspace,omitempty"`
	BoundConnectionID      string  `json:"bound_connection_id,omitempty"`
	BoundAgentID           string  `json:"bound_agent_id,omitempty"`
	BoundModel             string  `json:"bound_model,omitempty"`
	BoundProvider          string  `json:"bound_provider,omitempty"`
	BoundEffort            string  `json:"bound_effort,omitempty"`
	StewardSessionKey      string            `json:"steward_session_key,omitempty"`
	StewardSessionTitle    string            `json:"steward_session_title,omitempty"`
	ActiveRealmID          string            `json:"active_realm_id,omitempty"`
	RealmSessionKeys       map[string]string `json:"realm_session_keys,omitempty"`
	RealmSessionTitles     map[string]string `json:"realm_session_titles,omitempty"`

	// Gemini Live Duplex 1 (full-duplex audio-visual voice mode via Live Interactions API).
	LiveDuplexEnabled       bool   `json:"live_duplex_enabled"`
	LiveDuplexModel         string `json:"live_duplex_model,omitempty"`          // default: gemini-live-duplex-1
	LiveDuplexVoice         string `json:"live_duplex_voice,omitempty"`          // default: Fola
	LiveDuplexThinkingLevel string `json:"live_duplex_thinking_level,omitempty"` // low | medium | high (default: medium)
	LiveDuplexScreenVision  bool   `json:"live_duplex_screen_vision"`            // stream 1fps change-gated privacy-masked screen frames
	LiveDuplexGoogleSearch  bool   `json:"live_duplex_google_search"`            // enable built-in Google Search grounding
	LiveDuplexProviderID    string `json:"live_duplex_provider_id,omitempty"`    // optional aiprovider Gemini entry ID
	LiveDuplexBaseURL       string `json:"live_duplex_base_url,omitempty"`       // optional override (default https://generativelanguage.googleapis.com/v1beta)
	LiveDuplexAPIKey        string `json:"live_duplex_api_key,omitempty"`        // persisted secret (ALWAYS scrubbed from public responses)
	LiveDuplexAPIKeySet     bool   `json:"live_duplex_api_key_set,omitempty"`    // public indicator
	LiveDuplexMaskedKey     string `json:"live_duplex_masked_key,omitempty"`     // public masked display
}

// HasBoundSteward reports whether the Avatar is bound to a dedicated Project/Agent persistent session.
func (s Settings) HasBoundSteward() bool {
	return s.BoundAgentID != "" || s.BoundWorkspace != "" || s.BoundProjectKey != "" || s.BoundProjectName != ""
}

// DefaultSettings returns the user-approved Jarvis defaults.
func DefaultSettings() Settings {
	return Settings{
		Skin:                   SkinOrb,
		VoicePolicy:            VoicePolicyRemoteOnly,
		TTSVoice:               "male",
		TTSRate:                1.08,
		L1AutoExecute:          true,
		L2AutoDraft:            true,
		L3AlwaysConfirm:        true,
		RouteRemoteToConcierge:  true,
		AvatarEnabled:           true,
		VoiceprintGateEnabled:   true,
		LiveDuplexEnabled:       false,
		LiveDuplexModel:         "gemini-live-duplex-1",
		LiveDuplexVoice:         "Fola",
		LiveDuplexThinkingLevel: "medium",
		LiveDuplexScreenVision:  false,
		LiveDuplexGoogleSearch:  true,
	}
}

// PlannedAction represents one executable or confirm-gated step parsed from a user's command.
type PlannedAction struct {
	Kind        string `json:"kind"` // reply_only | create_todo | capture_memory | propose_principle | delegate_session | invoke_bot | request_l3_decision | control_ui
	Level       string `json:"level"`
	Title       string `json:"title"`
	Summary     string `json:"summary,omitempty"`
	Prompt      string `json:"prompt,omitempty"`
	RealmID     string `json:"realm_id,omitempty"`
	RealmName   string `json:"realm_name,omitempty"`
	RealmAccent string `json:"realm_accent,omitempty"`
	Project     string `json:"project,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	BotID       string `json:"bot_id,omitempty"`
	BotName     string `json:"bot_name,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// DispatchedJob tracks a background job delegated by Concierge.
type DispatchedJob struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Prompt        string `json:"prompt,omitempty"`
	RealmID       string `json:"realm_id,omitempty"`
	RealmName     string `json:"realm_name,omitempty"`
	RealmAccent   string `json:"realm_accent,omitempty"`
	TargetKind    string `json:"target_kind"` // session | bot | todo | memory
	TargetName    string `json:"target_name,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	SessionKey    string `json:"session_key,omitempty"`
	WatchID       string `json:"watch_id,omitempty"`
	BotID         string `json:"bot_id,omitempty"`
	AutonomyLevel string `json:"autonomy_level"`
	ChannelTag    string `json:"channel_tag,omitempty"` // 脱敏通道 | 本地识海 | 标准通道
	Status        string `json:"status"`                // running | completed | failed | waiting_approval | canceled
	BriefSummary  string `json:"brief_summary,omitempty"`
	Error         string `json:"error,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	CompletedAt   string `json:"completed_at,omitempty"`
}

// PendingDecision represents an approval or L3 confirmation waiting on the user.
type PendingDecision struct {
	ID             string         `json:"id"`
	Source         string         `json:"source"` // agent_approval | concierge_l3
	Level          string         `json:"level"`  // L3 | L2
	Title          string         `json:"title"`
	Summary        string         `json:"summary"`
	Detail         string         `json:"detail,omitempty"`
	RealmID        string         `json:"realm_id,omitempty"`
	RealmName      string         `json:"realm_name,omitempty"`
	AgentID        string         `json:"agent_id,omitempty"`
	SessionID      string         `json:"session_id,omitempty"`
	SessionKey     string         `json:"session_key,omitempty"`
	ApprovalID     string         `json:"approval_id,omitempty"`
	ProposedAction *PlannedAction `json:"proposed_action,omitempty"`
	CreatedAt      string         `json:"created_at"`
}

// BriefingNotice is a crisp 1-2 sentence completion/reply notification shown by the Avatar.
type BriefingNotice struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"` // reply | completion | decision | info
	JobID       string `json:"job_id,omitempty"`
	RealmID     string `json:"realm_id,omitempty"`
	RealmName   string `json:"realm_name,omitempty"`
	RealmAccent string `json:"realm_accent,omitempty"`
	SessionKey  string `json:"session_key,omitempty"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	SpokenText  string `json:"spoken_text,omitempty"`
	ShouldSpeak bool   `json:"should_speak"`
	Dismissed   bool   `json:"dismissed,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// ReplySnapshot records the most recent direct response from the Steward.
type ReplySnapshot struct {
	ID                string `json:"id"`
	Text              string `json:"text"`
	ShouldSpeak       bool   `json:"should_speak"`
	MobileShouldSpeak bool   `json:"mobile_should_speak,omitempty"`
	Source            string `json:"source"` // ble_remote | text | voice_web | holo_voice | mobile_pwa | system
	ActionsCount      int    `json:"actions_count"`
	CreatedAt         string `json:"created_at"`
}

// ProgressCueSnapshot carries a transient voice-mode progress cue emitted during a long Steward turn.
type ProgressCueSnapshot struct {
	ID                string `json:"id"`
	TurnID            string `json:"turn_id,omitempty"`
	WatchID           string `json:"watch_id,omitempty"`
	Seq               int    `json:"seq"`
	Stage             string `json:"stage"`
	Text              string `json:"text"`
	ShouldSpeak       bool   `json:"should_speak"`
	MobileShouldSpeak bool   `json:"mobile_should_speak,omitempty"`
	Source            string `json:"source"`
	CreatedAt         string `json:"created_at"`
}

// LiveCounts summarizes badge counts for the Avatar & main UI.
type LiveCounts struct {
	ActiveJobs       int `json:"active_jobs"`
	PendingDecisions int `json:"pending_decisions"`
	UnreadBriefings  int `json:"unread_briefings"`
}

// AvatarDisplayRequest switches the desktop holographic avatar among its three display modes:
// "fullscreen" (full-screen stage), "mini" (compact corner floating orb), or "hidden" (invisible with voice standby).
type AvatarDisplayRequest struct {
	Mode      string `json:"mode"`                 // fullscreen | mini | hidden | status
	Corner    string `json:"corner,omitempty"`     // bottom_right | bottom_left | top_right | top_left
	KeepVoice *bool  `json:"keep_voice,omitempty"` // default true so voice mic & TTS stay live even while hidden
	Reason    string `json:"reason,omitempty"`
	Source    string `json:"source,omitempty"` // agent | user | voice_shortcut
}

// AvatarDisplayState describes the current desktop holographic avatar display mode.
type AvatarDisplayState struct {
	Mode      string `json:"mode"`
	Corner    string `json:"corner"`
	KeepVoice bool   `json:"keep_voice"`
	Reason    string `json:"reason,omitempty"`
	Source    string `json:"source,omitempty"`
	Seq       uint64 `json:"seq"`
	UpdatedAt string `json:"updated_at"`
}

// LiveState is the full snapshot pushed over SSE (`concierge.state`) and returned by GET /api/v1/concierge/state.
type LiveState struct {
	AvatarState       string            `json:"avatar_state"`                  // idle | listening | working | approval | briefing
	AvatarDisplayMode string            `json:"avatar_display_mode,omitempty"` // fullscreen | mini | hidden
	AvatarMiniCorner  string            `json:"avatar_mini_corner,omitempty"`  // bottom_right | bottom_left | top_right | top_left
	ListeningText    string            `json:"listening_text,omitempty"`
	ListeningPhase   string            `json:"listening_phase,omitempty"` // recording | transcribing | processing
	LastUserText     string               `json:"last_user_text,omitempty"`
	LastReply        *ReplySnapshot       `json:"last_reply,omitempty"`
	ProgressCue      *ProgressCueSnapshot `json:"progress_cue,omitempty"`
	Settings         Settings             `json:"settings"`
	ActiveJobs       []DispatchedJob   `json:"active_jobs"`
	RecentJobs       []DispatchedJob   `json:"recent_jobs"`
	PendingDecisions []PendingDecision `json:"pending_decisions"`
	Briefings        []BriefingNotice  `json:"briefings"`
	Counts              LiveCounts        `json:"counts"`
	MeetingSilent       bool              `json:"meeting_silent"`
	BoundMode           bool              `json:"bound_mode"`
	StewardBusy         bool              `json:"steward_busy"`
	StewardSessionKey   string            `json:"steward_session_key,omitempty"`
	StewardSessionTitle string            `json:"steward_session_title,omitempty"`
	ActiveRealmID       string            `json:"active_realm_id,omitempty"`
	RealmSessionKeys    map[string]string `json:"realm_session_keys,omitempty"`
	RealmSessionTitles  map[string]string `json:"realm_session_titles,omitempty"`
	LastRoutedRealmID   string            `json:"last_routed_realm_id,omitempty"`
	LastRoutedRealmName string            `json:"last_routed_realm_name,omitempty"`
	LastRoutingSource   string            `json:"last_routing_source,omitempty"`
	UpdatedAt           string            `json:"updated_at"`
}

// UtteranceRequest is sent to POST /api/v1/concierge/utterance.
type UtteranceRequest struct {
	Text           string `json:"text"`
	Source         string `json:"source,omitempty"` // ble_remote | text | voice_web | holo_voice | mobile_pwa
	RealmID        string `json:"realm_id,omitempty"`
	AutoRouteRealm bool   `json:"auto_route_realm,omitempty"`
	VoiceMode      bool   `json:"voice_mode,omitempty"`
}

// UtteranceResponse is returned by POST /api/v1/concierge/utterance.
type UtteranceResponse struct {
	OK                bool              `json:"ok"`
	SpokenReply       string            `json:"spoken_reply"`
	ShouldSpeak       bool              `json:"should_speak"`
	RoutedRealmID     string            `json:"routed_realm_id,omitempty"`
	RoutedRealmName   string            `json:"routed_realm_name,omitempty"`
	RoutingSource     string            `json:"routing_source,omitempty"` // decision_model | explicit | heuristic | default
	RoutingConfidence float64           `json:"routing_confidence,omitempty"`
	Actions           []PlannedAction   `json:"actions"`
	DispatchedJobs    []DispatchedJob   `json:"dispatched_jobs,omitempty"`
	PendingDecisions  []PendingDecision `json:"pending_decisions,omitempty"`
	State             LiveState         `json:"state"`
}

// SettingsPatch updates subset fields on Settings.
type SettingsPatch struct {
	Skin                   *string  `json:"skin,omitempty"`
	VoicePolicy            *string  `json:"voice_policy,omitempty"`
	TTSVoice               *string  `json:"tts_voice,omitempty"`
	TTSRate                *float64 `json:"tts_rate,omitempty"`
	L1AutoExecute          *bool    `json:"l1_auto_execute,omitempty"`
	L2AutoDraft            *bool    `json:"l2_auto_draft,omitempty"`
	RouteRemoteToConcierge *bool    `json:"route_remote_to_concierge,omitempty"`
	AvatarEnabled          *bool    `json:"avatar_enabled,omitempty"`
	VoiceprintGateEnabled  *bool    `json:"voiceprint_gate_enabled,omitempty"`
	OwnerVoiceprintID      *string  `json:"owner_voiceprint_id,omitempty"`
	OwnerVoiceprintName    *string  `json:"owner_voiceprint_name,omitempty"`
	BoundProjectKey        *string  `json:"bound_project_key,omitempty"`
	BoundProjectName       *string  `json:"bound_project_name,omitempty"`
	BoundWorkspace         *string  `json:"bound_workspace,omitempty"`
	BoundConnectionID      *string  `json:"bound_connection_id,omitempty"`
	BoundAgentID           *string  `json:"bound_agent_id,omitempty"`
	BoundModel             *string  `json:"bound_model,omitempty"`
	BoundProvider          *string  `json:"bound_provider,omitempty"`
	BoundEffort            *string  `json:"bound_effort,omitempty"`
	StewardSessionKey      *string           `json:"steward_session_key,omitempty"`
	StewardSessionTitle    *string           `json:"steward_session_title,omitempty"`
	ActiveRealmID          *string           `json:"active_realm_id,omitempty"`
	RealmSessionRealmID    *string           `json:"realm_session_realm_id,omitempty"`
	RealmSessionKeys       map[string]string `json:"realm_session_keys,omitempty"`
	RealmSessionTitles     map[string]string `json:"realm_session_titles,omitempty"`

	LiveDuplexEnabled       *bool   `json:"live_duplex_enabled,omitempty"`
	LiveDuplexModel         *string `json:"live_duplex_model,omitempty"`
	LiveDuplexVoice         *string `json:"live_duplex_voice,omitempty"`
	LiveDuplexThinkingLevel *string `json:"live_duplex_thinking_level,omitempty"`
	LiveDuplexScreenVision  *bool   `json:"live_duplex_screen_vision,omitempty"`
	LiveDuplexGoogleSearch  *bool   `json:"live_duplex_google_search,omitempty"`
	LiveDuplexProviderID    *string `json:"live_duplex_provider_id,omitempty"`
	LiveDuplexBaseURL       *string `json:"live_duplex_base_url,omitempty"`
	LiveDuplexAPIKey        *string `json:"live_duplex_api_key,omitempty"`
	ClearLiveDuplexAPIKey   bool    `json:"clear_live_duplex_api_key,omitempty"`
}

// TargetProjectOption describes a bindable Astrorder project for the persistent Steward Avatar.
type TargetProjectOption struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Workspace    string   `json:"workspace,omitempty"`
	ConnectionID string   `json:"connection_id,omitempty"`
	Tags         []string `json:"tags,omitempty"`
}

// TargetAgentOption describes a bindable Astrorder Agent for the persistent Steward Avatar.
type TargetAgentOption struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	ConnectionID string `json:"connection_id,omitempty"`
	Status       string `json:"status,omitempty"`
}

// TargetsResponse lists projects and agents available to bind to the Noosphere Avatar.
type TargetsResponse struct {
	OK       bool                  `json:"ok"`
	Projects []TargetProjectOption `json:"projects"`
	Agents   []TargetAgentOption   `json:"agents"`
}

// NewSessionRequest rotates the persistent Steward session (and optionally sends an opening prompt).
type NewSessionRequest struct {
	Prompt    string `json:"prompt,omitempty"`
	Source    string `json:"source,omitempty"`
	RealmID   string `json:"realm_id,omitempty"`
	ResetAll  bool   `json:"reset_all,omitempty"`
	VoiceMode bool   `json:"voice_mode,omitempty"`
}

// DecisionResolveRequest approves, rejects, or defers-to-todo a pending decision.
type DecisionResolveRequest struct {
	DecisionID string `json:"decision_id"`
	Action     string `json:"action"` // approve | reject | todo
	Note       string `json:"note,omitempty"`
}

// DecisionResolveResponse reports the outcome of resolving a decision.
type DecisionResolveResponse struct {
	OK          bool           `json:"ok"`
	SpokenReply string         `json:"spoken_reply"`
	ShouldSpeak bool           `json:"should_speak"`
	Dispatched  *DispatchedJob `json:"dispatched,omitempty"`
	State       LiveState      `json:"state"`
}
