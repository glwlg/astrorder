package sidebar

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

// Sidebar renders the Braun ET66 collapsible session & project tree rail:
// search input + Ctrl+K badge + New Session button, Connection & Agent dropdowns,
// quick filter pills + overflow menu, pinned sessions, project tree with custom
// folder art/tint, expand-more (>5) toggle, Bot (N) section, context menus, and
// inline Braun modals for renaming and project appearance customization.
type Sidebar struct {
	store  *state.Store
	client *api.Client
	cb     Callbacks

	revMu      sync.Mutex
	rev        *state.LocalRev
	modalRevSt *state.LocalRev

	searchEl       ui.Element
	searchText     string
	searchSig      *ui.Signal[string]
	connFilter     string
	connFilterSig  *ui.Signal[string]
	agentFilter    string
	agentFilterSig *ui.Signal[string]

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
	renameSyncEpoch  uint64

	// Native Braun AddProjectModal ("新增项目") and NewSessionDialog ("新建会话")
	addProj addProjectModalState
	newSess newSessionDialogState

	// Session & Project parity modals (Fork Worktree, Handoff, Move, Delete Worktree/Project, Batch)
	forkBusyMu   sync.Mutex
	forkBusy     bool
	forkWt       forkWtModalState
	handoff      handoffModalState
	moveSess     moveSessModalState
	delSess      delSessModalState
	delProj      delProjModalState
	batchConfirm batchConfirmModalState

	// Batch selection mode & collapsible archived section
	batchMu          sync.Mutex
	batchMode        bool
	selectedSessions map[string]bool
	archivedExpanded bool

	// When hosted inside Workbench, modals are rendered once at the root overlay stack
	// via RenderModals() so Spotlight/Tray triggers work on any route.
	externalModalHost bool

	// Footer mode toggle ("研发" / "办公" matching Sidebar.tsx), synced with Workbench/Settings
	officeMode atomic.Bool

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
	rowsCacheArchExp bool
	cachedTreeRows   []treeRow

	// Debounced hover-prefetch state (warms inactive session messages after 220ms hover)
	hoverPrefetchKey     string
	hoverPrefetchSentKey string
	hoverPrefetchCancel  func()

	// Tracks which hover-revealed "⋮" PopoverMenuButton currently has an open menu
	// (keyed by treeRow.Key), keeping the trigger button mounted after the popup
	// overlay backdrop covers the row and drops hover.
	openSessMenuKey string
	openProjMenuKey string
}

func (s *Sidebar) localRev() *state.LocalRev {
	s.revMu.Lock()
	if s.rev == nil {
		s.rev = state.NewLocalRev()
	}
	r := s.rev
	s.revMu.Unlock()
	return r
}

func (s *Sidebar) modalRev() *state.LocalRev {
	s.revMu.Lock()
	if s.modalRevSt == nil {
		s.modalRevSt = state.NewLocalRev()
	}
	r := s.modalRevSt
	s.revMu.Unlock()
	return r
}

func (s *Sidebar) bumpModal() {
	s.modalRev().Bump()
}

func (s *Sidebar) initControlSignals() {
	if s.searchSig == nil {
		s.searchSig = ui.NewSignal(s.searchText).OwnedWrite()
	}
	if s.connFilterSig == nil {
		s.connFilterSig = ui.NewSignal(s.connFilter).OwnedWrite()
	}
	if s.agentFilterSig == nil {
		s.agentFilterSig = ui.NewSignal(s.agentFilter).OwnedWrite()
	}
}

func (s *Sidebar) modalPalette() theme.Palette {
	dark := false
	if s.store != nil {
		dark = s.store.DarkSig().Get()
	}
	return theme.For(dark)
}

func (s *Sidebar) modalSnapshot(c *ui.Context) sidebarSnapshot {
	if s.store != nil {
		_ = s.store.SessionsSig().Get()
		_ = s.store.SidebarSig().Get()
		_ = s.store.ActiveSessionSig().Get()
		_ = s.store.PluginsSig().Get()
		_ = s.store.DarkSig().Get()
	}
	return s.snapshot(uiTimeNow(c))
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
	sb := &Sidebar{
		store:            store,
		client:           client,
		cb:               cb,
		rev:              state.NewLocalRev(),
		modalRevSt:       state.NewLocalRev(),
		connFilter:       "all",
		agentFilter:      "all",
		expandedProjects: make(map[string]bool),
		selectedSessions: make(map[string]bool),
	}
	return sb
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
	if s.searchEl.Valid() {
		s.searchEl.Focus()
	}
	if s.cb.OnFocusSearch != nil {
		s.cb.OnFocusSearch()
	}
}

// SetExternalModalHost configures whether the parent Workbench invokes RenderModals()
// at the root overlay layer instead of rendering modals inside Sidebar.View().
func (s *Sidebar) SetExternalModalHost(enabled bool) {
	s.externalModalHost = enabled
}

// HasOpenModal reports whether any Sidebar modal dialog is currently visible.
func (s *Sidebar) HasOpenModal() bool {
	return s.appearanceOpen || s.renameOpen ||
		s.AddProjectModalOpen() || s.NewSessionDialogOpen() ||
		s.ForkWorktreeDialogOpen() || s.HandoffDialogOpen() ||
		s.MoveSessionModalOpen() || s.DeleteSessionModalOpen() ||
		s.DeleteProjectModalOpen() || s.BatchConfirmModalOpen()
}

func (s *Sidebar) requestModalRepaint() {
	s.modalRev().Notify()
}

// RenderModals mounts all Sidebar Braun modal dialog watchers at the host overlay layer.
func (s *Sidebar) RenderModals() {
	c := ui.Current()
	if s.store != nil {
		s.store.BindUIContext(c)
	}
	s.modalRev().BindUIContext(c)
	s.renderAppearanceModal()
	s.renderRenameModal()
	s.renderAddProjectModal()
	s.renderNewSessionDialog()
	s.renderForkWorktreeModal()
	s.renderHandoffModal()
	s.renderMoveSessionModal()
	s.renderDeleteSessionModal()
	s.renderDeleteProjectModal()
	s.renderBatchConfirmModal()
}

type sidebarControlMirror struct {
	search string
	conn   string
	agent  string
}

func (s *Sidebar) readControlMirror() sidebarControlMirror {
	m := sidebarControlMirror{conn: "all", agent: "all"}
	if s.store == nil {
		return m
	}
	s.store.Read(func(st *state.State) {
		m.search = st.Sidebar.Search
		if st.Sidebar.ConnectionFilter != "" {
			m.conn = st.Sidebar.ConnectionFilter
		}
		if st.Sidebar.AgentFilter != "" {
			m.agent = st.Sidebar.AgentFilter
		}
	})
	return m
}

func (s *Sidebar) bindControlMirror() {
	s.initControlSignals()
	apply := func(m sidebarControlMirror) {
		s.searchText = m.search
		if s.searchSig.Peek() != m.search {
			s.searchSig.Set(m.search)
		}
		s.connFilter = m.conn
		if s.connFilterSig.Peek() != m.conn {
			s.connFilterSig.Set(m.conn)
		}
		s.agentFilter = m.agent
		if s.agentFilterSig.Peek() != m.agent {
			s.agentFilterSig.Set(m.agent)
		}
	}
	apply(s.readControlMirror())
	if s.store != nil {
		ui.Watch(func() sidebarControlMirror {
			_ = s.store.SidebarSig().Get()
			return s.readControlMirror()
		}, func(cur, _ sidebarControlMirror) {
			apply(cur)
		})
	}
}

func (s *Sidebar) trackSidebarSignals() {
	s.localRev().Track()
	if s.store != nil {
		_ = s.store.SessionsSig().Get()
		_ = s.store.SidebarSig().Get()
		_ = s.store.ActiveSessionSig().Get()
		_ = s.store.PluginsSig().Get()
		_ = s.store.ConnectionSig().Get()
		_ = s.store.DarkSig().Get()
	}
}

func (s *Sidebar) reactivePalette() theme.Palette {
	dark := false
	if s.store != nil {
		dark = s.store.DarkSig().Get()
	}
	return theme.For(dark)
}

// View renders the smoothly collapsible sidebar chassis, session tree, and inline modals.
func (s *Sidebar) View() {
	c := ui.Current()
	if s.store != nil {
		s.store.BindUIContext(c)
	}
	s.localRev().BindUIContext(c)
	s.bindControlMirror()

	curW := ui.AnimateTo(func() float32 {
		if s.store == nil {
			return theme.SidebarWidth
		}
		_ = s.store.SidebarSig().Get()
		var collapsed bool
		s.store.Read(func(st *state.State) {
			collapsed = st.Sidebar.Collapsed
		})
		if collapsed {
			return 0
		}
		return theme.SidebarWidth
	}, ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut})

	shown := ui.NewMemo(func() bool {
		return curW.Get() >= 4
	})

	shell := ui.Box().
		Key("sidebar-shell").
		Style(
			style.Height(style.Fill),
			style.Overflow(style.ClipX),
			style.NoShrink(true),
			style.Width(func() style.Length { return style.Px(curW.Get()) }),
			style.Dynamic(func() style.Attr {
				if !shown.Get() {
					return style.Attr{}
				}
				p := s.reactivePalette()
				return style.Of(
					style.Background(p.SidebarBg),
					style.BorderWidth(0, 1, 0, 0),
					style.BorderColor(p.Border),
				)
			}),
		)

	shell.Children(func() {
		ui.Show(shown, func() {
			ui.Column().
				Style(style.Width(theme.SidebarWidth), style.Height(style.Fill), style.NoShrink(true)).
				Children(func() {
					s.renderControlsHeader(c)
					s.renderTreeList(c)
					s.renderConnectionFooter(c)
				})
		})
	})

	// Inline Braun modals rendered via ui.DialogBase (zero layout shift).
	if !s.externalModalHost {
		s.RenderModals()
	}
}

// ViewPeekContent renders the full interactive session rail body inside a floating
// Hover-Peek overlay when the main sidebar is collapsed (matching Sidebar.tsx isPeekingDesktop).
func (s *Sidebar) ViewPeekContent() {
	c := ui.Current()
	if s.store != nil {
		s.store.BindUIContext(c)
	}
	s.localRev().BindUIContext(c)
	s.bindControlMirror()

	ui.Column().
		Key("sidebar-peek-body").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).
		Children(func() {
			s.renderControlsHeader(c)
			s.renderTreeList(c)
			s.renderConnectionFooter(c)
		})
}

