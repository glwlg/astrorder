package collab

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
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
	ParentKey        string
	ParentName       string
	ProjectKey       string
	ProjectLabel     string
	Workspace        string
	Model            string
	Summary          string
	UpdatedAt        string
	UpdatedAtTime    time.Time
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
	LatestUpdated time.Time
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
	VisibleTotal    int
	TotalUnarchived int
}

type studioProjectOption struct {
	Key           string
	Label         string
	Count         int
	WorkingCount  int
	ApprovalCount int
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

func studioStateColors(st string, pal theme.Palette) (fg, bg style.Color) {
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

func studioActorBubble(a studioActor, isLounge, poked, treatActive bool) (text string, fg, bg style.Color, palRef bool) {
	idx := studioHash(a.ID)
	if treatActive {
		return studioTreatQuips[idx%len(studioTreatQuips)], style.Color{}, style.Color{}, true
	}
	if poked {
		return studioPokeQuips[idx%len(studioPokeQuips)], style.Color{}, style.Color{}, true
	}
	switch a.State {
	case "approval":
		if len(a.PendingApprovals) > 0 && strings.TrimSpace(a.PendingApprovals[0].Title) != "" {
			return truncateRunes(a.PendingApprovals[0].Title, 16), style.Color{}, style.Color{}, false
		}
		return studioApprovalQuips[idx%len(studioApprovalQuips)], style.Color{}, style.Color{}, false
	case "working":
		if strings.TrimSpace(a.Summary) != "" {
			return truncateRunes(a.Summary, 16), style.Color{}, style.Color{}, false
		}
		if a.Kind == "subagent" {
			return studioSubagentQuips[idx%len(studioSubagentQuips)], style.Color{}, style.Color{}, false
		}
		return studioWorkingQuips[idx%len(studioWorkingQuips)], style.Color{}, style.Color{}, false
	case "error":
		return "遇到点小状况💨", style.Color{}, style.Color{}, false
	case "done":
		return "搞定收工✨", style.Color{}, style.Color{}, false
	default:
		if isLounge {
			return studioLoungeQuips[idx%len(studioLoungeQuips)], style.Color{}, style.Color{}, false
		}
		return studioIdleDeskQuips[idx%len(studioIdleDeskQuips)], style.Color{}, style.Color{}, false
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

const (
	maxLive2DRigBudget         = 24
	activePriorityWindow       = 24 * time.Hour
	recentDeskWindow           = 30 * time.Minute
	recentEphemeralSubagentAge = 12 * time.Hour
	recentFinishedSubagentTask = 30 * time.Minute
	quietMorningMinVisible     = 8
	quietMorningBackfillLimit  = 12
	quietStudioDeskSeatLimit   = 8
	studioLoungeRenderLimit    = 10
)

func isStudioEphemeral(s api.Session) bool {
	return s.Ephemeral || strings.TrimSpace(s.Title) == "[侧边聊天]"
}

func parseStudioTime(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	// Handle SQLite space-separated UTC timestamps (with optional fractional seconds)
	if len(s) >= 19 && s[4] == '-' && s[7] == '-' && s[10] == ' ' && s[13] == ':' && s[16] == ':' {
		norm := strings.Replace(s, " ", "T", 1)
		if !strings.HasSuffix(norm, "Z") && !strings.ContainsAny(norm[19:], "+-") {
			norm += "Z"
		}
		if t, err := time.Parse(time.RFC3339Nano, norm); err == nil {
			return t.UTC()
		}
		if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
			return t.UTC()
		}
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999", s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse("2006-01-02 15:04:05", s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}

func isStudioWithinWindow(now, t time.Time, window time.Duration) bool {
	if t.IsZero() {
		return false
	}
	return now.Sub(t) <= window
}

func mapStudioSessionState(status string, hasPendingApprovals bool) string {
	if hasPendingApprovals || status == "waiting_approval" {
		return "approval"
	}
	if status == "running" {
		return "working"
	}
	if status == "error" {
		return "error"
	}
	return "idle"
}

func mapStudioTaskState(status string) string {
	switch status {
	case "waiting_approval":
		return "approval"
	case "running", "pending":
		return "working"
	case "failed", "cancelled":
		return "error"
	case "completed":
		return "done"
	default:
		return "idle"
	}
}

func studioShortModel(model string) string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return ""
	}
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 && idx+1 < len(trimmed) {
		return trimmed[idx+1:]
	}
	return trimmed
}

func studioFirstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func studioProgressString(progress map[string]any, keys ...string) string {
	if len(progress) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := progress[k]; ok {
			if s, ok := raw.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func isActorOrChildHot(a studioActor) bool {
	if a.State == "working" || a.State == "approval" {
		return true
	}
	for _, ch := range a.Children {
		if ch.State == "working" || ch.State == "approval" {
			return true
		}
	}
	return false
}

func studioActorHasChildState(a studioActor, st string) bool {
	for _, ch := range a.Children {
		if ch.State == st {
			return true
		}
	}
	return false
}

func studioMatchesSearch(a studioActor, q string) bool {
	if q == "" {
		return true
	}
	hay := strings.ToLower(a.Name + " " + a.RoleLabel + " " + a.ProjectLabel + " " + a.AgentLabel + " " + a.Workspace + " " + a.Summary)
	if strings.Contains(hay, q) {
		return true
	}
	for _, ch := range a.Children {
		if studioMatchesSearch(ch, q) {
			return true
		}
	}
	return false
}

func studioAnimatedRigIDs(model studioFloorSnapshot, maxBudget int) map[string]bool {
	if maxBudget <= 0 {
		return nil
	}
	var ranked []studioActor
	for _, isl := range model.Islands {
		ranked = append(ranked, isl.Desks...)
	}
	loungeLimit := len(model.LoungeActors)
	if loungeLimit > studioLoungeRenderLimit {
		loungeLimit = studioLoungeRenderLimit
	}
	ranked = append(ranked, model.LoungeActors[:loungeLimit]...)

	ids := make(map[string]bool, maxBudget)
	for _, a := range ranked {
		if len(ids) >= maxBudget {
			return ids
		}
		if a.State == "approval" || a.State == "working" {
			ids[a.ID] = true
		}
	}
	for _, a := range ranked {
		if len(ids) >= maxBudget {
			break
		}
		ids[a.ID] = true
	}
	return ids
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
	return p.buildStudioFloorSnapshotAt(sessions, agents, tasks, approvals, selectedGroup, time.Now())
}

func (p *Page) buildStudioFloorSnapshotAt(
	sessions []api.Session,
	agents map[string]api.Agent,
	tasks []api.Task,
	approvals []api.Approval,
	selectedGroup *api.BotGroup,
	now time.Time,
) studioFloorSnapshot {
	return p.buildStudioFloorSnapshotWithSearch(sessions, agents, tasks, approvals, selectedGroup, now, p.studioSearch)
}

func (p *Page) buildStudioFloorSnapshotWithSearch(
	sessions []api.Session,
	agents map[string]api.Agent,
	tasks []api.Task,
	approvals []api.Approval,
	selectedGroup *api.BotGroup,
	now time.Time,
	searchRaw string,
) studioFloorSnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	filter := p.studioFilter
	if filter == "" {
		filter = "active_priority"
	}
	projFilter := strings.TrimSpace(p.studioProjectFilter)
	searchQ := strings.ToLower(strings.TrimSpace(searchRaw))

	// 1. Separate unarchived sessions vs primary (non-hidden-rail) sessions.
	// Mirrors frontend/src/features/studio/studioFloorModel.ts:393-401.
	unarchivedSessions := make([]api.Session, 0, len(sessions))
	primarySessions := make([]api.Session, 0, len(sessions))
	sessionByKey := make(map[string]api.Session, len(sessions))
	sessionByID := make(map[string]api.Session, len(sessions))
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		unarchivedSessions = append(unarchivedSessions, s)
		k := api.ScopeKey(s.AgentID, s.ID)
		sessionByKey[k] = s
		if _, exists := sessionByID[s.ID]; !exists {
			sessionByID[s.ID] = s
		}
		if !state.IsHiddenRailSession(s) {
			primarySessions = append(primarySessions, s)
		}
	}

	// 2. Group pending approvals by agent::session.
	pendingByKey := make(map[string][]api.Approval)
	for _, ap := range approvals {
		if ap.State != "pending" || ap.AgentID == "" || ap.SessionID == "" {
			continue
		}
		k := api.ScopeKey(ap.AgentID, ap.SessionID)
		pendingByKey[k] = append(pendingByKey[k], ap)
	}

	// 3. Identify native child sessions (including active/recent ephemeral subagents).
	// Mirrors studioFloorModel.ts:421-451.
	nativeChildKeys := make(map[string]bool)
	childrenByParentKey := make(map[string][]api.Session)
	for _, s := range unarchivedSessions {
		parentSid := strings.TrimSpace(s.ParentSessionID)
		if parentSid == "" {
			continue
		}
		key := api.ScopeKey(s.AgentID, s.ID)
		parentAid := strings.TrimSpace(s.ParentAgentID)
		if parentAid == "" {
			parentAid = s.AgentID
		}
		parentKey := api.ScopeKey(parentAid, parentSid)
		parentSess, hasParent := sessionByKey[parentKey]
		if !hasParent {
			parentByID, ok := sessionByID[parentSid]
			if !ok {
				continue
			}
			parentSess = parentByID
			parentKey = api.ScopeKey(parentByID.AgentID, parentByID.ID)
		}
		if parentKey == key {
			continue
		}
		// Never orphan a child beneath a hidden/ephemeral parent that won't be rendered.
		if state.IsHiddenRailSession(parentSess) {
			continue
		}

		updatedAt := parseStudioTime(s.UpdatedAt)
		isEphem := isStudioEphemeral(s)
		isActive := s.Status == "running" || s.Status == "waiting_approval" || len(pendingByKey[key]) > 0
		if isEphem && !isActive && (updatedAt.IsZero() || now.Sub(updatedAt) > recentEphemeralSubagentAge) {
			continue
		}
		if isEphem && isActive && (updatedAt.IsZero() || now.Sub(updatedAt) > activePriorityWindow) {
			continue
		}
		childrenByParentKey[parentKey] = append(childrenByParentKey[parentKey], s)
		if !isEphem {
			nativeChildKeys[key] = true
		}
	}

	// 4. Index subagent tasks (and active running/waiting_approval tasks) by parent agent::session.
	// Skip finished tasks older than 30m (RECENT_FINISHED_SUBAGENT_TASK_MS).
	// Mirrors studioFloorModel.ts:453-467.
	subagentTasksByParentKey := make(map[string][]api.Task)
	for _, tk := range tasks {
		if tk.AgentID == "" || tk.SessionID == "" {
			continue
		}
		if tk.Kind != "subagent" && tk.Status != "running" && tk.Status != "waiting_approval" {
			continue
		}
		cState := mapStudioTaskState(tk.Status)
		isActive := cState == "working" || cState == "approval"
		taskUpdated := parseStudioTime(studioFirstNonEmpty(tk.UpdatedAt, tk.CreatedAt))
		if !isActive && (taskUpdated.IsZero() || now.Sub(taskUpdated) > recentFinishedSubagentTask) {
			continue
		}
		pKey := api.ScopeKey(tk.AgentID, tk.SessionID)
		subagentTasksByParentKey[pKey] = append(subagentTasksByParentKey[pKey], tk)
	}

	out := studioFloorSnapshot{
		AllActorsByID: make(map[string]studioActor),
	}

	makeSessionActor := func(s api.Session, kind, roleLabel, parentKey, parentName string) studioActor {
		key := api.ScopeKey(s.AgentID, s.ID)
		pKey, pLabel, pWS := studioProjectForSession(s)
		agKind := studioAgentKind(s.AgentID, agents)
		agLabel := formatAgentKindLabel(s.AgentID, agents)
		pending := pendingByKey[key]
		st := mapStudioSessionState(s.Status, len(pending) > 0)
		name := strings.TrimSpace(s.Title)
		if name == "" {
			name = s.ID
		}
		summary := ""
		if len(pending) > 0 {
			summary = strings.TrimSpace(studioFirstNonEmpty(pending[0].Title, pending[0].Detail))
		}
		actorID := "session:" + key
		if kind != "session" {
			actorID = kind + ":" + key
		}
		return studioActor{
			ID:               actorID,
			Kind:             kind,
			State:            st,
			Name:             name,
			RoleLabel:        roleLabel,
			AgentID:          s.AgentID,
			AgentKind:        agKind,
			AgentLabel:       agLabel,
			SessionID:        s.ID,
			ParentKey:        parentKey,
			ParentName:       parentName,
			ProjectKey:       pKey,
			ProjectLabel:     pLabel,
			Workspace:        pWS,
			Model:            studioShortModel(s.SelectedModel),
			Summary:          summary,
			UpdatedAt:        s.UpdatedAt,
			UpdatedAtTime:    parseStudioTime(s.UpdatedAt),
			PendingApprovals: pending,
		}
	}

	// Sort primary sessions by state priority then recency descending (deterministic tie-break).
	// Mirrors studioFloorModel.ts:715-723.
	sort.SliceStable(primarySessions, func(i, j int) bool {
		ai, aj := primarySessions[i], primarySessions[j]
		ki, kj := api.ScopeKey(ai.AgentID, ai.ID), api.ScopeKey(aj.AgentID, aj.ID)
		si := mapStudioSessionState(ai.Status, len(pendingByKey[ki]) > 0)
		sj := mapStudioSessionState(aj.Status, len(pendingByKey[kj]) > 0)
		pi, pj := studioStatePriority(si), studioStatePriority(sj)
		if pi != pj {
			return pi < pj
		}
		ti, tj := parseStudioTime(ai.UpdatedAt), parseStudioTime(aj.UpdatedAt)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return ki < kj
	})

	visitedKeys := make(map[string]bool, len(primarySessions))
	var topLevelActors []studioActor

	var buildChildren func(parentSession api.Session, parentActor studioActor) []studioActor
	buildChildren = func(parentSession api.Session, parentActor studioActor) []studioActor {
		parentKey := api.ScopeKey(parentSession.AgentID, parentSession.ID)
		var children []studioActor
		seenChildIDs := make(map[string]bool)

		// 1. Native child sessions (including active/recent ephemeral subagents)
		for _, cs := range childrenByParentKey[parentKey] {
			cKey := api.ScopeKey(cs.AgentID, cs.ID)
			if visitedKeys[cKey] || seenChildIDs[cs.ID] {
				continue
			}
			visitedKeys[cKey] = true
			seenChildIDs[cs.ID] = true
			role := "子会话"
			if strings.EqualFold(strings.TrimSpace(cs.NativeKind), "subagent") || isStudioEphemeral(cs) {
				role = "子代理"
			}
			childActor := makeSessionActor(cs, "subagent", role, parentKey, parentActor.Name)
			if childActor.ProjectKey == "general" && parentActor.ProjectKey != "" {
				childActor.ProjectKey = parentActor.ProjectKey
				childActor.ProjectLabel = parentActor.ProjectLabel
				if childActor.Workspace == "" {
					childActor.Workspace = parentActor.Workspace
				}
			}
			children = append(children, childActor)
			// Flatten grandchildren into the parent squad for clear desk visibility.
			if grand := buildChildren(cs, childActor); len(grand) > 0 {
				children = append(children, grand...)
			}
		}

		// 2. Subagent tasks (and active running/waiting_approval tasks)
		for _, tk := range subagentTasksByParentKey[parentKey] {
			childSessionID := studioFirstNonEmpty(
				studioProgressString(tk.Progress, "child_session_id"),
				tk.TargetID,
			)
			if childSessionID != "" && seenChildIDs[childSessionID] {
				continue
			}
			if childSessionID != "" {
				seenChildIDs[childSessionID] = true
			}
			cState := mapStudioTaskState(tk.Status)
			roleLabel := studioFirstNonEmpty(
				studioProgressString(tk.Progress, "role", "subagent_type", "agent_type"),
				"子代理任务",
			)
			cTitle := studioFirstNonEmpty(tk.Title, roleLabel, tk.ID)
			childAgentID := tk.AgentID
			childSessID := tk.SessionID
			if matched, ok := sessionByID[childSessionID]; childSessionID != "" && ok {
				if matched.AgentID != "" {
					childAgentID = matched.AgentID
				}
				childSessID = matched.ID
			} else if altAgent := studioProgressString(tk.Progress, "child_agent_id", "agent_id"); altAgent != "" {
				childAgentID = altAgent
			}
			cAgKind := studioAgentKind(childAgentID, agents)
			cAgLabel := formatAgentKindLabel(childAgentID, agents)
			latestLog := ""
			if len(tk.Logs) > 0 {
				latestLog = strings.TrimSpace(tk.Logs[len(tk.Logs)-1].Text)
			}
			cSummary := studioFirstNonEmpty(
				latestLog,
				studioProgressString(tk.Progress, "summary", "prompt"),
				tk.Command,
				tk.Status,
			)
			rawUpdated := studioFirstNonEmpty(tk.UpdatedAt, tk.CreatedAt)
			children = append(children, studioActor{
				ID:            "task:" + tk.ID,
				Kind:          "subagent",
				State:         cState,
				Name:          cTitle,
				RoleLabel:     roleLabel,
				AgentID:       childAgentID,
				AgentKind:     cAgKind,
				AgentLabel:    cAgLabel,
				SessionID:     childSessID,
				ParentKey:     parentKey,
				ParentName:    parentActor.Name,
				ProjectKey:    parentActor.ProjectKey,
				ProjectLabel:  parentActor.ProjectLabel,
				Workspace:     parentActor.Workspace,
				Model:         studioShortModel(studioProgressString(tk.Progress, "model")),
				Summary:       cSummary,
				UpdatedAt:     rawUpdated,
				UpdatedAtTime: parseStudioTime(rawUpdated),
			})
		}

		sort.SliceStable(children, func(i, j int) bool {
			pi, pj := studioStatePriority(children[i].State), studioStatePriority(children[j].State)
			if pi != pj {
				return pi < pj
			}
			if !children[i].UpdatedAtTime.Equal(children[j].UpdatedAtTime) {
				return children[i].UpdatedAtTime.After(children[j].UpdatedAtTime)
			}
			return children[i].ID < children[j].ID
		})
		return children
	}

	// 5. Build top-level StudioActor records for non-child primary sessions.
	for _, s := range primarySessions {
		key := api.ScopeKey(s.AgentID, s.ID)
		if nativeChildKeys[key] || visitedKeys[key] {
			continue
		}
		visitedKeys[key] = true
		actor := makeSessionActor(s, "session", "主控会话", "", "")
		actor.Children = buildChildren(s, actor)
		if len(actor.Children) > 0 {
			actor.RoleLabel = fmt.Sprintf("主控 · %d 子代理", len(actor.Children))
			if actor.Summary == "" {
				for _, ch := range actor.Children {
					if ch.State == "working" {
						actor.Summary = ch.Name
						break
					}
				}
			}
		}
		topLevelActors = append(topLevelActors, actor)
	}

	// Real primary unarchived session count (excluding hidden/ephemeral rail sessions).
	out.TotalUnarchived = len(topLevelActors)

	// 6. Include active BotGroup members as collaborative desks under their group island.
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
			topLevelActors = append(topLevelActors, actor)
		}
	}

	// Sort all top-level actors by state priority then updatedAtMs descending.
	sort.SliceStable(topLevelActors, func(i, j int) bool {
		pi, pj := studioStatePriority(topLevelActors[i].State), studioStatePriority(topLevelActors[j].State)
		if pi != pj {
			return pi < pj
		}
		if !topLevelActors[i].UpdatedAtTime.Equal(topLevelActors[j].UpdatedAtTime) {
			return topLevelActors[i].UpdatedAtTime.After(topLevelActors[j].UpdatedAtTime)
		}
		return topLevelActors[i].ID < topLevelActors[j].ID
	})

	// Register all actors & children in lookup map.
	for _, a := range topLevelActors {
		out.AllActorsByID[a.ID] = a
		for _, ch := range a.Children {
			out.AllActorsByID[ch.ID] = ch
		}
	}

	// Compute project dropdown options across ALL unarchived top-level actors.
	projCounts := make(map[string]*studioProjectOption)
	for _, a := range topLevelActors {
		po, ok := projCounts[a.ProjectKey]
		if !ok {
			po = &studioProjectOption{Key: a.ProjectKey, Label: a.ProjectLabel}
			projCounts[a.ProjectKey] = po
		}
		po.Count++
		if a.State == "working" || studioActorHasChildState(a, "working") {
			po.WorkingCount++
		}
		if a.State == "approval" || studioActorHasChildState(a, "approval") {
			po.ApprovalCount++
		}
	}
	for _, po := range projCounts {
		out.Projects = append(out.Projects, *po)
	}
	sort.SliceStable(out.Projects, func(i, j int) bool {
		if out.Projects[i].ApprovalCount != out.Projects[j].ApprovalCount {
			return out.Projects[i].ApprovalCount > out.Projects[j].ApprovalCount
		}
		if out.Projects[i].WorkingCount != out.Projects[j].WorkingCount {
			return out.Projects[i].WorkingCount > out.Projects[j].WorkingCount
		}
		if out.Projects[i].Count != out.Projects[j].Count {
			return out.Projects[i].Count > out.Projects[j].Count
		}
		return out.Projects[i].Label < out.Projects[j].Label
	})

	// 7. Apply filter mode (working_only | active_priority | all_unarchived).
	// Mirrors studioFloorModel.ts:778-804.
	var filtered []studioActor
	switch filter {
	case "working_only":
		for _, a := range topLevelActors {
			if isActorOrChildHot(a) {
				filtered = append(filtered, a)
			}
		}
	case "active_priority":
		var hotOrRecent []studioActor
		seen := make(map[string]bool, len(topLevelActors))
		for _, a := range topLevelActors {
			if isActorOrChildHot(a) || len(a.Children) > 0 || isStudioWithinWindow(now, a.UpdatedAtTime, activePriorityWindow) {
				hotOrRecent = append(hotOrRecent, a)
				seen[a.ID] = true
			}
		}
		// Quiet-morning backfill: if < 8 matched, backfill up to 12 most recent top-level actors.
		if len(hotOrRecent) < quietMorningMinVisible && len(topLevelActors) > len(hotOrRecent) {
			filtered = append(filtered, hotOrRecent...)
			need := quietMorningBackfillLimit - len(hotOrRecent)
			for _, a := range topLevelActors {
				if need <= 0 {
					break
				}
				if seen[a.ID] {
					continue
				}
				filtered = append(filtered, a)
				seen[a.ID] = true
				need--
			}
		} else {
			filtered = hotOrRecent
		}
	default:
		// all_unarchived (still excluding hidden/ephemeral rail sessions!)
		filtered = append(filtered, topLevelActors...)
	}

	// Apply project filter & search query.
	if projFilter != "" {
		next := filtered[:0]
		for _, a := range filtered {
			if a.ProjectKey == projFilter {
				next = append(next, a)
			}
		}
		filtered = next
	}
	if searchQ != "" {
		next := filtered[:0]
		for _, a := range filtered {
			if studioMatchesSearch(a, searchQ) {
				next = append(next, a)
			}
		}
		filtered = next
	}

	// 8. Partition into Workstation Desk Islands vs Tea Lounge.
	// Mirrors studioFloorModel.ts:815-842.
	hasAnyDeskActivity := false
	for _, a := range filtered {
		if isActorOrChildHot(a) || len(a.Children) > 0 || isStudioWithinWindow(now, a.UpdatedAtTime, recentDeskWindow) {
			hasAnyDeskActivity = true
			break
		}
	}

	var deskActors []studioActor
	var loungeActors []studioActor
	if !p.studioLoungeEnabled || filter == "working_only" {
		deskActors = append(deskActors, filtered...)
	} else if !hasAnyDeskActivity {
		// Quiet studio: seat up to 8 most recent filtered actors at desk islands, rest relax in Tea Lounge.
		if len(filtered) > quietStudioDeskSeatLimit {
			deskActors = append(deskActors, filtered[:quietStudioDeskSeatLimit]...)
			loungeActors = append(loungeActors, filtered[quietStudioDeskSeatLimit:]...)
		} else {
			deskActors = append(deskActors, filtered...)
		}
	} else {
		for _, a := range filtered {
			staysAtDesk := isActorOrChildHot(a) ||
				a.State == "error" ||
				len(a.Children) > 0 ||
				isStudioWithinWindow(now, a.UpdatedAtTime, recentDeskWindow)
			if staysAtDesk {
				deskActors = append(deskActors, a)
			} else {
				loungeActors = append(loungeActors, a)
			}
		}
	}

	// 9. Group deskActors into Project Desk Islands.
	// Mirrors studioFloorModel.ts:844-878.
	islandMap := make(map[string]*studioProjectIsland)
	for _, a := range deskActors {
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
		}
		if a.State == "approval" {
			isl.ApprovalCount++
		}
		isl.SubagentCount += len(a.Children)
		for _, ch := range a.Children {
			if ch.State == "working" {
				isl.WorkingCount++
			}
			if ch.State == "approval" {
				isl.ApprovalCount++
			}
		}
		if a.UpdatedAtTime.After(isl.LatestUpdated) {
			isl.LatestUpdated = a.UpdatedAtTime
		}
	}

	for _, isl := range islandMap {
		sort.SliceStable(isl.Desks, func(i, j int) bool {
			pi, pj := studioStatePriority(isl.Desks[i].State), studioStatePriority(isl.Desks[j].State)
			if pi != pj {
				return pi < pj
			}
			if !isl.Desks[i].UpdatedAtTime.Equal(isl.Desks[j].UpdatedAtTime) {
				return isl.Desks[i].UpdatedAtTime.After(isl.Desks[j].UpdatedAtTime)
			}
			return isl.Desks[i].ID < isl.Desks[j].ID
		})
		out.Islands = append(out.Islands, *isl)
	}
	sort.SliceStable(out.Islands, func(i, j int) bool {
		if out.Islands[i].ApprovalCount != out.Islands[j].ApprovalCount {
			return out.Islands[i].ApprovalCount > out.Islands[j].ApprovalCount
		}
		if out.Islands[i].WorkingCount != out.Islands[j].WorkingCount {
			return out.Islands[i].WorkingCount > out.Islands[j].WorkingCount
		}
		if out.Islands[i].SubagentCount != out.Islands[j].SubagentCount {
			return out.Islands[i].SubagentCount > out.Islands[j].SubagentCount
		}
		if !out.Islands[i].LatestUpdated.Equal(out.Islands[j].LatestUpdated) {
			return out.Islands[i].LatestUpdated.After(out.Islands[j].LatestUpdated)
		}
		return out.Islands[i].ProjectLabel < out.Islands[j].ProjectLabel
	})

	// 10. Floor summary counts across filtered visible actors.
	// Mirrors studioFloorModel.ts:880-906.
	out.LoungeActors = loungeActors
	out.LoungeCount = len(loungeActors)
	for _, a := range filtered {
		if a.State == "working" {
			out.WorkingCount++
		}
		if a.State == "approval" {
			out.ApprovalCount++
		}
		out.SubagentCount += len(a.Children)
		for _, ch := range a.Children {
			if ch.State == "working" {
				out.WorkingCount++
			}
			if ch.State == "approval" {
				out.ApprovalCount++
			}
		}
	}
	out.VisibleTotal = len(filtered) + out.SubagentCount

	return out
}

