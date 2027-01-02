package noosphere

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) renderPulseTab(pal theme.Palette, snap pageSnapshot) {
	mounts := snap.mounts
	if len(mounts) == 0 {
		mounts = snap.overview.Mounts
	}

	// Wide editorial 1560px canvas matching Web PulseSpace.tsx (Image 1)
	braunEditorialScroll(pal, "pulse-scroll", 1560, func() {
		// Top Hero Bento: Left 识海同步度 (47%) + Right 会前简报 (53%)
		ui.Row().Key("pulse-hero-bento").
			Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Stretch)).
			Children(func() {
				ui.Column().Style(style.Grow(47), style.Basis(0), style.MinWidth(380)).Children(func() {
					p.renderPulseCalibrationHero(pal, snap)
				})
				ui.Column().Style(style.Grow(53), style.Basis(0), style.MinWidth(400)).Children(func() {
					p.renderPulseBriefingCard(pal, snap)
				})
			})

		// Main 2-column Workspace (1:1 Web PulseSpace.tsx Image 1):
		// Left (47%): 承诺追踪 + 跨域日程防冲突 + 工具挂载中心
		// Right (53%): 决策记录与一致率 (Full DecisionCard list!) + 待收入识海 + 快速推演
		ui.Row().Key("pulse-main-grid").
			Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Start)).
			Children(func() {
				ui.Column().Style(style.Grow(47), style.Basis(0), style.MinWidth(380), style.Gap(16)).Children(func() {
					p.renderPulseOpenLoopsCard(pal, snap)
					p.renderPulseScheduleRadarCard(pal, snap)
					p.renderToolMountCenterCard(pal, snap, mounts, "", "pulse-tmc")
				})
				ui.Column().Style(style.Grow(53), style.Basis(0), style.MinWidth(400), style.Gap(16)).Children(func() {
					p.renderPulseDecisionLogCard(pal, snap, mounts)
					p.renderPulseProposalsCard(pal, snap)
					p.renderPulseMirrorCard(pal, snap)
				})
			})
	})
}

