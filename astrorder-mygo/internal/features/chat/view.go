// Package chat implements the Braun ET66 centerpiece chat experience for
// Astrorder MyGo: centered 1280px reading column, 60px top header, smooth
// virtualized message stream with full ui/markdown, live process timeline,
// inline approval cards, 1:1 Braun ET66 composer (draft shelf, grouped models,
// dedicated reasoning effort control, drag-and-drop & clipboard media paste),
// left-aligned slash/mention/skill picker, and zero-shift floating toasts.
package chat

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/live2d"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Callbacks connects chat view interactions to parent shell actions.
// Any nil callback safely falls back to direct Store mutations.
type Callbacks struct {
	OnOpenSidecar   func(tab state.SidecarTab)
	OnSelectSession func(agentID, sessionID string)
	OnOpenLightbox  func(imgs []state.LightboxImage, idx int)
	OnOpenStudio    func()
}

// View renders the active chat workspace and its floating overlays.
type View struct {
	store  *state.Store
	client *api.Client
	cb     Callbacks

	// Persistent UI widget states & handles (kept across frames)
	rootHandle          ui.Handle
	readingColHandle    ui.Handle
	composerHandle      ui.Handle
	composerInputHandle ui.Handle
	draftBtnHandle      ui.Handle
	modelBtnHandle      ui.Handle
	effortBtnHandle     ui.Handle
	worktreeBtnHandle   ui.Handle
	siblingsBtnHandle   ui.Handle
	approvalBtnHandle   ui.Handle
	renameInputHandle   ui.Handle

	listState     ui.ListState
	mdOpts        markdown.Options
	mdDark        bool
	mdInitialized bool

	// Composer text synchronization with Store
	inputBuf             string
	lastSyncedStoreInput string
	modelSearchBuf       string
	goalObjectiveBuf     string

	// Header inline rename state
	renamingSessionKey string
	renameDraft        string

	// Process timeline & step collapse state
	expandedTimelines    map[string]bool
	collapsedTimeline    map[string]bool
	expandedSteps        map[string]bool
	expandedStepOutputs  map[string]bool
	expandedLongMsgs     map[string]bool
	expandedNotices      map[string]bool
	expandedCodeComments map[string]bool
	asyncQuestionPicks   map[string]string
	asyncQuestionForms   map[string]*asyncQuestionFormState
	syncUserInputForms   map[string]*syncUserInputFormState

	// Dedicated effort slider animation state (inspired by examples/effort-slider)
	effortSliderVal   float64
	effortFrom        float64
	effortTarget      int
	effortMovedAt     time.Time
	effortHolding     bool
	effortHeld        float64
	effortInitialized bool

	// Session tracking & async pagination (loadingOlder* guarded by metaMu)
	lastSessionKey             string
	listUIKey                  string
	streamPaginationCheckedKey string
	loadingOlderCursor         string
	loadingOlder               bool
	voiceRecording             bool

	// Scroll position tracking (avoids ui.ListState.Visible()/AtEnd() s.read double-rebuilds)
	listScrollState      ui.ScrollState
	listScrollLaidOutKey string
	listScrollLastY      float32
	listScrollLastRowCnt int
	listScrollActiveAt   time.Time
	listScrollToEndPend  bool

	// Right-side message quick-jump rail ("星轨时间轴", 1:1 TurnMinimap.tsx)
	minimapNodesVer       uint64
	minimapNodesSess      string
	minimapNodes          []turnMinimapNode
	minimapVisFirst       int
	minimapVisLast        int
	minimapLayoutFirst    int
	minimapLayoutLast     int
	minimapActiveID       string
	minimapPinnedID       string
	minimapPinnedAt       time.Time
	minimapPinnedScrollY  float32
	minimapHighlightID    string
	minimapHighlightUntil time.Time
	minimapHoveredID      string

	// Cached stream rows keyed by store version + session key
	rowsVersion    uint64
	rowsSessionKey string
	cachedRows     []streamRow

	// Per-message parsed body & timeline summary caches (cleared on session switch)
	parsedRowCache map[string]*cachedParsedRow
	timelineCache  map[string]*cachedTimelineMeta

	// Memoized QuickConfirm keyword/tail check for the latest assistant message
	qcMemoValid     bool
	qcMemoMsgID     string
	qcMemoText      string
	qcMemoTail      string
	qcMemoTailRunes int
	qcMemoKW        *QuickConfirmSuggestion

	// Cached Swarm projection for CompanionStage (avoids per-frame slice allocation)
	companionSwarmSessKey string
	companionSwarmActive  bool
	companionSwarmTitle   string
	companionSwarmGoal    string
	companionSwarmTotal   int
	companionSwarmWorking int
	companionSwarmWaiting int
	companionSwarmMembers []api.SessionSwarmMember
	companionSwarmVer     uint64
	companionSwarmPtr     *api.SessionSwarm

	// Cached effort options & formatted composer strings (avoids per-frame slice/fmt.Sprintf allocs)
	effortsCacheValid bool
	effortsCacheVer   uint64
	effortsCacheSess  string
	cachedEfforts     []state.EffortOption

	composerFmtValid      bool
	composerFmtVer        uint64
	composerFmtCompact    bool
	composerFmtUltra      bool
	composerFmtVeryNarrow bool
	composerFmtSibText    string
	composerFmtChgText    string
	composerFmtInsText    string
	composerFmtDelText    string
	composerFmtDraftText  string
	composerFmtUsageText  string
	composerFmtSpeedText  string

	// Cached read-only frame snapshot keyed by store version + failed-command version
	snapCacheValid     bool
	snapCacheVer       uint64
	snapCacheFailedVer uint64
	cachedSnap         viewSnapshot

	// Cached async-loaded session metadata
	metaMu               sync.RWMutex
	agentCommands        map[string][]api.AgentCommand
	agentMentions        map[string][]api.AgentMention
	sessionSkills        map[string][]api.SessionSkill
	fileMentions         map[string][]api.FileTreeEntry
	fileMentionQuery     map[string]string
	fileMentionFetching  map[string]bool
	botsFetchedAt        time.Time
	botsFetching         bool
	modelSupportedEffort map[string][]string
	modelReasoningRO     map[string]bool
	fetchedMeta          map[string]bool
	fetchedDraftScope    map[string]bool
	fetchedWorktreeWS    map[string]bool

	// Decoded image thumbnail cache (keyed by attachment key or URL, LRU-bounded)
	imgMu       sync.RWMutex
	imgCache    map[string]*ui.Bitmap
	imgBytes    map[string][]byte
	imgOrder    []string
	imgFetching map[string]bool
	imgFailed   map[string]bool

	// Session-scoped failed command IDs (only failures from this live UI session appear above composer)
	failedCmdMu         sync.RWMutex
	sessionFailedCmdIDs map[string]bool
	failedCmdVer        uint64

	// QuickConfirmBar decision-model cache & per-message submit status
	qcMu                sync.RWMutex
	qcCache             map[string]qcCachedDecision
	qcInFlight          map[string]bool
	qcBusy              map[string]bool
	qcSent              map[string]bool
	qcUnconfiguredUntil time.Time

	// Top-right WorkspaceChangesPanel state (Swarm / 子代理 · 定时任务 · 产物)
	changesPanelOpen     bool
	changesTab           string
	changesTabPickedFor  string
	swarmInnerTab        string
	schedFormOpen        bool
	schedEditingID       string
	schedFormName        string
	schedFormPrompt      string
	schedFormMode        string
	schedFormDailyTime   string
	schedFormInterval    string
	schedFormCron        string
	schedFormRunAt       string
	schedFormWhenBusy    string
	schedConfirmDeleteID string

	// Async Swarm / Schedules / WSL environment cache (guarded by changesMu)
	changesMu             sync.RWMutex
	swarmBySession        map[string]api.SessionSwarmDetail
	swarmLoading          map[string]bool
	swarmErr              map[string]string
	schedulesBySession    map[string][]api.SessionSchedule
	schedulesLoading      map[string]bool
	schedulesErr          map[string]string
	fetchedChanges        map[string]bool
	schedBusyID           string
	schedSaving           bool
	schedFormClosePending bool
	lastChangesToastID    string
	wslEnvDistro          string
	wslEnvFetched         bool

	// Session-safe in-flight attachment uploads (guarded by attUploadMu)
	attUploadMu sync.Mutex
	attUploads  map[string]*pendingAttachmentUpload

	// Composer GitLab CI status cache (guarded by gitlabMu; UI thread reads lock-free via gitlabVer)
	gitlabMu          sync.RWMutex
	gitlabCache       map[string]*gitlabComposerCacheEntry
	gitlabVer         atomic.Uint64
	gitlabUIVer       uint64
	gitlabUIScope     string
	gitlabUIBranch    string
	gitlabUIEntry     *gitlabComposerCacheEntry
	gitlabNextCheckAt time.Time

	// Right-side floating Live2D companion stage ("工位小剧场")
	companionStage *live2d.CompanionStage

	// Cross-platform paste hook guard (used on js/wasm)
	pasteHookInstalled   bool
	suppressMainToasts   bool
	attachSeq            atomic.Uint64
	pendingComposerFocus atomic.Bool
	servicesMu           sync.RWMutex
	services           ui.Services
	hasServices        bool

	// Last observed window/chrome state for single-frame post-layout optical centering settle.
	lastLayoutWinW             float32
	lastLayoutRootX            float32
	lastLayoutRootW            float32
	lastLayoutSidebarCollapsed bool
	lastLayoutSidecarOpen      bool
}

type pendingAttachmentUpload struct {
	done       chan struct{}
	sessionKey string
	uploaded   api.Attachment
	err        error
}

// New constructs a chat View wired to store, api client, and shell callbacks.
func New(store *state.Store, client *api.Client, cb Callbacks) *View {
	if store == nil {
		store = state.NewStore()
	}
	v := &View{
		store:                store,
		client:               client,
		cb:                   cb,
		expandedTimelines:    make(map[string]bool),
		collapsedTimeline:    make(map[string]bool),
		expandedSteps:        make(map[string]bool),
		expandedStepOutputs:  make(map[string]bool),
		expandedLongMsgs:     make(map[string]bool),
		expandedNotices:      make(map[string]bool),
		expandedCodeComments: make(map[string]bool),
		asyncQuestionPicks:   make(map[string]string),
		asyncQuestionForms:   make(map[string]*asyncQuestionFormState),
		syncUserInputForms:   make(map[string]*syncUserInputFormState),
		agentCommands:        make(map[string][]api.AgentCommand),
		agentMentions:        make(map[string][]api.AgentMention),
		sessionSkills:        make(map[string][]api.SessionSkill),
		fileMentions:         make(map[string][]api.FileTreeEntry),
		fileMentionQuery:     make(map[string]string),
		fileMentionFetching:  make(map[string]bool),
		modelSupportedEffort: make(map[string][]string),
		modelReasoningRO:     make(map[string]bool),
		fetchedMeta:          make(map[string]bool),
		fetchedDraftScope:    make(map[string]bool),
		fetchedWorktreeWS:    make(map[string]bool),
		imgCache:             make(map[string]*ui.Bitmap),
		imgBytes:             make(map[string][]byte),
		imgFetching:          make(map[string]bool),
		imgFailed:            make(map[string]bool),
		sessionFailedCmdIDs:  make(map[string]bool),
		qcCache:              make(map[string]qcCachedDecision),
		qcInFlight:           make(map[string]bool),
		qcBusy:               make(map[string]bool),
		qcSent:               make(map[string]bool),
		swarmBySession:       make(map[string]api.SessionSwarmDetail),
		swarmLoading:         make(map[string]bool),
		swarmErr:             make(map[string]string),
		schedulesBySession:   make(map[string][]api.SessionSchedule),
		schedulesLoading:     make(map[string]bool),
		schedulesErr:         make(map[string]string),
		fetchedChanges:       make(map[string]bool),
		attUploads:           make(map[string]*pendingAttachmentUpload),
		parsedRowCache:       make(map[string]*cachedParsedRow),
		timelineCache:        make(map[string]*cachedTimelineMeta),
		gitlabCache:          make(map[string]*gitlabComposerCacheEntry),
		companionStage:       live2d.NewCompanionStage(),
	}
	return v
}

const chatScrollCompanionPauseWindow = 220 * time.Millisecond

// snapshot captures a consistent read-only view of Store state for a single frame.
type viewSnapshot struct {
	Dark           bool
	Session        api.Session
	HasSession     bool
	SessionKey     string
	Agent          api.Agent
	Agents         map[string]api.Agent
	AllSessions    map[string]api.Session
	Project        api.Project
	HasProject     bool
	ProjectApp     api.ProjectAppearance
	CollabStageEnabled   bool
	CollabStageCollapsed bool
	GitLabEnabled        bool
	VoiceInputEnabled    bool
	GitDiffEnabled       bool
	GitLabScopeKey       string
	Live2DPaused         bool
	Live2DSkins          map[string]string
	Messages        []api.Message
	NextCursor      string
	MessagesLoading bool
	MessagesLoaded  bool
	Connected       bool
	StreamingIDs    map[string]bool
	ProcessSteps    []state.ProcessStep
	Tasks           []api.Task
	Commands        []api.Command
	AllCommands     []api.Command
	AcceptedCmdIDs  map[string]bool
	Approvals      []api.Approval
	Usage          api.SessionUsage
	Composer       state.ComposerState
	GitStatus      api.GitStatus
	Worktrees      []api.GitWorktreeEntry
	FileTree       api.FileTree
	Bots           []api.BotSummary
	SidecarOpen      bool
	SidecarTab       state.SidecarTab
	SidebarCollapsed bool
	ChatHomeActive   bool
	NoospherePrior   []state.NoospherePriorSegment
	SiblingCount   int
	Siblings       []api.Session
	DraftScope     string
	DraftLabel     string
	Drafts         []state.DraftItem
	DraftOpen      bool
	PickerOpen     bool
	PickerMode     state.PickerMode
	PickerItems    []state.PickerItem
	PickerSelected int
	Toasts         []state.Toast
	Version        uint64
}

