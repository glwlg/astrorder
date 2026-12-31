// Package settings implements Astrorder MyGo's complete 13-Tab Native Settings
// Workbench and standalone Plugins & Extensions Marketplace with 1:1 Braun ET66
// WebView parity across Light & Dark themes, Desktop Hybrid/Pure, and WASM.
package settings

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/plugins_host"
	"astrorder.dev/mygo/internal/perf"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Exact 236px Braun tactile settings navigation rail matching frontend/src/components/settings.css.
const settingsRailWidth float32 = 236

// SettingsMode controls whether the 4 Advanced & Developer tabs are expanded.
const (
	SettingsModeBasic    = "basic"
	SettingsModeAdvanced = "advanced"
)

// Callbacks wires top-level Settings Workbench actions back to the host shell.
type Callbacks struct {
	OnOpenPluginPage func(pluginID, pageID, title, url string)
	OnToggleTheme    func()
	OnTogglePerfHUD  func()
	OnClose          func()
	OnUpdateDaemon   func()
}

// TabGroup categorizes tabs in the 13-Tab Settings Workbench.
type TabGroup string

const (
	GroupBasic    TabGroup = "一般配置"
	GroupAdvanced TabGroup = "高级与开发配置"
	// Retained exported aliases for backwards compatibility.
	GroupSecurity TabGroup = "能力与安全"
	GroupSystem   TabGroup = "高级与系统"
)

// TabSpec describes one official tab in the 13-Tab Settings Workbench.
type TabSpec struct {
	ID        string
	Label     string
	Subtitle  string
	Icon      string // fallback SVG key
	SkeuoIcon string // Braun ET66 raster ui-*.webp stem (empty = SVG only, e.g. redaction)
	Group     TabGroup
	Advanced  bool
}

var tabAliases = map[string]string{
	"appearance":        state.SettingsTabGeneral,
	"desktop":           state.SettingsTabGeneral,
	"office":            state.SettingsTabGeneral,
	"services":          state.SettingsTabModels,
	"vault":             state.SettingsTabSecrets,
	"credentials":       state.SettingsTabSecrets,
	"privacy":           state.SettingsTabRedaction,
	"browser-redaction": state.SettingsTabRedaction,
	"extensions":        state.SettingsTabPlugins,
	"runtime":           state.SettingsTabPlugins,
	"local-runtime":     state.SettingsTabPlugins,
	"studio":            state.SettingsTabPlugins,
	"perf":              state.SettingsTabDiagnostics,
	"telemetry":         state.SettingsTabDiagnostics,
	"update":            state.SettingsTabAbout,
	"updates":           state.SettingsTabAbout,
	"version":           state.SettingsTabAbout,
	"agents":            state.SettingsTabConnections,
	"toolchain":         state.SettingsTabSkills,
}

// canonicalTabs matches frontend/src/features/settings/SettingsWorkbench.tsx 1:1:
// 9 Basic Tabs + 4 Advanced Tabs in exact order with exact Skeuo WebP icons.
var canonicalTabs = []TabSpec{
	// 9 Basic Tabs
	{ID: state.SettingsTabGeneral, Label: "常规与外观", Subtitle: "管理工作模式、桌面启动行为、明暗外观与界面主题配色", Icon: "sliders", SkeuoIcon: "sliders", Group: GroupBasic},
	{ID: state.SettingsTabModels, Label: "AI 供应商", Subtitle: "可直接对接已接入的 AI 助手引擎（免 API Key）或添加多个 AI 供应商", Icon: "cpu", SkeuoIcon: "compute", Group: GroupBasic},
	{ID: state.SettingsTabSecrets, Label: "密钥管理", Subtitle: "通用加密密钥保险库：本机加密保存任意平台的密钥并按专才 Bot 最小权限授权", Icon: "approval-strict", SkeuoIcon: "approval-strict", Group: GroupBasic},
	{ID: state.SettingsTabRedaction, Label: "隐私脱敏", Subtitle: "每张发给模型的浏览器截图与页面快照都在本机完成敏感词替换", Icon: "shield", SkeuoIcon: "", Group: GroupBasic},
	{ID: state.SettingsTabIntegrations, Label: "常用集成", Subtitle: "将常用办公站点、在线文档、企业邮箱或内部系统固定到侧边栏", Icon: "external-link", SkeuoIcon: "plug", Group: GroupBasic},
	{ID: state.SettingsTabShortcuts, Label: "快捷键", Subtitle: "修改后立即生效，自动保存在本机。Mac 使用 Command 代替 Ctrl。", Icon: "keyboard", SkeuoIcon: "keyboard", Group: GroupBasic},
	{ID: state.SettingsTabPlugins, Label: "功能与插件", Subtitle: "按能力分类管理全部工作台扩展、开发工具与本地运行时", Icon: "puzzle", SkeuoIcon: "plugins", Group: GroupBasic},
	{ID: state.SettingsTabDiagnostics, Label: "诊断与性能", Subtitle: "只读聚合本机客户端性能遥测与服务端请求日志，快速定位卡顿与慢接口", Icon: "activity", SkeuoIcon: "heartbeat", Group: GroupBasic},
	{ID: state.SettingsTabAbout, Label: "关于与更新", Subtitle: "查看当前星序版本、运行环境、构建信息与 GitHub 在线更新", Icon: "info", SkeuoIcon: "info", Group: GroupBasic},

	// 4 Advanced Tabs (shown under hairline divider + 高级与开发配置)
	{ID: state.SettingsTabConnections, Label: "环境与 Agent 连接", Subtitle: "管理本机、WSL 与 SSH 远程运行环境及各托管 Agent 连接状态", Icon: "terminal", SkeuoIcon: "desktop", Group: GroupAdvanced, Advanced: true},
	{ID: state.SettingsTabSkills, Label: "能力中心", Subtitle: "跨节点统一管理 Agent 技能、MCP 服务器、MCP 网关、复合插件与能力市场", Icon: "lightning", SkeuoIcon: "lightning", Group: GroupAdvanced, Advanced: true},
	{ID: state.SettingsTabRTK, Label: "命令输出压缩", Subtitle: "压缩 Agent 读取的命令输出，减少上下文中的冗余内容", Icon: "chart-line", SkeuoIcon: "analytics", Group: GroupAdvanced, Advanced: true},
	{ID: state.SettingsTabNetwork, Label: "网络与远程访问", Subtitle: "配置移动端 PWA、内网穿透域名及 CORS 跨域访问白名单", Icon: "globe", SkeuoIcon: "globe", Group: GroupAdvanced, Advanced: true},
}

