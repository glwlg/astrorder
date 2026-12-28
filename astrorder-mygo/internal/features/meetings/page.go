// Package meetings implements the native MyGo Braun ET66 Meetings, Recording,
// Remote Audio Companion & Audio Waveform Player workbench (`meetings` + `workspace-meetings`).
package meetings

import (
	"context"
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

// Page owns the complete native MyGo Meetings, Recording, Audio Companion & Waveform Player workbench.
type Page struct {
	store  *state.Store
	client *api.Client

	// Guarded shared state (mutated by background HTTP/audio goroutines and read via snapshot in View).
	mu                  sync.RWMutex
	initialized         bool
	loadingMeetings     bool
	loadingCompanions   bool
	loadingActions      bool
	loadingSettings     bool
	recordingBusy       bool
	summarizing         bool
	triaging            bool
	savingMeeting       bool
	testingSettings     bool
	savingSettings      bool
	lastError           string
	meetings            []api.MeetingRecord
	recording           api.NativeRecordingStatus
	lastRecPoll         time.Time
	recordingPolling    bool
	companions          []api.AudioCompanionInfo
	companionBinaryOK   bool
	networkCfg          api.NetworkConfig
	globalActionItems   []api.MeetingActionItem
	globalOpenActions   int
	settings            api.MeetingSettings
	settingsTestResult  *api.MeetingSettingsTestResponse
	localVoicePlugin    api.AudioPluginStatus
	voiceprintPlugin    api.AudioPluginStatus
	localTTSPlugin      api.AudioPluginStatus
	speakerProfiles     []api.SpeakerProfile
	triageResult        map[string]any
	triageMeetingID     string
	pendingSyncSelected bool
	pendingSyncSettings bool
	pendingSyncPairing  bool
	pendingSelectID     string
	syncedCaptureMode   string
	syncedCompanionID   string
	syncedMeetingID     string
	syncedMeetingTitle  string

	// Audio waveform player (owns its own internal lock)
	player *waveformPlayer

	// UI-thread-only view & input state (read/written exclusively inside View or synchronously before first View).
	activeTab             string // TabMinutes | TabTranscript | TabActions | TabSettings
	statusFilter          string // FilterAll | FilterRecording | FilterPending | FilterCompleted
	searchQuery           string
	selectedMeetingID     string
	confirmDeleteID       string
	selectedCompanionID   string // "" / "local" or remote companion ID
	captureMode           string // CaptureDual | CaptureSystem | CaptureMic
	companionModalOpen    bool
	pairingServerURL      string
	pairingToken          string
	pairingDeviceLabel    string
	selectedAudioIdx      int
	highlightedSegmentID  string
	minutesEditMode       bool
	editTitle             string
	editDate              string
	editParticipants      string
	editNotes             string
	editMarkdown          string
	blankTitle            string
	blankPasteMode        bool
	blankPasteDraft       string
	transcriptSearch      string
	transcriptSpeakerFilt string
	quickNoteDraft        string
	actionsScopeAll       bool
	actionsStatusFilter   string // "all" | "open" | "done"
	addingAction          bool
	newActionText         string
	newActionOwner        string
	newActionDue          string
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
	renamingProfileID     string
	renameProfileDraft    string
	confirmDeleteProfID   string

	// Persistent UI handles & markdown options
	waveHandle    ui.Handle
	mdOpts        markdown.Options
	mdDark        bool
	mdInitialized bool

	// Services & testable hooks
	svcMu          sync.RWMutex
	services       ui.Services
	hasServices    bool
	openExternalFn func(string, ui.Services) error
}

// NewPage constructs a Meetings workbench Page wired to store and client.
func NewPage(store *state.Store, client *api.Client) *Page {
	if store == nil {
		store = state.NewStore()
	}
	return &Page{
		store:               store,
		client:              client,
		player:              newWaveformPlayer(),
		activeTab:           TabMinutes,
		statusFilter:        FilterAll,
		captureMode:         CaptureDual,
		pairingDeviceLabel:  "公司笔记本",
		actionsStatusFilter: "all",
		settingsModelSource: "global",
		settingsSummaryStyle: "concise",
		settingsAutoInterval: "30",
		syncedCaptureMode:    CaptureDual,
		openExternalFn:       bridge.OpenExternal,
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
// starts native recording when idle, resumes when paused, or stops when actively recording.
func (p *Page) TriggerQuickRecord() {
	if p == nil {
		return
	}
	p.mu.RLock()
	recState := strings.ToLower(strings.TrimSpace(p.recording.State))
	p.mu.RUnlock()

	switch recState {
	case "recording":
		p.stopRecordingAsync()
	case "paused":
		p.resumeRecordingAsync()
	case "stopping":
		return
	default:
		p.startRecordingAsync()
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
	Meetings           []api.MeetingRecord
	Recording          api.NativeRecordingStatus
	Companions         []api.AudioCompanionInfo
	CompanionBinaryOK  bool
	NetworkCfg         api.NetworkConfig
	GlobalActions      []api.MeetingActionItem
	GlobalOpenActions  int
	Settings           api.MeetingSettings
	SettingsTestResult *api.MeetingSettingsTestResponse
	LocalVoicePlugin   api.AudioPluginStatus
	VoiceprintPlugin   api.AudioPluginStatus
	LocalTTSPlugin     api.AudioPluginStatus
	SpeakerProfiles    []api.SpeakerProfile
	TriageResult       map[string]any
	TriageMeetingID    string
	LoadingMeetings    bool
	LoadingCompanions  bool
	LoadingActions     bool
	LoadingSettings    bool
	RecordingBusy      bool
	Summarizing        bool
	Triaging           bool
	SavingMeeting      bool
	TestingSettings    bool
	SavingSettings     bool
	LastError          string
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
	snap := pageSnapshot{
		Meetings:          meetingsCopy,
		Recording:         cloneRecordingStatus(p.recording),
		Companions:        append([]api.AudioCompanionInfo(nil), p.companions...),
		CompanionBinaryOK: p.companionBinaryOK,
		NetworkCfg:        p.networkCfg,
		GlobalActions:     append([]api.MeetingActionItem(nil), p.globalActionItems...),
		GlobalOpenActions: p.globalOpenActions,
		Settings:          p.settings,
		LocalVoicePlugin:  p.localVoicePlugin,
		VoiceprintPlugin:  p.voiceprintPlugin,
		LocalTTSPlugin:    p.localTTSPlugin,
		SpeakerProfiles:   append([]api.SpeakerProfile(nil), p.speakerProfiles...),
		TriageMeetingID:   p.triageMeetingID,
		LoadingMeetings:   p.loadingMeetings,
		LoadingCompanions: p.loadingCompanions,
		LoadingActions:    p.loadingActions,
		LoadingSettings:   p.loadingSettings,
		RecordingBusy:     p.recordingBusy,
		Summarizing:       p.summarizing,
		Triaging:          p.triaging,
		SavingMeeting:     p.savingMeeting,
		TestingSettings:   p.testingSettings,
		SavingSettings:    p.savingSettings,
		LastError:         p.lastError,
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
}

func (p *Page) syncPendingFormDrafts(snap pageSnapshot) {
	p.mu.Lock()
	syncSel := p.pendingSyncSelected
	syncSet := p.pendingSyncSettings
	syncPair := p.pendingSyncPairing
	selectID := p.pendingSelectID
	p.pendingSyncSelected = false
	p.pendingSyncSettings = false
	p.pendingSyncPairing = false
	p.pendingSelectID = ""
	p.mu.Unlock()

	if selectID != "" {
		if rec := p.findMeeting(snap.Meetings, selectID); rec != nil {
			p.selectMeeting(*rec)
			syncSel = false
		}
	}
	if syncSel {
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
	p.mu.Unlock()
}

func (p *Page) populateMeetingForm(rec api.MeetingRecord) {
	p.editTitle = rec.Title
	p.editDate = rec.MeetingDate
	if p.editDate == "" {
		p.editDate = todayDateString()
	}
	p.editParticipants = strings.Join(rec.Participants, ", ")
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

func (p *Page) selectMeeting(rec api.MeetingRecord) {
	p.selectedMeetingID = rec.ID
	p.selectedAudioIdx = 0
	p.confirmDeleteID = ""
	p.minutesEditMode = false
	p.highlightedSegmentID = ""
	p.populateMeetingForm(rec)
	p.syncMeetingAudio(&rec)
}

func (p *Page) startBlankNewMeeting() {
	p.selectedMeetingID = ""
	p.selectedAudioIdx = 0
	p.confirmDeleteID = ""
	p.minutesEditMode = false
	p.blankPasteMode = false
	p.blankPasteDraft = ""
	p.blankTitle = ""
	p.editTitle = ""
	p.editDate = todayDateString()
	p.editParticipants = ""
	p.editNotes = ""
	p.editMarkdown = ""
	p.player.clear(0)
	if p.activeTab == TabTranscript {
		p.activeTab = TabMinutes
	}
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

	// Schedule 1Hz live polling while native recording is active.
	if isRecordingState(snap.Recording.State) && p.client != nil {
		c.After(time.Second)
		p.maybePollRecordingStatus()
	}

	availW, _ := c.Size()
	compact := availW > 0 && availW < 880
	sidebarW := float32(284)
	if compact {
		sidebarW = 236
	}

	selected := p.findMeeting(snap.Meetings, p.selectedMeetingID)

	ui.Column(c.Key("meetings-workbench-root")).
		Fill().
		Background(pal.CanvasBg).
		MinWidth(0).
		Children(func() {
			// 1. Live Recording & Remote Audio Companion Header/Toolbar
			p.renderRecordingToolbar(c, pal, snap, compact)

			// 2. Main Split Body: Left Meetings Column + Right Detail Workbench
			ui.Row(c.Key("meetings-body-split")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					// Left Column: Search, status filter, Braun orange 开始录音, scrollable meetings list
					p.renderSidebar(c, pal, snap, sidebarW)

					// Right Detail Column
					ui.Column(c.Key("meetings-detail-pane")).
						Grow(1).
						FillHeight().
						MinWidth(0).
						MinHeight(0).
						Background(pal.CanvasBg).
						Children(func() {
							p.renderDetailTabBar(c, pal, snap, selected)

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

							// Scrollable right detail content
							ui.Scroll(c.Key("meetings-detail-scroll")).
								Grow(1).
								FillWidth().
								MinHeight(0).
								Children(func() {
									ui.Column(c.Key("meetings-detail-inner")).
										FillWidth().
										Padding(16, 20).
										Gap(14).
										Children(func() {
											// Audio Waveform Player when a meeting is open on minutes/transcript tabs
											if selected != nil && (p.activeTab == TabMinutes || p.activeTab == TabTranscript) {
												p.renderWaveformPlayer(c, pal, selected)
											}

											switch p.activeTab {
											case TabTranscript:
												p.renderTranscriptTab(c, pal, snap, selected)
											case TabActions:
												p.renderActionsTab(c, pal, snap, selected)
											case TabSettings:
												p.renderSettingsTab(c, pal, snap)
											default:
												if selected == nil {
													p.renderBlankWelcomeView(c, pal, snap)
												} else {
													p.renderMinutesTab(c, pal, snap, *selected)
												}
											}
										})
								})
						})
				})
		})

	// 3. Remote Audio Companion Modal Overlay
	if p.companionModalOpen {
		p.renderCompanionModal(c, pal, snap)
	}

	// Mirror UI-thread recording inputs so TriggerQuickRecord() is race-free from any goroutine.
	p.syncRecordingInputsToLocked()
}

func (p *Page) renderDetailTabBar(c *ui.Context, pal theme.Palette, snap pageSnapshot, selected *api.MeetingRecord) {
	openActions := snap.GlobalOpenActions
	if selected != nil {
		openActions = openActionCount(*selected)
	}

	tabs := []struct {
		id    string
		label string
		icon  string
		badge int
	}{
		{id: TabMinutes, label: "纪要与决策", icon: "file", badge: 0},
		{id: TabTranscript, label: "实时转写", icon: "mic", badge: 0},
		{id: TabActions, label: "待办事项", icon: "tasks", badge: openActions},
		{id: TabSettings, label: "录音设置与声纹", icon: "sliders", badge: 0},
	}

	ui.Row(c.Key("meetings-detail-tabbar")).
		FillWidth().
		Height(44).
		Padding(0, 18).
		Gap(6).
		AlignItems(ui.Center).
		Background(pal.CardActive).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			for _, t := range tabs {
				t := t
				active := p.activeTab == t.id
				bg := ui.Transparent
				fg := pal.Muted
				border := ui.Transparent
				if active {
					bg = pal.CardBg
					fg = pal.Ink
					border = pal.BorderStrong
				}
				tabEl := ui.Row(c.Key("meetings-tab-"+t.id)).
					Height(30).
					Padding(0, 11).
					Gap(6).
					AlignItems(ui.Center).
					Radius(7).
					Background(bg).
					Border(1, border).
					Label(t.label).
					Cursor(ui.CursorPointer).
					Shrink(0)
				if !active && tabEl.Hovered() {
					tabEl.Background(pal.CardHover)
				}
				tabEl.Children(func() {
					if svg := theme.Icon(t.icon); svg != nil {
						icCol := pal.Muted
						if active {
							icCol = pal.Orange
						}
						ui.Icon(c, svg).FontSize(13).TextColor(icCol)
					}
					txt := ui.Text(c, t.label).FontSize(12.5).TextColor(fg).NoWrap()
					if active {
						txt.Bold()
					}
					if t.badge > 0 {
						badgePill(c, pal, fmt.Sprintf("%d", t.badge), pal.OrangeSoft, pal.Orange)
					}
				})
				if tabEl.Clicked() {
					p.SetTab(t.id)
				}
			}

			ui.Spacer(c)

			if selected != nil {
				st := meetingStatus(*selected, snap.Recording)
				stBg := pal.WellBg
				stFg := pal.Muted
				switch st {
				case FilterRecording:
					stBg = pal.RedSoft
					stFg = pal.Red
				case FilterCompleted:
					stBg = pal.EmeraldSoft
					stFg = pal.Emerald
				case FilterPending:
					stBg = pal.AmberSoft
					stFg = pal.Amber
				}
				badgePill(c, pal, meetingStatusLabel(st), stBg, stFg)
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
		p.mu.Lock()
		p.recordingPolling = false
		if err == nil {
			p.recording = st
		}
		p.mu.Unlock()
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
