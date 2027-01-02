// Package settings implements Astrorder MyGo's complete 13-Tab Native Settings
// Workbench and standalone Plugins & Extensions Marketplace with 1:1 Braun ET66
// WebView parity across Light & Dark themes, Desktop Hybrid/Pure, and WASM.
package settings

import (
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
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
	{ID: state.SettingsTabRedaction, Label: "隐私脱敏", Subtitle: "每张发给模型的浏览器截图、页面快照与网页哨兵采集内容都在本机完成敏感词替换", Icon: "shield", SkeuoIcon: "", Group: GroupBasic},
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
	rev       *state.LocalRev
	inputRev  *ui.Signal[uint64]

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
	hasGeneral        bool
	profile           api.OfficePersonaProfile
	routing           api.OfficeCommandCenterSettings
	governance        map[string]any
	hasWatches        bool
	watches           []api.WorkspaceWatchRule
	hasIdleReconn     bool
	idleReconnState   idleReconnectStatus
	hasIdleReconnResp bool
	idleReconnResp    api.IdleReconnectStatusResponse
	idleReconnErr     string
	idleReconnNotice  string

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
	hasSyncPreview    bool
	syncPreview       *api.ModelSyncPreview
	syncPreviewErr    string
	hasSyncJobs       bool
	syncJobs          []api.ModelSyncJob
	hasSyncJobStarted bool
	syncJobStarted    api.ModelSyncJob
	syncPollGen       uint64
	hasJevCfg         bool
	jevCfg            api.JevConfigView
	hasJevModels      bool
	jevModels         []api.JevModelItem
	jevModelsErr      string
	hasJevTest        bool
	jevTestOK         bool
	jevTestMsg        string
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
	hasExtensions      bool
	hasPluginSettings  bool
	extensions         []api.PluginSummary
	pluginSettings     api.PluginSettingsView
	pluginRollbacks    map[string]bool
	mpActionDone       bool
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
	diagReqSeq       uint64

	// About
	hasUpdateStatus   bool
	updateStatus      api.AppUpdateStatus
	updatePollGen     uint64
	hasUpdateApplyErr bool
	updateApplyErr    string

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
	hasRTK         bool
	rtkStatus      api.RTKStatus
	hasRTKEnvs     bool
	rtkEnvs        []api.EnvironmentInfo
	hasRTKSaved    bool
	rtkSaveFailed  bool
	rtkRollbackVal bool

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
		rev:          state.NewLocalRev(),
		inputRev:     ui.NewSignal[uint64](0).OwnedWrite(),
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
			pluginRollbacks: make(map[string]bool),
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

func (p *Page) localRev() *state.LocalRev {
	p.mu.Lock()
	if p.rev == nil {
		p.rev = state.NewLocalRev()
	}
	r := p.rev
	p.mu.Unlock()
	return r
}

func (p *Page) inputRevSig() *ui.Signal[uint64] {
	p.mu.Lock()
	if p.inputRev == nil {
		p.inputRev = ui.NewSignal[uint64](0).OwnedWrite()
	}
	sig := p.inputRev
	p.mu.Unlock()
	return sig
}

// bumpUI synchronously invalidates reactive settings views on the UI thread (handlers).
func (p *Page) bumpUI() {
	if p == nil {
		return
	}
	p.localRev().Bump()
}

// notifyAsync safely schedules a UI-thread reactive refresh from any goroutine.
func (p *Page) notifyAsync() {
	if p == nil {
		return
	}
	p.localRev().Notify()
}

// bumpInput notifies reactive input-dependent bindings (such as button Disabled checks)
// without remounting the enclosing tab Dynamic, keeping text input focus intact.
func (p *Page) bumpInput() {
	if p == nil {
		return
	}
	p.inputRevSig().Update(func(v uint64) uint64 { return v + 1 })
}

// bindInputDisabled wraps fn so it re-evaluates whenever a text field calls bumpInput.
func (p *Page) bindInputDisabled(fn func() bool) func() bool {
	sig := p.inputRevSig()
	return func() bool {
		_ = sig.Get()
		return fn()
	}
}

func copyToClipboard(text string) {
	if c := ui.Current(); c != nil {
		c.Clipboard().SetText(text)
	}
}

func openExternalURL(targetURL string) {
	_ = bridge.OpenExternal(targetURL, ui.Current())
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
	p.notifyAsync()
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
	p.notifyAsync()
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
	p.notifyAsync()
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
	p.notifyAsync()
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
	p.notifyAsync()
}

func (p *Page) isDark(c *ui.Context) bool {
	if p != nil && p.store != nil {
		return p.store.DarkSig().Get()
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

func (p *Page) ensureTabLoaded(tab string, force bool) {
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
		p.loadGeneralAsync()
	case state.SettingsTabModels:
		p.loadModelsAsync()
	case state.SettingsTabSecrets:
		p.loadSecretsAsync()
	case state.SettingsTabRedaction:
		p.loadRedactionAsync()
	case state.SettingsTabIntegrations:
		p.loadIntegrationsAsync()
	case state.SettingsTabShortcuts:
		p.loadShortcutsAsync()
	case state.SettingsTabPlugins:
		p.loadPluginsAsync()
	case state.SettingsTabDiagnostics:
		p.loadDiagnosticsAsync()
	case state.SettingsTabAbout:
		p.loadAboutAsync()
	case state.SettingsTabConnections:
		p.loadConnectionsAsync()
	case state.SettingsTabSkills:
		p.loadSkillsAsync()
	case state.SettingsTabRTK:
		p.loadRTKAsync()
	case state.SettingsTabNetwork:
		p.loadNetworkAsync()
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
	p.drainIdleReconnectLocked()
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
func (p *Page) View() {
	if p != nil {
		p.mu.Lock()
		p.standaloneMode = false
		p.mu.Unlock()
	}
	p.viewWorkbench(true, nil)
}

// ViewStandalone renders the Settings Workbench inside the dedicated desktop
// native window (OS title bar already displays "星序 · 设置", left rail includes
// the WebView StandaloneSettingsPage `← 返回主窗口` button).
func (p *Page) ViewStandalone(onBackToMain func()) {
	if p != nil {
		p.mu.Lock()
		p.standaloneMode = true
		p.mu.Unlock()
	}
	p.viewWorkbench(false, onBackToMain)
}

func (p *Page) viewWorkbench(showModalTopBar bool, onBackToMain func()) {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	rev := p.localRev()
	rev.BindUIContext(c)
	if p.store != nil {
		p.store.BindUIContext(c)
	}

	ui.Dynamic(func() {
		rev.Track()
		if p.store != nil {
			_ = p.store.RouteSig().Get()
			_ = p.store.PluginsSig().Get()
			_ = p.store.OverlaySig().Get()
			_ = p.store.ConnectionSig().Get()
		}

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
		if (p.general.appProfile == "office" && IsAdvancedTab(activeTab)) || !p.isTabPluginEnabled(activeTab) {
			activeTab = state.SettingsTabGeneral
			p.mu.Lock()
			p.activeTab = activeTab
			p.mu.Unlock()
			if p.store != nil {
				r, sub := p.store.CurrentRoute()
				if r == state.RouteSettings && sub != activeTab {
					p.store.OpenSettings(activeTab)
				}
			}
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
			p.ensureTabLoaded(activeTab, false)
		}

		dark := p.isDark(c)
		pal := theme.For(dark)
		st := tokensFor(pal)
		p.mdOpts.Theme = theme.MarkdownTheme(pal)
		p.mdOpts.WrapCode = true
		p.mdOpts.OnLink = func(u string) bool {
			openExternalURL(u)
			return true
		}

		ui.Column().
			Key("settings-workbench-root").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(st.paperBg)).
			Children(func() {
				if showModalTopBar {
					p.renderSettingsTopBar(pal, st)
				}
				ui.Row().
					Key("settings-workbench-body").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0), s.Background(st.paperBg)).
					Children(func() {
						p.renderTabRail(pal, st, activeTab, onBackToMain)
						p.renderContentPane(pal, st, activeTab)
					})
			})

		if p.plugins.drawerOpen {
			p.renderPluginConfigDrawerOverlay(pal, st)
		}
	})
}

func (p *Page) renderSettingsTopBar(pal theme.Palette, st settingsTokens) {
	bar := ui.Row().
		Key("settings-modal-topbar").
		Style(
			s.Width(s.Fill), s.Height(46), s.Padding(0, 18), s.Align(s.Center),
			s.Background(st.railBg), s.BorderColor(st.rim), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0),
			s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true}),
		)
	bar.Children(func() {
		ui.Text("设置").
			Style(s.FontSize(15), s.FontWeight(650), s.TextColor(pal.Ink), s.NoWrap(true))
		ui.Box().Style(s.Grow(1))
		if p.cb.OnClose != nil {
			closeBtn := ui.ButtonBase().Key("settings-rail-close").
				Style(
					s.Width(28), s.Height(28), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.NoShrink(true),
					s.TextColor(pal.Muted),
					s.Hover(
						s.Background(st.keyBg),
						s.BorderWidth(1, 1, 2, 1),
						s.BorderColor(st.keyBorder),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
							s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
						),
						s.TextColor(pal.Ink),
					),
				).Label("关闭设置").
				Tooltip("关闭设置")
			closeBtn.Children(func() {
				if svg := theme.Icon("x"); svg != nil {
					ui.Icon(svg).Style(s.FontSize(14))
				}
			})
			closeBtn.OnClick(func() {
				p.cb.OnClose()
			})
		}
	})
}

