package collab

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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
	p.notify()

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
		p.notify()

		if targetID != "" {
			p.loadGroupDetailAsync(targetID, force)
		}
	}()
}

func (p *Page) selectGroup(groupID string) {
	p.selectGroupInternal(groupID, true)
}

func (p *Page) selectGroupInternal(groupID string, fromUI bool) {
	if groupID == "" {
		return
	}
	p.mu.Lock()
	changed := p.selectedGroupID != groupID
	p.selectedGroupID = groupID
	p.mu.Unlock()
	if fromUI {
		p.bump()
	}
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
	delete(p.groupMsgsError, groupID)
	p.mu.Unlock()

	go func(id string) {
		// Fetch fast metadata (group header + blackboard) immediately so UI renders
		// without waiting for suspended member sessions to wake up.
		metaCtx, metaCancel := apiCtx()
		grp, grpErr := p.client.GetBotGroup(metaCtx, id)
		bb, bbErr := p.client.GetBlackboard(metaCtx, "group:"+id)
		metaCancel()

		p.mu.Lock()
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
		p.notify()

		// Cross-machine group message hydration may cold-wake suspended Antigravity/SSH
		// sessions; allow 60s instead of the default 15s apiCtx() timeout.
		msgCtx, msgCancel := context.WithTimeout(context.Background(), 60*time.Second)
		msgs, msgsErr := p.client.ListGroupMessages(msgCtx, id)
		msgCancel()

		p.mu.Lock()
		delete(p.groupMsgsLoading, id)
		if msgsErr == nil {
			p.groupMessages[id] = msgs
			delete(p.groupMsgsError, id)
		} else {
			p.groupMsgsError[id] = msgsErr.Error()
		}
		p.mu.Unlock()
		p.notify()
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

func groupMemberToneColor(index int, pal theme.Palette) style.Color {
	if pal.Dark {
		palette := []style.Color{
			style.RGB(246, 146, 86),
			style.RGB(116, 178, 255),
			style.RGB(94, 212, 166),
			style.RGB(192, 148, 255),
			style.RGB(246, 186, 86),
			style.RGB(244, 134, 172),
		}
		return palette[index%len(palette)]
	}
	palette := []style.Color{
		style.RGB(217, 83, 30),
		style.RGB(37, 99, 235),
		style.RGB(15, 118, 110),
		style.RGB(124, 58, 237),
		style.RGB(180, 83, 9),
		style.RGB(190, 24, 93),
	}
	return palette[index%len(palette)]
}

func resolveGroupMentionLabel(grp api.BotGroup, raw string) string {
	t := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
	if t == "" {
		return raw
	}
	if strings.EqualFold(t, "all") || t == "所有人" {
		return "所有人"
	}
	for _, m := range grp.Members {
		if (m.ID != "" && m.ID == t) || (m.AgentID != "" && m.AgentID == t) {
			return memberDisplayName(m)
		}
		if m.Alias != nil && strings.EqualFold(strings.TrimSpace(*m.Alias), t) {
			return strings.TrimSpace(*m.Alias)
		}
	}
	return t
}

func mergeGroupMessages(base, live []api.BotGroupMessage) []api.BotGroupMessage {
	if len(live) == 0 {
		return base
	}
	if len(base) == 0 {
		return append([]api.BotGroupMessage(nil), live...)
	}
	out := append([]api.BotGroupMessage(nil), base...)
	idxByID := make(map[string]int, len(out))
	for i, m := range out {
		if m.ID != "" {
			idxByID[m.ID] = i
		}
	}
	for _, lm := range live {
		if lm.ID == "" {
			continue
		}
		if idx, ok := idxByID[lm.ID]; ok {
			out[idx] = lm
		} else {
			idxByID[lm.ID] = len(out)
			out = append(out, lm)
		}
	}
	return out
}

type groupLiveContext struct {
	coordination string
	sessions     map[string]api.Session
	tasksByScope map[string][]api.Task
	msgsByScope  map[string][]api.Message
	approvals    []api.Approval
}

func (p *Page) renderGroupsTab(pal theme.Palette, availW float32) {
	p.mu.RLock()
	groups := append([]api.BotGroup(nil), p.groups...)
	selectedID := p.selectedGroupID
	groupsErr := p.groupsError
	groupsLoading := p.groupsLoading
	stageOpen := p.groupsStageOpen
	busy := p.groupActionBusy
	msgs := append([]api.BotGroupMessage(nil), p.groupMessages[selectedID]...)
	msgsLoading := p.groupMsgsLoading[selectedID]
	msgsErr := p.groupMsgsError[selectedID]
	bbEntries := append([]api.BlackboardEntry(nil), p.groupBlackboard[selectedID]...)
	p.mu.RUnlock()

	var agents map[string]api.Agent
	var liveGroups map[string]api.BotGroup
	var liveCoords map[string]string
	var liveGroupMsgs []api.BotGroupMessage
	var allTasks []api.Task
	var storeSelectedGroupID string
	live := groupLiveContext{
		sessions:     make(map[string]api.Session),
		tasksByScope: make(map[string][]api.Task),
		msgsByScope:  make(map[string][]api.Message),
	}
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			storeSelectedGroupID = strings.TrimSpace(st.SelectedBotGroupID)
			agents = make(map[string]api.Agent, len(st.Agents))
			for k, v := range st.Agents {
				agents[k] = v
			}
			if len(st.BotGroups) > 0 {
				liveGroups = make(map[string]api.BotGroup, len(st.BotGroups))
				for k, v := range st.BotGroups {
					liveGroups[k] = v
				}
			}
			if len(st.BotGroupCoordination) > 0 {
				liveCoords = make(map[string]string, len(st.BotGroupCoordination))
				for k, v := range st.BotGroupCoordination {
					liveCoords[k] = v
				}
			}
			for k, s := range st.Sessions {
				live.sessions[k] = s
			}
			for k, list := range st.Tasks {
				cp := append([]api.Task(nil), list...)
				live.tasksByScope[k] = cp
				allTasks = append(allTasks, cp...)
			}
			for k, list := range st.Messages {
				if len(list) > 0 {
					// Keep only tail slice to inspect latest live thinking/tool activity cleanly.
					start := len(list) - 8
					if start < 0 {
						start = 0
					}
					live.msgsByScope[k] = append([]api.Message(nil), list[start:]...)
				}
			}
			for _, ap := range st.Approvals {
				if ap.State == "pending" {
					live.approvals = append(live.approvals, ap)
				}
			}
			if selectedID != "" && len(st.BotGroupMessages[selectedID]) > 0 {
				liveGroupMsgs = append([]api.BotGroupMessage(nil), st.BotGroupMessages[selectedID]...)
			}
		})
	}

	// Consume external BotGroup deep-link / notification jump target (st.SelectedBotGroupID).
	if storeSelectedGroupID != "" {
		if p.store != nil {
			p.store.Update(func(st *state.State) {
				if strings.TrimSpace(st.SelectedBotGroupID) == storeSelectedGroupID {
					st.SelectedBotGroupID = ""
				}
			})
		}
		if storeSelectedGroupID != selectedID {
			p.selectGroupInternal(storeSelectedGroupID, false)
			p.mu.RLock()
			selectedID = p.selectedGroupID
			msgs = append([]api.BotGroupMessage(nil), p.groupMessages[selectedID]...)
			msgsLoading = p.groupMsgsLoading[selectedID]
			msgsErr = p.groupMsgsError[selectedID]
			bbEntries = append([]api.BlackboardEntry(nil), p.groupBlackboard[selectedID]...)
			p.mu.RUnlock()
			if p.store != nil {
				liveGroupMsgs = nil
				p.store.Read(func(st *state.State) {
					if len(st.BotGroupMessages[selectedID]) > 0 {
						liveGroupMsgs = append([]api.BotGroupMessage(nil), st.BotGroupMessages[selectedID]...)
					}
				})
			}
		}
	}

	// Overlay live SSE bot_group.upsert snapshots onto the local list so active speakers,
	// hop counts, and member running states update instantaneously.
	for i := range groups {
		if lg, ok := liveGroups[groups[i].ID]; ok {
			groups[i] = lg
		}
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
		p.selectGroupInternal(selected.ID, false)
	}
	if selected != nil {
		if selected.ID != selectedID && p.store != nil {
			p.store.Read(func(st *state.State) {
				if len(st.BotGroupMessages[selected.ID]) > 0 {
					liveGroupMsgs = append([]api.BotGroupMessage(nil), st.BotGroupMessages[selected.ID]...)
				}
			})
		}
		msgs = mergeGroupMessages(msgs, liveGroupMsgs)
		live.coordination = liveCoords[selected.ID]
	}

	// Scope sidecar tasks to ONLY sessions belonging to the selected group's members
	// (avoids leaking hundreds of unrelated global workspace tasks into the group sidecar).
	var groupTasks []api.Task
	if selected != nil {
		memberSessKeys := make(map[string]bool, len(selected.Members))
		for _, m := range selected.Members {
			if st, ok := memberStateFor(*selected, m); ok && strings.TrimSpace(st.SessionID) != "" {
				memberSessKeys[api.ScopeKey(m.AgentID, st.SessionID)] = true
			}
		}
		if len(memberSessKeys) > 0 {
			for k := range memberSessKeys {
				groupTasks = append(groupTasks, live.tasksByScope[k]...)
			}
		} else {
			groupTasks = allTasks
		}
	}

	// Auto-open right Blackboard Sidecar once when blackboard has entries (matching BotGroupChatPage.tsx).
	if !p.groupSidecarInit && len(bbEntries) > 0 {
		p.groupSidecarOpen = true
		p.groupSidecarInit = true
	}
	if p.groupSidecarTab == "" {
		p.groupSidecarTab = "blackboard"
	}

	showSidecar := (p.groupSidecarOpen || stageOpen) && (availW == 0 || availW >= 900)

	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		// === Left Group Rail (264px, 1:1 BotGroupRail.tsx / GroupsPage.tsx) ===
		ui.Column().
			Key("collab-groups-rail").
			Style(style.Width(264), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).
			Children(func() {
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(14, 14, 12, 14), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						skeuoIcon("groups", "orbit", 20, pal.Orange)
						ui.Text("群聊").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
						ui.Box().Style(style.Padding(1, 7), style.Radius(99), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
							ui.Textf("%d", len(groups)).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(pal.Muted), style.SingleLine(true))
						})
						ui.Box().Style(style.Grow(1))
						newBtn := primaryBtn(pal, "groups-open-create", "plus", "新建", false)
						newBtn.Label("+ 新建群聊")
						newBtn.OnClick(func() {
							p.openCreateGroupModal()
						})
					})

				ui.ScrollView().Key("collab-groups-list-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Padding(10, 10), style.Gap(7)).Children(func() {
						if groupsLoading && len(groups) == 0 {
							ui.Row().Style(style.Padding(18, 10), style.Gap(8), style.Align(style.Center)).Children(func() {
								theme.LiveSpinner(pal, 14)
								ui.Text("正在加载协作群聊…").Style(style.FontSize(12), style.TextColor(pal.Muted))
							})
							return
						}
						if len(groups) == 0 {
							ui.Column().Style(style.Width(style.Fill), style.Padding(24, 10), style.Gap(8), style.Align(style.Center)).Children(func() {
								skeuoIcon("groups", "orbit", 28, pal.Subtle)
								ui.Text("暂无协作群聊").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Muted))
								ui.Text("点击「新建」将多个智能体拉入同一群聊通过 @提及 接力协作。").Style(style.FontSize(11), style.TextColor(pal.Subtle))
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
							rowAttrs := []style.Attr{
								style.Width(style.Fill),
								style.Direction(style.Vertical),
								style.Align(style.Start),
								style.Padding(10, 11),
								style.Gap(6),
								style.Radius(10),
								style.Background(bg),
								style.BorderWidth(1),
								style.BorderColor(border),
								style.Cursor(style.CursorPointer),
							}
							if !isAct {
								rowAttrs = append(rowAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
							}
							row := ui.ButtonBase().
								Key("group-item-" + g.ID).
								Style(rowAttrs...).
								Label(g.Name)
							row.Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
									if hasLive {
										theme.LiveSpinner(pal, 12)
									} else {
										skeuoIcon("groups", "orbit", 15, pal.Orange)
									}
									ui.Text(g.Name).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
										ui.Textf("%d 人", len(g.Members)).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
									})
								})

								// Mini member avatar strip
								if len(g.Members) > 0 {
									ui.Row().Style(style.Width(style.Fill), style.Gap(4), style.Align(style.Center)).Children(func() {
										limit := len(g.Members)
										if limit > 4 {
											limit = 4
										}
										var names []string
										for idx, m := range g.Members[:limit] {
											ui.Box().
												Style(style.Width(18), style.Height(18), style.Radius(99), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(groupMemberToneColor(idx, pal)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
												Children(func() {
													agentAvatar(agentKindKey(m.AgentID, agents), pal.Dark, 14, pal.Muted)
												})
											names = append(names, memberDisplayName(m))
										}
										ui.Text(strings.Join(names, " · ")).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									})
								}

								if g.Description != "" {
									ui.Text(g.Description).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
								}
								maxH := g.MaxHops
								if maxH <= 0 {
									maxH = 4
								}
								ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
									ui.Textf("接力 %d/%d", g.ActiveHop, maxH).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle))
									if hasLive {
										statusPill(pal, "接力发言中", pal.Blue, pal.BlueSoft, true)
									}
								})
							})
							row.OnClick(func() {
								p.selectGroup(g.ID)
							})
						}
					})
				})
			})

		// === Center Main Chat Stage (1:1 BotGroupChatPage.tsx) ===
		ui.Column().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg)).Children(func() {
			if groupsErr != "" {
				ui.Box().Style(style.Width(style.Fill), style.Padding(12, 16, 0, 16), style.NoShrink(true)).Children(func() {
					renderErrorBanner(pal, groupsErr)
				})
			}

			if selected == nil {
				renderEmptyPane(pal, "orbit", "选择或新建协作群聊", "支持多位专才 Agent 在同一群聊内通过 @提及 自主接力协作，并共享群黑板状态。")
				return
			}

			grp := *selected
			p.renderGroupHeader(pal, grp, live, showSidecar, len(bbEntries), busy)
			p.renderGroupMemberPills(pal, grp, live, agents)
			p.renderGroupTranscript(pal, grp, msgs, msgsLoading, msgsErr, live, agents)
			p.renderGroupComposer(pal, grp, busy)
		})

		// === Right Group Sidecar Drawer (1:1 GroupSidecarPanel.tsx) ===
		if selected != nil && showSidecar {
			p.renderGroupSidecarDrawer(pal, *selected, bbEntries, groupTasks, agents)
		}
	})
}

