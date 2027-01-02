package collab

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

var botJobIDPattern = regexp.MustCompile(`job-\d{8}-\d{6}-[0-9a-fA-F]+`)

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
	Bg     style.Color
	Border style.Color
	Fg     style.Color
}

func toneForBotIcon(icon string, pal theme.Palette) botIconTone {
	switch strings.ToLower(strings.TrimSpace(icon)) {
	case "code":
		if pal.Dark {
			return botIconTone{Bg: style.RGB(30, 38, 62), Border: style.RGB(62, 82, 138), Fg: style.RGB(142, 172, 255)}
		}
		return botIconTone{Bg: style.RGB(238, 242, 255), Border: style.RGB(199, 210, 254), Fg: style.RGB(67, 56, 202)}
	case "doc", "book":
		if pal.Dark {
			return botIconTone{Bg: style.RGB(20, 48, 44), Border: style.RGB(38, 102, 92), Fg: style.RGB(94, 212, 192)}
		}
		return botIconTone{Bg: style.RGB(235, 248, 244), Border: style.RGB(167, 232, 215), Fg: style.RGB(15, 118, 110)}
	case "ops", "terminal":
		if pal.Dark {
			return botIconTone{Bg: style.RGB(36, 40, 48), Border: style.RGB(72, 80, 96), Fg: style.RGB(186, 198, 218)}
		}
		return botIconTone{Bg: style.RGB(238, 241, 245), Border: style.RGB(203, 213, 225), Fg: style.RGB(51, 65, 85)}
	case "data":
		if pal.Dark {
			return botIconTone{Bg: style.RGB(44, 30, 66), Border: style.RGB(96, 62, 148), Fg: style.RGB(196, 162, 255)}
		}
		return botIconTone{Bg: style.RGB(243, 238, 255), Border: style.RGB(221, 206, 255), Fg: style.RGB(109, 40, 217)}
	case "design":
		if pal.Dark {
			return botIconTone{Bg: style.RGB(58, 28, 42), Border: style.RGB(122, 54, 84), Fg: style.RGB(248, 152, 188)}
		}
		return botIconTone{Bg: style.RGB(253, 240, 245), Border: style.RGB(248, 198, 216), Fg: style.RGB(190, 24, 93)}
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

func botCard(pal theme.Palette, key string, fn func()) {
	ui.Column().
		Key(key).
		Style(style.Width(style.Fill), style.Padding(16, 18), style.Gap(12), style.Radius(12), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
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
	p.notify()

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
		p.notify()

		if autoSelectID != "" {
			p.loadBotDetailAsync(autoSelectID, force)
		}
	}()
}

func (p *Page) selectBot(botID string) {
	p.selectBotInternal(botID, true)
}

func (p *Page) selectBotInternal(botID string, fromUI bool) {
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
	if fromUI {
		p.bump()
	} else if changed {
		p.notify()
	}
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
		p.notify()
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

func filterBots(bots []api.BotSummary, q string, agents map[string]api.Agent) []api.BotSummary {
	out := make([]api.BotSummary, 0, len(bots))
	for _, b := range bots {
		if q != "" {
			hay := strings.ToLower(b.Name + " " + b.Slug + " " + b.Description + " " + b.Workspace + " " + b.DefaultAgentID + " " + formatBotEnvLabel(b.ConnectionID, b.DefaultAgentID, agents))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

func (p *Page) renderBotsTab(pal theme.Palette, availW float32) {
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
			sort.Slice(allSessions, func(i, j int) bool {
				if allSessions[i].UpdatedAt != allSessions[j].UpdatedAt {
					return allSessions[i].UpdatedAt > allSessions[j].UpdatedAt
				}
				return allSessions[i].ID < allSessions[j].ID
			})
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
			p.selectBotInternal(targetID, false)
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

	searchSig := p.strSig("bots-search-input", &p.botSearch)
	q := strings.ToLower(strings.TrimSpace(p.botSearch))
	filtered := filterBots(bots, q, agents)

	var selected *api.BotSummary
	for i := range bots {
		if bots[i].ID == selectedID || (bots[i].Slug != "" && bots[i].Slug == selectedID) {
			selected = &bots[i]
			break
		}
	}
	if selected == nil && len(filtered) > 0 {
		selected = &filtered[0]
		p.selectBotInternal(selected.ID, false)
	}

	wideSplit := availW == 0 || availW >= 1080

	ui.Row().Key("collab-bots-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		// === Left Master Rail (276px, 1:1 BotsPage.tsx) ===
		ui.Column().
			Key("collab-bots-rail").
			Style(style.Width(botRailWidth), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(0, 1, 0, 0)).
			Children(func() {
				// Rail Header
				ui.Column().
					Style(style.Width(style.Fill), style.Padding(14, 14, 12, 14), style.Gap(10), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
					Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
							skeuoIcon("bot", "bot", 20, pal.Orange)
							ui.Text("Bot").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true))
							ui.Box().Style(style.Padding(1, 7), style.Radius(99), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
								ui.Textf("%d", len(bots)).Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(700), style.TextColor(pal.Muted), style.SingleLine(true))
							})
							ui.Box().Style(style.Grow(1))
							createBtn := primaryBtn(pal, "bots-open-create", "plus", "新建", false)
							createBtn.Label("+ 新建机器人")
							createBtn.OnClick(func() {
								p.openCreateBotModal(agents)
							})
						})

						// Search Well
						ui.Row().
							Style(style.Width(style.Fill), style.Height(32), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
							Children(func() {
								svgIcon("search", 13.5, pal.Subtle)
								ui.TextInputBase(searchSig).
									Placeholder("搜索 Bot 名称、简介、路径…").
									OnChange(func() {
										p.botSearch = searchSig.Peek()
									}).
									Key("bots-search-input").
									Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
									Label("搜索机器人")
								ui.Show(func() bool { return searchSig.Get() != "" }, func() {
									clr := ui.ButtonBase().
										Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
										Label("清空机器人搜索")
									clr.Children(func() { svgIcon("x", 11, pal.Muted) })
									clr.OnClick(func() {
										p.setStrField("bots-search-input", &p.botSearch, "")
									})
								})
							})
					})

				// Scrollable Bot Cards
				ui.ScrollView().Key("collab-bots-list-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
					ui.Dynamic(func() {
						liveQ := strings.ToLower(strings.TrimSpace(searchSig.Get()))
						liveFiltered := filterBots(bots, liveQ, agents)
						ui.Column().Style(style.Width(style.Fill), style.Padding(10, 10), style.Gap(8)).Children(func() {
							if botsLoading && len(bots) == 0 {
								ui.Row().Style(style.Padding(18, 12), style.Gap(8), style.Align(style.Center)).Children(func() {
									theme.LiveSpinner(pal, 14)
									ui.Text("正在加载专才 Bot…").Style(style.FontSize(12), style.TextColor(pal.Muted))
								})
								return
							}
							if len(liveFiltered) == 0 {
								ui.Column().Style(style.Width(style.Fill), style.Padding(24, 12), style.Gap(8), style.Align(style.Center)).Children(func() {
									skeuoIcon("bot", "bot", 28, pal.Subtle)
									ui.Text("暂无匹配的专才 Bot").Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Muted))
									ui.Text("点击上方「新建」创建独立工作区与人设的专才智能体。").Style(style.FontSize(11), style.TextColor(pal.Subtle))
								})
								return
							}
							for idx, b := range liveFiltered {
								b := b
								p.renderBotListItem(pal, idx+1, b, selected != nil && selected.ID == b.ID, agents)
							}
						})
					})
				})

				// Bottom Incubate Footer (matches BotsPage.tsx)
				ui.Box().
					Style(style.Width(style.Fill), style.Padding(10, 12), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).
					Children(func() {
						incBtn := ui.ButtonBase().
							Key("bots-incubate-btn").
							Style(
								style.Width(style.Fill),
								style.Height(34),
								style.Padding(0, 10),
								style.Gap(6),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Radius(8),
								style.Background(pal.CardBg),
								style.BorderWidth(1),
								style.BorderColor(pal.Border),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
							).
							Label("从已有会话孵化 Bot")
						incBtn.Children(func() {
							svgIcon("sparkle", 13, pal.Orange)
							ui.Text("从已有会话孵化 Bot").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
						})
						incBtn.OnClick(func() {
							p.openCreateBotModal(agents)
							var srcSession *api.Session
							for i := range allSessions {
								if strings.TrimSpace(allSessions[i].Workspace) != "" {
									srcSession = &allSessions[i]
									break
								}
							}
							if srcSession == nil && len(allSessions) > 0 {
								srcSession = &allSessions[0]
							}
							if srcSession != nil {
								if strings.TrimSpace(srcSession.Workspace) != "" {
									p.setStrField(fmt.Sprintf("bot-create-ws-%d", p.botCreateEpoch), &p.botCreateWorkspace, srcSession.Workspace)
								}
								if strings.TrimSpace(srcSession.AgentID) != "" {
									p.setStrField(fmt.Sprintf("bot-create-agent-%d", p.botCreateEpoch), &p.botCreateAgentID, srcSession.AgentID)
								}
								p.bump()
							}
						})
					})
			})

		// === Right Studio Canvas (Centered MaxWidth(1320) rail shared by Header + All 4 Tabs) ===
		ui.Column().Key("collab-bots-canvas").Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(pal.CanvasBg)).Children(func() {
			if botsErr != "" {
				ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(12, 24, 0, 24), style.NoShrink(true)).Children(func() {
					ui.Box().Style(style.Width(style.Fill), style.MaxWidth(botWorkspaceMaxW)).Children(func() {
						renderErrorBanner(pal, botsErr)
					})
				})
			}

			if selected == nil {
				renderEmptyPane(pal, "bot", "选择一个专才 Bot", "在左侧选择专才机器人查看快捷派单、人设 AGENTS.md、技能库与 Secret Vault 零明文授权。")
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
			p.renderBotStudioHeader(pal, bot, skills, activeShares, len(matchedSessions), agents, busy)

			// Centered Scrollable Tab Body across ALL 4 Bot tabs
			ui.ScrollView().Key("collab-bots-detail-scroll-"+p.botSubTab).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Children(func() {
				ui.Column().
					Key("bot-workspace-center").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(22, 24, 40, 24)).
					Children(func() {
						ui.Column().
							Key("bot-workspace-container").
							Style(style.Width(style.Fill), style.MaxWidth(botWorkspaceMaxW), style.Gap(18)).
							Children(func() {
								switch p.botSubTab {
								case "agents":
									p.renderBotAgentsTab(pal, bot, docs, hasDocs, docsLoading, busy, wideSplit)
								case "skills":
									p.renderBotSkillsTab(pal, bot, skills, wideSplit)
								case "settings":
									p.renderBotSettingsTab(pal, bot, secrets, activeShares, agents, busy)
								default:
									p.renderBotDispatchTab(pal, bot, docs, skills, secrets, matchedSessions, agents, busy, lastAgentID, lastSessID, wideSplit)
								}
							})
					})
			})
		})
	})
}

