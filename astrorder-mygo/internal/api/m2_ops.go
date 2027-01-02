package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// --- Ops & Official Plugin Types (verified against app-server-go/internal/{swarm,workspacewatch,connections,modelgateway,digest,learning,backups,bastionssh,colab,gitlabci,websentinel,dbxplugin}) ---

// SwarmSOSItem represents an escalation alert from swarm.sos.list.
type SwarmSOSItem struct {
	ID         string         `json:"id"`
	WorkerKey  string         `json:"worker_key,omitempty"`
	TargetKey  string         `json:"target_key,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Context    string         `json:"context,omitempty"`
	Resolution string         `json:"resolution,omitempty"`
	ResolvedAt string         `json:"resolved_at,omitempty"`
	Key        string         `json:"key,omitempty"`
	SessionKey string         `json:"session_key,omitempty"`
	Title      string         `json:"title,omitempty"`
	Message    string         `json:"message,omitempty"`
	Severity   string         `json:"severity,omitempty"`
	Status     string         `json:"status,omitempty"`
	CreatedAt  string         `json:"created_at,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
}

// WorkspaceWatchRule matches GET/POST/PATCH /api/v1/workspace-watches.
type WorkspaceWatchRule struct {
	ID           string   `json:"id"`
	Name         string   `json:"name,omitempty"`
	Workspace    string   `json:"workspace"`
	ConnectionID string   `json:"connection_id,omitempty"`
	Patterns     []string `json:"patterns,omitempty"`
	Enabled      bool     `json:"enabled"`
	Action       string   `json:"action,omitempty"`
	SessionKey   string   `json:"session_key,omitempty"`
	BotID        string   `json:"bot_id,omitempty"`
	CreatedAt    string   `json:"created_at,omitempty"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

// --- Agent Accounts Types (AGY + Codex + Grok) ---

// AccountTarget represents a selectable environment for account switching (local / SSH).
type AccountTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AgyAccountState matches GET /api/v1/agy-accounts?environment_id=...
type AgyAccountState struct {
	CurrentAccountID       string `json:"current_account_id"`
	QuotaSupported         bool   `json:"quota_supported"`
	IsolatedQuotaSupported bool   `json:"isolated_quota_supported"`
	QuotaPaused            bool   `json:"quota_paused"`
	QuotaCurrentOnly       bool   `json:"quota_current_only"`
}

// PlatformAccountState matches GET /api/v1/agent-accounts/{codex|grok}?environment_id=...
type PlatformAccountState struct {
	CurrentAccountID string `json:"current_account_id"`
	QuotaSupported   bool   `json:"quota_supported"`
}

// AccountSwitchResult matches POST /api/v1/agy-accounts or /api/v1/agent-accounts/{platform} (action:"switch").
type AccountSwitchResult struct {
	AccountID string `json:"account_id"`
	Restarted bool   `json:"restarted"`
}

// --- Analytics Gateway & Model Sync Types ---

// AnalyticsGatewayConfig matches GET/PUT /api/v1/analytics/config.
type AnalyticsGatewayConfig struct {
	StatisticsURL       string            `json:"statistics_url,omitempty"`
	GatewayType         string            `json:"gateway_type"` // opencodex | magpie
	ManagementURL       string            `json:"management_url"`
	InferenceURL        string            `json:"inference_url"`
	TargetOverrides     map[string]string `json:"target_overrides,omitempty"`
	MaskedKey           string            `json:"masked_key,omitempty"`
	MaskedManagementKey string            `json:"masked_management_key,omitempty"`
}

// AnalyticsUsageResponse matches GET /api/v1/analytics/usage.
type AnalyticsUsageResponse struct {
	StartDate     string           `json:"start_date,omitempty"`
	EndDate       string           `json:"end_date,omitempty"`
	TotalCost     float64          `json:"total_cost,omitempty"`
	TotalTokens   int64            `json:"total_tokens,omitempty"`
	TotalRequests int64            `json:"total_requests,omitempty"`
	ByModel       []map[string]any `json:"by_model,omitempty"`
	ByDay         []map[string]any `json:"by_day,omitempty"`
	Models        []map[string]any `json:"models,omitempty"`
	Raw           map[string]any   `json:"-"`
}

// DirectUsageSummary matches summary in GET /api/v1/analytics/usage?source=sessions.
type DirectUsageSummary struct {
	TotalTokens              int64   `json:"totalTokens"`
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CachedInputTokens        int64   `json:"cachedInputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	CacheObservedInputTokens int64   `json:"cacheObservedInputTokens,omitempty"`
	ReasoningOutputTokens    int64   `json:"reasoningOutputTokens"`
	Requests                 int64   `json:"requests"`
	Errors                   int64   `json:"errors"`
	RetriedRequests          int64   `json:"retriedRequests,omitempty"`
	CacheHitRate             float64 `json:"cacheHitRate"`
	EstimatedCostUSD         float64 `json:"estimatedCostUsd"`
	ActiveSessions           int     `json:"activeSessions"`
	ActiveAgents             int     `json:"activeAgents"`
	ActiveServers            int     `json:"activeServers"`
}

// DirectUsageDay matches days[] items in GET /api/v1/analytics/usage?source=sessions.
type DirectUsageDay struct {
	Date                     string  `json:"date"`
	Requests                 int64   `json:"requests"`
	Errors                   int64   `json:"errors,omitempty"`
	TotalTokens              int64   `json:"totalTokens"`
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CachedInputTokens        int64   `json:"cachedInputTokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens,omitempty"`
	ReasoningOutputTokens    int64   `json:"reasoningOutputTokens,omitempty"`
	CacheHitRate             float64 `json:"cacheHitRate,omitempty"`
	EstimatedCostUSD         float64 `json:"estimatedCostUsd,omitempty"`
}

// DirectUsageModelRow matches models[] items in GET /api/v1/analytics/usage?source=sessions.
type DirectUsageModelRow struct {
	Provider                 string  `json:"provider"`
	Model                    string  `json:"model"`
	Requests                 int64   `json:"requests"`
	Errors                   int64   `json:"errors,omitempty"`
	TotalTokens              int64   `json:"totalTokens"`
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CachedInputTokens        int64   `json:"cachedInputTokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens,omitempty"`
	ReasoningOutputTokens    int64   `json:"reasoningOutputTokens,omitempty"`
	CacheHitRate             float64 `json:"cacheHitRate,omitempty"`
	ShareRatio               float64 `json:"shareRatio"`
	EstimatedCostUSD         float64 `json:"estimatedCostUsd,omitempty"`
}

// DirectUsageAgentRow matches directAgents[] items in GET /api/v1/analytics/usage?source=sessions.
type DirectUsageAgentRow struct {
	AgentID                  string  `json:"agentId"`
	Name                     string  `json:"name"`
	Kind                     string  `json:"kind"`
	ConnectionID             string  `json:"connectionId"`
	ConnectionName           string  `json:"connectionName"`
	Sessions                 int     `json:"sessions"`
	Requests                 int64   `json:"requests"`
	Errors                   int64   `json:"errors,omitempty"`
	TotalTokens              int64   `json:"totalTokens"`
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CachedInputTokens        int64   `json:"cachedInputTokens,omitempty"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens,omitempty"`
	ReasoningOutputTokens    int64   `json:"reasoningOutputTokens,omitempty"`
	CacheHitRate             float64 `json:"cacheHitRate"`
	ShareRatio               float64 `json:"shareRatio"`
	EstimatedCostUSD         float64 `json:"estimatedCostUsd,omitempty"`
}

// DirectUsageSessionRow matches directSessions[] items in GET /api/v1/analytics/usage?source=sessions.
type DirectUsageSessionRow struct {
	SessionID                string `json:"sessionId"`
	AgentID                  string `json:"agentId"`
	AgentName                string `json:"agentName"`
	AgentKind                string `json:"agentKind"`
	ConnectionID             string `json:"connectionId,omitempty"`
	ConnectionName           string `json:"connectionName"`
	Title                    string `json:"title"`
	Workspace                string `json:"workspace"`
	Model                    string `json:"model"`
	UpdatedAt                string `json:"updatedAt"`
	Requests                 int64  `json:"requests"`
	InputTokens              int64  `json:"inputTokens"`
	OutputTokens             int64  `json:"outputTokens"`
	CacheReadInputTokens     int64  `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64  `json:"cacheCreationInputTokens"`
	ReasoningOutputTokens    int64  `json:"reasoningOutputTokens"`
	TotalTokens              int64  `json:"totalTokens"`
}

// UsageServerOption matches servers[] items in GET /api/v1/analytics/usage?source=sessions.
type UsageServerOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// DirectUsageResponse matches GET /api/v1/analytics/usage?range=...&surface=...&source=sessions.
type DirectUsageResponse struct {
	GatewayType           string                  `json:"gatewayType,omitempty"`
	Bucket                string                  `json:"bucket,omitempty"`
	Range                 string                  `json:"range"`
	Surface               string                  `json:"surface"`
	ConnectionID          string                  `json:"connectionId,omitempty"`
	Since                 int64                   `json:"since,omitempty"`
	GeneratedAt           string                  `json:"generatedAt,omitempty"`
	Summary               DirectUsageSummary      `json:"summary"`
	Days                  []DirectUsageDay        `json:"days"`
	Models                []DirectUsageModelRow   `json:"models"`
	DirectAgents          []DirectUsageAgentRow   `json:"directAgents"`
	DirectSessions        []DirectUsageSessionRow `json:"directSessions"`
	Servers               []UsageServerOption     `json:"servers"`
	DaemonUpgradeRequired bool                    `json:"daemonUpgradeRequired,omitempty"`
}

// --- CLI Agent Usage Types (/api/v1/agent/usage) ---

// AgentUsageSummary matches summary in GET /api/v1/agent/usage.
type AgentUsageSummary struct {
	Calls        int64 `json:"calls"`
	Succeeded    int64 `json:"succeeded"`
	Failed       int64 `json:"failed"`
	ActiveAgents int64 `json:"active_agents"`
}

// AgentUsageAgentRow matches agents[] items in GET /api/v1/agent/usage.
type AgentUsageAgentRow struct {
	AgentID   string `json:"agent_id"`
	Name      string `json:"name"`
	Runtime   string `json:"runtime"`
	Calls     int64  `json:"calls"`
	Succeeded int64  `json:"succeeded"`
	Failed    int64  `json:"failed"`
}

// AgentUsageCapabilityRow matches capabilities[] items in GET /api/v1/agent/usage.
type AgentUsageCapabilityRow struct {
	Capability string `json:"capability"`
	Calls      int64  `json:"calls"`
	Succeeded  int64  `json:"succeeded"`
	Failed     int64  `json:"failed"`
}

// AgentUsageRecentRow matches recent[] items in GET /api/v1/agent/usage.
type AgentUsageRecentRow struct {
	OccurredAt string `json:"occurred_at"`
	AgentID    string `json:"agent_id"`
	Name       string `json:"name"`
	Runtime    string `json:"runtime,omitempty"`
	Capability string `json:"capability"`
	Success    bool   `json:"success"`
	DurationMS int64  `json:"duration_ms"`
}

// AgentUsageReport matches GET /api/v1/agent/usage?range=<24h|7d|30d|all>.
type AgentUsageReport struct {
	Range        string                    `json:"range"`
	Summary      AgentUsageSummary         `json:"summary"`
	Agents       []AgentUsageAgentRow      `json:"agents"`
	Capabilities []AgentUsageCapabilityRow `json:"capabilities"`
	Recent       []AgentUsageRecentRow     `json:"recent"`
}

// --- Digest Reports Types ---

// DigestHistoryRecord matches GET/POST /api/v1/digest/history items.
type DigestHistoryRecord struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	TemplateID   string   `json:"template_id"`
	TemplateName string   `json:"template_name"`
	From         string   `json:"from"`
	To           string   `json:"to"`
	Markdown     string   `json:"markdown"`
	Model        string   `json:"model,omitempty"`
	ProjectNames []string `json:"project_names,omitempty"`
	ItemCount    int      `json:"item_count"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}

