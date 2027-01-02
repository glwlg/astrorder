package chat

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
func (v *View) renderDateDivider(p theme.Palette, label string) {
	if label == "" {
		return
	}
	ui.Row().
		Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(12), s.Padding(4, 0, 8, 0)).
		Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(p.Border))
			ui.Text(label).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Subtle), s.SingleLine(true), s.NoShrink(true))
			ui.Box().Style(s.Grow(1), s.Height(1), s.Background(p.Border))
		})
}

// renderCompactionDivider mirrors frontend/src/features/chat/CompactionDivider.tsx 1:1.
func (v *View) renderCompactionDivider(p theme.Palette, msg api.Message) {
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

	ui.Column().Key("compaction-"+msg.ID).
		Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(6), s.Padding(4, 0)).
		Children(func() {
			ui.Row().Style(s.Width(s.Percent(100)), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Box().Style(s.Grow(1), s.Height(1), s.Background(p.Border))
				pillAttrs := []s.Attr{
					s.Height(26), s.Padding(0, 11), s.Gap(6), s.Align(s.Center),
					s.Radius(99), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.NoShrink(true),
				}
				if hasDetail {
					pillAttrs = append(pillAttrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)))
				}
				pill := ui.Row().Style(pillAttrs...)
				pill.Children(func() {
					if isLiveCompacting {
						theme.LiveSpinner(p, 12)
					} else {
						ui.Icon(foldDividerSVG).Style(s.Width(13), s.Height(13), s.TextColor(pillColor), s.NoShrink(true))
					}
					ui.Text(pillLabel).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(pillColor), s.SingleLine(true))
					if hasDetail {
						chev := "chevron-right"
						if detailOpen {
							chev = "chevron-down"
						}
						svgIcon(chev, 11.5, p.Subtle)
					}
				})
				if hasDetail {
					pill.OnClick(func() {
						v.expandedNotices[noticeKey] = !detailOpen
						v.streamRev.Bump()
					})
				}
				ui.Box().Style(s.Grow(1), s.Height(1), s.Background(p.Border))
			})

			if hasDetail {
				toggleBtn := ui.Row().
					Style(
						s.Padding(2, 8), s.Gap(4), s.Align(s.Center), s.Radius(6),
						s.Hover(s.Background(p.CardHover)),
						s.Cursor(s.CursorPointer),
					)
				toggleBtn.Children(func() {
					lbl := "查看压缩摘要与详情"
					if detailOpen {
						lbl = "收起压缩摘要"
					}
					ui.Text(lbl).Style(s.FontSize(11), s.TextColor(p.Subtle), s.SingleLine(true))
				})
				toggleBtn.OnClick(func() {
					v.expandedNotices[noticeKey] = !detailOpen
					v.streamRev.Bump()
				})

				if detailOpen {
					ui.Box().
						Style(s.Width(s.Percent(100)), s.Padding(10, 12), s.Radius(9), s.Background(p.CodeBg), s.BorderWidth(1), s.BorderColor(p.CodeBorder)).
						Children(func() {
							ui.Text(text).
								Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.5), s.TextColor(p.Muted)).
								Selectable()
						})
				}
			}
		})
}