func (p *Page) renderBotListItem(pal theme.Palette, index int, b api.BotSummary, active bool, agents map[string]api.Agent) {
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

	itemAttrs := []style.Attr{
		style.Width(style.Fill),
		style.Direction(style.Vertical),
		style.Align(style.Start),
		style.Padding(11, 12),
		style.Gap(7),
		style.Radius(10),
		style.Background(bg),
		style.BorderWidth(borderW),
		style.BorderColor(border),
		style.Cursor(style.CursorPointer),
	}
	if !active {
		itemAttrs = append(itemAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
	}
	item := ui.ButtonBase().
		Key("bot-item-" + b.ID).
		Style(itemAttrs...).
		Label(b.Name)
	item.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(9), style.Align(style.Center)).Children(func() {
			ui.Box().
				Style(style.Width(32), style.Height(32), style.Radius(9), style.Background(tone.Bg), style.BorderWidth(1), style.BorderColor(tone.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				Children(func() {
					svgIcon(botSVGName(b.Icon), 15, tone.Fg)
				})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
					ui.Text(b.Name).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
					ui.Textf("#%02d", index).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoShrink(true))
				})
				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
					slugText := "@" + b.Slug
					if b.Slug == "" {
						slugText = b.ID
					}
					ui.Text(slugText).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
					if b.OfficeMode {
						ui.Box().Style(style.Padding(0, 5), style.Radius(4), style.Background(pal.AmberSoft), style.NoShrink(true)).Children(func() {
							ui.Text("办公").Style(style.FontSize(9.5), style.FontWeight(650), style.TextColor(pal.Amber), style.SingleLine(true))
						})
					}
				})
			})
		})

		if b.Description != "" {
			ui.Text(b.Description).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
		}

		// Footer badges: Status + Env (non-local) + Engine + Skills + Secrets
		ui.Row().Style(style.Width(style.Fill), style.Padding(6, 0, 0, 0), style.Gap(5), style.Align(style.Center), style.Wrap(true), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			switch {
			case b.RunningCount > 0:
				statusPill(pal, fmt.Sprintf("运行 %d", b.RunningCount), pal.Blue, pal.BlueSoft, true)
			case b.ActiveShareCount > 0 || b.ActiveShare != nil:
				statusPill(pal, "分享中", pal.Violet, pal.VioletSoft, true)
			case b.PluginDisabled:
				statusPill(pal, "已停用", pal.Amber, pal.AmberSoft, true)
			default:
				statusPill(pal, "就绪", pal.Emerald, pal.EmeraldSoft, true)
			}

			if envLabel != "" && envLabel != "本机" {
				ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
					ui.Text(envLabel).Style(style.FontSize(10), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
				})
			}

			ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
				ui.Text(formatAgentKindLabel(b.DefaultAgentID, agents)).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
			})

			if len(b.Skills) > 0 {
				ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
					ui.Textf("%d Skills", len(b.Skills)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Muted), style.SingleLine(true))
				})
			}

			if len(b.SecretBindings) > 0 {
				ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.EmeraldSoft), style.NoShrink(true)).Children(func() {
					ui.Textf("%d 密钥", len(b.SecretBindings)).Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.Emerald), style.SingleLine(true))
				})
			}
		})
	})
	item.OnClick(func() {
		p.selectBot(b.ID)
	})
}

func (p *Page) renderBotStudioHeader(

	pal theme.Palette,
	bot api.BotSummary,
	skills []api.BotSkillSummary,
	shares []api.BotShareBrief,
	matchedSessionCount int,
	agents map[string]api.Agent,
	busy string,
) {
	c := ui.Current()
	tone := toneForBotIcon(bot.Icon, pal)
	envLabel := formatBotEnvLabel(bot.ConnectionID, bot.DefaultAgentID, agents)
	wsBase := workspaceBasename(bot.Workspace)
	sessionCount := bot.SessionCount
	if sessionCount == 0 && matchedSessionCount > 0 {
		sessionCount = matchedSessionCount
	}

	ui.Column().
		Key("bot-studio-header-"+bot.ID).
		Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(0, 24), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Column().
				Key("bot-studio-header-inner").
				Style(style.Width(style.Fill), style.MaxWidth(botWorkspaceMaxW)).
				Children(func() {
					// Upper editorial identity strip
					ui.Row().Style(style.Width(style.Fill), style.Padding(16, 0, 12, 0), style.Gap(14), style.Align(style.Center), style.Wrap(true)).Children(func() {
						ui.Box().
							Style(style.Width(44), style.Height(44), style.Radius(12), style.Background(tone.Bg), style.BorderWidth(1), style.BorderColor(tone.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
							Children(func() {
								svgIcon(botSVGName(bot.Icon), 21, tone.Fg)
							})

						ui.Column().Style(style.Grow(1), style.MinWidth(240), style.Gap(5)).Children(func() {
							ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
								ui.Text(bot.Name).Style(style.FontSize(18), style.FontWeight(750), style.TextColor(pal.Ink), style.SingleLine(true))
								if bot.Slug != "" {
									ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
										ui.Text("@"+bot.Slug).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
									})
								}
								if bot.OfficeMode {
									statusPill(pal, "办公模式", pal.Amber, pal.AmberSoft, false)
								}
								if bot.RunningCount > 0 {
									statusPill(pal, fmt.Sprintf("运行中 (%d)", bot.RunningCount), pal.Blue, pal.BlueSoft, true)
								} else {
									statusPill(pal, "已就绪", pal.Emerald, pal.EmeraldSoft, true)
								}
								if len(shares) > 0 {
									statusPill(pal, fmt.Sprintf("外链分享 (%d)", len(shares)), pal.Violet, pal.VioletSoft, true)
								}
							})

							ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
								ui.Box().Style(style.Padding(1, 7), style.Radius(5), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
									ui.Text(envLabel).Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true))
								})
								if wsBase != "" {
									ui.Text("·").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
									ui.Text(wsBase).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…")).Tooltip(bot.Workspace)
								}
								ui.Text("·").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
								ui.Row().Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									agentAvatar(agentKindKey(bot.DefaultAgentID, agents), pal.Dark, 14, pal.Muted)
									engLabel := formatAgentKindLabel(bot.DefaultAgentID, agents)
									if len(bot.AgentConfigs) > 1 {
										engLabel = fmt.Sprintf("%s 等 %d 引擎", engLabel, len(bot.AgentConfigs))
									}
									ui.Text(engLabel).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
								})
								ui.Text("·").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true))
								ui.Textf("%d 会话", sessionCount).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true))
							})
						})

						// Right header actions (aligned to same botWorkspaceMaxW right rail as body)
						ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
							if bot.Slug != "" {
								copyBtn := keycapBtn(pal, "bot-copy-mention-"+bot.ID, "copy", "复制 @调用", "复制 @Bot:"+bot.Slug+" 快捷调用语法", false)
								copyBtn.OnClick(func() {
									if c != nil {
										c.WriteClipboard("@Bot:" + bot.Slug)
									}
									p.pushToast("已复制 @Bot:"+bot.Slug, state.ToastSuccess)
								})
							}
							shareLabel := "临时分享"
							if len(shares) > 0 {
								shareLabel = fmt.Sprintf("分享中 (%d)", len(shares))
							}
							shareBtn := keycapBtn(pal, "bot-header-share-"+bot.ID, "external-link", shareLabel, "创建或管理 Tailcat 临时分享链接", busy != "")
							shareBtn.OnClick(func() {
								if len(shares) > 0 {
									p.botSubTab = "settings"
									p.bump()
								} else {
									p.createBotShare(bot.ID)
								}
							})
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
					ui.Row().
						Key("bot-subtabs-"+bot.ID).
						Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End)).
						Children(func() {
							for _, tb := range tabs {
								tb := tb
								active := p.botSubTab == tb.ID
								btnAttrs := []style.Attr{
									style.Height(36),
									style.Padding(0, 10),
									style.Gap(6),
									style.Align(style.Center),
									style.Cursor(style.CursorPointer),
									style.NoShrink(true),
									style.BorderWidth(0, 0, 2, 0),
								}
								if active {
									btnAttrs = append(btnAttrs, style.BorderColor(pal.Orange))
								} else {
									btnAttrs = append(btnAttrs,
										style.BorderColor(style.Transparent),
										style.Hover(style.Background(pal.CardHover), style.Radius(6, 6, 0, 0)),
									)
								}
								btn := ui.ButtonBase().
									Key("bot-subtab-" + tb.ID).
									Style(btnAttrs...).
									Label(tb.Label).
									Checked(active)

								btn.Children(func() {
									fg := pal.Muted
									weight := style.Weight(550)
									if active {
										fg = pal.Ink
										weight = style.Weight(700)
									}
									ui.Text(tb.Label).Style(style.FontSize(13), style.FontWeight(weight), style.TextColor(fg), style.SingleLine(true))
									if tb.ID == "agents" && (bot.HasAgentsMD || strings.TrimSpace(p.botAgentsDraft) != "") {
										theme.StatusDot(pal.Emerald, 6)
									}
									if tb.Badge != "" && tb.Badge != "0" {
										bBg := pal.WellBg
										bFg := pal.Muted
										if active {
											bBg = pal.OrangeSoft
											bFg = pal.Orange
										}
										ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(bBg), style.NoShrink(true)).Children(func() {
											ui.Text(tb.Badge).Style(style.Font("monospace"), style.FontSize(10), style.FontWeight(700), style.TextColor(bFg), style.SingleLine(true))
										})
									}
								})
								btn.OnClick(func() {
									p.botSubTab = tb.ID
									p.bump()
								})
							}
						})
				})
		})
}

