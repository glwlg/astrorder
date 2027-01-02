package mobile

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const mobNewSessionCustomProjectKey = "__custom__"

// mobAgentEnvironment matches frontend NewSessionDialog.tsx:21-23.
func mobAgentEnvironment(ag api.Agent) string {
	if cid := strings.TrimSpace(ag.ConnectionID); cid != "" {
		return cid
	}
	return "local"
}

func mobIsBotAgent(ag api.Agent) bool {
	ak := strings.ToLower(strings.TrimSpace(ag.Kind))
	if ak == "bot" || strings.HasPrefix(ak, "bot-") {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ag.ID)), "bot:")
}

func mobIsAgentSelectable(ag api.Agent) bool {
	if mobIsBotAgent(ag) {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(ag.Status))
	return st == "" || st == "ready"
}

func mobAgentKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "antigravity":
		return "Antigravity"
	case "codex":
		return "Codex"
	case "claude", "claude-code", "claude_code":
		return "Claude"
	case "hermes":
		return "Hermes"
	case "grok":
		return "Grok"
	default:
		if strings.TrimSpace(kind) != "" {
			return strings.TrimSpace(kind)
		}
		return "Agent"
	}
}

func mobFormatAgentOptionLabel(ag api.Agent) string {
	kind := mobAgentKindLabel(ag.Kind)
	name := strings.TrimSpace(ag.Name)
	if name == "" {
		name = ag.ID
	}
	env := strings.TrimSpace(ag.ConnectionID)
	if env == "" {
		env = "本机"
	}
	lowerName := strings.ToLower(name)
	lowerKind := strings.ToLower(kind)
	if lowerName == lowerKind || strings.HasPrefix(lowerName, lowerKind+" ") || strings.HasPrefix(lowerName, lowerKind+"·") || strings.HasPrefix(lowerName, lowerKind+"-") {
		if strings.Contains(lowerName, strings.ToLower(env)) {
			return name
		}
		return name + " · " + env
	}
	return kind + " · " + name + " · " + env
}

// collectAllMobileProjectsLocked returns every non-archived, non-noosphere project group
// (both catalog st.Projects and workspace-inferred groups from st.Sessions) in drawer order.
func collectAllMobileProjectsLocked(st *state.State) []mobileProjectGroup {
	sessions := make([]api.Session, 0, len(st.Sessions))
	for _, s := range st.Sessions {
		if s.Archived || state.IsHiddenRailSession(s) || isMobileBotSession(s, st.Agents) {
			continue
		}
		sessions = append(sessions, s)
	}
	groups := buildMobileProjectGroups(st, sessions, st.Agents, "")
	for i := range groups {
		groups[i].Appearance = lookupMobileProjectAppearance(st.ProjectAppearances, &groups[i])
	}
	return groups
}