// DigestTemplate matches GET/PUT /api/v1/digest/templates items.
type DigestTemplate struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	Audience     string `json:"audience,omitempty"`
	SystemPrompt string `json:"system_prompt,omitempty"`
	Builtin      bool   `json:"built_in,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// DigestItem matches a single collected work evidence item returned by POST /api/v1/digest/collect
// and accepted by POST /api/v1/digest/generate.
type DigestItem struct {
	ItemID      string         `json:"item_id"`
	Kind        string         `json:"kind"`
	ProjectKey  string         `json:"project_key"`
	ProjectName string         `json:"project_name"`
	Title       string         `json:"title"`
	Summary     string         `json:"summary"`
	Timestamp   string         `json:"timestamp"`
	Meta        map[string]any `json:"meta,omitempty"`
	Selected    bool           `json:"selected"`
}

// DigestProjectGroup matches a project bucket inside POST /api/v1/digest/collect response.
type DigestProjectGroup struct {
	ProjectKey     string       `json:"project_key"`
	ProjectName    string       `json:"project_name"`
	Workspace      string       `json:"workspace,omitempty"`
	ConnectionID   string       `json:"connection_id,omitempty"`
	RemoteKind     string       `json:"remote_kind,omitempty"`
	SessionCount   int          `json:"session_count"`
	CommitCount    int          `json:"commit_count"`
	WIPCount       int          `json:"wip_count,omitempty"`
	TaskCount      int          `json:"task_count"`
	SQLAuditCount  int          `json:"sql_audit_count"`
	MeetingCount   int          `json:"meeting_count"`
	OfficeDocCount int          `json:"office_doc_count"`
	FilesChanged   int          `json:"files_changed"`
	Insertions     int          `json:"insertions"`
	Deletions      int          `json:"deletions"`
	Items          []DigestItem `json:"items"`
}

// DigestSummaryStats matches stats in POST /api/v1/digest/collect response.
type DigestSummaryStats struct {
	ProjectCount    int `json:"project_count"`
	SessionCount    int `json:"session_count"`
	CommitCount     int `json:"commit_count"`
	WIPCount        int `json:"wip_count,omitempty"`
	FilteredCICount int `json:"filtered_ci_count,omitempty"`
	TaskCount       int `json:"task_count"`
	CheckpointCount int `json:"checkpoint_count"`
	SQLAuditCount   int `json:"sql_audit_count"`
	MeetingCount    int `json:"meeting_count"`
	OfficeDocCount  int `json:"office_doc_count"`
	FilesChanged    int `json:"files_changed"`
	Insertions      int `json:"insertions"`
	Deletions       int `json:"deletions"`
}

// DigestCollectResponse matches POST /api/v1/digest/collect response payload.
type DigestCollectResponse struct {
	From          string               `json:"from"`
	To            string               `json:"to"`
	GeneratedAt   string               `json:"generated_at"`
	LLMConfigured bool                 `json:"llm_configured"`
	LLMModel      string               `json:"llm_model,omitempty"`
	Projects      []DigestProjectGroup `json:"projects"`
	Stats         DigestSummaryStats   `json:"stats"`
}

// --- Learning Radar Types (verified against frontend/src/api/learning.ts) ---

// LearningReviewState tracks spaced-repetition progress for a LearningTopic.
type LearningReviewState struct {
	Stage               int    `json:"stage"`
	IntervalDays        int    `json:"interval_days"`
	NextReviewAt        string `json:"next_review_at,omitempty"`
	LastReviewedAt      string `json:"last_reviewed_at,omitempty"`
	PassCount           int    `json:"pass_count"`
	FuzzyCount          int    `json:"fuzzy_count"`
	SyncSessionSchedule bool   `json:"sync_session_schedule,omitempty"`
}

// LearningEvidenceItem links a topic to real sessions, commits, or meetings.
type LearningEvidenceItem struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	ProjectName string `json:"project_name,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	FilePath    string `json:"file_path,omitempty"`
	Snippet     string `json:"snippet,omitempty"`
	Timestamp   string `json:"timestamp,omitempty"`
}

// LearningTopic matches GET /api/v1/learning/topics and overview items.
type LearningTopic struct {
	ID               string                 `json:"id"`
	Fingerprint      string                 `json:"fingerprint"`
	Title            string                 `json:"title"`
	Category         string                 `json:"category"` // blackbox_code | recurring_friction | failure_pattern | new_domain
	Priority         string                 `json:"priority"` // high | medium | low
	Status           string                 `json:"status"`   // open | learning | review_due | mastered | snoozed | dismissed
	EstimatedMinutes int                    `json:"estimated_minutes"`
	ProjectKey       string                 `json:"project_key,omitempty"`
	ProjectName      string                 `json:"project_name,omitempty"`
	Workspace        string                 `json:"workspace,omitempty"`
	WhyNow           string                 `json:"why_now"`
	KeyPoints        []string               `json:"key_points,omitempty"`
	Evidence         []LearningEvidenceItem `json:"evidence,omitempty"`
	StudyNotes       string                 `json:"study_notes,omitempty"`
	StudySessionKey  string                 `json:"study_session_key,omitempty"`
	OccurrenceCount  int                    `json:"occurrence_count"`
	Review           LearningReviewState    `json:"review"`
	CreatedAt        string                 `json:"created_at"`
	UpdatedAt        string                 `json:"updated_at"`
}

// LearningSignalSources configures which local evidence channels Learning Radar scans.
type LearningSignalSources struct {
	Sessions bool `json:"sessions"`
	Git      bool `json:"git"`
	Failures bool `json:"failures"`
	Meetings bool `json:"meetings"`
}

// LearningScheduleConfig matches GET/PUT /api/v1/learning/config.
type LearningScheduleConfig struct {
	MentorBotID         string                `json:"mentor_bot_id"`
	Enabled             bool                  `json:"enabled"`
	Weekday             int                   `json:"weekday"` // 0=Sunday .. 6=Saturday
	Time                string                `json:"time"`    // HH:MM 24-hour
	Timezone            string                `json:"timezone,omitempty"`
	LookbackDays        int                   `json:"lookback_days"` // 7, 14, or 30
	MisfireCatchupHours int                   `json:"misfire_catchup_hours"`
	NotifyDynamicIsland bool                  `json:"notify_dynamic_island"`
	MinActivitySessions int                   `json:"min_activity_sessions"`
	MinActivityCommits  int                   `json:"min_activity_commits"`
	ExcludedWorkspaces  []string              `json:"excluded_workspaces,omitempty"`
	SignalSources       LearningSignalSources `json:"signal_sources"`
	LastRunAt           string                `json:"last_run_at,omitempty"`
	NextRunAt           string                `json:"next_run_at,omitempty"`
	UpdatedAt           string                `json:"updated_at,omitempty"`
}

// LearningBootstrapMentorBotResponse matches POST /api/v1/learning/mentor-bot/bootstrap.
type LearningBootstrapMentorBotResponse struct {
	OK       bool                   `json:"ok"`
	Created  bool                   `json:"created"`
	Bot      BotSummary             `json:"bot"`
	Config   LearningScheduleConfig `json:"config"`
	Warnings []string               `json:"warnings,omitempty"`
}

// LearningScanRun matches GET /api/v1/learning/scans items.
type LearningScanRun struct {
	ID                string `json:"id"`
	Trigger           string `json:"trigger"`
	Status            string `json:"status"`
	BotID             string `json:"bot_id,omitempty"`
	BotName           string `json:"bot_name,omitempty"`
	SessionKey        string `json:"session_key,omitempty"`
	LookbackDays      int    `json:"lookback_days"`
	StartedAt         string `json:"started_at"`
	FinishedAt        string `json:"finished_at,omitempty"`
	DurationMs        int64  `json:"duration_ms,omitempty"`
	EvidenceCount     int    `json:"evidence_count"`
	ActiveSessions    int    `json:"active_sessions"`
	CommitCount       int    `json:"commit_count"`
	NewTopicsCount    int    `json:"new_topics_count"`
	MergedTopicsCount int    `json:"merged_topics_count"`
	Summary           string `json:"summary,omitempty"`
	Error             string `json:"error,omitempty"`
}

// LearningOverviewStats summarizes Learning Radar counts.
type LearningOverviewStats struct {
	PendingCount   int `json:"pending_count"`
	BlackboxCount  int `json:"blackbox_count"`
	FrictionCount  int `json:"friction_count"`
	FailureCount   int `json:"failure_count"`
	NewDomainCount int `json:"new_domain_count"`
	DueReviewCount int `json:"due_review_count"`
	LearningCount  int `json:"learning_count"`
	MasteredCount  int `json:"mastered_count"`
	DismissedCount int `json:"dismissed_count"`
	ProjectCount   int `json:"project_count"`
	WeeklyNewCount int `json:"weekly_new_count"`
}

// LearningOverviewResponse matches GET /api/v1/learning/overview.
type LearningOverviewResponse struct {
	Config    map[string]any        `json:"config,omitempty"`
	MentorBot *BotSummary           `json:"mentor_bot,omitempty"`
	Stats     LearningOverviewStats `json:"stats"`
	ActiveRun *LearningScanRun      `json:"active_run,omitempty"`
	LatestRun *LearningScanRun      `json:"latest_run,omitempty"`
	Topics    []LearningTopic       `json:"topics"`
	Runs      []LearningScanRun     `json:"runs"`
}

// --- Backups Types (/api/v1/backups/*) ---