func (p *Page) renderBotDispatchTab(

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
	c := ui.Current()
	envLabel := formatBotEnvLabel(bot.ConnectionID, bot.DefaultAgentID, agents)
	promptSig := p.strSig("bot-invoke-input", &p.botInvokePrompt)

	renderMainColumn := func() {
		// 1. Quick Preset Chips (when bot has presets)
		if len(bot.Presets) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					svgIcon("sparkle", 12.5, pal.Orange)
					ui.Text("快捷模板").Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Muted))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Wrap(true)).Children(func() {
					for _, pr := range bot.Presets {
						pr := pr
						chip := ui.ButtonBase().
							Key("bot-preset-chip-"+pr.ID).
							Style(
								style.Height(28),
								style.Padding(0, 11),
								style.Gap(5),
								style.Align(style.Center),
								style.Radius(99),
								style.Background(pal.CardBg),
								style.BorderWidth(1),
								style.BorderColor(pal.Border),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange)),
							).
							Label("模板 " + pr.Label)
						chip.Children(func() {
							svgIcon("bolt", 11.5, pal.Orange)
							ui.Text(pr.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
						})
						chip.OnClick(func() {
							p.setStrField("bot-invoke-input", &p.botInvokePrompt, pr.Prompt)
							if pr.Title != "" {
								p.setStrField("bot-invoke-title-input", &p.botInvokeTitle, pr.Title)
								p.botShowTitleInput = true
								p.bump()
							}
						})
					}
				})
			})
		}

		// 2. Spotlight Dispatch Composer Card (1:1 BotsPage.tsx)
		botCard(pal, "bot-dispatch-composer-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				skeuoIcon("sparkle", "sparkle", 16, pal.Orange)
				ui.Text("任务派单台").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
				if bot.Description != "" {
					ui.Text("· "+bot.Description).Style(style.FontSize(12), style.TextColor(pal.Muted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				} else {
					ui.Box().Style(style.Grow(1))
				}
				titleToggle := ui.ButtonBase().
					Key("bot-toggle-title-field").
					Style(
						style.Height(26),
						style.Padding(0, 9),
						style.Radius(6),
						style.Background(pal.WellBg),
						style.BorderWidth(1),
						style.BorderColor(pal.Border),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
					).
					Label("自定义任务标题")
				titleToggle.Children(func() {
					lbl := "+ 任务标题"
					if p.botShowTitleInput {
						lbl = "隐藏标题"
					}
					ui.Text(lbl).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
				})
				titleToggle.OnClick(func() {
					p.botShowTitleInput = !p.botShowTitleInput
					p.bump()
				})
			})

			if p.botShowTitleInput {
				p.braunTextField(pal, "bot-invoke-title-input", "", "可选任务标题（例如：PR #42 回归核查）", &p.botInvokeTitle, false)
			}

			ui.Box().
				Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(10), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong)).
				Children(func() {
					ui.TextAreaBase(promptSig).
						Placeholder("向该专才机器人派发独立任务（例如：巡检本仓库最新 PR、运行测试并汇总交付物）…").
						OnChange(func() {
							p.botInvokePrompt = promptSig.Peek()
						}).
						Key("bot-invoke-input").
						Style(style.Width(style.Fill), style.MinHeight(82), style.MaxHeight(180), style.FontSize(13), style.LineHeight(1.6), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
						Label("派发机器人任务")
				})

			// Composer Footer: Engine Selector + Open After Dispatch + Primary Send
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(10, 0, 0, 0), style.Gap(8), style.Align(style.Center), style.Wrap(true), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					if len(bot.AgentConfigs) > 1 {
						for _, ac := range bot.AgentConfigs {
							ac := ac
							sel := p.botDispatchAgentID == ac.AgentID || (p.botDispatchAgentID == "" && ac.AgentID == bot.DefaultAgentID)
							abBg, abBorder := pal.WellBg, pal.Border
							if sel {
								abBg, abBorder = pal.OrangeSoft, pal.Orange
							}
							ab := ui.ButtonBase().
								Key("bot-dispatch-agent-"+ac.AgentID).
								Style(style.Height(28), style.Padding(0, 10), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(abBg), style.BorderWidth(1), style.BorderColor(abBorder), style.Cursor(style.CursorPointer)).
								Label("切换引擎 " + formatAgentKindLabel(ac.AgentID, agents))
							ab.Children(func() {
								agentAvatar(agentKindKey(ac.AgentID, agents), pal.Dark, 14, pal.Muted)
								fg := pal.Muted
								if sel {
									fg = pal.Orange
								}
								ui.Text(formatAgentKindLabel(ac.AgentID, agents)).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(fg), style.SingleLine(true))
							})
							ab.OnClick(func() {
								p.botDispatchAgentID = ac.AgentID
								p.bump()
							})
						}
					} else {
						ui.Row().Style(style.Height(28), style.Padding(0, 9), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
							agentAvatar(agentKindKey(bot.DefaultAgentID, agents), pal.Dark, 14, pal.Muted)
							ui.Text(formatAgentKindLabel(bot.DefaultAgentID, agents)).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
							if bot.DefaultModel != "" {
								ui.Text("· "+bot.DefaultModel).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
						})
					}

					braunTogglePill(pal, "bot-open-after-dispatch", "派单后跳转", p.botOpenAfterDispatch, func() {
						p.botOpenAfterDispatch = !p.botOpenAfterDispatch
						p.bump()
					})

					ui.Box().Style(style.Grow(1))

					if lastSessID != "" {
						jumpBtn := keycapBtn(pal, "bot-jump-last-session", "external-link", "打开派单会话", "跳转到刚派发的机器人会话", false)
						jumpBtn.OnClick(func() {
							aid := lastAgentID
							if aid == "" {
								aid = bot.DefaultAgentID
							}
							p.openSession(aid, lastSessID)
						})
					}

					ui.Dynamic(func() {
						txt := promptSig.Get()
						invBtn := primaryBtn(pal, "bot-invoke-submit", "send", "派发任务", busy != "" || strings.TrimSpace(txt) == "")
						invBtn.OnClick(func() {
							prompt := p.botInvokePrompt
							if strings.TrimSpace(prompt) == "" {
								prompt = promptSig.Peek()
							}
							p.invokeBot(bot, prompt)
						})
					})
				})
		})

		// 3. Task Session History & Deliverables (1:1 BotDeliverablesCard.tsx)
		botCard(pal, "bot-sessions-card-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				skeuoIcon("history", "chat", 16, pal.Blue)
				ui.Textf("任务会话记录 (%d)", len(matched)).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
				ui.Box().Style(style.Grow(1))
				ui.Text("可展开查看交付产物或直接进入会话").Style(style.FontSize(11.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
			})

			if len(matched) == 0 {
				ui.Column().Style(style.Width(style.Fill), style.Padding(24, 16), style.Gap(6), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center)).Children(func() {
					svgIcon("chat", 22, pal.Subtle)
					ui.Text("暂无该专才 Bot 的任务会话").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Muted))
					ui.Text("在上方派单台输入指令或选择快捷模板，立即派生独立会话执行。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				})
				return
			}

			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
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

					ui.Column().
						Key("bot-session-card-"+sess.ID).
						Style(style.Width(style.Fill), style.Radius(10), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Overflow(style.Clip)).
						Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Padding(10, 14), style.Gap(10), style.Align(style.Center)).Children(func() {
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
									theme.LiveSpinner(pal, 12)
								} else {
									theme.StatusDot(dotCol, 7.5)
								}
								agentAvatar(agentKindKey(sess.AgentID, agents), pal.Dark, 18, pal.Muted)

								openRow := ui.ButtonBase().
									Key("bot-session-row-"+sess.ID).
									Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Start), style.Gap(8), style.Cursor(style.CursorPointer)).
									Label("打开会话 " + title)
								openRow.Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(title).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
										meta := formatAgentKindLabel(sess.AgentID, agents)
										if sess.UpdatedAt != "" {
											meta += " · " + compactTime(sess.UpdatedAt)
										}
										ui.Text(meta).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
									})
								})
								openRow.OnClick(func() {
									p.openSession(sess.AgentID, sess.ID)
								})

								// Right-aligned status + action cluster
								ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
									statusPill(pal, statusText, dotCol, statusBg, false)

									delivAttrs := []style.Attr{
										style.Height(26),
										style.Padding(0, 9),
										style.Gap(4),
										style.Align(style.Center),
										style.Radius(6),
										style.BorderWidth(1),
										style.Cursor(style.CursorPointer),
									}
									if expanded {
										delivAttrs = append(delivAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
									} else {
										delivAttrs = append(delivAttrs,
											style.Background(pal.CardBg),
											style.BorderColor(pal.Border),
											style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
										)
									}
									delivBtn := ui.ButtonBase().
										Key("bot-session-deliv-" + sess.ID).
										Style(delivAttrs...).
										Label("查看产物 " + title)
									delivBtn.Children(func() {
										fg := pal.Muted
										if expanded {
											fg = pal.Orange
										}
										svgIcon("folder", 11.5, fg)
										ui.Text("产物").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
									})
									delivBtn.OnClick(func() {
										if expanded {
											p.botExpandedDeliverableKey = ""
										} else {
											p.botExpandedDeliverableKey = delivKey
											p.loadBotDeliverablesAsync(bot.ID, delivKey, sess, false)
										}
										p.bump()
									})

									goBtn := ui.ButtonBase().
										Key("bot-session-go-"+sess.ID).
										Style(
											style.Height(26),
											style.Padding(0, 9),
											style.Radius(6),
											style.Background(pal.WellBg),
											style.BorderWidth(1),
											style.BorderColor(pal.Border),
											style.Align(style.Center),
											style.Justify(style.Center),
											style.Cursor(style.CursorPointer),
											style.Hover(style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange)),
										).
										Label("进入对话 " + title)
									goBtn.Children(func() {
										ui.Text("打开 →").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
									})
									goBtn.OnClick(func() {
										p.openSession(sess.AgentID, sess.ID)
									})
								})
							})

							// Expandable BotDeliverablesCard drawer
							if expanded {
								p.renderBotDeliverablesDrawer(pal, bot, sess)
							}
						})
				}
			})
		})
	}

	renderInspectorColumn := func() {
		// Card 1: Execution Strategy
		botCard(pal, "bot-insp-policy-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				skeuoIcon("sliders", "sliders", 14, pal.Orange)
				ui.Text("执行策略 · 权限与模型").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				cfgLink := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("前往配置")
				cfgLink.Children(func() {
					ui.Text("配置 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				cfgLink.OnClick(func() {
					p.botSubTab = "settings"
					p.bump()
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
				p.renderInspectorKV(pal, "运行环境", envLabel, "")
				p.renderInspectorKV(pal, "默认引擎", formatAgentKindLabel(bot.DefaultAgentID, agents), "")
				model := bot.DefaultModel
				if model == "" {
					model = "跟随全局默认模型"
				}
				p.renderInspectorKV(pal, "模型档位", model, "")
				p.renderInspectorKV(pal, "审批模式", formatApprovalModeLabel(bot.DefaultApprovalMode), "")
				if bot.Workspace != "" {
					p.renderInspectorKV(pal, "工作目录", shortPath(bot.Workspace), bot.Workspace)
				}
			})
		})

		// Card 2: Role Charter (AGENTS.md excerpt)
		botCard(pal, "bot-insp-agents-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				skeuoIcon("brain", "brain", 14, pal.Orange)
				ui.Text("角色宪章 · AGENTS.md").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				edLink := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("编辑宪章")
				edLink.Children(func() {
					ui.Text("编辑 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				edLink.OnClick(func() {
					p.botSubTab = "agents"
					p.bump()
				})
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
			ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text(excerpt).Style(style.FontSize(12), style.LineHeight(1.55), style.TextColor(pal.Muted))
			})
		})

		// Card 3: Loaded Skills
		botCard(pal, "bot-insp-skills-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				skeuoIcon("sparkle", "sparkle", 14, pal.Blue)
				ui.Textf("已装载技能库 · SKILLS (%d)", len(skills)).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				skLink := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("查看技能库")
				skLink.Children(func() {
					ui.Text("查看 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				skLink.OnClick(func() {
					p.botSubTab = "skills"
					p.bump()
				})
			})
			if len(skills) == 0 {
				ui.Text("工作区 .agents/skills/ 暂未装载自定义技能包。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			} else {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
					for _, sk := range skills {
						sk := sk
						pill := ui.ButtonBase().
							Key("bot-insp-skill-"+sk.Slug).
							Style(
								style.Height(26),
								style.Padding(0, 9),
								style.Radius(7),
								style.Background(pal.WellBg),
								style.BorderWidth(1),
								style.BorderColor(pal.Border),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
							).
							Label("技能 " + sk.Name)
						pill.Children(func() {
							lbl := sk.Name
							if lbl == "" {
								lbl = sk.Slug
							}
							ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
						})
						pill.OnClick(func() {
							p.botSelectedSkillSlug = sk.Slug
							p.botSubTab = "skills"
							p.bump()
						})
					}
				})
			}
		})

		// Card 4: Secret Vault Bindings Summary
		botCard(pal, "bot-insp-secrets-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6), style.Padding(0, 0, 8, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				svgIcon("approval-auto", 14, pal.Emerald)
				ui.Textf("密钥引用 · SECRET VAULT (%d)", len(bot.SecretBindings)).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				secLink := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("管理密钥")
				secLink.Children(func() {
					ui.Text("管理 →").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})
				secLink.OnClick(func() {
					p.botSubTab = "settings"
					p.bump()
				})
			})
			if len(bot.SecretBindings) == 0 {
				ui.Text("未绑定 Secret Vault 凭证（默认零明文隔离）。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			} else {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for _, b := range bot.SecretBindings {
						ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
							ui.Text(b.Alias).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Orange), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if b.AllowEnvExec {
								statusPill(pal, "L1+L2", pal.Amber, pal.AmberSoft, false)
							} else {
								statusPill(pal, "L1 零明文", pal.Emerald, pal.EmeraldSoft, false)
							}
						})
					}
				})
			}
			_ = allSecrets
		})

		// Card 5: Cross-session Quick Invocation (CLI LCD)
		if bot.Slug != "" {
			botCard(pal, "bot-insp-cli-"+bot.ID, func() {
				ui.Text("跨会话快捷调用").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink))
				cliCmd := fmt.Sprintf(`aoa bots invoke --bot %s --prompt "执行任务"`, bot.Slug)
				ui.Column().Style(style.Width(style.Fill), style.Gap(7)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
						ui.Text("@Bot:"+bot.Slug).Style(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true))
						cp1 := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("复制提及语法")
						cp1.Children(func() { svgIcon("copy", 12.5, pal.Muted) })
						cp1.OnClick(func() {
							if c != nil {
								c.WriteClipboard("@Bot:" + bot.Slug)
							}
							p.pushToast("已复制 @Bot:"+bot.Slug, state.ToastSuccess)
						})
					})
					ui.Row().Style(style.Width(style.Fill), style.Padding(9, 11), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.LCDBg)).Children(func() {
						ui.Text(cliCmd).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.LCDInk), style.Grow(1), style.MinWidth(0))
						cp2 := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("复制 CLI 命令")
						cp2.Children(func() { svgIcon("copy", 12.5, pal.LCDInk) })
						cp2.OnClick(func() {
							if c != nil {
								c.WriteClipboard(cliCmd)
							}
							p.pushToast("已复制 CLI 调用命令", state.ToastSuccess)
						})
					})
				})
			})
		}
	}

	if wideSplit {
		ui.Row().Key("bot-dispatch-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("bot-dispatch-main").Style(style.Grow(16), style.Basis(0), style.MinWidth(0), style.Gap(16)).Children(renderMainColumn)
			ui.Column().Key("bot-dispatch-inspector").Style(style.Grow(9), style.Basis(0), style.MinWidth(300), style.Gap(14)).Children(renderInspectorColumn)
		})
	} else {
		ui.Column().Key("bot-dispatch-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			renderMainColumn()
			renderInspectorColumn()
		})
	}
}

