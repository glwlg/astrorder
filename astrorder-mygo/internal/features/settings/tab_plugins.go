package settings

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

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
	category         string // all | enabled | workspace | viewer | external
	backendExts      []api.PluginSummary
	pluginSettings   api.PluginSettingsView
	marketplace      []api.MarketplacePluginEntry
	showMarketplace  bool
	installPathOpen  bool
	installPathInput string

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
		category: PluginCatAll,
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

func (p *Page) loadPluginsAsync(svc ui.Services) {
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
		if extErr == nil || psErr == nil {
			p.inbox.extensions = exts
			p.inbox.pluginSettings = ps
			p.inbox.hasPlugins = true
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
		svc.Invalidate()
	}()
}

func (p *Page) drainPluginsLocked() {
	if p.inbox.hasPlugins {
		p.inbox.hasPlugins = false
		p.plugins.backendExts = append([]api.PluginSummary(nil), p.inbox.extensions...)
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

func (p *Page) requestTogglePlugin(plug api.PluginSummary, nextEnabled bool, svc ui.Services) {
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
	p.togglePluginAsync(plug, nextEnabled, nil, svc)
}

func (p *Page) togglePluginAsync(plug api.PluginSummary, nextEnabled bool, grantPerms []string, svc ui.Services) {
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

	// Built-in plugins (Agent engines, system/voice capabilities, sidecar viewers)
	// persist directly via PUT /api/v1/plugins/settings without hitting extension host runtime.
	if strings.EqualFold(strings.TrimSpace(plug.Source), "builtin") {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if _, pErr := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Enabled: map[string]bool{plug.ID: nextEnabled},
			}); pErr != nil {
				p.setTabStatus(state.SettingsTabPlugins, "切换插件状态失败："+pErr.Error(), "")
				svc.Invalidate()
				return
			}
			msg := fmt.Sprintf("插件「%s」已%s", firstNonEmpty(plug.Name, plug.ID), map[bool]string{true: "启用", false: "停用"}[nextEnabled])
			if isAgentEnginePluginID(plug.ID) && !nextEnabled {
				msg = fmt.Sprintf("已停用 %s，历史会话仍可只读查看", firstNonEmpty(plug.Name, plug.ID))
			}
			p.setTabStatus(state.SettingsTabPlugins, "", msg)
			svc.Invalidate()
		}()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		res, err := p.client.SetExtensionEnabled(ctx, plug.ID, nextEnabled, grantPerms)
		if err == nil && res.RequiresPermissionGrant {
			if p.store != nil {
				p.store.SetPluginEnabled(plug.ID, false)
			}
			p.mu.Lock()
			p.inbox.pendingPermPlugin = plug.ID
			p.inbox.pendingPerms = res.PendingPermissions
			p.inbox.pendingPermDetail = firstNonEmpty(res.Detail, "该插件需要授予额外运行权限后才能启用")
			p.mu.Unlock()
			svc.Invalidate()
			return
		}
		if err != nil {
			if _, pErr := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Enabled: map[string]bool{plug.ID: nextEnabled},
			}); pErr != nil {
				p.setTabStatus(state.SettingsTabPlugins, "切换插件状态失败："+pErr.Error(), "")
				svc.Invalidate()
				return
			}
		} else {
			_, _ = p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Enabled: map[string]bool{plug.ID: nextEnabled},
			})
		}

		p.setTabStatus(state.SettingsTabPlugins, "", fmt.Sprintf("插件「%s」已%s", plug.Name, map[bool]string{true: "启用", false: "停用"}[nextEnabled]))
		svc.Invalidate()
	}()
}

