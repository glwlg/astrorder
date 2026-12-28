package mobile

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderSetupView draws the Braun ET66 iOS native Server Setup & Smart LAN/WAN Route view.
func (m *MobileApp) renderSetupView(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.mu.RLock()
	cfg := m.cfg
	probeBusy := m.routeProbeBusy
	probeMsg := m.routeProbeMsg
	routeKind := m.routeKind
	client := m.client
	m.mu.RUnlock()

	if !m.setupInit {
		m.setupLANBuf = cfg.LANURL
		m.setupWANBuf = cfg.WANURL
		if m.setupLANBuf == "" && m.setupWANBuf == "" && cfg.ActiveURL != "" {
			if looksLocalHost(serverHostLabel(cfg.ActiveURL)) {
				m.setupLANBuf = cfg.ActiveURL
			} else {
				m.setupWANBuf = cfg.ActiveURL
			}
		}
		m.setupTokenBuf = cfg.Token
		m.setupInit = true
	}

	hasEndpoint := false
	if client != nil {
		base, _ := client.Endpoint()
		hasEndpoint = strings.TrimSpace(base) != ""
	}
	var hasSessions bool
	m.store.Read(func(st *state.State) {
		hasSessions = len(st.Sessions) > 0
	})
	canDismiss := hasEndpoint || cfg.ActiveURL != "" || hasSessions

	botPad := float32(16)
	leftPad := float32(16)
	rightPad := float32(16)

	ui.Column(c.Key("mobile-setup-root")).
		Fill().
		Background(p.CanvasBg).
		Children(func() {
			// Top header bar (MyGo root already insets SafeTop; negative margin bleeds bg cleanly behind status bar)
			hdr := ui.Row(c.Key("mobile-setup-header")).
				FillWidth().
				Padding(snap.SafeTop, rightPad, 0, leftPad).
				Height(46+snap.SafeTop).
				AlignItems(ui.Center).
				Justify(ui.SpaceBetween).
				Background(p.SidebarBg).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Shrink(0)
			if snap.SafeTop > 0 {
				hdr.Margin(-snap.SafeTop, 0, 0, 0)
			}
			hdr.Children(func() {
					if canDismiss {
						backBtn := ui.ButtonBase(c.Key("mobile-setup-close")).
							MinWidth(64).
							Height(40).
							Padding(0, 6).
							Gap(4).
							Radius(10).
							AlignItems(ui.Center).
							Justify(ui.Start).
							Cursor(ui.CursorPointer).
							Label("返回").
							Shrink(0)
						if backBtn.Pressed() || backBtn.Hovered() {
							backBtn.Background(p.CardHover)
						}
						backBtn.Children(func() {
							if ic := theme.Icon("chevron-left"); ic != nil {
								ui.Icon(c, ic).FontSize(17).TextColor(p.Orange)
							}
							ui.Text(c, "返回").FontSize(14).FontWeight(600).TextColor(p.Orange).SingleLine()
						})
						if backBtn.Clicked() {
							m.triggerHaptic()
							m.setupOpen = false
							m.Invalidate()
						}
					} else {
						ui.Box(c).Width(64).Shrink(0)
					}

					ui.Text(c, "服务器与线路").
						FontSize(16).
						FontWeight(650).
						TextColor(p.Ink).
						SingleLine()

					ui.Box(c).Width(64).Shrink(0)
				})

			// Scrollable setup form body
			ui.Scroll(c.Key("mobile-setup-scroll")).
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					ui.Column(c).
						FillWidth().
						Padding(18, rightPad, botPad+12, leftPad).
						Gap(16).
						Children(func() {
							// 1. Brand Hero Card
							ui.Column(c.Key("mobile-setup-hero")).
								FillWidth().
								Padding(18, 16).
								Gap(12).
								Radius(16).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
										if bmp := theme.BrandLogo(p.Dark); bmp != nil {
											ui.Image(c, bmp).Size(44, 44).Fit(ui.Contain).Radius(11).Shrink(0)
										}
										ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
											ui.Text(c, "星序 · iOS 原生终端").
												FontSize(17).
												FontWeight(700).
												TextColor(p.Ink).
												SingleLine()
											ui.Text(c, "原生 Metal 渲染 · LAN 650ms 极速直连与 WAN 自动回退").
												FontSize(12).
												LineHeight(1.4).
												TextColor(p.Muted)
										})
									})

									// Live route / probe telemetry pill
									statusDotCol := p.Subtle
									statusLabel := "等待配置 Astrorder 后端地址"
									statusBg := p.WellBg
									if probeBusy {
										statusDotCol = p.Blue
										statusLabel = firstNonEmpty(probeMsg, "正在探测最佳线路…")
										statusBg = p.BlueSoft
									} else if probeMsg != "" {
										statusLabel = probeMsg
										if strings.Contains(probeMsg, "失败") || strings.Contains(probeMsg, "不可达") {
											statusDotCol = p.Red
											statusBg = p.RedSoft
										} else {
											statusDotCol = p.Emerald
											statusBg = p.EmeraldSoft
										}
									} else if snap.Connected {
										statusDotCol = p.Emerald
										statusLabel = fmt.Sprintf("已连接 · %s (%s)", routeKindDisplayLabel(routeKind), serverHostLabel(cfg.ActiveURL))
										statusBg = p.EmeraldSoft
									} else if snap.ConnectionError != "" {
										statusDotCol = p.Red
										statusLabel = "连接异常：" + snap.ConnectionError
										statusBg = p.RedSoft
									}

									ui.Row(c.Key("mobile-setup-status-pill")).
										FillWidth().
										Padding(9, 12).
										Gap(8).
										Radius(10).
										Background(statusBg).
										AlignItems(ui.Center).
										Children(func() {
											if probeBusy {
												theme.LiveSpinner(c, p, 14)
											} else {
												theme.StatusDot(c, statusDotCol, 7.5)
											}
											ui.Text(c, statusLabel).
												FontSize(12).
												FontWeight(550).
												TextColor(p.Ink).
												Grow(1).
												MinWidth(0)
										})
								})

							// 2. Server Address Form Card
							ui.Column(c.Key("mobile-setup-form")).
								FillWidth().
								Padding(16).
								Gap(14).
								Radius(16).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									renderSetupURLField(
										c, p,
										"setup-lan-field",
										"局域网地址 (LAN)",
										"Wi-Fi 优先 · 650ms",
										"http://192.168.1.x:30001",
										&m.setupLANBuf,
										false,
									)
									renderSetupURLField(
										c, p,
										"setup-wan-field",
										"公网地址 (WAN)",
										"5G / 外出回退",
										"https://astrorder.example.com",
										&m.setupWANBuf,
										false,
									)
									renderSetupURLField(
										c, p,
										"setup-token-field",
										"访问令牌 (Token)",
										"可选 · Bearer",
										"输入后端访问令牌",
										&m.setupTokenBuf,
										true,
									)
								})

							// 3. Native iOS Preferences Card
							ui.Column(c.Key("mobile-setup-prefs")).
								FillWidth().
								Padding(6, 16).
								Radius(16).
								Background(p.CardBg).
								Border(1, p.Border).
								Children(func() {
									voiceKeepAlive := cfg.VoiceKeepAlive
									ui.Row(c.Key("setup-pref-voice")).
										FillWidth().
										MinHeight(48).
										Gap(12).
										AlignItems(ui.Center).
										Justify(ui.SpaceBetween).
										BorderWidth(0, 0, 1, 0).
										BorderColor(p.Border).
										Children(func() {
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Text(c, "后台语音保活").FontSize(14).FontWeight(550).TextColor(p.Ink).SingleLine()
												ui.Text(c, "锁屏或切到后台时维持音频会话").FontSize(11.5).TextColor(p.Muted).SingleLine()
											})
											sw := ui.Switch(c.Key("setup-switch-voice"), &voiceKeepAlive).Label("后台语音保活")
											if sw.Changed() {
												m.triggerHaptic()
												m.mu.Lock()
												m.cfg.VoiceKeepAlive = voiceKeepAlive
												updated := m.cfg
												m.mu.Unlock()
												_ = SaveServerConfig(updated)
											}
										})

									bioLock := cfg.BiometricLock
									ui.Row(c.Key("setup-pref-bio")).
										FillWidth().
										MinHeight(48).
										Gap(12).
										AlignItems(ui.Center).
										Justify(ui.SpaceBetween).
										Children(func() {
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Text(c, "面容 ID / 生物识别锁").FontSize(14).FontWeight(550).TextColor(p.Ink).SingleLine()
												ui.Text(c, "回到前台时验证身份").FontSize(11.5).TextColor(p.Muted).SingleLine()
											})
											sw := ui.Switch(c.Key("setup-switch-bio"), &bioLock).Label("面容 ID 锁")
											if sw.Changed() {
												m.triggerHaptic()
												m.mu.Lock()
												m.cfg.BiometricLock = bioLock
												updated := m.cfg
												m.mu.Unlock()
												_ = SaveServerConfig(updated)
											}
										})
								})

							// 4. Primary & Smart Probe Actions
							ui.Column(c.Key("mobile-setup-actions")).
								FillWidth().
								Gap(10).
								Children(func() {
									connectBtn := ui.ButtonBase(c.Key("mobile-setup-connect-btn")).
										FillWidth().
										Height(48).
										Radius(12).
										Gap(8).
										AlignItems(ui.Center).
										Justify(ui.Center).
										Background(p.Orange).
										Cursor(ui.CursorPointer).
										Label("连接服务器")
									if connectBtn.Pressed() {
										connectBtn.Background(p.Orange.Alpha(0.84))
									}
									connectBtn.Children(func() {
										if ic := theme.Icon("wifi"); ic != nil {
											ui.Icon(c, ic).FontSize(16).TextColor(ui.Hex("#FFFFFF"))
										}
										ui.Text(c, "保存并连接").
											FontSize(15).
											FontWeight(650).
											TextColor(ui.Hex("#FFFFFF")).
											SingleLine()
									})
									if connectBtn.Clicked() {
										m.triggerHaptic()
										m.submitSetupConfig()
									}

									probeLabel := "智能探测 LAN / WAN 线路"
									if probeBusy {
										probeLabel = "正在测速探测…"
									}
									probeBtn := ui.ButtonBase(c.Key("mobile-setup-probe-btn")).
										FillWidth().
										Height(44).
										Radius(12).
										Gap(8).
										AlignItems(ui.Center).
										Justify(ui.Center).
										Background(p.CardBg).
										Border(1, p.BorderStrong).
										Cursor(ui.CursorPointer).
										Label(probeLabel)
									if probeBtn.Pressed() || probeBtn.Hovered() {
										probeBtn.Background(p.CardHover)
									}
									probeBtn.Children(func() {
										if probeBusy {
											theme.LiveSpinner(c, p, 14)
										} else if ic := theme.Icon("activity"); ic != nil {
											ui.Icon(c, ic).FontSize(15).TextColor(p.Ink)
										}
										ui.Text(c, probeLabel).
											FontSize(14).
											FontWeight(600).
											TextColor(p.Ink).
											SingleLine()
									})
									if probeBtn.Clicked() && !probeBusy {
										m.triggerHaptic()
										m.runSetupRouteProbe()
									}
								})

							// Helpful footer hint
							ui.Text(c, "提示：支持直接输入 IP:端口（如 192.168.1.50:30001）或域名，也支持通过 astrorder://connect 深链一键导入配置。").
								FontSize(11.5).
								LineHeight(1.45).
								TextColor(p.Subtle)
						})
				})
		})
}

