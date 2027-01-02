package noosphere

const (
	BasePath = "/api/v1/noosphere"

	PrefIdentity      = "noosphere:identity"
	PrefRealms        = "noosphere:realms"
	PrefEntities      = "noosphere:entities"
	PrefRelations     = "noosphere:relations"
	PrefMemories      = "noosphere:memories"
	PrefPrinciples    = "noosphere:principles"
	PrefProposals     = "noosphere:proposals"
	PrefMeta          = "noosphere:meta"
	PrefSQLMigratedV1 = "noosphere:sql_migrated_v1"

	VaultSchemaVersion = "astrorder.noosphere.v2"

	maxProposals = 300
)

// Identity captures the owner's enduring digital-self profile, voice, and worldview.
type Identity struct {
	OwnerName       string   `json:"owner_name"`
	Tagline         string   `json:"tagline,omitempty"`
	Bio             string   `json:"bio,omitempty"`
	VoiceStyle      string   `json:"voice_style,omitempty"`
	CoreValues      []string `json:"core_values,omitempty"`
	PrimaryLanguage string   `json:"primary_language,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// WorkspaceMount binds an optional filesystem workspace to a Realm as an external knowledge mount.
type WorkspaceMount struct {
	Label        string `json:"label"`
	Workspace    string `json:"workspace"`
	ConnectionID string `json:"connection_id,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
}

// Realm isolates a distinct sphere of the user's life (e.g. Work, Investing, Family, Personal Creation).
type Realm struct {
	ID                string           `json:"id"`
	Slug              string           `json:"slug"`
	Name              string           `json:"name"`
	Subtitle          string           `json:"subtitle,omitempty"`
	Description       string           `json:"description,omitempty"`
	Accent            string           `json:"accent"`    // cobalt | orange | teal | mustard | indigo | slate
	Isolation         string           `json:"isolation"` // strict | shared
	ProjectTags         []string         `json:"project_tags,omitempty"`
	ProjectNames        []string         `json:"project_names,omitempty"`
	WorkspaceMounts     []WorkspaceMount `json:"workspace_mounts,omitempty"`
	ManagedWorkspace    string           `json:"managed_workspace,omitempty"`
	ManagedConnectionID string           `json:"managed_connection_id,omitempty"`
	AutoInjectCapsule   bool             `json:"auto_inject_capsule"`
	AutoAssimilate    bool             `json:"auto_assimilate"`
	Sensitivity       string           `json:"sensitivity,omitempty"` // normal | high
	SortOrder         int              `json:"sort_order"`
	Archived          bool             `json:"archived,omitempty"`
	CreatedAt         string           `json:"created_at"`
	UpdatedAt         string           `json:"updated_at"`
}

