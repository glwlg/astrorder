package settings

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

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

	// Compression rules config (persisted under configs["command-compression"])
	enabled      bool
	profile      string // balanced | aggressive | conservative
	maxLines     string
	excludeGlobs string
}

func (p *Page) initRTKDefaults() {
	p.rtk = rtkTabState{
		targetID:     "local",
		days:         30,
		enabled:      true,
		profile:      "balanced",
		maxLines:     "120",
		excludeGlobs: "git diff, go test -v",
		envs:         []api.EnvironmentInfo{{ID: "local", Name: "本机", Kind: "local"}},
	}
}

func (p *Page) loadRTKAsync(svc ui.Services) {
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
			p.inbox.hasPlugins = true
		}
		p.mu.Unlock()
		svc.Invalidate()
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
	if p.plugins.pluginSettings.Enabled != nil {
		if flag, ok := p.plugins.pluginSettings.Enabled["command-compression"]; ok {
			p.rtk.enabled = flag
		}
	}
	if cfg, ok := p.plugins.pluginSettings.Configs["command-compression"]; ok && cfg != nil {
		if prof := mapString(cfg, "profile"); prof != "" {
			p.rtk.profile = prof
		}
		if ml := mapString(cfg, "max_lines"); ml != "" {
			p.rtk.maxLines = ml
		}
		if ex := mapString(cfg, "exclude_patterns"); ex != "" {
			p.rtk.excludeGlobs = ex
		}
	}
}

func (p *Page) saveRTKRulesAsync(svc ui.Services) {
	enabled := p.rtk.enabled
	profile := p.rtk.profile
	maxLines := strings.TrimSpace(p.rtk.maxLines)
	excludes := strings.TrimSpace(p.rtk.excludeGlobs)

	if p.store != nil {
		p.store.SetPluginEnabled("command-compression", enabled)
	}
	if p.client == nil {
		p.setTabStatus(state.SettingsTabRTK, "", "RTK 压缩规则已更新")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := p.client.UpdatePluginSettings(ctx, api.PluginSettingsPatch{
			Enabled: map[string]bool{"command-compression": enabled},
			Configs: map[string]map[string]any{
				"command-compression": {
					"provider":         "rtk",
					"profile":          profile,
					"max_lines":        maxLines,
					"exclude_patterns": excludes,
				},
			},
		})
		if err != nil {
			p.setTabStatus(state.SettingsTabRTK, "保存 RTK 压缩规则失败："+err.Error(), "")
		} else {
			p.setTabStatus(state.SettingsTabRTK, "", "RTK 压缩规则已保存")
			p.pushToast("RTK 压缩规则已保存", state.ToastSuccess)
		}
		svc.Invalidate()
	}()
}

