package sidebar

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Sidebar renders the Braun ET66 collapsible session & project tree rail:
// search input + Ctrl+K badge + New Session button, Connection & Agent dropdowns,
// quick filter pills + overflow menu, pinned sessions, project tree with custom
// folder art/tint, expand-more (>5) toggle, Bot (N) section, context menus, and
// inline Braun modals for renaming and project appearance customization.
type Sidebar struct {
	store  *state.Store
	client *api.Client
	cb     Callbacks

	searchHandle ui.Handle
	searchText   string
	connFilter   string
	agentFilter  string
	listState    ui.ListState

	expandedProjects map[string]bool

	// Inline Braun Project Appearance modal state
	appearanceOpen       bool
	appearanceProjectKey string
	appearanceProjectLbl string
	appearanceIcon       string
	appearanceColor      string

	// Inline Braun Rename modal state (shared by project & session rename)
	renameOpen       bool
	renameIsProject  bool
	renameProject    *projectGroup
	renameSession    api.Session
	renameValue      string
	renameInputEpoch int

	// Footer mode toggle ("研发" / "办公" matching Sidebar.tsx)
	officeMode bool

	// Cached sidebar snapshot & flattened tree rows keyed by Store.Version() + minute bucket + expanded rev
	snapCacheValid   bool
	snapCacheVer     uint64
	snapCacheMinute  int64
	cachedSnap       sidebarSnapshot
	expandedRev      uint64
	rowsCacheValid   bool
	rowsCacheVer     uint64
	rowsCacheMinute  int64
	rowsCacheExpRev  uint64
	cachedTreeRows   []treeRow

	// Debounced hover-prefetch state (warms inactive session messages after 220ms hover)
	hoverPrefetchKey     string
	hoverPrefetchStart   time.Time
	hoverPrefetchSentKey string
}

func (s *Sidebar) snapshot(now time.Time) sidebarSnapshot {
	ver := s.store.Version()
	minBucket := now.Unix() / 60
	if s.snapCacheValid && s.snapCacheVer == ver && s.snapCacheMinute == minBucket {
		return s.cachedSnap
	}
	snap := captureSidebarSnapshot(s.store, now)
	s.cachedSnap = snap
	s.snapCacheVer = ver
	s.snapCacheMinute = minBucket
	s.snapCacheValid = true
	return snap
}

// NewSidebar constructs a Sidebar bound to store and client.
func NewSidebar(store *state.Store, client *api.Client, cb Callbacks) *Sidebar {
	return &Sidebar{
		store:            store,
		client:           client,
		cb:               cb,
		connFilter:       "all",
		agentFilter:      "all",
		expandedProjects: make(map[string]bool),
	}
}

// FocusSearch ensures the sidebar is expanded and focuses the session search input.
func (s *Sidebar) FocusSearch() {
	var uncollapsed bool
	s.store.Update(func(st *state.State) {
		if st.Sidebar.Collapsed {
			st.Sidebar.Collapsed = false
			uncollapsed = true
		}
	})
	if uncollapsed {
		_ = s.store.SaveUIPrefs()
	}
	s.searchHandle.Focus()
	if s.cb.OnFocusSearch != nil {
		s.cb.OnFocusSearch()
	}
}

// View renders the smoothly collapsible sidebar chassis, session tree, and inline modals.
func (s *Sidebar) View(c *ui.Context) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	snap := s.snapshot(now)
	p := theme.For(snap.Dark)

	// Keep local widget mirrors synchronized with external Store mutations.
	if s.searchText != snap.Search {
		s.searchText = snap.Search
	}
	if s.connFilter != snap.ConnectionFilter {
		s.connFilter = snap.ConnectionFilter
	}
	if s.agentFilter != snap.AgentFilter {
		s.agentFilter = snap.AgentFilter
	}

	targetW := theme.SidebarWidth
	if snap.Collapsed {
		targetW = 0
	}

	shell := ui.Box(c).
		Key("sidebar-shell").
		FillHeight().
		ClipX().
		Shrink(0)
	curW := shell.Animate("sidebar-width", targetW, 180*time.Millisecond)
	shell.Width(curW)

	if curW >= 4 {
		shell.Background(p.SidebarBg).
			BorderWidth(0, 1, 0, 0).
			BorderColor(p.Border)

		shell.Children(func() {
			ui.Column(c).
				Width(theme.SidebarWidth).
				FillHeight().
				Shrink(0).
				Children(func() {
					s.renderControlsHeader(c, p, &snap)
					s.renderTreeList(c, p, &snap, now)
					s.renderConnectionFooter(c, p, &snap)
				})
		})
	}

	// Inline Braun modals rendered via ui.DialogBase (zero layout shift).
	s.renderAppearanceModal(c, p)
	s.renderRenameModal(c, p)
}

// ViewPeekContent renders the full interactive session rail body inside a floating
// Hover-Peek overlay when the main sidebar is collapsed (matching Sidebar.tsx isPeekingDesktop).
func (s *Sidebar) ViewPeekContent(c *ui.Context) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	snap := s.snapshot(now)
	p := theme.For(snap.Dark)

	if s.searchText != snap.Search {
		s.searchText = snap.Search
	}
	if s.connFilter != snap.ConnectionFilter {
		s.connFilter = snap.ConnectionFilter
	}
	if s.agentFilter != snap.AgentFilter {
		s.agentFilter = snap.AgentFilter
	}

	ui.Column(c).
		Key("sidebar-peek-body").
		Fill().
		MinHeight(0).
		Children(func() {
			s.renderControlsHeader(c, p, &snap)
			s.renderTreeList(c, p, &snap, now)
			s.renderConnectionFooter(c, p, &snap)
		})
}

