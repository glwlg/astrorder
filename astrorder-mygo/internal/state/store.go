// Package state owns the thread-safe reactive application store, model grouping,
// project draft shelf state machine, slash/mention picker, and real-time event reducer.
package state

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// SidebarFilter enumerates the quick-filter tabs in the session rail.
type SidebarFilter string

const (
	FilterAll      SidebarFilter = "all"
	FilterRunning  SidebarFilter = "running"
	FilterUnread   SidebarFilter = "unread"
	FilterPinned   SidebarFilter = "pinned"
	Filter24h      SidebarFilter = "24h"
	FilterArchived SidebarFilter = "archived"
)

// SidecarTab enumerates the right-side Sidecar panel tabs.
type SidecarTab string

const (
	SidecarWelcome    SidecarTab = ""
	SidecarFiles      SidecarTab = "files"
	SidecarChanges    SidecarTab = "changes"
	SidecarBlackboard SidecarTab = "blackboard"
	SidecarPreview    SidecarTab = "preview"
	SidecarWebAI      SidecarTab = "webai"
	SidecarTerminal   SidecarTab = "terminal"
)

// PendingWebAIAsk carries a queued prompt/message handoff from Chat to the Sidecar WebAI tab.
type PendingWebAIAsk struct {
	Seq         uint64
	Text        string
	ProviderID  string
	ProviderIDs []string
	CreatedAt   time.Time
}

// ToastKind classifies floating toast severity.
type ToastKind string

const (
	ToastInfo    ToastKind = "info"
	ToastSuccess ToastKind = "success"
	ToastWarning ToastKind = "warning"
	ToastError   ToastKind = "error"
)

// ToastWindow scopes floating toasts to their owning native window ("main" or "settings").
type ToastWindow = string

// ToastWindowMain and ToastWindowSettings scope floating toasts to their owning native window
// so an action in the standalone Settings window never pops a duplicate toast in the Main window.
const (
	ToastWindowMain     ToastWindow = "main"
	ToastWindowSettings ToastWindow = "settings"
)

// ToastTarget identifies an optional click-to-navigate destination for a floating toast.
type ToastTarget struct {
	AgentID   string
	SessionID string
	Route     Route
	SubTab    string
	GroupID   string
}

// Navigable reports whether the target identifies a concrete session, group, or workbench route.
func (t ToastTarget) Navigable() bool {
	return (strings.TrimSpace(t.AgentID) != "" && strings.TrimSpace(t.SessionID) != "") ||
		strings.TrimSpace(t.GroupID) != "" ||
		t.Route != ""
}

// Toast is a floating, auto-expiring notification overlay (zero layout shift).
type Toast struct {
	ID              string
	Window          string
	Message         string
	Kind            ToastKind
	CreatedAt       time.Time
	ExpiresAt       time.Time
	Paused          bool
	PausedRemaining time.Duration
	Target          ToastTarget
}

// ProcessStep represents a single step in an assistant turn's live execution timeline
// (derived from thinking/tool messages and live Task events).
type ProcessStep struct {
	ID            string
	Kind          string // thinking | tool | subagent | background | todo
	Title         string
	Status        string // running | completed | failed | waiting_approval | pending
	Detail        string
	Command       string
	ToolName      string
	ToolPayload   map[string]any
	ImagePath     string
	ImageQuestion string
	StartedAt     string
	CompletedAt   string
}

// ComposerAttachment holds a staged attachment in the chat composer.
type ComposerAttachment struct {
	Key        string
	Attachment api.Attachment
	RawBytes   []byte // optional local preview / draft-shelf bytes
}

// SidebarState holds session-rail filters, search query, and collapse states.
type SidebarState struct {
	Filter            SidebarFilter
	ConnectionFilter  string // "" or "all" means all connections
	AgentFilter       string // "" or "all" means all agent kinds/IDs
	Search            string
	BotsCollapsed     bool
	HideBotProjects   bool
	CollapsedProjects map[string]bool
	Collapsed         bool
	NavFolded         bool
	Width             float32
}

// ComposerState holds the active chat input, staged attachments, model/effort selection, and worktree/goal state.
type ComposerState struct {
	Input             string
	Attachments       []ComposerAttachment
	SessionRefs       []ComposerSessionRef
	WorktreePath      string
	WorktreeBranch    string
	GoalMode          bool
	GoalObjective     string
	SelectedProvider     string
	SelectedModel        string
	SelectedEffort       string
	SupportedEfforts     []string
	ReasoningReadOnly    bool
	ModelReadOnly        bool
	SessionModelReadOnly bool
	ModelDeferred        bool
	ModelReadOnlyDetail  string
	ApprovalMode         string // manual | auto | full_access
	ModelChoices      []api.ModelChoice
	ModelGroups       []ModelGroup
	ModelQuotas       map[string]api.QuotaSummary
	Sending           bool
	ActivePopover     string // "" | "model" | "draft" | "approval" | "worktree"
}

// SidecarState holds the right-hand tabbed workspace panel state.
type SidecarState struct {
	Open                bool
	Tab                 SidecarTab
	OpenTabs            []SidecarTab
	Width               float32
	FileTree            api.FileTree
	SelectedFilePath    string
	SelectedFileContent string
	GitStatus           api.GitStatus
	SelectedDiffPath    string
	SelectedDiff        string
	Worktrees           []api.GitWorktreeEntry
	Blackboard          []api.BlackboardEntry
	PendingWebAIAsk     *PendingWebAIAsk
	Loading             bool
	Error               string
}

// LightboxImage represents one image displayed in the full-viewport Lightbox overlay.
type LightboxImage struct {
	URL     string
	Caption string
	Name    string
	Bytes   []byte
}

// LightboxState holds the Lightbox gallery overlay state.
type LightboxState struct {
	Open   bool
	Images []LightboxImage
	Index  int
	Zoom   float32
	PanX   float32
	PanY   float32
}

// NoospherePriorSegment preserves one previous Noosphere conversation's archived
// transcript so opening "+ 新对话" inside 识海会话页 keeps prior turns visible
// in-page above a crisp hairline divider instead of showing an empty screen.
type NoospherePriorSegment struct {
	RealmID    string
	SessionKey string
	SessionID  string
	AgentID    string
	AgentKind  string
	AgentName  string
	Title      string
	UpdatedAt  string
	Messages   []api.Message
}

// NoosphereState holds Noosphere glance & active view state.
type NoosphereState struct {
	ActiveView        string // chat | overview | constellation | codex
	ActiveRealmID     string
	Glance            api.NoosphereGlance
	Overview          *api.NoosphereOverview
	Concierge         *api.ConciergeLiveState            // hydrated from GET /api/v1/concierge/state & concierge.state WS events
	ChatHomeActive    bool                               // true when viewing 识海对话页 inside RouteChat (clicked 会话 while in a session)
	ChatHomeSelfInbox bool                               // true when 识海消息 tab is active inside 识海对话页
	ConciergeBound    bool                               // hydrated from GET /api/v1/concierge/state (bound_mode)
	ArchivedHistory   map[string][]NoospherePriorSegment // keyed by realmID ("" for 全部); oldest -> newest
}

// State is the complete reactive workbench state owned by Store.
type State struct {
	// Backend connectivity & event cursor
	Connected       bool
	ConnectionError string
	Cursor          int64
	ResyncRequired  bool
	PlatformTag     string

	// Core domain entities
	Agents                  map[string]api.Agent
	Projects                []api.Project
	ProjectOrder            []string
	PinnedProjects          map[string]bool
	ProjectAppearances      map[string]api.ProjectAppearance
	Bots                    []api.BotSummary
	SelectedBotID           string
	BotGroups               map[string]api.BotGroup
	BotGroupCoordination    map[string]string
	BotGroupMessages        map[string][]api.BotGroupMessage
	SelectedBotGroupID      string
	OfficeProjectKeys       map[string]bool
	OfficeProjectWorkspaces map[string]bool
	Sessions                map[string]api.Session // keyed by api.ScopeKey(agentID, sessionID)
	SessionPins             map[string]bool
	ReadMarkers             map[string]api.SessionReadMarker
	LatestNotifications     map[string]api.EventNotification
	UnreadSessions          map[string]bool
	ActiveSessionKey        string

	// Transcript & live execution state (all keyed by session scope key)
	Messages             map[string][]api.Message
	MessageNextCursor    map[string]string
	MessagesLoading      map[string]bool
	MessagesLoaded       map[string]bool
	SessionLastMessageAt map[string]string
	StreamingMessageIDs  map[string]map[string]bool
	ProcessSteps         map[string][]ProcessStep
	Commands             map[string][]api.Command
	Tasks                map[string][]api.Task
	Approvals            map[string]api.Approval
	UsageBySession       map[string]api.SessionUsage

	// Navigation & plugin registry state (M2)
	ActiveRoute      Route
	ActiveSubTab     string
	ActivePluginPage ActivePluginPage
	EnabledPlugins   map[string]bool
	PluginCatalog    []api.PluginSummary
	Integrations     []api.IntegrationItem

	// UI feature state
	Sidebar              SidebarState
	Composer             ComposerState
	ComposerDrafts       map[string]ComposerDraft
	LastActiveSessionKey string
	CollabStageCollapsed bool
	Live2DSkins          map[string]string
	Live2DPaused         bool
	Drafts               *DraftShelfManager
	Picker               *PickerState
	Sidecar              SidecarState
	SidecarBySession     map[string]SidecarState
	Lightbox             LightboxState
	Noosphere            NoosphereState
	PendingInboxCount    int
	MeetingRecording     bool
	GroupsBusy           bool
	Toasts               []Toast
	Dark                 bool
	PerfHUDVisible       bool

	// Internal event deduplication & transcript LRU eviction state
	seenEventOrder []string
	seenEventSet   map[string]struct{}
	messageCatchUp map[string]map[string]string
	messageLRU     []string
	sidecarScope   string
}