func (p *Page) renderPulseCalibrationHero(pal theme.Palette, snap pageSnapshot) {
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

	braunCard(pal, "pulse-hero-card", func() {
		// Header row: 识海同步度 on left, 决策回访 → + 编辑画像 on right
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text(gaugeTitle).Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
			if owner := strings.TrimSpace(firstNonEmpty(id.OwnerName, id.Name)); owner != "" {
				braunTag(owner, nooGold(pal), nooGoldSoft(pal))
			}
			ui.Box().Style(style.Grow(1))
			revBtn := ui.ButtonBase().Key("pulse-goto-decisions").
				Style(
					style.Padding(3, 6),
					style.Radius(6),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(pal.CardHover)),
				).
				Label("决策回访")
			revBtn.Children(func() {
				ui.Text(reviewLinkLbl).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(nooGold(pal)), style.SingleLine(true))
			})
			revBtn.OnClick(func() {
				p.councilSubMode = "decisions"
				p.bump()
				p.SetTab(state.NoosphereTabCouncil)
			})

			editLbl := "编辑画像"
			if p.editingIdentity {
				editLbl = "收起"
			}
			braunBtn(pal, "pulse-edit-id", "edit", editLbl, toneGhost, 24).OnClick(func() {
				p.editingIdentity = !p.editingIdentity
				if p.editingIdentity {
					p.idNameBuf = id.Name
					p.idOwnerBuf = id.OwnerName
					p.idRoleBuf = id.Role
					p.idTaglineBuf = id.Tagline
					p.idBioBuf = id.Bio
					p.idVoiceBuf = id.VoiceStyle
					p.setTextVal(sigIDName, id.Name)
					p.setTextVal(sigIDOwner, id.OwnerName)
					p.setTextVal(sigIDRole, id.Role)
					p.setTextVal(sigIDTagline, id.Tagline)
					p.setTextVal(sigIDBio, id.Bio)
					p.setTextVal(sigIDVoice, id.VoiceStyle)
				}
				p.bump()
			})
		})

		// Center Dial + Big Score + Realm Vitality Bars + 发起推演
		ui.Row().Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Center)).Children(func() {
			braunSyncGauge(pal, scorePct, 118)

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(8)).Children(func() {
				ui.Column().Style(style.Gap(2)).Children(func() {
					ui.Textf("%.0f%%", math.Round(scorePct)).
						Style(style.Font("monospace"), style.FontSize(28), style.FontWeight(760), style.TextColor(pal.Ink), style.SingleLine(true))
					ui.Text(gaugeSub).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true))
				})

				// Realm vitality bars using authoritative overview.Stats.RealmVitality
				if len(snap.overview.Realms) > 0 {
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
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
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
								theme.StatusDot(acc, 6)
								ui.Text(rm.Name).Style(style.FontSize(11.5), style.FontWeight(580), style.TextColor(pal.Ink), style.Width(64), style.SingleLine(true), style.Ellipsis("…"))
								ui.Box().Style(style.Grow(1)).Children(func() {
									braunProgressBar(pal, math.Max(4, ratio), acc, 5)
								})
								ui.Textf("%.0f%%", math.Round(ratio)).
									Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Ink), style.Width(36), style.SingleLine(true), style.NoShrink(true))
							})
						}
					})
				}

				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
					braunBtn(pal, "pulse-goto-council", "compass", "发起推演", toneGhost, 26).OnClick(func() {
						p.councilSubMode = "council"
						p.bump()
						p.SetTab(state.NoosphereTabCouncil)
					})
				})
			})
		})

		// Bottom 3-column stat bar: 节点 / 原则 / 记忆 (matching Image 1)
		ui.Row().
			Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.BorderColor(pal.Border), style.Gap(8), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				renderHeroMetric := func(key, label string, val int, targetTab string) {
					tile := ui.ButtonBase().Key(key).
						Style(
							style.Grow(1),
							style.Basis(0),
							style.Padding(6, 8),
							style.Radius(8),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(pal.CardHover)),
						).
						Label(label)
					tile.Children(func() {
						ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(2)).Children(func() {
							ui.Textf("%d", val).Style(style.Font("monospace"), style.FontSize(19), style.FontWeight(720), style.TextColor(pal.Ink), style.SingleLine(true))
							ui.Text(label).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
						})
					})
					tile.OnClick(func() {
						if targetTab != "" {
							p.SetTab(targetTab)
						}
					})
				}
				renderHeroMetric("hero-stat-ent", "节点", entCount, state.NoosphereTabConstellation)
				renderHeroMetric("hero-stat-pr", "原则", prCount, state.NoosphereTabCodex)
				renderHeroMetric("hero-stat-mem", "记忆", memCount, state.NoosphereTabCodex)
			})

		// Inline identity editor when opened
		if p.editingIdentity {
			braunSubCard(pal, "pulse-id-editor", func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
						ui.Text("称呼").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						braunInput(pal, "id-owner", p.textSig(sigIDOwner), "你的称呼")
					})
					ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
						ui.Text("分身名").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						braunInput(pal, "id-name", p.textSig(sigIDName), "识海 / 数字分身名称")
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
						ui.Text("角色定位").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						braunInput(pal, "id-role", p.textSig(sigIDRole), "如：技术架构师 / 产品负责人")
					})
					ui.Column().Style(style.Grow(1), style.Gap(4)).Children(func() {
						ui.Text("表达风格").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						braunInput(pal, "id-voice", p.textSig(sigIDVoice), "如：简洁直给、结论先行")
					})
				})
				braunInput(pal, "id-tagline", p.textSig(sigIDTagline), "一句座右铭或长期主线…")
				braunTextArea(pal, "id-bio", p.textSig(sigIDBio), "长期背景与决策偏好简介…", 52)
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
					braunBtn(pal, "id-cancel", "", "取消", toneNeutral, 28).OnClick(func() {
						p.editingIdentity = false
						p.bump()
					})
					braunBtn(pal, "id-save", "check", "保存画像", tonePrimary, 28).OnClick(func() {
						updated := id
						updated.Name = strings.TrimSpace(p.textVal(sigIDName))
						updated.OwnerName = strings.TrimSpace(p.textVal(sigIDOwner))
						updated.Role = strings.TrimSpace(p.textVal(sigIDRole))
						updated.Tagline = strings.TrimSpace(p.textVal(sigIDTagline))
						updated.Bio = strings.TrimSpace(p.textVal(sigIDBio))
						updated.VoiceStyle = strings.TrimSpace(p.textVal(sigIDVoice))
						p.saveIdentity(updated)
						p.editingIdentity = false
						p.bump()
					})
				})
			})
		}
	}).Style(style.Grow(1))
}

