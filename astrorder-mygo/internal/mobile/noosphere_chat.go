package mobile

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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

func mobRealmDotColor(p theme.Palette, realm api.NoosphereRealm) style.Color {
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
func (m *MobileApp) renderMobileNoosphereChatBar(p theme.Palette, snap *mobileSnap) {
	realms := m.collectMobileRealms(snap)
	activeRealm := m.mobActiveNoosphereRealmID(snap)

	barBg := p.CardActive
	if p.Dark {
		barBg = style.Hex("#181A20")
	}

	ui.Row().Key("mob-noosphere-chat-bar").
		Style(style.Width(style.Percent(100)), style.Height(46), style.Padding(0, 8, 0, 10), style.Gap(6), style.Align(style.Center), style.Background(barBg), style.BorderColor(p.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Horizontally scrollable Realm pills ("全部" + every Noosphere realm)
			ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinWidth(0), style.Height(44), style.Gap(6), style.Align(style.Center)).Key("mob-noosphere-chat-realms").
				Scrollbars(false).
				Children(func() {
					renderRealmChip := func(id, label string, dotCol style.Color, showDot bool) {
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
						pillAttrs := []style.Attr{
							style.Height(36),
							style.Padding(0, 11),
							style.Gap(5),
							style.Radius(99),
							style.Background(bg),
							style.BorderWidth(1),
							style.BorderColor(bd),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						}
						if !active {
							pillAttrs = append(pillAttrs,
								style.Hover(style.Background(p.CardHover)),
								style.Pressed(style.Background(p.CardHover)),
							)
						}
						pill := ui.Row().Key("mob-nchat-realm-" + mobNonEmpty(id, "all")).
							Style(pillAttrs...).
							Label("识海域 " + label)
						pill.Children(func() {
							if showDot {
								theme.StatusDot(dotCol, 6)
							}
							ui.Text(label).
								Style(style.FontSize(12), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
						})
						pill.OnClick(func() {
							m.triggerHaptic()
							m.openNoosphereChat(id)
						})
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

			// Right pinned controls: luminous violet "化身" button (plugin-gated, P0-8) + "+ 新对话"
			if m.store == nil || m.store.IsPluginEnabled("workspace-noosphere-avatar") {
				avatarBtn := ui.Row().Key("mob-noosphere-avatar-btn").
					Style(
						style.Height(36),
						style.Padding(0, 10),
						style.Gap(4),
						style.Radius(99),
						style.Background(p.VioletSoft),
						style.BorderWidth(1),
						style.BorderColor(p.Violet.Alpha(0.55)),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
						style.Hover(style.BorderWidth(1), style.BorderColor(p.Violet)),
						style.Pressed(style.BorderWidth(1), style.BorderColor(p.Violet)),
					).
					Label("识海化身")
				avatarBtn.Children(func() {
					ui.Box().
						Style(style.Width(12), style.Height(12), style.Radius(6), style.Background(p.Violet.Alpha(0.20)), style.BorderWidth(1.2), style.BorderColor(p.Violet), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							ui.Box().Style(style.Width(4.5), style.Height(4.5), style.Radius(2.5), style.Background(p.Violet))
						})
					ui.Text("化身").Style(style.FontSize(12), style.FontWeight(680), style.TextColor(p.Violet), style.SingleLine(true))
				})
				avatarBtn.OnClick(func() {
					m.openNoosphereAvatar(activeRealm)
				})
			}

			newBtn := ui.Row().Key("mob-noosphere-new-btn").
				Style(
					style.Height(36),
					style.Padding(0, 10),
					style.Gap(4),
					style.Radius(99),
					style.Background(p.CardBg),
					style.BorderWidth(1),
					style.BorderColor(p.BorderStrong),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
					style.NoShrink(true),
					style.Hover(style.Background(p.CardHover)),
					style.Pressed(style.Background(p.CardHover)),
				).
				Label("新建识海对话")
			newBtn.Children(func() {
				mobSVGIcon("plus", 12, p.Orange)
				ui.Text("新对话").Style(style.FontSize(12), style.FontWeight(640), style.TextColor(p.Ink), style.SingleLine(true))
			})
			newBtn.OnClick(func() {
				m.triggerHaptic()
				m.openNewNoosphereSessionSheet(activeRealm)
			})
		})
}

// openNewNoosphereSessionSheet opens the dedicated Mobile "新建识海对话" sheet
// so users can choose Target Realm, Agent, and Initial Permission Mode.
func (m *MobileApp) openNewNoosphereSessionSheet(realmID string) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
	})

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
	m.sheetRev.Notify()
	m.Invalidate()
}

