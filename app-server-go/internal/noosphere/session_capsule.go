package noosphere

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/meetings"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

const (
	prefSessionCapsulePrefix   = "noosphere:sess_capsule:"
	prefSessionBootstrapPrefix = "noosphere:sess_bootstrap:"
	prefSessionRadarPrefix     = "noosphere:sess_radar:"
)

// SessionCapsuleState records whether a normal user session has a matching auto-inject
// Mind Capsule, has already received its first-turn injection, or was opted out by the user.
type SessionCapsuleState struct {
	OK             bool   `json:"ok,omitempty"`
	SessionKey     string `json:"session_key,omitempty"`
	Status         string `json:"status"` // "pending" | "injected" | "disabled" | "none"
	Matched        bool   `json:"matched"`
	RealmID        string `json:"realm_id,omitempty"`
	RealmName      string `json:"realm_name,omitempty"`
	Isolation      string `json:"isolation,omitempty"`
	AutoInject     bool   `json:"auto_inject_capsule"`
	DisabledByUser bool   `json:"disabled_by_user,omitempty"`
	CommandID      string `json:"command_id,omitempty"`
	CharCount      int    `json:"char_count,omitempty"`
	PrincipleCount int    `json:"principle_count,omitempty"`
	EntityCount    int    `json:"entity_count,omitempty"`
	MemoryCount    int    `json:"memory_count,omitempty"`
	InjectedAt     string `json:"injected_at,omitempty"`
}

// SessionCapsulePrefKey builds the workspace_preferences key for one session's capsule state.
func SessionCapsulePrefKey(agentID, sessionID string) string {
	return prefSessionCapsulePrefix + strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
}

// GetSessionCapsuleState loads persisted per-session Mind Capsule status, if any.
func GetSessionCapsuleState(ctx context.Context, st *store.Store, agentID, sessionID string) (SessionCapsuleState, bool) {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return SessionCapsuleState{}, false
	}
	pref, err := st.GetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID))
	if err != nil || !pref.Exists || pref.Value == nil {
		return SessionCapsuleState{}, false
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return SessionCapsuleState{}, false
	}
	var state SessionCapsuleState
	if err := json.Unmarshal(raw, &state); err != nil {
		return SessionCapsuleState{}, false
	}
	return state, true
}

// SetSessionCapsuleDisabled toggles per-session opt-out for Mind Capsule auto-injection.
func SetSessionCapsuleDisabled(ctx context.Context, st *store.Store, agentID, sessionID string, disabled bool) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	key := SessionCapsulePrefKey(agentID, sessionID)
	existing, ok := GetSessionCapsuleState(ctx, st, agentID, sessionID)
	if ok && existing.Status == "injected" {
		// Already injected on turn 1; keep historical record intact
		return nil
	}
	if !disabled {
		// Re-enable before first turn by clearing the opt-out record
		return st.SetPreference(ctx, key, map[string]any{
			"session_key":      strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
			"status":           "pending",
			"disabled_by_user": false,
		}, true)
	}
	return st.SetPreference(ctx, key, map[string]any{
		"session_key":      strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		"status":           "disabled",
		"disabled_by_user": true,
	}, true)
}

// MarkSessionCapsuleInjected persists attribution metadata after a session receives its first-turn Mind Capsule.
func MarkSessionCapsuleInjected(ctx context.Context, st *store.Store, agentID, sessionID, commandID string, capsule MindCapsuleResponse) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	state := SessionCapsuleState{
		SessionKey:     strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		Status:         "injected",
		Matched:        true,
		RealmID:        capsule.RealmID,
		RealmName:      capsule.RealmName,
		Isolation:      capsule.Isolation,
		AutoInject:     true,
		CommandID:      strings.TrimSpace(commandID),
		CharCount:      capsule.CharCount,
		PrincipleCount: capsule.PrincipleCount,
		EntityCount:    capsule.EntityCount,
		MemoryCount:    capsule.MemoryCount,
		InjectedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	return st.SetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID), state, true)
}

// ClearSessionCapsuleInjected reverts an injected flag if first-turn native dispatch was definitively rejected.
func ClearSessionCapsuleInjected(ctx context.Context, st *store.Store, agentID, sessionID string) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return st.SetPreference(ctx, SessionCapsulePrefKey(agentID, sessionID), map[string]any{
		"session_key": strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID),
		"status":      "pending",
	}, true)
}