// ViewPluginsOnly renders the Plugins & Extensions Marketplace standalone for RoutePlugins
// without the 236px settings navigation rail.
func (p *Page) ViewPluginsOnly() {
	c := ui.Current()
	if p == nil || c == nil {
		return
	}
	p.mu.Lock()
	p.standaloneMode = false
	p.mu.Unlock()

	rev := p.localRev()
	rev.BindUIContext(c)
	if p.store != nil {
		p.store.BindUIContext(c)
	}

	ui.Dynamic(func() {
		rev.Track()
		if p.store != nil {
			_ = p.store.PluginsSig().Get()
		}
		p.drainAsync()
		p.ensureTabLoaded(state.SettingsTabPlugins, false)

		dark := p.isDark(c)
		pal := theme.For(dark)
		st := tokensFor(pal)

		ui.Column().
			Key("settings-plugins-standalone-root").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(st.paperBg)).
			Children(func() {
				ui.ScrollView().Key("settings-plugins-standalone-scroll").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
					Children(func() {
						ui.Row().
							Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(28, 36, 44, 36)).
							Children(func() {
								ui.Column().
									Style(s.Width(s.Fill), s.MaxWidth(1040), s.Gap(14)).
									Children(func() {
										p.renderPluginsTab(pal, true)
									})
							})
					})
			})

		if p.plugins.drawerOpen {
			p.renderPluginConfigDrawerOverlay(pal, st)
		}
	})
}

