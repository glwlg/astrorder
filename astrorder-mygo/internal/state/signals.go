package state

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// SignalDomain identifies one or more reactive domain slices of Store state.
// Subscribing to a domain signal (e.g. store.MessagesSig()) ensures unrelated
// UI subtrees skip recomputation during high-frequency mutations such as 60Hz
// streaming message deltas.
//
// Recommended 5-line MyGo 1.0 view pattern (copy-paste for downstream packages):
//
//	func (p *MyPage) View() {
//		c := ui.Current()
//		ui.OnCleanup(p.store.AttachUIContext(c)) // bridges Store mutations onto UI thread
//		ui.Dynamic(func() {
//			_ = p.store.MessagesSig().Get()      // subscribe only to your domain(s)
//			// read snapshot via p.store.Read(...) and render retained elements
//		})
//	}
//
// For component-local mutable state updated from handlers or background goroutines:
//
//	rev := state.NewLocalRev()                   // create once on page/component struct
//	ui.OnCleanup(rev.AttachUIContext(c))         // inside View()
//	// UI handler:       rev.Bump()
//	// Background goroutine: rev.Notify() (or rev.PostBump(c))
//	// Inside binding/Dynamic: rev.Track()
type SignalDomain uint32

const (
	DomainTheme         SignalDomain = 1 << iota // Dark mode toggle
	DomainSessions                               // Sessions, Agents, Projects, Pins, ReadMarkers, Notifications, Unread
	DomainActiveSession                          // ActiveSessionKey, LastActiveSessionKey, active session metadata
	DomainMessages                               // Messages, cursors, loading/loaded flags, streaming IDs, ProcessSteps, Commands, Usage
	DomainApprovals                              // Approvals map
	DomainTasks                                  // Tasks, ProcessSteps, Commands
	DomainSidebar                                // Sidebar filters/search/collapse, rail badges & counters
	DomainSidecar                                // Sidecar & SidecarBySession
	DomainToasts                                 // Floating Toast queue
	DomainNoosphere                              // Noosphere glance/overview/concierge/chatHome/archivedHistory
	DomainMeetings                               // MeetingRecording state & meeting route visibility
	DomainDrafts                                 // Project DraftShelfManager & ComposerDrafts
	DomainComposer                               // Composer input/attachments/refs/models/quotas/worktree/goal/picker
	DomainPlugins                                // EnabledPlugins, PluginCatalog, ActivePluginPage, Integrations
	DomainOverlay                                // Lightbox, PerfHUDVisible, PendingInboxCount
	DomainRoute                                  // ActiveRoute, ActiveSubTab, ActivePluginPage
	DomainCollab                                 // Bots, BotGroups, BotGroupMessages, GroupsBusy, CollabStageCollapsed, Live2D
	DomainConnection                             // Connected, ConnectionError, Cursor, ResyncRequired, PlatformTag

	// DomainMutableMaps covers all map/pointer-backed domains that can be mutated
	// in place inside an untagged Store.Update(fn) without changing scalar headers.
	DomainMutableMaps = DomainSessions |
		DomainMessages |
		DomainApprovals |
		DomainTasks |
		DomainSidebar |
		DomainNoosphere |
		DomainDrafts |
		DomainComposer |
		DomainPlugins |
		DomainCollab

	// DomainAll bumps every domain signal.
	DomainAll = DomainTheme |
		DomainSessions |
		DomainActiveSession |
		DomainMessages |
		DomainApprovals |
		DomainTasks |
		DomainSidebar |
		DomainSidecar |
		DomainToasts |
		DomainNoosphere |
		DomainMeetings |
		DomainDrafts |
		DomainComposer |
		DomainPlugins |
		DomainOverlay |
		DomainRoute |
		DomainCollab |
		DomainConnection
)

type attachedUIContext struct {
	ctx    *ui.Context
	refs   int
	posted bool
}

