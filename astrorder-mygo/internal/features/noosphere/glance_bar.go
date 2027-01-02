// Package noosphere implements the compact Braun ET66 Noosphere top glance strip
// rendered when the workbench switches into 识海 mode.
package noosphere

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// NewChatOptions carries the explicit Agent / Model / Reasoning Effort / Permission
// selection chosen in the 识海会话页 "+ 新对话" configurator popover.
type NewChatOptions struct {
	RealmID      string
	AgentID      string
	Provider     string
	Model        string
	Effort       string
	ApprovalMode string // auto | manual | full_access
}

// GlanceBar renders a compact Braun ET66 top telemetry & quick-jump strip for 识海 mode:
// active Noosphere realm/status badge, pending Self decisions count, active briefs count,
// refresh button, and `打开识海对话` quick jump wired to LookupNoosphereChatSession.
// In 识海会话页 (`ChatHomeActive`), it renders the 2-row NoosphereUnifiedHome header with
// realm underline tabs, fullscreen `化身` launcher button, and full `+ 新对话`
// Agent/Model/Effort/Permission configurator popover.
type GlanceBar struct {
	store                *state.Store
	client               *api.Client
	onOpenChat           func(agentID, sessionID string)
	onNewChat            func(realmID string)
	onNewChatWithOptions func(NewChatOptions)
	onOpenAvatar         func(realmID string)

	rev            *state.LocalRev
	popoverRev     *state.LocalRev
	newChatBtnEl   ui.Element
	newChatOpenSig *ui.Signal[bool]

	mu            sync.RWMutex
	loading       bool
	openingChat   bool
	selfUnread    int
	selfSummary   string
	lastErr       string
	initialLoaded atomic.Bool
	chatOpenSeq   atomic.Int64

	// "+ 新对话" configurator popover state (Task #16).
	newChatOpen        bool
	draftRealmID       string
	draftAgentID       string
	draftProvider      string
	draftModel         string
	draftEffort        string
	draftApproval      string
	agentModels        map[string][]api.ModelChoice
	agentModelsLoading map[string]bool
	agentModelsErr     map[string]string
}

// NewGlanceBar constructs a Noosphere GlanceBar bound to store, client, and chat-open callback.
func NewGlanceBar(store *state.Store, client *api.Client, onOpenChat func(agentID, sessionID string)) *GlanceBar {
	return &GlanceBar{
		store:              store,
		client:             client,
		onOpenChat:         onOpenChat,
		rev:                state.NewLocalRev(),
		popoverRev:         state.NewLocalRev(),
		newChatOpenSig:     ui.NewSignal(false).OwnedWrite(),
		agentModels:        make(map[string][]api.ModelChoice),
		agentModelsLoading: make(map[string]bool),
		agentModelsErr:     make(map[string]string),
	}
}

func (g *GlanceBar) localRev() *state.LocalRev {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	if g.rev == nil {
		g.rev = state.NewLocalRev()
	}
	r := g.rev
	g.mu.Unlock()
	return r
}

func (g *GlanceBar) popRev() *state.LocalRev {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	if g.popoverRev == nil {
		g.popoverRev = state.NewLocalRev()
	}
	r := g.popoverRev
	g.mu.Unlock()
	return r
}

func (g *GlanceBar) openSig() *ui.Signal[bool] {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	if g.newChatOpenSig == nil {
		g.newChatOpenSig = ui.NewSignal(g.newChatOpen).OwnedWrite()
	}
	sig := g.newChatOpenSig
	g.mu.Unlock()
	return sig
}

func (g *GlanceBar) bump() {
	if g == nil {
		return
	}
	g.localRev().Bump()
}

func (g *GlanceBar) notifyUI() {
	if g == nil {
		return
	}
	g.localRev().Notify()
	if g.store != nil {
		g.store.Update(func(*state.State) {})
	}
}

// SetOnNewChat registers a fallback callback invoked when creating a new realm session without
// explicit options (kept for backwards compatibility).
func (g *GlanceBar) SetOnNewChat(fn func(realmID string)) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.onNewChat = fn
	g.mu.Unlock()
}

// SetOnNewChatWithOptions registers the full "+ 新对话" configurator callback receiving the
// user's chosen Realm, Agent, Model, Reasoning Effort, and Permission mode.
func (g *GlanceBar) SetOnNewChatWithOptions(fn func(NewChatOptions)) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.onNewChatWithOptions = fn
	g.mu.Unlock()
}

// SetOnOpenAvatar registers the callback invoked when the user clicks the "化身" button
// inside 识海会话页 to open the fullscreen Noosphere Avatar overlay.
func (g *GlanceBar) SetOnOpenAvatar(fn func(realmID string)) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.onOpenAvatar = fn
	g.mu.Unlock()
}

// NewChatDialogOpen reports whether the "+ 新对话" configurator popover is currently open.
func (g *GlanceBar) NewChatDialogOpen() bool {
	if g == nil {
		return false
	}
	g.mu.RLock()
	open := g.newChatOpen
	g.mu.RUnlock()
	return open
}

// CloseNewChatDialog closes the "+ 新对话" configurator popover if open.
func (g *GlanceBar) CloseNewChatDialog() {
	if g == nil {
		return
	}
	g.mu.Lock()
	was := g.newChatOpen
	g.newChatOpen = false
	g.mu.Unlock()
	if was {
		g.notifyUI()
	}
}

// SeedAgentModelsForTest pre-populates cached model choices for an agent (used in offline tests).
func (g *GlanceBar) SeedAgentModelsForTest(agentID string, choices []api.ModelChoice) {
	if g == nil || strings.TrimSpace(agentID) == "" {
		return
	}
	g.mu.Lock()
	if g.agentModels == nil {
		g.agentModels = make(map[string][]api.ModelChoice)
	}
	g.agentModels[strings.TrimSpace(agentID)] = append([]api.ModelChoice(nil), choices...)
	g.mu.Unlock()
	g.popRev().Notify()
}

type glanceSnapshot struct {
	Dark              bool
	Connected         bool
	ActiveView        string
	ActiveRealmID     string
	ChatHomeActive    bool
	ChatHomeSelfInbox bool
	ActiveAgentID     string
	ActiveAgentKind   string
	ActiveAgentName   string
	SidecarOpen       bool
	AvatarEnabled     bool
	Glance            api.NoosphereGlance
	Concierge         *api.ConciergeLiveState
	Sessions          []api.Session
	Agents            []api.Agent
	ComposerProvider  string
	ComposerModel     string
	ComposerEffort    string
	ComposerApproval  string
	SupportedEfforts  []string
	ModelChoices      []api.ModelChoice
	ModelQuotas       map[string]api.QuotaSummary
	Loading           bool
	OpeningChat       bool
	SelfUnread        int
	SelfSummary       string
	LastErr           string
}

