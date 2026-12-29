package mobile

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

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

// openNewSessionSheet opens the native Mobile New Session bottom sheet.
// When target is non-nil (e.g. tapping '+' on a project group in the drawer), that project
// is pre-selected immediately — no need to open an existing session of that project first!
// When target is nil (global '+' or drawer top '+ 新建'), the user can pick ANY project right
// inside the sheet with 1 tap.
func (m *MobileApp) openNewSessionSheet(target *mobileProjectGroup) {
	m.closeAllMenusAndSheets()
	m.drawerOpen = false
	m.edgeDragOffset = ui.Point{}

	var (
		projects    []mobileProjectGroup
		agentsMap   map[string]api.Agent
		activeSess  api.Session
		hasActive   bool
		chosen      *mobileProjectGroup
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

	m.newSessTitle = ""
	m.newSessApprovalMode = ""
	m.newSessSearch = ""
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
		m.newSessWorkspace = ""
		m.newSessWorkspaceEdit = true
		m.newSessConnID = ""
		prefAgent := ""
		if hasActive {
			prefAgent = activeSess.AgentID
		}
		m.newSessAgentID = pickBestMobileAgentForEnv(agentsMap, prefAgent, "")
	}

	m.activeSessionSheet = "new-session"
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
	m.newSessWorkspace = g.effectiveWorkspace()
	m.newSessWorkspaceEdit = m.newSessWorkspace == ""
	m.newSessConnID = g.effectiveConnectionID(agentsMap)
	if preferredAgent == "" {
		preferredAgent = g.preferredAgentID(agentsMap)
	}
	m.newSessAgentID = pickBestMobileAgentForEnv(agentsMap, preferredAgent, m.newSessConnID)
}

