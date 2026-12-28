package collab

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

var botIconChoices = []struct {
	ID    string
	Label string
	SVG   string
}{
	{ID: "bot", Label: "通用", SVG: "bot"},
	{ID: "code", Label: "研发", SVG: "file-code"},
	{ID: "doc", Label: "文档", SVG: "file"},
	{ID: "ops", Label: "运维", SVG: "terminal"},
	{ID: "spark", Label: "创意", SVG: "sparkle"},
	{ID: "data", Label: "数据", SVG: "activity"},
	{ID: "design", Label: "设计", SVG: "prism"},
}

type botIconTone struct {
	Bg     ui.Color
	Border ui.Color
	Fg     ui.Color
}

func toneForBotIcon(icon string, pal theme.Palette) botIconTone {
	switch strings.ToLower(strings.TrimSpace(icon)) {
	case "code":
		if pal.Dark {
			return botIconTone{Bg: ui.RGB(30, 38, 62), Border: ui.RGB(62, 82, 138), Fg: ui.RGB(142, 172, 255)}
		}
		return botIconTone{Bg: ui.RGB(238, 242, 255), Border: ui.RGB(199, 210, 254), Fg: ui.RGB(67, 56, 202)}
	case "doc", "book":
		if pal.Dark {
			return botIconTone{Bg: ui.RGB(20, 48, 44), Border: ui.RGB(38, 102, 92), Fg: ui.RGB(94, 212, 192)}
		}
		return botIconTone{Bg: ui.RGB(235, 248, 244), Border: ui.RGB(167, 232, 215), Fg: ui.RGB(15, 118, 110)}
	case "ops", "terminal":
		if pal.Dark {
			return botIconTone{Bg: ui.RGB(36, 40, 48), Border: ui.RGB(72, 80, 96), Fg: ui.RGB(186, 198, 218)}
		}
		return botIconTone{Bg: ui.RGB(238, 241, 245), Border: ui.RGB(203, 213, 225), Fg: ui.RGB(51, 65, 85)}
	case "data":
		if pal.Dark {
			return botIconTone{Bg: ui.RGB(44, 30, 66), Border: ui.RGB(96, 62, 148), Fg: ui.RGB(196, 162, 255)}
		}
		return botIconTone{Bg: ui.RGB(243, 238, 255), Border: ui.RGB(221, 206, 255), Fg: ui.RGB(109, 40, 217)}
	case "design":
		if pal.Dark {
			return botIconTone{Bg: ui.RGB(58, 28, 42), Border: ui.RGB(122, 54, 84), Fg: ui.RGB(248, 152, 188)}
		}
		return botIconTone{Bg: ui.RGB(253, 240, 245), Border: ui.RGB(248, 198, 216), Fg: ui.RGB(190, 24, 93)}
	default:
		return botIconTone{Bg: pal.OrangeSoft, Border: pal.Orange, Fg: pal.Orange}
	}
}

func botSVGName(icon string) string {
	switch strings.ToLower(strings.TrimSpace(icon)) {
	case "code":
		return "file-code"
	case "doc":
		return "file"
	case "ops":
		return "terminal"
	case "spark":
		return "sparkle"
	case "data":
		return "activity"
	case "design":
		return "prism"
	case "video":
		return "image"
	case "briefcase":
		return "layers"
	default:
		return "bot"
	}
}

func formatAgentKindLabel(agentID string, agents map[string]api.Agent) string {
	if ag, ok := agents[agentID]; ok {
		switch strings.ToLower(strings.TrimSpace(ag.Kind)) {
		case "antigravity", "antigravity-ssh":
			return "Antigravity"
		case "codex", "codex-ssh":
			return "Codex"
		case "hermes", "ssh":
			return "Hermes"
		case "grok", "grok-ssh":
			return "Grok"
		case "claude":
			return "Claude"
		}
		if ag.Name != "" {
			return ag.Name
		}
	}
	low := strings.ToLower(strings.TrimSpace(agentID))
	switch {
	case strings.Contains(low, "antigravity") || strings.Contains(low, "agy"):
		return "Antigravity"
	case strings.Contains(low, "codex"):
		return "Codex"
	case strings.Contains(low, "hermes"):
		return "Hermes"
	case strings.Contains(low, "grok"):
		return "Grok"
	case strings.Contains(low, "claude"):
		return "Claude"
	case agentID != "":
		return agentID
	default:
		return "Default Agent"
	}
}

func agentKindKey(agentID string, agents map[string]api.Agent) string {
	if ag, ok := agents[agentID]; ok && ag.Kind != "" {
		return ag.Kind
	}
	return agentID
}

const (
	botRailWidth     float32 = 276
	botWorkspaceMaxW float32 = 1320
)

func botCard(c *ui.Context, pal theme.Palette, key string, fn func()) {
	ui.Column(c).
		Key(key).
		FillWidth().
		Padding(16, 18).
		Gap(12).
		Radius(12).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Children(fn)
}

func friendlyAgentConnectionName(ag api.Agent) string {
	conn := strings.TrimSpace(ag.ConnectionID)
	if conn == "" || strings.EqualFold(conn, "local") {
		if !strings.Contains(strings.ToLower(ag.Kind), "ssh") {
			return "本机"
		}
	}
	if prof := strings.TrimSpace(ag.ProfileName); prof != "" && !strings.HasPrefix(strings.ToLower(prof), "ssh-") {
		return prof
	}
	name := strings.TrimSpace(ag.Name)
	if name != "" {
		if parts := strings.Split(name, "·"); len(parts) >= 2 {
			for _, part := range parts {
				cand := strings.TrimSpace(part)
				if cand == "" {
					continue
				}
				low := strings.ToLower(cand)
				switch low {
				case "antigravity", "codex", "grok", "hermes", "claude", "claude code", "opencode", "agy":
					continue
				}
				if !strings.HasPrefix(low, "ssh-") {
					return cand
				}
			}
		}
		if idx := strings.LastIndex(name, "("); idx >= 0 && strings.HasSuffix(name, ")") {
			if inner := strings.TrimSpace(name[idx+1 : len(name)-1]); inner != "" && !strings.HasPrefix(strings.ToLower(inner), "ssh-") {
				return inner
			}
		}
	}
	return ""
}

func formatBotEnvLabel(connectionID, defaultAgentID string, agents map[string]api.Agent) string {
	conn := strings.TrimSpace(connectionID)
	if ag, ok := agents[defaultAgentID]; ok {
		agConn := strings.TrimSpace(ag.ConnectionID)
		agSrc := strings.TrimSpace(ag.SourceID)
		if conn == "" || strings.EqualFold(agConn, conn) || strings.EqualFold(agSrc, conn) {
			if lbl := friendlyAgentConnectionName(ag); lbl != "" {
				return lbl
			}
		}
	}
	if conn != "" && !strings.EqualFold(conn, "local") && len(agents) > 0 {
		keys := make([]string, 0, len(agents))
		for k := range agents {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ag := agents[k]
			if strings.EqualFold(strings.TrimSpace(ag.ConnectionID), conn) || strings.EqualFold(strings.TrimSpace(ag.SourceID), conn) {
				if lbl := friendlyAgentConnectionName(ag); lbl != "" {
					return lbl
				}
			}
		}
	}
	if conn == "" || strings.EqualFold(conn, "local") {
		return "本机"
	}
	low := strings.ToLower(conn)
	if low == "wsl" {
		return "WSL"
	}
	if strings.HasPrefix(low, "wsl:") {
		if rest := strings.TrimSpace(conn[4:]); rest != "" {
			return rest
		}
		return "WSL"
	}
	if strings.HasPrefix(low, "ssh-") {
		return "SSH"
	}
	if strings.HasPrefix(low, "ssh:") {
		rest := strings.TrimSpace(conn[4:])
		if rest != "" && !strings.HasPrefix(strings.ToLower(rest), "ssh-") {
			return rest
		}
		return "SSH"
	}
	return conn
}

func workspaceBasename(raw string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	clean = strings.TrimRight(clean, "/")
	if clean == "" {
		return ""
	}
	if idx := strings.LastIndex(clean, "/"); idx >= 0 && idx < len(clean)-1 {
		return clean[idx+1:]
	}
	return clean
}

func formatApprovalModeLabel(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto", "full-auto", "full_access", "yolo", "never":
		return "全自动执行"
	case "on-request", "ask", "manual":
		return "高风险前审批"
	case "read-only", "readonly":
		return "只读审查"
	default:
		return "默认策略"
	}
}

func (p *Page) loadBots(force bool) {
	if p.client == nil {
		return
	}
	p.mu.Lock()
	if !force && (p.botsLoaded || p.botsLoading) {
		p.mu.Unlock()
		return
	}
	p.botsLoading = true
	p.botsError = ""
	needSecrets := force || (!p.secretsLoaded && !p.secretsLoading)
	if needSecrets {
		p.secretsLoading = true
	}
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		items, err := p.client.ListBots(ctx)
		var secResp api.SecretsListResponse
		var secErr error
		if needSecrets {
			secResp, secErr = p.client.ListSecrets(ctx)
		}

		var autoSelectID string
		p.mu.Lock()
		p.botsLoading = false
		if err != nil {
			p.botsError = "加载机器人列表失败：" + err.Error()
		} else {
			p.botsLoaded = true
			p.bots = items
			foundSelected := false
			for _, b := range items {
				if b.ID == p.selectedBotID || (b.Slug != "" && b.Slug == p.selectedBotID) {
					p.selectedBotID = b.ID
					foundSelected = true
					break
				}
			}
			if !foundSelected {
				if len(items) > 0 {
					p.selectedBotID = items[0].ID
				} else {
					p.selectedBotID = ""
				}
			}
			autoSelectID = p.selectedBotID
			if autoSelectID != "" {
				p.pendingBotFormID = autoSelectID
			}
		}
		if needSecrets {
			p.secretsLoading = false
			if secErr == nil {
				p.secretsLoaded = true
				p.secrets = secResp.Items
				p.secretProviders = secResp.Providers
			}
		}
		p.mu.Unlock()
		p.invalidate()

		if autoSelectID != "" {
			p.loadBotDetailAsync(autoSelectID, force)
		}
	}()
}

func (p *Page) selectBot(botID string) {
	if botID == "" {
		return
	}
	p.mu.Lock()
	changed := p.selectedBotID != botID
	p.selectedBotID = botID
	p.pendingBotFormID = botID
	if _, ok := p.botDocs[botID]; ok {
		p.pendingDocsBotID = botID
	}
	p.mu.Unlock()
	p.botSelectedSkillSlug = ""
	p.botExpandedDeliverableKey = ""
	p.invalidate()
	if changed {
		p.loadBotDetailAsync(botID, false)
	}
}

func (p *Page) loadBotDetailAsync(botID string, force bool) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	if !force && p.botDocsLoading[botID] {
		p.mu.Unlock()
		return
	}
	p.botDocsLoading[botID] = true
	p.mu.Unlock()

	go func(id string) {
		ctx, cancel := apiCtx()
		defer cancel()

		docs, docsErr := p.client.GetBotDocs(ctx, id)
		shares, sharesErr := p.client.ListBotShares(ctx, id)

		p.mu.Lock()
		delete(p.botDocsLoading, id)
		if docsErr == nil {
			p.botDocs[id] = docs
			if p.selectedBotID == id {
				p.pendingDocsBotID = id
			}
		}
		if sharesErr == nil {
			p.botShares[id] = shares
		}
		p.mu.Unlock()
		p.invalidate()
	}(botID)
}

func mergeBotSkills(bot api.BotSummary, docs api.BotDocsResponse) []api.BotSkillSummary {
	seen := make(map[string]bool)
	out := make([]api.BotSkillSummary, 0, len(bot.Skills)+len(docs.Skills))
	for _, s := range docs.Skills {
		if s.Slug != "" && !seen[s.Slug] {
			seen[s.Slug] = true
			out = append(out, s)
		}
	}
	for _, s := range bot.Skills {
		if s.Slug != "" && !seen[s.Slug] {
			seen[s.Slug] = true
			out = append(out, s)
		}
	}
	return out
}

