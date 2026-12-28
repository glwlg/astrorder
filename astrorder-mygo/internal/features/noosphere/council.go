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

func (p *Page) renderCouncilTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	if p.councilSubMode == "" {
		p.councilSubMode = "council"
	}
	if p.councilReviewDays <= 0 {
		p.councilReviewDays = 14
	}
	if p.decReviewDays <= 0 {
		p.decReviewDays = 14
	}

	dueCount := len(snap.decisions.Due)
	if dueCount == 0 && snap.decisions.Stats.PendingDueCount > 0 {
		dueCount = snap.decisions.Stats.PendingDueCount
	}

	braunEditorialScroll(c, pal, "council-scroll", 1160, func() {
		// Editorial Header + 3 Sub-Mode Segmented Tabs
		ui.Row(c.Key("council-header-row")).FillWidth().AlignItems(ui.Center).Gap(12).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(260).Gap(3).Children(func() {
				ui.Text(c, "COUNCIL OF MINDS · 决策推演").Font("monospace").FontSize(10).FontWeight(700).TextColor(nooGold(pal)).SingleLine()
				ui.Text(c, "推演与决策台").FontSize(19).FontWeight(720).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "结合个人原则、识海脉络与历史复盘，从多视角推演方案、按对象拟稿并追踪决策闭环。").FontSize(12).TextColor(pal.Muted)
			})

			braunSegmentedTabs(c, pal, "council-submode", []segTabItem{
				{ID: "council", Label: "智囊推演"},
				{ID: "ghostwrite", Label: "拟笔代写"},
				{ID: "decisions", Label: "决策账本", Count: dueCount, Tone: "amber"},
			}, p.councilSubMode, func(next string) {
				p.councilSubMode = next
			})
		})

		switch p.councilSubMode {
		case "ghostwrite":
			p.renderGhostwriteView(c, pal, snap, svc)
		case "decisions":
			p.renderDecisionLedgerView(c, pal, snap, svc)
		default:
			p.renderCouncilDeliberateView(c, pal, snap, svc)
		}
	})
}

