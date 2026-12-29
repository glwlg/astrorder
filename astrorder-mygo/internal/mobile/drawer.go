package mobile

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"time"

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
func (m *MobileApp) renderSessionDrawer(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	drawerW := m.drawerWidthFor(snap)
	peeking := !m.drawerOpen && m.edgeDragOffset.X > 4
	if !m.drawerOpen && !peeking {
		return
	}

	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	topPad := max(snap.SafeTop, 12)
	botPad := max(snap.SafeBottom, 12)
	leftPad := max(snap.SafeLeft, 0)

	dsnap, rows := m.getCachedDrawerData(now)

	m.mu.RLock()
	activeURL := m.cfg.ActiveURL
	routeKind := m.routeKind
	m.mu.RUnlock()

	shadow := ui.RGBA(15, 17, 21, 0.22)
	if p.Dark {
		shadow = ui.RGBA(0, 0, 0, 0.50)
	}

	ui.Overlay(c, func() {
		if peeking {
			frac := min(1, max(0, m.edgeDragOffset.X/drawerW))
			ui.Box(c.Key("mobile-drawer-peek-scrim")).
				Absolute().
				Top(0).Left(0).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, 0.42*frac)).
				PassThrough()

			ui.Column(c.Key("mobile-drawer-peek-panel")).
				Absolute().
				Top(0).Left(m.edgeDragOffset.X - drawerW).Bottom(0).
				Width(drawerW).
				Background(p.SidebarBg).
				BorderWidth(0, 1, 0, 0).
				BorderColor(p.BorderStrong).
				Shadow(4, 0, 12, -2, shadow).
				PassThrough().
				Children(func() {
					m.renderDrawerPanelBody(c, p, snap, dsnap, rows, now, topPad, botPad, leftPad, activeURL, routeKind)
				})
			return
		}

		// Full-screen interactive scrim backdrop; tapping outside panel dismisses drawer.
		scrim := ui.Box(c.Key("mobile-drawer-scrim")).
			Absolute().
			Top(0).Left(0).Right(0).Bottom(0).
			Background(p.OverlayBackdrop)
		if scrim.Clicked() || scrim.OverlayShortcut(0, ui.KeyEscape) {
			m.triggerHaptic()
			m.CloseDrawer()
			return
		}

		// Left Braun ET66 slide-in drawer chassis (swipe left to close smoothly!)
		bounds := ui.Rect{X: -drawerW, W: drawerW}
		panel := ui.Column(c.Key("mobile-drawer-panel")).
			Absolute().
			Top(0).Left(0).Bottom(0).
			Width(drawerW).
			Background(p.SidebarBg).
			BorderWidth(0, 1, 0, 0).
			BorderColor(p.BorderStrong).
			Shadow(4, 0, 12, -2, shadow).
			Label("会话抽屉")
		panel.Draggable(&m.drawerPanelOffset, ui.DraggableOptions{
			Axis:   ui.Horizontal,
			Bounds: &bounds,
			Rigid:  true,
			Snap:   ui.Nearest(ui.Point{}, ui.Point{X: -drawerW}),
		})
		panel.Children(func() {
			m.renderDrawerPanelBody(c, p, snap, dsnap, rows, now, topPad, botPad, leftPad, activeURL, routeKind)
		})

		// Only read DragOffset() when actually dragging or mid-settle so stationary
		// vertical scrolling inside the drawer never triggers forced DragOffset rebuilds.
		if panel.Dragging() || m.drawerPanelOffset.X != 0 {
			shownX := panel.DragOffset().X
			frac := max(0, min(1, 1+shownX/drawerW))
			scrim.Background(ui.RGBA(0, 0, 0, 0.42*frac))
			if !panel.Dragging() && m.drawerPanelOffset.X <= -drawerW+1 {
				m.triggerHaptic()
				m.CloseDrawer()
			}
		}
	})
}