// ResolveSessionCapsuleStatus inspects both persisted session state and dynamic Realm matching
// so the frontend composer can transparently show which Realm capsule will be (or has been) injected.
func ResolveSessionCapsuleStatus(ctx context.Context, st *store.Store, agentID, sessionID, projectName, projectKey, workspace string) SessionCapsuleState {
	out := SessionCapsuleState{
		OK:     true,
		Status: "none",
	}
	if st == nil {
		return out
	}

	// If session_id is supplied without explicit project/workspace, enrich from stored session row
	if strings.TrimSpace(agentID) != "" && strings.TrimSpace(sessionID) != "" {
		out.SessionKey = strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
		if sess, err := st.GetSession(ctx, agentID, sessionID); err == nil && sess != nil {
			if eph, _ := sess["ephemeral"].(bool); eph {
				return out
			}
			if projectName == "" {
				projectName, _ = sess["project_name"].(string)
			}
			if projectKey == "" {
				projectKey, _ = sess["project_id"].(string)
			}
			if workspace == "" {
				workspace, _ = sess["workspace"].(string)
			}
		}
		if saved, ok := GetSessionCapsuleState(ctx, st, agentID, sessionID); ok {
			if saved.Status == "injected" {
				saved.OK = true
				saved.Matched = true
				return saved
			}
			if saved.DisabledByUser || saved.Status == "disabled" {
				out.DisabledByUser = true
			}
		}
	}

	resolved := ResolveProjectContextFromStore(ctx, st, projectName, projectKey, workspace)
	if resolved.ProjectName == "" && len(resolved.Tags) == 0 && resolved.Workspace == "" {
		return out
	}
	repo := NewRepository(st, nil)
	rm, ok := repo.ResolveRealmForProject(ctx, resolved.ProjectName, resolved.Tags, resolved.Workspace)
	if !ok {
		return out
	}
	managed := IsManagedNoosphereWorkspace(resolved.Workspace) || IsManagedNoosphereWorkspace(workspace)
	out.Matched = true
	out.RealmID = rm.ID
	out.RealmName = rm.Name
	out.Isolation = rm.Isolation
	out.AutoInject = rm.AutoInjectCapsule || managed

	if !out.AutoInject {
		out.Status = "none"
		return out
	}
	if out.DisabledByUser {
		out.Status = "disabled"
		return out
	}

	// Check if this Realm actually has substantive content to inject (principles/entities/memories)
	principles, _ := repo.ListPrinciples(ctx, rm.ID, true)
	entities, _ := repo.ListEntities(ctx, rm.ID)
	memories, _ := repo.ListMemories(ctx, rm.ID, 50)
	out.PrincipleCount = len(principles)
	out.EntityCount = len(entities)
	out.MemoryCount = len(memories)

	if len(principles) == 0 && len(entities) == 0 && len(memories) == 0 {
		out.Status = "none"
		return out
	}
	out.Status = "pending"
	return out
}

func sessionBootstrapPrefKey(agentID, sessionID string) string {
	return prefSessionBootstrapPrefix + strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
}

func sessionRadarPrefKey(agentID, sessionID string) string {
	return prefSessionRadarPrefix + strings.TrimSpace(agentID) + "::" + strings.TrimSpace(sessionID)
}

// SetPendingSessionBootstrap marks a newly created Noosphere conversation so its very first
// turn injects the Realm guide and Mind Capsule once (never repeated on subsequent turns).
func SetPendingSessionBootstrap(ctx context.Context, st *store.Store, agentID, sessionID, realmID string) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	realm := strings.TrimSpace(realmID)
	if realm == "" {
		realm = "auto"
	}
	return st.SetPreference(ctx, sessionBootstrapPrefKey(agentID, sessionID), map[string]any{
		"pending":    true,
		"realm_id":   realm,
		"created_at": time.Now().UTC().Format(time.RFC3339),
	}, true)
}

// ClaimPendingSessionBootstrap atomically consumes the one-shot bootstrap marker on turn 1.
func ClaimPendingSessionBootstrap(ctx context.Context, st *store.Store, agentID, sessionID string) (string, bool) {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	key := sessionBootstrapPrefKey(agentID, sessionID)
	pref, err := st.GetPreference(ctx, key)
	if err != nil || !pref.Exists || pref.Value == nil {
		return "", false
	}
	m, ok := pref.Value.(map[string]any)
	if !ok {
		return "", false
	}
	pending, _ := m["pending"].(bool)
	if !pending {
		return "", false
	}
	realmID, _ := m["realm_id"].(string)
	realmID = strings.TrimSpace(realmID)
	if realmID == "" {
		realmID = "auto"
	}
	_ = st.SetPreference(ctx, key, map[string]any{
		"pending":    false,
		"realm_id":   realmID,
		"claimed_at": time.Now().UTC().Format(time.RFC3339),
	}, true)
	return realmID, true
}

// RestorePendingSessionBootstrap reverts a claimed bootstrap marker when turn-1 dispatch is rejected.
func RestorePendingSessionBootstrap(ctx context.Context, st *store.Store, agentID, sessionID, realmID string) error {
	return SetPendingSessionBootstrap(ctx, st, agentID, sessionID, realmID)
}

