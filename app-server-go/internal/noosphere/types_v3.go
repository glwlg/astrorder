package noosphere

const (
	PrefDecisions      = "noosphere:decisions"
	PrefPreFlightPacks = "noosphere:preflight_packs"
	PrefBriefings      = "noosphere:briefings"
	PrefCouncilRuns    = "noosphere:council_runs"
	PrefDreamRuns      = "noosphere:dream_runs"
	PrefLoopDismissals   = "noosphere:loop_dismissals"
	PrefLoopDispositions = "noosphere:loop_dispositions"
	PrefSchedule         = "noosphere:v3_schedule"

	maxDecisions      = 300
	maxPreFlightPacks = 120
	maxBriefings      = 30
	maxCouncilRuns    = 40
	maxDreamRuns      = 24
)

// ProactiveScheduleConfig configures V3/V4 autonomous proactive cycles (Nightly Dreamer, Battle Briefings & IM Push).
type ProactiveScheduleConfig struct {
	DreamHour       int    `json:"dream_hour"`       // 0..23, default 3
	DreamMinute     int    `json:"dream_minute"`     // 0..59, default 0
	MorningHour     int    `json:"morning_hour"`     // 0..23, default 8
	MorningMinute   int    `json:"morning_minute"`   // 0..59, default 45
	EveningHour     int    `json:"evening_hour"`     // 0..23, default 18
	EveningMinute   int    `json:"evening_minute"`   // 0..59, default 30
	EnableDreamer   bool   `json:"enable_dreamer"`   // default true
	EnableBriefings bool   `json:"enable_briefings"` // default true
	EnableSensory   bool   `json:"enable_sensory"`   // default true
	IMBridgeEnabled bool   `json:"im_bridge_enabled"`
	IMBridgeChannel string `json:"im_bridge_channel,omitempty"` // "" auto | wechat | dingtalk | telegram
	IMPushBriefings bool   `json:"im_push_briefings"`
	IMPushL3        bool   `json:"im_push_l3"`
}

func DefaultProactiveScheduleConfig() ProactiveScheduleConfig {
	return ProactiveScheduleConfig{
		DreamHour:       3,
		DreamMinute:     0,
		MorningHour:     8,
		MorningMinute:   45,
		EveningHour:     18,
		EveningMinute:   30,
		EnableDreamer:   true,
		EnableBriefings: true,
		EnableSensory:   true,
	}
}

func NormalizeProactiveScheduleConfig(cfg ProactiveScheduleConfig) ProactiveScheduleConfig {
	if cfg.DreamHour < 0 || cfg.DreamHour > 23 {
		cfg.DreamHour = 3
	}
	if cfg.DreamMinute < 0 || cfg.DreamMinute > 59 {
		cfg.DreamMinute = 0
	}
	if cfg.MorningHour < 0 || cfg.MorningHour > 23 {
		cfg.MorningHour = 8
	}
	if cfg.MorningMinute < 0 || cfg.MorningMinute > 59 {
		cfg.MorningMinute = 45
	}
	if cfg.EveningHour < 0 || cfg.EveningHour > 23 {
		cfg.EveningHour = 18
	}
	if cfg.EveningMinute < 0 || cfg.EveningMinute > 59 {
		cfg.EveningMinute = 30
	}
	return cfg
}