func (v *View) snapshot() viewSnapshot {
	return *v.snapshotPtr()
}

func (v *View) snapshotPtr() *viewSnapshot {
	storeVer := v.store.Version()
	v.failedCmdMu.RLock()
	failedVer := v.failedCmdVer
	v.failedCmdMu.RUnlock()
	if v.snapCacheValid && v.snapCacheVer == storeVer && v.snapCacheFailedVer == failedVer {
		return &v.cachedSnap
	}

	var snap viewSnapshot
	snap.Version = storeVer
	v.store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.ChatHomeActive = st.Noosphere.ChatHomeActive
		snap.NoospherePrior = state.NoospherePriorSegments(st)
		snap.SessionKey = st.ActiveSessionKey
		snap.CollabStageEnabled = state.DefaultPluginEnabled("workspace-collab-stage")
		if enabled, ok := st.EnabledPlugins["workspace-collab-stage"]; ok {
			snap.CollabStageEnabled = enabled
		} else {
			for _, pl := range st.PluginCatalog {
				if pl.ID == "workspace-collab-stage" {
					snap.CollabStageEnabled = pl.Enabled
					break
				}
			}
		}
		snap.GitLabEnabled = state.DefaultPluginEnabled("gitlab-ci-viewer")
		if enabled, ok := st.EnabledPlugins["gitlab-ci-viewer"]; ok {
			snap.GitLabEnabled = enabled
		} else {
			for _, pl := range st.PluginCatalog {
				if pl.ID == "gitlab-ci-viewer" {
					snap.GitLabEnabled = pl.Enabled
					break
				}
			}
		}
		snap.VoiceInputEnabled = state.IsPluginEnabledInMap(st.EnabledPlugins, "voice-input")
		snap.GitDiffEnabled = state.IsPluginEnabledInMap(st.EnabledPlugins, "git-diff-viewer") ||
			state.IsPluginEnabledInMap(st.EnabledPlugins, "diff-viewer")
		snap.CollabStageCollapsed = st.CollabStageCollapsed
		snap.Live2DPaused = st.Live2DPaused
		if len(st.Live2DSkins) > 0 {
			snap.Live2DSkins = make(map[string]string, len(st.Live2DSkins))
			for k, val := range st.Live2DSkins {
				snap.Live2DSkins[k] = val
			}
		}
		if len(st.Agents) > 0 {
			snap.Agents = make(map[string]api.Agent, len(st.Agents))
			for k, ag := range st.Agents {
				snap.Agents[k] = ag
			}
		}
		if len(st.Sessions) > 0 {
			snap.AllSessions = make(map[string]api.Session, len(st.Sessions))
			for k, s := range st.Sessions {
				snap.AllSessions[k] = s
			}
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			snap.Session = sess
			snap.HasSession = true
			if ag, ok := st.Agents[sess.AgentID]; ok {
				snap.Agent = ag
			}
			for _, pr := range st.Projects {
				if (sess.ProjectID != "" && (pr.ProjectID == sess.ProjectID || pr.ID == sess.ProjectID)) ||
					(sess.Workspace != "" && sameWorkspace(pr.Workspace, sess.Workspace)) {
					snap.Project = pr
					snap.HasProject = true
					break
				}
			}
			snap.ProjectApp = lookupChatProjectAppearance(st.ProjectAppearances, st.Agents, snap.Session, snap.Project, snap.HasProject)
			if normWS := chatNormWorkspace(sess.Workspace); normWS != "" {
				conn := strings.TrimSpace(sess.ConnectionID)
				if conn == "" {
					conn = "local"
				}
				snap.GitLabScopeKey = conn + "::" + normWS
			}
		}
		if msgs := st.Messages[snap.SessionKey]; len(msgs) > 0 {
			snap.Messages = append([]api.Message(nil), msgs...)
		}
		snap.NextCursor = st.MessageNextCursor[snap.SessionKey]
		snap.MessagesLoading = st.MessagesLoading[snap.SessionKey]
		snap.MessagesLoaded = st.MessagesLoaded[snap.SessionKey]
		snap.Connected = st.Connected
		if sm := st.StreamingMessageIDs[snap.SessionKey]; len(sm) > 0 {
			snap.StreamingIDs = make(map[string]bool, len(sm))
			for id, ok := range sm {
				if ok {
					snap.StreamingIDs[id] = true
				}
			}
		}
		if steps := st.ProcessSteps[snap.SessionKey]; len(steps) > 0 {
			snap.ProcessSteps = append([]state.ProcessStep(nil), steps...)
		}
		if tasks := st.Tasks[snap.SessionKey]; len(tasks) > 0 {
			snap.Tasks = append([]api.Task(nil), tasks...)
		}
		if cmds := st.Commands[snap.SessionKey]; len(cmds) > 0 {
			snap.AllCommands = append([]api.Command(nil), cmds...)
			for _, cmd := range cmds {
				if cmd.Action == "stop" || cmd.Action == "approve" || cmd.Action == "cancel" {
					continue
				}
				if cmd.State == "accepted" || cmd.State == "running" || cmd.State == "completed" {
					if snap.AcceptedCmdIDs == nil {
						snap.AcceptedCmdIDs = make(map[string]bool)
					}
					if cmd.ID != "" {
						snap.AcceptedCmdIDs[cmd.ID] = true
					}
				}
				if cmd.State == "queued" || (cmd.State == "failed" && v.isSessionFailedCommand(cmd.ID)) {
					snap.Commands = append(snap.Commands, cmd)
				}
			}
		}
		for _, ap := range st.Approvals {
			if ap.State != "pending" {
				continue
			}
			if snap.HasSession && ap.SessionID != "" && ap.SessionID != snap.Session.ID {
				continue
			}
			if snap.HasSession && ap.AgentID != "" && ap.AgentID != snap.Session.AgentID {
				continue
			}
			snap.Approvals = append(snap.Approvals, ap)
		}
		sort.Slice(snap.Approvals, func(i, j int) bool {
			return snap.Approvals[i].ID < snap.Approvals[j].ID
		})
		snap.Usage = st.UsageBySession[snap.SessionKey]
		snap.Composer = st.Composer
		snap.Composer.Attachments = append([]state.ComposerAttachment(nil), st.Composer.Attachments...)
		snap.Composer.SessionRefs = append([]state.ComposerSessionRef(nil), st.Composer.SessionRefs...)
		snap.Composer.ModelChoices = append([]api.ModelChoice(nil), st.Composer.ModelChoices...)
		snap.Composer.ModelGroups = append([]state.ModelGroup(nil), st.Composer.ModelGroups...)
		snap.GitStatus = st.Sidecar.GitStatus
		snap.Worktrees = append([]api.GitWorktreeEntry(nil), st.Sidecar.Worktrees...)
		snap.FileTree = st.Sidecar.FileTree
		snap.Bots = append([]api.BotSummary(nil), st.Bots...)
		snap.SidecarOpen = st.Sidecar.Open
		snap.SidecarTab = st.Sidecar.Tab
		snap.SidebarCollapsed = st.Sidebar.Collapsed

		// Sibling sessions in the same project/workspace (excluding archived & ephemeral subagents).
		if snap.HasSession {
			for _, s := range st.Sessions {
				if state.IsHiddenRailSession(s) {
					continue
				}
				sameProj := (snap.Session.ProjectID != "" && s.ProjectID == snap.Session.ProjectID) ||
					(snap.Session.Workspace != "" && sameWorkspace(s.Workspace, snap.Session.Workspace)) ||
					(snap.Session.ProjectID == "" && snap.Session.Workspace == "" && s.AgentID == snap.Session.AgentID)
				if sameProj {
					snap.Siblings = append(snap.Siblings, s)
				}
			}
			sort.Slice(snap.Siblings, func(i, j int) bool {
				if snap.Siblings[i].UpdatedAt != snap.Siblings[j].UpdatedAt {
					return snap.Siblings[i].UpdatedAt > snap.Siblings[j].UpdatedAt
				}
				return snap.Siblings[i].ID < snap.Siblings[j].ID
			})
			snap.SiblingCount = len(snap.Siblings)
		}

		draftScope, draftLabel, _ := state.ResolveProjectDraftShelf(snap.Session, snap.Project, snap.Agent)
		snap.DraftScope = draftScope
		snap.DraftLabel = draftLabel
		if st.Drafts != nil {
			snap.Drafts = st.Drafts.List(draftScope)
			snap.DraftOpen = st.Drafts.IsPopoverOpen()
		}
		if st.Picker != nil {
			snap.PickerOpen = st.Picker.Open
			snap.PickerMode = st.Picker.Mode
			snap.PickerSelected = st.Picker.SelectedIndex
			if len(st.Picker.Items) > 0 {
				snap.PickerItems = append([]state.PickerItem(nil), st.Picker.Items...)
			}
		}
		if mainToasts := state.FilterToastsForWindow(st.Toasts, state.ToastWindowMain); len(mainToasts) > 0 {
			snap.Toasts = mainToasts
		}
	})
	v.cachedSnap = snap
	v.snapCacheVer = storeVer
	v.snapCacheFailedVer = failedVer
	v.snapCacheValid = true
	return &v.cachedSnap
}