// GetSessionScheduleRadarHash reads the last delivered cross-realm schedule radar hash for a session.
func GetSessionScheduleRadarHash(ctx context.Context, st *store.Store, agentID, sessionID string) string {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	pref, err := st.GetPreference(ctx, sessionRadarPrefKey(agentID, sessionID))
	if err != nil || !pref.Exists || pref.Value == nil {
		return ""
	}
	if m, ok := pref.Value.(map[string]any); ok {
		h, _ := m["hash"].(string)
		return strings.TrimSpace(h)
	}
	return ""
}

// SaveSessionScheduleRadarHash persists the delivered cross-realm schedule radar hash for a session.
func SaveSessionScheduleRadarHash(ctx context.Context, st *store.Store, agentID, sessionID, hash string) error {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return st.SetPreference(ctx, sessionRadarPrefKey(agentID, sessionID), map[string]any{
		"hash":       strings.TrimSpace(hash),
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	}, true)
}

// ComputeCrossRealmScheduleHash returns the deterministic hash of current cross-realm schedule hints for a realm.
func ComputeCrossRealmScheduleHash(ctx context.Context, st *store.Store, realmID string) string {
	if st == nil {
		return ""
	}
	repo := NewRepository(st, nil)
	hints := repo.CollectCrossRealmScheduleHints(ctx, realmID, 14)
	return hashCrossRealmScheduleHints(hints)
}

func hashCrossRealmScheduleHints(hints []CrossRealmScheduleHint) string {
	if len(hints) == 0 {
		return ""
	}
	var b strings.Builder
	for _, h := range hints {
		b.WriteString(h.Source)
		b.WriteByte('|')
		b.WriteString(h.RealmID)
		b.WriteByte('|')
		b.WriteString(h.RealmName)
		b.WriteByte('|')
		b.WriteString(h.ScheduledDate)
		b.WriteByte('|')
		b.WriteString(h.TimeRange)
		b.WriteByte('|')
		b.WriteString(h.DateLabel)
		b.WriteByte('|')
		b.WriteString(h.Title)
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:12])
}

// BuildCrossRealmScheduleDelta checks whether an already-bootstrapped managed Realm session
// has new or updated cross-realm schedule conflict hints since its previous turn.
// On Turn 2+, ONLY when the radar changed AND is non-empty, it returns a compact
// <cross_realm_schedule_update> block (<= 360 runes, title + date/time only, zero sensitive bodies)
// and persists the new hash. Returns ("", false) with zero overhead when unchanged.
func BuildCrossRealmScheduleDelta(ctx context.Context, st *store.Store, agentID, sessionID, text string) (string, bool) {
	if st == nil || strings.TrimSpace(agentID) == "" || strings.TrimSpace(sessionID) == "" {
		return "", false
	}
	if !IsPluginEnabled(ctx, st) || strings.HasPrefix(strings.TrimSpace(text), "/") {
		return "", false
	}

	sess, err := st.GetSession(ctx, agentID, sessionID)
	if err != nil || sess == nil {
		return "", false
	}
	if eph, _ := sess["ephemeral"].(bool); eph {
		return "", false
	}
	ws, _ := sess["workspace"].(string)
	if !IsManagedNoosphereWorkspace(ws) {
		return "", false
	}

	// Must be already bootstrapped (Turn 2+) and not opted out by user.
	bootRealm := ""
	bootstrapped := false
	if pref, pErr := st.GetPreference(ctx, sessionBootstrapPrefKey(agentID, sessionID)); pErr == nil && pref.Exists && pref.Value != nil {
		if m, ok := pref.Value.(map[string]any); ok {
			pending, _ := m["pending"].(bool)
			if pending {
				return "", false
			}
			bootstrapped = true
			bootRealm, _ = m["realm_id"].(string)
		}
	}
	if savedCap, ok := GetSessionCapsuleState(ctx, st, agentID, sessionID); ok {
		if savedCap.DisabledByUser || savedCap.Status == "disabled" {
			return "", false
		}
		if savedCap.Status == "injected" {
			bootstrapped = true
			if bootRealm == "" {
				bootRealm = savedCap.RealmID
			}
		}
	}
	if !bootstrapped {
		return "", false
	}

	repo := NewRepository(st, nil)
	effectiveRealm := strings.TrimSpace(bootRealm)
	if effectiveRealm == "" || strings.EqualFold(effectiveRealm, "auto") {
		projName, _ := sess["project_name"].(string)
		if rm, ok := repo.ResolveRealmForProject(ctx, projName, nil, ws); ok {
			effectiveRealm = rm.ID
		}
	} else {
		effectiveRealm = repo.ResolveRealmID(ctx, effectiveRealm)
	}

	hints := repo.collectCrossRealmScheduleHintsForPrompt(ctx, effectiveRealm, 14)
	nextHash := hashCrossRealmScheduleHints(hints)
	prevHash := GetSessionScheduleRadarHash(ctx, st, agentID, sessionID)

	if len(hints) == 0 {
		if prevHash != "" {
			_ = SaveSessionScheduleRadarHash(ctx, st, agentID, sessionID, "")
		}
		return "", false
	}
	if nextHash == prevHash {
		return "", false
	}

	delta := formatCrossRealmScheduleDeltaBlock(hints, 360)
	if delta == "" {
		return "", false
	}
	_ = SaveSessionScheduleRadarHash(ctx, st, agentID, sessionID, nextHash)
	return delta, true
}

