package collab

import (
	"fmt"
	"sort"
	"strings"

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
	p.invalidate()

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
		p.invalidate()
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

func shareStatusBadge(status string, pal theme.Palette) (string, ui.Color, ui.Color) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "routed":
		return "已转入", pal.Emerald, pal.EmeraldSoft
	case "dismissed":
		return "已忽略", pal.Muted, pal.WellBg
	default:
		return "待处理", pal.Orange, pal.OrangeSoft
	}
}

func (p *Page) renderShareTab(c *ui.Context, pal theme.Palette) {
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

	ui.Column(c).Fill().Children(func() {
		// --- Top OS Share Target Status Banner ---
		ui.Row(c).
			Key("share-status-banner").
			FillWidth().
			Padding(10, 18).
			Gap(10).
			AlignItems(ui.Center).
			Background(pal.CardBg).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.Border).
			Shrink(0).
			Wrap().
			Children(func() {
				svgIcon(c, "handoff", 15, pal.Orange)
				ui.Text(c, "系统分享目标 & IM 转发收件箱").FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
				if stLoaded {
					switch {
					case st.Registered:
						statusPill(c, pal, "已注册 ("+st.Platform+")", pal.Emerald, pal.EmeraldSoft, true)
					case st.Supported:
						statusPill(c, pal, "支持但未注册 ("+st.Platform+")", pal.Amber, pal.AmberSoft, true)
					default:
						plat := st.Platform
						if plat == "" {
							plat = "当前平台"
						}
						statusPill(c, pal, "仅 HTTP/IM 收件箱 ("+plat+")", pal.Muted, pal.WellBg, false)
					}
					if st.Message != "" {
						ui.Text(c, st.Message).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
					}
				}
				ui.Box(c).Grow(1)

				// Filter segmented bar
				ui.Row(c).Padding(2, 2).Gap(2).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					for _, f := range []struct{ ID, Label string }{
						{"pending", fmt.Sprintf("待处理 (%d)", pendingCount)},
						{"routed", "已转入"},
						{"dismissed", "已忽略"},
						{"", "全部"},
					} {
						f := f
						act := filter == f.ID
						btn := ui.ButtonBase(c).
							Key("share-filter-" + f.ID).
							Height(25).
							Padding(0, 9).
							Radius(6).
							Center().
							Cursor(ui.CursorPointer).
							Label("筛选分享 " + f.Label)
						if act {
							btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
						}
						btn.Children(func() {
							fg := pal.Muted
							if act {
								fg = pal.Ink
							}
							ui.Text(c, f.Label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
						})
						if btn.Clicked() {
							p.mu.Lock()
							p.shareFilter = f.ID
							p.mu.Unlock()
							p.loadShareInbox(true)
						}
					}
				})

				refBtn := keycapBtn(c, pal, "share-inbox-refresh", "refresh", "刷新列表", "刷新分享收件箱", shareLoading)
				if refBtn.Clicked() {
					p.loadShareInbox(true)
				}
			})

		// --- Split Body: Left Incoming Items List + Right Item Preview & Actions ---
		ui.Row(c).Grow(1).FillWidth().MinHeight(0).Children(func() {
			// Left list
			ui.Column(c).
				Key("share-list-rail").
				Width(316).
				FillHeight().
				Shrink(0).
				Background(pal.SidebarBg).
				BorderWidth(0, 1, 0, 0).
				BorderColor(pal.Border).
				Children(func() {
					ui.Scroll(c).Key("share-list-scroll").Grow(1).FillWidth().Children(func() {
						ui.Column(c).FillWidth().Padding(10, 10).Gap(7).Children(func() {
							if shareLoading && len(items) == 0 {
								ui.Row(c).Padding(16, 10).Gap(8).AlignItems(ui.Center).Children(func() {
									theme.LiveSpinner(c, pal, 14)
									ui.Text(c, "正在加载收件箱条目…").FontSize(12).TextColor(pal.Muted)
								})
								return
							}
							if len(items) == 0 {
								ui.Column(c).FillWidth().Padding(24, 12).Gap(6).AlignItems(ui.Center).Children(func() {
									svgIcon(c, "handoff", 22, pal.Subtle)
									ui.Text(c, "收件箱为空").FontSize(13).FontWeight(650).TextColor(pal.Muted)
									ui.Text(c, "从系统分享面板或外部应用转发的文本、图片与压缩包将汇聚于此。").FontSize(11.5).TextColor(pal.Subtle).Wrap()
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
								card := ui.ButtonBase(c).
									Key("share-item-" + it.ID).
									FillWidth().
									Column().
									AlignItems(ui.Start).
									Padding(10, 11).
									Gap(5).
									Radius(10).
									Background(bg).
									Border(1, border).
									Cursor(ui.CursorPointer).
									Label(shareItemTitle(it))
								if !isAct && card.Hovered() {
									card.Background(pal.CardHover).Border(1, pal.BorderStrong)
								}
								card.Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, shareItemTitle(it)).FontSize(12.5).FontWeight(650).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
										statusPill(c, pal, stLbl, stFg, stBg, false)
									})
									ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
										if it.SourceApp != "" {
											ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Children(func() {
												ui.Text(c, it.SourceApp).FontSize(10.5).TextColor(pal.Muted).SingleLine()
											})
										}
										if len(it.Files) > 0 {
											ui.Box(c).Padding(1, 6).Radius(5).Background(pal.BlueSoft).Children(func() {
												ui.Text(c, fmt.Sprintf("%d 附件", len(it.Files))).FontSize(10.5).FontWeight(600).TextColor(pal.Blue).SingleLine()
											})
										}
										if it.CreatedAt != "" {
											ui.Text(c, compactTime(it.CreatedAt)).Font("monospace").FontSize(10).TextColor(pal.Subtle)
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
										ui.Text(c, excerpt).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
									}
								})
								if card.Clicked() {
									p.mu.Lock()
									p.selectedShareID = it.ID
									p.mu.Unlock()
									p.invalidate()
								}
							}
						})
					})
				})

			// Right preview & actions pane
			ui.Scroll(c).Key("share-detail-scroll").Grow(1).FillHeight().Children(func() {
				ui.Column(c).FillWidth().Padding(18, 22).Gap(14).MaxWidth(960).Children(func() {
					renderErrorBanner(c, pal, shareErr)
					if selected == nil {
						renderEmptyPane(c, pal, "handoff", "选择一条分享条目预览详情", "可将系统转发的文本与文件一键提升为会话附件并转入目标对话，或通过 imShare 快捷推送至外部 IM。")
						return
					}

					it := *selected
					p.renderShareDetailCard(c, pal, it, sessions, targetSessKey, promoted, busy)
				})
			})
		})
	})
}

