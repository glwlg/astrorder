package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
)

// --- Meetings & Recording Types (verified against app-server-go/internal/meetings & internal/audio) ---

// MeetingActionItem represents a follow-up action item extracted from a meeting.
type MeetingActionItem struct {
	ID               string `json:"id"`
	MeetingID        string `json:"meeting_id"`
	MeetingTitle     string `json:"meeting_title"`
	Text             string `json:"text"`
	Owner            string `json:"owner,omitempty"`
	DueDate          string `json:"due_date,omitempty"`
	Priority         string `json:"priority,omitempty"` // high | medium | low
	Status           string `json:"status"`             // open | done
	Ownership        string `json:"ownership,omitempty"`
	TrackInInbox     *bool  `json:"track_in_inbox,omitempty"`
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
	Kind       string `json:"kind,omitempty"` // speech | note
	Bookmarked bool   `json:"bookmarked,omitempty"`
}

// MeetingTopic represents a discussion chapter inside structured meeting minutes.
type MeetingTopic struct {
	Timestamp string `json:"timestamp,omitempty"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
}

// MeetingAttachment references an audio or document attachment linked to a meeting.
type MeetingAttachment struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	URL       string `json:"url"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// MeetingRecord matches GET/POST /api/v1/meetings records.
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

// MeetingSummarizeRequest matches POST /api/v1/meetings/summarize.
type MeetingSummarizeRequest struct {
	Title               string              `json:"title,omitempty"`
	MeetingDate         string              `json:"meeting_date,omitempty"`
	Participants        []string            `json:"participants,omitempty"`
	Transcript          string              `json:"transcript"`
	ExtraNotes          string              `json:"extra_notes,omitempty"`
	Mode                string              `json:"mode,omitempty"` // llm | prompt_only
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

// MeetingSummarizeResponse matches POST /api/v1/meetings/summarize.
type MeetingSummarizeResponse struct {
	OK              bool                `json:"ok"`
	Mode            string              `json:"mode"`
	LLMConfigured   bool                `json:"llm_configured"`
	Model           string              `json:"model,omitempty"`
	Title           string              `json:"title"`
	Summary         string              `json:"summary"`
	Topics          []MeetingTopic      `json:"topics,omitempty"`
	Decisions       []string            `json:"decisions,omitempty"`
	Risks           []string            `json:"risks,omitempty"`
	ActionItems     []MeetingActionItem `json:"action_items,omitempty"`
	MinutesMarkdown string              `json:"minutes_markdown"`
	AssembledPrompt string              `json:"assembled_prompt,omitempty"`
	Message         string              `json:"message,omitempty"`
	SkippedNoop     bool                `json:"skipped_noop,omitempty"`
	RetryNeeded     bool                `json:"retry_needed,omitempty"`
}

// MeetingActionItemPatchRequest matches PATCH /api/v1/meetings/action-items.
type MeetingActionItemPatchRequest struct {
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

// MeetingActionItemFeedbackRequest matches POST /api/v1/meetings/action-items/feedback.
type MeetingActionItemFeedbackRequest struct {
	MeetingID        string `json:"meeting_id"`
	ItemID           string `json:"item_id"`
	Decision         string `json:"decision"`
	Reason           string `json:"reason,omitempty"`
	Note             string `json:"note,omitempty"`
	ApplyTodoEffect  *bool  `json:"apply_todo_effect,omitempty"`
	NotifyHub        *bool  `json:"notify_hub,omitempty"`
	TargetSessionKey string `json:"target_session_key,omitempty"`
}

// MeetingSettings matches GET/PUT /api/v1/meetings/settings.
type MeetingSettings struct {
	ModelSource              string `json:"model_source"` // global | provider | custom
	ProviderID               string `json:"provider_id,omitempty"`
	ProviderName             string `json:"provider_name,omitempty"`
	BaseURL                  string `json:"base_url,omitempty"`
	APIKey                   string `json:"api_key,omitempty"`
	APIKeyClear              bool   `json:"api_key_clear,omitempty"`
	APIKeySet                bool   `json:"api_key_set,omitempty"`
	APIKeyPreview            string `json:"api_key_preview,omitempty"`
	Model                    string `json:"model,omitempty"`
	Reasoning                string `json:"reasoning,omitempty"`
	AutoSummarize            bool   `json:"auto_summarize"`
	AutoSummarizeIntervalSec int    `json:"auto_summarize_interval_sec"`
	SummaryStyle             string `json:"summary_style"` // concise | detailed | technical
	EffectiveModel           string `json:"effective_model,omitempty"`
	EffectiveProviderName    string `json:"effective_provider_name,omitempty"`
	EffectiveConfigured      bool   `json:"effective_configured,omitempty"`
	GlobalModel              string `json:"global_model,omitempty"`
	GlobalProviderName       string `json:"global_provider_name,omitempty"`
	GlobalConfigured         bool   `json:"global_configured,omitempty"`
	OwnerName                string `json:"owner_name,omitempty"`
}

// MeetingSettingsTestResponse matches POST /api/v1/meetings/settings/test.
type MeetingSettingsTestResponse struct {
	OK        bool   `json:"ok"`
	Model     string `json:"model,omitempty"`
	LatencyMs int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// NativeRecordingSegment is a live finalized utterance from backend native recording.
type NativeRecordingSegment struct {
	ID         string  `json:"id"`
	StartSec   float64 `json:"start_sec"`
	EndSec     float64 `json:"end_sec"`
	Text       string  `json:"text"`
	Speaker    string  `json:"speaker,omitempty"`
	ClusterID  string  `json:"cluster_id,omitempty"`
	ProfileID  string  `json:"profile_id,omitempty"`
	Track      string  `json:"track,omitempty"`
	Bookmarked bool    `json:"bookmarked,omitempty"`
}

// NativeRecordingStartRequest matches POST /api/v1/audio/native-recording/start.
type NativeRecordingStartRequest struct {
	Mode        string `json:"mode,omitempty"`         // dual | system | mic
	CompanionID string `json:"companion_id,omitempty"` // "" (auto) | "local" | companion ID
	MeetingID   string `json:"meeting_id,omitempty"`
	Title       string `json:"title,omitempty"`
	OffsetSec   int    `json:"offset_sec,omitempty"`
}

// NativeRecordingStatus matches GET/POST /api/v1/audio/native-recording/*.
type NativeRecordingStatus struct {
	State          string                   `json:"state"` // idle | recording | paused | stopping
	SessionID      string                   `json:"session_id,omitempty"`
	MeetingID      string                   `json:"meeting_id,omitempty"`
	Title          string                   `json:"title,omitempty"`
	Mode           string                   `json:"mode,omitempty"`
	EffectiveMode  string                   `json:"effective_mode,omitempty"`
	CompanionID    string                   `json:"companion_id,omitempty"`
	CompanionName  string                   `json:"companion_name,omitempty"`
	VadEngine      string                   `json:"vad_engine,omitempty"`
	ElapsedSeconds int                      `json:"elapsed_seconds"`
	RMS            float64                  `json:"rms"`
	LiveText       string                   `json:"live_text,omitempty"`
	LiveStartSec   int                      `json:"live_start_sec,omitempty"`
	SegmentCount   int                      `json:"segment_count"`
	Segments        []NativeRecordingSegment `json:"segments,omitempty"`
	Notices         []string                 `json:"notices,omitempty"`
	AudioAttachment *MeetingAttachment       `json:"audio_attachment,omitempty"`
	Completed       bool                     `json:"completed,omitempty"`
	LastError       string                   `json:"last_error,omitempty"`
}

// NativeDictationStopResult matches POST /api/v1/audio/native-dictation/stop.
type NativeDictationStopResult struct {
	OK          bool    `json:"ok"`
	Text        string  `json:"text"`
	DurationSec float64 `json:"duration_sec"`
}

// AudioCompanionInfo matches items in GET /api/v1/audio/companions.
type AudioCompanionInfo struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Hostname             string `json:"hostname,omitempty"`
	Platform             string `json:"platform,omitempty"`
	Version              string `json:"version,omitempty"`
	SystemAudioSupported bool   `json:"system_audio_supported"`
	MicSupported         bool   `json:"mic_supported"`
	ConnectedAt          string `json:"connected_at"`
	LastSeenAt           string `json:"last_seen_at"`
	Capturing            bool   `json:"capturing"`
	CaptureMode          string `json:"capture_mode,omitempty"`
}

// AudioCompanionsResponse matches GET /api/v1/audio/companions.
type AudioCompanionsResponse struct {
	Companions                []AudioCompanionInfo `json:"companions"`
	BinaryAvailable           bool                 `json:"binary_available"`
	PreferredVoiceCompanionID string               `json:"preferred_voice_companion_id,omitempty"`
}

// AudioPluginStatus matches GET/PUT /api/v1/audio/local-plugin, voiceprint-plugin, tts-plugin.
type AudioPluginStatus struct {
	Name                 string   `json:"name,omitempty"`
	Enabled              bool     `json:"enabled"`
	State                string   `json:"state,omitempty"` // disabled | installing | ready | running | starting | stopping | error
	Available            bool     `json:"available,omitempty"`
	Progress             *float64 `json:"progress,omitempty"`
	Error                string   `json:"error,omitempty"`
	PID                  int      `json:"pid,omitempty"`
	Device               string   `json:"device,omitempty"`
	Model                string   `json:"model,omitempty"`
	VADModel             string   `json:"vad_model,omitempty"`
	ProfileCount         int      `json:"profile_count,omitempty"`
	SystemAudioSupported bool     `json:"system_audio_supported,omitempty"`
}

// SpeakerEnrollSessionRequest matches JSON POST /api/v1/audio/speaker-profiles.
type SpeakerEnrollSessionRequest struct {
	Name      string `json:"name"`
	SessionID string `json:"session_id"`
	ClusterID string `json:"cluster_id,omitempty"`
	SegmentID string `json:"segment_id,omitempty"`
}

// NoosphereMeetingWhisper matches V4 Live Meeting Redline Co-Pilot whispers.
type NoosphereMeetingWhisper struct {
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

// NoosphereMeetingCoPilotRequest matches POST /api/v1/noosphere/meeting-copilot.
type NoosphereMeetingCoPilotRequest struct {
	MeetingID string `json:"meeting_id,omitempty"`
	RealmID   string `json:"realm_id,omitempty"`
	Speaker   string `json:"speaker,omitempty"`
	Text      string `json:"text"`
	Seconds   int    `json:"seconds,omitempty"`
}

// SpeakerProfile matches GET/POST/PATCH /api/v1/audio/speaker-profiles.
type SpeakerProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	SampleCount int    `json:"sample_count"`
	Dim         int    `json:"dim"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// MeetingTranscribeResponse matches POST /api/v1/audio/transcribe-meeting.
type MeetingTranscribeResponse struct {
	SessionID       string                     `json:"session_id"`
	Text            string                     `json:"text"`
	DurationSeconds float64                    `json:"duration_seconds"`
	VadEngine       string                     `json:"vad_engine"`
	VoiceprintReady bool                       `json:"voiceprint_ready"`
	Segments        []MeetingTranscriptSegment `json:"segments"`
	AudioAttachment *MeetingAttachment         `json:"audio_attachment,omitempty"`
}

// --- Meetings API Methods ---

// ListMeetings fetches all persisted meeting records via GET /api/v1/meetings.
func (c *Client) ListMeetings(ctx context.Context) ([]MeetingRecord, error) {
	var res struct {
		Items []MeetingRecord `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/meetings", nil, &res)
	return res.Items, err
}

// GetMeeting looks up a single meeting record by ID from GET /api/v1/meetings.
func (c *Client) GetMeeting(ctx context.Context, id string) (MeetingRecord, error) {
	items, err := c.ListMeetings(ctx)
	if err != nil {
		return MeetingRecord{}, err
	}
	for _, m := range items {
		if m.ID == id {
			return m, nil
		}
	}
	return MeetingRecord{}, &APIError{Status: http.StatusNotFound, Detail: fmt.Sprintf("meeting %q not found", id)}
}

// SaveMeeting creates or updates a meeting record via POST /api/v1/meetings.
func (c *Client) SaveMeeting(ctx context.Context, record MeetingRecord) (MeetingRecord, error) {
	var res MeetingRecord
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/meetings", record, &res)
	return res, err
}

// DeleteMeeting removes a meeting record via DELETE /api/v1/meetings?id=...
func (c *Client) DeleteMeeting(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/meetings?id="+url.QueryEscape(id), nil, nil)
}

// SummarizeMeeting generates or updates structured minutes via POST /api/v1/meetings/summarize.
func (c *Client) SummarizeMeeting(ctx context.Context, req MeetingSummarizeRequest) (MeetingSummarizeResponse, error) {
	var res MeetingSummarizeResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/meetings/summarize", req, &res)
	return res, err
}

// TriageMeeting evaluates whether incremental transcript changes warrant action updates via POST /api/v1/meetings/triage.
func (c *Client) TriageMeeting(ctx context.Context, title, previousSummary, newTranscript string, existingActionCount int) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/meetings/triage", map[string]any{
		"title":                 title,
		"previous_summary":      previousSummary,
		"new_transcript":        newTranscript,
		"existing_action_count": existingActionCount,
	}, &res)
	return res, err
}

