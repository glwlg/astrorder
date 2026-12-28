package collab

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func (p *Page) loadGroups(force bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.groupsLoaded || p.groupsLoading) {
		p.mu.Unlock()
		return
	}
	p.groupsLoading = true
	p.groupsError = ""
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		items, err := p.client.ListBotGroups(ctx)

		var targetID string
		p.mu.Lock()
		p.groupsLoading = false
		if err != nil {
			p.groupsError = "加载群聊列表失败：" + err.Error()
		} else {
			p.groupsLoaded = true
			p.groups = items
			found := false
			for _, g := range items {
				if g.ID == p.selectedGroupID {
					found = true
					break
				}
			}
			if !found {
				if len(items) > 0 {
					p.selectedGroupID = items[0].ID
				} else {
					p.selectedGroupID = ""
				}
			}
			targetID = p.selectedGroupID
		}
		p.mu.Unlock()
		p.invalidate()

		if targetID != "" {
			p.loadGroupDetailAsync(targetID, force)
		}
	}()
}

func (p *Page) selectGroup(groupID string) {
	if groupID == "" {
		return
	}
	p.mu.Lock()
	changed := p.selectedGroupID != groupID
	p.selectedGroupID = groupID
	p.mu.Unlock()
	p.invalidate()
	if changed {
		p.loadGroupDetailAsync(groupID, false)
	}
}

func (p *Page) loadGroupDetailAsync(groupID string, force bool) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	if !force && p.groupMsgsLoading[groupID] {
		p.mu.Unlock()
		return
	}
	p.groupMsgsLoading[groupID] = true
	p.mu.Unlock()

	go func(id string) {
		ctx, cancel := apiCtx()
		defer cancel()

		msgs, msgsErr := p.client.ListGroupMessages(ctx, id)
		grp, grpErr := p.client.GetBotGroup(ctx, id)
		bb, bbErr := p.client.GetBlackboard(ctx, "group:"+id)

		p.mu.Lock()
		delete(p.groupMsgsLoading, id)
		if msgsErr == nil {
			p.groupMessages[id] = msgs
		}
		if grpErr == nil && grp.ID != "" {
			for i := range p.groups {
				if p.groups[i].ID == grp.ID {
					p.groups[i] = grp
					break
				}
			}
		}
		if bbErr == nil {
			p.groupBlackboard[id] = bb.Entries
		}
		p.mu.Unlock()
		p.invalidate()
	}(groupID)
}

func memberDisplayName(m api.BotGroupMember) string {
	if m.Alias != nil && strings.TrimSpace(*m.Alias) != "" {
		return strings.TrimSpace(*m.Alias)
	}
	if m.Name != nil && strings.TrimSpace(*m.Name) != "" {
		return strings.TrimSpace(*m.Name)
	}
	if m.AgentID != "" {
		return m.AgentID
	}
	return m.ID
}

func memberStateFor(g api.BotGroup, m api.BotGroupMember) (api.BotGroupMemberState, bool) {
	if g.MemberStates == nil {
		return api.BotGroupMemberState{}, false
	}
	if m.ID != "" {
		if st, ok := g.MemberStates[m.ID]; ok {
			return st, true
		}
	}
	if m.AgentID != "" {
		if st, ok := g.MemberStates[m.AgentID]; ok {
			return st, true
		}
	}
	return api.BotGroupMemberState{}, false
}

func isMemberSpeaking(g api.BotGroup, m api.BotGroupMember, st api.BotGroupMemberState) bool {
	if g.ActiveSpeaker != nil && (*g.ActiveSpeaker == m.AgentID || (m.ID != "" && *g.ActiveSpeaker == m.ID)) {
		return true
	}
	for _, sp := range g.ActiveSpeakers {
		if sp == m.AgentID || (m.ID != "" && sp == m.ID) {
			return true
		}
	}
	s := strings.ToLower(strings.TrimSpace(st.Status))
	return s == "speaking" || s == "running" || s == "working" || s == "thinking"
}

func groupMemberToneColor(index int, pal theme.Palette) ui.Color {
	if pal.Dark {
		palette := []ui.Color{
			ui.RGB(246, 146, 86),
			ui.RGB(116, 178, 255),
			ui.RGB(94, 212, 166),
			ui.RGB(192, 148, 255),
			ui.RGB(246, 186, 86),
			ui.RGB(244, 134, 172),
		}
		return palette[index%len(palette)]
	}
	palette := []ui.Color{
		ui.RGB(217, 83, 30),
		ui.RGB(37, 99, 235),
		ui.RGB(15, 118, 110),
		ui.RGB(124, 58, 237),
		ui.RGB(180, 83, 9),
		ui.RGB(190, 24, 93),
	}
	return palette[index%len(palette)]
}

