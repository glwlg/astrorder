// Package shareinbox provides the global native Braun Share Inbox routing modal
// (1:1 parity with frontend/src/features/share/ShareInboxModal.tsx) shared across
// Desktop (Workbench) and iOS Mobile (MobileApp).
package shareinbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const maxIngestFileBytes = 25 * 1024 * 1024

// Callbacks connects routing actions from the ShareInboxModal back to the host shell.
type Callbacks struct {
	OnOpenSession   func(agentID, sessionID string)
	OnOpenTodos     func()
	OnOpenNoosphere func(realmID string)
	OnInvalidate    func()
	OnItemChanged   func()
}

type createdSessionCacheEntry struct {
	session            api.Session
	requestedWorkspace string
}

// Modal manages incoming external shares (Windows ShareTarget / WeChat forward / iOS Open-In-App)
// and renders the floating Braun routing modal overlay.
type Modal struct {
	store *state.Store
	cb    Callbacks
	rev   *state.LocalRev

	mu               sync.RWMutex
	client           *api.Client
	queue            []api.ShareInboxItem
	activeIndex      int
	opened           bool
	submitting       bool
	lastErr          string
	lastFetchAt      time.Time
	seenItemIDs      map[string]struct{}
	shownNoticeIDs   map[string]struct{}
	realms           []api.NoosphereRealm
	concierge        *api.ConciergeLiveState
	noosphereLoading bool
	noosphereLoaded  bool
	// Tracks sessions already created per share inbox item so retrying a failed
	// SendMessage reuses the session instead of leaking duplicate orphan sessions.
	createdSessions map[string]createdSessionCacheEntry

	// UI-thread interactive form state (synced whenever syncedItemID != activeItem.ID)
	syncedItemID       string
	destination        string // session | new_session | noosphere | todo
	selectedFileIDs    map[string]bool
	selectedSessionKey string
	newAgentID         string
	noosphereAction    string // session | archive
	noosphereRealmID   string
	noosphereMode      string // memory | knowledge
	todoPriority       string // high | medium | low

	// Reactive form text signals bound directly to ui.TextInput / ui.TextArea.
	editedBodySig           *ui.Signal[string]
	sessionQuerySig         *ui.Signal[string]
	instructionSig          *ui.Signal[string]
	newWorkspaceSig         *ui.Signal[string]
	newSessionTitleSig      *ui.Signal[string]
	noosphereInstructionSig *ui.Signal[string]
	noosphereTitleSig       *ui.Signal[string]
	noosphereTagsSig        *ui.Signal[string]
	todoTextSig             *ui.Signal[string]
	todoDueDateSig          *ui.Signal[string]
	todoNoteSig             *ui.Signal[string]
}

// NewModal constructs a global ShareInboxModal bound to store, client, and host callbacks.
func NewModal(store *state.Store, client *api.Client, cb Callbacks) *Modal {
	m := &Modal{
		store:           store,
		client:          client,
		cb:              cb,
		rev:             state.NewLocalRev(),
		seenItemIDs:     make(map[string]struct{}),
		shownNoticeIDs:  make(map[string]struct{}),
		selectedFileIDs: make(map[string]bool),
		createdSessions: make(map[string]createdSessionCacheEntry),
		destination:     "session",
		noosphereAction: "session",
		noosphereMode:   "memory",
		todoPriority:    "medium",
	}
	m.initFormSignals()
	return m
}

func (m *Modal) initFormSignals() {
	if m.editedBodySig == nil {
		m.editedBodySig = ui.NewSignal("").OwnedWrite()
	}
	if m.sessionQuerySig == nil {
		m.sessionQuerySig = ui.NewSignal("").OwnedWrite()
	}
	if m.instructionSig == nil {
		m.instructionSig = ui.NewSignal("").OwnedWrite()
	}
	if m.newWorkspaceSig == nil {
		m.newWorkspaceSig = ui.NewSignal("").OwnedWrite()
	}
	if m.newSessionTitleSig == nil {
		m.newSessionTitleSig = ui.NewSignal("").OwnedWrite()
	}
	if m.noosphereInstructionSig == nil {
		m.noosphereInstructionSig = ui.NewSignal("").OwnedWrite()
	}
	if m.noosphereTitleSig == nil {
		m.noosphereTitleSig = ui.NewSignal("").OwnedWrite()
	}
	if m.noosphereTagsSig == nil {
		m.noosphereTagsSig = ui.NewSignal("").OwnedWrite()
	}
	if m.todoTextSig == nil {
		m.todoTextSig = ui.NewSignal("").OwnedWrite()
	}
	if m.todoDueDateSig == nil {
		m.todoDueDateSig = ui.NewSignal("").OwnedWrite()
	}
	if m.todoNoteSig == nil {
		m.todoNoteSig = ui.NewSignal("").OwnedWrite()
	}
}

func (m *Modal) localRev() *state.LocalRev {
	m.mu.Lock()
	if m.rev == nil {
		m.rev = state.NewLocalRev()
	}
	r := m.rev
	m.mu.Unlock()
	return r
}

// SetClient updates the API client used for share-inbox operations (e.g. after LAN/WAN route switch).
func (m *Modal) SetClient(cl *api.Client) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.client = cl
	m.noosphereLoaded = false
	m.mu.Unlock()
}

func (m *Modal) getClient() *api.Client {
	m.mu.RLock()
	cl := m.client
	m.mu.RUnlock()
	return cl
}

func (m *Modal) invalidate() {
	if m == nil {
		return
	}
	m.localRev().Notify()
	if m.cb.OnInvalidate != nil {
		m.cb.OnInvalidate()
	}
}

// IsOpen reports whether the share routing modal is currently visible.
func (m *Modal) IsOpen() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	open := m.opened && len(m.queue) > 0
	m.mu.RUnlock()
	return open
}

// Close hides the modal without dismissing pending items on the server.
func (m *Modal) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.opened = false
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()
}

// EnqueueItem adds or moves an incoming share item to the front of the queue and opens the modal.
func (m *Modal) EnqueueItem(item api.ShareInboxItem) {
	if m == nil || strings.TrimSpace(item.ID) == "" {
		return
	}
	needNoo := false
	m.mu.Lock()
	m.seenItemIDs[item.ID] = struct{}{}
	next := make([]api.ShareInboxItem, 0, len(m.queue)+1)
	next = append(next, item)
	for _, existing := range m.queue {
		if existing.ID != item.ID {
			next = append(next, existing)
		}
	}
	m.queue = next
	m.activeIndex = 0
	m.opened = true
	m.lastErr = ""
	if !m.noosphereLoaded && !m.noosphereLoading {
		m.noosphereLoading = true
		needNoo = true
	}
	m.mu.Unlock()

	if needNoo {
		go m.loadNoosphereMeta()
	}
	if m.cb.OnItemChanged != nil {
		m.cb.OnItemChanged()
	}
	m.invalidate()
}

// PresentNotice surfaces a backend share-inbox operational notice (e.g. WeChat self-heal) once.
func (m *Modal) PresentNotice(notice *api.ShareInboxNotice) {
	if m == nil || notice == nil || strings.TrimSpace(notice.ID) == "" || strings.TrimSpace(notice.Message) == "" {
		return
	}
	m.mu.Lock()
	if _, already := m.shownNoticeIDs[notice.ID]; already {
		m.mu.Unlock()
		return
	}
	m.shownNoticeIDs[notice.ID] = struct{}{}
	m.mu.Unlock()

	if m.store != nil {
		kind := state.ToastWarning
		if notice.Repaired {
			kind = state.ToastSuccess
		}
		msg := strings.TrimSpace(notice.Message)
		if title := strings.TrimSpace(notice.Title); title != "" && !strings.Contains(msg, title) {
			msg = title + "：" + msg
		}
		m.store.PushToast(msg, kind, 8*time.Second)
	}
	m.invalidate()
}

// HandleEvent consumes real-time WebSocket/SSE share_inbox.received and share_inbox.notice events.
// Returns true when ev belonged to share_inbox.
func (m *Modal) HandleEvent(ev api.EventEnvelope) bool {
	if m == nil {
		return false
	}
	switch ev.Type {
	case "share_inbox.received":
		if len(ev.Data) > 0 {
			var wrapped struct {
				Item *api.ShareInboxItem `json:"item"`
			}
			if json.Unmarshal(ev.Data, &wrapped) == nil && wrapped.Item != nil && strings.TrimSpace(wrapped.Item.ID) != "" {
				m.EnqueueItem(*wrapped.Item)
				return true
			}
		}
		m.LoadPending(true)
		return true
	case "share_inbox.notice":
		if len(ev.Data) > 0 {
			var wrapped struct {
				Notice *api.ShareInboxNotice `json:"notice"`
			}
			if json.Unmarshal(ev.Data, &wrapped) == nil && wrapped.Notice != nil && wrapped.Notice.ID != "" {
				m.PresentNotice(wrapped.Notice)
				return true
			}
			var direct api.ShareInboxNotice
			if json.Unmarshal(ev.Data, &direct) == nil && direct.ID != "" && direct.Message != "" {
				m.PresentNotice(&direct)
			}
		}
		return true
	default:
		return false
	}
}