func (g *GlanceBar) snapshot() glanceSnapshot {
	var snap glanceSnapshot
	if g.store != nil {
		snap.AvatarEnabled = g.store.IsPluginEnabled("workspace-noosphere-avatar")
		g.store.Read(func(st *state.State) {
			snap.Dark = st.Dark
			snap.Connected = st.Connected
			snap.ActiveView = st.Noosphere.ActiveView
			snap.ActiveRealmID = st.Noosphere.ActiveRealmID
			snap.ChatHomeActive = st.Noosphere.ChatHomeActive
			snap.ChatHomeSelfInbox = st.Noosphere.ChatHomeSelfInbox
			snap.SidecarOpen = st.Sidecar.Open
			snap.Glance = st.Noosphere.Glance
			if st.Noosphere.Concierge != nil {
				cp := *st.Noosphere.Concierge
				snap.Concierge = &cp
			}
			if len(st.Sessions) > 0 {
				snap.Sessions = make([]api.Session, 0, len(st.Sessions))
				for _, s := range st.Sessions {
					snap.Sessions = append(snap.Sessions, s)
				}
			}
			if len(st.Agents) > 0 {
				snap.Agents = make([]api.Agent, 0, len(st.Agents))
				for _, ag := range st.Agents {
					snap.Agents = append(snap.Agents, ag)
				}
				sort.Slice(snap.Agents, func(i, j int) bool {
					ri := strings.EqualFold(strings.TrimSpace(snap.Agents[i].Status), "ready")
					rj := strings.EqualFold(strings.TrimSpace(snap.Agents[j].Status), "ready")
					if ri != rj {
						return ri
					}
					ni := strings.ToLower(firstNonEmptyGlanceStr(snap.Agents[i].Name, snap.Agents[i].Kind, snap.Agents[i].ID))
					nj := strings.ToLower(firstNonEmptyGlanceStr(snap.Agents[j].Name, snap.Agents[j].Kind, snap.Agents[j].ID))
					if ni != nj {
						return ni < nj
					}
					return snap.Agents[i].ID < snap.Agents[j].ID
				})
			}
			snap.ComposerProvider = strings.TrimSpace(st.Composer.SelectedProvider)
			snap.ComposerModel = strings.TrimSpace(st.Composer.SelectedModel)
			snap.ComposerEffort = strings.TrimSpace(st.Composer.SelectedEffort)
			snap.ComposerApproval = strings.TrimSpace(st.Composer.ApprovalMode)
			if len(st.Composer.SupportedEfforts) > 0 {
				snap.SupportedEfforts = append([]string(nil), st.Composer.SupportedEfforts...)
			}
			if len(st.Composer.ModelChoices) > 0 {
				snap.ModelChoices = append([]api.ModelChoice(nil), st.Composer.ModelChoices...)
			}
			if len(st.Composer.ModelQuotas) > 0 {
				snap.ModelQuotas = make(map[string]api.QuotaSummary, len(st.Composer.ModelQuotas))
				for k, q := range st.Composer.ModelQuotas {
					snap.ModelQuotas[k] = q
				}
			}
			if snap.ActiveRealmID == "" && !snap.ChatHomeActive {
				snap.ActiveRealmID = snap.Glance.ActiveRealmID
			}
			if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
				snap.ActiveAgentID = sess.AgentID
				if ag, okA := st.Agents[sess.AgentID]; okA {
					snap.ActiveAgentKind = ag.Kind
					snap.ActiveAgentName = ag.Name
				}
			}
			if snap.ActiveAgentID == "" && st.Noosphere.Concierge != nil && st.Noosphere.Concierge.Settings != nil {
				if bid, ok := st.Noosphere.Concierge.Settings["bound_agent_id"].(string); ok && strings.TrimSpace(bid) != "" {
					if ag, okA := st.Agents[strings.TrimSpace(bid)]; okA {
						snap.ActiveAgentID = ag.ID
						snap.ActiveAgentKind = ag.Kind
						snap.ActiveAgentName = ag.Name
					}
				}
			}
			if snap.ActiveAgentName == "" && len(snap.Agents) > 0 {
				snap.ActiveAgentID = snap.Agents[0].ID
				snap.ActiveAgentKind = snap.Agents[0].Kind
				snap.ActiveAgentName = snap.Agents[0].Name
			}
		})
	}
	g.mu.RLock()
	snap.Loading = g.loading
	snap.OpeningChat = g.openingChat
	snap.SelfUnread = g.selfUnread
	snap.SelfSummary = g.selfSummary
	snap.LastErr = g.lastErr
	g.mu.RUnlock()
	return snap
}

// Refresh asynchronously refreshes Noosphere glance & Self decision counts from the backend.
func (g *GlanceBar) Refresh() {
	if g == nil || g.client == nil {
		return
	}
	g.mu.Lock()
	if g.loading {
		g.mu.Unlock()
		return
	}
	g.loading = true
	g.lastErr = ""
	g.mu.Unlock()
	g.localRev().Notify()

	var realmID string
	if g.store != nil {
		g.store.Read(func(st *state.State) {
			realmID = st.Noosphere.ActiveRealmID
		})
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			wg       sync.WaitGroup
			glance   api.NoosphereGlance
			gErr     error
			selfInfo api.NoosphereSelf
			sErr     error
			cs       api.ConciergeLiveState
			csErr    error
		)
		wg.Add(3)
		go func() {
			defer wg.Done()
			glance, gErr = g.client.GetNoosphereGlance(ctx, realmID)
		}()
		go func() {
			defer wg.Done()
			selfInfo, sErr = g.client.GetNoosphereSelf(ctx)
		}()
		go func() {
			defer wg.Done()
			cs, csErr = g.client.GetConciergeState(ctx)
		}()
		wg.Wait()

		g.mu.Lock()
		g.loading = false
		if sErr == nil {
			g.selfUnread = selfInfo.UnreadCount
			g.selfSummary = strings.TrimSpace(selfInfo.Summary)
		}
		if gErr != nil {
			g.lastErr = gErr.Error()
		} else {
			g.lastErr = ""
		}
		g.mu.Unlock()

		if g.store != nil {
			g.store.Update(func(st *state.State) {
				if gErr == nil {
					st.Noosphere.Glance = glance
					if glance.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" && !st.Noosphere.ChatHomeActive {
						st.Noosphere.ActiveRealmID = glance.ActiveRealmID
					}
				}
				if csErr == nil {
					cp := cs
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = cs.BoundMode
				}
			})
		}
		g.localRev().Notify()
	}()
}

// View renders the compact Braun ET66 Noosphere glance strip.
func (g *GlanceBar) View() {
	c := ui.Current()
	if g == nil {
		return
	}
	if g.store != nil {
		g.store.BindUIContext(c)
	}
	rev := g.localRev()
	rev.BindUIContext(c)
	popRev := g.popRev()
	popRev.BindUIContext(c)
	openSig := g.openSig()
	winSize := c.Size()

	// Sync Escape / press-outside dismissal of ui.Popover back into g.newChatOpen.
	ui.Watch(openSig.Get, func(on, _ bool) {
		g.mu.Lock()
		g.newChatOpen = on
		g.mu.Unlock()
	})

	// Sync programmatic g.newChatOpen mutations (e.g. CloseNewChatDialog) into openSig outside ui.Dynamic.
	ui.Watch(func() bool {
		rev.Track()
		g.mu.RLock()
		wantOpen := g.newChatOpen
		g.mu.RUnlock()
		return wantOpen
	}, func(wantOpen, _ bool) {
		if openSig.Peek() != wantOpen {
			openSig.Set(wantOpen)
		}
	})

	ui.Dynamic(func() {
		rev.Track()
		if g.store != nil {
			_ = g.store.NoosphereSig().Get()
			_ = g.store.DarkSig().Get()
			_ = g.store.SessionsSig().Get()
			_ = g.store.ActiveSessionSig().Get()
			_ = g.store.ComposerSig().Get()
			_ = g.store.SidecarSig().Get()
			_ = g.store.PluginsSig().Get()
			_ = g.store.ConnectedSig().Get()
			_ = g.store.RouteSig().Get()
		}
		barW := winSize.Get().Width

		snap := g.snapshot()
		p := theme.For(snap.Dark)

		// Trigger a single initial background fetch if live client is present and store has no glance data yet.
		if g.client != nil && snap.Glance.GeneratedAt == "" && len(snap.Glance.Realms) == 0 && !snap.Loading {
			if g.initialLoaded.CompareAndSwap(false, true) {
				g.Refresh()
			}
		}

		// In 识海对话页 (entered via clicking 会话 inside a chat session), render the clean 2-row
		// NoosphereUnifiedHome header matching original WebView (orig_02_chat.png) 1:1.
		if snap.ChatHomeActive {
			g.renderUnifiedChatHomeHeader(p, &snap, barW, openSig)
			return
		}

		realmName := resolveRealmName(snap.Glance, snap.ActiveRealmID)
		pendingDecisions := snap.Glance.PendingCount + snap.SelfUnread
		activeBriefs := len(snap.Glance.LiveSessions)

		hasRealmTabs := snap.ChatHomeActive && len(snap.Glance.Realms) > 0
		showExtraMeta := barW == 0 || (!hasRealmTabs && barW >= 640) || (hasRealmTabs && barW >= 1280)
		showQuickTabs := (!hasRealmTabs && barW >= 880) || (hasRealmTabs && barW >= 1140)

		bar := ui.Row().
			Style(
				style.Width(style.Fill),
				style.MinHeight(46),
				style.Padding(7, 16),
				style.Gap(8),
				style.Background(p.SidebarBg),
				style.BorderColor(p.Border),
				style.Align(style.Center),
				style.BorderWidth(0, 0, 1, 0),
			).
			Role(ui.RoleRegion).
			Label("识海状态条")
		bar.Children(func() {
			// Active realm + live status badge (interactive realm switcher if multiple realms exist)
			g.renderRealmBadge(p, &snap, realmName)

			// In 识海对话页 (entered via clicking 会话 inside a chat session), expose 1-click horizontal Realm Tabs
			// matching NoosphereUnifiedHome.tsx nuh-realm-tabs (全部 / 工作域 / 个人投资 / 生活域).
			if snap.ChatHomeActive && len(snap.Glance.Realms) > 0 {
				g.renderChatHomeRealmTabs(p, &snap)
			}

			// Telemetry capsule 1: Pending Self decisions count (click switches to Pulse)
			g.renderMetricPill(p, "待决决策", pendingDecisions, pendingDecisions > 0, p.Orange, p.OrangeSoft, "待处理的分身决策与同化提案（点击前往脉冲总览）", state.NoosphereTabPulse)

			// Telemetry capsule 2: Active briefs count (click switches to Self Chamber)
			g.renderMetricPill(p, "活跃简报", activeBriefs, activeBriefs > 0, p.Violet, p.VioletSoft, "当前活跃的识海简报与关联会话（点击前往自我收件箱）", state.NoosphereTabSelf)

			// Compact memory / principle summary chip when space permits (click switches to Codex)
			if showExtraMeta && (snap.Glance.MemoryCount > 0 || snap.Glance.PrincipleCount > 0) {
				codexPill := ui.ButtonBase().
					Style(
						style.Height(26),
						style.Padding(0, 8),
						style.Gap(6),
						style.Radius(7),
						style.Background(p.WellBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Tooltip("点击打开准则与记忆库")
				codexPill.Children(func() {
					ui.Textf("记忆 %d · 准则 %d", snap.Glance.MemoryCount, snap.Glance.PrincipleCount).
						Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
				})
				codexPill.OnClick(func() {
					g.selectSubView(state.NoosphereTabCodex)
				})
			}

			// Compact Noosphere sub-view quick-switch trough
			if showQuickTabs {
				g.renderQuickViewTabs(p, snap.ActiveView)
			}

			// Flexible spacer
			ui.Box().Style(style.Grow(1))

			// Refresh button
			refreshBtn := ui.ButtonBase().
				Style(
					style.Height(28),
					style.Padding(0, 9),
					style.Gap(5),
					style.Radius(7),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("刷新识海").
				Tooltip("刷新识海概览与待决状态")
			refreshBtn.Children(func() {
				if snap.Loading {
					theme.LiveSpinner(p, 13)
				} else if ic := theme.Icon("refresh"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
				}
				ui.Text("刷新").Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true))
			})
			refreshBtn.OnClick(func() {
				g.Refresh()
			})

			// Quick jump button: 打开识海对话
			openBtn := ui.ButtonBase().
				Style(
					style.Height(28),
					style.Padding(0, 12),
					style.Gap(6),
					style.Radius(7),
					style.Background(p.Orange),
					style.Hover(style.Background(p.Orange.Alpha(0.9))),
					style.Pressed(style.Opacity(0.86)),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("打开识海对话").
				Tooltip("跳转到当前域的活跃识海对话")
			openBtn.Children(func() {
				if snap.OpeningChat {
					theme.LiveSpinner(p, 12)
				} else if ic := theme.Icon("chat"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.SubmitInk))
				}
				ui.Text("打开识海对话").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.SubmitInk), style.SingleLine(true))
			})
			openBtn.OnClick(func() {
				g.openNoosphereChat(snap.ActiveRealmID)
			})
		})
	})
}

