package mobile

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	mobilePinnedCollapsedLimit  = 4
	mobileProjectCollapsedLimit = 5
)

type mobileProjectGroup struct {
	Key             string
	CatalogID       string
	ProjectID       string
	SourceID        string
	ConnectionID    string
	AgentID         string
	Label           string
	Workspace       string
	Sessions        []api.Session
	LatestUpdatedAt string
	Pinned          bool
	Appearance      api.ProjectAppearance
}

func (g *mobileProjectGroup) targetID() string {
	if g == nil {
		return ""
	}
	if g.CatalogID != "" {
		return g.CatalogID
	}
	if g.ProjectID != "" {
		return g.ProjectID
	}
	return g.Key
}

func (g *mobileProjectGroup) effectiveWorkspace() string {
	if g == nil {
		return ""
	}
	if ws := strings.TrimSpace(g.Workspace); ws != "" {
		return ws
	}
	for _, s := range g.Sessions {
		if ws := strings.TrimSpace(s.WorktreeRootWorkspace); ws != "" {
			return ws
		}
		if ws := strings.TrimSpace(s.Workspace); ws != "" {
			return ws
		}
	}
	return ""
}

func (g *mobileProjectGroup) effectiveConnectionID(agents map[string]api.Agent) string {
	if g == nil {
		return ""
	}
	if cid := strings.TrimSpace(g.ConnectionID); cid != "" {
		return cid
	}
	if aid := strings.TrimSpace(g.AgentID); aid != "" {
		if ag, ok := agents[aid]; ok {
			return mobAgentEnvironment(ag)
		}
	}
	for _, s := range g.Sessions {
		if cid := strings.TrimSpace(s.ConnectionID); cid != "" {
			return cid
		}
		if ag, ok := agents[s.AgentID]; ok {
			return mobAgentEnvironment(ag)
		}
	}
	return ""
}

func (g *mobileProjectGroup) preferredAgentID(agents map[string]api.Agent) string {
	if g == nil {
		return ""
	}
	if aid := strings.TrimSpace(g.AgentID); aid != "" {
		if _, ok := agents[aid]; ok {
			return aid
		}
	}
	var bestID, bestAt string
	for _, s := range g.Sessions {
		aid := strings.TrimSpace(s.AgentID)
		if aid == "" {
			continue
		}
		if _, ok := agents[aid]; !ok {
			continue
		}
		if bestID == "" || state.CompareSessionTime(s.UpdatedAt, bestAt) > 0 {
			bestID = aid
			bestAt = s.UpdatedAt
		}
	}
	return bestID
}

type drawerRowKind uint8

const (
	dRowPinnedHeader drawerRowKind = iota
	dRowPinnedSession
	dRowPinnedDisclosure
	dRowProjectHeader
	dRowProjectSession
	dRowProjectDisclosure
	dRowBotsHeader
	dRowBotSession
	dRowEmpty
)

type drawerRow struct {
	Key          string
	Kind         drawerRowKind
	Label        string
	Count        int
	Session      api.Session
	SessKey      string
	DisplayTitle string
	RelTime      string
	AgentKind    string
	IsActive     bool
	IsUnread     bool
	Project      *mobileProjectGroup
	Expanded     bool
	HiddenCount  int
	ShowCollapse bool
	Dark         bool
	OledDark     bool
}

func drawerWidthForViewport(vw float32) float32 {
	if vw <= 0 {
		vw = 390
	}
	w := min(vw*0.82, 320)
	if w < 240 {
		w = 240
	}
	return w
}

func (m *MobileApp) drawerSearchText() string {
	if m.drawerSearchSig != nil {
		return m.drawerSearchSig.Peek()
	}
	return ""
}

type drawerSnapshot struct {
	ActiveSessionKey   string
	Agents             map[string]api.Agent
	SessionPins        map[string]bool
	UnreadSessions     map[string]bool
	SessionTimes       map[string]string
	ProjectAppearances map[string]api.ProjectAppearance
	CollapsedProjects  map[string]bool
	BotsCollapsed      bool
	PinnedSessions     []api.Session
	Projects           []mobileProjectGroup
	BotSessions        []api.Session
	CurrentProjectKey  string
	Searching          bool
}

// renderSessionDrawer renders the slide-in left Session Drawer over an interactive scrim backdrop.
// Supports both open state (draggable left to close) and live peek preview while edge-swiping right.
func (m *MobileApp) renderSessionDrawer() {
	showDrawer := ui.NewMemo(func() bool {
		m.drawerRev.Track()
		m.uiRev.Track()
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.ActiveSessionSig().Get()
		}
		edgeX := float32(0)
		if m.edgeDragOffsetSig != nil {
			edgeX = m.edgeDragOffsetSig.Get().X
		}
		return m.drawerOpen || edgeX > 2
	})

	isOpen := ui.NewMemo(func() bool {
		m.drawerRev.Track()
		m.uiRev.Track()
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.ActiveSessionSig().Get()
		}
		return m.drawerOpen
	})

	ui.Show(showDrawer, func() {
		ui.Overlay(func() {
			ui.Show(isOpen, m.renderOpenDrawerOverlay, m.renderPeekDrawerOverlay)
		})
	})
}

func (m *MobileApp) renderPeekDrawerOverlay() {
	c := ui.Current()
	sizeReader := c.Size()

	ui.Box().Key("mobile-drawer-peek-scrim").
		Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Right(0),
			style.Bottom(0),
			style.Dynamic(func() style.Attr {
				dw := drawerWidthForViewport(sizeReader.Get().Width)
				edgeX := float32(0)
				if m.edgeDragOffsetSig != nil {
					edgeX = m.edgeDragOffsetSig.Get().X
				}
				frac := min(float32(1), max(float32(0), edgeX/dw))
				return style.Background(style.RGBA(0, 0, 0, 0.42*frac))
			}),
		).
		PassThrough(true)

	ui.Column().Key("mobile-drawer-peek-panel").
		Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Bottom(0),
			style.BorderWidth(0, 1, 0, 0),
			style.Dynamic(func() style.Attr {
				p := m.currentPalette()
				dw := drawerWidthForViewport(sizeReader.Get().Width)
				edgeX := float32(0)
				if m.edgeDragOffsetSig != nil {
					edgeX = m.edgeDragOffsetSig.Get().X
				}
				shadow := style.RGBA(15, 17, 21, 0.22)
				if p.Dark {
					shadow = style.RGBA(0, 0, 0, 0.50)
				}
				return style.Of(
					style.Left(edgeX-dw),
					style.Width(dw),
					style.Background(p.SidebarBg),
					style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 4, Y: 0, Blur: 12, Spread: -2, Color: shadow}),
				)
			}),
		).
		PassThrough(true).
		Children(func() {
			m.renderDrawerPanelBody()
		})
}