func (s *Sidebar) renderControlsHeader(c *ui.Context) {
	ui.Column().
		Style(
			style.Width(style.Fill),
			style.Padding(12, 10, 10, 10),
			style.Gap(8),
			style.NoShrink(true),
			style.BorderWidth(0, 0, 1, 0),
			style.BorderColor(theme.ColorBorder),
		).
		Children(func() {
			// Row 0: Search well + "+" New Project button
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				var well ui.Element
				well = ui.Row().
					Style(
						style.Grow(1),
						style.MinWidth(0),
						style.Height(32),
						style.Padding(0, 8),
						style.Gap(6),
						style.Align(style.Center),
						style.Radius(8),
						style.Background(theme.ColorCardBg),
						style.BorderWidth(1),
						style.Dynamic(func() style.Attr {
							p := s.reactivePalette()
							borderCol := p.Border
							if well.Valid() && well.FocusWithin() {
								borderCol = p.Orange
							}
							if !p.Dark {
								return style.Of(
									style.BorderColor(borderCol),
									style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: style.RGBA(24, 23, 19, 0.06), Inset: true}),
								)
							}
							return style.Of(style.BorderColor(borderCol), style.Shadow(style.BoxShadow{}))
						}),
					).
					Role(ui.RoleSearch)

				well.Children(func() {
					if ic := theme.Icon("search"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(14), style.TextColor(theme.ColorSubtle), style.NoShrink(true))
					}
					ui.TextInputBase(s.searchSig).
						Placeholder("搜索会话").
						Search().
						OnChange(func() {
							q := s.searchSig.Peek()
							s.searchText = q
							s.store.Update(func(st *state.State) {
								st.Sidebar.Search = q
							})
						}).
						Style(
							style.Grow(1),
							style.MinWidth(0),
							style.FontSize(13),
							style.TextColor(theme.ColorInk),
							style.PlaceholderColor(theme.ColorSubtle),
						).
						Ref(&s.searchEl).
						Label("搜索会话")

					ui.Show(func() bool { return s.searchSig.Get() != "" }, func() {
						clr := ui.ButtonBase().
							Style(
								style.Width(18),
								style.Height(18),
								style.Radius(4),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(theme.ColorWellBg)),
							).
							Label("清空搜索")
						clr.Children(func() {
							if ic := theme.Icon("x"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(11), style.TextColor(theme.ColorMuted))
							}
						})
						clr.OnClick(func() {
							s.searchText = ""
							s.searchSig.Set("")
							s.store.Update(func(st *state.State) {
								st.Sidebar.Search = ""
							})
						})
					}, func() {
						kbdBtn := ui.ButtonBase().Key("sidebar-kbd-btn").
							Style(
								style.Height(20),
								style.Padding(0, 5),
								style.Radius(4),
								style.Background(theme.ColorWellBg),
								style.BorderWidth(1),
								style.BorderColor(theme.ColorBorder),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
							).
							Label("打开快速命令面板").
							Tooltip("快速跳转会话 (Ctrl+K)")
						kbdBtn.Children(func() {
							ui.Text("Ctrl+K").Style(style.FontSize(9.5), style.Font("monospace"), style.TextColor(theme.ColorMuted), style.SingleLine(true))
						})
						kbdBtn.OnClick(func() {
							if s.cb.OnOpenQuickHUD != nil {
								s.cb.OnOpenQuickHUD()
							} else {
								s.FocusSearch()
							}
						})
					})
				})

				addProjLabelFn := func() string {
					s.localRev().Track()
					if s.IsOfficeProfile() {
						return "新建办公空间"
					}
					return "新增项目"
				}
				addBtn := ui.ButtonBase().Key("sidebar-add-project-btn").
					Style(
						style.Width(32),
						style.Height(32),
						style.Radius(8),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Background(theme.ColorCardBg),
						style.BorderWidth(1),
						style.BorderColor(theme.ColorBorder),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
					).
					Label(addProjLabelFn).
					Tooltip(addProjLabelFn)
				addBtn.Children(func() {
					if ic := theme.Icon("plus"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(15), style.TextColor(theme.ColorInk))
					}
				})
				addBtn.OnClick(func() {
					s.triggerAddProject()
				})
			})

			// Row 1: Connection filter dropdown + Agent filter dropdown
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				s.renderConnectionDropdown(c)
				s.renderAgentDropdown(c)
			})

			// Row 2: Quick filter pills + overflow menu button
			ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
				trough := ui.Row().
					Style(
						style.Grow(1),
						style.MinWidth(0),
						style.Padding(2.5),
						style.Gap(1),
						style.Radius(9),
						style.Background(theme.ColorWellBg),
						style.BorderWidth(1),
						style.BorderColor(theme.ColorBorder),
						style.Align(style.Center),
						style.Justify(style.SpaceBetween),
						style.Dynamic(func() style.Attr {
							p := s.reactivePalette()
							if !p.Dark {
								return style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: style.RGBA(24, 23, 19, 0.07), Inset: true})
							}
							return style.Shadow(style.BoxShadow{})
						}),
					).
					Label("会话快速筛选")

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
						pill := pill
						isActive := ui.NewMemo(func() bool {
							if s.store == nil {
								return pill.Filter == state.FilterAll
							}
							_ = s.store.SidebarSig().Get()
							var cur state.SidebarFilter
							s.store.Read(func(st *state.State) {
								cur = st.Sidebar.Filter
							})
							if cur == "" {
								cur = state.FilterAll
							}
							return cur == pill.Filter
						})
						btn := ui.ButtonBase().
							Key("qf:"+string(pill.Filter)).
							Style(
								style.NoShrink(true),
								style.Height(24),
								style.Padding(0, 6),
								style.Radius(6),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.BorderWidth(1),
								style.BorderColor(style.Transparent),
								style.Hover(style.Background(theme.ColorCardHover)),
								style.Dynamic(func() style.Attr {
									p := s.reactivePalette()
									if isActive.Get() {
										if !p.Dark {
											return style.Of(
												style.Background(p.CardBg),
												style.BorderColor(p.BorderStrong),
												style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: style.RGBA(24, 23, 19, 0.08)}),
											)
										}
										return style.Of(
											style.Background(p.CardBg),
											style.BorderColor(p.BorderStrong),
											style.Shadow(style.BoxShadow{}),
										)
									}
									return style.Of(
										style.Background(style.Transparent),
										style.BorderColor(style.Transparent),
										style.Shadow(style.BoxShadow{}),
									)
								}),
							).
							Label(pill.Label).
							Checked(isActive)
						btn.Children(func() {
							ui.Text(pill.Label).Style(
								style.FontSize(10.5),
								style.SingleLine(true),
								style.Dynamic(func() style.Attr {
									p := s.reactivePalette()
									if isActive.Get() {
										return style.Of(style.TextColor(p.Ink), style.FontWeight(600))
									}
									return style.Of(style.TextColor(p.Muted), style.FontWeight(400))
								}),
							)
						})
						btn.OnClick(func() {
							f := pill.Filter
							s.store.Update(func(st *state.State) {
								st.Sidebar.Filter = f
							})
						})
					}
				})

				moreBtn := ui.ButtonBase().
					Style(
						style.Width(24),
						style.Height(28),
						style.Radius(7),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(theme.ColorCardHover)),
					).
					Label("更多操作").
					Tooltip("会话列表操作")
				moreBtn.Children(func() {
					if ic := theme.Icon("more-horizontal"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(15), style.TextColor(theme.ColorMuted), style.Rotate(90))
					}
				})
				moreBtn.PopoverMenuButton(func(m *ui.Menu) {
					snap := s.snapshot(uiTimeNow(c))
					braunApplyMenuStyle(m, theme.For(snap.Dark))
					addProjLabel := "新增项目"
					if s.IsOfficeProfile() {
						addProjLabel = "新建办公空间"
					}
					m.Item(addProjLabel).OnClick(func() {
						s.triggerAddProject()
					})
					batchLabel := "批量管理会话"
					if s.isBatchMode() {
						batchLabel = "退出批量管理"
					}
					m.Item(batchLabel).OnClick(func() {
						s.toggleBatchMode()
					})
					if len(snap.ArchivedSessions) > 0 || snap.Filter == state.FilterArchived {
						archLabel := fmt.Sprintf("查看已归档 (%d)", len(snap.ArchivedSessions))
						if snap.Filter == state.FilterArchived {
							archLabel = "返回活跃会话"
						}
						m.Item(archLabel).OnClick(func() {
							nextFilter := state.FilterArchived
							if snap.Filter == state.FilterArchived {
								nextFilter = state.FilterAll
							}
							s.store.Update(func(st *state.State) {
								st.Sidebar.Filter = nextFilter
							})
						})
					}
					m.Separator()
					m.Item("刷新最后活动时间").OnClick(func() {
						s.refreshSessionActivity()
					})
					m.Item("全部标记已读").OnClick(func() {
						s.markAllRead()
					})
					m.Item("刷新会话列表").OnClick(func() {
						s.refreshSessions()
					})
					m.Separator()
					m.Item("折叠全部项目").OnClick(func() {
						keys := make([]string, 0, len(snap.Projects))
						for _, proj := range snap.Projects {
							if proj.Key != "" {
								keys = append(keys, proj.Key)
							}
						}
						s.store.SetAllProjectsCollapsed(keys, true)
					})
					m.Item("展开全部项目").OnClick(func() {
						keys := make([]string, 0, len(snap.Projects))
						for _, proj := range snap.Projects {
							if proj.Key != "" {
								keys = append(keys, proj.Key)
							}
						}
						s.store.SetAllProjectsCollapsed(keys, false)
					})
				}, braunPopoverMenuButtonOptions(theme.Adaptive()))
			})

			// Optional archived filter banner (1:1 SessionRail.tsx:1323-1337)
			ui.Show(func() bool {
				if s.store == nil {
					return false
				}
				_ = s.store.SidebarSig().Get()
				var f state.SidebarFilter
				s.store.Read(func(st *state.State) { f = st.Sidebar.Filter })
				return f == state.FilterArchived
			}, func() {
				ui.Row().Key("sidebar-archived-banner").
					Style(
						style.Width(style.Fill),
						style.Padding(5, 8),
						style.Radius(8),
						style.Background(theme.ColorWellBg),
						style.BorderWidth(1),
						style.BorderColor(theme.ColorBorder),
						style.Align(style.Center),
						style.Justify(style.SpaceBetween),
					).
					Children(func() {
						ui.Text(func() string {
							s.trackSidebarSignals()
							snap := s.snapshot(uiTimeNow(c))
							return fmt.Sprintf("已归档会话 (%d)", len(snap.ArchivedSessions))
						}).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(theme.ColorMuted), style.SingleLine(true))

						exitBtn := ui.ButtonBase().Key("sidebar-archived-exit").
							Style(
								style.Height(22),
								style.Padding(0, 7),
								style.Radius(5),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(theme.ColorCardHover)),
							).
							Label("返回活跃")
						exitBtn.Children(func() {
							ui.Text("返回活跃").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(theme.ColorOrange), style.SingleLine(true))
						})
						exitBtn.OnClick(func() {
							s.store.Update(func(st *state.State) {
								st.Sidebar.Filter = state.FilterAll
							})
						})
					})
			})

			// Batch management toolbar (1:1 SessionRail.tsx:1365-1417)
			ui.Show(func() bool {
				s.localRev().Track()
				return s.isBatchMode()
			}, func() {
				ui.Dynamic(func() {
					s.trackSidebarSignals()
					snap := s.snapshot(uiTimeNow(c))
					p := theme.For(snap.Dark)
					s.renderBatchToolbar(p, &snap)
				})
			})
		})
}

func (s *Sidebar) renderConnectionDropdown(c *ui.Context) {
	sel := ui.SelectBase(s.connFilterSig)
	sel.Trigger.
		Style(
			style.Grow(1),
			style.MinWidth(0),
			style.Height(28),
			style.Padding(0, 8),
			style.Gap(4),
			style.Radius(7),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorBorder),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
		).
		Label("按连接筛选").
		Tooltip("按连接筛选").
		Children(func() {
			ui.Text(func() string {
				s.trackSidebarSignals()
				val := s.connFilterSig.Get()
				snap := s.snapshot(uiTimeNow(c))
				return findOptionLabel(snap.ConnectionOptions, val)
			}).Style(style.FontSize(12), style.TextColor(theme.ColorInk), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(theme.ColorMuted), style.NoShrink(true))
			}
		})

	sel.Popup(func(panel ui.Element) {
		snap := s.snapshot(uiTimeNow(c))
		p := theme.For(snap.Dark)
		shadow := style.RGBA(18, 19, 24, 0.16)
		if p.Dark {
			shadow = style.RGBA(0, 0, 0, 0.50)
		}
		panel.Style(
			style.Margin(4, 0, 0, 0),
			style.MinWidth(140),
			style.Padding(4),
			style.Radius(10),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 24, Spread: -4, Color: shadow}),
		)
		curVal := s.connFilterSig.Peek()
		for _, opt := range snap.ConnectionOptions {
			opt := opt
			selected := curVal == opt.Value
			attrs := []style.Attr{
				style.Padding(6, 9),
				style.Radius(6),
				style.Gap(6),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(p.CardHover)),
				style.Focused(style.Background(p.CardHover)),
			}
			if selected {
				attrs = append(attrs, style.Background(p.SelectedBg))
			}
			item := sel.Item(opt.Value).Style(attrs...)
			item.Children(func() {
				txtAttrs := []style.Attr{style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1)}
				if selected {
					txtAttrs = append(txtAttrs, style.FontWeight(600), style.TextColor(p.Orange))
				}
				ui.Text(opt.Label).Style(txtAttrs...)
				if selected {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Orange), style.NoShrink(true))
					}
				}
			})
		}
	})

	sel.Trigger.OnChange(func() {
		val := s.connFilterSig.Peek()
		s.connFilter = val
		s.store.Update(func(st *state.State) {
			if val == "all" {
				st.Sidebar.ConnectionFilter = ""
			} else {
				st.Sidebar.ConnectionFilter = val
			}
		})
		_ = s.store.SaveUIPrefs()
	})
}

func (s *Sidebar) renderAgentDropdown(c *ui.Context) {
	sel := ui.SelectBase(s.agentFilterSig)
	sel.Trigger.
		Style(
			style.Grow(1),
			style.MinWidth(0),
			style.Height(28),
			style.Padding(0, 8),
			style.Gap(5),
			style.Radius(7),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorBorder),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(theme.ColorCardHover), style.BorderColor(theme.ColorBorderStrong)),
		).
		Label("按 Agent 筛选").
		Tooltip("按 Agent 类型筛选").
		Children(func() {
			ui.Dynamic(func() {
				val := s.agentFilterSig.Get()
				p := s.reactivePalette()
				if val != "all" {
					if bmp := theme.AgentBrandBitmap(val, p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
					}
				} else if ic := theme.Icon("sparkles"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted), style.NoShrink(true))
				}
			})
			ui.Text(func() string {
				s.trackSidebarSignals()
				val := s.agentFilterSig.Get()
				snap := s.snapshot(uiTimeNow(c))
				return findOptionLabel(snap.AgentOptions, val)
			}).Style(style.FontSize(12), style.TextColor(theme.ColorInk), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(theme.ColorMuted), style.NoShrink(true))
			}
		})

	sel.Popup(func(panel ui.Element) {
		snap := s.snapshot(uiTimeNow(c))
		p := theme.For(snap.Dark)
		shadow := style.RGBA(18, 19, 24, 0.16)
		if p.Dark {
			shadow = style.RGBA(0, 0, 0, 0.50)
		}
		panel.Style(
			style.Margin(4, 0, 0, 0),
			style.MinWidth(156),
			style.Padding(4),
			style.Radius(10),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 24, Spread: -4, Color: shadow}),
		)
		curVal := s.agentFilterSig.Peek()
		for _, opt := range snap.AgentOptions {
			opt := opt
			selected := curVal == opt.Value
			attrs := []style.Attr{
				style.Padding(6, 9),
				style.Radius(6),
				style.Gap(7),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(p.CardHover)),
				style.Focused(style.Background(p.CardHover)),
			}
			if selected {
				attrs = append(attrs, style.Background(p.SelectedBg))
			}
			item := sel.Item(opt.Value).Style(attrs...)
			item.Children(func() {
				if opt.Value != "all" {
					if bmp := theme.AgentBrandBitmap(opt.Value, p.Dark); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.NoShrink(true))
					}
				} else if ic := theme.Icon("sparkles"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted), style.NoShrink(true))
				}
				txtAttrs := []style.Attr{style.FontSize(12), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1)}
				if selected {
					txtAttrs = append(txtAttrs, style.FontWeight(600), style.TextColor(p.Orange))
				}
				ui.Text(opt.Label).Style(txtAttrs...)
				if selected {
					if ic := theme.Icon("check"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Orange), style.NoShrink(true))
					}
				}
			})
		}
	})

	sel.Trigger.OnChange(func() {
		val := s.agentFilterSig.Peek()
		s.agentFilter = val
		s.store.Update(func(st *state.State) {
			if val == "all" {
				st.Sidebar.AgentFilter = ""
			} else {
				st.Sidebar.AgentFilter = val
			}
		})
		_ = s.store.SaveUIPrefs()
	})
}

type treeRowRef struct {
	Key  string
	Kind treeRowKind
}

type treeListViewState struct {
	snap  sidebarSnapshot
	now   time.Time
	rows  []treeRow
	refs  []treeRowRef
	byKey map[string]treeRow
}