// renderHandoffSummaryCard mirrors frontend/src/features/chat/HandoffSummaryCard.tsx 1:1.
// Supports lazy GetSessionHandoffContext hydration on expand, source session jump, and copy (CHAT-P1-20).
func (v *View) renderHandoffSummaryCard(p theme.Palette, msg api.Message) {
	raw := strings.TrimSpace(msg.EffectiveText())
	body := raw
	for _, prefix := range []string{"<!-- astrorder:handoff -->", "[HANDOFF SUMMARY]", "[SESSION HANDOFF]"} {
		if strings.HasPrefix(strings.ToUpper(body), strings.ToUpper(prefix)) {
			body = strings.TrimSpace(body[len(prefix):])
		}
	}

	snap := v.snapshotPtr()
	v.handoffMu.RLock()
	hc, hasHC := v.handoffBySession[snap.SessionKey]
	hcLoading := v.handoffLoading[snap.SessionKey]
	hcErr := v.handoffErr[snap.SessionKey]
	v.handoffMu.RUnlock()

	if body == "" && hasHC && hc.Available && strings.TrimSpace(hc.Summary) != "" {
		body = strings.TrimSpace(hc.Summary)
	}

	noticeKey := "handoff:" + msg.ID
	open := v.expandedNotices[noticeKey]
	sess := snap.Session

	ui.Column().Key("handoff-"+msg.ID).
		Style(s.Width(s.Percent(100)), s.Radius(11), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
		Children(func() {
			hdr := ui.Row().
				Style(
					s.Width(s.Percent(100)), s.Padding(9, 12), s.Gap(7), s.Align(s.Center),
					s.Hover(s.Background(p.CardHover)),
					s.Cursor(s.CursorPointer),
				)
			hdr.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(chev, 13, p.Muted)
				svgIcon("handoff", 14, p.Violet)
				ui.Text("交接摘要").Style(s.FontSize(12.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
				if hasHC && hc.SourceAgentKind != "" {
					ui.Text("来自 "+cleanAuthorKindLabel(hc.SourceAgentKind)).Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
				}
				ui.Box().Style(s.Padding(1, 7), s.Radius(99), s.Background(p.EmeraldSoft), s.NoShrink(true)).Children(func() {
					ui.Text("已注入上下文").Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(p.Emerald), s.SingleLine(true))
				})
				ui.Spacer()
				copyBtn := ui.Row().Style(
					s.Padding(2, 7), s.Gap(4), s.Radius(6), s.Align(s.Center),
					s.Hover(s.Background(p.WellBg)),
					s.Cursor(s.CursorPointer),
				)
				copyBtn.Children(func() {
					svgIcon("copy", 12, p.Muted)
					ui.Text("复制摘要").Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
				})
				copyBtn.OnClick(func() {
					writeClipboardText(body)
					v.store.PushToast("已复制交接摘要", state.ToastSuccess, 2*time.Second)
				})
			})
			hdr.OnClick(func() {
				nextOpen := !open
				v.expandedNotices[noticeKey] = nextOpen
				if nextOpen && snap.HasSession && v.client != nil && !hasHC {
					v.ensureSessionHandoffContextAsync(sess, false)
				}
				v.streamRev.Bump()
			})

			if open {
				ui.Column().
					Style(s.Width(s.Percent(100)), s.Padding(10, 14), s.Gap(8), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						if hasHC && hc.Mode != "" {
							ui.Text(handoffModeLabel(hc.Mode)).Style(s.FontSize(11), s.FontWeight(650), s.TextColor(p.Subtle))
						}
						if body != "" {
							markdown.View(body, &v.mdOpts)
						} else if hcLoading {
							ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
								theme.LiveSpinner(p, 12)
								ui.Text("正在拉取完整交接摘要…").Style(s.FontSize(12), s.TextColor(p.Muted))
							})
						} else if hcErr != "" {
							ui.Text("拉取交接摘要失败："+hcErr).Style(s.FontSize(12), s.TextColor(p.Red))
						}
					})
			}
		})
}

// renderSystemNoticeRow renders system / model-switch / native notices cleanly without ugly raw envelopes.
func (v *View) renderSystemNoticeRow(p theme.Palette, msg api.Message) {
	raw := strings.TrimSpace(msg.EffectiveText())
	if raw == "" {
		return
	}
	if isCompactionMessage(msg) {
		v.renderCompactionDivider(p, msg)
		return
	}
	if isModelChangeNotice(raw) {
		v.renderCollapsibleNoticePill(p, "model:"+msg.ID, "模型已切换", raw, "sliders", p.Muted)
		return
	}
	if isHandoffMessage(msg) {
		v.renderHandoffSummaryCard(p, msg)
		return
	}
	// General clean system notice bar
	ui.Row().Key("sys-"+msg.ID).
		Style(s.Width(s.Percent(100)), s.Justify(s.Center)).
		Children(func() {
			ui.Row().
				Style(s.MaxWidth(760), s.Padding(6, 12), s.Gap(7), s.Align(s.Center), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border)).
				Children(func() {
					svgIcon("info", 13.5, p.Muted)
					ui.Text(raw).Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(p.Muted), s.Shrink(1), s.MinWidth(0))
				})
		})
}