func (m *MobileApp) renderDrawerPanelBody(
	c *ui.Context,
	p theme.Palette,
	snap *mobileSnap,
	dsnap *drawerSnapshot,
	rows []drawerRow,
	now time.Time,
	topPad, botPad, leftPad float32,
	activeURL, routeKind string,
) {
				// 1. Drawer top brand bar + New Session + Close
				ui.Row(c.Key("mobile-drawer-header")).
					FillWidth().
					Padding(topPad, 10, 10, leftPad+14).
					Gap(8).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Shrink(0).
					Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
							if bmp := theme.BrandLogo(p.Dark); bmp != nil {
								ui.Image(c, bmp).Size(24, 24).Fit(ui.Contain).Radius(6).Shrink(0)
							}
							ui.Text(c, "星序会话").
								FontSize(16).
								FontWeight(700).
								TextColor(p.Ink).
								SingleLine()
						})

						// "+ 新建会话" quick pill
						newBtn := ui.ButtonBase(c.Key("mobile-drawer-new-session")).
							Height(34).
							Padding(0, 10).
							Gap(5).
							Radius(9).
							Background(p.CardBg).
							Border(1, p.BorderStrong).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("新建会话").
							Shrink(0)
						if newBtn.Pressed() || newBtn.Hovered() {
							newBtn.Background(p.CardHover)
						}
						newBtn.Children(func() {
							if ic := theme.Icon("plus"); ic != nil {
								ui.Icon(c, ic).FontSize(13.5).TextColor(p.Orange)
							}
							ui.Text(c, "新建").FontSize(12.5).FontWeight(600).TextColor(p.Ink).SingleLine()
						})
						if newBtn.Clicked() {
							m.triggerHaptic()
							m.openNewSessionSheet(nil)
						}

						closeBtn := ui.ButtonBase(c.Key("mobile-drawer-close")).
							Size(34, 34).
							Radius(9).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关闭会话抽屉").
							Shrink(0)
						if closeBtn.Pressed() || closeBtn.Hovered() {
							closeBtn.Background(p.CardHover)
						}
						closeBtn.Children(func() {
							if ic := theme.Icon("x"); ic != nil {
								ui.Icon(c, ic).FontSize(16).TextColor(p.Muted)
							}
						})
						if closeBtn.Clicked() {
							m.triggerHaptic()
							m.CloseDrawer()
						}
					})

				// 2. Search input well
				ui.Box(c.Key("mobile-drawer-search-wrap")).
					FillWidth().
					Padding(0, 12, 10, leftPad+12).
					BorderWidth(0, 0, 1, 0).
					BorderColor(p.Border).
					Shrink(0).
					Children(func() {
						well := ui.Row(c).
							FillWidth().
							Height(38).
							Padding(0, 10).
							Gap(7).
							Radius(10).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Role(ui.RoleSearch)
						if !p.Dark {
							well.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.05))
						}
						well.Children(func() {
							if ic := theme.Icon("search"); ic != nil {
								ui.Icon(c, ic).FontSize(15).TextColor(p.Subtle).Shrink(0)
							}
							ui.TextInputBase(c.Key("mobile-drawer-search-input"), &m.drawerSearch).
								Grow(1).
								MinWidth(0).
								Placeholder("搜索会话或项目…").
								Label("搜索会话").
								Search().
								FontSize(13.5).
								TextColor(p.Ink).
								PlaceholderColor(p.Subtle)
							if m.drawerSearch != "" {
								clr := ui.ButtonBase(c.Key("mobile-drawer-search-clear")).
									Size(24, 24).
									Radius(12).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Label("清空搜索").
									Shrink(0)
								if clr.Pressed() || clr.Hovered() {
									clr.Background(p.WellBg)
								}
								clr.Children(func() {
									if ic := theme.Icon("x"); ic != nil {
										ui.Icon(c, ic).FontSize(12).TextColor(p.Muted)
									}
								})
								if clr.Clicked() {
									m.drawerSearch = ""
								}
							}
						})
					})

				// 3. Scrollable Pinned + Project Groups + Bots list
				m.drawerListState.Key = func(i int) any { return rows[i].Key }
				ui.List(c.Key("mobile-drawer-list"), &m.drawerListState, len(rows), func(i int) {
					row := rows[i]
					switch row.Kind {
					case dRowPinnedHeader:
						m.renderDrawerSectionHeader(c, p, "pin", row.Label, row.Count)
					case dRowPinnedSession:
						m.renderDrawerSessionRow(c, p, row, now, false, true)
					case dRowPinnedDisclosure:
						m.renderDrawerPinnedDisclosure(c, p, row)
					case dRowProjectHeader:
						m.renderDrawerProjectHeader(c, p, row.Project, row.Expanded)
					case dRowProjectSession:
						m.renderDrawerSessionRow(c, p, row, now, true, false)
					case dRowProjectDisclosure:
						m.renderDrawerProjectDisclosure(c, p, row)
					case dRowBotsHeader:
						m.renderDrawerBotsHeader(c, p, row.Label, row.Expanded)
					case dRowBotSession:
						m.renderDrawerSessionRow(c, p, row, now, true, false)
					case dRowEmpty:
						ui.Column(c).
							FillWidth().
							Padding(28, 12).
							AlignItems(ui.Center).
							Gap(8).
							Children(func() {
								if ic := theme.Icon("chat"); ic != nil {
									ui.Icon(c, ic).FontSize(20).TextColor(p.Subtle)
								}
								ui.Text(c, row.Label).FontSize(13).TextColor(p.Muted)
							})
					}
				}).Grow(1).FillWidth().MinHeight(0).Padding(6, 10, 12, leftPad+10).Gap(3).Label("会话项目列表")

				// 4. Bottom connection / smart route status pill (tap to open Server Setup)
				ui.Box(c.Key("mobile-drawer-footer")).
					FillWidth().
					Padding(8, 12, botPad, leftPad+12).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Background(p.SidebarBg).
					Shrink(0).
					Children(func() {
						dotCol := p.Red
						statusText := routeKindDisplayLabel(routeKind) + " · 离线"
						if snap.Connected {
							dotCol = p.Emerald
							statusText = routeKindDisplayLabel(routeKind) + " · 已连接"
						}
						hostText := serverHostLabel(activeURL)

						pill := ui.ButtonBase(c.Key("mobile-drawer-route-pill")).
							FillWidth().
							MinHeight(46).
							Padding(8, 12).
							Gap(10).
							Radius(12).
							Background(p.CardBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label(statusText + " " + hostText)
						if pill.Pressed() || pill.Hovered() {
							pill.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						pill.Children(func() {
							theme.StatusDot(c, dotCol, 8)
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, statusText).
									FontSize(12.5).
									FontWeight(650).
									TextColor(p.Ink).
									SingleLine()
								ui.Text(c, hostText).
									FontSize(11).
									TextColor(p.Muted).
									SingleLine().
									Ellipsis("…")
							})
							if ic := theme.Icon("chevron-right"); ic != nil {
								ui.Icon(c, ic).FontSize(14).TextColor(p.Subtle).Shrink(0)
							}
						})
						if pill.Clicked() {
							m.triggerHaptic()
							m.CloseDrawer()
							m.OpenSetup()
						}
					})
}