func (p *Page) restartPluginAsync(plug api.PluginSummary, svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) uninstallPluginAsync(plug api.PluginSummary, svc ui.Services) {
	if p.client == nil {
		return
	}
	if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == plug.ID {
		p.closePluginConfigDrawer()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if err := p.client.UninstallExtension(ctx, plug.ID); err != nil {
			p.setTabStatus(state.SettingsTabPlugins, "卸载插件失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "已卸载扩展："+firstNonEmpty(plug.Name, plug.ID))
			p.loadPluginsAsync(svc)
		}
		svc.Invalidate()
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

func (p *Page) openPluginSettingsAction(tab string, standalone bool, svc ui.Services) {
	norm := NormalizeTab(tab)
	if standalone && p.store != nil {
		p.store.OpenSettings(norm)
		return
	}
	p.SetTab(norm)
	p.lastStoreSubTab = norm
	p.ensureTabLoaded(norm, svc, false)
}

func (p *Page) openPluginConfigDrawer(plug api.PluginSummary, svc ui.Services) {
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
		svc.Invalidate()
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

func (p *Page) savePluginDrawerConfigAsync(svc ui.Services) {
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
	if p.plugins.pluginSettings.Configs == nil {
		p.plugins.pluginSettings.Configs = map[string]map[string]any{}
	}
	p.plugins.pluginSettings.Configs[plug.ID] = vals

	if p.client == nil {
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
	sentSecrets := make(map[string]string, len(secrets))
	for k, v := range secrets {
		sentSecrets[k] = v
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, extErr := p.client.UpdateExtensionConfig(ctx, plug.ID, vals, sentSecrets)
		var psErr error
		if extErr != nil {
			_, psErr = p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{plug.ID: vals},
			})
		} else {
			_, _ = p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
				Configs: map[string]map[string]any{plug.ID: vals},
			})
		}

		p.mu.Lock()
		p.inbox.pluginCfgSavedID = plug.ID
		if extErr != nil && psErr != nil {
			p.inbox.pluginCfgSaveErr = "保存插件配置失败：" + extErr.Error()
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

		if extErr != nil && psErr != nil {
			p.pushToast("保存插件配置失败："+extErr.Error(), state.ToastError)
		} else {
			p.pushToast(fmt.Sprintf("已保存「%s」配置", firstNonEmpty(plug.Name, plug.ID)), state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) testPluginDrawerConfigAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) saveInlinePluginOptionAsync(plugID, key string, value any, svc ui.Services) {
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
		svc.Invalidate()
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

func (p *Page) renderPluginsTab(c *ui.Context, pal theme.Palette, svc ui.Services, standalone bool) {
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
	settingsPageHeading(c, pal, title, subtitle, busy, func() {
		braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("已启用 %d / %d", enabledTotal, len(all)))
		if braunButton(c, pal, "plugins-reload-btn", btnSecondary, "refresh", "重新扫描", p.client == nil).Clicked() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				items, err := p.client.ReloadExtensions(ctx)
				if err != nil {
					p.setTabStatus(state.SettingsTabPlugins, "重新扫描失败："+err.Error(), "")
				} else {
					p.mu.Lock()
					p.inbox.extensions = items
					p.inbox.hasPlugins = true
					p.inbox.tabNotice[state.SettingsTabPlugins] = fmt.Sprintf("已重新扫描 %d 个扩展", len(items))
					p.mu.Unlock()
					if p.store != nil {
						p.store.SetPluginCatalog(items)
					}
				}
				svc.Invalidate()
			}()
		}
		if braunButton(c, pal, "plugins-install-toggle", btnSecondary, "plus", "本地安装", false).Clicked() {
			p.plugins.installPathOpen = !p.plugins.installPathOpen
		}
		mpLbl := "插件商店"
		if p.plugins.showMarketplace {
			mpLbl = "返回已安装"
		}
		if braunButton(c, pal, "plugins-marketplace-toggle", btnSecondary, "orbit", mpLbl, false).Clicked() {
			p.plugins.showMarketplace = !p.plugins.showMarketplace
		}
		if standalone && p.cb.OnClose != nil {
			if braunButton(c, pal, "plugins-standalone-close", btnSecondary, "x", "关闭", false).Clicked() {
				p.cb.OnClose()
			}
		}
	})

	// Permission grant prompt banner (when backend returned HTTP 409)
	if p.plugins.pendingPermPlugin != "" {
		pid := p.plugins.pendingPermPlugin
		perms := append([]string(nil), p.plugins.pendingPerms...)
		braunCard(c, pal, "plugins-perm-card", "需要授予插件运行权限 · "+pid, p.plugins.pendingPermDetail, func() {
			if braunButton(c, pal, "plugins-perm-cancel", btnSecondary, "x", "取消", false).Clicked() {
				p.plugins.pendingPermPlugin = ""
				p.plugins.pendingPerms = nil
			}
			if braunButton(c, pal, "plugins-perm-grant", btnAccent, "approval-auto", "授权并启用", false).Clicked() {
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
				p.togglePluginAsync(target, true, perms, svc)
			}
		}, func() {
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for _, perm := range perms {
					braunPill(c, st.warnBg, st.warnFg, st.warnBorder, nil, perm)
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
		braunCard(c, pal, "plugins-agent-disable-guard", "确认停用 Agent 引擎 · "+aname, detail, func() {
			if braunButton(c, pal, "plugins-agent-disable-cancel", btnSecondary, "x", "取消", false).Clicked() {
				p.plugins.pendingDisableAgentID = ""
			}
			if relID != "" {
				if braunButton(c, pal, "plugins-agent-disable-with-rel", btnDanger, "x", "停用引擎及「"+relLbl+"」", false).Clicked() {
					p.plugins.pendingDisableAgentID = ""
					p.togglePluginAsync(api.PluginSummary{ID: aid, Name: aname, Source: "builtin"}, false, nil, svc)
					p.togglePluginAsync(api.PluginSummary{ID: relID, Name: relLbl, Source: "official"}, false, nil, svc)
				}
			}
			if braunButton(c, pal, "plugins-agent-disable-confirm", btnDanger, "check", "仍停用引擎", false).Clicked() {
				p.plugins.pendingDisableAgentID = ""
				p.togglePluginAsync(api.PluginSummary{ID: aid, Name: aname, Source: "builtin"}, false, nil, svc)
			}
		}, nil)
	}

	// Toolbar: search + category tabs + summary pill
	ui.Column(c).Key("plugins-toolbar").FillWidth().Gap(10).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			braunFieldInput(c, pal, "plugins-search", "", "搜索插件名称、ID、功能描述…", &p.plugins.search, false)
			braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("共 %d 个插件", len(all)))
		})

		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if next, changed := braunSegmented(c, pal, "plugins-cat-filter", []segOption{
				{Value: PluginCatAll, Label: "全部"},
				{Value: PluginCatEnabled, Label: "已启用"},
				{Value: PluginCatAgent, Label: "Agent 引擎"},
				{Value: PluginCatRuntime, Label: "本地运行时与工具链"},
				{Value: PluginCatWorkspace, Label: "官方工作台"},
				{Value: PluginCatViewer, Label: "可视化预览器"},
				{Value: PluginCatExternal, Label: "第三方"},
			}, p.plugins.category); changed {
				p.plugins.category = next
				p.plugins.showMarketplace = false
				if next == PluginCatRuntime || next == PluginCatAgent {
					p.loadToolchainAsync(p.plugins.tc.envID, false, svc)
				}
			}
		})

		if p.plugins.installPathOpen {
			ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.End).Children(func() {
				braunFieldInput(c, pal, "plugins-install-path", "本地扩展目录路径（包含 plugin.json）", "/path/to/my-plugin", &p.plugins.installPathInput, false)
				if braunButton(c, pal, "plugins-install-submit", btnPrimary, "download", "安装扩展", strings.TrimSpace(p.plugins.installPathInput) == "" || p.client == nil).Clicked() {
					src := strings.TrimSpace(p.plugins.installPathInput)
					p.plugins.installPathInput = ""
					p.plugins.installPathOpen = false
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
						defer cancel()
						item, err := p.client.InstallExtensionFromPath(ctx, src)
						if err != nil {
							p.setTabStatus(state.SettingsTabPlugins, "安装扩展失败："+err.Error(), "")
						} else {
							p.setTabStatus(state.SettingsTabPlugins, "", "已安装扩展："+firstNonEmpty(item.Name, item.ID))
							p.loadPluginsAsync(svc)
						}
						svc.Invalidate()
					}()
				}
			})
		}
	})

	if !standalone && p.SettingsMode() == SettingsModeBasic && p.general.appProfile != "office" {
		stInlineNotice(c, pal, "plugins-basic-notice",
			"在一般配置模式下可随时开关所有工作台功能；切换到高级配置可同时管理环境连接、技能与命令压缩。",
			"切换到高级配置",
			func() { p.SetSettingsMode(SettingsModeAdvanced) },
		)
	}

	// Optional Marketplace catalog section
	if p.plugins.showMarketplace {
		p.renderPluginMarketplaceSection(c, pal)
		return
	}

	// Local Runtimes & Toolchain view (设置 → 功能与插件 → 本地运行时与工具链)
	if p.plugins.category == PluginCatRuntime {
		p.renderPluginsToolchainSection(c, pal, svc)
		return
	}

	// Filtered Plugin Cards (2-column responsive Braun tile grid)
	q := strings.ToLower(strings.TrimSpace(p.plugins.search))
	if isToolchainSearchQuery(q) {
		stInlineNotice(c, pal, "plugins-runtime-search-hint",
			"正在查找本地运行时或 Agent 引擎（如 uv / uvx、Node.js、Git、Codex、Hermes）？",
			"前往本地运行时与工具链",
			func() {
				p.plugins.category = PluginCatRuntime
				p.loadToolchainAsync(p.plugins.tc.envID, false, svc)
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
		braunCard(c, pal, "plugins-empty", "未找到匹配插件", "请调整搜索关键词或切换分类筛选标签。", nil, nil)
		return
	}

	// Filtered Plugin Cards (responsive 2-column equal-height Braun tile grid)
	winW, _ := c.Size()
	twoCol := winW == 0 || winW >= 820
	ui.Column(c).Key("plugins-cards-grid").FillWidth().Gap(12).Children(func() {
		if !twoCol {
			for idx, plug := range filtered {
				plug := plug
				p.renderPluginCard(c, pal, idx, plug, standalone, svc)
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
			align := ui.Stretch
			if p.plugins.expandedCards[left.ID] || (hasRight && p.plugins.expandedCards[right.ID]) {
				align = ui.Start
			}
			ui.Row(c).
				Key(fmt.Sprintf("plugins-row-%d", i/2)).
				FillWidth().
				Gap(12).
				AlignItems(align).
				Children(func() {
					p.renderPluginCard(c, pal, i, left, standalone, svc)
					if hasRight {
						p.renderPluginCard(c, pal, i+1, right, standalone, svc)
					} else {
						ui.Box(c).Grow(1).MinWidth(0)
					}
				})
		}
	})
}

func (p *Page) renderPluginCard(c *ui.Context, pal theme.Palette, idx int, plug api.PluginSummary, standalone bool, svc ui.Services) {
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

	card := ui.Column(c).
		Key(fmt.Sprintf("plugin-card-%d-%s", idx, plug.ID)).
		Grow(1).
		MinWidth(0).
		Padding(14, 16).
		Gap(10).
		Radius(11).
		Background(st.paperBg).
		Border(1, pal.Border)
	card.InsetShadow(0, 1, 0, 0, st.keyHighlight).
		Shadow(0, 1, 2, 0, st.cardShadow)
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
			// Braun icon well: Skeuo WebP bitmap when mapped, crisp SVG fallback
			iconBg := st.inputBg
			iconFg := pal.Muted
			if plug.Enabled {
				iconBg = pal.OrangeSoft
				iconFg = st.orangeBar
			}
			ui.Box(c).
				Size(34, 34).
				Radius(9).
				Background(iconBg).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				Children(func() {
					if isAgentEngine {
						if bmp := theme.AgentBrandBitmap(agentKindFromPluginID(plug.ID), pal.Dark); bmp != nil {
							ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain)
							return
						}
					}
					if stem := pluginSkeuoIconStem(plug); stem != "" {
						if bmp := theme.UIIconBitmap(stem); bmp != nil {
							ui.Image(c, bmp).Size(22, 22).Fit(ui.Contain)
							return
						}
					}
					if svg := theme.Icon(pluginDisplayIcon(plug)); svg != nil {
						ui.Icon(c, svg).FontSize(16).TextColor(iconFg)
					}
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, firstNonEmpty(plug.Name, plug.ID)).FontSize(13.5).FontWeight(650).TextColor(pal.Ink)
					braunPill(c, st.inputBg, pal.Subtle, pal.Border, nil, "v"+strings.TrimPrefix(firstNonEmpty(plug.Version, "1.0.0"), "v"))
				})
				ui.Row(c).Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
					braunPill(c, catBg, catFg, pal.Border, nil, catTag)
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
					braunPill(c, st.keyBg, pal.Muted, pal.Border, &stateDot, statusLbl)
					ui.Text(c, plug.ID).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
				})
			})

			if braunSwitch(c, pal, "plug-sw-"+plug.ID, "开关插件 "+plug.ID, plug.Enabled, false) {
				p.requestTogglePlugin(plug, !plug.Enabled, svc)
			}
		})

		if plug.Description != "" {
			ui.Text(c, plug.Description).FontSize(12).LineHeight(1.5).TextColor(pal.Muted)
		}
		if plug.Contributes != nil && (len(plug.Contributes.MCPServers) > 0 || len(plug.Contributes.AgentSkills) > 0) {
			ui.Row(c).FillWidth().Wrap().Gap(5).AlignItems(ui.Center).Children(func() {
				for _, ms := range plug.Contributes.MCPServers {
					label := "MCP · /mcp/" + firstNonEmpty(ms.Slug, "server")
					braunPill(c, pal.OrangeSoft, st.orangeBar, pal.Border, nil, label)
				}
				if n := len(plug.Contributes.AgentSkills); n > 0 {
					braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("Agent 技能 ×%d", n))
				}
			})
		}
		if plug.RuntimeError != "" {
			braunBanner(c, pal, "plug-err-"+plug.ID, "error", plug.RuntimeError)
		}

		// Pin footer cleanly to card bottom when paired cards stretch to equal row height.
		if showFooter {
			ui.Box(c).Grow(1)
		}

		// Footer actions: ONLY render genuine actions (no blanket KV buttons!)
		if showFooter {
			ui.Row(c).
				FillWidth().
				Padding(10, 0, 0, 0).
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Gap(8).
				AlignItems(ui.Center).
				Wrap().
				Children(func() {
					// Left cluster: inline 参数配置 (N), 重启 (process), 卸载 (external)
					if hasOptions {
						expanded := p.plugins.expandedCards[plug.ID]
						chevIcon := "chevron-down"
						if expanded {
							chevIcon = "chevron-up"
						}
						optBtn := ui.ButtonBase(c.Key("plug-opts-toggle-" + plug.ID)).
							Height(28).
							Padding(0, 9).
							Gap(5).
							AlignItems(ui.Center).
							Radius(7).
							Cursor(ui.CursorPointer).
							Label("参数配置 " + plug.ID).
							Shrink(0)
						fg := pal.Muted
						if expanded || optBtn.Hovered() {
							optBtn.Background(st.inputBg).Border(1, pal.Border)
							fg = pal.Ink
						} else {
							optBtn.Border(1, ui.Transparent)
						}
						optBtn.Children(func() {
							if svg := theme.Icon("sliders"); svg != nil {
								ui.Icon(c, svg).FontSize(12.5).TextColor(fg).Shrink(0)
							}
							ui.Text(c, fmt.Sprintf("参数配置 (%d)", len(meta.ConfigOptions))).FontSize(12).FontWeight(550).TextColor(fg).NoWrap()
							if ch := theme.Icon(chevIcon); ch != nil {
								ui.Icon(c, ch).FontSize(12.5).TextColor(fg).Shrink(0)
							}
						})
						if optBtn.Clicked() {
							if p.plugins.expandedCards == nil {
								p.plugins.expandedCards = map[string]bool{}
							}
							p.plugins.expandedCards[plug.ID] = !expanded
						}
					}
					if canRestart {
						if braunAccessButton(c, pal, "plug-restart-"+plug.ID, btnSoft, "refresh", "重启", "重启插件 "+plug.ID, p.client == nil).Clicked() {
							p.restartPluginAsync(plug, svc)
						}
					}
					if isExternal {
						if braunAccessButton(c, pal, "plug-uninstall-"+plug.ID, btnDanger, "trash", "卸载", "卸载插件 "+plug.ID, p.client == nil).Clicked() {
							p.uninstallPluginAsync(plug, svc)
						}
					}

					ui.Box(c).Grow(1)

					// Right cluster: settingsAction link, floating Config Drawer button, routeAction / page button
					if hasSettingsLink {
						linkBtn := ui.ButtonBase(c.Key("plug-settings-link-" + plug.ID)).
							Height(28).
							Padding(0, 8).
							Gap(4).
							AlignItems(ui.Center).
							Radius(7).
							Cursor(ui.CursorPointer).
							Label(meta.SettingsAction.Label).
							Shrink(0)
						lfg := pal.Muted
						if linkBtn.Hovered() {
							linkBtn.Background(st.inputBg)
							lfg = st.orangeBar
						}
						linkBtn.Children(func() {
							ui.Text(c, meta.SettingsAction.Label).FontSize(12).FontWeight(550).TextColor(lfg).NoWrap()
							if ch := theme.Icon("chevron-right"); ch != nil {
								ui.Icon(c, ch).FontSize(12.5).TextColor(lfg).Shrink(0)
							}
						})
						if linkBtn.Clicked() {
							p.openPluginSettingsAction(meta.SettingsAction.Tab, standalone, svc)
						}
					}

					if hasDrawer {
						cfgLabel := pluginSettingsButtonLabel(plug)
						if braunAccessButton(c, pal, "plug-cfg-"+plug.ID, btnSecondary, "sliders", cfgLabel, "配置插件 "+plug.ID, false).Clicked() {
							p.openPluginConfigDrawer(plug, svc)
						}
					}

					if isAgentEngine {
						if braunAccessButton(c, pal, "plug-agent-tc-"+plug.ID, btnSecondary, "sliders", "安装 / 路径检测", "管理 Agent 运行时 "+plug.ID, false).Clicked() {
							p.plugins.category = PluginCatRuntime
							p.loadToolchainAsync(p.plugins.tc.envID, false, svc)
						}
					}

					if hasPageBtn {
						openLabel := pluginRouteActionLabel(plug)
						if braunAccessButton(c, pal, "plug-open-"+plug.ID, btnPrimary, "external-link", openLabel, "打开页面 "+plug.ID, false).Clicked() {
							p.openPluginPage(plug)
						}
					}
				})
		}

		// Expanded inline options form right inside the card (1:1 SystemPluginCard)
		if hasOptions && p.plugins.expandedCards[plug.ID] {
			p.renderInlinePluginOptions(c, pal, st, plug.ID, meta.ConfigOptions, svc)
		}
	})
}