type signalFlushSnapshot struct {
	rev           uint64
	theme         uint64
	sessions      uint64
	activeSession uint64
	messages      uint64
	approvals     uint64
	tasks         uint64
	sidebar       uint64
	sidecar       uint64
	toasts        uint64
	noosphere     uint64
	meetings      uint64
	drafts        uint64
	composer      uint64
	plugins       uint64
	overlay       uint64
	route         uint64
	collab        uint64
	connection    uint64

	dark             bool
	activeSessionKey string
	activeRoute      Route
	connected        bool

	revSig           *ui.Signal[uint64]
	themeSig         *ui.Signal[uint64]
	sessionsSig      *ui.Signal[uint64]
	activeSessionSig *ui.Signal[uint64]
	messagesSig      *ui.Signal[uint64]
	approvalsSig     *ui.Signal[uint64]
	tasksSig         *ui.Signal[uint64]
	sidebarSig       *ui.Signal[uint64]
	sidecarSig       *ui.Signal[uint64]
	toastsSig        *ui.Signal[uint64]
	noosphereSig     *ui.Signal[uint64]
	meetingsSig      *ui.Signal[uint64]
	draftsSig        *ui.Signal[uint64]
	composerSig      *ui.Signal[uint64]
	pluginsSig       *ui.Signal[uint64]
	overlaySig       *ui.Signal[uint64]
	routeSig         *ui.Signal[uint64]
	collabSig        *ui.Signal[uint64]
	connectionSig    *ui.Signal[uint64]

	darkSig             *ui.Signal[bool]
	activeSessionKeySig *ui.Signal[string]
	activeRouteSig      *ui.Signal[Route]
	connectedSig        *ui.Signal[bool]
}

func (snap *signalFlushSnapshot) apply() {
	// Update typed value signals first so any reader waking on a domain or global
	// revision signal immediately observes the updated scalar values even outside a batch.
	if snap.darkSig != nil {
		snap.darkSig.Set(snap.dark)
	}
	if snap.activeSessionKeySig != nil {
		snap.activeSessionKeySig.Set(snap.activeSessionKey)
	}
	if snap.activeRouteSig != nil {
		snap.activeRouteSig.Set(snap.activeRoute)
	}
	if snap.connectedSig != nil {
		snap.connectedSig.Set(snap.connected)
	}

	// Update domain revision signals next.
	if snap.themeSig != nil {
		snap.themeSig.Set(snap.theme)
	}
	if snap.sessionsSig != nil {
		snap.sessionsSig.Set(snap.sessions)
	}
	if snap.activeSessionSig != nil {
		snap.activeSessionSig.Set(snap.activeSession)
	}
	if snap.messagesSig != nil {
		snap.messagesSig.Set(snap.messages)
	}
	if snap.approvalsSig != nil {
		snap.approvalsSig.Set(snap.approvals)
	}
	if snap.tasksSig != nil {
		snap.tasksSig.Set(snap.tasks)
	}
	if snap.sidebarSig != nil {
		snap.sidebarSig.Set(snap.sidebar)
	}
	if snap.sidecarSig != nil {
		snap.sidecarSig.Set(snap.sidecar)
	}
	if snap.toastsSig != nil {
		snap.toastsSig.Set(snap.toasts)
	}
	if snap.noosphereSig != nil {
		snap.noosphereSig.Set(snap.noosphere)
	}
	if snap.meetingsSig != nil {
		snap.meetingsSig.Set(snap.meetings)
	}
	if snap.draftsSig != nil {
		snap.draftsSig.Set(snap.drafts)
	}
	if snap.composerSig != nil {
		snap.composerSig.Set(snap.composer)
	}
	if snap.pluginsSig != nil {
		snap.pluginsSig.Set(snap.plugins)
	}
	if snap.overlaySig != nil {
		snap.overlaySig.Set(snap.overlay)
	}
	if snap.routeSig != nil {
		snap.routeSig.Set(snap.route)
	}
	if snap.collabSig != nil {
		snap.collabSig.Set(snap.collab)
	}
	if snap.connectionSig != nil {
		snap.connectionSig.Set(snap.connection)
	}

	// Update global revision signal last.
	if snap.revSig != nil {
		snap.revSig.Set(snap.rev)
	}
}

func (snap *signalFlushSnapshot) hasAnyAllocatedSignal() bool {
	return snap.revSig != nil ||
		snap.themeSig != nil ||
		snap.sessionsSig != nil ||
		snap.activeSessionSig != nil ||
		snap.messagesSig != nil ||
		snap.approvalsSig != nil ||
		snap.tasksSig != nil ||
		snap.sidebarSig != nil ||
		snap.sidecarSig != nil ||
		snap.toastsSig != nil ||
		snap.noosphereSig != nil ||
		snap.meetingsSig != nil ||
		snap.draftsSig != nil ||
		snap.composerSig != nil ||
		snap.pluginsSig != nil ||
		snap.overlaySig != nil ||
		snap.routeSig != nil ||
		snap.collabSig != nil ||
		snap.connectionSig != nil ||
		snap.darkSig != nil ||
		snap.activeSessionKeySig != nil ||
		snap.activeRouteSig != nil ||
		snap.connectedSig != nil
}

