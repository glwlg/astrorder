package sidebar

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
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
	{id: "noosphere", route: state.RouteNoosphere, subTab: state.NoosphereTabPulse, label: "识海", skeuoIcon: "noosphere", fallbackSVG: "orbit", tooltip: "识海 · 个人认知中枢与脉络 (Ctrl+2)", pluginID: "workspace-noosphere", defaultEnabled: true},
	{id: "bots", route: state.RouteCollab, subTab: state.CollabTabBots, label: "Bot", skeuoIcon: "bot", fallbackSVG: "bot", tooltip: "Bot · 专职机器人"},
	{id: "inbox", route: state.RouteInbox, subTab: "", label: "待办", skeuoIcon: "inbox", fallbackSVG: "inbox", tooltip: "待办收件箱 (Ctrl+3)"},
	{id: "monitor", route: state.RouteOps, subTab: state.OpsTabMonitor, label: "矩阵", skeuoIcon: "monitor", fallbackSVG: "activity", tooltip: "矩阵 · 多会话监控网格", pluginID: "workspace-monitor", defaultEnabled: true},
	{id: "groups", route: state.RouteCollab, subTab: state.CollabTabGroups, label: "群聊", skeuoIcon: "groups", fallbackSVG: "bot", tooltip: "群聊协作 · 多 Agent 接力", pluginID: "workspace-groups", defaultEnabled: true},
	{id: "analytics", route: state.RouteOps, subTab: state.OpsTabAnalytics, label: "统计", skeuoIcon: "analytics", fallbackSVG: "activity", tooltip: "用量统计 · 模型网关与 Token", pluginID: "workspace-analytics-gateway", defaultEnabled: true},
	{id: "accounts", route: state.RouteOps, subTab: state.OpsTabAccounts, label: "账号", skeuoIcon: "accounts", fallbackSVG: "sliders", tooltip: "Agent 账号管理与配额池", pluginID: "workspace-agent-accounts", defaultEnabled: true},
	{id: "meetings", route: state.RouteMeetings, subTab: "", label: "会议", skeuoIcon: "meetings", fallbackSVG: "mic", tooltip: "会议纪要与录音 (Ctrl+4)", pluginID: "workspace-meetings", defaultEnabled: true},
	{id: "colab", route: state.RoutePluginPage, subTab: "colabCompute", label: "算力", skeuoIcon: "compute", fallbackSVG: "lightning", tooltip: "Colab 算力台", pluginID: "colab-compute", defaultEnabled: true},
	{id: "im-bridge", route: state.RoutePluginPage, subTab: "imBridge", label: "通道", skeuoIcon: "channels", fallbackSVG: "wifi", tooltip: "消息通道 · 微信/钉钉/Telegram", pluginID: "im-bridge", defaultEnabled: true},
	{id: "web-sentinel", route: state.RoutePluginPage, subTab: "webSentinel", label: "哨兵", skeuoIcon: "web-sentinel", fallbackSVG: "eye", tooltip: "网页哨兵 · OA 待审批与变更监测", pluginID: "web-sentinel", defaultEnabled: true},
	{id: "studio", route: state.RoutePluginPage, subTab: "studio", label: "工位", skeuoIcon: "desktop", fallbackSVG: "sparkles", tooltip: "工位大厅 · 协作舞台", pluginID: "workspace-collab-stage", defaultEnabled: true},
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
	store     *state.Store
	client    *api.Client
	cb        Callbacks
	navFolded bool

	iconMu    sync.Mutex
	iconCache map[string]cachedIntegrationIcon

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
		iconCache: make(map[string]cachedIntegrationIcon),
	}
}

type navRailSnapshot struct {
	Dark                bool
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
		snap.IntegrationsEnabled = true
		if flag, ok := snap.EnabledPlugins["sidebar-integrations"]; ok {
			snap.IntegrationsEnabled = flag
		}
		snap.NoosphereEnabled = true
		if flag, ok := snap.EnabledPlugins["workspace-noosphere"]; ok {
			snap.NoosphereEnabled = flag
		}
	})
	if n.cb.IsMeetingRecording != nil && n.cb.IsMeetingRecording() {
		snap.MeetingRecording = true
	}
	if n.cb.IsGroupsBusy != nil && n.cb.IsGroupsBusy() {
		snap.GroupsBusy = true
	}
	return snap
}

