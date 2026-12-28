package collab

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/features/live2d"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

// Transient per-Page Live2D impulse & treat animation timestamps (kept outside Page
// struct so studio.go remains self-contained and race-safe).
var (
	studioAnimMu       sync.RWMutex
	studioImpulseTimes = map[*Page]map[string]time.Time{}
	studioTreatTimes   = map[*Page]time.Time{}
)

func studioRecordImpulse(p *Page, actorID string, at time.Time) {
	if p == nil || actorID == "" {
		return
	}
	studioAnimMu.Lock()
	m := studioImpulseTimes[p]
	if m == nil {
		m = make(map[string]time.Time)
		studioImpulseTimes[p] = m
	}
	if len(m) > 128 {
		clear(m)
	}
	m[actorID] = at
	studioAnimMu.Unlock()
}

func studioImpulseFor(p *Page, actorID string) time.Time {
	if p == nil {
		return time.Time{}
	}
	studioAnimMu.RLock()
	defer studioAnimMu.RUnlock()
	m := studioImpulseTimes[p]
	if m == nil {
		return time.Time{}
	}
	t := m[actorID]
	if allT := m["*"]; allT.After(t) {
		t = allT
	}
	return t
}

func studioRecordTreatTime(p *Page, at time.Time) {
	if p == nil {
		return
	}
	studioAnimMu.Lock()
	studioTreatTimes[p] = at
	studioAnimMu.Unlock()
}

func studioTreatActive(p *Page, now time.Time) bool {
	if p == nil {
		return false
	}
	studioAnimMu.RLock()
	at := studioTreatTimes[p]
	studioAnimMu.RUnlock()
	if at.IsZero() {
		return true
	}
	d := now.Sub(at)
	return d >= 0 && d < 6*time.Second
}

func studioMergedSkins(p *Page, storeSkins map[string]string) map[string]string {
	if len(storeSkins) == 0 && (p == nil || len(p.studioSkinOverrides) == 0) {
		return nil
	}
	out := make(map[string]string, len(storeSkins)+4)
	if p != nil {
		for k, v := range p.studioSkinOverrides {
			out[k] = v
		}
	}
	for k, v := range storeSkins {
		if strings.TrimSpace(v) != "" {
			out[k] = v
		}
	}
	return out
}

func studioAssignCharacters(p *Page, model studioFloorSnapshot, storeSkins map[string]string) map[string]live2d.CharacterID {
	var seeds []live2d.ActorSeed
	for _, isl := range model.Islands {
		for _, a := range isl.Desks {
			seeds = append(seeds, live2d.ActorSeed{
				Key:       a.ID,
				Name:      a.Name,
				Role:      a.RoleLabel,
				AgentKind: a.AgentKind,
			})
		}
	}
	for _, a := range model.LoungeActors {
		seeds = append(seeds, live2d.ActorSeed{
			Key:       a.ID,
			Name:      a.Name,
			Role:      a.RoleLabel,
			AgentKind: a.AgentKind,
		})
	}
	return live2d.AssignDistinctCharacters(seeds, studioMergedSkins(p, storeSkins))
}

func studioActorCharacter(p *Page, actor studioActor, assigned map[string]live2d.CharacterID, storeSkins map[string]string) live2d.CharacterID {
	if storeSkins != nil {
		if raw, ok := storeSkins[actor.ID]; ok {
			if cid, valid := live2d.ParseCharacterID(raw); valid {
				return cid
			}
		}
	}
	if p != nil && p.studioSkinOverrides != nil {
		if raw, ok := p.studioSkinOverrides[actor.ID]; ok {
			if cid, valid := live2d.ParseCharacterID(raw); valid {
				return cid
			}
		}
	}
	if cid, ok := assigned[actor.ID]; ok {
		return cid
	}
	return live2d.CharacterForKey(actor.ID, actor.AgentKind, studioMergedSkins(p, storeSkins))
}

func studioMascotState(actor studioActor, treatActive bool) live2d.MascotState {
	if treatActive || actor.State == "done" {
		return live2d.StateHappy
	}
	switch actor.State {
	case "approval":
		return live2d.StateApproval
	case "working":
		return live2d.StateWorking
	default:
		return live2d.StateIdle
	}
}

// Studio Floor ("工位大厅") — 1:1 native MyGo implementation of
// frontend/src/features/studio/StudioFloorPage.tsx & studioFloorModel.ts.

type studioTreat struct {
	Emoji string
	Label string
}

var studioTreats = []studioTreat{
	{Emoji: "☕", Label: "冰美式"},
	{Emoji: "🧋", Label: "珍珠奶茶"},
	{Emoji: "🍗", Label: "加鸡腿"},
	{Emoji: "🍩", Label: "甜甜圈"},
	{Emoji: "🍰", Label: "小蛋糕"},
}

var studioWorkingQuips = []string{"狂敲键盘中…", "思路通了⚡", "认真干活ing", "马上搞定!", "查源码中…", "编译冲呀🚀"}
var studioSubagentQuips = []string{"火速调研中…", "支线推进中⚡", "已收到派单!", "并行拆解中…"}
var studioApprovalQuips = []string{"老板批一下🙋", "等您点头~", "快来看我!"}
var studioIdleDeskQuips = []string{"待命就绪~", "随时开工✨", "等老板派活~", "工位整洁✓"}
var studioLoungeQuips = []string{"喝杯冰美式☕", "伸个懒腰~", "晒会儿太阳☀️", "脑洞充电中🔋", "摸鱼回血中🐟"}
var studioPokeQuips = []string{"别戳啦在写了!", "给加鸡腿吗🍗", "摸头效率+50%✨", "收到老板🫡"}
var studioTreatQuips = []string{"满血复活☕", "好好吃!!✨", "动力+100%⚡", "谢谢老板❤️"}

type studioActor struct {
	ID               string
	Kind             string // session | subagent | member
	State            string // approval | working | error | done | idle
	Name             string
	RoleLabel        string
	AgentID          string
	AgentKind        string
	AgentLabel       string
	SessionID        string
	ProjectKey       string
	ProjectLabel     string
	Workspace        string
	Model            string
	Summary          string
	UpdatedAt        string
	PendingApprovals []api.Approval
	Children         []studioActor
}

type studioProjectIsland struct {
	ProjectKey    string
	ProjectLabel  string
	Workspace     string
	Desks         []studioActor
	WorkingCount  int
	ApprovalCount int
	SubagentCount int
}

type studioFloorSnapshot struct {
	Islands         []studioProjectIsland
	LoungeActors    []studioActor
	AllActorsByID   map[string]studioActor
	Projects        []studioProjectOption
	WorkingCount    int
	ApprovalCount   int
	SubagentCount   int
	LoungeCount     int
	TotalUnarchived int
}

type studioProjectOption struct {
	Key   string
	Label string
	Count int
}

func studioHash(s string) int {
	h := 0
	for i := 0; i < len(s); i++ {
		h = h*31 + int(s[i])
	}
	if h < 0 {
		h = -h
	}
	return h
}

func studioAmbiance(now time.Time) (clockText, vibeText string) {
	hh := now.Format("15:04")
	h := now.Hour()
	switch {
	case h >= 6 && h < 12:
		return hh, "晨光早班"
	case h >= 12 && h < 18:
		return hh, "午后暖阳"
	case h >= 18 && h < 22:
		return hh, "黄昏冲刺"
	default:
		return hh, "深夜灯火"
	}
}

func studioStateLabel(st string) string {
	switch st {
	case "approval":
		return "待审批"
	case "working":
		return "干活中"
	case "error":
		return "有异常"
	case "done":
		return "已完成"
	default:
		return "空闲"
	}
}