func (v *View) renderCollapsibleNoticePill(p theme.Palette, noticeKey, summary, detail, iconName string, accent s.Color) {
	open := v.expandedNotices[noticeKey]
	ui.Column().Key(noticeKey).
		Style(s.Width(s.Percent(100)), s.Align(s.Start), s.Gap(5)).
		Children(func() {
			btn := ui.Row().
				Style(
					s.Height(28), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.Radius(8),
					s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border),
					s.Hover(s.Background(p.CardHover)),
					s.Cursor(s.CursorPointer),
				)
			btn.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(chev, 12, p.Muted)
				if iconName != "" {
					svgIcon(iconName, 13, accent)
				}
				ui.Text(summary).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(p.Muted), s.SingleLine(true))
			})
			btn.OnClick(func() {
				v.expandedNotices[noticeKey] = !open
				v.streamRev.Bump()
			})
			if open && strings.TrimSpace(detail) != "" {
				ui.Box().
					Style(s.Width(s.Percent(100)), s.Padding(8, 12), s.Radius(8), s.Background(p.CodeBg), s.BorderWidth(1), s.BorderColor(p.CodeBorder)).
					Children(func() {
						ui.Text(detail).Style(s.Font("monospace"), s.FontSize(11.5), s.LineHeight(1.48), s.TextColor(p.Muted)).Selectable()
					})
			}
		})
}

// renderInterruptedNotice mirrors MessageBody.tsx lines 75-78 ("本轮已中断" + "查看原始记录").
func (v *View) renderInterruptedNotice(p theme.Palette, msg api.Message) {
	noticeKey := "interrupted:" + msg.ID
	open := v.expandedNotices[noticeKey]
	ui.Column().Key(noticeKey).Style(s.Width(s.Percent(100)), s.Align(s.Start), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Row().
				Style(s.Height(28), s.Padding(0, 10), s.Gap(6), s.Align(s.Center), s.Radius(8), s.Background(p.AmberSoft)).
				Children(func() {
					svgIcon("stop", 12.5, p.Amber)
					ui.Text("本轮已中断").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(p.Amber), s.SingleLine(true))
				})
			rawBtn := ui.Row().Style(
				s.Padding(3, 8), s.Gap(4), s.Radius(6), s.Align(s.Center),
				s.Hover(s.Background(p.CardHover)),
				s.Cursor(s.CursorPointer),
			)
			rawBtn.Children(func() {
				chev := "chevron-right"
				if open {
					chev = "chevron-down"
				}
				svgIcon(chev, 11.5, p.Subtle)
				ui.Text("查看原始记录").Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true))
			})
			rawBtn.OnClick(func() {
				v.expandedNotices[noticeKey] = !open
				v.streamRev.Bump()
			})
		})
		if open {
			ui.Box().Style(s.Padding(6, 10), s.Radius(7), s.Background(p.CodeBg), s.BorderWidth(1), s.BorderColor(p.CodeBorder)).Children(func() {
				ui.Text(strings.TrimSpace(msg.EffectiveText())).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.Muted)).Selectable()
			})
		}
	})
}

