package ops

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type bastionState struct {
	loaded    bool
	loading   bool
	executing bool
	err       string
	statusMsg string

	subTab string // "terminal" | "approvals" | "audit" | "config"

	statusMap  map[string]any
	sessions   []api.BastionSessionSummary
	approvals  []api.BastionApprovalItem
	audit      []api.BastionAuditEntry
	selectedID string
	tailOutput string
	lastExec   *api.BastionExecResult

	// Config sync epoch
	cfgEpoch       uint64
	syncedCfgEpoch uint64
	loadedCfg      api.BastionConfig

	// UI-thread buffers
	cmdBuf        string
	cfgPolicy     string
	cfgPuttyBuf   string
	cfgTimeoutBuf string
}

func (p *Page) loadBastion(svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.bastion.loading = true
	p.bastion.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()

		var errs []string
		st, err := p.client.GetBastionStatus(ctx)
		if err != nil {
			errs = append(errs, "状态: "+err.Error())
		}
		sessions, err := p.client.ListBastionSessions(ctx)
		if err != nil {
			errs = append(errs, "会话: "+err.Error())
		}
		approvals, err := p.client.ListBastionApprovals(ctx)
		if err != nil {
			errs = append(errs, "审批: "+err.Error())
		}
		audit, err := p.client.ListBastionAudit(ctx)
		if err != nil {
			errs = append(errs, "审计: "+err.Error())
		}

		p.mu.RLock()
		selID := p.bastion.selectedID
		p.mu.RUnlock()
		if selID == "" && len(sessions) > 0 {
			selID = sessions[0].ID
		}

		var tail string
		if selID != "" {
			if out, tErr := p.client.GetBastionSessionTail(ctx, selID, 120); tErr == nil {
				tail = out
			}
		}

		pendingCount := 0
		for _, ap := range approvals {
			if ap.Status == "" || strings.EqualFold(ap.Status, "pending") {
				pendingCount++
			}
		}

		p.mu.Lock()
		p.bastion.loading = false
		p.bastion.loaded = true
		if st != nil {
			p.bastion.statusMap = st
			if pol := mapString(st, "policy"); pol != "" {
				p.bastion.loadedCfg.Policy = pol
				p.bastion.cfgEpoch++
			}
		}
		if sessions != nil {
			p.bastion.sessions = sessions
		}
		if approvals != nil {
			p.bastion.approvals = approvals
			p.badgeBastion = pendingCount
		}
		if audit != nil {
			p.bastion.audit = audit
		}
		p.bastion.selectedID = selID
		if tail != "" {
			p.bastion.tailOutput = tail
		}
		p.bastion.err = strings.Join(errs, " | ")
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) refreshBastionTail(sessionID string, svc ui.Services) {
	if p.client == nil || sessionID == "" {
		return
	}
	p.mu.Lock()
	p.bastion.selectedID = sessionID
	p.bastion.loading = true
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		out, err := p.client.GetBastionSessionTail(ctx, sessionID, 120)
		p.mu.Lock()
		p.bastion.loading = false
		if err != nil {
			p.bastion.err = "拉取终端输出失败: " + err.Error()
		} else {
			p.bastion.tailOutput = out
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) execBastionCommand(sessionID, cmd string, svc ui.Services) {
	if p.client == nil || sessionID == "" || strings.TrimSpace(cmd) == "" {
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		res, err := p.client.ExecBastionCommand(ctx, sessionID, api.BastionExecRequest{
			Command: cmd,
		})
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "命令执行失败: " + err.Error()
		} else {
			p.bastion.lastExec = &res
			if res.Output != "" {
				if p.bastion.tailOutput != "" {
					p.bastion.tailOutput += "\n$ " + cmd + "\n" + res.Output
				} else {
					p.bastion.tailOutput = "$ " + cmd + "\n" + res.Output
				}
			}
			p.bastion.statusMsg = fmt.Sprintf("命令已执行 (exit=%d, %dms)", res.ExitCode, res.DurationMS)
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) interruptBastionSession(sessionID string, svc ui.Services) {
	if p.client == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.InterruptBastionSession(ctx, sessionID)
		p.mu.Lock()
		if err != nil {
			p.bastion.err = "发送 Ctrl+C 失败: " + err.Error()
		} else {
			p.bastion.statusMsg = "已向会话 " + sessionID + " 发送中断信号 (Ctrl+C)"
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) closeBastionSession(sessionID string, svc ui.Services) {
	if p.client == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		err := p.client.CloseBastionSession(ctx, sessionID)
		p.mu.Lock()
		if err != nil {
			p.bastion.err = "断开会话失败: " + err.Error()
		} else {
			p.bastion.statusMsg = "已断开堡垒机会话 " + sessionID
			for i := range p.bastion.sessions {
				if p.bastion.sessions[i].ID == sessionID {
					p.bastion.sessions[i].State = "closed"
				}
			}
		}
		p.mu.Unlock()
		invalidateSafe(svc)
	}()
}

func (p *Page) decideBastionApproval(approvalID string, approve bool, svc ui.Services) {
	if p.client == nil || approvalID == "" {
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		updated, err := p.client.DecideBastionApproval(ctx, approvalID, approve)
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "处理堡垒机审批失败: " + err.Error()
		} else {
			pendingCount := 0
			for i := range p.bastion.approvals {
				if p.bastion.approvals[i].ID == approvalID {
					if updated.Status != "" {
						p.bastion.approvals[i].Status = updated.Status
					} else if approve {
						p.bastion.approvals[i].Status = "approved"
					} else {
						p.bastion.approvals[i].Status = "rejected"
					}
				}
				if p.bastion.approvals[i].Status == "" || strings.EqualFold(p.bastion.approvals[i].Status, "pending") {
					pendingCount++
				}
			}
			p.badgeBastion = pendingCount
			verdict := "已拒绝"
			if approve {
				verdict = "已批准"
			}
			p.bastion.statusMsg = fmt.Sprintf("堡垒机审批 %s：%s", approvalID, verdict)
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("堡垒机审批已处理", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) saveBastionConfig(cfg api.BastionConfig, svc ui.Services) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.bastion.executing = true
	p.bastion.err = ""
	p.mu.Unlock()
	invalidateSafe(svc)

	go func() {
		ctx, cancel := opsCtx()
		defer cancel()
		saved, err := p.client.UpdateBastionConfig(ctx, cfg)
		p.mu.Lock()
		p.bastion.executing = false
		if err != nil {
			p.bastion.err = "更新堡垒机配置失败: " + err.Error()
		} else {
			p.bastion.loadedCfg = saved
			p.bastion.cfgEpoch++
			p.bastion.statusMsg = "堡垒机安全策略已更新：" + saved.Policy
		}
		p.mu.Unlock()
		if err == nil {
			p.pushToast("堡垒机配置已保存", state.ToastSuccess)
		}
		invalidateSafe(svc)
	}()
}

func (p *Page) renderBastion(c *ui.Context, pal theme.Palette, svc ui.Services) {
	p.mu.RLock()
	loading := p.bastion.loading
	executing := p.bastion.executing
	errMsg := p.bastion.err
	statusMsg := p.bastion.statusMsg
	subTab := nonEmpty(p.bastion.subTab, "terminal")
	statusMap := p.bastion.statusMap
	sessions := append([]api.BastionSessionSummary(nil), p.bastion.sessions...)
	approvals := append([]api.BastionApprovalItem(nil), p.bastion.approvals...)
	audit := append([]api.BastionAuditEntry(nil), p.bastion.audit...)
	selID := p.bastion.selectedID
	tailOutput := p.bastion.tailOutput
	lastExec := p.bastion.lastExec
	cfgEpoch := p.bastion.cfgEpoch
	loadedCfg := p.bastion.loadedCfg
	p.mu.RUnlock()

	if cfgEpoch != p.bastion.syncedCfgEpoch {
		p.bastion.syncedCfgEpoch = cfgEpoch
		if loadedCfg.Policy != "" {
			p.bastion.cfgPolicy = loadedCfg.Policy
		}
		if loadedCfg.FallbackPuttyPath != "" {
			p.bastion.cfgPuttyBuf = loadedCfg.FallbackPuttyPath
		}
		if loadedCfg.DefaultTimeoutSec > 0 {
			p.bastion.cfgTimeoutBuf = strconv.Itoa(loadedCfg.DefaultTimeoutSec)
		}
	}

	pendingItems := make([]api.BastionApprovalItem, 0, len(approvals))
	for _, ap := range approvals {
		if ap.Status == "" || strings.EqualFold(ap.Status, "pending") {
			pendingItems = append(pendingItems, ap)
		}
	}
	pendingApprovals := len(pendingItems)
	onlineSessions := 0
	for _, s := range sessions {
		if s.State == "" || strings.EqualFold(s.State, "connected") {
			onlineSessions++
		}
	}

	compact := p.isCompact(c)
	curPolicy := nonEmpty(p.bastion.cfgPolicy, loadedCfg.Policy, "manual")

	if !compact && !p.inUnifiedView {
		opsPageHeroHeader(
			c, pal, "bst-hero-header", "terminal", "terminal",
			"SSH 桥接 · 堡垒机控制台",
			"实时终端同步、高危命令人工拦截审批、安全策略切换与完整审计留痕",
			func() {
				opsPill(c, pal, fmt.Sprintf("%d 在线", onlineSessions), pal.EmeraldSoft, pal.Emerald)
				if pendingApprovals > 0 {
					opsPill(c, pal, fmt.Sprintf("%d 待审批", pendingApprovals), pal.AmberSoft, pal.Amber)
				}
			},
			func() {
				if loading {
					theme.LiveSpinner(c, pal, 14)
				}
				refBtn := opsButton(c, pal, "bst-top-refresh", "refresh", "刷新", false, loading)
				if refBtn.Clicked() {
					p.loadBastion(svc)
				}
			},
		)
	}

	opsErrorBanner(c, pal, errMsg, func() { p.loadBastion(svc) })
	opsStatusBanner(c, pal, statusMsg)

	// 1:1 Topbar (BastionTerminalPanel.tsx): Policy Quick-Toggle + Online Badge + Sub-view Tabs
	opsCardCompact(c, pal, "bst-nav-card", compact, func() {
		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			// Online indicator + Quick Policy Pill
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Row(c).Padding(2, 8).Gap(5).Radius(99).Background(condColor(onlineSessions > 0, pal.EmeraldSoft, pal.WellBg)).AlignItems(ui.Center).Shrink(0).Children(func() {
					theme.StatusDot(c, condColor(onlineSessions > 0, pal.Emerald, pal.Subtle), 6)
					ui.Text(c, fmt.Sprintf("%d 会话在线", onlineSessions)).FontSize(11).Bold().TextColor(condColor(onlineSessions > 0, pal.Emerald, pal.Muted)).SingleLine()
				})

				// Clickable Policy Quick-Toggle matching BastionTerminalPanel.tsx
				polLabel := "手动审批"
				polBg, polFg := pal.AmberSoft, pal.Amber
				if curPolicy == "readonly_auto" {
					polLabel = "只读自动放行"
					polBg, polFg = pal.BlueSoft, pal.Blue
				}
				polPill := ui.Row(c).
					Key("bst-policy-quick-toggle").
					Height(24).
					Padding(0, 9).
					Gap(5).
					Radius(99).
					Background(polBg).
					Border(1, polFg).
					AlignItems(ui.Center).
					Label("切换策略: " + polLabel).
					Cursor(ui.CursorPointer).
					Shrink(0)
				polPill.Children(func() {
					opsIcon(c, "approval-strict", 11, polFg)
					ui.Text(c, polLabel).FontSize(10.5).Bold().TextColor(polFg).SingleLine()
				})
				if polPill.Clicked() && !executing {
					nextPol := "readonly_auto"
					if curPolicy == "readonly_auto" {
						nextPol = "manual"
					}
					p.bastion.cfgPolicy = nextPol
					timeoutSec, _ := strconv.Atoi(strings.TrimSpace(p.bastion.cfgTimeoutBuf))
					if timeoutSec <= 0 {
						timeoutSec = 60
					}
					p.saveBastionConfig(api.BastionConfig{
						Policy:            nextPol,
						FallbackPuttyPath: strings.TrimSpace(p.bastion.cfgPuttyBuf),
						DefaultTimeoutSec: timeoutSec,
					}, svc)
				}
			})

			if !compact {
				ui.Box(c).Grow(1)
			}

			opsSegmentedWell(c, pal, "bst-subtabs-well", func() {
				for _, tab := range []struct{ id, label string }{
					{"terminal", "终端控制台"},
					{"approvals", fmt.Sprintf("审批待办 (%d)", pendingApprovals)},
					{"audit", fmt.Sprintf("审计日志 (%d)", len(audit))},
					{"config", "安全配置"},
				} {
					tab := tab
					seg := opsSegItem(c, pal, "bst-tab-"+tab.id, tab.label, subTab == tab.id)
					if seg.Clicked() {
						p.mu.Lock()
						p.bastion.subTab = tab.id
						p.mu.Unlock()
					}
				}
			})
		})
	})

	// Inline Pending Approvals Alert Banner on Terminal tab (matching BastionTerminalPanel.tsx!)
	if subTab == "terminal" && pendingApprovals > 0 {
		first := pendingItems[0]
		ui.Column(c).
			Key("bst-inline-approval-banner").
			WidthPercent(100).
			Radius(9).
			Background(pal.AmberSoft).
			Border(1, pal.Amber).
			Padding(9, 11).
			Gap(6).
			Children(func() {
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					opsIcon(c, "alert-triangle", 13, pal.Amber)
					ui.Text(c, fmt.Sprintf("待审批远端命令 (%d)", pendingApprovals)).FontSize(12).Bold().TextColor(pal.Amber)
					opsPill(c, pal, bastionRiskLabel(first.Risk), pal.RedSoft, pal.Red)
					ui.Text(c, nonEmpty(first.SessionTitle, first.Host, first.SessionID)).Font("monospace").FontSize(11).TextColor(pal.Ink).Grow(1).MinWidth(80).SingleLine().Ellipsis("…")
				})
				opsDarkTerminal(c, pal, "bst-inline-ap-cmd", first.Command, 54)
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					if first.Reason != "" {
						ui.Text(c, first.Reason).FontSize(11).TextColor(pal.Muted).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
					} else {
						ui.Box(c).Grow(1)
					}
					goBtn := opsButton(c, pal, "bst-inline-goto-ap", "approval-strict", "处理审批", false, false)
					if goBtn.Clicked() {
						p.mu.Lock()
						p.bastion.subTab = "approvals"
						p.mu.Unlock()
					}
				})
			})
	}

	switch subTab {
	case "approvals":
		p.renderBastionApprovals(c, pal, svc, approvals, executing, compact)
	case "audit":
		p.renderBastionAudit(c, pal, audit, compact)
	case "config":
		p.renderBastionConfig(c, pal, svc, statusMap, executing, compact)
	default:
		p.renderBastionTerminal(c, pal, svc, sessions, selID, tailOutput, lastExec, executing, compact)
	}
}

