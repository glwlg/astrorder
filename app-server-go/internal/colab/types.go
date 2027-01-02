package colab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	// PluginID is the canonical extension ID for the builtin Google Colab compute plugin.
	PluginID = "colab-compute"
	// PanelID is the Sidecar panel ID contributed by this plugin.
	PanelID = "colab-panel"
	// MediaType is the virtual artifact media type used for the Colab Sidecar panel.
	MediaType = "application/x-colab-compute"
	// PagePath is the sidebar route for the Colab compute workbench page.
	PagePath = "/colab-compute"

	// SignalKindComputeAlerts is emitted to Astrorder's failure/diagnostic feed on guard triggers or job errors.
	SignalKindComputeAlerts = "workspace.failure_signals"

	prefColabStateKey = "ext:colab-compute:state"

	defaultColabDomain    = "https://colab.research.google.com"
	defaultColabPAAPI     = "https://colab.pa.googleapis.com"
	defaultColabPublicAPI = "https://colaboratory.googleapis.com"
	defaultOAuthAuthURI   = "https://accounts.google.com/o/oauth2/auth"
	defaultOAuthTokenURI  = "https://oauth2.googleapis.com/token"
	defaultUserInfoURI    = "https://www.googleapis.com/oauth2/v2/userinfo"
	defaultDriveCacheDir  = "/MyDrive/astrorder-models"

	maxJSONBodySize    = 2 << 20  // 2 MiB
	maxJobLogLines     = 200
	maxPersistedJobs   = 40
	maxArtifactBytes   = 512 << 20 // 512 MiB cap when pulling videos/weights back to workspace
	defaultBaseBackoff = 30        // seconds
	defaultMaxBackoff  = 300       // seconds
	defaultMaxWaitMin  = 0         // 0 = unlimited patient queueing across days until acquired or canceled
	defaultIdleMin     = 0         // 0 = disabled by default (keep-alive only; never kill active Bot/Agent GPUs)
)

var (
	ErrNotFound      = errors.New("not found")
	ErrInvalid       = errors.New("invalid input")
	ErrConflict      = errors.New("conflict")
	ErrUnauthorized  = errors.New("google colab account is not authorized")
	ErrDisabled      = errors.New("colab-compute plugin is disabled")
	ErrQuotaBlocked  = errors.New("google colab quota or accelerator entitlement blocked")
	ErrCapacityLimit = errors.New("google colab gpu capacity temporarily unavailable")
)

// ErrorCategory classifies Colab control-plane failures so the scheduler can decide
// between gentle backoff/fallback vs immediate circuit-breaking.
type ErrorCategory string

const (
	ErrCategoryNone               ErrorCategory = ""
	ErrCategoryCapacity           ErrorCategory = "capacity_unavailable"
	ErrCategoryAuth               ErrorCategory = "auth_expired"
	ErrCategoryQuotaOrEntitlement ErrorCategory = "quota_or_entitlement"
	ErrCategoryTransient          ErrorCategory = "transient_network"
	ErrCategoryUnknown            ErrorCategory = "unknown"
)

// APIError is a structured error returned by Colab control-plane HTTP calls.
type APIError struct {
	Endpoint   string
	StatusCode int
	Category   ErrorCategory
	Message    string
	RawBody    string
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return fmt.Sprintf("colab api (%d %s): %s", e.StatusCode, e.Category, e.Message)
	}
	return fmt.Sprintf("colab api (%d %s) on %s", e.StatusCode, e.Category, e.Endpoint)
}

func (e *APIError) Is(target error) bool {
	if e == nil {
		return false
	}
	switch target {
	case ErrUnauthorized:
		return e.Category == ErrCategoryAuth
	case ErrQuotaBlocked:
		return e.Category == ErrCategoryQuotaOrEntitlement
	case ErrCapacityLimit:
		return e.Category == ErrCategoryCapacity
	default:
		return false
	}
}

// BrowserAuthorizer authorizes browser HTTP requests.
type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// SessionNotifier wakes or delivers a status/artifact update to an Agent session.
type SessionNotifier interface {
	Send(ctx context.Context, sessionKey, text string) error
}