func (m *MobileApp) renderOpenDrawerOverlay() {
	c := ui.Current()
	sizeReader := c.Size()
	drawerW := drawerWidthForViewport(sizeReader.Peek().Width)
	panelShownSig := ui.NewSignal(ui.Point{}).OwnedWrite()

	closeDrawer := func() {
		m.triggerHaptic()
		m.CloseDrawer()
	}

	// Full-screen interactive scrim backdrop; tapping outside panel or pressing Escape dismisses drawer.
	scrim := ui.Box().Key("mobile-drawer-scrim").
		Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Right(0),
			style.Bottom(0),
			style.Dynamic(func() style.Attr {
				p := m.currentPalette()
				shownX := panelShownSig.Get().X
				offX := float32(0)
				if m.drawerPanelOffsetSig != nil {
					offX = m.drawerPanelOffsetSig.Get().X
				}
				x := shownX
				if x == 0 && offX != 0 {
					x = offX
				}
				if x != 0 {
					dw := drawerWidthForViewport(sizeReader.Get().Width)
					frac := max(float32(0), min(float32(1), 1+x/dw))
					return style.Background(style.RGBA(0, 0, 0, 0.42*frac))
				}
				return style.Background(p.OverlayBackdrop)
			}),
		)
	scrim.OnClick(closeDrawer).OverlayShortcut(0, ui.KeyEscape, closeDrawer)

	// Left Braun ET66 slide-in drawer chassis (swipe left to close smoothly!)
	bounds := ui.Rect{X: -drawerW, W: drawerW}
	panel := ui.Column().Key("mobile-drawer-panel").
		Style(
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Bottom(0),
			style.BorderWidth(0, 1, 0, 0),
			style.Dynamic(func() style.Attr {
				p := m.currentPalette()
				dw := drawerWidthForViewport(sizeReader.Get().Width)
				shadow := style.RGBA(15, 17, 21, 0.22)
				if p.Dark {
					shadow = style.RGBA(0, 0, 0, 0.50)
				}
				return style.Of(
					style.Width(dw),
					style.Background(p.SidebarBg),
					style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 4, Y: 0, Blur: 12, Spread: -2, Color: shadow}),
				)
			}),
		).
		Label("会话抽屉")
	panel.Draggable(m.drawerPanelOffsetSig, ui.DraggableOptions{
		Axis:   style.Horizontal,
		Bounds: &bounds,
		Rigid:  true,
		Snap:   ui.Nearest(ui.Point{X: -drawerW}, ui.Point{}),
		Shown:  panelShownSig,
		OnSettle: func(at ui.Point) {
			if at.X <= -drawerW+1 {
				m.triggerHaptic()
				m.CloseDrawer()
			}
		},
	})
	panel.Children(func() {
		m.renderDrawerPanelBody()
	})
}