func (p *Page) renderGroupsTab(c *ui.Context, pal theme.Palette) {
	p.mu.RLock()
	groups := append([]api.BotGroup(nil), p.groups...)
	selectedID := p.selectedGroupID
	groupsErr := p.groupsError
	groupsLoading := p.groupsLoading
	stageOpen := p.groupsStageOpen
	busy := p.groupActionBusy
	msgs := append([]api.BotGroupMessage(nil), p.groupMessages[selectedID]...)
	msgsLoading := p.groupMsgsLoading[selectedID]
	bbEntries := append([]api.BlackboardEntry(nil), p.groupBlackboard[selectedID]...)
	p.mu.RUnlock()

	var agents map[string]api.Agent
	var allTasks []api.Task
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			agents = make(map[string]api.Agent, len(st.Agents))
			for k, v := range st.Agents {
				agents[k] = v
			}
			for _, list := range st.Tasks {
				allTasks = append(allTasks, list...)
			}
		})
	}

	var selected *api.BotGroup
	for i := range groups {
		if groups[i].ID == selectedID {
			selected = &groups[i]
			break
		}
	}
	if selected == nil && len(groups) > 0 {
		selected = &groups[0]
		p.selectGroup(selected.ID)
	}

	// Auto-open right Blackboard Sidecar once when blackboard has entries (matching BotGroupChatPage.tsx).
	if !p.groupSidecarInit && len(bbEntries) > 0 {
		p.groupSidecarOpen = true
		p.groupSidecarInit = true
	}
	if p.groupSidecarTab == "" {
		p.groupSidecarTab = "blackboard"
	}

	availW, _ := c.Size()
	showSidecar := (p.groupSidecarOpen || stageOpen) && (availW == 0 || availW >= 900)

	ui.Row(c).Fill().MinWidth(0).MinHeight(0).Children(func() {
		// === Left Group Rail (264px, 1:1 BotGroupRail.tsx / GroupsPage.tsx) ===
		ui.Column(c).
			Key("collab-groups-rail").
			Width(264).
			FillHeight().
			Shrink(0).
			Background(pal.SidebarBg).
			BorderWidth(0, 1, 0, 0).
			BorderColor(pal.Border).
			Children(func() {
				ui.Row(c).
					FillWidth().
					Padding(14, 14, 12, 14).
					Gap(8).
					AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						skeuoIcon(c, "groups", "orbit", 20, pal.Orange)
						ui.Text(c, "群聊").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
						ui.Box(c).Padding(1, 7).Radius(99).Background(pal.WellBg).Shrink(0).Children(func() {
							ui.Text(c, fmt.Sprintf("%d", len(groups))).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(pal.Muted).SingleLine()
						})
						ui.Box(c).Grow(1)
						newBtn := primaryBtn(c, pal, "groups-open-create", "plus", "新建", false)
						newBtn.Label("+ 新建群聊")
						if newBtn.Clicked() {
							p.openCreateGroupModal()
						}
					})

				ui.Scroll(c).Key("collab-groups-list-scroll").Grow(1).FillWidth().Children(func() {
					ui.Column(c).FillWidth().Padding(10, 10).Gap(7).Children(func() {
						if groupsLoading && len(groups) == 0 {
							ui.Row(c).Padding(18, 10).Gap(8).AlignItems(ui.Center).Children(func() {
								theme.LiveSpinner(c, pal, 14)
								ui.Text(c, "正在加载协作群聊…").FontSize(12).TextColor(pal.Muted)
							})
							return
						}
						if len(groups) == 0 {
							ui.Column(c).FillWidth().Padding(24, 10).Gap(8).AlignItems(ui.Center).Children(func() {
								skeuoIcon(c, "groups", "orbit", 28, pal.Subtle)
								ui.Text(c, "暂无协作群聊").FontSize(12.5).FontWeight(650).TextColor(pal.Muted)
								ui.Text(c, "点击「新建」将多个智能体拉入同一群聊通过 @提及 接力协作。").FontSize(11).TextColor(pal.Subtle).Wrap()
							})
							return
						}
						for _, g := range groups {
							g := g
							isAct := selected != nil && selected.ID == g.ID
							hasLive := len(g.ActiveSpeakers) > 0 || (g.ActiveSpeaker != nil && *g.ActiveSpeaker != "")
							bg := pal.CardBg
							border := pal.Border
							if isAct {
								bg = pal.SelectedBg
								border = pal.Orange
							}
							row := ui.ButtonBase(c).
								Key("group-item-" + g.ID).
								FillWidth().
								Column().
								AlignItems(ui.Start).
								Padding(10, 11).
								Gap(6).
								Radius(10).
								Background(bg).
								Border(1, border).
								Cursor(ui.CursorPointer).
								Label(g.Name)
							if !isAct && row.Hovered() {
								row.Background(pal.CardHover).Border(1, pal.BorderStrong)
							}
							row.Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									if hasLive {
										theme.LiveSpinner(c, pal, 12)
									} else {
										skeuoIcon(c, "groups", "orbit", 15, pal.Orange)
									}
									ui.Text(c, g.Name).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									ui.Box(c).Padding(1, 6).Radius(99).Background(pal.WellBg).Shrink(0).Children(func() {
										ui.Text(c, fmt.Sprintf("%d 人", len(g.Members))).FontSize(10).FontWeight(600).TextColor(pal.Muted).SingleLine()
									})
								})

								// Mini member avatar strip
								if len(g.Members) > 0 {
									ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
										limit := len(g.Members)
										if limit > 4 {
											limit = 4
										}
										var names []string
										for idx, m := range g.Members[:limit] {
											ui.Box(c).
												Size(18, 18).
												Radius(99).
												Background(pal.CanvasBg).
												Border(1, groupMemberToneColor(idx, pal)).
												Center().
												Shrink(0).
												Children(func() {
													agentAvatar(c, agentKindKey(m.AgentID, agents), pal.Dark, 14, pal.Muted)
												})
											names = append(names, memberDisplayName(m))
										}
										ui.Text(c, strings.Join(names, " · ")).FontSize(10.5).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									})
								}

								if g.Description != "" {
									ui.Text(c, g.Description).FontSize(11).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
								}
								maxH := g.MaxHops
								if maxH <= 0 {
									maxH = 4
								}
								ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, fmt.Sprintf("接力 %d/%d", g.ActiveHop, maxH)).Font("monospace").FontSize(10).TextColor(pal.Subtle)
									if hasLive {
										statusPill(c, pal, "接力发言中", pal.Blue, pal.BlueSoft, true)
									}
								})
							})
							if row.Clicked() {
								p.selectGroup(g.ID)
							}
						}
					})
				})
			})

		// === Center Main Chat Stage (1:1 BotGroupChatPage.tsx) ===
		ui.Column(c).Grow(1).FillHeight().MinWidth(0).MinHeight(0).Background(pal.CanvasBg).Children(func() {
			if groupsErr != "" {
				ui.Box(c).FillWidth().Padding(12, 16, 0, 16).Shrink(0).Children(func() {
					renderErrorBanner(c, pal, groupsErr)
				})
			}

			if selected == nil {
				renderEmptyPane(c, pal, "orbit", "选择或新建协作群聊", "支持多位专才 Agent 在同一群聊内通过 @提及 自主接力协作，并共享群黑板状态。")
				return
			}

			grp := *selected
			p.renderGroupHeader(c, pal, grp, showSidecar, len(bbEntries), busy)
			p.renderGroupMemberPills(c, pal, grp, agents)
			p.renderGroupTranscript(c, pal, grp, msgs, msgsLoading, agents)
			p.renderGroupComposer(c, pal, grp, busy)
		})

		// === Right Group Sidecar Drawer (1:1 GroupSidecarPanel.tsx) ===
		if selected != nil && showSidecar {
			p.renderGroupSidecarDrawer(c, pal, *selected, bbEntries, allTasks, agents)
		}
	})
}