// SessionNotifierFunc adapts a plain function to SessionNotifier.
type SessionNotifierFunc func(ctx context.Context, sessionKey, text string) error

func (f SessionNotifierFunc) Send(ctx context.Context, sessionKey, text string) error {
	if f == nil {
		return nil
	}
	return f(ctx, sessionKey, text)
}

// BotOption is a lightweight summary of an Astrorder specialist Bot selectable for Colab GPU handoff.
type BotOption struct {
	ID             string   `json:"id"`
	Slug           string   `json:"slug"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Icon           string   `json:"icon,omitempty"`
	Workspace      string   `json:"workspace,omitempty"`
	ConnectionID   string   `json:"connection_id,omitempty"`
	DefaultAgentID string   `json:"default_agent_id,omitempty"`
	DefaultModel   string   `json:"default_model,omitempty"`
	Tags           []string `json:"tags,omitempty"`
}

// BotDispatchRequest dispatches an acquired Colab GPU runtime + task brief to a specialist Bot.
type BotDispatchRequest struct {
	Bot                string
	Title              string
	Prompt             string
	OperationID        string
	CallerSessionKey   string
	CallerWorkspace    string
	CallerConnectionID string
}

// BotDispatchResult records the Bot session spawned to take over the acquired Colab GPU.
type BotDispatchResult struct {
	BotID        string
	BotName      string
	BotJobID     string
	SessionID    string
	AgentID      string
	SessionKey   string
	Workspace    string
	ConnectionID string
}

// BotDispatcher integrates colab-compute with Astrorder's native specialist Bots service.
type BotDispatcher interface {
	ListBots(ctx context.Context) ([]BotOption, error)
	DispatchBot(ctx context.Context, req BotDispatchRequest) (*BotDispatchResult, error)
}

// EventPublisher broadcasts canonical Astrorder notifications (notification.created)
// to the Dynamic Island, native desktop alerts, Web Push, and in-app toasts.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

// Options configures the builtin Google Colab compute service.
type Options struct {
	Store           *store.Store
	Authorizer      BrowserAuthorizer
	IsEnabled       func(context.Context) bool
	Resolver        *targetfs.Resolver
	HTTPClient      *http.Client
	SessionNotifier SessionNotifier
	BotDispatcher   BotDispatcher
	EventPublisher  EventPublisher
	Context         context.Context

	// Optional endpoint overrides (primarily for unit tests).
	ColabDomain    string
	ColabPAAPI     string
	ColabPublicAPI string
	OAuthTokenURI  string
	UserInfoURI    string

	// Optional fast timing overrides for deterministic unit tests.
	KeepAliveInterval       time.Duration
	KernelHeartbeatInterval time.Duration
	IdleCheckInterval       time.Duration
	MinBackoff              time.Duration
	DriveAuthPollInterval   time.Duration
}

// AcceleratorSpec describes one official Colab hardware option and its community reference cost.
type AcceleratorSpec struct {
	ID              string  `json:"id"`
	Label           string  `json:"label"`
	Variant         string  `json:"variant"` // GPU | TPU | DEFAULT
	VRAMLabel       string  `json:"vram_label"`
	ApproxCUPerHour float64 `json:"approx_cu_per_hour"`
	RateMeasured    bool    `json:"rate_measured,omitempty"`
	RecommendedFor  string  `json:"recommended_for"`
	HighMemOnly     bool    `json:"high_mem_only"`
	Scarcity        string  `json:"scarcity"` // extreme | high | medium | low
	ScarcityLabel   string  `json:"scarcity_label"`
	Eligible        *bool   `json:"eligible,omitempty"`
}

// CatalogAccelerators returns the official Colab hardware catalog in recommended priority order.
// Baseline rates reflect 2025/2026 Colab measurements and are automatically calibrated per-account
// from Google Colab's live /tun/m/ccu-info consumptionRateHourly whenever each GPU is used.
func CatalogAccelerators() []AcceleratorSpec {
	return []AcceleratorSpec{
		{
			ID:              "G4",
			Label:           "G4 (RTX PRO 6000 Blackwell)",
			Variant:         "GPU",
			VRAMLabel:       "96 GB",
			ApproxCUPerHour: 11.20,
			RecommendedFor:  "视频生成 / 大模型推荐",
			HighMemOnly:     true,
			Scarcity:        "high",
			ScarcityLabel:   "紧俏",
		},
		{
			ID:              "H100",
			Label:           "H100 (Hopper)",
			Variant:         "GPU",
			VRAMLabel:       "80 GB",
			ApproxCUPerHour: 18.05,
			RecommendedFor:  "重度训练 / 极速推理",
			HighMemOnly:     true,
			Scarcity:        "extreme",
			ScarcityLabel:   "极难抢",
		},
		{
			ID:              "A100",
			Label:           "A100 (Ampere)",
			Variant:         "GPU",
			VRAMLabel:       "40/80 GB",
			ApproxCUPerHour: 10.99,
			RecommendedFor:  "通用大模型",
			HighMemOnly:     false,
			Scarcity:        "medium",
			ScarcityLabel:   "较紧",
		},
		{
			ID:              "L4",
			Label:           "L4 (Ada Lovelace)",
			Variant:         "GPU",
			VRAMLabel:       "24 GB",
			ApproxCUPerHour: 4.82,
			RecommendedFor:  "小模型 / LoRA 推荐",
			HighMemOnly:     true,
			Scarcity:        "low",
			ScarcityLabel:   "充裕",
		},
		{
			ID:              "T4",
			Label:           "T4 (Turing)",
			Variant:         "GPU",
			VRAMLabel:       "16 GB",
			ApproxCUPerHour: 1.96,
			RecommendedFor:  "轻量推理 / 调试",
			HighMemOnly:     false,
			Scarcity:        "low",
			ScarcityLabel:   "充裕",
		},
		{
			ID:              "V5E1",
			Label:           "TPU v5e-1",
			Variant:         "TPU",
			VRAMLabel:       "16 GB HBM",
			ApproxCUPerHour: 3.50,
			RecommendedFor:  "JAX / TPU 推理",
			HighMemOnly:     true,
			Scarcity:        "medium",
			ScarcityLabel:   "一般",
		},
		{
			ID:              "V6E1",
			Label:           "TPU v6e-1",
			Variant:         "TPU",
			VRAMLabel:       "32 GB HBM",
			ApproxCUPerHour: 6.00,
			RecommendedFor:  "JAX / TPU 训练",
			HighMemOnly:     true,
			Scarcity:        "high",
			ScarcityLabel:   "较紧",
		},
	}
}

// LookupAccelerator resolves an accelerator name (case-insensitive) to its canonical spec.
func LookupAccelerator(raw string) (AcceleratorSpec, bool) {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" || upper == "CPU" || upper == "NONE" {
		return AcceleratorSpec{
			ID:              "NONE",
			Label:           "CPU Runtime",
			Variant:         "DEFAULT",
			VRAMLabel:       "CPU",
			ApproxCUPerHour: 0.08,
			RecommendedFor:  "数据预处理 / 调试",
			Scarcity:        "low",
			ScarcityLabel:   "充裕",
		}, true
	}
	for _, spec := range CatalogAccelerators() {
		if spec.ID == upper {
			return spec, true
		}
	}
	return AcceleratorSpec{}, false
}

// Settings holds persisted user preferences for the Colab Compute plugin.
type Settings struct {
	DefaultGPUPriority   []string `json:"default_gpu_priority"`
	DefaultHighMem       bool     `json:"default_high_mem"`
	DriveCacheDir        string   `json:"drive_cache_dir"`
	BaseBackoffSec       int      `json:"base_backoff_sec"`
	MaxBackoffSec        int      `json:"max_backoff_sec"`
	MaxWaitMinutes       int      `json:"max_wait_minutes"`
	IdleReleaseMinutes   int      `json:"idle_release_minutes"`
	OffPeakOnly          bool     `json:"off_peak_only"`
	OffPeakStartHour     int      `json:"off_peak_start_hour"`
	OffPeakEndHour       int      `json:"off_peak_end_hour"`
	AutoStopOnComplete   bool     `json:"auto_stop_on_complete"`
	NotifySessionOnEvent bool     `json:"notify_session_on_event"`
	ProxyURL             string   `json:"proxy_url,omitempty"`
}

func DefaultSettings() Settings {
	return Settings{
		DefaultGPUPriority:   []string{"G4", "H100", "A100"},
		DefaultHighMem:       true,
		DriveCacheDir:        defaultDriveCacheDir,
		BaseBackoffSec:       defaultBaseBackoff,
		MaxBackoffSec:        defaultMaxBackoff,
		MaxWaitMinutes:       defaultMaxWaitMin,
		IdleReleaseMinutes:   defaultIdleMin,
		OffPeakOnly:          false,
		OffPeakStartHour:     8,
		OffPeakEndHour:       20,
		AutoStopOnComplete:   false,
		NotifySessionOnEvent: true,
	}
}

func (s *Settings) Normalize() {
	def := DefaultSettings()
	if len(s.DefaultGPUPriority) == 0 {
		s.DefaultGPUPriority = def.DefaultGPUPriority
	} else {
		clean := make([]string, 0, len(s.DefaultGPUPriority))
		seen := map[string]struct{}{}
		for _, g := range s.DefaultGPUPriority {
			if spec, ok := LookupAccelerator(g); ok {
				if _, dup := seen[spec.ID]; !dup {
					seen[spec.ID] = struct{}{}
					clean = append(clean, spec.ID)
				}
			}
		}
		if len(clean) == 0 {
			clean = def.DefaultGPUPriority
		}
		s.DefaultGPUPriority = clean
	}
	s.DriveCacheDir = strings.TrimSpace(s.DriveCacheDir)
	if s.DriveCacheDir == "" {
		s.DriveCacheDir = def.DriveCacheDir
	}
	if s.BaseBackoffSec < 15 {
		s.BaseBackoffSec = def.BaseBackoffSec
	}
	if s.BaseBackoffSec > 300 {
		s.BaseBackoffSec = 300
	}
	if s.MaxBackoffSec < s.BaseBackoffSec {
		s.MaxBackoffSec = max(def.MaxBackoffSec, s.BaseBackoffSec)
	}
	if s.MaxBackoffSec > 3600 {
		s.MaxBackoffSec = 3600
	}
	if s.MaxWaitMinutes < 0 {
		s.MaxWaitMinutes = 0
	}
	if s.MaxWaitMinutes > 43200 {
		s.MaxWaitMinutes = 43200
	}
	if s.IdleReleaseMinutes < 0 {
		s.IdleReleaseMinutes = 0
	}
	if s.IdleReleaseMinutes > 360 {
		s.IdleReleaseMinutes = 360
	}
	if s.OffPeakStartHour < 0 || s.OffPeakStartHour > 23 {
		s.OffPeakStartHour = def.OffPeakStartHour
	}
	if s.OffPeakEndHour < 0 || s.OffPeakEndHour > 23 {
		s.OffPeakEndHour = def.OffPeakEndHour
	}
	s.ProxyURL = strings.TrimSpace(s.ProxyURL)
}

// AccountStatus summarizes the authenticated Google Colab account without exposing tokens.
type AccountStatus struct {
	Connected          bool   `json:"connected"`
	Email              string `json:"email,omitempty"`
	MaskedEmail        string `json:"masked_email,omitempty"`
	SubscriptionTier   string `json:"subscription_tier,omitempty"`
	ConnectedAt        string `json:"connected_at,omitempty"`
	LastVerifiedAt     string `json:"last_verified_at,omitempty"`
	LastError          string `json:"last_error,omitempty"`
	DriveVerifiedAt    string `json:"drive_verified_at,omitempty"`
	DriveVerifiedEmail string `json:"drive_verified_email,omitempty"`
	DriveCachePath     string `json:"drive_cache_path,omitempty"`
}

// PreauthDriveRequest configures a one-click Google Drive mount pre-authorization check.
type PreauthDriveRequest struct {
	DriveCacheDir string `json:"drive_cache_dir,omitempty"`
	Endpoint      string `json:"endpoint,omitempty"`
	ForceNewCPU   bool   `json:"force_new_cpu,omitempty"`
}

// DrivePreauthStatus tracks an in-flight or most recent Google Drive pre-authorization run.
type DrivePreauthStatus struct {
	ID             string  `json:"id,omitempty"`
	State          string  `json:"state"` // idle | allocating | mounting | waiting_consent | releasing | completed | failed | canceled
	StageLabel     string  `json:"stage_label,omitempty"`
	Endpoint       string  `json:"endpoint,omitempty"`
	Accelerator    string  `json:"accelerator,omitempty"`
	ReusedRuntime  bool    `json:"reused_runtime,omitempty"`
	AutoReleased   bool    `json:"auto_released,omitempty"`
	DriveAuthURL   string  `json:"drive_auth_url,omitempty"`
	DriveCachePath string  `json:"drive_cache_path,omitempty"`
	TotalSizeGB    float64 `json:"total_size_gb,omitempty"`
	Error          string  `json:"error,omitempty"`
	StartedAt      string  `json:"started_at,omitempty"`
	CompletedAt    string  `json:"completed_at,omitempty"`
	UpdatedAt      string  `json:"updated_at,omitempty"`
}

// QuotaInfo represents live compute-unit balance and burn telemetry from Google Colab.
type QuotaInfo struct {
	CurrentBalance        float64  `json:"current_balance"`
	ConsumptionRateHourly float64  `json:"consumption_rate_hourly"`
	AssignmentsCount      int      `json:"assignments_count"`
	SubscriptionTier      string   `json:"subscription_tier,omitempty"`
	EligibleGPUs          []string `json:"eligible_gpus,omitempty"`
	IneligibleGPUs        []string `json:"ineligible_gpus,omitempty"`
	EstimatedHoursLeft    float64  `json:"estimated_hours_left,omitempty"`
	FetchedAt             string   `json:"fetched_at,omitempty"`
	Source                string   `json:"source,omitempty"`
	Error                 string   `json:"error,omitempty"`
}

// GPUTelemetry captures a snapshot of GPU memory & utilization from nvidia-smi.
type GPUTelemetry struct {
	GPUName     string  `json:"gpu_name,omitempty"`
	VRAMUsedMB  float64 `json:"vram_used_mb,omitempty"`
	VRAMTotalMB float64 `json:"vram_total_mb,omitempty"`
	VRAMPercent float64 `json:"vram_percent,omitempty"`
	GPUUtilPct  float64 `json:"gpu_util_pct,omitempty"`
	CapturedAt  string  `json:"captured_at,omitempty"`
}

// RuntimeProxyInfo holds the backend proxy endpoint and short-lived token (token never returned to UI).
type RuntimeProxyInfo struct {
	Token                string `json:"token"`
	TokenExpiresInSecond int    `json:"tokenExpiresInSeconds"`
	URL                  string `json:"url"`
}

// DriveModelEntry summarizes one cached model directory persisted on Google Drive.
type DriveModelEntry struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	SizeGB float64 `json:"size_gb"`
}

// RuntimeInstance represents an active Google Colab runtime managed or discovered by Astrorder.
type RuntimeInstance struct {
	Endpoint           string            `json:"endpoint"`
	Name               string            `json:"name,omitempty"`
	Accelerator        string            `json:"accelerator"`
	Variant            string            `json:"variant"`
	MachineShape       string            `json:"machine_shape"`
	ProxyURL           string            `json:"proxy_url,omitempty"`
	TokenExpiresAt     string            `json:"token_expires_at,omitempty"`
	ColabWebURL        string            `json:"colab_web_url,omitempty"`
	KernelID           string            `json:"kernel_id,omitempty"`
	BoundJobID         string            `json:"bound_job_id,omitempty"`
	BoundJobTitle      string            `json:"bound_job_title,omitempty"`
	BoundBotName       string            `json:"bound_bot_name,omitempty"`
	BoundSessionID     string            `json:"bound_session_id,omitempty"`
	BoundAgentID       string            `json:"bound_agent_id,omitempty"`
	ApproxCUPerHour    float64           `json:"approx_cu_per_hour,omitempty"`
	RateMeasured       bool              `json:"rate_measured,omitempty"`
	IdleReleaseMinutes int               `json:"idle_release_minutes"`
	AutoGuardEnabled   bool              `json:"auto_guard_enabled"`
	RelayProtected     bool              `json:"relay_protected"`
	RelayCount         int               `json:"relay_count,omitempty"`
	DriveMounted       bool              `json:"drive_mounted"`
	DriveMountPath     string            `json:"drive_mount_path,omitempty"`
	DriveCachePath     string            `json:"drive_cache_path,omitempty"`
	DriveCacheSizeGB   float64           `json:"drive_cache_size_gb,omitempty"`
	DriveCachedModels  []DriveModelEntry `json:"drive_cached_models,omitempty"`
	DriveAuthURL       string            `json:"drive_auth_url,omitempty"`
	DriveError         string            `json:"drive_error,omitempty"`
	CreatedAt             string            `json:"created_at,omitempty"`
	LastKeepAliveAt       string            `json:"last_keepalive_at,omitempty"`
	LastKernelHeartbeatAt string            `json:"last_kernel_heartbeat_at,omitempty"`
	LastKeepAliveError    string            `json:"last_keepalive_error,omitempty"`
	KeepAliveCount        int               `json:"keepalive_count,omitempty"`
	LastActiveAt          string            `json:"last_active_at,omitempty"`
	Telemetry          *GPUTelemetry     `json:"telemetry,omitempty"`

	// Internal-only fields (never serialized to browser JSON).
	proxyToken string
}

// JobState describes the lifecycle state of a Colab acquisition / execution job.
type JobState string

const (
	JobStateQueued        JobState = "queued"
	JobStateAcquiring     JobState = "acquiring"
	JobStateRunning       JobState = "running"
	JobStateSyncing       JobState = "syncing"
	JobStateCompleted     JobState = "completed"
	JobStateFailed        JobState = "failed"
	JobStateCanceled      JobState = "canceled"
	JobStateCircuitBroken JobState = "circuit_broken"
)

func (s JobState) IsTerminal() bool {
	switch s {
	case JobStateCompleted, JobStateFailed, JobStateCanceled, JobStateCircuitBroken:
		return true
	default:
		return false
	}
}

// LogLine is one timestamped execution or scheduler telemetry line.
type LogLine struct {
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"` // info | ok | warn | error | stdout | stderr
	Text      string `json:"text"`
}