// Render builds the main chat column: 60px top header, smooth message stream,
// and centered 1280px Braun ET66 composer. Call RenderOverlays(c) afterwards
// (or at root overlay pass) to render popovers, picker, and floating toasts.
func (v *View) Render(c *ui.Context) {
	v.setServices(c.Services())
	v.installPlatformPasteHook()

	snap := v.snapshotPtr()
	p := theme.For(snap.Dark)

	// Reconcile session change.
	if snap.SessionKey != v.lastSessionKey {
		if v.lastSessionKey != "" {
			v.changesPanelOpen = false
		}
		v.lastSessionKey = snap.SessionKey
		v.listUIKey = "chat-stream-list-" + snap.SessionKey
		v.streamPaginationCheckedKey = ""
		v.metaMu.Lock()
		v.loadingOlder = false
		v.loadingOlderCursor = ""
		v.metaMu.Unlock()
		v.renamingSessionKey = ""
		v.schedFormOpen = false
		v.schedEditingID = ""
		v.schedConfirmDeleteID = ""
		v.expandedLongMsgs = make(map[string]bool)
		v.listState = ui.ListState{}
		v.listScrollState = ui.ScrollState{}
		v.listScrollLaidOutKey = ""
		v.listScrollLastY = 0
		v.listScrollLastRowCnt = 0
		v.listScrollActiveAt = time.Time{}
		v.listScrollToEndPend = false
		v.minimapNodesVer = 0
		v.minimapNodesSess = ""
		v.minimapNodes = nil
		v.minimapVisFirst = 0
		v.minimapVisLast = -1
		v.minimapLayoutFirst = 0
		v.minimapLayoutLast = -1
		v.minimapActiveID = ""
		v.minimapPinnedID = ""
		v.minimapPinnedAt = time.Time{}
		v.minimapPinnedScrollY = 0
		v.minimapHighlightID = ""
		v.minimapHighlightUntil = time.Time{}
		v.minimapHoveredID = ""
		clear(v.parsedRowCache)
		clear(v.timelineCache)
		v.qcMemoValid = false
		v.qcMemoKW = nil
	}
	// Trigger secondary metadata & changes fetches ONLY after transcript messages are loaded
	// (or immediately for active running/approval sessions) so dormant sessions never contend
	// on backend nativeAttachLocks while Priority-0 ListMessages is executing!
	if snap.HasSession && (snap.MessagesLoaded || snap.Session.Status == "running" || snap.Session.Status == "waiting_approval") {
		v.ensureSessionMetadata(snap)
		v.ensureChangesPanelData(*snap)
	}
	v.ensureMarkdownOptions(c, p, snap)

	// Build/reuse cached stream rows and detect active user scroll motion via TrackScroll
	// (zero ListState.Visible()/AtEnd() s.read double-rebuilds).
	rows := v.buildStreamRows(snap)
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	rowCount := len(rows)
	if rowCount == 0 {
		v.listScrollLaidOutKey = ""
		v.listScrollLastRowCnt = 0
		v.listScrollActiveAt = time.Time{}
		v.listScrollToEndPend = false
	} else if v.listScrollLaidOutKey == snap.SessionKey {
		curY := v.listScrollState.Y
		dy := curY - v.listScrollLastY
		if dy < 0 {
			dy = -dy
		}
		if dy > 0.5 && rowCount == v.listScrollLastRowCnt {
			v.listScrollActiveAt = now
			if curY < v.listScrollLastY-0.5 {
				v.listScrollToEndPend = false
			}
		}
		if v.listScrollToEndPend && (v.listScrollState.MaxY <= 1 || curY >= v.listScrollState.MaxY-2) {
			v.listScrollToEndPend = false
		}
		v.listScrollLastY = curY
		v.listScrollLastRowCnt = rowCount
	} else if v.streamPaginationCheckedKey == snap.SessionKey {
		// First frame after ui.List laid out for this session: ignore the initial FollowEnd
		// bottom snap, but detect if the user already scrolled away from the bottom.
		curY := v.listScrollState.Y
		v.listScrollLaidOutKey = snap.SessionKey
		if v.listScrollState.MaxY > 1 && curY < v.listScrollState.MaxY-2 {
			v.listScrollActiveAt = now
		}
		v.listScrollLastY = curY
		v.listScrollLastRowCnt = rowCount
	} else {
		v.listScrollLastY = v.listScrollState.Y
		v.listScrollLastRowCnt = rowCount
	}
	isScrolling := !v.listScrollActiveAt.IsZero() && now.Sub(v.listScrollActiveAt) < chatScrollCompanionPauseWindow
	// Sync GitLab CI composer status (lock-free fast path during scroll; defers active polling while scrolling).
	if snap.HasSession && snap.GitLabEnabled && snap.GitLabScopeKey != "" &&
		(snap.MessagesLoaded || snap.Session.Status == "running" || snap.Session.Status == "waiting_approval") {
		if wake := v.syncComposerGitLabStatus(snap, now, isScrolling); wake > 0 && !isScrolling {
			c.After(wake)
		}
	} else {
		v.gitlabUIEntry = nil
		v.gitlabUIScope = ""
	}

	// Compute available width & height plus full-window optical centering offsets.
	winW, winH := c.Size()
	var hostX float32
	availW := winW
	availH := winH
	rootBounds := v.rootHandle.Bounds(c)
	if rootBounds.W > 0 {
		hostX = rootBounds.X
		availW = rootBounds.W
		if rootBounds.H > 0 {
			availH = rootBounds.H
		}
	}
	if (winW > 0 && rootBounds.W == 0) ||
		v.lastLayoutWinW != winW ||
		v.lastLayoutRootX != hostX ||
		v.lastLayoutRootW != availW ||
		v.lastLayoutSidebarCollapsed != snap.SidebarCollapsed ||
		v.lastLayoutSidecarOpen != snap.SidecarOpen {
		v.lastLayoutWinW = winW
		v.lastLayoutRootX = hostX
		v.lastLayoutRootW = availW
		v.lastLayoutSidebarCollapsed = snap.SidebarCollapsed
		v.lastLayoutSidecarOpen = snap.SidecarOpen
		c.After(time.Millisecond)
	}
	optPadLeft, optPadRight := computeChatOpticalPadding(winW, hostX, availW, chatOpticalCenterMinWidth, snap.SidecarOpen)
	gutter := theme.AdaptiveReadingGutter(availW - optPadLeft - optPadRight)
	readingW := theme.AdaptiveReadingWidth(availW - optPadLeft - optPadRight)

	root := ui.Column(c).
		Bind(&v.rootHandle).
		Fill().
		Background(p.CanvasBg).
		MinWidth(0)

	// Workspace-wide native drag-and-drop highlight & file intake (composer card takes precedence when hovering composer).
	workspaceDragOver := v.handleElementFileDrop(c, root)

	// Window-level keyboard shortcuts when focus isn't swallowed by text input.
	if c.Shortcut(0, ui.KeyEscape) {
		v.HandleKey(c, 0, ui.KeyEscape)
	}

	root.Children(func() {
		if !snap.ChatHomeActive {
			hdrHost := ui.Box(c.Key("chat-header-cache")).
				WidthPercent(100).
				Background(p.CanvasBg).
				Shrink(0)
			if snap.Session.Status != "running" {
				hdrHost.Cache()
			}
			hdrHost.Children(func() {
				v.renderHeader(c, p, *snap, availW)
			})
		}
		showCompanion := snap.HasSession && snap.CollabStageEnabled && !snap.ChatHomeActive && !snap.SidecarOpen && !v.changesPanelOpen && v.companionStage != nil
		streamPadRight := optPadRight
		if showCompanion && !snap.CollabStageCollapsed && availW >= live2d.MinStageWidth {
			actualRightMargin := (availW-optPadLeft-optPadRight-readingW)/2 + optPadRight
			if actualRightMargin < 156 {
				streamPadRight = optPadRight + (156 - actualRightMargin)
			}
		}
		streamReadingW := theme.AdaptiveReadingWidth(availW - optPadLeft - streamPadRight)
		streamGutter := theme.AdaptiveReadingGutter(availW - optPadLeft - streamPadRight)
		ui.Column(c.Key("chat-stream-lane")).
			Grow(1).
			MinHeight(0).
			WidthPercent(100).
			Children(func() {
				v.renderStream(c, p, snap, rows, availW, streamReadingW, streamGutter/2+optPadLeft, streamGutter/2+streamPadRight)
			})
		v.renderComposer(c, p, snap, readingW, gutter/2+optPadLeft, gutter/2+optPadRight)
		if v.changesPanelOpen && !snap.ChatHomeActive {
			v.renderChangesPanel(c, p, *snap, availW, availH)
		}
		if showCompanion {
			if isScrolling && !snap.CollabStageCollapsed && !snap.Live2DPaused {
				if rem := chatScrollCompanionPauseWindow - now.Sub(v.listScrollActiveAt); rem > 0 {
					c.After(rem)
				}
			}
			v.renderCompanionStage(c, p, snap, availW, availH, readingW, isScrolling)
		}
		if workspaceDragOver {
			v.renderWorkspaceDropOverlay(c, p)
		}
	})
}

// chatOpticalCenterMinWidth preserves a full desktop reading/composer column (>720px
// compact threshold) before gracefully yielding optical right-side padding on narrow windows.
// With NavRail(56)+Sidebar(272)=328px, this achieves exact winW/2 horizontal centering across
// 1600px, 1920px, and 2560px+ desktop windows while never clipping on narrow or Sidecar-open panes.
const chatOpticalCenterMinWidth float32 = 860

// computeChatOpticalPadding computes extra (padLeft, padRight) added on top of symmetric
// ReadingGutter/2 margins inside chat.View ([hostX, hostX+availW] within a winW window)
// so that centered chat content and the composer align with winW/2 when space permits.
func computeChatOpticalPadding(winW, hostX, availW, minColW float32, sidecarOpen bool) (padLeft, padRight float32) {
	if sidecarOpen || winW <= 0 || availW <= 0 || availW >= winW-0.5 {
		return 0, 0
	}
	leftChrome := hostX
	if leftChrome < 0 {
		leftChrome = 0
	}
	rightChrome := winW - (hostX + availW)
	if rightChrome < 0 {
		rightChrome = 0
	}
	asymmetry := leftChrome - rightChrome
	if asymmetry > -0.5 && asymmetry < 0.5 {
		return 0, 0
	}
	maxSlack := availW - (minColW + theme.ReadingGutter)
	if maxSlack <= 0 {
		return 0, 0
	}
	if asymmetry > 0 {
		padRight = asymmetry
		if padRight > maxSlack {
			padRight = maxSlack
		}
		return 0, padRight
	}
	padLeft = -asymmetry
	if padLeft > maxSlack {
		padLeft = maxSlack
	}
	return padLeft, 0
}

// SetSuppressMainToasts disables chat.View's local top-right floating toast stack when
// hosted inside Workbench (where main-window notifications pop out of the top-center
// Dynamic Island instead), while keeping standalone chat.View unit tests unaffected.
func (v *View) SetSuppressMainToasts(suppress bool) {
	v.suppressMainToasts = suppress
}

// ComposerBounds returns the committed window-space bounds of the composer card.
func (v *View) ComposerBounds(c *ui.Context) ui.Rect {
	if v == nil || c == nil {
		return ui.Rect{}
	}
	return v.composerHandle.Bounds(c)
}

// ReadingColumnBounds returns the committed window-space bounds of the centered reading column
// (active message row, empty/welcome state, or loading skeleton).
func (v *View) ReadingColumnBounds(c *ui.Context) ui.Rect {
	if v == nil || c == nil {
		return ui.Rect{}
	}
	return v.readingColHandle.Bounds(c)
}

func (v *View) cachedCompanionSwarm(sessionKey string) (*api.SessionSwarm, uint64) {
	v.changesMu.RLock()
	detail, hasSwarm := v.swarmBySession[sessionKey]
	v.changesMu.RUnlock()

	active := hasSwarm && (detail.Active || len(detail.Members) > 0)
	if !active {
		if v.companionSwarmSessKey == sessionKey && !v.companionSwarmActive && v.companionSwarmPtr == nil {
			return nil, v.companionSwarmVer
		}
		v.companionSwarmSessKey = sessionKey
		v.companionSwarmActive = false
		v.companionSwarmTitle = ""
		v.companionSwarmGoal = ""
		v.companionSwarmTotal = 0
		v.companionSwarmWorking = 0
		v.companionSwarmWaiting = 0
		v.companionSwarmMembers = nil
		v.companionSwarmPtr = nil
		v.companionSwarmVer++
		return nil, v.companionSwarmVer
	}

	same := v.companionSwarmSessKey == sessionKey &&
		v.companionSwarmActive == detail.Active &&
		v.companionSwarmTitle == detail.Title &&
		v.companionSwarmGoal == detail.Goal &&
		v.companionSwarmTotal == detail.Summary.Total &&
		v.companionSwarmWorking == detail.Summary.Working &&
		v.companionSwarmWaiting == detail.Summary.Waiting &&
		v.companionSwarmPtr != nil &&
		len(v.companionSwarmMembers) == len(detail.Members)
	if same {
		for i := range detail.Members {
			a, b := v.companionSwarmMembers[i], detail.Members[i]
			if a.Name != b.Name || a.Role != b.Role || a.State != b.State || a.Model != b.Model || a.IsCoordinator != b.IsCoordinator {
				same = false
				break
			}
		}
	}
	if same {
		return v.companionSwarmPtr, v.companionSwarmVer
	}

	sw := api.SessionSwarm{
		Active: detail.Active,
		Title:  detail.Title,
		Goal:   detail.Goal,
	}
	sw.Summary.Total = detail.Summary.Total
	sw.Summary.Working = detail.Summary.Working
	sw.Summary.Waiting = detail.Summary.Waiting
	if len(detail.Members) > 0 {
		sw.Members = make([]struct {
			Name  string `json:"name"`
			Role  string `json:"role,omitempty"`
			State string `json:"state"`
			Model string `json:"model,omitempty"`
		}, 0, len(detail.Members))
		for _, m := range detail.Members {
			if m.IsCoordinator || strings.EqualFold(strings.TrimSpace(m.Name), "coordinator") {
				continue
			}
			sw.Members = append(sw.Members, struct {
				Name  string `json:"name"`
				Role  string `json:"role,omitempty"`
				State string `json:"state"`
				Model string `json:"model,omitempty"`
			}{
				Name:  m.Name,
				Role:  m.Role,
				State: m.State,
				Model: m.Model,
			})
		}
	}
	v.companionSwarmSessKey = sessionKey
	v.companionSwarmActive = detail.Active
	v.companionSwarmTitle = detail.Title
	v.companionSwarmGoal = detail.Goal
	v.companionSwarmTotal = detail.Summary.Total
	v.companionSwarmWorking = detail.Summary.Working
	v.companionSwarmWaiting = detail.Summary.Waiting
	v.companionSwarmMembers = append(v.companionSwarmMembers[:0], detail.Members...)
	v.companionSwarmPtr = &sw
	v.companionSwarmVer++
	return v.companionSwarmPtr, v.companionSwarmVer
}

func (v *View) renderCompanionStage(c *ui.Context, p theme.Palette, snap *viewSnapshot, availW, availH, readingW float32, scrolling bool) {
	swarmPtr, swarmVer := v.cachedCompanionSwarm(snap.SessionKey)
	sessionKey := snap.SessionKey

	v.companionStage.Render(c, p, live2d.CompanionProps{
		Session:      snap.Session,
		Agent:        snap.Agent,
		Agents:       snap.Agents,
		Tasks:        snap.Tasks,
		Swarm:        swarmPtr,
		AllSessions:  snap.AllSessions,
		DataVersion:  snap.Version,
		SwarmVersion: swarmVer,
		Scrolling:    scrolling,
		AvailW:       availW,
		AvailH:       availH,
		ReadingW:     readingW,
		Collapsed:    snap.CollabStageCollapsed,
		Paused:       snap.Live2DPaused,
		Skins:        snap.Live2DSkins,
		OnToggleCollapsed: func(next bool) {
			v.store.SetCollabStageCollapsed(next)
			v.invalidate()
		},
		OnTogglePaused: func(next bool) {
			v.store.SetLive2DPaused(next)
			v.invalidate()
		},
		OnPickSkin: func(actorKey, charID string) {
			v.store.SetLive2DSkin(actorKey, charID)
			v.invalidate()
		},
		OnOpenStudio: func() {
			if v.cb.OnOpenStudio != nil {
				v.cb.OnOpenStudio()
				return
			}
			v.store.Navigate(state.RouteCollab, state.CollabTabStage)
		},
		OnOpenSession: func(agentID, sessionID string) {
			v.selectSession(agentID, sessionID)
		},
		OnOpenSwarmPanel: func() {
			v.changesPanelOpen = true
			v.changesTab = "swarm"
			v.changesTabPickedFor = sessionKey
			v.refreshChangesPanelData(v.snapshot(), true)
			v.invalidate()
		},
	})
}

// RenderOverlays renders all chat floating popovers (Slash/Mention/Skill picker,
// Draft Shelf, Grouped Model selector, Dedicated Effort slider, Worktree,
// Sibling Sessions, Approval Mode) and zero-shift Floating Toasts on ui.Overlay.
func (v *View) RenderOverlays(c *ui.Context) {
	v.setServices(c.Services())
	snap := v.snapshot()
	p := theme.For(snap.Dark)
	v.renderAllOverlays(c, p, snap)
}

