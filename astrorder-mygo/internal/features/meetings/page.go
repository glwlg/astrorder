// Package meetings implements the native MyGo Braun ET66 Meetings, Recording,
// Remote Audio Companion & Audio Waveform Player workbench (`meetings` + `workspace-meetings`).
package meetings

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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

	// Reactive local revision bridges (thread-safe coalesced UI notifications).
	rev         *state.LocalRev // structural workbench / async state updates
	recLevelRev *state.LocalRev // high-frequency live recording RMS & elapsed clock updates
	waveRev     *state.LocalRev // audio waveform playback / seek / speed / peak updates
	autoSaveRev *state.LocalRev // inline edit dirty / saving indicator updates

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
	lastSumSegIDs           map[string]struct{}
	lastPluginPoll          time.Time
	lastWhisperSegCnt       int
	diarizationSessionID    string
	activeLiveMeetingID     string
	pendingFinalFull        *api.MeetingRecord
	failedSummaryMeetingID  string
	failedSummaryErr        string
	quickRecordEpoch        time.Time
	quickRecordDebounce     time.Duration
	lastQuickRecordNano     atomic.Int64
	dismissedRecoveryKey    string
	meetings                []api.MeetingRecord
	recording               api.NativeRecordingStatus
	lastRecPoll             time.Time
	recordingPolling        bool
	companions              []api.AudioCompanionInfo
	companionBinaryOK       bool
	preferredVoiceCompID    string // preferred remote companion ID for voice input dictation (persisted on backend)
	networkCfg              api.NetworkConfig
	globalActionItems       []api.MeetingActionItem
	globalOpenActions       int
	settings                api.MeetingSettings
	settingsTestResult      *api.MeetingSettingsTestResponse
	aiProviders             []api.AIProviderPublic
	localVoicePlugin        api.AudioPluginStatus
	voiceprintPlugin        api.AudioPluginStatus
	localTTSPlugin          api.AudioPluginStatus
	speakerProfiles         []api.SpeakerProfile
	whispers                []api.NoosphereMeetingWhisper
	triageResult            map[string]any
	triageMeetingID         string
	pendingSyncSelected     bool
	pendingClearSelected    bool
	pendingRestoreDirty     bool
	pendingSyncSettings     bool
	pendingSyncPairing      bool
	pendingSelectID         string
	syncedCaptureMode       string
	syncedCompanionID       string
	syncedMeetingID         string
	syncedMeetingTitle      string
	syncedSummaryStyle      string

	// Audio waveform player (owns its own internal lock)
	player *waveformPlayer

	// UI-thread-only view & navigation state (read/written on UI thread or before first View).
	activeTab             string // TabMinutes | TabTranscript | TabActions | TabSettings
	sidebarCollapsed      bool
	statusFilter          string // FilterAll | FilterRecording | FilterPending | FilterCompleted
	sortBy                string // SortByDate | SortByDuration | SortByTitle
	selectedMeetingID     string
	confirmDeleteID       string
	renamingMeetingID     string
	selectedCompanionID   string // "" / "local" or remote companion ID
	captureMode           string // CaptureDual | CaptureSystem | CaptureMic
	companionModalOpen    bool
	modelConfigModalOpen  bool
	dispatchModalOpen     bool
	dispatchTitle         string
	dispatchPayload       string
	pairingToken          string
	selectedAudioIdx      int
	highlightedSegmentID  string
	docTab                string // "structured" | "transcript" | "markdown"
	editingSummary        bool
	editDirty             bool
	editDirtyAt           time.Time
	minutesEditMode       bool
	exportScope           string // ExportScopeMinutes | ExportScopeTranscript | ExportScopeCombined
	workspacePickerOpen   bool
	editProjectKey        string
	editWorkspace         string
	blankPasteMode        bool
	followScroll          bool
	transcriptViewMode    string // "timestamped" | "plain"
	transcriptSpeakerFilt string
	showAllSingletons     bool
	editingSegID          string
	editingSpeakerSegID   string
	editingSpeakerOrig    string
	actionsScopeAll       bool
	actionsStatusFilter   string // "all" | "open" | "done"
	actionsPriorityFilt   string // "" | "high" | "medium" | "low"
	actionsTrackedOnly    bool
	addingAction          bool
	newActionPriority     string
	editingActionID       string
	editActionPriority    string
	settingsModelSource   string
	settingsSummaryStyle  string
	renamingProfileID     string
	confirmDeleteProfID   string

	// Reactive form text & checkbox signals bound directly to ui.TextInput / ui.TextArea / ui.Checkbox.
	searchQuerySig           *ui.Signal[string]
	renameMeetingDraftSig    *ui.Signal[string]
	dispatchSearchSig        *ui.Signal[string]
	pairingServerURLSig      *ui.Signal[string]
	pairingDeviceLabelSig    *ui.Signal[string]
	editTitleSig             *ui.Signal[string]
	editDateSig              *ui.Signal[string]
	editParticipantsSig      *ui.Signal[string]
	editNotesSig             *ui.Signal[string]
	editMarkdownSig          *ui.Signal[string]
	blankTitleSig            *ui.Signal[string]
	blankPasteDraftSig       *ui.Signal[string]
	transcriptSearchSig      *ui.Signal[string]
	speakerBatchRenameSig    *ui.Signal[string]
	speakerBatchSaveVpSig    *ui.Signal[bool]
	editingSegTextSig        *ui.Signal[string]
	editingSpeakerTextSig    *ui.Signal[string]
	editingSpeakerBatchSig   *ui.Signal[bool]
	editingSpeakerSaveVpSig  *ui.Signal[bool]
	quickNoteDraftSig        *ui.Signal[string]
	actionsSearchSig         *ui.Signal[string]
	newActionTextSig         *ui.Signal[string]
	newActionOwnerSig        *ui.Signal[string]
	newActionDueSig          *ui.Signal[string]
	newActionTrackInboxSig   *ui.Signal[bool]
	editActionTextSig        *ui.Signal[string]
	editActionOwnerSig       *ui.Signal[string]
	editActionDueSig         *ui.Signal[string]
	settingsProviderIDSig    *ui.Signal[string]
	settingsBaseURLSig       *ui.Signal[string]
	settingsAPIKeySig        *ui.Signal[string]
	settingsModelSig         *ui.Signal[string]
	settingsOwnerNameSig     *ui.Signal[string]
	settingsAutoSummarizeSig *ui.Signal[bool]
	settingsAutoIntervalSig  *ui.Signal[string]
	enrollSpeakerNameSig     *ui.Signal[string]
	renameProfileDraftSig    *ui.Signal[string]

	// Markdown options
	mdOpts        markdown.Options
	mdDark        bool
	mdInitialized bool

	// Active UI context reference (for external link fallback) & testable platform hooks.
	uiCtxMu             sync.RWMutex
	uiCtx               *ui.Context
	openExternalFn      func(string, *ui.Context) error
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
	p := &Page{
		store:                   store,
		client:                  client,
		rev:                     state.NewLocalRev(),
		recLevelRev:             state.NewLocalRev(),
		waveRev:                 state.NewLocalRev(),
		autoSaveRev:             state.NewLocalRev(),
		player:                  newWaveformPlayer(),
		segmentSpeakerOverrides: make(map[string]speakerOverride),
		clusterSpeakerOverrides: make(map[string]speakerOverride),
		lastSumSegIDs:           make(map[string]struct{}),
		quickRecordEpoch:        time.Now(),
		quickRecordDebounce:     600 * time.Millisecond,
		activeTab:               TabMinutes,
		docTab:                  "structured",
		statusFilter:            FilterAll,
		sortBy:                  SortByDate,
		captureMode:             CaptureDual,
		exportScope:             ExportScopeMinutes,
		followScroll:            true,
		transcriptViewMode:      "timestamped",
		actionsStatusFilter:     "all",
		newActionPriority:       "medium",
		settingsModelSource:     "global",
		settingsSummaryStyle:    "concise",
		syncedCaptureMode:       CaptureDual,
		syncedSummaryStyle:      "concise",
		openExternalFn:          bridge.OpenExternal,
		pickAudioFileFn:         defaultPickAudioFile,
		pickAttachFilesFn:       defaultPickAttachmentFiles,
		pickSpeakerSampleFn:     defaultPickAudioFile,
		saveFileFn:              defaultSaveFile,
	}
	p.initFormSignals()
	return p
}