// SyncedArtifact records one remote output file pulled back into the Astrorder workspace.
type SyncedArtifact struct {
	RemotePath    string `json:"remote_path"`
	WorkspacePath string `json:"workspace_path"`
	SizeBytes     int64  `json:"size_bytes"`
	MediaType     string `json:"media_type,omitempty"`
	SyncedAt      string `json:"synced_at"`
}

// ComputeJob represents a queued GPU acquisition + optional script execution + artifact sync job.
type ComputeJob struct {
	ID                  string           `json:"id"`
	Title               string           `json:"title"`
	Mode                string           `json:"mode"`     // agent_managed | script | interactive
	Template            string           `json:"template"` // minimax_h3 | small_model | custom
	State               JobState         `json:"state"`
	GPUPriority         []string         `json:"gpu_priority"`
	ActivePriorityIndex int              `json:"active_priority_index"`
	HighMem             bool             `json:"high_mem"`
	MountDrive          bool             `json:"mount_drive"`
	DriveCacheDir       string           `json:"drive_cache_dir,omitempty"`
	DriveMounted        bool             `json:"drive_mounted"`
	DriveAuthURL        string           `json:"drive_auth_url,omitempty"`
	Prompt              string           `json:"prompt,omitempty"`
	Script              string           `json:"script,omitempty"`
	ArtifactPaths       []string         `json:"artifact_paths,omitempty"`
	OutputDir           string           `json:"output_dir,omitempty"`
	SyncedArtifacts     []SyncedArtifact `json:"synced_artifacts,omitempty"`
	Workspace           string           `json:"workspace,omitempty"`
	ConnectionID        string           `json:"connection_id,omitempty"`
	TargetBotID         string           `json:"target_bot_id,omitempty"`
	TargetBotName       string           `json:"target_bot_name,omitempty"`
	DispatchedBotJobID  string           `json:"dispatched_bot_job_id,omitempty"`
	DispatchedSessionID string           `json:"dispatched_session_id,omitempty"`
	DispatchedAgentID   string           `json:"dispatched_agent_id,omitempty"`
	AgentID             string           `json:"agent_id,omitempty"`
	SessionID           string           `json:"session_id,omitempty"`
	SessionKey          string           `json:"session_key,omitempty"`
	Endpoint            string           `json:"endpoint,omitempty"`
	ReusedEndpoint      string           `json:"reused_endpoint,omitempty"`
	AssignedGPU         string           `json:"assigned_gpu,omitempty"`
	AttemptCount        int              `json:"attempt_count"`
	BackoffSec          int              `json:"backoff_sec,omitempty"`
	NextRetryAt         string           `json:"next_retry_at,omitempty"`
	MaxWaitMinutes      int              `json:"max_wait_minutes"`
	OffPeakOnly         bool             `json:"off_peak_only"`
	AutoStopOnComplete  bool             `json:"auto_stop_on_complete"`
	RelayProtected      bool             `json:"relay_protected,omitempty"`
	IdleReleaseMinutes  int              `json:"idle_release_minutes"`
	NotifySession       bool             `json:"notify_session"`
	ProgressPct         int              `json:"progress_pct"`
	StageLabel          string           `json:"stage_label,omitempty"`
	EstimatedCU         float64          `json:"estimated_cu,omitempty"`
	LastError           string           `json:"last_error,omitempty"`
	ErrorCategory       ErrorCategory    `json:"error_category,omitempty"`
	Logs                []LogLine        `json:"logs,omitempty"`
	CreatedAt           string           `json:"created_at"`
	StartedAt           string           `json:"started_at,omitempty"`
	CompletedAt         string           `json:"completed_at,omitempty"`
	UpdatedAt           string           `json:"updated_at"`
}