func (s *Sidebar) renderTreeList(c *ui.Context) {
	treeMemo := ui.NewMemoFunc(func() treeListViewState {
		s.trackSidebarSignals()
		now := uiTimeNow(c)
		snap := s.snapshot(now)
		var rows []treeRow
		if s.rowsCacheValid &&
			s.rowsCacheVer == s.snapCacheVer &&
			s.rowsCacheMinute == s.snapCacheMinute &&
			s.rowsCacheExpRev == s.expandedRev &&
			s.rowsCacheArchExp == s.archivedExpanded {
			rows = s.cachedTreeRows
		} else {
			rows = flattenTreeRows(&snap, s.expandedProjects, s.archivedExpanded)
			s.cachedTreeRows = rows
			s.rowsCacheVer = s.snapCacheVer
			s.rowsCacheMinute = s.snapCacheMinute
			s.rowsCacheExpRev = s.expandedRev
			s.rowsCacheArchExp = s.archivedExpanded
			s.rowsCacheValid = true
		}
		byKey := make(map[string]treeRow, len(rows))
		refs := make([]treeRowRef, len(rows))
		for i, r := range rows {
			byKey[r.Key] = r
			refs[i] = treeRowRef{Key: r.Key, Kind: r.Kind}
		}
		return treeListViewState{snap: snap, now: now, rows: rows, refs: refs, byKey: byKey}
	}, nil)

	rowsMemo := ui.NewMemoFunc(func() []treeRowRef {
		return treeMemo.Get().refs
	}, nil)

	ui.List(rowsMemo, func(r treeRowRef) string { return r.Key }, func(ref treeRowRef, _ ui.ListRow) {
		rowKey := ref.Key
		initialRow := treeMemo.Peek().byKey[rowKey]
		switch ref.Kind {
		case rowPinnedHeader:
			s.renderSectionHeading(treeMemo, rowKey, initialRow)
		case rowPinnedSession:
			s.renderSessionRow(c, treeMemo, rowKey, initialRow, false, true)
		case rowProjectsHeader:
			s.renderProjectsSectionHeading(treeMemo, rowKey, initialRow)
		case rowProjectHeader:
			s.renderProjectHeader(c, treeMemo, rowKey, initialRow)
		case rowProjectSession:
			s.renderSessionRow(c, treeMemo, rowKey, initialRow, true, false)
		case rowProjectExpandMore:
			s.renderExpandMoreRow(treeMemo, rowKey, initialRow)
		case rowBotsHeader:
			s.renderBotsHeader(treeMemo, rowKey, initialRow)
		case rowBotSession:
			s.renderSessionRow(c, treeMemo, rowKey, initialRow, true, false)
		case rowArchivedHeader:
			s.renderArchivedHeader(treeMemo, rowKey, initialRow)
		case rowArchivedSession:
			s.renderArchivedSessionRow(c, treeMemo, rowKey, initialRow)
		case rowEmptyState:
			ui.Column().
				Style(style.Width(style.Fill), style.Padding(24, 12), style.Align(style.Center), style.Gap(6)).
				Children(func() {
					if ic := theme.Icon("chat"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(18), style.TextColor(theme.ColorSubtle))
					}
					ui.Text(func() string {
						st := treeMemo.Get()
						if r, ok := st.byKey[rowKey]; ok {
							return r.Label
						}
						return initialRow.Label
					}).Style(style.FontSize(12), style.TextColor(theme.ColorMuted))
				})
		}
	}).Style(style.Grow(1), style.Width(style.Fill), style.Padding(4, 6, 12, 6), style.Gap(2)).Label("会话列表")
}

// renderConnectionFooter renders the bottom connection status + developer/office mode pill
// matching frontend/src/components/Sidebar.tsx (.workspace-connection).
func (s *Sidebar) renderConnectionFooter(c *ui.Context) {
	ui.Dynamic(func() {
		s.localRev().Track()
		if s.store != nil {
			_ = s.store.ConnectionSig().Get()
			_ = s.store.DarkSig().Get()
		}
		snap := s.snapshot(uiTimeNow(c))
		p := theme.For(snap.Dark)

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

		ui.Row().
			Key("sidebar-connection-footer").
			Style(
				style.Width(style.Fill),
				style.Height(34),
				style.Padding(0, 12),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.BorderColor(p.Border),
				style.Background(p.SidebarBg),
				style.NoShrink(true),
				style.BorderWidth(1, 0, 0, 0),
			).
			Children(func() {
				ui.Row().
					Style(style.Gap(6), style.Align(style.Center)).
					Role(ui.RoleStatus).
					Label(statusText).
					Tooltip(tip).
					Children(func() {
						theme.StatusDot(dotColor, 6.5)
						ui.Text(statusText).
							Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					})

				isOffice := s.IsOfficeProfile()
				modeLabel := "研发"
				modeIcon := "code"
				modeTip := "当前为研发模式（点击切换办公模式）"
				if isOffice {
					modeLabel = "办公"
					modeIcon = "briefcase"
					modeTip = "当前为办公模式（点击切换研发模式）"
				}
				modeAttrs := []style.Attr{
					style.Height(22),
					style.Padding(0, 8),
					style.Gap(4),
					style.Align(style.Center),
					style.Radius(99),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
				}
				if isOffice {
					modeAttrs = append(modeAttrs, style.Background(p.OrangeSoft), style.BorderColor(p.Orange.Alpha(0.35)))
				}
				modeBtn := ui.ButtonBase().
					Key("sidebar-mode-pill").
					Style(modeAttrs...).
					Label(modeLabel).
					Tooltip(modeTip)
				modeBtn.Children(func() {
					fg := p.Muted
					if isOffice {
						fg = p.Orange
					}
					if ic := theme.Icon(modeIcon); ic != nil {
						ui.Icon(ic).Style(style.FontSize(11), style.TextColor(fg))
					}
					ui.Text(modeLabel).
						Style(style.FontSize(10.5), style.FontWeight(550), style.TextColor(fg), style.SingleLine(true))
				})
				modeBtn.OnClick(func() {
					nextMode := "office"
					if isOffice {
						nextMode = "developer"
					}
					s.SetAppProfile(nextMode)
					if s.cb.OnAppProfileChange != nil {
						s.cb.OnAppProfileChange(nextMode)
					} else {
						s.persistAppProfileAsync(nextMode)
					}
				})
			})
	})
}

func (s *Sidebar) renderSectionHeading(treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	ui.Dynamic(func() {
		st := treeMemo.Get()
		row := initialRow
		if cur, ok := st.byKey[rowKey]; ok {
			row = cur
		}
		p := theme.For(st.snap.Dark)
		ui.Row().
			Style(
				style.Width(style.Fill),
				style.Padding(8, 6, 4, 6),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.BorderColor(p.Border),
				style.Margin(0, 0, 2, 0),
				style.BorderWidth(0, 0, 1, 0),
			).
			Children(func() {
				ui.Text(row.Label).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				ui.Textf("%d", row.Count).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
			})
	})
}

func (s *Sidebar) renderProjectsSectionHeading(treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	ui.Dynamic(func() {
		st := treeMemo.Get()
		row := initialRow
		if cur, ok := st.byKey[rowKey]; ok {
			row = cur
		}
		snap := &st.snap
		p := theme.For(snap.Dark)
		title := row.Label
		if s.IsOfficeProfile() {
			title = "工作空间"
		}
		ui.Row().
			Style(
				style.Width(style.Fill),
				style.Padding(8, 6, 4, 6),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.BorderColor(p.Border),
				style.Margin(0, 0, 2, 0),
				style.BorderWidth(0, 0, 1, 0),
			).
			Children(func() {
				ui.Text(title).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))

				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					if snap.BotProjectCount > 0 {
						toggleLabel := "隐藏 Bot"
						toggleTip := "隐藏已注册为 Bot 的项目（可在左侧 Bot 标签查看）"
						if snap.HideBotProjects {
							toggleLabel = fmt.Sprintf("显示 Bot (%d)", snap.BotProjectCount)
							toggleTip = "显示已注册为 Bot 的项目目录"
						}
						btn := ui.ButtonBase().Key("sidebar-toggle-hide-bots").
							Style(
								style.Height(18),
								style.Padding(0, 4),
								style.Radius(4),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
								style.Hover(style.Background(p.CardHover), style.TextColor(p.Ink)),
							).
							Label(toggleLabel).
							Tooltip(toggleTip)
						btn.Children(func() {
							ui.Text(toggleLabel).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
						})
						btn.OnClick(func() {
							s.store.SetHideBotProjects(!snap.HideBotProjects)
						})
					}
					ui.Textf("%d", row.Count).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
				})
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

type projectDragPayload struct {
	Key    string
	Pinned bool
}

func (s *Sidebar) renderProjectHeader(c *ui.Context, treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	if initialRow.Project == nil {
		return
	}
	projKey := initialRow.Project.Key

	lookupLive := func(track bool) (*sidebarSnapshot, *projectGroup, bool) {
		var st treeListViewState
		if track {
			st = treeMemo.Get()
		} else {
			st = treeMemo.Peek()
		}
		row, ok := st.byKey[rowKey]
		if !ok || row.Project == nil {
			return &st.snap, initialRow.Project, initialRow.Expanded
		}
		return &st.snap, row.Project, row.Expanded
	}

	hoveredSig := ui.NewSignal(false).OwnedWrite()
	menuOpenSig := ui.NewSignal(false).OwnedWrite()
	draggingSig := ui.NewSignal(false).OwnedWrite()
	dragOverSig := ui.NewSignal(false).OwnedWrite()

	ui.Watch(menuOpenSig.Get, func(open, _ bool) {
		if open {
			s.openProjMenuKey = rowKey
		} else if s.openProjMenuKey == rowKey {
			s.openProjMenuKey = ""
		}
	})
	ui.OnCleanup(func() {
		if s.openProjMenuKey == rowKey {
			s.openProjMenuKey = ""
		}
	})

	projMenu := func(m *ui.Menu) {
		snap, proj, _ := lookupLive(false)
		p := theme.For(snap.Dark)
		braunApplyMenuStyle(m, p)

		ap, matchedKey, _ := lookupProjectAppearanceWithKey(snap.ProjectAppearances, snap.Agents, proj)
		if matchedKey == "" {
			matchedKey = proj.Key
		}
		isGlobalOffice := s.IsOfficeProfile()
		isOfficeProj := isGlobalOffice || proj.IsOffice
		wtEnabled := worktreePluginEnabled(snap.EnabledPlugins, isOfficeProj)
		canDeleteProj := !(strings.HasPrefix(proj.Key, "unmarked:") && proj.TotalSessions == 0 && len(proj.Sessions) == 0)

		if proj.MatchedBot != nil {
			botID := proj.MatchedBot.ID
			m.Item("打开 Bot 工作台").OnClick(func() {
				s.openBotWorkbench(botID)
			})
		}
		m.Item("新建会话").OnClick(func() {
			s.triggerNewSession(proj.newSessionTarget())
		})
		if !isOfficeProj && wtEnabled && strings.TrimSpace(proj.Workspace) != "" {
			m.Item("在新 Worktree 中新建会话").OnClick(func() {
				s.OpenNewSessionDialogWithWorktree(proj.newSessionTarget())
			})
		}
		pinProjLabel := "置顶项目"
		if proj.Pinned {
			pinProjLabel = "取消置顶项目"
		}
		m.Item(pinProjLabel).OnClick(func() {
			s.togglePinProject(proj)
		})
		if !strings.HasPrefix(proj.Key, "unmarked:") {
			m.Item("重命名项目").OnClick(func() {
				s.openRenameProject(proj)
			})
		}
		m.Item("自定义图标与颜色").OnClick(func() {
			s.openAppearanceModal(proj, matchedKey, ap)
		})
		if !isGlobalOffice {
			modeLbl := "切换为办公模式"
			if proj.IsOffice {
				modeLbl = "切换为研发模式"
			}
			m.Item(modeLbl).OnClick(func() {
				s.toggleProjectOfficeMode(proj, !proj.IsOffice)
			})
		}
		if strings.TrimSpace(proj.Workspace) != "" {
			ws := strings.TrimSpace(proj.Workspace)
			m.Item("复制项目路径").OnClick(func() {
				c.WriteClipboard(ws)
				s.store.PushToast("已复制项目路径："+ws, state.ToastSuccess, 2500*time.Millisecond)
			})
			m.Item("在文件管理器中打开").OnClick(func() {
				s.openProjectInExplorer(proj, snap)
			})
		}
		if canDeleteProj {
			m.Separator()
			m.Item("删除项目").Danger().OnClick(func() {
				s.OpenDeleteProjectModal(proj)
			})
		}
	}

	outer := ui.Row().
		Style(
			style.Width(style.Fill),
			style.Height(33),
			style.Padding(0, 3, 0, 5),
			style.Gap(2),
			style.Radius(8),
			style.Align(style.Center),
			style.Margin(3, 0, 0, 0),
			style.Dynamic(func() style.Attr {
				p := s.reactivePalette()
				attrs := []style.Attr{
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.Border),
				}
				if dragOverSig.Get() {
					attrs = append(attrs, style.BorderWidth(2, 1, 1, 1), style.BorderColor(p.Orange))
				} else if hoveredSig.Get() || menuOpenSig.Get() {
					attrs = append(attrs, style.Background(p.CardHover), style.BorderColor(p.BorderStrong))
				}
				if draggingSig.Get() {
					attrs = append(attrs, style.Opacity(0.55))
				} else {
					attrs = append(attrs, style.Opacity(1))
				}
				return style.Of(attrs...)
			}),
		).
		OnHover(func(in bool) {
			hoveredSig.Set(in)
		}).
		OnDragOver(func(v projectDragPayload, over bool) {
			dragOverSig.Set(over && v.Key != projKey)
		}).
		OnDrop(func(v projectDragPayload, _ ui.Point) {
			dragOverSig.Set(false)
			if v.Key != projKey {
				snap, _, _ := lookupLive(false)
				s.reorderProject(v.Key, projKey, snap)
			}
		}).
		PopoverMenu(projMenu)

	showHoverActions := ui.NewMemo(func() bool {
		return hoveredSig.Get() || menuOpenSig.Get()
	})

	outer.Children(func() {
		// Subtle color indicator strip when a custom tint color is configured.
		ui.Dynamic(func() {
			snap, proj, _ := lookupLive(true)
			p := theme.For(snap.Dark)
			ap, _, _ := lookupProjectAppearanceWithKey(snap.ProjectAppearances, snap.Agents, proj)
			tintColorName := ap.Color
			if tintColorName == "" {
				tintColorName = glassIconDefaultColor(ap.Icon)
			}
			tint := theme.ProjectTintColor(tintColorName, p.Dark)
			if tint.A > 0 {
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Left(0),
					style.Top(7),
					style.Width(2.5),
					style.Height(19),
					style.Background(tint),
					style.Radius(0, 2, 2, 0),
				)
			}
		})

		// Left main toggle button (chevron + folder art/icon + project label + inline badges + count)
		toggleBtn := ui.ButtonBase().
			Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Gap(4), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label(func() string {
				_, proj, _ := lookupLive(true)
				return proj.Label
			}).
			Tooltip(func() string {
				_, proj, _ := lookupLive(true)
				return proj.Label + "（可拖拽调整顺序）"
			}).
			DragFrom(func() any {
				_, proj, _ := lookupLive(false)
				return projectDragPayload{Key: proj.Key, Pinned: proj.Pinned}
			}).
			OnDragging(func(dragging bool) {
				draggingSig.Set(dragging)
			}).
			PopoverMenu(projMenu)

		toggleBtn.Children(func() {
			ui.Dynamic(func() {
				snap, proj, expanded := lookupLive(true)
				p := theme.For(snap.Dark)
				ap, _, _ := lookupProjectAppearanceWithKey(snap.ProjectAppearances, snap.Agents, proj)
				tintColorName := ap.Color
				if tintColorName == "" {
					tintColorName = glassIconDefaultColor(ap.Icon)
				}
				tint := theme.ProjectTintColor(tintColorName, p.Dark)
				isGlobalOffice := s.IsOfficeProfile()

				chevName := "chevron-right"
				if expanded {
					chevName = "chevron-down"
				}
				if ic := theme.Icon(chevName); ic != nil {
					ui.Icon(ic).Style(style.FontSize(11), style.TextColor(p.Subtle), style.NoShrink(true))
				}

				// Custom 3D glass icon, custom Lucide/vector project icon, OR tinted default folder SVG
				renderProjectIcon(p, ap, tint, expanded, 16, 14.5)

				// Project name (shrink-to-ellipsis) + inline compact badges (Bot / 办公 / Machine)
				ui.Row().
					Style(style.Grow(1), style.MinWidth(0), style.Gap(3), style.Align(style.Center)).
					Children(func() {
						ui.Text(proj.Label).
							Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))

						if proj.MatchedBot != nil {
							botBg := style.RGBA(99, 102, 241, 0.14)
							botFg := style.Hex("#4f46e5")
							if p.Dark {
								botBg = style.RGBA(99, 102, 241, 0.25)
								botFg = style.Hex("#a5b4fc")
							}
							botTip := "已注册为 Bot"
							if name := strings.TrimSpace(proj.MatchedBot.Name); name != "" {
								botTip = "已注册为 Bot：" + name
							}
							ui.Box().
								Style(style.Padding(1, 5), style.Radius(4), style.Background(botBg), style.NoShrink(true)).Tooltip(botTip).
								Children(func() {
									ui.Text("Bot").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(botFg), style.SingleLine(true))
								})
						}

						if !isGlobalOffice && proj.IsOffice {
							officeBg := style.RGBA(14, 165, 233, 0.14)
							officeFg := style.Hex("#0369a1")
							if p.Dark {
								officeBg = style.RGBA(14, 165, 233, 0.24)
								officeFg = style.Hex("#7dd3fc")
							}
							ui.Box().
								Style(style.Padding(1, 5), style.Radius(4), style.Background(officeBg), style.NoShrink(true)).Tooltip("办公空间模式（已隐藏 Git / 终端 / 数据库等开发工具）").
								Children(func() {
									ui.Text("办公").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(officeFg), style.SingleLine(true))
								})
						}

						if proj.RemoteLabel != "" {
							ui.Box().
								Style(style.Padding(1, 5), style.Radius(4), style.Background(p.WellBg), style.NoShrink(true)).Tooltip(proj.RemoteLabel).
								Children(func() {
									ui.Text(proj.RemoteLabel).
										Style(style.FontSize(10.5), style.FontWeight(550), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(64))
								})
						}
					})

				ui.Textf("%d", proj.TotalSessions).
					Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
				if proj.Pinned {
					if ic := theme.Icon("pin"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(10.5), style.TextColor(p.Orange), style.NoShrink(true))
					}
				}
			})
		})

		toggleBtn.OnClick(func() {
			snap, proj, _ := lookupLive(false)
			currentlyCollapsed := snap.CollapsedProjects[proj.Key]
			s.store.SetProjectCollapsed(proj.Key, !currentlyCollapsed)
		})

		// Hover-revealed quick actions: Bot jump button (if matched) + overflow menu ("⋮").
		// Placed BEFORE keyed plusBtn so plusBtn stays pinned at its exact right-edge X coordinate and identity.
		// Keep mounted while menuOpenSig is true so the popup overlay backdrop covering outer does not unmount projMoreBtn.
		ui.Show(showHoverActions, func() {
			ui.Show(func() bool {
				_, proj, _ := lookupLive(true)
				return proj.MatchedBot != nil
			}, func() {
				botLabelFn := func() string {
					_, proj, _ := lookupLive(true)
					botName := proj.Label
					if proj.MatchedBot != nil && strings.TrimSpace(proj.MatchedBot.Name) != "" {
						botName = strings.TrimSpace(proj.MatchedBot.Name)
					}
					return "打开 Bot 工作台：" + botName
				}
				botBtn := ui.ButtonBase().Key("proj-bot:"+projKey).
					Style(
						style.Width(20),
						style.Height(22),
						style.Radius(5),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.Background(theme.ColorWellBg)),
					).
					Label(botLabelFn).
					Tooltip(botLabelFn)
				botBtn.Children(func() {
					if ic := theme.Icon("bot"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(12.5),
							style.TextColor(style.LightDark(style.Hex("#4f46e5"), style.Hex("#a5b4fc"))),
						)
					}
				})
				botBtn.OnClick(func() {
					_, proj, _ := lookupLive(false)
					if proj.MatchedBot != nil {
						s.openBotWorkbench(proj.MatchedBot.ID)
					}
				})
			})

			projMoreBtn := ui.ButtonBase().Key("proj-more:"+projKey).
				Style(
					style.Width(20),
					style.Height(22),
					style.Radius(5),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Hover(style.Background(theme.ColorWellBg)),
					style.When(menuOpenSig, style.Background(theme.ColorWellBg)),
				).
				Label(func() string {
					_, proj, _ := lookupLive(true)
					return "项目操作 " + proj.Label
				}).
				Tooltip("项目菜单")
			projMoreBtn.Children(func() {
				if ic := theme.Icon("more-horizontal"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(12), style.TextColor(theme.ColorMuted), style.Rotate(90))
				}
			})
			btnOpts := braunPopoverMenuButtonOptions(theme.Adaptive())
			btnOpts.Open = menuOpenSig
			projMoreBtn.PopoverMenuButton(projMenu, btnOpts)
		})

		// Right "+" quick create session button (stationary key & right-edge position)
		plusBtn := ui.ButtonBase().Key("proj-plus:"+projKey).
			Style(
				style.Width(20),
				style.Height(22),
				style.Radius(6),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
				style.Hover(style.Background(theme.ColorWellBg)),
			).
			Label(func() string {
				_, proj, _ := lookupLive(true)
				return "在 " + proj.Label + " 中新建会话"
			}).
			Tooltip("新建会话")
		plusBtn.Children(func() {
			if ic := theme.Icon("plus"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(13), style.TextColor(theme.ColorMuted))
			}
		})
		plusBtn.OnClick(func() {
			_, proj, _ := lookupLive(false)
			s.triggerNewSession(proj.newSessionTarget())
		})
	})
}