func (p *Page) renderBotsTab(c *ui.Context, pal theme.Palette) {
	p.mu.RLock()
	bots := append([]api.BotSummary(nil), p.bots...)
	selectedID := p.selectedBotID
	botsErr := p.botsError
	botsLoading := p.botsLoading
	secrets := append([]api.SecretView(nil), p.secrets...)
	busy := p.botActionBusy
	docs, hasDocs := p.botDocs[selectedID]
	docsLoading := p.botDocsLoading[selectedID]
	shares := append([]api.BotShareBrief(nil), p.botShares[selectedID]...)
	lastSessID := p.lastInvokeSession
	lastAgentID := p.lastInvokeAgent
	p.mu.RUnlock()

	var agents map[string]api.Agent
	var allSessions []api.Session
	var storeSelectedBotID string
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			agents = make(map[string]api.Agent, len(st.Agents))
			for k, v := range st.Agents {
				agents[k] = v
			}
			allSessions = make([]api.Session, 0, len(st.Sessions))
			for _, s := range st.Sessions {
				if !s.Archived {
					allSessions = append(allSessions, s)
				}
			}
			storeSelectedBotID = strings.TrimSpace(st.SelectedBotID)
		})
	}

	// Consume sidebar Bot jump target (st.SelectedBotID) when set.
	if storeSelectedBotID != "" {
		targetID := storeSelectedBotID
		for _, b := range bots {
			if b.ID == storeSelectedBotID || (b.Slug != "" && b.Slug == storeSelectedBotID) {
				targetID = b.ID
				break
			}
		}
		if p.store != nil {
			p.store.Update(func(st *state.State) {
				if strings.TrimSpace(st.SelectedBotID) == storeSelectedBotID {
					st.SelectedBotID = ""
				}
			})
		}
		if targetID != selectedID {
			p.selectBot(targetID)
			p.mu.RLock()
			selectedID = p.selectedBotID
			docs, hasDocs = p.botDocs[selectedID]
			docsLoading = p.botDocsLoading[selectedID]
			shares = append([]api.BotShareBrief(nil), p.botShares[selectedID]...)
			p.mu.RUnlock()
		}
	}

	if p.botSubTab == "" {
		p.botSubTab = "dispatch"
	}

	q := strings.ToLower(strings.TrimSpace(p.botSearch))
	filtered := make([]api.BotSummary, 0, len(bots))
	for _, b := range bots {
		if q != "" {
			hay := strings.ToLower(b.Name + " " + b.Slug + " " + b.Description + " " + b.Workspace + " " + b.DefaultAgentID + " " + formatBotEnvLabel(b.ConnectionID, b.DefaultAgentID, agents))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, b)
	}

	var selected *api.BotSummary
	for i := range bots {
		if bots[i].ID == selectedID || (bots[i].Slug != "" && bots[i].Slug == selectedID) {
			selected = &bots[i]
			break
		}
	}
	if selected == nil && len(filtered) > 0 {
		selected = &filtered[0]
		p.selectBot(selected.ID)
	}

	availW, _ := c.Size()
	wideSplit := availW == 0 || availW >= 1080

	ui.Row(c).Key("collab-bots-root").Fill().MinWidth(0).MinHeight(0).Children(func() {
		// === Left Master Rail (276px, 1:1 BotsPage.tsx) ===
		ui.Column(c).
			Key("collab-bots-rail").
			Width(botRailWidth).
			FillHeight().
			Shrink(0).
			Background(pal.SidebarBg).
			BorderWidth(0, 1, 0, 0).
			BorderColor(pal.Border).
			Children(func() {
				// Rail Header
				ui.Column(c).
					FillWidth().
					Padding(14, 14, 12, 14).
					Gap(10).
					BorderWidth(0, 0, 1, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							skeuoIcon(c, "bot", "bot", 20, pal.Orange)
							ui.Text(c, "Bot").FontSize(14.5).FontWeight(700).TextColor(pal.Ink).SingleLine()
							ui.Box(c).Padding(1, 7).Radius(99).Background(pal.WellBg).Shrink(0).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", len(bots))).Font("monospace").FontSize(10.5).FontWeight(700).TextColor(pal.Muted).SingleLine()
							})
							ui.Box(c).Grow(1)
							createBtn := primaryBtn(c, pal, "bots-open-create", "plus", "新建", false)
							createBtn.Label("+ 新建机器人")
							if createBtn.Clicked() {
								p.openCreateBotModal(agents)
							}
						})

						// Search Well
						ui.Row(c).
							FillWidth().
							Height(32).
							Padding(0, 10).
							Gap(6).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Children(func() {
								svgIcon(c, "search", 13.5, pal.Subtle)
								ui.TextInputBase(c.Key("bots-search-input"), &p.botSearch).
									Grow(1).
									MinWidth(0).
									FontSize(12).
									TextColor(pal.Ink).
									Placeholder("搜索 Bot 名称、简介、路径…").
									PlaceholderColor(pal.Subtle).
									Label("搜索机器人")
								if p.botSearch != "" {
									clr := ui.ButtonBase(c).
										Size(18, 18).
										Radius(4).
										Center().
										Cursor(ui.CursorPointer).
										Label("清空机器人搜索")
									clr.Children(func() { svgIcon(c, "x", 11, pal.Muted) })
									if clr.Clicked() {
										p.botSearch = ""
									}
								}
							})
					})

				// Scrollable Bot Cards
				ui.Scroll(c).Key("collab-bots-list-scroll").Grow(1).FillWidth().Children(func() {
					ui.Column(c).FillWidth().Padding(10, 10).Gap(8).Children(func() {
						if botsLoading && len(bots) == 0 {
							ui.Row(c).Padding(18, 12).Gap(8).AlignItems(ui.Center).Children(func() {
								theme.LiveSpinner(c, pal, 14)
								ui.Text(c, "正在加载专才 Bot…").FontSize(12).TextColor(pal.Muted)
							})
							return
						}
						if len(filtered) == 0 {
							ui.Column(c).FillWidth().Padding(24, 12).Gap(8).AlignItems(ui.Center).Children(func() {
								skeuoIcon(c, "bot", "bot", 28, pal.Subtle)
								ui.Text(c, "暂无匹配的专才 Bot").FontSize(12.5).FontWeight(650).TextColor(pal.Muted)
								ui.Text(c, "点击上方「新建」创建独立工作区与人设的专才智能体。").FontSize(11).TextColor(pal.Subtle).Wrap()
							})
							return
						}
						for idx, b := range filtered {
							b := b
							p.renderBotListItem(c, pal, idx+1, b, selected != nil && selected.ID == b.ID, agents)
						}
					})
				})

				// Bottom Incubate Footer (matches BotsPage.tsx)
				ui.Box(c).
					FillWidth().
					Padding(10, 12).
					BorderWidth(1, 0, 0, 0).
					BorderColor(pal.Border).
					Shrink(0).
					Children(func() {
						incBtn := ui.ButtonBase(c).
							Key("bots-incubate-btn").
							FillWidth().
							Height(34).
							Padding(0, 10).
							Gap(6).
							Center().
							Radius(8).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Cursor(ui.CursorPointer).
							Label("从已有会话孵化 Bot")
						if incBtn.Hovered() {
							incBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
						}
						incBtn.Children(func() {
							svgIcon(c, "sparkle", 13, pal.Orange)
							ui.Text(c, "从已有会话孵化 Bot").FontSize(12).FontWeight(600).TextColor(pal.Ink).SingleLine()
						})
						if incBtn.Clicked() {
							p.openCreateBotModal(agents)
							if len(allSessions) > 0 && allSessions[0].Workspace != "" {
								p.botCreateWorkspace = allSessions[0].Workspace
								p.botCreateAgentID = allSessions[0].AgentID
							}
						}
					})
			})

		// === Right Studio Canvas (Centered MaxWidth(1320) rail shared by Header + All 4 Tabs) ===
		ui.Column(c).Key("collab-bots-canvas").Grow(1).FillHeight().MinWidth(0).MinHeight(0).Background(pal.CanvasBg).Children(func() {
			if botsErr != "" {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(12, 24, 0, 24).Shrink(0).Children(func() {
					ui.Box(c).FillWidth().MaxWidth(botWorkspaceMaxW).Children(func() {
						renderErrorBanner(c, pal, botsErr)
					})
				})
			}

			if selected == nil {
				renderEmptyPane(c, pal, "bot", "选择一个专才 Bot", "在左侧选择专才机器人查看快捷派单、人设 AGENTS.md、技能库与 Secret Vault 零明文授权。")
				return
			}

			bot := *selected
			skills := mergeBotSkills(bot, docs)
			activeShares := shares
			if len(activeShares) == 0 && len(bot.ActiveShares) > 0 {
				activeShares = bot.ActiveShares
			}
			matchedSessions := matchSessionsForBot(bot, allSessions)

			// Editorial Top Header + 4-Tab Bar (aligned to centered botWorkspaceMaxW rail)
			p.renderBotStudioHeader(c, pal, bot, skills, activeShares, len(matchedSessions), agents, busy)

			// Centered Scrollable Tab Body across ALL 4 Bot tabs
			ui.Scroll(c).Key("collab-bots-detail-scroll-" + p.botSubTab).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).
					Key("bot-workspace-center").
					FillWidth().
					AlignItems(ui.Center).
					Padding(22, 24, 40, 24).
					Children(func() {
						ui.Column(c).
							Key("bot-workspace-container").
							FillWidth().
							MaxWidth(botWorkspaceMaxW).
							Gap(18).
							Children(func() {
								switch p.botSubTab {
								case "agents":
									p.renderBotAgentsTab(c, pal, bot, docs, hasDocs, docsLoading, busy, wideSplit)
								case "skills":
									p.renderBotSkillsTab(c, pal, bot, skills, wideSplit)
								case "settings":
									p.renderBotSettingsTab(c, pal, bot, secrets, activeShares, agents, busy)
								default:
									p.renderBotDispatchTab(c, pal, bot, docs, skills, secrets, matchedSessions, agents, busy, lastAgentID, lastSessID, wideSplit)
								}
							})
					})
			})
		})
	})
}

func (p *Page) renderBotListItem(c *ui.Context, pal theme.Palette, index int, b api.BotSummary, active bool, agents map[string]api.Agent) {
	tone := toneForBotIcon(b.Icon, pal)
	envLabel := formatBotEnvLabel(b.ConnectionID, b.DefaultAgentID, agents)
	bg := pal.CardBg
	border := pal.Border
	var borderW float32 = 1
	if active {
		bg = pal.SelectedBg
		border = pal.Orange
		borderW = 1.5
	}

	item := ui.ButtonBase(c).
		Key("bot-item-" + b.ID).
		FillWidth().
		Column().
		AlignItems(ui.Start).
		Padding(11, 12).
		Gap(7).
		Radius(10).
		Background(bg).
		Border(borderW, border).
		Cursor(ui.CursorPointer).
		Label(b.Name)
	if !active && item.Hovered() {
		item.Background(pal.CardHover).Border(1, pal.BorderStrong)
	}
	item.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Box(c).
				Size(32, 32).
				Radius(9).
				Background(tone.Bg).
				Border(1, tone.Border).
				Center().
				Shrink(0).
				Children(func() {
					svgIcon(c, botSVGName(b.Icon), 15, tone.Fg)
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
					ui.Text(c, b.Name).FontSize(13).FontWeight(650).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					ui.Text(c, fmt.Sprintf("#%02d", index)).Font("monospace").FontSize(10).TextColor(pal.Subtle).Shrink(0)
				})
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					slugText := "@" + b.Slug
					if b.Slug == "" {
						slugText = b.ID
					}
					ui.Text(c, slugText).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
					if b.OfficeMode {
						ui.Box(c).Padding(0, 5).Radius(4).Background(pal.AmberSoft).Shrink(0).Children(func() {
							ui.Text(c, "办公").FontSize(9.5).FontWeight(650).TextColor(pal.Amber).SingleLine()
						})
					}
				})
			})
		})

		if b.Description != "" {
			ui.Text(c, b.Description).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
		}

		// Footer badges: Status + Env (non-local) + Engine + Skills + Secrets
		ui.Row(c).FillWidth().Padding(6, 0, 0, 0).Gap(5).AlignItems(ui.Center).Wrap().BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
			switch {
			case b.RunningCount > 0:
				statusPill(c, pal, fmt.Sprintf("运行 %d", b.RunningCount), pal.Blue, pal.BlueSoft, true)
			case b.ActiveShareCount > 0 || b.ActiveShare != nil:
				statusPill(c, pal, "分享中", pal.Violet, pal.VioletSoft, true)
			case b.PluginDisabled:
				statusPill(c, pal, "已停用", pal.Amber, pal.AmberSoft, true)
			default:
				statusPill(c, pal, "就绪", pal.Emerald, pal.EmeraldSoft, true)
			}

			if envLabel != "" && envLabel != "本机" {
				ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Shrink(0).Children(func() {
					ui.Text(c, envLabel).FontSize(10).FontWeight(650).TextColor(pal.Ink).SingleLine()
				})
			}

			ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Shrink(0).Children(func() {
				ui.Text(c, formatAgentKindLabel(b.DefaultAgentID, agents)).FontSize(10).FontWeight(600).TextColor(pal.Muted).SingleLine()
			})

			if len(b.Skills) > 0 {
				ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("%d Skills", len(b.Skills))).Font("monospace").FontSize(10).TextColor(pal.Muted).SingleLine()
				})
			}

			if len(b.SecretBindings) > 0 {
				ui.Box(c).Padding(1, 6).Radius(5).Background(pal.EmeraldSoft).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("%d 密钥", len(b.SecretBindings))).FontSize(10).FontWeight(600).TextColor(pal.Emerald).SingleLine()
				})
			}
		})
	})
	if item.Clicked() {
		p.selectBot(b.ID)
	}
}

