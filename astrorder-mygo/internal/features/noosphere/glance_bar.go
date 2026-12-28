// Package noosphere implements the compact Braun ET66 Noosphere top glance strip
// rendered when the workbench switches into 识海 mode.
package noosphere

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// GlanceBar renders a compact Braun ET66 top telemetry & quick-jump strip for 识海 mode:
// active Noosphere realm/status badge, pending Self decisions count, active briefs count,
// refresh button, and `打开识海对话` quick jump wired to LookupNoosphereChatSession.
type GlanceBar struct {
	store      *state.Store
	client     *api.Client
	onOpenChat func(agentID, sessionID string)

	mu            sync.RWMutex
	loading       bool
	openingChat   bool
	selfUnread    int
	selfSummary   string
	lastErr       string
	initialLoaded atomic.Bool
	lastBarWidth  float32
}

// NewGlanceBar constructs a Noosphere GlanceBar bound to store, client, and chat-open callback.
func NewGlanceBar(store *state.Store, client *api.Client, onOpenChat func(agentID, sessionID string)) *GlanceBar {
	return &GlanceBar{
		store:      store,
		client:     client,
		onOpenChat: onOpenChat,
	}
}

type glanceSnapshot struct {
	Dark              bool
	Connected         bool
	ActiveView        string
	ActiveRealmID     string
	ChatHomeActive    bool
	ChatHomeSelfInbox bool
	ActiveAgentKind   string
	ActiveAgentName   string
	SidecarOpen       bool
	Glance            api.NoosphereGlance
	Loading           bool
	OpeningChat       bool
	SelfUnread        int
	SelfSummary       string
	LastErr           string
}