func (p *Page) renderInlinePluginOptions(c *ui.Context, pal theme.Palette, st settingsTokens, plugID string, opts []pluginInlineOption, svc ui.Services) {
	cfgMap := p.plugins.pluginSettings.Configs[plugID]
	readVal := func(opt pluginInlineOption) any {
		if cfgMap != nil {
			if v, ok := cfgMap[opt.Key]; ok && v != nil {
				return v
			}
		}
		return opt.DefaultValue
	}

	panel := ui.Column(c).
		Key("plug-inline-opts-"+plugID).
		FillWidth().
		Padding(10, 12).
		Gap(10).
		Radius(9).
		Background(st.inputBg).
		Border(1, pal.Border)
	panel.InsetShadow(0, 1, 2, 0, st.wellShadow)
	panel.Children(func() {
		for _, opt := range opts {
			opt := opt
			curVal := readVal(opt)
			switch opt.Type {
			case "boolean":
				checked := parseAnyBool(curVal, parseAnyBool(opt.DefaultValue, false))
				ui.Row(c).Key("plug-opt-bool-"+plugID+"-"+opt.Key).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, opt.Label).FontSize(12).FontWeight(600).TextColor(pal.Ink)
						if opt.Description != "" {
							ui.Text(c, opt.Description).FontSize(11).LineHeight(1.4).TextColor(pal.Muted)
						}
					})
					if braunSwitch(c, pal, "plug-opt-sw-"+plugID+"-"+opt.Key, "切换 "+opt.Label, checked, false) {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, !checked, svc)
					}
				})

			case "select":
				curStr := formatAnyValue(curVal)
				ui.Column(c).Key("plug-opt-sel-"+plugID+"-"+opt.Key).FillWidth().Gap(5).Children(func() {
					ui.Text(c, opt.Label).FontSize(12).FontWeight(600).TextColor(pal.Ink)
					if opt.Description != "" {
						ui.Text(c, opt.Description).FontSize(11).LineHeight(1.4).TextColor(pal.Muted)
					}
					segOpts := make([]segOption, 0, len(opt.Options))
					for _, o := range opt.Options {
						segOpts = append(segOpts, segOption{Value: o.Value, Label: o.Label})
					}
					if next, changed := braunSegmented(c, pal, "plug-opt-seg-"+plugID+"-"+opt.Key, segOpts, curStr); changed {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, next, svc)
					}
				})

			case "number":
				fallback := parseAnyFloat(opt.DefaultValue, opt.Min)
				curNum := parseAnyFloat(curVal, fallback)
				step := opt.Step
				if step <= 0 {
					step = 1
				}
				draftPtr := p.inlineDraftPtr(plugID, opt.Key, formatNumberFloat(curNum))
				ui.Column(c).Key("plug-opt-num-"+plugID+"-"+opt.Key).FillWidth().Gap(5).Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, opt.Label).FontSize(12).FontWeight(600).TextColor(pal.Ink).Grow(1).MinWidth(0)
						if opt.Max > opt.Min {
							braunPill(c, st.keyBg, pal.Subtle, pal.Border, nil, fmt.Sprintf("%s–%s", formatNumberFloat(opt.Min), formatNumberFloat(opt.Max)))
						}
					})
					if opt.Description != "" {
						ui.Text(c, opt.Description).FontSize(11).LineHeight(1.4).TextColor(pal.Muted)
					}
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if braunAccessButton(c, pal, "plug-opt-dec-"+plugID+"-"+opt.Key, btnSecondary, "", "−", "减少 "+opt.Label, false).Clicked() {
							next := math.Max(opt.Min, curNum-step)
							*draftPtr = formatNumberFloat(next)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(next)), svc)
						}
						well := ui.Row(c).
							Width(84).
							Height(30).
							Padding(0, 8).
							AlignItems(ui.Center).
							Radius(7).
							Background(st.paperBg).
							Border(1, pal.BorderStrong)
						well.Children(func() {
							ui.TextInputBase(c.Key("plug-opt-in-"+plugID+"-"+opt.Key), draftPtr).
								Grow(1).
								MinWidth(0).
								Label(opt.Label).
								Font("monospace").
								FontSize(12).
								TextColor(pal.Ink)
						})
						if braunAccessButton(c, pal, "plug-opt-inc-"+plugID+"-"+opt.Key, btnSecondary, "", "+", "增加 "+opt.Label, false).Clicked() {
							next := curNum + step
							if opt.Max > opt.Min && next > opt.Max {
								next = opt.Max
							}
							*draftPtr = formatNumberFloat(next)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(next)), svc)
						}
						if braunAccessButton(c, pal, "plug-opt-apply-"+plugID+"-"+opt.Key, btnPrimary, "check", "应用", "应用 "+opt.Label, false).Clicked() {
							parsed := parseAnyFloat(*draftPtr, curNum)
							if parsed < opt.Min {
								parsed = opt.Min
							}
							if opt.Max > opt.Min && parsed > opt.Max {
								parsed = opt.Max
							}
							*draftPtr = formatNumberFloat(parsed)
							p.saveInlinePluginOptionAsync(plugID, opt.Key, int(math.Round(parsed)), svc)
						}
					})
				})

			default:
				draftPtr := p.inlineDraftPtr(plugID, opt.Key, formatAnyValue(curVal))
				ui.Row(c).Key("plug-opt-str-"+plugID+"-"+opt.Key).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
					braunFieldInput(c, pal, "plug-opt-strin-"+plugID+"-"+opt.Key, opt.Label, "", draftPtr, false)
					if braunAccessButton(c, pal, "plug-opt-strapply-"+plugID+"-"+opt.Key, btnPrimary, "check", "应用", "应用 "+opt.Label, false).Clicked() {
						p.saveInlinePluginOptionAsync(plugID, opt.Key, *draftPtr, svc)
					}
				})
			}
		}
	})
}

