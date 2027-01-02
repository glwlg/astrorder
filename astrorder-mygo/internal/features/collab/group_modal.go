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

	"github.com/egoist/mygo/style"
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
	p.setGroupCreateOpen(true)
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
	p.setGroupCreateOpen(true)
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
	p.bump()
}

func (p *Page) toggleGroupStudioBot(bot api.BotSummary, agents map[string]api.Agent) {
	for i, d := range p.groupCreateDrafts {
		if d.SourceBotID == bot.ID {
			if d.Locked {
				return
			}
			p.groupCreateDrafts = append(p.groupCreateDrafts[:i], p.groupCreateDrafts[i+1:]...)
			p.groupCreateError = ""
			p.bump()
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
	p.bump()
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
		p.notify()
	}()
}

func (p *Page) findGroupMemberDraft(memberKey string) *groupMemberDraft {
	for i := range p.groupCreateDrafts {
		if p.groupCreateDrafts[i].Key == memberKey {
			return &p.groupCreateDrafts[i]
		}
	}
	return nil
}

func renderGroupSelect(
	pal theme.Palette,
	key, label, value, placeholder string,
	options []groupSelectOption,
	disabled bool,
	onChange func(string),
) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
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
			ui.Row().
				Style(style.Width(style.Fill), style.Height(30), style.Padding(0, 9), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Opacity(0.6)).
				Children(func() {
					ui.Text(disp).Style(style.FontSize(11.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})
			return
		}

		labelFor := func(cur string) string {
			for _, o := range options {
				if o.Value == cur {
					return o.Label
				}
			}
			return placeholder
		}

		sig := ui.NewSignal(value).OwnedWrite()
		sel := ui.SelectBase(sig)
		trig := sel.Trigger.
			Style(
				style.Width(style.Fill),
				style.Height(30),
				style.Padding(0, 9),
				style.Gap(4),
				style.Radius(7),
				style.Background(pal.WellBg),
				style.BorderWidth(1),
				style.BorderColor(pal.Border),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
			).
			Label(label)
		if key != "" {
			trig.Key(key)
		}
		trig.OnChange(func() {
			next := sig.Peek()
			if next != value && onChange != nil {
				onChange(next)
			}
		})
		trig.Children(func() {
			ui.Text(func() string {
				return labelFor(sig.Get())
			}).Style(
				style.FontSize(11.5),
				style.TextColor(func() style.Color {
					cur := sig.Get()
					if cur == "" && placeholder != "" && labelFor(cur) == placeholder {
						return pal.Muted
					}
					return pal.Ink
				}),
				style.SingleLine(true),
				style.Ellipsis("…"),
				style.Grow(1),
				style.MinWidth(0),
			)
			if ic := theme.Icon("chevron-down"); ic != nil {
				ui.Icon(ic).Style(style.FontSize(11), style.TextColor(pal.Muted), style.NoShrink(true))
			}
		})
		sel.Popup(func(pop ui.Element) {
			pop.Style(
				style.Margin(4, 0, 0, 0),
				style.MinWidth(200),
				style.MaxWidth(360),
				style.Padding(4),
				style.Radius(9),
				style.Background(pal.CardBg),
				style.BorderWidth(1),
				style.BorderColor(pal.BorderStrong),
			)
			ui.ScrollView().Key(key+"-popup-scroll").Style(style.Width(style.Fill), style.MaxHeight(220)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(1)).Children(func() {
					for _, opt := range options {
						opt := opt
						chosen := opt.Value == value
						itemAttrs := []style.Attr{
							style.Width(style.Fill),
							style.Padding(6, 9),
							style.Radius(6),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(pal.CardHover)),
							style.Focused(style.Background(pal.CardHover)),
						}
						if chosen {
							itemAttrs = append(itemAttrs, style.Background(pal.SelectedBg))
						}
						it := sel.Item(opt.Value).Style(itemAttrs...)
						it.Children(func() {
							tc := pal.Ink
							if opt.Value == "" {
								tc = pal.Muted
							}
							ui.Text(opt.Label).Style(style.FontSize(11.5), style.TextColor(tc), style.SingleLine(true), style.Ellipsis("…"))
						})
					}
				})
			})
		})
	})
}