// signalBridge keeps thread-safe monotonic domain counters and lazily-allocated
// MyGo 1.0 signals that are ONLY written on the UI thread via Context.Post or
// explicit Store.FlushSignals calls.
type signalBridge struct {
	mu sync.Mutex

	rev           uint64
	theme         uint64
	sessions      uint64
	activeSession uint64
	messages      uint64
	approvals     uint64
	tasks         uint64
	sidebar       uint64
	sidecar       uint64
	toasts        uint64
	noosphere     uint64
	meetings      uint64
	drafts        uint64
	composer      uint64
	plugins       uint64
	overlay       uint64
	route         uint64
	collab        uint64
	connection    uint64

	dark             bool
	activeSessionKey string
	activeRoute      Route
	connected        bool

	revSig           *ui.Signal[uint64]
	themeSig         *ui.Signal[uint64]
	sessionsSig      *ui.Signal[uint64]
	activeSessionSig *ui.Signal[uint64]
	messagesSig      *ui.Signal[uint64]
	approvalsSig     *ui.Signal[uint64]
	tasksSig         *ui.Signal[uint64]
	sidebarSig       *ui.Signal[uint64]
	sidecarSig       *ui.Signal[uint64]
	toastsSig        *ui.Signal[uint64]
	noosphereSig     *ui.Signal[uint64]
	meetingsSig      *ui.Signal[uint64]
	draftsSig        *ui.Signal[uint64]
	composerSig      *ui.Signal[uint64]
	pluginsSig       *ui.Signal[uint64]
	overlaySig       *ui.Signal[uint64]
	routeSig         *ui.Signal[uint64]
	collabSig        *ui.Signal[uint64]
	connectionSig    *ui.Signal[uint64]

	darkSig             *ui.Signal[bool]
	activeSessionKeySig *ui.Signal[string]
	activeRouteSig      *ui.Signal[Route]
	connectedSig        *ui.Signal[bool]

	ctxs map[*ui.Context]*attachedUIContext
}

func (b *signalBridge) snapshotLocked() signalFlushSnapshot {
	return signalFlushSnapshot{
		rev:                 b.rev,
		theme:               b.theme,
		sessions:            b.sessions,
		activeSession:       b.activeSession,
		messages:            b.messages,
		approvals:           b.approvals,
		tasks:               b.tasks,
		sidebar:             b.sidebar,
		sidecar:             b.sidecar,
		toasts:              b.toasts,
		noosphere:           b.noosphere,
		meetings:            b.meetings,
		drafts:              b.drafts,
		composer:            b.composer,
		plugins:             b.plugins,
		overlay:             b.overlay,
		route:               b.route,
		collab:              b.collab,
		connection:          b.connection,
		dark:                b.dark,
		activeSessionKey:    b.activeSessionKey,
		activeRoute:         b.activeRoute,
		connected:           b.connected,
		revSig:              b.revSig,
		themeSig:            b.themeSig,
		sessionsSig:         b.sessionsSig,
		activeSessionSig:    b.activeSessionSig,
		messagesSig:         b.messagesSig,
		approvalsSig:        b.approvalsSig,
		tasksSig:            b.tasksSig,
		sidebarSig:          b.sidebarSig,
		sidecarSig:          b.sidecarSig,
		toastsSig:           b.toastsSig,
		noosphereSig:        b.noosphereSig,
		meetingsSig:         b.meetingsSig,
		draftsSig:           b.draftsSig,
		composerSig:         b.composerSig,
		pluginsSig:          b.pluginsSig,
		overlaySig:          b.overlaySig,
		routeSig:            b.routeSig,
		collabSig:           b.collabSig,
		connectionSig:       b.connectionSig,
		darkSig:             b.darkSig,
		activeSessionKeySig: b.activeSessionKeySig,
		activeRouteSig:      b.activeRouteSig,
		connectedSig:        b.connectedSig,
	}
}