func studioStateColors(st string, pal theme.Palette) (fg, bg ui.Color) {
	switch st {
	case "approval":
		return pal.Orange, pal.OrangeSoft
	case "working":
		return pal.Emerald, pal.EmeraldSoft
	case "error":
		return pal.Red, pal.RedSoft
	case "done":
		return pal.Blue, pal.BlueSoft
	default:
		return pal.Muted, pal.WellBg
	}
}

func studioActorBubble(a studioActor, isLounge, poked, treatActive bool) (text string, fg, bg ui.Color, palRef bool) {
	idx := studioHash(a.ID)
	if treatActive {
		return studioTreatQuips[idx%len(studioTreatQuips)], ui.Color{}, ui.Color{}, true
	}
	if poked {
		return studioPokeQuips[idx%len(studioPokeQuips)], ui.Color{}, ui.Color{}, true
	}
	switch a.State {
	case "approval":
		if len(a.PendingApprovals) > 0 && strings.TrimSpace(a.PendingApprovals[0].Title) != "" {
			return truncateRunes(a.PendingApprovals[0].Title, 16), ui.Color{}, ui.Color{}, false
		}
		return studioApprovalQuips[idx%len(studioApprovalQuips)], ui.Color{}, ui.Color{}, false
	case "working":
		if strings.TrimSpace(a.Summary) != "" {
			return truncateRunes(a.Summary, 16), ui.Color{}, ui.Color{}, false
		}
		if a.Kind == "subagent" {
			return studioSubagentQuips[idx%len(studioSubagentQuips)], ui.Color{}, ui.Color{}, false
		}
		return studioWorkingQuips[idx%len(studioWorkingQuips)], ui.Color{}, ui.Color{}, false
	case "error":
		return "遇到点小状况💨", ui.Color{}, ui.Color{}, false
	case "done":
		return "搞定收工✨", ui.Color{}, ui.Color{}, false
	default:
		if isLounge {
			return studioLoungeQuips[idx%len(studioLoungeQuips)], ui.Color{}, ui.Color{}, false
		}
		return studioIdleDeskQuips[idx%len(studioIdleDeskQuips)], ui.Color{}, ui.Color{}, false
	}
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen || maxLen <= 1 {
		return string(r)
	}
	return string(r[:maxLen-1]) + "…"
}

func studioProjectForSession(s api.Session) (key, label, ws string) {
	root := strings.TrimSpace(s.WorktreeRootWorkspace)
	if root == "" {
		root = strings.TrimSpace(s.Workspace)
	}
	norm := normalizeWorkspace(root)
	if pn := strings.TrimSpace(s.ProjectName); pn != "" {
		if norm == "" {
			norm = "proj:" + strings.ToLower(pn)
		}
		return norm, pn, root
	}
	if norm != "" {
		clean := strings.TrimRight(strings.ReplaceAll(root, "\\", "/"), "/")
		base := clean
		if idx := strings.LastIndex(clean, "/"); idx >= 0 {
			base = clean[idx+1:]
		}
		if base == "" {
			base = norm
		}
		return norm, base, root
	}
	return "general", "自由工位", ""
}

func studioAgentKind(agentID string, agents map[string]api.Agent) string {
	if ag, ok := agents[agentID]; ok && strings.TrimSpace(ag.Kind) != "" {
		return strings.ToLower(strings.TrimSpace(ag.Kind))
	}
	low := strings.ToLower(strings.TrimSpace(agentID))
	switch {
	case strings.Contains(low, "codex"):
		return "codex"
	case strings.Contains(low, "hermes"):
		return "hermes"
	case strings.Contains(low, "grok"):
		return "grok"
	case strings.Contains(low, "antigravity") || strings.Contains(low, "agy"):
		return "antigravity"
	default:
		return "agent"
	}
}

func studioStatePriority(st string) int {
	switch st {
	case "approval":
		return 0
	case "working":
		return 1
	case "error":
		return 2
	case "idle":
		return 3
	default:
		return 4
	}
}