func (g *GlanceBar) renderRealmBadge(p theme.Palette, snap *glanceSnapshot, realmName string) {
	statusColor := p.Muted
	statusLabel := "待同步"
	if snap.Loading {
		statusColor = p.Amber
		statusLabel = "同步中"
	} else if snap.LastErr != "" {
		statusColor = p.Red
		statusLabel = "同步异常"
	} else if snap.Connected || snap.Glance.GeneratedAt != "" || len(snap.Glance.Realms) > 0 {
		statusColor = p.Emerald
		statusLabel = "在线"
	}

	badge := ui.ButtonBase().
		Style(
			style.Height(28),
			style.Padding(0, 10),
			style.Gap(7),
			style.Radius(8),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Hover(style.Background(p.CardHover)),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.NoShrink(true),
		).
		Label("识海 · " + realmName).
		Tooltip("当前识海领域：" + realmName + "（" + statusLabel + "）")

	badge.Children(func() {
		if bmp := theme.UIIconBitmap("noosphere"); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.NoShrink(true))
		} else if ic := theme.Icon("noosphere"); ic != nil {
			ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Violet), style.NoShrink(true))
		}
		brandTitle := "识海"
		if snap.ChatHomeActive {
			brandTitle = "识海对话"
		}
		ui.Text(brandTitle).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
		ui.Box().Style(style.Width(1), style.Height(12), style.Background(p.Border))
		ui.Text(realmName).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Violet), style.SingleLine(true))
		theme.StatusDot(statusColor, 6.5)
		ui.Text(statusLabel).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
		if len(snap.Glance.Realms) > 1 {
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Subtle), style.NoShrink(true))
			}
		}
	})

	if len(snap.Glance.Realms) > 1 {
		badge.PopoverMenuButton(func(m *ui.Menu) {
			m.Item("全域").Radio(snap.ActiveRealmID == "").OnClick(func() {
				g.selectRealm("")
			})
			m.Separator()
			for _, r := range snap.Glance.Realms {
				rid := r.ID
				rname := r.Name
				if rname == "" {
					rname = rid
				}
				m.Item(rname).Radio(snap.ActiveRealmID == rid).OnClick(func() {
					g.selectRealm(rid)
				})
			}
		}, popoverMenuOpts(p))
	}
}