func (s *Sidebar) renderSessionRow(c *ui.Context, treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow, indented, pinned bool) {
	lookupLive := func(track bool) (*sidebarSnapshot, api.Session, time.Time) {
		var st treeListViewState
		if track {
			st = treeMemo.Get()
		} else {
			st = treeMemo.Peek()
		}
		if row, ok := st.byKey[rowKey]; ok && row.Session.ID != "" {
			return &st.snap, row.Session, st.now
		}
		return &st.snap, initialRow.Session, st.now
	}

	initialSessKey := initialRow.Session.Key()

	hoveredSig := ui.NewSignal(false).OwnedWrite()
	menuOpenSig := ui.NewSignal(false).OwnedWrite()
	draggingSig := ui.NewSignal(false).OwnedWrite()

	var prefetchCancel func()
	cancelPrefetch := func() {
		if prefetchCancel != nil {
			prefetchCancel()
			prefetchCancel = nil
		}
	}

	ui.Watch(menuOpenSig.Get, func(open, _ bool) {
		if open {
			s.openSessMenuKey = rowKey
		} else if s.openSessMenuKey == rowKey {
			s.openSessMenuKey = ""
		}
	})
	ui.OnCleanup(func() {
		cancelPrefetch()
		if s.openSessMenuKey == rowKey {
			s.openSessMenuKey = ""
		}
		if draggingSig.Peek() {
			s.store.SetActiveSessionDrag(nil)
		}
	})

	sessMenu := func(m *ui.Menu) {
		if s.isBatchMode() {
			return
		}
		snap, sess, _ := lookupLive(false)
		p := theme.For(snap.Dark)
		braunApplyMenuStyle(m, p)

		sessKey := sess.Key()
		isPinned := pinned || snap.SessionPins[sessKey]
		agentKind := sess.AgentID
		if ag, ok := snap.Agents[sess.AgentID]; ok && ag.Kind != "" {
			agentKind = ag.Kind
		}
		canonKind := canonicalAgentKind(agentKind)
		officeSess := isSessionOfficeMode(snap.OfficeProjectKeys, snap.OfficeProjectWorkspaces, s.IsOfficeProfile(), sess)
		wtEnabled := worktreePluginEnabled(snap.EnabledPlugins, officeSess)
		isBusy := sess.Status == "running" || sess.Status == "waiting_approval"

		pinLabel := "置顶"
		if isPinned {
			pinLabel = "取消置顶"
		}
		m.Item(pinLabel).OnClick(func() {
			s.togglePinSession(sess, !isPinned)
		})
		m.Item("重命名").OnClick(func() {
			s.openRenameSession(sess)
		})
		m.Item("标记已读").OnClick(func() {
			s.markSessionRead(sessKey)
		})
		m.Item("引用到输入框").OnClick(func() {
			s.quoteSessionToComposer(sess)
		})
		if !officeSess {
			m.Item("复制会话 ID").OnClick(func() {
				c.WriteClipboard(sess.ID)
				s.store.PushToast("已复制会话 ID", state.ToastSuccess, 2200*time.Millisecond)
			})
		}
		if ws := strings.TrimSpace(sess.Workspace); ws != "" {
			m.Item("复制工作区路径").OnClick(func() {
				c.WriteClipboard(ws)
				s.store.PushToast("已复制工作区路径", state.ToastSuccess, 2200*time.Millisecond)
			})
		}
		if canMoveSessionProject(sess, snap.Agents) {
			tip := ""
			if isBusy {
				tip = "会话空闲后可移动项目"
			}
			m.Item("移动到其他项目").Disabled(isBusy).Tooltip(tip).OnClick(func() {
				s.OpenMoveSessionModal(sess)
			})
		}

		// Fork / Context-Branch menu items (1:1 SessionRail.tsx:378-448)
		if canonKind != "grok" {
			m.Separator()
			switch {
			case canonKind == "antigravity":
				if officeSess {
					m.Item("续写新对话").OnClick(func() {
						s.contextBranchSession(sess)
					})
				} else if wtEnabled && strings.TrimSpace(sess.Workspace) != "" {
					m.Submenu("分叉", func(sub *ui.Menu) {
						sub.Item("创建聊天分支（续写新对话）").OnClick(func() {
							s.contextBranchSession(sess)
						})
						sub.Item("在新 Worktree 中分叉").OnClick(func() {
							s.OpenForkWorktreeDialog(sess)
						})
					})
				} else {
					m.Item("分叉（创建聊天分支）").OnClick(func() {
						s.contextBranchSession(sess)
					})
				}
			case officeSess:
				m.Item("复制为新对话").OnClick(func() {
					s.forkSessionChatBranch(sess)
				})
			case !wtEnabled || strings.TrimSpace(sess.Workspace) == "":
				m.Item("分叉（创建聊天分支）").OnClick(func() {
					s.forkSessionChatBranch(sess)
				})
			default:
				m.Submenu("分叉", func(sub *ui.Menu) {
					sub.Item("创建聊天分支").OnClick(func() {
						s.forkSessionChatBranch(sess)
					})
					sub.Item("在新 Worktree 中分叉").OnClick(func() {
						s.OpenForkWorktreeDialog(sess)
					})
				})
			}
		}

		// Handoff to other Agent (1:1 SessionRail.tsx:907-923 & HandoffDialog.tsx)
		if !officeSess && (canonKind == "codex" || canonKind == "hermes" || canonKind == "antigravity") {
			targets := sessionHandoffTargets(sess, snap.Agents, snap.EnabledPlugins)
			canHandoff := sess.Status == "idle" && len(targets) > 0
			tip := ""
			if len(targets) == 0 {
				tip = "同一环境暂无可用的目标 Agent"
			} else if sess.Status != "idle" {
				tip = "会话空闲后可转交"
			}
			m.Item("转交其他 Agent").Disabled(!canHandoff).Tooltip(tip).OnClick(func() {
				s.OpenHandoffDialog(sess)
			})
		}

		// Archive / Unarchive (1:1 SessionRail.tsx:284-309)
		if sess.Archived {
			m.Item("取消归档").OnClick(func() {
				s.unarchiveSession(sess)
			})
		} else if !isBusy {
			m.Item("归档").OnClick(func() {
				s.archiveSession(sess)
			})
		}

		m.Separator()
		m.Item("删除").Danger().OnClick(func() {
			s.requestDeleteSession(sess, officeSess)
		})
	}

	outer := ui.Row().
		Style(
			style.Width(style.Fill),
			style.MinHeight(34),
			style.Padding(0, 4, 0, 0),
			style.Gap(2),
			style.Radius(8),
			style.Align(style.Center),
			style.Dynamic(func() style.Attr {
				snap, sess, _ := lookupLive(true)
				p := theme.For(snap.Dark)
				active := snap.ActiveSessionKey == sess.Key()
				batchMode := s.isBatchMode()
				showHover := hoveredSig.Get() || (!batchMode && menuOpenSig.Get())
				dragging := draggingSig.Get()

				attrs := []style.Attr{
					style.BorderWidth(1),
				}
				if active {
					attrs = append(attrs, style.Background(p.CardActive), style.BorderColor(p.BorderStrong))
					if !p.Dark {
						attrs = append(attrs, style.Shadow(
							style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: style.RGBA(255, 255, 255, 0.85), Inset: true},
							style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(24, 23, 19, 0.08)},
						))
					} else {
						attrs = append(attrs, style.Shadow(style.BoxShadow{}))
					}
				} else if showHover {
					attrs = append(attrs, style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.75)), style.Shadow(style.BoxShadow{}))
				} else if sess.Status == "running" {
					attrs = append(attrs, style.Background(p.BlueSoft), style.BorderColor(p.Blue.Alpha(0.28)), style.Shadow(style.BoxShadow{}))
				} else {
					attrs = append(attrs, style.Background(style.Transparent), style.BorderColor(style.Transparent), style.Shadow(style.BoxShadow{}))
				}
				if dragging {
					attrs = append(attrs, style.Opacity(0.55))
				} else {
					attrs = append(attrs, style.Opacity(1))
				}
				return style.Of(attrs...)
			}),
		).
		OnHover(func(in bool) {
			hoveredSig.Set(in)
			cancelPrefetch()
			if in && s.cb.OnPrefetchSession != nil {
				snap, sess, _ := lookupLive(false)
				sk := sess.Key()
				if !s.isBatchMode() && snap.ActiveSessionKey != sk && s.hoverPrefetchSentKey != sk {
					s.hoverPrefetchKey = sk
					s.hoverPrefetchSentKey = ""
					agentID, sessID := sess.AgentID, sess.ID
					prefetchCancel = c.After(220*time.Millisecond, func() {
						prefetchCancel = nil
						if !hoveredSig.Peek() || s.isBatchMode() {
							return
						}
						curSnap, curSess, _ := lookupLive(false)
						curKey := curSess.Key()
						if curKey != sk || curSnap.ActiveSessionKey == sk {
							return
						}
						if s.hoverPrefetchSentKey != sk {
							s.hoverPrefetchSentKey = sk
							s.cb.OnPrefetchSession(agentID, sessID)
						}
					})
				}
			} else if !in && s.hoverPrefetchKey == initialSessKey {
				s.hoverPrefetchKey = ""
			}
		}).
		PopoverMenu(sessMenu)

	showActionsMemo := ui.NewMemo(func() bool {
		s.localRev().Track()
		return !s.isBatchMode() && (hoveredSig.Get() || menuOpenSig.Get())
	})

	outer.Children(func() {
		// Active Braun orange left accent rail
		ui.Show(func() bool {
			snap, sess, _ := lookupLive(true)
			return snap.ActiveSessionKey == sess.Key() && !s.isBatchMode()
		}, func() {
			ui.Box().
				Style(
					style.Position(style.Absolute),
					style.Left(0),
					style.Top(7),
					style.Width(3),
					style.Height(20),
					style.Background(theme.ColorOrange),
					style.Radius(0, 3, 3, 0),
				)
		})

		// Batch selection checkbox
		ui.Show(func() bool {
			s.localRev().Track()
			return s.isBatchMode()
		}, func() {
			chkBtn := ui.ButtonBase().Key("sess-chk:"+initialSessKey).
				Style(
					style.Width(22),
					style.Height(22),
					style.Margin(0, 0, 0, 4),
					style.Radius(5),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).
				Checked(func() bool {
					s.localRev().Track()
					_, sess, _ := lookupLive(true)
					return s.isBatchSelected(sess.Key())
				}).
				Label(func() string {
					_, sess, _ := lookupLive(true)
					return "选择会话 " + displaySessionTitle(sess)
				})

			chkBtn.Children(func() {
				ui.Box().
					Style(
						style.Width(14),
						style.Height(14),
						style.Radius(3.5),
						style.BorderWidth(1.2),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Dynamic(func() style.Attr {
							s.localRev().Track()
							snap, sess, _ := lookupLive(true)
							p := theme.For(snap.Dark)
							if s.isBatchSelected(sess.Key()) {
								return style.Of(style.Background(p.Orange), style.BorderColor(p.Orange))
							}
							return style.Of(style.Background(p.CardBg), style.BorderColor(p.BorderStrong))
						}),
					).
					Children(func() {
						ui.Show(func() bool {
							s.localRev().Track()
							_, sess, _ := lookupLive(true)
							return s.isBatchSelected(sess.Key())
						}, func() {
							if ic := theme.Icon("check"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(10), style.TextColor(style.Hex("#FFFFFF")))
							}
						})
					})
			})
			chkBtn.OnClick(func() {
				_, sess, _ := lookupLive(false)
				s.toggleBatchSelect(sess.Key())
			})
		})

		buildDragPayload := func() state.SessionDragPayload {
			snap, sess, _ := lookupLive(false)
			agentKind := sess.AgentID
			if ag, ok := snap.Agents[sess.AgentID]; ok && ag.Kind != "" {
				agentKind = ag.Kind
			}
			return state.SessionDragPayload{
				Key:         sess.Key(),
				AgentID:     sess.AgentID,
				ID:          sess.ID,
				Title:       displaySessionTitle(sess),
				AgentKind:   agentKind,
				ProjectName: sess.ProjectName,
			}
		}

		rowBtn := ui.ButtonBase().Key("sess-row-btn:"+initialSessKey).
			Style(
				style.Grow(1),
				style.MinWidth(0),
				style.MinHeight(32),
				style.Gap(7),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Dynamic(func() style.Attr {
					s.localRev().Track()
					padLeft := float32(9)
					if indented {
						padLeft = 14
					}
					if s.isBatchMode() {
						padLeft = 4
					}
					return style.Padding(5, 4, 5, padLeft)
				}),
			).
			Label(func() string {
				_, sess, _ := lookupLive(true)
				return displaySessionTitle(sess)
			}).
			Tooltip(func() string {
				_, sess, _ := lookupLive(true)
				return displaySessionTitle(sess)
			}).
			DragFrom(func() any {
				if s.isBatchMode() {
					return nil
				}
				return buildDragPayload()
			}).
			OnDragging(func(dragging bool) {
				draggingSig.Set(dragging)
				if dragging {
					cp := buildDragPayload()
					s.store.SetActiveSessionDrag(&cp)
				} else {
					s.store.SetActiveSessionDrag(nil)
				}
			}).
			PopoverMenu(sessMenu)

		rowBtn.Children(func() {
			ui.Dynamic(func() {
				snap, sess, _ := lookupLive(true)
				p := theme.For(snap.Dark)
				sessKey := sess.Key()
				active := snap.ActiveSessionKey == sessKey
				isUnread := snap.UnreadSessions[sessKey]
				title := displaySessionTitle(sess)

				agentKind := sess.AgentID
				if ag, ok := snap.Agents[sess.AgentID]; ok && ag.Kind != "" {
					agentKind = ag.Kind
				}

				// Agent brand bitmap
				if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(15), style.Height(15), style.Radius(3), style.NoShrink(true))
				} else if ic := theme.Icon("chat"); ic != nil {
					ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted), style.NoShrink(true))
				}

				// Session title + optional git worktree badge
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					titleAttrs := []style.Attr{
						style.FontSize(12.5),
						style.TextColor(p.Ink),
						style.SingleLine(true),
						style.Ellipsis("…"),
					}
					if active {
						titleAttrs = append(titleAttrs, style.FontWeight(600))
					}
					ui.Text(title).Style(titleAttrs...)
					if br := strings.TrimSpace(sess.WorktreeBranch); br != "" {
						ui.Row().Style(style.Gap(3), style.Align(style.Center)).Children(func() {
							if ic := theme.Icon("git-branch"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(9.5), style.TextColor(p.Subtle), style.NoShrink(true))
							}
							ui.Text(br).Style(style.FontSize(9.5), style.Font("monospace"), style.TextColor(p.Subtle), style.SingleLine(true), style.Ellipsis("…"))
						})
					}
				})

				// Live status / unread indicators (always visible even on hover)
				if sess.Status == "running" || sess.Status == "waiting_approval" || sess.Status == "error" || isUnread {
					ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						switch sess.Status {
						case "running":
							renderRunningEqualizer(p)
						case "waiting_approval":
							theme.StatusDot(p.Amber, 7)
						case "error":
							theme.StatusDot(p.Red, 7)
						}
						if isUnread {
							theme.StatusDot(p.Blue, 7)
						}
					})
				}
			})
		})

		rowBtn.OnClick(func() {
			snap, sess, _ := lookupLive(false)
			sessKey := sess.Key()
			if s.isBatchMode() {
				s.toggleBatchSelect(sessKey)
			} else {
				s.store.SetActiveSession(sess.AgentID, sess.ID)
				if snap.UnreadSessions[sessKey] {
					s.markSessionRead(sessKey)
				}
				if s.cb.OnSelectSession != nil {
					s.cb.OnSelectSession(sess.AgentID, sess.ID)
				}
			}
		})

		// Right trailing cluster: hover quick actions (Pin/Unpin + More Menu) matching SessionRail.tsx,
		// kept mounted while menuOpenSig is true so the popup overlay backdrop dropping hover cannot dismiss the menu;
		// otherwise crisp relative timestamp + subtle pin pip when pinned.
		ui.Show(showActionsMemo, func() {
			ui.Row().Key("sess-actions:"+initialSessKey).Style(style.Gap(1), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				pinBtn := ui.ButtonBase().Key("sess-pin:"+initialSessKey).
					Style(
						style.Width(20),
						style.Height(20),
						style.Radius(5),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(theme.ColorWellBg)),
					).
					Label(func() string {
						snap, sess, _ := lookupLive(true)
						title := displaySessionTitle(sess)
						if pinned || snap.SessionPins[sess.Key()] {
							return "取消置顶 " + title
						}
						return "置顶会话 " + title
					}).
					Tooltip(func() string {
						snap, sess, _ := lookupLive(true)
						if pinned || snap.SessionPins[sess.Key()] {
							return "取消置顶"
						}
						return "置顶会话"
					})
				pinBtn.Children(func() {
					if ic := theme.Icon("pin"); ic != nil {
						ui.Icon(ic).Style(
							style.FontSize(11.5),
							style.TextColor(func() style.Color {
								snap, sess, _ := lookupLive(true)
								p := theme.For(snap.Dark)
								if pinned || snap.SessionPins[sess.Key()] {
									return p.Orange
								}
								return p.Muted
							}),
						)
					}
				})
				pinBtn.OnClick(func() {
					snap, sess, _ := lookupLive(false)
					isPinned := pinned || snap.SessionPins[sess.Key()]
					s.togglePinSession(sess, !isPinned)
				})

				sessMoreBtn := ui.ButtonBase().Key("sess-more:"+initialSessKey).
					Style(
						style.Width(20),
						style.Height(20),
						style.Radius(5),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(theme.ColorWellBg)),
						style.When(menuOpenSig, style.Background(theme.ColorWellBg)),
					).
					Label(func() string {
						_, sess, _ := lookupLive(true)
						return "会话操作 " + displaySessionTitle(sess)
					}).
					Tooltip("更多操作")
				sessMoreBtn.Children(func() {
					if ic := theme.Icon("more-horizontal"); ic != nil {
						ui.Icon(ic).Style(style.FontSize(11.5), style.TextColor(theme.ColorMuted), style.Rotate(90))
					}
				})
				btnOpts := braunPopoverMenuButtonOptions(theme.Adaptive())
				btnOpts.Open = menuOpenSig
				sessMoreBtn.PopoverMenuButton(sessMenu, btnOpts)
			})
		})

		ui.Show(func() bool {
			return !showActionsMemo.Get()
		}, func() {
			ui.Dynamic(func() {
				snap, sess, now := lookupLive(true)
				p := theme.For(snap.Dark)
				sessKey := sess.Key()
				isPinned := pinned || snap.SessionPins[sessKey]
				sessTime := sess.UpdatedAt
				if t := snap.SessionTimes[sessKey]; t != "" {
					sessTime = t
				}
				relTime := formatRelativeTime(sessTime, now)
				if relTime == "" && !(isPinned && !pinned) {
					return
				}
				ui.Row().Style(style.Gap(4), style.Padding(0, 4, 0, 0), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					if isPinned && !pinned {
						if ic := theme.Icon("pin"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(10), style.TextColor(p.Orange))
						}
					}
					if relTime != "" {
						ui.Text(relTime).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true))
					}
				})
			})
		})
	})
}

