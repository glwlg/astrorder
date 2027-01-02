package settings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type connectionsTabState struct {
	snap           api.ConnectionsSnapshot
	envs           []api.EnvironmentInfo
	selectedHostID string
	editorOpen     bool
	editID         string
	editName       string
	editHost       string
	editPort       string
	editUser       string
	editKeyPath    string
	editWork       string
	testResults    map[string]string

	// Batch Agent CLI version inspection & upgrade center (1:1 EnvironmentConnections.tsx)
	upgradeOpen       bool
	upgradeMode       string // "all" | "node"
	upgradeLoading    bool
	upgradeTargets    []api.AgentUpgradeTarget
	upgradeTargetsErr string
	upgradeSelected   map[string]bool
	upgradeStarting   bool
	upgradeCancelling bool
	upgradeJob        *api.AgentUpgradeJob
	upgradeJobErr     string
}

func (p *Page) initConnectionsDefaults() {
	p.connections = connectionsTabState{
		selectedHostID:  "local",
		editPort:        "22",
		testResults:     make(map[string]string),
		upgradeMode:     "all",
		upgradeSelected: make(map[string]bool),
		envs: []api.EnvironmentInfo{
			{ID: "local", Kind: "local", Name: "本机环境 (Local)", State: "connected"},
		},
	}
}

func (p *Page) loadConnectionsAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			snap    api.ConnectionsSnapshot
			snapErr error
			envs    []api.EnvironmentInfo
			envErr  error
			jobs    []api.AgentUpgradeJob
		)
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			snap, snapErr = p.client.GetConnections(ctx)
		}()
		go func() {
			defer wg.Done()
			envs, envErr = p.client.ListEnvironments(ctx)
		}()
		go func() {
			defer wg.Done()
			if list, err := p.client.ListAgentUpgradeJobs(ctx); err == nil {
				jobs = list
			}
		}()
		wg.Wait()

		var activeJob *api.AgentUpgradeJob
		for i := range jobs {
			if jobs[i].Status == "running" {
				cp := jobs[i]
				activeJob = &cp
				break
			}
		}

		p.mu.Lock()
		p.inbox.tabBusy[state.SettingsTabConnections] = false
		if snapErr != nil && envErr != nil {
			p.inbox.tabErr[state.SettingsTabConnections] = "加载环境连接失败：" + snapErr.Error()
		} else {
			p.inbox.connsSnap = snap
			if len(envs) > 0 {
				p.inbox.envs = envs
			}
			p.inbox.hasConnections = true
			delete(p.inbox.tabErr, state.SettingsTabConnections)
		}
		if activeJob != nil && p.inbox.upgradePollGen == 0 {
			p.inbox.upgradeJob = activeJob
			p.inbox.upgradeJobErr = ""
			p.inbox.hasUpgradeJob = true
		}
		p.mu.Unlock()
		if activeJob != nil {
			p.pollAgentUpgradeJobAsync(activeJob.ID)
		}
		p.notifyAsync()
	}()
}

func (p *Page) drainConnectionsLocked() {
	if p.inbox.hasConnections {
		p.inbox.hasConnections = false
		p.connections.snap = p.inbox.connsSnap
		if len(p.inbox.envs) > 0 {
			p.connections.envs = append([]api.EnvironmentInfo(nil), p.inbox.envs...)
			found := false
			for _, e := range p.connections.envs {
				if e.ID == p.connections.selectedHostID {
					found = true
					break
				}
			}
			if !found {
				p.connections.selectedHostID = p.connections.envs[0].ID
			}
		}
	}
	for k, msg := range p.inbox.connTestMsg {
		p.connections.testResults[k] = msg
		delete(p.inbox.connTestMsg, k)
	}
	if p.inbox.hasUpgradeTargets {
		p.inbox.hasUpgradeTargets = false
		p.connections.upgradeLoading = false
		p.connections.upgradeTargetsErr = p.inbox.upgradeTargetsErr
		if p.inbox.upgradeTargetsErr == "" {
			p.connections.upgradeTargets = append([]api.AgentUpgradeTarget(nil), p.inbox.upgradeTargets...)
			// Auto-select targets with available updates in the current scope (1:1 EnvironmentConnections.tsx).
			sel := make(map[string]bool)
			for _, t := range p.filteredUpgradeTargets() {
				if t.HasUpdate {
					sel[t.ID] = true
				}
			}
			p.connections.upgradeSelected = sel
		}
	}
	if p.inbox.hasUpgradeJob {
		p.inbox.hasUpgradeJob = false
		p.connections.upgradeStarting = false
		if p.inbox.upgradeJobErr != "" {
			p.connections.upgradeJobErr = p.inbox.upgradeJobErr
			p.connections.upgradeCancelling = false
		} else if p.inbox.upgradeJob != nil {
			cp := *p.inbox.upgradeJob
			p.connections.upgradeJob = &cp
			p.connections.upgradeJobErr = ""
			if cp.Status != "running" {
				p.connections.upgradeCancelling = false
			}
		}
	}
}

func (p *Page) isUpgradeJobRunning() bool {
	return p.connections.upgradeStarting || (p.connections.upgradeJob != nil && p.connections.upgradeJob.Status == "running")
}