func (p *Page) renderBastionTerminal(
	c *ui.Context,
	pal theme.Palette,
	svc ui.Services,
	sessions []api.BastionSessionSummary,
	selID, tailOutput string,
	lastExec *api.BastionExecResult,
	executing bool,
	compact bool,
) {
	var selected *api.BastionSessionSummary
	for i := range sessions {
		if sessions[i].ID == selID {
			selected = &sessions[i]
			break
		}
	}
	if selected == nil && len(sessions) > 0 {
		selected = &sessions[0]
		selID = selected.ID
	}

	// Horizontal Session Tab Bar (matching bastion.css .bastion-tablist) — keeps terminal above the fold in 520px Sidecar!
	if len(sessions) > 0 {
		ui.Row(c).
			Key("bst-session-tablist").
			WidthPercent(100).
			Wrap().
			Gap(6).
			AlignItems(ui.Center).
			Children(func() {
				for _, s := range sessions {
					s := s
					isSel := s.ID == selID
					isOnline := s.State == "" || strings.EqualFold(s.State, "connected")
					tab := ui.Column(c).
						Key("bst-sess-"+s.ID).
						Radius(8).
						Background(condColor(isSel, pal.CardBg, pal.WellBg)).
						Border(1, condColor(isSel, pal.Orange, pal.Border)).
						Padding(6, 10, 0, 10).
						Gap(5).
						Cursor(ui.CursorPointer).
						Clip().
						Shrink(0)
					tab.Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							theme.StatusDot(c, condColor(isOnline, pal.Emerald, pal.Subtle), 6.5)
							ui.Text(c, nonEmpty(s.Title, s.Host, s.ID)).
								FontSize(12).
								FontWeight(condWeight(isSel, 700, 500)).
								TextColor(condColor(isSel, pal.Ink, pal.Muted)).
								SingleLine()
							if s.Host != "" && s.Title != "" && s.Host != s.Title && !compact {
								ui.Text(c, s.Host).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
							}
						})
						barCol := ui.Color{}
						if isSel {
							barCol = pal.Orange
						}
						ui.Box(c).WidthPercent(100).Height(2.5).Radius(2).Background(barCol)
					})
					if tab.Clicked() && !isSel {
						p.refreshBastionTail(s.ID, svc)
					}
				}
			})
	} else {
		opsCardCompact(c, pal, "bst-empty-sessions", compact, func() {
			opsEmptyState(c, pal, "terminal", "暂无活跃 SSH 桥接会话", "在 Xshell / SecureCRT 或本机客户端接入堡垒机后将自动出现终端标签页")
		})
	}

	// Dark CRT/LCD Terminal Stage Card (matching BastionTerminalPanel.tsx)
	termBg := ui.Hex("#101418")
	stageHeaderBg := ui.Hex("#161C23")
	stageBorder := ui.Hex("#24303F")
	if pal.Dark {
		termBg = ui.Hex("#0B0E12")
		stageHeaderBg = ui.Hex("#131820")
		stageBorder = pal.BorderStrong
	}

	ui.Column(c).
		Key("bst-term-card").
		WidthPercent(100).
		MinWidth(0).
		Radius(10).
		Background(termBg).
		Border(1, stageBorder).
		Clip().
		Children(func() {
			// Dark Terminal Stage Sub-bar
			ui.Row(c).
				WidthPercent(100).
				Wrap().
				Background(stageHeaderBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(stageBorder).
				Padding(8, 11).
				Gap(8).
				AlignItems(ui.Center).
				Children(func() {
					if selected != nil {
						isOnline := selected.State == "" || strings.EqualFold(selected.State, "connected")
						theme.StatusDot(c, condColor(isOnline, pal.Emerald, pal.Subtle), 7)
						clientTag := "SSH 在线"
						if !isOnline {
							clientTag = "已断开"
						} else if strings.Contains(strings.ToLower(selected.ClientType), "xshell") {
							clientTag = "官方 Xshell 同步"
						} else if strings.Contains(strings.ToLower(selected.ClientType), "securecrt") {
							clientTag = "官方 SecureCRT 同步"
						}
						opsPill(c, pal, clientTag, ui.RGBA(16, 185, 129, 0.16), ui.Hex("#34D399"))
						hostLine := nonEmpty(selected.Host, selected.ID)
						if selected.Username != "" {
							hostLine = selected.Username + "@" + hostLine
						}
						if selected.Port > 0 {
							hostLine = fmt.Sprintf("%s:%d", hostLine, selected.Port)
						}
						ui.Text(c, hostLine).Font("monospace").FontSize(11.5).TextColor(ui.Hex("#CBD5E1")).SingleLine().Ellipsis("…").Grow(1).MinWidth(100)

						if selected.BoundSessionID != "" && p.cb.OnOpenSession != nil {
							jumpBtn := bastionDarkBtn(c, "bst-jump-"+selected.ID, "chat", "绑定会话", false)
							if jumpBtn.Clicked() {
								p.cb.OnOpenSession(selected.BoundAgentID, selected.BoundSessionID)
							}
						}
					} else {
						ui.Text(c, "终端实时输出 (tail)").Font("monospace").FontSize(12).Bold().TextColor(ui.Hex("#94A3B8")).Grow(1)
					}

					if selected != nil {
						ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
							tBtn := bastionDarkBtn(c, "bst-tail-ref", "refresh", "刷新输出", false)
							if tBtn.Clicked() {
								p.refreshBastionTail(selected.ID, svc)
							}
							intBtn := bastionDarkBtn(c, "bst-interrupt", "stop", "Ctrl+C", false)
							if intBtn.Clicked() {
								p.interruptBastionSession(selected.ID, svc)
							}
							closeBtn := bastionDarkBtn(c, "bst-close", "x", "断开会话", true)
							if closeBtn.Clicked() {
								p.closeBastionSession(selected.ID, svc)
							}
						})
					}
				})

			// Terminal Viewport
			displayOut := tailOutput
			if displayOut == "" && selected != nil && selected.TailPreview != "" {
				displayOut = selected.TailPreview
			}
			monoH := float32(310)
			if compact {
				monoH = 270
			}
			ui.Column(c).WidthPercent(100).Padding(10, 12).Children(func() {
				outText := displayOut
				outCol := ui.Hex("#E2E8F0")
				if strings.TrimSpace(outText) == "" {
					outText = "$ 等待终端实时输出…"
					outCol = ui.Hex("#64748B")
				}
				ui.Scroll(c.Key("bst-tail-lcd")).
					WidthPercent(100).
					MinHeight(120).
					MaxHeight(monoH).
					Children(func() {
						ui.Text(c, outText).
							Font("monospace").
							FontSize(11.5).
							LineHeight(1.5).
							TextColor(outCol).
							Wrap()
					})
			})

			// Last Exec Telemetry Strip
			if lastExec != nil {
				ui.Row(c).
					WidthPercent(100).
					Wrap().
					Background(stageHeaderBg).
					BorderWidth(1, 0, 0, 0).
					BorderColor(stageBorder).
					Padding(6, 11).
					Gap(6).
					AlignItems(ui.Center).
					Children(func() {
						opsStatusBadge(c, pal, condString(lastExec.OK, "ok", "failed"))
						opsPill(c, pal, fmt.Sprintf("exit %d · %dms", lastExec.ExitCode, lastExec.DurationMS), ui.RGBA(148, 163, 184, 0.14), ui.Hex("#CBD5E1"))
						if lastExec.Risk != "" {
							opsStatusBadge(c, pal, lastExec.Risk)
						}
						if lastExec.Decision != "" {
							opsPill(c, pal, lastExec.Decision, pal.BlueSoft, pal.Blue)
						}
					})
			}

			// Bottom Command Prompt Composer
			ui.Row(c).
				WidthPercent(100).
				MinWidth(0).
				Background(pal.CardBg).
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Padding(8, 10).
				Gap(7).
				AlignItems(ui.Center).
				Children(func() {
					ui.Text(c, "$").Font("monospace").FontSize(13).Bold().TextColor(pal.Orange).Shrink(0)
					in := opsTextInput(c, pal, "bst-cmd-input", &p.bastion.cmdBuf, "输入 SSH 命令（如 uptime / df -h）按 Enter 执行…").Grow(1).MinWidth(0)
					runBtn := opsButton(c, pal, "bst-exec-btn", "send", "执行命令", true, executing || selected == nil)
					if (runBtn.Clicked() || in.Submitted()) && selected != nil {
						cmd := strings.TrimSpace(p.bastion.cmdBuf)
						if cmd != "" {
							p.execBastionCommand(selected.ID, cmd, svc)
							p.bastion.cmdBuf = ""
						}
					}
				})
		})
}