func (p *Page) renderGroupHeader(pal theme.Palette, grp api.BotGroup, live groupLiveContext, sidecarOpen bool, bbCount int, busy string) {
	maxH := grp.MaxHops
	if maxH <= 0 {
		maxH = 4
	}
	hasLive := live.coordination == "running" || live.coordination == "deciding" || len(grp.ActiveSpeakers) > 0 || (grp.ActiveSpeaker != nil && *grp.ActiveSpeaker != "")
	if !hasLive {
		for _, m := range grp.Members {
			st, _ := memberStateFor(grp, m)
			if isMemberSpeakingLive(grp, m, st, live) {
				hasLive = true
				break
			}
		}
	}
	hopRatio := float32(grp.ActiveHop) / float32(maxH)
	if hopRatio < 0 {
		hopRatio = 0
	}
	if hopRatio > 1 {
		hopRatio = 1
	}

	ui.Row().
		Key("group-header-"+grp.ID).
		Style(style.Width(style.Fill), style.Padding(12, 18), style.Gap(12), style.Align(style.Center), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Box().
				Style(style.Width(36), style.Height(36), style.Radius(10), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					skeuoIcon("groups", "orbit", 22, pal.Orange)
				})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text(grp.Name).Style(style.FontSize(15.5), style.FontWeight(750), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
					if hasLive {
						statusPill(pal, "接力发言中", pal.Blue, pal.BlueSoft, true)
					} else {
						statusPill(pal, "就绪", pal.Emerald, pal.EmeraldSoft, true)
					}
					// Drawn Hop Progress pill (1:1 GroupChatHeader.tsx)
					ui.Row().Style(style.Padding(3, 8), style.Gap(6), style.Align(style.Center), style.Radius(7), style.Background(pal.LCDBg), style.NoShrink(true)).Children(func() {
						ui.Textf("%d 位成员 · 接力 %d/%d", len(grp.Members), grp.ActiveHop, maxH).
							Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(pal.LCDInk), style.SingleLine(true))
						ui.Box().Style(style.Width(36), style.Height(5)).Draw(func(painter *ui.Painter, rect ui.Rect) {
							painter.Fill(rect, style.RGBA(255, 255, 255, 0.20), 2.5)
							if hopRatio > 0 {
								fill := ui.Rect{X: rect.X, Y: rect.Y, W: rect.W * hopRatio, H: rect.H}
								painter.Fill(fill, pal.Orange, 2.5)
							}
						})
					})
				})
				if grp.Description != "" {
					ui.Text(grp.Description).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})

			// Right Header Actions: 黑板 (GroupSidecarPanel toggle) + 停止 + 重试 + 删除
			bbAttrs := []style.Attr{
				style.Height(30),
				style.Padding(0, 11),
				style.Gap(5),
				style.Align(style.Center),
				style.Radius(8),
				style.BorderWidth(1),
				style.Cursor(style.CursorPointer),
				style.NoShrink(true),
			}
			if sidecarOpen {
				bbAttrs = append(bbAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
			} else {
				bbAttrs = append(bbAttrs,
					style.Background(pal.CardBg),
					style.BorderColor(pal.Border),
					style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
				)
			}
			bbBtn := ui.ButtonBase().
				Key("group-toggle-sidecar").
				Style(bbAttrs...).
				Label("黑板").
				Checked(sidecarOpen)
			bbBtn.Children(func() {
				skeuoIcon("blackboard", "blackboard", 15, pal.Orange)
				fg := pal.Ink
				if sidecarOpen {
					fg = pal.Orange
				}
				ui.Text("黑板").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
				if bbCount > 0 {
					ui.Box().Style(style.Padding(0, 5), style.Radius(99), style.Background(pal.VioletSoft), style.NoShrink(true)).Children(func() {
						ui.Textf("%d", bbCount).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(pal.Violet), style.SingleLine(true))
					})
				}
			})
			bbBtn.OnClick(func() {
				p.groupSidecarInit = true
				p.groupSidecarOpen = !sidecarOpen
				p.mu.Lock()
				p.groupsStageOpen = false
				p.mu.Unlock()
				p.bump()
			})

			editBtn := keycapBtn(pal, "group-edit-btn", "settings", "设置", "群聊设置（成员、模型、思考强度与审批模式）", busy != "")
			editBtn.OnClick(func() {
				p.openEditGroupModal(grp)
			})

			stopBtn := keycapBtn(pal, "group-stop-btn", "stop", "停止", "停止当前群聊接力发言", busy != "")
			stopBtn.OnClick(func() {
				p.stopBotGroup(grp.ID)
			})

			retryBtn := keycapBtn(pal, "group-retry-btn", "refresh", "重试", "重试群聊协调接力", busy != "")
			retryBtn.OnClick(func() {
				p.retryBotGroup(grp.ID)
			})

			delBtn := dangerBtn(pal, "group-delete-btn", "trash", "删除", busy != "")
			delBtn.Label("删除群聊")
			delBtn.OnClick(func() {
				p.groupDeleteConfirmID = grp.ID
				p.groupDeleteConfirmName = grp.Name
				p.setGroupDeleteConfirmOpen(true)
			})
		})
}