// renderCodeCommentsCard mirrors frontend/src/components/CodeCommentsBlock.tsx 1:1.
func (v *View) renderCodeCommentsCard(p theme.Palette, msgID string, comments []codeCommentItem) {
	if len(comments) == 0 {
		return
	}
	headerTitle := fmt.Sprintf("%d comments", len(comments))
	if len(comments) == 1 {
		headerTitle = "1 comment"
	}

	ui.Column().Key("code-comments-"+msgID).
		Style(s.Width(s.Percent(100)), s.Radius(10), s.Background(p.CardBg), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
		Children(func() {
			// Header bar
			ui.Row().
				Style(s.Width(s.Percent(100)), s.Padding(7, 11), s.Gap(7), s.Align(s.Center), s.Background(p.CardActive), s.BorderColor(p.Border), s.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					svgIcon("chat", 13.5, p.Muted)
					ui.Text(headerTitle).Style(s.FontSize(12), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true))
					ui.Spacer()
					copyBtn := ui.Row().Style(
						s.Padding(2, 7), s.Gap(4), s.Radius(6), s.Align(s.Center),
						s.Hover(s.Background(p.CardHover)),
						s.Cursor(s.CursorPointer),
					)
					copyBtn.Children(func() {
						svgIcon("copy", 12, p.Muted)
						ui.Text("复制").Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
					})
					copyBtn.OnClick(func() {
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
						writeClipboardText(sb.String())
						v.store.PushToast("已复制审查注释", state.ToastSuccess, 2*time.Second)
					})
				})

			// Comment rows
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(4, 6), s.Gap(2)).Children(func() {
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

					ui.Column().Key(rowKey).Style(s.Width(s.Percent(100))).Children(func() {
						row := ui.Row().
							Style(
								s.Width(s.Percent(100)), s.Padding(5, 6), s.Gap(8), s.Align(s.Center), s.Radius(6),
								s.Hover(s.Background(p.CardHover)),
								s.Cursor(s.CursorPointer),
							)
						row.Children(func() {
							ui.Box().Style(s.Padding(1, 5), s.Radius(4), s.Background(priBg), s.NoShrink(true)).Children(func() {
								ui.Text(priLabel).Style(s.Font("monospace"), s.FontSize(10.5), s.FontWeight(700), s.TextColor(priFg), s.SingleLine(true))
							})
							ui.Text(cleanTitle).
								Style(s.FontSize(12.5), s.FontWeight(550), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
							if displayFile != "" {
								fileLink := ui.Row().Style(s.Padding(1, 6), s.Radius(5), s.Background(p.WellBg), s.Cursor(s.CursorPointer), s.NoShrink(true))
								fileLink.Tooltip(cleanFile)
								fileLink.Children(func() {
									ui.Text(displayFile).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
								})
								if cleanFile != "" {
									fileLink.OnClick(func() {
										v.openSidecarForPathAtLine(cleanFile, cm.Start, cm.End)
									})
								}
							}
						})
						if strings.TrimSpace(cm.Body) != "" {
							row.OnClick(func() {
								v.expandedCodeComments[rowKey] = !open
								v.streamRev.Bump()
							})
						}
						if open && strings.TrimSpace(cm.Body) != "" {
							ui.Box().
								Style(s.Width(s.Percent(100)), s.Padding(6, 10, 8, 36)).
								Children(func() {
									ui.Text(cm.Body).Style(s.FontSize(12), s.LineHeight(1.5), s.TextColor(p.Muted)).Selectable()
								})
						}
					})
				}
			})
		})
}