// HandleKey processes chat-level keyboard interactions: picker navigation
// (Up/Down/Enter/Tab/Esc), Escape popover dismissal, and Cmd/Ctrl+V media paste.
func (v *View) HandleKey(c *ui.Context, mods ui.Modifiers, key ui.Key) bool {
	if key == ui.KeyEscape && v.dismissActiveSQLModal() {
		return true
	}
	snap := v.snapshot()

	// 1. Picker keyboard navigation takes priority when picker is open.
	if snap.PickerOpen {
		var keyName string
		switch key {
		case ui.KeyUp:
			keyName = "up"
		case ui.KeyDown:
			keyName = "down"
		case ui.KeyEnter:
			keyName = "enter"
		case ui.KeyTab:
			keyName = "tab"
		case ui.KeyEscape:
			keyName = "esc"
		}
		if keyName != "" {
			var nextInput string
			var handled bool
			v.store.Update(func(st *state.State) {
				nextInput, handled, _ = st.Picker.HandleKey(keyName, st.Composer.Input)
				if handled && nextInput != st.Composer.Input {
					st.Composer.Input = nextInput
				}
			})
			if handled {
				v.inputBuf = nextInput
				v.lastSyncedStoreInput = nextInput
				v.invalidate()
				return true
			}
		}
	}

	// 2. Escape dismisses open popovers, floating changes panel, or inline rename.
	if key == ui.KeyEscape && mods == 0 {
		if v.renamingSessionKey != "" {
			v.renamingSessionKey = ""
			v.invalidate()
			return true
		}
		if v.schedFormOpen {
			v.schedFormOpen = false
			v.schedEditingID = ""
			v.invalidate()
			return true
		}
		if v.changesPanelOpen {
			v.changesPanelOpen = false
			v.schedConfirmDeleteID = ""
			v.invalidate()
			return true
		}
		if snap.DraftOpen || snap.Composer.ActivePopover != "" {
			v.closeAllPopovers()
			return true
		}
	}

	// 3. Cmd/Ctrl+V clipboard image/file paste.
	if key == ui.KeyV && (mods == ui.Cmd || mods == ui.Ctrl) {
		if v.tryPasteMediaFromClipboard() {
			if c != nil {
				v.composerInputHandle.Focus(c)
			}
			return true
		}
	}

	return false
}

// AttachFiles stages local files (from dialog, drag-and-drop, or WASM /mygo-drop/)
// into the composer attachment strip and uploads them to the backend if connected.
func (v *View) AttachFiles(paths []string) {
	if len(paths) == 0 {
		return
	}
	added := 0
	for _, rawPath := range paths {
		clean := strings.TrimSpace(rawPath)
		if clean == "" {
			continue
		}
		data, err := os.ReadFile(clean)
		if err != nil {
			v.store.PushToast("无法读取附件："+filepath.Base(clean), state.ToastError, 3*time.Second)
			continue
		}
		name := filepath.Base(clean)
		mediaType := detectMediaType(name, data)
		v.stageAttachmentBytes(name, mediaType, clean, data)
		added++
	}
	if added > 0 {
		v.invalidate()
	}
}

func (v *View) stageAttachmentBytes(name, mediaType, sourcePath string, data []byte) {
	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("clipboard-%d.png", time.Now().Unix())
	}
	if strings.TrimSpace(mediaType) == "" {
		mediaType = detectMediaType(name, data)
	}
	key := fmt.Sprintf("att-%d-%d", time.Now().UnixNano(), v.attachSeq.Add(1))
	cpData := append([]byte(nil), data...)
	ca := state.ComposerAttachment{
		Key: key,
		Attachment: api.Attachment{
			Name:       name,
			MediaType:  mediaType,
			Size:       int64(len(cpData)),
			SourcePath: sourcePath,
		},
		RawBytes: cpData,
	}

	// Pre-decode thumbnail for image attachments immediately so preview renders crisply.
	if ca.Attachment.IsImage() && len(cpData) > 0 {
		if bmp, err := decodeChatThumbnail(cpData); err == nil && bmp != nil {
			v.imgMu.Lock()
			v.putImageCacheLocked(key, bmp, cpData)
			v.imgMu.Unlock()
		}
	}

	originSessionKey := v.snapshot().SessionKey
	v.store.Update(func(st *state.State) {
		st.Composer.Attachments = append(st.Composer.Attachments, ca)
	})

	// Async session-safe upload to backend so Attachment.ID & URL are populated for sending.
	if v.client != nil {
		pending := &pendingAttachmentUpload{
			done:       make(chan struct{}),
			sessionKey: originSessionKey,
		}
		v.attUploadMu.Lock()
		if v.attUploads == nil {
			v.attUploads = make(map[string]*pendingAttachmentUpload)
		}
		v.attUploads[key] = pending
		v.attUploadMu.Unlock()

		go func(attKey, sessKey, fileName, mType string, payload []byte, pnd *pendingAttachmentUpload) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			uploaded, err := v.client.UploadAttachment(ctx, fileName, mType, payload)
			v.attUploadMu.Lock()
			pnd.uploaded = uploaded
			pnd.err = err
			close(pnd.done)
			v.attUploadMu.Unlock()
			if err != nil {
				// Keep staged local bytes; surface a non-shifting toast only if backend rejected.
				v.store.PushToast("附件上传失败："+err.Error(), state.ToastWarning, 3*time.Second)
				v.invalidate()
				return
			}
			v.store.UpdateComposerAttachment(sessKey, attKey, uploaded)
			v.invalidate()
		}(key, originSessionKey, name, mediaType, cpData, pending)
	}
}

func (v *View) openSidecar(tab state.SidecarTab) {
	if v.cb.OnOpenSidecar != nil {
		v.cb.OnOpenSidecar(tab)
		return
	}
	v.store.OpenSidecar(tab)
}

func (v *View) selectSession(agentID, sessionID string) {
	if v.cb.OnSelectSession != nil {
		v.cb.OnSelectSession(agentID, sessionID)
		return
	}
	v.store.SetActiveSession(agentID, sessionID)
}

func (v *View) openLightbox(imgs []state.LightboxImage, idx int) {
	if len(imgs) == 0 {
		return
	}
	if v.cb.OnOpenLightbox != nil {
		v.cb.OnOpenLightbox(imgs, idx)
		return
	}
	v.store.OpenLightbox(imgs, idx)
}

func (v *View) closeAllPopovers() {
	v.store.Update(func(st *state.State) {
		st.Composer.ActivePopover = ""
		if st.Drafts != nil {
			st.Drafts.ClosePopover()
		}
		if st.Picker != nil {
			st.Picker.Close()
		}
	})
	v.invalidate()
}

func (v *View) togglePopover(name string) {
	v.store.Update(func(st *state.State) {
		if st.Composer.ActivePopover == name {
			st.Composer.ActivePopover = ""
			if name == "draft" && st.Drafts != nil {
				st.Drafts.ClosePopover()
			}
			return
		}
		st.Composer.ActivePopover = name
		if st.Drafts != nil {
			if name == "draft" {
				st.Drafts.OpenPopover()
			} else {
				st.Drafts.ClosePopover()
			}
		}
		if st.Picker != nil && name != "" {
			st.Picker.Close()
		}
	})
	v.invalidate()
}

func (v *View) setServices(s ui.Services) {
	v.servicesMu.Lock()
	v.services = s
	v.hasServices = true
	v.servicesMu.Unlock()
}

func (v *View) invalidate() {
	v.servicesMu.RLock()
	ok := v.hasServices
	s := v.services
	v.servicesMu.RUnlock()
	if ok {
		s.Invalidate()
	}
}

