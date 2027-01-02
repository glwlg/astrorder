package collab

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) loadIMBridge(force bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.imLoaded || p.imLoading) {
		p.mu.Unlock()
		return
	}
	p.imLoading = true
	p.imError = ""
	p.mu.Unlock()
	p.notify()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		ov, err := p.client.GetIMBridgeOverview(ctx)

		p.mu.Lock()
		p.imLoading = false
		if err != nil {
			p.imError = "加载消息通道概览失败：" + err.Error()
		} else {
			p.imLoaded = true
			p.imOverview = ov
			p.imPendingHydrate = true
			if ov.QRLogin != nil && ov.QRLogin.Status != "" && ov.QRLogin.Status != "idle" {
				cp := *ov.QRLogin
				p.imQRSession = &cp
			}
		}
		p.mu.Unlock()
		p.notify()
	}()
}

// hydrateIMFormsLocked runs on the UI thread inside drainPendingHydrations under p.mu.Lock().
func (p *Page) hydrateIMFormsLocked(ov api.IMBridgeOverview) {
	cfg := ov.Config
	if cfg == nil {
		return
	}
	settingsSrc := cfg
	if nested, ok := cfg["settings"].(map[string]any); ok && nested != nil {
		settingsSrc = nested
	}
	if v, ok := settingsSrc["default_push_channel"].(string); ok {
		p.imDefaultPushChannel = v
	} else if v, ok := cfg["default_push_channel"].(string); ok {
		p.imDefaultPushChannel = v
	}
	if v, ok := settingsSrc["default_bot_id"].(string); ok {
		p.imDefaultBotID = v
	} else if v, ok := cfg["default_bot_id"].(string); ok {
		p.imDefaultBotID = v
	}
	if v, ok := settingsSrc["default_session_key"].(string); ok {
		p.imDefaultSessionKey = v
	} else if v, ok := cfg["default_session_key"].(string); ok {
		p.imDefaultSessionKey = v
	}
	if v, ok := settingsSrc["auto_forward_images"].(bool); ok {
		p.imAutoForwardImages = v
	} else if v, ok := cfg["auto_forward_images"].(bool); ok {
		p.imAutoForwardImages = v
	}
	notif, ok := settingsSrc["notifications"].(map[string]any)
	if !ok || notif == nil {
		notif, _ = cfg["notifications"].(map[string]any)
	}
	if notif != nil {
		if v, ok := notif["enabled"].(bool); ok {
			p.imNotifyEnabled = v
		}
		if v, ok := notif["forward_approvals"].(bool); ok {
			p.imForwardApprovals = v
		}
		if v, ok := notif["forward_completions"].(bool); ok {
			p.imForwardCompletions = v
		}
		if v, ok := notif["forward_failures"].(bool); ok {
			p.imForwardFailures = v
		}
	}
	if wx, ok := cfg["wechat"].(map[string]any); ok {
		if v, ok := wx["enabled"].(bool); ok {
			p.wxEnabled = v
		}
		if v, ok := wx["mute_notifications"].(bool); ok {
			p.wxMute = v
		}
		if v, ok := wx["auto_flush_queued"].(bool); ok {
			p.wxAutoFlush = v
		}
		if v, ok := wx["base_url"].(string); ok && strings.TrimSpace(v) != "" {
			p.wxBaseURL = v
		}
		if v, ok := wx["cdn_base_url"].(string); ok && strings.TrimSpace(v) != "" {
			p.wxCDNBaseURL = v
		}
		if v, ok := wx["default_user_id"].(string); ok {
			p.wxDefaultUser = v
		}
		if list, ok := wx["allowed_users"].([]any); ok {
			p.wxAllowedUsers = joinAnyStrings(list)
		}
	}
	if dt, ok := cfg["dingtalk"].(map[string]any); ok {
		if v, ok := dt["enabled"].(bool); ok {
			p.dtEnabled = v
		}
		if v, ok := dt["mute_notifications"].(bool); ok {
			p.dtMute = v
		}
		if v, ok := dt["client_id"].(string); ok {
			p.dtClientID = v
		}
		if v, ok := dt["robot_code"].(string); ok {
			p.dtRobotCode = v
		}
		if v, ok := dt["default_target"].(string); ok {
			p.dtDefaultTarget = v
		}
		if list, ok := dt["allowed_senders"].([]any); ok {
			p.dtAllowedSenders = joinAnyStrings(list)
		}
	}
	if tg, ok := cfg["telegram"].(map[string]any); ok {
		if v, ok := tg["enabled"].(bool); ok {
			p.tgEnabled = v
		}
		if v, ok := tg["mute_notifications"].(bool); ok {
			p.tgMute = v
		}
		if v, ok := tg["api_base_url"].(string); ok && strings.TrimSpace(v) != "" {
			p.tgAPIBase = v
		}
		if v, ok := tg["proxy_url"].(string); ok {
			p.tgProxyURL = v
		}
		if v, ok := tg["default_chat_id"].(string); ok {
			p.tgDefaultChatID = v
		}
		if list, ok := tg["allowed_chat_ids"].([]any); ok {
			p.tgAllowedChats = joinAnyStrings(list)
		}
	}
}

func joinAnyStrings(items []any) string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return strings.Join(out, ", ")
}

func imChannelLabel(ch string) string {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "wechat":
		return "微信 iLink Bot"
	case "dingtalk":
		return "钉钉 Stream"
	case "telegram":
		return "Telegram Bot"
	case "all", "":
		return "全部已连通道"
	default:
		return ch
	}
}

func imChannelMeta(ch string, pal theme.Palette) (short, sub string, fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "wechat":
		if pal.Dark {
			return "微", "官方 iLink Bot", style.RGB(94, 224, 146), style.RGB(20, 52, 34)
		}
		return "微", "官方 iLink Bot", style.RGB(7, 158, 78), style.RGB(232, 248, 238)
	case "dingtalk":
		if pal.Dark {
			return "钉", "Stream 机器人", style.RGB(116, 178, 255), style.RGB(24, 42, 72)
		}
		return "钉", "Stream 机器人", style.RGB(22, 119, 255), style.RGB(235, 244, 255)
	case "telegram":
		if pal.Dark {
			return "TG", "Bot API 长轮询", style.RGB(108, 206, 248), style.RGB(20, 48, 66)
		}
		return "TG", "Bot API 长轮询", style.RGB(14, 134, 196), style.RGB(234, 247, 254)
	default:
		return "IM", "外部通道", pal.Orange, pal.OrangeSoft
	}
}

func imStateBadge(stateStr string, pal theme.Palette) (label string, fg, bg style.Color) {
	switch strings.ToLower(strings.TrimSpace(stateStr)) {
	case "connected":
		return "在线", pal.Emerald, pal.EmeraldSoft
	case "connecting":
		return "连接中", pal.Amber, pal.AmberSoft
	case "auth_expired":
		return "登录过期", pal.Red, pal.RedSoft
	case "error":
		return "异常", pal.Red, pal.RedSoft
	case "unconfigured":
		return "待配置", pal.Muted, pal.WellBg
	default:
		return "未启用", pal.Muted, pal.WellBg
	}
}

func qrStatusLabel(status string, pal theme.Palette) (string, style.Color, style.Color) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "wait", "waiting":
		return "等待微信扫码…", pal.Blue, pal.BlueSoft
	case "scaned", "scanned":
		return "已扫码，请在手机确认登录", pal.Amber, pal.AmberSoft
	case "confirmed":
		return "微信 iLink 已登录并连接", pal.Emerald, pal.EmeraldSoft
	case "expired":
		return "二维码已过期，请重新生成", pal.Red, pal.RedSoft
	case "error":
		return "扫码登录出错", pal.Red, pal.RedSoft
	default:
		return status, pal.Muted, pal.WellBg
	}
}

var imQuickCommands = []struct {
	Cmd  string
	Desc string
}{
	{"/new", "新建对话会话"},
	{"/bots", "查看专才列表"},
	{"/bind 1", "绑定指定项目"},
	{"/status", "查看运行状态"},
	{"/sessions", "切换活跃会话"},
	{"/get", "拉取最新产物"},
}

const imBridgeMaxW float32 = 1200

func imCard(pal theme.Palette, key string, fn func()) {
	ui.Column().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(18, 20), style.Gap(12), style.Radius(13), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(fn)
}

func imAccentBar(col style.Color) {
	ui.Box().Style(style.Width(3.5), style.Height(14), style.Radius(99), style.Background(col), style.NoShrink(true))
}

