// Package shareinbox provides the global native Braun Share Inbox routing modal
// (1:1 parity with frontend/src/features/share/ShareInboxModal.tsx) shared across
// Desktop (Workbench) and iOS Mobile (MobileApp).
package shareinbox

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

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

// Modal manages incoming external shares (Windows ShareTarget / WeChat forward / iOS Open-In-App)
// and renders the floating Braun routing modal overlay.
type Modal struct {
	store *state.Store
	cb    Callbacks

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

	// UI-thread interactive form state (synced whenever syncedItemID != activeItem.ID)
	syncedItemID         string
	destination          string // session | new_session | noosphere | todo
	editedBody           string
	selectedFileIDs      map[string]bool
	sessionQuery         string
	selectedSessionKey   string
	instruction          string
	newAgentID           string
	newWorkspace         string
	newSessionTitle      string
	noosphereAction      string // session | archive
	noosphereRealmID     string
	noosphereMode        string // memory | knowledge
	noosphereTitle       string
	noosphereTags        string
	noosphereInstruction string
	todoText             string
	todoPriority         string // high | medium | low
	todoDueDate          string
	todoNote             string
}

// NewModal constructs a global ShareInboxModal bound to store, client, and host callbacks.
func NewModal(store *state.Store, client *api.Client, cb Callbacks) *Modal {
	return &Modal{
		store:           store,
		client:          client,
		cb:              cb,
		seenItemIDs:     make(map[string]struct{}),
		shownNoticeIDs:  make(map[string]struct{}),
		selectedFileIDs: make(map[string]bool),
		destination:     "session",
		noosphereAction: "session",
		noosphereMode:   "memory",
		todoPriority:    "medium",
	}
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
	if m != nil && m.cb.OnInvalidate != nil {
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
		defer func() {
			if strings.Contains(cleanPath, "astrorder-incoming-share") {
				_ = os.Remove(cleanPath)
			}
		}()
		data, err := os.ReadFile(cleanPath)
		if err != nil || len(data) == 0 {
			if m.store != nil {
				m.store.PushToast("无法读取待转发文件", state.ToastError, 3500*time.Millisecond)
			}
			return
		}
		if len(data) > maxIngestFileBytes {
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
	m.noosphereLoaded = true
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
func (m *Modal) View(c *ui.Context, pal theme.Palette, compact bool) {
	if m == nil {
		return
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
	m.syncFormForItem(active, realms, concierge)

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
	if m.newWorkspace == "" && len(projects) > 0 {
		m.newWorkspace = projects[0].Workspace
	}
	if m.noosphereRealmID == "" && len(realms) > 0 {
		m.noosphereRealmID = pickPreferredRealmID(realms, concierge)
	}

	ui.Overlay(c, func() {
		scrim := ui.Box(c.Key("share-modal-scrim")).
			Fill().
			Background(ui.RGBA(12, 13, 18, 0.46)).
			Center()
		if scrim.OverlayShortcut(0, ui.KeyEscape) || scrim.OverlayShortcut(0, ui.KeyBack) {
			m.Close()
			return
		}
		if compact {
			scrim.Padding(12, 10)
		} else {
			scrim.Padding(24, 24)
		}
		scrim.Children(func() {
			modalW := float32(660)
			maxH := float32(720)
			if compact {
				vw, vh := c.Size()
				if vw > 0 {
					modalW = vw - 20
				} else {
					modalW = 360
				}
				if vh > 0 {
					maxH = vh - 48
				} else {
					maxH = 640
				}
			}

			card := ui.Column(c.Key("share-modal-card")).
				Width(modalW).
				MaxHeight(maxH).
				Radius(14).
				Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 18, 42, -6, ui.RGBA(0, 0, 0, 0.34)).
				Role(ui.RoleDialog).
				Label("外部转发内容")

			card.Children(func() {
				// 1. Header Bar
				m.renderHeader(c, pal, active, idx, len(queue))

				// 2. Scrollable Body
				ui.Scroll(c.Key("share-modal-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c).
							FillWidth().
							Padding(14, 16, 16, 16).
							Gap(12).
							Children(func() {
								if lastErr != "" {
									ui.Row(c).
										FillWidth().
										Padding(8, 10).
										Radius(8).
										Background(pal.RedSoft).
										Border(1, pal.Red.Alpha(0.35)).
										Gap(6).
										AlignItems(ui.Center).
										Children(func() {
											if ic := theme.Icon("alert-triangle"); ic != nil {
												ui.Icon(c, ic).FontSize(13).TextColor(pal.Red).Shrink(0)
											}
											ui.Text(c, lastErr).FontSize(12).TextColor(pal.Red).Grow(1)
										})
								}

								// Editable content preview
								m.renderContentSection(c, pal, active)

								// Destination segmented tabs
								m.renderDestinationTabs(c, pal)

								// Destination-specific panel
								switch m.destination {
								case "new_session":
									m.renderNewSessionPanel(c, pal, agents, projects)
								case "noosphere":
									m.renderNoospherePanel(c, pal, realms, concierge, sessions, liveLinks)
								case "todo":
									m.renderTodoPanel(c, pal)
								default:
									m.renderExistingSessionPanel(c, pal, sessions)
								}
							})
					})

				// 3. Footer Action Bar
				m.renderFooter(c, pal, active, submitting, realms, concierge, sessions, liveLinks)
			})
		})
	})
}

func (m *Modal) renderHeader(c *ui.Context, pal theme.Palette, active api.ShareInboxItem, idx, total int) {
	sourceLabel := strings.TrimSpace(active.SourceApp)
	if sourceLabel == "" {
		sourceLabel = "外部共享"
	}
	cleanedTitle := cleanShareTitle(active.Title)

	ui.Row(c.Key("share-modal-header")).
		FillWidth().
		Padding(12, 16).
		Gap(8).
		AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			if ic := theme.Icon("handoff"); ic != nil {
				ui.Icon(c, ic).FontSize(16).TextColor(pal.Orange).Shrink(0)
			}
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "收到外部转发").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
					shareBadge(c, sourceLabel, pal.Orange, pal.OrangeSoft)
					if len(active.Files) > 0 {
						shareBadge(c, fmt.Sprintf("%d 个文件", len(active.Files)), pal.Blue, pal.BlueSoft)
					}
				})
				if cleanedTitle != "" {
					ui.Text(c, cleanedTitle).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				}
			})

			if total > 1 {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					if shareBtn(c, pal, "share-prev", "chevron-left", "", false, false, 26).Label("上一条转发").Clicked() {
						m.mu.Lock()
						if m.activeIndex > 0 {
							m.activeIndex--
						} else {
							m.activeIndex = len(m.queue) - 1
						}
						m.mu.Unlock()
					}
					ui.Text(c, fmt.Sprintf("%d/%d", idx+1, total)).Font("monospace").FontSize(11).FontWeight(650).TextColor(pal.Muted).SingleLine()
					if shareBtn(c, pal, "share-next", "chevron-right", "", false, false, 26).Label("下一条转发").Clicked() {
						m.mu.Lock()
						m.activeIndex = (m.activeIndex + 1) % len(m.queue)
						m.mu.Unlock()
					}
				})
			}

			closeBtn := shareBtn(c, pal, "share-close-x", "x", "", false, false, 26).Label("关闭转发弹窗")
			if closeBtn.Clicked() {
				m.Close()
			}
		})
}