func (p *Page) renderBotStudioHeader(
	c *ui.Context,
	pal theme.Palette,
	bot api.BotSummary,
	skills []api.BotSkillSummary,
	shares []api.BotShareBrief,
	matchedSessionCount int,
	agents map[string]api.Agent,
	busy string,
) {
	tone := toneForBotIcon(bot.Icon, pal)
	envLabel := formatBotEnvLabel(bot.ConnectionID, bot.DefaultAgentID, agents)
	wsBase := workspaceBasename(bot.Workspace)
	sessionCount := bot.SessionCount
	if sessionCount == 0 && matchedSessionCount > 0 {
		sessionCount = matchedSessionCount
	}

	ui.Column(c).
		Key("bot-studio-header-" + bot.ID).
		FillWidth().
		AlignItems(ui.Center).
		Padding(0, 24).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			ui.Column(c).
				Key("bot-studio-header-inner").
				FillWidth().
				MaxWidth(botWorkspaceMaxW).
				Children(func() {
					// Upper editorial identity strip
					ui.Row(c).FillWidth().Padding(16, 0, 12, 0).Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
						ui.Box(c).
							Size(44, 44).
							Radius(12).
							Background(tone.Bg).
							Border(1, tone.Border).
							Center().
							Shrink(0).
							Children(func() {
								svgIcon(c, botSVGName(bot.Icon), 21, tone.Fg)
							})

						ui.Column(c).Grow(1).MinWidth(240).Gap(5).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, bot.Name).FontSize(18).FontWeight(750).TextColor(pal.Ink).SingleLine()
								if bot.Slug != "" {
									ui.Box(c).Padding(2, 7).Radius(6).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
										ui.Text(c, "@"+bot.Slug).Font("monospace").FontSize(11).FontWeight(600).TextColor(pal.Muted).SingleLine()
									})
								}
								if bot.OfficeMode {
									statusPill(c, pal, "办公模式", pal.Amber, pal.AmberSoft, false)
								}
								if bot.RunningCount > 0 {
									statusPill(c, pal, fmt.Sprintf("运行中 (%d)", bot.RunningCount), pal.Blue, pal.BlueSoft, true)
								} else {
									statusPill(c, pal, "已就绪", pal.Emerald, pal.EmeraldSoft, true)
								}
								if len(shares) > 0 {
									statusPill(c, pal, fmt.Sprintf("外链分享 (%d)", len(shares)), pal.Violet, pal.VioletSoft, true)
								}
							})

							ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Box(c).Padding(1, 7).Radius(5).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
									ui.Text(c, envLabel).FontSize(11).FontWeight(650).TextColor(pal.Ink).SingleLine()
								})
								if wsBase != "" {
									ui.Text(c, "·").FontSize(11.5).TextColor(pal.Subtle).SingleLine()
									ui.Text(c, wsBase).Font("monospace").FontSize(11.5).TextColor(pal.Muted).Tooltip(bot.Workspace).SingleLine().Ellipsis("…")
								}
								ui.Text(c, "·").FontSize(11.5).TextColor(pal.Subtle).SingleLine()
								ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
									agentAvatar(c, agentKindKey(bot.DefaultAgentID, agents), pal.Dark, 14, pal.Muted)
									engLabel := formatAgentKindLabel(bot.DefaultAgentID, agents)
									if len(bot.AgentConfigs) > 1 {
										engLabel = fmt.Sprintf("%s 等 %d 引擎", engLabel, len(bot.AgentConfigs))
									}
									ui.Text(c, engLabel).FontSize(11.5).FontWeight(600).TextColor(pal.Muted).SingleLine()
								})
								ui.Text(c, "·").FontSize(11.5).TextColor(pal.Subtle).SingleLine()
								ui.Text(c, fmt.Sprintf("%d 会话", sessionCount)).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine()
							})
						})

						// Right header actions (aligned to same botWorkspaceMaxW right rail as body)
						ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
							if bot.Slug != "" {
								copyBtn := keycapBtn(c, pal, "bot-copy-mention-"+bot.ID, "copy", "复制 @调用", "复制 @Bot:"+bot.Slug+" 快捷调用语法", false)
								if copyBtn.Clicked() {
									c.WriteClipboard("@Bot:" + bot.Slug)
									p.pushToast("已复制 @Bot:"+bot.Slug, state.ToastSuccess)
								}
							}
							shareLabel := "临时分享"
							if len(shares) > 0 {
								shareLabel = fmt.Sprintf("分享中 (%d)", len(shares))
							}
							shareBtn := keycapBtn(c, pal, "bot-header-share-"+bot.ID, "external-link", shareLabel, "创建或管理 Tailcat 临时分享链接", busy != "")
							if shareBtn.Clicked() {
								if len(shares) > 0 {
									p.botSubTab = "settings"
								} else {
									p.createBotShare(bot.ID)
								}
							}
						})
					})

					// Lower 4-Tab Bar (1:1 BotsPage.tsx, flush-left with centered container rail)
					tabs := []struct {
						ID    string
						Label string
						Badge string
					}{
						{"dispatch", "总览与派单", ""},
						{"agents", "人设 AGENTS.md", ""},
						{"skills", "技能库 Skills", fmt.Sprintf("%d", len(skills))},
						{"settings", "配置与协作", fmt.Sprintf("%d", len(bot.SecretBindings))},
					}
					ui.Row(c).
						Key("bot-subtabs-" + bot.ID).
						FillWidth().
						Gap(8).
						AlignItems(ui.End).
						Children(func() {
							for _, tb := range tabs {
								tb := tb
								active := p.botSubTab == tb.ID
								btn := ui.ButtonBase(c).
									Key("bot-subtab-" + tb.ID).
									Height(36).
									Padding(0, 10).
									Gap(6).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label(tb.Label).
									Checked(active).
									BorderWidth(0, 0, 2, 0).
									Shrink(0)
								if active {
									btn.BorderColor(pal.Orange)
								} else {
									btn.BorderColor(ui.Transparent)
									if btn.Hovered() {
										btn.Background(pal.CardHover).Radius(6, 6, 0, 0)
									}
								}
								btn.Children(func() {
									fg := pal.Muted
									if active {
										fg = pal.Ink
									}
									t := ui.Text(c, tb.Label).FontSize(13).TextColor(fg).SingleLine()
									if active {
										t.FontWeight(700)
									} else {
										t.FontWeight(550)
									}
									if tb.ID == "agents" && (bot.HasAgentsMD || strings.TrimSpace(p.botAgentsDraft) != "") {
										theme.StatusDot(c, pal.Emerald, 6)
									}
									if tb.Badge != "" && tb.Badge != "0" {
										bBg := pal.WellBg
										bFg := pal.Muted
										if active {
											bBg = pal.OrangeSoft
											bFg = pal.Orange
										}
										ui.Box(c).Padding(1, 6).Radius(99).Background(bBg).Shrink(0).Children(func() {
											ui.Text(c, tb.Badge).Font("monospace").FontSize(10).FontWeight(700).TextColor(bFg).SingleLine()
										})
									}
								})
								if btn.Clicked() {
									p.botSubTab = tb.ID
								}
							}
						})
				})
		})
}

