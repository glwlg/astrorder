package mobile

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// renderSetupView draws the Braun ET66 iOS native Server Setup & Smart LAN/WAN Route view.
func (m *MobileApp) renderSetupView() {
	c := ui.Current()

	m.mu.RLock()
	initCfg := m.cfg
	m.mu.RUnlock()

	if !m.setupInit {
		lanBuf := initCfg.LANURL
		wanBuf := initCfg.WANURL
		if lanBuf == "" && wanBuf == "" && initCfg.ActiveURL != "" {
			if looksLocalHost(serverHostLabel(initCfg.ActiveURL)) {
				lanBuf = initCfg.ActiveURL
			} else {
				wanBuf = initCfg.ActiveURL
			}
		}
		if m.setupLANSig == nil {
			m.setupLANSig = ui.NewSignal(lanBuf).OwnedWrite()
		} else {
			m.setupLANSig.Set(lanBuf)
		}
		if m.setupWANSig == nil {
			m.setupWANSig = ui.NewSignal(wanBuf).OwnedWrite()
		} else {
			m.setupWANSig.Set(wanBuf)
		}
		if m.setupTokenSig == nil {
			m.setupTokenSig = ui.NewSignal(initCfg.Token).OwnedWrite()
		} else {
			m.setupTokenSig.Set(initCfg.Token)
		}
		if m.setupVoiceKeepAliveSig == nil {
			m.setupVoiceKeepAliveSig = ui.NewSignal(initCfg.VoiceKeepAlive).OwnedWrite()
		} else {
			m.setupVoiceKeepAliveSig.Set(initCfg.VoiceKeepAlive)
		}
		if m.setupBiometricLockSig == nil {
			m.setupBiometricLockSig = ui.NewSignal(initCfg.BiometricLock).OwnedWrite()
		} else {
			m.setupBiometricLockSig.Set(initCfg.BiometricLock)
		}
		m.setupInit = true
	}

	botPad := float32(16)
	leftPad := float32(16)
	rightPad := float32(16)

	ui.Column().Key("mobile-setup-root").
		Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(func() s.Color { return m.currentPalette().CanvasBg }),
		).
		Children(func() {
			// Top header bar (MyGo root already insets SafeTop; negative margin bleeds bg cleanly behind status bar)
			ui.Dynamic(func() {
				m.uiRev.Track()
				if m.store != nil {
					_ = m.store.SessionsSig().Get()
					_ = m.store.ConnectionSig().Get()
					_ = m.store.ConnectedSig().Get()
					_ = m.store.DarkSig().Get()
				}
				p := m.currentPalette()

				m.mu.RLock()
				cfg := m.cfg
				client := m.client
				m.mu.RUnlock()

				hasEndpoint := false
				if client != nil {
					base, _ := client.Endpoint()
					hasEndpoint = strings.TrimSpace(base) != ""
				}
				var hasSessions bool
				if m.store != nil {
					m.store.Read(func(st *state.State) {
						hasSessions = len(st.Sessions) > 0
					})
				}
				canDismiss := hasEndpoint || cfg.ActiveURL != "" || hasSessions

				// MyGo window root already applies SafeArea() insets; avoid double SafeTop padding (P1-15).
				hdr := ui.Row().Key("mobile-setup-header").Style(
					s.Width(s.Fill),
					s.Padding(0, rightPad, 0, leftPad),
					s.Height(46),
					s.Align(s.Center),
					s.Justify(s.SpaceBetween),
					s.Background(p.SidebarBg),
					s.BorderColor(p.Border),
					s.NoShrink(true),
					s.BorderWidth(0, 0, 1, 0),
				)
				hdr.Children(func() {
					if canDismiss {
						backBtn := ui.ButtonBase().Key("mobile-setup-close").
							Style(
								s.MinWidth(64),
								s.Height(44),
								s.Padding(0, 6),
								s.Gap(4),
								s.Radius(10),
								s.Align(s.Center),
								s.Justify(s.Start),
								s.Cursor(s.CursorPointer),
								s.NoShrink(true),
								s.Hover(s.Background(p.CardHover)),
								s.Pressed(s.Background(p.CardHover)),
							).Label("返回")
						backBtn.Children(func() {
							if ic := theme.Icon("chevron-left"); ic != nil {
								ui.Icon(ic).Style(s.FontSize(17), s.TextColor(p.Orange))
							}
							ui.Text("返回").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(p.Orange), s.SingleLine(true))
						})
						backBtn.OnClick(func() {
							m.triggerHaptic()
							m.setupOpen = false
							m.notifyUI()
						})
					} else {
						ui.Box().Style(s.Width(64), s.NoShrink(true))
					}

					ui.Text("服务器与线路").
						Style(s.FontSize(16), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))

					ui.Box().Style(s.Width(64), s.NoShrink(true))
				})
			})

			// Scrollable setup form body (stable container so text inputs & switches never remount on typing/status changes)
			ui.ScrollView().Key("mobile-setup-scroll").
				Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
				Children(func() {
					ui.Column().
						Style(s.Width(s.Fill), s.Padding(18, rightPad, botPad+12, leftPad), s.Gap(16)).
						Children(func() {
							// 1. Brand Hero Card & live telemetry status pill
							ui.Dynamic(func() {
								m.uiRev.Track()
								if m.store != nil {
									_ = m.store.ConnectionSig().Get()
									_ = m.store.ConnectedSig().Get()
									_ = m.store.DarkSig().Get()
								}
								if c != nil {
									_ = c.SafeArea().Get()
								}
								p := m.currentPalette()

								m.mu.RLock()
								cfg := m.cfg
								probeBusy := m.routeProbeBusy
								probeMsg := m.routeProbeMsg
								routeKind := m.routeKind
								m.mu.RUnlock()

								var connected bool
								var connectionErr string
								if m.store != nil {
									m.store.Read(func(st *state.State) {
										connected = st.Connected
										connectionErr = st.ConnectionError
									})
								}

								ui.Column().Key("mobile-setup-hero").
									Style(s.Width(s.Fill), s.Padding(18, 16), s.Gap(12), s.Radius(16), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border)).
									Children(func() {
										ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Center)).Children(func() {
											if bmp := theme.BrandLogo(p.Dark); bmp != nil {
												ui.Image(bmp).Fit(ui.Contain).Style(s.Width(44), s.Height(44), s.Radius(11), s.NoShrink(true))
											}
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
												brandTitle := "星序 · 移动工作台"
												brandDesc := "LAN 650ms 极速直连与 WAN 自动回退"
												switch runtime.GOOS {
												case "ios":
													brandTitle = "星序 · iOS 原生终端"
													brandDesc = "原生 Metal 渲染 · LAN 650ms 极速直连与 WAN 自动回退"
												case "js":
													brandTitle = "星序 · Mobile Web 终端"
													brandDesc = "浏览器 WASM 渲染 · 智能线路连接与实时同步"
												}
												ui.Text(brandTitle).
													Style(s.FontSize(17), s.FontWeight(700), s.TextColor(p.Ink), s.SingleLine(true))
												ui.Text(brandDesc).
													Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(p.Muted))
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
										} else if connected {
											statusDotCol = p.Emerald
											statusLabel = fmt.Sprintf("已连接 · %s (%s)", routeKindDisplayLabel(routeKind), serverHostLabel(cfg.ActiveURL))
											statusBg = p.EmeraldSoft
										} else if connectionErr != "" {
											statusDotCol = p.Red
											statusLabel = "连接异常：" + connectionErr
											statusBg = p.RedSoft
										}

										ui.Row().Key("mobile-setup-status-pill").
											Style(s.Width(s.Fill), s.Padding(9, 12), s.Gap(8), s.Radius(10), s.Background(statusBg), s.Align(s.Center)).
											Children(func() {
												if probeBusy {
													theme.LiveSpinner(p, 14)
												} else {
													theme.StatusDot(statusDotCol, 7.5)
												}
												ui.Text(statusLabel).
													Style(s.FontSize(12), s.FontWeight(550), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0))
											})
									})
							})

							// 2. Server Address Form Card (STABLE: TextInputs keep focus across probe/status updates)
							ui.Column().Key("mobile-setup-form").
								Style(
									s.Width(s.Fill),
									s.Padding(16),
									s.Gap(14),
									s.Radius(16),
									s.Background(func() s.Color { return m.currentPalette().CardBg }),
									s.BorderWidth(1),
									s.BorderColor(func() s.Color { return m.currentPalette().Border }),
								).
								Children(func() {
									m.renderSetupURLField(
										"setup-lan-field",
										"局域网地址 (LAN)",
										"Wi-Fi 优先 · 650ms",
										"http://192.168.1.x:30001",
										m.setupLANSig,
										false,
									)
									m.renderSetupURLField(
										"setup-wan-field",
										"公网地址 (WAN)",
										"5G / 外出回退",
										"https://astrorder.example.com",
										m.setupWANSig,
										false,
									)
									m.renderSetupURLField(
										"setup-token-field",
										"访问令牌 (Token)",
										"可选 · Bearer",
										"输入后端访问令牌",
										m.setupTokenSig,
										true,
									)
								})

							// 3. Native Platform Preferences Card (P0-6: hide unsupported fake toggles on Web WASM / desktop)
							showVoicePref := runtime.GOOS == "ios"
							showBioPref := m.BiometricsSupported()
							if showVoicePref || showBioPref {
								ui.Column().Key("mobile-setup-prefs").
									Style(
										s.Width(s.Fill),
										s.Padding(6, 16),
										s.Radius(16),
										s.Background(func() s.Color { return m.currentPalette().CardBg }),
										s.BorderWidth(1),
										s.BorderColor(func() s.Color { return m.currentPalette().Border }),
									).
									Children(func() {
										if showVoicePref {
											voiceAttrs := []s.Attr{
												s.Width(s.Fill),
												s.MinHeight(48),
												s.Gap(12),
												s.Align(s.Center),
												s.Justify(s.SpaceBetween),
											}
											if showBioPref {
												voiceAttrs = append(voiceAttrs,
													s.BorderColor(func() s.Color { return m.currentPalette().Border }),
													s.BorderWidth(0, 0, 1, 0),
												)
											}
											ui.Row().Key("setup-pref-voice").
												Style(voiceAttrs...).
												Children(func() {
													ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
														ui.Text("后台语音保活").Style(s.FontSize(14), s.FontWeight(550), s.TextColor(func() s.Color { return m.currentPalette().Ink }), s.SingleLine(true))
														ui.Text("锁屏或切到后台时维持音频会话").Style(s.FontSize(11.5), s.TextColor(func() s.Color { return m.currentPalette().Muted }), s.SingleLine(true))
													})
													ui.Switch(m.setupVoiceKeepAliveSig, "").
														Key("setup-switch-voice").
														Label("后台语音保活").
														OnChange(func() {
															voiceKeepAlive := m.setupVoiceKeepAliveSig.Peek()
															m.triggerHaptic()
															m.SetVoiceKeepAlive(voiceKeepAlive)
														})
												})
										}

										if showBioPref {
											ui.Row().Key("setup-pref-bio").
												Style(s.Width(s.Fill), s.MinHeight(48), s.Gap(12), s.Align(s.Center), s.Justify(s.SpaceBetween)).
												Children(func() {
													ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
														ui.Text("面容 ID / 生物识别锁").Style(s.FontSize(14), s.FontWeight(550), s.TextColor(func() s.Color { return m.currentPalette().Ink }), s.SingleLine(true))
														ui.Text("回到前台时验证身份").Style(s.FontSize(11.5), s.TextColor(func() s.Color { return m.currentPalette().Muted }), s.SingleLine(true))
													})
													ui.Switch(m.setupBiometricLockSig, "").
														Key("setup-switch-bio").
														Label("面容 ID 锁").
														OnChange(func() {
															bioLock := m.setupBiometricLockSig.Peek()
															m.triggerHaptic()
															m.SetBiometricLock(bioLock)
														})
												})
										}
									})
							}

							// 4. Primary & Smart Probe Actions
							ui.Column().Key("mobile-setup-actions").
								Style(s.Width(s.Fill), s.Gap(10)).
								Children(func() {
									connectBtn := ui.ButtonBase().Key("mobile-setup-connect-btn").
										Style(
											s.Width(s.Fill),
											s.Height(48),
											s.Radius(12),
											s.Gap(8),
											s.Align(s.Center),
											s.Justify(s.Center),
											s.Background(func() s.Color { return m.currentPalette().Orange }),
											s.Pressed(s.Opacity(0.84)),
											s.Cursor(s.CursorPointer),
										).
										Label("连接服务器")
									connectBtn.Children(func() {
										if ic := theme.Icon("wifi"); ic != nil {
											ui.Icon(ic).Style(s.FontSize(16), s.TextColor(s.Hex("#FFFFFF")))
										}
										ui.Text("保存并连接").
											Style(s.FontSize(15), s.FontWeight(650), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
									})
									connectBtn.OnClick(func() {
										m.triggerHaptic()
										m.submitSetupConfig()
									})

									ui.Dynamic(func() {
										m.uiRev.Track()
										if m.store != nil {
											_ = m.store.ConnectionSig().Get()
											_ = m.store.ConnectedSig().Get()
											_ = m.store.DarkSig().Get()
										}
										if c != nil {
											_ = c.SafeArea().Get()
										}
										p := m.currentPalette()

										m.mu.RLock()
										probeBusy := m.routeProbeBusy
										m.mu.RUnlock()

										probeLabel := "智能探测 LAN / WAN 线路"
										if probeBusy {
											probeLabel = "正在测速探测…"
										}
										probeBtn := ui.ButtonBase().Key("mobile-setup-probe-btn").
											Style(
												s.Width(s.Fill),
												s.Height(44),
												s.Radius(12),
												s.Gap(8),
												s.Align(s.Center),
												s.Justify(s.Center),
												s.Background(p.CardBg),
												s.BorderWidth(1),
												s.BorderColor(p.BorderStrong),
												s.Hover(s.Background(p.CardHover)),
												s.Pressed(s.Background(p.CardHover)),
												s.Cursor(s.CursorPointer),
											).
											Label(probeLabel)
										probeBtn.Children(func() {
											if probeBusy {
												theme.LiveSpinner(p, 14)
											} else if ic := theme.Icon("activity"); ic != nil {
												ui.Icon(ic).Style(s.FontSize(15), s.TextColor(p.Ink))
											}
											ui.Text(probeLabel).
												Style(s.FontSize(14), s.FontWeight(600), s.TextColor(p.Ink), s.SingleLine(true))
										})
										probeBtn.OnClick(func() {
											m.mu.RLock()
											busy := m.routeProbeBusy
											m.mu.RUnlock()
											if busy {
												return
											}
											m.triggerHaptic()
											m.runSetupRouteProbe()
										})
									})
								})

							// Helpful footer hint
							ui.Text("提示：支持直接输入 IP:端口（如 192.168.1.50:30001）或域名，也支持通过 astrorder://connect 深链一键导入配置。").
								Style(s.FontSize(11.5), s.LineHeight(1.45), s.TextColor(func() s.Color { return m.currentPalette().Subtle }))
						})
				})
		})
}

