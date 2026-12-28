package noosphere

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderPulseTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunEditorialScroll(c, pal, "pulse-scroll", 1180, func() {
		// Top Hero Bento: Left Calibration/Identity Card + Right Pre-meeting Briefing Card
		ui.Row(c.Key("pulse-hero-bento")).
			FillWidth().
			Gap(14).
			AlignItems(ui.Stretch).
			Children(func() {
				ui.Column(c).Grow(55).Basis(0).MinWidth(380).Children(func() {
					p.renderPulseCalibrationHero(c, pal, snap, svc)
				})
				ui.Column(c).Grow(45).Basis(0).MinWidth(320).Children(func() {
					p.renderPulseBriefingCard(c, pal, snap, svc)
				})
			})

		// Main 2-column Workspace: Left (Open Loops + Schedule Radar + Live Sessions), Right (Proposals + PreFlight + Quick Capture + Mirror)
		ui.Row(c.Key("pulse-main-grid")).
			FillWidth().
			Gap(14).
			AlignItems(ui.Start).
			Children(func() {
				ui.Column(c).Grow(56).Basis(0).MinWidth(380).Gap(14).Children(func() {
					p.renderPulseOpenLoopsCard(c, pal, snap, svc)
					p.renderPulseScheduleRadarCard(c, pal, snap)
					if len(snap.overview.LiveSessions) > 0 {
						p.renderPulseLiveSessionsCard(c, pal, snap)
					}
				})
				ui.Column(c).Grow(44).Basis(0).MinWidth(320).Gap(14).Children(func() {
					p.renderPulseProposalsCard(c, pal, snap, svc)
					p.renderPulsePreFlightPreviewCard(c, pal, snap, svc)
					p.renderPulseCaptureCard(c, pal, snap, svc)
					p.renderPulseMirrorCard(c, pal, snap, svc)
				})
			})
	})
}

