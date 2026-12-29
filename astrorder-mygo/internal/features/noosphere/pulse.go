package noosphere

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderPulseTab(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	mounts := snap.mounts
	if len(mounts) == 0 {
		mounts = snap.overview.Mounts
	}

	// Wide editorial 1560px canvas matching Web PulseSpace.tsx (Image 1)
	braunEditorialScroll(c, pal, "pulse-scroll", 1560, func() {
		// Top Hero Bento: Left 识海同步度 (47%) + Right 会前简报 (53%)
		ui.Row(c.Key("pulse-hero-bento")).
			FillWidth().
			Gap(16).
			AlignItems(ui.Stretch).
			Children(func() {
				ui.Column(c).Grow(47).Basis(0).MinWidth(380).Children(func() {
					p.renderPulseCalibrationHero(c, pal, snap, svc)
				})
				ui.Column(c).Grow(53).Basis(0).MinWidth(400).Children(func() {
					p.renderPulseBriefingCard(c, pal, snap, svc)
				})
			})

		// Main 2-column Workspace (1:1 Web PulseSpace.tsx Image 1):
		// Left (47%): 承诺追踪 + 跨域日程防冲突 + 工具挂载中心
		// Right (53%): 决策记录与一致率 (Full DecisionCard list!) + 待收入识海 + 快速推演
		ui.Row(c.Key("pulse-main-grid")).
			FillWidth().
			Gap(16).
			AlignItems(ui.Start).
			Children(func() {
				ui.Column(c).Grow(47).Basis(0).MinWidth(380).Gap(16).Children(func() {
					p.renderPulseOpenLoopsCard(c, pal, snap, svc)
					p.renderPulseScheduleRadarCard(c, pal, snap)
					p.renderToolMountCenterCard(c, pal, snap, mounts, "", "pulse-tmc", svc)
				})
				ui.Column(c).Grow(53).Basis(0).MinWidth(400).Gap(16).Children(func() {
					p.renderPulseDecisionLogCard(c, pal, snap, mounts, svc)
					p.renderPulseProposalsCard(c, pal, snap, svc)
					p.renderPulseMirrorCard(c, pal, snap, svc)
				})
			})
	})
}