func isMemberSpeakingLive(g api.BotGroup, m api.BotGroupMember, st api.BotGroupMemberState, live groupLiveContext) bool {
	if isMemberSpeaking(g, m, st) {
		return true
	}
	if strings.TrimSpace(st.SessionID) != "" {
		if sess, ok := live.sessions[api.ScopeKey(m.AgentID, st.SessionID)]; ok {
			s := strings.ToLower(strings.TrimSpace(sess.Status))
			return s == "running" || s == "waiting_approval"
		}
	}
	return false
}

func groupMemberKey(m api.BotGroupMember) string {
	if id := strings.TrimSpace(m.ID); id != "" {
		return id
	}
	return strings.TrimSpace(m.AgentID)
}

func (p *Page) renderGroupMemberPills(pal theme.Palette, grp api.BotGroup, live groupLiveContext, agents map[string]api.Agent) {
	allMuted := len(grp.Members) > 0
	for _, m := range grp.Members {
		st, _ := memberStateFor(grp, m)
		if !st.Muted {
			allMuted = false
			break
		}
	}

	ui.Row().
		Key("group-members-strip-"+grp.ID).
		Style(style.Width(style.Fill), style.Padding(8, 18), style.Gap(7), style.Wrap(true), style.Align(style.Center), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// "所有成员" broadcast mute toggle chip (1:1 GroupChatHeader.tsx)
			allBtn := ui.ButtonBase().
				Key("group-all-members-"+grp.ID).
				Style(
					style.Height(28),
					style.Padding(0, 10),
					style.Gap(5),
					style.Align(style.Center),
					style.Radius(99),
					style.Background(pal.CardBg),
					style.BorderWidth(1),
					style.BorderColor(pal.Border),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
				).
				Label("所有成员")
			allBtn.Children(func() {
				ic := "at-sign"
				col := pal.Orange
				if allMuted {
					ic = "slash"
					col = pal.Subtle
				}
				svgIcon(ic, 12.5, col)
				ui.Text("所有成员").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
			})
			allBtn.OnClick(func() {
				nextMute := !allMuted
				changes := make(map[string]bool, len(grp.Members))
				for _, m := range grp.Members {
					if key := groupMemberKey(m); key != "" {
						changes[key] = nextMute
					}
				}
				p.updateGroupMemberMutes(grp.ID, changes)
			})

			if len(grp.Members) == 0 {
				ui.Text("暂无成员").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				return
			}

			for idx, m := range grp.Members {
				m := m
				name := memberDisplayName(m)
				st, _ := memberStateFor(grp, m)
				speaking := isMemberSpeakingLive(grp, m, st, live)
				muted := st.Muted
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

				ui.Row().
					Key("group-member-pill-"+grp.ID+"-"+m.AgentID+"-"+m.ID).
					Style(style.Height(30), style.Padding(0, 8, 0, 5), style.Gap(6), style.Align(style.Center), style.Radius(99), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.NoShrink(true)).
					Children(func() {
						// Avatar ring
						ui.Box().
							Style(style.Width(20), style.Height(20), style.Radius(99), style.Background(pal.CanvasBg), style.BorderWidth(1.5), style.BorderColor(tone), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
							Children(func() {
								if speaking {
									theme.LiveSpinner(pal, 11)
								} else {
									agentAvatar(agentKindKey(m.AgentID, agents), pal.Dark, 15, tone)
								}
							})

						mentionBtn := ui.ButtonBase().
							Style(style.Cursor(style.CursorPointer)).
							Label("@" + name).
							Tooltip("点击在输入框中 @" + name)
						mentionBtn.Children(func() {
							ui.Text(name).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
						})
						mentionBtn.OnClick(func() {
							tag := "@" + name + " "
							next := p.groupComposer
							if !strings.Contains(next, tag) {
								next = strings.TrimSpace(next + " " + tag)
								if next != "" {
									next += " "
								}
							}
							p.setStrField("group-composer-input", &p.groupComposer, next)
							p.groupTargetMemberID = m.ID
						})

						ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(badgeBg), style.NoShrink(true)).Children(func() {
							ui.Text(badgeText).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(badgeCol), style.SingleLine(true))
						})

						// Mute toggle button
						muteBtn := ui.ButtonBase().
							Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Label("禁言切换 " + name).
							Tooltip("切换该成员群聊禁言状态")
						muteBtn.Children(func() {
							if muted {
								svgIcon("slash", 11, pal.Subtle)
							} else {
								svgIcon("mic", 11, pal.Muted)
							}
						})
						muteBtn.OnClick(func() {
							if key := groupMemberKey(m); key != "" {
								p.updateGroupMemberMutes(grp.ID, map[string]bool{key: !muted})
							}
						})

						if st.SessionID != "" {
							openBtn := ui.ButtonBase().
								Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
								Label("查看成员会话 " + name).
								Tooltip("打开该成员会话")
							openBtn.Children(func() {
								svgIcon("external-link", 11, pal.Muted)
							})
							openBtn.OnClick(func() {
								p.openSession(m.AgentID, st.SessionID)
							})
						}
					})
			}
		})
}