func (p *Page) renderPulseCalibrationHero(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	id := snap.overview.Identity
	displayName := strings.TrimSpace(id.OwnerName)
	if displayName == "" {
		displayName = strings.TrimSpace(id.Name)
	}
	if displayName == "" {
		displayName = "识海主理人"
	}
	tagline := strings.TrimSpace(id.Tagline)
	if tagline == "" {
		tagline = strings.TrimSpace(id.Role)
	}
	if tagline == "" {
		tagline = "融合个人原则、脉络实体与决策复盘的认知底座"
	}

	entCount := max(snap.overview.Stats.EntityCount, len(snap.overview.Entities))
	prCount := max(snap.overview.Stats.PrincipleCount, len(snap.overview.Principles))
	memCount := max(snap.overview.Stats.MemoryCount, len(snap.overview.Memories))
	pendingCount := countPendingProposals(snap.overview)

	// Compute sync / calibration score matching PulseSpace.tsx
	calibrated := snap.decisions.Stats.CalibratedCount
	if calibrated == 0 {
		calibrated = snap.decisions.Stats.AccurateCount + snap.decisions.Stats.PartialCount + snap.decisions.Stats.RegretCount
	}
	gaugeLabel := "识海同步度"
	gaugeSub := fmt.Sprintf("融合 %d 记忆 · %d 原则", memCount, prCount)
	scorePct := 38.0 + float64(min(entCount, 12))*2.0 + float64(min(prCount, 10))*2.5 + float64(min(memCount, 18))*1.2
	if scorePct > 98 {
		scorePct = 98
	}
	if calibrated > 0 && snap.decisions.Stats.AccuracyRate > 0 {
		scorePct = normalizeSyncPct(snap.decisions.Stats.AccuracyRate)
		gaugeLabel = "决策吻合度"
		gaugeSub = fmt.Sprintf("已复盘 %d 条决策", calibrated)
	}
	syncSub := "稳态运转"
	if pendingCount > 0 {
		syncSub = fmt.Sprintf("%d 待审", pendingCount)
	}

	braunCard(c, pal, "pulse-hero-card", func() {
		// Header row: owner identity + actions
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, gaugeLabel).FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					braunTag(c, displayName, nooGold(pal), nooGoldSoft(pal))
				})
				ui.Text(c, tagline).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})

			if braunBtn(c, pal, "pulse-goto-council", "compass", "发起推演", tonePrimary, 28).Clicked() {
				p.councilSubMode = "council"
				p.SetTab(state.NoosphereTabCouncil)
			}
			if braunBtn(c, pal, "pulse-goto-decisions", "history", "决策回访", toneNeutral, 28).Clicked() {
				p.councilSubMode = "decisions"
				p.SetTab(state.NoosphereTabCouncil)
			}
			editLabel := "编辑画像"
			if p.editingIdentity {
				editLabel = "收起"
			}
			if braunBtn(c, pal, "pulse-edit-id", "edit", editLabel, toneGhost, 28).Clicked() {
				p.editingIdentity = !p.editingIdentity
				if p.editingIdentity {
					p.idNameBuf = id.Name
					p.idOwnerBuf = id.OwnerName
					p.idRoleBuf = id.Role
					p.idTaglineBuf = id.Tagline
					p.idBioBuf = id.Bio
					p.idVoiceBuf = id.VoiceStyle
				}
			}
		})

		// Center Dial + Realm vitality + Stat cells
		ui.Row(c).FillWidth().Gap(18).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Center().Gap(4).Shrink(0).Children(func() {
				braunSyncGauge(c, pal, scorePct, 118)
				ui.Text(c, gaugeSub).FontSize(10.5).TextColor(pal.Muted).SingleLine()
				braunMonoBadge(c, syncSub, pal.Subtle, pal.WellBg)
			})

			ui.Column(c).Grow(1).MinWidth(0).Gap(10).Children(func() {
				// Realm vitality bars
				if len(snap.overview.Realms) > 0 {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						limit := min(len(snap.overview.Realms), 3)
						for i := 0; i < limit; i++ {
							rm := snap.overview.Realms[i]
							acc := realmAccentColor(pal, rm, i)
							rmEnts := 0
							for _, e := range snap.overview.Entities {
								if e.RealmID == rm.ID {
									rmEnts++
								}
							}
							rmMems := 0
							for _, m := range snap.overview.Memories {
								if m.RealmID == rm.ID {
									rmMems++
								}
							}
							ratio := 25.0 + float64(rmEnts+rmMems)*12.0
							if ratio > 96 {
								ratio = 96
							}
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								theme.StatusDot(c, acc, 6)
								ui.Text(c, rm.Name).FontSize(11.5).FontWeight(580).TextColor(pal.Ink).Width(68).SingleLine().Ellipsis("…")
								ui.Box(c).Grow(1).Children(func() {
									braunProgressBar(c, pal, ratio, acc, 5)
								})
								ui.Text(c, fmt.Sprintf("%d节点 · %d记忆", rmEnts, rmMems)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Shrink(0)
							})
						}
					})
				}

				// 3 Stat Tiles: 节点 / 原则 / 记忆
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					renderHeroMetric := func(key, label string, val int, targetTab string) {
						tile := ui.ButtonBase(c.Key(key)).
							Grow(1).
							Basis(0).
							Padding(8, 10).
							Radius(9).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Cursor(ui.CursorPointer).
							Label(label)
						if tile.Hovered() {
							tile.Background(pal.CardHover).Border(1, pal.BorderStrong)
						}
						tile.Children(func() {
							ui.Column(c).FillWidth().Gap(2).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", val)).Font("monospace").FontSize(17).FontWeight(700).TextColor(pal.Ink).SingleLine()
								ui.Text(c, label).FontSize(11).TextColor(pal.Muted).SingleLine()
							})
						})
						if tile.Clicked() && targetTab != "" {
							p.SetTab(targetTab)
						}
					}
					renderHeroMetric("hero-stat-ent", "脉络节点", entCount, state.NoosphereTabConstellation)
					renderHeroMetric("hero-stat-pr", "核心原则", prCount, state.NoosphereTabCodex)
					renderHeroMetric("hero-stat-mem", "识海记忆", memCount, state.NoosphereTabCodex)
				})
			})
		})

		// Inline identity editor when opened
		if p.editingIdentity {
			braunSubCard(c, pal, "pulse-id-editor", func() {
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "称呼").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "id-owner", &p.idOwnerBuf, "你的称呼")
					})
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "分身名").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "id-name", &p.idNameBuf, "识海 / 数字分身名称")
					})
				})
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "角色定位").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "id-role", &p.idRoleBuf, "如：技术架构师 / 产品负责人")
					})
					ui.Column(c).Grow(1).Gap(4).Children(func() {
						ui.Text(c, "表达风格").FontSize(11).TextColor(pal.Subtle)
						braunInput(c, pal, "id-voice", &p.idVoiceBuf, "如：简洁直给、结论先行")
					})
				})
				braunInput(c, pal, "id-tagline", &p.idTaglineBuf, "一句座右铭或长期主线…")
				braunTextArea(c, pal, "id-bio", &p.idBioBuf, "长期背景与决策偏好简介…", 52)
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if braunBtn(c, pal, "id-cancel", "", "取消", toneNeutral, 28).Clicked() {
						p.editingIdentity = false
					}
					if braunBtn(c, pal, "id-save", "check", "保存画像", tonePrimary, 28).Clicked() {
						updated := id
						updated.Name = strings.TrimSpace(p.idNameBuf)
						updated.OwnerName = strings.TrimSpace(p.idOwnerBuf)
						updated.Role = strings.TrimSpace(p.idRoleBuf)
						updated.Tagline = strings.TrimSpace(p.idTaglineBuf)
						updated.Bio = strings.TrimSpace(p.idBioBuf)
						updated.VoiceStyle = strings.TrimSpace(p.idVoiceBuf)
						p.saveIdentity(updated, svc)
						p.editingIdentity = false
					}
				})
			})
		}
	}).Grow(1)
}

