package settings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type rtkTabState struct {
	targetID string
	days     int
	status   api.RTKStatus
	envs     []api.EnvironmentInfo

	// Command-compression plugin toggle state (persisted via PUT /api/v1/plugins/settings).
	// dirty/syncedVersion prevent drainRTKLocked() from clobbering in-flight local edits on every frame.
	enabled       bool
	dirty         bool
	saving        bool
	syncedVersion uint64
}

func (p *Page) initRTKDefaults() {
	enabled := true
	if p.store != nil {
		enabled = p.store.IsPluginEnabled("command-compression")
	}
	p.rtk = rtkTabState{
		targetID: "local",
		days:     30,
		enabled:  enabled,
		envs:     []api.EnvironmentInfo{{ID: "local", Name: "本机", Kind: "local"}},
	}
}

func (p *Page) loadRTKAsync() {
	targetID := firstNonEmpty(p.rtk.targetID, "local")
	days := p.rtk.days
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			st    api.RTKStatus
			stErr error
			envs  []api.EnvironmentInfo
			ps    api.PluginSettingsView
			psErr error
		)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			st, stErr = p.client.GetRTKStatus(ctx, targetID, days)
		}()
		go func() {
			defer wg.Done()
			envs, _ = p.client.ListEnvironments(ctx)
		}()
		go func() {
			defer wg.Done()
			ps, psErr = p.client.GetPluginSettings(ctx)
		}()
		wg.Wait()

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabRTK] = false
		if stErr != nil {
			p.inbox.tabErr[state.SettingsTabRTK] = "读取 RTK 状态失败：" + stErr.Error()
		} else {
			p.inbox.rtkStatus = st
			p.inbox.hasRTK = true
			delete(p.inbox.tabErr, state.SettingsTabRTK)
		}
		if len(envs) > 0 {
			p.inbox.rtkEnvs = envs
			p.inbox.hasRTKEnvs = true
		}
		if psErr == nil {
			p.inbox.pluginSettings = ps
			p.inbox.hasPluginSettings = true
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) drainRTKLocked() {
	if p.inbox.hasRTK {
		p.inbox.hasRTK = false
		p.rtk.status = p.inbox.rtkStatus
	}
	if p.inbox.hasRTKEnvs {
		p.inbox.hasRTKEnvs = false
		p.rtk.envs = append([]api.EnvironmentInfo(nil), p.inbox.rtkEnvs...)
	}
	if p.inbox.hasRTKSaved {
		p.inbox.hasRTKSaved = false
		p.rtk.saving = false
		p.rtk.dirty = false
		if p.inbox.rtkSaveFailed {
			p.rtk.enabled = p.inbox.rtkRollbackVal
		}
		p.inbox.rtkSaveFailed = false
	}
	// Only hydrate RTK enabled state when a fresh plugin settings snapshot was applied
	// (syncedVersion changed) AND the user has no unsaved/in-flight edit — never overwrite
	// local state unconditionally on every drainAsync() frame.
	if !p.rtk.dirty && !p.rtk.saving && p.plugins.settingsVersion != p.rtk.syncedVersion {
		p.rtk.syncedVersion = p.plugins.settingsVersion
		if p.plugins.pluginSettings.Enabled != nil {
			if flag, ok := p.plugins.pluginSettings.Enabled["command-compression"]; ok {
				p.rtk.enabled = flag
			}
		}
	}
}