// renderPluginConfigDrawerOverlay renders the viewport-anchored floating right-side
// slide-over Config Drawer ABOVE the Settings scroll container so clicking "配置" on
// ANY plugin card at ANY scroll depth opens directly in front of the user.
func (p *Page) renderPluginConfigDrawerOverlay(c *ui.Context, pal theme.Palette, st settingsTokens, svc ui.Services) {
	plug := p.plugins.drawerPlugin
	winW, _ := c.Size()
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

	ui.Overlay(c, func() {
		backdrop := ui.Row(c.Key("plugin-config-drawer-backdrop")).
			Fill().
			Justify(ui.End).
			Background(pal.OverlayBackdrop)
		backdrop.Children(func() {
			panel := ui.Column(c.Key("plugin-config-drawer-panel")).
				Width(drawerW).
				FillHeight().
				Background(st.paperBg).
				BorderWidth(0, 0, 0, 1).
				BorderColor(pal.BorderStrong).
				Shadow(-12, 0, 36, -4, ui.RGBA(0, 0, 0, 0.30)).
				Clip()

			panel.Children(func() {
				// Sticky Header
				ui.Row(c).
					Key("plugin-config-drawer-header").
					FillWidth().
					Padding(14, 18).
					Gap(10).
					AlignItems(ui.Center).
					Background(st.railBg).
					BorderWidth(0, 0, 1, 0).
					BorderColor(st.rim).
					Shrink(0).
					Children(func() {
						ui.Box(c).
							Size(32, 32).
							Radius(8).
							Background(pal.OrangeSoft).
							Border(1, pal.Border).
							Center().
							Shrink(0).
							Children(func() {
								if stem := pluginSkeuoIconStem(plug); stem != "" {
									if bmp := theme.UIIconBitmap(stem); bmp != nil {
										ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain)
										return
									}
								}
								if svg := theme.Icon(pluginDisplayIcon(plug)); svg != nil {
									ui.Icon(c, svg).FontSize(15).TextColor(st.orangeBar)
								}
							})

						ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
							ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, pluginSettingsDrawerTitle(plug)).
									FontSize(14.5).
									FontWeight(700).
									TextColor(pal.Ink)
								braunPill(c, sourceBg, sourceFg, pal.Border, nil, sourceLabel)
								if plug.Version != "" {
									braunPill(c, st.keyBg, pal.Subtle, pal.Border, nil, "v"+strings.TrimPrefix(plug.Version, "v"))
								}
							})
							ui.Text(c, plug.ID).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						})

						closeBtn := ui.ButtonBase(c.Key("plugin-config-drawer-close-x")).
							Size(28, 28).
							Radius(7).
							AlignItems(ui.Center).
							Justify(ui.Center).
							Cursor(ui.CursorPointer).
							Label("关闭插件配置抽屉").
							Tooltip("关闭 (Esc)").
							Shrink(0)
						xfg := pal.Muted
						if closeBtn.Hovered() {
							closeBtn.Background(st.keyBg).Border(1, st.keyBorder)
							xfg = pal.Ink
						}
						closeBtn.Children(func() {
							if svg := theme.Icon("x"); svg != nil {
								ui.Icon(c, svg).FontSize(14).TextColor(xfg)
							}
						})
						if closeBtn.Clicked() {
							p.closePluginConfigDrawer()
						}
					})

				// Independent Scrollable Body
				ui.Scroll(c.Key("plugin-config-drawer-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c).
							FillWidth().
							Padding(16, 18, 24, 18).
							Gap(14).
							Children(func() {
								if p.plugins.drawerLoading {
									ui.Row(c).FillWidth().Padding(14, 0).Gap(8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
										theme.LiveSpinner(c, pal, 15)
										ui.Text(c, "正在加载配置…").FontSize(12.5).TextColor(pal.Muted)
									})
								}

								if p.plugins.drawerErr != "" {
									braunBanner(c, pal, "plug-drawer-err", "error", p.plugins.drawerErr)
								}
								if p.plugins.drawerTestMsg != "" {
									kind := "error"
									if p.plugins.drawerTestOK {
										kind = "success"
									}
									braunBanner(c, pal, "plug-drawer-test-res", kind, p.plugins.drawerTestMsg)
									if !p.plugins.drawerTestOK && (strings.Contains(p.plugins.drawerTestMsg, "本地运行时与工具链") || strings.Contains(strings.ToLower(p.plugins.drawerTestMsg), "uvx")) {
										ui.Row(c).FillWidth().Justify(ui.Start).Children(func() {
											if braunButton(c, pal, "plug-drawer-goto-runtime", btnAccent, "download", "前往安装 uv / 本地运行时", false).Clicked() {
												p.closePluginConfigDrawer()
												p.OpenPluginsToolchain("local", svc)
											}
										})
									}
								}

								if plug.Contributes != nil && len(plug.Contributes.MCPServers) > 0 {
									ui.Column(c).
										FillWidth().
										Padding(10, 12).
										Gap(6).
										Radius(9).
										Background(st.inputBg).
										Border(1, pal.Border).
										Children(func() {
											ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
												ui.Text(c, "托管 MCP 服务").FontSize(12).FontWeight(650).TextColor(pal.Ink)
												for _, ms := range plug.Contributes.MCPServers {
													braunPill(c, pal.OrangeSoft, st.orangeBar, pal.Border, nil, "/mcp/"+firstNonEmpty(ms.Slug, "server"))
												}
											})
											ui.Text(c, "启用插件并保存配置后，星序将自动注册 MCP 网关路由并同步到已安装的 Agent；停用或卸载后自动清理。").
												FontSize(11.5).
												LineHeight(1.45).
												TextColor(pal.Muted)
										})
								}

								if len(plug.Permissions) > 0 {
									ui.Column(c).FillWidth().Gap(5).Children(func() {
										ui.Text(c, "声明权限").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
										ui.Row(c).FillWidth().Wrap().Gap(5).Children(func() {
											for _, perm := range plug.Permissions {
												braunPill(c, st.inputBg, pal.Ink, pal.Border, nil, perm)
											}
										})
									})
								}

								switch {
								case isSchema:
									p.renderDrawerSchemaForm(c, pal, st)
								case isCustomUI:
									p.renderDrawerCustomUIBody(c, pal, st, plug)
								default:
									p.renderDrawerExternalKVBody(c, pal, st)
								}
							})
					})

				// Sticky Footer
				ui.Row(c).
					Key("plugin-config-drawer-footer").
					FillWidth().
					Padding(12, 18).
					Gap(8).
					AlignItems(ui.Center).
					Background(st.railBg).
					BorderWidth(1, 0, 0, 0).
					BorderColor(st.rim).
					Shrink(0).
					Children(func() {
						if hasTestEndpoint {
							testLbl := "测试连接"
							if p.plugins.drawerTesting {
								testLbl = "测试中…"
							}
							if braunButton(c, pal, "plug-drawer-test", btnSoft, "activity", testLbl, p.plugins.drawerTesting).Clicked() {
								p.testPluginDrawerConfigAsync(svc)
							}
						}
						if strings.EqualFold(plug.BackendType, "process") && p.client != nil {
							if braunButton(c, pal, "plug-drawer-restart", btnSecondary, "refresh", "重启进程", false).Clicked() {
								p.restartPluginAsync(plug, svc)
							}
						}
						if isExternal && p.client != nil {
							if braunButton(c, pal, "plug-drawer-uninstall", btnDanger, "trash", "卸载", false).Clicked() {
								p.uninstallPluginAsync(plug, svc)
							}
						}
						ui.Box(c).Grow(1)
						if braunButton(c, pal, "plug-drawer-cancel", btnSecondary, "", "取消", false).Clicked() {
							p.closePluginConfigDrawer()
						}
						if canSave {
							saveLbl := "保存配置"
							if p.plugins.drawerSaving {
								saveLbl = "保存中…"
							}
							if braunButton(c, pal, "plug-drawer-save", btnPrimary, "check", saveLbl, p.plugins.drawerSaving).Clicked() {
								p.savePluginDrawerConfigAsync(svc)
							}
						}
					})
			})

			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				p.closePluginConfigDrawer()
			}
		})
	})
}