type studioFloorResolved struct {
	model      studioFloorSnapshot
	charMap    map[string]live2d.CharacterID
	liveRigIDs map[string]bool
	allTasks   []api.Task
	storeSkins map[string]string
}

func (p *Page) resolveStudioFloorData(selectedGroup *api.BotGroup, nowWall time.Time, search string) studioFloorResolved {
	minuteBucket := nowWall.Unix() / 60
	var storeVer uint64
	if p.store != nil {
		storeVer = p.store.Version()
	}
	groupKey := ""
	groupMemN := 0
	if selectedGroup != nil {
		groupKey = selectedGroup.ID
		groupMemN = len(selectedGroup.Members)
	}

	if p.studioCacheValid &&
		p.studioCacheStoreVer == storeVer &&
		p.studioCacheGroupID == groupKey &&
		p.studioCacheGroupMemN == groupMemN &&
		p.studioCacheFilter == p.studioFilter &&
		p.studioCacheProject == p.studioProjectFilter &&
		p.studioCacheSearch == search &&
		p.studioCacheLounge == p.studioLoungeEnabled &&
		p.studioCacheSkinRev == p.studioSkinOverridesRev &&
		p.studioCacheMinute == minuteBucket {
		return studioFloorResolved{
			model:      p.studioCacheModel,
			charMap:    p.studioCacheCharMap,
			liveRigIDs: p.studioCacheLiveRigIDs,
			allTasks:   p.studioCacheAllTasks,
			storeSkins: p.studioCacheStoreSkins,
		}
	}

	var liveSessions []api.Session
	var allApprovals []api.Approval
	var allTasks []api.Task
	agents := make(map[string]api.Agent)
	storeSkins := make(map[string]string)
	if p.store != nil {
		p.store.Read(func(st *state.State) {
			for k, ag := range st.Agents {
				agents[k] = ag
			}
			liveSessions = make([]api.Session, 0, len(st.Sessions))
			for _, sess := range st.Sessions {
				liveSessions = append(liveSessions, sess)
			}
			for _, list := range st.Tasks {
				allTasks = append(allTasks, list...)
			}
			allApprovals = make([]api.Approval, 0, len(st.Approvals))
			for _, ap := range st.Approvals {
				allApprovals = append(allApprovals, ap)
			}
			for k, v := range st.Live2DSkins {
				storeSkins[k] = v
			}
		})
	}

	model := p.buildStudioFloorSnapshotWithSearch(liveSessions, agents, allTasks, allApprovals, selectedGroup, nowWall, search)
	charMap := studioAssignCharacters(p, model, storeSkins)
	liveRigIDs := studioAnimatedRigIDs(model, maxLive2DRigBudget)

	p.studioCacheValid = true
	p.studioCacheStoreVer = storeVer
	p.studioCacheGroupID = groupKey
	p.studioCacheGroupMemN = groupMemN
	p.studioCacheFilter = p.studioFilter
	p.studioCacheProject = p.studioProjectFilter
	p.studioCacheSearch = search
	p.studioCacheLounge = p.studioLoungeEnabled
	p.studioCacheSkinRev = p.studioSkinOverridesRev
	p.studioCacheMinute = minuteBucket
	p.studioCacheModel = model
	p.studioCacheCharMap = charMap
	p.studioCacheLiveRigIDs = liveRigIDs
	p.studioCacheAllTasks = allTasks
	p.studioCacheStoreSkins = storeSkins

	return studioFloorResolved{
		model:      model,
		charMap:    charMap,
		liveRigIDs: liveRigIDs,
		allTasks:   allTasks,
		storeSkins: storeSkins,
	}
}

