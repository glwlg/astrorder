// Package meetings implements the native MyGo Braun ET66 Meetings, Recording,
// Remote Audio Companion & Audio Waveform Player workbench (`meetings` + `workspace-meetings`).
package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// CapsuleCallbacks connects Meetings recording controls with the shell's Floating Recording Capsule.
type CapsuleCallbacks struct {
	// OnRecordingStatus notifies the shell whenever native recording state/telemetry updates.
	// userInitiated is true when started or resumed by an explicit user action.
	OnRecordingStatus func(status api.NativeRecordingStatus, userInitiated bool)
	// OnToggleCapsule shows or hides the Floating Recording Capsule when the user clicks the capsule button.
	OnToggleCapsule func()
	// IsCapsuleVisible reports whether the Floating Recording Capsule is currently visible.
	IsCapsuleVisible func() bool
}

type speakerOverride struct {
	Speaker   string
	ProfileID string
	ClusterID string
	Cleared   bool
}

// Page owns the complete native MyGo Meetings, Recording, Audio Companion & Waveform Player workbench.
type Page struct {
	store  *state.Store
	client *api.Client

	// Guarded shared state (mutated by background HTTP/audio goroutines and read via snapshot in View).
	mu                      sync.RWMutex
	capsuleCB               CapsuleCallbacks
	segmentSpeakerOverrides map[string]speakerOverride
	clusterSpeakerOverrides map[string]speakerOverride
	initialized             bool
	meetingsLoaded          bool
	loadingMeetings         bool
	loadingCompanions       bool
	loadingActions          bool
	loadingSettings         bool
	loadingProviders        bool
	fetchingModels          bool
	recordingBusy           bool
	transcribingFile        bool
	uploadingAttachments    bool
	enrollingSpeaker        bool
	restartingVoice         bool
	summarizing             bool
	finalizingSummary       bool
	triaging                bool
	savingMeeting           bool
	testingSettings         bool
	savingSettings          bool
	lastError               string
	autoSaveStatus          string // "" | "saving" | "saved" | "error"
	lastSavedAt             string
	lastSyncedAt            string
	lastAutoSumAt           time.Time
	lastSumChars            int
	lastPluginPoll          time.Time
	lastWhisperSegCnt       int
	diarizationSessionID    string
	activeLiveMeetingID     string
	pendingFinalFull        *api.MeetingRecord
	lastQuickRecordAt       time.Time
	lastQuickRecordState    string
	dismissedRecoveryKey    string
	meetings                []api.MeetingRecord
	recording            api.NativeRecordingStatus
	lastRecPoll          time.Time
	recordingPolling     bool
	companions           []api.AudioCompanionInfo
	companionBinaryOK    bool
	networkCfg           api.NetworkConfig
	globalActionItems    []api.MeetingActionItem
	globalOpenActions    int
	settings             api.MeetingSettings
	settingsTestResult   *api.MeetingSettingsTestResponse
	aiProviders          []api.AIProviderPublic
	localVoicePlugin     api.AudioPluginStatus
	voiceprintPlugin     api.AudioPluginStatus
	localTTSPlugin       api.AudioPluginStatus
	speakerProfiles      []api.SpeakerProfile
	whispers             []api.NoosphereMeetingWhisper
	triageResult         map[string]any
	triageMeetingID      string
	pendingSyncSelected  bool
	pendingClearSelected bool
	pendingSyncSettings  bool
	pendingSyncPairing   bool
	pendingSelectID      string
	syncedCaptureMode    string
	syncedCompanionID    string
	syncedMeetingID      string
	syncedMeetingTitle   string
	syncedSummaryStyle   string

	// Audio waveform player (owns its own internal lock)
	player *waveformPlayer

	// UI-thread-only view & input state (read/written exclusively inside View or synchronously before first View).
	activeTab             string // TabMinutes | TabTranscript | TabActions | TabSettings
	sidebarCollapsed      bool
	statusFilter          string // FilterAll | FilterRecording | FilterPending | FilterCompleted
	sortBy                string // SortByDate | SortByDuration | SortByTitle
	searchQuery           string
	selectedMeetingID     string
	confirmDeleteID       string
	renamingMeetingID     string
	renameMeetingDraft    string
	selectedCompanionID   string // "" / "local" or remote companion ID
	preferredVoiceCompID  string // preferred remote companion ID for voice input dictation
	captureMode           string // CaptureDual | CaptureSystem | CaptureMic
	companionModalOpen    bool
	modelConfigModalOpen  bool
	dispatchModalOpen     bool
	dispatchTitle         string
	dispatchPayload       string
	dispatchSearch        string
	pairingServerURL      string
	pairingToken          string
	pairingDeviceLabel    string
	selectedAudioIdx      int
	highlightedSegmentID  string
	docTab                string // "structured" | "transcript" | "markdown"
	editingSummary        bool
	editDirty             bool
	editDirtyAt           time.Time
	minutesEditMode       bool
	exportScope           string // ExportScopeMinutes | ExportScopeTranscript | ExportScopeCombined
	workspacePickerOpen   bool
	editTitle             string
	editDate              string
	editParticipants      string
	editProjectKey        string
	editWorkspace         string
	editNotes             string
	editMarkdown          string
	blankTitle            string
	blankPasteMode        bool
	blankPasteDraft       string
	followScroll          bool
	transcriptViewMode    string // "timestamped" | "plain"
	transcriptSearch      string
	transcriptSpeakerFilt   string
	speakerBatchRename      string
	speakerBatchSaveVp      bool
	showAllSingletons       bool
	editingSegID          string
	editingSegText        string
	editingSpeakerSegID   string
	editingSpeakerOrig    string
	editingSpeakerText    string
	editingSpeakerBatch   bool
	editingSpeakerSaveVp  bool
	quickNoteDraft        string
	actionsScopeAll       bool
	actionsStatusFilter   string // "all" | "open" | "done"
	actionsSearch         string
	actionsPriorityFilt   string // "" | "high" | "medium" | "low"
	actionsTrackedOnly    bool
	addingAction          bool
	newActionText         string
	newActionOwner        string
	newActionDue          string
	newActionPriority     string
	newActionTrackInbox   bool
	editingActionID       string
	editActionText        string
	editActionOwner       string
	editActionDue         string
	editActionPriority    string
	settingsModelSource   string
	settingsProviderID    string
	settingsBaseURL       string
	settingsAPIKey        string
	settingsModel         string
	settingsOwnerName     string
	settingsSummaryStyle  string
	settingsAutoSummarize bool
	settingsAutoInterval  string
	enrollSpeakerName     string
	renamingProfileID     string
	renameProfileDraft    string
	confirmDeleteProfID   string

	// Persistent UI handles & markdown options
	waveHandle    ui.Handle
	mdOpts        markdown.Options
	mdDark        bool
	mdInitialized bool

	// Services & testable platform hooks
	svcMu               sync.RWMutex
	services            ui.Services
	hasServices         bool
	openExternalFn      func(string, ui.Services) error
	pickAudioFileFn     func() (pickedFile, error)
	pickAttachFilesFn   func() ([]pickedFile, error)
	pickSpeakerSampleFn func() (pickedFile, error)
	saveFileFn          func(title, suggestedName, ext string, data []byte) (bool, string, error)
}