// BackupTarget matches GET /api/v1/backups/targets items.
type BackupTarget struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // local | ssh | wsl
	Name         string `json:"name"`
	State        string `json:"state"`
	Detail       string `json:"detail,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	ConnectionID string `json:"connection_id"`
}

// BackupVersion matches GET /api/v1/backups/jobs/{id}/versions items.
type BackupVersion struct {
	ID             string  `json:"id"`
	JobID          string  `json:"job_id"`
	VersionNumber  int     `json:"version_number"`
	VersionLabel   string  `json:"version_label"`
	TriggerKind    string  `json:"trigger_kind"`
	Note           string  `json:"note"`
	Status         string  `json:"status"`
	ErrorDetail    *string `json:"error_detail,omitempty"`
	LocalPath      string  `json:"local_path"`
	SourceKind     string  `json:"source_kind"`
	FileCount      int     `json:"file_count"`
	TotalBytes     int64   `json:"total_bytes"`
	ManifestSHA256 *string `json:"manifest_sha256,omitempty"`
	CreatedAt      string  `json:"created_at"`
	FinishedAt     *string `json:"finished_at,omitempty"`
	ExistsOnDisk   bool    `json:"exists_on_disk"`
}

// BackupRestorePlan matches GET /api/v1/backups/versions/{id}/restore.
type BackupRestorePlan struct {
	VersionID                   string         `json:"version_id"`
	ConnectionID                string         `json:"connection_id"`
	TargetPath                  string         `json:"target_path"`
	SourceKind                  string         `json:"source_kind"`
	PostRestoreCommand          string         `json:"post_restore_command,omitempty"`
	PostRestoreRestartAgent     map[string]any `json:"post_restore_restart_agent,omitempty"`
	RestoreAgentEnvironmentName string         `json:"restore_agent_environment_name,omitempty"`
	HookShell                   string         `json:"hook_shell,omitempty"`
	Confirmation                string         `json:"confirmation"`
}

// BackupJob matches GET/POST/PUT /api/v1/backups/jobs.
type BackupJob struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	ConnectionID    string         `json:"connection_id"`
	SourcePath      string         `json:"source_path"`
	DestinationDir  string         `json:"destination_dir"`
	ScheduleEnabled bool           `json:"schedule_enabled"`
	ScheduleMode    string         `json:"schedule_mode"`
	IntervalMinutes int            `json:"interval_minutes"`
	DailyTime       string         `json:"daily_time"`
	Weekday         int            `json:"weekday"`
	RetentionCount  int            `json:"retention_count"`
	LastRunAt       *string        `json:"last_run_at,omitempty"`
	LastStatus      *string        `json:"last_status,omitempty"`
	LastError       *string        `json:"last_error,omitempty"`
	NextRunAt       *string        `json:"next_run_at,omitempty"`
	TargetName      string         `json:"target_name"`
	TargetKind      string         `json:"target_kind"`
	TargetState     string         `json:"target_state"`
	VersionCount    int            `json:"version_count"`
	LatestVersion   *BackupVersion `json:"latest_version,omitempty"`
	IsRunning       bool           `json:"is_running"`
	CreatedAt       string         `json:"created_at"`
	UpdatedAt       string         `json:"updated_at"`
}

// --- Bastion SSH Types (/api/v1/ext/bastion-ssh/*) ---

// BastionConfig matches PUT /api/v1/ext/bastion-ssh/config.
type BastionConfig struct {
	Policy            string `json:"policy"` // manual | readonly_auto
	FallbackPuttyPath string `json:"fallback_putty_path,omitempty"`
	DefaultTimeoutSec int    `json:"default_timeout_sec,omitempty"`
}

// BastionSessionSummary matches GET /api/v1/ext/bastion-ssh/sessions items.
type BastionSessionSummary struct {
	ID                string `json:"id"`
	Title             string `json:"title"`
	Host              string `json:"host"`
	Port              int    `json:"port"`
	Username          string `json:"username"`
	ClientType        string `json:"client_type,omitempty"`
	State             string `json:"state"` // connected | closed
	ConnectedAt       string `json:"connected_at"`
	LastActiveAt      string `json:"last_active_at"`
	ClosedAt          string `json:"closed_at,omitempty"`
	CloseReason       string `json:"close_reason,omitempty"`
	TailPreview       string `json:"tail_preview,omitempty"`
	Busy              bool   `json:"busy"`
	BoundAgentID      string `json:"bound_agent_id,omitempty"`
	BoundSessionID    string `json:"bound_session_id,omitempty"`
	BoundSessionTitle string `json:"bound_session_title,omitempty"`
}

// BastionExecRequest matches POST /api/v1/ext/bastion-ssh/sessions/{id}/exec.
type BastionExecRequest struct {
	Command    string `json:"command"`
	Raw        bool   `json:"raw,omitempty"`
	SendEnter  *bool  `json:"send_enter,omitempty"`
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

// BastionExecResult matches POST /api/v1/ext/bastion-ssh/sessions/{id}/exec response.
type BastionExecResult struct {
	RunID          string `json:"run_id"`
	SessionID      string `json:"session_id"`
	OK             bool   `json:"ok"`
	Command        string `json:"command"`
	Risk           string `json:"risk"`
	Decision       string `json:"decision,omitempty"`
	DecisionReason string `json:"decision_reason,omitempty"`
	Output         string `json:"output"`
	ExitCode       int    `json:"exit_code"`
	TimedOut       bool   `json:"timed_out,omitempty"`
	DurationMS     int64  `json:"duration_ms"`
}

// BastionApprovalItem matches GET /api/v1/ext/bastion-ssh/approvals items.
type BastionApprovalItem struct {
	ID               string `json:"id"`
	SessionID        string `json:"session_id"`
	SessionTitle     string `json:"session_title"`
	Host             string `json:"host"`
	Command          string `json:"command"`
	Risk             string `json:"risk"`
	Reason           string `json:"reason"`
	CallerAgent      string `json:"caller_agent,omitempty"`
	ChatAgentID      string `json:"chat_agent_id,omitempty"`
	ChatSessionID    string `json:"chat_session_id,omitempty"`
	ChatSessionTitle string `json:"chat_session_title,omitempty"`
	Status           string `json:"status"` // pending | approved | rejected | expired
	CreatedAt        string `json:"created_at"`
}

// BastionAuditEntry matches GET /api/v1/ext/bastion-ssh/audit items.
type BastionAuditEntry struct {
	ID           string `json:"id"`
	Timestamp    string `json:"timestamp"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	Source       string `json:"source"`
	Command      string `json:"command"`
	Risk         string `json:"risk"`
	Decision     string `json:"decision"`
	ExitCode     int    `json:"exit_code"`
	DurationMS   int64  `json:"duration_ms"`
	Detail       string `json:"detail,omitempty"`
}

// --- Colab Compute Types (/api/v1/ext/colab-compute/*) ---

// ColabAccountStatus matches AccountStatus in GET /api/v1/ext/colab-compute/overview.
type ColabAccountStatus struct {
	Connected        bool   `json:"connected"`
	Email            string `json:"email,omitempty"`
	MaskedEmail      string `json:"masked_email,omitempty"`
	SubscriptionTier string `json:"subscription_tier,omitempty"`
	LastVerifiedAt   string `json:"last_verified_at,omitempty"`
	LastError        string `json:"last_error,omitempty"`
}

// ColabQuotaInfo matches QuotaInfo in GET /api/v1/ext/colab-compute/overview.
type ColabQuotaInfo struct {
	CurrentBalance        float64  `json:"current_balance"`
	ConsumptionRateHourly float64  `json:"consumption_rate_hourly"`
	AssignmentsCount      int      `json:"assignments_count"`
	SubscriptionTier      string   `json:"subscription_tier,omitempty"`
	EligibleGPUs          []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs        []string `json:"ineligible_gpus,omitempty"`
	EstimatedHoursLeft    float64  `json:"estimated_hours_left,omitempty"`
	FetchedAt             string   `json:"fetched_at,omitempty"`
	Error                 string   `json:"error,omitempty"`
}

// ColabGPUTelemetry captures live GPU VRAM & utilization telemetry.
type ColabGPUTelemetry struct {
	GPUName     string  `json:"gpu_name,omitempty"`
	VRAMUsedMB  float64 `json:"vram_used_mb,omitempty"`
	VRAMTotalMB float64 `json:"vram_total_mb,omitempty"`
	VRAMPercent float64 `json:"vram_percent,omitempty"`
	GPUUtilPct  float64 `json:"gpu_util_pct,omitempty"`
	CapturedAt  string  `json:"captured_at,omitempty"`
}

// ColabRuntimeInstance matches active Colab GPU/TPU runtimes.
type ColabRuntimeInstance struct {
	Endpoint           string             `json:"endpoint"`
	Name               string             `json:"name,omitempty"`
	Accelerator        string             `json:"accelerator"`
	Variant            string             `json:"variant"`
	MachineShape       string             `json:"machine_shape"`
	ColabWebURL        string             `json:"colab_web_url,omitempty"`
	BoundJobID         string             `json:"bound_job_id,omitempty"`
	BoundJobTitle      string             `json:"bound_job_title,omitempty"`
	BoundBotName       string             `json:"bound_bot_name,omitempty"`
	ApproxCUPerHour    float64            `json:"approx_cu_per_hour,omitempty"`
	IdleReleaseMinutes int                `json:"idle_release_minutes"`
	AutoGuardEnabled   bool               `json:"auto_guard_enabled"`
	RelayProtected     bool               `json:"relay_protected"`
	DriveMounted       bool               `json:"drive_mounted"`
	CreatedAt          string             `json:"created_at,omitempty"`
	LastActiveAt       string             `json:"last_active_at,omitempty"`
	Telemetry          *ColabGPUTelemetry `json:"telemetry,omitempty"`
}

// ColabComputeJob matches queued/running/completed Colab jobs.
type ColabComputeJob struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Mode          string   `json:"mode"`
	Template      string   `json:"template"`
	State         string   `json:"state"` // queued | acquiring | running | syncing | completed | failed | canceled
	GPUPriority   []string `json:"gpu_priority"`
	HighMem       bool     `json:"high_mem"`
	MountDrive    bool     `json:"mount_drive"`
	Endpoint      string   `json:"endpoint,omitempty"`
	AssignedGPU   string   `json:"assigned_gpu,omitempty"`
	AttemptCount  int      `json:"attempt_count"`
	ProgressPct   int      `json:"progress_pct"`
	StageLabel    string   `json:"stage_label,omitempty"`
	EstimatedCU   float64  `json:"estimated_cu,omitempty"`
	LastError     string   `json:"last_error,omitempty"`
	CreatedAt     string   `json:"created_at"`
	UpdatedAt     string   `json:"updated_at"`
}

// ColabOverview matches GET /api/v1/ext/colab-compute/overview.
type ColabOverview struct {
	PluginEnabled bool                   `json:"plugin_enabled"`
	Account       ColabAccountStatus     `json:"account"`
	Quota         *ColabQuotaInfo        `json:"quota,omitempty"`
	Runtimes      []ColabRuntimeInstance `json:"runtimes"`
	Jobs          []ColabComputeJob      `json:"jobs"`
	Catalog       []map[string]any       `json:"catalog,omitempty"`
	Settings      map[string]any         `json:"settings,omitempty"`
}

// --- GitLab CI Types (/api/v1/gitlab/*) ---

// GitLabInstance matches GET /api/v1/gitlab/instances items.
type GitLabInstance struct {
	ID                 string `json:"id"`
	Name               string `json:"name"`
	BaseURL            string `json:"base_url"`
	Host               string `json:"host"`
	TokenSet           bool   `json:"token_set"`
	MaskedToken        string `json:"masked_token,omitempty"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify,omitempty"`
	Enabled            bool   `json:"enabled"`
	IsDefault          bool   `json:"is_default,omitempty"`
}