// LoadPending queries GET /api/v1/share-inbox?status=pending and opens the modal if fresh items exist.
func (m *Modal) LoadPending(force bool) {
	if m == nil {
		return
	}
	cl := m.getClient()
	if cl == nil {
		return
	}
	if base, _ := cl.Endpoint(); strings.TrimSpace(base) == "" {
		return
	}

	now := time.Now()
	m.mu.Lock()
	if !force && !m.lastFetchAt.IsZero() && now.Sub(m.lastFetchAt) < 2500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	m.lastFetchAt = now
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.ListShareInbox(ctx, "pending")
		if err != nil {
			return
		}
		if res.Notice != nil {
			m.PresentNotice(res.Notice)
		}
		var fresh []api.ShareInboxItem
		needNoo := false
		m.mu.Lock()
		existingIDs := make(map[string]struct{}, len(m.queue))
		for _, q := range m.queue {
			existingIDs[q.ID] = struct{}{}
		}
		for _, it := range res.Items {
			if strings.TrimSpace(it.ID) == "" {
				continue
			}
			if _, seen := m.seenItemIDs[it.ID]; seen && !force {
				continue
			}
			m.seenItemIDs[it.ID] = struct{}{}
			if _, inQ := existingIDs[it.ID]; !inQ {
				fresh = append(fresh, it)
			}
		}
		if len(fresh) > 0 {
			m.queue = append(fresh, m.queue...)
			m.activeIndex = 0
			m.opened = true
			m.lastErr = ""
			if !m.noosphereLoaded && !m.noosphereLoading {
				m.noosphereLoading = true
				needNoo = true
			}
		}
		m.mu.Unlock()

		if needNoo {
			go m.loadNoosphereMeta()
		}
		if len(fresh) > 0 {
			if m.cb.OnItemChanged != nil {
				m.cb.OnItemChanged()
			}
			m.invalidate()
		}
	}()
}

// IngestFile reads a local/staged file (e.g. from iOS "Open in Astrorder") and posts it to
// POST /api/v1/share-inbox/ingest, opening the routing modal immediately on success.
func (m *Modal) IngestFile(ctx context.Context, sourceApp, filePath string) {
	if m == nil {
		return
	}
	cl := m.getClient()
	if cl == nil {
		if m.store != nil {
			m.store.PushToast("尚未连接服务端，无法转发文件", state.ToastWarning, 3500*time.Millisecond)
		}
		return
	}
	cleanPath := strings.TrimSpace(filePath)
	if cleanPath == "" {
		return
	}
	go func() {
		removeStaged := false
		defer func() {
			if removeStaged && strings.Contains(cleanPath, "astrorder-incoming-share") {
				_ = os.Remove(cleanPath)
			}
		}()
		fi, statErr := os.Stat(cleanPath)
		if statErr != nil || fi.IsDir() || !fi.Mode().IsRegular() {
			if m.store != nil {
				m.store.PushToast("无法读取待转发文件", state.ToastError, 3500*time.Millisecond)
			}
			return
		}
		if fi.Size() <= 0 {
			removeStaged = true
			if m.store != nil {
				m.store.PushToast("待转发文件为空", state.ToastWarning, 3500*time.Millisecond)
			}
			return
		}
		if fi.Size() > maxIngestFileBytes {
			removeStaged = true
			if m.store != nil {
				m.store.PushToast("文件超过 25MB 转发限制", state.ToastWarning, 3500*time.Millisecond)
			}
			return
		}
		f, openErr := os.Open(cleanPath)
		if openErr != nil {
			if m.store != nil {
				m.store.PushToast("无法读取待转发文件", state.ToastError, 3500*time.Millisecond)
			}
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxIngestFileBytes+1))
		_ = f.Close()
		if err != nil || len(data) == 0 {
			if m.store != nil {
				m.store.PushToast("无法读取待转发文件", state.ToastError, 3500*time.Millisecond)
			}
			return
		}
		if len(data) > maxIngestFileBytes {
			removeStaged = true
			if m.store != nil {
				m.store.PushToast("文件超过 25MB 转发限制", state.ToastWarning, 3500*time.Millisecond)
			}
			return
		}
		displayName := stripStagingPrefix(filepath.Base(cleanPath))
		mediaType := mime.TypeByExtension(strings.ToLower(filepath.Ext(displayName)))
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		if sourceApp == "" {
			sourceApp = "iOS 外部应用"
		}
		reqCtx := ctx
		if reqCtx == nil {
			reqCtx = context.Background()
		}
		reqCtx, cancel := context.WithTimeout(reqCtx, 30*time.Second)
		defer cancel()
		item, err := cl.IngestShareInboxFile(reqCtx, sourceApp, displayName, displayName, mediaType, data)
		if err != nil {
			if m.store != nil {
				m.store.PushToast("转发文件失败："+err.Error(), state.ToastError, 4*time.Second)
			}
			return
		}
		removeStaged = true
		if item.ID != "" {
			m.EnqueueItem(item)
		} else {
			m.LoadPending(true)
		}
	}()
}

// IngestText posts shared text/URL (e.g. from astrorder://share?...) into POST /api/v1/share-inbox/ingest
// and opens the routing modal immediately on success.
func (m *Modal) IngestText(ctx context.Context, sourceApp, title, text, shareURL string) {
	if m == nil {
		return
	}
	cl := m.getClient()
	if cl == nil {
		if m.store != nil {
			m.store.PushToast("尚未连接服务端，无法转发内容", state.ToastWarning, 3500*time.Millisecond)
		}
		return
	}
	if strings.TrimSpace(title) == "" && strings.TrimSpace(text) == "" && strings.TrimSpace(shareURL) == "" {
		return
	}
	if sourceApp == "" {
		sourceApp = "iOS 快捷转发"
	}
	go func() {
		reqCtx := ctx
		if reqCtx == nil {
			reqCtx = context.Background()
		}
		reqCtx, cancel := context.WithTimeout(reqCtx, 15*time.Second)
		defer cancel()
		item, err := cl.IngestShareInboxText(reqCtx, sourceApp, title, text, shareURL)
		if err != nil {
			if m.store != nil {
				m.store.PushToast("转发内容失败："+err.Error(), state.ToastError, 4*time.Second)
			}
			return
		}
		if item.ID != "" {
			m.EnqueueItem(item)
		} else {
			m.LoadPending(true)
		}
	}()
}