const maxInMemoryMessageSessions = 16

func touchMessageLRULocked(st *State, key string) {
	if key == "" {
		return
	}
	for i, k := range st.messageLRU {
		if k == key {
			if i == len(st.messageLRU)-1 {
				return
			}
			copy(st.messageLRU[i:], st.messageLRU[i+1:])
			st.messageLRU[len(st.messageLRU)-1] = key
			return
		}
	}
	st.messageLRU = append(st.messageLRU, key)
}

func evictOldMessagesLocked(st *State, keepKey string) {
	if len(st.Messages) <= maxInMemoryMessageSessions {
		return
	}
	remaining := st.messageLRU[:0]
	for _, k := range st.messageLRU {
		if len(st.Messages) <= maxInMemoryMessageSessions {
			remaining = append(remaining, k)
			continue
		}
		if k == keepKey || k == st.ActiveSessionKey {
			remaining = append(remaining, k)
			continue
		}
		if sess, ok := st.Sessions[k]; ok && (sess.Status == "running" || sess.Status == "waiting_approval") {
			remaining = append(remaining, k)
			continue
		}
		delete(st.Messages, k)
		delete(st.MessageNextCursor, k)
		delete(st.MessagesLoaded, k)
		delete(st.MessagesLoading, k)
		delete(st.ProcessSteps, k)
		delete(st.StreamingMessageIDs, k)
	}
	st.messageLRU = remaining
}

// Store provides thread-safe access to State with monotonic versioning and
// subscriber notifications (designed to trigger MyGo win.Invalidate()).
type Store struct {
	mu                    sync.RWMutex
	version               uint64
	state                 State
	nextSubID             uint64
	listeners             map[uint64]func()
	toastSeq              atomic.Uint64
	webAIAskSeq           atomic.Uint64
	uiPrefsEnabled        atomic.Bool
	composerDraftsEnabled atomic.Bool
	draftSaveMu           sync.Mutex
	draftSaveTimer        *time.Timer
	draftSaveDirty        bool
	draftUnloadUnreg      func()
	messageCacheEnabled   atomic.Bool
	msgCacheMu            sync.Mutex
	diskMessageCache      map[string]CachedSessionMessages
	msgCacheSaveTimer     *time.Timer
	msgCacheDirty         bool
	activeSessionDrag     atomic.Pointer[SessionDragPayload]
	nowFunc               func() time.Time
	signals               signalBridge
}

// NewStore creates an initialized Store with sensible Braun workbench defaults.
func NewStore() *Store {
	return &Store{
		listeners: make(map[uint64]func()),
		nowFunc:   time.Now,
		signals: signalBridge{
			activeRoute: RouteChat,
		},
		state: State{
			Agents:                  make(map[string]api.Agent),
			BotGroups:               make(map[string]api.BotGroup),
			BotGroupCoordination:    make(map[string]string),
			BotGroupMessages:        make(map[string][]api.BotGroupMessage),
			PinnedProjects:          make(map[string]bool),
			ProjectAppearances:      make(map[string]api.ProjectAppearance),
			OfficeProjectKeys:       make(map[string]bool),
			OfficeProjectWorkspaces: make(map[string]bool),
			Sessions:                make(map[string]api.Session),
			SessionPins:             make(map[string]bool),
			ReadMarkers:             make(map[string]api.SessionReadMarker),
			LatestNotifications:     make(map[string]api.EventNotification),
			UnreadSessions:          make(map[string]bool),
			Messages:                make(map[string][]api.Message),
			MessageNextCursor:       make(map[string]string),
			MessagesLoading:         make(map[string]bool),
			MessagesLoaded:          make(map[string]bool),
			SessionLastMessageAt:    make(map[string]string),
			StreamingMessageIDs:     make(map[string]map[string]bool),
			ProcessSteps:            make(map[string][]ProcessStep),
			Commands:                make(map[string][]api.Command),
			Tasks:                   make(map[string][]api.Task),
			Approvals:               make(map[string]api.Approval),
			UsageBySession:          make(map[string]api.SessionUsage),
			Sidebar: SidebarState{
				Filter:            FilterAll,
				CollapsedProjects: make(map[string]bool),
				Width:             theme.SidebarWidth,
			},
			Composer: ComposerState{
				ApprovalMode: "auto",
				ModelQuotas:  make(map[string]api.QuotaSummary),
			},
			ComposerDrafts: make(map[string]ComposerDraft),
			Live2DSkins:    make(map[string]string),
			Drafts:         NewDraftShelfManager(),
			Picker:         NewPickerState(),
			Sidecar: SidecarState{
				Tab:   SidecarWelcome,
				Width: theme.SidecarDefaultWidth,
			},
			SidecarBySession: make(map[string]SidecarState),
			Lightbox: LightboxState{
				Zoom: 1.0,
			},
			Noosphere: NoosphereState{
				ActiveView:      "chat",
				ArchivedHistory: make(map[string][]NoospherePriorSegment),
			},
			ActiveRoute:    RouteChat,
			EnabledPlugins: make(map[string]bool),
			seenEventSet:   make(map[string]struct{}),
			messageCatchUp: make(map[string]map[string]string),
			sidecarScope:   sidecarHomeScopeKey,
		},
	}
}

// Version returns the monotonically increasing state mutation counter.
func (s *Store) Version() uint64 {
	s.mu.RLock()
	v := s.version
	s.mu.RUnlock()
	return v
}

// Subscribe registers fn to be invoked whenever Store mutates.
// Listeners are invoked outside the Store lock, so calling win.Invalidate() or
// reading Store inside fn never deadlocks. Returns an unsubscribe function.
func (s *Store) Subscribe(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.listeners[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.listeners, id)
		s.mu.Unlock()
	}
}

func (s *Store) notifyDomainsLocked(domains SignalDomain) ([]func(), []*ui.Context) {
	s.version++
	toPost := s.signals.bump(
		domains,
		s.version,
		s.state.Dark,
		s.state.ActiveSessionKey,
		s.state.ActiveRoute,
		s.state.Connected,
	)
	if len(s.listeners) == 0 {
		return nil, toPost
	}
	cbs := make([]func(), 0, len(s.listeners))
	for _, fn := range s.listeners {
		cbs = append(cbs, fn)
	}
	return cbs, toPost
}

func fireListeners(cbs []func()) {
	for _, fn := range cbs {
		fn()
	}
}

// Read executes fn under a shared read lock. Do not mutate State inside fn.
func (s *Store) Read(fn func(st *State)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(&s.state)
}

// Update executes fn under an exclusive write lock, automatically syncs session-scoped
// composer drafts and per-session Sidecar state, increments Version, bumps affected
// domain signals (conservatively including map/pointer-backed domains so in-place map
// mutations never miss a notification), and notifies subscribers.
func (s *Store) Update(fn func(st *State)) {
	s.updateWithDomains(DomainMutableMaps, fn)
}

// UpdateDomains behaves like Update but limits domain signal bumps to explicitDomains
// unioned with any detected scalar/value diffs (Dark, ActiveSessionKey, Route, Sidecar,
// Composer, Toasts, Overlay, Connection, MeetingRecording, Collab flags).
func (s *Store) UpdateDomains(explicitDomains SignalDomain, fn func(st *State)) {
	s.updateWithDomains(explicitDomains, fn)
}