func (m *MobileApp) renderNewSessionSheetBody(c *ui.Context, p theme.Palette, snap *mobileSnap) {
	titleText := "新建会话"
	submitText := "创建会话"
	if snap.OfficeMode {
		titleText = "新建对话"
		submitText = "开始对话"
	}
	m.renderDetailSheetHeader(c, p, "plus", titleText)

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

	m.mu.RLock()
	busy := m.newSessBusy
	errMsg := m.newSessErr
	m.mu.RUnlock()

	envFilter := ""
	if m.newSessProjectKey != mobNewSessionCustomProjectKey {
		envFilter = m.newSessConnID
	}
	agentChoices := mobEligibleAgentsForEnv(agentsMap, envFilter)
	agentValid := false
	for _, ag := range agentChoices {
		if ag.ID == m.newSessAgentID {
			agentValid = true
			break
		}
	}
	if !agentValid && len(agentChoices) > 0 {
		m.newSessAgentID = agentChoices[0].ID
		agentValid = true
	}

	scrollMaxH := max(float32(220), snap.ViewportH*0.64)
	ui.Scroll(c.Key("mob-new-sess-scroll")).WidthPercent(100).MaxHeight(scrollMaxH).Children(func() {
		ui.Column(c).WidthPercent(100).Gap(12).PaddingBottom(4).Children(func() {
			if errMsg != "" {
				ui.Box(c).WidthPercent(100).Padding(8, 11).Radius(10).Background(p.RedSoft).Border(1, p.Red).Children(func() {
					ui.Text(c, errMsg).FontSize(12).TextColor(p.Red).Wrap()
				})
			}

			// 1. Target Project Picker (works directly for ANY project without pre-opening a session!)
			projSectionLabel := "目标项目"
			if snap.OfficeMode {
				projSectionLabel = "工作空间"
			}
			var selectedGroup *mobileProjectGroup
			for i := range projects {
				if projects[i].Key == m.newSessProjectKey {
					selectedGroup = &projects[i]
					break
				}
			}
			ui.Column(c.Key("mob-new-sess-projects")).WidthPercent(100).Gap(6).Children(func() {
				ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, projSectionLabel).FontSize(12).FontWeight(650).TextColor(p.Muted).Grow(1).SingleLine()
					if len(projects) > 0 {
						mobBadge(c, fmt.Sprintf("%d 个项目", len(projects)), p.Muted, p.WellBg)
					}
					toggleLabel := "切换项目"
					if m.newSessProjPickerOpen {
						toggleLabel = "收起"
					}
					togBtn := ui.Row(c.Key("mob-new-sess-proj-toggle")).
						Height(22).
						Padding(0, 8).
						Gap(3).
						Radius(99).
						Background(p.WellBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Label(toggleLabel)
					if togBtn.Hovered() || togBtn.Pressed() {
						togBtn.Background(p.CardHover)
					}
					togBtn.Children(func() {
						chev := "chevron-down"
						if m.newSessProjPickerOpen {
							chev = "chevron-up"
						}
						ui.Text(c, toggleLabel).FontSize(11).FontWeight(620).TextColor(p.Orange).SingleLine()
						mobSVGIcon(c, chev, 11, p.Orange)
					})
					if togBtn.Clicked() && !busy {
						m.triggerHaptic()
						m.newSessProjPickerOpen = !m.newSessProjPickerOpen
						m.Invalidate()
					}
				})

				// Compact summary card for currently bound project when list is collapsed
				if !m.newSessProjPickerOpen {
					selLabel := "自定义工作区路径"
					selWS := strings.TrimSpace(m.newSessWorkspace)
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
					tint := theme.ProjectTintColor(selAp.Color, p.Dark)
					summaryCard := ui.Row(c.Key("mob-new-proj-summary")).
						WidthPercent(100).
						MinHeight(44).
						Padding(7, 10).
						Gap(8).
						AlignItems(ui.Center).
						Radius(11).
						Background(p.SelectedBg).
						Border(1, p.Orange).
						Cursor(ui.CursorPointer).
						Label("当前项目 " + selLabel)
					summaryCard.Children(func() {
						if m.newSessProjectKey == mobNewSessionCustomProjectKey {
							mobSVGIcon(c, "folder-open", 16, p.Orange)
						} else {
							renderMobileProjectIcon(c, p, selAp, tint, true)
						}
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Row(c).WidthPercent(100).Gap(5).AlignItems(ui.Center).Children(func() {
								ui.Text(c, selLabel).FontSize(13.5).FontWeight(680).TextColor(p.Ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
								if selEnv != "" && selEnv != "local" {
									mobBadge(c, selEnv, p.Blue, p.BlueSoft)
								}
							})
							if selWS != "" {
								ui.Text(c, selWS).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
							}
						})
						mobSVGIcon(c, "chevron-down", 14, p.Muted)
					})
					if summaryCard.Clicked() && !busy {
						m.triggerHaptic()
						m.newSessProjPickerOpen = true
						m.Invalidate()
					}
				} else {
					if len(projects) > 5 {
						ui.Row(c).
							WidthPercent(100).
							Height(34).
							Padding(0, 10).
							Gap(6).
							AlignItems(ui.Center).
							Radius(9).
							Background(p.WellBg).
							Border(1, p.Border).
							Children(func() {
								mobSVGIcon(c, "search", 13.5, p.Subtle)
								ui.TextInputBase(c.Key("mob-new-sess-proj-search"), &m.newSessSearch).
									Grow(1).
									MinWidth(0).
									FontSize(13).
									TextColor(p.Ink).
									Placeholder("筛选项目名称或路径…").
									PlaceholderColor(p.Subtle).
									FocusRing(false).
									Label("筛选项目")
							})
					}

					q := strings.ToLower(strings.TrimSpace(m.newSessSearch))
					filtered := make([]mobileProjectGroup, 0, len(projects))
					for _, g := range projects {
						if q == "" ||
							strings.Contains(strings.ToLower(g.Label), q) ||
							strings.Contains(strings.ToLower(g.effectiveWorkspace()), q) {
							filtered = append(filtered, g)
						}
					}

					// Bounded inner scroll keeps Agent & Create controls visible even with 20+ projects.
					ui.Scroll(c.Key("mob-new-sess-proj-list")).WidthPercent(100).MaxHeight(156).Children(func() {
						ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
							for i := range filtered {
								g := filtered[i]
								isSel := m.newSessProjectKey == g.Key
								bg := p.CardActive
								bd := p.Border
								if isSel {
									bg = p.SelectedBg
									bd = p.Orange
								}
								tint := theme.ProjectTintColor(g.Appearance.Color, p.Dark)
								ws := g.effectiveWorkspace()
								env := g.effectiveConnectionID(agentsMap)

								row := ui.Row(c.Key("mob-new-proj-"+g.Key)).
									WidthPercent(100).
									MinHeight(42).
									Padding(7, 10).
									Gap(8).
									AlignItems(ui.Center).
									Radius(11).
									Background(bg).
									Border(1, bd).
									Cursor(ui.CursorPointer).
									Label("选择项目 " + g.Label)
								if !busy && !isSel && (row.Hovered() || row.Pressed()) {
									row.Background(p.CardHover)
								}
								row.Children(func() {
									renderMobileProjectIcon(c, p, g.Appearance, tint, isSel)
									ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
										ui.Row(c).WidthPercent(100).Gap(5).AlignItems(ui.Center).Children(func() {
											ui.Text(c, g.Label).FontSize(13.5).FontWeight(650).TextColor(p.Ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
											if env != "" && env != "local" {
												mobBadge(c, env, p.Blue, p.BlueSoft)
											}
										})
										if ws != "" {
											ui.Text(c, ws).Font("monospace").FontSize(10.5).TextColor(p.Muted).SingleLine().Ellipsis("…")
										}
									})
									if isSel {
										mobSVGIcon(c, "check", 15, p.Orange)
									}
								})
								if row.Clicked() && !busy {
									m.triggerHaptic()
									gCopy := g
									m.applyNewSessionProjectSelection(&gCopy, agentsMap, "")
									if len(projects) > 4 {
										m.newSessProjPickerOpen = false
									}
									m.Invalidate()
								}
							}

							// Custom / unbound workspace choice
							isCustom := m.newSessProjectKey == mobNewSessionCustomProjectKey
							customBg := p.CardActive
							customBd := p.Border
							if isCustom {
								customBg = p.SelectedBg
								customBd = p.Orange
							}
							customRow := ui.Row(c.Key("mob-new-proj-custom")).
								WidthPercent(100).
								MinHeight(38).
								Padding(6, 10).
								Gap(8).
								AlignItems(ui.Center).
								Radius(11).
								Background(customBg).
								Border(1, customBd).
								Cursor(ui.CursorPointer).
								Label("自定义工作区")
							if !busy && !isCustom && (customRow.Hovered() || customRow.Pressed()) {
								customRow.Background(p.CardHover)
							}
							customRow.Children(func() {
								mobSVGIcon(c, "folder-open", 15, p.Muted)
								ui.Text(c, "自定义工作区路径").FontSize(13).FontWeight(600).TextColor(p.Ink).Grow(1).MinWidth(0).SingleLine()
								if isCustom {
									mobSVGIcon(c, "check", 15, p.Orange)
								}
							})
							if customRow.Clicked() && !busy {
								m.triggerHaptic()
								m.applyNewSessionProjectSelection(nil, agentsMap, "")
								m.Invalidate()
							}
						})
					})
				}
			})

			// 2. Agent Picker (filtered to selected project's environment)
			agentTitle := "选择 Agent"
			if snap.OfficeMode {
				agentTitle = "AI 助手"
			}
			ui.Column(c.Key("mob-new-sess-agents")).WidthPercent(100).Gap(6).Children(func() {
				ui.Text(c, agentTitle).FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				if len(agentChoices) == 0 {
					ui.Box(c).WidthPercent(100).Padding(10, 12).Radius(10).Background(p.WellBg).Children(func() {
						ui.Text(c, "该环境暂无可用 Agent，请先在连接管理中接入。").FontSize(12).TextColor(p.Muted).Wrap()
					})
				} else {
					ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
						for _, ag := range agentChoices {
							ag := ag
							isSel := ag.ID == m.newSessAgentID
							bg := p.CardActive
							bd := p.Border
							if isSel {
								bg = p.SelectedBg
								bd = p.Orange
							}
							row := ui.Row(c.Key("mob-new-agent-"+ag.ID)).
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
							if !busy && !isSel && (row.Hovered() || row.Pressed()) {
								row.Background(p.CardHover)
							}
							row.Children(func() {
								if bmp := theme.AgentBrandBitmap(ag.Kind, p.Dark); bmp != nil {
									ui.Image(c, bmp).Size(18, 18).Fit(ui.Contain).Radius(4).Shrink(0)
								} else {
									mobSVGIcon(c, "cpu", 15, p.Orange)
								}
								ui.Text(c, mobFormatAgentOptionLabel(ag)).
									FontSize(13).
									FontWeight(620).
									TextColor(p.Ink).
									Grow(1).
									MinWidth(0).
									SingleLine().
									Ellipsis("…")
								if isSel {
									mobSVGIcon(c, "check", 15, p.Orange)
								}
							})
							if row.Clicked() && !busy {
								m.triggerHaptic()
								m.newSessAgentID = ag.ID
								m.Invalidate()
							}
						}
					})
				}
			})

			// 3. Optional Initial Session Permission Mode
			ui.Column(c.Key("mob-new-sess-approval")).WidthPercent(100).Gap(6).Children(func() {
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
						sel := m.newSessApprovalMode == opt.key
						seg := ui.Row(c.Key("mob-new-ap-"+mobNonEmpty(opt.key, "default"))).
							Grow(1).
							Height(34).
							Radius(8).
							Justify(ui.Center).
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Label("初始权限 " + opt.label)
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
							m.newSessApprovalMode = opt.key
							m.Invalidate()
						}
					}
				})
			})

			// 4. Optional Session Title
			titleFieldLabel := "会话名称（选填）"
			titlePlaceholder := "留空由 Agent 自动命名"
			if snap.OfficeMode {
				titleFieldLabel = "对话标题（选填）"
				titlePlaceholder = "留空自动命名"
			}
			ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
				ui.Text(c, titleFieldLabel).FontSize(12).FontWeight(650).TextColor(p.Muted).SingleLine()
				ui.Box(c).WidthPercent(100).Padding(9, 11).Radius(10).Background(p.WellBg).Border(1, p.BorderStrong).Children(func() {
					ui.TextInputBase(c.Key("mob-new-sess-title"), &m.newSessTitle).
						WidthPercent(100).
						FontSize(13.5).
						LineHeight(1.38).
						TextColor(p.Ink).
						Placeholder(titlePlaceholder).
						PlaceholderColor(p.Subtle).
						FocusRing(false).
						Label(titleFieldLabel)
				})
			})

			// 5. Workspace Path (read-only chip for bound project with toggle, editable for custom/empty)
			wsLabel := "工作区"
			if snap.OfficeMode {
				wsLabel = "工作文件夹"
			}
			ui.Column(c).WidthPercent(100).Gap(5).Children(func() {
				ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Children(func() {
					ui.Text(c, wsLabel).FontSize(12).FontWeight(650).TextColor(p.Muted).Grow(1).SingleLine()
					if !m.newSessWorkspaceEdit && strings.TrimSpace(m.newSessWorkspace) != "" {
						editBtn := ui.Row(c.Key("mob-new-sess-ws-edit")).
							Padding(2, 7).
							Radius(6).
							Cursor(ui.CursorPointer).
							Label("修改工作区路径")
						if editBtn.Hovered() || editBtn.Pressed() {
							editBtn.Background(p.WellBg)
						}
						editBtn.Children(func() {
							ui.Text(c, "修改").FontSize(11).FontWeight(620).TextColor(p.Orange).SingleLine()
						})
						if editBtn.Clicked() && !busy {
							m.newSessWorkspaceEdit = true
							m.Invalidate()
						}
					}
				})
				if m.newSessWorkspaceEdit || strings.TrimSpace(m.newSessWorkspace) == "" {
					ui.Box(c).WidthPercent(100).Padding(9, 11).Radius(10).Background(p.WellBg).Border(1, p.BorderStrong).Children(func() {
						ui.TextInputBase(c.Key("mob-new-sess-workspace"), &m.newSessWorkspace).
							WidthPercent(100).
							Font("monospace").
							FontSize(12.5).
							LineHeight(1.38).
							TextColor(p.Ink).
							Placeholder("使用所选 Agent 环境的路径").
							PlaceholderColor(p.Subtle).
							FocusRing(false).
							Label("工作区路径")
					})
				} else {
					ui.Row(c).
						WidthPercent(100).
						Padding(8, 11).
						Gap(6).
						Radius(10).
						Background(p.WellBg).
						Border(1, p.Border).
						AlignItems(ui.Center).
						Children(func() {
							mobSVGIcon(c, "folder", 13.5, p.Muted)
							ui.Text(c, m.newSessWorkspace).
								Font("monospace").
								FontSize(12).
								TextColor(p.Ink).
								Grow(1).
								MinWidth(0).
								SingleLine().
								Ellipsis("…")
						})
				}
			})
		})
	})

	// Pinned Footer: [取消] [创建会话]
	canSubmit := !busy && agentValid && strings.TrimSpace(m.newSessAgentID) != ""
	ui.Row(c).WidthPercent(100).Gap(8).PaddingTop(4).Children(func() {
		cancelBtn := ui.Row(c.Key("mob-new-sess-cancel")).
			Width(96).
			Height(42).
			Radius(11).
			Background(p.WellBg).
			Border(1, p.BorderStrong).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label("取消")
		if cancelBtn.Hovered() || cancelBtn.Pressed() {
			cancelBtn.Background(p.CardHover)
		}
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
			subBg = p.Orange
			subFg = ui.Hex("#FFFFFF")
		}
		confirmBtn := ui.Row(c.Key("mob-new-sess-submit")).
			Grow(1).
			Height(42).
			Radius(11).
			Gap(6).
			Background(subBg).
			Justify(ui.Center).
			AlignItems(ui.Center).
			Cursor(ui.CursorPointer).
			Label(submitText)
		if canSubmit && confirmBtn.Pressed() {
			confirmBtn.Background(p.Orange.Alpha(0.86))
		}
		confirmBtn.Children(func() {
			if busy {
				theme.LiveSpinner(c, p, 14)
				ui.Text(c, "创建中…").FontSize(14).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
			} else {
				mobSVGIcon(c, "plus", 15, subFg)
				ui.Text(c, submitText).FontSize(14).FontWeight(700).TextColor(subFg).SingleLine()
			}
		})
		if confirmBtn.Clicked() && canSubmit {
			m.submitNewSessionSheet()
		}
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
		m.pushToast("请先选择可用 Agent", state.ToastWarning)
		return
	}

	req := api.CreateSessionRequest{
		AgentID:   agentID,
		Workspace: strings.TrimSpace(m.newSessWorkspace),
		Title:     strings.TrimSpace(m.newSessTitle),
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
		m.Invalidate()
	}()
}
