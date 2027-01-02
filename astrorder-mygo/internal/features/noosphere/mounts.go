package noosphere

import (
	"fmt"
	"math"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// renderToolMountCenterCard renders the full 1:1 native ToolMountCenter (matching ToolMountCenter.tsx)
// used in both Pulse Overview (Left Column) and Codex (Tool Mounts tab).
func (p *Page) renderToolMountCenterCard(
	pal theme.Palette,
	snap pageSnapshot,
	mounts []api.NoosphereToolMount,
	q string,
	keyPrefix string,
) {
	if keyPrefix == "" {
		keyPrefix = "tmc"
	}
	filtered := make([]api.NoosphereToolMount, 0, len(mounts))
	enabledCount := 0
	for _, m := range mounts {
		if m.Enabled {
			enabledCount++
		}
		if q != "" {
			hay := strings.ToLower(m.ResourceName + " " + m.ConnectorName + " " + m.ConnectorID + " " + m.SubtypeName + " " + m.PlaybookHint + " " + m.AutonomyMode + " " + m.Autonomy)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, m)
	}

	realmMap := make(map[string]api.NoosphereRealm, len(snap.overview.Realms))
	var activeRealms []api.NoosphereRealm
	for _, r := range snap.overview.Realms {
		realmMap[r.ID] = r
		if !r.Archived {
			activeRealms = append(activeRealms, r)
		}
	}

	braunCard(pal, keyPrefix+"-mounts-card", func() {
		// Header row: icon + 工具挂载中心 (enabled/total) + [+ 挂载新工具]
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			if bmp := theme.UIIconBitmap("plug"); bmp != nil {
				ui.Image(bmp).Fit(ui.Contain).Style(s.Width(18), s.Height(18), s.NoShrink(true))
			} else if ic := theme.Icon("plug"); ic != nil {
				ui.Icon(ic).Style(s.FontSize(15), s.TextColor(pal.Ink), s.NoShrink(true))
			}
			ui.Textf("工具挂载中心 (%d/%d)", enabledCount, len(mounts)).
				Style(s.FontSize(15), s.FontWeight(700), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))

			addLbl := "挂载新工具"
			addIcon := "plus"
			if p.showAddMount {
				addLbl = "收起面板"
				addIcon = "x"
			}
			addAttrs := []s.Attr{
				s.Height(28),
				s.Padding(0, 11),
				s.Gap(5),
				s.Radius(7),
				s.Align(s.Center),
				s.Cursor(s.CursorPointer),
				s.NoShrink(true),
			}
			if p.showAddMount {
				addAttrs = append(addAttrs, s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.BorderStrong), s.Hover(s.Background(pal.CardHover)))
			} else {
				addAttrs = append(addAttrs, s.Background(pal.Ink), s.Hover(s.Opacity(0.9)))
			}
			addBtn := ui.ButtonBase().Key(keyPrefix + "-add-mount-toggle").Style(addAttrs...).Label(addLbl)
			addBtn.Children(func() {
				fg := pal.CardBg
				if p.showAddMount {
					fg = pal.Ink
				}
				if ic := theme.Icon(addIcon); ic != nil {
					ui.Icon(ic).Style(s.FontSize(12), s.TextColor(fg), s.NoShrink(true))
				}
				ui.Text(addLbl).Style(s.FontSize(11.8), s.FontWeight(640), s.TextColor(fg), s.SingleLine(true))
			})
			addBtn.OnClick(func() {
				p.showAddMount = !p.showAddMount
				if p.showAddMount {
					p.initNewMountDefaults(snap, activeRealms)
					if len(snap.connectors) == 0 && canFetchClient(p.client) {
						p.loadCodex(snap.activeRealmID)
					}
				}
				p.bump()
			})
		})

		// Inline Add Mount Form
		if p.showAddMount {
			p.renderAddMountForm(pal, snap, activeRealms, keyPrefix)
		}

		// Mounted Tools List
		if len(filtered) == 0 {
			ui.Box().
				Style(s.Width(s.Fill), s.Padding(16, 14), s.Radius(9), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border)).
				Children(func() {
					ui.Text("当前域尚未挂载外部工具。点击右上角「挂载新工具」，把需要关注的外部渠道或能力接入本域，识海将自动呈现决策卡并持续学习你的判断标准。").
						Style(s.FontSize(12), s.TextColor(pal.Subtle), s.LineHeight(1.45))
				})
			return
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			for _, m := range filtered {
				m := m
				p.renderSingleToolMountCard(pal, snap, m, realmMap, keyPrefix)
			}
		})
	})
}

