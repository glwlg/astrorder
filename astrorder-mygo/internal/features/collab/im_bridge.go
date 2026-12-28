package collab

import (
	"context"
	"fmt"
	"strings"
	"time"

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
	p.invalidate()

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
		p.invalidate()
	}()
}

// hydrateIMFormsLocked runs on the UI thread inside drainPendingHydrations under p.mu.Lock().
func (p *Page) hydrateIMFormsLocked(ov api.IMBridgeOverview) {
	cfg := ov.Config
	if cfg == nil {
		return
	}
	if v, ok := cfg["default_push_channel"].(string); ok {
		p.imDefaultPushChannel = v
	}
	if v, ok := cfg["default_bot_id"].(string); ok {
		p.imDefaultBotID = v
	}
	if v, ok := cfg["default_session_key"].(string); ok {
		p.imDefaultSessionKey = v
	}
	if v, ok := cfg["auto_forward_images"].(bool); ok {
		p.imAutoForwardImages = v
	}
	if notif, ok := cfg["notifications"].(map[string]any); ok {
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

func imChannelMeta(ch string, pal theme.Palette) (short, sub string, fg, bg ui.Color) {
	switch strings.ToLower(strings.TrimSpace(ch)) {
	case "wechat":
		if pal.Dark {
			return "微", "官方 iLink Bot", ui.RGB(94, 224, 146), ui.RGB(20, 52, 34)
		}
		return "微", "官方 iLink Bot", ui.RGB(7, 158, 78), ui.RGB(232, 248, 238)
	case "dingtalk":
		if pal.Dark {
			return "钉", "Stream 机器人", ui.RGB(116, 178, 255), ui.RGB(24, 42, 72)
		}
		return "钉", "Stream 机器人", ui.RGB(22, 119, 255), ui.RGB(235, 244, 255)
	case "telegram":
		if pal.Dark {
			return "TG", "Bot API 长轮询", ui.RGB(108, 206, 248), ui.RGB(20, 48, 66)
		}
		return "TG", "Bot API 长轮询", ui.RGB(14, 134, 196), ui.RGB(234, 247, 254)
	default:
		return "IM", "外部通道", pal.Orange, pal.OrangeSoft
	}
}

func imStateBadge(stateStr string, pal theme.Palette) (label string, fg, bg ui.Color) {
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

func qrStatusLabel(status string, pal theme.Palette) (string, ui.Color, ui.Color) {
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

func imCard(c *ui.Context, pal theme.Palette, key string, fn func()) {
	ui.Column(c).
		Key(key).
		FillWidth().
		Padding(18, 20).
		Gap(12).
		Radius(13).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(fn)
}

func imAccentBar(c *ui.Context, col ui.Color) {
	ui.Box(c).Size(3.5, 14).Radius(99).Background(col).Shrink(0)
}

func (p *Page) renderIMBridgeTab(c *ui.Context, pal theme.Palette) {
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

	availW, _ := c.Size()
	threeColStrip := availW == 0 || availW >= 820
	wideSplit := availW == 0 || availW >= 960

	ui.Column(c).Key("collab-im-bridge-root").Fill().MinWidth(0).MinHeight(0).Background(pal.CanvasBg).Children(func() {
		// === Full-Bleed Editorial Masthead with Centered MaxWidth(1200) Inner Rail ===
		ui.Column(c).
			Key("im-bridge-masthead").
			FillWidth().
			AlignItems(ui.Center).
			Padding(16, 24).
			Background(pal.CardBg).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.Border).
			Shrink(0).
			Children(func() {
				ui.Row(c).
					Key("im-bridge-masthead-inner").
					FillWidth().
					MaxWidth(imBridgeMaxW).
					Gap(16).
					AlignItems(ui.Center).
					Wrap().
					Children(func() {
						ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).MinWidth(260).Children(func() {
							ui.Box(c).Size(38, 38).Radius(10).Background(pal.OrangeSoft).Border(1, pal.Border).Center().Shrink(0).Children(func() {
								skeuoIcon(c, "channels", "wifi", 22, pal.Orange)
							})
							ui.Column(c).Gap(3).Grow(1).MinWidth(0).Children(func() {
								ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
									ui.Text(c, "消息通道").FontSize(18).FontWeight(750).TextColor(pal.Ink).SingleLine()
									onFg, onBg := pal.Muted, pal.WellBg
									if onlineCount > 0 {
										onFg, onBg = pal.Emerald, pal.EmeraldSoft
									}
									statusPill(c, pal, fmt.Sprintf("%d / 3 在线", onlineCount), onFg, onBg, true)
								})
								ui.Text(c, "通过微信、钉钉或 Telegram 远程操控星序、路由专才 Bot 与接收主动推送").FontSize(12).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							})
						})

						// 3-Segment Tab Bar + Refresh Action (aligned cleanly to right rail)
						ui.Row(c).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
							ui.Row(c).Padding(3, 3).Gap(3).Radius(10).Background(pal.WellBg).Border(1, pal.Border).AlignItems(ui.Center).Shrink(0).Children(func() {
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
									btn := ui.ButtonBase(c).
										Key("im-tab-" + tb.ID).
										Height(28).
										Padding(0, 12).
										Gap(5).
										AlignItems(ui.Center).
										Radius(7).
										Cursor(ui.CursorPointer).
										Label(tb.Label).
										Checked(active).
										Shrink(0)
									if active {
										btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
									} else if btn.Hovered() {
										btn.Background(pal.CardHover)
									}
									btn.Children(func() {
										fg := pal.Muted
										if active {
											fg = pal.Ink
										}
										t := ui.Text(c, tb.Label).FontSize(12).TextColor(fg).SingleLine()
										if active {
											t.FontWeight(700)
										} else {
											t.FontWeight(550)
										}
										if tb.Count > 0 {
											ui.Box(c).Padding(0, 5).Radius(99).Background(pal.WellBg).Shrink(0).Children(func() {
												ui.Text(c, fmt.Sprintf("%d", tb.Count)).Font("monospace").FontSize(10).FontWeight(700).TextColor(pal.Muted).SingleLine()
											})
										}
									})
									if btn.Clicked() {
										p.imActiveTab = tb.ID
									}
								}
							})

							refBtn := keycapBtn(c, pal, "im-bridge-refresh", "refresh", "刷新", "刷新消息通道状态与收发日志", imLoading)
							if refBtn.Clicked() {
								p.loadIMBridge(true)
							}
						})
					})
			})

		// === Centered Scrollable Body (MaxWidth(1200) symmetrically aligned with masthead) ===
		ui.Scroll(c).Key("collab-im-bridge-scroll-" + p.imActiveTab).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).
				Key("im-bridge-body-center").
				FillWidth().
				AlignItems(ui.Center).
				Padding(22, 24, 40, 24).
				Children(func() {
					ui.Column(c).
						Key("im-bridge-container").
						FillWidth().
						MaxWidth(imBridgeMaxW).
						Gap(18).
						Children(func() {
							renderErrorBanner(c, pal, imErr)

							if imLoading && !ov.PluginEnabled && len(ov.Channels) == 0 {
								ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
									theme.LiveSpinner(c, pal, 15)
									ui.Text(c, "正在加载消息通道与路由状态…").FontSize(12.5).TextColor(pal.Muted)
								})
							}

							switch p.imActiveTab {
							case "routing":
								p.renderIMRoutingTab(c, pal, ov, busy, wideSplit)
							case "activity":
								p.renderIMActivityTab(c, pal, ov, busy, sendRes, sendOK, wideSplit)
							default:
								p.renderIMChannelsTab(c, pal, chanMap, ov, qrSess, qrBmp, qrPolling, busy, testRes, testOK, threeColStrip, wideSplit)
							}
						})
				})
		})
	})
}

