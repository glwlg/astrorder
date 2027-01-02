package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultLongRPCFallbackTimeout = 120 * time.Second

// doJSONLong sends a JSON request where the caller's context deadline governs the request
// lifetime rather than the default short http.Client.Timeout (25s desktop / 30s wasm).
// Required for long-running RPCs such as Web Sentinel browser-extension actions (30–60s)
// and PreFlight detail refresh + LLM re-evaluation (up to ~90s).
func (c *Client) doJSONLong(ctx context.Context, method, pathStr string, payload any, out any) error {
	var body io.Reader
	contentType := ""
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
		contentType = "application/json"
	}

	base, tok := c.Endpoint()
	if base == "" && !allowRelativeBaseURL {
		return fmt.Errorf("api: backend URL not configured")
	}
	target := pathStr
	if !strings.HasPrefix(strings.ToLower(pathStr), "http://") && !strings.HasPrefix(strings.ToLower(pathStr), "https://") {
		if !strings.HasPrefix(pathStr, "/") {
			pathStr = "/" + pathStr
		}
		target = base + pathStr
	}

	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, defaultLongRPCFallbackTimeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(reqCtx, method, target, body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin := c.originFor(base); origin != "" {
		req.Header.Set("Origin", origin)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	var longClient http.Client
	if c.http != nil {
		longClient = *c.http
	}
	longClient.Timeout = 0

	resp, err := longClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 24<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return parseAPIError(resp.StatusCode, resp.Status, raw)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// --- Noosphere Extended Types (verified against app-server-go/internal/noosphere & concierge & settingsapi/todos) ---

// NoosphereLiveTodoLink is a lightweight projection of an open personal or meeting todo inside a Realm.
type NoosphereLiveTodoLink struct {
	ID               string `json:"id"`
	Source           string `json:"source"` // personal | meeting
	MeetingID        string `json:"meeting_id,omitempty"`
	MeetingTitle     string `json:"meeting_title,omitempty"`
	Text             string `json:"text"`
	Priority         string `json:"priority"`
	DueDate          string `json:"due_date,omitempty"`
	Owner            string `json:"owner,omitempty"`
	ProjectKey       string `json:"project_key,omitempty"`
	Note             string `json:"note,omitempty"`
	LinkedSessionKey string `json:"linked_session_key,omitempty"`
	SourcePath       string `json:"source_path,omitempty"`
	LastDecision     string `json:"last_decision,omitempty"`
}

// NoosphereScheduleHint represents a privacy-safe cross-realm schedule conflict hint.
type NoosphereScheduleHint struct {
	Source        string `json:"source"` // realm_memory | todo | meeting_action
	RealmID       string `json:"realm_id,omitempty"`
	RealmName     string `json:"realm_name,omitempty"`
	Accent        string `json:"accent,omitempty"`
	Title         string `json:"title"`
	DateLabel     string `json:"date_label,omitempty"`
	ScheduledDate string `json:"scheduled_date,omitempty"`
	TimeRange     string `json:"time_range,omitempty"`
	Priority      string `json:"priority,omitempty"`
}

// NoosphereScheduleRadarResponse matches GET /api/v1/noosphere/schedule-radar.
type NoosphereScheduleRadarResponse struct {
	OK          bool                    `json:"ok"`
	RealmID     string                  `json:"realm_id"`
	Days        int                     `json:"days"`
	Items       []NoosphereScheduleHint `json:"items"`
	GeneratedAt string                  `json:"generated_at"`
}

// NoosphereSelfFact represents one grounded fact in the Self Chamber.
type NoosphereSelfFact struct {
	GoalRef string `json:"goal_ref,omitempty"`
	RealmID string `json:"realm_id,omitempty"`
	Source  string `json:"source"`
	Text    string `json:"text"`
}

// NoosphereSelfReflection holds the Self Chamber's understanding and reflection question.
type NoosphereSelfReflection struct {
	Understanding string `json:"understanding"`
	Question      string `json:"question"`
	Model         string `json:"model,omitempty"`
}

// NoosphereSelfMessage matches items from GET /api/v1/noosphere/self/messages.
type NoosphereSelfMessage struct {
	Cursor        int64  `json:"cursor"`
	ID            string `json:"id"`
	TopicID       string `json:"topic_id"`
	RealmID       string `json:"realm_id"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	Role          string `json:"role"` // assistant | user | receipt
	ReplyTo       string `json:"reply_to,omitempty"`
	Origin        string `json:"origin"`
	CreatedAt     int64  `json:"created_at"`
	ReadAt        int64  `json:"read_at"`
	Follow        bool   `json:"follow,omitempty"`
	AsideOnly     bool   `json:"aside_only,omitempty"`
	HasCorrection bool   `json:"has_correction,omitempty"`
}

// NoosphereSelfMessagesResponse matches GET /api/v1/noosphere/self/messages.
type NoosphereSelfMessagesResponse struct {
	Items    []NoosphereSelfMessage `json:"items"`
	More     bool                   `json:"more"`
	Revision int                    `json:"revision"`
	Realms   map[string]string      `json:"realms,omitempty"`
}

// NoosphereOpenLoop represents an unclosed commitment or stalled thread in GET /api/v1/noosphere/loops.
type NoosphereOpenLoop struct {
	ID           string `json:"id"`
	RealmID      string `json:"realm_id"`
	Category     string `json:"category"` // owed_to_me | my_commitments | stalled_loops | delegated_loops
	TrackingMode string `json:"tracking_mode,omitempty"`
	Title        string `json:"title"`
	Counterparty string `json:"counterparty,omitempty"`
	DueDate      string `json:"due_date,omitempty"`
	OverdueDays  int    `json:"overdue_days,omitempty"`
	StalledDays  int    `json:"stalled_days,omitempty"`
	StatusLabel  string `json:"status_label"`
	Severity     string `json:"severity"` // high | medium | low
	Source       string `json:"source"`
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

// NoosphereOpenLoopsResponse matches GET /api/v1/noosphere/loops.
type NoosphereOpenLoopsResponse struct {
	OK             bool                `json:"ok"`
	RealmID        string              `json:"realm_id"`
	OwedToMe       []NoosphereOpenLoop `json:"owed_to_me"`
	MyCommitments  []NoosphereOpenLoop `json:"my_commitments"`
	StalledLoops   []NoosphereOpenLoop `json:"stalled_loops"`
	DelegatedLoops []NoosphereOpenLoop `json:"delegated_loops"`
	Counts         map[string]int      `json:"counts,omitempty"`
	GeneratedAt    string              `json:"generated_at"`
}

// NoosphereResolveLoopRequest matches POST /api/v1/noosphere/loops/resolve.
type NoosphereResolveLoopRequest struct {
	LoopID  string `json:"loop_id"`
	RealmID string `json:"realm_id,omitempty"`
	Action  string `json:"action"` // close | draft_nudge | snooze | delegate | restore
	Note    string `json:"note,omitempty"`
}

// NoosphereResolveLoopResponse matches POST /api/v1/noosphere/loops/resolve.
type NoosphereResolveLoopResponse struct {
	OK         bool               `json:"ok"`
	LoopID     string             `json:"loop_id"`
	Action     string             `json:"action"`
	DraftNudge string             `json:"draft_nudge,omitempty"`
	Closed     bool               `json:"closed,omitempty"`
	Loop       *NoosphereOpenLoop `json:"loop,omitempty"`
	Message    string             `json:"message,omitempty"`
}

// NoosphereBriefingBullet is a single item inside a BattleBriefing.
type NoosphereBriefingBullet struct {
	Label    string `json:"label"`
	Detail   string `json:"detail"`
	EntityID string `json:"entity_id,omitempty"`
	Severity string `json:"severity,omitempty"`
}

// NoosphereBattleBriefing matches GET /api/v1/noosphere/briefings items.
type NoosphereBattleBriefing struct {
	ID                 string                    `json:"id"`
	RealmID            string                    `json:"realm_id"`
	RealmName          string                    `json:"realm_name,omitempty"`
	Kind               string                    `json:"kind"` // pre_meeting | morning | evening
	Title              string                    `json:"title"`
	Subtitle           string                    `json:"subtitle,omitempty"`
	Summary            string                    `json:"summary"`
	Topic              string                    `json:"topic,omitempty"`
	Participants       []string                  `json:"participants,omitempty"`
	KeyPeople          []NoosphereBriefingBullet `json:"key_people,omitempty"`
	OpenLoops          []NoosphereBriefingBullet `json:"open_loops,omitempty"`
	Redlines           []NoosphereBriefingBullet `json:"redlines,omitempty"`
	OpeningScript      string                    `json:"opening_script,omitempty"`
	RecommendedActions []string                  `json:"recommended_actions,omitempty"`
	Source             string                    `json:"source,omitempty"`
	GeneratedAt        string                    `json:"generated_at"`
	Broadcasted        bool                      `json:"broadcasted,omitempty"`
}

// NoosphereGenerateBriefingRequest matches POST /api/v1/noosphere/briefings/generate.
type NoosphereGenerateBriefingRequest struct {
	RealmID          string   `json:"realm_id,omitempty"`
	Kind             string   `json:"kind,omitempty"` // pre_meeting | morning | evening
	Topic            string   `json:"topic,omitempty"`
	Participants     []string `json:"participants,omitempty"`
	BroadcastAvatar  bool     `json:"broadcast_avatar,omitempty"`
	AllowExternalLLM bool     `json:"allow_external_llm,omitempty"`
}

// NoosphereDecisionOption represents a selectable action option on a PreFlightPack.
type NoosphereDecisionOption struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	Style            string         `json:"style,omitempty"`
	HighRisk         bool           `json:"high_risk,omitempty"`
	SupportsInput    bool           `json:"supports_input,omitempty"`
	RequiresInput    bool           `json:"requires_input,omitempty"`
	DefaultInput     string         `json:"default_input,omitempty"`
	InputPlaceholder string         `json:"input_placeholder,omitempty"`
	NoExternalExec   bool           `json:"no_external_exec,omitempty"`
	ExecPayload      map[string]any `json:"exec_payload,omitempty"`
}

// NoosphereFormFieldSpec matches dynamic form dropdowns returned on a PreFlightPack.
type NoosphereFormFieldSpec struct {
	Key          string   `json:"key"`
	Label        string   `json:"label,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Selector     string   `json:"selector,omitempty"`
	Options      []string `json:"options,omitempty"`
	CurrentValue string   `json:"current_value,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Placeholder  string   `json:"placeholder,omitempty"`
}

// NoosphereAgreementStats tracks agreement rate & consecutive streak between user and Noosphere.
type NoosphereAgreementStats struct {
	Total             int     `json:"total"`
	Agreed            int     `json:"agreed"`
	Overridden        int     `json:"overridden"`
	AgreementRate     float64 `json:"agreement_rate"`
	ConsecutiveAgreed int     `json:"consecutive_agreed"`
	ReadyForAuto      bool    `json:"ready_for_auto"`
	LastDecidedAt     string  `json:"last_decided_at,omitempty"`
}

// NoospherePreFlightPack matches GET/POST /api/v1/noosphere/preflight items.
type NoospherePreFlightPack struct {
	ID                      string                    `json:"id"`
	RealmID                 string                    `json:"realm_id"`
	Source                  string                    `json:"source"`
	AutonomyLevel           string                    `json:"autonomy_level"` // L2 | L3
	Status                  string                    `json:"status"`         // pending | approved | rejected | dispatched | escalated | dismissed | resolved | auto_reconciled
	Title                   string                    `json:"title"`
	Summary                 string                    `json:"summary"`
	TriggeredRedlines       []string                  `json:"triggered_redlines,omitempty"`
	MatchedPrinciples       []string                  `json:"matched_principles,omitempty"`
	MatchedEntityIDs        []string                  `json:"matched_entity_ids,omitempty"`
	MatchedEntityNames      []string                  `json:"matched_entity_names,omitempty"`
	PrecedentSummary        string                    `json:"precedent_summary,omitempty"`
	ScopeRelevance          string                    `json:"scope_relevance,omitempty"`
	Confidence              float64                   `json:"confidence,omitempty"`
	EvaluationMode          string                    `json:"evaluation_mode,omitempty"`
	EvaluationModel         string                    `json:"evaluation_model,omitempty"`
	EvaluationNote          string                    `json:"evaluation_note,omitempty"`
	SecurityChannel         string                    `json:"security_channel,omitempty"`
	SecurityBlockedExternal bool                      `json:"security_blocked_external,omitempty"`
	Recommendation          string                    `json:"recommendation"`
	RecommendedAction       string                    `json:"recommended_action"`
	WaitCondition           string                    `json:"wait_condition,omitempty"`
	DraftReason             string                    `json:"draft_reason,omitempty"`
	ProjectName             string                    `json:"project_name,omitempty"`
	Workspace               string                    `json:"workspace,omitempty"`
	SessionKey              string                    `json:"session_key,omitempty"`
	ApprovalID              string                    `json:"approval_id,omitempty"`
	ApprovalTool            string                    `json:"approval_tool,omitempty"`
	MountID                 string                    `json:"mount_id,omitempty"`
	ConnectorID             string                    `json:"connector_id,omitempty"`
	ConnectorName           string                    `json:"connector_name,omitempty"`
	ResourceID              string                    `json:"resource_id,omitempty"`
	ResourceName            string                    `json:"resource_name,omitempty"`
	SubtypeID               string                    `json:"subtype_id,omitempty"`
	SubtypeName             string                    `json:"subtype_name,omitempty"`
	SourceURL               string                    `json:"source_url,omitempty"`
	ItemID                  string                    `json:"item_id,omitempty"`
	DetailFields            map[string]string         `json:"detail_fields,omitempty"`
	FormFields              []NoosphereFormFieldSpec  `json:"form_fields,omitempty"`
	DetailBody              string                    `json:"detail_body,omitempty"`
	DetailRefreshedAt       string                    `json:"detail_refreshed_at,omitempty"`
	DetailRefreshNote       string                    `json:"detail_refresh_note,omitempty"`
	ScreenshotURL           string                    `json:"screenshot_url,omitempty"`
	Options                 []NoosphereDecisionOption `json:"options,omitempty"`
	RecommendedOptionID     string                    `json:"recommended_option_id,omitempty"`
	RecommendedOptionLabel  string                    `json:"recommended_option_label,omitempty"`
	ReasoningTier           string                    `json:"reasoning_tier,omitempty"`
	DraftInput              string                    `json:"draft_input,omitempty"`
	DraftFormValues         map[string]string         `json:"draft_form_values,omitempty"`
	AgreementStats          *NoosphereAgreementStats  `json:"agreement_stats,omitempty"`
	ChosenOptionID          string                    `json:"chosen_option_id,omitempty"`
	ChosenOptionLabel       string                    `json:"chosen_option_label,omitempty"`
	UserInput               string                    `json:"user_input,omitempty"`
	FormValues              map[string]string         `json:"form_values,omitempty"`
	UserReason              string                    `json:"user_reason,omitempty"`
	AgreedWithBrain         *bool                     `json:"agreed_with_brain,omitempty"`
	AutoExecuted            bool                      `json:"auto_executed,omitempty"`
	TimingDrift             bool                      `json:"timing_drift,omitempty"`
	UserDeferredAt          string                    `json:"user_deferred_at,omitempty"`
	UserDeferredReason      string                    `json:"user_deferred_reason,omitempty"`
	DeferCount              int                       `json:"defer_count,omitempty"`
	ExecutionStatus         string                    `json:"execution_status,omitempty"`
	ExecutionDetail         string                    `json:"execution_detail,omitempty"`
	ExecutionError          string                    `json:"execution_error,omitempty"`
	ExecutionErrorCode      string                    `json:"execution_error_code,omitempty"`
	ExecutionScreenshotURL  string                    `json:"execution_screenshot_url,omitempty"`
	CreatedAt               string                    `json:"created_at"`
	ResolvedAt              string                    `json:"resolved_at,omitempty"`
	ResolutionNote          string                    `json:"resolution_note,omitempty"`
}

// NoosphereCreatePreFlightRequest matches POST /api/v1/noosphere/preflight.
type NoosphereCreatePreFlightRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	Source           string `json:"source,omitempty"`
	AutonomyLevel    string `json:"autonomy_level,omitempty"`
	Title            string `json:"title"`
	Summary          string `json:"summary"`
	ProjectName      string `json:"project_name,omitempty"`
	Mode             string `json:"mode,omitempty"` // llm | local
	ProviderID       string `json:"provider_id,omitempty"`
	Model            string `json:"model,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
}

// NoospherePreFlightActRequest matches POST /api/v1/noosphere/preflight/{id}/act.
type NoospherePreFlightActRequest struct {
	Action     string            `json:"action,omitempty"`      // approve | reject | defer | wait | dispatch_fix | escalate_council | dismiss
	Note       string            `json:"note,omitempty"`
	OptionID   string            `json:"option_id,omitempty"`
	UserInput  string            `json:"user_input,omitempty"`
	FormValues map[string]string `json:"form_values,omitempty"`
	UserReason string            `json:"user_reason,omitempty"`
	RetryOnly  bool              `json:"retry_only,omitempty"`
}

// NoospherePreFlightListResponse matches GET /api/v1/noosphere/preflight.
type NoospherePreFlightListResponse struct {
	OK           bool                     `json:"ok"`
	Items        []NoospherePreFlightPack `json:"items"`
	Total        int                      `json:"total"`
	PendingCount int                      `json:"pending_count,omitempty"`
}

// NoosphereToolMount matches GET/POST /api/v1/noosphere/mounts items.
type NoosphereToolMount struct {
	ID                 string                             `json:"id,omitempty"`
	RealmID            string                             `json:"realm_id"`
	ConnectorID        string                             `json:"connector_id"`
	ConnectorName      string                             `json:"connector_name,omitempty"`
	ResourceID         string                             `json:"resource_id,omitempty"`
	ResourceName       string                             `json:"resource_name,omitempty"`
	SubtypeID          string                             `json:"subtype_id,omitempty"`
	SubtypeName        string                             `json:"subtype_name,omitempty"`
	Enabled            bool                               `json:"enabled"`
	ReasoningTier      string                             `json:"reasoning_tier,omitempty"`
	EscalateToFlagship bool                               `json:"escalate_to_flagship,omitempty"`
	AutonomyMode       string                             `json:"autonomy_mode,omitempty"`
	AutoMinConfidence  float64                            `json:"auto_min_confidence,omitempty"`
	NotifyIM           bool                               `json:"notify_im,omitempty"`
	IMChannel          string                             `json:"im_channel,omitempty"`
	PlaybookHint       string                             `json:"playbook_hint,omitempty"`
	Stats              *NoosphereAgreementStats           `json:"stats,omitempty"`
	SubtypeStats       map[string]NoosphereAgreementStats `json:"subtype_stats,omitempty"`
	Autonomy           string                             `json:"autonomy,omitempty"`
	Config             map[string]any                     `json:"config,omitempty"`
	CreatedAt          string                             `json:"created_at,omitempty"`
	UpdatedAt          string                             `json:"updated_at,omitempty"`
}

// NoosphereConnectorSubtype describes a business subtype under a connector resource.
type NoosphereConnectorSubtype struct {
	ID      string                    `json:"id"`
	Name    string                    `json:"name"`
	Actions []NoosphereDecisionOption `json:"actions,omitempty"`
}

// NoosphereConnectorResource describes a mountable resource inside a connector.
type NoosphereConnectorResource struct {
	ID          string                      `json:"id"`
	Name        string                      `json:"name"`
	Description string                      `json:"description,omitempty"`
	Kind        string                      `json:"kind,omitempty"`
	Subtypes    []NoosphereConnectorSubtype `json:"subtypes,omitempty"`
	Meta        map[string]any              `json:"meta,omitempty"`
}

// NoosphereConnectorInfo matches GET /api/v1/noosphere/connectors items.
type NoosphereConnectorInfo struct {
	ID                string                       `json:"id"`
	Name              string                       `json:"name"`
	Description       string                       `json:"description,omitempty"`
	Icon              string                       `json:"icon,omitempty"`
	Available         bool                         `json:"available"`
	UnavailableReason string                       `json:"unavailable_reason,omitempty"`
	Status            string                       `json:"status,omitempty"`
	Resources         []NoosphereConnectorResource `json:"resources,omitempty"`
}

// NoosphereDecisionRecord matches GET/POST /api/v1/noosphere/decisions.
type NoosphereDecisionRecord struct {
	ID                 string             `json:"id"`
	RealmID            string             `json:"realm_id"`
	Title              string             `json:"title"`
	Verdict            string             `json:"verdict"`
	StanceSummary      string             `json:"stance_summary,omitempty"`
	ReadyScript        string             `json:"ready_script,omitempty"`
	LinkedPrincipleIDs []string           `json:"linked_principle_ids,omitempty"`
	LinkedEntityIDs    []string           `json:"linked_entity_ids,omitempty"`
	CouncilRunID       string             `json:"council_run_id,omitempty"`
	ReviewDays         int                `json:"review_days"`
	DecidedAt          string             `json:"decided_at"`
	ReviewDueAt        string             `json:"review_due_at"`
	Outcome            string             `json:"outcome"` // pending | accurate | partial | regret
	Lesson             string             `json:"lesson,omitempty"`
	CalibratedAt       string             `json:"calibrated_at,omitempty"`
	ConfidenceDeltas   map[string]float64 `json:"confidence_deltas,omitempty"`
}

// NoosphereDecisionStats summarizes outcome calibration accuracy.
type NoosphereDecisionStats struct {
	TotalDecisions     int     `json:"total_decisions"`
	CalibratedCount    int     `json:"calibrated_count"`
	PendingDueCount    int     `json:"pending_due_count"`
	AccurateCount      int     `json:"accurate_count"`
	PartialCount       int     `json:"partial_count"`
	RegretCount        int     `json:"regret_count"`
	AccuracyRate       float64 `json:"accuracy_rate"`
	HasRealCalibration bool    `json:"has_real_calibration"`
}

// NoosphereDecisionsResponse matches GET /api/v1/noosphere/decisions.
type NoosphereDecisionsResponse struct {
	OK      bool                      `json:"ok"`
	RealmID string                    `json:"realm_id"`
	Items   []NoosphereDecisionRecord `json:"items"`
	Due     []NoosphereDecisionRecord `json:"due"`
	Stats   NoosphereDecisionStats    `json:"stats"`
}

// NoosphereCreateDecisionRequest matches POST /api/v1/noosphere/decisions.
type NoosphereCreateDecisionRequest struct {
	RealmID            string   `json:"realm_id,omitempty"`
	Title              string   `json:"title"`
	Verdict            string   `json:"verdict"`
	StanceSummary      string   `json:"stance_summary,omitempty"`
	ReadyScript        string   `json:"ready_script,omitempty"`
	LinkedPrincipleIDs []string `json:"linked_principle_ids,omitempty"`
	LinkedEntityIDs    []string `json:"linked_entity_ids,omitempty"`
	CouncilRunID       string   `json:"council_run_id,omitempty"`
	ReviewDays         int      `json:"review_days,omitempty"`
}

// NoosphereCaptureRequest matches POST /api/v1/noosphere/capture and PUT /api/v1/noosphere/memories.
type NoosphereCaptureRequest struct {
	ID            string   `json:"id,omitempty"`
	RealmID       string   `json:"realm_id,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Title         string   `json:"title,omitempty"`
	Content       string   `json:"content"`
	Impact        string   `json:"impact,omitempty"`
	Status        string   `json:"status,omitempty"`
	OccurredAt    string   `json:"occurred_at,omitempty"`
	ScheduledDate string   `json:"scheduled_date,omitempty"`
	TimeRange     string   `json:"time_range,omitempty"`
	TimeBlocking  bool     `json:"time_blocking,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	EntityIDs     []string `json:"entity_ids,omitempty"`
	Pinned        bool     `json:"pinned,omitempty"`
}

// NoosphereAssimilateResponse matches POST /api/v1/noosphere/assimilate.
type NoosphereAssimilateResponse struct {
	OK               bool                `json:"ok"`
	RealmID          string              `json:"realm_id,omitempty"`
	CreatedProposals int                 `json:"created_proposals"`
	SkippedExisting  int                 `json:"skipped_existing"`
	ScannedFeedbacks int                 `json:"scanned_feedbacks"`
	ScannedMeetings  int                 `json:"scanned_meetings"`
	ScannedSessions  int                 `json:"scanned_sessions"`
	Proposals        []NoosphereProposal `json:"proposals"`
	AssimilatedAt    string              `json:"assimilated_at"`
}

// NoosphereDreamRun matches GET /api/v1/noosphere/dream/runs and POST /api/v1/noosphere/dream/run.
type NoosphereDreamRun struct {
	ID                      string              `json:"id"`
	RealmID                 string              `json:"realm_id"`
	Trigger                 string              `json:"trigger"`
	ScannedSessions         int                 `json:"scanned_sessions"`
	ScannedMeetings         int                 `json:"scanned_meetings"`
	ScannedFeedbacks        int                 `json:"scanned_feedbacks"`
	CreatedProposals        int                 `json:"created_proposals"`
	LatentRelationsFound    int                 `json:"latent_relations_found"`
	PrincipleConflictsFound int                 `json:"principle_conflicts_found"`
	BriefingWarmed          bool                `json:"briefing_warmed"`
	Highlights              []string            `json:"highlights"`
	Proposals               []NoosphereProposal `json:"proposals"`
	RanAt                   string              `json:"ran_at"`
}

// NoosphereCouncilSeat represents one seat inside a Council of Minds deliberation.
type NoosphereCouncilSeat struct {
	Role            string   `json:"role"`
	Title           string   `json:"title"`
	Stance          string   `json:"stance"`
	Accent          string   `json:"accent"`
	Points          []string `json:"points"`
	CitedPrinciples []string `json:"cited_principles,omitempty"`
	CitedEntities   []string `json:"cited_entities,omitempty"`
	RiskScore       int      `json:"risk_score,omitempty"`
}

// NoosphereCouncilMatrix summarizes the Council synthesis verdict.
type NoosphereCouncilMatrix struct {
	Verdict               string   `json:"verdict"`
	AlignmentScore        int      `json:"alignment_score"`
	Checklist             []string `json:"checklist"`
	ReadyScript           string   `json:"ready_script"`
	RecommendedReviewDays int      `json:"recommended_review_days"`
	KeyRisks              []string `json:"key_risks,omitempty"`
}

// NoosphereCouncilRun matches GET /api/v1/noosphere/council/runs and POST /api/v1/noosphere/council/deliberate.
type NoosphereCouncilRun struct {
	ID                      string                 `json:"id"`
	RealmID                 string                 `json:"realm_id"`
	RealmName               string                 `json:"realm_name,omitempty"`
	Prompt                  string                 `json:"prompt"`
	Mode                    string                 `json:"mode"`
	Model                   string                 `json:"model,omitempty"`
	SecurityChannel         string                 `json:"security_channel,omitempty"`
	SecurityBlockedExternal bool                   `json:"security_blocked_external,omitempty"`
	SecurityWarning         string                 `json:"security_warning,omitempty"`
	DurationMs              int64                  `json:"duration_ms"`
	Seats                   []NoosphereCouncilSeat `json:"seats"`
	Matrix                  NoosphereCouncilMatrix `json:"matrix"`
	MatchedPrinciples       []NoospherePrinciple   `json:"matched_principles,omitempty"`
	MatchedEntities         []NoosphereEntity      `json:"matched_entities,omitempty"`
	DecisionID              string                 `json:"decision_id,omitempty"`
	CreatedAt               string                 `json:"created_at"`
}

// NoosphereVoiceSample matches items from /api/v1/noosphere/style/samples.
type NoosphereVoiceSample struct {
	ID             string `json:"id"`
	RealmID        string `json:"realm_id,omitempty"`
	TargetEntityID string `json:"target_entity_id,omitempty"`
	TargetName     string `json:"target_name,omitempty"`
	AudienceRole   string `json:"audience_role,omitempty"`
	Channel        string `json:"channel,omitempty"`
	SampleText     string `json:"sample_text"`
	Note           string `json:"note,omitempty"`
	CreatedAt      string `json:"created_at,omitempty"`
}

// NoosphereStyleDNAProfile matches GET /api/v1/noosphere/style-dna.
type NoosphereStyleDNAProfile struct {
	RealmID           string                 `json:"realm_id,omitempty"`
	OwnerName         string                 `json:"owner_name,omitempty"`
	CoreStyle         string                 `json:"core_style,omitempty"`
	AvgSentenceChars  int                    `json:"avg_sentence_chars,omitempty"`
	SignaturePhrases  []string               `json:"signature_phrases,omitempty"`
	ForbiddenCliches  []string               `json:"forbidden_cliches,omitempty"`
	SampledUtterances int                    `json:"sampled_utterances,omitempty"`
	SampledDecisions  int                    `json:"sampled_decisions,omitempty"`
	VoiceSamples      []NoosphereVoiceSample `json:"voice_samples,omitempty"`
	UpdatedAt         string                 `json:"updated_at,omitempty"`
}

// NoosphereGhostwriteRequest matches POST /api/v1/noosphere/ghostwrite.
type NoosphereGhostwriteRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	TargetEntityID   string `json:"target_entity_id,omitempty"`
	TargetName       string `json:"target_name,omitempty"`
	AudienceRole     string `json:"audience_role,omitempty"` // auto | familiar | leadership | vendor | team | peer
	Intent           string `json:"intent"`
	Channel          string `json:"channel,omitempty"` // wechat | dingtalk | email | meeting
	PushIM           bool   `json:"push_im,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
}

// NoosphereGhostwriteVariant is one tone variant returned by POST /api/v1/noosphere/ghostwrite.
type NoosphereGhostwriteVariant struct {
	Tone    string `json:"tone"`  // crisp | diplomatic | firm
	Label   string `json:"label"` // 直截了当 | 委婉周全 | 坚定立场
	Content string `json:"content"`
}

// NoosphereGhostwriteResponse matches POST /api/v1/noosphere/ghostwrite.
type NoosphereGhostwriteResponse struct {
	OK                bool                         `json:"ok"`
	TargetName        string                       `json:"target_name,omitempty"`
	InferredRole      string                       `json:"inferred_role,omitempty"`
	RoleLabel         string                       `json:"role_label,omitempty"`
	ContextSignals    []string                     `json:"context_signals,omitempty"`
	TriggeredRedlines []string                     `json:"triggered_redlines,omitempty"`
	Variants          []NoosphereGhostwriteVariant `json:"variants"`
	StyleNotes        string                       `json:"style_notes,omitempty"`
	IMPushed          bool                         `json:"im_pushed,omitempty"`
	GeneratedAt       string                       `json:"generated_at,omitempty"`
}

// NoosphereSelfDeliverable describes an artifact/session/proposal produced by a self topic.
type NoosphereSelfDeliverable struct {
	Kind   string `json:"kind"` // session | file | project | bot | proposal
	Label  string `json:"label"`
	Target string `json:"target"`
}

// NoosphereSelfDelegationRoute configures a tier-specific delegation agent/model route.
type NoosphereSelfDelegationRoute struct {
	Tier    string `json:"tier"` // l1_private | l2_standard | l3_complex
	Label   string `json:"label,omitempty"`
	AgentID string `json:"agent_id,omitempty"`
	Provider string `json:"provider,omitempty"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
	Purpose string `json:"purpose,omitempty"`
}

// NoosphereSelfChannelTags controls masked-gateway and self-hosted-model trust tags.
type NoosphereSelfChannelTags struct {
	AgentMasked      map[string]bool `json:"agent_masked"`
	SelfHostedModels []string        `json:"self_hosted_models"`
}

// NoosphereSelfDelegatedSession summarizes a sub-session delegated by the digital self.
type NoosphereSelfDelegatedSession struct {
	Key       string `json:"key"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Tokens    int64  `json:"tokens,omitempty"`
}

// NoosphereSelfRunRecord records a single private thinking/research execution run.
type NoosphereSelfRunRecord struct {
	ID         string `json:"id"`
	Generation int    `json:"generation"`
	TopicID    string `json:"topic_id,omitempty"`
	Trigger    string `json:"trigger,omitempty"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at,omitempty"`
	Requests   int    `json:"requests"`
	Tool       string `json:"tool,omitempty"`  // latest | formula | extract | search | recall
	State      string `json:"state"`           // running | completed | cancelled | failed | discarded | uncertain
	Summary    string `json:"summary,omitempty"`
	BookID     string `json:"book_id,omitempty"`
}

// NoosphereSelfAgentOption represents a native agent available to run the Self Chamber.
type NoosphereSelfAgentOption struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	ConnectionID  string `json:"connection_id,omitempty"`
	Status        string `json:"status,omitempty"`
	MaskedGateway bool   `json:"masked_gateway,omitempty"`
}

