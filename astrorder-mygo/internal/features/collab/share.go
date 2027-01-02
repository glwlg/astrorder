package collab

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) loadShareInbox(force bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.shareLoaded || p.shareLoading) {
		p.mu.Unlock()
		return
	}
	p.shareLoading = true
	p.shareError = ""
	filter := p.shareFilter
	p.mu.Unlock()
	p.notify()

	go func(statusFilter string) {
		ctx, cancel := apiCtx()
		defer cancel()

		stResp, stErr := p.client.GetShareInboxStatus(ctx)
		listResp, listErr := p.client.ListShareInbox(ctx, statusFilter)

		p.mu.Lock()
		p.shareLoading = false
		if stErr == nil {
			p.shareStatus = stResp
			p.shareStatusLoaded = true
		}
		if listErr != nil {
			p.shareError = "加载分享收件箱失败：" + listErr.Error()
		} else {
			p.shareLoaded = true
			p.shareItems = listResp.Items
			p.sharePendingCount = listResp.PendingCount
			found := false
			for _, it := range listResp.Items {
				if it.ID == p.selectedShareID {
					found = true
					break
				}
			}
			if !found {
				if len(listResp.Items) > 0 {
					p.selectedShareID = listResp.Items[0].ID
				} else {
					p.selectedShareID = ""
				}
			}
		}
		p.mu.Unlock()
		p.notify()
	}(filter)
}

func shareItemTitle(it api.ShareInboxItem) string {
	if t := strings.TrimSpace(it.Title); t != "" {
		return t
	}
	if len(it.Files) > 0 && strings.TrimSpace(it.Files[0].Name) != "" {
		return it.Files[0].Name
	}
	body := strings.TrimSpace(it.ExtractedText)
	if body == "" {
		body = strings.TrimSpace(it.Text)
	}
	if body != "" {
		if idx := strings.IndexAny(body, "\r\n"); idx >= 0 {
			body = strings.TrimSpace(body[:idx])
		}
		runes := []rune(body)
		if len(runes) > 48 {
			return string(runes[:48]) + "…"
		}
		return body
	}
	if it.URL != "" {
		return it.URL
	}
	if it.SourceApp != "" {
		return "来自 " + it.SourceApp + " 的分享"
	}
	return "外部共享条目 " + it.ID
}

func shareStatusBadge(status string, pal theme.Palette) (string, style.Color, style.Color) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "routed":
		return "已转入", pal.Emerald, pal.EmeraldSoft
	case "dismissed":
		return "已忽略", pal.Muted, pal.WellBg
	default:
		return "待处理", pal.Orange, pal.OrangeSoft
	}
}

