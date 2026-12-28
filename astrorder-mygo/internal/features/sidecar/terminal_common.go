package sidecar

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type terminalLogEntry struct {
	Timestamp string
	Kind      string // "cmd" | "out" | "err" | "info"
	Text      string
}

func (p *Panel) appendTerminalLog(kind, text string) {
	text = strings.TrimRight(text, "\r\n")
	if text == "" {
		return
	}
	entry := terminalLogEntry{
		Timestamp: time.Now().Format("15:04:05"),
		Kind:      kind,
		Text:      text,
	}
	p.mu.Lock()
	p.termLogs = append(p.termLogs, entry)
	if len(p.termLogs) > 120 {
		p.termLogs = append([]terminalLogEntry(nil), p.termLogs[len(p.termLogs)-120:]...)
	}
	p.mu.Unlock()
}

func (p *Panel) clearTerminalLogs() {
	p.mu.Lock()
	p.termLogs = nil
	p.mu.Unlock()
}

func (p *Panel) snapshotBastionState() (
	sessions []api.BastionSessionSummary,
	selectedID string,
	loading bool,
	errMsg string,
	running bool,
	logs []terminalLogEntry,
) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.bastionSessions) > 0 {
		sessions = append([]api.BastionSessionSummary(nil), p.bastionSessions...)
	}
	selectedID = p.bastionSelectedID
	loading = p.bastionLoading
	errMsg = p.bastionErr
	running = p.termCmdRunning
	if len(p.termLogs) > 0 {
		logs = append([]terminalLogEntry(nil), p.termLogs...)
	}
	return
}

func (p *Panel) maybeLoadBastionSessions(snap panelSnapshot, svc ui.Services) {
	if !p.canFetch() {
		return
	}
	scopeID := snap.sessionKey + "|" + snap.workspace
	p.mu.Lock()
	if p.bastionLoadedFor == scopeID || p.bastionLoading {
		p.mu.Unlock()
		return
	}
	p.bastionLoadedFor = scopeID
	p.mu.Unlock()
	p.fetchBastionSessions(svc)
}

func (p *Panel) refreshTerminalTab(snap panelSnapshot, svc ui.Services) {
	if !p.canFetch() {
		svc.Invalidate()
		return
	}
	scopeID := snap.sessionKey + "|" + snap.workspace
	p.mu.Lock()
	p.bastionLoadedFor = scopeID
	p.mu.Unlock()
	p.fetchBastionSessions(svc)
}

func (p *Panel) fetchBastionSessions(svc ui.Services) {
	if !p.canFetch() {
		return
	}
	reqID := p.bastionSeq.Add(1)
	p.mu.Lock()
	p.bastionLoading = true
	p.bastionErr = ""
	p.mu.Unlock()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		items, err := p.client.ListBastionSessions(ctx)
		if p.bastionSeq.Load() != reqID {
			return
		}
		p.mu.Lock()
		p.bastionLoading = false
		if err != nil {
			p.bastionErr = err.Error()
		} else {
			p.bastionSessions = items
			// Keep existing selection if still present.
			if p.bastionSelectedID != "" {
				found := false
				for _, s := range items {
					if s.ID == p.bastionSelectedID {
						found = true
						break
					}
				}
				if !found {
					p.bastionSelectedID = ""
				}
			}
			// Auto-select the first online Bastion session when none is selected.
			if p.bastionSelectedID == "" {
				for _, s := range items {
					if strings.EqualFold(s.State, "connected") {
						p.bastionSelectedID = s.ID
						break
					}
				}
			}
		}
		p.mu.Unlock()
		svc.Invalidate()
	}()
}