func imSubmitBtn(pal theme.Palette, key, iconName, label string, busy, ready bool) ui.Element {
	visualDisabled := busy || !ready
	bg := pal.Orange
	fg := pal.SubmitInk
	if visualDisabled {
		bg = pal.SubmitDisabled
		fg = pal.Subtle
	}
	attrs := []style.Attr{
		style.Height(30),
		style.Padding(0, 12),
		style.Gap(5),
		style.Align(style.Center),
		style.Radius(8),
		style.Background(bg),
		style.NoShrink(true),
	}
	if !visualDisabled {
		attrs = append(attrs,
			style.Cursor(style.CursorPointer),
			style.Hover(style.Opacity(0.92)),
		)
	}
	el := ui.ButtonBase().
		Key(key).
		Style(attrs...).
		Label(label).
		Disabled(busy)
	el.Children(func() {
		if iconName != "" {
			svgIcon(iconName, 13, fg)
		}
		ui.Text(label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
	})
	return el
}

func (p *Page) renderIMBridgeTab(pal theme.Palette, availW float32) {
	p.mu.RLock()
	ov := p.imOverview
	imErr := p.imError
	imLoading := p.imLoading
	busy := p.imActionBusy
	testRes := p.imTestResult
	testOK := p.imTestOK
	sendRes := p.imSendResult
	sendOK := p.imSendOK
	qrPolling := p.imQRPolling
	var qrSess *api.IMQRLoginSession
	if p.imQRSession != nil {
		cp := *p.imQRSession
		qrSess = &cp
	}
	qrBmp := p.imQRBitmap
	p.mu.RUnlock()

	if p.imActiveTab == "" {
		p.imActiveTab = "channels"
	}
	if p.imSelectedChannel == "" {
		p.imSelectedChannel = "wechat"
	}

	chanMap := map[string]api.IMChannelStatus{
		"wechat":   {Channel: "wechat", Label: "微信 iLink Bot", State: "unconfigured"},
		"dingtalk": {Channel: "dingtalk", Label: "钉钉 Stream", State: "unconfigured"},
		"telegram": {Channel: "telegram", Label: "Telegram Bot", State: "unconfigured"},
	}
	onlineCount := 0
	for _, ch := range ov.Channels {
		chanMap[ch.Channel] = ch
		if strings.EqualFold(ch.State, "connected") {
			onlineCount++
		}
	}

	threeColStrip := availW == 0 || availW >= 820
	wideSplit := availW == 0 || availW >= 960

	ui.Column().Key("collab-im-bridge-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg)).Children(func() {
		// === Full-Bleed Editorial Masthead with Centered MaxWidth(1200) Inner Rail ===
		ui.Column().
			Key("im-bridge-masthead").
			Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(16, 24), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				ui.Row().
					Key("im-bridge-masthead-inner").
					Style(style.Width(style.Fill), style.MaxWidth(imBridgeMaxW), style.Gap(16), style.Align(style.Center), style.Wrap(true)).
					Children(func() {
						ui.Row().Style(style.Gap(12), style.Align(style.Center), style.Grow(1), style.MinWidth(260)).Children(func() {
							ui.Box().Style(style.Width(38), style.Height(38), style.Radius(10), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
								skeuoIcon("channels", "wifi", 22, pal.Orange)
							})
							ui.Column().Style(style.Gap(3), style.Grow(1), style.MinWidth(0)).Children(func() {
								ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
									ui.Text("消息通道").Style(style.FontSize(18), style.FontWeight(750), style.TextColor(pal.Ink), style.SingleLine(true))
									onFg, onBg := pal.Muted, pal.WellBg
									if onlineCount > 0 {
										onFg, onBg = pal.Emerald, pal.EmeraldSoft
									}
									statusPill(pal, fmt.Sprintf("%d / 3 在线", onlineCount), onFg, onBg, true)
								})
								ui.Text("通过微信、钉钉或 Telegram 远程操控星序、路由专才 Bot 与接收主动推送").Style(style.FontSize(12), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							})
						})

						// 3-Segment Tab Bar + Refresh Action (aligned cleanly to right rail)
						ui.Row().Style(style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							ui.Row().Style(style.Padding(3, 3), style.Gap(3), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								tabs := []struct {
									ID    string
									Label string
									Count int
								}{
									{"channels", "通道管理", 0},
									{"routing", "路由与通知", len(ov.Bindings)},
									{"activity", "发送与日志", len(ov.RecentLogs)},
								}
								for _, tb := range tabs {
									tb := tb
									active := p.imActiveTab == tb.ID
									btnAttrs := []style.Attr{
										style.Height(28),
										style.Padding(0, 12),
										style.Gap(5),
										style.Align(style.Center),
										style.Radius(7),
										style.BorderWidth(1),
										style.Cursor(style.CursorPointer),
										style.NoShrink(true),
									}
									if active {
										btnAttrs = append(btnAttrs, style.Background(pal.CardBg), style.BorderColor(pal.BorderStrong))
									} else {
										btnAttrs = append(btnAttrs,
											style.BorderColor(style.Transparent),
											style.Hover(style.Background(pal.CardHover), style.BorderColor(style.Transparent)),
										)
									}
									btn := ui.ButtonBase().
										Key("im-tab-" + tb.ID).
										Style(btnAttrs...).
										Label(tb.Label).
										Checked(active)

									btn.Children(func() {
										fg := pal.Muted
										weight := style.Weight(550)
										if active {
											fg = pal.Ink
											weight = style.Weight(700)
										}
										ui.Text(tb.Label).Style(style.FontSize(12), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
										if tb.Count > 0 {
											ui.Box().Style(style.Padding(0, 5), style.Radius(99), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
												ui.Textf("%d", tb.Count).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(pal.Muted), style.SingleLine(true))
											})
										}
									})
									btn.OnClick(func() {
										p.imActiveTab = tb.ID
										p.bump()
									})
								}
							})

							refBtn := keycapBtn(pal, "im-bridge-refresh", "refresh", "刷新", "刷新消息通道状态与收发日志", imLoading)
							refBtn.OnClick(func() {
								p.loadIMBridge(true)
							})
						})
					})
			})

		// === Centered Scrollable Body (MaxWidth(1200) symmetrically aligned with masthead) ===
		ui.ScrollView().Key("collab-im-bridge-scroll-"+p.imActiveTab).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			ui.Column().
				Key("im-bridge-body-center").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(22, 24, 40, 24)).
				Children(func() {
					ui.Column().
						Key("im-bridge-container").
						Style(style.Width(style.Fill), style.MaxWidth(imBridgeMaxW), style.Gap(18)).
						Children(func() {
							renderErrorBanner(pal, imErr)

							if imLoading && !ov.PluginEnabled && len(ov.Channels) == 0 {
								ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
									theme.LiveSpinner(pal, 15)
									ui.Text("正在加载消息通道与路由状态…").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
								})
							}

							switch p.imActiveTab {
							case "routing":
								p.renderIMRoutingTab(pal, ov, busy, wideSplit)
							case "activity":
								p.renderIMActivityTab(pal, ov, busy, sendRes, sendOK, wideSplit)
							default:
								p.renderIMChannelsTab(pal, chanMap, ov, qrSess, qrBmp, qrPolling, busy, testRes, testOK, threeColStrip, wideSplit)
							}
						})
				})
		})
	})
}