func (p *Page) renderShareTab(pal theme.Palette) {
	p.mu.RLock()
	st := p.shareStatus
	stLoaded := p.shareStatusLoaded
	items := append([]api.ShareInboxItem(nil), p.shareItems...)
	pendingCount := p.sharePendingCount
	filter := p.shareFilter
	selectedID := p.selectedShareID
	shareErr := p.shareError
	shareLoading := p.shareLoading
	busy := p.shareActionBusy
	promoted := append([]api.Attachment(nil), p.sharePromotedByItem[selectedID]...)
	targetSessKey := p.shareTargetSessKey
	p.mu.RUnlock()

	var sessions []api.Session
	if p.store != nil {
		p.store.Read(func(s *state.State) {
			for _, sess := range s.Sessions {
				if !sess.Archived && !state.IsHiddenRailSession(sess) {
					sessions = append(sessions, sess)
				}
			}
		})
	}
	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt != sessions[j].UpdatedAt {
			return sessions[i].UpdatedAt > sessions[j].UpdatedAt
		}
		return sessions[i].ID < sessions[j].ID
	})
	if targetSessKey == "" && len(sessions) > 0 {
		targetSessKey = sessions[0].Key()
		p.mu.Lock()
		p.shareTargetSessKey = targetSessKey
		p.mu.Unlock()
	}

	var selected *api.ShareInboxItem
	for i := range items {
		if items[i].ID == selectedID {
			selected = &items[i]
			break
		}
	}
	if selected == nil && len(items) > 0 {
		selected = &items[0]
		p.mu.Lock()
		p.selectedShareID = selected.ID
		p.mu.Unlock()
	}

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// --- Top OS Share Target Status Banner ---
		ui.Row().
			Key("share-status-banner").
			Style(style.Width(style.Fill), style.Padding(10, 18), style.Gap(10), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.Wrap(true), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				svgIcon("handoff", 15, pal.Orange)
				ui.Text("系统分享目标 & IM 转发收件箱").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink))
				if stLoaded {
					switch {
					case st.Registered:
						statusPill(pal, "已注册 ("+st.Platform+")", pal.Emerald, pal.EmeraldSoft, true)
					case st.Supported:
						statusPill(pal, "支持但未注册 ("+st.Platform+")", pal.Amber, pal.AmberSoft, true)
					default:
						plat := st.Platform
						if plat == "" {
							plat = "当前平台"
						}
						statusPill(pal, "仅 HTTP/IM 收件箱 ("+plat+")", pal.Muted, pal.WellBg, false)
					}
					if st.Message != "" {
						ui.Text(st.Message).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
					}
				}
				ui.Box().Style(style.Grow(1))

				// Filter segmented bar
				ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					for _, f := range []struct{ ID, Label string }{
						{"pending", fmt.Sprintf("待处理 (%d)", pendingCount)},
						{"routed", "已转入"},
						{"dismissed", "已忽略"},
						{"", "全部"},
					} {
						f := f
						act := filter == f.ID
						btnAttrs := []style.Attr{style.Height(25), style.Padding(0, 9), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)}
						if act {
							btnAttrs = append(btnAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
						}
						btn := ui.ButtonBase().
							Key("share-filter-" + f.ID).
							Style(btnAttrs...).
							Label("筛选分享 " + f.Label)
						btn.Children(func() {
							fg := pal.Muted
							if act {
								fg = pal.Ink
							}
							ui.Text(f.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
						})
						btn.OnClick(func() {
							p.mu.Lock()
							p.shareFilter = f.ID
							p.mu.Unlock()
							p.loadShareInbox(true)
							p.bump()
						})
					}
				})

				refBtn := keycapBtn(pal, "share-inbox-refresh", "refresh", "刷新列表", "刷新分享收件箱", shareLoading)
				refBtn.OnClick(func() {
					p.loadShareInbox(true)
				})
			})

		// --- Split Body: Left Incoming Items List + Right Item Preview & Actions ---
		ui.Row().Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
			// Left list
			ui.Column().
				Key("share-list-rail").
				Style(style.Width(316), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).
				Children(func() {
					ui.ScrollView().Key("share-list-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Padding(10, 10), style.Gap(7)).Children(func() {
							if shareLoading && len(items) == 0 {
								ui.Row().Style(style.Padding(16, 10), style.Gap(8), style.Align(style.Center)).Children(func() {
									theme.LiveSpinner(pal, 14)
									ui.Text("正在加载收件箱条目…").Style(style.FontSize(12), style.TextColor(pal.Muted))
								})
								return
							}
							if len(items) == 0 {
								ui.Column().Style(style.Width(style.Fill), style.Padding(24, 12), style.Gap(6), style.Align(style.Center)).Children(func() {
									svgIcon("handoff", 22, pal.Subtle)
									ui.Text("收件箱为空").Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Muted))
									ui.Text("从系统分享面板或外部应用转发的文本、图片与压缩包将汇聚于此。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
								})
								return
							}
							for _, it := range items {
								it := it
								isAct := selected != nil && selected.ID == it.ID
								stLbl, stFg, stBg := shareStatusBadge(it.Status, pal)
								bg := pal.CardBg
								border := pal.Border
								if isAct {
									bg = pal.SelectedBg
									border = pal.Orange
								}
								cardAttrs := []style.Attr{
									style.Width(style.Fill),
									style.Direction(style.Vertical),
									style.Align(style.Start),
									style.Padding(10, 11),
									style.Gap(5),
									style.Radius(10),
									style.Background(bg),
									style.BorderWidth(1),
									style.BorderColor(border),
									style.Cursor(style.CursorPointer),
								}
								if !isAct {
									cardAttrs = append(cardAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
								}
								card := ui.ButtonBase().
									Key("share-item-" + it.ID).
									Style(cardAttrs...).
									Label(shareItemTitle(it))
								card.Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Text(shareItemTitle(it)).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
										statusPill(pal, stLbl, stFg, stBg, false)
									})
									ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
										if it.SourceApp != "" {
											ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg)).Children(func() {
												ui.Text(it.SourceApp).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
											})
										}
										if len(it.Files) > 0 {
											ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.BlueSoft)).Children(func() {
												ui.Textf("%d 附件", len(it.Files)).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pal.Blue), style.SingleLine(true))
											})
										}
										if it.CreatedAt != "" {
											ui.Text(compactTime(it.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle))
										}
									})
									excerpt := strings.TrimSpace(it.Text)
									if excerpt == "" {
										excerpt = strings.TrimSpace(it.ExtractedText)
									}
									if excerpt == "" {
										excerpt = it.URL
									}
									if excerpt != "" {
										ui.Text(excerpt).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
									}
								})
								card.OnClick(func() {
									p.mu.Lock()
									p.selectedShareID = it.ID
									p.mu.Unlock()
									p.bump()
								})
							}
						})
					})
				})

			// Right preview & actions pane
			ui.ScrollView().Key("share-detail-scroll").Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(18, 22), style.Gap(14), style.MaxWidth(960)).Children(func() {
					renderErrorBanner(pal, shareErr)
					if selected == nil {
						renderEmptyPane(pal, "handoff", "选择一条分享条目预览详情", "可将系统转发的文本与文件一键提升为会话附件并转入目标对话，或通过 imShare 快捷推送至外部 IM。")
						return
					}

					it := *selected
					p.renderShareDetailCard(pal, it, sessions, targetSessKey, promoted, busy)
				})
			})
		})
	})
}

