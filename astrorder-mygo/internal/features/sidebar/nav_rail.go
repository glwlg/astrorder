package sidebar

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const collapsedPrimaryNavLimit = 4

// inboxIconSVG provides the crisp Lucide inbox glyph when "inbox" is not yet in
// the shared embedded theme icon registry.
var inboxIconSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 16 12 14 15 10 15 8 12 2 12"/><path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z"/></svg>`))

type navDestination struct {
	id             string
	route          state.Route
	subTab         string
	label          string
	skeuoIcon      string
	fallbackSVG    string
	tooltip        string
	pluginID       string // empty means core destination (always visible)
	defaultEnabled bool   // visibility before plugin catalog/settings hydrate
}

// primaryNavDestinations mirrors frontend/src/components/Sidebar.tsx and
// plugins/official/*/plugin.json 1:1 (exact order, labels, and Braun Skeuo icons).
var primaryNavDestinations = []navDestination{
	{id: "chat", route: state.RouteChat, subTab: "", label: "会话", skeuoIcon: "chat", fallbackSVG: "chat", tooltip: "会话工作区 (Ctrl+1)"},
	{id: "noosphere", route: state.RouteNoosphere, subTab: state.NoosphereTabPulse, label: "识海", skeuoIcon: "noosphere", fallbackSVG: "orbit", tooltip: "识海 · 个人认知中枢与脉络 (Ctrl+2)", pluginID: "workspace-noosphere", defaultEnabled: false},
	{id: "bots", route: state.RouteCollab, subTab: state.CollabTabBots, label: "Bot", skeuoIcon: "bot", fallbackSVG: "bot", tooltip: "Bot · 专职机器人"},
	{id: "inbox", route: state.RouteInbox, subTab: "", label: "待办", skeuoIcon: "inbox", fallbackSVG: "inbox", tooltip: "待办收件箱 (Ctrl+3)"},
	{id: "monitor", route: state.RouteOps, subTab: state.OpsTabMonitor, label: "矩阵", skeuoIcon: "monitor", fallbackSVG: "activity", tooltip: "矩阵 · 多会话监控网格", pluginID: "workspace-monitor", defaultEnabled: false},
	{id: "groups", route: state.RouteCollab, subTab: state.CollabTabGroups, label: "群聊", skeuoIcon: "groups", fallbackSVG: "bot", tooltip: "群聊协作 · 多 Agent 接力", pluginID: "workspace-groups", defaultEnabled: false},
	{id: "analytics", route: state.RouteOps, subTab: state.OpsTabAnalytics, label: "统计", skeuoIcon: "analytics", fallbackSVG: "activity", tooltip: "用量统计 · 模型网关与 Token", pluginID: "workspace-analytics-gateway", defaultEnabled: false},
	{id: "accounts", route: state.RouteOps, subTab: state.OpsTabAccounts, label: "账号", skeuoIcon: "accounts", fallbackSVG: "sliders", tooltip: "Agent 账号管理与配额池", pluginID: "workspace-agent-accounts", defaultEnabled: true},
	{id: "meetings", route: state.RouteMeetings, subTab: "", label: "会议", skeuoIcon: "meetings", fallbackSVG: "mic", tooltip: "会议纪要与录音 (Ctrl+4)", pluginID: "workspace-meetings", defaultEnabled: true},
	{id: "colab", route: state.RoutePluginPage, subTab: "colabCompute", label: "算力", skeuoIcon: "compute", fallbackSVG: "lightning", tooltip: "Colab 算力台", pluginID: "colab-compute", defaultEnabled: false},
	{id: "im-bridge", route: state.RoutePluginPage, subTab: "imBridge", label: "通道", skeuoIcon: "channels", fallbackSVG: "wifi", tooltip: "消息通道 · 微信/钉钉/Telegram", pluginID: "im-bridge", defaultEnabled: true},
	{id: "web-sentinel", route: state.RoutePluginPage, subTab: "webSentinel", label: "哨兵", skeuoIcon: "web-sentinel", fallbackSVG: "eye", tooltip: "网页哨兵 · OA 待审批与变更监测", pluginID: "web-sentinel", defaultEnabled: true},
	{id: "studio", route: state.RoutePluginPage, subTab: "studio", label: "工位", skeuoIcon: "desktop", fallbackSVG: "sparkles", tooltip: "工位大厅 · 协作舞台", pluginID: "workspace-collab-stage", defaultEnabled: false},
	// Opt-in workspace plugins (shown automatically when enabled in store.EnabledPlugins).
	// Note: 识海化身 is launched fullscreen directly from 识海会话页 (not placed in the Left NavRail).
	{id: "digest", route: state.RouteOps, subTab: state.OpsTabDigest, label: "复盘", skeuoIcon: "digest", fallbackSVG: "file-text", tooltip: "工作复盘与周报", pluginID: "workspace-digest", defaultEnabled: false},
	{id: "learning", route: state.RouteOps, subTab: state.OpsTabLearning, label: "成长", skeuoIcon: "learning", fallbackSVG: "compass", tooltip: "成长雷达 · 知识盲区与伴学", pluginID: "workspace-learning-radar", defaultEnabled: false},
	{id: "backups", route: state.RouteOps, subTab: state.OpsTabBackups, label: "备份", skeuoIcon: "backups", fallbackSVG: "archive", tooltip: "备份同步 · 定时快照与恢复", pluginID: "workspace-backups", defaultEnabled: false},
}

type cachedIntegrationIcon struct {
	src ui.ImageSource
	svg *ui.SVG
}

// NavRail renders the fixed 56px Braun ET66 vertical navigation rail matching
// real Astrorder's frontend/src/components/Sidebar.tsx 1:1:
// direct workspace destinations (with fold/expand toggle), external integrations
// with "+" add button, and bottom 3 labeled tools (conditional 收起/展开, 主题, 设置).
type NavRail struct {
	store      *state.Store
	client     *api.Client
	cb         Callbacks
	navFolded  bool
	officeMode atomic.Bool

	rev      *state.LocalRev
	hoverRev *state.LocalRev

	iconMu    sync.Mutex
	iconCache map[string]cachedIntegrationIcon

	// Primary nav trigger anchors updated on nav list rebuild for floating hover cards.
	analyticsBtn ui.Element
	accountsBtn  ui.Element
	chatBtn      ui.Element

	// Hover cards & collapsed sidebar peek state (UI-thread state + async cache guarded by hoverMu)
	hover         navHoverState
	hoverMu       sync.RWMutex
	usageCache    navUsageCache
	accountsCache navAccountsCache
}

// NewNavRail creates a Braun ET66 vertical NavRail bound to store and client.
func NewNavRail(store *state.Store, client *api.Client, cb Callbacks) *NavRail {
	var navFolded bool
	if store != nil {
		store.Read(func(st *state.State) {
			navFolded = st.Sidebar.NavFolded
		})
	}
	return &NavRail{
		store:     store,
		client:    client,
		cb:        cb,
		navFolded: navFolded,
		rev:       state.NewLocalRev(),
		hoverRev:  state.NewLocalRev(),
		iconCache: make(map[string]cachedIntegrationIcon),
	}
}

func (n *NavRail) localRev() *state.LocalRev {
	if n.rev == nil {
		n.rev = state.NewLocalRev()
	}
	return n.rev
}

func (n *NavRail) hoverLocalRev() *state.LocalRev {
	if n.hoverRev == nil {
		n.hoverRev = state.NewLocalRev()
	}
	return n.hoverRev
}

func (n *NavRail) bumpHover() {
	if n == nil {
		return
	}
	n.hoverLocalRev().Bump()
}

func (n *NavRail) notifyHover() {
	if n == nil {
		return
	}
	n.hoverLocalRev().Notify()
}

// SetAppProfile synchronizes the global work profile ("developer" | "office") into NavRail.
func (n *NavRail) SetAppProfile(mode string) {
	if n == nil {
		return
	}
	n.officeMode.Store(strings.EqualFold(strings.TrimSpace(mode), "office"))
	n.localRev().Notify()
}

// AppProfile returns the canonical global work profile ("developer" or "office").
func (n *NavRail) AppProfile() string {
	if n != nil && n.officeMode.Load() {
		return "office"
	}
	return "developer"
}

type navRailSnapshot struct {
	Dark                bool
	OfficeProfile       bool
	Connected           bool
	ConnectionError     string
	SidebarCollapsed    bool
	NavFolded           bool
	PerfHUDVisible      bool
	ActiveRoute         state.Route
	ActiveSubTab        string
	ActivePluginPage    state.ActivePluginPage
	ActiveSessionKey    string
	ActiveSession       api.Session
	HasActiveSession    bool
	ActiveAgent         api.Agent
	HasActiveAgent      bool
	ChatHomeActive      bool
	ConciergeBound      bool
	NoosphereEnabled    bool
	MeetingRecording    bool
	GroupsBusy          bool
	UnreadCount         int
	PendingNoosphere    int
	PendingApprovals    int
	PendingInboxCount   int
	EnabledPlugins      map[string]bool
	Integrations        []api.IntegrationItem
	IntegrationsEnabled bool
}

func (n *NavRail) snapshot() navRailSnapshot {
	var snap navRailSnapshot
	if n != nil {
		snap.OfficeProfile = n.officeMode.Load()
	}
	if n == nil || n.store == nil {
		snap.ActiveRoute = state.RouteChat
		return snap
	}
	n.store.Read(func(st *state.State) {
		snap.Dark = st.Dark
		snap.Connected = st.Connected
		snap.ConnectionError = st.ConnectionError
		snap.SidebarCollapsed = st.Sidebar.Collapsed
		snap.NavFolded = st.Sidebar.NavFolded
		snap.PerfHUDVisible = st.PerfHUDVisible

		route := st.ActiveRoute
		if route == "" {
			route = state.RouteChat
		}
		// Legacy compatibility: if a caller mutated Noosphere.ActiveView directly without Navigate().
		if route == state.RouteChat && st.Noosphere.ActiveView != "" && st.Noosphere.ActiveView != state.NoosphereTabChat {
			route = state.RouteNoosphere
		}
		snap.ActiveRoute = route
		snap.ActiveSubTab = strings.TrimSpace(st.ActiveSubTab)
		snap.ActivePluginPage = st.ActivePluginPage
		snap.ActiveSessionKey = strings.TrimSpace(st.ActiveSessionKey)
		if snap.ActiveSessionKey != "" {
			if sess, ok := st.Sessions[snap.ActiveSessionKey]; ok {
				snap.ActiveSession = sess
				snap.HasActiveSession = true
				if ag, okA := st.Agents[sess.AgentID]; okA {
					snap.ActiveAgent = ag
					snap.HasActiveAgent = true
				}
			}
		}
		snap.ChatHomeActive = st.Noosphere.ChatHomeActive
		snap.ConciergeBound = st.Noosphere.ConciergeBound
		snap.MeetingRecording = st.MeetingRecording
		snap.GroupsBusy = st.GroupsBusy
		snap.UnreadCount = len(st.UnreadSessions)
		snap.PendingNoosphere = st.Noosphere.Glance.PendingCount
		if snap.PendingNoosphere == 0 && st.Noosphere.Overview != nil {
			for _, pr := range st.Noosphere.Overview.Proposals {
				if pr.Status == "" || pr.Status == "pending" {
					snap.PendingNoosphere++
				}
			}
			for _, pf := range st.Noosphere.Overview.PreFlightPacks {
				if pf.Status == "" || pf.Status == "pending" {
					snap.PendingNoosphere++
				}
			}
			snap.PendingNoosphere += st.Noosphere.Overview.Stats.UnreadSelfMessages
		}
		for _, ap := range st.Approvals {
			if ap.State == "" || ap.State == "pending" {
				snap.PendingApprovals++
			}
		}
		snap.PendingInboxCount = snap.PendingApprovals + st.PendingInboxCount
		if len(st.PluginCatalog) > 0 || len(st.EnabledPlugins) > 0 {
			snap.EnabledPlugins = make(map[string]bool, len(st.PluginCatalog)+len(st.EnabledPlugins))
			for _, item := range st.PluginCatalog {
				if id := strings.TrimSpace(item.ID); id != "" {
					snap.EnabledPlugins[id] = item.Enabled
				}
			}
			for k, v := range st.EnabledPlugins {
				if id := strings.TrimSpace(k); id != "" {
					snap.EnabledPlugins[id] = v
				}
			}
		}
		if len(st.Integrations) > 0 {
			snap.Integrations = append([]api.IntegrationItem(nil), st.Integrations...)
		}
		snap.IntegrationsEnabled = state.IsPluginEnabledInMap(snap.EnabledPlugins, "sidebar-integrations")
		snap.NoosphereEnabled = state.IsPluginEnabledInMap(snap.EnabledPlugins, "workspace-noosphere")
	})
	if n.cb.IsMeetingRecording != nil && n.cb.IsMeetingRecording() {
		snap.MeetingRecording = true
	}
	if n.cb.IsGroupsBusy != nil && n.cb.IsGroupsBusy() {
		snap.GroupsBusy = true
	}
	return snap
}

// isDevOnlyNavDest matches DEV_ONLY_PRIMARY_NAV_IDS in frontend/src/features/office/appProfile.ts
// so global Office Profile hides engineering-only ops destinations (矩阵、统计、账号).
func isDevOnlyNavDest(id string) bool {
	switch id {
	case "monitor", "analytics", "accounts":
		return true
	default:
		return false
	}
}

func isNavDestVisible(snap navRailSnapshot, dest navDestination) bool {
	if snap.OfficeProfile && isDevOnlyNavDest(dest.id) {
		return false
	}
	if dest.pluginID == "" {
		return true
	}
	if flag, ok := snap.EnabledPlugins[dest.pluginID]; ok {
		return flag
	}
	return dest.defaultEnabled
}

func isNavDestActive(snap navRailSnapshot, dest navDestination) bool {
	if dest.route == state.RoutePluginPage {
		if snap.ActiveRoute != state.RoutePluginPage {
			return false
		}
		if dest.pluginID != "" && strings.EqualFold(strings.TrimSpace(snap.ActivePluginPage.PluginID), dest.pluginID) {
			return true
		}
		if dest.subTab != "" && strings.EqualFold(strings.TrimSpace(snap.ActivePluginPage.PageID), dest.subTab) {
			return true
		}
		return false
	}
	if snap.ActiveRoute != dest.route {
		return false
	}
	if dest.subTab == "" || dest.route == state.RouteNoosphere {
		return true
	}
	activeSub := snap.ActiveSubTab
	if activeSub == "" {
		activeSub = state.DefaultSubTab(snap.ActiveRoute)
	}
	return activeSub == dest.subTab
}

func hasSecondarySidebarPanel(snap navRailSnapshot) bool {
	if snap.ActiveRoute == state.RouteChat {
		return true
	}
	if snap.ActiveRoute == state.RouteOps {
		sub := snap.ActiveSubTab
		if sub == "" {
			sub = state.DefaultSubTab(state.RouteOps)
		}
		return sub == state.OpsTabMonitor
	}
	return false
}

func resolveNavIcon(name string) *ui.SVG {
	if ic := theme.Icon(name); ic != nil {
		return ic
	}
	if name == "inbox" {
		return inboxIconSVG
	}
	return nil
}

// View renders the fixed-width Braun vertical navigation rail matching real Astrorder 1:1.
func (n *NavRail) View() {
	c := ui.Current()
	if n.store != nil {
		n.store.BindUIContext(c)
	}
	n.localRev().BindUIContext(c)
	n.hoverLocalRev().BindUIContext(c)

	ui.Column().
		Style(
			style.Width(theme.NavRailWidth),
			style.Height(style.Fill),
			style.NoShrink(true),
			style.Background(theme.ColorNavRailBg),
			style.BorderColor(theme.ColorBorder),
			style.Align(style.Center),
			style.Padding(10, 0, 10, 0),
			style.Gap(3),
			style.BorderWidth(0, 1, 0, 0),
		).
		Role(ui.RoleNavigation).
		Label("主导航栏").
		Children(func() {
			// Scrollable primary workspace destinations starting right at top (1:1 Sidebar.tsx)
			ui.ScrollView().
				Key("nav-rail-scroll").
				Scrollbars(false).
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Column().
						Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(3), style.Padding(0, 0, 8, 0)).
						Children(func() {
							ui.Dynamic(func() {
								n.localRev().Track()
								if n.store != nil {
									_ = n.store.DarkSig().Get()
									_ = n.store.RouteSig().Get()
									_ = n.store.PluginsSig().Get()
									_ = n.store.SidebarSig().Get()
									_ = n.store.ActiveSessionSig().Get()
									_ = n.store.NoosphereSig().Get()
								}
								snap := n.snapshot()
								if n.store != nil && n.navFolded != snap.NavFolded {
									n.navFolded = snap.NavFolded
								}
								p := theme.For(snap.Dark)

								visible := make([]navDestination, 0, len(primaryNavDestinations))
								for _, dest := range primaryNavDestinations {
									if isNavDestVisible(snap, dest) {
										visible = append(visible, dest)
									}
								}
								canFold := len(visible) > collapsedPrimaryNavLimit
								displayed := visible
								if canFold && n.navFolded {
									displayed = make([]navDestination, 0, collapsedPrimaryNavLimit+1)
									for i, dest := range visible {
										if i < collapsedPrimaryNavLimit || isNavDestActive(snap, dest) {
											displayed = append(displayed, dest)
										}
									}
								}
								hiddenCount := len(visible) - len(displayed)
								if hiddenCount < 0 {
									hiddenCount = 0
								}

								canPeek := snap.SidebarCollapsed && hasSecondarySidebarPanel(snap) && n.cb.RenderPeekContent != nil
								n.setCanPeek(canPeek)

								n.analyticsBtn = ui.Element{}
								n.accountsBtn = ui.Element{}
								n.chatBtn = ui.Element{}

								for _, dest := range displayed {
									active := isNavDestActive(snap, dest)
									btn := n.renderNavButton(c, p, snap, dest, active)
									switch dest.id {
									case "analytics":
										n.analyticsBtn = btn
									case "accounts":
										n.accountsBtn = btn
									case "chat":
										n.chatBtn = btn
									}
								}

								// Fold / Expand button ("^ 收起" / "v 更多") matching Sidebar.tsx
								if canFold {
									foldIcon := "chevron-up"
									foldLabel := "收起"
									foldAria := "收起导航按钮"
									foldTip := "收起部分导航项"
									if n.navFolded {
										foldIcon = "chevron-down"
										foldLabel = "更多"
										foldAria = fmt.Sprintf("展开更多导航（%d项）", hiddenCount)
										foldTip = fmt.Sprintf("展开其余 %d 项导航", hiddenCount)
									}
									foldBtn := ui.ButtonBase().
										Key("nav-primary-fold").
										Style(
											style.Width(54),
											style.Height(34),
											style.Radius(8),
											style.Direction(style.Vertical),
											style.Align(style.Center),
											style.Justify(style.Center),
											style.Gap(1.5),
											style.Cursor(style.CursorPointer),
											style.NoShrink(true),
											style.Hover(style.Background(p.CardHover)),
										).
										Label(foldAria).
										Tooltip(foldTip)

									foldBtn.Children(func() {
										if ic := resolveNavIcon(foldIcon); ic != nil {
											ui.Icon(ic).Style(style.FontSize(13), style.TextColor(p.Muted))
										}
										ui.Text(foldLabel).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
									})
									foldBtn.OnClick(func() {
										nextFolded := !n.navFolded
										n.navFolded = nextFolded
										if n.store != nil {
											n.store.Update(func(st *state.State) {
												st.Sidebar.NavFolded = nextFolded
											})
											_ = n.store.SaveUIPrefs()
										}
										n.localRev().Bump()
									})
								}

								// External Integrations section (1:1 Sidebar.tsx): subtle hairline divider,
								// visible integrations (data:image/... or globe/builtin icon), and "+" add button.
								if snap.IntegrationsEnabled {
									ui.Box().
										Key("nav-integrations-divider").
										Style(style.Width(30), style.Height(1), style.Margin(4, 0, 4, 0), style.Background(p.Border), style.NoShrink(true))

									for _, item := range snap.Integrations {
										if !item.Visible {
											continue
										}
										n.renderIntegrationButton(c, p, snap, item)
									}

									addBtn := ui.ButtonBase().
										Key("nav-integration-add").
										Style(
											style.Width(46),
											style.Height(34),
											style.Radius(8),
											style.Align(style.Center),
											style.Justify(style.Center),
											style.Cursor(style.CursorPointer),
											style.NoShrink(true),
											style.BorderWidth(1),
											style.BorderColor(style.Transparent),
											style.TextColor(p.Muted),
											style.Hover(
												style.Background(p.CardHover),
												style.BorderColor(p.Border),
												style.TextColor(p.Ink),
											),
										).
										Label("添加集成").
										Tooltip("添加集成外链")

									addBtn.Children(func() {
										if ic := resolveNavIcon("plus"); ic != nil {
											ui.Icon(ic).Style(style.FontSize(16))
										} else {
											ui.Text("+").Style(style.FontSize(17), style.FontWeight(600), style.NoWrap(true))
										}
									})
									addBtn.OnClick(func() {
										n.openSettingsTab(state.SettingsTabIntegrations)
									})
								}
							})
						})
				})

			// Bottom utility tools (exact 3 labeled icon-above-text tools from Sidebar.tsx: 收起/展开, 主题, 设置)
			ui.Column().
				Style(
					style.Width(style.Fill),
					style.BorderColor(theme.ColorBorder),
					style.Padding(6, 0, 0, 0),
					style.Gap(3),
					style.Align(style.Center),
					style.NoShrink(true),
					style.BorderWidth(1, 0, 0, 0),
				).
				Children(func() {
					ui.Dynamic(func() {
						n.localRev().Track()
						if n.store != nil {
							_ = n.store.DarkSig().Get()
							_ = n.store.RouteSig().Get()
							_ = n.store.SidebarSig().Get()
						}
						snap := n.snapshot()
						p := theme.For(snap.Dark)

						if hasSecondarySidebarPanel(snap) {
							collapseIcon := "sidebar-collapse"
							collapseText := "收起"
							collapseAria := "收起侧边栏"
							collapseTip := "收起侧栏 (Ctrl+B)"
							if snap.SidebarCollapsed {
								collapseIcon = "sidebar-expand"
								collapseText = "展开"
								collapseAria = "展开侧边栏"
								collapseTip = "展开并固定侧栏 (Ctrl+B)"
							}
							n.renderToolItem(p, collapseIcon, collapseIcon, collapseText, collapseAria, collapseTip, false, func() {
								if n.store != nil {
									n.store.Update(func(st *state.State) {
										st.Sidebar.Collapsed = !st.Sidebar.Collapsed
									})
									_ = n.store.SaveUIPrefs()
								}
							})
						}

						themeIcon := "theme-moon"
						themeTip := "切换到深色模式"
						if snap.Dark {
							themeIcon = "theme-sun"
							themeTip = "切换到浅色模式"
						}
						n.renderToolItem(p, themeIcon, themeIcon, "主题", "切换主题", themeTip, false, func() {
							if n.cb.OnToggleTheme != nil {
								n.cb.OnToggleTheme()
							} else if n.store != nil {
								n.store.ToggleTheme()
							}
						})

						settingsActive := snap.ActiveRoute == state.RouteSettings
						n.renderToolItem(p, "settings", "settings", "设置", "设置", "设置 (Ctrl+,)", settingsActive, func() {
							n.CloseHoverCards()
							n.openSettings()
						})
					})
				})
		})

	// Reactive host for unclipped floating overlays (统计 / 账号 / Collapsed Sidebar Peek).
	n.renderHoverOverlaysHost(c)
}

func (n *NavRail) navigate(route state.Route, subTab string) {
	if route == "" {
		route = state.RouteChat
	}
	if subTab == "" {
		subTab = state.DefaultSubTab(route)
	}
	n.store.Navigate(route, subTab)
	if n.cb.OnNavigate != nil {
		n.cb.OnNavigate(route, subTab)
	}
	// Preserve 100% backwards compatibility with M1 OnSwitchMode callers/tests.
	if n.cb.OnSwitchMode != nil {
		switch route {
		case state.RouteChat:
			n.cb.OnSwitchMode("chat")
		case state.RouteNoosphere:
			n.cb.OnSwitchMode("noosphere")
		}
	}
}

func (n *NavRail) openSettings() {
	n.openSettingsTab(state.SettingsTabGeneral)
}

func (n *NavRail) openSettingsTab(tab string) {
	tab = strings.TrimSpace(tab)
	if tab == "" {
		tab = state.SettingsTabGeneral
	}
	if n.cb.OnOpenSettings != nil {
		n.cb.OnOpenSettings(tab)
		return
	}
	n.store.OpenSettings(tab)
}

func integrationHostLabel(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return ""
	}
	if parsed, err := url.Parse(u); err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	return u
}

func integrationDisplayName(item api.IntegrationItem) string {
	if name := strings.TrimSpace(item.Name); name != "" {
		return name
	}
	return integrationHostLabel(item.URL)
}

func (n *NavRail) decodeIntegrationDataIcon(raw string) (ui.ImageSource, *ui.SVG) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(strings.ToLower(raw), "data:image/") {
		return nil, nil
	}

	n.iconMu.Lock()
	if n.iconCache != nil {
		if entry, ok := n.iconCache[raw]; ok {
			n.iconMu.Unlock()
			return entry.src, entry.svg
		}
	}
	n.iconMu.Unlock()

	var decoded ui.ImageSource
	var decodedSVG *ui.SVG
	if comma := strings.IndexByte(raw, ','); comma > 0 && comma+1 < len(raw) {
		meta := strings.ToLower(raw[:comma])
		payload := raw[comma+1:]
		var data []byte
		var err error
		if strings.Contains(meta, ";base64") {
			cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(payload)
			data, err = base64.StdEncoding.DecodeString(cleaned)
			if err != nil {
				data, err = base64.RawStdEncoding.DecodeString(cleaned)
			}
		} else {
			unescaped, uErr := url.PathUnescape(payload)
			if uErr == nil {
				data = []byte(unescaped)
			} else {
				data = []byte(payload)
			}
		}
		if err == nil && len(data) > 0 && len(data) <= 256*1024 {
			if strings.Contains(meta, "svg") {
				norm := normalizeIntegrationSVG(data)
				if parsed, sErr := ui.ParseSVG(norm); sErr == nil && parsed != nil {
					decodedSVG = parsed
				}
			} else if src, dErr := ui.DecodeImage(data); dErr == nil && src != nil {
				decoded = src
			}
		}
	}

	n.iconMu.Lock()
	if n.iconCache == nil {
		n.iconCache = make(map[string]cachedIntegrationIcon)
	}
	if len(n.iconCache) >= 64 {
		n.iconCache = make(map[string]cachedIntegrationIcon)
	}
	n.iconCache[raw] = cachedIntegrationIcon{src: decoded, svg: decodedSVG}
	n.iconMu.Unlock()
	return decoded, decodedSVG
}

// normalizeIntegrationSVG adapts external favicon SVGs that color paths via CSS <style> blocks
// (e.g. mag.651971564.xyz's prefers-color-scheme SVG) so MyGo's ui.Icon paints them cleanly in Light/Dark mode.
func normalizeIntegrationSVG(raw []byte) []byte {
	s := string(raw)
	low := strings.ToLower(s)
	if !strings.Contains(low, "<style") {
		return raw
	}
	// Strip <style>...</style> blocks so CSS-only rules don't leave paths with empty fill.
	for {
		l := strings.ToLower(s)
		start := strings.Index(l, "<style")
		if start < 0 {
			break
		}
		end := strings.Index(l[start:], "</style>")
		if end < 0 {
			break
		}
		s = s[:start] + s[start+end+len("</style>"):]
	}
	// Ensure <svg ...> sets fill="currentColor" when no root fill attribute is present.
	l := strings.ToLower(s)
	if svgIdx := strings.Index(l, "<svg"); svgIdx >= 0 {
		if gt := strings.IndexByte(s[svgIdx:], '>'); gt > 0 {
			openTag := s[svgIdx : svgIdx+gt]
			if !strings.Contains(strings.ToLower(openTag), "fill=") {
				s = s[:svgIdx+gt] + ` fill="currentColor"` + s[svgIdx+gt:]
			}
		}
	}
	return []byte(s)
}

func builtinIntegrationSVG(iconValue string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(iconValue)) {
	case "gateway", "api":
		if ic := theme.Icon("network"); ic != nil {
			return ic
		}
	case "dashboard":
		if ic := theme.Icon("layout-dashboard"); ic != nil {
			return ic
		}
	case "chart":
		if ic := theme.Icon("chart-line"); ic != nil {
			return ic
		}
	case "git":
		if ic := theme.Icon("git-branch"); ic != nil {
			return ic
		}
	case "activity", "server", "database", "cloud", "code", "terminal", "book", "bot", "cpu", "shield", "layers", "flame", "sparkles", "globe":
		if ic := theme.Icon(strings.ToLower(strings.TrimSpace(iconValue))); ic != nil {
			return ic
		}
	}
	return theme.Icon("globe")
}

func (n *NavRail) renderIntegrationButton(c *ui.Context, p theme.Palette, snap navRailSnapshot, item api.IntegrationItem) {
	trimmedName := strings.TrimSpace(item.Name)
	hostLabel := integrationHostLabel(item.URL)
	ariaLabel := integrationDisplayName(item)
	if ariaLabel == "" {
		ariaLabel = "外部集成"
	}
	isExternal := strings.EqualFold(strings.TrimSpace(item.OpenMode), "external")
	tip := ariaLabel
	if trimmedName != "" && hostLabel != "" && !strings.EqualFold(trimmedName, hostLabel) {
		tip = fmt.Sprintf("%s · %s", trimmedName, hostLabel)
	}
	if isExternal {
		tip += "（外部浏览器）"
	}

	itemID := strings.TrimSpace(item.ID)
	active := !isExternal &&
		snap.ActiveRoute == state.RoutePluginPage &&
		itemID != "" &&
		(snap.ActivePluginPage.PageID == itemID ||
			snap.ActivePluginPage.PluginID == "integration-"+itemID)

	iconOnly := trimmedName == ""
	btnH := float32(48)
	if iconOnly {
		btnH = 40
	}

	keyID := itemID
	if keyID == "" {
		keyID = ariaLabel
	}

	btnAttrs := []style.Attr{
		style.Width(54),
		style.Height(btnH),
		style.Radius(10),
		style.Direction(style.Vertical),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Gap(2.5),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
		style.BorderWidth(1),
	}
	if active {
		btnAttrs = append(btnAttrs,
			style.Background(p.CardBg),
			style.BorderColor(p.BorderStrong),
			style.TextColor(p.Ink),
		)
		if !p.Dark {
			btnAttrs = append(btnAttrs, style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: style.RGBA(255, 255, 255, 0.85), Inset: true},
				style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(24, 23, 19, 0.09)},
			))
		} else {
			btnAttrs = append(btnAttrs, style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: style.RGBA(255, 255, 255, 0.08), Inset: true},
			))
		}
	} else {
		btnAttrs = append(btnAttrs,
			style.BorderColor(style.Transparent),
			style.TextColor(p.Muted),
			style.Hover(
				style.Background(p.CardHover),
				style.BorderColor(p.Border),
				style.TextColor(p.Ink),
			),
		)
	}

	btn := ui.ButtonBase().
		Key("nav-integration:" + keyID).
		Style(btnAttrs...).
		Label(ariaLabel).
		Tooltip(tip).
		Checked(active)

	// Resolve icon source: decoded data:image/... -> builtin SVG -> emoji -> crisp globe SVG.
	iconType := strings.ToLower(strings.TrimSpace(item.IconType))
	rawIconVal := strings.TrimSpace(item.IconValue)
	if rawIconVal == "" && (iconType == "" || iconType == "auto") {
		rawIconVal = strings.TrimSpace(item.AutoIconValue)
	}
	var imgSrc ui.ImageSource
	var dataSVG *ui.SVG
	if strings.HasPrefix(strings.ToLower(rawIconVal), "data:image/") {
		imgSrc, dataSVG = n.decodeIntegrationDataIcon(rawIconVal)
	}

	btn.Children(func() {
		if active {
			barTop := float32(12)
			barH := float32(24)
			if iconOnly {
				barTop = 10
				barH = 20
			}
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(barTop), style.Width(3), style.Height(barH), style.Background(p.Orange), style.Radius(0, 3, 3, 0))
		}

		iconSz := float32(22)
		svgSz := float32(18.5)
		if iconOnly {
			iconSz = 25
			svgSz = 21
		}

		switch {
		case dataSVG != nil:
			svgAttrs := []style.Attr{style.FontSize(svgSz)}
			if active {
				svgAttrs = append(svgAttrs, style.TextColor(p.Ink))
			} else {
				svgAttrs = append(svgAttrs, style.TextColor(p.Ink.Alpha(0.85)))
			}
			ui.Icon(dataSVG).Style(svgAttrs...)
		case imgSrc != nil:
			switch src := imgSrc.(type) {
			case *ui.Bitmap:
				ui.Image(src).Fit(ui.Contain).Style(style.Width(iconSz), style.Height(iconSz), style.Radius(4), style.NoShrink(true))
			case *ui.SVG:
				ui.Image(src).Fit(ui.Contain).Style(style.Width(iconSz), style.Height(iconSz), style.Radius(4), style.NoShrink(true))
			}
		case iconType == "emoji" && rawIconVal != "":
			ui.Text(rawIconVal).Style(style.FontSize(15), style.SingleLine(true))
		case iconType == "builtin":
			if ic := builtinIntegrationSVG(rawIconVal); ic != nil {
				attrs := []style.Attr{style.FontSize(svgSz)}
				if active {
					attrs = append(attrs, style.TextColor(p.Orange))
				}
				ui.Icon(ic).Style(attrs...)
			}
		default:
			if ic := theme.Icon("globe"); ic != nil {
				attrs := []style.Attr{style.FontSize(svgSz)}
				if active {
					attrs = append(attrs, style.TextColor(p.Orange))
				}
				ui.Icon(ic).Style(attrs...)
			}
		}

		if !iconOnly {
			txtAttrs := []style.Attr{
				style.FontSize(10.5),
				style.MaxWidth(50),
				style.SingleLine(true),
				style.Ellipsis("…"),
			}
			if active {
				txtAttrs = append(txtAttrs, style.FontWeight(650))
			}
			ui.Text(trimmedName).Style(txtAttrs...)
		}
	})

	btn.OnClick(func() {
		if n.cb.OnOpenIntegration != nil {
			n.cb.OnOpenIntegration(item)
			return
		}
		if isExternal {
			if u := strings.TrimSpace(item.URL); u != "" {
				_ = bridge.OpenExternal(u, c)
			}
			return
		}
		id := itemID
		if id == "" {
			id = ariaLabel
		}
		n.store.OpenPluginPage("integration-"+id, id, ariaLabel, strings.TrimSpace(item.URL))
	})
}

func (n *NavRail) renderNavButton(
	c *ui.Context,
	p theme.Palette,
	snap navRailSnapshot,
	dest navDestination,
	active bool,
) ui.Element {
	btnAttrs := []style.Attr{
		style.Width(54),
		style.Height(48),
		style.Radius(10),
		style.Direction(style.Vertical),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Gap(2.5),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
		style.BorderWidth(1),
	}
	if active {
		btnAttrs = append(btnAttrs,
			style.Background(p.CardBg),
			style.BorderColor(p.BorderStrong),
			style.TextColor(p.Ink),
		)
		if !p.Dark {
			btnAttrs = append(btnAttrs, style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: style.RGBA(255, 255, 255, 0.85), Inset: true},
				style.BoxShadow{X: 0, Y: 1, Blur: 3, Spread: 0, Color: style.RGBA(24, 23, 19, 0.09)},
			))
		} else {
			btnAttrs = append(btnAttrs, style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: style.RGBA(255, 255, 255, 0.08), Inset: true},
			))
		}
	} else {
		btnAttrs = append(btnAttrs,
			style.BorderColor(style.Transparent),
			style.TextColor(p.Muted),
			style.Hover(
				style.Background(p.CardHover),
				style.BorderColor(p.Border),
				style.TextColor(p.Ink),
			),
		)
	}

	btn := ui.ButtonBase().
		Key("nav-dest:" + dest.id).
		Style(btnAttrs...).
		Label(dest.label).
		Checked(active)

	// Rich floating HoverCard replaces simple tooltip on hover for analytics & accounts (1:1 Sidebar.tsx).
	if dest.id != "analytics" && dest.id != "accounts" {
		btn.Tooltip(func() string {
			if n.store != nil {
				switch dest.id {
				case "chat":
					_ = n.store.ActiveSessionSig().Get()
					_ = n.store.NoosphereSig().Get()
					_ = n.store.PluginsSig().Get()
				case "noosphere":
					_ = n.store.NoosphereSig().Get()
				case "inbox":
					_ = n.store.ApprovalsSig().Get()
					_ = n.store.OverlaySig().Get()
				case "meetings":
					_ = n.store.MeetingsSig().Get()
				case "groups":
					_ = n.store.CollabSig().Get()
				}
			}
			curSnap := n.snapshot()
			tip := dest.tooltip
			switch dest.id {
			case "chat":
				inChat := curSnap.ActiveRoute == state.RouteChat && curSnap.ActiveSessionKey != "" && !curSnap.ChatHomeActive
				if inChat {
					if curSnap.ConciergeBound || curSnap.NoosphereEnabled {
						tip = "回到识海对话"
					} else {
						tip = "回到欢迎页"
					}
				}
			case "noosphere":
				if curSnap.PendingNoosphere > 0 {
					tip = fmt.Sprintf("%s（%d 项待处理）", dest.tooltip, curSnap.PendingNoosphere)
				}
			case "inbox":
				if curSnap.PendingInboxCount > 0 {
					tip = fmt.Sprintf("待办收件箱（%d 项待处理）", curSnap.PendingInboxCount)
				}
			case "meetings":
				if curSnap.MeetingRecording {
					tip = "会议（实时录制中）"
				}
			case "groups":
				if curSnap.GroupsBusy && !active {
					tip = "群聊有任务进行中"
				}
			}
			return tip
		})
	}

	switch dest.id {
	case "analytics":
		btn.OnHover(func(in bool) {
			n.onHoverTriggerChange(c, hoverKindAnalytics, in)
		})
	case "accounts":
		btn.OnHover(func(in bool) {
			n.onHoverTriggerChange(c, hoverKindAccounts, in)
		})
	case "chat":
		btn.OnHover(func(in bool) {
			n.onHoverTriggerChange(c, hoverKindPeek, in)
		})
	}

	btn.Children(func() {
		if active {
			// Crisp Braun ET66 orange left indicator bar
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(12), style.Width(3), style.Height(24), style.Background(p.Orange), style.Radius(0, 3, 3, 0))
		}

		// Live badge / status dot slot (fine-grained reactive scope so Sessions/Approvals/Meetings ticks never unmount hover anchors).
		switch dest.id {
		case "chat", "noosphere", "inbox", "meetings", "groups":
			ui.Dynamic(func() {
				if n.store != nil {
					switch dest.id {
					case "chat":
						_ = n.store.SessionsSig().Get()
					case "noosphere":
						_ = n.store.NoosphereSig().Get()
					case "inbox":
						_ = n.store.ApprovalsSig().Get()
						_ = n.store.OverlaySig().Get()
					case "meetings":
						_ = n.store.MeetingsSig().Get()
					case "groups":
						_ = n.store.CollabSig().Get()
					}
				}
				curSnap := n.snapshot()
				orangeBadgeCount := 0
				showBlueDot := false
				showRecDot := false
				showBusyDot := false

				switch dest.id {
				case "chat":
					showBlueDot = curSnap.UnreadCount > 0 && !active
				case "noosphere":
					orangeBadgeCount = curSnap.PendingNoosphere
				case "inbox":
					orangeBadgeCount = curSnap.PendingInboxCount
				case "meetings":
					showRecDot = curSnap.MeetingRecording
				case "groups":
					showBusyDot = curSnap.GroupsBusy && !active
				}

				if orangeBadgeCount > 0 {
					badgeText := strconv.Itoa(orangeBadgeCount)
					if orangeBadgeCount > 99 {
						badgeText = "99+"
					}
					ui.Box().
						Style(style.Position(style.Absolute), style.Top(2), style.Right(2), style.MinWidth(16), style.Height(15), style.Padding(0, 4), style.Radius(7.5), style.Background(p.Orange), style.BorderWidth(1), style.BorderColor(p.NavRailBg), style.Align(style.Center), style.Justify(style.Center)).
						Children(func() {
							ui.Text(badgeText).
								Style(style.FontSize(9), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.NoWrap(true))
						})
				} else if showRecDot {
					// Pulsing red meeting recording dot drawn directly on GPU (zero view rebuilds).
					ui.Box().
						Style(style.Position(style.Absolute), style.Top(3), style.Right(4), style.Width(11), style.Height(11), style.Align(style.Center), style.Justify(style.Center)).
						Draw(func(painter *ui.Painter, r ui.Rect) {
							haloAlpha := float32(0.28)
							if (painter.Now().UnixMilli()/600)%2 == 1 {
								haloAlpha = 0.52
							}
							painter.Fill(r, style.RGBA(239, 68, 68, haloAlpha), 6)
							painter.AnimationFrameRate(2)
						}).
						Children(func() {
							ui.Box().
								Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(style.Hex("#EF4444")), style.BorderWidth(1), style.BorderColor(p.NavRailBg))
						})
				} else if showBusyDot {
					// Active bot-group task indicator matching Sidebar.tsx GroupTaskIndicator
					ui.Box().
						Style(style.Position(style.Absolute), style.Top(4), style.Right(5), style.Width(8), style.Height(8), style.Radius(4), style.Background(p.Emerald), style.BorderWidth(1.5), style.BorderColor(p.NavRailBg))
				} else if showBlueDot {
					ui.Box().
						Style(style.Position(style.Absolute), style.Top(5), style.Right(6), style.Width(6.5), style.Height(6.5), style.Radius(3.5), style.Background(p.Blue), style.BorderWidth(1), style.BorderColor(p.NavRailBg))
				}
			})
		}

		if bmp := theme.UIIconBitmap(dest.skeuoIcon); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(26), style.Height(26), style.NoShrink(true))
		} else if ic := resolveNavIcon(dest.fallbackSVG); ic != nil {
			attrs := []style.Attr{style.FontSize(19)}
			if active {
				attrs = append(attrs, style.TextColor(p.Orange))
			}
			ui.Icon(ic).Style(attrs...)
		}
		txtAttrs := []style.Attr{style.FontSize(11), style.SingleLine(true)}
		if active {
			txtAttrs = append(txtAttrs, style.FontWeight(650))
		}
		ui.Text(dest.label).Style(txtAttrs...)
	})

	btn.OnClick(func() {
		n.CloseHoverCards()
		liveSnap := n.snapshot()
		liveInChat := liveSnap.ActiveRoute == state.RouteChat && liveSnap.ActiveSessionKey != "" && !liveSnap.ChatHomeActive
		switch {
		case dest.id == "chat" && liveInChat:
			if n.cb.OnReturnChatHome != nil {
				n.cb.OnReturnChatHome()
			} else if n.store != nil {
				if liveSnap.ConciergeBound || liveSnap.NoosphereEnabled {
					n.store.Update(func(st *state.State) {
						st.Noosphere.ChatHomeActive = true
					})
				} else {
					n.store.Update(func(st *state.State) {
						st.ActiveSessionKey = ""
					})
				}
			}
		case dest.id == "accounts":
			if target := resolveSessionAccountTarget(liveSnap); target.valid && n.cb.OnOpenAccountTarget != nil {
				n.cb.OnOpenAccountTarget(target.apiPlatform, target.envID)
			}
			n.navigate(dest.route, dest.subTab)
		case dest.route == state.RoutePluginPage:
			if spec, ok := plugins_host.LookupWebViewPluginPage(dest.pluginID); ok {
				if n.cb.OnOpenPluginPage != nil {
					n.cb.OnOpenPluginPage(spec.PluginID, spec.PageID, spec.Title, spec.TargetURL)
				} else {
					if n.store != nil {
						n.store.OpenPluginPage(spec.PluginID, spec.PageID, spec.Title, spec.TargetURL)
					}
					if n.cb.OnNavigate != nil {
						n.cb.OnNavigate(state.RoutePluginPage, spec.PageID)
					}
				}
			} else {
				n.navigate(dest.route, dest.subTab)
			}
		default:
			n.navigate(dest.route, dest.subTab)
		}
	})
	return btn
}

func (n *NavRail) renderToolItem(p theme.Palette, skeuoIcon, fallbackSVG, caption, ariaLabel, tip string, active bool, onClick func()) {
	btnAttrs := []style.Attr{
		style.Width(54),
		style.Height(44),
		style.Radius(9),
		style.Direction(style.Vertical),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Gap(2.5),
		style.Cursor(style.CursorPointer),
		style.NoShrink(true),
		style.BorderWidth(1),
	}
	if active {
		btnAttrs = append(btnAttrs,
			style.Background(p.CardBg),
			style.BorderColor(p.BorderStrong),
			style.TextColor(p.Ink),
		)
	} else {
		btnAttrs = append(btnAttrs,
			style.BorderColor(style.Transparent),
			style.TextColor(p.Muted),
			style.Hover(
				style.Background(p.CardHover),
				style.BorderColor(p.Border),
				style.TextColor(p.Ink),
			),
		)
	}

	btn := ui.ButtonBase().
		Key("nav-tool:" + ariaLabel).
		Style(btnAttrs...).
		Label(ariaLabel).
		Tooltip(tip).
		Checked(active)

	btn.Children(func() {
		if active {
			ui.Box().
				Style(style.Position(style.Absolute), style.Left(0), style.Top(10), style.Width(3), style.Height(24), style.Background(p.Orange), style.Radius(0, 3, 3, 0))
		}
		if bmp := theme.UIIconBitmap(skeuoIcon); bmp != nil {
			ui.Image(bmp).Fit(ui.Contain).Style(style.Width(22), style.Height(22), style.NoShrink(true))
		} else if ic := resolveNavIcon(fallbackSVG); ic != nil {
			ui.Icon(ic).Style(style.FontSize(18))
		}
		ui.Text(caption).Style(style.FontSize(10.5), style.SingleLine(true))
	})

	if onClick != nil {
		btn.OnClick(onClick)
	}
}