// IsAdvancedTab reports whether tab belongs to the 4 Advanced & Developer tabs.
func IsAdvancedTab(tab string) bool {
	norm := NormalizeTab(tab)
	for _, spec := range canonicalTabs {
		if spec.ID == norm {
			return spec.Advanced
		}
	}
	return false
}

// AllTabs returns a fresh slice of all 13 canonical Settings Workbench tabs.
func AllTabs() []TabSpec {
	out := make([]TabSpec, len(canonicalTabs))
	copy(out, canonicalTabs)
	return out
}

// NormalizeTab canonicalizes tab IDs and aliases to one of the 13 official tab IDs,
// defaulting to state.SettingsTabGeneral when empty or unrecognized.
func NormalizeTab(tab string) string {
	clean := strings.ToLower(strings.TrimSpace(tab))
	if mapped, ok := tabAliases[clean]; ok {
		return mapped
	}
	for _, spec := range canonicalTabs {
		if spec.ID == clean {
			return spec.ID
		}
	}
	return state.SettingsTabGeneral
}

func tabSpecByID(id string) TabSpec {
	norm := NormalizeTab(id)
	for _, spec := range canonicalTabs {
		if spec.ID == norm {
			return spec
		}
	}
	return canonicalTabs[0]
}

// Page renders the complete 13-Tab Native Settings Workbench and the standalone
// Plugins & Extensions Marketplace (`ViewPluginsOnly`).
type Page struct {
	store     *state.Store
	client    *api.Client
	collector *perf.Collector
	cb        Callbacks

	mu sync.Mutex
	// Thread-safe async mailbox written by background HTTP goroutines and drained
	// on the UI thread at the start of every View/ViewPluginsOnly call.
	inbox asyncMailbox

	// Active tab & mode tracking (UI thread + SetTab safe via mu).
	activeTab       string
	lastStoreSubTab string
	settingsMode    string // "basic" | "advanced"
	standaloneMode  bool   // true when hosted in ViewStandalone (routes toasts to ToastWindowSettings)

	// On-demand WebView2 hosts for the Privacy Redaction tab (zero idle RAM when
	// viewing any other tab or when Settings window is hidden/closed).
	mainPluginHost       *plugins_host.Host
	standalonePluginHost *plugins_host.Host
	redactionWebActive   bool
	redactionActiveHost  *plugins_host.Host

	// Per-tab UI states (accessed strictly on the UI thread after drainAsync).
	general      generalTabState
	models       modelsTabState
	secrets      secretsTabState
	redaction    redactionTabState
	integrations integrationsTabState
	shortcuts    shortcutsTabState
	plugins      pluginsTabState
	diagnostics  diagnosticsTabState
	about        aboutTabState
	connections  connectionsTabState
	skills       skillsTabState
	rtk          rtkTabState
	network      networkTabState

	mdOpts markdown.Options
}