// GitLabPipelineSummary matches pipeline items in GET /api/v1/gitlab/pipelines.
type GitLabPipelineSummary struct {
	ID            int64   `json:"id"`
	IID           int64   `json:"iid,omitempty"`
	Status        string  `json:"status"`
	Source        string  `json:"source,omitempty"`
	Ref           string  `json:"ref"`
	SHA           string  `json:"sha"`
	ShortSHA      string  `json:"short_sha"`
	WebURL        string  `json:"web_url"`
	CreatedAt     string  `json:"created_at,omitempty"`
	UpdatedAt     string  `json:"updated_at,omitempty"`
	Duration      float64 `json:"duration,omitempty"`
	CommitTitle   string  `json:"commit_title,omitempty"`
	CommitMessage string  `json:"commit_message,omitempty"`
	AuthorName    string  `json:"author_name,omitempty"`
	MatchesHead   bool    `json:"matches_head,omitempty"`
	MatchesBranch bool    `json:"matches_branch,omitempty"`
}

// GitLabJobSummary matches job items in GET /api/v1/gitlab/pipelines/{id}.
type GitLabJobSummary struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	Stage         string  `json:"stage"`
	Status        string  `json:"status"`
	WebURL        string  `json:"web_url,omitempty"`
	Duration      float64 `json:"duration,omitempty"`
	AllowFailure  bool    `json:"allow_failure,omitempty"`
	FailureReason string  `json:"failure_reason,omitempty"`
	RunnerName    string  `json:"runner_name,omitempty"`
	IsBridge      bool    `json:"is_bridge,omitempty"`
}

// GitLabStageGroup groups jobs by stage in PipelineDetailResponse.
type GitLabStageGroup struct {
	Name   string             `json:"name"`
	Status string             `json:"status"`
	Jobs   []GitLabJobSummary `json:"jobs"`
}

// GitLabRepoInfo matches RepoInfo returned by GET /api/v1/gitlab/pipelines.
type GitLabRepoInfo struct {
	Host        string `json:"host,omitempty"`
	Port        string `json:"port,omitempty"`
	ProjectPath string `json:"project_path,omitempty"`
	Branch      string `json:"branch,omitempty"`
	HeadSHA     string `json:"head_sha,omitempty"`
	RemoteURL   string `json:"remote_url,omitempty"`
}

// GitLabPipelinesResponse matches GET /api/v1/gitlab/pipelines.
type GitLabPipelinesResponse struct {
	Configured     bool                    `json:"configured"`
	Matched        bool                    `json:"matched"`
	Reason         string                  `json:"reason,omitempty"`
	Repo           *GitLabRepoInfo         `json:"repo,omitempty"`
	Instance       *GitLabInstance         `json:"instance,omitempty"`
	LatestPipeline *GitLabPipelineSummary  `json:"latest_pipeline,omitempty"`
	Pipelines      []GitLabPipelineSummary `json:"pipelines"`
}

// GitLabPipelineDetailResponse matches GET /api/v1/gitlab/pipelines/{id}.
type GitLabPipelineDetailResponse struct {
	Repo     *GitLabRepoInfo       `json:"repo,omitempty"`
	Instance *GitLabInstance       `json:"instance,omitempty"`
	Pipeline GitLabPipelineSummary `json:"pipeline"`
	Stages   []GitLabStageGroup    `json:"stages"`
	Jobs     []GitLabJobSummary    `json:"jobs"`
}

// GitLabJobTraceResponse matches GET /api/v1/gitlab/jobs/{id}/trace.
type GitLabJobTraceResponse struct {
	JobID      int64  `json:"job_id"`
	TailLines  int    `json:"tail_lines"`
	TotalLines int    `json:"total_lines"`
	Truncated  bool   `json:"truncated"`
	Trace      string `json:"trace"`
}

// GitLabPipelineWatch matches watch items returned by /api/v1/gitlab/watch*.
type GitLabPipelineWatch struct {
	ID                  string  `json:"id"`
	State               string  `json:"state"` // watching | completed | canceled | timed_out | error
	Workspace           string  `json:"workspace,omitempty"`
	ConnectionID        string  `json:"connection_id,omitempty"`
	InstanceID          string  `json:"instance_id,omitempty"`
	InstanceName        string  `json:"instance_name,omitempty"`
	ProjectPath         string  `json:"project_path,omitempty"`
	PipelineID          int64   `json:"pipeline_id"`
	Ref                 string  `json:"ref,omitempty"`
	SHA                 string  `json:"sha,omitempty"`
	ShortSHA            string  `json:"short_sha,omitempty"`
	CommitTitle         string  `json:"commit_title,omitempty"`
	WebURL              string  `json:"web_url,omitempty"`
	PipelineStatus      string  `json:"pipeline_status,omitempty"`
	Duration            float64 `json:"duration,omitempty"`
	AgentID             string  `json:"agent_id,omitempty"`
	SessionID           string  `json:"session_id,omitempty"`
	SessionKey          string  `json:"session_key,omitempty"`
	NotifyOnSuccess     bool    `json:"notify_on_success"`
	AutoFetchFailedLogs bool    `json:"auto_fetch_failed_logs"`
	Notified            bool    `json:"notified"`
	NotifyError         string  `json:"notify_error,omitempty"`
	FailedJobCount      int     `json:"failed_job_count,omitempty"`
	LastError           string  `json:"last_error,omitempty"`
	PollCount           int     `json:"poll_count"`
	CreatedAt           string  `json:"created_at,omitempty"`
	UpdatedAt           string  `json:"updated_at,omitempty"`
	LastPolledAt        string  `json:"last_polled_at,omitempty"`
	CompletedAt         string  `json:"completed_at,omitempty"`
	ExpiresAt           string  `json:"expires_at,omitempty"`
}

// StartGitLabWatchRequest matches POST /api/v1/gitlab/watch payload.
type StartGitLabWatchRequest struct {
	Workspace           string `json:"workspace,omitempty"`
	ConnectionID        string `json:"connection_id,omitempty"`
	InstanceID          string `json:"instance_id,omitempty"`
	Project             string `json:"project,omitempty"`
	Ref                 string `json:"ref,omitempty"`
	PipelineID          int64  `json:"pipeline_id,omitempty"`
	AgentID             string `json:"agent_id,omitempty"`
	SessionID           string `json:"session_id,omitempty"`
	SessionKey          string `json:"session_key,omitempty"`
	NotifyOnSuccess     bool   `json:"notify_on_success"`
	AutoFetchFailedLogs bool   `json:"auto_fetch_failed_logs"`
}

// GitLabWatchFilterParams filters GET /api/v1/gitlab/watch.
type GitLabWatchFilterParams struct {
	Workspace        string
	ConnectionID     string
	SessionID        string
	AgentID          string
	PipelineID       int64
	IncludeCompleted bool
}

// GitLabWatchStartResponse matches POST /api/v1/gitlab/watch response.
type GitLabWatchStartResponse struct {
	Watch  GitLabPipelineWatch `json:"watch"`
	Reused bool                `json:"reused"`
}

// GitLabWatchListResponse matches GET /api/v1/gitlab/watch response.
type GitLabWatchListResponse struct {
	Items         []GitLabPipelineWatch `json:"items"`
	Recent        []GitLabPipelineWatch `json:"recent,omitempty"`
	ActiveCount   int                   `json:"active_count"`
	MaxConcurrent int                   `json:"max_concurrent"`
}

// GitLabQueryParams identifies workspace/project scope for GitLab CI queries.
type GitLabQueryParams struct {
	Workspace    string
	ConnectionID string
	SessionID    string
	InstanceID   string
	ProjectPath  string
	Ref          string
	Limit        int
}

// --- Web Sentinel Types (/api/v1/ext/web-sentinel/*) ---