func extractBotJobID(sess api.Session, cachedJobID string) string {
	if jid := strings.TrimSpace(cachedJobID); jid != "" {
		return jid
	}
	if m := botJobIDPattern.FindString(sess.Title); m != "" {
		return m
	}
	for _, tag := range sess.Tags {
		if m := botJobIDPattern.FindString(tag); m != "" {
			return m
		}
	}
	return strings.TrimSpace(sess.ID)
}

func formatDeliverableSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	case n > 0:
		return fmt.Sprintf("%d B", n)
	default:
		return ""
	}
}

func deliverableKindIcon(kind string) (string, string) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "image":
		return "image", "图片"
	case "video":
		return "image", "视频"
	case "document", "subtitle":
		return "file", "文档"
	default:
		return "file-code", "文件"
	}
}

func (p *Page) loadBotDeliverablesAsync(botID, delivKey string, sess api.Session, force bool) {
	if p.client == nil || strings.TrimSpace(botID) == "" || strings.TrimSpace(delivKey) == "" {
		return
	}
	p.mu.Lock()
	if p.botDeliverables == nil {
		p.botDeliverables = make(map[string]api.BotJobDeliverablesResponse)
	}
	if p.botDeliverablesLoading == nil {
		p.botDeliverablesLoading = make(map[string]bool)
	}
	if p.botDeliverablesErr == nil {
		p.botDeliverablesErr = make(map[string]string)
	}
	if !force && p.botDeliverablesLoading[delivKey] {
		p.mu.Unlock()
		return
	}
	if !force {
		if _, loaded := p.botDeliverables[delivKey]; loaded && p.botDeliverablesErr[delivKey] == "" {
			p.mu.Unlock()
			return
		}
	}
	cachedJobID := p.botJobIDBySession[delivKey]
	p.botDeliverablesLoading[delivKey] = true
	delete(p.botDeliverablesErr, delivKey)
	p.mu.Unlock()
	p.notify()

	jobID := extractBotJobID(sess, cachedJobID)
	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		resp, err := p.client.ListBotJobDeliverables(ctx, botID, jobID, sess.ID, sess.AgentID)
		p.mu.Lock()
		delete(p.botDeliverablesLoading, delivKey)
		if err != nil {
			p.botDeliverablesErr[delivKey] = err.Error()
		} else {
			p.botDeliverables[delivKey] = resp
			delete(p.botDeliverablesErr, delivKey)
		}
		p.mu.Unlock()
		p.notify()
	}()
}

