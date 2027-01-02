package noosphere

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderCouncilTab(pal theme.Palette, snap pageSnapshot) {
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

	braunEditorialScroll(pal, "council-scroll", 1160, func() {
		// Editorial Header + 3 Sub-Mode Segmented Tabs
		ui.Row().Key("council-header-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(260), style.Gap(3)).Children(func() {
				ui.Text("COUNCIL OF MINDS · 决策推演").Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(nooGold(pal)), style.SingleLine(true))
				ui.Text("推演与决策台").Style(style.FontSize(19), style.FontWeight(720), style.TextColor(pal.Ink), style.SingleLine(true))
				ui.Text("结合个人原则、识海脉络与历史复盘，从多视角推演方案、按对象拟稿并追踪决策闭环。").Style(style.FontSize(12), style.TextColor(pal.Muted))
			})

			braunSegmentedTabs(pal, "council-submode", []segTabItem{
				{ID: "council", Label: "智囊推演"},
				{ID: "ghostwrite", Label: "拟笔代写"},
				{ID: "decisions", Label: "决策账本", Count: dueCount, Tone: "amber"},
			}, p.councilSubMode, func(next string) {
				p.councilSubMode = next
				p.bump()
			})
		})

		switch p.councilSubMode {
		case "ghostwrite":
			p.renderGhostwriteView(pal, snap)
		case "decisions":
			p.renderDecisionLedgerView(pal, snap)
		default:
			p.renderCouncilDeliberateView(pal, snap)
		}
	})
}