func (s *Sidebar) renderControlsHeader(c *ui.Context, p theme.Palette, snap *sidebarSnapshot) {
	ui.Column(c).
		FillWidth().
		Padding(12, 10, 10, 10).
		Gap(8).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			// Row 0: Search well + "+" New Session button
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				searchFocused := s.searchHandle.Focused(c)
				searchBorder := p.Border
				if searchFocused {
					searchBorder = p.Orange
				}
				well := ui.Row(c).
					Grow(1).
					MinWidth(0).
					Height(32).
					Padding(0, 8).
					Gap(6).
					AlignItems(ui.Center).
					Radius(8).
					Background(p.CardBg).
					Border(1, searchBorder).
					Role(ui.RoleSearch)
				if !p.Dark {
					well.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.06))
				}
				well.Children(func() {
					if ic := theme.Icon("search"); ic != nil {
						ui.Icon(c, ic).FontSize(14).TextColor(p.Subtle).Shrink(0)
					}
					in := ui.TextInputBase(c, &s.searchText).
						Bind(&s.searchHandle).
						Grow(1).
						MinWidth(0).
						Placeholder("搜索会话").
						Label("搜索会话").
						Search().
						FontSize(13).
						TextColor(p.Ink).
						PlaceholderColor(p.Subtle)
					if in.Changed() {
						q := s.searchText
						s.store.Update(func(st *state.State) {
							st.Sidebar.Search = q
						})
					}
					if s.searchText != "" {
						clr := ui.ButtonBase(c).
							Size(18, 18).
							Radius(4).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("清空搜索").
							Shrink(0)
						if clr.Hovered() {
							clr.Background(p.WellBg)
						}
						clr.Children(func() {
							if ic := theme.Icon("x"); ic != nil {
								ui.Icon(c, ic).FontSize(11).TextColor(p.Muted)
							}
						})
						if clr.Clicked() {
							s.searchText = ""
							s.store.Update(func(st *state.State) {
								st.Sidebar.Search = ""
							})
						}
					} else {
						kbdBtn := ui.ButtonBase(c.Key("sidebar-kbd-btn")).
							Height(20).
							Padding(0, 5).
							Radius(4).
							Background(p.WellBg).
							Border(1, p.Border).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("打开快速命令面板").
							Tooltip("快速跳转会话 (Ctrl+K)").
							Shrink(0)
						if kbdBtn.Hovered() {
							kbdBtn.Background(p.CardHover).Border(1, p.BorderStrong)
						}
						kbdBtn.Children(func() {
							ui.Text(c, "Ctrl+K").FontSize(9.5).Font("monospace").TextColor(p.Muted).SingleLine()
						})
						if kbdBtn.Clicked() {
							if s.cb.OnOpenQuickHUD != nil {
								s.cb.OnOpenQuickHUD()
							} else {
								s.FocusSearch()
							}
						}
					}
				})

				addBtn := ui.ButtonBase(c.Key("sidebar-new-session-btn")).
					Size(32, 32).
					Radius(8).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Background(p.CardBg).
					Border(1, p.Border).
					Cursor(ui.CursorPointer).
					Label("新建会话").
					Tooltip("新建会话").
					Shrink(0)
				if addBtn.Hovered() {
					addBtn.Background(p.CardHover).Border(1, p.BorderStrong)
				}
				addBtn.Children(func() {
					if ic := theme.Icon("plus"); ic != nil {
						ui.Icon(c, ic).FontSize(15).TextColor(p.Ink)
					}
				})
				if addBtn.Clicked() {
					s.triggerNewSession("")
				}
			})

			// Row 1: Connection filter dropdown + Agent filter dropdown
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				s.renderConnectionDropdown(c, p, snap.ConnectionOptions)
				s.renderAgentDropdown(c, p, snap.AgentOptions)
			})

			// Row 2: Quick filter pills + overflow menu button
			ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
				trough := ui.Row(c).
					Grow(1).
					MinWidth(0).
					Padding(2.5).
					Gap(1).
					Radius(9).
					Background(p.WellBg).
					Border(1, p.Border).
					AlignItems(ui.Center).
					Justify(ui.SpaceBetween).
					Label("会话快速筛选")
				if !p.Dark {
					trough.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.07))
				}
				trough.Children(func() {
					pills := []struct {
						Filter state.SidebarFilter
						Label  string
					}{
						{state.FilterAll, "全部"},
						{state.FilterRunning, "运行中"},
						{state.FilterUnread, "未读"},
						{state.FilterPinned, "置顶"},
						{state.Filter24h, "24小时"},
					}
					for _, pill := range pills {
						active := snap.Filter == pill.Filter
						btn := ui.ButtonBase(c).
							Key("qf:"+string(pill.Filter)).
							Shrink(0).
							Height(24).
							Padding(0, 6).
							Radius(6).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label(pill.Label).
							Checked(active)
						if active {
							btn.Background(p.CardBg).Border(1, p.BorderStrong)
							if !p.Dark {
								btn.Shadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.08))
							}
						} else if btn.Hovered() {
							btn.Background(p.CardHover).Border(1, ui.Transparent)
						} else {
							btn.Border(1, ui.Transparent)
						}
						btn.Children(func() {
							fg := p.Muted
							if active {
								fg = p.Ink
							}
							txt := ui.Text(c, pill.Label).FontSize(10.5).TextColor(fg).SingleLine()
							if active {
								txt.FontWeight(600)
							}
						})
						if btn.Clicked() {
							f := pill.Filter
							s.store.Update(func(st *state.State) {
								st.Sidebar.Filter = f
							})
						}
					}
				})

				moreBtn := ui.ButtonBase(c).
					Size(24, 28).
					Radius(7).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("更多操作").
					Tooltip("会话列表操作").
					Shrink(0)
				if moreBtn.Hovered() {
					moreBtn.Background(p.CardHover)
				}
				moreBtn.Children(func() {
					if ic := theme.Icon("more-horizontal"); ic != nil {
						ui.Icon(c, ic).FontSize(15).TextColor(p.Muted).Rotate(90)
					}
				})
				moreBtn.PopoverMenuButton(func(m *ui.Menu) {
					if m.Item("全部标记已读").Chosen() {
						s.markAllRead()
					}
					if m.Item("刷新会话列表").Chosen() {
						s.refreshSessions()
					}
					m.Separator()
					if m.Item("折叠全部项目").Chosen() {
						keys := make([]string, 0, len(snap.Projects))
						for _, proj := range snap.Projects {
							if proj.Key != "" {
								keys = append(keys, proj.Key)
							}
						}
						s.store.SetAllProjectsCollapsed(keys, true)
					}
					if m.Item("展开全部项目").Chosen() {
						keys := make([]string, 0, len(snap.Projects))
						for _, proj := range snap.Projects {
							if proj.Key != "" {
								keys = append(keys, proj.Key)
							}
						}
						s.store.SetAllProjectsCollapsed(keys, false)
					}
				}, braunPopoverMenuButtonOptions(p))
			})
		})
}

func (s *Sidebar) renderConnectionDropdown(c *ui.Context, p theme.Palette, opts []filterOption) {
	sel := ui.SelectBase(c, &s.connFilter)
	curLabel := findOptionLabel(opts, s.connFilter)
	sel.Trigger.
		Grow(1).
		MinWidth(0).
		Height(28).
		Padding(0, 8).
		Gap(4).
		Radius(7).
		Background(p.CardBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).
		Label("按连接筛选").
		Tooltip("按连接筛选").
		Children(func() {
			ui.Text(c, curLabel).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
			}
		})
	if sel.Trigger.Hovered() {
		sel.Trigger.Background(p.CardHover).Border(1, p.BorderStrong)
	}
	sel.Popup(func(panel ui.Element) {
		shadow := ui.RGBA(18, 19, 24, 0.16)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.50)
		}
		panel.MarginTop(4).
			MinWidth(140).
			Padding(4).
			Radius(10).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 24, -4, shadow)
		for _, opt := range opts {
			selected := s.connFilter == opt.Value
			item := sel.Item(opt.Value).
				Padding(6, 9).
				Radius(6).
				Gap(6).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if item.Highlighted() {
				item.Background(p.CardHover)
			} else if selected {
				item.Background(p.SelectedBg)
			}
			item.Children(func() {
				txt := ui.Text(c, opt.Label).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1)
				if selected {
					txt.FontWeight(600).TextColor(p.Orange)
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(c, ic).FontSize(12).TextColor(p.Orange).Shrink(0)
					}
				}
			})
		}
	})
	if sel.Trigger.Changed() {
		val := s.connFilter
		s.store.Update(func(st *state.State) {
			if val == "all" {
				st.Sidebar.ConnectionFilter = ""
			} else {
				st.Sidebar.ConnectionFilter = val
			}
		})
		_ = s.store.SaveUIPrefs()
	}
}

func (s *Sidebar) renderAgentDropdown(c *ui.Context, p theme.Palette, opts []filterOption) {
	sel := ui.SelectBase(c, &s.agentFilter)
	curLabel := findOptionLabel(opts, s.agentFilter)
	sel.Trigger.
		Grow(1).
		MinWidth(0).
		Height(28).
		Padding(0, 8).
		Gap(5).
		Radius(7).
		Background(p.CardBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		Cursor(ui.CursorPointer).
		Label("按 Agent 筛选").
		Tooltip("按 Agent 类型筛选").
		Children(func() {
			if s.agentFilter != "all" {
				if bmp := theme.AgentBrandBitmap(s.agentFilter, p.Dark); bmp != nil {
					ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
				}
			} else if ic := theme.Icon("sparkles"); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(p.Muted).Shrink(0)
			}
			ui.Text(c, curLabel).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Shrink(0)
			}
		})
	if sel.Trigger.Hovered() {
		sel.Trigger.Background(p.CardHover).Border(1, p.BorderStrong)
	}
	sel.Popup(func(panel ui.Element) {
		shadow := ui.RGBA(18, 19, 24, 0.16)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.50)
		}
		panel.MarginTop(4).
			MinWidth(156).
			Padding(4).
			Radius(10).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 10, 24, -4, shadow)
		for _, opt := range opts {
			selected := s.agentFilter == opt.Value
			item := sel.Item(opt.Value).
				Padding(6, 9).
				Radius(6).
				Gap(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if item.Highlighted() {
				item.Background(p.CardHover)
			} else if selected {
				item.Background(p.SelectedBg)
			}
			item.Children(func() {
				if opt.Value != "all" {
					if bmp := theme.AgentBrandBitmap(opt.Value, p.Dark); bmp != nil {
						ui.Image(c, bmp).Size(14, 14).Fit(ui.Contain).Shrink(0)
					}
				} else if ic := theme.Icon("sparkles"); ic != nil {
					ui.Icon(c, ic).FontSize(13).TextColor(p.Muted).Shrink(0)
				}
				txt := ui.Text(c, opt.Label).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1)
				if selected {
					txt.FontWeight(600).TextColor(p.Orange)
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(c, ic).FontSize(12).TextColor(p.Orange).Shrink(0)
					}
				}
			})
		}
	})
	if sel.Trigger.Changed() {
		val := s.agentFilter
		s.store.Update(func(st *state.State) {
			if val == "all" {
				st.Sidebar.AgentFilter = ""
			} else {
				st.Sidebar.AgentFilter = val
			}
		})
		_ = s.store.SaveUIPrefs()
	}
}

