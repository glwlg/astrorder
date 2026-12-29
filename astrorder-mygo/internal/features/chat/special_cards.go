package chat

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// doubleCheckSVG matches Tabler IconChecks (✓✓ read/delivered ticks in Transcript.tsx).
var doubleCheckSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M7 12l5 5l10 -10"/><path d="M2 12l5 5m5 -5l5 -5"/></svg>`))

// foldDividerSVG matches Tabler IconFold used by CompactionDivider.tsx.
var foldDividerSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v6l3 -3m-6 0l3 3"/><path d="M12 21v-6l3 3m-6 0l3 -3"/><path d="M4 12h1"/><path d="M9 12h1"/><path d="M14 12h1"/><path d="M19 12h1"/></svg>`))

// renderDateDivider renders a subtle horizontal date divider ("— 2026/12/28 —").
func (v *View) renderDateDivider(c *ui.Context, p theme.Palette, label string) {
	if label == "" {
		return
	}
	ui.Row(c).
		WidthPercent(100).
		AlignItems(ui.Center).
		Gap(12).
		Padding(4, 0, 8, 0).
		Children(func() {
			ui.Box(c).Grow(1).Height(1).Background(p.Border)
			ui.Text(c, label).Font("monospace").FontSize(11).TextColor(p.Subtle).SingleLine().Shrink(0)
			ui.Box(c).Grow(1).Height(1).Background(p.Border)
		})
}

// renderCompactionDivider mirrors frontend/src/features/chat/CompactionDivider.tsx 1:1.
func (v *View) renderCompactionDivider(c *ui.Context, p theme.Palette, msg api.Message) {
	text := strings.TrimSpace(msg.EffectiveText())
	isLiveCompacting := text == "正在压缩上下文"
	isFailed := text == "上下文压缩失败" || text == "上下文压缩状态未确认"
	hasDetail := text != "" &&
		text != "正在压缩上下文" &&
		text != "上下文压缩完成" &&
		text != "上下文压缩失败" &&
		text != "上下文压缩状态未确认"

	pillLabel := "上下文已压缩"
	pillColor := p.Muted
	if isLiveCompacting {
		pillLabel = "正在压缩上下文，请稍候…"
		pillColor = p.Blue
	} else if isFailed {
		pillLabel = text
		pillColor = p.Amber
	}

	noticeKey := "compaction:" + msg.ID
	detailOpen := v.expandedNotices[noticeKey]

	ui.Column(c.Key("compaction-"+msg.ID)).
		WidthPercent(100).
		AlignItems(ui.Center).
		Gap(6).
		Padding(4, 0).
		Children(func() {
			ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Box(c).Grow(1).Height(1).Background(p.Border)
				pill := ui.Row(c).
					Height(26).
					Padding(0, 11).
					Gap(6).
					AlignItems(ui.Center).
					Radius(99).
					Background(p.CardBg).
					Border(1, p.Border).
					Shrink(0)
				if hasDetail {
					pill.Cursor(ui.CursorPointer)
					if pill.Hovered() {
						pill.Background(p.CardHover)
					}
				}
				pill.Children(func() {
					if isLiveCompacting {
						theme.LiveSpinner(c, p, 12)
					} else {
						ui.Icon(c, foldDividerSVG).Size(13, 13).TextColor(pillColor).Shrink(0)
					}
					ui.Text(c, pillLabel).FontSize(11.5).FontWeight(600).TextColor(pillColor).SingleLine()
					if hasDetail {
						chev := "chevron-right"
						if detailOpen {
							chev = "chevron-down"
						}
						svgIcon(c, chev, 11.5, p.Subtle)
					}
				})
				if hasDetail && pill.Clicked() {
					v.expandedNotices[noticeKey] = !detailOpen
				}
				ui.Box(c).Grow(1).Height(1).Background(p.Border)
			})

			if hasDetail {
				toggleBtn := ui.Row(c).
					Padding(2, 8).
					Gap(4).
					AlignItems(ui.Center).
					Radius(6).
					Cursor(ui.CursorPointer)
				if toggleBtn.Hovered() {
					toggleBtn.Background(p.CardHover)
				}
				toggleBtn.Children(func() {
					lbl := "查看压缩摘要与详情"
					if detailOpen {
						lbl = "收起压缩摘要"
					}
					ui.Text(c, lbl).FontSize(11).TextColor(p.Subtle).SingleLine()
				})
				if toggleBtn.Clicked() {
					v.expandedNotices[noticeKey] = !detailOpen
				}

				if detailOpen {
					ui.Box(c).
						WidthPercent(100).
						Padding(10, 12).
						Radius(9).
						Background(p.CodeBg).
						Border(1, p.CodeBorder).
						Children(func() {
							ui.Text(c, text).
								Font("monospace").
								FontSize(11.5).
								LineHeight(1.5).
								TextColor(p.Muted).
								Selectable().
								Wrap()
						})
				}
			}
		})
}

