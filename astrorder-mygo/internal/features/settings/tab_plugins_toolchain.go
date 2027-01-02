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

type toolchainRuntimeState struct {
	loaded  bool
	loading bool
	loadErr string

	targets     []api.ToolchainTarget
	envID       string
	report      api.ToolchainReport
	groupFilter string // core | extra | all

	// Persistent proxy / mirror settings
	network        api.ToolchainNetworkSettings
	networkOpen    bool
	netProxyDraft  string
	netMirrorDraft string
	savingNetwork  bool

	// Batch bootstrap panel
	bootstrapOpen     bool
	bootstrapSelected map[string]bool

	// Active or recently finished install job
	activeJob     *api.ToolchainInstallJob
	startingJob   bool
	cancellingJob bool

	// Inline custom executable path editor
	pathTargetID    string
	pathTargetName  string
	pathDraft       string
	validatingPath  bool
	savingPath      bool
	pathValidateOK  bool
	pathValidateMsg string
}

func defaultToolchainRuntimeState() toolchainRuntimeState {
	return toolchainRuntimeState{
		targets: []api.ToolchainTarget{
			{ID: "local", Kind: "local", Name: "本机"},
		},
		envID:             "local",
		groupFilter:       "core",
		bootstrapSelected: map[string]bool{},
	}
}

// OpenPluginsToolchain switches Settings directly to 功能与插件 → 本地运行时与工具链
// and triggers toolchain detection for envID (defaults to "local").
func (p *Page) OpenPluginsToolchain(envID string) {
	if p == nil {
		return
	}
	targetEnv := strings.TrimSpace(envID)
	if targetEnv == "" {
		targetEnv = "local"
	}
	p.SetTab(state.SettingsTabPlugins)
	p.lastStoreSubTab = state.SettingsTabPlugins
	p.plugins.category = PluginCatRuntime
	p.plugins.showMarketplace = false
	p.plugins.tc.envID = targetEnv
	p.ensureTabLoaded(state.SettingsTabPlugins, false)
	p.loadToolchainAsync(targetEnv, false)
	p.notifyAsync()
}

func (p *Page) loadToolchainAsync(envID string, forceRefresh bool) {
	if p == nil || p.client == nil {
		return
	}
	targetEnv := strings.TrimSpace(envID)
	if targetEnv == "" {
		targetEnv = "local"
	}
	p.plugins.tc.loading = true
	p.plugins.tc.loadErr = ""
	p.plugins.tc.envID = targetEnv
	go p.fetchToolchainInBackground(targetEnv, forceRefresh)
}

// fetchToolchainInBackground performs toolchain HTTP fetches strictly off the UI
// thread and delivers results via p.inbox under p.mu (never mutates p.plugins.tc).
func (p *Page) fetchToolchainInBackground(envID string, forceRefresh bool) {
	if p == nil || p.client == nil {
		return
	}
	targetEnv := strings.TrimSpace(envID)
	if targetEnv == "" {
		targetEnv = "local"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var (
		targets    []api.ToolchainTarget
		targetsErr error
		report     api.ToolchainReport
		reportErr  error
		netCfg     api.ToolchainNetworkSettings
		netErr     error
		jobs       []api.ToolchainInstallJob
	)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		targets, targetsErr = p.client.ListToolchainTargetItems(ctx)
	}()
	go func() {
		defer wg.Done()
		report, reportErr = p.client.GetToolchainReport(ctx, targetEnv, forceRefresh)
	}()
	go func() {
		defer wg.Done()
		netCfg, netErr = p.client.GetToolchainNetwork(ctx)
	}()
	go func() {
		defer wg.Done()
		jobs, _ = p.client.ListToolchainInstallJobs(ctx)
	}()
	wg.Wait()

	var runningJob *api.ToolchainInstallJob
	for i := range jobs {
		if jobs[i].Status == "running" && (jobs[i].EnvironmentID == "" || jobs[i].EnvironmentID == targetEnv) {
			cp := jobs[i]
			runningJob = &cp
			break
		}
	}

	p.mu.Lock()
	if targetsErr == nil && len(targets) > 0 {
		p.inbox.toolchainTargets = targets
		p.inbox.hasToolchainTargets = true
	}
	p.inbox.toolchainReportEnv = targetEnv
	if reportErr != nil {
		p.inbox.toolchainErr = "读取本地运行时状态失败：" + reportErr.Error()
	} else {
		p.inbox.toolchainReport = report
		p.inbox.toolchainErr = ""
	}
	p.inbox.hasToolchainReport = true
	if netErr == nil {
		p.inbox.toolchainNetwork = netCfg
		p.inbox.hasToolchainNetwork = true
	}
	if runningJob != nil {
		p.inbox.toolchainJob = *runningJob
		p.inbox.toolchainJobErr = ""
		p.inbox.hasToolchainJob = true
	}
	p.mu.Unlock()

	if runningJob != nil {
		p.startToolchainJobPoller(runningJob.ID, targetEnv)
	}
	p.notifyAsync()
}