func (m *Modal) loadNoosphereMeta() {
	cl := m.getClient()
	if cl == nil {
		m.mu.Lock()
		m.noosphereLoading = false
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ov, ovErr := cl.GetNoosphereOverview(ctx, "")
	cs, csErr := cl.GetConciergeState(ctx)

	m.mu.Lock()
	m.noosphereLoading = false
	if ovErr == nil || csErr == nil {
		m.noosphereLoaded = true
	}
	if ovErr == nil {
		realms := make([]api.NoosphereRealm, 0, len(ov.Realms))
		for _, r := range ov.Realms {
			if !r.Archived {
				realms = append(realms, r)
			}
		}
		m.realms = realms
	}
	if csErr == nil {
		cp := cs
		m.concierge = &cp
	}
	m.mu.Unlock()
	m.invalidate()
}

// View renders the global ShareInboxModal overlay when open.
// Pass compact=true on iOS Mobile viewports and compact=false on Desktop viewports.
func (m *Modal) View(pal theme.Palette, compact bool) {
	c := ui.Current()
	if m == nil || c == nil {
		return
	}
	m.initFormSignals()
	rev := m.localRev()
	rev.BindUIContext(c)
	if m.store != nil {
		m.store.BindUIContext(c)
	}

	isOpen := ui.NewMemo(func() bool {
		_ = rev.Sig().Get()
		return m.IsOpen()
	})

	ui.Show(isOpen, func() {
		ui.Overlay(func() {
			m.renderOverlay(c, rev, pal, compact)
		})
	})
}

func (m *Modal) renderOverlay(c *ui.Context, rev *state.LocalRev, basePal theme.Palette, compact bool) {
	sizeReader := c.Size()
	safeReader := c.SafeArea()

	scrimInsets := func() (padTop, padRight, padBottom, padLeft float32, isCompact bool) {
		sz := sizeReader.Get()
		sa := safeReader.Get()
		isCompact = compact || (sz.Width > 0 && sz.Width < 560)
		if isCompact {
			padTop = max(float32(10), sa.Top+8)
			padBottom = max(float32(10), sa.Bottom+8)
			padLeft = max(float32(10), sa.Left+10)
			padRight = max(float32(10), sa.Right+10)
			return
		}
		padTop = max(float32(24), sa.Top+16)
		padBottom = max(float32(24), sa.Bottom+16)
		padLeft = max(float32(24), sa.Left+16)
		padRight = max(float32(24), sa.Right+16)
		return
	}

	scrim := ui.Box().Key("share-modal-scrim").
		Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Padding(func() style.Edges {
				pt, pr, pb, pl, _ := scrimInsets()
				return style.Pad(pt, pr, pb, pl)
			}),
			style.Background(style.RGBA(12, 13, 18, 0.46)),
			style.Align(style.Center),
			style.Justify(style.Center),
		).
		Modal().
		OverlayShortcut(0, ui.KeyEscape, func() {
			m.Close()
		}).
		OverlayShortcut(0, ui.KeyBack, func() {
			m.Close()
		})

	modalWAttr := style.Width(func() float32 {
		sz := sizeReader.Get()
		_, pr, _, pl, isCompact := scrimInsets()
		vw := sz.Width
		if vw <= 0 {
			if compact {
				return 360
			}
			return 660
		}
		availW := max(float32(240), vw-pl-pr)
		if isCompact {
			return availW
		}
		return min(float32(660), availW)
	})
	maxHAttr := style.MaxHeight(func() float32 {
		sz := sizeReader.Get()
		pt, _, pb, _, isCompact := scrimInsets()
		vh := sz.Height
		if vh <= 0 {
			if compact {
				return 640
			}
			return 720
		}
		availH := vh - pt - pb
		if availH < 180 {
			sa := safeReader.Get()
			availH = max(float32(160), vh-sa.Top-sa.Bottom-8)
		}
		if !isCompact && availH > 720 {
			return 720
		}
		return availH
	})

	type shareSyncKey struct {
		rev         uint64
		sessionsVer uint64
		nooVer      uint64
	}
	ui.Watch(func() shareSyncKey {
		k := shareSyncKey{rev: rev.Sig().Get()}
		if m.store != nil {
			k.sessionsVer = m.store.SessionsSig().Get()
			k.nooVer = m.store.NoosphereSig().Get()
		}
		return k
	}, func(_, _ shareSyncKey) {
		m.mu.RLock()
		if !m.opened || len(m.queue) == 0 {
			m.mu.RUnlock()
			return
		}
		idx := m.activeIndex
		if idx < 0 || idx >= len(m.queue) {
			idx = 0
		}
		active := m.queue[idx]
		realms := append([]api.NoosphereRealm(nil), m.realms...)
		var concierge *api.ConciergeLiveState
		if m.concierge != nil {
			cp := *m.concierge
			concierge = &cp
		}
		m.mu.RUnlock()

		m.syncFormForItem(active, realms, concierge)
		sessions, agents, projects, _ := m.collectStoreCatalog()
		if len(realms) == 0 && m.store != nil {
			m.store.Read(func(st *state.State) {
				for _, r := range st.Noosphere.Glance.Realms {
					if !r.Archived {
						realms = append(realms, r)
					}
				}
			})
		}
		if m.selectedSessionKey == "" && len(sessions) > 0 {
			m.selectedSessionKey = sessions[0].Key()
		}
		if m.newAgentID == "" && len(agents) > 0 {
			m.newAgentID = agents[0].ID
		}
		if m.newWorkspaceSig.Peek() == "" && len(projects) > 0 {
			m.newWorkspaceSig.Set(projects[0].Workspace)
		}
		if m.noosphereRealmID == "" && len(realms) > 0 {
			m.noosphereRealmID = pickPreferredRealmID(realms, concierge)
		}
	})

	scrim.Children(func() {
		ui.Dynamic(func() {
			_ = rev.Sig().Get()
			pal := basePal
			if m.store != nil {
				_ = m.store.SessionsSig().Get()
				_ = m.store.NoosphereSig().Get()
				pal = theme.For(m.store.DarkSig().Get())
			}

			m.mu.RLock()
			if !m.opened || len(m.queue) == 0 {
				m.mu.RUnlock()
				return
			}
			queue := append([]api.ShareInboxItem(nil), m.queue...)
			idx := m.activeIndex
			if idx < 0 || idx >= len(queue) {
				idx = 0
			}
			submitting := m.submitting
			lastErr := m.lastErr
			realms := append([]api.NoosphereRealm(nil), m.realms...)
			var concierge *api.ConciergeLiveState
			if m.concierge != nil {
				cp := *m.concierge
				concierge = &cp
			}
			m.mu.RUnlock()

			active := queue[idx]

			// Collect sessions, agents, and projects from Store
			sessions, agents, projects, liveLinks := m.collectStoreCatalog()
			if len(realms) == 0 && m.store != nil {
				m.store.Read(func(st *state.State) {
					for _, r := range st.Noosphere.Glance.Realms {
						if !r.Archived {
							realms = append(realms, r)
						}
					}
				})
			}
			if m.selectedSessionKey == "" && len(sessions) > 0 {
				m.selectedSessionKey = sessions[0].Key()
			}
			if m.newAgentID == "" && len(agents) > 0 {
				m.newAgentID = agents[0].ID
			}
			if m.noosphereRealmID == "" && len(realms) > 0 {
				m.noosphereRealmID = pickPreferredRealmID(realms, concierge)
			}

			card := ui.Column().Key("share-modal-card").
				Style(
					modalWAttr,
					maxHAttr,
					style.Radius(14),
					style.Background(pal.CardBg),
					style.BorderWidth(1),
					style.BorderColor(pal.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 42, Spread: -6, Color: style.RGBA(0, 0, 0, 0.34)}),
				).
				Role(ui.RoleDialog).
				Label("外部转发内容")

			card.Children(func() {
				// 1. Header Bar
				m.renderHeader(pal, rev, active, idx, len(queue))

				// 2. Scrollable Body
				ui.ScrollView().Key("share-modal-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(14, 16, 16, 16), style.Gap(12)).
							Children(func() {
								if lastErr != "" {
									ui.Row().
										Style(
											style.Width(style.Fill),
											style.Padding(8, 10),
											style.Radius(8),
											style.Background(pal.RedSoft),
											style.BorderWidth(1),
											style.BorderColor(pal.Red.Alpha(0.35)),
											style.Gap(6),
											style.Align(style.Center),
										).
										Children(func() {
											if ic := theme.Icon("alert-triangle"); ic != nil {
												ui.Icon(ic).Style(style.FontSize(13), style.TextColor(pal.Red), style.NoShrink(true))
											}
											ui.Text(lastErr).Style(style.FontSize(12), style.TextColor(pal.Red), style.Grow(1))
										})
								}

								// Editable content preview
								m.renderContentSection(pal, rev, active)

								// Destination segmented tabs
								m.renderDestinationTabs(pal, rev)

								// Destination-specific panel
								switch m.destination {
								case "new_session":
									m.renderNewSessionPanel(pal, rev, agents, projects)
								case "noosphere":
									m.renderNoospherePanel(pal, rev, realms, concierge, sessions, liveLinks)
								case "todo":
									m.renderTodoPanel(pal, rev)
								default:
									m.renderExistingSessionPanel(pal, rev, sessions)
								}
							})
					})

				// 3. Footer Action Bar
				m.renderFooter(pal, active, submitting, realms, concierge, sessions, liveLinks)
			})
		})
	})
}

