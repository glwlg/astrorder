package settings

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type aboutTabState struct {
	status         api.AppUpdateStatus
	repo           string
	downloadMirror string
	autoCheck      bool
	includePre     bool
	showSourceCfg  bool
}

// BuildTargetLabel returns the exact human-readable build target label:
// "Browser WASM" | "Desktop Hybrid" | "Desktop Pure".
func BuildTargetLabel() string {
	if runtime.GOOS == "js" {
		return "Browser WASM"
	}
	if bridge.HybridBuild {
		return "Desktop Hybrid"
	}
	return "Desktop Pure"
}

func buildTargetDescription() string {
	switch BuildTargetLabel() {
	case "Browser WASM":
		return "WebGL2 原生渲染引擎运行于浏览器沙箱，零安装包部署"
	case "Desktop Hybrid":
		return "GPU 原生桌面壳 + 按需惰性 WebView 宿主（启动 0 浏览器内核进程）"
	default:
		return "纯原生零 WebView2 构建（极致轻量内存，重型视图外部浏览器直达）"
	}
}

func (p *Page) initAboutDefaults() {
	p.about = aboutTabState{
		status: api.AppUpdateStatus{
			CurrentVersion: "0.2.0",
			Platform:       runtime.GOOS,
			Arch:           runtime.GOARCH,
			Config: api.AppUpdateConfig{
				Repo:      "glwlg/astrorder",
				AutoCheck: true,
			},
		},
		repo:      "glwlg/astrorder",
		autoCheck: true,
	}
}

func (p *Page) loadAboutAsync(svc ui.Services) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := p.client.GetUpdateStatus(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabAbout] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabAbout] = "获取版本与更新状态失败：" + err.Error()
		} else {
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			delete(p.inbox.tabErr, state.SettingsTabAbout)
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) drainAboutLocked() {
	if !p.inbox.hasUpdateStatus {
		return
	}
	p.inbox.hasUpdateStatus = false
	p.about.status = p.inbox.updateStatus
	p.about.repo = firstNonEmpty(p.inbox.updateStatus.Config.Repo, "glwlg/astrorder")
	p.about.downloadMirror = p.inbox.updateStatus.Config.DownloadMirror
	p.about.autoCheck = p.inbox.updateStatus.Config.AutoCheck
	p.about.includePre = p.inbox.updateStatus.Config.IncludePrerelease
}