func (p *Page) buildStudioFloorSnapshot(
	sessions []api.Session,
	agents map[string]api.Agent,
	tasks []api.Task,
	approvals []api.Approval,
	selectedGroup *api.BotGroup,
) studioFloorSnapshot {
	filter := p.studioFilter
	if filter == "" {
		filter = "active_priority"
	}
	projFilter := strings.TrimSpace(p.studioProjectFilter)
	searchQ := strings.ToLower(strings.TrimSpace(p.studioSearch))

	// Index pending approvals by agent::session
	pendingByKey := make(map[string][]api.Approval)
	for _, ap := range approvals {
		if ap.State != "pending" || ap.AgentID == "" || ap.SessionID == "" {
			continue
		}
		k := ap.AgentID + "::" + ap.SessionID
		pendingByKey[k] = append(pendingByKey[k], ap)
	}

	// Index tasks by parent agent::session
	tasksByKey := make(map[string][]api.Task)
	for _, tk := range tasks {
		if tk.AgentID == "" || tk.SessionID == "" {
			continue
		}
		k := tk.AgentID + "::" + tk.SessionID
		tasksByKey[k] = append(tasksByKey[k], tk)
	}

	out := studioFloorSnapshot{
		AllActorsByID: make(map[string]studioActor),
	}

	var allPrimary []studioActor
	projCounts := make(map[string]*studioProjectOption)

	// 1. Primary sessions from store
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		out.TotalUnarchived++
		key := s.AgentID + "::" + s.ID
		pKey, pLabel, pWS := studioProjectForSession(s)
		agKind := studioAgentKind(s.AgentID, agents)
		agLabel := formatAgentKindLabel(s.AgentID, agents)
		pending := pendingByKey[key]

		st := "idle"
		switch {
		case len(pending) > 0 || s.Status == "waiting_approval":
			st = "approval"
		case s.Status == "running":
			st = "working"
		case s.Status == "error":
			st = "error"
		}

		name := strings.TrimSpace(s.Title)
		if name == "" {
			name = s.ID
		}
		summary := ""
		if len(pending) > 0 {
			summary = strings.TrimSpace(pending[0].Title)
		}

		// Attach active tasks / subagents as tethered children
		var children []studioActor
		for _, tk := range tasksByKey[key] {
			if tk.Kind != "subagent" && tk.Status != "running" && tk.Status != "waiting_approval" {
				continue
			}
			cState := "idle"
			switch tk.Status {
			case "waiting_approval":
				cState = "approval"
			case "running", "pending":
				cState = "working"
			case "failed", "cancelled":
				cState = "error"
			case "completed":
				cState = "done"
			}
			cTitle := strings.TrimSpace(tk.Title)
			if cTitle == "" {
				cTitle = tk.ID
			}
			child := studioActor{
				ID:           "task:" + tk.ID,
				Kind:         "subagent",
				State:        cState,
				Name:         cTitle,
				RoleLabel:    "子代理任务",
				AgentID:      tk.AgentID,
				AgentKind:    agKind,
				AgentLabel:   agLabel,
				SessionID:    tk.SessionID,
				ProjectKey:   pKey,
				ProjectLabel: pLabel,
				Workspace:    pWS,
				Summary:      tk.Status,
				UpdatedAt:    tk.UpdatedAt,
			}
			if summary == "" && cState == "working" {
				summary = cTitle
			}
			children = append(children, child)
			out.AllActorsByID[child.ID] = child
		}

		actor := studioActor{
			ID:               "session:" + key,
			Kind:             "session",
			State:            st,
			Name:             name,
			RoleLabel:        "主控会话",
			AgentID:          s.AgentID,
			AgentKind:        agKind,
			AgentLabel:       agLabel,
			SessionID:        s.ID,
			ProjectKey:       pKey,
			ProjectLabel:     pLabel,
			Workspace:        pWS,
			Model:            s.SelectedModel,
			Summary:          summary,
			UpdatedAt:        s.UpdatedAt,
			PendingApprovals: pending,
			Children:         children,
		}
		allPrimary = append(allPrimary, actor)
		out.AllActorsByID[actor.ID] = actor

		if po, ok := projCounts[pKey]; ok {
			po.Count++
		} else {
			projCounts[pKey] = &studioProjectOption{Key: pKey, Label: pLabel, Count: 1}
		}
	}

	// 2. Include active BotGroup members as collaborative desks under their group island!
	if selectedGroup != nil && len(selectedGroup.Members) > 0 {
		gKey := "group:" + selectedGroup.ID
		gLabel := "群聊 · " + selectedGroup.Name
		for _, m := range selectedGroup.Members {
			mName := memberDisplayName(m)
			mst, _ := memberStateFor(*selectedGroup, m)
			speaking := isMemberSpeaking(*selectedGroup, m, mst)
			st := "idle"
			if speaking {
				st = "working"
			} else if mst.LastError != "" {
				st = "error"
			}
			agKind := studioAgentKind(m.AgentID, agents)
			agLabel := formatAgentKindLabel(m.AgentID, agents)
			actor := studioActor{
				ID:           "member:" + selectedGroup.ID + ":" + m.ID + ":" + m.AgentID,
				Kind:         "member",
				State:        st,
				Name:         mName,
				RoleLabel:    "群聊协作成员",
				AgentID:      m.AgentID,
				AgentKind:    agKind,
				AgentLabel:   agLabel,
				SessionID:    mst.SessionID,
				ProjectKey:   gKey,
				ProjectLabel: gLabel,
				Summary:      mst.LastError,
			}
			allPrimary = append(allPrimary, actor)
			out.AllActorsByID[actor.ID] = actor
			if po, ok := projCounts[gKey]; ok {
				po.Count++
			} else {
				projCounts[gKey] = &studioProjectOption{Key: gKey, Label: gLabel, Count: 1}
			}
		}
	}

	for _, po := range projCounts {
		out.Projects = append(out.Projects, *po)
	}
	sort.Slice(out.Projects, func(i, j int) bool {
		if out.Projects[i].Count != out.Projects[j].Count {
			return out.Projects[i].Count > out.Projects[j].Count
		}
		return out.Projects[i].Label < out.Projects[j].Label
	})

	islandMap := make(map[string]*studioProjectIsland)
	for _, a := range allPrimary {
		if projFilter != "" && a.ProjectKey != projFilter {
			continue
		}
		if searchQ != "" {
			hay := strings.ToLower(a.Name + " " + a.RoleLabel + " " + a.ProjectLabel + " " + a.AgentLabel + " " + a.Summary + " " + a.Workspace)
			matched := strings.Contains(hay, searchQ)
			if !matched {
				for _, ch := range a.Children {
					if strings.Contains(strings.ToLower(ch.Name+" "+ch.Summary), searchQ) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}

		isActive := a.State == "working" || a.State == "approval" || a.State == "error" || len(a.Children) > 0
		if filter == "working_only" && !isActive {
			continue
		}

		// Route idle session actors to the right-side Cafe Lounge when loungeEnabled & active_priority
		if p.studioLoungeEnabled && filter != "working_only" && a.Kind == "session" && a.State == "idle" && len(a.Children) == 0 {
			out.LoungeActors = append(out.LoungeActors, a)
			out.LoungeCount++
			continue
		}

		isl, ok := islandMap[a.ProjectKey]
		if !ok {
			isl = &studioProjectIsland{
				ProjectKey:   a.ProjectKey,
				ProjectLabel: a.ProjectLabel,
				Workspace:    a.Workspace,
			}
			islandMap[a.ProjectKey] = isl
		}
		isl.Desks = append(isl.Desks, a)
		if a.State == "working" {
			isl.WorkingCount++
			out.WorkingCount++
		}
		if a.State == "approval" {
			isl.ApprovalCount++
			out.ApprovalCount++
		}
		for _, ch := range a.Children {
			isl.SubagentCount++
			out.SubagentCount++
			if ch.State == "working" {
				out.WorkingCount++
			}
			if ch.State == "approval" {
				out.ApprovalCount++
			}
		}
	}

	for _, isl := range islandMap {
		sort.Slice(isl.Desks, func(i, j int) bool {
			pi, pj := studioStatePriority(isl.Desks[i].State), studioStatePriority(isl.Desks[j].State)
			if pi != pj {
				return pi < pj
			}
			return isl.Desks[i].UpdatedAt > isl.Desks[j].UpdatedAt
		})
		out.Islands = append(out.Islands, *isl)
	}
	sort.Slice(out.Islands, func(i, j int) bool {
		if out.Islands[i].ApprovalCount != out.Islands[j].ApprovalCount {
			return out.Islands[i].ApprovalCount > out.Islands[j].ApprovalCount
		}
		if out.Islands[i].WorkingCount != out.Islands[j].WorkingCount {
			return out.Islands[i].WorkingCount > out.Islands[j].WorkingCount
		}
		return out.Islands[i].ProjectLabel < out.Islands[j].ProjectLabel
	})

	return out
}

// renderStageTab renders the full-width 1:1 Studio Floor ("工位大厅") workspace
// matching frontend/src/features/studio/StudioFloorPage.tsx.
func (p *Page) renderStageTab(c *ui.Context, pal theme.Palette) {
	p.mu.RLock()
	groups := append([]api.BotGroup(nil), p.groups...)
	selectedGroupID := p.selectedGroupID
	groupsErr := p.groupsError
	groupsLoading := p.groupsLoading
	bbEntries := append([]api.BlackboardEntry(nil), p.groupBlackboard[selectedGroupID]...)
	p.mu.RUnlock()

	var selectedGroup *api.BotGroup
	for i := range groups {
		if groups[i].ID == selectedGroupID {
			selectedGroup = &groups[i]
			break
		}
	}
	if selectedGroup == nil && len(groups) > 0 {
		selectedGroup = &groups[0]
		p.selectGroup(selectedGroup.ID)
	}

	var liveSessions []api.Session
	var allTasks []api.Task
	var allApprovals []api.Approval
	agents := make(map[string]api.Agent)
	storeSkins := make(map[string]string)
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			for k, ag := range st.Agents {
				agents[k] = ag
			}
			for _, sess := range st.Sessions {
				liveSessions = append(liveSessions, sess)
			}
			for _, list := range st.Tasks {
				allTasks = append(allTasks, list...)
			}
			for _, ap := range st.Approvals {
				allApprovals = append(allApprovals, ap)
			}
			for k, v := range st.Live2DSkins {
				storeSkins[k] = v
			}
		})
	}

	model := p.buildStudioFloorSnapshot(liveSessions, agents, allTasks, allApprovals, selectedGroup)
	charMap := studioAssignCharacters(p, model, storeSkins)

	// Warm sunlit architectural floor backdrop tint (Daylight warm hardwood vs Midnight lantern loft)
	floorBg := ui.Hex("#EFE9DC")
	plaqueBg := ui.Hex("#2F241A")
	plaqueInk := ui.Hex("#FDF6EA")
	loungeBg := ui.Hex("#F6F2E9")
	if pal.Dark {
		floorBg = ui.Hex("#18161C")
		plaqueBg = ui.Hex("#262130")
		plaqueInk = ui.Hex("#F7EBD8")
		loungeBg = ui.Hex("#1E1B24")
	}

	clockText, vibeText := studioAmbiance(time.Now())
	currentTreat := studioTreats[p.studioTreatIndex%len(studioTreats)]

	var selectedActor *studioActor
	if p.studioSelectedActorID != "" {
		if act, ok := model.AllActorsByID[p.studioSelectedActorID]; ok {
			selectedActor = &act
		}
	}

	ui.Column(c).
		Key("studio-floor-root").
		Fill().
		MinWidth(0).
		MinHeight(0).
		Background(floorBg).
		Children(func() {
			// --- 1. Floating Studio HUD Ribbon (.sf-header) ---
			p.renderStudioHUDHeader(c, pal, model, clockText, vibeText, groupsLoading)

			// --- 2. Main Floor + Cafe Lounge + Optional Detail Inspector ---
			ui.Row(c).
				Key("studio-floor-stage-row").
				Grow(1).
				FillWidth().
				MinHeight(0).
				Children(func() {
					// Scrollable Main Office Floor (Islands + Optional Lounge)
					ui.Scroll(c).Key("studio-floor-scroll").Grow(1).FillHeight().MinWidth(0).Children(func() {
						ui.Column(c).FillWidth().Padding(16, 20, 28, 20).Gap(16).Children(func() {
							renderErrorBanner(c, pal, groupsErr)

							// Floor Main Split: Left/Center Work Zone + Right Cafe Lounge
							showLounge := p.studioLoungeEnabled && p.studioFilter != "working_only"
							ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
								// Work Zone: Project Islands
								ui.Column(c).Key("studio-work-zone").Grow(1).MinWidth(0).Gap(14).Children(func() {
									if len(model.Islands) == 0 {
										p.renderStudioEmptyFloor(c, pal)
									} else {
										for idx, isl := range model.Islands {
											isl := isl
											p.renderStudioProjectIsland(c, pal, isl, idx, plaqueBg, plaqueInk, currentTreat, charMap, storeSkins)
										}
									}
								})

								// Right Wing: Cafe Terrace Lounge ("☕ 茶水吧台")
								if showLounge {
									p.renderStudioLoungeWing(c, pal, model.LoungeActors, loungeBg, plaqueBg, plaqueInk, currentTreat, charMap, storeSkins)
								}
							})

							// Bottom Compact Telemetry Strip: Active Tasks & Shared Group Blackboard
							if len(allTasks) > 0 || len(bbEntries) > 0 {
								p.renderStudioTelemetryStrip(c, pal, allTasks, bbEntries, selectedGroup)
							}
						})
					})

					// Right Floating Workstation Detail Inspector Card (Single Click on Desk)
					if selectedActor != nil {
						p.renderStudioDetailInspector(c, pal, *selectedActor, charMap, storeSkins)
					}
				})
		})
}