func (p *Page) filteredUpgradeTargets() []api.AgentUpgradeTarget {
	out := make([]api.AgentUpgradeTarget, 0, len(p.connections.upgradeTargets))
	selEnvID := strings.TrimSpace(p.connections.selectedHostID)
	for _, t := range p.connections.upgradeTargets {
		if p.store != nil && !p.store.IsAgentKindEnabled(t.Kind) {
			continue
		}
		if p.connections.upgradeMode == "node" && selEnvID != "" {
			connID := strings.TrimSpace(t.ConnectionID)
			if selEnvID == "local" {
				if connID != "" && connID != "local" {
					continue
				}
			} else if connID != selEnvID {
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func (p *Page) openAgentUpgradePanel(mode string) {
	if mode != "node" {
		mode = "all"
	}
	if p.connections.upgradeJob != nil && p.connections.upgradeJob.Status != "running" {
		p.connections.upgradeJob = nil
		p.connections.upgradeJobErr = ""
	}
	p.connections.upgradeMode = mode
	p.connections.upgradeOpen = true
	if p.isUpgradeJobRunning() {
		return
	}
	p.fetchUpgradeTargetsAsync()
}

func (p *Page) fetchUpgradeTargetsAsync() {
	if p.client == nil {
		p.connections.upgradeLoading = false
		p.connections.upgradeTargetsErr = "离线模式无法检测 Agent 版本"
		return
	}
	p.connections.upgradeLoading = true
	p.connections.upgradeTargetsErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		items, err := p.client.GetAgentUpgradeTargets(ctx)
		p.mu.Lock()
		if err != nil {
			p.inbox.upgradeTargetsErr = "读取 Agent 版本列表失败：" + err.Error()
		} else {
			p.inbox.upgradeTargets = items
			p.inbox.upgradeTargetsErr = ""
		}
		p.inbox.hasUpgradeTargets = true
		p.mu.Unlock()
		if err != nil {
			p.pushToast("读取 Agent 版本列表失败："+err.Error(), state.ToastError)
		}
		p.notifyAsync()
	}()
}

func (p *Page) startAgentBatchUpgradeAsync() {
	if p.isUpgradeJobRunning() {
		return
	}
	targets := p.filteredUpgradeTargets()
	chosen := make([]string, 0, len(targets))
	for _, t := range targets {
		if p.connections.upgradeSelected[t.ID] {
			chosen = append(chosen, t.ID)
		}
	}
	if len(chosen) == 0 {
		p.pushToast("请至少勾选一个要升级的 Agent", state.ToastInfo)
		return
	}
	title := fmt.Sprintf("批量升级 Agent (%d)", len(chosen))
	if p.connections.upgradeMode == "node" {
		envName := p.envDisplayName(p.connections.selectedHostID)
		title = fmt.Sprintf("批量升级 [%s] Agent (%d)", envName, len(chosen))
	}
	if p.client == nil {
		p.pushToast("离线模式无法执行升级", state.ToastError)
		return
	}
	p.connections.upgradeStarting = true
	p.connections.upgradeJobErr = ""
	p.connections.upgradeJob = nil
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		job, err := p.client.StartAgentUpgradeJob(ctx, chosen, title)
		if err != nil {
			p.mu.Lock()
			p.inbox.upgradeJobErr = "启动批量升级失败：" + err.Error()
			p.inbox.hasUpgradeJob = true
			p.mu.Unlock()
			p.pushToast("启动批量升级失败："+err.Error(), state.ToastError)
			p.notifyAsync()
			return
		}
		cp := job
		p.mu.Lock()
		p.inbox.upgradeJob = &cp
		p.inbox.upgradeJobErr = ""
		p.inbox.hasUpgradeJob = true
		p.mu.Unlock()
		p.pushToast("已启动 "+title, state.ToastInfo)
		p.notifyAsync()
		if job.Status == "running" {
			p.pollAgentUpgradeJobAsync(job.ID)
		} else {
			p.loadConnectionsAsync()
		}
	}()
}

func (p *Page) pollAgentUpgradeJobAsync(jobID string) {
	if p == nil || p.client == nil || strings.TrimSpace(jobID) == "" {
		return
	}
	p.mu.Lock()
	p.inbox.upgradePollGen++
	gen := p.inbox.upgradePollGen
	p.mu.Unlock()

	go func() {
		ticker := time.NewTicker(900 * time.Millisecond)
		defer ticker.Stop()
		transientFailures := 0
		for range ticker.C {
			p.mu.Lock()
			stale := p.inbox.upgradePollGen != gen
			p.mu.Unlock()
			if stale {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			jobs, err := p.client.ListAgentUpgradeJobs(ctx)
			cancel()
			if err != nil {
				transientFailures++
				if transientFailures >= 10 {
					p.mu.Lock()
					p.inbox.upgradeJobErr = "轮询升级进度失败：" + err.Error()
					p.inbox.hasUpgradeJob = true
					p.mu.Unlock()
					p.notifyAsync()
					return
				}
				continue
			}
			transientFailures = 0

			var matched *api.AgentUpgradeJob
			for i := range jobs {
				if jobs[i].ID == jobID {
					cp := jobs[i]
					matched = &cp
					break
				}
			}
			if matched == nil {
				return
			}
			p.mu.Lock()
			p.inbox.upgradeJob = matched
			p.inbox.upgradeJobErr = ""
			p.inbox.hasUpgradeJob = true
			p.mu.Unlock()

			if matched.Status != "running" {
				switch matched.Status {
				case "completed":
					p.pushToast(firstNonEmpty(matched.Detail, "Agent 批量升级完成"), state.ToastSuccess)
				case "cancelled":
					p.pushToast(firstNonEmpty(matched.Detail, "已中止 Agent 批量升级"), state.ToastInfo)
				default:
					p.pushToast(firstNonEmpty(matched.Detail, "部分 Agent 升级失败，请查看日志"), state.ToastError)
				}
				p.loadConnectionsAsync()
				p.notifyAsync()
				return
			}
			p.notifyAsync()
		}
	}()
}

func (p *Page) cancelAgentUpgradeJobAsync(jobID string) {
	if p == nil || p.client == nil || strings.TrimSpace(jobID) == "" || p.connections.upgradeCancelling {
		return
	}
	p.connections.upgradeCancelling = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := p.client.CancelAgentUpgradeJob(ctx, jobID); err != nil {
			p.mu.Lock()
			p.inbox.upgradeJobErr = "中止升级失败：" + err.Error()
			p.inbox.hasUpgradeJob = true
			p.mu.Unlock()
			p.pushToast("中止升级失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已发送中止升级请求", state.ToastInfo)
		}
		p.notifyAsync()
	}()
}

// canonicalToolchainEnvID preserves local, wsl:<distro>, and ssh:<id> prefixes
// verbatim while prefixing bare SSH connection IDs with "ssh:".
func canonicalToolchainEnvID(envID string) string {
	clean := strings.TrimSpace(envID)
	if clean == "" || clean == "local" {
		return "local"
	}
	if strings.HasPrefix(clean, "wsl:") || strings.HasPrefix(clean, "ssh:") {
		return clean
	}
	return "ssh:" + clean
}

func (p *Page) envDisplayName(connID string) string {
	connID = strings.TrimSpace(connID)
	if connID == "" || connID == "local" {
		return "本机"
	}
	for _, env := range p.connections.envs {
		if env.ID == connID {
			return firstNonEmpty(env.Name, env.ID)
		}
	}
	for _, rec := range p.connections.snap.SSH {
		if rec.ID == connID {
			return firstNonEmpty(rec.DisplayName, rec.ProfileName, rec.Host, rec.ID)
		}
	}
	return connID
}

func (p *Page) sshEditorPayload() map[string]any {
	port, err := strconv.Atoi(strings.TrimSpace(p.connections.editPort))
	if err != nil || port <= 0 {
		port = 22
	}
	payload := map[string]any{
		"display_name": strings.TrimSpace(p.connections.editName),
		"host":         strings.TrimSpace(p.connections.editHost),
		"port":         port,
		"user":         strings.TrimSpace(p.connections.editUser),
		"workspace":    strings.TrimSpace(p.connections.editWork),
	}
	if keyPath := strings.TrimSpace(p.connections.editKeyPath); keyPath != "" {
		payload["identity_file"] = keyPath
		payload["key_path"] = keyPath
	}
	return payload
}

func (p *Page) saveSSHConnAsync(connID string, payload map[string]any) {
	if p.client == nil {
		id := firstNonEmpty(connID, fmt.Sprintf("ssh-local-%d", len(p.connections.snap.SSH)+1))
		port, _ := payload["port"].(int)
		rec := api.SSHConnectionRecord{
			ID:          id,
			DisplayName: mapString(payload, "display_name"),
			Host:        mapString(payload, "host"),
			Port:        port,
			User:        mapString(payload, "user"),
			KeyPath:     mapString(payload, "key_path"),
			Workspace:   mapString(payload, "workspace"),
			State:       "configured",
		}
		updated := false
		for i := range p.connections.snap.SSH {
			if p.connections.snap.SSH[i].ID == id {
				p.connections.snap.SSH[i] = rec
				updated = true
				break
			}
		}
		if !updated {
			p.connections.snap.SSH = append(p.connections.snap.SSH, rec)
		}
		p.connections.editorOpen = false
		p.pushToast("SSH 连接已保存", state.ToastSuccess)
		return
	}
	p.mu.Lock()
	p.inbox.tabBusy[state.SettingsTabConnections] = true
	p.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if _, err := p.client.SaveSSHConnection(ctx, connID, payload); err != nil {
			p.mu.Lock()
			p.inbox.tabBusy[state.SettingsTabConnections] = false
			p.inbox.tabErr[state.SettingsTabConnections] = "保存 SSH 连接失败：" + err.Error()
			p.mu.Unlock()
			p.notifyAsync()
			return
		}
		p.setTabStatus(state.SettingsTabConnections, "", "SSH 连接已保存")
		p.loadConnectionsAsync()
	}()
}

func (p *Page) testSSHConnAsync(connID, resultKey string, payload map[string]any) {
	key := firstNonEmpty(resultKey, connID, "__editor__")
	if p.client == nil {
		p.connections.testResults[key] = "离线模式：配置参数校验通过"
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := p.client.TestSSHConnection(ctx, connID, payload)
		msg := "SSH 连通性测试通过"
		if err != nil {
			msg = "SSH 测试失败：" + err.Error()
		} else if ok, found := mapBool(res, "ok"); found && !ok {
			msg = "SSH 未连通：" + firstNonEmpty(mapString(res, "error", "detail"), "请检查主机/密钥")
		} else if detail := mapString(res, "detail"); detail != "" {
			msg = detail
		}
		p.mu.Lock()
		p.inbox.connTestMsg[key] = msg
		p.mu.Unlock()
		p.notifyAsync()
	}()
}

func (p *Page) renderConnectionsTab(pal theme.Palette) {
	busy, _, _ := p.tabMeta(state.SettingsTabConnections)
	st := tokensFor(pal)

	// 1:1 WebView heading (AgentsPage.tsx + EnvironmentConnections.tsx)
	upgradeRunning := p.isUpgradeJobRunning()
	settingsPageHeading(pal, "环境与 Agent 连接", "管理本机、WSL 与 SSH 远程运行环境及各托管 AI Agent 引擎的在线连接状态", busy, func() {
		allUpgradeLbl := "全节点升级"
		allUpgradeTone := btnSoft
		if upgradeRunning {
			allUpgradeLbl = "升级进行中…"
			allUpgradeTone = btnAccent
		}
		braunAccessButton(pal, "conn-upgrade-all-top", allUpgradeTone, "trending-up", allUpgradeLbl, "全节点升级", p.client == nil).OnClick(func() {
			p.openAgentUpgradePanel("all")
			p.bumpUI()
		})
		braunButton(pal, "conn-refresh-btn", btnSecondary, "refresh", "刷新", busy).OnClick(func() {
			p.ensureTabLoaded(state.SettingsTabConnections, true)
			p.bumpUI()
		})
		lbl := "添加 SSH 连接"
		if p.connections.editorOpen {
			lbl = "收起表单"
		}
		braunButton(pal, "conn-toggle-editor", btnAccent, "plus", lbl, false).OnClick(func() {
			if p.connections.editorOpen {
				p.connections.editorOpen = false
			} else {
				p.connections.editorOpen = true
				p.connections.editID = ""
				p.connections.editName = ""
				p.connections.editHost = ""
				p.connections.editPort = "22"
				p.connections.editUser = ""
				p.connections.editKeyPath = ""
				p.connections.editWork = ""
				delete(p.connections.testResults, "__editor__")
			}
			p.bumpUI()
		})
	})

	if p.connections.upgradeOpen {
		p.renderAgentUpgradePanel(pal)
	}

	if p.connections.editorOpen {
		p.renderSSHEditor(pal)
	}

	// 1. Split Host List (220px) + Host Detail Pane matching EnvironmentConnections.tsx
	selectedIdx := 0
	for i, env := range p.connections.envs {
		if env.ID == p.connections.selectedHostID {
			selectedIdx = i
			break
		}
	}

	ui.Row().Key("conn-split-layout").Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
		// Left Host-List Pane (220px)
		leftPane := ui.Column().
			Key("conn-host-list").
			Style(s.Width(220), s.NoShrink(true), s.Padding(12), s.Gap(6), s.Radius(12), s.Background(st.railBg), s.BorderWidth(1), s.BorderColor(pal.Border))
		leftPane.Children(func() {
			ui.Textf("主机节点 (%d)", len(p.connections.envs)).
				Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(650), s.TextColor(pal.Subtle), s.Padding(2, 6, 4, 6))

			for i, env := range p.connections.envs {
				env := env
				active := i == selectedIdx
				dot := st.okFg
				if env.State != "" && env.State != "connected" && env.State != "ready" && env.State != "online" {
					dot = st.warnFg
				}
				btnAttrs := []s.Attr{
					s.Width(s.Fill), s.Padding(8, 10, 8, 13), s.Gap(8), s.Radius(9),
					s.Align(s.Center), s.Cursor(s.CursorPointer),
				}
				if active {
					btnAttrs = append(btnAttrs,
						s.Background(st.keyBg),
						s.BorderWidth(1, 1, 2, 1),
						s.BorderColor(st.keyBorder),
						s.Shadow(
							s.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: st.keyHighlight, Inset: true},
							s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: st.keyShadow},
						),
					)
				} else {
					btnAttrs = append(btnAttrs,
						s.BorderWidth(1),
						s.BorderColor(s.Transparent),
						s.Hover(s.Background(st.railHover), s.BorderWidth(1), s.BorderColor(pal.Border)),
					)
				}
				btn := ui.ButtonBase().Key("conn-host-item-" + env.ID).
					Style(btnAttrs...).
					Label("选择主机 " + firstNonEmpty(env.Name, env.ID))
				btn.Children(func() {
					if active {
						ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(7), s.Width(3), s.Height(20), s.Background(st.orangeBar), s.Radius(0, 3, 3, 0))
					}
					theme.StatusDot(dot, 7)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
						ui.Text(firstNonEmpty(env.Name, env.ID)).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
						ui.Text(strings.ToUpper(firstNonEmpty(env.Kind, "local"))).Style(s.Font("monospace"), s.FontSize(10), s.TextColor(pal.Muted))
					})
				})
				btn.OnClick(func() {
					p.connections.selectedHostID = env.ID
					p.bumpUI()
				})
			}

			// WSL Distros summary
			if len(p.connections.snap.WSL) > 0 {
				ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 2), s.Background(st.rim))
				ui.Text("已检测 WSL 发行版").Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(pal.Subtle), s.Padding(0, 4))
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(4)).Children(func() {
					for _, w := range p.connections.snap.WSL {
						name := firstNonEmpty(mapString(w, "name", "distro", "id"), "WSL")
						braunPill(pal.BlueSoft, pal.Blue, pal.Blue, nil, name)
					}
				})
			}

			// Bottom rail quick batch upgrade entry (1:1 EnvironmentConnections.tsx)
			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Margin(6, 2), s.Background(st.rim))
			railUpgradeLbl := "全节点一键升级"
			if upgradeRunning {
				railUpgradeLbl = "查看升级进度…"
			}
			braunAccessButton(pal, "conn-upgrade-all-rail", btnSoft, "trending-up", railUpgradeLbl, "全节点一键升级", p.client == nil).OnClick(func() {
				p.openAgentUpgradePanel("all")
				p.bumpUI()
			})
		})

		// Right Host-Detail Pane
		ui.Column().Key("conn-host-detail").Style(s.Grow(1), s.MinWidth(0), s.Gap(12)).Children(func() {
			if len(p.connections.envs) == 0 {
				braunCard(pal, "conn-no-envs", "暂无可用运行环境", "点击右上角「刷新」探测本机或远程主机环境。", nil, nil)
				return
			}
			env := p.connections.envs[selectedIdx]
			dot := st.okFg
			if env.State != "" && env.State != "connected" && env.State != "ready" && env.State != "online" {
				dot = st.warnFg
			}
			braunCard(pal, "conn-env-detail-"+env.ID, firstNonEmpty(env.Name, env.ID), firstNonEmpty(env.Detail, "管理此运行环境上已安装的 AI Agent 守护进程与工作目录"), func() {
				braunPill(st.inputBg, pal.Muted, pal.Border, nil, strings.ToUpper(firstNonEmpty(env.Kind, "local")))
				if env.OS != "" {
					braunPill(st.inputBg, pal.Subtle, pal.Border, nil, env.OS)
				}
				braunPill(st.inputBg, dot, pal.Border, &dot, firstNonEmpty(env.State, "connected"))
			}, func() {
				// Dedicated non-cramped node action bar (1:1 EnvironmentConnections.tsx header actions)
				ui.Row().Key("env-actions-"+env.ID).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
					tcEnvID := canonicalToolchainEnvID(env.ID)
					braunAccessButton(pal, "env-init-"+env.ID, btnSoft, "rocket", "初始化环境", "初始化环境 "+env.Name, false).OnClick(func() {
						p.OpenPluginsToolchain(tcEnvID)
						p.bumpUI()
					})
					nodeUpLbl := "升级本节点 Agent"
					if upgradeRunning {
						nodeUpLbl = "查看升级进度"
					}
					braunAccessButton(pal, "env-upgrade-"+env.ID, btnSoft, "trending-up", nodeUpLbl, "升级本节点 Agent", p.client == nil).OnClick(func() {
						p.openAgentUpgradePanel("node")
						p.bumpUI()
					})
					braunAccessButton(pal, "env-disc-"+env.ID, btnSecondary, "search", "探测 Agent", "探测环境 "+env.Name, p.client == nil).OnClick(func() {
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
							defer cancel()
							if _, err := p.client.DiscoverEnvironment(ctx, env.ID); err != nil {
								p.setTabStatus(state.SettingsTabConnections, "环境探测失败："+err.Error(), "")
							} else {
								p.setTabStatus(state.SettingsTabConnections, "", "已完成环境 Agent 探测："+env.Name)
								p.loadConnectionsAsync()
							}
							p.notifyAsync()
						}()
					})
				})
				visibleAgents := make([]map[string]any, 0, len(env.Agents))
				for ai, ag := range env.Agents {
					kind := firstNonEmpty(mapString(ag, "kind", "id", "name"), fmt.Sprintf("agent-%d", ai))
					if p.store != nil && !p.store.IsAgentKindEnabled(kind) {
						continue
					}
					visibleAgents = append(visibleAgents, ag)
				}
				if len(env.Agents) == 0 {
					ui.Text("点击右上角「探测 Agent」检查此环境中已安装的 Antigravity / Codex / Hermes / Grok。").
						Style(s.FontSize(12), s.TextColor(pal.Subtle))
					return
				}
				if len(visibleAgents) == 0 {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
						ui.Text("当前没有已启用的 Agent 引擎插件，可在「功能与插件 → Agent 引擎」中按需启用。").
							Style(s.FontSize(12), s.TextColor(pal.Subtle))
						braunButton(pal, "env-goto-plugins-"+env.ID, btnSoft, "puzzle", "前往插件管理启用 Agent", false).OnClick(func() {
							p.SetTab(state.SettingsTabPlugins)
							p.plugins.category = PluginCatAgent
							p.bumpUI()
						})
					})
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
					for ai, ag := range visibleAgents {
						kind := firstNonEmpty(mapString(ag, "kind", "id", "name"), fmt.Sprintf("agent-%d", ai))
						agState := firstNonEmpty(mapString(ag, "status", "state"), "idle")
						connected := agState == "connected" || agState == "ready" || agState == "running"
						dotCol := pal.Subtle
						if connected {
							dotCol = st.okFg
						}
						action := "connect"
						actionLbl := "连接"
						if connected {
							action = "disconnect"
							actionLbl = "断开"
						}
						ui.Row().
							Key(fmt.Sprintf("env-%s-ag-%d-%s", env.ID, ai, kind)).
							Style(s.Grow(1), s.MinWidth(240), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
							Children(func() {
								ui.Box().
									Style(s.Width(30), s.Height(30), s.Radius(8), s.Background(st.keyBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
									Children(func() {
										if bmp := theme.AgentBrandBitmap(kind, pal.Dark); bmp != nil {
											ui.Image(bmp).Fit(ui.Contain).Style(s.Width(20), s.Height(20))
										} else if svg := theme.Icon("bot"); svg != nil {
											ui.Icon(svg).Style(s.FontSize(15), s.TextColor(pal.Ink))
										}
									})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(kind).Style(s.FontSize(13), s.FontWeight(650), s.TextColor(pal.Ink))
									ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
										theme.StatusDot(dotCol, 6)
										ui.Text(agState).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted))
									})
									if detail := mapString(ag, "detail"); detail != "" {
										ui.Text(detail).Style(s.FontSize(11), s.TextColor(pal.Subtle), s.SingleLine(true), s.Ellipsis("…"))
									}
								})
								available, hasAvail := mapBool(ag, "available")
								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									if !connected && hasAvail && !available {
										braunAccessButton(pal, fmt.Sprintf("env-ag-inst-%s-%s", env.ID, kind), btnAccent, "download", "一键安装", "一键安装 "+kind, p.client == nil).OnClick(func() {
											p.OpenPluginsToolchain(canonicalToolchainEnvID(env.ID))
											p.bumpUI()
										})
									}
									braunAccessButton(pal, fmt.Sprintf("env-ag-act-%s-%s", env.ID, kind), btnSecondary, "", actionLbl, actionLbl+" "+kind, p.client == nil).OnClick(func() {
										go func() {
											ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
											defer cancel()
											if _, err := p.client.EnvironmentAgentAction(ctx, env.ID, kind, action, false); err != nil {
												p.setTabStatus(state.SettingsTabConnections, "切换 Agent 状态失败："+err.Error(), "")
											} else {
												p.loadConnectionsAsync()
											}
											p.notifyAsync()
										}()
									})
								})
							})
					}
				})
			})
		})
	})

	// 2. SSH 远程主机连接 CRUD
	braunCard(pal, "conn-ssh-card", "SSH 远程主机连接", "配置远程开发机与 GPU 服务器，支持测试连通、一键连接 / 断开与编辑删除（/api/v1/connections/ssh）", nil, func() {
		if len(p.connections.snap.SSH) == 0 {
			ui.Text("尚未配置 SSH 远程连接。点击页面右上角「添加 SSH 连接」添加远程服务器。").
				Style(s.FontSize(12.5), s.TextColor(pal.Subtle), s.Padding(4, 2))
			return
		}

		for i, rec := range p.connections.snap.SSH {
			rec := rec
			port := rec.Port
			if port <= 0 {
				port = 22
			}
			user := firstNonEmpty(rec.User, rec.Username, "root")
			addr := fmt.Sprintf("%s@%s:%d", user, rec.Host, port)
			online := rec.Connected || strings.EqualFold(rec.State, "connected")

			ui.Column().
				Key(fmt.Sprintf("conn-ssh-%d-%s", i, rec.ID)).
				Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Radius(10), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						dot := pal.Subtle
						stLbl := "未连接"
						if online {
							dot = st.okFg
							stLbl = "已连接"
						}
						theme.StatusDot(dot, 8)
						ui.Text(firstNonEmpty(rec.DisplayName, rec.ProfileName, rec.Host, rec.ID)).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
						braunPill(st.keyBg, pal.Muted, pal.Border, &dot, stLbl)
						ui.Box().Style(s.Grow(1))
						braunAccessButton(pal, "ssh-test-"+rec.ID, btnSecondary, "bolt", "测试", "测试 SSH "+rec.Host, false).OnClick(func() {
							payload := map[string]any{"host": rec.Host, "port": port, "user": user}
							if rec.KeyPath != "" {
								payload["identity_file"] = rec.KeyPath
							}
							if rec.Workspace != "" {
								payload["workspace"] = rec.Workspace
							}
							p.testSSHConnAsync(rec.ID, rec.ID, payload)
							p.bumpUI()
						})
						if online {
							braunAccessButton(pal, "ssh-disc-"+rec.ID, btnSecondary, "wifi-off", "断开", "断开 SSH "+rec.Host, p.client == nil).OnClick(func() {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if _, err := p.client.DisconnectSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "断开 SSH 失败："+err.Error(), "")
									} else {
										p.loadConnectionsAsync()
									}
									p.notifyAsync()
								}()
							})
						} else {
							braunAccessButton(pal, "ssh-conn-"+rec.ID, btnPrimary, "wifi", "连接", "连接 SSH "+rec.Host, p.client == nil).OnClick(func() {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
									defer cancel()
									if _, err := p.client.ConnectSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "连接 SSH 失败："+err.Error(), "")
									} else {
										p.setTabStatus(state.SettingsTabConnections, "", "已连接 SSH："+rec.Host)
										p.loadConnectionsAsync()
									}
									p.notifyAsync()
								}()
							})
						}
						braunAccessButton(pal, "ssh-edit-"+rec.ID, btnSecondary, "edit", "编辑", "编辑 SSH "+rec.Host, false).OnClick(func() {
							p.connections.editorOpen = true
							p.connections.editID = rec.ID
							p.connections.editName = firstNonEmpty(rec.DisplayName, rec.ProfileName)
							p.connections.editHost = rec.Host
							p.connections.editPort = strconv.Itoa(port)
							p.connections.editUser = user
							p.connections.editKeyPath = rec.KeyPath
							p.connections.editWork = rec.Workspace
							delete(p.connections.testResults, "__editor__")
							p.bumpUI()
						})
						braunAccessButton(pal, "ssh-del-"+rec.ID, btnDanger, "trash", "删除", "删除 SSH "+rec.Host, false).OnClick(func() {
							if p.client == nil {
								next := make([]api.SSHConnectionRecord, 0, len(p.connections.snap.SSH))
								for _, item := range p.connections.snap.SSH {
									if item.ID != rec.ID {
										next = append(next, item)
									}
								}
								p.connections.snap.SSH = next
								p.bumpUI()
							} else {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if err := p.client.DeleteSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "删除 SSH 失败："+err.Error(), "")
									} else {
										p.loadConnectionsAsync()
									}
									p.notifyAsync()
								}()
							}
						})
					})

					ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
						ui.Text(addr).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted))
						if rec.Workspace != "" {
							ui.Text("工作区: "+rec.Workspace).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Subtle))
						}
					})
					if rec.Error != "" {
						braunBanner(pal, "ssh-err-"+rec.ID, "error", rec.Error)
					}
					if msg := p.connections.testResults[rec.ID]; msg != "" {
						braunBanner(pal, "ssh-test-res-"+rec.ID, "info", msg)
					}
				})
		}
	})
}