func (p *Page) renderIMChannelsTab(
	c *ui.Context,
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
	if threeColStrip {
		ui.Row(c).Key("im-channel-strip").FillWidth().Gap(14).AlignItems(ui.Stretch).Children(func() {
			for _, id := range []string{"wechat", "dingtalk", "telegram"} {
				p.renderIMChannelSelectorCard(c, pal, chanMap[id], p.imSelectedChannel == id, true)
			}
		})
	} else {
		ui.Column(c).Key("im-channel-strip").FillWidth().Gap(10).Children(func() {
			for _, id := range []string{"wechat", "dingtalk", "telegram"} {
				p.renderIMChannelSelectorCard(c, pal, chanMap[id], p.imSelectedChannel == id, false)
			}
		})
	}

	// 2. Proportional 2-Column Main Grid (~1.5fr Inspector | ~1fr Operational Sidecards)
	renderLeftInspector := func() {
		p.renderIMChannelEditor(c, pal, chanMap[p.imSelectedChannel], qrSess, qrBmp, qrPolling, busy, testRes, testOK)
	}

	renderRightSidecards := func() {
		// Sidecard 1: Global Active Notifications
		imCard(c, pal, "im-side-notify", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				barCol := pal.Amber
				if p.imNotifyEnabled {
					barCol = pal.Emerald
				}
				imAccentBar(c, barCol)
				ui.Text(c, "全局主动通知").FontSize(13.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
				if braunTogglePill(c, pal, "im-quick-notify-toggle", func() string {
					if p.imNotifyEnabled {
						return "已开启"
					}
					return "已关闭"
				}(), p.imNotifyEnabled) {
					p.imNotifyEnabled = !p.imNotifyEnabled
				}
			})
			ui.Row(c).FillWidth().Padding(9, 11).Gap(6).Wrap().AlignItems(ui.Center).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
				if p.imNotifyEnabled {
					if p.imForwardApprovals {
						statusPill(c, pal, "审批等待", pal.Amber, pal.AmberSoft, true)
					}
					if p.imForwardFailures {
						statusPill(c, pal, "任务失败", pal.Red, pal.RedSoft, true)
					}
					if p.imForwardCompletions {
						statusPill(c, pal, "任务完成", pal.Emerald, pal.EmeraldSoft, true)
					}
					if !p.imForwardApprovals && !p.imForwardFailures && !p.imForwardCompletions {
						ui.Text(c, "未勾选事件提醒类型").FontSize(11.5).TextColor(pal.Subtle)
					}
				} else {
					ui.Text(c, "已关闭全局主动推送，双向对话与手动发图不受影响").FontSize(11.5).TextColor(pal.Subtle).Wrap()
				}
			})
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() {
				link := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("详细策略")
				link.Children(func() { ui.Text(c, "详细策略 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if link.Clicked() {
					p.imActiveTab = "routing"
				}
			})
		})

		// Sidecard 2: Current Bindings + IM Quick Commands Grid
		imCard(c, pal, "im-side-bindings", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				imAccentBar(c, pal.Blue)
				ui.Text(c, fmt.Sprintf("当前通道绑定 (%d)", len(ov.Bindings))).FontSize(13.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
				link := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("管理全部绑定")
				link.Children(func() { ui.Text(c, "管理全部 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if link.Clicked() {
					p.imActiveTab = "routing"
				}
			})
			if len(ov.Bindings) == 0 {
				ui.Box(c).FillWidth().Padding(10, 12).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
					ui.Text(c, "暂未配置显式聊天路由绑定，收到消息将走默认路由。").FontSize(11.5).TextColor(pal.Subtle).Wrap()
				})
			} else {
				limit := len(ov.Bindings)
				if limit > 3 {
					limit = 3
				}
				ui.Column(c).FillWidth().Gap(6).Children(func() {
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
						ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
							ui.Text(c, disp).FontSize(12).FontWeight(650).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							ui.Text(c, "→ "+target).FontSize(11.5).FontWeight(600).TextColor(pal.Orange).SingleLine().Ellipsis("…")
						})
					}
				})
			}

			// IM Quick Slash Commands (exact 50/50 2-column clickable copy grid)
			ui.Column(c).FillWidth().Gap(8).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				ui.Text(c, "IM 快捷指令（点击复制）").FontSize(11.5).FontWeight(700).TextColor(pal.Muted)
				for i := 0; i < len(imQuickCommands); i += 2 {
					ui.Row(c).FillWidth().Gap(8).Children(func() {
						for j := i; j < i+2 && j < len(imQuickCommands); j++ {
							cmd := imQuickCommands[j]
							btn := ui.ButtonBase(c).
								Key("im-cmd-" + cmd.Cmd).
								Grow(1).
								Basis(0).
								MinWidth(0).
								Column().
								AlignItems(ui.Start).
								Padding(8, 10).
								Gap(3).
								Radius(8).
								Background(pal.CanvasBg).
								Border(1, pal.Border).
								Cursor(ui.CursorPointer).
								Label("复制指令 " + cmd.Cmd)
							if btn.Hovered() {
								btn.Background(pal.CardHover).Border(1, pal.Orange)
							}
							btn.Children(func() {
								ui.Text(c, cmd.Cmd).Font("monospace").FontSize(11.5).FontWeight(700).TextColor(pal.Orange).SingleLine()
								ui.Text(c, cmd.Desc).FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
							})
							if btn.Clicked() {
								c.WriteClipboard(cmd.Cmd)
								p.pushToast("已复制 IM 指令："+cmd.Cmd, state.ToastSuccess)
							}
						}
					})
				}
			})
		})

		// Sidecard 3: Recent Traffic Activity
		imCard(c, pal, "im-side-logs", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				imAccentBar(c, pal.Emerald)
				ui.Text(c, "最近收发动态").FontSize(13.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
				link := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("全部记录")
				link.Children(func() { ui.Text(c, "全部记录 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if link.Clicked() {
					p.imActiveTab = "activity"
				}
			})
			if len(ov.RecentLogs) == 0 {
				ui.Text(c, "暂无消息通道收发记录。").FontSize(11.5).TextColor(pal.Subtle)
			} else {
				limit := len(ov.RecentLogs)
				if limit > 4 {
					limit = 4
				}
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, lg := range ov.RecentLogs[:limit] {
						dirText, dirFg, dirBg := "发", pal.Orange, pal.OrangeSoft
						if strings.EqualFold(lg.Direction, "in") || strings.EqualFold(lg.Direction, "inbound") {
							dirText, dirFg, dirBg = "收", pal.Blue, pal.BlueSoft
						}
						ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
							ui.Box(c).Size(22, 22).Radius(6).Background(dirBg).Center().Shrink(0).Children(func() {
								ui.Text(c, dirText).FontSize(10).FontWeight(750).TextColor(dirFg)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, lg.Summary).FontSize(12).FontWeight(550).TextColor(pal.Ink).SingleLine().Ellipsis("…")
								ui.Text(c, imChannelLabel(lg.Channel)+" · "+compactTime(lg.Timestamp)).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine()
							})
						})
					}
				})
			}
		})
	}

	if wideSplit {
		ui.Row(c).Key("im-channels-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("im-channels-left").Grow(15).Basis(0).MinWidth(0).Gap(16).Children(renderLeftInspector)
			ui.Column(c).Key("im-channels-right").Grow(10).Basis(0).MinWidth(300).Gap(16).Children(renderRightSidecards)
		})
	} else {
		ui.Column(c).Key("im-channels-grid").FillWidth().Gap(16).Children(func() {
			renderLeftInspector()
			renderRightSidecards()
		})
	}
}