// renderHandoffSummaryCard mirrors frontend/src/features/chat/HandoffSummaryCard.tsx 1:1.
func (v *View) renderHandoffSummaryCard(c *ui.Context, p theme.Palette, msg api.Message) {
	raw := strings.TrimSpace(msg.EffectiveText())
	body := raw
	for _, prefix := range []string{"<!-- astrorder:handoff -->", "[HANDOFF SUMMARY]", "[SESSION HANDOFF]"} {
		if strings.HasPrefix(strings.ToUpper(body), strings.ToUpper(prefix)) {
			body = strings.TrimSpace(body[len(prefix):])
		}
	}

	noticeKey := "handoff:" + msg.ID
	open := v.expandedNotices[noticeKey]

	ui.Column(c.Key("handoff-"+msg.ID)).
		WidthPercent(100).
		Radius(11).
		Background(p.CardBg).
		Border(1, p.Border).
		Clip().
		Children(func() {
			hdr := ui.Row(c).
				WidthPercent(100).
				Padding(9, 12).
				Gap(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer)
			if hdr.Hovered() {
				hdr.Background(p.CardHover)
			}
			hdr.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(c, chev, 13, p.Muted)
				svgIcon(c, "handoff", 14, p.Violet)
				ui.Text(c, "交接摘要").FontSize(12.5).FontWeight(650).TextColor(p.Ink).SingleLine()
				ui.Box(c).Padding(1, 7).Radius(99).Background(p.EmeraldSoft).Shrink(0).Children(func() {
					ui.Text(c, "已注入上下文").FontSize(10.5).FontWeight(600).TextColor(p.Emerald).SingleLine()
				})
				ui.Spacer(c)
				copyBtn := ui.Row(c).Padding(2, 7).Gap(4).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
				if copyBtn.Hovered() {
					copyBtn.Background(p.WellBg)
				}
				copyBtn.Children(func() {
					svgIcon(c, "copy", 12, p.Muted)
					ui.Text(c, "复制摘要").FontSize(11).TextColor(p.Muted).SingleLine()
				})
				if copyBtn.Clicked() {
					mygo.Clipboard.WriteText(body)
					v.store.PushToast("已复制交接摘要", state.ToastSuccess, 2*time.Second)
				}
			})
			if hdr.Clicked() {
				v.expandedNotices[noticeKey] = !open
			}

			if open && body != "" {
				ui.Column(c).
					WidthPercent(100).
					Padding(10, 14).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Children(func() {
						markdown.View(c, body, &v.mdOpts)
					})
			}
		})
}

// renderSystemNoticeRow renders system / model-switch / native notices cleanly without ugly raw envelopes.
func (v *View) renderSystemNoticeRow(c *ui.Context, p theme.Palette, msg api.Message) {
	raw := strings.TrimSpace(msg.EffectiveText())
	if raw == "" {
		return
	}
	if isCompactionMessage(msg) {
		v.renderCompactionDivider(c, p, msg)
		return
	}
	if isModelChangeNotice(raw) {
		v.renderCollapsibleNoticePill(c, p, "model:"+msg.ID, "模型已切换", raw, "sliders", p.Muted)
		return
	}
	if isHandoffMessage(msg) {
		v.renderHandoffSummaryCard(c, p, msg)
		return
	}
	// General clean system notice bar
	ui.Row(c.Key("sys-"+msg.ID)).
		WidthPercent(100).
		Justify(ui.Center).
		Children(func() {
			ui.Row(c).
				MaxWidth(760).
				Padding(6, 12).
				Gap(7).
				AlignItems(ui.Center).
				Radius(9).
				Background(p.CardActive).
				Border(1, p.Border).
				Children(func() {
					svgIcon(c, "info", 13.5, p.Muted)
					ui.Text(c, raw).FontSize(12).LineHeight(1.5).TextColor(p.Muted).Wrap().Shrink(1).MinWidth(0)
				})
		})
}