func (s *Store) updateWithDomains(explicitDomains SignalDomain, fn func(st *State)) {
	s.mu.Lock()
	prevExact := captureExactStateDigest(&s.state)
	prevKey := s.state.ActiveSessionKey
	prevSidecarScope := s.state.sidecarScope
	if prevSidecarScope == "" {
		prevSidecarScope = sidecarScopeKeyFor(prevKey)
	}
	prevSidecar := s.state.Sidecar
	prevInput := s.state.Composer.Input
	prevAttSig := composerAttachmentsSignature(s.state.Composer.Attachments)
	prevRefSig := composerSessionRefsSignature(s.state.Composer.SessionRefs)

	fn(&s.state)

	newKey := s.state.ActiveSessionKey
	sidecarMutated := sidecarStateHeaderChanged(prevSidecar, s.state.Sidecar)
	syncSidecarSessionLocked(&s.state, prevSidecarScope, prevSidecar, sidecarMutated)

	curInput := s.state.Composer.Input
	curAttSig := composerAttachmentsSignature(s.state.Composer.Attachments)
	curRefSig := composerSessionRefsSignature(s.state.Composer.SessionRefs)
	composerMutated := curInput != prevInput || curAttSig != prevAttSig || curRefSig != prevRefSig

	var needDraftSave bool
	var immediateDraftSave bool

	if newKey != prevKey {
		if !composerMutated {
			prevAtts := cloneAttachments(s.state.Composer.Attachments)
			prevRefs := cloneSessionRefs(s.state.Composer.SessionRefs)
			if prevKey != "" {
				if prevInput == "" && len(prevAtts) == 0 && len(prevRefs) == 0 {
					if _, existed := s.state.ComposerDrafts[prevKey]; existed {
						delete(s.state.ComposerDrafts, prevKey)
						needDraftSave = true
						immediateDraftSave = true
					}
				} else {
					if s.state.ComposerDrafts == nil {
						s.state.ComposerDrafts = make(map[string]ComposerDraft)
					}
					s.state.ComposerDrafts[prevKey] = ComposerDraft{
						Text:        prevInput,
						Attachments: prevAtts,
						SessionRefs: prevRefs,
						UpdatedAt:   s.nowFunc(),
					}
					needDraftSave = true
					immediateDraftSave = true
				}
			}

			if newKey != "" {
				if prevKey == "" && (prevInput != "" || len(prevAtts) > 0 || len(prevRefs) > 0) {
					if s.state.ComposerDrafts == nil {
						s.state.ComposerDrafts = make(map[string]ComposerDraft)
					}
					s.state.ComposerDrafts[newKey] = ComposerDraft{
						Text:        prevInput,
						Attachments: prevAtts,
						SessionRefs: prevRefs,
						UpdatedAt:   s.nowFunc(),
					}
					needDraftSave = true
					immediateDraftSave = true
				} else if draft, ok := s.state.ComposerDrafts[newKey]; ok && (draft.Text != "" || len(draft.Attachments) > 0 || len(draft.SessionRefs) > 0) {
					s.state.Composer.Input = draft.Text
					s.state.Composer.Attachments = cloneAttachments(draft.Attachments)
					s.state.Composer.SessionRefs = cloneSessionRefs(draft.SessionRefs)
				} else if prevKey != "" {
					s.state.Composer.Input = ""
					s.state.Composer.Attachments = nil
					s.state.Composer.SessionRefs = nil
				}
			} else if prevKey != "" {
				s.state.Composer.Input = ""
				s.state.Composer.Attachments = nil
				s.state.Composer.SessionRefs = nil
			}
		} else if newKey != "" {
			if curInput == "" && len(s.state.Composer.Attachments) == 0 && len(s.state.Composer.SessionRefs) == 0 {
				if _, existed := s.state.ComposerDrafts[newKey]; existed {
					delete(s.state.ComposerDrafts, newKey)
					needDraftSave = true
					immediateDraftSave = true
				}
			} else {
				if s.state.ComposerDrafts == nil {
					s.state.ComposerDrafts = make(map[string]ComposerDraft)
				}
				s.state.ComposerDrafts[newKey] = ComposerDraft{
					Text:        curInput,
					Attachments: cloneAttachments(s.state.Composer.Attachments),
					SessionRefs: cloneSessionRefs(s.state.Composer.SessionRefs),
					UpdatedAt:   s.nowFunc(),
				}
				needDraftSave = true
				immediateDraftSave = true
			}
		}
	} else if composerMutated && newKey != "" {
		if curInput == "" && len(s.state.Composer.Attachments) == 0 && len(s.state.Composer.SessionRefs) == 0 {
			delete(s.state.ComposerDrafts, newKey)
			needDraftSave = true
			immediateDraftSave = true
		} else {
			if s.state.ComposerDrafts == nil {
				s.state.ComposerDrafts = make(map[string]ComposerDraft)
			}
			s.state.ComposerDrafts[newKey] = ComposerDraft{
				Text:        curInput,
				Attachments: cloneAttachments(s.state.Composer.Attachments),
				SessionRefs: cloneSessionRefs(s.state.Composer.SessionRefs),
				UpdatedAt:   s.nowFunc(),
			}
			needDraftSave = true
			immediateDraftSave = (curInput == "" && len(s.state.Composer.Attachments) == 0 && len(s.state.Composer.SessionRefs) == 0) || curAttSig != prevAttSig || curRefSig != prevRefSig
		}
	}

	curExact := captureExactStateDigest(&s.state)
	domains := explicitDomains | diffExactStateDomains(prevExact, curExact, sidecarMutated, composerMutated)
	cbs, toPost := s.notifyDomainsLocked(domains)
	s.mu.Unlock()
	if needDraftSave {
		s.scheduleComposerDraftSave(immediateDraftSave)
	}
	scheduleSignalFlushes(s, toPost)
	fireListeners(cbs)
}

// ActiveSession returns the currently selected session, if any.
func (s *Store) ActiveSession() (api.Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.state.Sessions[s.state.ActiveSessionKey]
	return sess, ok
}

// ActiveSessionID returns the active session's ID (or "" if none selected).
func (s *Store) ActiveSessionID() string {
	if sess, ok := s.ActiveSession(); ok {
		return sess.ID
	}
	return ""
}

// ActiveAgentID returns the active session's agent ID (or "" if none selected).
func (s *Store) ActiveAgentID() string {
	if sess, ok := s.ActiveSession(); ok {
		return sess.AgentID
	}
	return ""
}

// SetActiveSession selects a session, clears its unread indicator, syncs composer selection fields,
// and remembers LastActiveSessionKey in persisted UIPrefs.
func (s *Store) SetActiveSession(agentID, sessionID string) {
	key := api.ScopeKey(agentID, sessionID)
	validKey := strings.TrimSpace(agentID) != "" && strings.TrimSpace(sessionID) != "" && key != ""
	var lastSessionChanged bool
	s.updateWithDomains(DomainActiveSession|DomainSessions|DomainSidebar|DomainSidecar|DomainComposer|DomainDrafts|DomainNoosphere, func(st *State) {
		prevKey := st.ActiveSessionKey
		st.ActiveSessionKey = key
		if validKey && st.LastActiveSessionKey != key {
			st.LastActiveSessionKey = key
			lastSessionChanged = true
		}
		st.Noosphere.ChatHomeActive = false
		st.Noosphere.ChatHomeSelfInbox = false
		delete(st.UnreadSessions, key)
		if validKey {
			if n, ok := st.LatestNotifications[key]; ok {
				if st.ReadMarkers == nil {
					st.ReadMarkers = make(map[string]api.SessionReadMarker)
				}
				cur := st.Cursor
				if n.Cursor > cur {
					cur = n.Cursor
				}
				nKey := strings.TrimSpace(n.Key)
				if nKey == "" {
					nKey = key
				}
				st.ReadMarkers[key] = api.SessionReadMarker{NoticeKey: nKey, Cursor: cur}
			}
		}
		switchedSession := prevKey != "" && key != prevKey
		if switchedSession {
			// Clear previous session's model/effort/readonly/approval state so nothing leaks across sessions.
			st.Composer.SelectedProvider = ""
			st.Composer.SelectedModel = ""
			st.Composer.SelectedEffort = ""
			st.Composer.ModelChoices = nil
			st.Composer.ModelGroups = nil
			st.Composer.SupportedEfforts = nil
			st.Composer.ReasoningReadOnly = false
			st.Composer.ModelReadOnly = false
			st.Composer.SessionModelReadOnly = false
			st.Composer.ModelDeferred = false
			st.Composer.ModelReadOnlyDetail = ""
			st.Composer.ApprovalMode = ""
			st.Composer.WorktreePath = ""
			st.Composer.WorktreeBranch = ""
		}
		if sess, ok := st.Sessions[key]; ok {
			if sess.SelectedModelProvider != "" || switchedSession {
				st.Composer.SelectedProvider = sess.SelectedModelProvider
			}
			if sess.SelectedModel != "" || switchedSession {
				st.Composer.SelectedModel = sess.SelectedModel
			}
			if sess.SelectedReasoningEffort != "" || switchedSession {
				st.Composer.SelectedEffort = sess.SelectedReasoningEffort
			}
			st.Composer.ApprovalMode = sess.SelectedApprovalMode
			st.Composer.WorktreePath = sess.Workspace
			st.Composer.WorktreeBranch = sess.WorktreeBranch
		}
	})
	if lastSessionChanged && s.uiPrefsEnabled.Load() {
		_ = s.SaveUIPrefs()
	}
}

// SetMessagesLoading marks whether a session's initial transcript page is currently in flight.
func (s *Store) SetMessagesLoading(agentID, sessionID string, loading bool) {
	key := api.ScopeKey(agentID, sessionID)
	s.updateWithDomains(DomainMessages, func(st *State) {
		if st.MessagesLoading == nil {
			st.MessagesLoading = make(map[string]bool)
		}
		if loading {
			st.MessagesLoading[key] = true
		} else {
			delete(st.MessagesLoading, key)
		}
	})
}