// renderUnifiedChatHomeHeader renders the 1:1 2-row NoosphereUnifiedHome header
// matching original WebView's NoosphereUnifiedHome.tsx (orig_02_chat.png):
// Row 1 (50px): [noosphere.webp] 识海 + underline realm tabs (全部 / 识海消息 / ● 工作 / ● 生活 / 个人投资) + engine pill + 新对话 + sidecar toggle.
// Row 2 (30px): N 记忆 · M 准则 + 跨域日程提醒 (K) on left, subtle 总览 / 脉络 / 准则 links on right.
func (g *GlanceBar) renderUnifiedChatHomeHeader(p theme.Palette, snap *glanceSnapshot, barW float32, openSig *ui.Signal[bool]) {
	bar := ui.Column().
		Key("nuh-unified-header").
		Style(
			style.Width(style.Fill),
			style.Background(p.CanvasBg),
			style.BorderColor(p.Border),
			style.NoShrink(true),
			style.Overflow(style.Clip),
			style.BorderWidth(0, 0, 1, 0),
		).
		Role(ui.RoleRegion).
		Label("识海对话顶栏")

	compact := barW > 0 && barW < 700
	ultraCompact := barW > 0 && barW < 560
	rowPadX := float32(18)
	rowGap := float32(14)
	if ultraCompact {
		rowPadX = 10
		rowGap = 6
	} else if compact {
		rowPadX = 12
		rowGap = 8
	}

	var newBtn ui.Element
	bar.Children(func() {
		// Row 1: Brand + Scrollable Realm Underline Tabs + Responsive Right Controls
		ui.Row().
			Style(
				style.Width(style.Fill),
				style.Height(50),
				style.Padding(0, rowPadX),
				style.Gap(rowGap),
				style.Align(style.Center),
				style.BorderColor(p.Border),
				style.Overflow(style.Clip),
				style.BorderWidth(0, 0, 1, 0),
			).
			Children(func() {
				// Brand: noosphere.webp + 识海
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					if bmp := theme.UIIconBitmap("noosphere"); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(20), style.Height(20), style.Radius(5), style.NoShrink(true))
					} else if ic := theme.Icon("noosphere"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(17), style.TextColor(p.Violet), style.NoShrink(true))
					}
					if !ultraCompact {
						ui.Text("识海").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
					}
				})

				// Underline realm tabs in a flexible horizontal scroll lane so narrow
				// chat widths (e.g. beside a wide Sidecar) never lock or overflow!
				ui.ScrollView().
					Key("nuh-realm-tabs-scroll").
					Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(50)).
					Scrollbars(false).
					Children(func() {
						ui.Row().Key("nuh-realm-tabs").Style(style.Height(50), style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							renderTab := func(key, label string, dotColor style.Color, hasDot bool, badge int, active bool, onClick func()) {
								tabPadX := float32(10)
								if compact {
									tabPadX = 7
								}
								tabAttrs := []style.Attr{
									style.Height(50),
									style.Padding(0, tabPadX),
									style.Gap(5),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.NoShrink(true),
								}
								if !active {
									tabAttrs = append(tabAttrs, style.Hover(style.Background(p.CardHover.Alpha(0.6))))
								}
								tab := ui.ButtonBase().Key("nuh-tab-" + key).
									Style(tabAttrs...).
									Role(ui.RoleTab).
									Label(label)

								fg := p.Muted
								fw := 500
								if active {
									fg = p.Ink
									fw = 700
								}
								tab.Children(func() {
									if hasDot {
										ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dotColor), style.NoShrink(true))
									}
									ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
									if badge > 0 {
										ui.Box().
											Style(style.Padding(1, 5), style.Radius(99), style.Background(p.OrangeSoft)).
											Children(func() {
												ui.Textf("%d", badge).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(p.Orange), style.SingleLine(true))
											})
									}
									if active {
										ui.Box().
											Style(style.Position(style.Absolute), style.Left(6), style.Right(6), style.Bottom(0), style.Height(2), style.Radius(2), style.Background(p.Blue))
									}
								})
								tab.OnClick(func() {
									if onClick != nil {
										onClick()
									}
								})
							}

							renderTab("all", "全部", style.Color{}, false, 0, !snap.ChatHomeSelfInbox && snap.ActiveRealmID == "", func() {
								if g.store != nil {
									g.store.Update(func(st *state.State) { st.Noosphere.ChatHomeSelfInbox = false })
								}
								g.selectRealm("")
							})
							renderTab("inbox", "识海消息", style.Color{}, false, snap.SelfUnread, snap.ChatHomeSelfInbox, func() {
								g.selectSubView(state.NoosphereTabSelf)
							})

							for _, r := range snap.Glance.Realms {
								r := r
								rname := strings.TrimSpace(r.Name)
								if rname == "" {
									rname = r.ID
								}
								active := !snap.ChatHomeSelfInbox && snap.ActiveRealmID != "" &&
									(snap.ActiveRealmID == r.ID || strings.EqualFold(snap.ActiveRealmID, r.Slug))
								dotCol := realmTabDotColor(p, r)
								hasLive := api.ResolveNoosphereRealmHasSession(snap.Sessions, snap.Glance.Realms, snap.Concierge, r.ID)
								renderTab(r.ID, rname, dotCol, hasLive || active, 0, active, func() {
									if g.store != nil {
										g.store.Update(func(st *state.State) { st.Noosphere.ChatHomeSelfInbox = false })
									}
									g.selectRealm(r.ID)
								})
							}
						})
					})

				// Right actions: Active Engine badge + Fullscreen 化身 + 新对话 + Refresh + Sidecar toggle
				rightGap := float32(7)
				if ultraCompact {
					rightGap = 4
				} else if compact {
					rightGap = 5
				}
				ui.Row().Style(style.Gap(rightGap), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					engName := strings.TrimSpace(snap.ActiveAgentName)
					if engName == "" {
						engName = "Antigravity"
					}
					// Interactive engine pill (opens the Agent/Model/Effort/Permission configurator)
					engPadX := float32(10)
					if ultraCompact {
						engPadX = 6
					} else if compact {
						engPadX = 7
					}
					engBtn := ui.ButtonBase().Key("nuh-engine-pill").
						Style(
							style.Height(28),
							style.Padding(0, engPadX),
							style.Gap(5),
							style.Radius(8),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Label("切换识海引擎与配置").
						Tooltip("引擎：" + engName + " · 选择新建识海对话的 Agent、模型、思考度与权限")
					engBtn.Children(func() {
						if bmp := theme.AgentBrandBitmap(snap.ActiveAgentKind, p.Dark); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
						}
						if !ultraCompact {
							etAttrs := []style.Attr{
								style.FontSize(12),
								style.FontWeight(550),
								style.TextColor(p.Ink),
								style.SingleLine(true),
							}
							if compact {
								etAttrs = append(etAttrs, style.MaxWidth(84), style.Ellipsis("…"))
							}
							ui.Text(engName).Style(etAttrs...)
						}
						if ic := theme.Icon("chevron-down"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Subtle), style.NoShrink(true))
						}
					})
					engBtn.OnClick(func() {
						g.toggleNewChatPopover(snap)
					})

					// Fullscreen 识海化身 launcher button (Task #15: lives in 识海会话页, NOT Left NavRail)
					// NS-13: Respect workspace-noosphere-avatar plugin disable gate.
					if snap.AvatarEnabled {
						avatarPadX := float32(10)
						if ultraCompact {
							avatarPadX = 7
						} else if compact {
							avatarPadX = 8
						}
						avatarBtn := ui.ButtonBase().Key("nuh-avatar-btn").
							Style(
								style.Height(28),
								style.Padding(0, avatarPadX),
								style.Gap(5),
								style.Radius(8),
								style.Background(p.VioletSoft),
								style.BorderWidth(1),
								style.BorderColor(p.Violet.Alpha(0.45)),
								style.Hover(style.Background(p.VioletSoft), style.BorderColor(p.Violet)),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							).
							Label("识海化身").
							Tooltip("全屏打开识海化身（语音球与常驻管家）")
						avatarBtn.Children(func() {
							// Concentric luminous orb icon matching NoosphereUnifiedHome.tsx nuh-voice-btn
							ui.Box().
								Style(style.Width(14), style.Height(14), style.Radius(7), style.Background(p.Violet.Alpha(0.18)), style.BorderWidth(1.2), style.BorderColor(p.Violet), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
								Children(func() {
									ui.Box().Style(style.Width(5), style.Height(5), style.Radius(3), style.Background(p.Violet))
								})
							if !ultraCompact {
								ui.Text("化身").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Violet), style.SingleLine(true))
							}
						})
						avatarBtn.OnClick(func() {
							g.mu.RLock()
							avatarFn := g.onOpenAvatar
							g.mu.RUnlock()
							if avatarFn != nil {
								avatarFn(snap.ActiveRealmID)
							}
						})
					}

					// + 新对话 button (Task #16: opens Agent / Model / Effort / Permission configurator)
					newPadX := float32(10)
					if ultraCompact {
						newPadX = 7
					} else if compact {
						newPadX = 8
					}
					newBtn = ui.ButtonBase().Key("nuh-new-chat-btn").
						Ref(&g.newChatBtnEl).
						Style(
							style.Height(28),
							style.Padding(0, newPadX),
							style.Gap(5),
							style.Radius(8),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							style.When(openSig, style.Of(style.Background(p.OrangeSoft), style.BorderColor(p.Orange))),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Label("新建识海对话").
						Tooltip("选择 Agent、模型、思考度与权限开启新对话（旧会话记录将保留在页面上方）")

					fgFn := func() style.Color {
						if openSig.Get() {
							return p.Orange
						}
						return p.Ink
					}
					newBtn.Children(func() {
						if snap.OpeningChat {
							theme.LiveSpinner(p, 12)
						} else if ic := theme.Icon("plus"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(12.5), style.TextColor(fgFn))
						}
						if !ultraCompact {
							ui.Text("新对话").Style(style.FontSize(12), style.FontWeight(550), style.TextColor(fgFn), style.SingleLine(true))
						}
					})
					newBtn.OnClick(func() {
						g.toggleNewChatPopover(snap)
					})

					// Refresh icon button (hidden when ultra-compact to keep header clean)
					if !ultraCompact {
						refBtn := ui.ButtonBase().Key("nuh-refresh-btn").
							Style(
								style.Width(28),
								style.Height(28),
								style.Radius(7),
								style.Hover(style.Background(p.CardHover)),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							).
							Label("刷新识海").
							Tooltip("刷新识海状态")
						refBtn.Children(func() {
							if snap.Loading {
								theme.LiveSpinner(p, 13)
							} else if ic := theme.Icon("refresh"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted))
							}
						})
						refBtn.OnClick(func() {
							g.Refresh()
						})
					}

					// Sidecar toggle icon button
					scAttrs := []style.Attr{
						style.Width(28),
						style.Height(28),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					}
					if snap.SidecarOpen {
						scAttrs = append(scAttrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
					} else {
						scAttrs = append(scAttrs, style.Hover(style.Background(p.CardHover)))
					}
					scBtn := ui.ButtonBase().Key("nuh-sidecar-toggle").
						Style(scAttrs...).
						Label("切换右侧工作台").
						Tooltip("切换右侧工作台 (Ctrl+\\)")
					scBtn.Children(func() {
						if bmp := theme.UIIconBitmap("sidecar-toggle"); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.NoShrink(true))
						} else if ic := theme.Icon("sidebar-right"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted))
						}
					})
					scBtn.OnClick(func() {
						if g.store != nil {
							g.store.ToggleSidecar()
						}
					})
				})
			})

		// Row 2: Subtle telemetry sub-strip ("120 记忆 · 42 准则", 跨域日程提醒 pill, right-side 总览 / 脉络 / 准则 links)
		ui.Row().
			Style(style.Width(style.Fill), style.Height(30), style.Padding(0, rowPadX), style.Gap(8), style.Align(style.Center), style.Overflow(style.Clip)).
			Children(func() {
				ui.Textf("%d 记忆 · %d 准则", snap.Glance.MemoryCount, snap.Glance.PrincipleCount).
					Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))

				alertCnt := snap.Glance.ConflictCount
				if alertCnt == 0 {
					alertCnt = snap.Glance.PendingCount
				}
				if alertCnt > 0 {
					alertLabel := fmt.Sprintf("跨域日程提醒 (%d)", alertCnt)
					if snap.Glance.ConflictCount == 0 {
						alertLabel = fmt.Sprintf("待处理事项 (%d)", alertCnt)
					}
					pill := ui.ButtonBase().Key("nuh-alert-pill").
						Style(
							style.Height(21),
							style.Padding(0, 8),
							style.Gap(5),
							style.Radius(99),
							style.Background(p.AmberSoft),
							style.BorderWidth(1),
							style.BorderColor(p.Amber.Alpha(0.45)),
							style.Hover(style.BorderColor(p.Amber)),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Label(alertLabel).
						Tooltip("查看识海脉冲总览")
					pill.Children(func() {
						if ic := theme.Icon("calendar"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Amber))
						}
						ui.Text(alertLabel).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Amber), style.SingleLine(true))
					})
					pill.OnClick(func() {
						g.selectSubView(state.NoosphereTabPulse)
					})
				}

				ui.Spacer()

				// Subtle quick navigation links: 总览 / 脉络 / 准则
				for _, lnk := range []struct {
					id    string
					label string
				}{
					{state.NoosphereTabPulse, "总览"},
					{state.NoosphereTabConstellation, "脉络"},
					{state.NoosphereTabCodex, "准则"},
				} {
					lnk := lnk
					btn := ui.ButtonBase().Key("nuh-link-"+lnk.id).
						Style(
							style.Height(22),
							style.Padding(0, 6),
							style.Radius(5),
							style.Hover(style.Background(p.CardHover)),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Label("识海" + lnk.label)
					btn.Children(func() {
						ui.Text(lnk.label).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					})
					btn.OnClick(func() {
						g.selectSubView(lnk.id)
					})
				}
			})
	})

	g.renderNewChatPopover(p, newBtn, openSig)
}