func (s *Sidebar) renderExpandMoreRow(treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	ui.Dynamic(func() {
		st := treeMemo.Get()
		row := initialRow
		if cur, ok := st.byKey[rowKey]; ok {
			row = cur
		}
		p := theme.For(st.snap.Dark)
		label := fmt.Sprintf("展开更多 (%d)", row.HiddenCount)
		iconName := "chevron-down"
		if row.ShowCollapse {
			label = "收起多余会话"
			iconName = "chevron-up"
		}

		btn := ui.ButtonBase().
			Style(
				style.Width(style.Fill),
				style.Height(28),
				style.Padding(0, 14),
				style.Gap(5),
				style.Radius(7),
				style.Align(style.Center),
				style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(p.CardHover)),
			).
			Label(label)
		btn.Children(func() {
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Muted))
			}
			ui.Text(label).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true))
		})
		btn.OnClick(func() {
			if row.Project == nil {
				return
			}
			if row.ShowCollapse {
				delete(s.expandedProjects, row.Project.Key)
			} else {
				s.expandedProjects[row.Project.Key] = true
			}
			s.expandedRev++
			s.localRev().Bump()
		})
	})
}

func (s *Sidebar) renderBotsHeader(treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	ui.Dynamic(func() {
		st := treeMemo.Get()
		row := initialRow
		if cur, ok := st.byKey[rowKey]; ok {
			row = cur
		}
		p := theme.For(st.snap.Dark)
		btn := ui.ButtonBase().
			Style(
				style.Width(style.Fill),
				style.Height(32),
				style.Padding(0, 6),
				style.Gap(6),
				style.Radius(7),
				style.Margin(6, 0, 0, 0),
				style.BorderColor(p.Border),
				style.Align(style.Center),
				style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
				style.BorderWidth(1, 0, 0, 0),
				style.Hover(style.Background(p.CardHover)),
			).
			Label(row.Label)
		btn.Children(func() {
			chev := "chevron-right"
			if row.Expanded {
				chev = "chevron-down"
			}
			if ic := theme.Icon(chev); ic != nil {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Subtle))
			}
			if ic := theme.Icon("bot"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Violet))
			}
			ui.Text(row.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
		})
		btn.OnClick(func() {
			s.store.Update(func(st *state.State) {
				st.Sidebar.BotsCollapsed = !st.Sidebar.BotsCollapsed
			})
			_ = s.store.SaveUIPrefs()
		})
	})
}