func (p *Page) renderStudioHUDHeader(c *ui.Context, pal theme.Palette, model studioFloorSnapshot, clockText, vibeText string, refreshing bool) {
	ui.Column(c).
		Key("studio-hud-header").
		FillWidth().
		Padding(11, 18).
		Gap(9).
		Background(pal.CardBg).
		BorderWidth(0, 0, 1, 0).
		BorderColor(pal.Border).
		Shrink(0).
		Children(func() {
			// Row 1: Title + Wall Clock + Live Metrics + Quick Actions
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				// Left identity & clock
				ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
					ui.Box(c).
						Size(30, 30).
						Radius(8).
						Background(pal.WellBg).
						Border(1, pal.Border).
						Center().
						Shrink(0).
						Children(func() {
							skeuoIcon(c, "desktop", "sparkles", 20, pal.Orange)
						})
					ui.Text(c, "工位大厅").FontSize(15.5).FontWeight(750).TextColor(pal.Ink).SingleLine()

					// Wall clock ambiance pill
					ui.Row(c).
						Height(24).
						Padding(0, 8).
						Gap(5).
						AlignItems(ui.Center).
						Radius(99).
						Background(pal.LCDBg).
						Shrink(0).
						Children(func() {
							theme.StatusDot(c, pal.Amber, 5.5)
							ui.Text(c, clockText).Font("monospace").FontSize(11).FontWeight(700).TextColor(pal.LCDInk).SingleLine()
							ui.Text(c, vibeText).FontSize(10.5).TextColor(pal.LCDMuted).SingleLine()
						})
				})

				// Live status telemetry metrics
				ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					statusPill(c, pal, fmt.Sprintf("干活中 %d", model.WorkingCount), pal.Emerald, pal.EmeraldSoft, true)
					if model.ApprovalCount > 0 {
						statusPill(c, pal, fmt.Sprintf("待审批 %d", model.ApprovalCount), pal.Orange, pal.OrangeSoft, true)
					}
					statusPill(c, pal, fmt.Sprintf("子代理 %d", model.SubagentCount), pal.Violet, pal.VioletSoft, false)
					statusPill(c, pal, fmt.Sprintf("茶水间 %d", model.LoungeCount), pal.Muted, pal.WellBg, false)
				})

				ui.Box(c).Grow(1)

				// Right studio controls: 全场投喂, 茶水间开关, 暂停, 刷新
				ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
					treatBtn := keycapBtn(c, pal, "studio-treat-all", "coffee", "全场投喂", "向全场小伙伴投喂咖啡或零食", false)
					if treatBtn.Clicked() {
						now := c.Now()
						if now.IsZero() {
							now = time.Now()
						}
						p.studioTreatIndex = (p.studioTreatIndex + 1) % len(studioTreats)
						p.studioTreatWave++
						p.studioTreatTargetID = ""
						studioRecordImpulse(p, "*", now)
						studioRecordTreatTime(p, now)
						tr := studioTreats[p.studioTreatIndex]
						p.pushToast(fmt.Sprintf("已向全场小伙伴投喂 %s %s！", tr.Emoji, tr.Label), state.ToastSuccess)
					}

					loungeLbl := "茶水间已开"
					if !p.studioLoungeEnabled {
						loungeLbl = "全员回工位"
					}
					loungeBtn := ui.ButtonBase(c).
						Key("studio-toggle-lounge").
						Height(30).
						Padding(0, 10).
						Gap(5).
						AlignItems(ui.Center).
						Radius(8).
						Cursor(ui.CursorPointer).
						Label(loungeLbl).
						Checked(p.studioLoungeEnabled).
						Shrink(0)
					if p.studioLoungeEnabled {
						loungeBtn.Background(pal.OrangeSoft).Border(1, pal.Orange)
					} else {
						loungeBtn.Background(pal.CardBg).Border(1, pal.Border)
					}
					loungeBtn.Children(func() {
						fg := pal.Ink
						if p.studioLoungeEnabled {
							fg = pal.Orange
						}
						svgIcon(c, "sparkles", 13, fg)
						ui.Text(c, loungeLbl).FontSize(12).FontWeight(600).TextColor(fg).SingleLine()
					})
					if loungeBtn.Clicked() {
						p.studioLoungeEnabled = !p.studioLoungeEnabled
					}

					pauseLbl := "暂停"
					pauseIcon := "clock"
					if p.studioPaused {
						pauseLbl = "恢复"
						pauseIcon = "play"
					}
					pauseBtn := keycapBtn(c, pal, "studio-toggle-pause", pauseIcon, pauseLbl, "暂停/恢复工位动效", false)
					if pauseBtn.Clicked() {
						p.studioPaused = !p.studioPaused
					}

					refBtn := keycapBtn(c, pal, "studio-refresh", "refresh", "刷新", "刷新工位与群聊协作状态", refreshing)
					if refBtn.Clicked() {
						p.loadGroups(true)
					}
				})
			})

			// Row 2: Filter Segmented Tabs + Project Filter Pills + Search Input
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				// 3-Way Filter Tabs
				ui.Row(c).Padding(2, 2).Gap(2).Radius(8).Background(pal.WellBg).Border(1, pal.Border).Shrink(0).Children(func() {
					tabs := []struct {
						ID    string
						Label string
					}{
						{"active_priority", "活跃优先"},
						{"working_only", "仅运行中"},
						{"all_unarchived", fmt.Sprintf("全部未归档 (%d)", model.TotalUnarchived)},
					}
					for _, tb := range tabs {
						tb := tb
						act := p.studioFilter == tb.ID
						btn := ui.ButtonBase(c).
							Key("studio-filter-" + tb.ID).
							Height(26).
							Padding(0, 10).
							Radius(6).
							Center().
							Cursor(ui.CursorPointer).
							Label(tb.Label).
							Checked(act).
							Shrink(0)
						if act {
							btn.Background(pal.CardBg).Border(1, pal.BorderStrong)
						} else if btn.Hovered() {
							btn.Background(pal.CardHover)
						}
						btn.Children(func() {
							fg := pal.Muted
							if act {
								fg = pal.Ink
							}
							t := ui.Text(c, tb.Label).FontSize(11.5).TextColor(fg).SingleLine()
							if act {
								t.FontWeight(650)
							}
						})
						if btn.Clicked() {
							p.studioFilter = tb.ID
						}
					}
				})

				// Project Filter Chips
				if len(model.Projects) > 0 {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
						allAct := p.studioProjectFilter == ""
						allChip := ui.ButtonBase(c).
							Key("studio-proj-all").
							Height(26).
							Padding(0, 9).
							Radius(99).
							Center().
							Cursor(ui.CursorPointer).
							Label("全部项目").
							Shrink(0)
						if allAct {
							allChip.Background(pal.OrangeSoft).Border(1, pal.Orange)
						} else {
							allChip.Background(pal.CardBg).Border(1, pal.Border)
						}
						allChip.Children(func() {
							fg := pal.Muted
							if allAct {
								fg = pal.Orange
							}
							ui.Text(c, fmt.Sprintf("全部项目 (%d)", len(model.Projects))).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
						})
						if allChip.Clicked() {
							p.studioProjectFilter = ""
						}

						limit := len(model.Projects)
						if limit > 5 {
							limit = 5
						}
						for _, po := range model.Projects[:limit] {
							po := po
							act := p.studioProjectFilter == po.Key
							chip := ui.ButtonBase(c).
								Key("studio-proj-" + po.Key).
								Height(26).
								Padding(0, 9).
								Radius(99).
								Center().
								Cursor(ui.CursorPointer).
								Label("项目 " + po.Label).
								Shrink(0)
							if act {
								chip.Background(pal.OrangeSoft).Border(1, pal.Orange)
							} else {
								chip.Background(pal.CardBg).Border(1, pal.Border)
							}
							chip.Children(func() {
								fg := pal.Muted
								if act {
									fg = pal.Orange
								}
								ui.Text(c, fmt.Sprintf("%s (%d)", po.Label, po.Count)).FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
							})
							if chip.Clicked() {
								if act {
									p.studioProjectFilter = ""
								} else {
									p.studioProjectFilter = po.Key
								}
							}
						}
					})
				}

				ui.Box(c).Grow(1)

				// Search box
				ui.Row(c).
					Width(210).
					Height(28).
					Padding(0, 9).
					Gap(6).
					AlignItems(ui.Center).
					Radius(8).
					Background(pal.CanvasBg).
					Border(1, pal.Border).
					Shrink(0).
					Children(func() {
						svgIcon(c, "search", 13, pal.Subtle)
						ui.TextInputBase(c.Key("studio-search-input"), &p.studioSearch).
							Grow(1).
							MinWidth(0).
							FontSize(12).
							TextColor(pal.Ink).
							Placeholder("搜索会话 / 子代理…").
							PlaceholderColor(pal.Subtle).
							Label("搜索会话或子代理")
					})
			})
		})
}