func studioContextNow(c *ui.Context) time.Time {
	if c != nil {
		if now := c.Now(); !now.IsZero() {
			return now
		}
	}
	return time.Now()
}

// renderStageTab renders the full-width 1:1 Studio Floor ("工位大厅") workspace
// matching frontend/src/features/studio/StudioFloorPage.tsx.
func (p *Page) renderStageTab(pal theme.Palette) {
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
		p.selectGroupInternal(selectedGroup.ID, false)
	}

	searchSig := p.strSig("studio-search-input", &p.studioSearch)
	nowWall := time.Now()
	baseData := p.resolveStudioFloorData(selectedGroup, nowWall, searchSig.Peek())

	// Warm sunlit architectural floor backdrop tint (Daylight warm hardwood vs Midnight lantern loft)
	floorBg := style.Hex("#EFE9DC")
	plaqueBg := style.Hex("#2F241A")
	plaqueInk := style.Hex("#FDF6EA")
	loungeBg := style.Hex("#F6F2E9")
	if pal.Dark {
		floorBg = style.Hex("#18161C")
		plaqueBg = style.Hex("#262130")
		plaqueInk = style.Hex("#F7EBD8")
		loungeBg = style.Hex("#1E1B24")
	}

	clockText, vibeText := studioAmbiance(nowWall)
	currentTreat := studioTreats[p.studioTreatIndex%len(studioTreats)]
	activeFilter := p.studioFilter
	if activeFilter == "" {
		activeFilter = "active_priority"
	}

	ui.Column().
		Key("studio-floor-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(floorBg)).
		Children(func() {
			// --- 1. Floating Studio HUD Ribbon (.sf-header) ---
			// Search TextInputBase stays mounted outside inner Dynamic so typing never loses focus.
			p.renderStudioHUDHeader(pal, selectedGroup, baseData.model, searchSig, clockText, vibeText, groupsLoading)

			// --- 2. Main Floor + Cafe Lounge + Optional Detail Inspector ---
			ui.Row().
				Key("studio-floor-stage-row").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).
				Children(func() {
					ui.Dynamic(func() {
						search := searchSig.Get()
						data := p.resolveStudioFloorData(selectedGroup, time.Now(), search)
						model := data.model
						charMap := data.charMap
						liveRigIDs := data.liveRigIDs
						allTasks := data.allTasks
						storeSkins := data.storeSkins
						animatedRigs := 0

						var selectedActor *studioActor
						if p.studioSelectedActorID != "" {
							if act, ok := model.AllActorsByID[p.studioSelectedActorID]; ok {
								selectedActor = &act
							}
						}

						// Scrollable Main Office Floor (Islands + Optional Lounge)
						ui.ScrollView().Key("studio-floor-scroll").Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Padding(16, 20, 28, 20), style.Gap(16)).Children(func() {
								renderErrorBanner(pal, groupsErr)

								// Floor Main Split: Left/Center Work Zone + Right Cafe Lounge
								showLounge := p.studioLoungeEnabled && activeFilter != "working_only"
								ui.Row().Style(style.Width(style.Fill), style.Gap(16), style.Align(style.Start)).Children(func() {
									// Work Zone: Project Islands
									ui.Column().Key("studio-work-zone").Style(style.Grow(1), style.MinWidth(0), style.Gap(14)).Children(func() {
										if len(model.Islands) == 0 {
											p.renderStudioEmptyFloor(pal, search)
										} else {
											for idx, isl := range model.Islands {
												isl := isl
												p.renderStudioProjectIsland(pal, isl, idx, plaqueBg, plaqueInk, currentTreat, charMap, storeSkins, liveRigIDs, &animatedRigs)
											}
										}
									})

									// Right Wing: Cafe Terrace Lounge ("☕ 茶水吧台")
									if showLounge {
										p.renderStudioLoungeWing(pal, model.LoungeActors, loungeBg, plaqueBg, plaqueInk, currentTreat, charMap, storeSkins, liveRigIDs, &animatedRigs)
									}
								})

								// Bottom Compact Telemetry Strip: Active Tasks & Shared Group Blackboard
								if len(allTasks) > 0 || len(bbEntries) > 0 {
									p.renderStudioTelemetryStrip(pal, allTasks, bbEntries, selectedGroup)
								}
							})
						})

						// Right Floating Workstation Detail Inspector Card (Single Click on Desk)
						if selectedActor != nil {
							p.renderStudioDetailInspector(pal, *selectedActor, charMap, storeSkins)
						}
					})
				})
		})
}