func (s *Sidebar) renderTreeList(c *ui.Context, p theme.Palette, snap *sidebarSnapshot, now time.Time) {
	var rows []treeRow
	if s.rowsCacheValid &&
		s.rowsCacheVer == s.snapCacheVer &&
		s.rowsCacheMinute == s.snapCacheMinute &&
		s.rowsCacheExpRev == s.expandedRev {
		rows = s.cachedTreeRows
	} else {
		rows = flattenTreeRows(snap, s.expandedProjects)
		s.cachedTreeRows = rows
		s.rowsCacheVer = s.snapCacheVer
		s.rowsCacheMinute = s.snapCacheMinute
		s.rowsCacheExpRev = s.expandedRev
		s.rowsCacheValid = true
	}
	s.listState.Key = func(i int) any { return rows[i].Key }

	ui.List(c, &s.listState, len(rows), func(i int) {
		row := rows[i]
		switch row.Kind {
		case rowPinnedHeader:
			s.renderSectionHeading(c, p, row.Label, row.Count)
		case rowPinnedSession:
			s.renderSessionRow(c, p, snap, row.Session, now, false, true)
		case rowProjectsHeader:
			s.renderProjectsSectionHeading(c, p, snap, row)
		case rowProjectHeader:
			s.renderProjectHeader(c, p, snap, row.Project, row.Expanded)
		case rowProjectSession:
			s.renderSessionRow(c, p, snap, row.Session, now, true, false)
		case rowProjectExpandMore:
			s.renderExpandMoreRow(c, p, row)
		case rowBotsHeader:
			s.renderBotsHeader(c, p, row.Label, row.Expanded)
		case rowBotSession:
			s.renderSessionRow(c, p, snap, row.Session, now, true, false)
		case rowEmptyState:
			ui.Column(c).
				FillWidth().
				Padding(24, 12).
				AlignItems(ui.Center).
				Gap(6).
				Children(func() {
					if ic := theme.Icon("chat"); ic != nil {
						ui.Icon(c, ic).FontSize(18).TextColor(p.Subtle)
					}
					ui.Text(c, row.Label).FontSize(12).TextColor(p.Muted)
				})
		}
	}).Grow(1).FillWidth().Padding(4, 6, 12, 6).Gap(2).Label("会话列表")
}

// renderConnectionFooter renders the bottom connection status + developer/office mode pill
// matching frontend/src/components/Sidebar.tsx (.workspace-connection).
func (s *Sidebar) renderConnectionFooter(c *ui.Context, p theme.Palette, snap *sidebarSnapshot) {
	statusText := "离线"
	dotColor := p.Red
	tip := "后端未连接"
	if snap.Connected {
		statusText = "已连接"
		dotColor = p.Emerald
		tip = "已连接到 Astrorder 本地服务"
	} else if snap.ConnectionError != "" {
		tip = "连接断开：" + snap.ConnectionError
	}

	ui.Row(c).
		Key("sidebar-connection-footer").
		FillWidth().
		Height(34).
		Padding(0, 12).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		Background(p.SidebarBg).
		Shrink(0).
		Children(func() {
			ui.Row(c).
				Gap(6).
				AlignItems(ui.Center).
				Role(ui.RoleStatus).
				Label(statusText).
				Tooltip(tip).
				Children(func() {
					theme.StatusDot(c, dotColor, 6.5)
					ui.Text(c, statusText).
						FontSize(11).
						TextColor(p.Muted).
						SingleLine()
				})

			modeLabel := "研发"
			modeIcon := "code"
			modeTip := "当前为研发模式（点击切换办公模式）"
			if s.officeMode {
				modeLabel = "办公"
				modeIcon = "briefcase"
				modeTip = "当前为办公模式（点击切换研发模式）"
			}
			modeBtn := ui.ButtonBase(c).
				Key("sidebar-mode-pill").
				Height(22).
				Padding(0, 8).
				Gap(4).
				AlignItems(ui.Center).
				Radius(99).
				Border(1, p.Border).
				Cursor(ui.CursorPointer).
				Label(modeLabel).
				Tooltip(modeTip).
				Shrink(0)
			if modeBtn.Hovered() {
				modeBtn.Background(p.CardHover).Border(1, p.BorderStrong)
			} else if s.officeMode {
				modeBtn.Background(p.OrangeSoft).Border(1, p.Orange.Alpha(0.35))
			}
			modeBtn.Children(func() {
				fg := p.Muted
				if s.officeMode {
					fg = p.Orange
				}
				if ic := theme.Icon(modeIcon); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(fg)
				}
				ui.Text(c, modeLabel).
					FontSize(10.5).
					FontWeight(550).
					TextColor(fg).
					SingleLine()
			})
			if modeBtn.Clicked() {
				s.officeMode = !s.officeMode
			}
		})
}

func (s *Sidebar) renderSectionHeading(c *ui.Context, p theme.Palette, title string, count int) {
	ui.Row(c).
		FillWidth().
		Padding(8, 6, 4, 6).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		MarginBottom(2).
		Children(func() {
			ui.Text(c, title).FontSize(10.5).FontWeight(600).TextColor(p.Muted).SingleLine()
			ui.Text(c, fmt.Sprintf("%d", count)).FontSize(10.5).TextColor(p.Subtle).SingleLine()
		})
}

func (s *Sidebar) renderProjectsSectionHeading(c *ui.Context, p theme.Palette, snap *sidebarSnapshot, row treeRow) {
	title := row.Label
	if s.officeMode {
		title = "工作空间"
	}
	ui.Row(c).
		FillWidth().
		Padding(8, 6, 4, 6).
		AlignItems(ui.Center).
		Justify(ui.SpaceBetween).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		MarginBottom(2).
		Children(func() {
			ui.Text(c, title).FontSize(10.5).FontWeight(600).TextColor(p.Muted).SingleLine()

			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				if snap.BotProjectCount > 0 {
					toggleLabel := "隐藏 Bot"
					toggleTip := "隐藏已注册为 Bot 的项目（可在左侧 Bot 标签查看）"
					if snap.HideBotProjects {
						toggleLabel = fmt.Sprintf("显示 Bot (%d)", snap.BotProjectCount)
						toggleTip = "显示已注册为 Bot 的项目目录"
					}
					btn := ui.ButtonBase(c.Key("sidebar-toggle-hide-bots")).
						Height(18).
						Padding(0, 4).
						Radius(4).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
						Label(toggleLabel).
						Tooltip(toggleTip).
						Shrink(0)
					fg := p.Muted
					if btn.Hovered() {
						btn.Background(p.CardHover)
						fg = p.Ink
					}
					btn.Children(func() {
						ui.Text(c, toggleLabel).FontSize(10.5).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						s.store.SetHideBotProjects(!snap.HideBotProjects)
					}
				}
				ui.Text(c, fmt.Sprintf("%d", row.Count)).FontSize(10.5).TextColor(p.Subtle).SingleLine()
			})
		})
}

func glassIconDefaultColor(iconName string) string {
	switch strings.ToLower(strings.TrimSpace(iconName)) {
	case "glass-orbit", "orbit":
		return "blue"
	case "glass-prism", "prism":
		return "violet"
	case "glass-rocket":
		return "red"
	case "glass-layers":
		return "emerald"
	case "glass-cube":
		return "cyan"
	case "glass-flower", "flower":
		return "fuchsia"
	default:
		return ""
	}
}

