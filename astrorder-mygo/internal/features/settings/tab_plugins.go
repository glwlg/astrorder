package settings

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type pluginConfigEntry struct {
	Key   string
	Value string
}

type drawerSchemaFieldState struct {
	Field       api.PluginSettingField
	TextVal     string // string | number | select
	BoolVal     bool   // boolean
	SecretDraft string // secret (never prefilled with plaintext)
}

type pluginsTabState struct {
	search           string
	searchRev        *ui.Signal[uint64]
	category         string // all | enabled | workspace | viewer | external
	backendExts      []api.PluginSummary
	pluginSettings   api.PluginSettingsView
	settingsVersion  uint64
	marketplace      []api.MarketplacePluginEntry
	showMarketplace  bool
	mpInstallingID   string
	mpUninstallingID string
	installPathOpen  bool
	installMode      string // "local" | "remote"
	installPathInput string
	installURLInput  string
	installSHAInput  string

	// Inline per-card collapsible options (参数配置)
	expandedCards map[string]bool
	inlineDrafts  map[string]*string

	// Permission grant prompt (HTTP 409 from POST /api/v1/extensions/{id}/enable)
	pendingPermPlugin string
	pendingPerms      []string
	pendingPermDetail string

	// Agent engine disable guard confirmation (when running/waiting sessions exist)
	pendingDisableAgentID      string
	pendingDisableAgentName    string
	pendingDisableAgentRunning int
	pendingDisableRelatedID    string
	pendingDisableRelatedLabel string

	// Viewport-anchored floating Braun Config Drawer state
	drawerOpen         bool
	drawerPlugin       api.PluginSummary
	drawerLoading      bool
	drawerSaving       bool
	drawerTesting      bool
	drawerErr          string
	drawerTestOK       bool
	drawerTestMsg      string
	drawerSchemaFields []drawerSchemaFieldState
	drawerEntries      []pluginConfigEntry
	drawerSecrets      map[string]string
	drawerSecretsSet   map[string]bool
	drawerNewKey       string
	drawerNewVal       string

	// Local Runtimes & Toolchain (本地运行时与工具链)
	tc toolchainRuntimeState
}

func (p *Page) initPluginsDefaults() {
	p.plugins = pluginsTabState{
		searchRev:   ui.NewSignal[uint64](0).OwnedWrite(),
		category:    PluginCatAll,
		installMode: "local",
		pluginSettings: api.PluginSettingsView{
			Enabled: map[string]bool{},
			Configs: map[string]map[string]any{},
		},
		expandedCards:    map[string]bool{},
		inlineDrafts:     map[string]*string{},
		drawerSecrets:    map[string]string{},
		drawerSecretsSet: map[string]bool{},
		tc:               defaultToolchainRuntimeState(),
	}
}

func (p *Page) pluginSearchRevSig() *ui.Signal[uint64] {
	if p.plugins.searchRev == nil {
		p.plugins.searchRev = ui.NewSignal[uint64](0).OwnedWrite()
	}
	return p.plugins.searchRev
}

func (p *Page) bumpPluginSearch() {
	p.pluginSearchRevSig().Update(func(v uint64) uint64 { return v + 1 })
}

func (p *Page) loadPluginsAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			exts   []api.PluginSummary
			extErr error
			ps     api.PluginSettingsView
			psErr  error
			mp     []api.MarketplacePluginEntry
		)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			exts, extErr = p.client.ListExtensions(ctx)
		}()
		go func() {
			defer wg.Done()
			ps, psErr = p.client.GetPluginSettings(ctx)
		}()
		go func() {
			defer wg.Done()
			mp, _ = p.client.GetExtensionMarketplace(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabPlugins] = false
		if extErr == nil {
			p.inbox.extensions = exts
			p.inbox.hasExtensions = true
		}
		if psErr == nil {
			p.inbox.pluginSettings = ps
			p.inbox.hasPluginSettings = true
		}
		if extErr == nil || psErr == nil {
			delete(p.inbox.tabErr, state.SettingsTabPlugins)
		} else {
			p.inbox.tabErr[state.SettingsTabPlugins] = "加载插件目录失败（已展示内置官方列表）：" + extErr.Error()
		}
		if mp != nil {
			p.inbox.marketplace = mp
			p.inbox.hasMarketplace = true
		}
		p.mu.Unlock()

		if p.store != nil {
			if len(exts) > 0 {
				p.store.SetPluginCatalog(exts)
			}
			if len(ps.Enabled) > 0 {
				p.store.SetEnabledPlugins(ps.Enabled)
			}
		}
		p.notifyAsync()
	}()
}

func (p *Page) drainPluginsLocked() {
	if p.inbox.hasExtensions {
		p.inbox.hasExtensions = false
		p.plugins.backendExts = append([]api.PluginSummary(nil), p.inbox.extensions...)
	}
	if p.inbox.hasPluginSettings {
		p.inbox.hasPluginSettings = false
		p.plugins.pluginSettings = p.inbox.pluginSettings
		if p.plugins.pluginSettings.Enabled == nil {
			p.plugins.pluginSettings.Enabled = map[string]bool{}
		}
		if p.plugins.pluginSettings.Configs == nil {
			p.plugins.pluginSettings.Configs = map[string]map[string]any{}
		}
		if p.plugins.inlineDrafts == nil {
			p.plugins.inlineDrafts = map[string]*string{}
		}
		if p.plugins.expandedCards == nil {
			p.plugins.expandedCards = map[string]bool{}
		}
		p.plugins.settingsVersion++
	}
	if len(p.inbox.pluginRollbacks) > 0 {
		if p.plugins.pluginSettings.Enabled == nil {
			p.plugins.pluginSettings.Enabled = map[string]bool{}
		}
		for id, prev := range p.inbox.pluginRollbacks {
			p.plugins.pluginSettings.Enabled[id] = prev
			delete(p.inbox.pluginRollbacks, id)
		}
		p.plugins.settingsVersion++
	}
	if p.inbox.mpActionDone {
		p.inbox.mpActionDone = false
		p.plugins.mpInstallingID = ""
		p.plugins.mpUninstallingID = ""
	}
	if p.inbox.hasMarketplace {
		p.inbox.hasMarketplace = false
		p.plugins.marketplace = append([]api.MarketplacePluginEntry(nil), p.inbox.marketplace...)
	}
	if p.inbox.hasPluginConfig {
		p.inbox.hasPluginConfig = false
		if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == p.inbox.pluginConfigID {
			p.plugins.drawerLoading = false
			if p.inbox.pluginConfigErr != "" {
				if p.drawerHasSchema() {
					p.plugins.drawerErr = "读取扩展配置失败：" + p.inbox.pluginConfigErr
				}
			} else {
				p.plugins.drawerErr = ""
				p.applyExtensionConfigToDrawer(p.inbox.pluginConfigResp, false)
			}
		}
	}
	if p.inbox.hasPluginCfgSaved {
		p.inbox.hasPluginCfgSaved = false
		if p.inbox.pluginCfgSaveErr == "" && p.inbox.pluginCfgSavedID != "" && p.inbox.pluginCfgSavedResp.Values != nil {
			if p.plugins.pluginSettings.Configs == nil {
				p.plugins.pluginSettings.Configs = map[string]map[string]any{}
			}
			p.plugins.pluginSettings.Configs[p.inbox.pluginCfgSavedID] = p.inbox.pluginCfgSavedResp.Values
		}
		if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == p.inbox.pluginCfgSavedID {
			p.plugins.drawerSaving = false
			if p.inbox.pluginCfgSaveErr != "" {
				p.plugins.drawerErr = p.inbox.pluginCfgSaveErr
			} else {
				p.plugins.drawerErr = ""
				p.applyExtensionConfigToDrawer(p.inbox.pluginCfgSavedResp, true)
			}
		}
	}
	if p.inbox.hasPluginCfgTest {
		p.inbox.hasPluginCfgTest = false
		if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == p.inbox.pluginCfgTestID {
			p.plugins.drawerTesting = false
			p.plugins.drawerTestOK = p.inbox.pluginCfgTestOK
			p.plugins.drawerTestMsg = p.inbox.pluginCfgTestMsg
		}
	}
	if p.inbox.pendingPermPlugin != "" {
		p.plugins.pendingPermPlugin = p.inbox.pendingPermPlugin
		p.plugins.pendingPerms = append([]string(nil), p.inbox.pendingPerms...)
		p.plugins.pendingPermDetail = p.inbox.pendingPermDetail
		p.inbox.pendingPermPlugin = ""
		p.inbox.pendingPerms = nil
		p.inbox.pendingPermDetail = ""
	}
	p.drainPluginsToolchainLocked()
}

func (p *Page) applyExtensionConfigToDrawer(resp api.ExtensionConfigResponse, clearSecretDrafts bool) {
	if p.plugins.drawerSecrets == nil {
		p.plugins.drawerSecrets = map[string]string{}
	}
	if p.plugins.drawerSecretsSet == nil {
		p.plugins.drawerSecretsSet = map[string]bool{}
	}
	for k, v := range resp.MaskedSecrets {
		if strings.TrimSpace(v) != "" {
			p.plugins.drawerSecrets[k] = v
			p.plugins.drawerSecretsSet[k] = true
		}
	}
	for k, set := range resp.SecretsSet {
		if set {
			p.plugins.drawerSecretsSet[k] = true
		}
	}
	if p.drawerHasSchema() {
		if len(resp.Values) > 0 {
			p.plugins.drawerSchemaFields = buildSchemaFieldStates(p.plugins.drawerPlugin.Settings.Schema, resp.Values)
		}
		if clearSecretDrafts {
			for i := range p.plugins.drawerSchemaFields {
				p.plugins.drawerSchemaFields[i].SecretDraft = ""
			}
		}
	} else if len(resp.Values) > 0 {
		p.plugins.drawerEntries = mapToConfigEntries(resp.Values)
	}
}

func (p *Page) drawerHasSchema() bool {
	return p.plugins.drawerPlugin.Settings != nil && len(p.plugins.drawerPlugin.Settings.Schema) > 0
}

func (p *Page) closePluginConfigDrawer() {
	p.plugins.drawerOpen = false
	p.plugins.drawerLoading = false
	p.plugins.drawerSaving = false
	p.plugins.drawerTesting = false
	p.plugins.drawerErr = ""
	p.plugins.drawerTestMsg = ""
}

func mapToConfigEntries(vals map[string]any) []pluginConfigEntry {
	if len(vals) == 0 {
		return nil
	}
	keys := sortedMapKeys(vals)
	out := make([]pluginConfigEntry, 0, len(keys))
	for _, k := range keys {
		out = append(out, pluginConfigEntry{
			Key:   k,
			Value: formatAnyValue(vals[k]),
		})
	}
	return out
}

func formatAnyValue(v any) string {
	if v == nil {
		return ""
	}
	switch n := v.(type) {
	case float64:
		return formatNumberFloat(n)
	case float32:
		return formatNumberFloat(float64(n))
	case int:
		return strconv.Itoa(n)
	case int64:
		return strconv.FormatInt(n, 10)
	case bool:
		return strconv.FormatBool(n)
	case string:
		return n
	default:
		return fmt.Sprint(v)
	}
}