func (p *Page) renderStudioHUDHeader(
	pal theme.Palette,
	selectedGroup *api.BotGroup,
	baseModel studioFloorSnapshot,
	searchSig *ui.Signal[string],
	clockText, vibeText string,
	refreshing bool,
) {
	c := ui.Current()
	ui.Column().
		Key("studio-hud-header").
		Style(style.Width(style.Fill), style.Padding(11, 18), style.Gap(9), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			// Row 1: Title + Wall Clock + Live Metrics + Quick Actions
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
				// Left identity & clock
				ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Box().
						Style(style.Width(30), style.Height(30), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							skeuoIcon("desktop", "sparkles", 20, pal.Orange)
						})
					ui.Text("工位大厅").Style(style.FontSize(15.5), style.FontWeight(750), style.TextColor(pal.Ink), style.SingleLine(true))

					// Wall clock ambiance pill
					ui.Row().
						Style(style.Height(24), style.Padding(0, 8), style.Gap(5), style.Align(style.Center), style.Radius(99), style.Background(pal.LCDBg), style.NoShrink(true)).
						Children(func() {
							theme.StatusDot(pal.Amber, 5.5)
							ui.Text(clockText).Style(style.Font("monospace"), style.FontSize(11), style.FontWeight(700), style.TextColor(pal.LCDInk), style.SingleLine(true))
							ui.Text(vibeText).Style(style.FontSize(10.5), style.TextColor(pal.LCDMuted), style.SingleLine(true))
						})
				})

				// Live status telemetry metrics (reactive to searchSig without unmounting search input)
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Dynamic(func() {
						data := p.resolveStudioFloorData(selectedGroup, time.Now(), searchSig.Get())
						model := data.model
						statusPill(pal, fmt.Sprintf("干活中 %d", model.WorkingCount), pal.Emerald, pal.EmeraldSoft, true)
						if model.ApprovalCount > 0 {
							statusPill(pal, fmt.Sprintf("待审批 %d", model.ApprovalCount), pal.Orange, pal.OrangeSoft, true)
						}
						statusPill(pal, fmt.Sprintf("子代理 %d", model.SubagentCount), pal.Violet, pal.VioletSoft, false)
						statusPill(pal, fmt.Sprintf("茶水间 %d", model.LoungeCount), pal.Muted, pal.WellBg, false)
					})
				})

				ui.Box().Style(style.Grow(1))

				// Right studio controls: 全场投喂, 茶水间开关, 暂停, 刷新
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					treatBtn := keycapBtn(pal, "studio-treat-all", "coffee", "全场投喂", "向全场小伙伴投喂咖啡或零食", false)
					treatBtn.OnClick(func() {
						now := studioContextNow(c)
						p.studioTreatIndex = (p.studioTreatIndex + 1) % len(studioTreats)
						p.studioTreatWave++
						p.studioTreatTargetID = ""
						studioRecordImpulse(p, "*", now)
						studioRecordTreatTime(p, now)
						tr := studioTreats[p.studioTreatIndex]
						p.pushToast(fmt.Sprintf("已向全场小伙伴投喂 %s %s！", tr.Emoji, tr.Label), state.ToastSuccess)
						p.bump()
						if c != nil {
							c.After(6*time.Second+80*time.Millisecond, func() {
								p.bump()
							})
						}
					})

					loungeLbl := "茶水间已开"
					if !p.studioLoungeEnabled {
						loungeLbl = "全员回工位"
					}
					loungeAttrs := []style.Attr{
						style.Height(30),
						style.Padding(0, 10),
						style.Gap(5),
						style.Align(style.Center),
						style.Radius(8),
						style.BorderWidth(1),
						style.Cursor(style.CursorPointer),
						style.NoShrink(true),
					}
					if p.studioLoungeEnabled {
						loungeAttrs = append(loungeAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
					} else {
						loungeAttrs = append(loungeAttrs,
							style.Background(pal.CardBg),
							style.BorderColor(pal.Border),
							style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
						)
					}
					loungeBtn := ui.ButtonBase().
						Key("studio-toggle-lounge").
						Style(loungeAttrs...).
						Label(loungeLbl).
						Checked(p.studioLoungeEnabled)
					loungeBtn.Children(func() {
						fg := pal.Ink
						if p.studioLoungeEnabled {
							fg = pal.Orange
						}
						svgIcon("sparkles", 13, fg)
						ui.Text(loungeLbl).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
					})
					loungeBtn.OnClick(func() {
						p.studioLoungeEnabled = !p.studioLoungeEnabled
						p.bump()
					})

					pauseLbl := "暂停"
					pauseIcon := "clock"
					if p.studioPaused {
						pauseLbl = "恢复"
						pauseIcon = "play"
					}
					pauseBtn := keycapBtn(pal, "studio-toggle-pause", pauseIcon, pauseLbl, "暂停/恢复工位动效", false)
					pauseBtn.OnClick(func() {
						p.studioPaused = !p.studioPaused
						p.bump()
					})

					refBtn := keycapBtn(pal, "studio-refresh", "refresh", "刷新", "刷新工位与群聊协作状态", refreshing)
					refBtn.OnClick(func() {
						p.loadGroups(true)
					})
				})
			})

			// Row 2: Filter Segmented Tabs + Project Filter Pills + Search Input
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center), style.Wrap(true)).Children(func() {
				// 3-Way Filter Tabs
				ui.Row().Style(style.Padding(2, 2), style.Gap(2), style.Radius(8), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).Children(func() {
					tabs := []struct {
						ID    string
						Label string
					}{
						{"active_priority", "活跃优先"},
						{"working_only", "仅运行中"},
						{"all_unarchived", fmt.Sprintf("全部未归档 (%d)", baseModel.TotalUnarchived)},
					}
					activeFilter := p.studioFilter
					if activeFilter == "" {
						activeFilter = "active_priority"
					}
					for _, tb := range tabs {
						tb := tb
						act := activeFilter == tb.ID
						btnAttrs := []style.Attr{
							style.Height(26),
							style.Padding(0, 10),
							style.Radius(6),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.BorderWidth(1),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						}
						if act {
							btnAttrs = append(btnAttrs, style.Background(pal.CardBg), style.BorderColor(pal.BorderStrong))
						} else {
							btnAttrs = append(btnAttrs,
								style.BorderColor(style.Transparent),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(style.Transparent)),
							)
						}
						btn := ui.ButtonBase().
							Key("studio-filter-" + tb.ID).
							Style(btnAttrs...).
							Label(tb.Label).
							Checked(act)
						btn.Children(func() {
							fg := pal.Muted
							lblAttrs := []style.Attr{style.FontSize(11.5), style.SingleLine(true)}
							if act {
								fg = pal.Ink
								lblAttrs = append(lblAttrs, style.FontWeight(650))
							}
							lblAttrs = append(lblAttrs, style.TextColor(fg))
							ui.Text(tb.Label).Style(lblAttrs...)
						})
						btn.OnClick(func() {
							p.studioFilter = tb.ID
							p.bump()
						})
					}
				})

				// Project Filter Chips
				if len(baseModel.Projects) > 0 {
					ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
						allAct := p.studioProjectFilter == ""
						allAttrs := []style.Attr{
							style.Height(26),
							style.Padding(0, 9),
							style.Radius(99),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.BorderWidth(1),
							style.Cursor(style.CursorPointer),
							style.NoShrink(true),
						}
						if allAct {
							allAttrs = append(allAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
						} else {
							allAttrs = append(allAttrs,
								style.Background(pal.CardBg),
								style.BorderColor(pal.Border),
								style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
							)
						}
						allChip := ui.ButtonBase().
							Key("studio-proj-all").
							Style(allAttrs...).
							Label("全部项目")
						allChip.Children(func() {
							fg := pal.Muted
							if allAct {
								fg = pal.Orange
							}
							ui.Textf("全部项目 (%d)", len(baseModel.Projects)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
						})
						allChip.OnClick(func() {
							p.studioProjectFilter = ""
							p.bump()
						})

						limit := len(baseModel.Projects)
						if limit > 5 {
							limit = 5
						}
						for _, po := range baseModel.Projects[:limit] {
							po := po
							act := p.studioProjectFilter == po.Key
							chipAttrs := []style.Attr{
								style.Height(26),
								style.Padding(0, 9),
								style.Radius(99),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.BorderWidth(1),
								style.Cursor(style.CursorPointer),
								style.NoShrink(true),
							}
							if act {
								chipAttrs = append(chipAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
							} else {
								chipAttrs = append(chipAttrs,
									style.Background(pal.CardBg),
									style.BorderColor(pal.Border),
									style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
								)
							}
							chip := ui.ButtonBase().
								Key("studio-proj-" + po.Key).
								Style(chipAttrs...).
								Label("项目 " + po.Label)
							chip.Children(func() {
								fg := pal.Muted
								if act {
									fg = pal.Orange
								}
								ui.Textf("%s (%d)", po.Label, po.Count).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
							})
							chip.OnClick(func() {
								if act {
									p.studioProjectFilter = ""
								} else {
									p.studioProjectFilter = po.Key
								}
								p.bump()
							})
						}
					})
				}

				ui.Box().Style(style.Grow(1))

				// Search box (persistent TextInputBase bound to searchSig)
				ui.Row().
					Style(style.Width(210), style.Height(28), style.Padding(0, 9), style.Gap(6), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.NoShrink(true)).
					Children(func() {
						svgIcon("search", 13, pal.Subtle)
						ui.TextInputBase(searchSig).
							Placeholder("搜索会话 / 子代理…").
							OnChange(func() {
								p.studioSearch = searchSig.Peek()
							}).
							Key("studio-search-input").
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(pal.Ink), style.PlaceholderColor(pal.Subtle)).
							Label("搜索会话或子代理")
					})
			})
		})
}

