package meetings

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderCompanionModal(pal theme.Palette, snap pageSnapshot) {
	c := ui.Current()
	// Populate pairing defaults lazily if still empty.
	if p.pairingServerURLSig.Peek() == "" && p.client != nil {
		p.populatePairingForm(snap.NetworkCfg)
	}
	downloadURL := ""
	if p.client != nil {
		downloadURL = p.client.CompanionDownloadURL()
	}

	sizeReader := c.Size()
	modalWAttr := s.Width(func() float32 {
		winW := sizeReader.Get().Width
		modalW := float32(640)
		if winW > 48 && modalW > winW-32 {
			modalW = winW - 32
		}
		return modalW
	})
	maxModalHAttr := s.MaxHeight(func() float32 {
		winH := sizeReader.Get().Height
		maxModalH := float32(640)
		if winH > 64 && maxModalH > winH-48 {
			maxModalH = winH - 48
		}
		return maxModalH
	})

	closeModal := func() {
		p.companionModalOpen = false
		p.bump()
	}

	ui.Overlay(func() {
		backdrop := ui.Column().Key("companion-modal-backdrop").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Background(pal.OverlayBackdrop))

		backdrop.Children(func() {
			panel := ui.Column().Key("companion-modal-panel").
				Style(modalWAttr, maxModalHAttr, s.Radius(12), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: -6, Color: s.RGBA(0, 0, 0, 0.35)}), s.Overflow(s.Clip)).
				OverlayShortcut(0, ui.KeyEscape, closeModal).
				OnPressOutside(closeModal)

			panel.Children(func() {
				// Modal Header
				ui.Row().Key("companion-modal-header").
					Style(s.Width(s.Fill), s.Padding(14, 18), s.Gap(10), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Box().
							Style(s.Width(32), s.Height(32), s.Radius(8), s.Background(pal.OrangeSoft), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
							Children(func() {
								if bmp := theme.UIIconBitmap("channels"); bmp != nil {
									ui.Image(bmp).Fit(ui.Contain).Style(s.Width(20), s.Height(20))
								} else if svg := theme.Icon("wifi"); svg != nil {
									ui.Icon(svg).Style(s.FontSize(15), s.TextColor(pal.Orange))
								}
							})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
							ui.Text("远程音频伴侣（RDP 跨机采音）").Style(s.FontSize(14.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
							ui.Text("在公司笔记本运行轻量伴侣，即可在远程桌面内一键遥控原生双轨录音与语音输入").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
						})

						refBtn := smallGhostButton(pal, "companion-refresh-btn", "refresh", "刷新设备")
						refBtn.OnClick(func() {
							p.refreshCompanionsAsync()
							p.refreshNetworkConfigAsync()
						})

						closeBtn := smallGhostButton(pal, "companion-close-btn", "x", "关闭伴侣面板")
						closeBtn.OnClick(closeModal)
					})

				// Scrollable Modal Body
				ui.ScrollView().Key("companion-modal-scroll").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
					Children(func() {
						ui.Column().Key("companion-modal-body").
							Style(s.Width(s.Fill), s.Padding(16, 18), s.Gap(14)).
							Children(func() {
								// Recording Source Selection Section: Local vs Remote Companions
								ui.Column().Key("companion-sources-section").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
										ui.Textf("录音采集源 · 在线伴侣 (%d)", len(snap.Companions)).
											Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
										if snap.LoadingCompanions {
											theme.LiveSpinner(pal, 13)
										}
									})

									// Local Device Card
									localSelected := p.selectedCompanionID == "" || p.selectedCompanionID == "local"
									localBorder := pal.Border
									localBg := pal.CardActive
									if localSelected {
										localBorder = pal.Orange
										localBg = pal.OrangeSoft
									}
									ui.Row().Key("companion-source-local").
										Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Background(localBg), s.BorderWidth(1), s.BorderColor(localBorder)).
										Children(func() {
											theme.StatusDot(pal.Emerald, 8)
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
												ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
													ui.Text("本机设备（Local WASAPI）").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
													badgePill(pal, "默认本地", pal.WellBg, pal.Muted)
												})
												ui.Text("直接采集当前主机的麦克风与系统环回音频").Style(s.FontSize(11.5), s.TextColor(pal.Muted))
											})
											if localSelected {
												badgePill(pal, "当前录音源 ✓", pal.Orange, s.Hex("#FFFFFF"))
											} else {
												useLocalBtn := smallGhostButton(pal, "companion-pick-local", "mic", "使用本机设备")
												useLocalBtn.OnClick(func() {
													p.selectedCompanionID = "local"
													p.syncRecordingInputsToLocked()
													p.pushToast("会议录音源已切回本机设备", state.ToastSuccess)
													p.bump()
												})
											}
										})

									// Connected Remote Companions List
									if len(snap.Companions) == 0 {
										ui.Row().Key("companion-empty-card").
											Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(8), s.Align(s.Center), s.Radius(8), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
											Children(func() {
												if svg := theme.Icon("wifi-off"); svg != nil {
													ui.Icon(svg).Style(s.FontSize(15), s.TextColor(pal.Subtle), s.NoShrink(true))
												}
												ui.Text("暂无在线远程音频伴侣。在目标设备下载并运行 astrorder-companion.exe 完成配对后会自动显示在此处。").
													Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(pal.Muted), s.Grow(1), s.MinWidth(0))
											})
									} else {
										for _, comp := range snap.Companions {
											comp := comp
											p.renderCompanionRow(pal, comp, snap.Recording, snap.PreferredVoiceCompID)
										}
									}
								})

								ui.Divider().Style(s.Background(pal.Border))

								// 1-Click Download & Pairing Guide Section
								ui.Column().Key("companion-pairing-guide").Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
									ui.Text("安装与配对指南").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink))

									// Step 1: Download companion binary
									ui.Row().Key("companion-step-1").
										Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border)).
										Children(func() {
											ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
												ui.Text("1. 下载并运行 astrorder-companion.exe").Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
												ui.Text("单文件托盘程序，支持一键开启 Windows 开机自启与低延迟原生 WASAPI 双轨采音。").
													Style(s.FontSize(11.5), s.TextColor(pal.Muted))
											})
											dlDisabled := downloadURL == "" || !snap.CompanionBinaryOK
											dlLabel := "下载伴侣程序"
											if !snap.CompanionBinaryOK && downloadURL != "" {
												dlLabel = "服务端未构建伴侣"
											}
											dlBtn := primaryAccentButton(pal, "companion-download-btn", "download", dlLabel, dlDisabled)
											dlBtn.OnClick(func() {
												if dlDisabled {
													return
												}
												p.openExternal(downloadURL, c)
												p.pushToast("正在打开远程音频伴侣下载链接", state.ToastInfo)
											})
										})

									// Step 2: Pairing URL + Device Label + Copy Pairing Code
									ui.Column().Key("companion-step-2").
										Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(8), s.Radius(8), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border)).
										Children(func() {
											ui.Text("2. 核对服务地址并复制一键配对口令").Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink))
											ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
												ui.Column().Style(s.Grow(2), s.MinWidth(0), s.Gap(4)).Children(func() {
													ui.Text("星序服务地址（目标设备可访问）").Style(s.FontSize(11), s.TextColor(pal.Muted))
													ui.TextInput(p.pairingServerURLSig).
														Placeholder("例如 https://astrorder.example.com").Key("companion-server-url-input").
														Style(s.FontSize(12), s.Height(30), s.Width(s.Fill))
												})
												ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
													ui.Text("设备显示名称").Style(s.FontSize(11), s.TextColor(pal.Muted))
													ui.TextInput(p.pairingDeviceLabelSig).
														Placeholder("公司笔记本").Key("companion-device-label-input").
														Style(s.FontSize(12), s.Height(30), s.Width(s.Fill))
												})
											})

											ui.Show(func() bool { return isLoopbackURL(p.pairingServerURLSig.Get()) }, func() {
												ui.Row().Style(s.Width(s.Fill), s.Padding(6, 8), s.Gap(6), s.Align(s.Center), s.Radius(6), s.Background(pal.AmberSoft)).Children(func() {
													if svg := theme.Icon("alert-triangle"); svg != nil {
														ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Amber), s.NoShrink(true))
													}
													ui.Text("当前为本机回环地址，跨机连接请改为局域网 IP / Tailscale 或公网域名。").
														Style(s.FontSize(11.5), s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0))
												})
											})

											ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
												ui.Text(func() string {
													code := buildCompanionPairingCode(p.pairingServerURLSig.Get(), p.pairingToken, p.pairingDeviceLabelSig.Get())
													if code == "" {
														return "请先填写服务地址与访问令牌以生成配对口令"
													}
													return code
												}).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).TruncateMiddle()

												copyBtn := primaryAccentButtonReactive(pal, "companion-copy-pair-btn", "copy", "复制配对口令", func() bool {
													return buildCompanionPairingCode(p.pairingServerURLSig.Get(), p.pairingToken, p.pairingDeviceLabelSig.Get()) == ""
												})
												copyBtn.OnClick(func() {
													code := buildCompanionPairingCode(p.pairingServerURLSig.Peek(), p.pairingToken, p.pairingDeviceLabelSig.Peek())
													if code == "" {
														return
													}
													c.WriteClipboard(code)
													p.pushToast("已复制配对口令，粘贴到伴侣设置页即可自动连接", state.ToastSuccess)
												})
											})
										})

									// Step 3: Usage hint
									ui.Text("3. 配对成功后，设备会自动出现在上方列表，点击「设为录音源」即可直接开始跨机双轨录制。").
										Style(s.FontSize(11.5), s.TextColor(pal.Muted))
								})
							})
					})
			})
		})
	})
}