func (p *Page) startToolchainInstallAsync(toolIDs []string, title string) {
	if p == nil || len(toolIDs) == 0 {
		return
	}
	if p.client == nil {
		p.pushToast("离线模式：暂无法执行后台安装任务", state.ToastInfo)
		return
	}
	if p.plugins.tc.startingJob || (p.plugins.tc.activeJob != nil && p.plugins.tc.activeJob.Status == "running") {
		p.pushToast("已有安装任务正在运行，请等待完成或先取消当前任务", state.ToastInfo)
		return
	}
	envID := firstNonEmpty(strings.TrimSpace(p.plugins.tc.envID), "local")
	p.plugins.tc.startingJob = true
	p.plugins.tc.cancellingJob = false
	p.plugins.tc.bootstrapOpen = false

	req := api.ToolchainInstallRequest{
		EnvironmentID: envID,
		ToolIDs:       append([]string(nil), toolIDs...),
		IncludeDeps:   true,
		Title:         strings.TrimSpace(title),
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		job, err := p.client.StartToolchainInstallJob(ctx, req)
		p.mu.Lock()
		if err != nil {
			p.inbox.toolchainJobErr = "启动安装任务失败：" + err.Error()
		} else {
			p.inbox.toolchainJob = job
			p.inbox.toolchainJobErr = ""
		}
		p.inbox.hasToolchainJob = true
		p.mu.Unlock()

		if err != nil {
			p.pushToast("启动安装任务失败："+err.Error(), state.ToastError)
			p.notifyAsync()
			return
		}
		p.pushToast("已启动安装任务："+firstNonEmpty(job.Title, strings.Join(toolIDs, ", ")), state.ToastInfo)
		p.notifyAsync()
		if job.Status == "running" && job.ID != "" {
			p.startToolchainJobPoller(job.ID, envID)
		}
	}()
}

func (p *Page) startToolchainJobPoller(jobID, envID string) {
	if p == nil || p.client == nil || strings.TrimSpace(jobID) == "" {
		return
	}
	p.mu.Lock()
	p.inbox.toolchainPollGen++
	gen := p.inbox.toolchainPollGen
	p.mu.Unlock()

	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		transientFailures := 0
		for range ticker.C {
			p.mu.Lock()
			curGen := p.inbox.toolchainPollGen
			p.mu.Unlock()
			if curGen != gen {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			latest, err := p.client.GetToolchainInstallJob(ctx, jobID)
			cancel()
			if err != nil {
				transientFailures++
				if transientFailures >= 10 {
					p.mu.Lock()
					p.inbox.toolchainJobErr = "轮询安装任务失败：" + err.Error()
					p.inbox.hasToolchainJob = true
					p.mu.Unlock()
					p.notifyAsync()
					return
				}
				continue
			}
			transientFailures = 0

			p.mu.Lock()
			p.inbox.toolchainJob = latest
			p.inbox.toolchainJobErr = ""
			p.inbox.hasToolchainJob = true
			if latest.Status != "running" {
				if latest.Report != nil {
					p.inbox.toolchainReportEnv = firstNonEmpty(latest.EnvironmentID, envID)
					p.inbox.toolchainReport = *latest.Report
					p.inbox.toolchainErr = ""
					p.inbox.hasToolchainReport = true
				}
				// Mark Connections tab stale so newly installed Agents appear immediately.
				p.inbox.tabLoaded[state.SettingsTabConnections] = false
			}
			p.mu.Unlock()

			if latest.Status != "running" {
				switch latest.Status {
				case "completed":
					p.pushToast(firstNonEmpty(latest.Title, "工具链")+" 安装完成", state.ToastSuccess)
				case "cancelled":
					p.pushToast("已取消当前安装任务", state.ToastInfo)
				default:
					p.pushToast(firstNonEmpty(latest.Detail, "安装任务执行失败，请查看下方日志"), state.ToastError)
				}
				if latest.Report == nil {
					go p.fetchToolchainInBackground(envID, true)
				}
				p.notifyAsync()
				return
			}
			p.notifyAsync()
		}
	}()
}

func (p *Page) cancelToolchainInstallAsync(jobID string) {
	if p == nil || p.client == nil || strings.TrimSpace(jobID) == "" || p.plugins.tc.cancellingJob {
		return
	}
	p.plugins.tc.cancellingJob = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := p.client.CancelToolchainInstallJob(ctx, jobID)
		p.mu.Lock()
		if err != nil {
			p.inbox.toolchainJobErr = "取消安装失败：" + err.Error()
		} else {
			p.inbox.toolchainJob = updated
			p.inbox.toolchainJobErr = ""
		}
		p.inbox.hasToolchainJob = true
		p.mu.Unlock()
		if err != nil {
			p.pushToast("取消安装失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已发送取消安装请求", state.ToastInfo)
		}
		p.notifyAsync()
	}()
}

func (p *Page) validateToolchainPathAsync(envID, toolID, execPath string) {
	if p == nil || p.client == nil {
		return
	}
	p.plugins.tc.validatingPath = true
	p.plugins.tc.pathValidateMsg = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		res, err := p.client.ValidateToolchainExecutable(ctx, envID, toolID, execPath)
		p.mu.Lock()
		p.inbox.toolchainValTool = toolID
		if err != nil {
			p.inbox.toolchainValErr = err.Error()
		} else {
			p.inbox.toolchainVal = res
			p.inbox.toolchainValErr = ""
		}
		p.inbox.hasToolchainVal = true
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) saveToolchainPathAsync(envID, toolID, execPath string) {
	if p == nil || p.client == nil {
		return
	}
	p.plugins.tc.savingPath = true
	p.plugins.tc.pathValidateMsg = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.SaveToolchainExecutable(ctx, envID, toolID, execPath)
		p.mu.Lock()
		p.inbox.toolchainPathTool = toolID
		if err != nil {
			p.inbox.toolchainPathErr = err.Error()
		} else {
			p.inbox.toolchainPathRes = res
			p.inbox.toolchainPathErr = ""
			p.inbox.tabLoaded[state.SettingsTabConnections] = false
		}
		p.inbox.hasToolchainPathSaved = true
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存路径失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(firstNonEmpty(res.Message, "已保存可执行文件路径"), state.ToastSuccess)
			go p.fetchToolchainInBackground(envID, true)
		}
		p.notifyAsync()
	}()
}