func (p *Page) renderShareDetailCard(c *ui.Context, pal theme.Palette, it api.ShareInboxItem, sessions []api.Session, targetSessKey string, promoted []api.Attachment, busy string) {
	stLbl, stFg, stBg := shareStatusBadge(it.Status, pal)

	braunCard(c, pal, "share-detail-card-"+it.ID, func() {
		// Header
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(180).Gap(3).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, shareItemTitle(it)).FontSize(16).FontWeight(700).TextColor(pal.Ink)
					statusPill(c, pal, stLbl, stFg, stBg, true)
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
					ui.Text(c, strings.Join(meta, " · ")).FontSize(11.5).TextColor(pal.Muted)
				}
			})

			dismissBtn := keycapBtn(c, pal, "share-dismiss-"+it.ID, "archive", "忽略", "标记此条分享为已忽略", busy != "")
			if dismissBtn.Clicked() {
				p.dismissShareItem(it.ID)
			}

			delBtn := dangerBtn(c, pal, "share-delete-"+it.ID, "trash", "删除", busy != "")
			if delBtn.Clicked() {
				p.deleteShareItem(it.ID)
			}
		})

		// URL callout
		if strings.TrimSpace(it.URL) != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.CodeBg).Border(1, pal.CodeBorder).Children(func() {
				svgIcon(c, "external-link", 13.5, pal.Blue)
				ui.Text(c, it.URL).Font("monospace").FontSize(12).TextColor(pal.Blue).Selectable().Grow(1).MinWidth(0).Wrap()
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
			ui.Column(c).FillWidth().Gap(5).Children(func() {
				ui.Text(c, "分享内容预览").FontSize(12).FontWeight(650).TextColor(pal.Muted)
				ui.Box(c).FillWidth().Padding(12, 14).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
					markdown.View(c, body, &p.mdOpts).FillWidth()
				})
			})
		}

		// Attached files preview
		if len(it.Files) > 0 {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("附带文件 (%d)", len(it.Files))).FontSize(12).FontWeight(650).TextColor(pal.Muted)
				for _, f := range it.Files {
					ui.Row(c).
						Key("share-file-" + f.ID).
						FillWidth().
						Padding(7, 10).
						Gap(8).
						AlignItems(ui.Center).
						Radius(8).
						Background(pal.CanvasBg).
						Border(1, pal.Border).
						Children(func() {
							ic := "file"
							if f.IsImage {
								ic = "image"
							}
							svgIcon(c, ic, 14, pal.Orange)
							ui.Text(c, f.Name).FontSize(12.5).FontWeight(600).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							if f.FromArchive {
								statusPill(c, pal, "压缩包解压", pal.Violet, pal.VioletSoft, false)
							}
							if f.MediaType != "" {
								ui.Text(c, f.MediaType).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							}
							ui.Text(c, formatBytes(f.Size)).Font("monospace").FontSize(11).TextColor(pal.Muted)
						})
				}
			})
		}

		// Promote & Route to Session section
		ui.Column(c).
			FillWidth().
			Padding(12, 14).
			Gap(9).
			Radius(10).
			Background(pal.SidebarBg).
			Border(1, pal.Border).
			Children(func() {
				ui.Text(c, "转入会话 / 提升附件").FontSize(12.5).FontWeight(700).TextColor(pal.Ink)
				if len(sessions) > 0 {
					ui.Row(c).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
						ui.Text(c, "目标会话:").FontSize(11.5).TextColor(pal.Muted)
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
							chip := ui.ButtonBase(c).
								Key("share-target-sess-" + s.ID).
								Height(26).
								Padding(0, 9).
								Radius(7).
								Center().
								Cursor(ui.CursorPointer).
								Label("目标会话 " + title)
							if sel {
								chip.Background(pal.OrangeSoft).Border(1, pal.Orange)
							} else {
								chip.Background(pal.CardBg).Border(1, pal.Border)
							}
							chip.Children(func() {
								fg := pal.Ink
								if sel {
									fg = pal.Orange
								}
								ui.Text(c, title).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine().MaxWidth(180).Ellipsis("…")
							})
							if chip.Clicked() {
								p.mu.Lock()
								p.shareTargetSessKey = key
								p.mu.Unlock()
							}
						}
					})
				}

				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					promoteBtn := primaryBtn(c, pal, "share-promote-"+it.ID, "paperclip", "转入会话/提升附件", busy != "")
					if promoteBtn.Clicked() {
						p.promoteShareItem(it, targetSessKey)
					}

					// imShare quick forward actions
					for _, ch := range []struct{ ID, Label string }{
						{"wechat", "转发微信"},
						{"dingtalk", "转发钉钉"},
						{"telegram", "转发 Telegram"},
					} {
						ch := ch
						fwdBtn := keycapBtn(c, pal, "share-imfwd-"+it.ID+"-"+ch.ID, "send", ch.Label, "通过 imShare 快捷推送到 "+ch.Label, busy != "")
						if fwdBtn.Clicked() {
							p.quickForwardShareToIM(it, ch.ID)
						}
					}
				})

				if len(promoted) > 0 {
					ui.Row(c).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
						statusPill(c, pal, fmt.Sprintf("已提升 %d 个附件", len(promoted)), pal.Emerald, pal.EmeraldSoft, true)
						for _, att := range promoted {
							ui.Box(c).Padding(2, 7).Radius(6).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
								ui.Text(c, att.Name).Font("monospace").FontSize(11).TextColor(pal.Ink).SingleLine()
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
	p.invalidate()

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
			p.invalidate()
			return
		}

		// Stage promoted attachments & text into Store composer and open target session if selected.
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
		if aid, sid, ok := parseScopeKey(targetSessKey); ok {
			p.openSession(aid, sid)
		}
		p.invalidate()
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
	p.invalidate()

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
		p.invalidate()
	}()
}

func (p *Page) dismissShareItem(id string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.shareActionBusy = "dismiss"
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
	}()
}

func (p *Page) deleteShareItem(id string) {
	if p.client == nil || id == "" {
		return
	}
	p.mu.Lock()
	p.shareActionBusy = "delete"
	p.mu.Unlock()
	p.invalidate()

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
		p.invalidate()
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