// asyncMailbox holds thread-safe results delivered by background HTTP requests.
type asyncMailbox struct {
	tabLoaded map[string]bool
	tabBusy   map[string]bool
	tabErr    map[string]string
	tabNotice map[string]string

	// General
	hasGeneral      bool
	profile         api.OfficePersonaProfile
	routing         api.OfficeCommandCenterSettings
	governance      map[string]any
	hasWatches      bool
	watches         []api.WorkspaceWatchRule
	hasIdleReconn   bool
	idleReconnState idleReconnectStatus

	// Models
	hasProviders      bool
	providersCfg      api.AIProvidersConfig
	hasHelperLLM      bool
	helperLLM         api.HelperLLMConfig
	hasKernels        bool
	kernelsStatus     map[string]any
	hasGatewayCfg     bool
	gatewayCfg        api.AnalyticsGatewayConfig
	hasSyncTargets    bool
	syncTargets       []api.CapabilityTarget
	hasBrowserEngine  bool
	browserEngine     string
	providerTestMsg   map[string]string
	helperTestMsg     string
	kernelOpMsg       string

	// Secrets
	hasSecrets     bool
	secretsResp    api.SecretsListResponse
	hasSecretAudit bool
	secretAudit    []api.SecretAuditRecord
	secretTestMsg  map[string]string

	// Redaction
	hasRedactionCfg   bool
	redactionCfg      api.BrowserRedactionConfig
	hasRedactionStats bool
	redactionStats    map[string]any
	hasRedactionTest  bool
	redactionTest     api.BrowserRedactionTestResult
	hasRedactionEvs   bool
	redactionEvents   []map[string]any

	// Integrations
	hasIntegrations bool
	integrations    []api.IntegrationItem
	intTestMsg      map[string]string
	hasIntMeta      bool
	intMetaTitle    string
	intMetaIcon     string

	// Shortcuts
	hasShortcuts bool
	shortcuts    []api.ShortcutActionSpec

	// Plugins
	hasPlugins         bool
	extensions         []api.PluginSummary
	pluginSettings     api.PluginSettingsView
	hasMarketplace     bool
	marketplace        []api.MarketplacePluginEntry
	hasPluginConfig    bool
	pluginConfigID     string
	pluginConfigResp   api.ExtensionConfigResponse
	pluginConfigErr    string
	hasPluginCfgSaved  bool
	pluginCfgSavedID   string
	pluginCfgSavedResp api.ExtensionConfigResponse
	pluginCfgSaveErr   string
	hasPluginCfgTest   bool
	pluginCfgTestID    string
	pluginCfgTestOK    bool
	pluginCfgTestMsg   string
	pendingPermPlugin  string
	pendingPerms       []string
	pendingPermDetail  string

	// Local Runtimes & Toolchain (/api/v1/toolchain/*)
	hasToolchainTargets   bool
	toolchainTargets      []api.ToolchainTarget
	hasToolchainReport    bool
	toolchainReportEnv    string
	toolchainReport       api.ToolchainReport
	toolchainErr          string
	hasToolchainNetwork   bool
	toolchainNetwork      api.ToolchainNetworkSettings
	hasToolchainNetSaved  bool
	toolchainNetSaved     api.ToolchainNetworkSettings
	toolchainNetErr       string
	hasToolchainJob       bool
	toolchainJob          api.ToolchainInstallJob
	toolchainJobErr       string
	hasToolchainVal       bool
	toolchainValTool      string
	toolchainVal          api.ToolchainValidateResult
	toolchainValErr       string
	hasToolchainPathSaved bool
	toolchainPathTool     string
	toolchainPathRes      api.ToolchainSaveExecutableResult
	toolchainPathErr      string
	toolchainPollGen      uint64

	// Diagnostics
	hasDiagSummary   bool
	diagSummary      api.ClientPerfSummary
	hasDiagDashboard bool
	diagDashboard    map[string]any

	// About
	hasUpdateStatus bool
	updateStatus    api.AppUpdateStatus

	// Connections
	hasConnections    bool
	connsSnap         api.ConnectionsSnapshot
	envs              []api.EnvironmentInfo
	connTestMsg       map[string]string
	hasUpgradeTargets bool
	upgradeTargets    []api.AgentUpgradeTarget
	upgradeTargetsErr string
	hasUpgradeJob     bool
	upgradeJob        *api.AgentUpgradeJob
	upgradeJobErr     string
	upgradePollGen    uint64

	// Capability Center (/api/v1/capabilities/* + /api/v1/mcp-gateway/*)
	hasCapTargets     bool
	capTargets        []api.CapabilityTarget
	hasCapSummary     bool
	capSummaryFor     string
	capSummary        api.CapabilitySummary
	hasDispatchJobs   bool
	dispatchJobs      []api.CapabilityDispatchJob
	hasMarketSearch   bool
	marketSearchRes   api.MarketSkillSearchResult
	hasMarketDone     bool
	mcpPingResults    map[string]mcpPingState
	hasGatewayState   bool
	gatewayState      api.MCPGatewayState
	gatewayProbes     map[string]gatewayProbeState
	hasGatewayToken   bool
	gatewayTokenInfo  api.MCPGatewayTokenInfo
	hasGatewayDispRes bool
	gatewayDispRes    api.MCPGatewayDispatchResponse

	// RTK
	hasRTK     bool
	rtkStatus  api.RTKStatus
	hasRTKEnvs bool
	rtkEnvs    []api.EnvironmentInfo

	// Network
	hasNetwork    bool
	networkCfg    api.NetworkConfig
	hasAuthCheck  bool
	authenticated bool
	healthCheckOK bool
	healthCheckAt string
}

// NewPage constructs a fully wired 13-Tab Settings Workbench + Plugins Hub page.
func NewPage(store *state.Store, client *api.Client, collector *perf.Collector, cb Callbacks) *Page {
	if store == nil {
		store = state.NewStore()
	}
	if collector == nil {
		collector = perf.NewCollector(256)
	}
	p := &Page{
		store:        store,
		client:       client,
		collector:    collector,
		cb:           cb,
		activeTab:    state.SettingsTabGeneral,
		settingsMode: SettingsModeBasic,
		inbox: asyncMailbox{
			tabLoaded:       make(map[string]bool),
			tabBusy:         make(map[string]bool),
			tabErr:          make(map[string]string),
			tabNotice:       make(map[string]string),
			providerTestMsg: make(map[string]string),
			secretTestMsg:   make(map[string]string),
			intTestMsg:      make(map[string]string),
			connTestMsg:     make(map[string]string),
			mcpPingResults:  make(map[string]mcpPingState),
			gatewayProbes:   make(map[string]gatewayProbeState),
		},
	}
	p.initGeneralDefaults()
	p.initModelsDefaults()
	p.initSecretsDefaults()
	p.initRedactionDefaults()
	p.initIntegrationsDefaults()
	p.initShortcutsDefaults()
	p.initPluginsDefaults()
	p.initDiagnosticsDefaults()
	p.initAboutDefaults()
	p.initConnectionsDefaults()
	p.initSkillsDefaults()
	p.initRTKDefaults()
	p.initNetworkDefaults()
	return p
}