func (s *Sidebar) openBotWorkbench(botID string) {
	id := strings.TrimSpace(botID)
	if id != "" {
		s.store.Update(func(st *state.State) {
			st.SelectedBotID = id
		})
	}
	s.store.Navigate(state.RouteCollab, state.CollabTabBots)
	if s.cb.OnOpenBot != nil {
		s.cb.OnOpenBot(id)
		return
	}
	if s.cb.OnNavigate != nil {
		s.cb.OnNavigate(state.RouteCollab, state.CollabTabBots)
	}
}

func (s *Sidebar) renderProjectHeader(c *ui.Context, p theme.Palette, snap *sidebarSnapshot, proj *projectGroup, expanded bool) {
	ap, matchedKey, _ := lookupProjectAppearanceWithKey(snap.ProjectAppearances, snap.Agents, proj)
	if matchedKey == "" {
		matchedKey = proj.Key
	}
	tintColorName := ap.Color
	if tintColorName == "" {
		tintColorName = glassIconDefaultColor(ap.Icon)
	}
	tint := theme.ProjectTintColor(tintColorName, p.Dark)

	projMenu := func(m *ui.Menu) {
		if proj.MatchedBot != nil {
			botID := proj.MatchedBot.ID
			if m.Item("打开 Bot 工作台").Chosen() {
				s.openBotWorkbench(botID)
			}
		}
		if m.Item("新建会话").Chosen() {
			s.triggerNewSession(proj.newSessionTarget())
		}
		pinProjLabel := "置顶项目"
		if proj.Pinned {
			pinProjLabel = "取消置顶项目"
		}
		if m.Item(pinProjLabel).Chosen() {
			s.togglePinProject(proj)
		}
		if m.Item("重命名项目").Chosen() {
			s.openRenameProject(proj)
		}
		if m.Item("自定义图标与颜色").Chosen() {
			s.openAppearanceModal(proj, matchedKey, ap)
		}
	}

	outer := ui.Row(c).
		FillWidth().
		Height(33).
		Padding(0, 3, 0, 5).
		Gap(2).
		Radius(8).
		Background(p.CardBg).
		Border(1, p.Border).
		AlignItems(ui.Center).
		MarginTop(3).
		PopoverMenu(projMenu, braunPopoverMenuOptions(p))

	if outer.Hovered() {
		outer.Background(p.CardHover).Border(1, p.BorderStrong)
	}

	outer.Children(func() {
		// Subtle color indicator strip when a custom tint color is configured.
		if tint.A > 0 {
			ui.Box(c).
				Absolute().
				Left(0).
				Top(7).
				Width(2.5).
				Height(19).
				Radius(0, 2, 2, 0).
				Background(tint)
		}

		// Left main toggle button (chevron + folder art/icon + project label + inline badges + count)
		toggleBtn := ui.ButtonBase(c).
			Grow(1).
			MinWidth(0).
			FillHeight().
			Gap(4).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(proj.Label).
			Tooltip(proj.Label).
			PopoverMenu(projMenu, braunPopoverMenuOptions(p))

		toggleBtn.Children(func() {
			chevName := "chevron-right"
			if expanded {
				chevName = "chevron-down"
			}
			if ic := theme.Icon(chevName); ic != nil {
				ui.Icon(c, ic).FontSize(11).TextColor(p.Subtle).Shrink(0)
			}

			// Custom 3D glass icon, custom Lucide/vector project icon, OR tinted default folder SVG
			renderProjectIcon(c, p, ap, tint, expanded, 16, 14.5)

			// Project name (shrink-to-ellipsis) + inline compact badges (Bot / 办公 / Machine)
			ui.Row(c).
				Grow(1).
				MinWidth(0).
				Gap(3).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, proj.Label).
						FontSize(12).
						FontWeight(600).
						TextColor(p.Ink).
						SingleLine().
						Ellipsis("…").
						Shrink(1).
						MinWidth(0)

					if proj.MatchedBot != nil {
						botBg := ui.RGBA(99, 102, 241, 0.14)
						botFg := ui.Hex("#4f46e5")
						if p.Dark {
							botBg = ui.RGBA(99, 102, 241, 0.25)
							botFg = ui.Hex("#a5b4fc")
						}
						botTip := "已注册为 Bot"
						if name := strings.TrimSpace(proj.MatchedBot.Name); name != "" {
							botTip = "已注册为 Bot：" + name
						}
						ui.Box(c).
							Padding(1, 5).
							Radius(4).
							Background(botBg).
							Tooltip(botTip).
							Shrink(0).
							Children(func() {
								ui.Text(c, "Bot").FontSize(10.5).FontWeight(600).TextColor(botFg).SingleLine()
							})
					}

					if !s.officeMode && proj.IsOffice {
						officeBg := ui.RGBA(14, 165, 233, 0.14)
						officeFg := ui.Hex("#0369a1")
						if p.Dark {
							officeBg = ui.RGBA(14, 165, 233, 0.24)
							officeFg = ui.Hex("#7dd3fc")
						}
						ui.Box(c).
							Padding(1, 5).
							Radius(4).
							Background(officeBg).
							Tooltip("办公空间模式（已隐藏 Git / 终端 / 数据库等开发工具）").
							Shrink(0).
							Children(func() {
								ui.Text(c, "办公").FontSize(10.5).FontWeight(600).TextColor(officeFg).SingleLine()
							})
					}

					if proj.RemoteLabel != "" {
						ui.Box(c).
							Padding(1, 5).
							Radius(4).
							Background(p.WellBg).
							Tooltip(proj.RemoteLabel).
							Shrink(0).
							Children(func() {
								ui.Text(c, proj.RemoteLabel).
									FontSize(10.5).
									FontWeight(550).
									TextColor(p.Muted).
									SingleLine().
									Ellipsis("…").
									MaxWidth(64)
							})
					}
				})

			ui.Text(c, fmt.Sprintf("%d", proj.TotalSessions)).
				FontSize(11).
				TextColor(p.Subtle).
				SingleLine().
				Shrink(0)
			if proj.Pinned {
				if ic := theme.Icon("pin"); ic != nil {
					ui.Icon(c, ic).FontSize(10.5).TextColor(p.Orange).Shrink(0)
				}
			}
		})

		if toggleBtn.Clicked() {
			projKey := proj.Key
			currentlyCollapsed := snap.CollapsedProjects[projKey]
			s.store.SetProjectCollapsed(projKey, !currentlyCollapsed)
		}

		// Hover-revealed quick actions: Bot jump button (if matched) + overflow menu ("⋮").
		// Placed BEFORE keyed plusBtn so plusBtn stays pinned at its exact right-edge X coordinate and identity.
		if outer.Hovered() {
			if proj.MatchedBot != nil {
				botID := proj.MatchedBot.ID
				botName := strings.TrimSpace(proj.MatchedBot.Name)
				if botName == "" {
					botName = proj.Label
				}
				botBtn := ui.ButtonBase(c.Key("proj-bot:" + proj.Key)).
					Size(20, 22).
					Radius(5).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("打开 Bot 工作台：" + botName).
					Tooltip("打开 Bot 工作台：" + botName).
					Shrink(0)
				if botBtn.Hovered() {
					botBtn.Background(p.WellBg)
				}
				botBtn.Children(func() {
					botIconColor := ui.Hex("#4f46e5")
					if p.Dark {
						botIconColor = ui.Hex("#a5b4fc")
					}
					if ic := theme.Icon("bot"); ic != nil {
						ui.Icon(c, ic).FontSize(12.5).TextColor(botIconColor)
					}
				})
				if botBtn.Clicked() {
					s.openBotWorkbench(botID)
				}
			}

			projMoreBtn := ui.ButtonBase(c.Key("proj-more:" + proj.Key)).
				Size(20, 22).
				Radius(5).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("项目操作 " + proj.Label).
				Tooltip("项目菜单").
				Shrink(0)
			if projMoreBtn.Hovered() {
				projMoreBtn.Background(p.WellBg)
			}
			projMoreBtn.Children(func() {
				if ic := theme.Icon("more-horizontal"); ic != nil {
					ui.Icon(c, ic).FontSize(12).TextColor(p.Muted).Rotate(90)
				}
			})
			projMoreBtn.PopoverMenuButton(projMenu, braunPopoverMenuButtonOptions(p))
		}

		// Right "+" quick create session button (stationary key & right-edge position)
		plusBtn := ui.ButtonBase(c.Key("proj-plus:" + proj.Key)).
			Size(20, 22).
			Radius(6).
			AlignItems(ui.Center).
			Justify(ui.Center).
			Cursor(ui.CursorPointer).
			Label("在 " + proj.Label + " 中新建会话").
			Tooltip("新建会话").
			Shrink(0)
		if plusBtn.Hovered() {
			plusBtn.Background(p.WellBg)
		}
		plusBtn.Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
			}
		})
		if plusBtn.Clicked() {
			s.triggerNewSession(proj.newSessionTarget())
		}
	})
}