func formatNumberFloat(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	if math.Abs(v-math.Round(v)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func parseAnyBool(v any, fallback bool) bool {
	if v == nil {
		return fallback
	}
	switch b := v.(type) {
	case bool:
		return b
	case string:
		s := strings.ToLower(strings.TrimSpace(b))
		if s == "true" || s == "1" || s == "yes" {
			return true
		}
		if s == "false" || s == "0" || s == "no" {
			return false
		}
	case float64:
		return b != 0
	case int:
		return b != 0
	}
	return fallback
}

func parseAnyFloat(v any, fallback float64) float64 {
	if v == nil {
		return fallback
	}
	switch n := v.(type) {
	case float64:
		if !math.IsNaN(n) && !math.IsInf(n, 0) {
			return n
		}
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		if parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			return parsed
		}
	}
	return fallback
}

func buildSchemaFieldStates(schema []api.PluginSettingField, serverValues map[string]any) []drawerSchemaFieldState {
	out := make([]drawerSchemaFieldState, 0, len(schema))
	for _, field := range schema {
		st := drawerSchemaFieldState{Field: field}
		var raw any
		if serverValues != nil {
			if v, ok := serverValues[field.Key]; ok && v != nil {
				raw = v
			}
		}
		if raw == nil {
			raw = field.DefaultValue
		}
		switch strings.ToLower(strings.TrimSpace(field.Type)) {
		case "boolean":
			st.BoolVal = parseAnyBool(raw, false)
		case "number":
			if raw != nil {
				st.TextVal = formatAnyValue(raw)
			} else if field.Min != nil {
				st.TextVal = formatNumberFloat(*field.Min)
			} else {
				st.TextVal = "0"
			}
		case "secret":
			st.SecretDraft = ""
		default: // string | select
			st.TextVal = formatAnyValue(raw)
		}
		out = append(out, st)
	}
	return out
}

func (p *Page) effectivePlugins() []api.PluginSummary {
	var storeCatalog []api.PluginSummary
	var storeEnabled map[string]bool
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			storeCatalog = append([]api.PluginSummary(nil), st.PluginCatalog...)
			storeEnabled = make(map[string]bool, len(st.EnabledPlugins))
			for k, v := range st.EnabledPlugins {
				storeEnabled[k] = v
			}
		})
	}
	return mergePluginCatalog(storeCatalog, p.plugins.backendExts, p.plugins.pluginSettings.Enabled, storeEnabled)
}

func (p *Page) runningSessionsForAgentKind(kind string) int {
	if p.store == nil {
		return 0
	}
	canon := state.CanonicalAgentKind(kind)
	if canon == "" {
		return 0
	}
	cnt := 0
	p.store.Read(func(st *state.State) {
		for _, sess := range st.Sessions {
			if sess.Archived || state.IsHiddenRailSession(sess) {
				continue
			}
			if sess.Status != "running" && sess.Status != "waiting_approval" {
				continue
			}
			ag, ok := st.Agents[sess.AgentID]
			if ok && state.CanonicalAgentKind(ag.Kind) == canon {
				cnt++
			}
		}
	})
	return cnt
}

func (p *Page) isPluginEnabledLocal(pluginID string) bool {
	if flag, ok := p.plugins.pluginSettings.Enabled[pluginID]; ok {
		return flag
	}
	if p.store != nil {
		return p.store.IsPluginEnabled(pluginID)
	}
	return state.DefaultPluginEnabled(pluginID)
}

func (p *Page) requestTogglePlugin(plug api.PluginSummary, nextEnabled bool) {
	if isAgentEnginePluginID(plug.ID) && !nextEnabled {
		kind := agentKindFromPluginID(plug.ID)
		running := p.runningSessionsForAgentKind(kind)
		if running > 0 {
			p.plugins.pendingDisableAgentID = plug.ID
			p.plugins.pendingDisableAgentName = firstNonEmpty(plug.Name, plug.ID)
			p.plugins.pendingDisableAgentRunning = running
			if plug.ID == "agent-antigravity" && p.isPluginEnabledLocal("workspace-agent-accounts") {
				p.plugins.pendingDisableRelatedID = "workspace-agent-accounts"
				p.plugins.pendingDisableRelatedLabel = "Agent 多账号与配额池"
			} else {
				p.plugins.pendingDisableRelatedID = ""
				p.plugins.pendingDisableRelatedLabel = ""
			}
			return
		}
	}
	p.togglePluginAsync(plug, nextEnabled, nil)
}

func (p *Page) togglePluginAsync(plug api.PluginSummary, nextEnabled bool, grantPerms []string) {
	prevEnabled := p.isPluginEnabledLocal(plug.ID)
	if p.store != nil {
		p.store.SetPluginEnabled(plug.ID, nextEnabled)
	}
	if p.plugins.pluginSettings.Enabled == nil {
		p.plugins.pluginSettings.Enabled = map[string]bool{}
	}
	p.plugins.pluginSettings.Enabled[plug.ID] = nextEnabled

	if p.client == nil {
		p.pushToast(fmt.Sprintf("已%s插件：%s", map[bool]string{true: "启用", false: "停用"}[nextEnabled], plug.Name), state.ToastSuccess)
		return
	}

	rollback := func() {
		if p.store != nil {
			p.store.SetPluginEnabled(plug.ID, prevEnabled)
		}
		p.mu.Lock()
		p.inbox.pluginRollbacks[plug.ID] = prevEnabled
		p.mu.Unlock()
	}

	// Built-in plugins (Agent engines, system/voice capabilities, sidecar viewers)
	// persist directly via PUT /api/v1/plugins/settings without hitting extension host runtime.
	if strings.EqualFold(strings.TrimSpace(plug.Source), "builtin") {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if _, pErr := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Enabled: map[string]bool{plug.ID: nextEnabled},
			}); pErr != nil {
				rollback()
				p.setTabStatus(state.SettingsTabPlugins, "切换插件状态失败："+pErr.Error(), "")
				p.notifyAsync()
				return
			}
			msg := fmt.Sprintf("插件「%s」已%s", firstNonEmpty(plug.Name, plug.ID), map[bool]string{true: "启用", false: "停用"}[nextEnabled])
			if isAgentEnginePluginID(plug.ID) && !nextEnabled {
				msg = fmt.Sprintf("已停用 %s，历史会话仍可只读查看", firstNonEmpty(plug.Name, plug.ID))
			}
			p.setTabStatus(state.SettingsTabPlugins, "", msg)
			p.notifyAsync()
		}()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		res, err := p.client.SetExtensionEnabled(ctx, plug.ID, nextEnabled, grantPerms)
		if err == nil && res.RequiresPermissionGrant {
			rollback()
			p.mu.Lock()
			p.inbox.pendingPermPlugin = plug.ID
			p.inbox.pendingPerms = res.PendingPermissions
			p.inbox.pendingPermDetail = firstNonEmpty(res.Detail, "该插件需要授予额外运行权限后才能启用")
			p.mu.Unlock()
			p.notifyAsync()
			return
		}
		if err != nil {
			// Never silently fall back to UpdatePluginSettings and report fake success:
			// roll back optimistic UI/store state and surface the authoritative backend error.
			rollback()
			p.setTabStatus(state.SettingsTabPlugins, "切换插件状态失败："+err.Error(), "")
			p.notifyAsync()
			return
		}

		if _, pErr := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Enabled: map[string]bool{plug.ID: nextEnabled},
		}); pErr != nil {
			// Extension host succeeded, warn without falsely reverting runtime state.
			p.setTabStatus(state.SettingsTabPlugins, "同步插件偏好失败："+pErr.Error(), "")
			p.notifyAsync()
			return
		}

		p.setTabStatus(state.SettingsTabPlugins, "", fmt.Sprintf("插件「%s」已%s", firstNonEmpty(plug.Name, plug.ID), map[bool]string{true: "启用", false: "停用"}[nextEnabled]))
		p.notifyAsync()
	}()
}

func (p *Page) restartPluginAsync(plug api.PluginSummary) {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := p.client.RestartExtension(ctx, plug.ID); err != nil {
			p.setTabStatus(state.SettingsTabPlugins, "重启插件失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "已重启插件："+firstNonEmpty(plug.Name, plug.ID))
		}
		p.notifyAsync()
	}()
}