// SetMessages replaces the cached message list for a session and rebuilds its process steps.
func (s *Store) SetMessages(agentID, sessionID string, msgs []api.Message, nextCursor string) {
	key := api.ScopeKey(agentID, sessionID)
	cp := make([]api.Message, len(msgs))
	copy(cp, msgs)
	s.updateWithDomains(DomainMessages|DomainTasks|DomainSessions|DomainSidebar, func(st *State) {
		// Preserve fresh in-flight optimistic user bubbles not yet present in the
		// fetched native transcript so background refreshes never briefly hide a
		// just-sent user message.
		if prev := st.Messages[key]; len(prev) > 0 {
			now := time.Now()
			for _, old := range prev {
				if !strings.HasPrefix(old.ID, "optimistic-") || old.Role != "user" {
					continue
				}
				if old.CreatedAt != "" {
					if ts, ok := parseEventTime(old.CreatedAt); ok && now.Sub(ts) > 30*time.Second {
						continue
					}
				}
				matched := false
				oldText := strings.TrimSpace(old.EffectiveText())
				for _, m := range cp {
					if m.Role != "user" || strings.HasPrefix(m.ID, "optimistic-") {
						continue
					}
					if (old.CommandID != "" && m.CommandID == old.CommandID) ||
						(oldText != "" && strings.TrimSpace(m.EffectiveText()) == oldText) ||
						(oldText == "" && len(old.Attachments) > 0 && len(m.Attachments) > 0) {
						matched = true
						break
					}
				}
				if !matched {
					cp = append(cp, old)
				}
			}
		}
		st.Messages[key] = cp
		st.MessageNextCursor[key] = nextCursor
		if st.MessagesLoading != nil {
			delete(st.MessagesLoading, key)
		}
		if st.MessagesLoaded == nil {
			st.MessagesLoaded = make(map[string]bool)
		}
		st.MessagesLoaded[key] = true
		if latestAt, ok := latestMessageTime(cp); ok {
			if st.SessionLastMessageAt == nil {
				st.SessionLastMessageAt = make(map[string]string)
			}
			st.SessionLastMessageAt[key] = latestAt
		}
		st.ProcessSteps[key] = deriveProcessSteps(cp, st.Tasks[key])
		for _, m := range cp {
			if m.Role == "user" && !strings.HasPrefix(m.ID, "optimistic-") {
				reconcileQueuedCommandsForUserMessageLocked(st, key, m)
			}
		}
		if sess, ok := st.Sessions[key]; !ok || sess.Status != "running" {
			delete(st.StreamingMessageIDs, key)
		}
		touchMessageLRULocked(st, key)
		evictOldMessagesLocked(st, key)
	})
	s.recordMessageCache(key, cp, nextCursor)
}

// SetCommands replaces the cached command list for a session.
func (s *Store) SetCommands(agentID, sessionID string, cmds []api.Command) {
	key := api.ScopeKey(agentID, sessionID)
	s.updateWithDomains(DomainMessages|DomainTasks, func(st *State) {
		cp := make([]api.Command, len(cmds))
		copy(cp, cmds)
		st.Commands[key] = cp
	})
}

// UpsertCommand inserts or updates a single command for its session,
// enforcing monotonic state progression so delayed queued responses never
// regress an already-dispatched or completed command back to "queued".
func (s *Store) UpsertCommand(cmd api.Command) {
	if cmd.ID == "" || cmd.AgentID == "" || cmd.SessionID == "" {
		return
	}
	key := api.ScopeKey(cmd.AgentID, cmd.SessionID)
	s.updateWithDomains(DomainMessages|DomainTasks, func(st *State) {
		next, _ := upsertCommandInSlice(st.Commands[key], cmd)
		st.Commands[key] = next
	})
}

// RemoveCommand deletes a command by ID from its session queue.
func (s *Store) RemoveCommand(agentID, sessionID, commandID string) {
	key := api.ScopeKey(agentID, sessionID)
	s.updateWithDomains(DomainMessages|DomainTasks, func(st *State) {
		list := st.Commands[key]
		if len(list) == 0 {
			return
		}
		next := make([]api.Command, 0, len(list))
		for _, c := range list {
			if c.ID != commandID {
				next = append(next, c)
			}
		}
		st.Commands[key] = next
	})
}

// IsArchivedRailSession reports whether sess is an archived user session (excluding ephemeral/smoke/scheduled).
func IsArchivedRailSession(sess api.Session) bool {
	if !sess.Archived {
		return false
	}
	cp := sess
	cp.Archived = false
	return !IsHiddenRailSession(cp)
}

// IsHiddenRailSession matches Web's sessionRailModel.isHiddenRailSession / isEphemeralSession:
// hides archived, ephemeral subagent (@research/@self/@monitor), smoke test, and scheduled sessions.
func IsHiddenRailSession(sess api.Session) bool {
	if sess.Archived || sess.Ephemeral {
		return true
	}
	title := strings.TrimSpace(sess.Title)
	if title == "[侧边聊天]" {
		return true
	}
	nk := strings.ToLower(strings.TrimSpace(sess.NativeKind))
	if nk == "smoke" || nk == "schedule" || strings.HasPrefix(nk, "scheduled") {
		return true
	}
	lowerTitle := strings.ToLower(title)
	if strings.Contains(lowerTitle, "native connector smoke") ||
		strings.Contains(title, "冒烟测试") ||
		strings.Contains(title, "每晚整理") ||
		strings.Contains(title, "OV 记忆") ||
		strings.HasPrefix(title, "补发柳如烟") {
		return true
	}
	return false
}

// SetSessionModels updates the available models and recomputes Antigravity ModelGroups.
func (s *Store) SetSessionModels(choices []api.ModelChoice, binding *api.SessionModelBinding) {
	s.updateWithDomains(DomainComposer|DomainDrafts, func(st *State) {
		st.Composer.ModelChoices = append([]api.ModelChoice(nil), choices...)
		st.Composer.ModelGroups = GroupModels(choices, st.Composer.ModelQuotas)
		if binding != nil {
			if binding.Provider != "" {
				st.Composer.SelectedProvider = binding.Provider
			}
			if binding.Model != "" {
				st.Composer.SelectedModel = binding.Model
			}
			if eff := binding.EffectiveEffort(); eff != "" {
				st.Composer.SelectedEffort = NormalizeEffort(eff)
			}
			st.Composer.SupportedEfforts = append([]string(nil), binding.SupportedEfforts...)
			st.Composer.ReasoningReadOnly = binding.ReasoningReadOnly
			st.Composer.ModelReadOnly = binding.ModelReadOnly
			st.Composer.SessionModelReadOnly = binding.ReadOnly
			st.Composer.ModelDeferred = binding.Deferred
			st.Composer.ModelReadOnlyDetail = strings.TrimSpace(binding.Detail)
		}
	})
}

// RestoreSessionComposerDraft persists a rolled-back composer draft for a target session
// (either into the active Composer if still active, or into ComposerDrafts[sessionKey]
// with durable persistence scheduled immediately so cross-session failures never lose text).
func (s *Store) RestoreSessionComposerDraft(sessionKey, text string, atts []ComposerAttachment, refs []ComposerSessionRef) {
	if s == nil || strings.TrimSpace(sessionKey) == "" {
		return
	}
	var persistOffSession bool
	s.updateWithDomains(DomainComposer|DomainDrafts, func(st *State) {
		if st.ActiveSessionKey == sessionKey {
			if st.Composer.Input == "" {
				st.Composer.Input = text
			}
			if len(st.Composer.Attachments) == 0 && len(atts) > 0 {
				st.Composer.Attachments = cloneAttachments(atts)
			}
			if len(st.Composer.SessionRefs) == 0 && len(refs) > 0 {
				st.Composer.SessionRefs = cloneSessionRefs(refs)
			}
			return
		}
		if st.ComposerDrafts == nil {
			st.ComposerDrafts = make(map[string]ComposerDraft)
		}
		existing := st.ComposerDrafts[sessionKey]
		if existing.Text == "" {
			existing.Text = text
		}
		if len(existing.Attachments) == 0 && len(atts) > 0 {
			existing.Attachments = cloneAttachments(atts)
		}
		if len(existing.SessionRefs) == 0 && len(refs) > 0 {
			existing.SessionRefs = cloneSessionRefs(refs)
		}
		existing.UpdatedAt = s.nowFunc()
		st.ComposerDrafts[sessionKey] = existing
		persistOffSession = true
	})
	if persistOffSession {
		s.scheduleComposerDraftSave(true)
	}
}

// SetModelQuota updates the quota summary for a model route and refreshes ModelGroups.
func (s *Store) SetModelQuota(modelRoute string, summary api.QuotaSummary) {
	s.updateWithDomains(DomainComposer|DomainDrafts, func(st *State) {
		if st.Composer.ModelQuotas == nil {
			st.Composer.ModelQuotas = make(map[string]api.QuotaSummary)
		}
		st.Composer.ModelQuotas[modelRoute] = summary
		if len(st.Composer.ModelChoices) > 0 {
			st.Composer.ModelGroups = GroupModels(st.Composer.ModelChoices, st.Composer.ModelQuotas)
		}
	})
}

// FilteredSessions returns non-archived sessions matching the current Sidebar filters,
// sorted with pinned sessions first and then by UpdatedAt descending.
func (s *Store) FilteredSessions(now time.Time) []api.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return filterSessionsLocked(&s.state, now)
}