func (p *Page) renderBotDispatchTab(
	c *ui.Context,
	pal theme.Palette,
	bot api.BotSummary,
	docs api.BotDocsResponse,
	skills []api.BotSkillSummary,
	allSecrets []api.SecretView,
	matched []api.Session,
	agents map[string]api.Agent,
	busy, lastAgentID, lastSessID string,
	wideSplit bool,
) {
	envLabel := formatBotEnvLabel(bot.ConnectionID, bot.DefaultAgentID, agents)

	renderMainColumn := func() {
		// 1. Quick Preset Chips (when bot has presets)
		if len(bot.Presets) > 0 {
			ui.Column(c).FillWidth().Gap(7).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					svgIcon(c, "sparkle", 12.5, pal.Orange)
					ui.Text(c, "快捷模板").FontSize(11.5).FontWeight(700).TextColor(pal.Muted)
				})
				ui.Row(c).FillWidth().Gap(7).Wrap().Children(func() {
					for _, pr := range bot.Presets {
						pr := pr
						chip := ui.ButtonBase(c).
							Key("bot-preset-chip-" + pr.ID).
							Height(28).
							Padding(0, 11).
							Gap(5).
							AlignItems(ui.Center).
							Radius(99).
							Background(pal.CardBg).
							Border(1, pal.Border).
							Cursor(ui.CursorPointer).
							Label("模板 " + pr.Label)
						if chip.Hovered() {
							chip.Background(pal.OrangeSoft).Border(1, pal.Orange)
						}
						chip.Children(func() {
							svgIcon(c, "bolt", 11.5, pal.Orange)
							ui.Text(c, pr.Label).FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
						})
						if chip.Clicked() {
							p.botInvokePrompt = pr.Prompt
							if pr.Title != "" {
								p.botInvokeTitle = pr.Title
								p.botShowTitleInput = true
							}
						}
					}
				})
			})
		}

		// 2. Spotlight Dispatch Composer Card (1:1 BotsPage.tsx)
		botCard(c, pal, "bot-dispatch-composer-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				skeuoIcon(c, "sparkle", "sparkle", 16, pal.Orange)
				ui.Text(c, "任务派单台").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
				if bot.Description != "" {
					ui.Text(c, "· "+bot.Description).FontSize(12).TextColor(pal.Muted).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				} else {
					ui.Box(c).Grow(1)
				}
				titleToggle := ui.ButtonBase(c).
					Key("bot-toggle-title-field").
					Height(26).
					Padding(0, 9).
					Radius(6).
					Background(pal.WellBg).
					Border(1, pal.Border).
					Center().
					Cursor(ui.CursorPointer).
					Label("自定义任务标题")
				if titleToggle.Hovered() {
					titleToggle.Background(pal.CardHover).Border(1, pal.BorderStrong)
				}
				titleToggle.Children(func() {
					lbl := "+ 任务标题"
					if p.botShowTitleInput {
						lbl = "隐藏标题"
					}
					ui.Text(c, lbl).FontSize(11).FontWeight(600).TextColor(pal.Muted).SingleLine()
				})
				if titleToggle.Clicked() {
					p.botShowTitleInput = !p.botShowTitleInput
				}
			})

			if p.botShowTitleInput {
				braunTextField(c, pal, "bot-invoke-title-input", "", "可选任务标题（例如：PR #42 回归核查）", &p.botInvokeTitle, false)
			}

			ui.Box(c).
				FillWidth().
				Padding(12, 14).
				Radius(10).
				Background(pal.CanvasBg).
				Border(1, pal.BorderStrong).
				Children(func() {
					ui.TextAreaBase(c.Key("bot-invoke-input"), &p.botInvokePrompt).
						FillWidth().
						MinHeight(82).
						MaxHeight(180).
						FontSize(13).
						LineHeight(1.6).
						TextColor(pal.Ink).
						Placeholder("向该专才机器人派发独立任务（例如：巡检本仓库最新 PR、运行测试并汇总交付物）…").
						PlaceholderColor(pal.Subtle).
						Label("派发机器人任务")
				})

			// Composer Footer: Engine Selector + Open After Dispatch + Primary Send
			ui.Row(c).
				FillWidth().
				Padding(10, 0, 0, 0).
				Gap(8).
				AlignItems(ui.Center).
				Wrap().
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Children(func() {
					if len(bot.AgentConfigs) > 1 {
						for _, ac := range bot.AgentConfigs {
							ac := ac
							sel := p.botDispatchAgentID == ac.AgentID || (p.botDispatchAgentID == "" && ac.AgentID == bot.DefaultAgentID)
							ab := ui.ButtonBase(c).
								Key("bot-dispatch-agent-" + ac.AgentID).
								Height(28).
								Padding(0, 10).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Label("切换引擎 " + formatAgentKindLabel(ac.AgentID, agents))
							if sel {
								ab.Background(pal.OrangeSoft).Border(1, pal.Orange)
							} else {
								ab.Background(pal.WellBg).Border(1, pal.Border)
							}
							ab.Children(func() {
								agentAvatar(c, agentKindKey(ac.AgentID, agents), pal.Dark, 14, pal.Muted)
								fg := pal.Muted
								if sel {
									fg = pal.Orange
								}
								ui.Text(c, formatAgentKindLabel(ac.AgentID, agents)).FontSize(11.5).FontWeight(650).TextColor(fg).SingleLine()
							})
							if ab.Clicked() {
								p.botDispatchAgentID = ac.AgentID
							}
						}
					} else {
						ui.Row(c).Height(28).Padding(0, 9).Gap(5).AlignItems(ui.Center).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
							agentAvatar(c, agentKindKey(bot.DefaultAgentID, agents), pal.Dark, 14, pal.Muted)
							ui.Text(c, formatAgentKindLabel(bot.DefaultAgentID, agents)).FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
							if bot.DefaultModel != "" {
								ui.Text(c, "· "+bot.DefaultModel).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
							}
						})
					}

					if braunTogglePill(c, pal, "bot-open-after-dispatch", "派单后跳转", p.botOpenAfterDispatch) {
						p.botOpenAfterDispatch = !p.botOpenAfterDispatch
					}

					ui.Box(c).Grow(1)

					if lastSessID != "" {
						jumpBtn := keycapBtn(c, pal, "bot-jump-last-session", "external-link", "打开派单会话", "跳转到刚派发的机器人会话", false)
						if jumpBtn.Clicked() {
							aid := lastAgentID
							if aid == "" {
								aid = bot.DefaultAgentID
							}
							p.openSession(aid, lastSessID)
						}
					}

					invBtn := primaryBtn(c, pal, "bot-invoke-submit", "send", "派发任务", busy != "" || strings.TrimSpace(p.botInvokePrompt) == "")
					if invBtn.Clicked() {
						p.invokeBot(bot, p.botInvokePrompt)
					}
				})
		})

		// 3. Task Session History & Deliverables (1:1 BotDeliverablesCard.tsx)
		botCard(c, pal, "bot-sessions-card-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				skeuoIcon(c, "history", "chat", 16, pal.Blue)
				ui.Text(c, fmt.Sprintf("任务会话记录 (%d)", len(matched))).FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
				ui.Box(c).Grow(1)
				ui.Text(c, "可展开查看交付产物或直接进入会话").FontSize(11.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
			})

			if len(matched) == 0 {
				ui.Column(c).FillWidth().Padding(24, 16).Gap(6).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).AlignItems(ui.Center).Children(func() {
					svgIcon(c, "chat", 22, pal.Subtle)
					ui.Text(c, "暂无该专才 Bot 的任务会话").FontSize(13).FontWeight(600).TextColor(pal.Muted)
					ui.Text(c, "在上方派单台输入指令或选择快捷模板，立即派生独立会话执行。").FontSize(11.5).TextColor(pal.Subtle)
				})
				return
			}

			ui.Column(c).FillWidth().Gap(8).Children(func() {
				limit := len(matched)
				if limit > 12 {
					limit = 12
				}
				for _, sess := range matched[:limit] {
					sess := sess
					title := strings.TrimSpace(sess.Title)
					if title == "" {
						title = sess.ID
					}
					delivKey := sess.AgentID + "::" + sess.ID
					expanded := p.botExpandedDeliverableKey == delivKey

					ui.Column(c).
						Key("bot-session-card-" + sess.ID).
						FillWidth().
						Radius(10).
						Background(pal.CanvasBg).
						Border(1, pal.Border).
						Clip().
						Children(func() {
							ui.Row(c).FillWidth().Padding(10, 14).Gap(10).AlignItems(ui.Center).Children(func() {
								dotCol := pal.Emerald
								statusText := "完成"
								statusBg := pal.EmeraldSoft
								switch sess.Status {
								case "running":
									dotCol, statusText, statusBg = pal.Blue, "执行中", pal.BlueSoft
								case "waiting_approval":
									dotCol, statusText, statusBg = pal.Amber, "待审批", pal.AmberSoft
								case "error":
									dotCol, statusText, statusBg = pal.Red, "异常", pal.RedSoft
								}
								if sess.Status == "running" {
									theme.LiveSpinner(c, pal, 12)
								} else {
									theme.StatusDot(c, dotCol, 7.5)
								}
								agentAvatar(c, agentKindKey(sess.AgentID, agents), pal.Dark, 18, pal.Muted)

								openRow := ui.ButtonBase(c).
									Key("bot-session-row-" + sess.ID).
									Grow(1).
									MinWidth(0).
									AlignItems(ui.Center).
									Justify(ui.Start).
									Gap(8).
									Cursor(ui.CursorPointer).
									Label("打开会话 " + title)
								openRow.Children(func() {
									ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
										ui.Text(c, title).FontSize(13).FontWeight(650).TextColor(pal.Ink).SingleLine().Ellipsis("…")
										meta := formatAgentKindLabel(sess.AgentID, agents)
										if sess.UpdatedAt != "" {
											meta += " · " + compactTime(sess.UpdatedAt)
										}
										ui.Text(c, meta).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
									})
								})
								if openRow.Clicked() {
									p.openSession(sess.AgentID, sess.ID)
								}

								// Right-aligned status + action cluster
								ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
									statusPill(c, pal, statusText, dotCol, statusBg, false)

									delivBtn := ui.ButtonBase(c).
										Key("bot-session-deliv-" + sess.ID).
										Height(26).
										Padding(0, 9).
										Gap(4).
										AlignItems(ui.Center).
										Radius(6).
										Cursor(ui.CursorPointer).
										Label("查看产物 " + title)
									if expanded {
										delivBtn.Background(pal.OrangeSoft).Border(1, pal.Orange)
									} else {
										delivBtn.Background(pal.CardBg).Border(1, pal.Border)
										if delivBtn.Hovered() {
											delivBtn.Background(pal.CardHover).Border(1, pal.BorderStrong)
										}
									}
									delivBtn.Children(func() {
										fg := pal.Muted
										if expanded {
											fg = pal.Orange
										}
										svgIcon(c, "folder", 11.5, fg)
										ui.Text(c, "产物").FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
									})
									if delivBtn.Clicked() {
										if expanded {
											p.botExpandedDeliverableKey = ""
										} else {
											p.botExpandedDeliverableKey = delivKey
										}
									}

									goBtn := ui.ButtonBase(c).
										Key("bot-session-go-" + sess.ID).
										Height(26).
										Padding(0, 9).
										Radius(6).
										Background(pal.WellBg).
										Border(1, pal.Border).
										Center().
										Cursor(ui.CursorPointer).
										Label("进入对话 " + title)
									if goBtn.Hovered() {
										goBtn.Background(pal.OrangeSoft).Border(1, pal.Orange)
									}
									goBtn.Children(func() {
										ui.Text(c, "打开 →").FontSize(11).FontWeight(650).TextColor(pal.Orange).SingleLine()
									})
									if goBtn.Clicked() {
										p.openSession(sess.AgentID, sess.ID)
									}
								})
							})

							// Expandable BotDeliverablesCard drawer
							if expanded {
								p.renderBotDeliverablesDrawer(c, pal, bot, sess)
							}
						})
				}
			})
		})
	}

	renderInspectorColumn := func() {
		// Card 1: Execution Strategy
		botCard(c, pal, "bot-insp-policy-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(0, 0, 8, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				skeuoIcon(c, "sliders", "sliders", 14, pal.Orange)
				ui.Text(c, "执行策略 · 权限与模型").FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				cfgLink := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("前往配置")
				cfgLink.Children(func() { ui.Text(c, "配置 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if cfgLink.Clicked() {
					p.botSubTab = "settings"
				}
			})
			ui.Column(c).FillWidth().Gap(7).Children(func() {
				p.renderInspectorKV(c, pal, "运行环境", envLabel, "")
				p.renderInspectorKV(c, pal, "默认引擎", formatAgentKindLabel(bot.DefaultAgentID, agents), "")
				model := bot.DefaultModel
				if model == "" {
					model = "跟随全局默认模型"
				}
				p.renderInspectorKV(c, pal, "模型档位", model, "")
				p.renderInspectorKV(c, pal, "审批模式", formatApprovalModeLabel(bot.DefaultApprovalMode), "")
				if bot.Workspace != "" {
					p.renderInspectorKV(c, pal, "工作目录", shortPath(bot.Workspace), bot.Workspace)
				}
			})
		})

		// Card 2: Role Charter (AGENTS.md excerpt)
		botCard(c, pal, "bot-insp-agents-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(0, 0, 8, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				skeuoIcon(c, "brain", "brain", 14, pal.Orange)
				ui.Text(c, "角色宪章 · AGENTS.md").FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				edLink := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("编辑宪章")
				edLink.Children(func() { ui.Text(c, "编辑 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if edLink.Clicked() {
					p.botSubTab = "agents"
				}
			})
			excerpt := strings.TrimSpace(docs.AgentsMD)
			if excerpt == "" {
				excerpt = strings.TrimSpace(bot.AgentsMDExcerpt)
			}
			if excerpt == "" {
				excerpt = "尚未编写 AGENTS.md 角色宪章。点击右上角「编辑 →」补充职责、交付规范与安全边界。"
			} else if len([]rune(excerpt)) > 140 {
				excerpt = string([]rune(excerpt)[:140]) + "…"
			}
			ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
				ui.Text(c, excerpt).FontSize(12).LineHeight(1.55).TextColor(pal.Muted).Wrap()
			})
		})

		// Card 3: Loaded Skills
		botCard(c, pal, "bot-insp-skills-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(0, 0, 8, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				skeuoIcon(c, "sparkle", "sparkle", 14, pal.Blue)
				ui.Text(c, fmt.Sprintf("已装载技能库 · SKILLS (%d)", len(skills))).FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				skLink := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("查看技能库")
				skLink.Children(func() { ui.Text(c, "查看 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if skLink.Clicked() {
					p.botSubTab = "skills"
				}
			})
			if len(skills) == 0 {
				ui.Text(c, "工作区 .agents/skills/ 暂未装载自定义技能包。").FontSize(11.5).TextColor(pal.Subtle).Wrap()
			} else {
				ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
					for _, sk := range skills {
						sk := sk
						pill := ui.ButtonBase(c).
							Key("bot-insp-skill-" + sk.Slug).
							Height(26).
							Padding(0, 9).
							Radius(7).
							Background(pal.WellBg).
							Border(1, pal.Border).
							Center().
							Cursor(ui.CursorPointer).
							Label("技能 " + sk.Name)
						if pill.Hovered() {
							pill.Background(pal.CardHover).Border(1, pal.BorderStrong)
						}
						pill.Children(func() {
							lbl := sk.Name
							if lbl == "" {
								lbl = sk.Slug
							}
							ui.Text(c, lbl).FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
						})
						if pill.Clicked() {
							p.botSelectedSkillSlug = sk.Slug
							p.botSubTab = "skills"
						}
					}
				})
			}
		})

		// Card 4: Secret Vault Bindings Summary
		botCard(c, pal, "bot-insp-secrets-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(0, 0, 8, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				svgIcon(c, "approval-auto", 14, pal.Emerald)
				ui.Text(c, fmt.Sprintf("密钥引用 · SECRET VAULT (%d)", len(bot.SecretBindings))).FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				secLink := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("管理密钥")
				secLink.Children(func() { ui.Text(c, "管理 →").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
				if secLink.Clicked() {
					p.botSubTab = "settings"
				}
			})
			if len(bot.SecretBindings) == 0 {
				ui.Text(c, "未绑定 Secret Vault 凭证（默认零明文隔离）。").FontSize(11.5).TextColor(pal.Subtle).Wrap()
			} else {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, b := range bot.SecretBindings {
						ui.Row(c).FillWidth().Padding(7, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
							ui.Text(c, b.Alias).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Orange).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							if b.AllowEnvExec {
								statusPill(c, pal, "L1+L2", pal.Amber, pal.AmberSoft, false)
							} else {
								statusPill(c, pal, "L1 零明文", pal.Emerald, pal.EmeraldSoft, false)
							}
						})
					}
				})
			}
			_ = allSecrets
		})

		// Card 5: Cross-session Quick Invocation (CLI LCD)
		if bot.Slug != "" {
			botCard(c, pal, "bot-insp-cli-"+bot.ID, func() {
				ui.Text(c, "跨会话快捷调用").FontSize(13).FontWeight(700).TextColor(pal.Ink)
				cliCmd := fmt.Sprintf(`aoa bots invoke --bot %s --prompt "执行任务"`, bot.Slug)
				ui.Column(c).FillWidth().Gap(7).Children(func() {
					ui.Row(c).FillWidth().Padding(7, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
						ui.Text(c, "@Bot:"+bot.Slug).Font("monospace").FontSize(11.5).FontWeight(650).TextColor(pal.Ink).Grow(1).SingleLine()
						cp1 := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("复制提及语法")
						cp1.Children(func() { svgIcon(c, "copy", 12.5, pal.Muted) })
						if cp1.Clicked() {
							c.WriteClipboard("@Bot:" + bot.Slug)
							p.pushToast("已复制 @Bot:"+bot.Slug, state.ToastSuccess)
						}
					})
					ui.Row(c).FillWidth().Padding(9, 11).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.LCDBg).Children(func() {
						ui.Text(c, cliCmd).Font("monospace").FontSize(10.5).TextColor(pal.LCDInk).Grow(1).MinWidth(0).Wrap()
						cp2 := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("复制 CLI 命令")
						cp2.Children(func() { svgIcon(c, "copy", 12.5, pal.LCDInk) })
						if cp2.Clicked() {
							c.WriteClipboard(cliCmd)
							p.pushToast("已复制 CLI 调用命令", state.ToastSuccess)
						}
					})
				})
			})
		}
	}

	if wideSplit {
		ui.Row(c).Key("bot-dispatch-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("bot-dispatch-main").Grow(16).Basis(0).MinWidth(0).Gap(16).Children(renderMainColumn)
			ui.Column(c).Key("bot-dispatch-inspector").Grow(9).Basis(0).MinWidth(300).Gap(14).Children(renderInspectorColumn)
		})
	} else {
		ui.Column(c).Key("bot-dispatch-grid").FillWidth().Gap(16).Children(func() {
			renderMainColumn()
			renderInspectorColumn()
		})
	}
}