func (m *MobileApp) renderDrawerPanelBody() {
	c := ui.Current()
	safeAreaReader := c.SafeArea()

	// 1. Drawer top brand bar + New Session + Close
	ui.Dynamic(func() {
		p := m.currentPalette()
		sa := safeAreaReader.Get()
		topPad := max(sa.Top, float32(12))
		leftPad := max(sa.Left, float32(0))

		ui.Row().Key("mobile-drawer-header").
			Style(style.Width(style.Fill), style.Padding(topPad, 10, 10, leftPad+14), style.Gap(8), style.Align(style.Center), style.Justify(style.SpaceBetween), style.NoShrink(true)).
			Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
					if bmp := theme.BrandLogo(p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(24), style.Height(24), style.Radius(6), style.NoShrink(true))
					}
					ui.Text("星序会话").
						Style(style.FontSize(16), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
				})

				// "+ 新建会话" quick pill
				newBtn := ui.ButtonBase().Key("mobile-drawer-new-session").
					Style(
						style.Height(34),
						style.Padding(0, 10),
						style.Gap(5),
						style.Radius(9),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
					).
					Label("新建会话")
				newBtn.Children(func() {
					if ic := theme.Icon("plus"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(13.5), style.TextColor(p.Orange))
					}
					ui.Text("新建").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
				})
				newBtn.OnClick(func() {
					m.triggerHaptic()
					m.openNewSessionSheet(nil)
				})

				closeBtn := ui.ButtonBase().Key("mobile-drawer-close").
					Style(
						style.Width(34),
						style.Height(34),
						style.Radius(9),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(p.CardHover)),
						style.Pressed(style.Background(p.CardHover)),
					).
					Label("关闭会话抽屉")
				closeBtn.Children(func() {
					if ic := theme.Icon("x"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(16), style.TextColor(p.Muted))
					}
				})
				closeBtn.OnClick(func() {
					m.triggerHaptic()
					m.CloseDrawer()
				})
			})
	})

	// 2. Search input well (mounted stably outside dynamic search rebuilds so typing never loses focus)
	ui.Box().Key("mobile-drawer-search-wrap").
		Style(
			style.Width(style.Fill),
			style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0),
			style.Dynamic(func() style.Attr {
				p := m.currentPalette()
				leftPad := max(safeAreaReader.Get().Left, float32(0))
				return style.Of(
					style.Padding(0, 12, 10, leftPad+12),
					style.BorderColor(p.Border),
				)
			}),
		).
		Children(func() {
			well := ui.Row().
				Style(
					style.Width(style.Fill),
					style.Height(38),
					style.Padding(0, 10),
					style.Gap(7),
					style.Radius(10),
					style.BorderWidth(1),
					style.Align(style.Center),
					style.Dynamic(func() style.Attr {
						p := m.currentPalette()
						if !p.Dark {
							return style.Of(
								style.Background(p.CardBg),
								style.BorderColor(p.Border),
								style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: style.RGBA(24, 23, 19, 0.05), Inset: true}),
							)
						}
						return style.Of(
							style.Background(p.CardBg),
							style.BorderColor(p.Border),
							style.Shadow(style.BoxShadow{}),
						)
					}),
				).
				Role(ui.RoleSearch)
			well.Children(func() {
				if ic := theme.Icon("search"); ic != nil {
					ui.Icon(ic).Style(
						style.FontSize(15),
						style.TextColor(func() style.Color { return m.currentPalette().Subtle }),
						style.NoShrink(true),
					)
				}
				if m.drawerSearchSig != nil {
					ui.TextInputBase(m.drawerSearchSig).
						Placeholder("搜索会话或项目…").
						Search().
						Key("mobile-drawer-search-input").
						Style(
							style.Grow(1),
							style.MinWidth(0),
							style.FontSize(13.5),
							style.TextColor(func() style.Color { return m.currentPalette().Ink }),
							style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
						).
						Label("搜索会话")
				}

				ui.Show(func() bool { return m.drawerSearchSig != nil && m.drawerSearchSig.Get() != "" }, func() {
					ui.Dynamic(func() {
						p := m.currentPalette()
						clr := ui.ButtonBase().Key("mobile-drawer-search-clear").
							Style(
								style.Width(24),
								style.Height(24),
								style.Radius(12),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(p.WellBg)),
								style.Pressed(style.Background(p.WellBg)),
							).
							Label("清空搜索")
						clr.Children(func() {
							if ic := theme.Icon("x"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted))
							}
						})
						clr.OnClick(func() {
							if m.drawerSearchSig != nil {
								m.drawerSearchSig.Set("")
							}
						})
					})
				})
			})
		})

	// 3. Scrollable Pinned + Project Groups + Bots list
	itemsMemo := ui.NewMemoFunc(func() []drawerRow {
		m.drawerRev.Track()
		if m.drawerSearchSig != nil {
			_ = m.drawerSearchSig.Get()
		}
		dark := false
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
			_ = m.store.ActiveSessionSig().Get()
			_ = m.store.SidebarSig().Get()
			dark = m.store.DarkSig().Get()
		}
		oled := m.oledDark
		if m.oledDarkSig != nil {
			oled = m.oledDarkSig.Get()
		}
		now := c.Now()
		if now.IsZero() {
			now = time.Now()
		}
		_, rows := m.getCachedDrawerData(now)
		out := make([]drawerRow, len(rows))
		for i := range rows {
			r := rows[i]
			r.Dark = dark
			r.OledDark = oled
			out[i] = r
		}
		return out
	}, nil)

	ui.List(itemsMemo, func(it drawerRow) string { return it.Key }, func(row drawerRow, _ ui.ListRow) {
		p := m.paletteFor(row.Dark, row.OledDark)
		switch row.Kind {
		case dRowPinnedHeader:
			m.renderDrawerSectionHeader(p, "pin", row.Label, row.Count)
		case dRowPinnedSession:
			m.renderDrawerSessionRow(p, row, false, true)
		case dRowPinnedDisclosure:
			m.renderDrawerPinnedDisclosure(p, row)
		case dRowProjectHeader:
			m.renderDrawerProjectHeader(p, row.Project, row.Expanded)
		case dRowProjectSession:
			m.renderDrawerSessionRow(p, row, true, false)
		case dRowProjectDisclosure:
			m.renderDrawerProjectDisclosure(p, row)
		case dRowBotsHeader:
			m.renderDrawerBotsHeader(p, row.Label, row.Expanded)
		case dRowBotSession:
			m.renderDrawerSessionRow(p, row, true, false)
		case dRowEmpty:
			ui.Column().
				Style(style.Width(style.Fill), style.Padding(28, 12), style.Align(style.Center), style.Gap(8)).
				Children(func() {
					if ic := theme.Icon("chat"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(20), style.TextColor(p.Subtle))
					}
					ui.Text(row.Label).Style(style.FontSize(13), style.TextColor(p.Muted))
				})
		}
	}).KeepOffset(true).
		Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.MinHeight(0),
			style.Gap(3),
			style.Dynamic(func() style.Attr {
				leftPad := max(safeAreaReader.Get().Left, float32(0))
				return style.Padding(6, 10, 12, leftPad+10)
			}),
		).
		Key("mobile-drawer-list").
		Label("会话项目列表")

	// 4. Bottom connection / smart route status pill (tap to open Server Setup)
	ui.Dynamic(func() {
		m.uiRev.Track()
		m.drawerRev.Track()
		connected := false
		if m.store != nil {
			connected = m.store.ConnectedSig().Get()
			_ = m.store.ConnectionSig().Get()
		}
		p := m.currentPalette()
		sa := safeAreaReader.Get()
		botPad := max(sa.Bottom, float32(12))
		leftPad := max(sa.Left, float32(0))

		m.mu.RLock()
		activeURL := m.cfg.ActiveURL
		routeKind := m.routeKind
		m.mu.RUnlock()

		ui.Box().Key("mobile-drawer-footer").
			Style(style.Width(style.Fill), style.Padding(8, 12, botPad, leftPad+12), style.BorderColor(p.Border), style.Background(p.SidebarBg), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				dotCol := p.Red
				statusText := routeKindDisplayLabel(routeKind) + " · 离线"
				if connected {
					dotCol = p.Emerald
					statusText = routeKindDisplayLabel(routeKind) + " · 已连接"
				}
				hostText := serverHostLabel(activeURL)

				pill := ui.ButtonBase().Key("mobile-drawer-route-pill").
					Style(
						style.Width(style.Fill),
						style.MinHeight(46),
						style.Padding(8, 12),
						style.Gap(10),
						style.Radius(12),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
						style.Pressed(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
					).
					Label(statusText + " " + hostText)
				pill.Children(func() {
					theme.StatusDot(dotCol, 8)
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Text(statusText).
							Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						ui.Text(hostText).
							Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})
					if ic := theme.Icon("chevron-right"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Subtle), style.NoShrink(true))
					}
				})
				pill.OnClick(func() {
					m.triggerHaptic()
					m.CloseDrawer()
					m.OpenSetup()
				})
			})
	})
}