// NoosphereSelfSignal is a local sense preview item.
type NoosphereSelfSignal struct {
	Ref     string `json:"ref"`
	RealmID string `json:"realm_id"`
	Source  string `json:"source"`
	Text    string `json:"text"`
}

// NoosphereSelfBook is a shelf entry in NoosphereSelf.Books (Private Study).
type NoosphereSelfBook struct {
	TopicID   string `json:"topic_id,omitempty"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
	SHA256    string `json:"sha256"`
	Kept      bool   `json:"kept"`
}

// NoosphereSelfLongReviewCase is one calibrated decision in a 180-day long review.
type NoosphereSelfLongReviewCase struct {
	DecidedAt int64  `json:"decided_at"`
	Title     string `json:"title"`
	Verdict   string `json:"verdict"`
	Outcome   string `json:"outcome"` // accurate | partial | regret
	Lesson    string `json:"lesson,omitempty"`
}

// NoosphereSelfLongReviewAnswer holds the synthesized insight of a long review.
type NoosphereSelfLongReviewAnswer struct {
	Insight  string `json:"insight"`
	Earlier  int    `json:"earlier"`
	Later    int    `json:"later"`
	Change   string `json:"change,omitempty"`
	Goal     string `json:"goal,omitempty"`
	Question string `json:"question,omitempty"`
}

// NoosphereSelfLongReview matches NoosphereSelf.LongReview.
type NoosphereSelfLongReview struct {
	RealmID   string                         `json:"realm_id"`
	Enabled   bool                           `json:"enabled"`
	Preview   string                         `json:"preview"`
	Ready     bool                           `json:"ready"`
	CheckedAt int64                          `json:"checked_at,omitempty"`
	Seen      string                         `json:"seen,omitempty"`
	Cases     []NoosphereSelfLongReviewCase  `json:"cases"`
	Answer    *NoosphereSelfLongReviewAnswer `json:"answer,omitempty"`
}

// NoosphereSelfSleepChange describes one memory/principle/knowledge consolidation item.
type NoosphereSelfSleepChange struct {
	Kind           string   `json:"kind"` // merge_memories | supersede_memories | merge_principles | merge_knowledge
	RealmID        string   `json:"realm_id"`
	KeepID         string   `json:"keep_id,omitempty"`
	KeepTitle      string   `json:"keep_title,omitempty"`
	AbsorbedIDs    []string `json:"absorbed_ids"`
	AbsorbedTitles []string `json:"absorbed_titles,omitempty"`
	Reason         string   `json:"reason"`
}

// NoosphereSelfSleepRun describes one nightly or manual sleep consolidation run.
type NoosphereSelfSleepRun struct {
	ID               string                     `json:"id"`
	Day              string                     `json:"day"`
	Trigger          string                     `json:"trigger"` // auto | manual
	StartedAt        int64                      `json:"started_at"`
	FinishedAt       int64                      `json:"finished_at"`
	Summary          string                     `json:"summary"`
	MemoriesBefore   int                        `json:"memories_before"`
	MemoriesAfter    int                        `json:"memories_after"`
	PrinciplesBefore int                        `json:"principles_before"`
	PrinciplesAfter  int                        `json:"principles_after"`
	KnowledgeBefore  int                        `json:"knowledge_before"`
	KnowledgeAfter   int                        `json:"knowledge_after"`
	Changes          []NoosphereSelfSleepChange `json:"changes,omitempty"`
	Undone           bool                       `json:"undone,omitempty"`
}

// NoosphereSelfDream matches SelfDream from SelfChamber / Mindstream.
type NoosphereSelfDream struct {
	ID          string   `json:"id"`
	Day         string   `json:"day"`
	CreatedAt   int64    `json:"created_at,omitempty"`
	Title       string   `json:"title"`
	Scene       string   `json:"scene"`
	Whisper     string   `json:"whisper,omitempty"`
	Seeds       []string `json:"seeds,omitempty"`
	TopicIdea   string   `json:"topic_idea,omitempty"`
	ImageURL    string   `json:"image_url,omitempty"`
	ImageModel  string   `json:"image_model,omitempty"`
	ImageStatus string   `json:"image_status,omitempty"` // ready | skipped | failed
	KeptAsTopic bool     `json:"kept_as_topic,omitempty"`
}

// NoosphereSelfPostcard matches SelfPostcard from SelfChamber / Mindstream.
type NoosphereSelfPostcard struct {
	ID          string `json:"id"`
	Day         string `json:"day"`
	CreatedAt   int64  `json:"created_at,omitempty"`
	Destination string `json:"destination"`
	Country     string `json:"country,omitempty"`
	Weather     string `json:"weather,omitempty"`
	LocalTime   string `json:"local_time,omitempty"`
	Happening   string `json:"happening,omitempty"`
	Title       string `json:"title"`
	Note        string `json:"note"`
	Souvenir    string `json:"souvenir,omitempty"`
	ImageURL    string `json:"image_url,omitempty"`
	ImageModel  string `json:"image_model,omitempty"`
	ImageStatus string `json:"image_status,omitempty"` // ready | skipped | failed
	Bookmarked  bool   `json:"bookmarked,omitempty"`
	KeptAsTopic bool   `json:"kept_as_topic,omitempty"`
}

// NoosphereSelfSleepView matches SelfSleepView inside NoosphereSelf.Activity.
type NoosphereSelfSleepView struct {
	Enabled      bool                    `json:"enabled"`
	DreamEnabled bool                    `json:"dream_enabled"`
	StartHour    int                     `json:"start_hour"`
	EndHour      int                     `json:"end_hour"`
	Running      bool                    `json:"running"`
	LastDay      string                  `json:"last_day,omitempty"`
	LastAt       int64                   `json:"last_at,omitempty"`
	Status       string                  `json:"status,omitempty"`
	CanUndoID    string                  `json:"can_undo_id,omitempty"`
	History      []NoosphereSelfSleepRun `json:"history,omitempty"`
	Dreams       []NoosphereSelfDream    `json:"dreams,omitempty"`
}

// NoosphereSelfTravelView matches SelfTravelView inside NoosphereSelf.Activity.
type NoosphereSelfTravelView struct {
	Enabled     bool                    `json:"enabled"`
	Running     bool                    `json:"running"`
	CurrentDest string                  `json:"current_dest,omitempty"`
	LastAt      int64                   `json:"last_at,omitempty"`
	Status      string                  `json:"status,omitempty"`
	Postcards   []NoosphereSelfPostcard `json:"postcards,omitempty"`
}

// NoosphereSelfTopic matches one topic inside NoosphereSelf.Activity.Topics.
type NoosphereSelfTopic struct {
	ID           string                     `json:"id"`
	Title        string                     `json:"title"`
	RealmID      string                     `json:"realm_id,omitempty"`
	User         bool                       `json:"user"`
	Follow       bool                       `json:"follow,omitempty"`
	AsideOnly    bool                       `json:"aside_only,omitempty"`
	Correction   string                     `json:"correction,omitempty"`
	FeedbackAt   int64                      `json:"feedback_at,omitempty"`
	GoalRef      string                     `json:"goal_ref,omitempty"`
	SignalRef    string                     `json:"signal_ref,omitempty"`
	PublicQuery  string                     `json:"public_query,omitempty"`
	AgentSession string                     `json:"agent_session,omitempty"`
	Page         string                     `json:"page,omitempty"`
	Research     bool                       `json:"research,omitempty"`
	Note         string                     `json:"note,omitempty"`
	Previous     string                     `json:"previous,omitempty"`
	Question     string                     `json:"question,omitempty"`
	Basis        string                     `json:"basis,omitempty"`
	Draft        string                     `json:"draft,omitempty"`
	Due          int64                      `json:"due,omitempty"`
	Snoozed      bool                       `json:"snoozed,omitempty"`
	CheckedAt    int64                      `json:"checked_at,omitempty"`
	Unchanged    int                        `json:"unchanged,omitempty"`
	Urgent       bool                       `json:"urgent,omitempty"`
	Deliverables []NoosphereSelfDeliverable `json:"deliverables,omitempty"`
}

// NoosphereSelfActivity matches NoosphereSelf.Activity.
type NoosphereSelfActivity struct {
	Running             bool                            `json:"running,omitempty"`
	AgentID             string                          `json:"agent_id,omitempty"`
	AgentKind           string                          `json:"agent_kind,omitempty"`
	AgentName           string                          `json:"agent_name,omitempty"`
	AgentProvider       string                          `json:"agent_provider,omitempty"`
	AgentModel          string                          `json:"agent_model,omitempty"`
	AgentEffort         string                          `json:"agent_effort,omitempty"`
	ApprovalMode        string                          `json:"approval_mode,omitempty"` // read_only | auto | full_access
	NativeSessionActive bool                            `json:"native_session_active,omitempty"`
	DailyTokenBudget    int64                           `json:"daily_token_budget,omitempty"`
	TokensUsed          int64                           `json:"tokens_used,omitempty"`
	DelegationRoutes    []NoosphereSelfDelegationRoute  `json:"delegation_routes,omitempty"`
	DelegatedSessions   []NoosphereSelfDelegatedSession `json:"delegated_sessions,omitempty"`
	Senses              []string                        `json:"senses,omitempty"`
	AgentRuns           []NoosphereSelfRunRecord        `json:"agent_runs,omitempty"`
	Study               bool                            `json:"study,omitempty"`
	Experiments         bool                            `json:"experiments,omitempty"`
	Messaging           bool                            `json:"messaging,omitempty"`
	QuietUntil          int64                           `json:"quiet_until,omitempty"`
	Enabled             bool                            `json:"enabled"`
	DailyLimit          int                             `json:"daily_limit"`
	Used                int                             `json:"used"`
	Moods               int                             `json:"moods"`
	LastRun             int64                           `json:"last_run,omitempty"`
	Trigger             string                          `json:"trigger,omitempty"`
	Status              string                          `json:"status,omitempty"`
	Sleep               *NoosphereSelfSleepView         `json:"sleep,omitempty"`
	Travel              *NoosphereSelfTravelView        `json:"travel,omitempty"`
	Topics              []NoosphereSelfTopic            `json:"topics,omitempty"`
}

// NoosphereSelfFlowTopic matches items in SelfFlow.Topics from GET /api/v1/noosphere/self?flow=1.
type NoosphereSelfFlowTopic struct {
	ID           string                     `json:"id"`
	Title        string                     `json:"title"`
	RealmID      string                     `json:"realm_id,omitempty"`
	Realm        string                     `json:"realm,omitempty"`
	Origin       string                     `json:"origin,omitempty"`
	Contacted    bool                       `json:"contacted,omitempty"`
	User         bool                       `json:"user,omitempty"`
	Follow       bool                       `json:"follow,omitempty"`
	Due          int64                      `json:"due,omitempty"`
	Snoozed      bool                       `json:"snoozed,omitempty"`
	Research     bool                       `json:"research,omitempty"`
	Note         string                     `json:"note,omitempty"`
	Previous     string                     `json:"previous,omitempty"`
	Question     string                     `json:"question,omitempty"`
	Basis        string                     `json:"basis,omitempty"`
	Draft        string                     `json:"draft,omitempty"`
	CheckedAt    int64                      `json:"checked_at,omitempty"`
	AsideOnly    bool                       `json:"aside_only,omitempty"`
	Urgent       bool                       `json:"urgent,omitempty"`
	Deliverables []NoosphereSelfDeliverable `json:"deliverables,omitempty"`
}

// NoosphereSelfReleasedTopic matches items in SelfFlow.Released.
type NoosphereSelfReleasedTopic struct {
	ID      string `json:"id"`
	RealmID string `json:"realm_id,omitempty"`
	Realm   string `json:"realm,omitempty"`
	Title   string `json:"title"`
	At      int64  `json:"at"`
	Faded   bool   `json:"faded,omitempty"`
}

// NoosphereSelfFlow matches GET /api/v1/noosphere/self?flow=1.
type NoosphereSelfFlow struct {
	Revision       int                          `json:"revision"`
	Enabled        bool                         `json:"enabled"`
	Running        bool                         `json:"running,omitempty"`
	LastRun        int64                        `json:"last_run,omitempty"`
	Trigger        string                       `json:"trigger,omitempty"`
	Status         string                       `json:"status,omitempty"`
	Runs           []NoosphereSelfRunRecord     `json:"runs,omitempty"`
	Topics         []NoosphereSelfFlowTopic     `json:"topics,omitempty"`
	Released       []NoosphereSelfReleasedTopic `json:"released,omitempty"`
	LatestDream    *NoosphereSelfDream          `json:"latest_dream,omitempty"`
	LatestPostcard *NoosphereSelfPostcard       `json:"latest_postcard,omitempty"`
	TravelRunning  bool                         `json:"travel_running,omitempty"`
	TravelDest     string                       `json:"travel_dest,omitempty"`
}

// NoosphereStudyReference matches a public web citation inside StudyArtifact.
type NoosphereStudyReference struct {
	Title         string `json:"title"`
	URL           string `json:"url"`
	FetchedAt     int64  `json:"fetched_at"`
	ExcerptSHA256 string `json:"excerpt_sha256"`
	Quote         string `json:"quote"`
}

// NoosphereStudyCase matches a prototype verification case inside StudyArtifact.
type NoosphereStudyCase struct {
	Input string `json:"input"`
	Want  string `json:"want"`
}

// NoosphereStudyArtifact matches GET /api/v1/noosphere/self/artifacts/{id}.
type NoosphereStudyArtifact struct {
	PublicQuery string                    `json:"public_query,omitempty"`
	References  []NoosphereStudyReference `json:"references,omitempty"`
	Title       string                    `json:"title"`
	Kind        string                    `json:"kind"` // note | source | experiment | formula | extract
	Method      string                    `json:"method"`
	Limits      string                    `json:"limits"`
	Model       string                    `json:"model"`
	Sources     []string                  `json:"sources,omitempty"`
	Evidence    string                    `json:"evidence,omitempty"`
	Page        string                    `json:"page,omitempty"`
	Excerpt     string                    `json:"excerpt,omitempty"`
	Program     string                    `json:"program,omitempty"`
	Output      string                    `json:"output,omitempty"`
	Cases       []NoosphereStudyCase      `json:"cases,omitempty"`
	Results     []string                  `json:"results,omitempty"`
}

// NoosphereVaultExportResponse matches GET /api/v1/noosphere/vault/export.
type NoosphereVaultExportResponse struct {
	OK       bool           `json:"ok"`
	Format   string         `json:"format"`
	Markdown string         `json:"markdown,omitempty"`
	Vault    map[string]any `json:"vault,omitempty"`
}

// NoosphereMirrorRequest matches POST /api/v1/noosphere/mirror.
type NoosphereMirrorRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	Prompt           string `json:"prompt"`
	Mode             string `json:"mode,omitempty"` // llm | local
	ProviderID       string `json:"provider_id,omitempty"`
	Model            string `json:"model,omitempty"`
	SaveAsMemory     bool   `json:"save_as_memory,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
}

