// Package api provides the cross-platform HTTP & WebSocket/SSE client
// for Astrorder's live app-server-go backend across desktop (!js) and browser (js/wasm).
package api

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

// Config holds backend endpoint and auth configuration.
type Config struct {
	BaseURL  string
	Token    string
	StateDir string
}

// HealthInfo represents GET /api/v1/health.
type HealthInfo struct {
	Status          string `json:"status"`
	Service         string `json:"service"`
	ProtocolVersion int    `json:"protocol_version"`
	Version         string `json:"version"`
	Platform        string `json:"platform"`
	Arch            string `json:"arch"`
}

// Agent represents a connected agent backend (Antigravity, Codex, Hermes, Grok, Claude, etc.).
type Agent struct {
	ID           string   `json:"id"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Status       string   `json:"status,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	Limitation   string   `json:"limitation,omitempty"`
	SourceID     string   `json:"source_id,omitempty"`
	ConnectionID string   `json:"connection_id,omitempty"`
	ProfileName  string   `json:"profile_name,omitempty"`
	RuntimeID    string   `json:"runtime_id,omitempty"`
}

// Project represents a workspace project grouping in Astrorder.
type Project struct {
	ID           string `json:"id"`
	SourceID     string `json:"source_id,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	ProfileName  string `json:"profile_name,omitempty"`
	ProjectID    string `json:"project_id"`
	ProjectName  string `json:"project_name,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	SessionCount int    `json:"session_count,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// ProjectAppearance stores custom folder icon/color for a project.
type ProjectAppearance struct {
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
}

// WorkspacePreferences matches GET/PATCH /api/v1/preferences.
type WorkspacePreferences struct {
	Appearance     map[string]ProjectAppearance `json:"appearance"`
	SessionPins    map[string]bool              `json:"session_pins"`
	PinnedProjects []string                     `json:"pinned_projects"`
	ProjectOrder   []string                     `json:"project_order"`
}

// PreferencePatch is sent to PATCH /api/v1/preferences.
type PreferencePatch struct {
	Appearance     map[string]*ProjectAppearance `json:"appearance,omitempty"`
	SessionPins    map[string]bool               `json:"session_pins,omitempty"`
	PinnedProjects []string                      `json:"pinned_projects,omitempty"`
	ProjectOrder   []string                      `json:"project_order,omitempty"`
}

// Session matches Astrorder's live Session wire object.
type Session struct {
	ID                      string   `json:"id"`
	AgentID                 string   `json:"agent_id"`
	Title                   string   `json:"title"`
	Workspace               string   `json:"workspace,omitempty"`
	Status                  string   `json:"status"` // idle | running | waiting_approval | error
	UpdatedAt               string   `json:"updated_at,omitempty"`
	CreatedAt               string   `json:"created_at,omitempty"`
	LastUserAt              string   `json:"last_user_at,omitempty"`
	Live                    bool     `json:"live,omitempty"`
	IsOpen                  bool     `json:"is_open,omitempty"`
	Ephemeral               bool     `json:"ephemeral,omitempty"`
	NativeKind              string   `json:"native_kind,omitempty"`
	SourceID                string   `json:"source_id,omitempty"`
	ConnectionID            string   `json:"connection_id,omitempty"`
	ProfileName             string   `json:"profile_name,omitempty"`
	SourceSessionID         string   `json:"source_session_id,omitempty"`
	ProjectID               string   `json:"project_id,omitempty"`
	ProjectName             string   `json:"project_name,omitempty"`
	HistoryState            string   `json:"history_state,omitempty"`
	ControlState            string   `json:"control_state,omitempty"`
	SelectedApprovalMode    string   `json:"selected_approval_mode,omitempty"`
	SelectedModel           string   `json:"selected_model,omitempty"`
	SelectedModelProvider   string   `json:"selected_model_provider,omitempty"`
	SelectedReasoningEffort string   `json:"selected_reasoning_effort,omitempty"`
	ParentSessionID         string   `json:"parent_session_id,omitempty"`
	ParentAgentID           string   `json:"parent_agent_id,omitempty"`
	HandoffFromAgentID      string   `json:"handoff_from_agent_id,omitempty"`
	HandoffFromSessionID    string   `json:"handoff_from_session_id,omitempty"`
	HandoffContext          string   `json:"handoff_context,omitempty"`
	HasHandoffContext       bool     `json:"has_handoff_context,omitempty"`
	HandoffContextConsumed  bool     `json:"handoff_context_consumed,omitempty"`
	WorktreeRootWorkspace   string   `json:"worktree_root_workspace,omitempty"`
	WorktreeBranch          string   `json:"worktree_branch,omitempty"`
	WorktreeManaged         bool     `json:"worktree_managed,omitempty"`
	Archived                bool     `json:"archived,omitempty"`
	ArchivedAt              string   `json:"archived_at,omitempty"`
	Tags                    []string `json:"tags,omitempty"`
}

// flexBool decodes JSON booleans (true/false), SQLite integers (0/1),
// numeric/boolean strings ("0"/"1"/"true"/"false"), or null.
type flexBool bool

func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(string(data))
	switch strings.ToLower(s) {
	case "", "null", "false", "0", `"false"`, `"0"`, `""`:
		*b = false
		return nil
	case "true", "1", `"true"`, `"1"`:
		*b = true
		return nil
	}
	var n float64
	if err := json.Unmarshal(data, &n); err == nil {
		*b = n != 0
		return nil
	}
	var raw bool
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*b = flexBool(raw)
	return nil
}

