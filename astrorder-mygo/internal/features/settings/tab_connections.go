package settings

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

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

func (p *Page) loadConnectionsAsync(svc ui.Services) {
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
			p.pollAgentUpgradeJobAsync(activeJob.ID, svc)
		}
		svc.Invalidate()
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

func (p *Page) openAgentUpgradePanel(mode string, svc ui.Services) {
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
	p.fetchUpgradeTargetsAsync(svc)
}

func (p *Page) fetchUpgradeTargetsAsync(svc ui.Services) {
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
		svc.Invalidate()
	}()
}

func (p *Page) startAgentBatchUpgradeAsync(svc ui.Services) {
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
			svc.Invalidate()
			return
		}
		cp := job
		p.mu.Lock()
		p.inbox.upgradeJob = &cp
		p.inbox.upgradeJobErr = ""
		p.inbox.hasUpgradeJob = true
		p.mu.Unlock()
		p.pushToast("已启动 "+title, state.ToastInfo)
		svc.Invalidate()
		if job.Status == "running" {
			p.pollAgentUpgradeJobAsync(job.ID, svc)
		} else {
			p.loadConnectionsAsync(svc)
		}
	}()
}

func (p *Page) pollAgentUpgradeJobAsync(jobID string, svc ui.Services) {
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
					svc.Invalidate()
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
				p.loadConnectionsAsync(svc)
				svc.Invalidate()
				return
			}
			svc.Invalidate()
		}
	}()
}

func (p *Page) cancelAgentUpgradeJobAsync(jobID string, svc ui.Services) {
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
		svc.Invalidate()
	}()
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

func (p *Page) saveSSHConnAsync(connID string, payload map[string]any, svc ui.Services) {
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
			svc.Invalidate()
			return
		}
		p.setTabStatus(state.SettingsTabConnections, "", "SSH 连接已保存")
		p.pushToast("SSH 连接已保存", state.ToastSuccess)
		p.loadConnectionsAsync(svc)
	}()
}