func (g *GlanceBar) snapshot() glanceSnapshot {
	var snap glanceSnapshot
	g.store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.Connected = st.Connected
		snap.ActiveView = st.Noosphere.ActiveView
		snap.ActiveRealmID = st.Noosphere.ActiveRealmID
		snap.ChatHomeActive = st.Noosphere.ChatHomeActive
		snap.ChatHomeSelfInbox = st.Noosphere.ChatHomeSelfInbox
		snap.SidecarOpen = st.Sidecar.Open
		snap.Glance = st.Noosphere.Glance
		if snap.ActiveRealmID == "" {
			snap.ActiveRealmID = snap.Glance.ActiveRealmID
		}
		if sess, ok := st.Sessions[st.ActiveSessionKey]; ok {
			if ag, okA := st.Agents[sess.AgentID]; okA {
				snap.ActiveAgentKind = ag.Kind
				snap.ActiveAgentName = ag.Name
			}
		}
		if snap.ActiveAgentName == "" {
			for _, ag := range st.Agents {
				snap.ActiveAgentKind = ag.Kind
				snap.ActiveAgentName = ag.Name
				break
			}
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

		glance, gErr := g.client.GetNoosphereGlance(ctx, realmID)
		selfInfo, sErr := g.client.GetNoosphereSelf(ctx)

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

		if gErr == nil {
			g.store.Update(func(st *state.State) {
				st.Noosphere.Glance = glance
				if glance.ActiveRealmID != "" && st.Noosphere.ActiveRealmID == "" {
					st.Noosphere.ActiveRealmID = glance.ActiveRealmID
				}
			})
		} else {
			g.store.Update(func(st *state.State) {})
		}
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
	ui.Column(c).
		Key("nuh-unified-header").
		FillWidth().
		Background(p.CanvasBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Role(ui.RoleRegion).
		Label("识海对话顶栏").
		Children(func() {
			// Row 1: Brand + Realm Underline Tabs + Right Controls
			ui.Row(c).
				FillWidth().
				Height(50).
				Padding(0, 18).
				Gap(14).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Children(func() {
					// Brand: noosphere.webp + 识海
					ui.Row(c).Gap(7).AlignItems(ui.Center).Shrink(0).Children(func() {
						if bmp := theme.UIIconBitmap("noosphere"); bmp != nil {
							ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain).Radius(5).Shrink(0)
						} else if ic := theme.Icon("noosphere"); ic != nil {
							ui.Icon(c, ic).FontSize(17).TextColor(p.Violet).Shrink(0)
						}
						ui.Text(c, "识海").FontSize(15).FontWeight(700).TextColor(p.Ink).SingleLine()
					})

					// Underline realm tabs: 全部 | 识海消息 | ● 工作 | ● 生活 | 个人投资
					ui.Row(c).Key("nuh-realm-tabs").Height(50).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
						renderTab := func(key, label string, dotColor ui.Color, hasDot bool, badge int, active bool, onClick func()) {
							tab := ui.ButtonBase(c.Key("nuh-tab-"+key)).
								Height(50).
								Padding(0, 10).
								Gap(6).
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
							hasLive := realmHasLiveSession(snap.Glance.LiveSessions, r.ID)
							renderTab(r.ID, rname, dotCol, hasLive || active, 0, active, func() {
								g.store.Update(func(st *state.State) { st.Noosphere.ChatHomeSelfInbox = false })
								g.selectRealm(r.ID)
							})
						}
					})

					ui.Spacer(c)

					// Right actions: Active Engine badge + 新对话 + Refresh + Sidecar toggle
					ui.Row(c).Gap(7).AlignItems(ui.Center).Shrink(0).Children(func() {
						engName := strings.TrimSpace(snap.ActiveAgentName)
						if engName == "" {
							engName = "Antigravity"
						}
						// Compact engine pill
						ui.Row(c).
							Height(28).
							Padding(0, 10).
							Gap(6).
							Radius(8).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Shrink(0).
							Children(func() {
								if bmp := theme.AgentBrandBitmap(snap.ActiveAgentKind, p.Dark); bmp != nil {
									ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
								}
								ui.Text(c, engName).FontSize(12).FontWeight(550).TextColor(p.Ink).SingleLine()
							})

						// + 新对话 button
						newBtn := ui.ButtonBase(c.Key("nuh-new-chat-btn")).
							Height(28).
							Padding(0, 10).
							Gap(5).
							Radius(8).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("打开识海对话").
							Tooltip("定位或开启当前域的识海对话").
							Shrink(0)
						if newBtn.Hovered() {
							newBtn.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						newBtn.Children(func() {
							if snap.OpeningChat {
								theme.LiveSpinner(c, p, 12)
							} else if ic := theme.Icon("plus"); ic != nil {
								ui.Icon(c, ic).FontSize(12.5).TextColor(p.Ink)
							}
							ui.Text(c, "新对话").FontSize(12).FontWeight(550).TextColor(p.Ink).SingleLine()
						})
						if newBtn.Clicked() {
							g.openNoosphereChat(snap.ActiveRealmID)
						}

						// Refresh icon button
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
				Padding(0, 18).
				Gap(10).
				AlignItems(ui.Center).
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

func realmHasLiveSession(links []api.NoosphereLiveSessionLink, realmID string) bool {
	for _, l := range links {
		if l.RealmID == realmID && l.SessionID != "" {
			return true
		}
	}
	return false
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
	var sessions []api.Session
	var liveLinks []api.NoosphereLiveSessionLink
	g.store.Read(func(st *state.State) {
		sessions = make([]api.Session, 0, len(st.Sessions))
		for _, s := range st.Sessions {
			sessions = append(sessions, s)
		}
		liveLinks = append([]api.NoosphereLiveSessionLink(nil), st.Noosphere.Glance.LiveSessions...)
	})

	// When an api.Client is available, query LookupNoosphereChatSession asynchronously.
	if g.client != nil {
		g.mu.Lock()
		if g.openingChat {
			g.mu.Unlock()
			return
		}
		g.openingChat = true
		g.mu.Unlock()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			found, err := g.client.LookupNoosphereChatSession(ctx, sessions, realmID)
			g.mu.Lock()
			g.openingChat = false
			g.mu.Unlock()

			if err == nil && found != nil && found.ID != "" && found.AgentID != "" {
				g.dispatchOpenChat(found.AgentID, found.ID)
				return
			}
			// Fallback to local live links or managed noosphere workspace sessions.
			if aid, sid, ok := lookupLocalNoosphereSession(liveLinks, sessions, realmID); ok {
				g.dispatchOpenChat(aid, sid)
				return
			}
			g.store.PushToast("未找到活跃的识海对话会话", state.ToastInfo, 3*time.Second)
		}()
		return
	}

	// Offline / test fallback when client is nil.
	if aid, sid, ok := lookupLocalNoosphereSession(liveLinks, sessions, realmID); ok {
		g.dispatchOpenChat(aid, sid)
		return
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

func lookupLocalNoosphereSession(links []api.NoosphereLiveSessionLink, sessions []api.Session, realmID string) (agentID, sessionID string, ok bool) {
	for _, l := range links {
		if realmID != "" && l.RealmID != "" && l.RealmID != realmID {
			continue
		}
		if l.AgentID != "" && l.SessionID != "" {
			return l.AgentID, l.SessionID, true
		}
	}
	for _, l := range links {
		if l.AgentID != "" && l.SessionID != "" {
			return l.AgentID, l.SessionID, true
		}
	}
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		ws := strings.ToLower(strings.ReplaceAll(s.Workspace, `\`, "/"))
		if strings.Contains(ws, "noosphere-realms") {
			return s.AgentID, s.ID, true
		}
	}
	return "", "", false
}