func (p *Page) uninstallPluginAsync(plug api.PluginSummary) {
	if p.client == nil {
		return
	}
	if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == plug.ID {
		p.closePluginConfigDrawer()
	}
	p.plugins.mpUninstallingID = plug.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := p.client.UninstallExtension(ctx, plug.ID)
		p.mu.Lock()
		p.inbox.mpActionDone = true
		p.mu.Unlock()
		if err != nil {
			p.setTabStatus(state.SettingsTabPlugins, "卸载插件失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "已卸载扩展："+firstNonEmpty(plug.Name, plug.ID))
			p.loadPluginsAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) installMarketplacePluginAsync(entry api.MarketplacePluginEntry) {
	if p.client == nil || strings.TrimSpace(entry.DownloadURL) == "" {
		return
	}
	p.plugins.mpInstallingID = entry.ID
	p.bumpUI()
	actionLbl := "安装"
	if entry.Installed {
		actionLbl = "升级"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		item, err := p.client.InstallExtensionFromRemote(ctx, entry.DownloadURL, entry.SHA256, entry.ID)
		p.mu.Lock()
		p.inbox.mpActionDone = true
		p.mu.Unlock()
		if err != nil {
			p.setTabStatus(state.SettingsTabPlugins, actionLbl+"扩展失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", fmt.Sprintf("已%s扩展：%s", actionLbl, firstNonEmpty(item.Name, entry.Name, entry.ID)))
			p.loadPluginsAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) installExtensionFromLocalInputAsync(src string) {
	if p.client == nil || strings.TrimSpace(src) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var (
			item api.PluginSummary
			err  error
		)
		lower := strings.ToLower(strings.TrimSpace(src))
		switch {
		case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
			item, err = p.client.InstallExtensionFromRemote(ctx, src, "", "")
		case strings.HasSuffix(lower, ".zip"):
			data, readErr := os.ReadFile(src)
			if readErr != nil {
				err = fmt.Errorf("读取 .zip 扩展包失败：%w", readErr)
			} else {
				item, err = p.client.InstallExtensionFromZipBytes(ctx, filepath.Base(src), data)
			}
		default:
			item, err = p.client.InstallExtensionFromPath(ctx, src)
		}
		if err != nil {
			p.setTabStatus(state.SettingsTabPlugins, "安装扩展失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "已安装扩展："+firstNonEmpty(item.Name, item.ID))
			p.loadPluginsAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) installExtensionFromRemoteURLAsync(rawURL, sha256Hex string) {
	if p.client == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		item, err := p.client.InstallExtensionFromRemote(ctx, rawURL, sha256Hex, "")
		if err != nil {
			p.setTabStatus(state.SettingsTabPlugins, "远程安装扩展失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "已安装扩展："+firstNonEmpty(item.Name, item.ID))
			p.loadPluginsAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) openPluginPage(plug api.PluginSummary) {
	native, dynamic := resolvePluginPageTarget(plug)
	if native != nil {
		if p.store != nil {
			p.store.Navigate(native.Route, native.SubTab)
		}
		return
	}
	if dynamic != nil {
		if p.cb.OnOpenPluginPage != nil {
			p.cb.OnOpenPluginPage(dynamic.PluginID, dynamic.PageID, dynamic.Title, dynamic.TargetURL)
		} else if p.store != nil {
			p.store.OpenPluginPage(dynamic.PluginID, dynamic.PageID, dynamic.Title, dynamic.TargetURL)
		}
	}
}

func (p *Page) openPluginSettingsAction(tab string, standalone bool) {
	norm := NormalizeTab(tab)
	if standalone && p.store != nil {
		p.store.OpenSettings(norm)
		return
	}
	p.SetTab(norm)
	p.lastStoreSubTab = norm
	p.ensureTabLoaded(norm, false)
}

func (p *Page) openPluginConfigDrawer(plug api.PluginSummary) {
	p.plugins.drawerOpen = true
	p.plugins.drawerPlugin = plug
	p.plugins.drawerLoading = false
	p.plugins.drawerSaving = false
	p.plugins.drawerTesting = false
	p.plugins.drawerErr = ""
	p.plugins.drawerTestOK = false
	p.plugins.drawerTestMsg = ""
	p.plugins.drawerNewKey = ""
	p.plugins.drawerNewVal = ""
	p.plugins.drawerSecrets = map[string]string{}
	p.plugins.drawerSecretsSet = map[string]bool{}

	existing := p.plugins.pluginSettings.Configs[plug.ID]
	if plug.Settings != nil && len(plug.Settings.Schema) > 0 {
		p.plugins.drawerSchemaFields = buildSchemaFieldStates(plug.Settings.Schema, existing)
		p.plugins.drawerEntries = nil
	} else {
		p.plugins.drawerSchemaFields = nil
		p.plugins.drawerEntries = mapToConfigEntries(existing)
	}

	if p.client == nil {
		return
	}
	p.plugins.drawerLoading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.GetExtensionConfig(ctx, plug.ID)
		p.mu.Lock()
		p.inbox.pluginConfigID = plug.ID
		if err != nil {
			p.inbox.pluginConfigResp = api.ExtensionConfigResponse{}
			p.inbox.pluginConfigErr = err.Error()
		} else {
			p.inbox.pluginConfigResp = cfg
			p.inbox.pluginConfigErr = ""
		}
		p.inbox.hasPluginConfig = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) collectSchemaDrawerPayload(validateRequired bool) (map[string]any, map[string]string, string) {
	values := make(map[string]any, len(p.plugins.drawerSchemaFields))
	secrets := map[string]string{}
	for i := range p.plugins.drawerSchemaFields {
		st := &p.plugins.drawerSchemaFields[i]
		f := st.Field
		label := firstNonEmpty(f.Label, f.Key)
		switch strings.ToLower(strings.TrimSpace(f.Type)) {
		case "boolean":
			values[f.Key] = st.BoolVal
		case "secret":
			draft := strings.TrimSpace(st.SecretDraft)
			isSet := p.plugins.drawerSecretsSet[f.Key] || strings.TrimSpace(p.plugins.drawerSecrets[f.Key]) != ""
			if validateRequired && f.Required && !isSet && draft == "" {
				return nil, nil, "请填写必填项：" + label
			}
			if draft != "" {
				secrets[f.Key] = st.SecretDraft
			}
		case "number":
			raw := strings.TrimSpace(st.TextVal)
			if raw == "" {
				if validateRequired && f.Required {
					return nil, nil, "请填写必填项：" + label
				}
				continue
			}
			num, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(num) || math.IsInf(num, 0) {
				return nil, nil, fmt.Sprintf("「%s」请输入有效数字", label)
			}
			if f.Min != nil && num < *f.Min {
				num = *f.Min
			}
			if f.Max != nil && num > *f.Max {
				num = *f.Max
			}
			st.TextVal = formatNumberFloat(num)
			values[f.Key] = num
		default: // string | select
			if validateRequired && f.Required && strings.TrimSpace(st.TextVal) == "" {
				return nil, nil, "请填写必填项：" + label
			}
			values[f.Key] = st.TextVal
		}
	}
	return values, secrets, ""
}

func (p *Page) savePluginDrawerConfigAsync() {
	plug := p.plugins.drawerPlugin
	var (
		vals    map[string]any
		secrets map[string]string
	)
	if p.drawerHasSchema() {
		var errMsg string
		vals, secrets, errMsg = p.collectSchemaDrawerPayload(true)
		if errMsg != "" {
			p.plugins.drawerErr = errMsg
			return
		}
	} else {
		vals = make(map[string]any, len(p.plugins.drawerEntries))
		for _, e := range p.plugins.drawerEntries {
			if k := strings.TrimSpace(e.Key); k != "" {
				vals[k] = e.Value
			}
		}
	}

	p.plugins.drawerErr = ""

	if p.client == nil {
		if p.plugins.pluginSettings.Configs == nil {
			p.plugins.pluginSettings.Configs = map[string]map[string]any{}
		}
		p.plugins.pluginSettings.Configs[plug.ID] = vals
		for k := range secrets {
			p.plugins.drawerSecretsSet[k] = true
			if p.plugins.drawerSecrets[k] == "" {
				p.plugins.drawerSecrets[k] = "••••••"
			}
		}
		for i := range p.plugins.drawerSchemaFields {
			p.plugins.drawerSchemaFields[i].SecretDraft = ""
		}
		p.pushToast(fmt.Sprintf("已保存「%s」配置", firstNonEmpty(plug.Name, plug.ID)), state.ToastSuccess)
		return
	}

	p.plugins.drawerSaving = true
	hasSchema := p.drawerHasSchema()
	isBuiltinOnly := strings.EqualFold(strings.TrimSpace(plug.Source), "builtin") && !hasSchema && len(secrets) == 0
	sentSecrets := make(map[string]string, len(secrets))
	for k, v := range secrets {
		sentSecrets[k] = v
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var (
			updated api.ExtensionConfigResponse
			saveErr error
		)
		if isBuiltinOnly {
			_, saveErr = p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{plug.ID: vals},
			})
			if saveErr == nil {
				updated.Values = vals
			}
		} else {
			// Extension/Schema/Secret configs MUST save via PUT /api/v1/extensions/{id}/config.
			// Never silently fall back to UpdatePluginSettings (which drops secrets and fakes success).
			updated, saveErr = p.client.UpdateExtensionConfig(ctx, plug.ID, vals, sentSecrets)
			if saveErr == nil {
				if updated.Values == nil {
					updated.Values = vals
				}
				_, _ = p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
					Configs: map[string]map[string]any{plug.ID: vals},
				})
			}
		}

		p.mu.Lock()
		p.inbox.pluginCfgSavedID = plug.ID
		if saveErr != nil {
			prefix := "保存插件配置失败："
			if len(sentSecrets) > 0 {
				prefix = "保存插件配置与密钥失败："
			}
			p.inbox.pluginCfgSaveErr = prefix + saveErr.Error()
		} else {
			p.inbox.pluginCfgSaveErr = ""
			if updated.MaskedSecrets == nil {
				updated.MaskedSecrets = map[string]string{}
			}
			if updated.SecretsSet == nil {
				updated.SecretsSet = map[string]bool{}
			}
			for k := range sentSecrets {
				updated.SecretsSet[k] = true
				if updated.MaskedSecrets[k] == "" {
					updated.MaskedSecrets[k] = "••••••"
				}
			}
			p.inbox.pluginCfgSavedResp = updated
		}
		p.inbox.hasPluginCfgSaved = true
		p.mu.Unlock()

		if saveErr != nil {
			prefix := "保存插件配置失败："
			if len(sentSecrets) > 0 {
				prefix = "保存插件配置与密钥失败："
			}
			p.pushToast(prefix+saveErr.Error(), state.ToastError)
		} else {
			p.pushToast(fmt.Sprintf("已保存「%s」配置", firstNonEmpty(plug.Name, plug.ID)), state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) testPluginDrawerConfigAsync() {
	plug := p.plugins.drawerPlugin
	if plug.Settings == nil || strings.TrimSpace(plug.Settings.TestEndpoint) == "" {
		return
	}
	endpoint := strings.TrimSpace(plug.Settings.TestEndpoint)
	vals, secrets, errMsg := p.collectSchemaDrawerPayload(false)
	if errMsg != "" {
		p.plugins.drawerErr = errMsg
		return
	}
	p.plugins.drawerErr = ""
	p.plugins.drawerTestMsg = ""
	if p.client == nil {
		p.plugins.drawerTestOK = true
		p.plugins.drawerTestMsg = "离线模式：配置格式校验通过"
		return
	}
	p.plugins.drawerTesting = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.TestExtensionEndpoint(ctx, plug.ID, endpoint, vals, secrets)
		ok := true
		msg := "连接测试通过"
		if err != nil {
			ok = false
			msg = "连接测试失败：" + err.Error()
		} else {
			if res.OK != nil && !*res.OK {
				ok = false
				msg = "连接测试未通过"
			}
			if m := firstNonEmpty(res.Message, res.Detail); m != "" {
				msg = m
			}
		}
		p.mu.Lock()
		p.inbox.pluginCfgTestID = plug.ID
		p.inbox.pluginCfgTestOK = ok
		p.inbox.pluginCfgTestMsg = msg
		p.inbox.hasPluginCfgTest = true
		p.mu.Unlock()
		if ok {
			p.pushToast(msg, state.ToastSuccess)
		} else {
			p.pushToast(msg, state.ToastError)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveInlinePluginOptionAsync(plugID, key string, value any) {
	if p.plugins.pluginSettings.Configs == nil {
		p.plugins.pluginSettings.Configs = map[string]map[string]any{}
	}
	cfg := make(map[string]any, len(p.plugins.pluginSettings.Configs[plugID])+1)
	for k, v := range p.plugins.pluginSettings.Configs[plugID] {
		cfg[k] = v
	}
	cfg[key] = value
	p.plugins.pluginSettings.Configs[plugID] = cfg

	if p.client == nil {
		p.pushToast("参数已更新", state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Configs: map[string]map[string]any{plugID: cfg},
		}); err != nil {
			p.pushToast("保存插件参数失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("插件参数已保存", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) inlineDraftPtr(plugID, optKey, initial string) *string {
	if p.plugins.inlineDrafts == nil {
		p.plugins.inlineDrafts = map[string]*string{}
	}
	k := plugID + "::" + optKey
	if ptr, ok := p.plugins.inlineDrafts[k]; ok && ptr != nil {
		return ptr
	}
	s := initial
	p.plugins.inlineDrafts[k] = &s
	return &s
}

func pluginSkeuoIconStem(plug api.PluginSummary) string {
	switch plug.ID {
	case "workspace-noosphere", "workspace-noosphere-avatar":
		return "noosphere"
	case "workspace-meetings":
		return "meetings"
	case "workspace-digest":
		return "digest"
	case "workspace-groups":
		return "groups"
	case "workspace-collab-stage":
		return "bot"
	case "workspace-monitor":
		return "monitor"
	case "workspace-agent-accounts":
		return "accounts"
	case "workspace-analytics-gateway":
		return "analytics"
	case "workspace-backups":
		return "backups"
	case "workspace-learning-radar":
		return "learning"
	case "im-bridge":
		return "channels"
	case "web-sentinel":
		return "web-sentinel"
	case "wechat-mp-secret":
		return "approval-strict"
	case "drawio-viewer":
		return "graph"
	case "excalidraw-viewer":
		return "edit"
	case "three-viewer":
		return "plugins"
	case "bastion-ssh":
		return "xshell-bridge"
	case "colab-compute":
		return "compute"
	case "dbx-viewer":
		return "database"
	case "gitlab-ci-viewer":
		return "git-branch"
	case "desktop-control":
		return "desktop"
	case "command-compression":
		return "terminal"
	case "code-checkpoints":
		return "history"
	case "sidebar-integrations":
		return "plug"
	case "workflow-git-worktree":
		return "git-branch"
	}
	return ""
}

func (p *Page) renderPluginsTab(pal theme.Palette, standalone bool) {
	busy, _, _ := p.tabMeta(state.SettingsTabPlugins)
	st := tokensFor(pal)
	all := p.effectivePlugins()
	enabledTotal := 0
	for _, item := range all {
		if item.Enabled {
			enabledTotal++
		}
	}

	// 1:1 WebView heading (PluginsPage.tsx)
	title := "插件管理"
	subtitle := "按能力分类管理全部工作台扩展、开发工具与本地运行时"
	if standalone {
		title = "插件与扩展中心"
		subtitle = "统一管理官方工作台插件、重型可视化预览器与第三方 ESM 动态扩展"
	} else if p.general.appProfile == "office" {
		title = "内置功能开关"
		subtitle = "按需启用或停用办公工作台内置模块，关闭后将从侧边栏隐藏"
	}
	settingsPageHeading(pal, title, subtitle, busy, func() {
		braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("已启用 %d / %d", enabledTotal, len(all)))
		braunButton(pal, "plugins-reload-btn", btnSecondary, "refresh", "重新扫描", p.client == nil).OnClick(func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				items, err := p.client.ReloadExtensions(ctx)
				if err != nil {
					p.setTabStatus(state.SettingsTabPlugins, "重新扫描失败："+err.Error(), "")
				} else {
					p.mu.Lock()
					p.inbox.extensions = items
					p.inbox.hasExtensions = true
					p.inbox.tabNotice[state.SettingsTabPlugins] = fmt.Sprintf("已重新扫描 %d 个扩展", len(items))
					p.mu.Unlock()
					if p.store != nil {
						p.store.SetPluginCatalog(items)
					}
				}
				p.notifyAsync()
			}()
		})
		braunButton(pal, "plugins-install-toggle", btnSecondary, "plus", "本地安装", false).OnClick(func() {
			p.plugins.installPathOpen = !p.plugins.installPathOpen
			p.bumpUI()
		})
		mpLbl := "插件商店"
		if p.plugins.showMarketplace {
			mpLbl = "返回已安装"
		}
		braunButton(pal, "plugins-marketplace-toggle", btnSecondary, "orbit", mpLbl, false).OnClick(func() {
			p.plugins.showMarketplace = !p.plugins.showMarketplace
			p.bumpUI()
		})
		if standalone && p.cb.OnClose != nil {
			braunButton(pal, "plugins-standalone-close", btnSecondary, "x", "关闭", false).OnClick(func() {
				p.cb.OnClose()
			})
		}
	})

	// Permission grant prompt banner (when backend returned HTTP 409)
	if p.plugins.pendingPermPlugin != "" {
		pid := p.plugins.pendingPermPlugin
		perms := append([]string(nil), p.plugins.pendingPerms...)
		braunCard(pal, "plugins-perm-card", "需要授予插件运行权限 · "+pid, p.plugins.pendingPermDetail, func() {
			braunButton(pal, "plugins-perm-cancel", btnSecondary, "x", "取消", false).OnClick(func() {
				p.plugins.pendingPermPlugin = ""
				p.plugins.pendingPerms = nil
				p.bumpUI()
			})
			braunButton(pal, "plugins-perm-grant", btnAccent, "approval-auto", "授权并启用", false).OnClick(func() {
				var target api.PluginSummary
				for _, item := range all {
					if item.ID == pid {
						target = item
						break
					}
				}
				if target.ID == "" {
					target = api.PluginSummary{ID: pid, Name: pid}
				}
				p.plugins.pendingPermPlugin = ""
				p.plugins.pendingPerms = nil
				p.togglePluginAsync(target, true, perms)
				p.bumpUI()
			})
		}, func() {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
				for _, perm := range perms {
					braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, perm)
				}
			})
		})
	}

	// Agent Engine Disable Guard Banner (matches AgentDisableGuardModal.tsx)
	if p.plugins.pendingDisableAgentID != "" {
		aid := p.plugins.pendingDisableAgentID
		aname := p.plugins.pendingDisableAgentName
		running := p.plugins.pendingDisableAgentRunning
		relID := p.plugins.pendingDisableRelatedID
		relLbl := p.plugins.pendingDisableRelatedLabel
		detail := fmt.Sprintf("当前有 %d 个「%s」会话正在运行或等待审批。停用后将隐藏新建入口，历史会话仍可只读查看。", running, aname)
		braunCard(pal, "plugins-agent-disable-guard", "确认停用 Agent 引擎 · "+aname, detail, func() {
			braunButton(pal, "plugins-agent-disable-cancel", btnSecondary, "x", "取消", false).OnClick(func() {
				p.plugins.pendingDisableAgentID = ""
				p.bumpUI()
			})
			if relID != "" {
				braunButton(pal, "plugins-agent-disable-with-rel", btnDanger, "x", "停用引擎及「"+relLbl+"」", false).OnClick(func() {
					p.plugins.pendingDisableAgentID = ""
					p.togglePluginAsync(api.PluginSummary{ID: aid, Name: aname, Source: "builtin"}, false, nil)
					p.togglePluginAsync(api.PluginSummary{ID: relID, Name: relLbl, Source: "official"}, false, nil)
					p.bumpUI()
				})
			}
			braunButton(pal, "plugins-agent-disable-confirm", btnDanger, "check", "仍停用引擎", false).OnClick(func() {
				p.plugins.pendingDisableAgentID = ""
				p.togglePluginAsync(api.PluginSummary{ID: aid, Name: aname, Source: "builtin"}, false, nil)
				p.bumpUI()
			})
		}, nil)
	}

	// Toolbar: search + category tabs + summary pill
	ui.Column().Key("plugins-toolbar").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(10), style.Align(style.Center)).Children(func() {
			braunFieldInput(pal, "plugins-search", "", "搜索插件名称、ID、功能描述…", &p.plugins.search, false, p.bumpPluginSearch)
			braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("共 %d 个插件", len(all)))
		})

		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(func() {
			braunSegmented(pal, "plugins-cat-filter", []segOption{
				{Value: PluginCatAll, Label: "全部"},
				{Value: PluginCatEnabled, Label: "已启用"},
				{Value: PluginCatAgent, Label: "Agent 引擎"},
				{Value: PluginCatRuntime, Label: "本地运行时与工具链"},
				{Value: PluginCatWorkspace, Label: "官方工作台"},
				{Value: PluginCatViewer, Label: "可视化预览器"},
				{Value: PluginCatExternal, Label: "第三方"},
			}, p.plugins.category, func(next string) {
				p.plugins.category = next
				p.plugins.showMarketplace = false
				if next == PluginCatRuntime || next == PluginCatAgent {
					p.loadToolchainAsync(p.plugins.tc.envID, false)
				}
				p.bumpUI()
			})
		})

		if p.plugins.installPathOpen {
			mode := firstNonEmpty(p.plugins.installMode, "local")
			ui.Column().
				Key("plugins-install-panel").
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(8), style.Radius(10), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					braunRow(pal, "plugins-install-mode-row", "安装方式", "支持本地目录（含 plugin.json）、本地 .zip 安装包或远程 HTTPS 压缩包地址", func() {
						braunSegmented(pal, "plugins-install-mode-seg", []segOption{
							{Value: "local", Label: "本地目录 / .zip"},
							{Value: "remote", Label: "远程 URL"},
						}, mode, func(next string) {
							p.plugins.installMode = next
							p.bumpUI()
						})
					})
					if mode == "remote" {
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
							braunFieldInput(pal, "plugins-install-url", "远程安装包 URL（https://…/*.zip）", "https://example.com/my-plugin.zip", &p.plugins.installURLInput, false, p.bumpInput)
							braunFieldInput(pal, "plugins-install-sha", "SHA-256 校验（可选）", "64 位十六进制摘要", &p.plugins.installSHAInput, false)
							braunButton(pal, "plugins-install-remote-submit", btnPrimary, "download", "下载并安装", p.bindInputDisabled(func() bool {
								return strings.TrimSpace(p.plugins.installURLInput) == "" || p.client == nil
							})).OnClick(func() {
								rawURL := strings.TrimSpace(p.plugins.installURLInput)
								sha := strings.TrimSpace(p.plugins.installSHAInput)
								p.plugins.installURLInput = ""
								p.plugins.installSHAInput = ""
								p.plugins.installPathOpen = false
								p.bumpUI()
								p.installExtensionFromRemoteURLAsync(rawURL, sha)
							})
						})
					} else {
						ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
							braunFieldInput(pal, "plugins-install-path", "本地扩展目录或 .zip 压缩包路径", "/path/to/my-plugin 或 /path/to/plugin.zip", &p.plugins.installPathInput, false, p.bumpInput)
							braunButton(pal, "plugins-install-submit", btnPrimary, "download", "安装扩展", p.bindInputDisabled(func() bool {
								return strings.TrimSpace(p.plugins.installPathInput) == "" || p.client == nil
							})).OnClick(func() {
								src := strings.TrimSpace(p.plugins.installPathInput)
								p.plugins.installPathInput = ""
								p.plugins.installPathOpen = false
								p.bumpUI()
								p.installExtensionFromLocalInputAsync(src)
							})
						})
					}
				})
		}
	})

	if !standalone && p.SettingsMode() == SettingsModeBasic && p.general.appProfile != "office" {
		stInlineNotice(pal, "plugins-basic-notice",
			"在一般配置模式下可随时开关所有工作台功能；切换到高级配置可同时管理环境连接、技能与命令压缩。",
			"切换到高级配置",
			func() {
				p.SetSettingsMode(SettingsModeAdvanced)
				p.bumpUI()
			},
		)
	}

	// Optional Marketplace catalog section
	if p.plugins.showMarketplace {
		p.renderPluginMarketplaceSection(pal)
		return
	}

	// Search-reactive body: typing in plugins-search updates only this section, keeping input focus intact.
	ui.Dynamic(func() {
		_ = p.pluginSearchRevSig().Get()

		// Local Runtimes & Toolchain view (设置 → 功能与插件 → 本地运行时与工具链)
		if p.plugins.category == PluginCatRuntime {
			p.renderPluginsToolchainSection(pal)
			return
		}

		// Filtered Plugin Cards (2-column responsive Braun tile grid)
		q := strings.ToLower(strings.TrimSpace(p.plugins.search))
		if isToolchainSearchQuery(q) {
			stInlineNotice(pal, "plugins-runtime-search-hint",
				"正在查找本地运行时或 Agent 引擎（如 uv / uvx、Node.js、Git、Codex、Hermes）？",
				"前往本地运行时与工具链",
				func() {
					p.plugins.category = PluginCatRuntime
					p.loadToolchainAsync(p.plugins.tc.envID, false)
					p.bumpUI()
				},
			)
		}
		filtered := make([]api.PluginSummary, 0, len(all))
		for _, plug := range all {
			switch p.plugins.category {
			case PluginCatEnabled:
				if !plug.Enabled {
					continue
				}
			case PluginCatAgent:
				if pluginFilterCategory(plug) != PluginCatAgent {
					continue
				}
			case PluginCatWorkspace:
				if pluginFilterCategory(plug) != PluginCatWorkspace {
					continue
				}
			case PluginCatViewer:
				if pluginFilterCategory(plug) != PluginCatViewer {
					continue
				}
			case PluginCatExternal:
				if pluginFilterCategory(plug) != PluginCatExternal {
					continue
				}
			}
			if q != "" {
				hay := strings.ToLower(plug.ID + " " + plug.Name + " " + plug.Description + " " + plug.Category + " " + plug.Author)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			filtered = append(filtered, plug)
		}

		if len(filtered) == 0 {
			braunCard(pal, "plugins-empty", "未找到匹配插件", "请调整搜索关键词或切换分类筛选标签。", nil, nil)
			return
		}

		// Filtered Plugin Cards (responsive 2-column equal-height Braun tile grid)
		var winW float32
		if cur := ui.Current(); cur != nil {
			winW = cur.Size().Get().Width
		}
		twoCol := winW == 0 || winW >= 820
		ui.Column().Key("plugins-cards-grid").Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
			if !twoCol {
				for idx, plug := range filtered {
					plug := plug
					p.renderPluginCard(pal, idx, plug, standalone)
				}
				return
			}
			for i := 0; i < len(filtered); i += 2 {
				left := filtered[i]
				hasRight := i+1 < len(filtered)
				var right api.PluginSummary
				if hasRight {
					right = filtered[i+1]
				}
				align := style.Stretch
				if p.plugins.expandedCards[left.ID] || (hasRight && p.plugins.expandedCards[right.ID]) {
					align = style.Start
				}
				ui.Row().
					Key(fmt.Sprintf("plugins-row-%d", i/2)).
					Style(style.Width(style.Fill), style.Gap(12), style.Align(align)).
					Children(func() {
						p.renderPluginCard(pal, i, left, standalone)
						if hasRight {
							p.renderPluginCard(pal, i+1, right, standalone)
						} else {
							ui.Box().Style(style.Grow(1), style.MinWidth(0))
						}
					})
			}
		})
	})
}