// mobEligibleAgentsForEnv lists non-bot agents matching envConnID (when specified),
// falling back gracefully to all ready/available agents if the environment has none.
func mobEligibleAgentsForEnv(agentsMap map[string]api.Agent, envConnID string) []api.Agent {
	envConnID = strings.TrimSpace(envConnID)
	allNonBot := make([]api.Agent, 0, len(agentsMap))
	readyAll := make([]api.Agent, 0, len(agentsMap))
	readyEnv := make([]api.Agent, 0, len(agentsMap))
	anyEnv := make([]api.Agent, 0, len(agentsMap))

	for _, ag := range agentsMap {
		if mobIsBotAgent(ag) {
			continue
		}
		allNonBot = append(allNonBot, ag)
		sel := mobIsAgentSelectable(ag)
		if sel {
			readyAll = append(readyAll, ag)
		}
		if envConnID != "" && mobAgentEnvironment(ag) == envConnID {
			anyEnv = append(anyEnv, ag)
			if sel {
				readyEnv = append(readyEnv, ag)
			}
		}
	}

	var out []api.Agent
	switch {
	case envConnID != "" && len(readyEnv) > 0:
		out = readyEnv
	case envConnID != "" && len(anyEnv) > 0:
		out = anyEnv
	case len(readyAll) > 0:
		out = readyAll
	default:
		out = allNonBot
	}

	sort.Slice(out, func(i, j int) bool {
		ei := mobAgentEnvironment(out[i])
		ej := mobAgentEnvironment(out[j])
		if (ei == "local") != (ej == "local") {
			return ei == "local"
		}
		if ei != ej {
			return ei < ej
		}
		li := strings.ToLower(mobFormatAgentOptionLabel(out[i]))
		lj := strings.ToLower(mobFormatAgentOptionLabel(out[j]))
		if li != lj {
			return li < lj
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func pickBestMobileAgentForEnv(agentsMap map[string]api.Agent, preferredID, envConnID string) string {
	choices := mobEligibleAgentsForEnv(agentsMap, envConnID)
	if len(choices) == 0 {
		return ""
	}
	if preferredID != "" {
		for _, ag := range choices {
			if ag.ID == preferredID {
				return ag.ID
			}
		}
	}
	return choices[0].ID
}

func (m *MobileApp) newSessWorkspaceText() string {
	if m.newSessWorkspaceSig != nil {
		return m.newSessWorkspaceSig.Peek()
	}
	return ""
}

func (m *MobileApp) setNewSessWorkspace(v string) {
	if m.newSessWorkspaceSig != nil {
		m.newSessWorkspaceSig.Set(v)
	}
}

func (m *MobileApp) newSessTitleText() string {
	if m.newSessTitleSig != nil {
		return m.newSessTitleSig.Peek()
	}
	return ""
}

func (m *MobileApp) setNewSessTitle(v string) {
	if m.newSessTitleSig != nil {
		m.newSessTitleSig.Set(v)
	}
}

func (m *MobileApp) setNewSessSearch(v string) {
	if m.newSessSearchSig != nil {
		m.newSessSearchSig.Set(v)
	}
}

func (m *MobileApp) readNewSessProjectsAndAgents() ([]mobileProjectGroup, map[string]api.Agent) {
	var (
		projects  []mobileProjectGroup
		agentsMap map[string]api.Agent
	)
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			projects = collectAllMobileProjectsLocked(st)
			agentsMap = make(map[string]api.Agent, len(st.Agents))
			for id, ag := range st.Agents {
				agentsMap[id] = ag
			}
		})
	}
	return projects, agentsMap
}

func (m *MobileApp) resolveNewSessAgents(agentsMap map[string]api.Agent) ([]api.Agent, string, bool) {
	envFilter := ""
	if m.newSessProjectKey != mobNewSessionCustomProjectKey {
		envFilter = m.newSessConnID
	}
	choices := mobEligibleAgentsForEnv(agentsMap, envFilter)
	for _, ag := range choices {
		if ag.ID == m.newSessAgentID {
			return choices, ag.ID, true
		}
	}
	if len(choices) > 0 {
		return choices, choices[0].ID, true
	}
	return choices, m.newSessAgentID, false
}

// openNewSessionSheet opens the native Mobile New Session bottom sheet.
// When target is non-nil (e.g. tapping '+' on a project group in the drawer), that project
// is pre-selected immediately — no need to open an existing session of that project first!
// When target is nil (global '+' or drawer top '+ 新建'), the user can pick ANY project right
// inside the sheet with 1 tap.
func (m *MobileApp) openNewSessionSheet(target *mobileProjectGroup) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.postUI(func() {
		if m.edgeDragOffsetSig != nil {
			m.edgeDragOffsetSig.Set(ui.Point{})
		}
		if m.drawerPanelOffsetSig != nil {
			m.drawerPanelOffsetSig.Set(ui.Point{})
		}
	})

	var (
		projects   []mobileProjectGroup
		agentsMap  map[string]api.Agent
		activeSess api.Session
		hasActive  bool
		chosen     *mobileProjectGroup
	)
	if m.store != nil {
		m.store.Read(func(st *state.State) {
			projects = collectAllMobileProjectsLocked(st)
			agentsMap = make(map[string]api.Agent, len(st.Agents))
			for id, ag := range st.Agents {
				agentsMap[id] = ag
			}
			activeSess, hasActive = st.Sessions[st.ActiveSessionKey]
		})
	}

	if target != nil {
		// Match against freshly collected groups so Sessions/AgentID/Workspace are complete.
		for i := range projects {
			g := &projects[i]
			if g.Key == target.Key ||
				(target.CatalogID != "" && g.CatalogID == target.CatalogID) ||
				(target.ProjectID != "" && target.ProjectID != "__no_project__" && g.ProjectID == target.ProjectID) ||
				(target.Workspace != "" && normalizeWS(g.Workspace) == normalizeWS(target.Workspace)) {
				chosen = g
				break
			}
		}
		if chosen == nil {
			cp := *target
			chosen = &cp
		}
	} else {
		// Match active session's project if one is open; otherwise pick the first available project.
		if hasActive {
			activeWS := normalizeWS(firstNonEmpty(activeSess.WorktreeRootWorkspace, activeSess.Workspace))
			for i := range projects {
				g := &projects[i]
				if (activeSess.ProjectID != "" && activeSess.ProjectID != "__no_project__" && g.ProjectID == activeSess.ProjectID) ||
					(activeWS != "" && normalizeWS(g.effectiveWorkspace()) == activeWS) {
					chosen = g
					break
				}
			}
		}
		if chosen == nil && len(projects) > 0 {
			chosen = &projects[0]
		}
	}

	m.setNewSessTitle("")
	m.newSessApprovalMode = ""
	m.setNewSessSearch("")
	m.newSessWorkspaceEdit = false
	// When opened from global '+' (target == nil), show project picker expanded immediately so user
	// can pick ANY project in 1 tap. When opened from a specific project's '+' button in the drawer,
	// keep it compact on the selected project card (expandable via "切换") so Agent/Title/Submit fit immediately.
	m.newSessProjPickerOpen = target == nil || len(projects) <= 3

	m.mu.Lock()
	m.newSessBusy = false
	m.newSessErr = ""
	m.newSessRev++
	m.mu.Unlock()

	if chosen != nil {
		preferredAgent := chosen.preferredAgentID(agentsMap)
		if target == nil && hasActive && preferredAgent == "" {
			preferredAgent = activeSess.AgentID
		}
		m.applyNewSessionProjectSelection(chosen, agentsMap, preferredAgent)
	} else {
		m.newSessProjectKey = mobNewSessionCustomProjectKey
		m.newSessProjectID = ""
		m.newSessProjectName = ""
		m.setNewSessWorkspace("")
		m.newSessWorkspaceEdit = true
		m.newSessConnID = ""
		prefAgent := ""
		if hasActive {
			prefAgent = activeSess.AgentID
		}
		m.newSessAgentID = pickBestMobileAgentForEnv(agentsMap, prefAgent, "")
	}

	m.activeSessionSheet = "new-session"
	m.notifyDrawer()
	m.notifySheet()
	m.Invalidate()
}