func (s *Sidebar) renderSessionRow(c *ui.Context, p theme.Palette, snap *sidebarSnapshot, sess api.Session, now time.Time, indented, pinned bool) {
	sessKey := sess.Key()
	active := snap.ActiveSessionKey == sessKey
	isUnread := snap.UnreadSessions[sessKey]
	isPinned := pinned || snap.SessionPins[sessKey]
	title := displaySessionTitle(sess)
	sessTime := sess.UpdatedAt
	if t := snap.SessionTimes[sessKey]; t != "" {
		sessTime = t
	}
	relTime := formatRelativeTime(sessTime, now)

	agentKind := sess.AgentID
	if ag, ok := snap.Agents[sess.AgentID]; ok && ag.Kind != "" {
		agentKind = ag.Kind
	}

	sessMenu := func(m *ui.Menu) {
		pinLabel := "置顶"
		if isPinned {
			pinLabel = "取消置顶"
		}
		if m.Item(pinLabel).Chosen() {
			s.togglePinSession(sess, !isPinned)
		}
		if m.Item("重命名").Chosen() {
			s.openRenameSession(sess)
		}
		if m.Item("标记已读").Chosen() {
			s.markSessionRead(sessKey)
		}
		if m.Item("归档").Chosen() {
			s.archiveSession(sess)
		}
		m.Separator()
		if m.Item("删除").Danger().Chosen() {
			s.deleteSession(sess)
		}
	}

	padLeft := float32(9)
	if indented {
		padLeft = 14
	}

	outer := ui.Row(c).
		FillWidth().
		MinHeight(34).
		Padding(0, 4, 0, 0).
		Gap(2).
		Radius(8).
		AlignItems(ui.Center).
		PopoverMenu(sessMenu, braunPopoverMenuOptions(p))

	hovered := outer.Hovered()
	if hovered && !active && s.cb.OnPrefetchSession != nil {
		if s.hoverPrefetchKey != sessKey {
			s.hoverPrefetchKey = sessKey
			s.hoverPrefetchStart = now
			s.hoverPrefetchSentKey = ""
			c.After(220 * time.Millisecond)
		} else if s.hoverPrefetchSentKey != sessKey && now.Sub(s.hoverPrefetchStart) >= 200*time.Millisecond {
			s.hoverPrefetchSentKey = sessKey
			s.cb.OnPrefetchSession(sess.AgentID, sess.ID)
		}
	}
	if active {
		outer.Background(p.CardActive).Border(1, p.BorderStrong)
		if !p.Dark {
			outer.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.85)).
				Shadow(0, 1, 3, 0, ui.RGBA(24, 23, 19, 0.08))
		}
	} else if hovered {
		outer.Background(p.CardHover).Border(1, p.Border.Alpha(0.75))
	} else if sess.Status == "running" {
		outer.Background(p.BlueSoft).Border(1, p.Blue.Alpha(0.28))
	} else {
		outer.Border(1, ui.Transparent)
	}

	outer.Children(func() {
		if active {
			// Active Braun orange left accent rail
			ui.Box(c).
				Absolute().
				Left(0).
				Top(7).
				Width(3).
				Height(20).
				Radius(0, 3, 3, 0).
				Background(p.Orange)
		}

		rowBtn := ui.ButtonBase(c.Key("sess-row-btn:" + sessKey)).
			Grow(1).
			MinWidth(0).
			MinHeight(32).
			Padding(5, 4, 5, padLeft).
			Gap(7).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(title).
			Tooltip(title).
			PopoverMenu(sessMenu, braunPopoverMenuOptions(p))

		rowBtn.Children(func() {
			// Agent brand bitmap
			if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
				ui.Image(c, bmp).Size(15, 15).Fit(ui.Contain).Radius(3).Shrink(0)
			} else if ic := theme.Icon("chat"); ic != nil {
				ui.Icon(c, ic).FontSize(14).TextColor(p.Muted).Shrink(0)
			}

			// Session title + optional git worktree badge
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				txt := ui.Text(c, title).
					FontSize(12.5).
					TextColor(p.Ink).
					SingleLine().
					Ellipsis("…")
				if active {
					txt.FontWeight(600)
				}
				if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
					ui.Row(c).Gap(3).AlignItems(ui.Center).Children(func() {
						if ic := theme.Icon("git-branch"); ic != nil {
							ui.Icon(c, ic).FontSize(9.5).TextColor(p.Subtle).Shrink(0)
						}
						ui.Text(c, br).FontSize(9.5).Font("monospace").TextColor(p.Subtle).SingleLine().Ellipsis("…")
					})
				}
			})

			// Live status / unread indicators (always visible even on hover)
			if sess.Status == "running" || sess.Status == "waiting_approval" || sess.Status == "error" || isUnread {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
					switch sess.Status {
					case "running":
						renderRunningEqualizer(c, p, now)
					case "waiting_approval":
						theme.StatusDot(c, p.Amber, 7)
					case "error":
						theme.StatusDot(c, p.Red, 7)
					}
					if isUnread {
						theme.StatusDot(c, p.Blue, 7)
					}
				})
			}
		})

		if rowBtn.Clicked() {
			s.store.SetActiveSession(sess.AgentID, sess.ID)
			if isUnread {
				s.markSessionRead(sessKey)
			}
			if s.cb.OnSelectSession != nil {
				s.cb.OnSelectSession(sess.AgentID, sess.ID)
			}
		}

		// Right trailing cluster: hover quick actions (Pin/Unpin + Delete) matching SessionRail.tsx,
		// otherwise crisp relative timestamp + subtle pin pip when pinned.
		if hovered {
			ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
				pinTip := "置顶会话"
				pinAria := "置顶会话 " + title
				if isPinned {
					pinTip = "取消置顶"
					pinAria = "取消置顶 " + title
				}
				pinBtn := ui.ButtonBase(c.Key("sess-pin:" + sessKey)).
					Size(20, 20).
					Radius(5).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label(pinAria).
					Tooltip(pinTip)
				if pinBtn.Hovered() {
					pinBtn.Background(p.WellBg)
				}
				pinBtn.Children(func() {
					col := p.Muted
					if isPinned {
						col = p.Orange
					}
					if ic := theme.Icon("pin"); ic != nil {
						ui.Icon(c, ic).FontSize(11.5).TextColor(col)
					}
				})
				if pinBtn.Clicked() {
					s.togglePinSession(sess, !isPinned)
				}

				delBtn := ui.ButtonBase(c.Key("sess-del:" + sessKey)).
					Size(20, 20).
					Radius(5).
					AlignItems(ui.Center).
					Justify(ui.Center).
					Cursor(ui.CursorPointer).
					Label("删除会话 " + title).
					Tooltip("删除会话")
				if delBtn.Hovered() {
					delBtn.Background(p.RedSoft)
				}
				delBtn.Children(func() {
					col := p.Muted
					if delBtn.Hovered() {
						col = p.Red
					}
					if ic := theme.Icon("trash"); ic != nil {
						ui.Icon(c, ic).FontSize(11.5).TextColor(col)
					}
				})
				if delBtn.Clicked() {
					s.deleteSession(sess)
				}
			})
		} else if relTime != "" || (isPinned && !pinned) {
			ui.Row(c).Gap(4).Padding(0, 4, 0, 0).AlignItems(ui.Center).Shrink(0).Children(func() {
				if isPinned && !pinned {
					if ic := theme.Icon("pin"); ic != nil {
						ui.Icon(c, ic).FontSize(10).TextColor(p.Orange)
					}
				}
				if relTime != "" {
					ui.Text(c, relTime).FontSize(10.5).TextColor(p.Subtle).SingleLine()
				}
			})
		}
	})
}

