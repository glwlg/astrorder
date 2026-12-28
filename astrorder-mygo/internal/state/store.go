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

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// SidebarFilter enumerates the quick-filter tabs in the session rail.
type SidebarFilter string

const (
	FilterAll     SidebarFilter = "all"
	FilterRunning SidebarFilter = "running"
	FilterUnread  SidebarFilter = "unread"
	FilterPinned  SidebarFilter = "pinned"
	Filter24h     SidebarFilter = "24h"
)

// SidecarTab enumerates the right-side Sidecar panel tabs.
type SidecarTab string

const (
	SidecarWelcome    SidecarTab = ""
	SidecarFiles      SidecarTab = "files"
	SidecarChanges    SidecarTab = "changes"
	SidecarBlackboard SidecarTab = "blackboard"
	SidecarPreview    SidecarTab = "preview"
	SidecarTerminal   SidecarTab = "terminal"
)

// ToastKind classifies floating toast severity.
type ToastKind string

const (
	ToastInfo    ToastKind = "info"
	ToastSuccess ToastKind = "success"
	ToastWarning ToastKind = "warning"
	ToastError   ToastKind = "error"
)

// ToastWindowMain and ToastWindowSettings scope floating toasts to their owning native window
// so an action in the standalone Settings window never pops a duplicate toast in the Main window.
const (
	ToastWindowMain     = "main"
	ToastWindowSettings = "settings"
)

// Toast is a floating, auto-expiring notification overlay (zero layout shift).
type Toast struct {
	ID        string
	Window    string
	Message   string
	Kind      ToastKind
	CreatedAt time.Time
	ExpiresAt time.Time
}

