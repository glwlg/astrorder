package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// --- [CHAT-P1-17] Capabilities, Readonly Composer Gate, Archived Banner & Connection Notice ---

// agentHasCapability mirrors ChatComposer.tsx hasCapability(agent, capability):
// when agent metadata is absent or capabilities are empty, "chat" / "attachments" / "stop"
// remain allowed by default so offline/legacy snapshots never spuriously lock out the user;
// when an agent explicitly reports a non-empty Capabilities list, each capability is enforced.
func agentHasCapability(ag api.Agent, capability string) bool {
	if ag.ID == "" && ag.Kind == "" {
		return true
	}
	if len(ag.Capabilities) == 0 {
		return true
	}
	for _, capName := range ag.Capabilities {
		if strings.EqualFold(strings.TrimSpace(capName), capability) {
			return true
		}
	}
	return false
}

func agentSupportsImages(ag api.Agent) bool {
	return state.CanonicalAgentKind(ag.Kind) != "grok"
}

func sessionReadOnlyBlocked(snap *viewSnapshot) bool {
	if snap == nil || !snap.HasSession {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(snap.Session.ControlState), "readonly") ||
		snap.Composer.SessionModelReadOnly
}

func sessionLacksChatCapability(snap *viewSnapshot) bool {
	if snap == nil || !snap.HasSession {
		return false
	}
	if snap.Agent.ID == "" && snap.Agent.Kind == "" {
		return false
	}
	return !agentHasCapability(snap.Agent, "chat")
}

func sessionCanAttachFiles(snap *viewSnapshot) bool {
	if snap == nil || !snap.HasSession {
		return true
	}
	if sessionReadOnlyBlocked(snap) || snap.Session.Archived || sessionLacksChatCapability(snap) {
		return false
	}
	return agentHasCapability(snap.Agent, "attachments")
}

func sessionCanStopTurn(snap *viewSnapshot) bool {
	if snap == nil || !snap.HasSession {
		return true
	}
	return agentHasCapability(snap.Agent, "stop")
}

func isAgentDisconnectedError(errText string) bool {
	return strings.Contains(errText, "主动断联")
}

func isAgentDisconnected(snap *viewSnapshot, diagErr string) bool {
	if snap == nil || !snap.HasSession {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(snap.Agent.Status), "disconnected") {
		return true
	}
	return isAgentDisconnectedError(diagErr)
}

// composerSendBlockReason returns a non-empty user-facing reason when sending must be
// prevented (readonly lock, archived session, agent plugin disabled, disconnected agent,
// or missing chat capability).
func (v *View) composerSendBlockReason(snap *viewSnapshot) string {
	if snap == nil || !snap.HasSession {
		return ""
	}
	if sessionReadOnlyBlocked(snap) {
		return "当前会话已在另一个应用中打开（只读），请先关闭那边的会话或创建聊天分叉"
	}
	if snap.Session.Archived {
		return "当前会话已归档，请先点击「取消归档」后再继续发送"
	}
	if !snap.AgentPluginEnabled && snap.Agent.Kind != "" {
		return agentShortName(snap.Session, snap.Agent) + " 插件已停用，请先在插件管理中重新启用"
	}
	if isAgentDisconnected(snap, v.latestDiagnosticError(snap)) {
		return agentShortName(snap.Session, snap.Agent) + " 未连接，请先点击「连接 Agent」"
	}
	if sessionLacksChatCapability(snap) {
		return "当前 Agent 未声明对话发送能力，会话处于只读查看模式"
	}
	return ""
}

// renderComposerGatesAndNotices renders all P1-17 & P1-22 pre-composer gates/notices:
//  1. Archived Session Banner (with one-click unarchive)
//  2. Agent Connection / Plugin Disabled Notice (SessionConnectionNotice with one-click reconnect)
//  3. Readonly / Capability Lock Gate (SessionComposerGate with retry sync + fork)
//  4. Gateway Error Smart Diagnostic Card (CHAT-P1-22)
func (v *View) renderComposerGatesAndNotices(p theme.Palette, snap *viewSnapshot) {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return
	}
	v.renderArchivedSessionBanner(p, snap)
	v.renderSessionConnectionNotice(p, snap)
	v.renderSessionComposerGate(p, snap)
	v.renderGatewayDiagnosticCard(p, snap)
}

func (v *View) renderArchivedSessionBanner(p theme.Palette, snap *viewSnapshot) {
	if !snap.Session.Archived {
		return
	}
	v.gateMu.Lock()
	busy := v.unarchiveBusy
	errMsg := v.unarchiveError
	v.gateMu.Unlock()

	sess := snap.Session
	ui.Column().Key("chat-archived-banner").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(8, 12),
			style.Gap(6),
			style.Radius(11),
			style.Background(p.CardActive),
			style.BorderWidth(1),
			style.BorderColor(p.BorderStrong),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				svgIcon("archive", 15, p.Amber)
				ui.Text("此会话已归档，后台内存已释放（历史与 Token 统计完整保留）").
					Style(style.FontSize(12), style.FontWeight(550), style.TextColor(p.Muted), style.Grow(1), style.MinWidth(0))

				lbl := "取消归档"
				if busy {
					lbl = "取消归档中…"
				}
				btn := ui.Row().Key("chat-unarchive-btn").
					Style(
						style.Height(26),
						style.Padding(0, 10),
						style.Gap(5),
						style.Align(style.Center),
						style.Radius(7),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Disabled(busy).
					Label("取消归档")
				btn.Children(func() {
					if busy {
						theme.LiveSpinner(p, 11)
					} else {
						svgIcon("refresh", 12, p.Ink)
					}
					ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				if !busy {
					btn.OnClick(func() {
						v.unarchiveSession(sess)
					})
				}
			})
			if errMsg != "" {
				ui.Text(errMsg).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})
}

func (v *View) unarchiveSession(sess api.Session) {
	if sess.ID == "" || sess.AgentID == "" {
		return
	}
	v.gateMu.Lock()
	if v.unarchiveBusy {
		v.gateMu.Unlock()
		return
	}
	v.unarchiveBusy = true
	v.unarchiveError = ""
	v.gateMu.Unlock()
	v.composerRev.Bump()

	if v.client == nil {
		v.store.Update(func(st *state.State) {
			if cur, ok := st.Sessions[sess.Key()]; ok {
				cur.Archived = false
				cur.ArchivedAt = ""
				st.Sessions[sess.Key()] = cur
			}
		})
		v.gateMu.Lock()
		v.unarchiveBusy = false
		v.gateMu.Unlock()
		v.store.PushToast("已取消归档", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
		return
	}

	go func(s api.Session) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		updated, err := v.client.ArchiveSession(ctx, s.ID, s.AgentID, false)
		v.gateMu.Lock()
		v.unarchiveBusy = false
		if err != nil {
			v.unarchiveError = "取消归档失败：" + err.Error()
			v.gateMu.Unlock()
			v.store.PushToast("取消归档失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
			return
		}
		v.unarchiveError = ""
		v.gateMu.Unlock()

		v.store.Update(func(st *state.State) {
			key := s.Key()
			cur := st.Sessions[key]
			if updated.ID != "" {
				if updated.AgentID == "" {
					updated.AgentID = cur.AgentID
				}
				cur = updated
			}
			cur.Archived = false
			cur.ArchivedAt = ""
			st.Sessions[key] = cur
		})
		v.store.PushToast("已取消归档，可继续对话", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
	}(sess)
}

func (v *View) renderSessionConnectionNotice(p theme.Palette, snap *viewSnapshot) {
	ag := snap.Agent
	pluginDisabled := ag.Kind != "" && !snap.AgentPluginEnabled
	diagErr := v.latestDiagnosticError(snap)
	disconnected := isAgentDisconnected(snap, diagErr)

	v.gateMu.Lock()
	connecting := v.reconnectBusy
	failure := v.reconnectError
	v.gateMu.Unlock()

	if pluginDisabled {
		kindLabel := agentShortName(snap.Session, ag)
		ui.Row().Key("session-connection-notice-plugin").
			Style(
				style.Width(style.Percent(100)),
				style.Padding(9, 12),
				style.Gap(10),
				style.Align(style.Center),
				style.Radius(11),
				style.Background(p.AmberSoft),
				style.BorderWidth(1),
				style.BorderColor(p.Amber.Alpha(0.55)),
			).
			Children(func() {
				svgIcon("puzzle", 16, p.Amber)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(kindLabel+" 插件已停用").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink))
					ui.Text("历史会话记录仍可完整只读查看；启用该 Agent 插件后即可继续发送消息。").
						Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
				btn := ui.Row().Key("session-connection-enable-plugin-btn").
					Style(
						style.Height(28),
						style.Padding(0, 11),
						style.Gap(5),
						style.Align(style.Center),
						style.Radius(8),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Label("前往插件管理")
				btn.Children(func() {
					svgIcon("puzzle", 13, p.Ink)
					ui.Text("重新启用").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				btn.OnClick(func() {
					v.store.OpenSettings(state.SettingsTabPlugins)
					v.invalidate()
				})
			})
		return
	}

	if !disconnected && failure == "" {
		return
	}

	kindLabel := agentShortName(snap.Session, ag)
	title := kindLabel + " 未连接"
	subtitle := "连接后即可在这里继续发送消息。"
	if conn := strings.TrimSpace(snap.Session.ConnectionID); conn != "" && conn != "local" && ag.Name != "" {
		subtitle = ag.Name + " · " + subtitle
	}

	bg := p.AmberSoft
	borderCol := p.Amber.Alpha(0.55)
	iconCol := p.Amber
	if failure != "" {
		bg = p.RedSoft
		borderCol = p.Red.Alpha(0.55)
		iconCol = p.Red
	}

	sess := snap.Session
	ui.Column().Key("session-connection-notice").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(9, 12),
			style.Gap(6),
			style.Radius(11),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
				svgIcon("wifi-off", 16, iconCol)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink))
					ui.Text(subtitle).Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
				btnLbl := "连接 Agent"
				if connecting {
					btnLbl = "连接中…"
				}
				connBtn := ui.Row().Key("session-reconnect-agent-btn").
					Style(
						style.Height(28),
						style.Padding(0, 11),
						style.Gap(5),
						style.Align(style.Center),
						style.Radius(8),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.BorderStrong),
						style.Hover(style.Background(p.CardHover)),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					).
					Disabled(connecting).
					Label("连接 Agent")
				connBtn.Children(func() {
					if connecting {
						theme.LiveSpinner(p, 11)
					} else {
						svgIcon("wifi", 13, p.Emerald)
					}
					ui.Text(btnLbl).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
				})
				if !connecting {
					connBtn.OnClick(func() {
						v.reconnectSessionAgent(sess, ag)
					})
				}
			})
			if failure != "" {
				ui.Text(failure).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})
}