func (p *Page) saveToolchainNetworkAsync(proxyURL, mirror string) {
	if p == nil || p.client == nil {
		return
	}
	p.plugins.tc.savingNetwork = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := p.client.SaveToolchainNetwork(ctx, "default", proxyURL, mirror)
		p.mu.Lock()
		if err != nil {
			p.inbox.toolchainNetErr = err.Error()
		} else {
			p.inbox.toolchainNetSaved = updated
			p.inbox.toolchainNetErr = ""
		}
		p.inbox.hasToolchainNetSaved = true
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存代理与镜像设置失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已保存默认安装网络代理与镜像设置", state.ToastSuccess)
		}
		p.notifyAsync()
	}()
}

func (p *Page) drainPluginsToolchainLocked() {
	if p.inbox.hasToolchainTargets {
		p.inbox.hasToolchainTargets = false
		if len(p.inbox.toolchainTargets) > 0 {
			p.plugins.tc.targets = append([]api.ToolchainTarget(nil), p.inbox.toolchainTargets...)
		}
	}
	if p.inbox.hasToolchainReport {
		p.inbox.hasToolchainReport = false
		if p.inbox.toolchainReportEnv == "" || p.inbox.toolchainReportEnv == p.plugins.tc.envID {
			p.plugins.tc.loading = false
			p.plugins.tc.loaded = true
			if p.inbox.toolchainErr != "" {
				p.plugins.tc.loadErr = p.inbox.toolchainErr
			} else {
				p.plugins.tc.loadErr = ""
				p.plugins.tc.report = p.inbox.toolchainReport
			}
		}
	}
	if p.inbox.hasToolchainNetwork {
		p.inbox.hasToolchainNetwork = false
		p.plugins.tc.network = p.inbox.toolchainNetwork
		if !p.plugins.tc.networkOpen {
			p.plugins.tc.netProxyDraft = p.inbox.toolchainNetwork.Default.ProxyURL
			p.plugins.tc.netMirrorDraft = p.inbox.toolchainNetwork.Default.Mirror
		}
	}
	if p.inbox.hasToolchainNetSaved {
		p.inbox.hasToolchainNetSaved = false
		p.plugins.tc.savingNetwork = false
		if p.inbox.toolchainNetErr == "" {
			p.plugins.tc.network = p.inbox.toolchainNetSaved
			p.plugins.tc.netProxyDraft = p.inbox.toolchainNetSaved.Default.ProxyURL
			p.plugins.tc.netMirrorDraft = p.inbox.toolchainNetSaved.Default.Mirror
			p.plugins.tc.networkOpen = false
		}
	}
	if p.inbox.hasToolchainJob {
		p.inbox.hasToolchainJob = false
		p.plugins.tc.startingJob = false
		p.plugins.tc.cancellingJob = false
		if p.inbox.toolchainJobErr == "" && p.inbox.toolchainJob.ID != "" {
			cp := p.inbox.toolchainJob
			p.plugins.tc.activeJob = &cp
		}
	}
	if p.inbox.hasToolchainVal {
		p.inbox.hasToolchainVal = false
		if p.inbox.toolchainValTool == p.plugins.tc.pathTargetID {
			p.plugins.tc.validatingPath = false
			if p.inbox.toolchainValErr != "" {
				p.plugins.tc.pathValidateOK = false
				p.plugins.tc.pathValidateMsg = p.inbox.toolchainValErr
			} else if p.inbox.toolchainVal.Valid {
				p.plugins.tc.pathValidateOK = true
				if p.inbox.toolchainVal.ResolvedPath != "" {
					p.plugins.tc.pathDraft = p.inbox.toolchainVal.ResolvedPath
				}
				ver := strings.TrimSpace(p.inbox.toolchainVal.Version)
				if ver != "" {
					p.plugins.tc.pathValidateMsg = fmt.Sprintf("校验通过（%s）：%s", ver, firstNonEmpty(p.inbox.toolchainVal.ResolvedPath, p.plugins.tc.pathDraft))
				} else {
					p.plugins.tc.pathValidateMsg = "校验通过：" + firstNonEmpty(p.inbox.toolchainVal.ResolvedPath, p.plugins.tc.pathDraft)
				}
			} else {
				p.plugins.tc.pathValidateOK = false
				p.plugins.tc.pathValidateMsg = firstNonEmpty(p.inbox.toolchainVal.Error, "可执行文件校验未通过")
			}
		}
	}
	if p.inbox.hasToolchainPathSaved {
		p.inbox.hasToolchainPathSaved = false
		if p.inbox.toolchainPathTool == p.plugins.tc.pathTargetID {
			p.plugins.tc.savingPath = false
			if p.inbox.toolchainPathErr != "" {
				p.plugins.tc.pathValidateOK = false
				p.plugins.tc.pathValidateMsg = p.inbox.toolchainPathErr
			} else {
				p.plugins.tc.pathTargetID = ""
				p.plugins.tc.pathTargetName = ""
				p.plugins.tc.pathValidateMsg = ""
			}
		}
	}
}