func (p *Page) renderBotDeliverablesDrawer(c *ui.Context, pal theme.Palette, bot api.BotSummary, sess api.Session) {
	p.mu.RLock()
	otherBots := make([]api.BotSummary, 0, len(p.bots))
	for _, b := range p.bots {
		if b.ID != bot.ID {
			otherBots = append(otherBots, b)
		}
	}
	p.mu.RUnlock()

	ws := sess.Workspace
	if ws == "" {
		ws = bot.Workspace
	}

	ui.Column(c).
		Key("bot-deliverables-" + sess.ID).
		FillWidth().
		Padding(10, 12).
		Gap(8).
		Background(pal.SidebarBg).
		BorderWidth(1, 0, 0, 0).
		BorderColor(pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				svgIcon(c, "folder", 13, pal.Orange)
				ui.Text(c, "会话交付产物 (Deliverables)").FontSize(11.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
				if ws != "" {
					cp := ui.ButtonBase(c).Height(22).Padding(0, 7).Radius(5).Background(pal.CardBg).Border(1, pal.Border).Center().Cursor(ui.CursorPointer).Label("复制产物目录")
					cp.Children(func() { ui.Text(c, "复制路径").FontSize(10.5).TextColor(pal.Muted).SingleLine() })
					if cp.Clicked() {
						c.WriteClipboard(ws)
						p.pushToast("已复制工作区路径："+ws, state.ToastSuccess)
					}
				}
			})

			ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
				ui.Row(c).Padding(4, 9).Gap(5).AlignItems(ui.Center).Radius(6).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
					svgIcon(c, "file", 12, pal.Blue)
					ui.Text(c, shortPath(ws)).Font("monospace").FontSize(11).TextColor(pal.Ink).SingleLine()
				})
				ui.Row(c).Padding(4, 9).Gap(5).AlignItems(ui.Center).Radius(6).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
					svgIcon(c, "file-code", 12, pal.Emerald)
					ui.Text(c, "session:"+sess.ID).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
				})
			})

			if len(otherBots) > 0 {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, "接力给其他 Bot:").FontSize(11).FontWeight(600).TextColor(pal.Muted)
					limit := len(otherBots)
					if limit > 3 {
						limit = 3
					}
					for _, ob := range otherBots[:limit] {
						ob := ob
						relay := ui.ButtonBase(c).
							Key("bot-relay-" + sess.ID + "-" + ob.ID).
							Height(22).
							Padding(0, 8).
							Gap(4).
							AlignItems(ui.Center).
							Radius(99).
							Background(pal.OrangeSoft).
							Border(1, pal.Orange).
							Cursor(ui.CursorPointer).
							Label("接力给 " + ob.Name)
						relay.Children(func() {
							svgIcon(c, "handoff", 11, pal.Orange)
							ui.Text(c, ob.Name).FontSize(10.5).FontWeight(650).TextColor(pal.Orange).SingleLine()
						})
						if relay.Clicked() {
							p.selectBot(ob.ID)
							p.botInvokePrompt = fmt.Sprintf("请承接来自 @%s 会话「%s」的交付产物（工作区：%s），继续下一阶段审查与交付。", bot.Slug, sess.Title, ws)
							p.pushToast("已将上下文填入「"+ob.Name+"」派单台", state.ToastInfo)
						}
					}
				})
			}
		})
}

func (p *Page) renderInspectorKV(c *ui.Context, pal theme.Palette, k, v, tip string) {
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Text(c, k).FontSize(12).TextColor(pal.Subtle).Shrink(0)
		valEl := ui.Text(c, v).FontSize(12).FontWeight(600).TextColor(pal.Ink).TextAlign(ui.End).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		if tip != "" {
			valEl.Tooltip(tip)
		}
	})
}

func (p *Page) renderBotAgentsTab(
	c *ui.Context,
	pal theme.Palette,
	bot api.BotSummary,
	docs api.BotDocsResponse,
	hasDocs, docsLoading bool,
	busy string,
	wideSplit bool,
) {
	checks := []struct {
		Label string
		OK    bool
		Hint  string
		Snip  string
	}{
		{"角色定位", strings.Contains(p.botAgentsDraft, "角色") || strings.Contains(strings.ToLower(p.botAgentsDraft), "role") || strings.Contains(p.botAgentsDraft, "#"), "明确职责与专业领域", "\n\n## 角色定位\n你是专注该工作区的资深专家，负责高质量交付。\n"},
		{"工作流程", strings.Contains(p.botAgentsDraft, "流程") || strings.Contains(p.botAgentsDraft, "步骤") || strings.Contains(strings.ToLower(p.botAgentsDraft), "workflow"), "约定阅读代码与执行顺序", "\n\n## 工作流程\n1. 先读取相关代码与测试\n2. 提出清晰改动方案\n3. 运行验证并汇报结果\n"},
		{"交付标准", strings.Contains(p.botAgentsDraft, "交付") || strings.Contains(p.botAgentsDraft, "标准") || strings.Contains(strings.ToLower(p.botAgentsDraft), "deliver"), "明确产出物格式与验收", "\n\n## 交付标准\n- 所有改动须附带验证命令与结果摘要。\n"},
		{"安全边界", strings.Contains(p.botAgentsDraft, "边界") || strings.Contains(p.botAgentsDraft, "禁止") || strings.Contains(strings.ToLower(p.botAgentsDraft), "boundary"), "禁止越权或破坏性操作", "\n\n## 安全边界\n- 严禁未经确认执行破坏性命令或泄露凭据。\n"},
	}
	okCount := 0
	for _, chk := range checks {
		if chk.OK {
			okCount++
		}
	}

	renderEditorCard := func() {
		botCard(c, pal, "bot-persona-card-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
				skeuoIcon(c, "brain", "brain", 16, pal.Orange)
				ui.Text(c, "人设与提示词 (AGENTS.md)").FontSize(14).FontWeight(700).TextColor(pal.Ink)
				if hasDocs && docs.AgentsMDPath != "" {
					ui.Text(c, shortPath(docs.AgentsMDPath)).Font("monospace").FontSize(11).TextColor(pal.Subtle).SingleLine()
				}
				ui.Box(c).Grow(1)
				if docsLoading {
					theme.LiveSpinner(c, pal, 13)
				}

				ui.Row(c).Padding(2, 2).Gap(2).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					edBtn := ui.ButtonBase(c).Key("bot-persona-edit-mode").Height(24).Padding(0, 9).Radius(5).Center().Cursor(ui.CursorPointer).Label("编辑人设")
					if !p.botAgentsPreview {
						edBtn.Background(pal.CardBg).Border(1, pal.BorderStrong)
					}
					edBtn.Children(func() { ui.Text(c, "编辑").FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine() })
					if edBtn.Clicked() {
						p.botAgentsPreview = false
					}

					pvBtn := ui.ButtonBase(c).Key("bot-persona-preview-mode").Height(24).Padding(0, 9).Radius(5).Center().Cursor(ui.CursorPointer).Label("预览人设")
					if p.botAgentsPreview {
						pvBtn.Background(pal.CardBg).Border(1, pal.BorderStrong)
					}
					pvBtn.Children(func() { ui.Text(c, "预览").FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine() })
					if pvBtn.Clicked() {
						p.botAgentsPreview = true
					}
				})

				saveBtn := primaryBtn(c, pal, "bot-save-agents-md", "check", "保存人设", busy == "save-docs")
				if saveBtn.Clicked() {
					p.saveBotAgentsMD(bot.ID, p.botAgentsDraft)
				}
			})

			if p.botAgentsPreview {
				src := strings.TrimSpace(p.botAgentsDraft)
				if src == "" {
					src = "_暂无 AGENTS.md 人设内容_"
				}
				ui.Box(c).FillWidth().Padding(14, 16).Radius(9).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
					markdown.View(c, src, &p.mdOpts).FillWidth()
				})
			} else {
				braunTextArea(c, pal, "bot-agents-md-editor", "", "# 角色定位\n描述该专才机器人的核心职责、输入规范、交付验收标准与安全操作边界…", &p.botAgentsDraft, 280, 440, true)
			}
		})
	}

	renderAssistantCard := func() {
		botCard(c, pal, "bot-agents-checker-"+bot.ID, func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				skeuoIcon(c, "sparkle", "sparkle", 15, pal.Orange)
				ui.Text(c, "AI 规范检查助手").FontSize(13).FontWeight(700).TextColor(pal.Ink).Grow(1)
				fg, bg := pal.Amber, pal.AmberSoft
				if okCount == len(checks) {
					fg, bg = pal.Emerald, pal.EmeraldSoft
				}
				statusPill(c, pal, fmt.Sprintf("%d / %d", okCount, len(checks)), fg, bg, false)
			})
			ui.Text(c, "清晰的 AGENTS.md 可显著提升专才 Bot 在长会话和群聊接力中的稳定度。").FontSize(11.5).TextColor(pal.Muted).Wrap()

			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for _, chk := range checks {
					chk := chk
					ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Center).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
						if chk.OK {
							svgIcon(c, "check-circle", 14, pal.Emerald)
						} else {
							svgIcon(c, "info", 14, pal.Subtle)
						}
						ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
							ui.Text(c, chk.Label).FontSize(12).FontWeight(650).TextColor(pal.Ink)
							ui.Text(c, chk.Hint).FontSize(10.5).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
						})
						if !chk.OK {
							add := ui.ButtonBase(c).
								Key("bot-chk-add-" + chk.Label).
								Height(22).
								Padding(0, 7).
								Radius(5).
								Background(pal.OrangeSoft).
								Center().
								Cursor(ui.CursorPointer).
								Label("补全 " + chk.Label)
							add.Children(func() { ui.Text(c, "+ 补全").FontSize(10.5).FontWeight(650).TextColor(pal.Orange).SingleLine() })
							if add.Clicked() {
								p.botAgentsDraft = strings.TrimRight(p.botAgentsDraft, "\n") + chk.Snip
								p.botAgentsPreview = false
							}
						}
					})
				}
			})
		})
	}

	if wideSplit {
		ui.Row(c).Key("bot-agents-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("bot-agents-editor-col").Grow(16).Basis(0).MinWidth(0).Children(renderEditorCard)
			ui.Column(c).Key("bot-agents-checker-col").Grow(9).Basis(0).MinWidth(280).Children(renderAssistantCard)
		})
	} else {
		ui.Column(c).Key("bot-agents-grid").FillWidth().Gap(16).Children(func() {
			renderEditorCard()
			renderAssistantCard()
		})
	}
}