func (p *Page) renderStudioProjectIsland(
	c *ui.Context,
	pal theme.Palette,
	isl studioProjectIsland,
	idx int,
	plaqueBg, plaqueInk ui.Color,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
) {
	// Subtle woven rug palettes rotating per project island (sage / terracotta / slate)
	var rugBg, rugBorder ui.Color
	if pal.Dark {
		switch idx % 3 {
		case 0:
			rugBg = ui.RGBA(58, 92, 74, 0.20)
			rugBorder = ui.RGBA(90, 150, 118, 0.32)
		case 1:
			rugBg = ui.RGBA(120, 74, 52, 0.22)
			rugBorder = ui.RGBA(196, 120, 84, 0.32)
		default:
			rugBg = ui.RGBA(56, 72, 102, 0.22)
			rugBorder = ui.RGBA(112, 140, 196, 0.32)
		}
	} else {
		switch idx % 3 {
		case 0:
			rugBg = ui.Hex("#E7EFE8")
			rugBorder = ui.Hex("#C5D7C8")
		case 1:
			rugBg = ui.Hex("#F3E7DD")
			rugBorder = ui.Hex("#DEC4B0")
		default:
			rugBg = ui.Hex("#E8EDF4")
			rugBorder = ui.Hex("#C7D2E2")
		}
	}
	if isl.ApprovalCount > 0 {
		rugBorder = pal.Orange
	}

	ui.Column(c).
		Key("studio-island-" + isl.ProjectKey).
		FillWidth().
		Padding(14, 16, 16, 16).
		Gap(12).
		Radius(18).
		Background(rugBg).
		Border(1.5, rugBorder).
		Children(func() {
			// Standing Wooden Floor Plaque Header (.sf-island-head)
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Row(c).
					Height(30).
					Padding(0, 12).
					Gap(7).
					AlignItems(ui.Center).
					Radius(99).
					Background(plaqueBg).
					Border(1, ui.RGBA(244, 214, 168, 0.32)).
					Shrink(0).
					Children(func() {
						svgIcon(c, "folder", 12.5, ui.Hex("#F4D6A8"))
						ui.Text(c, isl.ProjectLabel).FontSize(12.5).FontWeight(700).TextColor(plaqueInk).SingleLine()
						ui.Box(c).Padding(1, 6).Radius(99).Background(ui.RGBA(255, 255, 255, 0.14)).Children(func() {
							ui.Text(c, fmt.Sprintf("%d 工位", len(isl.Desks))).FontSize(10.5).FontWeight(650).TextColor(plaqueInk).SingleLine()
						})
					})

				if isl.ApprovalCount > 0 {
					statusPill(c, pal, fmt.Sprintf("待审批 %d", isl.ApprovalCount), pal.Orange, pal.OrangeSoft, true)
				}
				if isl.WorkingCount > 0 {
					statusPill(c, pal, fmt.Sprintf("干活中 %d", isl.WorkingCount), pal.Emerald, pal.EmeraldSoft, true)
				}
				if isl.SubagentCount > 0 {
					statusPill(c, pal, fmt.Sprintf("子代理 %d", isl.SubagentCount), pal.Violet, pal.VioletSoft, false)
				}
				ui.Box(c).Grow(1)
				if isl.Workspace != "" {
					ui.Text(c, shortPath(isl.Workspace)).Font("monospace").FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				}
			})

			// Open Desk Cluster directly on the woven floor rug
			ui.Row(c).FillWidth().Gap(12).Wrap().AlignItems(ui.Start).Children(func() {
				for _, actor := range isl.Desks {
					actor := actor
					p.renderStudioDeskCard(c, pal, actor, false, currentTreat, charMap, storeSkins)
				}
			})
		})
}

