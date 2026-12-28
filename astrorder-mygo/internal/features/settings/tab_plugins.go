package settings

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type pluginConfigEntry struct {
	Key   string
	Value string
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

	// Permission grant prompt (HTTP 409 from POST /api/v1/extensions/{id}/enable)
	pendingPermPlugin string
	pendingPerms      []string
	pendingPermDetail string

	// Inline Braun Config Drawer state
	drawerOpen    bool
	drawerPlugin  api.PluginSummary
	drawerEntries []pluginConfigEntry
	drawerSecrets map[string]string
	drawerNewKey  string
	drawerNewVal  string
}

func (p *Page) initPluginsDefaults() {
	p.plugins = pluginsTabState{
		category: PluginCatAll,
		pluginSettings: api.PluginSettingsView{
			Enabled: map[string]bool{},
			Configs: map[string]map[string]any{},
		},
		drawerSecrets: map[string]string{},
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
	}
	if p.inbox.hasMarketplace {
		p.inbox.hasMarketplace = false
		p.plugins.marketplace = append([]api.MarketplacePluginEntry(nil), p.inbox.marketplace...)
	}
	if p.inbox.hasPluginConfig {
		p.inbox.hasPluginConfig = false
		if p.plugins.drawerOpen && p.plugins.drawerPlugin.ID == p.inbox.pluginConfigID {
			p.plugins.drawerEntries = mapToConfigEntries(p.inbox.pluginConfigResp.Values)
			p.plugins.drawerSecrets = p.inbox.pluginConfigResp.MaskedSecrets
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
			Value: fmt.Sprint(vals[k]),
		})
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

func (p *Page) togglePluginAsync(plug api.PluginSummary, nextEnabled bool, grantPerms []string, svc ui.Services) {
	if p.store != nil {
		p.store.SetPluginEnabled(plug.ID, nextEnabled)
	}
	p.plugins.pluginSettings.Enabled[plug.ID] = nextEnabled

	if p.client == nil {
		p.pushToast(fmt.Sprintf("已%s插件：%s", map[bool]string{true: "启用", false: "停用"}[nextEnabled], plug.Name), state.ToastSuccess)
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
		p.pushToast(fmt.Sprintf("已%s：%s", map[bool]string{true: "启用", false: "停用"}[nextEnabled], plug.Name), state.ToastSuccess)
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

func (p *Page) openPluginConfigDrawer(plug api.PluginSummary, svc ui.Services) {
	p.plugins.drawerOpen = true
	p.plugins.drawerPlugin = plug
	p.plugins.drawerNewKey = ""
	p.plugins.drawerNewVal = ""
	p.plugins.drawerSecrets = map[string]string{}
	if existing, ok := p.plugins.pluginSettings.Configs[plug.ID]; ok {
		p.plugins.drawerEntries = mapToConfigEntries(existing)
	} else {
		p.plugins.drawerEntries = nil
	}
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := p.client.GetExtensionConfig(ctx, plug.ID)
		if err == nil {
			p.mu.Lock()
			p.inbox.pluginConfigID = plug.ID
			p.inbox.pluginConfigResp = cfg
			p.inbox.hasPluginConfig = true
			p.mu.Unlock()
			svc.Invalidate()
		}
	}()
}

func (p *Page) savePluginConfigAsync(plugID string, entries []pluginConfigEntry, svc ui.Services) {
	vals := make(map[string]any, len(entries))
	for _, e := range entries {
		if k := strings.TrimSpace(e.Key); k != "" {
			vals[k] = e.Value
		}
	}
	p.plugins.pluginSettings.Configs[plugID] = vals

	if p.client == nil {
		p.plugins.drawerOpen = false
		p.pushToast("插件配置已保存", state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, extErr := p.client.UpdateExtensionConfig(ctx, plugID, vals, nil)
		_, psErr := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Configs: map[string]map[string]any{plugID: vals},
		})
		if extErr != nil && psErr != nil {
			p.setTabStatus(state.SettingsTabPlugins, "保存插件配置失败："+extErr.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabPlugins, "", "插件配置已保存")
			p.pushToast("插件配置已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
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
		subtitle = "统一管理 21 个官方插件、重型可视化预览器与第三方 ESM 动态扩展"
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

	// Toolbar: search + category tabs + summary pill
	ui.Column(c).Key("plugins-toolbar").FillWidth().Gap(10).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
			braunFieldInput(c, pal, "plugins-search", "", "搜索插件名称、ID、功能描述…", &p.plugins.search, false)
			braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("共 %d 个插件（含 21 个官方内置）", len(all)))
		})

		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if next, changed := braunSegmented(c, pal, "plugins-cat-filter", []segOption{
				{Value: PluginCatAll, Label: "全部"},
				{Value: PluginCatEnabled, Label: "已启用"},
				{Value: PluginCatWorkspace, Label: "官方工作台"},
				{Value: PluginCatViewer, Label: "可视化预览器"},
				{Value: PluginCatExternal, Label: "第三方"},
			}, p.plugins.category); changed {
				p.plugins.category = next
				p.plugins.showMarketplace = false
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

	// Inline Config Drawer (when opened for a plugin)
	if p.plugins.drawerOpen {
		p.renderPluginConfigDrawer(c, pal, svc)
	}

	// Optional Marketplace catalog section
	if p.plugins.showMarketplace {
		p.renderPluginMarketplaceSection(c, pal)
		return
	}

	// Filtered Plugin Cards (2-column responsive Braun tile grid)
	q := strings.ToLower(strings.TrimSpace(p.plugins.search))
	filtered := make([]api.PluginSummary, 0, len(all))
	for _, plug := range all {
		switch p.plugins.category {
		case PluginCatEnabled:
			if !plug.Enabled {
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

	ui.Row(c).Key("plugins-cards-grid").FillWidth().Wrap().Gap(12).Children(func() {
		for idx, plug := range filtered {
			plug := plug
			p.renderPluginCard(c, pal, idx, plug, svc)
		}
	})
}

func (p *Page) renderPluginCard(c *ui.Context, pal theme.Palette, idx int, plug api.PluginSummary, svc ui.Services) {
	st := tokensFor(pal)
	catTag := "官方工作台"
	catBg := st.inputBg
	catFg := pal.Muted
	switch pluginFilterCategory(plug) {
	case PluginCatViewer:
		catTag = "可视化预览器"
		catBg = pal.OrangeSoft
		catFg = st.orangeBar
	case PluginCatExternal:
		catTag = "第三方扩展"
		catBg = pal.VioletSoft
		catFg = pal.Violet
	}

	stateDot := pal.Subtle
	if plug.Enabled {
		if strings.EqualFold(plug.RuntimeState, "error") {
			stateDot = st.dangerFg
		} else {
			stateDot = st.okFg
		}
	}

	card := ui.Column(c).
		Key(fmt.Sprintf("plugin-card-%d-%s", idx, plug.ID)).
		Grow(1).
		MinWidth(400).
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
						statusLbl = firstNonEmpty(plug.RuntimeState, "ready")
					}
					braunPill(c, st.keyBg, pal.Muted, pal.Border, &stateDot, statusLbl)
					ui.Text(c, plug.ID).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
				})
			})

			if braunSwitch(c, pal, "plug-sw-"+plug.ID, "开关插件 "+plug.ID, plug.Enabled, false) {
				p.togglePluginAsync(plug, !plug.Enabled, nil, svc)
			}
		})

		if plug.Description != "" {
			ui.Text(c, plug.Description).FontSize(12).LineHeight(1.5).TextColor(pal.Muted)
		}
		if plug.RuntimeError != "" {
			braunBanner(c, pal, "plug-err-"+plug.ID, "error", plug.RuntimeError)
		}

		// Footer actions
		ui.Row(c).FillWidth().Gap(6).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if braunAccessButton(c, pal, "plug-cfg-"+plug.ID, btnSecondary, "sliders", "配置", "配置插件 "+plug.ID, false).Clicked() {
				p.openPluginConfigDrawer(plug, svc)
			}
			if braunAccessButton(c, pal, "plug-open-"+plug.ID, btnPrimary, "external-link", "打开页面", "打开页面 "+plug.ID, !plug.Enabled).Clicked() {
				p.openPluginPage(plug)
			}
		})
	})
}