func (p *Page) renderIMChannelsTab(
	pal theme.Palette,
	chanMap map[string]api.IMChannelStatus,
	ov api.IMBridgeOverview,
	qrSess *api.IMQRLoginSession,
	qrBmp *ui.Bitmap,
	qrPolling bool,
	busy, testRes string,
	testOK bool,
	threeColStrip bool,
	wideSplit bool,
) {
	// 1. 3-Column Equal-Width Channel Selector Strip (1:1 ImBridgePage.tsx)
	c := ui.Current()
	if threeColStrip {
		ui.Row().Key("im-channel-strip").Style(style.Width(style.Fill), style.Gap(14), style.Align(style.Stretch)).Children(func() {
			for _, id := range []string{"wechat", "dingtalk", "telegram"} {
				p.renderIMChannelSelectorCard(pal, chanMap[id], p.imSelectedChannel == id, true)
			}
		})
	} else {
		ui.Column().Key("im-channel-strip").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			for _, id := range []string{"wechat", "dingtalk", "telegram"} {
				p.renderIMChannelSelectorCard(pal, chanMap[id], p.imSelectedChannel == id, false)
			}
		})
	}

	// 2. Proportional 2-Column Main Grid (~1.5fr Inspector | ~1fr Operational Sidecards)
	renderLeftInspector := func() {
		p.renderIMChannelEditor(pal, chanMap[p.imSelectedChannel], qrSess, qrBmp, qrPolling, busy, testRes, testOK)
	}

	renderRightSidecards := func() {
		// Sidecard 1: Global Active Notifications
		imCard(pal, "im-side-notify", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				barCol := pal.Amber
				if p.imNotifyEnabled {
					barCol = pal.Emerald
				}
				imAccentBar(barCol)
				ui.Text("全局主动通知").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				notifyLbl := "已关闭"
				if p.imNotifyEnabled {
					notifyLbl = "已开启"
				}
				braunTogglePill(pal, "im-quick-notify-toggle", notifyLbl, p.imNotifyEnabled, func() {
					p.imNotifyEnabled = !p.imNotifyEnabled
					p.saveIMGlobalSettings()
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Padding(9, 11), style.Gap(6), style.Wrap(true), style.Align(style.Center), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				if p.imNotifyEnabled {
					if p.imForwardApprovals {
						statusPill(pal, "审批等待", pal.Amber, pal.AmberSoft, true)
					}
					if p.imForwardFailures {
						statusPill(pal, "任务失败", pal.Red, pal.RedSoft, true)
					}
					if p.imForwardCompletions {
						statusPill(pal, "任务完成", pal.Emerald, pal.EmeraldSoft, true)
					}
					if !p.imForwardApprovals && !p.imForwardFailures && !p.imForwardCompletions {
						ui.Text("未勾选事件提醒类型").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
					}
				} else {
					ui.Text("已关闭全局主动推送，双向对话与手动发图不受影响").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				}
			})
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
				link := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("详细策略")
				link.Children(func() {
					ui.Text("详细策略 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				link.OnClick(func() {
					p.imActiveTab = "routing"
					p.bump()
				})
			})
		})

		// Sidecard 2: Current Bindings + IM Quick Commands Grid
		imCard(pal, "im-side-bindings", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				imAccentBar(pal.Blue)
				ui.Textf("当前通道绑定 (%d)", len(ov.Bindings)).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				link := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("管理全部绑定")
				link.Children(func() {
					ui.Text("管理全部 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				link.OnClick(func() {
					p.imActiveTab = "routing"
					p.bump()
				})
			})
			if len(ov.Bindings) == 0 {
				ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					ui.Text("暂未配置显式聊天路由绑定，收到消息将走默认路由。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				})
			} else {
				limit := len(ov.Bindings)
				if limit > 3 {
					limit = 3
				}
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for _, b := range ov.Bindings[:limit] {
						disp := b.DisplayName
						if disp == "" {
							disp = b.TargetID
						}
						target := b.BotName
						if target == "" {
							target = b.SessionTitle
						}
						if target == "" {
							target = b.BotID
						}
						ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
							ui.Text(disp).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text("→ "+target).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Orange), style.SingleLine(true), style.Ellipsis("…"))
						})
					}
				})
			}

			// IM Quick Slash Commands (exact 50/50 2-column clickable copy grid)
			ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(10, 0, 0, 0), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text("IM 快捷指令（点击复制）").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Muted))
				for i := 0; i < len(imQuickCommands); i += 2 {
					ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						for j := i; j < i+2 && j < len(imQuickCommands); j++ {
							cmd := imQuickCommands[j]
							btn := ui.ButtonBase().
								Key("im-cmd-"+cmd.Cmd).
								Style(
									style.Grow(1),
									style.Basis(0),
									style.MinWidth(0),
									style.Direction(style.Vertical),
									style.Align(style.Start),
									style.Padding(8, 10),
									style.Gap(3),
									style.Radius(8),
									style.Background(pal.CanvasBg),
									style.BorderWidth(1),
									style.BorderColor(pal.Border),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.Orange)),
								).
								Label("复制指令 " + cmd.Cmd)
							btn.Children(func() {
								ui.Text(cmd.Cmd).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Orange), style.SingleLine(true))
								ui.Text(cmd.Desc).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
							})
							btn.OnClick(func() {
								if c != nil {
									c.WriteClipboard(cmd.Cmd)
								}
								p.pushToast("已复制 IM 指令："+cmd.Cmd, state.ToastSuccess)
							})
						}
					})
				}
			})
		})

		// Sidecard 3: Recent Traffic Activity
		imCard(pal, "im-side-logs", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				imAccentBar(pal.Emerald)
				ui.Text("最近收发动态").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				link := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("全部记录")
				link.Children(func() {
					ui.Text("全部记录 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				link.OnClick(func() {
					p.imActiveTab = "activity"
					p.bump()
				})
			})
			if len(ov.RecentLogs) == 0 {
				ui.Text("暂无消息通道收发记录。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			} else {
				limit := len(ov.RecentLogs)
				if limit > 4 {
					limit = 4
				}
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for _, lg := range ov.RecentLogs[:limit] {
						dirText, dirFg, dirBg := "发", pal.Orange, pal.OrangeSoft
						if strings.EqualFold(lg.Direction, "in") || strings.EqualFold(lg.Direction, "inbound") {
							dirText, dirFg, dirBg = "收", pal.Blue, pal.BlueSoft
						}
						ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
							ui.Box().Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(dirBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
								ui.Text(dirText).Style(style.FontSize(10), style.FontWeight(750), style.TextColor(dirFg))
							})
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
								ui.Text(lg.Summary).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(imChannelLabel(lg.Channel)+" · "+compactTime(lg.Timestamp)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true))
							})
						})
					}
				})
			}
		})
	}

	if wideSplit {
		ui.Row().Key("im-channels-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("im-channels-left").Style(style.Grow(15), style.Basis(0), style.MinWidth(0), style.Gap(16)).Children(renderLeftInspector)
			ui.Column().Key("im-channels-right").Style(style.Grow(10), style.Basis(0), style.MinWidth(300), style.Gap(16)).Children(renderRightSidecards)
		})
	} else {
		ui.Column().Key("im-channels-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			renderLeftInspector()
			renderRightSidecards()
		})
	}
}

func (p *Page) renderIMChannelSelectorCard(pal theme.Palette, ch api.IMChannelStatus, selected bool, equalRow bool) {
	lbl, fg, bg := imStateBadge(ch.State, pal)
	short, sub, chFg, chBg := imChannelMeta(ch.Channel, pal)
	title := ch.Label
	if title == "" {
		title = imChannelLabel(ch.Channel)
	}
	cardBorder := pal.Border
	var borderW float32 = 1
	cardBg := pal.CardBg
	if selected {
		cardBorder = pal.Orange
		borderW = 1.5
		cardBg = pal.SelectedBg
	}

	cardAttrs := []style.Attr{
		style.Direction(style.Vertical),
		style.Align(style.Start),
		style.Justify(style.SpaceBetween),
		style.Padding(14, 16),
		style.Gap(10),
		style.Radius(12),
		style.Background(cardBg),
		style.BorderWidth(borderW),
		style.BorderColor(cardBorder),
		style.Cursor(style.CursorPointer),
	}
	if equalRow {
		cardAttrs = append(cardAttrs, style.Grow(1), style.Basis(0), style.MinWidth(0))
	} else {
		cardAttrs = append(cardAttrs, style.Width(style.Fill))
	}
	if !selected {
		cardAttrs = append(cardAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
	}

	card := ui.ButtonBase().
		Key("im-channel-card-" + ch.Channel).
		Style(cardAttrs...).
		Label("选择通道 " + title)
	card.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(34), style.Height(34), style.Radius(9), style.Background(chBg), style.BorderWidth(1), style.BorderColor(chFg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(short).Style(style.FontSize(13), style.FontWeight(800), style.TextColor(chFg), style.SingleLine(true))
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(title).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
				ui.Text(sub).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
			})
			statusPill(pal, lbl, fg, bg, true)
		})

		var meta []string
		if ch.AccountLabel != "" {
			meta = append(meta, ch.AccountLabel)
		}
		if ch.Channel == "wechat" && ch.ContextPrimed {
			meta = append(meta, "推送上下文已激活")
		} else if ch.DefaultTarget != "" {
			meta = append(meta, "目标 "+ch.DefaultTarget)
		}
		if ch.PendingPushes > 0 {
			meta = append(meta, fmt.Sprintf("待补发 %d", ch.PendingPushes))
		}
		if len(meta) == 0 {
			if ch.StatusDetail != "" {
				meta = append(meta, ch.StatusDetail)
			} else if ch.SecretSet {
				meta = append(meta, "凭据 "+ch.MaskedSecret)
			} else {
				meta = append(meta, "尚未配置连接凭据")
			}
		}

		ui.Row().
			Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				if selected {
					ui.Text("当前查看").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Orange), style.NoShrink(true))
				} else {
					ui.Text("配置 →").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle), style.NoShrink(true))
				}
			})
	})
	card.OnClick(func() {
		p.imSelectedChannel = ch.Channel
		p.mu.Lock()
		p.imTestResult = ""
		p.mu.Unlock()
		p.bump()
	})
}