func filterSessionsLocked(st *State, now time.Time) []api.Session {
	if now.IsZero() {
		now = time.Now()
	}
	search := strings.ToLower(strings.TrimSpace(st.Sidebar.Search))
	connFilter := strings.TrimSpace(st.Sidebar.ConnectionFilter)
	agentFilter := strings.TrimSpace(st.Sidebar.AgentFilter)
	cutoff24h := now.Add(-24 * time.Hour)

	out := make([]api.Session, 0, len(st.Sessions))
	for key, sess := range st.Sessions {
		if st.Sidebar.Filter == FilterArchived {
			if !IsArchivedRailSession(sess) {
				continue
			}
		} else if IsHiddenRailSession(sess) {
			continue
		}
		if connFilter != "" && connFilter != "all" {
			sessConn := sess.ConnectionID
			if sessConn == "" {
				sessConn = "local"
			}
			if sessConn != connFilter {
				continue
			}
		}
		if agentFilter != "" && agentFilter != "all" {
			ag := st.Agents[sess.AgentID]
			if sess.AgentID != agentFilter && !strings.EqualFold(ag.Kind, agentFilter) {
				continue
			}
		}
		switch st.Sidebar.Filter {
		case FilterRunning:
			if sess.Status != "running" && sess.Status != "waiting_approval" {
				continue
			}
		case FilterUnread:
			if !st.UnreadSessions[key] {
				continue
			}
		case FilterPinned:
			if !st.SessionPins[key] {
				continue
			}
		case Filter24h:
			ts, ok := ParseSessionTime(st.SessionActivityTime(sess))
			if !ok || ts.Before(cutoff24h) {
				continue
			}
		}
		if search != "" {
			hay := strings.ToLower(sess.Title + " " + sess.ProjectName + " " + sess.Workspace + " " + sess.ID)
			if !strings.Contains(hay, search) {
				continue
			}
		}
		out = append(out, sess)
	}
	sort.Slice(out, func(i, j int) bool {
		pi := st.SessionPins[out[i].Key()]
		pj := st.SessionPins[out[j].Key()]
		if pi != pj {
			return pi
		}
		if cmp := CompareSessionTime(st.SessionActivityTime(out[i]), st.SessionActivityTime(out[j])); cmp != 0 {
			return cmp > 0
		}
		return out[i].ID < out[j].ID
	})
	return out
}

const canonicalSessionTimeLayout = "2006-01-02T15:04:05.000Z"

// ParseSessionTime parses an RFC3339 or SQLite session/message timestamp into UTC.
// Returns (zero, false) for empty, unparseable, or epoch-placeholder (year <= 1970) values.
func ParseSessionTime(raw string) (time.Time, bool) {
	ts, ok := parseEventTime(raw)
	if !ok || ts.Year() <= 1970 {
		return time.Time{}, false
	}
	return ts.UTC(), true
}

func formatCanonicalSessionTime(ts time.Time) string {
	return ts.UTC().Format(canonicalSessionTimeLayout)
}

func latestMessageTime(msgs []api.Message) (string, bool) {
	var latest time.Time
	for _, m := range msgs {
		for _, cand := range []string{m.CompletedAt, m.CreatedAt} {
			if ts, ok := ParseSessionTime(cand); ok && ts.After(latest) {
				latest = ts
			}
		}
	}
	if latest.IsZero() {
		return "", false
	}
	return formatCanonicalSessionTime(latest), true
}

// CompareSessionTime compares two session timestamps chronologically (-1 if a < b, 0 if equal, +1 if a > b).
func CompareSessionTime(a, b string) int {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == b {
		return 0
	}
	ta, okA := ParseSessionTime(a)
	tb, okB := ParseSessionTime(b)
	switch {
	case okA && okB:
		if ta.Before(tb) {
			return -1
		}
		if ta.After(tb) {
			return 1
		}
		return 0
	case okA:
		return 1
	case okB:
		return -1
	default:
		if a < b {
			return -1
		}
		return 1
	}
}

// SessionActivityTime returns the canonical timestamp to display and sort by for sess:
//   - Prefers the session's latest real message timestamp (st.SessionLastMessageAt[key]) when known.
//   - While the session is actively running or waiting_approval, uses the newer of latest message
//     time and sess.UpdatedAt so live turns surface immediately.
//   - Falls back cleanly to sess.UpdatedAt, then sess.CreatedAt, when no message timestamps exist yet.
func (st *State) SessionActivityTime(sess api.Session) string {
	key := sess.Key()
	msgAt := ""
	if st != nil && st.SessionLastMessageAt != nil && key != "" {
		msgAt = strings.TrimSpace(st.SessionLastMessageAt[key])
	}
	fallback := strings.TrimSpace(sess.UpdatedAt)
	if fallback == "" {
		fallback = strings.TrimSpace(sess.CreatedAt)
	}
	if msgAt == "" {
		return fallback
	}
	if sess.Status == "running" || sess.Status == "waiting_approval" {
		if CompareSessionTime(fallback, msgAt) > 0 {
			return fallback
		}
	}
	return msgAt
}

// SetIntegrations replaces the cached external sidebar integrations list,
// preserving API order while sorting stably by explicit Order when specified.
func (s *Store) SetIntegrations(items []api.IntegrationItem) {
	cp := make([]api.IntegrationItem, len(items))
	copy(cp, items)
	sort.SliceStable(cp, func(i, j int) bool {
		return cp[i].Order < cp[j].Order
	})
	s.updateWithDomains(DomainPlugins|DomainSidebar, func(st *State) {
		st.Integrations = cp
	})
}

// BotGroupHasActiveTask reports whether a BotGroup currently has an active speaker or running member task
// (matching frontend/src/domain/groupActivity.ts and collab.Page.HasActiveGroupTask).
func BotGroupHasActiveTask(g api.BotGroup) bool {
	if g.ActiveSpeaker != nil && strings.TrimSpace(*g.ActiveSpeaker) != "" {
		return true
	}
	for _, sp := range g.ActiveSpeakers {
		if strings.TrimSpace(sp) != "" {
			return true
		}
	}
	for _, ms := range g.MemberStates {
		st := strings.ToLower(strings.TrimSpace(ms.Status))
		if st == "running" || st == "deciding" || st == "thinking" || st == "waiting_approval" {
			return true
		}
	}
	return false
}

// BotGroupIsActive reports whether g is actively running or deciding according to either
// its BotGroup fields or live bot_group.upsert coordination status tracked in st.
func BotGroupIsActive(st *State, g api.BotGroup) bool {
	if BotGroupHasActiveTask(g) {
		return true
	}
	if st != nil && st.BotGroupCoordination != nil {
		coord := strings.ToLower(strings.TrimSpace(st.BotGroupCoordination[g.ID]))
		if coord == "running" || coord == "deciding" {
			return true
		}
	}
	return false
}

func recomputeGroupsBusyLocked(st *State) {
	if st == nil {
		return
	}
	busy := false
	for _, g := range st.BotGroups {
		if BotGroupIsActive(st, g) {
			busy = true
			break
		}
	}
	st.GroupsBusy = busy
}

// SetBotGroups replaces the cached BotGroups map from GET /api/v1/bot-groups and syncs GroupsBusy.
func (s *Store) SetBotGroups(groups []api.BotGroup) {
	s.updateWithDomains(DomainCollab|DomainSidebar, func(st *State) {
		next := make(map[string]api.BotGroup, len(groups))
		for _, g := range groups {
			if strings.TrimSpace(g.ID) != "" {
				next[g.ID] = g
			}
		}
		st.BotGroups = next
		if st.BotGroupCoordination != nil {
			for id := range st.BotGroupCoordination {
				if _, ok := next[id]; !ok {
					delete(st.BotGroupCoordination, id)
				}
			}
		}
		recomputeGroupsBusyLocked(st)
	})
}

// --- Floating Toast Queue (auto-expiring, zero layout shift) ---

// PushToast enqueues a floating toast message with auto-expiry (defaults to 3s).
// PushToast adds an auto-expiring floating toast targeted at the main workbench window.
func (s *Store) PushToast(message string, kind ToastKind, ttl time.Duration) string {
	return s.PushWindowToast(ToastWindowMain, message, kind, ttl)
}

// PushWindowToast adds an auto-expiring floating toast scoped to windowID ("main" or "settings"),
// deduplicating identical active messages in the same window so rapid or dual calls never stack.
func (s *Store) PushWindowToast(windowID, message string, kind ToastKind, ttl time.Duration) string {
	return s.PushWindowNavToast(windowID, message, kind, ttl, ToastTarget{})
}

// PushWindowNavToast adds an auto-expiring floating toast scoped to win ("main" or "settings")
// with an optional click-to-navigate ToastTarget.
func (s *Store) PushWindowNavToast(win ToastWindow, message string, kind ToastKind, ttl time.Duration, target ToastTarget) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return ""
	}
	windowID := NormalizeToastWindow(win)
	if kind == "" {
		kind = ToastInfo
	}
	if ttl <= 0 {
		ttl = 3 * time.Second
	}
	now := s.nowFunc()
	var id string
	s.updateWithDomains(DomainToasts, func(st *State) {
		for i := range st.Toasts {
			if NormalizeToastWindow(st.Toasts[i].Window) == windowID && st.Toasts[i].Message == message {
				st.Toasts[i].Kind = kind
				st.Toasts[i].CreatedAt = now
				st.Toasts[i].ExpiresAt = now.Add(ttl)
				st.Toasts[i].Paused = false
				st.Toasts[i].PausedRemaining = 0
				st.Toasts[i].Target = target
				id = st.Toasts[i].ID
				return
			}
		}
		id = fmt.Sprintf("toast-%d", s.toastSeq.Add(1))
		st.Toasts = append(st.Toasts, Toast{
			ID:        id,
			Window:    windowID,
			Message:   message,
			Kind:      kind,
			CreatedAt: now,
			ExpiresAt: now.Add(ttl),
			Target:    target,
		})
		if len(st.Toasts) > 8 {
			st.Toasts = st.Toasts[len(st.Toasts)-8:]
		}
	})
	return id
}

