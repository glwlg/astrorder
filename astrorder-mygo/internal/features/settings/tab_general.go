package settings

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// AppearanceState represents the persisted appearance preferences synced between
// Settings (tab_general.go) and the host Workbench.
type AppearanceState struct {
	ThemeMode    string // "system" | "light" | "dark"
	OLEDBlack    bool
	AccentPreset string // "braun-orange" | "graphite" | "cobalt" | "emerald" | "amber" | "terracotta"
}

// NormalizeThemeMode canonicalizes theme mode strings to "system", "light", or "dark".
func NormalizeThemeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	case "system", "auto":
		return "system"
	default:
		return "system"
	}
}

type idleReconnectStatus struct {
	Enabled        bool   `json:"enabled"`
	WindowStart    string `json:"window_start"`
	WindowEnd      string `json:"window_end"`
	IdleMinutes    int    `json:"idle_minutes"`
	NextRunAt      string `json:"next_run_at,omitempty"`
	LastRunAt      string `json:"last_run_at,omitempty"`
	LastSummary    string `json:"last_summary,omitempty"`
	IdleAgentCount int    `json:"idle_agent_count,omitempty"`
}

type generalTabState struct {
	// Work mode & desktop preferences (matching GeneralSettingsPage.tsx)
	appProfile         string // "developer" | "office"
	pendingAppProfile  string
	hasPendingProfile  bool
	appProfileSeq      uint64
	onAppProfileChange func(mode string)

	desktopNotify         bool
	pendingDesktopNotify  bool
	hasPendingNotify      bool
	onDesktopNotifyChange func(enabled bool)
	onTestNotification    func() error

	autoLaunch         bool
	autoLaunchSynced   bool
	openAtLoginGet     func() bool
	openAtLoginSet     func(enabled bool) error

	// Agent idle reconnect (matching AgentIdleReconnectSetting.tsx)
	idleEnabled     bool
	idleWindowStart string
	idleWindowEnd   string
	idleMinutesText string
	idleStatus      idleReconnectStatus
	idleNotice      string

	// Office Persona draft (matching OfficePersonaCard.tsx)
	displayName     string
	role            string
	department      string
	defaultAudience string
	writingStyle    string
	toneRules       string
	glossary        string
	avoidWords      string
	autoInjectChat  bool

	// Office Command Center routing draft (matching OfficeCommandCenterCard.tsx)
	routingEnabled bool
	routingSession string
	routingSilent  bool
	routingOAOnly  bool
	routingPrompt  string

	// Workspace file watches (matching WorkspaceWatchCard.tsx)
	watches []api.WorkspaceWatchRule

	// Office Governance draft (aligned 1:1 with backend store.ProjectGovernanceConfig)
	govSensitivityRules string
	govSelfHostedModels string
	govMaxCharsText     string
	govAgentMasked      map[string]bool
	govTagProfiles      map[string][]string
	govNewTag           string
	govNewProfilePath   string
	govRaw              map[string]any

	// Appearance settings (matching AppearanceSettingsPage.tsx)
	appearanceMode     string // "light" | "dark" | "system"
	oledBlack          bool
	accentPreset       string
	pendingAppearance  AppearanceState
	hasPendingAppear   bool
	onAppearanceChange func(AppearanceState)
}

type writingStyleOption struct {
	ID    string
	Title string
	Desc  string
}

var writingStyleOptions = []writingStyleOption{
	{ID: "concise_exec", Title: "精炼高管", Desc: "结论先行、分点量化，适合周报与管理层汇报"},
	{ID: "formal_doc", Title: "正式公文", Desc: "措辞严谨、结构完整，适合制度方案与正式评审"},
	{ID: "friendly_sync", Title: "轻松同步", Desc: "自然直白、节奏紧凑，适合团队日常协作对齐"},
	{ID: "client_facing", Title: "对外客户", Desc: "专业得体、以价值为导向，适合客户沟通与邮件"},
}

type accentPresetSpec struct {
	ID    string
	Label string
	Desc  string
	Hex   string
}

var accentPresets = []accentPresetSpec{
	{ID: "braun-orange", Label: "经典信号橙", Desc: "Braun ET66 原生信号橙", Hex: "#DC6028"},
	{ID: "graphite", Label: "石墨墨黑", Desc: "低饱和度极简工业炭黑", Hex: "#2B2E35"},
	{ID: "cobalt", Label: "深海钴蓝", Desc: "冷静高对比研发仪表蓝", Hex: "#2D6CDF"},
	{ID: "emerald", Label: "翡翠松绿", Desc: "自然舒缓长时间阅读绿", Hex: "#2F7D57"},
	{ID: "amber", Label: "琥珀暖金", Desc: "复古仪器表盘暖琥珀色", Hex: "#B7791F"},
	{ID: "terracotta", Label: "陶土砖红", Desc: "温润手作纸感陶土赤红", Hex: "#B84A39"},
}

func (p *Page) initGeneralDefaults() {
	curAppear := theme.Appearance()
	p.general = generalTabState{
		appProfile:      "developer",
		desktopNotify:   true,
		autoLaunch:      false,
		idleEnabled:     true,
		idleWindowStart: "03:00",
		idleWindowEnd:   "06:00",
		idleMinutesText: "10",
		idleStatus: idleReconnectStatus{
			Enabled:     true,
			WindowStart: "03:00",
			WindowEnd:   "06:00",
			IdleMinutes: 10,
			LastSummary: "每日凌晨低峰自动巡检空闲 Agent 长连接",
		},
		writingStyle:   "concise_exec",
		govMaxCharsText: "6000",
		govAgentMasked: map[string]bool{},
		govTagProfiles: map[string][]string{},
		govNewTag:      "公司",
		govRaw:         map[string]any{},
		appearanceMode: "system",
		oledBlack:      curAppear.OLEDBlack,
		accentPreset:   curAppear.AccentPreset,
	}
}

// SetAppearanceChangeCallback wires user-initiated appearance edits (theme mode,
// OLED pure black, accent preset) back to the host Workbench for real-time sync and persistence.
func (p *Page) SetAppearanceChangeCallback(fn func(AppearanceState)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.onAppearanceChange = fn
	p.mu.Unlock()
}

