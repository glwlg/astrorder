package noosphere

import "context"

const (
	PrefStandingOrders  = "noosphere:v4_standing_orders"
	PrefReflexLogs      = "noosphere:v4_reflex_logs"
	PrefStyleDNA        = "noosphere:v4_style_dna"
	PrefVoiceSamples    = "noosphere:v4_voice_samples"
	PrefWarRoomMissions = "noosphere:v4_warroom_missions"
	PrefMeetingWhispers = "noosphere:v4_meeting_whispers"

	maxStandingOrders  = 64
	maxReflexLogs      = 120
	maxVoiceSamples    = 120
	maxWarRoomMissions = 32
	maxMeetingWhispers = 80
)

// ==================== Engine 4: Hybrid Temporal Causal Graph-RAG & Entity Pulse ====================

type GraphRAGRequest struct {
	RealmID string `json:"realm_id,omitempty"`
	Query   string `json:"query"`
	MaxHops int    `json:"max_hops,omitempty"` // 1..2, default 2
	Limit   int    `json:"limit,omitempty"`    // default 10
}

type GraphRAGEntityHit struct {
	Entity   Entity   `json:"entity"`
	Score    float64  `json:"score"`
	Hop      int      `json:"hop"` // 0 = direct lexical/alias hit, 1..2 = graph-diffused
	Reasons  []string `json:"reasons,omitempty"`
	ViaNames []string `json:"via_names,omitempty"`
}

type GraphRAGMemoryHit struct {
	Memory  Memory  `json:"memory"`
	Score   float64 `json:"score"`
	Reason  string  `json:"reason,omitempty"`
}

type GraphRAGResponse struct {
	OK         bool                `json:"ok"`
	RealmID    string              `json:"realm_id"`
	Query      string              `json:"query"`
	Tokens     []string            `json:"tokens"`
	Entities   []GraphRAGEntityHit `json:"entities"`
	Memories   []GraphRAGMemoryHit `json:"memories"`
	Principles []Principle         `json:"principles"`
	Decisions  []DecisionRecord    `json:"decisions"`
	Relations  []Relation          `json:"relations"`
	Summary    string              `json:"summary"`
}

type EntityTimelineItem struct {
	Date   string `json:"date"`
	Kind   string `json:"kind"` // decision | memory | meeting | loop
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Status string `json:"status,omitempty"`
}

// EntityPulse captures live reliability, temperature, and two-way leverage for a Star Map node.
type EntityPulse struct {
	EntityID               string               `json:"entity_id"`
	EntityName             string               `json:"entity_name"`
	EntityKind             string               `json:"entity_kind"`
	ReliabilityScore       int                  `json:"reliability_score"`       // 0..100
	HasReliabilityEvidence bool                 `json:"has_reliability_evidence"`
	Temperature            string               `json:"temperature"`             // hot | warm | cool | silent
	DaysSinceLastTouch     int                  `json:"days_since_last_touch"`
	OwedToMeCount          int                  `json:"owed_to_me_count"`
	OverdueCount           int                  `json:"overdue_count"`
	IOweCount              int                  `json:"i_owe_count"`
	RecentMeetingsCount    int                  `json:"recent_meetings_count"`
	RelatedDecisionsCount  int                  `json:"related_decisions_count"`
	RelatedSessionsCount   int                  `json:"related_sessions_count"`
	RiskTag                string               `json:"risk_tag,omitempty"`
	RelationshipHint       string               `json:"relationship_hint"`
	Timeline               []EntityTimelineItem `json:"timeline"`
	ComputedAt             string               `json:"computed_at"`
}

// ==================== Engine 6A: Star Map Domino Risk Simulator ====================

type DominoRequest struct {
	EntityID string `json:"entity_id"`
	Scenario string `json:"scenario,omitempty"` // e.g. "交付延期 2 周" / "生产架构变更"
	RealmID  string `json:"realm_id,omitempty"`
	MaxHops  int    `json:"max_hops,omitempty"` // 1..3, default 3
}