func (p *Page) renderGroupHeader(c *ui.Context, pal theme.Palette, grp api.BotGroup, sidecarOpen bool, bbCount int, busy string) {
	maxH := grp.MaxHops
	if maxH <= 0 {
		maxH = 4
	}
	hasLive := len(grp.ActiveSpeakers) > 0 || (grp.ActiveSpeaker != nil && *grp.ActiveSpeaker != "")
	hopRatio := float32(grp.ActiveHop) / float32(maxH)
	if hopRatio < 0 {
		hopRatio = 0
	}
	if hopRatio > 1 {
		hopRatio = 1
	}

	ui.Row(c).
		Key("group-header-" + grp.ID).
		FillWidth().
		Padding(12, 18).
		Gap(12).
		AlignItems(ui.Center).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Box(c).
				Size(36, 36).
				Radius(10).
				Background(pal.OrangeSoft).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				Children(func() {
					skeuoIcon(c, "groups", "orbit", 22, pal.Orange)
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, grp.Name).FontSize(15.5).FontWeight(750).TextColor(pal.Ink).SingleLine().Ellipsis("…")
					if hasLive {
						statusPill(c, pal, "接力发言中", pal.Blue, pal.BlueSoft, true)
					} else {
						statusPill(c, pal, "就绪", pal.Emerald, pal.EmeraldSoft, true)
					}
					// Drawn Hop Progress pill (1:1 GroupChatHeader.tsx)
					ui.Row(c).Padding(3, 8).Gap(6).AlignItems(ui.Center).Radius(7).Background(pal.LCDBg).Shrink(0).Children(func() {
						ui.Text(c, fmt.Sprintf("%d 位成员 · 接力 %d/%d", len(grp.Members), grp.ActiveHop, maxH)).
							Font("monospace").FontSize(10.5).FontWeight(700).TextColor(pal.LCDInk).SingleLine()
						ui.Box(c).Size(36, 5).Draw(func(painter *ui.Painter, rect ui.Rect) {
							painter.Fill(rect, ui.RGBA(255, 255, 255, 0.20), 2.5)
							if hopRatio > 0 {
								fill := ui.Rect{X: rect.X, Y: rect.Y, W: rect.W * hopRatio, H: rect.H}
								painter.Fill(fill, pal.Orange, 2.5)
							}
						})
					})
				})
				if grp.Description != "" {
					ui.Text(c, grp.Description).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				}
			})

			// Right Header Actions: 黑板 (GroupSidecarPanel toggle) + 停止 + 重试 + 删除
			bbBtn := ui.ButtonBase(c).
				Key("group-toggle-sidecar").
				Height(30).
				Padding(0, 11).
				Gap(5).
				AlignItems(ui.Center).
				Radius(8).
				Cursor(ui.CursorPointer).
				Label("黑板").
				Checked(sidecarOpen).
				Shrink(0)
			if sidecarOpen {
				bbBtn.Background(pal.OrangeSoft).Border(1, pal.Orange)
			} else {
				bbBtn.Background(pal.CardBg).Border(1, pal.Border)
				if bbBtn.Hovered() {
					bbBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
			}
			bbBtn.Children(func() {
				skeuoIcon(c, "blackboard", "blackboard", 15, pal.Orange)
				fg := pal.Ink
				if sidecarOpen {
					fg = pal.Orange
				}
				ui.Text(c, "黑板").FontSize(12).FontWeight(650).TextColor(fg).SingleLine()
				if bbCount > 0 {
					ui.Box(c).Padding(0, 5).Radius(99).Background(pal.VioletSoft).Shrink(0).Children(func() {
						ui.Text(c, fmt.Sprintf("%d", bbCount)).Font("monospace").FontSize(10).FontWeight(700).TextColor(pal.Violet).SingleLine()
					})
				}
			})
			if bbBtn.Clicked() {
				p.groupSidecarInit = true
				p.groupSidecarOpen = !sidecarOpen
				p.mu.Lock()
				p.groupsStageOpen = false
				p.mu.Unlock()
				p.invalidate()
			}

			stopBtn := keycapBtn(c, pal, "group-stop-btn", "stop", "停止", "停止当前群聊接力发言", busy != "")
			if stopBtn.Clicked() {
				p.stopBotGroup(grp.ID)
			}

			retryBtn := keycapBtn(c, pal, "group-retry-btn", "refresh", "重试", "重试群聊协调接力", busy != "")
			if retryBtn.Clicked() {
				p.retryBotGroup(grp.ID)
			}

			delBtn := dangerBtn(c, pal, "group-delete-btn", "trash", "删除", busy != "")
			delBtn.Label("删除群聊")
			if delBtn.Clicked() {
				p.groupDeleteConfirmID = grp.ID
				p.groupDeleteConfirmName = grp.Name
				p.groupDeleteConfirmOpen = true
			}
		})
}