func (p *Page) testSSHConnAsync(connID string, payload map[string]any, svc ui.Services) {
	key := firstNonEmpty(connID, "__editor__")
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
		}
		p.mu.Lock()
		p.inbox.connTestMsg[key] = msg
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Page) renderConnectionsTab(c *ui.Context, pal theme.Palette, svc ui.Services) {
	busy, _, _ := p.tabMeta(state.SettingsTabConnections)
	st := tokensFor(pal)

	// 1:1 WebView heading (AgentsPage.tsx + EnvironmentConnections.tsx)
	upgradeRunning := p.isUpgradeJobRunning()
	settingsPageHeading(c, pal, "环境与 Agent 连接", "管理本机、WSL 与 SSH 远程运行环境及各托管 AI Agent 引擎的在线连接状态", busy, func() {
		allUpgradeLbl := "全节点升级"
		allUpgradeTone := btnSoft
		if upgradeRunning {
			allUpgradeLbl = "升级进行中…"
			allUpgradeTone = btnAccent
		}
		if braunAccessButton(c, pal, "conn-upgrade-all-top", allUpgradeTone, "trending-up", allUpgradeLbl, "全节点升级", p.client == nil).Clicked() {
			p.openAgentUpgradePanel("all", svc)
		}
		if braunButton(c, pal, "conn-refresh-btn", btnSecondary, "refresh", "刷新", busy).Clicked() {
			p.ensureTabLoaded(state.SettingsTabConnections, svc, true)
		}
		lbl := "添加 SSH 连接"
		if p.connections.editorOpen {
			lbl = "收起表单"
		}
		if braunButton(c, pal, "conn-toggle-editor", btnAccent, "plus", lbl, false).Clicked() {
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
			}
		}
	})

	if p.connections.upgradeOpen {
		p.renderAgentUpgradePanel(c, pal, svc)
	}

	if p.connections.editorOpen {
		p.renderSSHEditor(c, pal, svc)
	}

	// 1. Split Host List (220px) + Host Detail Pane matching EnvironmentConnections.tsx
	selectedIdx := 0
	for i, env := range p.connections.envs {
		if env.ID == p.connections.selectedHostID {
			selectedIdx = i
			break
		}
	}

	ui.Row(c).Key("conn-split-layout").FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
		// Left Host-List Pane (220px)
		leftPane := ui.Column(c).
			Key("conn-host-list").
			Width(220).
			Shrink(0).
			Padding(12).
			Gap(6).
			Radius(12).
			Background(st.railBg).
			Border(1, pal.Border)
		leftPane.Children(func() {
			ui.Text(c, fmt.Sprintf("主机节点 (%d)", len(p.connections.envs))).
				Font("monospace").
				FontSize(10.5).
				FontWeight(650).
				TextColor(pal.Subtle).
				Padding(2, 6, 4, 6)

			for i, env := range p.connections.envs {
				env := env
				active := i == selectedIdx
				dot := st.okFg
				if env.State != "" && env.State != "connected" && env.State != "ready" && env.State != "online" {
					dot = st.warnFg
				}
				btn := ui.ButtonBase(c.Key("conn-host-item-" + env.ID)).
					FillWidth().
					Padding(8, 10, 8, 13).
					Gap(8).
					Radius(9).
					AlignItems(ui.Center).
					Cursor(ui.CursorPointer).
					Label("选择主机 " + firstNonEmpty(env.Name, env.ID))
				if active {
					btn.Background(st.keyBg).
						BorderWidth(1, 1, 2, 1).
						BorderColor(st.keyBorder).
						InsetShadow(0, 1, 0, 0, st.keyHighlight).
						Shadow(0, 1, 2, 0, st.keyShadow)
				} else if btn.Hovered() {
					btn.Background(st.railHover).Border(1, pal.Border)
				} else {
					btn.Border(1, ui.Transparent)
				}
				btn.Children(func() {
					if active {
						ui.Box(c).Absolute().Left(0).Top(7).Width(3).Height(20).Radius(0, 3, 3, 0).Background(st.orangeBar)
					}
					theme.StatusDot(c, dot, 7)
					ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
						ui.Text(c, firstNonEmpty(env.Name, env.ID)).FontSize(12.5).FontWeight(600).TextColor(pal.Ink).SingleLine().Ellipsis("…")
						ui.Text(c, strings.ToUpper(firstNonEmpty(env.Kind, "local"))).Font("monospace").FontSize(10).TextColor(pal.Muted)
					})
				})
				if btn.Clicked() {
					p.connections.selectedHostID = env.ID
				}
			}

			// WSL Distros summary
			if len(p.connections.snap.WSL) > 0 {
				ui.Box(c).FillWidth().Height(1).Margin(6, 2).Background(st.rim)
				ui.Text(c, "已检测 WSL 发行版").FontSize(10.5).FontWeight(600).TextColor(pal.Subtle).Padding(0, 4)
				ui.Row(c).FillWidth().Wrap().Gap(4).Children(func() {
					for _, w := range p.connections.snap.WSL {
						name := firstNonEmpty(mapString(w, "name", "distro", "id"), "WSL")
						braunPill(c, pal.BlueSoft, pal.Blue, pal.Blue, nil, name)
					}
				})
			}

			// Bottom rail quick batch upgrade entry (1:1 EnvironmentConnections.tsx)
			ui.Box(c).FillWidth().Height(1).Margin(6, 2).Background(st.rim)
			railUpgradeLbl := "全节点一键升级"
			if upgradeRunning {
				railUpgradeLbl = "查看升级进度…"
			}
			if braunAccessButton(c, pal, "conn-upgrade-all-rail", btnSoft, "trending-up", railUpgradeLbl, "全节点一键升级", p.client == nil).Clicked() {
				p.openAgentUpgradePanel("all", svc)
			}
		})

		// Right Host-Detail Pane
		ui.Column(c).Key("conn-host-detail").Grow(1).MinWidth(0).Gap(12).Children(func() {
			if len(p.connections.envs) == 0 {
				braunCard(c, pal, "conn-no-envs", "暂无可用运行环境", "点击右上角「刷新」探测本机或远程主机环境。", nil, nil)
				return
			}
			env := p.connections.envs[selectedIdx]
			dot := st.okFg
			if env.State != "" && env.State != "connected" && env.State != "ready" && env.State != "online" {
				dot = st.warnFg
			}
			braunCard(c, pal, "conn-env-detail-"+env.ID, firstNonEmpty(env.Name, env.ID), firstNonEmpty(env.Detail, "管理此运行环境上已安装的 AI Agent 守护进程与工作目录"), func() {
				braunPill(c, st.inputBg, pal.Muted, pal.Border, nil, strings.ToUpper(firstNonEmpty(env.Kind, "local")))
				if env.OS != "" {
					braunPill(c, st.inputBg, pal.Subtle, pal.Border, nil, env.OS)
				}
				braunPill(c, st.inputBg, dot, pal.Border, &dot, firstNonEmpty(env.State, "connected"))
			}, func() {
				// Dedicated non-cramped node action bar (1:1 EnvironmentConnections.tsx header actions)
				ui.Row(c).Key("env-actions-" + env.ID).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					tcEnvID := env.ID
					if tcEnvID != "local" && !strings.HasPrefix(tcEnvID, "ssh:") {
						tcEnvID = "ssh:" + tcEnvID
					}
					if braunAccessButton(c, pal, "env-init-"+env.ID, btnSoft, "rocket", "初始化环境", "初始化环境 "+env.Name, false).Clicked() {
						p.OpenPluginsToolchain(tcEnvID, svc)
					}
					nodeUpLbl := "升级本节点 Agent"
					if upgradeRunning {
						nodeUpLbl = "查看升级进度"
					}
					if braunAccessButton(c, pal, "env-upgrade-"+env.ID, btnSoft, "trending-up", nodeUpLbl, "升级本节点 Agent", p.client == nil).Clicked() {
						p.openAgentUpgradePanel("node", svc)
					}
					if braunAccessButton(c, pal, "env-disc-"+env.ID, btnSecondary, "search", "探测 Agent", "探测环境 "+env.Name, p.client == nil).Clicked() {
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
							defer cancel()
							if _, err := p.client.DiscoverEnvironment(ctx, env.ID); err != nil {
								p.setTabStatus(state.SettingsTabConnections, "环境探测失败："+err.Error(), "")
							} else {
								p.setTabStatus(state.SettingsTabConnections, "", "已完成环境 Agent 探测："+env.Name)
								p.loadConnectionsAsync(svc)
							}
							svc.Invalidate()
						}()
					}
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
					ui.Text(c, "点击右上角「探测 Agent」检查此环境中已安装的 Antigravity / Codex / Hermes / Grok。").
						FontSize(12).TextColor(pal.Subtle)
					return
				}
				if len(visibleAgents) == 0 {
					ui.Column(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
						ui.Text(c, "当前没有已启用的 Agent 引擎插件，可在「功能与插件 → Agent 引擎」中按需启用。").
							FontSize(12).TextColor(pal.Subtle)
						if braunButton(c, pal, "env-goto-plugins-"+env.ID, btnSoft, "puzzle", "前往插件管理启用 Agent", false).Clicked() {
							p.SetTab(state.SettingsTabPlugins)
							p.plugins.category = PluginCatAgent
						}
					})
					return
				}
				ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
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
						ui.Row(c).
							Key(fmt.Sprintf("env-%s-ag-%d-%s", env.ID, ai, kind)).
							Grow(1).
							MinWidth(240).
							Padding(10, 12).
							Gap(10).
							AlignItems(ui.Center).
							Radius(10).
							Background(st.inputBg).
							Border(1, pal.Border).
							Children(func() {
								ui.Box(c).
									Size(30, 30).
									Radius(8).
									Background(st.keyBg).
									Border(1, pal.Border).
									Center().
									Shrink(0).
									Children(func() {
										if bmp := theme.AgentBrandBitmap(kind, pal.Dark); bmp != nil {
											ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain)
										} else if svg := theme.Icon("bot"); svg != nil {
											ui.Icon(c, svg).FontSize(15).TextColor(pal.Ink)
										}
									})
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, kind).FontSize(13).FontWeight(650).TextColor(pal.Ink)
									ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
										theme.StatusDot(c, dotCol, 6)
										ui.Text(c, agState).Font("monospace").FontSize(11).TextColor(pal.Muted)
									})
									if detail := mapString(ag, "detail"); detail != "" {
										ui.Text(c, detail).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
									}
								})
								available, hasAvail := mapBool(ag, "available")
								ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
									if !connected && hasAvail && !available {
										if braunAccessButton(c, pal, fmt.Sprintf("env-ag-inst-%s-%s", env.ID, kind), btnAccent, "download", "一键安装", "一键安装 "+kind, p.client == nil).Clicked() {
											p.OpenPluginsToolchain(env.ID, svc)
										}
									}
									if braunAccessButton(c, pal, fmt.Sprintf("env-ag-act-%s-%s", env.ID, kind), btnSecondary, "", actionLbl, actionLbl+" "+kind, p.client == nil).Clicked() {
										go func() {
											ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
											defer cancel()
											if _, err := p.client.EnvironmentAgentAction(ctx, env.ID, kind, action, false); err != nil {
												p.setTabStatus(state.SettingsTabConnections, "切换 Agent 状态失败："+err.Error(), "")
											} else {
												p.loadConnectionsAsync(svc)
											}
											svc.Invalidate()
										}()
									}
								})
							})
					}
				})
			})
		})
	})

	// 2. SSH 远程主机连接 CRUD
	braunCard(c, pal, "conn-ssh-card", "SSH 远程主机连接", "配置远程开发机与 GPU 服务器，支持测试连通、一键连接 / 断开与编辑删除（/api/v1/connections/ssh）", nil, func() {
		if len(p.connections.snap.SSH) == 0 {
			ui.Text(c, "尚未配置 SSH 远程连接。点击页面右上角「添加 SSH 连接」添加远程服务器。").
				FontSize(12.5).TextColor(pal.Subtle).Padding(4, 2)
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

			ui.Column(c).
				Key(fmt.Sprintf("conn-ssh-%d-%s", i, rec.ID)).
				FillWidth().
				Padding(12, 14).
				Gap(8).
				Radius(10).
				Background(st.inputBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						dot := pal.Subtle
						stLbl := "未连接"
						if online {
							dot = st.okFg
							stLbl = "已连接"
						}
						theme.StatusDot(c, dot, 8)
						ui.Text(c, firstNonEmpty(rec.DisplayName, rec.ProfileName, rec.Host, rec.ID)).FontSize(13.5).Bold().TextColor(pal.Ink)
						braunPill(c, st.keyBg, pal.Muted, pal.Border, &dot, stLbl)
						ui.Box(c).Grow(1)
						if braunAccessButton(c, pal, "ssh-test-"+rec.ID, btnSecondary, "bolt", "测试", "测试 SSH "+rec.Host, false).Clicked() {
							p.testSSHConnAsync(rec.ID, map[string]any{"host": rec.Host, "port": port, "user": user}, svc)
						}
						if online {
							if braunAccessButton(c, pal, "ssh-disc-"+rec.ID, btnSecondary, "wifi-off", "断开", "断开 SSH "+rec.Host, p.client == nil).Clicked() {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if _, err := p.client.DisconnectSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "断开 SSH 失败："+err.Error(), "")
									} else {
										p.loadConnectionsAsync(svc)
									}
									svc.Invalidate()
								}()
							}
						} else {
							if braunAccessButton(c, pal, "ssh-conn-"+rec.ID, btnPrimary, "wifi", "连接", "连接 SSH "+rec.Host, p.client == nil).Clicked() {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
									defer cancel()
									if _, err := p.client.ConnectSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "连接 SSH 失败："+err.Error(), "")
									} else {
										p.setTabStatus(state.SettingsTabConnections, "", "已连接 SSH："+rec.Host)
										p.loadConnectionsAsync(svc)
									}
									svc.Invalidate()
								}()
							}
						}
						if braunAccessButton(c, pal, "ssh-edit-"+rec.ID, btnSecondary, "edit", "编辑", "编辑 SSH "+rec.Host, false).Clicked() {
							p.connections.editorOpen = true
							p.connections.editID = rec.ID
							p.connections.editName = firstNonEmpty(rec.DisplayName, rec.ProfileName)
							p.connections.editHost = rec.Host
							p.connections.editPort = strconv.Itoa(port)
							p.connections.editUser = user
							p.connections.editKeyPath = rec.KeyPath
							p.connections.editWork = rec.Workspace
						}
						if braunAccessButton(c, pal, "ssh-del-"+rec.ID, btnDanger, "trash", "删除", "删除 SSH "+rec.Host, false).Clicked() {
							if p.client == nil {
								next := make([]api.SSHConnectionRecord, 0, len(p.connections.snap.SSH))
								for _, item := range p.connections.snap.SSH {
									if item.ID != rec.ID {
										next = append(next, item)
									}
								}
								p.connections.snap.SSH = next
							} else {
								go func() {
									ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
									defer cancel()
									if err := p.client.DeleteSSHConnection(ctx, rec.ID); err != nil {
										p.setTabStatus(state.SettingsTabConnections, "删除 SSH 失败："+err.Error(), "")
									} else {
										p.loadConnectionsAsync(svc)
									}
									svc.Invalidate()
								}()
							}
						}
					})

					ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
						ui.Text(c, addr).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
						if rec.Workspace != "" {
							ui.Text(c, "工作区: "+rec.Workspace).Font("monospace").FontSize(11.5).TextColor(pal.Subtle)
						}
					})
					if rec.Error != "" {
						braunBanner(c, pal, "ssh-err-"+rec.ID, "error", rec.Error)
					}
					if msg := p.connections.testResults[rec.ID]; msg != "" {
						braunBanner(c, pal, "ssh-test-res-"+rec.ID, "info", msg)
					}
				})
		}
	})
}