func (m *Modal) renderContentSection(c *ui.Context, pal theme.Palette, active api.ShareInboxItem) {
	ui.Column(c.Key("share-content-sec")).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, "转发正文").FontSize(12).FontWeight(650).TextColor(pal.Ink)
			if strings.TrimSpace(active.ExtractedText) != "" {
				shareBadge(c, "已自动提取压缩包聊天记录", pal.Emerald, pal.EmeraldSoft)
			}
		})
		ui.TextArea(c.Key("share-body-input-"+active.ID), &m.editedBody).
			Placeholder("可在此编辑或补充转发文本内容…").
			PlaceholderColor(pal.Subtle).
			Label("转发正文内容").
			FillWidth().
			Height(82).
			Padding(8, 10).
			Radius(8).
			Background(pal.WellBg).
			Border(1, pal.Border).
			FontSize(12.5).
			TextColor(pal.Ink)

		if len(active.Files) > 0 {
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				selCnt := 0
				for _, f := range active.Files {
					if m.selectedFileIDs[f.ID] {
						selCnt++
					}
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, fmt.Sprintf("附带文件（已选 %d/%d）", selCnt, len(active.Files))).FontSize(12).FontWeight(640).TextColor(pal.Ink)
					ui.Box(c).Grow(1)
					if shareBtn(c, pal, "share-files-all", "", "全选", false, false, 22).Clicked() {
						for _, f := range active.Files {
							m.selectedFileIDs[f.ID] = true
						}
					}
					if shareBtn(c, pal, "share-files-none", "", "清空", false, false, 22).Clicked() {
						for _, f := range active.Files {
							m.selectedFileIDs[f.ID] = false
						}
					}
				})

				ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
					for _, f := range active.Files {
						f := f
						checked := m.selectedFileIDs[f.ID]
						chip := ui.ButtonBase(c.Key("share-file-" + f.ID)).
							Padding(5, 9).
							Gap(6).
							Radius(8).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("选择文件 " + f.Name)
						if checked {
							chip.Background(pal.OrangeSoft).Border(1, pal.Orange.Alpha(0.65))
						} else {
							chip.Background(pal.WellBg).Border(1, pal.Border)
						}
						chip.Children(func() {
							mark := "○"
							markCol := pal.Subtle
							if checked {
								mark = "✓"
								markCol = pal.Orange
							}
							ui.Text(c, mark).FontSize(11).FontWeight(700).TextColor(markCol).SingleLine()
							ui.Text(c, truncateRunes(f.Name, 32)).FontSize(11.5).FontWeight(580).TextColor(pal.Ink).SingleLine()
							if f.Size > 0 {
								ui.Text(c, formatFileSize(f.Size)).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine()
							}
							if f.FromArchive {
								shareBadge(c, "已解压", pal.Emerald, pal.EmeraldSoft)
							}
						})
						if chip.Clicked() {
							m.selectedFileIDs[f.ID] = !checked
						}
					}
				})
			})
		}
	})
}