func (p *Page) renderBastionApprovals(c *ui.Context, pal theme.Palette, svc ui.Services, approvals []api.BastionApprovalItem, busy, compact bool) {
	opsCardCompact(c, pal, "bst-approvals-card", compact, func() {
		opsSectionHeaderCompact(c, pal, "approval-strict", "高危命令审批待办", "Agent 发起的堡垒机命令需经人工审核方可放行", compact, nil)
		if len(approvals) == 0 {
			opsEmptyState(c, pal, "check-circle", "当前无待审批的堡垒机命令", "所有 Agent 远端命令均已处置完毕")
			return
		}
		ui.Column(c).WidthPercent(100).Gap(8).Children(func() {
			for _, ap := range approvals {
				ap := ap
				pending := ap.Status == "" || strings.EqualFold(ap.Status, "pending")
				ui.Column(c).
					Key("bst-ap-"+ap.ID).
					WidthPercent(100).
					MinWidth(0).
					Radius(8).
					Background(pal.CardActive).
					Border(1, condColor(pending, pal.Amber, pal.Border)).
					Padding(10, 12).
					Gap(6).
					Children(func() {
						ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
							opsStatusBadge(c, pal, nonEmpty(ap.Risk, "write"))
							opsPill(c, pal, bastionRiskLabel(ap.Risk), pal.WellBg, pal.Ink)
							opsStatusBadge(c, pal, nonEmpty(ap.Status, "pending"))
							ui.Text(c, nonEmpty(ap.SessionTitle, ap.Host, ap.SessionID)).FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1).MinWidth(100).SingleLine().Ellipsis("…")
							ui.Text(c, formatCompactTime(ap.CreatedAt)).Font("monospace").FontSize(11).TextColor(pal.Subtle)
						})
						opsDarkTerminal(c, pal, "bst-ap-cmd-"+ap.ID, ap.Command, 90)
						if ap.Reason != "" {
							ui.Text(c, "原因: "+ap.Reason).FontSize(12).TextColor(pal.Muted).Wrap()
						}
						ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
							if ap.CallerAgent != "" {
								opsPill(c, pal, "Agent: "+ap.CallerAgent, pal.WellBg, pal.Muted)
							}
							ui.Box(c).Grow(1)
							if pending {
								okBtn := opsButton(c, pal, "bst-ap-ok-"+ap.ID, "check", "批准执行", true, busy)
								if okBtn.Clicked() {
									p.decideBastionApproval(ap.ID, true, svc)
								}
								rejBtn := opsDangerButton(c, pal, "bst-ap-rej-"+ap.ID, "x", "拒绝命令", busy)
								if rejBtn.Clicked() {
									p.decideBastionApproval(ap.ID, false, svc)
								}
							}
						})
					})
			}
		})
	})
}