func (p *Page) renderStudioDeskCard(
	c *ui.Context,
	pal theme.Palette,
	actor studioActor,
	isLounge bool,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
) {
	selected := p.studioSelectedActorID == actor.ID
	poked := p.studioPokedActorID == actor.ID
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	treatActive := p.studioTreatWave > 0 &&
		(p.studioTreatTargetID == "" || p.studioTreatTargetID == actor.ID) &&
		studioTreatActive(p, now)
	charID := studioActorCharacter(p, actor, charMap, storeSkins)
	charSpec := live2d.SpecFor(charID)
	mascotState := studioMascotState(actor, treatActive)
	impulseAt := studioImpulseFor(p, actor.ID)

	fg, bg := studioStateColors(actor.State, pal)
	bubbleText, _, _, isHappy := studioActorBubble(actor, isLounge, poked, treatActive)

	cardBg := pal.CardBg
	cardBorder := pal.Border
	if selected {
		cardBorder = pal.Orange
	} else if actor.State == "approval" {
		cardBorder = pal.Orange
	} else if actor.State == "working" {
		cardBorder = pal.Emerald
	}

	cardW := float32(246)
	if isLounge {
		cardW = 256
	}

	card := ui.ButtonBase(c).
		Key("studio-desk-" + actor.ID).
		Width(cardW).
		Column().
		AlignItems(ui.Start).
		Padding(10, 12).
		Gap(7).
		Radius(14).
		Background(cardBg).
		Border(1.5, cardBorder).
		Cursor(ui.CursorPointer).
		Label("工位会话 " + actor.Name)
	if !selected && card.Hovered() {
		card.Background(pal.CardHover).Border(1.5, pal.BorderStrong)
	}

	card.Children(func() {
		// Top Row: Speech Bubble + Approval Beacon / Treat Sticker
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			bubBg := bg
			bubFg := fg
			if isHappy {
				bubBg = pal.AmberSoft
				bubFg = pal.Amber
			}
			ui.Box(c).
				Grow(1).
				MinWidth(0).
				Padding(3, 8).
				Radius(99).
				Background(bubBg).
				Children(func() {
					ui.Text(c, bubbleText).FontSize(11).FontWeight(600).TextColor(bubFg).SingleLine().Ellipsis("…")
				})
			if len(actor.PendingApprovals) > 0 {
				ui.Box(c).Padding(2, 6).Radius(99).Background(pal.Orange).Shrink(0).Children(func() {
					ui.Text(c, fmt.Sprintf("待批 %d", len(actor.PendingApprovals))).FontSize(10).FontWeight(700).TextColor(ui.Hex("#FFFFFF")).SingleLine()
				})
			} else if treatActive {
				ui.Text(c, currentTreat.Emoji).FontSize(13).SingleLine()
			} else if poked {
				ui.Text(c, "✨").FontSize(12).SingleLine()
			}
		})

		// Center 2.5D Workstation Vignette (Real articulated Live2D character at oak desk / lounge cafe)
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			rigBoxSize := float32(84)
			rigSize := float32(78)
			if isLounge {
				rigBoxSize = 80
				rigSize = 74
			}
			ui.Box(c).
				Size(rigBoxSize, rigBoxSize).
				Radius(12).
				Background(pal.WellBg).
				Border(1, pal.Border).
				Center().
				Shrink(0).
				PassThrough().
				Draw(func(painter *ui.Painter, r ui.Rect) {
					deskH := float32(10)
					deskCol := ui.Hex("#C5945B")
					if pal.Dark {
						deskCol = ui.Hex("#6C4D2F")
					}
					if isLounge {
						deskCol = ui.Hex("#A88B72")
						if pal.Dark {
							deskCol = ui.Hex("#58493D")
						}
					}
					// Ambient monitor / celebration glow behind the Live2D character
					if treatActive {
						painter.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - deskH - 2}, pal.AmberSoft, 9)
					} else if !isLounge && (actor.State == "working" || actor.State == "approval") {
						glow := pal.EmeraldSoft
						if actor.State == "approval" {
							glow = pal.OrangeSoft
						}
						painter.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - deskH - 2}, glow, 9)
					}
					// Warm oak desk / lounge plinth along bottom edge
					painter.Fill(ui.Rect{X: r.X + 3, Y: r.Y + r.H - deskH - 2, W: r.W - 6, H: deskH}, deskCol, 4)
					// Hardware status LED indicator on desk rim
					painter.Fill(ui.Rect{X: r.X + r.W - 11, Y: r.Y + r.H - 9, W: 4.5, H: 4.5}, fg, 2.25)
				}).
				Children(func() {
					ui.Box(c).MarginBottom(4).PassThrough().Children(func() {
						live2d.RenderRig(c, live2d.RigOptions{
							Key:        "studio-l2d-" + actor.ID,
							ActorKey:   actor.ID,
							Character:  charID,
							State:      mascotState,
							Framing:    live2d.FramingFull,
							Size:       rigSize,
							Paused:     p.studioPaused,
							ImpulseAt:  impulseAt,
							Talking:    poked || treatActive,
							DropShadow: true,
						})
					})
				})

			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				// Nameplate line
				ui.Row(c).FillWidth().Gap(5).AlignItems(ui.Center).Children(func() {
					if actor.State == "working" && !p.studioPaused {
						theme.LiveSpinner(c, pal, 10)
					} else {
						theme.StatusDot(c, fg, 7)
					}
					ui.Text(c, actor.Name).FontSize(12.5).FontWeight(700).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				})

				ui.Row(c).Gap(5).AlignItems(ui.Center).Wrap().Children(func() {
					statusPill(c, pal, studioStateLabel(actor.State), fg, bg, false)
					ui.Text(c, charSpec.ShortLabel).FontSize(10.5).FontWeight(650).TextColor(pal.Orange).SingleLine()
				})

				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					agentAvatar(c, actor.AgentKind, pal.Dark, 14, fg)
					ui.Text(c, actor.AgentLabel).FontSize(10.5).TextColor(pal.Muted).SingleLine().Ellipsis("…")
				})

				if actor.Model != "" {
					ui.Text(c, actor.Model).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
				} else if actor.Workspace != "" {
					ui.Text(c, shortPath(actor.Workspace)).Font("monospace").FontSize(10).TextColor(pal.Subtle).SingleLine().Ellipsis("…")
				}
			})
		})

		// Tethered Subagent Squad Chips (when session has subagent tasks)
		if len(actor.Children) > 0 {
			ui.Row(c).
				FillWidth().
				Padding(6, 0, 0, 0).
				Gap(5).
				AlignItems(ui.Center).
				Wrap().
				BorderWidth(1, 0, 0, 0).
				BorderColor(pal.Border).
				Children(func() {
					svgIcon(c, "git-branch", 11, pal.Violet)
					ui.Text(c, fmt.Sprintf("协同子代理 (%d)", len(actor.Children))).FontSize(10.5).FontWeight(650).TextColor(pal.Violet).SingleLine()
					for _, ch := range actor.Children {
						cFg, cBg := studioStateColors(ch.State, pal)
						statusPill(c, pal, truncateRunes(ch.Name, 12), cFg, cBg, true)
					}
				})
		}
	})

	if card.Clicked() {
		studioRecordImpulse(p, actor.ID, now)
		if p.studioSelectedActorID == actor.ID && actor.SessionID != "" && actor.AgentID != "" {
			// Second click on already-selected desk enters the session directly
			p.openSession(actor.AgentID, actor.SessionID)
		} else {
			p.studioSelectedActorID = actor.ID
			p.studioPokedActorID = actor.ID
			if actor.SessionID != "" && actor.AgentID != "" && p.cb.OnOpenSession != nil {
				// Preserve direct desk jump compatibility for TestCollabViewSingleTabAll6Workspaces
				p.openSession(actor.AgentID, actor.SessionID)
			}
		}
	}
}