// ListMeetingActionItems lists meeting action items via GET /api/v1/meetings/action-items.
// Pass status "open", "done", or "" / "all" for all items.
func (c *Client) ListMeetingActionItems(ctx context.Context, status string) ([]MeetingActionItem, int, error) {
	pathStr := "/api/v1/meetings/action-items"
	if s := strings.TrimSpace(status); s != "" && s != "all" {
		pathStr += "?status=" + url.QueryEscape(s)
	}
	var res struct {
		Items     []MeetingActionItem `json:"items"`
		OpenCount int                 `json:"open_count"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, res.OpenCount, err
}

// PatchMeetingActionItem updates fields on a meeting action item via PATCH /api/v1/meetings/action-items.
func (c *Client) PatchMeetingActionItem(ctx context.Context, req MeetingActionItemPatchRequest) (MeetingActionItem, error) {
	var res MeetingActionItem
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/meetings/action-items", req, &res)
	return res, err
}

// ToggleMeetingActionItem toggles a meeting action item between "done" and "open" via PATCH /api/v1/meetings/action-items.
func (c *Client) ToggleMeetingActionItem(ctx context.Context, meetingID, itemID string, done bool) (MeetingActionItem, error) {
	st := "open"
	if done {
		st = "done"
	}
	return c.PatchMeetingActionItem(ctx, MeetingActionItemPatchRequest{
		MeetingID: meetingID,
		ItemID:    itemID,
		Status:    &st,
	})
}

// DeleteMeetingActionItem deletes a meeting action item via DELETE /api/v1/meetings/action-items.
func (c *Client) DeleteMeetingActionItem(ctx context.Context, meetingID, itemID string) error {
	q := url.Values{}
	if meetingID != "" {
		q.Set("meeting_id", meetingID)
	}
	q.Set("item_id", itemID)
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/meetings/action-items?"+q.Encode(), nil, nil)
}

// SubmitMeetingActionFeedback records decision calibration via POST /api/v1/meetings/action-items/feedback.
func (c *Client) SubmitMeetingActionFeedback(ctx context.Context, req MeetingActionItemFeedbackRequest) (MeetingActionItem, error) {
	var res struct {
		OK   bool              `json:"ok"`
		Item MeetingActionItem `json:"item"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/meetings/action-items/feedback", req, &res)
	return res.Item, err
}

// GetMeetingSettings fetches GET /api/v1/meetings/settings.
func (c *Client) GetMeetingSettings(ctx context.Context) (MeetingSettings, error) {
	var res MeetingSettings
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/meetings/settings", nil, &res)
	return res, err
}

// SaveMeetingSettings updates PUT /api/v1/meetings/settings.
func (c *Client) SaveMeetingSettings(ctx context.Context, settings MeetingSettings) (MeetingSettings, error) {
	var res MeetingSettings
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/meetings/settings", settings, &res)
	return res, err
}

// TestMeetingSettings probes connectivity via POST /api/v1/meetings/settings/test.
func (c *Client) TestMeetingSettings(ctx context.Context, settings *MeetingSettings) (MeetingSettingsTestResponse, error) {
	var payload any = map[string]any{}
	if settings != nil {
		payload = settings
	}
	var res MeetingSettingsTestResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/meetings/settings/test", payload, &res)
	return res, err
}

// --- Native Recording, Dictation & Audio Companions APIs ---

// GetNativeRecordingStatus fetches GET /api/v1/audio/native-recording/status.
func (c *Client) GetNativeRecordingStatus(ctx context.Context) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/native-recording/status", nil, &res)
	return res, err
}