func (v *View) ensureMarkdownOptions(c *ui.Context, p theme.Palette, snap *viewSnapshot) {
	if v.mdInitialized && v.mdDark == p.Dark {
		return
	}
	v.mdInitialized = true
	v.mdDark = p.Dark

	mt := theme.MarkdownTheme(p)
	mt.CodeBlockBackground = p.CodeBg
	mt.CodeBlockBorder = p.CodeBorder
	mt.CodeBlockRadius = 10
	mt.CodeBlockPadding = 0.85
	mt.QuoteBar = p.QuoteBar
	mt.QuoteBarWidth = 3
	mt.QuoteText = p.Muted
	if p.Dark {
		mt.Alerts = [5]markdown.Color{
			ui.Hex("#79B8FF"), // Note
			ui.Hex("#78D3B2"), // Tip
			ui.Hex("#C9A6FF"), // Important
			ui.Hex("#F6C46A"), // Warning
			ui.Hex("#FF94A8"), // Caution
		}
	} else {
		mt.Alerts = [5]markdown.Color{
			ui.Hex("#2271D1"), // Note
			ui.Hex("#128061"), // Tip
			ui.Hex("#7540BD"), // Important
			ui.Hex("#B36B00"), // Warning
			ui.Hex("#C92A47"), // Caution
		}
	}
	mt.TableBorder = p.Border
	mt.TableHeader = p.CardHover
	mt.TableStripe = p.CardActive
	mt.Rule = p.Border
	mt.Checkbox = p.Orange

	v.mdOpts.Theme = mt
	v.mdOpts.Extensions = parser.Default
	v.mdOpts.ShareSelection = true
	v.mdOpts.Reveal = &markdown.Reveal{Unit: markdown.ByWord}
	v.mdOpts.CodeLink = func(code string) (string, bool) {
		trimmed := strings.TrimSpace(code)
		if looksLikeFileRef(trimmed) {
			return "file:" + trimmed, true
		}
		return "", false
	}
	v.mdOpts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		d := strings.TrimSpace(dest)
		if d == "" || strings.HasPrefix(d, "#") || !isSafeMarkdownLinkURL(d) {
			return markdown.InlineObject{}, false
		}
		lower := strings.ToLower(d)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			return markdown.InlineObject{}, false
		}
		localPath := parseLocalFileHref(d)
		if localPath == "" {
			return markdown.InlineObject{}, false
		}
		meta := classifyFileChip(baseNameOfPath(localPath), "")
		svg := theme.Icon(meta.SVGIcon)
		if svg == nil {
			svg = theme.Icon("file")
		}
		if svg == nil {
			return markdown.InlineObject{}, false
		}
		curPal := theme.For(v.mdDark)
		icCol := accentColorForFileChip(curPal, meta.AccentKind)
		iconSize := size * 0.84
		if iconSize < 12 {
			iconSize = 12
		}
		return markdown.InlineObject{
			Width:  iconSize + 3.5,
			Height: iconSize * 0.86,
			Depth:  iconSize * 0.14,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				painter.Icon(svg, ui.Rect{
					X: r.X,
					Y: r.Y + (r.H-iconSize)/2 - 0.5,
					W: iconSize,
					H: iconSize,
				}, icCol)
			},
		}, true
	}
	v.mdOpts.LinkMenu = func(m *ui.Menu, dest string) {
		if !isSafeMarkdownLinkURL(dest) {
			m.EditItems()
			return
		}
		lower := strings.ToLower(strings.TrimSpace(dest))
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			if m.Item("在浏览器中打开").Chosen() {
				go func(u string) { _ = mygo.Shell.OpenExternal(u) }(dest)
			}
			if m.Item("复制链接").Chosen() {
				mygo.Clipboard.WriteText(dest)
				v.store.PushToast("已复制链接", state.ToastSuccess, 2*time.Second)
			}
		} else {
			pathPart := parseLocalFileHref(dest)
			if pathPart != "" {
				if m.Item("在右侧工作台打开").Chosen() {
					v.openSidecarForPath(pathPart)
				}
				if m.Item("复制文件路径").Chosen() {
					mygo.Clipboard.WriteText(pathPart)
					v.store.PushToast("已复制路径", state.ToastSuccess, 2*time.Second)
				}
			}
		}
		m.EditItems()
	}
	v.mdOpts.OnLink = func(dest string) {
		if !isSafeMarkdownLinkURL(dest) {
			return
		}
		lower := strings.ToLower(strings.TrimSpace(dest))
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "mailto:") {
			go func(u string) {
				_ = mygo.Shell.OpenExternal(u)
			}(dest)
			return
		}
		pathPart := parseLocalFileHref(dest)
		if pathPart == "" {
			v.openSidecar(state.SidecarFiles)
			return
		}
		curSnap := v.snapshot()
		if isInlineImagePath(pathPart) {
			fullPath := resolveInlinePathWithWorkspace(pathPart, curSnap.Session.Workspace)
			cacheKey := "file:" + normalizeComparableImageKey(fullPath)
			rawURL := buildFilesRawAPIURL(fullPath, curSnap.Session.ID, curSnap.Session.ConnectionID)
			if v.client != nil {
				rawURL = v.client.ResolveURL(rawURL)
			}
			raw := v.cachedBytesFor(cacheKey, rawURL)
			if len(raw) == 0 && v.client == nil && filepath.IsAbs(fullPath) {
				raw, _ = os.ReadFile(fullPath)
			}
			if v.cb.OnOpenLightbox != nil || v.store != nil {
				v.openLightbox([]state.LightboxImage{{
					URL:     rawURL,
					Name:    filepath.Base(strings.ReplaceAll(fullPath, `\`, "/")),
					Caption: fullPath,
					Bytes:   raw,
				}}, 0)
				return
			}
			v.openSidecarFile(fullPath)
			return
		}
		v.openSidecarForPath(pathPart)
	}
	v.mdOpts.LoadImage = func(url string) (ui.ImageSource, error) {
		// Inline local/file images are rendered cleanly in the async preview card gallery
		// below the message to guarantee zero UI-thread network blocking and zero duplicates.
		if isInlineImagePath(parseLocalFileHref(url)) || isAPIImageURL(url) {
			return nil, os.ErrNotExist
		}
		return v.loadMarkdownImage(url)
	}
	v.mdOpts.Math = func(mc *ui.Context, tex string) {
		mp := theme.For(v.mdDark)
		ui.Box(mc).
			AlignSelf(ui.Stretch).
			Padding(10, 14).
			Radius(8).
			Background(mp.CodeBg).
			Border(1, mp.CodeBorder).
			Children(func() {
				ui.Text(mc, strings.TrimSpace(tex)).
					Font("monospace").
					FontSize(13.5).
					TextColor(mp.Ink).
					Wrap()
			})
	}
	v.configureMarkdownLinkages()
}

func (v *View) loadMarkdownImage(rawURL string) (ui.ImageSource, error) {
	if rawURL == "" {
		return nil, os.ErrNotExist
	}
	v.imgMu.RLock()
	if bmp, ok := v.imgCache[rawURL]; ok && bmp != nil {
		v.imgMu.RUnlock()
		return bmp, nil
	}
	v.imgMu.RUnlock()

	var data []byte
	var err error
	if v.client != nil && (strings.HasPrefix(rawURL, "/") || strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://")) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		data, err = v.client.FetchBytes(ctx, rawURL)
	} else {
		data, err = os.ReadFile(strings.TrimPrefix(rawURL, "file:"))
	}
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(rawURL), ".svg") {
		return ui.ParseSVG(data)
	}
	bmp, err := decodeChatThumbnail(data)
	if err != nil {
		return nil, err
	}
	v.imgMu.Lock()
	v.putImageCacheLocked(rawURL, bmp, data)
	v.imgMu.Unlock()
	return bmp, nil
}

// getOrFetchBitmap returns a cached thumbnail bitmap or triggers a background fetch.
func (v *View) getOrFetchBitmap(key, url string, rawBytes []byte) *ui.Bitmap {
	lookup := key
	if lookup == "" {
		lookup = url
	}
	if lookup == "" {
		return nil
	}
	v.imgMu.RLock()
	if bmp, ok := v.imgCache[lookup]; ok {
		v.imgMu.RUnlock()
		return bmp
	}
	fetching := v.imgFetching[lookup]
	v.imgMu.RUnlock()

	if len(rawBytes) > 0 {
		if bmp, err := decodeChatThumbnail(rawBytes); err == nil && bmp != nil {
			v.imgMu.Lock()
			v.putImageCacheLocked(lookup, bmp, rawBytes)
			v.imgMu.Unlock()
			return bmp
		}
		return nil
	}
	// Support inline safe raster data:image/(png|jpeg|gif|webp);base64,... URLs directly (Transcript.images.test.tsx 1:1).
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(url)), "data:image/") && safeDataImageRe.MatchString(strings.TrimSpace(url)) {
		if comma := strings.Index(url, ","); comma > 0 {
			if decodedBytes, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(url[comma+1:])); decErr == nil && len(decodedBytes) > 0 {
				if bmp, err := decodeChatThumbnail(decodedBytes); err == nil && bmp != nil {
					v.imgMu.Lock()
					v.putImageCacheLocked(lookup, bmp, decodedBytes)
					v.imgMu.Unlock()
					return bmp
				}
			}
		}
		return nil
	}
	if url == "" || v.client == nil || fetching || !isSafeAttachmentURL(url, "") {
		return nil
	}
	v.imgMu.Lock()
	v.imgFetching[lookup] = true
	v.imgMu.Unlock()
	go func(k, u string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		raw, err := v.client.FetchBytes(ctx, u)
		var bmp *ui.Bitmap
		if err == nil && len(raw) > 0 {
			bmp, _ = decodeChatThumbnail(raw)
		}
		v.imgMu.Lock()
		if bmp != nil {
			v.putImageCacheLocked(k, bmp, raw)
		} else {
			v.imgCache[k] = nil
		}
		delete(v.imgFetching, k)
		v.imgMu.Unlock()
		v.invalidate()
	}(lookup, url)
	return nil
}

func (v *View) cachedBytesFor(key, url string) []byte {
	v.imgMu.RLock()
	defer v.imgMu.RUnlock()
	if b := v.imgBytes[key]; len(b) > 0 {
		return b
	}
	if b := v.imgBytes[url]; len(b) > 0 {
		return b
	}
	return nil
}

func (v *View) pickerSources() state.PickerSources {
	snap := v.snapshot()
	return v.pickerSourcesFor(snap.SessionKey, snap.FileTree.Items, snap.Bots)
}

func (v *View) pickerSourcesFromState(st *state.State) state.PickerSources {
	return v.pickerSourcesFor(st.ActiveSessionKey, st.Sidecar.FileTree.Items, st.Bots)
}

func (v *View) pickerSourcesFor(sessionKey string, files []api.FileTreeEntry, bots []api.BotSummary) state.PickerSources {
	v.metaMu.RLock()
	cmds := append([]api.AgentCommand(nil), v.agentCommands[sessionKey]...)
	mentions := append([]api.AgentMention(nil), v.agentMentions[sessionKey]...)
	skills := append([]api.SessionSkill(nil), v.sessionSkills[sessionKey]...)
	searchedFiles := append([]api.FileTreeEntry(nil), v.fileMentions[sessionKey]...)
	v.metaMu.RUnlock()
	mergedFiles := files
	if len(searchedFiles) > 0 {
		mergedFiles = make([]api.FileTreeEntry, 0, len(searchedFiles)+len(files))
		mergedFiles = append(mergedFiles, searchedFiles...)
		mergedFiles = append(mergedFiles, files...)
	}
	return state.PickerSources{
		Commands: cmds,
		Mentions: mentions,
		Skills:   skills,
		Bots:     append([]api.BotSummary(nil), bots...),
		Files:    mergedFiles,
	}
}

// ensureMentionSourcesAsync lazily refreshes Specialist Bots and workspace file search results
// when the user opens or types inside the `@` mention picker (1:1 ChatComposer.tsx useBots/useFileMentions).
func (v *View) ensureMentionSourcesAsync(snap *viewSnapshot, query string) {
	if v == nil || v.client == nil {
		return
	}
	now := time.Now()
	needBots := false
	v.metaMu.Lock()
	if !v.botsFetching && (len(snap.Bots) == 0 || now.Sub(v.botsFetchedAt) > 30*time.Second) {
		v.botsFetching = true
		needBots = true
	}
	needFiles := false
	sess := snap.Session
	sessKey := snap.SessionKey
	cleanQ := strings.TrimSpace(query)
	if snap.HasSession && sess.ID != "" && !v.fileMentionFetching[sessKey] {
		if prevQ, ok := v.fileMentionQuery[sessKey]; !ok || prevQ != cleanQ {
			v.fileMentionFetching[sessKey] = true
			needFiles = true
		}
	}
	v.metaMu.Unlock()

	if needBots {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			bots, err := v.client.ListBots(ctx)
			v.metaMu.Lock()
			v.botsFetching = false
			if err == nil {
				v.botsFetchedAt = time.Now()
			}
			v.metaMu.Unlock()
			if err == nil {
				v.store.Update(func(st *state.State) {
					st.Bots = append([]api.BotSummary(nil), bots...)
					if st.Picker != nil && st.Picker.Mode == state.PickerMention {
						st.Picker.UpdateFromInput(st.Composer.Input, v.pickerSourcesFromState(st))
					}
				})
				v.invalidate()
			}
		}()
	}

	if needFiles {
		go func(s api.Session, sKey, q string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			files, err := v.client.SearchFiles(ctx, q, s.ID, s.ConnectionID, 60)
			v.metaMu.Lock()
			v.fileMentionFetching[sKey] = false
			if err == nil {
				v.fileMentions[sKey] = files
				v.fileMentionQuery[sKey] = q
			}
			v.metaMu.Unlock()
			if err == nil {
				v.store.Update(func(st *state.State) {
					if st.ActiveSessionKey == sKey && st.Picker != nil && st.Picker.Mode == state.PickerMention {
						st.Picker.UpdateFromInput(st.Composer.Input, v.pickerSourcesFromState(st))
					}
				})
				v.invalidate()
			}
		}(sess, sessKey, cleanQ)
	}
}

func (v *View) ensureSessionMetadata(snap *viewSnapshot) {
	if v.client == nil || !snap.HasSession {
		return
	}
	key := snap.SessionKey

	v.metaMu.Lock()
	needMeta := !v.fetchedMeta[key]
	if needMeta {
		v.fetchedMeta[key] = true
	}
	ws := snap.Session.Workspace
	needWT := ws != "" && !v.fetchedWorktreeWS[ws]
	if needWT {
		v.fetchedWorktreeWS[ws] = true
	}
	v.metaMu.Unlock()

	if needMeta {
		go v.fetchSessionMetadataAsync(snap.Session, snap.Agent)
	}
	if needWT {
		go v.fetchWorktreesAsync(snap.Session)
	}
}

func (v *View) fetchSessionMetadataAsync(sess api.Session, ag api.Agent) {
	if v.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	key := sess.Key()

	// Note: ListSessionModels, GetSessionModel, GetSessionUsage, and GetDraftShelf are owned
	// by Workbench.loadSessionDetails (sequenced cleanly behind Priority-0 ListMessages so
	// dormant native sessions never suffer duplicate RPC storms or nativeAttachLocks contention).
	if cmds, err := v.client.ListAgentCommands(ctx, sess.ID, sess.AgentID); err == nil {
		v.metaMu.Lock()
		v.agentCommands[key] = cmds
		v.metaMu.Unlock()
	}
	if mentions, err := v.client.ListAgentMentions(ctx, sess.ID, sess.AgentID); err == nil {
		v.metaMu.Lock()
		v.agentMentions[key] = mentions
		v.metaMu.Unlock()
	}
	if skills, err := v.client.ListSessionSkills(ctx, api.SessionSkillsParams{
		AgentID:      sess.AgentID,
		AgentKind:    ag.Kind,
		ConnectionID: sess.ConnectionID,
		Workspace:    sess.Workspace,
	}); err == nil {
		v.metaMu.Lock()
		v.sessionSkills[key] = skills
		v.metaMu.Unlock()
	}
	v.invalidate()
}

func (v *View) fetchDraftShelfAsync(projectID string) {
	if v.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	scope := state.ScopeForProject(projectID)
	shelf, err := v.client.GetDraftShelf(ctx, scope)
	if err != nil {
		return
	}
	v.store.Update(func(st *state.State) {
		if st.Drafts != nil {
			st.Drafts.Load(projectID, shelf.Revision, shelf.Entries)
		}
	})
	v.invalidate()
}

func (v *View) syncDraftShelfAsync(projectID string) {
	v.syncDraftShelfOpAsync(projectID, "stash", "")
}

func (v *View) syncDraftShelfOpAsync(projectID, op, removedID string) {
	if v.client == nil {
		return
	}
	var rev int64
	var entries []api.DraftShelfEntry
	v.store.Read(func(st *state.State) {
		if st.Drafts != nil {
			rev = st.Drafts.Revision(projectID)
			entries = st.Drafts.ToWireEntries(projectID)
		}
	})
	scope := state.ScopeForProject(projectID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := v.client.SaveDraftShelf(ctx, scope, rev, entries)
		if err != nil {
			var apiErr *api.APIError
			if errors.As(err, &apiErr) && apiErr.Status == 409 {
				remote, gErr := v.client.GetDraftShelf(ctx, scope)
				if gErr != nil {
					return
				}
				var retryEntries []api.DraftShelfEntry
				switch op {
				case "clear":
					retryEntries = []api.DraftShelfEntry{}
				case "delete":
					for _, e := range remote.Entries {
						if e.ID != removedID {
							retryEntries = append(retryEntries, e)
						}
					}
					// Also preserve any newly swapped entry created locally during restore.
					retryEntries = state.MergeDraftShelfEntries(retryEntries, entries)
					if removedID != "" {
						filtered := make([]api.DraftShelfEntry, 0, len(retryEntries))
						for _, e := range retryEntries {
							if e.ID != removedID {
								filtered = append(filtered, e)
							}
						}
						retryEntries = filtered
					}
				default:
					retryEntries = state.MergeDraftShelfEntries(remote.Entries, entries)
				}
				if retryEntries == nil {
					retryEntries = []api.DraftShelfEntry{}
				}
				saved, err = v.client.SaveDraftShelf(ctx, scope, remote.Revision, retryEntries)
				if err != nil {
					v.store.Update(func(st *state.State) {
						if st.Drafts != nil {
							st.Drafts.Load(scope, remote.Revision, remote.Entries)
						}
					})
					v.invalidate()
					return
				}
				v.store.Update(func(st *state.State) {
					if st.Drafts != nil {
						st.Drafts.Load(scope, saved.Revision, saved.Entries)
					}
				})
				v.invalidate()
				return
			}
			return
		}
		v.store.Update(func(st *state.State) {
			if st.Drafts != nil {
				st.Drafts.SetRevision(scope, saved.Revision)
			}
		})
	}()
}

func (v *View) fetchWorktreesAsync(sess api.Session) {
	if v.client == nil || sess.Workspace == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp, err := v.client.ListGitWorktrees(ctx, sess.Workspace, sess.ID, sess.ConnectionID)
	if err != nil {
		return
	}
	v.store.Update(func(st *state.State) {
		st.Sidecar.Worktrees = resp.Worktrees
		if resp.CurrentBranch != "" && st.Composer.WorktreeBranch == "" {
			st.Composer.WorktreeBranch = resp.CurrentBranch
		}
	})
	v.invalidate()
}

func (v *View) loadOlderMessages(snap *viewSnapshot) {
	if v.client == nil || !snap.HasSession || snap.NextCursor == "" {
		return
	}
	v.metaMu.Lock()
	if v.loadingOlder || v.loadingOlderCursor == snap.NextCursor {
		v.metaMu.Unlock()
		return
	}
	v.loadingOlder = true
	v.loadingOlderCursor = snap.NextCursor
	v.metaMu.Unlock()

	sess := snap.Session
	cursor := snap.NextCursor
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		older, nextCursor, err := v.client.ListMessages(ctx, sess.ID, sess.AgentID, cursor, 50)
		v.metaMu.Lock()
		v.loadingOlder = false
		if err != nil {
			v.loadingOlderCursor = ""
		}
		v.metaMu.Unlock()
		if err != nil {
			v.store.PushToast("加载历史消息失败："+err.Error(), state.ToastWarning, 3*time.Second)
			v.invalidate()
			return
		}
		key := sess.Key()
		v.store.Update(func(st *state.State) {
			existing := st.Messages[key]
			seen := make(map[string]bool, len(existing))
			for _, m := range existing {
				seen[m.ID] = true
			}
			merged := make([]api.Message, 0, len(older)+len(existing))
			for _, m := range older {
				if !seen[m.ID] {
					seen[m.ID] = true
					merged = append(merged, m)
				}
			}
			merged = append(merged, existing...)
			st.Messages[key] = merged
			st.MessageNextCursor[key] = nextCursor
		})
		v.invalidate()
	}()
}

// AddSessionRef adds a quoted session reference chip to the active composer
// (triggered by dragging a session from Sidebar or choosing "引用到输入框").
func (v *View) AddSessionRef(ref state.ComposerSessionRef) bool {
	if v == nil || v.store == nil {
		return false
	}
	added := v.store.AddComposerSessionRef(ref)
	title := strings.TrimSpace(ref.Title)
	if title == "" {
		title = "未命名会话"
	}
	v.pendingComposerFocus.Store(true)
	if added {
		v.store.PushToast("已引用会话："+title, state.ToastSuccess, 2500*time.Millisecond)
	} else if ref.Key != "" || (ref.AgentID != "" && ref.ID != "") {
		v.store.PushToast("该会话已在引用列表中", state.ToastInfo, 2*time.Second)
	}
	v.invalidate()
	return added
}

// FocusComposer schedules keyboard focus on the composer text input on the next frame.
func (v *View) FocusComposer() {
	if v == nil {
		return
	}
	v.pendingComposerFocus.Store(true)
	v.invalidate()
}

// submitComposer sends or enqueues the current composer input, attachments, and quoted session refs.
func (v *View) submitComposer(enqueue bool) {
	snap := v.snapshot()
	rawText := strings.TrimSpace(snap.Composer.Input)
	atts := snap.Composer.Attachments
	refs := snap.Composer.SessionRefs
	if rawText == "" && len(atts) == 0 && len(refs) == 0 {
		return
	}
	if !snap.HasSession {
		v.store.PushToast("请先选择或新建一个会话", state.ToastWarning, 3*time.Second)
		return
	}

	text := state.ComposeOutgoingText(rawText, refs, snap.SessionKey)
	origAtts := append([]state.ComposerAttachment(nil), atts...)
	origRefs := append([]state.ComposerSessionRef(nil), refs...)
	attMeta := make([]api.Attachment, 0, len(origAtts))
	for _, a := range origAtts {
		attMeta = append(attMeta, a.Attachment)
	}

	cmdID := fmt.Sprintf("cmd-%d", time.Now().UnixNano())
	nowISO := time.Now().UTC().Format(time.RFC3339)

	// Clear composer immediately for crisp responsiveness.
	v.inputBuf = ""
	v.lastSyncedStoreInput = ""
	v.store.Update(func(st *state.State) {
		st.Composer.Input = ""
		st.Composer.Attachments = nil
		st.Composer.SessionRefs = nil
		if v.client != nil {
			st.Composer.Sending = true
		}
		if st.Picker != nil {
			st.Picker.Close()
		}
		key := snap.SessionKey
		if enqueue {
			st.Commands[key] = append(st.Commands[key], api.Command{
				ID:          cmdID,
				AgentID:     snap.Session.AgentID,
				SessionID:   snap.Session.ID,
				Action:      "enqueue",
				State:       "queued",
				Text:        text,
				Attachments: attMeta,
				CreatedAt:   nowISO,
			})
		} else {
			// Optimistic user bubble so sent text appears immediately (reconciled on real message arrival).
			st.Messages[key] = append(st.Messages[key], api.Message{
				ID:          "optimistic-" + cmdID,
				SessionID:   snap.Session.ID,
				AgentID:     snap.Session.AgentID,
				Role:        "user",
				Kind:        "message",
				Text:        text,
				Attachments: attMeta,
				CreatedAt:   nowISO,
				CommandID:   cmdID,
			})
		}
	})
	v.listState.ScrollToEnd()
	v.invalidate()

	if v.client == nil {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()

		// Resolve any staged attachments still uploading or missing an Attachment.ID before dispatching.
		resolvedAtts := make([]state.ComposerAttachment, len(origAtts))
		copy(resolvedAtts, origAtts)
		attIDs := make([]string, 0, len(resolvedAtts))
		var uploadErr error

		for i := range resolvedAtts {
			a := &resolvedAtts[i]
			if a.Attachment.ID == "" {
				v.attUploadMu.Lock()
				pending := v.attUploads[a.Key]
				v.attUploadMu.Unlock()
				if pending != nil {
					select {
					case <-pending.done:
						if pending.err == nil && pending.uploaded.ID != "" {
							mergeUploadedAttachment(&a.Attachment, pending.uploaded)
						}
					case <-ctx.Done():
						uploadErr = fmt.Errorf("附件 %s 上传超时", a.Attachment.Name)
					}
				}
				if uploadErr == nil && a.Attachment.ID == "" && len(a.RawBytes) > 0 {
					uploaded, err := v.client.UploadAttachment(ctx, a.Attachment.Name, a.Attachment.MediaType, a.RawBytes)
					if err != nil {
						uploadErr = fmt.Errorf("附件 %s 上传失败: %w", a.Attachment.Name, err)
					} else {
						mergeUploadedAttachment(&a.Attachment, uploaded)
					}
				}
			}
			v.attUploadMu.Lock()
			delete(v.attUploads, a.Key)
			v.attUploadMu.Unlock()
			if uploadErr != nil {
				break
			}
			if a.Attachment.ID != "" {
				attIDs = append(attIDs, a.Attachment.ID)
			}
		}

		var cmd api.Command
		err := uploadErr
		if err == nil {
			req := api.SendMessageRequest{
				CommandID:     cmdID,
				SessionID:     snap.Session.ID,
				AgentID:       snap.Session.AgentID,
				Text:          text,
				AttachmentIDs: attIDs,
				Enqueue:       enqueue,
			}
			cmd, err = v.client.SendMessage(ctx, req)
		}

		v.store.Update(func(st *state.State) {
			st.Composer.Sending = false
		})
		if err != nil {
			v.markSessionFailedCommand(cmdID)
			if enqueue {
				v.store.UpsertCommand(api.Command{
					ID:          cmdID,
					AgentID:     snap.Session.AgentID,
					SessionID:   snap.Session.ID,
					Action:      "enqueue",
					State:       "failed",
					Text:        text,
					Attachments: attMeta,
					Error:       err.Error(),
					CreatedAt:   nowISO,
				})
			} else {
				// Roll back optimistic user bubble and restore draft + attachments session-safely.
				v.store.Update(func(st *state.State) {
					key := snap.SessionKey
					msgs := st.Messages[key]
					next := make([]api.Message, 0, len(msgs))
					for _, m := range msgs {
						if m.ID != "optimistic-"+cmdID {
							next = append(next, m)
						}
					}
					st.Messages[key] = next
					if st.ActiveSessionKey == snap.SessionKey {
						if st.Composer.Input == "" {
							st.Composer.Input = rawText
						}
						if len(st.Composer.Attachments) == 0 && len(resolvedAtts) > 0 {
							st.Composer.Attachments = append([]state.ComposerAttachment(nil), resolvedAtts...)
						}
						if len(st.Composer.SessionRefs) == 0 && len(origRefs) > 0 {
							st.Composer.SessionRefs = append([]state.ComposerSessionRef(nil), origRefs...)
						}
					} else if key != "" {
						if st.ComposerDrafts == nil {
							st.ComposerDrafts = make(map[string]state.ComposerDraft)
						}
						existing := st.ComposerDrafts[key]
						if existing.Text == "" {
							existing.Text = rawText
						}
						if len(existing.Attachments) == 0 && len(resolvedAtts) > 0 {
							existing.Attachments = append([]state.ComposerAttachment(nil), resolvedAtts...)
						}
						if len(existing.SessionRefs) == 0 && len(origRefs) > 0 {
							existing.SessionRefs = append([]state.ComposerSessionRef(nil), origRefs...)
						}
						existing.UpdatedAt = time.Now()
						st.ComposerDrafts[key] = existing
					}
				})
			}
			v.store.PushToast("发送失败："+err.Error(), state.ToastError, 4*time.Second)
		} else {
			if cmd.ID != "" {
				if cmd.ID != cmdID {
					v.clearSessionFailedCommand(cmdID)
					v.store.RemoveCommand(snap.Session.AgentID, snap.Session.ID, cmdID)
				}
				if cmd.State == "failed" {
					v.markSessionFailedCommand(cmd.ID)
					if errText := friendlyCommandError(cmd.Error); errText != "" {
						v.store.PushToast("发送失败："+errText, state.ToastError, 4*time.Second)
					} else {
						v.store.PushToast("发送失败，请查看重试条或稍后重试", state.ToastError, 4*time.Second)
					}
				} else {
					v.clearSessionFailedCommand(cmd.ID)
				}
				v.store.UpsertCommand(cmd)
			} else {
				v.clearSessionFailedCommand(cmdID)
			}
			if enqueue {
				v.store.PushToast("已加入待发队列，可在输入框上方立即发送或编辑", state.ToastInfo, 3*time.Second)
			}
		}
		v.invalidate()
	}()
}

func mergeUploadedAttachment(dst *api.Attachment, uploaded api.Attachment) {
	if uploaded.Name == "" {
		uploaded.Name = dst.Name
	}
	if uploaded.Size == 0 {
		uploaded.Size = dst.Size
	}
	if uploaded.MediaType == "" {
		uploaded.MediaType = dst.MediaType
	}
	if uploaded.SourcePath == "" {
		uploaded.SourcePath = dst.SourcePath
	}
	*dst = uploaded
}

// sendQueuedCommand promotes and immediately sends a queued (or failed) command.
// Optimistically removes the item from the queue bar on click so the UI updates
// instantaneously, rolling back cleanly if the backend dispatch fails.
func (v *View) sendQueuedCommand(snap *viewSnapshot, cmd api.Command) {
	if !snap.HasSession || cmd.ID == "" {
		return
	}
	v.clearSessionFailedCommand(cmd.ID)
	v.store.RemoveCommand(snap.Session.AgentID, snap.Session.ID, cmd.ID)
	if v.client == nil {
		v.store.Update(func(st *state.State) {
			key := snap.SessionKey
			st.Messages[key] = append(st.Messages[key], api.Message{
				ID:        "optimistic-" + cmd.ID,
				SessionID: snap.Session.ID,
				AgentID:   snap.Session.AgentID,
				Role:      "user",
				Kind:      "message",
				Text:      cmd.Text,
				CreatedAt: time.Now().UTC().Format(time.RFC3339),
				CommandID: cmd.ID,
			})
		})
		v.invalidate()
		return
	}
	v.invalidate()
	sid := snap.Session.ID
	aid := snap.Session.AgentID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var sent api.Command
		var err error
		if cmd.State == "queued" {
			sent, err = v.client.SendQueuedCommand(ctx, cmd.ID, sid, aid)
		}
		if cmd.State != "queued" || err != nil {
			// Fallback: cancel queued entry and submit directly as action:"send".
			_ = v.client.CancelCommand(ctx, cmd.ID, sid, aid)
			var attIDs []string
			for _, a := range cmd.Attachments {
				if a.ID != "" {
					attIDs = append(attIDs, a.ID)
				}
			}
			sent, err = v.client.SendMessage(ctx, api.SendMessageRequest{
				SessionID:     sid,
				AgentID:       aid,
				Text:          cmd.Text,
				AttachmentIDs: attIDs,
				Enqueue:       false,
			})
		}
		if err != nil {
			// Roll back optimistic removal so the user can retry or edit.
			if cmd.State == "failed" {
				v.markSessionFailedCommand(cmd.ID)
			}
			v.store.UpsertCommand(cmd)
			v.store.PushToast("立即发送失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
		} else {
			v.clearSessionFailedCommand(cmd.ID)
			v.store.RemoveCommand(aid, sid, cmd.ID)
			sentFailed := false
			if sent.ID != "" {
				if sent.State == "failed" {
					sentFailed = true
					v.markSessionFailedCommand(sent.ID)
				} else {
					v.clearSessionFailedCommand(sent.ID)
				}
				v.store.UpsertCommand(sent)
			}
			if sentFailed {
				if errText := friendlyCommandError(sent.Error); errText != "" {
					v.store.PushToast("重试失败："+errText, state.ToastError, 4*time.Second)
				} else {
					v.store.PushToast("重试失败，请检查会话状态", state.ToastError, 4*time.Second)
				}
			} else {
				if cmd.State == "failed" {
					// Clear any auto-restored duplicate draft in the composer once retry succeeds.
					v.store.Update(func(st *state.State) {
						if st.ActiveSessionKey == api.ScopeKey(aid, sid) && strings.TrimSpace(st.Composer.Input) == strings.TrimSpace(cmd.Text) {
							st.Composer.Input = ""
							if len(cmd.Attachments) > 0 && len(st.Composer.Attachments) == len(cmd.Attachments) {
								st.Composer.Attachments = nil
							}
						}
					})
				}
				v.store.PushToast("已立即发出", state.ToastSuccess, 2*time.Second)
			}
		}
		v.invalidate()
	}()
}

// editQueuedCommand removes a queued message from the queue and restores its text and attachments into the composer.
func (v *View) editQueuedCommand(snap *viewSnapshot, cmd api.Command) {
	if !snap.HasSession || cmd.ID == "" {
		return
	}
	v.clearSessionFailedCommand(cmd.ID)
	v.store.RemoveCommand(snap.Session.AgentID, snap.Session.ID, cmd.ID)
	v.store.Update(func(st *state.State) {
		cur := strings.TrimSpace(st.Composer.Input)
		next := strings.TrimSpace(cmd.Text)
		switch {
		case cur != "" && next != "" && cur != next:
			st.Composer.Input = cmd.Text + "\n" + st.Composer.Input
		case cur == "" && next != "":
			st.Composer.Input = cmd.Text
		}
		if len(cmd.Attachments) > 0 {
			existingByID := make(map[string]bool, len(st.Composer.Attachments))
			existingByName := make(map[string]bool, len(st.Composer.Attachments))
			for _, a := range st.Composer.Attachments {
				if a.Attachment.ID != "" {
					existingByID[a.Attachment.ID] = true
				}
				if a.Attachment.Name != "" {
					existingByName[a.Attachment.Name] = true
				}
			}
			for idx, att := range cmd.Attachments {
				if att.ID != "" && existingByID[att.ID] {
					continue
				}
				if att.ID == "" && att.Name != "" && existingByName[att.Name] {
					continue
				}
				key := att.ID
				if key == "" {
					key = fmt.Sprintf("restored-%s-%d", cmd.ID, idx)
				}
				st.Composer.Attachments = append(st.Composer.Attachments, state.ComposerAttachment{
					Key:        key,
					Attachment: att,
				})
				if att.ID != "" {
					existingByID[att.ID] = true
				}
				if att.Name != "" {
					existingByName[att.Name] = true
				}
			}
		}
	})
	v.invalidate()
	if v.client != nil {
		go func(id, sid, aid string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = v.client.CancelCommand(ctx, id, sid, aid)
		}(cmd.ID, snap.Session.ID, snap.Session.AgentID)
	}
}

// deleteQueuedCommand cancels and removes a queued message from the queue.
func (v *View) deleteQueuedCommand(snap *viewSnapshot, cmd api.Command) {
	if !snap.HasSession || cmd.ID == "" {
		return
	}
	v.clearSessionFailedCommand(cmd.ID)
	v.store.RemoveCommand(snap.Session.AgentID, snap.Session.ID, cmd.ID)
	if cmd.State == "failed" {
		v.store.PushToast("已移除失败消息", state.ToastInfo, 2*time.Second)
	} else {
		v.store.PushToast("已移出待发队列", state.ToastInfo, 2*time.Second)
	}
	v.invalidate()
	if v.client != nil {
		go func(id, sid, aid, st string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := v.client.CancelCommand(ctx, id, sid, aid); err != nil && st != "failed" {
				v.store.PushToast("取消排队失败："+err.Error(), state.ToastWarning, 3*time.Second)
				v.invalidate()
			}
		}(cmd.ID, snap.Session.ID, snap.Session.AgentID, cmd.State)
	}
}

func (v *View) markSessionFailedCommand(cmdID string) {
	if cmdID == "" {
		return
	}
	v.failedCmdMu.Lock()
	if v.sessionFailedCmdIDs == nil {
		v.sessionFailedCmdIDs = make(map[string]bool)
	}
	v.sessionFailedCmdIDs[cmdID] = true
	v.failedCmdVer++
	v.failedCmdMu.Unlock()
}

func (v *View) clearSessionFailedCommand(cmdID string) {
	if cmdID == "" {
		return
	}
	v.failedCmdMu.Lock()
	if _, existed := v.sessionFailedCmdIDs[cmdID]; existed {
		delete(v.sessionFailedCmdIDs, cmdID)
		v.failedCmdVer++
	}
	v.failedCmdMu.Unlock()
}

func (v *View) isSessionFailedCommand(cmdID string) bool {
	if cmdID == "" {
		return false
	}
	v.failedCmdMu.RLock()
	ok := v.sessionFailedCmdIDs[cmdID]
	v.failedCmdMu.RUnlock()
	return ok
}

func (v *View) stopActiveSession(snap *viewSnapshot) {
	if !snap.HasSession {
		return
	}
	v.store.PushToast("正在停止当前运行…", state.ToastInfo, 2500*time.Millisecond)
	if v.client == nil {
		return
	}
	go func(sid, aid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := v.client.StopSession(ctx, sid, aid); err != nil {
			v.store.PushToast("停止失败："+err.Error(), state.ToastError, 3*time.Second)
		}
		v.invalidate()
	}(snap.Session.ID, snap.Session.AgentID)
}

func (v *View) exportMarkdown(snap viewSnapshot) {
	var buf bytes.Buffer
	title := snap.Session.Title
	if strings.TrimSpace(title) == "" {
		title = "Astrorder Session"
	}
	fmt.Fprintf(&buf, "# %s\n\n", title)
	if snap.Session.Workspace != "" {
		fmt.Fprintf(&buf, "- **Workspace**: `%s`\n", snap.Session.Workspace)
	}
	if snap.Agent.Name != "" {
		fmt.Fprintf(&buf, "- **Agent**: %s\n", snap.Agent.Name)
	}
	buf.WriteString("\n---\n\n")
	for _, m := range snap.Messages {
		m = normalizeMessagePresentation(m)
		if isMessageActivity(m) || isCompactionMessage(m) {
			continue
		}
		body := strings.TrimSpace(m.EffectiveText())
		if m.Role == "user" {
			body = parseUserMessageBody(m, snap.Session).CleanText
		} else if m.Role == "assistant" {
			body = parseAssistantMessageBody(m, snap.Session).CleanText
		}
		if body == "" {
			continue
		}
		roleLabel := "Assistant"
		if m.Role == "user" {
			roleLabel = "User"
		} else if m.Role == "system" {
			roleLabel = "System"
		}
		fmt.Fprintf(&buf, "### %s", roleLabel)
		if ts := formatShortTime(m.CreatedAt); ts != "" {
			fmt.Fprintf(&buf, " (%s)", ts)
		}
		buf.WriteString("\n\n")
		buf.WriteString(body)
		buf.WriteString("\n\n")
	}
	md := buf.String()
	suggested := sanitizeFilename(title) + ".md"
	go v.saveOrCopyMarkdown(suggested, md)
}

func (v *View) activeEffortOptions(snap viewSnapshot) []state.EffortOption {
	return v.activeEffortOptionsPtr(&snap)
}

func (v *View) activeEffortOptionsPtr(snap *viewSnapshot) []state.EffortOption {
	if v.effortsCacheValid && v.effortsCacheVer == snap.Version && v.effortsCacheSess == snap.SessionKey {
		return v.cachedEfforts
	}
	res := v.computeActiveEffortOptions(snap)
	v.effortsCacheValid = true
	v.effortsCacheVer = snap.Version
	v.effortsCacheSess = snap.SessionKey
	v.cachedEfforts = res
	return res
}

func (v *View) computeActiveEffortOptions(snap *viewSnapshot) []state.EffortOption {
	activeGroup := state.FindModelGroup(snap.Composer.ModelGroups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)

	supported := snap.Composer.SupportedEfforts
	reasoningRO := snap.Composer.ReasoningReadOnly
	if len(supported) == 0 && !reasoningRO {
		v.metaMu.RLock()
		supported = v.modelSupportedEffort[snap.SessionKey]
		reasoningRO = v.modelReasoningRO[snap.SessionKey]
		v.metaMu.RUnlock()
	}

	if activeGroup != nil {
		if activeGroup.IsGrouped && len(activeGroup.Variants) > 1 {
			return state.AvailableEffortsForModel(activeGroup, supported)
		}
		// Non-grouped Antigravity model (no effort suffix) has no effort levels.
		if state.IsAntigravityProvider(activeGroup.Provider) && len(activeGroup.Variants) <= 1 {
			return nil
		}
		if reasoningRO {
			return nil
		}
		if len(supported) > 0 {
			return state.AvailableEffortsForModel(activeGroup, supported)
		}
		// If choices exist and this model is explicitly ungrouped without effort metadata,
		// show effort only if an effort is already selected or supported efforts exist.
		if snap.Composer.SelectedEffort == "" {
			return nil
		}
		return state.AvailableEffortsForModel(activeGroup, supported)
	}
	if reasoningRO {
		return nil
	}
	if len(supported) > 0 {
		return state.AvailableEffortsForModel(nil, supported)
	}
	if snap.Composer.SelectedEffort != "" {
		return state.AvailableEffortsForModel(nil, nil)
	}
	return nil
}

func (v *View) effectiveEffort(snap viewSnapshot) string {
	return v.effectiveEffortPtr(&snap)
}

func (v *View) effectiveEffortPtr(snap *viewSnapshot) string {
	eff := state.NormalizeEffort(snap.Composer.SelectedEffort)
	if eff == "" && state.IsAntigravityProvider(snap.Composer.SelectedProvider) {
		_, eff = state.ParseAntigravityModelID(snap.Composer.SelectedModel)
	}
	return eff
}

func (v *View) selectModelGroup(snap viewSnapshot, g state.ModelGroup) {
	prov, modelID, eff := state.ResolveModelID(g, v.effectiveEffort(snap))
	v.store.Update(func(st *state.State) {
		st.Composer.SelectedProvider = prov
		st.Composer.SelectedModel = modelID
		if eff != "" {
			st.Composer.SelectedEffort = eff
		} else if !g.IsGrouped && state.IsAntigravityProvider(g.Provider) {
			st.Composer.SelectedEffort = ""
		}
		st.Composer.ActivePopover = ""
	})
	v.store.PushToast("已切换模型："+g.BaseName, state.ToastInfo, 2500*time.Millisecond)
	v.invalidate()

	if v.client != nil && snap.HasSession {
		go func(sid, aid, pr, mod string) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := v.client.SetSessionModel(ctx, sid, aid, pr, mod); err != nil {
				v.store.PushToast("模型切换失败："+err.Error(), state.ToastError, 3*time.Second)
			}
			v.invalidate()
		}(snap.Session.ID, snap.Session.AgentID, prov, modelID)
	}
}

func (v *View) selectEffort(snap viewSnapshot, effort string) {
	norm := state.NormalizeEffort(effort)
	if norm == "" {
		return
	}
	activeGroup := state.FindModelGroup(snap.Composer.ModelGroups, snap.Composer.SelectedProvider, snap.Composer.SelectedModel)
	nextProv := snap.Composer.SelectedProvider
	nextModel := snap.Composer.SelectedModel
	if activeGroup != nil && activeGroup.IsGrouped {
		p2, m2, rEff := state.ResolveModelID(*activeGroup, norm)
		nextProv, nextModel = p2, m2
		if rEff != "" {
			norm = rEff
		}
	}
	v.store.Update(func(st *state.State) {
		st.Composer.SelectedProvider = nextProv
		st.Composer.SelectedModel = nextModel
		st.Composer.SelectedEffort = norm
	})
	if lab := state.EffortLabel(norm); lab != "" {
		v.store.PushToast("推理强度："+lab, state.ToastInfo, 2*time.Second)
	}
	v.invalidate()

	if v.client != nil && snap.HasSession {
		go func(sid, aid, pr, mod, ef string, grouped bool) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var err error
			if grouped && pr != "" && mod != "" {
				_, err = v.client.SetSessionModel(ctx, sid, aid, pr, mod)
			} else {
				err = v.client.SetSessionReasoning(ctx, sid, aid, ef)
			}
			if err != nil {
				v.store.PushToast("推理强度设置失败："+err.Error(), state.ToastError, 3*time.Second)
			}
			v.invalidate()
		}(snap.Session.ID, snap.Session.AgentID, nextProv, nextModel, norm, activeGroup != nil && activeGroup.IsGrouped)
	}
}

// --- Pure helpers ---

func projectIDFor(sess api.Session, proj api.Project) string {
	if sess.ProjectID != "" {
		return sess.ProjectID
	}
	if proj.ProjectID != "" {
		return proj.ProjectID
	}
	if proj.ID != "" {
		return proj.ID
	}
	if sess.Workspace != "" {
		return "workspace:" + sess.Workspace
	}
	return ""
}

func projectLabelFor(sess api.Session, proj api.Project) string {
	if strings.TrimSpace(proj.ProjectName) != "" {
		return strings.TrimSpace(proj.ProjectName)
	}
	if strings.TrimSpace(sess.ProjectName) != "" {
		return strings.TrimSpace(sess.ProjectName)
	}
	if sess.Workspace != "" {
		return filepath.Base(strings.TrimRight(strings.ReplaceAll(sess.Workspace, `\`, "/"), "/"))
	}
	return "工作区"
}

func containsFoldASCII(s, needle string) bool {
	if len(needle) == 0 {
		return true
	}
	if len(s) < len(needle) {
		return false
	}
	limit := len(s) - len(needle)
	for i := 0; i <= limit; i++ {
		match := true
		for j := 0; j < len(needle); j++ {
			a := s[i+j]
			b := needle[j]
			if a >= 'A' && a <= 'Z' {
				a += 'a' - 'A'
			}
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if a != b {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func hasPrefixFoldASCII(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		a := s[i]
		b := prefix[i]
		if a >= 'A' && a <= 'Z' {
			a += 'a' - 'A'
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

func workspaceEnvBadge(sess api.Session, ag api.Agent) string {
	ws := strings.TrimSpace(sess.Workspace)
	switch {
	case containsFoldASCII(ag.Name, "wsl") ||
		containsFoldASCII(ag.ProfileName, "wsl") ||
		containsFoldASCII(sess.ProfileName, "wsl") ||
		containsFoldASCII(sess.ConnectionID, "wsl") ||
		containsFoldASCII(ag.ConnectionID, "wsl") ||
		hasPrefixFoldASCII(ws, `\\wsl`) ||
		strings.HasPrefix(ws, "/home/") ||
		strings.HasPrefix(ws, "/mnt/"):
		return "WSL"
	case sess.ProfileName != "":
		return sess.ProfileName
	case ag.ProfileName != "":
		return ag.ProfileName
	case containsFoldASCII(sess.ConnectionID, "ssh") || containsFoldASCII(ag.ConnectionID, "ssh"):
		return "SSH"
	default:
		return "default"
	}
}

func agentShortName(sess api.Session, ag api.Agent) string {
	base := strings.TrimSpace(ag.Name)
	if base != "" {
		return base
	}
	switch strings.ToLower(strings.TrimSpace(ag.Kind)) {
	case "antigravity", "antigravity-ssh", "agy":
		return "Antigravity"
	case "codex":
		return "Codex"
	case "hermes":
		return "Hermes"
	case "grok":
		return "Grok"
	case "claude":
		return "Claude"
	default:
		if sess.AgentID != "" {
			return sess.AgentID
		}
		return "Antigravity"
	}
}

func agentDisplayName(sess api.Session, ag api.Agent) string {
	base := agentShortName(sess, ag)
	env := workspaceEnvBadge(sess, ag)
	if env != "" && env != "default" && !containsFoldASCII(base, env) {
		return base + " · " + env
	}
	return base
}

func sameWorkspace(a, b string) bool {
	na := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(a), `\`, "/"), "/"))
	nb := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(b), `\`, "/"), "/"))
	return na != "" && na == nb
}

func formatShortTime(ts string) string {
	if strings.TrimSpace(ts) == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		t, err = time.Parse(time.RFC3339, ts)
		if err != nil {
			return ""
		}
	}
	return t.Local().Format("15:04")
}

func formatCompactDateTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("01/02 15:04")
}

func formatByteSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

func formatTokens(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.2fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		val := float64(n) / 1_000
		if n%1000 == 0 || val >= 100 && int64(val*10)%10 == 0 {
			return fmt.Sprintf("%.0fk", val)
		}
		return fmt.Sprintf("%.1fk", val)
	}
	return fmt.Sprintf("%d", n)
}

func detectMediaType(name string, data []byte) string {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			return mt
		}
		switch ext {
		case ".webp":
			return "image/webp"
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".bmp":
			return "image/bmp"
		case ".md", ".markdown":
			return "text/markdown"
		case ".pdf":
			return "application/pdf"
		case ".csv":
			return "text/csv"
		case ".json":
			return "application/json"
		case ".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs", ".java", ".c", ".cpp", ".h", ".sh", ".sql", ".yaml", ".yml", ".toml", ".txt", ".log", ".diff", ".patch":
			return "text/plain"
		}
	}
	if len(data) >= 8 && bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	if len(data) >= 6 && (bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))) {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if len(data) >= 2 && data[0] == 'B' && data[1] == 'M' {
		return "image/bmp"
	}
	return "application/octet-stream"
}

func looksLikeFileRef(s string) bool {
	if len(s) < 3 || len(s) > 160 || strings.ContainsAny(s, " \t\r\n\"'`<>|") {
		return false
	}
	if strings.Contains(s, "://") {
		return false
	}
	base := s
	if idx := strings.LastIndex(base, ":"); idx > 1 && isAllDigits(base[idx+1:]) {
		base = base[:idx]
	}
	if !strings.Contains(base, "/") && !strings.Contains(base, ".") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(base))
	switch ext {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".css", ".html", ".htm", ".json", ".md", ".markdown",
		".py", ".rs", ".sh", ".sql", ".yaml", ".yml", ".toml", ".txt", ".xml", ".proto", ".vue", ".svelte",
		".pdf", ".docx", ".doc", ".xlsx", ".xls", ".pptx", ".ppt", ".csv", ".tsv",
		".mp4", ".mov", ".webm", ".mkv", ".mp3", ".wav", ".m4a",
		".png", ".jpg", ".jpeg", ".webp", ".gif", ".svg", ".drawio", ".excalidraw", ".diff", ".patch":
		return true
	default:
		return strings.Contains(base, "/") && ext != ""
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func sanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "session"
	}
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "session"
	}
	return out
}

func formatTokensCompact(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.0fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}

func slimKeycap(c *ui.Context, p theme.Palette, active bool, height, padX, gap float32, fn func()) ui.Element {
	bg := p.CardBg
	border := p.Border
	if active {
		bg = p.CardActive
		border = p.BorderStrong
	}
	el := ui.Row(c).
		Height(height).
		Padding(0, padX).
		Gap(gap).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if el.Hovered() && !active {
		el.Background(p.CardHover)
	}
	el.Children(fn)
	return el
}

func svgIcon(c *ui.Context, name string, size float32, col ui.Color) {
	svg := theme.Icon(name)
	if svg == nil {
		return
	}
	ui.Icon(c, svg).Size(size, size).TextColor(col).Shrink(0)
}

func skeuoOrSVGIcon(c *ui.Context, skeuoName, svgName string, size float32, fallbackCol ui.Color) {
	if bmp := theme.UIIconBitmap(skeuoName); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Fit(ui.Contain).Shrink(0)
		return
	}
	if svgName == "" {
		svgName = skeuoName
	}
	svgIcon(c, svgName, size, fallbackCol)
}

func chatSourceKey(sourceID, connectionID, agentID string, agents map[string]api.Agent) string {
	if s := strings.TrimSpace(sourceID); s != "" {
		return s
	}
	if agentID != "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.SourceID) != "" {
			return strings.TrimSpace(ag.SourceID)
		}
	}
	if c := strings.TrimSpace(connectionID); c != "" {
		return c
	}
	if agentID != "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.ConnectionID) != "" {
			return strings.TrimSpace(ag.ConnectionID)
		}
	}
	if a := strings.TrimSpace(agentID); a != "" {
		return a
	}
	return "unknown-source"
}