func (p *Page) renderPulseCalibrationHero(c *ui.Context, pal theme.Palette, snap pageSnapshot, svc ui.Services) {
	id := snap.overview.Identity
	entCount := max(snap.overview.Stats.EntityCount, len(snap.overview.Entities))
	prCount := max(snap.overview.Stats.PrincipleCount, len(snap.overview.Principles))
	memCount := max(snap.overview.Stats.MemoryCount, len(snap.overview.Memories))

	// Authoritative Sync Score matching PulseSpace.tsx:
	// Use real calibrated decision accuracy when HasRealCalibration is true;
	// otherwise use backend overview.Stats.SyncScore (shows real 100%, not fake cap 98%!).
	gaugeTitle := "识海同步度"
	gaugeSub := "识海档案同步完整度"
	scorePct := normalizeSyncPct(snap.overview.Stats.SyncScore)
	if snap.decisions.Stats.HasRealCalibration && snap.decisions.Stats.AccuracyRate > 0 {
		scorePct = normalizeSyncPct(snap.decisions.Stats.AccuracyRate)
		gaugeTitle = "决策吻合度"
		gaugeSub = fmt.Sprintf("近 %d 项决策回访 · %d 项吻合", snap.decisions.Stats.CalibratedCount, snap.decisions.Stats.AccurateCount)
	} else if scorePct <= 0 && (entCount > 0 || prCount > 0 || memCount > 0) {
		scorePct = math.Min(100, 38.0+float64(min(entCount, 12))*2.0+float64(min(prCount, 10))*2.5+float64(min(memCount, 18))*1.2)
	}

	dueCount := len(snap.decisions.Due)
	if dueCount == 0 {
		dueCount = snap.decisions.Stats.PendingDueCount
	}
	reviewLinkLbl := "决策回访 →"
	if dueCount > 0 {
		reviewLinkLbl = fmt.Sprintf("%d 项待回访 →", dueCount)
	}

	braunCard(c, pal, "pulse-hero-card", func() {
		// Header row: 识海同步度 on left, 决策回访 → + 编辑画像 on right
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, gaugeTitle).FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
			if owner := strings.TrimSpace(firstNonEmpty(id.OwnerName, id.Name)); owner != "" {
				braunTag(c, owner, nooGold(pal), nooGoldSoft(pal))
			}
			ui.Box(c).Grow(1)
			revBtn := ui.ButtonBase(c.Key("pulse-goto-decisions")).
				Padding(3, 6).
				Radius(6).
				Cursor(ui.CursorPointer).
				Label("决策回访")
			if revBtn.Hovered() {
				revBtn.Background(pal.CardHover)
			}
			revBtn.Children(func() {
				ui.Text(c, reviewLinkLbl).FontSize(12).FontWeight(600).TextColor(nooGold(pal)).SingleLine()
			})
			if revBtn.Clicked() {
				p.councilSubMode = "decisions"
				p.SetTab(state.NoosphereTabCouncil)
			}

			editLbl := "编辑画像"
			if p.editingIdentity {
				editLbl = "收起"
			}
			if braunBtn(c, pal, "pulse-edit-id", "edit", editLbl, toneGhost, 24).Clicked() {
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

		// Center Dial + Big Score + Realm Vitality Bars + 发起推演
		ui.Row(c).FillWidth().Gap(20).AlignItems(ui.Center).Children(func() {
			braunSyncGauge(c, pal, scorePct, 118)

			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, fmt.Sprintf("%.0f%%", math.Round(scorePct))).
						Font("monospace").
						FontSize(28).
						FontWeight(760).
						TextColor(pal.Ink).
						SingleLine()
					ui.Text(c, gaugeSub).FontSize(11.5).TextColor(pal.Muted).SingleLine()
				})

				// Realm vitality bars using authoritative overview.Stats.RealmVitality
				if len(snap.overview.Realms) > 0 {
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						limit := min(len(snap.overview.Realms), 3)
						for i := 0; i < limit; i++ {
							rm := snap.overview.Realms[i]
							acc := realmAccentColor(pal, rm, i)
							ratio := 0.0
							if v, ok := snap.overview.Stats.RealmVitality[rm.ID]; ok {
								ratio = normalizeSyncPct(v)
							} else {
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
								ratio = math.Min(100, 12.0+float64(rmEnts+rmMems)*12.0)
							}
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
								theme.StatusDot(c, acc, 6)
								ui.Text(c, rm.Name).FontSize(11.5).FontWeight(580).TextColor(pal.Ink).Width(64).SingleLine().Ellipsis("…")
								ui.Box(c).Grow(1).Children(func() {
									braunProgressBar(c, pal, math.Max(4, ratio), acc, 5)
								})
								ui.Text(c, fmt.Sprintf("%.0f%%", math.Round(ratio))).
									Font("monospace").
									FontSize(11).
									FontWeight(650).
									TextColor(pal.Ink).
									Width(36).
									SingleLine().
									Shrink(0)
							})
						}
					})
				}

				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					if braunBtn(c, pal, "pulse-goto-council", "compass", "发起推演", toneGhost, 26).Clicked() {
						p.councilSubMode = "council"
						p.SetTab(state.NoosphereTabCouncil)
					}
				})
			})
		})

		// Bottom 3-column stat bar: 节点 / 原则 / 记忆 (matching Image 1)
		ui.Row(c).
			FillWidth().
			Padding(10, 0, 0, 0).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.Border).
			Gap(8).
			Children(func() {
				renderHeroMetric := func(key, label string, val int, targetTab string) {
					tile := ui.ButtonBase(c.Key(key)).
						Grow(1).
						Basis(0).
						Padding(6, 8).
						Radius(8).
						Center().
						Cursor(ui.CursorPointer).
						Label(label)
					if tile.Hovered() {
						tile.Background(pal.CardHover)
					}
					tile.Children(func() {
						ui.Column(c).Center().Gap(2).Children(func() {
							ui.Text(c, fmt.Sprintf("%d", val)).Font("monospace").FontSize(19).FontWeight(720).TextColor(pal.Ink).SingleLine()
							ui.Text(c, label).FontSize(11).TextColor(pal.Muted).SingleLine()
						})
					})
					if tile.Clicked() && targetTab != "" {
						p.SetTab(targetTab)
					}
				}
				renderHeroMetric("hero-stat-ent", "节点", entCount, state.NoosphereTabConstellation)
				renderHeroMetric("hero-stat-pr", "原则", prCount, state.NoosphereTabCodex)
				renderHeroMetric("hero-stat-mem", "记忆", memCount, state.NoosphereTabCodex)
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
		// Header row: 会前简报 | 晨报 晚报
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "会前简报").FontSize(15).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine()
			if braunBtn(c, pal, "pulse-br-morning", "", "晨报", toneGhost, 24).Clicked() && snap.busyAction == "" {
				p.pulseBriefIndex = 0
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "morning",
				}, svc)
			}
			if braunBtn(c, pal, "pulse-br-evening", "", "晚报", toneGhost, 24).Clicked() && snap.busyAction == "" {
				p.pulseBriefIndex = 0
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "evening",
				}, svc)
			}
		})

		// Topic input + 生成简报 button (matching Image 1)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunInput(c, pal, "pulse-br-topic", &p.briefingTopicBuf, "输入会议主题或人名…")
			})
			genLbl := "生成简报"
			if snap.busyAction == "briefing" {
				genLbl = "生成中…"
			}
			genBtn := ui.ButtonBase(c.Key("pulse-br-gen")).
				Height(32).
				Padding(0, 14).
				Radius(8).
				Background(pal.Ink).
				Center().
				Cursor(ui.CursorPointer).
				Label(genLbl).
				Shrink(0)
			genBtn.Children(func() {
				ui.Text(c, genLbl).FontSize(12).FontWeight(650).TextColor(pal.CardBg).SingleLine()
			})
			if genBtn.Clicked() && snap.busyAction == "" {
				topic := strings.TrimSpace(p.briefingTopicBuf)
				kind := "pre_meeting"
				if topic == "" {
					kind = "morning"
				}
				p.pulseBriefIndex = 0
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    kind,
					Topic:   topic,
				}, svc)
			}
		})

		// Historical Briefing Pill Switcher (1:1 PulseSpace.tsx & Image 1)
		if len(snap.briefings) > 1 {
			if p.pulseBriefIndex >= len(snap.briefings) || p.pulseBriefIndex < 0 {
				p.pulseBriefIndex = 0
			}
			ui.Row(c.Key("pulse-br-switcher")).FillWidth().Gap(6).Wrap().Children(func() {
				limit := min(len(snap.briefings), 6)
				for idx := 0; idx < limit; idx++ {
					idx := idx
					br := snap.briefings[idx]
					lbl := truncateRunes(br.Title, 14)
					if braunFilterPill(c, pal, fmt.Sprintf("pulse-br-sw-%d", idx), lbl, p.pulseBriefIndex == idx).Clicked() {
						p.pulseBriefIndex = idx
					}
				}
			})
		}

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

		safeIdx := p.pulseBriefIndex
		if safeIdx < 0 || safeIdx >= len(snap.briefings) {
			safeIdx = 0
		}
		br := snap.briefings[safeIdx]

		ui.Column(c.Key("pulse-br-latest-"+br.ID)).
			FillWidth().
			Padding(10, 0, 0, 0).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.Border).
			Gap(7).
			Children(func() {
				// Active brief title + subtitle + 推送到语音助手
				ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Text(c, br.Title).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
							if br.Source == "session_published" {
								braunBadge(c, "识海助手同步", pal.Emerald, pal.EmeraldSoft)
							}
						})
						if br.Subtitle != "" {
							ui.Text(c, br.Subtitle).FontSize(11.5).TextColor(pal.Muted)
						}
					})
					if snap.avatarEnabled {
						if braunBtn(c, pal, "pulse-br-push-voice", "volume", "推送到语音助手", toneAccentSoft, 26).Clicked() && snap.busyAction == "" {
							p.generateBriefing(api.NoosphereGenerateBriefingRequest{
								RealmID:         snap.activeRealmID,
								Kind:            br.Kind,
								Topic:           firstNonEmpty(br.Topic, br.Title),
								BroadcastAvatar: true,
							}, svc)
						}
					}
				})

				// Structured bullets (关键人物 / 待核对承诺 / 守住红线 — 1:1 Image 1)
				hasBullets := len(br.KeyPeople) > 0 || len(br.OpenLoops) > 0 || len(br.Redlines) > 0
				if hasBullets {
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						if len(br.KeyPeople) > 0 {
							names := make([]string, 0, len(br.KeyPeople))
							for _, kp := range br.KeyPeople {
								if s := strings.TrimSpace(kp.Label); s != "" {
									names = append(names, s)
								}
							}
							if len(names) > 0 {
								renderBriefBulletRow(c, pal, pal.Blue, "关键人物：", strings.Join(names, " / "))
							}
						}
						for i, lp := range br.OpenLoops {
							if i >= 1 {
								break
							}
							txt := lp.Label
							if lp.Detail != "" {
								txt += " — " + lp.Detail
							}
							renderBriefBulletRow(c, pal, pal.Amber, "待核对承诺：", txt)
						}
						for i, rl := range br.Redlines {
							if i >= 1 {
								break
							}
							renderBriefBulletRow(c, pal, pal.Orange, "守住红线：", rl.Label)
						}
					})
				} else if br.Summary != "" {
					ui.Text(c, br.Summary).FontSize(12).TextColor(pal.Ink).LineHeight(1.45)
				}

				if br.OpeningScript != "" {
					ui.Row(c).
						FillWidth().
						Padding(7, 10).
						Radius(8).
						Background(pal.WellBg).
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
	}).Grow(1)
}