func (p *Page) renderPulseBriefingCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "pulse-briefing-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "会前简报").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "晨报 · 晚报 · 会议前一键梳理关键人物、承诺与红线").FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})
			if braunBtn(c, pal, "pulse-br-morning", "sun", "晨报", toneNeutral, 26).Clicked() && snap.busyAction == "" {
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "morning",
				}, svc)
			}
			if braunBtn(c, pal, "pulse-br-evening", "moon", "晚报", toneNeutral, 26).Clicked() && snap.busyAction == "" {
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "evening",
				}, svc)
			}
		})

		// Topic input + generate button
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunInput(c, pal, "pulse-br-topic", &p.briefingTopicBuf, "输入会议主题或对象（如：Q3 产品评审）…")
			})
			genLbl := "生成简报"
			if snap.busyAction == "briefing" {
				genLbl = "生成中…"
			}
			if braunBtn(c, pal, "pulse-br-gen", "sparkles", genLbl, tonePrimary, 30).Clicked() && snap.busyAction == "" {
				topic := strings.TrimSpace(p.briefingTopicBuf)
				kind := "pre_meeting"
				if topic == "" {
					kind = "morning"
				}
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    kind,
					Topic:   topic,
				}, svc)
			}
		})

		// Active Briefing Preview
		if len(snap.briefings) == 0 {
			ui.Column(c).
				FillWidth().
				Grow(1).
				Center().
				Padding(18, 12).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Gap(4).
				Children(func() {
					ui.Text(c, "尚无最新简报").FontSize(12.5).FontWeight(600).TextColor(pal.Muted)
					ui.Text(c, "点击「晨报 / 晚报」或输入主题生成会前简报").FontSize(11.5).TextColor(pal.Subtle)
				})
			return
		}

		br := snap.briefings[0]
		braunSubCard(c, pal, "pulse-br-latest-"+br.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				kLbl := "会前简报"
				switch br.Kind {
				case "morning":
					kLbl = "今日晨报"
				case "evening":
					kLbl = "今日晚报"
				}
				braunTag(c, kLbl, nooGold(pal), nooGoldSoft(pal))
				ui.Text(c, br.Title).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
				if br.GeneratedAt != "" {
					ui.Text(c, formatCompactTime(br.GeneratedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Shrink(0)
				}
			})
			if br.Summary != "" {
				ui.Text(c, br.Summary).FontSize(12).TextColor(pal.Ink).LineHeight(1.45)
			}
			// Key bullets preview (KeyPeople / OpenLoops / Redlines)
			if len(br.KeyPeople) > 0 || len(br.Redlines) > 0 {
				ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
					for i, kp := range br.KeyPeople {
						if i >= 2 {
							break
						}
						braunTag(c, "人物 · "+kp.Label, pal.Blue, pal.BlueSoft)
					}
					for i, rl := range br.Redlines {
						if i >= 2 {
							break
						}
						braunTag(c, "红线 · "+rl.Label, pal.Red, pal.RedSoft)
					}
				})
			}
			if br.OpeningScript != "" {
				ui.Row(c).
					FillWidth().
					Padding(7, 10).
					Radius(8).
					Background(pal.CardBg).
					Border(1, pal.Border).
					AlignItems(ui.Center).
					Gap(8).
					Children(func() {
						ui.Text(c, "开场口径："+br.OpeningScript).FontSize(11.5).TextColor(pal.Muted).Grow(1).LineHeight(1.4)
						if braunBtn(c, pal, "pulse-br-copy", "copy", "复制", toneGhost, 24).Clicked() {
							copyWithToast(c, p.store, br.OpeningScript, "开场口径")
						}
					})
			}
		})
	})
}

func (p *Page) renderPulseOpenLoopsCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	if p.pulseLoopTab == "" {
		p.pulseLoopTab = "owed_to_me"
	}
	owed := snap.loops.OwedToMe
	mine := snap.loops.MyCommitments
	stalled := snap.loops.StalledLoops
	delegated := snap.loops.DelegatedLoops
	totalLoops := len(owed) + len(mine) + len(stalled) + len(delegated)

	braunCard(c, pal, "pulse-loops-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "承诺追踪").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if totalLoops > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 项开放", totalLoops), pal.Orange, pal.OrangeSoft)
					}
				})
				ui.Text(c, "把别人欠你、你欠别人、停滞超过期限与已委派的事项拉成闭环").FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})
		})

		// Exact 4 Open Loop tabs: 别人欠我 / 我欠别人 / 停滞循环 / 委派跟进
		braunSegmentedTabs(c, pal, "pulse-loop-tab", []segTabItem{
			{ID: "owed_to_me", Label: "别人欠我", Count: len(owed)},
			{ID: "my_commitments", Label: "我欠别人", Count: len(mine)},
			{ID: "stalled_loops", Label: "停滞循环", Count: len(stalled), Tone: "amber"},
			{ID: "delegated_loops", Label: "委派跟进", Count: len(delegated)},
		}, p.pulseLoopTab, func(next string) {
			p.pulseLoopTab = next
		})

		var activeItems []api.NoosphereOpenLoop
		var emptyText string
		switch p.pulseLoopTab {
		case "my_commitments":
			activeItems = mine
			emptyText = "暂无我欠别人的待交付承诺，继续保持轻装上阵。"
		case "stalled_loops":
			activeItems = stalled
			emptyText = "当前没有停滞循环，所有推进中的事项节律正常。"
		case "delegated_loops":
			activeItems = delegated
			emptyText = "暂无委派跟进事项；把无需亲自催办的事项转入委派即可在此知情。"
		default:
			activeItems = owed
			emptyText = "暂无别人欠我的未决交付项。"
		}

		if len(activeItems) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(18, 14).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					ui.Text(c, emptyText).FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(9).Children(func() {
			for i, lp := range activeItems {
				if i >= 8 {
					break
				}
				lp := lp
				accent := pal.Blue
				if lp.Severity == "high" || lp.OverdueDays > 0 {
					accent = pal.Red
				} else if lp.Severity == "medium" || lp.StalledDays >= 3 {
					accent = pal.Amber
				}

				braunAccentCard(c, pal, "pulse-loop-"+lp.ID, accent, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, lp.Title).FontSize(13).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if lp.OverdueDays > 0 {
							braunTag(c, fmt.Sprintf("逾期 %d 天", lp.OverdueDays), pal.Red, pal.RedSoft)
						} else if lp.StalledDays > 0 {
							braunTag(c, fmt.Sprintf("停滞 %d 天", lp.StalledDays), pal.Amber, pal.AmberSoft)
						} else if lp.StatusLabel != "" {
							braunTag(c, lp.StatusLabel, pal.Muted, pal.WellBg)
						}
					})

					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
						if lp.Counterparty != "" {
							ui.Text(c, "对象："+lp.Counterparty).FontSize(11.5).TextColor(pal.Muted).SingleLine()
						}
						if lp.DueDate != "" {
							ui.Text(c, "截止："+lp.DueDate).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine()
						}
						if lp.MeetingTitle != "" {
							ui.Text(c, "来源："+lp.MeetingTitle).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						}
					})

					if lp.Context != "" {
						ui.Text(c, lp.Context).FontSize(12).TextColor(pal.Muted).LineHeight(1.4)
					}

					// Draft nudge box if already drafted
					nudgeText := p.pulseNudgeDrafts[lp.ID]
					if nudgeText == "" {
						nudgeText = lp.DraftNudge
					}
					if nudgeText != "" {
						ui.Row(c).
							FillWidth().
							Padding(7, 10).
							Radius(7).
							Background(pal.CardBg).
							Border(1, pal.Border).
							AlignItems(ui.Center).
							Gap(8).
							Children(func() {
								ui.Text(c, "催办草稿："+nudgeText).FontSize(11.5).TextColor(pal.Ink).Grow(1).LineHeight(1.4)
								if braunBtn(c, pal, "loop-copy-"+lp.ID, "copy", "复制", toneGhost, 24).Clicked() {
									copyWithToast(c, p.store, nudgeText, "催办草稿")
								}
							})
					}

					// Action bar
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						if p.pulseLoopTab != "delegated_loops" {
							if braunBtn(c, pal, "loop-nudge-"+lp.ID, "paper-plane", "起草催办", toneNeutral, 26).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "draft_nudge",
								}, svc)
							}
							if braunBtn(c, pal, "loop-delegate-"+lp.ID, "branch", "委派跟进", toneNeutral, 26).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "delegate",
								}, svc)
							}
						} else {
							if braunBtn(c, pal, "loop-restore-"+lp.ID, "rotate-ccw", "恢复跟进", toneNeutral, 26).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "restore",
								}, svc)
							}
						}
						if braunBtn(c, pal, "loop-close-"+lp.ID, "check", "标记闭环", toneSuccess, 26).Clicked() {
							p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
								LoopID:  lp.ID,
								RealmID: lp.RealmID,
								Action:  "close",
							}, svc)
						}
						if lp.EntityID != "" {
							if braunBtn(c, pal, "loop-ent-"+lp.ID, "orbit", "定位脉络", toneGhost, 26).Clicked() {
								p.constSelectedID = lp.EntityID
								p.constInspectorOpen = true
								p.SetTab(state.NoosphereTabConstellation)
							}
						}
					})
				})
			}
		})
	})
}