func (p *Page) renderCouncilDeliberateView(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	// Resolve active council run
	var currentRun *api.NoosphereCouncilRun
	for i := range snap.councilRuns {
		if p.councilSelectedRunID != "" && snap.councilRuns[i].ID == p.councilSelectedRunID {
			currentRun = &snap.councilRuns[i]
			break
		}
	}
	if currentRun == nil && len(snap.councilRuns) > 0 {
		currentRun = &snap.councilRuns[0]
	}

	activeRealmName := "全域协同"
	for _, rm := range snap.overview.Realms {
		if snap.activeRealmID != "" && rm.ID == snap.activeRealmID {
			activeRealmName = rm.Name
			break
		}
	}

	// 1. Deliberation Composer Card
	braunCard(c, pal, "council-composer-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "推演议题").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
			braunTag(c, activeRealmName, nooGold(pal), nooGoldSoft(pal))
			ui.Box(c).Grow(1)
			if currentRun != nil && currentRun.DurationMs > 0 {
				braunMonoBadge(c, fmt.Sprintf("%dms · %s", currentRun.DurationMs, strings.ToUpper(currentRun.Mode)), pal.Subtle, pal.WellBg)
			}
		})

		// Quick topic suggestion chips
		suggestions := []string{
			"核心架构重构与新需求并行，应该如何守住交付与质量边界？",
			"关键合作伙伴临时变更报价条款，直接拒绝对方还是分阶段谈判？",
		}
		ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
			for idx, sg := range suggestions {
				sg := sg
				chip := ui.ButtonBase(c.Key(fmt.Sprintf("council-chip-%d", idx))).
					Padding(4, 10).
					Radius(99).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Cursor(ui.CursorPointer).
					Label(sg)
				if chip.Hovered() {
					chip.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				chip.Children(func() {
					ui.Text(c, sg).FontSize(11).TextColor(pal.Muted).SingleLine()
				})
				if chip.Clicked() {
					p.councilPromptBuf = sg
				}
			}
		})

		braunTextArea(c, pal, "council-prompt-input", &p.councilPromptBuf, "描述你正在权衡的决策议题、约束条件与备选方案…", 74)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "系统将自动召唤「边界审查」「务实推进」「风险挑战」三席围绕你的识海原则辩论").FontSize(11.5).TextColor(pal.Subtle).Grow(1).SingleLine().Ellipsis("…")
			localLbl := "仅本地推演"
			llmLbl := "开始推演"
			if snap.busyAction == "council" {
				localLbl = "推演中…"
				llmLbl = "推演中…"
			}
			if braunBtn(c, pal, "council-run-local", "shield", localLbl, toneNeutral, 30).Clicked() && snap.busyAction == "" && strings.TrimSpace(p.councilPromptBuf) != "" {
				p.deliberateCouncilWithMode(snap.activeRealmID, strings.TrimSpace(p.councilPromptBuf), "local", false, svc)
			}
			if braunBtn(c, pal, "council-run-llm", "sparkles", llmLbl, tonePrimary, 30).Clicked() && snap.busyAction == "" && strings.TrimSpace(p.councilPromptBuf) != "" {
				p.deliberateCouncilWithMode(snap.activeRealmID, strings.TrimSpace(p.councilPromptBuf), "llm", true, svc)
			}
		})
	})

	// 2. Active Deliberation Output: 3 Debate Seats + Synthesis Decision Card
	if currentRun != nil {
		// 3 Seats horizontal row
		if len(currentRun.Seats) > 0 {
			ui.Row(c.Key("council-seats-row")).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
				for idx, seat := range currentRun.Seats {
					seat := seat
					acc := pal.Blue
					tagFg, tagBg := pal.Blue, pal.BlueSoft
					switch {
					case idx == 0 || strings.Contains(strings.ToLower(seat.Role), "guardian") || strings.Contains(seat.Title, "边界") || strings.Contains(seat.Title, "红线"):
						acc = pal.Red
						tagFg, tagBg = pal.Red, pal.RedSoft
					case idx == 2 || strings.Contains(strings.ToLower(seat.Role), "devil") || strings.Contains(seat.Title, "风险") || strings.Contains(seat.Title, "挑战"):
						acc = pal.Amber
						tagFg, tagBg = pal.Amber, pal.AmberSoft
					}

					ui.Column(c.Key(fmt.Sprintf("council-seat-col-%d", idx))).
						Grow(1).
						Basis(0).
						MinWidth(220).
						Radius(12).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Padding(14, 14, 14, 16).
						Gap(8).
						Children(func() {
							ui.Box(c).Absolute().Left(0).Top(10).Bottom(10).Width(3).Radius(0, 3, 3, 0).Background(acc)
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, seat.Title).FontSize(13.5).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
								if seat.Stance != "" {
									braunTag(c, seat.Stance, tagFg, tagBg)
								}
							})
							ui.Column(c).FillWidth().Gap(5).Children(func() {
								for _, pt := range seat.Points {
									ui.Text(c, "• "+pt).FontSize(12).TextColor(pal.Ink).LineHeight(1.46)
								}
							})
							if len(seat.CitedPrinciples) > 0 || len(seat.CitedEntities) > 0 {
								ui.Row(c).FillWidth().Gap(5).Wrap().Padding(4, 0, 0, 0).Children(func() {
									for _, pr := range seat.CitedPrinciples {
										braunTag(c, "原则 · "+pr, pal.Subtle, pal.WellBg)
									}
									for _, ent := range seat.CitedEntities {
										braunTag(c, "脉络 · "+ent, pal.Subtle, pal.WellBg)
									}
								})
							}
						})
				}
			})
		}

		// Bottom Synthesis Card (决策建议)
		braunCard(c, pal, "council-synthesis-card", func() {
			align := currentRun.Matrix.AlignmentScore
			if align <= 0 {
				align = 85
			}
			alignCol := pal.Emerald
			if align < 60 {
				alignCol = pal.Red
			} else if align < 80 {
				alignCol = pal.Amber
			}

			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "决策建议").FontSize(15).FontWeight(700).TextColor(pal.Ink)
						braunMonoBadge(c, fmt.Sprintf("原则契合度 %d%%", align), alignCol, alignCol.Alpha(0.14))
					})
					ui.Text(c, "议题："+currentRun.Prompt).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})
				ui.Box(c).Width(120).Shrink(0).Children(func() {
					braunProgressBar(c, pal, float64(align), alignCol, 7)
				})
			})

			if currentRun.Matrix.Verdict != "" {
				braunAccentCard(c, pal, "council-verdict-box", nooGold(pal), func() {
					ui.Text(c, currentRun.Matrix.Verdict).FontSize(13).FontWeight(620).TextColor(pal.Ink).LineHeight(1.52)
				})
			}

			if len(currentRun.Matrix.Checklist) > 0 {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Text(c, "执行核对清单").FontSize(12).FontWeight(650).TextColor(pal.Ink)
					for idx, item := range currentRun.Matrix.Checklist {
						ui.Text(c, fmt.Sprintf("%d. %s", idx+1, item)).FontSize(12).TextColor(pal.Muted).LineHeight(1.45)
					}
				})
			}

			if currentRun.Matrix.ReadyScript != "" {
				ui.Row(c).FillWidth().Padding(10, 12).Radius(9).Background(pal.WellBg).Border(1, pal.Border).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "建议口径").FontSize(11).FontWeight(650).TextColor(nooGold(pal))
						ui.Text(c, currentRun.Matrix.ReadyScript).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.46)
					})
					if braunBtn(c, pal, "council-copy-script", "copy", "复制口径", toneNeutral, 28).Clicked() {
						copyWithToast(c, p.store, currentRun.Matrix.ReadyScript, "建议口径")
					}
				})
			}

			// Commit to Decision Ledger row
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(4, 0, 0, 0).Wrap().Children(func() {
				ui.Text(c, "回访周期").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
				for _, days := range []int{7, 14, 30} {
					if braunFilterPill(c, pal, fmt.Sprintf("council-days-%d", days), fmt.Sprintf("%d 天", days), p.councilReviewDays == days).Clicked() {
						p.councilReviewDays = days
					}
				}
				ui.Box(c).Grow(1)
				if braunBtn(c, pal, "council-commit-dec", "check", fmt.Sprintf("记录决策并设 %d 天回访", p.councilReviewDays), tonePrimary, 30).Clicked() {
					stances := make([]string, 0, len(currentRun.Seats))
					for _, s := range currentRun.Seats {
						stances = append(stances, s.Title+":"+s.Stance)
					}
					p.createDecision(api.NoosphereCreateDecisionRequest{
						RealmID:       firstNonEmpty(currentRun.RealmID, snap.activeRealmID),
						Title:         truncateRunes(currentRun.Prompt, 48),
						Verdict:       currentRun.Matrix.Verdict,
						StanceSummary: strings.Join(stances, " / "),
						ReadyScript:   currentRun.Matrix.ReadyScript,
						CouncilRunID:  currentRun.ID,
						ReviewDays:    p.councilReviewDays,
					}, svc)
				}
			})
		})
	}

	// 3. Past Council Runs History
	if len(snap.councilRuns) > 0 {
		braunCard(c, pal, "council-history-card", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "近期推演记录").FontSize(14).FontWeight(700).TextColor(pal.Ink).Grow(1)
				braunMonoBadge(c, fmt.Sprintf("%d 条", len(snap.councilRuns)), pal.Muted, pal.WellBg)
			})
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for i, run := range snap.councilRuns {
					if i >= 6 {
						break
					}
					run := run
					selected := currentRun != nil && currentRun.ID == run.ID
					row := ui.ButtonBase(c.Key("council-hist-" + run.ID)).
						FillWidth().
						Padding(9, 12).
						Radius(9).
						AlignItems(ui.Center).
						Gap(8).
						Cursor(ui.CursorPointer).
						Label(run.Prompt)
					if selected {
						row.Background(nooGoldSoft(pal)).Border(1, nooGold(pal).Alpha(0.55))
					} else if row.Hovered() {
						row.Background(pal.CardHover).Border(1, pal.BorderStrong)
					} else {
						row.Background(pal.WellBg).Border(1, pal.Border)
					}
					row.Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, run.Prompt).FontSize(12.5).FontWeight(630).TextColor(pal.Ink).SingleLine().Ellipsis("…")
							if run.Matrix.Verdict != "" {
								ui.Text(c, run.Matrix.Verdict).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
							}
						})
						if run.Matrix.AlignmentScore > 0 {
							braunMonoBadge(c, fmt.Sprintf("%d%%", run.Matrix.AlignmentScore), pal.Emerald, pal.EmeraldSoft)
						}
						if run.CreatedAt != "" {
							ui.Text(c, formatCompactTime(run.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
						}
					})
					if row.Clicked() {
						p.councilSelectedRunID = run.ID
						p.councilPromptBuf = run.Prompt
					}
				}
			})
		})
	}
}