func (p *Page) renderIMChannelSelectorCard(c *ui.Context, pal theme.Palette, ch api.IMChannelStatus, selected bool, equalRow bool) {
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

	card := ui.ButtonBase(c).
		Key("im-channel-card-" + ch.Channel).
		Column().
		AlignItems(ui.Start).
		Justify(ui.SpaceBetween).
		Padding(14, 16).
		Gap(10).
		Radius(12).
		Background(cardBg).
		Border(borderW, cardBorder).
		Cursor(ui.CursorPointer).
		Label("选择通道 " + title)
	if equalRow {
		card.Grow(1).Basis(0).MinWidth(0)
	} else {
		card.FillWidth()
	}
	if !selected && card.Hovered() {
		card.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	card.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(34, 34).Radius(9).Background(chBg).Border(1, chFg).Center().Shrink(0).Children(func() {
				ui.Text(c, short).FontSize(13).FontWeight(800).TextColor(chFg).SingleLine()
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(13.5).FontWeight(700).TextColor(pal.Ink).SingleLine().Ellipsis("…")
				ui.Text(c, sub).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
			})
			statusPill(c, pal, lbl, fg, bg, true)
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

		ui.Row(c).
			FillWidth().
			Padding(8, 0, 0, 0).
			Gap(8).
			AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.Border).
			Children(func() {
				ui.Text(c, strings.Join(meta, " · ")).FontSize(11).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				if selected {
					ui.Text(c, "当前查看").FontSize(11).FontWeight(700).TextColor(pal.Orange).Shrink(0)
				} else {
					ui.Text(c, "配置 →").FontSize(11).FontWeight(600).TextColor(pal.Subtle).Shrink(0)
				}
			})
	})
	if card.Clicked() {
		p.imSelectedChannel = ch.Channel
		p.mu.Lock()
		p.imTestResult = ""
		p.mu.Unlock()
	}
}