// PauseWindowToasts freezes auto-expiry for all unpaused toasts scoped to win, storing each
// toast's remaining TTL relative to now. Returns how many toasts transitioned to paused.
func (s *Store) PauseWindowToasts(win ToastWindow, now time.Time) int {
	if now.IsZero() {
		now = s.nowFunc()
	}
	want := NormalizeToastWindow(win)
	changed := 0
	s.mu.Lock()
	for i := range s.state.Toasts {
		t := &s.state.Toasts[i]
		if NormalizeToastWindow(t.Window) != want || t.Paused || t.ExpiresAt.IsZero() {
			continue
		}
		rem := t.ExpiresAt.Sub(now)
		if rem < 0 {
			rem = 0
		}
		t.Paused = true
		t.PausedRemaining = rem
		changed++
	}
	if changed > 0 {
		cbs, toPost := s.notifyDomainsLocked(DomainToasts)
		s.mu.Unlock()
		scheduleSignalFlushes(s, toPost)
		fireListeners(cbs)
		return changed
	}
	s.mu.Unlock()
	return 0
}

// ResumeWindowToasts resumes auto-expiry for all paused toasts scoped to win, guaranteeing at least
// minRemaining duration from now (e.g. 1500ms grace period after hover/expand ends).
// Returns how many toasts transitioned back to active countdown.
func (s *Store) ResumeWindowToasts(win ToastWindow, now time.Time, minRemaining time.Duration) int {
	if now.IsZero() {
		now = s.nowFunc()
	}
	want := NormalizeToastWindow(win)
	changed := 0
	s.mu.Lock()
	for i := range s.state.Toasts {
		t := &s.state.Toasts[i]
		if NormalizeToastWindow(t.Window) != want || !t.Paused {
			continue
		}
		rem := t.PausedRemaining
		if rem < minRemaining {
			rem = minRemaining
		}
		t.Paused = false
		t.PausedRemaining = 0
		t.ExpiresAt = now.Add(rem)
		changed++
	}
	if changed > 0 {
		cbs, toPost := s.notifyDomainsLocked(DomainToasts)
		s.mu.Unlock()
		scheduleSignalFlushes(s, toPost)
		fireListeners(cbs)
		return changed
	}
	s.mu.Unlock()
	return 0
}

// NormalizeToastWindow maps empty window tags to ToastWindowMain.
func NormalizeToastWindow(windowID string) string {
	w := strings.ToLower(strings.TrimSpace(windowID))
	if w == "" {
		return ToastWindowMain
	}
	return w
}

// FilterToastsForWindow returns only the toasts scoped to windowID.
func FilterToastsForWindow(toasts []Toast, windowID string) []Toast {
	want := NormalizeToastWindow(windowID)
	var out []Toast
	for _, t := range toasts {
		if NormalizeToastWindow(t.Window) == want {
			out = append(out, t)
		}
	}
	return out
}

// DismissToast removes a specific toast by ID.
func (s *Store) DismissToast(id string) {
	s.updateWithDomains(DomainToasts, func(st *State) {
		next := st.Toasts[:0]
		for _, t := range st.Toasts {
			if t.ID != id {
				next = append(next, t)
			}
		}
		st.Toasts = next
	})
}

// PruneExpiredToasts removes all unpaused toasts whose ExpiresAt <= now. Returns how many were removed.
func (s *Store) PruneExpiredToasts(now time.Time) int {
	if now.IsZero() {
		now = s.nowFunc()
	}
	removed := 0
	s.mu.Lock()
	if len(s.state.Toasts) > 0 {
		next := make([]Toast, 0, len(s.state.Toasts))
		for _, t := range s.state.Toasts {
			if !t.Paused && !t.ExpiresAt.IsZero() && !now.Before(t.ExpiresAt) {
				removed++
				continue
			}
			next = append(next, t)
		}
		if removed > 0 {
			s.state.Toasts = next
			cbs, toPost := s.notifyDomainsLocked(DomainToasts)
			s.mu.Unlock()
			scheduleSignalFlushes(s, toPost)
			fireListeners(cbs)
			return removed
		}
	}
	s.mu.Unlock()
	return 0
}

// --- Theme, PerfHUD, Sidecar & Lightbox Helpers ---

// SetDark sets Light/Dark theme mode.
func (s *Store) SetDark(dark bool) {
	s.updateWithDomains(DomainTheme, func(st *State) {
		st.Dark = dark
	})
}

// ToggleTheme toggles between Braun Light and Dark modes.
func (s *Store) ToggleTheme() {
	s.updateWithDomains(DomainTheme, func(st *State) {
		st.Dark = !st.Dark
	})
}

// TogglePerfHUD toggles the PerfHUD overlay visibility.
func (s *Store) TogglePerfHUD() {
	s.updateWithDomains(DomainOverlay, func(st *State) {
		st.PerfHUDVisible = !st.PerfHUDVisible
	})
}

// OpenSidecar opens the right Sidecar panel on the requested tab (appending
// non-empty tabs into OpenTabs if not already present). Passing SidecarWelcome ("")
// opens the centered Welcome Launcher Menu.
func (s *Store) OpenSidecar(tab SidecarTab) {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Open = true
		if tab != SidecarWelcome {
			st.Sidecar.OpenTabs = ensureSidecarTab(st.Sidecar.OpenTabs, tab)
		}
		st.Sidecar.Tab = tab
	})
}

// OpenWebAI opens the Sidecar AI Web Desk tab (SidecarWebAI) and optionally queues
// a PendingWebAIAsk prompt handoff targeting one or more WebAI providers.
func (s *Store) OpenWebAI(providerID string, providerIDs []string, askText string) {
	if s == nil {
		return
	}
	trimmed := strings.TrimSpace(askText)
	if runes := []rune(trimmed); len(runes) > 12000 {
		trimmed = string(runes[:12000])
	}
	pid := strings.TrimSpace(providerID)
	var cleanIDs []string
	for _, id := range providerIDs {
		if c := strings.TrimSpace(id); c != "" {
			cleanIDs = append(cleanIDs, c)
		}
	}
	if pid == "" && len(cleanIDs) > 0 {
		pid = cleanIDs[0]
	}
	var pending *PendingWebAIAsk
	if trimmed != "" || pid != "" || len(cleanIDs) > 0 {
		pending = &PendingWebAIAsk{
			Seq:         s.webAIAskSeq.Add(1),
			Text:        trimmed,
			ProviderID:  pid,
			ProviderIDs: cleanIDs,
			CreatedAt:   s.nowFunc(),
		}
	}
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Open = true
		st.Sidecar.OpenTabs = ensureSidecarTab(st.Sidecar.OpenTabs, SidecarWebAI)
		st.Sidecar.Tab = SidecarWebAI
		if pending != nil {
			st.Sidecar.PendingWebAIAsk = pending
		}
	})
}

// ClearPendingWebAIAsk clears the active session's PendingWebAIAsk once consumed by Sidecar.
// When seq > 0, only clears if the queued ask matches seq so newer asks are never dropped.
func (s *Store) ClearPendingWebAIAsk(seq uint64) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainSidecar, func(st *State) {
		if st.Sidecar.PendingWebAIAsk == nil {
			return
		}
		if seq == 0 || st.Sidecar.PendingWebAIAsk.Seq == seq {
			st.Sidecar.PendingWebAIAsk = nil
		}
	})
}

// ShowSidecarWelcome opens Sidecar on the centered Welcome Launcher Menu while
// preserving any already-open tabs in the horizontal tab bar.
func (s *Store) ShowSidecarWelcome() {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Open = true
		st.Sidecar.Tab = SidecarWelcome
		st.Sidecar.Error = ""
	})
}

// CloseSidecar collapses the active session's right Sidecar panel while preserving
// its open tabs and selections for when the panel is reopened in that session.
func (s *Store) CloseSidecar() {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Open = false
	})
}

// SetSidecarTab selects a tab in the active session's Sidecar without changing Open
// (appending non-welcome tabs into OpenTabs if not already present).
func (s *Store) SetSidecarTab(tab SidecarTab) {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		if tab != SidecarWelcome {
			st.Sidecar.OpenTabs = ensureSidecarTab(st.Sidecar.OpenTabs, tab)
		}
		st.Sidecar.Tab = tab
		st.Sidecar.Error = ""
	})
}

// SidecarForSession returns a detached copy of the Sidecar state scoped to sessionKey
// (pass "" to inspect the empty/home scope).
func (s *Store) SidecarForSession(sessionKey string) (SidecarState, bool) {
	if s == nil {
		return SidecarState{}, false
	}
	scope := sidecarScopeKeyFor(sessionKey)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sidecarScopeKeyFor(s.state.ActiveSessionKey) == scope {
		return cloneSidecarState(s.state.Sidecar), true
	}
	saved, ok := s.state.SidecarBySession[scope]
	if !ok {
		return SidecarState{}, false
	}
	return cloneSidecarState(saved), true
}

