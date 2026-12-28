package noosphere

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderSelfTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	if p.selfSection == "" || p.selfSection == "all" {
		p.selfSection = "flow"
	}

	unreadCount := p.countUnreadSelf(snap)
	paused := snap.selfState.Paused || snap.selfFlow.Paused
	running := snap.selfFlow.Running
	if !running && snap.selfState.Activity != nil {
		if r, ok := snap.selfState.Activity["running"].(bool); ok {
			running = r
		}
	}

	braunEditorialScroll(c, pal, "self-scroll", 1160, func() {
		// 1. Digital Twin Editorial Spotlight Hero (matching Mindstream.tsx + SelfChamber.tsx)
		p.renderTwinSpotlightHero(c, pal, snap, paused, running, unreadCount, svc)

		// 2. Sub-navigation bar: 心流与来信 / 自我收件箱 / 梦境与游历 / 战前简报 / 自我认识
		ui.Row(c.Key("self-subnav-row")).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			braunSegmentedTabs(c, pal, "self-sec", []segTabItem{
				{ID: "flow", Label: "心流与来信"},
				{ID: "inbox", Label: "自我收件箱", Count: unreadCount, Tone: "amber"},
				{ID: "life", Label: "梦境与游历", Count: len(snap.selfFlow.Dreams) + len(snap.dreamRuns) + len(snap.selfFlow.Postcards)},
				{ID: "briefings", Label: "战前简报", Count: len(snap.briefings)},
				{ID: "self", Label: "自我认识"},
			}, p.selfSection, func(next string) {
				p.selfSection = next
			})

			ui.Box(c).Grow(1)

			if braunBtn(c, pal, "self-refresh-flow", "refresh", "刷新心流", toneNeutral, 28).Clicked() {
				p.loadSelfChamber(snap.activeRealmID, svc)
			}
		})

		// 3. Active Section Body
		switch p.selfSection {
		case "inbox":
			p.renderSelfInboxCard(c, pal, snap, false, svc)
		case "life":
			p.renderTwinDreamTravelSection(c, pal, snap, svc)
		case "briefings":
			p.renderSelfBriefingsSection(c, pal, snap, svc)
		case "self":
			p.renderSelfReflectionSection(c, pal, snap, paused, svc)
		default:
			// Default "心流与来信": 2-col layout showing Mindstream + Battle Briefings on left, Self Inbox + Sleep/Dream summary on right
			ui.Row(c.Key("self-flow-grid")).
				FillWidth().
				Gap(14).
				AlignItems(ui.Start).
				Children(func() {
					ui.Column(c).Grow(54).Basis(0).MinWidth(360).Gap(14).Children(func() {
						p.renderMindstreamCard(c, pal, snap, svc)
						p.renderSelfBriefingsCompactCard(c, pal, snap, svc)
					})
					ui.Column(c).Grow(46).Basis(0).MinWidth(320).Gap(14).Children(func() {
						p.renderSelfInboxCard(c, pal, snap, true, svc)
						p.renderTwinLifeDigestCard(c, pal, snap, svc)
					})
				})
		}
	})
}