// NoosphereMirrorResponse matches POST /api/v1/noosphere/mirror.
type NoosphereMirrorResponse struct {
	OK                bool                 `json:"ok"`
	Mode              string               `json:"mode"`
	LLMConfigured     bool                 `json:"llm_configured"`
	Model             string               `json:"model,omitempty"`
	RealmID           string               `json:"realm_id,omitempty"`
	RealmName         string               `json:"realm_name,omitempty"`
	Answer            string               `json:"answer"`
	MatchedPrinciples []NoospherePrinciple `json:"matched_principles,omitempty"`
	MatchedEntities   []NoosphereEntity    `json:"matched_entities,omitempty"`
	MatchedMemories   []NoosphereMemory    `json:"matched_memories,omitempty"`
	CapsulePrompt     string               `json:"capsule_prompt,omitempty"`
	SavedMemory       *NoosphereMemory     `json:"saved_memory,omitempty"`
	SecurityChannel   string               `json:"security_channel,omitempty"`
}

// NoosphereKnowledgeItem matches GET/POST/PUT /api/v1/noosphere/knowledge.
type NoosphereKnowledgeItem struct {
	ID         string   `json:"id"`
	RealmID    string   `json:"realm_id,omitempty"`
	ProjectKey string   `json:"project_key,omitempty"`
	TopicKey   string   `json:"topic_key,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	Title      string   `json:"title"`
	Content    string   `json:"content,omitempty"`
	Body       string   `json:"body,omitempty"`
	Summary    string   `json:"summary,omitempty"`
	L0Summary  string   `json:"l0_summary,omitempty"`
	L1Overview string   `json:"l1_overview,omitempty"`
	Source     string   `json:"source,omitempty"`
	Status     string   `json:"status,omitempty"` // active | stale | superseded
	Tags       []string `json:"tags,omitempty"`
	Confidence float64  `json:"confidence,omitempty"`
	VerifiedAt string   `json:"verified_at,omitempty"`
	CreatedAt  string   `json:"created_at,omitempty"`
	UpdatedAt  string   `json:"updated_at,omitempty"`
}

// NoosphereCapsuleResponse matches GET /api/v1/noosphere/capsule.
type NoosphereCapsuleResponse struct {
	OK             bool                 `json:"ok"`
	RealmID        string               `json:"realm_id,omitempty"`
	RealmName      string               `json:"realm_name,omitempty"`
	Isolation      string               `json:"isolation,omitempty"`
	Text           string               `json:"text"`
	CharCount      int                  `json:"char_count"`
	PrincipleCount int                  `json:"principle_count"`
	EntityCount    int                  `json:"entity_count"`
	RelationCount  int                  `json:"relation_count,omitempty"`
	MemoryCount    int                  `json:"memory_count"`
	Principles     []NoospherePrinciple `json:"principles,omitempty"`
	Entities       []NoosphereEntity    `json:"entities,omitempty"`
	Relations      []NoosphereRelation  `json:"relations,omitempty"`
	Memories       []NoosphereMemory    `json:"memories,omitempty"`
}

// --- Action Inbox (Office Todos & Session Schedules) ---

// OfficeTodoItem matches GET/POST/PATCH /api/v1/todos items.
type OfficeTodoItem struct {
	ID               string `json:"id"`
	Text             string `json:"text"`
	Status           string `json:"status"`   // open | done
	Priority         string `json:"priority"` // high | medium | low
	DueDate          string `json:"due_date,omitempty"`
	Owner            string `json:"owner,omitempty"`
	ProjectKey       string `json:"project_key,omitempty"`
	Note             string `json:"note,omitempty"`
	LinkedSessionKey string `json:"linked_session_key,omitempty"`
	SourcePath       string `json:"source_path,omitempty"`
	ReminderAt       string `json:"reminder_at,omitempty"`
	ReminderChannel  string `json:"reminder_channel,omitempty"`
	ReminderTarget   string `json:"reminder_target,omitempty"`
	ReminderSentAt   string `json:"reminder_sent_at,omitempty"`
	Recurrence       string `json:"recurrence,omitempty"`
	LastDecision     string `json:"last_decision,omitempty"`
	LastDecisionNote string `json:"last_decision_note,omitempty"`
	LastDecisionAt   string `json:"last_decision_at,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// OfficeTodoPatchRequest matches PATCH /api/v1/todos/{id}.
type OfficeTodoPatchRequest struct {
	Text             *string `json:"text,omitempty"`
	Status           *string `json:"status,omitempty"`
	Priority         *string `json:"priority,omitempty"`
	DueDate          *string `json:"due_date,omitempty"`
	Owner            *string `json:"owner,omitempty"`
	ProjectKey       *string `json:"project_key,omitempty"`
	Note             *string `json:"note,omitempty"`
	LinkedSessionKey *string `json:"linked_session_key,omitempty"`
	SourcePath       *string `json:"source_path,omitempty"`
	ReminderAt       *string `json:"reminder_at,omitempty"`
	ReminderChannel  *string `json:"reminder_channel,omitempty"`
	ReminderTarget   *string `json:"reminder_target,omitempty"`
	Recurrence       *string `json:"recurrence,omitempty"`
}

// TodoFeedbackRequest matches POST /api/v1/todos/{id}/feedback.
type TodoFeedbackRequest struct {
	Decision         string `json:"decision"`
	Reason           string `json:"reason,omitempty"`
	Note             string `json:"note,omitempty"`
	ApplyTodoEffect  *bool  `json:"apply_todo_effect,omitempty"`
	NotifyHub        *bool  `json:"notify_hub,omitempty"`
	TargetSessionKey string `json:"target_session_key,omitempty"`
}

// SessionSchedule matches GET /api/v1/schedules and GET /api/v1/sessions/{id}/schedules items.
type SessionSchedule struct {
	ID                  string `json:"id"`
	AgentID             string `json:"agent_id"`
	SessionID           string `json:"session_id"`
	SessionTitle        string `json:"session_title,omitempty"`
	SessionStatus       string `json:"session_status,omitempty"`
	SessionArchived     bool   `json:"session_archived,omitempty"`
	SessionApprovalMode string `json:"session_approval_mode,omitempty"`
	AgentName           string `json:"agent_name,omitempty"`
	AgentKind           string `json:"agent_kind,omitempty"`
	Name                string `json:"name,omitempty"`
	Title               string `json:"title,omitempty"`
	Prompt              string `json:"prompt"`
	Cron                string `json:"cron,omitempty"`
	CronExpr            string `json:"cron_expr,omitempty"`
	ScheduleKind        string `json:"schedule_kind,omitempty"`
	IntervalMinutes     int    `json:"interval_minutes,omitempty"`
	DailyTime           string `json:"daily_time,omitempty"`
	WeekdayMask         int    `json:"weekday_mask,omitempty"`
	RunAt               string `json:"run_at,omitempty"`
	Timezone            string `json:"timezone,omitempty"`
	WhenBusy            string `json:"when_busy,omitempty"`
	MisfirePolicy       string `json:"misfire_policy,omitempty"`
	MisfireGraceSec     int    `json:"misfire_grace_sec,omitempty"`
	Enabled             bool   `json:"enabled"`
	NextRunAt           string `json:"next_run_at,omitempty"`
	LastRunAt           string `json:"last_run_at,omitempty"`
	LastStatus          string `json:"last_status,omitempty"`
	LastError           string `json:"last_error,omitempty"`
	LastCommandID       string `json:"last_command_id,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures,omitempty"`
	PauseReason         string `json:"pause_reason,omitempty"`
	PatrolMode          bool   `json:"patrol_mode,omitempty"`
	AlertKeywords       string `json:"alert_keywords,omitempty"`
	LastPatrolStatus    string `json:"last_patrol_status,omitempty"`
	LastPatrolSummary   string `json:"last_patrol_summary,omitempty"`
	CreatedAt           string `json:"created_at,omitempty"`
	UpdatedAt           string `json:"updated_at,omitempty"`
}

// DisplayName returns Name when present, falling back to legacy Title.
func (s SessionSchedule) DisplayName() string {
	if n := strings.TrimSpace(s.Name); n != "" {
		return n
	}
	return strings.TrimSpace(s.Title)
}

// EffectiveCron returns CronExpr when present, falling back to legacy Cron.
func (s SessionSchedule) EffectiveCron() string {
	if c := strings.TrimSpace(s.CronExpr); c != "" {
		return c
	}
	return strings.TrimSpace(s.Cron)
}

// SessionScheduleInput matches POST /api/v1/sessions/{session_id}/schedules.
type SessionScheduleInput struct {
	AgentID         string `json:"agent_id"`
	Name            string `json:"name,omitempty"`
	Prompt          string `json:"prompt"`
	Enabled         *bool  `json:"enabled,omitempty"`
	ScheduleKind    string `json:"schedule_kind"` // daily | weekly | interval | once | cron
	CronExpr        string `json:"cron_expr,omitempty"`
	IntervalMinutes int    `json:"interval_minutes,omitempty"`
	DailyTime       string `json:"daily_time,omitempty"`
	WeekdayMask     int    `json:"weekday_mask,omitempty"`
	RunAt           string `json:"run_at,omitempty"`
	Timezone        string `json:"timezone,omitempty"`
	WhenBusy        string `json:"when_busy,omitempty"` // skip | queue
	MisfirePolicy   string `json:"misfire_policy,omitempty"`
	MisfireGraceSec int    `json:"misfire_grace_sec,omitempty"`
	PatrolMode      bool   `json:"patrol_mode,omitempty"`
	AlertKeywords   string `json:"alert_keywords,omitempty"`
}

// SessionSchedulePatch matches PATCH /api/v1/schedules/{schedule_id}.
type SessionSchedulePatch struct {
	Name            *string `json:"name,omitempty"`
	Prompt          *string `json:"prompt,omitempty"`
	Enabled         *bool   `json:"enabled,omitempty"`
	ScheduleKind    *string `json:"schedule_kind,omitempty"`
	CronExpr        *string `json:"cron_expr,omitempty"`
	IntervalMinutes *int    `json:"interval_minutes,omitempty"`
	DailyTime       *string `json:"daily_time,omitempty"`
	WeekdayMask     *int    `json:"weekday_mask,omitempty"`
	RunAt           *string `json:"run_at,omitempty"`
	Timezone        *string `json:"timezone,omitempty"`
	WhenBusy        *string `json:"when_busy,omitempty"`
	MisfirePolicy   *string `json:"misfire_policy,omitempty"`
	MisfireGraceSec *int    `json:"misfire_grace_sec,omitempty"`
	PatrolMode      *bool   `json:"patrol_mode,omitempty"`
	AlertKeywords   *string `json:"alert_keywords,omitempty"`
}

// SessionScheduleRunResult matches POST /api/v1/schedules/{schedule_id}/run.
type SessionScheduleRunResult struct {
	Schedule  SessionSchedule `json:"schedule"`
	Outcome   string          `json:"outcome"`
	CommandID string          `json:"command_id,omitempty"`
	Detail    string          `json:"detail,omitempty"`
}

// --- Noosphere Avatar / Concierge & Live Duplex ---

// ConciergeDispatchedJob matches active_jobs / recent_jobs in GET /api/v1/concierge/state.
type ConciergeDispatchedJob struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Prompt        string `json:"prompt,omitempty"`
	RealmID       string `json:"realm_id,omitempty"`
	RealmName     string `json:"realm_name,omitempty"`
	TargetKind    string `json:"target_kind"`
	TargetName    string `json:"target_name,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	SessionID     string `json:"session_id,omitempty"`
	SessionKey    string `json:"session_key,omitempty"`
	AutonomyLevel string `json:"autonomy_level"`
	ChannelTag    string `json:"channel_tag,omitempty"`
	Status        string `json:"status"`
	BriefSummary  string `json:"brief_summary,omitempty"`
	Error         string `json:"error,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	CompletedAt   string `json:"completed_at,omitempty"`
}

