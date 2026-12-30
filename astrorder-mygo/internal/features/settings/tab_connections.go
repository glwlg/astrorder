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
}

func (p *Page) initConnectionsDefaults() {
	p.connections = connectionsTabState{
		selectedHostID: "local",
		editPort:       "22",
		testResults:    make(map[string]string),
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
		)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			snap, snapErr = p.client.GetConnections(ctx)
		}()
		go func() {
			defer wg.Done()
			envs, envErr = p.client.ListEnvironments(ctx)
		}()
		wg.Wait()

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
		p.mu.Unlock()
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
	settingsPageHeading(c, pal, "环境与 Agent 连接", "管理本机、WSL 与 SSH 远程运行环境及各托管 AI Agent 引擎的在线连接状态", busy, func() {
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
			}, func() {
				if len(env.Agents) == 0 {
					ui.Text(c, "点击右上角「探测 Agent」检查此环境中已安装的 Antigravity / Codex / Claude / Hermes / Grok。").
						FontSize(12).TextColor(pal.Subtle)
					return
				}
				ui.Row(c).FillWidth().Wrap().Gap(10).Children(func() {
					for ai, ag := range env.Agents {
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