func formatCrossRealmScheduleDeltaBlock(hints []CrossRealmScheduleHint, maxRunes int) string {
	if len(hints) == 0 {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = 360
	}
	openTag := "<cross_realm_schedule_update>\n跨域日程更新（只读 · 仅标题与时间）：\n"
	closeTag := "\n</cross_realm_schedule_update>"
	bodyBudget := len([]rune(openTag)) + len([]rune(closeTag))
	avail := maxRunes - bodyBudget
	if avail < 24 {
		return ""
	}
	body := formatScheduleHintLines(hints, avail)
	if body == "" {
		return ""
	}
	return openTag + body + closeTag
}

// BuildStewardSessionBootstrap renders a concise, generic one-time Noosphere bootstrap header
// (current Realm identity, multi-realm isolation note, aoa mind CLI instructions,
// and the Realm's live Mind Capsule when non-empty) for turn 1 of a new Noosphere session.
func BuildStewardSessionBootstrap(ctx context.Context, st *store.Store, realmID, query string, maxChars int) (string, MindCapsuleResponse, bool) {
	if st == nil || !IsPluginEnabled(ctx, st) {
		return "", MindCapsuleResponse{}, false
	}
	if maxChars <= 0 {
		maxChars = 1400
	}
	repo := NewRepository(st, nil)
	_ = repo.EnsureBootstrapped(ctx)
	realms, _ := repo.ListRealms(ctx)

	cleanRealm := strings.TrimSpace(realmID)
	switch strings.ToLower(cleanRealm) {
	case "", "auto", "all", "panorama":
		cleanRealm = ""
	}
	var target *Realm
	var realmSummaries []string
	for i := range realms {
		if realms[i].Archived {
			continue
		}
		realmSummaries = append(realmSummaries, fmt.Sprintf("%s (%s)", realms[i].Name, realms[i].ID))
		if cleanRealm != "" && (strings.EqualFold(realms[i].ID, cleanRealm) || strings.EqualFold(realms[i].Slug, cleanRealm) || strings.EqualFold(realms[i].Name, cleanRealm)) {
			cp := realms[i]
			target = &cp
		}
	}

	effectiveRealmID := ""
	effectiveRealmLabel := "全景识海"
	cliRealmFlag := ""
	if target != nil {
		effectiveRealmID = target.ID
		effectiveRealmLabel = fmt.Sprintf("「%s」（realm_id: %s）", target.Name, target.ID)
		cliRealmFlag = " --realm " + target.ID
	} else if cleanRealm != "" {
		effectiveRealmID = cleanRealm
		effectiveRealmLabel = fmt.Sprintf("（realm_id: %s）", cleanRealm)
		cliRealmFlag = " --realm " + cleanRealm
	}

	capsule, _ := repo.BuildMindCapsule(ctx, CapsuleOptions{
		RealmID:  effectiveRealmID,
		Query:    query,
		MaxChars: maxChars,
		OnlyAuto: false,
	})

	var b strings.Builder
	b.WriteString("<noosphere_session_bootstrap>\n")
	b.WriteString(fmt.Sprintf("当前会话归属星序「识海（Noosphere）」专属对话域：%s。\n", effectiveRealmLabel))
	if len(realmSummaries) > 0 {
		b.WriteString("可用识海域：" + strings.Join(realmSummaries, " / ") + "（不同域严格隔离；即使当前工作区存在面向单一域的指引，本会话仍以当前域为准）。\n")
	}
	b.WriteString("【识海长期记忆指引（仅在新会话首轮注入一次，后续轮次不再重复）】\n")
	b.WriteString("- 本会话已接入星序「识海」持久化长期记忆，切勿回复“当前会话没有长期记忆权限”。\n")
	b.WriteString("- **对外表达零技术露底**：面向用户回复时保持自然简洁，严禁暴露内部 ID（如 `ent_xxx`/`mem_xxx`/`realm_xxx`）、配置字段（如 `auto_inject_capsule`）、沙盒机制（如 `BypassSandbox`）或 CLI 命令语法；记下新信息后自然告知“已记入识海”即可。\n")
	b.WriteString("- 沙盒重试提示：`aoa` 需要读取技能目录旁的 `.token` 凭据并访问本机星序服务；若受限沙盒下返回 `Missing Astrorder agent token` 或网络被阻断，这是沙盒隔离导致的正常现象，请直接以 `BypassSandbox: true` 重试该命令，切勿误判为缺少权限。\n")
	b.WriteString(fmt.Sprintf("- 按需检索本域记忆/事实/偏好/原则：请静默调用 `aoa mind capsule%s --query \"<关键词>\"` 或 `aoa mind overview%s`。\n", cliRealmFlag, cliRealmFlag))
	b.WriteString(fmt.Sprintf("- 完整结构化沉淀：记录偏好/事实/决定用 `aoa mind capture%s --kind preference --title \"<简短标题>\" --content \"<具体内容>\" --pinned`；日程/时间占用务必带 `--kind event --date YYYY-MM-DD --time-range \"<时段>\" --time-blocking`；实体与关系用 `aoa mind entities upsert%s` / `mind relations upsert%s`；长期原则用 `mind principles upsert%s`；事实更新纠偏用 `--supersedes <旧ID或ref>`。\n", cliRealmFlag, cliRealmFlag, cliRealmFlag, cliRealmFlag))
	b.WriteString(fmt.Sprintf("- **安全跨域日程防冲突**：涉及日程安排、周末出行、加班冲突或全局待办时，优先参考下方跨域联动摘要，并按需调用隐私安全接口 `aoa mind schedule%s` 与 `aoa todos list --status open`；**严禁**不带 `--realm` 参数直接调用 `mind overview` 导致跨域泄密。\n", cliRealmFlag))
	if radar := buildCrossRealmScheduleRadar(ctx, repo, effectiveRealmID, 480); radar != "" {
		b.WriteString("\n【跨域日程与待办防冲突联动（只读 · 仅含标题与时间，不泄露敏感正文）】\n")
		b.WriteString(radar)
		b.WriteString("\n")
	}
	if strings.TrimSpace(capsule.Text) != "" {
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(capsule.Text))
		b.WriteString("\n")
	}
	b.WriteString("</noosphere_session_bootstrap>")
	return b.String(), capsule, true
}

