package meetings

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) openDispatchToChatModal(title, payload string) {
	p.dispatchTitle = strings.TrimSpace(title)
	p.dispatchPayload = strings.TrimSpace(payload)
	p.dispatchSearch = ""
	p.dispatchModalOpen = true
	p.invalidate()
}

func (p *Page) dispatchPayloadToSession(agentID, sessionID, payload string) {
	p.dispatchModalOpen = false
	if p.store == nil {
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
func (p *Page) renderDispatchChatModal(c *ui.Context, pal theme.Palette) {
	winW, winH := c.Size()
	modalW := float32(480)
	if winW > 48 && modalW > winW-32 {
		modalW = winW - 32
	}
	maxModalH := float32(520)
	if winH > 64 && maxModalH > winH-48 {
		maxModalH = winH - 48
	}

	sessions := p.recentChatSessions(p.dispatchSearch)

	ui.Overlay(c, func() {
		backdrop := ui.Column(c.Key("dispatch-chat-backdrop")).
			Fill().
			Center().
			Padding(20).
			Background(pal.OverlayBackdrop)

		backdrop.Children(func() {
			panel := ui.Column(c.Key("dispatch-chat-panel")).
				Width(modalW).
				MaxHeight(maxModalH).
				Radius(12).
				Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 16, 40, -6, ui.RGBA(0, 0, 0, 0.35)).
				Clip()

			panel.Children(func() {
				// Header
				ui.Row(c.Key("dispatch-chat-header")).
					FillWidth().
					Padding(13, 16).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.CardActive).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						if svg := theme.Icon("send"); svg != nil {
							ui.Icon(c, svg).FontSize(14).TextColor(pal.Orange).Shrink(0)
						}
						ui.Text(c, "发送到 AI 对话协助处理").FontSize(14).Bold().TextColor(pal.Ink).Grow(1)
						closeBtn := smallGhostButton(c, pal, "dispatch-close-btn", "x", "关闭派发弹窗").Height(26)
						if closeBtn.Clicked() {
							p.dispatchModalOpen = false
						}
					})

				// Body
				ui.Column(c.Key("dispatch-chat-body")).
					FillWidth().
					Grow(1).
					MinHeight(0).
					Padding(14, 16).
					Gap(10).
					Children(func() {
						if p.dispatchTitle != "" {
							ui.Row(c).FillWidth().Padding(8, 10).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
								ui.Text(c, p.dispatchTitle).FontSize(12).LineHeight(1.45).TextColor(pal.Muted).Wrap()
							})
						}

						// Search sessions
						ui.Row(c.Key("dispatch-search-well")).
							FillWidth().
							Height(32).
							Padding(0, 9).
							Gap(6).
							AlignItems(ui.Center).
							Radius(7).
							Background(pal.CardActive).
							Border(1, pal.Border).
							Shrink(0).
							Children(func() {
								if svg := theme.Icon("search"); svg != nil {
									ui.Icon(c, svg).FontSize(13).TextColor(pal.Subtle).Shrink(0)
								}
								ui.TextInput(c.Key("dispatch-search-input"), &p.dispatchSearch).
									Placeholder("搜索对话标题或工作空间…").
									FontSize(12).
									TextColor(pal.Ink).
									PlaceholderColor(pal.Subtle).
									Background(ui.Transparent).
									Border(0, ui.Transparent).
									Grow(1).
									MinWidth(0)
							})

						// Scrollable sessions list
						ui.Scroll(c.Key("dispatch-sessions-scroll")).
							Grow(1).
							FillWidth().
							MinHeight(120).
							MaxHeight(260).
							Children(func() {
								ui.Column(c).FillWidth().Gap(5).Children(func() {
									if len(sessions) == 0 {
										ui.Column(c).FillWidth().Padding(18, 10).AlignItems(ui.Center).Children(func() {
											ui.Text(c, "暂无可派发的对话，可直接复制内容后新建对话粘贴。").
												FontSize(12).
												TextColor(pal.Muted)
										})
										return
									}
									for _, sess := range sessions {
										sess := sess
										title := strings.TrimSpace(sess.Title)
										if title == "" {
											title = "未命名对话"
										}
										row := ui.Row(c.Key("dispatch-sess-"+sess.AgentID+"-"+sess.ID)).
											FillWidth().
											Padding(8, 10).
											Gap(8).
											AlignItems(ui.Center).
											Radius(8).
											Background(pal.CardActive).
											Border(1, pal.Border).
											Cursor(ui.CursorPointer).
											Label("派发至对话 " + title)
										if row.Hovered() {
											row.Background(pal.CardHover).Border(1, pal.Orange)
										}
										row.Children(func() {
											ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
												ui.Text(c, title).FontSize(12.5).Bold().TextColor(pal.Ink).SingleLine().Ellipsis("…")
												if sess.ProjectName != "" {
													ui.Text(c, sess.ProjectName).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
												}
											})
											badgePill(c, pal, "发送 →", pal.OrangeSoft, pal.Orange)
										})
										if row.Clicked() {
											p.dispatchPayloadToSession(sess.AgentID, sess.ID, p.dispatchPayload)
										}
									}
								})
							})

						// Footer
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
							copyBtn := smallGhostButton(c, pal, "dispatch-copy-only", "copy", "仅复制到剪贴板")
							if copyBtn.Clicked() {
								c.WriteClipboard(p.dispatchPayload)
								p.dispatchModalOpen = false
								p.pushToast("已复制待跟进内容到剪贴板", state.ToastSuccess)
							}
							ui.Spacer(c)
							cancelBtn := smallGhostButton(c, pal, "dispatch-cancel", "", "取消")
							if cancelBtn.Clicked() {
								p.dispatchModalOpen = false
							}
						})
					})
			})

			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				p.dispatchModalOpen = false
			}
		})
	})
}

