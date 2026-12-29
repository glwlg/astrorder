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

	newChatBtnHandle ui.Handle

	mu            sync.RWMutex
	loading       bool
	openingChat   bool
	selfUnread    int
	selfSummary   string
	lastErr       string
	initialLoaded atomic.Bool
	chatOpenSeq   atomic.Int64
	lastBarWidth  float32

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
		agentModels:        make(map[string][]api.ModelChoice),
		agentModelsLoading: make(map[string]bool),
		agentModelsErr:     make(map[string]string),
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
	if was && g.store != nil {
		g.store.Update(func(*state.State) {})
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
	}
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
	if g.client == nil {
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

	var realmID string
	g.store.Read(func(st *state.State) {
		realmID = st.Noosphere.ActiveRealmID
	})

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
	}()
}

// View renders the compact Braun ET66 Noosphere glance strip.
func (g *GlanceBar) View(c *ui.Context) {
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
		g.renderUnifiedChatHomeHeader(c, p, &snap)
		return
	}

	realmName := resolveRealmName(snap.Glance, snap.ActiveRealmID)
	pendingDecisions := snap.Glance.PendingCount + snap.SelfUnread
	activeBriefs := len(snap.Glance.LiveSessions)

	barW := g.lastBarWidth
	if barW <= 0 {
		barW, _ = c.Size()
	}
	hasRealmTabs := snap.ChatHomeActive && len(snap.Glance.Realms) > 0
	showExtraMeta := barW == 0 || (!hasRealmTabs && barW >= 640) || (hasRealmTabs && barW >= 1280)
	showQuickTabs := (!hasRealmTabs && barW >= 880) || (hasRealmTabs && barW >= 1140)

	bar := ui.Row(c).
		FillWidth().
		MinHeight(46).
		Padding(7, 16).
		Gap(8).
		Background(p.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		AlignItems(ui.Center).
		Role(ui.RoleRegion).
		Label("识海状态条")
	bar.Children(func() {
		// Active realm + live status badge (interactive realm switcher if multiple realms exist)
		g.renderRealmBadge(c, p, &snap, realmName)

		// In 识海对话页 (entered via clicking 会话 inside a chat session), expose 1-click horizontal Realm Tabs
		// matching NoosphereUnifiedHome.tsx nuh-realm-tabs (全部 / 工作域 / 个人投资 / 生活域).
		if snap.ChatHomeActive && len(snap.Glance.Realms) > 0 {
			g.renderChatHomeRealmTabs(c, p, &snap)
		}

		// Telemetry capsule 1: Pending Self decisions count (click switches to Pulse)
		g.renderMetricPill(c, p, "待决决策", pendingDecisions, pendingDecisions > 0, p.Orange, p.OrangeSoft, "待处理的分身决策与同化提案（点击前往脉冲总览）", state.NoosphereTabPulse)

		// Telemetry capsule 2: Active briefs count (click switches to Self Chamber)
		g.renderMetricPill(c, p, "活跃简报", activeBriefs, activeBriefs > 0, p.Violet, p.VioletSoft, "当前活跃的识海简报与关联会话（点击前往自我收件箱）", state.NoosphereTabSelf)

		// Compact memory / principle summary chip when space permits (click switches to Codex)
		if showExtraMeta && (snap.Glance.MemoryCount > 0 || snap.Glance.PrincipleCount > 0) {
			codexPill := ui.ButtonBase(c).
				Height(26).
				Padding(0, 8).
				Gap(6).
				Radius(7).
				Background(p.WellBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Tooltip("点击打开准则与记忆库").
				Shrink(0)
			if codexPill.Hovered() {
				codexPill.Background(p.CardHover).Border(1, p.BorderStrong)
			}
			codexPill.Children(func() {
				ui.Text(c, fmt.Sprintf("记忆 %d · 准则 %d", snap.Glance.MemoryCount, snap.Glance.PrincipleCount)).
					FontSize(11).
					TextColor(p.Muted).
					SingleLine()
			})
			if codexPill.Clicked() {
				g.selectSubView(state.NoosphereTabCodex)
			}
		}

		// Compact Noosphere sub-view quick-switch trough
		if showQuickTabs {
			g.renderQuickViewTabs(c, p, snap.ActiveView)
		}

		// Flexible spacer
		ui.Box(c).Grow(1)

			// Refresh button
			refreshBtn := ui.ButtonBase(c).
				Height(28).
				Padding(0, 9).
				Gap(5).
				Radius(7).
				Background(p.CardBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("刷新识海").
				Tooltip("刷新识海概览与待决状态").
				Shrink(0)
			if refreshBtn.Hovered() {
				refreshBtn.Background(p.CardHover).Border(1, p.BorderStrong)
			}
			refreshBtn.Children(func() {
				if snap.Loading {
					theme.LiveSpinner(c, p, 13)
				} else if ic := theme.Icon("refresh"); ic != nil {
					ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
				}
				ui.Text(c, "刷新").FontSize(12).TextColor(p.Ink).SingleLine()
			})
			if refreshBtn.Clicked() {
				g.Refresh()
			}

			// Quick jump button: 打开识海对话
			openBtn := ui.ButtonBase(c).
				Height(28).
				Padding(0, 12).
				Gap(6).
				Radius(7).
				Background(p.Orange).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("打开识海对话").
				Tooltip("跳转到当前域的活跃识海对话").
				Shrink(0)
			openBtn.Children(func() {
				if snap.OpeningChat {
					theme.LiveSpinner(c, p, 12)
				} else if ic := theme.Icon("chat"); ic != nil {
					ui.Icon(c, ic).FontSize(13).TextColor(p.SubmitInk)
				}
				ui.Text(c, "打开识海对话").FontSize(12).FontWeight(600).TextColor(p.SubmitInk).SingleLine()
			})
			if openBtn.Clicked() {
				g.openNoosphereChat(snap.ActiveRealmID)
			}
		})
	if b := bar.Bounds(); b.W > 0 {
		g.lastBarWidth = b.W
	}
}

func (g *GlanceBar) renderRealmBadge(c *ui.Context, p theme.Palette, snap *glanceSnapshot, realmName string) {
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

	badge := ui.ButtonBase(c).
		Height(28).
		Padding(0, 10).
		Gap(7).
		Radius(8).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label("识海 · " + realmName).
		Tooltip("当前识海领域：" + realmName + "（" + statusLabel + "）").
		Shrink(0)
	if badge.Hovered() {
		badge.Background(p.CardHover)
	}
	badge.Children(func() {
		if bmp := theme.UIIconBitmap("noosphere"); bmp != nil {
			ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
		} else if ic := theme.Icon("noosphere"); ic != nil {
			ui.Icon(c, ic).FontSize(15).TextColor(p.Violet).Shrink(0)
		}
		brandTitle := "识海"
		if snap.ChatHomeActive {
			brandTitle = "识海对话"
		}
		ui.Text(c, brandTitle).FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
		ui.Box(c).Width(1).Height(12).Background(p.Border)
		ui.Text(c, realmName).FontSize(12).FontWeight(600).TextColor(p.Violet).SingleLine()
		theme.StatusDot(c, statusColor, 6.5)
		ui.Text(c, statusLabel).FontSize(10.5).TextColor(p.Muted).SingleLine()
		if len(snap.Glance.Realms) > 1 {
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(c, ic).FontSize(11).TextColor(p.Subtle).Shrink(0)
			}
		}
	})

	if len(snap.Glance.Realms) > 1 {
		shadow := ui.RGBA(18, 19, 24, 0.16)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.52)
		}
		badge.PopoverMenuButton(func(m *ui.Menu) {
			if m.Item("全域").Radio(snap.ActiveRealmID == "").Chosen() {
				g.selectRealm("")
			}
			m.Separator()
			for _, r := range snap.Glance.Realms {
				rid := r.ID
				rname := r.Name
				if rname == "" {
					rname = rid
				}
				if m.Item(rname).Radio(snap.ActiveRealmID == rid).Chosen() {
					g.selectRealm(rid)
				}
			}
		}, ui.PopoverMenuButtonOptions{
			Panel: func(panel ui.Element) {
				panel.Background(p.CardBg).
					Border(1, p.BorderStrong).
					Radius(10).
					Padding(4).
					NoShadow().
					Shadow(0, 12, 28, -4, shadow)
			},
			Item: func(item ui.Element) {
				item.Padding(6, 10).Radius(6).FontSize(12.5)
			},
		})
	}
}

