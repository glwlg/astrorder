package meetings

import (
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) openDispatchToChatModal(title, payload string) {
	p.initFormSignals()
	p.dispatchTitle = strings.TrimSpace(title)
	p.dispatchPayload = strings.TrimSpace(payload)
	p.dispatchSearchSig.Set("")
	p.dispatchModalOpen = true
	p.invalidate()
}

func (p *Page) dispatchPayloadToSession(agentID, sessionID, payload string) {
	p.dispatchModalOpen = false
	if p.store == nil {
		p.invalidate()
		return
	}
	p.store.SetActiveSession(agentID, sessionID)
	p.store.Update(func(st *state.State) {
		if strings.TrimSpace(st.Composer.Input) == "" {
			st.Composer.Input = payload
		} else {
			st.Composer.Input = strings.TrimRight(st.Composer.Input, "\n") + "\n\n" + payload
		}
	})
	p.store.Navigate(state.RouteChat, "")
	p.pushToast("已发送到所选 AI 对话输入框", state.ToastSuccess)
	p.invalidate()
}

func (p *Page) recentChatSessions(query string) []api.Session {
	if p.store == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var list []api.Session
	p.store.Read(func(st *state.State) {
		for _, sess := range st.Sessions {
			if state.IsHiddenRailSession(sess) {
				continue
			}
			if q != "" {
				hay := strings.ToLower(sess.Title + " " + sess.ProjectName + " " + sess.Workspace)
				if !strings.Contains(hay, q) {
					continue
				}
			}
			list = append(list, sess)
		}
	})
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].UpdatedAt > list[j].UpdatedAt
	})
	if len(list) > 20 {
		list = list[:20]
	}
	return list
}