func (p *Page) renderGroupTranscript(

	pal theme.Palette,
	grp api.BotGroup,
	msgs []api.BotGroupMessage,
	loading bool,
	loadErr string,
	live groupLiveContext,
	agents map[string]api.Agent,
) {
	memberIndexByID := make(map[string]int, len(grp.Members))
	memberSessionOwners := make(map[string]api.BotGroupMember, len(grp.Members))
	for i, m := range grp.Members {
		if m.ID != "" {
			memberIndexByID[m.ID] = i
		}
		if m.AgentID != "" {
			memberIndexByID[m.AgentID] = i
		}
		if st, ok := memberStateFor(grp, m); ok && strings.TrimSpace(st.SessionID) != "" {
			memberSessionOwners[api.ScopeKey(m.AgentID, st.SessionID)] = m
		}
	}

	// Collect pending approvals targeting any member session in this group.
	var groupApprovals []api.Approval
	pendingApprovalByScope := make(map[string]api.Approval)
	for _, ap := range live.approvals {
		sk := api.ScopeKey(ap.AgentID, ap.SessionID)
		if _, ok := memberSessionOwners[sk]; ok {
			groupApprovals = append(groupApprovals, ap)
			if _, exists := pendingApprovalByScope[sk]; !exists {
				pendingApprovalByScope[sk] = ap
			}
		}
	}

	// Collect active members (speaking / running / waiting approval) for live per-member activity cards.
	type activeMemberCard struct {
		idx      int
		member   api.BotGroupMember
		st       api.BotGroupMemberState
		phase    string // working | thinking | tool | approval
		title    string
		detail   string
		approval bool
	}
	var activeCards []activeMemberCard
	for idx, m := range grp.Members {
		st, _ := memberStateFor(grp, m)
		sk := ""
		if strings.TrimSpace(st.SessionID) != "" {
			sk = api.ScopeKey(m.AgentID, st.SessionID)
		}
		_, hasAppr := pendingApprovalByScope[sk]
		if !isMemberSpeakingLive(grp, m, st, live) && !hasAppr {
			continue
		}
		phase := "working"
		title := "正在处理中"
		detail := "脑力小马达已启动，稍候带着结果回来。"
		if hasAppr {
			phase = "approval"
			title = "等待你的授权"
			detail = strings.TrimSpace(pendingApprovalByScope[sk].Title)
			if detail == "" {
				detail = "需要你点个头，就能继续啦。"
			}
		} else if sk != "" {
			// Inspect live running task first (shows exact shell command / tool being executed!)
			for ti := len(live.tasksByScope[sk]) - 1; ti >= 0; ti-- {
				tk := live.tasksByScope[sk][ti]
				ts := strings.ToLower(strings.TrimSpace(tk.Status))
				if ts == "running" || ts == "in_progress" || ts == "pending" {
					phase = "tool"
					title = "正在执行任务"
					if strings.TrimSpace(tk.Title) != "" {
						detail = strings.TrimSpace(tk.Title)
					} else {
						detail = "袖子挽好了，正在动手处理。"
					}
					break
				}
			}
			// Fall back to latest in-progress session message (thinking / tool)
			if phase == "working" {
				smsgs := live.msgsByScope[sk]
				if len(smsgs) > 0 {
					last := smsgs[len(smsgs)-1]
					switch last.Kind {
					case "thinking":
						phase = "thinking"
						title = "正在思考中"
						detail = "灵感正在连线，稍等一下下。"
					case "tool":
						phase = "tool"
						title = "正在执行任务"
						if tTitle, _ := last.Tool["title"].(string); strings.TrimSpace(tTitle) != "" {
							detail = strings.TrimSpace(tTitle)
						} else {
							detail = "袖子挽好了，正在动手处理。"
						}
					default:
						if txt := strings.TrimSpace(last.EffectiveText()); txt != "" && last.Role == "assistant" {
							r := []rune(strings.ReplaceAll(txt, "\n", " "))
							if len(r) > 96 {
								detail = string(r[:96]) + "…"
							} else {
								detail = string(r)
							}
						}
					}
				}
			}
		}
		activeCards = append(activeCards, activeMemberCard{
			idx:      idx,
			member:   m,
			st:       st,
			phase:    phase,
			title:    title,
			detail:   detail,
			approval: hasAppr,
		})
	}

	ui.ScrollView().Key("group-transcript-"+grp.ID).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
		// Full-width transcript canvas (no narrow left-pinned MaxWidth) so right-aligned
		// user messages anchor cleanly to the right edge on wide/ultrawide displays.
		ui.Column().Style(style.Width(style.Fill), style.Padding(18, 28), style.Gap(14)).Children(func() {
			if loading && len(msgs) == 0 {
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Padding(16, 0)).Children(func() {
					theme.LiveSpinner(pal, 14)
					ui.Text("正在加载群聊消息（如成员会话休眠中将自动唤醒）…").Style(style.FontSize(12.5), style.TextColor(pal.Muted))
				})
				return
			}
			if loadErr != "" && len(msgs) == 0 {
				ui.Column().
					Style(style.Width(style.Fill), style.MaxWidth(720), style.Padding(16, 18), style.Gap(10), style.Radius(10), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red)).
					Children(func() {
						ui.Text("加载群聊消息失败").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Red))
						ui.Text(loadErr).Style(style.FontSize(12), style.TextColor(pal.Ink))
						retryBtn := keycapBtn(pal, "grp-msgs-retry-"+grp.ID, "refresh", "重新加载", "重新拉取群聊消息", false)
						retryBtn.OnClick(func() {
							p.loadGroupDetailAsync(grp.ID, true)
						})
					})
				return
			}
			if loadErr != "" {
				ui.Row().
					Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(10), style.Align(style.Center), style.Radius(8), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber)).
					Children(func() {
						ui.Text("同步历史消息异常："+loadErr).Style(style.FontSize(11.5), style.TextColor(pal.Amber), style.Grow(1), style.MinWidth(0))
						retryBtn := keycapBtn(pal, "grp-msgs-retry-inline-"+grp.ID, "refresh", "重试", "重新同步群聊消息", false)
						retryBtn.OnClick(func() {
							p.loadGroupDetailAsync(grp.ID, true)
						})
					})
			}
			if len(msgs) == 0 && len(activeCards) == 0 && len(groupApprovals) == 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(40, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
					skeuoIcon("chat", "chat", 30, pal.Subtle)
					ui.Text("群聊暂无消息").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Muted))
					ui.Text("在下方输入框发送指令或点击 @成员 触发多智能体接力讨论。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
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
					ui.Row().Key("group-msg-"+m.ID).Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(10), style.Align(style.Start)).Children(func() {
						ui.Column().Style(style.MaxWidth(760), style.Gap(4), style.Align(style.End)).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								if m.CreatedAt != "" {
									ui.Text(compactTime(m.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true))
								}
								ui.Text(sender).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
							})
							ui.Column().
								Style(style.Padding(10, 14), style.Gap(6), style.Background(pal.UserBubbleBg), style.BorderWidth(1), style.BorderColor(pal.UserBubbleBorder), style.Radius(12, 4, 12, 12)).
								Children(func() {
									if len(m.Mentions) > 0 {
										ui.Row().Style(style.Gap(5), style.Wrap(true)).Children(func() {
											for _, mt := range m.Mentions {
												statusPill(pal, "@"+resolveGroupMentionLabel(grp, mt), pal.Orange, pal.OrangeSoft, false)
											}
										})
									}
									if strings.TrimSpace(m.Text) != "" {
										markdown.View(m.Text, &p.mdOpts)
									}
								})
						})

						ui.Box().
							Style(style.Width(30), style.Height(30), style.Radius(99), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
							Children(func() {
								ui.Text("你").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Orange))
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

				ui.Row().Key("group-msg-"+m.ID).Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
					// Agent circular avatar
					ui.Box().
						Style(style.Width(32), style.Height(32), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1.5), style.BorderColor(tone), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							agentAvatar(agentKindKey(m.SenderID, agents), pal.Dark, 22, tone)
						})

					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MaxWidth(920), style.Gap(4)).Children(func() {
						// Author meta row
						ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
							ui.Text(sender).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
							if m.SenderID != "" {
								ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
									ui.Text(formatAgentKindLabel(m.SenderID, agents)).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
								})
							}
							if m.HopCount > 0 {
								statusPill(pal, fmt.Sprintf("接力 #%d", m.HopCount), pal.Violet, pal.VioletSoft, false)
							}
							for _, mt := range m.Mentions {
								statusPill(pal, "@"+resolveGroupMentionLabel(grp, mt), pal.Orange, pal.OrangeSoft, false)
							}
							ui.Box().Style(style.Grow(1))
							if m.SessionID != "" && m.SenderID != "" {
								openSess := ui.ButtonBase().
									Style(style.Height(22), style.Padding(0, 7), style.Radius(6), style.Background(pal.WellBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
									Label("打开消息会话 " + m.ID)
								openSess.Children(func() {
									ui.Text("查看会话").Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
								})
								openSess.OnClick(func() {
									p.openSession(m.SenderID, m.SessionID)
								})
							}
							if m.CreatedAt != "" {
								ui.Text(compactTime(m.CreatedAt)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
						})

						// Message Card
						ui.Column().
							Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Radius(4, 12, 12, 12)).
							Children(func() {
								if strings.TrimSpace(m.Text) != "" {
									markdown.View(m.Text, &p.mdOpts).Style(style.Width(style.Fill))
								}
							})
					})
				})
			}

			// Inline Pending Approval Cards for group members (1:1 BotGroupChatPage.tsx)
			for _, ap := range groupApprovals {
				ap := ap
				owner := memberSessionOwners[api.ScopeKey(ap.AgentID, ap.SessionID)]
				ownerName := memberDisplayName(owner)
				apTitle := strings.TrimSpace(ap.Title)
				if apTitle == "" {
					apTitle = "等待授权"
				}
				ui.Row().
					Key("group-approval-"+ap.ID).
					Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(10), style.Align(style.Center), style.Radius(10), style.Background(pal.AmberSoft), style.BorderWidth(1), style.BorderColor(pal.Amber)).
					Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								statusPill(pal, ownerName+" · 等待授权", pal.Amber, pal.CardBg, true)
								ui.Text(apTitle).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
							})
							if strings.TrimSpace(ap.Detail) != "" {
								ui.Text(strings.TrimSpace(ap.Detail)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
							}
						})
						allowBtn := primaryBtn(pal, "grp-appr-ok-"+ap.ID, "check", "允许", false)
						allowBtn.OnClick(func() {
							p.respondGroupApproval(ap, "approve")
						})
						denyBtn := dangerBtn(pal, "grp-appr-no-"+ap.ID, "x", "拒绝", false)
						denyBtn.OnClick(func() {
							p.respondGroupApproval(ap, "cancel")
						})
					})
			}

			// Live Per-Member Activity Cards (1:1 GroupChatActivity.tsx + live tool progress!)
			if live.coordination == "deciding" || len(activeCards) > 0 {
				ui.Column().Key("group-live-activity-"+grp.ID).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					if live.coordination == "deciding" {
						ui.Row().
							Style(style.Width(style.Fill), style.MaxWidth(760), style.Padding(10, 14), style.Gap(10), style.Align(style.Center), style.Radius(10), style.Background(pal.VioletSoft), style.BorderWidth(1), style.BorderColor(pal.Violet)).
							Children(func() {
								theme.LiveSpinner(pal, 14)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text("决策模型 正在思考下一棒").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Violet), style.SingleLine(true))
									ui.Text("接力棒交给谁，正在安排中…").Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true))
								})
							})
					}
					for _, ac := range activeCards {
						ac := ac
						name := memberDisplayName(ac.member)
						tone := groupMemberToneColor(ac.idx, pal)
						bg, border := pal.CardBg, pal.Border
						phaseCol, phaseBg := pal.Blue, pal.BlueSoft
						if ac.approval {
							bg, border = pal.AmberSoft, pal.Amber
							phaseCol, phaseBg = pal.Amber, pal.CardBg
						} else if ac.phase == "tool" {
							phaseCol, phaseBg = pal.Orange, pal.OrangeSoft
						} else if ac.phase == "thinking" {
							phaseCol, phaseBg = pal.Violet, pal.VioletSoft
						}
						ui.Row().
							Key("group-activity-"+ac.member.ID+"-"+ac.member.AgentID).
							Style(style.Width(style.Fill), style.MaxWidth(820), style.Padding(10, 14), style.Gap(10), style.Align(style.Center), style.Radius(10), style.Background(bg), style.BorderWidth(1), style.BorderColor(border)).
							Children(func() {
								ui.Box().
									Style(style.Width(28), style.Height(28), style.Radius(99), style.Background(pal.CanvasBg), style.BorderWidth(1.5), style.BorderColor(tone), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
									Children(func() {
										agentAvatar(agentKindKey(ac.member.AgentID, agents), pal.Dark, 19, tone)
									})
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
									ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Text(name).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
										statusPill(pal, ac.title, phaseCol, phaseBg, true)
										if !ac.approval {
											theme.LiveSpinner(pal, 11)
										}
									})
									ui.Text(ac.detail).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
								})
								if strings.TrimSpace(ac.st.SessionID) != "" {
									goBtn := keycapBtn(pal, "grp-act-open-"+ac.member.ID, "external-link", "查看会话", "打开 "+name+" 的实时会话", false)
									goBtn.OnClick(func() {
										p.openSession(ac.member.AgentID, ac.st.SessionID)
									})
								}
							})
					}
				})
			}
		})
	})
}