func (p *Page) renderBotDeliverablesDrawer(pal theme.Palette, bot api.BotSummary, sess api.Session) {
	c := ui.Current()
	delivKey := sess.AgentID + "::" + sess.ID
	p.mu.RLock()
	otherBots := make([]api.BotSummary, 0, len(p.bots))
	for _, b := range p.bots {
		if b.ID != bot.ID {
			otherBots = append(otherBots, b)
		}
	}
	resp, hasResp := p.botDeliverables[delivKey]
	loading := p.botDeliverablesLoading[delivKey]
	loadErr := p.botDeliverablesErr[delivKey]
	p.mu.RUnlock()

	ws := strings.TrimSpace(resp.OutputDir)
	if ws == "" {
		ws = sess.Workspace
	}
	if ws == "" {
		ws = bot.Workspace
	}

	ui.Column().
		Key("bot-deliverables-"+sess.ID).
		Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Background(pal.SidebarBg), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				svgIcon("folder", 13, pal.Orange)
				titleText := "会话交付产物 (Deliverables)"
				if hasResp && len(resp.Items) > 0 {
					titleText = fmt.Sprintf("会话交付产物 (%d)", len(resp.Items))
				}
				ui.Text(titleText).Style(style.FontSize(11.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
				refBtn := ui.ButtonBase().
					Key("bot-deliv-refresh-"+sess.ID).
					Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
					Label("刷新交付产物")
				refBtn.Children(func() {
					ui.Text("刷新").Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
				})
				refBtn.OnClick(func() {
					p.loadBotDeliverablesAsync(bot.ID, delivKey, sess, true)
				})
				if ws != "" {
					cp := ui.ButtonBase().Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label("复制产物目录")
					cp.Children(func() {
						ui.Text("复制目录").Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true))
					})
					cp.OnClick(func() {
						if c != nil {
							c.WriteClipboard(ws)
						}
						p.pushToast("已复制产物目录："+ws, state.ToastSuccess)
					})
				}
			})

			switch {
			case loading && !hasResp:
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Padding(4, 0)).Children(func() {
					theme.LiveSpinner(pal, 12)
					ui.Text("正在检索该任务的交付产物…").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
				})
			case loadErr != "":
				ui.Row().Style(style.Width(style.Fill), style.Padding(6, 9), style.Gap(8), style.Align(style.Center), style.Radius(6), style.Background(pal.RedSoft), style.BorderWidth(1), style.BorderColor(pal.Red)).Children(func() {
					ui.Text("加载交付产物失败："+loadErr).Style(style.FontSize(11), style.TextColor(pal.Red), style.Grow(1), style.MinWidth(0))
				})
			case hasResp && len(resp.Items) > 0:
				ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					for idx, item := range resp.Items {
						item := item
						icName, kindLabel := deliverableKindIcon(item.Kind)
						displayPath := item.RelativePath
						if displayPath == "" {
							displayPath = item.Path
						}
						sizeStr := formatDeliverableSize(item.Size)
						ui.Row().
							Key(fmt.Sprintf("bot-deliv-item-%s-%d", sess.ID, idx)).
							Style(style.Width(style.Fill), style.Padding(6, 9), style.Gap(8), style.Align(style.Center), style.Radius(6), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
							Children(func() {
								svgIcon(icName, 12.5, pal.Blue)
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
										ui.Text(item.Name).Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
										ui.Box().Style(style.Padding(0, 5), style.Radius(4), style.Background(pal.WellBg), style.NoShrink(true)).Children(func() {
											ui.Text(kindLabel).Style(style.FontSize(9.5), style.TextColor(pal.Muted), style.SingleLine(true))
										})
										if sizeStr != "" {
											ui.Text(sizeStr).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.NoShrink(true))
										}
									})
									if displayPath != "" && displayPath != item.Name {
										ui.Text(displayPath).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
									}
								})
								if copyPath := strings.TrimSpace(item.Path); copyPath != "" {
									cpItem := ui.ButtonBase().
										Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.WellBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
										Label("复制产物路径 " + item.Name)
									cpItem.Children(func() {
										ui.Text("复制路径").Style(style.FontSize(10), style.TextColor(pal.Muted), style.SingleLine(true))
									})
									cpItem.OnClick(func() {
										if c != nil {
											c.WriteClipboard(copyPath)
										}
										p.pushToast("已复制产物路径："+item.Name, state.ToastSuccess)
									})
								}
								if rawURL := strings.TrimSpace(item.RawURL); rawURL != "" {
									openItem := ui.ButtonBase().
										Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
										Label("打开产物 " + item.Name)
									openItem.Children(func() {
										ui.Text("打开").Style(style.FontSize(10), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
									})
									openItem.OnClick(func() {
										target := rawURL
										if p.client != nil && strings.HasPrefix(target, "/") {
											if base, _ := p.client.Endpoint(); strings.TrimSpace(base) != "" {
												target = strings.TrimRight(base, "/") + target
											}
										}
										_ = bridge.OpenExternal(target, c)
									})
								}
							})
					}
				})
			default:
				ui.Text("该会话暂未发现可展示的交付产物文件。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
			}

			if len(otherBots) > 0 {
				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Text("接力给其他 Bot:").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted))
					limit := len(otherBots)
					if limit > 3 {
						limit = 3
					}
					for _, ob := range otherBots[:limit] {
						ob := ob
						relay := ui.ButtonBase().
							Key("bot-relay-"+sess.ID+"-"+ob.ID).
							Style(style.Height(22), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Radius(99), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange), style.Cursor(style.CursorPointer)).
							Label("接力给 " + ob.Name)
						relay.Children(func() {
							svgIcon("handoff", 11, pal.Orange)
							ui.Text(ob.Name).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
						})
						relay.OnClick(func() {
							delivSummary := ws
							if hasResp && len(resp.Items) > 0 {
								var names []string
								for _, it := range resp.Items {
									if it.RelativePath != "" {
										names = append(names, it.RelativePath)
									} else if it.Name != "" {
										names = append(names, it.Name)
									}
								}
								if len(names) > 0 {
									delivSummary = ws + "；产物：" + strings.Join(names, ", ")
								}
							}
							p.setStrField("bot-invoke-input", &p.botInvokePrompt, fmt.Sprintf("请承接来自 @%s 会话「%s」的交付产物（工作区：%s），继续下一阶段审查与交付。", bot.Slug, sess.Title, delivSummary))
							p.selectBot(ob.ID)
							p.pushToast("已将上下文填入「"+ob.Name+"」派单台", state.ToastInfo)
						})
					}
				})
			}
		})
}

func (p *Page) renderInspectorKV(pal theme.Palette, k, v, tip string) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		ui.Text(k).Style(style.FontSize(12), style.TextColor(pal.Subtle), style.NoShrink(true))
		valEl := ui.Text(v).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.TextAlign(style.End), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
		if tip != "" {
			valEl.Tooltip(tip)
		}
	})
}