func renderBriefBulletRow(c *ui.Context, pal theme.Palette, dotCol ui.Color, prefix, content string) {
	ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Padding(5, 0, 0, 0).Shrink(0).Children(func() {
			theme.StatusDot(c, dotCol, 5.5)
		})
		ui.Text(c, prefix+content).FontSize(12).TextColor(pal.Ink).LineHeight(1.45).Grow(1)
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
	totalLoops := snap.loops.Counts["total"]
	if totalLoops == 0 {
		totalLoops = len(owed) + len(mine) + len(stalled) + len(delegated)
	}

	braunCard(c, pal, "pulse-loops-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "承诺追踪").FontSize(15).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine()
			ui.Text(c, fmt.Sprintf("共 %d 项", totalLoops)).FontSize(11.5).TextColor(pal.Subtle).SingleLine()
		})

		// Exact Web 4 Open Loop tabs (1:1 PulseSpace.tsx & Image 1):
		// 待对方交付 / 待我跟进 / 停滞预警 / 委派知情
		braunSegmentedTabs(c, pal, "pulse-loop-tab", []segTabItem{
			{ID: "owed_to_me", Label: "待对方交付", Count: len(owed)},
			{ID: "my_commitments", Label: "待我跟进", Count: len(mine)},
			{ID: "stalled_loops", Label: "停滞预警", Count: len(stalled), Tone: "amber"},
			{ID: "delegated_loops", Label: "委派知情", Count: len(delegated)},
		}, p.pulseLoopTab, func(next string) {
			p.pulseLoopTab = next
		})

		var activeItems []api.NoosphereOpenLoop
		emptyText := "当前分类无逾期或停滞项。"
		switch p.pulseLoopTab {
		case "my_commitments":
			activeItems = mine
		case "stalled_loops":
			activeItems = stalled
		case "delegated_loops":
			activeItems = delegated
			emptyText = "暂无放手委派项。对伙伴主责事项可点「委派知情」免催办。"
		default:
			activeItems = owed
		}

		if len(activeItems) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(12, 14).
				Radius(9).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, emptyText).FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for i, lp := range activeItems {
				if i >= 6 {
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
						titleLine := lp.Title
						if lp.Counterparty != "" {
							titleLine = lp.Counterparty + " · " + titleLine
						}
						ui.Text(c, titleLine).FontSize(12.8).FontWeight(640).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if lp.OverdueDays > 0 {
							braunTag(c, fmt.Sprintf("逾期 %d 天", lp.OverdueDays), pal.Red, pal.RedSoft)
						} else if lp.StalledDays > 0 {
							braunTag(c, fmt.Sprintf("停滞 %d 天", lp.StalledDays), pal.Amber, pal.AmberSoft)
						} else if lp.StatusLabel != "" {
							braunTag(c, lp.StatusLabel, pal.Muted, pal.WellBg)
						}
					})

					if lp.MeetingTitle != "" || lp.DueDate != "" {
						ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
							if lp.MeetingTitle != "" {
								ui.Text(c, "来源会议："+lp.MeetingTitle).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
							}
							if lp.DueDate != "" {
								ui.Text(c, "截止："+lp.DueDate).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine()
							}
						})
					}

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
									copyWithToast(c, p.store, nudgeText, "催办话术")
								}
							})
					}

					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						if p.pulseLoopTab == "owed_to_me" {
							if braunBtn(c, pal, "loop-nudge-"+lp.ID, "paper-plane", "起草催办", toneAccentSoft, 25).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "draft_nudge",
								}, svc)
							}
							if braunBtn(c, pal, "loop-delegate-"+lp.ID, "branch", "委派知情", toneNeutral, 25).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "delegate",
								}, svc)
							}
						} else if p.pulseLoopTab == "my_commitments" {
							if braunBtn(c, pal, "loop-delegate-"+lp.ID, "branch", "委派知情", toneNeutral, 25).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "delegate",
								}, svc)
							}
						} else if p.pulseLoopTab == "delegated_loops" {
							if braunBtn(c, pal, "loop-restore-"+lp.ID, "rotate-ccw", "恢复跟进", toneNeutral, 25).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "restore",
								}, svc)
							}
						}
						if p.pulseLoopTab == "stalled_loops" && lp.EntityID != "" {
							if braunBtn(c, pal, "loop-ent-"+lp.ID, "orbit", "定位脉络", toneNeutral, 25).Clicked() {
								p.constSelectedID = lp.EntityID
								p.constInspectorOpen = true
								p.SetTab(state.NoosphereTabConstellation)
							}
						} else {
							if braunBtn(c, pal, "loop-close-"+lp.ID, "check", "标记闭环", toneSuccess, 25).Clicked() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "close",
								}, svc)
							}
						}
					})
				})
			}
		})
	})
}