func (p *Page) renderBotSkillsTab(c *ui.Context, pal theme.Palette, bot api.BotSummary, skills []api.BotSkillSummary, wideSplit bool) {
	if len(skills) == 0 {
		botCard(c, pal, "bot-skills-empty-"+bot.ID, func() {
			ui.Column(c).FillWidth().Padding(32, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				skeuoIcon(c, "sparkle", "sparkle", 28, pal.Subtle)
				ui.Text(c, "工作区暂未发现已装载技能 (Skills)").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, "在工作区 .agents/skills/<skill-name>/SKILL.md 中添加技能规范后，该专才 Bot 将自动加载并在派单时按需调用。").
					FontSize(12).TextColor(pal.Muted).Wrap().MaxWidth(480)
			})
		})
		return
	}

	var activeSkill *api.BotSkillSummary
	for i := range skills {
		if skills[i].Slug == p.botSelectedSkillSlug {
			activeSkill = &skills[i]
			break
		}
	}
	if activeSkill == nil {
		activeSkill = &skills[0]
		p.botSelectedSkillSlug = activeSkill.Slug
	}

	renderSkillList := func() {
		botCard(c, pal, "bot-skills-list-"+bot.ID, func() {
			ui.Text(c, fmt.Sprintf("工作区技能库 (%d)", len(skills))).FontSize(13.5).FontWeight(700).TextColor(pal.Ink)
			for _, sk := range skills {
				sk := sk
				sel := activeSkill != nil && activeSkill.Slug == sk.Slug
				row := ui.ButtonBase(c).
					Key("bot-skill-row-" + sk.Slug).
					FillWidth().
					Column().
					AlignItems(ui.Start).
					Padding(10, 11).
					Gap(3).
					Radius(8).
					Cursor(ui.CursorPointer).
					Label("查看技能 " + sk.Slug)
				if sel {
					row.Background(pal.SelectedBg).Border(1.5, pal.Orange)
				} else {
					row.Background(pal.CanvasBg).Border(1, pal.Border)
					if row.Hovered() {
						row.Background(pal.CardHover).Border(1, pal.BorderStrong)
					}
				}
				row.Children(func() {
					name := sk.Name
					if name == "" {
						name = sk.Slug
					}
					ui.Text(c, name).FontSize(12.5).FontWeight(650).TextColor(pal.Ink).SingleLine().Ellipsis("…")
					ui.Text(c, sk.Slug).Font("monospace").FontSize(10.5).TextColor(pal.Subtle).SingleLine()
				})
				if row.Clicked() {
					p.botSelectedSkillSlug = sk.Slug
				}
			}
		})
	}

	renderSkillDetail := func() {
		botCard(c, pal, "bot-skill-detail-"+activeSkill.Slug, func() {
			name := activeSkill.Name
			if name == "" {
				name = activeSkill.Slug
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(0, 0, 10, 0).BorderWidth(0, 0, 1, 0).BorderColor(pal.Border).Children(func() {
				skeuoIcon(c, "sparkle", "sparkle", 18, pal.Orange)
				ui.Text(c, name).FontSize(15).FontWeight(700).TextColor(pal.Ink)
				ui.Box(c).Padding(2, 7).Radius(6).Background(pal.WellBg).Children(func() {
					ui.Text(c, activeSkill.Slug).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine()
				})
			})
			if activeSkill.Path != "" {
				ui.Box(c).FillWidth().Padding(8, 10).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
					ui.Text(c, activeSkill.Path).Font("monospace").FontSize(11).TextColor(pal.Muted).Selectable().Wrap()
				})
			}
			desc := activeSkill.Description
			if desc == "" {
				desc = "已挂载到当前专才 Bot 工作区的技能规范。"
			}
			ui.Text(c, desc).FontSize(13).LineHeight(1.65).TextColor(pal.Ink).Wrap()
		})
	}

	if wideSplit {
		ui.Row(c).Key("bot-skills-grid").FillWidth().Gap(20).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Key("bot-skills-list-col").Width(280).Shrink(0).Children(renderSkillList)
			ui.Column(c).Key("bot-skills-detail-col").Grow(1).Basis(0).MinWidth(0).Children(renderSkillDetail)
		})
	} else {
		ui.Column(c).Key("bot-skills-grid").FillWidth().Gap(16).Children(func() {
			renderSkillList()
			renderSkillDetail()
		})
	}
}

func (p *Page) renderBotSettingsTab(
	c *ui.Context,
	pal theme.Palette,
	bot api.BotSummary,
	secrets []api.SecretView,
	shares []api.BotShareBrief,
	agents map[string]api.Agent,
	busy string,
) {
	// 1. Basic Profile Card
	botCard(c, pal, "bot-profile-card-"+bot.ID, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			skeuoIcon(c, "sliders", "sliders", 16, pal.Orange)
			ui.Text(c, "基础配置与执行策略").FontSize(14.5).FontWeight(700).TextColor(pal.Ink)
			ui.Box(c).Grow(1)
			saveProfile := primaryBtn(c, pal, "bot-save-profile", "check", "保存配置", busy != "")
			if saveProfile.Clicked() {
				p.updateBotProfile(bot.ID)
			}
		})

		ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(200).Children(func() {
				braunTextField(c, pal, "bot-edit-name", "机器人名称", "例如：代码评审专员", &p.botEditName, false)
			})
			ui.Box(c).Width(200).Children(func() {
				braunTextField(c, pal, "bot-edit-slug", "调用标识 (@slug)", "reviewer", &p.botEditSlug, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(180).Children(func() {
				braunTextField(c, pal, "bot-edit-agent", "默认 Agent ID", "codex-local", &p.botEditAgentID, false)
			})
		})
		ui.Row(c).FillWidth().Gap(12).Wrap().Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinWidth(240).Children(func() {
				braunTextField(c, pal, "bot-edit-workspace", "工作区路径", "/workspace/project", &p.botEditWorkspace, false)
			})
			ui.Box(c).Grow(1).Basis(0).MinWidth(240).Children(func() {
				braunTextField(c, pal, "bot-edit-desc", "职责简介", "一句话说明该专才机器人的分工", &p.botEditDesc, false)
			})
		})

		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "审批模式:").FontSize(11.5).FontWeight(650).TextColor(pal.Muted)
			for _, m := range []struct{ ID, Label string }{
				{"", "默认策略"},
				{"on-request", "高风险前审批"},
				{"auto", "全自动执行"},
				{"read-only", "只读审查"},
			} {
				m := m
				sel := strings.EqualFold(strings.TrimSpace(p.botEditApprovalMode), m.ID)
				mb := ui.ButtonBase(c).
					Key("bot-approval-" + m.ID).
					Height(26).
					Padding(0, 10).
					Radius(7).
					Center().
					Cursor(ui.CursorPointer).
					Label("审批模式 " + m.Label)
				if sel {
					mb.Background(pal.OrangeSoft).Border(1, pal.Orange)
				} else {
					mb.Background(pal.CanvasBg).Border(1, pal.Border)
				}
				mb.Children(func() {
					fg := pal.Muted
					if sel {
						fg = pal.Orange
					}
					ui.Text(c, m.Label).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
				})
				if mb.Clicked() {
					p.botEditApprovalMode = m.ID
				}
			}
			ui.Box(c).Width(8)
			if braunTogglePill(c, pal, "bot-edit-office-mode", "办公场景模式", p.botEditOfficeMode) {
				p.botEditOfficeMode = !p.botEditOfficeMode
			}
		})
	})

	// 2. Agent Configs Editor (1:1 BotAgentConfigsEditor.tsx)
	botCard(c, pal, "bot-agent-configs-"+bot.ID, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			svgIcon(c, "cpu", 15, pal.Blue)
			ui.Text(c, "绑定引擎与模型配置 (Agent Configs)").FontSize(14).FontWeight(700).TextColor(pal.Ink)
			ui.Box(c).Grow(1)
			ui.Text(c, "派单台可在以下引擎间一键切换").FontSize(11).TextColor(pal.Subtle)
		})

		configs := bot.AgentConfigs
		if len(configs) == 0 && bot.DefaultAgentID != "" {
			configs = []api.BotAgentConfig{{
				AgentID:   bot.DefaultAgentID,
				Provider:  bot.DefaultProvider,
				Model:     bot.DefaultModel,
				Effort:    bot.DefaultEffort,
				IsDefault: true,
			}}
		}
		if len(configs) == 0 {
			ui.Text(c, "当前使用系统默认 Agent 配置。").FontSize(12).TextColor(pal.Subtle)
		} else {
			ui.Row(c).FillWidth().Gap(10).Wrap().Children(func() {
				for i, cfg := range configs {
					ui.Column(c).
						Key(fmt.Sprintf("bot-ac-%d-%s", i, cfg.AgentID)).
						Width(260).
						Padding(10, 12).
						Gap(5).
						Radius(9).
						Background(pal.CanvasBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
								agentAvatar(c, agentKindKey(cfg.AgentID, agents), pal.Dark, 20, pal.Orange)
								ui.Text(c, formatAgentKindLabel(cfg.AgentID, agents)).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).Grow(1).SingleLine()
								if cfg.IsDefault || i == 0 {
									statusPill(c, pal, fmt.Sprintf("#%d 默认", i+1), pal.Orange, pal.OrangeSoft, false)
								} else {
									statusPill(c, pal, fmt.Sprintf("#%d", i+1), pal.Muted, pal.WellBg, false)
								}
							})
							modelStr := cfg.Model
							if modelStr == "" {
								modelStr = "默认模型"
							}
							if cfg.Effort != "" {
								modelStr += " · " + cfg.Effort
							}
							ui.Text(c, modelStr).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
						})
				}
			})
		}
	})

	// 3. Secret Vault Bindings (1:1 BotSecretBindingsSection.tsx)
	p.renderBotSecretsCard(c, pal, bot, secrets, busy)

	// 4. Tailcat Active Shares + Danger Zone
	botCard(c, pal, "bot-shares-and-danger-"+bot.ID, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			svgIcon(c, "external-link", 14.5, pal.Violet)
			ui.Text(c, fmt.Sprintf("Tailcat 临时分享外链 (%d)", len(shares))).FontSize(14).FontWeight(700).TextColor(pal.Ink)
			ui.Box(c).Grow(1)
			shareBtn := keycapBtn(c, pal, "bot-create-share", "external-link", "创建外链", "生成 Tailcat 临时分享链接", busy != "")
			if shareBtn.Clicked() {
				p.createBotShare(bot.ID)
			}
		})

		if len(shares) == 0 {
			ui.Text(c, "当前无活跃外链分享。点击「创建外链」可生成只读或临时访客访问地址。").FontSize(12).TextColor(pal.Subtle)
		} else {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				for _, sh := range shares {
					sh := sh
					ui.Row(c).
						Key("bot-share-" + sh.ID).
						FillWidth().
						Padding(8, 10).
						Gap(8).
						AlignItems(ui.Center).
						Radius(8).
						Background(pal.CanvasBg).
						Border(1, pal.Border).
						Children(func() {
							svgIcon(c, "external-link", 13, pal.Blue)
							urlStr := sh.PublicURL
							if urlStr == "" {
								urlStr = sh.ID
							}
							ui.Text(c, urlStr).Font("monospace").FontSize(11.5).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
							if sh.VisitCount > 0 {
								ui.Text(c, fmt.Sprintf("%d 访问", sh.VisitCount)).FontSize(11).TextColor(pal.Subtle).SingleLine()
							}
							revoke := dangerBtn(c, pal, "bot-share-del-"+sh.ID, "x", "撤销", busy != "")
							revoke.Label("撤销分享 " + sh.ID)
							if revoke.Clicked() {
								p.deleteBotShare(bot.ID, sh.ID)
							}
						})
				}
			})
		}

		// Danger Zone divider
		ui.Row(c).
			FillWidth().
			Padding(12, 0, 0, 0).
			Gap(10).
			AlignItems(ui.Center).
			BorderWidth(1, 0, 0, 0).
			BorderColor(pal.Border).
			Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					ui.Text(c, "危险操作 · 删除专才机器人").FontSize(12.5).FontWeight(700).TextColor(pal.Red)
					ui.Text(c, "移除该 Bot 配置并自动解除其 Secret Vault 密钥授权（工作区代码文件不会被删除）。").FontSize(11.5).TextColor(pal.Muted)
				})
				delBtn := dangerBtn(c, pal, "bot-delete-trigger-"+bot.ID, "trash", "删除机器人", busy != "")
				if delBtn.Clicked() {
					p.botDeleteConfirmID = bot.ID
					p.botDeleteConfirmName = bot.Name
					p.botDeleteConfirmOpen = true
				}
			})
	})
}