// ConciergePendingDecision matches pending_decisions in GET /api/v1/concierge/state.
type ConciergePendingDecision struct {
	ID         string `json:"id"`
	Source     string `json:"source"`
	Level      string `json:"level"`
	Title      string `json:"title"`
	Summary    string `json:"summary"`
	Detail     string `json:"detail,omitempty"`
	RealmID    string `json:"realm_id,omitempty"`
	RealmName  string `json:"realm_name,omitempty"`
	AgentID    string `json:"agent_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
	CreatedAt  string `json:"created_at"`
}

// ConciergeBriefingNotice matches briefings in GET /api/v1/concierge/state.
type ConciergeBriefingNotice struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	JobID       string `json:"job_id,omitempty"`
	RealmID     string `json:"realm_id,omitempty"`
	RealmName   string `json:"realm_name,omitempty"`
	SessionKey  string `json:"session_key,omitempty"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	SpokenText  string `json:"spoken_text,omitempty"`
	ShouldSpeak bool   `json:"should_speak"`
	Dismissed   bool   `json:"dismissed,omitempty"`
	CreatedAt   string `json:"created_at"`
}

// ConciergeLiveCounts summarizes Concierge badge counts.
type ConciergeLiveCounts struct {
	ActiveJobs       int `json:"active_jobs"`
	PendingDecisions int `json:"pending_decisions"`
	UnreadBriefings  int `json:"unread_briefings"`
}