func (p *Page) renderTwinSpotlightHero(c *ui.Context, pal theme.Palette, snap pageSnapshot, paused, running bool, unreadCount int, svc ui.Services) {
	statusLabel := "数字分身在线"
	statusDot := pal.Emerald
	statusBg := pal.EmeraldSoft
	if paused {
		statusLabel = "已暂停自主思考"
		statusDot = pal.Muted
		statusBg = pal.WellBg
	} else if running {
		statusLabel = "正在自主思考…"
		statusDot = pal.Orange
		statusBg = pal.OrangeSoft
	}

	headline := strings.TrimSpace(snap.selfFlow.Headline)
	if headline == "" && snap.selfState.Reflection != nil {
		headline = truncateRunes(strings.TrimSpace(snap.selfState.Reflection.Understanding), 46)
	}
	if headline == "" {
		headline = "安静关注你的承诺、灵感与长期主线"
	}

	leadQuote := strings.TrimSpace(snap.selfFlow.LeadThought)
	if leadQuote == "" && snap.selfState.Reflection != nil {
		leadQuote = strings.TrimSpace(snap.selfState.Reflection.Question)
	}
	if leadQuote == "" && snap.selfState.Reflection != nil {
		leadQuote = strings.TrimSpace(snap.selfState.Reflection.Understanding)
	}
	if leadQuote == "" {
		leadQuote = "数字分身在后台持续整理会议、承诺与跨领域脉络；有值得聊的想法时，会主动发来一封简短来信。"
	}

	activeTopics := len(snap.selfFlow.Topics)
	dreamTotal := len(snap.selfFlow.Dreams) + len(snap.dreamRuns)
	travelTotal := len(snap.selfFlow.Postcards)

	braunCard(c, pal, "self-spotlight-hero", func() {
		ui.Row(c).FillWidth().Gap(18).AlignItems(ui.Center).Children(func() {
			// Left: Eyebrow + Status badge + Headline + Lead quote + Action triggers
			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "数字分身 · 统一视角").Font("monospace").FontSize(10.5).FontWeight(700).TextColor(nooGold(pal)).SingleLine()
					ui.Row(c).
						Padding(2, 9).
						Radius(99).
						Background(statusBg).
						AlignItems(ui.Center).
						Gap(5).
						Children(func() {
							theme.StatusDot(c, statusDot, 6)
							ui.Text(c, statusLabel).FontSize(11).FontWeight(620).TextColor(statusDot).SingleLine()
						})
					if snap.selfState.Model != "" {
						braunMonoBadge(c, snap.selfState.Model, pal.Subtle, pal.WellBg)
					}
					if snap.selfState.Generation > 0 {
						braunMonoBadge(c, fmt.Sprintf("Gen %d · Rev %d", snap.selfState.Generation, snap.selfState.Revision), pal.Subtle, pal.WellBg)
					}
				})

				ui.Text(c, headline).FontSize(18).FontWeight(720).TextColor(pal.Ink).LineHeight(1.3)
				ui.Text(c, leadQuote).FontSize(12.5).TextColor(pal.Muted).LineHeight(1.5)

				// Digital twin sleep / dream / travel / pause triggers
				ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Wrap().Children(func() {
					sleepLbl := "小睡整理"
					if snap.busyAction == "sleep" {
						sleepLbl = "整理中…"
					}
					if braunBtn(c, pal, "self-trigger-sleep", "moon", sleepLbl, toneNeutral, 28).Clicked() && snap.busyAction == "" {
						p.triggerSelfAction(snap, "sleep_now", nil, "已触发分身小睡整理", svc)
					}

					dreamLbl := "立即做个梦"
					if snap.busyAction == "dream" {
						dreamLbl = "梦境整理中…"
					}
					if braunBtn(c, pal, "self-trigger-dream", "sparkles", dreamLbl, tonePrimary, 28).Clicked() && snap.busyAction == "" {
						p.runDream(snap.activeRealmID, svc)
					}

					if braunBtn(c, pal, "self-trigger-travel", "compass", "出门放风", toneNeutral, 28).Clicked() && snap.busyAction == "" {
						p.triggerSelfAction(snap, "travel_now", map[string]any{"immediate": true}, "分身已启程放风，稍后寄回明信片", svc)
					}

					pauseLabel := "暂停思考"
					pauseAction := "pause"
					pauseIcon := "shield-off"
					if paused {
						pauseLabel = "唤醒分身"
						pauseAction = "resume"
						pauseIcon = "bolt"
					}
					if braunBtn(c, pal, "self-toggle-pause", pauseIcon, pauseLabel, toneNeutral, 28).Clicked() {
						p.triggerSelfAction(snap, pauseAction, nil, "已更新分身运行状态", svc)
					}
				})
			})

			// Right: Gold Twin Sigil + 4 compact telemetry counters
			ui.Column(c).Width(210).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
				braunTwinSigil(c, pal, 74)
				ui.Row(c).FillWidth().Gap(6).Children(func() {
					renderTwinStat := func(label string, val int, accent ui.Color) {
						ui.Column(c).
							Grow(1).
							Basis(0).
							Padding(6, 4).
							Radius(8).
							Background(pal.WellBg).
							Border(1, pal.Border).
							AlignItems(ui.Center).
							Gap(1).
							Children(func() {
								ui.Text(c, fmt.Sprintf("%d", val)).Font("monospace").FontSize(14).FontWeight(700).TextColor(accent).SingleLine()
								ui.Text(c, label).FontSize(10).TextColor(pal.Muted).SingleLine()
							})
					}
					unreadCol := pal.Ink
					if unreadCount > 0 {
						unreadCol = nooGold(pal)
					}
					renderTwinStat("未读", unreadCount, unreadCol)
					renderTwinStat("惦记", activeTopics, pal.Ink)
					renderTwinStat("梦境", dreamTotal, pal.Ink)
					renderTwinStat("游历", travelTotal, pal.Ink)
				})
			})
		})
	})
}