func (p *Page) renderStudioProjectIsland(
	pal theme.Palette,
	isl studioProjectIsland,
	idx int,
	plaqueBg, plaqueInk style.Color,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
	liveRigIDs map[string]bool,
	animatedRigs *int,
) {
	// Subtle woven rug palettes rotating per project island (sage / terracotta / slate)
	var rugBg, rugBorder style.Color
	if pal.Dark {
		switch idx % 3 {
		case 0:
			rugBg = style.RGBA(58, 92, 74, 0.20)
			rugBorder = style.RGBA(90, 150, 118, 0.32)
		case 1:
			rugBg = style.RGBA(120, 74, 52, 0.22)
			rugBorder = style.RGBA(196, 120, 84, 0.32)
		default:
			rugBg = style.RGBA(56, 72, 102, 0.22)
			rugBorder = style.RGBA(112, 140, 196, 0.32)
		}
	} else {
		switch idx % 3 {
		case 0:
			rugBg = style.Hex("#E7EFE8")
			rugBorder = style.Hex("#C5D7C8")
		case 1:
			rugBg = style.Hex("#F3E7DD")
			rugBorder = style.Hex("#DEC4B0")
		default:
			rugBg = style.Hex("#E8EDF4")
			rugBorder = style.Hex("#C7D2E2")
		}
	}
	if isl.ApprovalCount > 0 {
		rugBorder = pal.Orange
	}

	ui.Column().
		Key("studio-island-"+isl.ProjectKey).
		Style(style.Width(style.Fill), style.Padding(14, 16, 16, 16), style.Gap(12), style.Radius(18), style.Background(rugBg), style.BorderWidth(1.5), style.BorderColor(rugBorder)).
		Children(func() {
			// Standing Wooden Floor Plaque Header (.sf-island-head)
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
				ui.Row().
					Style(style.Height(30), style.Padding(0, 12), style.Gap(7), style.Align(style.Center), style.Radius(99), style.Background(plaqueBg), style.BorderWidth(1), style.BorderColor(style.RGBA(244, 214, 168, 0.32)), style.NoShrink(true)).
					Children(func() {
						svgIcon("folder", 12.5, style.Hex("#F4D6A8"))
						ui.Text(isl.ProjectLabel).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(plaqueInk), style.SingleLine(true))
						ui.Box().Style(style.Padding(1, 6), style.Radius(99), style.Background(style.RGBA(255, 255, 255, 0.14))).Children(func() {
							ui.Textf("%d 工位", len(isl.Desks)).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(plaqueInk), style.SingleLine(true))
						})
					})

				if isl.ApprovalCount > 0 {
					statusPill(pal, fmt.Sprintf("待审批 %d", isl.ApprovalCount), pal.Orange, pal.OrangeSoft, true)
				}
				if isl.WorkingCount > 0 {
					statusPill(pal, fmt.Sprintf("干活中 %d", isl.WorkingCount), pal.Emerald, pal.EmeraldSoft, true)
				}
				if isl.SubagentCount > 0 {
					statusPill(pal, fmt.Sprintf("子代理 %d", isl.SubagentCount), pal.Violet, pal.VioletSoft, false)
				}
				ui.Box().Style(style.Grow(1))
				if isl.Workspace != "" {
					ui.Text(shortPath(isl.Workspace)).Style(style.Font("monospace"), style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				}
			})

			// Open Desk Cluster directly on the woven floor rug
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Wrap(true), style.Align(style.Start)).Children(func() {
				for i := range isl.Desks {
					p.renderStudioDeskCard(pal, &isl.Desks[i], false, currentTreat, charMap, storeSkins, liveRigIDs, animatedRigs)
				}
			})
		})
}

