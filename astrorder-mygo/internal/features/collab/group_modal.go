package collab

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

type groupMemberDraft struct {
	Key             string
	ID              string
	AgentID         string
	MachineID       string
	Name            string
	Alias           string
	Role            string
	Workspace       string
	ModelKey        string // JSON ["provider","model"] or "" for runtime default
	Effort          string // "" | low | medium | high | xhigh | max
	Approval        string // manual | auto | full_access
	SourceSessionID string
	ForkSessionID   string
	Locked          bool
	SourceBotID     string
}

type groupAgentOptionState struct {
	Loading         bool
	Sessions        []api.Session
	Models          []api.ModelChoice
	DefaultModelKey string
	DefaultEffort   string
	Error           string
}

type groupSelectOption struct {
	Value string
	Label string
}

var groupReasoningEfforts = []groupSelectOption{
	{Value: "", Label: "运行时默认"},
	{Value: "low", Label: "低"},
	{Value: "medium", Label: "中"},
	{Value: "high", Label: "高"},
	{Value: "xhigh", Label: "超高"},
	{Value: "max", Label: "最高"},
}

func isGroupAntigravityKind(kind string) bool {
	k := strings.ToLower(strings.TrimSpace(kind))
	return k == "antigravity" || k == "antigravity-ssh"
}

func groupMachineLabel(conn string) string {
	c := strings.TrimSpace(conn)
	if c == "" || c == "local" {
		return "本机"
	}
	if strings.HasPrefix(c, "ssh-") {
		return "SSH " + strings.TrimPrefix(c, "ssh-")
	}
	return c
}

func encodeModelKey(provider, model string) string {
	p := strings.TrimSpace(provider)
	m := strings.TrimSpace(model)
	if p == "" || m == "" {
		return ""
	}
	b, _ := json.Marshal([2]string{p, m})
	return string(b)
}

func decodeModelKey(key string) (string, string) {
	if strings.TrimSpace(key) == "" {
		return "", ""
	}
	var pair [2]string
	if err := json.Unmarshal([]byte(key), &pair); err != nil {
		return "", ""
	}
	return strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
}

func nextGroupMemberID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "member-" + hex.EncodeToString(b[:])
}

func sanitizeAliasBase(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "Agent"
	}
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if unicode.IsSpace(r) || r == '@' {
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteRune(r)
		prevDash = false
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "Agent"
	}
	return out
}

func uniqueGroupAlias(base string, existing []groupMemberDraft) string {
	clean := sanitizeAliasBase(base)
	used := make(map[string]bool, len(existing))
	for _, m := range existing {
		if a := strings.ToLower(strings.TrimSpace(m.Alias)); a != "" {
			used[a] = true
		}
	}
	if !used[strings.ToLower(clean)] && strings.ToLower(clean) != "all" && clean != "所有人" {
		return clean
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s-%d", clean, i)
		if !used[strings.ToLower(cand)] {
			return cand
		}
	}
}

func hasAliasInvalidChars(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || r == '@' {
			return true
		}
	}
	return false
}