func (p *Page) renderIMChannelEditor(pal theme.Palette, ch api.IMChannelStatus, qrSess *api.IMQRLoginSession, qrBmp *ui.Bitmap, qrPolling bool, busy, testRes string, testOK bool) {
	short, sub, chFg, chBg := imChannelMeta(ch.Channel, pal)
	lbl, fg, bg := imStateBadge(ch.State, pal)

	imCard(pal, "im-channel-editor-"+ch.Channel, func() {
		// Inspector Header
		ui.Row().Style(style.Width(style.Fill), style.Padding(0, 0, 12, 0), style.Gap(10), style.Align(style.Center), style.Wrap(true), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Box().Style(style.Width(36), style.Height(36), style.Radius(9), style.Background(chBg), style.BorderWidth(1), style.BorderColor(chFg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
				ui.Text(short).Style(style.FontSize(13), style.FontWeight(800), style.TextColor(chFg), style.SingleLine(true))
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(160), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
					ui.Text(imChannelLabel(ch.Channel)).Style(style.FontSize(15), style.FontWeight(750), style.TextColor(pal.Ink))
					statusPill(pal, lbl, fg, bg, true)
				})
				ui.Text(sub).Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			})

			if ch.Channel == "dingtalk" || ch.Channel == "telegram" {
				testBtn := keycapBtn(pal, "im-test-channel-"+ch.Channel, "bolt", "测试连接", "校验当前通道鉴权与连通性", busy != "")
				testBtn.OnClick(func() {
					p.testIMChannel(ch.Channel)
				})
			}
			reconnBtn := keycapBtn(pal, "im-reconnect-channel-"+ch.Channel, "refresh", "重连", "重新建立通道长连接 / 轮询", busy != "")
			reconnBtn.OnClick(func() {
				p.reconnectIMChannel(ch.Channel)
			})
		})

		renderInfoBanner(pal, testOK, testRes)

		// Recessed Telemetry Well (1:1 ImBridgePage.tsx)
		ui.Row().
			Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(10), style.Align(style.Center), style.Wrap(true), style.Radius(10), style.Background(pal.SidebarBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				theme.StatusDot(fg, 8)
				detail := ch.StatusDetail
				if detail == "" {
					if ch.State == "connected" {
						detail = "长连接保活正常，可实时收发消息"
					} else {
						detail = "请完善下方凭据或扫码登录后保存配置"
					}
				}
				ui.Text(detail).Style(style.FontSize(12.5), style.FontWeight(550), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(180))
				if ch.AccountLabel != "" {
					ui.Box().Style(style.Padding(2, 8), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
						ui.Text(ch.AccountLabel).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
					})
				}
				if ch.Channel == "wechat" {
					if ch.ContextPrimed {
						statusPill(pal, "主动推送上下文已激活", pal.Emerald, pal.EmeraldSoft, false)
					} else {
						statusPill(pal, "待激活推送上下文", pal.Amber, pal.AmberSoft, false)
					}
				}
			})

		switch ch.Channel {
		case "wechat":
			p.renderWeChatEditorFields(pal, qrSess, qrBmp, qrPolling, busy)
		case "dingtalk":
			p.renderDingTalkEditorFields(pal, ch)
		case "telegram":
			p.renderTelegramEditorFields(pal, ch)
		}

		// Inspector Footer
		ui.Row().
			Style(style.Width(style.Fill), style.Padding(12, 0, 0, 0), style.Gap(10), style.Align(style.Center), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Text("修改凭据或白名单后点击保存，通道将在后台热重启。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.Grow(1))
				saveBtn := primaryBtn(pal, "im-save-channel-"+ch.Channel, "check", "保存通道配置", busy != "")
				saveBtn.OnClick(func() {
					p.saveIMChannelConfig(ch.Channel)
				})
			})
	})
}

func (p *Page) renderWeChatEditorFields(pal theme.Palette, qrSess *api.IMQRLoginSession, qrBmp *ui.Bitmap, qrPolling bool, busy string) {
	// WeChat official iLink Bot QR Studio
	ui.Column().
		Key("wx-qr-login-panel").
		Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(10), style.Radius(10), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				svgIcon("sparkle", 14.5, pal.Emerald)
				ui.Text("微信官方 iLink Bot 扫码登录").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink))
				if qrPolling {
					theme.LiveSpinner(pal, 12)
					ui.Text("实时轮询中…").Style(style.FontSize(11), style.TextColor(pal.Blue))
				}
				ui.Box().Style(style.Grow(1))

				startQR := primaryBtn(pal, "wx-start-qr-btn", "bolt", "扫码登录", busy == "wx-qr")
				startQR.OnClick(func() {
					p.startWeChatQR()
				})
				pollQR := keycapBtn(pal, "wx-poll-qr-btn", "refresh", "刷新扫码状态", "立即查询微信二维码确认状态", busy == "wx-qr")
				pollQR.OnClick(func() {
					p.pollWeChatQRStatusOnce()
				})
			})

			if qrSess != nil {
				lbl, fg, bg := qrStatusLabel(qrSess.Status, pal)
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Wrap(true)).Children(func() {
					if qrBmp != nil {
						ui.Image(qrBmp).Style(style.Width(128), style.Height(128), style.Radius(8), style.BorderWidth(1), style.BorderColor(pal.Border))
					} else {
						ui.Column().
							Style(style.Width(108), style.Height(108), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong), style.Align(style.Center), style.Justify(style.Center), style.Padding(8), style.Gap(4)).
							Children(func() {
								svgIcon("wifi", 22, fg)
								ui.Text("iLink QR").Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Ink))
								if qrSess.ID != "" {
									ui.Text(qrSess.ID).Style(style.Font("monospace"), style.FontSize(9.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
								}
							})
					}

					ui.Column().Style(style.Grow(1), style.MinWidth(200), style.Gap(5)).Children(func() {
						ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							statusPill(pal, lbl, fg, bg, true)
							if qrSess.BotID != "" {
								ui.Text("BotID: "+qrSess.BotID).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))
							}
						})
						if qrSess.Message != "" {
							ui.Text(qrSess.Message).Style(style.FontSize(12), style.TextColor(pal.Ink))
						}
						if qrSess.QRContent != "" {
							ui.Box().Style(style.Padding(6, 8), style.Radius(6), style.Background(pal.CodeBg), style.BorderWidth(1), style.BorderColor(pal.CodeBorder)).Children(func() {
								ui.Text(qrSess.QRContent).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted)).Selectable()
							})
						}
						if qrSess.Error != "" {
							ui.Text(qrSess.Error).Style(style.FontSize(11.5), style.TextColor(pal.Red))
						}
					})
				})
			} else {
				ui.Text("点击「扫码登录」获取微信 iLink 官方登录二维码；扫码确认后在微信向机器人发送任意消息即可激活主动推送。").
					Style(style.FontSize(11.5), style.TextColor(pal.Muted))
			}
		})

	// Structured toggles
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		braunTogglePill(pal, "wx-toggle-enabled", "启用微信通道", p.wxEnabled, func() {
			p.wxEnabled = !p.wxEnabled
			p.bump()
		})
		braunTogglePill(pal, "wx-toggle-autoflush", "上线自动补发队列", p.wxAutoFlush, func() {
			p.wxAutoFlush = !p.wxAutoFlush
			p.bump()
		})
		braunTogglePill(pal, "wx-toggle-mute", "静音通知推送", p.wxMute, func() {
			p.wxMute = !p.wxMute
			p.bump()
		})
	})

	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
			p.braunTextField(pal, "wx-default-user", "默认接收用户 ID", "微信 user_id（可选）", &p.wxDefaultUser, false)
		})
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
			p.braunTextField(pal, "wx-allowed-users", "白名单用户（逗号分隔）", "留空表示仅当前扫码账号", &p.wxAllowedUsers, false)
		})
	})

	// Collapsible Advanced Disclosure
	p.renderIMAdvancedDisclosure(pal, "wechat", func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
				p.braunTextField(pal, "wx-base-url", "iLink API 地址", "https://ilinkai.weixin.qq.com", &p.wxBaseURL, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
				p.braunTextField(pal, "wx-cdn-base-url", "CDN 附件地址", "https://novac2c.cdn.weixin.qq.com/c2c", &p.wxCDNBaseURL, false)
			})
		})
	})
}

func (p *Page) renderDingTalkEditorFields(pal theme.Palette, ch api.IMChannelStatus) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
		braunTogglePill(pal, "dt-toggle-enabled", "启用钉钉 Stream 通道", p.dtEnabled, func() {
			p.dtEnabled = !p.dtEnabled
			p.bump()
		})
		braunTogglePill(pal, "dt-toggle-mute", "静音通知推送", p.dtMute, func() {
			p.dtMute = !p.dtMute
			p.bump()
		})
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
			p.braunTextField(pal, "dt-client-id", "Client ID (AppKey)", "dingxxxxxxxx", &p.dtClientID, false)
		})
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
			ph := "输入 Client Secret（留空保持不变）"
			if ch.MaskedSecret != "" {
				ph = "已配置: " + ch.MaskedSecret
			}
			p.braunTextField(pal, "dt-client-secret", "Client Secret", ph, &p.dtClientSecret, true)
		})
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(160)).Children(func() {
			p.braunTextField(pal, "dt-robot-code", "Robot Code", "机器人编码", &p.dtRobotCode, false)
		})
	})
	p.renderIMAdvancedDisclosure(pal, "dingtalk", func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
				p.braunTextField(pal, "dt-default-target", "默认推送目标 (Conversation / Staff ID)", "openConversationId 或 userId", &p.dtDefaultTarget, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
				p.braunTextField(pal, "dt-allowed-senders", "白名单发送者（逗号分隔）", "留空仅允许默认目标/已绑定私聊，填 * 允许全部", &p.dtAllowedSenders, false)
			})
		})
	})
}

func (p *Page) renderTelegramEditorFields(pal theme.Palette, ch api.IMChannelStatus) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true)).Children(func() {
		braunTogglePill(pal, "tg-toggle-enabled", "启用 Telegram Bot 通道", p.tgEnabled, func() {
			p.tgEnabled = !p.tgEnabled
			p.bump()
		})
		braunTogglePill(pal, "tg-toggle-mute", "静音通知推送", p.tgMute, func() {
			p.tgMute = !p.tgMute
			p.bump()
		})
	})
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
			ph := "123456:ABC-DEF...（留空保持不变）"
			if ch.MaskedSecret != "" {
				ph = "已配置: " + ch.MaskedSecret
			}
			p.braunTextField(pal, "tg-bot-token", "Bot Token", ph, &p.tgBotToken, true)
		})
		ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
			p.braunTextField(pal, "tg-default-chat", "默认 Chat ID", "例如：123456789", &p.tgDefaultChatID, false)
		})
	})
	p.renderIMAdvancedDisclosure(pal, "telegram", func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
				p.braunTextField(pal, "tg-api-base", "API Base URL", "https://api.telegram.org", &p.tgAPIBase, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
				p.braunTextField(pal, "tg-proxy-url", "代理地址（可选）", "http://127.0.0.1:7890", &p.tgProxyURL, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
				p.braunTextField(pal, "tg-allowed-chats", "白名单 Chat IDs（逗号分隔）", "留空仅允许默认目标/已绑定私聊，填 * 允许全部", &p.tgAllowedChats, false)
			})
		})
	})
}