func (g *GlanceBar) toggleNewChatPopover(snap *glanceSnapshot) {
	g.mu.Lock()
	if g.newChatOpen {
		g.newChatOpen = false
		g.mu.Unlock()
		g.openSig().Set(false)
		return
	}
	g.newChatOpen = true
	g.draftRealmID = strings.TrimSpace(snap.ActiveRealmID)

	// Pick default agent: active session agent > concierge bound_agent_id > first ready agent > first agent.
	chosenAgent := strings.TrimSpace(snap.ActiveAgentID)
	if chosenAgent == "" && len(snap.Agents) > 0 {
		chosenAgent = snap.Agents[0].ID
	}
	g.draftAgentID = chosenAgent

	if chosenAgent != "" && chosenAgent == snap.ActiveAgentID {
		g.draftProvider = snap.ComposerProvider
		g.draftModel = snap.ComposerModel
		g.draftEffort = state.NormalizeEffort(snap.ComposerEffort)
	} else {
		g.draftProvider = ""
		g.draftModel = ""
		g.draftEffort = ""
	}
	g.draftApproval = normalizeNoosphereApprovalMode(snap.ComposerApproval)
	if g.agentModels == nil {
		g.agentModels = make(map[string][]api.ModelChoice)
	}
	if chosenAgent != "" && chosenAgent == snap.ActiveAgentID && len(snap.ModelChoices) > 0 && len(g.agentModels[chosenAgent]) == 0 {
		g.agentModels[chosenAgent] = append([]api.ModelChoice(nil), snap.ModelChoices...)
	}
	g.mu.Unlock()

	g.openSig().Set(true)
	g.popRev().Bump()

	if chosenAgent != "" {
		g.fetchAgentModelsAsync(chosenAgent)
	}
}

func (g *GlanceBar) fetchAgentModelsAsync(agentID string) {
	agentID = strings.TrimSpace(agentID)
	if agentID == "" || g.client == nil {
		return
	}
	g.mu.Lock()
	if g.agentModels == nil {
		g.agentModels = make(map[string][]api.ModelChoice)
	}
	if g.agentModelsLoading == nil {
		g.agentModelsLoading = make(map[string]bool)
	}
	if g.agentModelsErr == nil {
		g.agentModelsErr = make(map[string]string)
	}
	if g.agentModelsLoading[agentID] || len(g.agentModels[agentID]) > 0 {
		g.mu.Unlock()
		return
	}
	g.agentModelsLoading[agentID] = true
	g.agentModelsErr[agentID] = ""
	g.mu.Unlock()

	// Find the most recent non-archived session for this agent to probe ListSessionModels.
	var probeSessionID string
	var probeUpdated string
	if g.store != nil {
		g.store.Read(func(st *state.State) {
			if cur, ok := st.Sessions[st.ActiveSessionKey]; ok && cur.AgentID == agentID && !cur.Archived && cur.ID != "" {
				probeSessionID = cur.ID
				probeUpdated = firstNonEmptyGlanceStr(cur.UpdatedAt, cur.CreatedAt)
				return
			}
			for _, s := range st.Sessions {
				if s.AgentID != agentID || s.Archived || s.ID == "" {
					continue
				}
				ts := firstNonEmptyGlanceStr(s.UpdatedAt, s.CreatedAt)
				if probeSessionID == "" || ts > probeUpdated {
					probeSessionID = s.ID
					probeUpdated = ts
				}
			}
		})
	}

	go func(aid, sid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if sid == "" {
			if list, err := g.client.ListSessions(ctx, aid); err == nil {
				var bestTS string
				for _, s := range list {
					if s.AgentID != aid || s.Archived || s.ID == "" {
						continue
					}
					ts := firstNonEmptyGlanceStr(s.UpdatedAt, s.CreatedAt)
					if sid == "" || ts > bestTS {
						sid = s.ID
						bestTS = ts
					}
				}
			}
		}

		var (
			choices []api.ModelChoice
			err     error
		)
		if sid != "" {
			choices, err = g.client.ListSessionModels(ctx, sid, aid)
		}

		g.mu.Lock()
		g.agentModelsLoading[aid] = false
		if err == nil && len(choices) > 0 {
			g.agentModels[aid] = append([]api.ModelChoice(nil), choices...)
			g.agentModelsErr[aid] = ""
		} else if err != nil {
			g.agentModelsErr[aid] = err.Error()
		}
		g.mu.Unlock()

		g.popRev().Notify()
	}(agentID, probeSessionID)
}

func (g *GlanceBar) renderNewChatPopover(p theme.Palette, anchor ui.Element, openSig *ui.Signal[bool]) {
	shadow := style.RGBA(18, 19, 24, 0.22)
	if p.Dark {
		shadow = style.RGBA(0, 0, 0, 0.56)
	}

	ui.Popover(anchor, openSig, func(panel ui.Element) {
		panel.Key("nuh-new-chat-popover").
			Style(
				style.Direction(style.Vertical),
				style.Padding(0),
				style.Gap(0),
				style.Width(438),
				style.MaxHeight(560),
				style.Radius(12),
				style.Background(p.CardBg),
				style.BorderWidth(1),
				style.BorderColor(p.BorderStrong),
				style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 34, Spread: -4, Color: shadow}),
				style.Overflow(style.Clip),
			).
			Role(ui.RoleDialog).
			Label("新建识海对话配置")

		ui.Dynamic(func() {
			g.popRev().Track()
			if g.store != nil {
				_ = g.store.NoosphereSig().Get()
				_ = g.store.DarkSig().Get()
				_ = g.store.SessionsSig().Get()
				_ = g.store.ActiveSessionSig().Get()
				_ = g.store.ComposerSig().Get()
			}
			curSnap := g.snapshot()
			curPal := theme.For(curSnap.Dark)
			g.renderNewChatPopoverBody(curPal, &curSnap, openSig)
		})
	}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6})
}