func (p *Page) initFormSignals() {
	if p == nil {
		return
	}
	if p.searchQuerySig == nil {
		p.searchQuerySig = ui.NewSignal("").OwnedWrite()
	}
	if p.renameMeetingDraftSig == nil {
		p.renameMeetingDraftSig = ui.NewSignal("").OwnedWrite()
	}
	if p.dispatchSearchSig == nil {
		p.dispatchSearchSig = ui.NewSignal("").OwnedWrite()
	}
	if p.pairingServerURLSig == nil {
		p.pairingServerURLSig = ui.NewSignal("").OwnedWrite()
	}
	if p.pairingDeviceLabelSig == nil {
		p.pairingDeviceLabelSig = ui.NewSignal("公司笔记本").OwnedWrite()
	}
	if p.editTitleSig == nil {
		p.editTitleSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editDateSig == nil {
		p.editDateSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editParticipantsSig == nil {
		p.editParticipantsSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editNotesSig == nil {
		p.editNotesSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editMarkdownSig == nil {
		p.editMarkdownSig = ui.NewSignal("").OwnedWrite()
	}
	if p.blankTitleSig == nil {
		p.blankTitleSig = ui.NewSignal("").OwnedWrite()
	}
	if p.blankPasteDraftSig == nil {
		p.blankPasteDraftSig = ui.NewSignal("").OwnedWrite()
	}
	if p.transcriptSearchSig == nil {
		p.transcriptSearchSig = ui.NewSignal("").OwnedWrite()
	}
	if p.speakerBatchRenameSig == nil {
		p.speakerBatchRenameSig = ui.NewSignal("").OwnedWrite()
	}
	if p.speakerBatchSaveVpSig == nil {
		p.speakerBatchSaveVpSig = ui.NewSignal(false).OwnedWrite()
	}
	if p.editingSegTextSig == nil {
		p.editingSegTextSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editingSpeakerTextSig == nil {
		p.editingSpeakerTextSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editingSpeakerBatchSig == nil {
		p.editingSpeakerBatchSig = ui.NewSignal(false).OwnedWrite()
	}
	if p.editingSpeakerSaveVpSig == nil {
		p.editingSpeakerSaveVpSig = ui.NewSignal(false).OwnedWrite()
	}
	if p.quickNoteDraftSig == nil {
		p.quickNoteDraftSig = ui.NewSignal("").OwnedWrite()
	}
	if p.actionsSearchSig == nil {
		p.actionsSearchSig = ui.NewSignal("").OwnedWrite()
	}
	if p.newActionTextSig == nil {
		p.newActionTextSig = ui.NewSignal("").OwnedWrite()
	}
	if p.newActionOwnerSig == nil {
		p.newActionOwnerSig = ui.NewSignal("").OwnedWrite()
	}
	if p.newActionDueSig == nil {
		p.newActionDueSig = ui.NewSignal("").OwnedWrite()
	}
	if p.newActionTrackInboxSig == nil {
		p.newActionTrackInboxSig = ui.NewSignal(true).OwnedWrite()
	}
	if p.editActionTextSig == nil {
		p.editActionTextSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editActionOwnerSig == nil {
		p.editActionOwnerSig = ui.NewSignal("").OwnedWrite()
	}
	if p.editActionDueSig == nil {
		p.editActionDueSig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsProviderIDSig == nil {
		p.settingsProviderIDSig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsBaseURLSig == nil {
		p.settingsBaseURLSig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsAPIKeySig == nil {
		p.settingsAPIKeySig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsModelSig == nil {
		p.settingsModelSig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsOwnerNameSig == nil {
		p.settingsOwnerNameSig = ui.NewSignal("").OwnedWrite()
	}
	if p.settingsAutoSummarizeSig == nil {
		p.settingsAutoSummarizeSig = ui.NewSignal(false).OwnedWrite()
	}
	if p.settingsAutoIntervalSig == nil {
		p.settingsAutoIntervalSig = ui.NewSignal("30").OwnedWrite()
	}
	if p.enrollSpeakerNameSig == nil {
		p.enrollSpeakerNameSig = ui.NewSignal("").OwnedWrite()
	}
	if p.renameProfileDraftSig == nil {
		p.renameProfileDraftSig = ui.NewSignal("").OwnedWrite()
	}
}

func (p *Page) localRev() *state.LocalRev {
	p.mu.Lock()
	if p.rev == nil {
		p.rev = state.NewLocalRev()
	}
	r := p.rev
	p.mu.Unlock()
	return r
}

func (p *Page) recLevelLocalRev() *state.LocalRev {
	p.mu.Lock()
	if p.recLevelRev == nil {
		p.recLevelRev = state.NewLocalRev()
	}
	r := p.recLevelRev
	p.mu.Unlock()
	return r
}

func (p *Page) waveLocalRev() *state.LocalRev {
	p.mu.Lock()
	if p.waveRev == nil {
		p.waveRev = state.NewLocalRev()
	}
	r := p.waveRev
	p.mu.Unlock()
	return r
}

func (p *Page) autoSaveLocalRev() *state.LocalRev {
	p.mu.Lock()
	if p.autoSaveRev == nil {
		p.autoSaveRev = state.NewLocalRev()
	}
	r := p.autoSaveRev
	p.mu.Unlock()
	return r
}

func (p *Page) bindUIContext(c *ui.Context) {
	if p == nil || c == nil {
		return
	}
	p.uiCtxMu.Lock()
	p.uiCtx = c
	p.uiCtxMu.Unlock()
	ui.OnCleanup(func() {
		p.uiCtxMu.Lock()
		if p.uiCtx == c {
			p.uiCtx = nil
		}
		p.uiCtxMu.Unlock()
	})
}

func (p *Page) currentUIContext() *ui.Context {
	if p == nil {
		return nil
	}
	p.uiCtxMu.RLock()
	c := p.uiCtx
	p.uiCtxMu.RUnlock()
	return c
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
		var unexpectedStop bool
		var stopErrMsg string
		p.mu.Lock()
		wasRecording := isRecordingState(p.recording.State)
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
		if wasRecording && !isRecordingState(st.State) {
			unexpectedStop = true
			if msg := strings.TrimSpace(st.LastError); msg != "" {
				stopErrMsg = msg
				p.lastError = msg
			}
		}
		p.mu.Unlock()
		p.syncStoreRecordingFlag(isRecordingState(st.State))
		p.notifyRecordingStatus(st, false)
		if unexpectedStop {
			if stopErrMsg != "" {
				p.pushToast(stopErrMsg, state.ToastError)
			}
			p.refreshMeetingsAsync()
		}
		p.recLevelLocalRev().Notify()
		p.invalidate()
	case "audio.native_recording.alert":
		var payload struct {
			Code     string `json:"code"`
			Severity string `json:"severity"`
			Message  string `json:"message"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil || strings.TrimSpace(payload.Message) == "" {
			return
		}
		msg := strings.TrimSpace(payload.Message)
		kind := state.ToastWarning
		if strings.EqualFold(payload.Severity, "error") {
			kind = state.ToastError
			p.mu.Lock()
			p.lastError = msg
			p.mu.Unlock()
		}
		p.pushToast(msg, kind)
		p.invalidate()
	case "audio.native_recording.whisper":
		var payload struct {
			MeetingID string                        `json:"meeting_id"`
			SessionID string                        `json:"session_id"`
			SegmentID string                        `json:"segment_id"`
			Whispers  []api.NoosphereMeetingWhisper `json:"whispers"`
		}
		if err := json.Unmarshal(ev.Data, &payload); err != nil || len(payload.Whispers) == 0 {
			return
		}
		var redlineAlert string
		p.mu.Lock()
		activeMtg := strings.TrimSpace(p.activeLiveMeetingID)
		if activeMtg == "" {
			activeMtg = strings.TrimSpace(p.recording.MeetingID)
		}
		activeSess := strings.TrimSpace(p.diarizationSessionID)
		if activeSess == "" {
			activeSess = strings.TrimSpace(p.recording.SessionID)
		}
		// Accept if event matches active live recording or currently viewed meeting (or when no scope is set).
		matches := (payload.MeetingID == "" && payload.SessionID == "") ||
			(payload.MeetingID != "" && (payload.MeetingID == activeMtg || payload.MeetingID == p.syncedMeetingID)) ||
			(payload.SessionID != "" && payload.SessionID == activeSess)
		if matches {
			added := p.mergeWhispersLocked(payload.Whispers)
			for _, w := range added {
				if (w.Kind == "redline_alert" || strings.EqualFold(w.Severity, "high")) && strings.TrimSpace(w.Headline) != "" {
					redlineAlert = strings.TrimSpace(w.Headline)
					break
				}
			}
		}
		p.mu.Unlock()
		if redlineAlert != "" {
			p.pushToast("识海红线提醒："+redlineAlert, state.ToastWarning)
		}
		if matches {
			p.invalidate()
		}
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
		// Notify only high-frequency recording telemetry bindings & RMS canvas repaints (zero full-page remounts).
		p.recLevelLocalRev().Notify()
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

func (p *Page) recordingTelemetrySnapshot() (rms float32, elapsed int, active bool) {
	if p == nil {
		return 0, 0, false
	}
	p.mu.RLock()
	rms = float32(clampFloat64(p.recording.RMS, 0, 1))
	elapsed = p.recording.ElapsedSeconds
	st := strings.ToLower(strings.TrimSpace(p.recording.State))
	p.mu.RUnlock()
	active = st == "recording"
	return rms, elapsed, active
}

// TriggerQuickRecord implements the global Ctrl+Alt+R quick-recording toggle:
// starts a fresh native recording when idle, resumes when paused, or stops when actively recording.
// Uses an unconditional atomic monotonic debounce (600ms default) plus busy/transition state guards
// so duplicate desktop global-hotkey + window-shortcut firings can never start-then-immediately-stop
// or trigger concurrent Start calls.
func (p *Page) TriggerQuickRecord() {
	if p == nil {
		return
	}
	debounce := p.quickRecordDebounce
	if debounce <= 0 {
		debounce = 600 * time.Millisecond
	}
	nowNano := time.Since(p.quickRecordEpoch).Nanoseconds()
	if nowNano <= 0 {
		nowNano = 1
	}
	for {
		prev := p.lastQuickRecordNano.Load()
		if prev > 0 && time.Duration(nowNano-prev) < debounce {
			return
		}
		if p.lastQuickRecordNano.CompareAndSwap(prev, nowNano) {
			break
		}
	}

	p.mu.Lock()
	if p.recordingBusy {
		p.mu.Unlock()
		return
	}
	recState := strings.ToLower(strings.TrimSpace(p.recording.State))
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

func (p *Page) invalidate() {
	if p == nil {
		return
	}
	p.localRev().Notify()
}

func (p *Page) bump() {
	if p == nil {
		return
	}
	p.localRev().Bump()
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

func (p *Page) openExternal(targetURL string, c *ui.Context) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		return
	}
	if c == nil {
		c = p.currentUIContext()
	}
	fn := p.openExternalFn
	if fn == nil {
		fn = bridge.OpenExternal
	}
	if err := fn(targetURL, c); err != nil {
		p.pushToast("无法打开外部链接："+err.Error(), state.ToastWarning)
	}
}

func (p *Page) isDark() bool {
	if p != nil && p.store != nil {
		return p.store.DarkSig().Get()
	}
	if c := ui.Current(); c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func (p *Page) isDarkPeek() bool {
	if p != nil && p.store != nil {
		return p.store.DarkSig().Peek()
	}
	return false
}

type pageSnapshot struct {
	Meetings               []api.MeetingRecord
	Recording              api.NativeRecordingStatus
	Companions             []api.AudioCompanionInfo
	CompanionBinaryOK      bool
	PreferredVoiceCompID   string
	NetworkCfg             api.NetworkConfig
	GlobalActions          []api.MeetingActionItem
	GlobalOpenActions      int
	Settings               api.MeetingSettings
	SettingsTestResult     *api.MeetingSettingsTestResponse
	AIProviders            []api.AIProviderPublic
	LocalVoicePlugin       api.AudioPluginStatus
	VoiceprintPlugin       api.AudioPluginStatus
	LocalTTSPlugin         api.AudioPluginStatus
	SpeakerProfiles        []api.SpeakerProfile
	Whispers               []api.NoosphereMeetingWhisper
	TriageResult           map[string]any
	TriageMeetingID        string
	DiarizationSessionID   string
	ActiveLiveMeetingID    string
	FailedSummaryMeetingID string
	FailedSummaryErr       string
	DismissedRecoveryKey   string
	MeetingsLoaded         bool
	AutoSaveStatus         string
	LastSavedAt            string
	LastSyncedAt           string
	LastAutoSumAt          time.Time
	LoadingMeetings        bool
	LoadingCompanions      bool
	LoadingActions         bool
	LoadingSettings        bool
	LoadingProviders       bool
	FetchingModels         bool
	RecordingBusy          bool
	TranscribingFile       bool
	UploadingAttachments   bool
	EnrollingSpeaker       bool
	RestartingVoice        bool
	Summarizing            bool
	FinalizingSummary      bool
	Triaging               bool
	SavingMeeting          bool
	TestingSettings        bool
	SavingSettings         bool
	LastError              string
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
	// p.meetings is maintained copy-on-write immutable, so sharing the slice header here
	// eliminates 12Hz full deep-copies of up to 200 meetings during live recording level updates.
	meetingsCopy := p.meetings
	provsCopy := make([]api.AIProviderPublic, len(p.aiProviders))
	for i, pr := range p.aiProviders {
		cp := pr
		if len(pr.Models) > 0 {
			cp.Models = append([]string(nil), pr.Models...)
		}
		provsCopy[i] = cp
	}
	snap := pageSnapshot{
		Meetings:               meetingsCopy,
		Recording:              cloneRecordingStatus(p.recording),
		Companions:             append([]api.AudioCompanionInfo(nil), p.companions...),
		CompanionBinaryOK:      p.companionBinaryOK,
		PreferredVoiceCompID:   p.preferredVoiceCompID,
		NetworkCfg:             p.networkCfg,
		GlobalActions:          append([]api.MeetingActionItem(nil), p.globalActionItems...),
		GlobalOpenActions:      p.globalOpenActions,
		Settings:               p.settings,
		AIProviders:            provsCopy,
		LocalVoicePlugin:       p.localVoicePlugin,
		VoiceprintPlugin:       p.voiceprintPlugin,
		LocalTTSPlugin:         p.localTTSPlugin,
		SpeakerProfiles:        append([]api.SpeakerProfile(nil), p.speakerProfiles...),
		Whispers:               append([]api.NoosphereMeetingWhisper(nil), p.whispers...),
		TriageMeetingID:        p.triageMeetingID,
		DiarizationSessionID:   p.diarizationSessionID,
		ActiveLiveMeetingID:    p.activeLiveMeetingID,
		FailedSummaryMeetingID: p.failedSummaryMeetingID,
		FailedSummaryErr:       p.failedSummaryErr,
		DismissedRecoveryKey:   p.dismissedRecoveryKey,
		MeetingsLoaded:         p.meetingsLoaded,
		AutoSaveStatus:         p.autoSaveStatus,
		LastSavedAt:            p.lastSavedAt,
		LastSyncedAt:           p.lastSyncedAt,
		LastAutoSumAt:          p.lastAutoSumAt,
		LoadingMeetings:        p.loadingMeetings,
		LoadingCompanions:      p.loadingCompanions,
		LoadingActions:         p.loadingActions,
		LoadingSettings:        p.loadingSettings,
		LoadingProviders:       p.loadingProviders,
		FetchingModels:         p.fetchingModels,
		RecordingBusy:          p.recordingBusy,
		TranscribingFile:       p.transcribingFile,
		UploadingAttachments:   p.uploadingAttachments,
		EnrollingSpeaker:       p.enrollingSpeaker,
		RestartingVoice:        p.restartingVoice,
		Summarizing:            p.summarizing,
		FinalizingSummary:      p.finalizingSummary,
		Triaging:               p.triaging,
		SavingMeeting:          p.savingMeeting,
		TestingSettings:        p.testingSettings,
		SavingSettings:         p.savingSettings,
		LastError:              p.lastError,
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
	restoreDirty := p.pendingRestoreDirty
	syncSet := p.pendingSyncSettings
	syncPair := p.pendingSyncPairing
	selectID := p.pendingSelectID
	p.pendingSyncSelected = false
	p.pendingClearSelected = false
	p.pendingRestoreDirty = false
	p.pendingSyncSettings = false
	p.pendingSyncPairing = false
	p.pendingSelectID = ""
	p.mu.Unlock()

	if restoreDirty {
		p.editDirty = true
		p.editDirtyAt = time.Now()
	}

	if clearSel {
		p.startBlankNewMeeting()
		syncSel = false
	}
	if selectID != "" {
		if rec := p.findMeeting(snap.Meetings, selectID); rec != nil {
			p.selectMeeting(*rec)
			syncSel = false
		} else if len(snap.Meetings) == 0 || snap.LoadingMeetings {
			p.mu.Lock()
			if p.pendingSelectID == "" {
				p.pendingSelectID = selectID
			}
			p.mu.Unlock()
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
	p.initFormSignals()
	title := strings.TrimSpace(p.editTitleSig.Peek())
	if title == "" {
		title = strings.TrimSpace(p.blankTitleSig.Peek())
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
	p.initFormSignals()
	p.editTitleSig.Set(rec.Title)
	d := rec.MeetingDate
	if d == "" {
		d = todayDateString()
	}
	p.editDateSig.Set(d)
	p.editParticipantsSig.Set(strings.Join(rec.Participants, "、"))
	p.editProjectKey = rec.ProjectKey
	p.editWorkspace = rec.Workspace
	p.editNotesSig.Set(rec.Summary)
	p.editMarkdownSig.Set(rec.MinutesMarkdown)
}

func (p *Page) populateSettingsForm(st api.MeetingSettings) {
	p.initFormSignals()
	src := strings.TrimSpace(st.ModelSource)
	if src == "" {
		src = "global"
	}
	p.settingsModelSource = src
	p.settingsProviderIDSig.Set(st.ProviderID)
	p.settingsBaseURLSig.Set(st.BaseURL)
	p.settingsModelSig.Set(st.Model)
	p.settingsOwnerNameSig.Set(st.OwnerName)
	stStyle := strings.TrimSpace(st.SummaryStyle)
	if stStyle == "" {
		stStyle = "concise"
	}
	p.settingsSummaryStyle = stStyle
	p.settingsAutoSummarizeSig.Set(st.AutoSummarize)
	if st.AutoSummarizeIntervalSec > 0 {
		p.settingsAutoIntervalSig.Set(fmt.Sprintf("%d", st.AutoSummarizeIntervalSec))
	} else {
		p.settingsAutoIntervalSig.Set("30")
	}
}

func (p *Page) populatePairingForm(cfg api.NetworkConfig) {
	p.initFormSignals()
	if p.pairingServerURLSig.Peek() == "" {
		switch {
		case strings.TrimSpace(cfg.PublicURL) != "":
			p.pairingServerURLSig.Set(strings.TrimSpace(cfg.PublicURL))
		case strings.TrimSpace(cfg.LocalIP) != "":
			port := cfg.Port
			if port <= 0 {
				port = 30001
			}
			p.pairingServerURLSig.Set(fmt.Sprintf("http://%s:%d", strings.TrimSpace(cfg.LocalIP), port))
		case p.client != nil:
			base, _ := p.client.Endpoint()
			p.pairingServerURLSig.Set(base)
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
	// Standalone minutes document: let markdown.View own its Selectable container,
	// clipboard CopyData (text/HTML/Markdown), Shift+Cmd+C, and right-click context menu.
	p.mdOpts.ShareSelection = false
	p.mdOpts.OnLink = func(dest string) bool {
		if strings.HasPrefix(strings.TrimSpace(dest), "#") {
			return false
		}
		if ui.SafeToOpen(dest) {
			p.openExternal(dest, p.currentUIContext())
		}
		return true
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
	p.autoSaveLocalRev().Notify()
}

func (p *Page) flushDirtyEdits(snap pageSnapshot) {
	if !p.editDirty || strings.TrimSpace(p.selectedMeetingID) == "" {
		return
	}
	if prev := p.findMeeting(snap.Meetings, p.selectedMeetingID); prev != nil {
		p.editDirty = false
		p.autoSaveLocalRev().Notify()
		p.saveCurrentMeetingOptsAsync(*prev, true)
	}
}

// SelectMeetingByID selects a meeting by ID (immediately once meetings are hydrated,
// or deferred until the initial list loads) for Action Inbox / QuickHUD / notification deep links.
func (p *Page) SelectMeetingByID(id string) {
	if p == nil {
		return
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	p.mu.Lock()
	p.pendingSelectID = id
	p.selectedMeetingID = id
	p.mu.Unlock()
	p.ensureInitialLoad()
	p.invalidate()
}

func (p *Page) selectMeeting(rec api.MeetingRecord) {
	p.initFormSignals()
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
	p.speakerBatchRenameSig.Set("")
	p.editingSegID = ""
	p.editingSpeakerSegID = ""
	p.populateMeetingForm(rec)
	p.syncMeetingAudio(&rec)
	p.syncRecordingInputsToLocked()
	p.refreshWhispersAsync(rec.ID)
}

func (p *Page) startBlankNewMeeting() {
	p.initFormSignals()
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
	p.blankPasteDraftSig.Set("")
	p.blankTitleSig.Set("")
	p.editTitleSig.Set("")
	p.editDateSig.Set(todayDateString())
	p.editParticipantsSig.Set("")
	p.editProjectKey = ""
	p.editWorkspace = ""
	p.editNotesSig.Set("")
	p.editMarkdownSig.Set("")
	p.transcriptSpeakerFilt = ""
	p.speakerBatchRenameSig.Set("")
	p.editingSegID = ""
	p.editingSpeakerSegID = ""
	p.mu.Lock()
	p.whispers = nil
	p.triageResult = nil
	p.triageMeetingID = ""
	p.mu.Unlock()
	p.player.clear(0)
	p.syncRecordingInputsToLocked()
}

func pluginBusyState(st api.AudioPluginStatus) bool {
	s := strings.ToLower(strings.TrimSpace(st.State))
	return s == "installing" || s == "starting" || s == "stopping"
}

// View renders the complete Braun ET66 Meetings, Recording, Audio Companion & Waveform Player workbench.
func (p *Page) View() {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	p.initFormSignals()
	rev := p.localRev()
	recLevelRev := p.recLevelLocalRev()
	waveRev := p.waveLocalRev()
	autoSaveRev := p.autoSaveLocalRev()

	if p.store != nil {
		p.store.BindUIContext(c)
	}
	rev.BindUIContext(c)
	recLevelRev.BindUIContext(c)
	waveRev.BindUIContext(c)
	autoSaveRev.BindUIContext(c)
	p.bindUIContext(c)
	p.ensureInitialLoad()

	// Mirror UI-thread recording inputs so TriggerQuickRecord() is race-free from any goroutine.
	ui.Effect(func() {
		rev.Track()
		_ = p.editTitleSig.Get()
		_ = p.blankTitleSig.Get()
		p.syncRecordingInputsToLocked()
	})

	// 1Hz live polling while native recording is active, plus rolling auto-summarize cadence.
	var recTimerCancel func()
	stopRecTimer := func() {
		if recTimerCancel != nil {
			recTimerCancel()
			recTimerCancel = nil
		}
	}
	ui.OnCleanup(stopRecTimer)

	var scheduleRecTick func()
	scheduleRecTick = func() {
		stopRecTimer()
		recTimerCancel = c.After(time.Second, func() {
			recTimerCancel = nil
			snap := p.snapshot()
			if !isRecordingState(snap.Recording.State) || p.client == nil {
				return
			}
			p.maybePollRecordingStatus()
			p.maybeAutoSummarizeLive(snap)
			scheduleRecTick()
		})
	}
	ui.Effect(func() {
		rev.Track()
		if p.store != nil {
			_ = p.store.MeetingsSig().Get()
		}
		snap := p.snapshot()
		if isRecordingState(snap.Recording.State) && p.client != nil {
			p.maybePollRecordingStatus()
			p.maybeAutoSummarizeLive(snap)
			if recTimerCancel == nil {
				scheduleRecTick()
			}
		} else {
			stopRecTimer()
		}
	})

	// 1.5s polling while local ASR or voiceprint plugin is installing/starting.
	var pluginTimerCancel func()
	stopPluginTimer := func() {
		if pluginTimerCancel != nil {
			pluginTimerCancel()
			pluginTimerCancel = nil
		}
	}
	ui.OnCleanup(stopPluginTimer)

	var schedulePluginTick func()
	schedulePluginTick = func() {
		stopPluginTimer()
		pluginTimerCancel = c.After(1500*time.Millisecond, func() {
			pluginTimerCancel = nil
			snap := p.snapshot()
			if p.client == nil || (!pluginBusyState(snap.LocalVoicePlugin) && !pluginBusyState(snap.VoiceprintPlugin)) {
				return
			}
			p.maybePollPluginStatus()
			schedulePluginTick()
		})
	}
	ui.Effect(func() {
		rev.Track()
		snap := p.snapshot()
		if p.client != nil && (pluginBusyState(snap.LocalVoicePlugin) || pluginBusyState(snap.VoiceprintPlugin)) {
			p.maybePollPluginStatus()
			if pluginTimerCancel == nil {
				schedulePluginTick()
			}
		} else {
			stopPluginTimer()
		}
	})

	// 1.2s debounced auto-save for inline meeting edits (matching original MeetingsPage.tsx auto-save).
	var autoSaveTimerCancel func()
	stopAutoSaveTimer := func() {
		if autoSaveTimerCancel != nil {
			autoSaveTimerCancel()
			autoSaveTimerCancel = nil
		}
	}
	ui.OnCleanup(stopAutoSaveTimer)

	ui.Effect(func() {
		autoSaveRev.Track()
		rev.Track()
		snap := p.snapshot()
		selected := p.findMeeting(snap.Meetings, p.selectedMeetingID)
		if !p.editDirty || selected == nil || snap.SavingMeeting || snap.AutoSaveStatus == "error" {
			stopAutoSaveTimer()
			return
		}
		rem := 1200*time.Millisecond - time.Since(p.editDirtyAt)
		if rem <= 0 {
			stopAutoSaveTimer()
			p.editDirty = false
			p.saveCurrentMeetingOptsAsync(*selected, true)
			return
		}
		stopAutoSaveTimer()
		autoSaveTimerCancel = c.After(rem, func() {
			autoSaveTimerCancel = nil
			curSnap := p.snapshot()
			curSel := p.findMeeting(curSnap.Meetings, p.selectedMeetingID)
			if p.editDirty && curSel != nil && !curSnap.SavingMeeting && curSnap.AutoSaveStatus != "error" {
				p.editDirty = false
				p.saveCurrentMeetingOptsAsync(*curSel, true)
			}
		})
	})

	// Drain pending async form-sync flags outside ui.Dynamic so signal writes run in Watch.apply.
	ui.Watch(func() uint64 {
		v := rev.Get()
		if p.store != nil {
			v ^= p.store.MeetingsSig().Get()
		}
		return v
	}, func(_, _ uint64) {
		p.syncPendingFormDrafts(p.snapshot())
	})

	sizeReader := c.Size()
	compactMemo := ui.NewMemo(func() bool {
		availW := sizeReader.Get().Width
		return availW > 0 && availW < 900
	})

	ui.Column().Key("meetings-workbench-root").
		Style(
			mygostyle.Width(mygostyle.Fill),
			mygostyle.Height(mygostyle.Fill),
			mygostyle.Background(func() mygostyle.Color { return theme.For(p.isDark()).CardBg }),
			mygostyle.MinWidth(0),
		).
		Children(func() {
			ui.Dynamic(func() {
				rev.Track()
				if p.store != nil {
					_ = p.store.MeetingsSig().Get()
				}
				dark := p.isDark()
				pal := theme.For(dark)
				p.ensureMarkdownOptions(pal)

				snap := p.snapshot()

				compact := compactMemo.Get()
				sidebarW := float32(248)
				if compact {
					sidebarW = 216
				}

				selected := p.findMeeting(snap.Meetings, p.selectedMeetingID)
				recordingActive := isRecordingState(snap.Recording.State)
				hasContent := selected != nil || recordingActive

				// 1. Single Minimalist 48px Editorial Top Bar (1:1 MeetingsPage.tsx topbar)
				p.renderEditorialTopBar(pal, snap, selected, compact)

				// 2. Main Split Body: Collapsible 248px History Rail + Full-Height Stage
				ui.Row().Key("meetings-body-split").
					Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).
					Children(func() {
						// Left Collapsible History Rail
						if !p.sidebarCollapsed {
							p.renderSidebar(pal, snap, sidebarW)
						}

						// Right Main Stage
						ui.Column().Key("meetings-detail-pane").
							Style(mygostyle.Grow(1), mygostyle.Height(mygostyle.Fill), mygostyle.MinWidth(0), mygostyle.MinHeight(0), mygostyle.Background(pal.CardBg)).
							Children(func() {
								p.renderUnrecoveredRecordingBanner(pal, snap)
								p.renderFailedSummaryBanner(pal, snap, selected)

								if snap.LastError != "" {
									ui.Row().Key("meetings-error-banner").
										Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(7, 16), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Background(pal.RedSoft), mygostyle.BorderColor(pal.Red), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
										Children(func() {
											if svg := theme.Icon("alert-triangle"); svg != nil {
												ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Red), mygostyle.NoShrink(true))
											}
											ui.Text(snap.LastError).Style(mygostyle.FontSize(12), mygostyle.TextColor(pal.Ink), mygostyle.Grow(1), mygostyle.MinWidth(0))
											dismissBtn := smallGhostButton(pal, "meetings-err-dismiss", "x", "关闭提示")
											dismissBtn.OnClick(func() {
												p.mu.Lock()
												p.lastError = ""
												p.mu.Unlock()
												p.bump()
											})
										})
								}

								if recordingActive && len(snap.Recording.Notices) > 0 {
									ui.Row().Key("meetings-live-notices").
										Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(5, 16), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Background(pal.BlueSoft), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
										Children(func() {
											badgePill(pal, "录制提示", pal.Blue, mygostyle.Hex("#FFFFFF"))
											ui.Text(strings.Join(snap.Recording.Notices, " · ")).
												Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Ink), mygostyle.SingleLine(true), mygostyle.Ellipsis("…"), mygostyle.Grow(1), mygostyle.MinWidth(0))
										})
								}

								// Stage Router:
								// - Sub-pages (Full Transcript / Global Actions / Settings & Voiceprints) with slim return bar
								// - State A: Airy Zen Blank Launch Canvas (when no meeting open and not recording)
								// - State B: True Independent Dual-Pane Editorial Studio + Floating Bottom Glass Dock
								switch p.activeTab {
								case TabTranscript, TabActions, TabSettings:
									p.renderSubPageHeader(pal, snap, selected)
									ui.ScrollView().Key("meetings-subpage-scroll").
										Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Background(pal.CanvasBg)).
										Children(func() {
											ui.Column().Key("meetings-subpage-inner").
												Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(16, 22, 32, 22), mygostyle.Gap(14)).
												Children(func() {
													if selected != nil && p.activeTab == TabTranscript && len(audioAttachmentsOf(*selected)) > 0 {
														p.renderWaveformPlayer(pal, selected)
													}
													switch p.activeTab {
													case TabTranscript:
														p.renderTranscriptTab(pal, snap, selected)
													case TabActions:
														p.renderActionsTab(pal, snap, selected)
													case TabSettings:
														p.renderSettingsTab(pal, snap)
													}
												})
										})
								default:
									if !hasContent {
										ui.ScrollView().Key("meetings-blank-scroll").
											Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0), mygostyle.Background(pal.CardBg)).
											Children(func() {
												ui.Column().Key("meetings-blank-center").
													Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(44, 28, 48, 28), mygostyle.Align(mygostyle.Center)).
													Children(func() {
														p.renderBlankWelcomeView(pal, snap)
													})
											})
									} else {
										// State B: Full-Height Independent Dual-Pane Studio (floating glass dock sits centered inside right editorial paper)
										ui.Box().Key("meetings-studio-stage").
											Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).
											Children(func() {
												p.renderDualPaneStudio(pal, snap, selected)
											})
									}
								}
							})
					})

				// 3. Overlays: Remote Audio Companion Modal, Quick Model/ASR Config Modal, Share-to-Chat Modal
				if p.companionModalOpen {
					p.renderCompanionModal(pal, snap)
				}
				if p.modelConfigModalOpen {
					p.renderModelConfigModal(pal, snap)
				}
				if p.dispatchModalOpen {
					p.renderDispatchChatModal(pal)
				}
			})
		})
}

// renderSubPageHeader renders a slim 40px return & sub-view switcher ONLY when the user
// opens the expanded Full Transcript, Global Action Items, or Full Settings & Voiceprints view.
func (p *Page) renderSubPageHeader(pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	openActions := snap.GlobalOpenActions
	if selected != nil {
		openActions = openActionCount(*selected)
	}

	ui.Row().Key("meetings-subpage-header").
		Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(40), mygostyle.Padding(0, 18), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center), mygostyle.Background(pal.SidebarBg), mygostyle.BorderColor(pal.Border), mygostyle.NoShrink(true), mygostyle.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			backBtn := ui.Row().Key("meetings-subpage-back").
				Style(
					mygostyle.Height(26), mygostyle.Padding(0, 9), mygostyle.Gap(5),
					mygostyle.Align(mygostyle.Center), mygostyle.Radius(6),
					mygostyle.Background(mygostyle.Transparent),
					mygostyle.Hover(mygostyle.Background(pal.CardHover)),
					mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
				).Label("返回会议工作台")
			backBtn.Children(func() {
				if svg := theme.Icon("chevron-left"); svg != nil {
					ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(pal.Muted))
				}
				ui.Text("返回会议工作台").Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(pal.Ink), mygostyle.NoWrap(true))
			})
			backBtn.OnClick(func() {
				p.SetTab(TabMinutes)
			})

			ui.Box().Style(mygostyle.Width(1), mygostyle.Height(14), mygostyle.Background(pal.Border), mygostyle.NoShrink(true))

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
				bg := mygostyle.Transparent
				border := mygostyle.Transparent
				weight := mygostyle.Regular
				if active {
					fg = pal.Ink
					bg = pal.CardBg
					border = pal.Border
					weight = mygostyle.Bold
				}
				elStyle := []mygostyle.Attr{
					mygostyle.Height(26), mygostyle.Padding(0, 10), mygostyle.Gap(5),
					mygostyle.Align(mygostyle.Center), mygostyle.Radius(6),
					mygostyle.Background(bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(border),
					mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
				}
				if !active {
					elStyle = append(elStyle, mygostyle.Hover(mygostyle.Background(pal.CardHover)))
				}
				el := ui.Row().Key("meetings-subtab-" + t.id).
					Style(elStyle...).Label(t.label)
				el.Children(func() {
					ui.Text(t.label).Style(mygostyle.FontSize(12), mygostyle.FontWeight(weight), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
					if t.badge > 0 {
						badgePill(pal, fmt.Sprintf("%d", t.badge), pal.OrangeSoft, pal.Orange)
					}
				})
				el.OnClick(func() {
					p.SetTab(t.id)
				})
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
		p.recLevelLocalRev().Notify()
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
	deltaSegs := make([]api.MeetingTranscriptSegment, 0, len(liveSegs))
	for _, seg := range liveSegs {
		if seg.ID != "" {
			if _, seen := p.lastSumSegIDs[seg.ID]; seen {
				continue
			}
		}
		deltaSegs = append(deltaSegs, seg)
	}
	deltaTranscript := strings.TrimSpace(segmentsToTimestampedTranscript(deltaSegs, snap.Recording.LiveText, snap.Recording.LiveStartSec))
	p.lastAutoSumAt = time.Now()
	p.lastSumChars = charLen
	if p.lastSumSegIDs == nil {
		p.lastSumSegIDs = make(map[string]struct{}, len(liveSegs))
	}
	for _, seg := range liveSegs {
		if seg.ID != "" {
			p.lastSumSegIDs[seg.ID] = struct{}{}
		}
	}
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
	p.summarizeMeetingDeltaOptsAsync(rec, true, false, true, deltaTranscript)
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
			p.preferredVoiceCompID = strings.TrimSpace(res.PreferredVoiceCompanionID)
		}
		p.mu.Unlock()
		p.invalidate()
	}()
}

func (p *Page) setPreferredVoiceCompanionAsync(targetID, displayName string) {
	targetID = strings.TrimSpace(targetID)
	p.mu.Lock()
	prev := p.preferredVoiceCompID
	p.preferredVoiceCompID = targetID
	p.mu.Unlock()
	p.invalidate()

	if p.client == nil {
		if targetID == "" {
			p.pushToast("对话语音输入已恢复自动模式", state.ToastInfo)
		} else {
			p.pushToast("对话语音输入已指定优先使用「"+displayName+"」麦克风", state.ToastSuccess)
		}
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		persisted, err := p.client.SetPreferredVoiceCompanion(ctx, targetID)
		if err != nil {
			p.mu.Lock()
			p.preferredVoiceCompID = prev
			p.lastError = "保存语音输入麦偏好失败：" + err.Error()
			p.mu.Unlock()
			p.pushToast("保存语音输入麦失败："+err.Error(), state.ToastError)
			p.invalidate()
			return
		}
		p.mu.Lock()
		p.preferredVoiceCompID = strings.TrimSpace(persisted)
		p.mu.Unlock()
		if persisted == "" {
			p.pushToast("对话语音输入已恢复自动模式", state.ToastInfo)
		} else {
			p.pushToast("对话语音输入已持久化优先使用「"+displayName+"」麦克风", state.ToastSuccess)
		}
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

func (p *Page) mergeWhispersLocked(incoming []api.NoosphereMeetingWhisper) []api.NoosphereMeetingWhisper {
	if len(incoming) == 0 {
		return nil
	}
	existing := make(map[string]struct{}, len(p.whispers))
	for _, w := range p.whispers {
		if w.ID != "" {
			existing[w.ID] = struct{}{}
		}
	}
	added := make([]api.NoosphereMeetingWhisper, 0, len(incoming))
	for _, w := range incoming {
		if w.ID != "" {
			if _, ok := existing[w.ID]; ok {
				continue
			}
			existing[w.ID] = struct{}{}
		}
		added = append(added, w)
	}
	if len(added) > 0 {
		p.whispers = append(added, p.whispers...)
		if len(p.whispers) > 32 {
			p.whispers = p.whispers[:32]
		}
	}
	return added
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
		if len(items) > 0 {
			p.mergeWhispersLocked(items)
		} else if !isRecordingState(p.recording.State) {
			p.whispers = nil
		}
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

func badgePill(pal theme.Palette, label string, bg, fg mygostyle.Color) {
	ui.Row().
		Style(mygostyle.Height(20), mygostyle.Padding(0, 7), mygostyle.Align(mygostyle.Center), mygostyle.Radius(10), mygostyle.Background(bg), mygostyle.NoShrink(true)).
		Children(func() {
			ui.Text(label).Style(mygostyle.FontSize(10.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
		})
}

func segmentedChip(pal theme.Palette, key, label string, active bool) ui.Element {
	bg := pal.CardBg
	fg := pal.Muted
	border := pal.Border
	weight := mygostyle.Regular
	if active {
		bg = pal.OrangeSoft
		fg = pal.Orange
		border = pal.Orange
		weight = mygostyle.Bold
	}
	attrs := []mygostyle.Attr{
		mygostyle.Height(26), mygostyle.Padding(0, 9), mygostyle.Align(mygostyle.Center),
		mygostyle.Radius(6), mygostyle.Background(bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(border),
		mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
	}
	if !active {
		attrs = append(attrs, mygostyle.Hover(mygostyle.Background(pal.CardHover), mygostyle.BorderColor(pal.BorderStrong)))
	}
	el := ui.Row().Key(key).Style(attrs...).Label(label)
	el.Children(func() {
		ui.Text(label).Style(mygostyle.FontSize(11.5), mygostyle.FontWeight(weight), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
	})
	return el
}

func segmentedChipReactive(pal theme.Palette, key, label string, activeFn func() bool) ui.Element {
	el := ui.Row().Key(key).
		Style(
			mygostyle.Height(26), mygostyle.Padding(0, 9), mygostyle.Align(mygostyle.Center),
			mygostyle.Radius(6), mygostyle.BorderWidth(1),
			mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
			mygostyle.Background(func() mygostyle.Color {
				if activeFn() {
					return pal.OrangeSoft
				}
				return pal.CardBg
			}),
			mygostyle.BorderColor(func() mygostyle.Color {
				if activeFn() {
					return pal.Orange
				}
				return pal.Border
			}),
		).Label(label)
	el.Children(func() {
		ui.Text(label).Style(
			mygostyle.FontSize(11.5),
			mygostyle.FontWeight(func() mygostyle.Weight {
				if activeFn() {
					return mygostyle.Bold
				}
				return mygostyle.Regular
			}),
			mygostyle.TextColor(func() mygostyle.Color {
				if activeFn() {
					return pal.Orange
				}
				return pal.Muted
			}),
			mygostyle.NoWrap(true),
		)
	})
	return el
}

func smallGhostButton(pal theme.Palette, key, iconName, label string) ui.Element {
	el := ui.Row().Key(key).
		Style(
			mygostyle.Height(28), mygostyle.Padding(0, 9), mygostyle.Gap(5),
			mygostyle.Align(mygostyle.Center), mygostyle.Radius(7),
			mygostyle.Background(pal.CardBg), mygostyle.BorderWidth(1), mygostyle.BorderColor(pal.Border),
			mygostyle.Hover(mygostyle.Background(pal.CardHover), mygostyle.BorderColor(pal.BorderStrong)),
			mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.NoShrink(true),
		).Label(label)
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(mygostyle.FontSize(12.5), mygostyle.TextColor(pal.Muted))
		}
		ui.Text(label).Style(mygostyle.FontSize(11.5), mygostyle.TextColor(pal.Ink), mygostyle.NoWrap(true))
	})
	return el
}

func primaryAccentButton(pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Orange
	fg := mygostyle.Hex("#FFFFFF")
	cur := mygostyle.CursorPointer
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
		cur = mygostyle.CursorDefault
	}
	el := ui.Row().Key(key).
		Style(
			mygostyle.Height(32), mygostyle.Padding(0, 12), mygostyle.Gap(6),
			mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.Radius(8), mygostyle.Background(bg), mygostyle.Cursor(cur),
			mygostyle.NoShrink(true),
		).Label(label).
		Disabled(disabled)
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(mygostyle.FontSize(13.5), mygostyle.TextColor(fg))
		}
		ui.Text(label).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
	})
	return el
}

func primaryAccentButtonReactive(pal theme.Palette, key, iconName, label string, disabledFn func() bool) ui.Element {
	el := ui.Row().Key(key).
		Style(
			mygostyle.Height(32), mygostyle.Padding(0, 12), mygostyle.Gap(6),
			mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.Radius(8), mygostyle.NoShrink(true),
			mygostyle.Background(func() mygostyle.Color {
				if disabledFn() {
					return pal.SubmitDisabled
				}
				return pal.Orange
			}),
			mygostyle.Cursor(func() mygostyle.CursorShape {
				if disabledFn() {
					return mygostyle.CursorDefault
				}
				return mygostyle.CursorPointer
			}),
		).Label(label).
		Disabled(disabledFn)
	el.Children(func() {
		fg := func() mygostyle.Color {
			if disabledFn() {
				return pal.Subtle
			}
			return mygostyle.Hex("#FFFFFF")
		}
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(mygostyle.FontSize(13.5), mygostyle.TextColor(fg))
		}
		ui.Text(label).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
	})
	return el
}

func dangerButton(pal theme.Palette, key, iconName, label string, disabled bool) ui.Element {
	bg := pal.Red
	fg := mygostyle.Hex("#FFFFFF")
	cur := mygostyle.CursorPointer
	if disabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
		cur = mygostyle.CursorDefault
	}
	el := ui.Row().Key(key).
		Style(
			mygostyle.Height(30), mygostyle.Padding(0, 11), mygostyle.Gap(5),
			mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.Radius(7), mygostyle.Background(bg), mygostyle.Cursor(cur),
			mygostyle.NoShrink(true),
		).Label(label).
		Disabled(disabled)
	el.Children(func() {
		if svg := theme.Icon(iconName); svg != nil {
			ui.Icon(svg).Style(mygostyle.FontSize(13), mygostyle.TextColor(fg))
		}
		ui.Text(label).Style(mygostyle.FontSize(12), mygostyle.FontWeight(mygostyle.Bold), mygostyle.TextColor(fg), mygostyle.NoWrap(true))
	})
	return el
}