// OpenLoop represents an unclosed commitment, external deliverable owed to the owner, or stalled critical thread.
type OpenLoop struct {
	ID           string `json:"id"`
	RealmID      string `json:"realm_id"`
	Category     string `json:"category"` // owed_to_me | my_commitments | stalled_loops | delegated_loops
	TrackingMode string `json:"tracking_mode,omitempty"` // active | delegated
	Title        string `json:"title"`
	Counterparty string `json:"counterparty,omitempty"`
	DueDate      string `json:"due_date,omitempty"`
	OverdueDays  int    `json:"overdue_days,omitempty"` // >0 overdue, 0 due today, -1 due tomorrow
	StalledDays  int    `json:"stalled_days,omitempty"`
	StatusLabel  string `json:"status_label"` // e.g. "逾期 3 天", "明日到期", "停滞 7 天"
	Severity     string `json:"severity"`     // high | medium | low
	Source       string `json:"source"`       // meeting | personal_todo | memory | entity
	SourceID     string `json:"source_id,omitempty"`
	MeetingID    string `json:"meeting_id,omitempty"`
	MeetingTitle string `json:"meeting_title,omitempty"`
	EntityID     string `json:"entity_id,omitempty"`
	EntityName   string `json:"entity_name,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Context      string `json:"context,omitempty"`
	DraftNudge   string `json:"draft_nudge,omitempty"`
	CreatedAt    string `json:"created_at,omitempty"`
}

// EntityGravityAlert decorates a Constellation node with live overdue/stalled commitment radar waves.
type EntityGravityAlert struct {
	EntityID    string `json:"entity_id"`
	EntityName  string `json:"entity_name"`
	Severity    string `json:"severity"` // overdue | due_soon | stalled
	BadgeText   string `json:"badge_text"`
	LoopID      string `json:"loop_id"`
	OverdueDays int    `json:"overdue_days,omitempty"`
}

// OpenLoopsResponse is returned by GET /api/v1/noosphere/loops and mind.loops.
type OpenLoopsResponse struct {
	OK             bool                          `json:"ok"`
	RealmID        string                        `json:"realm_id"`
	OwedToMe       []OpenLoop                    `json:"owed_to_me"`
	MyCommitments  []OpenLoop                    `json:"my_commitments"`
	StalledLoops   []OpenLoop                    `json:"stalled_loops"`
	DelegatedLoops []OpenLoop                    `json:"delegated_loops"`
	Counts         map[string]int                `json:"counts"`
	EntityAlerts   map[string]EntityGravityAlert `json:"entity_alerts"`
	GeneratedAt    string                        `json:"generated_at"`
}

// ResolveOpenLoopRequest closes an open loop, switches its tracking mode (delegate/restore),
// or generates a polite owner-style nudge draft.
type ResolveOpenLoopRequest struct {
	LoopID  string `json:"loop_id"`
	RealmID string `json:"realm_id,omitempty"`
	Action  string `json:"action"` // close | draft_nudge | snooze | delegate | restore
	Note    string `json:"note,omitempty"`
}

// ResolveOpenLoopResponse reports closure or generated nudge script.
type ResolveOpenLoopResponse struct {
	OK         bool      `json:"ok"`
	LoopID     string    `json:"loop_id"`
	Action     string    `json:"action"`
	DraftNudge string    `json:"draft_nudge,omitempty"`
	Closed     bool      `json:"closed,omitempty"`
	Loop       *OpenLoop `json:"loop,omitempty"`
	Message    string    `json:"message,omitempty"`
}

// BriefingBullet is a concise item inside a 30-second Pre-Meeting or Daily Battle Briefing.
type BriefingBullet struct {
	Label    string `json:"label"`
	Detail   string `json:"detail"`
	EntityID string `json:"entity_id,omitempty"`
	Severity string `json:"severity,omitempty"` // high | medium | normal
}

// BattleBriefing captures a Pre-Meeting 30s Dossier or Morning/Evening Battle Briefing.
type BattleBriefing struct {
	ID                 string           `json:"id"`
	RealmID            string           `json:"realm_id"`
	RealmName          string           `json:"realm_name,omitempty"`
	Kind               string           `json:"kind"` // pre_meeting | morning | evening
	Title              string           `json:"title"`
	Subtitle           string           `json:"subtitle,omitempty"`
	Summary            string           `json:"summary"`
	Topic              string           `json:"topic,omitempty"`
	Participants       []string         `json:"participants,omitempty"`
	KeyPeople          []BriefingBullet `json:"key_people"`
	OpenLoops          []BriefingBullet `json:"open_loops"`
	Redlines           []BriefingBullet `json:"redlines"`
	OpeningScript      string           `json:"opening_script,omitempty"`
	RecommendedActions []string         `json:"recommended_actions"`
	Source             string           `json:"source,omitempty"` // auto | session_published
	SourceSessionKey   string           `json:"source_session_key,omitempty"`
	SecurityChannel    string           `json:"security_channel,omitempty"`
	GeneratedAt        string           `json:"generated_at"`
	Broadcasted        bool             `json:"broadcasted,omitempty"`
}

// PublishBriefingRequest allows a domain avatar session (e.g. Work morning patrol)
// to publish its synthesized high-signal briefing directly onto the Noosphere home card.
type PublishBriefingRequest struct {
	RealmID            string           `json:"realm_id,omitempty"`
	Kind               string           `json:"kind,omitempty"` // morning | evening | pre_meeting
	Title              string           `json:"title"`
	Subtitle           string           `json:"subtitle,omitempty"`
	Summary            string           `json:"summary"`
	Topic              string           `json:"topic,omitempty"`
	Participants       []string         `json:"participants,omitempty"`
	KeyPeople          []BriefingBullet `json:"key_people,omitempty"`
	OpenLoops          []BriefingBullet `json:"open_loops,omitempty"`
	Redlines           []BriefingBullet `json:"redlines,omitempty"`
	OpeningScript      string           `json:"opening_script,omitempty"`
	RecommendedActions []string         `json:"recommended_actions,omitempty"`
	SourceSessionKey   string           `json:"source_session_key,omitempty"`
	BroadcastAvatar    bool             `json:"broadcast_avatar,omitempty"`
}

// GenerateBriefingRequest generates a new pre-meeting dossier or daily battle brief.
type GenerateBriefingRequest struct {
	RealmID          string   `json:"realm_id,omitempty"`
	Kind             string   `json:"kind,omitempty"` // pre_meeting | morning | evening
	Topic            string   `json:"topic,omitempty"`
	Participants     []string `json:"participants,omitempty"`
	BroadcastAvatar  bool     `json:"broadcast_avatar,omitempty"`
	WarmOnly         bool     `json:"warm_only,omitempty"`
	AllowExternalLLM bool     `json:"allow_external_llm,omitempty"`
}

// PreFlightPack represents an autonomous pre-computed decision package / generic Decision Ticket
// for mounted tools (Web Sentinel, GitLab CI, IM Bridge, Bastion SSH, Todos, Meetings, etc.)
// as well as legacy OA approvals, L3 agent approvals, and critical session anomalies.
type PreFlightPack struct {
	ID                      string               `json:"id"`
	RealmID                 string               `json:"realm_id"`
	Source                  string               `json:"source"`         // oa_sentinel | web_sentinel | session_approval | gitlab_ci | im_bridge | bastion_ssh | todos | meetings | learning_radar | workspace_watch | session_error | manual
	AutonomyLevel           string               `json:"autonomy_level"` // L2 | L3
	Status                  string               `json:"status"`         // pending | approved | rejected | dispatched | escalated | dismissed | resolved | auto_reconciled
	Title                   string               `json:"title"`
	Summary                 string               `json:"summary"`
	TriggeredRedlines       []string             `json:"triggered_redlines,omitempty"`
	MatchedPrinciples       []string             `json:"matched_principles,omitempty"` // non-redline boundary/heuristic principles relevant to this item
	MatchedEntityIDs        []string             `json:"matched_entity_ids,omitempty"`
	MatchedEntityNames      []string             `json:"matched_entity_names,omitempty"`
	PrecedentSummary        string               `json:"precedent_summary,omitempty"`
	ScopeRelevance          string               `json:"scope_relevance,omitempty"` // owned | related | out_of_scope
	Confidence              float64              `json:"confidence,omitempty"`      // 0..1 AI assessment confidence
	EvaluationMode          string               `json:"evaluation_mode,omitempty"` // decision_model | flagship | llm | local
	EvaluationModel         string               `json:"evaluation_model,omitempty"`
	EvaluationNote          string               `json:"evaluation_note,omitempty"` // clear reason when falling back to local mode or guiding model setup
	SecurityChannel         string               `json:"security_channel,omitempty"`
	SecurityBlockedExternal bool                 `json:"security_blocked_external,omitempty"`
	Recommendation          string               `json:"recommendation"`
	RecommendedAction       string               `json:"recommended_action"` // approve | reject | wait | review | dispatch_fix | escalate_council | dismiss
	WaitCondition           string               `json:"wait_condition,omitempty"`
	DraftReason             string               `json:"draft_reason,omitempty"`
	ProjectName             string               `json:"project_name,omitempty"`
	Workspace               string               `json:"workspace,omitempty"`
	SessionKey              string               `json:"session_key,omitempty"`
	ApprovalID              string               `json:"approval_id,omitempty"`
	ApprovalTool            string               `json:"approval_tool,omitempty"`
	SourceEventID           string               `json:"source_event_id,omitempty"`
	DedupeKey               string               `json:"dedupe_key,omitempty"`
	CreatedAt               string               `json:"created_at"`
	ResolvedAt              string               `json:"resolved_at,omitempty"`
	ResolutionNote          string               `json:"resolution_note,omitempty"`

	// Generic Tool Connector & Decision Ticket fields
	MountID                string               `json:"mount_id,omitempty"`
	ConnectorID            string               `json:"connector_id,omitempty"`
	ConnectorName          string               `json:"connector_name,omitempty"`
	ResourceID             string               `json:"resource_id,omitempty"`
	ResourceName           string               `json:"resource_name,omitempty"`
	SubtypeID              string               `json:"subtype_id,omitempty"`
	SubtypeName            string               `json:"subtype_name,omitempty"`
	SourceURL              string               `json:"source_url,omitempty"`
	ItemID                 string               `json:"item_id,omitempty"`
	DetailFields           map[string]string    `json:"detail_fields,omitempty"`
	FormFields             []FormFieldSpec      `json:"form_fields,omitempty"`
	DetailBody             string               `json:"detail_body,omitempty"`
	DetailRefreshedAt      string               `json:"detail_refreshed_at,omitempty"`
	DetailRefreshNote      string               `json:"detail_refresh_note,omitempty"`
	ScreenshotURL          string               `json:"screenshot_url,omitempty"`
	Options                []DecisionOptionSpec `json:"options,omitempty"`
	RecommendedOptionID    string               `json:"recommended_option_id,omitempty"`
	RecommendedOptionLabel string               `json:"recommended_option_label,omitempty"`
	ReasoningTier          string               `json:"reasoning_tier,omitempty"` // fast | flagship | escalated | local
	DraftInput             string               `json:"draft_input,omitempty"`
	DraftFormValues        map[string]string    `json:"draft_form_values,omitempty"`
	AgreementStats         *AgreementStats      `json:"agreement_stats,omitempty"`
	ChosenOptionID             string               `json:"chosen_option_id,omitempty"`
	ChosenOptionLabel          string               `json:"chosen_option_label,omitempty"`
	UserInput                  string               `json:"user_input,omitempty"`
	FormValues                 map[string]string    `json:"form_values,omitempty"`
	UserReason                 string               `json:"user_reason,omitempty"`
	AgreedWithBrain            *bool                `json:"agreed_with_brain,omitempty"`
	AutoExecuted               bool                 `json:"auto_executed,omitempty"`
	TimingDrift                bool                 `json:"timing_drift,omitempty"`
	InitialRecommendedAction   string               `json:"initial_recommended_action,omitempty"`
	InitialRecommendedOptionID string               `json:"initial_recommended_option_id,omitempty"`
	InitialDetailSignature     string               `json:"initial_detail_signature,omitempty"`
	UserDeferredAt             string               `json:"user_deferred_at,omitempty"`
	UserDeferredReason         string               `json:"user_deferred_reason,omitempty"`
	DeferCount                 int                  `json:"defer_count,omitempty"`
	ExecutionStatus            string               `json:"execution_status,omitempty"` // "" | pending | running | succeeded | failed | skipped
	ExecutionDetail        string               `json:"execution_detail,omitempty"`
	ExecutionError         string               `json:"execution_error,omitempty"`
	ExecutionErrorCode     string               `json:"execution_error_code,omitempty"`
	ExecutionScreenshotURL string               `json:"execution_screenshot_url,omitempty"`
}

// CreatePreFlightRequest manually or programmatically submits a pre-flight item / decision ticket for Noosphere evaluation.
type CreatePreFlightRequest struct {
	RealmID          string               `json:"realm_id,omitempty"`
	Source           string               `json:"source,omitempty"`
	AutonomyLevel    string               `json:"autonomy_level,omitempty"`
	Title            string               `json:"title"`
	Summary          string               `json:"summary"`
	ProjectName      string               `json:"project_name,omitempty"`
	Workspace        string               `json:"workspace,omitempty"`
	SessionKey       string               `json:"session_key,omitempty"`
	ApprovalID       string               `json:"approval_id,omitempty"`
	ApprovalTool     string               `json:"approval_tool,omitempty"`
	SourceEventID    string               `json:"source_event_id,omitempty"`
	DedupeKey        string               `json:"dedupe_key,omitempty"`
	Mode             string               `json:"mode,omitempty"` // "" (auto llm->local) | llm | local
	ProviderID       string               `json:"provider_id,omitempty"`
	Model            string               `json:"model,omitempty"`
	AllowExternalLLM bool                 `json:"allow_external_llm,omitempty"`
	MountID          string               `json:"mount_id,omitempty"`
	ConnectorID      string               `json:"connector_id,omitempty"`
	ConnectorName    string               `json:"connector_name,omitempty"`
	ResourceID       string               `json:"resource_id,omitempty"`
	ResourceName     string               `json:"resource_name,omitempty"`
	SubtypeID        string               `json:"subtype_id,omitempty"`
	SubtypeName      string               `json:"subtype_name,omitempty"`
	SourceURL        string               `json:"source_url,omitempty"`
	ItemID           string               `json:"item_id,omitempty"`
	DetailFields     map[string]string    `json:"detail_fields,omitempty"`
	FormFields       []FormFieldSpec      `json:"form_fields,omitempty"`
	DetailBody       string               `json:"detail_body,omitempty"`
	DetailRefresh    bool                 `json:"detail_refresh,omitempty"`
	ScreenshotURL    string               `json:"screenshot_url,omitempty"`
	Options          []DecisionOptionSpec `json:"options,omitempty"`
}

// ReevaluatePreFlightRequest optionally configures model selection when re-running PreFlight evaluation.
type ReevaluatePreFlightRequest struct {
	Mode             string `json:"mode,omitempty"` // "" (auto) | llm | local
	ProviderID       string `json:"provider_id,omitempty"`
	Model            string `json:"model,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
	RefreshDetail    bool   `json:"refresh_detail,omitempty"`
}

