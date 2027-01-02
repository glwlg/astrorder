package settings

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	armApply       bool
	applying       bool
	applyErr       string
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

func isActiveUpdateDownloadState(st string) bool {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case "downloading", "verifying", "applying":
		return true
	default:
		return false
	}
}

func formatUpdateBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
	)
	f := float64(n)
	switch {
	case f >= gb:
		return fmt.Sprintf("%.2f GB", f/gb)
	case f >= mb:
		return fmt.Sprintf("%.1f MB", f/mb)
	case f >= kb:
		return fmt.Sprintf("%.0f KB", f/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func updateDownloadStateLabel(dl api.AppUpdateDownloadState) string {
	switch strings.ToLower(strings.TrimSpace(dl.State)) {
	case "downloading":
		if dl.TotalBytes > 0 {
			return fmt.Sprintf("正在下载 %.0f%% (%s / %s)", dl.Percent, formatUpdateBytes(dl.DownloadedBytes), formatUpdateBytes(dl.TotalBytes))
		}
		return fmt.Sprintf("正在下载 %.0f%%", dl.Percent)
	case "verifying":
		return "正在校验安装包 SHA-256…"
	case "ready":
		if dl.Version != "" {
			return "已下载并校验通过 v" + strings.TrimPrefix(dl.Version, "v")
		}
		return "更新包已下载并校验通过"
	case "applying":
		return "正在应用更新并重启主服务…"
	case "error":
		return "更新下载失败"
	default:
		return dl.State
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

func (p *Page) loadAboutAsync() {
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
		if err == nil && isActiveUpdateDownloadState(st.Download.State) {
			p.pollUpdateStatusAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) drainAboutLocked() {
	if p.inbox.hasUpdateStatus {
		p.inbox.hasUpdateStatus = false
		p.about.status = p.inbox.updateStatus
		p.about.repo = firstNonEmpty(p.inbox.updateStatus.Config.Repo, "glwlg/astrorder")
		p.about.downloadMirror = p.inbox.updateStatus.Config.DownloadMirror
		p.about.autoCheck = p.inbox.updateStatus.Config.AutoCheck
		p.about.includePre = p.inbox.updateStatus.Config.IncludePrerelease
		if p.inbox.updateStatus.Download.State != "applying" {
			p.about.applying = false
		}
		if p.inbox.updateStatus.Download.State != "ready" {
			p.about.armApply = false
		}
	}
	if p.inbox.hasUpdateApplyErr {
		p.inbox.hasUpdateApplyErr = false
		p.about.applying = false
		p.about.applyErr = p.inbox.updateApplyErr
		p.inbox.updateApplyErr = ""
	}
}

// pollUpdateStatusAsync polls GET /api/v1/services/updates/status every 1s while
// a download, SHA-256 verification, or apply operation is in progress.
func (p *Page) pollUpdateStatusAsync() {
	if p == nil || p.client == nil {
		return
	}
	p.mu.Lock()
	p.inbox.updatePollGen++
	gen := p.inbox.updatePollGen
	p.mu.Unlock()

	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		transientFailures := 0
		const maxPolls = 600 // 10 minutes upper bound
		for i := 0; i < maxPolls; i++ {
			<-ticker.C
			p.mu.Lock()
			stale := p.inbox.updatePollGen != gen
			p.mu.Unlock()
			if stale {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			st, err := p.client.GetUpdateStatus(ctx)
			cancel()
			if err != nil {
				transientFailures++
				if transientFailures >= 15 {
					p.mu.Lock()
					p.inbox.tabErr[state.SettingsTabAbout] = "轮询更新状态失败：" + err.Error()
					p.mu.Unlock()
					p.notifyAsync()
					return
				}
				continue
			}
			transientFailures = 0
			p.mu.Lock()
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			switch strings.ToLower(strings.TrimSpace(st.Download.State)) {
			case "ready":
				p.inbox.tabNotice[state.SettingsTabAbout] = "更新包已下载并校验通过，可点击「立即安装并重启」"
			case "error":
				p.inbox.tabErr[state.SettingsTabAbout] = "更新包下载或校验失败：" + firstNonEmpty(st.Download.Error, "请重试")
			}
			p.mu.Unlock()
			p.notifyAsync()

			if !isActiveUpdateDownloadState(st.Download.State) {
				return
			}
		}
	}()
}

func (p *Page) checkUpdatesAsync() {
	if p.client == nil {
		p.setTabStatus(state.SettingsTabAbout, "", "离线模式：当前已是本地构建版本")
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabAbout] = true
	p.mu.Unlock()
	p.bumpUI()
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
		if err == nil && isActiveUpdateDownloadState(st.Download.State) {
			p.pollUpdateStatusAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) downloadUpdateAsync() {
	if p.client == nil {
		return
	}
	p.about.applyErr = ""
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabAbout] = true
	p.mu.Unlock()
	p.bumpUI()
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
			p.inbox.tabNotice[state.SettingsTabAbout] = "已开始下载更新包并实时监测校验进度"
		}
		p.mu.Unlock()
		if err == nil && isActiveUpdateDownloadState(st.Download.State) {
			p.pollUpdateStatusAsync()
		}
		p.notifyAsync()
	}()
}

// applyUpdateAsync invokes POST /api/v1/services/updates/apply with explicit user confirmation.
// Strictly follows AGENTS.md dual-kernel boundary: only applies the main app update after explicit
// two-step user confirmation and NEVER auto-activates sessiond small-kernel updates.
func (p *Page) applyUpdateAsync() {
	if p.client == nil || p.about.applying {
		return
	}
	p.about.armApply = false
	p.about.applying = true
	p.about.applyErr = ""
	p.bumpUI()

	desktopPID := 0
	if runtime.GOOS != "js" {
		desktopPID = os.Getpid()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st, err := p.client.ApplyUpdate(ctx, desktopPID)
		p.mu.Lock()
		if err != nil {
			p.inbox.updateApplyErr = "安装更新失败：" + err.Error()
			p.inbox.hasUpdateApplyErr = true
			p.inbox.tabErr[state.SettingsTabAbout] = "安装更新失败：" + err.Error()
		} else {
			p.inbox.updateStatus = st
			p.inbox.hasUpdateStatus = true
			p.inbox.tabNotice[state.SettingsTabAbout] = "正在安装更新并重启大内核与客户端（后台小内核会话保持运行）"
		}
		p.mu.Unlock()
		if err == nil && isActiveUpdateDownloadState(st.Download.State) {
			p.pollUpdateStatusAsync()
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveUpdateConfigAsync(cfg api.AppUpdateConfig) {
	if p.client == nil {
		p.about.status.Config = cfg
		p.pushToast("更新配置已保存", state.ToastSuccess)
		p.bumpUI()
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
		p.notifyAsync()
	}()
}

func (p *Page) renderAboutTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabAbout)
	toks := tokensFor(pal)
	st := p.about.status
	ver := strings.TrimPrefix(firstNonEmpty(st.CurrentVersion, "0.2.0"), "v")
	target := BuildTargetLabel()
	plat := fmt.Sprintf("%s/%s", firstNonEmpty(st.Platform, runtime.GOOS), firstNonEmpty(st.Arch, runtime.GOARCH))
	repo := firstNonEmpty(p.about.repo, "glwlg/astrorder")
	releasesURL := "https://github.com/" + repo + "/releases"
	dlState := strings.ToLower(strings.TrimSpace(st.Download.State))
	isDownloading := dlState == "downloading" || dlState == "verifying"
	isReady := dlState == "ready"
	isApplying := dlState == "applying" || p.about.applying

	// 1:1 WebView heading (AboutSettingsPage.tsx)
	settingsPageHeading(pal, "关于与更新", "查看当前星序版本、运行环境、构建信息与 GitHub Releases 在线自更新", busy, func() {
		braunButton(pal, "about-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabAbout, true)
			p.bumpUI()
		})
	})

	// 1. .st-about-hero card (52x52 brand mark + version/target/platform badges)
	braunCard(pal, "about-hero-card", "", "", nil, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Center)).Children(func() {
			ui.Box().
				Style(s.Width(52), s.Height(52), s.Radius(14), s.Background(toks.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
				Children(func() {
					if logo := theme.BrandLogo(pal.Dark); logo != nil {
						ui.Image(logo).Fit(ui.Contain).Style(s.Width(36), s.Height(36), s.Radius(8))
					} else if svg := theme.Icon("orbit"); svg != nil {
						ui.Icon(svg).Style(s.FontSize(26), s.TextColor(toks.orangeBar))
					}
				})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("星序 Astrorder").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
					dot := toks.okFg
					braunPill(toks.okBg, toks.okFg, toks.okBorder, &dot, "v"+ver)
					braunPill(pal.OrangeSoft, toks.orangeBar, toks.orangeBar, nil, target)
					braunPill(toks.inputBg, pal.Muted, pal.Border, nil, plat)
					if st.Packaged {
						braunPill(toks.inputBg, pal.Muted, pal.Border, nil, "正式发行版")
					}
				})
				ui.Text(buildTargetDescription()).Style(s.FontSize(12.5), s.TextColor(pal.Muted))
			})

			ui.Row().Style(s.Gap(6), s.NoShrink(true)).Children(func() {
				braunButton(pal, "about-copy-info", btnSecondary, "copy", "复制版本信息", false).OnClick(func() {
					info := fmt.Sprintf("Astrorder v%s\nBuild Target: %s\nPlatform: %s\nCommit: %s\nRepo: %s", ver, target, plat, firstNonEmpty(st.Commit, "dev"), repo)
					copyToClipboard(info)
					p.pushToast("已复制版本与构建信息", state.ToastSuccess)
				})
				braunButton(pal, "about-open-releases", btnSecondary, "external-link", "GitHub 仓库", false).OnClick(func() {
					openExternalURL(releasesURL)
				})
			})
		})

		if st.DaemonUpdatePending {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				braunBanner(pal, "about-daemon-pending", "warn", firstNonEmpty(st.DaemonUpdateMessage, "小内核存在已暂存的新版本，请通过系统托盘「小内核 → 更新小内核」手动激活（客户端自更新不会自动重启小内核）。"))
				if p.cb.OnUpdateDaemon != nil {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						braunButton(pal, "about-activate-daemon", btnAccent, "refresh", "手动更新小内核", false).OnClick(func() {
							p.cb.OnUpdateDaemon()
						})
					})
				}
			})
		}
	})

	// 2. 在线更新 (GitHub Releases) — AppUpdateCard.tsx
	braunCard(pal, "about-update-card", "在线更新 (GitHub Releases)", "自动检测新版本发行包、实时监测下载与 SHA-256 校验进度，并在人工确认后应用更新（/api/v1/services/updates/*）", func() {
		srcLbl := "更新源"
		if p.about.showSourceCfg {
			srcLbl = "收起更新源"
		}
		braunButton(pal, "about-toggle-src", btnSecondary, "sliders", srcLbl, false).OnClick(func() {
			p.about.showSourceCfg = !p.about.showSourceCfg
			p.bumpUI()
		})
		braunButton(pal, "about-check-updates", btnPrimary, "refresh", "检查更新", busy || isDownloading || isApplying).OnClick(func() {
			p.checkUpdatesAsync()
		})
		if st.UpdateAvailable && !isReady && !isApplying {
			dlLbl := "下载新版本"
			if isDownloading {
				dlLbl = "下载校验中…"
			}
			braunButton(pal, "about-download-update", btnAccent, "download", dlLbl, isDownloading || p.client == nil).OnClick(func() {
				p.downloadUpdateAsync()
			})
		}
		if isReady && !isApplying && !p.about.armApply {
			braunButton(pal, "about-arm-apply", btnAccent, "refresh", "立即安装并重启", p.client == nil).OnClick(func() {
				p.about.armApply = true
				p.about.applyErr = ""
				p.bumpUI()
			})
		}
	}, func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
			if st.UpdateAvailable {
				dot := toks.orangeBar
				relVer := "新版本"
				if st.Release != nil && st.Release.Version != "" {
					relVer = "v" + strings.TrimPrefix(st.Release.Version, "v")
				}
				braunPill(pal.OrangeSoft, toks.orangeBar, toks.orangeBar, &dot, "发现更新: "+relVer)
			} else {
				dot := toks.okFg
				braunPill(toks.okBg, toks.okFg, toks.okBorder, &dot, "当前已是最新版本")
			}
			if st.LastCheckedAt != "" {
				braunPill(toks.inputBg, pal.Subtle, pal.Border, nil, "上次检查: "+st.LastCheckedAt)
			}
			if dlState != "" && dlState != "idle" {
				pillBg, pillFg, pillBorder := pal.BlueSoft, pal.Blue, pal.Blue
				switch dlState {
				case "ready":
					pillBg, pillFg, pillBorder = toks.okBg, toks.okFg, toks.okBorder
				case "error":
					pillBg, pillFg, pillBorder = toks.dangerBg, toks.dangerFg, toks.dangerBorder
				}
				braunPill(pillBg, pillFg, pillBorder, nil, updateDownloadStateLabel(st.Download))
			}
		})

		// Live download & SHA-256 verification progress bar
		if isDownloading || isReady || isApplying {
			pct := st.Download.Percent
			if isReady || dlState == "verifying" || isApplying {
				pct = 100
			}
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			barColor := pal.Blue
			if isReady {
				barColor = toks.okFg
			} else if isApplying {
				barColor = toks.orangeBar
			}
			ui.Column().
				Key("about-download-progress").
				Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(6), s.Radius(9), s.Background(toks.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Text(updateDownloadStateLabel(st.Download)).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
						if st.Download.Filename != "" {
							ui.Text(st.Download.Filename).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Subtle), s.NoWrap(true))
						}
					})
					ui.Row().
						Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(pal.Border), s.Overflow(s.Clip)).
						Children(func() {
							if pct > 0 {
								ui.Box().Style(s.Grow(float32(pct)), s.Height(s.Fill), s.Background(barColor))
							}
							if pct < 100 {
								ui.Box().Style(s.Grow(float32(100-pct)), s.Height(s.Fill))
							}
						})
					if st.Download.SHA256 != "" {
						shaShort := st.Download.SHA256
						if len(shaShort) > 16 {
							shaShort = shaShort[:16] + "…"
						}
						ui.Text("SHA-256 已校验: "+shaShort).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(toks.okFg))
					}
				})
		}

		// Two-step explicit confirmation guard before applying update & restarting app kernel
		if p.about.armApply && isReady && !isApplying {
			ui.Column().
				Key("about-apply-confirm-box").
				Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(9), s.Background(toks.warnBg), s.BorderWidth(1), s.BorderColor(toks.warnBorder)).
				Children(func() {
					ui.Text("确认安装更新并重启大内核与客户端？").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
					ui.Text("此操作将应用已校验的安装包并重启主服务（astrorder-app）与桌面窗口，请先确认当前无进行中的会议录音。后台小内核（astrorder-sessiond）保持运行且不会被自动更新。").
						Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(pal.Muted))
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
						braunButton(pal, "about-cancel-apply", btnSecondary, "x", "取消", false).OnClick(func() {
							p.about.armApply = false
							p.bumpUI()
						})
						braunButton(pal, "about-confirm-apply", btnDanger, "refresh", "确认安装并重启", p.client == nil).OnClick(func() {
							p.applyUpdateAsync()
						})
					})
				})
		}

		if st.CheckError != "" {
			braunBanner(pal, "about-check-err", "error", st.CheckError)
		}
		if st.Download.Error != "" {
			braunBanner(pal, "about-download-err", "error", "下载或校验错误："+st.Download.Error)
		}
		if p.about.applyErr != "" {
			braunBanner(pal, "about-apply-err", "error", p.about.applyErr)
		}
		if !st.CanSelfUpdate && st.UnsupportedReason != "" {
			braunBanner(pal, "about-unsupported-note", "info", st.UnsupportedReason)
		}

		if p.about.showSourceCfg {
			ui.Column().
				Key("about-source-cfg-box").
				Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(10), s.Radius(9), s.Background(toks.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10), s.Align(s.End)).Children(func() {
						braunFieldInput(pal, "about-repo", "GitHub 仓库", "glwlg/astrorder", &p.about.repo, false)
						braunFieldInput(pal, "about-mirror", "下载镜像前缀（可选）", "https://ghproxy.example/", &p.about.downloadMirror, false)
						braunButton(pal, "about-save-cfg", btnSecondary, "check", "保存更新配置", false).OnClick(func() {
							p.saveUpdateConfigAsync(api.AppUpdateConfig{
								Repo:              strings.TrimSpace(p.about.repo),
								DownloadMirror:    strings.TrimSpace(p.about.downloadMirror),
								AutoCheck:         p.about.autoCheck,
								IncludePrerelease: p.about.includePre,
							})
						})
					})
					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(16), s.Align(s.Center)).Children(func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text("启动时自动检查更新").Style(s.FontSize(12), s.TextColor(pal.Muted))
							braunSwitch(pal, "about-autocheck", "自动检查更新", p.about.autoCheck, false, func() {
								p.about.autoCheck = !p.about.autoCheck
								p.bumpUI()
							})
						})
						ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
							ui.Text("包含预发布版本 (Prerelease)").Style(s.FontSize(12), s.TextColor(pal.Muted))
							braunSwitch(pal, "about-prerelease", "包含预发布版本", p.about.includePre, false, func() {
								p.about.includePre = !p.about.includePre
								p.bumpUI()
							})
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
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Text(changelogTitle).Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink))
			ui.Box().
				Key("about-changelog-md").
				Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(9), s.Background(toks.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					markdown.View(changelogMD, &p.mdOpts)
				})
		})
	})

	// 3. 版本与运行环境 (compact st-setting-row list matching AboutSettingsPage.tsx)
	stSectionBlock(pal, "about-env-section", "版本与运行环境", "当前客户端构建元数据与自更新支持详情", nil, func() {
		selfUpdateText := "已就绪"
		if !st.Packaged && !st.CanSelfUpdate {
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
			stSettingRow(pal, "about-env-"+r.key, r.label, "", true, func() {
				attrs := []s.Attr{s.FontSize(12.5), s.TextColor(pal.Ink), s.NoWrap(true)}
				if r.mono {
					attrs = append(attrs, s.Font("monospace"))
				}
				ui.Text(r.val).Style(attrs...)
			})
		}
		stSettingRow(pal, "about-env-releases", "发行记录与安装包", releasesURL, true, func() {
			braunButton(pal, "about-env-open-rel", btnSecondary, "external-link", "打开发行页", false).OnClick(func() {
				openExternalURL(releasesURL)
			})
		})
	})
}