func (p *Page) renderPulseProposalsCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	pending := make([]api.NoosphereProposal, 0)
	for _, pr := range snap.overview.Proposals {
		if pr.Status == "" || pr.Status == "pending" {
			pending = append(pending, pr)
		}
	}

	braunCard(c, pal, "pulse-proposals-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "待确认记忆").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if len(pending) > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 待审", len(pending)), pal.Orange, pal.OrangeSoft)
					}
				})
				ui.Text(c, "由近期会议与对话提取，确认后收入识海").FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
			})

			dreamLbl := "立即整理"
			if snap.busyAction == "dream" {
				dreamLbl = "整理中…"
			}
			if braunBtn(c, pal, "pulse-run-dream", "sparkles", dreamLbl, toneGhost, 26).Clicked() && snap.busyAction == "" {
				p.runDream(snap.activeRealmID, svc)
			}
		})

		if len(pending) > 1 {
			ui.Row(c).FillWidth().Gap(6).Children(func() {
				if braunBtn(c, pal, "prop-accept-all", "check", fmt.Sprintf("全部收入 (%d)", len(pending)), toneSuccess, 26).Clicked() {
					p.batchResolveProposals(snap.activeRealmID, "accept", svc)
				}
				if braunBtn(c, pal, "prop-dismiss-all", "x", "全部略过", toneNeutral, 26).Clicked() {
					p.batchResolveProposals(snap.activeRealmID, "dismiss", svc)
				}
			})
		}

		if len(pending) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(16, 12).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					ui.Text(c, "暂无待确认记忆，点击右上角「同步记忆」可随时抽取新洞察。").FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, pr := range pending {
				if i >= 6 {
					break
				}
				pr := pr
				editing := p.editPropID == pr.ID
				braunSubCard(c, pal, "prop-"+pr.ID, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						braunTag(c, proposalKindLabel(pr.Kind), pal.Violet, pal.VioletSoft)
						if pct := formatConfidencePct(pr.Confidence); pct != "" {
							braunMonoBadge(c, pct, pal.Subtle, pal.WellBg)
						}
						ui.Box(c).Grow(1)
						if pr.RealmID != "" {
							ui.Text(c, realmDisplayName(snap.overview.Realms, pr.RealmID)).FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						} else if pr.CreatedAt != "" {
							ui.Text(c, formatCompactTime(pr.CreatedAt)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
						}
					})

					if editing {
						braunInput(c, pal, "prop-edit-title-"+pr.ID, &p.editPropTitle, "提案标题")
						braunTextArea(c, pal, "prop-edit-sum-"+pr.ID, &p.editPropSummary, "提案摘要与说明", 54)
						ui.Row(c).FillWidth().Justify(ui.End).Gap(6).Children(func() {
							if braunBtn(c, pal, "prop-edit-cancel-"+pr.ID, "", "取消", toneNeutral, 26).Clicked() {
								p.editPropID = ""
							}
							if braunBtn(c, pal, "prop-edit-save-"+pr.ID, "check", "保存并收入识海", toneSuccess, 26).Clicked() {
								p.resolveProposalWithOverrides(pr.ID, "accept", map[string]any{
									"title":   strings.TrimSpace(p.editPropTitle),
									"summary": strings.TrimSpace(p.editPropSummary),
								}, snap.activeRealmID, svc)
								p.editPropID = ""
							}
						})
					} else {
						ui.Text(c, pr.Title).FontSize(13).FontWeight(640).TextColor(pal.Ink)
						if pr.Summary != "" {
							ui.Text(c, pr.Summary).FontSize(12).TextColor(pal.Muted).LineHeight(1.42)
						}
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							if braunBtn(c, pal, "prop-acc-"+pr.ID, "check", "收入识海", toneSuccess, 26).Clicked() {
								p.resolveProposal(pr.ID, "accept", snap.activeRealmID, svc)
							}
							if braunBtn(c, pal, "prop-ed-"+pr.ID, "edit", "编辑", toneNeutral, 26).Clicked() {
								p.editPropID = pr.ID
								p.editPropTitle = pr.Title
								p.editPropSummary = pr.Summary
							}
							if braunBtn(c, pal, "prop-dis-"+pr.ID, "x", "略过", toneGhost, 26).Clicked() {
								p.resolveProposal(pr.ID, "dismiss", snap.activeRealmID, svc)
							}
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderPulsePreFlightPreviewCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	items := snap.preflights.Items
	if len(items) == 0 {
		items = snap.overview.PreFlightPacks
	}
	pending := make([]api.NoospherePreFlightPack, 0)
	for _, pf := range items {
		if pf.Status == "" || pf.Status == "pending" {
			pending = append(pending, pf)
		}
	}
	if len(pending) == 0 && len(items) == 0 {
		return
	}

	braunCard(c, pal, "pulse-pf-preview-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "预审与决策判断").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if len(pending) > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 待判断", len(pending)), pal.Orange, pal.OrangeSoft)
					}
				})
				ui.Text(c, "高风险动作与跨工具执行前的原则审查").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
			if braunBtn(c, pal, "pulse-open-pf", "arrow-right", "全部预审", toneNeutral, 26).Clicked() {
				p.SetTab(state.NoosphereTabPreFlight)
			}
		})

		list := pending
		if len(list) == 0 {
			list = items
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, pf := range list {
				if i >= 2 {
					break
				}
				pf := pf
				isPending := pf.Status == "" || pf.Status == "pending"
				acc := pal.Emerald
				if isPending {
					acc = pal.Orange
				}
				braunAccentCard(c, pal, "pulse-pf-"+pf.ID, acc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						if pf.AutonomyLevel != "" {
							braunMonoBadge(c, pf.AutonomyLevel, pal.Orange, pal.OrangeSoft)
						}
						ui.Text(c, pf.Title).FontSize(12.5).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						stLbl, stFg, stBg := statusColors(pal, pf.Status)
						braunTag(c, stLbl, stFg, stBg)
					})
					if pf.Recommendation != "" {
						ui.Text(c, "识海建议："+pf.Recommendation).FontSize(11.5).TextColor(pal.Muted).LineHeight(1.4)
					}
					if isPending {
						ui.Row(c).FillWidth().Gap(6).Children(func() {
							if braunBtn(c, pal, "pulse-pf-ok-"+pf.ID, "check", "批准执行", toneSuccess, 26).Clicked() {
								p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{Action: "approve"}, snap.activeRealmID, svc)
							}
							if braunBtn(c, pal, "pulse-pf-no-"+pf.ID, "x", "驳回", toneDanger, 26).Clicked() {
								p.actPreFlight(pf.ID, api.NoospherePreFlightActRequest{Action: "reject"}, snap.activeRealmID, svc)
							}
							if braunBtn(c, pal, "pulse-pf-detail-"+pf.ID, "external-link", "查看详情", toneGhost, 26).Clicked() {
								p.SetTab(state.NoosphereTabPreFlight)
							}
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderPulseScheduleRadarCard(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	hints := snap.scheduleRadar.Items
	dateCounts := make(map[string]int, len(hints))
	for _, h := range hints {
		d := firstNonEmpty(h.ScheduledDate, h.DateLabel)
		if d != "" {
			dateCounts[d]++
		}
	}
	conflicts := 0
	for _, cnt := range dateCounts {
		if cnt > 1 {
			conflicts++
		}
	}

	braunCard(c, pal, "pulse-radar-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "日程与冲突").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
					if conflicts > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 天密集/冲突", conflicts), pal.Red, pal.RedSoft)
					} else if len(hints) > 0 {
						braunMonoBadge(c, fmt.Sprintf("%d 项日程", len(hints)), pal.Emerald, pal.EmeraldSoft)
					}
				})
				ui.Text(c, "跨域日程防冲突雷达 · 未来 7 天节律扫描").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
		})

		if len(hints) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(14, 12).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Children(func() {
					ui.Text(c, "未来 7 天暂未检测到跨域日程冲突。").FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, h := range hints {
				if i >= 6 {
					break
				}
				dKey := firstNonEmpty(h.ScheduledDate, h.DateLabel)
				hasConflict := dKey != "" && dateCounts[dKey] > 1
				acc := pal.Blue
				if hasConflict || strings.EqualFold(h.Priority, "high") {
					acc = pal.Red
				}
				braunAccentCard(c, pal, fmt.Sprintf("radar-item-%d", i), acc, func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						if dKey != "" {
							braunMonoBadge(c, dKey, pal.Ink, pal.WellBg)
						}
						ui.Text(c, h.Title).FontSize(12.5).FontWeight(630).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if hasConflict {
							braunTag(c, "同日冲突", pal.Red, pal.RedSoft)
						} else if h.RealmName != "" {
							braunTag(c, h.RealmName, pal.Muted, pal.WellBg)
						}
					})
					if h.TimeRange != "" || h.Source != "" {
						meta := strings.TrimSpace(h.TimeRange)
						if h.RealmName != "" {
							if meta != "" {
								meta += " · "
							}
							meta += h.RealmName
						}
						if meta != "" {
							ui.Text(c, meta).FontSize(11.5).TextColor(pal.Muted).LineHeight(1.38)
						}
					}
				})
			}
		})
	})
}