func (m *MobileApp) getCachedDrawerData(now time.Time) (*drawerSnapshot, []drawerRow) {
	ver := m.store.Version()
	minBucket := now.Unix() / 60
	search := strings.TrimSpace(m.drawerSearch)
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
	search := strings.ToLower(strings.TrimSpace(m.drawerSearch))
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

func (m *MobileApp) renderDrawerSectionHeader(c *ui.Context, p theme.Palette, iconName, label string, count int) {
	ui.Row(c).
		FillWidth().
		Padding(8, 6, 4, 6).
		Gap(5).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				if ic := theme.Icon(iconName); ic != nil {
					ui.Icon(c, ic).FontSize(12).TextColor(p.Orange)
				}
				ui.Text(c, label).FontSize(11.5).FontWeight(650).TextColor(p.Muted).SingleLine()
			})
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11).TextColor(p.Subtle).SingleLine()
		})
}

func (m *MobileApp) renderDrawerPinnedDisclosure(c *ui.Context, p theme.Palette, row drawerRow) {
	label := fmt.Sprintf("展开全部置顶 (%d)", row.HiddenCount)
	iconName := "chevron-down"
	if row.ShowCollapse {
		label = "收起置顶"
		iconName = "chevron-up"
	}
	btn := ui.ButtonBase(c.Key(row.Key)).
		FillWidth().
		Height(34).
		Padding(0, 12).
		Gap(6).
		Radius(9).
		Background(p.WellBg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
		}
		ui.Text(c, label).FontSize(12).FontWeight(550).TextColor(p.Muted).SingleLine()
	})
	if btn.Clicked() {
		m.triggerHaptic()
		m.pinnedExpanded = !m.pinnedExpanded
		m.drawerExpRev++
		m.Invalidate()
	}
}