func (p *Page) renderCouncilDeliberateView(pal theme.Palette, snap pageSnapshot) {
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
	targetRealm := councilResolveRealm(snap.overview.Realms, snap.activeRealmID)
	highSens, guarded := councilRealmPrivacy(targetRealm, snap.activeRealmID)
	if highSens {
		// High-sensitivity realms must never silently enable external LLM forwarding.
		p.councilAllowExternal = false
	}

	// 1. Deliberation Composer Card
	braunCard(pal, "council-composer-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Text("推演议题").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
			braunTag(activeRealmName, nooGold(pal), nooGoldSoft(pal))
			if highSens {
				braunTag("高敏域 · 禁止外发", pal.Red, pal.RedSoft)
			} else if guarded {
				braunTag("敏感保护 · 默认本地/脱敏", pal.Amber, pal.AmberSoft)
			}
			ui.Box().Style(style.Grow(1))
			if currentRun != nil && currentRun.DurationMs > 0 {
				braunMonoBadge(fmt.Sprintf("%dms · %s", currentRun.DurationMs, strings.ToUpper(currentRun.Mode)), pal.Subtle, pal.WellBg)
			}
		})

		// Quick topic suggestion chips
		suggestions := []string{
			"核心架构重构与新需求并行，应该如何守住交付与质量边界？",
			"关键合作伙伴临时变更报价条款，直接拒绝对方还是分阶段谈判？",
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
			for idx, sg := range suggestions {
				sg := sg
				chip := ui.ButtonBase().Key(fmt.Sprintf("council-chip-%d", idx)).
					Style(
						style.Padding(4, 10),
						style.Radius(99),
						style.Background(pal.WellBg),
						style.BorderWidth(1),
						style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						style.Cursor(style.CursorPointer),
					).
					Label(sg)
				chip.Children(func() {
					ui.Text(sg).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})
				chip.OnClick(func() {
					p.councilPromptBuf = sg
					p.setTextVal(sigCouncilPrompt, sg)
				})
			}
		})

		braunTextArea(pal, "council-prompt-input", p.textSig(sigCouncilPrompt), "描述你正在权衡的决策议题、约束条件与备选方案…", 74)

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			if highSens {
				ui.Text("高敏隐私域已禁止外发外部模型，推演默认走本地识海或内网自建安全通道").Style(style.FontSize(11.5), style.TextColor(pal.Red), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
			} else {
				ui.Text("系统将自动召唤「边界审查」「务实推进」「风险挑战」三席围绕你的识海原则辩论").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
				allowLbl := "允许外部模型：关"
				if p.councilAllowExternal {
					allowLbl = "允许外部模型：开"
				}
				braunFilterPill(pal, "council-allow-external-toggle", allowLbl, p.councilAllowExternal).OnClick(func() {
					p.councilAllowExternal = !p.councilAllowExternal
					p.bump()
				})
			}
			localLbl := "仅本地推演"
			llmLbl := "开始推演"
			if snap.busyAction == "council" {
				localLbl = "推演中…"
				llmLbl = "推演中…"
			}
			braunBtn(pal, "council-run-local", "shield", localLbl, toneNeutral, 30).OnClick(func() {
				prompt := strings.TrimSpace(p.textVal(sigCouncilPrompt))
				if snap.busyAction == "" && prompt != "" {
					p.deliberateCouncilWithMode(snap.activeRealmID, prompt, "local", false)
				}
			})
			braunBtn(pal, "council-run-llm", "sparkles", llmLbl, tonePrimary, 30).OnClick(func() {
				prompt := strings.TrimSpace(p.textVal(sigCouncilPrompt))
				if snap.busyAction == "" && prompt != "" {
					allowExternal := !highSens && p.councilAllowExternal
					p.deliberateCouncilWithMode(snap.activeRealmID, prompt, "llm", allowExternal)
				}
			})
		})
	})

	// 2. Active Deliberation Output: Privacy Guard Banner + 3 Debate Seats + Synthesis Decision Card
	if currentRun != nil {
		if currentRun.SecurityBlockedExternal {
			runRealmID := firstNonEmpty(currentRun.RealmID, snap.activeRealmID)
			runRealm := councilResolveRealm(snap.overview.Realms, runRealmID)
			runHighSens, _ := councilRealmPrivacy(runRealm, runRealmID)
			warnAccent := pal.Amber
			if runHighSens {
				warnAccent = pal.Red
			}
			warnText := firstNonEmpty(
				currentRun.SecurityWarning,
				"当前域受敏感隐私策略保护，已自动拦截未脱敏外部模型外发，并降级为本地识海推演。",
			)
			braunAccentCard(pal, "council-guard-banner", warnAccent, func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(3)).Children(func() {
						ui.Text("敏感域外发保护已触发").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(warnAccent))
						ui.Text(warnText).Style(style.FontSize(12), style.TextColor(pal.Ink), style.LineHeight(1.46))
					})
					braunBtn(pal, "council-guard-settings", "shield", "切换内网/脱敏模型", toneNeutral, 28).OnClick(func() {
						if p.store != nil {
							p.store.OpenSettings(state.SettingsTabModels)
						}
					})
					if runHighSens {
						braunTag("高敏域已禁止外发", pal.Red, pal.RedSoft)
					} else {
						runPrompt := currentRun.Prompt
						braunBtn(pal, "council-guard-override", "alert-triangle", "已知晓风险，仅本次允许外发", toneDanger, 28).OnClick(func() {
							if snap.busyAction == "" {
								p.deliberateCouncilWithMode(runRealmID, runPrompt, "llm", true)
							}
						})
					}
				})
			})
		}
		// 3 Seats horizontal row
		if len(currentRun.Seats) > 0 {
			ui.Row().Key("council-seats-row").Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Stretch)).Children(func() {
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

					ui.Column().Key(fmt.Sprintf("council-seat-col-%d", idx)).
						Style(style.Grow(1), style.Basis(0), style.MinWidth(220), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(14, 14, 14, 16), style.Gap(8)).
						Children(func() {
							ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(10), style.Bottom(10), style.Width(3), style.Background(acc), style.Radius(0, 3, 3, 0))
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(seat.Title).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
								if seat.Stance != "" {
									braunTag(seat.Stance, tagFg, tagBg)
								}
							})
							ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
								for _, pt := range seat.Points {
									ui.Text("• "+pt).Style(style.FontSize(12), style.TextColor(pal.Ink), style.LineHeight(1.46))
								}
							})
							if len(seat.CitedPrinciples) > 0 || len(seat.CitedEntities) > 0 {
								ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true), style.Padding(4, 0, 0, 0)).Children(func() {
									for _, pr := range seat.CitedPrinciples {
										braunTag("原则 · "+pr, pal.Subtle, pal.WellBg)
									}
									for _, ent := range seat.CitedEntities {
										braunTag("脉络 · "+ent, pal.Subtle, pal.WellBg)
									}
								})
							}
						})
				}
			})
		}

		// Bottom Synthesis Card (决策建议)
		braunCard(pal, "council-synthesis-card", func() {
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

			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
						ui.Text("决策建议").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
						braunMonoBadge(fmt.Sprintf("原则契合度 %d%%", align), alignCol, alignCol.Alpha(0.14))
					})
					ui.Text("议题："+currentRun.Prompt).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
				ui.Box().Style(style.Width(120), style.NoShrink(true)).Children(func() {
					braunProgressBar(pal, float64(align), alignCol, 7)
				})
			})

			if currentRun.Matrix.Verdict != "" {
				braunAccentCard(pal, "council-verdict-box", nooGold(pal), func() {
					ui.Text(currentRun.Matrix.Verdict).Style(style.FontSize(13), style.FontWeight(620), style.TextColor(pal.Ink), style.LineHeight(1.52))
				})
			}

			if len(currentRun.Matrix.Checklist) > 0 {
				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					ui.Text("执行核对清单").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
					for idx, item := range currentRun.Matrix.Checklist {
						ui.Textf("%d. %s", idx+1, item).Style(style.FontSize(12), style.TextColor(pal.Muted), style.LineHeight(1.45))
					}
				})
			}

			if currentRun.Matrix.ReadyScript != "" {
				ui.Row().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text("建议口径").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(nooGold(pal)))
						ui.Text(currentRun.Matrix.ReadyScript).Style(style.FontSize(12.2), style.TextColor(pal.Ink), style.LineHeight(1.46))
					})
					readyScript := currentRun.Matrix.ReadyScript
					braunBtn(pal, "council-copy-script", "copy", "复制口径", toneNeutral, 28).OnClick(func() {
						copyWithToast(p.store, readyScript, "建议口径")
					})
				})
			}

			// Commit to Decision Ledger row
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(4, 0, 0, 0), style.Wrap(true)).Children(func() {
				ui.Text("回访周期").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
				for _, days := range []int{7, 14, 30} {
					days := days
					braunFilterPill(pal, fmt.Sprintf("council-days-%d", days), fmt.Sprintf("%d 天", days), p.councilReviewDays == days).OnClick(func() {
						p.councilReviewDays = days
						p.bump()
					})
				}
				ui.Box().Style(style.Grow(1))
				runCopy := *currentRun
				braunBtn(pal, "council-commit-dec", "check", fmt.Sprintf("记录决策并设 %d 天回访", p.councilReviewDays), tonePrimary, 30).OnClick(func() {
					stances := make([]string, 0, len(runCopy.Seats))
					for _, s := range runCopy.Seats {
						stances = append(stances, s.Title+":"+s.Stance)
					}
					p.createDecision(api.NoosphereCreateDecisionRequest{
						RealmID:       firstNonEmpty(runCopy.RealmID, snap.activeRealmID),
						Title:         truncateRunes(runCopy.Prompt, 48),
						Verdict:       runCopy.Matrix.Verdict,
						StanceSummary: strings.Join(stances, " / "),
						ReadyScript:   runCopy.Matrix.ReadyScript,
						CouncilRunID:  runCopy.ID,
						ReviewDays:    p.councilReviewDays,
					})
				})
			})
		})
	}

	// 3. Past Council Runs History
	if len(snap.councilRuns) > 0 {
		braunCard(pal, "council-history-card", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text("近期推演记录").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				braunMonoBadge(fmt.Sprintf("%d 条", len(snap.councilRuns)), pal.Muted, pal.WellBg)
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				for i, run := range snap.councilRuns {
					if i >= 6 {
						break
					}
					run := run
					selected := currentRun != nil && currentRun.ID == run.ID
					rowAttrs := []style.Attr{
						style.Width(style.Fill),
						style.Padding(9, 12),
						style.Radius(9),
						style.Align(style.Center),
						style.Gap(8),
						style.Cursor(style.CursorPointer),
						style.BorderWidth(1),
					}
					if selected {
						rowAttrs = append(rowAttrs, style.Background(nooGoldSoft(pal)), style.BorderColor(nooGold(pal).Alpha(0.55)))
					} else {
						rowAttrs = append(rowAttrs, style.Background(pal.WellBg), style.BorderColor(pal.Border), style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
					}
					row := ui.ButtonBase().Key("council-hist-" + run.ID).Style(rowAttrs...).Label(run.Prompt)
					row.Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text(run.Prompt).Style(style.FontSize(12.5), style.FontWeight(630), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
							if run.Matrix.Verdict != "" {
								ui.Text(run.Matrix.Verdict).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
						})
						if run.Matrix.AlignmentScore > 0 {
							braunMonoBadge(fmt.Sprintf("%d%%", run.Matrix.AlignmentScore), pal.Emerald, pal.EmeraldSoft)
						}
						if run.CreatedAt != "" {
							ui.Text(formatCompactTime(run.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.NoShrink(true))
						}
					})
					row.OnClick(func() {
						p.councilSelectedRunID = run.ID
						p.councilPromptBuf = run.Prompt
						p.setTextVal(sigCouncilPrompt, run.Prompt)
						p.bump()
					})
				}
			})
		})
	}
}