func (p *Page) renderPulseCaptureCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "pulse-capture-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "快速记录").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "沉淀一条判断、承诺或洞察，自动关联当前领域").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
		})

		kinds := []struct{ id, label string }{
			{"insight", "洞察"},
			{"decision", "决策"},
			{"commitment", "承诺"},
			{"event", "事件"},
			{"note", "随手记"},
		}
		ui.Row(c).FillWidth().Gap(5).Wrap().Children(func() {
			for _, k := range kinds {
				if braunFilterPill(c, pal, "pulse-cap-kind-"+k.id, k.label, p.capKind == k.id).Clicked() {
					p.capKind = k.id
				}
			}
		})

		braunInput(c, pal, "pulse-cap-title", &p.capTitleBuf, "标题（可选）")
		braunTextArea(c, pal, "pulse-cap-content", &p.capContentBuf, "记录你想让识海长期记住的事实、判断或待履行承诺…", 58)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c).Width(135).Children(func() {
				braunInput(c, pal, "pulse-cap-date", &p.capDateBuf, "日期 YYYY-MM-DD")
			})
			ui.Box(c).Grow(1)
			if braunBtn(c, pal, "pulse-cap-submit", "check", "记入识海", tonePrimary, 30).Clicked() && strings.TrimSpace(p.capContentBuf) != "" {
				title := strings.TrimSpace(p.capTitleBuf)
				content := strings.TrimSpace(p.capContentBuf)
				if title == "" {
					title = truncateRunes(content, 28)
				}
				realmID := snap.activeRealmID
				if realmID == "" && len(snap.overview.Realms) > 0 {
					realmID = snap.overview.Realms[0].ID
				}
				p.captureMemory(api.NoosphereCaptureRequest{
					RealmID:       realmID,
					Kind:          p.capKind,
					Title:         title,
					Content:       content,
					ScheduledDate: strings.TrimSpace(p.capDateBuf),
				}, svc)
			}
		})
	})
}