// ProcessStep represents a single step in an assistant turn's live execution timeline
// (derived from thinking/tool messages and live Task events).
type ProcessStep struct {
	ID          string
	Kind        string // thinking | tool | subagent | background | todo
	Title       string
	Status      string // running | completed | failed | waiting_approval | pending
	Detail      string
	Command     string
	ToolName    string
	StartedAt   string
	CompletedAt string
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
	Input            string
	Attachments      []ComposerAttachment
	WorktreePath     string
	WorktreeBranch   string
	GoalMode         bool
	GoalObjective    string
	SelectedProvider  string
	SelectedModel     string
	SelectedEffort    string
	SupportedEfforts  []string
	ReasoningReadOnly bool
	ApprovalMode      string // manual | auto | full_access
	ModelChoices     []api.ModelChoice
	ModelGroups      []ModelGroup
	ModelQuotas      map[string]api.QuotaSummary
	Sending          bool
	ActivePopover    string // "" | "model" | "draft" | "approval" | "worktree"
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

// NoosphereState holds Noosphere glance & active view state.
type NoosphereState struct {
	ActiveView        string // chat | overview | constellation | codex
	ActiveRealmID     string
	Glance            api.NoosphereGlance
	Overview          *api.NoosphereOverview
	ChatHomeActive    bool // true when viewing 识海对话页 inside RouteChat (clicked 会话 while in a session)
	ChatHomeSelfInbox bool // true when 识海消息 tab is active inside 识海对话页
	ConciergeBound    bool // hydrated from GET /api/v1/concierge/state (bound_mode)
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
	OfficeProjectKeys       map[string]bool
	OfficeProjectWorkspaces map[string]bool
	Sessions                map[string]api.Session // keyed by api.ScopeKey(agentID, sessionID)
	SessionPins        map[string]bool
	ReadMarkers        map[string]api.SessionReadMarker
	UnreadSessions     map[string]bool
	ActiveSessionKey   string

	// Transcript & live execution state (all keyed by session scope key)
	Messages            map[string][]api.Message
	MessageNextCursor   map[string]string
	MessagesLoading     map[string]bool
	MessagesLoaded      map[string]bool
	StreamingMessageIDs map[string]map[string]bool
	ProcessSteps        map[string][]ProcessStep
	Commands            map[string][]api.Command
	Tasks               map[string][]api.Task
	Approvals           map[string]api.Approval
	UsageBySession      map[string]api.SessionUsage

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
	Picker            *PickerState
	Sidecar           SidecarState
	Lightbox          LightboxState
	Noosphere         NoosphereState
	PendingInboxCount int
	MeetingRecording  bool
	GroupsBusy        bool
	Toasts            []Toast
	Dark              bool
	PerfHUDVisible    bool

	// Internal event deduplication & transcript LRU eviction state
	seenEventOrder []string
	seenEventSet   map[string]struct{}
	messageCatchUp map[string]map[string]string
	messageLRU     []string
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
	mu             sync.RWMutex
	version        uint64
	state          State
	nextSubID      uint64
	listeners      map[uint64]func()
	toastSeq              atomic.Uint64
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
	nowFunc               func() time.Time
}

// NewStore creates an initialized Store with sensible Braun workbench defaults.
func NewStore() *Store {
	return &Store{
		listeners: make(map[uint64]func()),
		nowFunc:   time.Now,
		state: State{
			Agents:                  make(map[string]api.Agent),
			PinnedProjects:          make(map[string]bool),
			ProjectAppearances:      make(map[string]api.ProjectAppearance),
			OfficeProjectKeys:       make(map[string]bool),
			OfficeProjectWorkspaces: make(map[string]bool),
			Sessions:                make(map[string]api.Session),
			SessionPins:         make(map[string]bool),
			ReadMarkers:         make(map[string]api.SessionReadMarker),
			UnreadSessions:      make(map[string]bool),
			Messages:            make(map[string][]api.Message),
			MessageNextCursor:   make(map[string]string),
			MessagesLoading:     make(map[string]bool),
			MessagesLoaded:      make(map[string]bool),
			StreamingMessageIDs: make(map[string]map[string]bool),
			ProcessSteps:        make(map[string][]ProcessStep),
			Commands:            make(map[string][]api.Command),
			Tasks:               make(map[string][]api.Task),
			Approvals:           make(map[string]api.Approval),
			UsageBySession:      make(map[string]api.SessionUsage),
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
			Picker: NewPickerState(),
			Sidecar: SidecarState{
				Tab:   SidecarWelcome,
				Width: theme.SidecarDefaultWidth,
			},
			Lightbox: LightboxState{
				Zoom: 1.0,
			},
			Noosphere: NoosphereState{
				ActiveView: "chat",
			},
			ActiveRoute:    RouteChat,
			EnabledPlugins: make(map[string]bool),
			seenEventSet:   make(map[string]struct{}),
			messageCatchUp: make(map[string]map[string]string),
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

func (s *Store) notifyLocked() []func() {
	s.version++
	if len(s.listeners) == 0 {
		return nil
	}
	cbs := make([]func(), 0, len(s.listeners))
	for _, fn := range s.listeners {
		cbs = append(cbs, fn)
	}
	return cbs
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
// composer drafts, increments Version, and notifies subscribers.
func (s *Store) Update(fn func(st *State)) {
	s.mu.Lock()
	prevKey := s.state.ActiveSessionKey
	prevInput := s.state.Composer.Input
	prevAttSig := composerAttachmentsSignature(s.state.Composer.Attachments)

	fn(&s.state)

	newKey := s.state.ActiveSessionKey
	curInput := s.state.Composer.Input
	curAttSig := composerAttachmentsSignature(s.state.Composer.Attachments)
	composerMutated := curInput != prevInput || curAttSig != prevAttSig

	var needDraftSave bool
	var immediateDraftSave bool

	if newKey != prevKey {
		if !composerMutated {
			prevAtts := cloneAttachments(s.state.Composer.Attachments)
			if prevKey != "" {
				if prevInput == "" && len(prevAtts) == 0 {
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
						UpdatedAt:   s.nowFunc(),
					}
					needDraftSave = true
					immediateDraftSave = true
				}
			}

			if newKey != "" {
				if prevKey == "" && (prevInput != "" || len(prevAtts) > 0) {
					if s.state.ComposerDrafts == nil {
						s.state.ComposerDrafts = make(map[string]ComposerDraft)
					}
					s.state.ComposerDrafts[newKey] = ComposerDraft{
						Text:        prevInput,
						Attachments: prevAtts,
						UpdatedAt:   s.nowFunc(),
					}
					needDraftSave = true
					immediateDraftSave = true
				} else if draft, ok := s.state.ComposerDrafts[newKey]; ok && (draft.Text != "" || len(draft.Attachments) > 0) {
					s.state.Composer.Input = draft.Text
					s.state.Composer.Attachments = cloneAttachments(draft.Attachments)
				} else if prevKey != "" {
					s.state.Composer.Input = ""
					s.state.Composer.Attachments = nil
				}
			} else if prevKey != "" {
				s.state.Composer.Input = ""
				s.state.Composer.Attachments = nil
			}
		} else if newKey != "" {
			if curInput == "" && len(s.state.Composer.Attachments) == 0 {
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
					UpdatedAt:   s.nowFunc(),
				}
				needDraftSave = true
				immediateDraftSave = true
			}
		}
	} else if composerMutated && newKey != "" {
		if curInput == "" && len(s.state.Composer.Attachments) == 0 {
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
				UpdatedAt:   s.nowFunc(),
			}
			needDraftSave = true
			immediateDraftSave = (curInput == "" && len(s.state.Composer.Attachments) == 0) || curAttSig != prevAttSig
		}
	}

	cbs := s.notifyLocked()
	s.mu.Unlock()
	if needDraftSave {
		s.scheduleComposerDraftSave(immediateDraftSave)
	}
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
	s.Update(func(st *State) {
		st.ActiveSessionKey = key
		if validKey && st.LastActiveSessionKey != key {
			st.LastActiveSessionKey = key
			lastSessionChanged = true
		}
		st.Noosphere.ChatHomeActive = false
		st.Noosphere.ChatHomeSelfInbox = false
		delete(st.UnreadSessions, key)
		if sess, ok := st.Sessions[key]; ok {
			if sess.SelectedModelProvider != "" {
				st.Composer.SelectedProvider = sess.SelectedModelProvider
			}
			if sess.SelectedModel != "" {
				st.Composer.SelectedModel = sess.SelectedModel
			}
			if sess.SelectedReasoningEffort != "" {
				st.Composer.SelectedEffort = sess.SelectedReasoningEffort
			}
			if sess.SelectedApprovalMode != "" {
				st.Composer.ApprovalMode = sess.SelectedApprovalMode
			}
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
		st.Messages[key] = cp
		st.MessageNextCursor[key] = nextCursor
		if st.MessagesLoading != nil {
			delete(st.MessagesLoading, key)
		}
		if st.MessagesLoaded == nil {
			st.MessagesLoaded = make(map[string]bool)
		}
		st.MessagesLoaded[key] = true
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
		next, _ := upsertCommandInSlice(st.Commands[key], cmd)
		st.Commands[key] = next
	})
}

// RemoveCommand deletes a command by ID from its session queue.
func (s *Store) RemoveCommand(agentID, sessionID, commandID string) {
	key := api.ScopeKey(agentID, sessionID)
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
		}
	})
}