// renderModelConfigModal renders the 1:1 MeetingModelConfigPopover.tsx quick configuration overlay
// accessible right from the top toolbar without leaving the live meeting.
func (p *Page) renderModelConfigModal(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	winW, winH := c.Size()
	modalW := float32(540)
	if winW > 48 && modalW > winW-32 {
		modalW = winW - 32
	}
	maxModalH := float32(640)
	if winH > 64 && maxModalH > winH-48 {
		maxModalH = winH - 48
	}

	ui.Overlay(c, func() {
		backdrop := ui.Column(c.Key("model-config-backdrop")).
			Fill().
			Center().
			Padding(20).
			Background(pal.OverlayBackdrop)

		backdrop.Children(func() {
			panel := ui.Column(c.Key("model-config-panel")).
				Width(modalW).
				MaxHeight(maxModalH).
				Radius(12).
				Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Shadow(0, 16, 40, -6, ui.RGBA(0, 0, 0, 0.35)).
				Clip()

			panel.Children(func() {
				// Modal Header
				ui.Row(c.Key("model-config-header")).
					FillWidth().
					Padding(13, 18).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.CardActive).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						if svg := theme.Icon("sparkle"); svg != nil {
							ui.Icon(c, svg).FontSize(14).TextColor(pal.Violet).Shrink(0)
						}
						ui.Text(c, "会议总结模型与语音转写配置").FontSize(14).Bold().TextColor(pal.Ink).Grow(1)
						fullBtn := smallGhostButton(c, pal, "model-cfg-full-tab", "sliders", "完整设置 →").Height(26)
						if fullBtn.Clicked() {
							p.modelConfigModalOpen = false
							p.SetTab(TabSettings)
						}
						closeBtn := smallGhostButton(c, pal, "model-cfg-close", "x", "关闭配置弹窗").Height(26)
						if closeBtn.Clicked() {
							p.modelConfigModalOpen = false
						}
					})

				// Scrollable Body reusing the shared model/cadence/plugin/voiceprint controls
				ui.Scroll(c.Key("model-config-scroll")).
					Grow(1).
					FillWidth().
					MinHeight(0).
					Children(func() {
						ui.Column(c.Key("model-config-body")).
							FillWidth().
							Padding(16, 18).
							Gap(14).
							Children(func() {
								p.renderModelSettingsFields(c, pal, snap, "modal")
								ui.Divider(c).Background(pal.Border)
								p.renderQuickVoicePluginsSection(c, pal, snap, "modal")
								ui.Divider(c).Background(pal.Border)
								ui.Column(c.Key("model-cfg-voiceprints")).FillWidth().Gap(8).Children(func() {
									ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
										ui.Text(c, fmt.Sprintf("本地声纹档案 (%d)", len(snap.SpeakerProfiles))).FontSize(12.5).Bold().TextColor(pal.Ink).Grow(1)
										manageBtn := smallGhostButton(c, pal, "model-cfg-open-vp", "upload", "录入新声纹 →").Height(24).Padding(0, 8)
										if manageBtn.Clicked() {
											p.modelConfigModalOpen = false
											p.SetTab(TabSettings)
										}
									})
									if len(snap.SpeakerProfiles) == 0 {
										ui.Text(c, "暂无已录入声纹。可在转写时间轴点击任意发言人勾选「记住声纹」，或点击右上角上传人声样本。").
											FontSize(11.5).
											LineHeight(1.5).
											TextColor(pal.Muted).
											Wrap()
									} else {
										for _, prof := range snap.SpeakerProfiles {
											prof := prof
											p.renderSpeakerProfileRow(c, pal, prof)
										}
									}
								})
							})
					})

				// Modal Footer
				ui.Row(c.Key("model-config-footer")).
					FillWidth().
					Padding(11, 18).
					Gap(8).
					AlignItems(ui.Center).
					Background(pal.CardActive).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						if tr := snap.SettingsTestResult; tr != nil {
							if tr.OK {
								badgePill(c, pal, fmt.Sprintf("正常 %dms", tr.LatencyMs), pal.EmeraldSoft, pal.Emerald)
							} else {
								badgePill(c, pal, "失败: "+tr.Error, pal.RedSoft, pal.Red)
							}
						}
						ui.Spacer(c)
						cancelBtn := smallGhostButton(c, pal, "model-cfg-cancel", "", "取消")
						if cancelBtn.Clicked() {
							p.modelConfigModalOpen = false
						}
						saveLabel := "保存配置"
						if snap.SavingSettings {
							saveLabel = "保存中…"
						}
						saveBtn := primaryAccentButton(c, pal, "model-cfg-save", "check", saveLabel, snap.SavingSettings).Height(28)
						if !snap.SavingSettings && saveBtn.Clicked() {
							p.saveMeetingSettingsAsync()
							p.modelConfigModalOpen = false
						}
					})
			})

			if panel.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
				p.modelConfigModalOpen = false
			}
		})
	})
}