func (p *Page) renderIMAdvancedDisclosure(pal theme.Palette, ch string, body func()) {
	open := p.imShowAdvanced[ch]
	toggle := ui.ButtonBase().
		Key("im-adv-toggle-"+ch).
		Style(
			style.Width(style.Fill),
			style.Height(28),
			style.Padding(0, 6),
			style.Gap(6),
			style.Align(style.Center),
			style.Justify(style.Start),
			style.Radius(7),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(pal.CardHover)),
		).
		Label("高级配置 " + ch)
	toggle.Children(func() {
		ic := "chevron-right"
		if open {
			ic = "chevron-down"
		}
		svgIcon(ic, 12.5, pal.Subtle)
		ui.Text("高级配置（代理 / API 地址 / 白名单）").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Muted))
	})
	toggle.OnClick(func() {
		if p.imShowAdvanced == nil {
			p.imShowAdvanced = make(map[string]bool)
		}
		p.imShowAdvanced[ch] = !open
		p.bump()
	})
	if open {
		ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(10), style.Radius(9), style.Background(pal.SidebarBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(body)
	}
}

func (p *Page) renderIMRoutingTab(pal theme.Palette, ov api.IMBridgeOverview, busy string, wideSplit bool) {
	renderLeftPolicy := func() {
		imCard(pal, "im-global-routing-policy", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				imAccentBar(pal.Orange)
				ui.Text("默认路由与主动提醒策略").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
					ui.Text("默认推送通道:").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Muted))
					for _, opt := range []struct{ ID, Label string }{
						{"", "自动"},
						{"wechat", "微信"},
						{"dingtalk", "钉钉"},
						{"telegram", "Telegram"},
					} {
						opt := opt
						sel := p.imDefaultPushChannel == opt.ID
						bg, border, fg := pal.CanvasBg, pal.Border, pal.Muted
						if sel {
							bg, border, fg = pal.OrangeSoft, pal.Orange, pal.Orange
						}
						btn := ui.ButtonBase().
							Key("im-def-ch-"+opt.ID).
							Style(style.Height(26), style.Padding(0, 10), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Label("默认通道 " + opt.Label)
						btn.Children(func() {
							ui.Text(opt.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
						})
						btn.OnClick(func() {
							p.imDefaultPushChannel = opt.ID
							p.bump()
						})
					}
				})
				p.braunTextField(pal, "im-def-bot", "默认归属 Bot ID", "未绑定聊天的默认承接专才 Bot", &p.imDefaultBotID, false)
				p.braunTextField(pal, "im-def-sess", "默认会话 Key", "agent::session（可选）", &p.imDefaultSessionKey, false)
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(10, 0, 0, 0), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
				ui.Text("事件推送开关").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Muted))
				ui.Row().Style(style.Gap(8), style.Wrap(true)).Children(func() {
					braunTogglePill(pal, "im-pol-notify", "启用主动通知", p.imNotifyEnabled, func() {
						p.imNotifyEnabled = !p.imNotifyEnabled
						p.bump()
					})
					braunTogglePill(pal, "im-pol-img", "自动转发图片", p.imAutoForwardImages, func() {
						p.imAutoForwardImages = !p.imAutoForwardImages
						p.bump()
					})
					braunTogglePill(pal, "im-pol-appr", "转发审批等待", p.imForwardApprovals, func() {
						p.imForwardApprovals = !p.imForwardApprovals
						p.bump()
					})
					braunTogglePill(pal, "im-pol-fail", "转发失败告警", p.imForwardFailures, func() {
						p.imForwardFailures = !p.imForwardFailures
						p.bump()
					})
					braunTogglePill(pal, "im-pol-done", "转发完成通知", p.imForwardCompletions, func() {
						p.imForwardCompletions = !p.imForwardCompletions
						p.bump()
					})
				})
			})
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.Gap(10), style.Align(style.Center), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					ui.Text("保存全局默认路由与主动提醒开关，重启后保持生效。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.Grow(1))
					saveSettingsBtn := primaryBtn(pal, "im-save-settings", "check", "保存全局设置", busy == "save-settings")
					saveSettingsBtn.OnClick(func() {
						p.saveIMGlobalSettings()
					})
				})
		})
	}

	renderRightBindings := func() {
		p.renderIMBindingsCard(pal, ov.Bindings, ov.Targets, busy)
	}

	if wideSplit {
		ui.Row().Key("im-routing-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("im-routing-left").Style(style.Grow(10), style.Basis(0), style.MinWidth(0)).Children(renderLeftPolicy)
			ui.Column().Key("im-routing-right").Style(style.Grow(12), style.Basis(0), style.MinWidth(0)).Children(renderRightBindings)
		})
	} else {
		ui.Column().Key("im-routing-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			renderLeftPolicy()
			renderRightBindings()
		})
	}
}

func (p *Page) renderIMActivityTab(pal theme.Palette, ov api.IMBridgeOverview, busy, sendRes string, sendOK bool, wideSplit bool) {
	if wideSplit {
		ui.Row().Key("im-activity-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("im-activity-left").Style(style.Grow(12), style.Basis(0), style.MinWidth(0)).Children(func() {
				p.renderIMQuickPushCard(pal, ov.Targets, busy, sendRes, sendOK)
			})
			ui.Column().Key("im-activity-right").Style(style.Grow(10), style.Basis(0), style.MinWidth(0)).Children(func() {
				p.renderIMLogsCard(pal, ov.RecentLogs)
			})
		})
	} else {
		ui.Column().Key("im-activity-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			p.renderIMQuickPushCard(pal, ov.Targets, busy, sendRes, sendOK)
			p.renderIMLogsCard(pal, ov.RecentLogs)
		})
	}
}