// PreFlightActionRequest executes a human-in-the-loop resolution (and optional real connector action) on a PreFlightPack.
type PreFlightActionRequest struct {
	Action     string            `json:"action,omitempty"`      // legacy: approve | reject | defer | wait | dispatch_fix | escalate_council | dismiss
	Note       string            `json:"note,omitempty"`        // legacy note
	OptionID   string            `json:"option_id,omitempty"`   // dynamic option ID matching pack.Options (or "wait"/"defer")
	UserInput  string            `json:"user_input,omitempty"`  // input text forwarded to external tool action
	FormValues map[string]string `json:"form_values,omitempty"` // interactive form field selections (e.g. OA dropdowns)
	UserReason string            `json:"user_reason,omitempty"` // owner's rationale/correction for Brain learning
	RetryOnly  bool              `json:"retry_only,omitempty"`  // retry previously failed external execution
}

// DreamRunSummary records the outcome of a Nightly Consolidation / Dreaming cycle.
type DreamRunSummary struct {
	ID                      string     `json:"id"`
	RealmID                 string     `json:"realm_id"`
	Trigger                 string     `json:"trigger"` // scheduled | manual
	ScannedSessions         int        `json:"scanned_sessions"`
	ScannedMeetings         int        `json:"scanned_meetings"`
	ScannedFeedbacks        int        `json:"scanned_feedbacks"`
	CreatedProposals        int        `json:"created_proposals"`
	LatentRelationsFound    int        `json:"latent_relations_found"`
	PrincipleConflictsFound int        `json:"principle_conflicts_found"`
	BriefingWarmed          bool       `json:"briefing_warmed"`
	Highlights              []string   `json:"highlights"`
	Proposals               []Proposal `json:"proposals"`
	RanAt                   string     `json:"ran_at"`
}