func (p *Page) renderStudioDeskCard(
	pal theme.Palette,
	actor *studioActor,
	isLounge bool,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
	liveRigIDs map[string]bool,
	animatedRigs *int,
) {
	c := ui.Current()
	selected := p.studioSelectedActorID == actor.ID
	poked := p.studioPokedActorID == actor.ID
	now := studioContextNow(c)
	treatActive := p.studioTreatWave > 0 &&
		(p.studioTreatTargetID == "" || p.studioTreatTargetID == actor.ID) &&
		studioTreatActive(p, now)
	charID := studioActorCharacter(p, *actor, charMap, storeSkins)
	charSpec := live2d.SpecFor(charID)
	mascotState := studioMascotState(*actor, treatActive)
	impulseAt := studioImpulseFor(p, actor.ID)
	rigPaused := p.studioPaused
	if !rigPaused {
		if liveRigIDs != nil && !liveRigIDs[actor.ID] {
			rigPaused = true
		} else if animatedRigs != nil {
			if *animatedRigs >= maxLive2DRigBudget {
				rigPaused = true
			} else {
				*animatedRigs++
			}
		}
	}

	fg, bg := studioStateColors(actor.State, pal)
	bubbleText, _, _, isHappy := studioActorBubble(*actor, isLounge, poked, treatActive)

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

	cardAttrs := []style.Attr{
		style.Width(cardW),
		style.Direction(style.Vertical),
		style.Align(style.Start),
		style.Padding(10, 12),
		style.Gap(7),
		style.Radius(14),
		style.Background(cardBg),
		style.BorderWidth(1.5),
		style.BorderColor(cardBorder),
		style.Cursor(style.CursorPointer),
	}
	if !selected {
		cardAttrs = append(cardAttrs, style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)))
	}
	card := ui.ButtonBase().
		Key("studio-desk-" + actor.ID).
		Style(cardAttrs...).
		Label("工位会话 " + actor.Name)

	actorState := actor.State
	card.Children(func() {
		// Top Row: Speech Bubble + Approval Beacon / Treat Sticker
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			bubBg := bg
			bubFg := fg
			if isHappy {
				bubBg = pal.AmberSoft
				bubFg = pal.Amber
			}
			ui.Box().
				Style(style.Grow(1), style.MinWidth(0), style.Padding(3, 8), style.Radius(99), style.Background(bubBg)).
				Children(func() {
					ui.Text(bubbleText).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(bubFg), style.SingleLine(true), style.Ellipsis("…"))
				})
			if len(actor.PendingApprovals) > 0 {
				ui.Box().Style(style.Padding(2, 6), style.Radius(99), style.Background(pal.Orange), style.NoShrink(true)).Children(func() {
					ui.Textf("待批 %d", len(actor.PendingApprovals)).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(style.Hex("#FFFFFF")), style.SingleLine(true))
				})
			} else if treatActive {
				ui.Text(currentTreat.Emoji).Style(style.FontSize(13), style.SingleLine(true))
			} else if poked {
				ui.Text("✨").Style(style.FontSize(12), style.SingleLine(true))
			}
		})

		// Center 2.5D Workstation Vignette (Real articulated Live2D character at oak desk / lounge cafe)
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
			rigBoxSize := float32(84)
			rigSize := float32(78)
			if isLounge {
				rigBoxSize = 80
				rigSize = 74
			}
			ui.Box().
				Style(style.Width(rigBoxSize), style.Height(rigBoxSize), style.Radius(12), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
				PassThrough(true).
				Draw(func(painter *ui.Painter, r ui.Rect) {
					deskH := float32(10)
					deskCol := style.Hex("#C5945B")
					if pal.Dark {
						deskCol = style.Hex("#6C4D2F")
					}
					if isLounge {
						deskCol = style.Hex("#A88B72")
						if pal.Dark {
							deskCol = style.Hex("#58493D")
						}
					}
					// Ambient monitor / celebration glow behind the Live2D character
					if treatActive {
						painter.Fill(ui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - deskH - 2}, pal.AmberSoft, 9)
					} else if !isLounge && (actorState == "working" || actorState == "approval") {
						glow := pal.EmeraldSoft
						if actorState == "approval" {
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
					ui.Box().Style(style.Margin(0, 0, 4, 0)).PassThrough(true).Children(func() {
						live2d.RenderRig(live2d.RigOptions{
							Key:        "studio-l2d-" + actor.ID,
							ActorKey:   actor.ID,
							Character:  charID,
							State:      mascotState,
							Framing:    live2d.FramingFull,
							Size:       rigSize,
							Paused:     rigPaused,
							ImpulseAt:  impulseAt,
							Talking:    poked || treatActive,
							DropShadow: true,
						})
					})
				})

			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				// Nameplate line
				ui.Row().Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center)).Children(func() {
					if actor.State == "working" && !p.studioPaused {
						theme.LiveSpinner(pal, 10)
					} else {
						theme.StatusDot(fg, 7)
					}
					ui.Text(actor.Name).Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
				})

				ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
					statusPill(pal, studioStateLabel(actor.State), fg, bg, false)
					ui.Text(charSpec.ShortLabel).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
				})

				ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
					agentAvatar(actor.AgentKind, pal.Dark, 14, fg)
					ui.Text(actor.AgentLabel).Style(style.FontSize(10.5), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
				})

				if actor.Model != "" {
					ui.Text(actor.Model).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
				} else if actor.Workspace != "" {
					ui.Text(shortPath(actor.Workspace)).Style(style.Font("monospace"), style.FontSize(10), style.TextColor(pal.Subtle), style.SingleLine(true), style.Ellipsis("…"))
				}
			})
		})

		// Tethered Subagent Squad Chips (when session has subagent tasks)
		if len(actor.Children) > 0 {
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(6, 0, 0, 0), style.Gap(5), style.Align(style.Center), style.Wrap(true), style.BorderColor(pal.Border), style.BorderWidth(1, 0, 0, 0)).
				Children(func() {
					svgIcon("git-branch", 11, pal.Violet)
					ui.Textf("协同子代理 (%d)", len(actor.Children)).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Violet), style.SingleLine(true))
					for _, ch := range actor.Children {
						cFg, cBg := studioStateColors(ch.State, pal)
						statusPill(pal, truncateRunes(ch.Name, 12), cFg, cBg, true)
					}
				})
		}
	})

	actorID := actor.ID
	agentID := actor.AgentID
	sessionID := actor.SessionID
	card.OnClick(func() {
		studioRecordImpulse(p, actorID, studioContextNow(c))
		if p.studioSelectedActorID == actorID && sessionID != "" && agentID != "" {
			// Second click on already-selected desk enters the session directly
			p.openSession(agentID, sessionID)
		} else {
			p.studioSelectedActorID = actorID
			p.studioPokedActorID = actorID
			if sessionID != "" && agentID != "" && p.cb.OnOpenSession != nil {
				// Preserve direct desk jump compatibility for TestCollabViewSingleTabAll6Workspaces
				p.openSession(agentID, sessionID)
			}
		}
		p.bump()
	})
}