func (p *Page) renderBotSecretsCard(c *ui.Context, pal theme.Palette, bot api.BotSummary, allSecrets []api.SecretView, busy string) {
	secretByID := make(map[string]api.SecretView, len(allSecrets))
	for _, s := range allSecrets {
		secretByID[s.ID] = s
	}
	boundIDs := make(map[string]bool, len(bot.SecretBindings))
	for _, b := range bot.SecretBindings {
		boundIDs[b.SecretID] = true
	}
	var unbound []api.SecretView
	for _, s := range allSecrets {
		if !boundIDs[s.ID] {
			unbound = append(unbound, s)
		}
	}

	validSelected := false
	for _, s := range unbound {
		if s.ID == p.botBindSecretID {
			validSelected = true
			break
		}
	}
	if !validSelected {
		if len(unbound) > 0 {
			p.botBindSecretID = unbound[0].ID
		} else {
			p.botBindSecretID = ""
		}
	}

	botCard(c, pal, "bot-secrets-card-"+bot.ID, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			svgIcon(c, "approval-auto", 15, pal.Emerald)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "Secret Vault 密钥绑定（零明文安全授权）").FontSize(14).FontWeight(700).TextColor(pal.Ink)
				ui.Text(c, "默认采用 L1 零明文代理 / 短期令牌代换，真实密钥永不暴露给 Agent 进程。").FontSize(11.5).TextColor(pal.Muted).Wrap()
			})
			statusPill(c, pal, fmt.Sprintf("已授权 %d 项", len(bot.SecretBindings)), pal.Emerald, pal.EmeraldSoft, false)
		})

		if len(bot.SecretBindings) == 0 {
			ui.Box(c).FillWidth().Padding(10, 12).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
				ui.Text(c, "当前机器人尚未绑定任何密钥。可在下方从 Secret Vault 中选择凭证进行零明文授权。").FontSize(12).TextColor(pal.Subtle).Wrap()
			})
		} else {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for _, binding := range bot.SecretBindings {
					binding := binding
					sec, exists := secretByID[binding.SecretID]
					name := binding.SecretID
					if exists && sec.Name != "" {
						name = sec.Name
					}
					ui.Column(c).
						Key("bot-secret-binding-" + binding.SecretID).
						FillWidth().
						Padding(10, 12).
						Gap(6).
						Radius(9).
						Background(pal.CanvasBg).
						Border(1, pal.Border).
						Children(func() {
							ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, name).FontSize(13).FontWeight(650).TextColor(pal.Ink)
								ui.Box(c).Padding(1, 6).Radius(5).Background(pal.WellBg).Children(func() {
									ui.Text(c, binding.Alias).Font("monospace").FontSize(11).TextColor(pal.Orange).SingleLine()
								})
								if binding.AllowEnvExec {
									statusPill(c, pal, "L1 零明文 + L2 受控子进程", pal.Amber, pal.AmberSoft, false)
								} else {
									statusPill(c, pal, "L1 零明文代理", pal.Emerald, pal.EmeraldSoft, false)
								}
								if exists && !sec.Enabled {
									statusPill(c, pal, "密钥已停用", pal.Red, pal.RedSoft, false)
								}
								ui.Box(c).Grow(1)

								if braunTogglePill(c, pal, "bot-secret-l2-"+binding.SecretID, "L2 子进程注入", binding.AllowEnvExec) {
									p.toggleBotSecretEnvExec(bot, binding)
								}
								unbindBtn := dangerBtn(c, pal, "bot-secret-unbind-"+binding.SecretID, "trash", "取消绑定", busy != "")
								unbindBtn.Label("取消绑定 " + binding.Alias)
								if unbindBtn.Clicked() {
									p.unbindBotSecret(bot, binding.SecretID, binding.Alias)
								}
							})

							if exists {
								var parts []string
								if len(sec.AllowedHosts) > 0 {
									parts = append(parts, "白名单域名: "+strings.Join(sec.AllowedHosts, ", "))
								}
								if len(sec.Fields) > 0 {
									var fNames []string
									for _, f := range sec.Fields {
										if f.Sensitive {
											fNames = append(fNames, f.Key+"(加密)")
										} else {
											fNames = append(fNames, f.Key)
										}
									}
									parts = append(parts, "字段: "+strings.Join(fNames, "、"))
								}
								if len(parts) > 0 {
									ui.Text(c, strings.Join(parts, " · ")).FontSize(11.5).TextColor(pal.Muted).Wrap()
								}
							}
						})
				}
			})
		}

		if len(unbound) > 0 {
			ui.Column(c).
				FillWidth().
				Padding(10, 12).
				Gap(8).
				Radius(9).
				Background(pal.SidebarBg).
				Border(1, pal.Border).
				Children(func() {
					ui.Text(c, "新增零明文密钥授权").FontSize(12).FontWeight(650).TextColor(pal.Ink)
					ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
						for _, s := range unbound {
							s := s
							sel := p.botBindSecretID == s.ID
							pill := ui.ButtonBase(c).
								Key("bot-pick-secret-" + s.ID).
								Height(28).
								Padding(0, 10).
								Gap(5).
								AlignItems(ui.Center).
								Radius(7).
								Cursor(ui.CursorPointer).
								Label("选择密钥 " + s.Name)
							if sel {
								pill.Background(pal.OrangeSoft).Border(1, pal.Orange)
							} else {
								pill.Background(pal.CardBg).Border(1, pal.Border)
							}
							pill.Children(func() {
								fg := pal.Ink
								if sel {
									fg = pal.Orange
								}
								ui.Text(c, fmt.Sprintf("%s (%s)", s.Name, s.Slug)).FontSize(11.5).FontWeight(600).TextColor(fg).SingleLine()
							})
							if pill.Clicked() {
								p.botBindSecretID = s.ID
							}
						}
					})

					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Wrap().Children(func() {
						ui.Box(c).Grow(1).MinWidth(180).Children(func() {
							placeholder := "默认使用密钥 slug"
							if s, ok := secretByID[p.botBindSecretID]; ok && s.Slug != "" {
								placeholder = s.Slug
							}
							braunTextField(c, pal, "bot-bind-alias-input", "引用别名（可选）", placeholder, &p.botBindAlias, false)
						})
						if braunTogglePill(c, pal, "bot-bind-allow-l2", "允许 L2 注入", p.botBindAllowEnvExec) {
							p.botBindAllowEnvExec = !p.botBindAllowEnvExec
						}
						bindBtn := primaryBtn(c, pal, "bot-bind-secret-submit", "plus", "绑定密钥", busy != "" || p.botBindSecretID == "")
						if bindBtn.Clicked() {
							p.bindBotSecret(bot, secretByID[p.botBindSecretID])
						}
					})
				})
		} else if len(allSecrets) == 0 {
			ui.Text(c, "Secret Vault 暂无已配置密钥，可前往设置 → 密钥管理添加凭证。").FontSize(11.5).TextColor(pal.Subtle)
		}
	})
}

func (p *Page) openCreateBotModal(agents map[string]api.Agent) {
	p.botCreateName = ""
	p.botCreateSlug = ""
	p.botCreateWorkspace = ""
	p.botCreateDesc = ""
	p.botCreateIcon = "bot"
	p.botCreateAgentsMD = ""
	p.botCreateAgentID = ""
	for id := range agents {
		p.botCreateAgentID = id
		break
	}
	p.botCreateEpoch++
	p.botCreateOpen = true
}

func (p *Page) renderCreateBotModal(c *ui.Context, pal theme.Palette) {
	ui.DialogBase(c, &p.botCreateOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(520).
			Padding(20).
			Gap(12).
			Radius(14).
			Background(pal.CardBg).
			Border(1, pal.BorderStrong)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			skeuoIcon(c, "bot", "bot", 20, pal.Orange)
			ui.Text(c, "新建专才机器人").FontSize(15.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
			closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Label("关闭新建机器人弹窗")
			closeBtn.Children(func() { svgIcon(c, "x", 13, pal.Muted) })
			if closeBtn.Clicked() {
				p.botCreateOpen = false
			}
		})

		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("bot-create-name-%d", p.botCreateEpoch), "机器人名称 *", "例如：PR 评审官", &p.botCreateName, false)
			})
			ui.Box(c).Width(160).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("bot-create-slug-%d", p.botCreateEpoch), "Slug（可选）", "reviewer", &p.botCreateSlug, false)
			})
		})

		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Box(c).Grow(1).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("bot-create-ws-%d", p.botCreateEpoch), "工作区路径", "/workspace/repo", &p.botCreateWorkspace, false)
			})
			ui.Box(c).Width(180).Children(func() {
				braunTextField(c, pal, fmt.Sprintf("bot-create-agent-%d", p.botCreateEpoch), "默认 Agent", "codex-local", &p.botCreateAgentID, false)
			})
		})

		braunTextField(c, pal, fmt.Sprintf("bot-create-desc-%d", p.botCreateEpoch), "职责描述", "说明该机器人擅长的专业领域", &p.botCreateDesc, false)

		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "图标风格").FontSize(11.5).FontWeight(600).TextColor(pal.Muted)
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for _, ic := range botIconChoices {
					ic := ic
					sel := p.botCreateIcon == ic.ID
					btn := ui.ButtonBase(c).
						Key("bot-icon-" + ic.ID).
						Height(26).
						Padding(0, 8).
						Gap(4).
						AlignItems(ui.Center).
						Radius(6).
						Cursor(ui.CursorPointer).
						Label("图标 " + ic.Label)
					if sel {
						btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
					} else {
						btn.Background(pal.CanvasBg).Border(1, pal.Border)
					}
					btn.Children(func() {
						fg := pal.Muted
						if sel {
							fg = pal.Orange
						}
						svgIcon(c, ic.SVG, 12, fg)
						ui.Text(c, ic.Label).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
					})
					if btn.Clicked() {
						p.botCreateIcon = ic.ID
					}
				}
			})
		})

		braunTextArea(c, pal, fmt.Sprintf("bot-create-agentsmd-%d", p.botCreateEpoch), "初始人设 AGENTS.md（可选）", "# 角色定位\n你是一位专注工程质量的专家…", &p.botCreateAgentsMD, 64, 120, true)

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancelBtn := keycapBtn(c, pal, "bot-create-cancel", "", "取消", "取消新建机器人", false)
			if cancelBtn.Clicked() {
				p.botCreateOpen = false
			}
			submitBtn := primaryBtn(c, pal, "bot-create-submit", "check", "确认创建", strings.TrimSpace(p.botCreateName) == "")
			if submitBtn.Clicked() {
				p.submitCreateBot()
			}
		})
	})
}