// NewPage constructs a Meetings workbench Page wired to store and client.
func NewPage(store *state.Store, client *api.Client) *Page {
	if store == nil {
		store = state.NewStore()
	}
	return &Page{
		store:                   store,
		client:                  client,
		player:                  newWaveformPlayer(),
		segmentSpeakerOverrides: make(map[string]speakerOverride),
		clusterSpeakerOverrides: make(map[string]speakerOverride),
		activeTab:               TabMinutes,
		docTab:                  "structured",
		statusFilter:            FilterAll,
		sortBy:               SortByDate,
		captureMode:          CaptureDual,
		pairingDeviceLabel:   "公司笔记本",
		exportScope:          ExportScopeMinutes,
		followScroll:         true,
		transcriptViewMode:   "timestamped",
		actionsStatusFilter:  "all",
		newActionPriority:    "medium",
		newActionTrackInbox:  true,
		settingsModelSource:  "global",
		settingsSummaryStyle: "concise",
		settingsAutoInterval: "30",
		syncedCaptureMode:    CaptureDual,
		syncedSummaryStyle:   "concise",
		openExternalFn:       bridge.OpenExternal,
		pickAudioFileFn:      defaultPickAudioFile,
		pickAttachFilesFn:    defaultPickAttachmentFiles,
		pickSpeakerSampleFn:  defaultPickAudioFile,
		saveFileFn:           defaultSaveFile,
	}
}

// Close releases active audio stream resources.
func (p *Page) Close() {
	if p == nil {
		return
	}
	if p.player != nil {
		p.player.close()
	}
}

// SetTab switches the right-hand detail sub-tab (`minutes`, `transcript`, `actions`, `settings`).
func (p *Page) SetTab(tab string) {
	if p == nil {
		return
	}
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case TabMinutes, TabTranscript, TabActions, TabSettings:
		p.activeTab = strings.ToLower(strings.TrimSpace(tab))
	default:
		p.activeTab = TabMinutes
	}
	if p.activeTab == TabActions {
		p.refreshActionItemsAsync()
	} else if p.activeTab == TabSettings {
		p.refreshSettingsAndPluginsAsync()
		p.refreshAIProvidersAsync()
	}
	p.invalidate()
}

// OpenCompanionModal opens the Remote Audio Companion modal and refreshes connected companions.
func (p *Page) OpenCompanionModal() {
	if p == nil {
		return
	}
	p.companionModalOpen = true
	p.refreshCompanionsAsync()
	p.refreshNetworkConfigAsync()
	p.invalidate()
}

// OpenModelConfigModal opens the quick summary model & local voice/voiceprint popover modal.
func (p *Page) OpenModelConfigModal() {
	if p == nil {
		return
	}
	p.modelConfigModalOpen = true
	p.refreshSettingsAndPluginsAsync()
	p.refreshAIProvidersAsync()
	p.invalidate()
}

// SetCapsuleCallbacks registers the shell's Floating Recording Capsule hooks on this Meetings page.
func (p *Page) SetCapsuleCallbacks(cb CapsuleCallbacks) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.capsuleCB = cb
	rec := cloneRecordingStatus(p.recording)
	p.mu.Unlock()
	if cb.OnRecordingStatus != nil && isRecordingState(rec.State) {
		cb.OnRecordingStatus(rec, false)
	}
}

func (p *Page) notifyRecordingStatus(st api.NativeRecordingStatus, userInitiated bool) {
	if p == nil {
		return
	}
	p.mu.RLock()
	fn := p.capsuleCB.OnRecordingStatus
	p.mu.RUnlock()
	if fn != nil {
		fn(cloneRecordingStatus(st), userInitiated)
	}
}

func (p *Page) toggleCapsuleFromUI() {
	if p == nil {
		return
	}
	p.mu.RLock()
	fn := p.capsuleCB.OnToggleCapsule
	p.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (p *Page) isCapsuleVisible() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	fn := p.capsuleCB.IsCapsuleVisible
	p.mu.RUnlock()
	if fn != nil {
		return fn()
	}
	return false
}

// RecordingStatus returns a thread-safe snapshot of the current native recording status.
func (p *Page) RecordingStatus() api.NativeRecordingStatus {
	if p == nil {
		return api.NativeRecordingStatus{State: "idle"}
	}
	p.mu.RLock()
	st := cloneRecordingStatus(p.recording)
	p.mu.RUnlock()
	return st
}

// StartRecording initiates native meeting recording using the page's current audio source and capture mode.
func (p *Page) StartRecording() {
	if p == nil {
		return
	}
	p.startRecordingAsync()
}

// PauseRecording pauses the active native meeting recording.
func (p *Page) PauseRecording() {
	if p == nil {
		return
	}
	p.pauseRecordingAsync()
}

// ResumeRecording resumes a paused native meeting recording.
func (p *Page) ResumeRecording() {
	if p == nil {
		return
	}
	p.resumeRecordingAsync()
}

// BookmarkRecording marks the current live recording moment as bookmarked.
func (p *Page) BookmarkRecording() {
	if p == nil {
		return
	}
	p.bookmarkRecordingAsync()
}

// StopRecording stops the active native meeting recording and triggers transcript persistence + summary.
func (p *Page) StopRecording() {
	if p == nil {
		return
	}
	p.stopRecordingAsync()
}