func (v *View) reconnectSessionAgent(sess api.Session, ag api.Agent) {
	v.gateMu.Lock()
	if v.reconnectBusy {
		v.gateMu.Unlock()
		return
	}
	v.reconnectBusy = true
	v.reconnectError = ""
	v.gateMu.Unlock()
	v.composerRev.Bump()

	if v.client == nil {
		v.gateMu.Lock()
		v.reconnectBusy = false
		v.reconnectError = "离线模式下无法重连 Agent"
		v.gateMu.Unlock()
		v.composerRev.Bump()
		return
	}

	envID := strings.TrimSpace(sess.ConnectionID)
	if envID == "" {
		envID = strings.TrimSpace(ag.ConnectionID)
	}
	if envID == "" {
		envID = "local"
	}
	kind := state.CanonicalAgentKind(ag.Kind)
	if kind == "" {
		kind = strings.TrimSpace(ag.Kind)
	}
	if kind == "" {
		kind = strings.TrimSpace(sess.AgentID)
	}

	go func(s api.Session, agent api.Agent, env, k string) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := v.client.EnvironmentAgentAction(ctx, env, k, "connect", false); err != nil {
			v.gateMu.Lock()
			v.reconnectBusy = false
			v.reconnectError = "连接失败：" + err.Error()
			v.gateMu.Unlock()
			v.store.PushToast("连接 Agent 失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
			return
		}
		// Refresh bootstrap so agent status & capabilities converge cleanly.
		if bs, err := v.client.Bootstrap(ctx); err == nil {
			v.store.ApplyBootstrap(bs)
		} else {
			v.store.Update(func(st *state.State) {
				if cur, ok := st.Agents[agent.ID]; ok {
					cur.Status = "connected"
					st.Agents[agent.ID] = cur
				}
			})
		}
		v.gateMu.Lock()
		v.reconnectBusy = false
		v.reconnectError = ""
		v.gateMu.Unlock()
		v.clearDiagnosticError(s.Key())
		v.store.PushToast("已重新连接 "+agentShortName(s, agent), state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
	}(sess, ag, envID, kind)
}

func (v *View) renderSessionComposerGate(p theme.Palette, snap *viewSnapshot) {
	readOnly := sessionReadOnlyBlocked(snap)
	noChatCap := !readOnly && sessionLacksChatCapability(snap)
	if !readOnly && !noChatCap {
		return
	}

	v.gateMu.Lock()
	retrying := v.gateRetrying
	errMsg := v.gateError
	v.gateMu.Unlock()

	title := "已在另一个应用中打开（只读锁定）"
	body := "请先在那边关闭会话后重试同步，或直接从当前会话创建聊天分叉继续对话。"
	if detail := strings.TrimSpace(snap.Composer.ModelReadOnlyDetail); detail != "" && readOnly {
		body = detail
	}
	if noChatCap {
		title = "当前会话仅支持只读查看"
		body = "该 Agent 未报告对话发送能力（chat），输入框已锁定；如需继续编辑可切换其它可用会话。"
	}

	snapCopy := *snap
	ui.Column().Key("session-composer-gate").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(10, 12),
			style.Gap(7),
			style.Radius(11),
			style.Background(p.AmberSoft),
			style.BorderWidth(1),
			style.BorderColor(p.Amber.Alpha(0.6)),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
				svgIcon("lock", 16, p.Amber)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink))
					ui.Text(body).Style(style.FontSize(11.5), style.TextColor(p.Muted))
				})
				if readOnly {
					ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						retryLbl := "重试同步"
						if retrying {
							retryLbl = "同步中…"
						}
						retryBtn := ui.Row().Key("session-gate-retry-btn").
							Style(
								style.Height(28),
								style.Padding(0, 10),
								style.Gap(5),
								style.Align(style.Center),
								style.Radius(8),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.BorderStrong),
								style.Hover(style.Background(p.CardHover)),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							).
							Disabled(retrying).
							Label("重试同步")
						retryBtn.Children(func() {
							if retrying {
								theme.LiveSpinner(p, 11)
							} else {
								svgIcon("refresh", 12.5, p.Ink)
							}
							ui.Text(retryLbl).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						})
						if !retrying {
							retryBtn.OnClick(func() {
								v.retryReadOnlySync(snapCopy)
							})
						}

						forkBtn := ui.Row().Key("session-gate-fork-btn").
							Style(
								style.Height(28),
								style.Padding(0, 10),
								style.Gap(5),
								style.Align(style.Center),
								style.Radius(8),
								style.Background(p.Orange),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							).
							Disabled(retrying).
							Label("创建聊天分叉")
						forkBtn.Children(func() {
							svgIcon("git-branch", 12.5, p.SubmitInk)
							ui.Text("创建聊天分叉").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
						})
						if !retrying {
							forkBtn.OnClick(func() {
								var targetMsg api.Message
								for i := len(snapCopy.Messages) - 1; i >= 0; i-- {
									if snapCopy.Messages[i].Role == "assistant" {
										targetMsg = snapCopy.Messages[i]
										break
									}
								}
								v.openForkModal(snapCopy, targetMsg)
							})
						}
					})
				}
			})
			if errMsg != "" {
				ui.Text(errMsg).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})
}

func (v *View) retryReadOnlySync(snap viewSnapshot) {
	if !snap.HasSession {
		return
	}
	v.gateMu.Lock()
	if v.gateRetrying {
		v.gateMu.Unlock()
		return
	}
	v.gateRetrying = true
	v.gateError = ""
	v.gateMu.Unlock()
	v.composerRev.Bump()

	if v.client == nil {
		v.gateMu.Lock()
		v.gateRetrying = false
		v.gateError = "离线模式下无法同步会话状态"
		v.gateMu.Unlock()
		v.composerRev.Bump()
		return
	}

	go func(s api.Session) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		synced, err := v.client.SyncSession(ctx, s.ID, s.AgentID)
		if err != nil {
			v.gateMu.Lock()
			v.gateRetrying = false
			v.gateError = "重试失败：" + err.Error()
			v.gateMu.Unlock()
			v.composerRev.Notify()
			return
		}
		binding, bindErr := v.client.GetSessionModel(ctx, s.ID, s.AgentID)
		if bs, bsErr := v.client.Bootstrap(ctx); bsErr == nil {
			v.store.ApplyBootstrap(bs)
		}
		v.store.Update(func(st *state.State) {
			key := s.Key()
			if synced.ID != "" {
				st.Sessions[key] = synced
			}
			if st.ActiveSessionKey == key && bindErr == nil {
				st.Composer.SessionModelReadOnly = binding.ReadOnly
				st.Composer.ModelReadOnly = binding.ModelReadOnly
				st.Composer.ReasoningReadOnly = binding.ReasoningReadOnly
				st.Composer.ModelReadOnlyDetail = strings.TrimSpace(binding.Detail)
			}
		})
		v.gateMu.Lock()
		v.gateRetrying = false
		v.gateError = ""
		v.gateMu.Unlock()
		if !strings.EqualFold(synced.ControlState, "readonly") && (bindErr != nil || !binding.ReadOnly) {
			v.store.PushToast("会话已恢复可写状态", state.ToastSuccess, 2500*time.Millisecond)
		} else {
			v.store.PushToast("会话仍处于只读锁定，可点击「创建聊天分叉」继续", state.ToastInfo, 3000*time.Millisecond)
		}
		v.invalidate()
	}(snap.Session)
}

// --- [CHAT-P1-22] Gateway / Quota / Auth / Context Error Smart Diagnostic Card ---

type gatewayDiagnostic struct {
	Type        string // "quota" | "disconnect" | "auth" | "context" | "generic"
	Title       string
	Description string
	Known       bool
	RawError    string
}