func (b *signalBridge) bump(
	domains SignalDomain,
	version uint64,
	dark bool,
	activeSessionKey string,
	activeRoute Route,
	connected bool,
) []*ui.Context {
	b.mu.Lock()
	b.rev = version
	b.dark = dark
	b.activeSessionKey = activeSessionKey
	b.activeRoute = activeRoute
	b.connected = connected

	if domains&DomainTheme != 0 {
		b.theme++
	}
	if domains&DomainSessions != 0 {
		b.sessions++
	}
	if domains&DomainActiveSession != 0 {
		b.activeSession++
	}
	if domains&DomainMessages != 0 {
		b.messages++
	}
	if domains&DomainApprovals != 0 {
		b.approvals++
	}
	if domains&DomainTasks != 0 {
		b.tasks++
	}
	if domains&DomainSidebar != 0 {
		b.sidebar++
	}
	if domains&DomainSidecar != 0 {
		b.sidecar++
	}
	if domains&DomainToasts != 0 {
		b.toasts++
	}
	if domains&DomainNoosphere != 0 {
		b.noosphere++
	}
	if domains&DomainMeetings != 0 {
		b.meetings++
	}
	if domains&DomainDrafts != 0 {
		b.drafts++
	}
	if domains&DomainComposer != 0 {
		b.composer++
	}
	if domains&DomainPlugins != 0 {
		b.plugins++
	}
	if domains&DomainOverlay != 0 {
		b.overlay++
	}
	if domains&DomainRoute != 0 {
		b.route++
	}
	if domains&DomainCollab != 0 {
		b.collab++
	}
	if domains&DomainConnection != 0 {
		b.connection++
	}

	var toPost []*ui.Context
	for c, entry := range b.ctxs {
		if !entry.posted {
			entry.posted = true
			toPost = append(toPost, c)
		}
	}
	b.mu.Unlock()
	return toPost
}

func scheduleSignalFlushes(s *Store, toPost []*ui.Context) {
	for _, c := range toPost {
		ctx := c
		ctx.Post(func() {
			s.flushSignalsForContext(ctx)
		})
	}
}

func (s *Store) flushSignalsForContext(c *ui.Context) {
	if s == nil {
		return
	}
	b := &s.signals
	b.mu.Lock()
	if entry, ok := b.ctxs[c]; ok {
		entry.posted = false
	}
	snap := b.snapshotLocked()
	b.mu.Unlock()
	snap.apply()
}

// AttachUIContext registers a MyGo 1.0 window *ui.Context so every Store mutation
// safely coalesces and posts signal updates onto the UI thread via c.Post.
// Multiple windows (e.g. main workbench + standalone settings window) and nested
// components may attach concurrently; the returned detach function is idempotent
// and safe to pass directly to ui.OnCleanup(store.AttachUIContext(ui.Current())).
func (s *Store) AttachUIContext(c *ui.Context) (detach func()) {
	if s == nil || c == nil {
		return func() {}
	}
	b := &s.signals
	b.mu.Lock()
	if b.ctxs == nil {
		b.ctxs = make(map[*ui.Context]*attachedUIContext, 2)
	}
	wasEmpty := len(b.ctxs) == 0
	entry, exists := b.ctxs[c]
	if exists {
		entry.refs++
	} else {
		entry = &attachedUIContext{ctx: c, refs: 1}
		b.ctxs[c] = entry
	}
	snap := b.snapshotLocked()
	needPost := false
	if snap.hasAnyAllocatedSignal() && !wasEmpty && !entry.posted {
		entry.posted = true
		needPost = true
	}
	b.mu.Unlock()

	if snap.hasAnyAllocatedSignal() {
		if wasEmpty {
			// First attached window: sync any pre-allocated signals synchronously on the
			// UI thread so Frame 1 reflects mutations performed before mount.
			snap.apply()
		} else if needPost {
			c.Post(func() {
				s.flushSignalsForContext(c)
			})
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			if e, ok := b.ctxs[c]; ok {
				e.refs--
				if e.refs <= 0 {
					delete(b.ctxs, c)
				}
			}
			b.mu.Unlock()
		})
	}
}

// BindUIContext attaches c to the Store and automatically detaches it via ui.OnCleanup
// when the enclosing component, Show branch, or window unmounts.
func (s *Store) BindUIContext(c *ui.Context) {
	if s == nil || c == nil {
		return
	}
	ui.OnCleanup(s.AttachUIContext(c))
}

// FlushSignals synchronizes all allocated Store signals to the latest state targets
// on the calling (UI or test main) goroutine. Safe when no UI context is attached
// (e.g. headless signal unit tests) and idempotent across concurrent Store updates.
func (s *Store) FlushSignals() {
	if s == nil {
		return
	}
	b := &s.signals
	b.mu.Lock()
	snap := b.snapshotLocked()
	b.mu.Unlock()
	snap.apply()
}

// --- Global & Domain Revision Signal Accessors ---

// RevSig returns the global monotonic Store revision signal (incremented on every mutation).
func (s *Store) RevSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.revSig == nil {
		b.revSig = ui.NewSignal(b.rev).OwnedWrite()
	}
	sig := b.revSig
	b.mu.Unlock()
	return sig
}

// ThemeSig returns the domain revision signal for Light/Dark appearance changes.
func (s *Store) ThemeSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.themeSig == nil {
		b.themeSig = ui.NewSignal(b.theme).OwnedWrite()
	}
	sig := b.themeSig
	b.mu.Unlock()
	return sig
}