// renderNoosphereSyncReceipt mirrors frontend/src/features/chat/NoosphereSyncReceipt.tsx 1:1.
func (v *View) renderNoosphereSyncReceipt(p theme.Palette, msgID string, receipt *noosphereSyncReceipt) {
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

	ui.Column().Key(noticeKey).
		Style(s.Width(s.Percent(100)), s.Radius(9), s.Background(p.CardActive), s.BorderWidth(1), s.BorderColor(p.Border), s.Overflow(s.Clip)).
		Children(func() {
			ui.Row().
				Style(s.Width(s.Percent(100)), s.Padding(6, 10), s.Gap(7), s.Align(s.Center)).
				Children(func() {
					svgIcon("noosphere", 14, p.Violet)
					ui.Text("已同步识海").Style(s.FontSize(11.5), s.FontWeight(650), s.TextColor(p.Ink), s.SingleLine(true), s.NoShrink(true))
					ui.Text(strings.Join(badges, " · ")).
						Style(s.FontSize(11.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					if hasDetails {
						detBtn := ui.Row().
							Style(
								s.Height(22), s.Padding(0, 7), s.Gap(3), s.Align(s.Center), s.Radius(6),
								s.Hover(s.Background(p.CardHover)),
								s.Cursor(s.CursorPointer), s.NoShrink(true),
							)
						detBtn.Children(func() {
							chev := "chevron-right"
							lbl := "明细"
							if expanded {
								chev = "chevron-down"
								lbl = "收起"
							}
							svgIcon(chev, 11, p.Muted)
							ui.Text(lbl).Style(s.FontSize(11), s.TextColor(p.Muted), s.SingleLine(true))
						})
						detBtn.OnClick(func() {
							v.expandedNotices[noticeKey] = !expanded
							v.streamRev.Bump()
						})
					}
					openNooBtn := ui.Row().
						Key("noo-receipt-open-"+msgID).
						Style(
							s.Height(22), s.Padding(0, 7), s.Gap(3), s.Align(s.Center), s.Radius(6),
							s.Hover(s.Background(p.VioletSoft)),
							s.Cursor(s.CursorPointer), s.NoShrink(true),
						).
						Tooltip("打开识海查看同步详情").
						Label("前往识海")
					openNooBtn.Children(func() {
						ui.Text("前往识海").Style(s.FontSize(11), s.FontWeight(600), s.TextColor(p.Violet), s.SingleLine(true))
						svgIcon("external-link", 10.5, p.Violet)
					})
					openNooBtn.OnClick(func() {
						v.navigateToNoosphere(receipt.PrimaryRealmID, state.NoosphereTabCodex)
					})
				})

			if expanded && hasDetails {
				ui.Column().
					Style(s.Width(s.Percent(100)), s.Padding(8, 10), s.Gap(6), s.BorderColor(p.Border), s.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						if len(receipt.EntityRefs) > 0 {
							ui.Row().Style(s.Width(s.Percent(100)), s.Wrap(true), s.Gap(5)).Children(func() {
								limit := len(receipt.EntityRefs)
								if limit > 14 {
									limit = 14
								}
								for idx, ref := range receipt.EntityRefs[:limit] {
									ref := ref
									chip := ui.Row().
										Key(fmt.Sprintf("noo-ent-%s-%d", msgID, idx)).
										Style(
											s.Padding(2, 8), s.Gap(4), s.Align(s.Center), s.Radius(99),
											s.Background(p.VioletSoft), s.BorderWidth(1), s.BorderColor(p.Violet.Alpha(0.25)),
											s.Hover(s.BorderColor(p.Violet)),
											s.Cursor(s.CursorPointer),
										).
										Tooltip("在识海星图查看实体：" + ref.Label).
										Label(ref.Label)
									chip.Children(func() {
										ui.Text(ref.Label).Style(s.FontSize(11), s.FontWeight(550), s.TextColor(p.Violet), s.SingleLine(true))
									})
									chip.OnClick(func() {
										realm := ref.RealmID
										if realm == "" {
											realm = receipt.PrimaryRealmID
										}
										v.navigateToNoosphere(realm, state.NoosphereTabConstellation)
									})
								}
								if len(receipt.EntityRefs) > limit {
									ui.Textf("+%d 更多", len(receipt.EntityRefs)-limit).Style(s.FontSize(11), s.TextColor(p.Subtle), s.SingleLine(true))
								}
							})
						}
						if len(receipt.Notes) > 0 {
							ui.Column().Style(s.Width(s.Percent(100)), s.Gap(3)).Children(func() {
								for _, note := range receipt.Notes {
									ui.Text("• "+note).Style(s.FontSize(11.5), s.TextColor(p.Muted))
								}
							})
						}
					})
			}
		})
}

// (renderAsyncQuestionCard is implemented in user_input_card.go with 1:1 AsyncUserInputCard.tsx parity.)

// renderFileAttachmentChips renders inside-bubble (or beneath-message) clickable file chips
// with type-specific icons, semantic accent tints, tooltips ("在右侧打开视频审片台：..."),
// and Sidecar preview routing.
func (v *View) renderFileAttachmentChips(p theme.Palette, keyPrefix string, files []extractedFileRef) {
	if len(files) == 0 {
		return
	}
	chipBg := p.CardBg
	if p.Dark {
		chipBg = s.Hex("#1A1C22")
	}

	ui.Row().Key(keyPrefix+"-files").
		Style(s.Wrap(true), s.Gap(6), s.Align(s.Center)).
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

				chipAttrs := []s.Attr{
					s.Height(28), s.Padding(0, 9), s.Gap(6), s.Align(s.Center),
					s.Radius(8), s.Background(chipBg), s.BorderWidth(1), s.BorderColor(p.Border),
				}
				if clickable {
					chipAttrs = append(chipAttrs,
						s.Cursor(s.CursorPointer),
						s.Hover(s.Background(p.CardHover), s.BorderColor(accent.Alpha(0.65))),
					)
				}
				chip := ui.Row().Key(fmt.Sprintf("%s-chip-%d-%s", keyPrefix, idx, f.Name)).
					Style(chipAttrs...).
					Tooltip(meta.Tooltip).
					Label(f.Name)
				chip.Children(func() {
					svgIcon(meta.SVGIcon, 14, accent)
					ui.Text(f.Name).
						Style(s.FontSize(12), s.FontWeight(550), s.TextColor(p.Ink), s.SingleLine(true), s.MaxWidth(260), s.Ellipsis("…"))
					if f.Size > 0 {
						ui.Text(formatByteSize(f.Size)).
							Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.Subtle), s.SingleLine(true), s.NoShrink(true))
					}
				})
				if clickable {
					chip.OnClick(func() {
						if targetPath != "" {
							v.openSidecarForPath(targetPath)
						} else if meta.SidecarTab == state.SidecarPreview && strings.HasPrefix(strings.TrimSpace(f.URL), "/api/v1/attachments/") {
							target := strings.TrimSpace(f.URL)
							if f.Name != "" && !strings.Contains(target, "name=") {
								sep := "?"
								if strings.Contains(target, "?") {
									sep = "&"
								}
								target += sep + "name=" + url.QueryEscape(f.Name)
							}
							v.openSidecarForPath(target)
						} else if isSafeAttachmentURL(f.URL, f.MediaType) {
							resolved := f.URL
							if v.client != nil {
								resolved = v.client.ResolveURL(resolved)
							}
							v.openExternalURLWithFeedback(resolved)
						}
					})
				}
			}
		})
}