// renderDispatchChatModal renders the 1:1 MeetingsPage.tsx Session Picker modal
// for dispatching meeting minutes or action items to an AI Chat session.
func (p *Page) renderDispatchChatModal(pal theme.Palette) {
	c := ui.Current()
	sizeReader := c.Size()
	modalWAttr := s.Width(func() float32 {
		winW := sizeReader.Get().Width
		modalW := float32(480)
		if winW > 48 && modalW > winW-32 {
			modalW = winW - 32
		}
		return modalW
	})
	maxModalHAttr := s.MaxHeight(func() float32 {
		winH := sizeReader.Get().Height
		maxModalH := float32(520)
		if winH > 64 && maxModalH > winH-48 {
			maxModalH = winH - 48
		}
		return maxModalH
	})

	closeModal := func() {
		p.dispatchModalOpen = false
		p.bump()
	}

	ui.Overlay(func() {
		backdrop := ui.Column().Key("dispatch-chat-backdrop").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Background(pal.OverlayBackdrop))

		backdrop.Children(func() {
			panel := ui.Column().Key("dispatch-chat-panel").
				Style(modalWAttr, maxModalHAttr, s.Radius(12), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: -6, Color: s.RGBA(0, 0, 0, 0.35)}), s.Overflow(s.Clip)).
				OverlayShortcut(0, ui.KeyEscape, closeModal).
				OnPressOutside(closeModal)

			panel.Children(func() {
				// Header
				ui.Row().Key("dispatch-chat-header").
					Style(s.Width(s.Fill), s.Padding(13, 16), s.Gap(8), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						if svg := theme.Icon("send"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Orange), s.NoShrink(true))
						}
						ui.Text("发送到 AI 对话协助处理").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1))
						closeBtn := smallGhostButton(pal, "dispatch-close-btn", "x", "关闭派发弹窗").Style(s.Height(26))
						closeBtn.OnClick(closeModal)
					})

				// Body
				ui.Column().Key("dispatch-chat-body").
					Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(14, 16), s.Gap(10)).
					Children(func() {
						if p.dispatchTitle != "" {
							ui.Row().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).Children(func() {
								ui.Text(p.dispatchTitle).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(pal.Muted))
							})
						}

						// Search sessions
						ui.Row().Key("dispatch-search-well").
							Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 9), s.Gap(6), s.Align(s.Center), s.Radius(7), s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border), s.NoShrink(true)).
							Children(func() {
								if svg := theme.Icon("search"); svg != nil {
									ui.Icon(svg).Style(s.FontSize(13), s.TextColor(pal.Subtle), s.NoShrink(true))
								}
								ui.TextInput(p.dispatchSearchSig).
									Placeholder("搜索对话标题或工作空间…").Key("dispatch-search-input").
									Style(s.FontSize(12), s.TextColor(pal.Ink), s.PlaceholderColor(pal.Subtle), s.Background(s.Transparent), s.BorderWidth(0), s.BorderColor(s.Transparent), s.Grow(1), s.MinWidth(0))
							})

						// Scrollable sessions list
						ui.ScrollView().Key("dispatch-sessions-scroll").
							Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(120), s.MaxHeight(260)).
							Children(func() {
								ui.Column().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
									ui.Dynamic(func() {
										if p.store != nil {
											_ = p.store.SessionsSig().Get()
										}
										sessions := p.recentChatSessions(p.dispatchSearchSig.Get())
										if len(sessions) == 0 {
											ui.Column().Style(s.Width(s.Fill), s.Padding(18, 10), s.Align(s.Center)).Children(func() {
												ui.Text("暂无可派发的对话，可直接复制内容后新建对话粘贴。").
													Style(s.FontSize(12), s.TextColor(pal.Muted))
											})
											return
										}
										for _, sess := range sessions {
											sess := sess
											title := strings.TrimSpace(sess.Title)
											if title == "" {
												title = "未命名对话"
											}
											row := ui.Row().Key("dispatch-sess-"+sess.AgentID+"-"+sess.ID).
												Style(
													s.Width(s.Fill), s.Padding(8, 10), s.Gap(8),
													s.Align(s.Center), s.Radius(8),
													s.Background(pal.CardActive), s.BorderWidth(1), s.BorderColor(pal.Border),
													s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.Orange)),
													s.Cursor(s.CursorPointer),
												).Label("派发至对话 " + title)
											row.Children(func() {
												ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
													ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
													if sess.ProjectName != "" {
														ui.Text(sess.ProjectName).Style(s.FontSize(11), s.TextColor(pal.Muted), s.SingleLine(true), s.Ellipsis("…"))
													}
												})
												badgePill(pal, "发送 →", pal.OrangeSoft, pal.Orange)
											})
											row.OnClick(func() {
												p.dispatchPayloadToSession(sess.AgentID, sess.ID, p.dispatchPayload)
											})
										}
									})
								})
							})

						// Footer
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
							copyBtn := smallGhostButton(pal, "dispatch-copy-only", "copy", "仅复制到剪贴板")
							copyBtn.OnClick(func() {
								c.WriteClipboard(p.dispatchPayload)
								p.dispatchModalOpen = false
								p.pushToast("已复制待跟进内容到剪贴板", state.ToastSuccess)
								p.bump()
							})
							ui.Spacer()
							cancelBtn := smallGhostButton(pal, "dispatch-cancel", "", "取消")
							cancelBtn.OnClick(closeModal)
						})
					})
			})
		})
	})
}