type DominoWaveNode struct {
	EntityID     string   `json:"entity_id"`
	EntityName   string   `json:"entity_name"`
	EntityKind   string   `json:"entity_kind"`
	Hop          int      `json:"hop"`
	Severity     string   `json:"severity"` // critical | high | medium
	RiskScore    int      `json:"risk_score"`
	PathLabels   []string `json:"path_labels"`
	ImpactReason string   `json:"impact_reason"`
	OpenLoops    int      `json:"open_loops,omitempty"`
}

type DominoResponse struct {
	OK                 bool             `json:"ok"`
	SourceEntityID     string           `json:"source_entity_id"`
	SourceEntityName   string           `json:"source_entity_name"`
	Scenario           string           `json:"scenario"`
	BlastRadiusCount   int              `json:"blast_radius_count"`
	ImpactedEntityIDs  []string         `json:"impacted_entity_ids"`
	ImpactedEdgeIDs    []string         `json:"impacted_edge_ids"`
	Waves              []DominoWaveNode `json:"waves"`
	TriggeredRedlines  []string         `json:"triggered_redlines"`
	NotifyPeople       []string         `json:"notify_people"`
	MitigationPlaybook []string         `json:"mitigation_playbook"`
	HeadsUpScript      string           `json:"heads_up_script"`
	SimulatedAt        string           `json:"simulated_at"`
}

// ==================== Engine 2: Standing Orders (Autonomous Mind Reflexes) ====================