// CreateJobRequest creates a new GPU acquisition / execution job.
type CreateJobRequest struct {
	Title              string   `json:"title,omitempty"`
	Mode               string   `json:"mode,omitempty"`     // agent_managed | script | interactive
	Template           string   `json:"template,omitempty"` // minimax_h3 | small_model | custom
	GPUPriority        []string `json:"gpu_priority,omitempty"`
	HighMem            *bool    `json:"high_mem,omitempty"`
	MountDrive         *bool    `json:"mount_drive,omitempty"`
	DriveCacheDir      string   `json:"drive_cache_dir,omitempty"`
	Prompt             string   `json:"prompt,omitempty"`
	Script             string   `json:"script,omitempty"`
	ArtifactPaths      []string `json:"artifact_paths,omitempty"`
	OutputDir          string   `json:"output_dir,omitempty"`
	Workspace          string   `json:"workspace,omitempty"`
	ConnectionID       string   `json:"connection_id,omitempty"`
	TargetBotID        string   `json:"target_bot_id,omitempty"`
	AgentID            string   `json:"agent_id,omitempty"`
	SessionID          string   `json:"session_id,omitempty"`
	SessionKey         string   `json:"session_key,omitempty"`
	MaxWaitMinutes     *int     `json:"max_wait_minutes,omitempty"`
	OffPeakOnly        *bool    `json:"off_peak_only,omitempty"`
	AutoStopOnComplete *bool    `json:"auto_stop_on_complete,omitempty"`
	RelayProtected     *bool    `json:"relay_protected,omitempty"`
	IdleReleaseMinutes *int     `json:"idle_release_minutes,omitempty"`
	NotifySession      *bool    `json:"notify_session,omitempty"`
}