const sidecarHomeScopeKey = "__home__"

func sidecarScopeKeyFor(activeSessionKey string) string {
	k := strings.TrimSpace(activeSessionKey)
	if k == "" || k == "::" {
		return sidecarHomeScopeKey
	}
	return k
}

func effectiveSidecarWidth(w float32) float32 {
	if w <= 0 {
		return theme.SidecarDefaultWidth
	}
	return w
}

func cloneFileTreeEntriesState(items []api.FileTreeEntry) []api.FileTreeEntry {
	if len(items) == 0 {
		return nil
	}
	out := make([]api.FileTreeEntry, len(items))
	for i, it := range items {
		out[i] = it
		if it.Children != nil {
			cp := cloneFileTreeEntriesState(*it.Children)
			out[i].Children = &cp
		}
	}
	return out
}

func cloneSidecarState(sc SidecarState) SidecarState {
	cp := sc
	if len(sc.OpenTabs) > 0 {
		cp.OpenTabs = append([]SidecarTab(nil), sc.OpenTabs...)
	} else {
		cp.OpenTabs = nil
	}
	if sc.FileTree.Parent != nil {
		p := *sc.FileTree.Parent
		cp.FileTree.Parent = &p
	}
	if len(sc.FileTree.Drives) > 0 {
		cp.FileTree.Drives = append([]string(nil), sc.FileTree.Drives...)
	} else {
		cp.FileTree.Drives = nil
	}
	cp.FileTree.Items = cloneFileTreeEntriesState(sc.FileTree.Items)
	if len(sc.GitStatus.Branches) > 0 {
		cp.GitStatus.Branches = append([]string(nil), sc.GitStatus.Branches...)
	} else {
		cp.GitStatus.Branches = nil
	}
	if len(sc.GitStatus.Files) > 0 {
		cp.GitStatus.Files = append([]api.GitFile(nil), sc.GitStatus.Files...)
	} else {
		cp.GitStatus.Files = nil
	}
	if len(sc.Worktrees) > 0 {
		cp.Worktrees = append([]api.GitWorktreeEntry(nil), sc.Worktrees...)
	} else {
		cp.Worktrees = nil
	}
	if len(sc.Blackboard) > 0 {
		cp.Blackboard = append([]api.BlackboardEntry(nil), sc.Blackboard...)
	} else {
		cp.Blackboard = nil
	}
	if sc.PendingWebAIAsk != nil {
		askCopy := *sc.PendingWebAIAsk
		if len(sc.PendingWebAIAsk.ProviderIDs) > 0 {
			askCopy.ProviderIDs = append([]string(nil), sc.PendingWebAIAsk.ProviderIDs...)
		}
		cp.PendingWebAIAsk = &askCopy
	}
	return cp
}

func sidecarHasSessionState(sc SidecarState) bool {
	return sc.Open ||
		sc.Tab != SidecarWelcome ||
		len(sc.OpenTabs) > 0 ||
		sc.SelectedFilePath != "" ||
		sc.SelectedFileContent != "" ||
		sc.SelectedDiffPath != "" ||
		sc.SelectedDiff != "" ||
		len(sc.FileTree.Items) > 0 ||
		sc.FileTree.Root != "" ||
		len(sc.GitStatus.Files) > 0 ||
		sc.GitStatus.EffectiveBranch() != "" ||
		sc.GitStatus.ChangedFiles > 0 ||
		len(sc.Worktrees) > 0 ||
		len(sc.Blackboard) > 0 ||
		sc.PendingWebAIAsk != nil ||
		sc.Error != ""
}

func sidecarOpenTabsChanged(a, b []SidecarTab) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return true
		}
	}
	return false
}

func sidecarStateHeaderChanged(prev, cur SidecarState) bool {
	if prev.Open != cur.Open ||
		prev.Tab != cur.Tab ||
		prev.Width != cur.Width ||
		prev.SelectedFilePath != cur.SelectedFilePath ||
		prev.SelectedFileContent != cur.SelectedFileContent ||
		prev.SelectedDiffPath != cur.SelectedDiffPath ||
		prev.SelectedDiff != cur.SelectedDiff ||
		prev.Loading != cur.Loading ||
		prev.Error != cur.Error ||
		sidecarOpenTabsChanged(prev.OpenTabs, cur.OpenTabs) {
		return true
	}
	if prev.FileTree.Root != cur.FileTree.Root ||
		prev.FileTree.Name != cur.FileTree.Name ||
		prev.FileTree.Truncated != cur.FileTree.Truncated ||
		prev.FileTree.Parent != cur.FileTree.Parent ||
		len(prev.FileTree.Items) != len(cur.FileTree.Items) ||
		(len(prev.FileTree.Items) > 0 && &prev.FileTree.Items[0] != &cur.FileTree.Items[0]) ||
		len(prev.FileTree.Drives) != len(cur.FileTree.Drives) ||
		(len(prev.FileTree.Drives) > 0 && &prev.FileTree.Drives[0] != &cur.FileTree.Drives[0]) {
		return true
	}
	if prev.GitStatus.Status != cur.GitStatus.Status ||
		prev.GitStatus.Workspace != cur.GitStatus.Workspace ||
		prev.GitStatus.CurrentBranch != cur.GitStatus.CurrentBranch ||
		prev.GitStatus.Branch != cur.GitStatus.Branch ||
		prev.GitStatus.Ahead != cur.GitStatus.Ahead ||
		prev.GitStatus.Behind != cur.GitStatus.Behind ||
		prev.GitStatus.ChangedFiles != cur.GitStatus.ChangedFiles ||
		prev.GitStatus.Insertions != cur.GitStatus.Insertions ||
		prev.GitStatus.Deletions != cur.GitStatus.Deletions ||
		prev.GitStatus.StagedCount != cur.GitStatus.StagedCount ||
		prev.GitStatus.UnstagedCount != cur.GitStatus.UnstagedCount ||
		prev.GitStatus.UntrackedCount != cur.GitStatus.UntrackedCount ||
		prev.GitStatus.Clean != cur.GitStatus.Clean ||
		len(prev.GitStatus.Files) != len(cur.GitStatus.Files) ||
		(len(prev.GitStatus.Files) > 0 && &prev.GitStatus.Files[0] != &cur.GitStatus.Files[0]) ||
		len(prev.GitStatus.Branches) != len(cur.GitStatus.Branches) ||
		(len(prev.GitStatus.Branches) > 0 && &prev.GitStatus.Branches[0] != &cur.GitStatus.Branches[0]) {
		return true
	}
	if len(prev.Worktrees) != len(cur.Worktrees) ||
		(len(prev.Worktrees) > 0 && &prev.Worktrees[0] != &cur.Worktrees[0]) {
		return true
	}
	if len(prev.Blackboard) != len(cur.Blackboard) ||
		(len(prev.Blackboard) > 0 && &prev.Blackboard[0] != &cur.Blackboard[0]) {
		return true
	}
	if prev.PendingWebAIAsk != cur.PendingWebAIAsk {
		if prev.PendingWebAIAsk == nil || cur.PendingWebAIAsk == nil || prev.PendingWebAIAsk.Seq != cur.PendingWebAIAsk.Seq {
			return true
		}
	}
	return false
}

func syncSidecarWidthLocked(st *State, width float32) {
	w := effectiveSidecarWidth(width)
	st.Sidecar.Width = w
	for k, saved := range st.SidecarBySession {
		if saved.Width != w {
			saved.Width = w
			st.SidecarBySession[k] = saved
		}
	}
}

func syncSidecarSessionLocked(st *State, prevScope string, prevSidecar SidecarState, sidecarMutated bool) {
	if prevScope == "" {
		prevScope = sidecarHomeScopeKey
	}
	newScope := sidecarScopeKeyFor(st.ActiveSessionKey)
	if st.SidecarBySession == nil {
		st.SidecarBySession = make(map[string]SidecarState)
	}

	if newScope != prevScope {
		if !sidecarMutated {
			preferredWidth := effectiveSidecarWidth(prevSidecar.Width)
			if _, existed := st.SidecarBySession[prevScope]; prevScope != sidecarHomeScopeKey || existed || sidecarHasSessionState(prevSidecar) {
				outgoing := cloneSidecarState(prevSidecar)
				outgoing.Width = preferredWidth
				outgoing.Loading = false
				st.SidecarBySession[prevScope] = outgoing
			}
			if saved, ok := st.SidecarBySession[newScope]; ok {
				incoming := cloneSidecarState(saved)
				incoming.Width = preferredWidth
				incoming.Loading = false
				st.Sidecar = incoming
				st.SidecarBySession[newScope] = cloneSidecarState(incoming)
			} else {
				st.Sidecar = SidecarState{
					Open:  false,
					Tab:   SidecarWelcome,
					Width: preferredWidth,
				}
			}
		} else {
			if _, existed := st.SidecarBySession[prevScope]; prevScope != sidecarHomeScopeKey || existed || sidecarHasSessionState(prevSidecar) {
				outgoing := cloneSidecarState(prevSidecar)
				outgoing.Width = effectiveSidecarWidth(outgoing.Width)
				outgoing.Loading = false
				st.SidecarBySession[prevScope] = outgoing
			}
			width := st.Sidecar.Width
			if width <= 0 {
				width = effectiveSidecarWidth(prevSidecar.Width)
			}
			st.Sidecar.Width = width
			st.SidecarBySession[newScope] = cloneSidecarState(st.Sidecar)
			if width != effectiveSidecarWidth(prevSidecar.Width) {
				syncSidecarWidthLocked(st, width)
			}
		}
		st.sidecarScope = newScope
		return
	}

	st.sidecarScope = newScope
	if !sidecarMutated {
		return
	}
	width := st.Sidecar.Width
	if width <= 0 {
		width = effectiveSidecarWidth(prevSidecar.Width)
	}
	st.Sidecar.Width = width
	if _, existed := st.SidecarBySession[newScope]; newScope != sidecarHomeScopeKey || existed || sidecarHasSessionState(st.Sidecar) {
		st.SidecarBySession[newScope] = cloneSidecarState(st.Sidecar)
	}
	if width != effectiveSidecarWidth(prevSidecar.Width) {
		syncSidecarWidthLocked(st, width)
	}
}