func (p *Page) renderPulseBriefingCard(pal theme.Palette, snap pageSnapshot) {
	braunCard(pal, "pulse-briefing-card", func() {
		// Header row: 会前简报 | 晨报 晚报
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("会前简报").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true))
			braunBtn(pal, "pulse-br-morning", "", "晨报", toneGhost, 24).OnClick(func() {
				if snap.busyAction != "" {
					return
				}
				p.pulseBriefIndex = 0
				p.bump()
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "morning",
				})
			})
			braunBtn(pal, "pulse-br-evening", "", "晚报", toneGhost, 24).OnClick(func() {
				if snap.busyAction != "" {
					return
				}
				p.pulseBriefIndex = 0
				p.bump()
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    "evening",
				})
			})
		})

		// Topic input + 生成简报 button (matching Image 1)
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Grow(1)).Children(func() {
				braunInput(pal, "pulse-br-topic", p.textSig(sigBriefingTopic), "输入会议主题或人名…")
			})
			genLbl := "生成简报"
			if snap.busyAction == "briefing" {
				genLbl = "生成中…"
			}
			genBtn := ui.ButtonBase().Key("pulse-br-gen").
				Style(
					style.Height(32),
					style.Padding(0, 14),
					style.Radius(8),
					style.Background(pal.Ink),
					style.Hover(style.Opacity(0.9)),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
				).Label(genLbl)

			genBtn.Children(func() {
				ui.Text(genLbl).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.CardBg), style.SingleLine(true))
			})
			genBtn.OnClick(func() {
				if snap.busyAction != "" {
					return
				}
				topic := strings.TrimSpace(p.textVal(sigBriefingTopic))
				kind := "pre_meeting"
				if topic == "" {
					kind = "morning"
				}
				p.pulseBriefIndex = 0
				p.bump()
				p.generateBriefing(api.NoosphereGenerateBriefingRequest{
					RealmID: snap.activeRealmID,
					Kind:    kind,
					Topic:   topic,
				})
			})
		})

		// Historical Briefing Pill Switcher (1:1 PulseSpace.tsx & Image 1)
		if len(snap.briefings) > 1 {
			if p.pulseBriefIndex >= len(snap.briefings) || p.pulseBriefIndex < 0 {
				p.pulseBriefIndex = 0
			}
			ui.Row().Key("pulse-br-switcher").Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
				limit := min(len(snap.briefings), 6)
				for idx := 0; idx < limit; idx++ {
					idx := idx
					br := snap.briefings[idx]
					lbl := truncateRunes(br.Title, 14)
					braunFilterPill(pal, fmt.Sprintf("pulse-br-sw-%d", idx), lbl, p.pulseBriefIndex == idx).OnClick(func() {
						p.pulseBriefIndex = idx
						p.bump()
					})
				}
			})
		}

		if len(snap.briefings) == 0 {
			ui.Column().
				Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(18, 12), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(4)).
				Children(func() {
					ui.Text("尚无最新简报").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Muted))
					ui.Text("点击「晨报 / 晚报」或输入主题生成会前简报").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				})
			return
		}

		safeIdx := p.pulseBriefIndex
		if safeIdx < 0 || safeIdx >= len(snap.briefings) {
			safeIdx = 0
		}
		br := snap.briefings[safeIdx]

		ui.Column().Key("pulse-br-latest-"+br.ID).
			Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.BorderColor(pal.Border), style.Gap(7), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				// Active brief title + subtitle + 推送到语音助手
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(8)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
							ui.Text(br.Title).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink))
							if br.Source == "session_published" {
								braunBadge("识海助手同步", pal.Emerald, pal.EmeraldSoft)
							}
						})
						if br.Subtitle != "" {
							ui.Text(br.Subtitle).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
						}
					})
					if snap.avatarEnabled {
						braunBtn(pal, "pulse-br-push-voice", "volume", "推送到语音助手", toneAccentSoft, 26).OnClick(func() {
							if snap.busyAction != "" {
								return
							}
							p.generateBriefing(api.NoosphereGenerateBriefingRequest{
								RealmID:         snap.activeRealmID,
								Kind:            br.Kind,
								Topic:           firstNonEmpty(br.Topic, br.Title),
								BroadcastAvatar: true,
							})
						})
					}
				})

				// Structured bullets (关键人物 / 待核对承诺 / 守住红线 — 1:1 Image 1)
				hasBullets := len(br.KeyPeople) > 0 || len(br.OpenLoops) > 0 || len(br.Redlines) > 0
				if hasBullets {
					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						if len(br.KeyPeople) > 0 {
							names := make([]string, 0, len(br.KeyPeople))
							for _, kp := range br.KeyPeople {
								if s := strings.TrimSpace(kp.Label); s != "" {
									names = append(names, s)
								}
							}
							if len(names) > 0 {
								renderBriefBulletRow(pal, pal.Blue, "关键人物：", strings.Join(names, " / "))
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
							renderBriefBulletRow(pal, pal.Amber, "待核对承诺：", txt)
						}
						for i, rl := range br.Redlines {
							if i >= 1 {
								break
							}
							renderBriefBulletRow(pal, pal.Orange, "守住红线：", rl.Label)
						}
					})
				} else if br.Summary != "" {
					ui.Text(br.Summary).Style(style.FontSize(12), style.TextColor(pal.Ink), style.LineHeight(1.45))
				}

				if br.OpeningScript != "" {
					ui.Row().
						Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Gap(8)).
						Children(func() {
							ui.Text("开场口径："+br.OpeningScript).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.Grow(1), style.LineHeight(1.4))
							braunBtn(pal, "pulse-br-copy", "copy", "复制", toneGhost, 24).OnClick(func() {
								copyWithToast(p.store, br.OpeningScript, "开场口径")
							})
						})
				}
			})
	}).Style(style.Grow(1))
}

func renderBriefBulletRow(pal theme.Palette, dotCol style.Color, prefix, content string) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Start)).Children(func() {
		ui.Box().Style(style.Padding(5, 0, 0, 0), style.NoShrink(true)).Children(func() {
			theme.StatusDot(dotCol, 5.5)
		})
		ui.Text(prefix+content).Style(style.FontSize(12), style.TextColor(pal.Ink), style.LineHeight(1.45), style.Grow(1))
	})
}