func (m *MobileApp) renderDrawerProjectHeader(c *ui.Context, p theme.Palette, proj *mobileProjectGroup, expanded bool) {
	if proj == nil {
		return
	}
	ap := proj.Appearance
	tint := theme.ProjectTintColor(ap.Color, p.Dark)

	outer := ui.Row(c.Key("d-proj-row:"+proj.Key)).
		FillWidth().
		MinHeight(44).
		Padding(0, 6, 0, 8).
		Gap(4).
		MarginTop(4).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		AlignItems(ui.Center)
	if outer.Hovered() {
		outer.Background(p.CardHover).Border(1, p.BorderStrong)
	}

	outer.Children(func() {
		if tint.A > 0 {
			ui.Box(c).
				Absolute().
				Left(0).Top(9).
				Width(3).Height(26).
				Radius(0, 2, 2, 0).
				Background(tint)
		}

		toggleBtn := ui.ButtonBase(c.Key("d-proj-toggle:"+proj.Key)).
			Grow(1).
			MinWidth(0).
			MinHeight(42).
			Gap(7).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(proj.Label)

		toggleBtn.Children(func() {
			chev := "chevron-right"
			if expanded {
				chev = "chevron-down"
			}
			if ic := theme.Icon(chev); ic != nil {
				ui.Icon(c, ic).FontSize(14).TextColor(p.Subtle).Shrink(0)
			}

			renderMobileProjectIcon(c, p, ap, tint, expanded)

			ui.Text(c, proj.Label).
				FontSize(13.5).
				FontWeight(650).
				TextColor(p.Ink).
				SingleLine().
				Ellipsis("…").
				Grow(1).
				MinWidth(0)

			ui.Box(c).
				Padding(2, 6).
				Radius(99).
				Background(p.WellBg).
				Shrink(0).
				Children(func() {
					ui.Text(c, fmt.Sprintf("%d", len(proj.Sessions))).
						FontSize(11).
						FontWeight(600).
						TextColor(p.Muted).
						SingleLine()
				})

			if proj.Pinned {
				if ic := theme.Icon("pin"); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(p.Orange).Shrink(0)
				}
			}
		})

		if toggleBtn.Clicked() {
			m.triggerHaptic()
			projKey := proj.Key
			catID := proj.CatalogID
			pid := proj.ProjectID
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
		}

		plusBtn := ui.ButtonBase(c.Key("d-proj-plus:"+proj.Key)).
			Size(34, 34).
			Radius(8).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			Label("在 " + proj.Label + " 中新建会话").
			Shrink(0)
		if plusBtn.Pressed() || plusBtn.Hovered() {
			plusBtn.Background(p.WellBg)
		}
		plusBtn.Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(c, ic).FontSize(15).TextColor(p.Muted)
			}
		})
		if plusBtn.Clicked() {
			m.triggerHaptic()
			m.openNewSessionSheet(proj)
		}
	})
}

func (m *MobileApp) renderDrawerProjectDisclosure(c *ui.Context, p theme.Palette, row drawerRow) {
	if row.Project == nil {
		return
	}
	label := fmt.Sprintf("展开更多 (%d)", row.HiddenCount)
	iconName := "chevron-down"
	if row.ShowCollapse {
		label = "收起会话"
		iconName = "chevron-up"
	}
	btn := ui.ButtonBase(c.Key(row.Key)).
		FillWidth().
		Height(34).
		Padding(0, 14).
		Gap(5).
		Radius(8).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
		}
		ui.Text(c, label).FontSize(12).TextColor(p.Muted).SingleLine()
	})
	if btn.Clicked() {
		m.triggerHaptic()
		if m.drawerExpandedProjects == nil {
			m.drawerExpandedProjects = make(map[string]bool)
		}
		if row.ShowCollapse {
			delete(m.drawerExpandedProjects, row.Project.Key)
		} else {
			m.drawerExpandedProjects[row.Project.Key] = true
		}
		m.drawerExpRev++
		m.Invalidate()
	}
}

func (m *MobileApp) renderDrawerBotsHeader(c *ui.Context, p theme.Palette, label string, expanded bool) {
	btn := ui.ButtonBase(c.Key("d-bots-toggle")).
		FillWidth().
		Height(40).
		Padding(0, 8).
		Gap(6).
		MarginTop(6).
		Radius(9).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		chev := "chevron-right"
		if expanded {
			chev = "chevron-down"
		}
		if ic := theme.Icon(chev); ic != nil {
			ui.Icon(c, ic).FontSize(13).TextColor(p.Subtle)
		}
		if ic := theme.Icon("bot"); ic != nil {
			ui.Icon(c, ic).FontSize(15).TextColor(p.Violet)
		}
		ui.Text(c, label).FontSize(12.5).FontWeight(600).TextColor(p.Muted).SingleLine()
	})
	if btn.Clicked() {
		m.triggerHaptic()
		m.store.Update(func(st *state.State) {
			st.Sidebar.BotsCollapsed = !st.Sidebar.BotsCollapsed
		})
		m.saveUIPrefs()
	}
}