func renderSetupURLField(
	c *ui.Context,
	p theme.Palette,
	key, title, badge, placeholder string,
	buf *string,
	secret bool,
) {
	ui.Column(c.Key(key)).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(p.Ink).SingleLine()
			ui.Box(c).
				Padding(2, 7).
				Radius(6).
				Background(p.WellBg).
				Children(func() {
					ui.Text(c, badge).FontSize(10.5).TextColor(p.Muted).SingleLine()
				})
		})

		well := ui.Row(c).
			FillWidth().
			Height(44).
			Padding(0, 12).
			Gap(8).
			Radius(10).
			Background(p.WellBg).
			Border(1, p.Border).
			AlignItems(ui.Center)
		if !p.Dark {
			well.InsetShadow(0, 1, 2, 0, ui.RGBA(24, 23, 19, 0.06))
		}
		well.Children(func() {
			iconName := "server"
			if secret {
				iconName = "key"
			}
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(c, ic).FontSize(15).TextColor(p.Subtle).Shrink(0)
			}
			in := ui.TextInputBase(c.Key(key+"-input"), buf).
				Grow(1).
				MinWidth(0).
				Placeholder(placeholder).
				Label(title).
				FontSize(14).
				TextColor(p.Ink).
				PlaceholderColor(p.Subtle).
				Capitalize(ui.CapitalizeNone).
				Autocorrect(false)
			if secret {
				in.Password()
			} else {
				in.Keyboard(ui.KeyboardURL)
			}
		})
	})
}