func (p *Page) renderGroupMemberPills(c *ui.Context, pal theme.Palette, grp api.BotGroup, agents map[string]api.Agent) {
	allMuted := len(grp.Members) > 0
	for _, m := range grp.Members {
		st, _ := memberStateFor(grp, m)
		mk := grp.ID + ":" + m.ID + ":" + m.AgentID
		if !st.Muted && !p.groupMutedLocal[mk] {
			allMuted = false
			break
		}
	}

	ui.Row(c).
		Key("group-members-strip-" + grp.ID).
		FillWidth().
		Padding(8, 18).
		Gap(7).
		Wrap().
		AlignItems(ui.Center).
		Background(pal.SidebarBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// "所有成员" broadcast toggle chip (1:1 GroupChatHeader.tsx)
			allBtn := ui.ButtonBase(c).
				Key("group-all-members-" + grp.ID).
				Height(28).
				Padding(0, 10).
				Gap(5).
				AlignItems(ui.Center).
				Radius(99).
				Background(pal.CardBg).
				Border(1, pal.Border).
				Cursor(ui.CursorPointer).
				Label("所有成员")
			if allBtn.Hovered() {
				allBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
			}
			allBtn.Children(func() {
				ic := "at-sign"
				col := pal.Orange
				if allMuted {
					ic = "slash"
					col = pal.Subtle
				}
				svgIcon(c, ic, 12.5, col)
				ui.Text(c, "所有成员").FontSize(11.5).FontWeight(650).TextColor(pal.Ink).SingleLine()
			})
			if allBtn.Clicked() {
				nextMute := !allMuted
				for _, m := range grp.Members {
					mk := grp.ID + ":" + m.ID + ":" + m.AgentID
					p.groupMutedLocal[mk] = nextMute
				}
			}

			if len(grp.Members) == 0 {
				ui.Text(c, "暂无成员").FontSize(11.5).TextColor(pal.Subtle)
				return
			}

			for idx, m := range grp.Members {
				m := m
				name := memberDisplayName(m)
				st, _ := memberStateFor(grp, m)
				speaking := isMemberSpeaking(grp, m, st)
				mk := grp.ID + ":" + m.ID + ":" + m.AgentID
				muted := st.Muted || p.groupMutedLocal[mk]
				tone := groupMemberToneColor(idx, pal)

				bg := pal.CardBg
				border := pal.Border
				badgeText := "就绪"
				badgeCol := pal.Emerald
				badgeBg := pal.EmeraldSoft
				if speaking {
					bg = pal.BlueSoft
					border = pal.Blue
					badgeText = "发言中"
					if strings.EqualFold(st.Status, "working") || strings.EqualFold(st.Status, "running") {
						badgeText = "工作中"
					}
					badgeCol = pal.Blue
					badgeBg = pal.CardBg
				} else if st.LastError != "" {
					border = pal.Red
					badgeText = "异常"
					badgeCol = pal.Red
					badgeBg = pal.RedSoft
				} else if muted {
					badgeText = "已禁言"
					badgeCol = pal.Subtle
					badgeBg = pal.WellBg
				}

				ui.Row(c).
					Key("group-member-pill-" + grp.ID + "-" + m.AgentID + "-" + m.ID).
					Height(30).
					Padding(0, 8, 0, 5).
					Gap(6).
					AlignItems(ui.Center).
					Radius(99).
					Background(bg).
					Border(1, border).
					Shrink(0).
					Children(func() {
						// Avatar ring
						ui.Box(c).
							Size(20, 20).
							Radius(99).
							Background(pal.CanvasBg).
							Border(1.5, tone).
							Center().
							Shrink(0).
							Children(func() {
								if speaking {
									theme.LiveSpinner(c, pal, 11)
								} else {
									agentAvatar(c, agentKindKey(m.AgentID, agents), pal.Dark, 15, tone)
								}
							})

						mentionBtn := ui.ButtonBase(c).
							Cursor(ui.CursorPointer).
							Label("@" + name).
							Tooltip("点击在输入框中 @" + name)
						mentionBtn.Children(func() {
							ui.Text(c, name).FontSize(12).FontWeight(650).TextColor(pal.Ink).SingleLine()
						})
						if mentionBtn.Clicked() {
							tag := "@" + name + " "
							if !strings.Contains(p.groupComposer, tag) {
								p.groupComposer = strings.TrimSpace(p.groupComposer + " " + tag)
								if p.groupComposer != "" {
									p.groupComposer += " "
								}
							}
							p.groupTargetMemberID = m.ID
						}

						ui.Box(c).Padding(1, 6).Radius(99).Background(badgeBg).Shrink(0).Children(func() {
							ui.Text(c, badgeText).FontSize(10).FontWeight(650).TextColor(badgeCol).SingleLine()
						})

						// Mute toggle button
						muteBtn := ui.ButtonBase(c).
							Size(18, 18).
							Radius(4).
							Center().
							Cursor(ui.CursorPointer).
							Label("禁言切换 " + name).
							Tooltip("切换该成员群聊禁言状态")
						muteBtn.Children(func() {
							if muted {
								svgIcon(c, "slash", 11, pal.Subtle)
							} else {
								svgIcon(c, "mic", 11, pal.Muted)
							}
						})
						if muteBtn.Clicked() {
							p.groupMutedLocal[mk] = !muted
						}

						if st.SessionID != "" {
							openBtn := ui.ButtonBase(c).
								Size(18, 18).
								Radius(4).
								Center().
								Cursor(ui.CursorPointer).
								Label("查看成员会话 " + name).
								Tooltip("打开该成员会话")
							openBtn.Children(func() {
								svgIcon(c, "external-link", 11, pal.Muted)
							})
							if openBtn.Clicked() {
								p.openSession(m.AgentID, st.SessionID)
							}
						}
					})
			}
		})
}