// ApplyRecordingEvent ingests real-time audio.native_recording.* SSE/WebSocket events from the backend.
func (p *Page) ApplyRecordingEvent(ev api.EventEnvelope) {
	if p == nil || len(ev.Data) == 0 {
		return
	}
	switch ev.Type {
	case "audio.native_recording.state":
		var st api.NativeRecordingStatus
		if err := json.Unmarshal(ev.Data, &st); err != nil {
			return
		}
		p.mu.Lock()
		if st.SessionID != "" && st.SessionID != p.diarizationSessionID {
			p.diarizationSessionID = st.SessionID
			p.activeLiveMeetingID = strings.TrimSpace(st.MeetingID)
			p.clearSpeakerOverridesLocked()
		} else if strings.TrimSpace(st.MeetingID) != "" {
			p.activeLiveMeetingID = strings.TrimSpace(st.MeetingID)
		} else if p.activeLiveMeetingID != "" && (st.SessionID == "" || st.SessionID == p.diarizationSessionID) {
			st.MeetingID = p.activeLiveMeetingID
		}
		p.applySpeakerOverridesToRecordingLocked(&st)
		p.recording = st
		p.lastRecPoll = time.Now()
		p.mu.Unlock()
		p.syncStoreRecordingFlag(isRecordingState(st.State))
		p.notifyRecordingStatus(st, false)
		p.invalidate()
	case "audio.native_recording.speakers":
		var payload struct {
			Assignments []struct {
				SegmentID string `json:"segment_id"`
				ClusterID string `json:"cluster_id"`
				Speaker   string `json:"speaker"`
				ProfileID string `json:"profile_id"`
			} `json:"assignments"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil || len(payload.Assignments) == 0 {
			return
		}
		byID := make(map[string]struct {
			ClusterID string
			Speaker   string
			ProfileID string
		}, len(payload.Assignments))
		for _, a := range payload.Assignments {
			if a.SegmentID != "" {
				byID[a.SegmentID] = struct {
					ClusterID string
					Speaker   string
					ProfileID string
				}{ClusterID: a.ClusterID, Speaker: a.Speaker, ProfileID: a.ProfileID}
			}
		}
		p.mu.Lock()
		for i := range p.recording.Segments {
			if upd, ok := byID[p.recording.Segments[i].ID]; ok {
				if upd.Speaker != "" {
					p.recording.Segments[i].Speaker = upd.Speaker
				}
				if upd.ClusterID != "" {
					p.recording.Segments[i].ClusterID = upd.ClusterID
				}
				if upd.ProfileID != "" {
					p.recording.Segments[i].ProfileID = upd.ProfileID
				}
				p.applySpeakerOverrideToNativeSegmentLocked(&p.recording.Segments[i])
			}
		}
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.invalidate()
	case "audio.native_recording.level":
		var payload struct {
			RMS            float64 `json:"rms"`
			ElapsedSeconds int     `json:"elapsed_seconds"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			return
		}
		p.mu.Lock()
		p.recording.RMS = payload.RMS
		if payload.ElapsedSeconds > 0 {
			p.recording.ElapsedSeconds = payload.ElapsedSeconds
		}
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.invalidate()
	case "audio.native_recording.partial":
		var payload struct {
			Text     string `json:"text"`
			StartSec int    `json:"start_sec"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil {
			return
		}
		p.mu.Lock()
		p.recording.LiveText = payload.Text
		if payload.StartSec > 0 {
			p.recording.LiveStartSec = payload.StartSec
		}
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.invalidate()
	case "audio.native_recording.segment":
		var payload struct {
			Segment api.NativeRecordingSegment `json:"segment"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil || strings.TrimSpace(payload.Segment.Text) == "" {
			return
		}
		p.mu.Lock()
		seg := payload.Segment
		p.applySpeakerOverrideToNativeSegmentLocked(&seg)
		replaced := false
		for i := range p.recording.Segments {
			if seg.ID != "" && p.recording.Segments[i].ID == seg.ID {
				p.recording.Segments[i] = seg
				replaced = true
				break
			}
		}
		if !replaced {
			p.recording.Segments = append(p.recording.Segments, seg)
		}
		p.recording.SegmentCount = len(p.recording.Segments)
		st := cloneRecordingStatus(p.recording)
		p.mu.Unlock()
		p.notifyRecordingStatus(st, false)
		p.invalidate()
	}
}

func (p *Page) clearSpeakerOverridesLocked() {
	if p.segmentSpeakerOverrides != nil {
		clear(p.segmentSpeakerOverrides)
	}
	if p.clusterSpeakerOverrides != nil {
		clear(p.clusterSpeakerOverrides)
	}
}

func (p *Page) applySpeakerOverrideToNativeSegmentLocked(seg *api.NativeRecordingSegment) {
	if seg == nil {
		return
	}
	if seg.ID != "" {
		if ov, ok := p.segmentSpeakerOverrides[seg.ID]; ok {
			seg.Speaker = ov.Speaker
			if ov.Cleared {
				seg.ProfileID = ""
				if ov.ClusterID != "" {
					seg.ClusterID = ov.ClusterID
				}
			} else {
				if ov.ProfileID != "" {
					seg.ProfileID = ov.ProfileID
				}
				if ov.ClusterID != "" {
					seg.ClusterID = ov.ClusterID
				}
			}
			return
		}
	}
	if seg.ClusterID != "" {
		if ov, ok := p.clusterSpeakerOverrides[seg.ClusterID]; ok {
			seg.Speaker = ov.Speaker
			if ov.Cleared {
				seg.ProfileID = ""
				if ov.ClusterID != "" {
					seg.ClusterID = ov.ClusterID
				}
			} else if ov.ProfileID != "" {
				seg.ProfileID = ov.ProfileID
			}
		}
	}
}

func (p *Page) applySpeakerOverridesToRecordingLocked(st *api.NativeRecordingStatus) {
	if st == nil || len(st.Segments) == 0 {
		return
	}
	for i := range st.Segments {
		p.applySpeakerOverrideToNativeSegmentLocked(&st.Segments[i])
	}
}

// IsRecordingActive reports whether native meeting recording is currently starting, recording, or paused.
func (p *Page) IsRecordingActive() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	st := strings.ToLower(strings.TrimSpace(p.recording.State))
	p.mu.RUnlock()
	return st == "recording" || st == "paused" || st == "starting"
}

// TriggerQuickRecord implements the global Ctrl+Alt+R quick-recording toggle:
// starts a fresh native recording when idle, resumes when paused, or stops when actively recording.
func (p *Page) TriggerQuickRecord() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	recState := strings.ToLower(strings.TrimSpace(p.recording.State))
	now := time.Now()
	if recState == p.lastQuickRecordState && !p.lastQuickRecordAt.IsZero() && now.Sub(p.lastQuickRecordAt) < 400*time.Millisecond {
		p.mu.Unlock()
		return
	}
	p.lastQuickRecordState = recState
	p.lastQuickRecordAt = now
	p.mu.Unlock()

	switch recState {
	case "recording":
		p.stopRecordingAsync()
	case "paused":
		p.resumeRecordingAsync()
	case "stopping", "starting":
		return
	default:
		p.startRecordingWithOpts(true)
	}
}

func (p *Page) setServices(svc ui.Services) {
	p.svcMu.Lock()
	p.services = svc
	p.hasServices = true
	p.svcMu.Unlock()
}

func (p *Page) invalidate() {
	p.svcMu.RLock()
	has := p.hasServices
	svc := p.services
	p.svcMu.RUnlock()
	if has {
		svc.Invalidate()
	}
}

func (p *Page) pushToast(msg string, kind state.ToastKind) {
	if p != nil && p.store != nil && strings.TrimSpace(msg) != "" {
		p.store.PushToast(msg, kind, 3*time.Second)
	}
}

func (p *Page) syncStoreRecordingFlag(active bool) {
	if p == nil || p.store == nil {
		return
	}
	var current bool
	p.store.Read(func(st *state.State) {
		current = st.MeetingRecording
	})
	if current != active {
		p.store.Update(func(st *state.State) {
			st.MeetingRecording = active
		})
	}
}

func (p *Page) openExternal(targetURL string, svc ui.Services) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return
	}
	fn := p.openExternalFn
	if fn == nil {
		fn = bridge.OpenExternal
	}
	if err := fn(targetURL, svc); err != nil {
		p.pushToast("无法打开外部链接："+err.Error(), state.ToastWarning)
	}
}