// DreamRunRequest configures a manual or scheduled Dreaming run.
type DreamRunRequest struct {
	RealmID     string `json:"realm_id,omitempty"`
	Trigger     string `json:"trigger,omitempty"` // manual | scheduled
	Since       string `json:"since,omitempty"`
	WarmBriefing bool  `json:"warm_briefing,omitempty"`
}

// CouncilSeatOpinion represents one perspective inside the Council of Minds debate.
type CouncilSeatOpinion struct {
	Role            string   `json:"role"`   // guardian | pragmatist | devil_advocate
	Title           string   `json:"title"`  // 红线守卫者 | 务实推进派 | 反方挑刺者
	Stance          string   `json:"stance"` // e.g. 明确反对 | 有条件推进 | 风险警示
	Accent          string   `json:"accent"` // orange | cobalt | amber
	Points          []string `json:"points"`
	CitedPrinciples []string `json:"cited_principles,omitempty"`
	CitedEntities   []string `json:"cited_entities,omitempty"`
	RiskScore       int      `json:"risk_score,omitempty"` // 0..100
}

// CouncilMatrix is the Synthesizer's final owner-aligned verdict matrix.
type CouncilMatrix struct {
	Verdict               string   `json:"verdict"`
	AlignmentScore        int      `json:"alignment_score"` // 0..100
	Checklist             []string `json:"checklist"`
	ReadyScript           string   `json:"ready_script"`
	RecommendedReviewDays int      `json:"recommended_review_days"` // 7 | 14 | 30
	KeyRisks              []string `json:"key_risks,omitempty"`
}