func (m *MobileApp) getCachedDrawerData(now time.Time) (*drawerSnapshot, []drawerRow) {
	ver := m.store.Version()
	minBucket := now.Unix() / 60
	search := strings.TrimSpace(m.drawerSearchText())
	if m.drawerCacheValid &&
		m.drawerCacheVer == ver &&
		m.drawerCacheMinute == minBucket &&
		m.drawerCacheSearch == search &&
		m.drawerCacheExpRev == m.drawerExpRev {
		return &m.cachedDrawerSnap, m.cachedDrawerRows
	}
	dsnap := m.captureDrawerSnapshot(now)
	for i := range dsnap.Projects {
		dsnap.Projects[i].Appearance = lookupMobileProjectAppearance(dsnap.ProjectAppearances, &dsnap.Projects[i])
	}
	rows := m.flattenDrawerRows(&dsnap, now)
	m.cachedDrawerSnap = dsnap
	m.cachedDrawerRows = rows
	m.drawerCacheVer = ver
	m.drawerCacheMinute = minBucket
	m.drawerCacheSearch = search
	m.drawerCacheExpRev = m.drawerExpRev
	m.drawerCacheValid = true
	return &m.cachedDrawerSnap, m.cachedDrawerRows
}

func (m *MobileApp) captureDrawerSnapshot(now time.Time) drawerSnapshot {
	search := strings.ToLower(strings.TrimSpace(m.drawerSearchText()))
	var dsnap drawerSnapshot
	dsnap.Searching = search != ""

	m.store.Read(func(st *state.State) {
		dsnap.ActiveSessionKey = st.ActiveSessionKey
		dsnap.BotsCollapsed = st.Sidebar.BotsCollapsed

		dsnap.Agents = make(map[string]api.Agent, len(st.Agents))
		for k, v := range st.Agents {
			dsnap.Agents[k] = v
		}
		dsnap.SessionPins = make(map[string]bool, len(st.SessionPins))
		for k, v := range st.SessionPins {
			if v {
				dsnap.SessionPins[k] = true
			}
		}
		dsnap.UnreadSessions = make(map[string]bool, len(st.UnreadSessions))
		for k, v := range st.UnreadSessions {
			if v {
				dsnap.UnreadSessions[k] = true
			}
		}
		dsnap.ProjectAppearances = make(map[string]api.ProjectAppearance, len(st.ProjectAppearances))
		for k, v := range st.ProjectAppearances {
			dsnap.ProjectAppearances[k] = v
		}
		// Copy explicit persisted collapsed states (preserving both true AND explicit false!).
		dsnap.CollapsedProjects = make(map[string]bool, len(st.Sidebar.CollapsedProjects))
		for k, v := range st.Sidebar.CollapsedProjects {
			dsnap.CollapsedProjects[k] = v
		}

		// Filter visible non-hidden sessions matching drawerSearch
		filtered := make([]api.Session, 0, len(st.Sessions))
		dsnap.SessionTimes = make(map[string]string, len(st.Sessions))
		for _, sess := range st.Sessions {
			if state.IsHiddenRailSession(sess) {
				continue
			}
			if search != "" {
				hay := strings.ToLower(sess.Title + " " + sess.ProjectName + " " + sess.Workspace + " " + sess.ID)
				if !strings.Contains(hay, search) {
					continue
				}
			}
			dsnap.SessionTimes[sess.Key()] = st.SessionActivityTime(sess)
			filtered = append(filtered, sess)
		}
		sort.Slice(filtered, func(i, j int) bool {
			pi := dsnap.SessionPins[filtered[i].Key()]
			pj := dsnap.SessionPins[filtered[j].Key()]
			if pi != pj {
				return pi
			}
			if cmp := state.CompareSessionTime(dsnap.SessionTimes[filtered[i].Key()], dsnap.SessionTimes[filtered[j].Key()]); cmp != 0 {
				return cmp > 0
			}
			return filtered[i].ID < filtered[j].ID
		})

		pinnedSet := make(map[string]bool)
		var regular []api.Session
		for _, sess := range filtered {
			key := sess.Key()
			if dsnap.SessionPins[key] {
				dsnap.PinnedSessions = append(dsnap.PinnedSessions, sess)
				pinnedSet[key] = true
				continue
			}
			if isMobileBotSession(sess, dsnap.Agents) {
				dsnap.BotSessions = append(dsnap.BotSessions, sess)
				continue
			}
			regular = append(regular, sess)
		}

		dsnap.Projects = buildMobileProjectGroups(st, regular, dsnap.Agents, search)

		// Active project defaults to expanded; fallback to first project.
		for _, g := range dsnap.Projects {
			for _, s := range g.Sessions {
				if s.Key() == dsnap.ActiveSessionKey {
					dsnap.CurrentProjectKey = g.Key
					break
				}
			}
			if dsnap.CurrentProjectKey != "" {
				break
			}
		}
		if dsnap.CurrentProjectKey == "" && len(dsnap.Projects) > 0 {
			dsnap.CurrentProjectKey = dsnap.Projects[0].Key
		}
	})

	_ = now
	return dsnap
}

func (m *MobileApp) isDrawerProjectCollapsed(dsnap *drawerSnapshot, proj *mobileProjectGroup) bool {
	if dsnap.Searching || proj == nil {
		return false
	}
	for _, k := range []string{proj.Key, proj.CatalogID, proj.ProjectID} {
		if k != "" {
			if collapsed, explicit := dsnap.CollapsedProjects[k]; explicit {
				return collapsed
			}
		}
	}
	// Default non-active projects to collapsed on mobile so long project lists stay clean.
	return dsnap.CurrentProjectKey != "" && proj.Key != dsnap.CurrentProjectKey
}

func (m *MobileApp) buildSessionDrawerRow(keyPrefix string, kind drawerRowKind, dsnap *drawerSnapshot, s api.Session, proj *mobileProjectGroup, now time.Time) drawerRow {
	sessKey := s.Key()
	agentKind := s.AgentID
	if ag, ok := dsnap.Agents[s.AgentID]; ok && ag.Kind != "" {
		agentKind = ag.Kind
	}
	sessTime := s.UpdatedAt
	if t := dsnap.SessionTimes[sessKey]; t != "" {
		sessTime = t
	}
	return drawerRow{
		Key:          keyPrefix + sessKey,
		Kind:         kind,
		Session:      s,
		SessKey:      sessKey,
		DisplayTitle: mobileDisplaySessionTitle(s),
		RelTime:      mobileRelativeTime(sessTime, now),
		AgentKind:    agentKind,
		IsActive:     dsnap.ActiveSessionKey == sessKey,
		IsUnread:     dsnap.UnreadSessions[sessKey],
		Project:      proj,
	}
}