func (m *Modal) renderHeader(pal theme.Palette, rev *state.LocalRev, active api.ShareInboxItem, idx, total int) {
	sourceLabel := strings.TrimSpace(active.SourceApp)
	if sourceLabel == "" {
		sourceLabel = "外部共享"
	}
	cleanedTitle := cleanShareTitle(active.Title)

	ui.Row().Key("share-modal-header").
		Style(
			style.Width(style.Fill),
			style.Padding(12, 16),
			style.Gap(8),
			style.Align(style.Center),
			style.BorderColor(pal.Border),
			style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0),
		).
		Children(func() {
			if ic := theme.Icon("handoff"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(16), style.TextColor(pal.Orange), style.NoShrink(true))
			}
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
				ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("收到外部转发").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
					shareBadge(sourceLabel, pal.Orange, pal.OrangeSoft)
					if len(active.Files) > 0 {
						shareBadge(fmt.Sprintf("%d 个文件", len(active.Files)), pal.Blue, pal.BlueSoft)
					}
				})
				if cleanedTitle != "" {
					ui.Text(cleanedTitle).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})

			if total > 1 {
				ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					shareBtn(pal, "share-prev", "chevron-left", "", false, false, 26).Label("上一条转发").OnClick(func() {
						m.mu.Lock()
						if len(m.queue) > 0 {
							if m.activeIndex > 0 {
								m.activeIndex--
							} else {
								m.activeIndex = len(m.queue) - 1
							}
						}
						m.mu.Unlock()
						rev.Bump()
					})
					ui.Textf("%d/%d", idx+1, total).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Muted), style.SingleLine(true))
					shareBtn(pal, "share-next", "chevron-right", "", false, false, 26).Label("下一条转发").OnClick(func() {
						m.mu.Lock()
						if len(m.queue) > 0 {
							m.activeIndex = (m.activeIndex + 1) % len(m.queue)
						}
						m.mu.Unlock()
						rev.Bump()
					})
				})
			}

			closeBtn := shareBtn(pal, "share-close-x", "x", "", false, false, 26).Label("关闭转发弹窗")
			closeBtn.OnClick(func() {
				m.Close()
			})
		})
}

func (m *Modal) renderContentSection(pal theme.Palette, rev *state.LocalRev, active api.ShareInboxItem) {
	ui.Column().Key("share-content-sec").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text("转发正文").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
			if strings.TrimSpace(active.ExtractedText) != "" {
				shareBadge("已自动提取压缩包聊天记录", pal.Emerald, pal.EmeraldSoft)
			}
		})
		ui.TextArea(m.editedBodySig).
			Placeholder("可在此编辑或补充转发文本内容…").
			Key("share-body-input-"+active.ID).
			Style(
				style.PlaceholderColor(pal.Subtle),
				style.Width(style.Fill),
				style.Height(82),
				style.Padding(8, 10),
				style.Radius(8),
				style.Background(pal.WellBg),
				style.BorderWidth(1),
				style.BorderColor(pal.Border),
				style.FontSize(12.5),
				style.TextColor(pal.Ink),
			).
			Label("转发正文内容")

		if len(active.Files) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				selCnt := 0
				for _, f := range active.Files {
					if m.selectedFileIDs[f.ID] {
						selCnt++
					}
				}
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Textf("附带文件（已选 %d/%d）", selCnt, len(active.Files)).Style(style.FontSize(12), style.FontWeight(640), style.TextColor(pal.Ink))
					ui.Box().Style(style.Grow(1))
					shareBtn(pal, "share-files-all", "", "全选", false, false, 22).OnClick(func() {
						for _, f := range active.Files {
							m.selectedFileIDs[f.ID] = true
						}
						rev.Bump()
					})
					shareBtn(pal, "share-files-none", "", "清空", false, false, 22).OnClick(func() {
						for _, f := range active.Files {
							m.selectedFileIDs[f.ID] = false
						}
						rev.Bump()
					})
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
					for _, f := range active.Files {
						f := f
						checked := m.selectedFileIDs[f.ID]
						bg, bd := pal.WellBg, pal.Border
						if checked {
							bg, bd = pal.OrangeSoft, pal.Orange.Alpha(0.65)
						}
						chip := ui.ButtonBase().Key("share-file-"+f.ID).
							Style(
								style.Padding(5, 9),
								style.Gap(6),
								style.Radius(8),
								style.Align(style.Center),
								style.Background(bg),
								style.BorderWidth(1),
								style.BorderColor(bd),
								style.Cursor(style.CursorPointer),
								style.Hover(style.BorderColor(pal.BorderStrong)),
							).
							Label("选择文件 " + f.Name)
						chip.Children(func() {
							mark := "○"
							markCol := pal.Subtle
							if checked {
								mark = "✓"
								markCol = pal.Orange
							}
							ui.Text(mark).Style(style.FontSize(11), style.FontWeight(700), style.TextColor(markCol), style.SingleLine(true))
							ui.Text(truncateRunes(f.Name, 32)).Style(style.FontSize(11.5), style.FontWeight(580), style.TextColor(pal.Ink), style.SingleLine(true))
							if f.Size > 0 {
								ui.Text(formatFileSize(f.Size)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
							if f.FromArchive {
								shareBadge("已解压", pal.Emerald, pal.EmeraldSoft)
							}
						})
						chip.OnClick(func() {
							m.selectedFileIDs[f.ID] = !checked
							rev.Bump()
						})
					}
				})
			})
		}
	})
}

func (m *Modal) renderDestinationTabs(pal theme.Palette, rev *state.LocalRev) {
	tabs := []struct{ id, label string }{
		{"session", "发给已有会话"},
		{"new_session", "新建会话"},
		{"noosphere", "转入识海"},
		{"todo", "加入个人待办"},
	}
	ui.Row().Key("share-dest-tabs").
		Style(
			style.Width(style.Fill),
			style.Padding(3, 3),
			style.Gap(4),
			style.Radius(9),
			style.Background(pal.WellBg),
			style.BorderWidth(1),
			style.BorderColor(pal.Border),
			style.Wrap(true),
		).
		Children(func() {
			for _, t := range tabs {
				t := t
				active := m.destination == t.id
				fg := pal.Muted
				w := 540
				attrs := []style.Attr{
					style.Grow(1),
					style.Height(30),
					style.Padding(0, 10),
					style.Radius(7),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if active {
					attrs = append(attrs,
						style.Background(pal.CardBg),
						style.BorderWidth(1),
						style.BorderColor(pal.BorderStrong),
					)
					fg = pal.Ink
					w = 660
				} else {
					attrs = append(attrs,
						style.Hover(style.Background(pal.CardHover)),
						style.Pressed(style.Background(pal.CardBg)),
					)
				}
				btn := ui.ButtonBase().Key("share-dest-" + t.id).
					Style(attrs...).
					Role(ui.RoleTab).
					Label(t.label)
				btn.Children(func() {
					ui.Text(t.label).Style(style.FontSize(12), style.FontWeight(style.Weight(w)), style.TextColor(fg), style.SingleLine(true))
				})
				btn.OnClick(func() {
					if m.destination != t.id {
						m.destination = t.id
						rev.Bump()
					}
				})
			}
		})
}

func (m *Modal) renderExistingSessionPanel(pal theme.Palette, rev *state.LocalRev, sessions []api.Session) {
	ui.Column().Key("share-panel-session").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		shareInput(pal, "share-sess-search", m.sessionQuerySig, "搜索目标会话名称、项目或工作目录…")

		// Only the filtered session list re-runs as the user types in the search box,
		// keeping focus and caret steady in share-sess-search.
		ui.Dynamic(func() {
			q := strings.ToLower(strings.TrimSpace(m.sessionQuerySig.Get()))
			filtered := make([]api.Session, 0, min(len(sessions), 20))
			for _, s := range sessions {
				if q != "" {
					hay := strings.ToLower(s.Title + " " + s.ID + " " + s.Workspace + " " + s.AgentID + " " + s.ProjectName)
					if !strings.Contains(hay, q) {
						continue
					}
				}
				filtered = append(filtered, s)
				if len(filtered) >= 20 {
					break
				}
			}

			if len(filtered) == 0 {
				ui.Box().Style(
					style.Width(style.Fill),
					style.Padding(14, 12),
					style.Radius(8),
					style.Background(pal.WellBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Align(style.Center),
					style.Justify(style.Center),
				).Children(func() {
					ui.Text("没有匹配的活跃会话，可切换到「新建会话」").Style(style.FontSize(12), style.TextColor(pal.Subtle))
				})
				return
			}

			ui.ScrollView().Key("share-sess-list").
				Style(
					style.Width(style.Fill),
					style.MaxHeight(168),
					style.Radius(8),
					style.Background(pal.WellBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
				).
				Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(4), style.Gap(3)).Children(func() {
						for _, s := range filtered {
							s := s
							key := s.Key()
							sel := m.selectedSessionKey == key
							title := strings.TrimSpace(s.Title)
							if title == "" {
								title = s.ID
							}
							attrs := []style.Attr{
								style.Width(style.Fill),
								style.Padding(7, 10),
								style.Gap(8),
								style.Radius(7),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if sel {
								attrs = append(attrs,
									style.Background(pal.OrangeSoft),
									style.BorderWidth(1),
									style.BorderColor(pal.Orange.Alpha(0.6)),
								)
							} else {
								attrs = append(attrs,
									style.Hover(style.Background(pal.CardHover)),
									style.Pressed(style.Background(pal.CardBg)),
								)
							}
							row := ui.ButtonBase().Key("share-sess-row-" + key).
								Style(attrs...).
								Label("选择会话 " + title)
							row.Children(func() {
								dotCol := pal.Subtle
								if sel {
									dotCol = pal.Orange
								} else if s.Status == "running" {
									dotCol = pal.Emerald
								}
								theme.StatusDot(dotCol, 6.5)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
									sub := strings.TrimSpace(s.ProjectName)
									if sub == "" {
										sub = strings.TrimSpace(s.Workspace)
									}
									if s.AgentID != "" {
										if sub != "" {
											sub = s.AgentID + " · " + sub
										} else {
											sub = s.AgentID
										}
									}
									if sub != "" {
										ui.Text(sub).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
									}
								})
							})
							row.OnClick(func() {
								if m.selectedSessionKey != key {
									m.selectedSessionKey = key
									rev.Bump()
								}
							})
						}
					})
				})
		})

		shareInput(pal, "share-sess-instr", m.instructionSig, "附加处理要求（可选，如：帮我提炼要点并整理成待办）…")
	})
}