// Entity is a universal node in the user's personal world model (people, orgs, projects, systems, assets, goals, concepts).
type Entity struct {
	ID                string         `json:"id"`
	RealmID           string         `json:"realm_id"`
	Kind              string         `json:"kind"` // person | org | project | system | asset | goal | concept | place | habit
	Name              string         `json:"name"`
	Aliases           []string       `json:"aliases,omitempty"`
	Summary           string         `json:"summary,omitempty"`
	Status            string         `json:"status,omitempty"` // active | watch | blocked | done | archived
	Importance        int            `json:"importance"`       // 1..5
	IsSelf            bool           `json:"is_self,omitempty"`
	Attributes        map[string]any `json:"attributes,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	LinkedProject      string         `json:"linked_project,omitempty"`
	LinkedSessionKeys  []string       `json:"linked_session_keys,omitempty"`
	LinkedPaths        []string       `json:"linked_paths,omitempty"`
	ReplaceLinkedPaths bool           `json:"replace_linked_paths,omitempty"`
	ReplaceAttributes  bool           `json:"replace_attributes,omitempty"`
	SourceRef          string         `json:"source_ref,omitempty"` // dedupe key for imports
	FirstSeenAt       string         `json:"first_seen_at,omitempty"`
	LastActiveAt      string         `json:"last_active_at,omitempty"`
	CreatedAt         string         `json:"created_at"`
	UpdatedAt         string         `json:"updated_at"`
}

// Relation is a typed, time-evolving directional link between two entities.
type Relation struct {
	ID        string `json:"id"`
	RealmID   string `json:"realm_id"`
	FromID    string `json:"from_id"`
	ToID      string `json:"to_id"`
	Rel       string `json:"rel"`
	Label     string `json:"label,omitempty"`
	Weight    int    `json:"weight"` // 1..5
	Note      string `json:"note,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	SourceRef string `json:"source_ref,omitempty"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Provenance tracks where a memory, principle, or proposal originated so nothing hallucinates ungrounded facts.
type Provenance struct {
	SourceType  string `json:"source_type,omitempty"` // manual | session | meeting | todo_feedback | import | mirror
	SourceID    string `json:"source_id,omitempty"`
	SourceTitle string `json:"source_title,omitempty"`
	SourcePath  string `json:"source_path,omitempty"`
	Quote       string `json:"quote,omitempty"`
}

// Memory is an episodic life trace, decision, insight, or milestone forming the user's Chronicle.
type Memory struct {
	ID               string     `json:"id"`
	RealmID          string     `json:"realm_id"`
	Kind             string     `json:"kind"` // decision | event | insight | commitment | preference | milestone | note
	Title            string     `json:"title"`
	Content          string     `json:"content"`
	Impact           string     `json:"impact"`           // high | medium | low
	Status           string     `json:"status,omitempty"` // active (default) | superseded | resolved
	SupersedesID     string     `json:"supersedes_id,omitempty"`
	SupersededByID   string     `json:"superseded_by_id,omitempty"`
	SupersededReason string     `json:"superseded_reason,omitempty"`
	OccurredAt       string     `json:"occurred_at"`
	ScheduledDate    string     `json:"scheduled_date,omitempty"`
	TimeRange        string     `json:"time_range,omitempty"`
	TimeBlocking     bool       `json:"time_blocking,omitempty"`
	EntityIDs        []string   `json:"entity_ids,omitempty"`
	Tags             []string   `json:"tags,omitempty"`
	Provenance       Provenance `json:"provenance,omitempty"`
	Pinned           bool       `json:"pinned,omitempty"`
	SourceRef        string     `json:"source_ref,omitempty"`
	CreatedAt        string     `json:"created_at"`
	UpdatedAt        string     `json:"updated_at"`
}

// Principle is an explicit rule of judgment, redline, boundary, or voice pattern in the user's Mind Codex.
type Principle struct {
	ID                string   `json:"id"`
	RealmID           string   `json:"realm_id,omitempty"` // empty => universal across all realms
	Category          string   `json:"category"`           // redline | heuristic | boundary | voice | value
	Title             string   `json:"title"`
	Statement         string   `json:"statement"`
	Rationale         string   `json:"rationale,omitempty"`
	Confidence        float64  `json:"confidence"` // 0.1..1.0
	EvidenceCount     int      `json:"evidence_count"`
	EvidenceMemoryIDs []string `json:"evidence_memory_ids,omitempty"`
	Tags              []string `json:"tags,omitempty"`
	Active            bool     `json:"active"`
	SourceRef         string   `json:"source_ref,omitempty"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
}

// Proposal is a candidate entity, relation, memory, principle, or project_binding distilled from live Astrorder signals,
// awaiting 1-click user confirmation so the digital self grows cleanly without noise pollution.
type Proposal struct {
	ID         string         `json:"id"`
	RealmID    string         `json:"realm_id"`
	Kind       string         `json:"kind"`   // entity | relation | memory | principle | project_binding
	Status     string         `json:"status"` // pending | accepted | dismissed
	Title      string         `json:"title"`
	Summary    string         `json:"summary"`
	Confidence float64        `json:"confidence"`
	DedupeKey  string         `json:"dedupe_key,omitempty"`
	Payload    map[string]any `json:"payload,omitempty"`
	Provenance Provenance     `json:"provenance,omitempty"`
	CreatedAt  string         `json:"created_at"`
	ResolvedAt string         `json:"resolved_at,omitempty"`
}

// Meta holds Noosphere engine telemetry like last assimilation and V3 proactive cycle timestamps.
type Meta struct {
	LastAssimilatedAt           string            `json:"last_assimilated_at,omitempty"`
	LastAutoRunAt               string            `json:"last_auto_run_at,omitempty"`
	LastImportedAt              string            `json:"last_imported_at,omitempty"`
	LastDreamedAt               string            `json:"last_dreamed_at,omitempty"`
	LastMorningBriefAt          string            `json:"last_morning_brief_at,omitempty"`
	LastMorningWarmedAt         string            `json:"last_morning_warmed_at,omitempty"`
	LastMorningDeliveredAt      string            `json:"last_morning_delivered_at,omitempty"`
	LastEveningBriefAt          string            `json:"last_evening_brief_at,omitempty"`
	RealmLastDreamedAt          map[string]string `json:"realm_last_dreamed_at,omitempty"`
	RealmLastMorningBriefAt     map[string]string `json:"realm_last_morning_brief_at,omitempty"`
	RealmLastMorningWarmedAt    map[string]string `json:"realm_last_morning_warmed_at,omitempty"`
	RealmLastMorningDeliveredAt map[string]string `json:"realm_last_morning_delivered_at,omitempty"`
	RealmLastEveningBriefAt     map[string]string `json:"realm_last_evening_brief_at,omitempty"`
	TotalConfirmed              int               `json:"total_confirmed"`
	TotalDismissed              int               `json:"total_dismissed"`
}

// LiveSessionLink is a lightweight projection of an active/recent Astrorder session associated with a Realm.
type LiveSessionLink struct {
	Key         string `json:"key"`
	AgentID     string `json:"agent_id"`
	SessionID   string `json:"session_id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	ProjectName string `json:"project_name,omitempty"`
	UpdatedAt   string `json:"updated_at"`
}

// LiveTodoLink is a lightweight projection of an open personal or meeting todo associated with a Realm.
type LiveTodoLink struct {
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

// OverviewStats summarizes the current depth and vitality of the user's Noosphere.
type OverviewStats struct {
	RealmCount            int                `json:"realm_count"`
	EntityCount           int                `json:"entity_count"`
	RelationCount         int                `json:"relation_count"`
	MemoryCount           int                `json:"memory_count"`
	PrincipleCount        int                `json:"principle_count"`
	PendingProposals      int                `json:"pending_proposals"`
	LiveSessionCount      int                `json:"live_session_count"`
	OpenTodoCount         int                `json:"open_todo_count"`
	SyncScore             float64            `json:"sync_score"` // 0..100 vitality/alignment gauge
	RealmVitality         map[string]float64 `json:"realm_vitality,omitempty"`
	RealCalibrationRate   float64            `json:"real_calibration_rate,omitempty"`
	CalibratedDecisions   int                `json:"calibrated_decisions,omitempty"`
	DueDecisionCount      int                `json:"due_decision_count,omitempty"`
	PendingPreFlightCount int                `json:"pending_preflight_count,omitempty"`
	OpenLoopCount         int                `json:"open_loop_count,omitempty"`
	UnreadSelfMessages    int                `json:"unread_self_messages,omitempty"`
	SelfDraftCount        int                `json:"self_draft_count,omitempty"`
	SelfLatestThoughtAt   int64              `json:"self_latest_thought_at,omitempty"`
}

// CrossRealmScheduleHint carries a privacy-safe, title-and-date-only time conflict hint
// from another Realm, Action Inbox, or Meeting Action Items so Life/Panoramic views can prevent
// scheduling clashes without exposing sensitive body text across Realms.
type CrossRealmScheduleHint struct {
	Source        string `json:"source"` // "realm_memory" | "todo" | "meeting_action"
	RealmID       string `json:"realm_id,omitempty"`
	RealmName     string `json:"realm_name,omitempty"`
	Accent        string `json:"accent,omitempty"`
	Title         string `json:"title"`
	DateLabel     string `json:"date_label,omitempty"`
	ScheduledDate string `json:"scheduled_date,omitempty"`
	TimeRange     string `json:"time_range,omitempty"`
	Priority      string `json:"priority,omitempty"`
}

// ScheduleRadarResponse is returned by GET /api/v1/noosphere/schedule-radar and mind.schedule.
type ScheduleRadarResponse struct {
	OK          bool                     `json:"ok"`
	RealmID     string                   `json:"realm_id"`
	Days        int                      `json:"days"`
	Items       []CrossRealmScheduleHint `json:"items"`
	GeneratedAt string                   `json:"generated_at"`
}

// OverviewResponse is returned by GET /api/v1/noosphere/overview.
type OverviewResponse struct {
	OK                  bool                     `json:"ok"`
	ActiveRealmID       string                   `json:"active_realm_id"` // "" means panoramic all-realms view
	Identity            Identity                 `json:"identity"`
	Meta                Meta                     `json:"meta"`
	Realms              []Realm                  `json:"realms"`
	Entities            []Entity                 `json:"entities"`
	Relations           []Relation               `json:"relations"`
	Memories            []Memory                 `json:"memories"`
	Principles          []Principle              `json:"principles"`
	Proposals           []Proposal               `json:"proposals"`
	LiveSessions        []LiveSessionLink        `json:"live_sessions"`
	LiveTodos           []LiveTodoLink           `json:"live_todos"`
	CrossRealmConflicts []CrossRealmScheduleHint `json:"cross_realm_conflicts"`
	Mounts              []ToolMount              `json:"mounts"`
	ConnectorsCount     int                      `json:"connectors_count"`
	PreFlightPacks      []PreFlightPack          `json:"preflight_packs"`
	VaultChecksum       string                   `json:"vault_checksum,omitempty"`
	Stats               OverviewStats            `json:"stats"`
	GeneratedAt         string                   `json:"generated_at"`
}

// MindCapsuleResponse is returned by GET /api/v1/noosphere/capsule and mind.capsule.
type MindCapsuleResponse struct {
	OK             bool           `json:"ok"`
	RealmID        string         `json:"realm_id,omitempty"`
	RealmName      string         `json:"realm_name,omitempty"`
	Isolation      string         `json:"isolation,omitempty"`
	Text           string         `json:"text"`
	CharCount      int            `json:"char_count"`
	PrincipleCount int            `json:"principle_count"`
	EntityCount    int            `json:"entity_count"`
	RelationCount  int            `json:"relation_count,omitempty"`
	MemoryCount    int            `json:"memory_count"`
	SectionChars   map[string]int `json:"section_chars,omitempty"`
	Principles     []Principle    `json:"principles,omitempty"`
	Entities       []Entity       `json:"entities,omitempty"`
	Relations      []Relation     `json:"relations,omitempty"`
	Memories       []Memory       `json:"memories,omitempty"`
}

// VaultSnapshot is the portable, model-agnostic "Soul Capsule" export/import format.
type VaultSnapshot struct {
	Schema     string          `json:"schema"`
	ExportedAt string          `json:"exported_at"`
	Checksum   string          `json:"checksum"`
	Identity   Identity        `json:"identity"`
	Realms     []Realm         `json:"realms"`
	Entities   []Entity        `json:"entities"`
	Relations  []Relation      `json:"relations"`
	Memories   []Memory        `json:"memories"`
	Principles []Principle     `json:"principles"`
	Knowledge  []KnowledgeItem `json:"knowledge,omitempty"`
	Meta       Meta            `json:"meta"`
}

// AssimilateRequest configures a sensory assimilation sweep.
type AssimilateRequest struct {
	RealmID    string `json:"realm_id,omitempty"`
	Since      string `json:"since,omitempty"`       // e.g. "7d", "48h", RFC3339
	AutoCommit bool   `json:"auto_commit,omitempty"` // if true, immediately commit high-confidence items
	Limit      int    `json:"limit,omitempty"`
}

// AssimilateResponse summarizes newly distilled proposals/memories.
type AssimilateResponse struct {
	OK               bool       `json:"ok"`
	RealmID          string     `json:"realm_id,omitempty"`
	CreatedProposals int        `json:"created_proposals"`
	SkippedExisting  int        `json:"skipped_existing"`
	ScannedFeedbacks int        `json:"scanned_feedbacks"`
	ScannedMeetings  int        `json:"scanned_meetings"`
	ScannedSessions  int        `json:"scanned_sessions"`
	Proposals        []Proposal `json:"proposals"`
	AssimilatedAt    string     `json:"assimilated_at"`
}

// MirrorRequest asks the user's Noosphere to reason through a question/situation as their calibrated digital self.
type MirrorRequest struct {
	RealmID          string `json:"realm_id,omitempty"`
	Prompt           string `json:"prompt"`
	Mode             string `json:"mode,omitempty"` // llm | local
	ProviderID       string `json:"provider_id,omitempty"`
	Model            string `json:"model,omitempty"`
	SaveAsMemory     bool   `json:"save_as_memory,omitempty"`
	AllowExternalLLM bool   `json:"allow_external_llm,omitempty"`
}

// MirrorResponse returns the digital-self reasoning, matched principles/entities/memories, and optional saved memory.
type MirrorResponse struct {
	OK                      bool        `json:"ok"`
	Mode                    string      `json:"mode"` // llm | local
	LLMConfigured           bool        `json:"llm_configured"`
	Model                   string      `json:"model,omitempty"`
	RealmID                 string      `json:"realm_id,omitempty"`
	RealmName               string      `json:"realm_name,omitempty"`
	Answer                  string      `json:"answer"`
	MatchedPrinciples       []Principle `json:"matched_principles"`
	MatchedEntities         []Entity    `json:"matched_entities"`
	MatchedMemories         []Memory    `json:"matched_memories"`
	CapsulePrompt           string      `json:"capsule_prompt"`
	SavedMemory             *Memory     `json:"saved_memory,omitempty"`
	SecurityChannel         string      `json:"security_channel,omitempty"`          // local_only | masked_gateway | external_unmasked
	SecurityBlockedExternal bool        `json:"security_blocked_external,omitempty"` // true when sensitive realm guarded unmasked external LLM
	SecurityWarning         string      `json:"security_warning,omitempty"`
}

// CaptureRequest drops a quick thought, event, decision, or voice note into the Chronicle.
type CaptureRequest struct {
	RealmID          string   `json:"realm_id,omitempty"`
	Kind             string   `json:"kind,omitempty"` // note | decision | insight | event | milestone | commitment | preference
	Title            string   `json:"title,omitempty"`
	Content          string   `json:"content"`
	Impact           string   `json:"impact,omitempty"`
	Status           string   `json:"status,omitempty"`
	SupersedesID     string   `json:"supersedes_id,omitempty"`
	SupersedesRef    string   `json:"supersedes_ref,omitempty"`
	SupersededReason string   `json:"superseded_reason,omitempty"`
	OccurredAt       string   `json:"occurred_at,omitempty"`
	ScheduledDate    string   `json:"scheduled_date,omitempty"`
	TimeRange        string   `json:"time_range,omitempty"`
	TimeBlocking     bool     `json:"time_blocking,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	EntityIDs        []string `json:"entity_ids,omitempty"`
	EntityRefs       []string `json:"entity_refs,omitempty"`
	Pinned           bool     `json:"pinned,omitempty"`
	SourceRef        string   `json:"source_ref,omitempty"`
}

// BatchEntityInput allows Agents to attach a symbolic `ref` (e.g. "person:glw")
// that relations and memories in the same batch can reference before native IDs exist.
type BatchEntityInput struct {
	Ref               string         `json:"ref,omitempty"`
	ID                string         `json:"id,omitempty"`
	RealmID           string         `json:"realm_id,omitempty"`
	Kind              string         `json:"kind"`
	Name              string         `json:"name"`
	Aliases           []string       `json:"aliases,omitempty"`
	Summary           string         `json:"summary,omitempty"`
	Status            string         `json:"status,omitempty"`
	Importance        int            `json:"importance,omitempty"`
	IsSelf            bool           `json:"is_self,omitempty"`
	Attributes        map[string]any `json:"attributes,omitempty"`
	Tags              []string       `json:"tags,omitempty"`
	LinkedProject     string         `json:"linked_project,omitempty"`
	LinkedSessionKeys []string       `json:"linked_session_keys,omitempty"`
	LinkedPaths       []string       `json:"linked_paths,omitempty"`
	SourceRef         string         `json:"source_ref,omitempty"`
}

// BatchRelationInput accepts either native entity IDs or symbolic `ref` / entity names.
type BatchRelationInput struct {
	ID        string `json:"id,omitempty"`
	RealmID   string `json:"realm_id,omitempty"`
	From      string `json:"from,omitempty"` // alias for from_id / ref / entity name
	FromID    string `json:"from_id,omitempty"`
	To        string `json:"to,omitempty"` // alias for to_id / ref / entity name
	ToID      string `json:"to_id,omitempty"`
	Rel       string `json:"rel"`
	Label     string `json:"label,omitempty"`
	Weight    int    `json:"weight,omitempty"`
	Note      string `json:"note,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	SourceRef string `json:"source_ref,omitempty"`
}

// BatchMemoryInput accepts entity_refs / entity_ids and resolves them against upserted or existing entities.
type BatchMemoryInput struct {
	ID               string     `json:"id,omitempty"`
	RealmID          string     `json:"realm_id,omitempty"`
	Kind             string     `json:"kind,omitempty"`
	Title            string     `json:"title"`
	Content          string     `json:"content"`
	Impact           string     `json:"impact,omitempty"`
	Status           string     `json:"status,omitempty"`
	SupersedesID     string     `json:"supersedes_id,omitempty"`
	SupersedesRef    string     `json:"supersedes_ref,omitempty"`
	SupersededReason string     `json:"superseded_reason,omitempty"`
	OccurredAt       string     `json:"occurred_at,omitempty"`
	ScheduledDate    string     `json:"scheduled_date,omitempty"`
	TimeRange        string     `json:"time_range,omitempty"`
	TimeBlocking     bool       `json:"time_blocking,omitempty"`
	EntityIDs        []string   `json:"entity_ids,omitempty"`
	EntityRefs       []string   `json:"entity_refs,omitempty"`
	Tags             []string   `json:"tags,omitempty"`
	Provenance       Provenance `json:"provenance,omitempty"`
	Pinned           bool       `json:"pinned,omitempty"`
	SourceRef        string     `json:"source_ref,omitempty"`
}

// EntityDetailRelation is a 1-hop relation enriched with the neighbor entity's name and kind.
type EntityDetailRelation struct {
	Relation
	Direction  string `json:"direction"` // outgoing | incoming
	OtherID    string `json:"other_id"`
	OtherName  string `json:"other_name"`
	OtherKind  string `json:"other_kind,omitempty"`
	OtherRef   string `json:"other_ref,omitempty"`
}

// EntityDetailResponse is returned by mind.entities.get for fast single-star inspection without loading full overview.
type EntityDetailResponse struct {
	OK        bool                   `json:"ok"`
	Entity    Entity                 `json:"entity"`
	Relations []EntityDetailRelation `json:"relations"`
	Memories  []Memory               `json:"memories"`
}

// BatchResolveProposalsRequest accepts or dismisses multiple proposals in one atomic call.
type BatchResolveProposalsRequest struct {
	RealmID    string   `json:"realm_id,omitempty"`
	IDs        []string `json:"ids,omitempty"`
	AllPending bool     `json:"all_pending,omitempty"`
	Action     string   `json:"action"` // accept | dismiss
}

// BatchResolveProposalsResponse reports batch proposal resolution outcomes.
type BatchResolveProposalsResponse struct {
	OK        bool       `json:"ok"`
	Action    string     `json:"action"`
	Resolved  int        `json:"resolved"`
	Skipped   int        `json:"skipped"`
	FailedIDs []string   `json:"failed_ids,omitempty"`
	Proposals []Proposal `json:"proposals,omitempty"`
}

// BatchRequest lets an Agent atomically & idempotently migrate or sync identity, realms,
// entities, relations, principles, memories, and L2 knowledge in a single call.
type BatchRequest struct {
	DefaultRealmID string               `json:"realm_id,omitempty"`
	Identity       *Identity            `json:"identity,omitempty"`
	Realms         []Realm              `json:"realms,omitempty"`
	Entities       []BatchEntityInput   `json:"entities,omitempty"`
	Relations      []BatchRelationInput `json:"relations,omitempty"`
	Principles     []Principle          `json:"principles,omitempty"`
	Memories       []BatchMemoryInput   `json:"memories,omitempty"`
	Knowledge      []KnowledgeItem      `json:"knowledge,omitempty"`
}

// BatchEntitySummary provides concise entity attribution for chat sync receipts.
type BatchEntitySummary struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	RealmID string `json:"realm_id"`
}

// BatchResponse summarizes what was upserted and returns the symbolic ref -> entity ID map.
type BatchResponse struct {
	OK                 bool                 `json:"ok"`
	RealmID            string               `json:"realm_id,omitempty"`
	IdentityUpdated    bool                 `json:"identity_updated,omitempty"`
	RealmsUpserted     int                  `json:"realms_upserted"`
	EntitiesUpserted   int                  `json:"entities_upserted"`
	RelationsUpserted  int                  `json:"relations_upserted"`
	PrinciplesUpserted int                  `json:"principles_upserted"`
	MemoriesUpserted   int                  `json:"memories_upserted"`
	KnowledgeUpserted  int                  `json:"knowledge_upserted,omitempty"`
	Entities           []BatchEntitySummary `json:"entities,omitempty"`
	RefMap             map[string]string    `json:"ref_map,omitempty"`
	Warnings           []string             `json:"warnings,omitempty"`
}

// KnowledgeItem represents an L2 Engineering Experience, Troubleshooting Pattern, Technical Guide,
// Project Rule, or Reference entry stored in SQLite (`noosphere_knowledge`).
// L2 Knowledge is strictly on-demand (NEVER auto-injected into Mind Capsules or normal sessions).
type KnowledgeItem struct {
	ID             string     `json:"id"`
	RealmID        string     `json:"realm_id"`
	ProjectKey     string     `json:"project_key,omitempty"`
	TopicKey       string     `json:"topic_key,omitempty"`
	Kind           string     `json:"kind"` // experience | pattern | guide | project_rule | reference
	Title          string     `json:"title"`
	L0Summary      string     `json:"l0_summary"`
	L1Overview     string     `json:"l1_overview,omitempty"`
	Body           string     `json:"body"`
	Tags           []string   `json:"tags,omitempty"`
	Status         string     `json:"status"` // active | stale | superseded
	SupersedesID   string     `json:"supersedes_id,omitempty"`
	SupersededByID string     `json:"superseded_by_id,omitempty"`
	SourceRef      string     `json:"source_ref,omitempty"`
	Provenance     Provenance `json:"provenance,omitempty"`
	VerifiedAt     string     `json:"verified_at"`
	CreatedAt      string     `json:"created_at"`
	UpdatedAt      string     `json:"updated_at"`
}

// KnowledgeFilter scopes listing queries against the L2 Knowledge Vault.
type KnowledgeFilter struct {
	RealmID    string `json:"realm_id,omitempty"`
	ProjectKey string `json:"project_key,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Status     string `json:"status,omitempty"` // active | stale | superseded | all | ""
	Query      string `json:"query,omitempty"`
	Limit      int    `json:"limit,omitempty"`
}

// RecallRequest configures a unified RRF hybrid recall across L1 cognitive memory and L2 Knowledge.
type RecallRequest struct {
	Query        string `json:"query"`
	RealmID      string `json:"realm_id,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Workspace    string `json:"workspace,omitempty"`
	Layer        string `json:"layer,omitempty"`         // all (default) | l1 | l2
	Detail       string `json:"detail,omitempty"`        // l0 (default) | l1 | full
	IncludeStale bool   `json:"include_stale,omitempty"` // default false
	Limit        int    `json:"limit,omitempty"`         // default 8
}

// RecallHit is one progressively-detailed ranked hit from unified RRF Hybrid Recall.
type RecallHit struct {
	ID           string   `json:"id"`
	ItemType     string   `json:"item_type"` // entity | memory | principle | knowledge
	Layer        string   `json:"layer"`     // l1 | l2
	Kind         string   `json:"kind"`
	RealmID      string   `json:"realm_id"`
	ProjectKey   string   `json:"project_key,omitempty"`
	TopicKey     string   `json:"topic_key,omitempty"`
	Title        string   `json:"title"`
	L0Summary    string   `json:"l0_summary"`
	L1Overview   string   `json:"l1_overview,omitempty"`
	Body         string   `json:"body,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Status       string   `json:"status"`
	VerifiedAt   string   `json:"verified_at,omitempty"`
	UpdatedAt    string   `json:"updated_at"`
	Score        float64  `json:"score"`
	MatchReasons []string `json:"match_reasons,omitempty"`
}

// RecallResponse is returned by POST /api/v1/noosphere/recall and mind.recall.
type RecallResponse struct {
	OK             bool        `json:"ok"`
	Query          string      `json:"query"`
	RealmID        string      `json:"realm_id"`
	ProjectKey     string      `json:"project_key"`
	Mode           string      `json:"mode"` // hybrid_vector_fts_graph | fts_graph | vector_graph | empty_query
	EmbeddingModel string      `json:"embedding_model"`
	Hits           []RecallHit `json:"hits"`
	Summary        string      `json:"summary"`
}

// EmbeddingIndexStatus reports coverage and model metadata for the SQLite vector index.
type EmbeddingIndexStatus struct {
	OK            bool           `json:"ok"`
	Configured    bool           `json:"configured"`
	ProviderName  string         `json:"provider_name,omitempty"`
	Model         string         `json:"model,omitempty"`
	Dims          int            `json:"dims,omitempty"`
	IndexedTotal  int            `json:"indexed_total"`
	ExpectedTotal int            `json:"expected_total"`
	ByType        map[string]int `json:"by_type,omitempty"`
	Reindexing    bool           `json:"reindexing"`
	LastError     string         `json:"last_error,omitempty"`
}

// EmbeddingReindexResult summarizes a synchronous or forced vector reindex sweep.
type EmbeddingReindexResult struct {
	OK      bool                 `json:"ok"`
	Indexed int                  `json:"indexed"`
	Skipped int                  `json:"skipped"`
	Failed  int                  `json:"failed"`
	Model   string               `json:"model"`
	Dims    int                  `json:"dims"`
	Status  EmbeddingIndexStatus `json:"status"`
}