func (p *Page) renderBastionAudit(c *ui.Context, pal theme.Palette, audit []api.BastionAuditEntry, compact bool) {
	opsCardCompact(c, pal, "bst-audit-card", compact, func() {
		opsSectionHeaderCompact(c, pal, "file-code", "堡垒机命令审计日志", "完整记录所有终端与 Agent 执行历史", compact, nil)
		if len(audit) == 0 {
			opsEmptyState(c, pal, "file-code", "暂无审计日志记录", "执行命令后将自动写入审计流水")
			return
		}
		ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
			for _, entry := range audit {
				entry := entry
				if compact {
					ui.Column(c).
						Key("bst-aud-"+entry.ID).
						WidthPercent(100).
						MinWidth(0).
						Radius(8).
						Background(pal.CardActive).
						Border(1, pal.Border).
						Padding(8, 10).
						Gap(5).
						Children(func() {
							ui.Row(c).WidthPercent(100).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
								opsStatusBadge(c, pal, nonEmpty(entry.Risk, "readonly"))
								opsStatusBadge(c, pal, nonEmpty(entry.Decision, "approved"))
								ui.Text(c, fmt.Sprintf("exit=%d · %dms", entry.ExitCode, entry.DurationMS)).Font("monospace").FontSize(10.5).TextColor(pal.Muted)
								ui.Box(c).Grow(1)
								ui.Text(c, formatCompactTime(entry.Timestamp)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							})
							ui.Text(c, entry.Command).Font("monospace").FontSize(11.5).TextColor(pal.Ink).Wrap()
						})
					continue
				}
				ui.Row(c).
					Key("bst-aud-"+entry.ID).
					WidthPercent(100).
					Radius(8).
					Background(pal.CardActive).
					Border(1, pal.Border).
					Padding(8, 11).
					Gap(8).
					AlignItems(ui.Center).
					Children(func() {
						ui.Text(c, formatCompactTime(entry.Timestamp)).Font("monospace").FontSize(11).TextColor(pal.Subtle).Width(86).Shrink(0)
						opsStatusBadge(c, pal, nonEmpty(entry.Risk, "readonly"))
						opsStatusBadge(c, pal, nonEmpty(entry.Decision, "approved"))
						ui.Text(c, entry.Command).Font("monospace").FontSize(11.5).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
						ui.Text(c, fmt.Sprintf("exit=%d · %dms", entry.ExitCode, entry.DurationMS)).Font("monospace").FontSize(11).TextColor(pal.Muted).Shrink(0)
					})
			}
		})
	})
}