func (p *Page) renderGhostwriteView(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	// 1. Style DNA Summary Strip (matching CouncilSpace.tsx)
	dna := snap.styleDNA
	braunCard(c, pal, "gw-style-dna-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			ui.Text(c, "表达指纹 · STYLE DNA").Font("monospace").FontSize(11).FontWeight(700).TextColor(nooGold(pal)).SingleLine()
			core := strings.TrimSpace(dna.CoreStyle)
			if core == "" {
				core = firstNonEmpty(snap.overview.Identity.VoiceStyle, "简洁克制、结论先行、事实驱动")
			}
			ui.Text(c, core).FontSize(12.5).FontWeight(620).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
			if dna.AvgSentenceChars > 0 {
				braunMonoBadge(c, fmt.Sprintf("均句 %d 字", dna.AvgSentenceChars), pal.Muted, pal.WellBg)
			}
			if dna.SampledUtterances > 0 {
				braunMonoBadge(c, fmt.Sprintf("%d 条语料", dna.SampledUtterances), pal.Subtle, pal.WellBg)
			}
		})
		if len(dna.SignaturePhrases) > 0 || len(dna.ForbiddenCliches) > 0 {
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for i, sp := range dna.SignaturePhrases {
					if i >= 4 {
						break
					}
					braunTag(c, "偏好："+sp, pal.Emerald, pal.EmeraldSoft)
				}
				for i, fc := range dna.ForbiddenCliches {
					if i >= 3 {
						break
					}
					braunTag(c, "避讳："+fc, pal.Red, pal.RedSoft)
				}
			})
		}
	})

	// 2. Ghostwrite Composer Card
	braunCard(c, pal, "gw-composer-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "拟笔代写").FontSize(15).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, "结合目标人物关系、历史承诺与你的表达风格，一次生成直截了当 / 委婉周全 / 坚定立场 3 版草稿").FontSize(11.5).TextColor(pal.Muted)
			})
		})

		// Target entity picker chips (people/orgs from Noosphere overview)
		people := make([]api.NoosphereEntity, 0)
		for _, e := range snap.overview.Entities {
			k := strings.ToLower(e.Kind)
			if k == "person" || k == "org" {
				people = append(people, e)
			}
		}
		if len(people) > 0 {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "快捷选人").FontSize(11).FontWeight(600).TextColor(pal.Subtle).Shrink(0)
				for i, ent := range people {
					if i >= 6 {
						break
					}
					ent := ent
					active := p.gwTargetEntID == ent.ID
					if braunFilterPill(c, pal, "gw-ent-"+ent.ID, ent.Name, active).Clicked() {
						if active {
							p.gwTargetEntID = ""
						} else {
							p.gwTargetEntID = ent.ID
							p.gwTargetName = ent.Name
						}
					}
				}
			})
		}

		// Target name + Audience Role + Channel
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Column(c).Width(210).Gap(4).Children(func() {
				ui.Text(c, "沟通对象").FontSize(11).FontWeight(600).TextColor(pal.Subtle)
				braunInput(c, pal, "gw-target-name", &p.gwTargetName, "称呼或姓名（如：陈总 / 王工）")
			})
			ui.Column(c).Grow(1).MinWidth(260).Gap(4).Children(func() {
				ui.Text(c, "对象关系").FontSize(11).FontWeight(600).TextColor(pal.Subtle)
				roles := []string{"auto", "leadership", "team", "peer", "vendor", "familiar"}
				ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
					for _, r := range roles {
						if braunFilterPill(c, pal, "gw-role-"+r, ghostwriteRoleLabel(r), p.gwRole == r).Clicked() {
							p.gwRole = r
						}
					}
				})
			})
		})

		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "沟通渠道").FontSize(11).FontWeight(600).TextColor(pal.Subtle)
			channels := []string{"wechat", "dingtalk", "email", "meeting"}
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for _, ch := range channels {
					if braunFilterPill(c, pal, "gw-ch-"+ch, ghostwriteChannelLabel(ch), p.gwChannel == ch).Clicked() {
						p.gwChannel = ch
					}
				}
			})
		})

		braunTextArea(c, pal, "gw-intent-input", &p.gwIntentBuf, "写出你的核心意图、不能退让的底线，以及希望对方明确答复的事项…", 74)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "自动套用当前领域的表达原则与个人红线").FontSize(11.5).TextColor(pal.Subtle).Grow(1)
			genLbl := "生成 3 版草稿"
			if snap.busyAction == "ghostwrite" {
				genLbl = "拟稿中…"
			}
			if braunBtn(c, pal, "gw-submit", "sparkles", genLbl, tonePrimary, 30).Clicked() && snap.busyAction == "" && strings.TrimSpace(p.gwIntentBuf) != "" {
				p.runGhostwrite(api.NoosphereGhostwriteRequest{
					RealmID:        snap.activeRealmID,
					TargetEntityID: p.gwTargetEntID,
					TargetName:     strings.TrimSpace(p.gwTargetName),
					AudienceRole:   p.gwRole,
					Channel:        p.gwChannel,
					Intent:         strings.TrimSpace(p.gwIntentBuf),
				}, svc)
			}
		})
	})

	// 3. Generated Draft Output
	if snap.ghostwriteResult != nil && len(snap.ghostwriteResult.Variants) > 0 {
		gw := snap.ghostwriteResult
		braunCard(c, pal, "gw-output-card", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				ui.Text(c, "拟稿结果").FontSize(15).FontWeight(700).TextColor(pal.Ink)
				if gw.TargetName != "" {
					braunTag(c, "致 "+gw.TargetName, pal.Blue, pal.BlueSoft)
				}
				if gw.RoleLabel != "" {
					braunTag(c, gw.RoleLabel, nooGold(pal), nooGoldSoft(pal))
				}
				ui.Box(c).Grow(1)
				if gw.StyleNotes != "" {
					ui.Text(c, gw.StyleNotes).FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
				}
			})

			if len(gw.TriggeredRedlines) > 0 {
				ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
					for _, rl := range gw.TriggeredRedlines {
						braunTag(c, "触发红线 · "+rl, pal.Red, pal.RedSoft)
					}
				})
			}

			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Stretch).Children(func() {
				for idx, v := range gw.Variants {
					v := v
					acc := pal.Blue
					if v.Tone == "diplomatic" {
						acc = pal.Emerald
					} else if v.Tone == "firm" {
						acc = pal.Orange
					}
					label := strings.TrimSpace(v.Label)
					if label == "" {
						switch v.Tone {
						case "crisp":
							label = "直截了当"
						case "diplomatic":
							label = "委婉周全"
						case "firm":
							label = "坚定立场"
						default:
							label = fmt.Sprintf("版本 %d", idx+1)
						}
					}

					ui.Column(c.Key(fmt.Sprintf("gw-var-%d", idx))).
						Grow(1).
						Basis(0).
						MinWidth(220).
						Radius(11).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Padding(12, 12, 12, 15).
						Gap(8).
						Children(func() {
							ui.Box(c).Absolute().Left(0).Top(8).Bottom(8).Width(3).Radius(0, 3, 3, 0).Background(acc)
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								ui.Text(c, label).FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
								if braunBtn(c, pal, fmt.Sprintf("gw-copy-%d", idx), "copy", "复制", toneNeutral, 24).Clicked() {
									copyWithToast(c, p.store, v.Content, "「"+label+"」草稿")
								}
							})
							ui.Text(c, v.Content).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.52)
						})
				}
			})
		})
	}
}