func (p *Page) isDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
		var dark bool
		p.store.Read(func(st *state.State) {
			dark = st.Dark
		})
		return dark
	}
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

type pageSnapshot struct {
	Meetings             []api.MeetingRecord
	Recording            api.NativeRecordingStatus
	Companions           []api.AudioCompanionInfo
	CompanionBinaryOK    bool
	NetworkCfg           api.NetworkConfig
	GlobalActions        []api.MeetingActionItem
	GlobalOpenActions    int
	Settings             api.MeetingSettings
	SettingsTestResult   *api.MeetingSettingsTestResponse
	AIProviders          []api.AIProviderPublic
	LocalVoicePlugin     api.AudioPluginStatus
	VoiceprintPlugin     api.AudioPluginStatus
	LocalTTSPlugin       api.AudioPluginStatus
	SpeakerProfiles      []api.SpeakerProfile
	Whispers             []api.NoosphereMeetingWhisper
	TriageResult         map[string]any
	TriageMeetingID      string
	DiarizationSessionID string
	ActiveLiveMeetingID  string
	DismissedRecoveryKey string
	MeetingsLoaded       bool
	AutoSaveStatus       string
	LastSavedAt          string
	LastSyncedAt         string
	LastAutoSumAt        time.Time
	LoadingMeetings      bool
	LoadingCompanions    bool
	LoadingActions       bool
	LoadingSettings      bool
	LoadingProviders     bool
	FetchingModels       bool
	RecordingBusy        bool
	TranscribingFile     bool
	UploadingAttachments bool
	EnrollingSpeaker     bool
	RestartingVoice      bool
	Summarizing          bool
	FinalizingSummary    bool
	Triaging             bool
	SavingMeeting        bool
	TestingSettings      bool
	SavingSettings       bool
	LastError            string
}

func cloneMeetingRecord(m api.MeetingRecord) api.MeetingRecord {
	cp := m
	if len(m.Participants) > 0 {
		cp.Participants = append([]string(nil), m.Participants...)
	}
	if len(m.Segments) > 0 {
		cp.Segments = append([]api.MeetingTranscriptSegment(nil), m.Segments...)
	}
	if len(m.Topics) > 0 {
		cp.Topics = append([]api.MeetingTopic(nil), m.Topics...)
	}
	if len(m.Decisions) > 0 {
		cp.Decisions = append([]string(nil), m.Decisions...)
	}
	if len(m.Risks) > 0 {
		cp.Risks = append([]string(nil), m.Risks...)
	}
	if len(m.ActionItems) > 0 {
		cp.ActionItems = append([]api.MeetingActionItem(nil), m.ActionItems...)
	}
	if len(m.Attachments) > 0 {
		cp.Attachments = append([]api.MeetingAttachment(nil), m.Attachments...)
	}
	return cp
}

func cloneRecordingStatus(r api.NativeRecordingStatus) api.NativeRecordingStatus {
	cp := r
	if len(r.Segments) > 0 {
		cp.Segments = append([]api.NativeRecordingSegment(nil), r.Segments...)
	}
	if len(r.Notices) > 0 {
		cp.Notices = append([]string(nil), r.Notices...)
	}
	return cp
}

func (p *Page) snapshot() pageSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	meetingsCopy := make([]api.MeetingRecord, len(p.meetings))
	for i, m := range p.meetings {
		meetingsCopy[i] = cloneMeetingRecord(m)
	}
	provsCopy := make([]api.AIProviderPublic, len(p.aiProviders))
	for i, pr := range p.aiProviders {
		cp := pr
		if len(pr.Models) > 0 {
			cp.Models = append([]string(nil), pr.Models...)
		}
		provsCopy[i] = cp
	}
	snap := pageSnapshot{
		Meetings:             meetingsCopy,
		Recording:            cloneRecordingStatus(p.recording),
		Companions:           append([]api.AudioCompanionInfo(nil), p.companions...),
		CompanionBinaryOK:    p.companionBinaryOK,
		NetworkCfg:           p.networkCfg,
		GlobalActions:        append([]api.MeetingActionItem(nil), p.globalActionItems...),
		GlobalOpenActions:    p.globalOpenActions,
		Settings:             p.settings,
		AIProviders:          provsCopy,
		LocalVoicePlugin:     p.localVoicePlugin,
		VoiceprintPlugin:     p.voiceprintPlugin,
		LocalTTSPlugin:       p.localTTSPlugin,
		SpeakerProfiles:      append([]api.SpeakerProfile(nil), p.speakerProfiles...),
		Whispers:             append([]api.NoosphereMeetingWhisper(nil), p.whispers...),
		TriageMeetingID:      p.triageMeetingID,
		DiarizationSessionID: p.diarizationSessionID,
		ActiveLiveMeetingID:  p.activeLiveMeetingID,
		DismissedRecoveryKey: p.dismissedRecoveryKey,
		MeetingsLoaded:       p.meetingsLoaded,
		AutoSaveStatus:       p.autoSaveStatus,
		LastSavedAt:          p.lastSavedAt,
		LastSyncedAt:         p.lastSyncedAt,
		LastAutoSumAt:        p.lastAutoSumAt,
		LoadingMeetings:      p.loadingMeetings,
		LoadingCompanions:    p.loadingCompanions,
		LoadingActions:       p.loadingActions,
		LoadingSettings:      p.loadingSettings,
		LoadingProviders:     p.loadingProviders,
		FetchingModels:       p.fetchingModels,
		RecordingBusy:        p.recordingBusy,
		TranscribingFile:     p.transcribingFile,
		UploadingAttachments: p.uploadingAttachments,
		EnrollingSpeaker:     p.enrollingSpeaker,
		RestartingVoice:      p.restartingVoice,
		Summarizing:          p.summarizing,
		FinalizingSummary:    p.finalizingSummary,
		Triaging:             p.triaging,
		SavingMeeting:        p.savingMeeting,
		TestingSettings:      p.testingSettings,
		SavingSettings:       p.savingSettings,
		LastError:            p.lastError,
	}
	if p.settingsTestResult != nil {
		cp := *p.settingsTestResult
		snap.SettingsTestResult = &cp
	}
	if len(p.triageResult) > 0 {
		snap.TriageResult = make(map[string]any, len(p.triageResult))
		for k, v := range p.triageResult {
			snap.TriageResult[k] = v
		}
	}
	return snap
}

func (p *Page) ensureInitialLoad() {
	p.mu.Lock()
	if p.initialized {
		p.mu.Unlock()
		return
	}
	p.initialized = true
	p.mu.Unlock()

	if p.client == nil {
		return
	}
	p.refreshMeetingsAsync()
	p.refreshRecordingStatusAsync()
	p.refreshCompanionsAsync()
	p.refreshActionItemsAsync()
	p.refreshSettingsAndPluginsAsync()
	p.refreshAIProvidersAsync()
}

