package noosphere

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/theme"
)

// renderToolMountCenterCard renders the full 1:1 native ToolMountCenter (matching ToolMountCenter.tsx)
// used in both Pulse Overview (Left Column) and Codex (Tool Mounts tab).
func (p *Page) renderToolMountCenterCard(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	mounts []api.NoosphereToolMount,
	q string,
	keyPrefix string,
	svc ui.Services,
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

	braunCard(c, pal, keyPrefix+"-mounts-card", func() {
		// Header row: icon + 工具挂载中心 (enabled/total) + [+ 挂载新工具]
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if bmp := theme.UIIconBitmap("plug"); bmp != nil {
				ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Shrink(0)
			} else if ic := theme.Icon("plug"); ic != nil {
				ui.Icon(c, ic).FontSize(15).TextColor(pal.Ink).Shrink(0)
			}
			ui.Text(c, fmt.Sprintf("工具挂载中心 (%d/%d)", enabledCount, len(mounts))).
				FontSize(15).
				FontWeight(700).
				TextColor(pal.Ink).
				Grow(1).
				SingleLine().
				Ellipsis("…")

			addLbl := "挂载新工具"
			addIcon := "plus"
			if p.showAddMount {
				addLbl = "收起面板"
				addIcon = "x"
			}
			addBtn := ui.ButtonBase(c.Key(keyPrefix + "-add-mount-toggle")).
				Height(28).
				Padding(0, 11).
				Gap(5).
				Radius(7).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Label(addLbl).
				Shrink(0)
			if p.showAddMount {
				addBtn.Background(pal.WellBg).Border(1, pal.BorderStrong)
			} else {
				addBtn.Background(pal.Ink)
			}
			addBtn.Children(func() {
				fg := pal.CardBg
				if p.showAddMount {
					fg = pal.Ink
				}
				if ic := theme.Icon(addIcon); ic != nil {
					ui.Icon(c, ic).FontSize(12).TextColor(fg).Shrink(0)
				}
				ui.Text(c, addLbl).FontSize(11.8).FontWeight(640).TextColor(fg).SingleLine()
			})
			if addBtn.Clicked() {
				p.showAddMount = !p.showAddMount
				if p.showAddMount {
					p.initNewMountDefaults(snap, activeRealms)
					if len(snap.connectors) == 0 && canFetchClient(p.client) {
						p.loadCodex(snap.activeRealmID, svc)
					}
				}
			}
		})

		// Inline Add Mount Form
		if p.showAddMount {
			p.renderAddMountForm(c, pal, snap, activeRealms, keyPrefix, svc)
		}

		// Mounted Tools List
		if len(filtered) == 0 {
			ui.Box(c).
				FillWidth().
				Padding(16, 14).
				Radius(9).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, "当前域尚未挂载外部工具。点击右上角「挂载新工具」，把需要关注的外部渠道或能力接入本域，识海将自动呈现决策卡并持续学习你的判断标准。").
						FontSize(12).
						TextColor(pal.Subtle).
						LineHeight(1.45)
				})
			return
		}

		ui.Column(c).FillWidth().Gap(10).Children(func() {
			for _, m := range filtered {
				m := m
				p.renderSingleToolMountCard(c, pal, snap, m, realmMap, keyPrefix, svc)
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
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	activeRealms []api.NoosphereRealm,
	keyPrefix string,
	svc ui.Services,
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

	braunSubCard(c, pal, keyPrefix+"-mount-add-form", func() {
		realmTitle := "当前域"
		if snap.activeRealmID != "" {
			realmTitle = "「" + realmDisplayName(snap.overview.Realms, snap.activeRealmID) + "」"
		}
		ui.Text(c, "选择要接入"+realmTitle+"的工具能力").FontSize(12.5).FontWeight(660).TextColor(pal.Ink)

		if len(snap.connectors) == 0 {
			ui.Text(c, "当前未发现已注册的工具连接器，可手动输入名称挂载。").FontSize(11.5).TextColor(pal.Subtle)
			braunInput(c, pal, keyPrefix+"-mount-label-fallback", &p.newMountLabelBuf, "挂载显示名称（如：研发工单审批）")
		} else {
			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				for _, cn := range snap.connectors {
					cn := cn
					active := cn.ID == p.newMountConnID
					btn := ui.ButtonBase(c.Key(keyPrefix + "-conn-" + cn.ID)).
						Padding(7, 10).
						Radius(8).
						Cursor(ui.CursorPointer).
						Label(firstNonEmpty(cn.Name, cn.ID))
					if active {
						btn.Background(pal.OrangeSoft).Border(1, pal.Orange.Alpha(0.75))
					} else {
						btn.Background(pal.CardBg).Border(1, pal.Border)
					}
					btn.Children(func() {
						ui.Column(c).Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, firstNonEmpty(cn.Name, cn.ID)).FontSize(12).FontWeight(640).TextColor(pal.Ink).SingleLine()
								if cn.Available {
									braunBadge(c, "已就绪", pal.Emerald, pal.EmeraldSoft)
								} else {
									braunBadge(c, "未就绪", pal.Muted, pal.WellBg)
								}
							})
							if cn.Description != "" {
								ui.Text(c, truncateRunes(cn.Description, 34)).FontSize(10.5).TextColor(pal.Subtle).SingleLine()
							}
						})
					})
					if btn.Clicked() {
						p.newMountConnID = cn.ID
						p.newMountLabelBuf = firstNonEmpty(cn.Name, cn.ID)
						p.newMountResourceID = "*"
						p.newMountSubtypeID = ""
					}
				}
			})
		}

		if selConn != nil && !selConn.Available && selConn.UnavailableReason != "" {
			ui.Box(c).FillWidth().Padding(6, 9).Radius(7).Background(pal.AmberSoft).Border(1, pal.Amber.Alpha(0.35)).Children(func() {
				ui.Text(c, selConn.Name+"暂未就绪："+selConn.UnavailableReason+"（仍可预先挂载，就绪后自动生效）").
					FontSize(11).TextColor(pal.Amber)
			})
		}

		// Config selectors row
		ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
			if snap.activeRealmID == "" && len(activeRealms) > 0 {
				ui.Column(c).Grow(1).MinWidth(140).Gap(3).Children(func() {
					ui.Text(c, "目标领域").FontSize(11).TextColor(pal.Muted)
					curRealm := realmDisplayName(activeRealms, p.newMountRealmID)
					selBtn := mountSelectBtn(c, pal, keyPrefix+"-new-realm", firstNonEmpty(curRealm, "选择领域"))
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						for _, rm := range activeRealms {
							rm := rm
							if m.Item(rm.Name).Radio(p.newMountRealmID == rm.ID).Chosen() {
								p.newMountRealmID = rm.ID
							}
						}
					}, popoverMenuOpts(pal))
				})
			}

			if selConn != nil {
				ui.Column(c).Grow(1).MinWidth(160).Gap(3).Children(func() {
					ui.Text(c, "监听资源范围").FontSize(11).TextColor(pal.Muted)
					resLabel := "全部（自动覆盖全部资源）"
					if selRes != nil {
						resLabel = selRes.Name
					}
					selBtn := mountSelectBtn(c, pal, keyPrefix+"-new-res", resLabel)
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						if m.Item("全部（自动覆盖全部资源）").Radio(p.newMountResourceID == "*").Chosen() {
							p.newMountResourceID = "*"
							p.newMountSubtypeID = ""
						}
						for _, res := range selConn.Resources {
							res := res
							if m.Item(res.Name).Radio(p.newMountResourceID == res.ID).Chosen() {
								p.newMountResourceID = res.ID
								p.newMountSubtypeID = ""
							}
						}
					}, popoverMenuOpts(pal))
				})
			}

			if len(subtypes) > 0 {
				ui.Column(c).Grow(1).MinWidth(150).Gap(3).Children(func() {
					ui.Text(c, "业务子类型（可选）").FontSize(11).TextColor(pal.Muted)
					subLbl := "全部子类型"
					for _, st := range subtypes {
						if st.ID == p.newMountSubtypeID {
							subLbl = st.Name
							break
						}
					}
					selBtn := mountSelectBtn(c, pal, keyPrefix+"-new-sub", subLbl)
					selBtn.PopoverMenuButton(func(m *ui.Menu) {
						if m.Item("全部子类型").Radio(p.newMountSubtypeID == "").Chosen() {
							p.newMountSubtypeID = ""
						}
						for _, st := range subtypes {
							st := st
							if m.Item(st.Name).Radio(p.newMountSubtypeID == st.ID).Chosen() {
								p.newMountSubtypeID = st.ID
							}
						}
					}, popoverMenuOpts(pal))
				})
			}
		})

		ui.Row(c).FillWidth().Gap(8).Wrap().Children(func() {
			ui.Column(c).Grow(1).MinWidth(160).Gap(3).Children(func() {
				ui.Text(c, "研判模型档位").FontSize(11).TextColor(pal.Muted)
				tierLbl := mountTierLabel(p.newMountTier)
				selBtn := mountSelectBtn(c, pal, keyPrefix+"-new-tier", tierLbl)
				selBtn.PopoverMenuButton(func(m *ui.Menu) {
					if m.Item("快速初判 + 不确定升级").Radio(p.newMountTier != "flagship").Chosen() {
						p.newMountTier = "fast"
					}
					if m.Item("主力 Agent 研判").Radio(p.newMountTier == "flagship").Chosen() {
						p.newMountTier = "flagship"
					}
				}, popoverMenuOpts(pal))
			})

			ui.Column(c).Grow(1).MinWidth(150).Gap(3).Children(func() {
				ui.Text(c, "执行托管模式").FontSize(11).TextColor(pal.Muted)
				modeLbl := mountAutonomyLabel(p.newMountAutoMode)
				selBtn := mountSelectBtn(c, pal, keyPrefix+"-new-auto", modeLbl)
				selBtn.PopoverMenuButton(func(m *ui.Menu) {
					if m.Item("人工确认").Radio(p.newMountAutoMode != "auto_high_confidence").Chosen() {
						p.newMountAutoMode = "manual"
					}
					if m.Item("高置信度自动托管").Radio(p.newMountAutoMode == "auto_high_confidence").Chosen() {
						p.newMountAutoMode = "auto_high_confidence"
					}
				}, popoverMenuOpts(pal))
			})
		})

		if p.newMountAutoMode == "auto_high_confidence" {
			renderConfidenceThresholdBar(c, pal, keyPrefix+"-new-conf", "自动托管置信度门槛", p.newMountMinConfPct, func(next int) {
				p.newMountMinConfPct = next
			})
		}

		braunInput(c, pal, keyPrefix+"-new-hint", &p.newMountPlaybookHint, "补充偏好说明（可选，例如：优先提示高风险变更）")

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			if mountCheckToggle(c, pal, keyPrefix+"-new-im", "有待判断事项时同步推送 IM", p.newMountNotifyIM).Clicked() {
				p.newMountNotifyIM = !p.newMountNotifyIM
			}
			ui.Box(c).Grow(1)
			if braunBtn(c, pal, keyPrefix+"-new-cancel", "", "取消", toneGhost, 26).Clicked() {
				p.showAddMount = false
			}
			saveLbl := "挂载到当前域"
			if snap.activeRealmID == "" && p.newMountRealmID != "" {
				saveLbl = "挂载到「" + realmDisplayName(activeRealms, p.newMountRealmID) + "」"
			}
			if braunBtn(c, pal, keyPrefix+"-new-save", "check", saveLbl, tonePrimary, 26).Clicked() {
				effRealm := firstNonEmpty(snap.activeRealmID, p.newMountRealmID, "realm_work")
				connID := firstNonEmpty(p.newMountConnID, "custom")
				connName := connID
				resID := firstNonEmpty(p.newMountResourceID, "*")
				resName := "全部"
				if selConn != nil {
					connName = firstNonEmpty(selConn.Name, selConn.ID)
				} else if strings.TrimSpace(p.newMountLabelBuf) != "" {
					resName = strings.TrimSpace(p.newMountLabelBuf)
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
					PlaybookHint:       strings.TrimSpace(p.newMountPlaybookHint),
				}, svc)
				p.showAddMount = false
				p.newMountPlaybookHint = ""
				p.newMountResourceID = "*"
				p.newMountSubtypeID = ""
			}
		})
	})
}