func (m *MobileApp) renderDrawerSessionRow(
	c *ui.Context,
	p theme.Palette,
	row drawerRow,
	now time.Time,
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

	btn := ui.ButtonBase(c.Key("d-sess-btn:"+sessKey)).
		FillWidth().
		MinHeight(44).
		Padding(7, 10, 7, padLeft).
		Gap(9).
		Radius(10).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(title)

	if active {
		btn.Background(p.CardActive).Border(1, p.BorderStrong)
	} else if btn.Pressed() || btn.Hovered() {
		btn.Background(p.CardHover).Border(1, p.Border.Alpha(0.7))
	} else if sess.Status == "running" {
		btn.Background(p.BlueSoft).Border(1, p.Blue.Alpha(0.28))
	} else {
		btn.Border(1, ui.Transparent)
	}

	btn.Children(func() {
		if active {
			ui.Box(c).
				Absolute().
				Left(0).Top(9).
				Width(3).Height(26).
				Radius(0, 3, 3, 0).
				Background(p.Orange)
		}

		if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
			ui.Image(c, bmp).Size(17, 17).Fit(ui.Contain).Radius(4).Shrink(0)
		} else if ic := theme.Icon("chat"); ic != nil {
			ui.Icon(c, ic).FontSize(15).TextColor(p.Muted).Shrink(0)
		}

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			txt := ui.Text(c, title).
				FontSize(13.5).
				TextColor(p.Ink).
				SingleLine().
				Ellipsis("…")
			if active {
				txt.FontWeight(650)
			}
			if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
				ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
					if ic := theme.Icon("git-branch"); ic != nil {
						ui.Icon(c, ic).FontSize(10).TextColor(p.Subtle).Shrink(0)
					}
					ui.Text(c, br).FontSize(10).Font("monospace").TextColor(p.Subtle).SingleLine().Ellipsis("…")
				})
			}
		})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
			switch sess.Status {
			case "running":
				renderMobileRunningEqualizer(c, p, now)
			case "waiting_approval":
				theme.StatusDot(c, p.Amber, 7.5)
			case "error":
				theme.StatusDot(c, p.Red, 7.5)
			default:
				if isUnread {
					theme.StatusDot(c, p.Blue, 7.5)
				}
			}
			if pinned {
				if ic := theme.Icon("pin"); ic != nil {
					ui.Icon(c, ic).FontSize(10.5).TextColor(p.Orange)
				}
			}
			if relTime != "" {
				ui.Text(c, relTime).FontSize(10.5).TextColor(p.Subtle).SingleLine()
			}
		})
	})

	if btn.Clicked() {
		m.triggerHaptic()
		m.selectSession(sess.AgentID, sess.ID)
	}
}

func renderMobileProjectIcon(c *ui.Context, p theme.Palette, ap api.ProjectAppearance, tint ui.Color, expanded bool) {
	if bmp := theme.ProjectArtBitmap(ap.Icon); bmp != nil {
		ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Shrink(0)
		return
	}
	col := p.Muted
	if tint.A > 0 {
		col = tint
	}
	if ap.Icon != "" {
		if ic := theme.ProjectIconSVG(ap.Icon); ic != nil {
			ui.Icon(c, ic).FontSize(16).TextColor(col).Shrink(0)
			return
		}
	}
	name := "folder"
	if expanded {
		name = "folder-open"
	}
	if ic := theme.Icon(name); ic != nil {
		ui.Icon(c, ic).FontSize(16).TextColor(col).Shrink(0)
	}
}

// renderMobileRunningEqualizer draws the 3-bar animated blue equalizer for running sessions.
func renderMobileRunningEqualizer(c *ui.Context, p theme.Palette, now time.Time) {
	phase := int((now.UnixMilli() / 220) % 4)
	heights := [4][3]float32{
		{5, 12, 7},
		{11, 6, 12},
		{7, 12, 5},
		{12, 7, 10},
	}
	h := heights[phase]
	c.After(220 * time.Millisecond)

	ui.Row(c).
		Height(13).
		Gap(2).
		AlignItems(ui.End).
		Shrink(0).
		Children(func() {
			for _, barH := range h {
				ui.Box(c).
					Width(2.4).
					Height(barH).
					Radius(1.2).
					Background(p.Blue).
					Shrink(0)
			}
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