func (p *Page) renderStudioLoungeWing(
	pal theme.Palette,
	loungeActors []studioActor,
	loungeBg, plaqueBg, plaqueInk style.Color,
	currentTreat studioTreat,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
	liveRigIDs map[string]bool,
	animatedRigs *int,
) {
	ui.Column().
		Key("studio-lounge-wing").
		Style(style.Width(288), style.NoShrink(true), style.Padding(14, 14, 16, 14), style.Gap(10), style.Radius(18), style.Background(loungeBg), style.BorderWidth(1.5), style.BorderColor(pal.Border)).
		Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Row().
					Style(style.Height(28), style.Padding(0, 10), style.Gap(6), style.Align(style.Center), style.Radius(99), style.Background(plaqueBg)).
					Children(func() {
						ui.Text("☕ 茶水吧台").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(plaqueInk), style.SingleLine(true))
					})
				ui.Box().Style(style.Grow(1))
				ui.Textf("%d 位休息中", len(loungeActors)).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Muted), style.SingleLine(true))
			})

			if len(loungeActors) == 0 {
				ui.Box().Style(style.Width(style.Fill), style.Padding(16, 12), style.Radius(10), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
					ui.Text("全员都在工位认真搬砖，吧台暂时空着~").Style(style.FontSize(11.5), style.TextColor(pal.Subtle))
				})
				return
			}

			limit := len(loungeActors)
			if limit > studioLoungeRenderLimit {
				limit = studioLoungeRenderLimit
			}
			for i := range loungeActors[:limit] {
				p.renderStudioDeskCard(pal, &loungeActors[i], true, currentTreat, charMap, storeSkins, liveRigIDs, animatedRigs)
			}
		})
}