func (p *Page) respondGroupApproval(ap api.Approval, action string) {
	if p.client == nil || strings.TrimSpace(ap.AgentID) == "" || strings.TrimSpace(ap.SessionID) == "" {
		return
	}
	target := strings.TrimSpace(ap.TargetID)
	if target == "" {
		target = ap.ID
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.CreateCommand(ctx, api.CommandPayload{
			AgentID:   ap.AgentID,
			SessionID: ap.SessionID,
			Action:    action,
			TargetID:  &target,
		})
		if err != nil {
			p.pushToast("审批提交失败："+err.Error(), state.ToastError)
		} else if action == "approve" {
			p.pushToast("已允许成员继续执行", state.ToastSuccess)
		} else {
			p.pushToast("已拒绝该操作", state.ToastInfo)
		}
		p.notify()
	}()
}

func (p *Page) renderGroupComposer(pal theme.Palette, grp api.BotGroup, busy string) {
	compSig := p.strSig("group-composer-input", &p.groupComposer)

	ui.Column().
		Key("group-composer-"+grp.ID).
		Style(style.Width(style.Fill), style.Padding(10, 18, 14, 18), style.Gap(8), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			// Quick @mention pill bar
			if len(grp.Members) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("快捷提及:").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Subtle), style.NoShrink(true))
					allChip := ui.ButtonBase().
						Key("group-mention-all-"+grp.ID).
						Style(style.Height(22), style.Padding(0, 8), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
						Label("@所有人")
					allChip.Children(func() {
						ui.Text("@所有人").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
					})
					allChip.OnClick(func() {
						next := p.groupComposer
						if !strings.Contains(next, "@所有人") {
							next = strings.TrimSpace("@所有人 "+next) + " "
							p.setStrField("group-composer-input", &p.groupComposer, next)
						}
					})
					for _, m := range grp.Members {
						m := m
						name := memberDisplayName(m)
						chip := ui.ButtonBase().
							Key("group-quick-mention-"+m.ID+"-"+m.AgentID).
							Style(style.Height(22), style.Padding(0, 8), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
							Label("快捷@" + name)
						chip.Children(func() {
							ui.Text("@"+name).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
						})
						chip.OnClick(func() {
							tag := "@" + name + " "
							next := p.groupComposer
							if !strings.Contains(next, tag) {
								next = strings.TrimSpace(next+" "+tag) + " "
								p.setStrField("group-composer-input", &p.groupComposer, next)
							}
							p.groupTargetMemberID = m.ID
						})
					}
				})
			}

			// Elevated composer card
			ui.Column().
				Style(style.Width(style.Fill), style.Padding(9, 12), style.Gap(8), style.Radius(13), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong)).
				Children(func() {
					ui.TextAreaBase(compSig).
						Placeholder("向群聊发送消息，输入 @成员名 定向触发接力协作…").
						OnChange(func() {
							p.groupComposer = compSig.Peek()
						}).
						OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter && k.Mods == 0 {
								text := strings.TrimSpace(k.Text())
								if text != "" {
									p.groupComposer = text
									p.sendGroupMessage(grp)
								}
								return true
							}
							return false
						}).
						Key("group-composer-input").
						Style(style.Width(style.Fill), style.MinHeight(44), style.MaxHeight(124), style.FontSize(13), style.LineHeight(1.5), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
						Label("群聊消息输入框")

					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						ui.Text("Enter 发送 · Shift + Enter 换行").Style(style.FontSize(11), style.TextColor(pal.Subtle), style.Grow(1))
						ui.Dynamic(func() {
							txt := compSig.Get()
							sendBtn := primaryBtn(pal, "group-send-btn", "send", "发送群消息", busy == "send" || strings.TrimSpace(txt) == "")
							sendBtn.OnClick(func() {
								p.sendGroupMessage(grp)
							})
						})
					})
				})
		})
}