func (p *Page) syncPendingFormDrafts(snap pageSnapshot) {
	p.mu.Lock()
	syncSel := p.pendingSyncSelected
	clearSel := p.pendingClearSelected
	syncSet := p.pendingSyncSettings
	syncPair := p.pendingSyncPairing
	selectID := p.pendingSelectID
	p.pendingSyncSelected = false
	p.pendingClearSelected = false
	p.pendingSyncSettings = false
	p.pendingSyncPairing = false
	p.pendingSelectID = ""
	p.mu.Unlock()

	if clearSel {
		p.startBlankNewMeeting()
		syncSel = false
	}
	if selectID != "" {
		if rec := p.findMeeting(snap.Meetings, selectID); rec != nil {
			p.selectMeeting(*rec)
			syncSel = false
		}
	}
	if syncSel && !p.editDirty {
		if rec := p.findMeeting(snap.Meetings, p.selectedMeetingID); rec != nil {
			p.populateMeetingForm(*rec)
		}
	}
	if syncSet {
		p.populateSettingsForm(snap.Settings)
	}
	if syncPair {
		p.populatePairingForm(snap.NetworkCfg)
	}
}

func (p *Page) syncRecordingInputsToLocked() {
	title := strings.TrimSpace(p.editTitle)
	if title == "" {
		title = strings.TrimSpace(p.blankTitle)
	}
	p.mu.Lock()
	p.syncedCaptureMode = p.captureMode
	p.syncedCompanionID = p.selectedCompanionID
	p.syncedMeetingID = p.selectedMeetingID
	p.syncedMeetingTitle = title
	p.syncedSummaryStyle = p.settingsSummaryStyle
	p.mu.Unlock()
}

func (p *Page) populateMeetingForm(rec api.MeetingRecord) {
	p.editTitle = rec.Title
	p.editDate = rec.MeetingDate
	if p.editDate == "" {
		p.editDate = todayDateString()
	}
	p.editParticipants = strings.Join(rec.Participants, "、")
	p.editProjectKey = rec.ProjectKey
	p.editWorkspace = rec.Workspace
	p.editNotes = rec.Summary
	p.editMarkdown = rec.MinutesMarkdown
}

func (p *Page) populateSettingsForm(st api.MeetingSettings) {
	src := strings.TrimSpace(st.ModelSource)
	if src == "" {
		src = "global"
	}
	p.settingsModelSource = src
	p.settingsProviderID = st.ProviderID
	p.settingsBaseURL = st.BaseURL
	p.settingsModel = st.Model
	p.settingsOwnerName = st.OwnerName
	style := strings.TrimSpace(st.SummaryStyle)
	if style == "" {
		style = "concise"
	}
	p.settingsSummaryStyle = style
	p.settingsAutoSummarize = st.AutoSummarize
	if st.AutoSummarizeIntervalSec > 0 {
		p.settingsAutoInterval = fmt.Sprintf("%d", st.AutoSummarizeIntervalSec)
	} else {
		p.settingsAutoInterval = "30"
	}
}

func (p *Page) populatePairingForm(cfg api.NetworkConfig) {
	if p.pairingServerURL == "" {
		switch {
		case strings.TrimSpace(cfg.PublicURL) != "":
			p.pairingServerURL = strings.TrimSpace(cfg.PublicURL)
		case strings.TrimSpace(cfg.LocalIP) != "":
			port := cfg.Port
			if port <= 0 {
				port = 30001
			}
			p.pairingServerURL = fmt.Sprintf("http://%s:%d", strings.TrimSpace(cfg.LocalIP), port)
		case p.client != nil:
			base, _ := p.client.Endpoint()
			p.pairingServerURL = base
		}
	}
	if p.pairingToken == "" {
		if strings.TrimSpace(cfg.Token) != "" {
			p.pairingToken = strings.TrimSpace(cfg.Token)
		} else if p.client != nil {
			_, tok := p.client.Endpoint()
			p.pairingToken = tok
		}
	}
}

func (p *Page) ensureMarkdownOptions(pal theme.Palette) {
	if p.mdInitialized && p.mdDark == pal.Dark {
		return
	}
	p.mdInitialized = true
	p.mdDark = pal.Dark
	mt := theme.MarkdownTheme(pal)
	mt.CodeBlockBackground = pal.CodeBg
	mt.CodeBlockBorder = pal.CodeBorder
	mt.CodeBlockRadius = 8
	mt.CodeBlockPadding = 0.75
	mt.QuoteBar = pal.QuoteBar
	mt.QuoteText = pal.Muted
	mt.TableBorder = pal.Border
	mt.TableHeader = pal.CardHover
	mt.TableStripe = pal.CardActive
	mt.Rule = pal.Border
	mt.Checkbox = pal.Orange
	p.mdOpts.Theme = mt
	p.mdOpts.Extensions = parser.Default
	p.mdOpts.ShareSelection = true
	p.mdOpts.OnLink = func(dest string) {
		if ui.SafeToOpen(dest) {
			p.svcMu.RLock()
			svc := p.services
			p.svcMu.RUnlock()
			p.openExternal(dest, svc)
		}
	}
}

func (p *Page) findMeeting(list []api.MeetingRecord, id string) *api.MeetingRecord {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	for i := range list {
		if list[i].ID == id {
			cp := list[i]
			return &cp
		}
	}
	return nil
}

func (p *Page) markEditDirty() {
	p.editDirty = true
	p.editDirtyAt = time.Now()
}

func (p *Page) flushDirtyEdits(snap pageSnapshot) {
	if !p.editDirty || strings.TrimSpace(p.selectedMeetingID) == "" {
		return
	}
	if prev := p.findMeeting(snap.Meetings, p.selectedMeetingID); prev != nil {
		p.editDirty = false
		p.saveCurrentMeetingOptsAsync(*prev, true)
	}
}

func (p *Page) selectMeeting(rec api.MeetingRecord) {
	p.selectedMeetingID = rec.ID
	p.activeTab = TabMinutes
	p.docTab = "structured"
	p.editingSummary = false
	p.editDirty = false
	p.selectedAudioIdx = 0
	p.confirmDeleteID = ""
	p.renamingMeetingID = ""
	p.minutesEditMode = false
	p.workspacePickerOpen = false
	p.highlightedSegmentID = ""
	p.transcriptSpeakerFilt = ""
	p.speakerBatchRename = ""
	p.editingSegID = ""
	p.editingSpeakerSegID = ""
	p.populateMeetingForm(rec)
	p.syncMeetingAudio(&rec)
	p.refreshWhispersAsync(rec.ID)
}

func (p *Page) startBlankNewMeeting() {
	p.selectedMeetingID = ""
	p.activeTab = TabMinutes
	p.docTab = "structured"
	p.editingSummary = false
	p.editDirty = false
	p.selectedAudioIdx = 0
	p.confirmDeleteID = ""
	p.renamingMeetingID = ""
	p.minutesEditMode = false
	p.workspacePickerOpen = false
	p.blankPasteMode = false
	p.blankPasteDraft = ""
	p.blankTitle = ""
	p.editTitle = ""
	p.editDate = todayDateString()
	p.editParticipants = ""
	p.editProjectKey = ""
	p.editWorkspace = ""
	p.editNotes = ""
	p.editMarkdown = ""
	p.transcriptSpeakerFilt = ""
	p.speakerBatchRename = ""
	p.editingSegID = ""
	p.editingSpeakerSegID = ""
	p.mu.Lock()
	p.whispers = nil
	p.triageResult = nil
	p.triageMeetingID = ""
	p.mu.Unlock()
	p.player.clear(0)
}