func (m *MobileApp) flattenDrawerRows(dsnap *drawerSnapshot, now time.Time) []drawerRow {
	rows := make([]drawerRow, 0, len(dsnap.PinnedSessions)+len(dsnap.Projects)*4+len(dsnap.BotSessions)+4)

	// 1. Pinned sessions (collapsible when > 4, matching MobileSessionDrawer.tsx)
	if len(dsnap.PinnedSessions) > 0 {
		rows = append(rows, drawerRow{
			Key:   "d-sec:pinned",
			Kind:  dRowPinnedHeader,
			Label: "置顶会话",
			Count: len(dsnap.PinnedSessions),
		})
		selectedPinnedIdx := -1
		for idx, s := range dsnap.PinnedSessions {
			if s.Key() == dsnap.ActiveSessionKey {
				selectedPinnedIdx = idx
				break
			}
		}
		showAllPinned := dsnap.Searching || m.pinnedExpanded || len(dsnap.PinnedSessions) <= mobilePinnedCollapsedLimit || selectedPinnedIdx >= mobilePinnedCollapsedLimit
		visiblePinned := dsnap.PinnedSessions
		if !showAllPinned {
			visiblePinned = dsnap.PinnedSessions[:mobilePinnedCollapsedLimit]
		}
		for _, s := range visiblePinned {
			rows = append(rows, m.buildSessionDrawerRow("d-pin:", dRowPinnedSession, dsnap, s, nil, now))
		}
		if len(dsnap.PinnedSessions) > mobilePinnedCollapsedLimit && !dsnap.Searching {
			rows = append(rows, drawerRow{
				Key:          "d-pin:toggle",
				Kind:         dRowPinnedDisclosure,
				ShowCollapse: showAllPinned,
				HiddenCount:  len(dsnap.PinnedSessions) - len(visiblePinned),
			})
		}
	}

	// 2. Project groups
	for i := range dsnap.Projects {
		proj := &dsnap.Projects[i]
		collapsed := m.isDrawerProjectCollapsed(dsnap, proj)
		rows = append(rows, drawerRow{
			Key:      "d-proj:" + proj.Key,
			Kind:     dRowProjectHeader,
			Project:  proj,
			Expanded: !collapsed,
			Count:    len(proj.Sessions),
		})
		if collapsed {
			continue
		}
		selectedIdx := -1
		for idx, s := range proj.Sessions {
			if s.Key() == dsnap.ActiveSessionKey {
				selectedIdx = idx
				break
			}
		}
		showAll := dsnap.Searching || m.drawerExpandedProjects[proj.Key] || len(proj.Sessions) <= mobileProjectCollapsedLimit || selectedIdx >= mobileProjectCollapsedLimit
		visibleCount := len(proj.Sessions)
		if !showAll {
			visibleCount = mobileProjectCollapsedLimit
		}
		for j := 0; j < visibleCount; j++ {
			rows = append(rows, m.buildSessionDrawerRow("d-sess:", dRowProjectSession, dsnap, proj.Sessions[j], proj, now))
		}
		if len(proj.Sessions) > mobileProjectCollapsedLimit && !dsnap.Searching {
			rows = append(rows, drawerRow{
				Key:          "d-proj-more:" + proj.Key,
				Kind:         dRowProjectDisclosure,
				Project:      proj,
				ShowCollapse: showAll,
				HiddenCount:  len(proj.Sessions) - visibleCount,
			})
		}
	}

	// 3. Bot sessions (if present)
	if len(dsnap.BotSessions) > 0 {
		rows = append(rows, drawerRow{
			Key:      "d-sec:bots",
			Kind:     dRowBotsHeader,
			Label:    fmt.Sprintf("Bot (%d)", len(dsnap.BotSessions)),
			Count:    len(dsnap.BotSessions),
			Expanded: !dsnap.BotsCollapsed || dsnap.Searching,
		})
		if !dsnap.BotsCollapsed || dsnap.Searching {
			for _, s := range dsnap.BotSessions {
				rows = append(rows, m.buildSessionDrawerRow("d-bot:", dRowBotSession, dsnap, s, nil, now))
			}
		}
	}

	if len(rows) == 0 {
		msg := "暂无会话"
		if dsnap.Searching {
			msg = "没有匹配的会话或项目"
		}
		rows = append(rows, drawerRow{
			Key:   "d-empty",
			Kind:  dRowEmpty,
			Label: msg,
		})
	}
	return rows
}

func (m *MobileApp) renderDrawerSectionHeader(p theme.Palette, iconName, label string, count int) {
	ui.Row().
		Style(style.Width(style.Fill), style.Padding(8, 6, 4, 6), style.Gap(5), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
				if ic := theme.Icon(iconName); ic != nil {
					ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Orange))
				}
				ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
			})
			ui.Textf("%d", count).Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
		})
}

func (m *MobileApp) renderDrawerPinnedDisclosure(p theme.Palette, row drawerRow) {
	label := fmt.Sprintf("展开全部置顶 (%d)", row.HiddenCount)
	iconName := "chevron-down"
	if row.ShowCollapse {
		label = "收起置顶"
		iconName = "chevron-up"
	}
	btn := ui.ButtonBase().Key(row.Key).
		Style(
			style.Width(style.Fill),
			style.Height(34),
			style.Padding(0, 12),
			style.Gap(6),
			style.Radius(9),
			style.Background(p.WellBg),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		).
		Label(label)
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true))
	})
	btn.OnClick(func() {
		m.triggerHaptic()
		m.pinnedExpanded = !m.pinnedExpanded
		m.drawerExpRev++
		m.notifyDrawer()
	})
}