// UnmarshalJSON tolerates raw SQLite integer boolean columns (0/1) in
// real-time session.upsert events alongside standard JSON booleans.
func (s *Session) UnmarshalJSON(data []byte) error {
	type sessionAlias Session
	aux := struct {
		*sessionAlias
		Live                   flexBool `json:"live,omitempty"`
		IsOpen                 flexBool `json:"is_open,omitempty"`
		Ephemeral              flexBool `json:"ephemeral,omitempty"`
		HasHandoffContext      flexBool `json:"has_handoff_context,omitempty"`
		HandoffContextConsumed flexBool `json:"handoff_context_consumed,omitempty"`
		WorktreeManaged        flexBool `json:"worktree_managed,omitempty"`
		Archived               flexBool `json:"archived,omitempty"`
	}{
		sessionAlias:           (*sessionAlias)(s),
		Live:                   flexBool(s.Live),
		IsOpen:                 flexBool(s.IsOpen),
		Ephemeral:              flexBool(s.Ephemeral),
		HasHandoffContext:      flexBool(s.HasHandoffContext),
		HandoffContextConsumed: flexBool(s.HandoffContextConsumed),
		WorktreeManaged:        flexBool(s.WorktreeManaged),
		Archived:               flexBool(s.Archived),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	s.Live = bool(aux.Live)
	s.IsOpen = bool(aux.IsOpen)
	s.Ephemeral = bool(aux.Ephemeral)
	s.HasHandoffContext = bool(aux.HasHandoffContext)
	s.HandoffContextConsumed = bool(aux.HandoffContextConsumed)
	s.WorktreeManaged = bool(aux.WorktreeManaged)
	s.Archived = bool(aux.Archived)
	return nil
}

// ScopeKey returns the canonical "<agent_id>::<session_id>" composite key.
func ScopeKey(agentID, sessionID string) string {
	return agentID + "::" + sessionID
}

// Key returns the session's canonical composite key.
func (s Session) Key() string {
	return ScopeKey(s.AgentID, s.ID)
}

// SessionReadMarker tracks the last read notice/cursor for a session.
type SessionReadMarker struct {
	NoticeKey string `json:"notice_key"`
	Cursor    int64  `json:"cursor,omitempty"`
}

// Attachment represents an uploaded file or image attachment.
type Attachment struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	MediaType  string `json:"media_type"`
	Size       int64  `json:"size,omitempty"`
	URL        string `json:"url"`
	SourcePath string `json:"source_path,omitempty"`
}

// IsImage reports whether the attachment has an image MIME type or extension.
func (a Attachment) IsImage() bool {
	mt := strings.ToLower(strings.TrimSpace(a.MediaType))
	if strings.HasPrefix(mt, "image/") {
		return true
	}
	lower := strings.ToLower(a.Name)
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// MessageQuestion represents an interactive user-input question prompt.
type MessageQuestion struct {
	Title       string   `json:"title"`
	Options     []string `json:"options,omitempty"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

// Message represents a single transcript entry (message, thinking, or tool).
type Message struct {
	ID              string            `json:"id"`
	SessionID       string            `json:"session_id"`
	AgentID         string            `json:"agent_id"`
	Role            string            `json:"role"` // user | assistant | system | tool
	Kind            string            `json:"kind"` // message | thinking | tool
	Text            string            `json:"text,omitempty"`
	Content         string            `json:"content,omitempty"`
	Thinking        string            `json:"thinking,omitempty"`
	Reasoning       string            `json:"reasoning,omitempty"`
	Error           string            `json:"error,omitempty"`
	Model           string            `json:"model,omitempty"`
	Attachments     []Attachment      `json:"attachments,omitempty"`
	CreatedAt       string            `json:"created_at,omitempty"`
	CompletedAt     string            `json:"completed_at,omitempty"`
	TimestampSource string            `json:"timestamp_source,omitempty"`
	CommandID       string            `json:"command_id,omitempty"`
	TurnID          string            `json:"turn_id,omitempty"`
	Tool            map[string]any    `json:"tool,omitempty"`
	Delivery        string            `json:"delivery,omitempty"`
	Answered        bool              `json:"answered,omitempty"`
	Questions       []MessageQuestion `json:"questions,omitempty"`
}

// EffectiveText returns Text if non-empty, otherwise Content.
func (m Message) EffectiveText() string {
	if m.Text != "" {
		return m.Text
	}
	return m.Content
}

// Command represents a submitted chat/control command tracked by the server.
type Command struct {
	ID          string       `json:"id"`
	SessionID   string       `json:"session_id"`
	AgentID     string       `json:"agent_id"`
	Action      string       `json:"action"` // send | enqueue | stop | approve | cancel
	State       string       `json:"state"`  // received | queued | accepted | running | completed | failed | unknown | cancelled
	Text        string       `json:"text,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	CreatedAt   string       `json:"created_at,omitempty"`
	Error       string       `json:"error,omitempty"`
	TargetID    string       `json:"target_id,omitempty"`
}

// CommandPayload matches POST /api/v1/commands (CommandSubmission with additionalProperties: false).
type CommandPayload struct {
	ID            string   `json:"id"`
	AgentID       string   `json:"agent_id"`
	SessionID     string   `json:"session_id"`
	Action        string   `json:"action"`
	Text          string   `json:"text"`
	AttachmentIDs []string `json:"attachment_ids"`
	TargetID      *string  `json:"target_id"`
}

// SendMessageRequest is a high-level request for sending or enqueuing a chat message.
type SendMessageRequest struct {
	CommandID     string
	SessionID     string
	AgentID       string
	Text          string
	AttachmentIDs []string
	Provider      string   // optional: switches session model before sending
	Model         string   // optional: switches session model before sending
	Effort        string   // optional: updates reasoning effort before sending
	WorktreePath  string   // optional: switches session workspace/worktree before sending
	Skills        []string // optional: prepends skill directives when not already present
	Enqueue       bool     // true -> action:"enqueue", false -> action:"send"
}

// TaskLog is a log line inside a background/subagent task.
type TaskLog struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Level     string `json:"level"`
	CreatedAt string `json:"created_at"`
}

// Task represents an execution step / background task / subagent item.
type Task struct {
	ID        string         `json:"id"`
	SessionID string         `json:"session_id"`
	AgentID   string         `json:"agent_id"`
	Kind      string         `json:"kind"` // background | todo | subagent | tool
	Title     string         `json:"title"`
	Status    string         `json:"status"` // pending | running | waiting_approval | completed | failed | cancelled | unknown
	Progress  map[string]any `json:"progress,omitempty"`
	Command   string         `json:"command,omitempty"`
	Logs      []TaskLog      `json:"logs,omitempty"`
	TargetID  string         `json:"target_id,omitempty"`
	CreatedAt string         `json:"created_at,omitempty"`
	UpdatedAt string         `json:"updated_at,omitempty"`
}