func (s *Sidebar) renderArchivedHeader(treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	ui.Dynamic(func() {
		st := treeMemo.Get()
		row := initialRow
		if cur, ok := st.byKey[rowKey]; ok {
			row = cur
		}
		p := theme.For(st.snap.Dark)
		btn := ui.ButtonBase().Key("sidebar-archived-toggle").
			Style(
				style.Width(style.Fill),
				style.Height(30),
				style.Padding(0, 6),
				style.Gap(6),
				style.Radius(7),
				style.Margin(6, 0, 0, 0),
				style.BorderColor(p.Border),
				style.Align(style.Center),
				style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
				style.BorderWidth(1, 0, 0, 0),
				style.Hover(style.Background(p.CardHover)),
			).
			Label(row.Label)
		btn.Children(func() {
			chev := "chevron-right"
			if row.Expanded {
				chev = "chevron-down"
			}
			if ic := theme.Icon(chev); ic != nil {
				ui.Icon(ic).Style(style.FontSize(12), style.TextColor(p.Subtle))
			}
			ui.Text(row.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
		})
		btn.OnClick(func() {
			s.archivedExpanded = !s.archivedExpanded
			s.localRev().Bump()
		})
	})
}

func (s *Sidebar) renderArchivedSessionRow(c *ui.Context, treeMemo *ui.Memo[treeListViewState], rowKey string, initialRow treeRow) {
	sessKey := initialRow.Session.Key()

	lookupLive := func(track bool) (*sidebarSnapshot, api.Session) {
		var st treeListViewState
		if track {
			st = treeMemo.Get()
		} else {
			st = treeMemo.Peek()
		}
		if cur, ok := st.byKey[rowKey]; ok && cur.Session.ID != "" {
			return &st.snap, cur.Session
		}
		return &st.snap, initialRow.Session
	}

	archMenu := func(m *ui.Menu) {
		snap, sess := lookupLive(false)
		p := theme.For(snap.Dark)
		braunApplyMenuStyle(m, p)
		officeSess := isSessionOfficeMode(snap.OfficeProjectKeys, snap.OfficeProjectWorkspaces, s.IsOfficeProfile(), sess)

		m.Item("取消归档").OnClick(func() {
			s.unarchiveSession(sess)
		})
		if !officeSess {
			m.Item("复制会话 ID").OnClick(func() {
				c.WriteClipboard(sess.ID)
				s.store.PushToast("已复制会话 ID", state.ToastSuccess, 2200*time.Millisecond)
			})
		}
		m.Separator()
		m.Item("删除").Danger().OnClick(func() {
			s.requestDeleteSession(sess, officeSess)
		})
	}

	ui.Dynamic(func() {
		s.localRev().Track()
		snap, sess := lookupLive(true)
		p := theme.For(snap.Dark)
		active := snap.ActiveSessionKey == sessKey
		title := displaySessionTitle(sess)
		sessTime := sess.ArchivedAt
		if sessTime == "" {
			sessTime = snap.SessionTimes[sessKey]
		}
		relTime := formatRelativeTime(sessTime, uiTimeNow(c))
		agentKind := sess.AgentID
		if ag, ok := snap.Agents[sess.AgentID]; ok && ag.Kind != "" {
			agentKind = ag.Kind
		}

		outerAttrs := []style.Attr{
			style.Width(style.Fill),
			style.MinHeight(32),
			style.Padding(0, 4, 0, 0),
			style.Gap(2),
			style.Radius(8),
			style.Align(style.Center),
			style.Opacity(0.78),
			style.BorderWidth(1),
		}
		if active {
			outerAttrs = append(outerAttrs, style.Background(p.CardActive), style.BorderColor(p.BorderStrong))
		} else {
			outerAttrs = append(outerAttrs,
				style.BorderColor(style.Transparent),
				style.Hover(style.Background(p.CardHover), style.BorderColor(p.Border.Alpha(0.7))),
			)
		}
		outer := ui.Row().
			Style(outerAttrs...).
			PopoverMenu(archMenu)

		batchMode := s.isBatchMode()
		outer.Children(func() {
			if batchMode {
				checked := s.isBatchSelected(sessKey)
				chkBg := p.CardBg
				chkBorder := p.BorderStrong
				if checked {
					chkBg = p.Orange
					chkBorder = p.Orange
				}
				chkBtn := ui.ButtonBase().Key("arch-chk:"+sessKey).
					Style(style.Width(22), style.Height(22), style.Margin(0, 0, 0, 4), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Checked(checked).
					Label("选择归档会话 " + title)
				chkBtn.Children(func() {
					ui.Box().Style(style.Width(14), style.Height(14), style.Radius(3.5), style.Background(chkBg), style.BorderWidth(1.2), style.BorderColor(chkBorder), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						if checked {
							if ic := theme.Icon("check"); ic != nil {
								ui.Icon(ic).Style(style.FontSize(10), style.TextColor(style.Hex("#FFFFFF")))
							}
						}
					})
				})
				chkBtn.OnClick(func() {
					s.toggleBatchSelect(sessKey)
				})
			}

			btn := ui.ButtonBase().Key("arch-row:"+sessKey).
				Style(style.Grow(1), style.MinWidth(0), style.MinHeight(30), style.Padding(4, 4, 4, 12), style.Gap(7), style.Align(style.Center), style.Cursor(style.CursorPointer)).
				Label(title).
				Tooltip(title).
				PopoverMenu(archMenu)
			btn.Children(func() {
				if bmp := theme.AgentBrandBitmap(agentKind, p.Dark); bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(style.Width(14), style.Height(14), style.Radius(3), style.NoShrink(true))
				}
				ui.Text(title).Style(style.FontSize(12), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				if relTime != "" {
					ui.Text(relTime).Style(style.FontSize(10.5), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
				}
			})
			btn.OnClick(func() {
				if batchMode {
					s.toggleBatchSelect(sessKey)
				} else {
					s.store.SetActiveSession(sess.AgentID, sess.ID)
					if s.cb.OnSelectSession != nil {
						s.cb.OnSelectSession(sess.AgentID, sess.ID)
					}
				}
			})
		})
	})
}

func (s *Sidebar) collectBatchEligibleSessions(snap *sidebarSnapshot) []api.Session {
	if snap.Filter == state.FilterArchived {
		return snap.ArchivedSessions
	}
	seen := make(map[string]bool)
	var out []api.Session
	add := func(sess api.Session) {
		k := sess.Key()
		if !seen[k] {
			seen[k] = true
			out = append(out, sess)
		}
	}
	for _, sess := range snap.PinnedSessions {
		add(sess)
	}
	for i := range snap.Projects {
		for _, sess := range snap.Projects[i].Sessions {
			add(sess)
		}
	}
	for _, sess := range snap.BotSessions {
		add(sess)
	}
	return out
}

func (s *Sidebar) isBatchMode() bool {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	return s.batchMode
}

func (s *Sidebar) toggleBatchMode() {
	s.batchMu.Lock()
	s.batchMode = !s.batchMode
	s.selectedSessions = make(map[string]bool)
	s.batchMu.Unlock()
	s.localRev().Notify()
}

func (s *Sidebar) isBatchSelected(sessKey string) bool {
	s.batchMu.Lock()
	defer s.batchMu.Unlock()
	return s.selectedSessions[sessKey]
}

func (s *Sidebar) toggleBatchSelect(sessKey string) {
	s.batchMu.Lock()
	if s.selectedSessions == nil {
		s.selectedSessions = make(map[string]bool)
	}
	if s.selectedSessions[sessKey] {
		delete(s.selectedSessions, sessKey)
	} else {
		s.selectedSessions[sessKey] = true
	}
	s.batchMu.Unlock()
	s.localRev().Notify()
}

func (s *Sidebar) setBatchSelectedAll(sessions []api.Session, selectAll bool) {
	s.batchMu.Lock()
	s.selectedSessions = make(map[string]bool, len(sessions))
	if selectAll {
		for _, sess := range sessions {
			s.selectedSessions[sess.Key()] = true
		}
	}
	s.batchMu.Unlock()
	s.localRev().Notify()
}

func (s *Sidebar) exitBatchMode() {
	s.batchMu.Lock()
	s.batchMode = false
	s.selectedSessions = make(map[string]bool)
	s.batchMu.Unlock()
	s.localRev().Notify()
}

func (s *Sidebar) renderBatchToolbar(p theme.Palette, snap *sidebarSnapshot) {
	allSessions := s.collectBatchEligibleSessions(snap)
	s.batchMu.Lock()
	var selected, archivable []api.Session
	for _, sess := range allSessions {
		if s.selectedSessions[sess.Key()] {
			selected = append(selected, sess)
			if !sess.Archived && sess.Status != "running" && sess.Status != "waiting_approval" {
				archivable = append(archivable, sess)
			}
		}
	}
	s.batchMu.Unlock()
	allSelected := len(allSessions) > 0 && len(selected) == len(allSessions)

	ui.Column().Key("sidebar-batch-toolbar").
		Style(style.Width(style.Fill), style.Padding(7, 8), style.Gap(6), style.Radius(8), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				selAllLbl := fmt.Sprintf("全选 (%d/%d)", len(selected), len(allSessions))
				selBtn := ui.ButtonBase().Key("batch-select-all").
					Style(
						style.Height(22),
						style.Padding(0, 5),
						style.Radius(5),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Label("全选会话")
				selBtn.Children(func() {
					ui.Text(selAllLbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
				})
				selBtn.OnClick(func() {
					s.setBatchSelectedAll(allSessions, !allSelected)
				})

				exitBtn := ui.ButtonBase().Key("batch-exit").
					Style(
						style.Height(22),
						style.Padding(0, 6),
						style.Radius(5),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(p.CardHover)),
					).
					Label("退出批量管理")
				exitBtn.Children(func() {
					ui.Text("退出").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
				})
				exitBtn.OnClick(func() {
					s.exitBatchMode()
				})
			})

			ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				if snap.Filter != state.FilterArchived {
					archLbl := fmt.Sprintf("归档 (%d)", len(archivable))
					archAttrs := []style.Attr{
						style.Grow(1),
						style.Height(25),
						style.Radius(6),
						style.Background(p.BlueSoft),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					}
					if len(archivable) == 0 {
						archAttrs = append(archAttrs, style.Opacity(0.45))
					}
					archBtn := ui.ButtonBase().Key("batch-archive-btn").
						Style(archAttrs...).
						Label("批量归档").
						Disabled(len(archivable) == 0)
					archBtn.Children(func() {
						ui.Text(archLbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Blue), style.SingleLine(true))
					})
					archBtn.OnClick(func() {
						if len(archivable) > 0 {
							s.OpenBatchArchiveModal(archivable, len(selected)-len(archivable))
						}
					})
				}

				delLbl := fmt.Sprintf("删除 (%d)", len(selected))
				delAttrs := []style.Attr{
					style.Grow(1),
					style.Height(25),
					style.Radius(6),
					style.Background(p.RedSoft),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if len(selected) == 0 {
					delAttrs = append(delAttrs, style.Opacity(0.45))
				}
				delBtn := ui.ButtonBase().Key("batch-delete-btn").
					Style(delAttrs...).
					Label("批量删除").
					Disabled(len(selected) == 0)
				delBtn.Children(func() {
					ui.Text(delLbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true))
				})
				delBtn.OnClick(func() {
					if len(selected) > 0 {
						s.OpenBatchDeleteModal(selected)
					}
				})
			})
		})
}

// --- Inline Braun Modals ---