func (s *Sidebar) renderExpandMoreRow(c *ui.Context, p theme.Palette, row treeRow) {
	label := fmt.Sprintf("展开更多 (%d)", row.HiddenCount)
	iconName := "chevron-down"
	if row.ShowCollapse {
		label = "收起多余会话"
		iconName = "chevron-up"
	}

	btn := ui.ButtonBase(c).
		FillWidth().
		Height(28).
		Padding(0, 14).
		Gap(5).
		Radius(7).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		if ic := theme.Icon(iconName); ic != nil {
			ui.Icon(c, ic).FontSize(12).TextColor(p.Muted)
		}
		ui.Text(c, label).FontSize(11.5).TextColor(p.Muted).SingleLine()
	})
	if btn.Clicked() && row.Project != nil {
		if row.ShowCollapse {
			delete(s.expandedProjects, row.Project.Key)
		} else {
			s.expandedProjects[row.Project.Key] = true
		}
		s.expandedRev++
	}
}

func (s *Sidebar) renderBotsHeader(c *ui.Context, p theme.Palette, label string, expanded bool) {
	btn := ui.ButtonBase(c).
		FillWidth().
		Height(32).
		Padding(0, 6).
		Gap(6).
		Radius(7).
		MarginTop(6).
		BorderWidth(1, 0, 0, 0).
		BorderColor(p.Border).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Hovered() {
		btn.Background(p.CardHover)
	}
	btn.Children(func() {
		chev := "chevron-right"
		if expanded {
			chev = "chevron-down"
		}
		if ic := theme.Icon(chev); ic != nil {
			ui.Icon(c, ic).FontSize(12).TextColor(p.Subtle)
		}
		if ic := theme.Icon("bot"); ic != nil {
			ui.Icon(c, ic).FontSize(14).TextColor(p.Violet)
		}
		ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(p.Muted).SingleLine()
	})
	if btn.Clicked() {
		s.store.Update(func(st *state.State) {
			st.Sidebar.BotsCollapsed = !st.Sidebar.BotsCollapsed
		})
		_ = s.store.SaveUIPrefs()
	}
}

// --- Inline Braun Modals ---

func renderProjectIcon(c *ui.Context, p theme.Palette, ap api.ProjectAppearance, tint ui.Color, expanded bool, bmpSize, svgSize float32) {
	if bmp := theme.ProjectArtBitmap(ap.Icon); bmp != nil {
		ui.Image(c, bmp).Size(bmpSize, bmpSize).Fit(ui.Contain).Shrink(0)
		return
	}
	col := p.Muted
	if tint.A > 0 {
		col = tint
	}
	if ap.Icon != "" {
		if ic := theme.ProjectIconSVG(ap.Icon); ic != nil {
			ui.Icon(c, ic).FontSize(svgSize).TextColor(col).Shrink(0)
			return
		}
	}
	folderIconName := "folder"
	if expanded {
		folderIconName = "folder-open"
	}
	if ic := theme.Icon(folderIconName); ic != nil {
		ui.Icon(c, ic).FontSize(svgSize).TextColor(col).Shrink(0)
	}
}

func (s *Sidebar) openAppearanceModal(proj *projectGroup, appearanceKey string, cur api.ProjectAppearance) {
	if proj == nil {
		return
	}
	if appearanceKey == "" {
		appearanceKey = proj.Key
	}
	s.appearanceProjectKey = appearanceKey
	s.appearanceProjectLbl = proj.Label
	s.appearanceIcon = cur.Icon
	s.appearanceColor = cur.Color
	s.appearanceOpen = true
}

func (s *Sidebar) renderAppearanceModal(c *ui.Context, p theme.Palette) {
	ui.DialogBase(c, &s.appearanceOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		shadow := ui.RGBA(18, 19, 24, 0.24)
		if p.Dark {
			shadow = ui.RGBA(0, 0, 0, 0.62)
		}
		panel.Width(404).
			Padding(18).
			Gap(13).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong).
			Shadow(0, 20, 44, -8, shadow).
			Label("自定义图标与颜色")

		// Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "自定义图标与颜色").FontSize(14.5).FontWeight(650).TextColor(p.Ink)
			closeBtn := ui.ButtonBase(c).
				Size(26, 26).
				Radius(6).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("关闭外观弹窗")
			if closeBtn.Hovered() {
				closeBtn.Background(p.CardHover)
			}
			closeBtn.Children(func() {
				if ic := theme.Icon("x"); ic != nil {
					ui.Icon(c, ic).FontSize(14).TextColor(p.Muted)
				}
			})
			if closeBtn.Clicked() {
				s.appearanceOpen = false
			}
		})

		// Preview strip
		tint := theme.ProjectTintColor(s.appearanceColor, p.Dark)
		previewAp := api.ProjectAppearance{Icon: s.appearanceIcon, Color: s.appearanceColor}
		ui.Row(c).
			FillWidth().
			Padding(10, 12).
			Gap(10).
			Radius(9).
			Background(p.WellBg).
			Border(1, p.Border).
			AlignItems(ui.Center).
			Children(func() {
				renderProjectIcon(c, p, previewAp, tint, true, 24, 21)
				ui.Text(c, s.appearanceProjectLbl).FontSize(13.5).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				if tint.A > 0 {
					theme.StatusDot(c, tint, 9)
				}
			})

		// 6 Glass Folder Icons section
		ui.Column(c).FillWidth().Gap(7).Children(func() {
			ui.Text(c, "项目图标").FontSize(11.5).FontWeight(600).TextColor(p.Muted)
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				for _, opt := range ProjectIconOptions {
					selected := s.appearanceIcon == opt.ID
					btn := ui.ButtonBase(c).
						Key("ap-icon:"+opt.ID).
						Grow(1).
						Padding(7, 4).
						Gap(4).
						Radius(8).
						Column().
						AlignItems(ui.Center).
						Justify(ui.Center).
						Cursor(ui.CursorPointer).
						Label(opt.Label).
						Checked(selected)
					if selected {
						btn.Background(p.OrangeSoft).Border(1.5, p.Orange)
					} else if btn.Hovered() {
						btn.Background(p.CardHover).Border(1, p.BorderStrong)
					} else {
						btn.Background(p.WellBg).Border(1, p.Border)
					}
					btn.Children(func() {
						if bmp := theme.ProjectArtBitmap(opt.ID); bmp != nil {
							ui.Image(c, bmp).Size(24, 24).Fit(ui.Contain)
						}
						ui.Text(c, opt.Label).FontSize(10.5).TextColor(p.Ink).SingleLine()
					})
					if btn.Clicked() {
						if s.appearanceIcon == opt.ID {
							s.appearanceIcon = ""
						} else {
							s.appearanceIcon = opt.ID
						}
					}
				}
			})
		})

		// 8 Popular Lucide Line Icons section (2 rows of 4)
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, "线性图标").FontSize(11.5).FontWeight(600).TextColor(p.Muted)
			iconTint := p.Ink
			if tint.A > 0 {
				iconTint = tint
			}
			for rowStart := 0; rowStart < len(ProjectLineIconOptions); rowStart += 4 {
				rowEnd := rowStart + 4
				if rowEnd > len(ProjectLineIconOptions) {
					rowEnd = len(ProjectLineIconOptions)
				}
				rowSlice := ProjectLineIconOptions[rowStart:rowEnd]
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					for _, opt := range rowSlice {
						selected := s.appearanceIcon == opt.ID
						btn := ui.ButtonBase(c).
							Key("ap-line:"+opt.ID).
							Grow(1).
							Padding(6, 4).
							Gap(3).
							Radius(8).
							Column().
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label(opt.Label).
							Checked(selected)
						if selected {
							btn.Background(p.OrangeSoft).Border(1.5, p.Orange)
						} else if btn.Hovered() {
							btn.Background(p.CardHover).Border(1, p.BorderStrong)
						} else {
							btn.Background(p.WellBg).Border(1, p.Border)
						}
						btn.Children(func() {
							if ic := theme.ProjectIconSVG(opt.ID); ic != nil {
								col := iconTint
								if selected && tint.A == 0 {
									col = p.Orange
								}
								ui.Icon(c, ic).FontSize(17).TextColor(col)
							}
							ui.Text(c, opt.Label).FontSize(10.5).TextColor(p.Ink).SingleLine()
						})
						if btn.Clicked() {
							if s.appearanceIcon == opt.ID {
								s.appearanceIcon = ""
							} else {
								s.appearanceIcon = opt.ID
							}
						}
					}
				})
			}
		})

		// 7 Colors section
		ui.Column(c).FillWidth().Gap(7).Children(func() {
			ui.Text(c, "主题色").FontSize(11.5).FontWeight(600).TextColor(p.Muted)
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				for _, col := range ProjectColorOptions {
					selected := s.appearanceColor == col.ID
					swatchColor := theme.ProjectTintColor(col.ID, p.Dark)
					sw := ui.ButtonBase(c).
						Key("ap-col:"+col.ID).
						Size(30, 30).
						Radius(15).
						AlignItems(ui.Center).
						Justify(ui.Center).
						Background(swatchColor).
						Cursor(ui.CursorPointer).
						Label("颜色：" + col.Label).
						Tooltip(col.Label).
						Checked(selected)
					if selected {
						sw.Border(2, p.Ink)
					} else if sw.Hovered() {
						sw.Border(2, p.BorderStrong)
					} else {
						sw.Border(1, ui.RGBA(0, 0, 0, 0.14))
					}
					sw.Children(func() {
						if selected {
							if ic := theme.Icon("check"); ic != nil {
								ui.Icon(c, ic).FontSize(14).TextColor(ui.Hex("#FFFFFF"))
							}
						}
					})
					if sw.Clicked() {
						if s.appearanceColor == col.ID {
							s.appearanceColor = ""
						} else {
							s.appearanceColor = col.ID
						}
					}
				}
			})
		})

		// Footer actions
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).MarginTop(2).Children(func() {
			resetBtn := ui.ButtonBase(c).
				Height(30).
				Padding(0, 10).
				Radius(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("重置默认")
			if resetBtn.Hovered() {
				resetBtn.Background(p.CardHover)
			}
			resetBtn.Children(func() {
				ui.Text(c, "重置默认").FontSize(12).TextColor(p.Muted)
			})
			if resetBtn.Clicked() {
				s.saveProjectAppearance(s.appearanceProjectKey, nil)
				s.appearanceOpen = false
			}

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				cancelBtn := ui.ButtonBase(c).
					Height(30).
					Padding(0, 12).
					Radius(7).
					Background(p.CardBg).
					Border(1, p.Border).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("取消")
				if cancelBtn.Hovered() {
					cancelBtn.Background(p.CardHover)
				}
				cancelBtn.Children(func() {
					ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
				})
				if cancelBtn.Clicked() {
					s.appearanceOpen = false
				}

				saveBtn := ui.ButtonBase(c).
					Height(30).
					Padding(0, 14).
					Radius(7).
					Background(p.Orange).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("保存外观")
				saveBtn.Children(func() {
					ui.Text(c, "保存").FontSize(12).FontWeight(600).TextColor(p.SubmitInk)
				})
				if saveBtn.Clicked() {
					var ap *api.ProjectAppearance
					if s.appearanceIcon != "" || s.appearanceColor != "" {
						ap = &api.ProjectAppearance{
							Icon:  s.appearanceIcon,
							Color: s.appearanceColor,
						}
					}
					s.saveProjectAppearance(s.appearanceProjectKey, ap)
					s.appearanceOpen = false
				}
			})
		})
	})
}