// WebSentinelTab matches ExtensionTabs inside GET /api/v1/ext/web-sentinel/overview.
type WebSentinelTab struct {
	TabID  int    `json:"tab_id,omitempty"`
	ID     int    `json:"id,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	Active bool   `json:"active,omitempty"`
}

// WebSentinelEventDiff summarizes what changed on a monitored page.
type WebSentinelEventDiff struct {
	Before        string   `json:"before,omitempty"`
	After         string   `json:"after,omitempty"`
	AddedItems    []string `json:"added_items,omitempty"`
	RemovedItems  []string `json:"removed_items,omitempty"`
	NumericBefore *float64 `json:"numeric_before,omitempty"`
	NumericAfter  *float64 `json:"numeric_after,omitempty"`
	NumericDelta  *float64 `json:"numeric_delta,omitempty"`
	Summary       string   `json:"summary,omitempty"`
}

// WebSentinelEvent matches GET /api/v1/ext/web-sentinel/events items.
type WebSentinelEvent struct {
	ID            string               `json:"id"`
	RuleID        string               `json:"rule_id,omitempty"`
	RuleName      string               `json:"rule_name"`
	Source        string               `json:"source"`
	PageURL       string               `json:"page_url,omitempty"`
	PageTitle     string               `json:"page_title,omitempty"`
	Summary       string               `json:"summary"`
	Diff          WebSentinelEventDiff `json:"diff,omitempty"`
	AuthExpired   bool                 `json:"auth_expired,omitempty"`
	ScreenshotURL string               `json:"screenshot_url,omitempty"`
	Timestamp     string               `json:"timestamp"`
}

// WebSentinelStats summarizes Web Sentinel activity metrics.
type WebSentinelStats struct {
	TotalEvents  int `json:"total_events"`
	TodayEvents  int `json:"today_events"`
	AuthAlerts   int `json:"auth_alerts"`
	AgentRuns    int `json:"agent_runs"`
	TodosCreated int `json:"todos_created"`
	IMPushes     int `json:"im_pushes"`
}

// WebSentinelOverview matches GET /api/v1/ext/web-sentinel/overview.
type WebSentinelOverview struct {
	PluginEnabled      bool               `json:"plugin_enabled"`
	TokenConfigured    bool               `json:"token_configured"`
	TokenPreview       string             `json:"token_preview,omitempty"`
	ServerURL          string             `json:"server_url,omitempty"`
	BridgeBasePath     string             `json:"bridge_base_path"`
	ExtensionZipReady  bool               `json:"extension_zip_ready"`
	ExtensionOnline    bool               `json:"extension_online"`
	ExtensionTransport string             `json:"extension_transport,omitempty"`
	ExtensionLastSeen  string             `json:"extension_last_seen,omitempty"`
	ExtensionTabs      []WebSentinelTab   `json:"extension_tabs,omitempty"`
	TrackedSeriesCount int                `json:"tracked_series_count"`
	Stats              WebSentinelStats   `json:"stats"`
	RecentEvents       []WebSentinelEvent `json:"recent_events"`
}

// WebSentinelSeriesPoint is one historical price/metric observation.
type WebSentinelSeriesPoint struct {
	Timestamp string  `json:"timestamp"`
	Value     float64 `json:"value"`
	Sales     string  `json:"sales,omitempty"`
}

// WebSentinelTrackedSeries matches GET /api/v1/ext/web-sentinel/series items.
type WebSentinelTrackedSeries struct {
	Key           string                   `json:"key"`
	Title         string                   `json:"title"`
	URL           string                   `json:"url,omitempty"`
	Shop          string                   `json:"shop,omitempty"`
	ImageURL      string                   `json:"image_url,omitempty"`
	Unit          string                   `json:"unit,omitempty"`
	CurrentValue  float64                  `json:"current_value"`
	PreviousValue *float64                 `json:"previous_value,omitempty"`
	MinValue      float64                  `json:"min_value"`
	MaxValue      float64                  `json:"max_value"`
	DeltaPercent  float64                  `json:"delta_percent"`
	IsAllTimeLow  bool                     `json:"is_all_time_low"`
	LastSales     string                   `json:"last_sales,omitempty"`
	LastUpdatedAt string                   `json:"last_updated_at"`
	Points        []WebSentinelSeriesPoint `json:"points"`
}

// --- DBX Viewer & Exec Types (/api/v1/plugins/dbx*) ---

// DBXStatus matches GET /api/v1/plugins/dbx-status.
type DBXStatus struct {
	Configured          bool   `json:"configured"`
	UpstreamURL         string `json:"upstream_url"`
	BasePath            string `json:"base_path"`
	Reachable           bool   `json:"reachable"`
	Authenticated       bool   `json:"authenticated"`
	PasswordRequired    bool   `json:"password_required"`
	SetupRequired       bool   `json:"setup_required"`
	ContextPathMismatch bool   `json:"context_path_mismatch,omitempty"`
	Error               string `json:"error,omitempty"`
}

// DBXConnection matches GET /api/v1/plugins/dbx-exec/connections items.
type DBXConnection struct {
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	DBType              string   `json:"db_type"`
	Host                string   `json:"host,omitempty"`
	Port                int      `json:"port,omitempty"`
	Database            string   `json:"database,omitempty"`
	Schema              string   `json:"schema,omitempty"`
	Environment         string   `json:"environment,omitempty"`
	IsProd              bool     `json:"is_prod"`
	ProductionDatabases []string `json:"production_databases,omitempty"`
	Connected           bool     `json:"connected,omitempty"`
}

// DBXColumnMeta describes one result column in DBX query output.
type DBXColumnMeta struct {
	Name     string `json:"name"`
	DataType string `json:"data_type,omitempty"`
}

// DBXStatementResult holds output for one executed SQL statement.
type DBXStatementResult struct {
	Index        int             `json:"index"`
	SQL          string          `json:"sql,omitempty"`
	Columns      []DBXColumnMeta `json:"columns,omitempty"`
	Rows         [][]any         `json:"rows,omitempty"`
	RowCount     int             `json:"row_count"`
	AffectedRows *int64          `json:"affected_rows,omitempty"`
	ElapsedMs    int64           `json:"elapsed_ms"`
	Truncated    bool            `json:"truncated,omitempty"`
	Message      string          `json:"message,omitempty"`
	Error        string          `json:"error,omitempty"`
}

// DBXQueryRequest matches POST /api/v1/plugins/dbx-exec/query.
type DBXQueryRequest struct {
	ConnectionID string `json:"connection_id"`
	Database     string `json:"database,omitempty"`
	Schema       string `json:"schema,omitempty"`
	SQL          string `json:"sql"`
	Confirmed    bool   `json:"confirmed,omitempty"`
	MaxRows      int    `json:"max_rows,omitempty"`
	TimeoutSecs  int    `json:"timeout_secs,omitempty"`
	QueryID      string `json:"query_id,omitempty"`
}

// DBXQueryResult matches POST /api/v1/plugins/dbx-exec/query response.
type DBXQueryResult struct {
	OK             bool                 `json:"ok"`
	QueryID        string               `json:"query_id,omitempty"`
	ConnectionID   string               `json:"connection_id"`
	ConnectionName string               `json:"connection_name,omitempty"`
	Database       string               `json:"database,omitempty"`
	Schema         string               `json:"schema,omitempty"`
	IsProd         bool                 `json:"is_prod"`
	Results        []DBXStatementResult `json:"results"`
	TotalElapsedMs int64                `json:"total_elapsed_ms"`
	Truncated      bool                 `json:"truncated,omitempty"`
	Error          string               `json:"error,omitempty"`
}

// --- Monitor (Swarm Telemetry, SOS & Workspace Watches) API Methods ---

// GetSwarmTelemetry reads swarm telemetry via POST /api/v1/agent/invoke (swarm.telemetry.get).
func (c *Client) GetSwarmTelemetry(ctx context.Context, key string) (map[string]any, error) {
	input := map[string]any{}
	if key != "" {
		input["key"] = key
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "swarm.telemetry.get",
		"input":      input,
	}, &res)
	return res, err
}

// ListSwarmSOS fetches active SOS escalation alerts via POST /api/v1/agent/invoke (swarm.sos.list).
func (c *Client) ListSwarmSOS(ctx context.Context) ([]SwarmSOSItem, error) {
	var res struct {
		Items []SwarmSOSItem `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "swarm.sos.list",
		"input":      map[string]any{},
	}, &res)
	return res.Items, err
}

// ResolveSwarmSOS acknowledges/resolves an SOS alert via POST /api/v1/agent/invoke (swarm.sos.resolve).
func (c *Client) ResolveSwarmSOS(ctx context.Context, id, note string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "swarm.sos.resolve",
		"input": map[string]any{
			"sos_id":     id,
			"resolution": note,
		},
	}, nil)
}

// ListWorkspaceWatches fetches GET /api/v1/workspace-watches.
func (c *Client) ListWorkspaceWatches(ctx context.Context) ([]WorkspaceWatchRule, error) {
	var res struct {
		Items []WorkspaceWatchRule `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/workspace-watches", nil, &res)
	return res.Items, err
}

// --- Agent Accounts (AGY + Codex + Grok) API Methods ---

// ListAgyAccountTargets lists available AGY environments via GET /api/v1/agy-accounts/targets.
func (c *Client) ListAgyAccountTargets(ctx context.Context) ([]AccountTarget, error) {
	var res struct {
		Items []AccountTarget `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agy-accounts/targets", nil, &res)
	return res.Items, err
}

// GetAgyAccountState fetches the active AGY account ID and quota flags via GET /api/v1/agy-accounts?environment_id=...
func (c *Client) GetAgyAccountState(ctx context.Context, envID string, fresh bool) (AgyAccountState, error) {
	q := url.Values{}
	if envID == "" {
		envID = "local"
	}
	q.Set("environment_id", envID)
	if fresh {
		q.Set("fresh", "1")
	}
	var res AgyAccountState
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agy-accounts?"+q.Encode(), nil, &res)
	return res, err
}

// SaveAgyAccount captures the current AGY credential under a label via POST /api/v1/agy-accounts?environment_id=...
func (c *Client) SaveAgyAccount(ctx context.Context, envID, name string) (string, error) {
	if envID == "" {
		envID = "local"
	}
	var res struct {
		AccountID string `json:"account_id"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agy-accounts?environment_id="+url.QueryEscape(envID), map[string]any{
		"action": "save",
		"name":   name,
	}, &res)
	return res.AccountID, err
}

// ImportAgyAccount imports a raw AGY credential via POST /api/v1/agy-accounts/import.
func (c *Client) ImportAgyAccount(ctx context.Context, name, credential string) (string, error) {
	var res struct {
		AccountID string `json:"account_id"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agy-accounts/import", map[string]any{
		"name":       name,
		"credential": credential,
	}, &res)
	return res.AccountID, err
}

// SwitchAgyAccount switches the active AGY account via POST /api/v1/agy-accounts?environment_id=...
func (c *Client) SwitchAgyAccount(ctx context.Context, envID, accountID string, confirmActive bool) (AccountSwitchResult, error) {
	if envID == "" {
		envID = "local"
	}
	var res AccountSwitchResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agy-accounts?environment_id="+url.QueryEscape(envID), map[string]any{
		"action":         "switch",
		"account_id":     accountID,
		"confirm_active": confirmActive,
	}, &res)
	return res, err
}

// DeleteAgyAccount removes a saved AGY account via POST /api/v1/agy-accounts (action:"delete").
func (c *Client) DeleteAgyAccount(ctx context.Context, accountID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/agy-accounts", map[string]any{
		"action":     "delete",
		"account_id": accountID,
	}, nil)
}

// ListPlatformAccounts lists saved Codex or Grok accounts via GET /api/v1/agent-accounts/{platform}.
func (c *Client) ListPlatformAccounts(ctx context.Context, platform string) ([]AgyAccount, error) {
	var res struct {
		Items []AgyAccount `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent-accounts/"+url.PathEscape(platform), nil, &res)
	return res.Items, err
}

// ListPlatformAccountTargets lists environments for codex or grok via GET /api/v1/agent-accounts/{platform}/targets.
func (c *Client) ListPlatformAccountTargets(ctx context.Context, platform string) ([]AccountTarget, error) {
	var res struct {
		Items []AccountTarget `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"/targets", nil, &res)
	return res.Items, err
}

// GetPlatformAccountState reads the active Codex/Grok account ID via GET /api/v1/agent-accounts/{platform}?environment_id=...
func (c *Client) GetPlatformAccountState(ctx context.Context, platform, envID string, fresh bool) (PlatformAccountState, error) {
	q := url.Values{}
	if envID == "" {
		envID = "local"
	}
	q.Set("environment_id", envID)
	if fresh {
		q.Set("fresh", "1")
	}
	var res PlatformAccountState
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"?"+q.Encode(), nil, &res)
	return res, err
}

// GetPlatformAccountQuota fetches Codex/Grok quota via GET /api/v1/agent-accounts/{platform}?environment_id=...&account_id=...
func (c *Client) GetPlatformAccountQuota(ctx context.Context, platform, envID, accountID string, fresh bool) (map[string]any, error) {
	q := url.Values{}
	if envID == "" {
		envID = "local"
	}
	q.Set("environment_id", envID)
	q.Set("account_id", accountID)
	if fresh {
		q.Set("fresh", "1")
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"?"+q.Encode(), nil, &res)
	return res, err
}

// SavePlatformAccount saves the active Codex/Grok account into the vault via POST /api/v1/agent-accounts/{platform}?environment_id=...
func (c *Client) SavePlatformAccount(ctx context.Context, platform, envID, name string) (string, error) {
	if envID == "" {
		envID = "local"
	}
	var res struct {
		AccountID string `json:"account_id"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"?environment_id="+url.QueryEscape(envID), map[string]any{
		"action": "save",
		"name":   name,
	}, &res)
	return res.AccountID, err
}

// ImportPlatformAccount imports a raw Codex/Grok credential JSON via POST /api/v1/agent-accounts/{platform}/import.
func (c *Client) ImportPlatformAccount(ctx context.Context, platform, name, credential string) (string, error) {
	var res struct {
		AccountID string `json:"account_id"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"/import", map[string]any{
		"name":       name,
		"credential": credential,
	}, &res)
	return res.AccountID, err
}

// SwitchPlatformAccount switches Codex/Grok active account via POST /api/v1/agent-accounts/{platform}?environment_id=...
func (c *Client) SwitchPlatformAccount(ctx context.Context, platform, envID, accountID string, confirmActive bool) (AccountSwitchResult, error) {
	if envID == "" {
		envID = "local"
	}
	var res AccountSwitchResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/agent-accounts/"+url.PathEscape(platform)+"?environment_id="+url.QueryEscape(envID), map[string]any{
		"action":         "switch",
		"account_id":     accountID,
		"confirm_active": confirmActive,
	}, &res)
	return res, err
}

// DeletePlatformAccount deletes a saved Codex/Grok account via POST /api/v1/agent-accounts/{platform} (action:"delete").
func (c *Client) DeletePlatformAccount(ctx context.Context, platform, accountID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/agent-accounts/"+url.PathEscape(platform), map[string]any{
		"action":     "delete",
		"account_id": accountID,
	}, nil)
}