// UpdateJobRequest modifies an active queued/acquiring Colab job in place without canceling it.
type UpdateJobRequest struct {
	Title              *string  `json:"title,omitempty"`
	GPUPriority        []string `json:"gpu_priority,omitempty"`
	HighMem            *bool    `json:"high_mem,omitempty"`
	MountDrive         *bool    `json:"mount_drive,omitempty"`
	MaxWaitMinutes     *int     `json:"max_wait_minutes,omitempty"`
	OffPeakOnly        *bool    `json:"off_peak_only,omitempty"`
	AutoStopOnComplete *bool    `json:"auto_stop_on_complete,omitempty"`
	RelayProtected     *bool    `json:"relay_protected,omitempty"`
	IdleReleaseMinutes *int     `json:"idle_release_minutes,omitempty"`
	Prompt             *string  `json:"prompt,omitempty"`
	ProbeNow           *bool    `json:"probe_now,omitempty"`
}

// HandoffRuntimeRequest hands an already-running Colab GPU runtime to another specialist Bot
// or existing Agent session without releasing or re-acquiring the GPU.
type HandoffRuntimeRequest struct {
	TargetBotID  string `json:"target_bot_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	SessionKey   string `json:"session_key,omitempty"`
	Title        string `json:"title,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	OutputDir    string `json:"output_dir,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
	ResetKernel  *bool  `json:"reset_kernel,omitempty"`
	KeepGPUAlive *bool  `json:"keep_gpu_alive,omitempty"`
}