// Approval represents a pending permission approval request from an agent.
type Approval struct {
	ID        string         `json:"id"`
	AgentID   string         `json:"agent_id,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Title     string         `json:"title"`
	Detail    string         `json:"detail"`
	State     string         `json:"state"` // pending | approved | rejected | cancelled | expired
	TargetID  string         `json:"target_id,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// EventNotification represents a backend notification entry from bootstrap or notification.created SSE.
type EventNotification struct {
	Cursor      int64  `json:"cursor,omitempty"`
	Key         string `json:"key"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Message     string `json:"message"`
	AgentID     string `json:"agent_id"`
	SessionID   string `json:"session_id"`
	GroupID     string `json:"group_id,omitempty"`
	SilentInApp bool   `json:"silent_in_app,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// BootstrapPayload matches GET /api/v1/bootstrap.
type BootstrapPayload struct {
	ProtocolVersion          int                        `json:"protocol_version"`
	Cursor                   int64                      `json:"cursor"`
	Agents                   []Agent                    `json:"agents"`
	DisabledAgentConnections []string                   `json:"disabled_agent_connections,omitempty"`
	Projects                 []Project                  `json:"projects,omitempty"`
	Sessions                 []Session                  `json:"sessions"`
	Tasks                    []Task                     `json:"tasks,omitempty"`
	Commands                 []Command                  `json:"commands,omitempty"`
	Approvals                []Approval                 `json:"approvals,omitempty"`
	Notifications            []EventNotification        `json:"notifications,omitempty"`
	RawSessionReadMarkers    map[string]json.RawMessage `json:"session_read_markers,omitempty"`
}

// SessionReadMarkers decodes RawSessionReadMarkers (handling both string notice_key and object forms).
func (b BootstrapPayload) SessionReadMarkers() map[string]SessionReadMarker {
	out := make(map[string]SessionReadMarker, len(b.RawSessionReadMarkers))
	for k, raw := range b.RawSessionReadMarkers {
		if m, ok := DecodeReadMarker(raw); ok {
			out[k] = m
		}
	}
	return out
}

// DecodeReadMarker decodes either a JSON string notice key or a SessionReadMarker object.
func DecodeReadMarker(raw json.RawMessage) (SessionReadMarker, bool) {
	if len(raw) == 0 {
		return SessionReadMarker{}, false
	}
	var obj SessionReadMarker
	if err := json.Unmarshal(raw, &obj); err == nil && (obj.NoticeKey != "" || obj.Cursor > 0) {
		return obj, true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil && s != "" {
		return SessionReadMarker{NoticeKey: s}, true
	}
	return SessionReadMarker{}, false
}

// EventEnvelope matches real-time events streamed from /ws/v1/events (or SSE).
type EventEnvelope struct {
	ID        string          `json:"id"`
	Cursor    int64           `json:"cursor"`
	Type      string          `json:"type"`
	AgentID   string          `json:"agent_id,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	Data      json.RawMessage `json:"data"`
}

// --- Models & Quota ---

// ModelChoice matches one item returned by GET /api/v1/sessions/{id}/models.
type ModelChoice struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Label    string `json:"label"`
}

// SessionModelBinding matches GET/POST /api/v1/sessions/{id}/model.
type SessionModelBinding struct {
	Provider          string   `json:"provider,omitempty"`
	Model             string   `json:"model,omitempty"`
	Effort            string   `json:"effort,omitempty"`
	ReasoningEffort   string   `json:"reasoning_effort,omitempty"`
	Deferred          bool     `json:"deferred,omitempty"`
	Branch            string   `json:"branch,omitempty"`
	SupportedEfforts  []string `json:"supported_efforts,omitempty"`
	ReadOnly          bool     `json:"read_only,omitempty"`
	ModelReadOnly     bool     `json:"model_read_only,omitempty"`
	ReasoningReadOnly bool     `json:"reasoning_read_only,omitempty"`
	Detail            string   `json:"detail,omitempty"`
}

// EffectiveEffort returns Effort if set, otherwise ReasoningEffort.
func (b SessionModelBinding) EffectiveEffort() string {
	if b.Effort != "" {
		return b.Effort
	}
	return b.ReasoningEffort
}

// SessionUsage matches GET /api/v1/sessions/{id}/usage.
type SessionUsage struct {
	OK               bool     `json:"ok,omitempty"`
	SessionID        string   `json:"session_id,omitempty"`
	Model            string   `json:"model,omitempty"`
	ContextWindow    int64    `json:"context_window,omitempty"`
	LastInputTokens  int64    `json:"last_input_tokens,omitempty"`
	ContextAvailable bool     `json:"context_available,omitempty"`
	Source           string   `json:"source,omitempty"`
	UsedPercentage   float64  `json:"used_percentage,omitempty"`
	TotalTokens      int64    `json:"total_tokens,omitempty"`
	InputTokens      int64    `json:"input_tokens,omitempty"`
	OutputTokens     int64    `json:"output_tokens,omitempty"`
	CachedTokens     int64    `json:"cached_tokens,omitempty"`
	ReasoningTokens  int64    `json:"reasoning_tokens,omitempty"`
	CacheHitRate     float64  `json:"cache_hit_rate,omitempty"`
	Speed            *float64 `json:"speed,omitempty"`
}

// AgyAccount matches GET /api/v1/agy-accounts items.
type AgyAccount struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Email    string `json:"email,omitempty"`
	AuthMode string `json:"auth_mode,omitempty"`
	Current  bool   `json:"current,omitempty"`
}

// AgyQuotaBucket represents one Antigravity quota window bucket.
type AgyQuotaBucket struct {
	ID                string  `json:"id"`
	Name              string  `json:"name"`
	Window            string  `json:"window"`
	RemainingFraction float64 `json:"remaining_fraction"`
	ResetAt           int64   `json:"reset_at,omitempty"`
}

// AgyQuotaGroup groups quota buckets by model family.
type AgyQuotaGroup struct {
	Name    string           `json:"name"`
	Buckets []AgyQuotaBucket `json:"buckets"`
}

// AgyQuota matches GET /api/v1/agy-accounts?environment_id=...&account_id=...
type AgyQuota struct {
	Plan         string          `json:"plan,omitempty"`
	TierID       string          `json:"tier_id,omitempty"`
	AccountLabel string          `json:"account_label,omitempty"`
	Detail       string          `json:"detail,omitempty"`
	Groups       []AgyQuotaGroup `json:"groups,omitempty"`
	AsOf         string          `json:"as_of,omitempty"`
}

// QuotaCustomWindow is an arbitrary percentage usage window inside ModelQuotaResponse.
type QuotaCustomWindow struct {
	Label   string   `json:"label,omitempty"`
	Percent *float64 `json:"percent,omitempty"`
}

// ModelQuotaAccount represents a gateway account entry in GET /api/v1/analytics/model-quota.
type ModelQuotaAccount struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Paused bool   `json:"paused,omitempty"`
	Error  string `json:"error,omitempty"`
	Quota  *struct {
		WeeklyPercent *float64            `json:"weeklyPercent,omitempty"`
		ShortPercent  *float64            `json:"shortPercent,omitempty"`
		CustomWindows []QuotaCustomWindow `json:"customWindows,omitempty"`
	} `json:"quota,omitempty"`
}

// ModelQuotaReport represents a provider report entry in GET /api/v1/analytics/model-quota.
type ModelQuotaReport struct {
	Provider string `json:"provider,omitempty"`
	Label    string `json:"label,omitempty"`
	Quota    *struct {
		WeeklyPercent   *float64            `json:"weeklyPercent,omitempty"`
		FiveHourPercent *float64            `json:"fiveHourPercent,omitempty"`
		MonthlyPercent  *float64            `json:"monthlyPercent,omitempty"`
		CustomWindows   []QuotaCustomWindow `json:"customWindows,omitempty"`
	} `json:"quota,omitempty"`
}

// ModelQuotaResponse matches GET /api/v1/analytics/model-quota.
type ModelQuotaResponse struct {
	Model    string              `json:"model,omitempty"`
	Paused   bool                `json:"paused,omitempty"`
	Accounts []ModelQuotaAccount `json:"accounts,omitempty"`
	Reports  []ModelQuotaReport  `json:"reports,omitempty"`
}

// QuotaSummary is the normalized UI summary matching SessionModelControl.tsx summarizeQuota.
type QuotaSummary struct {
	Status       string  // healthy | tight | exhausted
	RemainingPct float64 // 0..100
	Label        string  // e.g. "余82%" / "已耗尽" / "不可用"
	Detail       string
}

// SummarizeQuota computes the exact same healthy/tight/exhausted summary as SessionModelControl.tsx.
func SummarizeQuota(q *ModelQuotaResponse) *QuotaSummary {
	if q == nil || q.Paused {
		return nil
	}
	if len(q.Accounts) > 0 {
		var active []ModelQuotaAccount
		for _, a := range q.Accounts {
			if !a.Paused {
				active = append(active, a)
			}
		}
		if len(active) == 0 {
			return &QuotaSummary{Status: "exhausted", RemainingPct: 0, Label: "不可用", Detail: "所有账号已暂停或暂无额度"}
		}
		minUsed := math.Inf(1)
		found := false
		for _, a := range active {
			if a.Quota == nil || a.Error != "" {
				continue
			}
			used, ok := maxQuotaPct(a.Quota.WeeklyPercent, a.Quota.ShortPercent, nil, nil, a.Quota.CustomWindows)
			if ok && used < minUsed {
				minUsed = used
				found = true
			}
		}
		if !found {
			return nil
		}
		rem := math.Max(0, 100-minUsed)
		return buildQuotaSummary(rem, minUsed, "账号")
	}
	if len(q.Reports) > 0 && q.Reports[0].Quota != nil {
		rep := q.Reports[0]
		used, ok := maxQuotaPct(rep.Quota.WeeklyPercent, rep.Quota.FiveHourPercent, rep.Quota.MonthlyPercent, nil, rep.Quota.CustomWindows)
		if !ok {
			return nil
		}
		rem := math.Max(0, 100-used)
		name := rep.Label
		if name == "" {
			name = rep.Provider
		}
		return buildQuotaSummary(rem, used, name)
	}
	return nil
}

func maxQuotaPct(a, b, c, d *float64, custom []QuotaCustomWindow) (float64, bool) {
	maxV := math.Inf(-1)
	found := false
	check := func(p *float64) {
		if p != nil && !math.IsNaN(*p) && !math.IsInf(*p, 0) {
			if *p > maxV {
				maxV = *p
			}
			found = true
		}
	}
	check(a)
	check(b)
	check(c)
	check(d)
	for _, w := range custom {
		check(w.Percent)
	}
	return maxV, found
}

func buildQuotaSummary(remaining, used float64, prefix string) *QuotaSummary {
	r := math.Round(remaining)
	if remaining <= 5 {
		return &QuotaSummary{
			Status:       "exhausted",
			RemainingPct: remaining,
			Label:        "已耗尽",
			Detail:       fmt.Sprintf("%s配额已耗尽 (%.0f%%)", prefix, used),
		}
	}
	if remaining <= 25 {
		return &QuotaSummary{
			Status:       "tight",
			RemainingPct: remaining,
			Label:        fmt.Sprintf("余%.0f%%", r),
			Detail:       fmt.Sprintf("%s剩余偏紧 (余 %.0f%%)", prefix, r),
		}
	}
	return &QuotaSummary{
		Status:       "healthy",
		RemainingPct: remaining,
		Label:        fmt.Sprintf("余%.0f%%", r),
		Detail:       fmt.Sprintf("%s配额充裕 (余 %.0f%%)", prefix, r),
	}
}

// --- Draft Shelf (exact contract of app-server-go/internal/httpapi/draft_shelf.go) ---

// DraftStoredFile is the server-validated file envelope inside a draft attachment.
type DraftStoredFile struct {
	Name         string `json:"name"`
	Type         string `json:"type,omitempty"`
	LastModified int64  `json:"lastModified,omitempty"`
	Data         string `json:"data"` // base64 strict std encoding
}

// DraftAttachment represents an attachment inside a stashed draft entry.
type DraftAttachment struct {
	Key        string           `json:"key,omitempty"`
	File       *DraftStoredFile `json:"file,omitempty"`
	Attachment *Attachment      `json:"attachment,omitempty"`
}

// DraftSessionRef represents a quoted session reference saved inside a stashed draft.
type DraftSessionRef struct {
	Key     string `json:"key"`
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
	Title   string `json:"title"`
}

// DraftState is the content payload of a stashed draft.
type DraftState struct {
	Text        string            `json:"text"`
	Attachments []DraftAttachment `json:"attachments"`
	SessionRefs []DraftSessionRef `json:"sessionRefs,omitempty"`
}

// DraftShelfEntry matches one row stored in SQLite draft_shelves.
type DraftShelfEntry struct {
	ID                 string     `json:"id"`
	SavedAt            string     `json:"savedAt"`
	SourceSessionTitle string     `json:"sourceSessionTitle,omitempty"`
	Draft              DraftState `json:"draft"`
}

// DraftShelf matches GET/PUT /api/v1/draft-shelf?scope=...
type DraftShelf struct {
	Revision int64             `json:"revision"`
	Entries  []DraftShelfEntry `json:"entries"`
}

// --- Commands, Mentions & Skills ---

// AgentCommand matches GET /api/v1/sessions/{id}/agent-commands items.
type AgentCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputHint   string `json:"input_hint,omitempty"`
	Kind        string `json:"kind,omitempty"`
}

// AgentMention matches GET /api/v1/sessions/{id}/agent-mentions items.
type AgentMention struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind,omitempty"` // skill | file | bot
	Path        string `json:"path,omitempty"`
	BotSlug     string `json:"botSlug,omitempty"`
}

// SessionSkill matches GET /api/v1/skills/session items.
type SessionSkill struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name,omitempty"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	Origin      string   `json:"origin,omitempty"` // workspace | user | official | plugin | system
	IsUser      bool     `json:"is_user,omitempty"`
	Tier        int      `json:"tier,omitempty"`
	Source      string   `json:"source,omitempty"`
	PluginID    string   `json:"plugin_id,omitempty"`
	Agents      []string `json:"agents,omitempty"`
}

// SessionSkillsParams filters GET /api/v1/skills/session.
type SessionSkillsParams struct {
	AgentID      string
	AgentKind    string
	ConnectionID string
	Workspace    string
	Refresh      bool
}

// --- Git & Worktrees ---

// GitFile matches changedFile in app-server-go/internal/git/git.go.
type GitFile struct {
	Path       string `json:"path"`
	Status     string `json:"status"`
	Staged     bool   `json:"staged,omitempty"`
	Insertions int    `json:"insertions,omitempty"`
	Deletions  int    `json:"deletions,omitempty"`
}

// GitStatus matches statusResponse in app-server-go/internal/git/git.go.
type GitStatus struct {
	Status         string    `json:"status,omitempty"`
	Workspace      string    `json:"workspace,omitempty"`
	CurrentBranch  string    `json:"current_branch,omitempty"`
	Branch         string    `json:"branch,omitempty"`
	Branches       []string  `json:"branches,omitempty"`
	Ahead          int       `json:"ahead,omitempty"`
	Behind         int       `json:"behind,omitempty"`
	ChangedFiles   int       `json:"changed_files,omitempty"`
	Insertions     int       `json:"insertions,omitempty"`
	Deletions      int       `json:"deletions,omitempty"`
	StagedCount    int       `json:"staged_count,omitempty"`
	UnstagedCount  int       `json:"unstaged_count,omitempty"`
	UntrackedCount int       `json:"untracked_count,omitempty"`
	Clean          bool      `json:"clean,omitempty"`
	Files          []GitFile `json:"files,omitempty"`
}

// EffectiveBranch returns CurrentBranch if set, otherwise Branch.
func (g GitStatus) EffectiveBranch() string {
	if g.CurrentBranch != "" {
		return g.CurrentBranch
	}
	return g.Branch
}

// GitWorktreeEntry matches GET /api/v1/git/worktrees worktree items.
type GitWorktreeEntry struct {
	Path         string `json:"path"`
	Head         string `json:"head,omitempty"`
	Branch       string `json:"branch,omitempty"`
	Detached     bool   `json:"detached,omitempty"`
	Bare         bool   `json:"bare,omitempty"`
	IsMain       bool   `json:"is_main,omitempty"`
	IsCurrent    bool   `json:"is_current,omitempty"`
	IsClone      bool   `json:"is_clone,omitempty"`
	Locked       bool   `json:"locked,omitempty"`
	Prunable     bool   `json:"prunable,omitempty"`
	StatusLoaded bool   `json:"status_loaded,omitempty"`
	Dirty        bool   `json:"dirty,omitempty"`
	ChangedFiles int    `json:"changed_files,omitempty"`
	Ahead        int    `json:"ahead,omitempty"`
	Behind       int    `json:"behind,omitempty"`
}

// GitWorktreeBranch matches GET /api/v1/git/worktrees branch items.
type GitWorktreeBranch struct {
	Name           string `json:"name"`
	IsCurrent      bool   `json:"is_current,omitempty"`
	OccupiedByPath string `json:"occupied_by_path,omitempty"`
}

// GitWorktreeCopyCandidate matches GET /api/v1/git/worktrees copyable_files items.
type GitWorktreeCopyCandidate struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Source string `json:"source,omitempty"` // "worktreeinclude" | "default"
}

// GitWorktreeRepoConfig matches optional .astrorder/worktree.json defaults.
type GitWorktreeRepoConfig struct {
	DefaultLayout string   `json:"default_layout,omitempty"`
	CopyFiles     []string `json:"copy_files,omitempty"`
	SetupCommand  string   `json:"setup_command,omitempty"`
}

// GitWorktreesResponse matches GET /api/v1/git/worktrees.
type GitWorktreesResponse struct {
	IsGitRepo          bool                       `json:"is_git_repo"`
	Workspace          string                     `json:"workspace"`
	MainWorkspace      string                     `json:"main_workspace,omitempty"`
	IsWorktree         bool                       `json:"is_worktree"`
	CurrentBranch      string                     `json:"current_branch,omitempty"`
	DefaultBranch      string                     `json:"default_branch,omitempty"`
	DefaultSiblingBase string                     `json:"default_sibling_base,omitempty"`
	DefaultInsideBase  string                     `json:"default_inside_base,omitempty"`
	Worktrees          []GitWorktreeEntry         `json:"worktrees,omitempty"`
	Branches           []GitWorktreeBranch        `json:"branches,omitempty"`
	CopyableFiles      []GitWorktreeCopyCandidate `json:"copyable_files,omitempty"`
	RepoConfig         *GitWorktreeRepoConfig     `json:"repo_config,omitempty"`
}

// CreateWorktreeRequest matches POST /api/v1/git/worktrees.
type CreateWorktreeRequest struct {
	Workspace    string   `json:"workspace,omitempty"`
	SessionID    string   `json:"session_id,omitempty"`
	ConnectionID string   `json:"connection_id,omitempty"`
	Branch       string   `json:"branch"`
	BaseRef      string   `json:"base_ref,omitempty"`
	CreateBranch bool     `json:"create_branch,omitempty"`
	TargetPath   string   `json:"target_path,omitempty"`
	Layout       string   `json:"layout,omitempty"` // sibling | inside
	CopyFiles    []string `json:"copy_files,omitempty"`
}

// GitWorktreeAddResult matches the response from POST /api/v1/git/worktrees.
type GitWorktreeAddResult struct {
	Path          string   `json:"path"`
	Branch        string   `json:"branch"`
	MainWorkspace string   `json:"main_workspace,omitempty"`
	Head          string   `json:"head,omitempty"`
	CreatedBranch bool     `json:"created_branch,omitempty"`
	CopiedFiles   []string `json:"copied_files,omitempty"`
}

// --- Files ---

// FileTreeEntry matches targetfs.Entry returned by GET /api/v1/files/tree.
type FileTreeEntry struct {
	Name     string           `json:"name"`
	Path     string           `json:"path"`
	IsDir    bool             `json:"is_dir"`
	Size     int64            `json:"size,omitempty"`
	Children *[]FileTreeEntry `json:"children,omitempty"`
}

// FileTree matches targetfs.ListResult returned by GET /api/v1/files/tree.
type FileTree struct {
	Root      string          `json:"root,omitempty"`
	Name      string          `json:"name,omitempty"`
	Parent    *string         `json:"parent,omitempty"`
	Drives    []string        `json:"drives,omitempty"`
	Items     []FileTreeEntry `json:"items,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

// BrowseFileTreeOptions configures GET /api/v1/files/tree for interactive folder pickers.
type BrowseFileTreeOptions struct {
	Path         string
	ConnectionID string
	SessionID    string
	Depth        int
	HideHidden   bool
	DefaultHome  bool
}

// CreateDirectoryResult matches POST /api/v1/files/mkdir.
type CreateDirectoryResult struct {
	OK   bool   `json:"ok"`
	Path string `json:"path"`
}

// --- Blackboard ---

// BlackboardEntry is a sorted key/value view over a blackboard namespace.
type BlackboardEntry struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Raw       any    `json:"-"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// BlackboardResponse matches GET /api/v1/blackboard?namespace=...
type BlackboardResponse struct {
	Namespace string            `json:"namespace"`
	Count     int               `json:"count"`
	Items     map[string]any    `json:"items,omitempty"`
	Entries   []BlackboardEntry `json:"-"`
}

// --- Noosphere ---

// NoosphereRealm represents a user mental domain (Work / Life / Investment / etc.).
type NoosphereRealm struct {
	ID                  string   `json:"id"`
	Slug                string   `json:"slug,omitempty"`
	Name                string   `json:"name"`
	Subtitle            string   `json:"subtitle,omitempty"`
	Description         string   `json:"description,omitempty"`
	Color               string   `json:"color,omitempty"`
	Accent              string   `json:"accent,omitempty"`
	Isolation           string   `json:"isolation,omitempty"`
	ProjectTags         []string `json:"project_tags,omitempty"`
	ProjectNames        []string `json:"project_names,omitempty"`
	ManagedWorkspace    string   `json:"managed_workspace,omitempty"`
	ManagedConnectionID string   `json:"managed_connection_id,omitempty"`
	AutoInjectCapsule   bool     `json:"auto_inject_capsule,omitempty"`
	AutoAssimilate      bool     `json:"auto_assimilate,omitempty"`
	Sensitivity         string   `json:"sensitivity,omitempty"`
	SortOrder           int      `json:"sort_order,omitempty"`
	Archived            bool     `json:"archived,omitempty"`
	CreatedAt           string   `json:"created_at,omitempty"`
	UpdatedAt           string   `json:"updated_at,omitempty"`
}

// NoosphereIdentity summarizes the user's digital-self identity metadata.
type NoosphereIdentity struct {
	Name            string   `json:"name,omitempty"`
	OwnerName       string   `json:"owner_name,omitempty"`
	Tagline         string   `json:"tagline,omitempty"`
	Role            string   `json:"role,omitempty"`
	Bio             string   `json:"bio,omitempty"`
	VoiceStyle      string   `json:"voice_style,omitempty"`
	CoreValues      []string `json:"core_values,omitempty"`
	PrimaryLanguage string   `json:"primary_language,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

// NoosphereEntity represents a node in the Noosphere constellation graph.
type NoosphereEntity struct {
	ID                string         `json:"id"`
	RealmID           string         `json:"realm_id,omitempty"`
	Name              string         `json:"name"`
	Aliases           []string       `json:"aliases,omitempty"`
	Kind              string         `json:"kind,omitempty"`
	Layer             string         `json:"layer,omitempty"`
	Summary           string         `json:"summary,omitempty"`
	Status            string         `json:"status,omitempty"`
	Importance        int            `json:"importance,omitempty"`
	IsSelf            bool           `json:"is_self,omitempty"`
	Attributes        map[string]any `json:"attributes,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	LinkedProject     string         `json:"linked_project,omitempty"`
	LinkedSessionKeys []string       `json:"linked_session_keys,omitempty"`
	LinkedPaths       []string       `json:"linked_paths,omitempty"`
	FirstSeenAt       string         `json:"first_seen_at,omitempty"`
	LastActiveAt      string         `json:"last_active_at,omitempty"`
	CreatedAt         string         `json:"created_at,omitempty"`
	UpdatedAt         string         `json:"updated_at,omitempty"`
}

// NoosphereRelation represents an edge in the Noosphere constellation graph.
type NoosphereRelation struct {
	ID        string `json:"id,omitempty"`
	RealmID   string `json:"realm_id,omitempty"`
	FromID    string `json:"from_id,omitempty"`
	ToID      string `json:"to_id,omitempty"`
	Rel       string `json:"rel,omitempty"`
	Label     string `json:"label,omitempty"`
	Weight    int    `json:"weight,omitempty"`
	Note      string `json:"note,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// NoosphereMemory represents a stored memory item in Noosphere.
type NoosphereMemory struct {
	ID               string   `json:"id"`
	RealmID          string   `json:"realm_id,omitempty"`
	Kind             string   `json:"kind,omitempty"`
	Category         string   `json:"category,omitempty"`
	Title            string   `json:"title,omitempty"`
	Content          string   `json:"content"`
	Impact           string   `json:"impact,omitempty"`
	Status           string   `json:"status,omitempty"`
	OccurredAt       string   `json:"occurred_at,omitempty"`
	ScheduledDate    string   `json:"scheduled_date,omitempty"`
	TimeRange        string   `json:"time_range,omitempty"`
	TimeBlocking     bool     `json:"time_blocking,omitempty"`
	EntityIDs        []string `json:"entity_ids,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	Pinned           bool     `json:"pinned,omitempty"`
	CreatedAt        string   `json:"created_at,omitempty"`
	UpdatedAt        string   `json:"updated_at,omitempty"`
}

// NoospherePrinciple represents a personal operating principle / codex rule.
type NoospherePrinciple struct {
	ID                string   `json:"id"`
	RealmID           string   `json:"realm_id,omitempty"`
	Title             string   `json:"title"`
	Statement         string   `json:"statement,omitempty"`
	Rationale         string   `json:"rationale,omitempty"`
	Content           string   `json:"content,omitempty"`
	Category          string   `json:"category,omitempty"`
	Confidence        float64  `json:"confidence,omitempty"`
	EvidenceCount     int      `json:"evidence_count,omitempty"`
	EvidenceMemoryIDs []string `json:"evidence_memory_ids,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	Priority          int      `json:"priority,omitempty"`
	Active            bool     `json:"active,omitempty"`
	CreatedAt         string   `json:"created_at,omitempty"`
	UpdatedAt         string   `json:"updated_at,omitempty"`
}

// NoosphereProposal represents a pending assimilation proposal.
type NoosphereProposal struct {
	ID         string         `json:"id"`
	RealmID    string         `json:"realm_id,omitempty"`
	Kind       string         `json:"kind,omitempty"`
	Title      string         `json:"title,omitempty"`
	Summary    string         `json:"summary,omitempty"`
	Status     string         `json:"status,omitempty"`
	Confidence float64        `json:"confidence,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	CreatedAt  string         `json:"created_at,omitempty"`
	ResolvedAt string         `json:"resolved_at,omitempty"`
}

// NoosphereLiveSessionLink links a live Astrorder session to a Noosphere realm.
type NoosphereLiveSessionLink struct {
	Key         string `json:"key,omitempty"`
	SessionID   string `json:"session_id"`
	AgentID     string `json:"agent_id"`
	RealmID     string `json:"realm_id,omitempty"`
	Title       string `json:"title,omitempty"`
	Status      string `json:"status,omitempty"`
	ProjectName string `json:"project_name,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// NoosphereOverviewStats summarizes counts returned by GET /api/v1/noosphere/overview.
type NoosphereOverviewStats struct {
	RealmCount            int                `json:"realm_count,omitempty"`
	EntityCount           int                `json:"entity_count,omitempty"`
	RelationCount         int                `json:"relation_count,omitempty"`
	MemoryCount           int                `json:"memory_count,omitempty"`
	PrincipleCount        int                `json:"principle_count,omitempty"`
	PendingProposals      int                `json:"pending_proposals,omitempty"`
	PendingCount          int                `json:"pending_count,omitempty"`
	ConflictCount         int                `json:"conflict_count,omitempty"`
	LiveSessionCount      int                `json:"live_session_count,omitempty"`
	OpenTodoCount         int                `json:"open_todo_count,omitempty"`
	SyncScore             float64            `json:"sync_score,omitempty"`
	RealmVitality         map[string]float64 `json:"realm_vitality,omitempty"`
	RealCalibrationRate   float64            `json:"real_calibration_rate,omitempty"`
	CalibratedDecisions   int                `json:"calibrated_decisions,omitempty"`
	DueDecisionCount      int                `json:"due_decision_count,omitempty"`
	PendingPreFlightCount int                `json:"pending_preflight_count,omitempty"`
	OpenLoopCount         int                `json:"open_loop_count,omitempty"`
	UnreadSelfMessages    int                `json:"unread_self_messages,omitempty"`
	SelfDraftCount        int                `json:"self_draft_count,omitempty"`
}

// NoosphereOverview matches GET /api/v1/noosphere/overview.
type NoosphereOverview struct {
	OK                  bool                       `json:"ok"`
	ActiveRealmID       string                     `json:"active_realm_id,omitempty"`
	Identity            NoosphereIdentity          `json:"identity"`
	Meta                map[string]any             `json:"meta,omitempty"`
	Realms              []NoosphereRealm           `json:"realms,omitempty"`
	Entities            []NoosphereEntity          `json:"entities,omitempty"`
	Relations           []NoosphereRelation        `json:"relations,omitempty"`
	Memories            []NoosphereMemory          `json:"memories,omitempty"`
	Principles          []NoospherePrinciple       `json:"principles,omitempty"`
	Proposals           []NoosphereProposal        `json:"proposals,omitempty"`
	LiveSessions        []NoosphereLiveSessionLink `json:"live_sessions,omitempty"`
	LiveTodos           []NoosphereLiveTodoLink    `json:"live_todos,omitempty"`
	CrossRealmConflicts []NoosphereScheduleHint    `json:"cross_realm_conflicts,omitempty"`
	PreFlightPacks      []NoospherePreFlightPack   `json:"preflight_packs,omitempty"`
	Mounts              []NoosphereToolMount       `json:"mounts,omitempty"`
	ConnectorsCount     int                        `json:"connectors_count,omitempty"`
	VaultChecksum       string                     `json:"vault_checksum,omitempty"`
	Stats               NoosphereOverviewStats     `json:"stats"`
	GeneratedAt         string                     `json:"generated_at,omitempty"`
}

// NoosphereSelf matches GET /api/v1/noosphere/self (and PATCH response).
type NoosphereSelf struct {
	OK              bool                       `json:"ok,omitempty"`
	UnreadCount     int                        `json:"unread_count,omitempty"`
	Summary         string                     `json:"summary,omitempty"`
	Generation      int                        `json:"generation,omitempty"`
	Revision        int                        `json:"revision,omitempty"`
	Paused          bool                       `json:"paused,omitempty"`
	CreatedAt       string                     `json:"created_at,omitempty"`
	RealmIDs        []string                   `json:"realm_ids,omitempty"`
	Sources         map[string]string          `json:"sources,omitempty"`
	Stale           bool                       `json:"stale,omitempty"`
	Model           string                     `json:"model,omitempty"`
	Preview         string                     `json:"preview,omitempty"`
	Reflection      *NoosphereSelfReflection   `json:"reflection,omitempty"`
	Facts           []NoosphereSelfFact        `json:"facts,omitempty"`
	Signals         []NoosphereSelfSignal      `json:"signals,omitempty"`
	Books           []NoosphereSelfBook        `json:"books,omitempty"`
	LongReview      *NoosphereSelfLongReview   `json:"long_review,omitempty"`
	AvailableAgents []NoosphereSelfAgentOption `json:"available_agents,omitempty"`
	ChannelTags     *NoosphereSelfChannelTags  `json:"channel_tags,omitempty"`
	Activity        *NoosphereSelfActivity     `json:"activity,omitempty"`
}

// NoosphereGlance is a compact summary for the top Noosphere glance strip.
type NoosphereGlance struct {
	ActiveRealmID   string                     `json:"active_realm_id,omitempty"`
	ActiveRealmName string                     `json:"active_realm_name,omitempty"`
	Realms          []NoosphereRealm           `json:"realms,omitempty"`
	LiveSessions    []NoosphereLiveSessionLink `json:"live_sessions,omitempty"`
	MemoryCount     int                        `json:"memory_count"`
	PrincipleCount  int                        `json:"principle_count"`
	PendingCount    int                        `json:"pending_count"`
	ConflictCount   int                        `json:"conflict_count"`
	EntityCount     int                        `json:"entity_count"`
	GeneratedAt     string                     `json:"generated_at,omitempty"`
}

// --- Session Orchestration Helpers ---

// SessionSwarm matches GET /api/v1/sessions/{id}/swarm.
type SessionSwarm struct {
	Active  bool   `json:"active"`
	Title   string `json:"title,omitempty"`
	Goal    string `json:"goal,omitempty"`
	Summary struct {
		Total   int `json:"total"`
		Working int `json:"working"`
		Waiting int `json:"waiting"`
	} `json:"summary"`
	Members []struct {
		Name  string `json:"name"`
		Role  string `json:"role,omitempty"`
		State string `json:"state"`
		Model string `json:"model,omitempty"`
	} `json:"members,omitempty"`
}

// CreateProjectRequest matches POST /api/v1/projects.
type CreateProjectRequest struct {
	Workspace    string `json:"workspace"`
	Name         string `json:"name,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
}

// RenameProjectRequest matches POST /api/v1/projects/rename.
type RenameProjectRequest struct {
	ProjectKey   string `json:"project_key,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	SourceID     string `json:"source_id,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	Name         string `json:"name"`
}

// DeleteProjectRequest matches POST /api/v1/projects/delete.
type DeleteProjectRequest struct {
	ProjectKey     string `json:"project_key,omitempty"`
	ProjectID      string `json:"project_id,omitempty"`
	SourceID       string `json:"source_id,omitempty"`
	Workspace      string `json:"workspace,omitempty"`
	DeleteSessions bool   `json:"delete_sessions,omitempty"`
}

// SessionWorktreePayload matches POST /api/v1/sessions optional worktree configuration.
type SessionWorktreePayload struct {
	Mode         string   `json:"mode"`                    // "" | "none" | "create" | "existing"
	Branch       string   `json:"branch,omitempty"`        // branch name to create or checkout
	BaseRef      string   `json:"base_ref,omitempty"`      // base commit/branch when creating a new branch
	CreateBranch *bool    `json:"create_branch,omitempty"` // default true when mode == "create"
	Path         string   `json:"path,omitempty"`          // target worktree directory
	Layout       string   `json:"layout,omitempty"`        // "inside" | "sibling"
	CopyFiles    []string `json:"copy_files,omitempty"`    // ignored config files to copy into new worktree
}

// CreateSessionRequest matches POST /api/v1/sessions.
type CreateSessionRequest struct {
	AgentID                       string                  `json:"agent_id"`
	Workspace                     string                  `json:"workspace,omitempty"`
	Title                         string                  `json:"title,omitempty"`
	ProjectID                     string                  `json:"project_id,omitempty"`
	ProjectName                   string                  `json:"project_name,omitempty"`
	ParentSessionID               string                  `json:"parent_session_id,omitempty"`
	Provider                      string                  `json:"provider,omitempty"`
	Model                         string                  `json:"model,omitempty"`
	Effort                        string                  `json:"effort,omitempty"`
	NoosphereRealmID              string                  `json:"noosphere_realm_id,omitempty"`
	MigrateSchedulesFromAgentID   string                  `json:"migrate_schedules_from_agent_id,omitempty"`
	MigrateSchedulesFromSessionID string                  `json:"migrate_schedules_from_session_id,omitempty"`
	Worktree                      *SessionWorktreePayload `json:"worktree,omitempty"`
}

// UpdateSessionRequest matches PATCH /api/v1/sessions/{id}.
type UpdateSessionRequest struct {
	AgentID   string  `json:"agent_id"`
	Title     *string `json:"title,omitempty"`
	Workspace *string `json:"workspace,omitempty"`
	Status    *string `json:"status,omitempty"`
}

// DeleteSessionOptions configures DELETE /api/v1/sessions/{id}.
type DeleteSessionOptions struct {
	RemoveWorktree      bool
	DeleteWorktreeBranch bool
	ForceRemoveWorktree bool
}
