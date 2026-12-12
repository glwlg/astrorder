package meetings

import "astrorder.dev/app-server/internal/decision"

// MeetingActionItem represents a single follow-up action item extracted from a meeting,
// aligned with personal OfficeTodoItem capabilities (notes, reminders, recurrence, links, calibration).
type MeetingActionItem struct {
	ID               string `json:"id"`
	MeetingID        string `json:"meeting_id"`
	MeetingTitle     string `json:"meeting_title"`
	Text             string `json:"text"`
	Owner            string `json:"owner,omitempty"`
	DueDate          string `json:"due_date,omitempty"`
	Priority         string `json:"priority,omitempty"` // high | medium | low
	Status           string `json:"status"`             // open | done
	Ownership        string `json:"ownership,omitempty"`      // mine | owed_to_me | others
	TrackInInbox     *bool  `json:"track_in_inbox,omitempty"` // false = archive in meeting minutes only, do not push into personal Action Inbox / Open Loops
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

// MeetingTranscriptSegment represents one timestamped speech chunk or inline user note.
type MeetingTranscriptSegment struct {
	ID         string `json:"id"`
	Timestamp  string `json:"timestamp"`
	Seconds    int    `json:"seconds"`
	Speaker    string `json:"speaker,omitempty"`
	ClusterID  string `json:"cluster_id,omitempty"`
	ProfileID  string `json:"profile_id,omitempty"`
	Track      string `json:"track,omitempty"`
	Text       string `json:"text"`
	Kind       string `json:"kind,omitempty"` // "speech" | "note"
	Bookmarked bool   `json:"bookmarked,omitempty"`
}

// MeetingTopic captures an evolving discussion chapter with optional anchor timestamp.
type MeetingTopic struct {
	Timestamp string `json:"timestamp,omitempty"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
}

// MeetingAttachment references a file uploaded via /api/v1/attachments and linked to a meeting.
type MeetingAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	URL       string `json:"url"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// MeetingRecord represents a persisted meeting with live transcript timeline,
// structured minutes, topics, action items, and attached images/documents.
type MeetingRecord struct {
	ID              string                     `json:"id"`
	Title           string                     `json:"title"`
	MeetingDate     string                     `json:"meeting_date"`
	DurationSeconds int                        `json:"duration_seconds,omitempty"`
	ProjectKey      string                     `json:"project_key,omitempty"`
	Workspace       string                     `json:"workspace,omitempty"`
	Participants    []string                   `json:"participants,omitempty"`
	Transcript      string                     `json:"transcript,omitempty"`
	Segments        []MeetingTranscriptSegment `json:"segments,omitempty"`
	MinutesMarkdown string                     `json:"minutes_markdown"`
	Summary         string                     `json:"summary,omitempty"`
	Topics          []MeetingTopic             `json:"topics,omitempty"`
	Decisions       []string                   `json:"decisions,omitempty"`
	Risks           []string                   `json:"risks,omitempty"`
	ActionItems     []MeetingActionItem        `json:"action_items"`
	Attachments     []MeetingAttachment        `json:"attachments,omitempty"`
	Model           string                     `json:"model,omitempty"`
	Completed       *bool                      `json:"completed,omitempty"`
	CreatedAt       string                     `json:"created_at,omitempty"`
	UpdatedAt       string                     `json:"updated_at,omitempty"`
}

// MeetingSettings controls the meeting summarization model selection and live cadence.
type MeetingSettings struct {
	ModelSource              string `json:"model_source"`            // "global" | "provider" | "custom" (legacy)
	ProviderID               string `json:"provider_id,omitempty"`   // AI Provider ID when ModelSource == "provider"
	ProviderName             string `json:"provider_name,omitempty"` // Computed provider name returned to UI
	BaseURL                  string `json:"base_url"`
	APIKey                   string `json:"api_key,omitempty"`
	APIKeyClear              bool   `json:"api_key_clear,omitempty"`
	APIKeySet                bool   `json:"api_key_set"`
	APIKeyPreview            string `json:"api_key_preview,omitempty"`
	Model                    string `json:"model"`
	Reasoning                string `json:"reasoning,omitempty"`
	AutoSummarize            bool   `json:"auto_summarize"`
	AutoSummarizeIntervalSec int    `json:"auto_summarize_interval_sec"` // 20 | 30 | 60
	SummaryStyle             string `json:"summary_style"`               // "concise" | "detailed" | "technical"

	// Computed effective runtime state returned to UI
	EffectiveModel        string `json:"effective_model,omitempty"`
	EffectiveProviderName string `json:"effective_provider_name,omitempty"`
	EffectiveConfigured   bool   `json:"effective_configured"`
	GlobalModel           string `json:"global_model,omitempty"`
	GlobalProviderName    string `json:"global_provider_name,omitempty"`
	GlobalConfigured      bool   `json:"global_configured"`
	OwnerName             string `json:"owner_name,omitempty"`
}

// SettingsTestResponse reports live connectivity for the meeting summary model.
type SettingsTestResponse struct {
	OK        bool   `json:"ok"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// SummarizeRequest is accepted by POST /api/v1/meetings/summarize.
type SummarizeRequest struct {
	Title               string              `json:"title,omitempty"`
	MeetingDate         string              `json:"meeting_date,omitempty"`
	Participants        []string            `json:"participants,omitempty"`
	Transcript          string              `json:"transcript"`
	ExtraNotes          string              `json:"extra_notes,omitempty"`
	Mode                string              `json:"mode,omitempty"` // "llm" (default) or "prompt_only"
	SummaryStyle        string              `json:"summary_style,omitempty"`
	Incremental         bool                `json:"incremental,omitempty"`
	NewTranscript       string              `json:"new_transcript,omitempty"`
	PreviousSummary     string              `json:"previous_summary,omitempty"`
	PreviousTopics      []MeetingTopic      `json:"previous_topics,omitempty"`
	PreviousDecisions   []string            `json:"previous_decisions,omitempty"`
	PreviousRisks       []string            `json:"previous_risks,omitempty"`
	PreviousActionItems []MeetingActionItem `json:"previous_action_items,omitempty"`
	Force               bool                `json:"force,omitempty"`
}

// SummarizeResponse is returned by POST /api/v1/meetings/summarize.
type SummarizeResponse struct {
	OK              bool                         `json:"ok"`
	Mode            string                       `json:"mode"` // "llm" | "prompt_only"
	LLMConfigured   bool                         `json:"llm_configured"`
	Model           string                       `json:"model,omitempty"`
	Title           string                       `json:"title"`
	Summary         string                       `json:"summary"`
	Topics          []MeetingTopic               `json:"topics"`
	Decisions       []string                     `json:"decisions"`
	Risks           []string                     `json:"risks"`
	ActionItems     []MeetingActionItem          `json:"action_items"`
	MinutesMarkdown string                       `json:"minutes_markdown"`
	AssembledPrompt string                       `json:"assembled_prompt"`
	Message         string                       `json:"message,omitempty"`
	SkippedNoop     bool                         `json:"skipped_noop,omitempty"`
	RetryNeeded     bool                         `json:"retry_needed,omitempty"`
	Triage          *decision.MeetingGateVerdict `json:"triage,omitempty"`
}

// ActionItemPatchRequest updates a single action item inside a persisted meeting.
type ActionItemPatchRequest struct {
	MeetingID        string  `json:"meeting_id"`
	ItemID           string  `json:"item_id"`
	Status           *string `json:"status,omitempty"`
	Text             *string `json:"text,omitempty"`
	Owner            *string `json:"owner,omitempty"`
	DueDate          *string `json:"due_date,omitempty"`
	Priority         *string `json:"priority,omitempty"`
	Ownership        *string `json:"ownership,omitempty"`
	TrackInInbox     *bool   `json:"track_in_inbox,omitempty"`
	ProjectKey       *string `json:"project_key,omitempty"`
	Note             *string `json:"note,omitempty"`
	LinkedSessionKey *string `json:"linked_session_key,omitempty"`
	SourcePath       *string `json:"source_path,omitempty"`
	ReminderAt       *string `json:"reminder_at,omitempty"`
	ReminderChannel  *string `json:"reminder_channel,omitempty"`
	ReminderTarget   *string `json:"reminder_target,omitempty"`
	Recurrence       *string `json:"recurrence,omitempty"`
}

// ActionItemFeedbackRequest records one-click decision calibration on a meeting action item.
type ActionItemFeedbackRequest struct {
	MeetingID        string `json:"meeting_id"`
	ItemID           string `json:"item_id"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason,omitempty"`
	Note             string `json:"note,omitempty"`
	ApplyTodoEffect  *bool  `json:"apply_todo_effect,omitempty"`
	NotifyHub        *bool  `json:"notify_hub,omitempty"`
	TargetSessionKey string `json:"target_session_key,omitempty"`
}