// interpretGatewayError mirrors frontend/src/features/chat/ChatComposer.tsx interpretGatewayError 1:1.
func interpretGatewayError(raw string) *gatewayDiagnostic {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	switch {
	case strings.Contains(lower, "quota") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "429") ||
		strings.Contains(lower, "insufficient_quota") ||
		strings.Contains(lower, "allowance") ||
		strings.Contains(lower, "额度") ||
		strings.Contains(lower, "超出限额"):
		return &gatewayDiagnostic{
			Type:        "quota",
			Title:       "当前模型额度已用完或请求受限",
			Description: "所选模型的调用额度已用完或触发速率限制，建议切换其他可用账号/模型，或精简对话后重试。",
			Known:       true,
			RawError:    trimmed,
		}
	case strings.Contains(lower, "server disconnected without sending a response") ||
		strings.Contains(lower, "remoteprotocolerror") ||
		strings.Contains(lower, "apiconnectionerror") ||
		strings.Contains(lower, "connection error") ||
		strings.Contains(lower, "econnrefused") ||
		strings.Contains(lower, "etimedout") ||
		strings.Contains(lower, "502 bad gateway") ||
		strings.Contains(lower, "503 service unavailable") ||
		strings.Contains(lower, "504 gateway") ||
		strings.Contains(lower, "网关连接"):
		return &gatewayDiagnostic{
			Type:        "disconnect",
			Title:       "网关服务断开或连接超时",
			Description: "上游 LLM 网关断开连接或未返回响应，可能是网络抖动或网关暂时脱机，请检查 AI 供应商与连接配置。",
			Known:       true,
			RawError:    trimmed,
		}
	case strings.Contains(lower, "account is paused") ||
		strings.Contains(lower, "account paused") ||
		strings.Contains(lower, "suspended") ||
		strings.Contains(lower, "deactivated") ||
		strings.Contains(lower, "401") ||
		strings.Contains(lower, "403") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "invalid api key") ||
		strings.Contains(lower, "invalid_api_key") ||
		strings.Contains(lower, "authentication") ||
		strings.Contains(lower, "账号已暂停") ||
		strings.Contains(lower, "凭据失效"):
		return &gatewayDiagnostic{
			Type:        "auth",
			Title:       "网关上游账号已暂停或认证凭据失效",
			Description: "当前模型绑定的上游账号已被暂停、无权限或 API Key 失效，请前往账号配额页切换账号或在模型设置中更新凭据。",
			Known:       true,
			RawError:    trimmed,
		}
	case strings.Contains(lower, "context_length_exceeded") ||
		strings.Contains(lower, "maximum context length") ||
		strings.Contains(lower, "context window") ||
		strings.Contains(lower, "token limit") ||
		strings.Contains(lower, "上下文长度超出"):
		return &gatewayDiagnostic{
			Type:        "context",
			Title:       "上下文超出模型窗口限制",
			Description: "当前会话历史与输入已达到模型上下文上限，建议发送 /compact 压缩上下文或切换至长上下文模型。",
			Known:       true,
			RawError:    trimmed,
		}
	default:
		return &gatewayDiagnostic{
			Type:        "generic",
			Title:       "命令执行异常",
			Description: friendlyCommandError(trimmed),
			Known:       false,
			RawError:    trimmed,
		}
	}
}

func (v *View) recordSendDiagnosticError(sessionKey, errText string) {
	errText = strings.TrimSpace(errText)
	if sessionKey == "" || errText == "" {
		return
	}
	v.diagMu.Lock()
	if v.diagErrorBySession == nil {
		v.diagErrorBySession = make(map[string]string)
	}
	v.diagErrorBySession[sessionKey] = errText
	if v.diagDismissedBySession != nil && v.diagDismissedBySession[sessionKey] != errText {
		delete(v.diagDismissedBySession, sessionKey)
	}
	v.diagMu.Unlock()
	v.composerRev.Notify()
}

func (v *View) clearDiagnosticError(sessionKey string) {
	if sessionKey == "" {
		return
	}
	v.diagMu.Lock()
	delete(v.diagErrorBySession, sessionKey)
	delete(v.diagDismissedBySession, sessionKey)
	v.diagMu.Unlock()
}

func (v *View) latestDiagnosticError(snap *viewSnapshot) string {
	if snap == nil || !snap.HasSession {
		return ""
	}
	v.diagMu.RLock()
	rec := v.diagErrorBySession[snap.SessionKey]
	v.diagMu.RUnlock()
	if rec != "" {
		return rec
	}
	// Fall back to latest failed command or latest assistant message error in this session.
	for i := len(snap.Commands) - 1; i >= 0; i-- {
		if snap.Commands[i].State == "failed" && strings.TrimSpace(snap.Commands[i].Error) != "" {
			return strings.TrimSpace(snap.Commands[i].Error)
		}
	}
	for i := len(snap.Messages) - 1; i >= 0; i-- {
		if snap.Messages[i].Role == "assistant" {
			if strings.TrimSpace(snap.Messages[i].Error) != "" {
				return strings.TrimSpace(snap.Messages[i].Error)
			}
			break
		}
	}
	return ""
}

func (v *View) renderGatewayDiagnosticCard(p theme.Palette, snap *viewSnapshot) {
	raw := v.latestDiagnosticError(snap)
	if raw == "" {
		return
	}
	diag := interpretGatewayError(raw)
	if diag == nil || !diag.Known {
		return
	}
	v.diagMu.RLock()
	dismissed := v.diagDismissedBySession[snap.SessionKey] == raw
	v.diagMu.RUnlock()
	if dismissed {
		return
	}

	accent := p.Red
	bg := p.RedSoft
	icon := "alert-triangle"
	if diag.Type == "quota" || diag.Type == "context" {
		accent = p.Amber
		bg = p.AmberSoft
	} else if diag.Type == "auth" {
		icon = "key"
	} else if diag.Type == "disconnect" {
		icon = "wifi-off"
	}

	sessKey := snap.SessionKey
	ui.Column().Key("gateway-diagnostic-card").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(10, 12),
			style.Gap(7),
			style.Radius(11),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(accent.Alpha(0.55)),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Start), style.Gap(8)).Children(func() {
				svgIcon(icon, 16, accent)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(diag.Title).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(p.Ink))
					ui.Text(diag.Description).Style(style.FontSize(11.5), style.LineHeight(1.45), style.TextColor(p.Muted))
				})
				closeBtn := ui.Box().Key("gateway-diag-dismiss").
					Style(style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
					Label("关闭错误诊断卡")
				closeBtn.Children(func() { svgIcon("x", 12, p.Muted) })
				closeBtn.OnClick(func() {
					v.diagMu.Lock()
					if v.diagDismissedBySession == nil {
						v.diagDismissedBySession = make(map[string]string)
					}
					v.diagDismissedBySession[sessKey] = raw
					v.diagMu.Unlock()
					v.composerRev.Bump()
				})
			})

			ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6), style.Align(style.Center)).Children(func() {
				addAction := func(key, ic, label string, onClick func()) {
					b := ui.Row().Key(key).
						Style(
							style.Height(26),
							style.Padding(0, 9),
							style.Gap(5),
							style.Align(style.Center),
							style.Radius(7),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.BorderStrong),
							style.Hover(style.Background(p.CardHover)),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Label(label)
					b.Children(func() {
						svgIcon(ic, 12, p.Ink)
						ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
					})
					b.OnClick(onClick)
				}

				switch diag.Type {
				case "quota":
					addAction("diag-act-switch-model", "sliders", "切换可用模型", func() {
						v.togglePopover("model")
					})
					addAction("diag-act-accounts", "key", "切换账号与配额", func() {
						v.store.Navigate(state.RouteOps, state.OpsTabAccounts)
						v.invalidate()
					})
					addAction("diag-act-models-settings", "settings", "AI 供应商设置", func() {
						v.store.OpenSettings(state.SettingsTabModels)
						v.invalidate()
					})
				case "auth":
					addAction("diag-act-accounts", "key", "切换账号 / 检查状态", func() {
						v.store.Navigate(state.RouteOps, state.OpsTabAccounts)
						v.invalidate()
					})
					addAction("diag-act-models-settings", "settings", "打开模型与凭据设置", func() {
						v.store.OpenSettings(state.SettingsTabModels)
						v.invalidate()
					})
				case "disconnect":
					addAction("diag-act-connections", "settings", "检查连接与网关设置", func() {
						v.store.OpenSettings(state.SettingsTabConnections)
						v.invalidate()
					})
					addAction("diag-act-models-settings", "sliders", "检查 AI 供应商", func() {
						v.store.OpenSettings(state.SettingsTabModels)
						v.invalidate()
					})
				case "context":
					addAction("diag-act-compact", "sparkles", "一键发送 /compact", func() {
						v.submitDirectText("/compact")
					})
					addAction("diag-act-switch-model", "sliders", "切换长上下文模型", func() {
						v.togglePopover("model")
					})
				}
			})
		})
}

// --- [CHAT-P1-21] GoalManager: Data-Driven Active Goal Pill + Pause/Resume/Edit/Clear ---

type sessionGoalView struct {
	Task         api.Task
	Tone         string // "running" | "waiting" | "completed" | "failed"
	Label        string
	Title        string
	NativeStatus string
	Paused       bool
	Pausable     bool
}

func isGoalTask(task api.Task) bool {
	if task.Progress == nil {
		return false
	}
	tp, _ := task.Progress["type"].(string)
	return tp == "goal"
}

