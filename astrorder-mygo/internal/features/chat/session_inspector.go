package chat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// [CHAT-P1-20]
// 1. Session Details Inspector Drawer (ID, workspace, env, engine, model, git, tokens & elapsed time, one-click copy)
// 2. Enhanced Handoff Summary Card (lazy GetSessionHandoffContext fetch, expand/collapse, source link, copy)
// 3. Compact SessionRuntimeBar (running background tasks with live log viewer, todos, subagents, queued commands)

// --- 1. Session Details Drawer ---

func (v *View) toggleDetailsDrawer() {
	if v.detailsDrawerOpen {
		v.detailsDrawerOpen = false
	} else {
		v.changesPanelOpen = false
		v.cpPanelOpen = false
		v.detailsDrawerOpen = true
	}
	v.overlaysRev.Bump()
	v.localRev.Bump()
}

func (v *View) closeDetailsDrawer() {
	if !v.detailsDrawerOpen {
		return
	}
	v.detailsDrawerOpen = false
	v.overlaysRev.Bump()
	v.localRev.Bump()
}

func formatSessionElapsed(createdAt, updatedAt string) string {
	t0, ok0 := parseISO(createdAt)
	if !ok0 {
		return ""
	}
	t1, ok1 := parseISO(updatedAt)
	if !ok1 || t1.Before(t0) {
		t1 = time.Now()
	}
	d := t1.Sub(t0)
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", max(1, int(d.Seconds())))
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟", int(d.Minutes()))
	}
	hrs := int(d.Hours())
	mins := int(d.Minutes()) % 60
	if mins > 0 {
		return fmt.Sprintf("%d 小时 %d 分钟", hrs, mins)
	}
	return fmt.Sprintf("%d 小时", hrs)
}

