package settings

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

type shortcutsTabState struct {
	specs  []api.ShortcutActionSpec
	search string
	dirty  bool
}

// canonicalWorkbenchShortcuts merges the 7 core desktop/MyGo workbench hotkeys
// with the canonical Astrorder actions from api.DefaultShortcuts().
func canonicalWorkbenchShortcuts() []api.ShortcutActionSpec {
	priority := []api.ShortcutActionSpec{
		{ID: "quickHud", Label: "全局快捷浮窗 (Quick HUD)", Group: "全局", DefaultKey: "Alt+Space", Binding: "Alt+Space", Description: "在任意窗口随时呼出星序快捷指令浮窗。"},
		{ID: "startMeetingRecording", Label: "开始会议录音", Group: "全局", DefaultKey: "Ctrl+Alt+R", Binding: "Ctrl+Alt+R", Description: "随时一键发起或切换离线实时会议录音。"},
		{ID: "search", Label: "全局搜索", Group: "通用", DefaultKey: "Ctrl+K", Binding: "Ctrl+K", Description: "聚焦搜索框，快速检索会话、项目与命令。"},
		{ID: "sidebar", Label: "展开或收起左侧栏", Group: "通用", DefaultKey: "Ctrl+B", Binding: "Ctrl+B", Description: "切换左侧会话与项目树侧边栏的展开状态。"},
		{ID: "sidecar", Label: "展开或收起右侧栏", Group: "通用", DefaultKey: `Ctrl+\`, Binding: `Ctrl+\`, Description: "切换右侧文件 / 变更 / 黑板工作区的显示状态。"},
		{ID: "toggleTheme", Label: "切换浅色 / 深色主题", Group: "外观与诊断", DefaultKey: "Ctrl+Shift+D", Binding: "Ctrl+Shift+D", Description: "在 Braun ET66 浅色与深色模式之间即时切换。"},
		{ID: "togglePerfHud", Label: "切换性能监控 HUD", Group: "外观与诊断", DefaultKey: "F12", Binding: "F12", Description: "显示或隐藏悬浮 Braun LCD 帧率与内存监控条。"},
	}
	seen := make(map[string]bool, len(priority))
	for _, s := range priority {
		seen[s.ID] = true
	}
	out := append([]api.ShortcutActionSpec(nil), priority...)
	for _, base := range api.DefaultShortcuts() {
		if seen[base.ID] {
			continue
		}
		seen[base.ID] = true
		out = append(out, base)
	}
	return out
}

func isDeveloperOnlyShortcut(sp api.ShortcutActionSpec) bool {
	g := strings.ToLower(strings.TrimSpace(sp.Group))
	id := strings.ToLower(strings.TrimSpace(sp.ID))
	return strings.Contains(g, "终端") || strings.Contains(g, "开发") || strings.Contains(id, "terminal") || strings.Contains(id, "devtools")
}

func (p *Page) initShortcutsDefaults() {
	p.shortcuts = shortcutsTabState{
		specs: canonicalWorkbenchShortcuts(),
	}
}

func (p *Page) loadShortcutsAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ps, err := p.client.GetPluginSettings(ctx)
		specs := canonicalWorkbenchShortcuts()
		if err == nil {
			if saved, ok := ps.Configs["client:shortcuts"]; ok {
				for i := range specs {
					if raw, exists := saved[specs[i].ID]; exists {
						if str, ok := raw.(string); ok {
							specs[i].Binding = str
						} else if raw == nil {
							specs[i].Binding = ""
						}
					}
				}
			}
		}
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabShortcuts] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabShortcuts] = "读取快捷键配置失败（使用默认值）：" + err.Error()
		} else {
			p.inbox.shortcuts = specs
			p.inbox.hasShortcuts = true
			delete(p.inbox.tabErr, state.SettingsTabShortcuts)
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainShortcutsLocked() {
	if !p.inbox.hasShortcuts {
		return
	}
	p.inbox.hasShortcuts = false
	p.shortcuts.specs = append([]api.ShortcutActionSpec(nil), p.inbox.shortcuts...)
	p.shortcuts.dirty = false
}

func (p *Page) saveShortcutsAsync(specs []api.ShortcutActionSpec, svc ui.Services) {
	bindings := make(map[string]string, len(specs))
	for _, s := range specs {
		bindings[s.ID] = strings.TrimSpace(s.Binding)
	}
	if p.client == nil {
		p.shortcuts.dirty = false
		p.setTabStatus(state.SettingsTabShortcuts, "", "快捷键已保存")
		p.pushToast("快捷键配置已保存", state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabShortcuts] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := p.client.SaveShortcutBindings(ctx, bindings)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabShortcuts] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabShortcuts] = "保存快捷键失败：" + err.Error()
		} else {
			delete(p.inbox.tabErr, state.SettingsTabShortcuts)
			p.inbox.tabNotice[state.SettingsTabShortcuts] = "快捷键配置已同步至服务端"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("快捷键配置已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) renderShortcutsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabShortcuts)
	st := tokensFor(pal)
	isAdv := p.SettingsMode() == SettingsModeAdvanced

	// Detect duplicate keybindings across actions.
	bindingCounts := make(map[string]int, len(p.shortcuts.specs))
	modifiedCount := 0
	hiddenDevCount := 0
	for _, s := range p.shortcuts.specs {
		b := strings.ToLower(strings.TrimSpace(s.Binding))
		if b != "" {
			bindingCounts[b]++
		}
		if strings.TrimSpace(s.Binding) != strings.TrimSpace(s.DefaultKey) {
			modifiedCount++
		}
		if !isAdv && isDeveloperOnlyShortcut(s) {
			hiddenDevCount++
		}
	}

	// 1:1 WebView heading (ShortcutSettingsPage.tsx)
	settingsPageHeading(c, pal, "快捷键", "修改后立即生效，自动保存在本机。Mac 使用 Command 代替 Ctrl。", busy, func() {
		if braunButton(c, pal, "shortcuts-reset-all", btnSecondary, "refresh", "恢复默认快捷键", false).Clicked() {
			for i := range p.shortcuts.specs {
				p.shortcuts.specs[i].Binding = p.shortcuts.specs[i].DefaultKey
			}
			p.shortcuts.dirty = true
			p.pushToast("已恢复全部默认快捷键（请点击保存）", state.ToastInfo)
		}
		if braunButton(c, pal, "shortcuts-save-all", btnPrimary, "check", "保存快捷键", false).Clicked() {
			p.shortcuts.dirty = false
			p.saveShortcutsAsync(p.shortcuts.specs, svc)
		}
	})

	// Search & status bar
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		braunFieldInput(c, pal, "shortcuts-search", "", "按动作名称、分组或按键组合过滤…", &p.shortcuts.search, false)
		braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("共 %d 项", len(p.shortcuts.specs)))
		if modifiedCount > 0 {
			braunPill(c, pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, fmt.Sprintf("已自定义 %d 项", modifiedCount))
		}
	})

	if !isAdv && hiddenDevCount > 0 && p.general.appProfile != "office" {
		stInlineNotice(c, pal, "shortcuts-adv-notice",
			fmt.Sprintf("已隐藏 %d 项开发与终端专属快捷键。", hiddenDevCount),
			"在高级配置中查看全部",
			func() { p.SetSettingsMode(SettingsModeAdvanced) },
		)
	}

	// Group shortcuts in exact order into clean Braun cards
	q := strings.ToLower(strings.TrimSpace(p.shortcuts.search))
	type scGroup struct {
		name  string
		index []int
	}
	var groups []scGroup
	groupPos := map[string]int{}
	for i := range p.shortcuts.specs {
		sp := p.shortcuts.specs[i]
		if !isAdv && isDeveloperOnlyShortcut(sp) && q == "" {
			continue
		}
		if q != "" {
			hay := strings.ToLower(sp.Label + " " + sp.Group + " " + sp.Binding + " " + sp.DefaultKey + " " + sp.Description)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		gName := firstNonEmpty(sp.Group, "其他")
		idx, ok := groupPos[gName]
		if !ok {
			idx = len(groups)
			groupPos[gName] = idx
			groups = append(groups, scGroup{name: gName})
		}
		groups[idx].index = append(groups[idx].index, i)
	}

	if len(groups) == 0 {
		braunCard(c, pal, "shortcuts-empty", "没有匹配的快捷键条目", "请尝试清除或修改上方过滤关键词。", nil, nil)
		return
	}

	for gi, grp := range groups {
		grp := grp
		braunCard(c, pal, fmt.Sprintf("sc-group-%d-%s", gi, grp.name), grp.name, "", nil, func() {
			for _, idx := range grp.index {
				sp := &p.shortcuts.specs[idx]
				normKey := strings.ToLower(strings.TrimSpace(sp.Binding))
				conflict := normKey != "" && bindingCounts[normKey] > 1
				isModified := strings.TrimSpace(sp.Binding) != strings.TrimSpace(sp.DefaultKey)

				borderCol := pal.Border
				if conflict {
					borderCol = st.dangerFg
				}
				ui.Row(c).
					Key("sc-row-"+sp.ID).
					FillWidth().
					Padding(10, 12).
					Gap(10).
					AlignItems(ui.Center).
					Radius(9).
					Background(st.inputBg).
					Border(1, borderCol).
					Children(func() {
						ui.Column(c).Grow(1).MinWidth(160).Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, sp.Label).FontSize(13).FontWeight(600).TextColor(pal.Ink)
								if conflict {
									braunPill(c, st.dangerBg, st.dangerFg, st.dangerBorder, nil, "按键冲突")
								}
							})
							ui.Text(c, sp.Description).FontSize(11.5).TextColor(pal.Muted)
						})

						// Tactile Braun <Kbd> keycap pill
						displayBinding := firstNonEmpty(sp.Binding, "未绑定")
						kbd := ui.Row(c).
							Height(26).
							Padding(0, 9).
							AlignItems(ui.Center).
							Radius(6).
							Background(st.keyBg).
							BorderWidth(1, 1, 2, 1).
							BorderColor(st.keyBorder).
							Shrink(0)
						kbd.InsetShadow(0, 1, 0, 0, st.keyHighlight).
							Shadow(0, 1, 2, 0, st.keyShadow)
						kbd.Children(func() {
							ui.Text(c, displayBinding).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(st.orangeBar).NoWrap()
						})

						well := ui.Row(c).
							Width(148).
							Height(30).
							Padding(0, 9).
							AlignItems(ui.Center).
							Radius(7).
							Background(st.paperBg).
							Border(1, pal.BorderStrong).
							Shrink(0)
						well.Children(func() {
							in := ui.TextInputBase(c.Key("sc-input-"+sp.ID), &sp.Binding).
								Grow(1).
								MinWidth(0).
								Font("monospace").
								FontSize(12).
								Bold().
								TextColor(pal.Ink).
								Placeholder(sp.DefaultKey).
								PlaceholderColor(pal.Subtle).
								Label("快捷键 " + sp.Label)
							if in.Changed() {
								p.shortcuts.dirty = true
							}
						})

						if braunAccessButton(c, pal, "sc-reset-"+sp.ID, btnSecondary, "refresh", "默认", "恢复默认 "+sp.Label, !isModified).Clicked() {
							sp.Binding = sp.DefaultKey
							p.shortcuts.dirty = true
						}
					})
			}
		})
	}
}