// StartNativeRecording starts backend-owned WASAPI/companion recording via POST /api/v1/audio/native-recording/start.
func (c *Client) StartNativeRecording(ctx context.Context, req NativeRecordingStartRequest) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-recording/start", req, &res)
	return res, err
}

// PauseNativeRecording pauses active recording via POST /api/v1/audio/native-recording/pause.
func (c *Client) PauseNativeRecording(ctx context.Context) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-recording/pause", map[string]any{}, &res)
	return res, err
}

// ResumeNativeRecording resumes paused recording via POST /api/v1/audio/native-recording/resume.
func (c *Client) ResumeNativeRecording(ctx context.Context) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-recording/resume", map[string]any{}, &res)
	return res, err
}

// BookmarkNativeRecording bookmarks the current live segment via POST /api/v1/audio/native-recording/bookmark.
func (c *Client) BookmarkNativeRecording(ctx context.Context) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-recording/bookmark", map[string]any{}, &res)
	return res, err
}

// StopNativeRecording stops active recording via POST /api/v1/audio/native-recording/stop.
func (c *Client) StopNativeRecording(ctx context.Context) (NativeRecordingStatus, error) {
	var res NativeRecordingStatus
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-recording/stop", map[string]any{}, &res)
	return res, err
}

// StartNativeDictation starts native microphone dictation via POST /api/v1/audio/native-dictation/start.
func (c *Client) StartNativeDictation(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-dictation/start", map[string]any{}, nil)
}