// Strict time-blocking / personal calendar occupation cues only — never match generic work
// project status words (like 上线/评审/交付/汇报/例会) so routine memos never pollute cross-realm radar.
var crossRealmScheduleCues = []string{
	"加班", "值班", "出差", "请假", "休假", "调休",
	"参会", "会议室", "开会", "会议通知",
	"航班", "高铁", "火车", "机票", "酒店",
	"体检", "看病", "复诊", "预约", "看牙", "手术",
	"聚餐", "约会", "婚礼", "生日", "纪念日",
	"出行", "旅游", "自驾", "露营", "带家人", "陪家人", "接送", "家长会", "团建",
	"面试", "答辩", "割接", "封网", "发版日", "值守",
	"周六", "周日", "周末", "周一", "周二", "周三", "周四", "周五", "星期", "礼拜",
	"节假日", "五一", "国庆", "春节", "中秋", "端午", "清明", "元旦",
}

func isRetrospectiveMemoTitle(title string) bool {
	t := strings.TrimSpace(title)
	for _, kw := range []string{"纪要", "留痕", "总结", "复盘", "周报", "日报"} {
		if strings.Contains(t, kw) {
			return true
		}
	}
	return false
}

func hasScheduleCue(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	if low == "" {
		return false
	}
	for _, kw := range crossRealmScheduleCues {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func buildCrossRealmScheduleRadar(ctx context.Context, repo *Repository, currentRealmID string, maxRunes int) string {
	if repo == nil {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = 480
	}
	hints := repo.collectCrossRealmScheduleHintsForPrompt(ctx, currentRealmID, 14)
	return formatScheduleHintLines(hints, maxRunes)
}

// collectCrossRealmScheduleHintsForPrompt filters strict-isolation and high-sensitivity realms
// even when currentRealmID is empty so prompt injection never leaks private realm schedules.
func (r *Repository) collectCrossRealmScheduleHintsForPrompt(ctx context.Context, currentRealmID string, windowDays int) []CrossRealmScheduleHint {
	hints := r.CollectCrossRealmScheduleHints(ctx, currentRealmID, windowDays)
	if r == nil || strings.TrimSpace(currentRealmID) != "" {
		return hints
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return hints
	}
	blocked := make(map[string]bool, len(realms))
	for _, rm := range realms {
		if strings.EqualFold(strings.TrimSpace(rm.Isolation), "strict") ||
			strings.EqualFold(strings.TrimSpace(rm.Sensitivity), "high") {
			blocked[rm.ID] = true
		}
	}
	out := make([]CrossRealmScheduleHint, 0, len(hints))
	for _, h := range hints {
		if h.Source == "realm_memory" && blocked[h.RealmID] {
			continue
		}
		out = append(out, h)
	}
	return out
}

func formatScheduleHintLines(hints []CrossRealmScheduleHint, maxRunes int) string {
	if len(hints) == 0 || maxRunes <= 0 {
		return ""
	}
	var out strings.Builder
	used := 0
	for _, h := range hints {
		label := h.RealmName
		switch h.Source {
		case "todo":
			if label == "" {
				label = "全局待办"
			}
		case "meeting_action":
			if label == "" {
				label = "会议待办"
			}
		default:
			if label != "" && !strings.HasSuffix(label, "域日程/事项") {
				label += "域日程/事项"
			}
		}
		datePart := ""
		if h.DateLabel != "" {
			datePart = " · " + h.DateLabel
		} else if h.ScheduledDate != "" {
			datePart = " · " + h.ScheduledDate
			if h.TimeRange != "" {
				datePart += " " + h.TimeRange
			}
		}
		line := fmt.Sprintf("- [%s%s] %s", label, datePart, truncateRadarRunes(h.Title, 48))
		l := len([]rune(line))
		if used > 0 && used+l+1 > maxRunes {
			break
		}
		if used == 0 && l > maxRunes {
			line = truncateRadarRunes(line, maxRunes)
			l = len([]rune(line))
		}
		if used > 0 {
			out.WriteByte('\n')
			used++
		}
		out.WriteString(line)
		used += l
	}
	return out.String()
}

// BuildCrossRealmScheduleHints collects privacy-safe (title + date/time only, never sensitive body text)
// schedule/event cues using the default 14-day radar window.
func (r *Repository) BuildCrossRealmScheduleHints(ctx context.Context, currentRealmID string) []CrossRealmScheduleHint {
	return r.CollectCrossRealmScheduleHints(ctx, currentRealmID, 14)
}

// CollectCrossRealmScheduleHints is the single canonical engine for collecting privacy-safe
// (title + date/time only, zero sensitive body content) cross-realm schedule conflict hints
// across peer Realms' schedule memories, Action Inbox todos, and open Meeting Action Items.
func (r *Repository) CollectCrossRealmScheduleHints(ctx context.Context, currentRealmID string, windowDays int) []CrossRealmScheduleHint {
	if r == nil || r.store == nil {
		return []CrossRealmScheduleHint{}
	}
	if windowDays <= 0 {
		windowDays = 14
	}
	if windowDays > 90 {
		windowDays = 90
	}
	realms, err := r.ListRealms(ctx)
	if err != nil {
		return []CrossRealmScheduleHint{}
	}
	resolvedCurrent := r.ResolveRealmID(ctx, currentRealmID)
	isNonWorkRealm := resolvedCurrent != "" && resolvedCurrent != "realm_work"

	now := r.now().Local()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	memPastCutoff := today.AddDate(0, 0, -7)
	if resolvedCurrent != "" {
		memPastCutoff = today
	}
	todoPastCutoff := today.AddDate(0, 0, -3)
	if isNonWorkRealm {
		todoPastCutoff = today
	}
	futureCutoff := today.AddDate(0, 0, windowDays)

	parseLocalDay := func(ymd string) (time.Time, bool) {
		norm := normalizeScheduledDate(ymd)
		if norm == "" {
			return time.Time{}, false
		}
		t, pErr := time.ParseInLocation("2006-01-02", norm, now.Location())
		if pErr != nil {
			return time.Time{}, false
		}
		return t, true
	}

	type scoredHint struct {
		hint       CrossRealmScheduleHint
		upcoming   bool // ScheduledDate >= today
		hasDate    bool
		sortDay    time.Time
		timeBlock  bool
		sourceRank int // 0=realm_memory, 1=todo, 2=meeting_action
	}

	collected := make([]scoredHint, 0, 16)

	// 1. Peer Realms' schedule-eligible memories (load ALL memories per realm, never truncated at 40 by pinned notes).
	// Strict-isolation and high-sensitivity peer realms are strictly filtered out on cross-realm queries
	// so private/strictly-isolated schedule titles never leak into another realm or external Agent prompt.
	for _, rm := range realms {
		if rm.Archived {
			continue
		}
		if resolvedCurrent != "" {
			if rm.ID == resolvedCurrent {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(rm.Isolation), "strict") ||
				strings.EqualFold(strings.TrimSpace(rm.Sensitivity), "high") {
				continue
			}
		}
		mems, mErr := r.ListMemories(ctx, rm.ID, 0)
		if mErr != nil {
			continue
		}
		realmCands := make([]scoredHint, 0, 8)
		for _, m := range mems {
			if isSupersededMemory(m) {
				continue
			}
			if !m.TimeBlocking && isRetrospectiveMemoTitle(m.Title) {
				continue
			}
			cueText := m.Title + " " + strings.Join(m.Tags, " ")
			cued := hasScheduleCue(cueText)
			schedDate := normalizeScheduledDate(m.ScheduledDate)
			eligible := m.TimeBlocking || (m.Kind == "event" && (schedDate != "" || cued)) || cued
			if !eligible {
				continue
			}

			tsStr := strings.TrimSpace(m.OccurredAt)
			if tsStr == "" {
				tsStr = strings.TrimSpace(m.CreatedAt)
			}
			var effectiveDay time.Time
			hasEffectiveDay := false
			isUpcoming := false

			if schedDate != "" {
				if d, ok := parseLocalDay(schedDate); ok {
					if d.Before(memPastCutoff) || d.After(futureCutoff) {
						continue
					}
					effectiveDay = d
					hasEffectiveDay = true
					isUpcoming = !d.Before(today)
				}
			} else if d, ok := parseLocalDay(tsStr); ok {
				if d.After(futureCutoff) {
					continue
				}
				if d.Before(memPastCutoff) && (!m.Pinned || resolvedCurrent != "") {
					continue
				}
				effectiveDay = d
				hasEffectiveDay = true
				isUpcoming = !d.Before(today)
			}

			title := strings.TrimSpace(m.Title)
			if title == "" {
				continue
			}
			title = truncateRadarRunes(title, 48)
			timeRange := strings.TrimSpace(m.TimeRange)

			dateLabel := ""
			if schedDate != "" {
				dateLabel = schedDate
				if timeRange != "" {
					dateLabel += " " + timeRange
				}
			} else if hasEffectiveDay {
				dateLabel = effectiveDay.Format("2006-01-02")
				if timeRange != "" {
					dateLabel += " " + timeRange
				}
			}
			priority := ""
			if m.TimeBlocking || strings.EqualFold(m.Impact, "high") {
				priority = "high"
			}

			realmCands = append(realmCands, scoredHint{
				hint: CrossRealmScheduleHint{
					Source:        "realm_memory",
					RealmID:       rm.ID,
					RealmName:     rm.Name,
					Accent:        rm.Accent,
					Title:         title,
					DateLabel:     dateLabel,
					ScheduledDate: schedDate,
					TimeRange:     timeRange,
					Priority:      priority,
				},
				upcoming:   isUpcoming,
				hasDate:    hasEffectiveDay,
				sortDay:    effectiveDay,
				timeBlock:  m.TimeBlocking,
				sourceRank: 0,
			})
		}

		sort.SliceStable(realmCands, func(i, j int) bool {
			if realmCands[i].upcoming != realmCands[j].upcoming {
				return realmCands[i].upcoming
			}
			if realmCands[i].upcoming && realmCands[j].upcoming && !realmCands[i].sortDay.Equal(realmCands[j].sortDay) {
				return realmCands[i].sortDay.Before(realmCands[j].sortDay)
			}
			if realmCands[i].timeBlock != realmCands[j].timeBlock {
				return realmCands[i].timeBlock
			}
			if realmCands[i].hasDate && realmCands[j].hasDate && !realmCands[i].sortDay.Equal(realmCands[j].sortDay) {
				return realmCands[i].sortDay.After(realmCands[j].sortDay)
			}
			return false
		})
		if len(realmCands) > 5 {
			realmCands = realmCands[:5]
		}
		collected = append(collected, realmCands...)
	}

	// 2. Open Action Inbox todos: include when DueDate in [-3d, +windowDays], OR ReminderAt in [-3d, +windowDays],
	// OR hasScheduleCue(td.Text), OR (Priority == "high" && DueDate != "").
	if todos, _, err := settingsapi.ListTodos(ctx, r.store); err == nil && len(todos) > 0 {
		todoCands := make([]scoredHint, 0, 8)
		for _, td := range todos {
			if strings.EqualFold(strings.TrimSpace(td.Status), "done") {
				continue
			}
			dueRaw := strings.TrimSpace(td.DueDate)
			remRaw := strings.TrimSpace(td.ReminderAt)
			dueNorm := normalizeScheduledDate(dueRaw)
			remNorm := normalizeScheduledDate(remRaw)

			dueDay, hasDue := parseLocalDay(dueNorm)
			dueInWindow := hasDue && !dueDay.Before(todoPastCutoff) && !dueDay.After(futureCutoff)

			remDay, hasRem := parseLocalDay(remNorm)
			remInWindow := remRaw != "" && hasRem && !remDay.Before(todoPastCutoff) && !remDay.After(futureCutoff)

			cued := hasScheduleCue(td.Text)
			highWithDue := strings.EqualFold(strings.TrimSpace(td.Priority), "high") && dueNorm != ""

			if isNonWorkRealm {
				// Non-work realms (e.g. Life / Invest) only see genuine time-occupying calendar blockers
				// (explicit timed reminder or schedule-occupation cue), never routine office follow-up todos.
				if !remInWindow && !cued {
					continue
				}
				if hasDue && dueDay.Before(today) && !remInWindow {
					continue
				}
			} else if !dueInWindow && !remInWindow && !cued && !highWithDue {
				continue
			}

			schedDate := dueNorm
			sortDay := dueDay
			hasDay := hasDue
			if schedDate == "" && remNorm != "" {
				schedDate = remNorm
				sortDay = remDay
				hasDay = hasRem
			}
			timeRange := ""
			if len(remRaw) >= 16 && (remRaw[10] == 'T' || remRaw[10] == ' ') {
				timeRange = remRaw[11:16]
			}

			dateLabel := ""
			if dueNorm != "" {
				dateLabel = "截止 " + dueNorm
			} else if len(remRaw) >= 16 {
				dateLabel = "提醒 " + strings.ReplaceAll(remRaw[:16], "T", " ")
			} else if strings.EqualFold(strings.TrimSpace(td.Priority), "high") {
				dateLabel = "高优"
			}

			todoCands = append(todoCands, scoredHint{
				hint: CrossRealmScheduleHint{
					Source:        "todo",
					RealmName:     "全局待办",
					Accent:        "orange",
					Title:         truncateRadarRunes(strings.TrimSpace(td.Text), 56),
					DateLabel:     dateLabel,
					ScheduledDate: schedDate,
					TimeRange:     timeRange,
					Priority:      strings.TrimSpace(td.Priority),
				},
				upcoming:   hasDay && !sortDay.Before(today),
				hasDate:    hasDay,
				sortDay:    sortDay,
				sourceRank: 1,
			})
		}
		sort.SliceStable(todoCands, func(i, j int) bool {
			if todoCands[i].upcoming != todoCands[j].upcoming {
				return todoCands[i].upcoming
			}
			if todoCands[i].hasDate && todoCands[j].hasDate && !todoCands[i].sortDay.Equal(todoCands[j].sortDay) {
				if todoCands[i].upcoming {
					return todoCands[i].sortDay.Before(todoCands[j].sortDay)
				}
				return todoCands[i].sortDay.After(todoCands[j].sortDay)
			}
			return false
		})
		if len(todoCands) > 6 {
			todoCands = todoCands[:6]
		}
		collected = append(collected, todoCands...)
	}

	// 3. Open Meeting Action Items with an explicit DueDate within [-3d, +windowDays] (title + due date only).
	if mItems, _, err := meetings.ListActionItems(ctx, r.store, "open"); err == nil && len(mItems) > 0 {
		mtgCands := make([]scoredHint, 0, 4)
		for _, it := range mItems {
			dueNorm := normalizeScheduledDate(it.DueDate)
			if dueNorm == "" {
				continue
			}
			dueDay, ok := parseLocalDay(dueNorm)
			if !ok || dueDay.Before(todoPastCutoff) || dueDay.After(futureCutoff) {
				continue
			}
			if isNonWorkRealm && !hasScheduleCue(it.Text) {
				continue
			}
			mtgCands = append(mtgCands, scoredHint{
				hint: CrossRealmScheduleHint{
					Source:        "meeting_action",
					RealmID:       "realm_work",
					RealmName:     "会议待办",
					Accent:        "cobalt",
					Title:         truncateRadarRunes(strings.TrimSpace(it.Text), 56),
					DateLabel:     "截止 " + dueNorm,
					ScheduledDate: dueNorm,
					Priority:      strings.TrimSpace(it.Priority),
				},
				upcoming:   !dueDay.Before(today),
				hasDate:    true,
				sortDay:    dueDay,
				sourceRank: 2,
			})
		}
		sort.SliceStable(mtgCands, func(i, j int) bool {
			if mtgCands[i].upcoming != mtgCands[j].upcoming {
				return mtgCands[i].upcoming
			}
			if !mtgCands[i].sortDay.Equal(mtgCands[j].sortDay) {
				if mtgCands[i].upcoming {
					return mtgCands[i].sortDay.Before(mtgCands[j].sortDay)
				}
				return mtgCands[i].sortDay.After(mtgCands[j].sortDay)
			}
			return false
		})
		if len(mtgCands) > 4 {
			mtgCands = mtgCands[:4]
		}
		collected = append(collected, mtgCands...)
	}

	// Global sort: upcoming dated items first (earliest first), then recent dated items, then undated cues.
	sort.SliceStable(collected, func(i, j int) bool {
		if collected[i].upcoming != collected[j].upcoming {
			return collected[i].upcoming
		}
		if collected[i].upcoming && collected[j].upcoming {
			if !collected[i].sortDay.Equal(collected[j].sortDay) {
				return collected[i].sortDay.Before(collected[j].sortDay)
			}
			return collected[i].sourceRank < collected[j].sourceRank
		}
		if collected[i].hasDate != collected[j].hasDate {
			return collected[i].hasDate
		}
		if collected[i].hasDate && collected[j].hasDate && !collected[i].sortDay.Equal(collected[j].sortDay) {
			return collected[i].sortDay.After(collected[j].sortDay)
		}
		return collected[i].sourceRank < collected[j].sourceRank
	})

	out := make([]CrossRealmScheduleHint, 0, len(collected))
	for _, c := range collected {
		out = append(out, c.hint)
	}
	return out
}

func truncateRadarRunes(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	if max <= 1 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}