// SyncAppearance synchronizes persisted host appearance preferences into the General tab.
func (p *Page) SyncAppearance(a AppearanceState) {
	if p == nil {
		return
	}
	a.ThemeMode = NormalizeThemeMode(a.ThemeMode)
	a.AccentPreset = theme.NormalizeAccentPreset(a.AccentPreset)
	p.mu.Lock()
	p.general.pendingAppearance = a
	p.general.hasPendingAppear = true
	p.mu.Unlock()
	p.notifyAsync()
}

// SetDesktopNotifyChangeCallback wires desktop notification toggle changes back to Workbench.
func (p *Page) SetDesktopNotifyChangeCallback(fn func(enabled bool)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.onDesktopNotifyChange = fn
	p.mu.Unlock()
}

// SyncDesktopNotify synchronizes the persisted desktop notification preference into the General tab.
func (p *Page) SyncDesktopNotify(enabled bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.pendingDesktopNotify = enabled
	p.general.hasPendingNotify = true
	p.mu.Unlock()
	p.notifyAsync()
}

// SetTestNotificationCallback wires the "测试通知" button to send a real native desktop notification.
func (p *Page) SetTestNotificationCallback(fn func() error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.onTestNotification = fn
	p.mu.Unlock()
}

// SetOpenAtLoginCallbacks installs optional custom open-at-login getters/setters (used by tests or host).
func (p *Page) SetOpenAtLoginCallbacks(getFn func() bool, setFn func(bool) error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.openAtLoginGet = getFn
	p.general.openAtLoginSet = setFn
	p.general.autoLaunchSynced = false
	p.mu.Unlock()
}

func (p *Page) openAtLoginSupported() bool {
	if p != nil {
		p.mu.Lock()
		hasHook := p.general.openAtLoginSet != nil
		p.mu.Unlock()
		if hasHook {
			return true
		}
	}
	return runtime.GOOS != "js" && runtime.GOOS != "ios"
}

func (p *Page) readOpenAtLogin() (bool, bool) {
	if p == nil {
		return false, false
	}
	p.mu.Lock()
	getFn := p.general.openAtLoginGet
	p.mu.Unlock()
	if getFn != nil {
		return getFn(), true
	}
	if runtime.GOOS != "js" && runtime.GOOS != "ios" && mygo.App.IsReady() {
		return mygo.App.OpenAtLogin(), true
	}
	return false, false
}

func (p *Page) writeOpenAtLogin(enabled bool) error {
	if p == nil {
		return fmt.Errorf("设置页未初始化")
	}
	p.mu.Lock()
	setFn := p.general.openAtLoginSet
	p.mu.Unlock()
	if setFn != nil {
		return setFn(enabled)
	}
	if runtime.GOOS == "js" || runtime.GOOS == "ios" {
		return fmt.Errorf("当前平台不支持开机自动启动")
	}
	if !mygo.App.IsReady() {
		return fmt.Errorf("桌面原生环境尚未就绪，无法写入系统自启动项")
	}
	return mygo.App.SetOpenAtLogin(enabled)
}

func (p *Page) triggerTestDesktopNotification() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	fn := p.general.onTestNotification
	p.mu.Unlock()
	if fn != nil {
		return fn()
	}
	if runtime.GOOS != "js" && mygo.App.IsReady() && mygo.NotificationsSupported() {
		n := mygo.NewNotification(mygo.NotificationOptions{
			ID:    "test:settings",
			Group: "astrorder",
			Title: "星序桌面通知测试",
			Body:  "系统原生通知通道工作正常，点击通知可直接唤醒星序工作台。",
		})
		return n.Show()
	}
	return nil
}

func splitGovernanceList(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(raw, "\n") {
		for _, part := range strings.Split(line, ",") {
			for _, sub := range strings.Split(part, "，") {
				item := strings.TrimSpace(sub)
				if item == "" {
					continue
				}
				low := strings.ToLower(item)
				if seen[low] {
					continue
				}
				seen[low] = true
				out = append(out, item)
			}
		}
	}
	return out
}

func mapBoolMap(m map[string]any, key string) map[string]bool {
	out := make(map[string]bool)
	if m == nil {
		return out
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return out
	}
	switch typed := raw.(type) {
	case map[string]bool:
		for k, v := range typed {
			if ck := strings.TrimSpace(k); ck != "" {
				out[ck] = v
			}
		}
	case map[string]any:
		for k, v := range typed {
			if ck := strings.TrimSpace(k); ck != "" {
				if b, ok := v.(bool); ok {
					out[ck] = b
				}
			}
		}
	}
	return out
}

func mapStringSliceMap(m map[string]any, key string) map[string][]string {
	out := make(map[string][]string)
	if m == nil {
		return out
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return out
	}
	switch typed := raw.(type) {
	case map[string][]string:
		for k, v := range typed {
			if ck := strings.TrimSpace(k); ck != "" && len(v) > 0 {
				out[ck] = append([]string(nil), v...)
			}
		}
	case map[string]any:
		for k, v := range typed {
			ck := strings.TrimSpace(k)
			if ck == "" {
				continue
			}
			var paths []string
			switch arr := v.(type) {
			case []string:
				for _, item := range arr {
					if cp := strings.TrimSpace(item); cp != "" {
						paths = append(paths, cp)
					}
				}
			case []any:
				for _, item := range arr {
					if str, ok := item.(string); ok {
						if cp := strings.TrimSpace(str); cp != "" {
							paths = append(paths, cp)
						}
					}
				}
			}
			if len(paths) > 0 {
				out[ck] = paths
			}
		}
	}
	return out
}

func mapInt(m map[string]any, key string, fallback int) int {
	if m == nil {
		return fallback
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return fallback
	}
	switch v := raw.(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return fallback
}

func normalizeAppProfile(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), "office") {
		return "office"
	}
	return "developer"
}