// DarkSig returns the reactive boolean signal mirroring State.Dark.
func (s *Store) DarkSig() *ui.Signal[bool] {
	b := &s.signals
	b.mu.Lock()
	if b.darkSig == nil {
		b.darkSig = ui.NewSignal(b.dark).OwnedWrite()
	}
	sig := b.darkSig
	b.mu.Unlock()
	return sig
}

// SessionsSig returns the domain revision signal for Sessions, Agents, Projects, pins, and unread markers.
func (s *Store) SessionsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.sessionsSig == nil {
		b.sessionsSig = ui.NewSignal(b.sessions).OwnedWrite()
	}
	sig := b.sessionsSig
	b.mu.Unlock()
	return sig
}

// ActiveSessionSig returns the domain revision signal for active session selection and metadata changes.
func (s *Store) ActiveSessionSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.activeSessionSig == nil {
		b.activeSessionSig = ui.NewSignal(b.activeSession).OwnedWrite()
	}
	sig := b.activeSessionSig
	b.mu.Unlock()
	return sig
}

// ActiveSessionKeySig returns the reactive string signal mirroring State.ActiveSessionKey.
func (s *Store) ActiveSessionKeySig() *ui.Signal[string] {
	b := &s.signals
	b.mu.Lock()
	if b.activeSessionKeySig == nil {
		b.activeSessionKeySig = ui.NewSignal(b.activeSessionKey).OwnedWrite()
	}
	sig := b.activeSessionKeySig
	b.mu.Unlock()
	return sig
}

// MessagesSig returns the domain revision signal for transcripts, streaming deltas, process steps, and commands.
func (s *Store) MessagesSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.messagesSig == nil {
		b.messagesSig = ui.NewSignal(b.messages).OwnedWrite()
	}
	sig := b.messagesSig
	b.mu.Unlock()
	return sig
}

// ApprovalsSig returns the domain revision signal for pending/resolved tool approvals.
func (s *Store) ApprovalsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.approvalsSig == nil {
		b.approvalsSig = ui.NewSignal(b.approvals).OwnedWrite()
	}
	sig := b.approvalsSig
	b.mu.Unlock()
	return sig
}

// TasksSig returns the domain revision signal for live subagent/background tasks and commands.
func (s *Store) TasksSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.tasksSig == nil {
		b.tasksSig = ui.NewSignal(b.tasks).OwnedWrite()
	}
	sig := b.tasksSig
	b.mu.Unlock()
	return sig
}

// SidebarSig returns the domain revision signal for the navigation rail and session sidebar.
func (s *Store) SidebarSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.sidebarSig == nil {
		b.sidebarSig = ui.NewSignal(b.sidebar).OwnedWrite()
	}
	sig := b.sidebarSig
	b.mu.Unlock()
	return sig
}

// SidecarSig returns the domain revision signal for the right-hand Sidecar workspace panel.
func (s *Store) SidecarSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.sidecarSig == nil {
		b.sidecarSig = ui.NewSignal(b.sidecar).OwnedWrite()
	}
	sig := b.sidecarSig
	b.mu.Unlock()
	return sig
}

// ToastsSig returns the domain revision signal for floating toast notifications.
func (s *Store) ToastsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.toastsSig == nil {
		b.toastsSig = ui.NewSignal(b.toasts).OwnedWrite()
	}
	sig := b.toastsSig
	b.mu.Unlock()
	return sig
}

// NoosphereSig returns the domain revision signal for Noosphere glance, overview, concierge, and chat home.
func (s *Store) NoosphereSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.noosphereSig == nil {
		b.noosphereSig = ui.NewSignal(b.noosphere).OwnedWrite()
	}
	sig := b.noosphereSig
	b.mu.Unlock()
	return sig
}

// MeetingsSig returns the domain revision signal for Meetings recording and route state.
func (s *Store) MeetingsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.meetingsSig == nil {
		b.meetingsSig = ui.NewSignal(b.meetings).OwnedWrite()
	}
	sig := b.meetingsSig
	b.mu.Unlock()
	return sig
}

// DraftsSig returns the domain revision signal for project draft shelves and composer drafts.
func (s *Store) DraftsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.draftsSig == nil {
		b.draftsSig = ui.NewSignal(b.drafts).OwnedWrite()
	}
	sig := b.draftsSig
	b.mu.Unlock()
	return sig
}

// ComposerSig returns the domain revision signal for chat composer inputs, models, quotas, and pickers.
func (s *Store) ComposerSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.composerSig == nil {
		b.composerSig = ui.NewSignal(b.composer).OwnedWrite()
	}
	sig := b.composerSig
	b.mu.Unlock()
	return sig
}