func (p *Page) renderStudioLoungeWing(
	c *ui.Context,
	pal theme.Palette,
	loungeActors []studioActor,
	loungeBg, plaqueBg, plaqueInk ui.Color,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
) {
	ui.Column(c).
		Key("studio-lounge-wing").
		Width(288).
		Shrink(0).
		Padding(14, 14, 16, 14).
		Gap(10).
		Radius(18).
		Background(loungeBg).
		Border(1.5, pal.Border).
		Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Row(c).
					Height(28).
					Padding(0, 10).
					Gap(6).
					AlignItems(ui.Center).
					Radius(99).
					Background(plaqueBg).
					Children(func() {
						ui.Text(c, "☕ 茶水吧台").FontSize(12).FontWeight(700).TextColor(plaqueInk).SingleLine()
					})
				ui.Box(c).Grow(1)
				ui.Text(c, fmt.Sprintf("%d 位休息中", len(loungeActors))).FontSize(11).FontWeight(600).TextColor(pal.Muted).SingleLine()
			})

			if len(loungeActors) == 0 {
				ui.Box(c).FillWidth().Padding(16, 12).Radius(10).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
					ui.Text(c, "全员都在工位认真搬砖，吧台暂时空着~").FontSize(11.5).TextColor(pal.Subtle).Wrap()
				})
				return
			}

			limit := len(loungeActors)
			if limit > 10 {
				limit = 10
			}
			for _, actor := range loungeActors[:limit] {
				actor := actor
				p.renderStudioDeskCard(c, pal, actor, true, currentTreat, charMap, storeSkins)
			}
		})
}

func (p *Page) renderStudioDetailInspector(
	c *ui.Context,
	pal theme.Palette,
	actor studioActor,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
) {
	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}
	fg, bg := studioStateColors(actor.State, pal)
	treatActive := p.studioTreatWave > 0 &&
		(p.studioTreatTargetID == "" || p.studioTreatTargetID == actor.ID) &&
		studioTreatActive(p, now)
	charID := studioActorCharacter(p, actor, charMap, storeSkins)
	charSpec := live2d.SpecFor(charID)
	mascotState := studioMascotState(actor, treatActive)
	impulseAt := studioImpulseFor(p, actor.ID)

	ui.Column(c).
		Key("studio-detail-inspector").
		Width(324).
		FillHeight().
		Shrink(0).
		Background(pal.CardBg).
		BorderWidth(0, 0, 0, 1).
		BorderColor(pal.Border).
		Children(func() {
			// Header with articulated Live2D Bust Portrait
			ui.Row(c).
				FillWidth().
				Padding(14, 16).
				Gap(10).
				AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).
				BorderColor(pal.Border).
				Shrink(0).
				Children(func() {
					ui.Box(c).Size(54, 54).Radius(12).Background(pal.WellBg).Border(1, pal.Border).Center().Shrink(0).Children(func() {
						live2d.RenderRig(c, live2d.RigOptions{
							Key:       "studio-inspector-l2d-" + actor.ID,
							ActorKey:  actor.ID,
							Character: charID,
							State:     mascotState,
							Framing:   live2d.FramingBust,
							Size:      52,
							Paused:    p.studioPaused,
							ImpulseAt: impulseAt,
							Talking:   treatActive,
						})
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Text(c, actor.Name).FontSize(13.5).FontWeight(700).TextColor(pal.Ink).SingleLine().Ellipsis("…")
						ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
							statusPill(c, pal, studioStateLabel(actor.State), fg, bg, true)
							ui.Text(c, charSpec.Label).FontSize(10.5).FontWeight(650).TextColor(pal.Orange).SingleLine().Ellipsis("…")
						})
						ui.Text(c, actor.AgentLabel+" · "+actor.ProjectLabel).FontSize(11).TextColor(pal.Muted).SingleLine().Ellipsis("…")
					})
					closeBtn := ui.ButtonBase(c).Key("studio-inspector-close").Size(24, 24).Radius(6).Center().Cursor(ui.CursorPointer).Label("关闭工位详情卡")
					closeBtn.Children(func() { svgIcon(c, "x", 13, pal.Muted) })
					if closeBtn.Clicked() {
						p.studioSelectedActorID = ""
					}
				})

			// Body
			ui.Scroll(c).Key("studio-inspector-scroll").Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Padding(14, 16).Gap(12).Children(func() {
					// Role / Workspace / Model metadata
					ui.Column(c).FillWidth().Padding(10, 12).Gap(5).Radius(10).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
						ui.Text(c, "工位元数据").FontSize(11).FontWeight(700).TextColor(pal.Muted)
						ui.Text(c, "角色: "+actor.RoleLabel).FontSize(12).TextColor(pal.Ink)
						if actor.Workspace != "" {
							ui.Text(c, "工作区: "+actor.Workspace).Font("monospace").FontSize(11).TextColor(pal.Muted).Wrap()
						}
						if actor.Model != "" {
							ui.Text(c, "模型: "+actor.Model).Font("monospace").FontSize(11).TextColor(pal.Muted)
						}
						if actor.Summary != "" {
							ui.Text(c, actor.Summary).FontSize(12).TextColor(pal.Ink).Wrap()
						}
					})

					// Pending Approvals
					if len(actor.PendingApprovals) > 0 {
						ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(10).Background(pal.OrangeSoft).Border(1, pal.Orange).Children(func() {
							ui.Text(c, fmt.Sprintf("待审批请求 (%d)", len(actor.PendingApprovals))).FontSize(12).FontWeight(700).TextColor(pal.Orange)
							for _, ap := range actor.PendingApprovals {
								ap := ap
								ui.Column(c).FillWidth().Padding(8, 10).Gap(5).Radius(8).Background(pal.CardBg).Border(1, pal.Border).Children(func() {
									title := ap.Title
									if title == "" {
										title = "需要操作确认"
									}
									ui.Text(c, title).FontSize(12).FontWeight(650).TextColor(pal.Ink).Wrap()
									if ap.Detail != "" {
										ui.Text(c, truncateRunes(ap.Detail, 96)).FontSize(11).TextColor(pal.Muted).Wrap()
									}
								})
							}
						})
					}

					// Subagents
					if len(actor.Children) > 0 {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							ui.Text(c, fmt.Sprintf("协同子代理 (%d)", len(actor.Children))).FontSize(12).FontWeight(700).TextColor(pal.Ink)
							for _, ch := range actor.Children {
								cFg, cBg := studioStateColors(ch.State, pal)
								ui.Row(c).FillWidth().Padding(7, 10).Gap(7).AlignItems(ui.Center).Radius(8).Background(pal.CanvasBg).Border(1, pal.Border).Children(func() {
									theme.StatusDot(c, cFg, 6.5)
									ui.Text(c, ch.Name).FontSize(12).FontWeight(600).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
									statusPill(c, pal, studioStateLabel(ch.State), cFg, cBg, false)
								})
							}
						})
					}

					// Live2D Character Skin Switcher ("切换小精灵形象")
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							svgIcon(c, "palette", 12, pal.Muted)
							ui.Text(c, "切换 Live2D 形象").FontSize(11.5).FontWeight(650).TextColor(pal.Muted)
						})
						ui.Row(c).Gap(6).Wrap().Children(func() {
							for _, cid := range live2d.AllCharacters {
								cid := cid
								sp := live2d.SpecFor(cid)
								act := charID == cid
								btn := ui.ButtonBase(c).
									Key("studio-skin-" + string(cid)).
									Height(28).
									Padding(0, 10).
									Radius(99).
									Center().
									Cursor(ui.CursorPointer).
									Label("切换形象 " + sp.ShortLabel).
									Checked(act)
								if act {
									btn.Background(pal.OrangeSoft).Border(1, pal.Orange)
								} else if btn.Hovered() {
									btn.Background(pal.CardHover).Border(1, pal.BorderStrong)
								} else {
									btn.Background(pal.CanvasBg).Border(1, pal.Border)
								}
								btn.Children(func() {
									fgCol := pal.Ink
									if act {
										fgCol = pal.Orange
									}
									t := ui.Text(c, sp.ShortLabel).FontSize(11.5).TextColor(fgCol).SingleLine()
									if act {
										t.FontWeight(700)
									}
								})
								if btn.Clicked() {
									if p.studioSkinOverrides == nil {
										p.studioSkinOverrides = make(map[string]string)
									}
									p.studioSkinOverrides[actor.ID] = string(cid)
									if p.store != nil {
										p.store.SetLive2DSkin(actor.ID, string(cid))
									}
									p.studioPokedActorID = actor.ID
									studioRecordImpulse(p, actor.ID, now)
									p.pushToast(fmt.Sprintf("已为「%s」换装：%s", actor.Name, sp.Label), state.ToastInfo)
								}
							}
						})
					})

					// Treat Strip ("投喂点心")
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, "投喂点心").FontSize(11.5).FontWeight(650).TextColor(pal.Muted)
						ui.Row(c).Gap(6).Wrap().Children(func() {
							for i, tr := range studioTreats {
								i, tr := i, tr
								btn := ui.ButtonBase(c).
									Key(fmt.Sprintf("studio-treat-%d", i)).
									Height(28).
									Padding(0, 10).
									Radius(8).
									Background(pal.CanvasBg).
									Border(1, pal.Border).
									Center().
									Cursor(ui.CursorPointer).
									Label("投喂 " + tr.Label)
								btn.Children(func() {
									ui.Text(c, tr.Emoji+" "+tr.Label).FontSize(11.5).TextColor(pal.Ink).SingleLine()
								})
								if btn.Clicked() {
									p.studioTreatIndex = i
									p.studioTreatTargetID = actor.ID
									p.studioTreatWave++
									studioRecordImpulse(p, actor.ID, now)
									studioRecordTreatTime(p, now)
									p.pushToast(fmt.Sprintf("已给「%s」投喂 %s %s", actor.Name, tr.Emoji, tr.Label), state.ToastSuccess)
								}
							}
						})
					})
				})
			})

			// Footer: Enter Session CTA
			if actor.SessionID != "" && actor.AgentID != "" {
				ui.Box(c).FillWidth().Padding(12, 16).BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Shrink(0).Children(func() {
					enterBtn := primaryBtn(c, pal, "studio-enter-session", "external-link", "进入会话", false).FillWidth().Justify(ui.Center).Height(34)
					if enterBtn.Clicked() {
						p.openSession(actor.AgentID, actor.SessionID)
					}
				})
			}
		})
}