func (m *MobileApp) renderDrawerProjectHeader(p theme.Palette, proj *mobileProjectGroup, expanded bool) {
	if proj == nil {
		return
	}
	projCopy := *proj
	ap := projCopy.Appearance
	tint := theme.ProjectTintColor(ap.Color, p.Dark)

	outer := ui.Row().Key("d-proj-row:"+projCopy.Key).
		Style(
			style.Width(style.Fill),
			style.MinHeight(44),
			style.Padding(0, 6, 0, 8),
			style.Gap(4),
			style.Margin(4, 0, 0, 0),
			style.Radius(10),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.Border),
			style.Align(style.Center),
			style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
		)

	outer.Children(func() {
		if tint.A > 0 {
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(9), style.Width(3), style.Height(26), style.Background(tint), style.Radius(0, 2, 2, 0))
		}

		toggleBtn := ui.ButtonBase().Key("d-proj-toggle:"+projCopy.Key).
			Style(style.Grow(1), style.MinWidth(0), style.MinHeight(42), style.Gap(7), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label(projCopy.Label)

		toggleBtn.Children(func() {
			chev := "chevron-right"
			if expanded {
				chev = "chevron-down"
			}
			if ic := theme.Icon(chev); ic != nil {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Subtle), style.NoShrink(true))
			}

			renderMobileProjectIcon(p, ap, tint, expanded)

			ui.Text(projCopy.Label).
				Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

			ui.Box().
				Style(style.Padding(2, 6), style.Radius(99), style.Background(p.WellBg), style.NoShrink(true)).
				Children(func() {
					ui.Textf("%d", len(projCopy.Sessions)).
						Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				})

			if projCopy.Pinned {
				if ic := theme.Icon("pin"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Orange), style.NoShrink(true))
				}
			}
		})

		toggleBtn.OnClick(func() {
			m.triggerHaptic()
			projKey := projCopy.Key
			catID := projCopy.CatalogID
			pid := projCopy.ProjectID
			nextCollapsed := expanded // if currently expanded -> collapse (true); else expand (false)
			m.store.Update(func(st *state.State) {
				if st.Sidebar.CollapsedProjects == nil {
					st.Sidebar.CollapsedProjects = make(map[string]bool)
				}
				st.Sidebar.CollapsedProjects[projKey] = nextCollapsed
				// Keep any legacy/alias keys consistent when pre-populated by callers.
				if catID != "" && catID != projKey {
					if _, has := st.Sidebar.CollapsedProjects[catID]; has {
						st.Sidebar.CollapsedProjects[catID] = nextCollapsed
					}
				}
				if pid != "" && pid != projKey {
					if _, has := st.Sidebar.CollapsedProjects[pid]; has {
						st.Sidebar.CollapsedProjects[pid] = nextCollapsed
					}
				}
			})
			m.saveUIPrefs()
			m.notifyDrawer()
		})

		plusBtn := ui.ButtonBase().Key("d-proj-plus:"+projCopy.Key).
			Style(
				style.Width(34),
				style.Height(34),
				style.Radius(8),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
				style.Hover(style.Background(p.WellBg)),
				style.Pressed(style.Background(p.WellBg)),
			).
			Label("在 " + projCopy.Label + " 中新建会话")
		plusBtn.Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Muted))
			}
		})
		plusBtn.OnClick(func() {
			m.triggerHaptic()
			target := projCopy
			m.openNewSessionSheet(&target)
		})
	})
}

func (m *MobileApp) renderDrawerProjectDisclosure(p theme.Palette, row drawerRow) {
	if row.Project == nil {
		return
	}
	projKey := row.Project.Key
	showCollapse := row.ShowCollapse
	label := fmt.Sprintf("展开更多 (%d)", row.HiddenCount)
	iconName := "chevron-down"
	if showCollapse {
		label = "收起会话"
		iconName = "chevron-up"
	}
	btn := ui.ButtonBase().Key(row.Key).
		Style(
			style.Width(style.Fill),
			style.Height(34),
			style.Padding(0, 14),
			style.Gap(5),
			style.Radius(8),
			style.Align(style.Center),
			style.Justify(style.Start),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		).
		Label(label)
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
		}
		ui.Text(label).Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true))
	})
	btn.OnClick(func() {
		m.triggerHaptic()
		if m.drawerExpandedProjects == nil {
			m.drawerExpandedProjects = make(map[string]bool)
		}
		if showCollapse {
			delete(m.drawerExpandedProjects, projKey)
		} else {
			m.drawerExpandedProjects[projKey] = true
		}
		m.drawerExpRev++
		m.notifyDrawer()
	})
}

func (m *MobileApp) renderDrawerBotsHeader(p theme.Palette, label string, expanded bool) {
	btn := ui.ButtonBase().Key("d-bots-toggle").
		Style(
			style.Width(style.Fill),
			style.Height(40),
			style.Padding(0, 8),
			style.Gap(6),
			style.Margin(6, 0, 0, 0),
			style.Radius(9),
			style.Align(style.Center),
			style.Justify(style.Start),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(p.CardHover)),
			style.Pressed(style.Background(p.CardHover)),
		).
		Label(label)
	btn.Children(func() {
		chev := "chevron-right"
		if expanded {
			chev = "chevron-down"
		}
		if ic := theme.Icon(chev); ic != nil {
			ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Subtle))
		}
		if ic := theme.Icon("bot"); ic != nil {
			ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Violet))
		}
		ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
	})
	btn.OnClick(func() {
		m.triggerHaptic()
		m.store.Update(func(st *state.State) {
			st.Sidebar.BotsCollapsed = !st.Sidebar.BotsCollapsed
		})
		m.saveUIPrefs()
		m.notifyDrawer()
	})
}

func (m *MobileApp) renderDrawerSessionRow(
	p theme.Palette,
	row drawerRow,
	indented, pinned bool,
) {
	sess := row.Session
	sessKey := row.SessKey
	active := row.IsActive
	isUnread := row.IsUnread
	title := row.DisplayTitle
	relTime := row.RelTime
	agentKind := row.AgentKind

	padLeft := float32(10)
	if indented {
		padLeft = 16
	}

	attrs := []style.Attr{
		style.Width(style.Fill),
		style.MinHeight(44),
		style.Padding(7, 10, 7, padLeft),
		style.Gap(9),
		style.Radius(10),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
	}
	switch {
	case active:
		attrs = append(attrs,
			style.Background(p.CardActive),
			style.BorderColor(p.BorderStrong),
		)
	case sess.Status == "running":
		attrs = append(attrs,
			style.Background(p.BlueSoft),
			style.BorderColor(p.Blue.Alpha(0.28)),
			style.Hover(style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.7))),
			style.Pressed(style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.7))),
		)
	default:
		attrs = append(attrs,
			style.BorderColor(style.Transparent),
			style.Hover(style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.7))),
			style.Pressed(style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.7))),
		)
	}

	btn := ui.ButtonBase().Key("d-sess-btn:" + sessKey).
		Style(attrs...).
		Label(title)

	btn.Children(func() {
		if active {
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(9), style.Width(3), style.Height(26), style.Background(p.Orange), style.Radius(0, 3, 3, 0))
		}

		if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(17), style.Height(17), style.Radius(4), style.NoShrink(true))
		} else if ic := theme.Icon("chat"); ic != nil {
			ui.Icon(ic).Style(style.FontSize(15), style.TextColor(p.Muted), style.NoShrink(true))
		}

		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			titleAttrs := []style.Attr{
				style.FontSize(13.5),
				style.TextColor(p.Ink),
				style.SingleLine(true),
				style.Ellipsis("…"),
			}
			if active {
				titleAttrs = append(titleAttrs, style.FontWeight(650))
			}
			ui.Text(title).Style(titleAttrs...)
			if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
				ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
					if ic := theme.Icon("git-branch"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(10), style.TextColor(p.Subtle), style.NoShrink(true))
					}
					ui.Text(br).Style(style.FontSize(10), style.Font("monospace"), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
				})
			}
		})

		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			switch sess.Status {
			case "running":
				renderMobileRunningEqualizer(p)
			case "waiting_approval":
				theme.StatusDot(p.Amber, 7.5)
			case "error":
				theme.StatusDot(p.Red, 7.5)
			default:
				if isUnread {
					theme.StatusDot(p.Blue, 7.5)
				}
			}
			if pinned {
				if ic := theme.Icon("pin"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(10.5), style.TextColor(p.Orange))
				}
			}
			if relTime != "" {
				ui.Text(relTime).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
			}
		})
	})

	btn.OnClick(func() {
		m.triggerHaptic()
		m.selectSession(sess.AgentID, sess.ID)
		m.notifyDrawer()
	})
}