func (p *Page) renderIMChannelEditor(c *ui.Context, pal theme.Palette, ch api.IMChannelStatus, qrSess *api.IMQRLoginSession, qrBmp *ui.Bitmap, qrPolling bool, busy, testRes string, testOK bool) {
	short, sub, chFg, chBg := imChannelMeta(ch.Channel, pal)
	lbl, fg, bg := imStateBadge(ch.State, pal)

	imCard(c, pal, "im-channel-editor-"+ch.Channel, func() {
		// Inspector Header
		ui.Row(c).FillWidth().Padding(0, 0, 12, 0).Gap(10).AlignItems(ui.Center).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			ui.Box(c).Size(36, 36).Radius(9).Background(chBg).Border(1, chFg).Center().Shrink(0).Children(func() {
				ui.Text(c, short).FontSize(13).FontWeight(800).TextColor(chFg).SingleLine()
			})
			ui.Column(c).Grow(1).MinWidth(160).Gap(2).Children(func() {
				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					ui.Text(c, imChannelLabel(ch.Channel)).FontSize(15).FontWeight(750).TextColor(pal.Ink)
					statusPill(c, pal, lbl, fg, bg, true)
				})
				ui.Text(c, sub).FontSize(11.5).TextColor(pal.Subtle)
			})

			if ch.Channel == "dingtalk" || ch.Channel == "telegram" {
				testBtn := keycapBtn(c, pal, "im-test-channel-"+ch.Channel, "bolt", "测试连接", "校验当前通道鉴权与连通性", busy != "")
				if testBtn.Clicked() {
					p.testIMChannel(ch.Channel)
				}
			}
			reconnBtn := keycapBtn(c, pal, "im-reconnect-channel-"+ch.Channel, "refresh", "重连", "重新建立通道长连接 / 轮询", busy != "")
			if reconnBtn.Clicked() {
				p.reconnectIMChannel(ch.Channel)
			}
		})

		renderInfoBanner(c, pal, testOK, testRes)

		// Recessed Telemetry Well (1:1 ImBridgePage.tsx)
		ui.Row(c).
			FillWidth().
			Padding(12, 14).
			Gap(10).
			AlignItems(ui.Center).
			Wrap().
			Radius(10).
			Background(pal.SidebarBg).
			Border(1, pal.Border).
			Children(func() {
				theme.StatusDot(c, fg, 8)
				detail := ch.StatusDetail
				if detail == "" {
					if ch.State == "connected" {
						detail = "长连接保活正常，可实时收发消息"
					} else {
						detail = "请完善下方凭据或扫码登录后保存配置"
					}
				}
				ui.Text(c, detail).FontSize(12.5).FontWeight(550).TextColor(pal.Ink).Grow(1).MinWidth(180).Wrap()
				if ch.AccountLabel != "" {
					ui.Box(c).Padding(2, 8).Radius(6).Background(pal.CardBg).Border(1, pal.Border).Shrink(0).Children(func() {
						ui.Text(c, ch.AccountLabel).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine()
					})
				}
				if ch.Channel == "wechat" {
					if ch.ContextPrimed {
						statusPill(c, pal, "主动推送上下文已激活", pal.Emerald, pal.EmeraldSoft, false)
					} else {
						statusPill(c, pal, "待激活推送上下文", pal.Amber, pal.AmberSoft, false)
					}
				}
			})

		switch ch.Channel {
		case "wechat":
			p.renderWeChatEditorFields(c, pal, qrSess, qrBmp, qrPolling, busy)
		case "dingtalk":
			p.renderDingTalkEditorFields(c, pal, ch)
		case "telegram":
			p.renderTelegramEditorFields(c, pal, ch)
		}

		// Inspector Footer
		ui.Row(c).
			FillWidth().
			Padding(12, 0, 0, 0).
			Gap(10).
			AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.Border).
			Children(func() {
				ui.Text(c, "修改凭据或白名单后点击保存，通道将在后台热重启。").FontSize(11.5).TextColor(pal.Subtle).Grow(1)
				saveBtn := primaryBtn(c, pal, "im-save-channel-"+ch.Channel, "check", "保存通道配置", busy != "")
				if saveBtn.Clicked() {
					p.saveIMChannelConfig(ch.Channel)
				}
			})
	})
}

func (p *Page) renderWeChatEditorFields(c *ui.Context, pal theme.Palette, qrSess *api.IMQRLoginSession, qrBmp *ui.Bitmap, qrPolling bool, busy string) {
	// WeChat official iLink Bot QR Studio
	ui.Column(c).
		Key("wx-qr-login-panel").
		FillWidth().
		Padding(12, 14).
		Gap(10).
		Radius(10).
		Background(pal.CanvasBg).
		Border(1, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				svgIcon(c, "sparkle", 14.5, pal.Emerald)
				ui.Text(c, "微信官方 iLink Bot 扫码登录").FontSize(13).FontWeight(700).TextColor(pal.Ink)
				if qrPolling {
					theme.LiveSpinner(c, pal, 12)
					ui.Text(c, "实时轮询中…").FontSize(11).TextColor(pal.Blue)
				}
				ui.Box(c).Grow(1)

				startQR := primaryBtn(c, pal, "wx-start-qr-btn", "bolt", "扫码登录", busy == "wx-qr")
				if startQR.Clicked() {
					p.startWeChatQR()
				}
				pollQR := keycapBtn(c, pal, "wx-poll-qr-btn", "refresh", "刷新扫码状态", "立即查询微信二维码确认状态", busy == "wx-qr")
				if pollQR.Clicked() {
					p.pollWeChatQRStatusOnce()
				}
			})

			if qrSess != nil {
				lbl, fg, bg := qrStatusLabel(qrSess.Status, pal)
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
					if qrBmp != nil {
						ui.Image(c, qrBmp).Size(128, 128).Radius(8).Border(1, pal.Border)
					} else {
						ui.Column(c).
							Size(108, 108).
							Radius(8).
							Background(pal.CardBg).
							Border(1, pal.BorderStrong).
							Center().
							Padding(8).
							Gap(4).
							Children(func() {
								svgIcon(c, "wifi", 22, fg)
								ui.Text(c, "iLink QR").Font("monospace").FontSize(11).FontWeight(700).TextColor(pal.Ink)
								if qrSess.ID != "" {
									ui.Text(c, qrSess.ID).Font("monospace").FontSize(9.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
								}
							})
					}

					ui.Column(c).Grow(1).MinWidth(200).Gap(5).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							statusPill(c, pal, lbl, fg, bg, true)
							if qrSess.BotID != "" {
								ui.Text(c, "BotID: "+qrSess.BotID).Font("monospace").FontSize(11).TextColor(pal.Muted)
							}
						})
						if qrSess.Message != "" {
							ui.Text(c, qrSess.Message).FontSize(12).TextColor(pal.Ink).Wrap()
						}
						if qrSess.QRContent != "" {
							ui.Box(c).Padding(6, 8).Radius(6).Background(pal.CodeBg).Border(1, pal.CodeBorder).Children(func() {
								ui.Text(c, qrSess.QRContent).Font("monospace").FontSize(10.5).TextColor(pal.Muted).Selectable().Wrap()
							})
						}
						if qrSess.Error != "" {
							ui.Text(c, qrSess.Error).FontSize(11.5).TextColor(pal.Red).Wrap()
						}
					})
				})
			} else {
				ui.Text(c, "点击「扫码登录」获取微信 iLink 官方登录二维码；扫码确认后在微信向机器人发送任意消息即可激活主动推送。").
					FontSize(11.5).TextColor(pal.Muted).Wrap()
			}
		})

	// Structured toggles
	ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		if braunTogglePill(c, pal, "wx-toggle-enabled", "启用微信通道", p.wxEnabled) {
			p.wxEnabled = !p.wxEnabled
		}
		if braunTogglePill(c, pal, "wx-toggle-autoflush", "上线自动补发队列", p.wxAutoFlush) {
			p.wxAutoFlush = !p.wxAutoFlush
		}
		if braunTogglePill(c, pal, "wx-toggle-mute", "静音通知推送", p.wxMute) {
			p.wxMute = !p.wxMute
		}
	})

	ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
		ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
			braunTextField(c, pal, "wx-default-user", "默认接收用户 ID", "微信 user_id（可选）", &p.wxDefaultUser, false)
		})
		ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
			braunTextField(c, pal, "wx-allowed-users", "白名单用户（逗号分隔）", "留空表示仅当前扫码账号", &p.wxAllowedUsers, false)
		})
	})

	// Collapsible Advanced Disclosure
	p.renderIMAdvancedDisclosure(c, pal, "wechat", func() {
		ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
				braunTextField(c, pal, "wx-base-url", "iLink API 地址", "https://ilinkai.weixin.qq.com", &p.wxBaseURL, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
				braunTextField(c, pal, "wx-cdn-base-url", "CDN 附件地址", "https://novac2c.cdn.weixin.qq.com/c2c", &p.wxCDNBaseURL, false)
			})
		})
	})
}