func (p *Page) renderPluginCard(pal theme.Palette, idx int, plug api.PluginSummary, standalone bool) {
	st := tokensFor(pal)
	meta := builtinPluginConfigMeta[plug.ID]

	catTag := "官方工作台"
	catBg := st.inputBg
	catFg := pal.Muted
	switch pluginFilterCategory(plug) {
	case PluginCatAgent:
		catTag = "Agent 引擎"
		catBg = pal.BlueSoft
		catFg = pal.Blue
	case PluginCatViewer:
		catTag = "可视化预览器"
		catBg = pal.OrangeSoft
		catFg = st.orangeBar
	case PluginCatExternal:
		catTag = "第三方扩展"
		catBg = pal.VioletSoft
		catFg = pal.Violet
	default:
		if strings.EqualFold(plug.Source, "builtin") {
			catTag = "内置能力"
		}
	}

	stateDot := pal.Subtle
	if plug.Enabled {
		if strings.EqualFold(plug.RuntimeState, "error") {
			stateDot = st.dangerFg
		} else {
			stateDot = st.okFg
		}
	}

	hasOptions := len(meta.ConfigOptions) > 0
	hasDrawer := hasPluginSettingsDrawer(plug)
	hasSettingsLink := plug.Enabled && meta.SettingsAction != nil
	hasPageBtn := plug.Enabled && hasPluginPage(plug)
	canRestart := strings.EqualFold(plug.BackendType, "process") && plug.Enabled
	isExternal := strings.EqualFold(plug.Source, "external")
	isAgentEngine := isAgentEnginePluginID(plug.ID)
	showFooter := hasOptions || hasDrawer || hasSettingsLink || hasPageBtn || canRestart || isExternal || isAgentEngine

	card := ui.Column().
		Key(fmt.Sprintf("plugin-card-%d-%s", idx, plug.ID)).
		Style(
			style.Grow(1), style.MinWidth(0), style.Padding(14, 16), style.Gap(10), style.Radius(11),
			style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(pal.Border),
			style.Shadow(
				style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
				style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.cardShadow},
			),
		)
	card.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
			// Braun icon well: Skeuo WebP bitmap when mapped, crisp SVG fallback
			iconBg := st.inputBg
			iconFg := pal.Muted
			if plug.Enabled {
				iconBg = pal.OrangeSoft
				iconFg = st.orangeBar
			}
			ui.Box().
				Style(style.Width(34), style.Height(34), style.Radius(9), style.Background(iconBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					if isAgentEngine {
						if bmp := theme.AgentBrandBitmap(agentKindFromPluginID(plug.ID), pal.Dark); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(style.Width(22), style.Height(22))
							return
						}
					}
					if stem := pluginSkeuoIconStem(plug); stem != "" {
						if bmp := theme.UIIconBitmap(stem); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(style.Width(22), style.Height(22))
							return
						}
					}
					if svg := theme.Icon(pluginDisplayIcon(plug)); svg != nil {
						ui.Icon(svg).Style(style.FontSize(16), style.TextColor(iconFg))
					}
				})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Text(firstNonEmpty(plug.Name, plug.ID)).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(pal.Ink))
					braunPill(st.inputBg, pal.Subtle, pal.Border, nil, "v"+strings.TrimPrefix(firstNonEmpty(plug.Version, "1.0.0"), "v"))
				})
				ui.Row().Style(style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
					braunPill(catBg, catFg, pal.Border, nil, catTag)
					statusLbl := "已停用"
					if plug.Enabled {
						switch strings.ToLower(strings.TrimSpace(plug.RuntimeState)) {
						case "starting":
							statusLbl = "启动中"
						case "error":
							statusLbl = "异常"
						default:
							statusLbl = "运行中"
						}
					}
					braunPill(st.keyBg, pal.Muted, pal.Border, &stateDot, statusLbl)
					ui.Text(plug.ID).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
				})
			})

			braunSwitch(pal, "plug-sw-"+plug.ID, "开关插件 "+plug.ID, plug.Enabled, false, func() {
				p.requestTogglePlugin(plug, !plug.Enabled)
				p.bumpUI()
			})
		})

		if plug.Description != "" {
			ui.Text(plug.Description).Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))
		}
		if plug.Contributes != nil && (len(plug.Contributes.MCPServers) > 0 || len(plug.Contributes.AgentSkills) > 0) {
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(5), style.Align(style.Center)).Children(func() {
				for _, ms := range plug.Contributes.MCPServers {
					label := "MCP · /mcp/" + firstNonEmpty(ms.Slug, "server")
					braunPill(pal.OrangeSoft, st.orangeBar, pal.Border, nil, label)
				}
				if n := len(plug.Contributes.AgentSkills); n > 0 {
					braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("Agent 技能 ×%d", n))
				}
			})
		}
		if plug.RuntimeError != "" {
			braunBanner(pal, "plug-err-"+plug.ID, "error", plug.RuntimeError)
		}

		// Pin footer cleanly to card bottom when paired cards stretch to equal row height.
		if showFooter {
			ui.Box().Style(style.Grow(1))
		}

		// Footer actions: ONLY render genuine actions (no blanket KV buttons!)
		if showFooter {
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.BorderColor(pal.Border), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					// Left cluster: inline 参数配置 (N), 重启 (process), 卸载 (external)
					if hasOptions {
						expanded := p.plugins.expandedCards[plug.ID]
						chevIcon := "chevron-down"
						if expanded {
							chevIcon = "chevron-up"
						}
						optAttrs := []style.Attr{
							style.Height(28), style.Padding(0, 9), style.Gap(5),
							style.Align(style.Center), style.Radius(7),
							style.Cursor(style.CursorPointer), style.NoShrink(true),
						}
						if expanded {
							optAttrs = append(optAttrs,
								style.Background(st.inputBg),
								style.BorderWidth(1),
								style.BorderColor(pal.Border),
								style.TextColor(pal.Ink),
							)
						} else {
							optAttrs = append(optAttrs,
								style.BorderWidth(1),
								style.BorderColor(style.Transparent),
								style.TextColor(pal.Muted),
								style.Hover(
									style.Background(st.inputBg),
									style.BorderWidth(1),
									style.BorderColor(pal.Border),
									style.TextColor(pal.Ink),
								),
							)
						}
						optBtn := ui.ButtonBase().Key("plug-opts-toggle-" + plug.ID).
							Style(optAttrs...).
							Label("参数配置 " + plug.ID)
						optBtn.Children(func() {
							if svg := theme.Icon("sliders"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(12.5), style.NoShrink(true))
							}
							ui.Textf("参数配置 (%d)", len(meta.ConfigOptions)).Style(style.FontSize(12), style.FontWeight(550), style.NoWrap(true))
							if ch := theme.Icon(chevIcon); ch != nil {
								ui.Icon(ch).Style(style.FontSize(12.5), style.NoShrink(true))
							}
						})
						optBtn.OnClick(func() {
							if p.plugins.expandedCards == nil {
								p.plugins.expandedCards = map[string]bool{}
							}
							p.plugins.expandedCards[plug.ID] = !expanded
							p.bumpUI()
						})
					}
					if canRestart {
						braunAccessButton(pal, "plug-restart-"+plug.ID, btnSoft, "refresh", "重启", "重启插件 "+plug.ID, p.client == nil).OnClick(func() {
							p.restartPluginAsync(plug)
						})
					}
					if isExternal {
						braunAccessButton(pal, "plug-uninstall-"+plug.ID, btnDanger, "trash", "卸载", "卸载插件 "+plug.ID, p.client == nil).OnClick(func() {
							p.uninstallPluginAsync(plug)
							p.bumpUI()
						})
					}

					ui.Box().Style(style.Grow(1))

					// Right cluster: settingsAction link, floating Config Drawer button, routeAction / page button
					if hasSettingsLink {
						linkBtn := ui.ButtonBase().Key("plug-settings-link-"+plug.ID).
							Style(
								style.Height(28), style.Padding(0, 8), style.Gap(4),
								style.Align(style.Center), style.Radius(7),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
								style.TextColor(pal.Muted),
								style.Hover(style.Background(st.inputBg), style.TextColor(st.orangeBar)),
							).
							Label(meta.SettingsAction.Label)
						linkBtn.Children(func() {
							ui.Text(meta.SettingsAction.Label).Style(style.FontSize(12), style.FontWeight(550), style.NoWrap(true))
							if ch := theme.Icon("chevron-right"); ch != nil {
								ui.Icon(ch).Style(style.FontSize(12.5), style.NoShrink(true))
							}
						})
						linkBtn.OnClick(func() {
							p.openPluginSettingsAction(meta.SettingsAction.Tab, standalone)
							p.bumpUI()
						})
					}

					if hasDrawer {
						cfgLabel := pluginSettingsButtonLabel(plug)
						braunAccessButton(pal, "plug-cfg-"+plug.ID, btnSecondary, "sliders", cfgLabel, "配置插件 "+plug.ID, false).OnClick(func() {
							p.openPluginConfigDrawer(plug)
							p.bumpUI()
						})
					}

					if isAgentEngine {
						braunAccessButton(pal, "plug-agent-tc-"+plug.ID, btnSecondary, "sliders", "安装 / 路径检测", "管理 Agent 运行时 "+plug.ID, false).OnClick(func() {
							p.plugins.category = PluginCatRuntime
							p.loadToolchainAsync(p.plugins.tc.envID, false)
							p.bumpUI()
						})
					}

					if hasPageBtn {
						openLabel := pluginRouteActionLabel(plug)
						braunAccessButton(pal, "plug-open-"+plug.ID, btnPrimary, "external-link", openLabel, "打开页面 "+plug.ID, false).OnClick(func() {
							p.openPluginPage(plug)
						})
					}
				})
		}

		// Expanded inline options form right inside the card (1:1 SystemPluginCard)
		if hasOptions && p.plugins.expandedCards[plug.ID] {
			p.renderInlinePluginOptions(pal, st, plug.ID, meta.ConfigOptions)
		}
	})
}