func chatConnectionScope(source, connectionID string, ag api.Agent, hasAg bool) string {
	conn := strings.TrimSpace(connectionID)
	if conn == "" && hasAg {
		conn = strings.TrimSpace(ag.ConnectionID)
	}
	if conn != "" {
		return "connection:" + conn
	}
	if hasAg ||
		source == "local" ||
		source == "local-codex" ||
		source == "local-antigravity" ||
		source == "local-grok" ||
		strings.HasPrefix(source, "local-hermes-") ||
		strings.HasPrefix(source, "hermes-local-") {
		return "connection:local"
	}
	return "source:" + source
}

func chatWorkspaceKeyExact(ws string) string {
	v := strings.TrimSpace(ws)
	if v == "" {
		return ""
	}
	isWin := (len(v) >= 3 && ((v[0] >= 'a' && v[0] <= 'z') || (v[0] >= 'A' && v[0] <= 'Z')) && v[1] == ':' && (v[2] == '\\' || v[2] == '/')) ||
		strings.HasPrefix(v, `\\`) ||
		strings.HasPrefix(v, `//`)
	if !isWin {
		trimmed := strings.TrimRight(v, "/")
		if trimmed == "" {
			return "/"
		}
		return trimmed
	}
	norm := strings.ReplaceAll(v, `\`, "/")
	lower := strings.ToLower(norm)
	if strings.HasPrefix(lower, "//?/unc/") {
		norm = "//" + norm[8:]
	} else if len(norm) >= 7 && strings.HasPrefix(lower, "//?/") && norm[5] == ':' && norm[6] == '/' {
		norm = norm[4:]
	}
	return strings.ToLower(strings.TrimRight(norm, "/"))
}

func chatNormWorkspace(ws string) string {
	s := strings.TrimSpace(ws)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

// lookupChatProjectAppearance matches live /api/v1/preferences appearance keys:
//  1. project:<source>\x00<project_id>
//  2. workspace:connection:<conn>\x00<norm_ws>
//  3. direct legacy keys (proj.ID, proj.ProjectID, sess.ProjectID, workspace)
//  4. deterministic fallback matching any key ending with "\x00"+projectID or matching normalized workspace.
func lookupChatProjectAppearance(
	appearances map[string]api.ProjectAppearance,
	agents map[string]api.Agent,
	sess api.Session,
	proj api.Project,
	hasProj bool,
) api.ProjectAppearance {
	if len(appearances) == 0 {
		return api.ProjectAppearance{}
	}

	var candidates []string
	addCand := func(k string) {
		if k != "" {
			candidates = append(candidates, k)
		}
	}

	// Collect project IDs and sources from both catalog project and active session.
	var pids []string
	if hasProj && proj.ProjectID != "" {
		pids = append(pids, proj.ProjectID)
	}
	if sess.ProjectID != "" && (!hasProj || sess.ProjectID != proj.ProjectID) {
		pids = append(pids, sess.ProjectID)
	}

	var sources []string
	addSrc := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, ex := range sources {
			if ex == s {
				return
			}
		}
		sources = append(sources, s)
	}
	if hasProj {
		addSrc(chatSourceKey(proj.SourceID, proj.ConnectionID, proj.AgentID, agents))
		addSrc(proj.SourceID)
		addSrc(proj.ConnectionID)
		addSrc(proj.AgentID)
	}
	addSrc(chatSourceKey(sess.SourceID, sess.ConnectionID, sess.AgentID, agents))
	addSrc(sess.SourceID)
	addSrc(sess.ConnectionID)
	addSrc(sess.AgentID)
	if ag, ok := agents[sess.AgentID]; ok {
		addSrc(ag.SourceID)
		addSrc(ag.ConnectionID)
	}

	// 1. Exact project:<source>\x00<project_id>
	for _, pid := range pids {
		for _, src := range sources {
			addCand("project:" + src + "\x00" + pid)
		}
	}

	// 2. Exact workspace:<scope>\x00<wsKey>
	var workspaces []string
	addWS := func(w string) {
		w = strings.TrimSpace(w)
		if w == "" {
			return
		}
		for _, ex := range workspaces {
			if ex == w {
				return
			}
		}
		workspaces = append(workspaces, w)
	}
	if hasProj {
		addWS(proj.Workspace)
	}
	addWS(sess.WorktreeRootWorkspace)
	addWS(sess.Workspace)

	var scopes []string
	addScope := func(sc string) {
		if sc == "" {
			return
		}
		for _, ex := range scopes {
			if ex == sc {
				return
			}
		}
		scopes = append(scopes, sc)
	}
	if hasProj {
		ag, hasAg := agents[proj.AgentID]
		src := chatSourceKey(proj.SourceID, proj.ConnectionID, proj.AgentID, agents)
		addScope(chatConnectionScope(src, proj.ConnectionID, ag, hasAg))
	}
	{
		ag, hasAg := agents[sess.AgentID]
		src := chatSourceKey(sess.SourceID, sess.ConnectionID, sess.AgentID, agents)
		addScope(chatConnectionScope(src, sess.ConnectionID, ag, hasAg))
	}
	addScope("connection:local")

	for _, ws := range workspaces {
		wsExact := chatWorkspaceKeyExact(ws)
		wsNorm := chatNormWorkspace(ws)
		for _, sc := range scopes {
			if wsExact != "" {
				addCand("workspace:" + sc + "\x00" + wsExact)
			}
			if wsNorm != "" && wsNorm != wsExact {
				addCand("workspace:" + sc + "\x00" + wsNorm)
			}
		}
	}

	// 3. Direct legacy keys
	if hasProj {
		addCand(proj.ID)
		addCand(proj.ProjectID)
	}
	addCand(sess.ProjectID)
	for _, ws := range workspaces {
		addCand(ws)
	}

	for _, k := range candidates {
		if ap, ok := appearances[k]; ok {
			return ap
		}
	}

	// 4. Deterministic fallback scan: match by "\x00"+projectID or normalized workspace suffix.
	keys := make([]string, 0, len(appearances))
	for k := range appearances {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, pid := range pids {
		if pid == "" || pid == "__no_project__" {
			continue
		}
		suffix := "\x00" + pid
		for _, k := range keys {
			if strings.HasSuffix(k, suffix) {
				return appearances[k]
			}
		}
	}
	for _, ws := range workspaces {
		wsNorm := chatNormWorkspace(ws)
		if wsNorm == "" {
			continue
		}
		for _, k := range keys {
			tail := k
			if idx := strings.LastIndexByte(k, 0); idx >= 0 {
				tail = k[idx+1:]
			} else if strings.HasPrefix(k, "workspace:") {
				tail = strings.TrimPrefix(k, "workspace:")
			} else if strings.HasPrefix(k, "ws:") {
				tail = strings.TrimPrefix(k, "ws:")
			}
			if chatNormWorkspace(tail) == wsNorm {
				return appearances[k]
			}
		}
	}

	return api.ProjectAppearance{}
}