func pluginBusyState(st api.AudioPluginStatus) bool {
	s := strings.ToLower(strings.TrimSpace(st.State))
	return s == "installing" || s == "starting" || s == "stopping"
}

// View renders the complete Braun ET66 Meetings, Recording, Audio Companion & Waveform Player workbench.
func (p *Page) View(c *ui.Context) {
	if p == nil || c == nil {
		return
	}
	p.setServices(c.Services())
	p.ensureInitialLoad()

	dark := p.isDark(c)
	pal := theme.For(dark)
	p.ensureMarkdownOptions(pal)

	snap := p.snapshot()
	p.syncPendingFormDrafts(snap)

	// Schedule 1Hz live polling while native recording is active, plus auto-summarize cadence.
	if isRecordingState(snap.Recording.State) && p.client != nil {
		c.After(time.Second)
		p.maybePollRecordingStatus()
		p.maybeAutoSummarizeLive(snap)
	}
	// Schedule 1.5s polling while local ASR or voiceprint plugin is installing/starting.
	if p.client != nil && (pluginBusyState(snap.LocalVoicePlugin) || pluginBusyState(snap.VoiceprintPlugin)) {
		c.After(1500 * time.Millisecond)
		p.maybePollPluginStatus()
	}

	availW, _ := c.Size()
	compact := availW > 0 && availW < 900
	sidebarW := float32(248)
	if compact {
		sidebarW = 216
	}

	selected := p.findMeeting(snap.Meetings, p.selectedMeetingID)
	recordingActive := isRecordingState(snap.Recording.State)
	hasContent := selected != nil || recordingActive

	// 1.2s debounced auto-save for inline meeting edits (matching original MeetingsPage.tsx auto-save).
	if p.editDirty && selected != nil && !snap.SavingMeeting {
		rem := 1200*time.Millisecond - time.Since(p.editDirtyAt)
		if rem > 0 {
			c.After(rem)
		} else {
			p.editDirty = false
			p.saveCurrentMeetingOptsAsync(*selected, true)
		}
	}

	ui.Column(c.Key("meetings-workbench-root")).
		Fill().
		Background(pal.CardBg).
		MinWidth(0).
		Children(func() {
			// 1. Single Minimalist 48px Editorial Top Bar (1:1 MeetingsPage.tsx topbar)
			p.renderEditorialTopBar(c, pal, snap, selected, compact)

			// 2. Main Split Body: Collapsible 248px History Rail + Full-Height Stage
			ui.Row(c.Key("meetings-body-split")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					// Left Collapsible History Rail
					if !p.sidebarCollapsed {
						p.renderSidebar(c, pal, snap, sidebarW)
					}

					// Right Main Stage
					ui.Column(c.Key("meetings-detail-pane")).
						Grow(1).
						FillHeight().
						MinWidth(0).
						MinHeight(0).
						Background(pal.CardBg).
						Children(func() {
							p.renderUnrecoveredRecordingBanner(c, pal, snap)

							if snap.LastError != "" {
								ui.Row(c.Key("meetings-error-banner")).
									FillWidth().
									Padding(7, 16).
									Gap(8).
									AlignItems(ui.Center).
									Background(pal.RedSoft).
									BorderWidth(0, 0, 1, 0).
									BorderColor(pal.Red).
									Shrink(0).
									Children(func() {
										if svg := theme.Icon("alert-triangle"); svg != nil {
											ui.Icon(c, svg).FontSize(13).TextColor(pal.Red).Shrink(0)
										}
										ui.Text(c, snap.LastError).FontSize(12).TextColor(pal.Ink).Grow(1).MinWidth(0)
										dismissBtn := smallGhostButton(c, pal, "meetings-err-dismiss", "x", "关闭提示")
										if dismissBtn.Clicked() {
											p.mu.Lock()
											p.lastError = ""
											p.mu.Unlock()
										}
									})
							}

							if recordingActive && len(snap.Recording.Notices) > 0 {
								ui.Row(c.Key("meetings-live-notices")).
									FillWidth().
									Padding(5, 16).
									Gap(8).
									AlignItems(ui.Center).
									Background(pal.BlueSoft).
									BorderWidth(0, 0, 1, 0).
									BorderColor(pal.Border).
									Shrink(0).
									Children(func() {
										badgePill(c, pal, "录制提示", pal.Blue, ui.Hex("#FFFFFF"))
										ui.Text(c, strings.Join(snap.Recording.Notices, " · ")).
											FontSize(11.5).
											TextColor(pal.Ink).
											SingleLine().
											Ellipsis("…").
											Grow(1).
											MinWidth(0)
									})
							}

							// Stage Router:
							// - Sub-pages (Full Transcript / Global Actions / Settings & Voiceprints) with slim return bar
							// - State A: Airy Zen Blank Launch Canvas (when no meeting open and not recording)
							// - State B: True Independent Dual-Pane Editorial Studio + Floating Bottom Glass Dock
							switch p.activeTab {
							case TabTranscript, TabActions, TabSettings:
								p.renderSubPageHeader(c, pal, snap, selected)
								ui.Scroll(c.Key("meetings-subpage-scroll")).
									Grow(1).
									FillWidth().
									MinHeight(0).
									Background(pal.CanvasBg).
									Children(func() {
										ui.Column(c.Key("meetings-subpage-inner")).
											FillWidth().
											Padding(16, 22, 32, 22).
											Gap(14).
											Children(func() {
												if selected != nil && p.activeTab == TabTranscript && len(audioAttachmentsOf(*selected)) > 0 {
													p.renderWaveformPlayer(c, pal, selected)
												}
												switch p.activeTab {
												case TabTranscript:
													p.renderTranscriptTab(c, pal, snap, selected)
												case TabActions:
													p.renderActionsTab(c, pal, snap, selected)
												case TabSettings:
													p.renderSettingsTab(c, pal, snap)
												}
											})
									})
							default:
								if !hasContent {
									ui.Scroll(c.Key("meetings-blank-scroll")).
										Grow(1).
										FillWidth().
										MinHeight(0).
										Background(pal.CardBg).
										Children(func() {
											ui.Column(c.Key("meetings-blank-center")).
												FillWidth().
												Padding(44, 28, 48, 28).
												AlignItems(ui.Center).
												Children(func() {
													p.renderBlankWelcomeView(c, pal, snap)
												})
										})
								} else {
									// State B: Full-Height Independent Dual-Pane Studio (floating glass dock sits centered inside right editorial paper)
									ui.Box(c.Key("meetings-studio-stage")).
										Grow(1).
										FillWidth().
										MinHeight(0).
										Children(func() {
											p.renderDualPaneStudio(c, pal, snap, selected)
										})
								}
							}
						})
				})
		})

	// 3. Overlays: Remote Audio Companion Modal, Quick Model/ASR Config Modal, Share-to-Chat Modal
	if p.companionModalOpen {
		p.renderCompanionModal(c, pal, snap)
	}
	if p.modelConfigModalOpen {
		p.renderModelConfigModal(c, pal, snap)
	}
	if p.dispatchModalOpen {
		p.renderDispatchChatModal(c, pal)
	}

	// Mirror UI-thread recording inputs so TriggerQuickRecord() is race-free from any goroutine.
	p.syncRecordingInputsToLocked()
}