func (p *Page) renderPulseOpenLoopsCard(pal theme.Palette, snap pageSnapshot) {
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

	braunCard(pal, "pulse-loops-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("承诺追踪").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true))
			ui.Textf("共 %d 项", totalLoops).Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
		})

		// Exact Web 4 Open Loop tabs (1:1 PulseSpace.tsx & Image 1):
		// 待对方交付 / 待我跟进 / 停滞预警 / 委派知情
		braunSegmentedTabs(pal, "pulse-loop-tab", []segTabItem{
			{ID: "owed_to_me", Label: "待对方交付", Count: len(owed)},
			{ID: "my_commitments", Label: "待我跟进", Count: len(mine)},
			{ID: "stalled_loops", Label: "停滞预警", Count: len(stalled), Tone: "amber"},
			{ID: "delegated_loops", Label: "委派知情", Count: len(delegated)},
		}, p.pulseLoopTab, func(next string) {
			p.pulseLoopTab = next
			p.bump()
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
			ui.Box().
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text(emptyText).Style(style.FontSize(12), style.TextColor(pal.Subtle))
				})
			return
		}

		loopLimit := 6
		if p.pulseLoopShowAll {
			loopLimit = len(activeItems)
		}
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			for i, lp := range activeItems {
				if i >= loopLimit {
					break
				}
				lp := lp
				accent := pal.Blue
				if lp.Severity == "high" || lp.OverdueDays > 0 {
					accent = pal.Red
				} else if lp.Severity == "medium" || lp.StalledDays >= 3 {
					accent = pal.Amber
				}

				braunAccentCard(pal, "pulse-loop-"+lp.ID, accent, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
						titleLine := lp.Title
						if lp.Counterparty != "" {
							titleLine = lp.Counterparty + " · " + titleLine
						}
						ui.Text(titleLine).Style(style.FontSize(12.8), style.FontWeight(640), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
						if lp.OverdueDays > 0 {
							braunTag(fmt.Sprintf("逾期 %d 天", lp.OverdueDays), pal.Red, pal.RedSoft)
						} else if lp.StalledDays > 0 {
							braunTag(fmt.Sprintf("停滞 %d 天", lp.StalledDays), pal.Amber, pal.AmberSoft)
						} else if lp.StatusLabel != "" {
							braunTag(lp.StatusLabel, pal.Muted, pal.WellBg)
						}
					})

					if lp.MeetingTitle != "" || lp.DueDate != "" {
						ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
							if lp.MeetingTitle != "" {
								ui.Text("来源会议："+lp.MeetingTitle).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
							}
							if lp.DueDate != "" {
								ui.Text("截止："+lp.DueDate).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
						})
					}

					p.mu.RLock()
					nudgeText := p.pulseNudgeDrafts[lp.ID]
					p.mu.RUnlock()
					if nudgeText == "" {
						nudgeText = lp.DraftNudge
					}
					if nudgeText != "" {
						ui.Row().
							Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(7), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Gap(8)).
							Children(func() {
								ui.Text("催办草稿："+nudgeText).Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.Grow(1), style.LineHeight(1.4))
								braunBtn(pal, "loop-copy-"+lp.ID, "copy", "复制", toneGhost, 24).OnClick(func() {
									copyWithToast(p.store, nudgeText, "催办话术")
								})
							})
					}

					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
						if p.pulseLoopTab == "owed_to_me" {
							braunBtn(pal, "loop-nudge-"+lp.ID, "paper-plane", "起草催办", toneAccentSoft, 25).OnClick(func() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "draft_nudge",
								})
							})
							braunBtn(pal, "loop-delegate-"+lp.ID, "branch", "委派知情", toneNeutral, 25).OnClick(func() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "delegate",
								})
							})
						} else if p.pulseLoopTab == "my_commitments" {
							braunBtn(pal, "loop-delegate-"+lp.ID, "branch", "委派知情", toneNeutral, 25).OnClick(func() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "delegate",
								})
							})
						} else if p.pulseLoopTab == "delegated_loops" {
							braunBtn(pal, "loop-restore-"+lp.ID, "rotate-ccw", "恢复跟进", toneNeutral, 25).OnClick(func() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "restore",
								})
							})
						}
						if p.pulseLoopTab == "stalled_loops" && lp.EntityID != "" {
							braunBtn(pal, "loop-ent-"+lp.ID, "orbit", "定位脉络", toneNeutral, 25).OnClick(func() {
								p.constSelectedID = lp.EntityID
								p.constInspectorOpen = true
								p.bump()
								p.SetTab(state.NoosphereTabConstellation)
							})
						} else {
							braunBtn(pal, "loop-close-"+lp.ID, "check", "标记闭环", toneSuccess, 25).OnClick(func() {
								p.resolveLoopWithDraft(api.NoosphereResolveLoopRequest{
									LoopID:  lp.ID,
									RealmID: lp.RealmID,
									Action:  "close",
								})
							})
						}
					})
				})
			}
			if len(activeItems) > 6 {
				ui.Row().Key("pulse-loop-more-row").Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
					if !p.pulseLoopShowAll {
						braunBtn(pal, "pulse-loop-expand", "chevron-down", fmt.Sprintf("展开全部（剩余 %d 条）", len(activeItems)-6), toneGhost, 26).OnClick(func() {
							p.pulseLoopShowAll = true
							p.bump()
						})
					} else {
						braunBtn(pal, "pulse-loop-collapse", "", "收起", toneGhost, 26).OnClick(func() {
							p.pulseLoopShowAll = false
							p.bump()
						})
					}
				})
			}
		})
	})
}