func (p *Page) renderGroupSidecarDrawer(
	pal theme.Palette,
	grp api.BotGroup,
	bbEntries []api.BlackboardEntry,
	allTasks []api.Task,
	agents map[string]api.Agent,
) {
	ui.Column().
		Key("group-sidecar-drawer-"+grp.ID).
		Style(style.Width(312), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 0, 1)).
		Children(func() {
			// Drawer Header
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Gap(8), style.Align(style.Center), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					skeuoIcon("blackboard", "blackboard", 18, pal.Violet)
					ui.Text("群聊黑板与成员").Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
					closeBtn := ui.ButtonBase().
						Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
						Label("关闭群聊侧栏")
					closeBtn.Children(func() { svgIcon("x", 13, pal.Muted) })
					closeBtn.OnClick(func() {
						p.groupSidecarInit = true
						p.groupSidecarOpen = false
						p.mu.Lock()
						p.groupsStageOpen = false
						p.mu.Unlock()
						p.bump()
					})
				})

			// 2-Segment Switcher: 群聊黑板 | 成员工位
			ui.Row().Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(4), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				for _, tab := range []struct {
					ID    string
					Label string
				}{
					{"blackboard", fmt.Sprintf("群聊黑板 (%d)", len(bbEntries))},
					{"members", fmt.Sprintf("成员工位 (%d)", len(grp.Members))},
				} {
					tab := tab
					sel := p.groupSidecarTab == tab.ID
					bg, border, fg := pal.WellBg, pal.Border, pal.Muted
					if sel {
						bg, border, fg = pal.OrangeSoft, pal.Orange, pal.Orange
					}
					btn := ui.ButtonBase().
						Key("group-sidecar-tab-"+tab.ID).
						Style(style.Grow(1), style.Height(28), style.Radius(7), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
						Label(tab.Label)
					btn.Children(func() {
						ui.Text(tab.Label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
					})
					btn.OnClick(func() {
						p.groupSidecarTab = tab.ID
						p.bump()
					})
				}
			})

			ui.ScrollView().Key("group-sidecar-scroll-"+p.groupSidecarTab).Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(12, 12), style.Gap(10)).Children(func() {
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
							ui.Column().
								Key("sidecar-member-"+m.ID+"-"+m.AgentID).
								Style(style.Width(style.Fill), style.Padding(10, 11), style.Gap(6), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
								Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
										ui.Box().Style(style.Width(24), style.Height(24), style.Radius(99), style.Background(pal.CardBg), style.BorderWidth(1.5), style.BorderColor(tone), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
											agentAvatar(agentKindKey(m.AgentID, agents), pal.Dark, 17, tone)
										})
										ui.Text(name).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true), style.Ellipsis("…"))
										statusPill(pal, stateLbl, fg, bg, true)
									})
									ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Text(formatAgentKindLabel(m.AgentID, agents)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.Grow(1), style.SingleLine(true))
										if st.SessionID != "" {
											goBtn := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("工位跳转 " + name)
											goBtn.Children(func() {
												ui.Text("进入会话 →").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
											})
											goBtn.OnClick(func() {
												p.openSession(m.AgentID, st.SessionID)
											})
										}
									})
								})
						}
						return
					}

					// Blackboard Tab (default)
					if len(bbEntries) == 0 {
						ui.Column().Style(style.Width(style.Fill), style.Padding(20, 12), style.Gap(6), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).Children(func() {
							skeuoIcon("blackboard", "blackboard", 22, pal.Subtle)
							ui.Text("群聊黑板为空").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Muted))
							ui.Text("当群成员写入共享状态、审查结论或发布门禁键值时，将实时同步展示在此。").Style(style.FontSize(11), style.TextColor(pal.Subtle))
						})
					} else {
						for _, ent := range bbEntries {
							ui.Column().
								Key("sidecar-bb-"+ent.Key).
								Style(style.Width(style.Fill), style.Padding(10, 11), style.Gap(6), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
								Children(func() {
									ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
										statusPill(pal, "#"+ent.Key, pal.Violet, pal.VioletSoft, false)
										ui.Box().Style(style.Grow(1))
									})
									if strings.TrimSpace(ent.Value) != "" {
										markdown.View(strings.TrimSpace(ent.Value), &p.mdOpts).Style(style.Width(style.Fill))
									}
								})
						}
					}

					// Related active workspace tasks
					if len(allTasks) > 0 {
						ui.Column().Style(style.Width(style.Fill), style.Gap(6), style.Padding(6, 0, 0, 0), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
							ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
								skeuoIcon("tasks", "tasks", 14, pal.Orange)
								ui.Textf("协作任务进度 (%d)", len(allTasks)).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink))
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
								ui.Row().
									Key("sidecar-task-"+tk.ID).
									Style(style.Width(style.Fill), style.Padding(7, 9), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
									Children(func() {
										statusPill(pal, tk.Status, fg, bg, true)
										ui.Text(tk.Title).Style(style.FontSize(11.5), style.FontWeight(550), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									})
							}
						})
					}
				})
			})
		})
}