func (p *Page) renderPluginConfigDrawer(c *ui.Context, pal theme.Palette, svc ui.Services) {
	st := tokensFor(pal)
	plug := p.plugins.drawerPlugin
	braunCard(c, pal, "plugin-config-drawer", "插件配置抽屉 · "+firstNonEmpty(plug.Name, plug.ID), "插件 ID: "+plug.ID+" · 后端类型: "+firstNonEmpty(plug.BackendType, "none"), func() {
		if plug.BackendType == "process" && p.client != nil {
			if braunButton(c, pal, "plug-drawer-restart", btnSecondary, "refresh", "重启插件进程", false).Clicked() {
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer cancel()
					if _, err := p.client.RestartExtension(ctx, plug.ID); err != nil {
						p.setTabStatus(state.SettingsTabPlugins, "重启插件失败："+err.Error(), "")
					} else {
						p.setTabStatus(state.SettingsTabPlugins, "", "已重启插件："+plug.Name)
					}
					svc.Invalidate()
				}()
			}
		}
		if strings.EqualFold(plug.Source, "external") && p.client != nil {
			if braunButton(c, pal, "plug-drawer-uninstall", btnDanger, "trash", "卸载", false).Clicked() {
				p.plugins.drawerOpen = false
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
					defer cancel()
					if err := p.client.UninstallExtension(ctx, plug.ID); err != nil {
						p.setTabStatus(state.SettingsTabPlugins, "卸载插件失败："+err.Error(), "")
					} else {
						p.setTabStatus(state.SettingsTabPlugins, "", "已卸载扩展："+plug.Name)
						p.loadPluginsAsync(svc)
					}
					svc.Invalidate()
				}()
			}
		}
		if braunButton(c, pal, "plug-drawer-save", btnPrimary, "check", "保存配置", false).Clicked() {
			p.savePluginConfigAsync(plug.ID, p.plugins.drawerEntries, svc)
		}
		if braunButton(c, pal, "plug-drawer-close", btnSecondary, "x", "关闭抽屉", false).Clicked() {
			p.plugins.drawerOpen = false
		}
	}, func() {
		if len(plug.Permissions) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "声明权限：").FontSize(11.5).TextColor(pal.Muted)
				for _, perm := range plug.Permissions {
					braunPill(c, st.inputBg, pal.Ink, pal.Border, nil, perm)
				}
			})
		}

		for i := range p.plugins.drawerEntries {
			entry := &p.plugins.drawerEntries[i]
			ui.Row(c).Key(fmt.Sprintf("plug-cfg-row-%d", i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, entry.Key).Font("monospace").FontSize(12).Bold().TextColor(pal.Ink).Width(160).SingleLine().Ellipsis("…")
				braunFieldInput(c, pal, fmt.Sprintf("plug-cfg-val-%d", i), "", "配置值", &entry.Value, false)
			})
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

		if len(p.plugins.drawerSecrets) > 0 {
			keys := make([]string, 0, len(p.plugins.drawerSecrets))
			for k := range p.plugins.drawerSecrets {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				ui.Text(c, "加密字段：").FontSize(11.5).TextColor(pal.Muted)
				for _, k := range keys {
					braunPill(c, st.paperBg, pal.Muted, pal.Border, nil, k+": "+p.plugins.drawerSecrets[k])
				}
			})
		}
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