func (p *Page) renderIMBindingsCard(pal theme.Palette, bindings []api.IMChatBinding, targets []api.IMKnownTarget, busy string) {
	imCard(pal, "im-bindings-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			imAccentBar(pal.Blue)
			ui.Textf("IM 聊天 ↔ Bot（项目）绑定 (%d)", len(bindings)).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Box().Style(style.Grow(1))
			ui.Text("将外部 IM 会话精准路由至指定专才 Bot 或固定会话").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
		})

		if len(bindings) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text("暂无显式路由绑定。可在下方新增 IM 目标与 Bot/会话的映射关系。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
			})
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Radius(9), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Padding(7, 12), style.Gap(10), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
					ui.Text("通道").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Muted), style.Width(96))
					ui.Text("目标接收方").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Muted), style.Grow(1))
					ui.Text("绑定 Bot / 会话").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Muted), style.Grow(1))
					ui.Text("操作").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Muted), style.Width(78))
				})
				for i, b := range bindings {
					b := b
					rowBg := pal.CardBg
					if i%2 == 1 {
						rowBg = pal.CanvasBg
					}
					ui.Row().
						Key("im-binding-row-"+b.Key).
						Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(10), style.Align(style.Center), style.Background(rowBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).
						Children(func() {
							ui.Box().Style(style.Width(96)).Children(func() {
								statusPill(pal, imChannelLabel(b.Channel), pal.Blue, pal.BlueSoft, false)
							})
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
								disp := b.DisplayName
								if disp == "" {
									disp = b.TargetID
								}
								ui.Text(disp).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
								ui.Text(b.TargetID).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
							})
							ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(6), style.Align(style.Center)).Children(func() {
								targetLbl := b.BotName
								if targetLbl == "" {
									targetLbl = b.BotID
								}
								if b.SessionTitle != "" {
									if targetLbl != "" {
										targetLbl += " · "
									}
									targetLbl += b.SessionTitle
								} else if b.SessionKey != "" {
									if targetLbl != "" {
										targetLbl += " · "
									}
									targetLbl += b.SessionKey
								}
								if targetLbl == "" {
									targetLbl = "(默认路由)"
								}
								ui.Text(targetLbl).Style(style.FontSize(12), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if aid, sid, ok := parseScopeKey(b.SessionKey); ok {
									jump := ui.ButtonBase().
										Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.WellBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
										Label("打开绑定会话 " + b.Key)
									jump.Children(func() {
										ui.Text("跳转").Style(style.FontSize(10.5), style.TextColor(pal.Orange), style.SingleLine(true))
									})
									jump.OnClick(func() {
										p.openSession(aid, sid)
									})
								}
							})
							ui.Box().Style(style.Width(78)).Children(func() {
								del := dangerBtn(pal, "im-del-binding-"+b.Key, "trash", "解绑", busy != "")
								del.Label("删除绑定 " + b.Key)
								del.OnClick(func() {
									p.deleteIMBinding(b.Key)
								})
							})
						})
				}
			})
		}

		// Upsert binding form
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(9), style.Background(pal.SidebarBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("新增 / 更新绑定:").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
					for _, chID := range []string{"wechat", "dingtalk", "telegram"} {
						chID := chID
						sel := p.bindChannel == chID
						bg, border, fg := pal.CardBg, pal.Border, pal.Muted
						if sel {
							bg, border, fg = pal.OrangeSoft, pal.Orange, pal.Orange
						}
						btn := ui.ButtonBase().
							Key("im-bind-ch-"+chID).
							Style(style.Height(24), style.Padding(0, 9), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Label("绑定通道 " + chID)
						btn.Children(func() {
							ui.Text(imChannelLabel(chID)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
						})
						btn.OnClick(func() {
							p.bindChannel = chID
							p.bump()
						})
					}

					ui.Box().Style(style.Grow(1))
					// Bind Mode pills: Bot vs Fixed Session
					for _, bm := range []struct{ ID, Label string }{
						{"bot", "绑定 Bot"},
						{"session", "固定单个会话"},
					} {
						bm := bm
						sel := p.bindMode == bm.ID
						bg, border, fg := pal.WellBg, pal.Border, pal.Muted
						if sel {
							bg, border, fg = pal.CardBg, pal.Orange, pal.Orange
						}
						btn := ui.ButtonBase().
							Key("im-bind-mode-"+bm.ID).
							Style(style.Height(24), style.Padding(0, 8), style.Radius(6), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Label(bm.Label)
						btn.Children(func() {
							ui.Text(bm.Label).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
						})
						btn.OnClick(func() {
							p.bindMode = bm.ID
							p.bump()
						})
					}
				})

				if len(targets) > 0 {
					ui.Row().Style(style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						ui.Text("已识别的联系目标:").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						limit := len(targets)
						if limit > 6 {
							limit = 6
						}
						for _, t := range targets[:limit] {
							t := t
							lbl := t.DisplayName
							if lbl == "" {
								lbl = t.TargetID
							}
							chip := ui.ButtonBase().
								Key("im-known-target-"+t.Channel+"-"+t.TargetID).
								Style(style.Height(22), style.Padding(0, 7), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
								Label("选用目标 " + lbl)
							chip.Children(func() {
								ui.Text(lbl).Style(style.FontSize(10.5), style.TextColor(pal.Ink), style.SingleLine(true))
							})
							chip.OnClick(func() {
								p.bindChannel = t.Channel
								p.setStrField("im-bind-target-input", &p.bindTargetID, t.TargetID)
								p.bump()
							})
						}
					})
				}

				bindTargetSig := p.strSig("im-bind-target-input", &p.bindTargetID)
				isSessionBind := strings.EqualFold(strings.TrimSpace(p.bindMode), "session")
				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End), style.Wrap(true)).Children(func() {
					ui.Box().Style(style.Grow(1), style.MinWidth(160)).Children(func() {
						p.braunTextField(pal, "im-bind-target-input", "目标 ID (Chat/User ID) *", "例如：chat-12345", &p.bindTargetID, false)
					})
					if !isSessionBind {
						ui.Box().Style(style.Grow(1), style.MinWidth(150)).Children(func() {
							p.braunTextField(pal, "im-bind-bot-input", "绑定 Bot ID *", "bot-1", &p.bindBotID, false)
						})
					} else {
						ui.Box().Style(style.Grow(1), style.MinWidth(170)).Children(func() {
							p.braunTextField(pal, "im-bind-session-input", "绑定 Session Key *", "agent::session", &p.bindSessionKey, false)
						})
					}
					ui.Dynamic(func() {
						targetVal := bindTargetSig.Get()
						saveBind := imSubmitBtn(pal, "im-bind-submit", "plus", "保存绑定", busy != "", strings.TrimSpace(targetVal) != "")
						saveBind.OnClick(func() {
							p.upsertIMBinding()
						})
					})
				})
			})
	})
}

func (p *Page) renderIMQuickPushCard(pal theme.Palette, targets []api.IMKnownTarget, busy, sendRes string, sendOK bool) {
	c := ui.Current()
	imCard(pal, "im-quick-push-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			imAccentBar(pal.Orange)
			ui.Text("快捷发送测试").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Box().Style(style.Grow(1))
			ui.Text("直连 IM Bridge 将文本、图片或文件推送到外部聊天").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
		})

		renderInfoBanner(pal, sendOK, sendRes)

		// 4-Mode Segmented Track (1:1 ImBridgePage.tsx)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
				for _, m := range []struct{ ID, Label string }{
					{"text", "发文字"},
					{"image", "发图片"},
					{"file", "发文件"},
					{"qr", "链接转码"},
				} {
					m := m
					sel := p.pushMode == m.ID || (p.pushMode == "" && m.ID == "text")
					mbAttrs := []style.Attr{
						style.Height(25),
						style.Padding(0, 10),
						style.Radius(6),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					}
					fg := pal.Muted
					if sel {
						mbAttrs = append(mbAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
						fg = pal.Ink
					}
					mb := ui.ButtonBase().Key("im-push-mode-" + m.ID).Style(mbAttrs...).Label("发送模式 " + m.Label)
					mb.Children(func() {
						ui.Text(m.Label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
					})
					mb.OnClick(func() {
						p.pushMode = m.ID
						p.bump()
					})
				}
			})

			ui.Box().Style(style.Grow(1))

			// Push channel selector
			for _, opt := range []struct{ ID, Label string }{
				{"all", "全部已连通道"},
				{"wechat", "微信"},
				{"dingtalk", "钉钉"},
				{"telegram", "Telegram"},
			} {
				opt := opt
				sel := (p.pushChannel == "" && opt.ID == "all") || p.pushChannel == opt.ID
				bg, border, fg := pal.CanvasBg, pal.Border, pal.Muted
				if sel {
					bg, border, fg = pal.OrangeSoft, pal.Orange, pal.Orange
				}
				btn := ui.ButtonBase().
					Key("im-push-ch-"+opt.ID).
					Style(style.Height(25), style.Padding(0, 9), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
					Label("推送通道 " + opt.Label)
				btn.Children(func() {
					ui.Text(opt.Label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
				})
				btn.OnClick(func() {
					p.pushChannel = opt.ID
					p.bump()
				})
			}
		})

		mode := strings.ToLower(strings.TrimSpace(p.pushMode))
		if mode == "" {
			mode = "text"
		}
		pushAttSig := p.strSig("im-push-att-input", &p.pushAttachmentID)
		pushTextSig := p.strSig("im-push-text-input", &p.pushText)
		pushQRSig := p.strSig("im-push-qr-input", &p.pushQRContent)

		attLabel := "附件 ID / 文件标识（可选）"
		attPlaceholder := "例如：att-001"
		textLabel := "推送消息内容"
		textPlaceholder := "输入要发送到外部 IM 的文本通知、链接或文件说明…"
		switch mode {
		case "image":
			attLabel = "图片附件 ID / 本地路径 / URL *"
			attPlaceholder = "att-001、/path/shot.png 或 https://..."
			textLabel = "图片附言（可选）"
			textPlaceholder = "输入随图发送的说明文案…"
		case "file":
			attLabel = "文件附件 ID / 工作区路径 *"
			attPlaceholder = "att-001 或 ./dist/report.pdf"
			textLabel = "文件说明（可选）"
			textPlaceholder = "输入随文件发送的备注说明…"
		}

		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(160)).Children(func() {
				p.braunTextField(pal, "im-push-target-input", "目标接收人 / 群 ID（可选）", "留空使用通道默认目标", &p.pushTarget, false)
			})
			if mode != "qr" {
				ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(160)).Children(func() {
					p.braunTextField(pal, "im-push-att-input", attLabel, attPlaceholder, &p.pushAttachmentID, false)
				})
			}
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(160)).Children(func() {
				p.braunTextField(pal, "im-push-sess-input", "关联会话 Key（可选）", "agent::session", &p.pushSessionKey, false)
			})
		})

		if mode == "qr" {
			p.braunTextField(pal, "im-push-qr-input", "二维码链接 / 文本内容 *", "https://example.com 或任意要生成二维码的文本", &p.pushQRContent, false)
			p.braunTextField(pal, "im-push-caption-input", "二维码说明文案（可选）", "扫码查看预览链接", &p.pushCaption, false)
		} else {
			p.braunTextArea(pal, "im-push-text-input", textLabel, textPlaceholder, &p.pushText, 76, 150, false)
		}

		cliHint := "aoa im send --channel " + func() string {
			if p.pushChannel == "" || p.pushChannel == "all" {
				return "wechat"
			}
			return p.pushChannel
		}() + ` --text "任务执行完毕"`
		ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.LCDBg)).Children(func() {
			ui.Text(cliHint).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.LCDInk), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
			cp := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("复制推送命令")
			cp.Children(func() { svgIcon("copy", 12, pal.LCDInk) })
			cp.OnClick(func() {
				if c != nil {
					c.WriteClipboard(cliHint)
				}
				p.pushToast("已复制 CLI 推送命令", state.ToastSuccess)
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				txt := pushTextSig.Get()
				att := pushAttSig.Get()
				qr := pushQRSig.Get()
				canSend := strings.TrimSpace(txt) != "" || strings.TrimSpace(att) != ""
				switch mode {
				case "qr":
					canSend = strings.TrimSpace(qr) != "" || strings.TrimSpace(txt) != ""
				case "image", "file":
					canSend = strings.TrimSpace(att) != ""
				}
				sendBtn := imSubmitBtn(pal, "im-push-send-btn", "send", "立即推送", busy == "send", canSend)
				sendBtn.OnClick(func() {
					p.sendIMMessage()
				})
			})
		})
	})
}