func (m *Modal) renderDestinationTabs(c *ui.Context, pal theme.Palette) {
	tabs := []struct{ id, label string }{
		{"session", "发给已有会话"},
		{"new_session", "新建会话"},
		{"noosphere", "转入识海"},
		{"todo", "加入个人待办"},
	}
	ui.Row(c.Key("share-dest-tabs")).
		FillWidth().
		Padding(3, 3).
		Gap(4).
		Radius(9).
		Background(pal.WellBg).
		Border(1, pal.Border).
		Wrap().
		Children(func() {
			for _, t := range tabs {
				t := t
				active := m.destination == t.id
				btn := ui.ButtonBase(c.Key("share-dest-" + t.id)).
					Grow(1).
					Height(30).
					Padding(0, 10).
					Radius(7).
					Center().
					Cursor(ui.CursorPointer).
					Role(ui.RoleTab).
					Label(t.label)
				fg := pal.Muted
				w := 540
				if active {
					btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
					fg = pal.Ink
					w = 660
				} else if btn.Hovered() {
					btn.Background(pal.CardHover)
					fg = pal.Ink
				}
				btn.Children(func() {
					ui.Text(c, t.label).FontSize(12).FontWeight(w).TextColor(fg).SingleLine()
				})
				if btn.Clicked() {
					m.destination = t.id
				}
			}
		})
}