// SetTab switches the active settings tab (accepting official IDs and aliases).
// Deep-linking to any of the 4 Advanced tabs automatically expands Advanced mode
// when not locked to Office profile (matching SettingsWorkbench.tsx).
func (p *Page) SetTab(tab string) {
	if p == nil {
		return
	}
	norm := NormalizeTab(tab)
	clean := strings.ToLower(strings.TrimSpace(tab))
	p.mu.Lock()
	p.activeTab = norm
	if IsAdvancedTab(norm) && p.general.appProfile != "office" {
		p.settingsMode = SettingsModeAdvanced
	}
	p.mu.Unlock()
	if clean == "runtime" || clean == "local-runtime" {
		p.plugins.category = PluginCatRuntime
		p.plugins.showMarketplace = false
	}
	if p.store != nil {
		r, sub := p.store.CurrentRoute()
		if r == state.RouteSettings && sub != norm {
			p.store.OpenSettings(norm)
		}
	}
}

// ActiveTab returns the currently selected canonical settings tab ID.
func (p *Page) ActiveTab() string {
	if p == nil {
		return state.SettingsTabGeneral
	}
	p.mu.Lock()
	t := p.activeTab
	p.mu.Unlock()
	return NormalizeTab(t)
}

// SetSettingsMode switches between SettingsModeBasic ("basic") and SettingsModeAdvanced ("advanced").
func (p *Page) SetSettingsMode(mode string) {
	if p == nil {
		return
	}
	next := SettingsModeBasic
	if strings.EqualFold(strings.TrimSpace(mode), SettingsModeAdvanced) {
		next = SettingsModeAdvanced
	}
	p.mu.Lock()
	if p.general.appProfile == "office" {
		next = SettingsModeBasic
	}
	p.settingsMode = next
	if next == SettingsModeBasic && IsAdvancedTab(p.activeTab) {
		p.activeTab = state.SettingsTabGeneral
	}
	p.mu.Unlock()
}

// SettingsMode returns the effective settings mode ("basic" or "advanced").
func (p *Page) SettingsMode() string {
	if p == nil {
		return SettingsModeBasic
	}
	p.mu.Lock()
	m := p.settingsMode
	isOffice := p.general.appProfile == "office"
	p.mu.Unlock()
	if isOffice {
		return SettingsModeBasic
	}
	if m == SettingsModeAdvanced {
		return SettingsModeAdvanced
	}
	return SettingsModeBasic
}

// SetMainPluginHost attaches the main-window plugins_host.Host so in-window
// RouteSettings can render the full WebView Privacy Redaction panel on demand.
func (p *Page) SetMainPluginHost(h *plugins_host.Host) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.mainPluginHost = h
	p.mu.Unlock()
}

// SetStandalonePluginHost attaches the dedicated standalone Settings-window
// plugins_host.Host (bound to settingsWindowManager's *mygo.Window) so the
// standalone Settings window renders Privacy Redaction inside its own window.
func (p *Page) SetStandalonePluginHost(h *plugins_host.Host) {
	if p == nil {
		return
	}
	p.mu.Lock()
	prev := p.standalonePluginHost
	wasActive := p.redactionWebActive && p.redactionActiveHost == prev
	p.standalonePluginHost = h
	if wasActive && prev != h {
		p.redactionWebActive = false
		p.redactionActiveHost = nil
	}
	p.mu.Unlock()
	if wasActive && prev != nil && prev != h {
		prev.Release()
	}
}

// RedactionWebViewerSpec returns the canonical zero-chrome ViewerSpec hosting
// the full React BrowserRedactionPage (/settings?tab=redaction&embed=1).
func RedactionWebViewerSpec() plugins_host.ViewerSpec {
	return plugins_host.ViewerSpec{
		Kind:             plugins_host.KindWebPlugin,
		PluginID:         "browser-redaction",
		PageID:           "redaction",
		Title:            "隐私脱敏",
		Subtitle:         "脱敏统计、实时拦截记录与规则词库",
		TargetURL:        "/settings?tab=redaction&embed=1",
		IconName:         "shield",
		HideToolbar:      true,
		HideCloseButtons: true,
	}
}

func (p *Page) activeRedactionHost() *plugins_host.Host {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.standaloneMode {
		return p.standalonePluginHost
	}
	return p.mainPluginHost
}

// ReleaseRedactionWebView immediately releases any active embedded WebView2
// process owned by the Privacy Redaction tab (called on tab switch, hide, close).
func (p *Page) ReleaseRedactionWebView() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.redactionWebActive {
		p.mu.Unlock()
		return
	}
	host := p.redactionActiveHost
	p.redactionWebActive = false
	p.redactionActiveHost = nil
	p.mu.Unlock()
	if host != nil {
		host.Release()
	}
}

// Refresh marks the currently active settings tab for fresh backend hydration
// on the next frame (exported for shell/tests).
func (p *Page) Refresh() {
	if p == nil {
		return
	}
	tab := p.ActiveTab()
	p.mu.Lock()
	p.inbox.tabLoaded[tab] = false
	var reloadHost *plugins_host.Host
	if tab == state.SettingsTabRedaction && p.redactionWebActive {
		reloadHost = p.redactionActiveHost
	}
	p.mu.Unlock()
	if reloadHost != nil && reloadHost.WebHost() != nil && reloadHost.WebHost().Supported() {
		_ = reloadHost.WebHost().Reload()
	}
}

func (p *Page) isDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
		var dark bool
		p.store.Read(func(st *state.State) {
			dark = st.Dark
		})
		return dark
	}
	if c != nil && c.Theme() != nil {
		return c.Theme().Dark
	}
	return false
}