func (p *Page) renderGroupTranscript(
	c *ui.Context,
	pal theme.Palette,
	grp api.BotGroup,
	msgs []api.BotGroupMessage,
	loading bool,
	agents map[string]api.Agent,
) {
	memberIndexByID := make(map[string]int, len(grp.Members))
	for i, m := range grp.Members {
		if m.ID != "" {
			memberIndexByID[m.ID] = i
		}
		if m.AgentID != "" {
			memberIndexByID[m.AgentID] = i
		}
	}

	// Collect speaking names for bottom live activity bar
	var speakingNames []string
	for _, m := range grp.Members {
		st, _ := memberStateFor(grp, m)
		if isMemberSpeaking(grp, m, st) {
			speakingNames = append(speakingNames, memberDisplayName(m))
		}
	}

	ui.Scroll(c).Key("group-transcript-" + grp.ID).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Padding(18, 22).Gap(14).MaxWidth(980).Children(func() {
			if loading && len(msgs) == 0 {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Padding(16, 0).Children(func() {
					theme.LiveSpinner(c, pal, 14)
					ui.Text(c, "正在加载群聊消息…").FontSize(12.5).TextColor(pal.Muted)
				})
				return
			}
			if len(msgs) == 0 {
				ui.Column(c).FillWidth().Padding(40, 16).Gap(8).AlignItems(ui.Center).Children(func() {
					skeuoIcon(c, "chat", "chat", 30, pal.Subtle)
					ui.Text(c, "群聊暂无消息").FontSize(14).FontWeight(700).TextColor(pal.Muted)
					ui.Text(c, "在下方输入框发送指令或点击 @成员 触发多智能体接力讨论。").FontSize(12).TextColor(pal.Subtle)
				})
				return
			}

			for _, m := range msgs {
				m := m
				isUser := strings.EqualFold(m.SenderType, "user")
				sender := strings.TrimSpace(m.SenderName)
				if sender == "" {
					sender = m.SenderID
				}
				if sender == "" && isUser {
					sender = "你"
				}

				if isUser {
					// Right-aligned User Bubble (1:1 GroupChatMessage.tsx)
					ui.Row(c).Key("group-msg-" + m.ID).FillWidth().Justify(ui.End).Gap(10).AlignItems(ui.Start).Children(func() {
						ui.Column(c).MaxWidth(640).Gap(4).AlignItems(ui.End).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								if m.CreatedAt != "" {
									ui.Text(c, compactTime(m.CreatedAt)).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine()
								}
								ui.Text(c, sender).FontSize(11.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
							})
							ui.Column(c).
								Padding(10, 14).
								Gap(6).
								Radius(12, 4, 12, 12).
								Background(pal.UserBubbleBg).
								Border(1, pal.UserBubbleBorder).
								Children(func() {
									if len(m.Mentions) > 0 {
										ui.Row(c).Gap(5).Wrap().Children(func() {
											for _, mt := range m.Mentions {
												statusPill(c, pal, "@"+mt, pal.Orange, pal.OrangeSoft, false)
											}
										})
									}
									if strings.TrimSpace(m.Text) != "" {
										markdown.View(c, m.Text, &p.mdOpts)
									}
								})
						})

						ui.Box(c).
							Size(30, 30).
							Radius(99).
							Background(pal.OrangeSoft).
							Border(1, pal.Orange).
							Center().
							Shrink(0).
							Children(func() {
								ui.Text(c, "你").FontSize(11.5).FontWeight(700).TextColor(pal.Orange)
							})
					})
					continue
				}

				// Left-aligned Agent Message Bubble with Brand Avatar (1:1 GroupChatMessage.tsx)
				mIdx := 0
				if idx, ok := memberIndexByID[m.SenderMemberID]; ok {
					mIdx = idx
				} else if idx, ok := memberIndexByID[m.SenderID]; ok {
					mIdx = idx
				}
				tone := groupMemberToneColor(mIdx, pal)

				ui.Row(c).Key("group-msg-" + m.ID).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
					// Agent circular avatar
					ui.Box(c).
						Size(32, 32).
						Radius(99).
						Background(pal.CardBg).
						Border(1.5, tone).
						Center().
						Shrink(0).
						Children(func() {
							agentAvatar(c, agentKindKey(m.SenderID, agents), pal.Dark, 22, tone)
						})

					ui.Column(c).Grow(1).MinWidth(0).MaxWidth(760).Gap(4).Children(func() {
						// Author meta row
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
							ui.Text(c, sender).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
							if m.SenderID != "" {
								ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Shrink(0).Children(func() {
									ui.Text(c, formatAgentKindLabel(m.SenderID, agents)).FontSize(10).FontWeight(600).TextColor(pal.Muted).SingleLine()
								})
							}
							if m.HopCount > 0 {
								statusPill(c, pal, fmt.Sprintf("接力 #%d", m.HopCount), pal.Violet, pal.VioletSoft, false)
							}
							for _, mt := range m.Mentions {
								statusPill(c, pal, "@"+mt, pal.Orange, pal.OrangeSoft, false)
							}
							ui.Box(c).Grow(1)
							if m.SessionID != "" && m.SenderID != "" {
								openSess := ui.ButtonBase(c).
									Height(22).
									Padding(0, 7).
									Radius(6).
									Background(pal.WellBg).
									Center().
									Cursor(ui.CursorPointer).
									Label("打开消息会话 " + m.ID)
								openSess.Children(func() {
									ui.Text(c, "查看会话").FontSize(10.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
								})
								if openSess.Clicked() {
									p.openSession(m.SenderID, m.SessionID)
								}
							}
							if m.CreatedAt != "" {
								ui.Text(c, compactTime(m.CreatedAt)).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine()
							}
						})

						// Message Card
						ui.Column(c).
							FillWidth().
							Padding(11, 14).
							Gap(6).
							Radius(4, 12, 12, 12).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Children(func() {
								if strings.TrimSpace(m.Text) != "" {
									markdown.View(c, m.Text, &p.mdOpts).FillWidth()
								}
							})
					})
				})
			}

			// Live Activity Bar when members are actively speaking
			if len(speakingNames) > 0 {
				ui.Row(c).
					Key("group-live-activity-" + grp.ID).
					Padding(8, 12).
					Gap(8).
					AlignItems(ui.Center).
					Radius(99).
					Background(pal.BlueSoft).
					Border(1, pal.Blue).
					Shrink(0).
					Children(func() {
						theme.LiveSpinner(c, pal, 12)
						ui.Text(c, strings.Join(speakingNames, "、")+" 正在思考并准备接力发言…").FontSize(11.5).FontWeight(600).TextColor(pal.Blue).SingleLine()
					})
			}
		})
	})
}