func (p *Page) renderDingTalkEditorFields(c *ui.Context, pal theme.Palette, ch api.IMChannelStatus) {
	ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
		if braunTogglePill(c, pal, "dt-toggle-enabled", "启用钉钉 Stream 通道", p.dtEnabled) {
			p.dtEnabled = !p.dtEnabled
		}
		if braunTogglePill(c, pal, "dt-toggle-mute", "静音通知推送", p.dtMute) {
			p.dtMute = !p.dtMute
		}
	})
	ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
		ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
			braunTextField(c, pal, "dt-client-id", "Client ID (AppKey)", "dingxxxxxxxx", &p.dtClientID, false)
		})
		ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
			ph := "输入 Client Secret（留空保持不变）"
			if ch.MaskedSecret != "" {
				ph = "已配置: " + ch.MaskedSecret
			}
			braunTextField(c, pal, "dt-client-secret", "Client Secret", ph, &p.dtClientSecret, true)
		})
		ui.Box(c).Grow(1).Basis(0).MinWidth(160).Children(func() {
			braunTextField(c, pal, "dt-robot-code", "Robot Code", "机器人编码", &p.dtRobotCode, false)
		})
	})
	p.renderIMAdvancedDisclosure(c, pal, "dingtalk", func() {
		ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
				braunTextField(c, pal, "dt-default-target", "默认推送目标 (Conversation / Staff ID)", "openConversationId 或 userId", &p.dtDefaultTarget, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
				braunTextField(c, pal, "dt-allowed-senders", "白名单发送者（逗号分隔）", "staffId1, staffId2", &p.dtAllowedSenders, false)
			})
		})
	})
}

func (p *Page) renderTelegramEditorFields(c *ui.Context, pal theme.Palette, ch api.IMChannelStatus) {
	ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
		if braunTogglePill(c, pal, "tg-toggle-enabled", "启用 Telegram Bot 通道", p.tgEnabled) {
			p.tgEnabled = !p.tgEnabled
		}
		if braunTogglePill(c, pal, "tg-toggle-mute", "静音通知推送", p.tgMute) {
			p.tgMute = !p.tgMute
		}
	})
	ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
		ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
			ph := "123456:ABC-DEF...（留空保持不变）"
			if ch.MaskedSecret != "" {
				ph = "已配置: " + ch.MaskedSecret
			}
			braunTextField(c, pal, "tg-bot-token", "Bot Token", ph, &p.tgBotToken, true)
		})
		ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
			braunTextField(c, pal, "tg-default-chat", "默认 Chat ID", "例如：123456789", &p.tgDefaultChatID, false)
		})
	})
	p.renderIMAdvancedDisclosure(c, pal, "telegram", func() {
		ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				braunTextField(c, pal, "tg-api-base", "API Base URL", "https://api.telegram.org", &p.tgAPIBase, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				braunTextField(c, pal, "tg-proxy-url", "代理地址（可选）", "http://127.0.0.1:7890", &p.tgProxyURL, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				braunTextField(c, pal, "tg-allowed-chats", "白名单 Chat IDs（逗号分隔）", "留空允许全部", &p.tgAllowedChats, false)
			})
		})
	})
}

func (p *Page) renderIMAdvancedDisclosure(c *ui.Context, pal theme.Palette, ch string, body func()) {
	open := p.imShowAdvanced[ch]
	toggle := ui.ButtonBase(c).
		Key("im-adv-toggle-" + ch).
		FillWidth().
		Height(28).
		Padding(0, 6).
		Gap(6).
		AlignItems(ui.Center).
		Justify(ui.Start).
		Radius(7).
		Cursor(ui.CursorPointer).
		Label("高级配置 " + ch)
	if toggle.Hovered() {
		toggle.Background(pal.CardHover)
	}
	toggle.Children(func() {
		ic := "chevron-right"
		if open {
			ic = "chevron-down"
		}
		svgIcon(c, ic, 12.5, pal.Subtle)
		ui.Text(c, "高级配置（代理 / API 地址 / 白名单）").FontSize(12).FontWeight(600).TextColor(pal.Muted)
	})
	if toggle.Clicked() {
		p.imShowAdvanced[ch] = !open
	}
	if open {
		ui.Column(c).FillWidth().Padding(10, 12).Gap(10).Radius(9).Background(pal.SidebarBg).Border(1, pal.Border).Children(body)
	}
}