func (g *GlanceBar) renderNewChatPopoverBody(p theme.Palette, snap *glanceSnapshot, openSig *ui.Signal[bool]) {
	g.mu.RLock()
	draftRealm := g.draftRealmID
	draftAgent := g.draftAgentID
	draftProvider := g.draftProvider
	draftModel := g.draftModel
	draftEffort := g.draftEffort
	draftApproval := g.draftApproval
	cachedModels := append([]api.ModelChoice(nil), g.agentModels[draftAgent]...)
	modelsLoading := g.agentModelsLoading[draftAgent]
	modelsErr := g.agentModelsErr[draftAgent]
	g.mu.RUnlock()

	if draftAgent == "" && len(snap.Agents) > 0 {
		draftAgent = snap.Agents[0].ID
		g.mu.Lock()
		g.draftAgentID = draftAgent
		g.mu.Unlock()
	}
	if len(cachedModels) == 0 && draftAgent != "" && draftAgent == snap.ActiveAgentID && len(snap.ModelChoices) > 0 {
		cachedModels = append([]api.ModelChoice(nil), snap.ModelChoices...)
	}
	groups := state.GroupModels(cachedModels, snap.ModelQuotas)
	activeGroup := state.FindModelGroup(groups, draftProvider, draftModel)
	var supportedEfforts []string
	if draftAgent == snap.ActiveAgentID {
		supportedEfforts = snap.SupportedEfforts
	}
	efforts := state.AvailableEffortsForModel(activeGroup, supportedEfforts)
	draftApproval = normalizeNoosphereApprovalMode(draftApproval)

	// Header
	ui.Column().
		Style(style.Width(style.Percent(100)), style.Padding(11, 14), style.Gap(3), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(7)).Children(func() {
				if ic := theme.Icon("sparkles"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Orange))
				}
				ui.Text("新建识海对话").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
				ui.Spacer()
				closeBtn := ui.ButtonBase().Key("nuh-nc-close").
					Style(
						style.Width(24),
						style.Height(24),
						style.Radius(6),
						style.Hover(style.Background(p.CardHover)),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					).
					Label("关闭新建识海对话")
				closeBtn.Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
					}
				})
				closeBtn.OnClick(func() {
					g.mu.Lock()
					g.newChatOpen = false
					g.mu.Unlock()
					openSig.Set(false)
				})
			})
			ui.Text("旧会话聊天记录将保留在当前页面上方，新对话将续接下方。").
				Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
		})

	// Scrollable body
	ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(426)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14), style.Gap(12)).Children(func() {
			// 0. Realm selector (when realms exist)
			if len(snap.Glance.Realms) > 0 {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					ui.Text("目标识海域").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(5), style.Wrap(true)).Children(func() {
						renderRealmChip := func(id, label string, dotColor style.Color, hasDot bool) {
							selected := draftRealm == id
							chipAttrs := []style.Attr{
								style.Height(26),
								style.Padding(0, 9),
								style.Gap(5),
								style.Radius(7),
								style.BorderWidth(1),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							}
							fg := p.Muted
							fw := 500
							if selected {
								chipAttrs = append(chipAttrs, style.Background(p.SelectedBg), style.BorderColor(p.Orange))
								fg = p.Ink
								fw = 650
							} else {
								chipAttrs = append(chipAttrs,
									style.Background(p.WellBg),
									style.BorderColor(p.Border),
									style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
								)
							}
							chip := ui.ButtonBase().Key("nuh-nc-realm-" + id).
								Style(chipAttrs...).
								Label("识海域 " + label)
							chip.Children(func() {
								if hasDot {
									ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dotColor), style.NoShrink(true))
								}
								ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
							})
							chip.OnClick(func() {
								g.mu.Lock()
								g.draftRealmID = id
								g.mu.Unlock()
								g.popRev().Bump()
							})
						}
						renderRealmChip("", "自动 / 默认域", style.Color{}, false)
						for _, r := range snap.Glance.Realms {
							r := r
							rname := firstNonEmptyGlanceStr(r.Name, r.ID)
							renderRealmChip(r.ID, rname, realmTabDotColor(p, r), true)
						}
					})
				})
			}

			// 1. Agent selector
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
					ui.Text("Agent 引擎").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
					ui.Spacer()
					ui.Textf("%d 个引擎", len(snap.Agents)).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
				})
				if len(snap.Agents) == 0 {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(8, 10), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						ui.Text("当前未检测到已连接的 Agent 引擎").Style(style.FontSize(11.5), style.TextColor(p.Muted))
					})
				} else {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Wrap(true)).Children(func() {
						for _, ag := range snap.Agents {
							ag := ag
							selected := ag.ID == draftAgent
							online := strings.EqualFold(strings.TrimSpace(ag.Status), "ready")
							name := firstNonEmptyGlanceStr(ag.Name, ag.Kind, ag.ID)
							chipAttrs := []style.Attr{
								style.Height(30),
								style.Padding(0, 10),
								style.Gap(6),
								style.Radius(8),
								style.BorderWidth(1),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							}
							if selected {
								chipAttrs = append(chipAttrs, style.Background(p.SelectedBg), style.BorderColor(p.Orange))
							} else {
								chipAttrs = append(chipAttrs,
									style.Background(p.WellBg),
									style.BorderColor(p.Border),
									style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
								)
							}
							chip := ui.ButtonBase().Key("nuh-nc-agent-" + ag.ID).
								Style(chipAttrs...).
								Label("选择 Agent " + name)
							chip.Children(func() {
								if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
									ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
								}
								dotCol := p.Subtle
								if online {
									dotCol = p.Emerald
								}
								theme.StatusDot(dotCol, 6)
								fw := 500
								fg := p.Muted
								if selected {
									fw = 650
									fg = p.Ink
								} else if online {
									fg = p.Ink
								}
								ui.Text(name).Style(style.FontSize(12), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
							})
							chip.OnClick(func() {
								g.mu.Lock()
								changed := g.draftAgentID != ag.ID
								g.draftAgentID = ag.ID
								if changed {
									if ag.ID == snap.ActiveAgentID {
										g.draftProvider = snap.ComposerProvider
										g.draftModel = snap.ComposerModel
										g.draftEffort = state.NormalizeEffort(snap.ComposerEffort)
									} else {
										g.draftProvider = ""
										g.draftModel = ""
										g.draftEffort = ""
									}
								}
								g.mu.Unlock()
								g.popRev().Bump()
								g.fetchAgentModelsAsync(ag.ID)
							})
						}
					})
				}
			})

			// 2. Model selector
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
					ui.Text("模型").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
					ui.Spacer()
					if modelsLoading {
						ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
							theme.LiveSpinner(p, 11)
							ui.Text("加载模型列表…").Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
						})
					} else if len(groups) > 0 {
						ui.Textf("%d 个可用模型", len(groups)).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
					} else if modelsErr != "" {
						ui.Text("使用默认模型").Style(style.FontSize(10.5), style.TextColor(p.Amber), style.SingleLine(true))
					} else {
						ui.Text("使用默认模型").Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
					}
				})

				ui.Box().
					Style(style.Width(style.Percent(100)), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Overflow(style.Clip)).
					Children(func() {
						ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(132)).Children(func() {
							ui.Column().Style(style.Width(style.Percent(100)), style.Padding(4), style.Gap(2)).Children(func() {
								// Default model option
								defSel := draftModel == ""
								defAttrs := []style.Attr{
									style.Width(style.Percent(100)),
									style.Height(28),
									style.Padding(0, 9),
									style.Gap(7),
									style.Radius(6),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
								}
								if defSel {
									defAttrs = append(defAttrs, style.Background(p.SelectedBg))
								} else {
									defAttrs = append(defAttrs, style.Hover(style.Background(p.CardHover)))
								}
								defRow := ui.ButtonBase().Key("nuh-nc-model-default").
									Style(defAttrs...).
									Label("选择模型 默认模型")
								defRow.Children(func() {
									fw := 500
									if defSel {
										fw = 650
									}
									ui.Text("默认模型（跟随 Agent 推荐）").Style(style.FontSize(12), style.FontWeight(style.Weight(fw)), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
									if defSel {
										if ic := theme.Icon("check"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Orange))
										}
									}
								})
								defRow.OnClick(func() {
									g.mu.Lock()
									g.draftProvider = ""
									g.draftModel = ""
									g.mu.Unlock()
									g.popRev().Bump()
								})

								for _, grp := range groups {
									grp := grp
									selected := activeGroup != nil && activeGroup.Key == grp.Key
									rowAttrs := []style.Attr{
										style.Width(style.Percent(100)),
										style.Height(28),
										style.Padding(0, 9),
										style.Gap(7),
										style.Radius(6),
										style.Align(style.Center),
										style.Cursor(style.CursorPointer),
									}
									if selected {
										rowAttrs = append(rowAttrs, style.Background(p.SelectedBg))
									} else {
										rowAttrs = append(rowAttrs, style.Hover(style.Background(p.CardHover)))
									}
									row := ui.ButtonBase().Key("nuh-nc-model-" + grp.Key).
										Style(rowAttrs...).
										Label("选择模型 " + grp.BaseName)
									row.Children(func() {
										fw := 500
										if selected {
											fw = 650
										}
										ui.Text(grp.BaseName).Style(style.FontSize(12), style.FontWeight(style.Weight(fw)), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
										if grp.QuotaPct != nil {
											qCol := p.Emerald
											if grp.QuotaStatus == "tight" {
												qCol = p.Amber
											} else if grp.QuotaStatus == "exhausted" {
												qCol = p.Red
											}
											ui.Textf("余%.0f%%", *grp.QuotaPct).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(qCol), style.SingleLine(true))
										}
										if selected {
											if ic := theme.Icon("check"); ic != nil {
												ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Orange))
											}
										}
									})
									row.OnClick(func() {
										prov, mod, eff := state.ResolveModelID(grp, draftEffort)
										g.mu.Lock()
										g.draftProvider = prov
										g.draftModel = mod
										if draftEffort != "" && eff != "" {
											g.draftEffort = eff
										}
										g.mu.Unlock()
										g.popRev().Bump()
									})
								}
							})
						})
					})
			})

			// 3. Reasoning Effort selector (思考度)
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
					ui.Text("思考度").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
					ui.Spacer()
					curEffLbl := "默认"
					if l := state.EffortLabel(draftEffort); l != "" {
						curEffLbl = l
					}
					ui.Text(curEffLbl).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Orange), style.SingleLine(true))
				})
				ui.Row().
					Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(3), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
					Children(func() {
						renderEffSeg := func(val, label string, accent style.Color) {
							selected := draftEffort == val
							segAttrs := []style.Attr{
								style.Grow(1),
								style.Height(26),
								style.Radius(6),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
							}
							fg := p.Muted
							fw := 500
							if selected {
								segAttrs = append(segAttrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(accent))
								fg = p.Ink
								fw = 650
							} else {
								segAttrs = append(segAttrs, style.Hover(style.Background(p.CardHover)))
							}
							seg := ui.ButtonBase().Key("nuh-nc-effort-" + val).
								Style(segAttrs...).
								Label("思考度 " + label)
							seg.Children(func() {
								ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
							})
							seg.OnClick(func() {
								g.mu.Lock()
								g.draftEffort = val
								if activeGroup != nil && val != "" {
									prov, mod, eff := state.ResolveModelID(*activeGroup, val)
									g.draftProvider = prov
									g.draftModel = mod
									if eff != "" {
										g.draftEffort = eff
									}
								}
								g.mu.Unlock()
								g.popRev().Bump()
							})
						}
						renderEffSeg("", "默认", p.Orange)
						for _, opt := range efforts {
							renderEffSeg(opt.Value, opt.Label, theme.EffortColor(opt.Value))
						}
					})
			})

			// 4. Permission / Approval Mode selector (权限)
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("权限策略").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				permModes := []struct {
					id    string
					icon  string
					title string
					desc  string
					col   style.Color
				}{
					{"auto", "approval-auto", "自动", "常规读写自动放行", p.Emerald},
					{"manual", "approval-strict", "需审批", "操作前均需确认", p.Amber},
					{"full_access", "approval-full", "全自动", "自主执行免拦截", p.Orange},
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					for _, pm := range permModes {
						pm := pm
						selected := draftApproval == pm.id
						cardAttrs := []style.Attr{
							style.Grow(1),
							style.Padding(7, 8),
							style.Radius(8),
							style.BorderWidth(1),
							style.Align(style.Start),
							style.Cursor(style.CursorPointer),
						}
						if selected {
							cardAttrs = append(cardAttrs, style.Background(p.SelectedBg), style.BorderColor(pm.col))
						} else {
							cardAttrs = append(cardAttrs,
								style.Background(p.WellBg),
								style.BorderColor(p.Border),
								style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
							)
						}
						card := ui.ButtonBase().Key("nuh-nc-perm-" + pm.id).
							Style(cardAttrs...).
							Label("权限 " + pm.title)
						card.Children(func() {
							ui.Column().Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
								ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
									if ic := theme.Icon(pm.icon); ic != nil {
										col := p.Muted
										if selected {
											col = pm.col
										}
										ui.Icon(ic).Style(style.FontSize(13), style.TextColor(col))
									}
									fw := 550
									fg := p.Muted
									if selected {
										fw = 700
										fg = p.Ink
									}
									ui.Text(pm.title).Style(style.FontSize(12), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
								})
								ui.Text(pm.desc).Style(style.FontSize(10), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
							})
						})
						card.OnClick(func() {
							g.mu.Lock()
							g.draftApproval = pm.id
							g.mu.Unlock()
							g.popRev().Bump()
						})
					}
				})
			})
		})
	})

	// Footer: summary + cancel + confirm
	ui.Row().
		Style(style.Width(style.Percent(100)), style.Padding(10, 14), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			summary := formatNewChatSummary(snap.Agents, groups, draftAgent, draftProvider, draftModel, draftEffort, draftApproval)
			ui.Text(summary).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

			cancelBtn := ui.ButtonBase().Key("nuh-nc-cancel").
				Style(
					style.Height(28),
					style.Padding(0, 10),
					style.Radius(7),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("取消新建识海对话")
			cancelBtn.Children(func() {
				ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true))
			})
			cancelBtn.OnClick(func() {
				g.mu.Lock()
				g.newChatOpen = false
				g.mu.Unlock()
				openSig.Set(false)
			})

			confirmBtn := ui.ButtonBase().Key("nuh-new-chat-confirm").
				Style(
					style.Height(28),
					style.Padding(0, 12),
					style.Gap(5),
					style.Radius(7),
					style.Background(p.Orange),
					style.Hover(style.Background(p.Orange.Alpha(0.9))),
					style.Pressed(style.Opacity(0.86)),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Label("确认开启新对话")
			confirmBtn.Children(func() {
				if ic := theme.Icon("plus"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.SubmitInk))
				}
				ui.Text("开启新对话").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
			})
			confirmBtn.OnClick(func() {
				finalProv := draftProvider
				finalMod := draftModel
				finalEff := draftEffort
				if activeGroup != nil {
					pRes, mRes, eRes := state.ResolveModelID(*activeGroup, draftEffort)
					if pRes != "" {
						finalProv = pRes
					}
					if mRes != "" {
						finalMod = mRes
					}
					if draftEffort != "" && eRes != "" {
						finalEff = eRes
					}
				}
				opts := NewChatOptions{
					RealmID:      draftRealm,
					AgentID:      draftAgent,
					Provider:     finalProv,
					Model:        finalMod,
					Effort:       finalEff,
					ApprovalMode: draftApproval,
				}
				g.mu.Lock()
				g.newChatOpen = false
				onWithOpts := g.onNewChatWithOptions
				onLegacy := g.onNewChat
				g.mu.Unlock()
				openSig.Set(false)
				if onWithOpts != nil {
					onWithOpts(opts)
				} else if onLegacy != nil {
					onLegacy(opts.RealmID)
				} else {
					g.openNoosphereChat(opts.RealmID)
				}
			})
		})
}

func normalizeNoosphereApprovalMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "manual":
		return "manual"
	case "full_access", "full-access", "full":
		return "full_access"
	default:
		return "auto"
	}
}

func noosphereApprovalModeLabel(mode string) string {
	switch normalizeNoosphereApprovalMode(mode) {
	case "manual":
		return "需审批"
	case "full_access":
		return "全自动"
	default:
		return "自动"
	}
}

func formatNewChatSummary(agents []api.Agent, groups []state.ModelGroup, agentID, provider, model, effort, approval string) string {
	var parts []string
	agName := agentID
	for _, a := range agents {
		if a.ID == agentID {
			agName = firstNonEmptyGlanceStr(a.Name, a.Kind, a.ID)
			break
		}
	}
	if agName != "" {
		parts = append(parts, agName)
	}
	if model != "" {
		parts = append(parts, state.FormatModelTriggerLabel(groups, provider, model, effort))
	} else {
		if lbl := state.EffortLabel(effort); lbl != "" {
			parts = append(parts, "默认模型 · "+lbl)
		} else {
			parts = append(parts, "默认模型")
		}
	}
	parts = append(parts, noosphereApprovalModeLabel(approval))
	return strings.Join(parts, " · ")
}

func firstNonEmptyGlanceStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func realmTabDotColor(p theme.Palette, r api.NoosphereRealm) style.Color {
	key := strings.ToLower(strings.TrimSpace(r.Slug + " " + r.ID + " " + r.Name))
	switch {
	case strings.Contains(key, "work") || strings.Contains(key, "工作"):
		return p.Blue
	case strings.Contains(key, "life") || strings.Contains(key, "生活"):
		return p.Emerald
	case strings.Contains(key, "invest") || strings.Contains(key, "投资"):
		return p.Amber
	default:
		return p.Violet
	}
}