func (p *Page) checkUpdatesAsync(svc ui.Services) {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabAbout, "", "离线模式：当前已是本地构建版本")
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabAbout] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := p.client.CheckForUpdates(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabAbout] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabAbout] = "检查更新失败：" + err.Error()
		} else {
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			if st.UpdateAvailable {
				p.inbox.tabNotice[state.SettingsTabAbout] = "发现可用新版本"
			} else {
				p.inbox.tabNotice[state.SettingsTabAbout] = "当前已是最新版本"
			}
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) downloadUpdateAsync(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabAbout] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st, err := p.client.DownloadUpdate(ctx)
		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabAbout] = false
		if err != nil {
			p.inbox.tabErr[state.SettingsTabAbout] = "下载更新失败：" + err.Error()
		} else {
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			p.inbox.tabNotice[state.SettingsTabAbout] = "已触发更新包下载"
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) saveUpdateConfigAsync(cfg api.AppUpdateConfig, svc ui.Services) {
	if p.client == nil {
		p.about.status.Config = cfg
		p.pushToast("更新配置已保存", state.ToastSuccess)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := p.client.SaveUpdateConfig(ctx, cfg)
		p.mu.Lock()
		if err != nil {
			p.inbox.tabErr[state.SettingsTabAbout] = "保存更新配置失败：" + err.Error()
		} else {
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			p.inbox.tabNotice[state.SettingsTabAbout] = "更新源配置已保存"
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) renderAboutTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabAbout)
	toks := tokensFor(pal)
	st := p.about.status
	ver := strings.TrimPrefix(firstNonEmpty(st.CurrentVersion, "0.2.0"), "v")
	target := BuildTargetLabel()
	plat := fmt.Sprintf("%s/%s", firstNonEmpty(st.Platform, runtime.GOOS), firstNonEmpty(st.Arch, runtime.GOARCH))
	repo := firstNonEmpty(p.about.repo, "glwlg/astrorder")
	releasesURL := "https://github.com/" + repo + "/releases"

	// 1:1 WebView heading (AboutSettingsPage.tsx)
	settingsPageHeading(c, pal, "关于与更新", "查看当前星序版本、运行环境、构建信息与 GitHub Releases 在线自更新", busy, func() {
		if braunButton(c, pal, "about-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabAbout, svc, true)
		}
	})

	// 1. .st-about-hero card (52x52 brand mark + version/target/platform badges)
	braunCard(c, pal, "about-hero-card", "", "", nil, func() {
		ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
			ui.Box(c).
				Size(52, 52).
				Radius(14).
				Background(toks.inputBg).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				Children(func() {
					if logo := theme.BrandLogo(pal.Dark); logo != nil {
						ui.Image(c, logo).Size(36, 36).Fit(ui.Contain).Radius(8)
					} else if svg := theme.Icon("orbit"); svg != nil {
						ui.Icon(c, svg).FontSize(26).TextColor(toks.orangeBar)
					}
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "星序 Astrorder").FontSize(18).Bold().TextColor(pal.Ink)
					dot := toks.okFg
					braunPill(c, toks.okBg, toks.okFg, toks.okBorder, &dot, "v"+ver)
					braunPill(c, pal.OrangeSoft, toks.orangeBar, toks.orangeBar, nil, target)
					braunPill(c, toks.inputBg, pal.Muted, pal.Border, nil, plat)
					if st.Packaged {
						braunPill(c, toks.inputBg, pal.Muted, pal.Border, nil, "正式发行版")
					}
				})
				ui.Text(c, buildTargetDescription()).FontSize(12.5).TextColor(pal.Muted)
			})

			ui.Row(c).Gap(6).Shrink(0).Children(func() {
				if braunButton(c, pal, "about-copy-info", btnSecondary, "copy", "复制版本信息", false).Clicked() {
					info := fmt.Sprintf("Astrorder v%s\nBuild Target: %s\nPlatform: %s\nCommit: %s\nRepo: %s", ver, target, plat, firstNonEmpty(st.Commit, "dev"), repo)
					svc.WriteClipboard(info)
					p.pushToast("已复制版本与构建信息", state.ToastSuccess)
				}
				if braunButton(c, pal, "about-open-releases", btnSecondary, "external-link", "GitHub 仓库", false).Clicked() {
					_ = bridge.OpenExternal(releasesURL, svc)
				}
			})
		})

		if st.DaemonUpdatePending {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				braunBanner(c, pal, "about-daemon-pending", "warn", firstNonEmpty(st.DaemonUpdateMessage, "小内核存在已暂存的新版本，请通过系统托盘「小内核 → 更新小内核」或点击下方按钮手动激活。"))
				if p.cb.OnUpdateDaemon != nil {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						if braunButton(c, pal, "about-activate-daemon", btnAccent, "refresh", "立即更新小内核", false).Clicked() {
							p.cb.OnUpdateDaemon()
						}
					})
				}
			})
		}
	})

	// 2. 在线更新 (GitHub Releases) — AppUpdateCard.tsx
	braunCard(c, pal, "about-update-card", "在线更新 (GitHub Releases)", "自动检测新版本发行包、查看发布说明并管理更新镜像源（/api/v1/services/updates/*）", func() {
		srcLbl := "更新源"
		if p.about.showSourceCfg {
			srcLbl = "收起更新源"
		}
		if braunButton(c, pal, "about-toggle-src", btnSecondary, "sliders", srcLbl, false).Clicked() {
			p.about.showSourceCfg = !p.about.showSourceCfg
		}
		if braunButton(c, pal, "about-check-updates", btnPrimary, "refresh", "检查更新", false).Clicked() {
			p.checkUpdatesAsync(svc)
		}
		if st.UpdateAvailable {
			if braunButton(c, pal, "about-download-update", btnAccent, "download", "下载新版本", false).Clicked() {
				p.downloadUpdateAsync(svc)
			}
		}
	}, func() {
		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if st.UpdateAvailable {
				dot := toks.orangeBar
				relVer := "新版本"
				if st.Release != nil && st.Release.Version != "" {
					relVer = "v" + strings.TrimPrefix(st.Release.Version, "v")
				}
				braunPill(c, pal.OrangeSoft, toks.orangeBar, toks.orangeBar, &dot, "发现更新: "+relVer)
			} else {
				dot := toks.okFg
				braunPill(c, toks.okBg, toks.okFg, toks.okBorder, &dot, "当前已是最新版本")
			}
			if st.LastCheckedAt != "" {
				braunPill(c, toks.inputBg, pal.Subtle, pal.Border, nil, "上次检查: "+st.LastCheckedAt)
			}
			if st.Download.State != "" && st.Download.State != "idle" {
				braunPill(c, pal.BlueSoft, pal.Blue, pal.Blue, nil, fmt.Sprintf("下载状态: %s (%.0f%%)", st.Download.State, st.Download.Percent))
			}
		})
		if st.CheckError != "" {
			braunBanner(c, pal, "about-check-err", "error", st.CheckError)
		}

		if p.about.showSourceCfg {
			ui.Column(c).
				Key("about-source-cfg-box").
				FillWidth().
				Padding(12, 14).
				Gap(10).
				Radius(9).
				Background(toks.inputBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Row(c).FillWidth().Wrap().Gap(10).AlignItems(ui.End).Children(func() {
						braunFieldInput(c, pal, "about-repo", "GitHub 仓库", "glwlg/astrorder", &p.about.repo, false)
						braunFieldInput(c, pal, "about-mirror", "下载镜像前缀（可选）", "https://ghproxy.example/", &p.about.downloadMirror, false)
						if braunButton(c, pal, "about-save-cfg", btnSecondary, "check", "保存更新配置", false).Clicked() {
							p.saveUpdateConfigAsync(api.AppUpdateConfig{
								Repo:              strings.TrimSpace(p.about.repo),
								DownloadMirror:    strings.TrimSpace(p.about.downloadMirror),
								AutoCheck:         p.about.autoCheck,
								IncludePrerelease: p.about.includePre,
							}, svc)
						}
					})
					ui.Row(c).FillWidth().Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "启动时自动检查更新").FontSize(12).TextColor(pal.Muted)
							if braunSwitch(c, pal, "about-autocheck", "自动检查更新", p.about.autoCheck, false) {
								p.about.autoCheck = !p.about.autoCheck
							}
						})
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "包含预发布版本 (Prerelease)").FontSize(12).TextColor(pal.Muted)
							if braunSwitch(c, pal, "about-prerelease", "包含预发布版本", p.about.includePre, false) {
								p.about.includePre = !p.about.includePre
							}
						})
					})
				})
		}

		// Changelog Viewer (ui/markdown)
		changelogTitle := "更新日志 (Changelog)"
		changelogMD := "## 星序原生工作台\n\n- **Braun ET66 原生界面**：全量 13 标签页设置工作台与插件中心原生化，完整适配浅色与深色模式。\n- **多端统一架构**：覆盖 Windows、macOS、iOS 与浏览器 WebAssembly 统一工作台体验。\n- **内置性能遥测**：`perf.Collector` 实时统计 Frame P50/P95/Max、Jank 比例、WorkingSet 与 Goroutines。"
		if st.Release != nil && strings.TrimSpace(st.Release.Notes) != "" {
			changelogTitle = fmt.Sprintf("发布说明 · %s", firstNonEmpty(st.Release.Name, st.Release.Tag, st.Release.Version))
			changelogMD = st.Release.Notes
		}
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Text(c, changelogTitle).FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
			ui.Box(c).
				Key("about-changelog-md").
				FillWidth().
				Padding(12, 14).
				Radius(9).
				Background(toks.inputBg).
				Border(1, pal.Border).
				Children(func() {
					markdown.View(c, changelogMD, &p.mdOpts)
				})
		})
	})

	// 3. 版本与运行环境 (compact st-setting-row list matching AboutSettingsPage.tsx)
	stSectionBlock(c, pal, "about-env-section", "版本与运行环境", "当前客户端构建元数据与自更新支持详情", nil, func() {
		selfUpdateText := "已就绪"
		if !st.Packaged {
			selfUpdateText = "源码开发构建（手动更新）"
		}
		rows := []struct {
			key   string
			label string
			val   string
			mono  bool
		}{
			{"ver", "当前版本", "v" + ver, true},
			{"target", "构建目标", target, false},
			{"commit", "代码提交 (Commit)", firstNonEmpty(st.Commit, "dev"), true},
			{"date", "构建时间", firstNonEmpty(st.BuildDate, "本地开发构建"), true},
			{"plat", "系统平台与架构", plat, true},
			{"selfupd", "在线自更新状态", selfUpdateText, false},
		}
		for _, r := range rows {
			r := r
			stSettingRow(c, pal, "about-env-"+r.key, r.label, "", true, func() {
				t := ui.Text(c, r.val).FontSize(12.5).TextColor(pal.Ink).NoWrap()
				if r.mono {
					t.Font("monospace")
				}
			})
		}
		stSettingRow(c, pal, "about-env-releases", "发行记录与安装包", releasesURL, true, func() {
			if braunButton(c, pal, "about-env-open-rel", btnSecondary, "external-link", "打开发行页", false).Clicked() {
				_ = bridge.OpenExternal(releasesURL, svc)
			}
		})
	})
}