// --- Analytics Gateway & Model Sync API Methods ---

// GetAnalyticsConfig fetches GET /api/v1/analytics/config.
func (c *Client) GetAnalyticsConfig(ctx context.Context) (AnalyticsGatewayConfig, error) {
	var res AnalyticsGatewayConfig
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/analytics/config", nil, &res)
	return res, err
}

// UpdateAnalyticsConfig saves PUT /api/v1/analytics/config.
func (c *Client) UpdateAnalyticsConfig(ctx context.Context, payload map[string]any) (AnalyticsGatewayConfig, error) {
	var res AnalyticsGatewayConfig
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/analytics/config", payload, &res)
	return res, err
}

// GetAnalyticsUsage fetches token/cost/models usage breakdown via GET /api/v1/analytics/usage.
func (c *Client) GetAnalyticsUsage(ctx context.Context, startDate, endDate string, days int, refresh bool) (map[string]any, error) {
	q := url.Values{}
	if startDate != "" {
		q.Set("start_date", startDate)
	}
	if endDate != "" {
		q.Set("end_date", endDate)
	}
	if days > 0 {
		q.Set("days", strconv.Itoa(days))
	}
	if refresh {
		q.Set("refresh", "1")
	}
	pathStr := "/api/v1/analytics/usage"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetTodayAnalyticsUsage fetches today's combined model usage via
// GET /api/v1/analytics/usage?range=today&surface=all (matching Sidebar.tsx TodayUsagePreview 1:1).
func (c *Client) GetTodayAnalyticsUsage(ctx context.Context) (DirectUsageResponse, error) {
	q := url.Values{}
	q.Set("range", "today")
	q.Set("surface", "all")
	var res DirectUsageResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/analytics/usage?"+q.Encode(), nil, &res)
	return res, err
}

// GetDirectSessionUsage fetches typed live session token usage via
// GET /api/v1/analytics/usage?range=<today|7d|30d|all>&surface=<all|antigravity|codex|grok|hermes>&source=sessions[&connection_id=...].
func (c *Client) GetDirectSessionUsage(ctx context.Context, rangeStr, surface, connectionID string) (DirectUsageResponse, error) {
	if rangeStr == "" {
		rangeStr = "7d"
	}
	if surface == "" {
		surface = "all"
	}
	q := url.Values{}
	q.Set("range", rangeStr)
	q.Set("surface", surface)
	q.Set("source", "sessions")
	if connectionID != "" && connectionID != "all" {
		q.Set("connection_id", connectionID)
	}
	var res DirectUsageResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/analytics/usage?"+q.Encode(), nil, &res)
	return res, err
}

// GetAgentUsage fetches CLI and non-browser agent API usage via
// GET /api/v1/agent/usage?range=<24h|7d|30d|all>.
func (c *Client) GetAgentUsage(ctx context.Context, rangeStr string) (AgentUsageReport, error) {
	if rangeStr == "" {
		rangeStr = "7d"
	}
	q := url.Values{}
	q.Set("range", rangeStr)
	var res AgentUsageReport
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent/usage?"+q.Encode(), nil, &res)
	return res, err
}

// GetAnalyticsQuotas fetches gateway provider quotas via GET /api/v1/analytics/quotas.
func (c *Client) GetAnalyticsQuotas(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/analytics/quotas", nil, &res)
	return res, err
}

// GetModelSyncTargets fetches GET /api/v1/model-sync/targets.
func (c *Client) GetModelSyncTargets(ctx context.Context) ([]CapabilityTarget, error) {
	var res struct {
		Items []CapabilityTarget `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/model-sync/targets", nil, &res)
	return res.Items, err
}

// --- Digest Reports API Methods ---

// CollectDigest gathers git/session/meeting activity via POST /api/v1/digest/collect.
func (c *Client) CollectDigest(ctx context.Context, payload map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/digest/collect", payload, &res)
	return res, err
}

// GenerateDigest synthesizes a digest report via POST /api/v1/digest/generate.
func (c *Client) GenerateDigest(ctx context.Context, payload map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/digest/generate", payload, &res)
	return res, err
}

// ListDigestHistory fetches saved digest reports via GET /api/v1/digest/history.
func (c *Client) ListDigestHistory(ctx context.Context) ([]DigestHistoryRecord, error) {
	var res struct {
		Items []DigestHistoryRecord `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/digest/history", nil, &res)
	return res.Items, err
}

// SaveDigestHistory archives a generated digest report via POST /api/v1/digest/history.
func (c *Client) SaveDigestHistory(ctx context.Context, rec DigestHistoryRecord) (DigestHistoryRecord, error) {
	var res DigestHistoryRecord
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/digest/history", rec, &res)
	return res, err
}

// DeleteDigestHistory deletes a digest history record via DELETE /api/v1/digest/history?id=...
func (c *Client) DeleteDigestHistory(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/digest/history?id="+url.QueryEscape(id), nil, nil)
}

// ListDigestTemplates fetches available report templates via GET /api/v1/digest/templates.
func (c *Client) ListDigestTemplates(ctx context.Context) ([]DigestTemplate, error) {
	var res struct {
		Items []DigestTemplate `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/digest/templates", nil, &res)
	return res.Items, err
}

// --- Learning Radar API Methods ---

// GetLearningOverview fetches GET /api/v1/learning/overview.
func (c *Client) GetLearningOverview(ctx context.Context) (LearningOverviewResponse, error) {
	var res LearningOverviewResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/learning/overview", nil, &res)
	return res, err
}

// ListLearningTopics fetches GET /api/v1/learning/topics.
func (c *Client) ListLearningTopics(ctx context.Context, status, category string) ([]LearningTopic, error) {
	q := url.Values{}
	if status != "" {
		q.Set("status", status)
	}
	if category != "" {
		q.Set("category", category)
	}
	pathStr := "/api/v1/learning/topics"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		Items []LearningTopic `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// TriggerLearningScan starts a fresh learning scan via POST /api/v1/learning/scans.
func (c *Client) TriggerLearningScan(ctx context.Context, lookbackDays int, botID string) (LearningScanRun, error) {
	body := map[string]any{}
	if lookbackDays > 0 {
		body["lookback_days"] = lookbackDays
	}
	if botID != "" {
		body["bot_id"] = botID
	}
	var res struct {
		OK  bool            `json:"ok"`
		Run LearningScanRun `json:"run"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/learning/scans", body, &res)
	return res.Run, err
}

// UpdateLearningTopic patches a topic status/notes via PATCH /api/v1/learning/topics/{id}.
func (c *Client) UpdateLearningTopic(ctx context.Context, id string, patch map[string]any) (LearningTopic, error) {
	var res struct {
		Topic LearningTopic `json:"topic"`
	}
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/learning/topics/"+url.PathEscape(id), patch, &res)
	return res.Topic, err
}

// StartLearningStudy launches a guided study session via POST /api/v1/learning/topics/{id}/study.
func (c *Client) StartLearningStudy(ctx context.Context, id, mode, botID string) (map[string]any, error) {
	body := map[string]any{}
	if mode != "" {
		body["mode"] = mode
	}
	if botID != "" {
		body["bot_id"] = botID
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/learning/topics/"+url.PathEscape(id)+"/study", body, &res)
	return res, err
}

// SubmitLearningReview submits spaced-repetition review feedback via POST /api/v1/learning/topics/{id}/review.
func (c *Client) SubmitLearningReview(ctx context.Context, id, outcome, notes string) (LearningTopic, error) {
	var res struct {
		OK    bool          `json:"ok"`
		Topic LearningTopic `json:"topic"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/learning/topics/"+url.PathEscape(id)+"/review", map[string]any{
		"outcome": outcome,
		"notes":   notes,
	}, &res)
	return res.Topic, err
}

// GetLearningConfig fetches GET /api/v1/learning/config.
func (c *Client) GetLearningConfig(ctx context.Context) (LearningScheduleConfig, error) {
	var res struct {
		Config LearningScheduleConfig `json:"config"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/learning/config", nil, &res)
	return res.Config, err
}

// UpdateLearningConfig persists weekly schedule & mentor Bot binding via PUT /api/v1/learning/config.
func (c *Client) UpdateLearningConfig(ctx context.Context, cfg LearningScheduleConfig) (LearningScheduleConfig, error) {
	var res struct {
		Config LearningScheduleConfig `json:"config"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/learning/config", cfg, &res)
	return res.Config, err
}

// BootstrapLearningMentorBot creates (or reuses) and binds the official Learning Mentor Bot
// via POST /api/v1/learning/mentor-bot/bootstrap.
func (c *Client) BootstrapLearningMentorBot(ctx context.Context, req map[string]any) (LearningBootstrapMentorBotResponse, error) {
	if req == nil {
		req = map[string]any{}
	}
	var res LearningBootstrapMentorBotResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/learning/mentor-bot/bootstrap", req, &res)
	return res, err
}

// DeleteLearningTopic deletes a learning topic via DELETE /api/v1/learning/topics/{id}.
func (c *Client) DeleteLearningTopic(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/learning/topics/"+url.PathEscape(id), nil, nil)
}

// ExportLearningProfile exports the user's learning radar profile JSON via GET /api/v1/learning/profile/export.
func (c *Client) ExportLearningProfile(ctx context.Context) (string, error) {
	raw, _, err := c.doRaw(ctx, http.MethodGet, "/api/v1/learning/profile/export", nil, "", 16<<20)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// --- Backups API Methods (/api/v1/backups/*) ---

// ListBackupTargets fetches GET /api/v1/backups/targets.
func (c *Client) ListBackupTargets(ctx context.Context) ([]BackupTarget, string, error) {
	var res struct {
		Items                 []BackupTarget `json:"items"`
		DefaultDestinationDir string         `json:"default_destination_dir"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/backups/targets", nil, &res)
	return res.Items, res.DefaultDestinationDir, err
}

// ListBackupJobs fetches GET /api/v1/backups/jobs.
func (c *Client) ListBackupJobs(ctx context.Context) ([]BackupJob, error) {
	var res struct {
		Items []BackupJob `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/backups/jobs", nil, &res)
	return res.Items, err
}

// CreateBackupJob creates a backup job via POST /api/v1/backups/jobs.
func (c *Client) CreateBackupJob(ctx context.Context, payload map[string]any) (BackupJob, error) {
	var res BackupJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups/jobs", payload, &res)
	return res, err
}

// UpdateBackupJob updates a backup job via PUT /api/v1/backups/jobs/{id}.
func (c *Client) UpdateBackupJob(ctx context.Context, jobID string, payload map[string]any) (BackupJob, error) {
	var res BackupJob
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/backups/jobs/"+url.PathEscape(jobID), payload, &res)
	return res, err
}

// RunBackupJob triggers an immediate backup snapshot via POST /api/v1/backups/jobs/{id}/run.
func (c *Client) RunBackupJob(ctx context.Context, jobID, note string) (BackupVersion, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups/jobs/"+url.PathEscape(jobID)+"/run", map[string]any{"note": note}, &raw); err != nil {
		return BackupVersion{}, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return BackupVersion{}, nil
	}
	var env struct {
		Version *BackupVersion `json:"version"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && env.Version != nil && (env.Version.ID != "" || env.Version.JobID != "" || env.Version.VersionLabel != "") {
		return *env.Version, nil
	}
	var flat BackupVersion
	if err := json.Unmarshal(raw, &flat); err != nil {
		return BackupVersion{}, err
	}
	return flat, nil
}

// ListBackupVersions lists historical snapshots for a backup job via GET /api/v1/backups/jobs/{id}/versions.
func (c *Client) ListBackupVersions(ctx context.Context, jobID string) ([]BackupVersion, error) {
	var res struct {
		Items []BackupVersion `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/backups/jobs/"+url.PathEscape(jobID)+"/versions", nil, &res)
	return res.Items, err
}

// GetBackupRestorePlan fetches the restore preview and confirmation token via GET /api/v1/backups/versions/{id}/restore.
func (c *Client) GetBackupRestorePlan(ctx context.Context, versionID string) (BackupRestorePlan, error) {
	var res BackupRestorePlan
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/backups/versions/"+url.PathEscape(versionID)+"/restore", nil, &res)
	return res, err
}

// RestoreBackupVersion restores a backup snapshot via POST /api/v1/backups/versions/{id}/restore.
func (c *Client) RestoreBackupVersion(ctx context.Context, versionID string, payload map[string]any) (map[string]any, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups/versions/"+url.PathEscape(versionID)+"/restore", payload, &res)
	return res, err
}

// DeleteBackupVersion removes a single backup snapshot via DELETE /api/v1/backups/versions/{id}.
func (c *Client) DeleteBackupVersion(ctx context.Context, versionID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/backups/versions/"+url.PathEscape(versionID), nil, nil)
}

// DeleteBackupJob deletes a backup job via DELETE /api/v1/backups/jobs/{id}.
func (c *Client) DeleteBackupJob(ctx context.Context, jobID string, deleteFiles bool) error {
	pathStr := "/api/v1/backups/jobs/" + url.PathEscape(jobID)
	if deleteFiles {
		pathStr += "?delete_files=1"
	}
	return c.doJSON(ctx, http.MethodDelete, pathStr, nil, nil)
}

// --- Bastion SSH API Methods (/api/v1/ext/bastion-ssh/*) ---

// GetBastionStatus fetches GET /api/v1/ext/bastion-ssh/status.
func (c *Client) GetBastionStatus(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/bastion-ssh/status", nil, &res)
	return res, err
}

// UpdateBastionConfig saves PUT /api/v1/ext/bastion-ssh/config.
func (c *Client) UpdateBastionConfig(ctx context.Context, cfg BastionConfig) (BastionConfig, error) {
	var res struct {
		OK     bool          `json:"ok"`
		Config BastionConfig `json:"config"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/ext/bastion-ssh/config", cfg, &res)
	return res.Config, err
}

// ListBastionSessions lists online/recent bastion SSH hosts via GET /api/v1/ext/bastion-ssh/sessions.
func (c *Client) ListBastionSessions(ctx context.Context) ([]BastionSessionSummary, error) {
	var res struct {
		Items []BastionSessionSummary `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/bastion-ssh/sessions", nil, &res)
	return res.Items, err
}

// GetBastionSessionTail reads recent terminal output via GET /api/v1/ext/bastion-ssh/sessions/{id}/tail?lines=...
func (c *Client) GetBastionSessionTail(ctx context.Context, sessionID string, lines int) (string, error) {
	pathStr := "/api/v1/ext/bastion-ssh/sessions/" + url.PathEscape(sessionID) + "/tail"
	if lines > 0 {
		pathStr += "?lines=" + strconv.Itoa(lines)
	}
	var res struct {
		OK     bool   `json:"ok"`
		Output string `json:"output"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Output, err
}

// ExecBastionCommand runs a command inside an online bastion SSH session via POST /api/v1/ext/bastion-ssh/sessions/{id}/exec.
func (c *Client) ExecBastionCommand(ctx context.Context, sessionID string, req BastionExecRequest) (BastionExecResult, error) {
	var res BastionExecResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/bastion-ssh/sessions/"+url.PathEscape(sessionID)+"/exec", req, &res)
	return res, err
}

// InterruptBastionSession sends Ctrl+C to a bastion SSH session via POST /api/v1/ext/bastion-ssh/sessions/{id}/interrupt.
func (c *Client) InterruptBastionSession(ctx context.Context, sessionID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/ext/bastion-ssh/sessions/"+url.PathEscape(sessionID)+"/interrupt", map[string]any{}, nil)
}

// CloseBastionSession disconnects a bastion SSH session via DELETE /api/v1/ext/bastion-ssh/sessions/{id}.
func (c *Client) CloseBastionSession(ctx context.Context, sessionID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/ext/bastion-ssh/sessions/"+url.PathEscape(sessionID), nil, nil)
}

// ListBastionApprovals lists pending Agent bastion command approvals via GET /api/v1/ext/bastion-ssh/approvals.
func (c *Client) ListBastionApprovals(ctx context.Context) ([]BastionApprovalItem, error) {
	var res struct {
		Items []BastionApprovalItem `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/bastion-ssh/approvals", nil, &res)
	return res.Items, err
}

// DecideBastionApproval approves or rejects a pending bastion command via POST /api/v1/ext/bastion-ssh/approvals/{id}/decide.
func (c *Client) DecideBastionApproval(ctx context.Context, approvalID string, approve bool) (BastionApprovalItem, error) {
	var res struct {
		OK       bool                `json:"ok"`
		Approval BastionApprovalItem `json:"approval"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/bastion-ssh/approvals/"+url.PathEscape(approvalID)+"/decide", map[string]any{"approve": approve}, &res)
	return res.Approval, err
}

// ListBastionAudit fetches command audit log entries via GET /api/v1/ext/bastion-ssh/audit.
func (c *Client) ListBastionAudit(ctx context.Context) ([]BastionAuditEntry, error) {
	var res struct {
		Items []BastionAuditEntry `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/bastion-ssh/audit", nil, &res)
	return res.Items, err
}

// --- Colab Compute API Methods (/api/v1/ext/colab-compute/*) ---

// GetColabOverview fetches Colab account, GPU quota, active runtimes, and job queue via GET /api/v1/ext/colab-compute/overview.
func (c *Client) GetColabOverview(ctx context.Context, refresh bool) (ColabOverview, error) {
	pathStr := "/api/v1/ext/colab-compute/overview"
	if refresh {
		pathStr += "?refresh=1"
	}
	var res ColabOverview
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// RefreshColab refreshes Colab runtime and quota state via POST /api/v1/ext/colab-compute/refresh.
func (c *Client) RefreshColab(ctx context.Context) (ColabOverview, error) {
	var res ColabOverview
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/refresh", map[string]any{}, &res)
	return res, err
}

// CreateColabJob queues a new GPU acquisition / script job via POST /api/v1/ext/colab-compute/jobs.
func (c *Client) CreateColabJob(ctx context.Context, payload map[string]any) (ColabComputeJob, error) {
	var res ColabComputeJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/jobs", payload, &res)
	return res, err
}

// CancelColabJob cancels a queued/running Colab job via POST /api/v1/ext/colab-compute/jobs/{id}/cancel.
func (c *Client) CancelColabJob(ctx context.Context, jobID string, releaseRuntime bool) (ColabComputeJob, error) {
	var res ColabComputeJob
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/jobs/"+url.PathEscape(jobID)+"/cancel", map[string]any{
		"release_runtime": releaseRuntime,
	}, &res)
	return res, err
}

// UnassignColabRuntime releases a GPU runtime via POST /api/v1/ext/colab-compute/runtimes/{endpoint}/unassign.
func (c *Client) UnassignColabRuntime(ctx context.Context, endpoint string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/runtimes/"+url.PathEscape(endpoint)+"/unassign", map[string]any{}, nil)
}

// UnassignAllColabRuntimes releases all active GPU runtimes via POST /api/v1/ext/colab-compute/runtimes/unassign-all.
func (c *Client) UnassignAllColabRuntimes(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/runtimes/unassign-all", map[string]any{}, &res)
	return res, err
}

// ProbeColabRuntime probes GPU nvidia-smi telemetry via POST /api/v1/ext/colab-compute/runtimes/{endpoint}/probe.
func (c *Client) ProbeColabRuntime(ctx context.Context, endpoint string) (ColabGPUTelemetry, error) {
	var res struct {
		OK        bool              `json:"ok"`
		Telemetry ColabGPUTelemetry `json:"telemetry"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/colab-compute/runtimes/"+url.PathEscape(endpoint)+"/probe", map[string]any{}, &res)
	return res.Telemetry, err
}

// --- GitLab CI API Methods (/api/v1/gitlab/*) ---

func encodeGitLabQuery(p GitLabQueryParams) string {
	q := url.Values{}
	if p.Workspace != "" {
		q.Set("workspace", p.Workspace)
	}
	if p.ConnectionID != "" {
		q.Set("connection_id", p.ConnectionID)
	}
	if p.SessionID != "" {
		q.Set("session_id", p.SessionID)
	}
	if p.InstanceID != "" {
		q.Set("instance_id", p.InstanceID)
	}
	if p.ProjectPath != "" {
		q.Set("project", p.ProjectPath)
	}
	if p.Ref != "" {
		q.Set("ref", p.Ref)
	}
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	return q.Encode()
}

// ListGitLabInstances lists configured GitLab servers via GET /api/v1/gitlab/instances.
func (c *Client) ListGitLabInstances(ctx context.Context) ([]GitLabInstance, error) {
	var res struct {
		Items []GitLabInstance `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/gitlab/instances", nil, &res)
	return res.Items, err
}

// ListGitLabPipelines lists recent pipelines for a workspace/project via GET /api/v1/gitlab/pipelines.
func (c *Client) ListGitLabPipelines(ctx context.Context, params GitLabQueryParams) (GitLabPipelinesResponse, error) {
	pathStr := "/api/v1/gitlab/pipelines"
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res GitLabPipelinesResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetGitLabPipelineDetail fetches pipeline stages and jobs via GET /api/v1/gitlab/pipelines/{id}.
func (c *Client) GetGitLabPipelineDetail(ctx context.Context, pipelineID int64, params GitLabQueryParams) (GitLabPipelineDetailResponse, error) {
	pathStr := "/api/v1/gitlab/pipelines/" + strconv.FormatInt(pipelineID, 10)
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res GitLabPipelineDetailResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// RetryGitLabPipeline retries a failed pipeline via POST /api/v1/gitlab/pipelines/{id}/retry.
func (c *Client) RetryGitLabPipeline(ctx context.Context, pipelineID int64, params GitLabQueryParams) (map[string]any, error) {
	pathStr := "/api/v1/gitlab/pipelines/" + strconv.FormatInt(pipelineID, 10) + "/retry"
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{}, &res)
	return res, err
}

// CancelGitLabPipeline cancels a running pipeline via POST /api/v1/gitlab/pipelines/{id}/cancel.
func (c *Client) CancelGitLabPipeline(ctx context.Context, pipelineID int64, params GitLabQueryParams) (map[string]any, error) {
	pathStr := "/api/v1/gitlab/pipelines/" + strconv.FormatInt(pipelineID, 10) + "/cancel"
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{}, &res)
	return res, err
}

// GetGitLabJobTrace fetches job execution logs via GET /api/v1/gitlab/jobs/{id}/trace.
func (c *Client) GetGitLabJobTrace(ctx context.Context, jobID int64, tailLines int, params GitLabQueryParams) (GitLabJobTraceResponse, error) {
	q, _ := url.ParseQuery(encodeGitLabQuery(params))
	if tailLines > 0 {
		q.Set("tail", strconv.Itoa(tailLines))
	}
	pathStr := "/api/v1/gitlab/jobs/" + strconv.FormatInt(jobID, 10) + "/trace"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res GitLabJobTraceResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// RetryGitLabJob retries a single job via POST /api/v1/gitlab/jobs/{id}/retry.
func (c *Client) RetryGitLabJob(ctx context.Context, jobID int64, params GitLabQueryParams) (map[string]any, error) {
	pathStr := "/api/v1/gitlab/jobs/" + strconv.FormatInt(jobID, 10) + "/retry"
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{}, &res)
	return res, err
}

// PlayGitLabJob triggers a manual job via POST /api/v1/gitlab/jobs/{id}/play.
func (c *Client) PlayGitLabJob(ctx context.Context, jobID int64, params GitLabQueryParams) (GitLabJobSummary, error) {
	pathStr := "/api/v1/gitlab/jobs/" + strconv.FormatInt(jobID, 10) + "/play"
	if enc := encodeGitLabQuery(params); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		Job GitLabJobSummary `json:"job"`
	}
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{}, &res)
	return res.Job, err
}

// ListGitLabWatches lists active and optionally recent pipeline watches via GET /api/v1/gitlab/watch.
func (c *Client) ListGitLabWatches(ctx context.Context, filter GitLabWatchFilterParams) (GitLabWatchListResponse, error) {
	q := url.Values{}
	if filter.Workspace != "" {
		q.Set("workspace", filter.Workspace)
	}
	if filter.ConnectionID != "" {
		q.Set("connection_id", filter.ConnectionID)
	}
	if filter.SessionID != "" {
		q.Set("session_id", filter.SessionID)
	}
	if filter.AgentID != "" {
		q.Set("agent_id", filter.AgentID)
	}
	if filter.PipelineID > 0 {
		q.Set("pipeline_id", strconv.FormatInt(filter.PipelineID, 10))
	}
	if filter.IncludeCompleted {
		q.Set("include_completed", "true")
	}
	pathStr := "/api/v1/gitlab/watch"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res GitLabWatchListResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// StartGitLabWatch registers background completion/failure watching for a pipeline via POST /api/v1/gitlab/watch.
func (c *Client) StartGitLabWatch(ctx context.Context, req StartGitLabWatchRequest) (GitLabWatchStartResponse, error) {
	var res GitLabWatchStartResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/gitlab/watch", req, &res)
	return res, err
}

// CancelGitLabWatch cancels an active pipeline watch via DELETE /api/v1/gitlab/watch/{id}.
func (c *Client) CancelGitLabWatch(ctx context.Context, watchID string) (GitLabPipelineWatch, error) {
	var res struct {
		OK    bool                `json:"ok"`
		Watch GitLabPipelineWatch `json:"watch"`
	}
	err := c.doJSON(ctx, http.MethodDelete, "/api/v1/gitlab/watch/"+url.PathEscape(watchID), nil, &res)
	return res.Watch, err
}

// --- Web Sentinel API Methods (/api/v1/ext/web-sentinel/*) ---

// GetWebSentinelOverview fetches extension status, open browser tabs, stats, and recent diffs via GET /api/v1/ext/web-sentinel/overview.
func (c *Client) GetWebSentinelOverview(ctx context.Context) (WebSentinelOverview, error) {
	var res WebSentinelOverview
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/web-sentinel/overview", nil, &res)
	return res, err
}

// ListWebSentinelEvents fetches recent page diffs/events via GET /api/v1/ext/web-sentinel/events?limit=...
func (c *Client) ListWebSentinelEvents(ctx context.Context, limit int) ([]WebSentinelEvent, error) {
	pathStr := "/api/v1/ext/web-sentinel/events"
	if limit > 0 {
		pathStr += "?limit=" + strconv.Itoa(limit)
	}
	var res struct {
		Items []WebSentinelEvent `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// ClearWebSentinelEvents clears event history via DELETE /api/v1/ext/web-sentinel/events.
func (c *Client) ClearWebSentinelEvents(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/ext/web-sentinel/events", nil, nil)
}

// ListWebSentinelSeries fetches tracked price/metric trend series via GET /api/v1/ext/web-sentinel/series.
func (c *Client) ListWebSentinelSeries(ctx context.Context) ([]WebSentinelTrackedSeries, error) {
	var res struct {
		Items []WebSentinelTrackedSeries `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/ext/web-sentinel/series", nil, &res)
	return res.Items, err
}

// DeleteWebSentinelSeries deletes one price/metric trend series via DELETE /api/v1/ext/web-sentinel/series/{key}.
func (c *Client) DeleteWebSentinelSeries(ctx context.Context, key string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/ext/web-sentinel/series/"+url.PathEscape(key), nil, nil)
}

// EnsureWebSentinelToken ensures or returns the browser extension pairing token via POST /api/v1/ext/web-sentinel/token/ensure.
func (c *Client) EnsureWebSentinelToken(ctx context.Context) (string, string, error) {
	var res struct {
		Token   string `json:"token"`
		Preview string `json:"preview"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/ext/web-sentinel/token/ensure", map[string]any{}, &res)
	return res.Token, res.Preview, err
}

// WebSentinelExtensionZipURL returns the download URL for the Web Sentinel browser extension archive.
func (c *Client) WebSentinelExtensionZipURL() string {
	return c.ResolveURL("/api/v1/ext/web-sentinel/extension.zip")
}

// WebSentinelOAFormField mirrors FormFieldSpec on Web Sentinel OA PreFlight items.
type WebSentinelOAFormField struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Kind         string   `json:"kind,omitempty"`
	Options      []string `json:"options,omitempty"`
	CurrentValue string   `json:"current_value,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
}

// WebSentinelOAFormMeta carries form dropdown definitions & AI draft values for one OA PreFlight item.
type WebSentinelOAFormMeta struct {
	ID              string                   `json:"id"`
	Source          string                   `json:"source,omitempty"`
	ConnectorID     string                   `json:"connector_id,omitempty"`
	FormFields      []WebSentinelOAFormField `json:"form_fields,omitempty"`
	DraftFormValues map[string]string        `json:"draft_form_values,omitempty"`
}

func isWebSentinelPreFlightSource(source, connectorID string) bool {
	s := strings.TrimSpace(source)
	c := strings.TrimSpace(connectorID)
	return s == "oa_sentinel" || s == "web_sentinel" || c == "web-sentinel" || c == "web_sentinel"
}

// ListWebSentinelPendingOA fetches pending OA/Web Sentinel decision tickets via GET /api/v1/noosphere/preflight?status=pending.
func (c *Client) ListWebSentinelPendingOA(ctx context.Context, limit int) ([]NoospherePreFlightPack, error) {
	resp, err := c.ListNoospherePreFlights(ctx, "", "pending", limit)
	if err != nil {
		return nil, err
	}
	out := make([]NoospherePreFlightPack, 0, len(resp.Items))
	for _, p := range resp.Items {
		if isWebSentinelPreFlightSource(p.Source, p.ConnectorID) {
			out = append(out, p)
		}
	}
	return out, nil
}

// ListWebSentinelOAFormMeta fetches pending Web Sentinel OA form field definitions via GET /api/v1/noosphere/preflight?status=pending.
func (c *Client) ListWebSentinelOAFormMeta(ctx context.Context, limit int) ([]WebSentinelOAFormMeta, error) {
	q := url.Values{}
	q.Set("status", "pending")
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var payload struct {
		Items []WebSentinelOAFormMeta `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/preflight?"+q.Encode(), nil, &payload); err != nil {
		return nil, err
	}
	out := make([]WebSentinelOAFormMeta, 0, len(payload.Items))
	for _, it := range payload.Items {
		if isWebSentinelPreFlightSource(it.Source, it.ConnectorID) {
			out = append(out, it)
		}
	}
	return out, nil
}

// ActOnWebSentinelOA approves or rejects a pending Web Sentinel OA decision ticket via POST /api/v1/noosphere/preflight/{id}/act.
func (c *Client) ActOnWebSentinelOA(ctx context.Context, preflightID, action, optionID, userInput, reason string) (NoospherePreFlightPack, error) {
	return c.ActOnNoospherePreFlight(ctx, preflightID, NoospherePreFlightActRequest{
		Action:     action,
		OptionID:   optionID,
		UserInput:  userInput,
		UserReason: reason,
	})
}

// --- DBX Viewer & Exec API Methods (/api/v1/plugins/dbx*) ---

// GetDBXStatus checks DBX upstream health via GET /api/v1/plugins/dbx-status.
func (c *Client) GetDBXStatus(ctx context.Context) (DBXStatus, error) {
	var res DBXStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-status", nil, &res)
	return res, err
}

// DBXViewerURL returns the proxied DBX web workbench URL (/api/v1/plugins/dbx/).
func (c *Client) DBXViewerURL() string {
	return c.ResolveURL("/api/v1/plugins/dbx/")
}

// ListDBXConnections lists database connections via GET /api/v1/plugins/dbx-exec/connections.
func (c *Client) ListDBXConnections(ctx context.Context) ([]DBXConnection, error) {
	var res struct {
		Connections []DBXConnection `json:"connections"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-exec/connections", nil, &res)
	return res.Connections, err
}

// ListDBXDatabases lists databases on a connection via GET /api/v1/plugins/dbx-exec/databases?connection_id=...
func (c *Client) ListDBXDatabases(ctx context.Context, connectionID string) ([]string, error) {
	var res struct {
		Databases []string `json:"databases"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-exec/databases?connection_id="+url.QueryEscape(connectionID), nil, &res)
	return res.Databases, err
}

// ListDBXSchemas lists schemas on a connection/database via GET /api/v1/plugins/dbx-exec/schemas.
func (c *Client) ListDBXSchemas(ctx context.Context, connectionID, database string) ([]string, error) {
	q := url.Values{}
	q.Set("connection_id", connectionID)
	if database != "" {
		q.Set("database", database)
	}
	var res struct {
		Schemas []string `json:"schemas"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-exec/schemas?"+q.Encode(), nil, &res)
	return res.Schemas, err
}

// ExecDBXQuery executes a SQL query via POST /api/v1/plugins/dbx-exec/query.
func (c *Client) ExecDBXQuery(ctx context.Context, req DBXQueryRequest) (DBXQueryResult, error) {
	var res DBXQueryResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/plugins/dbx-exec/query", req, &res)
	return res, err
}

// CancelDBXQuery cancels a running SQL query via POST /api/v1/plugins/dbx-exec/cancel.
func (c *Client) CancelDBXQuery(ctx context.Context, queryID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/plugins/dbx-exec/cancel", map[string]any{"query_id": queryID}, nil)
}

// ListDBXBindings fetches project-database bindings via GET /api/v1/plugins/dbx-exec/bindings.
func (c *Client) ListDBXBindings(ctx context.Context) ([]map[string]any, error) {
	var res struct {
		Bindings []map[string]any `json:"bindings"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/plugins/dbx-exec/bindings", nil, &res)
	return res.Bindings, err
}