func (p *Page) pushToast(msg string, kind state.ToastKind) {
	if p == nil || p.store == nil || strings.TrimSpace(msg) == "" {
		return
	}
	p.mu.Lock()
	standalone := p.standaloneMode
	p.mu.Unlock()
	targetWin := state.ToastWindowMain
	if standalone {
		targetWin = state.ToastWindowSettings
	}
	p.store.PushWindowToast(targetWin, msg, kind, 3*time.Second)
}

func (p *Page) setTabStatus(tab, errMsg, notice string) {
	p.mu.Lock()
	delete(p.inbox.tabErr, tab)
	delete(p.inbox.tabNotice, tab)
	p.mu.Unlock()
	if strings.TrimSpace(errMsg) != "" {
		p.pushToast(errMsg, state.ToastError)
		return
	}
	if strings.TrimSpace(notice) != "" {
		p.pushToast(notice, state.ToastSuccess)
	}
}

func (p *Page) tabMeta(tab string) (busy bool, errMsg string, notice string) {
	p.mu.Lock()
	busy = p.inbox.tabBusy[tab]
	errMsg = p.inbox.tabErr[tab]
	notice = p.inbox.tabNotice[tab]
	p.mu.Unlock()
	return busy, errMsg, notice
}

func (p *Page) ensureTabLoaded(tab string, svc ui.Services, force bool) {
	if p == nil || p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.inbox.tabLoaded[tab] || p.inbox.tabBusy[tab]) {
		p.mu.Unlock()
		return
	}
	p.inbox.tabLoaded[tab] = true
	p.inbox.tabBusy[tab] = true
	delete(p.inbox.tabErr, tab)
	p.mu.Unlock()

	switch tab {
	case state.SettingsTabGeneral:
		p.loadGeneralAsync(svc)
	case state.SettingsTabModels:
		p.loadModelsAsync(svc)
	case state.SettingsTabSecrets:
		p.loadSecretsAsync(svc)
	case state.SettingsTabRedaction:
		p.loadRedactionAsync(svc)
	case state.SettingsTabIntegrations:
		p.loadIntegrationsAsync(svc)
	case state.SettingsTabShortcuts:
		p.loadShortcutsAsync(svc)
	case state.SettingsTabPlugins:
		p.loadPluginsAsync(svc)
	case state.SettingsTabDiagnostics:
		p.loadDiagnosticsAsync(svc)
	case state.SettingsTabAbout:
		p.loadAboutAsync(svc)
	case state.SettingsTabConnections:
		p.loadConnectionsAsync(svc)
	case state.SettingsTabSkills:
		p.loadSkillsAsync(svc)
	case state.SettingsTabRTK:
		p.loadRTKAsync(svc)
	case state.SettingsTabNetwork:
		p.loadNetworkAsync(svc)
	default:
		p.mu.Lock()
		p.inbox.tabBusy[tab] = false
		p.mu.Unlock()
	}
}

func (p *Page) drainAsync() {
	type pendingToast struct {
		msg  string
		kind state.ToastKind
	}
	var toasts []pendingToast

	p.mu.Lock()
	p.drainGeneralLocked()
	p.drainModelsLocked()
	p.drainSecretsLocked()
	p.drainRedactionLocked()
	p.drainIntegrationsLocked()
	p.drainShortcutsLocked()
	p.drainPluginsLocked()
	p.drainDiagnosticsLocked()
	p.drainAboutLocked()
	p.drainConnectionsLocked()
	p.drainSkillsLocked()
	p.drainRTKLocked()
	p.drainNetworkLocked()

	// Route any transient tabErr/tabNotice messages directly to window-scoped
	// floating toasts so Settings pages never suffer in-flow layout shift.
	for tab, msg := range p.inbox.tabErr {
		delete(p.inbox.tabErr, tab)
		if strings.TrimSpace(msg) != "" {
			toasts = append(toasts, pendingToast{msg: msg, kind: state.ToastError})
		}
	}
	for tab, msg := range p.inbox.tabNotice {
		delete(p.inbox.tabNotice, tab)
		if strings.TrimSpace(msg) != "" {
			toasts = append(toasts, pendingToast{msg: msg, kind: state.ToastSuccess})
		}
	}
	p.mu.Unlock()

	for _, t := range toasts {
		p.pushToast(t.msg, t.kind)
	}
}

// View renders the 1:1 Braun ET66 Settings Workbench with clean Settings modal
// top bar (`设置` on left, close `×` on right), 236px left rail (`[一般配置 | 高级配置]`
// + 9 Basic Tabs + expandable 4 Advanced Tabs), and centered warm-paper right canvas.
func (p *Page) View(c *ui.Context) {
	if p != nil {
		p.mu.Lock()
		p.standaloneMode = false
		p.mu.Unlock()
	}
	p.viewWorkbench(c, true, nil)
}

// ViewStandalone renders the Settings Workbench inside the dedicated desktop
// native window (OS title bar already displays "星序 · 设置", left rail includes
// the WebView StandaloneSettingsPage `← 返回主窗口` button).
func (p *Page) ViewStandalone(c *ui.Context, onBackToMain func()) {
	if p != nil {
		p.mu.Lock()
		p.standaloneMode = true
		p.mu.Unlock()
	}
	p.viewWorkbench(c, false, onBackToMain)
}