func (p *Page) renderDecisionLedgerView(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	if p.decFilter == "" {
		p.decFilter = "all"
	}

	items := snap.decisions.Items
	pendingCount := 0
	closedCount := 0
	for _, d := range items {
		if d.Outcome == "" || d.Outcome == "pending" {
			pendingCount++
		} else {
			closedCount++
		}
	}

	// Filter & stats card
	braunCard(c, pal, "dec-ledger-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(220).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "决策账本").FontSize(15).FontWeight(700).TextColor(pal.Ink)
					if snap.decisions.Stats.AccuracyRate > 0 {
						braunMonoBadge(c, fmt.Sprintf("复盘吻合度 %.0f%%", normalizeSyncPct(snap.decisions.Stats.AccuracyRate)), pal.Emerald, pal.EmeraldSoft)
					}
					braunMonoBadge(c, fmt.Sprintf("共 %d 条 · 待复盘 %d", len(items), pendingCount), pal.Muted, pal.WellBg)
				})
				ui.Text(c, "每项关键决定都设回访日，用事后结果反哺你的识海原则与推演精度").FontSize(11.5).TextColor(pal.Muted)
			})

			newLbl := "记录新决策"
			if p.showAddDecision {
				newLbl = "收起表单"
			}
			if braunBtn(c, pal, "dec-new-toggle", "plus", newLbl, tonePrimary, 28).Clicked() {
				p.showAddDecision = !p.showAddDecision
			}
		})

		// Filter pills: 全部 / 待复盘 / 已闭环
		braunSegmentedTabs(c, pal, "dec-filter", []segTabItem{
			{ID: "all", Label: "全部", Count: len(items)},
			{ID: "pending", Label: "待复盘", Count: pendingCount, Tone: "amber"},
			{ID: "closed", Label: "已闭环", Count: closedCount},
		}, p.decFilter, func(next string) {
			p.decFilter = next
		})

		// Inline Create Decision Form
		if p.showAddDecision {
			braunSubCard(c, pal, "dec-create-form", func() {
				braunInput(c, pal, "dec-title", &p.decTitleBuf, "决策标题（如：放弃外包方案，核心模块团队自研）")
				braunTextArea(c, pal, "dec-verdict", &p.decVerdictBuf, "决策结论、关键前提与权衡依据…", 60)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					ui.Text(c, "回访周期").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
					for _, days := range []int{7, 14, 30} {
						if braunFilterPill(c, pal, fmt.Sprintf("dec-days-%d", days), fmt.Sprintf("%d 天后复盘", days), p.decReviewDays == days).Clicked() {
							p.decReviewDays = days
						}
					}
					ui.Box(c).Grow(1)
					if braunBtn(c, pal, "dec-cancel", "", "取消", toneNeutral, 28).Clicked() {
						p.showAddDecision = false
					}
					if braunBtn(c, pal, "dec-save", "check", "保存决策", tonePrimary, 28).Clicked() && strings.TrimSpace(p.decTitleBuf) != "" {
						p.createDecision(api.NoosphereCreateDecisionRequest{
							RealmID:    snap.activeRealmID,
							Title:      strings.TrimSpace(p.decTitleBuf),
							Verdict:    strings.TrimSpace(p.decVerdictBuf),
							ReviewDays: p.decReviewDays,
						}, svc)
					}
				})
			})
		}

		// Filtered list
		filtered := make([]api.NoosphereDecisionRecord, 0, len(items))
		for _, d := range items {
			isPending := d.Outcome == "" || d.Outcome == "pending"
			if p.decFilter == "pending" && !isPending {
				continue
			}
			if p.decFilter == "closed" && isPending {
				continue
			}
			filtered = append(filtered, d)
		}

		if len(filtered) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(22, 14).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					ui.Text(c, "当前筛选下暂无决策记录，可在「智囊推演」生成后一键记入，或点击右上角「记录新决策」。").FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(10).Children(func() {
			for _, d := range filtered {
				d := d
				outLbl, outFg, outBg := decisionOutcomeMeta(pal, d.Outcome)
				isPending := d.Outcome == "" || d.Outcome == "pending"
				calibrating := p.calibrateTargetID == d.ID

				braunAccentCard(c, pal, "dec-item-"+d.ID, outFg, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, d.Title).FontSize(13.5).FontWeight(660).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						braunTag(c, outLbl, outFg, outBg)
						if d.ReviewDueAt != "" {
							braunMonoBadge(c, "回访 "+formatCompactTime(d.ReviewDueAt), pal.Subtle, pal.WellBg)
						}
					})

					if d.Verdict != "" {
						ui.Text(c, d.Verdict).FontSize(12.2).TextColor(pal.Ink).LineHeight(1.48)
					}
					if d.StanceSummary != "" {
						ui.Text(c, "多席立场："+d.StanceSummary).FontSize(11.5).TextColor(pal.Muted)
					}
					if d.Lesson != "" {
						ui.Box(c).FillWidth().Padding(7, 10).Radius(7).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
							ui.Text(c, "复盘沉淀："+d.Lesson).FontSize(11.8).TextColor(pal.Ink).LineHeight(1.44)
						})
					}

					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						if isPending || calibrating {
							lbl := "开始复盘"
							if calibrating {
								lbl = "收起复盘"
							}
							if braunBtn(c, pal, "dec-cal-toggle-"+d.ID, "edit", lbl, toneNeutral, 26).Clicked() {
								if calibrating {
									p.calibrateTargetID = ""
								} else {
									p.calibrateTargetID = d.ID
									p.calibrateLessonBuf = d.Lesson
								}
							}
						}
						if d.ReadyScript != "" {
							if braunBtn(c, pal, "dec-copy-script-"+d.ID, "copy", "复制口径", toneGhost, 26).Clicked() {
								copyWithToast(c, p.store, d.ReadyScript, "决策口径")
							}
						}
					})

					if calibrating {
						ui.Column(c).FillWidth().Gap(8).Padding(6, 0, 0, 0).Children(func() {
							braunTextArea(c, pal, "dec-lesson-"+d.ID, &p.calibrateLessonBuf, "记录事后复盘经验、偏差原因或需修订的原则…", 54)
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								if braunBtn(c, pal, "dec-out-acc-"+d.ID, "check", "判断准确", toneSuccess, 26).Clicked() {
									p.calibrateDecision(d.ID, "accurate", strings.TrimSpace(p.calibrateLessonBuf), snap.activeRealmID, svc)
								}
								if braunBtn(c, pal, "dec-out-part-"+d.ID, "alert-triangle", "部分偏差", toneNeutral, 26).Clicked() {
									p.calibrateDecision(d.ID, "partial", strings.TrimSpace(p.calibrateLessonBuf), snap.activeRealmID, svc)
								}
								if braunBtn(c, pal, "dec-out-reg-"+d.ID, "x", "事后反悔", toneDanger, 26).Clicked() {
									p.calibrateDecision(d.ID, "regret", strings.TrimSpace(p.calibrateLessonBuf), snap.activeRealmID, svc)
								}
							})
						})
					}
				})
			}
		})
	})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// --- Async Council & Ghostwrite Actions ---