func (p *Page) toolchainEnvName(envID string) string {
	for _, t := range p.plugins.tc.targets {
		if t.ID == envID && strings.TrimSpace(t.Name) != "" {
			return t.Name
		}
	}
	if envID == "" || envID == "local" {
		return "本机"
	}
	return envID
}

func (p *Page) openToolchainBootstrap() {
	tc := &p.plugins.tc
	tc.bootstrapOpen = !tc.bootstrapOpen
	if !tc.bootstrapOpen {
		return
	}
	if tc.bootstrapSelected == nil {
		tc.bootstrapSelected = map[string]bool{}
	}
	clear(tc.bootstrapSelected)
	for _, item := range tc.report.Items {
		if item.Installed {
			continue
		}
		if item.Kind == "tool" && item.Group != "extra" {
			tc.bootstrapSelected[item.ID] = true
		} else if item.Kind == "agent" && item.ID == "codex" {
			tc.bootstrapSelected[item.ID] = true
		}
	}
}

func (p *Page) renderPluginsToolchainSection(pal theme.Palette) {
	st := tokensFor(pal)
	tc := &p.plugins.tc
	if tc.envID == "" {
		tc.envID = "local"
	}
	if len(tc.targets) == 0 {
		tc.targets = []api.ToolchainTarget{{ID: "local", Kind: "local", Name: "本机"}}
	}
	if tc.groupFilter == "" {
		tc.groupFilter = "core"
	}
	if !tc.loaded && !tc.loading && p.client != nil {
		p.loadToolchainAsync(tc.envID, false)
	}

	var agentItems, coreTools, extraTools []api.ToolchainItemStatus
	agentReady, toolReady := 0, 0
	for _, item := range tc.report.Items {
		if item.Kind == "agent" {
			agentItems = append(agentItems, item)
			if item.Installed {
				agentReady++
			}
		} else {
			if item.Group == "extra" {
				extraTools = append(extraTools, item)
			} else {
				coreTools = append(coreTools, item)
			}
			if item.Installed {
				toolReady++
			}
		}
	}
	allTools := append(append([]api.ToolchainItemStatus(nil), coreTools...), extraTools...)
	totalTools := len(allTools)

	q := strings.ToLower(strings.TrimSpace(p.plugins.search))
	matchesQuery := func(item api.ToolchainItemStatus) bool {
		if q == "" {
			return true
		}
		hay := strings.ToLower(item.ID + " " + item.Name + " " + item.Description + " " + item.Executable + " " + item.Detail)
		if strings.Contains(hay, q) {
			return true
		}
		if item.ID == "uv" && strings.Contains("uvx", q) {
			return true
		}
		if item.ID == "node" && (strings.Contains("npm", q) || strings.Contains("npx", q)) {
			return true
		}
		return false
	}

	jobRunning := tc.startingJob || (tc.activeJob != nil && tc.activeJob.Status == "running")
	hasSavedNet := strings.TrimSpace(tc.network.Default.ProxyURL) != "" || strings.TrimSpace(tc.network.Default.Mirror) != ""

	// 1. Top Control & Overview Card
	braunCard(pal, "tc-overview-card",
		"本地运行时与工具链",
		"统一体检并一键安装 AI Agent 引擎（Codex / Hermes / Antigravity / Grok）及基础运行时（uv/uvx、Node.js/npm、Git、rg 等），支持自定义路径与国内镜像加速。",
		func() {
			braunButton(pal, "tc-bootstrap-toggle", btnAccent, "lightning", "一键初始化", jobRunning || p.client == nil).OnClick(func() {
				p.openToolchainBootstrap()
				p.bumpUI()
			})
			netLbl := "代理 / 镜像"
			if tc.networkOpen {
				netLbl = "收起网络"
			}
			braunButton(pal, "tc-network-toggle", btnSecondary, "globe", netLbl, false).OnClick(func() {
				tc.networkOpen = !tc.networkOpen
				if tc.networkOpen {
					tc.netProxyDraft = tc.network.Default.ProxyURL
					tc.netMirrorDraft = tc.network.Default.Mirror
				}
				p.bumpUI()
			})
			refreshLbl := "重新体检"
			if tc.loading {
				refreshLbl = "体检中…"
			}
			braunButton(pal, "tc-refresh-btn", btnSecondary, "refresh", refreshLbl, tc.loading || p.client == nil).OnClick(func() {
				p.loadToolchainAsync(tc.envID, true)
				p.bumpUI()
			})
		},
		func() {
			// Status pills + Target environment selector
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if len(agentItems) > 0 {
					braunPill(st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("Agent 引擎 %d / %d", agentReady, len(agentItems)))
				}
				if totalTools > 0 {
					braunPill(st.inputBg, pal.Ink, pal.Border, nil, fmt.Sprintf("工具链已就绪 %d / %d", toolReady, totalTools))
				}
				if tc.report.OS != "" {
					osTxt := tc.report.OS
					if tc.report.Arch != "" {
						osTxt += " · " + tc.report.Arch
					}
					braunPill(st.keyBg, pal.Muted, pal.Border, nil, osTxt)
				}
				if hasSavedNet {
					dot := st.okFg
					braunPill(st.okBg, st.okFg, st.okBorder, &dot, "已配默认代理/镜像")
				}
				if tc.loading {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						theme.LiveSpinner(pal, 13)
						ui.Text("正在探测环境工具链…").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
					})
				}
			})

			if len(tc.targets) > 1 {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text("目标环境").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Muted))
					segOpts := make([]segOption, 0, len(tc.targets))
					for _, t := range tc.targets {
						segOpts = append(segOpts, segOption{
							Value: t.ID,
							Label: firstNonEmpty(t.Name, t.ID),
						})
					}
					braunSegmented(pal, "tc-env-selector", segOpts, tc.envID, func(nextEnv string) {
						tc.envID = nextEnv
						tc.pathTargetID = ""
						tc.bootstrapOpen = false
						p.loadToolchainAsync(nextEnv, false)
						p.bumpUI()
					})
				})
			}

			if tc.loadErr != "" {
				braunBanner(pal, "tc-load-err", "error", tc.loadErr)
			}
		},
	)

	// 2. Inline Network Proxy / Mirror Panel
	if tc.networkOpen {
		braunCard(pal, "tc-network-card",
			"安装网络代理与包源镜像",
			"保存后，所有后台安装任务（便携 Node.js / uv、npm / uv 包下载与批量初始化）将自动应用以下网络配置。",
			func() {
				braunButton(pal, "tc-net-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					tc.networkOpen = false
					p.bumpUI()
				})
				saveLbl := "保存默认设置"
				if tc.savingNetwork {
					saveLbl = "保存中…"
				}
				braunButton(pal, "tc-net-save", btnPrimary, "check", saveLbl, tc.savingNetwork || p.client == nil).OnClick(func() {
					p.saveToolchainNetworkAsync(tc.netProxyDraft, tc.netMirrorDraft)
					p.bumpUI()
				})
			},
			func() {
				braunFieldInput(pal, "tc-net-proxy", "默认 HTTP / HTTPS 代理", "例如 http://127.0.0.1:7890（留空不使用代理）", &tc.netProxyDraft, false)
				ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
					ui.Text("默认包源镜像（npm / uv / 便携运行时）").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Ink))
					curMirror := strings.TrimSpace(tc.netMirrorDraft)
					if curMirror != "cn" && curMirror != "official" {
						curMirror = ""
					}
					braunSegmented(pal, "tc-net-mirror", []segOption{
						{Value: "", Label: "自动（优先国内镜像并自动回退）"},
						{Value: "cn", Label: "国内加速源（npmmirror / 清华 PyPI）"},
						{Value: "official", Label: "官方源"},
					}, curMirror, func(next string) {
						tc.netMirrorDraft = next
						p.bumpUI()
					})
				})
			},
		)
	}

	// 3. Inline Batch Bootstrap Panel (一键初始化)
	if tc.bootstrapOpen {
		var chosenIDs []string
		for _, item := range tc.report.Items {
			if tc.bootstrapSelected[item.ID] {
				chosenIDs = append(chosenIDs, item.ID)
			}
		}
		braunCard(pal, "tc-bootstrap-card",
			"一键环境初始化（"+p.toolchainEnvName(tc.envID)+"）",
			"勾选要安装的运行环境与 Agent，系统将按前置依赖拓扑顺序自动完成安装与热注册。",
			func() {
				braunButton(pal, "tc-boot-close", btnSecondary, "", "取消", false).OnClick(func() {
					tc.bootstrapOpen = false
					p.bumpUI()
				})
				startLbl := fmt.Sprintf("开始批量安装 (%d)", len(chosenIDs))
				braunButton(pal, "tc-boot-start", btnAccent, "download", startLbl, len(chosenIDs) == 0 || jobRunning || p.client == nil).OnClick(func() {
					p.startToolchainInstallAsync(
						chosenIDs,
						fmt.Sprintf("环境初始化（%s · %d 项）", p.toolchainEnvName(tc.envID), len(chosenIDs)),
					)
					p.bumpUI()
				})
			},
			func() {
				if len(tc.report.Items) == 0 {
					ui.Text("尚未获取可安装清单，请先点击「重新体检」。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
					for _, item := range tc.report.Items {
						item := item
						checked := tc.bootstrapSelected[item.ID]
						btnAttrs := []s.Attr{
							s.Padding(7, 10), s.Gap(7), s.Radius(8), s.Align(s.Center), s.Cursor(s.CursorPointer),
						}
						if checked {
							btnAttrs = append(btnAttrs, s.Background(pal.OrangeSoft), s.BorderWidth(1), s.BorderColor(st.orangeBar))
						} else {
							btnAttrs = append(btnAttrs,
								s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border),
								s.Hover(s.Background(st.railHover), s.BorderWidth(1), s.BorderColor(pal.BorderStrong)),
							)
						}
						btn := ui.ButtonBase().Key("tc-boot-chk-" + item.ID).
							Style(btnAttrs...).
							Label("选择安装 " + item.Name)
						btn.Children(func() {
							mark := "☐"
							markCol := pal.Subtle
							if checked {
								mark = "☑"
								markCol = st.orangeBar
							}
							ui.Text(mark).Style(s.FontSize(13), s.TextColor(markCol))
							ui.Text(item.Name).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.Ink))
							if item.Installed {
								braunPill(st.okBg, st.okFg, st.okBorder, nil, "已装")
							} else {
								braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "未安装")
							}
						})
						btn.OnClick(func() {
							if tc.bootstrapSelected == nil {
								tc.bootstrapSelected = map[string]bool{}
							}
							tc.bootstrapSelected[item.ID] = !checked
							p.bumpUI()
						})
					}
				})
			},
		)
	}

	// 4. Live Install Job Progress & Streaming Log Card
	if tc.startingJob || tc.activeJob != nil {
		jobTitle := "正在启动安装任务…"
		jobStatus := "running"
		jobDetail := "正在向本机服务提交安装任务…"
		jobLog := ""
		progressLabel := ""
		if tc.activeJob != nil {
			jobTitle = firstNonEmpty(tc.activeJob.Title, "工具链安装任务")
			jobStatus = firstNonEmpty(tc.activeJob.Status, "running")
			jobDetail = tc.activeJob.Detail
			jobLog = tc.activeJob.Log
			if tc.activeJob.Total > 0 {
				cur := tc.activeJob.Current
				if cur < 0 {
					cur = 0
				}
				progressLabel = fmt.Sprintf("%d / %d", cur, tc.activeJob.Total)
			}
		}

		braunCard(pal, "tc-job-card", jobTitle, jobDetail, func() {
			if progressLabel != "" {
				braunPill(st.inputBg, pal.Muted, pal.Border, nil, progressLabel)
			}
			switch jobStatus {
			case "completed":
				dot := st.okFg
				braunPill(st.okBg, st.okFg, st.okBorder, &dot, "安装完成")
			case "failed":
				dot := st.dangerFg
				braunPill(st.dangerBg, st.dangerFg, st.dangerBorder, &dot, "安装失败")
			case "cancelled":
				braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "已取消")
			default:
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					theme.LiveSpinner(pal, 13)
					braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "安装中")
				})
			}
			if jobStatus == "running" && tc.activeJob != nil && tc.activeJob.ID != "" {
				cancelLbl := "取消安装"
				if tc.cancellingJob {
					cancelLbl = "取消中…"
				}
				braunButton(pal, "tc-job-cancel", btnDanger, "x", cancelLbl, tc.cancellingJob).OnClick(func() {
					p.cancelToolchainInstallAsync(tc.activeJob.ID)
					p.bumpUI()
				})
			} else if !tc.startingJob {
				braunButton(pal, "tc-job-dismiss", btnSecondary, "x", "关闭日志", false).OnClick(func() {
					tc.activeJob = nil
					p.bumpUI()
				})
			}
		}, func() {
			displayLog := strings.TrimSpace(jobLog)
			if displayLog == "" {
				if jobStatus == "running" {
					displayLog = "正在下载并执行安装脚本，请稍候…"
				} else {
					displayLog = firstNonEmpty(jobDetail, "无额外日志输出")
				}
			} else if len(displayLog) > 6000 {
				displayLog = "...（已省略较早输出）\n" + displayLog[len(displayLog)-6000:]
			}

			logColor := s.RGB(134, 239, 172)
			if jobStatus == "failed" {
				logColor = s.RGB(252, 165, 165)
			}
			ui.Column().
				Key("tc-job-log-well").
				Style(s.Width(s.Fill), s.MaxHeight(260), s.Radius(9), s.Background(s.RGB(12, 15, 22)), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Overflow(s.Clip)).
				Children(func() {
					ui.ScrollView().Key("tc-job-log-scroll").
						Style(s.Width(s.Fill), s.MaxHeight(260)).
						Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
								ui.Text(displayLog).
									Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(logColor)).
									Selectable()
							})
						})
				})
		})
	}

	// 5. Inline Custom Executable Path Editor
	if tc.pathTargetID != "" {
		braunCard(pal, "tc-path-editor-card",
			fmt.Sprintf("指定 %s 可执行文件路径（%s）", firstNonEmpty(tc.pathTargetName, tc.pathTargetID), p.toolchainEnvName(tc.envID)),
			"输入本机已安装可执行文件的绝对路径；留空并保存可恢复默认 PATH 自动探测。",
			func() {
				braunButton(pal, "tc-path-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					tc.pathTargetID = ""
					tc.pathTargetName = ""
					tc.pathValidateMsg = ""
					p.bumpUI()
				})
				valLbl := "校验路径"
				if tc.validatingPath {
					valLbl = "校验中…"
				}
				braunButton(pal, "tc-path-validate", btnSecondary, "search", valLbl, p.bindInputDisabled(func() bool {
					return tc.validatingPath || strings.TrimSpace(tc.pathDraft) == "" || p.client == nil
				})).OnClick(func() {
					p.validateToolchainPathAsync(tc.envID, tc.pathTargetID, tc.pathDraft)
					p.bumpUI()
				})
				saveLbl := "校验并保存"
				if tc.savingPath {
					saveLbl = "保存中…"
				}
				braunButton(pal, "tc-path-save", btnPrimary, "check", saveLbl, tc.savingPath || p.client == nil).OnClick(func() {
					p.saveToolchainPathAsync(tc.envID, tc.pathTargetID, tc.pathDraft)
					p.bumpUI()
				})
			},
			func() {
				braunFieldInput(pal, "tc-path-input", "可执行文件绝对路径", `例如 C:\Users\...\uv.exe 或 /usr/local/bin/codex`, &tc.pathDraft, false, p.bumpInput)
				if tc.pathValidateMsg != "" {
					kind := "error"
					if tc.pathValidateOK {
						kind = "success"
					}
					braunBanner(pal, "tc-path-val-banner", kind, tc.pathValidateMsg)
				}
			},
		)
	}

	// 6. Section A — AI Agent 引擎
	var visibleAgents []api.ToolchainItemStatus
	for _, item := range agentItems {
		if matchesQuery(item) {
			visibleAgents = append(visibleAgents, item)
		}
	}
	if len(visibleAgents) > 0 {
		stSectionBlock(pal, "tc-agents-section",
			"AI Agent 引擎",
			"一键安装或定位本机 Codex、Hermes、Antigravity、Grok 等原生 AI 引擎，安装完成后自动写入配置并热加载小内核。",
			func() {
				braunPill(st.inputBg, pal.Muted, pal.Border, nil, fmt.Sprintf("已装 %d / %d", agentReady, len(agentItems)))
			},
			func() {
				p.renderToolchainGrid(pal, st, "tc-agent", visibleAgents, jobRunning)
			},
		)
	}

	// 7. Section B — 常用开发工具链
	var rawTools []api.ToolchainItemStatus
	switch tc.groupFilter {
	case "core":
		rawTools = coreTools
	case "extra":
		rawTools = extraTools
	default:
		rawTools = allTools
	}
	var visibleTools []api.ToolchainItemStatus
	for _, item := range rawTools {
		if matchesQuery(item) {
			visibleTools = append(visibleTools, item)
		}
	}
	if q != "" && len(visibleTools) == 0 {
		// If current sub-filter hid matching tools during search, search across allTools.
		for _, item := range allTools {
			if matchesQuery(item) {
				visibleTools = append(visibleTools, item)
			}
		}
	}

	stSectionBlock(pal, "tc-tools-section",
		"常用开发工具链与基础运行时",
		"核心工具（uv / uvx、Node.js / npm、Git、ripgrep）与扩展工具（gh、jq、fd、pnpm、uv Python）；Windows 免管理员权限自动安装便携版。",
		func() {
			braunSegmented(pal, "tc-tool-group", []segOption{
				{Value: "core", Label: fmt.Sprintf("核心工具 (%d)", len(coreTools))},
				{Value: "extra", Label: fmt.Sprintf("扩展工具 (%d)", len(extraTools))},
				{Value: "all", Label: fmt.Sprintf("全部 (%d)", len(allTools))},
			}, tc.groupFilter, func(next string) {
				tc.groupFilter = next
				p.bumpUI()
			})
		},
		func() {
			if len(visibleTools) == 0 {
				if tc.loading {
					ui.Text("正在检测工具链状态…").Style(s.FontSize(12), s.TextColor(pal.Muted))
				} else {
					ui.Text("暂无匹配的工具链项目，可切换筛选标签或点击上方「重新体检」。").Style(s.FontSize(12), s.TextColor(pal.Subtle))
				}
				return
			}
			p.renderToolchainGrid(pal, st, "tc-tool", visibleTools, jobRunning)
		},
	)
}