func (m *MobileApp) applyNewSessionProjectSelection(g *mobileProjectGroup, agentsMap map[string]api.Agent, preferredAgent string) {
	if g == nil {
		m.newSessProjectKey = mobNewSessionCustomProjectKey
		m.newSessProjectID = ""
		m.newSessProjectName = ""
		m.newSessConnID = ""
		m.newSessWorkspaceEdit = true
		m.newSessAgentID = pickBestMobileAgentForEnv(agentsMap, m.newSessAgentID, "")
		return
	}
	m.newSessProjectKey = g.Key
	if g.ProjectID != "" && g.ProjectID != "__no_project__" {
		m.newSessProjectID = g.ProjectID
	} else {
		m.newSessProjectID = ""
	}
	m.newSessProjectName = g.Label
	ws := g.effectiveWorkspace()
	m.setNewSessWorkspace(ws)
	m.newSessWorkspaceEdit = ws == ""
	m.newSessConnID = g.effectiveConnectionID(agentsMap)
	if preferredAgent == "" {
		preferredAgent = g.preferredAgentID(agentsMap)
	}
	m.newSessAgentID = pickBestMobileAgentForEnv(agentsMap, preferredAgent, m.newSessConnID)
}

func (m *MobileApp) renderNewSessionSheetBody(p theme.Palette, snap *mobileSnap) {
	c := ui.Current()
	sizeReader := c.Size()
	safeReader := c.SafeArea()

	officeMode := snap != nil && snap.OfficeMode
	titleText := "新建会话"
	submitText := "创建会话"
	if officeMode {
		titleText = "新建对话"
		submitText = "开始对话"
	}
	m.renderDetailSheetHeader(p, "plus", titleText)

	projPickerOpenMemo := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		return m.newSessProjPickerOpen
	})

	hasManyProjectsMemo := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
		}
		projects, _ := m.readNewSessProjectsAndAgents()
		return len(projects) > 5
	})

	wsEditableMemo := ui.NewMemo(func() bool {
		m.sheetRev.Track()
		ws := ""
		if m.newSessWorkspaceSig != nil {
			ws = m.newSessWorkspaceSig.Get()
		}
		return m.newSessWorkspaceEdit || strings.TrimSpace(ws) == ""
	})

	showWsEditBtnMemo := ui.NewMemo(func() bool {
		return !wsEditableMemo.Get()
	})

	ui.ScrollView().Key("mob-new-sess-scroll").
		Style(
			style.Width(style.Percent(100)),
			style.Dynamic(func() style.Attr {
				vh := sizeReader.Get().Height
				sa := safeReader.Get()
				if vh <= 0 && snap != nil {
					vh = snap.ViewportH
				}
				avail := vh - sa.Top - sa.Bottom - 170
				capH := min(max(float32(160), vh*0.64), max(float32(160), avail))
				return style.MaxHeight(capH)
			}),
		).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12), style.Padding(0, 0, 4, 0)).Children(func() {
				// Error banner
				ui.Dynamic(func() {
					m.sheetRev.Track()
					curP := m.currentPalette()
					m.mu.RLock()
					errMsg := m.newSessErr
					m.mu.RUnlock()
					if errMsg == "" {
						return
					}
					ui.Box().Style(style.Width(style.Percent(100)), style.Padding(8, 11), style.Radius(10), style.Background(curP.RedSoft), style.BorderWidth(1), style.BorderColor(curP.Red)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(curP.Red))
					})
				})

				// 1. Target Project Picker (works directly for ANY project without pre-opening a session!)
				projSectionLabel := "目标项目"
				if officeMode {
					projSectionLabel = "工作空间"
				}
				ui.Column().Key("mob-new-sess-projects").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					// Header row: label + count badge + expand/collapse toggle
					ui.Dynamic(func() {
						m.sheetRev.Track()
						if m.store != nil {
							_ = m.store.SessionsSig().Get()
						}
						curP := m.currentPalette()
						projects, _ := m.readNewSessProjectsAndAgents()
						m.mu.RLock()
						busy := m.newSessBusy
						m.mu.RUnlock()

						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							ui.Text(projSectionLabel).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(curP.Muted), style.Grow(1), style.SingleLine(true))
							if len(projects) > 0 {
								mobBadge(fmt.Sprintf("%d 个项目", len(projects)), curP.Muted, curP.WellBg)
							}
							toggleLabel := "切换项目"
							if m.newSessProjPickerOpen {
								toggleLabel = "收起"
							}
							togBtn := ui.Row().Key("mob-new-sess-proj-toggle").
								Style(
									style.Height(32),
									style.Padding(0, 10),
									style.Gap(3),
									style.Radius(99),
									style.Background(curP.WellBg),
									style.BorderWidth(1),
									style.BorderColor(curP.Border),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.Hover(style.Background(curP.CardHover)),
									style.Pressed(style.Background(curP.CardHover)),
								).
								Label(toggleLabel)
							togBtn.Children(func() {
								chev := "chevron-down"
								if m.newSessProjPickerOpen {
									chev = "chevron-up"
								}
								ui.Text(toggleLabel).Style(style.FontSize(11), style.FontWeight(620), style.TextColor(curP.Orange), style.SingleLine(true))
								mobSVGIcon(chev, 11, curP.Orange)
							})
							togBtn.OnClick(func() {
								if busy {
									return
								}
								m.triggerHaptic()
								m.newSessProjPickerOpen = !m.newSessProjPickerOpen
								m.notifySheet()
							})
						})
					})

					// Expanded project picker vs compact summary card
					ui.Show(projPickerOpenMemo, func() {
						// Stable search input (never wrapped in a ui.Dynamic tracking newSessSearchSig!)
						ui.Show(hasManyProjectsMemo, func() {
							ui.Row().
								Style(
									style.Width(style.Percent(100)),
									style.Height(34),
									style.Padding(0, 10),
									style.Gap(6),
									style.Align(style.Center),
									style.Radius(9),
									style.BorderWidth(1),
									style.Dynamic(func() style.Attr {
										curP := m.currentPalette()
										return style.Of(style.Background(curP.WellBg), style.BorderColor(curP.Border))
									}),
								).
								Children(func() {
									if ic := theme.Icon("search"); ic != nil {
										ui.Icon(ic).Style(
											style.FontSize(13.5),
											style.TextColor(func() style.Color { return m.currentPalette().Subtle }),
											style.NoShrink(true),
										)
									}
									if m.newSessSearchSig != nil {
										ui.TextInputBase(m.newSessSearchSig).
											Placeholder("筛选项目名称或路径…").
											Key("mob-new-sess-proj-search").
											Style(
												style.Grow(1),
												style.MinWidth(0),
												style.FontSize(13),
												style.TextColor(func() style.Color { return m.currentPalette().Ink }),
												style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
											).
											FocusRing(false).
											Label("筛选项目")
									}
								})
						})

						// Bounded inner scroll keeps Agent & Create controls visible even with 20+ projects.
						ui.ScrollView().Key("mob-new-sess-proj-list").Style(style.Width(style.Percent(100)), style.MaxHeight(156)).Children(func() {
							ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
								ui.Dynamic(func() {
									m.sheetRev.Track()
									if m.store != nil {
										_ = m.store.SessionsSig().Get()
									}
									curP := m.currentPalette()
									rawQ := ""
									if m.newSessSearchSig != nil {
										rawQ = m.newSessSearchSig.Get()
									}
									q := strings.ToLower(strings.TrimSpace(rawQ))
									projects, agentsMap := m.readNewSessProjectsAndAgents()
									m.mu.RLock()
									busy := m.newSessBusy
									m.mu.RUnlock()

									filtered := make([]mobileProjectGroup, 0, len(projects))
									for _, g := range projects {
										if q == "" ||
											strings.Contains(strings.ToLower(g.Label), q) ||
											strings.Contains(strings.ToLower(g.effectiveWorkspace()), q) {
											filtered = append(filtered, g)
										}
									}

									for i := range filtered {
										g := filtered[i]
										isSel := m.newSessProjectKey == g.Key
										bg := curP.CardActive
										bd := curP.Border
										if isSel {
											bg = curP.SelectedBg
											bd = curP.Orange
										}
										tint := theme.ProjectTintColor(g.Appearance.Color, curP.Dark)
										ws := g.effectiveWorkspace()
										env := g.effectiveConnectionID(agentsMap)

										rowAttrs := []style.Attr{
											style.Width(style.Percent(100)),
											style.MinHeight(42),
											style.Padding(7, 10),
											style.Gap(8),
											style.Align(style.Center),
											style.Radius(11),
											style.Background(bg),
											style.BorderWidth(1),
											style.BorderColor(bd),
											style.Cursor(style.CursorPointer),
										}
										if !busy && !isSel {
											rowAttrs = append(rowAttrs,
												style.Hover(style.Background(curP.CardHover)),
												style.Pressed(style.Background(curP.CardHover)),
											)
										}
										row := ui.Row().Key("mob-new-proj-" + g.Key).
											Style(rowAttrs...).
											Label("选择项目 " + g.Label)
										row.Children(func() {
											renderMobileProjectIcon(curP, g.Appearance, tint, isSel)
											ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
												ui.Row().Style(style.Width(style.Percent(100)), style.Gap(5), style.Align(style.Center)).Children(func() {
													ui.Text(g.Label).Style(style.FontSize(13.5), style.FontWeight(650), style.TextColor(curP.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
													if env != "" && env != "local" {
														mobBadge(env, curP.Blue, curP.BlueSoft)
													}
												})
												if ws != "" {
													ui.Text(ws).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(curP.Muted), style.SingleLine(true), style.Ellipsis("…"))
												}
											})
											if isSel {
												mobSVGIcon("check", 15, curP.Orange)
											}
										})
										gCopy := g
										row.OnClick(func() {
											if busy {
												return
											}
											m.triggerHaptic()
											m.applyNewSessionProjectSelection(&gCopy, agentsMap, "")
											if len(projects) > 4 {
												m.newSessProjPickerOpen = false
											}
											m.notifySheet()
										})
									}

									// Custom / unbound workspace choice
									isCustom := m.newSessProjectKey == mobNewSessionCustomProjectKey
									customBg := curP.CardActive
									customBd := curP.Border
									if isCustom {
										customBg = curP.SelectedBg
										customBd = curP.Orange
									}
									customAttrs := []style.Attr{
										style.Width(style.Percent(100)),
										style.MinHeight(38),
										style.Padding(6, 10),
										style.Gap(8),
										style.Align(style.Center),
										style.Radius(11),
										style.Background(customBg),
										style.BorderWidth(1),
										style.BorderColor(customBd),
										style.Cursor(style.CursorPointer),
									}
									if !busy && !isCustom {
										customAttrs = append(customAttrs,
											style.Hover(style.Background(curP.CardHover)),
											style.Pressed(style.Background(curP.CardHover)),
										)
									}
									customRow := ui.Row().Key("mob-new-proj-custom").
										Style(customAttrs...).
										Label("自定义工作区")
									customRow.Children(func() {
										mobSVGIcon("folder-open", 15, curP.Muted)
										ui.Text("自定义工作区路径").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(curP.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
										if isCustom {
											mobSVGIcon("check", 15, curP.Orange)
										}
									})
									customRow.OnClick(func() {
										if busy {
											return
										}
										m.triggerHaptic()
										m.applyNewSessionProjectSelection(nil, agentsMap, "")
										m.notifySheet()
									})
								})
							})
						})
					}, func() {
						// Compact summary card for currently bound project when list is collapsed
						ui.Dynamic(func() {
							m.sheetRev.Track()
							if m.store != nil {
								_ = m.store.SessionsSig().Get()
							}
							curP := m.currentPalette()
							projects, agentsMap := m.readNewSessProjectsAndAgents()
							m.mu.RLock()
							busy := m.newSessBusy
							m.mu.RUnlock()

							var selectedGroup *mobileProjectGroup
							for i := range projects {
								if projects[i].Key == m.newSessProjectKey {
									selectedGroup = &projects[i]
									break
								}
							}
							selLabel := "自定义工作区路径"
							wsRaw := ""
							if m.newSessWorkspaceSig != nil {
								wsRaw = m.newSessWorkspaceSig.Get()
							}
							selWS := strings.TrimSpace(wsRaw)
							selEnv := strings.TrimSpace(m.newSessConnID)
							var selAp api.ProjectAppearance
							if selectedGroup != nil {
								selLabel = selectedGroup.Label
								selAp = selectedGroup.Appearance
								if selWS == "" {
									selWS = selectedGroup.effectiveWorkspace()
								}
								if selEnv == "" {
									selEnv = selectedGroup.effectiveConnectionID(agentsMap)
								}
							} else if strings.TrimSpace(m.newSessProjectName) != "" {
								selLabel = strings.TrimSpace(m.newSessProjectName)
							}
							tint := theme.ProjectTintColor(selAp.Color, curP.Dark)
							summaryCard := ui.Row().Key("mob-new-proj-summary").
								Style(style.Width(style.Percent(100)), style.MinHeight(44), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(11), style.Background(curP.SelectedBg), style.BorderWidth(1), style.BorderColor(curP.Orange), style.Cursor(style.CursorPointer)).
								Label("当前项目 " + selLabel)
							summaryCard.Children(func() {
								if m.newSessProjectKey == mobNewSessionCustomProjectKey {
									mobSVGIcon("folder-open", 16, curP.Orange)
								} else {
									renderMobileProjectIcon(curP, selAp, tint, true)
								}
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Row().Style(style.Width(style.Percent(100)), style.Gap(5), style.Align(style.Center)).Children(func() {
										ui.Text(selLabel).Style(style.FontSize(13.5), style.FontWeight(680), style.TextColor(curP.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
										if selEnv != "" && selEnv != "local" {
											mobBadge(selEnv, curP.Blue, curP.BlueSoft)
										}
									})
									if selWS != "" {
										ui.Text(selWS).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(curP.Muted), style.SingleLine(true), style.Ellipsis("…"))
									}
								})
								mobSVGIcon("chevron-down", 14, curP.Muted)
							})
							summaryCard.OnClick(func() {
								if busy {
									return
								}
								m.triggerHaptic()
								m.newSessProjPickerOpen = true
								m.notifySheet()
							})
						})
					})
				})

				// 2. Agent Picker (filtered to selected project's environment)
				agentTitle := "选择 Agent"
				if officeMode {
					agentTitle = "AI 助手"
				}
				ui.Column().Key("mob-new-sess-agents").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					ui.Dynamic(func() {
						m.sheetRev.Track()
						if m.store != nil {
							_ = m.store.SessionsSig().Get()
						}
						curP := m.currentPalette()
						_, agentsMap := m.readNewSessProjectsAndAgents()
						agentChoices, selectedAgentID, _ := m.resolveNewSessAgents(agentsMap)
						m.mu.RLock()
						busy := m.newSessBusy
						m.mu.RUnlock()

						ui.Text(agentTitle).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(curP.Muted), style.SingleLine(true))
						if len(agentChoices) == 0 {
							ui.Box().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(10), style.Background(curP.WellBg)).Children(func() {
								ui.Text("该环境暂无可用 Agent，请先在连接管理中接入。").Style(style.FontSize(12), style.TextColor(curP.Muted))
							})
							return
						}
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
							for _, ag := range agentChoices {
								ag := ag
								isSel := ag.ID == selectedAgentID
								bg := curP.CardActive
								bd := curP.Border
								if isSel {
									bg = curP.SelectedBg
									bd = curP.Orange
								}
								rowAttrs := []style.Attr{
									style.Width(style.Percent(100)),
									style.MinHeight(40),
									style.Padding(7, 10),
									style.Gap(8),
									style.Align(style.Center),
									style.Radius(11),
									style.Background(bg),
									style.BorderWidth(1),
									style.BorderColor(bd),
									style.Cursor(style.CursorPointer),
								}
								if !busy && !isSel {
									rowAttrs = append(rowAttrs,
										style.Hover(style.Background(curP.CardHover)),
										style.Pressed(style.Background(curP.CardHover)),
									)
								}
								row := ui.Row().Key("mob-new-agent-" + ag.ID).
									Style(rowAttrs...).
									Label(mobFormatAgentOptionLabel(ag))
								row.Children(func() {
									if bmp := theme.AgentBrandBitmap(ag.Kind, curP.Dark); bmp != nil {
										ui.Image(bmp).Fit(ui.Contain).Style(style.Width(18), style.Height(18), style.Radius(4), style.NoShrink(true))
									} else {
										mobSVGIcon("cpu", 15, curP.Orange)
									}
									ui.Text(mobFormatAgentOptionLabel(ag)).
										Style(style.FontSize(13), style.FontWeight(620), style.TextColor(curP.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									if isSel {
										mobSVGIcon("check", 15, curP.Orange)
									}
								})
								row.OnClick(func() {
									if busy {
										return
									}
									m.triggerHaptic()
									m.newSessAgentID = ag.ID
									m.notifySheet()
								})
							}
						})
					})
				})

				// 3. Optional Initial Session Permission Mode
				ui.Column().Key("mob-new-sess-approval").Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					ui.Dynamic(func() {
						m.sheetRev.Track()
						curP := m.currentPalette()
						m.mu.RLock()
						busy := m.newSessBusy
						m.mu.RUnlock()

						ui.Text("初始会话权限").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(curP.Muted), style.SingleLine(true))
						apChoices := []struct {
							key   string
							label string
							col   style.Color
						}{
							{"", "默认", curP.Muted},
							{"manual", "请求批准", curP.Blue},
							{"auto", "帮我批准", curP.Emerald},
							{"full_access", "完全访问", curP.Orange},
						}
						ui.Row().Style(style.Width(style.Percent(100)), style.Padding(3), style.Gap(4), style.Radius(11), style.Background(curP.WellBg)).Children(func() {
							for _, opt := range apChoices {
								opt := opt
								sel := m.newSessApprovalMode == opt.key
								segAttrs := []style.Attr{
									style.Grow(1),
									style.Height(40),
									style.Radius(8),
									style.Justify(style.Center),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
								}
								if sel {
									segAttrs = append(segAttrs, style.Background(curP.CardBg), style.BorderWidth(1.5), style.BorderColor(opt.col))
								} else if !busy {
									segAttrs = append(segAttrs,
										style.Hover(style.Background(curP.CardHover)),
										style.Pressed(style.Background(curP.CardHover)),
									)
								}
								seg := ui.Row().Key("mob-new-ap-" + mobNonEmpty(opt.key, "default")).
									Style(segAttrs...).
									Label("初始权限 " + opt.label)
								seg.Children(func() {
									fg := curP.Muted
									if sel {
										fg = curP.Ink
										if opt.key == "full_access" {
											fg = curP.Orange
										}
									}
									ui.Text(opt.label).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
								})
								seg.OnClick(func() {
									if busy {
										return
									}
									m.triggerHaptic()
									m.newSessApprovalMode = opt.key
									m.notifySheet()
								})
							}
						})
					})
				})

				// 4. Optional Session Title (stable input so typing never loses focus)
				titleFieldLabel := "会话名称（选填）"
				titlePlaceholder := "留空由 Agent 自动命名"
				if officeMode {
					titleFieldLabel = "对话标题（选填）"
					titlePlaceholder = "留空自动命名"
				}
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
					ui.Text(titleFieldLabel).Style(
						style.FontSize(12),
						style.FontWeight(650),
						style.TextColor(func() style.Color { return m.currentPalette().Muted }),
						style.SingleLine(true),
					)
					ui.Box().
						Style(
							style.Width(style.Percent(100)),
							style.Padding(9, 11),
							style.Radius(10),
							style.BorderWidth(1),
							style.Dynamic(func() style.Attr {
								curP := m.currentPalette()
								return style.Of(style.Background(curP.WellBg), style.BorderColor(curP.BorderStrong))
							}),
						).
						Children(func() {
							if m.newSessTitleSig != nil {
								ui.TextInputBase(m.newSessTitleSig).
									Placeholder(titlePlaceholder).
									Key("mob-new-sess-title").
									Style(
										style.Width(style.Percent(100)),
										style.FontSize(13.5),
										style.LineHeight(1.38),
										style.TextColor(func() style.Color { return m.currentPalette().Ink }),
										style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
									).
									FocusRing(false).
									Label(titleFieldLabel)
							}
						})
				})

				// 5. Workspace Path (read-only chip for bound project with toggle, stable editable input for custom/empty)
				wsLabel := "工作区"
				if officeMode {
					wsLabel = "工作文件夹"
				}
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
					ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
						ui.Text(wsLabel).Style(
							style.FontSize(12),
							style.FontWeight(650),
							style.TextColor(func() style.Color { return m.currentPalette().Muted }),
							style.Grow(1),
							style.SingleLine(true),
						)
						ui.Show(showWsEditBtnMemo, func() {
							ui.Dynamic(func() {
								m.sheetRev.Track()
								curP := m.currentPalette()
								m.mu.RLock()
								busy := m.newSessBusy
								m.mu.RUnlock()

								editBtn := ui.Row().Key("mob-new-sess-ws-edit").
									Style(
										style.Padding(2, 7),
										style.Radius(6),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(curP.WellBg)),
										style.Pressed(style.Background(curP.WellBg)),
									).
									Label("修改工作区路径")
								editBtn.Children(func() {
									ui.Text("修改").Style(style.FontSize(11), style.FontWeight(620), style.TextColor(curP.Orange), style.SingleLine(true))
								})
								editBtn.OnClick(func() {
									if busy {
										return
									}
									m.newSessWorkspaceEdit = true
									m.notifySheet()
								})
							})
						})
					})

					ui.Show(wsEditableMemo, func() {
						ui.Box().
							Style(
								style.Width(style.Percent(100)),
								style.Padding(9, 11),
								style.Radius(10),
								style.BorderWidth(1),
								style.Dynamic(func() style.Attr {
									curP := m.currentPalette()
									return style.Of(style.Background(curP.WellBg), style.BorderColor(curP.BorderStrong))
								}),
							).
							Children(func() {
								if m.newSessWorkspaceSig != nil {
									ui.TextInputBase(m.newSessWorkspaceSig).
										Placeholder("使用所选 Agent 环境的路径").
										Key("mob-new-sess-workspace").
										Style(
											style.Width(style.Percent(100)),
											style.Font("monospace"),
											style.FontSize(12.5),
											style.LineHeight(1.38),
											style.TextColor(func() style.Color { return m.currentPalette().Ink }),
											style.PlaceholderColor(func() style.Color { return m.currentPalette().Subtle }),
										).
										FocusRing(false).
										Label("工作区路径")
								}
							})
					}, func() {
						ui.Row().
							Style(
								style.Width(style.Percent(100)),
								style.Padding(8, 11),
								style.Gap(6),
								style.Radius(10),
								style.BorderWidth(1),
								style.Align(style.Center),
								style.Dynamic(func() style.Attr {
									curP := m.currentPalette()
									return style.Of(style.Background(curP.WellBg), style.BorderColor(curP.Border))
								}),
							).
							Children(func() {
								if ic := theme.Icon("folder"); ic != nil {
									ui.Icon(ic).Style(
										style.FontSize(13.5),
										style.TextColor(func() style.Color { return m.currentPalette().Muted }),
										style.NoShrink(true),
									)
								}
								if m.newSessWorkspaceSig != nil {
									ui.Text(m.newSessWorkspaceSig).
										Style(
											style.Font("monospace"),
											style.FontSize(12),
											style.TextColor(func() style.Color { return m.currentPalette().Ink }),
											style.Grow(1),
											style.MinWidth(0),
											style.SingleLine(true),
											style.Ellipsis("…"),
										)
								}
							})
					})
				})
			})
		})

	// Pinned Footer: [取消] [创建会话]
	ui.Dynamic(func() {
		m.sheetRev.Track()
		if m.store != nil {
			_ = m.store.SessionsSig().Get()
		}
		curP := m.currentPalette()
		_, agentsMap := m.readNewSessProjectsAndAgents()
		_, selectedAgentID, agentValid := m.resolveNewSessAgents(agentsMap)
		m.mu.RLock()
		busy := m.newSessBusy
		m.mu.RUnlock()

		canSubmit := !busy && agentValid && strings.TrimSpace(selectedAgentID) != ""
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
			cancelAttrs := []style.Attr{
				style.Width(96),
				style.Height(44),
				style.Radius(11),
				style.Background(curP.WellBg),
				style.BorderWidth(1),
				style.BorderColor(curP.BorderStrong),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
			}
			if !busy {
				cancelAttrs = append(cancelAttrs,
					style.Hover(style.Background(curP.CardHover)),
					style.Pressed(style.Background(curP.CardHover)),
				)
			}
			cancelBtn := ui.Row().Key("mob-new-sess-cancel").
				Style(cancelAttrs...).
				Label("取消")
			cancelBtn.Children(func() {
				ui.Text("取消").Style(style.FontSize(14), style.FontWeight(650), style.TextColor(curP.Ink), style.SingleLine(true))
			})
			cancelBtn.OnClick(func() {
				if busy {
					return
				}
				m.activeSessionSheet = ""
				m.notifySheet()
			})

			subBg := curP.SubmitDisabled
			subFg := curP.Subtle
			if canSubmit {
				subBg = curP.Orange
				subFg = style.Hex("#FFFFFF")
			}
			confirmAttrs := []style.Attr{
				style.Grow(1),
				style.Height(44),
				style.Radius(11),
				style.Gap(6),
				style.Background(subBg),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
			}
			if canSubmit {
				confirmAttrs = append(confirmAttrs, style.Pressed(style.Background(curP.Orange.Alpha(0.86))))
			}
			confirmBtn := ui.Row().Key("mob-new-sess-submit").
				Style(confirmAttrs...).
				Label(submitText)
			confirmBtn.Children(func() {
				if busy {
					theme.LiveSpinner(curP, 14)
					ui.Text("创建中…").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				} else {
					mobSVGIcon("plus", 15, subFg)
					ui.Text(submitText).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(subFg), style.SingleLine(true))
				}
			})
			confirmBtn.OnClick(func() {
				if canSubmit {
					m.submitNewSessionSheet()
				}
			})
		})
	})
}