func (p *Page) deliberateCouncil(realmID, prompt string, svc ui.Services) {
	p.deliberateCouncilWithMode(realmID, prompt, "local", false, svc)
}

func (p *Page) deliberateCouncilWithMode(realmID, prompt, mode string, allowExternal bool, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		run := api.NoosphereCouncilRun{
			ID:         fmt.Sprintf("council-local-%d", time.Now().UnixNano()),
			RealmID:    realmID,
			Prompt:     prompt,
			Mode:       mode,
			DurationMs: 42,
			Seats: []api.NoosphereCouncilSeat{
				{Role: "guardian", Title: "边界审查", Stance: "谨慎护航", Points: []string{"核查是否存在不可逆承诺或触碰核心红线。", "建议明确验收边界后再释放资源。"}},
				{Role: "pragmatist", Title: "务实推进", Stance: "分步落地", Points: []string{"拆成 2 周可验证的最小闭环先行推进。", "优先锁定关键责任人与交付时间点。"}},
				{Role: "devil", Title: "风险挑战", Stance: "压力测试", Points: []string{"若上游假设延期 50%，备选方案是否就绪？", "避免隐性沟通成本吞噬主线精力。"}},
			},
			Matrix: api.NoosphereCouncilMatrix{
				Verdict:        "建议采取「边界先行 + 分阶段验证」策略，先敲定关键验收条款再全面投入。",
				AlignmentScore: 88,
				Checklist:      []string{"书面确认核心交付范围与截止日期", "设定 14 天后关键节点复盘"},
				ReadyScript:    "这个方向我原则支持，为了稳妥推进，我们先用书面把第一阶段的交付标准与时间节点对齐，再正式启动。",
			},
			CreatedAt: time.Now().Format(time.RFC3339),
		}
		p.councilRuns = append([]api.NoosphereCouncilRun{run}, p.councilRuns...)
		p.pendingCouncilID = run.ID
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	p.mu.Lock()
	p.busyAction = "council"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		run, err := p.client.DeliberateNoosphereCouncilExt(ctx, realmID, prompt, mode, "", allowExternal)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			p.councilRuns = append([]api.NoosphereCouncilRun{run}, p.councilRuns...)
			p.pendingCouncilID = run.ID
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("智囊推演失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast("智囊推演完成", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) runGhostwrite(req api.NoosphereGhostwriteRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		target := firstNonEmpty(req.TargetName, "对方")
		res := api.NoosphereGhostwriteResponse{
			OK:         true,
			TargetName: target,
			RoleLabel:  ghostwriteRoleLabel(req.AudienceRole),
			StyleNotes: "已按「简洁直给、结论先行」风格校准",
			Variants: []api.NoosphereGhostwriteVariant{
				{Tone: "crisp", Label: "直截了当", Content: fmt.Sprintf("%s你好，关于「%s」，我的建议是直接按既定边界执行，请确认今天下班前反馈。", target, truncateRunes(req.Intent, 28))},
				{Tone: "diplomatic", Label: "委婉周全", Content: fmt.Sprintf("%s你好，非常理解目前的节奏压力。关于「%s」，我们看是否可以先对齐核心节点，这样双方推进都更稳妥。", target, truncateRunes(req.Intent, 28))},
				{Tone: "firm", Label: "坚定立场", Content: fmt.Sprintf("%s你好，关于「%s」，这一点属于我们的核心底线，无法继续让步；建议按原定方案落实。", target, truncateRunes(req.Intent, 28))},
			},
			GeneratedAt: time.Now().Format(time.RFC3339),
		}
		p.ghostwriteResult = &res
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	p.mu.Lock()
	p.busyAction = "ghostwrite"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.NoosphereGhostwrite(ctx, req)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			cp := res
			p.ghostwriteResult = &cp
		}
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("拟笔代写失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
		} else if p.store != nil {
			p.store.PushToast("已生成 3 版沟通草稿", state.ToastSuccess, 2500*time.Millisecond)
		}
		p.notifyUI(svc)
	}()
}