func renderMobileProjectIcon(p theme.Palette, ap api.ProjectAppearance, tint style.Color, expanded bool) {
	if bmp := theme.ProjectArtBitmap(ap.Icon); bmp != nil {
		ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.NoShrink(true))
		return
	}
	col := p.Muted
	if tint.A > 0 {
		col = tint
	}
	if ap.Icon != "" {
		if ic := theme.ProjectIconSVG(ap.Icon); ic != nil {
			ui.Icon(ic).Style(style.FontSize(16), style.TextColor(col), style.NoShrink(true))
			return
		}
	}
	name := "folder"
	if expanded {
		name = "folder-open"
	}
	if ic := theme.Icon(name); ic != nil {
		ui.Icon(ic).Style(style.FontSize(16), style.TextColor(col), style.NoShrink(true))
	}
}

// renderMobileRunningEqualizer draws the 3-bar animated blue equalizer for running sessions
// directly on GPU via ui.Box.Draw + AnimationFrameRate(5) so running sessions never trigger full tree rebuilds.
func renderMobileRunningEqualizer(p theme.Palette) {
	col := p.Blue
	ui.Box().
		Style(style.Width(11.2), style.Height(13), style.NoShrink(true)).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			now := painter.Now()
			phase := int((now.UnixMilli() / 220) % 4)
			heights := [4][3]float32{
				{5, 12, 7},
				{11, 6, 12},
				{7, 12, 5},
				{12, 7, 10},
			}
			h := heights[phase]
			const barW float32 = 2.4
			const gap float32 = 2.0
			for i, barH := range h {
				x := r.X + float32(i)*(barW+gap)
				y := r.Y + r.H - barH
				painter.Fill(ui.Rect{X: x, Y: y, W: barW, H: barH}, col, 1.2)
			}
			painter.AnimationFrameRate(5)
		})
}

func buildMobileProjectGroups(
	st *state.State,
	sessions []api.Session,
	agents map[string]api.Agent,
	search string,
) []mobileProjectGroup {
	groups := make(map[string]*mobileProjectGroup)
	byProjectID := make(map[string]string)
	byWorkspace := make(map[string]string)

	for _, pr := range st.Projects {
		if isManagedNoosphereWS(pr.Workspace) {
			continue
		}
		key := mobileProjectKey(pr.ID, pr.ProjectID, pr.SourceID, pr.ConnectionID, pr.AgentID, pr.Workspace, agents)
		label := strings.TrimSpace(pr.ProjectName)
		if label == "" {
			label = mobileWorkspaceBase(pr.Workspace)
		}
		if label == "" {
			label = "未标记项目"
		}
		g := &mobileProjectGroup{
			Key:             key,
			CatalogID:       pr.ID,
			ProjectID:       pr.ProjectID,
			SourceID:        pr.SourceID,
			ConnectionID:    pr.ConnectionID,
			AgentID:         pr.AgentID,
			Label:           label,
			Workspace:       pr.Workspace,
			LatestUpdatedAt: pr.UpdatedAt,
			Pinned:          st.PinnedProjects[key] || st.PinnedProjects[pr.ID] || st.PinnedProjects[pr.ProjectID],
		}
		groups[key] = g
		if pr.ID != "" {
			byProjectID[pr.ID] = key
		}
		if pr.ProjectID != "" && pr.ProjectID != "__no_project__" {
			byProjectID[pr.ProjectID] = key
		}
		if ws := normalizeWS(pr.Workspace); ws != "" && pr.ProjectID != "__no_project__" {
			byWorkspace[ws] = key
		}
	}

	for _, sess := range sessions {
		ws := sess.WorktreeRootWorkspace
		if ws == "" {
			ws = sess.Workspace
		}
		if isManagedNoosphereWS(ws) {
			continue
		}
		targetKey := ""
		if pid := strings.TrimSpace(sess.ProjectID); pid != "" && pid != "__no_project__" {
			if k, ok := byProjectID[pid]; ok {
				targetKey = k
			}
		}
		if targetKey == "" {
			if nws := normalizeWS(ws); nws != "" {
				if k, ok := byWorkspace[nws]; ok {
					targetKey = k
				}
			}
		}
		if targetKey == "" {
			targetKey = mobileProjectKey("", sess.ProjectID, sess.SourceID, sess.ConnectionID, sess.AgentID, ws, agents)
		}
		g, ok := groups[targetKey]
		if !ok {
			label := strings.TrimSpace(sess.ProjectName)
			if label == "" {
				label = mobileWorkspaceBase(ws)
			}
			if label == "" {
				label = "未标记项目"
			}
			g = &mobileProjectGroup{
				Key:             targetKey,
				ProjectID:       sess.ProjectID,
				SourceID:        sess.SourceID,
				ConnectionID:    sess.ConnectionID,
				AgentID:         sess.AgentID,
				Label:           label,
				Workspace:       ws,
				LatestUpdatedAt: st.SessionActivityTime(sess),
				Pinned:          st.PinnedProjects[targetKey] || st.PinnedProjects[sess.ProjectID],
			}
			groups[targetKey] = g
			if sess.ProjectID != "" && sess.ProjectID != "__no_project__" {
				byProjectID[sess.ProjectID] = targetKey
			}
			if nws := normalizeWS(ws); nws != "" {
				byWorkspace[nws] = targetKey
			}
		}
		g.Sessions = append(g.Sessions, sess)
		if sessAt := st.SessionActivityTime(sess); state.CompareSessionTime(sessAt, g.LatestUpdatedAt) > 0 {
			g.LatestUpdatedAt = sessAt
		}
	}

	orderIdx := make(map[string]int, len(st.ProjectOrder))
	for i, k := range st.ProjectOrder {
		orderIdx[k] = i
	}
	orderOf := func(g mobileProjectGroup) (int, bool) {
		for _, k := range []string{g.Key, g.CatalogID, g.ProjectID} {
			if k != "" {
				if idx, ok := orderIdx[k]; ok {
					return idx, true
				}
			}
		}
		return 0, false
	}

	out := make([]mobileProjectGroup, 0, len(groups))
	for _, g := range groups {
		if search != "" && len(g.Sessions) == 0 && !strings.Contains(strings.ToLower(g.Label), search) {
			continue
		}
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		oi, hasI := orderOf(out[i])
		oj, hasJ := orderOf(out[j])
		if hasI != hasJ {
			return hasI
		}
		if hasI && oi != oj {
			return oi < oj
		}
		if cmp := state.CompareSessionTime(out[i].LatestUpdatedAt, out[j].LatestUpdatedAt); cmp != 0 {
			return cmp > 0
		}
		li := strings.ToLower(out[i].Label)
		lj := strings.ToLower(out[j].Label)
		if li != lj {
			return li < lj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func mobileProjectKey(catalogID, projectID, sourceID, connID, agentID, ws string, agents map[string]api.Agent) string {
	src := strings.TrimSpace(sourceID)
	if src == "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.SourceID) != "" {
			src = strings.TrimSpace(ag.SourceID)
		}
	}
	if src == "" {
		src = strings.TrimSpace(connID)
	}
	if src == "" {
		if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.ConnectionID) != "" {
			src = strings.TrimSpace(ag.ConnectionID)
		}
	}
	if src == "" {
		src = firstNonEmpty(agentID, "unknown-source")
	}
	if pid := strings.TrimSpace(projectID); pid != "" {
		return "project:" + src + "\x00" + pid
	}
	if nws := normalizeWS(ws); nws != "" {
		conn := strings.TrimSpace(connID)
		if conn == "" {
			if ag, ok := agents[agentID]; ok && ag.ConnectionID != "" {
				conn = ag.ConnectionID
			} else {
				conn = "local"
			}
		}
		return "workspace:connection:" + conn + "\x00" + nws
	}
	if cid := strings.TrimSpace(catalogID); cid != "" {
		return cid
	}
	return "unmarked:" + src
}