func parseAppProfileFromConfigs(configs map[string]map[string]any) (string, bool) {
	if len(configs) == 0 {
		return "", false
	}
	cfg, ok := configs["app-profile"]
	if !ok || cfg == nil {
		return "", false
	}
	raw, ok := cfg["mode"].(string)
	if !ok {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "office":
		return "office", true
	case "developer":
		return "developer", true
	default:
		return "", false
	}
}

// SetAppProfileChangeCallback wires user-initiated work mode changes from Settings
// back to the host Workbench so Sidebar, NavRail, QuickHUD, and backend persistence
// stay driven by a single authoritative source.
func (p *Page) SetAppProfileChangeCallback(fn func(mode string)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.general.onAppProfileChange = fn
	p.mu.Unlock()
}

// SyncAppProfile updates Settings' synchronized global work mode ("developer" | "office")
// from the authoritative host state (thread-safe; drained onto UI state on next render).
func (p *Page) SyncAppProfile(mode string) {
	if p == nil {
		return
	}
	norm := normalizeAppProfile(mode)
	p.mu.Lock()
	p.general.pendingAppProfile = norm
	p.general.hasPendingProfile = true
	p.general.appProfileSeq++
	if norm == "office" {
		p.settingsMode = SettingsModeBasic
		if IsAdvancedTab(p.activeTab) {
			p.activeTab = state.SettingsTabGeneral
		}
	}
	p.mu.Unlock()
	p.notifyAsync()
}

// AppProfile returns the current synchronized work mode ("developer" or "office").
func (p *Page) AppProfile() string {
	if p == nil {
		return "developer"
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.general.hasPendingProfile {
		return normalizeAppProfile(p.general.pendingAppProfile)
	}
	return normalizeAppProfile(p.general.appProfile)
}

func (p *Page) saveAppProfileAsync(mode string) {
	if p == nil || p.client == nil {
		return
	}
	norm := normalizeAppProfile(mode)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Configs: map[string]map[string]any{
				"app-profile": {
					"mode": norm,
				},
			},
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabGeneral, "保存工作模式失败："+err.Error(), "")
		}
		p.notifyAsync()
	}()
}