func (p *Page) initNewMountDefaults(snap pageSnapshot, activeRealms []api.NoosphereRealm) {
	if p.newMountConnID == "" && len(snap.connectors) > 0 {
		chosen := snap.connectors[0]
		for _, cn := range snap.connectors {
			if cn.Available {
				chosen = cn
				break
			}
		}
		p.newMountConnID = chosen.ID
		p.newMountLabelBuf = chosen.Name
		p.setTextVal(sigNewMountLabel, chosen.Name)
	}
	if p.newMountResourceID == "" {
		p.newMountResourceID = "*"
	}
	if p.newMountTier == "" {
		p.newMountTier = "fast"
	}
	if p.newMountAutoMode == "" {
		p.newMountAutoMode = "manual"
	}
	if p.newMountMinConfPct < 85 || p.newMountMinConfPct > 99 {
		p.newMountMinConfPct = 90
	}
	if p.newMountRealmID == "" {
		if snap.activeRealmID != "" {
			p.newMountRealmID = snap.activeRealmID
		} else if len(activeRealms) > 0 {
			p.newMountRealmID = activeRealms[0].ID
		} else {
			p.newMountRealmID = "realm_work"
		}
	}
}

func (p *Page) renderAddMountForm(
	pal theme.Palette,
	snap pageSnapshot,
	activeRealms []api.NoosphereRealm,
	keyPrefix string,
) {
	p.initNewMountDefaults(snap, activeRealms)

	var selConn *api.NoosphereConnectorInfo
	for i := range snap.connectors {
		if snap.connectors[i].ID == p.newMountConnID {
			selConn = &snap.connectors[i]
			break
		}
	}
	if selConn == nil && len(snap.connectors) > 0 {
		selConn = &snap.connectors[0]
		p.newMountConnID = selConn.ID
	}

	var selRes *api.NoosphereConnectorResource
	if selConn != nil && p.newMountResourceID != "" && p.newMountResourceID != "*" {
		for i := range selConn.Resources {
			if selConn.Resources[i].ID == p.newMountResourceID {
				selRes = &selConn.Resources[i]
				break
			}
		}
	}
	var subtypes []api.NoosphereConnectorSubtype
	if selRes != nil {
		subtypes = selRes.Subtypes
	}

	braunSubCard(pal, keyPrefix+"-mount-add-form", func() {
		realmTitle := "当前域"
		if snap.activeRealmID != "" {
			realmTitle = "「" + realmDisplayName(snap.overview.Realms, snap.activeRealmID) + "」"
		}
		ui.Text("选择要接入"+realmTitle+"的工具能力").Style(s.FontSize(12.5), s.FontWeight(660), s.TextColor(pal.Ink))

		if len(snap.connectors) == 0 {
			ui.Text("当前未发现已注册的工具连接器，可手动输入名称挂载。").Style(s.FontSize(11.5), s.TextColor(pal.Subtle))
			braunInput(pal, keyPrefix+"-mount-label-fallback", p.textSig(sigNewMountLabel), "挂载显示名称（如：研发工单审批）")
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
				for _, cn := range snap.connectors {
					cn := cn
					active := cn.ID == p.newMountConnID
					btnAttrs := []s.Attr{
						s.Padding(7, 10),
						s.Radius(8),
						s.Cursor(s.CursorPointer),
						s.BorderWidth(1),
					}
					if active {
						btnAttrs = append(btnAttrs, s.Background(pal.OrangeSoft), s.BorderColor(pal.Orange.Alpha(0.75)))
					} else {
						btnAttrs = append(btnAttrs, s.Background(pal.CardBg), s.BorderColor(pal.Border), s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.BorderStrong)))
					}
					btn := ui.ButtonBase().Key(keyPrefix + "-conn-" + cn.ID).Style(btnAttrs...).Label(firstNonEmpty(cn.Name, cn.ID))
					btn.Children(func() {
						ui.Column().Style(s.Gap(2)).Children(func() {
							ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Text(firstNonEmpty(cn.Name, cn.ID)).Style(s.FontSize(12), s.FontWeight(640), s.TextColor(pal.Ink), s.SingleLine(true))
								if cn.Available {
									braunBadge("已就绪", pal.Emerald, pal.EmeraldSoft)
								} else {
									braunBadge("未就绪", pal.Muted, pal.WellBg)
								}
							})
							if cn.Description != "" {
								ui.Text(truncateRunes(cn.Description, 34)).Style(s.FontSize(10.5), s.TextColor(pal.Subtle), s.SingleLine(true))
							}
						})
					})
					btn.OnClick(func() {
						p.newMountConnID = cn.ID
						lbl := firstNonEmpty(cn.Name, cn.ID)
						p.newMountLabelBuf = lbl
						p.setTextVal(sigNewMountLabel, lbl)
						p.newMountResourceID = "*"
						p.newMountSubtypeID = ""
						p.bump()
					})
				}
			})
		}

		if selConn != nil && !selConn.Available && selConn.UnavailableReason != "" {
			ui.Box().Style(s.Width(s.Fill), s.Padding(6, 9), s.Radius(7), s.Background(pal.AmberSoft), s.BorderWidth(1), s.BorderColor(pal.Amber.Alpha(0.35))).Children(func() {
				ui.Text(selConn.Name+"暂未就绪："+selConn.UnavailableReason+"（仍可预先挂载，就绪后自动生效）").
					Style(s.FontSize(11), s.TextColor(pal.Amber))
			})
		}

		// Config selectors row
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
			if snap.activeRealmID == "" && len(activeRealms) > 0 {
				ui.Column().Style(s.Grow(1), s.MinWidth(140), s.Gap(3)).Children(func() {
					ui.Text("目标领域").Style(s.FontSize(11), s.TextColor(pal.Muted))
					curRealm := realmDisplayName(activeRealms, p.newMountRealmID)
					selBtn := mountSelectBtn(pal, keyPrefix+"-new-realm", firstNonEmpty(curRealm, "选择领域"))
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						for _, rm := range activeRealms {
							rm := rm
							m.Item(rm.Name).Radio(p.newMountRealmID == rm.ID).OnClick(func() {
								p.newMountRealmID = rm.ID
								p.bump()
							})
						}
					}, popoverMenuOpts(pal))
				})
			}

			if selConn != nil {
				ui.Column().Style(s.Grow(1), s.MinWidth(160), s.Gap(3)).Children(func() {
					ui.Text("监听资源范围").Style(s.FontSize(11), s.TextColor(pal.Muted))
					resLabel := "全部（自动覆盖全部资源）"
					if selRes != nil {
						resLabel = selRes.Name
					}
					selBtn := mountSelectBtn(pal, keyPrefix+"-new-res", resLabel)
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						m.Item("全部（自动覆盖全部资源）").Radio(p.newMountResourceID == "*").OnClick(func() {
							p.newMountResourceID = "*"
							p.newMountSubtypeID = ""
							p.bump()
						})
						for _, res := range selConn.Resources {
							res := res
							m.Item(res.Name).Radio(p.newMountResourceID == res.ID).OnClick(func() {
								p.newMountResourceID = res.ID
								p.newMountSubtypeID = ""
								p.bump()
							})
						}
					}, popoverMenuOpts(pal))
				})
			}

			if len(subtypes) > 0 {
				ui.Column().Style(s.Grow(1), s.MinWidth(150), s.Gap(3)).Children(func() {
					ui.Text("业务子类型（可选）").Style(s.FontSize(11), s.TextColor(pal.Muted))
					subLbl := "全部子类型"
					for _, st := range subtypes {
						if st.ID == p.newMountSubtypeID {
							subLbl = st.Name
							break
						}
					}
					selBtn := mountSelectBtn(pal, keyPrefix+"-new-sub", subLbl)
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						m.Item("全部子类型").Radio(p.newMountSubtypeID == "").OnClick(func() {
							p.newMountSubtypeID = ""
							p.bump()
						})
						for _, st := range subtypes {
							st := st
							m.Item(st.Name).Radio(p.newMountSubtypeID == st.ID).OnClick(func() {
								p.newMountSubtypeID = st.ID
								p.bump()
							})
						}
					}, popoverMenuOpts(pal))
				})
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(160), s.Gap(3)).Children(func() {
				ui.Text("研判模型档位").Style(s.FontSize(11), s.TextColor(pal.Muted))
				tierLbl := mountTierLabel(p.newMountTier)
				selBtn := mountSelectBtn(pal, keyPrefix+"-new-tier", tierLbl)
				selBtn.PopoverMenuButton(func(m *ui.Menu) {
					m.Item("快速初判 + 不确定升级").Radio(p.newMountTier != "flagship").OnClick(func() {
						p.newMountTier = "fast"
						p.bump()
					})
					m.Item("主力 Agent 研判").Radio(p.newMountTier == "flagship").OnClick(func() {
						p.newMountTier = "flagship"
						p.bump()
					})
				}, popoverMenuOpts(pal))
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(150), s.Gap(3)).Children(func() {
				ui.Text("执行托管模式").Style(s.FontSize(11), s.TextColor(pal.Muted))
				modeLbl := mountAutonomyLabel(p.newMountAutoMode)
				selBtn := mountSelectBtn(pal, keyPrefix+"-new-auto", modeLbl)
				selBtn.PopoverMenuButton(func(m *ui.Menu) {
					m.Item("人工确认").Radio(p.newMountAutoMode != "auto_high_confidence").OnClick(func() {
						p.newMountAutoMode = "manual"
						p.bump()
					})
					m.Item("高置信度自动托管").Radio(p.newMountAutoMode == "auto_high_confidence").OnClick(func() {
						p.newMountAutoMode = "auto_high_confidence"
						p.bump()
					})
				}, popoverMenuOpts(pal))
			})
		})

		if p.newMountAutoMode == "auto_high_confidence" {
			renderConfidenceThresholdBar(pal, keyPrefix+"-new-conf", "自动托管置信度门槛", p.newMountMinConfPct, func(next int) {
				p.newMountMinConfPct = next
				p.bump()
			})
		}

		braunInput(pal, keyPrefix+"-new-hint", p.textSig(sigNewMountPlaybookHint), "补充偏好说明（可选，例如：优先提示高风险变更）")

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			mountCheckToggle(pal, keyPrefix+"-new-im", "有待判断事项时同步推送 IM", p.newMountNotifyIM).OnClick(func() {
				p.newMountNotifyIM = !p.newMountNotifyIM
				p.bump()
			})
			ui.Box().Style(s.Grow(1))
			braunBtn(pal, keyPrefix+"-new-cancel", "", "取消", toneGhost, 26).OnClick(func() {
				p.showAddMount = false
				p.bump()
			})
			saveLbl := "挂载到当前域"
			if snap.activeRealmID == "" && p.newMountRealmID != "" {
				saveLbl = "挂载到「" + realmDisplayName(activeRealms, p.newMountRealmID) + "」"
			}
			braunBtn(pal, keyPrefix+"-new-save", "check", saveLbl, tonePrimary, 26).OnClick(func() {
				effRealm := firstNonEmpty(snap.activeRealmID, p.newMountRealmID, "realm_work")
				connID := firstNonEmpty(p.newMountConnID, "custom")
				connName := connID
				resID := firstNonEmpty(p.newMountResourceID, "*")
				resName := "全部"
				labelVal := strings.TrimSpace(p.textVal(sigNewMountLabel))
				if selConn != nil {
					connName = firstNonEmpty(selConn.Name, selConn.ID)
				} else if labelVal != "" {
					resName = labelVal
				}
				if selRes != nil {
					resName = selRes.Name
				}
				subName := ""
				for _, st := range subtypes {
					if st.ID == p.newMountSubtypeID {
						subName = st.Name
						break
					}
				}
				p.upsertMount(api.NoosphereToolMount{
					RealmID:            effRealm,
					ConnectorID:        connID,
					ConnectorName:      connName,
					ResourceID:         resID,
					ResourceName:       resName,
					SubtypeID:          p.newMountSubtypeID,
					SubtypeName:        subName,
					Enabled:            true,
					ReasoningTier:      firstNonEmpty(p.newMountTier, "fast"),
					EscalateToFlagship: p.newMountTier != "flagship",
					AutonomyMode:       firstNonEmpty(p.newMountAutoMode, "manual"),
					AutoMinConfidence:  math.Round(float64(p.newMountMinConfPct)) / 100.0,
					NotifyIM:           p.newMountNotifyIM,
					PlaybookHint:       strings.TrimSpace(p.textVal(sigNewMountPlaybookHint)),
				})
				p.showAddMount = false
				p.newMountPlaybookHint = ""
				p.setTextVal(sigNewMountPlaybookHint, "")
				p.newMountResourceID = "*"
				p.newMountSubtypeID = ""
				p.bump()
			})
		})
	})
}