func (p *Page) renderSingleToolMountCard(
	c *ui.Context,
	pal theme.Palette,
	snap pageSnapshot,
	m api.NoosphereToolMount,
	realmMap map[string]api.NoosphereRealm,
	keyPrefix string,
	svc ui.Services,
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

	ui.Column(c.Key(keyPrefix+"-mount-"+m.ID)).
		FillWidth().
		Padding(12, 14).
		Gap(9).
		Radius(10).
		Background(bg).
		Border(1, pal.Border).
		Children(func() {
			// Header row: icon + name + pills + [enabled toggle] + [delete]
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				if ic := theme.Icon(resolveConnectorIconName(m.ConnectorID)); ic != nil {
					ui.Icon(c, ic).FontSize(15).TextColor(pal.Ink).Shrink(0)
				}
				ui.Column(c).Grow(1).MinWidth(160).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Text(c, displayTitle).FontSize(13).FontWeight(660).TextColor(pal.Ink).SingleLine().Ellipsis("…")
						if m.SubtypeName != "" {
							braunMonoBadge(c, m.SubtypeName, pal.Muted, pal.WellBg)
						}
						if snap.activeRealmID == "" && m.RealmID != "" {
							if rm, ok := realmMap[m.RealmID]; ok && rm.Name != "" {
								braunMonoBadge(c, rm.Name, pal.Muted, pal.WellBg)
							}
						}
					})
					if strings.TrimSpace(m.PlaybookHint) != "" {
						ui.Text(c, "偏好："+m.PlaybookHint).FontSize(11).TextColor(pal.Muted)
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
				togBtn := mountCheckToggle(c, pal, keyPrefix+"-en-"+m.ID, togLbl, m.Enabled).Label(accLbl)
				if togBtn.Clicked() {
					upd := m
					upd.Enabled = !m.Enabled
					p.upsertMount(upd, svc)
				}

				if confirmDel {
					if braunBtn(c, pal, keyPrefix+"-del-ok-"+m.ID, "", "确认移除", toneDanger, 24).Clicked() {
						p.mountConfirmDelID = ""
						p.deleteMount(m.ID, snap.activeRealmID, svc)
					}
					if braunBtn(c, pal, keyPrefix+"-del-no-"+m.ID, "", "取消", toneGhost, 24).Clicked() {
						p.mountConfirmDelID = ""
					}
				} else {
					delBtn := ui.ButtonBase(c.Key(keyPrefix + "-del-" + m.ID)).
						Size(24, 24).
						Radius(6).
						Center().
						Cursor(ui.CursorPointer).
						Label("移除挂载 " + displayTitle).
						Tooltip("移除该挂载").
						Shrink(0)
					if delBtn.Hovered() {
						delBtn.Background(pal.RedSoft)
					}
					delBtn.Children(func() {
						if ic := theme.Icon("trash"); ic != nil {
							ui.Icon(c, ic).FontSize(13).TextColor(pal.Subtle)
						}
					})
					if delBtn.Clicked() {
						p.mountConfirmDelID = m.ID
					}
				}
			})

			// Agreement stats strip
			if m.Stats != nil && m.Stats.Total > 0 {
				ratePct := int(math.Round(m.Stats.AgreementRate * 100))
				ui.Row(c).
					FillWidth().
					Padding(6, 10).
					Radius(7).
					Background(pal.WellBg).
					Border(1, pal.Border).
					AlignItems(ui.Center).
					Gap(8).
					Wrap().
					Children(func() {
						ui.Text(c, fmt.Sprintf("已判断 %d 次 · 一致率 %d%% · 连续一致 %d 次",
							m.Stats.Total, ratePct, m.Stats.ConsecutiveAgreed)).
							FontSize(11.5).
							FontWeight(580).
							TextColor(pal.Ink).
							Grow(1)
						if m.Stats.ReadyForAuto && m.AutonomyMode != "auto_high_confidence" {
							inv := braunBtn(c, pal, keyPrefix+"-auto-inv-"+m.ID, "sparkles",
								fmt.Sprintf("已连续一致 %d 次，可开启自动托管", m.Stats.ConsecutiveAgreed), toneAccentSoft, 23)
							if inv.Clicked() {
								upd := m
								upd.AutonomyMode = "auto_high_confidence"
								if upd.AutoMinConfidence <= 0 {
									upd.AutoMinConfidence = 0.90
								}
								p.upsertMount(upd, svc)
							}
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
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						for _, sk := range stKeys {
							sv := m.SubtypeStats[sk]
							pct := int(math.Round(sv.AgreementRate * 100))
							braunMonoBadge(c, fmt.Sprintf("%s: %d%% (%d/%d)", sk, pct, sv.Agreed, sv.Total), pal.Muted, pal.WellBg)
						}
					})
				}
			}

			// Inline 2-column config dropdowns: 推理档位 & 托管模式
			ui.Row(c).FillWidth().Gap(10).Wrap().Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(170).Gap(3).Children(func() {
					ui.Text(c, "推理档位").FontSize(11).TextColor(pal.Subtle)
					tierBtn := mountSelectBtn(c, pal, keyPrefix+"-tier-"+m.ID, mountTierLabel(m.ReasoningTier))
					tierBtn.PopoverMenuButton(func(menu *ui.Menu) {
						if menu.Item("快速初判 + 不确定升级").Radio(m.ReasoningTier != "flagship").Chosen() {
							upd := m
							upd.ReasoningTier = "fast"
							upd.EscalateToFlagship = true
							p.upsertMount(upd, svc)
						}
						if menu.Item("主力 Agent 研判").Radio(m.ReasoningTier == "flagship").Chosen() {
							upd := m
							upd.ReasoningTier = "flagship"
							upd.EscalateToFlagship = false
							p.upsertMount(upd, svc)
						}
					}, popoverMenuOpts(pal))
				})

				ui.Column(c).Grow(1).Basis(0).MinWidth(150).Gap(3).Children(func() {
					ui.Text(c, "托管模式").FontSize(11).TextColor(pal.Subtle)
					autoBtn := mountSelectBtn(c, pal, keyPrefix+"-auto-"+m.ID, mountAutonomyLabel(m.AutonomyMode))
					autoBtn.PopoverMenuButton(func(menu *ui.Menu) {
						if menu.Item("人工确认").Radio(m.AutonomyMode != "auto_high_confidence").Chosen() {
							upd := m
							upd.AutonomyMode = "manual"
							p.upsertMount(upd, svc)
						}
						if menu.Item("高置信度自动托管").Radio(m.AutonomyMode == "auto_high_confidence").Chosen() {
							upd := m
							upd.AutonomyMode = "auto_high_confidence"
							if upd.AutoMinConfidence <= 0 {
								upd.AutoMinConfidence = 0.90
							}
							p.upsertMount(upd, svc)
						}
					}, popoverMenuOpts(pal))
				})
			})

			// Footer row: Confidence threshold (if auto_high_confidence) + IM notify toggle
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Wrap().Children(func() {
				if m.AutonomyMode == "auto_high_confidence" {
					ui.Box(c).Grow(1).MinWidth(200).Children(func() {
						renderConfidenceThresholdBar(c, pal, keyPrefix+"-conf-"+m.ID, "置信度门槛", confPct, func(next int) {
							upd := m
							upd.AutoMinConfidence = math.Round(float64(next)) / 100.0
							p.upsertMount(upd, svc)
						})
					})
				}
				if mountCheckToggle(c, pal, keyPrefix+"-im-"+m.ID, "IM 转发提醒", m.NotifyIM).Clicked() {
					upd := m
					upd.NotifyIM = !m.NotifyIM
					p.upsertMount(upd, svc)
				}
			})
		})
}