// CouncilDeliberateRequest convenes the Council of Minds on a dilemma.
type CouncilDeliberateRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	Prompt           string `json:"prompt"`
	Mode             string `json:"mode,omitempty"` // llm | local
	ProviderID       string `json:"provider_id,omitempty"`
	Model            string `json:"model,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
	PreFlightID      string `json:"preflight_id,omitempty"`
}

// CouncilRun persists a completed Council of Minds deliberation.
type CouncilRun struct {
	ID                      string               `json:"id"`
	RealmID                 string               `json:"realm_id"`
	RealmName               string               `json:"realm_name,omitempty"`
	Prompt                  string               `json:"prompt"`
	Mode                    string               `json:"mode"` // llm | local
	Model                   string               `json:"model,omitempty"`
	SecurityChannel         string               `json:"security_channel,omitempty"`
	SecurityBlockedExternal bool                 `json:"security_blocked_external,omitempty"`
	SecurityWarning         string               `json:"security_warning,omitempty"`
	DurationMs              int64                `json:"duration_ms"`
	Seats                   []CouncilSeatOpinion `json:"seats"`
	Matrix                  CouncilMatrix        `json:"matrix"`
	MatchedPrinciples       []Principle          `json:"matched_principles"`
	MatchedEntities         []Entity             `json:"matched_entities"`
	MatchedMemories         []Memory             `json:"matched_memories"`
	DecisionID              string               `json:"decision_id,omitempty"`
	CreatedAt               string               `json:"created_at"`
}

// ConfidenceSnapshot records one point in a Principle's confidence evolution timeline.
type ConfidenceSnapshot struct {
	Timestamp  string  `json:"timestamp"`
	Confidence float64 `json:"confidence"`
	DecisionID string  `json:"decision_id,omitempty"`
	Outcome    string  `json:"outcome,omitempty"`
	Delta      float64 `json:"delta,omitempty"`
}

// DecisionRecord logs a formal owner decision with a scheduled outcome review checkpoint.
type DecisionRecord struct {
	ID                    string             `json:"id"`
	RealmID               string             `json:"realm_id"`
	Title                 string             `json:"title"`
	Verdict               string             `json:"verdict"`
	StanceSummary         string             `json:"stance_summary,omitempty"`
	ReadyScript           string             `json:"ready_script,omitempty"`
	LinkedPrincipleIDs    []string           `json:"linked_principle_ids,omitempty"`
	LinkedPrincipleTitles []string           `json:"linked_principle_titles,omitempty"`
	LinkedEntityIDs       []string           `json:"linked_entity_ids,omitempty"`
	LinkedEntityNames     []string           `json:"linked_entity_names,omitempty"`
	CouncilRunID          string             `json:"council_run_id,omitempty"`
	MemoryID              string             `json:"memory_id,omitempty"`
	ReviewDays            int                `json:"review_days"`
	DecidedAt             string             `json:"decided_at"`
	ReviewDueAt           string             `json:"review_due_at"`
	Outcome               string             `json:"outcome"` // pending | accurate | partial | regret
	Lesson                string             `json:"lesson,omitempty"`
	CalibratedAt          string             `json:"calibrated_at,omitempty"`
	ConfidenceDeltas      map[string]float64 `json:"confidence_deltas,omitempty"`
}

// CreateDecisionRequest logs a new formal decision and attaches a 7/14/30-day review reminder.
type CreateDecisionRequest struct {
	RealmID            string   `json:"realm_id,omitempty"`
	Title              string   `json:"title"`
	Verdict            string   `json:"verdict"`
	StanceSummary      string   `json:"stance_summary,omitempty"`
	ReadyScript        string   `json:"ready_script,omitempty"`
	LinkedPrincipleIDs []string `json:"linked_principle_ids,omitempty"`
	LinkedEntityIDs    []string `json:"linked_entity_ids,omitempty"`
	CouncilRunID       string   `json:"council_run_id,omitempty"`
	ReviewDays         int      `json:"review_days,omitempty"` // default 14
}

// CalibrateDecisionRequest records a 30-second post-decision outcome calibration.
type CalibrateDecisionRequest struct {
	Outcome string `json:"outcome"` // accurate | partial | regret
	Lesson  string `json:"lesson,omitempty"`
}

// PrincipleEvolutionSeries tracks how a Principle's confidence evolved across real calibrated decisions.
type PrincipleEvolutionSeries struct {
	PrincipleID       string               `json:"principle_id"`
	Title             string               `json:"title"`
	Category          string               `json:"category"`
	CurrentConfidence float64              `json:"current_confidence"`
	InitialConfidence float64              `json:"initial_confidence"`
	Delta             float64              `json:"delta"`
	VerifiedCount     int                  `json:"verified_count"`
	Points            []ConfidenceSnapshot `json:"points"`
}

// DecisionCalibrationStats summarizes real outcome-verified cognitive calibration accuracy.
type DecisionCalibrationStats struct {
	TotalDecisions     int                        `json:"total_decisions"`
	CalibratedCount    int                        `json:"calibrated_count"`
	PendingDueCount    int                        `json:"pending_due_count"`
	AccurateCount      int                        `json:"accurate_count"`
	PartialCount       int                        `json:"partial_count"`
	RegretCount        int                        `json:"regret_count"`
	AccuracyRate       float64                    `json:"accuracy_rate"` // 0..100
	HasRealCalibration bool                       `json:"has_real_calibration"`
	Evolution          []PrincipleEvolutionSeries `json:"evolution"`
}

// DecisionsResponse is returned by GET /api/v1/noosphere/decisions.
type DecisionsResponse struct {
	OK      bool                     `json:"ok"`
	RealmID string                   `json:"realm_id"`
	Items   []DecisionRecord         `json:"items"`
	Due     []DecisionRecord         `json:"due"`
	Stats   DecisionCalibrationStats `json:"stats"`
}