func (p *Page) loadGeneralAsync() {
	p.mu.Lock()
	profileSeq := p.general.appProfileSeq
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			prof       api.OfficePersonaProfile
			profErr    error
			rout       api.OfficeCommandCenterSettings
			routErr    error
			gov        map[string]any
			govErr     error
			watches    []api.WorkspaceWatchRule
			watchesErr error
			idleResp   api.IdleReconnectStatusResponse
			idleErr    error
			plugCfg    api.PluginSettingsView
			plugCfgErr error
		)
		var wg sync.WaitGroup
		wg.Add(6)
		go func() {
			defer wg.Done()
			prof, profErr = p.client.GetOfficeProfile(ctx)
		}()
		go func() {
			defer wg.Done()
			rout, routErr = p.client.GetOfficeRouting(ctx)
		}()
		go func() {
			defer wg.Done()
			gov, govErr = p.client.GetOfficeGovernance(ctx)
		}()
		go func() {
			defer wg.Done()
			watches, watchesErr = p.client.ListWorkspaceWatches(ctx)
		}()
		go func() {
			defer wg.Done()
			idleResp, idleErr = p.FetchIdleReconnectStatus(ctx)
		}()
		go func() {
			defer wg.Done()
			plugCfg, plugCfgErr = p.client.GetPluginSettings(ctx)
		}()
		wg.Wait()

		if idleErr == nil {
			p.ApplyIdleReconnectResponseToInbox(idleResp)
		}

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if profErr == nil || routErr == nil || govErr == nil {
			p.inbox.hasGeneral = true
			if profErr == nil {
				p.inbox.profile = prof
			}
			if routErr == nil {
				p.inbox.routing = rout
			}
			if govErr == nil {
				p.inbox.governance = gov
			}
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
		} else {
			p.inbox.tabErr[state.SettingsTabGeneral] = "加载办公配置失败：" + profErr.Error()
		}
		if watchesErr == nil {
			p.inbox.watches = watches
			p.inbox.hasWatches = true
		}
		if plugCfgErr == nil {
			if hydratedProfile, ok := parseAppProfileFromConfigs(plugCfg.Configs); ok && p.general.appProfileSeq == profileSeq {
				p.general.pendingAppProfile = hydratedProfile
				p.general.hasPendingProfile = true
				if hydratedProfile == "office" {
					p.settingsMode = SettingsModeBasic
				}
			}
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainGeneralLocked() {
	if p.general.hasPendingProfile {
		p.general.hasPendingProfile = false
		p.general.appProfile = normalizeAppProfile(p.general.pendingAppProfile)
		if p.general.appProfile == "office" {
			p.settingsMode = SettingsModeBasic
			if IsAdvancedTab(p.activeTab) {
				p.activeTab = state.SettingsTabGeneral
			}
		}
	}
	if p.general.hasPendingAppear {
		p.general.hasPendingAppear = false
		p.general.appearanceMode = NormalizeThemeMode(p.general.pendingAppearance.ThemeMode)
		p.general.oledBlack = p.general.pendingAppearance.OLEDBlack
		p.general.accentPreset = theme.NormalizeAccentPreset(p.general.pendingAppearance.AccentPreset)
	}
	if p.general.hasPendingNotify {
		p.general.hasPendingNotify = false
		p.general.desktopNotify = p.general.pendingDesktopNotify
	}
	if p.inbox.hasGeneral {
		p.inbox.hasGeneral = false
		prof := p.inbox.profile
		p.general.displayName = prof.DisplayName
		p.general.role = prof.Role
		p.general.department = prof.Department
		p.general.defaultAudience = prof.DefaultAudience
		p.general.writingStyle = firstNonEmpty(prof.WritingStyle, "concise_exec")
		p.general.toneRules = prof.ToneRules
		p.general.glossary = prof.Glossary
		p.general.avoidWords = prof.AvoidWords
		p.general.autoInjectChat = prof.AutoInjectChat

		rout := p.inbox.routing
		p.general.routingEnabled = rout.Enabled
		p.general.routingSession = rout.SessionKey
		p.general.routingSilent = rout.Silent
		p.general.routingOAOnly = rout.OAOnly
		p.general.routingPrompt = rout.PromptTemplate

		gov := p.inbox.governance
		if gov != nil {
			p.general.govRaw = gov
			p.general.govSensitivityRules = strings.Join(mapStringSlice(gov, "sensitivity_rules"), ", ")
			p.general.govSelfHostedModels = strings.Join(mapStringSlice(gov, "self_hosted_models"), ", ")
			maxChars := mapInt(gov, "shared_profile_max_chars", 6000)
			if maxChars < 500 {
				maxChars = 500
			} else if maxChars > 24000 {
				maxChars = 24000
			}
			p.general.govMaxCharsText = strconv.Itoa(maxChars)
			p.general.govAgentMasked = mapBoolMap(gov, "agent_masked")
			p.general.govTagProfiles = mapStringSliceMap(gov, "tag_shared_profiles")
		}
	}
	if p.inbox.hasWatches {
		p.inbox.hasWatches = false
		p.general.watches = append([]api.WorkspaceWatchRule(nil), p.inbox.watches...)
	}
	p.drainIdleReconnectLocked()
	if p.inbox.hasIdleReconn {
		p.inbox.hasIdleReconn = false
		st := p.inbox.idleReconnState
		p.general.idleStatus = st
		p.general.idleEnabled = st.Enabled
		if st.WindowStart != "" {
			p.general.idleWindowStart = st.WindowStart
		}
		if st.WindowEnd != "" {
			p.general.idleWindowEnd = st.WindowEnd
		}
		if st.IdleMinutes > 0 {
			p.general.idleMinutesText = strconv.Itoa(st.IdleMinutes)
		}
	}
}

func (p *Page) saveOfficeProfileAsync(prof api.OfficePersonaProfile) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新个人办公画像草稿")
		p.pushToast("个人办公画像已保存", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeProfile(ctx, prof)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存个人办公画像失败：" + err.Error()
		} else {
			p.inbox.profile = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "个人办公画像已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("个人办公画像已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveOfficeRoutingAsync(cfg api.OfficeCommandCenterSettings) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新办公收件箱路由草稿")
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeRouting(ctx, cfg)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存指令路由失败：" + err.Error()
		} else {
			p.inbox.routing = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "办公指令路由已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("办公指令路由已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveOfficeGovernanceAsync(payload map[string]any) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabGeneral, "", "离线模式：已更新治理策略草稿")
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabGeneral] = true
	p.mu.Unlock()
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.SaveOfficeGovernance(ctx, payload)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabGeneral] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabGeneral] = "保存治理配置失败：" + err.Error()
		} else {
			p.inbox.governance = saved
			p.inbox.hasGeneral = true
			delete(p.inbox.tabErr, state.SettingsTabGeneral)
			p.inbox.tabNotice[state.SettingsTabGeneral] = "办公数据治理配置已保存"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("办公数据治理配置已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) renderGeneralTab(pal theme.Palette) {
	var dark, perfHUD bool
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			dark = st.Dark
			perfHUD = st.PerfHUDVisible
		})
	}
	if p.general.appearanceMode != "system" {
		if dark {
			p.general.appearanceMode = "dark"
		} else {
			p.general.appearanceMode = "light"
		}
	}
	busy, _, _ := p.tabMeta(state.SettingsTabGeneral)
	st := tokensFor(pal)

	// Editorial page heading matching GeneralSettingsPage.tsx
	settingsPageHeading(pal, "常规与外观", "管理工作模式、桌面启动行为、明暗外观与界面主题配色", busy, func() {
		braunButton(pal, "gen-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabGeneral, true)
			p.bumpUI()
		})
	})

	// 1. 工作模式 (Work Mode: [办公模式 | 研发模式])
	workModeDesc := "研发模式：显示完整的环境连接、终端、代码、数据库与扩展能力。"
	if p.general.appProfile == "office" {
		workModeDesc = "办公模式：聚焦文档、会议与智能办公收件箱，隐藏底层开发配置。"
	}
	stSettingRow(pal, "gen-work-mode-row", "工作模式", workModeDesc, false, func() {
		braunSegmented(pal, "gen-work-mode-seg", []segOption{
			{Value: "office", Label: "办公模式"},
			{Value: "developer", Label: "研发模式"},
		}, p.general.appProfile, func(next string) {
			norm := normalizeAppProfile(next)
			p.mu.Lock()
			p.general.appProfile = norm
			p.general.hasPendingProfile = false
			p.general.appProfileSeq++
			onChange := p.general.onAppProfileChange
			p.mu.Unlock()
			if norm == "office" {
				p.SetSettingsMode(SettingsModeBasic)
				p.pushToast("已切换至办公模式（仅展示基础工作台设置）", state.ToastInfo)
			} else {
				p.pushToast("已切换至研发模式（可按需展开高级与开发配置）", state.ToastInfo)
			}
			p.bumpUI()
			if onChange != nil {
				onChange(norm)
			} else {
				p.saveAppProfileAsync(norm)
			}
		})
	})

	// 2. 初始化配置向导
	stSettingRow(pal, "gen-wizard-row", "初始化配置向导", "重新检测 AI Agent 引擎、uv / Node.js 本地运行时并支持一键安装配置。", false, func() {
		braunButton(pal, "gen-rerun-wizard", btnSecondary, "refresh", "重新运行向导", false).OnClick(func() {
			p.OpenPluginsToolchain("local")
			p.pushToast("已打开「本地运行时与工具链」，可一键检测并安装 AI 引擎与依赖", state.ToastInfo)
			p.bumpUI()
		})
	})

	if !p.general.autoLaunchSynced {
		if curLogin, ok := p.readOpenAtLogin(); ok {
			p.general.autoLaunch = curLogin
			p.general.autoLaunchSynced = true
		}
	}

	// 3. 桌面与后台通知
	notifyDesc := "当后台会话等待审批、会议纪要生成完毕或网页哨兵触发预警时弹出系统原生桌面通知（点击直达目标）。"
	if runtime.GOOS == "js" {
		notifyDesc = "网页模式下使用应用内灵动岛横幅通知；系统级原生桌面通知在桌面客户端生效。"
	}
	stSettingRow(pal, "gen-notify-row", "桌面与后台通知", notifyDesc, false, func() {
		braunButton(pal, "gen-test-notify", btnSecondary, "bell", "测试通知", !p.general.desktopNotify).OnClick(func() {
			if err := p.triggerTestDesktopNotification(); err != nil {
				p.pushToast("发送系统桌面通知失败："+err.Error(), state.ToastError)
				return
			}
			p.pushToast("测试通知：星序桌面通知通道工作正常", state.ToastSuccess)
			p.setTabStatus(state.SettingsTabGeneral, "", "已发送一条桌面测试通知")
		})
		braunSwitch(pal, "gen-notify-sw", "启用桌面与后台通知", p.general.desktopNotify, false, func() {
			next := !p.general.desktopNotify
			p.general.desktopNotify = next
			p.mu.Lock()
			onNotify := p.general.onDesktopNotifyChange
			p.mu.Unlock()
			if onNotify != nil {
				onNotify(next)
			}
			if next {
				p.pushToast("已开启桌面与后台通知", state.ToastInfo)
			} else {
				p.pushToast("已关闭桌面与后台通知", state.ToastInfo)
			}
			p.bumpUI()
		})
	})

	// 4. 开机自动启动
	autoLaunchSupported := p.openAtLoginSupported()
	autoLaunchDesc := "登录操作系统后自动在后台启动星序守护进程与桌面托盘（写入系统登录自启项）。"
	if !autoLaunchSupported {
		autoLaunchDesc = "仅桌面客户端支持系统级开机自动启动（浏览器 WASM 模式不可用）。"
	}
	stSettingRow(pal, "gen-autolaunch-row", "开机自动启动", autoLaunchDesc, false, func() {
		braunSwitch(pal, "gen-autolaunch-sw", "开机自动启动", p.general.autoLaunch, !autoLaunchSupported, func() {
			if !autoLaunchSupported {
				return
			}
			next := !p.general.autoLaunch
			if err := p.writeOpenAtLogin(next); err != nil {
				p.pushToast("设置开机自动启动失败："+err.Error(), state.ToastError)
				p.bumpUI()
				return
			}
			p.general.autoLaunch = next
			p.general.autoLaunchSynced = true
			if synced, ok := p.readOpenAtLogin(); ok {
				p.general.autoLaunch = synced
			}
			msg := "已关闭开机自动启动"
			if p.general.autoLaunch {
				msg = "已开启开机自动启动"
			}
			p.pushToast(msg, state.ToastSuccess)
			p.bumpUI()
		})
	})

	// 5. 凌晨空闲自动重连 Agent (canonical nested schema via idle_reconnect.go)
	p.RenderIdleReconnectSection(pal)

	// 6. 个人办公画像 (OfficePersonaCard.tsx)
	braunCard(pal, "general-persona-card", "个人办公画像", "让星序与所有 AI 助手记住你的称呼、岗位角色、汇报受众与写作偏好（/api/v1/office/profile）", func() {
		braunButton(pal, "general-reset-profile", btnSecondary, "refresh", "重置", false).OnClick(func() {
			p.general.writingStyle = "concise_exec"
			p.general.toneRules = ""
			p.general.glossary = ""
			p.general.avoidWords = ""
			p.pushToast("已重置写作偏好草稿", state.ToastInfo)
			p.bumpUI()
		})
		braunAccessButton(pal, "general-save-profile", btnPrimary, "check", "保存", "保存办公人格", false).OnClick(func() {
			p.saveOfficeProfileAsync(api.OfficePersonaProfile{
				DisplayName:     strings.TrimSpace(p.general.displayName),
				Role:            strings.TrimSpace(p.general.role),
				Department:      strings.TrimSpace(p.general.department),
				DefaultAudience: strings.TrimSpace(p.general.defaultAudience),
				WritingStyle:    p.general.writingStyle,
				ToneRules:       strings.TrimSpace(p.general.toneRules),
				Glossary:        strings.TrimSpace(p.general.glossary),
				AvoidWords:      strings.TrimSpace(p.general.avoidWords),
				AutoInjectChat:  p.general.autoInjectChat,
			})
		})
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "gen-display-name", "你的称呼 / 姓名", "如：陆维", &p.general.displayName, false)
			braunFieldInput(pal, "gen-role", "角色 / 岗位", "如：架构负责人", &p.general.role, false)
		})
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "gen-department", "所属部门", "如：基础架构部", &p.general.department, false)
			braunFieldInput(pal, "gen-audience", "默认汇报受众", "如：技术委员会 / 管理层", &p.general.defaultAudience, false)
		})

		// 4 selectable Braun writing-style cards
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text("默认写作风格").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				for _, opt := range writingStyleOptions {
					opt := opt
					selected := p.general.writingStyle == opt.ID
					tileAttrs := []s.Attr{
						s.Grow(1), s.MinWidth(170), s.Padding(10, 12), s.Radius(9),
						s.Align(s.Start), s.Cursor(s.CursorPointer),
					}
					if selected {
						tileAttrs = append(tileAttrs,
							s.Background(st.keyBg),
							s.BorderWidth(1, 1, 2, 1),
							s.BorderColor(st.orangeBar),
							s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow}),
						)
					} else {
						tileAttrs = append(tileAttrs,
							s.Background(st.inputBg),
							s.BorderWidth(1),
							s.BorderColor(pal.Border),
						)
					}
					tile := ui.ButtonBase().Key("gen-style-" + opt.ID).
						Style(tileAttrs...).
						Label("写作风格 " + opt.Title)
					tile.Children(func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Text(opt.Title).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink), s.Grow(1))
								if selected {
									theme.StatusDot(st.orangeBar, 7)
								}
							})
							ui.Text(opt.Desc).Style(s.FontSize(11), s.LineHeight(1.4), s.TextColor(pal.Muted))
						})
					})
					tile.OnClick(func() {
						p.general.writingStyle = opt.ID
						p.bumpUI()
					})
				}
			})
		})

		braunTextArea(pal, "gen-tone", "语气规范", "如：结论先行、量化指标优先、避免空泛套话", &p.general.toneRules, 64)
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "gen-glossary", "专有术语表", "Astrorder, 识海, 星序", &p.general.glossary, false)
			braunFieldInput(pal, "gen-avoid", "禁用词", "空泛口号, 待定", &p.general.avoidWords, false)
		})

		braunRow(pal, "gen-autoinject-row", "对话自动注入办公画像", "开启后在新建会话与周报起草时自动附加称呼、风格与专有术语", func() {
			braunSwitch(pal, "gen-autoinject-sw", "自动注入办公人格", p.general.autoInjectChat, false, func() {
				p.general.autoInjectChat = !p.general.autoInjectChat
				p.bumpUI()
			})
		})
	})

	// 7a. 办公指令中心 (OfficeCommandCenterCard.tsx)
	braunCard(pal, "general-routing-card", "办公指令中心", "将网页哨兵 OA 审批与待办事件自动路由至指定指令会话（/api/v1/office/routing）", func() {
		braunButton(pal, "general-save-routing", btnSecondary, "check", "保存路由", false).OnClick(func() {
			p.saveOfficeRoutingAsync(api.OfficeCommandCenterSettings{
				Enabled:        p.general.routingEnabled,
				SessionKey:     strings.TrimSpace(p.general.routingSession),
				Silent:         p.general.routingSilent,
				OAOnly:         p.general.routingOAOnly,
				PromptTemplate: strings.TrimSpace(p.general.routingPrompt),
			})
		})
	}, func() {
		braunRow(pal, "gen-routing-enabled", "启用办公收件箱自动路由", "检测到待审批 OA 或网页变更时自动触发指定会话处理", func() {
			braunSwitch(pal, "gen-routing-sw", "启用办公指令路由", p.general.routingEnabled, false, func() {
				p.general.routingEnabled = !p.general.routingEnabled
				p.bumpUI()
			})
		})
		braunFieldInput(pal, "gen-routing-session", "目标指令会话 Key", "agentId::sessionId", &p.general.routingSession, false)
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(220)).Children(func() {
				braunRow(pal, "gen-routing-silent", "静默执行模式", "后台汇总并减少非关键弹窗打扰", func() {
					braunSwitch(pal, "gen-routing-silent-sw", "静默模式", p.general.routingSilent, false, func() {
						p.general.routingSilent = !p.general.routingSilent
						p.bumpUI()
					})
				})
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(220)).Children(func() {
				braunRow(pal, "gen-routing-oa", "仅限 OA 审批事件", "仅路由 OA 审批单与签核类通知", func() {
					braunSwitch(pal, "gen-routing-oa-sw", "仅 OA 范围", p.general.routingOAOnly, false, func() {
						p.general.routingOAOnly = !p.general.routingOAOnly
						p.bumpUI()
					})
				})
			})
		})
		braunFieldInput(pal, "gen-routing-prompt", "附加提示词模板", "可选：自定义路由指令前言", &p.general.routingPrompt, false)
	})

	// 7b. 工作区监听 (WorkspaceWatchCard.tsx)
	braunCard(pal, "general-watches-card", "工作区监听", "监测指定本地目录中的新文件或文档更新，静默通知指挥中枢（/api/v1/workspace-watches）", func() {
		braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("%d 条监听规则", len(p.general.watches)))
	}, func() {
		if len(p.general.watches) == 0 {
			ui.Text("尚未配置目录文件哨兵规则。当在工作区添加文件监听后将在此实时显示状态。").
				Style(s.FontSize(12), s.TextColor(pal.Subtle))
		} else {
			for i, w := range p.general.watches {
				dot := st.okFg
				stLbl := "监听中"
				if !w.Enabled {
					dot = pal.Subtle
					stLbl = "已暂停"
				}
				ui.Row().
					Key(fmt.Sprintf("gen-watch-%d-%s", i, w.ID)).
					Style(s.Width(s.Fill), s.Padding(9, 12), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						theme.StatusDot(dot, 7)
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(firstNonEmpty(w.Name, w.Workspace, w.ID)).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Ink))
							ui.Text(w.Workspace).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true)).TruncateMiddle()
						})
						if len(w.Patterns) > 0 {
							braunPill(st.keyBg, pal.Muted, pal.Border, nil, strings.Join(w.Patterns, ", "))
						}
						braunPill(st.keyBg, dot, pal.Border, &dot, stLbl)
					})
			}
		}
	})

	// 7c. 办公数据治理 (aligned 1:1 with backend store.ProjectGovernanceConfig & OfficeGovernanceCard.tsx)
	braunCard(pal, "general-governance-card", "办公数据治理与高敏脱敏护栏", "定义高敏路径/关键词规则、脱敏网关 Agent 标记、内网自托管安全模型与标签共享偏好包（/api/v1/office/governance）", func() {
		braunButton(pal, "general-save-gov", btnSecondary, "check", "保存治理策略", false).OnClick(func() {
			payload := map[string]any{}
			for k, v := range p.general.govRaw {
				// Strip legacy non-schema keys that backend ProjectGovernanceConfig drops.
				if k == "enabled" || k == "require_desensitization" {
					continue
				}
				payload[k] = v
			}
			maxChars, err := strconv.Atoi(strings.TrimSpace(p.general.govMaxCharsText))
			if err != nil || maxChars <= 0 {
				maxChars = 6000
			}
			if maxChars < 500 {
				maxChars = 500
			} else if maxChars > 24000 {
				maxChars = 24000
			}
			p.general.govMaxCharsText = strconv.Itoa(maxChars)

			agentMasked := make(map[string]bool, len(p.general.govAgentMasked))
			for k, v := range p.general.govAgentMasked {
				if ck := strings.TrimSpace(k); ck != "" {
					agentMasked[ck] = v
				}
			}
			tagProfiles := make(map[string][]string, len(p.general.govTagProfiles))
			for k, list := range p.general.govTagProfiles {
				ck := strings.TrimSpace(k)
				if ck == "" || len(list) == 0 {
					continue
				}
				tagProfiles[ck] = append([]string(nil), list...)
			}

			payload["sensitivity_rules"] = splitGovernanceList(p.general.govSensitivityRules)
			payload["self_hosted_models"] = splitGovernanceList(p.general.govSelfHostedModels)
			payload["shared_profile_max_chars"] = maxChars
			payload["agent_masked"] = agentMasked
			payload["tag_shared_profiles"] = tagProfiles
			p.saveOfficeGovernanceAsync(payload)
		})
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunFieldInput(pal, "gen-gov-rules", "高敏路径 / 关键词通配规则（逗号或换行分隔）", "*09_账号与凭证*, *保密协议*, *密码*, *漏洞*", &p.general.govSensitivityRules, false)
			braunFieldInput(pal, "gen-gov-models", "内网自托管安全模型（逗号分隔，支持通配符）", "qwen-local, deepseek-intranet", &p.general.govSelfHostedModels, false)
		})
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
			braunFieldInput(pal, "gen-gov-max-chars", "共享偏好包最大注入字符数 (500–24000)", "6000", &p.general.govMaxCharsText, false)
		})

		// Agent masking-gateway trust flags (store.ProjectGovernanceConfig.AgentMasked)
		type govAgentEntry struct {
			ID     string
			Label  string
			Masked bool
		}
		agentMap := make(map[string]govAgentEntry)
		if p.store != nil {
			p.store.Read(func(st *state.State) {
				for _, ag := range st.Agents {
					if strings.TrimSpace(ag.ID) == "" {
						continue
					}
					defMasked := strings.EqualFold(ag.Kind, "codex") || strings.EqualFold(ag.Kind, "codex-ssh")
					if explicit, ok := p.general.govAgentMasked[ag.ID]; ok {
						defMasked = explicit
					}
					lbl := firstNonEmpty(ag.Name, ag.ID)
					if ag.Kind != "" && !strings.EqualFold(lbl, ag.Kind) {
						lbl += " (" + ag.Kind + ")"
					}
					agentMap[ag.ID] = govAgentEntry{ID: ag.ID, Label: lbl, Masked: defMasked}
				}
			})
		}
		for aid, masked := range p.general.govAgentMasked {
			if _, exists := agentMap[aid]; !exists && strings.TrimSpace(aid) != "" {
				agentMap[aid] = govAgentEntry{ID: aid, Label: aid, Masked: masked}
			}
		}
		if len(agentMap) > 0 {
			agentList := make([]govAgentEntry, 0, len(agentMap))
			for _, e := range agentMap {
				agentList = append(agentList, e)
			}
			sort.Slice(agentList, func(i, j int) bool { return agentList[i].ID < agentList[j].ID })
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.Text("脱敏网关 Agent 标记（agent_masked）").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
				for _, ag := range agentList {
					ag := ag
					desc := "外发通道（高敏项目将优先拦截或路由至已脱敏 Agent）"
					if ag.Masked {
						desc = "已标记经过企业脱敏网关，允许承接高敏项目上下文"
					}
					braunRow(pal, "gen-gov-agent-masked-"+ag.ID, ag.Label, desc, func() {
						braunSwitch(pal, "gen-gov-agent-masked-sw-"+ag.ID, "脱敏网关 "+ag.Label, ag.Masked, false, func() {
							if p.general.govAgentMasked == nil {
								p.general.govAgentMasked = make(map[string]bool)
							}
							p.general.govAgentMasked[ag.ID] = !ag.Masked
							p.bumpUI()
						})
					})
				}
			})
		}

		// Tag-bound shared Markdown profile packs (store.ProjectGovernanceConfig.TagSharedProfiles)
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text("标签共享偏好包绑定（tag_shared_profiles）").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pal.Muted))
			if len(p.general.govTagProfiles) == 0 {
				ui.Text("暂未绑定标签共享偏好包（例如为标签「公司」绑定决策偏好 Markdown 文件路径）。").
					Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
			} else {
				tags := make([]string, 0, len(p.general.govTagProfiles))
				for t := range p.general.govTagProfiles {
					tags = append(tags, t)
				}
				sort.Strings(tags)
				for _, tag := range tags {
					tag := tag
					for idx, fpath := range p.general.govTagProfiles[tag] {
						fpath := fpath
						ui.Row().
							Key(fmt.Sprintf("gen-gov-tag-%s-%d", tag, idx)).
							Style(s.Width(s.Fill), s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Radius(7), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
							Children(func() {
								braunPill(pal.OrangeSoft, st.orangeBar, pal.Border, nil, tag)
								ui.Text(fpath).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true)).TruncateMiddle()
								braunButton(pal, fmt.Sprintf("gen-gov-tag-rm-%s-%d", tag, idx), btnSecondary, "x", "移除", false).OnClick(func() {
									cur := p.general.govTagProfiles[tag]
									var next []string
									for _, it := range cur {
										if it != fpath {
											next = append(next, it)
										}
									}
									if len(next) == 0 {
										delete(p.general.govTagProfiles, tag)
									} else {
										p.general.govTagProfiles[tag] = next
									}
									p.bumpUI()
								})
							})
					}
				}
			}
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.End)).Children(func() {
				braunFieldInput(pal, "gen-gov-new-tag", "业务标签", "公司", &p.general.govNewTag, false)
				braunFieldInput(pal, "gen-gov-new-path", "Markdown 偏好文件路径", "/home/.../决策偏好规则.md", &p.general.govNewProfilePath, false)
				braunButton(pal, "gen-gov-add-tag-profile", btnSecondary, "plus", "添加绑定", false).OnClick(func() {
					tag := strings.TrimSpace(p.general.govNewTag)
					fpath := strings.TrimSpace(p.general.govNewProfilePath)
					if tag == "" || fpath == "" {
						p.pushToast("请填写业务标签与 Markdown 文件路径", state.ToastWarning)
						return
					}
					if p.general.govTagProfiles == nil {
						p.general.govTagProfiles = make(map[string][]string)
					}
					for _, ex := range p.general.govTagProfiles[tag] {
						if ex == fpath {
							p.general.govNewProfilePath = ""
							p.bumpUI()
							return
						}
					}
					p.general.govTagProfiles[tag] = append(p.general.govTagProfiles[tag], fpath)
					p.general.govNewProfilePath = ""
					p.bumpUI()
				})
			})
		})
	})

	// 8. 外观与主题 (AppearanceSettingsPage.tsx — placed neatly at bottom per GeneralSettingsPage.tsx)
	emitAppearance := func() {
		nextState := AppearanceState{
			ThemeMode:    NormalizeThemeMode(p.general.appearanceMode),
			OLEDBlack:    p.general.oledBlack,
			AccentPreset: theme.NormalizeAccentPreset(p.general.accentPreset),
		}
		theme.SetAppearance(nextState.OLEDBlack, nextState.AccentPreset)
		p.mu.Lock()
		cb := p.general.onAppearanceChange
		p.mu.Unlock()
		if cb != nil {
			cb(nextState)
			return
		}
		switch nextState.ThemeMode {
		case "light":
			if p.store != nil {
				p.store.SetDark(false)
			}
		case "dark":
			if p.store != nil {
				p.store.SetDark(true)
			}
		case "system":
			if mygo.App.IsReady() {
				mygo.Theme.SetSource(mygo.ThemeSystem)
				if p.store != nil {
					p.store.SetDark(mygo.Theme.IsDark())
				}
			}
		}
	}

	stSectionBlock(pal, "general-appearance-section", "外观与主题", "切换 Braun ET66 浅色 / 深色 / 跟随系统模式、OLED 纯黑、主题配色方案与悬浮性能指示条", nil, func() {
		// 明暗主题
		stSettingRow(pal, "general-theme-row", "明暗主题", "在 Braun ET66 暖白纸感浅色、低噪炭黑深色与跟随系统外观之间即时切换并持久化", true, func() {
			braunSegmented(pal, "general-theme-seg", []segOption{
				{Value: "light", Label: "浅色"},
				{Value: "dark", Label: "深色"},
				{Value: "system", Label: "跟随系统"},
			}, p.general.appearanceMode, func(next string) {
				p.general.appearanceMode = NormalizeThemeMode(next)
				emitAppearance()
				p.bumpUI()
			})
			braunButton(pal, "general-theme-toggle-btn", btnSecondary, "theme-moon", "切换主题", false).OnClick(func() {
				if dark {
					p.general.appearanceMode = "light"
				} else {
					p.general.appearanceMode = "dark"
				}
				p.mu.Lock()
				hasAppearCb := p.general.onAppearanceChange != nil
				p.mu.Unlock()
				if hasAppearCb {
					emitAppearance()
				} else if p.cb.OnToggleTheme != nil {
					theme.SetAppearance(p.general.oledBlack, theme.NormalizeAccentPreset(p.general.accentPreset))
					p.cb.OnToggleTheme()
				} else {
					emitAppearance()
				}
				p.bumpUI()
			})
		})

		// OLED 纯黑深色
		stSettingRow(pal, "general-oled-row", "OLED 纯黑深色", "深色模式下将背景面板压暗至纯黑，降低 OLED 屏幕功耗与眩光（即时生效并持久化）", true, func() {
			braunSwitch(pal, "general-oled-sw", "OLED 纯黑深色", p.general.oledBlack, false, func() {
				p.general.oledBlack = !p.general.oledBlack
				emitAppearance()
				if p.general.oledBlack {
					p.pushToast("已开启 OLED 纯黑深色模式", state.ToastInfo)
				} else {
					p.pushToast("已恢复标准炭黑深色模式", state.ToastInfo)
				}
				p.bumpUI()
			})
		})

		// 主题预设 Swatch Grid
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 0, 14, 0), s.Gap(10), s.BorderColor(pal.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text("主题预设").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(pal.Ink))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				for _, preset := range accentPresets {
					preset := preset
					selected := p.general.accentPreset == preset.ID
					btnAttrs := []s.Attr{
						s.Grow(1), s.MinWidth(210), s.Padding(9, 12), s.Gap(10), s.Radius(9),
						s.Align(s.Center), s.Cursor(s.CursorPointer),
					}
					if selected {
						btnAttrs = append(btnAttrs,
							s.Background(st.keyBg),
							s.BorderWidth(1, 1, 2, 1),
							s.BorderColor(s.Hex(preset.Hex)),
							s.Shadow(s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow}),
						)
					} else {
						btnAttrs = append(btnAttrs,
							s.Background(st.inputBg),
							s.BorderWidth(1),
							s.BorderColor(pal.Border),
						)
					}
					btn := ui.ButtonBase().Key("gen-accent-" + preset.ID).
						Style(btnAttrs...).
						Label("主题预设 " + preset.Label)
					btn.Children(func() {
						ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Background(s.Hex(preset.Hex)), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true))
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text(preset.Label).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Ink))
							ui.Text(preset.Desc).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
						})
						if selected {
							if svg := theme.Icon("check"); svg != nil {
								ui.Icon(svg).Style(s.FontSize(13), s.TextColor(s.Hex(preset.Hex)), s.NoShrink(true))
							}
						}
					})
					btn.OnClick(func() {
						p.general.accentPreset = preset.ID
						emitAppearance()
						p.pushToast("已应用主题配色："+preset.Label, state.ToastSuccess)
						p.bumpUI()
					})
				}
			})
		})

		// Compact 性能监控 HUD switch tucked neatly inside 外观与主题
		hudLabel := "已关闭"
		if perfHUD {
			hudLabel = "已开启"
		}
		stSettingRow(pal, "general-perfhud-row", "性能监控 HUD (F12)", "在工作台右上角显示轻量化 Braun LCD 帧率 / 内存 / 协程实时胶囊", true, func() {
			ui.Text(hudLabel).Style(s.FontSize(12), s.TextColor(pal.Muted), s.NoWrap(true))
			braunSwitch(pal, "general-perfhud-switch", "切换性能 HUD", perfHUD, false, func() {
				if p.cb.OnTogglePerfHUD != nil {
					p.cb.OnTogglePerfHUD()
				} else if p.store != nil {
					p.store.TogglePerfHUD()
				}
				p.bumpUI()
			})
		})
	})
}