func (p *Page) renderSSHEditor(pal theme.Palette) {
	st := tokensFor(pal)
	heading := "新增 SSH 连接"
	if p.connections.editID != "" {
		heading = "编辑 SSH 连接 · " + p.connections.editID
	}
	ui.Column().
		Key("conn-ssh-editor").
		Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(10), s.Radius(11), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(st.orangeBar)).
		Children(func() {
			ui.Text(heading).Style(s.FontSize(13.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "ssh-ed-name", "显示名称", "如：GPU Lab Server", &p.connections.editName, false)
				braunFieldInput(pal, "ssh-ed-host", "主机 IP / 域名", "10.0.0.2", &p.connections.editHost, false, p.bumpInput)
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "ssh-ed-port", "端口", "22", &p.connections.editPort, false)
				braunFieldInput(pal, "ssh-ed-user", "用户名", "ubuntu / root", &p.connections.editUser, false)
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(10)).Children(func() {
				braunFieldInput(pal, "ssh-ed-key", "私钥绝对路径（可选）", "/home/ubuntu/.ssh/id_ed25519", &p.connections.editKeyPath, false)
				braunFieldInput(pal, "ssh-ed-work", "默认远程工作区", "/home/ubuntu/workspace", &p.connections.editWork, false)
			})
			if msg := p.connections.testResults["__editor__"]; msg != "" {
				braunBanner(pal, "ssh-ed-test-msg", "info", msg)
			}
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				braunButton(pal, "ssh-ed-test", btnSecondary, "bolt", "测试连接", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.connections.editHost) == ""
				})).OnClick(func() {
					p.testSSHConnAsync(p.connections.editID, "__editor__", p.sshEditorPayload())
					p.bumpUI()
				})
				braunButton(pal, "ssh-ed-cancel", btnSecondary, "", "取消", false).OnClick(func() {
					p.connections.editorOpen = false
					p.bumpUI()
				})
				braunButton(pal, "ssh-ed-save", btnPrimary, "check", "保存连接", p.bindInputDisabled(func() bool {
					return strings.TrimSpace(p.connections.editHost) == ""
				})).OnClick(func() {
					p.saveSSHConnAsync(p.connections.editID, p.sshEditorPayload())
					p.bumpUI()
				})
			})
		})
}