func (p *Page) renderToolchainGrid(pal theme.Palette, st settingsTokens, keyPrefix string, items []api.ToolchainItemStatus, jobRunning bool) {
	c := ui.Current()
	var winW float32
	if c != nil {
		winW = c.Size().Get().Width
	}
	twoCol := winW == 0 || winW >= 820
	ui.Column().Key(keyPrefix+"-grid").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		if !twoCol {
			for i, item := range items {
				p.renderToolchainItemCard(pal, st, fmt.Sprintf("%s-%d-%s", keyPrefix, i, item.ID), item, jobRunning)
			}
			return
		}
		for i := 0; i < len(items); i += 2 {
			left := items[i]
			hasRight := i+1 < len(items)
			var right api.ToolchainItemStatus
			if hasRight {
				right = items[i+1]
			}
			ui.Row().
				Key(fmt.Sprintf("%s-row-%d", keyPrefix, i/2)).
				Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Stretch)).
				Children(func() {
					p.renderToolchainItemCard(pal, st, fmt.Sprintf("%s-%d-%s", keyPrefix, i, left.ID), left, jobRunning)
					if hasRight {
						p.renderToolchainItemCard(pal, st, fmt.Sprintf("%s-%d-%s", keyPrefix, i+1, right.ID), right, jobRunning)
					} else {
						ui.Box().Style(s.Grow(1), s.MinWidth(0))
					}
				})
		}
	})
}