func (m *Modal) renderNewSessionPanel(pal theme.Palette, rev *state.LocalRev, agents []api.Agent, projects []api.Project) {
	ui.Column().Key("share-panel-new-session").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		if len(agents) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("选择智能体").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Muted))
				ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
					for _, ag := range agents {
						ag := ag
						name := strings.TrimSpace(ag.Name)
						if name == "" {
							name = ag.ID
						}
						sharePill(pal, "share-ag-"+ag.ID, name, m.newAgentID == ag.ID).OnClick(func() {
							if m.newAgentID != ag.ID {
								m.newAgentID = ag.ID
								rev.Bump()
							}
						})
					}
				})
			})
		}

		if len(projects) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("快捷选择工作区").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Muted))
				ui.Dynamic(func() {
					curWS := m.newWorkspaceSig.Get()
					ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
						for i, pr := range projects {
							if i >= 6 {
								break
							}
							pr := pr
							lbl := strings.TrimSpace(pr.ProjectName)
							if lbl == "" {
								lbl = filepath.Base(strings.ReplaceAll(pr.Workspace, `\`, "/"))
							}
							sharePill(pal, fmt.Sprintf("share-proj-%d", i), lbl, curWS == pr.Workspace).OnClick(func() {
								m.newWorkspaceSig.Set(pr.Workspace)
							})
						}
					})
				})
			})
		}

		shareInput(pal, "share-new-ws", m.newWorkspaceSig, "工作目录路径（可选）")
		shareInput(pal, "share-new-title", m.newSessionTitleSig, "新会话标题")
		shareInput(pal, "share-new-instr", m.instructionSig, "附加处理要求（可选）…")
	})
}

func (m *Modal) renderNoospherePanel(
	pal theme.Palette,
	rev *state.LocalRev,
	realms []api.NoosphereRealm,
	concierge *api.ConciergeLiveState,
	sessions []api.Session,
	liveLinks []api.NoosphereLiveSessionLink,
) {
	ui.Column().Key("share-panel-noosphere").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		if len(realms) > 0 {
			ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true), style.Align(style.Center)).Children(func() {
				ui.Text("所属领域").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Muted))
				for _, rm := range realms {
					rm := rm
					sharePill(pal, "share-rm-"+rm.ID, rm.Name, m.noosphereRealmID == rm.ID).OnClick(func() {
						if m.noosphereRealmID != rm.ID {
							m.noosphereRealmID = rm.ID
							rev.Bump()
						}
					})
				}
			})
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			sharePill(pal, "share-noo-act-sess", "发给本域识海会话", m.noosphereAction != "archive").OnClick(func() {
				if m.noosphereAction != "session" {
					m.noosphereAction = "session"
					rev.Bump()
				}
			})
			sharePill(pal, "share-noo-act-arch", "直接归档入库", m.noosphereAction == "archive").OnClick(func() {
				if m.noosphereAction != "archive" {
					m.noosphereAction = "archive"
					rev.Bump()
				}
			})
		})

		if m.noosphereAction != "archive" {
			aid, sid, title := resolveBoundNoosphereSession(m.noosphereRealmID, realms, concierge, sessions, liveLinks)
			ui.Row().
				Style(
					style.Width(style.Fill),
					style.Padding(8, 10),
					style.Radius(8),
					style.Background(pal.WellBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Align(style.Center),
					style.Gap(8),
				).
				Children(func() {
					if aid != "" && sid != "" {
						theme.StatusDot(pal.Emerald, 6.5)
						ui.Text("目标识海会话："+title).Style(style.FontSize(12), style.FontWeight(620), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
					} else {
						theme.StatusDot(pal.Amber, 6.5)
						ui.Text("当前领域尚未绑定识海会话，可改用「直接归档入库」").Style(style.FontSize(12), style.TextColor(pal.Muted), style.Grow(1))
					}
				})
			shareInput(pal, "share-noo-instr", m.noosphereInstructionSig, "对识海助手的补充说明（可选）…")
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				sharePill(pal, "share-noo-mem", "记入记忆 (L1)", m.noosphereMode != "knowledge").OnClick(func() {
					if m.noosphereMode != "memory" {
						m.noosphereMode = "memory"
						rev.Bump()
					}
				})
				sharePill(pal, "share-noo-kn", "沉淀经验 (L2)", m.noosphereMode == "knowledge").OnClick(func() {
					if m.noosphereMode != "knowledge" {
						m.noosphereMode = "knowledge"
						rev.Bump()
					}
				})
			})
			shareInput(pal, "share-noo-title", m.noosphereTitleSig, "归档标题")
			shareInput(pal, "share-noo-tags", m.noosphereTagsSig, "标签（逗号分隔，可选）")
		}
	})
}

func (m *Modal) renderTodoPanel(pal theme.Palette, rev *state.LocalRev) {
	ui.Column().Key("share-panel-todo").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		shareInput(pal, "share-todo-text", m.todoTextSig, "待办标题")
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Text("优先级").Style(style.FontSize(11.5), style.FontWeight(620), style.TextColor(pal.Muted))
			for _, pr := range []struct{ id, label string }{
				{"high", "高"},
				{"medium", "中"},
				{"low", "低"},
			} {
				pr := pr
				sharePill(pal, "share-prio-"+pr.id, pr.label, m.todoPriority == pr.id).OnClick(func() {
					if m.todoPriority != pr.id {
						m.todoPriority = pr.id
						rev.Bump()
					}
				})
			}
			ui.Box().Style(style.Width(138)).Children(func() {
				shareInput(pal, "share-todo-due", m.todoDueDateSig, "截止 YYYY-MM-DD")
			})
		})
		ui.TextArea(m.todoNoteSig).
			Placeholder("待办备注内容（可选）…").
			Key("share-todo-note").
			Style(
				style.PlaceholderColor(pal.Subtle),
				style.Width(style.Fill),
				style.Height(64),
				style.Padding(8, 10),
				style.Radius(8),
				style.Background(pal.WellBg),
				style.BorderWidth(1),
				style.BorderColor(pal.Border),
				style.FontSize(12),
				style.TextColor(pal.Ink),
			).
			Label("待办备注")
	})
}

func (m *Modal) renderFooter(
	pal theme.Palette,
	active api.ShareInboxItem,
	submitting bool,
	realms []api.NoosphereRealm,
	concierge *api.ConciergeLiveState,
	sessions []api.Session,
	liveLinks []api.NoosphereLiveSessionLink,
) {
	ui.Row().Key("share-modal-footer").
		Style(
			style.Width(style.Fill),
			style.Padding(10, 16),
			style.Gap(8),
			style.Align(style.Center),
			style.BorderColor(pal.Border),
			style.NoShrink(true),
			style.Wrap(true),
			style.BorderWidth(1, 0, 0, 0),
		).
		Children(func() {
			shareBtn(pal, "share-dismiss-item", "x", "忽略此条", false, submitting, 30).OnClick(func() {
				if !submitting {
					m.dismissActiveItem(active.ID)
				}
			})
			shareBtn(pal, "share-later", "", "稍后处理", false, submitting, 30).OnClick(func() {
				if !submitting {
					m.Close()
				}
			})
			ui.Box().Style(style.Grow(1))

			switch m.destination {
			case "new_session":
				lbl := "创建并发送"
				if submitting {
					lbl = "发送中…"
				}
				shareBtn(pal, "share-submit-new-sess", "paper-plane", lbl, true, submitting, 30).OnClick(func() {
					if !submitting {
						m.routeToNewSession(active)
					}
				})
			case "noosphere":
				if m.noosphereAction == "archive" {
					lbl := "归档入识海"
					if submitting {
						lbl = "保存中…"
					}
					shareBtn(pal, "share-submit-noo-arch", "check", lbl, true, submitting, 30).OnClick(func() {
						if !submitting {
							m.routeToNoosphereArchive(active)
						}
					})
				} else {
					aid, sid, _ := resolveBoundNoosphereSession(m.noosphereRealmID, realms, concierge, sessions, liveLinks)
					disabled := submitting || aid == ""
					shareBtn(pal, "share-fill-noo-sess", "", "填入输入框", false, disabled, 30).OnClick(func() {
						if !disabled {
							m.routeToSession(active, aid, sid, m.noosphereInstructionSig.Peek(), false)
						}
					})
					lbl := "发给识海会话"
					if submitting {
						lbl = "发送中…"
					}
					shareBtn(pal, "share-send-noo-sess", "paper-plane", lbl, true, disabled, 30).OnClick(func() {
						if !disabled {
							m.routeToSession(active, aid, sid, m.noosphereInstructionSig.Peek(), true)
						}
					})
				}
			case "todo":
				lbl := "加入待办"
				if submitting {
					lbl = "保存中…"
				}
				shareBtn(pal, "share-submit-todo", "check", lbl, true, submitting, 30).OnClick(func() {
					if !submitting {
						m.routeToTodo(active)
					}
				})
			default:
				aid, sid := splitScopeKey(m.selectedSessionKey)
				disabled := submitting || aid == ""
				shareBtn(pal, "share-fill-sess", "", "填入输入框", false, disabled, 30).OnClick(func() {
					if !disabled {
						m.routeToSession(active, aid, sid, m.instructionSig.Peek(), false)
					}
				})
				lbl := "立即发送"
				if submitting {
					lbl = "发送中…"
				}
				shareBtn(pal, "share-send-sess", "paper-plane", lbl, true, disabled, 30).OnClick(func() {
					if !disabled {
						m.routeToSession(active, aid, sid, m.instructionSig.Peek(), true)
					}
				})
			}
		})
}

func (m *Modal) syncFormForItem(item api.ShareInboxItem, realms []api.NoosphereRealm, concierge *api.ConciergeLiveState) {
	if m.syncedItemID == item.ID {
		return
	}
	m.syncedItemID = item.ID
	body := buildInitialBody(item)
	suggested := suggestTitle(item, body)
	m.editedBodySig.Set(body)
	m.selectedFileIDs = make(map[string]bool, len(item.Files))
	for _, id := range defaultSelectedFileIDs(item.Files) {
		m.selectedFileIDs[id] = true
	}
	m.instructionSig.Set("")
	m.noosphereInstructionSig.Set("")
	m.newSessionTitleSig.Set(suggested)
	m.noosphereTitleSig.Set(suggested)
	m.todoTextSig.Set(suggested)
	m.todoNoteSig.Set(body)
	m.todoPriority = "medium"
	m.todoDueDateSig.Set("")
	if m.noosphereRealmID == "" && len(realms) > 0 {
		m.noosphereRealmID = pickPreferredRealmID(realms, concierge)
	}
}

func (m *Modal) selectedFiles(item api.ShareInboxItem) []string {
	ids := make([]string, 0, len(item.Files))
	for _, f := range item.Files {
		if m.selectedFileIDs[f.ID] {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

func (m *Modal) finishItem(itemID, toastMsg string) {
	m.mu.Lock()
	m.submitting = false
	m.lastErr = ""
	delete(m.createdSessions, itemID)
	next := make([]api.ShareInboxItem, 0, len(m.queue))
	for _, q := range m.queue {
		if q.ID != itemID {
			next = append(next, q)
		}
	}
	m.queue = next
	if m.activeIndex >= len(m.queue) {
		m.activeIndex = max(0, len(m.queue)-1)
	}
	if len(m.queue) == 0 {
		m.opened = false
	}
	m.mu.Unlock()

	if toastMsg != "" && m.store != nil {
		m.store.PushToast(toastMsg, state.ToastSuccess, 2800*time.Millisecond)
	}
	if m.cb.OnItemChanged != nil {
		m.cb.OnItemChanged()
	}
	m.invalidate()
}

func (m *Modal) failSubmit(errMsg string) {
	m.mu.Lock()
	m.submitting = false
	m.lastErr = errMsg
	m.mu.Unlock()
	if m.store != nil {
		m.store.PushToast(errMsg, state.ToastError, 3500*time.Millisecond)
	}
	m.invalidate()
}

func (m *Modal) dismissActiveItem(itemID string) {
	cl := m.getClient()
	if cl == nil {
		m.finishItem(itemID, "已忽略该条转发")
		return
	}
	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.DismissShareInboxItemWithStatus(ctx, itemID, "dismissed", ""); err != nil {
			m.failSubmit("忽略转发失败：" + err.Error())
			return
		}
		m.finishItem(itemID, "已忽略该条转发")
	}()
}

func (m *Modal) routeToSession(item api.ShareInboxItem, agentID, sessionID, instr string, sendNow bool) {
	cl := m.getClient()
	if cl == nil {
		m.failSubmit("未连接服务端")
		return
	}
	fileIDs := m.selectedFiles(item)
	text := composeSessionText(item, m.editedBodySig.Peek(), instr)

	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		var promoted []api.Attachment
		if len(fileIDs) > 0 {
			atts, err := cl.PromoteShareInboxAttachments(ctx, item.ID, fileIDs...)
			if err != nil {
				m.failSubmit("转存附件失败：" + err.Error())
				return
			}
			promoted = atts
		}

		if sendNow {
			attIDs := make([]string, 0, len(promoted))
			for _, a := range promoted {
				if a.ID != "" {
					attIDs = append(attIDs, a.ID)
				}
			}
			if _, err := cl.SendMessage(ctx, api.SendMessageRequest{
				AgentID:       agentID,
				SessionID:     sessionID,
				Text:          text,
				AttachmentIDs: attIDs,
			}); err != nil {
				m.failSubmit("发送到会话失败：" + err.Error())
				return
			}
			_ = cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "session:"+agentID+"::"+sessionID)
			if m.cb.OnOpenSession != nil {
				m.cb.OnOpenSession(agentID, sessionID)
			}
			m.finishItem(item.ID, "已发送到目标会话")
			return
		}

		// Fill composer mode: navigate & write draft FIRST, and only dismiss on server afterwards
		// so a failed write or missing store never silently drops the share inbox item.
		if m.store == nil {
			m.failSubmit("无法写入目标会话输入框")
			return
		}
		if m.cb.OnOpenSession != nil {
			m.cb.OnOpenSession(agentID, sessionID)
		}
		m.store.UpdateDomains(state.DomainComposer, func(st *state.State) {
			if strings.TrimSpace(st.Composer.Input) != "" && strings.TrimSpace(text) != "" {
				st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + text
			} else if text != "" {
				st.Composer.Input = text
			}
			for _, att := range promoted {
				st.Composer.Attachments = append(st.Composer.Attachments, state.ComposerAttachment{
					Key:        "share-" + att.ID,
					Attachment: att,
				})
			}
		})
		if dErr := cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "session_draft:"+agentID+"::"+sessionID); dErr != nil {
			m.store.PushToast("已填入输入框，但标记转发状态失败："+dErr.Error(), state.ToastWarning, 3500*time.Millisecond)
		}
		m.finishItem(item.ID, "已填入会话输入框")
	}()
}

func (m *Modal) routeToNewSession(item api.ShareInboxItem) {
	cl := m.getClient()
	if cl == nil {
		m.failSubmit("未连接服务端")
		return
	}
	agentID := strings.TrimSpace(m.newAgentID)
	if agentID == "" {
		m.failSubmit("请先选择一个可用智能体")
		return
	}
	ws := strings.TrimSpace(m.newWorkspaceSig.Peek())
	title := strings.TrimSpace(m.newSessionTitleSig.Peek())
	fileIDs := m.selectedFiles(item)
	text := composeSessionText(item, m.editedBodySig.Peek(), m.instructionSig.Peek())

	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		// Promote attachments BEFORE creating a new session so promotion failures never leave orphan empty sessions.
		var attIDs []string
		if len(fileIDs) > 0 {
			atts, pErr := cl.PromoteShareInboxAttachments(ctx, item.ID, fileIDs...)
			if pErr != nil {
				m.failSubmit("转存附件失败：" + pErr.Error())
				return
			}
			for _, a := range atts {
				if a.ID != "" {
					attIDs = append(attIDs, a.ID)
				}
			}
		}

		// Reuse an already-created session for this item on retry (e.g. if SendMessage previously failed)
		// to prevent leaking duplicate orphan sessions.
		m.mu.RLock()
		prevCreated, hasPrev := m.createdSessions[item.ID]
		m.mu.RUnlock()
		var created api.Session
		if hasPrev && prevCreated.session.ID != "" && prevCreated.session.AgentID == agentID &&
			(prevCreated.requestedWorkspace == ws || strings.TrimSpace(prevCreated.session.Workspace) == ws) {
			created = prevCreated.session
		} else {
			var err error
			created, err = cl.CreateSession(ctx, api.CreateSessionRequest{
				AgentID:   agentID,
				Workspace: ws,
				Title:     title,
			})
			if err != nil {
				m.failSubmit("创建会话失败：" + err.Error())
				return
			}
			m.mu.Lock()
			if m.createdSessions == nil {
				m.createdSessions = make(map[string]createdSessionCacheEntry)
			}
			m.createdSessions[item.ID] = createdSessionCacheEntry{
				session:            created,
				requestedWorkspace: ws,
			}
			m.mu.Unlock()
			if m.store != nil {
				m.store.UpdateDomains(state.DomainSessions, func(st *state.State) {
					st.Sessions[created.Key()] = created
				})
			}
		}

		if _, err := cl.SendMessage(ctx, api.SendMessageRequest{
			AgentID:       created.AgentID,
			SessionID:     created.ID,
			Text:          text,
			AttachmentIDs: attIDs,
		}); err != nil {
			m.failSubmit("发送消息到新会话失败：" + err.Error())
			return
		}
		_ = cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "new_session:"+created.AgentID+"::"+created.ID)
		if m.cb.OnOpenSession != nil {
			m.cb.OnOpenSession(created.AgentID, created.ID)
		}
		m.finishItem(item.ID, "已创建新会话并发送")
	}()
}

func (m *Modal) routeToNoosphereArchive(item api.ShareInboxItem) {
	cl := m.getClient()
	if cl == nil {
		m.failSubmit("未连接服务端")
		return
	}
	realmID := strings.TrimSpace(m.noosphereRealmID)
	title := strings.TrimSpace(m.noosphereTitleSig.Peek())
	body := strings.TrimSpace(m.editedBodySig.Peek())
	if title == "" {
		title = suggestTitle(item, body)
	}
	if body == "" {
		body = title
	}
	mode := m.noosphereMode
	var tags []string
	for _, t := range strings.FieldsFunc(m.noosphereTagsSig.Peek(), func(r rune) bool { return r == ',' || r == '，' || r == ';' }) {
		if s := strings.TrimSpace(t); s != "" {
			tags = append(tags, s)
		}
	}

	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if mode == "knowledge" {
			_, err := cl.UpsertNoosphereKnowledge(ctx, api.NoosphereKnowledgeItem{
				RealmID:   realmID,
				Kind:      "reference",
				Title:     title,
				Summary:   truncateRunes(body, 140),
				L0Summary: truncateRunes(body, 140),
				Content:   body,
				Body:      body,
				Tags:      tags,
				Status:    "active",
			})
			if err != nil {
				m.failSubmit("沉淀到识海经验库失败：" + err.Error())
				return
			}
		} else {
			_, err := cl.CaptureNoosphereMemory(ctx, api.NoosphereCaptureRequest{
				RealmID: realmID,
				Kind:    "insight",
				Title:   title,
				Content: body,
				Tags:    tags,
			})
			if err != nil {
				m.failSubmit("记入识海记忆失败：" + err.Error())
				return
			}
		}
		_ = cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "noosphere:"+mode+":"+realmID)
		m.finishItem(item.ID, "已归档入识海")
		if m.cb.OnOpenNoosphere != nil {
			m.cb.OnOpenNoosphere(realmID)
		}
	}()
}

func (m *Modal) routeToTodo(item api.ShareInboxItem) {
	cl := m.getClient()
	if cl == nil {
		m.failSubmit("未连接服务端")
		return
	}
	text := strings.TrimSpace(m.todoTextSig.Peek())
	if text == "" {
		text = suggestTitle(item, m.editedBodySig.Peek())
	}
	prio := m.todoPriority
	if prio == "" {
		prio = "medium"
	}
	due := strings.TrimSpace(m.todoDueDateSig.Peek())
	note := strings.TrimSpace(m.todoNoteSig.Peek())

	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := cl.CreateTodo(ctx, api.OfficeTodoItem{
			Text:     text,
			Status:   "open",
			Priority: prio,
			DueDate:  due,
			Note:     note,
		}); err != nil {
			m.failSubmit("创建个人待办失败：" + err.Error())
			return
		}
		_ = cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "todo")
		m.finishItem(item.ID, "已加入个人待办")
		if m.cb.OnOpenTodos != nil {
			m.cb.OnOpenTodos()
		}
	}()
}

func (m *Modal) collectStoreCatalog() ([]api.Session, []api.Agent, []api.Project, []api.NoosphereLiveSessionLink) {
	if m.store == nil {
		return nil, nil, nil, nil
	}
	var sessions []api.Session
	var agents []api.Agent
	var projects []api.Project
	var liveLinks []api.NoosphereLiveSessionLink
	m.store.Read(func(st *state.State) {
		for _, s := range st.Sessions {
			if !s.Archived && !state.IsHiddenRailSession(s) {
				sessions = append(sessions, s)
			}
		}
		for _, a := range st.Agents {
			agents = append(agents, a)
		}
		seenWS := make(map[string]struct{})
		for _, pr := range st.Projects {
			ws := strings.TrimSpace(pr.Workspace)
			if ws == "" {
				continue
			}
			if _, ok := seenWS[ws]; ok {
				continue
			}
			seenWS[ws] = struct{}{}
			projects = append(projects, pr)
		}
		liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Glance.LiveSessions...)
		if st.Noosphere.Overview != nil && len(liveLinks) == 0 {
			liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Overview.LiveSessions...)
		}
	})
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt != sessions[j].UpdatedAt {
			return sessions[i].UpdatedAt > sessions[j].UpdatedAt
		}
		return sessions[i].ID < sessions[j].ID
	})
	sort.Slice(agents, func(i, j int) bool {
		ar := agents[i].Status == "ready"
		br := agents[j].Status == "ready"
		if ar != br {
			return ar
		}
		return agents[i].Name < agents[j].Name
	})
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].ProjectName < projects[j].ProjectName
	})
	return sessions, agents, projects, liveLinks
}

// --- Pure Helpers (1:1 ShareInboxModal.tsx) ---

var placeholderShareTitles = map[string]bool{
	"win32 transfertarget sample": true,
	"transfertarget sample":       true,
	"win32 sharetarget sample":    true,
	"sharetarget sample":          true,
	"share target sample":         true,
}

func cleanShareTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if placeholderShareTitles[strings.ToLower(trimmed)] {
		return ""
	}
	return trimmed
}

func buildInitialBody(item api.ShareInboxItem) string {
	var parts []string
	if ex := strings.TrimSpace(item.ExtractedText); ex != "" {
		parts = append(parts, ex)
	} else if tx := strings.TrimSpace(item.Text); tx != "" {
		parts = append(parts, tx)
	}
	if u := strings.TrimSpace(item.URL); u != "" {
		found := false
		for _, p := range parts {
			if strings.Contains(p, u) {
				found = true
				break
			}
		}
		if !found {
			parts = append(parts, u)
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

func isMeaningfulLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	// Skip bare timestamps like 2026-12-29 09:14:59 or 09:14
	allTime := true
	for _, r := range trimmed {
		if !(unicode.IsDigit(r) || r == '-' || r == '/' || r == ':' || r == ' ' || r == '年' || r == '月' || r == '日') {
			allTime = false
			break
		}
	}
	if allTime {
		return false
	}
	wordRunes := 0
	for _, r := range trimmed {
		if unicode.Is(unicode.Han, r) || unicode.IsLetter(r) || unicode.IsDigit(r) {
			wordRunes++
		}
	}
	return wordRunes >= 2
}

func suggestTitle(item api.ShareInboxItem, body string) string {
	if cleaned := cleanShareTitle(item.Title); cleaned != "" {
		return truncateRunes(cleaned, 80)
	}
	var innerFiles []api.ShareInboxFile
	for _, f := range item.Files {
		if f.FromArchive || !strings.HasSuffix(strings.ToLower(f.Name), ".zip") {
			innerFiles = append(innerFiles, f)
		}
	}
	meaningful := ""
	for _, line := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		if isMeaningfulLine(line) {
			meaningful = strings.TrimSpace(line)
			break
		}
	}
	src := strings.TrimSpace(item.SourceApp)
	if src == "" {
		src = "外部共享"
	}
	if len(innerFiles) > 0 && meaningful != "" {
		return truncateRunes(innerFiles[0].Name+" · "+meaningful, 80)
	}
	if len(innerFiles) > 0 {
		return truncateRunes(src+"："+innerFiles[0].Name, 80)
	}
	if meaningful != "" {
		return truncateRunes(meaningful, 80)
	}
	if len(item.Files) > 0 {
		return truncateRunes(src+"："+item.Files[0].Name, 80)
	}
	return src + "内容"
}

func defaultSelectedFileIDs(files []api.ShareInboxFile) []string {
	if len(files) == 0 {
		return nil
	}
	hasExtracted := false
	for _, f := range files {
		if f.FromArchive {
			hasExtracted = true
			break
		}
	}
	if hasExtracted {
		var inner []string
		for _, f := range files {
			if f.FromArchive || !strings.HasSuffix(strings.ToLower(f.Name), ".zip") {
				inner = append(inner, f.ID)
			}
		}
		if len(inner) > 0 {
			return inner
		}
	}
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.ID)
	}
	return out
}

func composeSessionText(item api.ShareInboxItem, body, instruction string) string {
	sourceLabel := "外部转发内容"
	if s := strings.TrimSpace(item.SourceApp); s != "" {
		sourceLabel = "来自 " + s + " 的转发"
	}
	var blocks []string
	if instr := strings.TrimSpace(instruction); instr != "" {
		blocks = append(blocks, instr)
	}
	cleanedTitle := cleanShareTitle(item.Title)
	if tb := strings.TrimSpace(body); tb != "" {
		header := "[" + sourceLabel + "]"
		if cleanedTitle != "" {
			header = "[" + sourceLabel + " · " + cleanedTitle + "]"
		}
		blocks = append(blocks, header+"\n"+tb)
	} else if len(blocks) == 0 {
		blocks = append(blocks, "["+sourceLabel+"] 请查看附带的文件。")
	}
	return strings.Join(blocks, "\n\n")
}

func stripStagingPrefix(name string) string {
	if len(name) > 9 && name[8] == '-' {
		isHex := true
		for i := 0; i < 8; i++ {
			ch := name[i]
			if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
				isHex = false
				break
			}
		}
		if isHex {
			return name[9:]
		}
	}
	return name
}

func splitScopeKey(raw string) (string, string) {
	if a, b, ok := strings.Cut(raw, "::"); ok {
		return a, b
	}
	if a, b, ok := strings.Cut(raw, ":"); ok {
		return a, b
	}
	return "", ""
}

func pickPreferredRealmID(realms []api.NoosphereRealm, cs *api.ConciergeLiveState) string {
	if cs != nil && strings.TrimSpace(cs.ActiveRealmID) != "" {
		for _, r := range realms {
			if r.ID == cs.ActiveRealmID {
				return r.ID
			}
		}
	}
	for _, r := range realms {
		if r.ID == "realm_work" || strings.EqualFold(r.Slug, "work") {
			return r.ID
		}
	}
	if len(realms) > 0 {
		return realms[0].ID
	}
	return ""
}

func resolveBoundNoosphereSession(
	realmID string,
	realms []api.NoosphereRealm,
	cs *api.ConciergeLiveState,
	sessions []api.Session,
	liveLinks []api.NoosphereLiveSessionLink,
) (agentID, sessionID, title string) {
	found := api.ResolveNoosphereChatSession(sessions, realms, cs, realmID)
	if found != nil && found.AgentID != "" && found.ID != "" {
		t := strings.TrimSpace(found.Title)
		if t == "" && cs != nil {
			if realmID != "" && cs.RealmSessionTitles != nil {
				t = strings.TrimSpace(cs.RealmSessionTitles[realmID])
			}
			if t == "" {
				t = strings.TrimSpace(cs.StewardSessionTitle)
			}
		}
		if t == "" {
			t = found.ID
		}
		return found.AgentID, found.ID, t
	}

	// Fallback to live Noosphere session links (matching target realm first).
	wantRealm := strings.TrimSpace(realmID)
	var fallback *api.NoosphereLiveSessionLink
	for i := range liveLinks {
		lk := liveLinks[i]
		aid := strings.TrimSpace(lk.AgentID)
		sid := strings.TrimSpace(lk.SessionID)
		if aid == "" || sid == "" {
			if a2, s2 := splitScopeKey(lk.Key); a2 != "" && s2 != "" {
				aid, sid = a2, s2
			}
		}
		if aid == "" || sid == "" {
			continue
		}
		if wantRealm != "" && strings.TrimSpace(lk.RealmID) == wantRealm {
			t := strings.TrimSpace(lk.Title)
			if t == "" {
				t = sid
			}
			return aid, sid, t
		}
		if fallback == nil {
			lk.AgentID = aid
			lk.SessionID = sid
			cp := lk
			fallback = &cp
		}
	}
	if fallback != nil {
		t := strings.TrimSpace(fallback.Title)
		if t == "" {
			t = fallback.SessionID
		}
		return fallback.AgentID, fallback.SessionID, t
	}
	return "", "", ""
}

func formatFileSize(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	if bytes < 1024*1024 {
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024.0)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1024.0*1024.0))
}

func truncateRunes(s string, maxR int) string {
	runes := []rune(s)
	if len(runes) <= maxR || maxR <= 0 {
		return s
	}
	return string(runes[:maxR]) + "…"
}

func shareBadge(text string, fg, bg style.Color) {
	ui.Box().Style(style.Padding(2, 7), style.Radius(99), style.Background(bg), style.NoShrink(true)).Children(func() {
		ui.Text(text).Style(style.FontSize(10.5), style.FontWeight(630), style.TextColor(fg), style.SingleLine(true))
	})
}

func shareInput(pal theme.Palette, key string, val *ui.Signal[string], placeholder string) ui.Element {
	return ui.TextInput(val).
		Placeholder(placeholder).
		Key(key).
		Style(
			style.PlaceholderColor(pal.Subtle),
			style.Width(style.Fill),
			style.Height(32),
			style.Padding(0, 10),
			style.Radius(8),
			style.Background(pal.WellBg),
			style.BorderWidth(1),
			style.BorderColor(pal.Border),
			style.FontSize(12.5),
			style.TextColor(pal.Ink),
		).
		Label(placeholder)
}

func sharePill(pal theme.Palette, key, label string, active bool) ui.Element {
	fg := pal.Muted
	w := 520
	attrs := []style.Attr{
		style.Height(26),
		style.Padding(0, 10),
		style.Radius(99),
		style.Align(style.Center),
		style.BorderWidth(1),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if active {
		attrs = append(attrs,
			style.Background(pal.OrangeSoft),
			style.BorderColor(pal.Orange.Alpha(0.7)),
		)
		fg = pal.Orange
		w = 640
	} else {
		attrs = append(attrs,
			style.Background(pal.WellBg),
			style.BorderColor(pal.Border),
			style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
			style.Pressed(style.Background(pal.CardBg)),
		)
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Label(label)
	btn.Children(func() {
		ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(w)), style.TextColor(fg), style.SingleLine(true))
	})
	return btn
}

func shareBtn(pal theme.Palette, key, iconName, label string, primary, disabled bool, height float32) ui.Element {
	if height <= 0 {
		height = 28
	}
	fg := pal.Ink
	attrs := []style.Attr{
		style.Height(height),
		style.Padding(0, 11),
		style.Gap(5),
		style.Radius(7),
		style.Align(style.Center),
		style.NoShrink(true),
	}
	if !disabled {
		attrs = append(attrs, style.Cursor(style.CursorPointer))
	}
	if primary {
		bg := pal.Orange
		if disabled {
			bg = pal.Orange.Alpha(0.45)
		}
		attrs = append(attrs, style.Background(bg))
		if !disabled {
			attrs = append(attrs,
				style.Hover(style.Background(pal.Orange.Alpha(0.92))),
				style.Pressed(style.Background(pal.Orange.Alpha(0.84))),
			)
		}
		fg = pal.SubmitInk
	} else {
		attrs = append(attrs,
			style.Background(pal.CardBg),
			style.BorderWidth(1),
			style.BorderColor(pal.Border),
		)
		if disabled {
			fg = pal.Subtle
		} else {
			attrs = append(attrs,
				style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
				style.Pressed(style.Background(pal.WellBg), style.BorderColor(pal.BorderStrong)),
			)
		}
	}
	btn := ui.ButtonBase().Key(key).
		Style(attrs...).
		Role(ui.RoleButton).
		Label(label).
		Disabled(disabled)
	btn.Children(func() {
		if iconName != "" {
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(fg), style.NoShrink(true))
			}
		}
		if label != "" {
			w := 560
			if primary {
				w = 640
			}
			ui.Text(label).Style(style.FontSize(12), style.FontWeight(style.Weight(w)), style.TextColor(fg), style.SingleLine(true))
		}
	})
	return btn
}