func (p *Panel) runBastionCommand(sessionID, command string, svc ui.Services) {
	command = strings.TrimSpace(command)
	if command == "" || sessionID == "" || !p.canFetch() {
		return
	}
	p.mu.Lock()
	if p.termCmdRunning {
		p.mu.Unlock()
		return
	}
	p.termCmdRunning = true
	p.mu.Unlock()

	p.appendTerminalLog("cmd", fmt.Sprintf("[bastion:%s] $ %s", sessionID, command))
	svc.Invalidate()

	go func() {
		ctx, cancel := fetchCtx()
		defer cancel()
		res, err := p.client.ExecBastionCommand(ctx, sessionID, api.BastionExecRequest{
			Command:    command,
			TimeoutSec: 15,
		})
		p.mu.Lock()
		p.termCmdRunning = false
		p.mu.Unlock()

		if err != nil {
			p.appendTerminalLog("err", "执行失败: "+err.Error())
		} else {
			if out := strings.TrimSpace(res.Output); out != "" {
				p.appendTerminalLog("out", out)
			} else if res.Decision != "" && res.Decision != "allow" && res.Decision != "approved" {
				reason := strings.TrimSpace(res.DecisionReason)
				if reason == "" {
					reason = res.Decision
				}
				p.appendTerminalLog("info", fmt.Sprintf("审批策略拦截 (%s): %s", res.Risk, reason))
			} else if !res.OK {
				p.appendTerminalLog("err", fmt.Sprintf("命令退出码 %d", res.ExitCode))
			} else {
				p.appendTerminalLog("info", fmt.Sprintf("已完成 (exit %d, %dms)", res.ExitCode, res.DurationMS))
			}
		}
		svc.Invalidate()
	}()
}

func (p *Panel) jumpToBastionOps() {
	if p.getOpsPage() != nil {
		p.OpenTab(SidecarBastion)
		return
	}
	if p.store != nil {
		p.store.Navigate(state.RouteOps, state.OpsTabBastion)
	}
}