func (p *Page) renderCompanionRow(pal theme.Palette, comp api.AudioCompanionInfo, rec api.NativeRecordingStatus, preferredVoiceCompID string) {
	isSelected := p.selectedCompanionID == comp.ID
	isVoiceTarget := preferredVoiceCompID == comp.ID
	bg := pal.CardBg
	border := pal.Border
	if isSelected {
		bg = pal.OrangeSoft
		border = pal.Orange
	}

	statusDot := pal.Emerald
	statusText := "在线待命"
	statusBg := pal.EmeraldSoft
	statusFg := pal.Emerald
	if comp.Capturing {
		statusDot = pal.Red
		statusText = "采音中"
		statusBg = pal.RedSoft
		statusFg = pal.Red
	}

	metaParts := []string{}
	if strings.TrimSpace(comp.Hostname) != "" {
		metaParts = append(metaParts, strings.TrimSpace(comp.Hostname))
	}
	if strings.TrimSpace(comp.Platform) != "" {
		metaParts = append(metaParts, strings.TrimSpace(comp.Platform))
	}
	if strings.TrimSpace(comp.Version) != "" {
		metaParts = append(metaParts, "v"+strings.TrimSpace(comp.Version))
	}
	metaParts = append(metaParts, companionLatencyText(comp))

	ui.Row().Key("companion-device-"+comp.ID).
		Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(10), s.Align(s.Center), s.Radius(8), s.Background(bg), s.BorderWidth(1), s.BorderColor(border)).
		Children(func() {
			theme.StatusDot(statusDot, 8)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
					ui.Text(comp.Name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.NoWrap(true))
					badgePill(pal, statusText, statusBg, statusFg)
					if comp.SystemAudioSupported {
						badgePill(pal, "WASAPI 双轨", pal.BlueSoft, pal.Blue)
					}
					if comp.MicSupported {
						badgePill(pal, "麦克风就绪", pal.WellBg, pal.Muted)
					}
				})
				ui.Text(strings.Join(metaParts, " · ")).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
				// Show live mic level bar when this companion is actively capturing
				if comp.Capturing && rec.CompanionID == comp.ID {
					ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
						ui.Text("实时电平").Style(s.FontSize(10.5), s.TextColor(pal.Muted), s.NoWrap(true))
						var rmsEl ui.Element
						ui.Box().Key("companion-rms-"+comp.ID).
							Ref(&rmsEl).
							Style(s.Width(96), s.Height(12), s.Radius(4), s.Background(pal.LCDBg)).
							Draw(func(painter *ui.Painter, r ui.Rect) {
								rmsVal, _, _ := p.recordingTelemetrySnapshot()
								drawRMSLevelMeter(painter, r, theme.For(p.isDarkPeek()), rmsVal, true)
							})
						ui.Effect(func() {
							p.recLevelLocalRev().Track()
							rmsEl.Repaint()
						})
					})
				}
			})

			ui.Column().Style(s.Gap(5), s.Align(s.End), s.NoShrink(true)).Children(func() {
				if isSelected {
					btn := primaryAccentButton(pal, "companion-selected-"+comp.ID, "check", "当前录音源", false).Style(s.Height(26))
					btn.OnClick(func() {
						p.selectedCompanionID = "local"
						p.syncRecordingInputsToLocked()
						p.pushToast("已切回本机录音设备", state.ToastInfo)
						p.bump()
					})
				} else {
					btn := smallGhostButton(pal, "companion-pick-"+comp.ID, "mic", "设为录音源").Style(s.Height(26))
					btn.OnClick(func() {
						p.selectedCompanionID = comp.ID
						p.syncRecordingInputsToLocked()
						p.pushToast("录音源已切换为「"+comp.Name+"」", state.ToastSuccess)
						p.bump()
					})
				}

				voiceLabel := "设为语音输入麦"
				if isVoiceTarget {
					voiceLabel = "语音输入优先 ✓"
				}
				voiceBtn := segmentedChip(pal, "companion-voice-"+comp.ID, voiceLabel, isVoiceTarget).Style(s.Height(24))
				voiceBtn.OnClick(func() {
					if isVoiceTarget {
						p.setPreferredVoiceCompanionAsync("", comp.Name)
					} else {
						p.setPreferredVoiceCompanionAsync(comp.ID, comp.Name)
					}
				})
			})
		})
}