// renderUnifiedChatHomeHeader renders the 1:1 2-row NoosphereUnifiedHome header
// matching original WebView's NoosphereUnifiedHome.tsx (orig_02_chat.png):
// Row 1 (50px): [noosphere.webp] 识海 + underline realm tabs (全部 / 识海消息 / ● 工作 / ● 生活 / 个人投资) + engine pill + 新对话 + sidecar toggle.
// Row 2 (30px): N 记忆 · M 准则 + 跨域日程提醒 (K) on left, subtle 总览 / 脉络 / 准则 links on right.
func (g *GlanceBar) renderUnifiedChatHomeHeader(c *ui.Context, p theme.Palette, snap *glanceSnapshot) {
	bar := ui.Column(c).
		Key("nuh-unified-header").
		FillWidth().
		Background(p.CanvasBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Clip().
		Role(ui.RoleRegion).
		Label("识海对话顶栏")
	barW := g.lastBarWidth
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
	bar.Children(func() {
			// Row 1: Brand + Scrollable Realm Underline Tabs + Responsive Right Controls
			ui.Row(c).
				FillWidth().
				Height(50).
				Padding(0, rowPadX).
				Gap(rowGap).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Clip().
				Children(func() {
					// Brand: noosphere.webp + 识海
					ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
						if bmp := theme.UIIconBitmap("noosphere"); bmp != nil {
							ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain).Radius(5).Shrink(0)
						} else if ic := theme.Icon("noosphere"); ic != nil {
							ui.Icon(c, ic).FontSize(17).TextColor(p.Violet).Shrink(0)
						}
						if !ultraCompact {
							ui.Text(c, "识海").FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine()
						}
					})

					// Underline realm tabs in a flexible horizontal scroll lane so narrow
					// chat widths (e.g. beside a wide Sidecar) never lock or overflow!
					ui.ScrollHorizontal(c).
						Key("nuh-realm-tabs-scroll").
						Scrollbars(false).
						Grow(1).
						Shrink(1).
						MinWidth(0).
						Height(50).
						Children(func() {
							ui.Row(c).Key("nuh-realm-tabs").Height(50).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						renderTab := func(key, label string, dotColor ui.Color, hasDot bool, badge int, active bool, onClick func()) {
							tabPadX := float32(10)
							if compact {
								tabPadX = 7
							}
							tab := ui.ButtonBase(c.Key("nuh-tab-"+key)).
								Height(50).
								Padding(0, tabPadX).
								Gap(5).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Role(ui.RoleTab).
								Label(label).
								Shrink(0)
							fg := p.Muted
							fw := 500
							if active {
								fg = p.Ink
								fw = 700
							} else if tab.Hovered() {
								fg = p.Ink
							}
							tab.Children(func() {
								if hasDot {
									ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
								}
								ui.Text(c, label).FontSize(12.5).FontWeight(fw).TextColor(fg).SingleLine()
								if badge > 0 {
									ui.Box(c).
										Padding(1, 5).
										Radius(99).
										Background(p.OrangeSoft).
										Children(func() {
											ui.Text(c, fmt.Sprintf("%d", badge)).FontSize(10).FontWeight(700).TextColor(p.Orange).SingleLine()
										})
								}
								if active {
									ui.Box(c).
										Absolute().
										Left(6).
										Right(6).
										Bottom(0).
										Height(2).
										Radius(2).
										Background(p.Blue)
								}
							})
							if tab.Clicked() && onClick != nil {
								onClick()
							}
						}

						renderTab("all", "全部", ui.Color{}, false, 0, !snap.ChatHomeSelfInbox && snap.ActiveRealmID == "", func() {
							g.store.Update(func(st *state.State) { st.Noosphere.ChatHomeSelfInbox = false })
							g.selectRealm("")
						})
						renderTab("inbox", "识海消息", ui.Color{}, false, snap.SelfUnread, snap.ChatHomeSelfInbox, func() {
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
								g.store.Update(func(st *state.State) { st.Noosphere.ChatHomeSelfInbox = false })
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
					ui.Row(c).Gap(rightGap).AlignItems(ui.Center).Shrink(0).Children(func() {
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
						engBtn := ui.ButtonBase(c.Key("nuh-engine-pill")).
							Height(28).
							Padding(0, engPadX).
							Gap(5).
							Radius(8).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("切换识海引擎与配置").
							Tooltip("引擎：" + engName + " · 选择新建识海对话的 Agent、模型、思考度与权限").
							Shrink(0)
						if engBtn.Hovered() {
							engBtn.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						engBtn.Children(func() {
							if bmp := theme.AgentBrandBitmap(snap.ActiveAgentKind, p.Dark); bmp != nil {
								ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
							}
							if !ultraCompact {
								et := ui.Text(c, engName).FontSize(12).FontWeight(550).TextColor(p.Ink).SingleLine()
								if compact {
									et.MaxWidth(84).Ellipsis("…")
								}
							}
							if ic := theme.Icon("chevron-down"); ic != nil {
								ui.Icon(c, ic).FontSize(11).TextColor(p.Subtle).Shrink(0)
							}
						})
						if engBtn.Clicked() {
							g.toggleNewChatPopover(snap)
						}

						// Fullscreen 识海化身 launcher button (Task #15: lives in 识海会话页, NOT Left NavRail)
						avatarPadX := float32(10)
						if ultraCompact {
							avatarPadX = 7
						} else if compact {
							avatarPadX = 8
						}
						avatarBtn := ui.ButtonBase(c.Key("nuh-avatar-btn")).
							Height(28).
							Padding(0, avatarPadX).
							Gap(5).
							Radius(8).
							Background(p.VioletSoft).
							Border(1, p.Violet.Alpha(0.45)).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("识海化身").
							Tooltip("全屏打开识海化身（语音球与常驻管家）").
							Shrink(0)
						if avatarBtn.Hovered() {
							avatarBtn.Background(p.VioletSoft).Border(1, p.Violet)
						}
						avatarBtn.Children(func() {
							// Concentric luminous orb icon matching NoosphereUnifiedHome.tsx nuh-voice-btn
							ui.Box(c).
								Size(14, 14).
								Radius(7).
								Background(p.Violet.Alpha(0.18)).
								Border(1.2, p.Violet).
								Center().
								Shrink(0).
								Children(func() {
									ui.Box(c).Size(5, 5).Radius(3).Background(p.Violet)
								})
							if !ultraCompact {
								ui.Text(c, "化身").FontSize(12).FontWeight(650).TextColor(p.Violet).SingleLine()
							}
						})
						if avatarBtn.Clicked() {
							g.mu.RLock()
							avatarFn := g.onOpenAvatar
							g.mu.RUnlock()
							if avatarFn != nil {
								avatarFn(snap.ActiveRealmID)
							}
						}

						// + 新对话 button (Task #16: opens Agent / Model / Effort / Permission configurator)
						g.mu.RLock()
						newChatOpen := g.newChatOpen
						g.mu.RUnlock()
						newPadX := float32(10)
						if ultraCompact {
							newPadX = 7
						} else if compact {
							newPadX = 8
						}
						newBtn := ui.ButtonBase(c.Key("nuh-new-chat-btn")).
							Bind(&g.newChatBtnHandle).
							Height(28).
							Padding(0, newPadX).
							Gap(5).
							Radius(8).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("新建识海对话").
							Tooltip("选择 Agent、模型、思考度与权限开启新对话（旧会话记录将保留在页面上方）").
							Shrink(0)
						if newChatOpen {
							newBtn.Background(p.OrangeSoft).Border(1, p.Orange)
						} else if newBtn.Hovered() {
							newBtn.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						newBtn.Children(func() {
							fg := p.Ink
							if newChatOpen {
								fg = p.Orange
							}
							if snap.OpeningChat {
								theme.LiveSpinner(c, p, 12)
							} else if ic := theme.Icon("plus"); ic != nil {
								ui.Icon(c, ic).FontSize(12.5).TextColor(fg)
							}
							if !ultraCompact {
								ui.Text(c, "新对话").FontSize(12).FontWeight(550).TextColor(fg).SingleLine()
							}
						})
						if newBtn.Clicked() {
							g.toggleNewChatPopover(snap)
						}

						// Refresh icon button (hidden when ultra-compact to keep header clean)
						if !ultraCompact {
							refBtn := ui.ButtonBase(c.Key("nuh-refresh-btn")).
								Size(28, 28).
								Radius(7).
								AlignItems(ui.Center).
								Justify(ui.Center).
								Cursor(ui.CursorPointer).
								Label("刷新识海").
								Tooltip("刷新识海状态").
								Shrink(0)
							if refBtn.Hovered() {
								refBtn.Background(p.CardHover)
							}
							refBtn.Children(func() {
								if snap.Loading {
									theme.LiveSpinner(c, p, 13)
								} else if ic := theme.Icon("refresh"); ic != nil {
									ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
								}
							})
							if refBtn.Clicked() {
								g.Refresh()
							}
						}

						// Sidecar toggle icon button
						scBtn := ui.ButtonBase(c.Key("nuh-sidecar-toggle")).
							Size(28, 28).
							Radius(7).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("切换右侧工作台").
							Tooltip("切换右侧工作台 (Ctrl+\\)").
							Shrink(0)
						if snap.SidecarOpen {
							scBtn.Background(p.CardBg).Border(1, p.BorderStrong)
						} else if scBtn.Hovered() {
							scBtn.Background(p.CardHover)
						}
						scBtn.Children(func() {
							if bmp := theme.UIIconBitmap("sidecar-toggle"); bmp != nil {
								ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Shrink(0)
							} else if ic := theme.Icon("sidebar-right"); ic != nil {
								ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
							}
						})
						if scBtn.Clicked() && g.store != nil {
							g.store.ToggleSidecar()
						}
					})
				})

			// Row 2: Subtle telemetry sub-strip ("120 记忆 · 42 准则", 跨域日程提醒 pill, right-side 总览 / 脉络 / 准则 links)
			ui.Row(c).
				FillWidth().
				Height(30).
				Padding(0, rowPadX).
				Gap(8).
				AlignItems(ui.Center).
				Clip().
				Children(func() {
					ui.Text(c, fmt.Sprintf("%d 记忆 · %d 准则", snap.Glance.MemoryCount, snap.Glance.PrincipleCount)).
						FontSize(11).
						TextColor(p.Muted).
						SingleLine()

					alertCnt := snap.Glance.ConflictCount
					if alertCnt == 0 {
						alertCnt = snap.Glance.PendingCount
					}
					if alertCnt > 0 {
						alertLabel := fmt.Sprintf("跨域日程提醒 (%d)", alertCnt)
						if snap.Glance.ConflictCount == 0 {
							alertLabel = fmt.Sprintf("待处理事项 (%d)", alertCnt)
						}
						pill := ui.ButtonBase(c.Key("nuh-alert-pill")).
							Height(21).
							Padding(0, 8).
							Gap(5).
							Radius(99).
							Background(p.AmberSoft).
							Border(1, p.Amber.Alpha(0.45)).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label(alertLabel).
							Tooltip("查看识海脉冲总览").
							Shrink(0)
						pill.Children(func() {
							if ic := theme.Icon("calendar"); ic != nil {
								ui.Icon(c, ic).FontSize(11).TextColor(p.Amber)
							}
							ui.Text(c, alertLabel).FontSize(10.5).FontWeight(600).TextColor(p.Amber).SingleLine()
						})
						if pill.Clicked() {
							g.selectSubView(state.NoosphereTabPulse)
						}
					}

					ui.Spacer(c)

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
						btn := ui.ButtonBase(c.Key("nuh-link-"+lnk.id)).
							Height(22).
							Padding(0, 6).
							Radius(5).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("识海" + lnk.label).
							Shrink(0)
						fg := p.Muted
						if btn.Hovered() {
							btn.Background(p.CardHover)
							fg = p.Ink
						}
						btn.Children(func() {
							ui.Text(c, lnk.label).FontSize(11).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							g.selectSubView(lnk.id)
						}
					}
				})
		})
	if b := bar.Bounds(); b.W > 0 {
		g.lastBarWidth = b.W
	}

	g.mu.RLock()
	showPopover := g.newChatOpen
	g.mu.RUnlock()
	if showPopover {
		g.renderNewChatPopover(c, p, snap)
	}
}

func (g *GlanceBar) toggleNewChatPopover(snap *glanceSnapshot) {
	g.mu.Lock()
	if g.newChatOpen {
		g.newChatOpen = false
		g.mu.Unlock()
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

		if g.store != nil {
			g.store.Update(func(*state.State) {})
		}
	}(agentID, probeSessionID)
}

func (g *GlanceBar) renderNewChatPopover(c *ui.Context, p theme.Palette, snap *glanceSnapshot) {
	anchor := c.Resolve(g.newChatBtnHandle)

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

	shadow := ui.RGBA(18, 19, 24, 0.22)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.56)
	}

	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("nuh-new-chat-popover")).
			Width(438).
			MaxHeight(560).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 14, 34, -4, shadow).
			Clip().
			Role(ui.RoleDialog).
			Label("新建识海对话配置")

		if anchor.Valid() {
			panel.AttachTo(anchor, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginTop(6)
		} else {
			panel.Absolute().Top(54).Right(18)
		}

		panel.Children(func() {
			// Header
			ui.Column(c).
				WidthPercent(100).
				Padding(11, 14).
				Gap(3).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(7).Children(func() {
						if ic := theme.Icon("sparkles"); ic != nil {
							ui.Icon(c, ic).FontSize(14).TextColor(p.Orange)
						}
						ui.Text(c, "新建识海对话").FontSize(13.5).FontWeight(700).TextColor(p.Ink).SingleLine()
						ui.Spacer(c)
						closeBtn := ui.ButtonBase(c.Key("nuh-nc-close")).
							Size(24, 24).
							Radius(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关闭新建识海对话")
						if closeBtn.Hovered() {
							closeBtn.Background(p.CardHover)
						}
						closeBtn.Children(func() {
							if ic := theme.Icon("x"); ic != nil {
								ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
							}
						})
						if closeBtn.Clicked() {
							g.mu.Lock()
							g.newChatOpen = false
							g.mu.Unlock()
						}
					})
					ui.Text(c, "旧会话聊天记录将保留在当前页面上方，新对话将续接下方。").
						FontSize(11).
						TextColor(p.Muted).
						SingleLine()
				})

			// Scrollable body
			ui.Scroll(c).WidthPercent(100).MaxHeight(426).Children(func() {
				ui.Column(c).WidthPercent(100).Padding(12, 14).Gap(12).Children(func() {
					// 0. Realm selector (when realms exist)
					if len(snap.Glance.Realms) > 0 {
						ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
							ui.Text(c, "目标识海域").FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
							ui.Row(c).WidthPercent(100).Gap(5).Wrap().Children(func() {
								renderRealmChip := func(id, label string, dotColor ui.Color, hasDot bool) {
									selected := draftRealm == id
									chip := ui.ButtonBase(c.Key("nuh-nc-realm-"+id)).
										Height(26).
										Padding(0, 9).
										Gap(5).
										Radius(7).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("识海域 " + label).
										Shrink(0)
									fg := p.Muted
									fw := 500
									if selected {
										chip.Background(p.SelectedBg).Border(1, p.Orange)
										fg = p.Ink
										fw = 650
									} else {
										chip.Background(p.WellBg).Border(1, p.Border)
										if chip.Hovered() {
											chip.Background(p.CardHover).Border(1, p.BorderStrong)
											fg = p.Ink
										}
									}
									chip.Children(func() {
										if hasDot {
											ui.Box(c).Size(6, 6).Radius(3).Background(dotColor).Shrink(0)
										}
										ui.Text(c, label).FontSize(11.5).FontWeight(fw).TextColor(fg).SingleLine()
									})
									if chip.Clicked() {
										g.mu.Lock()
										g.draftRealmID = id
										g.mu.Unlock()
									}
								}
								renderRealmChip("", "自动 / 默认域", ui.Color{}, false)
								for _, r := range snap.Glance.Realms {
									r := r
									rname := firstNonEmptyGlanceStr(r.Name, r.ID)
									renderRealmChip(r.ID, rname, realmTabDotColor(p, r), true)
								}
							})
						})
					}

					// 1. Agent selector
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "Agent 引擎").FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
							ui.Spacer(c)
							ui.Text(c, fmt.Sprintf("%d 个引擎", len(snap.Agents))).FontSize(10.5).TextColor(p.Subtle).SingleLine()
						})
						if len(snap.Agents) == 0 {
							ui.Box(c).WidthPercent(100).Padding(8, 10).Radius(8).Background(p.WellBg).Border(1, p.Border).Children(func() {
								ui.Text(c, "当前未检测到已连接的 Agent 引擎").FontSize(11.5).TextColor(p.Muted)
							})
						} else {
							ui.Row(c).WidthPercent(100).Gap(6).Wrap().Children(func() {
								for _, ag := range snap.Agents {
									ag := ag
									selected := ag.ID == draftAgent
									online := strings.EqualFold(strings.TrimSpace(ag.Status), "ready")
									name := firstNonEmptyGlanceStr(ag.Name, ag.Kind, ag.ID)
									chip := ui.ButtonBase(c.Key("nuh-nc-agent-"+ag.ID)).
										Height(30).
										Padding(0, 10).
										Gap(6).
										Radius(8).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("选择 Agent " + name).
										Shrink(0)
									if selected {
										chip.Background(p.SelectedBg).Border(1, p.Orange)
									} else {
										chip.Background(p.WellBg).Border(1, p.Border)
										if chip.Hovered() {
											chip.Background(p.CardHover).Border(1, p.BorderStrong)
										}
									}
									chip.Children(func() {
										if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
										}
										dotCol := p.Subtle
										if online {
											dotCol = p.Emerald
										}
										theme.StatusDot(c, dotCol, 6)
										fw := 500
										fg := p.Muted
										if selected {
											fw = 650
											fg = p.Ink
										} else if online {
											fg = p.Ink
										}
										ui.Text(c, name).FontSize(12).FontWeight(fw).TextColor(fg).SingleLine()
									})
									if chip.Clicked() {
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
										g.fetchAgentModelsAsync(ag.ID)
									}
								}
							})
						}
					})

					// 2. Model selector
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "模型").FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
							ui.Spacer(c)
							if modelsLoading {
								ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
									theme.LiveSpinner(c, p, 11)
									ui.Text(c, "加载模型列表…").FontSize(10.5).TextColor(p.Subtle).SingleLine()
								})
							} else if len(groups) > 0 {
								ui.Text(c, fmt.Sprintf("%d 个可用模型", len(groups))).FontSize(10.5).TextColor(p.Subtle).SingleLine()
							} else if modelsErr != "" {
								ui.Text(c, "使用默认模型").FontSize(10.5).TextColor(p.Amber).SingleLine()
							} else {
								ui.Text(c, "使用默认模型").FontSize(10.5).TextColor(p.Subtle).SingleLine()
							}
						})

						ui.Box(c).
							WidthPercent(100).
							Radius(8).
							Background(p.WellBg).
							Border(1, p.Border).
							Clip().
							Children(func() {
								ui.Scroll(c).WidthPercent(100).MaxHeight(132).Children(func() {
									ui.Column(c).WidthPercent(100).Padding(4).Gap(2).Children(func() {
										// Default model option
										defSel := draftModel == ""
										defRow := ui.ButtonBase(c.Key("nuh-nc-model-default")).
											WidthPercent(100).
											Height(28).
											Padding(0, 9).
											Gap(7).
											Radius(6).
											AlignItems(ui.Center).
											Cursor(ui.CursorPointer).
											Label("选择模型 默认模型")
										if defSel {
											defRow.Background(p.SelectedBg)
										} else if defRow.Hovered() {
											defRow.Background(p.CardHover)
										}
										defRow.Children(func() {
											fw := 500
											if defSel {
												fw = 650
											}
											ui.Text(c, "默认模型（跟随 Agent 推荐）").FontSize(12).FontWeight(fw).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
											if defSel {
												if ic := theme.Icon("check"); ic != nil {
													ui.Icon(c, ic).FontSize(13).TextColor(p.Orange)
												}
											}
										})
										if defRow.Clicked() {
											g.mu.Lock()
											g.draftProvider = ""
											g.draftModel = ""
											g.mu.Unlock()
										}

										for _, grp := range groups {
											grp := grp
											selected := activeGroup != nil && activeGroup.Key == grp.Key
											row := ui.ButtonBase(c.Key("nuh-nc-model-"+grp.Key)).
												WidthPercent(100).
												Height(28).
												Padding(0, 9).
												Gap(7).
												Radius(6).
												AlignItems(ui.Center).
												Cursor(ui.CursorPointer).
												Label("选择模型 " + grp.BaseName)
											if selected {
												row.Background(p.SelectedBg)
											} else if row.Hovered() {
												row.Background(p.CardHover)
											}
											row.Children(func() {
												fw := 500
												if selected {
													fw = 650
												}
												ui.Text(c, grp.BaseName).FontSize(12).FontWeight(fw).TextColor(p.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
												if grp.QuotaPct != nil {
													qCol := p.Emerald
													if grp.QuotaStatus == "tight" {
														qCol = p.Amber
													} else if grp.QuotaStatus == "exhausted" {
														qCol = p.Red
													}
													ui.Text(c, fmt.Sprintf("余%.0f%%", *grp.QuotaPct)).Font("monospace").FontSize(10.5).TextColor(qCol).SingleLine()
												}
												if selected {
													if ic := theme.Icon("check"); ic != nil {
														ui.Icon(c, ic).FontSize(13).TextColor(p.Orange)
													}
												}
											})
											if row.Clicked() {
												prov, mod, eff := state.ResolveModelID(grp, draftEffort)
												g.mu.Lock()
												g.draftProvider = prov
												g.draftModel = mod
												if draftEffort != "" && eff != "" {
													g.draftEffort = eff
												}
												g.mu.Unlock()
											}
										}
									})
								})
							})
					})

					// 3. Reasoning Effort selector (思考度)
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "思考度").FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
							ui.Spacer(c)
							curEffLbl := "默认"
							if l := state.EffortLabel(draftEffort); l != "" {
								curEffLbl = l
							}
							ui.Text(c, curEffLbl).FontSize(10.5).FontWeight(600).TextColor(p.Orange).SingleLine()
						})
						ui.Row(c).
							WidthPercent(100).
							Padding(3).
							Gap(3).
							Radius(9).
							Background(p.WellBg).
							Border(1, p.Border).
							Children(func() {
								renderEffSeg := func(val, label string, accent ui.Color) {
									selected := draftEffort == val
									seg := ui.ButtonBase(c.Key("nuh-nc-effort-"+val)).
										Grow(1).
										Height(26).
										Radius(6).
										AlignItems(ui.Center).
										Justify(ui.Center).
										Cursor(ui.CursorPointer).
										Label("思考度 " + label)
									fg := p.Muted
									fw := 500
									if selected {
										seg.Background(p.CardBg).Border(1, accent)
										fg = p.Ink
										fw = 650
									} else if seg.Hovered() {
										seg.Background(p.CardHover)
										fg = p.Ink
									}
									seg.Children(func() {
										ui.Text(c, label).FontSize(11.5).FontWeight(fw).TextColor(fg).SingleLine()
									})
									if seg.Clicked() {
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
									}
								}
								renderEffSeg("", "默认", p.Orange)
								for _, opt := range efforts {
									renderEffSeg(opt.Value, opt.Label, theme.EffortColor(opt.Value))
								}
							})
					})

					// 4. Permission / Approval Mode selector (权限)
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						ui.Text(c, "权限策略").FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
						permModes := []struct {
							id    string
							icon  string
							title string
							desc  string
							col   ui.Color
						}{
							{"auto", "approval-auto", "自动", "常规读写自动放行", p.Emerald},
							{"manual", "approval-strict", "需审批", "操作前均需确认", p.Amber},
							{"full_access", "approval-full", "全自动", "自主执行免拦截", p.Orange},
						}
						ui.Row(c).WidthPercent(100).Gap(6).Children(func() {
							for _, pm := range permModes {
								pm := pm
								selected := draftApproval == pm.id
								card := ui.ButtonBase(c.Key("nuh-nc-perm-"+pm.id)).
									Grow(1).
									Padding(7, 8).
									Radius(8).
									AlignItems(ui.Start).
									Cursor(ui.CursorPointer).
									Label("权限 " + pm.title)
								if selected {
									card.Background(p.SelectedBg).Border(1, pm.col)
								} else {
									card.Background(p.WellBg).Border(1, p.Border)
									if card.Hovered() {
										card.Background(p.CardHover).Border(1, p.BorderStrong)
									}
								}
								card.Children(func() {
									ui.Column(c).WidthPercent(100).Gap(3).Children(func() {
										ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
											if ic := theme.Icon(pm.icon); ic != nil {
												col := p.Muted
												if selected {
													col = pm.col
												}
												ui.Icon(c, ic).FontSize(13).TextColor(col)
											}
											fw := 550
											fg := p.Muted
											if selected {
												fw = 700
												fg = p.Ink
											}
											ui.Text(c, pm.title).FontSize(12).FontWeight(fw).TextColor(fg).SingleLine()
										})
										ui.Text(c, pm.desc).FontSize(10).TextColor(p.Subtle).SingleLine().Ellipsis("…")
									})
								})
								if card.Clicked() {
									g.mu.Lock()
									g.draftApproval = pm.id
									g.mu.Unlock()
								}
							}
						})
					})
				})
			})

			// Footer: summary + cancel + confirm
			ui.Row(c).
				WidthPercent(100).
				Padding(10, 14).
				Gap(8).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(1, 0, 0, 0).
				BorderColor(p.Border).
				Shrink(0).
				Children(func() {
					summary := formatNewChatSummary(snap.Agents, groups, draftAgent, draftProvider, draftModel, draftEffort, draftApproval)
					ui.Text(c, summary).FontSize(11).TextColor(p.Muted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)

					cancelBtn := ui.ButtonBase(c.Key("nuh-nc-cancel")).
						Height(28).
						Padding(0, 10).
						Radius(7).
						Background(p.CardBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("取消新建识海对话").
						Shrink(0)
					if cancelBtn.Hovered() {
						cancelBtn.Background(p.CardHover).Border(1, p.BorderStrong)
					}
					cancelBtn.Children(func() {
						ui.Text(c, "取消").FontSize(12).TextColor(p.Ink).SingleLine()
					})
					if cancelBtn.Clicked() {
						g.mu.Lock()
						g.newChatOpen = false
						g.mu.Unlock()
					}

					confirmBtn := ui.ButtonBase(c.Key("nuh-new-chat-confirm")).
						Height(28).
						Padding(0, 12).
						Gap(5).
						Radius(7).
						Background(p.Orange).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label("确认开启新对话").
						Shrink(0)
					confirmBtn.Children(func() {
						if ic := theme.Icon("plus"); ic != nil {
							ui.Icon(c, ic).FontSize(12).TextColor(p.SubmitInk)
						}
						ui.Text(c, "开启新对话").FontSize(12).FontWeight(650).TextColor(p.SubmitInk).SingleLine()
					})
					if confirmBtn.Clicked() {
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
						if onWithOpts != nil {
							onWithOpts(opts)
						} else if onLegacy != nil {
							onLegacy(opts.RealmID)
						} else {
							g.openNoosphereChat(opts.RealmID)
						}
					}
				})
		})

		if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			g.mu.Lock()
			g.newChatOpen = false
			g.mu.Unlock()
		}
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