// isTabPluginEnabled gates plugin-backed settings tabs to stay aligned with React SettingsWorkbench.tsx.
func (p *Page) isTabPluginEnabled(tabID string) bool {
	if p == nil || p.store == nil {
		return true
	}
	switch tabID {
	case state.SettingsTabIntegrations:
		return p.store.IsPluginEnabled("sidebar-integrations")
	case state.SettingsTabRTK:
		return p.store.IsPluginEnabled("command-compression")
	default:
		return true
	}
}

func (p *Page) renderTabRail(pal theme.Palette, st settingsTokens, activeTab string, onBackToMain func()) {
	isOffice := p.general.appProfile == "office"
	effectiveMode := p.SettingsMode()
	showAdvanced := !isOffice && effectiveMode == SettingsModeAdvanced

	railAttrs := []s.Attr{
		s.Width(settingsRailWidth), s.Height(s.Fill), s.NoShrink(true),
		s.Background(st.railBg), s.BorderColor(st.rim), s.BorderWidth(0, 1, 0, 0),
	}
	if !pal.Dark {
		railAttrs = append(railAttrs, s.Shadow(s.BoxShadow{X: -1, Y: 0, Blur: 0, Spread: 0, Color: s.RGBA(255, 255, 255, 0.45), Inset: true}))
	}
	rail := ui.Column().
		Key("settings-tab-rail").
		Style(railAttrs...).
		Role(ui.RoleNavigation).
		Label("设置导航")
	rail.Children(func() {
		ui.ScrollView().Key("settings-rail-scroll").
			Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
			Children(func() {
				ui.Column().
					Style(s.Width(s.Fill), s.Padding(16, 14, 16, 14), s.Gap(4)).
					Children(func() {
						// Standalone window back button (matching StandaloneSettingsPage)
						if onBackToMain != nil {
							backBtn := ui.ButtonBase().Key("settings-back-btn").
								Style(
									s.Height(28), s.Padding(0, 10), s.Margin(0, 0, 10, 0), s.Gap(6), s.Radius(8),
									s.Align(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
									s.TextColor(pal.Muted),
									s.Hover(
										s.Background(st.keyBg),
										s.BorderWidth(1, 1, 2, 1),
										s.BorderColor(st.keyBorder),
										s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow}),
										s.TextColor(pal.Ink),
									),
								).Label("返回主窗口")
							backBtn.Children(func() {
								if svg := theme.Icon("arrow-left"); svg != nil {
									ui.Icon(svg).Style(s.FontSize(13), s.NoShrink(true))
								}
								ui.Text("返回主窗口").Style(s.FontSize(12.5), s.FontWeight(550), s.NoWrap(true))
							})
							backBtn.OnClick(func() {
								onBackToMain()
							})
						}

						// Top segmented control: [一般配置 | 高级配置]
						if !isOffice {
							ui.Box().
								Style(s.Width(s.Fill), s.Margin(0, 0, 10, 0)).
								Children(func() {
									braunSegmentedFullWidth(pal, "settings-mode-seg", []segOption{
										{Value: SettingsModeBasic, Label: "一般配置"},
										{Value: SettingsModeAdvanced, Label: "高级配置"},
									}, effectiveMode, func(next string) {
										p.SetSettingsMode(next)
										p.bumpUI()
									})
								})
						}

						// 9 Basic Tabs in exact WebView order (gated by plugin switches)
						for _, spec := range canonicalTabs {
							if spec.Advanced || !p.isTabPluginEnabled(spec.ID) {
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
							p.renderRailTabButton(pal, st, spec, label, spec.ID == activeTab)
						}

						// Advanced section or Expand button
						if !isOffice {
							if showAdvanced {
								ui.Box().
									Style(s.Width(s.Fill), s.Height(1), s.Margin(10, 4, 6, 4), s.Background(st.rim))
								ui.Text("高级与开发配置").
									Style(s.Font("monospace"), s.FontSize(10), s.FontWeight(650), s.TextColor(pal.Subtle), s.Padding(2, 10, 4, 10))
								for _, spec := range canonicalTabs {
									if !spec.Advanced || !p.isTabPluginEnabled(spec.ID) {
										continue
									}
									p.renderRailTabButton(pal, st, spec, spec.Label, spec.ID == activeTab)
								}
							} else {
								advCount := 0
								for _, spec := range canonicalTabs {
									if spec.Advanced && p.isTabPluginEnabled(spec.ID) {
										advCount++
									}
								}
								expBtn := ui.ButtonBase().Key("settings-expand-advanced").
									Style(
										s.Width(s.Fill), s.Padding(12, 10, 6, 10), s.Margin(10, 0, 0, 0), s.Gap(6),
										s.Align(s.Center), s.BorderColor(st.rim), s.Cursor(s.CursorPointer), s.BorderWidth(1, 0, 0, 0),
										s.TextColor(pal.Muted),
										s.Hover(s.TextColor(pal.Ink)),
									).
									Label(fmt.Sprintf("展开高级与开发配置 (%d)", advCount))
								expBtn.Children(func() {
									ui.Textf("展开高级与开发配置 (%d)", advCount).
										Style(s.FontSize(12), s.FontWeight(550), s.Grow(1), s.MinWidth(0), s.NoWrap(true))
									if ch := theme.Icon("chevron-right"); ch != nil {
										ui.Icon(ch).Style(s.FontSize(14), s.NoShrink(true))
									}
								})
								expBtn.OnClick(func() {
									p.SetSettingsMode(SettingsModeAdvanced)
									p.bumpUI()
								})
							}
						}
					})
			})
	})
}