func renderProjectIcon(p theme.Palette, ap api.ProjectAppearance, tint style.Color, expanded bool, bmpSize, svgSize float32) {
	if bmp := theme.ProjectArtBitmap(ap.Icon); bmp != nil {
		ui.Image(bmp).Fit(ui.Contain).Style(style.Width(bmpSize), style.Height(bmpSize), style.NoShrink(true))
		return
	}
	col := p.Muted
	if tint.A > 0 {
		col = tint
	}
	if ap.Icon != "" {
		if ic := theme.ProjectIconSVG(ap.Icon); ic != nil {
			ui.Icon(ic).Style(style.FontSize(svgSize), style.TextColor(col), style.NoShrink(true))
			return
		}
	}
	folderIconName := "folder"
	if expanded {
		folderIconName = "folder-open"
	}
	if ic := theme.Icon(folderIconName); ic != nil {
		ui.Icon(ic).Style(style.FontSize(svgSize), style.TextColor(col), style.NoShrink(true))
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
	s.requestModalRepaint()
}

func (s *Sidebar) renderAppearanceModal() {
	renderBraunDialog(
		s.modalRev(),
		func() bool { return s.appearanceOpen },
		nil,
		func() { s.appearanceOpen = false },
		func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(theme.ColorOverlayBackdrop))
			panel.Style(
				style.Width(404),
				style.Padding(18),
				style.Gap(13),
				style.Radius(12),
				style.Background(theme.ColorCardBg),
				style.BorderWidth(1),
				style.BorderColor(theme.ColorBorderStrong),
				style.Dynamic(func() style.Attr {
					p := s.modalPalette()
					return style.Shadow(modalPanelShadow(p.Dark))
				}),
			).Label("自定义图标与颜色")

			ui.Dynamic(func() {
				s.modalRev().Track()
				p := s.modalPalette()

				// Header
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					ui.Text("自定义图标与颜色").Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(p.Ink))
					closeBtn := ui.ButtonBase().
						Style(
							style.Width(26),
							style.Height(26),
							style.Radius(6),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(p.CardHover)),
						).
						Label("关闭外观弹窗")
					closeBtn.Children(func() {
						if ic := theme.Icon("x"); ic != nil {
							ui.Icon(ic).Style(style.FontSize(14), style.TextColor(p.Muted))
						}
					})
					closeBtn.OnClick(func() {
						s.appearanceOpen = false
						s.bumpModal()
					})
				})

				// Preview strip
				tint := theme.ProjectTintColor(s.appearanceColor, p.Dark)
				previewAp := api.ProjectAppearance{Icon: s.appearanceIcon, Color: s.appearanceColor}
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Radius(9), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Align(style.Center)).
					Children(func() {
						renderProjectIcon(p, previewAp, tint, true, 24, 21)
						ui.Text(s.appearanceProjectLbl).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						if tint.A > 0 {
							theme.StatusDot(tint, 9)
						}
					})

				// 6 Glass Folder Icons section
				ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
					ui.Text("项目图标").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						for _, opt := range ProjectIconOptions {
							opt := opt
							selected := s.appearanceIcon == opt.ID
							attrs := []style.Attr{
								style.Grow(1),
								style.Padding(7, 4),
								style.Gap(4),
								style.Radius(8),
								style.Direction(style.Vertical),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
							}
							if selected {
								attrs = append(attrs, style.Background(p.OrangeSoft), style.BorderWidth(1.5), style.BorderColor(p.Orange))
							} else {
								attrs = append(attrs,
									style.Background(p.WellBg),
									style.BorderWidth(1),
									style.BorderColor(p.Border),
									style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
								)
							}
							btn := ui.ButtonBase().
								Key("ap-icon:" + opt.ID).
								Style(attrs...).
								Label(opt.Label).
								Checked(selected)
							btn.Children(func() {
								if bmp := theme.ProjectArtBitmap(opt.ID); bmp != nil {
									ui.Image(bmp).Fit(ui.Contain).Style(style.Width(24), style.Height(24))
								}
								ui.Text(opt.Label).Style(style.FontSize(10.5), style.TextColor(p.Ink), style.SingleLine(true))
							})
							btn.OnClick(func() {
								if s.appearanceIcon == opt.ID {
									s.appearanceIcon = ""
								} else {
									s.appearanceIcon = opt.ID
								}
								s.bumpModal()
							})
						}
					})
				})

				// 8 Popular Lucide Line Icons section (2 rows of 4)
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					ui.Text("线性图标").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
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
						ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							for _, opt := range rowSlice {
								opt := opt
								selected := s.appearanceIcon == opt.ID
								attrs := []style.Attr{
									style.Grow(1),
									style.Padding(6, 4),
									style.Gap(3),
									style.Radius(8),
									style.Direction(style.Vertical),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Cursor(style.CursorPointer),
								}
								if selected {
									attrs = append(attrs, style.Background(p.OrangeSoft), style.BorderWidth(1.5), style.BorderColor(p.Orange))
								} else {
									attrs = append(attrs,
										style.Background(p.WellBg),
										style.BorderWidth(1),
										style.BorderColor(p.Border),
										style.Hover(style.Background(p.CardHover), style.BorderColor(p.BorderStrong)),
									)
								}
								btn := ui.ButtonBase().
									Key("ap-line:" + opt.ID).
									Style(attrs...).
									Label(opt.Label).
									Checked(selected)
								btn.Children(func() {
									if ic := theme.ProjectIconSVG(opt.ID); ic != nil {
										col := iconTint
										if selected && tint.A == 0 {
											col = p.Orange
										}
										ui.Icon(ic).Style(style.FontSize(17), style.TextColor(col))
									}
									ui.Text(opt.Label).Style(style.FontSize(10.5), style.TextColor(p.Ink), style.SingleLine(true))
								})
								btn.OnClick(func() {
									if s.appearanceIcon == opt.ID {
										s.appearanceIcon = ""
									} else {
										s.appearanceIcon = opt.ID
									}
									s.bumpModal()
								})
							}
						})
					}
				})

				// 7 Colors section
				ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
					ui.Text("主题色").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Muted))
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						for _, col := range ProjectColorOptions {
							col := col
							selected := s.appearanceColor == col.ID
							swatchColor := theme.ProjectTintColor(col.ID, p.Dark)
							attrs := []style.Attr{
								style.Width(30),
								style.Height(30),
								style.Radius(15),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Background(swatchColor),
								style.Cursor(style.CursorPointer),
							}
							if selected {
								attrs = append(attrs, style.BorderWidth(2), style.BorderColor(p.Ink))
							} else {
								attrs = append(attrs,
									style.BorderWidth(1),
									style.BorderColor(style.RGBA(0, 0, 0, 0.14)),
									style.Hover(style.BorderWidth(2), style.BorderColor(p.BorderStrong)),
								)
							}
							sw := ui.ButtonBase().
								Key("ap-col:" + col.ID).
								Style(attrs...).
								Label("颜色：" + col.Label).
								Tooltip(col.Label).
								Checked(selected)
							sw.Children(func() {
								if selected {
									if ic := theme.Icon("check"); ic != nil {
										ui.Icon(ic).Style(style.FontSize(14), style.TextColor(style.Hex("#FFFFFF")))
									}
								}
							})
							sw.OnClick(func() {
								if s.appearanceColor == col.ID {
									s.appearanceColor = ""
								} else {
									s.appearanceColor = col.ID
								}
								s.bumpModal()
							})
						}
					})
				})

				// Footer actions
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Margin(2, 0, 0, 0)).Children(func() {
					resetBtn := ui.ButtonBase().
						Style(
							style.Height(30),
							style.Padding(0, 10),
							style.Radius(7),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(p.CardHover)),
						).
						Label("重置默认")
					resetBtn.Children(func() {
						ui.Text("重置默认").Style(style.FontSize(12), style.TextColor(p.Muted))
					})
					resetBtn.OnClick(func() {
						s.saveProjectAppearance(s.appearanceProjectKey, nil)
						s.appearanceOpen = false
						s.bumpModal()
					})

					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						cancelBtn := ui.ButtonBase().
							Style(
								style.Height(30),
								style.Padding(0, 12),
								style.Radius(7),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.Border),
								style.Align(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(p.CardHover)),
							).
							Label("取消")
						cancelBtn.Children(func() {
							ui.Text("取消").Style(style.FontSize(12), style.TextColor(p.Ink))
						})
						cancelBtn.OnClick(func() {
							s.appearanceOpen = false
							s.bumpModal()
						})

						saveBtn := ui.ButtonBase().
							Style(style.Height(30), style.Padding(0, 14), style.Radius(7), style.Background(p.Orange), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("保存外观")
						saveBtn.Children(func() {
							ui.Text("保存").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.SubmitInk))
						})
						saveBtn.OnClick(func() {
							var ap *api.ProjectAppearance
							if s.appearanceIcon != "" || s.appearanceColor != "" {
								ap = &api.ProjectAppearance{
									Icon:  s.appearanceIcon,
									Color: s.appearanceColor,
								}
							}
							s.saveProjectAppearance(s.appearanceProjectKey, ap)
							s.appearanceOpen = false
							s.bumpModal()
						})
					})
				})
			})
		},
	)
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
	s.renameSyncEpoch++
	s.renameOpen = true
	s.requestModalRepaint()
}

func (s *Sidebar) openRenameSession(sess api.Session) {
	s.renameIsProject = false
	s.renameProject = nil
	s.renameSession = sess
	s.renameValue = displaySessionTitle(sess)
	s.renameInputEpoch++
	s.renameSyncEpoch++
	s.renameOpen = true
	s.requestModalRepaint()
}

func (s *Sidebar) renderRenameModal() {
	renderBraunDialog(
		s.modalRev(),
		func() bool { return s.renameOpen },
		nil,
		func() { s.renameOpen = false },
		func(backdrop, panel ui.Element) {
			valSig := syncTextSignal(s.modalRev(), func() (string, uint64) {
				return s.renameValue, s.renameSyncEpoch
			})

			backdrop.Style(style.Background(theme.ColorOverlayBackdrop))
			panel.Style(
				style.Width(332),
				style.Padding(18),
				style.Gap(12),
				style.Radius(12),
				style.Background(theme.ColorCardBg),
				style.BorderWidth(1),
				style.BorderColor(theme.ColorBorderStrong),
			)

			titleFn := func() string {
				s.modalRev().Track()
				if s.renameIsProject {
					return "重命名项目"
				}
				return "重命名会话"
			}
			ui.Text(titleFn).Style(style.FontSize(14.5), style.FontWeight(650), style.TextColor(theme.ColorInk))

			ui.TextInput(valSig).
				Placeholder("输入新名称").
				OnChange(func() {
					s.renameValue = valSig.Peek()
				}).
				OnSubmit(func() {
					s.renameValue = valSig.Peek()
					s.commitRename()
				}).
				Key(s.renameInputEpoch).
				Style(style.Width(style.Fill)).
				AutoFocus().
				Label(titleFn)

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
				cancelBtn := ui.ButtonBase().
					Style(
						style.Height(30),
						style.Padding(0, 12),
						style.Radius(7),
						style.Background(theme.ColorCardBg),
						style.BorderWidth(1),
						style.BorderColor(theme.ColorBorder),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(theme.ColorCardHover)),
					).
					Label("取消重命名")
				cancelBtn.Children(func() {
					ui.Text("取消").Style(style.FontSize(12), style.TextColor(theme.ColorInk))
				})
				cancelBtn.OnClick(func() {
					s.renameOpen = false
					s.bumpModal()
				})

				okBtn := ui.ButtonBase().
					Style(style.Height(30), style.Padding(0, 14), style.Radius(7), style.Background(theme.ColorOrange), style.Align(style.Center), style.Cursor(style.CursorPointer)).
					Label("确认重命名")
				okBtn.Children(func() {
					ui.Text("保存").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(theme.ColorSubmitInk))
				})
				okBtn.OnClick(func() {
					s.renameValue = valSig.Peek()
					s.commitRename()
				})
			})
		},
	)
}

func (s *Sidebar) commitRename() {
	name := strings.TrimSpace(s.renameValue)
	if name == "" {
		s.renameOpen = false
		s.requestModalRepaint()
		return
	}
	if s.renameIsProject && s.renameProject != nil {
		proj := *s.renameProject
		prevProjectNames := make(map[int]string)
		prevSessionNames := make(map[string]string)
		s.store.Update(func(st *state.State) {
			for i := range st.Projects {
				if (proj.CatalogID != "" && st.Projects[i].ID == proj.CatalogID) ||
					st.Projects[i].ID == proj.Key ||
					(proj.ProjectID != "" && st.Projects[i].ProjectID == proj.ProjectID) {
					prevProjectNames[i] = st.Projects[i].ProjectName
					st.Projects[i].ProjectName = name
				}
			}
			for k, sess := range st.Sessions {
				if (proj.ProjectID != "" && sess.ProjectID == proj.ProjectID) || (proj.Workspace != "" && sess.Workspace == proj.Workspace) {
					prevSessionNames[k] = sess.ProjectName
					sess.ProjectName = name
					st.Sessions[k] = sess
				}
			}
		})
		if s.client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				updated, err := s.client.RenameProject(ctx, api.RenameProjectRequest{
					ProjectKey:   proj.CatalogID,
					ProjectID:    proj.ProjectID,
					SourceID:     proj.SourceID,
					ConnectionID: proj.ConnectionID,
					AgentID:      proj.AgentID,
					Workspace:    proj.Workspace,
					Name:         name,
				})
				if err != nil {
					// Roll back optimistic rename on backend error.
					s.store.Update(func(st *state.State) {
						for idx, prevName := range prevProjectNames {
							if idx >= 0 && idx < len(st.Projects) {
								st.Projects[idx].ProjectName = prevName
							}
						}
						for k, prevName := range prevSessionNames {
							if cur, ok := st.Sessions[k]; ok {
								cur.ProjectName = prevName
								st.Sessions[k] = cur
							}
						}
					})
					s.store.PushToast("重命名项目失败："+err.Error(), state.ToastError, 3*time.Second)
					return
				}
				// Apply returned canonical project record and migrate key-indexed metadata if ID changed.
				newKey := strings.TrimSpace(updated.ID)
				oldKey := strings.TrimSpace(proj.Key)
				if newKey != "" || updated.ProjectName != "" {
					prefsChanged := false
					var nextOrder, nextPinned []string
					s.store.Update(func(st *state.State) {
						for i := range st.Projects {
							if (proj.CatalogID != "" && st.Projects[i].ID == proj.CatalogID) ||
								st.Projects[i].ID == oldKey ||
								(proj.ProjectID != "" && st.Projects[i].ProjectID == proj.ProjectID) {
								if newKey != "" {
									st.Projects[i].ID = newKey
								}
								if updated.ProjectID != "" {
									st.Projects[i].ProjectID = updated.ProjectID
								}
								if updated.ProjectName != "" {
									st.Projects[i].ProjectName = updated.ProjectName
								}
							}
						}
						if newKey != "" && oldKey != "" && newKey != oldKey {
							if st.Sidebar.CollapsedProjects != nil && st.Sidebar.CollapsedProjects[oldKey] {
								delete(st.Sidebar.CollapsedProjects, oldKey)
								st.Sidebar.CollapsedProjects[newKey] = true
							}
							if st.PinnedProjects != nil && st.PinnedProjects[oldKey] {
								delete(st.PinnedProjects, oldKey)
								st.PinnedProjects[newKey] = true
								prefsChanged = true
							}
							if st.ProjectAppearances != nil {
								if ap, ok := st.ProjectAppearances[oldKey]; ok {
									delete(st.ProjectAppearances, oldKey)
									st.ProjectAppearances[newKey] = ap
								}
							}
							if st.OfficeProjectKeys != nil && st.OfficeProjectKeys[oldKey] {
								delete(st.OfficeProjectKeys, oldKey)
								st.OfficeProjectKeys[newKey] = true
							}
							for i, ok := range st.ProjectOrder {
								if ok == oldKey {
									st.ProjectOrder[i] = newKey
									prefsChanged = true
								}
							}
							if prefsChanged {
								nextOrder = append([]string(nil), st.ProjectOrder...)
								nextPinned = orderedPinnedProjects(st)
							}
						}
					})
					_ = s.store.SaveUIPrefs()
					if prefsChanged {
						_, _ = s.client.UpdatePreferences(ctx, api.PreferencePatch{
							ProjectOrder:   nextOrder,
							PinnedProjects: nextPinned,
						})
					}
				}
			}()
		}
	} else if !s.renameIsProject && s.renameSession.ID != "" {
		sess := s.renameSession
		prevTitle := sess.Title
		s.store.Update(func(st *state.State) {
			if cur, ok := st.Sessions[sess.Key()]; ok {
				prevTitle = cur.Title
				cur.Title = name
				st.Sessions[sess.Key()] = cur
			}
		})
		if s.client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if _, err := s.client.RenameSession(ctx, sess.ID, sess.AgentID, name); err != nil {
					s.store.Update(func(st *state.State) {
						if cur, ok := st.Sessions[sess.Key()]; ok && cur.Title == name {
							cur.Title = prevTitle
							st.Sessions[sess.Key()] = cur
						}
					})
					s.store.PushToast("重命名会话失败："+err.Error(), state.ToastError, 3*time.Second)
				}
			}()
		}
	}
	s.renameOpen = false
	s.requestModalRepaint()
}