func (p *Page) renderIMRoutingTab(c *ui.Context, pal theme.Palette, ov api.IMBridgeOverview, busy string, wideSplit bool) {
	renderLeftPolicy := func() {
		imCard(c, pal, "im-global-routing-policy", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				imAccentBar(c, pal.Orange)
				ui.Text(c, "默认路由与主动提醒策略").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
			})
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "默认推送通道:").FontSize(12).FontWeight(600).TextColor(pal.Muted)
					for _, opt := range []struct{ ID, Label string }{
						{"", "自动"},
						{"wechat", "微信"},
						{"dingtalk", "钉钉"},
						{"telegram", "Telegram"},
					} {
						opt := opt
						sel := p.imDefaultPushChannel == opt.ID
						btn := ui.ButtonBase(c).Key("im-def-ch-" + opt.ID).Height(26).Padding(0, 10).Radius(7).Center().Cursor(ui.CursorPointer).Label("默认通道 " + opt.Label)
						if sel {
							btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
						} else {
							btn.Background(pal.CanvasBg).Border(1, pal.Border)
						}
						btn.Children(func() {
							fg := pal.Muted
							if sel {
								fg = pal.Orange
							}
							ui.Text(c, opt.Label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							p.imDefaultPushChannel = opt.ID
						}
					}
				})
				braunTextField(c, pal, "im-def-bot", "默认归属 Bot ID", "未绑定聊天的默认承接专才 Bot", &p.imDefaultBotID, false)
				braunTextField(c, pal, "im-def-sess", "默认会话 Key", "agent::session（可选）", &p.imDefaultSessionKey, false)
			})
			ui.Column(c).FillWidth().Gap(8).Padding(10, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				ui.Text(c, "事件推送开关").FontSize(12).FontWeight(700).TextColor(pal.Muted)
				ui.Row(c).Gap(8).Wrap().Children(func() {
					if braunTogglePill(c, pal, "im-pol-notify", "启用主动通知", p.imNotifyEnabled) {
						p.imNotifyEnabled = !p.imNotifyEnabled
					}
					if braunTogglePill(c, pal, "im-pol-img", "自动转发图片", p.imAutoForwardImages) {
						p.imAutoForwardImages = !p.imAutoForwardImages
					}
					if braunTogglePill(c, pal, "im-pol-appr", "转发审批等待", p.imForwardApprovals) {
						p.imForwardApprovals = !p.imForwardApprovals
					}
					if braunTogglePill(c, pal, "im-pol-fail", "转发失败告警", p.imForwardFailures) {
						p.imForwardFailures = !p.imForwardFailures
					}
					if braunTogglePill(c, pal, "im-pol-done", "转发完成通知", p.imForwardCompletions) {
						p.imForwardCompletions = !p.imForwardCompletions
					}
				})
			})
		})
	}

	renderRightBindings := func() {
		p.renderIMBindingsCard(c, pal, ov.Bindings, ov.Targets, busy)
	}

	if wideSplit {
		ui.Row(c).Key("im-routing-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("im-routing-left").Grow(10).Basis(0).MinWidth(0).Children(renderLeftPolicy)
			ui.Column(c).Key("im-routing-right").Grow(12).Basis(0).MinWidth(0).Children(renderRightBindings)
		})
	} else {
		ui.Column(c).Key("im-routing-grid").FillWidth().Gap(16).Children(func() {
			renderLeftPolicy()
			renderRightBindings()
		})
	}
}

func (p *Page) renderIMActivityTab(c *ui.Context, pal theme.Palette, ov api.IMBridgeOverview, busy, sendRes string, sendOK bool, wideSplit bool) {
	if wideSplit {
		ui.Row(c).Key("im-activity-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("im-activity-left").Grow(12).Basis(0).MinWidth(0).Children(func() {
				p.renderIMQuickPushCard(c, pal, ov.Targets, busy, sendRes, sendOK)
			})
			ui.Column(c).Key("im-activity-right").Grow(10).Basis(0).MinWidth(0).Children(func() {
				p.renderIMLogsCard(c, pal, ov.RecentLogs)
			})
		})
	} else {
		ui.Column(c).Key("im-activity-grid").FillWidth().Gap(16).Children(func() {
			p.renderIMQuickPushCard(c, pal, ov.Targets, busy, sendRes, sendOK)
			p.renderIMLogsCard(c, pal, ov.RecentLogs)
		})
	}
}

func (p *Page) renderIMBindingsCard(c *ui.Context, pal theme.Palette, bindings []api.IMChatBinding, targets []api.IMKnownTarget, busy string) {
	imCard(c, pal, "im-bindings-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			imAccentBar(c, pal.Blue)
			ui.Text(c, fmt.Sprintf("IM 聊天 ↔ Bot（项目）绑定 (%d)", len(bindings))).FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
			ui.Box(c).Grow(1)
			ui.Text(c, "将外部 IM 会话精准路由至指定专才 Bot 或固定会话").FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
		})

		if len(bindings) == 0 {
			ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
				ui.Text(c, "暂无显式路由绑定。可在下方新增 IM 目标与 Bot/会话的映射关系。").FontSize(12).TextColor(pal.Subtle)
			})
		} else {
			ui.Column(c).FillWidth().Radius(9).Border(1, pal.Border).Clip().Children(func() {
				ui.Row(c).FillWidth().Padding(7, 12).Gap(10).Background(pal.SidebarBg).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
					ui.Text(c, "通道").FontSize(11).FontWeight(700).TextColor(pal.Muted).Width(96)
					ui.Text(c, "目标接收方").FontSize(11).FontWeight(700).TextColor(pal.Muted).Grow(1)
					ui.Text(c, "绑定 Bot / 会话").FontSize(11).FontWeight(700).TextColor(pal.Muted).Grow(1)
					ui.Text(c, "操作").FontSize(11).FontWeight(700).TextColor(pal.Muted).Width(78)
				})
				for i, b := range bindings {
					b := b
					rowBg := pal.CardBg
					if i%2 == 1 {
						rowBg = pal.CanvasBg
					}
					ui.Row(c).
						Key("im-binding-row-" + b.Key).
						FillWidth().
						Padding(8, 12).
						Gap(10).
						AlignItems(ui.Center).
						Background(rowBg).
						BorderWidth(0, 0, 1, 0).
						BorderColor(pal.Border).
						Children(func() {
							ui.Box(c).Width(96).Children(func() {
								statusPill(c, pal, imChannelLabel(b.Channel), pal.Blue, pal.BlueSoft, false)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								disp := b.DisplayName
								if disp == "" {
									disp = b.TargetID
								}
								ui.Text(c, disp).FontSize(12.5).FontWeight(600).TextColor(pal.Ink).SingleLine().Ellipsis("…")
								ui.Text(c, b.TargetID).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
							})
							ui.Row(c).Grow(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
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
								ui.Text(c, targetLbl).FontSize(12).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								if aid, sid, ok := parseScopeKey(b.SessionKey); ok {
									jump := ui.ButtonBase(c).
										Height(22).
										Padding(0, 7).
										Radius(5).
										Background(pal.WellBg).
										Center().
										Cursor(ui.CursorPointer).
										Label("打开绑定会话 " + b.Key)
									jump.Children(func() {
										ui.Text(c, "跳转").FontSize(10.5).TextColor(pal.Orange).SingleLine()
									})
									if jump.Clicked() {
										p.openSession(aid, sid)
									}
								}
							})
							ui.Box(c).Width(78).Children(func() {
								del := dangerBtn(c, pal, "im-del-binding-"+b.Key, "trash", "解绑", busy != "")
								del.Label("删除绑定 " + b.Key)
								if del.Clicked() {
									p.deleteIMBinding(b.Key)
								}
							})
						})
				}
			})
		}

		// Upsert binding form
		ui.Column(c).
			FillWidth().
			Padding(10, 12).
			Gap(8).
			Radius(9).
			Background(pal.SidebarBg).
			Border(1, pal.Border).
			Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "新增 / 更新绑定:").FontSize(12).FontWeight(650).TextColor(pal.Ink)
					for _, chID := range []string{"wechat", "dingtalk", "telegram"} {
						chID := chID
						sel := p.bindChannel == chID
						btn := ui.ButtonBase(c).
							Key("im-bind-ch-" + chID).
							Height(24).
							Padding(0, 9).
							Radius(6).
							Center().
							Cursor(ui.CursorPointer).
							Label("绑定通道 " + chID)
						if sel {
							btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
						} else {
							btn.Background(pal.CardBg).Border(1, pal.Border)
						}
						btn.Children(func() {
							fg := pal.Muted
							if sel {
								fg = pal.Orange
							}
							ui.Text(c, imChannelLabel(chID)).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							p.bindChannel = chID
						}
					}

					ui.Box(c).Grow(1)
					// Bind Mode pills: Bot vs Fixed Session
					for _, bm := range []struct{ ID, Label string }{
						{"bot", "绑定 Bot"},
						{"session", "固定单个会话"},
					} {
						bm := bm
						sel := p.bindMode == bm.ID
						btn := ui.ButtonBase(c).Key("im-bind-mode-" + bm.ID).Height(24).Padding(0, 8).Radius(6).Center().Cursor(ui.CursorPointer).Label(bm.Label)
						if sel {
							btn.Background(pal.CardBg).Border(1, pal.Orange)
						} else {
							btn.Background(pal.WellBg).Border(1, pal.Border)
						}
						btn.Children(func() {
							fg := pal.Muted
							if sel {
								fg = pal.Orange
							}
							ui.Text(c, bm.Label).FontSize(10.5).FontWeight(650).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							p.bindMode = bm.ID
						}
					}
				})

				if len(targets) > 0 {
					ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
						ui.Text(c, "已识别的联系目标:").FontSize(11).TextColor(pal.Subtle)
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
							chip := ui.ButtonBase(c).
								Key("im-known-target-" + t.Channel + "-" + t.TargetID).
								Height(22).
								Padding(0, 7).
								Radius(99).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Center().
								Cursor(ui.CursorPointer).
								Label("选用目标 " + lbl)
							chip.Children(func() {
								ui.Text(c, lbl).FontSize(10.5).TextColor(pal.Ink).SingleLine()
							})
							if chip.Clicked() {
								p.bindChannel = t.Channel
								p.bindTargetID = t.TargetID
							}
						}
					})
				}

				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Wrap().Children(func() {
					ui.Box(c).Grow(1).MinWidth(160).Children(func() {
						braunTextField(c, pal, "im-bind-target-input", "目标 ID (Chat/User ID) *", "例如：chat-12345", &p.bindTargetID, false)
					})
					ui.Box(c).Grow(1).MinWidth(150).Children(func() {
						braunTextField(c, pal, "im-bind-bot-input", "绑定 Bot ID（可选）", "bot-1", &p.bindBotID, false)
					})
					ui.Box(c).Grow(1).MinWidth(170).Children(func() {
						braunTextField(c, pal, "im-bind-session-input", "绑定 Session Key（可选）", "agent::session", &p.bindSessionKey, false)
					})
					saveBind := primaryBtn(c, pal, "im-bind-submit", "plus", "保存绑定", busy != "" || strings.TrimSpace(p.bindTargetID) == "")
					if saveBind.Clicked() {
						p.upsertIMBinding()
					}
				})
			})
	})
}