func (p *Page) renderInlinePluginOptions(pal theme.Palette, st settingsTokens, plugID string, opts []pluginInlineOption) {
	cfgMap := p.plugins.pluginSettings.Configs[plugID]
	readVal := func(opt pluginInlineOption) any {
		if cfgMap != nil {
			if v, ok := cfgMap[opt.Key]; ok && v != nil {
				return v
			}
		}
		return opt.DefaultValue
	}

	panel := ui.Column().
		Key("plug-inline-opts-"+plugID).
		Style(
			style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Radius(9),
			style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border),
			style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
		)
	panel.Children(func() {
		for _, opt := range opts {
			opt := opt
			curVal := readVal(opt)
			switch opt.Type {
			case "boolean":
				checked := parseAnyBool(curVal, parseAnyBool(opt.DefaultValue, false))
				ui.Row().Key("plug-opt-bool-"+plugID+"-"+opt.Key).Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(opt.Label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink))
						if opt.Description != "" {
							ui.Text(opt.Description).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(pal.Muted))
						}
					})
					braunSwitch(pal, "plug-opt-sw-"+plugID+"-"+opt.Key, "切换 "+opt.Label, checked, false, func() {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, !checked)
						p.bumpUI()
					})
				})

			case "select":
				curStr := formatAnyValue(curVal)
				ui.Column().Key("plug-opt-sel-"+plugID+"-"+opt.Key).Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					ui.Text(opt.Label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink))
					if opt.Description != "" {
						ui.Text(opt.Description).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(pal.Muted))
					}
					segOpts := make([]segOption, 0, len(opt.Options))
					for _, o := range opt.Options {
						segOpts = append(segOpts, segOption{Value: o.Value, Label: o.Label})
					}
					braunSegmented(pal, "plug-opt-seg-"+plugID+"-"+opt.Key, segOpts, curStr, func(next string) {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, next)
						p.bumpUI()
					})
				})

			case "number":
				fallback := parseAnyFloat(opt.DefaultValue, opt.Min)
				curNum := parseAnyFloat(curVal, fallback)
				step := opt.Step
				if step <= 0 {
					step = 1
				}
				draftPtr := p.inlineDraftPtr(plugID, opt.Key, formatNumberFloat(curNum))
				ui.Column().Key("plug-opt-num-"+plugID+"-"+opt.Key).Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text(opt.Label).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
						if opt.Max > opt.Min {
							braunPill(st.keyBg, pal.Subtle, pal.Border, nil, fmt.Sprintf("%s–%s", formatNumberFloat(opt.Min), formatNumberFloat(opt.Max)))
						}
					})
					if opt.Description != "" {
						ui.Text(opt.Description).Style(style.FontSize(11), style.LineHeight(1.4), style.TextColor(pal.Muted))
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						braunAccessButton(pal, "plug-opt-dec-"+plugID+"-"+opt.Key, btnSecondary, "", "−", "减少 "+opt.Label, false).OnClick(func() {
							next := math.Max(opt.Min, curNum-step)
							*draftPtr = formatNumberFloat(next)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(next)))
							p.bumpUI()
						})
						well := ui.Row().
							Style(style.Width(84), style.Height(30), style.Padding(0, 8), style.Align(style.Center), style.Radius(7), style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
						well.Children(func() {
							numSig := ui.NewSignal(*draftPtr)
							ti := ui.TextInputBase(numSig).OnChange(func() {
								*draftPtr = numSig.Peek()
								p.bumpInput()
							})
							ti.Key("plug-opt-in-"+plugID+"-"+opt.Key).
								Style(style.Grow(1), style.MinWidth(0), style.Font("monospace"), style.FontSize(12), style.TextColor(pal.Ink)).
								Label(opt.Label)
						})
						braunAccessButton(pal, "plug-opt-inc-"+plugID+"-"+opt.Key, btnSecondary, "", "+", "增加 "+opt.Label, false).OnClick(func() {
							next := curNum + step
							if opt.Max > opt.Min && next > opt.Max {
								next = opt.Max
							}
							*draftPtr = formatNumberFloat(next)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(next)))
							p.bumpUI()
						})
						braunAccessButton(pal, "plug-opt-apply-"+plugID+"-"+opt.Key, btnPrimary, "check", "应用", "应用 "+opt.Label, false).OnClick(func() {
							parsed := parseAnyFloat(*draftPtr, curNum)
							if parsed < opt.Min {
								parsed = opt.Min
							}
							if opt.Max > opt.Min && parsed > opt.Max {
								parsed = opt.Max
							}
							*draftPtr = formatNumberFloat(parsed)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(parsed)))
							p.bumpUI()
						})
					})
				})

			default:
				draftPtr := p.inlineDraftPtr(plugID, opt.Key, formatAnyValue(curVal))
				ui.Row().Key("plug-opt-str-"+plugID+"-"+opt.Key).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End)).Children(func() {
					braunFieldInput(pal, "plug-opt-strin-"+plugID+"-"+opt.Key, opt.Label, "", draftPtr, false)
					braunAccessButton(pal, "plug-opt-strapply-"+plugID+"-"+opt.Key, btnPrimary, "check", "应用", "应用 "+opt.Label, false).OnClick(func() {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, *draftPtr)
						p.bumpUI()
					})
				})
			}
		}
	})
}