func (p *Page) renderCreateGroupModal() {
	p.initSignals()
	c := ui.Current()

	ui.DialogBase(p.groupCreateOpenSig, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(theme.ColorOverlayBackdrop))
		panel.Style(
			style.Width(660),
			style.MaxHeight(720),
			style.Padding(20),
			style.Gap(12),
			style.Radius(14),
			style.Background(theme.ColorCardBg),
			style.BorderWidth(1),
			style.BorderColor(theme.ColorBorderStrong),
		)

		ui.Dynamic(func() {
			p.localRev().Track()
			dark := p.trackDark(c)
			if p.store != nil {
				_ = p.store.CollabSig().Get()
				_ = p.store.SessionsSig().Get()
			}
			pal := theme.For(dark)

			// Drain async error string safely on the UI thread (modal close signal is synced via ui.Watch in mountModalWatchers).
			p.mu.Lock()
			if p.groupCreateAsyncErr != "" {
				p.groupCreateError = p.groupCreateAsyncErr
				p.groupCreateAsyncErr = ""
			}
			p.mu.Unlock()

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

			nameKey := fmt.Sprintf("grp-create-name-%d", p.groupCreateEpoch)
			nameSig := p.strSig(nameKey, &p.groupCreateName)

			ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
				// Header
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
					skeuoIcon("groups", "orbit", 20, pal.Orange)
					ui.Text(title).Style(style.FontSize(15.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1))
					closeBtn := ui.ButtonBase().
						Style(
							style.Width(24),
							style.Height(24),
							style.Radius(6),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(pal.CardHover)),
						).
						Label("关闭群聊弹窗").
						Disabled(busy)
					closeBtn.Children(func() { svgIcon("x", 13, pal.Muted) })
					closeBtn.OnClick(func() {
						if !busy {
							p.setGroupCreateOpen(false)
						}
					})
				})

				// Scrollable form body (explicit MaxHeight so bottom footer stays pinned inside DialogBase)
				ui.ScrollView().Key(fmt.Sprintf("grp-modal-scroll-%d", p.groupCreateEpoch)).Style(style.Width(style.Fill), style.MaxHeight(520)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(14), style.Padding(0, 4, 0, 0)).Children(func() {
						// 1. Name + MaxHops + Description
						ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
							ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
								braunTextFieldSig(pal, nameKey, "群聊名称 *", "如：全栈跨机发布组", nameSig, false, func(v string) {
									p.groupCreateName = v
								})
							})
							ui.Box().Style(style.Width(150), style.NoShrink(true)).Children(func() {
								p.braunTextField(pal, fmt.Sprintf("grp-create-hops-%d", p.groupCreateEpoch), "最大接力轮数 (1-20)", "10", &p.groupCreateMaxHops, false)
							})
						})
						p.braunTextField(pal, fmt.Sprintf("grp-create-desc-%d", p.groupCreateEpoch), "职责说明（可选）", "简述该群的协作目标与接力规则", &p.groupCreateDesc, false)

						// 2. Import from Bot Studio (1:1 CreateBotGroupDialog.tsx)
						if len(studioBots) > 0 {
							ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
									ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
										svgIcon("bot", 14, pal.Violet)
										ui.Textf("从 Bot 工作室导入 (%d)", len(studioBots)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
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
										impAll := keycapBtn(pal, "grp-import-all-bots", "plus", "全部导入", "导入全部 Bot 工作室成员", busy)
										impAll.OnClick(func() {
											if busy {
												return
											}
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
										})
									}
								})
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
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
										braunTogglePill(pal, "grp-bot-import-"+bot.ID, lbl, imported, func() {
											if !busy {
												p.toggleGroupStudioBot(bot, agentsMap)
											}
										})
									}
								})
							})
						}

						// 3. Add Agent picker (supports adding same Agent multiple times with unique aliases)
						ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							hdr := "添加 Agent"
							if len(studioBots) > 0 {
								hdr = "手动添加 Agent"
							}
							ui.Text(hdr).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
							if len(readyAgents) == 0 {
								ui.Text("没有可用的就绪 Agent").Style(style.FontSize(11.5), style.TextColor(pal.Muted))
							} else {
								ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Wrap(true)).Children(func() {
									for _, ag := range readyAgents {
										ag := ag
										agName := strings.TrimSpace(ag.Name)
										if agName == "" {
											agName = ag.ID
										}
										btnAttrs := []style.Attr{
											style.Height(28),
											style.Padding(0, 10),
											style.Gap(5),
											style.Radius(8),
											style.Background(pal.WellBg),
											style.BorderWidth(1),
											style.BorderColor(pal.Border),
											style.Align(style.Center),
											style.Cursor(style.CursorPointer),
											style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
										}
										btn := ui.ButtonBase().
											Key("grp-add-agent-" + ag.ID).
											Style(btnAttrs...).
											Label("添加 " + agName).
											Disabled(busy || len(p.groupCreateDrafts) >= 16)
										btn.Children(func() {
											svgIcon("plus", 12, pal.Orange)
											ui.Text(agName).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(pal.Ink), style.SingleLine(true))
											ui.Box().Style(style.Padding(1, 5), style.Radius(4), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
												ui.Text(groupMachineLabel(ag.ConnectionID)).Style(style.FontSize(9.5), style.TextColor(pal.Muted), style.SingleLine(true))
											})
										})
										btn.OnClick(func() {
											p.addGroupAgentMember(ag)
										})
									}
								})
							}
						})

						// 4. Configured Members List with Alias / Role / Fork / Workspace / Model / Effort / Approval
						ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							ui.Textf("群成员 (%d/16)", len(p.groupCreateDrafts)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
							if len(p.groupCreateDrafts) == 0 {
								ui.Box().Style(style.Width(style.Fill), style.Padding(14), style.Radius(9), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
									ui.Text("点击上方「+」添加至少一位群成员，每位成员可独立配置别名、工作路径、模型、思考强度与审批模式。").
										Style(style.FontSize(11.5), style.TextColor(pal.Muted))
								})
							}
							for i := range p.groupCreateDrafts {
								d := &p.groupCreateDrafts[i]
								memberKey := d.Key
								epoch := p.groupCreateEpoch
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

								wsFieldKey := fmt.Sprintf("grp-m-ws-%d-%s", epoch, memberKey)
								aliasKey := fmt.Sprintf("grp-m-alias-%d-%s", epoch, memberKey)
								roleKey := fmt.Sprintf("grp-m-role-%d-%s", epoch, memberKey)

								ui.Column().
									Key("grp-member-card-"+memberKey).
									Style(style.Width(style.Fill), style.Padding(12), style.Gap(8), style.Radius(10), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
									Children(func() {
										// Card Header: Name + Machine badge + Offline badge + Delete
										ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
											ui.Text(d.Name).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
											ui.Box().Style(style.Padding(1, 6), style.Radius(5), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
												ui.Text(groupMachineLabel(d.MachineID)).Style(style.FontSize(10), style.TextColor(pal.Muted), style.SingleLine(true))
											})
											if !hasAg {
												statusPill(pal, "离线", pal.Muted, pal.WellBg, false)
											}
											ui.Box().Style(style.Grow(1))
											delBtn := ui.ButtonBase().
												Key("grp-member-del-"+memberKey).
												Style(
													style.Width(24),
													style.Height(24),
													style.Radius(6),
													style.Align(style.Center),
													style.Justify(style.Center),
													style.Cursor(style.CursorPointer),
													style.Hover(style.Background(pal.RedSoft)),
												).
												Label("移除 " + d.Alias).
												Tooltip("移除该成员").
												Disabled(busy)
											delBtn.Children(func() { svgIcon("trash", 13, pal.Red) })
											delBtn.OnClick(func() {
												if busy {
													return
												}
												for idx := range p.groupCreateDrafts {
													if p.groupCreateDrafts[idx].Key == memberKey {
														p.groupCreateDrafts = append(p.groupCreateDrafts[:idx], p.groupCreateDrafts[idx+1:]...)
														p.groupCreateError = ""
														p.bump()
														break
													}
												}
											})
										})

										// Row 1: Alias + Role prompt
										aliasSig := p.strSig(aliasKey, &d.Alias)
										roleSig := p.strSig(roleKey, &d.Role)
										ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
											ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
												braunTextFieldSig(pal, aliasKey, "群内别名 *", "用于 @ 成员", aliasSig, false, func(v string) {
													if m := p.findGroupMemberDraft(memberKey); m != nil {
														m.Alias = v
													}
												})
											})
											ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
												braunTextFieldSig(pal, roleKey, "角色职责（可选）", "例如：架构审查 / 测试把关", roleSig, false, func(v string) {
													if m := p.findGroupMemberDraft(memberKey); m != nil {
														m.Role = v
													}
												})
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
											candsCopy := append([]api.Session(nil), candidates...)
											renderGroupSelect(
												pal,
												fmt.Sprintf("grp-m-fork-%d-%s", epoch, memberKey),
												"从已有会话分叉（可选）",
												d.SourceSessionID,
												"新建独立会话",
												srcOpts,
												busy || d.Locked,
												func(nextSrc string) {
													m := p.findGroupMemberDraft(memberKey)
													if m == nil {
														return
													}
													m.SourceSessionID = nextSrc
													for _, s := range candsCopy {
														if s.ID == nextSrc && strings.TrimSpace(s.Workspace) != "" {
															p.setStrField(wsFieldKey, &m.Workspace, strings.TrimSpace(s.Workspace))
															break
														}
													}
													p.bump()
												},
											)
										}

										// Row 3: Workspace input + quick-pick selector
										wsDisabled := busy || d.Locked || d.SourceSessionID != ""
										ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End)).Children(func() {
											ui.Box().Style(style.Grow(2), style.MinWidth(0)).Children(func() {
												if wsDisabled {
													ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
														ui.Text("工作路径").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted))
														dispWS := d.Workspace
														if dispWS == "" {
															dispWS = "继承来源/默认工作区"
														}
														ui.Box().Style(style.Width(style.Fill), style.Padding(6, 9), style.Radius(7), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Opacity(0.75)).Children(func() {
															ui.Text(dispWS).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
														})
													})
												} else {
													wsSig := p.strSig(wsFieldKey, &d.Workspace)
													braunTextFieldSig(pal, wsFieldKey, "工作路径", "输入或右侧快速选择工作路径", wsSig, false, func(v string) {
														if m := p.findGroupMemberDraft(memberKey); m != nil {
															m.Workspace = v
														}
													})
												}
											})
											if !wsDisabled && len(wsOpts) > 1 {
												ui.Box().Style(style.Width(150), style.NoShrink(true)).Children(func() {
													renderGroupSelect(
														pal,
														fmt.Sprintf("grp-m-wspick-%d-%s", epoch, memberKey),
														"快速选择",
														"",
														"已有工作区…",
														wsOpts,
														busy,
														func(pickedWS string) {
															if pickedWS == "" {
																return
															}
															if m := p.findGroupMemberDraft(memberKey); m != nil {
																p.setStrField(wsFieldKey, &m.Workspace, pickedWS)
																p.bump()
															}
														},
													)
												})
											}
										})

										if d.Locked {
											ui.Text("已有会话的成员不能更换工作区或分叉来源；需要变更时请移除后重新添加。").Style(style.FontSize(10.5), style.TextColor(pal.Muted))
										}
										if opt != nil && opt.Error != "" {
											ui.Text(opt.Error).Style(style.FontSize(10.5), style.TextColor(pal.Red))
										}

										// Row 4: Model / Thinking Effort / Approval Policy (3-column parity with CreateBotGroupDialog.tsx)
										ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
											renderGroupSelect(
												pal,
												fmt.Sprintf("grp-m-model-%d-%s", epoch, memberKey),
												"模型",
												d.ModelKey,
												modelPlaceholder,
												modelOpts,
												busy,
												func(nextModel string) {
													if m := p.findGroupMemberDraft(memberKey); m != nil {
														m.ModelKey = nextModel
														p.bump()
													}
												},
											)

											effVal := d.Effort
											effPlaceholder := "运行时默认"
											if agyMember {
												effVal = ""
												effPlaceholder = "随模型档位"
											}
											renderGroupSelect(
												pal,
												fmt.Sprintf("grp-m-effort-%d-%s", epoch, memberKey),
												"思考强度",
												effVal,
												effPlaceholder,
												groupReasoningEfforts,
												busy || agyMember,
												func(nextEff string) {
													if m := p.findGroupMemberDraft(memberKey); m != nil {
														m.Effort = nextEff
														p.bump()
													}
												},
											)

											renderGroupSelect(
												pal,
												fmt.Sprintf("grp-m-approval-%d-%s", epoch, memberKey),
												"审批模式",
												d.Approval,
												"每次询问",
												approvalOpts,
												busy,
												func(nextApp string) {
													if m := p.findGroupMemberDraft(memberKey); m != nil {
														m.Approval = nextApp
														p.bump()
													}
												},
											)
										})
									})
							}
						})

						if p.groupCreateError != "" {
							renderErrorBanner(pal, p.groupCreateError)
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
				draftCount := len(p.groupCreateDrafts)
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.NoShrink(true)).Children(func() {
					cancelBtn := keycapBtn(pal, "grp-create-cancel", "", "取消", "取消", busy)
					cancelBtn.OnClick(func() {
						if !busy {
							p.setGroupCreateOpen(false)
						}
					})
					ui.Dynamic(func() {
						canSubmit := !busy && strings.TrimSpace(nameSig.Get()) != "" && draftCount > 0
						submitBtn := primaryBtn(pal, "grp-create-submit", "check", submitText, !canSubmit)
						submitBtn.OnClick(func() {
							if canSubmit {
								p.submitCreateOrUpdateGroup(agentsMap)
							}
						})
					})
				})
			})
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
			p.bump()
			return
		}
		seenAlias[low] = true
	}

	desc := strings.TrimSpace(p.groupCreateDesc)
	editingID := strings.TrimSpace(p.groupCreateEditingID)
	draftsCopy := append([]groupMemberDraft(nil), p.groupCreateDrafts...)

	if p.client == nil {
		p.setGroupCreateOpen(false)
		return
	}
	p.groupCreateError = ""
	p.mu.Lock()
	p.groupCreateBusy = true
	p.groupActionBusy = "create"
	p.mu.Unlock()
	p.bump()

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
					p.notify()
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
		p.notify()
	}()
}