func (s *Sidebar) openRenameProject(proj *projectGroup) {
	if proj == nil {
		return
	}
	cp := *proj
	s.renameIsProject = true
	s.renameProject = &cp
	s.renameValue = proj.Label
	s.renameInputEpoch++
	s.renameOpen = true
}

func (s *Sidebar) openRenameSession(sess api.Session) {
	s.renameIsProject = false
	s.renameProject = nil
	s.renameSession = sess
	s.renameValue = displaySessionTitle(sess)
	s.renameInputEpoch++
	s.renameOpen = true
}

func (s *Sidebar) renderRenameModal(c *ui.Context, p theme.Palette) {
	ui.DialogBase(c, &s.renameOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(p.OverlayBackdrop)
		panel.Width(332).
			Padding(18).
			Gap(12).
			Radius(12).
			Background(p.CardBg).
			Border(1, p.BorderStrong)

		title := "重命名会话"
		if s.renameIsProject {
			title = "重命名项目"
		}
		ui.Text(c, title).FontSize(14.5).FontWeight(650).TextColor(p.Ink)

		in := ui.TextInput(c.Key(s.renameInputEpoch), &s.renameValue).
			FillWidth().
			AutoFocus().
			Placeholder("输入新名称").
			Label(title)
		if in.Submitted() {
			s.commitRename()
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancelBtn := ui.ButtonBase(c).
				Height(30).
				Padding(0, 12).
				Radius(7).
				Background(p.CardBg).
				Border(1, p.Border).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("取消重命名")
			if cancelBtn.Hovered() {
				cancelBtn.Background(p.CardHover)
			}
			cancelBtn.Children(func() {
				ui.Text(c, "取消").FontSize(12).TextColor(p.Ink)
			})
			if cancelBtn.Clicked() {
				s.renameOpen = false
			}

			okBtn := ui.ButtonBase(c).
				Height(30).
				Padding(0, 14).
				Radius(7).
				Background(p.Orange).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label("确认重命名")
			okBtn.Children(func() {
				ui.Text(c, "保存").FontSize(12).FontWeight(600).TextColor(p.SubmitInk)
			})
			if okBtn.Clicked() {
				s.commitRename()
			}
		})
	})
}

func (s *Sidebar) commitRename() {
	name := strings.TrimSpace(s.renameValue)
	if name == "" {
		s.renameOpen = false
		return
	}
	if s.renameIsProject && s.renameProject != nil {
		proj := *s.renameProject
		s.store.Update(func(st *state.State) {
			for i := range st.Projects {
				if (proj.CatalogID != "" && st.Projects[i].ID == proj.CatalogID) ||
					st.Projects[i].ID == proj.Key ||
					(proj.ProjectID != "" && st.Projects[i].ProjectID == proj.ProjectID) {
					st.Projects[i].ProjectName = name
				}
			}
			for k, sess := range st.Sessions {
				if (proj.ProjectID != "" && sess.ProjectID == proj.ProjectID) || (proj.Workspace != "" && sess.Workspace == proj.Workspace) {
					sess.ProjectName = name
					st.Sessions[k] = sess
				}
			}
		})
		if s.client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_, err := s.client.RenameProject(ctx, api.RenameProjectRequest{
					ProjectKey:   proj.CatalogID,
					ProjectID:    proj.ProjectID,
					SourceID:     proj.SourceID,
					ConnectionID: proj.ConnectionID,
					AgentID:      proj.AgentID,
					Workspace:    proj.Workspace,
					Name:         name,
				})
				if err != nil {
					s.store.PushToast("重命名项目失败："+err.Error(), state.ToastError, 3*time.Second)
				}
			}()
		}
	} else if !s.renameIsProject && s.renameSession.ID != "" {
		sess := s.renameSession
		s.store.Update(func(st *state.State) {
			if cur, ok := st.Sessions[sess.Key()]; ok {
				cur.Title = name
				st.Sessions[sess.Key()] = cur
			}
		})
		if s.client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if _, err := s.client.RenameSession(ctx, sess.ID, sess.AgentID, name); err != nil {
					s.store.PushToast("重命名会话失败："+err.Error(), state.ToastError, 3*time.Second)
				}
			}()
		}
	}
	s.renameOpen = false
}

// --- Store & API Actions ---