func (p *Page) saveRTKEnabledAsync(nextEnabled bool) {
	prevEnabled := p.rtk.enabled
	p.rtk.enabled = nextEnabled
	p.rtk.dirty = true
	p.rtk.saving = true
	if p.plugins.pluginSettings.Enabled == nil {
		p.plugins.pluginSettings.Enabled = map[string]bool{}
	}
	p.plugins.pluginSettings.Enabled["command-compression"] = nextEnabled
	if p.store != nil {
		p.store.SetPluginEnabled("command-compression", nextEnabled)
	}
	if p.client == nil {
		p.rtk.dirty = false
		p.rtk.saving = false
		p.setTabStatus(state.SettingsTabRTK, "", "RTK 命令输出压缩开关已更新")
		p.bumpUI()
		return
	}
	p.bumpUI()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Enabled: map[string]bool{"command-compression": nextEnabled},
		})
		p.mu.Lock()
		p.inbox.hasRTKSaved = true
		if err != nil {
			p.inbox.rtkSaveFailed = true
			p.inbox.rtkRollbackVal = prevEnabled
			p.inbox.pluginRollbacks["command-compression"] = prevEnabled
			if p.store != nil {
				p.store.SetPluginEnabled("command-compression", prevEnabled)
			}
			p.inbox.tabErr[state.SettingsTabRTK] = "保存 RTK 开关失败：" + err.Error()
		} else {
			p.inbox.rtkSaveFailed = false
			p.inbox.pluginSettings = saved
			p.inbox.hasPluginSettings = true
			delete(p.inbox.tabErr, state.SettingsTabRTK)
			p.inbox.tabNotice[state.SettingsTabRTK] = "RTK 命令输出压缩开关已保存"
		}
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) renderRTKTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabRTK)
	toks := tokensFor(pal)
	st := p.rtk.status
	stats := st.Stats
	summary := mapSubMap(stats, "summary")
	if summary == nil {
		summary = stats
	}
	savedTokens, _ := mapFloat(summary, "total_saved", "saved_tokens")
	totalCmds, _ := mapFloat(summary, "total_commands", "commands")
	savingsPct, _ := mapFloat(summary, "avg_savings_pct", "savings_pct")

	envOpts := make([]segOption, 0, len(p.rtk.envs))
	for _, e := range p.rtk.envs {
		envOpts = append(envOpts, segOption{Value: e.ID, Label: firstNonEmpty(e.Name, e.ID)})
	}
	if len(envOpts) == 0 {
		envOpts = append(envOpts, segOption{Value: "local", Label: "本机"})
	}

	// 1:1 WebView heading (RtkSettingsPage.tsx)
	settingsPageHeading(pal, "命令输出压缩", "压缩 Agent 读取的命令输出，减少上下文中的冗余内容（RTK · /api/v1/rtk）", busy, func() {
		braunSegmented(pal, "rtk-days-seg", []segOption{
			{Value: "7", Label: "7 天"},
			{Value: "30", Label: "30 天"},
			{Value: "90", Label: "90 天"},
		}, fmt.Sprintf("%d", p.rtk.days), func(next string) {
			switch next {
			case "7":
				p.rtk.days = 7
			case "90":
				p.rtk.days = 90
			default:
				p.rtk.days = 30
			}
			p.ensureTabLoaded(state.SettingsTabRTK, true)
			p.bumpUI()
		})
		if st.Installed {
			braunButton(pal, "rtk-upgrade-btn", btnSecondary, "refresh", "升级 RTK", p.client == nil).OnClick(func() {
				tid := p.rtk.targetID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					res, err := p.client.UpgradeRTK(ctx, tid)
					if err != nil {
						p.setTabStatus(state.SettingsTabRTK, "升级 RTK 失败："+err.Error(), "")
					} else {
						p.mu.Lock()
						p.inbox.rtkStatus = res
						p.inbox.hasRTK = true
						p.inbox.tabNotice[state.SettingsTabRTK] = "RTK 升级完成"
						p.mu.Unlock()
					}
					p.notifyAsync()
				}()
			})
		} else {
			braunButton(pal, "rtk-install-btn", btnAccent, "download", "安装 RTK", p.client == nil).OnClick(func() {
				tid := p.rtk.targetID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
					defer cancel()
					res, err := p.client.InstallRTK(ctx, tid)
					if err != nil {
						p.setTabStatus(state.SettingsTabRTK, "安装 RTK 失败："+err.Error(), "")
					} else {
						p.mu.Lock()
						p.inbox.rtkStatus = res
						p.inbox.hasRTK = true
						p.inbox.tabNotice[state.SettingsTabRTK] = "RTK 安装成功"
						p.mu.Unlock()
					}
					p.notifyAsync()
				}()
			})
		}
	})

	// 1. Environment selector + RTK status & 3 KPI metrics
	braunCard(pal, "rtk-metrics-card", "每日节省与压缩概览", fmt.Sprintf("近 %d 天通过 RTK 拦截压缩的 Token 与命令行执行统计", p.rtk.days), func() {
		dot := pal.Subtle
		lbl := "未安装"
		if st.Installed {
			dot = toks.okFg
			lbl = "已安装 " + firstNonEmpty(st.Version, "")
		}
		braunPill(toks.inputBg, pal.Ink, pal.Border, &dot, strings.TrimSpace(lbl))
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			braunSegmented(pal, "rtk-env-seg", envOpts, p.rtk.targetID, func(next string) {
				p.rtk.targetID = next
				p.ensureTabLoaded(state.SettingsTabRTK, true)
				p.bumpUI()
			})
			if st.Path != "" {
				ui.Text(st.Path).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle), s.SingleLine(true)).TruncateMiddle()
			}
		})

		if st.Error != "" {
			braunBanner(pal, "rtk-status-err", "warn", st.Error)
		}

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
			braunMetricCard(pal, "rtk-m-saved", "估算节省", fmt.Sprintf("%.0f", savedTokens), fmt.Sprintf("近 %d 天节省 Token", p.rtk.days), toks.okFg)
			braunMetricCard(pal, "rtk-m-cmds", "处理命令", fmt.Sprintf("%.0f", totalCmds), "经过 RTK 过滤执行的命令", pal.Ink)
			braunMetricCard(pal, "rtk-m-pct", "输出减少", fmt.Sprintf("%.1f%%", savingsPct), "平均输出体积压缩率", toks.orangeBar)
		})
	})

	// 2. AGENT section (per-Agent hooks + real plugin enable toggle)
	braunCard(pal, "rtk-agents-card", "AGENT 压缩开关", "按 Agent 控制命令输出压缩钩子的启用状态（仅对新启动的命令生效）", nil, func() {
		braunRow(pal, "rtk-master-toggle", "启用命令输出压缩功能", "总开关控制 RTK 插件（command-compression）在工作台中的激活状态", func() {
			braunSwitch(pal, "rtk-master-sw", "启用 RTK 总开关", p.rtk.enabled, p.rtk.saving, func() {
				p.saveRTKEnabledAsync(!p.rtk.enabled)
			})
		})

		visibleAgents := make([]api.RTKAgentStatus, 0, len(st.Agents))
		for _, ag := range st.Agents {
			if p.store != nil && !p.store.IsAgentKindEnabled(ag.Agent) {
				continue
			}
			visibleAgents = append(visibleAgents, ag)
		}

		if len(visibleAgents) == 0 {
			ui.Text("尚未检测到支持 RTK 钩子的已启用 Agent 进程；安装 RTK 后刷新即可发现。").
				Style(s.FontSize(12), s.TextColor(pal.Subtle))
		} else {
			for i, ag := range visibleAgents {
				ag := ag
				ui.Row().
					Key(fmt.Sprintf("rtk-ag-%d-%s", i, ag.Agent)).
					Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.Radius(9), s.Background(toks.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
					Children(func() {
						if bmp := theme.AgentBrandBitmap(ag.Agent, pal.Dark); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(s.Width(18), s.Height(18), s.NoShrink(true))
						}
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text(ag.Agent).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Ink))
							ui.Text(firstNonEmpty(ag.Detail, "控制该 Agent 的命令输出自动压缩")).Style(s.FontSize(11.5), s.TextColor(pal.Muted))
						})
						braunSwitch(pal, "rtk-ag-sw-"+ag.Agent, "RTK 开关 "+ag.Agent, ag.Enabled, !st.Installed || p.client == nil, func() {
							next := !ag.Enabled
							tid := p.rtk.targetID
							go func() {
								ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
								defer cancel()
								res, err := p.client.SetRTKAgentEnabled(ctx, tid, ag.Agent, next)
								if err != nil {
									p.setTabStatus(state.SettingsTabRTK, "切换 Agent RTK 失败："+err.Error(), "")
								} else {
									p.mu.Lock()
									p.inbox.rtkStatus = res
									p.inbox.hasRTK = true
									p.mu.Unlock()
								}
								p.notifyAsync()
							}()
						})
					})
			}
		}
	})

	// Footer disclaimer matching RtkSettingsPage.tsx (no unconsumed fake strategy sliders/inputs)
	ui.Text("说明：RTK 节省数据来自所选环境当前用户的 RTK 记录，基于命令行输出前后字符估算；具体折叠规则由 RTK 可执行程序按 Agent 钩子自动管理，开关变更仅对后续新命令生效。").
		Style(s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(pal.Subtle), s.Padding(2, 4))
}