func (p *Page) renderSSHEditor(c *ui.Context, pal theme.Palette, svc ui.Services) {
	st := tokensFor(pal)
	heading := "新增 SSH 连接"
	if p.connections.editID != "" {
		heading = "编辑 SSH 连接 · " + p.connections.editID
	}
	ui.Column(c).
		Key("conn-ssh-editor").
		FillWidth().
		Padding(14, 16).
		Gap(10).
		Radius(11).
		Background(st.inputBg).
		Border(1, st.orangeBar).
		Children(func() {
			ui.Text(c, heading).FontSize(13.5).Bold().TextColor(pal.Ink)
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "ssh-ed-name", "显示名称", "如：GPU Lab Server", &p.connections.editName, false)
				braunFieldInput(c, pal, "ssh-ed-host", "主机 IP / 域名", "10.0.0.2", &p.connections.editHost, false)
			})
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "ssh-ed-port", "端口", "22", &p.connections.editPort, false)
				braunFieldInput(c, pal, "ssh-ed-user", "用户名", "ubuntu / root", &p.connections.editUser, false)
			})
			ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
				braunFieldInput(c, pal, "ssh-ed-key", "私钥路径（可选）", "~/.ssh/id_ed25519", &p.connections.editKeyPath, false)
				braunFieldInput(c, pal, "ssh-ed-work", "默认远程工作区", "/home/ubuntu/workspace", &p.connections.editWork, false)
			})
			if msg := p.connections.testResults["__editor__"]; msg != "" {
				braunBanner(c, pal, "ssh-ed-test-msg", "info", msg)
			}
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				if braunButton(c, pal, "ssh-ed-test", btnSecondary, "bolt", "测试连接", strings.TrimSpace(p.connections.editHost) == "").Clicked() {
					p.testSSHConnAsync(p.connections.editID, p.sshEditorPayload(), svc)
				}
				if braunButton(c, pal, "ssh-ed-cancel", btnSecondary, "", "取消", false).Clicked() {
					p.connections.editorOpen = false
				}
				if braunButton(c, pal, "ssh-ed-save", btnPrimary, "check", "保存连接", strings.TrimSpace(p.connections.editHost) == "").Clicked() {
					p.saveSSHConnAsync(p.connections.editID, p.sshEditorPayload(), svc)
				}
			})
		})
}