func (p *Page) renderGhostwriteView(pal theme.Palette, snap pageSnapshot) {
	// 1. Style DNA Summary Strip (matching CouncilSpace.tsx)
	dna := snap.styleDNA
	braunCard(pal, "gw-style-dna-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			ui.Text("表达指纹 · STYLE DNA").Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(nooGold(pal)), style.SingleLine(true))
			core := strings.TrimSpace(dna.CoreStyle)
			if core == "" {
				core = firstNonEmpty(snap.overview.Identity.VoiceStyle, "简洁克制、结论先行、事实驱动")
			}
			ui.Text(core).Style(style.FontSize(12.5), style.FontWeight(620), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
			if dna.AvgSentenceChars > 0 {
				braunMonoBadge(fmt.Sprintf("均句 %d 字", dna.AvgSentenceChars), pal.Muted, pal.WellBg)
			}
			if dna.SampledUtterances > 0 {
				braunMonoBadge(fmt.Sprintf("%d 条语料", dna.SampledUtterances), pal.Subtle, pal.WellBg)
			}
		})
		if len(dna.SignaturePhrases) > 0 || len(dna.ForbiddenCliches) > 0 {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
				for i, sp := range dna.SignaturePhrases {
					if i >= 4 {
						break
					}
					braunTag("偏好："+sp, pal.Emerald, pal.EmeraldSoft)
				}
				for i, fc := range dna.ForbiddenCliches {
					if i >= 3 {
						break
					}
					braunTag("避讳："+fc, pal.Red, pal.RedSoft)
				}
			})
		}
	})

	// 2. Ghostwrite Composer Card
	braunCard(pal, "gw-composer-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text("拟笔代写").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
				ui.Text("结合目标人物关系、历史承诺与你的表达风格，一次生成直截了当 / 委婉周全 / 坚定立场 3 版草稿").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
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
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Text("快捷选人").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle), style.NoShrink(true))
				for i, ent := range people {
					if i >= 6 {
						break
					}
					ent := ent
					active := p.gwTargetEntID == ent.ID
					braunFilterPill(pal, "gw-ent-"+ent.ID, ent.Name, active).OnClick(func() {
						if active {
							p.gwTargetEntID = ""
						} else {
							p.gwTargetEntID = ent.ID
							p.gwTargetName = ent.Name
							p.setTextVal(sigGWTargetName, ent.Name)
						}
						p.bump()
					})
				}
			})
		}

		// Target name + Audience Role + Channel
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Width(210), style.Gap(4)).Children(func() {
				ui.Text("沟通对象").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle))
				braunInput(pal, "gw-target-name", p.textSig(sigGWTargetName), "称呼或姓名（如：陈总 / 王工）")
			})
			ui.Column().Style(style.Grow(1), style.MinWidth(260), style.Gap(4)).Children(func() {
				ui.Text("对象关系").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle))
				roles := []string{"auto", "leadership", "team", "peer", "vendor", "familiar"}
				ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Wrap(true)).Children(func() {
					for _, r := range roles {
						r := r
						braunFilterPill(pal, "gw-role-"+r, ghostwriteRoleLabel(r), p.gwRole == r).OnClick(func() {
							p.gwRole = r
							p.bump()
						})
					}
				})
			})
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
			ui.Text("沟通渠道").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle))
			channels := []string{"wechat", "dingtalk", "email", "meeting"}
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
				for _, ch := range channels {
					ch := ch
					braunFilterPill(pal, "gw-ch-"+ch, ghostwriteChannelLabel(ch), p.gwChannel == ch).OnClick(func() {
						p.gwChannel = ch
						p.bump()
					})
				}
			})
		})

		braunTextArea(pal, "gw-intent-input", p.textSig(sigGWIntent), "写出你的核心意图、不能退让的底线，以及希望对方明确答复的事项…", 74)

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("自动套用当前领域的表达原则与个人红线").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.Grow(1))
			genLbl := "生成 3 版草稿"
			if snap.busyAction == "ghostwrite" {
				genLbl = "拟稿中…"
			}
			braunBtn(pal, "gw-submit", "sparkles", genLbl, tonePrimary, 30).OnClick(func() {
				intent := strings.TrimSpace(p.textVal(sigGWIntent))
				if snap.busyAction == "" && intent != "" {
					p.runGhostwrite(api.NoosphereGhostwriteRequest{
						RealmID:        snap.activeRealmID,
						TargetEntityID: p.gwTargetEntID,
						TargetName:     strings.TrimSpace(p.textVal(sigGWTargetName)),
						AudienceRole:   p.gwRole,
						Channel:        p.gwChannel,
						Intent:         intent,
					})
				}
			})
		})
	})

	// 3. Generated Draft Output
	if snap.ghostwriteResult != nil && len(snap.ghostwriteResult.Variants) > 0 {
		gw := snap.ghostwriteResult
		braunCard(pal, "gw-output-card", func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				ui.Text("拟稿结果").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
				if gw.TargetName != "" {
					braunTag("致 "+gw.TargetName, pal.Blue, pal.BlueSoft)
				}
				if gw.RoleLabel != "" {
					braunTag(gw.RoleLabel, nooGold(pal), nooGoldSoft(pal))
				}
				ui.Box().Style(style.Grow(1))
				if gw.StyleNotes != "" {
					ui.Text(gw.StyleNotes).Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
				}
			})

			if len(gw.TriggeredRedlines) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
					for _, rl := range gw.TriggeredRedlines {
						braunTag("触发红线 · "+rl, pal.Red, pal.RedSoft)
					}
				})
			}

			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Stretch)).Children(func() {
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

					ui.Column().Key(fmt.Sprintf("gw-var-%d", idx)).
						Style(style.Grow(1), style.Basis(0), style.MinWidth(220), style.Radius(11), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Padding(12, 12, 12, 15), style.Gap(8)).
						Children(func() {
							ui.Box().Style(style.Position(style.Absolute), style.Left(0), style.Top(8), style.Bottom(8), style.Width(3), style.Background(acc), style.Radius(0, 3, 3, 0))
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(label).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
								braunBtn(pal, fmt.Sprintf("gw-copy-%d", idx), "copy", "复制", toneNeutral, 24).OnClick(func() {
									copyWithToast(p.store, v.Content, "「"+label+"」草稿")
								})
							})
							ui.Text(v.Content).Style(style.FontSize(12.2), style.TextColor(pal.Ink), style.LineHeight(1.52))
						})
				}
			})
		})
	}
}