// renderPluginConfigDrawerOverlay renders the viewport-anchored floating right-side
// slide-over Config Drawer ABOVE the Settings scroll container so clicking "配置" on
// ANY plugin card at ANY scroll depth opens directly in front of the user.
func (p *Page) renderPluginConfigDrawerOverlay(pal theme.Palette, st settingsTokens) {
	c := ui.Current()
	plug := p.plugins.drawerPlugin
	var winW float32
	if c != nil {
		winW = c.Size().Get().Width
	}
	drawerW := float32(468)
	if winW > 0 && winW-32 < drawerW {
		drawerW = winW - 32
	}

	isSchema := p.drawerHasSchema()
	isCustomUI := !isSchema && plug.Settings != nil && strings.EqualFold(strings.TrimSpace(plug.Settings.Mode), "custom_ui")
	isExternal := strings.EqualFold(strings.TrimSpace(plug.Source), "external")
	hasTestEndpoint := plug.Settings != nil && strings.TrimSpace(plug.Settings.TestEndpoint) != ""
	canSave := isSchema || isExternal || len(p.plugins.drawerEntries) > 0

	sourceLabel := "官方扩展"
	sourceBg, sourceFg := st.inputBg, pal.Muted
	if isExternal {
		sourceLabel = "第三方"
		sourceBg, sourceFg = pal.VioletSoft, pal.Violet
	} else if strings.EqualFold(plug.Source, "builtin") {
		sourceLabel = "内置扩展"
		sourceBg, sourceFg = pal.OrangeSoft, st.orangeBar
	}

	ui.Overlay(func() {
		backdrop := ui.Row().Key("plugin-config-drawer-backdrop").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.End), style.Background(pal.OverlayBackdrop))
		backdrop.Children(func() {
			panel := ui.Column().Key("plugin-config-drawer-panel").
				Style(style.Width(drawerW), style.Height(style.Fill), style.Background(st.paperBg), style.BorderColor(pal.BorderStrong), style.Shadow(style.BoxShadow{X: -12, Y: 0, Blur: 36, Spread: -4, Color: style.RGBA(0, 0, 0, 0.30)}), style.Overflow(style.Clip), style.BorderWidth(0, 0, 0, 1))

			panel.Children(func() {
				// Sticky Header
				ui.Row().
					Key("plugin-config-drawer-header").
					Style(style.Width(style.Fill), style.Padding(14, 18), style.Gap(10), style.Align(style.Center), style.Background(st.railBg), style.BorderColor(st.rim), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Box().
							Style(style.Width(32), style.Height(32), style.Radius(8), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
							Children(func() {
								if stem := pluginSkeuoIconStem(plug); stem != "" {
									if bmp := theme.UIIconBitmap(stem); bmp != nil {
										ui.Image(bmp).Fit(ui.Contain).Style(style.Width(20), style.Height(20))
										return
									}
								}
								if svg := theme.Icon(pluginDisplayIcon(plug)); svg != nil {
									ui.Icon(svg).Style(style.FontSize(15), style.TextColor(st.orangeBar))
								}
							})

						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
								ui.Text(pluginSettingsDrawerTitle(plug)).
									Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
								braunPill(sourceBg, sourceFg, pal.Border, nil, sourceLabel)
								if plug.Version != "" {
									braunPill(st.keyBg, pal.Subtle, pal.Border, nil, "v"+strings.TrimPrefix(plug.Version, "v"))
								}
							})
							ui.Text(plug.ID).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
						})

						closeBtn := ui.ButtonBase().Key("plugin-config-drawer-close-x").
							Style(
								style.Width(28), style.Height(28), style.Radius(7),
								style.Align(style.Center), style.Justify(style.Center),
								style.Cursor(style.CursorPointer), style.NoShrink(true),
								style.TextColor(pal.Muted),
								style.Hover(
									style.Background(st.keyBg),
									style.BorderWidth(1),
									style.BorderColor(st.keyBorder),
									style.TextColor(pal.Ink),
								),
							).
							Label("关闭插件配置抽屉").
							Tooltip("关闭 (Esc)")
						closeBtn.Children(func() {
							if svg := theme.Icon("x"); svg != nil {
								ui.Icon(svg).Style(style.FontSize(14))
							}
						})
						closeBtn.OnClick(func() {
							p.closePluginConfigDrawer()
							p.bumpUI()
						})
					})

				// Independent Scrollable Body
				ui.ScrollView().Key("plugin-config-drawer-scroll").
					Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
					Children(func() {
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(16, 18, 24, 18), style.Gap(14)).
							Children(func() {
								if p.plugins.drawerLoading {
									ui.Row().Style(style.Width(style.Fill), style.Padding(14, 0), style.Gap(8), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
										theme.LiveSpinner(pal, 15)
										ui.Text("正在加载配置…").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
									})
								}

								if p.plugins.drawerErr != "" {
									braunBanner(pal, "plug-drawer-err", "error", p.plugins.drawerErr)
								}
								if p.plugins.drawerTestMsg != "" {
									kind := "error"
									if p.plugins.drawerTestOK {
										kind = "success"
									}
									braunBanner(pal, "plug-drawer-test-res", kind, p.plugins.drawerTestMsg)
									if !p.plugins.drawerTestOK && (strings.Contains(p.plugins.drawerTestMsg, "本地运行时与工具链") || strings.Contains(strings.ToLower(p.plugins.drawerTestMsg), "uvx")) {
										ui.Row().Style(style.Width(style.Fill), style.Justify(style.Start)).Children(func() {
											braunButton(pal, "plug-drawer-goto-runtime", btnAccent, "download", "前往安装 uv / 本地运行时", false).OnClick(func() {
												p.closePluginConfigDrawer()
												p.OpenPluginsToolchain("local")
												p.bumpUI()
											})
										})
									}
								}

								if plug.Contributes != nil && len(plug.Contributes.MCPServers) > 0 {
									ui.Column().
										Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(6), style.Radius(9), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
										Children(func() {
											ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
												ui.Text("托管 MCP 服务").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
												for _, ms := range plug.Contributes.MCPServers {
													braunPill(pal.OrangeSoft, st.orangeBar, pal.Border, nil, "/mcp/"+firstNonEmpty(ms.Slug, "server"))
												}
											})
											ui.Text("启用插件并保存配置后，星序将自动注册 MCP 网关路由并同步到已安装的 Agent；停用或卸载后自动清理。").
												Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
										})
								}

								if len(plug.Permissions) > 0 {
									ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
										ui.Text("声明权限").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
										ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(5)).Children(func() {
											for _, perm := range plug.Permissions {
												braunPill(st.inputBg, pal.Ink, pal.Border, nil, perm)
											}
										})
									})
								}

								switch {
								case isSchema:
									p.renderDrawerSchemaForm(pal, st)
								case isCustomUI:
									p.renderDrawerCustomUIBody(pal, st, plug)
								default:
									p.renderDrawerExternalKVBody(pal, st)
								}
							})
					})

				// Sticky Footer
				ui.Row().
					Key("plugin-config-drawer-footer").
					Style(style.Width(style.Fill), style.Padding(12, 18), style.Gap(8), style.Align(style.Center), style.Background(st.railBg), style.BorderColor(st.rim), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						if hasTestEndpoint {
							testLbl := "测试连接"
							if p.plugins.drawerTesting {
								testLbl = "测试中…"
							}
							braunButton(pal, "plug-drawer-test", btnSoft, "activity", testLbl, p.plugins.drawerTesting).OnClick(func() {
								p.testPluginDrawerConfigAsync()
								p.bumpUI()
							})
						}
						if strings.EqualFold(plug.BackendType, "process") && p.client != nil {
							braunButton(pal, "plug-drawer-restart", btnSecondary, "refresh", "重启进程", false).OnClick(func() {
								p.restartPluginAsync(plug)
							})
						}
						if isExternal && p.client != nil {
							braunButton(pal, "plug-drawer-uninstall", btnDanger, "trash", "卸载", false).OnClick(func() {
								p.uninstallPluginAsync(plug)
								p.bumpUI()
							})
						}
						ui.Box().Style(style.Grow(1))
						braunButton(pal, "plug-drawer-cancel", btnSecondary, "", "取消", false).OnClick(func() {
							p.closePluginConfigDrawer()
							p.bumpUI()
						})
						if canSave {
							saveLbl := "保存配置"
							if p.plugins.drawerSaving {
								saveLbl = "保存中…"
							}
							braunButton(pal, "plug-drawer-save", btnPrimary, "check", saveLbl, p.plugins.drawerSaving).OnClick(func() {
								p.savePluginDrawerConfigAsync()
								p.bumpUI()
							})
						}
					})
			})

			closeFn := func() {
				p.closePluginConfigDrawer()
				p.bumpUI()
			}
			panel.OverlayShortcut(0, ui.KeyEscape, closeFn).OnPressOutside(closeFn)
		})
	})
}