func (m *MobileApp) renderSetupURLField(
	key, title, badge, placeholder string,
	sig *ui.Signal[string],
	secret bool,
) {
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(func() s.Color { return m.currentPalette().Ink }), s.SingleLine(true))
			ui.Box().
				Style(s.Padding(2, 7), s.Radius(6), s.Background(func() s.Color { return m.currentPalette().WellBg })).
				Children(func() {
					ui.Text(badge).Style(s.FontSize(10.5), s.TextColor(func() s.Color { return m.currentPalette().Muted }), s.SingleLine(true))
				})
		})

		well := ui.Row().
			Style(
				s.Width(s.Fill),
				s.Height(44),
				s.Padding(0, 12),
				s.Gap(8),
				s.Radius(10),
				s.Background(func() s.Color { return m.currentPalette().WellBg }),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color { return m.currentPalette().Border }),
				s.Shadow(func() s.BoxShadow {
					if m.currentPalette().Dark {
						return s.BoxShadow{}
					}
					return s.BoxShadow{X: 0, Y: 1, Blur: 2, Spread: 0, Color: s.RGBA(24, 23, 19, 0.06), Inset: true}
				}),
				s.Align(s.Center),
			)
		well.Children(func() {
			iconName := "server"
			if secret {
				iconName = "key"
			}
			if ic := theme.Icon(iconName); ic != nil {
				ui.Icon(ic).Style(s.FontSize(15), s.TextColor(func() s.Color { return m.currentPalette().Subtle }), s.NoShrink(true))
			}
			in := ui.TextInputBase(sig).
				Placeholder(placeholder).
				Capitalize(ui.CapitalizeNone).
				Autocorrect(false)
			if secret {
				in = in.Password(true)
			} else {
				in = in.Keyboard(ui.KeyboardURL)
			}
			in.Key(key+"-input").
				Style(
					s.Grow(1),
					s.MinWidth(0),
					s.FontSize(14),
					s.TextColor(func() s.Color { return m.currentPalette().Ink }),
					s.PlaceholderColor(func() s.Color { return m.currentPalette().Subtle }),
				).
				Label(title)
		})
	})
}

