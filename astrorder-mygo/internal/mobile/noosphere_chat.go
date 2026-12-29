package mobile

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func apiConciergeRealmID(cs *api.ConciergeLiveState) string {
	if cs == nil {
		return ""
	}
	return strings.TrimSpace(api.ConciergeActiveRealmID(cs))
}

func isNoosphereSession(sess api.Session) bool {
	ws := firstNonEmpty(sess.WorktreeRootWorkspace, sess.Workspace)
	if isManagedNoosphereWS(ws) {
		return true
	}
	pid := strings.ToLower(strings.TrimSpace(sess.ProjectID))
	if strings.HasPrefix(pid, "noosphere:") {
		return true
	}
	pname := strings.TrimSpace(sess.ProjectName)
	return strings.HasPrefix(pname, "识海")
}

// mobIsNoosphereChat reports whether the mobile Chat tab is currently displaying
// a Noosphere (识海) unified realm conversation.
func mobIsNoosphereChat(snap *mobileSnap) bool {
	if snap == nil {
		return false
	}
	if snap.NoosphereChatActive {
		return true
	}
	if snap.HasSession && isNoosphereSession(snap.Session) {
		return true
	}
	return false
}

// inferNoosphereRealmFromSession matches a session's managed workspace or project name
// back to a realm ID from realms (e.g. ".../noosphere-realms/life" -> "life" or "realm_life").
func inferNoosphereRealmFromSession(sess api.Session, realms []api.NoosphereRealm) string {
	ws := strings.ReplaceAll(strings.TrimRight(strings.TrimSpace(firstNonEmpty(sess.WorktreeRootWorkspace, sess.Workspace)), `/\`), `\`, "/")
	slug := ""
	if idx := strings.Index(strings.ToLower(ws), "/noosphere-realms/"); idx >= 0 {
		rest := ws[idx+len("/noosphere-realms/"):]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			rest = rest[:slash]
		}
		slug = strings.TrimSpace(rest)
	}
	if slug != "" {
		for _, r := range realms {
			if strings.EqualFold(strings.TrimSpace(r.ID), slug) ||
				strings.EqualFold(strings.TrimSpace(r.Slug), slug) ||
				strings.EqualFold(strings.TrimSpace(r.Name), slug) ||
				strings.EqualFold(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(r.ID)), "realm_"), strings.ToLower(slug)) {
				return r.ID
			}
		}
		return slug
	}
	pid := strings.TrimSpace(sess.ProjectID)
	if strings.HasPrefix(strings.ToLower(pid), "noosphere:") {
		raw := strings.TrimSpace(pid[len("noosphere:"):])
		for _, r := range realms {
			if strings.EqualFold(r.ID, raw) || strings.EqualFold(r.Slug, raw) {
				return r.ID
			}
		}
		if raw != "" {
			return raw
		}
	}
	return ""
}

func (m *MobileApp) mobActiveNoosphereRealmID(snap *mobileSnap) string {
	if snap == nil {
		return ""
	}
	if snap.NoosphereChatActive {
		return strings.TrimSpace(snap.NoosphereActiveRealmID)
	}
	if snap.HasSession && isNoosphereSession(snap.Session) {
		if r := inferNoosphereRealmFromSession(snap.Session, m.collectMobileRealms(snap)); r != "" {
			return r
		}
	}
	if r := strings.TrimSpace(snap.NoosphereActiveRealmID); r != "" {
		return r
	}
	return firstNonEmpty(snap.NoosphereGlance.ActiveRealmID, apiConciergeRealmID(snap.NoosphereConcierge))
}

func (m *MobileApp) mobNoosphereRealmLabel(snap *mobileSnap, realmID string) string {
	realmID = strings.TrimSpace(realmID)
	if realmID == "" {
		return "全部"
	}
	for _, r := range m.collectMobileRealms(snap) {
		if strings.EqualFold(r.ID, realmID) || strings.EqualFold(r.Slug, realmID) ||
			strings.EqualFold(strings.TrimPrefix(strings.ToLower(r.ID), "realm_"), strings.TrimPrefix(strings.ToLower(realmID), "realm_")) {
			if strings.TrimSpace(r.Name) != "" {
				return strings.TrimSpace(r.Name)
			}
			return r.ID
		}
	}
	switch strings.ToLower(strings.TrimPrefix(realmID, "realm_")) {
	case "work":
		return "工作"
	case "life":
		return "生活"
	case "invest", "finance":
		return "个人投资"
	default:
		return realmID
	}
}

func mobRealmDotColor(p theme.Palette, realm api.NoosphereRealm) ui.Color {
	key := strings.ToLower(strings.TrimSpace(firstNonEmpty(realm.Slug, realm.ID, realm.Name)))
	switch {
	case strings.Contains(key, "work") || strings.Contains(key, "工作"):
		return p.Blue
	case strings.Contains(key, "life") || strings.Contains(key, "生活"):
		return p.Emerald
	case strings.Contains(key, "invest") || strings.Contains(key, "finance") || strings.Contains(key, "投资"):
		return p.Amber
	default:
		return p.Violet
	}
}

// renderMobileNoosphereChatBar draws the compact Braun ET66 Noosphere realm switcher,
// fullscreen Avatar launcher ("化身"), and "+ 新对话" trigger at the top of Chat when
// viewing a Noosphere conversation (1:1 Desktop GlanceBar + MobileNoosphereUnifiedHome).
func (m *MobileApp) renderMobileNoosphereChatBar(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	realms := m.collectMobileRealms(snap)
	activeRealm := m.mobActiveNoosphereRealmID(snap)

	barBg := p.CardActive
	if p.Dark {
		barBg = ui.Hex("#181A20")
	}

	ui.Row(c.Key("mob-noosphere-chat-bar")).
		WidthPercent(100).
		Height(40).
		Padding(0, 8, 0, 10).
		Gap(6).
		AlignItems(ui.Center).
		Background(barBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Border).
		Shrink(0).
		Children(func() {
			// Horizontally scrollable Realm pills ("全部" + every Noosphere realm)
			ui.ScrollHorizontal(c.Key("mob-noosphere-chat-realms")).
				Grow(1).
				MinWidth(0).
				Height(40).
				Scrollbars(false).
				Gap(5).
				AlignItems(ui.Center).
				Children(func() {
					renderRealmChip := func(id, label string, dotCol ui.Color, showDot bool) {
						active := false
						if id == "" {
							active = activeRealm == ""
						} else if activeRealm != "" {
							active = strings.EqualFold(activeRealm, id) ||
								strings.EqualFold(strings.TrimPrefix(strings.ToLower(activeRealm), "realm_"), strings.TrimPrefix(strings.ToLower(id), "realm_"))
						}
						bg := p.CardBg
						bd := p.Border
						fg := p.Muted
						if active {
							bg = p.VioletSoft
							bd = p.Violet
							fg = p.Ink
						}
						pill := ui.Row(c.Key("mob-nchat-realm-"+mobNonEmpty(id, "all"))).
							Height(26).
							Padding(0, 9).
							Gap(5).
							Radius(99).
							Background(bg).
							Border(1, bd).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Shrink(0).
							Label("识海域 " + label)
						if !active && (pill.Hovered() || pill.Pressed()) {
							pill.Background(p.CardHover)
						}
						pill.Children(func() {
							if showDot {
								theme.StatusDot(c, dotCol, 6)
							}
							ui.Text(c, label).
								FontSize(11.5).
								FontWeight(650).
								TextColor(fg).
								SingleLine()
						})
						if pill.Clicked() {
							m.triggerHaptic()
							m.openNoosphereChat(id)
						}
					}

					renderRealmChip("", "全部", p.Violet, false)
					for _, rm := range realms {
						name := strings.TrimSpace(rm.Name)
						if name == "" {
							name = rm.ID
						}
						renderRealmChip(rm.ID, name, mobRealmDotColor(p, rm), true)
					}
				})

			// Right pinned controls: luminous violet "化身" button + "+ 新对话"
			avatarBtn := ui.Row(c.Key("mob-noosphere-avatar-btn")).
				Height(26).
				Padding(0, 8).
				Gap(4).
				Radius(99).
				Background(p.VioletSoft).
				Border(1, p.Violet.Alpha(0.55)).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label("识海化身")
			if avatarBtn.Hovered() || avatarBtn.Pressed() {
				avatarBtn.Border(1, p.Violet)
			}
			avatarBtn.Children(func() {
				ui.Box(c).
					Size(12, 12).
					Radius(6).
					Background(p.Violet.Alpha(0.20)).
					Border(1.2, p.Violet).
					Center().
					Shrink(0).
					Children(func() {
						ui.Box(c).Size(4.5, 4.5).Radius(2.5).Background(p.Violet)
					})
				ui.Text(c, "化身").FontSize(11.5).FontWeight(680).TextColor(p.Violet).SingleLine()
			})
			if avatarBtn.Clicked() {
				m.openNoosphereAvatar(activeRealm)
			}

			newBtn := ui.Row(c.Key("mob-noosphere-new-btn")).
				Height(26).
				Padding(0, 8).
				Gap(3).
				Radius(99).
				Background(p.CardBg).
				Border(1, p.BorderStrong).
				AlignItems(ui.Center).
				Cursor(ui.CursorPointer).
				Shrink(0).
				Label("新建识海对话")
			if newBtn.Hovered() || newBtn.Pressed() {
				newBtn.Background(p.CardHover)
			}
			newBtn.Children(func() {
				mobSVGIcon(c, "plus", 11.5, p.Orange)
				ui.Text(c, "新对话").FontSize(11.5).FontWeight(640).TextColor(p.Ink).SingleLine()
			})
			if newBtn.Clicked() {
				m.triggerHaptic()
				m.openNewNoosphereSessionSheet(activeRealm)
			}
		})
}

// openNewNoosphereSessionSheet opens the dedicated Mobile "新建识海对话" sheet
// so users can choose Target Realm, Agent, and Initial Permission Mode.
func (m *MobileApp) openNewNoosphereSessionSheet(realmID string) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}

	realmID = strings.TrimSpace(realmID)
	var (
		agentsMap map[string]api.Agent
		prefAgent string
	)
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			agentsMap = make(map[string]api.Agent, len(st.Agents))
			for id, ag := range st.Agents {
				agentsMap[id] = ag
			}
			if realmID == "" {
				realmID = firstNonEmpty(st.Noosphere.ActiveRealmID, st.Noosphere.Glance.ActiveRealmID)
			}
			if st.Noosphere.Concierge != nil {
				if raw, ok := st.Noosphere.Concierge.Settings["bound_agent_id"]; ok {
					prefAgent = strings.TrimSpace(mobAnyStr(raw))
				}
				if prefAgent == "" && strings.Contains(st.Noosphere.Concierge.StewardSessionKey, "::") {
					if aid, _, ok := strings.Cut(st.Noosphere.Concierge.StewardSessionKey, "::"); ok {
						prefAgent = strings.TrimSpace(aid)
					}
				}
			}
			if prefAgent == "" {
				if sess, ok := st.Sessions[st.ActiveSessionKey]; ok && isNoosphereSession(sess) {
					prefAgent = sess.AgentID
				}
			}
		})
	}

	m.nooNewRealmID = realmID
	m.nooNewAgentID = pickBestMobileAgentForEnv(agentsMap, prefAgent, "local")
	if m.nooNewAgentID == "" {
		m.nooNewAgentID = pickBestMobileAgentForEnv(agentsMap, prefAgent, "")
	}
	m.nooNewApprovalMode = ""
	m.mu.Lock()
	m.nooNewBusy = false
	m.nooNewErr = ""
	m.newSessRev++
	m.mu.Unlock()

	m.activeSessionSheet = "new-noosphere-session"
	m.Invalidate()
}

func (m *MobileApp) renderNewNoosphereSessionSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(c, p, "noosphere", "新建识海对话")

	realms := m.collectMobileRealms(snap)
	agentsMap := make(map[string]api.Agent, len(snap.Agents))
	for _, ag := range snap.Agents {
		agentsMap[ag.ID] = ag
	}
	agentChoices := mobEligibleAgentsForEnv(agentsMap, "")
	agentValid := false
	for _, ag := range agentChoices {
		if ag.ID == m.nooNewAgentID {
			agentValid = true
			break
		}
	}
	if !agentValid && len(agentChoices) > 0 {
		m.nooNewAgentID = agentChoices[0].ID
		agentValid = true
	}

	m.mu.RLock()
	busy := m.nooNewBusy
	errMsg := m.nooNewErr
	m.mu.RUnlock()

	scrollMaxH := max(float32(220), snap.ViewportH*0.62)
	ui.Scroll(c.Key("mob-noo-new-scroll")).WidthPercent(100).MaxHeight(scrollMaxH).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(12).PaddingBottom(4).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(8, 11).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}

			// 1. Target Realm selector
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, "目标识海域").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				ui.Row(c).WidthPercent(100).Wrap().Gap(7).Children(func() {
					renderChip := func(id, label string, dotCol ui.Color, showDot bool) {
						sel := strings.EqualFold(strings.TrimSpace(m.nooNewRealmID), strings.TrimSpace(id))
						bg := p.CardActive
						bd := p.Border
						fg := p.Ink
						if sel {
							bg = p.VioletSoft
							bd = p.Violet
							fg = p.Violet
						}
						chip := ui.Row(c.Key("mob-noo-new-realm-"+mobNonEmpty(id, "auto"))).
							Height(34).
							Padding(0, 12).
							Gap(6).
							Radius(99).
							Background(bg).
							Border(1, bd).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("选择域 " + label)
						chip.Children(func() {
							if showDot {
								theme.StatusDot(c, dotCol, 7)
							}
							ui.Text(c, label).FontSize(12.5).FontWeight(650).TextColor(fg).SingleLine()
							if sel {
								mobSVGIcon(c, "check", 13, p.Violet)
							}
						})
						if chip.Clicked() && !busy {
							m.triggerHaptic()
							m.nooNewRealmID = id
							m.Invalidate()
						}
					}
					renderChip("", "自动 / 全部", p.Violet, false)
					for _, rm := range realms {
						renderChip(rm.ID, mobNonEmpty(rm.Name, rm.ID), mobRealmDotColor(p, rm), true)
					}
				})
			})

			// 2. Agent selector
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, "识海引擎 / Agent").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				if len(agentChoices) == 0 {
					ui.Box(c).WidthPercent(100).Padding(10, 12).Radius(10).Background(p.WellBg).Children(func() {
						ui.Text(c, "暂无可用 Agent，请先检查连接状态。").FontSize(12).TextColor(p.Muted).Wrap()
					})
				} else {
					ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
						for _, ag := range agentChoices {
							ag := ag
							sel := ag.ID == m.nooNewAgentID
							bg := p.CardActive
							bd := p.Border
							if sel {
								bg = p.SelectedBg
								bd = p.Orange
							}
							row := ui.Row(c.Key("mob-noo-new-agent-"+ag.ID)).
								WidthPercent(100).
								MinHeight(40).
								Padding(7, 10).
								Gap(8).
								AlignItems(ui.Center).
								Radius(11).
								Background(bg).
								Border(1, bd).
								Cursor(ui.CursorPointer).
								Label(mobFormatAgentOptionLabel(ag))
							row.Children(func() {
								if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
									ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Radius(4).Shrink(0)
								} else {
									mobSVGIcon(c, "cpu", 15, p.Orange)
								}
								ui.Text(c, mobFormatAgentOptionLabel(ag)).FontSize(13).FontWeight(620).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								if sel {
									mobSVGIcon(c, "check", 15, p.Orange)
								}
							})
							if row.Clicked() && !busy {
								m.triggerHaptic()
								m.nooNewAgentID = ag.ID
								m.Invalidate()
							}
						}
					})
				}
			})

			// 3. Initial permission mode
			ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, "初始会话权限").FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				apChoices := []struct {
					key   string
					label string
					col   ui.Color
				}{
					{"", "默认", p.Muted},
					{"manual", "请求批准", p.Blue},
					{"auto", "帮我批准", p.Emerald},
					{"full_access", "完全访问", p.Orange},
				}
				ui.Row(c).WidthPercent(100).Padding(3).Gap(4).Radius(11).Background(p.WellBg).Children(func() {
					for _, opt := range apChoices {
						opt := opt
						sel := m.nooNewApprovalMode == opt.key
						seg := ui.Row(c.Key("mob-noo-new-ap-"+mobNonEmpty(opt.key, "default"))).
							Grow(1).
							Height(34).
							Radius(8).
							Justify(ui.Center).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("识海初始权限 " + opt.label)
						if sel {
							seg.Background(p.CardBg).Border(1.5, opt.col)
						}
						seg.Children(func() {
							fg := p.Muted
							if sel {
								fg = p.Ink
								if opt.key == "full_access" {
									fg = p.Orange
								}
							}
							ui.Text(c, opt.label).FontSize(11.5).FontWeight(650).TextColor(fg).SingleLine()
						})
						if seg.Clicked() && !busy {
							m.triggerHaptic()
							m.nooNewApprovalMode = opt.key
							m.Invalidate()
						}
					}
				})
			})
		})
	})

	// Pinned footer: [取消] [开启识海新对话]
	canSubmit := !busy && agentValid && strings.TrimSpace(m.nooNewAgentID) != ""
	ui.Row(c).WidthPercent(100).Gap(8).PaddingTop(4).Children(func() {
		cancelBtn := ui.Row(c.Key("mob-noo-new-cancel")).
			Width(96).
			Height(42).
			Radius(11).
			Background(p.WellBg).
			Border(1, p.BorderStrong).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label("取消")
		cancelBtn.Children(func() {
			ui.Text(c, "取消").FontSize(14).FontWeight(650).TextColor(p.Ink).SingleLine()
		})
		if cancelBtn.Clicked() && !busy {
			m.activeSessionSheet = ""
			m.Invalidate()
		}

		subBg := p.SubmitDisabled
		subFg := p.Subtle
		if canSubmit {
			subBg = p.Violet
			subFg = ui.Hex("#FFFFFF")
		}
		confirmBtn := ui.Row(c.Key("mob-noo-new-submit")).
			Grow(1).
			Height(42).
			Radius(11).
			Gap(6).
			Background(subBg).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label("开启识海新对话")
		confirmBtn.Children(func() {
			if busy {
				theme.LiveSpinner(c, p, 14)
				ui.Text(c, "创建中…").FontSize(14).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			} else {
				mobSVGIcon(c, "sparkles", 15, subFg)
				ui.Text(c, "开启识海新对话").FontSize(14).FontWeight(700).TextColor(subFg).SingleLine()
			}
		})
		if confirmBtn.Clicked() && canSubmit {
			m.submitNewNoosphereSessionSheet()
		}
	})
}

func (m *MobileApp) submitNewNoosphereSessionSheet() {
	cl := m.Client()
	if cl == nil {
		m.pushToast("离线模式下无法新建识海对话", state.ToastWarning)
		return
	}
	agentID := strings.TrimSpace(m.nooNewAgentID)
	if agentID == "" {
		m.pushToast("请先选择可用 Agent", state.ToastWarning)
		return
	}
	targetRealmID := strings.TrimSpace(m.nooNewRealmID)
	approvalMode := mobNormalizeApprovalMode(m.nooNewApprovalMode)

	var (
		realms       []api.NoosphereRealm
		concierge    *api.ConciergeLiveState
		sessionsList []api.Session
	)
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			realms = append([]api.NoosphereRealm(nil), st.Noosphere.Glance.Realms...)
			if len(realms) == 0 && st.Noosphere.Overview != nil {
				realms = append([]api.NoosphereRealm(nil), st.Noosphere.Overview.Realms...)
			}
			if st.Noosphere.Concierge != nil {
				cp := *st.Noosphere.Concierge
				concierge = &cp
			}
			sessionsList = make([]api.Session, 0, len(st.Sessions))
			for _, s := range st.Sessions {
				sessionsList = append(sessionsList, s)
			}
		})
	}

	realmName := "全部"
	targetWS := ""
	targetConn := ""
	for _, r := range realms {
		if targetRealmID != "" && (strings.EqualFold(r.ID, targetRealmID) || strings.EqualFold(r.Slug, targetRealmID)) {
			realmName = mobNonEmpty(r.Name, r.ID)
			targetWS = strings.TrimSpace(r.ManagedWorkspace)
			targetConn = strings.TrimSpace(r.ManagedConnectionID)
			break
		}
	}
	prevSess := api.ResolveNoosphereChatSession(sessionsList, realms, concierge, targetRealmID)
	if targetWS == "" && prevSess != nil {
		targetWS = strings.TrimSpace(prevSess.Workspace)
	}
	projectName := "识海"
	if targetRealmID != "" && realmName != "全部" {
		projectName = "识海 · " + realmName
	}

	m.mu.Lock()
	if m.nooNewBusy {
		m.mu.Unlock()
		return
	}
	m.nooNewBusy = true
	m.nooNewErr = ""
	m.newSessRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.Invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resolvedWS := targetWS
		if targetRealmID != "" {
			if wsInfo, wsErr := cl.GetNoosphereRealmWorkspace(ctx, targetRealmID, targetConn, resolvedWS); wsErr == nil && strings.TrimSpace(wsInfo.Workspace) != "" {
				resolvedWS = strings.TrimSpace(wsInfo.Workspace)
			}
		}

		req := api.CreateSessionRequest{
			AgentID:          agentID,
			Workspace:        resolvedWS,
			ProjectName:      projectName,
			NoosphereRealmID: targetRealmID,
		}
		if req.NoosphereRealmID == "" {
			req.NoosphereRealmID = "auto"
		}
		if prevSess != nil && prevSess.AgentID != "" && prevSess.ID != "" {
			req.MigrateSchedulesFromAgentID = prevSess.AgentID
			req.MigrateSchedulesFromSessionID = prevSess.ID
		}

		created, err := cl.CreateSession(ctx, req)
		if err != nil {
			m.mu.Lock()
			m.nooNewBusy = false
			m.nooNewErr = err.Error()
			m.newSessRev++
			m.mu.Unlock()
			m.pushToast("新建识海对话失败："+err.Error(), state.ToastError)
			m.Invalidate()
			return
		}

		if approvalMode != "" {
			if aErr := cl.SetSessionApprovalMode(ctx, created.ID, created.AgentID, approvalMode); aErr == nil {
				created.SelectedApprovalMode = approvalMode
			}
		}

		createdKey := created.Key()
		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Sessions[createdKey] = created
				st.Noosphere.ChatHomeActive = true
				st.Noosphere.ActiveRealmID = targetRealmID
			})
		}

		patch := map[string]any{
			"steward_session_key":   createdKey,
			"steward_session_title": mobNonEmpty(created.Title, projectName),
			"bound_agent_id":        created.AgentID,
		}
		if targetRealmID != "" {
			patch["active_realm_id"] = targetRealmID
			patch["realm_session_realm_id"] = targetRealmID
		}
		if updatedCS, uErr := cl.UpdateConciergeSettings(ctx, patch); uErr == nil && m.store != nil {
			m.store.Update(func(st *state.State) {
				cp := updatedCS
				st.Noosphere.Concierge = &cp
				st.Noosphere.ConciergeBound = updatedCS.BoundMode
			})
		}

		m.mu.Lock()
		m.nooNewBusy = false
		m.nooNewErr = ""
		m.newSessRev++
		m.mu.Unlock()

		m.scheduleSelectSession(created.AgentID, created.ID)
		m.pushToast("已开启「"+projectName+"」新对话", state.ToastSuccess)
		m.Invalidate()
	}()
}