func (m *Modal) renderExistingSessionPanel(c *ui.Context, pal theme.Palette, sessions []api.Session) {
	q := strings.ToLower(strings.TrimSpace(m.sessionQuery))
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

	ui.Column(c.Key("share-panel-session")).FillWidth().Gap(8).Children(func() {
		shareInput(c, pal, "share-sess-search", &m.sessionQuery, "搜索目标会话名称、项目或工作目录…")

		if len(filtered) == 0 {
			ui.Box(c).FillWidth().Padding(14, 12).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "没有匹配的活跃会话，可切换到「新建会话」").FontSize(12).TextColor(pal.Subtle)
			})
		} else {
			ui.Scroll(c.Key("share-sess-list")).
				FillWidth().
				MaxHeight(168).
				Radius(8).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Column(c).FillWidth().Padding(4).Gap(3).Children(func() {
						for _, s := range filtered {
							s := s
							key := s.Key()
							sel := m.selectedSessionKey == key
							title := strings.TrimSpace(s.Title)
							if title == "" {
								title = s.ID
							}
							row := ui.ButtonBase(c.Key("share-sess-row-" + key)).
								FillWidth().
								Padding(7, 10).
								Gap(8).
								Radius(7).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("选择会话 " + title)
							if sel {
								row.Background(pal.OrangeSoft).Border(1, pal.Orange.Alpha(0.6))
							} else if row.Hovered() {
								row.Background(pal.CardHover)
							}
							row.Children(func() {
								dotCol := pal.Subtle
								if sel {
									dotCol = pal.Orange
								} else if s.Status == "running" {
									dotCol = pal.Emerald
								}
								theme.StatusDot(c, dotCol, 6.5)
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, title).FontSize(12.5).FontWeight(620).TextColor(pal.Ink).SingleLine().Ellipsis("…")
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
										ui.Text(c, sub).FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
									}
								})
							})
							if row.Clicked() {
								m.selectedSessionKey = key
							}
						}
					})
				})
		}

		shareInput(c, pal, "share-sess-instr", &m.instruction, "附加处理要求（可选，如：帮我提炼要点并整理成待办）…")
	})
}