// ConciergeLiveState matches GET /api/v1/concierge/state.
type ConciergeLiveState struct {
	AvatarState         string                     `json:"avatar_state"`
	AvatarDisplayMode   string                     `json:"avatar_display_mode,omitempty"`
	AvatarMiniCorner    string                     `json:"avatar_mini_corner,omitempty"`
	ListeningText       string                     `json:"listening_text,omitempty"`
	ListeningPhase      string                     `json:"listening_phase,omitempty"`
	LastUserText        string                     `json:"last_user_text,omitempty"`
	Settings            map[string]any             `json:"settings,omitempty"`
	ActiveJobs          []ConciergeDispatchedJob   `json:"active_jobs,omitempty"`
	RecentJobs          []ConciergeDispatchedJob   `json:"recent_jobs,omitempty"`
	PendingDecisions    []ConciergePendingDecision `json:"pending_decisions,omitempty"`
	Briefings           []ConciergeBriefingNotice  `json:"briefings,omitempty"`
	Counts              ConciergeLiveCounts        `json:"counts"`
	MeetingSilent       bool                       `json:"meeting_silent"`
	BoundMode           bool                       `json:"bound_mode"`
	StewardBusy         bool                       `json:"steward_busy"`
	StewardSessionKey   string                     `json:"steward_session_key,omitempty"`
	StewardSessionTitle string                     `json:"steward_session_title,omitempty"`
	ActiveRealmID       string                     `json:"active_realm_id,omitempty"`
	RealmSessionKeys    map[string]string          `json:"realm_session_keys,omitempty"`
	RealmSessionTitles  map[string]string          `json:"realm_session_titles,omitempty"`
	UpdatedAt           string                     `json:"updated_at"`
}