func (p *Page) renderDeleteGroupConfirmModal() {
	p.initSignals()
	c := ui.Current()

	ui.DialogBase(p.groupDeleteConfirmOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(theme.ColorOverlayBackdrop))
		panel.Style(
			style.Width(380),
			style.Padding(20),
			style.Gap(12),
			style.Radius(14),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorRed),
		)

		ui.Dynamic(func() {
			p.localRev().Track()
			pal := theme.For(p.trackDark(c))

			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
					svgIcon("alert-triangle", 18, pal.Red)
					ui.Text("确认删除群聊").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
				})
				ui.Textf("确定要删除协作群聊「%s」吗？群聊历史消息与接力配置将被移除。", p.groupDeleteConfirmName).
					Style(style.FontSize(12.5), style.TextColor(pal.Muted))

				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
					cancelBtn := keycapBtn(pal, "grp-delete-cancel", "", "取消", "取消删除群聊", false)
					cancelBtn.OnClick(func() {
						p.setGroupDeleteConfirmOpen(false)
					})
					confirmBtn := dangerBtn(pal, "grp-delete-confirm", "trash", "确认删除", false)
					confirmBtn.OnClick(func() {
						id := p.groupDeleteConfirmID
						p.setGroupDeleteConfirmOpen(false)
						p.deleteBotGroup(id)
					})
				})
			})
		})
	})
}