// --- Store & API Actions ---

func (s *Sidebar) triggerAddProject() {
	if s.cb.OnAddProject != nil {
		s.cb.OnAddProject()
		return
	}
	s.OpenAddProjectModal()
}

func (s *Sidebar) triggerNewSession(projectID string) {
	if s.cb.OnNewSession != nil {
		s.cb.OnNewSession(projectID)
		return
	}
	s.OpenNewSessionDialog(projectID)
}

// orderedPinnedProjects builds a deterministic ordered slice of pinned project keys
// (following st.ProjectOrder first, then sorted remaining keys) so Go map randomization
// never scrambles backend pinned_projects order.
func orderedPinnedProjects(st *state.State) []string {
	if st == nil || len(st.PinnedProjects) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(st.PinnedProjects))
	out := make([]string, 0, len(st.PinnedProjects))
	for _, k := range st.ProjectOrder {
		if st.PinnedProjects[k] && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	var rest []string
	for k, v := range st.PinnedProjects {
		if v && !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

func (s *Sidebar) saveProjectAppearance(projectKey string, ap *api.ProjectAppearance) {
	if projectKey == "" {
		return
	}
	var (
		prevAp  api.ProjectAppearance
		hadPrev bool
	)
	s.store.Update(func(st *state.State) {
		if st.ProjectAppearances == nil {
			st.ProjectAppearances = make(map[string]api.ProjectAppearance)
		}
		prevAp, hadPrev = st.ProjectAppearances[projectKey]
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
				s.store.Update(func(st *state.State) {
					if st.ProjectAppearances == nil {
						st.ProjectAppearances = make(map[string]api.ProjectAppearance)
					}
					if hadPrev {
						st.ProjectAppearances[projectKey] = prevAp
					} else {
						delete(st.ProjectAppearances, projectKey)
					}
				})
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
	var (
		wasPinned  bool
		pinnedList []string
	)
	s.store.Update(func(st *state.State) {
		if st.PinnedProjects == nil {
			st.PinnedProjects = make(map[string]bool)
		}
		wasPinned = st.PinnedProjects[proj.Key]
		if wasPinned {
			delete(st.PinnedProjects, proj.Key)
		} else {
			st.PinnedProjects[proj.Key] = true
		}
		pinnedList = orderedPinnedProjects(st)
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			prefs, err := s.client.UpdatePreferences(ctx, api.PreferencePatch{PinnedProjects: pinnedList})
			if err != nil {
				s.store.Update(func(st *state.State) {
					if st.PinnedProjects == nil {
						st.PinnedProjects = make(map[string]bool)
					}
					if wasPinned {
						st.PinnedProjects[proj.Key] = true
					} else {
						delete(st.PinnedProjects, proj.Key)
					}
				})
				s.store.PushToast("更新项目置顶状态失败："+err.Error(), state.ToastError, 3*time.Second)
				return
			}
			s.store.ApplyPreferences(prefs)
		}()
	}
}

func (s *Sidebar) togglePinSession(sess api.Session, pinned bool) {
	key := sess.Key()
	var wasPinned bool
	s.store.Update(func(st *state.State) {
		if st.SessionPins == nil {
			st.SessionPins = make(map[string]bool)
		}
		wasPinned = st.SessionPins[key]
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
				s.store.Update(func(st *state.State) {
					if st.SessionPins == nil {
						st.SessionPins = make(map[string]bool)
					}
					if wasPinned {
						st.SessionPins[key] = true
					} else {
						delete(st.SessionPins, key)
					}
				})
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
	var (
		prevArchived   bool
		prevArchivedAt string
		wasUnread      bool
	)
	s.store.Update(func(st *state.State) {
		if cur, ok := st.Sessions[key]; ok {
			prevArchived = cur.Archived
			prevArchivedAt = cur.ArchivedAt
			cur.Archived = true
			cur.ArchivedAt = time.Now().UTC().Format(time.RFC3339)
			st.Sessions[key] = cur
		}
		wasUnread = st.UnreadSessions[key]
		delete(st.UnreadSessions, key)
	})
	if s.client == nil {
		s.store.PushToast("已归档并释放内存，Token 统计保留", state.ToastSuccess, 2500*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if updated, err := s.client.ArchiveSession(ctx, sess.ID, sess.AgentID, true); err != nil {
			s.store.Update(func(st *state.State) {
				if cur, ok := st.Sessions[key]; ok {
					cur.Archived = prevArchived
					cur.ArchivedAt = prevArchivedAt
					st.Sessions[key] = cur
				}
				if wasUnread {
					if st.UnreadSessions == nil {
						st.UnreadSessions = make(map[string]bool)
					}
					st.UnreadSessions[key] = true
				}
			})
			s.store.PushToast("归档会话失败："+err.Error(), state.ToastError, 3*time.Second)
		} else {
			if updated.ID != "" {
				updated.Archived = true
				s.store.UpsertSession(updated)
			}
			s.store.PushToast("已归档并释放内存，Token 统计保留", state.ToastSuccess, 2500*time.Millisecond)
		}
	}()
}

func (s *Sidebar) unarchiveSession(sess api.Session) {
	key := sess.Key()
	var (
		prevArchived   bool
		prevArchivedAt string
	)
	s.store.Update(func(st *state.State) {
		if cur, ok := st.Sessions[key]; ok {
			prevArchived = cur.Archived
			prevArchivedAt = cur.ArchivedAt
			cur.Archived = false
			cur.ArchivedAt = ""
			st.Sessions[key] = cur
		}
	})
	if s.client == nil {
		s.store.PushToast("已取消归档", state.ToastSuccess, 2500*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if updated, err := s.client.ArchiveSession(ctx, sess.ID, sess.AgentID, false); err != nil {
			s.store.Update(func(st *state.State) {
				if cur, ok := st.Sessions[key]; ok {
					cur.Archived = prevArchived
					cur.ArchivedAt = prevArchivedAt
					st.Sessions[key] = cur
				}
			})
			s.store.PushToast("取消归档失败："+err.Error(), state.ToastError, 3*time.Second)
		} else {
			if updated.ID != "" {
				updated.Archived = false
				updated.ArchivedAt = ""
				s.store.UpsertSession(updated)
			}
			s.store.PushToast("已取消归档", state.ToastSuccess, 2500*time.Millisecond)
		}
	}()
}

// SetAppProfile synchronizes the global work profile ("developer" | "office") into Sidebar.
func (s *Sidebar) SetAppProfile(mode string) {
	if s == nil {
		return
	}
	s.officeMode.Store(strings.EqualFold(strings.TrimSpace(mode), "office"))
	s.localRev().Notify()
	s.modalRev().Notify()
}

// AppProfile returns the canonical global work profile ("developer" or "office").
func (s *Sidebar) AppProfile() string {
	if s != nil && s.officeMode.Load() {
		return "office"
	}
	return "developer"
}

// IsOfficeProfile reports whether the global work profile is currently "office".
func (s *Sidebar) IsOfficeProfile() bool {
	return s != nil && s.officeMode.Load()
}

func (s *Sidebar) persistAppProfileAsync(mode string) {
	if s == nil || s.client == nil {
		return
	}
	norm := "developer"
	if strings.EqualFold(strings.TrimSpace(mode), "office") {
		norm = "office"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := s.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Configs: map[string]map[string]any{
				"app-profile": {
					"mode": norm,
				},
			},
		})
		if err != nil && s.store != nil {
			s.store.PushToast("保存工作模式失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
		}
	}()
}

func (s *Sidebar) requestDeleteSession(sess api.Session, officeSess bool) {
	s.openDeleteSessionModal(sess, officeSess)
}

func (s *Sidebar) quoteSessionToComposer(sess api.Session) {
	ref := state.ComposerSessionRef{
		Key:     sess.Key(),
		AgentID: sess.AgentID,
		ID:      sess.ID,
		Title:   displaySessionTitle(sess),
	}
	if s.cb.OnQuoteSession != nil {
		s.cb.OnQuoteSession(ref)
		return
	}
	added := s.store.AddComposerSessionRef(ref)
	if added {
		s.store.PushToast("已引用会话："+ref.Title, state.ToastSuccess, 2500*time.Millisecond)
	} else {
		s.store.PushToast("该会话已在引用列表中", state.ToastInfo, 2*time.Second)
	}
}

func (s *Sidebar) toggleProjectOfficeMode(proj *projectGroup, enabled bool) {
	if proj == nil {
		return
	}
	keys, workspaces := s.store.SetProjectOfficeMode(proj.Key, proj.Workspace, enabled)
	if enabled {
		s.store.PushToast("已将「"+proj.Label+"」切换为办公模式", state.ToastSuccess, 2500*time.Millisecond)
	} else {
		s.store.PushToast("已将「"+proj.Label+"」切换为研发模式", state.ToastSuccess, 2500*time.Millisecond)
	}
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_, err := s.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{
					"office-workspace-mode": {
						"projects": map[string]any{
							"keys":       keys,
							"workspaces": workspaces,
						},
					},
				},
			})
			if err != nil {
				s.store.PushToast("保存项目模式失败："+err.Error(), state.ToastWarning, 3*time.Second)
			}
		}()
	}
}

func (s *Sidebar) openProjectInExplorer(proj *projectGroup, snap *sidebarSnapshot) {
	if proj == nil || strings.TrimSpace(proj.Workspace) == "" || s.client == nil {
		return
	}
	ws := strings.TrimSpace(proj.Workspace)
	effConn := effectiveProjectConnectionID(proj, snap.Agents)
	sampleSessID := ""
	if len(proj.Sessions) > 0 {
		sampleSessID = proj.Sessions[0].ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := s.client.OpenSystemFile(ctx, ws, "open", sampleSessID, effConn); err != nil {
			s.store.PushToast("打开目录失败："+err.Error(), state.ToastError, 3*time.Second)
		}
	}()
}

func (s *Sidebar) reorderProject(sourceKey, targetKey string, snap *sidebarSnapshot) {
	if sourceKey == "" || targetKey == "" || sourceKey == targetKey {
		return
	}
	var baseOrder []string
	for i := range snap.Projects {
		baseOrder = append(baseOrder, snap.Projects[i].Key)
	}
	nextOrder := moveProjectInOrder(baseOrder, sourceKey, targetKey)
	var prevOrder []string
	s.store.Update(func(st *state.State) {
		prevOrder = append([]string(nil), st.ProjectOrder...)
		st.ProjectOrder = nextOrder
	})
	if s.client != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			prefs, err := s.client.UpdatePreferences(ctx, api.PreferencePatch{ProjectOrder: nextOrder})
			if err != nil {
				s.store.Update(func(st *state.State) {
					st.ProjectOrder = prevOrder
				})
				s.store.PushToast("更新项目排序失败："+err.Error(), state.ToastError, 3*time.Second)
				return
			}
			s.store.ApplyPreferences(prefs)
		}()
	}
}

func (s *Sidebar) refreshSessionActivity() {
	if s.client == nil {
		s.refreshSessions()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := s.client.RefreshSessionActivity(ctx, "")
		if err != nil {
			s.store.PushToast("刷新最后活动时间失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			return
		}
		if res.Updated > 0 {
			s.store.PushToast(fmt.Sprintf("已更新 %d 个会话的最后活动时间", res.Updated), state.ToastSuccess, 3*time.Second)
		} else {
			s.store.PushToast("最后活动时间已是最新", state.ToastSuccess, 2500*time.Millisecond)
		}
		s.refreshSessions()
	}()
}

func (s *Sidebar) deleteSession(sess api.Session) {
	key := sess.Key()
	var (
		prevSess   api.Session
		hadSess    bool
		wasPinned  bool
		wasUnread  bool
		prevActive string
	)
	s.store.Update(func(st *state.State) {
		prevSess, hadSess = st.Sessions[key]
		wasPinned = st.SessionPins[key]
		wasUnread = st.UnreadSessions[key]
		prevActive = st.ActiveSessionKey
		delete(st.Sessions, key)
		delete(st.SessionPins, key)
		delete(st.UnreadSessions, key)
		if st.ActiveSessionKey == key {
			st.ActiveSessionKey = ""
		}
	})
	if s.client == nil {
		s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.client.DeleteSession(ctx, sess.ID, sess.AgentID, api.DeleteSessionOptions{}); err != nil {
			s.store.Update(func(st *state.State) {
				if hadSess {
					if st.Sessions == nil {
						st.Sessions = make(map[string]api.Session)
					}
					st.Sessions[key] = prevSess
				}
				if wasPinned {
					if st.SessionPins == nil {
						st.SessionPins = make(map[string]bool)
					}
					st.SessionPins[key] = true
				}
				if wasUnread {
					if st.UnreadSessions == nil {
						st.UnreadSessions = make(map[string]bool)
					}
					st.UnreadSessions[key] = true
				}
				if prevActive == key && st.ActiveSessionKey == "" {
					st.ActiveSessionKey = key
				}
			})
			s.store.PushToast("删除会话失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			return
		}
		s.store.PushToast("会话已删除", state.ToastInfo, 2500*time.Millisecond)
	}()
}

// renderRunningEqualizer draws the crisp 3-bar animated blue activity equalizer
// matching original WebView's running session indicator (`| | |` in orig_02_chat.png).
// Drawn directly on GPU via ui.Box.Draw + AnimationFrameRate(5) so running sessions
// NEVER trigger full Workbench View() rebuilds every 220ms.
func renderRunningEqualizer(p theme.Palette) {
	col := p.Blue
	ui.Box().
		Style(style.Width(10.2), style.Height(12), style.NoShrink(true)).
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