func ptrStrVal(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

func strPtrOrNil(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}

func (p *Page) openCreateGroupModal() {
	p.groupCreateEditingID = ""
	p.groupCreateName = ""
	p.groupCreateDesc = ""
	p.groupCreateMaxHops = "10"
	p.groupCreateDrafts = nil
	p.groupCreateError = ""
	p.groupPendingSeedKeys = make(map[string]string)
	p.mu.Lock()
	p.groupCreateBusy = false
	p.groupCreateClosePend = false
	p.groupCreateAsyncErr = ""
	p.groupAgentOptions = make(map[string]*groupAgentOptionState)
	botsLoaded := p.botsLoaded
	p.mu.Unlock()
	if !botsLoaded {
		p.loadBots(false)
	}
	p.groupCreateEpoch++
	p.groupCreateOpen = true
}

func (p *Page) openEditGroupModal(grp api.BotGroup) {
	p.groupCreateEditingID = grp.ID
	p.groupCreateName = grp.Name
	p.groupCreateDesc = grp.Description
	maxH := grp.MaxHops
	if maxH <= 0 {
		maxH = 10
	}
	p.groupCreateMaxHops = strconv.Itoa(maxH)
	p.groupCreateError = ""
	p.groupPendingSeedKeys = make(map[string]string)
	p.mu.Lock()
	p.groupCreateBusy = false
	p.groupCreateClosePend = false
	p.groupCreateAsyncErr = ""
	p.mu.Unlock()

	drafts := make([]groupMemberDraft, 0, len(grp.Members))
	agentIDs := make(map[string]bool)
	for _, m := range grp.Members {
		key := m.ID
		if key == "" {
			key = m.AgentID
		}
		name := ptrStrVal(m.Name)
		if name == "" {
			name = m.AgentID
		}
		approval := ptrStrVal(m.ApprovalPolicy)
		if approval == "" {
			approval = "manual"
		}
		st, hasState := grp.MemberStates[key]
		forkID := ptrStrVal(m.ForkSessionID)
		locked := (hasState && strings.TrimSpace(st.SessionID) != "") || forkID != ""
		drafts = append(drafts, groupMemberDraft{
			Key:             key,
			ID:              m.ID,
			AgentID:         m.AgentID,
			MachineID:       m.MachineID,
			Name:            name,
			Alias:           ptrStrVal(m.Alias),
			Role:            ptrStrVal(m.SystemRolePrompt),
			Workspace:       ptrStrVal(m.Workspace),
			ModelKey:        encodeModelKey(ptrStrVal(m.ModelProvider), ptrStrVal(m.ModelName)),
			Effort:          ptrStrVal(m.ThinkingEffort),
			Approval:        approval,
			SourceSessionID: ptrStrVal(m.SourceSessionID),
			ForkSessionID:   forkID,
			Locked:          locked,
		})
		if m.AgentID != "" {
			agentIDs[m.AgentID] = true
		}
	}
	p.groupCreateDrafts = drafts

	p.mu.Lock()
	p.groupAgentOptions = make(map[string]*groupAgentOptionState)
	botsLoaded := p.botsLoaded
	p.mu.Unlock()
	if !botsLoaded {
		p.loadBots(false)
	}
	for aid := range agentIDs {
		p.loadGroupAgentOptionsAsync(aid)
	}
	p.groupCreateEpoch++
	p.groupCreateOpen = true
}

func (p *Page) addGroupAgentMember(ag api.Agent) {
	if len(p.groupCreateDrafts) >= 16 {
		return
	}
	id := nextGroupMemberID()
	conn := strings.TrimSpace(ag.ConnectionID)
	if conn == "" {
		conn = "local"
	}
	name := strings.TrimSpace(ag.Name)
	if name == "" {
		name = ag.Kind
	}
	if name == "" {
		name = ag.ID
	}
	p.mu.RLock()
	opt := p.groupAgentOptions[ag.ID]
	p.mu.RUnlock()

	ws := ""
	modelKey := ""
	effort := ""
	if opt != nil {
		for _, s := range opt.Sessions {
			sc := strings.TrimSpace(s.ConnectionID)
			if sc == "" {
				sc = "local"
			}
			if sc == conn && strings.TrimSpace(s.Workspace) != "" {
				ws = strings.TrimSpace(s.Workspace)
				break
			}
		}
		modelKey = opt.DefaultModelKey
		if !isGroupAntigravityKind(ag.Kind) {
			effort = opt.DefaultEffort
		}
	}
	baseAlias := name
	if baseAlias == "" {
		baseAlias = "Agent"
	}
	p.groupCreateDrafts = append(p.groupCreateDrafts, groupMemberDraft{
		Key:       id,
		ID:        id,
		AgentID:   ag.ID,
		MachineID: conn,
		Name:      name,
		Alias:     uniqueGroupAlias(baseAlias+"-1", p.groupCreateDrafts),
		Workspace: ws,
		ModelKey:  modelKey,
		Effort:    effort,
		Approval:  "manual",
	})
	p.groupCreateError = ""
	if opt == nil {
		if p.groupPendingSeedKeys == nil {
			p.groupPendingSeedKeys = make(map[string]string)
		}
		p.groupPendingSeedKeys[id] = ag.ID
		p.loadGroupAgentOptionsAsync(ag.ID)
	}
}

func (p *Page) toggleGroupStudioBot(bot api.BotSummary, agents map[string]api.Agent) {
	for i, d := range p.groupCreateDrafts {
		if d.SourceBotID == bot.ID {
			if d.Locked {
				return
			}
			p.groupCreateDrafts = append(p.groupCreateDrafts[:i], p.groupCreateDrafts[i+1:]...)
			p.groupCreateError = ""
			return
		}
	}
	if len(p.groupCreateDrafts) >= 16 {
		return
	}
	aid := strings.TrimSpace(bot.DefaultAgentID)
	ag, hasAg := agents[aid]
	conn := strings.TrimSpace(bot.ConnectionID)
	if conn == "" && hasAg {
		conn = strings.TrimSpace(ag.ConnectionID)
	}
	if conn == "" {
		conn = "local"
	}
	approval := strings.TrimSpace(bot.DefaultApprovalMode)
	if approval == "" {
		approval = "full_access"
	}
	if hasAg && isGroupAntigravityKind(ag.Kind) && approval == "auto" {
		approval = "manual"
	}
	aliasBase := strings.TrimSpace(bot.Slug)
	if aliasBase == "" {
		aliasBase = bot.Name
	}
	id := nextGroupMemberID()
	p.groupCreateDrafts = append(p.groupCreateDrafts, groupMemberDraft{
		Key:         id,
		ID:          id,
		AgentID:     aid,
		MachineID:   conn,
		Name:        bot.Name,
		Alias:       uniqueGroupAlias(aliasBase, p.groupCreateDrafts),
		Role:        strings.TrimSpace(bot.Description),
		Workspace:   strings.TrimSpace(bot.Workspace),
		Approval:    approval,
		SourceBotID: bot.ID,
	})
	p.groupCreateError = ""
	if hasAg {
		p.mu.RLock()
		_, loaded := p.groupAgentOptions[aid]
		p.mu.RUnlock()
		if !loaded {
			if p.groupPendingSeedKeys == nil {
				p.groupPendingSeedKeys = make(map[string]string)
			}
			p.groupPendingSeedKeys[id] = aid
			p.loadGroupAgentOptionsAsync(aid)
		}
	}
}

func (p *Page) loadGroupAgentOptionsAsync(agentID string) {
	if p.client == nil || strings.TrimSpace(agentID) == "" {
		return
	}
	p.mu.Lock()
	if p.groupAgentOptions == nil {
		p.groupAgentOptions = make(map[string]*groupAgentOptionState)
	}
	if cur, ok := p.groupAgentOptions[agentID]; ok && cur.Loading {
		p.mu.Unlock()
		return
	}
	p.groupAgentOptions[agentID] = &groupAgentOptionState{Loading: true}
	p.mu.Unlock()

	var agConn, agKind string
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			if ag, ok := st.Agents[agentID]; ok {
				agConn = strings.TrimSpace(ag.ConnectionID)
				agKind = ag.Kind
			}
		})
	}
	if agConn == "" {
		agConn = "local"
	}

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()
		opt := &groupAgentOptionState{}
		sessions, err := p.client.ListSessions(ctx, agentID)
		if err != nil {
			opt.Error = "会话列表加载失败：" + err.Error()
		} else {
			opt.Sessions = sessions
			var probe *api.Session
			for i := range sessions {
				sc := strings.TrimSpace(sessions[i].ConnectionID)
				if sc == "" {
					sc = "local"
				}
				if sc == agConn {
					probe = &sessions[i]
					break
				}
			}
			if probe == nil && len(sessions) > 0 {
				probe = &sessions[0]
			}
			if probe != nil {
				if models, mErr := p.client.ListSessionModels(ctx, probe.ID, agentID); mErr == nil {
					opt.Models = models
				} else {
					opt.Error = "模型列表加载失败"
				}
				if binding, bErr := p.client.GetSessionModel(ctx, probe.ID, agentID); bErr == nil {
					opt.DefaultModelKey = encodeModelKey(binding.Provider, binding.Model)
					if !isGroupAntigravityKind(agKind) {
						eff := strings.TrimSpace(binding.Effort)
						if eff == "" {
							eff = strings.TrimSpace(binding.ReasoningEffort)
						}
						opt.DefaultEffort = eff
					}
				} else {
					if opt.Error != "" {
						opt.Error += "；当前模型加载失败"
					} else {
						opt.Error = "当前模型加载失败"
					}
				}
			}
		}

		p.mu.Lock()
		p.groupAgentOptions[agentID] = opt
		p.mu.Unlock()
		p.invalidate()
	}()
}