func (p *Page) renderShareDetailCard(pal theme.Palette, it api.ShareInboxItem, sessions []api.Session, targetSessKey string, promoted []api.Attachment, busy string) {
	stLbl, stFg, stBg := shareStatusBadge(it.Status, pal)

	braunCard(pal, "share-detail-card-"+it.ID, func() {
		// Header
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(180), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text(shareItemTitle(it)).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(pal.Ink))
					statusPill(pal, stLbl, stFg, stBg, true)
				})
				var meta []string
				if it.SourceApp != "" {
					meta = append(meta, "来源应用: "+it.SourceApp)
				}
				if it.CreatedAt != "" {
					meta = append(meta, "接收时间: "+compactTime(it.CreatedAt))
				}
				if it.RoutedTarget != "" {
					meta = append(meta, "已路由至: "+it.RoutedTarget)
				}
				if len(meta) > 0 {
					ui.Text(strings.Join(meta, " · ")).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
				}
			})

			dismissBtn := keycapBtn(pal, "share-dismiss-"+it.ID, "archive", "忽略", "标记此条分享为已忽略", busy != "")
			dismissBtn.OnClick(func() {
				p.dismissShareItem(it.ID)
			})

			delBtn := dangerBtn(pal, "share-delete-"+it.ID, "trash", "删除", busy != "")
			delBtn.OnClick(func() {
				p.deleteShareItem(it.ID)
			})
		})

		// URL callout
		if strings.TrimSpace(it.URL) != "" {
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CodeBg), style.BorderWidth(1), style.BorderColor(pal.CodeBorder)).Children(func() {
				svgIcon("external-link", 13.5, pal.Blue)
				ui.Text(it.URL).Style(style.Font("monospace"), style.FontSize(12), style.TextColor(pal.Blue), style.Grow(1), style.MinWidth(0)).Selectable()
			})
		}

		// Text / ExtractedText preview
		body := strings.TrimSpace(it.ExtractedText)
		if body == "" {
			body = strings.TrimSpace(it.Text)
		}
		if body == "" {
			body = strings.TrimSpace(it.Description)
		}
		if body != "" {
			ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
				ui.Text("分享内容预览").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Muted))
				ui.Box().Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					markdown.View(body, &p.mdOpts).Style(style.Width(style.Fill))
				})
			})
		}

		// Attached files preview
		if len(it.Files) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Textf("附带文件 (%d)", len(it.Files)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Muted))
				for _, f := range it.Files {
					ui.Row().
						Key("share-file-"+f.ID).
						Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Children(func() {
							ic := "file"
							if f.IsImage {
								ic = "image"
							}
							svgIcon(ic, 14, pal.Orange)
							ui.Text(f.Name).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if f.FromArchive {
								statusPill(pal, "压缩包解压", pal.Violet, pal.VioletSoft, false)
							}
							if f.MediaType != "" {
								ui.Text(f.MediaType).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle))
							}
							ui.Text(formatBytes(f.Size)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))
						})
				}
			})
		}

		// Promote & Route to Session section
		ui.Column().
			Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(9), style.Radius(10), style.Background(pal.SidebarBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
			Children(func() {
				ui.Text("转入会话 / 提升附件").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink))
				if len(sessions) > 0 {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						ui.Text("目标会话:").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						limit := len(sessions)
						if limit > 5 {
							limit = 5
						}
						for _, s := range sessions[:limit] {
							s := s
							key := s.Key()
							sel := targetSessKey == key
							title := s.Title
							if title == "" {
								title = s.ID
							}
							chipBg, chipBorder := pal.CardBg, pal.Border
							if sel {
								chipBg, chipBorder = pal.OrangeSoft, pal.Orange
							}
							chip := ui.ButtonBase().
								Key("share-target-sess-"+s.ID).
								Style(style.Height(26), style.Padding(0, 9), style.Radius(7), style.Background(chipBg), style.BorderWidth(1), style.BorderColor(chipBorder), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
								Label("目标会话 " + title)
							chip.Children(func() {
								fg := pal.Ink
								if sel {
									fg = pal.Orange
								}
								ui.Text(title).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true), style.MaxWidth(180), style.Ellipsis("…"))
							})
							chip.OnClick(func() {
								p.mu.Lock()
								p.shareTargetSessKey = key
								p.mu.Unlock()
								p.bump()
							})
						}
					})
				}

				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					promoteBtn := primaryBtn(pal, "share-promote-"+it.ID, "paperclip", "转入会话/提升附件", busy != "")
					promoteBtn.OnClick(func() {
						p.promoteShareItem(it, targetSessKey)
					})

					// imShare quick forward actions
					for _, ch := range []struct{ ID, Label string }{
						{"wechat", "转发微信"},
						{"dingtalk", "转发钉钉"},
						{"telegram", "转发 Telegram"},
					} {
						ch := ch
						fwdBtn := keycapBtn(pal, "share-imfwd-"+it.ID+"-"+ch.ID, "send", ch.Label, "通过 imShare 快捷推送到 "+ch.Label, busy != "")
						fwdBtn.OnClick(func() {
							p.quickForwardShareToIM(it, ch.ID)
						})
					}
				})

				if len(promoted) > 0 {
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true), style.Align(style.Center)).Children(func() {
						statusPill(pal, fmt.Sprintf("已提升 %d 个附件", len(promoted)), pal.Emerald, pal.EmeraldSoft, true)
						for _, att := range promoted {
							ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
								ui.Text(att.Name).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Ink), style.SingleLine(true))
							})
						}
					})
				}
			})
	})
}

