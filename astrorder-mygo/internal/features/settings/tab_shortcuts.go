package settings

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type shortcutsTabState struct {
	specs             []api.ShortcutActionSpec
	search            string
	dirty             bool
	onShortcutsChange func(bindings map[string]string)
}

// canonicalWorkbenchShortcuts merges the core desktop/MyGo workbench hotkeys
// with the canonical Astrorder actions from api.DefaultShortcuts().
func canonicalWorkbenchShortcuts() []api.ShortcutActionSpec {
	priority := []api.ShortcutActionSpec{
		{ID: "quickHud", Label: "全局快捷浮窗 (Quick HUD)", Group: "全局", DefaultKey: "Alt+Space", Binding: "Alt+Space", Description: "在任意窗口随时呼出星序快捷指令浮窗。"},
		{ID: "startMeetingRecording", Label: "开始会议录音", Group: "全局", DefaultKey: "Ctrl+Alt+R", Binding: "Ctrl+Alt+R", Description: "随时一键发起或切换离线实时会议录音。"},
		{ID: "search", Label: "命令面板 / 全局搜索", Group: "通用", DefaultKey: "Ctrl+K", Binding: "Ctrl+K", Description: "打开命令面板，快速检索全部会话、项目、插件与命令。"},
		{ID: "newSession", Label: "新建会话", Group: "通用", DefaultKey: "Ctrl+N", Binding: "Ctrl+N", Description: "打开新建会话对话框。"},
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

// SetShortcutsChangeCallback registers a host callback invoked whenever shortcut
// bindings are saved or loaded so Workbench ui.Shortcut and OS global hotkeys reload live.
func (p *Page) SetShortcutsChangeCallback(fn func(bindings map[string]string)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.shortcuts.onShortcutsChange = fn
	p.mu.Unlock()
}

// SyncShortcutBindings applies externally hydrated shortcut overrides into the Shortcuts tab.
func (p *Page) SyncShortcutBindings(bindings map[string]string) {
	if p == nil || len(bindings) == 0 {
		return
	}
	specs := canonicalWorkbenchShortcuts()
	for i := range specs {
		if raw, ok := bindings[specs[i].ID]; ok {
			specs[i].Binding = strings.TrimSpace(raw)
		}
	}
	p.mu.Lock()
	p.inbox.shortcuts = specs
	p.inbox.hasShortcuts = true
	p.mu.Unlock()
	p.notifyAsync()
}

func (p *Page) emitShortcutBindings(bindings map[string]string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	fn := p.shortcuts.onShortcutsChange
	p.mu.Unlock()
	if fn == nil {
		return
	}
	cp := make(map[string]string, len(bindings))
	for k, v := range bindings {
		cp[k] = strings.TrimSpace(v)
	}
	fn(cp)
}

func (p *Page) loadShortcutsAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ps, err := p.client.GetPluginSettings(ctx)
		specs := canonicalWorkbenchShortcuts()
		bindings := make(map[string]string, len(specs))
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
		for _, sp := range specs {
			bindings[sp.ID] = strings.TrimSpace(sp.Binding)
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
		if err == nil {
			p.emitShortcutBindings(bindings)
		}
		p.notifyAsync()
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

func (p *Page) saveShortcutsAsync(specs []api.ShortcutActionSpec) {
	bindings := make(map[string]string, len(specs))
	for _, s := range specs {
		bindings[s.ID] = strings.TrimSpace(s.Binding)
	}
	// Apply live immediately to Workbench & OS global hotkeys so user sees instant effect.
	p.emitShortcutBindings(bindings)
	if p.client == nil {
		p.shortcuts.dirty = false
		p.setTabStatus(state.SettingsTabShortcuts, "", "快捷键已保存并立即生效")
		p.pushToast("快捷键配置已保存并立即生效", state.ToastSuccess)
		p.bumpUI()
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabShortcuts] = true
	p.mu.Unlock()
	p.bumpUI()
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
			p.inbox.tabNotice[state.SettingsTabShortcuts] = "快捷键配置已同步至服务端并实时生效"
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("快捷键配置已保存并实时生效", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) renderShortcutsTab(pal theme.Palette) {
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
	settingsPageHeading(pal, "快捷键", "修改后立即生效，自动保存在本机。Mac 使用 Command 代替 Ctrl。", busy, func() {
		braunButton(pal, "shortcuts-reset-all", btnSecondary, "refresh", "恢复默认快捷键", false).OnClick(func() {
			for i := range p.shortcuts.specs {
				p.shortcuts.specs[i].Binding = p.shortcuts.specs[i].DefaultKey
			}
			p.shortcuts.dirty = true
			p.pushToast("已恢复全部默认快捷键（请点击保存）", state.ToastInfo)
			p.bumpUI()
		})
		braunButton(pal, "shortcuts-save-all", btnPrimary, "check", "保存快捷键", false).OnClick(func() {
			p.shortcuts.dirty = false
			p.saveShortcutsAsync(p.shortcuts.specs)
		})
	})

	searchSig := ui.NewSignal(p.shortcuts.search)

	// Search & status bar
	ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
		braunFieldInput(pal, "shortcuts-search", "", "按动作名称、分组或按键组合过滤…", &p.shortcuts.search, false, func() {
			searchSig.Set(p.shortcuts.search)
		})
		braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("共 %d 项", len(p.shortcuts.specs)))
		if modifiedCount > 0 {
			braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, fmt.Sprintf("已自定义 %d 项", modifiedCount))
		}
	})

	if !isAdv && hiddenDevCount > 0 && p.general.appProfile != "office" {
		stInlineNotice(pal, "shortcuts-adv-notice",
			fmt.Sprintf("已隐藏 %d 项开发与终端专属快捷键。", hiddenDevCount),
			"在高级配置中查看全部",
			func() {
				p.SetSettingsMode(SettingsModeAdvanced)
				p.bumpUI()
			},
		)
	}

	// Group shortcuts in exact order into clean Braun cards (reacts to searchSig without losing search focus)
	ui.Dynamic(func() {
		q := strings.ToLower(strings.TrimSpace(searchSig.Get()))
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
			braunCard(pal, "shortcuts-empty", "没有匹配的快捷键条目", "请尝试清除或修改上方过滤关键词。", nil, nil)
			return
		}

		for gi, grp := range groups {
			grp := grp
			braunCard(pal, fmt.Sprintf("sc-group-%d-%s", gi, grp.name), grp.name, "", nil, func() {
				for _, idx := range grp.index {
					idx := idx
					sp := &p.shortcuts.specs[idx]
					normKey := strings.ToLower(strings.TrimSpace(sp.Binding))
					conflict := normKey != "" && bindingCounts[normKey] > 1

					borderCol := pal.Border
					if conflict {
						borderCol = st.dangerFg
					}
					ui.Row().
						Key("sc-row-"+sp.ID).
						Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Align(style.Center), style.Radius(9), style.Background(st.inputBg), style.BorderWidth(1), style.BorderColor(borderCol)).
						Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(160), style.Gap(2)).Children(func() {
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Text(sp.Label).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Ink))
									if conflict {
										braunPill(st.dangerBg, st.dangerFg, st.dangerBorder, nil, "按键冲突")
									}
								})
								ui.Text(sp.Description).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							})

							bindSig := ui.NewSignal(sp.Binding)

							// Tactile Braun <Kbd> keycap pill
							kbd := ui.Row().
								Style(
									style.Height(26), style.Padding(0, 9), style.Align(style.Center), style.Radius(6),
									style.Background(st.keyBg), style.BorderColor(st.keyBorder), style.NoShrink(true),
									style.BorderWidth(1, 1, 2, 1),
									style.Shadow(
										style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
										style.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
									),
								)
							kbd.Children(func() {
								ui.Text(func() string {
									return firstNonEmpty(bindSig.Get(), "未绑定")
								}).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(st.orangeBar), style.NoWrap(true))
							})

							well := ui.Row().
								Style(style.Width(148), style.Height(30), style.Padding(0, 9), style.Align(style.Center), style.Radius(7), style.Background(st.paperBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.NoShrink(true))
							well.Children(func() {
								in := ui.TextInputBase(bindSig).
									Placeholder(sp.DefaultKey).
									OnChange(func() {
										if idx < len(p.shortcuts.specs) {
											p.shortcuts.specs[idx].Binding = bindSig.Peek()
											p.shortcuts.dirty = true
											p.bumpInput()
										}
									})
								in.Key("sc-input-"+sp.ID).
									Style(style.Grow(1), style.MinWidth(0), style.Font("monospace"), style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
									Label("快捷键 " + sp.Label)
							})

							defaultKey := sp.DefaultKey
							braunAccessButton(pal, "sc-reset-"+sp.ID, btnSecondary, "refresh", "默认", "恢复默认 "+sp.Label, func() bool {
								return strings.TrimSpace(bindSig.Get()) == strings.TrimSpace(defaultKey)
							}).OnClick(func() {
								if idx < len(p.shortcuts.specs) {
									p.shortcuts.specs[idx].Binding = p.shortcuts.specs[idx].DefaultKey
									p.shortcuts.dirty = true
									p.bumpUI()
								}
							})
						})
				}
			})
		}
	})
}