// renderPulseDecisionLogCard renders the 1:1 Web "决策记录与一致率" card right below 会前简报
// with overall agreement rate, "+ 新建研判" inline form, "待我判断 (N)" / "全部记录 (M)" tabs,
// and full interactive DecisionCard items (matching PulseSpace.tsx & Image 1).
func (p *Page) renderPulseDecisionLogCard(
	pal theme.Palette,
	snap pageSnapshot,
	mounts []api.NoosphereToolMount,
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

	braunCard(pal, "pulse-decision-log-card", func() {
		// Header: 决策记录与一致率 + 一致率 XX% · agreed/total | + 新建研判
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
			if bmp := theme.UIIconBitmap("approval-strict"); bmp != nil {
				ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.NoShrink(true))
			}
			ui.Text("决策记录与一致率").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
			if totalDecided > 0 {
				ratePct := int(math.Round(float64(totalAgreed) / float64(totalDecided) * 100))
				braunMonoBadge(fmt.Sprintf("一致率 %d%% · %d/%d", ratePct, totalAgreed, totalDecided), pal.Muted, pal.WellBg)
			}
			ui.Box().Style(style.Grow(1))
			newLbl := "新建研判"
			if p.showNewPF {
				newLbl = "收起表单"
			}
			braunBtn(pal, "pulse-new-pf", "plus", newLbl, toneGhost, 26).OnClick(func() {
				p.showNewPF = !p.showNewPF
				p.bump()
			})
		})

		if p.showNewPF {
			p.renderCreatePreFlightCard(pal, snap)
		}

		// Filter tabs: 待我判断 (N) | 全部记录 (M) [K 未完成]
		ui.Row().Key("pulse-dec-tabs").
			Style(style.Width(style.Fill), style.Gap(14), style.BorderColor(pal.Border), style.Align(style.Center), style.BorderWidth(0, 0, 1, 0)).
			Children(func() {
				renderDecTab := func(id, label string, count int, failedCnt int) {
					active := p.pulseDecisionFilter == id
					w := 520
					btnAttrs := []style.Attr{
						style.Height(32),
						style.Padding(0, 4),
						style.Gap(6),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
					}
					if active {
						w = 680
						btnAttrs = append(btnAttrs, style.TextColor(pal.Ink))
					} else {
						btnAttrs = append(btnAttrs, style.TextColor(pal.Muted), style.Hover(style.TextColor(pal.Ink)))
					}
					btn := ui.ButtonBase().Key("pulse-dec-tab-" + id).
						Style(btnAttrs...).
						Role(ui.RoleTab).
						Label(label)
					btn.Children(func() {
						ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(style.Weight(w)), style.SingleLine(true))
						cntFg, cntBg := pal.Muted, pal.WellBg
						if active && id == "pending" && count > 0 {
							cntFg, cntBg = pal.Orange, pal.OrangeSoft
						}
						braunMonoBadge(fmt.Sprintf("%d", count), cntFg, cntBg)
						if failedCnt > 0 {
							braunMonoBadge(fmt.Sprintf("%d 未完成", failedCnt), pal.Red, pal.RedSoft)
						}
						if active {
							ui.Box().
								Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(2), style.Background(pal.Ink))
						}
					})
					btn.OnClick(func() {
						p.pulseDecisionFilter = id
						p.bump()
					})
				}
				renderDecTab("pending", "待我判断", len(pendingPacks), 0)
				renderDecTab("all", "全部记录", len(items), len(failedPacks))
			})

		// DecisionCard list or calm empty state
		if len(visiblePacks) == 0 {
			ui.Column().
				Style(style.Width(style.Fill), style.Padding(16, 14), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Gap(3)).
				Children(func() {
					title := "当前暂无待判断事项"
					sub := "在「工具挂载中心」挂载外部工具后，识海研判生成的决策卡会同步呈现在对话流与此处。"
					if p.pulseDecisionFilter == "pending" && len(items) > 0 {
						sub = fmt.Sprintf("已有 %d 条历史处理记录，可切换至「全部记录」查看一致率与回执。", len(items))
					} else if p.pulseDecisionFilter == "all" {
						title = "暂无决策记录"
					}
					ui.Text(title).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink))
					ui.Text(sub).Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.LineHeight(1.42))
				})
			return
		}

		ui.Column().Key("pulse-dec-list").Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			decCap := p.pulseDecLimit
			if decCap <= 0 {
				decCap = 25
			}
			limit := len(visiblePacks)
			if p.pulseDecisionFilter == "all" && limit > decCap {
				limit = decCap
			}
			for i := 0; i < limit; i++ {
				p.renderPreFlightPackCard(pal, snap, visiblePacks[i], "pulse")
			}
			if p.pulseDecisionFilter == "all" && (len(visiblePacks) > limit || decCap > 25) {
				ui.Row().Key("pulse-dec-more-row").Style(style.Width(style.Fill), style.Justify(style.Center), style.Gap(8)).Children(func() {
					if len(visiblePacks) > limit {
						braunBtn(pal, "pulse-dec-load-more", "chevron-down", fmt.Sprintf("加载更多（剩余 %d 条）", len(visiblePacks)-limit), toneNeutral, 26).OnClick(func() {
							p.pulseDecLimit = decCap + 25
							p.bump()
						})
					}
					if decCap > 25 {
						braunBtn(pal, "pulse-dec-collapse", "", "收起", toneGhost, 26).OnClick(func() {
							p.pulseDecLimit = 25
							p.bump()
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderPulseProposalsCard(pal theme.Palette, snap pageSnapshot) {
	pending := make([]api.NoosphereProposal, 0)
	for _, pr := range snap.overview.Proposals {
		if pr.Status == "" || pr.Status == "pending" {
			pending = append(pending, pr)
		}
	}

	braunCard(pal, "pulse-proposals-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Text("待收入识海").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
					if len(pending) > 0 {
						braunMonoBadge(fmt.Sprintf("%d 待审", len(pending)), pal.Orange, pal.OrangeSoft)
					}
				})
				ui.Text("由近期会议与对话提取，确认后收入识海").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
			})

			dreamLbl := "立即整理"
			if snap.busyAction == "dream" {
				dreamLbl = "整理中…"
			}
			braunBtn(pal, "pulse-run-dream", "sparkles", dreamLbl, toneGhost, 26).OnClick(func() {
				if snap.busyAction == "" {
					p.runDream(snap.activeRealmID)
				}
			})
		})

		if len(pending) > 1 {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				braunBtn(pal, "prop-accept-all", "check", fmt.Sprintf("全部收入 (%d)", len(pending)), toneSuccess, 26).OnClick(func() {
					p.batchResolveProposals(snap.activeRealmID, "accept")
				})
				braunBtn(pal, "prop-dismiss-all", "x", "全部略过", toneNeutral, 26).OnClick(func() {
					p.batchResolveProposals(snap.activeRealmID, "dismiss")
				})
			})
		}

		if len(pending) == 0 {
			ui.Box().
				Style(style.Width(style.Fill), style.Padding(14, 12), style.Radius(10), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text("暂无待确认记忆。日间新增的会议纪要/待办变更会实时捕获至此，也可点击「立即整理」深度提炼。").
						Style(style.FontSize(12), style.TextColor(pal.Subtle), style.LineHeight(1.42))
				})
			return
		}

		propLimit := 6
		if p.pulsePropShowAll {
			propLimit = len(pending)
		}
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			for i, pr := range pending {
				if i >= propLimit {
					break
				}
				pr := pr
				editing := p.editPropID == pr.ID
				braunSubCard(pal, "prop-"+pr.ID, func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
						braunTag(proposalKindLabel(pr.Kind), pal.Violet, pal.VioletSoft)
						if pct := formatConfidencePct(pr.Confidence); pct != "" {
							braunMonoBadge(pct, pal.Subtle, pal.WellBg)
						}
						ui.Box().Style(style.Grow(1))
						if pr.RealmID != "" {
							ui.Text(realmDisplayName(snap.overview.Realms, pr.RealmID)).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
						} else if pr.CreatedAt != "" {
							ui.Text(formatCompactTime(pr.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
						}
					})

					if editing {
						braunInput(pal, "prop-edit-title-"+pr.ID, p.textSig(sigEditPropTitle), "提案标题")
						braunTextArea(pal, "prop-edit-sum-"+pr.ID, p.textSig(sigEditPropSummary), "提案摘要与说明", 54)
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(6)).Children(func() {
							braunBtn(pal, "prop-edit-cancel-"+pr.ID, "", "取消", toneNeutral, 26).OnClick(func() {
								p.editPropID = ""
								p.bump()
							})
							braunBtn(pal, "prop-edit-save-"+pr.ID, "check", "保存并收入识海", toneSuccess, 26).OnClick(func() {
								editedTitle := strings.TrimSpace(p.textVal(sigEditPropTitle))
								editedSummary := strings.TrimSpace(p.textVal(sigEditPropSummary))
								overrides := map[string]any{}
								if editedTitle != "" {
									overrides["title"] = editedTitle
								}
								if editedSummary != "" {
									overrides["summary"] = editedSummary
								}
								p.resolveProposalWithOverrides(pr.ID, "accept", overrides, snap.activeRealmID)
								p.editPropID = ""
								p.bump()
							})
						})
					} else {
						ui.Text(pr.Title).Style(style.FontSize(13), style.FontWeight(640), style.TextColor(pal.Ink))
						if pr.Summary != "" {
							ui.Text(pr.Summary).Style(style.FontSize(12), style.TextColor(pal.Muted), style.LineHeight(1.42))
						}
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
							braunBtn(pal, "prop-acc-"+pr.ID, "check", "收入识海", toneSuccess, 26).OnClick(func() {
								p.resolveProposal(pr.ID, "accept", snap.activeRealmID)
							})
							braunBtn(pal, "prop-ed-"+pr.ID, "edit", "编辑", toneNeutral, 26).OnClick(func() {
								p.editPropID = pr.ID
								p.editPropTitle = pr.Title
								p.editPropSummary = pr.Summary
								p.setTextVal(sigEditPropTitle, pr.Title)
								p.setTextVal(sigEditPropSummary, pr.Summary)
								p.bump()
							})
							braunBtn(pal, "prop-dis-"+pr.ID, "x", "略过", toneGhost, 26).OnClick(func() {
								p.resolveProposal(pr.ID, "dismiss", snap.activeRealmID)
							})
						})
					}
				})
			}
			if len(pending) > 6 {
				ui.Row().Key("pulse-prop-more-row").Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
					if !p.pulsePropShowAll {
						braunBtn(pal, "pulse-prop-expand", "chevron-down", fmt.Sprintf("展开全部待审（剩余 %d 条）", len(pending)-6), toneGhost, 26).OnClick(func() {
							p.pulsePropShowAll = true
							p.bump()
						})
					} else {
						braunBtn(pal, "pulse-prop-collapse", "", "收起", toneGhost, 26).OnClick(func() {
							p.pulsePropShowAll = false
							p.bump()
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderPulseScheduleRadarCard(pal theme.Palette, snap pageSnapshot) {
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

	braunCard(pal, "pulse-radar-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("跨域日程防冲突").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true))
			ui.Text("仅同步时间与标题").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
		})

		if len(hints) == 0 {
			ui.Box().
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text("未来 14 天内各领域暂无时间冲突安排。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
				})
			return
		}

		radarLimit := 6
		if p.pulseRadarShowAll {
			radarLimit = len(hints)
		}
		// Clean compact single-line rows matching Web PulseSpace.tsx (Image 1)
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			for i, h := range hints {
				if i >= radarLimit {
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

				ui.Row().Key(fmt.Sprintf("radar-item-%d", i)).
					Style(style.Width(style.Fill), style.Padding(5, 4), style.Gap(8), style.Align(style.Center)).
					Children(func() {
						theme.StatusDot(dotCol, 6)
						if rn := strings.TrimSpace(h.RealmName); rn != "" {
							ui.Text(rn).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true), style.NoShrink(true))
						}
						ui.Text(h.Title).Style(style.FontSize(12.2), style.FontWeight(540), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
						if dateStr != "" {
							ui.Text(dateStr).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.NoShrink(true))
						}
					})
			}
			if len(hints) > 6 {
				ui.Row().Key("pulse-radar-more-row").Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
					if !p.pulseRadarShowAll {
						braunBtn(pal, "pulse-radar-expand", "chevron-down", fmt.Sprintf("展开全部日程（剩余 %d 条）", len(hints)-6), toneGhost, 24).OnClick(func() {
							p.pulseRadarShowAll = true
							p.bump()
						})
					} else {
						braunBtn(pal, "pulse-radar-collapse", "", "收起", toneGhost, 24).OnClick(func() {
							p.pulseRadarShowAll = false
							p.bump()
						})
					}
				})
			}
		})
	})
}