// renderPulseDecisionLogCard renders the 1:1 Web "决策记录与一致率" card right below 会前简报
// with overall agreement rate, "+ 新建研判" inline form, "待我判断 (N)" / "全部记录 (M)" tabs,
// and full interactive DecisionCard items (matching PulseSpace.tsx & Image 1).
func (p *Page) renderPulseDecisionLogCard(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	mounts []api.NoosphereToolMount,
	svc ui.Services,
) {
	items := snap.preflights.Items
	if len(items) == 0 {
		items = snap.overview.PreFlightPacks
	}

	var pendingPacks []api.NoospherePreFlightPack
	var failedPacks []api.NoospherePreFlightPack
	var restPacks []api.NoospherePreFlightPack
	for _, pf := range items {
		isPending := pf.Status == "" || pf.Status == "pending"
		isClosedUpstream := pf.Status == "auto_reconciled" || pf.Status == "dismissed"
		isFailed := !isClosedUpstream && (pf.ExecutionStatus == "failed" || (isPending && snap.pfErrByID[pf.ID] != ""))
		if isPending && pf.ExecutionStatus != "failed" {
			pendingPacks = append(pendingPacks, pf)
		}
		if isFailed {
			failedPacks = append(failedPacks, pf)
		} else {
			restPacks = append(restPacks, pf)
		}
	}
	orderedAll := items
	if len(failedPacks) > 0 {
		orderedAll = append(append([]api.NoospherePreFlightPack(nil), failedPacks...), restPacks...)
	}

	if p.pulseDecisionFilter == "" {
		p.pulseDecisionFilter = "pending"
	}
	visiblePacks := pendingPacks
	if p.pulseDecisionFilter == "all" {
		visiblePacks = orderedAll
	}

	// Overall agreement rate computed from mounts' stats (falling back to packs' agreed_with_brain)
	totalAgreed, totalDecided := 0, 0
	for _, m := range mounts {
		if m.Stats != nil && m.Stats.Total > 0 {
			totalDecided += m.Stats.Total
			totalAgreed += m.Stats.Agreed
		}
	}
	if totalDecided == 0 {
		for _, pf := range items {
			if pf.AgreedWithBrain != nil {
				totalDecided++
				if *pf.AgreedWithBrain {
					totalAgreed++
				}
			}
		}
	}

	braunCard(c, pal, "pulse-decision-log-card", func() {
		// Header: 决策记录与一致率 + 一致率 XX% · agreed/total | + 新建研判
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			if bmp := theme.UIIconBitmap("approval-strict"); bmp != nil {
				ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Shrink(0)
			}
			ui.Text(c, "决策记录与一致率").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
			if totalDecided > 0 {
				ratePct := int(math.Round(float64(totalAgreed) / float64(totalDecided) * 100))
				braunMonoBadge(c, fmt.Sprintf("一致率 %d%% · %d/%d", ratePct, totalAgreed, totalDecided), pal.Muted, pal.WellBg)
			}
			ui.Box(c).Grow(1)
			newLbl := "新建研判"
			if p.showNewPF {
				newLbl = "收起表单"
			}
			if braunBtn(c, pal, "pulse-new-pf", "plus", newLbl, toneGhost, 26).Clicked() {
				p.showNewPF = !p.showNewPF
			}
		})

		if p.showNewPF {
			p.renderCreatePreFlightCard(c, pal, snap, svc)
		}

		// Filter tabs: 待我判断 (N) | 全部记录 (M) [K 未完成]
		ui.Row(c.Key("pulse-dec-tabs")).
			FillWidth().
			Gap(14).
			BorderWidth(0, 0, 1, 0).
			BorderColor(pal.Border).
			AlignItems(ui.Center).
			Children(func() {
				renderDecTab := func(id, label string, count int, failedCnt int) {
					active := p.pulseDecisionFilter == id
					btn := ui.ButtonBase(c.Key("pulse-dec-tab-" + id)).
						Height(32).
						Padding(0, 4).
						Gap(6).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Role(ui.RoleTab).
						Label(label)
					fg := pal.Muted
					w := 520
					if active {
						fg = pal.Ink
						w = 680
					} else if btn.Hovered() {
						fg = pal.Ink
					}
					btn.Children(func() {
						ui.Text(c, label).FontSize(12.5).FontWeight(w).TextColor(fg).SingleLine()
						cntFg, cntBg := pal.Muted, pal.WellBg
						if active && id == "pending" && count > 0 {
							cntFg, cntBg = pal.Orange, pal.OrangeSoft
						}
						braunMonoBadge(c, fmt.Sprintf("%d", count), cntFg, cntBg)
						if failedCnt > 0 {
							braunMonoBadge(c, fmt.Sprintf("%d 未完成", failedCnt), pal.Red, pal.RedSoft)
						}
						if active {
							ui.Box(c).
								Absolute().
								Left(0).
								Right(0).
								Bottom(0).
								Height(2).
								Background(pal.Ink)
						}
					})
					if btn.Clicked() {
						p.pulseDecisionFilter = id
					}
				}
				renderDecTab("pending", "待我判断", len(pendingPacks), 0)
				renderDecTab("all", "全部记录", len(items), len(failedPacks))
			})

		// DecisionCard list or calm empty state
		if len(visiblePacks) == 0 {
			ui.Column(c).
				FillWidth().
				Padding(16, 14).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Gap(3).
				Children(func() {
					title := "当前暂无待判断事项"
					sub := "在「工具挂载中心」挂载外部工具后，识海研判生成的决策卡会同步呈现在对话流与此处。"
					if p.pulseDecisionFilter == "pending" && len(items) > 0 {
						sub = fmt.Sprintf("已有 %d 条历史处理记录，可切换至「全部记录」查看一致率与回执。", len(items))
					} else if p.pulseDecisionFilter == "all" {
						title = "暂无决策记录"
					}
					ui.Text(c, title).FontSize(13).FontWeight(650).TextColor(pal.Ink)
					ui.Text(c, sub).FontSize(11.5).TextColor(pal.Subtle).LineHeight(1.42)
				})
			return
		}

		ui.Column(c.Key("pulse-dec-list")).FillWidth().Gap(10).Children(func() {
			limit := len(visiblePacks)
			if p.pulseDecisionFilter == "all" && limit > 25 {
				limit = 25
			}
			for i := 0; i < limit; i++ {
				p.renderPreFlightPackCard(c, pal, snap, visiblePacks[i], "pulse", svc)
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
					ui.Text(c, "待收入识海").FontSize(15).FontWeight(700).TextColor(pal.Ink).SingleLine()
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
				Padding(14, 12).
				Radius(10).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, "暂无待确认记忆。日间新增的会议纪要/待办变更会实时捕获至此，也可点击「立即整理」深度提炼。").
						FontSize(12).TextColor(pal.Subtle).LineHeight(1.42)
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

func (p *Page) renderPulseScheduleRadarCard(c *ui.Context, pal theme.Palette, snap pageSnapshot) {
	// Merge live scheduleRadar items + overview.CrossRealmConflicts deduplicated (1:1 PulseSpace.tsx)
	seen := make(map[string]struct{})
	var hints []api.NoosphereScheduleHint
	appendHints := func(src []api.NoosphereScheduleHint) {
		for _, h := range src {
			d := firstNonEmpty(h.ScheduledDate, h.DateLabel)
			key := h.RealmID + "|" + d + "|" + h.TimeRange + "|" + h.Title
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			hints = append(hints, h)
		}
	}
	appendHints(snap.scheduleRadar.Items)
	appendHints(snap.overview.CrossRealmConflicts)

	braunCard(c, pal, "pulse-radar-card", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "跨域日程防冲突").FontSize(15).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine()
			ui.Text(c, "仅同步时间与标题").FontSize(11.5).TextColor(pal.Subtle).SingleLine()
		})

		if len(hints) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(12, 14).
				Radius(9).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, "未来 14 天内各领域暂无时间冲突安排。").FontSize(12).TextColor(pal.Subtle)
				})
			return
		}

		// Clean compact single-line rows matching Web PulseSpace.tsx (Image 1)
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for i, h := range hints {
				if i >= 6 {
					break
				}
				dKey := firstNonEmpty(h.ScheduledDate, h.DateLabel)
				if len(dKey) >= 10 && dKey[4] == '-' && dKey[7] == '-' {
					dKey = dKey[5:10]
				}
				dateStr := dKey
				if strings.TrimSpace(h.TimeRange) != "" {
					if dateStr != "" {
						dateStr += " " + strings.TrimSpace(h.TimeRange)
					} else {
						dateStr = strings.TrimSpace(h.TimeRange)
					}
				}
				dotCol := pal.Blue
				if strings.EqualFold(h.Accent, "orange") || strings.EqualFold(h.Priority, "high") {
					dotCol = pal.Orange
				} else if strings.EqualFold(h.Accent, "teal") {
					dotCol = pal.Emerald
				} else if strings.EqualFold(h.Accent, "mustard") || strings.EqualFold(h.Accent, "amber") {
					dotCol = pal.Amber
				}

				ui.Row(c.Key(fmt.Sprintf("radar-item-%d", i))).
					FillWidth().
					Padding(5, 4).
					Gap(8).
					AlignItems(ui.Center).
					Children(func() {
						theme.StatusDot(c, dotCol, 6)
						if rn := strings.TrimSpace(h.RealmName); rn != "" {
							ui.Text(c, rn).FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine().Shrink(0)
						}
						ui.Text(c, h.Title).FontSize(12.2).FontWeight(540).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
						if dateStr != "" {
							ui.Text(c, dateStr).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine().Shrink(0)
						}
					})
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
				msg = "已转入委派知情"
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