// CloseSidecarTab closes a single tab from Sidecar.OpenTabs. If it was active,
// Sidecar switches to an adjacent remaining tab or falls back to the Welcome Menu.
func (s *Store) CloseSidecarTab(tab SidecarTab) {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		idx := -1
		for i, t := range st.Sidecar.OpenTabs {
			if t == tab {
				idx = i
				break
			}
		}
		if idx >= 0 {
			next := make([]SidecarTab, 0, len(st.Sidecar.OpenTabs)-1)
			next = append(next, st.Sidecar.OpenTabs[:idx]...)
			next = append(next, st.Sidecar.OpenTabs[idx+1:]...)
			st.Sidecar.OpenTabs = next
		}
		if st.Sidecar.Tab == tab {
			if len(st.Sidecar.OpenTabs) == 0 {
				st.Sidecar.Tab = SidecarWelcome
			} else if idx > 0 && idx-1 < len(st.Sidecar.OpenTabs) {
				st.Sidecar.Tab = st.Sidecar.OpenTabs[idx-1]
			} else {
				st.Sidecar.Tab = st.Sidecar.OpenTabs[0]
			}
			st.Sidecar.Error = ""
		}
	})
}

func ensureSidecarTab(tabs []SidecarTab, tab SidecarTab) []SidecarTab {
	if tab == SidecarWelcome {
		return tabs
	}
	for _, existing := range tabs {
		if existing == tab {
			return tabs
		}
	}
	out := make([]SidecarTab, 0, len(tabs)+1)
	out = append(out, tabs...)
	out = append(out, tab)
	return out
}

// ToggleSidecar toggles Sidecar visibility.
func (s *Store) ToggleSidecar() {
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Open = !st.Sidecar.Open
	})
}

// SetSidecarWidth clamps and updates Sidecar width.
func (s *Store) SetSidecarWidth(w float32) {
	if w < theme.SidecarMinWidth {
		w = theme.SidecarMinWidth
	}
	if w > theme.SidecarMaxWidth {
		w = theme.SidecarMaxWidth
	}
	s.updateWithDomains(DomainSidecar, func(st *State) {
		st.Sidecar.Width = w
	})
}

// OpenLightbox opens the Lightbox overlay on the selected image index.
func (s *Store) OpenLightbox(images []LightboxImage, index int) {
	if len(images) == 0 {
		return
	}
	if index < 0 {
		index = 0
	}
	if index >= len(images) {
		index = len(images) - 1
	}
	s.updateWithDomains(DomainOverlay, func(st *State) {
		st.Lightbox = LightboxState{
			Open:   true,
			Images: append([]LightboxImage(nil), images...),
			Index:  index,
			Zoom:   1.0,
		}
	})
}

// CloseLightbox closes the Lightbox overlay.
func (s *Store) CloseLightbox() {
	s.updateWithDomains(DomainOverlay, func(st *State) {
		st.Lightbox.Open = false
		st.Lightbox.Zoom = 1.0
		st.Lightbox.PanX = 0
		st.Lightbox.PanY = 0
	})
}

// LightboxStep advances or rewinds the Lightbox gallery index with wraparound.
func (s *Store) LightboxStep(delta int) {
	s.updateWithDomains(DomainOverlay, func(st *State) {
		n := len(st.Lightbox.Images)
		if !st.Lightbox.Open || n == 0 {
			return
		}
		idx := (st.Lightbox.Index + delta) % n
		if idx < 0 {
			idx += n
		}
		st.Lightbox.Index = idx
		st.Lightbox.Zoom = 1.0
		st.Lightbox.PanX = 0
		st.Lightbox.PanY = 0
	})
}

// LightboxZoom adjusts Lightbox zoom within [0.5, 4.0].
func (s *Store) LightboxZoom(delta float32) {
	s.updateWithDomains(DomainOverlay, func(st *State) {
		if !st.Lightbox.Open {
			return
		}
		z := st.Lightbox.Zoom + delta
		if z < 0.5 {
			z = 0.5
		}
		if z > 4.0 {
			z = 4.0
		}
		st.Lightbox.Zoom = z
	})
}

const maxNoospherePriorSegmentsPerRealm = 4

func cloneNoospherePriorSegment(seg NoospherePriorSegment) NoospherePriorSegment {
	cp := seg
	if len(seg.Messages) > 0 {
		cp.Messages = make([]api.Message, len(seg.Messages))
		copy(cp.Messages, seg.Messages)
	} else {
		cp.Messages = nil
	}
	return cp
}

func upsertNoospherePriorSegmentLocked(st *State, scopeKey string, seg NoospherePriorSegment) {
	if st.Noosphere.ArchivedHistory == nil {
		st.Noosphere.ArchivedHistory = make(map[string][]NoospherePriorSegment)
	}
	list := st.Noosphere.ArchivedHistory[scopeKey]
	for i := range list {
		if list[i].SessionKey == seg.SessionKey {
			list[i] = cloneNoospherePriorSegment(seg)
			st.Noosphere.ArchivedHistory[scopeKey] = list
			return
		}
	}
	list = append(list, cloneNoospherePriorSegment(seg))
	if len(list) > maxNoospherePriorSegmentsPerRealm {
		list = append([]NoospherePriorSegment(nil), list[len(list)-maxNoospherePriorSegmentsPerRealm:]...)
	}
	st.Noosphere.ArchivedHistory[scopeKey] = list
}

// ArchiveNoosphereSessionHistory records a previous Noosphere conversation segment under
// realmID (and mirrors into "" / 全部 when realmID != "") so clicking "+ 新对话" in
// 识海会话页 preserves prior conversation turns in-page above a hairline divider.
func (s *Store) ArchiveNoosphereSessionHistory(realmID string, seg NoospherePriorSegment) {
	if s == nil {
		return
	}
	seg.SessionKey = strings.TrimSpace(seg.SessionKey)
	if seg.SessionKey == "" && seg.AgentID != "" && seg.SessionID != "" {
		seg.SessionKey = api.ScopeKey(seg.AgentID, seg.SessionID)
	}
	if seg.SessionKey == "" || len(seg.Messages) == 0 {
		return
	}
	realmID = strings.TrimSpace(realmID)
	if seg.RealmID == "" {
		seg.RealmID = realmID
	}
	s.updateWithDomains(DomainNoosphere, func(st *State) {
		upsertNoospherePriorSegmentLocked(st, realmID, seg)
		if realmID != "" {
			upsertNoospherePriorSegmentLocked(st, "", seg)
		}
	})
}

// ClearNoosphereArchivedHistory clears cached archived segments for realmID (or all realms if "*").
func (s *Store) ClearNoosphereArchivedHistory(realmID string) {
	if s == nil {
		return
	}
	s.updateWithDomains(DomainNoosphere, func(st *State) {
		if st.Noosphere.ArchivedHistory == nil {
			return
		}
		if realmID == "*" {
			st.Noosphere.ArchivedHistory = make(map[string][]NoospherePriorSegment)
			return
		}
		delete(st.Noosphere.ArchivedHistory, strings.TrimSpace(realmID))
	})
}

// NoospherePriorSegments returns a defensive copy of preserved prior conversation segments
// for the currently active Noosphere chat home realm, excluding the active session itself.
// Returns nil when ChatHomeActive is false. Safe to call inside Store.Read.
func NoospherePriorSegments(st *State) []NoospherePriorSegment {
	if st == nil || !st.Noosphere.ChatHomeActive || len(st.Noosphere.ArchivedHistory) == 0 {
		return nil
	}
	realmKey := strings.TrimSpace(st.Noosphere.ActiveRealmID)
	raw := st.Noosphere.ArchivedHistory[realmKey]
	if len(raw) == 0 {
		return nil
	}
	activeKey := strings.TrimSpace(st.ActiveSessionKey)
	out := make([]NoospherePriorSegment, 0, len(raw))
	for _, seg := range raw {
		if seg.SessionKey == "" || seg.SessionKey == activeKey || len(seg.Messages) == 0 {
			continue
		}
		out = append(out, cloneNoospherePriorSegment(seg))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