func (p *Page) renderPulseMirrorCard(pal theme.Palette, snap pageSnapshot) {
	braunCard(pal, "pulse-mirror-card", func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text("快速推演").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
				ui.Text("按你的红线原则与历史经验给出即时镜面回应").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true))
			})
			braunBtn(pal, "pulse-open-council", "compass", "多视角推演 →", toneGhost, 26).OnClick(func() {
				if prompt := strings.TrimSpace(p.textVal(sigMirrorPrompt)); prompt != "" {
					p.councilPromptBuf = prompt
					p.setTextVal(sigCouncilPrompt, prompt)
				}
				p.councilSubMode = "council"
				p.bump()
				p.SetTab(state.NoosphereTabCouncil)
			})
		})

		chips := []string{
			"梳理本周最需要守住的 1 条边界与优先事项",
			"评估当前待交付承诺中哪项风险最高",
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
			for idx, ch := range chips {
				ch := ch
				chipBtn := ui.ButtonBase().Key(fmt.Sprintf("mirror-chip-%d", idx)).
					Style(
						style.Padding(4, 9),
						style.Radius(99),
						style.Background(pal.WellBg),
						style.BorderWidth(1),
						style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						style.Cursor(style.CursorPointer),
					).
					Label(ch)
				chipBtn.Children(func() {
					ui.Text(ch).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})
				chipBtn.OnClick(func() {
					p.mirrorPromptBuf = ch
					p.setTextVal(sigMirrorPrompt, ch)
				})
			}
		})

		braunTextArea(pal, "pulse-mirror-prompt", p.textSig(sigMirrorPrompt), "输入你正在权衡的问题或场景…", 58)

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			braunFilterPill(pal, "mirror-mode-local", "本地原则推演", p.mirrorMode != "llm").OnClick(func() {
				p.mirrorMode = "local"
				p.bump()
			})
			braunFilterPill(pal, "mirror-mode-llm", "深度模型推演", p.mirrorMode == "llm").OnClick(func() {
				p.mirrorMode = "llm"
				p.bump()
			})
			ui.Box().Style(style.Grow(1))
			runLbl := "按原则推演"
			if snap.busyAction == "mirror" {
				runLbl = "推演中…"
			}
			braunBtn(pal, "pulse-mirror-run", "sparkles", runLbl, tonePrimary, 30).OnClick(func() {
				prompt := strings.TrimSpace(p.textVal(sigMirrorPrompt))
				if snap.busyAction != "" || prompt == "" {
					return
				}
				p.runMirror(api.NoosphereMirrorRequest{
					RealmID: snap.activeRealmID,
					Prompt:  prompt,
					Mode:    p.mirrorMode,
				})
			})
		})

		if snap.mirrorResult != nil && strings.TrimSpace(snap.mirrorResult.Answer) != "" {
			braunSubCard(pal, "pulse-mirror-ans", func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
					braunTag("镜面结论", nooGold(pal), nooGoldSoft(pal))
					if snap.mirrorResult.Model != "" {
						braunMonoBadge(snap.mirrorResult.Model, pal.Subtle, pal.WellBg)
					}
					ui.Box().Style(style.Grow(1))
					braunBtn(pal, "mirror-copy-ans", "copy", "复制", toneGhost, 24).OnClick(func() {
						copyWithToast(p.store, snap.mirrorResult.Answer, "推演结论")
					})
				})
				markdown.View(snap.mirrorResult.Answer, &p.mdOpts).Style(style.Width(style.Fill))
			})
		}
	})
}