func (p *Page) viewWorkbench(c *ui.Context, showModalTopBar bool, onBackToMain func()) {
	if p == nil || c == nil {
		return
	}
	svc := c.Services()

	// Synchronize if external navigation called store.OpenSettings(tab).
	if p.store != nil {
		route, sub := p.store.CurrentRoute()
		if route == state.RouteSettings && sub != "" && sub != p.lastStoreSubTab {
			norm := NormalizeTab(sub)
			p.lastStoreSubTab = sub
			p.mu.Lock()
			p.activeTab = norm
			if IsAdvancedTab(norm) && p.general.appProfile != "office" {
				p.settingsMode = SettingsModeAdvanced
			}
			p.mu.Unlock()
		}
	}

	p.drainAsync()
	activeTab := p.ActiveTab()
	if p.general.appProfile == "office" && IsAdvancedTab(activeTab) {
		activeTab = state.SettingsTabGeneral
		p.SetTab(activeTab)
	}
	if activeTab != state.SettingsTabPlugins && p.plugins.drawerOpen {
		p.closePluginConfigDrawer()
	}
	if activeTab != state.SettingsTabRedaction {
		p.ReleaseRedactionWebView()
	}
	useRedactionWebView := false
	if activeTab == state.SettingsTabRedaction {
		if h := p.activeRedactionHost(); h != nil && h.WebHost() != nil && h.WebHost().Supported() {
			useRedactionWebView = true
		}
	}
	if !useRedactionWebView {
		p.ensureTabLoaded(activeTab, svc, false)
	}

	dark := p.isDark(c)
	pal := theme.For(dark)
	st := tokensFor(pal)
	p.mdOpts.Theme = theme.MarkdownTheme(pal)
	p.mdOpts.WrapCode = true

	ui.Column(c).
		Key("settings-workbench-root").
		Fill().
		Background(st.paperBg).
		Children(func() {
			if showModalTopBar {
				p.renderSettingsTopBar(c, pal, st)
			}
			ui.Row(c).
				Key("settings-workbench-body").
				Grow(1).
				FillWidth().
				MinHeight(0).
				Background(st.paperBg).
				Children(func() {
					p.renderTabRail(c, pal, st, activeTab, onBackToMain, svc)
					p.renderContentPane(c, pal, st, activeTab, svc)
				})
		})

	if p.plugins.drawerOpen {
		p.renderPluginConfigDrawerOverlay(c, pal, st, svc)
	}
}