func (p *Page) renderBastionConfig(c *ui.Context, pal theme.Palette, svc ui.Services, statusMap map[string]any, busy, compact bool) {
	opsCardCompact(c, pal, "bst-cfg-card", compact, func() {
		opsSectionHeaderCompact(c, pal, "settings", "安全策略与客户端桥接配置", "控制 Agent 命令审批模式、默认超时与 Xshell/PuTTY 桥接参数", compact, nil)

		// Xshell / Local Bridge status well matching BastionTerminalPanel.tsx
		if len(statusMap) > 0 {
			scriptPath := mapString(statusMap, "xshell_bridge_script", "bridge_script")
			ui.Column(c).WidthPercent(100).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Padding(9, 11).Gap(4).Children(func() {
				ui.Row(c).WidthPercent(100).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					opsIcon(c, "wifi", 13, pal.Emerald)
					ui.Text(c, "本机 SSH 桥接守护状态").FontSize(12).Bold().TextColor(pal.Ink).Grow(1)
					runningStr := "online"
					if mapString(statusMap, "running") == "false" {
						runningStr = "offline"
					}
					opsStatusBadge(c, pal, runningStr)
				})
				if scriptPath != "" {
					ui.Text(c, "Xshell 同步脚本: "+scriptPath).Font("monospace").FontSize(10.5).TextColor(pal.Muted).Wrap()
				} else {
					ui.Text(c, "在 Xshell / SecureCRT 中加载 astrorder-xshell-bridge.js 即可自动同步在线终端").FontSize(11).TextColor(pal.Muted).Wrap()
				}
			})
		}

		ui.Row(c).WidthPercent(100).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "审批策略:").FontSize(12).Bold().TextColor(pal.Muted).Shrink(0)
			for _, pol := range []struct{ id, label string }{
				{"manual", "manual（全部人工审批）"},
				{"readonly_auto", "readonly_auto（只读自动放行）"},
			} {
				pol := pol
				chip := opsChipButton(c, pal, "bst-pol-"+pol.id, pol.label, p.bastion.cfgPolicy == pol.id)
				if chip.Clicked() {
					p.bastion.cfgPolicy = pol.id
				}
			}
		})

		if compact {
			ui.Column(c).WidthPercent(100).MinWidth(0).Gap(8).Children(func() {
				ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
					ui.Text(c, "默认命令超时 (秒)").FontSize(11).TextColor(pal.Muted)
					opsTextInput(c, pal, "bst-cfg-timeout", &p.bastion.cfgTimeoutBuf, "60").WidthPercent(100)
				})
				ui.Column(c).WidthPercent(100).Gap(4).Children(func() {
					ui.Text(c, "Fallback PuTTY 路径（可选）").FontSize(11).TextColor(pal.Muted)
					opsTextInput(c, pal, "bst-cfg-putty", &p.bastion.cfgPuttyBuf, `C:\Program Files\PuTTY\putty.exe`).WidthPercent(100)
				})
			})
		} else {
			ui.Row(c).WidthPercent(100).Wrap().Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(220).Gap(4).Children(func() {
					ui.Text(c, "默认命令超时 (秒)").FontSize(11).TextColor(pal.Muted)
					opsTextInput(c, pal, "bst-cfg-timeout", &p.bastion.cfgTimeoutBuf, "60").WidthPercent(100)
				})
				ui.Column(c).Grow(2).MinWidth(260).Gap(4).Children(func() {
					ui.Text(c, "Fallback PuTTY 路径（可选）").FontSize(11).TextColor(pal.Muted)
					opsTextInput(c, pal, "bst-cfg-putty", &p.bastion.cfgPuttyBuf, `C:\Program Files\PuTTY\putty.exe`).WidthPercent(100)
				})
			})
		}

		saveBtn := opsButton(c, pal, "bst-cfg-save", "check", "保存堡垒机配置", true, busy)
		if saveBtn.Clicked() {
			timeoutSec, _ := strconv.Atoi(strings.TrimSpace(p.bastion.cfgTimeoutBuf))
			if timeoutSec <= 0 {
				timeoutSec = 60
			}
			p.saveBastionConfig(api.BastionConfig{
				Policy:            nonEmpty(p.bastion.cfgPolicy, "manual"),
				FallbackPuttyPath: strings.TrimSpace(p.bastion.cfgPuttyBuf),
				DefaultTimeoutSec: timeoutSec,
			}, svc)
		}
	})
}