func (m *MobileApp) submitNewSessionSheet() {
	cl := m.Client()
	if cl == nil {
		m.pushToast("离线模式下无法新建会话", state.ToastWarning)
		return
	}
	agentID := strings.TrimSpace(m.newSessAgentID)
	if agentID == "" {
		_, agentsMap := m.readNewSessProjectsAndAgents()
		_, resolved, ok := m.resolveNewSessAgents(agentsMap)
		if ok {
			agentID = strings.TrimSpace(resolved)
			m.newSessAgentID = agentID
		}
	}
	if agentID == "" {
		m.pushToast("请先选择可用 Agent", state.ToastWarning)
		return
	}

	req := api.CreateSessionRequest{
		AgentID:   agentID,
		Workspace: strings.TrimSpace(m.newSessWorkspaceText()),
		Title:     strings.TrimSpace(m.newSessTitleText()),
	}
	if m.newSessProjectKey != mobNewSessionCustomProjectKey {
		if pid := strings.TrimSpace(m.newSessProjectID); pid != "" && pid != "__no_project__" {
			req.ProjectID = pid
		}
		req.ProjectName = strings.TrimSpace(m.newSessProjectName)
	}
	approvalMode := mobNormalizeApprovalMode(m.newSessApprovalMode)
	projLabel := req.ProjectName

	m.mu.Lock()
	if m.newSessBusy {
		m.mu.Unlock()
		return
	}
	m.newSessBusy = true
	m.newSessErr = ""
	m.newSessRev++
	m.mu.Unlock()
	m.triggerHaptic()
	m.notifySheet()
	m.Invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.CreateSession(ctx, req)
		if err != nil {
			m.mu.Lock()
			m.newSessBusy = false
			m.newSessErr = err.Error()
			m.newSessRev++
			m.mu.Unlock()
			m.pushToast("新建会话失败："+err.Error(), state.ToastError)
			m.notifySheet()
			m.Invalidate()
			return
		}

		if approvalMode != "" {
			if aErr := cl.SetSessionApprovalMode(ctx, created.ID, created.AgentID, approvalMode); aErr == nil {
				created.SelectedApprovalMode = approvalMode
			} else {
				m.pushToast("会话已创建，但权限模式设置失败："+aErr.Error(), state.ToastWarning)
			}
		}

		if m.store != nil {
			m.store.Update(func(st *state.State) {
				st.Sessions[created.Key()] = created
			})
		}

		m.mu.Lock()
		m.newSessBusy = false
		m.newSessErr = ""
		m.newSessRev++
		m.mu.Unlock()

		m.scheduleSelectSession(created.AgentID, created.ID)
		if projLabel != "" {
			m.pushToast("已在 "+projLabel+" 新建会话", state.ToastSuccess)
		} else {
			m.pushToast("已新建会话", state.ToastSuccess)
		}
		m.notifySheet()
		m.Invalidate()
	}()
}