func renderGroupSelect(
	c *ui.Context,
	pal theme.Palette,
	key, label, value, placeholder string,
	options []groupSelectOption,
	disabled bool,
) (string, bool) {
	nextVal := value
	changed := false
	ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(pal.Muted).SingleLine()
		if disabled {
			disp := placeholder
			if value != "" {
				for _, o := range options {
					if o.Value == value && o.Label != "" {
						disp = o.Label
						break
					}
				}
			}
			ui.Row(c).
				FillWidth().
				Height(30).
				Padding(0, 9).
				Radius(7).
				Background(pal.WellBg).
				Border(1, pal.Border).
				AlignItems(ui.Center).
				Opacity(0.6).
				Children(func() {
					ui.Text(c, disp).FontSize(11.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})
			return
		}
		curLabel := placeholder
		for _, o := range options {
			if o.Value == nextVal {
				curLabel = o.Label
				break
			}
		}
		sel := ui.SelectBase(c.Key(key), &nextVal)
		sel.Trigger.
			FillWidth().
			Height(30).
			Padding(0, 9).
			Gap(4).
			Radius(7).
			Background(pal.WellBg).
			Border(1, pal.Border).
			AlignItems(ui.Center).
			Justify(ui.SpaceBetween).
			Cursor(ui.CursorPointer).
			Label(label).
			Children(func() {
				tc := pal.Ink
				if nextVal == "" && placeholder != "" && curLabel == placeholder {
					tc = pal.Muted
				}
				ui.Text(c, curLabel).FontSize(11.5).TextColor(tc).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				if ic := theme.Icon("chevron-down"); ic != nil {
					ui.Icon(c, ic).FontSize(11).TextColor(pal.Muted).Shrink(0)
				}
			})
		sel.Popup(func(pop ui.Element) {
			pop.MarginTop(4).MinWidth(200).MaxWidth(360).Padding(4).Radius(9).Background(pal.CardBg).Border(1, pal.BorderStrong)
			ui.Scroll(c.Key(key + "-popup-scroll")).FillWidth().MaxHeight(220).Children(func() {
				ui.Column(c).FillWidth().Gap(1).Children(func() {
					for _, opt := range options {
						chosen := opt.Value == nextVal
						it := sel.Item(opt.Value).FillWidth().Padding(6, 9).Radius(6).Cursor(ui.CursorPointer)
						if it.Highlighted() {
							it.Background(pal.CardHover)
						} else if chosen {
							it.Background(pal.SelectedBg)
						}
						it.Children(func() {
							tc := pal.Ink
							if opt.Value == "" {
								tc = pal.Muted
							}
							ui.Text(c, opt.Label).FontSize(11.5).TextColor(tc).SingleLine().Ellipsis("…")
						})
					}
				})
			})
		})
		if sel.Trigger.Changed() && nextVal != value {
			changed = true
		}
	})
	return nextVal, changed
}