func bastionDarkBtn(c *ui.Context, key, iconName, label string, danger bool) ui.Element {
	bg := ui.Hex("#1E293B")
	fg := ui.Hex("#E2E8F0")
	border := ui.Hex("#334155")
	if danger {
		bg = ui.RGBA(239, 68, 68, 0.16)
		fg = ui.Hex("#F87171")
		border = ui.RGBA(239, 68, 68, 0.45)
	}
	el := ui.Row(c).
		Key(key).
		Height(25).
		Padding(0, 9).
		Gap(5).
		AlignItems(ui.Center).
		Radius(6).
		Background(bg).
		Border(1, border).
		Label(label).
		Cursor(ui.CursorPointer).
		Shrink(0)
	if el.Hovered() {
		if danger {
			el.Background(ui.Hex("#DC2626")).Border(1, ui.Hex("#DC2626"))
			fg = ui.Hex("#FFFFFF")
		} else {
			el.Background(ui.Hex("#334155")).Border(1, ui.Hex("#475569"))
		}
	}
	el.Children(func() {
		if iconName != "" {
			opsIcon(c, iconName, 11.5, fg)
		}
		ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
	})
	return el
}

func bastionRiskLabel(risk string) string {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "high", "dangerous", "critical":
		return "高危变更"
	case "write", "medium":
		return "常规/写入"
	case "readonly", "low":
		return "只读诊断"
	default:
		return nonEmpty(risk, "常规")
	}
}

func condString(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}
