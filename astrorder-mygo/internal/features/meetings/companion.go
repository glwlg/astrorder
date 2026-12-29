package meetings

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderCompanionModal(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	// Populate pairing defaults lazily if still empty.
	if p.pairingServerURL == "" && p.client != nil {
		p.populatePairingForm(snap.NetworkCfg)
	}
	pairingCode := buildCompanionPairingCode(p.pairingServerURL, p.pairingToken, p.pairingDeviceLabel)
	downloadURL := ""
	if p.client != nil {
		downloadURL = p.client.CompanionDownloadURL()
	}

	winW, winH := c.Size()
	modalW := float32(640)
	if winW > 48 && modalW > winW-32 {
		modalW = winW - 32
	}
	maxModalH := float32(640)
	if winH > 64 && maxModalH > winH-48 {
		maxModalH = winH - 48
	}

	ui.Overlay(c, func() {
		backdrop := ui.Column(c.Key("companion-modal-backdrop")).
			Fill().
			Center().
			Padding(20).
			Background(pal.OverlayBackdrop)

		backdrop.Children(func() {
			panel := ui.Column(c.Key("companion-modal-panel")).
				Width(modalW).
				MaxHeight(maxModalH).
				Radius(12).
				Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 16, 40, -6, ui.RGBA(0, 0, 0, 0.35)).
				Clip()

			panel.Children(func() {
				// Modal Header
				ui.Row(c.Key("companion-modal-header")).
					FillWidth().
					Padding(14, 18).
					Gap(10).
					AlignItems(ui.Center).
					Background(pal.CardActive).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						ui.Box(c).
							Size(32, 32).
							Radius(8).
							Background(pal.OrangeSoft).
							Border(1, pal.Border).
							Center().
							Shrink(0).
							Children(func() {
								if bmp := theme.UIIconBitmap("channels"); bmp != nil {
									ui.Image(c, bmp).Size(20, 20).Fit(ui.Contain)
								} else if svg := theme.Icon("wifi"); svg != nil {
									ui.Icon(c, svg).FontSize(15).TextColor(pal.Orange)
								}
							})
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, "远程音频伴侣（RDP 跨机采音）").FontSize(14.5).Bold().TextColor(pal.Ink)
							ui.Text(c, "在公司笔记本运行轻量伴侣，即可在远程桌面内一键遥控原生双轨录音与语音输入").FontSize(11.5).TextColor(pal.Muted)
						})

						refBtn := smallGhostButton(c, pal, "companion-refresh-btn", "refresh", "刷新设备")
						if refBtn.Clicked() {
							p.refreshCompanionsAsync()
							p.refreshNetworkConfigAsync()
						}

						closeBtn := smallGhostButton(c, pal, "companion-close-btn", "x", "关闭伴侣面板")
						if closeBtn.Clicked() {
							p.companionModalOpen = false
						}
					})

				// Scrollable Modal Body
				ui.Scroll(c.Key("companion-modal-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c.Key("companion-modal-body")).
							FillWidth().
							Padding(16, 18).
							Gap(14).
							Children(func() {
								// Recording Source Selection Section: Local vs Remote Companions
								ui.Column(c.Key("companion-sources-section")).FillWidth().Gap(8).Children(func() {
									ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
										ui.Text(c, fmt.Sprintf("录音采集源 · 在线伴侣 (%d)", len(snap.Companions))).
											FontSize(12.5).
											Bold().
											TextColor(pal.Ink)
										if snap.LoadingCompanions {
											theme.LiveSpinner(c, pal, 13)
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
									ui.Row(c.Key("companion-source-local")).
										FillWidth().
										Padding(10, 12).
										Gap(10).
										AlignItems(ui.Center).
										Radius(8).
										Background(localBg).
										Border(1, localBorder).
										Children(func() {
											theme.StatusDot(c, pal.Emerald, 8)
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
													ui.Text(c, "本机设备（Local WASAPI）").FontSize(13).Bold().TextColor(pal.Ink)
													badgePill(c, pal, "默认本地", pal.WellBg, pal.Muted)
												})
												ui.Text(c, "直接采集当前主机的麦克风与系统环回音频").FontSize(11.5).TextColor(pal.Muted)
											})
											if localSelected {
												badgePill(c, pal, "当前录音源 ✓", pal.Orange, ui.Hex("#FFFFFF"))
											} else {
												useLocalBtn := smallGhostButton(c, pal, "companion-pick-local", "mic", "使用本机设备")
												if useLocalBtn.Clicked() {
													p.selectedCompanionID = "local"
													p.pushToast("会议录音源已切回本机设备", state.ToastSuccess)
												}
											}
										})

									// Connected Remote Companions List
									if len(snap.Companions) == 0 {
										ui.Row(c.Key("companion-empty-card")).
											FillWidth().
											Padding(12, 14).
											Gap(8).
											AlignItems(ui.Center).
											Radius(8).
											Background(pal.WellBg).
											Border(1, pal.Border).
											Children(func() {
												if svg := theme.Icon("wifi-off"); svg != nil {
													ui.Icon(c, svg).FontSize(15).TextColor(pal.Subtle).Shrink(0)
												}
												ui.Text(c, "暂无在线远程音频伴侣。在目标设备下载并运行 astrorder-companion.exe 完成配对后会自动显示在此处。").
													FontSize(12).
													LineHeight(1.5).
													TextColor(pal.Muted).
													Grow(1).
													MinWidth(0)
											})
									} else {
										for _, comp := range snap.Companions {
											comp := comp
											p.renderCompanionRow(c, pal, comp, snap.Recording)
										}
									}
								})

								ui.Divider(c).Background(pal.Border)

								// 1-Click Download & Pairing Guide Section
								ui.Column(c.Key("companion-pairing-guide")).FillWidth().Gap(10).Children(func() {
									ui.Text(c, "安装与配对指南").FontSize(13).Bold().TextColor(pal.Ink)

									// Step 1: Download companion binary
									ui.Row(c.Key("companion-step-1")).
										FillWidth().
										Padding(10, 12).
										Gap(10).
										AlignItems(ui.Center).
										Radius(8).
										Background(pal.CardActive).
										Border(1, pal.Border).
										Children(func() {
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Text(c, "1. 下载并运行 astrorder-companion.exe").FontSize(12.5).Bold().TextColor(pal.Ink)
												ui.Text(c, "单文件托盘程序，支持一键开启 Windows 开机自启与低延迟原生 WASAPI 双轨采音。").
													FontSize(11.5).
													TextColor(pal.Muted)
											})
											dlDisabled := downloadURL == "" || !snap.CompanionBinaryOK
											dlLabel := "下载伴侣程序"
											if !snap.CompanionBinaryOK && downloadURL != "" {
												dlLabel = "服务端未构建伴侣"
											}
											dlBtn := primaryAccentButton(c, pal, "companion-download-btn", "download", dlLabel, dlDisabled)
											if !dlDisabled && dlBtn.Clicked() {
												p.openExternal(downloadURL, c.Services())
												p.pushToast("正在打开远程音频伴侣下载链接", state.ToastInfo)
											}
										})

									// Step 2: Pairing URL + Device Label + Copy Pairing Code
									ui.Column(c.Key("companion-step-2")).
										FillWidth().
										Padding(10, 12).
										Gap(8).
										Radius(8).
										Background(pal.CardActive).
										Border(1, pal.Border).
										Children(func() {
											ui.Text(c, "2. 核对服务地址并复制一键配对口令").FontSize(12.5).Bold().TextColor(pal.Ink)
											ui.Row(c).FillWidth().Gap(8).Children(func() {
												ui.Column(c).Grow(2).MinWidth(0).Gap(4).Children(func() {
													ui.Text(c, "星序服务地址（目标设备可访问）").FontSize(11).TextColor(pal.Muted)
													ui.TextInput(c.Key("companion-server-url-input"), &p.pairingServerURL).
														Placeholder("例如 https://astrorder.example.com").
														FontSize(12).
														Height(30).
														FillWidth()
												})
												ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
													ui.Text(c, "设备显示名称").FontSize(11).TextColor(pal.Muted)
													ui.TextInput(c.Key("companion-device-label-input"), &p.pairingDeviceLabel).
														Placeholder("公司笔记本").
														FontSize(12).
														Height(30).
														FillWidth()
												})
											})

											if isLoopbackURL(p.pairingServerURL) {
												ui.Row(c).FillWidth().Padding(6, 8).Gap(6).AlignItems(ui.Center).Radius(6).Background(pal.AmberSoft).Children(func() {
													if svg := theme.Icon("alert-triangle"); svg != nil {
														ui.Icon(c, svg).FontSize(13).TextColor(pal.Amber).Shrink(0)
													}
													ui.Text(c, "当前为本机回环地址，跨机连接请改为局域网 IP / Tailscale 或公网域名。").
														FontSize(11.5).
														TextColor(pal.Ink).
														Grow(1).
														MinWidth(0)
												})
											}

											ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
												preview := pairingCode
												if preview == "" {
													preview = "请先填写服务地址与访问令牌以生成配对口令"
												}
												ui.Text(c, preview).
													Font("monospace").
													FontSize(11).
													TextColor(pal.Muted).
													SingleLine().
													TruncateMiddle().
													Grow(1).
													MinWidth(0)

												copyDisabled := pairingCode == ""
												copyBtn := primaryAccentButton(c, pal, "companion-copy-pair-btn", "copy", "复制配对口令", copyDisabled)
												if !copyDisabled && copyBtn.Clicked() {
													c.WriteClipboard(pairingCode)
													p.pushToast("已复制配对口令，粘贴到伴侣设置页即可自动连接", state.ToastSuccess)
												}
											})
										})

									// Step 3: Usage hint
									ui.Text(c, "3. 配对成功后，设备会自动出现在上方列表，点击「设为录音源」即可直接开始跨机双轨录制。").
										FontSize(11.5).
										TextColor(pal.Muted)
								})
							})
					})
			})

			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				p.companionModalOpen = false
			}
		})
	})
}