func (p *Page) renderCreateGroupModal(c *ui.Context, pal theme.Palette) {
	// Drain async modal completion / error signals safely on the UI thread.
	p.mu.Lock()
	if p.groupCreateClosePend {
		p.groupCreateClosePend = false
		p.groupCreateOpen = false
		p.groupCreateError = ""
	}
	if p.groupCreateAsyncErr != "" {
		p.groupCreateError = p.groupCreateAsyncErr
		p.groupCreateAsyncErr = ""
	}
	p.mu.Unlock()

	ui.DialogBase(c, &p.groupCreateOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(pal.OverlayBackdrop)
		panel.Width(660).
			MaxHeight(720).
			Padding(20).
			Gap(12).
			Radius(14).
			Background(pal.CardBg).
			Border(1, pal.BorderStrong)

		isEdit := strings.TrimSpace(p.groupCreateEditingID) != ""
		title := "新建多 Agent 群聊"
		if isEdit {
			title = "群聊设置"
		}

		// Snapshot store agents, projects, and cached options safely.
		agentsMap := make(map[string]api.Agent)
		var readyAgents []api.Agent
		var projectList []api.Project
		if p.store != nil {
			p.store.Read(func(st *state.State) {
				for id, ag := range st.Agents {
					agentsMap[id] = ag
					if ag.Status == "" || ag.Status == "ready" {
						readyAgents = append(readyAgents, ag)
					}
				}
				for _, pr := range st.Projects {
					projectList = append(projectList, pr)
				}
			})
		}
		sort.Slice(readyAgents, func(i, j int) bool {
			ni, nj := readyAgents[i].Name, readyAgents[j].Name
			if ni == nj {
				return readyAgents[i].ID < readyAgents[j].ID
			}
			return ni < nj
		})

		p.mu.RLock()
		studioBots := append([]api.BotSummary(nil), p.bots...)
		optsCopy := make(map[string]*groupAgentOptionState, len(p.groupAgentOptions))
		for k, v := range p.groupAgentOptions {
			optsCopy[k] = v
		}
		busy := p.groupCreateBusy
		p.mu.RUnlock()

		// Backfill default workspace/model/effort on UI thread once agent options arrive.
		for draftKey, aid := range p.groupPendingSeedKeys {
			opt := optsCopy[aid]
			if opt == nil || opt.Loading {
				continue
			}
			delete(p.groupPendingSeedKeys, draftKey)
			ag := agentsMap[aid]
			agConn := strings.TrimSpace(ag.ConnectionID)
			if agConn == "" {
				agConn = "local"
			}
			defaultWS := ""
			for _, s := range opt.Sessions {
				sc := strings.TrimSpace(s.ConnectionID)
				if sc == "" {
					sc = "local"
				}
				if sc == agConn && strings.TrimSpace(s.Workspace) != "" {
					defaultWS = strings.TrimSpace(s.Workspace)
					break
				}
			}
			for i := range p.groupCreateDrafts {
				d := &p.groupCreateDrafts[i]
				if d.Key == draftKey && d.SourceSessionID == "" {
					if d.Workspace == "" && defaultWS != "" {
						d.Workspace = defaultWS
					}
					if d.ModelKey == "" && opt.DefaultModelKey != "" {
						d.ModelKey = opt.DefaultModelKey
					}
					if d.Effort == "" && !isGroupAntigravityKind(ag.Kind) && opt.DefaultEffort != "" {
						d.Effort = opt.DefaultEffort
					}
				}
			}
		}

		// Header
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
			skeuoIcon(c, "groups", "orbit", 20, pal.Orange)
			ui.Text(c, title).FontSize(15.5).FontWeight(700).TextColor(pal.Ink).Grow(1)
			closeBtn := ui.ButtonBase(c).Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Label("关闭群聊弹窗").Disabled(busy)
			closeBtn.Children(func() { svgIcon(c, "x", 13, pal.Muted) })
			if closeBtn.Clicked() && !busy {
				p.groupCreateOpen = false
			}
		})

		// Scrollable form body (explicit MaxHeight so bottom footer stays pinned inside DialogBase)
		ui.Scroll(c.Key(fmt.Sprintf("grp-modal-scroll-%d", p.groupCreateEpoch))).FillWidth().MaxHeight(520).Children(func() {
			ui.Column(c).FillWidth().Gap(14).PaddingRight(4).Children(func() {
				// 1. Name + MaxHops + Description
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						braunTextField(c, pal, fmt.Sprintf("grp-create-name-%d", p.groupCreateEpoch), "群聊名称 *", "如：全栈跨机发布组", &p.groupCreateName, false)
					})
					ui.Box(c).Width(150).Shrink(0).Children(func() {
						braunTextField(c, pal, fmt.Sprintf("grp-create-hops-%d", p.groupCreateEpoch), "最大接力轮数 (1-20)", "10", &p.groupCreateMaxHops, false)
					})
				})
				braunTextField(c, pal, fmt.Sprintf("grp-create-desc-%d", p.groupCreateEpoch), "职责说明（可选）", "简述该群的协作目标与接力规则", &p.groupCreateDesc, false)

				// 2. Import from Bot Studio (1:1 CreateBotGroupDialog.tsx)
				if len(studioBots) > 0 {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								svgIcon(c, "bot", 14, pal.Violet)
								ui.Text(c, fmt.Sprintf("从 Bot 工作室导入 (%d)", len(studioBots))).FontSize(12).FontWeight(650).TextColor(pal.Ink)
							})
							allImported := true
							for _, b := range studioBots {
								found := false
								for _, d := range p.groupCreateDrafts {
									if d.SourceBotID == b.ID {
										found = true
										break
									}
								}
								if !found {
									allImported = false
									break
								}
							}
							if !allImported && len(p.groupCreateDrafts) < 16 {
								impAll := keycapBtn(c, pal, "grp-import-all-bots", "plus", "全部导入", "导入全部 Bot 工作室成员", busy)
								if impAll.Clicked() {
									for _, b := range studioBots {
										found := false
										for _, d := range p.groupCreateDrafts {
											if d.SourceBotID == b.ID {
												found = true
												break
											}
										}
										if !found && len(p.groupCreateDrafts) < 16 {
											p.toggleGroupStudioBot(b, agentsMap)
										}
									}
								}
							}
						})
						ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
							for _, bot := range studioBots {
								bot := bot
								imported := false
								for _, d := range p.groupCreateDrafts {
									if d.SourceBotID == bot.ID {
										imported = true
										break
									}
								}
								lbl := bot.Name
								if bot.Slug != "" {
									lbl += " @" + bot.Slug
								}
								if braunTogglePill(c, pal, "grp-bot-import-"+bot.ID, lbl, imported) && !busy {
									p.toggleGroupStudioBot(bot, agentsMap)
								}
							}
						})
					})
				}

				// 3. Add Agent picker (supports adding same Agent multiple times with unique aliases)
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					hdr := "添加 Agent"
					if len(studioBots) > 0 {
						hdr = "手动添加 Agent"
					}
					ui.Text(c, hdr).FontSize(12).FontWeight(650).TextColor(pal.Ink)
					if len(readyAgents) == 0 {
						ui.Text(c, "没有可用的就绪 Agent").FontSize(11.5).TextColor(pal.Muted)
					} else {
						ui.Row(c).FillWidth().Gap(6).Wrap().Children(func() {
							for _, ag := range readyAgents {
								ag := ag
								agName := strings.TrimSpace(ag.Name)
								if agName == "" {
									agName = ag.ID
								}
								btn := ui.ButtonBase(c).
									Key("grp-add-agent-"+ag.ID).
									Height(28).
									Padding(0, 10).
									Gap(5).
									Radius(8).
									Background(pal.WellBg).
									Border(1, pal.Border).
									AlignItems(ui.Center).
									Cursor(ui.CursorPointer).
									Label("添加 " + agName).
									Disabled(busy || len(p.groupCreateDrafts) >= 16)
								if btn.Hovered() {
									btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
								}
								btn.Children(func() {
									svgIcon(c, "plus", 12, pal.Orange)
									ui.Text(c, agName).FontSize(11.5).FontWeight(600).TextColor(pal.Ink).SingleLine()
									ui.Box(c).Padding(1, 5).Radius(4).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
										ui.Text(c, groupMachineLabel(ag.ConnectionID)).FontSize(9.5).TextColor(pal.Muted).SingleLine()
									})
								})
								if btn.Clicked() {
									p.addGroupAgentMember(ag)
								}
							}
						})
					}
				})

				// 4. Configured Members List with Alias / Role / Fork / Workspace / Model / Effort / Approval
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, fmt.Sprintf("群成员 (%d/16)", len(p.groupCreateDrafts))).FontSize(12).FontWeight(650).TextColor(pal.Ink)
					if len(p.groupCreateDrafts) == 0 {
						ui.Box(c).FillWidth().Padding(14).Radius(9).Background(pal.WellBg).Border(1, pal.Border).Children(func() {
							ui.Text(c, "点击上方「+」添加至少一位群成员，每位成员可独立配置别名、工作路径、模型、思考强度与审批模式。").
								FontSize(11.5).TextColor(pal.Muted).Wrap()
						})
					}
					removeIdx := -1
					for i := range p.groupCreateDrafts {
						d := &p.groupCreateDrafts[i]
						ag, hasAg := agentsMap[d.AgentID]
						agyMember := isGroupAntigravityKind(ag.Kind)
						forkSupported := ag.Kind == "codex" || ag.Kind == "hermes"
						opt := optsCopy[d.AgentID]

						// Candidate sessions on same machine
						var candidates []api.Session
						if opt != nil {
							for _, s := range opt.Sessions {
								sc := strings.TrimSpace(s.ConnectionID)
								if sc == "" {
									sc = "local"
								}
								if sc == d.MachineID || (d.MachineID == "" && sc == "local") {
									candidates = append(candidates, s)
								}
							}
						}

						// Build workspace quick-pick options from sessions + projects
						wsSeen := map[string]bool{}
						wsOpts := []groupSelectOption{{Value: "", Label: "手动输入工作路径"}}
						for _, s := range candidates {
							ws := strings.TrimSpace(s.Workspace)
							if ws != "" && !wsSeen[ws] {
								wsSeen[ws] = true
								wsOpts = append(wsOpts, groupSelectOption{Value: ws, Label: ws})
							}
						}
						for _, pr := range projectList {
							pc := strings.TrimSpace(pr.ConnectionID)
							if pc == "" {
								pc = "local"
							}
							ws := strings.TrimSpace(pr.Workspace)
							if (pc == d.MachineID || (d.MachineID == "" && pc == "local")) && ws != "" && !wsSeen[ws] {
								wsSeen[ws] = true
								wsOpts = append(wsOpts, groupSelectOption{Value: ws, Label: ws})
							}
						}

						// Build model dropdown options
						modelOpts := []groupSelectOption{{Value: "", Label: "运行时默认"}}
						hasCurrentModel := d.ModelKey == ""
						if opt != nil {
							for _, mc := range opt.Models {
								mk := encodeModelKey(mc.Provider, mc.Model)
								if mk == "" {
									continue
								}
								lbl := strings.TrimSpace(mc.Label)
								if lbl == "" {
									lbl = mc.Provider + " / " + mc.Model
								}
								if mk == d.ModelKey {
									hasCurrentModel = true
								}
								modelOpts = append(modelOpts, groupSelectOption{Value: mk, Label: lbl})
							}
						}
						if !hasCurrentModel {
							mp, mn := decodeModelKey(d.ModelKey)
							lbl := d.ModelKey
							if mp != "" && mn != "" {
								lbl = mp + " / " + mn
							}
							modelOpts = append([]groupSelectOption{{Value: d.ModelKey, Label: lbl}}, modelOpts...)
						}
						modelPlaceholder := "运行时默认"
						if opt != nil && opt.Loading && len(modelOpts) == 1 {
							modelPlaceholder = "正在加载模型…"
						}

						// Approval options (Antigravity supports manual + full_access only, 1:1 CreateBotGroupDialog.tsx)
						var approvalOpts []groupSelectOption
						if agyMember {
							approvalOpts = []groupSelectOption{
								{Value: "manual", Label: "每次询问"},
								{Value: "full_access", Label: "完全访问"},
							}
							if d.Approval == "auto" {
								d.Approval = "manual"
							}
						} else {
							approvalOpts = []groupSelectOption{
								{Value: "manual", Label: "每次询问"},
								{Value: "auto", Label: "自动审批"},
								{Value: "full_access", Label: "完全访问"},
							}
						}
						if d.Approval == "" {
							d.Approval = "manual"
						}

						ui.Column(c).
							Key("grp-member-card-"+d.Key).
							FillWidth().
							Padding(12).
							Gap(8).
							Radius(10).
							Background(pal.CanvasBg).
							Border(1, pal.Border).
							Children(func() {
								// Card Header: Name + Machine badge + Offline badge + Delete
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, d.Name).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).SingleLine().Ellipsis("…")
									ui.Box(c).Padding(1, 6).Radius(5).Background(pal.CardBg).Border(1, pal.Border).Shrink(0).Children(func() {
										ui.Text(c, groupMachineLabel(d.MachineID)).FontSize(10).TextColor(pal.Muted).SingleLine()
									})
									if !hasAg {
										statusPill(c, pal, "离线", pal.Muted, pal.WellBg, false)
									}
									ui.Box(c).Grow(1)
									delBtn := ui.ButtonBase(c).
										Key("grp-member-del-"+d.Key).
										Size(24, 24).
										Radius(6).
										Center().
										Cursor(ui.CursorPointer).
										Label("移除 " + d.Alias).
										Tooltip("移除该成员").
										Disabled(busy)
									if delBtn.Hovered() {
										delBtn.Background(pal.RedSoft)
									}
									delBtn.Children(func() { svgIcon(c, "trash", 13, pal.Red) })
									if delBtn.Clicked() {
										removeIdx = i
									}
								})

								// Row 1: Alias + Role prompt
								ui.Row(c).FillWidth().Gap(8).Children(func() {
									ui.Box(c).Grow(1).MinWidth(0).Children(func() {
										braunTextField(c, pal, fmt.Sprintf("grp-m-alias-%d-%s", p.groupCreateEpoch, d.Key), "群内别名 *", "用于 @ 成员", &d.Alias, false)
									})
									ui.Box(c).Grow(1).MinWidth(0).Children(func() {
										braunTextField(c, pal, fmt.Sprintf("grp-m-role-%d-%s", p.groupCreateEpoch, d.Key), "角色职责（可选）", "例如：架构审查 / 测试把关", &d.Role, false)
									})
								})

								// Row 2: Optional fork from existing session (Codex / Hermes)
								if forkSupported || d.SourceSessionID != "" {
									srcOpts := []groupSelectOption{{Value: "", Label: "新建独立会话"}}
									hasCurSrc := d.SourceSessionID == ""
									for _, s := range candidates {
										if strings.TrimSpace(s.Workspace) == "" {
											continue
										}
										stitle := strings.TrimSpace(s.Title)
										if stitle == "" {
											stitle = s.ID
										}
										if s.ID == d.SourceSessionID {
											hasCurSrc = true
										}
										srcOpts = append(srcOpts, groupSelectOption{Value: s.ID, Label: stitle + " · " + s.Workspace})
									}
									if !hasCurSrc {
										srcOpts = append(srcOpts, groupSelectOption{Value: d.SourceSessionID, Label: d.SourceSessionID})
									}
									if nextSrc, ch := renderGroupSelect(
										c, pal,
										fmt.Sprintf("grp-m-fork-%d-%s", p.groupCreateEpoch, d.Key),
										"从已有会话分叉（可选）",
										d.SourceSessionID,
										"新建独立会话",
										srcOpts,
										busy || d.Locked,
									); ch {
										d.SourceSessionID = nextSrc
										for _, s := range candidates {
											if s.ID == nextSrc && strings.TrimSpace(s.Workspace) != "" {
												d.Workspace = strings.TrimSpace(s.Workspace)
												break
											}
										}
									}
								}

								// Row 3: Workspace input + quick-pick selector
								wsDisabled := busy || d.Locked || d.SourceSessionID != ""
								ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
									ui.Box(c).Grow(2).MinWidth(0).Children(func() {
										if wsDisabled {
											ui.Column(c).FillWidth().Gap(3).Children(func() {
												ui.Text(c, "工作路径").FontSize(11).FontWeight(600).TextColor(pal.Muted)
												dispWS := d.Workspace
												if dispWS == "" {
													dispWS = "继承来源/默认工作区"
												}
												ui.Box(c).FillWidth().Padding(6, 9).Radius(7).Background(pal.WellBg).Border(1, pal.Border).Opacity(0.75).Children(func() {
													ui.Text(c, dispWS).Font("monospace").FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
												})
											})
										} else {
											braunTextField(c, pal, fmt.Sprintf("grp-m-ws-%d-%s", p.groupCreateEpoch, d.Key), "工作路径", "输入或右侧快速选择工作路径", &d.Workspace, false)
										}
									})
									if !wsDisabled && len(wsOpts) > 1 {
										ui.Box(c).Width(150).Shrink(0).Children(func() {
											if pickedWS, ch := renderGroupSelect(
												c, pal,
												fmt.Sprintf("grp-m-wspick-%d-%s", p.groupCreateEpoch, d.Key),
												"快速选择",
												"",
												"已有工作区…",
												wsOpts,
												busy,
											); ch && pickedWS != "" {
												d.Workspace = pickedWS
											}
										})
									}
								})

								if d.Locked {
									ui.Text(c, "已有会话的成员不能更换工作区或分叉来源；需要变更时请移除后重新添加。").FontSize(10.5).TextColor(pal.Muted).Wrap()
								}
								if opt != nil && opt.Error != "" {
									ui.Text(c, opt.Error).FontSize(10.5).TextColor(pal.Red).Wrap()
								}

								// Row 4: Model / Thinking Effort / Approval Policy (3-column parity with CreateBotGroupDialog.tsx)
								ui.Row(c).FillWidth().Gap(8).Children(func() {
									if nextModel, ch := renderGroupSelect(
										c, pal,
										fmt.Sprintf("grp-m-model-%d-%s", p.groupCreateEpoch, d.Key),
										"模型",
										d.ModelKey,
										modelPlaceholder,
										modelOpts,
										busy,
									); ch {
										d.ModelKey = nextModel
									}

									effVal := d.Effort
									effPlaceholder := "运行时默认"
									if agyMember {
										effVal = ""
										effPlaceholder = "随模型档位"
									}
									if nextEff, ch := renderGroupSelect(
										c, pal,
										fmt.Sprintf("grp-m-effort-%d-%s", p.groupCreateEpoch, d.Key),
										"思考强度",
										effVal,
										effPlaceholder,
										groupReasoningEfforts,
										busy || agyMember,
									); ch {
										d.Effort = nextEff
									}

									if nextApp, ch := renderGroupSelect(
										c, pal,
										fmt.Sprintf("grp-m-approval-%d-%s", p.groupCreateEpoch, d.Key),
										"审批模式",
										d.Approval,
										"每次询问",
										approvalOpts,
										busy,
									); ch {
										d.Approval = nextApp
									}
								})
							})
					}
					if removeIdx >= 0 {
						p.groupCreateDrafts = append(p.groupCreateDrafts[:removeIdx], p.groupCreateDrafts[removeIdx+1:]...)
						p.groupCreateError = ""
					}
				})

				if p.groupCreateError != "" {
					renderErrorBanner(c, pal, p.groupCreateError)
				}
			})
		})

		// Footer
		submitText := "创建群聊"
		if isEdit {
			submitText = "保存设置"
		}
		if busy {
			submitText = "保存中…"
		}
		canSubmit := !busy && strings.TrimSpace(p.groupCreateName) != "" && len(p.groupCreateDrafts) > 0
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Shrink(0).Children(func() {
			cancelBtn := keycapBtn(c, pal, "grp-create-cancel", "", "取消", "取消", busy)
			if cancelBtn.Clicked() && !busy {
				p.groupCreateOpen = false
			}
			submitBtn := primaryBtn(c, pal, "grp-create-submit", "check", submitText, !canSubmit)
			if submitBtn.Clicked() && canSubmit {
				p.submitCreateOrUpdateGroup(agentsMap)
			}
		})
	})
}