func (p *Page) renderMindstreamCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	topics := snap.selfFlow.Topics
	archived := snap.selfFlow.Archived

	braunCard(c, pal, "self-mindstream-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "心流与惦记").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if len(topics) > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 项活跃", len(topics)), nooGold(pal), nooGoldSoft(pal))
					}
				})
				ui.Text(c, "告诉分身你想持续留心的事，它会结合日常进展自主跟进").FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})
		})

		// "帮我惦记" quick capture bar (matching Mindstream.tsx)
		ui.Row(c.Key("self-remember-bar")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunInput(c, pal, "self-remember-input", &p.flowTopicBuf, "帮我惦记一件事（如：下周三前确认供应商合同报价）…")
			})
			if braunBtn(c, pal, "self-remember-submit", "plus", "帮我惦记", tonePrimary, 30).Clicked() && strings.TrimSpace(p.flowTopicBuf) != "" {
				topic := strings.TrimSpace(p.flowTopicBuf)
				p.triggerSelfAction(snap, "remember", map[string]any{
					"topic":    topic,
					"hours":    72,
					"realm_id": snap.activeRealmID,
				}, "分身已记在心上："+truncateRunes(topic, 18), svc)
			}
		})

		if len(topics) == 0 {
			// Fallback display if backend hasn't populated mindstream topics yet: show reflection & facts cleanly
			if snap.selfState.Reflection != nil && strings.TrimSpace(snap.selfState.Reflection.Understanding) != "" {
				braunAccentCard(c, pal, "self-stream-reflection-fallback", nooGold(pal), func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						braunTag(c, "最近在想", nooGold(pal), nooGoldSoft(pal))
						if snap.selfState.Model != "" {
							braunMonoBadge(c, snap.selfState.Model, pal.Subtle, pal.WellBg)
						}
					})
					ui.Text(c, snap.selfState.Reflection.Understanding).FontSize(12.5).TextColor(pal.Ink).LineHeight(1.5)
					if snap.selfState.Reflection.Question != "" {
						ui.Text(c, "想和你聊聊："+snap.selfState.Reflection.Question).FontSize(12).FontWeight(600).TextColor(nooGold(pal)).LineHeight(1.45)
					}
				})
			} else {
				ui.Box(c).
					FillWidth().
					Padding(18, 12).
					Radius(10).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Center().
					Children(func() {
						ui.Text(c, "心流此刻安静无波。在上方输入一件想让分身留心的事即可开启连续跟进。").FontSize(12).TextColor(pal.Subtle)
					})
			}
		} else {
			ui.Column(c).FillWidth().Gap(9).Children(func() {
				for _, tp := range topics {
					tp := tp
					groupLbl := "最近在想"
					acc := pal.Blue
					tagFg, tagBg := pal.Blue, pal.BlueSoft
					if tp.NeedsReply || tp.UnreadCount > 0 {
						groupLbl = "想和你聊聊"
						acc = nooGold(pal)
						tagFg, tagBg = nooGold(pal), nooGoldSoft(pal)
					} else if tp.Status == "exploring" || tp.Origin == "study" {
						groupLbl = "正在探索"
						acc = pal.Violet
						tagFg, tagBg = pal.Violet, pal.VioletSoft
					}

					braunAccentCard(c, pal, "flow-topic-"+tp.ID, acc, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							braunTag(c, groupLbl, tagFg, tagBg)
							ui.Text(c, tp.Title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
							if tp.RealmName != "" {
								braunTag(c, tp.RealmName, pal.Muted, pal.WellBg)
							}
						})
						if tp.Thought != "" {
							ui.Text(c, tp.Thought).FontSize(12).TextColor(pal.Muted).LineHeight(1.45)
						}
						if tp.Draft != "" {
							ui.Box(c).
								FillWidth().
								Padding(7, 10).
								Radius(7).
								Background(pal.CardBg).
								Border(1, pal.Border).
								Children(func() {
									ui.Text(c, "草稿建议："+tp.Draft).FontSize(11.5).TextColor(pal.Ink).LineHeight(1.4)
								})
						}
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							if braunBtn(c, pal, "topic-revisit-"+tp.ID, "sparkles", "继续想想", toneNeutral, 25).Clicked() {
								p.triggerFlowAction(snap, "revisit", tp.ID, "已提醒分身继续关注", svc)
							}
							if braunBtn(c, pal, "topic-snooze-"+tp.ID, "clock", "缓一缓", toneGhost, 25).Clicked() {
								p.triggerFlowAction(snap, "snooze", tp.ID, "已暂缓 24 小时", svc)
							}
							if braunBtn(c, pal, "topic-release-"+tp.ID, "check", "已经放下", toneGhost, 25).Clicked() {
								p.triggerFlowAction(snap, "release", tp.ID, "已归档到「已经放下」", svc)
							}
						})
					})
				}
			})
		}

		if len(archived) > 0 {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(4, 0, 0, 0).Children(func() {
				ui.Text(c, fmt.Sprintf("已经放下 (%d)", len(archived))).FontSize(11.5).FontWeight(600).TextColor(pal.Subtle)
			})
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for i, ar := range archived {
					if i >= 4 {
						break
					}
					braunTag(c, ar.Title, pal.Subtle, pal.WellBg)
				}
			})
		}
	})
}