// ConciergeUtteranceRequest matches POST /api/v1/concierge/utterance.
type ConciergeUtteranceRequest struct {
	Text           string `json:"text"`
	Source         string `json:"source,omitempty"`
	RealmID        string `json:"realm_id,omitempty"`
	AutoRouteRealm bool   `json:"auto_route_realm,omitempty"`
	VoiceMode      bool   `json:"voice_mode,omitempty"`
}

// ConciergeUtteranceResponse matches POST /api/v1/concierge/utterance.
type ConciergeUtteranceResponse struct {
	OK               bool                       `json:"ok"`
	SpokenReply      string                     `json:"spoken_reply"`
	ShouldSpeak      bool                       `json:"should_speak"`
	RoutedRealmID    string                     `json:"routed_realm_id,omitempty"`
	RoutedRealmName  string                     `json:"routed_realm_name,omitempty"`
	DispatchedJobs   []ConciergeDispatchedJob   `json:"dispatched_jobs,omitempty"`
	PendingDecisions []ConciergePendingDecision `json:"pending_decisions,omitempty"`
	State            ConciergeLiveState         `json:"state"`
}

// LiveDuplexStatus matches GET /api/v1/live/duplex/status.
type LiveDuplexStatus struct {
	Enabled         bool     `json:"enabled"`
	Ready           bool     `json:"ready"`
	Configured      bool     `json:"configured"`
	Model           string   `json:"model,omitempty"`
	Voice           string   `json:"voice,omitempty"`
	AvailableModels []string `json:"available_models,omitempty"`
	AvailableVoices []string `json:"available_voices,omitempty"`
	Reason          string   `json:"reason,omitempty"`
}

// --- Noosphere API Methods ---