func (p *Page) renderPulseMirrorCard(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	braunCard(c, pal, "pulse-mirror-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "快速推演").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
				ui.Text(c, "按你的红线原则与历史经验给出即时镜面回应").FontSize(11.5).TextColor(pal.Muted).SingleLine()
			})
			if braunBtn(c, pal, "pulse-open-council", "compass", "多视角推演 →", toneGhost, 26).Clicked() {
				if strings.TrimSpace(p.mirrorPromptBuf) != "" {
					p.councilPromptBuf = p.mirrorPromptBuf
				}
				p.councilSubMode = "council"
				p.SetTab(state.NoosphereTabCouncil)
			}
		})

		// Quick prompt chips
		chips := []string{
			"梳理本周最需要守住的 1 条边界与优先事项",
			"评估当前待交付承诺中哪项风险最高",
		}
		ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
			for idx, ch := range chips {
				ch := ch
				chipBtn := ui.ButtonBase(c.Key(fmt.Sprintf("mirror-chip-%d", idx))).
					Padding(4, 9).
					Radius(99).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Cursor(ui.CursorPointer).
					Label(ch)
				if chipBtn.Hovered() {
					chipBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				chipBtn.Children(func() {
					ui.Text(c, ch).FontSize(11).TextColor(pal.Muted).SingleLine()
				})
				if chipBtn.Clicked() {
					p.mirrorPromptBuf = ch
				}
			}
		})

		braunTextArea(c, pal, "pulse-mirror-prompt", &p.mirrorPromptBuf, "输入你正在权衡的问题或场景…", 58)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if braunFilterPill(c, pal, "mirror-mode-local", "本地原则推演", p.mirrorMode != "llm").Clicked() {
				p.mirrorMode = "local"
			}
			if braunFilterPill(c, pal, "mirror-mode-llm", "深度模型推演", p.mirrorMode == "llm").Clicked() {
				p.mirrorMode = "llm"
			}
			ui.Box(c).Grow(1)
			runLbl := "按原则推演"
			if snap.busyAction == "mirror" {
				runLbl = "推演中…"
			}
			if braunBtn(c, pal, "pulse-mirror-run", "sparkles", runLbl, tonePrimary, 30).Clicked() && snap.busyAction == "" && strings.TrimSpace(p.mirrorPromptBuf) != "" {
				p.runMirror(api.NoosphereMirrorRequest{
					RealmID: snap.activeRealmID,
					Prompt:  strings.TrimSpace(p.mirrorPromptBuf),
					Mode:    p.mirrorMode,
				}, svc)
			}
		})

		if snap.mirrorResult != nil && strings.TrimSpace(snap.mirrorResult.Answer) != "" {
			braunSubCard(c, pal, "pulse-mirror-ans", func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					braunTag(c, "镜面结论", nooGold(pal), nooGoldSoft(pal))
					if snap.mirrorResult.Model != "" {
						braunMonoBadge(c, snap.mirrorResult.Model, pal.Subtle, pal.WellBg)
					}
					ui.Box(c).Grow(1)
					if braunBtn(c, pal, "mirror-copy-ans", "copy", "复制", toneGhost, 24).Clicked() {
						copyWithToast(c, p.store, snap.mirrorResult.Answer, "推演结论")
					}
				})
				markdown.View(c, snap.mirrorResult.Answer, &p.mdOpts).FillWidth()
			})
		}
	})
}

func (p *Page) renderPulseLiveSessionsCard(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	braunCard(c, pal, "pulse-live-sessions", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "活跃识海会话").FontSize(14).FontWeight(700).TextColor(pal.Ink).Grow(1)
			braunMonoBadge(c, fmt.Sprintf("%d 活跃", len(snap.overview.LiveSessions)), pal.Emerald, pal.EmeraldSoft)
		})
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for _, ls := range snap.overview.LiveSessions {
				ls := ls
				row := ui.ButtonBase(c.Key("pulse-ls-" + ls.SessionID)).
					FillWidth().
					Padding(8, 10).
					Radius(8).
					Background(pal.WellBg).
					Border(1, pal.Border).
					AlignItems(ui.Center).
					Gap(8).
					Cursor(ui.CursorPointer).
					Label("打开会话 " + ls.Title)
				if row.Hovered() {
					row.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				row.Children(func() {
					theme.StatusDot(c, pal.Emerald, 6.5)
					title := strings.TrimSpace(ls.Title)
					if title == "" {
						title = ls.SessionID
					}
					ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
					if rn := realmDisplayName(snap.overview.Realms, ls.RealmID); rn != "" {
						braunTag(c, rn, pal.Muted, pal.CardBg)
					}
					if ic := theme.Icon("arrow-right"); ic != nil {
						ui.Icon(c, ic).FontSize(12).TextColor(pal.Subtle)
					}
				})
				if row.Clicked() {
					p.dispatchOpenSession(ls.AgentID, ls.SessionID)
				}
			}
		})
	})
}