func (m *Modal) renderNewSessionPanel(c *ui.Context, pal theme.Palette, agents []api.Agent, projects []api.Project) {
	ui.Column(c.Key("share-panel-new-session")).FillWidth().Gap(8).Children(func() {
		if len(agents) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "选择智能体").FontSize(11.5).FontWeight(620).TextColor(pal.Muted)
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for _, ag := range agents {
						ag := ag
						name := strings.TrimSpace(ag.Name)
						if name == "" {
							name = ag.ID
						}
						if sharePill(c, pal, "share-ag-"+ag.ID, name, m.newAgentID == ag.ID).Clicked() {
							m.newAgentID = ag.ID
						}
					}
				})
			})
		}

		if len(projects) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "快捷选择工作区").FontSize(11.5).FontWeight(620).TextColor(pal.Muted)
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for i, pr := range projects {
						if i >= 6 {
							break
						}
						pr := pr
						lbl := strings.TrimSpace(pr.ProjectName)
						if lbl == "" {
							lbl = filepath.Base(strings.ReplaceAll(pr.Workspace, `\`, "/"))
						}
						if sharePill(c, pal, fmt.Sprintf("share-proj-%d", i), lbl, m.newWorkspace == pr.Workspace).Clicked() {
							m.newWorkspace = pr.Workspace
						}
					}
				})
			})
		}

		shareInput(c, pal, "share-new-ws", &m.newWorkspace, "工作目录路径（可选）")
		shareInput(c, pal, "share-new-title", &m.newSessionTitle, "新会话标题")
		shareInput(c, pal, "share-new-instr", &m.instruction, "附加处理要求（可选）…")
	})
}

func (m *Modal) renderNoospherePanel(
	c *ui.Context,
	pal theme.Palette,
	realms []api.NoosphereRealm,
	concierge *api.ConciergeLiveState,
	sessions []api.Session,
	liveLinks []api.NoosphereLiveSessionLink,
) {
	ui.Column(c.Key("share-panel-noosphere")).FillWidth().Gap(8).Children(func() {
		if len(realms) > 0 {
			ui.Row(c).FillWidth().Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "所属领域").FontSize(11.5).FontWeight(620).TextColor(pal.Muted)
				for _, rm := range realms {
					rm := rm
					if sharePill(c, pal, "share-rm-"+rm.ID, rm.Name, m.noosphereRealmID == rm.ID).Clicked() {
						m.noosphereRealmID = rm.ID
					}
				}
			})
		}

		ui.Row(c).FillWidth().Gap(6).Children(func() {
			if sharePill(c, pal, "share-noo-act-sess", "发给本域识海会话", m.noosphereAction != "archive").Clicked() {
				m.noosphereAction = "session"
			}
			if sharePill(c, pal, "share-noo-act-arch", "直接归档入库", m.noosphereAction == "archive").Clicked() {
				m.noosphereAction = "archive"
			}
		})

		if m.noosphereAction != "archive" {
			aid, sid, title := resolveBoundNoosphereSession(m.noosphereRealmID, realms, concierge, sessions, liveLinks)
			ui.Row(c).
				FillWidth().
				Padding(8, 10).
				Radius(8).
				Background(pal.WellBg).
				Border(1, pal.Border).
				AlignItems(ui.Center).
				Gap(8).
				Children(func() {
					if aid != "" && sid != "" {
						theme.StatusDot(c, pal.Emerald, 6.5)
						ui.Text(c, "目标识海会话："+title).FontSize(12).FontWeight(620).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
					} else {
						theme.StatusDot(c, pal.Amber, 6.5)
						ui.Text(c, "当前领域尚未绑定识海会话，可改用「直接归档入库」").FontSize(12).TextColor(pal.Muted).Grow(1)
					}
				})
			shareInput(c, pal, "share-noo-instr", &m.noosphereInstruction, "对识海助手的补充说明（可选）…")
		} else {
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				if sharePill(c, pal, "share-noo-mem", "记入记忆 (L1)", m.noosphereMode != "knowledge").Clicked() {
					m.noosphereMode = "memory"
				}
				if sharePill(c, pal, "share-noo-kn", "沉淀经验 (L2)", m.noosphereMode == "knowledge").Clicked() {
					m.noosphereMode = "knowledge"
				}
			})
			shareInput(c, pal, "share-noo-title", &m.noosphereTitle, "归档标题")
			shareInput(c, pal, "share-noo-tags", &m.noosphereTags, "标签（逗号分隔，可选）")
		}
	})
}

func (m *Modal) renderTodoPanel(c *ui.Context, pal theme.Palette) {
	ui.Column(c.Key("share-panel-todo")).FillWidth().Gap(8).Children(func() {
		shareInput(c, pal, "share-todo-text", &m.todoText, "待办标题")
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "优先级").FontSize(11.5).FontWeight(620).TextColor(pal.Muted)
			for _, pr := range []struct{ id, label string }{
				{"high", "高"},
				{"medium", "中"},
				{"low", "低"},
			} {
				pr := pr
				if sharePill(c, pal, "share-prio-"+pr.id, pr.label, m.todoPriority == pr.id).Clicked() {
					m.todoPriority = pr.id
				}
			}
			ui.Box(c).Width(138).Children(func() {
				shareInput(c, pal, "share-todo-due", &m.todoDueDate, "截止 YYYY-MM-DD")
			})
		})
		ui.TextArea(c.Key("share-todo-note"), &m.todoNote).
			Placeholder("待办备注内容（可选）…").
			PlaceholderColor(pal.Subtle).
			Label("待办备注").
			FillWidth().
			Height(64).
			Padding(8, 10).
			Radius(8).
			Background(pal.WellBg).
			Border(1, pal.Border).
			FontSize(12).
			TextColor(pal.Ink)
	})
}

func (m *Modal) renderFooter(
	c *ui.Context,
	pal theme.Palette,
	active api.ShareInboxItem,
	submitting bool,
	realms []api.NoosphereRealm,
	concierge *api.ConciergeLiveState,
	sessions []api.Session,
	liveLinks []api.NoosphereLiveSessionLink,
) {
	ui.Row(c.Key("share-modal-footer")).
		FillWidth().
		Padding(10, 16).
		Gap(8).
		AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Wrap().
		Children(func() {
			if shareBtn(c, pal, "share-dismiss-item", "x", "忽略此条", false, submitting, 30).Clicked() && !submitting {
				m.dismissActiveItem(active.ID)
			}
			if shareBtn(c, pal, "share-later", "", "稍后处理", false, submitting, 30).Clicked() && !submitting {
				m.Close()
			}
			ui.Box(c).Grow(1)

			switch m.destination {
			case "new_session":
				lbl := "创建并发送"
				if submitting {
					lbl = "发送中…"
				}
				if shareBtn(c, pal, "share-submit-new-sess", "paper-plane", lbl, true, submitting, 30).Clicked() && !submitting {
					m.routeToNewSession(active)
				}
			case "noosphere":
				if m.noosphereAction == "archive" {
					lbl := "归档入识海"
					if submitting {
						lbl = "保存中…"
					}
					if shareBtn(c, pal, "share-submit-noo-arch", "check", lbl, true, submitting, 30).Clicked() && !submitting {
						m.routeToNoosphereArchive(active)
					}
				} else {
					aid, sid, _ := resolveBoundNoosphereSession(m.noosphereRealmID, realms, concierge, sessions, liveLinks)
					if shareBtn(c, pal, "share-fill-noo-sess", "", "填入输入框", false, submitting || aid == "", 30).Clicked() && !submitting && aid != "" {
						m.routeToSession(active, aid, sid, m.noosphereInstruction, false)
					}
					lbl := "发给识海会话"
					if submitting {
						lbl = "发送中…"
					}
					if shareBtn(c, pal, "share-send-noo-sess", "paper-plane", lbl, true, submitting || aid == "", 30).Clicked() && !submitting && aid != "" {
						m.routeToSession(active, aid, sid, m.noosphereInstruction, true)
					}
				}
			case "todo":
				lbl := "加入待办"
				if submitting {
					lbl = "保存中…"
				}
				if shareBtn(c, pal, "share-submit-todo", "check", lbl, true, submitting, 30).Clicked() && !submitting {
					m.routeToTodo(active)
				}
			default:
				aid, sid := splitScopeKey(m.selectedSessionKey)
				if shareBtn(c, pal, "share-fill-sess", "", "填入输入框", false, submitting || aid == "", 30).Clicked() && !submitting && aid != "" {
					m.routeToSession(active, aid, sid, m.instruction, false)
				}
				lbl := "立即发送"
				if submitting {
					lbl = "发送中…"
				}
				if shareBtn(c, pal, "share-send-sess", "paper-plane", lbl, true, submitting || aid == "", 30).Clicked() && !submitting && aid != "" {
					m.routeToSession(active, aid, sid, m.instruction, true)
				}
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
	m.editedBody = body
	m.selectedFileIDs = make(map[string]bool, len(item.Files))
	for _, id := range defaultSelectedFileIDs(item.Files) {
		m.selectedFileIDs[id] = true
	}
	m.instruction = ""
	m.noosphereInstruction = ""
	m.newSessionTitle = suggested
	m.noosphereTitle = suggested
	m.todoText = suggested
	m.todoNote = body
	m.todoPriority = "medium"
	m.todoDueDate = ""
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
	text := composeSessionText(item, m.editedBody, instr)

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

		// Fill composer mode: navigate first so SetActiveSession runs, then append text & attachments to Composer.
		_ = cl.DismissShareInboxItemWithStatus(ctx, item.ID, "routed", "session_draft:"+agentID+"::"+sessionID)
		if m.cb.OnOpenSession != nil {
			m.cb.OnOpenSession(agentID, sessionID)
		}
		if m.store != nil {
			m.store.Update(func(st *state.State) {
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
	ws := strings.TrimSpace(m.newWorkspace)
	title := strings.TrimSpace(m.newSessionTitle)
	fileIDs := m.selectedFiles(item)
	text := composeSessionText(item, m.editedBody, m.instruction)

	m.mu.Lock()
	m.submitting = true
	m.lastErr = ""
	m.mu.Unlock()
	m.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		created, err := cl.CreateSession(ctx, api.CreateSessionRequest{
			AgentID:   agentID,
			Workspace: ws,
			Title:     title,
		})
		if err != nil {
			m.failSubmit("创建会话失败：" + err.Error())
			return
		}
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Sessions[created.Key()] = created
			})
		}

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
	title := strings.TrimSpace(m.noosphereTitle)
	body := strings.TrimSpace(m.editedBody)
	if title == "" {
		title = suggestTitle(item, body)
	}
	if body == "" {
		body = title
	}
	mode := m.noosphereMode
	var tags []string
	for _, t := range strings.FieldsFunc(m.noosphereTags, func(r rune) bool { return r == ',' || r == '，' || r == ';' }) {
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
	text := strings.TrimSpace(m.todoText)
	if text == "" {
		text = suggestTitle(item, m.editedBody)
	}
	prio := m.todoPriority
	if prio == "" {
		prio = "medium"
	}
	due := strings.TrimSpace(m.todoDueDate)
	note := strings.TrimSpace(m.todoNote)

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
	_ []api.NoosphereLiveSessionLink,
) (agentID, sessionID, title string) {
	found := api.ResolveNoosphereChatSession(sessions, realms, cs, realmID)
	if found == nil || found.AgentID == "" || found.ID == "" {
		return "", "", ""
	}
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

func shareBadge(c *ui.Context, text string, fg, bg ui.Color) {
	ui.Box(c).Padding(2, 7).Radius(99).Background(bg).Shrink(0).Children(func() {
		ui.Text(c, text).FontSize(10.5).FontWeight(630).TextColor(fg).SingleLine()
	})
}

func shareInput(c *ui.Context, pal theme.Palette, key string, val *string, placeholder string) ui.Element {
	return ui.TextInput(c.Key(key), val).
		Placeholder(placeholder).
		PlaceholderColor(pal.Subtle).
		Label(placeholder).
		FillWidth().
		Height(32).
		Padding(0, 10).
		Radius(8).
		Background(pal.WellBg).
		Border(1, pal.Border).
		FontSize(12.5).
		TextColor(pal.Ink)
}

func sharePill(c *ui.Context, pal theme.Palette, key, label string, active bool) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		Height(26).
		Padding(0, 10).
		Radius(99).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label).
		Shrink(0)
	fg := pal.Muted
	w := 520
	if active {
		btn.Background(pal.OrangeSoft).Border(1, pal.Orange.Alpha(0.7))
		fg = pal.Orange
		w = 640
	} else {
		btn.Background(pal.WellBg).Border(1, pal.Border)
		if btn.Hovered() {
			btn.Background(pal.CardHover)
			fg = pal.Ink
		}
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(11.5).FontWeight(w).TextColor(fg).SingleLine()
	})
	return btn
}

func shareBtn(c *ui.Context, pal theme.Palette, key, iconName, label string, primary, disabled bool, height float32) ui.Element {
	if height <= 0 {
		height = 28
	}
	btn := ui.ButtonBase(c.Key(key)).
		Height(height).
		Padding(0, 11).
		Gap(5).
		Radius(7).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Role(ui.RoleButton).
		Label(label).
		Shrink(0)
	fg := pal.Ink
	if primary {
		bg := pal.Orange
		if disabled {
			bg = pal.Orange.Alpha(0.45)
		}
		btn.Background(bg)
		fg = pal.SubmitInk
	} else {
		btn.Background(pal.CardBg).Border(1, pal.Border)
		if disabled {
			fg = pal.Subtle
		} else if btn.Hovered() {
			btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
		}
	}
	btn.Children(func() {
		if iconName != "" {
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(fg).Shrink(0)
			}
		}
		if label != "" {
			w := 560
			if primary {
				w = 640
			}
			ui.Text(c, label).FontSize(12).FontWeight(w).TextColor(fg).SingleLine()
		}
	})
	return btn
}