func (v *View) renderCollapsibleNoticePill(c *ui.Context, p theme.Palette, noticeKey, summary, detail, iconName string, accent ui.Color) {
	open := v.expandedNotices[noticeKey]
	ui.Column(c.Key(noticeKey)).
		WidthPercent(100).
		AlignItems(ui.Start).
		Gap(5).
		Children(func() {
			btn := ui.Row(c).
				Height(28).
				Padding(0, 10).
				Gap(6).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.CardActive).
				Border(1, p.Border).
				Cursor(ui.CursorPointer)
			if btn.Hovered() {
				btn.Background(p.CardHover)
			}
			btn.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(c, chev, 12, p.Muted)
				if iconName != "" {
					svgIcon(c, iconName, 13, accent)
				}
				ui.Text(c, summary).FontSize(12).FontWeight(600).TextColor(p.Muted).SingleLine()
			})
			if btn.Clicked() {
				v.expandedNotices[noticeKey] = !open
			}
			if open && strings.TrimSpace(detail) != "" {
				ui.Box(c).
					WidthPercent(100).
					Padding(8, 12).
					Radius(8).
					Background(p.CodeBg).
					Border(1, p.CodeBorder).
					Children(func() {
						ui.Text(c, detail).Font("monospace").FontSize(11.5).LineHeight(1.48).TextColor(p.Muted).Selectable().Wrap()
					})
			}
		})
}

// renderInterruptedNotice mirrors MessageBody.tsx lines 75-78 ("本轮已中断" + "查看原始记录").
func (v *View) renderInterruptedNotice(c *ui.Context, p theme.Palette, msg api.Message) {
	noticeKey := "interrupted:" + msg.ID
	open := v.expandedNotices[noticeKey]
	ui.Column(c.Key(noticeKey)).WidthPercent(100).AlignItems(ui.Start).Gap(6).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Row(c).
				Height(28).
				Padding(0, 10).
				Gap(6).
				AlignItems(ui.Center).
				Radius(8).
				Background(p.AmberSoft).
				Children(func() {
					svgIcon(c, "stop", 12.5, p.Amber)
					ui.Text(c, "本轮已中断").FontSize(12.5).FontWeight(600).TextColor(p.Amber).SingleLine()
				})
			rawBtn := ui.Row(c).Padding(3, 8).Gap(4).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
			if rawBtn.Hovered() {
				rawBtn.Background(p.CardHover)
			}
			rawBtn.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(c, chev, 11.5, p.Subtle)
				ui.Text(c, "查看原始记录").FontSize(11.5).TextColor(p.Muted).SingleLine()
			})
			if rawBtn.Clicked() {
				v.expandedNotices[noticeKey] = !open
			}
		})
		if open {
			ui.Box(c).Padding(6, 10).Radius(7).Background(p.CodeBg).Border(1, p.CodeBorder).Children(func() {
				ui.Text(c, strings.TrimSpace(msg.EffectiveText())).Font("monospace").FontSize(11.5).TextColor(p.Muted).Selectable()
			})
		}
	})
}