func mountSelectBtn(c *ui.Context, pal theme.Palette, key, label string) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		FillWidth().
		Height(30).
		Padding(0, 10).
		Gap(6).
		Radius(7).
		Background(pal.CardBg).
		Border(1, pal.Border).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label)
	if btn.Hovered() {
		btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	btn.Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(540).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
		if ic := theme.Icon("chevron-down"); ic != nil {
			ui.Icon(c, ic).FontSize(12).TextColor(pal.Subtle).Shrink(0)
		}
	})
	return btn
}

func mountCheckToggle(c *ui.Context, pal theme.Palette, key, label string, checked bool) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).
		Height(24).
		Padding(0, 4).
		Gap(6).
		Radius(6).
		AlignItems(ui.Center).
		Cursor(ui.CursorPointer).
		Label(label).
		Shrink(0)
	if btn.Hovered() {
		btn.Background(pal.CardHover)
	}
	btn.Children(func() {
		box := ui.Box(c).Size(14, 14).Radius(3.5).Center().Shrink(0)
		if checked {
			box.Background(nooGold(pal)).Border(1, nooGold(pal))
		} else {
			box.Background(pal.CardBg).Border(1, pal.BorderStrong)
		}
		box.Children(func() {
			if checked {
				ui.Text(c, "✓").FontSize(10).FontWeight(800).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			}
		})
		ui.Text(c, label).FontSize(11.5).FontWeight(540).TextColor(pal.Muted).SingleLine()
	})
	return btn
}

func renderConfidenceThresholdBar(c *ui.Context, pal theme.Palette, key, label string, pct int, onChange func(int)) {
	if pct < 85 {
		pct = 85
	}
	if pct > 99 {
		pct = 99
	}
	ratio := float64(pct-85) / float64(99-85) * 100.0
	ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(11).TextColor(pal.Subtle).SingleLine().Shrink(0)
		if braunBtn(c, pal, key+"-dec", "", "-", toneNeutral, 22).Label("降低"+label).Clicked() && pct > 85 {
			onChange(pct - 1)
		}
		ui.Box(c).Grow(1).Children(func() {
			braunProgressBar(c, pal, ratio, nooGold(pal), 5)
		})
		if braunBtn(c, pal, key+"-inc", "", "+", toneNeutral, 22).Label("提高"+label).Clicked() && pct < 99 {
			onChange(pct + 1)
		}
		ui.Text(c, fmt.Sprintf("%d%%", pct)).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Ink).SingleLine().Shrink(0)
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