func (p *Page) renderStudioDetailInspector(
	pal theme.Palette,
	actor studioActor,
	charMap map[string]live2d.CharacterID,
	storeSkins map[string]string,
) {
	c := ui.Current()
	now := studioContextNow(c)
	fg, bg := studioStateColors(actor.State, pal)
	treatActive := p.studioTreatWave > 0 &&
		(p.studioTreatTargetID == "" || p.studioTreatTargetID == actor.ID) &&
		studioTreatActive(p, now)
	charID := studioActorCharacter(p, actor, charMap, storeSkins)
	charSpec := live2d.SpecFor(charID)
	mascotState := studioMascotState(actor, treatActive)
	impulseAt := studioImpulseFor(p, actor.ID)

	ui.Column().
		Key("studio-detail-inspector").
		Style(style.Width(324), style.Height(style.Fill), style.NoShrink(true), style.Background(pal.CardBg), style.BorderColor(pal.Border), style.BorderWidth(0, 0, 0, 1)).
		Children(func() {
			// Header with articulated Live2D Bust Portrait
			ui.Row().
				Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(10), style.Align(style.Center), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).
				Children(func() {
					ui.Box().Style(style.Width(54), style.Height(54), style.Radius(12), style.Background(pal.WellBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						live2d.RenderRig(live2d.RigOptions{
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
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(actor.Name).Style(style.FontSize(13.5), style.FontWeight(700), style.TextColor(pal.Ink), style.SingleLine(true), style.Ellipsis("…"))
						ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
							statusPill(pal, studioStateLabel(actor.State), fg, bg, true)
							ui.Text(charSpec.Label).Style(style.FontSize(10.5), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true), style.Ellipsis("…"))
						})
						ui.Text(actor.AgentLabel+" · "+actor.ProjectLabel).Style(style.FontSize(11), style.TextColor(pal.Muted), style.SingleLine(true), style.Ellipsis("…"))
					})
					closeBtn := ui.ButtonBase().
						Key("studio-inspector-close").
						Style(style.Width(24), style.Height(24), style.Radius(6), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(pal.CardHover))).
						Label("关闭工位详情卡")
					closeBtn.Children(func() { svgIcon("x", 13, pal.Muted) })
					closeBtn.OnClick(func() {
						p.studioSelectedActorID = ""
						p.bump()
					})
				})

			// Body
			ui.ScrollView().Key("studio-inspector-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(12)).Children(func() {
					// Role / Workspace / Model metadata
					ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(5), style.Radius(10), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
						ui.Text("工位元数据").Style(style.FontSize(11), style.FontWeight(700), style.TextColor(pal.Muted))
						ui.Text("角色: "+actor.RoleLabel).Style(style.FontSize(12), style.TextColor(pal.Ink))
						if actor.Workspace != "" {
							ui.Text("工作区: "+actor.Workspace).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))
						}
						if actor.Model != "" {
							ui.Text("模型: "+actor.Model).Style(style.Font("monospace"), style.FontSize(11), style.TextColor(pal.Muted))
						}
						if actor.Summary != "" {
							ui.Text(actor.Summary).Style(style.FontSize(12), style.TextColor(pal.Ink))
						}
					})

					// Pending Approvals
					if len(actor.PendingApprovals) > 0 {
						ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(10), style.Background(pal.OrangeSoft), style.BorderWidth(1), style.BorderColor(pal.Orange)).Children(func() {
							ui.Textf("待审批请求 (%d)", len(actor.PendingApprovals)).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Orange))
							for _, ap := range actor.PendingApprovals {
								ap := ap
								ui.Column().Style(style.Width(style.Fill), style.Padding(8, 10), style.Gap(5), style.Radius(8), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
									title := ap.Title
									if title == "" {
										title = "需要操作确认"
									}
									ui.Text(title).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(pal.Ink))
									if ap.Detail != "" {
										ui.Text(truncateRunes(ap.Detail, 96)).Style(style.FontSize(11), style.TextColor(pal.Muted))
									}
								})
							}
						})
					}

					// Subagents
					if len(actor.Children) > 0 {
						ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							ui.Textf("协同子代理 (%d)", len(actor.Children)).Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Ink))
							for _, ch := range actor.Children {
								cFg, cBg := studioStateColors(ch.State, pal)
								ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(7), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).Children(func() {
									theme.StatusDot(cFg, 6.5)
									ui.Text(ch.Name).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
									statusPill(pal, studioStateLabel(ch.State), cFg, cBg, false)
								})
							}
						})
					}

					// Live2D Character Skin Switcher ("切换小精灵形象")
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							svgIcon("palette", 12, pal.Muted)
							ui.Text("切换 Live2D 形象").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted))
						})
						ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
							for _, cid := range live2d.AllCharacters {
								cid := cid
								sp := live2d.SpecFor(cid)
								act := charID == cid
								btnAttrs := []style.Attr{
									style.Height(28),
									style.Padding(0, 10),
									style.Radius(99),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.BorderWidth(1),
									style.Cursor(style.CursorPointer),
								}
								if act {
									btnAttrs = append(btnAttrs, style.Background(pal.OrangeSoft), style.BorderColor(pal.Orange))
								} else {
									btnAttrs = append(btnAttrs,
										style.Background(pal.CanvasBg),
										style.BorderColor(pal.Border),
										style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
									)
								}
								btn := ui.ButtonBase().
									Key("studio-skin-" + string(cid)).
									Style(btnAttrs...).
									Label("切换形象 " + sp.ShortLabel).
									Checked(act)
								btn.Children(func() {
									fgCol := pal.Ink
									lblAttrs := []style.Attr{style.FontSize(11.5), style.SingleLine(true)}
									if act {
										fgCol = pal.Orange
										lblAttrs = append(lblAttrs, style.FontWeight(700))
									}
									lblAttrs = append(lblAttrs, style.TextColor(fgCol))
									ui.Text(sp.ShortLabel).Style(lblAttrs...)
								})
								btn.OnClick(func() {
									clickNow := studioContextNow(c)
									if p.studioSkinOverrides == nil {
										p.studioSkinOverrides = make(map[string]string)
									}
									p.studioSkinOverrides[actor.ID] = string(cid)
									p.studioSkinOverridesRev++
									if p.store != nil {
										p.store.SetLive2DSkin(actor.ID, string(cid))
									}
									p.studioPokedActorID = actor.ID
									studioRecordImpulse(p, actor.ID, clickNow)
									p.pushToast(fmt.Sprintf("已为「%s」换装：%s", actor.Name, sp.Label), state.ToastInfo)
									p.bump()
								})
							}
						})
					})

					// Treat Strip ("投喂点心")
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						ui.Text("投喂点心").Style(style.FontSize(11.5), style.FontWeight(650), style.TextColor(pal.Muted))
						ui.Row().Style(style.Gap(6), style.Wrap(true)).Children(func() {
							for i, tr := range studioTreats {
								i, tr := i, tr
								btn := ui.ButtonBase().
									Key(fmt.Sprintf("studio-treat-%d", i)).
									Style(
										style.Height(28),
										style.Padding(0, 10),
										style.Radius(8),
										style.Background(pal.CanvasBg),
										style.BorderWidth(1),
										style.BorderColor(pal.Border),
										style.Align(style.Center),
										style.Justify(style.Center),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(pal.CardHover), style.BorderColor(pal.BorderStrong)),
									).
									Label("投喂 " + tr.Label)
								btn.Children(func() {
									ui.Text(tr.Emoji+" "+tr.Label).Style(style.FontSize(11.5), style.TextColor(pal.Ink), style.SingleLine(true))
								})
								btn.OnClick(func() {
									clickNow := studioContextNow(c)
									p.studioTreatIndex = i
									p.studioTreatTargetID = actor.ID
									p.studioTreatWave++
									studioRecordImpulse(p, actor.ID, clickNow)
									studioRecordTreatTime(p, clickNow)
									p.pushToast(fmt.Sprintf("已给「%s」投喂 %s %s", actor.Name, tr.Emoji, tr.Label), state.ToastSuccess)
									p.bump()
									if c != nil {
										c.After(6*time.Second+80*time.Millisecond, func() {
											p.bump()
										})
									}
								})
							}
						})
					})
				})
			})

			// Footer: Enter Session CTA
			if actor.SessionID != "" && actor.AgentID != "" {
				ui.Box().Style(style.Width(style.Fill), style.Padding(12, 16), style.BorderColor(pal.Border), style.NoShrink(true), style.BorderWidth(1, 0, 0, 0)).Children(func() {
					enterBtn := primaryBtn(pal, "studio-enter-session", "external-link", "进入会话", false).Style(style.Width(style.Fill), style.Justify(style.Center), style.Height(34))
					enterBtn.OnClick(func() {
						p.openSession(actor.AgentID, actor.SessionID)
					})
				})
			}
		})
}

func (p *Page) renderStudioTelemetryStrip(
	pal theme.Palette,
	allTasks []api.Task,
	bbEntries []api.BlackboardEntry,
	selectedGroup *api.BotGroup,
) {
	ui.Row().Key("studio-telemetry-strip").Style(style.Width(style.Fill), style.Gap(14), style.Wrap(true), style.Align(style.Start)).Children(func() {
		if len(allTasks) > 0 {
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				braunCard(pal, "studio-tasks-card", func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						skeuoIcon("tasks", "tasks", 16, pal.Orange)
						ui.Textf("协作任务遥测 (%d)", len(allTasks)).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink))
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
						ui.Row().
							Key("studio-task-row-"+tk.ID).
							Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
							Children(func() {
								statusPill(pal, tk.Status, fg, bg, true)
								ui.Text(tk.Title).Style(style.FontSize(12), style.FontWeight(550), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
								if tk.SessionID != "" && tk.AgentID != "" {
									openBtn := ui.ButtonBase().Style(style.Cursor(style.CursorPointer)).Label("打开任务会话 " + tk.ID)
									openBtn.Children(func() {
										ui.Text("进入会话 →").Style(style.FontSize(11), style.FontWeight(650), style.TextColor(pal.Orange), style.SingleLine(true))
									})
									openBtn.OnClick(func() {
										p.openSession(tk.AgentID, tk.SessionID)
									})
								}
							})
					}
				})
			})
		}

		if len(bbEntries) > 0 {
			ui.Column().Style(style.Grow(1), style.MinWidth(320)).Children(func() {
				braunCard(pal, "studio-bb-card", func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						skeuoIcon("blackboard", "layers", 16, pal.Violet)
						title := fmt.Sprintf("群聊共享黑板 (%d)", len(bbEntries))
						if selectedGroup != nil {
							title = fmt.Sprintf("群黑板 · %s (%d)", selectedGroup.Name, len(bbEntries))
						}
						ui.Text(title).Style(style.FontSize(13), style.FontWeight(700), style.TextColor(pal.Ink))
					})
					for _, ent := range bbEntries {
						ui.Row().
							Key("studio-bb-"+ent.Key).
							Style(style.Width(style.Fill), style.Padding(7, 10), style.Gap(8), style.Align(style.Center), style.Radius(8), style.Background(pal.CanvasBg), style.BorderWidth(1), style.BorderColor(pal.Border)).
							Children(func() {
								statusPill(pal, "#"+ent.Key, pal.Violet, pal.VioletSoft, false)
								ui.Text(strings.TrimSpace(ent.Value)).Style(style.FontSize(12), style.TextColor(pal.Ink), style.Grow(1), style.MinWidth(0))
							})
					}
				})
			})
		}
	})
}

func (p *Page) renderStudioEmptyFloor(pal theme.Palette, search string) {
	ui.Column().
		Style(style.Width(style.Fill), style.Padding(40, 24), style.Gap(8), style.Radius(16), style.Background(pal.CardBg), style.BorderWidth(1), style.BorderColor(pal.Border), style.Align(style.Center), style.Justify(style.Center)).
		Children(func() {
			ui.Text("🪑").Style(style.FontSize(28))
			title := "没有匹配的会话工位"
			sub := "调整上方筛选条件或去发起一个新会话，小伙伴会立刻入座开工。"
			activeFilter := p.studioFilter
			if activeFilter == "" {
				activeFilter = "active_priority"
			}
			if activeFilter == "working_only" {
				title = "当前没有正在运行或待审批的工位"
				sub = "小伙伴们都在右侧茶水吧台摸鱼呢，切换到「活跃优先」或「全部未归档」看看他们吧。"
			}
			ui.Text(title).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(pal.Ink))
			ui.Text(sub).Style(style.FontSize(12), style.TextColor(pal.Muted), style.MaxWidth(440))
			if activeFilter != "active_priority" || p.studioProjectFilter != "" || search != "" {
				resetBtn := primaryBtn(pal, "studio-reset-filter", "refresh", "切回活跃优先", false)
				resetBtn.OnClick(func() {
					p.studioFilter = "active_priority"
					p.studioProjectFilter = ""
					p.setStrField("studio-search-input", &p.studioSearch, "")
					p.bump()
				})
			}
		})
}