func (p *Page) renderAgentUpgradePanel(c *ui.Context, pal theme.Palette, svc ui.Services) {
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

	braunCard(c, pal, "conn-agent-upgrade-panel", title, subtitle, func() {
		if !showJobView {
			if nextMode, changed := braunSegmented(c, pal, "conn-upgrade-scope", []segOption{
				{Value: "all", Label: "全部节点"},
				{Value: "node", Label: "当前节点 (" + p.envDisplayName(p.connections.selectedHostID) + ")"},
			}, p.connections.upgradeMode); changed {
				p.connections.upgradeMode = nextMode
				sel := make(map[string]bool)
				for _, t := range p.filteredUpgradeTargets() {
					if t.HasUpdate {
						sel[t.ID] = true
					}
				}
				p.connections.upgradeSelected = sel
			}
		} else if running {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				theme.LiveSpinner(c, pal, 13)
				braunPill(c, pal.OrangeSoft, st.orangeBar, st.orangeBar, nil, "升级进行中")
			})
		} else if job != nil {
			switch job.Status {
			case "completed":
				dot := st.okFg
				braunPill(c, st.okBg, st.okFg, st.okBorder, &dot, "升级完成")
			case "cancelled":
				braunPill(c, st.warnBg, st.warnFg, st.warnBorder, nil, "已取消")
			default:
				dot := st.dangerFg
				braunPill(c, st.dangerBg, st.dangerFg, st.dangerBorder, &dot, "部分失败")
			}
		}
		closeLbl := "关闭"
		if running {
			closeLbl = "放入后台运行"
		}
		if braunButton(c, pal, "conn-upgrade-close", btnSecondary, "x", closeLbl, false).Clicked() {
			p.connections.upgradeOpen = false
		}
	}, func() {
		if p.connections.upgradeJobErr != "" {
			braunBanner(c, pal, "conn-upgrade-job-err", "error", p.connections.upgradeJobErr)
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

			ui.Column(c).
				Key("conn-upgrade-progress-box").
				FillWidth().
				Padding(10, 12).
				Gap(8).
				Radius(9).
				Background(st.inputBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, fmt.Sprintf("总进度：%d / %d", cur, total)).
							FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
						ui.Box(c).Grow(1)
						statusLine := jobDetail
						if running {
							if targetName != "" {
								statusLine = "正在升级: " + targetName
							} else {
								statusLine = "正在准备升级队列…"
							}
						}
						ui.Text(c, statusLine).FontSize(12).TextColor(pal.Muted)
					})
					// Braun proportional progress rail
					ui.Row(c).
						FillWidth().
						Height(6).
						Radius(3).
						Background(st.keyBg).
						Clip().
						Children(func() {
							fillPct := pct * 100
							if running && fillPct < 8 {
								fillPct = 8
							}
							if fillPct > 100 {
								fillPct = 100
							}
							if fillPct > 0 {
								ui.Box(c).Grow(fillPct).FillHeight().Radius(3).Background(barCol)
							}
							if rem := 100 - fillPct; rem > 0 {
								ui.Box(c).Grow(rem).FillHeight()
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

			logColor := ui.RGB(134, 239, 172)
			if jobStatus == "failed" {
				logColor = ui.RGB(252, 165, 165)
			}
			ui.Column(c).
				Key("conn-upgrade-log-well").
				FillWidth().
				MaxHeight(280).
				Radius(9).
				Background(ui.RGB(12, 15, 22)).
				Border(1, pal.BorderStrong).
				Clip().
				Children(func() {
					ui.Scroll(c.Key("conn-upgrade-log-scroll")).
						FillWidth().
						MaxHeight(280).
						Children(func() {
							ui.Box(c).FillWidth().Padding(10, 12).Children(func() {
								ui.Text(c, displayLog).
									Font("monospace").
									FontSize(11.5).
									LineHeight(1.5).
									TextColor(logColor).
									Selectable()
							})
						})
				})

			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if running {
					ui.Text(c, "关闭此面板后任务将继续在后台执行，随时可点「查看升级进度」返回。").
						FontSize(11.5).TextColor(pal.Subtle)
				}
				ui.Box(c).Grow(1)
				if running && job != nil && job.ID != "" {
					cancelLbl := "中止升级"
					if p.connections.upgradeCancelling {
						cancelLbl = "中止中…"
					}
					if braunButton(c, pal, "conn-upgrade-cancel-job", btnDanger, "x", cancelLbl, p.connections.upgradeCancelling).Clicked() {
						p.cancelAgentUpgradeJobAsync(job.ID, svc)
					}
				}
				if !running {
					if braunButton(c, pal, "conn-upgrade-back", btnSecondary, "refresh", "返回列表", false).Clicked() {
						p.connections.upgradeJob = nil
						p.connections.upgradeJobErr = ""
						p.fetchUpgradeTargetsAsync(svc)
					}
				}
			})
			return
		}

		// Phase 1: Version Inspection & Selection Table
		if p.connections.upgradeLoading {
			ui.Row(c).FillWidth().Padding(18, 12).Gap(10).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				theme.LiveSpinner(c, pal, 16)
				ui.Text(c, "正在探测各环境节点的 Agent 当前版本与最新发布版本…").
					FontSize(12.5).TextColor(pal.Muted)
			})
			return
		}

		if p.connections.upgradeTargetsErr != "" {
			braunBanner(c, pal, "conn-upgrade-targets-err", "error", p.connections.upgradeTargetsErr)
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
		ui.Row(c).
			Key("conn-upgrade-toolbar").
			FillWidth().
			Padding(8, 10).
			Gap(8).
			Radius(8).
			Background(st.inputBg).
			Border(1, pal.Border).
			AlignItems(ui.Center).
			Wrap().
			Children(func() {
				allLbl := "全选所有 Agent"
				if allSelected {
					allLbl = "取消全选"
				}
				if braunButton(c, pal, "conn-upgrade-select-all", btnSecondary, "check", allLbl, len(targets) == 0).Clicked() {
					if p.connections.upgradeSelected == nil {
						p.connections.upgradeSelected = map[string]bool{}
					}
					nextVal := !allSelected
					for _, t := range targets {
						p.connections.upgradeSelected[t.ID] = nextVal
					}
				}
				if braunButton(c, pal, "conn-upgrade-select-updates", btnSoft, "trending-up", fmt.Sprintf("仅选有新版本 (%d)", updatableCount), len(targets) == 0).Clicked() {
					next := make(map[string]bool)
					for _, t := range targets {
						if t.HasUpdate {
							next[t.ID] = true
						}
					}
					p.connections.upgradeSelected = next
				}
				ui.Box(c).Grow(1)
				braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, fmt.Sprintf("已选中 %d / %d 个 Agent", selectedCount, len(targets)))
			})

		// Target rows list
		if len(targets) == 0 {
			ui.Box(c).FillWidth().Padding(16, 12).Radius(9).Background(st.inputBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "未发现符合条件的已注册 Agent（请先在各节点点击「探测 Agent」或切换到「全部节点」）。").
					FontSize(12).TextColor(pal.Subtle)
			})
		} else {
			ui.Column(c).
				Key("conn-upgrade-target-list").
				FillWidth().
				MaxHeight(320).
				Radius(9).
				Background(st.inputBg).
				Border(1, pal.Border).
				Clip().
				Children(func() {
					ui.Scroll(c.Key("conn-upgrade-target-scroll")).
						FillWidth().
						MaxHeight(320).
						Children(func() {
							ui.Column(c).FillWidth().Padding(6).Gap(5).Children(func() {
								for _, target := range targets {
									target := target
									checked := p.connections.upgradeSelected[target.ID]
									rowBtn := ui.ButtonBase(c.Key("conn-up-row-" + target.ID)).
										FillWidth().
										Padding(8, 10).
										Gap(10).
										Radius(8).
										AlignItems(ui.Center).
										Cursor(ui.CursorPointer).
										Label("选择升级 " + target.ID)
									if checked {
										rowBtn.Background(pal.OrangeSoft).Border(1, st.orangeBar)
									} else if rowBtn.Hovered() {
										rowBtn.Background(st.railHover).Border(1, pal.BorderStrong)
									} else {
										rowBtn.Background(st.paperBg).Border(1, pal.Border)
									}
									rowBtn.Children(func() {
										mark := "☐"
										markCol := pal.Subtle
										if checked {
											mark = "☑"
											markCol = st.orangeBar
										}
										ui.Text(c, mark).FontSize(14).TextColor(markCol).Shrink(0)

										// Brand icon
										ui.Box(c).Size(24, 24).Radius(6).Background(st.keyBg).Border(1, pal.Border).Center().Shrink(0).Children(func() {
											if bmp := theme.AgentBrandBitmap(target.Kind, pal.Dark); bmp != nil {
												ui.Image(c, bmp).Size(16, 16).Fit(ui.Contain)
											} else if svg := theme.Icon("bot"); svg != nil {
												ui.Icon(c, svg).FontSize(13).TextColor(pal.Ink)
											}
										})

										// Name + Environment + optional version check error
										ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
											ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
												ui.Text(c, firstNonEmpty(target.Name, target.ID)).
													FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
												braunPill(c, st.keyBg, pal.Subtle, pal.Border, nil, p.envDisplayName(target.ConnectionID))
											})
											if target.VersionError != "" {
												ui.Text(c, target.VersionError).FontSize(11).TextColor(st.warnFg).SingleLine().Ellipsis("…")
											}
										})

										// Version comparison: current -> latest
										curVer := firstNonEmpty(target.CurrentVersion, "未知")
										latVer := firstNonEmpty(target.LatestVersion, "未知")
										ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
											ui.Text(c, curVer).Font("monospace").FontSize(11.5).TextColor(pal.Muted)
											ui.Text(c, "→").FontSize(11).TextColor(pal.Subtle)
											latCol := pal.Muted
											if target.HasUpdate {
												latCol = st.okFg
											}
											ui.Text(c, latVer).Font("monospace").FontSize(11.5).FontWeight(600).TextColor(latCol)
										})

										// Status badge
										if target.VersionError != "" {
											braunPill(c, st.warnBg, st.warnFg, st.warnBorder, nil, "检查失败")
										} else if target.HasUpdate {
											dot := st.okFg
											braunPill(c, st.okBg, st.okFg, st.okBorder, &dot, "可升级")
										} else if curVer == "未知" {
											braunPill(c, st.keyBg, pal.Subtle, pal.Border, nil, "版本未知")
										} else {
											braunPill(c, st.keyBg, pal.Muted, pal.Border, nil, "已是最新")
										}
									})
									if rowBtn.Clicked() {
										if p.connections.upgradeSelected == nil {
											p.connections.upgradeSelected = map[string]bool{}
										}
										p.connections.upgradeSelected[target.ID] = !checked
									}
								}
							})
						})
				})
		}

		// Action footer
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if braunButton(c, pal, "conn-upgrade-recheck", btnSecondary, "refresh", "重新检测", p.client == nil).Clicked() {
				p.fetchUpgradeTargetsAsync(svc)
			}
			ui.Box(c).Grow(1)
			if braunButton(c, pal, "conn-upgrade-cancel", btnSecondary, "", "取消", false).Clicked() {
				p.connections.upgradeOpen = false
			}
			startLbl := fmt.Sprintf("开始升级选中 Agent (%d)", selectedCount)
			if braunButton(c, pal, "conn-upgrade-start", btnAccent, "trending-up", startLbl, selectedCount == 0 || p.connections.upgradeStarting || p.client == nil).Clicked() {
				p.startAgentBatchUpgradeAsync(svc)
			}
		})
	})
}