func (p *Page) renderIMLogsCard(pal theme.Palette, logs []api.IMMessageLogEntry) {
	imCard(pal, "im-logs-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			imAccentBar(pal.Emerald)
			ui.Textf("最近收发与推送记录 (%d)", len(logs)).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
		})
		if len(logs) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Padding(16, 12), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text("暂无消息收发日志。触发测试推送或从外部 IM 发消息后将实时记录。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
			})
			return
		}
		limit := len(logs)
		if limit > 15 {
			limit = 15
		}
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for _, lg := range logs[:limit] {
				fg, bg := pal.Emerald, pal.EmeraldSoft
				if lg.Error != "" || strings.EqualFold(lg.Status, "failed") || strings.EqualFold(lg.Status, "error") {
					fg, bg = pal.Red, pal.RedSoft
				} else if strings.EqualFold(lg.Status, "queued") {
					fg, bg = pal.Amber, pal.AmberSoft
				}
				dirText, dirFg, dirBg := "发", pal.Orange, pal.OrangeSoft
				if strings.EqualFold(lg.Direction, "in") || strings.EqualFold(lg.Direction, "inbound") {
					dirText, dirFg, dirBg = "收", pal.Blue, pal.BlueSoft
				}
				ui.Row().
					Key("im-log-"+lg.ID).
					Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
					Children(func() {
						ui.Box().Style(style.Width(22), style.Height(22), style.Radius(6), style.Background(dirBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
							ui.Text(dirText).Style(style.FontSize(10.5), style.FontWeight(750), style.TextColor(dirFg))
						})
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(lg.Summary).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
							ui.Text(imChannelLabel(lg.Channel)+" · "+lg.TargetID).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
						})
						statusPill(pal, lg.Status, fg, bg, false)
						if lg.Timestamp != "" {
							ui.Text(compactTime(lg.Timestamp)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoShrink(true))
						}
					})
			}
		})
	})
}

// --- IM Bridge API Mutations & QR Live Polling ---

func (p *Page) startWeChatQR() {
	if p.client == nil {
		return
	}
	baseURL := strings.TrimSpace(p.wxBaseURL)
	p.stopWeChatQRPolling()

	p.mu.Lock()
	p.imActionBusy = "wx-qr"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		sess, err := p.client.StartIMBridgeWeChatQR(ctx, baseURL)
		p.mu.Lock()
		p.imActionBusy = ""
		if err != nil {
			p.imError = "获取微信登录二维码失败：" + err.Error()
		} else {
			cp := sess
			p.imQRSession = &cp
			p.imError = ""
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("获取二维码失败："+err.Error(), state.ToastError)
			p.notify()
			return
		}
		p.pushToast("已生成微信 iLink 登录二维码，请扫码确认", state.ToastInfo)
		if sess.QRImageURL != "" {
			p.fetchQRBitmapAsync(sess.QRImageURL)
		}
		p.notify()
		st := strings.ToLower(strings.TrimSpace(sess.Status))
		if st == "wait" || st == "waiting" || st == "scaned" || st == "scanned" {
			p.startWeChatQRPolling()
		}
	}()
}

func (p *Page) pollWeChatQRStatusOnce() {
	if p.client == nil {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		sess, err := p.client.GetIMBridgeWeChatQRStatus(ctx)
		if err != nil {
			p.pushToast("查询扫码状态失败："+err.Error(), state.ToastError)
			return
		}
		p.applyQRSessionUpdate(sess)
	}()
}

func (p *Page) startWeChatQRPolling() {
	p.stopWeChatQRPolling()
	pollCtx, cancel := context.WithCancel(context.Background())

	p.mu.Lock()
	p.imQRCancel = cancel
	p.imQRPolling = true
	p.mu.Unlock()
	p.notify()

	go func() {
		defer func() {
			p.mu.Lock()
			p.imQRPolling = false
			p.mu.Unlock()
			p.notify()
		}()
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 60; i++ {
			select {
			case <-pollCtx.Done():
				return
			case <-ticker.C:
				reqCtx, reqCancel := context.WithTimeout(pollCtx, 8*time.Second)
				sess, err := p.client.GetIMBridgeWeChatQRStatus(reqCtx)
				reqCancel()
				if err != nil {
					continue
				}
				done := p.applyQRSessionUpdate(sess)
				if done {
					return
				}
			}
		}
	}()
}

func (p *Page) stopWeChatQRPolling() {
	p.mu.Lock()
	cancel := p.imQRCancel
	p.imQRCancel = nil
	p.imQRPolling = false
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (p *Page) applyQRSessionUpdate(sess api.IMQRLoginSession) (terminal bool) {
	p.mu.Lock()
	cp := sess
	p.imQRSession = &cp
	p.mu.Unlock()

	if sess.QRImageURL != "" {
		p.fetchQRBitmapAsync(sess.QRImageURL)
	}

	st := strings.ToLower(strings.TrimSpace(sess.Status))
	switch st {
	case "confirmed":
		p.stopWeChatQRPolling()
		p.pushToast("微信 iLink Bot 登录成功", state.ToastSuccess)
		p.loadIMBridge(true)
		p.notify()
		return true
	case "expired", "error":
		p.stopWeChatQRPolling()
		p.notify()
		return true
	default:
		p.notify()
		return false
	}
}

func decodeDataURLBytes(rawURL string) ([]byte, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		return nil, false
	}
	comma := strings.IndexByte(trimmed, ',')
	if comma < 0 || comma >= len(trimmed)-1 {
		return nil, true
	}
	meta := strings.ToLower(trimmed[5:comma])
	payload := strings.TrimSpace(trimmed[comma+1:])
	if !strings.Contains(meta, ";base64") {
		return []byte(payload), true
	}
	cleaned := strings.NewReplacer("\r", "", "\n", "", " ", "").Replace(payload)
	if raw, err := base64.StdEncoding.DecodeString(cleaned); err == nil {
		return raw, true
	}
	if raw, err := base64.RawStdEncoding.DecodeString(cleaned); err == nil {
		return raw, true
	}
	return nil, true
}

func (p *Page) fetchQRBitmapAsync(imgURL string) {
	u := strings.TrimSpace(imgURL)
	if u == "" {
		return
	}
	p.mu.RLock()
	already := p.imQRBitmapURL == u && p.imQRBitmap != nil
	p.mu.RUnlock()
	if already {
		return
	}
	if raw, isDataURL := decodeDataURLBytes(u); isDataURL {
		if len(raw) == 0 {
			return
		}
		bmp, err := ui.DecodeBitmap(raw)
		if err != nil || bmp == nil {
			return
		}
		p.mu.Lock()
		p.imQRBitmap = bmp
		p.imQRBitmapURL = u
		p.mu.Unlock()
		p.notify()
		return
	}
	if p.client == nil {
		return
	}
	go func(target string) {
		ctx, cancel := apiCtx()
		defer cancel()
		raw, err := p.client.FetchBytes(ctx, target)
		if err != nil || len(raw) == 0 {
			return
		}
		bmp, err := ui.DecodeBitmap(raw)
		if err != nil || bmp == nil {
			return
		}
		p.mu.Lock()
		p.imQRBitmap = bmp
		p.imQRBitmapURL = target
		p.mu.Unlock()
		p.notify()
	}(u)
}