func (p *Page) renderGroupComposer(c *ui.Context, pal theme.Palette, grp api.BotGroup, busy string) {
	ui.Column(c).
		Key("group-composer-" + grp.ID).
		FillWidth().
		Padding(10, 18, 14, 18).
		Gap(8).
		Background(pal.SidebarBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Quick @mention pill bar
			if len(grp.Members) > 0 {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "快捷提及:").FontSize(11).FontWeight(600).TextColor(pal.Subtle).Shrink(0)
					allChip := ui.ButtonBase(c).
						Key("group-mention-all-" + grp.ID).
						Height(22).
						Padding(0, 8).
						Radius(99).
						Background(pal.CardBg).
						Border(1, pal.Border).
						Center().
						Cursor(ui.CursorPointer).
						Label("@所有人")
					allChip.Children(func() {
						ui.Text(c, "@所有人").FontSize(10.5).FontWeight(650).TextColor(pal.Orange).SingleLine()
					})
					if allChip.Clicked() {
						if !strings.Contains(p.groupComposer, "@所有人") {
							p.groupComposer = strings.TrimSpace("@所有人 "+p.groupComposer) + " "
						}
					}
					for _, m := range grp.Members {
						m := m
						name := memberDisplayName(m)
						chip := ui.ButtonBase(c).
							Key("group-quick-mention-" + m.ID + "-" + m.AgentID).
							Height(22).
							Padding(0, 8).
							Radius(99).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Center().
							Cursor(ui.CursorPointer).
							Label("快捷@" + name)
						chip.Children(func() {
							ui.Text(c, "@"+name).FontSize(10.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
						})
						if chip.Clicked() {
							tag := "@" + name + " "
							if !strings.Contains(p.groupComposer, tag) {
								p.groupComposer = strings.TrimSpace(p.groupComposer+" "+tag) + " "
							}
							p.groupTargetMemberID = m.ID
						}
					}
				})
			}

			// Elevated composer card
			ui.Column(c).
				FillWidth().
				Padding(9, 12).
				Gap(8).
				Radius(13).
				Background(pal.CardBg).
				Border(1, pal.BorderStrong).
				Children(func() {
					ta := ui.TextAreaBase(c.Key("group-composer-input"), &p.groupComposer).
						FillWidth().
						MinHeight(44).
						MaxHeight(124).
						FontSize(13).
						LineHeight(1.5).
						TextColor(pal.Ink).
						Placeholder("向群聊发送消息，输入 @成员名 定向触发接力协作…").
						PlaceholderColor(pal.Subtle).
						Label("群聊消息输入框")
					ta.OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter && k.Mods == 0 {
							text := strings.TrimSpace(k.Text())
							if text != "" {
								p.groupComposer = text
								p.sendGroupMessage(grp)
							}
							return true
						}
						return false
					})

					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "Enter 发送 · Shift + Enter 换行").FontSize(11).TextColor(pal.Subtle).Grow(1)
						sendBtn := primaryBtn(c, pal, "group-send-btn", "send", "发送群消息", busy == "send" || strings.TrimSpace(p.groupComposer) == "")
						if sendBtn.Clicked() {
							p.sendGroupMessage(grp)
						}
					})
				})
		})
}