// renderCodeCommentsCard mirrors frontend/src/components/CodeCommentsBlock.tsx 1:1.
func (v *View) renderCodeCommentsCard(c *ui.Context, p theme.Palette, msgID string, comments []codeCommentItem) {
	if len(comments) == 0 {
		return
	}
	headerTitle := fmt.Sprintf("%d comments", len(comments))
	if len(comments) == 1 {
		headerTitle = "1 comment"
	}

	ui.Column(c.Key("code-comments-"+msgID)).
		WidthPercent(100).
		Radius(10).
		Background(p.CardBg).
		Border(1, p.Border).
		Clip().
		Children(func() {
			// Header bar
			ui.Row(c).
				WidthPercent(100).
				Padding(7, 11).
				Gap(7).
				AlignItems(ui.Center).
				Background(p.CardActive).
				BorderWidth(0, 0, 1, 0).
				BorderColor(p.Border).
				Children(func() {
					svgIcon(c, "chat", 13.5, p.Muted)
					ui.Text(c, headerTitle).FontSize(12).FontWeight(650).TextColor(p.Ink).SingleLine()
					ui.Spacer(c)
					copyBtn := ui.Row(c).Padding(2, 7).Gap(4).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer)
					if copyBtn.Hovered() {
						copyBtn.Background(p.CardHover)
					}
					copyBtn.Children(func() {
						svgIcon(c, "copy", 12, p.Muted)
						ui.Text(c, "复制").FontSize(11).TextColor(p.Muted).SingleLine()
					})
					if copyBtn.Clicked() {
						var sb strings.Builder
						for i, cm := range comments {
							if i > 0 {
								sb.WriteString("\n\n")
							}
							pri := "P2"
							if cm.Priority >= 0 {
								pri = fmt.Sprintf("P%d", cm.Priority)
							}
							cleanTitle := priorityPrefixRe.ReplaceAllString(cm.Title, "")
							cf := cleanCodeCommentFilePath(cm.File)
							loc := cf
							if cm.Start > 0 {
								if cm.End > 0 && cm.End != cm.Start {
									loc = fmt.Sprintf("%s:%d-%d", cf, cm.Start, cm.End)
								} else {
									loc = fmt.Sprintf("%s:%d", cf, cm.Start)
								}
							}
							fmt.Fprintf(&sb, "### [%s] %s\n\n位置：`%s`\n\n问题描述：%s", pri, cleanTitle, loc, cm.Body)
						}
						mygo.Clipboard.WriteText(sb.String())
						v.store.PushToast("已复制审查注释", state.ToastSuccess, 2*time.Second)
					}
				})

			// Comment rows
			ui.Column(c).WidthPercent(100).Padding(4, 6).Gap(2).Children(func() {
				for idx, cm := range comments {
					idx := idx
					cm := cm
					rowKey := fmt.Sprintf("cc:%s:%d", msgID, idx)
					open := v.expandedCodeComments[rowKey]

					priLabel := "P2"
					priBg, priFg := p.AmberSoft, p.Amber
					if cm.Priority >= 0 {
						priLabel = fmt.Sprintf("P%d", cm.Priority)
						switch cm.Priority {
						case 0, 1:
							priBg, priFg = p.RedSoft, p.Red
						case 2:
							priBg, priFg = p.AmberSoft, p.Amber
						default:
							priBg, priFg = p.BlueSoft, p.Blue
						}
					}
					cleanTitle := priorityPrefixRe.ReplaceAllString(cm.Title, "")
					cleanFile := cleanCodeCommentFilePath(cm.File)
					displayFile := displayCodeCommentFile(cleanFile, cm.Start, cm.End)

					ui.Column(c.Key(rowKey)).WidthPercent(100).Children(func() {
						row := ui.Row(c).
							WidthPercent(100).
							Padding(5, 6).
							Gap(8).
							AlignItems(ui.Center).
							Radius(6).
							Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(p.CardHover)
						}
						row.Children(func() {
							ui.Box(c).Padding(1, 5).Radius(4).Background(priBg).Shrink(0).Children(func() {
								ui.Text(c, priLabel).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(priFg).SingleLine()
							})
							ui.Text(c, cleanTitle).
								FontSize(12.5).
								FontWeight(550).
								TextColor(p.Ink).
								SingleLine().
								Ellipsis("…").
								Grow(1).
								MinWidth(0)
							if displayFile != "" {
								fileLink := ui.Row(c).Padding(1, 6).Radius(5).Background(p.WellBg).Cursor(ui.CursorPointer).Shrink(0)
								fileLink.Tooltip(cleanFile)
								fileLink.Children(func() {
									ui.Text(c, displayFile).Font("monospace").FontSize(11).TextColor(p.Muted).SingleLine()
								})
								if fileLink.Clicked() && cleanFile != "" {
									v.openSidecarForPathAtLine(cleanFile, cm.Start, cm.End)
								}
							}
						})
						if row.Clicked() && strings.TrimSpace(cm.Body) != "" {
							v.expandedCodeComments[rowKey] = !open
						}
						if open && strings.TrimSpace(cm.Body) != "" {
							ui.Box(c).
								WidthPercent(100).
								Padding(6, 10, 8, 36).
								Children(func() {
									ui.Text(c, cm.Body).FontSize(12).LineHeight(1.5).TextColor(p.Muted).Selectable().Wrap()
								})
						}
					})
				}
			})
		})
}