func (p *Page) renderRTKTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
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
	settingsPageHeading(c, pal, "命令输出压缩", "压缩 Agent 读取的命令输出，减少上下文中的冗余内容（RTK · /api/v1/rtk）", busy, func() {
		if next, changed := braunSegmented(c, pal, "rtk-days-seg", []segOption{
			{Value: "7", Label: "7 天"},
			{Value: "30", Label: "30 天"},
			{Value: "90", Label: "90 天"},
		}, fmt.Sprintf("%d", p.rtk.days)); changed {
			switch next {
			case "7":
				p.rtk.days = 7
			case "90":
				p.rtk.days = 90
			default:
				p.rtk.days = 30
			}
			p.ensureTabLoaded(state.SettingsTabRTK, svc, true)
		}
		if st.Installed {
			if braunButton(c, pal, "rtk-upgrade-btn", btnSecondary, "refresh", "升级 RTK", p.client == nil).Clicked() {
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
					svc.Invalidate()
				}()
			}
		} else {
			if braunButton(c, pal, "rtk-install-btn", btnAccent, "download", "安装 RTK", p.client == nil).Clicked() {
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
					svc.Invalidate()
				}()
			}
		}
	})

	// 1. Environment selector + RTK status & 3 KPI metrics
	braunCard(c, pal, "rtk-metrics-card", "每日节省与压缩概览", fmt.Sprintf("近 %d 天通过 RTK 拦截压缩的 Token 与命令行执行统计", p.rtk.days), func() {
		dot := pal.Subtle
		lbl := "未安装"
		if st.Installed {
			dot = toks.okFg
			lbl = "已安装 " + firstNonEmpty(st.Version, "")
		}
		braunPill(c, toks.inputBg, pal.Ink, pal.Border, &dot, strings.TrimSpace(lbl))
	}, func() {
		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if next, changed := braunSegmented(c, pal, "rtk-env-seg", envOpts, p.rtk.targetID); changed {
				p.rtk.targetID = next
				p.ensureTabLoaded(state.SettingsTabRTK, svc, true)
			}
			if st.Path != "" {
				ui.Text(c, st.Path).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine().TruncateMiddle()
			}
		})

		if st.Error != "" {
			braunBanner(c, pal, "rtk-status-err", "warn", st.Error)
		}

		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunMetricCard(c, pal, "rtk-m-saved", "估算节省", fmt.Sprintf("%.0f", savedTokens), fmt.Sprintf("近 %d 天节省 Token", p.rtk.days), toks.okFg)
			braunMetricCard(c, pal, "rtk-m-cmds", "处理命令", fmt.Sprintf("%.0f", totalCmds), "经过 RTK 过滤执行的命令", pal.Ink)
			braunMetricCard(c, pal, "rtk-m-pct", "输出减少", fmt.Sprintf("%.1f%%", savingsPct), "平均输出体积压缩率", toks.orangeBar)
		})
	})

	// 2. AGENT section (per-Agent hooks)
	braunCard(c, pal, "rtk-agents-card", "AGENT 压缩开关", "按 Agent 控制命令输出压缩钩子的启用状态（仅对新启动的命令生效）", nil, func() {
		braunRow(c, pal, "rtk-master-toggle", "启用命令输出压缩功能", "总开关控制 RTK 插件在工作台中的激活状态", func() {
			if braunSwitch(c, pal, "rtk-master-sw", "启用 RTK 总开关", p.rtk.enabled, false) {
				p.rtk.enabled = !p.rtk.enabled
				p.saveRTKRulesAsync(svc)
			}
		})

		if len(st.Agents) == 0 {
			ui.Text(c, "尚未检测到支持 RTK 钩子的 Agent 进程；安装 RTK 后刷新即可发现。").
				FontSize(12).TextColor(pal.Subtle)
		} else {
			for i, ag := range st.Agents {
				ag := ag
				ui.Row(c).
					Key(fmt.Sprintf("rtk-ag-%d-%s", i, ag.Agent)).
					FillWidth().
					Padding(10, 12).
					Gap(10).
					AlignItems(ui.Center).
					Radius(9).
					Background(toks.inputBg).
					Border(1, pal.Border).
					Children(func() {
						if bmp := theme.AgentBrandBitmap(ag.Agent, pal.Dark); bmp != nil {
							ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Shrink(0)
						}
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, ag.Agent).FontSize(13).FontWeight(600).TextColor(pal.Ink)
							ui.Text(c, firstNonEmpty(ag.Detail, "控制该 Agent 的命令输出自动压缩")).FontSize(11.5).TextColor(pal.Muted)
						})
						if braunSwitch(c, pal, "rtk-ag-sw-"+ag.Agent, "RTK 开关 "+ag.Agent, ag.Enabled, !st.Installed || p.client == nil) {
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
								svc.Invalidate()
							}()
						}
					})
			}
		}
	})

	// 3. Compression Rules Configuration
	braunCard(c, pal, "rtk-rules-card", "压缩策略与排除规则", "调整命令行输出折叠策略、保留行数上限及跳过压缩的命令白名单", func() {
		if braunButton(c, pal, "rtk-save-rules", btnPrimary, "check", "保存压缩规则", false).Clicked() {
			p.saveRTKRulesAsync(svc)
		}
	}, func() {
		braunRow(c, pal, "rtk-profile-row", "压缩强度模式", "平衡模式保留关键报错与尾部摘要；激进模式最大化节省 Token", func() {
			if next, changed := braunSegmented(c, pal, "rtk-profile-seg", []segOption{
				{Value: "conservative", Label: "保守"},
				{Value: "balanced", Label: "平衡"},
				{Value: "aggressive", Label: "激进"},
			}, p.rtk.profile); changed {
				p.rtk.profile = next
			}
		})
		ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
			braunFieldInput(c, pal, "rtk-max-lines", "单次输出最大保留行数", "120", &p.rtk.maxLines, false)
			braunFieldInput(c, pal, "rtk-excludes", "跳过压缩命令（逗号分隔）", "git diff, go test -v", &p.rtk.excludeGlobs, false)
		})
	})

	// Footer disclaimer matching RtkSettingsPage.tsx
	ui.Text(c, "说明：RTK 节省数据基于命令行输出前后字符估算，不同模型的分词比例可能存在小幅差异；开关变更仅对后续新命令生效。").
		FontSize(11.5).
		LineHeight(1.5).
		TextColor(pal.Subtle).
		Padding(2, 4)
}