// SetModelQuota updates the quota summary for a model route and refreshes ModelGroups.
func (s *Store) SetModelQuota(modelRoute string, summary api.QuotaSummary) {
	s.Update(func(st *State) {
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
		if IsHiddenRailSession(sess) {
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
			ts, err := time.Parse(time.RFC3339, sess.UpdatedAt)
			if err != nil {
				ts, err = time.Parse(time.RFC3339Nano, sess.UpdatedAt)
			}
			if err != nil || ts.Before(cutoff24h) {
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
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// SetIntegrations replaces the cached external sidebar integrations list,
// preserving API order while sorting stably by explicit Order when specified.
func (s *Store) SetIntegrations(items []api.IntegrationItem) {
	cp := make([]api.IntegrationItem, len(items))
	copy(cp, items)
	sort.SliceStable(cp, func(i, j int) bool {
		return cp[i].Order < cp[j].Order
	})
	s.Update(func(st *State) {
		st.Integrations = cp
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
	message = strings.TrimSpace(message)
	if message == "" {
		return ""
	}
	windowID = NormalizeToastWindow(windowID)
	if kind == "" {
		kind = ToastInfo
	}
	if ttl <= 0 {
		ttl = 3 * time.Second
	}
	now := s.nowFunc()
	var id string
	s.Update(func(st *State) {
		for i := range st.Toasts {
			if NormalizeToastWindow(st.Toasts[i].Window) == windowID && st.Toasts[i].Message == message {
				st.Toasts[i].Kind = kind
				st.Toasts[i].CreatedAt = now
				st.Toasts[i].ExpiresAt = now.Add(ttl)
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
		})
		if len(st.Toasts) > 8 {
			st.Toasts = st.Toasts[len(st.Toasts)-8:]
		}
	})
	return id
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
	s.Update(func(st *State) {
		next := st.Toasts[:0]
		for _, t := range st.Toasts {
			if t.ID != id {
				next = append(next, t)
			}
		}
		st.Toasts = next
	})
}

// PruneExpiredToasts removes all toasts whose ExpiresAt <= now. Returns how many were removed.
func (s *Store) PruneExpiredToasts(now time.Time) int {
	if now.IsZero() {
		now = s.nowFunc()
	}
	removed := 0
	s.mu.Lock()
	if len(s.state.Toasts) > 0 {
		next := make([]Toast, 0, len(s.state.Toasts))
		for _, t := range s.state.Toasts {
			if !t.ExpiresAt.IsZero() && !now.Before(t.ExpiresAt) {
				removed++
				continue
			}
			next = append(next, t)
		}
		if removed > 0 {
			s.state.Toasts = next
			cbs := s.notifyLocked()
			s.mu.Unlock()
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
	s.Update(func(st *State) {
		st.Dark = dark
	})
}

// ToggleTheme toggles between Braun Light and Dark modes.
func (s *Store) ToggleTheme() {
	s.Update(func(st *State) {
		st.Dark = !st.Dark
	})
}

// TogglePerfHUD toggles the PerfHUD overlay visibility.
func (s *Store) TogglePerfHUD() {
	s.Update(func(st *State) {
		st.PerfHUDVisible = !st.PerfHUDVisible
	})
}

// OpenSidecar opens the right Sidecar panel on the requested tab (appending
// non-empty tabs into OpenTabs if not already present). Passing SidecarWelcome ("")
// opens the centered Welcome Launcher Menu.
func (s *Store) OpenSidecar(tab SidecarTab) {
	s.Update(func(st *State) {
		st.Sidecar.Open = true
		if tab != SidecarWelcome {
			st.Sidecar.OpenTabs = ensureSidecarTab(st.Sidecar.OpenTabs, tab)
		}
		st.Sidecar.Tab = tab
	})
}

// ShowSidecarWelcome opens Sidecar on the centered Welcome Launcher Menu while
// preserving any already-open tabs in the horizontal tab bar.
func (s *Store) ShowSidecarWelcome() {
	s.Update(func(st *State) {
		st.Sidecar.Open = true
		st.Sidecar.Tab = SidecarWelcome
		st.Sidecar.Error = ""
	})
}

// CloseSidecarTab closes a single tab from Sidecar.OpenTabs. If it was active,
// Sidecar switches to an adjacent remaining tab or falls back to the Welcome Menu.
func (s *Store) CloseSidecarTab(tab SidecarTab) {
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
		st.Lightbox.Open = false
		st.Lightbox.Zoom = 1.0
		st.Lightbox.PanX = 0
		st.Lightbox.PanY = 0
	})
}

// LightboxStep advances or rewinds the Lightbox gallery index with wraparound.
func (s *Store) LightboxStep(delta int) {
	s.Update(func(st *State) {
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
	s.Update(func(st *State) {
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