func (p *Page) renderSingleToolMountCard(
	pal theme.Palette,
	snap pageSnapshot,
	m api.NoosphereToolMount,
	realmMap map[string]api.NoosphereRealm,
	keyPrefix string,
) {
	connLbl := firstNonEmpty(m.ConnectorName, m.ConnectorID)
	resLbl := strings.TrimSpace(m.ResourceName)
	if resLbl == "" {
		if m.ResourceID == "*" {
			resLbl = "全部"
		} else {
			resLbl = m.ResourceID
		}
	}
	displayTitle := connLbl
	if resLbl != "" && resLbl != connLbl {
		if displayTitle != "" {
			displayTitle += " · " + resLbl
		} else {
			displayTitle = resLbl
		}
	}
	if displayTitle == "" {
		displayTitle = m.ID
	}

	confirmDel := p.mountConfirmDelID == m.ID
	confPct := int(math.Round((m.AutoMinConfidence) * 100))
	if confPct < 85 {
		if m.AutoMinConfidence == 0 {
			confPct = 90
		} else {
			confPct = 85
		}
	}
	if confPct > 99 {
		confPct = 99
	}

	bg := pal.CardBg
	if !m.Enabled {
		bg = pal.WellBg.Alpha(0.75)
	}

	ui.Column().Key(keyPrefix+"-mount-"+m.ID).
		Style(s.Width(s.Fill), s.Padding(12, 14), s.Gap(9), s.Radius(10), s.Background(bg), s.BorderWidth(1), s.BorderColor(pal.Border)).
		Children(func() {
			// Header row: icon + name + pills + [enabled toggle] + [delete]
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				if ic := theme.Icon(resolveConnectorIconName(m.ConnectorID)); ic != nil {
					ui.Icon(ic).Style(s.FontSize(15), s.TextColor(pal.Ink), s.NoShrink(true))
				}
				ui.Column().Style(s.Grow(1), s.MinWidth(160), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(func() {
						ui.Text(displayTitle).Style(s.FontSize(13), s.FontWeight(660), s.TextColor(pal.Ink), s.SingleLine(true), s.Ellipsis("…"))
						if m.SubtypeName != "" {
							braunMonoBadge(m.SubtypeName, pal.Muted, pal.WellBg)
						}
						if snap.activeRealmID == "" && m.RealmID != "" {
							if rm, ok := realmMap[m.RealmID]; ok && rm.Name != "" {
								braunMonoBadge(rm.Name, pal.Muted, pal.WellBg)
							}
						}
					})
					if strings.TrimSpace(m.PlaybookHint) != "" {
						ui.Text("偏好："+m.PlaybookHint).Style(s.FontSize(11), s.TextColor(pal.Muted))
					}
				})

				// Enabled checkbox toggle (matching ToolMountCenter.tsx: 已启用 / 已暂停)
				togLbl := "已暂停"
				if m.Enabled {
					togLbl = "已启用"
				}
				accLbl := "停用挂载 " + firstNonEmpty(m.ResourceName, m.ConnectorName)
				if !m.Enabled {
					accLbl = "启用挂载 " + firstNonEmpty(m.ResourceName, m.ConnectorName)
				}
				togBtn := mountCheckToggle(pal, keyPrefix+"-en-"+m.ID, togLbl, m.Enabled).Label(accLbl)
				togBtn.OnClick(func() {
					upd := m
					upd.Enabled = !m.Enabled
					p.upsertMount(upd)
				})

				if confirmDel {
					braunBtn(pal, keyPrefix+"-del-ok-"+m.ID, "", "确认移除", toneDanger, 24).OnClick(func() {
						p.mountConfirmDelID = ""
						p.bump()
						p.deleteMount(m.ID, snap.activeRealmID)
					})
					braunBtn(pal, keyPrefix+"-del-no-"+m.ID, "", "取消", toneGhost, 24).OnClick(func() {
						p.mountConfirmDelID = ""
						p.bump()
					})
				} else {
					delBtn := ui.ButtonBase().Key(keyPrefix+"-del-"+m.ID).
						Style(
							s.Width(24),
							s.Height(24),
							s.Radius(6),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.Cursor(s.CursorPointer),
							s.NoShrink(true),
							s.Hover(s.Background(pal.RedSoft)),
						).Label("移除挂载 " + displayTitle).
						Tooltip("移除该挂载")
					delBtn.Children(func() {
						if ic := theme.Icon("trash"); ic != nil {
							ui.Icon(ic).Style(s.FontSize(13), s.TextColor(pal.Subtle))
						}
					})
					delBtn.OnClick(func() {
						p.mountConfirmDelID = m.ID
						p.bump()
					})
				}
			})

			// Agreement stats strip
			if m.Stats != nil && m.Stats.Total > 0 {
				ratePct := int(math.Round(m.Stats.AgreementRate * 100))
				ui.Row().
					Style(s.Width(s.Fill), s.Padding(6, 10), s.Radius(7), s.Background(pal.WellBg), s.BorderWidth(1), s.BorderColor(pal.Border), s.Align(s.Center), s.Gap(8), s.Wrap(true)).
					Children(func() {
						ui.Textf("已判断 %d 次 · 一致率 %d%% · 连续一致 %d 次",
							m.Stats.Total, ratePct, m.Stats.ConsecutiveAgreed).
							Style(s.FontSize(11.5), s.FontWeight(580), s.TextColor(pal.Ink), s.Grow(1))
						if m.Stats.ReadyForAuto && m.AutonomyMode != "auto_high_confidence" {
							inv := braunBtn(pal, keyPrefix+"-auto-inv-"+m.ID, "sparkles",
								fmt.Sprintf("已连续一致 %d 次，可开启自动托管", m.Stats.ConsecutiveAgreed), toneAccentSoft, 23)
							inv.OnClick(func() {
								upd := m
								upd.AutonomyMode = "auto_high_confidence"
								if upd.AutoMinConfidence <= 0 {
									upd.AutoMinConfidence = 0.90
								}
								p.upsertMount(upd)
							})
						}
					})
			}

			// Subtype stats pills
			if len(m.SubtypeStats) > 0 {
				stKeys := make([]string, 0, len(m.SubtypeStats))
				for k, st := range m.SubtypeStats {
					if st.Total > 0 {
						stKeys = append(stKeys, k)
					}
				}
				sort.Strings(stKeys)
				if len(stKeys) > 0 {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
						for _, sk := range stKeys {
							sv := m.SubtypeStats[sk]
							pct := int(math.Round(sv.AgreementRate * 100))
							braunMonoBadge(fmt.Sprintf("%s: %d%% (%d/%d)", sk, pct, sv.Agreed, sv.Total), pal.Muted, pal.WellBg)
						}
					})
				}
			}

			// Inline 2-column config dropdowns: 推理档位 & 托管模式
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Wrap(true)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(170), s.Gap(3)).Children(func() {
					ui.Text("推理档位").Style(s.FontSize(11), s.TextColor(pal.Subtle))
					tierBtn := mountSelectBtn(pal, keyPrefix+"-tier-"+m.ID, mountTierLabel(m.ReasoningTier))
					tierBtn.PopoverMenuButton(func(menu *ui.Menu) {
						menu.Item("快速初判 + 不确定升级").Radio(m.ReasoningTier != "flagship").OnClick(func() {
							upd := m
							upd.ReasoningTier = "fast"
							upd.EscalateToFlagship = true
							p.upsertMount(upd)
						})
						menu.Item("主力 Agent 研判").Radio(m.ReasoningTier == "flagship").OnClick(func() {
							upd := m
							upd.ReasoningTier = "flagship"
							upd.EscalateToFlagship = false
							p.upsertMount(upd)
						})
					}, popoverMenuOpts(pal))
				})

				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(150), s.Gap(3)).Children(func() {
					ui.Text("托管模式").Style(s.FontSize(11), s.TextColor(pal.Subtle))
					autoBtn := mountSelectBtn(pal, keyPrefix+"-auto-"+m.ID, mountAutonomyLabel(m.AutonomyMode))
					autoBtn.PopoverMenuButton(func(menu *ui.Menu) {
						menu.Item("人工确认").Radio(m.AutonomyMode != "auto_high_confidence").OnClick(func() {
							upd := m
							upd.AutonomyMode = "manual"
							p.upsertMount(upd)
						})
						menu.Item("高置信度自动托管").Radio(m.AutonomyMode == "auto_high_confidence").OnClick(func() {
							upd := m
							upd.AutonomyMode = "auto_high_confidence"
							if upd.AutoMinConfidence <= 0 {
								upd.AutoMinConfidence = 0.90
							}
							p.upsertMount(upd)
						})
					}, popoverMenuOpts(pal))
				})
			})

			// Footer row: Confidence threshold (if auto_high_confidence) + IM notify toggle
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
				if m.AutonomyMode == "auto_high_confidence" {
					ui.Box().Style(s.Grow(1), s.MinWidth(200)).Children(func() {
						renderConfidenceThresholdBar(pal, keyPrefix+"-conf-"+m.ID, "置信度门槛", confPct, func(next int) {
							upd := m
							upd.AutoMinConfidence = math.Round(float64(next)) / 100.0
							p.upsertMount(upd)
						})
					})
				}
				mountCheckToggle(pal, keyPrefix+"-im-"+m.ID, "IM 转发提醒", m.NotifyIM).OnClick(func() {
					upd := m
					upd.NotifyIM = !m.NotifyIM
					p.upsertMount(upd)
				})
			})
		})
}