// StopNativeDictation stops dictation and returns transcribed text via POST /api/v1/audio/native-dictation/stop.
func (c *Client) StopNativeDictation(ctx context.Context) (NativeDictationStopResult, error) {
	var res NativeDictationStopResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/native-dictation/stop", map[string]any{}, &res)
	return res, err
}

// ListAudioCompanions lists connected remote Audio Companions via GET /api/v1/audio/companions.
func (c *Client) ListAudioCompanions(ctx context.Context) (AudioCompanionsResponse, error) {
	var res AudioCompanionsResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/companions", nil, &res)
	return res, err
}

// SetPreferredVoiceCompanion persists the preferred remote audio companion ID for voice input
// via PUT /api/v1/audio/companions/preference (empty string restores automatic selection).
func (c *Client) SetPreferredVoiceCompanion(ctx context.Context, companionID string) (string, error) {
	var res struct {
		OK                        bool   `json:"ok"`
		PreferredVoiceCompanionID string `json:"preferred_voice_companion_id"`
	}
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/audio/companions/preference", map[string]any{
		"companion_id": strings.TrimSpace(companionID),
	}, &res)
	return res.PreferredVoiceCompanionID, err
}

// CompanionDownloadURL returns the backend URL for downloading astrorder-companion.exe.
func (c *Client) CompanionDownloadURL() string {
	return c.ResolveURL("/api/v1/audio/companion/download")
}