func isNavDestVisible(snap navRailSnapshot, dest navDestination) bool {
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
func (n *NavRail) View(c *ui.Context) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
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

	isInChatSession := snap.ActiveRoute == state.RouteChat && snap.ActiveSessionKey != "" && !snap.ChatHomeActive
	canPeek := snap.SidebarCollapsed && hasSecondarySidebarPanel(snap) && n.cb.RenderPeekContent != nil

	var (
		analyticsBtn ui.Element
		accountsBtn  ui.Element
		chatBtn      ui.Element
	)

	ui.Column(c).
		Width(theme.NavRailWidth).
		FillHeight().
		Shrink(0).
		Background(p.NavRailBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Border).
		AlignItems(ui.Center).
		Padding(10, 0, 10, 0).
		Gap(3).
		Role(ui.RoleNavigation).
		Label("主导航栏").
		Children(func() {
			// Scrollable primary workspace destinations starting right at top (1:1 Sidebar.tsx)
			ui.Scroll(c).
				Key("nav-rail-scroll").
				Scrollbars(false).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						FillWidth().
						AlignItems(ui.Center).
						Gap(3).
						Padding(0, 0, 8, 0).
						Children(func() {
							for _, dest := range displayed {
								active := isNavDestActive(snap, dest)
								tip := dest.tooltip
								badgeCount := 0
								showBlueDot := false
								showRecDot := false
								showBusyDot := false

								switch dest.id {
								case "chat":
									showBlueDot = snap.UnreadCount > 0 && !active
									if isInChatSession {
										if snap.ConciergeBound || snap.NoosphereEnabled {
											tip = "回到识海对话"
										} else {
											tip = "回到欢迎页"
										}
									}
								case "noosphere":
									badgeCount = snap.PendingNoosphere
									if badgeCount > 0 {
										tip = fmt.Sprintf("%s（%d 项待处理）", dest.tooltip, badgeCount)
									}
								case "inbox":
									badgeCount = snap.PendingInboxCount
									if badgeCount > 0 {
										tip = fmt.Sprintf("待办收件箱（%d 项待处理）", badgeCount)
									}
								case "meetings":
									if snap.MeetingRecording {
										showRecDot = true
										tip = "会议（实时录制中）"
									}
								case "groups":
									if snap.GroupsBusy && !active {
										showBusyDot = true
										tip = "群聊有任务进行中"
									}
								case "analytics", "accounts":
									// Rich floating HoverCard replaces simple tooltip on hover (1:1 Sidebar.tsx)
									tip = ""
								}

								btn := n.renderNavButton(c, p, snap, now, dest, tip, active, isInChatSession, badgeCount, showBlueDot, showRecDot, showBusyDot)
								switch dest.id {
								case "analytics":
									analyticsBtn = btn
								case "accounts":
									accountsBtn = btn
								case "chat":
									chatBtn = btn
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
								foldBtn := ui.ButtonBase(c).
									Key("nav-primary-fold").
									Size(54, 34).
									Radius(8).
									Column().
									AlignItems(ui.Center).
									Justify(ui.Center).
									Gap(1.5).
									Cursor(ui.CursorPointer).
									Label(foldAria).
									Tooltip(foldTip).
									Shrink(0)
								if foldBtn.Hovered() {
									foldBtn.Background(p.CardHover)
								}
								foldBtn.Children(func() {
									if ic := resolveNavIcon(foldIcon); ic != nil {
										ui.Icon(c, ic).FontSize(13).TextColor(p.Muted)
									}
									ui.Text(c, foldLabel).FontSize(10.5).TextColor(p.Muted).SingleLine()
								})
								if foldBtn.Clicked() {
									nextFolded := !n.navFolded
									n.navFolded = nextFolded
									if n.store != nil {
										n.store.Update(func(st *state.State) {
											st.Sidebar.NavFolded = nextFolded
										})
										_ = n.store.SaveUIPrefs()
									}
								}
							}

							// External Integrations section (1:1 Sidebar.tsx): subtle hairline divider,
							// visible integrations (data:image/... or globe/builtin icon), and "+" add button.
							if snap.IntegrationsEnabled {
								ui.Box(c).
									Key("nav-integrations-divider").
									Width(30).
									Height(1).
									Margin(4, 0, 4, 0).
									Background(p.Border).
									Shrink(0)

								for _, item := range snap.Integrations {
									if !item.Visible {
										continue
									}
									n.renderIntegrationButton(c, p, snap, item)
								}

								addBtn := ui.ButtonBase(c).
									Key("nav-integration-add").
									Size(46, 34).
									Radius(8).
									AlignItems(ui.Center).
									Justify(ui.Center).
									Cursor(ui.CursorPointer).
									Label("添加集成").
									Tooltip("添加集成外链").
									Shrink(0)
								if addBtn.Hovered() {
									addBtn.Background(p.CardHover).Border(1, p.Border)
								} else {
									addBtn.Border(1, ui.Transparent)
								}
								addBtn.Children(func() {
									icCol := p.Muted
									if addBtn.Hovered() {
										icCol = p.Ink
									}
									if ic := resolveNavIcon("plus"); ic != nil {
										ui.Icon(c, ic).FontSize(16).TextColor(icCol)
									} else {
										ui.Text(c, "+").FontSize(17).FontWeight(600).TextColor(icCol).NoWrap()
									}
								})
								if addBtn.Clicked() {
									n.openSettingsTab(state.SettingsTabIntegrations)
								}
							}
						})
				})

			// Bottom utility tools (exact 3 labeled icon-above-text tools from Sidebar.tsx: 收起/展开, 主题, 设置)
			ui.Column(c).
				FillWidth().
				BorderWidth(1, 0, 0, 0).
				BorderColor(p.Border).
				Padding(6, 0, 0, 0).
				Gap(3).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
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
						if n.renderToolItem(c, p, collapseIcon, collapseIcon, collapseText, collapseAria, collapseTip, false) {
							if n.store != nil {
								n.store.Update(func(st *state.State) {
									st.Sidebar.Collapsed = !st.Sidebar.Collapsed
								})
								_ = n.store.SaveUIPrefs()
							}
						}
					}

					themeIcon := "theme-moon"
					themeTip := "切换到深色模式"
					if snap.Dark {
						themeIcon = "theme-sun"
						themeTip = "切换到浅色模式"
					}
					if n.renderToolItem(c, p, themeIcon, themeIcon, "主题", "切换主题", themeTip, false) {
						if n.cb.OnToggleTheme != nil {
							n.cb.OnToggleTheme()
						} else {
							n.store.ToggleTheme()
						}
					}

					settingsActive := snap.ActiveRoute == state.RouteSettings
					if n.renderToolItem(c, p, "settings", "settings", "设置", "设置", "设置 (Ctrl+,)", settingsActive) {
						n.CloseHoverCards()
						n.openSettings()
					}
				})
		})

	// Update NavRail hover-card state machine & render unclipped floating overlays (统计 / 账号 / Collapsed Sidebar Peek).
	analyticsHovered := analyticsBtn != (ui.Element{}) && analyticsBtn.Hovered()
	accountsHovered := accountsBtn != (ui.Element{}) && accountsBtn.Hovered()
	chatHovered := chatBtn != (ui.Element{}) && chatBtn.Hovered()
	n.updateHoverMachine(c, now, analyticsHovered, accountsHovered, chatHovered, canPeek)
	n.renderHoverOverlays(c, p, snap, now, analyticsBtn, accountsBtn, chatBtn, canPeek)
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

	btn := ui.ButtonBase(c).
		Key("nav-integration:"+keyID).
		Size(54, btnH).
		Radius(10).
		Column().
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(2.5).
		Cursor(ui.CursorPointer).
		Label(ariaLabel).
		Tooltip(tip).
		Checked(active).
		Shrink(0)

	if active {
		btn.Background(p.CardBg).
			Border(1, p.BorderStrong)
		if !p.Dark {
			btn.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.85)).
				Shadow(0, 1, 3, 0, ui.RGBA(24, 23, 19, 0.09))
		} else {
			btn.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.08))
		}
	} else if btn.Hovered() {
		btn.Background(p.CardHover).
			Border(1, p.Border)
	} else {
		btn.Border(1, ui.Transparent)
	}

	fg := p.Muted
	if active || btn.Hovered() {
		fg = p.Ink
	}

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
			ui.Box(c).
				Absolute().
				Left(0).
				Top(barTop).
				Width(3).
				Height(barH).
				Radius(0, 3, 3, 0).
				Background(p.Orange)
		}

		iconSz := float32(22)
		svgSz := float32(18.5)
		if iconOnly {
			iconSz = 25
			svgSz = 21
		}

		switch {
		case dataSVG != nil:
			icCol := p.Ink
			if !active && !btn.Hovered() {
				icCol = p.Ink.Alpha(0.85)
			}
			ui.Icon(c, dataSVG).FontSize(svgSz).TextColor(icCol)
		case imgSrc != nil:
			ui.Image(c, imgSrc).Size(iconSz, iconSz).Fit(ui.Contain).Radius(4).Shrink(0)
		case iconType == "emoji" && rawIconVal != "":
			ui.Text(c, rawIconVal).FontSize(15).SingleLine()
		case iconType == "builtin":
			icCol := fg
			if active {
				icCol = p.Orange
			}
			if ic := builtinIntegrationSVG(rawIconVal); ic != nil {
				ui.Icon(c, ic).FontSize(svgSz).TextColor(icCol)
			}
		default:
			icCol := fg
			if active {
				icCol = p.Orange
			}
			if ic := theme.Icon("globe"); ic != nil {
				ui.Icon(c, ic).FontSize(svgSz).TextColor(icCol)
			}
		}

		if !iconOnly {
			txt := ui.Text(c, trimmedName).
				FontSize(10.5).
				TextColor(fg).
				MaxWidth(50).
				SingleLine().
				Ellipsis("…")
			if active {
				txt.FontWeight(650)
			}
		}
	})

	if btn.Clicked() {
		if n.cb.OnOpenIntegration != nil {
			n.cb.OnOpenIntegration(item)
			return
		}
		if isExternal {
			if u := strings.TrimSpace(item.URL); u != "" {
				c.Services().OpenURL(u)
			}
			return
		}
		id := itemID
		if id == "" {
			id = ariaLabel
		}
		n.store.OpenPluginPage("integration-"+id, id, ariaLabel, strings.TrimSpace(item.URL))
	}
}