// PluginsSig returns the domain revision signal for plugin catalog, enabled toggles, and integrations.
func (s *Store) PluginsSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.pluginsSig == nil {
		b.pluginsSig = ui.NewSignal(b.plugins).OwnedWrite()
	}
	sig := b.pluginsSig
	b.mu.Unlock()
	return sig
}

// OverlaySig returns the domain revision signal for Lightbox, PerfHUD, and PendingInbox overlays.
func (s *Store) OverlaySig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.overlaySig == nil {
		b.overlaySig = ui.NewSignal(b.overlay).OwnedWrite()
	}
	sig := b.overlaySig
	b.mu.Unlock()
	return sig
}

// RouteSig returns the domain revision signal for ActiveRoute, ActiveSubTab, and ActivePluginPage.
func (s *Store) RouteSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.routeSig == nil {
		b.routeSig = ui.NewSignal(b.route).OwnedWrite()
	}
	sig := b.routeSig
	b.mu.Unlock()
	return sig
}

// ActiveRouteSig returns the reactive Route signal mirroring State.ActiveRoute.
func (s *Store) ActiveRouteSig() *ui.Signal[Route] {
	b := &s.signals
	b.mu.Lock()
	if b.activeRouteSig == nil {
		r := b.activeRoute
		if r == "" {
			r = RouteChat
		}
		b.activeRouteSig = ui.NewSignal(r).OwnedWrite()
	}
	sig := b.activeRouteSig
	b.mu.Unlock()
	return sig
}

// CollabSig returns the domain revision signal for Bots, BotGroups, Live2D skins/pause, and stage state.
func (s *Store) CollabSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.collabSig == nil {
		b.collabSig = ui.NewSignal(b.collab).OwnedWrite()
	}
	sig := b.collabSig
	b.mu.Unlock()
	return sig
}

// ConnectionSig returns the domain revision signal for backend connectivity, errors, and event cursor.
func (s *Store) ConnectionSig() *ui.Signal[uint64] {
	b := &s.signals
	b.mu.Lock()
	if b.connectionSig == nil {
		b.connectionSig = ui.NewSignal(b.connection).OwnedWrite()
	}
	sig := b.connectionSig
	b.mu.Unlock()
	return sig
}

// ConnectedSig returns the reactive boolean signal mirroring State.Connected.
func (s *Store) ConnectedSig() *ui.Signal[bool] {
	b := &s.signals
	b.mu.Lock()
	if b.connectedSig == nil {
		b.connectedSig = ui.NewSignal(b.connected).OwnedWrite()
	}
	sig := b.connectedSig
	b.mu.Unlock()
	return sig
}

// --- Exact Scalar Diff Detection for Store.Update ---

type lightboxDigest struct {
	open      bool
	index     int
	zoom      float32
	panX      float32
	panY      float32
	imgLen    int
	firstImg  *LightboxImage
	firstURL  string
	firstName string
}

func captureLightboxDigest(lb LightboxState) lightboxDigest {
	d := lightboxDigest{
		open:   lb.Open,
		index:  lb.Index,
		zoom:   lb.Zoom,
		panX:   lb.PanX,
		panY:   lb.PanY,
		imgLen: len(lb.Images),
	}
	if len(lb.Images) > 0 {
		d.firstImg = &lb.Images[0]
		d.firstURL = lb.Images[0].URL
		d.firstName = lb.Images[0].Name
	}
	return d
}

type toastDigestEntry struct {
	id              string
	window          string
	message         string
	kind            ToastKind
	expiresUnixNano int64
	paused          bool
	pausedRemaining int64
	target          ToastTarget
}

type toastsDigest struct {
	count int
	items [8]toastDigestEntry
}

func captureToastsDigest(toasts []Toast) toastsDigest {
	d := toastsDigest{count: len(toasts)}
	n := len(toasts)
	if n > len(d.items) {
		n = len(d.items)
	}
	for i := 0; i < n; i++ {
		t := toasts[i]
		d.items[i] = toastDigestEntry{
			id:              t.ID,
			window:          t.Window,
			message:         t.Message,
			kind:            t.Kind,
			expiresUnixNano: t.ExpiresAt.UnixNano(),
			paused:          t.Paused,
			pausedRemaining: int64(t.PausedRemaining),
			target:          t.Target,
		}
	}
	return d
}