func (p *Page) renderSelfInboxCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, compact bool, svc ui.Services) {
	unread := 0
	for _, m := range snap.selfMessages {
		if m.ReadAt == 0 {
			unread++
		}
	}

	braunCard(c, pal, "self-inbox-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "自我收件箱").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if unread > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 未读", unread), nooGold(pal), nooGoldSoft(pal))
					}
				})
				ui.Text(c, "数字分身主动写给你的来信、提醒与追问").FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})

			if unread > 0 {
				if braunBtn(c, pal, "self-mark-all-read", "check", "全部已读", toneNeutral, 26).Clicked() {
					p.markAllSelfRead(snap.activeRealmID, svc)
				}
			}
		})

		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			if braunFilterPillCount(c, pal, "self-msg-all", "全部来信", p.selfMsgFilter != "unread", len(snap.selfMessages)).Clicked() {
				p.selfMsgFilter = "all"
			}
			if braunFilterPillCount(c, pal, "self-msg-unread", "仅看未读", p.selfMsgFilter == "unread", unread).Clicked() {
				p.selfMsgFilter = "unread"
			}
			ui.Box(c).Grow(1)
			if compact && len(snap.selfMessages) > 4 {
				if braunBtn(c, pal, "self-inbox-open-all", "arrow-right", "查看全部", toneGhost, 24).Clicked() {
					p.selfSection = "inbox"
				}
			}
		})

		filtered := make([]api.NoosphereSelfMessage, 0, len(snap.selfMessages))
		for _, m := range snap.selfMessages {
			if p.selfMsgFilter == "unread" && m.ReadAt > 0 {
				continue
			}
			filtered = append(filtered, m)
		}

		if len(filtered) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(18, 12).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					msg := "暂无来信，数字分身有新想法时会发来简短消息。"
					if p.selfMsgFilter == "unread" {
						msg = "所有分身来信均已阅读。"
					}
					ui.Text(c, msg).FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		limit := len(filtered)
		if compact && limit > 4 {
			limit = 4
		}

		ui.Column(c).FillWidth().Gap(9).Children(func() {
			for i := 0; i < limit; i++ {
				m := filtered[i]
				isUnread := m.ReadAt == 0
				isReplying := p.selfReplyTargetID == m.ID
				acc := pal.Border
				if isUnread {
					acc = nooGold(pal)
				} else if m.Role == "owner" {
					acc = pal.Blue
				}

				braunAccentCard(c, pal, "self-msg-"+m.ID, acc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						roleLbl := "分身来信"
						rFg, rBg := nooGold(pal), nooGoldSoft(pal)
						if m.Role == "owner" {
							roleLbl = "我的回复"
							rFg, rBg = pal.Blue, pal.BlueSoft
						}
						braunTag(c, roleLbl, rFg, rBg)
						title := strings.TrimSpace(m.Title)
						if title == "" {
							title = "随想来信"
						}
						ui.Text(c, title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if isUnread {
							braunMonoBadge(c, "未读", pal.Orange, pal.OrangeSoft)
						}
						if m.CreatedAt > 0 {
							ui.Text(c, formatUnixTime(m.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
						}
					})

					if m.Body != "" {
						ui.Text(c, m.Body).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.48)
					}

					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if isUnread {
							if braunBtn(c, pal, "self-read-"+m.ID, "check", "标为已读", toneNeutral, 25).Clicked() {
								p.markSelfMessageRead(m.ID, svc)
							}
						}
						repLbl := "回复分身"
						if isReplying {
							repLbl = "收起回复"
						}
						if braunBtn(c, pal, "self-rep-toggle-"+m.ID, "paper-plane", repLbl, toneGhost, 25).Clicked() {
							if isReplying {
								p.selfReplyTargetID = ""
							} else {
								p.selfReplyTargetID = m.ID
								p.selfReplyText = ""
							}
						}
					})

					if isReplying {
						ui.Column(c).FillWidth().Gap(6).Padding(6, 0, 0, 0).Children(func() {
							braunTextArea(c, pal, "self-rep-input-"+m.ID, &p.selfReplyText, "写下你想对分身说的话，它会据此校准下一次判断…", 54)
							ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
								if braunBtn(c, pal, "self-rep-cancel-"+m.ID, "", "取消", toneNeutral, 26).Clicked() {
									p.selfReplyTargetID = ""
								}
								if braunBtn(c, pal, "self-rep-send-"+m.ID, "send", "发送回复", tonePrimary, 26).Clicked() && strings.TrimSpace(p.selfReplyText) != "" {
									p.replySelfMessage(m.ID, m.ID, strings.TrimSpace(p.selfReplyText), snap.activeRealmID, svc)
								}
							})
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderTwinLifeDigestCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "self-life-digest-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "小睡 · 梦境 · 游历摘要").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "夜间记忆整合、潜在关联梦境与慢游明信片").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
			if braunBtn(c, pal, "self-life-more", "arrow-right", "全部记录", toneGhost, 25).Clicked() {
				p.selfSection = "life"
			}
		})

		// Latest Dream / Consolidation Run
		if len(snap.selfFlow.Dreams) > 0 {
			dr := snap.selfFlow.Dreams[0]
			braunAccentCard(c, pal, "self-digest-dream", pal.Violet, func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					braunTag(c, "最近梦境", pal.Violet, pal.VioletSoft)
					ui.Text(c, dr.Title).FontSize(12.5).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
				})
				body := dr.Insight
				if body == "" {
					body = dr.Summary
				}
				if body == "" {
					body = dr.Narrative
				}
				if body != "" {
					ui.Text(c, body).FontSize(12).TextColor(pal.Muted).LineHeight(1.42)
				}
			})
		} else if len(snap.dreamRuns) > 0 {
			dr := snap.dreamRuns[0]
			braunAccentCard(c, pal, "self-digest-dreamrun", pal.Violet, func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					braunTag(c, "梦境整理", pal.Violet, pal.VioletSoft)
					ui.Text(c, fmt.Sprintf("扫描 %d 会话 · 新增 %d 提案 · %d 关联", dr.ScannedSessions, dr.CreatedProposals, dr.LatentRelationsFound)).FontSize(12).FontWeight(600).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
				})
				for i, h := range dr.Highlights {
					if i >= 2 {
						break
					}
					ui.Text(c, "• "+h).FontSize(11.5).TextColor(pal.Muted).LineHeight(1.4)
				}
			})
		}

		// Latest Postcard
		if len(snap.selfFlow.Postcards) > 0 {
			pc := snap.selfFlow.Postcards[0]
			braunAccentCard(c, pal, "self-digest-postcard", pal.Emerald, func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					braunTag(c, "游历明信片", pal.Emerald, pal.EmeraldSoft)
					ui.Text(c, pc.Destination).FontSize(12.5).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine()
				})
				txt := pc.Greeting
				if txt == "" {
					txt = pc.Reflection
				}
				if txt != "" {
					ui.Text(c, txt).FontSize(12).TextColor(pal.Muted).LineHeight(1.42)
				}
			})
		}

		if len(snap.selfFlow.Dreams) == 0 && len(snap.dreamRuns) == 0 && len(snap.selfFlow.Postcards) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(14, 12).
				Radius(9).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					ui.Text(c, "暂无近期梦境或游历记录，点击上方「立即做个梦」或「出门放风」唤醒。").FontSize(12).TextColor(pal.Subtle)
				})
		}
	})
}

func (p *Page) renderSelfBriefingsCompactCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "self-briefings-compact", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "战前简报").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "分身汇总的晨报、晚报与会前要领").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
			if braunBtn(c, pal, "self-br-open-all", "arrow-right", "全部简报", toneGhost, 25).Clicked() {
				p.selfSection = "briefings"
			}
		})
		if len(snap.briefings) == 0 {
			ui.Box(c).FillWidth().Padding(12, 10).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "暂无战前简报，可在「战前简报」页一键生成。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, br := range snap.briefings {
				if i >= 2 {
					break
				}
				braunSubCard(c, pal, "self-br-item-"+br.ID, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						braunTag(c, briefingKindLabel(br.Kind), nooGold(pal), nooGoldSoft(pal))
						ui.Text(c, br.Title).FontSize(12.5).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if br.GeneratedAt != "" {
							ui.Text(c, formatCompactTime(br.GeneratedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
						}
					})
					if br.Summary != "" {
						ui.Text(c, br.Summary).FontSize(12).TextColor(pal.Muted).LineHeight(1.42)
					}
				})
			}
		})
	})
}

func (p *Page) renderTwinDreamTravelSection(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	ui.Row(c.Key("self-life-grid")).FillWidth().Gap(14).AlignItems(ui.Start).Children(func() {
		// Left: Dreams & Nightly Consolidation
		ui.Column(c).Grow(52).Basis(0).MinWidth(340).Gap(14).Children(func() {
			braunCard(c, pal, "self-dreams-card", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "梦境与记忆整理").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						ui.Text(c, "梳理近期会议、冲突原则与潜在人物关联").FontSize(11.5).TextColor(pal.Muted)
					})
					if braunBtn(c, pal, "life-dream-run", "sparkles", "立即做个梦", tonePrimary, 28).Clicked() && snap.busyAction == "" {
						p.runDream(snap.activeRealmID, svc)
					}
				})

				if len(snap.selfFlow.Dreams) == 0 && len(snap.dreamRuns) == 0 {
					ui.Box(c).FillWidth().Padding(18, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
						ui.Text(c, "还没有生成过梦境记录。").FontSize(12).TextColor(pal.Subtle)
					})
				}
				for _, dr := range snap.selfFlow.Dreams {
					dr := dr
					braunAccentCard(c, pal, "dream-card-"+dr.ID, pal.Violet, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							braunTag(c, "分身梦境", pal.Violet, pal.VioletSoft)
							ui.Text(c, dr.Title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						})
						if dr.Narrative != "" {
							ui.Text(c, dr.Narrative).FontSize(12).TextColor(pal.Ink).LineHeight(1.48)
						}
						if dr.Insight != "" {
							ui.Text(c, "梦中洞见："+dr.Insight).FontSize(12).FontWeight(600).TextColor(pal.Violet).LineHeight(1.42)
						}
					})
				}
				for _, run := range snap.dreamRuns {
					run := run
					braunSubCard(c, pal, "dream-run-"+run.ID, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							braunTag(c, "夜间整理", pal.Violet, pal.VioletSoft)
							ui.Text(c, fmt.Sprintf("扫描 %d 会话 / %d 会议 · 新提案 %d · 潜关联 %d", run.ScannedSessions, run.ScannedMeetings, run.CreatedProposals, run.LatentRelationsFound)).FontSize(12).FontWeight(620).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
							if run.RanAt != "" {
								ui.Text(c, formatCompactTime(run.RanAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
							}
						})
						for _, h := range run.Highlights {
							ui.Text(c, "• "+h).FontSize(11.8).TextColor(pal.Muted).LineHeight(1.42)
						}
					})
				}
			})
		})

		// Right: Travel Postcards
		ui.Column(c).Grow(48).Basis(0).MinWidth(320).Gap(14).Children(func() {
			braunCard(c, pal, "self-travel-card", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "慢游与明信片").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						ui.Text(c, "给分身选一个想去的城市或书房，带回一则跨界随想").FontSize(11.5).TextColor(pal.Muted)
					})
				})
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).Children(func() {
						braunInput(c, pal, "self-travel-dest", &p.travelDestBuf, "目的地（如：京都哲学之道 / 里斯本旧书店）…")
					})
					if braunBtn(c, pal, "self-travel-go", "compass", "出门放风", tonePrimary, 30).Clicked() && snap.busyAction == "" {
						p.triggerSelfAction(snap, "travel_now", map[string]any{
							"destination": strings.TrimSpace(p.travelDestBuf),
							"immediate":   true,
						}, "分身已启程游历", svc)
					}
				})

				if len(snap.selfFlow.Postcards) == 0 {
					ui.Box(c).FillWidth().Padding(18, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
						ui.Text(c, "尚未收到游历明信片。").FontSize(12).TextColor(pal.Subtle)
					})
				}
				for _, pc := range snap.selfFlow.Postcards {
					pc := pc
					braunAccentCard(c, pal, "postcard-"+pc.ID, pal.Emerald, func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							braunTag(c, "明信片", pal.Emerald, pal.EmeraldSoft)
							ui.Text(c, pc.Destination).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine()
							if pc.Region != "" {
								braunMonoBadge(c, pc.Region, pal.Subtle, pal.WellBg)
							}
						})
						if pc.Greeting != "" {
							ui.Text(c, pc.Greeting).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.46)
						}
						if pc.Reflection != "" {
							ui.Text(c, pc.Reflection).FontSize(11.8).TextColor(pal.Muted).LineHeight(1.42)
						}
					})
				}
			})
		})
	})
}