// renderSubPageHeader renders a slim 40px return & sub-view switcher ONLY when the user
// opens the expanded Full Transcript, Global Action Items, or Full Settings & Voiceprints view.
func (p *Page) renderSubPageHeader(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	openActions := snap.GlobalOpenActions
	if selected != nil {
		openActions = openActionCount(*selected)
	}

	ui.Row(c.Key("meetings-subpage-header")).
		FillWidth().
		Height(40).
		Padding(0, 18).
		Gap(8).
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			backBtn := ui.Row(c.Key("meetings-subpage-back")).
				Height(26).
				Padding(0, 9).
				Gap(5).
				AlignItems(ui.Center).
				Radius(6).
				Background(ui.Transparent).
				Cursor(ui.CursorPointer).
				Label("返回会议工作台").
				Shrink(0)
			if backBtn.Hovered() {
				backBtn.Background(pal.CardHover)
			}
			backBtn.Children(func() {
				if svg := theme.Icon("chevron-left"); svg != nil {
					ui.Icon(c, svg).FontSize(13).TextColor(pal.Muted)
				}
				ui.Text(c, "返回会议工作台").FontSize(12).Bold().TextColor(pal.Ink).NoWrap()
			})
			if backBtn.Clicked() {
				p.SetTab(TabMinutes)
			}

			ui.Box(c).Size(1, 14).Background(pal.Border).Shrink(0)

			tabs := []struct {
				id    string
				label string
				badge int
			}{
				{id: TabTranscript, label: "实时转写"},
				{id: TabActions, label: "待办事项", badge: openActions},
				{id: TabSettings, label: "录音设置与声纹"},
			}
			for _, t := range tabs {
				t := t
				active := p.activeTab == t.id
				fg := pal.Muted
				bg := ui.Transparent
				if active {
					fg = pal.Ink
					bg = pal.CardBg
				}
				el := ui.Row(c.Key("meetings-subtab-"+t.id)).
					Height(26).
					Padding(0, 10).
					Gap(5).
					AlignItems(ui.Center).
					Radius(6).
					Background(bg).
					Border(1, func() ui.Color {
						if active {
							return pal.Border
						}
						return ui.Transparent
					}()).
					Label(t.label).
					Cursor(ui.CursorPointer).
					Shrink(0)
				if !active && el.Hovered() {
					el.Background(pal.CardHover)
				}
				el.Children(func() {
					txt := ui.Text(c, t.label).FontSize(12).TextColor(fg).NoWrap()
					if active {
						txt.Bold()
					}
					if t.badge > 0 {
						badgePill(c, pal, fmt.Sprintf("%d", t.badge), pal.OrangeSoft, pal.Orange)
					}
				})
				if el.Clicked() {
					p.SetTab(t.id)
				}
			}
		})
}

// --- Async Backend API Operations ---

func (p *Page) refreshMeetingsAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.loadingMeetings {
		p.mu.Unlock()
		return
	}
	p.loadingMeetings = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		items, err := p.client.ListMeetings(ctx)
		p.mu.Lock()
		p.loadingMeetings = false
		if err != nil {
			p.lastError = "加载会议列表失败：" + err.Error()
		} else {
			p.meetings = items
			p.meetingsLoaded = true
			p.pendingSyncSelected = true
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshRecordingStatusAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.recordingPolling {
		p.mu.Unlock()
		return
	}
	p.recordingPolling = true
	p.lastRecPoll = time.Now()
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		st, err := p.client.GetNativeRecordingStatus(ctx)
		var pollWhisperMtg string
		var segCnt int
		p.mu.Lock()
		p.recordingPolling = false
		if err == nil {
			if st.SessionID != "" && st.SessionID != p.diarizationSessionID {
				p.diarizationSessionID = st.SessionID
				p.activeLiveMeetingID = strings.TrimSpace(st.MeetingID)
				p.clearSpeakerOverridesLocked()
			} else if strings.TrimSpace(st.MeetingID) != "" {
				p.activeLiveMeetingID = strings.TrimSpace(st.MeetingID)
			} else if p.activeLiveMeetingID != "" && (st.SessionID == "" || st.SessionID == p.diarizationSessionID) {
				st.MeetingID = p.activeLiveMeetingID
			}
			p.applySpeakerOverridesToRecordingLocked(&st)
			p.recording = st
			segCnt = len(st.Segments)
			if isRecordingState(st.State) && segCnt > p.lastWhisperSegCnt {
				p.lastWhisperSegCnt = segCnt
				pollWhisperMtg = st.MeetingID
			}
		}
		p.mu.Unlock()
		if err == nil {
			p.syncStoreRecordingFlag(isRecordingState(st.State))
			p.notifyRecordingStatus(st, false)
			if segCnt > 0 && pollWhisperMtg != "" {
				p.refreshWhispersAsync(pollWhisperMtg)
			}
		}
		p.invalidate()
	}()
}

func (p *Page) maybePollRecordingStatus() {
	p.mu.RLock()
	due := !p.recordingPolling && time.Since(p.lastRecPoll) >= 900*time.Millisecond
	p.mu.RUnlock()
	if due {
		p.refreshRecordingStatusAsync()
	}
}

func (p *Page) maybePollPluginStatus() {
	p.mu.Lock()
	due := time.Since(p.lastPluginPoll) >= 1400*time.Millisecond
	if due {
		p.lastPluginPoll = time.Now()
	}
	p.mu.Unlock()
	if due {
		p.refreshSettingsAndPluginsAsync()
	}
}