// renderNoosphereSyncReceipt mirrors frontend/src/features/chat/NoosphereSyncReceipt.tsx 1:1.
func (v *View) renderNoosphereSyncReceipt(c *ui.Context, p theme.Palette, msgID string, receipt *noosphereSyncReceipt) {
	if receipt == nil {
		return
	}
	badges := receipt.badges()
	if len(badges) == 0 {
		return
	}
	hasDetails := len(receipt.EntityRefs) > 0 || len(receipt.Notes) > 0
	noticeKey := "noo-receipt:" + msgID
	expanded := v.expandedNotices[noticeKey]

	ui.Column(c.Key(noticeKey)).
		WidthPercent(100).
		Radius(9).
		Background(p.CardActive).
		Border(1, p.Border).
		Clip().
		Children(func() {
			ui.Row(c).
				WidthPercent(100).
				Padding(6, 10).
				Gap(7).
				AlignItems(ui.Center).
				Children(func() {
					svgIcon(c, "noosphere", 14, p.Violet)
					ui.Text(c, "已同步识海").FontSize(11.5).FontWeight(650).TextColor(p.Ink).SingleLine().Shrink(0)
					ui.Text(c, strings.Join(badges, " · ")).
						FontSize(11.5).
						TextColor(p.Muted).
						SingleLine().
						Ellipsis("…").
						Grow(1).
						MinWidth(0)
					if hasDetails {
						detBtn := ui.Row(c).
							Height(22).
							Padding(0, 7).
							Gap(3).
							AlignItems(ui.Center).
							Radius(6).
							Cursor(ui.CursorPointer).
							Shrink(0)
						if detBtn.Hovered() {
							detBtn.Background(p.CardHover)
						}
						detBtn.Children(func() {
							chev := "chevron-right"
							lbl := "明细"
							if expanded {
								chev = "chevron-down"
								lbl = "收起"
							}
							svgIcon(c, chev, 11, p.Muted)
							ui.Text(c, lbl).FontSize(11).TextColor(p.Muted).SingleLine()
						})
						if detBtn.Clicked() {
							v.expandedNotices[noticeKey] = !expanded
						}
					}
					openNooBtn := ui.Row(c).
						Key("noo-receipt-open-"+msgID).
						Height(22).
						Padding(0, 7).
						Gap(3).
						AlignItems(ui.Center).
						Radius(6).
						Cursor(ui.CursorPointer).
						Tooltip("打开识海查看同步详情").
						Label("前往识海").
						Shrink(0)
					if openNooBtn.Hovered() {
						openNooBtn.Background(p.VioletSoft)
					}
					openNooBtn.Children(func() {
						ui.Text(c, "前往识海").FontSize(11).FontWeight(600).TextColor(p.Violet).SingleLine()
						svgIcon(c, "external-link", 10.5, p.Violet)
					})
					if openNooBtn.Clicked() {
						v.navigateToNoosphere(receipt.PrimaryRealmID, state.NoosphereTabCodex)
					}
				})

			if expanded && hasDetails {
				ui.Column(c).
					WidthPercent(100).
					Padding(8, 10).
					Gap(6).
					BorderWidth(1, 0, 0, 0).
					BorderColor(p.Border).
					Children(func() {
						if len(receipt.EntityRefs) > 0 {
							ui.Row(c).WidthPercent(100).Wrap().Gap(5).Children(func() {
								limit := len(receipt.EntityRefs)
								if limit > 14 {
									limit = 14
								}
								for idx, ref := range receipt.EntityRefs[:limit] {
									ref := ref
									chip := ui.Row(c).
										Key(fmt.Sprintf("noo-ent-%s-%d", msgID, idx)).
										Padding(2, 8).
										Gap(4).
										AlignItems(ui.Center).
										Radius(99).
										Background(p.VioletSoft).
										Border(1, p.Violet.Alpha(0.25)).
										Cursor(ui.CursorPointer).
										Tooltip("在识海星图查看实体：" + ref.Label).
										Label(ref.Label)
									if chip.Hovered() {
										chip.Border(1, p.Violet)
									}
									chip.Children(func() {
										ui.Text(c, ref.Label).FontSize(11).FontWeight(550).TextColor(p.Violet).SingleLine()
									})
									if chip.Clicked() {
										realm := ref.RealmID
										if realm == "" {
											realm = receipt.PrimaryRealmID
										}
										v.navigateToNoosphere(realm, state.NoosphereTabConstellation)
									}
								}
								if len(receipt.EntityRefs) > limit {
									ui.Text(c, fmt.Sprintf("+%d 更多", len(receipt.EntityRefs)-limit)).FontSize(11).TextColor(p.Subtle).SingleLine()
								}
							})
						}
						if len(receipt.Notes) > 0 {
							ui.Column(c).WidthPercent(100).Gap(3).Children(func() {
								for _, note := range receipt.Notes {
									ui.Text(c, "• "+note).FontSize(11.5).TextColor(p.Muted).Wrap()
								}
							})
						}
					})
			}
		})
}