// --- Async Pulse Actions ---

func (p *Page) resolveLoopWithDraft(req api.NoosphereResolveLoopRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		if req.Action == "draft_nudge" {
			p.pulseNudgeDrafts[req.LoopID] = "你好，跟进一下这项承诺的最新进展，麻烦同步预计完成时间，谢谢！"
		}
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.ResolveNoosphereLoop(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("处理承诺失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		if res.DraftNudge != "" {
			p.mu.Lock()
			p.pulseNudgeDrafts[req.LoopID] = res.DraftNudge
			p.mu.Unlock()
		}
		if p.store != nil {
			msg := "已更新承诺状态"
			if res.Closed {
				msg = "已标记闭环"
			} else if res.DraftNudge != "" {
				msg = "已生成催办草稿"
			} else if req.Action == "delegate" {
				msg = "已转入委派跟进"
			} else if req.Action == "restore" {
				msg = "已恢复本人跟进"
			}
			p.store.PushToast(msg, state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadOverview(req.RealmID, svc)
	}()
}

func (p *Page) saveIdentity(id api.NoosphereIdentity, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.overview.Identity = id
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		saved, err := p.client.SaveNoosphereIdentity(ctx, id)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("保存个人画像失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.overview.Identity = saved
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已更新个人画像", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI(svc)
	}()
}

func (p *Page) resolveProposal(id, action, realmID string, svc ui.Services) {
	p.resolveProposalWithOverrides(id, action, nil, realmID, svc)
}

func (p *Page) resolveProposalWithOverrides(id, action string, overrides map[string]any, realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.overview.Proposals {
			if p.overview.Proposals[i].ID == id {
				if action == "accept" {
					p.overview.Proposals[i].Status = "accepted"
				} else {
					p.overview.Proposals[i].Status = "dismissed"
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
		resolved, err := p.client.ResolveNoosphereProposal(ctx, id, action, overrides)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("处理待确认记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		for i := range p.overview.Proposals {
			if p.overview.Proposals[i].ID == id {
				p.overview.Proposals[i] = resolved
			}
		}
		p.mu.Unlock()
		if p.store != nil {
			label := "已收入识海"
			if action != "accept" {
				label = "已略过该条记忆"
			}
			p.store.PushToast(label, state.ToastSuccess, 2*time.Second)
		}
		p.loadOverview(realmID, svc)
	}()
}

func (p *Page) batchResolveProposals(realmID, action string, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.overview.Proposals {
			if p.overview.Proposals[i].Status == "" || p.overview.Proposals[i].Status == "pending" {
				if action == "accept" {
					p.overview.Proposals[i].Status = "accepted"
				} else {
					p.overview.Proposals[i].Status = "dismissed"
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
		n, err := p.client.BatchResolveNoosphereProposals(ctx, realmID, nil, true, action)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("批量处理失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		if p.store != nil {
			p.store.PushToast(fmt.Sprintf("已批量处理 %d 条待确认记忆", n), state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadOverview(realmID, svc)
	}()
}

func (p *Page) captureMemory(req api.NoosphereCaptureRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.overview.Memories = append([]api.NoosphereMemory{{
			ID:        fmt.Sprintf("mem-local-%d", time.Now().UnixNano()),
			RealmID:   req.RealmID,
			Kind:      req.Kind,
			Title:     req.Title,
			Content:   req.Content,
			CreatedAt: time.Now().Format(time.RFC3339),
		}}, p.overview.Memories...)
		p.clearCaptureForm = true
		p.mu.Unlock()
		p.notifyUI(svc)
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		mem, err := p.client.CaptureNoosphereMemory(ctx, req)
		if err != nil {
			if p.store != nil {
				p.store.PushToast("记录记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			svc.Invalidate()
			return
		}
		p.mu.Lock()
		p.overview.Memories = append([]api.NoosphereMemory{mem}, p.overview.Memories...)
		p.clearCaptureForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记入识海", state.ToastSuccess, 2*time.Second)
		}
		p.loadOverview(req.RealmID, svc)
	}()
}

func (p *Page) triggerAssimilate(realmID string, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "assimilate"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.AssimilateNoosphere(ctx, realmID, "", false)
		p.mu.Lock()
		p.busyAction = ""
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("同步记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI(svc)
			return
		}
		if p.store != nil {
			p.store.PushToast(fmt.Sprintf("同步完成：发现 %d 条待确认记忆", res.CreatedProposals), state.ToastSuccess, 3*time.Second)
		}
		p.loadOverview(realmID, svc)
	}()
}

func (p *Page) runMirror(req api.NoosphereMirrorRequest, svc ui.Services) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "mirror"
	p.mu.Unlock()
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.MirrorNoosphere(ctx, req)
		p.mu.Lock()
		p.busyAction = ""
		if err == nil {
			cp := res
			p.mirrorResult = &cp
		}
		p.mu.Unlock()
		if err != nil && p.store != nil {
			p.store.PushToast("快速推演失败: "+err.Error(), state.ToastError, 3*time.Second)
		}
		p.notifyUI(svc)
	}()
}