func (p *Page) renderDrawerSchemaForm(pal theme.Palette, st settingsTokens) {
	if len(p.plugins.drawerSchemaFields) == 0 {
		ui.Text("该扩展暂无可配置的表单字段。").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
		return
	}

	for i := range p.plugins.drawerSchemaFields {
		fs := &p.plugins.drawerSchemaFields[i]
		f := fs.Field
		fieldType := strings.ToLower(strings.TrimSpace(f.Type))

		switch fieldType {
		case "boolean":
			ui.Row().
				Key("plug-sch-bool-"+f.Key).
				Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(12), style.Align(style.Center), style.Radius(9), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(firstNonEmpty(f.Label, f.Key)).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Ink))
						if f.Description != "" {
							ui.Text(f.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
						}
					})
					braunSwitch(pal, "plug-sch-sw-"+f.Key, "切换 "+firstNonEmpty(f.Label, f.Key), fs.BoolVal, false, func() {
						fs.BoolVal = !fs.BoolVal
						p.bumpUI()
					})
				})

		case "select":
			ui.Column().Key("plug-sch-sel-"+f.Key).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				renderSchemaFieldLabelRow(pal, st, f, false, "")
				if f.Description != "" {
					ui.Text(f.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
				}
				if useCompactSegmentedSelect(f.Options) {
					segOpts := make([]segOption, 0, len(f.Options))
					for _, o := range f.Options {
						segOpts = append(segOpts, segOption{Value: o.Value, Label: o.Label})
					}
					braunSegmentedFullWidth(pal, "plug-sch-seg-"+f.Key, segOpts, fs.TextVal, func(next string) {
						fs.TextVal = next
						p.bumpUI()
					})
				} else {
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						for optIdx, opt := range f.Options {
							opt := opt
							active := opt.Value == fs.TextVal
							optAttrs := []style.Attr{
								style.Width(style.Fill), style.Padding(8, 11), style.Gap(9),
								style.Align(style.Center), style.Radius(8), style.Cursor(style.CursorPointer),
							}
							if active {
								optAttrs = append(optAttrs,
									style.Background(st.keyBg),
									style.BorderWidth(1),
									style.BorderColor(st.orangeBar),
									style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow}),
									style.TextColor(pal.Ink),
								)
							} else {
								optAttrs = append(optAttrs,
									style.Background(st.inputBg),
									style.BorderWidth(1),
									style.BorderColor(pal.Border),
									style.TextColor(pal.Muted),
									style.Hover(
										style.Background(st.railHover),
										style.BorderWidth(1),
										style.BorderColor(pal.BorderStrong),
										style.TextColor(pal.Ink),
									),
								)
							}
							btn := ui.ButtonBase().Key(fmt.Sprintf("plug-sch-opt-%s-%d", f.Key, optIdx)).
								Style(optAttrs...).
								Label(opt.Label)
							btn.Children(func() {
								dotBorder := pal.BorderStrong
								if active {
									dotBorder = st.orangeBar
								}
								ui.Box().
									Style(style.Width(14), style.Height(14), style.Radius(7), style.BorderWidth(1.5), style.BorderColor(dotBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
									Children(func() {
										if active {
											ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(st.orangeBar))
										}
									})
								txtAttrs := []style.Attr{style.FontSize(12.5), style.LineHeight(1.4), style.Grow(1), style.MinWidth(0)}
								if active {
									txtAttrs = append(txtAttrs, style.FontWeight(600))
								}
								ui.Text(opt.Label).Style(txtAttrs...)
							})
							btn.OnClick(func() {
								fs.TextVal = opt.Value
								p.bumpUI()
							})
						}
					})
				}
			})

		case "number":
			ui.Column().Key("plug-sch-num-"+f.Key).Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				rangeHint := ""
				if f.Min != nil && f.Max != nil {
					rangeHint = fmt.Sprintf("%s – %s", formatNumberFloat(*f.Min), formatNumberFloat(*f.Max))
				} else if f.Min != nil {
					rangeHint = fmt.Sprintf("≥ %s", formatNumberFloat(*f.Min))
				} else if f.Max != nil {
					rangeHint = fmt.Sprintf("≤ %s", formatNumberFloat(*f.Max))
				}
				renderSchemaFieldLabelRow(pal, st, f, false, rangeHint)
				if f.Description != "" {
					ui.Text(f.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
				}
				step := 1.0
				if f.Step != nil && *f.Step > 0 {
					step = *f.Step
				}
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
					braunAccessButton(pal, "plug-sch-dec-"+f.Key, btnSecondary, "", "−", "减少 "+firstNonEmpty(f.Label, f.Key), false).OnClick(func() {
						cur := parseAnyFloat(fs.TextVal, 0) - step
						if f.Min != nil && cur < *f.Min {
							cur = *f.Min
						}
						fs.TextVal = formatNumberFloat(cur)
						p.bumpUI()
					})
					well := ui.Row().
						Style(
							style.Grow(1), style.MinWidth(80), style.Height(32), style.Padding(0, 10), style.Align(style.Center),
							style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
							style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
						)
					well.Children(func() {
						numSig := ui.NewSignal(fs.TextVal)
						ti := ui.TextInputBase(numSig).
							Placeholder(firstNonEmpty(f.Placeholder, "输入数值")).
							OnChange(func() {
								fs.TextVal = numSig.Peek()
								p.bumpInput()
							})
						ti.Key("plug-sch-numin-"+f.Key).
							Style(style.Grow(1), style.MinWidth(0), style.Font("monospace"), style.FontSize(12.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
							Label(firstNonEmpty(f.Label, f.Key))
					})
					braunAccessButton(pal, "plug-sch-inc-"+f.Key, btnSecondary, "", "+", "增加 "+firstNonEmpty(f.Label, f.Key), false).OnClick(func() {
						cur := parseAnyFloat(fs.TextVal, 0) + step
						if f.Max != nil && cur > *f.Max {
							cur = *f.Max
						}
						fs.TextVal = formatNumberFloat(cur)
						p.bumpUI()
					})
				})
			})

		case "secret":
			masked := strings.TrimSpace(p.plugins.drawerSecrets[f.Key])
			isSet := p.plugins.drawerSecretsSet[f.Key] || masked != ""
			placeholder := firstNonEmpty(f.Placeholder, "请输入"+firstNonEmpty(f.Label, f.Key))
			if isSet {
				placeholder = "留空保持不变"
			}
			badgeText := ""
			if isSet {
				if masked != "" {
					badgeText = "已配置: " + masked
				} else {
					badgeText = "已配置"
				}
			}
			ui.Column().Key("plug-sch-sec-"+f.Key).Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				renderSchemaFieldLabelRow(pal, st, f, isSet, badgeText)
				if f.Description != "" {
					ui.Text(f.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
				}
				well := ui.Row().
					Style(
						style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Gap(6), style.Align(style.Center),
						style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
					)
				well.Children(func() {
					if svg := theme.Icon("lock"); svg != nil {
						ui.Icon(svg).Style(style.FontSize(12.5), style.TextColor(pal.Subtle), style.NoShrink(true))
					}
					secSig := ui.NewSignal(fs.SecretDraft)
					ti := ui.TextInputBase(secSig).
						Password(true).
						Placeholder(placeholder).
						OnChange(func() {
							fs.SecretDraft = secSig.Peek()
							p.bumpInput()
						})
					ti.Key("plug-sch-secin-"+f.Key).
						Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
						Label(firstNonEmpty(f.Label, f.Key))
				})
			})

		default: // string
			ui.Column().Key("plug-sch-str-"+f.Key).Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				renderSchemaFieldLabelRow(pal, st, f, false, "")
				if f.Description != "" {
					ui.Text(f.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(pal.Muted))
				}
				well := ui.Row().
					Style(
						style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Align(style.Center),
						style.Radius(8), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong),
						style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.wellShadow, Inset: true}),
					)
				well.Children(func() {
					strSig := ui.NewSignal(fs.TextVal)
					ti := ui.TextInputBase(strSig).
						Placeholder(firstNonEmpty(f.Placeholder, "请输入"+firstNonEmpty(f.Label, f.Key))).
						OnChange(func() {
							fs.TextVal = strSig.Peek()
							p.bumpInput()
						})
					ti.Key("plug-sch-strin-"+f.Key).
						Style(style.Grow(1), style.MinWidth(0), style.FontSize(12.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
						Label(firstNonEmpty(f.Label, f.Key))
				})
			})
		}
	}
}