func (p *Page) renderBotAgentsTab(
	pal theme.Palette,
	bot api.BotSummary,
	docs api.BotDocsResponse,
	hasDocs, docsLoading bool,
	busy string,
	wideSplit bool,
) {
	draftSig := p.strSig("bot-agents-md-editor", &p.botAgentsDraft)

	renderEditorCard := func() {
		botCard(pal, "bot-persona-card-"+bot.ID, func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Wrap(true)).Children(func() {
				skeuoIcon("brain", "brain", 16, pal.Orange)
				ui.Text("人设与提示词 (AGENTS.md)").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
				if hasDocs && docs.AgentsMDPath != "" {
					ui.Text(shortPath(docs.AgentsMDPath)).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true))
				}
				ui.Box().Style(style.Grow(1))
				if docsLoading {
					theme.LiveSpinner(pal, 13)
				}

				ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					edAttrs := []style.Attr{style.Height(24), style.Padding(0, 9), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)}
					if !p.botAgentsPreview {
						edAttrs = append(edAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
					}
					edBtn := ui.ButtonBase().Key("bot-persona-edit-mode").Style(edAttrs...).Label("编辑人设")
					edBtn.Children(func() {
						ui.Text("编辑").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
					})
					edBtn.OnClick(func() {
						p.botAgentsPreview = false
						p.bump()
					})

					pvAttrs := []style.Attr{style.Height(24), style.Padding(0, 9), style.Radius(5), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)}
					if p.botAgentsPreview {
						pvAttrs = append(pvAttrs, style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.BorderStrong))
					}
					pvBtn := ui.ButtonBase().Key("bot-persona-preview-mode").Style(pvAttrs...).Label("预览人设")
					pvBtn.Children(func() {
						ui.Text("预览").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
					})
					pvBtn.OnClick(func() {
						p.botAgentsPreview = true
						p.bump()
					})
				})

				saveBtn := primaryBtn(pal, "bot-save-agents-md", "check", "保存人设", busy == "save-docs")
				saveBtn.OnClick(func() {
					p.saveBotAgentsMD(bot.ID, p.botAgentsDraft)
				})
			})

			if p.botAgentsPreview {
				src := strings.TrimSpace(p.botAgentsDraft)
				if src == "" {
					src = "_暂无 AGENTS.md 人设内容_"
				}
				ui.Box().Style(style.Width(style.Fill), style.Padding(14, 16), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					markdown.View(src, &p.mdOpts).Style(style.Width(style.Fill))
				})
			} else {
				p.braunTextArea(pal, "bot-agents-md-editor", "", "# 角色定位\n描述该专才机器人的核心职责、输入规范、交付验收标准与安全操作边界…", &p.botAgentsDraft, 280, 440, true)
			}
		})
	}

	renderAssistantCard := func() {
		botCard(pal, "bot-agents-checker-"+bot.ID, func() {
			ui.Dynamic(func() {
				draft := draftSig.Get()
				checks := []struct {
					Label string
					OK    bool
					Hint  string
					Snip  string
				}{
					{"角色定位", strings.Contains(draft, "角色") || strings.Contains(strings.ToLower(draft), "role") || strings.Contains(draft, "#"), "明确职责与专业领域", "\n\n## 角色定位\n你是专注该工作区的资深专家，负责高质量交付。\n"},
					{"工作流程", strings.Contains(draft, "流程") || strings.Contains(draft, "步骤") || strings.Contains(strings.ToLower(draft), "workflow"), "约定阅读代码与执行顺序", "\n\n## 工作流程\n1. 先读取相关代码与测试\n2. 提出清晰改动方案\n3. 运行验证并汇报结果\n"},
					{"交付标准", strings.Contains(draft, "交付") || strings.Contains(draft, "标准") || strings.Contains(strings.ToLower(draft), "deliver"), "明确产出物格式与验收", "\n\n## 交付标准\n- 所有改动须附带验证命令与结果摘要。\n"},
					{"安全边界", strings.Contains(draft, "边界") || strings.Contains(draft, "禁止") || strings.Contains(strings.ToLower(draft), "boundary"), "禁止越权或破坏性操作", "\n\n## 安全边界\n- 严禁未经确认执行破坏性命令或泄露凭据。\n"},
				}
				okCount := 0
				for _, chk := range checks {
					if chk.OK {
						okCount++
					}
				}

				ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
						skeuoIcon("sparkle", "sparkle", 15, pal.Orange)
						ui.Text("AI 规范检查助手").Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
						fg, bg := pal.Amber, pal.AmberSoft
						if okCount == len(checks) {
							fg, bg = pal.Emerald, pal.EmeraldSoft
						}
						statusPill(pal, fmt.Sprintf("%d / %d", okCount, len(checks)), fg, bg, false)
					})
					ui.Text("清晰的 AGENTS.md 可显著提升专才 Bot 在长会话和群聊接力中的稳定度。").Style(style.FontSize(11.5), style.TextColor(pal.Muted))

					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						for _, chk := range checks {
							chk := chk
							ui.Row().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
								if chk.OK {
									svgIcon("check-circle", 14, pal.Emerald)
								} else {
									svgIcon("info", 14, pal.Subtle)
								}
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Text(chk.Label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
									ui.Text(chk.Hint).Style(style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
								})
								if !chk.OK {
									add := ui.ButtonBase().
										Key("bot-chk-add-"+chk.Label).
										Style(style.Height(22), style.Padding(0, 7), style.Radius(5), style.Background(pal.OrangeSoft), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
										Label("补全 " + chk.Label)
									add.Children(func() {
										ui.Text("+ 补全").Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
									})
									add.OnClick(func() {
										next := strings.TrimRight(p.botAgentsDraft, "\n") + chk.Snip
										p.setStrField("bot-agents-md-editor", &p.botAgentsDraft, next)
										if p.botAgentsPreview {
											p.botAgentsPreview = false
											p.bump()
										}
									})
								}
							})
						}
					})
				})
			})
		})
	}

	if wideSplit {
		ui.Row().Key("bot-agents-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("bot-agents-editor-col").Style(style.Grow(16), style.Basis(0), style.MinWidth(0)).Children(renderEditorCard)
			ui.Column().Key("bot-agents-checker-col").Style(style.Grow(9), style.Basis(0), style.MinWidth(280)).Children(renderAssistantCard)
		})
	} else {
		ui.Column().Key("bot-agents-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			renderEditorCard()
			renderAssistantCard()
		})
	}
}

func (p *Page) renderBotSkillsTab(pal theme.Palette, bot api.BotSummary, skills []api.BotSkillSummary, wideSplit bool) {
	if len(skills) == 0 {
		botCard(pal, "bot-skills-empty-"+bot.ID, func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(32, 16), style.Gap(8), style.Align(style.Center)).Children(func() {
				skeuoIcon("sparkle", "sparkle", 28, pal.Subtle)
				ui.Text("工作区暂未发现已装载技能 (Skills)").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
				ui.Text("在工作区 .agents/skills/<skill-name>/SKILL.md 中添加技能规范后，该专才 Bot 将自动加载并在派单时按需调用。").
					Style(style.FontSize(12), style.TextColor(pal.Muted), style.MaxWidth(480))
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
		botCard(pal, "bot-skills-list-"+bot.ID, func() {
			ui.Textf("工作区技能库 (%d)", len(skills)).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink))
			for _, sk := range skills {
				sk := sk
				sel := activeSkill != nil && activeSkill.Slug == sk.Slug
				rowAttrs := []style.Attr{
					style.Width(style.Fill),
					style.Direction(style.Vertical),
					style.Align(style.Start),
					style.Padding(10, 11),
					style.Gap(3),
					style.Radius(8),
					style.Cursor(style.CursorPointer),
				}
				if sel {
					rowAttrs = append(rowAttrs, style.Background(pal.SelectedBg), style.BorderWidth(1.5), style.BorderColor(pal.Orange))
				} else {
					rowAttrs = append(rowAttrs,
						style.Background(pal.CanvasBg),
						style.BorderWidth(1),
						style.BorderColor(pal.Border),
						style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
					)
				}
				row := ui.ButtonBase().
					Key("bot-skill-row-" + sk.Slug).
					Style(rowAttrs...).
					Label("查看技能 " + sk.Slug)
				row.Children(func() {
					name := sk.Name
					if name == "" {
						name = sk.Slug
					}
					ui.Text(name).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
					ui.Text(sk.Slug).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Subtle), style.SingleLine(true))
				})
				row.OnClick(func() {
					p.botSelectedSkillSlug = sk.Slug
					p.bump()
				})
			}
		})
	}

	renderSkillDetail := func() {
		botCard(pal, "bot-skill-detail-"+activeSkill.Slug, func() {
			name := activeSkill.Name
			if name == "" {
				name = activeSkill.Slug
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(0, 0, 10, 0), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				skeuoIcon("sparkle", "sparkle", 18, pal.Orange)
				ui.Text(name).Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
				ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(pal.WellBg)).Children(func() {
					ui.Text(activeSkill.Slug).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true))
				})
			})
			if activeSkill.Path != "" {
				ui.Box().Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					ui.Text(activeSkill.Path).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted)).Selectable()
				})
			}
			desc := activeSkill.Description
			if desc == "" {
				desc = "已挂载到当前专才 Bot 工作区的技能规范。"
			}
			ui.Text(desc).Style(style.FontSize(13), style.LineHeight(1.65), style.TextColor(pal.Ink))
		})
	}

	if wideSplit {
		ui.Row().Key("bot-skills-grid").Style(style.Width(style.Fill), style.Gap(20), style.Align(style.Start)).Children(func() {
			ui.Column().Key("bot-skills-list-col").Style(style.Width(280), style.NoShrink(true)).Children(renderSkillList)
			ui.Column().Key("bot-skills-detail-col").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(renderSkillDetail)
		})
	} else {
		ui.Column().Key("bot-skills-grid").Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
			renderSkillList()
			renderSkillDetail()
		})
	}
}