func (v *View) renderSessionDetailsDrawer(p theme.Palette, snap viewSnapshot, availW, availH float32) {
	if !snap.HasSession {
		return
	}
	panelW := float32(390)
	if availW > 0 && panelW > availW-24 {
		panelW = max(300, availW-24)
	}
	panelH := float32(620)
	if availH > 0 {
		maxH := availH - theme.ChatHeaderHeight - 28
		if maxH > 260 && maxH < panelH {
			panelH = maxH
		}
	}

	sess := snap.Session
	ag := snap.Agent
	statusLbl := "空闲"
	statusBg, statusFg := p.EmeraldSoft, p.Emerald
	switch sess.Status {
	case "running":
		statusLbl = "运行中"
		statusBg, statusFg = p.BlueSoft, p.Blue
	case "waiting_approval":
		statusLbl = "等待审批"
		statusBg, statusFg = p.AmberSoft, p.Amber
	case "error":
		statusLbl = "异常"
		statusBg, statusFg = p.RedSoft, p.Red
	}

	envLabel := workspaceEnvBadge(sess, ag)
	connID := strings.TrimSpace(sess.ConnectionID)
	if connID == "" {
		connID = strings.TrimSpace(ag.ConnectionID)
	}
	if connID == "" {
		connID = "local"
	}

	modelLabel := strings.TrimSpace(snap.Composer.SelectedModel)
	if modelLabel == "" {
		modelLabel = strings.TrimSpace(sess.SelectedModel)
	}
	if modelLabel == "" {
		modelLabel = "默认模型"
	}
	providerLabel := strings.TrimSpace(snap.Composer.SelectedProvider)
	if providerLabel == "" {
		providerLabel = strings.TrimSpace(sess.SelectedModelProvider)
	}
	effortLabel := state.EffortLabel(v.effectiveEffort(snap))
	branchLabel := effectiveActualGitBranch(&snap)

	usedTokens := snap.Usage.LastInputTokens
	if usedTokens == 0 {
		usedTokens = snap.Usage.TotalTokens
	}
	tokenSummary := "暂未上报"
	if snap.Usage.ContextWindow > 0 {
		pct := snap.Usage.UsedPercentage
		if pct == 0 {
			pct = float64(usedTokens) * 100 / float64(snap.Usage.ContextWindow)
		}
		tokenSummary = fmt.Sprintf("%s / %s (%.0f%%)", formatTokens(usedTokens), formatTokens(snap.Usage.ContextWindow), pct)
	} else if usedTokens > 0 {
		tokenSummary = formatTokens(usedTokens) + " tokens"
	}
	if snap.Usage.Speed != nil && *snap.Usage.Speed > 0 {
		tokenSummary += fmt.Sprintf(" · %.1f tok/s", *snap.Usage.Speed)
	}

	elapsed := formatSessionElapsed(sess.CreatedAt, sess.UpdatedAt)
	failedCmds := make([]api.Command, 0, 3)
	for i := len(snap.AllCommands) - 1; i >= 0 && len(failedCmds) < 3; i-- {
		if snap.AllCommands[i].State == "failed" {
			failedCmds = append(failedCmds, snap.AllCommands[i])
		}
	}

	panel := ui.Column().Key("session-details-drawer").
		Style(
			style.Position(style.Absolute),
			style.Top(theme.ChatHeaderHeight+8),
			style.Right(14),
			style.Width(panelW),
			style.MaxHeight(panelH),
			style.Radius(14),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
			style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 36, Spread: -6, Color: style.RGBA(0, 0, 0, 0.28)}),
			style.Overflow(style.Clip),
		).
		Role(ui.RoleDialog).
		Label("会话详情")

	panel.Children(func() {
		// Header
		ui.Row().
			Style(style.Width(style.Percent(100)), style.Padding(11, 14), style.Gap(8), style.Align(style.Center), style.Background(p.CardActive), style.BorderColor(p.Border), style.BorderWidth(0, 0, 1, 0), style.NoShrink(true)).
			Children(func() {
				svgIcon("info", 15, p.Blue)
				ui.Text("会话详情").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink))
				ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(p.WellBg)).Children(func() {
					ui.Text("INSPECTOR").Style(style.Font("monospace"), style.FontSize(9.5), style.FontWeight(700), style.TextColor(p.Subtle), style.SingleLine(true))
				})
				ui.Spacer()
				copyAllBtn := ui.Row().Key("details-copy-all").
					Style(style.Height(24), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
					Tooltip("复制全部会话诊断信息").
					Label("复制详情")
				copyAllBtn.Children(func() {
					svgIcon("copy", 11.5, p.Muted)
					ui.Text("复制").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
				})
				copyAllBtn.OnClick(func() {
					var sb strings.Builder
					fmt.Fprintf(&sb, "会话标题: %s\n会话 ID: %s\nAgent: %s (%s)\n环境: %s (%s)\n工作区: %s\n模型: %s\nGit 分支: %s\nToken 统计: %s\n消息数: %d",
						sess.Title, sess.ID, agentDisplayName(sess, ag), ag.Kind, envLabel, connID, sess.Workspace, modelLabel, branchLabel, tokenSummary, len(snap.Messages))
					_ = writeClipboardText(sb.String())
					v.store.PushToast("已复制会话详情", state.ToastSuccess, 2200*time.Millisecond)
				})

				closeBtn := ui.Box().Key("details-close-btn").
					Style(style.Width(26), style.Height(26), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
					Label("关闭会话详情")
				closeBtn.Children(func() { svgIcon("x", 13.5, p.Muted) })
				closeBtn.OnClick(v.closeDetailsDrawer)
			})

		// Scrollable Inspector Body
		ui.ScrollView().Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12, 14), style.Gap(11)).Children(func() {
				// Hero section
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(7), style.Radius(10), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
						title := strings.TrimSpace(sess.Title)
						if title == "" {
							title = "未命名会话"
						}
						ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
						ui.Box().Style(style.Padding(2, 8), style.Radius(99), style.Background(statusBg), style.NoShrink(true)).Children(func() {
							ui.Text(statusLbl).Style(style.FontSize(10.5), style.FontWeight(700), style.TextColor(statusFg), style.SingleLine(true))
						})
					})

					// Parent / handoff source link chip
					srcParentSID := strings.TrimSpace(sess.ParentSessionID)
					srcParentAID := strings.TrimSpace(sess.ParentAgentID)
					if srcParentSID == "" {
						srcParentSID = strings.TrimSpace(sess.HandoffFromSessionID)
						srcParentAID = strings.TrimSpace(sess.HandoffFromAgentID)
					}
					if srcParentSID != "" {
						if srcParentAID == "" {
							srcParentAID = sess.AgentID
						}
						parentKey := api.ScopeKey(srcParentAID, srcParentSID)
						parentTitle := srcParentSID
						if ps, ok := snap.AllSessions[parentKey]; ok && strings.TrimSpace(ps.Title) != "" {
							parentTitle = ps.Title
						}
						parentChip := ui.Row().Key("details-parent-link").
							Style(style.Height(24), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(6), style.Background(p.VioletSoft), style.Cursor(style.CursorPointer)).
							Label("跳转到源会话")
						parentChip.Children(func() {
							svgIcon("handoff", 11.5, p.Violet)
							ui.Text("来源会话："+parentTitle).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Violet), style.SingleLine(true), style.Ellipsis("…"))
						})
						parentChip.OnClick(func() {
							v.closeDetailsDrawer()
							v.selectSession(srcParentAID, srcParentSID)
						})
					}

					// Quick actions row
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
						quickBtn := func(key, ic, label string, onClick func()) {
							b := ui.Row().Key(key).
								Style(style.Height(25), style.Padding(0, 9), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
								Label(label)
							b.Children(func() {
								svgIcon(ic, 12, p.Muted)
								ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
							})
							b.OnClick(onClick)
						}
						quickBtn("det-open-term", "terminal", "终端", func() {
							v.closeDetailsDrawer()
							v.openSidecar(state.SidecarTerminal)
						})
						if sess.Workspace != "" {
							quickBtn("det-open-files", "folder", "文件树", func() {
								v.closeDetailsDrawer()
								v.openSidecar(state.SidecarFiles)
							})
							quickBtn("det-copy-ws", "copy", "复制工作区", func() {
								_ = writeClipboardText(sess.Workspace)
								v.store.PushToast("已复制工作区路径", state.ToastSuccess, 2*time.Second)
							})
						}
					})
				})

				// Structured key-value metadata table with copy buttons
				metaRow := func(key, label, value, copyVal string) {
					if strings.TrimSpace(value) == "" {
						return
					}
					ui.Row().Key("det-row-"+key).
						Style(style.Width(style.Percent(100)), style.Padding(5, 8), style.Gap(8), style.Align(style.Center), style.Radius(7), style.Background(p.WellBg)).
						Children(func() {
							ui.Text(label).Style(style.Width(72), style.FontSize(11), style.FontWeight(650), style.TextColor(p.Subtle), style.SingleLine(true), style.NoShrink(true))
							ui.Text(value).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if copyVal != "" {
								cb := ui.Box().Key("det-copy-"+key).
									Style(style.Width(22), style.Height(22), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
									Tooltip("复制 " + label).
									Label("复制" + label)
								cb.Children(func() { svgIcon("copy", 11, p.Muted) })
								cb.OnClick(func() {
									_ = writeClipboardText(copyVal)
									v.store.PushToast("已复制"+label, state.ToastSuccess, 2*time.Second)
								})
							}
						})
				}

				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					metaRow("id", "会话 ID", sess.ID, sess.ID)
					if sess.SourceSessionID != "" && sess.SourceSessionID != sess.ID {
						metaRow("src-id", "原生 ID", sess.SourceSessionID, sess.SourceSessionID)
					}
					metaRow("ws", "工作区", sess.Workspace, sess.Workspace)
					metaRow("env", "运行环境", fmt.Sprintf("%s (%s)", envLabel, connID), connID)
					engineVal := agentDisplayName(sess, ag)
					if ag.Kind != "" && !containsFoldASCII(engineVal, ag.Kind) {
						engineVal += " · " + ag.Kind
					}
					metaRow("engine", "引擎", engineVal, ag.ID)
					fullModel := modelLabel
					if providerLabel != "" && !containsFoldASCII(modelLabel, providerLabel) {
						fullModel = providerLabel + " / " + modelLabel
					}
					if effortLabel != "" {
						fullModel += " (" + effortLabel + ")"
					}
					metaRow("model", "模型", fullModel, modelLabel)
					if branchLabel != "" {
						gitVal := branchLabel
						if snap.GitStatus.ChangedFiles > 0 {
							gitVal += fmt.Sprintf(" · %d 文件 (+%d -%d)", snap.GitStatus.ChangedFiles, snap.GitStatus.Insertions, snap.GitStatus.Deletions)
						}
						metaRow("git", "Git 分支", gitVal, branchLabel)
					}
					metaRow("tokens", "Token 统计", tokenSummary, tokenSummary)
					timeStat := fmt.Sprintf("%d 条消息", len(snap.Messages))
					if elapsed != "" {
						timeStat += " · 历时 " + elapsed
					}
					metaRow("time", "耗时与规模", timeStat, "")
				})

				// Pending approvals alert inside drawer
				if len(snap.Approvals) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(9, 10), style.Gap(6), style.Radius(9), style.Background(p.AmberSoft), style.BorderWidth(1), style.BorderColor(p.Amber.Alpha(0.55))).Children(func() {
						ui.Textf("待处理审批 (%d)", len(snap.Approvals)).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(p.Amber))
						for _, ap := range snap.Approvals {
							ap := ap
							ui.Row().Key("det-ap-"+ap.ID).Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(ap.Title).Style(style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if agentHasCapability(ag, "approvals") {
									okBtn := ui.Row().Style(style.Height(22), style.Padding(0, 8), style.Align(style.Center), style.Radius(5), style.Background(p.Emerald), style.Cursor(style.CursorPointer)).Label("允许 " + ap.Title)
									okBtn.Children(func() { ui.Text("允许").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(p.SubmitInk)) })
									okBtn.OnClick(func() { v.handleApprovalDecision(&snap, ap, true) })
								}
							})
						}
					})
				}

				// Recent failed commands
				if len(failedCmds) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
						ui.Text("最近失败指令").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(p.Red))
						for _, fc := range failedCmds {
							ui.Column().Key("det-fc-"+fc.ID).Style(style.Width(style.Percent(100)), style.Padding(7, 9), style.Gap(2), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.4))).Children(func() {
								ui.Text(friendlyCommandError(fc.Error)).Style(style.FontSize(11.5), style.TextColor(p.Red))
							})
						}
					})
				}

				// Footer connection readout
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(4, 0, 0, 0), style.Align(style.Center), style.Gap(6)).Children(func() {
					dotCol := p.Amber
					connTxt := "RECONNECTING"
					if snap.Connected {
						dotCol = p.Emerald
						connTxt = "SYNCED"
					}
					theme.StatusDot(dotCol, 6)
					ui.Text(connTxt).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(p.Subtle))
					ui.Spacer()
					ui.Text("ASTRORDER INSPECTOR").Style(style.Font("monospace"), style.FontSize(10), style.TextColor(p.Subtle))
				})
			})
		})
	})
}