func (m *MobileApp) buildDraftServerConfig() (ServerConfig, error) {
	m.mu.RLock()
	cur := m.cfg
	m.mu.RUnlock()

	var rawLAN, rawWAN, rawTok string
	if m.setupLANSig != nil {
		rawLAN = m.setupLANSig.Peek()
	}
	if m.setupWANSig != nil {
		rawWAN = m.setupWANSig.Peek()
	}
	if m.setupTokenSig != nil {
		rawTok = m.setupTokenSig.Peek()
	}

	lan := normalizeServerURL(rawLAN)
	wan := normalizeServerURL(rawWAN)
	tok := strings.TrimSpace(rawTok)

	if strings.TrimSpace(rawLAN) != "" && lan == "" {
		return ServerConfig{}, fmt.Errorf("局域网地址格式无效")
	}
	if strings.TrimSpace(rawWAN) != "" && wan == "" {
		return ServerConfig{}, fmt.Errorf("公网地址格式无效")
	}
	if lan == "" && wan == "" {
		return ServerConfig{}, fmt.Errorf("请至少填写局域网或公网服务器地址")
	}

	active := lan
	if active == "" {
		active = wan
	}
	next := cur
	next.LANURL = lan
	next.WANURL = wan
	next.ActiveURL = active
	next.Token = tok
	return next, nil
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
	m.notifyUI()

	go func(cfg ServerConfig) {
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		bestURL, kind, pErr := ProbeBestServerURL(ctx, cfg)
		elapsed := time.Since(started).Milliseconds()

		m.mu.Lock()
		m.routeProbeBusy = false
		if pErr != nil {
			if errors.Is(pErr, ErrProbeUnauthorized) {
				m.routeProbeMsg = "令牌校验失败（HTTP 401/403），请检查访问令牌"
			} else {
				m.routeProbeMsg = fmt.Sprintf("探测失败：%v", pErr)
			}
		} else {
			m.routeKind = kind
			m.routeProbeMsg = fmt.Sprintf("已选择 %s 线路 (%s · %dms)", routeKindDisplayLabel(kind), serverHostLabel(bestURL), elapsed)
		}
		m.mu.Unlock()
		m.notifyUI()
	}(nextCfg)
}