func (p *Page) renderDrawerSchemaForm(c *ui.Context, pal theme.Palette, st settingsTokens) {
	if len(p.plugins.drawerSchemaFields) == 0 {
		ui.Text(c, "该扩展暂无可配置的表单字段。").FontSize(12.5).TextColor(pal.Muted)
		return
	}

	for i := range p.plugins.drawerSchemaFields {
		fs := &p.plugins.drawerSchemaFields[i]
		f := fs.Field
		fieldType := strings.ToLower(strings.TrimSpace(f.Type))

		switch fieldType {
		case "boolean":
			ui.Row(c).
				Key("plug-sch-bool-"+f.Key).
				FillWidth().
				Padding(10, 12).
				Gap(12).
				AlignItems(ui.Center).
				Radius(9).
				Background(st.inputBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, firstNonEmpty(f.Label, f.Key)).FontSize(13).FontWeight(600).TextColor(pal.Ink)
						if f.Description != "" {
							ui.Text(c, f.Description).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
						}
					})
					if braunSwitch(c, pal, "plug-sch-sw-"+f.Key, "切换 "+firstNonEmpty(f.Label, f.Key), fs.BoolVal, false) {
						fs.BoolVal = !fs.BoolVal
					}
				})

		case "select":
			ui.Column(c).Key("plug-sch-sel-"+f.Key).FillWidth().Gap(6).Children(func() {
				renderSchemaFieldLabelRow(c, pal, st, f, false, "")
				if f.Description != "" {
					ui.Text(c, f.Description).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
				}
				if useCompactSegmentedSelect(f.Options) {
					segOpts := make([]segOption, 0, len(f.Options))
					for _, o := range f.Options {
						segOpts = append(segOpts, segOption{Value: o.Value, Label: o.Label})
					}
					if next, changed := braunSegmentedFullWidth(c, pal, "plug-sch-seg-"+f.Key, segOpts, fs.TextVal); changed {
						fs.TextVal = next
					}
				} else {
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						for optIdx, opt := range f.Options {
							active := opt.Value == fs.TextVal
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("plug-sch-opt-%s-%d", f.Key, optIdx))).
								FillWidth().
								Padding(8, 11).
								Gap(9).
								AlignItems(ui.Center).
								Radius(8).
								Cursor(ui.CursorPointer).
								Label(opt.Label)
							bg := st.inputBg
							border := pal.Border
							fg := pal.Muted
							if active {
								bg = st.keyBg
								border = st.orangeBar
								fg = pal.Ink
							} else if btn.Hovered() {
								bg = st.railHover
								border = pal.BorderStrong
								fg = pal.Ink
							}
							btn.Background(bg).Border(1, border)
							if active {
								btn.Shadow(0, 1, 2, 0, st.keyShadow)
							}
							btn.Children(func() {
								dotBorder := pal.BorderStrong
								if active {
									dotBorder = st.orangeBar
								}
								ui.Box(c).
									Size(14, 14).
									Radius(7).
									Border(1.5, dotBorder).
									Center().
									Shrink(0).
									Children(func() {
										if active {
											ui.Box(c).Size(7, 7).Radius(4).Background(st.orangeBar)
										}
									})
								t := ui.Text(c, opt.Label).FontSize(12.5).LineHeight(1.4).TextColor(fg).Grow(1).MinWidth(0)
								if active {
									t.FontWeight(600)
								}
							})
							if btn.Clicked() {
								fs.TextVal = opt.Value
							}
						}
					})
				}
			})

		case "number":
			ui.Column(c).Key("plug-sch-num-"+f.Key).FillWidth().Gap(6).Children(func() {
				rangeHint := ""
				if f.Min != nil && f.Max != nil {
					rangeHint = fmt.Sprintf("%s – %s", formatNumberFloat(*f.Min), formatNumberFloat(*f.Max))
				} else if f.Min != nil {
					rangeHint = fmt.Sprintf("≥ %s", formatNumberFloat(*f.Min))
				} else if f.Max != nil {
					rangeHint = fmt.Sprintf("≤ %s", formatNumberFloat(*f.Max))
				}
				renderSchemaFieldLabelRow(c, pal, st, f, false, rangeHint)
				if f.Description != "" {
					ui.Text(c, f.Description).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
				}
				step := 1.0
				if f.Step != nil && *f.Step > 0 {
					step = *f.Step
				}
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if braunAccessButton(c, pal, "plug-sch-dec-"+f.Key, btnSecondary, "", "−", "减少 "+firstNonEmpty(f.Label, f.Key), false).Clicked() {
						cur := parseAnyFloat(fs.TextVal, 0) - step
						if f.Min != nil && cur < *f.Min {
							cur = *f.Min
						}
						fs.TextVal = formatNumberFloat(cur)
					}
					well := ui.Row(c).
						Grow(1).
						MinWidth(80).
						Height(32).
						Padding(0, 10).
						AlignItems(ui.Center).
						Radius(8).
						Background(st.inputBg).
						Border(1, pal.BorderStrong)
					well.InsetShadow(0, 1, 2, 0, st.wellShadow)
					well.Children(func() {
						ui.TextInputBase(c.Key("plug-sch-numin-"+f.Key), &fs.TextVal).
							Grow(1).
							MinWidth(0).
							Placeholder(firstNonEmpty(f.Placeholder, "输入数值")).
							Label(firstNonEmpty(f.Label, f.Key)).
							Font("monospace").
							FontSize(12.5).
							TextColor(pal.Ink).
							PlaceholderColor(pal.Subtle)
					})
					if braunAccessButton(c, pal, "plug-sch-inc-"+f.Key, btnSecondary, "", "+", "增加 "+firstNonEmpty(f.Label, f.Key), false).Clicked() {
						cur := parseAnyFloat(fs.TextVal, 0) + step
						if f.Max != nil && cur > *f.Max {
							cur = *f.Max
						}
						fs.TextVal = formatNumberFloat(cur)
					}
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
			ui.Column(c).Key("plug-sch-sec-"+f.Key).FillWidth().Gap(5).Children(func() {
				renderSchemaFieldLabelRow(c, pal, st, f, isSet, badgeText)
				if f.Description != "" {
					ui.Text(c, f.Description).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
				}
				well := ui.Row(c).
					FillWidth().
					Height(32).
					Padding(0, 10).
					Gap(6).
					AlignItems(ui.Center).
					Radius(8).
					Background(st.inputBg).
					Border(1, pal.BorderStrong)
				well.InsetShadow(0, 1, 2, 0, st.wellShadow)
				well.Children(func() {
					if svg := theme.Icon("lock"); svg != nil {
						ui.Icon(c, svg).FontSize(12.5).TextColor(pal.Subtle).Shrink(0)
					}
					ui.TextInputBase(c.Key("plug-sch-secin-"+f.Key), &fs.SecretDraft).
						Grow(1).
						MinWidth(0).
						Password().
						Placeholder(placeholder).
						Label(firstNonEmpty(f.Label, f.Key)).
						FontSize(12.5).
						TextColor(pal.Ink).
						PlaceholderColor(pal.Subtle)
				})
			})

		default: // string
			ui.Column(c).Key("plug-sch-str-"+f.Key).FillWidth().Gap(5).Children(func() {
				renderSchemaFieldLabelRow(c, pal, st, f, false, "")
				if f.Description != "" {
					ui.Text(c, f.Description).FontSize(11.5).LineHeight(1.45).TextColor(pal.Muted)
				}
				well := ui.Row(c).
					FillWidth().
					Height(32).
					Padding(0, 10).
					AlignItems(ui.Center).
					Radius(8).
					Background(st.inputBg).
					Border(1, pal.BorderStrong)
				well.InsetShadow(0, 1, 2, 0, st.wellShadow)
				well.Children(func() {
					ui.TextInputBase(c.Key("plug-sch-strin-"+f.Key), &fs.TextVal).
						Grow(1).
						MinWidth(0).
						Placeholder(firstNonEmpty(f.Placeholder, "请输入"+firstNonEmpty(f.Label, f.Key))).
						Label(firstNonEmpty(f.Label, f.Key)).
						FontSize(12.5).
						TextColor(pal.Ink).
						PlaceholderColor(pal.Subtle)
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

func renderSchemaFieldLabelRow(c *ui.Context, pal theme.Palette, st settingsTokens, f api.PluginSettingField, isSecretSet bool, rightBadge string) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(3).AlignItems(ui.Center).Children(func() {
			ui.Text(c, firstNonEmpty(f.Label, f.Key)).FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
			if f.Required && !(strings.EqualFold(f.Type, "secret") && isSecretSet) {
				ui.Text(c, "*").FontSize(13).Bold().TextColor(st.dangerFg)
			}
		})
		if rightBadge != "" {
			if isSecretSet {
				dot := st.okFg
				braunPill(c, st.okBg, st.okFg, st.okBorder, &dot, rightBadge)
			} else {
				braunPill(c, st.inputBg, pal.Subtle, pal.Border, nil, rightBadge)
			}
		}
	})
}

func (p *Page) renderDrawerCustomUIBody(c *ui.Context, pal theme.Palette, st settingsTokens, plug api.PluginSummary) {
	hasTarget := hasPluginPage(plug) || (plug.Settings != nil && strings.TrimSpace(plug.Settings.UIEntry) != "" && strings.TrimSpace(plug.UIBaseURL) != "")
	braunCard(c, pal, "plug-drawer-custom-notice", "专用交互配置界面",
		"该扩展提供专属交互配置与状态诊断工作台；可直接打开专属界面完成授权、配对或实例管理。",
		nil,
		func() {
			if hasTarget {
				ui.Row(c).FillWidth().Justify(ui.Start).Children(func() {
					if braunButton(c, pal, "plug-drawer-open-custom-ui", btnAccent, "external-link", "打开插件配置界面", !plug.Enabled).Clicked() {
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
					}
				})
			}
		},
	)

	if len(p.plugins.drawerEntries) > 0 {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "已保存扩展配置项").FontSize(12).FontWeight(650).TextColor(pal.Muted)
			for i := range p.plugins.drawerEntries {
				entry := &p.plugins.drawerEntries[i]
				ui.Row(c).Key(fmt.Sprintf("plug-custom-cfg-row-%d", i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, entry.Key).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink).Width(136).SingleLine().Ellipsis("…")
					braunFieldInput(c, pal, fmt.Sprintf("plug-custom-cfg-val-%d", i), "", "配置值", &entry.Value, false)
				})
			}
		})
	}

	p.renderDrawerMaskedSecrets(c, pal, st)
}