// --- 2. Enhanced Handoff Summary Card (lazy GetSessionHandoffContext) ---

func handoffModeLabel(mode string) string {
	switch strings.TrimSpace(mode) {
	case "native_summary":
		return "源 Agent 原生交接摘要"
	case "transcript_excerpt":
		return "源会话历史摘录"
	default:
		return "交接上下文"
	}
}

func (v *View) ensureSessionHandoffContextAsync(sess api.Session, force bool) {
	if v == nil || v.client == nil || sess.ID == "" || sess.AgentID == "" {
		return
	}
	key := sess.Key()
	v.handoffMu.Lock()
	if v.handoffLoading == nil {
		v.handoffLoading = make(map[string]bool)
	}
	if v.handoffFetched == nil {
		v.handoffFetched = make(map[string]bool)
	}
	if v.handoffLoading[key] || (!force && v.handoffFetched[key]) {
		v.handoffMu.Unlock()
		return
	}
	v.handoffLoading[key] = true
	v.handoffFetched[key] = true
	delete(v.handoffErr, key)
	v.handoffMu.Unlock()
	v.streamRev.Notify()

	go func(s api.Session, sKey string) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		hc, err := v.client.GetSessionHandoffContext(ctx, s.ID, s.AgentID)
		v.handoffMu.Lock()
		v.handoffLoading[sKey] = false
		if err != nil {
			if v.handoffErr == nil {
				v.handoffErr = make(map[string]string)
			}
			v.handoffErr[sKey] = err.Error()
		} else {
			if v.handoffBySession == nil {
				v.handoffBySession = make(map[string]api.SessionHandoffContext)
			}
			v.handoffBySession[sKey] = hc
			delete(v.handoffErr, sKey)
		}
		v.handoffMu.Unlock()
		v.streamRev.Notify()
	}(sess, key)
}