func (p *Page) renderBotSettingsTab(

	pal theme.Palette,
	bot api.BotSummary,
	secrets []api.SecretView,
	shares []api.BotShareBrief,
	agents map[string]api.Agent,
	busy string,
) {
	// 1. Basic Profile Card
	botCard(pal, "bot-profile-card-"+bot.ID, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			skeuoIcon("sliders", "sliders", 16, pal.Orange)
			ui.Text("基础配置与执行策略").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Box().Style(style.Grow(1))
			saveProfile := primaryBtn(pal, "bot-save-profile", "check", "保存配置", busy != "")
			saveProfile.OnClick(func() {
				p.updateBotProfile(bot.ID)
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(200)).Children(func() {
				p.braunTextField(pal, "bot-edit-name", "机器人名称", "例如：代码评审专员", &p.botEditName, false)
			})
			ui.Box().Style(style.Width(200)).Children(func() {
				p.braunTextField(pal, "bot-edit-slug", "调用标识 (@slug)", "reviewer", &p.botEditSlug, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(180)).Children(func() {
				p.braunTextField(pal, "bot-edit-agent", "默认 Agent ID", "codex-local", &p.botEditAgentID, false)
			})
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true)).Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(240)).Children(func() {
				p.braunTextField(pal, "bot-edit-workspace", "工作区路径", "/workspace/project", &p.botEditWorkspace, false)
			})
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(240)).Children(func() {
				p.braunTextField(pal, "bot-edit-desc", "职责简介", "一句话说明该专才机器人的分工", &p.botEditDesc, false)
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			ui.Text("审批模式:").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted))
			for _, m := range []struct{ ID, Label string }{
				{"", "默认策略"},
				{"on-request", "高风险前审批"},
				{"auto", "全自动执行"},
				{"read-only", "只读审查"},
			} {
				m := m
				sel := strings.EqualFold(strings.TrimSpace(p.botEditApprovalMode), m.ID)
				mbBg, mbBorder := pal.CanvasBg, pal.Border
				if sel {
					mbBg, mbBorder = pal.OrangeSoft, pal.Orange
				}
				mb := ui.ButtonBase().
					Key("bot-approval-"+m.ID).
					Style(style.Height(26), style.Padding(0, 10), style.Radius(7), style.Background(mbBg), style.BorderWidth(1), style.BorderColor(mbBorder), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
					Label("审批模式 " + m.Label)
				mb.Children(func() {
					fg := pal.Muted
					if sel {
						fg = pal.Orange
					}
					ui.Text(m.Label).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
				})
				mb.OnClick(func() {
					p.botEditApprovalMode = m.ID
					p.bump()
				})
			}
			ui.Box().Style(style.Width(8))
			braunTogglePill(pal, "bot-edit-office-mode", "办公场景模式", p.botEditOfficeMode, func() {
				p.botEditOfficeMode = !p.botEditOfficeMode
				p.bump()
			})
		})
	})

	// 2. Agent Configs Editor (1:1 BotAgentConfigsEditor.tsx)
	botCard(pal, "bot-agent-configs-"+bot.ID, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			svgIcon("cpu", 15, pal.Blue)
			ui.Text("绑定引擎与模型配置 (Agent Configs)").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Box().Style(style.Grow(1))
			ui.Text("派单台可在以下引擎间一键切换").Style(style.FontSize(11), style.TextColor(pal.Subtle))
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
			ui.Text("当前使用系统默认 Agent 配置。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
		} else {
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Wrap(true)).Children(func() {
				for i, cfg := range configs {
					ui.Column().
						Key(fmt.Sprintf("bot-ac-%d-%s", i, cfg.AgentID)).
						Style(style.Width(260), style.Padding(10, 12), style.Gap(5), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(7), style.Align(style.Center)).Children(func() {
								agentAvatar(agentKindKey(cfg.AgentID, agents), pal.Dark, 20, pal.Orange)
								ui.Text(formatAgentKindLabel(cfg.AgentID, agents)).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.SingleLine(true))
								if cfg.IsDefault || i == 0 {
									statusPill(pal, fmt.Sprintf("#%d 默认", i+1), pal.Orange, pal.OrangeSoft, false)
								} else {
									statusPill(pal, fmt.Sprintf("#%d", i+1), pal.Muted, pal.WellBg, false)
								}
							})
							modelStr := cfg.Model
							if modelStr == "" {
								modelStr = "默认模型"
							}
							if cfg.Effort != "" {
								modelStr += " · " + cfg.Effort
							}
							ui.Text(modelStr).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
						})
				}
			})
		}
	})

	// 3. Secret Vault Bindings (1:1 BotSecretBindingsSection.tsx)
	p.renderBotSecretsCard(pal, bot, secrets, busy)

	// 4. Tailcat Active Shares + Danger Zone
	botCard(pal, "bot-shares-and-danger-"+bot.ID, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			svgIcon("external-link", 14.5, pal.Violet)
			ui.Textf("Tailcat 临时分享外链 (%d)", len(shares)).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Box().Style(style.Grow(1))
			shareBtn := keycapBtn(pal, "bot-create-share", "external-link", "创建外链", "生成 Tailcat 临时分享链接", busy != "")
			shareBtn.OnClick(func() {
				p.createBotShare(bot.ID)
			})
		})

		if len(shares) == 0 {
			ui.Text("当前无活跃外链分享。点击「创建外链」可生成只读或临时访客访问地址。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				for _, sh := range shares {
					sh := sh
					ui.Row().
						Key("bot-share-"+sh.ID).
						Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Children(func() {
							svgIcon("external-link", 13, pal.Blue)
							urlStr := sh.PublicURL
							if urlStr == "" {
								urlStr = sh.ID
							}
							ui.Text(urlStr).Style(style.Font("monospace"), style.FontSize(11.5), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
							if sh.VisitCount > 0 {
								ui.Textf("%d 访问", sh.VisitCount).Style(style.FontSize(11), style.TextColor(pal.Subtle), style.SingleLine(true))
							}
							revoke := dangerBtn(pal, "bot-share-del-"+sh.ID, "x", "撤销", busy != "")
							revoke.Label("撤销分享 " + sh.ID)
							revoke.OnClick(func() {
								p.deleteBotShare(bot.ID, sh.ID)
							})
						})
				}
			})
		}

		// Danger Zone divider
		ui.Row().
			Style(style.Width(style.Fill), style.Padding(12, 0, 0, 0), style.Gap(10), style.Align(style.Center), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
			Children(func() {
				ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
					ui.Text("危险操作 · 删除专才机器人").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Red))
					ui.Text("移除该 Bot 配置并自动解除其 Secret Vault 密钥授权（工作区代码文件不会被删除）。").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
				})
				delBtn := dangerBtn(pal, "bot-delete-trigger-"+bot.ID, "trash", "删除机器人", busy != "")
				delBtn.OnClick(func() {
					p.botDeleteConfirmID = bot.ID
					p.botDeleteConfirmName = bot.Name
					p.setBotDeleteConfirmOpen(true)
				})
			})
	})
}

func (p *Page) renderBotSecretsCard(pal theme.Palette, bot api.BotSummary, allSecrets []api.SecretView, busy string) {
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

	botCard(pal, "bot-secrets-card-"+bot.ID, func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
			svgIcon("approval-auto", 15, pal.Emerald)
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text("Secret Vault 密钥绑定（零明文安全授权）").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
				ui.Text("默认采用 L1 零明文代理 / 短期令牌代换，真实密钥永不暴露给 Agent 进程。").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
			})
			statusPill(pal, fmt.Sprintf("已授权 %d 项", len(bot.SecretBindings)), pal.Emerald, pal.EmeraldSoft, false)
		})

		if len(bot.SecretBindings) == 0 {
			ui.Box().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
				ui.Text("当前机器人尚未绑定任何密钥。可在下方从 Secret Vault 中选择凭证进行零明文授权。").Style(style.FontSize(12), style.TextColor(pal.Subtle))
			})
		} else {
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				for _, binding := range bot.SecretBindings {
					binding := binding
					sec, exists := secretByID[binding.SecretID]
					name := binding.SecretID
					if exists && sec.Name != "" {
						name = sec.Name
					}
					ui.Column().
						Key("bot-secret-binding-"+binding.SecretID).
						Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(6), style.Radius(9), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
						Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
								ui.Text(name).Style(style.FontSize(13), style.FontWeight(650), style.TextColor(pal.Ink))
								ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.WellBg)).Children(func() {
									ui.Text(binding.Alias).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Orange), style.SingleLine(true))
								})
								if binding.AllowEnvExec {
									statusPill(pal, "L1 零明文 + L2 受控子进程", pal.Amber, pal.AmberSoft, false)
								} else {
									statusPill(pal, "L1 零明文代理", pal.Emerald, pal.EmeraldSoft, false)
								}
								if exists && !sec.Enabled {
									statusPill(pal, "密钥已停用", pal.Red, pal.RedSoft, false)
								}
								ui.Box().Style(style.Grow(1))

								braunTogglePill(pal, "bot-secret-l2-"+binding.SecretID, "L2 子进程注入", binding.AllowEnvExec, func() {
									p.toggleBotSecretEnvExec(bot, binding)
								})
								unbindBtn := dangerBtn(pal, "bot-secret-unbind-"+binding.SecretID, "trash", "取消绑定", busy != "")
								unbindBtn.Label("取消绑定 " + binding.Alias)
								unbindBtn.OnClick(func() {
									p.unbindBotSecret(bot, binding.SecretID, binding.Alias)
								})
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
									ui.Text(strings.Join(parts, " · ")).Style(style.FontSize(11.5), style.TextColor(pal.Muted))
								}
							}
						})
				}
			})
		}

		if len(unbound) > 0 {
			ui.Column().
				Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(9), style.Background(pal.SidebarBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
				Children(func() {
					ui.Text("新增零明文密钥授权").Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
					ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
						for _, s := range unbound {
							s := s
							sel := p.botBindSecretID == s.ID
							pBg, pBorder := pal.CardBg, pal.Border
							if sel {
								pBg, pBorder = pal.OrangeSoft, pal.Orange
							}
							pill := ui.ButtonBase().
								Key("bot-pick-secret-"+s.ID).
								Style(style.Height(28), style.Padding(0, 10), style.Gap(5), style.Align(style.Center), style.Radius(7), style.Background(pBg), style.BorderWidth(1), style.BorderColor(pBorder), style.Cursor(style.CursorPointer)).
								Label("选择密钥 " + s.Name)
							pill.Children(func() {
								fg := pal.Ink
								if sel {
									fg = pal.Orange
								}
								ui.Textf("%s (%s)", s.Name, s.Slug).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
							})
							pill.OnClick(func() {
								p.botBindSecretID = s.ID
								p.bump()
							})
						}
					})

					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End), style.Wrap(true)).Children(func() {
						ui.Box().Style(style.Grow(1), style.MinWidth(180)).Children(func() {
							placeholder := "默认使用密钥 slug"
							if s, ok := secretByID[p.botBindSecretID]; ok && s.Slug != "" {
								placeholder = s.Slug
							}
							p.braunTextField(pal, "bot-bind-alias-input", "引用别名（可选）", placeholder, &p.botBindAlias, false)
						})
						braunTogglePill(pal, "bot-bind-allow-l2", "允许 L2 注入", p.botBindAllowEnvExec, func() {
							p.botBindAllowEnvExec = !p.botBindAllowEnvExec
							p.bump()
						})
						bindBtn := primaryBtn(pal, "bot-bind-secret-submit", "plus", "绑定密钥", busy != "" || p.botBindSecretID == "")
						bindBtn.OnClick(func() {
							p.bindBotSecret(bot, secretByID[p.botBindSecretID])
						})
					})
				})
		} else if len(allSecrets) == 0 {
			ui.Text("Secret Vault 暂无已配置密钥，可前往设置 → 密钥管理添加凭证。").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
		}
	})
}

func (p *Page) openCreateBotModal(agents map[string]api.Agent) {
	p.botCreateEpoch++
	ep := p.botCreateEpoch
	p.setStrField(fmt.Sprintf("bot-create-name-%d", ep), &p.botCreateName, "")
	p.setStrField(fmt.Sprintf("bot-create-slug-%d", ep), &p.botCreateSlug, "")
	p.setStrField(fmt.Sprintf("bot-create-ws-%d", ep), &p.botCreateWorkspace, "")
	p.setStrField(fmt.Sprintf("bot-create-desc-%d", ep), &p.botCreateDesc, "")
	p.botCreateIcon = "bot"
	p.setStrField(fmt.Sprintf("bot-create-agentsmd-%d", ep), &p.botCreateAgentsMD, "")
	defaultAgent := ""
	for id := range agents {
		defaultAgent = id
		break
	}
	p.setStrField(fmt.Sprintf("bot-create-agent-%d", ep), &p.botCreateAgentID, defaultAgent)
	p.setBotCreateOpen(true)
}