func (p *Page) renderIMQuickPushCard(c *ui.Context, pal theme.Palette, targets []api.IMKnownTarget, busy, sendRes string, sendOK bool) {
	imCard(c, pal, "im-quick-push-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			imAccentBar(c, pal.Orange)
			ui.Text(c, "快捷发送测试").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
			ui.Box(c).Grow(1)
			ui.Text(c, "直连 IM Bridge 将文本、图片或文件推送到外部聊天").FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
		})

		renderInfoBanner(c, pal, sendOK, sendRes)

		// 4-Mode Segmented Track (1:1 ImBridgePage.tsx)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Row(c).Padding(2, 2).Gap(2).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
				for _, m := range []struct{ ID, Label string }{
					{"text", "发文字"},
					{"image", "发图片"},
					{"file", "发文件"},
					{"qr", "链接转码"},
				} {
					m := m
					sel := p.pushMode == m.ID || (p.pushMode == "" && m.ID == "text")
					mb := ui.ButtonBase(c).Key("im-push-mode-" + m.ID).Height(25).Padding(0, 10).Radius(6).Center().Cursor(ui.CursorPointer).Label("发送模式 " + m.Label)
					if sel {
						mb.Background(pal.CardBg).Border(1, pal.BorderStrong)
					}
					mb.Children(func() {
						fg := pal.Muted
						if sel {
							fg = pal.Ink
						}
						ui.Text(c, m.Label).FontSize(11.5).FontWeight(650).TextColor(fg).SingleLine()
					})
					if mb.Clicked() {
						p.pushMode = m.ID
					}
				}
			})

			ui.Box(c).Grow(1)

			// Push channel selector
			for _, opt := range []struct{ ID, Label string }{
				{"all", "全部已连通道"},
				{"wechat", "微信"},
				{"dingtalk", "钉钉"},
				{"telegram", "Telegram"},
			} {
				opt := opt
				sel := (p.pushChannel == "" && opt.ID == "all") || p.pushChannel == opt.ID
				btn := ui.ButtonBase(c).
					Key("im-push-ch-" + opt.ID).
					Height(25).
					Padding(0, 9).
					Radius(7).
					Center().
					Cursor(ui.CursorPointer).
					Label("推送通道 " + opt.Label)
				if sel {
					btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
				} else {
					btn.Background(pal.CanvasBg).Border(1, pal.Border)
				}
				btn.Children(func() {
					fg := pal.Muted
					if sel {
						fg = pal.Orange
					}
					ui.Text(c, opt.Label).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
				})
				if btn.Clicked() {
					p.pushChannel = opt.ID
				}
			}
		})

		ui.Row(c).FillWidth().Gap(10).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(160).Children(func() {
				braunTextField(c, pal, "im-push-target-input", "目标接收人 / 群 ID（可选）", "留空使用通道默认目标", &p.pushTarget, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(160).Children(func() {
				braunTextField(c, pal, "im-push-att-input", "附件 ID / 文件标识（可选）", "例如：att-001", &p.pushAttachmentID, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(160).Children(func() {
				braunTextField(c, pal, "im-push-sess-input", "关联会话 Key（可选）", "agent::session", &p.pushSessionKey, false)
			})
		})

		braunTextArea(c, pal, "im-push-text-input", "推送消息内容", "输入要发送到外部 IM 的文本通知、链接或文件说明…", &p.pushText, 76, 150, false)

		cliHint := "aoa im send --channel " + func() string {
			if p.pushChannel == "" || p.pushChannel == "all" {
				return "wechat"
			}
			return p.pushChannel
		}() + ` --text "任务执行完毕"`
		ui.Row(c).FillWidth().Padding(7, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.LCDBg).Children(func() {
			ui.Text(c, cliHint).Font("monospace").FontSize(10.5).TextColor(pal.LCDInk).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			cp := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("复制推送命令")
			cp.Children(func() { svgIcon(c, "copy", 12, pal.LCDInk) })
			if cp.Clicked() {
				c.WriteClipboard(cliHint)
				p.pushToast("已复制 CLI 推送命令", state.ToastSuccess)
			}
		})

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			canSend := strings.TrimSpace(p.pushText) != "" || strings.TrimSpace(p.pushAttachmentID) != ""
			sendBtn := primaryBtn(c, pal, "im-push-send-btn", "send", "立即推送", busy == "send" || !canSend)
			if sendBtn.Clicked() {
				p.sendIMMessage()
			}
		})
	})
}