func countHandoffUserTurns(msgs []api.Message) int {
	userTurns := 0
	for _, m := range msgs {
		if m.Role == "user" && (m.Kind == "" || m.Kind == "message") {
			userTurns++
			if userTurns >= 2 {
				return userTurns
			}
		}
	}
	return userTurns
}

func sessionHasHandoffProvenance(sess api.Session) bool {
	return sess.HasHandoffContext ||
		strings.TrimSpace(sess.HandoffContext) != "" ||
		strings.TrimSpace(sess.HandoffFromSessionID) != "" ||
		strings.TrimSpace(sess.ParentSessionID) != ""
}

// shouldPrefetchHandoffContext mirrors HandoffSummaryCard.tsx's first-task gate so
// long-lived handed-off sessions do not needlessly fetch or render stale handoff banners.
func shouldPrefetchHandoffContext(snap *viewSnapshot) bool {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return false
	}
	if !sessionHasHandoffProvenance(snap.Session) {
		return false
	}
	if strings.TrimSpace(snap.NextCursor) != "" {
		return false
	}
	if countHandoffUserTurns(snap.Messages) >= 2 {
		return false
	}
	return true
}

// shouldShowTopHandoffBanner mirrors frontend/src/features/chat/HandoffSummaryCard.tsx 1:1:
// only show the handoff summary card right after handoff (before the 1st message or during
// the 1st user task); hide it permanently once a 2nd user turn or older history page exists.
func shouldShowTopHandoffBanner(snap *viewSnapshot, hc api.SessionHandoffContext, hasHC, loading bool, errText string) bool {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return false
	}
	hasProvenance := sessionHasHandoffProvenance(snap.Session)
	if !hasProvenance && !(hasHC && hc.Available) {
		return false
	}
	if hasHC && !hc.Available && errText == "" && !loading {
		return false
	}
	if snap.MessagesLoading || strings.TrimSpace(snap.NextCursor) != "" {
		return false
	}
	userTurns := countHandoffUserTurns(snap.Messages)
	if userTurns >= 2 {
		return false
	}
	consumed := snap.Session.HandoffContextConsumed || (hasHC && hc.Consumed)
	if !consumed {
		return true
	}
	return len(snap.Messages) > 0
}