// renderBubbleImageThumbnails renders clickable image thumbnails inside a user bubble
// (combining safe msg.Attachments images and extracted @image/[Image attached at:]/mentioned images).
func (v *View) renderBubbleImageThumbnails(p theme.Palette, snap viewSnapshot, msgID string, atts []api.Attachment, extracted []inlineImageRef) {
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

	ui.Row().Key("bubble-imgs-"+msgID).Style(s.Wrap(true), s.Gap(8), s.Align(s.Center)).Children(func() {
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

			thumb := ui.Column().Key(fmt.Sprintf("bubble-img-%s-%d", msgID, idx)).
				Style(
					s.Padding(3), s.Gap(3), s.Radius(9), s.Background(p.CardBg),
					s.BorderWidth(1), s.BorderColor(p.Border),
					s.Hover(s.BorderColor(p.Blue)),
					s.Cursor(s.CursorPointer),
				).
				Tooltip("查看图片：" + it.name).
				Label("查看图片：" + it.name)
			thumb.Children(func() {
				if bmp != nil {
					ui.Image(bmp).Fit(ui.Contain).Style(s.Width(148), s.Height(100), s.Radius(6))
				} else {
					ui.Column().
						Style(s.Width(148), s.Height(80), s.Radius(6), s.Background(p.WellBg), s.Justify(s.Center), s.Align(s.Center), s.Gap(4)).
						Children(func() {
							if loading {
								theme.LiveSpinner(p, 16)
							} else {
								svgIcon("image", 18, p.Muted)
							}
							if it.name != "" {
								ui.Text(it.name).Style(s.FontSize(10.5), s.TextColor(p.Muted), s.SingleLine(true), s.Ellipsis("…"), s.MaxWidth(132))
							}
						})
				}
			})
			thumb.OnClick(func() {
				lbGallery := append([]state.LightboxImage(nil), gallery...)
				for gi := range lbGallery {
					if len(lbGallery[gi].Bytes) == 0 && gi < len(items) {
						lbGallery[gi].Bytes = v.cachedBytesFor(items[gi].key, items[gi].url)
					}
				}
				v.openLightbox(lbGallery, idx)
			})
		}
	})
}