func (p *Page) renderDecisionLedgerView(pal theme.Palette, snap pageSnapshot) {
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
	braunCard(pal, "dec-ledger-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10), style.Wrap(true)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(220), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text("决策账本").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
					if snap.decisions.Stats.AccuracyRate > 0 {
						braunMonoBadge(fmt.Sprintf("复盘吻合度 %.0f%%", normalizeSyncPct(snap.decisions.Stats.AccuracyRate)), pal.Emerald, pal.EmeraldSoft)
					}
					braunMonoBadge(fmt.Sprintf("共 %d 条 · 待复盘 %d", len(items), pendingCount), pal.Muted, pal.WellBg)
				})
				ui.Text("每项关键决定都设回访日，用事后结果反哺你的识海原则与推演精度").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
			})

			newLbl := "记录新决策"
			if p.showAddDecision {
				newLbl = "收起表单"
			}
			braunBtn(pal, "dec-new-toggle", "plus", newLbl, tonePrimary, 28).OnClick(func() {
				p.showAddDecision = !p.showAddDecision
				p.bump()
			})
		})

		// Filter pills: 全部 / 待复盘 / 已闭环
		braunSegmentedTabs(pal, "dec-filter", []segTabItem{
			{ID: "all", Label: "全部", Count: len(items)},
			{ID: "pending", Label: "待复盘", Count: pendingCount, Tone: "amber"},
			{ID: "closed", Label: "已闭环", Count: closedCount},
		}, p.decFilter, func(next string) {
			p.decFilter = next
			p.bump()
		})

		// Inline Create Decision Form
		if p.showAddDecision {
			braunSubCard(pal, "dec-create-form", func() {
				braunInput(pal, "dec-title", p.textSig(sigDecTitle), "决策标题（如：放弃外包方案，核心模块团队自研）")
				braunTextArea(pal, "dec-verdict", p.textSig(sigDecVerdict), "决策结论、关键前提与权衡依据…", 60)
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Wrap(true)).Children(func() {
					ui.Text("回访周期").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
					for _, days := range []int{7, 14, 30} {
						days := days
						braunFilterPill(pal, fmt.Sprintf("dec-days-%d", days), fmt.Sprintf("%d 天后复盘", days), p.decReviewDays == days).OnClick(func() {
							p.decReviewDays = days
							p.bump()
						})
					}
					ui.Box().Style(style.Grow(1))
					braunBtn(pal, "dec-cancel", "", "取消", toneNeutral, 28).OnClick(func() {
						p.showAddDecision = false
						p.bump()
					})
					braunBtn(pal, "dec-save", "check", "保存决策", tonePrimary, 28).OnClick(func() {
						title := strings.TrimSpace(p.textVal(sigDecTitle))
						if title != "" {
							p.createDecision(api.NoosphereCreateDecisionRequest{
								RealmID:    snap.activeRealmID,
								Title:      title,
								Verdict:    strings.TrimSpace(p.textVal(sigDecVerdict)),
								ReviewDays: p.decReviewDays,
							})
						}
					})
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
			ui.Box().
				Style(style.Width(style.Fill), style.Padding(22, 14), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					ui.Text("当前筛选下暂无决策记录，可在「智囊推演」生成后一键记入，或点击右上角「记录新决策」。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
				})
			return
		}

		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			for _, d := range filtered {
				d := d
				outLbl, outFg, outBg := decisionOutcomeMeta(pal, d.Outcome)
				isPending := d.Outcome == "" || d.Outcome == "pending"
				calibrating := p.calibrateTargetID == d.ID

				braunAccentCard(pal, "dec-item-"+d.ID, outFg, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text(d.Title).Style(style.FontSize(13.5), style.FontWeight(660), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
						braunTag(outLbl, outFg, outBg)
						if d.ReviewDueAt != "" {
							braunMonoBadge("回访 "+formatCompactTime(d.ReviewDueAt), pal.Subtle, pal.WellBg)
						}
					})

					if d.Verdict != "" {
						ui.Text(d.Verdict).Style(style.FontSize(12.2), style.TextColor(pal.Ink), style.LineHeight(1.48))
					}
					if d.StanceSummary != "" {
						ui.Text("多席立场："+d.StanceSummary).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
					}
					if d.Lesson != "" {
						ui.Box().Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
							ui.Text("复盘沉淀："+d.Lesson).Style(style.FontSize(11.8), style.TextColor(pal.Ink), style.LineHeight(1.44))
						})
					}

					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
						if isPending || calibrating {
							lbl := "开始复盘"
							if calibrating {
								lbl = "收起复盘"
							}
							braunBtn(pal, "dec-cal-toggle-"+d.ID, "edit", lbl, toneNeutral, 26).OnClick(func() {
								if calibrating {
									p.calibrateTargetID = ""
								} else {
									p.calibrateTargetID = d.ID
									p.calibrateLessonBuf = d.Lesson
									p.setTextVal(sigCalibrateLesson, d.Lesson)
								}
								p.bump()
							})
						}
						if d.ReadyScript != "" {
							braunBtn(pal, "dec-copy-script-"+d.ID, "copy", "复制口径", toneGhost, 26).OnClick(func() {
								copyWithToast(p.store, d.ReadyScript, "决策口径")
							})
						}
					})

					if calibrating {
						ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(6, 0, 0, 0)).Children(func() {
							braunTextArea(pal, "dec-lesson-"+d.ID, p.textSig(sigCalibrateLesson), "记录事后复盘经验、偏差原因或需修订的原则…", 54)
							ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
								braunBtn(pal, "dec-out-acc-"+d.ID, "check", "判断准确", toneSuccess, 26).OnClick(func() {
									p.calibrateDecision(d.ID, "accurate", strings.TrimSpace(p.textVal(sigCalibrateLesson)), snap.activeRealmID)
								})
								braunBtn(pal, "dec-out-part-"+d.ID, "alert-triangle", "部分偏差", toneNeutral, 26).OnClick(func() {
									p.calibrateDecision(d.ID, "partial", strings.TrimSpace(p.textVal(sigCalibrateLesson)), snap.activeRealmID)
								})
								braunBtn(pal, "dec-out-reg-"+d.ID, "x", "事后反悔", toneDanger, 26).OnClick(func() {
									p.calibrateDecision(d.ID, "regret", strings.TrimSpace(p.textVal(sigCalibrateLesson)), snap.activeRealmID)
								})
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

// councilResolveRealm resolves the target Realm matching backend DeliberateCouncil defaults.
func councilResolveRealm(realms []api.NoosphereRealm, activeRealmID string) *api.NoosphereRealm {
	targetID := strings.TrimSpace(activeRealmID)
	if targetID == "" {
		targetID = "realm_work"
	}
	for i := range realms {
		if realms[i].ID == targetID {
			cp := realms[i]
			return &cp
		}
	}
	return nil
}

// councilRealmPrivacy classifies whether a realm is high-sensitivity (external LLM prohibited)
// or guarded (work/strict/company realm requiring explicit user authorization for external LLM).
func councilRealmPrivacy(rm *api.NoosphereRealm, activeRealmID string) (highSensitivity bool, guarded bool) {
	if rm != nil {
		if strings.EqualFold(strings.TrimSpace(rm.Sensitivity), "high") {
			return true, true
		}
		if strings.EqualFold(strings.TrimSpace(rm.Isolation), "strict") {
			guarded = true
		}
		if rm.ID == "realm_work" || strings.EqualFold(strings.TrimSpace(rm.Slug), "work") {
			guarded = true
		}
		for _, tag := range rm.ProjectTags {
			if strings.TrimSpace(tag) == "公司" {
				guarded = true
				break
			}
		}
		return false, guarded
	}
	if strings.TrimSpace(activeRealmID) == "" || activeRealmID == "realm_work" {
		return false, true
	}
	return false, false
}

// --- Async Council & Ghostwrite Actions ---

func (p *Page) deliberateCouncil(realmID, prompt string) {
	p.deliberateCouncilWithMode(realmID, prompt, "local", false)
}

func (p *Page) deliberateCouncilWithMode(realmID, prompt, mode string, allowExternal bool) {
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
		p.notifyUI()
		return
	}
	p.mu.Lock()
	p.busyAction = "council"
	p.mu.Unlock()
	p.notifyUI()
	go func() {
		ctx, cancel := aiLongCtx()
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
			if run.SecurityBlockedExternal {
				p.store.PushToast("已触发敏感域保护：自动降级为本地识海推演", state.ToastWarning, 3500*time.Millisecond)
			} else {
				p.store.PushToast("智囊推演完成", state.ToastSuccess, 2500*time.Millisecond)
			}
		}
		p.notifyUI()
	}()
}

func (p *Page) runGhostwrite(req api.NoosphereGhostwriteRequest) {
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
		p.notifyUI()
		return
	}
	p.mu.Lock()
	p.busyAction = "ghostwrite"
	p.mu.Unlock()
	p.notifyUI()
	go func() {
		ctx, cancel := aiLongCtx()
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
		p.notifyUI()
	}()
}