func (p *Panel) renderBastionQuickRunner(
	c *ui.Context,
	pal theme.Palette,
	snap panelSnapshot,
	svc ui.Services,
	allowLocalFallback bool,
	onRunLocal func(workspace, command string, svc ui.Services),
) {
	p.maybeLoadBastionSessions(snap, svc)
	sessions, selectedID, loading, errMsg, running, logs := p.snapshotBastionState()

	// If local fallback is disabled (WASM) and selectedID is empty, pick first online bastion session.
	if !allowLocalFallback && selectedID == "" {
		for _, s := range sessions {
			if strings.EqualFold(s.State, "connected") {
				selectedID = s.ID
				break
			}
		}
	}

	submitCommand := func() {
		cmd := strings.TrimSpace(p.termCmdInput)
		if cmd == "" || running {
			return
		}
		p.termCmdInput = ""
		if selectedID != "" {
			p.runBastionCommand(selectedID, cmd, svc)
			return
		}
		if allowLocalFallback && onRunLocal != nil {
			onRunLocal(snap.workspace, cmd, svc)
			return
		}
		p.appendTerminalLog("info", "当前无在线 Bastion SSH 会话，请点击「前往 Bastion SSH」建立连接。")
		svc.Invalidate()
	}

	ui.Column(c).
		Key("sidecar-terminal-runner").
		Grow(1).
		FillWidth().
		MinHeight(180).
		Gap(8).
		Children(func() {
			// Target selector bar (Bastion sessions + optional local quick shell).
			ui.Row(c).
				FillWidth().
				Gap(5).
				AlignItems(ui.Center).
				Wrap().
				Shrink(0).
				Children(func() {
					ui.Text(c, "执行目标").FontSize(11).FontWeight(600).TextColor(pal.Subtle).NoWrap()

					if allowLocalFallback {
						localBtn := compactKeycap(c, pal, "terminal", "本机命令", "在当前工作区执行单次本地命令", selectedID == "")
						if localBtn.Clicked() {
							p.mu.Lock()
							p.bastionSelectedID = ""
							p.mu.Unlock()
						}
					}

					for _, s := range sessions {
						sess := s
						label := strings.TrimSpace(sess.Host)
						if label == "" {
							label = strings.TrimSpace(sess.Title)
						}
						if label == "" {
							label = sess.ID
						}
						btn := compactKeycap(c, pal, "wifi", label, fmt.Sprintf("Bastion SSH: %s (%s)", label, sess.State), selectedID == sess.ID)
						if btn.Clicked() {
							p.mu.Lock()
							p.bastionSelectedID = sess.ID
							p.mu.Unlock()
						}
					}

					if loading {
						theme.LiveSpinner(c, pal, 13)
					}

					ui.Box(c).Grow(1).MinWidth(0)

					refreshSessBtn := compactKeycap(c, pal, "refresh", "刷新会话", "刷新 Bastion SSH 会话列表", false)
					if refreshSessBtn.Clicked() {
						p.refreshTerminalTab(snap, svc)
					}
				})

			if errMsg != "" {
				ui.Text(c, "Bastion 会话获取提示: "+errMsg).
					FontSize(11).
					TextColor(pal.Amber).
					SingleLine().
					Ellipsis("…")
			}

			// Braun ET66 dark LCD monospace output console.
			ui.Column(c).
				Key("sidecar-terminal-lcd").
				Grow(1).
				FillWidth().
				MinHeight(100).
				Radius(9).
				Background(pal.LCDBg).
				Border(1, pal.BorderStrong).
				Clip().
				Children(func() {
					ui.Scroll(c).Key("sidecar-terminal-log-scroll").Grow(1).FillWidth().Children(func() {
						ui.Column(c).FillWidth().Padding(10, 10).Gap(4).Children(func() {
							if len(logs) == 0 {
								placeholder := "快速命令控制台就绪 — 输入命令后按回车或点击「执行」。"
								if selectedID != "" {
									placeholder = fmt.Sprintf("已连接 Bastion 会话 %s — 输入远程命令执行。", selectedID)
								} else if !allowLocalFallback {
									placeholder = "暂无在线 Bastion SSH 会话。可点击上方「前往 Bastion SSH」建立连接。"
								}
								ui.Text(c, placeholder).
									Font("monospace").
									FontSize(11.5).
									TextColor(pal.LCDMuted)
								return
							}
							for i, entry := range logs {
								col := pal.LCDInk
								switch entry.Kind {
								case "cmd":
									col = pal.Orange
								case "err":
									col = pal.Red
								case "info":
									col = pal.LCDMuted
								}
								ui.Text(c, entry.Text).
									Key(fmt.Sprintf("tlog-%d", i)).
									Font("monospace").
									FontSize(11.5).
									LineHeight(1.42).
									TextColor(col)
							}
						})
					})
				})

			// Command input row.
			ui.Row(c).
				Key("sidecar-terminal-input-row").
				FillWidth().
				Gap(6).
				AlignItems(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Row(c).
						Grow(1).
						MinWidth(0).
						Height(30).
						Padding(0, 8).
						Gap(6).
						AlignItems(ui.Center).
						Radius(8).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Text(c, "$").Font("monospace").FontSize(12).FontWeight(700).TextColor(pal.Orange).NoWrap()
							inp := ui.TextInputBase(c, &p.termCmdInput).
								Grow(1).
								Font("monospace").
								FontSize(12).
								TextColor(pal.Ink).
								Placeholder("输入命令 (如 git status)...").
								PlaceholderColor(pal.Subtle).
								Label("输入终端命令")
							if inp.Submitted() {
								submitCommand()
							}
						})

					runLabel := "执行"
					if running {
						runLabel = "执行中…"
					}
					runBtn := compactKeycap(c, pal, "send", runLabel, "执行当前命令", !running && strings.TrimSpace(p.termCmdInput) != "")
					if !running && runBtn.Clicked() {
						submitCommand()
					}

					clearBtn := compactKeycap(c, pal, "trash", "清空", "清空控制台输出", false)
					if clearBtn.Clicked() {
						p.clearTerminalLogs()
					}
				})
		})
}