// renderAsyncQuestionCard mirrors frontend/src/components/AsyncUserInputCard.tsx 1:1.
func (v *View) renderAsyncQuestionCard(c *ui.Context, p theme.Palette, snap viewSnapshot, msg api.Message, continued bool) {
	if len(msg.Questions) == 0 {
		return
	}
	sender := cleanAuthorKindLabel(snap.Agent.Kind)
	if sender == "Agent" && msg.AgentID != "" {
		sender = cleanAuthorKindLabel(msg.AgentID)
	}
	closed := continued || msg.Answered

	ui.Column(c.Key("async-q-"+msg.ID)).
		WidthPercent(100).
		Padding(12, 14).
		Gap(10).
		Radius(11).
		Background(p.CardBg).
		Border(1, p.BorderStrong).
		Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				svgIcon(c, "chat", 15, p.Blue)
				ui.Text(c, sender+" 向你提问").FontSize(13).FontWeight(650).TextColor(p.Ink).SingleLine()
			})

			if closed {
				statusText := "已有后续输入，此问题已结束。"
				if msg.Answered {
					statusText = "此问题已回答。"
				}
				ui.Text(c, statusText).FontSize(12).TextColor(p.Muted).SingleLine()
			}

			for qi, q := range msg.Questions {
				qi := qi
				q := q
				pickKey := fmt.Sprintf("%s:%d", msg.ID, qi)
				selected := v.asyncQuestionPicks[pickKey]
				ui.Column(c.Key("q-"+pickKey)).WidthPercent(100).Gap(6).Children(func() {
					ui.Text(c, q.Title).FontSize(13).FontWeight(600).TextColor(p.Ink).Wrap()
					if !closed && len(q.Options) > 0 {
						ui.Row(c).WidthPercent(100).Wrap().Gap(6).Children(func() {
							for _, opt := range q.Options {
								opt := opt
								isSel := selected == opt
								bg := p.CardActive
								bd := p.Border
								fg := p.Ink
								if isSel {
									bg = p.BlueSoft
									bd = p.Blue
									fg = p.Blue
								}
								chip := ui.Row(c).
									Height(28).
									Padding(0, 10).
									Gap(5).
									AlignItems(ui.Center).
									Radius(8).
									Background(bg).
									Border(1, bd).
									Cursor(ui.CursorPointer)
								if chip.Hovered() && !isSel {
									chip.Background(p.CardHover)
								}
								chip.Children(func() {
									if isSel {
										svgIcon(c, "check", 12, p.Blue)
									}
									ui.Text(c, opt).FontSize(12).FontWeight(550).TextColor(fg).SingleLine()
								})
								if chip.Clicked() {
									v.asyncQuestionPicks[pickKey] = opt
								}
							}
						})
					}
				})
			}

			if !closed {
				var answers []string
				allPicked := true
				for qi, q := range msg.Questions {
					ans := strings.TrimSpace(v.asyncQuestionPicks[fmt.Sprintf("%s:%d", msg.ID, qi)])
					if ans == "" {
						allPicked = false
						break
					}
					if len(msg.Questions) == 1 {
						answers = append(answers, ans)
					} else {
						answers = append(answers, q.Title+"\n"+ans)
					}
				}
				if allPicked && len(answers) > 0 {
					replyText := strings.Join(answers, "\n\n")
					sendBtn := ui.Row(c).
						Height(30).
						Padding(0, 14).
						Gap(5).
						AlignItems(ui.Center).
						Radius(8).
						Background(p.Blue).
						Cursor(ui.CursorPointer)
					sendBtn.Children(func() {
						svgIcon(c, "send", 13, p.SubmitInk)
						ui.Text(c, "发送回答").FontSize(12.5).FontWeight(650).TextColor(p.SubmitInk).SingleLine()
					})
					if sendBtn.Clicked() {
						v.store.Update(func(st *state.State) {
							st.Composer.Input = replyText
						})
						v.submitComposer(false)
					}
				}
			}
		})
}