func mountSelectBtn(pal theme.Palette, key, label string) ui.Element {
	btn := ui.ButtonBase().Key(key).
		Style(
			s.Width(s.Fill),
			s.Height(30),
			s.Padding(0, 10),
			s.Gap(6),
			s.Radius(7),
			s.Background(pal.CardBg),
			s.BorderWidth(1),
			s.BorderColor(pal.Border),
			s.Hover(s.Background(pal.CardHover), s.BorderColor(pal.BorderStrong)),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
		).
		Label(label)
	btn.Children(func() {
		ui.Text(label).Style(s.FontSize(12), s.FontWeight(540), s.TextColor(pal.Ink), s.Grow(1), s.SingleLine(true), s.Ellipsis("…"))
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(ic).Style(s.FontSize(12), s.TextColor(pal.Subtle), s.NoShrink(true))
		}
	})
	return btn
}

func mountCheckToggle(pal theme.Palette, key, label string, checked bool) ui.Element {
	btn := ui.ButtonBase().Key(key).
		Style(
			s.Height(24),
			s.Padding(0, 4),
			s.Gap(6),
			s.Radius(6),
			s.Align(s.Center),
			s.Cursor(s.CursorPointer),
			s.NoShrink(true),
			s.Hover(s.Background(pal.CardHover)),
		).Label(label)
	btn.Children(func() {
		boxAttrs := []s.Attr{
			s.Width(14),
			s.Height(14),
			s.Radius(3.5),
			s.BorderWidth(1),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
		}
		if checked {
			boxAttrs = append(boxAttrs, s.Background(nooGold(pal)), s.BorderColor(nooGold(pal)))
		} else {
			boxAttrs = append(boxAttrs, s.Background(pal.CardBg), s.BorderColor(pal.BorderStrong))
		}
		ui.Box().Style(boxAttrs...).Children(func() {
			if checked {
				ui.Text("✓").Style(s.FontSize(10), s.FontWeight(800), s.TextColor(s.Hex("#FFFFFF")), s.SingleLine(true))
			}
		})
		ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(540), s.TextColor(pal.Muted), s.SingleLine(true))
	})
	return btn
}