func (p *Page) renderAgentUpgradePanel(pal theme.Palette) {
	st := tokensFor(pal)
	running := p.isUpgradeJobRunning()
	job := p.connections.upgradeJob
	showJobView := running || job != nil

	title := "Agent 批量版本检测与升级"
	subtitle := "一次性检测各环境节点下已安装 Agent 的当前版本与官方最新版本，勾选后自动按序执行升级。"
	if running {
		title = "Agent 批量升级中心 · 正在执行"
		subtitle = "服务端正在按序执行各节点 Agent 升级，关闭面板后任务会继续在后台运行。"
	} else if job != nil {
		title = firstNonEmpty(job.Title, "Agent 批量升级中心")
		subtitle = firstNonEmpty(job.Detail, "批量升级任务已结束。")
	}

	braunCard(pal, "conn-agent-upgrade-panel", title, subtitle, func() {
		if !showJobView {
			braunSegmented(pal, "conn-upgrade-scope", []segOption{
				{Value: "all", Label: "全部节点"},
				{Value: "node", Label: "当前节点 (" + p.envDisplayName(p.connections.selectedHostID) + ")"},
			}, p.connections.upgradeMode, func(nextMode string) {
				p.connections.upgradeMode = nextMode
				sel := make(map[string]bool)
				for _, t := range p.filteredUpgradeTargets() {
					if t.HasUpdate {
						sel[t.ID] = true
					}
				}
				p.connections.upgradeSelected = sel
				p.bumpUI()
			})
		} else if running {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				theme.LiveSpinner(pal, 13)
				braunPill(pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "升级进行中")
			})
		} else if job != nil {
			switch job.Status {
			case "completed":
				dot := st.okFg
				braunPill(st.okBg, st.okFg, st.okBorder, &dot, "升级完成")
			case "cancelled":
				braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "已取消")
			default:
				dot := st.dangerFg
				braunPill(st.dangerBg, st.dangerFg, st.dangerBorder, &dot, "部分失败")
			}
		}
		closeLbl := "关闭"
		if running {
			closeLbl = "放入后台运行"
		}
		braunButton(pal, "conn-upgrade-close", btnSecondary, "x", closeLbl, false).OnClick(func() {
			p.connections.upgradeOpen = false
			p.bumpUI()
		})
	}, func() {
		if p.connections.upgradeJobErr != "" {
			braunBanner(pal, "conn-upgrade-job-err", "error", p.connections.upgradeJobErr)
		}

		// Phase 2: Live Progress & Streaming Terminal Log
		if showJobView {
			cur := 0
			total := 0
			targetName := ""
			jobDetail := "正在准备升级队列…"
			jobLog := ""
			jobStatus := "running"
			if job != nil {
				cur = job.Current
				total = job.Total
				targetName = job.Target
				jobDetail = firstNonEmpty(job.Detail, jobDetail)
				jobLog = job.Log
				jobStatus = firstNonEmpty(job.Status, "running")
			}

			pct := float32(0)
			if total > 0 {
				pct = float32(cur) / float32(total)
				if pct < 0 {
					pct = 0
				}
				if pct > 1 {
					pct = 1
				}
			}

			barCol := st.orangeBar
			if jobStatus == "completed" {
				barCol = st.okFg
			} else if jobStatus == "failed" {
				barCol = st.dangerFg
			}

			ui.Column().
				Key("conn-upgrade-progress-box").
				Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(9), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Textf("总进度：%d / %d", cur, total).
							Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink))
						ui.Box().Style(s.Grow(1))
						statusLine := jobDetail
						if running {
							if targetName != "" {
								statusLine = "正在升级: " + targetName
							} else {
								statusLine = "正在准备升级队列…"
							}
						}
						ui.Text(statusLine).Style(s.FontSize(12), s.TextColor(pal.Muted))
					})
					// Braun proportional progress rail
					ui.Row().
						Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(st.keyBg), s.Overflow(s.Clip)).
						Children(func() {
							fillPct := pct * 100
							if running && fillPct < 8 {
								fillPct = 8
							}
							if fillPct > 100 {
								fillPct = 100
							}
							if fillPct > 0 {
								ui.Box().Style(s.Grow(fillPct), s.Height(s.Fill), s.Radius(3), s.Background(barCol))
							}
							if rem := 100 - fillPct; rem > 0 {
								ui.Box().Style(s.Grow(rem), s.Height(s.Fill))
							}
						})
				})

			displayLog := strings.TrimSpace(jobLog)
			if displayLog == "" {
				if running {
					displayLog = "正在初始化批量升级任务…"
				} else {
					displayLog = firstNonEmpty(jobDetail, "无额外日志输出。")
				}
			} else if len(displayLog) > 8000 {
				displayLog = "...（已省略较早输出）\n" + displayLog[len(displayLog)-8000:]
			}

			logColor := s.RGB(134, 239, 172)
			if jobStatus == "failed" {
				logColor = s.RGB(252, 165, 165)
			}
			ui.Column().
				Key("conn-upgrade-log-well").
				Style(s.Width(s.Fill), s.MaxHeight(280), s.Radius(9), s.Background(s.RGB(12, 15, 22)), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Overflow(s.Clip)).
				Children(func() {
					ui.ScrollView().Key("conn-upgrade-log-scroll").
						Style(s.Width(s.Fill), s.MaxHeight(280)).
						Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Padding(10, 12)).Children(func() {
								ui.Text(displayLog).
									Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(logColor)).
									Selectable()
							})
						})
				})

			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if running {
					ui.Text("关闭此面板后任务将继续在后台执行，随时可点「查看升级进度」返回。").
						Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
				}
				ui.Box().Style(s.Grow(1))
				if running && job != nil && job.ID != "" {
					cancelLbl := "中止升级"
					if p.connections.upgradeCancelling {
						cancelLbl = "中止中…"
					}
					braunButton(pal, "conn-upgrade-cancel-job", btnDanger, "x", cancelLbl, p.connections.upgradeCancelling).OnClick(func() {
						p.cancelAgentUpgradeJobAsync(job.ID)
						p.bumpUI()
					})
				}
				if !running {
					braunButton(pal, "conn-upgrade-back", btnSecondary, "refresh", "返回列表", false).OnClick(func() {
						p.connections.upgradeJob = nil
						p.connections.upgradeJobErr = ""
						p.fetchUpgradeTargetsAsync()
						p.bumpUI()
					})
				}
			})
			return
		}

		// Phase 1: Version Inspection & Selection Table
		if p.connections.upgradeLoading {
			ui.Row().Style(s.Width(s.Fill), s.Padding(18, 12), s.Gap(10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				theme.LiveSpinner(pal, 16)
				ui.Text("正在探测各环境节点的 Agent 当前版本与最新发布版本…").
					Style(s.FontSize(12.5), s.TextColor(pal.Muted))
			})
			return
		}

		if p.connections.upgradeTargetsErr != "" {
			braunBanner(pal, "conn-upgrade-targets-err", "error", p.connections.upgradeTargetsErr)
		}

		targets := p.filteredUpgradeTargets()
		selectedCount := 0
		updatableCount := 0
		for _, t := range targets {
			if p.connections.upgradeSelected[t.ID] {
				selectedCount++
			}
			if t.HasUpdate {
				updatableCount++
			}
		}
		allSelected := len(targets) > 0 && selectedCount == len(targets)

		// Selection toolbar
		ui.Row().
			Key("conn-upgrade-toolbar").
			Style(s.Width(s.Fill), s.Padding(8, 10), s.Gap(8), s.Radius(8), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Wrap(true)).
			Children(func() {
				allLbl := "全选所有 Agent"
				if allSelected {
					allLbl = "取消全选"
				}
				braunButton(pal, "conn-upgrade-select-all", btnSecondary, "check", allLbl, len(targets) == 0).OnClick(func() {
					if p.connections.upgradeSelected == nil {
						p.connections.upgradeSelected = map[string]bool{}
					}
					nextVal := !allSelected
					for _, t := range targets {
						p.connections.upgradeSelected[t.ID] = nextVal
					}
					p.bumpUI()
				})
				braunButton(pal, "conn-upgrade-select-updates", btnSoft, "trending-up", fmt.Sprintf("仅选有新版本 (%d)", updatableCount), len(targets) == 0).OnClick(func() {
					next := make(map[string]bool)
					for _, t := range targets {
						if t.HasUpdate {
							next[t.ID] = true
						}
					}
					p.connections.upgradeSelected = next
					p.bumpUI()
				})
				ui.Box().Style(s.Grow(1))
				braunPill(st.keyBg, pal.Muted, pal.Border, nil, fmt.Sprintf("已选中 %d / %d 个 Agent", selectedCount, len(targets)))
			})

		// Target rows list
		if len(targets) == 0 {
			ui.Box().Style(s.Width(s.Fill), s.Padding(16, 12), s.Radius(9), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text("未发现符合条件的已注册 Agent（请先在各节点点击「探测 Agent」或切换到「全部节点」）。").
					Style(s.FontSize(12), s.TextColor(pal.Subtle))
			})
		} else {
			ui.Column().
				Key("conn-upgrade-target-list").
				Style(s.Width(s.Fill), s.MaxHeight(320), s.Radius(9), s.Background(st.inputBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Overflow(s.Clip)).
				Children(func() {
					ui.ScrollView().Key("conn-upgrade-target-scroll").
						Style(s.Width(s.Fill), s.MaxHeight(320)).
						Children(func() {
							ui.Column().Style(s.Width(s.Fill), s.Padding(6), s.Gap(5)).Children(func() {
								for _, target := range targets {
									target := target
									checked := p.connections.upgradeSelected[target.ID]
									rowAttrs := []s.Attr{
										s.Width(s.Fill), s.Padding(8, 10), s.Gap(10), s.Radius(8),
										s.Align(s.Center), s.Cursor(s.CursorPointer),
									}
									if checked {
										rowAttrs = append(rowAttrs, s.Background(pal.OrangeSoft), s.BorderWidth(1), s.BorderColor(st.orangeBar))
									} else {
										rowAttrs = append(rowAttrs,
											s.Background(st.paperBg), s.BorderWidth(1), s.BorderColor(pal.Border),
											s.Hover(s.Background(st.railHover), s.BorderWidth(1), s.BorderColor(pal.BorderStrong)),
										)
									}
									rowBtn := ui.ButtonBase().Key("conn-up-row-" + target.ID).
										Style(rowAttrs...).
										Label("选择升级 " + target.ID)
									rowBtn.Children(func() {
										mark := "☐"
										markCol := pal.Subtle
										if checked {
											mark = "☑"
											markCol = st.orangeBar
										}
										ui.Text(mark).Style(s.FontSize(14), s.TextColor(markCol), s.NoShrink(true))

										// Brand icon
										ui.Box().Style(s.Width(24), s.Height(24), s.Radius(6), s.Background(st.keyBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
											if bmp := theme.AgentBrandBitmap(target.Kind, pal.Dark); bmp != nil {
												ui.Image(bmp).Fit(ui.Contain).Style(s.Width(16), s.Height(16))
											} else if svg := theme.Icon("bot"); svg != nil {
												ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Ink))
											}
										})

										// Name + Environment + optional version check error
										ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
											ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
												ui.Text(firstNonEmpty(target.Name, target.ID)).
													Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(pal.Ink))
												braunPill(st.keyBg, pal.Subtle, pal.Border, nil, p.envDisplayName(target.ConnectionID))
											})
											if target.VersionError != "" {
												ui.Text(target.VersionError).Style(s.FontSize(11), s.TextColor(st.warnFg), s.SingleLine(true), s.Ellipsis("…"))
											}
										})

										// Version comparison: current -> latest
										curVer := firstNonEmpty(target.CurrentVersion, "未知")
										latVer := firstNonEmpty(target.LatestVersion, "未知")
										ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
											ui.Text(curVer).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.Muted))
											ui.Text("→").Style(s.FontSize(11), s.TextColor(pal.Subtle))
											latCol := pal.Muted
											if target.HasUpdate {
												latCol = st.okFg
											}
											ui.Text(latVer).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(600), s.TextColor(latCol))
										})

										// Status badge
										if target.VersionError != "" {
											braunPill(st.warnBg, st.warnFg, st.warnBorder, nil, "检查失败")
										} else if target.HasUpdate {
											dot := st.okFg
											braunPill(st.okBg, st.okFg, st.okBorder, &dot, "可升级")
										} else if curVer == "未知" {
											braunPill(st.keyBg, pal.Subtle, pal.Border, nil, "版本未知")
										} else {
											braunPill(st.keyBg, pal.Muted, pal.Border, nil, "已是最新")
										}
									})
									rowBtn.OnClick(func() {
										if p.connections.upgradeSelected == nil {
											p.connections.upgradeSelected = map[string]bool{}
										}
										p.connections.upgradeSelected[target.ID] = !checked
										p.bumpUI()
									})
								}
							})
						})
				})
		}

		// Action footer
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			braunButton(pal, "conn-upgrade-recheck", btnSecondary, "refresh", "重新检测", p.client == nil).OnClick(func() {
				p.fetchUpgradeTargetsAsync()
				p.bumpUI()
			})
			ui.Box().Style(s.Grow(1))
			braunButton(pal, "conn-upgrade-cancel", btnSecondary, "", "取消", false).OnClick(func() {
				p.connections.upgradeOpen = false
				p.bumpUI()
			})
			startLbl := fmt.Sprintf("开始升级选中 Agent (%d)", selectedCount)
			braunButton(pal, "conn-upgrade-start", btnAccent, "trending-up", startLbl, selectedCount == 0 || p.connections.upgradeStarting || p.client == nil).OnClick(func() {
				p.startAgentBatchUpgradeAsync()
				p.bumpUI()
			})
		})
	})
}