// HandoffRuntimeResult summarizes the outcome of handing a live GPU to the next Bot/session.
type HandoffRuntimeResult struct {
	OK               bool            `json:"ok"`
	Runtime          RuntimeInstance `json:"runtime"`
	Job              ComputeJob      `json:"job"`
	PreviousJobID    string          `json:"previous_job_id,omitempty"`
	KernelReset      bool            `json:"kernel_reset"`
	KernelResetError string          `json:"kernel_reset_error,omitempty"`
}

// ExecRequest executes Python/shell code inside an active Colab runtime.
type ExecRequest struct {
	Code        string `json:"code"`
	TimeoutSec  int    `json:"timeout_sec,omitempty"`
	FreshKernel bool   `json:"fresh_kernel,omitempty"`
}

// ExecOutput represents one execution output event returned from a remote Jupyter kernel.
type ExecOutput struct {
	Type      string   `json:"type"` // stream | execute_result | display_data | error
	Name      string   `json:"name,omitempty"`
	Text      string   `json:"text,omitempty"`
	ErrorName string   `json:"ename,omitempty"`
	ErrorVal  string   `json:"evalue,omitempty"`
	Traceback []string `json:"traceback,omitempty"`
}

// ExecResponse is returned after executing code on a Colab runtime.
type ExecResponse struct {
	Endpoint   string       `json:"endpoint"`
	KernelID   string       `json:"kernel_id"`
	OK         bool         `json:"ok"`
	Stdout     string       `json:"stdout,omitempty"`
	Stderr     string       `json:"stderr,omitempty"`
	ErrorText  string       `json:"error_text,omitempty"`
	DurationMS int64        `json:"duration_ms"`
	Outputs    []ExecOutput `json:"outputs,omitempty"`
}