func renderConfidenceThresholdBar(pal theme.Palette, key, label string, pct int, onChange func(int)) {
	if pct < 85 {
		pct = 85
	}
	if pct > 99 {
		pct = 99
	}
	ratio := float64(pct-85) / float64(99-85) * 100.0
	ui.Row().Key(key).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(label).Style(s.FontSize(11), s.TextColor(pal.Subtle), s.SingleLine(true), s.NoShrink(true))
		braunBtn(pal, key+"-dec", "", "-", toneNeutral, 22).Label("降低" + label).OnClick(func() {
			if pct > 85 && onChange != nil {
				onChange(pct - 1)
			}
		})
		ui.Box().Style(s.Grow(1)).Children(func() {
			braunProgressBar(pal, ratio, nooGold(pal), 5)
		})
		braunBtn(pal, key+"-inc", "", "+", toneNeutral, 22).Label("提高" + label).OnClick(func() {
			if pct < 99 && onChange != nil {
				onChange(pct + 1)
			}
		})
		ui.Textf("%d%%", pct).Style(s.Font("monospace"), s.FontSize(11.5), s.FontWeight(650), s.TextColor(pal.Ink), s.SingleLine(true), s.NoShrink(true))
	})
}

func mountTierLabel(tier string) string {
	if strings.EqualFold(strings.TrimSpace(tier), "flagship") {
		return "主力 Agent 研判"
	}
	return "快速初判 + 不确定升级"
}

func mountAutonomyLabel(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "auto_high_confidence") {
		return "高置信度自动托管"
	}
	return "人工确认"
}

func resolveConnectorIconName(connectorID string) string {
	switch strings.ToLower(strings.TrimSpace(connectorID)) {
	case "web_sentinel", "oa_sentinel", "oa":
		return "globe"
	case "meetings":
		return "mic"
	case "gitlab_ci":
		return "branch"
	case "im_bridge":
		return "chat"
	case "bastion_ssh":
		return "terminal"
	case "todos":
		return "tasks"
	default:
		return "plug"
	}
}