func useCompactSegmentedSelect(opts []api.PluginSettingOption) bool {
	if len(opts) == 0 || len(opts) > 3 {
		return false
	}
	for _, o := range opts {
		if utf8.RuneCountInString(o.Label) > 10 {
			return false
		}
	}
	return true
}

func renderSchemaFieldLabelRow(pal theme.Palette, st settingsTokens, f api.PluginSettingField, isSecretSet bool, rightBadge string) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(3), style.Align(style.Center)).Children(func() {
			ui.Text(firstNonEmpty(f.Label, f.Key)).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink))
			if f.Required && !(strings.EqualFold(f.Type, "secret") && isSecretSet) {
				ui.Text("*").Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(st.dangerFg))
			}
		})
		if rightBadge != "" {
			if isSecretSet {
				dot := st.okFg
				braunPill(st.okBg, st.okFg, st.okBorder, &dot, rightBadge)
			} else {
				braunPill(st.inputBg, pal.Subtle, pal.Border, nil, rightBadge)
			}
		}
	})
}

func (p *Page) renderDrawerCustomUIBody(pal theme.Palette, st settingsTokens, plug api.PluginSummary) {
	hasTarget := hasPluginPage(plug) || (plug.Settings != nil && strings.TrimSpace(plug.Settings.UIEntry) != "" && strings.TrimSpace(plug.UIBaseURL) != "")
	braunCard(pal, "plug-drawer-custom-notice", "专用交互配置界面",
		"该扩展提供专属交互配置与状态诊断工作台；可直接打开专属界面完成授权、配对或实例管理。",
		nil,
		func() {
			if hasTarget {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.Start)).Children(func() {
					braunButton(pal, "plug-drawer-open-custom-ui", btnAccent, "external-link", "打开插件配置界面", !plug.Enabled).OnClick(func() {
						p.closePluginConfigDrawer()
						if hasPluginPage(plug) {
							p.openPluginPage(plug)
						} else if plug.Settings != nil && plug.UIBaseURL != "" && plug.Settings.UIEntry != "" {
							targetURL := strings.TrimRight(plug.UIBaseURL, "/") + "/" + strings.TrimLeft(plug.Settings.UIEntry, "/")
							if p.cb.OnOpenPluginPage != nil {
								p.cb.OnOpenPluginPage(plug.ID, "settings", pluginSettingsDrawerTitle(plug), targetURL)
							} else if p.store != nil {
								p.store.OpenPluginPage(plug.ID, "settings", pluginSettingsDrawerTitle(plug), targetURL)
							}
						}
						p.bumpUI()
					})
				})
			}
		},
	)

	if len(p.plugins.drawerEntries) > 0 {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("已保存扩展配置项").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Muted))
			for i := range p.plugins.drawerEntries {
				entry := &p.plugins.drawerEntries[i]
				ui.Row().Key(fmt.Sprintf("plug-custom-cfg-row-%d", i)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text(entry.Key).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Width(136), style.SingleLine(true), style.Ellipsis("…"))
					braunFieldInput(pal, fmt.Sprintf("plug-custom-cfg-val-%d", i), "", "配置值", &entry.Value, false)
				})
			}
		})
	}

	p.renderDrawerMaskedSecrets(pal, st)
}

func (p *Page) renderDrawerExternalKVBody(pal theme.Palette, st settingsTokens) {
	ui.Text("该第三方扩展未声明结构化配置 Schema，可在此编辑键值配置项。").Style(style.FontSize(12), style.LineHeight(1.5), style.TextColor(pal.Muted))

	if len(p.plugins.drawerEntries) == 0 {
		braunBanner(pal, "plug-kv-empty", "info", "暂无已保存的键值项，可在下方新增配置键。")
	} else {
		for i := range p.plugins.drawerEntries {
			entry := &p.plugins.drawerEntries[i]
			ui.Row().Key(fmt.Sprintf("plug-cfg-row-%d", i)).Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(entry.Key).Style(style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.Width(136), style.SingleLine(true), style.Ellipsis("…"))
				braunFieldInput(pal, fmt.Sprintf("plug-cfg-val-%d", i), "", "配置值", &entry.Value, false)
			})
		}
	}

	ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8), style.Align(style.End)).Children(func() {
		braunFieldInput(pal, "plug-cfg-new-key", "新增配置键", "port / mode / endpoint", &p.plugins.drawerNewKey, false, p.bumpInput)
		braunFieldInput(pal, "plug-cfg-new-val", "配置值", "value", &p.plugins.drawerNewVal, false)
		braunButton(pal, "plug-cfg-add-kv", btnSecondary, "plus", "添加项", p.bindInputDisabled(func() bool {
			return strings.TrimSpace(p.plugins.drawerNewKey) == ""
		})).OnClick(func() {
			if strings.TrimSpace(p.plugins.drawerNewKey) == "" {
				return
			}
			p.plugins.drawerEntries = append(p.plugins.drawerEntries, pluginConfigEntry{
				Key:   strings.TrimSpace(p.plugins.drawerNewKey),
				Value: strings.TrimSpace(p.plugins.drawerNewVal),
			})
			p.plugins.drawerNewKey = ""
			p.plugins.drawerNewVal = ""
			p.bumpUI()
		})
	})

	p.renderDrawerMaskedSecrets(pal, st)
}

func (p *Page) renderDrawerMaskedSecrets(pal theme.Palette, st settingsTokens) {
	if len(p.plugins.drawerSecrets) == 0 {
		return
	}
	keys := make([]string, 0, len(p.plugins.drawerSecrets))
	for k := range p.plugins.drawerSecrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
		ui.Text("已加密凭据").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
		ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(6)).Children(func() {
			for _, k := range keys {
				dot := st.okFg
				braunPill(st.okBg, st.okFg, st.okBorder, &dot, k+": "+p.plugins.drawerSecrets[k])
			}
		})
	})
}

func (p *Page) renderPluginMarketplaceSection(pal theme.Palette) {
	st := tokensFor(pal)
	installedMap := make(map[string]api.PluginSummary, len(p.plugins.backendExts))
	for _, ext := range p.plugins.backendExts {
		installedMap[ext.ID] = ext
	}
	braunCard(pal, "plugins-marketplace-card", "插件商店", "浏览、安装、升级或卸载官方与社区 Astrorder 扩展（/api/v1/extensions/marketplace）", func() {
		braunButton(pal, "mp-refresh-btn", btnSecondary, "refresh", "刷新商店", p.client == nil).OnClick(func() {
			p.loadPluginsAsync()
			p.bumpUI()
		})
	}, func() {
		if len(p.plugins.marketplace) == 0 {
			ui.Text("当前插件商店列表为空或处于离线模式。").Style(style.FontSize(12.5), style.TextColor(pal.Subtle))
			return
		}
		for i, entry := range p.plugins.marketplace {
			entry := entry
			ext, foundInstalled := installedMap[entry.ID]
			isInstalled := entry.Installed || foundInstalled
			canUninstall := isInstalled && (!foundInstalled || strings.EqualFold(ext.Source, "external")) && (!entry.Official || strings.EqualFold(ext.Source, "external"))
			installing := p.plugins.mpInstallingID == entry.ID
			uninstalling := p.plugins.mpUninstallingID == entry.ID

			ui.Row().
				Key(fmt.Sprintf("mp-item-%d-%s", i, entry.ID)).
				Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Align(style.Center), style.Radius(9), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
							ui.Text(firstNonEmpty(entry.Name, entry.ID)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(pal.Ink))
							braunPill(st.keyBg, pal.Muted, pal.Border, nil, "v"+strings.TrimPrefix(entry.Version, "v"))
							if entry.Official {
								braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "官方认证")
							}
							if isInstalled {
								lbl := "已安装"
								if entry.InstalledVersion != "" {
									lbl += " v" + strings.TrimPrefix(entry.InstalledVersion, "v")
								}
								braunPill(st.okBg, st.okFg, st.okBorder, nil, lbl)
							}
							if entry.UpdateAvailable {
								braunPill(pal.BlueSoft, pal.Blue, pal.Blue, nil, "有更新")
							}
						})
						if entry.Description != "" {
							ui.Text(entry.Description).Style(style.FontSize(12), style.TextColor(pal.Muted))
						}
					})
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						if !isInstalled {
							lbl := "安装"
							if installing {
								lbl = "安装中…"
							}
							braunAccessButton(pal, "mp-install-"+entry.ID, btnPrimary, "download", lbl, "安装扩展 "+firstNonEmpty(entry.Name, entry.ID), p.client == nil || strings.TrimSpace(entry.DownloadURL) == "" || installing).OnClick(func() {
								p.installMarketplacePluginAsync(entry)
							})
						} else {
							if entry.UpdateAvailable && strings.TrimSpace(entry.DownloadURL) != "" {
								lbl := "升级"
								if installing {
									lbl = "升级中…"
								}
								braunAccessButton(pal, "mp-upgrade-"+entry.ID, btnAccent, "refresh", lbl, "升级扩展 "+firstNonEmpty(entry.Name, entry.ID), p.client == nil || installing).OnClick(func() {
									p.installMarketplacePluginAsync(entry)
								})
							}
							if canUninstall {
								lbl := "卸载"
								if uninstalling {
									lbl = "卸载中…"
								}
								braunAccessButton(pal, "mp-uninstall-"+entry.ID, btnDanger, "trash", lbl, "卸载扩展 "+firstNonEmpty(entry.Name, entry.ID), p.client == nil || uninstalling).OnClick(func() {
									p.uninstallPluginAsync(api.PluginSummary{
										ID:     entry.ID,
										Name:   firstNonEmpty(entry.Name, entry.ID),
										Source: "external",
									})
									p.bumpUI()
								})
							}
						}
					})
				})
		}
	})
}