func (p *Page) renderGroupSidecarDrawer(
	c *ui.Context,
	pal theme.Palette,
	grp api.BotGroup,
	bbEntries []api.BlackboardEntry,
	allTasks []api.Task,
	agents map[string]api.Agent,
) {
	ui.Column(c).
		Key("group-sidecar-drawer-" + grp.ID).
		Width(312).
		FillHeight().
		Shrink(0).
		Background(pal.CardBg).
		BorderWidth(0, 0, 0, 1).
		BorderColor(pal.Border).
		Children(func() {
			// Drawer Header
			ui.Row(c).
				FillWidth().
				Padding(12, 14).
				Gap(8).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					skeuoIcon(c, "blackboard", "blackboard", 18, pal.Violet)
					ui.Text(c, "群聊黑板与成员").FontSize(13.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
					closeBtn := ui.ButtonBase(c).
						Size(24, 24).
						Radius(6).
						Center().
						Cursor(ui.CursorPointer).
						Label("关闭群聊侧栏")
					closeBtn.Children(func() { svgIcon(c, "x", 13, pal.Muted) })
					if closeBtn.Clicked() {
						p.groupSidecarInit = true
						p.groupSidecarOpen = false
						p.mu.Lock()
						p.groupsStageOpen = false
						p.mu.Unlock()
					}
				})

			// 2-Segment Switcher: 群聊黑板 | 成员工位
			ui.Row(c).FillWidth().Padding(8, 12).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Shrink(0).Children(func() {
				for _, tab := range []struct {
					ID    string
					Label string
				}{
					{"blackboard", fmt.Sprintf("群聊黑板 (%d)", len(bbEntries))},
					{"members", fmt.Sprintf("成员工位 (%d)", len(grp.Members))},
				} {
					tab := tab
					sel := p.groupSidecarTab == tab.ID
					btn := ui.ButtonBase(c).
						Key("group-sidecar-tab-" + tab.ID).
						Grow(1).
						Height(28).
						Radius(7).
						Center().
						Cursor(ui.CursorPointer).
						Label(tab.Label)
					if sel {
						btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
					} else {
						btn.Background(pal.WellBg).Border(1, pal.Border)
					}
					btn.Children(func() {
						fg := pal.Muted
						if sel {
							fg = pal.Orange
						}
						ui.Text(c, tab.Label).FontSize(11.5).FontWeight(650).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						p.groupSidecarTab = tab.ID
					}
				}
			})

			ui.Scroll(c).Key("group-sidecar-scroll-" + p.groupSidecarTab).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(12, 12).Gap(10).Children(func() {
					if p.groupSidecarTab == "members" {
						for idx, m := range grp.Members {
							m := m
							name := memberDisplayName(m)
							st, _ := memberStateFor(grp, m)
							speaking := isMemberSpeaking(grp, m, st)
							tone := groupMemberToneColor(idx, pal)
							stateLbl, fg, bg := "工位待命", pal.Emerald, pal.EmeraldSoft
							if speaking {
								stateLbl, fg, bg = "发言 / 工作中", pal.Blue, pal.BlueSoft
							} else if st.LastError != "" {
								stateLbl, fg, bg = "执行异常", pal.Red, pal.RedSoft
							}
							ui.Column(c).
								Key("sidecar-member-" + m.ID + "-" + m.AgentID).
								FillWidth().
								Padding(10, 11).
								Gap(6).
								Radius(9).
								Background(pal.CanvasBg).
								Border(1, pal.Border).
								Children(func() {
									ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Size(24, 24).Radius(99).Background(pal.CardBg).Border(1.5, tone).Center().Shrink(0).Children(func() {
											agentAvatar(c, agentKindKey(m.AgentID, agents), pal.Dark, 17, tone)
										})
										ui.Text(c, name).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine().Ellipsis("…")
										statusPill(c, pal, stateLbl, fg, bg, true)
									})
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Text(c, formatAgentKindLabel(m.AgentID, agents)).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).Grow(1).SingleLine()
										if st.SessionID != "" {
											goBtn := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("工位跳转 " + name)
											goBtn.Children(func() {
												ui.Text(c, "进入会话 →").FontSize(11).FontWeight(650).TextColor(pal.Orange).SingleLine()
											})
											if goBtn.Clicked() {
												p.openSession(m.AgentID, st.SessionID)
											}
										}
									})
								})
						}
						return
					}

					// Blackboard Tab (default)
					if len(bbEntries) == 0 {
						ui.Column(c).FillWidth().Padding(20, 12).Gap(6).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).AlignItems(ui.Center).Children(func() {
							skeuoIcon(c, "blackboard", "blackboard", 22, pal.Subtle)
							ui.Text(c, "群聊黑板为空").FontSize(12.5).FontWeight(650).TextColor(pal.Muted)
							ui.Text(c, "当群成员写入共享状态、审查结论或发布门禁键值时，将实时同步展示在此。").FontSize(11).TextColor(pal.Subtle).Wrap()
						})
					} else {
						for _, ent := range bbEntries {
							ui.Column(c).
								Key("sidecar-bb-" + ent.Key).
								FillWidth().
								Padding(10, 11).
								Gap(6).
								Radius(9).
								Background(pal.CanvasBg).
								Border(1, pal.Border).
								Children(func() {
									ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
										statusPill(c, pal, "#"+ent.Key, pal.Violet, pal.VioletSoft, false)
										ui.Box(c).Grow(1)
									})
									if strings.TrimSpace(ent.Value) != "" {
										markdown.View(c, strings.TrimSpace(ent.Value), &p.mdOpts).FillWidth()
									}
								})
						}
					}

					// Related active workspace tasks
					if len(allTasks) > 0 {
						ui.Column(c).FillWidth().Gap(6).Padding(6, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								skeuoIcon(c, "tasks", "tasks", 14, pal.Orange)
								ui.Text(c, fmt.Sprintf("协作任务进度 (%d)", len(allTasks))).FontSize(12).FontWeight(700).TextColor(pal.Ink)
							})
							limit := len(allTasks)
							if limit > 5 {
								limit = 5
							}
							for _, tk := range allTasks[:limit] {
								fg, bg := pal.Muted, pal.WellBg
								switch tk.Status {
								case "running":
									fg, bg = pal.Blue, pal.BlueSoft
								case "completed":
									fg, bg = pal.Emerald, pal.EmeraldSoft
								case "failed":
									fg, bg = pal.Red, pal.RedSoft
								case "waiting_approval":
									fg, bg = pal.Amber, pal.AmberSoft
								}
								ui.Row(c).
									Key("sidecar-task-" + tk.ID).
									FillWidth().
									Padding(7, 9).
									Gap(6).
									AlignItems(ui.Center).
									Radius(8).
									Background(pal.CanvasBg).
									Border(1, pal.Border).
									Children(func() {
										statusPill(c, pal, tk.Status, fg, bg, true)
										ui.Text(c, tk.Title).FontSize(11.5).FontWeight(550).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									})
							}
						})
					}
				})
			})
		})
}

func (p *Page) openCreateGroupModal() {
	p.groupCreateName = ""
	p.groupCreateDesc = ""
	p.groupCreateMaxHops = "4"
	p.groupCreateCustomAgent = ""
	p.groupCreateMembers = make(map[string]bool)
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			count := 0
			for id := range st.Agents {
				p.groupCreateMembers[id] = true
				count++
				if count >= 2 {
					break
				}
			}
		})
	}
	p.groupCreateEpoch++
	p.groupCreateOpen = true
}

func (p *Page) renderCreateGroupModal(c *ui.Context, pal theme.Palette) {
	ui.DialogBase(c, &p.groupCreateOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(480).
			Padding(20).
			Gap(12).
			Radius(14).
			Background(pal.CardBg).
			Border(1, pal.BorderStrong)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			skeuoIcon(c, "groups", "orbit", 20, pal.Orange)
			ui.Text(c, "新建协作群聊").FontSize(15).FontWeight(700).TextColor(pal.Ink).Grow(1)
			closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Label("关闭新建群聊弹窗")
			closeBtn.Children(func() { svgIcon(c, "x", 13, pal.Muted) })
			if closeBtn.Clicked() {
				p.groupCreateOpen = false
			}
		})

		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("grp-create-name-%d", p.groupCreateEpoch), "群聊名称 *", "例如：架构评审委员会", &p.groupCreateName, false)
			})
			ui.Box(c).Width(110).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("grp-create-hops-%d", p.groupCreateEpoch), "最大跳数", "4", &p.groupCreateMaxHops, false)
			})
		})

		braunTextField(c, pal, fmt.Sprintf("grp-create-desc-%d", p.groupCreateEpoch), "群聊说明", "多智能体协同目标与接力规则", &p.groupCreateDesc, false)

		var agentList []api.Agent
		if p.store != nil {
			p.store.Read(func(st *state.State) {
				for _, ag := range st.Agents {
					agentList = append(agentList, ag)
				}
			})
		}
		sort.Slice(agentList, func(i, j int) bool { return agentList[i].ID < agentList[j].ID })

		if len(agentList) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				ui.Text(c, "选择群成员 Agent").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, ag := range agentList {
						ag := ag
						name := ag.Name
						if name == "" {
							name = ag.ID
						}
						if braunTogglePill(c, pal, "grp-member-toggle-"+ag.ID, name, p.groupCreateMembers[ag.ID]) {
							p.groupCreateMembers[ag.ID] = !p.groupCreateMembers[ag.ID]
						}
					}
				})
			})
		}

		braunTextField(c, pal, fmt.Sprintf("grp-create-custom-%d", p.groupCreateEpoch), "附加成员 Agent ID（逗号分隔，可选）", "例如：codex-local, agy-wsl", &p.groupCreateCustomAgent, false)

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancelBtn := keycapBtn(c, pal, "grp-create-cancel", "", "取消", "取消新建群聊", false)
			if cancelBtn.Clicked() {
				p.groupCreateOpen = false
			}
			submitBtn := primaryBtn(c, pal, "grp-create-submit", "check", "创建群聊", strings.TrimSpace(p.groupCreateName) == "")
			if submitBtn.Clicked() {
				p.submitCreateGroup()
			}
		})
	})
}