func (p *Page) renderCreateBotModal() {
	p.initSignals()
	c := ui.Current()

	ui.DialogBase(p.botCreateOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(theme.ColorOverlayBackdrop))
		panel.Style(
			style.Width(520),
			style.Padding(20),
			style.Gap(12),
			style.Radius(14),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorBorderStrong),
		)

		ui.Dynamic(func() {
			p.localRev().Track()
			pal := theme.For(p.trackDark(c))
			nameKey := fmt.Sprintf("bot-create-name-%d", p.botCreateEpoch)
			nameSig := p.strSig(nameKey, &p.botCreateName)

			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
					skeuoIcon("bot", "bot", 20, pal.Orange)
					ui.Text("新建专才机器人").Style(style.FontSize(15.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
					closeBtn := ui.ButtonBase().Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).Label("关闭新建机器人弹窗")
					closeBtn.Children(func() { svgIcon("x", 13, pal.Muted) })
					closeBtn.OnClick(func() {
						p.setBotCreateOpen(false)
					})
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Grow(1)).Children(func() {
						p.braunTextField(pal, nameKey, "机器人名称 *", "例如：PR 评审官", &p.botCreateName, false)
					})
					ui.Box().Style(style.Width(160)).Children(func() {
						p.braunTextField(pal, fmt.Sprintf("bot-create-slug-%d", p.botCreateEpoch), "Slug（可选）", "reviewer", &p.botCreateSlug, false)
					})
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Grow(1)).Children(func() {
						p.braunTextField(pal, fmt.Sprintf("bot-create-ws-%d", p.botCreateEpoch), "工作区路径", "/workspace/repo", &p.botCreateWorkspace, false)
					})
					ui.Box().Style(style.Width(180)).Children(func() {
						p.braunTextField(pal, fmt.Sprintf("bot-create-agent-%d", p.botCreateEpoch), "默认 Agent", "codex-local", &p.botCreateAgentID, false)
					})
				})

				p.braunTextField(pal, fmt.Sprintf("bot-create-desc-%d", p.botCreateEpoch), "职责描述", "说明该机器人擅长的专业领域", &p.botCreateDesc, false)

				ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
					ui.Text("图标风格").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Muted))
					ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
						for _, ic := range botIconChoices {
							ic := ic
							sel := p.botCreateIcon == ic.ID
							icBg, icBorder := pal.CanvasBg, pal.Border
							if sel {
								icBg, icBorder = pal.OrangeSoft, pal.Orange
							}
							btn := ui.ButtonBase().
								Key("bot-icon-"+ic.ID).
								Style(style.Height(26), style.Padding(0, 8), style.Gap(4), style.Align(style.Center), style.Radius(6), style.Background(icBg), style.BorderWidth(1), style.BorderColor(icBorder), style.Cursor(style.CursorPointer)).
								Label("图标 " + ic.Label)
							btn.Children(func() {
								fg := pal.Muted
								if sel {
									fg = pal.Orange
								}
								svgIcon(ic.SVG, 12, fg)
								ui.Text(ic.Label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
							})
							btn.OnClick(func() {
								p.botCreateIcon = ic.ID
								p.bump()
							})
						}
					})
				})

				p.braunTextArea(pal, fmt.Sprintf("bot-create-agentsmd-%d", p.botCreateEpoch), "初始人设 AGENTS.md（可选）", "# 角色定位\n你是一位专注工程质量的专家…", &p.botCreateAgentsMD, 64, 120, true)

				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
					cancelBtn := keycapBtn(pal, "bot-create-cancel", "", "取消", "取消新建机器人", false)
					cancelBtn.OnClick(func() {
						p.setBotCreateOpen(false)
					})
					ui.Dynamic(func() {
						nameVal := nameSig.Get()
						submitBtn := primaryBtn(pal, "bot-create-submit", "check", "确认创建", strings.TrimSpace(nameVal) == "")
						submitBtn.OnClick(func() {
							p.submitCreateBot()
						})
					})
				})
			})
		})
	})
}

func (p *Page) renderDeleteBotConfirmModal() {
	p.initSignals()
	c := ui.Current()

	ui.DialogBase(p.botDeleteConfirmOpenSig, func(backdrop, panel ui.Element) {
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
					ui.Text("确认删除机器人").Style(style.FontSize(15), style.FontWeight(700), style.TextColor(pal.Ink))
				})
				ui.Textf("确定要删除专才机器人「%s」吗？该操作将解除其 Secret Vault 授权并移除配置，且不可撤销。", p.botDeleteConfirmName).
					Style(style.FontSize(12.5), style.TextColor(pal.Muted))

				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
					cancelBtn := keycapBtn(pal, "bot-delete-cancel", "", "取消", "取消删除", false)
					cancelBtn.OnClick(func() {
						p.setBotDeleteConfirmOpen(false)
					})
					confirmBtn := dangerBtn(pal, "bot-delete-confirm", "trash", "确认删除", false)
					confirmBtn.OnClick(func() {
						id := p.botDeleteConfirmID
						p.setBotDeleteConfirmOpen(false)
						p.deleteBot(id)
					})
				})
			})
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
	p.setBotCreateOpen(false)

	if p.client == nil {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "create"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
	}()
}

func (p *Page) saveBotAgentsMD(botID, content string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "save-docs"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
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
	p.setStrField("bot-bind-alias-input", &p.botBindAlias, "")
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
	p.bump()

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
					if updated.ID != "" {
						p.bots[i] = updated
					} else {
						updated.ID = botID
						p.bots[i] = mergeBotPatch(p.bots[i], updated, patch)
					}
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
		p.notify()
	}()
}

func mergeBotPatch(orig, patched api.BotSummary, patch map[string]any) api.BotSummary {
	out := orig
	if patched.Name != "" {
		out.Name = patched.Name
	} else if v, ok := patch["name"].(string); ok {
		out.Name = v
	}
	if patched.Slug != "" {
		out.Slug = patched.Slug
	} else if v, ok := patch["slug"].(string); ok {
		out.Slug = v
	}
	if patched.Description != "" {
		out.Description = patched.Description
	} else if v, ok := patch["description"].(string); ok {
		out.Description = v
	}
	if patched.Workspace != "" {
		out.Workspace = patched.Workspace
	} else if v, ok := patch["workspace"].(string); ok {
		out.Workspace = v
	}
	if patched.DefaultAgentID != "" {
		out.DefaultAgentID = patched.DefaultAgentID
	} else if v, ok := patch["default_agent_id"].(string); ok {
		out.DefaultAgentID = v
	}
	if patched.DefaultApprovalMode != "" {
		out.DefaultApprovalMode = patched.DefaultApprovalMode
	} else if v, ok := patch["default_approval_mode"].(string); ok {
		out.DefaultApprovalMode = v
	}
	if v, ok := patch["office_mode"].(bool); ok {
		out.OfficeMode = v
	} else if patched.OfficeMode {
		out.OfficeMode = patched.OfficeMode
	}
	if patched.SecretBindings != nil {
		out.SecretBindings = patched.SecretBindings
	}
	return out
}

func extractInvokeSession(res map[string]any, fallbackAgentID string) (sessionID, agentID, jobID string) {
	if res == nil {
		return "", fallbackAgentID, ""
	}
	jobID, _ = res["job_id"].(string)
	if sessMap, ok := res["session"].(map[string]any); ok && sessMap != nil {
		sessionID, _ = sessMap["id"].(string)
		agentID, _ = sessMap["agent_id"].(string)
	}
	if strings.TrimSpace(sessionID) == "" {
		sessionID, _ = res["session_id"].(string)
	}
	if strings.TrimSpace(agentID) == "" {
		agentID, _ = res["agent_id"].(string)
	}
	sessionID = strings.TrimSpace(sessionID)
	agentID = strings.TrimSpace(agentID)
	jobID = strings.TrimSpace(jobID)
	if agentID == "" {
		agentID = strings.TrimSpace(fallbackAgentID)
	}
	return sessionID, agentID, jobID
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
	openAfter := p.botOpenAfterDispatch

	p.mu.Lock()
	p.botActionBusy = "invoke"
	p.mu.Unlock()
	p.bump()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		res, err := p.client.InvokeBot(ctx, bot.ID, api.InvokeBotRequest{
			Title:   title,
			Prompt:  prompt,
			AgentID: agentID,
		})
		var sid, aid, jobID string
		if err == nil {
			sid, aid, jobID = extractInvokeSession(res, agentID)
		}
		p.mu.Lock()
		p.botActionBusy = ""
		if err == nil {
			p.botClearInvokePend = true
			if sid != "" {
				p.lastInvokeSession = sid
				p.lastInvokeAgent = aid
				if jobID != "" {
					if p.botJobIDBySession == nil {
						p.botJobIDBySession = make(map[string]string)
					}
					p.botJobIDBySession[api.ScopeKey(aid, sid)] = jobID
				}
			}
		}
		p.mu.Unlock()
		if err != nil {
			p.pushToast("派发任务失败："+err.Error(), state.ToastError)
		} else {
			p.pushToast("已向机器人派发新任务", state.ToastSuccess)
			if openAfter && sid != "" {
				p.openSession(aid, sid)
			}
		}
		p.notify()
	}()
}

func (p *Page) createBotShare(botID string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "share"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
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
		p.notify()
	}()
}

func (p *Page) deleteBot(botID string) {
	if p.client == nil || botID == "" {
		return
	}
	p.mu.Lock()
	p.botActionBusy = "delete"
	p.mu.Unlock()
	p.bump()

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
		p.notify()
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