func lookupMobileProjectAppearance(appearances map[string]api.ProjectAppearance, g *mobileProjectGroup) api.ProjectAppearance {
	if g == nil || len(appearances) == 0 {
		return api.ProjectAppearance{}
	}
	for _, k := range []string{g.Key, g.CatalogID, g.ProjectID, g.Workspace} {
		if k != "" {
			if ap, ok := appearances[k]; ok {
				return ap
			}
		}
	}
	if g.ProjectID != "" {
		suffix := "\x00" + g.ProjectID
		for k, ap := range appearances {
			if strings.HasSuffix(k, suffix) {
				return ap
			}
		}
	}
	return api.ProjectAppearance{}
}

func isMobileBotSession(sess api.Session, agents map[string]api.Agent) bool {
	nk := strings.ToLower(strings.TrimSpace(sess.NativeKind))
	if nk == "bot" || nk == "bot_group" || strings.HasPrefix(nk, "bot-") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sess.ProjectID)), "bot:") {
		return true
	}
	for _, tag := range sess.Tags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t == "bot" || strings.HasPrefix(t, "bot:") {
			return true
		}
	}
	if ag, ok := agents[sess.AgentID]; ok {
		ak := strings.ToLower(strings.TrimSpace(ag.Kind))
		if ak == "bot" || strings.HasPrefix(ak, "bot-") {
			return true
		}
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(sess.AgentID)), "bot:")
}

func isManagedNoosphereWS(ws string) bool {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ws), `\`, "/"))
	return strings.Contains(norm, "/noosphere-realms/") || strings.HasSuffix(norm, "/noosphere-realms")
}

func normalizeWS(ws string) string {
	s := strings.TrimSpace(ws)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, `\`, "/")
	s = strings.TrimRight(s, "/")
	return strings.ToLower(s)
}

func mobileWorkspaceBase(ws string) string {
	s := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), `\`, "/"), "/")
	if s == "" {
		return ""
	}
	b := path.Base(s)
	if b == "." || b == "/" {
		return s
	}
	return b
}

func mobileDisplaySessionTitle(sess api.Session) string {
	t := strings.TrimSpace(sess.Title)
	switch strings.ToLower(t) {
	case "", "untitled", "untitled session", "astrorder 远程会话", "未命名", "未命名会话", "new session", "新会话":
		if strings.Contains(strings.ToLower(sess.AgentID), "hermes") {
			return "未命名会话"
		}
		if base := mobileWorkspaceBase(sess.Workspace); base != "" {
			return base
		}
		return "未命名会话"
	default:
		return t
	}
}

func mobileRelativeTime(iso string, now time.Time) string {
	s := strings.TrimSpace(iso)
	if s == "" {
		return ""
	}
	ts, ok := state.ParseSessionTime(s)
	if !ok {
		if len(s) >= 10 && !strings.HasPrefix(s, "1970-") {
			return s[5:10]
		}
		return ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	diff := now.Sub(ts)
	if diff < 0 {
		return ts.Format("01-02")
	}
	switch {
	case diff < time.Minute:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d分钟前", int(diff/time.Minute))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d小时前", int(diff/time.Hour))
	case diff < 48*time.Hour:
		return "昨天"
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%d天前", int(diff/(24*time.Hour)))
	case ts.Year() == now.Year():
		return ts.Format("01-02")
	default:
		return ts.Format("2006-01-02")
	}
}