func (p *Page) renderRailTabButton(pal theme.Palette, st settingsTokens, spec TabSpec, label string, active bool) {
	itemAttrs := []s.Attr{
		s.Width(s.Fill), s.Height(36), s.Padding(0, 11), s.Gap(9),
		s.Align(s.Center), s.Radius(9), s.Cursor(s.CursorPointer),
	}
	fw := s.Weight(500)
	if active {
		itemAttrs = append(itemAttrs,
			s.Background(st.keyBg),
			s.BorderWidth(1, 1, 2, 1),
			s.BorderColor(st.keyBorder),
			s.Shadow(
				s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
				s.BoxShadow{X: 0, Y: 2, Blur: 4, Spread: 0, Color: st.keyShadow},
			),
			s.TextColor(pal.Ink),
		)
		fw = 650
	} else {
		itemAttrs = append(itemAttrs,
			s.BorderWidth(1),
			s.BorderColor(s.Transparent),
			s.TextColor(pal.Muted),
			s.Hover(s.Background(st.railHover), s.BorderWidth(1), s.BorderColor(pal.Border), s.TextColor(pal.Ink)),
		)
	}
	item := ui.ButtonBase().Key("settings-nav-" + spec.ID).
		Style(itemAttrs...).
		Label(label)
	item.Children(func() {
		if active {
			ui.Box().
				Style(s.Position(s.Absolute), s.Left(0), s.Top(7), s.Width(3), s.Height(22), s.Background(st.orangeBar), s.Radius(0, 3, 3, 0))
		}
		ui.Box().
			Style(s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Children(func() {
				if spec.SkeuoIcon != "" {
					if bmp := theme.UIIconBitmap(spec.SkeuoIcon); bmp != nil {
						ui.Image(bmp).Fit(ui.Contain).Style(s.Width(18), s.Height(18), s.NoShrink(true))
						return
					}
				}
				if svg := theme.Icon(spec.Icon); svg != nil {
					ui.Icon(svg).Style(s.FontSize(16), s.NoShrink(true))
				}
			})
		ui.Text(label).
			Style(s.FontSize(13), s.FontWeight(fw), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
	})
	item.OnClick(func() {
		p.SetTab(spec.ID)
		p.lastStoreSubTab = spec.ID
		p.ensureTabLoaded(spec.ID, false)
		p.bumpUI()
	})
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

func (p *Page) renderContentPane(pal theme.Palette, st settingsTokens, activeTab string) {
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
			ui.Column().
				Key("settings-content-pane-redaction-webview").
				Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(st.paperBg), s.Overflow(s.Clip)).
				Children(func() {
					host.View(spec, nil)
				})
			return
		}
		p.ReleaseRedactionWebView()
	}

	// Capabilities Center is a full-bleed 3-column workbench with its own top control deck,
	// internal scrollable panes, and bottom status strip (matching SettingsWorkbench.tsx
	// data-tab-panel-skills="true" padding: 0; overflow: hidden).
	if activeTab == state.SettingsTabSkills {
		ui.Column().
			Key("settings-content-pane").
			Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(st.paperBg), s.Overflow(s.Clip)).
			Children(func() {
				p.renderSkillsTab(pal)
			})
		return
	}

	maxW := p.tabContentMaxWidth(activeTab)

	ui.Column().
		Key("settings-content-pane").
		Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(st.paperBg)).
		Children(func() {
			ui.ScrollView().Key("settings-content-scroll-"+activeTab).
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Row().
						Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(28, 36, 48, 36)).
						Children(func() {
							ui.Column().
								Style(s.Width(s.Fill), s.MaxWidth(maxW), s.Gap(14)).
								Children(func() {
									p.renderActiveTabBody(pal, activeTab)
								})
						})
				})
		})
}

func (p *Page) renderActiveTabBody(pal theme.Palette, activeTab string) {
	switch activeTab {
	case state.SettingsTabGeneral:
		p.renderGeneralTab(pal)
	case state.SettingsTabModels:
		p.renderModelsTab(pal)
	case state.SettingsTabSecrets:
		p.renderSecretsTab(pal)
	case state.SettingsTabRedaction:
		p.renderRedactionTab(pal)
	case state.SettingsTabIntegrations:
		p.renderIntegrationsTab(pal)
	case state.SettingsTabShortcuts:
		p.renderShortcutsTab(pal)
	case state.SettingsTabPlugins:
		p.renderPluginsTab(pal, false)
	case state.SettingsTabDiagnostics:
		p.renderDiagnosticsTab(pal)
	case state.SettingsTabAbout:
		p.renderAboutTab(pal)
	case state.SettingsTabConnections:
		p.renderConnectionsTab(pal)
	case state.SettingsTabSkills:
		p.renderSkillsTab(pal)
	case state.SettingsTabRTK:
		p.renderRTKTab(pal)
	case state.SettingsTabNetwork:
		p.renderNetworkTab(pal)
	default:
		p.renderGeneralTab(pal)
	}
}