type exactStateDigest struct {
	dark                 bool
	activeSessionKey     string
	lastActiveSessionKey string
	activeRoute          Route
	activeSubTab         string
	activePluginPage     ActivePluginPage
	connected            bool
	connectionError      string
	cursor               int64
	resyncRequired       bool
	platformTag          string
	meetingRecording     bool
	pendingInboxCount    int
	perfHUDVisible       bool
	groupsBusy           bool
	collabStageCollapsed bool
	live2DPaused         bool
	selectedBotID        string
	selectedBotGroupID   string
	lightbox             lightboxDigest
	toasts               toastsDigest
}

func captureExactStateDigest(st *State) exactStateDigest {
	return exactStateDigest{
		dark:                 st.Dark,
		activeSessionKey:     st.ActiveSessionKey,
		lastActiveSessionKey: st.LastActiveSessionKey,
		activeRoute:          st.ActiveRoute,
		activeSubTab:         st.ActiveSubTab,
		activePluginPage:     st.ActivePluginPage,
		connected:            st.Connected,
		connectionError:      st.ConnectionError,
		cursor:               st.Cursor,
		resyncRequired:       st.ResyncRequired,
		platformTag:          st.PlatformTag,
		meetingRecording:     st.MeetingRecording,
		pendingInboxCount:    st.PendingInboxCount,
		perfHUDVisible:       st.PerfHUDVisible,
		groupsBusy:           st.GroupsBusy,
		collabStageCollapsed: st.CollabStageCollapsed,
		live2DPaused:         st.Live2DPaused,
		selectedBotID:        st.SelectedBotID,
		selectedBotGroupID:   st.SelectedBotGroupID,
		lightbox:             captureLightboxDigest(st.Lightbox),
		toasts:               captureToastsDigest(st.Toasts),
	}
}

func diffExactStateDomains(prev, cur exactStateDigest, sidecarMutated, composerMutated bool) SignalDomain {
	var d SignalDomain
	if prev.dark != cur.dark {
		d |= DomainTheme
	}
	if prev.activeSessionKey != cur.activeSessionKey {
		d |= DomainActiveSession | DomainSidebar | DomainSidecar | DomainMessages | DomainComposer | DomainDrafts
	} else if prev.lastActiveSessionKey != cur.lastActiveSessionKey {
		d |= DomainActiveSession
	}
	if prev.activeRoute != cur.activeRoute || prev.activeSubTab != cur.activeSubTab || prev.activePluginPage != cur.activePluginPage {
		d |= DomainRoute | DomainSidebar
		if prev.activePluginPage != cur.activePluginPage {
			d |= DomainPlugins
		}
		if prev.activeRoute == RouteNoosphere || cur.activeRoute == RouteNoosphere {
			d |= DomainNoosphere
		}
		if prev.activeRoute == RouteMeetings || cur.activeRoute == RouteMeetings {
			d |= DomainMeetings
		}
	}
	if prev.connected != cur.connected ||
		prev.connectionError != cur.connectionError ||
		prev.cursor != cur.cursor ||
		prev.resyncRequired != cur.resyncRequired ||
		prev.platformTag != cur.platformTag {
		d |= DomainConnection
	}
	if prev.meetingRecording != cur.meetingRecording {
		d |= DomainMeetings | DomainSidebar
	}
	if prev.pendingInboxCount != cur.pendingInboxCount {
		d |= DomainOverlay | DomainSidebar
	}
	if prev.perfHUDVisible != cur.perfHUDVisible || prev.lightbox != cur.lightbox {
		d |= DomainOverlay
	}
	if prev.toasts != cur.toasts {
		d |= DomainToasts
	}
	if sidecarMutated {
		d |= DomainSidecar
	}
	if composerMutated {
		d |= DomainComposer | DomainDrafts
	}
	if prev.groupsBusy != cur.groupsBusy {
		d |= DomainCollab | DomainSidebar
	}
	if prev.collabStageCollapsed != cur.collabStageCollapsed ||
		prev.live2DPaused != cur.live2DPaused ||
		prev.selectedBotID != cur.selectedBotID ||
		prev.selectedBotGroupID != cur.selectedBotGroupID {
		d |= DomainCollab
	}
	return d
}

// --- Component-Local Reactive Revision Helper ---

// LocalRev wraps a monotonic *ui.Signal[uint64] for component-local mutable state
// (mutex-guarded fetch caches, view models, form states) with thread-safe coalesced
// UI-thread notifications via AttachUIContext/Notify or PostBump.
type LocalRev struct {
	mu     sync.Mutex
	target uint64
	sig    *ui.Signal[uint64]
	ctxs   map[*ui.Context]*attachedUIContext
}

// NewLocalRev creates a new component-local reactive revision counter.
func NewLocalRev() *LocalRev {
	return &LocalRev{}
}