func (p *Page) renderDrawerExternalKVBody(c *ui.Context, pal theme.Palette, st settingsTokens) {
	ui.Text(c, "该第三方扩展未声明结构化配置 Schema，可在此编辑键值配置项。").FontSize(12).LineHeight(1.5).TextColor(pal.Muted)

	if len(p.plugins.drawerEntries) == 0 {
		braunBanner(c, pal, "plug-kv-empty", "info", "暂无已保存的键值项，可在下方新增配置键。")
	} else {
		for i := range p.plugins.drawerEntries {
			entry := &p.plugins.drawerEntries[i]
			ui.Row(c).Key(fmt.Sprintf("plug-cfg-row-%d", i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, entry.Key).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink).Width(136).SingleLine().Ellipsis("…")
				braunFieldInput(c, pal, fmt.Sprintf("plug-cfg-val-%d", i), "", "配置值", &entry.Value, false)
			})
		}
	}

	ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.End).Children(func() {
		braunFieldInput(c, pal, "plug-cfg-new-key", "新增配置键", "port / mode / endpoint", &p.plugins.drawerNewKey, false)
		braunFieldInput(c, pal, "plug-cfg-new-val", "配置值", "value", &p.plugins.drawerNewVal, false)
		if braunButton(c, pal, "plug-cfg-add-kv", btnSecondary, "plus", "添加项", strings.TrimSpace(p.plugins.drawerNewKey) == "").Clicked() {
			p.plugins.drawerEntries = append(p.plugins.drawerEntries, pluginConfigEntry{
				Key:   strings.TrimSpace(p.plugins.drawerNewKey),
				Value: strings.TrimSpace(p.plugins.drawerNewVal),
			})
			p.plugins.drawerNewKey = ""
			p.plugins.drawerNewVal = ""
		}
	})

	p.renderDrawerMaskedSecrets(c, pal, st)
}