// ProbeReport is returned by POST /auth/test and validates live read-only access at 0 CU cost.
type ProbeReport struct {
	OK              bool              `json:"ok"`
	Email           string            `json:"email,omitempty"`
	MaskedEmail     string            `json:"masked_email,omitempty"`
	Quota           *QuotaInfo        `json:"quota,omitempty"`
	ActiveRuntimes  []RuntimeInstance `json:"active_runtimes"`
	PublicAPIOK     bool              `json:"public_api_ok"`
	PAUserInfoOK    bool              `json:"pa_user_info_ok"`
	TunnelAPIOK     bool              `json:"tunnel_api_ok"`
	Warnings        []string          `json:"warnings,omitempty"`
	CheckedAt       string            `json:"checked_at"`
	Message         string            `json:"message"`
}

// OverviewResponse is the single aggregated payload powering the Colab Compute UI.
type OverviewResponse struct {
	Account      AccountStatus       `json:"account"`
	Quota        *QuotaInfo          `json:"quota,omitempty"`
	Runtimes     []RuntimeInstance   `json:"runtimes"`
	Jobs         []ComputeJob        `json:"jobs"`
	Catalog      []AcceleratorSpec   `json:"catalog"`
	Settings     Settings            `json:"settings"`
	DrivePreauth *DrivePreauthStatus `json:"drive_preauth,omitempty"`
	AuthURL      string              `json:"auth_url"`
	ServerTime   string              `json:"server_time"`
	ActiveQueued int                 `json:"active_queued"`
	ActiveRun    int                 `json:"active_running"`
}