func (p *Page) maybeAutoSummarizeLive(snap pageSnapshot) {
	if !strings.EqualFold(snap.Recording.State, "recording") || !snap.Settings.AutoSummarize || snap.Summarizing {
		return
	}
	interval := snap.Settings.AutoSummarizeIntervalSec
	if interval < 15 {
		interval = 30
	}
	if !snap.LastAutoSumAt.IsZero() && time.Since(snap.LastAutoSumAt) < time.Duration(interval)*time.Second {
		return
	}
	liveSegs := nativeRecordingToSegments(snap.Recording.Segments)
	transcript := strings.TrimSpace(segmentsToTimestampedTranscript(liveSegs, snap.Recording.LiveText, snap.Recording.LiveStartSec))
	charLen := len([]rune(transcript))
	p.mu.Lock()
	if charLen < 24 || charLen-p.lastSumChars < 16 {
		p.mu.Unlock()
		return
	}
	p.lastAutoSumAt = time.Now()
	p.lastSumChars = charLen
	p.mu.Unlock()

	targetID := strings.TrimSpace(snap.Recording.MeetingID)
	if targetID == "" {
		targetID = strings.TrimSpace(snap.ActiveLiveMeetingID)
	}
	elapsed := maxRecordingDuration(snap.Recording, liveSegs)
	inProgress := false
	rec := api.MeetingRecord{
		ID:              targetID,
		Title:           snap.Recording.Title,
		MeetingDate:     todayDateString(),
		DurationSeconds: elapsed,
		Segments:        liveSegs,
		Transcript:      transcript,
		ActionItems:     []api.MeetingActionItem{},
		Completed:       &inProgress,
	}
	if existing := p.findMeeting(snap.Meetings, targetID); existing != nil {
		rec = cloneMeetingRecord(*existing)
		rec.Segments = mergeTranscriptSegments(rec.Segments, liveSegs)
		rec.Transcript = segmentsToTimestampedTranscript(rec.Segments, snap.Recording.LiveText, snap.Recording.LiveStartSec)
		if elapsed > rec.DurationSeconds {
			rec.DurationSeconds = elapsed
		}
		rec.Completed = &inProgress
	}
	p.summarizeMeetingOptsAsync(rec, true, false, true)
}

func (p *Page) refreshCompanionsAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.loadingCompanions {
		p.mu.Unlock()
		return
	}
	p.loadingCompanions = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		res, err := p.client.ListAudioCompanions(ctx)
		p.mu.Lock()
		p.loadingCompanions = false
		if err == nil {
			p.companions = res.Companions
			p.companionBinaryOK = res.BinaryAvailable
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshNetworkConfigAsync() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		cfg, err := p.client.GetNetworkConfig(ctx)
		if err != nil {
			p.mu.Lock()
			p.pendingSyncPairing = true
			p.mu.Unlock()
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.networkCfg = cfg
		p.pendingSyncPairing = true
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshActionItemsAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.loadingActions {
		p.mu.Unlock()
		return
	}
	p.loadingActions = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, openCnt, err := p.client.ListMeetingActionItems(ctx, "all")
		p.mu.Lock()
		p.loadingActions = false
		if err == nil {
			p.globalActionItems = items
			p.globalOpenActions = openCnt
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshAIProvidersAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.loadingProviders {
		p.mu.Unlock()
		return
	}
	p.loadingProviders = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.GetAIProviders(ctx)
		p.mu.Lock()
		p.loadingProviders = false
		if err == nil {
			enabled := make([]api.AIProviderPublic, 0, len(cfg.Providers))
			for _, pr := range cfg.Providers {
				if pr.Enabled {
					enabled = append(enabled, pr)
				}
			}
			p.aiProviders = enabled
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshWhispersAsync(meetingID string) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		items, err := p.client.ListNoosphereMeetingWhispers(ctx, meetingID)
		if err != nil {
			return
		}
		p.mu.Lock()
		p.whispers = items
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) refreshSettingsAndPluginsAsync() {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if p.loadingSettings {
		p.mu.Unlock()
		return
	}
	p.loadingSettings = true
	p.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		var (
			st       api.MeetingSettings
			stErr    error
			lv       api.AudioPluginStatus
			lvErr    error
			vp       api.AudioPluginStatus
			vpErr    error
			tts      api.AudioPluginStatus
			ttsErr   error
			profs    []api.SpeakerProfile
			profsErr error
		)
		wg.Add(5)
		go func() { defer wg.Done(); st, stErr = p.client.GetMeetingSettings(ctx) }()
		go func() { defer wg.Done(); lv, lvErr = p.client.GetLocalVoicePlugin(ctx) }()
		go func() { defer wg.Done(); vp, vpErr = p.client.GetVoiceprintPlugin(ctx) }()
		go func() { defer wg.Done(); tts, ttsErr = p.client.GetLocalTTSPlugin(ctx) }()
		go func() { defer wg.Done(); profs, profsErr = p.client.ListSpeakerProfiles(ctx) }()
		wg.Wait()

		p.mu.Lock()
		p.loadingSettings = false
		if stErr == nil {
			p.settings = st
			p.pendingSyncSettings = true
		}
		if lvErr == nil {
			p.localVoicePlugin = lv
		}
		if vpErr == nil {
			p.voiceprintPlugin = vp
		}
		if ttsErr == nil {
			p.localTTSPlugin = tts
		}
		if profsErr == nil {
			p.speakerProfiles = profs
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

// --- Shared Braun ET66 UI Primitives ---

func badgePill(c *ui.Context, pal theme.Palette, label string, bg, fg ui.Color) {
	ui.Row(c).
		Height(20).
		Padding(0, 7).
		AlignItems(ui.Center).
		Radius(10).
		Background(bg).
		Shrink(0).
		Children(func() {
			ui.Text(c, label).FontSize(10.5).Bold().TextColor(fg).NoWrap()
		})
}

func segmentedChip(c *ui.Context, pal theme.Palette, key, label string, active bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Muted
	border := pal.Border
	if active {
		bg = pal.OrangeSoft
		fg = pal.Orange
		border = pal.Orange
	}
	el := ui.Row(c.Key(key)).
		Height(26).
		Padding(0, 9).
		AlignItems(ui.Center).
		Radius(6).
		Background(bg).
		Border(1, border).
		Label(label).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if !active && el.Hovered() {
		el.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	el.Children(func() {
		txt := ui.Text(c, label).FontSize(11.5).TextColor(fg).NoWrap()
		if active {
			txt.Bold()
		}
	})
	return el
}

func smallGhostButton(c *ui.Context, pal theme.Palette, key, iconName, label string) ui.Element {
	el := ui.Row(c.Key(key)).
		Height(28).
		Padding(0, 9).
		Gap(5).
		AlignItems(ui.Center).
		Radius(7).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Label(label).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if el.Hovered() {
		el.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Muted)
		}
		ui.Text(c, label).FontSize(11.5).TextColor(pal.Ink).NoWrap()
	})
	return el
}

func primaryAccentButton(c *ui.Context, pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Orange
	fg := ui.Hex("#FFFFFF")
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	el := ui.Row(c.Key(key)).
		Height(32).
		Padding(0, 12).
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(8).
		Background(bg).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
	}
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(13.5).TextColor(fg)
		}
		ui.Text(c, label).FontSize(12.5).Bold().TextColor(fg).NoWrap()
	})
	return el
}

func dangerButton(c *ui.Context, pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Red
	fg := ui.Hex("#FFFFFF")
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	el := ui.Row(c.Key(key)).
		Height(30).
		Padding(0, 11).
		Gap(5).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Radius(7).
		Background(bg).
		Label(label).
		Disabled(disabled).
		Shrink(0)
	if !disabled {
		el.Cursor(ui.CursorPointer)
	}
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(c, svg).FontSize(13).TextColor(fg)
		}
		ui.Text(c, label).FontSize(12).Bold().TextColor(fg).NoWrap()
	})
	return el
}