type StandingOrder struct {
	ID              string   `json:"id"`
	RealmID         string   `json:"realm_id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	TriggerType     string   `json:"trigger_type"`     // oa_sentinel | gitlab_ci | session_error | loop_overdue | schedule | meeting_redline
	MatchKeywords   []string `json:"match_keywords,omitempty"`
	OverdueMinDays  int      `json:"overdue_min_days,omitempty"`
	ScheduleCron    string   `json:"schedule_cron,omitempty"` // e.g. "FRI 16:00" or "DAILY 08:45"
	AutonomyLevel   string   `json:"autonomy_level"`          // L1 | L2 | L3
	ActionKind      string   `json:"action_kind"`             // preflight_and_push_im | draft_nudge | dispatch_agent | weekly_saydo_digest | push_im_alert
	ActionTemplate  string   `json:"action_template,omitempty"`
	PushIM          bool     `json:"push_im"`
	IMChannel       string   `json:"im_channel,omitempty"` // "" = auto | wechat | dingtalk | telegram
	Enabled         bool     `json:"enabled"`
	BuiltIn         bool     `json:"built_in,omitempty"`
	RunCount        int      `json:"run_count"`
	LastTriggeredAt string   `json:"last_triggered_at,omitempty"`
	LastOutcome     string   `json:"last_outcome,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

type ReflexRunLog struct {
	ID              string   `json:"id"`
	OrderID         string   `json:"order_id"`
	OrderName       string   `json:"order_name"`
	RealmID         string   `json:"realm_id"`
	TriggerType     string   `json:"trigger_type"`
	TriggerSummary  string   `json:"trigger_summary"`
	AutonomyLevel   string   `json:"autonomy_level"`
	ActionKind      string   `json:"action_kind"`
	Status          string   `json:"status"` // executed | drafted | escalated_l3 | pushed_im | skipped | failed
	MatchedRedlines []string `json:"matched_redlines,omitempty"`
	OutputSummary   string   `json:"output_summary"`
	IMPushed        bool     `json:"im_pushed,omitempty"`
	RanAt           string   `json:"ran_at"`
}

// ==================== Engine 5: Counterparty-Aware Style DNA & Ghostwriting ====================

// VoiceSample stores an authentic verbatim message written by the owner to a specific person or audience tier,
// used as high-fidelity few-shot calibration in Style DNA & Ghostwriting.
type VoiceSample struct {
	ID             string `json:"id"`
	RealmID        string `json:"realm_id"`
	TargetEntityID string `json:"target_entity_id,omitempty"`
	TargetName     string `json:"target_name,omitempty"`
	AudienceRole   string `json:"audience_role"` // familiar | team | leadership | vendor | peer
	Channel        string `json:"channel,omitempty"`
	SampleText     string `json:"sample_text"`
	Note           string `json:"note,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type AudienceToneProfile struct {
	Role        string   `json:"role"` // familiar | leadership | vendor | team | peer
	Label       string   `json:"label"`
	Summary     string   `json:"summary"`
	OpeningHint string   `json:"opening_hint"`
	ClosingHint string   `json:"closing_hint"`
	SampleCount int      `json:"sample_count"`
}

type StyleDNAProfile struct {
	RealmID           string                `json:"realm_id"`
	OwnerName         string                `json:"owner_name"`
	CoreStyle         string                `json:"core_style"`
	AvgSentenceChars  int                   `json:"avg_sentence_chars"`
	SignaturePhrases  []string              `json:"signature_phrases"`
	ForbiddenCliches  []string              `json:"forbidden_cliches"`
	SampledUtterances int                   `json:"sampled_utterances"`
	SampledDecisions  int                   `json:"sampled_decisions"`
	VoiceSamples      []VoiceSample         `json:"voice_samples,omitempty"`
	AudienceProfiles  []AudienceToneProfile `json:"audience_profiles"`
	UpdatedAt         string                `json:"updated_at"`
}

type GhostwriteRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	TargetEntityID   string `json:"target_entity_id,omitempty"`
	TargetName       string `json:"target_name,omitempty"`
	AudienceRole     string `json:"audience_role,omitempty"` // auto | familiar | leadership | vendor | team | peer
	Intent           string `json:"intent"`
	Channel          string `json:"channel,omitempty"` // wechat | dingtalk | email | meeting
	PushIM           bool   `json:"push_im,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
}

type GhostwriteVariant struct {
	Tone    string `json:"tone"`  // crisp | diplomatic | firm
	Label   string `json:"label"` // 直接精炼版 | 温和推进版 | 底线施压版
	Content string `json:"content"`
}

type GhostwriteResponse struct {
	OK                bool                `json:"ok"`
	TargetName        string              `json:"target_name,omitempty"`
	InferredRole      string              `json:"inferred_role"`
	RoleLabel         string              `json:"role_label"`
	ContextSignals    []string            `json:"context_signals"`
	TriggeredRedlines []string            `json:"triggered_redlines,omitempty"`
	MatchedSamples    []VoiceSample       `json:"matched_samples,omitempty"`
	Variants          []GhostwriteVariant `json:"variants"`
	StyleNotes        string              `json:"style_notes"`
	IMPushed          bool                `json:"im_pushed,omitempty"`
	IMPushMessage     string              `json:"im_push_message,omitempty"`
	SecurityChannel   string              `json:"security_channel,omitempty"`
	GeneratedAt       string              `json:"generated_at"`
}

// ==================== Engine 6B: Say-Do Gap & Weekly Soul Evolution Radar ====================

type AttentionSlice struct {
	Category string `json:"category"`
	Label    string `json:"label"`
	Count    int    `json:"count"`
	Percent  int    `json:"percent"`
	Accent   string `json:"accent"` // cobalt | orange | mustard | teal
}

type SayDoGapItem struct {
	ID                   string `json:"id"`
	Severity             string `json:"severity"` // high | medium | low
	PrincipleOrGoal      string `json:"principle_or_goal"`
	ActualBehavior       string `json:"actual_behavior"`
	EvidenceSummary      string `json:"evidence_summary"`
	RecommendedReflex    string `json:"recommended_reflex"`
	SuggestedOrderName   string `json:"suggested_order_name,omitempty"`
	SuggestedTriggerType string `json:"suggested_trigger_type,omitempty"`
}

type SayDoGapReport struct {
	OK                 bool             `json:"ok"`
	RealmID            string           `json:"realm_id"`
	WindowDays         int              `json:"window_days"`
	AlignmentScore     int              `json:"alignment_score"` // 0..100
	ScannedSessions    int              `json:"scanned_sessions"`
	ScannedMeetings    int              `json:"scanned_meetings"`
	ScannedDecisions   int              `json:"scanned_decisions"`
	ScannedLoops       int              `json:"scanned_loops"`
	AttentionBreakdown []AttentionSlice `json:"attention_breakdown"`
	Gaps               []SayDoGapItem   `json:"gaps"`
	Wins               []string         `json:"wins"`
	ExecutiveSummary   string           `json:"executive_summary"`
	GeneratedAt        string           `json:"generated_at"`
}

// ==================== Engine 3: Executive War Room Parallel DAG Orchestrator ====================

type WarRoomTrack struct {
	ID          string `json:"id"`
	Role        string `json:"role"`   // graphrag | risk_domino | agent_delegate | executive_synthesis
	Title       string `json:"title"`
	Status      string `json:"status"` // pending | running | completed | failed
	Summary     string `json:"summary,omitempty"`
	SessionKey  string `json:"session_key,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`
}

type WarRoomMission struct {
	ID                string         `json:"id"`
	RealmID           string         `json:"realm_id"`
	Objective         string         `json:"objective"`
	Status            string         `json:"status"` // running | synthesized | failed
	Tracks            []WarRoomTrack `json:"tracks"`
	ExecutiveBrief    string         `json:"executive_brief,omitempty"`
	SpokenSummary     string         `json:"spoken_summary,omitempty"`
	OpeningScript     string         `json:"opening_script,omitempty"`
	KeyRisks          []string       `json:"key_risks,omitempty"`
	RecommendedMoves  []string       `json:"recommended_moves,omitempty"`
	MatchedEntities   []string       `json:"matched_entities,omitempty"`
	TriggeredRedlines []string       `json:"triggered_redlines,omitempty"`
	CreatedAt         string         `json:"created_at"`
	UpdatedAt         string         `json:"updated_at"`
}

type LaunchWarRoomRequest struct {
	RealmID         string `json:"realm_id,omitempty"`
	Objective       string `json:"objective"`
	AutoDispatch    bool   `json:"auto_dispatch,omitempty"`
	BroadcastAvatar bool   `json:"broadcast_avatar,omitempty"`
	PushIM          bool   `json:"push_im,omitempty"`
}

// ==================== Engine 1: Live Meeting Redline Co-Pilot Ear ====================

type MeetingCoPilotRequest struct {
	MeetingID string `json:"meeting_id,omitempty"`
	RealmID   string `json:"realm_id,omitempty"`
	Speaker   string `json:"speaker,omitempty"`
	Text      string `json:"text"`
	Seconds   int    `json:"seconds,omitempty"`
}

type MeetingWhisper struct {
	ID                 string   `json:"id"`
	MeetingID          string   `json:"meeting_id,omitempty"`
	RealmID            string   `json:"realm_id"`
	Seconds            int      `json:"seconds"`
	Speaker            string   `json:"speaker,omitempty"`
	Kind               string   `json:"kind"`     // redline_alert | commitment_detected | speaker_dossier | entity_context
	Severity           string   `json:"severity"` // high | medium | info
	Headline           string   `json:"headline"`
	Detail             string   `json:"detail"`
	MatchedEntities    []string `json:"matched_entities,omitempty"`
	TriggeredRedlines  []string `json:"triggered_redlines,omitempty"`
	DetectedCommitment string   `json:"detected_commitment,omitempty"`
	ReliabilityScore   int      `json:"reliability_score,omitempty"`
	CreatedAt          string   `json:"created_at"`
}

type MeetingCoPilotResponse struct {
	OK       bool             `json:"ok"`
	Whispers []MeetingWhisper `json:"whispers"`
}

// ==================== Outbound Bridge Callbacks (Injected by httpapi) ====================

// IMBridgeSender sends concise proactive alerts/briefings/drafts to connected WeChat/DingTalk/Telegram channels.
type IMBridgeSender func(ctx context.Context, channel, text string) (string, error)

// WarRoomDelegator dispatches a live background Agent session for a War Room engineering/research track.
type WarRoomDelegator func(ctx context.Context, title, prompt, realmID string) (sessionKey, agentID string, err error)