func progressInt(progress map[string]any, key string) (int64, bool) {
	if progress == nil {
		return 0, false
	}
	raw, ok := progress[key]
	if !ok || raw == nil {
		return 0, false
	}
	switch n := raw.(type) {
	case float64:
		if n >= 0 {
			return int64(n), true
		}
	case int:
		if n >= 0 {
			return int64(n), true
		}
	case int64:
		if n >= 0 {
			return n, true
		}
	case json.Number:
		if v, err := n.Int64(); err == nil && v >= 0 {
			return v, true
		}
	}
	return 0, false
}

// selectSessionGoal mirrors frontend/src/features/chat/goalStatus.ts selectSessionGoal 1:1.
func selectSessionGoal(tasks []api.Task) *sessionGoalView {
	var current *api.Task
	for i := range tasks {
		t := &tasks[i]
		if !isGoalTask(*t) || t.Status == "cancelled" {
			continue
		}
		if current == nil || t.UpdatedAt > current.UpdatedAt {
			current = t
		}
	}
	if current == nil {
		return nil
	}
	prog := current.Progress
	nativeStatus, _ := prog["native_status"].(string)
	if nativeStatus == "" {
		nativeStatus, _ = prog["status"].(string)
	}
	lastVerdict, _ := prog["last_verdict"].(string)
	waitBarrier, _ := prog["wait_barrier"].(bool)

	tone := "running"
	label := "目标进行中"
	switch {
	case current.Status == "failed" || lastVerdict == "blocked":
		tone = "failed"
		label = "目标受阻"
	case current.Status == "completed":
		tone = "completed"
		label = "目标已完成"
	case waitBarrier || nativeStatus == "waiting":
		tone = "waiting"
		label = "目标等待中"
	case nativeStatus == "usageLimited":
		tone = "waiting"
		label = "目标受限 · 用量上限"
	case nativeStatus == "budgetLimited":
		tone = "waiting"
		label = "目标受限 · 预算上限"
	case current.Status == "pending" || nativeStatus == "paused":
		tone = "waiting"
		label = "目标已暂停"
	}

	var suffix string
	if turns, ok := progressInt(prog, "turns_used"); ok {
		if maxTurns, okMax := progressInt(prog, "max_turns"); okMax && maxTurns > 0 && tone != "completed" {
			suffix = fmt.Sprintf("第 %d/%d 轮", turns, maxTurns)
		} else if tone == "completed" {
			suffix = fmt.Sprintf("共 %d 轮", turns)
		} else if turns > 0 {
			suffix = fmt.Sprintf("第 %d 轮", turns)
		}
	} else if tokens, ok := progressInt(prog, "tokensUsed"); ok {
		if budget, okB := progressInt(prog, "tokenBudget"); okB && budget > 0 {
			suffix = fmt.Sprintf("%s/%s tokens", formatTokensCompact(tokens), formatTokensCompact(budget))
		} else if tokens > 0 {
			suffix = fmt.Sprintf("%s tokens", formatTokensCompact(tokens))
		}
	}
	if suffix != "" {
		label = label + " · " + suffix
	}

	title := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(current.Title), "目标:"))
	if title == "" {
		if obj, ok := prog["objective"].(string); ok && strings.TrimSpace(obj) != "" {
			title = strings.TrimSpace(obj)
		}
	}
	if title == "" {
		title = "长期自主目标"
	}

	paused := nativeStatus == "paused" || nativeStatus == "usageLimited" || nativeStatus == "budgetLimited" || nativeStatus == "blocked" || (nativeStatus == "" && current.Status == "pending")
	pausable := nativeStatus == "active" || nativeStatus == "waiting" || (nativeStatus == "" && current.Status == "running")

	return &sessionGoalView{
		Task:         *current,
		Tone:         tone,
		Label:        label,
		Title:        title,
		NativeStatus: nativeStatus,
		Paused:       paused,
		Pausable:     pausable,
	}
}

func supportsGoalControl(ag api.Agent) bool {
	k := state.CanonicalAgentKind(ag.Kind)
	return k == "codex" || k == "hermes" || k == ""
}

// renderActiveGoalManagerPill renders the data-driven active Goal Mode control capsule
// (pause / resume / edit / cancel with confirmation) inside the composer card (CHAT-P1-21).
func (v *View) renderActiveGoalManagerPill(p theme.Palette, snap *viewSnapshot) {
	if snap == nil || !snap.HasSession {
		return
	}
	goal := selectSessionGoal(snap.Tasks)
	if goal == nil {
		return
	}

	v.goalMu.Lock()
	busy := v.goalBusy
	editing := v.goalEditing
	confirmDel := v.goalConfirmDelete
	errText := v.goalError
	v.goalMu.Unlock()

	supported := supportsGoalControl(snap.Agent)
	hermes := state.CanonicalAgentKind(snap.Agent.Kind) == "hermes"
	activeTurn := snap.Session.Status == "running" || snap.Session.Status == "waiting_approval"
	readOnly := sessionReadOnlyBlocked(snap) || snap.Session.Archived
	resumable := goal.Paused && !(hermes && activeTurn)

	toneBg := p.OrangeSoft
	toneBd := p.Orange.Alpha(0.55)
	toneFg := p.Orange
	switch goal.Tone {
	case "waiting":
		toneBg = p.AmberSoft
		toneBd = p.Amber.Alpha(0.55)
		toneFg = p.Amber
	case "completed":
		toneBg = p.EmeraldSoft
		toneBd = p.Emerald.Alpha(0.55)
		toneFg = p.Emerald
	case "failed":
		toneBg = p.RedSoft
		toneBd = p.Red.Alpha(0.55)
		toneFg = p.Red
	}

	sess := snap.Session
	ui.Column().Key("composer-goal-manager").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(7, 10),
			style.Gap(6),
			style.Radius(9),
			style.Background(toneBg),
			style.BorderWidth(1),
			style.BorderColor(toneBd),
		).
		Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(7)).Children(func() {
				svgIcon("target", 14, toneFg)
				ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(p.CardBg), style.NoShrink(true)).Children(func() {
					ui.Text(goal.Label).Style(style.FontSize(10.5), style.FontWeight(700), style.TextColor(toneFg), style.SingleLine(true))
				})
				ui.Text(goal.Title).
					Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))

				if supported && !readOnly {
					if goal.Pausable || goal.Paused {
						actLbl := "暂停"
						nextStatus := "paused"
						canAct := !busy
						if goal.Paused {
							actLbl = "恢复"
							nextStatus = "active"
							canAct = !busy && resumable
						}
						toggleBtn := ui.Row().Key("goal-toggle-status-btn").
							Style(
								style.Height(24),
								style.Padding(0, 8),
								style.Gap(4),
								style.Align(style.Center),
								style.Radius(6),
								style.Background(p.CardBg),
								style.BorderWidth(1),
								style.BorderColor(p.BorderStrong),
								style.Hover(style.Background(p.CardHover)),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							).
							Disabled(!canAct).
							Label(actLbl + "目标")
						toggleBtn.Children(func() {
							ui.Text(actLbl).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						})
						if canAct {
							toggleBtn.OnClick(func() {
								v.setSessionGoalStatusAsync(sess, goal, nextStatus)
							})
						}
					}

					editDisabled := busy || (hermes && activeTurn)
					editBtn := ui.Row().Key("goal-edit-btn").
						Style(
							style.Height(24),
							style.Padding(0, 7),
							style.Gap(3),
							style.Align(style.Center),
							style.Radius(6),
							style.Background(p.CardBg),
							style.BorderWidth(1),
							style.BorderColor(p.Border),
							style.Hover(style.Background(p.CardHover)),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						).
						Disabled(editDisabled).
						Label("修改目标")
					editBtn.Children(func() {
						svgIcon("edit", 11.5, p.Muted)
						ui.Text("修改").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
					})
					if !editDisabled {
						editBtn.OnClick(func() {
							v.goalEditSig.Set(goal.Title)
							v.goalMu.Lock()
							v.goalEditing = !v.goalEditing
							v.goalConfirmDelete = false
							v.goalError = ""
							v.goalMu.Unlock()
							v.composerRev.Bump()
						})
					}

					if confirmDel {
						cancelDelBtn := ui.Row().Key("goal-del-cancel-btn").
							Style(style.Height(24), style.Padding(0, 7), style.Align(style.Center), style.Radius(6), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(busy).
							Label("返回")
						cancelDelBtn.Children(func() {
							ui.Text("返回").Style(style.FontSize(11), style.TextColor(p.Muted), style.SingleLine(true))
						})
						if !busy {
							cancelDelBtn.OnClick(func() {
								v.goalMu.Lock()
								v.goalConfirmDelete = false
								v.goalMu.Unlock()
								v.composerRev.Bump()
							})
						}

						confirmDelBtn := ui.Row().Key("goal-del-confirm-btn").
							Style(style.Height(24), style.Padding(0, 8), style.Align(style.Center), style.Radius(6), style.Background(p.Red), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(busy).
							Label("确认取消目标")
						confirmDelBtn.Children(func() {
							ui.Text("确认取消").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
						})
						if !busy {
							confirmDelBtn.OnClick(func() {
								v.clearSessionGoalAsync(sess, goal)
							})
						}
					} else {
						delBtn := ui.Row().Key("goal-del-btn").
							Style(style.Height(24), style.Padding(0, 7), style.Gap(3), style.Align(style.Center), style.Radius(6), style.Hover(style.Background(p.RedSoft)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Disabled(busy).
							Label("取消目标")
						delBtn.Children(func() {
							svgIcon("trash", 11.5, p.Red)
							ui.Text("取消目标").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.Red), style.SingleLine(true))
						})
						if !busy {
							delBtn.OnClick(func() {
								v.goalMu.Lock()
								v.goalConfirmDelete = true
								v.goalEditing = false
								v.goalError = ""
								v.goalMu.Unlock()
								v.composerRev.Bump()
							})
						}
					}
				}
			})

			if editing {
				saveEdit := func() {
					nextObj := strings.TrimSpace(v.goalEditSig.Peek())
					if nextObj == "" {
						return
					}
					v.updateSessionGoalObjectiveAsync(sess, goal, nextObj)
				}
				ui.Row().Key("goal-edit-row").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.TextInput(v.goalEditSig).
						Placeholder("输入新的目标描述…").
						OnSubmit(saveEdit).
						Key("goal-edit-input").
						Disabled(busy).
						Style(style.Grow(1), style.Height(28), style.FontSize(12))
					saveBtn := ui.Row().Key("goal-edit-save").
						Style(style.Height(28), style.Padding(0, 10), style.Align(style.Center), style.Radius(7), style.Background(p.Orange), style.Cursor(style.CursorPointer), style.NoShrink(true)).
						Disabled(busy).
						Label("保存目标")
					saveBtn.Children(func() {
						ui.Text("保存目标").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
					})
					if !busy {
						saveBtn.OnClick(saveEdit)
					}
				})
			}

			if errText != "" {
				ui.Text(errText).Style(style.FontSize(11.5), style.TextColor(p.Red))
			}
		})
}