func (v *View) renderTopHandoffSummaryBanner(p theme.Palette, snap *viewSnapshot) {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return
	}
	key := snap.SessionKey
	v.handoffMu.RLock()
	hc, hasHC := v.handoffBySession[key]
	loading := v.handoffLoading[key]
	errText := v.handoffErr[key]
	open := v.handoffCardOpen[key]
	v.handoffMu.RUnlock()

	if !shouldShowTopHandoffBanner(snap, hc, hasHC, loading, errText) {
		return
	}

	sourceLabel := ""
	if hc.SourceAgentKind != "" {
		sourceLabel = cleanAuthorKindLabel(hc.SourceAgentKind)
	} else if hc.SourceAgentName != "" {
		sourceLabel = hc.SourceAgentName
	} else {
		srcAID := strings.TrimSpace(snap.Session.HandoffFromAgentID)
		if srcAID == "" {
			srcAID = strings.TrimSpace(snap.Session.ParentAgentID)
		}
		if srcAID != "" {
			if pag, ok := snap.Agents[srcAID]; ok {
				sourceLabel = agentShortName(snap.Session, pag)
			}
		}
	}

	statusText := "待随首条消息注入"
	statusBg, statusFg := p.AmberSoft, p.Amber
	if snap.Session.HandoffContextConsumed || hc.Consumed {
		statusText = "已注入上下文"
		statusBg, statusFg = p.EmeraldSoft, p.Emerald
	}

	sess := snap.Session
	ui.Column().Key("session-handoff-banner-"+key).
		Style(style.Width(style.Percent(100)), style.Radius(11), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Overflow(style.Clip)).
		Children(func() {
			hdr := ui.Row().Key("handoff-banner-toggle-"+key).
				Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Gap(7), style.Align(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
				Label("展开或收起交接摘要")
			hdr.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(chev, 13, p.Muted)
				svgIcon("handoff", 14, p.Violet)
				ui.Text("交接摘要").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				if sourceLabel != "" {
					ui.Text("来自 "+sourceLabel).Style(style.FontSize(11.5), style.TextColor(p.Muted), style.SingleLine(true))
				}
				ui.Box().Style(style.Padding(1, 7), style.Radius(99), style.Background(statusBg), style.NoShrink(true)).Children(func() {
					ui.Text(statusText).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(statusFg), style.SingleLine(true))
				})
				ui.Spacer()
				if strings.TrimSpace(hc.Summary) != "" {
					cpBtn := ui.Row().Key("handoff-banner-copy-"+key).
						Style(style.Padding(2, 7), style.Gap(4), style.Radius(6), style.Align(style.Center), style.Hover(style.Background(p.WellBg)), style.Cursor(style.CursorPointer)).
						Label("复制交接摘要")
					cpBtn.Children(func() {
						svgIcon("copy", 11.5, p.Muted)
						ui.Text("复制摘要").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
					})
					cpBtn.OnClick(func() {
						_ = writeClipboardText(hc.Summary)
						v.store.PushToast("已复制交接摘要", state.ToastSuccess, 2*time.Second)
					})
				}
			})
			hdr.OnClick(func() {
				v.handoffMu.Lock()
				if v.handoffCardOpen == nil {
					v.handoffCardOpen = make(map[string]bool)
				}
				nextOpen := !v.handoffCardOpen[key]
				v.handoffCardOpen[key] = nextOpen
				v.handoffMu.Unlock()
				if nextOpen {
					v.ensureSessionHandoffContextAsync(sess, false)
				}
				v.streamRev.Bump()
			})

			if open {
				ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 14), style.Gap(8), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
					switch {
					case loading && !hasHC:
						ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
							theme.LiveSpinner(p, 13)
							ui.Text("正在拉取交接摘要…").Style(style.FontSize(12), style.TextColor(p.Muted))
						})
					case errText != "":
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							ui.Text("读取交接摘要失败："+errText).Style(style.FontSize(12), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
							rBtn := ui.Row().Key("handoff-banner-retry-"+key).
								Style(style.Height(24), style.Padding(0, 8), style.Align(style.Center), style.Radius(6), style.Background(p.WellBg), style.Cursor(style.CursorPointer)).
								Label("重试加载交接摘要")
							rBtn.Children(func() { ui.Text("重试").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink)) })
							rBtn.OnClick(func() { v.ensureSessionHandoffContextAsync(sess, true) })
						})
					case hasHC && hc.Available && strings.TrimSpace(hc.Summary) != "":
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Text(handoffModeLabel(hc.Mode)).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Subtle))
							srcSID := hc.SourceSessionID
							if srcSID == "" {
								srcSID = sess.ParentSessionID
							}
							srcAID := hc.SourceAgentID
							if srcAID == "" {
								srcAID = sess.ParentAgentID
							}
							if srcSID != "" {
								srcTitle := hc.SourceSessionTitle
								if srcTitle == "" {
									if ps, ok := snap.AllSessions[api.ScopeKey(srcAID, srcSID)]; ok && ps.Title != "" {
										srcTitle = ps.Title
									} else {
										srcTitle = srcSID
									}
								}
								jumpBtn := ui.Row().Key("handoff-jump-source-"+key).
									Style(style.Padding(1, 7), style.Radius(5), style.Background(p.VioletSoft), style.Cursor(style.CursorPointer)).
									Label("前往原会话")
								jumpBtn.Children(func() {
									ui.Text("原会话："+srcTitle).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Violet), style.SingleLine(true), style.Ellipsis("…"))
								})
								jumpBtn.OnClick(func() {
									if srcAID == "" {
										srcAID = sess.AgentID
									}
									v.selectSession(srcAID, srcSID)
								})
							}
						})
						markdown.View(hc.Summary, &v.mdOpts)
					default:
						ui.Text("当前会话没有可展示的交接摘要内容。").Style(style.FontSize(12), style.TextColor(p.Muted))
					}
				})
			}
		})
}