// renderFileAttachmentChips renders inside-bubble (or beneath-message) clickable file chips
// with type-specific icons, semantic accent tints, tooltips ("在右侧打开视频审片台：..."),
// and Sidecar preview routing.
func (v *View) renderFileAttachmentChips(c *ui.Context, p theme.Palette, keyPrefix string, files []extractedFileRef) {
	if len(files) == 0 {
		return
	}
	chipBg := p.CardBg
	if p.Dark {
		chipBg = ui.Hex("#1A1C22")
	}

	ui.Row(c.Key(keyPrefix+"-files")).
		Wrap().
		Gap(6).
		AlignItems(ui.Center).
		Children(func() {
			for idx, f := range files {
				f := f
				meta := classifyFileChip(f.Name, f.MediaType)
				accent := accentColorForFileChip(p, meta.AccentKind)
				targetPath := strings.TrimSpace(f.Path)
				if targetPath == "" && f.URL != "" {
					targetPath = resolveURLPathFromRawAPI(f.URL)
				}
				clickable := targetPath != "" || isSafeAttachmentURL(f.URL, f.MediaType)

				chip := ui.Row(c.Key(fmt.Sprintf("%s-chip-%d-%s", keyPrefix, idx, f.Name))).
					Height(28).
					Padding(0, 9).
					Gap(6).
					AlignItems(ui.Center).
					Radius(8).
					Background(chipBg).
					Border(1, p.Border).
					Tooltip(meta.Tooltip).
					Label(f.Name)
				if clickable {
					chip.Cursor(ui.CursorPointer)
					if chip.Hovered() {
						chip.Background(p.CardHover).Border(1, accent.Alpha(0.65))
					}
				}
				chip.Children(func() {
					svgIcon(c, meta.SVGIcon, 14, accent)
					ui.Text(c, f.Name).
						FontSize(12).
						FontWeight(550).
						TextColor(p.Ink).
						SingleLine().
						MaxWidth(260).
						Ellipsis("…")
					if f.Size > 0 {
						ui.Text(c, formatByteSize(f.Size)).
							Font("monospace").
							FontSize(10.5).
							TextColor(p.Subtle).
							SingleLine().
							Shrink(0)
					}
				})
				if clickable && chip.Clicked() {
					if targetPath != "" {
						v.openSidecarForPath(targetPath)
					} else if isSafeAttachmentURL(f.URL, f.MediaType) {
						resolved := f.URL
						if v.client != nil {
							resolved = v.client.ResolveURL(resolved)
						}
						go func(u string) {
							_ = mygo.Shell.OpenExternal(u)
						}(resolved)
					}
				}
			}
		})
}