func (p *Page) submitCreateOrUpdateGroup(agentsMap map[string]api.Agent) {
	name := strings.TrimSpace(p.groupCreateName)
	if name == "" || len(p.groupCreateDrafts) == 0 {
		return
	}
	maxHops, err := strconv.Atoi(strings.TrimSpace(p.groupCreateMaxHops))
	if err != nil || maxHops < 1 {
		maxHops = 10
	}
	if maxHops > 20 {
		maxHops = 20
	}

	// Validate unique, clean aliases (1:1 CreateBotGroupDialog.tsx)
	seenAlias := make(map[string]bool, len(p.groupCreateDrafts))
	for _, d := range p.groupCreateDrafts {
		alias := strings.TrimSpace(d.Alias)
		low := strings.ToLower(alias)
		if alias == "" || hasAliasInvalidChars(alias) || low == "all" || low == "所有人" || seenAlias[low] {
			p.groupCreateError = "请为每个成员设置不重复的别名，别名不能包含空格、@ 或保留词（all/所有人）。"
			return
		}
		seenAlias[low] = true
	}

	desc := strings.TrimSpace(p.groupCreateDesc)
	editingID := strings.TrimSpace(p.groupCreateEditingID)
	draftsCopy := append([]groupMemberDraft(nil), p.groupCreateDrafts...)

	if p.client == nil {
		p.groupCreateOpen = false
		return
	}
	p.groupCreateError = ""
	p.mu.Lock()
	p.groupCreateBusy = true
	p.groupActionBusy = "create"
	p.mu.Unlock()
	p.invalidate()

	go func() {
		ctx, cancel := apiCtx()
		defer cancel()

		payloadMembers := make([]api.BotGroupMember, 0, len(draftsCopy))
		for i := range draftsCopy {
			d := &draftsCopy[i]
			forkID := strings.TrimSpace(d.ForkSessionID)
			if srcID := strings.TrimSpace(d.SourceSessionID); srcID != "" && forkID == "" {
				res, fErr := p.client.ForkSession(ctx, srcID, api.ForkSessionRequest{
					AgentID: d.AgentID,
					Title:   name + " · " + strings.TrimSpace(d.Alias),
				})
				if fErr != nil {
					p.mu.Lock()
					p.groupCreateBusy = false
					p.groupActionBusy = ""
					p.groupCreateAsyncErr = "分叉会话失败：" + fErr.Error()
					p.mu.Unlock()
					p.invalidate()
					return
				}
				forkID = res.ID
			}
			provider, model := decodeModelKey(d.ModelKey)
			ag := agentsMap[d.AgentID]
			agyMember := isGroupAntigravityKind(ag.Kind)
			approval := strings.TrimSpace(d.Approval)
			if approval == "" {
				approval = "manual"
			}
			if agyMember && approval == "auto" {
				approval = "manual"
			}
			effort := strings.TrimSpace(d.Effort)
			if agyMember {
				effort = ""
			}
			machineID := strings.TrimSpace(d.MachineID)
			if machineID == "" {
				machineID = "local"
			}
			payloadMembers = append(payloadMembers, api.BotGroupMember{
				ID:               d.ID,
				MachineID:        machineID,
				AgentID:          d.AgentID,
				Name:             strPtrOrNil(d.Name),
				Alias:            strPtrOrNil(d.Alias),
				SystemRolePrompt: strPtrOrNil(d.Role),
				Workspace:        strPtrOrNil(d.Workspace),
				ModelProvider:    strPtrOrNil(provider),
				ModelName:        strPtrOrNil(model),
				ThinkingEffort:   strPtrOrNil(effort),
				ApprovalPolicy:   strPtrOrNil(approval),
				SourceSessionID:  strPtrOrNil(d.SourceSessionID),
				ForkSessionID:    strPtrOrNil(forkID),
			})
		}

		var saved api.BotGroup
		var saveErr error
		if editingID != "" {
			saved, saveErr = p.client.UpdateBotGroup(ctx, editingID, map[string]any{
				"name":        name,
				"description": desc,
				"members":     payloadMembers,
				"max_hops":    maxHops,
			})
		} else {
			saved, saveErr = p.client.CreateBotGroup(ctx, name, desc, payloadMembers, maxHops)
		}

		p.mu.Lock()
		p.groupCreateBusy = false
		p.groupActionBusy = ""
		if saveErr != nil {
			p.groupCreateAsyncErr = "保存群聊失败：" + saveErr.Error()
		} else {
			p.groupCreateClosePend = true
			p.groupCreateAsyncErr = ""
			p.groupsError = ""
			if editingID != "" {
				replaced := false
				for idx := range p.groups {
					if p.groups[idx].ID == saved.ID {
						p.groups[idx] = saved
						replaced = true
						break
					}
				}
				if !replaced {
					p.groups = append([]api.BotGroup{saved}, p.groups...)
				}
				p.selectedGroupID = saved.ID
			} else {
				p.groups = append([]api.BotGroup{saved}, p.groups...)
				p.selectedGroupID = saved.ID
			}
		}
		p.mu.Unlock()

		if saveErr != nil {
			p.pushToast("保存群聊失败："+saveErr.Error(), state.ToastError)
		} else {
			verb := "已创建协作群聊："
			if editingID != "" {
				verb = "已更新协作群聊："
			}
			p.pushToast(verb+saved.Name, state.ToastSuccess)
			p.loadGroupDetailAsync(saved.ID, true)
		}
		p.invalidate()
	}()
}