// GetNoosphereIdentity fetches GET /api/v1/noosphere/identity.
func (c *Client) GetNoosphereIdentity(ctx context.Context) (NoosphereIdentity, error) {
	var res struct {
		OK       bool              `json:"ok"`
		Identity NoosphereIdentity `json:"identity"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/identity", nil, &res)
	return res.Identity, err
}

// SaveNoosphereIdentity persists digital-self identity via PUT /api/v1/noosphere/identity.
func (c *Client) SaveNoosphereIdentity(ctx context.Context, id NoosphereIdentity) (NoosphereIdentity, error) {
	var res struct {
		OK       bool              `json:"ok"`
		Identity NoosphereIdentity `json:"identity"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/noosphere/identity", id, &res)
	return res.Identity, err
}

// ListNoosphereRealms fetches GET /api/v1/noosphere/realms.
func (c *Client) ListNoosphereRealms(ctx context.Context) ([]NoosphereRealm, error) {
	var res struct {
		OK    bool             `json:"ok"`
		Items []NoosphereRealm `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/realms", nil, &res)
	return res.Items, err
}

// UpsertNoosphereRealm creates or updates a Realm via POST /api/v1/noosphere/realms.
func (c *Client) UpsertNoosphereRealm(ctx context.Context, realm NoosphereRealm) (NoosphereRealm, error) {
	var res struct {
		OK    bool           `json:"ok"`
		Realm NoosphereRealm `json:"realm"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/realms", realm, &res)
	return res.Realm, err
}

// UpsertNoosphereEntity creates or updates a Constellation entity node via POST /api/v1/noosphere/entities.
func (c *Client) UpsertNoosphereEntity(ctx context.Context, entity NoosphereEntity) (NoosphereEntity, error) {
	var res struct {
		OK     bool            `json:"ok"`
		Entity NoosphereEntity `json:"entity"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/entities", entity, &res)
	return res.Entity, err
}

// DeleteNoosphereEntity removes a Constellation entity node via DELETE /api/v1/noosphere/entities?id=...
func (c *Client) DeleteNoosphereEntity(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/entities?id="+url.QueryEscape(id), map[string]any{}, nil)
}

// UpsertNoosphereRelation creates or updates a Constellation edge via POST /api/v1/noosphere/relations.
func (c *Client) UpsertNoosphereRelation(ctx context.Context, rel NoosphereRelation) (NoosphereRelation, error) {
	var res struct {
		OK       bool              `json:"ok"`
		Relation NoosphereRelation `json:"relation"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/relations", rel, &res)
	return res.Relation, err
}

// DeleteNoosphereRelation removes a Constellation edge via DELETE /api/v1/noosphere/relations?id=...
func (c *Client) DeleteNoosphereRelation(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/relations?id="+url.QueryEscape(id), map[string]any{}, nil)
}

// CaptureNoosphereMemory captures a new memory into the Chronicle via POST /api/v1/noosphere/capture.
func (c *Client) CaptureNoosphereMemory(ctx context.Context, req NoosphereCaptureRequest) (NoosphereMemory, error) {
	var res struct {
		OK     bool            `json:"ok"`
		Memory NoosphereMemory `json:"memory"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/capture", req, &res)
	return res.Memory, err
}

// UpdateNoosphereMemory updates an existing memory via PUT /api/v1/noosphere/memories.
func (c *Client) UpdateNoosphereMemory(ctx context.Context, req NoosphereCaptureRequest) (NoosphereMemory, error) {
	var res struct {
		OK     bool            `json:"ok"`
		Memory NoosphereMemory `json:"memory"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/noosphere/memories", req, &res)
	return res.Memory, err
}

// DeleteNoosphereMemory deletes a memory via DELETE /api/v1/noosphere/memories?id=...
func (c *Client) DeleteNoosphereMemory(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/memories?id="+url.QueryEscape(id), map[string]any{}, nil)
}

// UpsertNoospherePrinciple creates or updates a Codex principle via POST /api/v1/noosphere/principles.
func (c *Client) UpsertNoospherePrinciple(ctx context.Context, principle NoospherePrinciple) (NoospherePrinciple, error) {
	var res struct {
		OK        bool               `json:"ok"`
		Principle NoospherePrinciple `json:"principle"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/principles", principle, &res)
	return res.Principle, err
}

// DeleteNoospherePrinciple deletes a Codex principle via DELETE /api/v1/noosphere/principles?id=...
func (c *Client) DeleteNoospherePrinciple(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/principles?id="+url.QueryEscape(id), map[string]any{}, nil)
}

// ListNoosphereProposals fetches pending or resolved proposals via GET /api/v1/noosphere/proposals.
func (c *Client) ListNoosphereProposals(ctx context.Context, realmID, status string) ([]NoosphereProposal, error) {
	q := url.Values{}
	if strings.TrimSpace(realmID) != "" {
		q.Set("realm_id", realmID)
	}
	if strings.TrimSpace(status) != "" {
		q.Set("status", status)
	}
	pathStr := "/api/v1/noosphere/proposals"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		OK    bool                `json:"ok"`
		Items []NoosphereProposal `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// ResolveNoosphereProposal accepts or dismisses a proposal via POST /api/v1/noosphere/proposals/resolve.
func (c *Client) ResolveNoosphereProposal(ctx context.Context, id, action string, overrides map[string]any) (NoosphereProposal, error) {
	body := map[string]any{"id": id, "action": action}
	if overrides != nil {
		body["overrides"] = overrides
	}
	var res struct {
		OK       bool              `json:"ok"`
		Proposal NoosphereProposal `json:"proposal"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/proposals/resolve", body, &res)
	return res.Proposal, err
}

// BatchResolveNoosphereProposals batch-accepts or dismisses proposals via POST /api/v1/noosphere/proposals/batch-resolve.
func (c *Client) BatchResolveNoosphereProposals(ctx context.Context, realmID string, ids []string, allPending bool, action string) (int, error) {
	body := map[string]any{
		"action": action,
	}
	if realmID != "" {
		body["realm_id"] = realmID
	}
	if len(ids) > 0 {
		body["ids"] = ids
	}
	if allPending {
		body["all_pending"] = true
	}
	var res struct {
		OK       bool `json:"ok"`
		Resolved int  `json:"resolved"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/proposals/batch-resolve", body, &res)
	return res.Resolved, err
}

// AssimilateNoosphere triggers sensory assimilation via POST /api/v1/noosphere/assimilate.
func (c *Client) AssimilateNoosphere(ctx context.Context, realmID, since string, autoCommit bool) (NoosphereAssimilateResponse, error) {
	body := map[string]any{}
	if realmID != "" {
		body["realm_id"] = realmID
	}
	if since != "" {
		body["since"] = since
	}
	if autoCommit {
		body["auto_commit"] = true
	}
	var res NoosphereAssimilateResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/assimilate", body, &res)
	return res, err
}

// GetNoosphereCapsule fetches the Mind Capsule via GET /api/v1/noosphere/capsule.
func (c *Client) GetNoosphereCapsule(ctx context.Context, realmID, project, query string, maxChars int) (NoosphereCapsuleResponse, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if project != "" {
		q.Set("project", project)
	}
	if query != "" {
		q.Set("q", query)
	}
	if maxChars > 0 {
		q.Set("max_chars", strconv.Itoa(maxChars))
	}
	pathStr := "/api/v1/noosphere/capsule"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res NoosphereCapsuleResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// MirrorNoosphere invokes digital-self Mirror reasoning via POST /api/v1/noosphere/mirror.
func (c *Client) MirrorNoosphere(ctx context.Context, req NoosphereMirrorRequest) (NoosphereMirrorResponse, error) {
	var res NoosphereMirrorResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/mirror", req, &res)
	return res, err
}

// GetNoosphereScheduleRadar fetches cross-realm schedule conflicts via GET /api/v1/noosphere/schedule-radar.
func (c *Client) GetNoosphereScheduleRadar(ctx context.Context, realmID string, days int) (NoosphereScheduleRadarResponse, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if days > 0 {
		q.Set("days", strconv.Itoa(days))
	}
	pathStr := "/api/v1/noosphere/schedule-radar"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res NoosphereScheduleRadarResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetNoosphereSelfUnread fetches the unread Self Chamber message count via GET /api/v1/noosphere/self/messages?summary=1.
func (c *Client) GetNoosphereSelfUnread(ctx context.Context) (int, error) {
	var res struct {
		Unread int `json:"unread"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/self/messages?summary=1", nil, &res)
	return res.Unread, err
}

// ListNoosphereSelfMessages lists Self Chamber inbox messages via GET /api/v1/noosphere/self/messages.
func (c *Client) ListNoosphereSelfMessages(ctx context.Context, before int64, topicID string) (NoosphereSelfMessagesResponse, error) {
	q := url.Values{}
	q.Set("before", strconv.FormatInt(before, 10))
	if strings.TrimSpace(topicID) != "" {
		q.Set("topic_id", topicID)
	}
	var res NoosphereSelfMessagesResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/self/messages?"+q.Encode(), nil, &res)
	return res, err
}

// MarkNoosphereSelfMessageRead marks a Self Chamber message read via POST /api/v1/noosphere/self/messages/read.
func (c *Client) MarkNoosphereSelfMessageRead(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/self/messages/read", map[string]any{"id": id}, nil)
}

// ReplyNoosphereSelfMessage replies to a Self Chamber message via POST /api/v1/noosphere/self/messages/reply.
func (c *Client) ReplyNoosphereSelfMessage(ctx context.Context, id, replyTo, text string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/self/messages/reply", map[string]any{
		"id":       id,
		"reply_to": replyTo,
		"text":     text,
	}, nil)
}

// UpdateNoosphereSelf dispatches a Self Chamber action via PATCH /api/v1/noosphere/self.
func (c *Client) UpdateNoosphereSelf(ctx context.Context, action map[string]any) (NoosphereSelf, error) {
	var res NoosphereSelf
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/noosphere/self", action, &res)
	return res, err
}

// GetNoosphereLoops fetches open commitments/loops via GET /api/v1/noosphere/loops.
func (c *Client) GetNoosphereLoops(ctx context.Context, realmID string) (NoosphereOpenLoopsResponse, error) {
	pathStr := "/api/v1/noosphere/loops"
	if strings.TrimSpace(realmID) != "" {
		pathStr += "?realm_id=" + url.QueryEscape(realmID)
	}
	var res NoosphereOpenLoopsResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// ResolveNoosphereLoop closes, snoozes, delegates, or nudges an open loop via POST /api/v1/noosphere/loops/resolve.
func (c *Client) ResolveNoosphereLoop(ctx context.Context, req NoosphereResolveLoopRequest) (NoosphereResolveLoopResponse, error) {
	var res NoosphereResolveLoopResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/loops/resolve", req, &res)
	return res, err
}

// ListNoosphereBriefings lists Battle Briefings via GET /api/v1/noosphere/briefings.
func (c *Client) ListNoosphereBriefings(ctx context.Context, realmID string, limit int) ([]NoosphereBattleBriefing, error) {
	q := url.Values{}
	if strings.TrimSpace(realmID) != "" {
		q.Set("realm_id", realmID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	pathStr := "/api/v1/noosphere/briefings"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		OK    bool                      `json:"ok"`
		Items []NoosphereBattleBriefing `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// GenerateNoosphereBriefing generates a morning/evening/pre-meeting briefing via POST /api/v1/noosphere/briefings/generate.
func (c *Client) GenerateNoosphereBriefing(ctx context.Context, req NoosphereGenerateBriefingRequest) (NoosphereBattleBriefing, error) {
	var res struct {
		OK       bool                    `json:"ok"`
		Briefing NoosphereBattleBriefing `json:"briefing"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/briefings/generate", req, &res)
	return res.Briefing, err
}

// ListNoosphereDecisions lists Decision Journal records via GET /api/v1/noosphere/decisions.
func (c *Client) ListNoosphereDecisions(ctx context.Context, realmID, status string) (NoosphereDecisionsResponse, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if status != "" {
		q.Set("status", status)
	}
	pathStr := "/api/v1/noosphere/decisions"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res NoosphereDecisionsResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// CreateNoosphereDecision logs a new decision via POST /api/v1/noosphere/decisions.
func (c *Client) CreateNoosphereDecision(ctx context.Context, req NoosphereCreateDecisionRequest) (NoosphereDecisionRecord, error) {
	var res struct {
		OK       bool                    `json:"ok"`
		Decision NoosphereDecisionRecord `json:"decision"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/decisions", req, &res)
	return res.Decision, err
}

// CalibrateNoosphereDecision calibrates a past decision via POST /api/v1/noosphere/decisions/{id}/calibrate.
func (c *Client) CalibrateNoosphereDecision(ctx context.Context, id, outcome, lesson string) (NoosphereDecisionRecord, error) {
	var res struct {
		OK       bool                    `json:"ok"`
		Decision NoosphereDecisionRecord `json:"decision"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/decisions/"+url.PathEscape(id)+"/calibrate", map[string]any{
		"outcome": outcome,
		"lesson":  lesson,
	}, &res)
	return res.Decision, err
}

// ListNoosphereDreamRuns lists Nightly Dreamer runs via GET /api/v1/noosphere/dream/runs.
func (c *Client) ListNoosphereDreamRuns(ctx context.Context, realmID string, limit int) ([]NoosphereDreamRun, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	pathStr := "/api/v1/noosphere/dream/runs"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		OK    bool                `json:"ok"`
		Items []NoosphereDreamRun `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// RunNoosphereDream triggers a Dreaming run via POST /api/v1/noosphere/dream/run.
func (c *Client) RunNoosphereDream(ctx context.Context, realmID string, warmBriefing bool) (NoosphereDreamRun, error) {
	var res struct {
		OK  bool              `json:"ok"`
		Run NoosphereDreamRun `json:"run"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/dream/run", map[string]any{
		"realm_id":      realmID,
		"trigger":       "manual",
		"warm_briefing": warmBriefing,
	}, &res)
	return res.Run, err
}

// ListNoosphereCouncilRuns lists Council of Minds deliberations via GET /api/v1/noosphere/council/runs.
func (c *Client) ListNoosphereCouncilRuns(ctx context.Context, realmID string, limit int) ([]NoosphereCouncilRun, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	pathStr := "/api/v1/noosphere/council/runs"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		OK    bool                  `json:"ok"`
		Items []NoosphereCouncilRun `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// DeliberateNoosphereCouncil convenes the Council of Minds via POST /api/v1/noosphere/council/deliberate.
func (c *Client) DeliberateNoosphereCouncil(ctx context.Context, realmID, prompt, mode, preflightID string) (NoosphereCouncilRun, error) {
	return c.DeliberateNoosphereCouncilExt(ctx, realmID, prompt, mode, preflightID, false)
}

// DeliberateNoosphereCouncilExt convenes the Council of Minds with optional external LLM authorization.
func (c *Client) DeliberateNoosphereCouncilExt(ctx context.Context, realmID, prompt, mode, preflightID string, allowExternalLLM bool) (NoosphereCouncilRun, error) {
	body := map[string]any{"prompt": prompt}
	if realmID != "" {
		body["realm_id"] = realmID
	}
	if mode != "" {
		body["mode"] = mode
	}
	if preflightID != "" {
		body["preflight_id"] = preflightID
	}
	if allowExternalLLM {
		body["allow_external_llm"] = true
	}
	var res struct {
		OK  bool                `json:"ok"`
		Run NoosphereCouncilRun `json:"run"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/council/deliberate", body, &res)
	return res.Run, err
}

// GetNoosphereStyleDNA fetches the Style DNA profile via GET /api/v1/noosphere/style-dna.
func (c *Client) GetNoosphereStyleDNA(ctx context.Context, realmID string) (NoosphereStyleDNAProfile, error) {
	pathStr := "/api/v1/noosphere/style-dna"
	if realmID != "" {
		pathStr += "?realm_id=" + url.QueryEscape(realmID)
	}
	var res struct {
		OK       bool                     `json:"ok"`
		StyleDNA NoosphereStyleDNAProfile `json:"style_dna"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.StyleDNA, err
}

// NoosphereGhostwrite generates audience-calibrated draft variants via POST /api/v1/noosphere/ghostwrite.
func (c *Client) NoosphereGhostwrite(ctx context.Context, req NoosphereGhostwriteRequest) (NoosphereGhostwriteResponse, error) {
	var res NoosphereGhostwriteResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/ghostwrite", req, &res)
	return res, err
}

// GetNoosphereSelfFlow fetches the Mindstream flow view via GET /api/v1/noosphere/self?flow=1&realm_id=...
func (c *Client) GetNoosphereSelfFlow(ctx context.Context, realmID string) (NoosphereSelfFlow, error) {
	q := url.Values{}
	q.Set("flow", "1")
	q.Set("realm_id", realmID)
	var res NoosphereSelfFlow
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/self?"+q.Encode(), nil, &res)
	return res, err
}

// UpdateNoosphereSelfFlow performs a mindstream action via PATCH /api/v1/noosphere/self?flow=1&realm_id=...
func (c *Client) UpdateNoosphereSelfFlow(ctx context.Context, realmID string, payload map[string]any) (NoosphereSelfFlow, error) {
	q := url.Values{}
	q.Set("flow", "1")
	q.Set("realm_id", realmID)
	var res NoosphereSelfFlow
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/noosphere/self?"+q.Encode(), payload, &res)
	return res, err
}

// GetNoosphereStudyArtifact fetches a Private Study artifact via GET /api/v1/noosphere/self/artifacts/{id}.
func (c *Client) GetNoosphereStudyArtifact(ctx context.Context, id string) (NoosphereStudyArtifact, []byte, error) {
	raw, _, err := c.doRaw(ctx, http.MethodGet, "/api/v1/noosphere/self/artifacts/"+url.PathEscape(id), nil, "", 8<<20)
	if err != nil {
		return NoosphereStudyArtifact{}, nil, err
	}
	var doc NoosphereStudyArtifact
	if err := json.Unmarshal(raw, &doc); err != nil {
		return NoosphereStudyArtifact{}, raw, err
	}
	return doc, raw, nil
}

// TryNoosphereStudyArtifact runs a prototype formula/extract input via POST /api/v1/noosphere/self/artifacts/{id}.
func (c *Client) TryNoosphereStudyArtifact(ctx context.Context, id, input string) (string, error) {
	var res struct {
		Result string `json:"result"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/self/artifacts/"+url.PathEscape(id), map[string]any{"input": input}, &res)
	return res.Result, err
}

// ExportNoosphereVault exports the Noosphere vault via GET /api/v1/noosphere/vault/export.
func (c *Client) ExportNoosphereVault(ctx context.Context, format string) (NoosphereVaultExportResponse, error) {
	if format == "" {
		format = "json"
	}
	var res NoosphereVaultExportResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/vault/export?format="+url.QueryEscape(format), nil, &res)
	return res, err
}

// ListNoospherePreFlights lists PreFlight review packs via GET /api/v1/noosphere/preflight.
func (c *Client) ListNoospherePreFlights(ctx context.Context, realmID, status string, limit int) (NoospherePreFlightListResponse, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if status != "" {
		q.Set("status", status)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	pathStr := "/api/v1/noosphere/preflight"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res NoospherePreFlightListResponse
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// CreateNoospherePreFlight creates a PreFlight review pack via POST /api/v1/noosphere/preflight.
func (c *Client) CreateNoospherePreFlight(ctx context.Context, req NoosphereCreatePreFlightRequest) (NoospherePreFlightPack, error) {
	var res struct {
		OK   bool                   `json:"ok"`
		Pack NoospherePreFlightPack `json:"pack"`
	}
	err := c.doJSONLong(ctx, http.MethodPost, "/api/v1/noosphere/preflight", req, &res)
	return res.Pack, err
}

// ActOnNoospherePreFlight resolves/approves/rejects/defers a PreFlight pack via POST /api/v1/noosphere/preflight/{id}/act.
func (c *Client) ActOnNoospherePreFlight(ctx context.Context, id string, req NoospherePreFlightActRequest) (NoospherePreFlightPack, error) {
	var res struct {
		OK          bool                   `json:"ok"`
		ExecutionOK *bool                  `json:"execution_ok,omitempty"`
		Pack        NoospherePreFlightPack `json:"pack"`
	}
	err := c.doJSONLong(ctx, http.MethodPost, "/api/v1/noosphere/preflight/"+url.PathEscape(id)+"/act", req, &res)
	if err == nil && res.ExecutionOK != nil && !*res.ExecutionOK && res.Pack.ExecutionStatus == "" {
		res.Pack.ExecutionStatus = "failed"
	}
	return res.Pack, err
}

// ReevaluateNoospherePreFlight re-evaluates a PreFlight pack via POST /api/v1/noosphere/preflight/{id}/reevaluate.
func (c *Client) ReevaluateNoospherePreFlight(ctx context.Context, id, mode string, refreshDetail bool) (NoospherePreFlightPack, error) {
	body := map[string]any{}
	if mode != "" {
		body["mode"] = mode
	}
	if refreshDetail {
		body["refresh_detail"] = true
	}
	var res struct {
		OK   bool                   `json:"ok"`
		Pack NoospherePreFlightPack `json:"pack"`
	}
	err := c.doJSONLong(ctx, http.MethodPost, "/api/v1/noosphere/preflight/"+url.PathEscape(id)+"/reevaluate", body, &res)
	return res.Pack, err
}

// ListNoosphereConnectors lists available tool connectors via GET /api/v1/noosphere/connectors.
func (c *Client) ListNoosphereConnectors(ctx context.Context) ([]NoosphereConnectorInfo, error) {
	var res struct {
		OK         bool                     `json:"ok"`
		Connectors []NoosphereConnectorInfo `json:"connectors"`
		Items      []NoosphereConnectorInfo `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/connectors", nil, &res)
	if len(res.Connectors) > 0 {
		return res.Connectors, err
	}
	return res.Items, err
}

// ListNoosphereToolMounts lists mounted tool rules via GET /api/v1/noosphere/mounts.
func (c *Client) ListNoosphereToolMounts(ctx context.Context, realmID string) ([]NoosphereToolMount, error) {
	pathStr := "/api/v1/noosphere/mounts"
	if realmID != "" {
		pathStr += "?realm_id=" + url.QueryEscape(realmID)
	}
	var res struct {
		OK    bool                 `json:"ok"`
		Items []NoosphereToolMount `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// UpsertNoosphereToolMount creates or updates a tool mount via POST /api/v1/noosphere/mounts.
func (c *Client) UpsertNoosphereToolMount(ctx context.Context, mount NoosphereToolMount) (NoosphereToolMount, error) {
	var res struct {
		OK    bool               `json:"ok"`
		Mount NoosphereToolMount `json:"mount"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/mounts", mount, &res)
	return res.Mount, err
}

// DeleteNoosphereToolMount deletes a tool mount via DELETE /api/v1/noosphere/mounts/{id}.
func (c *Client) DeleteNoosphereToolMount(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/mounts/"+url.PathEscape(id), map[string]any{}, nil)
}

// ListNoosphereKnowledge lists L2 knowledge items via GET /api/v1/noosphere/knowledge.
func (c *Client) ListNoosphereKnowledge(ctx context.Context, realmID, kind, status, query string, limit int) ([]NoosphereKnowledgeItem, error) {
	q := url.Values{}
	if realmID != "" {
		q.Set("realm_id", realmID)
	}
	if kind != "" {
		q.Set("kind", kind)
	}
	if status != "" {
		q.Set("status", status)
	}
	if query != "" {
		q.Set("q", query)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	pathStr := "/api/v1/noosphere/knowledge"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		OK    bool                     `json:"ok"`
		Items []NoosphereKnowledgeItem `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// UpsertNoosphereKnowledge creates or updates a knowledge item via POST /api/v1/noosphere/knowledge.
func (c *Client) UpsertNoosphereKnowledge(ctx context.Context, item NoosphereKnowledgeItem) (NoosphereKnowledgeItem, error) {
	var res struct {
		OK   bool                   `json:"ok"`
		Item NoosphereKnowledgeItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/knowledge", item, &res)
	return res.Item, err
}

// DeleteNoosphereKnowledge deletes a knowledge item via DELETE /api/v1/noosphere/knowledge/{id}.
func (c *Client) DeleteNoosphereKnowledge(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/noosphere/knowledge/"+url.PathEscape(id), nil, nil)
}

// --- Action Inbox APIs (Office Todos & Session Schedules) ---

// ListTodos lists personal/office todos via GET /api/v1/todos.
func (c *Client) ListTodos(ctx context.Context) ([]OfficeTodoItem, int, error) {
	var res struct {
		Items     []OfficeTodoItem `json:"items"`
		OpenCount int              `json:"open_count"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/todos", nil, &res)
	return res.Items, res.OpenCount, err
}

// CreateTodo creates a personal/office todo via POST /api/v1/todos.
func (c *Client) CreateTodo(ctx context.Context, item OfficeTodoItem) (OfficeTodoItem, error) {
	var res OfficeTodoItem
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/todos", item, &res)
	return res, err
}

// PatchTodo updates/resolves a personal/office todo via PATCH /api/v1/todos/{id}.
func (c *Client) PatchTodo(ctx context.Context, id string, patch OfficeTodoPatchRequest) (OfficeTodoItem, error) {
	var res OfficeTodoItem
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/todos/"+url.PathEscape(id), patch, &res)
	return res, err
}

// DeleteTodo deletes/dismisses a personal/office todo via DELETE /api/v1/todos/{id}.
func (c *Client) DeleteTodo(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/todos/"+url.PathEscape(id), nil, nil)
}

// SubmitTodoFeedback records a decision calibration on a todo via POST /api/v1/todos/{id}/feedback.
func (c *Client) SubmitTodoFeedback(ctx context.Context, id string, req TodoFeedbackRequest) (OfficeTodoItem, error) {
	var res struct {
		OK   bool           `json:"ok"`
		Item OfficeTodoItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/todos/"+url.PathEscape(id)+"/feedback", req, &res)
	return res.Item, err
}

// ListAllSchedules lists all scheduled session runs via GET /api/v1/schedules.
func (c *Client) ListAllSchedules(ctx context.Context) ([]SessionSchedule, error) {
	var res struct {
		Items []SessionSchedule `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/schedules", nil, &res)
	return res.Items, err
}

// ListSessionSchedules lists scheduled runs attached to a specific session via
// GET /api/v1/sessions/{session_id}/schedules?agent_id=...
func (c *Client) ListSessionSchedules(ctx context.Context, sessionID, agentID string) ([]SessionSchedule, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/schedules?agent_id=" + url.QueryEscape(agentID)
	var res struct {
		Items []SessionSchedule `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// CreateSessionSchedule creates a scheduled prompt for a session via
// POST /api/v1/sessions/{session_id}/schedules.
func (c *Client) CreateSessionSchedule(ctx context.Context, sessionID string, req SessionScheduleInput) (SessionSchedule, error) {
	var res SessionSchedule
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/schedules", req, &res)
	return res, err
}

// UpdateSessionSchedule updates a schedule via PATCH /api/v1/schedules/{schedule_id}.
func (c *Client) UpdateSessionSchedule(ctx context.Context, scheduleID string, patch SessionSchedulePatch) (SessionSchedule, error) {
	var res SessionSchedule
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/schedules/"+url.PathEscape(scheduleID), patch, &res)
	return res, err
}

// RunScheduleNow triggers a schedule immediately via POST /api/v1/schedules/{id}/run.
func (c *Client) RunScheduleNow(ctx context.Context, scheduleID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/schedules/"+url.PathEscape(scheduleID)+"/run", map[string]any{}, nil)
}

// RunSessionScheduleNow triggers a schedule immediately via POST /api/v1/schedules/{id}/run
// and returns the server's execution outcome.
func (c *Client) RunSessionScheduleNow(ctx context.Context, scheduleID string) (SessionScheduleRunResult, error) {
	var res SessionScheduleRunResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/schedules/"+url.PathEscape(scheduleID)+"/run", map[string]any{}, &res)
	return res, err
}

// DeleteSchedule removes a session schedule via DELETE /api/v1/schedules/{id}.
func (c *Client) DeleteSchedule(ctx context.Context, scheduleID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/schedules/"+url.PathEscape(scheduleID), nil, nil)
}

// --- Noosphere Avatar / Concierge & Live Duplex APIs ---

// NoosphereRealmWorkspaceInfo matches the workspace object returned by GET /api/v1/noosphere/realms/{realmRef}/workspace.
type NoosphereRealmWorkspaceInfo struct {
	RealmID      string `json:"realm_id"`
	Slug         string `json:"slug,omitempty"`
	Workspace    string `json:"workspace"`
	ConnectionID string `json:"connection_id,omitempty"`
	AgentsMDPath string `json:"agents_md_path,omitempty"`
}

// GetNoosphereRealmWorkspace ensures and returns a realm's managed Noosphere workspace path.
func (c *Client) GetNoosphereRealmWorkspace(ctx context.Context, realmRef, connectionID, hintWorkspace string) (NoosphereRealmWorkspaceInfo, error) {
	q := url.Values{}
	if strings.TrimSpace(connectionID) != "" {
		q.Set("connection_id", strings.TrimSpace(connectionID))
	}
	if strings.TrimSpace(hintWorkspace) != "" {
		q.Set("hint_workspace", strings.TrimSpace(hintWorkspace))
	}
	path := "/api/v1/noosphere/realms/" + url.PathEscape(strings.TrimSpace(realmRef)) + "/workspace"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var res struct {
		OK        bool                        `json:"ok"`
		Workspace NoosphereRealmWorkspaceInfo `json:"workspace"`
	}
	err := c.doJSON(ctx, http.MethodGet, path, nil, &res)
	return res.Workspace, err
}

// GetConciergeState fetches GET /api/v1/concierge/state.
func (c *Client) GetConciergeState(ctx context.Context) (ConciergeLiveState, error) {
	var res ConciergeLiveState
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/concierge/state", nil, &res)
	return res, err
}

// UpdateConciergeSettings updates Concierge settings via PUT /api/v1/concierge/settings.
func (c *Client) UpdateConciergeSettings(ctx context.Context, patch map[string]any) (ConciergeLiveState, error) {
	var res struct {
		OK    bool               `json:"ok"`
		State ConciergeLiveState `json:"state"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/concierge/settings", patch, &res)
	return res.State, err
}

// SetConciergeAvatarDisplay changes the desktop avatar display mode (fullscreen | mini | hidden) via POST /api/v1/concierge/avatar/display.
func (c *Client) SetConciergeAvatarDisplay(ctx context.Context, mode, corner string, keepVoice bool) (ConciergeLiveState, error) {
	var res struct {
		OK    bool               `json:"ok"`
		State ConciergeLiveState `json:"state"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/concierge/avatar/display", map[string]any{
		"mode":       mode,
		"corner":     corner,
		"keep_voice": keepVoice,
		"source":     "user",
	}, &res)
	return res.State, err
}

// SendConciergeUtterance sends a command utterance to Concierge via POST /api/v1/concierge/utterance.
func (c *Client) SendConciergeUtterance(ctx context.Context, req ConciergeUtteranceRequest) (ConciergeUtteranceResponse, error) {
	var res ConciergeUtteranceResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/concierge/utterance", req, &res)
	return res, err
}

// ResolveConciergeDecision resolves a pending Concierge L3/approval decision via POST /api/v1/concierge/decisions/resolve.
func (c *Client) ResolveConciergeDecision(ctx context.Context, decisionID, action, note string) (ConciergeLiveState, error) {
	var res struct {
		OK    bool               `json:"ok"`
		State ConciergeLiveState `json:"state"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/concierge/decisions/resolve", map[string]any{
		"decision_id": decisionID,
		"action":      action,
		"note":        note,
	}, &res)
	return res.State, err
}

// DismissConciergeBriefing dismisses a Concierge briefing notice via POST /api/v1/concierge/briefings/dismiss.
func (c *Client) DismissConciergeBriefing(ctx context.Context, id string) (ConciergeLiveState, error) {
	var res struct {
		OK    bool               `json:"ok"`
		State ConciergeLiveState `json:"state"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/concierge/briefings/dismiss", map[string]any{"id": id}, &res)
	return res.State, err
}

// ClearConciergeJobs clears completed Concierge jobs via POST /api/v1/concierge/jobs/clear.
func (c *Client) ClearConciergeJobs(ctx context.Context) (ConciergeLiveState, error) {
	var res struct {
		OK    bool               `json:"ok"`
		State ConciergeLiveState `json:"state"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/concierge/jobs/clear", map[string]any{}, &res)
	return res.State, err
}

// GetLiveDuplexStatus fetches GET /api/v1/live/duplex/status.
func (c *Client) GetLiveDuplexStatus(ctx context.Context) (LiveDuplexStatus, error) {
	var res LiveDuplexStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/live/duplex/status", nil, &res)
	return res, err
}

// SetNoosphereAvatarEnabled toggles the workspace-noosphere-avatar built-in plugin via PUT /api/v1/plugins/settings.
func (c *Client) SetNoosphereAvatarEnabled(ctx context.Context, enabled bool) (PluginSettingsView, error) {
	return c.UpdatePluginSettings(ctx, PluginSettingsPatch{
		Enabled: map[string]bool{"workspace-noosphere-avatar": enabled},
	})
}