func (s *Sidebar) triggerNewSession(projectID string) {
	if s.cb.OnNewSession != nil {
		s.cb.OnNewSession(projectID)
		return
	}
	if s.client == nil {
		return
	}
	var agentID, workspace, projID, projName string
	s.store.Read(func(st *state.State) {
		for _, p := range st.Projects {
			if p.ID == projectID || p.ProjectID == projectID {
				agentID = p.AgentID
				workspace = p.Workspace
				projID = p.ProjectID
				projName = p.ProjectName
				break
			}
		}
		if agentID == "" {
			for id := range st.Agents {
				agentID = id
				break
			}
		}
	})
	if agentID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sess, err := s.client.CreateSession(ctx, api.CreateSessionRequest{
			AgentID:     agentID,
			Workspace:   workspace,
			ProjectID:   projID,
			ProjectName: projName,
		})
		if err != nil {
			s.store.PushToast("新建会话失败："+err.Error(), state.ToastError, 3*time.Second)
			return
		}
		s.store.Update(func(st *state.State) {
			st.Sessions[sess.Key()] = sess
		})
		s.store.SetActiveSession(sess.AgentID, sess.ID)
		if s.cb.OnSelectSession != nil {
			s.cb.OnSelectSession(sess.AgentID, sess.ID)
		}
	}()
}

func (s *Sidebar) saveProjectAppearance(projectKey string, ap *api.ProjectAppearance) {
	if projectKey == "" {
		return
	}
	s.store.Update(func(st *state.State) {
		if st.ProjectAppearances == nil {
			st.ProjectAppearances = make(map[string]api.ProjectAppearance)
		}
		if ap == nil || (ap.Icon == "" && ap.Color == "") {
			delete(st.ProjectAppearances, projectKey)
		} else {
			st.ProjectAppearances[projectKey] = *ap
		}
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			prefs, err := s.client.UpdateProjectAppearance(ctx, projectKey, ap)
			if err != nil {
				s.store.PushToast("保存项目外观失败："+err.Error(), state.ToastError, 3*time.Second)
				return
			}
			s.store.ApplyPreferences(prefs)
		}()
	}
}

func (s *Sidebar) togglePinProject(proj *projectGroup) {
	if proj == nil || proj.Key == "" {
		return
	}
	var pinnedList []string
	s.store.Update(func(st *state.State) {
		if st.PinnedProjects == nil {
			st.PinnedProjects = make(map[string]bool)
		}
		if st.PinnedProjects[proj.Key] {
			delete(st.PinnedProjects, proj.Key)
		} else {
			st.PinnedProjects[proj.Key] = true
		}
		for k, v := range st.PinnedProjects {
			if v {
				pinnedList = append(pinnedList, k)
			}
		}
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if prefs, err := s.client.UpdatePreferences(ctx, api.PreferencePatch{PinnedProjects: pinnedList}); err == nil {
				s.store.ApplyPreferences(prefs)
			}
		}()
	}
}

func (s *Sidebar) togglePinSession(sess api.Session, pinned bool) {
	key := sess.Key()
	s.store.Update(func(st *state.State) {
		if st.SessionPins == nil {
			st.SessionPins = make(map[string]bool)
		}
		if pinned {
			st.SessionPins[key] = true
		} else {
			delete(st.SessionPins, key)
		}
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			prefs, err := s.client.PinSession(ctx, sess.AgentID, sess.ID, pinned)
			if err != nil {
				s.store.PushToast("更新置顶状态失败："+err.Error(), state.ToastError, 3*time.Second)
				return
			}
			s.store.ApplyPreferences(prefs)
		}()
	}
}

func (s *Sidebar) markSessionRead(sessionKey string) {
	var marker api.SessionReadMarker
	s.store.Update(func(st *state.State) {
		delete(st.UnreadSessions, sessionKey)
		cur := st.Cursor
		nKey := sessionKey
		if n, ok := st.LatestNotifications[sessionKey]; ok {
			if n.Cursor > cur {
				cur = n.Cursor
			}
			if strings.TrimSpace(n.Key) != "" {
				nKey = strings.TrimSpace(n.Key)
			}
		}
		marker = api.SessionReadMarker{NoticeKey: nKey, Cursor: cur}
		if st.ReadMarkers == nil {
			st.ReadMarkers = make(map[string]api.SessionReadMarker)
		}
		st.ReadMarkers[sessionKey] = marker
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_, _ = s.client.MarkSessionRead(ctx, sessionKey, marker)
		}()
	}
}

func (s *Sidebar) markAllRead() {
	markers := make(map[string]api.SessionReadMarker)
	s.store.Update(func(st *state.State) {
		if st.ReadMarkers == nil {
			st.ReadMarkers = make(map[string]api.SessionReadMarker)
		}
		for k := range st.UnreadSessions {
			cur := st.Cursor
			nKey := k
			if n, ok := st.LatestNotifications[k]; ok {
				if n.Cursor > cur {
					cur = n.Cursor
				}
				if strings.TrimSpace(n.Key) != "" {
					nKey = strings.TrimSpace(n.Key)
				}
			}
			m := api.SessionReadMarker{NoticeKey: nKey, Cursor: cur}
			markers[k] = m
			st.ReadMarkers[k] = m
		}
		st.UnreadSessions = make(map[string]bool)
	})
	s.store.PushToast("已将全部会话标记为已读", state.ToastSuccess, 2500*time.Millisecond)
	if s.client != nil && len(markers) > 0 {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, _ = s.client.MarkAllSessionsRead(ctx, markers)
		}()
	}
}

func (s *Sidebar) refreshSessions() {
	if s.cb.OnRefresh != nil {
		s.cb.OnRefresh()
		return
	}
	if s.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		b, err := s.client.Bootstrap(ctx)
		if err != nil {
			s.store.PushToast("刷新会话列表失败："+err.Error(), state.ToastError, 3*time.Second)
			return
		}
		s.store.ApplyBootstrap(b)
		if prefs, pErr := s.client.GetPreferences(ctx); pErr == nil {
			s.store.ApplyPreferences(prefs)
		}
	}()
}

func (s *Sidebar) archiveSession(sess api.Session) {
	key := sess.Key()
	s.store.Update(func(st *state.State) {
		if cur, ok := st.Sessions[key]; ok {
			cur.Archived = true
			st.Sessions[key] = cur
		}
		delete(st.UnreadSessions, key)
	})
	s.store.PushToast("会话已归档", state.ToastSuccess, 2500*time.Millisecond)
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := s.client.ArchiveSession(ctx, sess.ID, sess.AgentID, true); err != nil {
				s.store.PushToast("归档会话失败："+err.Error(), state.ToastError, 3*time.Second)
			}
		}()
	}
}

func (s *Sidebar) deleteSession(sess api.Session) {
	key := sess.Key()
	s.store.Update(func(st *state.State) {
		delete(st.Sessions, key)
		delete(st.SessionPins, key)
		delete(st.UnreadSessions, key)
		if st.ActiveSessionKey == key {
			st.ActiveSessionKey = ""
		}
	})
	s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := s.client.DeleteSession(ctx, sess.ID, sess.AgentID, api.DeleteSessionOptions{}); err != nil {
				s.store.PushToast("删除会话失败："+err.Error(), state.ToastError, 3*time.Second)
			}
		}()
	}
}

// renderRunningEqualizer draws the crisp 3-bar animated blue activity equalizer
// matching original WebView's running session indicator (`| | |` in orig_02_chat.png).
// Drawn directly on GPU via ui.Box.Draw + AnimationFrameRate(5) so running sessions
// NEVER trigger full Workbench View() rebuilds every 220ms.
func renderRunningEqualizer(c *ui.Context, p theme.Palette, _ time.Time) {
	col := p.Blue
	ui.Box(c).
		Size(10.2, 12).
		Shrink(0).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			now := painter.Now()
			phase := int((now.UnixMilli() / 220) % 4)
			heights := [4][3]float32{
				{5, 11, 7},
				{10, 6, 11},
				{7, 11, 5},
				{11, 7, 9},
			}
			h := heights[phase]
			const barW float32 = 2.2
			const gap float32 = 1.8
			for i, barH := range h {
				x := r.X + float32(i)*(barW+gap)
				y := r.Y + r.H - barH
				painter.Fill(ui.Rect{X: x, Y: y, W: barW, H: barH}, col, 1)
			}
			painter.AnimationFrameRate(5)
		})
}