func (p *Page) renderIMLogsCard(c *ui.Context, pal theme.Palette, logs []api.IMMessageLogEntry) {
	imCard(c, pal, "im-logs-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
			imAccentBar(c, pal.Emerald)
			ui.Text(c, fmt.Sprintf("最近收发与推送记录 (%d)", len(logs))).FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
		})
		if len(logs) == 0 {
			ui.Box(c).FillWidth().Padding(16, 12).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
				ui.Text(c, "暂无消息收发日志。触发测试推送或从外部 IM 发消息后将实时记录。").FontSize(12).TextColor(pal.Subtle).Wrap()
			})
			return
		}
		limit := len(logs)
		if limit > 15 {
			limit = 15
		}
		ui.Column(c).FillWidth().Gap(6).Children(func() {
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
				ui.Row(c).
					Key("im-log-" + lg.ID).
					FillWidth().
					Padding(8, 10).
					Gap(8).
					AlignItems(ui.Center).
					Radius(8).
					Background(pal.CanvasBg).
					Border(1, pal.Border).
					Children(func() {
						ui.Box(c).Size(22, 22).Radius(6).Background(dirBg).Center().Shrink(0).Children(func() {
							ui.Text(c, dirText).FontSize(10.5).FontWeight(750).TextColor(dirFg)
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, lg.Summary).FontSize(12).FontWeight(550).TextColor(pal.Ink).SingleLine().Ellipsis("…")
							ui.Text(c, imChannelLabel(lg.Channel)+" · "+lg.TargetID).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						})
						statusPill(c, pal, lg.Status, fg, bg, false)
						if lg.Timestamp != "" {
							ui.Text(c, compactTime(lg.Timestamp)).Font("monospace").FontSize(10).TextColor(pal.Subtle).Shrink(0)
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
	p.invalidate()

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
			p.invalidate()
			return
		}
		p.pushToast("已生成微信 iLink 登录二维码，请扫码确认", state.ToastInfo)
		if sess.QRImageURL != "" {
			p.fetchQRBitmapAsync(sess.QRImageURL)
		}
		p.invalidate()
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
	p.invalidate()

	go func() {
		defer func() {
			p.mu.Lock()
			p.imQRPolling = false
			p.mu.Unlock()
			p.invalidate()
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
		p.invalidate()
		return true
	case "expired", "error":
		p.stopWeChatQRPolling()
		p.invalidate()
		return true
	default:
		p.invalidate()
		return false
	}
}

func (p *Page) fetchQRBitmapAsync(imgURL string) {
	if p.client == nil || strings.TrimSpace(imgURL) == "" {
		return
	}
	p.mu.RLock()
	already := p.imQRBitmapURL == imgURL && p.imQRBitmap != nil
	p.mu.RUnlock()
	if already {
		return
	}
	go func(u string) {
		ctx, cancel := apiCtx()
		defer cancel()
		raw, err := p.client.FetchBytes(ctx, u)
		if err != nil || len(raw) == 0 {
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
		p.invalidate()
	}(imgURL)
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
		p.dtClientSecret = ""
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
		p.tgBotToken = ""
	default:
		return
	}

	p.mu.Lock()
	p.imActionBusy = "save-" + channel
	p.mu.Unlock()
	p.invalidate()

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
		} else {
			p.imError = "保存通道配置失败：" + err.Error()
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存配置失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(imChannelLabel(channel)+" 配置已保存", state.ToastSuccess)
		}
		p.invalidate()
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
	p.invalidate()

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
		p.invalidate()
	}()
}

func (p *Page) reconnectIMChannel(channel string) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.imActionBusy = "reconnect-" + channel
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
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
	botID := strings.TrimSpace(p.bindBotID)
	sessKey := strings.TrimSpace(p.bindSessionKey)
	p.bindTargetID = ""
	p.bindBotID = ""
	p.bindSessionKey = ""

	p.mu.Lock()
	p.imActionBusy = "bind"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		binding, err := p.client.UpsertIMBridgeBinding(ctx, ch, target, botID, sessKey)
		p.mu.Lock()
		p.imActionBusy = ""
		if err == nil {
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
		p.invalidate()
	}()
}

func (p *Page) deleteIMBinding(key string) {
	if p.client == nil || key == "" {
		return
	}
	p.mu.Lock()
	p.imActionBusy = "del-bind"
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
	}()
}

func (p *Page) sendIMMessage() {
	if p.client == nil {
		return
	}
	req := api.IMSendRequest{
		Channel:      strings.TrimSpace(p.pushChannel),
		Target:       strings.TrimSpace(p.pushTarget),
		Text:         strings.TrimSpace(p.pushText),
		AttachmentID: strings.TrimSpace(p.pushAttachmentID),
		SessionKey:   strings.TrimSpace(p.pushSessionKey),
	}
	if req.Text == "" && req.AttachmentID == "" {
		return
	}
	p.pushText = ""
	p.pushAttachmentID = ""

	p.mu.Lock()
	p.imActionBusy = "send"
	p.imSendResult = ""
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
	}()
}