// renderBubbleImageThumbnails renders clickable image thumbnails inside a user bubble
// (combining safe msg.Attachments images and extracted @image/[Image attached at:]/mentioned images).
func (v *View) renderBubbleImageThumbnails(c *ui.Context, p theme.Palette, snap viewSnapshot, msgID string, atts []api.Attachment, extracted []inlineImageRef) {
	type thumbItem struct {
		key      string
		name     string
		url      string
		fullPath string
		rawRef   *inlineImageRef
	}
	var items []thumbItem
	for i, a := range atts {
		if !a.IsImage() {
			continue
		}
		// Enforce Transcript.images.test.tsx URL safety!
		if !isSafeAttachmentURL(a.URL, a.MediaType) && strings.TrimSpace(a.SourcePath) == "" {
			continue
		}
		k := a.ID
		if k == "" {
			k = fmt.Sprintf("att-img-%s-%d", msgID, i)
		}
		items = append(items, thumbItem{
			key:      k,
			name:     a.Name,
			url:      a.URL,
			fullPath: a.SourcePath,
		})
	}
	for i := range extracted {
		ref := extracted[i]
		items = append(items, thumbItem{
			key:      ref.CacheKey,
			name:     ref.Filename,
			url:      ref.URL,
			fullPath: ref.FullPath,
			rawRef:   &ref,
		})
	}
	if len(items) == 0 {
		return
	}

	gallery := make([]state.LightboxImage, 0, len(items))
	for _, it := range items {
		resolved := it.url
		if v.client != nil && resolved != "" && !strings.HasPrefix(strings.ToLower(resolved), "data:") {
			resolved = v.client.ResolveURL(resolved)
		}
		gallery = append(gallery, state.LightboxImage{
			URL:     resolved,
			Name:    it.name,
			Caption: it.name,
			Bytes:   v.cachedBytesFor(it.key, it.url),
		})
	}

	ui.Row(c.Key("bubble-imgs-"+msgID)).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		for idx, it := range items {
			idx := idx
			it := it
			var bmp *ui.Bitmap
			var loading bool
			if it.rawRef != nil {
				bmp, loading, _ = v.getOrFetchInlineImageBitmap(*it.rawRef, snap)
			} else {
				bmp = v.getOrFetchBitmap(it.key, it.url, nil)
			}

			thumb := ui.Column(c.Key(fmt.Sprintf("bubble-img-%s-%d", msgID, idx))).
				Padding(3).
				Gap(3).
				Radius(9).
				Background(p.CardBg).
				Border(1, p.Border).
				Cursor(ui.CursorPointer).
				Tooltip("查看图片：" + it.name).
				Label("查看图片：" + it.name)
			if thumb.Hovered() {
				thumb.Border(1, p.Blue)
			}
			thumb.Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).Size(148, 100).Fit(ui.Contain).Radius(6)
				} else {
					ui.Column(c).
						Size(148, 80).
						Radius(6).
						Background(p.WellBg).
						Justify(ui.Center).
						AlignItems(ui.Center).
						Gap(4).
						Children(func() {
							if loading {
								theme.LiveSpinner(c, p, 16)
							} else {
								svgIcon(c, "image", 18, p.Muted)
							}
							if it.name != "" {
								ui.Text(c, it.name).FontSize(10.5).TextColor(p.Muted).SingleLine().Ellipsis("…").MaxWidth(132)
							}
						})
				}
			})
			if thumb.Clicked() {
				for gi := range gallery {
					if len(gallery[gi].Bytes) == 0 && gi < len(items) {
						gallery[gi].Bytes = v.cachedBytesFor(items[gi].key, items[gi].url)
					}
				}
				v.openLightbox(gallery, idx)
			}
		}
	})
}