func (m *MobileApp) renderNewNoosphereSessionSheetBody(p theme.Palette, snap *mobileSnap) {
	m.renderDetailSheetHeader(p, "noosphere", "新建识海对话")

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

	scrollMaxH := mobSheetScrollMaxHeight(snap, 180)
	ui.ScrollView().Key("mob-noo-new-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(scrollMaxH)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12), style.Padding(0, 0, 4, 0)).Children(func() {
			if errMsg != "" {
				ui.Box().Style(style.Width(style.Percent(100)), style.Padding(8, 11), style.Radius(10), style.Background(p.RedSoft), style.BorderWidth(1), style.BorderColor(p.Red)).Children(func() {
					ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(p.Red))
				})
			}

			// 1. Target Realm selector
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("目标识海域").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(7)).Children(func() {
					renderChip := func(id, label string, dotCol style.Color, showDot bool) {
						sel := strings.EqualFold(strings.TrimSpace(m.nooNewRealmID), strings.TrimSpace(id))
						bg := p.CardActive
						bd := p.Border
						fg := p.Ink
						if sel {
							bg = p.VioletSoft
							bd = p.Violet
							fg = p.Violet
						}
						chip := ui.Row().Key("mob-noo-new-realm-"+mobNonEmpty(id, "auto")).
							Style(style.Height(34), style.Padding(0, 12), style.Gap(6), style.Radius(99), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Align(style.Center), style.Cursor(style.CursorPointer)).
							Label("选择域 " + label)
						chip.Children(func() {
							if showDot {
								theme.StatusDot(dotCol, 7)
							}
							ui.Text(label).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
							if sel {
								mobSVGIcon("check", 13, p.Violet)
							}
						})
						chip.OnClick(func() {
							if busy {
								return
							}
							m.triggerHaptic()
							m.nooNewRealmID = id
							m.notifySheet()
						})
					}
					renderChip("", "自动 / 全部", p.Violet, false)
					for _, rm := range realms {
						renderChip(rm.ID, mobNonEmpty(rm.Name, rm.ID), mobRealmDotColor(p, rm), true)
					}
				})
			})

			// 2. Agent selector
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("识海引擎 / Agent").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				if len(agentChoices) == 0 {
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(10), style.Background(p.WellBg)).Children(func() {
						ui.Text("暂无可用 Agent，请先检查连接状态。").Style(style.FontSize(12), style.TextColor(p.Muted))
					})
				} else {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
						for _, ag := range agentChoices {
							ag := ag
							sel := ag.ID == m.nooNewAgentID
							bg := p.CardActive
							bd := p.Border
							if sel {
								bg = p.SelectedBg
								bd = p.Orange
							}
							row := ui.Row().Key("mob-noo-new-agent-"+ag.ID).
								Style(style.Width(style.Percent(100)), style.MinHeight(40), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(11), style.Background(bg), style.BorderWidth(1), style.BorderColor(bd), style.Cursor(style.CursorPointer)).
								Label(mobFormatAgentOptionLabel(ag))
							row.Children(func() {
								if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
									ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
								} else {
									mobSVGIcon("cpu", 15, p.Orange)
								}
								ui.Text(mobFormatAgentOptionLabel(ag)).Style(style.FontSize(13), style.FontWeight(620), style.TextColor(p.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if sel {
									mobSVGIcon("check", 15, p.Orange)
								}
							})
							row.OnClick(func() {
								if busy {
									return
								}
								m.triggerHaptic()
								m.nooNewAgentID = ag.ID
								m.notifySheet()
							})
						}
					})
				}
			})

			// 3. Initial permission mode
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text("初始会话权限").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(p.Muted), style.SingleLine(true))
				apChoices := []struct {
					key   string
					label string
					col   style.Color
				}{
					{"", "默认", p.Muted},
					{"manual", "请求批准", p.Blue},
					{"auto", "帮我批准", p.Emerald},
					{"full_access", "完全访问", p.Orange},
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(4), style.Radius(11), style.Background(p.WellBg)).Children(func() {
					for _, opt := range apChoices {
						opt := opt
						sel := m.nooNewApprovalMode == opt.key
						segAttrs := []style.Attr{
							style.Grow(1),
							style.Height(34),
							style.Radius(8),
							style.Justify(style.Center),
							style.Align(style.Center),
							style.Cursor(style.CursorPointer),
						}
						if sel {
							segAttrs = append(segAttrs, style.Background(p.CardBg), style.BorderWidth(1.5), style.BorderColor(opt.col))
						}
						seg := ui.Row().Key("mob-noo-new-ap-" + mobNonEmpty(opt.key, "default")).
							Style(segAttrs...).
							Label("识海初始权限 " + opt.label)
						seg.Children(func() {
							fg := p.Muted
							if sel {
								fg = p.Ink
								if opt.key == "full_access" {
									fg = p.Orange
								}
							}
							ui.Text(opt.label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
						})
						seg.OnClick(func() {
							if busy {
								return
							}
							m.triggerHaptic()
							m.nooNewApprovalMode = opt.key
							m.notifySheet()
						})
					}
				})
			})
		})
	})

	// Pinned footer: [取消] [开启识海新对话]
	canSubmit := !busy && agentValid && strings.TrimSpace(m.nooNewAgentID) != ""
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
		cancelBtn := ui.Row().Key("mob-noo-new-cancel").
			Style(style.Width(96), style.Height(44), style.Radius(11), style.Background(p.WellBg), style.BorderWidth(1), style.BorderColor(p.BorderStrong), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label("取消")
		cancelBtn.Children(func() {
			ui.Text("取消").Style(style.FontSize(14), style.FontWeight(650), style.TextColor(p.Ink), style.SingleLine(true))
		})
		cancelBtn.OnClick(func() {
			if busy {
				return
			}
			m.activeSessionSheet = ""
			m.notifySheet()
		})

		subBg := p.SubmitDisabled
		subFg := p.Subtle
		if canSubmit {
			subBg = p.Violet
			subFg = style.Hex("#FFFFFF")
		}
		confirmBtn := ui.Row().Key("mob-noo-new-submit").
			Style(style.Grow(1), style.Height(44), style.Radius(11), style.Gap(6), style.Background(subBg), style.Justify(style.Center), style.Align(style.Center), style.Cursor(style.CursorPointer)).
			Label("开启识海新对话")
		confirmBtn.Children(func() {
			if busy {
				theme.LiveSpinner(p, 14)
				ui.Text("创建中…").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
			} else {
				mobSVGIcon("sparkles", 15, subFg)
				ui.Text("开启识海新对话").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(subFg), style.SingleLine(true))
			}
		})
		confirmBtn.OnClick(func() {
			if canSubmit {
				m.submitNewNoosphereSessionSheet()
			}
		})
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

		var warnings []string
		if approvalMode != "" {
			if aErr := cl.SetSessionApprovalMode(ctx, created.ID, created.AgentID, approvalMode); aErr == nil {
				created.SelectedApprovalMode = approvalMode
			} else {
				warnings = append(warnings, "权限模式设置失败："+aErr.Error())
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
		if updatedCS, uErr := cl.UpdateConciergeSettings(ctx, patch); uErr == nil {
			if m.store != nil {
				m.store.Update(func(st *state.State) {
					cp := updatedCS
					st.Noosphere.Concierge = &cp
					st.Noosphere.ConciergeBound = updatedCS.BoundMode
				})
			}
		} else {
			warnings = append(warnings, "识海总管绑定更新失败："+uErr.Error())
		}

		m.mu.Lock()
		m.nooNewBusy = false
		m.nooNewErr = ""
		m.newSessRev++
		m.mu.Unlock()

		m.scheduleSelectSession(created.AgentID, created.ID)
		if len(warnings) > 0 {
			m.pushToast("已开启「"+projectName+"」新对话，但"+strings.Join(warnings, "；"), state.ToastWarning)
		} else {
			m.pushToast("已开启「"+projectName+"」新对话", state.ToastSuccess)
		}
		m.Invalidate()
	}()
}