// --- 3. Compact SessionRuntimeBar (Background Processes / Todos / Subagents / Queued) ---

func taskStatusLabelZH(status string) string {
	switch strings.TrimSpace(status) {
	case "pending":
		return "等待中"
	case "running":
		return "运行中"
	case "waiting_approval":
		return "待审批"
	case "completed":
		return "已完成"
	case "failed":
		return "失败"
	case "cancelled":
		return "已取消"
	default:
		return "进行中"
	}
}

func (v *View) renderSessionRuntimeBar(p theme.Palette, snap *viewSnapshot) {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return
	}
	var bgTasks, todos, subagents []api.Task
	for _, t := range snap.Tasks {
		switch t.Kind {
		case "background":
			if t.Status == "running" || t.Status == "pending" || t.Status == "waiting_approval" {
				bgTasks = append(bgTasks, t)
			}
		case "todo":
			if t.Status != "cancelled" && !isGoalTask(t) {
				todos = append(todos, t)
			}
		case "subagent":
			subagents = append(subagents, t)
		}
	}
	queuedCnt := 0
	for _, cmd := range snap.Commands {
		if cmd.State == "queued" {
			queuedCnt++
		}
	}
	totalDetails := len(bgTasks) + len(todos) + len(subagents)
	if totalDetails == 0 && queuedCnt == 0 {
		return
	}

	completedTodos := 0
	for _, t := range todos {
		if t.Status == "completed" {
			completedTodos++
		}
	}
	activeSubagents := 0
	for _, t := range subagents {
		if t.Status == "running" || t.Status == "pending" || t.Status == "waiting_approval" {
			activeSubagents++
		}
	}

	expanded := v.runtimeExpanded
	openTaskID := v.runtimeOpenTaskID

	ui.Column().Key("session-runtime-bar").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(7, 11),
			style.Gap(7),
			style.Radius(10),
			style.Background(p.CardBg),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
		).
		Label("后台运行状态栏").
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
				statPill := func(key, ic string, accent style.Color, label, val string, onClick func()) {
					pill := ui.Row().Key(key).
						Style(style.Height(24), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(p.WellBg), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Label(label + " " + val)
					pill.Children(func() {
						svgIcon(ic, 12, accent)
						ui.Text(label).Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
						ui.Text(val).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(p.Ink), style.SingleLine(true))
					})
					if onClick != nil {
						pill.OnClick(onClick)
					}
				}

				if len(bgTasks) > 0 {
					statPill("rt-bg-pill", "terminal", p.Emerald, "后台进程", fmt.Sprintf("%d 运行中", len(bgTasks)), func() {
						v.runtimeExpanded = !v.runtimeExpanded
						if v.runtimeExpanded && len(bgTasks) == 1 {
							v.runtimeOpenTaskID = bgTasks[0].ID
						}
						v.streamRev.Bump()
					})
				}
				if len(todos) > 0 {
					statPill("rt-todo-pill", "tasks", p.Blue, "待办", fmt.Sprintf("%d / %d", completedTodos, len(todos)), func() {
						v.runtimeExpanded = true
						v.streamRev.Bump()
					})
				}
				if len(subagents) > 0 {
					statPill("rt-sub-pill", "orbit", p.Orange, "子代理", fmt.Sprintf("%d 活动 / %d", activeSubagents, len(subagents)), func() {
						v.runtimeExpanded = true
						v.streamRev.Bump()
					})
				}
				if queuedCnt > 0 {
					ui.Box().Style(style.Padding(2, 8), style.Radius(99), style.Background(p.AmberSoft), style.NoShrink(true)).Children(func() {
						ui.Textf("%d 条排队", queuedCnt).Style(style.FontSize(10.5), style.FontWeight(700), style.TextColor(p.Amber), style.SingleLine(true))
					})
				}

				ui.Spacer()
				if totalDetails > 0 {
					togLbl := "展开运行详情"
					chev := "chevron-down"
					if expanded {
						togLbl = "收起运行详情"
						chev = "chevron-up"
					}
					togBtn := ui.Row().Key("rt-expand-toggle").
						Style(style.Height(24), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Label(togLbl)
					togBtn.Children(func() {
						ui.Text(togLbl).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Muted), style.SingleLine(true))
						svgIcon(chev, 11.5, p.Muted)
					})
					togBtn.OnClick(func() {
						v.runtimeExpanded = !v.runtimeExpanded
						v.streamRev.Bump()
					})
				}
			})

			if expanded && totalDetails > 0 {
				ui.Column().Key("rt-details-body").
					Style(style.Width(style.Percent(100)), style.Padding(6, 0, 0, 0), style.Gap(5), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						// Background processes + expandable terminal logs
						for _, t := range bgTasks {
							t := t
							isOpen := openTaskID == t.ID
							title := strings.TrimSpace(t.Title)
							if title == "" {
								title = strings.TrimSpace(t.Command)
							}
							if title == "" {
								title = t.ID
							}
							ui.Column().Key("rt-bg-item-"+t.ID).Style(style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
								row := ui.Row().
									Style(style.Width(style.Percent(100)), style.Padding(5, 8), style.Gap(7), style.Align(style.Center), style.Radius(7), style.Background(p.WellBg), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
									Label("后台任务 " + title)
								row.Children(func() {
									ch := "chevron-right"
									if isOpen {
										ch = "chevron-down"
									}
									svgIcon(ch, 11.5, p.Muted)
									svgIcon("terminal", 12.5, p.Emerald)
									ui.Text(title).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(p.EmeraldSoft), style.NoShrink(true)).Children(func() {
										ui.Text(taskStatusLabelZH(t.Status)).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(p.Emerald), style.SingleLine(true))
									})
								})
								row.OnClick(func() {
									if v.runtimeOpenTaskID == t.ID {
										v.runtimeOpenTaskID = ""
									} else {
										v.runtimeOpenTaskID = t.ID
									}
									v.streamRev.Bump()
								})

								if isOpen {
									var logLines []string
									if strings.TrimSpace(t.Command) != "" {
										logLines = append(logLines, "$ "+strings.TrimSpace(t.Command))
									}
									for _, lg := range t.Logs {
										if strings.TrimSpace(lg.Text) != "" {
											logLines = append(logLines, lg.Text)
										}
									}
									if len(logLines) == 0 {
										logLines = []string{"（暂无标准输出日志，进程持续运行中…）"}
									}
									ui.Box().Style(style.Width(style.Percent(100)), style.Padding(7, 9), style.Radius(7), style.Background(p.CodeBg), style.BorderWidth(1), style.BorderColor(p.CodeBorder)).Children(func() {
										ui.Text(strings.Join(logLines, "\n")).Style(style.Font("monospace"), style.FontSize(11), style.LineHeight(1.45), style.TextColor(p.Muted)).Selectable()
									})
								}
							})
						}

						// Todo list
						for _, t := range todos {
							t := t
							ui.Row().Key("rt-todo-item-"+t.ID).
								Style(style.Width(style.Percent(100)), style.Padding(4, 8), style.Gap(7), style.Align(style.Center), style.Radius(6), style.Background(p.WellBg)).
								Children(func() {
									bBg, bFg := p.BlueSoft, p.Blue
									if t.Status == "completed" {
										bBg, bFg = p.EmeraldSoft, p.Emerald
									} else if t.Status == "failed" {
										bBg, bFg = p.RedSoft, p.Red
									}
									ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(bBg), style.NoShrink(true)).Children(func() {
										ui.Text(taskStatusLabelZH(t.Status)).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(bFg), style.SingleLine(true))
									})
									ui.Text(t.Title).Style(style.FontSize(11.5), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								})
						}

						// Subagent branches
						if len(subagents) > 0 {
							ui.Column().Style(style.Width(style.Percent(100)), style.Gap(3)).Children(func() {
								for _, t := range subagents {
									t := t
									active := t.Status == "running" || t.Status == "pending" || t.Status == "waiting_approval"
									dotCol := p.Subtle
									if t.Status == "failed" {
										dotCol = p.Red
									} else if active {
										dotCol = p.Orange
									} else if t.Status == "completed" {
										dotCol = p.Emerald
									}
									subRow := ui.Row().Key("rt-sub-item-"+t.ID).
										Style(style.Width(style.Percent(100)), style.Padding(4, 8), style.Gap(7), style.Align(style.Center), style.Radius(6), style.Background(p.WellBg), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
										Label("查看子代理 " + t.Title)
									subRow.Children(func() {
										theme.StatusDot(dotCol, 6)
										ui.Text(t.Title).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										ui.Text(taskStatusLabelZH(t.Status)).Style(style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true))
									})
									subRow.OnClick(func() {
										v.changesTab = changesTabSwarm
										v.changesPanelOpen = true
										v.changesRev.Bump()
									})
								}
							})
						}
					})
			}
		})
}