func (p *Page) renderDeleteGroupConfirmModal(c *ui.Context, pal theme.Palette) {
	ui.DialogBase(c, &p.groupDeleteConfirmOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(380).
			Padding(20).
			Gap(12).
			Radius(14).
			Background(pal.CardBg).
			Border(1, pal.Red)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			svgIcon(c, "alert-triangle", 18, pal.Red)
			ui.Text(c, "确认删除群聊").FontSize(15).FontWeight(700).TextColor(pal.Ink)
		})
		ui.Text(c, fmt.Sprintf("确定要删除协作群聊「%s」吗？群聊历史消息与接力配置将被移除。", p.groupDeleteConfirmName)).
			FontSize(12.5).
			TextColor(pal.Muted).
			Wrap()

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancelBtn := keycapBtn(c, pal, "grp-delete-cancel", "", "取消", "取消删除群聊", false)
			if cancelBtn.Clicked() {
				p.groupDeleteConfirmOpen = false
			}
			confirmBtn := dangerBtn(c, pal, "grp-delete-confirm", "trash", "确认删除", false)
			if confirmBtn.Clicked() {
				id := p.groupDeleteConfirmID
				p.groupDeleteConfirmOpen = false
				p.deleteBotGroup(id)
			}
		})
	})
}

// --- Groups API Mutations ---

func (p *Page) submitCreateGroup() {
	name := strings.TrimSpace(p.groupCreateName)
	if name == "" {
		return
	}
	maxHops, err := strconv.Atoi(strings.TrimSpace(p.groupCreateMaxHops))
	if err != nil || maxHops <= 0 {
		maxHops = 4
	}
	seen := make(map[string]bool)
	var members []api.BotGroupMember
	for aid, checked := range p.groupCreateMembers {
		if checked && !seen[aid] {
			seen[aid] = true
			n := aid
			members = append(members, api.BotGroupMember{
				MachineID: "local",
				AgentID:   aid,
				Name:      &n,
			})
		}
	}
	for _, aid := range splitCSV(p.groupCreateCustomAgent) {
		if !seen[aid] {
			seen[aid] = true
			n := aid
			members = append(members, api.BotGroupMember{
				MachineID: "local",
				AgentID:   aid,
				Name:      &n,
			})
		}
	}
	desc := strings.TrimSpace(p.groupCreateDesc)
	p.groupCreateOpen = false

	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "create"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		created, err := p.client.CreateBotGroup(ctx, name, desc, members, maxHops)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err != nil {
			p.groupsError = "创建群聊失败：" + err.Error()
		} else {
			p.groups = append([]api.BotGroup{created}, p.groups...)
			p.selectedGroupID = created.ID
			p.groupsError = ""
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("创建群聊失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已创建协作群聊："+created.Name, state.ToastSuccess)
			p.loadGroupDetailAsync(created.ID, true)
		}
		p.invalidate()
	}()
}

func (p *Page) sendGroupMessage(grp api.BotGroup) {
	text := strings.TrimSpace(p.groupComposer)
	if p.client == nil || text == "" {
		return
	}
	var mentions []string
	for _, m := range grp.Members {
		name := memberDisplayName(m)
		if name != "" && strings.Contains(text, "@"+name) {
			mentions = append(mentions, m.AgentID)
		}
	}
	req := api.SendGroupMessageRequest{
		Text:           text,
		TargetMemberID: p.groupTargetMemberID,
		Mentions:       mentions,
	}
	p.groupComposer = ""
	p.groupTargetMemberID = ""

	p.mu.Lock()
	p.groupActionBusy = "send"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		msg, err := p.client.SendGroupMessage(ctx, grp.ID, req)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil {
			if msg.Text == "" {
				msg.Text = text
			}
			if msg.SenderType == "" {
				msg.SenderType = "user"
			}
			p.groupMessages[grp.ID] = append(p.groupMessages[grp.ID], msg)
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("发送群消息失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("群消息已发送", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) stopBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "stop"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.StopBotGroup(ctx, groupID)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil && updated.ID != "" {
			for i := range p.groups {
				if p.groups[i].ID == updated.ID {
					p.groups[i] = updated
					break
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("停止群聊失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已停止当前群聊接力", state.ToastInfo)
		}
		p.invalidate()
	}()
}

func (p *Page) retryBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "retry"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.RetryBotGroup(ctx, groupID)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil && updated.ID != "" {
			for i := range p.groups {
				if p.groups[i].ID == updated.ID {
					p.groups[i] = updated
					break
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("重试群聊失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已触发群聊重新协调", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) deleteBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "delete"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DeleteBotGroup(ctx, groupID)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil {
			next := make([]api.BotGroup, 0, len(p.groups))
			for _, g := range p.groups {
				if g.ID != groupID {
					next = append(next, g)
				}
			}
			p.groups = next
			delete(p.groupMessages, groupID)
			delete(p.groupBlackboard, groupID)
			if p.selectedGroupID == groupID {
				if len(next) > 0 {
					p.selectedGroupID = next[0].ID
				} else {
					p.selectedGroupID = ""
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("删除群聊失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("群聊已删除", state.ToastInfo)
		}
		p.invalidate()
	}()
}