func (p *Page) renderStudioTelemetryStrip(
	c *ui.Context,
	pal theme.Palette,
	allTasks []api.Task,
	bbEntries []api.BlackboardEntry,
	selectedGroup *api.BotGroup,
) {
	ui.Row(c).Key("studio-telemetry-strip").FillWidth().Gap(14).Wrap().AlignItems(ui.Start).Children(func() {
		if len(allTasks) > 0 {
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				braunCard(c, pal, "studio-tasks-card", func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						skeuoIcon(c, "tasks", "tasks", 16, pal.Orange)
						ui.Text(c, fmt.Sprintf("协作任务遥测 (%d)", len(allTasks))).FontSize(13).FontWeight(700).TextColor(pal.Ink)
					})
					for _, tk := range allTasks {
						tk := tk
						fg, bg := pal.Muted, pal.WellBg
						switch tk.Status {
						case "running":
							fg, bg = pal.Emerald, pal.EmeraldSoft
						case "completed":
							fg, bg = pal.Blue, pal.BlueSoft
						case "failed":
							fg, bg = pal.Red, pal.RedSoft
						case "waiting_approval":
							fg, bg = pal.Orange, pal.OrangeSoft
						}
						ui.Row(c).
							Key("studio-task-row-" + tk.ID).
							FillWidth().
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.CanvasBg).
							Border(1, pal.Border).
							Children(func() {
								statusPill(c, pal, tk.Status, fg, bg, true)
								ui.Text(c, tk.Title).FontSize(12).FontWeight(550).TextColor(pal.Ink).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
								if tk.SessionID != "" && tk.AgentID != "" {
									openBtn := ui.ButtonBase(c).Cursor(ui.CursorPointer).Label("打开任务会话 " + tk.ID)
									openBtn.Children(func() {
										ui.Text(c, "进入会话 →").FontSize(11).FontWeight(650).TextColor(pal.Orange).SingleLine()
									})
									if openBtn.Clicked() {
										p.openSession(tk.AgentID, tk.SessionID)
									}
								}
							})
					}
				})
			})
		}

		if len(bbEntries) > 0 {
			ui.Column(c).Grow(1).MinWidth(320).Children(func() {
				braunCard(c, pal, "studio-bb-card", func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						skeuoIcon(c, "blackboard", "layers", 16, pal.Violet)
						title := fmt.Sprintf("群聊共享黑板 (%d)", len(bbEntries))
						if selectedGroup != nil {
							title = fmt.Sprintf("群黑板 · %s (%d)", selectedGroup.Name, len(bbEntries))
						}
						ui.Text(c, title).FontSize(13).FontWeight(700).TextColor(pal.Ink)
					})
					for _, ent := range bbEntries {
						ui.Row(c).
							Key("studio-bb-" + ent.Key).
							FillWidth().
							Padding(7, 10).
							Gap(8).
							AlignItems(ui.Center).
							Radius(8).
							Background(pal.CanvasBg).
							Border(1, pal.Border).
							Children(func() {
								statusPill(c, pal, "#"+ent.Key, pal.Violet, pal.VioletSoft, false)
								ui.Text(c, strings.TrimSpace(ent.Value)).FontSize(12).TextColor(pal.Ink).Grow(1).MinWidth(0).Wrap()
							})
					}
				})
			})
		}
	})
}

func (p *Page) renderStudioEmptyFloor(c *ui.Context, pal theme.Palette) {
	ui.Column(c).
		FillWidth().
		Padding(40, 24).
		Gap(8).
		Radius(16).
		Background(pal.CardBg).
		Border(1, pal.Border).
		Center().
		Children(func() {
			ui.Text(c, "🪑").FontSize(28)
			title := "没有匹配的会话工位"
			sub := "调整上方筛选条件或去发起一个新会话，小伙伴会立刻入座开工。"
			if p.studioFilter == "working_only" {
				title = "当前没有正在运行或待审批的工位"
				sub = "小伙伴们都在右侧茶水吧台摸鱼呢，切换到「活跃优先」或「全部未归档」看看他们吧。"
			}
			ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(pal.Ink)
			ui.Text(c, sub).FontSize(12).TextColor(pal.Muted).Wrap().MaxWidth(440)
			if p.studioFilter != "active_priority" || p.studioProjectFilter != "" || p.studioSearch != "" {
				resetBtn := primaryBtn(c, pal, "studio-reset-filter", "refresh", "切回活跃优先", false)
				if resetBtn.Clicked() {
					p.studioFilter = "active_priority"
					p.studioProjectFilter = ""
					p.studioSearch = ""
				}
			}
		})
}