func (g *GlanceBar) renderChatHomeRealmTabs(p theme.Palette, snap *glanceSnapshot) {
	ui.Row().
		Key("glance-home-realm-tabs").
		Style(style.Height(28), style.Padding(2, 3), style.Gap(2), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			renderPill := func(id, label string, active bool) {
				btnAttrs := []style.Attr{
					style.Height(23),
					style.Padding(0, 8),
					style.Radius(6),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				}
				fg := p.Muted
				fw := 500
				if active {
					btnAttrs = append(btnAttrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
					fg = p.Ink
					fw = 650
				} else {
					btnAttrs = append(btnAttrs, style.Hover(style.Background(p.CardHover)))
				}
				btn := ui.ButtonBase().Key("glance-realm-pill-" + id).
					Style(btnAttrs...).
					Role(ui.RoleTab).
					Label("切换到 " + label)
				btn.Children(func() {
					ui.Text(label).Style(style.FontSize(11), style.FontWeight(style.Weight(fw)), style.TextColor(fg), style.SingleLine(true))
				})
				btn.OnClick(func() {
					g.selectRealm(id)
				})
			}

			renderPill("", "全部", snap.ActiveRealmID == "")
			for _, r := range snap.Glance.Realms {
				r := r
				rname := strings.TrimSpace(r.Name)
				if rname == "" {
					rname = r.ID
				}
				active := snap.ActiveRealmID != "" && (snap.ActiveRealmID == r.ID || strings.EqualFold(snap.ActiveRealmID, r.Slug))
				renderPill(r.ID, rname, active)
			}
		})
}

func (g *GlanceBar) selectRealm(realmID string) {
	var inChatHome bool
	if g.store != nil {
		g.store.Update(func(st *state.State) {
			inChatHome = st.Noosphere.ChatHomeActive || st.Noosphere.ActiveView == state.NoosphereTabChat
			st.Noosphere.ActiveRealmID = realmID
			st.Noosphere.Glance.ActiveRealmID = realmID
			st.Noosphere.Glance.ActiveRealmName = ""
			for _, r := range st.Noosphere.Glance.Realms {
				if r.ID == realmID {
					st.Noosphere.Glance.ActiveRealmName = r.Name
					break
				}
			}
		})
	}
	g.Refresh()
	if inChatHome {
		g.openNoosphereChat(realmID)
	}
}

func (g *GlanceBar) selectSubView(subTab string) {
	if g.store == nil || subTab == "" {
		return
	}
	g.store.Navigate(state.RouteNoosphere, subTab)
}

func (g *GlanceBar) renderQuickViewTabs(p theme.Palette, activeView string) {
	items := []struct {
		id    string
		label string
	}{
		{state.NoosphereTabPulse, "总览"},
		{state.NoosphereTabFlow, "分身"},
		{state.NoosphereTabCouncil, "推演"},
		{state.NoosphereTabConstellation, "脉络"},
		{state.NoosphereTabCodex, "准则"},
		{state.NoosphereTabPreFlight, "预审"},
	}
	ui.Row().
		Style(style.Height(26), style.Padding(2, 2), style.Gap(1), style.Radius(7), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center), style.NoShrink(true)).
		Children(func() {
			for _, it := range items {
				it := it
				active := activeView == it.id ||
					(it.id == state.NoosphereTabPulse && activeView == "overview") ||
					(it.id == state.NoosphereTabFlow && activeView == state.NoosphereTabSelf)
				btnAttrs := []style.Attr{
					style.Height(22),
					style.Padding(0, 6),
					style.Radius(5),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				}
				fg := p.Muted
				weight := 500
				if active {
					btnAttrs = append(btnAttrs, style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong))
					fg = p.Ink
					weight = 620
				} else {
					btnAttrs = append(btnAttrs, style.Hover(style.Background(p.CardHover)))
				}
				btn := ui.ButtonBase().Key("glance-tab-" + it.id).
					Style(btnAttrs...).
					Role(ui.RoleTab).
					Label("识海·" + it.label)
				btn.Children(func() {
					ui.Text(it.label).Style(style.FontSize(11), style.FontWeight(style.Weight(weight)), style.TextColor(fg), style.SingleLine(true))
				})
				btn.OnClick(func() {
					g.selectSubView(it.id)
				})
			}
		})
}

func (g *GlanceBar) renderMetricPill(p theme.Palette, label string, count int, highlight bool, accent, accentSoft style.Color, tip, targetTab string) {
	bg := p.WellBg
	border := p.Border
	numColor := p.Ink
	lblColor := p.Muted
	if highlight {
		bg = accentSoft
		border = accent
		numColor = accent
		lblColor = p.Ink
	}

	pillAttrs := []style.Attr{
		style.Height(26),
		style.Padding(0, 8),
		style.Gap(5),
		style.Radius(7),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
	}
	if !highlight {
		pillAttrs = append(pillAttrs, style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)))
	}
	pill := ui.ButtonBase().
		Style(pillAttrs...).
		Tooltip(tip)
	pill.Children(func() {
		ui.Text(label).Style(style.FontSize(11.5), style.TextColor(lblColor), style.SingleLine(true))
		ui.Textf("%d", count).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(numColor), style.SingleLine(true))
	})
	pill.OnClick(func() {
		if targetTab != "" {
			g.selectSubView(targetTab)
		}
	})
}

func (g *GlanceBar) openNoosphereChat(realmID string) {
	var (
		sessions   []api.Session
		realms     []api.NoosphereRealm
		concierge  *api.ConciergeLiveState
		inChatHome bool
	)
	if g.store != nil {
		g.store.Read(func(st *state.State) {
			inChatHome = st.Noosphere.ChatHomeActive
			sessions = make([]api.Session, 0, len(st.Sessions))
			for _, s := range st.Sessions {
				sessions = append(sessions, s)
			}
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
			if len(realms) == 0 && st.Noosphere.Overview != nil {
				realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
			}
			if st.Noosphere.Concierge != nil {
				cp := *st.Noosphere.Concierge
				concierge = &cp
			}
		})
	}

	// When an api.Client is available, resolve authoritatively via GET /api/v1/concierge/state + overview.
	if g.client != nil {
		seq := g.chatOpenSeq.Add(1)
		g.mu.Lock()
		g.openingChat = true
		g.mu.Unlock()
		g.localRev().Notify()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			found, csPtr, ovRealms, err := g.client.LookupNoosphereChatSessionWithState(ctx, sessions, realmID)
			if g.chatOpenSeq.Load() != seq {
				return
			}
			g.mu.Lock()
			g.openingChat = false
			g.mu.Unlock()
			g.localRev().Notify()

			if csPtr != nil && g.store != nil {
				g.store.Update(func(st *state.State) {
					cp := *csPtr
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = csPtr.BoundMode
				})
			}

			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				g.dispatchOpenChat(found.AgentID, found.ID)
				return
			}

			effRealms := ovRealms
			if len(effRealms) == 0 {
				effRealms = realms
			}
			effConcierge := csPtr
			if effConcierge == nil {
				effConcierge = concierge
			}
			if local := api.ResolveNoosphereChatSession(sessions, effRealms, effConcierge, realmID); local != nil {
				g.dispatchOpenChat(local.AgentID, local.ID)
				return
			}
			if inChatHome {
				if g.store != nil {
					g.store.Update(func(st *state.State) {
						if st.Noosphere.ChatHomeActive {
							st.ActiveSessionKey = ""
						}
					})
					g.store.PushToast("当前域暂无活跃识海会话，点击「+ 新对话」可立即开启", state.ToastInfo, 3*time.Second)
				}
				return
			}
			if g.store != nil {
				g.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
			}
		}()
		return
	}

	// Offline / test fallback when client is nil.
	if local := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID); local != nil {
		g.dispatchOpenChat(local.AgentID, local.ID)
		return
	}
	if inChatHome && g.store != nil {
		g.store.Update(func(st *state.State) {
			if st.Noosphere.ChatHomeActive {
				st.ActiveSessionKey = ""
			}
		})
	}
	if g.store != nil {
		g.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
	}
}

func (g *GlanceBar) dispatchOpenChat(agentID, sessionID string) {
	if g.onOpenChat != nil {
		if g.store != nil {
			g.store.Update(func(st *state.State) {
				st.Noosphere.ActiveView = "chat"
			})
		}
		g.onOpenChat(agentID, sessionID)
		return
	}
	if g.store != nil {
		g.store.Update(func(st *state.State) {
			st.Noosphere.ActiveView = "chat"
		})
		g.store.SetActiveSession(agentID, sessionID)
	}
}

func resolveRealmName(gl api.NoosphereGlance, activeID string) string {
	if s := strings.TrimSpace(gl.ActiveRealmName); s != "" {
		return s
	}
	for _, r := range gl.Realms {
		if activeID != "" && (r.ID == activeID || strings.EqualFold(r.Slug, activeID)) {
			if strings.TrimSpace(r.Name) != "" {
				return strings.TrimSpace(r.Name)
			}
		}
	}
	if activeID != "" {
		return activeID
	}
	return "全域"
}

func lookupLocalNoosphereSession(sessions []api.Session, realms []api.NoosphereRealm, concierge *api.ConciergeLiveState, realmID string) (agentID, sessionID string, ok bool) {
	found := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID)
	if found == nil || found.AgentID == "" || found.ID == "" {
		return "", "", false
	}
	return found.AgentID, found.ID, true
}