func realmTabDotColor(p theme.Palette, r api.NoosphereRealm) ui.Color {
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


func (g *GlanceBar) renderChatHomeRealmTabs(c *ui.Context, p theme.Palette, snap *glanceSnapshot) {
	ui.Row(c).
		Key("glance-home-realm-tabs").
		Height(28).
		Padding(2, 3).
		Gap(2).
		Radius(8).
		Background(p.WellBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			renderPill := func(id, label string, active bool) {
				btn := ui.ButtonBase(c.Key("glance-realm-pill-"+id)).
					Height(23).
					Padding(0, 8).
					Radius(6).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Role(ui.RoleTab).
					Label("切换到 " + label).
					Shrink(0)
				fg := p.Muted
				fw := 500
				if active {
					btn.Background(p.CardBg).Border(1, p.BorderStrong)
					fg = p.Ink
					fw = 650
				} else if btn.Hovered() {
					btn.Background(p.CardHover)
					fg = p.Ink
				}
				btn.Children(func() {
					ui.Text(c, label).FontSize(11).FontWeight(fw).TextColor(fg).SingleLine()
				})
				if btn.Clicked() {
					g.selectRealm(id)
				}
			}

			renderPill("", "全部", snap.ActiveRealmID == "")
			for _, r := range snap.Glance.Realms {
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

func (g *GlanceBar) renderQuickViewTabs(c *ui.Context, p theme.Palette, activeView string) {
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
	ui.Row(c).
		Height(26).
		Padding(2, 2).
		Gap(1).
		Radius(7).
		Background(p.WellBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Shrink(0).
		Children(func() {
			for _, it := range items {
				active := activeView == it.id ||
					(it.id == state.NoosphereTabPulse && activeView == "overview") ||
					(it.id == state.NoosphereTabFlow && activeView == state.NoosphereTabSelf)
				btn := ui.ButtonBase(c.Key("glance-tab-" + it.id)).
					Height(22).
					Padding(0, 6).
					Radius(5).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Role(ui.RoleTab).
					Label("识海·" + it.label).
					Shrink(0)
				fg := p.Muted
				weight := 500
				if active {
					btn.Background(p.CardBg).Border(1, p.BorderStrong)
					fg = p.Ink
					weight = 620
				} else if btn.Hovered() {
					btn.Background(p.CardHover)
					fg = p.Ink
				}
				btn.Children(func() {
					ui.Text(c, it.label).FontSize(11).FontWeight(weight).TextColor(fg).SingleLine()
				})
				if btn.Clicked() {
					g.selectSubView(it.id)
				}
			}
		})
}

func (g *GlanceBar) renderMetricPill(c *ui.Context, p theme.Palette, label string, count int, highlight bool, accent, accentSoft ui.Color, tip, targetTab string) {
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

	pill := ui.ButtonBase(c).
		Height(26).
		Padding(0, 8).
		Gap(5).
		Radius(7).
		Background(bg).
		Border(1, border).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Tooltip(tip).
		Shrink(0)
	if pill.Hovered() && !highlight {
		pill.Background(p.CardHover).Border(1, p.BorderStrong)
	}
	pill.Children(func() {
		ui.Text(c, label).FontSize(11.5).TextColor(lblColor).SingleLine()
		ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11.5).FontWeight(650).TextColor(numColor).SingleLine()
	})
	if pill.Clicked() && targetTab != "" {
		g.selectSubView(targetTab)
	}
}

func (g *GlanceBar) openNoosphereChat(realmID string) {
	var (
		sessions   []api.Session
		realms     []api.NoosphereRealm
		concierge  *api.ConciergeLiveState
		inChatHome bool
	)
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

	// When an api.Client is available, resolve authoritatively via GET /api/v1/concierge/state + overview.
	if g.client != nil {
		seq := g.chatOpenSeq.Add(1)
		g.mu.Lock()
		g.openingChat = true
		g.mu.Unlock()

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

			if csPtr != nil {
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
				g.store.Update(func(st *state.State) {
					if st.Noosphere.ChatHomeActive {
						st.ActiveSessionKey = ""
					}
				})
				g.store.PushToast("当前域暂无活跃识海会话，点击「+ 新对话」可立即开启", state.ToastInfo, 3*time.Second)
				return
			}
			g.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
		}()
		return
	}

	// Offline / test fallback when client is nil.
	if local := api.ResolveNoosphereChatSession(sessions, realms, concierge, realmID); local != nil {
		g.dispatchOpenChat(local.AgentID, local.ID)
		return
	}
	if inChatHome {
		g.store.Update(func(st *state.State) {
			if st.Noosphere.ChatHomeActive {
				st.ActiveSessionKey = ""
			}
		})
	}
	g.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
}

func (g *GlanceBar) dispatchOpenChat(agentID, sessionID string) {
	if g.onOpenChat != nil {
		g.store.Update(func(st *state.State) {
			st.Noosphere.ActiveView = "chat"
		})
		g.onOpenChat(agentID, sessionID)
		return
	}
	g.store.Update(func(st *state.State) {
		st.Noosphere.ActiveView = "chat"
	})
	g.store.SetActiveSession(agentID, sessionID)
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