func (v *View) setSessionGoalStatusAsync(sess api.Session, goal *sessionGoalView, status string) {
	v.goalMu.Lock()
	if v.goalBusy {
		v.goalMu.Unlock()
		return
	}
	v.goalBusy = true
	v.goalError = ""
	v.goalMu.Unlock()
	v.composerRev.Bump()

	applyLocal := func() {
		now := time.Now().UTC().Format(time.RFC3339)
		v.store.Update(func(st *state.State) {
			key := sess.Key()
			tasks := st.Tasks[key]
			for i := range tasks {
				if tasks[i].ID == goal.Task.ID {
					if status == "paused" {
						tasks[i].Status = "pending"
					} else {
						tasks[i].Status = "running"
					}
					if tasks[i].Progress == nil {
						tasks[i].Progress = map[string]any{"type": "goal"}
					}
					tasks[i].Progress["native_status"] = status
					tasks[i].UpdatedAt = now
				}
			}
			st.Tasks[key] = tasks
		})
	}

	if v.client == nil {
		applyLocal()
		v.goalMu.Lock()
		v.goalBusy = false
		v.goalMu.Unlock()
		if status == "paused" {
			v.store.PushToast("目标已暂停", state.ToastInfo, 2500*time.Millisecond)
		} else {
			v.store.PushToast("目标已恢复推进", state.ToastSuccess, 2500*time.Millisecond)
		}
		v.invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := v.client.SetSessionGoalStatus(ctx, sess.ID, sess.AgentID, status)
		v.goalMu.Lock()
		v.goalBusy = false
		if err != nil {
			v.goalError = "更新目标状态失败：" + err.Error()
			v.goalMu.Unlock()
			v.store.PushToast("更新目标状态失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
			return
		}
		v.goalError = ""
		v.goalMu.Unlock()
		applyLocal()
		if status == "paused" {
			v.store.PushToast("目标已暂停后续自动推进", state.ToastInfo, 2500*time.Millisecond)
		} else {
			v.store.PushToast("目标已恢复执行", state.ToastSuccess, 2500*time.Millisecond)
		}
		v.invalidate()
	}()
}

func (v *View) updateSessionGoalObjectiveAsync(sess api.Session, goal *sessionGoalView, objective string) {
	v.goalMu.Lock()
	if v.goalBusy {
		v.goalMu.Unlock()
		return
	}
	v.goalBusy = true
	v.goalError = ""
	v.goalMu.Unlock()
	v.composerRev.Bump()

	applyLocal := func() {
		now := time.Now().UTC().Format(time.RFC3339)
		v.store.Update(func(st *state.State) {
			key := sess.Key()
			tasks := st.Tasks[key]
			for i := range tasks {
				if tasks[i].ID == goal.Task.ID {
					tasks[i].Title = "目标: " + objective
					if tasks[i].Progress == nil {
						tasks[i].Progress = map[string]any{"type": "goal"}
					}
					tasks[i].Progress["objective"] = objective
					tasks[i].UpdatedAt = now
				}
			}
			st.Tasks[key] = tasks
			st.Composer.GoalObjective = objective
		})
	}

	if v.client == nil {
		applyLocal()
		v.goalMu.Lock()
		v.goalBusy = false
		v.goalEditing = false
		v.goalMu.Unlock()
		v.store.PushToast("已更新目标内容", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := v.client.SetSessionGoal(ctx, sess.ID, sess.AgentID, objective)
		v.goalMu.Lock()
		v.goalBusy = false
		if err != nil {
			v.goalError = "修改目标失败：" + err.Error()
			v.goalMu.Unlock()
			v.store.PushToast("修改目标失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
			return
		}
		v.goalEditing = false
		v.goalError = ""
		v.goalMu.Unlock()
		applyLocal()
		v.store.PushToast("已更新目标内容", state.ToastSuccess, 2500*time.Millisecond)
		v.invalidate()
	}()
}

func (v *View) clearSessionGoalAsync(sess api.Session, goal *sessionGoalView) {
	v.goalMu.Lock()
	if v.goalBusy {
		v.goalMu.Unlock()
		return
	}
	v.goalBusy = true
	v.goalError = ""
	v.goalMu.Unlock()
	v.composerRev.Bump()

	applyLocal := func() {
		now := time.Now().UTC().Format(time.RFC3339)
		v.store.Update(func(st *state.State) {
			key := sess.Key()
			tasks := st.Tasks[key]
			for i := range tasks {
				if tasks[i].ID == goal.Task.ID {
					tasks[i].Status = "cancelled"
					tasks[i].UpdatedAt = now
				}
			}
			st.Tasks[key] = tasks
			st.Composer.GoalMode = false
			st.Composer.GoalObjective = ""
		})
	}

	if v.client == nil {
		applyLocal()
		v.goalMu.Lock()
		v.goalBusy = false
		v.goalConfirmDelete = false
		v.goalMu.Unlock()
		v.store.PushToast("已取消目标模式", state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		err := v.client.ClearSessionGoal(ctx, sess.ID, sess.AgentID)
		v.goalMu.Lock()
		v.goalBusy = false
		if err != nil {
			v.goalError = "取消目标失败：" + err.Error()
			v.goalConfirmDelete = false
			v.goalMu.Unlock()
			v.store.PushToast("取消目标失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.composerRev.Notify()
			return
		}
		v.goalConfirmDelete = false
		v.goalError = ""
		v.goalMu.Unlock()
		applyLocal()
		v.store.PushToast("已清除当前会话目标", state.ToastInfo, 2500*time.Millisecond)
		v.invalidate()
	}()
}

// --- [CHAT-P1-21] SessionWorktreeBanner & Main Workspace Sync / Conflict Resolution ---

type worktreeMainSyncStatus struct {
	MainWorkspace  string   `json:"main_workspace"`
	Branch         string   `json:"branch"`
	Remote         string   `json:"remote"`
	RemoteRef      string   `json:"remote_ref"`
	HasRemote      bool     `json:"has_remote"`
	BehindCount    int      `json:"behind_count"`
	AheadCount     int      `json:"ahead_count"`
	DirtyCount     int      `json:"dirty_count"`
	DirtyFiles     []string `json:"dirty_files"`
	CurrentSHA     string   `json:"current_sha"`
	RemoteSHA      string   `json:"remote_sha"`
	CanFastForward bool     `json:"can_fast_forward"`
	RequiresStash  bool     `json:"requires_stash"`
	UpToDate       bool     `json:"up_to_date"`
	Diverged       bool     `json:"diverged"`
	DetachedHead   bool     `json:"detached_head"`
	IncomingFiles  []string `json:"incoming_files"`
	ConflictFiles  []string `json:"conflict_files"`
	FetchWarning   string   `json:"fetch_warning,omitempty"`
}

type worktreeMainSyncResponse struct {
	Status         string   `json:"status"` // synced | up_to_date | dry_run | blocked | conflicted
	Synced         bool     `json:"synced"`
	DryRun         bool     `json:"dry_run"`
	MainWorkspace  string   `json:"main_workspace"`
	Branch         string   `json:"branch"`
	Remote         string   `json:"remote"`
	RemoteRef      string   `json:"remote_ref"`
	BeforeSHA      string   `json:"before_sha"`
	AfterSHA       string   `json:"after_sha"`
	RemoteSHA      string   `json:"remote_sha"`
	CommitCount    int      `json:"commit_count"`
	BehindCount    int      `json:"behind_count"`
	AheadCount     int      `json:"ahead_count"`
	DirtyCount     int      `json:"dirty_count"`
	DirtyFiles     []string `json:"dirty_files"`
	IncomingFiles  []string `json:"incoming_files"`
	ConflictFiles  []string `json:"conflict_files"`
	CanFastForward bool     `json:"can_fast_forward"`
	RequiresStash  bool     `json:"requires_stash"`
	Stashed        bool     `json:"stashed"`
	StashRestored  bool     `json:"stash_restored"`
	Message        string   `json:"message"`
	Detail         string   `json:"detail,omitempty"`
}

type worktreeMainSyncStatusEntry struct {
	FetchedAt time.Time
	InFlight  bool
	Status    *worktreeMainSyncStatus
}

func (v *View) chatHTTPJSON(ctx context.Context, method, pathStr string, payload any, out any, allow409Body bool) error {
	if v == nil || v.client == nil {
		return fmt.Errorf("未连接到后端服务")
	}
	baseURL, tok := v.client.Endpoint()
	if baseURL == "" && runtime.GOOS != "js" {
		return fmt.Errorf("后端地址未配置")
	}
	target := pathStr
	if !strings.HasPrefix(target, "/") {
		target = "/" + target
	}
	if baseURL != "" {
		target = strings.TrimRight(baseURL, "/") + target
	}

	var body io.Reader
	if payload != nil {
		enc, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(enc)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if u, uErr := url.Parse(baseURL); uErr == nil && u.Scheme != "" && u.Host != "" {
		req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	}

	hc := &http.Client{Timeout: 20 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusConflict && allow409Body && out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if uErr := json.Unmarshal(raw, out); uErr == nil {
			return nil
		}
	}
	if resp.StatusCode >= 400 {
		var parsed struct {
			Detail  string `json:"detail"`
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		_ = json.Unmarshal(raw, &parsed)
		msg := strings.TrimSpace(parsed.Detail)
		if msg == "" {
			msg = strings.TrimSpace(parsed.Message)
		}
		if msg == "" {
			msg = strings.TrimSpace(parsed.Error)
		}
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return fmt.Errorf("%s", msg)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (v *View) resolveWorktreeBannerState(snap *viewSnapshot) (
	mainWS string,
	activeWT *api.GitWorktreeEntry,
	shadowWT *api.GitWorktreeEntry,
	syncStatus *worktreeMainSyncStatus,
) {
	if snap == nil || !snap.HasSession {
		return "", nil, nil, nil
	}
	sess := snap.Session
	mainWS = strings.TrimSpace(sess.WorktreeRootWorkspace)
	for i := range snap.Worktrees {
		wt := snap.Worktrees[i]
		if wt.IsMain && mainWS == "" && strings.TrimSpace(wt.Path) != "" {
			mainWS = strings.TrimSpace(wt.Path)
		}
	}
	if mainWS == "" {
		mainWS = strings.TrimSpace(sess.Workspace)
	}

	// 1. Active isolated worktree (either session has WorktreeRootWorkspace != Workspace or linked worktree matches session workspace)
	for i := range snap.Worktrees {
		wt := snap.Worktrees[i]
		if !wt.IsMain && !wt.Bare && sameWorkspace(wt.Path, sess.Workspace) {
			cp := wt
			activeWT = &cp
			break
		}
	}
	if activeWT == nil && sess.WorktreeRootWorkspace != "" && sess.Workspace != "" && !sameWorkspace(sess.WorktreeRootWorkspace, sess.Workspace) {
		activeWT = &api.GitWorktreeEntry{
			Path:      sess.Workspace,
			Branch:    sess.WorktreeBranch,
			IsCurrent: true,
		}
	}

	// 2. Shadow worktree detection: when currently on main workspace, detect any linked non-main worktree with dirty/ahead changes
	if activeWT == nil && mainWS != "" {
		for i := range snap.Worktrees {
			wt := snap.Worktrees[i]
			if wt.IsMain || wt.Bare || wt.Prunable || sameWorkspace(wt.Path, sess.Workspace) {
				continue
			}
			if wt.Dirty || wt.ChangedFiles > 0 || wt.Ahead > 0 {
				dismissKey := snap.SessionKey + "::" + chatNormWorkspace(wt.Path)
				v.wtMu.RLock()
				dismissed := v.wtDismissedShadow[dismissKey]
				v.wtMu.RUnlock()
				if !dismissed {
					cp := wt
					shadowWT = &cp
					break
				}
			}
		}
	}

	// 3. Cached main sync status (lazy fetched when workspace present)
	if mainWS != "" {
		syncKey := strings.TrimSpace(sess.ConnectionID) + "::" + chatNormWorkspace(mainWS)
		v.wtMu.RLock()
		entry := v.wtSyncStatusByKey[syncKey]
		v.wtMu.RUnlock()
		if entry != nil && entry.Status != nil {
			syncStatus = entry.Status
		}
	}
	return mainWS, activeWT, shadowWT, syncStatus
}

func (v *View) ensureWorktreeSyncStatusAsync(sess api.Session, mainWS string, forceFetch bool) {
	if v == nil || v.client == nil || strings.TrimSpace(mainWS) == "" {
		return
	}
	syncKey := strings.TrimSpace(sess.ConnectionID) + "::" + chatNormWorkspace(mainWS)
	now := time.Now()
	v.wtMu.Lock()
	if v.wtSyncStatusByKey == nil {
		v.wtSyncStatusByKey = make(map[string]*worktreeMainSyncStatusEntry)
	}
	cur := v.wtSyncStatusByKey[syncKey]
	if cur != nil && (cur.InFlight || (!forceFetch && now.Sub(cur.FetchedAt) < 60*time.Second)) {
		v.wtMu.Unlock()
		return
	}
	if cur == nil {
		cur = &worktreeMainSyncStatusEntry{InFlight: true, FetchedAt: now}
		v.wtSyncStatusByKey[syncKey] = cur
	} else {
		cp := *cur
		cp.InFlight = true
		v.wtSyncStatusByKey[syncKey] = &cp
	}
	v.wtMu.Unlock()

	go func(s api.Session, ws, key string, doFetch bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		q := url.Values{}
		q.Set("workspace", ws)
		if s.ID != "" {
			q.Set("session_id", s.ID)
		}
		if cid := strings.TrimSpace(s.ConnectionID); cid != "" && cid != "local" {
			q.Set("connection_id", cid)
		}
		if doFetch {
			q.Set("fetch", "1")
		}
		var res worktreeMainSyncStatus
		err := v.chatHTTPJSON(ctx, http.MethodGet, "/api/v1/git/worktrees/sync-status?"+q.Encode(), nil, &res, false)
		v.wtMu.Lock()
		if err == nil {
			v.wtSyncStatusByKey[key] = &worktreeMainSyncStatusEntry{
				FetchedAt: time.Now(),
				InFlight:  false,
				Status:    &res,
			}
		} else {
			v.wtSyncStatusByKey[key] = &worktreeMainSyncStatusEntry{
				FetchedAt: time.Now(),
				InFlight:  false,
			}
		}
		v.wtMu.Unlock()
		v.streamRev.Notify()
	}(sess, mainWS, syncKey, forceFetch)
}

func (v *View) renderSessionWorktreeBanner(p theme.Palette, snap *viewSnapshot) {
	if snap == nil || !snap.HasSession || snap.ChatHomeActive {
		return
	}
	mainWS, activeWT, shadowWT, syncStatus := v.resolveWorktreeBannerState(snap)
	showBehind := false
	if syncStatus != nil && syncStatus.BehindCount > 0 {
		v.wtMu.RLock()
		dismissedSHA := v.wtDismissedBehind[chatNormWorkspace(mainWS)]
		v.wtMu.RUnlock()
		if dismissedSHA == "" || dismissedSHA != syncStatus.RemoteSHA {
			showBehind = true
		}
	}
	if activeWT == nil && shadowWT == nil && !showBehind {
		return
	}

	sess := snap.Session
	ui.Column().Key("session-worktree-banner").
		Style(style.Width(style.Percent(100)), style.Gap(6)).
		Children(func() {
			// 1. Active isolated worktree status strip
			if activeWT != nil {
				wtBranch := strings.TrimSpace(activeWT.Branch)
				if wtBranch == "" {
					wtBranch = "独立 Worktree"
				}
				ui.Row().Key("wt-banner-active").
					Style(
						style.Width(style.Percent(100)),
						style.Padding(7, 11),
						style.Gap(8),
						style.Align(style.Center),
						style.Radius(10),
						style.Background(p.BlueSoft),
						style.BorderWidth(1),
						style.BorderColor(p.Blue.Alpha(0.45)),
					).
					Children(func() {
						svgIcon("git-branch", 14, p.Blue)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							title := "隔离 Worktree · " + wtBranch
							if activeWT.ChangedFiles > 0 {
								title += fmt.Sprintf("（%d 项未提交改动）", activeWT.ChangedFiles)
							} else if activeWT.Ahead > 0 {
								title += fmt.Sprintf("（领先 %d 提交）", activeWT.Ahead)
							}
							ui.Text(title).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(activeWT.Path).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
						})

						wtBtn := func(key, ic, label string, primary bool, onClick func()) {
							bg := p.CardBg
							fg := p.Ink
							bd := p.BorderStrong
							if primary {
								bg = p.Blue
								fg = p.SubmitInk
								bd = p.Blue
							}
							b := ui.Row().Key(key).
								Style(style.Height(25), style.Padding(0, 9), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer), style.NoShrink(true)).
								Label(label)
							b.Children(func() {
								svgIcon(ic, 12, fg)
								ui.Text(label).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
							})
							b.OnClick(onClick)
						}

						wtBtn("wt-sync-main-btn", "git-merge", "同步主工作区", true, func() {
							v.openWorktreeSyncModal(*snap, mainWS)
						})
						if mainWS != "" && !sameWorkspace(mainWS, sess.Workspace) {
							wtBtn("wt-reset-main-btn", "folder", "切回主工作区", false, func() {
								v.switchSessionWorktreeAsync(sess, mainWS)
							})
						}
						wtBtn("wt-copy-path-btn", "copy", "复制路径", false, func() {
							_ = writeClipboardText(activeWT.Path)
							v.store.PushToast("已复制 Worktree 路径", state.ToastSuccess, 2*time.Second)
						})
					})
			}

			// 2. Detected shadow worktree with unmerged/uncommitted changes
			if shadowWT != nil {
				shBranch := strings.TrimSpace(shadowWT.Branch)
				if shBranch == "" {
					shBranch = baseNameOfPath(shadowWT.Path)
				}
				shPath := shadowWT.Path
				dismissKey := snap.SessionKey + "::" + chatNormWorkspace(shPath)
				ui.Row().Key("wt-banner-shadow").
					Style(
						style.Width(style.Percent(100)),
						style.Padding(7, 11),
						style.Gap(8),
						style.Align(style.Center),
						style.Radius(10),
						style.Background(p.AmberSoft),
						style.BorderWidth(1),
						style.BorderColor(p.Amber.Alpha(0.5)),
					).
					Children(func() {
						svgIcon("git-pull-request", 14, p.Amber)
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
							detail := fmt.Sprintf("检测到阴影 Worktree（%s）存在改动", shBranch)
							if shadowWT.ChangedFiles > 0 {
								detail += fmt.Sprintf(" · %d 个修改文件", shadowWT.ChangedFiles)
							}
							if shadowWT.Ahead > 0 {
								detail += fmt.Sprintf(" · 领先 %d 提交", shadowWT.Ahead)
							}
							ui.Text(detail).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(shPath).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(p.Muted), style.SingleLine(true), style.Ellipsis("…"))
						})

						switchBtn := ui.Row().Key("wt-shadow-switch-btn").
							Style(style.Height(25), style.Padding(0, 9), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(p.Orange), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("切换到该 Worktree")
						switchBtn.Children(func() {
							svgIcon("git-branch", 12, p.SubmitInk)
							ui.Text("切换查看").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
						})
						switchBtn.OnClick(func() {
							v.switchSessionWorktreeAsync(sess, shPath)
						})

						syncBtn := ui.Row().Key("wt-shadow-sync-btn").
							Style(style.Height(25), style.Padding(0, 9), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("同步到主工作区")
						syncBtn.Children(func() {
							svgIcon("git-merge", 12, p.Ink)
							ui.Text("同步/解冲突").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						})
						syncBtn.OnClick(func() {
							v.openWorktreeSyncModal(*snap, mainWS)
						})

						dismissBtn := ui.Box().Key("wt-shadow-dismiss-btn").
							Style(style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("忽略阴影 Worktree 提醒")
						dismissBtn.Children(func() { svgIcon("x", 12, p.Muted) })
						dismissBtn.OnClick(func() {
							v.wtMu.Lock()
							if v.wtDismissedShadow == nil {
								v.wtDismissedShadow = make(map[string]bool)
							}
							v.wtDismissedShadow[dismissKey] = true
							v.wtMu.Unlock()
							v.streamRev.Bump()
						})
					})
			}

			// 3. Main workspace behind remote banner
			if showBehind && syncStatus != nil {
				remoteRef := syncStatus.RemoteRef
				if remoteRef == "" {
					remoteRef = "远端分支"
				}
				remSHA := syncStatus.RemoteSHA
				ui.Row().Key("wt-banner-behind").
					Style(
						style.Width(style.Percent(100)),
						style.Padding(7, 11),
						style.Gap(8),
						style.Align(style.Center),
						style.Radius(10),
						style.Background(p.AmberSoft),
						style.BorderWidth(1),
						style.BorderColor(p.Amber.Alpha(0.5)),
					).
					Children(func() {
						svgIcon("alert-triangle", 14, p.Amber)
						msg := fmt.Sprintf("主工作区落后 %s %d 个提交", remoteRef, syncStatus.BehindCount)
						if len(syncStatus.ConflictFiles) > 0 {
							msg += fmt.Sprintf("（%d 个文件可能冲突）", len(syncStatus.ConflictFiles))
						}
						ui.Text(msg).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

						syncNow := ui.Row().Key("wt-behind-sync-btn").
							Style(style.Height(25), style.Padding(0, 9), style.Gap(4), style.Align(style.Center), style.Radius(7), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("同步主工作区")
						syncNow.Children(func() {
							svgIcon("git-merge", 12, p.Ink)
							ui.Text("同步主工作区").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
						})
						syncNow.OnClick(func() {
							v.openWorktreeSyncModal(*snap, mainWS)
						})

						closeBtn := ui.Box().Key("wt-behind-dismiss-btn").
							Style(style.Width(22), style.Height(22), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer), style.NoShrink(true)).
							Label("暂不提醒")
						closeBtn.Children(func() { svgIcon("x", 12, p.Muted) })
						closeBtn.OnClick(func() {
							v.wtMu.Lock()
							if v.wtDismissedBehind == nil {
								v.wtDismissedBehind = make(map[string]string)
							}
							v.wtDismissedBehind[chatNormWorkspace(mainWS)] = remSHA
							v.wtMu.Unlock()
							v.streamRev.Bump()
						})
					})
			}
		})
}

func (v *View) switchSessionWorktreeAsync(sess api.Session, targetPath string) {
	if strings.TrimSpace(targetPath) == "" {
		return
	}
	if v.client == nil {
		v.store.Update(func(st *state.State) {
			if cur, ok := st.Sessions[sess.Key()]; ok {
				cur.Workspace = targetPath
				st.Sessions[sess.Key()] = cur
			}
		})
		v.invalidate()
		return
	}
	go func(s api.Session, tp string) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		updated, err := v.client.SwitchWorktree(ctx, s.ID, s.AgentID, tp)
		if err != nil {
			v.store.PushToast("切换 Worktree 失败："+err.Error(), state.ToastError, 3500*time.Millisecond)
			v.invalidate()
			return
		}
		v.store.Update(func(st *state.State) {
			st.Sessions[s.Key()] = updated
			if st.ActiveSessionKey == s.Key() {
				st.Composer.WorktreeBranch = updated.WorktreeBranch
			}
		})
		v.store.PushToast("已切换工作区："+baseNameOfPath(tp), state.ToastSuccess, 2500*time.Millisecond)
		go v.fetchWorktreesAsync(updated)
		v.invalidate()
	}(sess, targetPath)
}

func (v *View) openWorktreeSyncModal(snap viewSnapshot, mainWS string) {
	v.wtMu.Lock()
	v.wtSyncModalOpen = true
	v.wtSyncModalWorkspace = mainWS
	v.wtSyncPreview = nil
	v.wtSyncError = ""
	v.wtSyncPreserveDirty = true
	v.wtSyncSubmitting = false
	v.wtSyncPreviewLoading = v.client != nil
	v.wtMu.Unlock()
	v.overlaysRev.Bump()

	if v.client == nil || strings.TrimSpace(mainWS) == "" {
		return
	}
	go v.runWorktreeSyncAsync(snap.Session, mainWS, true, true)
}

func (v *View) closeWorktreeSyncModal() {
	v.wtMu.Lock()
	if v.wtSyncSubmitting {
		v.wtMu.Unlock()
		return
	}
	v.wtSyncModalOpen = false
	v.wtSyncError = ""
	v.wtMu.Unlock()
	v.overlaysRev.Bump()
}

func (v *View) runWorktreeSyncAsync(sess api.Session, mainWS string, dryRun, preserveDirty bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	payload := map[string]any{
		"workspace":      mainWS,
		"dry_run":        dryRun,
		"preserve_dirty": preserveDirty,
	}
	if sess.ID != "" {
		payload["session_id"] = sess.ID
	}
	if cid := strings.TrimSpace(sess.ConnectionID); cid != "" && cid != "local" {
		payload["connection_id"] = cid
	}
	var res worktreeMainSyncResponse
	err := v.chatHTTPJSON(ctx, http.MethodPost, "/api/v1/git/worktrees/sync-main", payload, &res, true)
	v.wtMu.Lock()
	v.wtSyncPreviewLoading = false
	v.wtSyncSubmitting = false
	if err != nil {
		v.wtSyncError = err.Error()
		v.wtMu.Unlock()
		v.overlaysRev.Notify()
		return
	}
	v.wtSyncPreview = &res
	v.wtSyncError = ""
	if !dryRun && res.Synced {
		v.wtSyncModalOpen = false
		v.wtMu.Unlock()
		v.store.PushToast("主工作区已同步至最新提交", state.ToastSuccess, 3000*time.Millisecond)
		v.ensureWorktreeSyncStatusAsync(sess, mainWS, true)
		go v.fetchWorktreesAsync(sess)
		v.invalidate()
		return
	}
	v.wtMu.Unlock()
	v.overlaysRev.Notify()
}

func buildWorktreeAISyncPrompt(preview *worktreeMainSyncResponse, fallbackWS string) string {
	ws := fallbackWS
	branch := "当前分支"
	remoteRef := "origin/main"
	if preview != nil {
		if strings.TrimSpace(preview.MainWorkspace) != "" {
			ws = preview.MainWorkspace
		}
		if strings.TrimSpace(preview.Branch) != "" {
			branch = preview.Branch
		}
		if strings.TrimSpace(preview.RemoteRef) != "" {
			remoteRef = preview.RemoteRef
		}
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "请帮我把主工作区（%s，分支 %s）同步到最新 %s，并妥善解决可能存在的代码冲突：\n", ws, branch, remoteRef)
	if preview != nil {
		var stats []string
		if preview.BehindCount > 0 {
			stats = append(stats, fmt.Sprintf("落后 %d 个提交", preview.BehindCount))
		}
		if preview.AheadCount > 0 {
			stats = append(stats, fmt.Sprintf("本地领先 %d 个提交", preview.AheadCount))
		}
		if preview.DirtyCount > 0 {
			stats = append(stats, fmt.Sprintf("含 %d 项未提交改动", preview.DirtyCount))
		}
		if len(preview.ConflictFiles) > 0 {
			stats = append(stats, fmt.Sprintf("%d 个文件与远端重叠", len(preview.ConflictFiles)))
		}
		if len(stats) > 0 {
			sb.WriteString("- 当前状态：" + strings.Join(stats, "，") + "\n")
		}
		if len(preview.ConflictFiles) > 0 {
			limit := min(len(preview.ConflictFiles), 15)
			sb.WriteString("- 重点重叠文件：" + strings.Join(preview.ConflictFiles[:limit], "、") + "\n")
		}
	}
	sb.WriteString("- 操作要求：\n")
	sb.WriteString("  1. 先检查 git status 与远端新增提交，理解双方改动意图；\n")
	sb.WriteString("  2. 严禁直接 git reset --hard、git checkout -- 或丢弃本地未提交改动；\n")
	sb.WriteString("  3. 安全拉取合并并逐一解决冲突，保留有效改动；\n")
	sb.WriteString("  4. 完成后确认无残留冲突标记并做必要验证，简要汇报结果。")
	return sb.String()
}

func (v *View) renderWorktreeSyncModal(p theme.Palette, snap viewSnapshot) {
	v.wtMu.RLock()
	open := v.wtSyncModalOpen
	mainWS := v.wtSyncModalWorkspace
	loading := v.wtSyncPreviewLoading
	submitting := v.wtSyncSubmitting
	preview := v.wtSyncPreview
	errText := v.wtSyncError
	preserveDirty := v.wtSyncPreserveDirty
	v.wtMu.RUnlock()
	if !open {
		return
	}

	ui.Overlay(func() {
		scrim := ui.Box().Key("wt-sync-modal-scrim").
			Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Padding(24),
				style.Background(style.RGBA(12, 13, 18, 0.45)),
				style.Align(style.Center),
				style.Justify(style.Center),
			).
			Modal().
			OverlayShortcut(0, ui.KeyEscape, v.closeWorktreeSyncModal)

		scrim.Children(func() {
			card := ui.Column().Key("wt-sync-modal-card").
				Style(
					style.Width(500),
					style.MaxWidth(style.Percent(92)),
					style.Padding(18),
					style.Gap(12),
					style.Radius(14),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.BorderStrong),
					style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 40, Spread: -6, Color: style.RGBA(0, 0, 0, 0.34)}),
				).
				Role(ui.RoleDialog).
				Label("同步主工作区与解冲突")

			card.Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
					svgIcon("git-merge", 16, p.Blue)
					ui.Text("同步主工作区 / 冲突处理").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0))
					closeBtn := ui.Box().
						Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Disabled(submitting).
						Label("关闭同步窗口")
					closeBtn.Children(func() { svgIcon("x", 13, p.Muted) })
					if !submitting {
						closeBtn.OnClick(v.closeWorktreeSyncModal)
					}
				})

				ui.Text("工作区："+mainWS).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(p.Muted))

				if loading {
					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(14, 0), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).Children(func() {
						theme.LiveSpinner(p, 14)
						ui.Text("正在预检主工作区与远端差异…").Style(style.FontSize(12.5), style.TextColor(p.Muted))
					})
				} else if errText != "" {
					ui.Row().Style(style.Width(style.Percent(100)), style.Padding(9, 11), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red.Alpha(0.5))).Children(func() {
						svgIcon("x-circle", 14, p.Red)
						ui.Text(errText).Style(style.FontSize(12), style.TextColor(p.Red), style.Grow(1), style.MinWidth(0))
					})
				} else if preview != nil {
					statusBg := p.WellBg
					statusFg := p.Ink
					if preview.Status == "conflicted" || preview.Status == "blocked" || len(preview.ConflictFiles) > 0 {
						statusBg = p.AmberSoft
						statusFg = p.Amber
					} else if preview.UpToDateOrClean() {
						statusBg = p.EmeraldSoft
						statusFg = p.Emerald
					}
					ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Gap(6), style.Radius(9), style.Background(statusBg), style.BorderWidth(1), style.BorderColor(p.Border)).Children(func() {
						summary := preview.Message
						if summary == "" {
							summary = fmt.Sprintf("分支 %s · 落后 %d / 领先 %d / 未提交 %d", preview.Branch, preview.BehindCount, preview.AheadCount, preview.DirtyCount)
						}
						ui.Text(summary).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(statusFg))
						if len(preview.ConflictFiles) > 0 {
							ui.Text("重叠/潜在冲突文件：" + strings.Join(preview.ConflictFiles[:min(len(preview.ConflictFiles), 8)], "、")).
								Style(style.Font("monospace"), style.FontSize(11), style.TextColor(p.Red))
						}
					})

					if preview.DirtyCount > 0 {
						toggle := ui.Row().Key("wt-sync-preserve-dirty").
							Style(style.Width(style.Percent(100)), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(p.WellBg), style.Cursor(style.CursorPointer)).
							Label("同步时自动暂存并还原本地未提交改动")
						toggle.Children(func() {
							boxBg := p.CardBg
							if preserveDirty {
								boxBg = p.Blue
							}
							ui.Box().Style(style.Width(15), style.Height(15), style.Radius(4), style.Background(boxBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								if preserveDirty {
									svgIcon("check", 10.5, p.SubmitInk)
								}
							})
							ui.Text("自动 Stash 保护本地未提交改动并在同步后还原").Style(style.FontSize(12), style.TextColor(p.Ink))
						})
						toggle.OnClick(func() {
							v.wtMu.Lock()
							v.wtSyncPreserveDirty = !v.wtSyncPreserveDirty
							v.wtMu.Unlock()
							v.overlaysRev.Bump()
						})
					}
				}

				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
					diffBtn := ui.Row().Key("wt-sync-open-changes").
						Style(style.Height(30), style.Padding(0, 11), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(p.CardBg), style.BorderWidth(1), style.BorderColor(p.Border), style.Hover(style.Background(p.CardHover)), style.Cursor(style.CursorPointer)).
						Label("查看工作区 Diff")
					diffBtn.Children(func() {
						svgIcon("file-diff", 13, p.Muted)
						ui.Text("查看变更").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(p.Ink), style.SingleLine(true))
					})
					diffBtn.OnClick(func() {
						v.closeWorktreeSyncModal()
						v.openSidecar(state.SidecarChanges)
					})

					aiBtn := ui.Row().Key("wt-sync-ai-resolve").
						Style(style.Height(30), style.Padding(0, 12), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(p.OrangeSoft), style.BorderWidth(1), style.BorderColor(p.Orange), style.Hover(style.Background(p.Orange.Alpha(0.18))), style.Cursor(style.CursorPointer)).
						Label("交给 AI 更新并解冲突")
					aiBtn.Children(func() {
						svgIcon("sparkles", 13, p.Orange)
						ui.Text("AI 同步并解冲突").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Orange), style.SingleLine(true))
					})
					aiBtn.OnClick(func() {
						prompt := buildWorktreeAISyncPrompt(preview, mainWS)
						v.closeWorktreeSyncModal()
						v.submitDirectText(prompt)
					})

					canFF := preview != nil && preview.CanFastForward && len(preview.ConflictFiles) == 0 && !submitting
					ffBtn := ui.Row().Key("wt-sync-confirm-ff").
						Style(style.Height(30), style.Padding(0, 14), style.Gap(5), style.Align(style.Center), style.Radius(8), style.Background(p.Blue), style.Cursor(style.CursorPointer)).
						Disabled(!canFF).
						Label("安全快进同步")
					ffBtn.Children(func() {
						if submitting {
							theme.LiveSpinner(p, 11)
						} else {
							svgIcon("git-merge", 13, p.SubmitInk)
						}
						lbl := "安全快进同步"
						if submitting {
							lbl = "同步中…"
						}
						ui.Text(lbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.SubmitInk), style.SingleLine(true))
					})
					if canFF {
						ffBtn.OnClick(func() {
							v.wtMu.Lock()
							v.wtSyncSubmitting = true
							v.wtSyncError = ""
							v.wtMu.Unlock()
							v.overlaysRev.Bump()
							go v.runWorktreeSyncAsync(snap.Session, mainWS, false, preserveDirty)
						})
					}
				})
			})
		})
	})
}

func (r *worktreeMainSyncResponse) UpToDateOrClean() bool {
	return r != nil && (r.Status == "up_to_date" || r.Status == "synced")
}