func (p *Page) renderDeleteBotConfirmModal(c *ui.Context, pal theme.Palette) {
	ui.DialogBase(c, &p.botDeleteConfirmOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(380).
			Padding(20).
			Gap(12).
			Radius(14).
			Background(pal.CardBg).
			Border(1, pal.Red)

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			svgIcon(c, "alert-triangle", 18, pal.Red)
			ui.Text(c, "确认删除机器人").FontSize(15).FontWeight(700).TextColor(pal.Ink)
		})
		ui.Text(c, fmt.Sprintf("确定要删除专才机器人「%s」吗？该操作将解除其 Secret Vault 授权并移除配置，且不可撤销。", p.botDeleteConfirmName)).
			FontSize(12.5).
			TextColor(pal.Muted).
			Wrap()

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			cancelBtn := keycapBtn(c, pal, "bot-delete-cancel", "", "取消", "取消删除", false)
			if cancelBtn.Clicked() {
				p.botDeleteConfirmOpen = false
			}
			confirmBtn := dangerBtn(c, pal, "bot-delete-confirm", "trash", "确认删除", false)
			if confirmBtn.Clicked() {
				id := p.botDeleteConfirmID
				p.botDeleteConfirmOpen = false
				p.deleteBot(id)
			}
		})
	})
}

// --- Bots API Mutations ---

func (p *Page) submitCreateBot() {
	name := strings.TrimSpace(p.botCreateName)
	if name == "" {
		return
	}
	req := api.CreateBotRequest{
		Name:           name,
		Slug:           strings.TrimSpace(p.botCreateSlug),
		Description:    strings.TrimSpace(p.botCreateDesc),
		Icon:           p.botCreateIcon,
		Workspace:      strings.TrimSpace(p.botCreateWorkspace),
		DefaultAgentID: strings.TrimSpace(p.botCreateAgentID),
		AgentsMD:       strings.TrimSpace(p.botCreateAgentsMD),
		WriteAgentsMD:  strings.TrimSpace(p.botCreateAgentsMD) != "",
	}
	p.botCreateOpen = false

	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "create"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		created, err := p.client.CreateBot(ctx, req)
		p.mu.Lock()
		p.botActionBusy = ""
		if err != nil {
			p.botsError = "创建机器人失败：" + err.Error()
		} else {
			p.bots = append([]api.BotSummary{created}, p.bots...)
			p.selectedBotID = created.ID
			p.pendingBotFormID = created.ID
			p.botsError = ""
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("创建机器人失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已创建专才机器人："+created.Name, state.ToastSuccess)
			p.loadBotDetailAsync(created.ID, true)
		}
		p.invalidate()
	}()
}

func (p *Page) saveBotAgentsMD(botID, content string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "save-docs"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.SaveBotAgentsMD(ctx, botID, content)
		p.mu.Lock()
		p.botActionBusy = ""
		if err == nil {
			docs := p.botDocs[botID]
			docs.AgentsMD = content
			docs.AgentsMDExists = true
			p.botDocs[botID] = docs
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("保存人设失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已保存机器人 AGENTS.md 人设", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) updateBotProfile(botID string) {
	if p.client == nil || botID == "" {
		return
	}
	patch := map[string]any{
		"name":                  strings.TrimSpace(p.botEditName),
		"slug":                  strings.TrimSpace(p.botEditSlug),
		"description":           strings.TrimSpace(p.botEditDesc),
		"workspace":             strings.TrimSpace(p.botEditWorkspace),
		"default_agent_id":      strings.TrimSpace(p.botEditAgentID),
		"default_approval_mode": strings.TrimSpace(p.botEditApprovalMode),
		"office_mode":           p.botEditOfficeMode,
	}
	p.patchBot(botID, patch, "已更新机器人基础配置")
}

func (p *Page) bindBotSecret(bot api.BotSummary, sec api.SecretView) {
	if p.client == nil || sec.ID == "" {
		return
	}
	alias := strings.TrimSpace(p.botBindAlias)
	if alias == "" {
		alias = sec.Slug
	}
	if alias == "" {
		alias = sec.ID
	}
	alias = strings.ToLower(alias)
	next := make([]api.BotSecretBinding, 0, len(bot.SecretBindings)+1)
	for _, b := range bot.SecretBindings {
		if b.SecretID == sec.ID {
			continue
		}
		next = append(next, b)
	}
	next = append(next, api.BotSecretBinding{
		SecretID:     sec.ID,
		Alias:        alias,
		AllowEnvExec: p.botBindAllowEnvExec,
	})
	p.botBindAlias = ""
	p.botBindAllowEnvExec = false
	p.patchBot(bot.ID, map[string]any{"secret_bindings": next}, "已授权密钥「"+alias+"」")
}

func (p *Page) toggleBotSecretEnvExec(bot api.BotSummary, target api.BotSecretBinding) {
	next := make([]api.BotSecretBinding, 0, len(bot.SecretBindings))
	for _, b := range bot.SecretBindings {
		if b.SecretID == target.SecretID {
			b.AllowEnvExec = !b.AllowEnvExec
		}
		next = append(next, b)
	}
	p.patchBot(bot.ID, map[string]any{"secret_bindings": next}, "已更新密钥注入策略")
}

func (p *Page) unbindBotSecret(bot api.BotSummary, secretID, alias string) {
	next := make([]api.BotSecretBinding, 0, len(bot.SecretBindings))
	for _, b := range bot.SecretBindings {
		if b.SecretID != secretID {
			next = append(next, b)
		}
	}
	p.patchBot(bot.ID, map[string]any{"secret_bindings": next}, "已取消密钥「"+alias+"」绑定")
}

func (p *Page) patchBot(botID string, patch map[string]any, successToast string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "patch"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		updated, err := p.client.UpdateBot(ctx, botID, patch)
		p.mu.Lock()
		p.botActionBusy = ""
		if err == nil {
			for i := range p.bots {
				if p.bots[i].ID == botID {
					if bindings, ok := patch["secret_bindings"].([]api.BotSecretBinding); ok && updated.SecretBindings == nil {
						updated.SecretBindings = bindings
					}
					if updated.ID == "" {
						updated.ID = botID
					}
					p.bots[i] = mergeBotPatch(p.bots[i], updated)
					break
				}
			}
			p.pendingBotFormID = botID
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("更新机器人失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast(successToast, state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func mergeBotPatch(orig, patched api.BotSummary) api.BotSummary {
	out := orig
	if patched.Name != "" {
		out.Name = patched.Name
	}
	if patched.Slug != "" {
		out.Slug = patched.Slug
	}
	if patched.Description != "" {
		out.Description = patched.Description
	}
	if patched.Workspace != "" {
		out.Workspace = patched.Workspace
	}
	if patched.DefaultAgentID != "" {
		out.DefaultAgentID = patched.DefaultAgentID
	}
	if patched.DefaultApprovalMode != "" {
		out.DefaultApprovalMode = patched.DefaultApprovalMode
	}
	if patched.SecretBindings != nil {
		out.SecretBindings = patched.SecretBindings
	}
	return out
}

func (p *Page) invokeBot(bot api.BotSummary, prompt string) {
	prompt = strings.TrimSpace(prompt)
	if p.client == nil || prompt == "" {
		return
	}
	title := strings.TrimSpace(p.botInvokeTitle)
	agentID := strings.TrimSpace(p.botDispatchAgentID)
	if agentID == "" {
		agentID = bot.DefaultAgentID
	}
	p.botInvokePrompt = ""
	p.botInvokeTitle = ""

	p.mu.Lock()
	p.botActionBusy = "invoke"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.InvokeBot(ctx, bot.ID, api.InvokeBotRequest{
			Title:   title,
			Prompt:  prompt,
			AgentID: agentID,
		})
		var sid, aid string
		if err == nil && res != nil {
			sid, _ = res["session_id"].(string)
			aid, _ = res["agent_id"].(string)
			if aid == "" {
				aid = agentID
			}
		}
		p.mu.Lock()
		p.botActionBusy = ""
		if sid != "" {
			p.lastInvokeSession = sid
			p.lastInvokeAgent = aid
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("派发任务失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已向机器人派发新任务", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) createBotShare(botID string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "share"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		_, err := p.client.CreateBotShare(ctx, botID, map[string]any{"mode": "readonly"})
		var shares []api.BotShareBrief
		if err == nil {
			shares, _ = p.client.ListBotShares(ctx, botID)
		}
		p.mu.Lock()
		p.botActionBusy = ""
		if err == nil {
			p.botShares[botID] = shares
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("创建分享链接失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已生成机器人分享链接", state.ToastSuccess)
		}
		p.invalidate()
	}()
}

func (p *Page) deleteBotShare(botID, shareID string) {
	if p.client == nil || botID == "" || shareID == "" {
		return
	}
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DeleteBotShare(ctx, botID, shareID)
		if err == nil {
			p.mu.Lock()
			cur := p.botShares[botID]
			next := make([]api.BotShareBrief, 0, len(cur))
			for _, s := range cur {
				if s.ID != shareID {
					next = append(next, s)
				}
			}
			p.botShares[botID] = next
			p.mu.Unlock()
			p.pushToast("已撤销分享链接", state.ToastInfo)
		} else {
			p.pushToast("撤销分享失败："+err.Error(), state.ToastError)
		}
		p.invalidate()
	}()
}

func (p *Page) deleteBot(botID string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "delete"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		err := p.client.DeleteBot(ctx, botID)
		p.mu.Lock()
		p.botActionBusy = ""
		if err == nil {
			next := make([]api.BotSummary, 0, len(p.bots))
			for _, b := range p.bots {
				if b.ID != botID {
					next = append(next, b)
				}
			}
			p.bots = next
			delete(p.botDocs, botID)
			delete(p.botShares, botID)
			if p.selectedBotID == botID {
				if len(next) > 0 {
					p.selectedBotID = next[0].ID
					p.pendingBotFormID = next[0].ID
				} else {
					p.selectedBotID = ""
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("删除机器人失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("机器人已删除", state.ToastInfo)
		}
		p.invalidate()
	}()
}

func matchSessionsForBot(bot api.BotSummary, sessions []api.Session) []api.Session {
	botWS := normalizeWorkspace(bot.Workspace)
	out := make([]api.Session, 0)
	for _, s := range sessions {
		matched := false
		if botWS != "" && normalizeWorkspace(s.Workspace) == botWS {
			matched = true
		}
		if !matched {
			for _, tag := range s.Tags {
				low := strings.ToLower(strings.TrimSpace(tag))
				if low == "bot:"+strings.ToLower(bot.ID) ||
					(bot.Slug != "" && (low == "bot:"+strings.ToLower(bot.Slug) || low == strings.ToLower(bot.Slug))) {
					matched = true
					break
				}
			}
		}
		if !matched && bot.Slug != "" && strings.EqualFold(strings.TrimSpace(s.ProjectName), bot.Slug) {
			matched = true
		}
		if !matched && bot.Name != "" && strings.EqualFold(strings.TrimSpace(s.ProjectName), bot.Name) {
			matched = true
		}
		if matched {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}