func (p *Page) renderSelfBriefingsSection(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "self-briefings-full", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(220).Gap(2).Children(func() {
				ui.Text(c, "战前简报档案").FontSize(15).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, "结合原则底线、开放承诺与关键人物生成的会前作战简报").FontSize(11.5).TextColor(pal.Muted)
			})
			if braunFilterPill(c, pal, "sbr-morning", "晨报", p.briefingKind == "morning").Clicked() {
				p.briefingKind = "morning"
			}
			if braunFilterPill(c, pal, "sbr-evening", "晚报", p.briefingKind == "evening").Clicked() {
				p.briefingKind = "evening"
			}
			if braunFilterPill(c, pal, "sbr-pre", "会前", p.briefingKind == "pre_meeting").Clicked() {
				p.briefingKind = "pre_meeting"
			}
		})

		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunInput(c, pal, "sbr-topic-input", &p.briefingTopicBuf, "输入会议主题、客户名称或聚焦议题…")
			})
			genLbl := "生成简报"
			if snap.busyAction == "briefing" {
				genLbl = "生成中…"
			}
			if braunBtn(c, pal, "sbr-gen-btn", "sparkles", genLbl, tonePrimary, 30).Clicked() && snap.busyAction == "" {
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    p.briefingKind,
					Topic:   strings.TrimSpace(p.briefingTopicBuf),
				}, svc)
			}
		})

		if len(snap.briefings) == 0 {
			ui.Box(c).FillWidth().Padding(20, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "尚无历史简报，点击上方按钮即可生成一份战前简报。").FontSize(12).TextColor(pal.Subtle)
			})
			return
		}

		ui.Column(c).FillWidth().Gap(10).Children(func() {
			for _, br := range snap.briefings {
				br := br
				braunSubCard(c, pal, "sbr-full-"+br.ID, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						braunTag(c, briefingKindLabel(br.Kind), nooGold(pal), nooGoldSoft(pal))
						ui.Text(c, br.Title).FontSize(13.5).FontWeight(660).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if br.GeneratedAt != "" {
							ui.Text(c, formatCompactTime(br.GeneratedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle)
						}
					})
					if br.Summary != "" {
						ui.Text(c, br.Summary).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.48)
					}
					if len(br.KeyPeople) > 0 {
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Text(c, "关键人物").FontSize(11).FontWeight(650).TextColor(pal.Blue)
							for _, kp := range br.KeyPeople {
								ui.Text(c, "• "+kp.Label+"："+kp.Detail).FontSize(11.8).TextColor(pal.Muted)
							}
						})
					}
					if len(br.OpenLoops) > 0 {
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Text(c, "待核对承诺").FontSize(11).FontWeight(650).TextColor(pal.Amber)
							for _, ol := range br.OpenLoops {
								ui.Text(c, "• "+ol.Label+"："+ol.Detail).FontSize(11.8).TextColor(pal.Muted)
							}
						})
					}
					if len(br.Redlines) > 0 {
						ui.Column(c).FillWidth().Gap(3).Children(func() {
							ui.Text(c, "守住红线").FontSize(11).FontWeight(650).TextColor(pal.Red)
							for _, rl := range br.Redlines {
								ui.Text(c, "• "+rl.Label+"："+rl.Detail).FontSize(11.8).TextColor(pal.Muted)
							}
						})
					}
					if br.OpeningScript != "" {
						ui.Row(c).FillWidth().Padding(8, 10).Radius(8).Background(pal.CardBg).Border(1, pal.Border).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, "开场口径："+br.OpeningScript).FontSize(11.8).TextColor(pal.Ink).Grow(1).LineHeight(1.45)
							if braunBtn(c, pal, "sbr-copy-"+br.ID, "copy", "复制口径", toneGhost, 24).Clicked() {
								copyWithToast(c, p.store, br.OpeningScript, "开场口径")
							}
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderSelfReflectionSection(c *ui.Context, pal theme.Palette, snap pageSnapshot, paused bool, svc ui.Services) {
	braunCard(c, pal, "self-reflection-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "自我认识与边界").FontSize(15).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, "只基于你授权的领域与事实建立理解，不虚构经历、不越界执行").FontSize(11.5).TextColor(pal.Muted)
			})
			pauseLbl := "暂停自主思考"
			pauseAct := "pause"
			pauseIcon := "shield-off"
			if paused {
				pauseLbl = "恢复自主思考"
				pauseAct = "resume"
				pauseIcon = "bolt"
			}
			if braunBtn(c, pal, "self-bound-pause", pauseIcon, pauseLbl, toneNeutral, 28).Clicked() {
				p.triggerSelfAction(snap, pauseAct, nil, "已更新分身思考边界", svc)
			}
		})

		if snap.selfState.Reflection != nil {
			braunAccentCard(c, pal, "self-refl-box", nooGold(pal), func() {
				ui.Text(c, "当前对你的理解").FontSize(11.5).FontWeight(700).TextColor(nooGold(pal))
				if snap.selfState.Reflection.Understanding != "" {
					ui.Text(c, snap.selfState.Reflection.Understanding).FontSize(13).TextColor(pal.Ink).LineHeight(1.55)
				}
				if snap.selfState.Reflection.Question != "" {
					ui.Box(c).FillWidth().Padding(8, 10).Radius(8).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
						ui.Text(c, "想向你确认的问题："+snap.selfState.Reflection.Question).FontSize(12).FontWeight(600).TextColor(pal.Ink).LineHeight(1.45)
					})
				}
			})
		}

		if len(snap.selfState.Facts) > 0 {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				ui.Text(c, fmt.Sprintf("有依据的事实 (%d)", len(snap.selfState.Facts))).FontSize(12.5).FontWeight(650).TextColor(pal.Ink)
				for i, f := range snap.selfState.Facts {
					if i >= 8 {
						break
					}
					braunSubCard(c, pal, fmt.Sprintf("self-fact-%d", i), func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							if f.Source != "" {
								braunTag(c, f.Source, pal.Muted, pal.WellBg)
							}
							ui.Text(c, f.Text).FontSize(12).TextColor(pal.Ink).Grow(1).LineHeight(1.45)
						})
					})
				}
			})
		} else {
			ui.Box(c).FillWidth().Padding(14, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Center().Children(func() {
				ui.Text(c, "分身尚未积累独立事实条目；随着日常对话与会议积累会自动沉淀。").FontSize(12).TextColor(pal.Subtle)
			})
		}
	})
}

func briefingKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "morning":
		return "今日晨报"
	case "evening":
		return "今日晚报"
	default:
		return "会前简报"
	}
}

// --- Async Self / Flow / Shared Actions ---

func (p *Page) triggerSelfAction(snap pageSnapshot, action string, extra map[string]any, toastMsg string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		switch action {
		case "pause":
			p.selfState.Paused = true
			p.selfFlow.Paused = true
		case "resume":
			p.selfState.Paused = false
			p.selfFlow.Paused = false
		case "remember":
			if t, ok := extra["topic"].(string); ok && t != "" {
				p.selfFlow.Topics = append([]api.NoosphereSelfFlowTopic{{
					ID:      fmt.Sprintf("topic-local-%d", time.Now().UnixNano()),
					Title:   t,
					Status:  "active",
					Origin:  "owner",
					Thought: "已记录，将结合近期会议与待办为你持续留意。",
				}}, p.selfFlow.Topics...)
				p.clearFlowTopicForm = true
			}
		}
		p.mu.Unlock()
		if p.store != nil && toastMsg != "" {
			p.store.PushToast(toastMsg, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
		return
	}
	payload := map[string]any{
		"action":   action,
		"revision": snap.selfState.Revision,
	}
	for k, v := range extra {
		payload[k] = v
	}
	p.mu.Lock()
	if action == "sleep_now" {
		p.busyAction = "sleep"
	}
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.UpdateNoosphereSelf(ctx, payload)
		p.mu.Lock()
		if p.busyAction == "sleep" {
			p.busyAction = ""
		}
		if err == nil {
			p.selfState = updated
			if action == "remember" || action == "travel_now" {
				p.clearFlowTopicForm = true
			}
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("分身操作失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI(svc)
			return
		}
		if p.store != nil && toastMsg != "" {
			p.store.PushToast(toastMsg, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadSelfChamber(snap.activeRealmID, svc)
	}()
}

func (p *Page) triggerFlowAction(snap pageSnapshot, action, topicID, toastMsg string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		if action == "release" {
			next := make([]api.NoosphereSelfFlowTopic, 0, len(p.selfFlow.Topics))
			for _, tp := range p.selfFlow.Topics {
				if tp.ID == topicID {
					tp.Status = "released"
					p.selfFlow.Archived = append([]api.NoosphereSelfFlowTopic{tp}, p.selfFlow.Archived...)
				} else {
					next = append(next, tp)
				}
			}
			p.selfFlow.Topics = next
		}
		p.mu.Unlock()
		if p.store != nil && toastMsg != "" {
			p.store.PushToast(toastMsg, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
		return
	}
	rev := snap.selfFlow.Revision
	if rev == 0 {
		rev = snap.selfState.Revision
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		flow, err := p.client.UpdateNoosphereSelfFlow(ctx, snap.activeRealmID, map[string]any{
			"action":   action,
			"topic_id": topicID,
			"revision": rev,
		})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("更新心流失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.selfFlow = flow
		p.mu.Unlock()
		if p.store != nil && toastMsg != "" {
			p.store.PushToast(toastMsg, state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) markSelfMessageRead(id string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.selfMessages {
			if p.selfMessages[i].ID == id && p.selfMessages[i].ReadAt == 0 {
				p.selfMessages[i].ReadAt = time.Now().Unix()
				if p.selfUnread > 0 {
					p.selfUnread--
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.MarkNoosphereSelfMessageRead(ctx, id); err != nil {
			if p.store != nil {
				p.store.PushToast("标记已读失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.selfMessages {
			if p.selfMessages[i].ID == id && p.selfMessages[i].ReadAt == 0 {
				p.selfMessages[i].ReadAt = time.Now().Unix()
				if p.selfUnread > 0 {
					p.selfUnread--
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI(svc)
	}()
}

func (p *Page) markAllSelfRead(realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		now := time.Now().Unix()
		for i := range p.selfMessages {
			p.selfMessages[i].ReadAt = now
		}
		p.selfUnread = 0
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.UpdateNoosphereSelf(ctx, map[string]any{"action": "mark_all_read"})
		if err != nil {
			if p.store != nil {
				p.store.PushToast("全部已读失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.loadSelfChamber(realmID, svc)
	}()
}

func (p *Page) replySelfMessage(id, replyTo, text, realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.selfMessages = append([]api.NoosphereSelfMessage{{
			ID:        fmt.Sprintf("msg-reply-%d", time.Now().UnixNano()),
			Role:      "owner",
			Title:     "我的回复",
			Body:      text,
			ReplyTo:   replyTo,
			CreatedAt: time.Now().Unix(),
			ReadAt:    time.Now().Unix(),
		}}, p.selfMessages...)
		p.clearSelfReply = true
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		if err := p.client.ReplyNoosphereSelfMessage(ctx, id, replyTo, text); err != nil {
			if p.store != nil {
				p.store.PushToast("回复失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.clearSelfReply = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已发送分身回复", state.ToastSuccess, 2*time.Second)
		}
		p.loadSelfChamber(realmID, svc)
	}()
}

func (p *Page) createDecision(req api.NoosphereCreateDecisionRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.decisions.Items = append([]api.NoosphereDecisionRecord{{
			ID:          fmt.Sprintf("dec-local-%d", time.Now().UnixNano()),
			RealmID:     req.RealmID,
			Title:       req.Title,
			Verdict:     req.Verdict,
			Outcome:     "pending",
			ReviewDueAt: time.Now().AddDate(0, 0, max(req.ReviewDays, 14)).Format("2006-01-02"),
			DecidedAt:   time.Now().Format(time.RFC3339),
		}}, p.decisions.Items...)
		p.clearDecisionForm = true
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		dec, err := p.client.CreateNoosphereDecision(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("记录决策失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.decisions.Items = append([]api.NoosphereDecisionRecord{dec}, p.decisions.Items...)
		p.clearDecisionForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记录新决策并设定回访提醒", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadCouncil(req.RealmID, svc)
	}()
}

func (p *Page) calibrateDecision(id, outcome, lesson, realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.decisions.Items {
			if p.decisions.Items[i].ID == id {
				p.decisions.Items[i].Outcome = outcome
				p.decisions.Items[i].Lesson = lesson
			}
		}
		p.clearDecisionForm = true
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.CalibrateNoosphereDecision(ctx, id, outcome, lesson)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("复盘决策失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.decisions.Items {
			if p.decisions.Items[i].ID == id {
				p.decisions.Items[i] = updated
			}
		}
		p.clearDecisionForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已保存决策复盘结果", state.ToastSuccess, 2*time.Second)
		}
		p.loadCouncil(realmID, svc)
	}()
}

func (p *Page) generateBriefing(req api.NoosphereGenerateBriefingRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "briefing"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		br, err := p.client.GenerateNoosphereBriefing(ctx, req)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			p.briefings = append([]api.NoosphereBattleBriefing{br}, p.briefings...)
			p.clearBriefingForm = true
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("生成简报失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast("已生成简报: "+br.Title, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) runDream(realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "dream"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		run, err := p.client.RunNoosphereDream(ctx, realmID, true)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			p.dreamRuns = append([]api.NoosphereDreamRun{run}, p.dreamRuns...)
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("梦境整理失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast(fmt.Sprintf("梦境整理完成：新提案 %d 条", run.CreatedProposals), state.ToastSuccess, 3*time.Second)
		}
		p.notifyUI(svc)
	}()
}