// --- Share Inbox API Mutations ---

func (p *Page) promoteShareItem(it api.ShareInboxItem, targetSessKey string) {
	if p.client == nil || it.ID == "" {
		return
	}
	p.mu.Lock()
	p.shareActionBusy = "promote"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		atts, err := p.client.PromoteShareInboxAttachments(ctx, it.ID)
		p.mu.Lock()
		p.shareActionBusy = ""
		if err == nil {
			p.sharePromotedByItem[it.ID] = atts
			for i := range p.shareItems {
				if p.shareItems[i].ID == it.ID {
					p.shareItems[i].Status = "routed"
					if targetSessKey != "" {
						p.shareItems[i].RoutedTarget = targetSessKey
					}
					break
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("提升附件失败："+err.Error(), state.ToastError)
			p.notify()
			return
		}

		// Switch to target session FIRST so previous session's draft is preserved
		// and promoted attachments/text are written directly into the target session's composer.
		targetAid, targetSid, hasTargetSession := parseScopeKey(targetSessKey)
		if p.store != nil && hasTargetSession {
			p.store.SetActiveSession(targetAid, targetSid)
		}

		// Stage promoted attachments & text into target session's Store composer.
		if p.store != nil {
			shareText := strings.TrimSpace(it.ExtractedText)
			if shareText == "" {
				shareText = strings.TrimSpace(it.Text)
			}
			if it.URL != "" && !strings.Contains(shareText, it.URL) {
				if shareText != "" {
					shareText += "\n" + it.URL
				} else {
					shareText = it.URL
				}
			}
			p.store.Update(func(st *state.State) {
				for _, a := range atts {
					st.Composer.Attachments = append(st.Composer.Attachments, state.ComposerAttachment{
						Key:        "share-" + a.ID,
						Attachment: a,
					})
				}
				if shareText != "" {
					if strings.TrimSpace(st.Composer.Input) != "" {
						st.Composer.Input = st.Composer.Input + "\n\n" + shareText
					} else {
						st.Composer.Input = shareText
					}
				}
			})
		}
		p.pushToast(fmt.Sprintf("已提升 %d 个附件并转入会话", len(atts)), state.ToastSuccess)
		if hasTargetSession {
			p.openSession(targetAid, targetSid)
		}
		p.notify()
	}()
}

func (p *Page) quickForwardShareToIM(it api.ShareInboxItem, channel string) {
	if p.client == nil {
		return
	}
	parts := []string{}
	if t := shareItemTitle(it); t != "" {
		parts = append(parts, t)
	}
	if body := strings.TrimSpace(it.Text); body != "" {
		parts = append(parts, body)
	}
	if urlStr := strings.TrimSpace(it.URL); urlStr != "" {
		parts = append(parts, urlStr)
	}
	text := strings.Join(parts, "\n")
	p.mu.Lock()
	p.shareActionBusy = "imfwd"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.SendIMBridgeMessage(ctx, api.IMSendRequest{
			Channel: channel,
			Text:    text,
		})
		p.mu.Lock()
		p.shareActionBusy = ""
		p.mu.Unlock()
		if err != nil {
			p.pushToast("转发到 "+imChannelLabel(channel)+" 失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已通过 imShare 转发至 "+imChannelLabel(channel), state.ToastSuccess)
		}
		p.notify()
	}()
}