func (n *NavRail) renderNavButton(
	c *ui.Context,
	p theme.Palette,
	snap navRailSnapshot,
	now time.Time,
	dest navDestination,
	tooltip string,
	active bool,
	isInChatSession bool,
	orangeBadgeCount int,
	showBlueDot bool,
	showRecDot bool,
	showBusyDot bool,
) ui.Element {
	btn := ui.ButtonBase(c).
		Key("nav-dest:"+dest.id).
		Size(54, 48).
		Radius(10).
		Column().
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(2.5).
		Cursor(ui.CursorPointer).
		Label(dest.label).
		Checked(active).
		Shrink(0)
	if tooltip != "" {
		btn.Tooltip(tooltip)
	}

	if active {
		btn.Background(p.CardBg).
			Border(1, p.BorderStrong)
		if !p.Dark {
			btn.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.85)).
				Shadow(0, 1, 3, 0, ui.RGBA(24, 23, 19, 0.09))
		} else {
			btn.InsetShadow(0, 1, 0, 0, ui.RGBA(255, 255, 255, 0.08))
		}
	} else if btn.Hovered() {
		btn.Background(p.CardHover).
			Border(1, p.Border)
	} else {
		btn.Border(1, ui.Transparent)
	}

	fg := p.Muted
	if active || btn.Hovered() {
		fg = p.Ink
	}

	btn.Children(func() {
		if active {
			// Crisp Braun ET66 orange left indicator bar
			ui.Box(c).
				Absolute().
				Left(0).
				Top(12).
				Width(3).
				Height(24).
				Radius(0, 3, 3, 0).
				Background(p.Orange)
		}
		if orangeBadgeCount > 0 {
			badgeText := strconv.Itoa(orangeBadgeCount)
			if orangeBadgeCount > 99 {
				badgeText = "99+"
			}
			ui.Box(c).
				Absolute().
				Top(2).
				Right(2).
				MinWidth(16).
				Height(15).
				Padding(0, 4).
				Radius(7.5).
				Background(p.Orange).
				Border(1, p.NavRailBg).
				Center().
				Children(func() {
					ui.Text(c, badgeText).
						FontSize(9).
						FontWeight(700).
						TextColor(ui.Hex("#FFFFFF")).
						NoWrap()
				})
		} else if showRecDot {
			// Pulsing red meeting recording dot matching Sidebar.tsx .sidebar-meeting-rec-dot
			pulsePhase := (now.UnixMilli() / 600) % 2
			haloAlpha := float32(0.28)
			if pulsePhase == 1 {
				haloAlpha = 0.52
			}
			c.After(600 * time.Millisecond)
			ui.Box(c).
				Absolute().
				Top(3).
				Right(4).
				Size(11, 11).
				Radius(6).
				Background(ui.RGBA(239, 68, 68, haloAlpha)).
				Center().
				Children(func() {
					ui.Box(c).
						Size(7, 7).
						Radius(4).
						Background(ui.Hex("#EF4444")).
						Border(1, p.NavRailBg)
				})
		} else if showBusyDot {
			// Active bot-group task indicator matching Sidebar.tsx GroupTaskIndicator
			ui.Box(c).
				Absolute().
				Top(4).
				Right(5).
				Size(8, 8).
				Radius(4).
				Background(p.Emerald).
				Border(1.5, p.NavRailBg)
		} else if showBlueDot {
			ui.Box(c).
				Absolute().
				Top(5).
				Right(6).
				Size(6.5, 6.5).
				Radius(3.5).
				Background(p.Blue).
				Border(1, p.NavRailBg)
		}
		if bmp := theme.UIIconBitmap(dest.skeuoIcon); bmp != nil {
			ui.Image(c, bmp).Size(26, 26).Fit(ui.Contain).Shrink(0)
		} else if ic := resolveNavIcon(dest.fallbackSVG); ic != nil {
			iconColor := fg
			if active {
				iconColor = p.Orange
			}
			ui.Icon(c, ic).FontSize(19).TextColor(iconColor)
		}
		txt := ui.Text(c, dest.label).FontSize(11).TextColor(fg).SingleLine()
		if active {
			txt.FontWeight(650)
		}
	})

	if btn.Clicked() {
		n.CloseHoverCards()
		switch {
		case dest.id == "chat" && isInChatSession:
			if n.cb.OnReturnChatHome != nil {
				n.cb.OnReturnChatHome()
			} else if n.store != nil {
				if snap.ConciergeBound || snap.NoosphereEnabled {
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
			if target := resolveSessionAccountTarget(snap); target.valid && n.cb.OnOpenAccountTarget != nil {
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
	}
	return btn
}

func (n *NavRail) renderToolItem(c *ui.Context, p theme.Palette, skeuoIcon, fallbackSVG, caption, ariaLabel, tip string, active bool) bool {
	btn := ui.ButtonBase(c).
		Key("nav-tool:"+ariaLabel).
		Size(54, 44).
		Radius(9).
		Column().
		AlignItems(ui.Center).
		Justify(ui.Center).
		Gap(2.5).
		Cursor(ui.CursorPointer).
		Label(ariaLabel).
		Tooltip(tip).
		Checked(active).
		Shrink(0)

	fg := p.Muted
	if active {
		btn.Background(p.CardBg).Border(1, p.BorderStrong)
		fg = p.Ink
	} else if btn.Hovered() {
		btn.Background(p.CardHover).Border(1, p.Border)
		fg = p.Ink
	} else {
		btn.Border(1, ui.Transparent)
	}

	btn.Children(func() {
		if active {
			ui.Box(c).
				Absolute().
				Left(0).
				Top(10).
				Width(3).
				Height(24).
				Radius(0, 3, 3, 0).
				Background(p.Orange)
		}
		if bmp := theme.UIIconBitmap(skeuoIcon); bmp != nil {
			ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain).Shrink(0)
		} else if ic := resolveNavIcon(fallbackSVG); ic != nil {
			ui.Icon(c, ic).FontSize(18).TextColor(fg)
		}
		ui.Text(c, caption).FontSize(10.5).TextColor(fg).SingleLine()
	})

	return btn.Clicked()
}