func (p *Page) renderSettingsTopBar(c *ui.Context, pal theme.Palette, st settingsTokens) {
	bar := ui.Row(c).
		Key("settings-modal-topbar").
		FillWidth().
		Height(46).
		Padding(0, 18).
		AlignItems(ui.Center).
		Background(st.railBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(st.rim).
		Shrink(0)
	bar.InsetShadow(0, 1, 0, 0, st.keyHighlight)
	bar.Children(func() {
		ui.Text(c, "设置").
			FontSize(15).
			FontWeight(650).
			TextColor(pal.Ink).
			NoWrap()
		ui.Box(c).Grow(1)
		if p.cb.OnClose != nil {
			closeBtn := ui.ButtonBase(c.Key("settings-rail-close")).
				Size(28, 28).
				Radius(7).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Cursor(ui.CursorPointer).
				Label("关闭设置").
				Tooltip("关闭设置").
				Shrink(0)
			fg := pal.Muted
			if closeBtn.Hovered() {
				closeBtn.Background(st.keyBg).
					BorderWidth(1, 1, 2, 1).
					BorderColor(st.keyBorder).
					InsetShadow(0, 1, 0, 0, st.keyHighlight).
					Shadow(0, 1, 2, 0, st.keyShadow)
				fg = pal.Ink
			}
			closeBtn.Children(func() {
				if svg := theme.Icon("x"); svg != nil {
					ui.Icon(c, svg).FontSize(14).TextColor(fg)
				}
			})
			if closeBtn.Clicked() {
				p.cb.OnClose()
			}
		}
	})
}

// ViewPluginsOnly renders the Plugins & Extensions Marketplace standalone for RoutePlugins
// without the 236px settings navigation rail.
func (p *Page) ViewPluginsOnly(c *ui.Context) {
	if p == nil || c == nil {
		return
	}
	p.mu.Lock()
	p.standaloneMode = false
	p.mu.Unlock()
	svc := c.Services()
	p.drainAsync()
	p.ensureTabLoaded(state.SettingsTabPlugins, svc, false)

	dark := p.isDark(c)
	pal := theme.For(dark)
	st := tokensFor(pal)

	ui.Column(c).
		Key("settings-plugins-standalone-root").
		Fill().
		Background(st.paperBg).
		Children(func() {
			ui.Scroll(c.Key("settings-plugins-standalone-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Row(c).
						FillWidth().
						Justify(ui.Center).
						Padding(28, 36, 44, 36).
						Children(func() {
							ui.Column(c).
								FillWidth().
								MaxWidth(1040).
								Gap(14).
								Children(func() {
									p.renderPluginsTab(c, pal, svc, true)
								})
						})
				})
		})

	if p.plugins.drawerOpen {
		p.renderPluginConfigDrawerOverlay(c, pal, st, svc)
	}
}

func (p *Page) renderTabRail(c *ui.Context, pal theme.Palette, st settingsTokens, activeTab string, onBackToMain func(), svc ui.Services) {
	isOffice := p.general.appProfile == "office"
	effectiveMode := p.SettingsMode()
	showAdvanced := !isOffice && effectiveMode == SettingsModeAdvanced

	rail := ui.Column(c).
		Key("settings-tab-rail").
		Width(settingsRailWidth).
		FillHeight().
		Shrink(0).
		Background(st.railBg).
		BorderWidth(0, 1, 0, 0).
		BorderColor(st.rim).
		Role(ui.RoleNavigation).
		Label("设置导航")
	if !pal.Dark {
		rail.InsetShadow(-1, 0, 0, 0, ui.RGBA(255, 255, 255, 0.45))
	}
	rail.Children(func() {
		ui.Scroll(c.Key("settings-rail-scroll")).
			Grow(1).
			FillWidth().
			MinHeight(0).
			Children(func() {
				ui.Column(c).
					FillWidth().
					Padding(16, 14, 16, 14).
					Gap(4).
					Children(func() {
						// Standalone window back button (matching StandaloneSettingsPage)
						if onBackToMain != nil {
							backBtn := ui.ButtonBase(c.Key("settings-back-btn")).
								Height(28).
								Padding(0, 10).
								Margin(0, 0, 10, 0).
								Gap(6).
								Radius(8).
								AlignItems(ui.Center).
								Cursor(ui.CursorPointer).
								Label("返回主窗口").
								Shrink(0)
							bfg := pal.Muted
							if backBtn.Hovered() {
								backBtn.Background(st.keyBg).
									BorderWidth(1, 1, 2, 1).
									BorderColor(st.keyBorder).
									Shadow(0, 1, 2, 0, st.keyShadow)
								bfg = pal.Ink
							}
							backBtn.Children(func() {
								if svg := theme.Icon("arrow-left"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(bfg).Shrink(0)
								}
								ui.Text(c, "返回主窗口").FontSize(12.5).FontWeight(550).TextColor(bfg).NoWrap()
							})
							if backBtn.Clicked() {
								onBackToMain()
							}
						}

						// Top segmented control: [一般配置 | 高级配置]
						if !isOffice {
							ui.Box(c).
								FillWidth().
								Margin(0, 0, 10, 0).
								Children(func() {
									if next, changed := braunSegmentedFullWidth(c, pal, "settings-mode-seg", []segOption{
										{Value: SettingsModeBasic, Label: "一般配置"},
										{Value: SettingsModeAdvanced, Label: "高级配置"},
									}, effectiveMode); changed {
										p.SetSettingsMode(next)
									}
								})
						}

						// 9 Basic Tabs in exact WebView order
						for _, spec := range canonicalTabs {
							if spec.Advanced {
								continue
							}
							label := spec.Label
							if isOffice {
								switch spec.ID {
								case state.SettingsTabIntegrations:
									label = "常用网站"
								case state.SettingsTabPlugins:
									label = "功能开关"
								}
							}
							p.renderRailTabButton(c, pal, st, spec, label, spec.ID == activeTab, svc)
						}

						// Advanced section or Expand button
						if !isOffice {
							if showAdvanced {
								ui.Box(c).
									FillWidth().
									Height(1).
									Margin(10, 4, 6, 4).
									Background(st.rim)
								ui.Text(c, "高级与开发配置").
									Font("monospace").
									FontSize(10).
									FontWeight(650).
									TextColor(pal.Subtle).
									Padding(2, 10, 4, 10)
								for _, spec := range canonicalTabs {
									if !spec.Advanced {
										continue
									}
									p.renderRailTabButton(c, pal, st, spec, spec.Label, spec.ID == activeTab, svc)
								}
							} else {
								advCount := 0
								for _, spec := range canonicalTabs {
									if spec.Advanced {
										advCount++
									}
								}
								expBtn := ui.ButtonBase(c.Key("settings-expand-advanced")).
									FillWidth().
									Padding(12, 10, 6, 10).
									Margin(10, 0, 0, 0).
									Gap(6).
									AlignItems(ui.Center).
									BorderWidth(1, 0, 0, 0).
									BorderColor(st.rim).
									Cursor(ui.CursorPointer).
									Label(fmt.Sprintf("展开高级与开发配置 (%d)", advCount))
								efg := pal.Muted
								if expBtn.Hovered() {
									efg = pal.Ink
								}
								expBtn.Children(func() {
									ui.Text(c, fmt.Sprintf("展开高级与开发配置 (%d)", advCount)).
										FontSize(12).
										FontWeight(550).
										TextColor(efg).
										Grow(1).
										MinWidth(0).
										NoWrap()
									if ch := theme.Icon("chevron-right"); ch != nil {
										ui.Icon(c, ch).FontSize(14).TextColor(efg).Shrink(0)
									}
								})
								if expBtn.Clicked() {
									p.SetSettingsMode(SettingsModeAdvanced)
								}
							}
						}
					})
			})
	})
}

func (p *Page) renderRailTabButton(c *ui.Context, pal theme.Palette, st settingsTokens, spec TabSpec, label string, active bool, svc ui.Services) {
	item := ui.ButtonBase(c.Key("settings-nav-" + spec.ID)).
		FillWidth().
		Height(36).
		Padding(0, 11).
		Gap(9).
		AlignItems(ui.Center).
		Radius(9).
		Cursor(ui.CursorPointer).
		Label(label)
	fg := pal.Muted
	iconCol := pal.Muted
	if active {
		item.Background(st.keyBg).
			BorderWidth(1, 1, 2, 1).
			BorderColor(st.keyBorder).
			InsetShadow(0, 1, 0, 0, st.keyHighlight).
			Shadow(0, 2, 4, 0, st.keyShadow)
		fg = pal.Ink
		iconCol = pal.Ink
	} else if item.Hovered() {
		item.Background(st.railHover).Border(1, pal.Border)
		fg = pal.Ink
		iconCol = pal.Ink
	} else {
		item.Border(1, ui.Transparent)
	}
	item.Children(func() {
		if active {
			ui.Box(c).
				Absolute().
				Left(0).
				Top(7).
				Width(3).
				Height(22).
				Radius(0, 3, 3, 0).
				Background(st.orangeBar)
		}
		ui.Box(c).
			Size(18, 18).
			Center().
			Shrink(0).
			Children(func() {
				if spec.SkeuoIcon != "" {
					if bmp := theme.UIIconBitmap(spec.SkeuoIcon); bmp != nil {
						ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Shrink(0)
						return
					}
				}
				if svg := theme.Icon(spec.Icon); svg != nil {
					ui.Icon(c, svg).FontSize(16).TextColor(iconCol).Shrink(0)
				}
			})
		t := ui.Text(c, label).
			FontSize(13).
			TextColor(fg).
			SingleLine().
			Ellipsis("…").
			Grow(1).
			MinWidth(0)
		if active {
			t.FontWeight(650)
		} else {
			t.FontWeight(500)
		}
	})
	if item.Clicked() {
		p.SetTab(spec.ID)
		p.lastStoreSubTab = spec.ID
		p.ensureTabLoaded(spec.ID, svc, false)
	}
}

func (p *Page) tabContentMaxWidth(activeTab string) float32 {
	switch activeTab {
	case state.SettingsTabPlugins, state.SettingsTabConnections, state.SettingsTabSkills, state.SettingsTabRedaction:
		return 980
	case state.SettingsTabDiagnostics, state.SettingsTabSecrets, state.SettingsTabIntegrations, state.SettingsTabShortcuts, state.SettingsTabNetwork:
		return 900
	default:
		// Editorial columns (general, models, about, rtk): generous clean 820px max width.
		return 820
	}
}

func (p *Page) renderContentPane(c *ui.Context, pal theme.Palette, st settingsTokens, activeTab string, svc ui.Services) {
	// Privacy Redaction tab: render the full WebView BrowserRedactionPage (stats Sankey,
	// live request/value audit log, company wordbook & sandbox) flush inside the right pane
	// when WebView2 is available; falls back cleanly to the native form on headless/WASM/pure builds.
	if activeTab == state.SettingsTabRedaction {
		if host := p.activeRedactionHost(); host != nil && host.WebHost() != nil && host.WebHost().Supported() {
			p.mu.Lock()
			prevHost := p.redactionActiveHost
			p.redactionWebActive = true
			p.redactionActiveHost = host
			p.mu.Unlock()
			if prevHost != nil && prevHost != host {
				prevHost.Release()
			}
			spec := RedactionWebViewerSpec()
			ui.Column(c).
				Key("settings-content-pane-redaction-webview").
				Grow(1).
				MinWidth(0).
				FillHeight().
				Background(st.paperBg).
				Clip().
				Children(func() {
					host.View(c, spec, nil)
				})
			return
		}
		p.ReleaseRedactionWebView()
	}

	// Capabilities Center is a full-bleed 3-column workbench with its own top control deck,
	// internal scrollable panes, and bottom status strip (matching SettingsWorkbench.tsx
	// data-tab-panel-skills="true" padding: 0; overflow: hidden).
	if activeTab == state.SettingsTabSkills {
		ui.Column(c).
			Key("settings-content-pane").
			Grow(1).
			MinWidth(0).
			FillHeight().
			Background(st.paperBg).
			Clip().
			Children(func() {
				p.renderSkillsTab(c, pal, svc)
			})
		return
	}

	maxW := p.tabContentMaxWidth(activeTab)

	ui.Column(c).
		Key("settings-content-pane").
		Grow(1).
		MinWidth(0).
		FillHeight().
		Background(st.paperBg).
		Children(func() {
			ui.Scroll(c.Key("settings-content-scroll-" + activeTab)).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Row(c).
						FillWidth().
						Justify(ui.Center).
						Padding(28, 36, 48, 36).
						Children(func() {
							ui.Column(c).
								FillWidth().
								MaxWidth(maxW).
								Gap(14).
								Children(func() {
									p.renderActiveTabBody(c, pal, activeTab, svc)
								})
						})
				})
		})
}