func (p *Page) renderDrawerMaskedSecrets(c *ui.Context, pal theme.Palette, st settingsTokens) {
	if len(p.plugins.drawerSecrets) == 0 {
		return
	}
	keys := make([]string, 0, len(p.plugins.drawerSecrets))
	for k := range p.plugins.drawerSecrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Text(c, "已加密凭据").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			for _, k := range keys {
				dot := st.okFg
				braunPill(c, st.okBg, st.okFg, st.okBorder, &dot, k+": "+p.plugins.drawerSecrets[k])
			}
		})
	})
}

func (p *Page) renderPluginMarketplaceSection(c *ui.Context, pal theme.Palette) {
	st := tokensFor(pal)
	braunCard(c, pal, "plugins-marketplace-card", "插件商店", "浏览可安装的官方与社区 Astrorder 扩展清单（/api/v1/extensions/marketplace）", nil, func() {
		if len(p.plugins.marketplace) == 0 {
			ui.Text(c, "当前插件商店列表为空或处于离线模式。").FontSize(12.5).TextColor(pal.Subtle)
			return
		}
		for i, entry := range p.plugins.marketplace {
			ui.Row(c).
				Key(fmt.Sprintf("mp-item-%d-%s", i, entry.ID)).
				FillWidth().
				Padding(10, 12).
				Gap(10).
				AlignItems(ui.Center).
				Radius(9).
				Background(st.inputBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, firstNonEmpty(entry.Name, entry.ID)).FontSize(13).Bold().TextColor(pal.Ink)
							braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, "v"+strings.TrimPrefix(entry.Version, "v"))
							if entry.Official {
								braunPill(c, pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "官方认证")
							}
							if entry.Installed {
								braunPill(c, st.okBg, st.okFg, st.okBorder, nil, "已安装")
							}
						})
						if entry.Description != "" {
							ui.Text(c, entry.Description).FontSize(12).TextColor(pal.Muted)
						}
					})
				})
		}
	})
}