// MeetingAudioURL resolves a meeting audio attachment URL against BaseURL.
func (c *Client) MeetingAudioURL(attachmentURL string) string {
	return c.ResolveURL(attachmentURL)
}

// FetchMeetingAudio downloads authenticated audio bytes for a meeting attachment URL.
func (c *Client) FetchMeetingAudio(ctx context.Context, pathOrURL string) ([]byte, error) {
	return c.FetchBytes(ctx, pathOrURL)
}

// GetLocalVoicePlugin fetches GET /api/v1/audio/local-plugin.
func (c *Client) GetLocalVoicePlugin(ctx context.Context) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/local-plugin", nil, &res)
	return res, err
}

// SetLocalVoicePlugin toggles PUT /api/v1/audio/local-plugin.
func (c *Client) SetLocalVoicePlugin(ctx context.Context, enabled bool) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/audio/local-plugin", map[string]any{"enabled": enabled}, &res)
	return res, err
}

// GetVoiceprintPlugin fetches GET /api/v1/audio/voiceprint-plugin.
func (c *Client) GetVoiceprintPlugin(ctx context.Context) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/voiceprint-plugin", nil, &res)
	return res, err
}

// SetVoiceprintPlugin toggles PUT /api/v1/audio/voiceprint-plugin.
func (c *Client) SetVoiceprintPlugin(ctx context.Context, enabled bool) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/audio/voiceprint-plugin", map[string]any{"enabled": enabled}, &res)
	return res, err
}