func (p *Page) renderToolchainItemCard(pal theme.Palette, st settingsTokens, key string, item api.ToolchainItemStatus, jobRunning bool) {
	isBroken := !item.Installed && (item.Readiness == "broken" || strings.TrimSpace(item.Executable) != "")

	badgeBg, badgeFg, badgeBdr := st.warnBg, st.warnFg, st.warnBorder
	badgeTxt := "未安装"
	var badgeDot *s.Color
	switch {
	case item.Installed && item.Readiness == "ready":
		badgeBg, badgeFg, badgeBdr = st.okBg, st.okFg, st.okBorder
		dot := st.okFg
		badgeDot = &dot
		if item.Version != "" {
			badgeTxt = "v" + strings.TrimPrefix(item.Version, "v")
		} else {
			badgeTxt = "已就绪"
		}
	case item.Installed:
		badgeBg, badgeFg, badgeBdr = st.warnBg, st.warnFg, st.warnBorder
		dot := st.warnFg
		badgeDot = &dot
		if item.Version != "" {
			badgeTxt = "待配置 v" + strings.TrimPrefix(item.Version, "v")
		} else {
			badgeTxt = "已安装 · 待配置"
		}
	case isBroken:
		badgeBg, badgeFg, badgeBdr = st.dangerBg, st.dangerFg, st.dangerBorder
		dot := st.dangerFg
		badgeDot = &dot
		badgeTxt = "安装损坏"
	}

	card := ui.Column().
		Key(key).
		Style(s.Grow(1), s.MinWidth(0), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border))
	card.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Start)).Children(func() {
			// Icon well
			ui.Box().
				Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(st.paperBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
				Children(func() {
					if item.Kind == "agent" {
						if bmp := theme.AgentBrandBitmap(item.ID, pal.Dark); bmp != nil {
							ui.Image(bmp).Fit(ui.Contain).Style(s.Width(20), s.Height(20))
							return
						}
					}
					iconName := "terminal"
					if item.Kind == "agent" {
						iconName = "bot"
					} else if item.ID == "git" || item.ID == "gh" {
						iconName = "git-branch"
					} else if item.ID == "node" || item.ID == "uv" || item.ID == "python" {
						iconName = "cpu"
					}
					if svg := theme.Icon(iconName); svg != nil {
						ui.Icon(svg).Style(s.FontSize(15), s.TextColor(pal.Ink))
					}
				})

			agentPluginID := ""
			agentEnabled := true
			if item.Kind == "agent" {
				agentPluginID = state.AgentPluginID(item.ID)
				if agentPluginID != "" {
					agentEnabled = p.isPluginEnabledLocal(agentPluginID)
				}
			}

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(firstNonEmpty(item.Name, item.ID)).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink))
					if agentPluginID != "" {
						if agentEnabled {
							dot := st.okFg
							braunPill(st.okBg, st.okFg, st.okBorder, &dot, "已启用")
						} else {
							braunPill(st.keyBg, pal.Subtle, pal.Border, nil, "已停用")
						}
					}
					braunPill(badgeBg, badgeFg, badgeBdr, badgeDot, badgeTxt)
					if item.Installed && !item.InPath {
						braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "托管目录")
					}
					if item.Kind == "agent" && item.Installed && item.RegisteredInDaemon != nil && !*item.RegisteredInDaemon {
						braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "待接入小内核")
					}
				})
				if item.Description != "" {
					ui.Text(item.Description).Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(pal.Muted))
				}
			})

			if agentPluginID != "" {
				braunSwitch(pal, key+"-agent-sw-"+agentPluginID, "开关插件 "+agentPluginID, agentEnabled, false, func() {
					p.requestTogglePlugin(api.PluginSummary{
						ID:     agentPluginID,
						Name:   firstNonEmpty(item.Name, item.ID),
						Source: "builtin",
					}, !agentEnabled)
					p.bumpUI()
				})
			}
		})

		if item.Executable != "" {
			ui.Text(item.Executable).
				Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(pal.Subtle), s.SingleLine(true), s.Ellipsis("…"))
		}
		if len(item.MissingDependencies) > 0 && !item.Installed {
			ui.Text("将自动补齐前置依赖："+strings.Join(item.MissingDependencies, "、")).
				Style(s.FontSize(11), s.TextColor(st.orangeBar))
		}
		if hint := firstNonEmpty(item.ReadinessDetail, item.Detail, item.PathHint); hint != "" {
			hintCol := pal.Muted
			if isBroken || (!item.Installed && item.PathHint != "") {
				hintCol = st.warnFg
			}
			ui.Text(hint).Style(s.FontSize(11), s.LineHeight(1.4), s.TextColor(hintCol))
		}
		if item.RequiresDaemonRestart {
			ui.Text("已写入小内核配置；如尚未生效可通过托盘刷新或重启小内核。").
				Style(s.FontSize(11), s.TextColor(st.warnFg))
		}

		ui.Box().Style(s.Grow(1))

		// Action footer
		ui.Row().
			Style(s.Width(s.Fill), s.Padding(8, 0, 0, 0), s.BorderColor(pal.Border), s.Gap(8), s.Align(s.Center), s.Wrap(true), s.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				installTone := btnAccent
				installLbl := "一键安装"
				if isBroken {
					installLbl = "重新安装"
				} else if item.Installed {
					installTone = btnSecondary
					installLbl = "重装 / 升级"
				}
				canAutoInstall := len(item.Recipes) > 0
				braunAccessButton(pal, key+"-install", installTone, "download", installLbl, installLbl+" "+item.Name, jobRunning || p.client == nil || !canAutoInstall).OnClick(func() {
					p.startToolchainInstallAsync(
						[]string{item.ID},
						fmt.Sprintf("安装 %s（%s）", firstNonEmpty(item.Name, item.ID), p.toolchainEnvName(p.plugins.tc.envID)),
					)
					p.bumpUI()
				})
				braunAccessButton(pal, key+"-path", btnSoft, "sliders", "指定路径", "指定路径 "+item.Name, p.client == nil).OnClick(func() {
					p.plugins.tc.pathTargetID = item.ID
					p.plugins.tc.pathTargetName = firstNonEmpty(item.Name, item.ID)
					p.plugins.tc.pathDraft = firstNonEmpty(item.CustomExecutable, item.Executable)
					p.plugins.tc.pathValidateMsg = ""
					p.plugins.tc.pathValidateOK = false
					p.bumpUI()
				})
			})
	})
}

func isToolchainSearchQuery(q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return false
	}
	for _, kw := range []string{"uv", "uvx", "node", "npm", "npx", "git", "python", "rg", "ripgrep", "pnpm", "jq", "fd", "gh", "codex", "hermes", "grok", "antigravity", "运行时", "工具链", "runtime", "toolchain"} {
		if strings.Contains(q, kw) {
			return true
		}
	}
	return false
}