// renderModelConfigModal renders the 1:1 MeetingModelConfigPopover.tsx quick configuration overlay
// accessible right from the top toolbar without leaving the live meeting.
func (p *Page) renderModelConfigModal(pal theme.Palette, snap pageSnapshot) {
	c := ui.Current()
	sizeReader := c.Size()
	modalWAttr := s.Width(func() float32 {
		winW := sizeReader.Get().Width
		modalW := float32(540)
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
		p.modelConfigModalOpen = false
		p.bump()
	}

	ui.Overlay(func() {
		backdrop := ui.Column().Key("model-config-backdrop").
			Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(20), s.Background(pal.OverlayBackdrop))

		backdrop.Children(func() {
			panel := ui.Column().Key("model-config-panel").
				Style(modalWAttr, maxModalHAttr, s.Radius(12), s.Background(pal.CardBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Shadow(s.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: -6, Color: s.RGBA(0, 0, 0, 0.35)}), s.Overflow(s.Clip)).
				OverlayShortcut(0, ui.KeyEscape, closeModal).
				OnPressOutside(closeModal)

			panel.Children(func() {
				// Modal Header
				ui.Row().Key("model-config-header").
					Style(s.Width(s.Fill), s.Padding(13, 18), s.Gap(8), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						if svg := theme.Icon("sparkle"); svg != nil {
							ui.Icon(svg).Style(s.FontSize(14), s.TextColor(pal.Violet), s.NoShrink(true))
						}
						ui.Text("会议总结模型与语音转写配置").Style(s.FontSize(14), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1))
						fullBtn := smallGhostButton(pal, "model-cfg-full-tab", "sliders", "完整设置 →").Style(s.Height(26))
						fullBtn.OnClick(func() {
							p.modelConfigModalOpen = false
							p.SetTab(TabSettings)
						})
						closeBtn := smallGhostButton(pal, "model-cfg-close", "x", "关闭配置弹窗").Style(s.Height(26))
						closeBtn.OnClick(closeModal)
					})

				// Scrollable Body reusing the shared model/cadence/plugin/voiceprint controls
				ui.ScrollView().Key("model-config-scroll").
					Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(0)).
					Children(func() {
						ui.Column().Key("model-config-body").
							Style(s.Width(s.Fill), s.Padding(16, 18), s.Gap(14)).
							Children(func() {
								p.renderModelSettingsFields(pal, snap, "modal")
								ui.Divider().Style(s.Background(pal.Border))
								p.renderQuickVoicePluginsSection(pal, snap, "modal")
								ui.Divider().Style(s.Background(pal.Border))
								ui.Column().Key("model-cfg-voiceprints").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
										ui.Textf("本地声纹档案 (%d)", len(snap.SpeakerProfiles)).Style(s.FontSize(12.5), s.FontWeight(s.Bold), s.TextColor(pal.Ink), s.Grow(1))
										manageBtn := smallGhostButton(pal, "model-cfg-open-vp", "upload", "录入新声纹 →").Style(s.Height(24), s.Padding(0, 8))
										manageBtn.OnClick(func() {
											p.modelConfigModalOpen = false
											p.SetTab(TabSettings)
										})
									})
									if len(snap.SpeakerProfiles) == 0 {
										ui.Text("暂无已录入声纹。可在转写时间轴点击任意发言人勾选「记住声纹」，或点击右上角上传人声样本。").
											Style(s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(pal.Muted))
									} else {
										for _, prof := range snap.SpeakerProfiles {
											prof := prof
											p.renderSpeakerProfileRow(pal, prof)
										}
									}
								})
							})
					})

				// Modal Footer
				ui.Row().Key("model-config-footer").
					Style(s.Width(s.Fill), s.Padding(11, 18), s.Gap(8), s.Align(s.Center), s.Background(pal.CardActive), s.BorderColor(pal.Border), s.NoShrink(true), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						if tr := snap.SettingsTestResult; tr != nil {
							if tr.OK {
								badgePill(pal, fmt.Sprintf("正常 %dms", tr.LatencyMs), pal.EmeraldSoft, pal.Emerald)
							} else {
								badgePill(pal, "失败: "+tr.Error, pal.RedSoft, pal.Red)
							}
						}
						ui.Spacer()
						cancelBtn := smallGhostButton(pal, "model-cfg-cancel", "", "取消")
						cancelBtn.OnClick(closeModal)
						saveLabel := "保存配置"
						if snap.SavingSettings {
							saveLabel = "保存中…"
						}
						saveBtn := primaryAccentButton(pal, "model-cfg-save", "check", saveLabel, snap.SavingSettings).Style(s.Height(28))
						saveBtn.OnClick(func() {
							if snap.SavingSettings {
								return
							}
							p.saveMeetingSettingsAsync()
							p.modelConfigModalOpen = false
							p.bump()
						})
					})
			})
		})
	})
}