// GetLocalTTSPlugin fetches GET /api/v1/audio/tts-plugin.
func (c *Client) GetLocalTTSPlugin(ctx context.Context) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/tts-plugin", nil, &res)
	return res, err
}

// SetLocalTTSPlugin toggles PUT /api/v1/audio/tts-plugin.
func (c *Client) SetLocalTTSPlugin(ctx context.Context, enabled bool) (AudioPluginStatus, error) {
	var res AudioPluginStatus
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/audio/tts-plugin", map[string]any{"enabled": enabled}, &res)
	return res, err
}

// GetTTSConfig fetches GET /api/v1/audio/tts-config.
func (c *Client) GetTTSConfig(ctx context.Context) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/tts-config", nil, &res)
	return res, err
}

// UpdateTTSConfig updates PUT /api/v1/audio/tts-config.
func (c *Client) UpdateTTSConfig(ctx context.Context, patch map[string]any) (map[string]any, error) {
	var res map[string]any
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/audio/tts-config", patch, &res)
	return res, err
}

// ListSpeakerProfiles fetches GET /api/v1/audio/speaker-profiles.
func (c *Client) ListSpeakerProfiles(ctx context.Context) ([]SpeakerProfile, error) {
	var res struct {
		Items []SpeakerProfile `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/audio/speaker-profiles", nil, &res)
	return res.Items, err
}

// RenameSpeakerProfile renames a speaker profile via PATCH /api/v1/audio/speaker-profiles.
func (c *Client) RenameSpeakerProfile(ctx context.Context, id, name string) (SpeakerProfile, error) {
	var res SpeakerProfile
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/audio/speaker-profiles", map[string]any{"id": id, "name": name}, &res)
	return res, err
}

// DeleteSpeakerProfile removes a speaker profile via DELETE /api/v1/audio/speaker-profiles?id=...
func (c *Client) DeleteSpeakerProfile(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/audio/speaker-profiles?id="+url.QueryEscape(id), nil, nil)
}

// EnrollSpeakerProfileFromSession enrolls a speaker voiceprint from a live/diarized session via JSON POST /api/v1/audio/speaker-profiles.
func (c *Client) EnrollSpeakerProfileFromSession(ctx context.Context, req SpeakerEnrollSessionRequest) (SpeakerProfile, error) {
	var res SpeakerProfile
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/audio/speaker-profiles", req, &res)
	return res, err
}

func audioMIMEForFileName(fileName string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))) {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a", ".mp4":
		return "audio/mp4"
	case ".webm":
		return "audio/webm"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	default:
		return "audio/wav"
	}
}

func writeMultipartAudioFile(mw *multipart.Writer, fieldName, fileName string, data []byte) error {
	base := filepath.Base(strings.TrimSpace(fileName))
	if base == "" || base == "." || base == "/" {
		base = "meeting.wav"
	}
	safeName := strings.NewReplacer(`"`, "_", "\r", "", "\n", "").Replace(base)
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, safeName))
	hdr.Set("Content-Type", audioMIMEForFileName(base))
	pw, err := mw.CreatePart(hdr)
	if err != nil {
		return err
	}
	_, err = pw.Write(data)
	return err
}