// --- Async Pulse Actions ---

func (p *Page) resolveLoopWithDraft(req api.NoosphereResolveLoopRequest) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		if p.pulseNudgeDrafts == nil {
			p.pulseNudgeDrafts = make(map[string]string)
		}
		if req.Action == "draft_nudge" {
			p.pulseNudgeDrafts[req.LoopID] = "你好，跟进一下这项承诺的最新进展，麻烦同步预计完成时间，谢谢！"
		}
		p.mu.Unlock()
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		if res.DraftNudge != "" {
			p.mu.Lock()
			if p.pulseNudgeDrafts == nil {
				p.pulseNudgeDrafts = make(map[string]string)
			}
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
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) saveIdentity(id api.NoosphereIdentity) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		p.overview.Identity = id
		p.mu.Unlock()
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.overview.Identity = saved
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已更新个人画像", state.ToastSuccess, 2*time.Second)
		}
		p.notifyUI()
	}()
}

func (p *Page) resolveProposal(id, action, realmID string) {
	p.resolveProposalWithOverrides(id, action, nil, realmID)
}

func (p *Page) resolveProposalWithOverrides(id, action string, overrides map[string]any, realmID string) {
	if !canFetchClient(p.client) {
		p.mu.Lock()
		for i := range p.overview.Proposals {
			if p.overview.Proposals[i].ID == id {
				if overrides != nil {
					if t, ok := overrides["title"].(string); ok && strings.TrimSpace(t) != "" {
						p.overview.Proposals[i].Title = strings.TrimSpace(t)
					}
					if sum, ok := overrides["summary"].(string); ok && strings.TrimSpace(sum) != "" {
						p.overview.Proposals[i].Summary = strings.TrimSpace(sum)
					}
				}
				if action == "accept" {
					p.overview.Proposals[i].Status = "accepted"
				} else {
					p.overview.Proposals[i].Status = "dismissed"
				}
			}
		}
		p.mu.Unlock()
		p.notifyUI()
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
			p.notifyUI()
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
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) batchResolveProposals(realmID, action string) {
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
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		if p.store != nil {
			p.store.PushToast(fmt.Sprintf("已批量处理 %d 条待确认记忆", n), state.ToastSuccess, 2500*time.Millisecond)
		}
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) captureMemory(req api.NoosphereCaptureRequest) {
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
		p.notifyUI()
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
			p.notifyUI()
			return
		}
		p.mu.Lock()
		p.overview.Memories = append([]api.NoosphereMemory{mem}, p.overview.Memories...)
		p.clearCaptureForm = true
		p.mu.Unlock()
		if p.store != nil {
			p.store.PushToast("已记入识海", state.ToastSuccess, 2*time.Second)
		}
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) triggerAssimilate(realmID string) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "assimilate"
	p.mu.Unlock()
	p.notifyUI()
	go func() {
		ctx, cancel := aiLongCtx()
		defer cancel()
		res, err := p.client.AssimilateNoosphere(ctx, realmID, "", false)
		p.mu.Lock()
		p.busyAction = ""
		p.mu.Unlock()
		if err != nil {
			if p.store != nil {
				p.store.PushToast("同步记忆失败: "+err.Error(), state.ToastError, 3*time.Second)
			}
			p.notifyUI()
			return
		}
		if p.store != nil {
			p.store.PushToast(fmt.Sprintf("同步完成：发现 %d 条待确认记忆", res.CreatedProposals), state.ToastSuccess, 3*time.Second)
		}
		p.loadOverview(p.currentActiveRealmID())
	}()
}

func (p *Page) runMirror(req api.NoosphereMirrorRequest) {
	if !canFetchClient(p.client) {
		return
	}
	p.mu.Lock()
	p.busyAction = "mirror"
	p.mu.Unlock()
	p.notifyUI()
	go func() {
		ctx, cancel := aiLongCtx()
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
		p.notifyUI()
	}()
}