// --- Groups API Mutations ---

func cloneGroupMemberStates(src map[string]api.BotGroupMemberState) map[string]api.BotGroupMemberState {
	out := make(map[string]api.BotGroupMemberState, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (p *Page) updateGroupMemberMutes(groupID string, changes map[string]bool) {
	if strings.TrimSpace(groupID) == "" || len(changes) == 0 {
		return
	}
	if p.client == nil {
		p.mu.Lock()
		for i := range p.groups {
			if p.groups[i].ID == groupID {
				nextStates := cloneGroupMemberStates(p.groups[i].MemberStates)
				for mid, muted := range changes {
					st := nextStates[mid]
					st.Muted = muted
					nextStates[mid] = st
				}
				p.groups[i].MemberStates = nextStates
				break
			}
		}
		p.mu.Unlock()
		p.bump()
		return
	}

	p.mu.Lock()
	p.groupActionBusy = "mute"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.UpdateBotGroup(ctx, groupID, map[string]any{
			"member_mutes": changes,
		})
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil {
			for i := range p.groups {
				if p.groups[i].ID == groupID {
					if updated.ID != "" {
						p.groups[i] = updated
					} else {
						nextStates := cloneGroupMemberStates(p.groups[i].MemberStates)
						for mid, muted := range changes {
							st := nextStates[mid]
							st.Muted = muted
							nextStates[mid] = st
						}
						p.groups[i].MemberStates = nextStates
						updated = p.groups[i]
					}
					break
				}
			}
		}
		p.mu.Unlock()
		if err == nil && p.store != nil && updated.ID != "" {
			p.store.Update(func(st *state.State) {
				if st.BotGroups != nil {
					if _, exists := st.BotGroups[updated.ID]; exists {
						st.BotGroups[updated.ID] = updated
					}
				}
			})
		}
		if err != nil {
			p.pushToast("更新成员禁言状态失败："+err.Error(), state.ToastError)
		}
		p.notify()
	}()
}

func extractGroupMentions(grp api.BotGroup, text string) []string {
	lowerText := strings.ToLower(text)
	mentionAll := strings.Contains(text, "@所有人") || strings.Contains(lowerText, "@all")
	var mentions []string
	seen := make(map[string]bool, len(grp.Members))
	add := func(key string) {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		mentions = append(mentions, key)
	}
	if mentionAll {
		for _, m := range grp.Members {
			st, _ := memberStateFor(grp, m)
			if st.Muted {
				continue
			}
			add(groupMemberKey(m))
		}
		return mentions
	}
	for _, m := range grp.Members {
		matched := false
		if name := memberDisplayName(m); name != "" && strings.Contains(lowerText, "@"+strings.ToLower(name)) {
			matched = true
		}
		if !matched && m.Name != nil && strings.TrimSpace(*m.Name) != "" && strings.Contains(lowerText, "@"+strings.ToLower(strings.TrimSpace(*m.Name))) {
			matched = true
		}
		if !matched && m.ID != "" && strings.Contains(lowerText, "@"+strings.ToLower(strings.TrimSpace(m.ID))) {
			matched = true
		}
		if matched {
			add(groupMemberKey(m))
		}
	}
	return mentions
}

func (p *Page) sendGroupMessage(grp api.BotGroup) {
	text := strings.TrimSpace(p.groupComposer)
	if p.client == nil || text == "" {
		return
	}
	mentions := extractGroupMentions(grp, text)
	req := api.SendGroupMessageRequest{
		Text:           text,
		TargetMemberID: p.groupTargetMemberID,
		Mentions:       mentions,
	}

	p.mu.Lock()
	p.groupActionBusy = "send"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		msg, err := p.client.SendGroupMessage(ctx, grp.ID, req)
		p.mu.Lock()
		p.groupActionBusy = ""
		if err == nil {
			p.groupClearComposerPend = true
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
		p.notify()
	}()
}

func (p *Page) stopBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "stop"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
	}()
}

func (p *Page) retryBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "retry"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
	}()
}

func (p *Page) deleteBotGroup(groupID string) {
	if p.client == nil || groupID == "" {
		return
	}
	p.mu.Lock()
	p.groupActionBusy = "delete"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
	}()
}