func (m *MobileApp) buildDraftServerConfig() (ServerConfig, error) {
	m.mu.RLock()
	cur := m.cfg
	m.mu.RUnlock()

	lan := normalizeServerURL(m.setupLANBuf)
	wan := normalizeServerURL(m.setupWANBuf)
	tok := strings.TrimSpace(m.setupTokenBuf)

	if strings.TrimSpace(m.setupLANBuf) != "" && lan == "" {
		return ServerConfig{}, fmt.Errorf("局域网地址格式无效")
	}
	if strings.TrimSpace(m.setupWANBuf) != "" && wan == "" {
		return ServerConfig{}, fmt.Errorf("公网地址格式无效")
	}
	if lan == "" && wan == "" {
		return ServerConfig{}, fmt.Errorf("请至少填写局域网或公网服务器地址")
	}

	active := lan
	if active == "" {
		active = wan
	}
	return ServerConfig{
		LANURL:         lan,
		WANURL:         wan,
		ActiveURL:      active,
		Token:          tok,
		BiometricLock:  cur.BiometricLock,
		VoiceKeepAlive: cur.VoiceKeepAlive,
	}, nil
}

func (m *MobileApp) submitSetupConfig() {
	nextCfg, err := m.buildDraftServerConfig()
	if err != nil {
		m.pushToast(err.Error(), state.ToastWarning)
		return
	}
	m.mu.Lock()
	m.routeProbeMsg = ""
	m.mu.Unlock()

	m.setupOpen = false
	m.applyServerConfig(nextCfg)
	m.pushToast("已保存服务器配置，正在连接…", state.ToastSuccess)
}

func (m *MobileApp) runSetupRouteProbe() {
	nextCfg, err := m.buildDraftServerConfig()
	if err != nil {
		m.pushToast(err.Error(), state.ToastWarning)
		return
	}
	m.mu.Lock()
	m.routeProbeBusy = true
	m.routeProbeMsg = "正在探测 LAN / WAN 连通性…"
	m.mu.Unlock()
	m.Invalidate()

	go func(cfg ServerConfig) {
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		bestURL, kind, pErr := ProbeBestServerURL(ctx, cfg)
		elapsed := time.Since(started).Milliseconds()

		m.mu.Lock()
		m.routeProbeBusy = false
		if pErr != nil {
			m.routeProbeMsg = fmt.Sprintf("探测失败：%v", pErr)
		} else {
			m.routeKind = kind
			m.routeProbeMsg = fmt.Sprintf("已选择 %s 线路 (%s · %dms)", routeKindDisplayLabel(kind), serverHostLabel(bestURL), elapsed)
		}
		m.mu.Unlock()
		m.Invalidate()
	}(nextCfg)
}