func (p *Page) dismissShareItem(id string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.shareActionBusy = "dismiss"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DismissShareInboxItem(ctx, id)
		p.mu.Lock()
		p.shareActionBusy = ""
		if err == nil {
			if p.shareFilter == "pending" {
				p.removeShareItemLocked(id)
			} else {
				for i := range p.shareItems {
					if p.shareItems[i].ID == id {
						p.shareItems[i].Status = "dismissed"
						break
					}
				}
			}
			if p.sharePendingCount > 0 {
				p.sharePendingCount--
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("忽略条目失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已忽略分享条目", state.ToastInfo)
		}
		p.notify()
	}()
}

func (p *Page) deleteShareItem(id string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.shareActionBusy = "delete"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DeleteShareInboxItem(ctx, id)
		p.mu.Lock()
		p.shareActionBusy = ""
		if err == nil {
			p.removeShareItemLocked(id)
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("删除分享条目失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已删除分享条目", state.ToastInfo)
		}
		p.notify()
	}()
}

func (p *Page) removeShareItemLocked(id string) {
	next := make([]api.ShareInboxItem, 0, len(p.shareItems))
	for _, it := range p.shareItems {
		if it.ID != id {
			next = append(next, it)
		}
	}
	p.shareItems = next
	if p.selectedShareID == id {
		if len(next) > 0 {
			p.selectedShareID = next[0].ID
		} else {
			p.selectedShareID = ""
		}
	}
}