func (p *Page) renderCompanionRow(c *ui.Context, pal theme.Palette, comp api.AudioCompanionInfo, rec api.NativeRecordingStatus) {
	isSelected := p.selectedCompanionID == comp.ID
	isVoiceTarget := p.preferredVoiceCompID == comp.ID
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

	ui.Row(c.Key("companion-device-"+comp.ID)).
		FillWidth().
		Padding(10, 12).
		Gap(10).
		AlignItems(ui.Center).
		Radius(8).
		Background(bg).
		Border(1, border).
		Children(func() {
			theme.StatusDot(c, statusDot, 8)
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, comp.Name).FontSize(13).Bold().TextColor(pal.Ink).NoWrap()
					badgePill(c, pal, statusText, statusBg, statusFg)
					if comp.SystemAudioSupported {
						badgePill(c, pal, "WASAPI 双轨", pal.BlueSoft, pal.Blue)
					}
					if comp.MicSupported {
						badgePill(c, pal, "麦克风就绪", pal.WellBg, pal.Muted)
					}
				})
				ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				// Show live mic level bar when this companion is actively capturing
				if comp.Capturing && rec.CompanionID == comp.ID {
					rmsVal := float32(clampFloat64(rec.RMS, 0, 1))
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "实时电平").FontSize(10.5).TextColor(pal.Muted).NoWrap()
						ui.Box(c.Key("companion-rms-"+comp.ID)).
							Size(96, 12).
							Radius(4).
							Background(pal.LCDBg).
							Draw(func(painter *ui.Painter, r ui.Rect) {
								drawRMSLevelMeter(painter, r, pal, rmsVal, true)
							})
					})
				}
			})

			ui.Column(c).Gap(5).AlignItems(ui.End).Shrink(0).Children(func() {
				if isSelected {
					btn := primaryAccentButton(c, pal, "companion-selected-"+comp.ID, "check", "当前录音源", false).Height(26)
					if btn.Clicked() {
						p.selectedCompanionID = "local"
						p.pushToast("已切回本机录音设备", state.ToastInfo)
					}
				} else {
					btn := smallGhostButton(c, pal, "companion-pick-"+comp.ID, "mic", "设为录音源").Height(26)
					if btn.Clicked() {
						p.selectedCompanionID = comp.ID
						p.pushToast("录音源已切换为「"+comp.Name+"」", state.ToastSuccess)
					}
				}

				voiceLabel := "设为语音输入麦"
				if isVoiceTarget {
					voiceLabel = "语音输入优先 ✓"
				}
				voiceBtn := segmentedChip(c, pal, "companion-voice-"+comp.ID, voiceLabel, isVoiceTarget).Height(24)
				if voiceBtn.Clicked() {
					if isVoiceTarget {
						p.preferredVoiceCompID = ""
						p.pushToast("对话语音输入已恢复自动模式", state.ToastInfo)
					} else {
						p.preferredVoiceCompID = comp.ID
						p.pushToast("对话语音输入已指定优先使用「"+comp.Name+"」麦克风", state.ToastSuccess)
					}
				}
			})
		})
}