// EnrollSpeakerProfileFromAudio enrolls a speaker voiceprint from an uploaded audio sample via multipart POST /api/v1/audio/speaker-profiles.
func (c *Client) EnrollSpeakerProfileFromAudio(ctx context.Context, name, fileName string, data []byte) (SpeakerProfile, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("name", strings.TrimSpace(name)); err != nil {
		return SpeakerProfile{}, err
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = "sample.wav"
	}
	if err := writeMultipartAudioFile(mw, "file", fileName, data); err != nil {
		return SpeakerProfile{}, err
	}
	if err := mw.Close(); err != nil {
		return SpeakerProfile{}, err
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/audio/speaker-profiles", &buf, mw.FormDataContentType(), 24<<20)
	if err != nil {
		return SpeakerProfile{}, err
	}
	var res SpeakerProfile
	if err := json.Unmarshal(raw, &res); err != nil {
		return SpeakerProfile{}, err
	}
	return res, nil
}

// TranscribeMeetingAudio uploads an audio file for diarized meeting transcription via POST /api/v1/audio/transcribe-meeting.
func (c *Client) TranscribeMeetingAudio(ctx context.Context, fileName string, data []byte) (MeetingTranscribeResponse, error) {
	return c.TranscribeMeetingAudioWithOpts(ctx, fileName, data, false)
}

// TranscribeMeetingAudioWithOpts uploads an audio file for diarized meeting transcription via
// POST /api/v1/audio/transcribe-meeting, optionally skipping server-side attachment creation
// when re-transcribing an already-attached recording.
func (c *Client) TranscribeMeetingAudioWithOpts(ctx context.Context, fileName string, data []byte, skipAttachment bool) (MeetingTranscribeResponse, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if strings.TrimSpace(fileName) == "" {
		fileName = "meeting.wav"
	}
	if err := writeMultipartAudioFile(mw, "file", fileName, data); err != nil {
		return MeetingTranscribeResponse{}, err
	}
	if err := mw.Close(); err != nil {
		return MeetingTranscribeResponse{}, err
	}
	endpoint := "/api/v1/audio/transcribe-meeting"
	if skipAttachment {
		endpoint += "?skip_attachment=1"
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, endpoint, &buf, mw.FormDataContentType(), 24<<20)
	if err != nil {
		return MeetingTranscribeResponse{}, err
	}
	var res MeetingTranscribeResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		return MeetingTranscribeResponse{}, err
	}
	return res, nil
}

// TranscribeAudioFile uploads an audio file for single-shot transcription via POST /api/v1/audio/transcriptions.
func (c *Client) TranscribeAudioFile(ctx context.Context, fileName string, data []byte) (string, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if strings.TrimSpace(fileName) == "" {
		fileName = "meeting.wav"
	}
	if err := writeMultipartAudioFile(mw, "file", fileName, data); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/audio/transcriptions", &buf, mw.FormDataContentType(), 26<<20)
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", err
	}
	return res.Text, nil
}

// ListNoosphereMeetingWhispers fetches GET /api/v1/noosphere/meeting-copilot.
func (c *Client) ListNoosphereMeetingWhispers(ctx context.Context, meetingID string) ([]NoosphereMeetingWhisper, error) {
	p := "/api/v1/noosphere/meeting-copilot"
	if id := strings.TrimSpace(meetingID); id != "" {
		p += "?meeting_id=" + url.QueryEscape(id)
	}
	var res struct {
		Items    []NoosphereMeetingWhisper `json:"items"`
		Whispers []NoosphereMeetingWhisper `json:"whispers"`
	}
	err := c.doJSON(ctx, http.MethodGet, p, nil, &res)
	if len(res.Items) > 0 {
		return res.Items, err
	}
	return res.Whispers, err
}

// EvaluateNoosphereMeetingCoPilot posts a transcript chunk to POST /api/v1/noosphere/meeting-copilot.
func (c *Client) EvaluateNoosphereMeetingCoPilot(ctx context.Context, req NoosphereMeetingCoPilotRequest) ([]NoosphereMeetingWhisper, error) {
	var res struct {
		OK       bool                      `json:"ok"`
		Whispers []NoosphereMeetingWhisper `json:"whispers"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/noosphere/meeting-copilot", req, &res)
	return res.Whispers, err
}