// Sig returns the underlying *ui.Signal[uint64] (lazily initialized to the current target).
func (r *LocalRev) Sig() *ui.Signal[uint64] {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.sig == nil {
		r.sig = ui.NewSignal(r.target).OwnedWrite()
	}
	sig := r.sig
	r.mu.Unlock()
	return sig
}

// Get reads the revision signal and subscribes the active binding, memo, effect, or Dynamic.
func (r *LocalRev) Get() uint64 {
	if r == nil {
		return 0
	}
	return r.Sig().Get()
}

// Track reads the revision signal to subscribe the enclosing binding/Dynamic without using the value.
func (r *LocalRev) Track() {
	if r == nil {
		return
	}
	_ = r.Sig().Get()
}

// Peek reads the revision signal without subscribing.
func (r *LocalRev) Peek() uint64 {
	if r == nil {
		return 0
	}
	return r.Sig().Peek()
}

// Version returns the latest target revision count safely from any goroutine.
func (r *LocalRev) Version() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	v := r.target
	r.mu.Unlock()
	return v
}

// Bump increments the revision synchronously on the UI thread (use in handlers and Watch apply).
func (r *LocalRev) Bump() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	r.target++
	next := r.target
	if r.sig == nil {
		r.sig = ui.NewSignal(next).OwnedWrite()
		r.mu.Unlock()
		return next
	}
	sig := r.sig
	r.mu.Unlock()
	sig.Set(next)
	return next
}

// Notify increments the revision safely from ANY goroutine and schedules a coalesced
// Flush on every UI context registered via AttachUIContext.
func (r *LocalRev) Notify() uint64 {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	r.target++
	next := r.target
	var toPost []*ui.Context
	for c, entry := range r.ctxs {
		if !entry.posted {
			entry.posted = true
			toPost = append(toPost, c)
		}
	}
	r.mu.Unlock()
	for _, c := range toPost {
		ctx := c
		ctx.Post(func() {
			r.flushForContext(ctx)
		})
	}
	return next
}

// PostBump increments the revision safely from ANY goroutine and posts a Flush to c
// (coalescing if c is already attached, or falling back to Notify if c is nil).
func (r *LocalRev) PostBump(c *ui.Context) {
	if r == nil {
		return
	}
	if c == nil {
		r.Notify()
		return
	}
	r.mu.Lock()
	r.target++
	if entry, ok := r.ctxs[c]; ok {
		if entry.posted {
			r.mu.Unlock()
			return
		}
		entry.posted = true
		r.mu.Unlock()
		c.Post(func() {
			r.flushForContext(c)
		})
		return
	}
	r.mu.Unlock()
	c.Post(func() {
		r.Flush()
	})
}

// AttachUIContext registers c for coalesced Notify() flushes and returns an idempotent detach func.
func (r *LocalRev) AttachUIContext(c *ui.Context) (detach func()) {
	if r == nil || c == nil {
		return func() {}
	}
	r.mu.Lock()
	if r.ctxs == nil {
		r.ctxs = make(map[*ui.Context]*attachedUIContext, 2)
	}
	wasEmpty := len(r.ctxs) == 0
	entry, exists := r.ctxs[c]
	if exists {
		entry.refs++
	} else {
		entry = &attachedUIContext{ctx: c, refs: 1}
		r.ctxs[c] = entry
	}
	target := r.target
	sig := r.sig
	needPost := false
	if sig != nil && !wasEmpty && !entry.posted {
		entry.posted = true
		needPost = true
	}
	r.mu.Unlock()

	if sig != nil {
		if wasEmpty {
			sig.Set(target)
		} else if needPost {
			c.Post(func() {
				r.flushForContext(c)
			})
		}
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			if e, ok := r.ctxs[c]; ok {
				e.refs--
				if e.refs <= 0 {
					delete(r.ctxs, c)
				}
			}
			r.mu.Unlock()
		})
	}
}

// BindUIContext attaches c and registers detach with ui.OnCleanup.
func (r *LocalRev) BindUIContext(c *ui.Context) {
	if r == nil || c == nil {
		return
	}
	ui.OnCleanup(r.AttachUIContext(c))
}

// Flush synchronizes the underlying signal to the latest target on the UI thread.
func (r *LocalRev) Flush() {
	if r == nil {
		return
	}
	r.mu.Lock()
	target := r.target
	sig := r.sig
	r.mu.Unlock()
	if sig != nil {
		sig.Set(target)
	}
}

func (r *LocalRev) flushForContext(c *ui.Context) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if entry, ok := r.ctxs[c]; ok {
		entry.posted = false
	}
	target := r.target
	sig := r.sig
	r.mu.Unlock()
	if sig != nil {
		sig.Set(target)
	}
}