func (p *Page) saveIMGlobalSettings() {
	if p.client == nil {
		p.bump()
		return
	}
	notifyEnabled := p.imNotifyEnabled
	req := api.IMBridgeSettings{
		DefaultPushChannel: strings.TrimSpace(p.imDefaultPushChannel),
		DefaultBotID:       strings.TrimSpace(p.imDefaultBotID),
		DefaultSessionKey:  strings.TrimSpace(p.imDefaultSessionKey),
		AutoForwardImages:  p.imAutoForwardImages,
		Notifications: api.IMNotificationPolicy{
			Enabled:            &notifyEnabled,
			ForwardApprovals:   p.imForwardApprovals,
			ForwardCompletions: p.imForwardCompletions,
			ForwardFailures:    p.imForwardFailures,
		},
	}

	p.mu.Lock()
	p.imActionBusy = "save-settings"
	p.imError = ""
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.UpdateIMBridgeSettings(ctx, req)
		p.mu.Lock()
		p.imActionBusy = ""
		if err != nil {
			p.imError = "保存全局路由与通知设置失败：" + err.Error()
		} else {
			p.imError = ""
			nextCfg := make(map[string]any, len(p.imOverview.Config)+1)
			for k, v := range p.imOverview.Config {
				nextCfg[k] = v
			}
			savedEnabled := notifyEnabled
			if saved.Notifications.Enabled != nil {
				savedEnabled = *saved.Notifications.Enabled
			}
			nextCfg["settings"] = map[string]any{
				"default_push_channel": saved.DefaultPushChannel,
				"default_bot_id":       saved.DefaultBotID,
				"default_session_key":  saved.DefaultSessionKey,
				"auto_forward_images":  saved.AutoForwardImages,
				"notifications": map[string]any{
					"enabled":             savedEnabled,
					"forward_approvals":   saved.Notifications.ForwardApprovals,
					"forward_completions": saved.Notifications.ForwardCompletions,
					"forward_failures":    saved.Notifications.ForwardFailures,
				},
			}
			p.imOverview.Config = nextCfg
			p.imPendingHydrate = true
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存全局设置失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("全局路由与通知策略已保存", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) saveIMChannelConfig(channel string) {
	if p.client == nil {
		return
	}
	var cfg map[string]any
	switch channel {
	case "wechat":
		cfg = map[string]any{
			"enabled":            p.wxEnabled,
			"base_url":           strings.TrimSpace(p.wxBaseURL),
			"cdn_base_url":       strings.TrimSpace(p.wxCDNBaseURL),
			"default_user_id":    strings.TrimSpace(p.wxDefaultUser),
			"allowed_users":      splitCSV(p.wxAllowedUsers),
			"auto_flush_queued":  p.wxAutoFlush,
			"mute_notifications": p.wxMute,
		}
	case "dingtalk":
		cfg = map[string]any{
			"enabled":            p.dtEnabled,
			"client_id":          strings.TrimSpace(p.dtClientID),
			"robot_code":         strings.TrimSpace(p.dtRobotCode),
			"default_target":     strings.TrimSpace(p.dtDefaultTarget),
			"allowed_senders":    splitCSV(p.dtAllowedSenders),
			"mute_notifications": p.dtMute,
		}
		if sec := strings.TrimSpace(p.dtClientSecret); sec != "" {
			cfg["client_secret"] = sec
		}
	case "telegram":
		cfg = map[string]any{
			"enabled":            p.tgEnabled,
			"api_base_url":       strings.TrimSpace(p.tgAPIBase),
			"proxy_url":          strings.TrimSpace(p.tgProxyURL),
			"default_chat_id":    strings.TrimSpace(p.tgDefaultChatID),
			"allowed_chat_ids":   splitCSV(p.tgAllowedChats),
			"mute_notifications": p.tgMute,
		}
		if tok := strings.TrimSpace(p.tgBotToken); tok != "" {
			cfg["bot_token"] = tok
		}
	default:
		return
	}

	p.mu.Lock()
	p.imActionBusy = "save-" + channel
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		ov, err := p.client.UpdateIMBridgeChannelConfig(ctx, channel, cfg)
		p.mu.Lock()
		p.imActionBusy = ""
		if err == nil {
			p.imOverview = ov
			p.imPendingHydrate = true
			p.imError = ""
			if channel == "dingtalk" || channel == "telegram" {
				p.imClearSecretChannel = channel
			}
		} else {
			p.imError = "保存通道配置失败：" + err.Error()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存配置失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(imChannelLabel(channel)+" 配置已保存", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) testIMChannel(channel string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.imActionBusy = "test-" + channel
	p.imTestResult = ""
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.TestIMBridgeChannel(ctx, channel)
		p.mu.Lock()
		p.imActionBusy = ""
		if err != nil {
			p.imTestOK = false
			p.imTestResult = imChannelLabel(channel) + " 测试失败：" + err.Error()
		} else {
			p.imTestOK = true
			msg, _ := res["message"].(string)
			if msg == "" {
				if ep, ok := res["endpoint"].(string); ok && ep != "" {
					msg = ep
				} else if un, ok := res["username"].(string); ok && un != "" {
					msg = "@" + un
				} else {
					msg = "连接校验通过"
				}
			}
			p.imTestResult = imChannelLabel(channel) + " 测试通过：" + msg
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("测试连接失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(imChannelLabel(channel)+" 连接测试通过", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) reconnectIMChannel(channel string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.imActionBusy = "reconnect-" + channel
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		ov, err := p.client.ReconnectIMBridgeChannel(ctx, channel)
		p.mu.Lock()
		p.imActionBusy = ""
		if err == nil {
			p.imOverview = ov
			p.imPendingHydrate = true
			p.imTestOK = true
			p.imTestResult = imChannelLabel(channel) + " 已重新建立连接"
		} else {
			p.imTestOK = false
			p.imTestResult = imChannelLabel(channel) + " 重连失败：" + err.Error()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("重连失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(imChannelLabel(channel)+" 已触发重连", state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) upsertIMBinding() {
	if p.client == nil {
		return
	}
	ch := strings.TrimSpace(p.bindChannel)
	if ch == "" {
		ch = "wechat"
	}
	target := strings.TrimSpace(p.bindTargetID)
	if target == "" {
		return
	}
	var botID, sessKey string
	if strings.EqualFold(strings.TrimSpace(p.bindMode), "session") {
		sessKey = strings.TrimSpace(p.bindSessionKey)
	} else {
		botID = strings.TrimSpace(p.bindBotID)
	}

	p.mu.Lock()
	p.imActionBusy = "bind"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		binding, err := p.client.UpsertIMBridgeBinding(ctx, ch, target, botID, sessKey)
		p.mu.Lock()
		p.imActionBusy = ""
		if err == nil {
			p.imClearBindPend = true
			if binding.Key == "" {
				binding.Key = ch + ":" + target
			}
			replaced := false
			for i := range p.imOverview.Bindings {
				if p.imOverview.Bindings[i].Key == binding.Key {
					p.imOverview.Bindings[i] = binding
					replaced = true
					break
				}
			}
			if !replaced {
				p.imOverview.Bindings = append(p.imOverview.Bindings, binding)
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存路由绑定失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已保存 IM 路由绑定："+binding.Key, state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) deleteIMBinding(key string) {
	if p.client == nil || key == "" {
		return
	}
	p.mu.Lock()
	p.imActionBusy = "del-bind"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DeleteIMBridgeBinding(ctx, key)
		p.mu.Lock()
		p.imActionBusy = ""
		if err == nil {
			next := make([]api.IMChatBinding, 0, len(p.imOverview.Bindings))
			for _, b := range p.imOverview.Bindings {
				if b.Key != key {
					next = append(next, b)
				}
			}
			p.imOverview.Bindings = next
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("删除绑定失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已删除路由绑定："+key, state.ToastInfo)
		}
		p.notify()
	}()
}

func (p *Page) sendIMMessage() {
	if p.client == nil {
		return
	}
	mode := strings.ToLower(strings.TrimSpace(p.pushMode))
	if mode == "" {
		mode = "text"
	}
	req := api.IMSendRequest{
		Channel:    strings.TrimSpace(p.pushChannel),
		Target:     strings.TrimSpace(p.pushTarget),
		SessionKey: strings.TrimSpace(p.pushSessionKey),
	}
	switch mode {
	case "qr":
		req.Kind = "qr"
		content := strings.TrimSpace(p.pushQRContent)
		if content == "" {
			content = strings.TrimSpace(p.pushText)
		}
		req.Content = content
		req.Caption = strings.TrimSpace(p.pushCaption)
		if req.Content == "" {
			return
		}
	case "image":
		req.Kind = "image"
		att := strings.TrimSpace(p.pushAttachmentID)
		lowerAtt := strings.ToLower(att)
		switch {
		case strings.HasPrefix(lowerAtt, "http://") || strings.HasPrefix(lowerAtt, "https://"):
			req.ImageURL = att
		case strings.ContainsAny(att, `/\`):
			req.FilePath = att
		default:
			req.AttachmentID = att
		}
		capText := strings.TrimSpace(p.pushCaption)
		if capText == "" {
			capText = strings.TrimSpace(p.pushText)
		}
		req.Caption = capText
		req.Text = strings.TrimSpace(p.pushText)
		if req.ImageURL == "" && req.FilePath == "" && req.AttachmentID == "" {
			return
		}
	case "file":
		req.Kind = "file"
		att := strings.TrimSpace(p.pushAttachmentID)
		if strings.ContainsAny(att, `/\`) {
			req.FilePath = att
		} else {
			req.AttachmentID = att
		}
		capText := strings.TrimSpace(p.pushCaption)
		if capText == "" {
			capText = strings.TrimSpace(p.pushText)
		}
		req.Caption = capText
		req.Text = strings.TrimSpace(p.pushText)
		if req.FilePath == "" && req.AttachmentID == "" {
			return
		}
	default:
		req.Text = strings.TrimSpace(p.pushText)
		req.AttachmentID = strings.TrimSpace(p.pushAttachmentID)
		if req.AttachmentID != "" {
			req.Kind = "auto"
		} else {
			req.Kind = "text"
		}
		if req.Text == "" && req.AttachmentID == "" {
			return
		}
	}

	p.mu.Lock()
	p.imActionBusy = "send"
	p.imSendResult = ""
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.SendIMBridgeMessage(ctx, req)
		p.mu.Lock()
		p.imActionBusy = ""
		if err != nil {
			p.imSendOK = false
			p.imSendResult = "推送失败：" + err.Error()
		} else {
			p.imClearSendPend = true
			p.imSendOK = true
			if hint, ok := res["hint"].(string); ok && hint != "" {
				p.imSendResult = "已发送：" + hint
			} else if queued, ok := res["queued"].(bool); ok && queued {
				p.imSendResult = "已加入微信待发队列，在微信向机器人发任意消息后将自动补发"
			} else {
				p.imSendResult = "消息已成功推送至 " + imChannelLabel(req.Channel)
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("消息推送失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已推送到 "+imChannelLabel(req.Channel), state.ToastSuccess)
		}
		p.notify()
	}()
}