func (p *Page) renderActiveTabBody(c *ui.Context, pal theme.Palette, activeTab string, svc ui.Services) {
	switch activeTab {
	case state.SettingsTabGeneral:
		p.renderGeneralTab(c, pal, svc)
	case state.SettingsTabModels:
		p.renderModelsTab(c, pal, svc)
	case state.SettingsTabSecrets:
		p.renderSecretsTab(c, pal, svc)
	case state.SettingsTabRedaction:
		p.renderRedactionTab(c, pal, svc)
	case state.SettingsTabIntegrations:
		p.renderIntegrationsTab(c, pal, svc)
	case state.SettingsTabShortcuts:
		p.renderShortcutsTab(c, pal, svc)
	case state.SettingsTabPlugins:
		p.renderPluginsTab(c, pal, svc, false)
	case state.SettingsTabDiagnostics:
		p.renderDiagnosticsTab(c, pal, svc)
	case state.SettingsTabAbout:
		p.renderAboutTab(c, pal, svc)
	case state.SettingsTabConnections:
		p.renderConnectionsTab(c, pal, svc)
	case state.SettingsTabSkills:
		p.renderSkillsTab(c, pal, svc)
	case state.SettingsTabRTK:
		p.renderRTKTab(c, pal, svc)
	case state.SettingsTabNetwork:
		p.renderNetworkTab(c, pal, svc)
	default:
		p.renderGeneralTab(c, pal, svc)
	}
}
