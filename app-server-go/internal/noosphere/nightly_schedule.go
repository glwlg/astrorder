package noosphere

import (
	"context"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"astrorder.dev/app-server/internal/store"
)

const defaultNightlyTimezone = "Asia/Shanghai"

// NightlyScheduleName returns the canonical scheduled-task title for a Realm's nightly consolidation.
func NightlyScheduleName(realm Realm) string {
	name := strings.TrimSpace(realm.Name)
	if name == "" {
		name = strings.TrimSpace(realm.Slug)
	}
	if name == "" {
		name = strings.TrimSpace(realm.ID)
	}
	return fmt.Sprintf("识海 · %s夜间整理", name)
}

// IsRealmNightlySchedule reports whether a schedule name belongs to the given Realm's nightly consolidation task.
func IsRealmNightlySchedule(name string, realm Realm) bool {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return false
	}
	return strings.EqualFold(trimmed, strings.TrimSpace(NightlyScheduleName(realm)))
}

func isAnyRealmNightlyScheduleName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return strings.HasPrefix(trimmed, "识海 · ") && strings.HasSuffix(trimmed, "夜间整理")
}

// DefaultRealmProjectTag returns the preferred Astrorder project tag used when binding projects to a Realm.
func DefaultRealmProjectTag(realm Realm) string {
	for _, t := range realm.ProjectTags {
		if clean := strings.TrimSpace(t); clean != "" {
			return clean
		}
	}
	if name := strings.TrimSpace(realm.Name); name != "" {
		return name
	}
	return strings.TrimSpace(realm.Slug)
}

// BuildRealmNightlyPrompt builds a concise, high-signal nightly consolidation instruction tailored to the Realm.
func BuildRealmNightlyPrompt(realm Realm) string {
	realmID := strings.TrimSpace(realm.ID)
	if realmID == "" {
		realmID = "realm_work"
	}
	realmName := strings.TrimSpace(realm.Name)
	if realmName == "" {
		realmName = realmID
	}
	subtitle := strings.TrimSpace(realm.Subtitle)
	if subtitle == "" {
		subtitle = strings.TrimSpace(realm.Description)
	}
	if subtitle == "" {
		subtitle = realmName + "域长期记忆与协作"
	}
	defaultTag := DefaultRealmProjectTag(realm)
	isWork := realmDomainKind(&realm, realmID) == "work"

	var b strings.Builder
	b.WriteString(fmt.Sprintf("请执行「%s」域（realm_id: %s，定位：%s）的夜间整理与高价值知识点沉淀任务。\n\n", realmName, realmID, subtitle))
	b.WriteString("【执行步骤】\n")
	b.WriteString(fmt.Sprintf("1. 先调用 `aoa mind realms projects --realm %s`，查看当前已归属本域的 `matched_projects` 以及星序中全部待评估项目 `unmatched_projects`。\n\n", realmID))

	b.WriteString("2. **若 `matched_projects` 为空（本域尚未关联任何项目）**：\n")
	b.WriteString(fmt.Sprintf("   - 结合 `unmatched_projects`（项目名、工作区路径、已有标签）与近期会话（`aoa sessions list`），判断哪些项目大概率归属「%s」（定位：%s）。\n", realmName, subtitle))
	b.WriteString("   - **不要**直接修改项目标签；请为每个高置信度候选项目提交待确认提案留给用户明日一键确认（确认后系统会自动为该项目打标）：\n")
	b.WriteString(fmt.Sprintf("     `aoa mind proposals create --realm %s --kind project_binding --title \"建议将项目「<项目名>」归入%s域\" --summary \"<简明判断理由>\" --project-key \"<id>\" --project-name \"<项目名>\" --workspace \"<路径>\" --tag \"%s\"`\n\n", realmID, realmName, defaultTag))

	b.WriteString("3. **若 `matched_projects` 非空**：\n")
	if isWork {
		b.WriteString(fmt.Sprintf("   - 调用 `aoa sessions digest --tag \"%s\" --since 24h` 与 `aoa sessions list` 找出过去 24 小时归属上述已匹配项目的活跃会话（**务必跳过所有 `noosphere-realms/*` 托管会话**，避免重复提取）；对真正包含拍板决策、架构规则或关键问题定调的会话，调用 `aoa sessions read` 通读完整上下文后再提炼，不要只看单句碎片；同时调用 `aoa meetings list` 核对近期会议纪要。\n", defaultTag))
	} else {
		b.WriteString(fmt.Sprintf("   - 调用 `aoa sessions digest --tag \"%s\" --since 24h` 与 `aoa sessions list` 找出过去 24 小时归属上述已匹配项目的活跃会话（**务必跳过所有 `noosphere-realms/*` 托管会话**，避免重复提取）；对高价值会话调用 `aoa sessions read` 通读完整上下文后再提炼，不要只看单句碎片。\n", defaultTag))
	}
	b.WriteString(fmt.Sprintf("   - 调用 `aoa mind overview --realm %s`，对照本域已有记忆、星体与原则去重。\n", realmID))
	b.WriteString("   - **独立知识点硬标准（宁缺毋滥，达不到标准一律不提提案）**：\n")
	b.WriteString("     - **自包含（脱离原对话也能 10 秒看懂）**：每条沉淀必须是完整、独立的知识点/决策结论/长期规则，必须写清「所属项目或场景背景 → 面临的核心问题/硬约束 → 最终拍板结论与可复用参数/红线/责任边界」。\n")
	b.WriteString("     - **严禁照搬对话碎片**：绝不允许出现“关键指令：确认，请按上述方案执行”“结论要点：1. 2.”这类缺少前因后果的原始片段摘抄。\n")
	b.WriteString("     - **过滤一次性过程噪音**：临时排障日志、单次代码修改流水账、git commit 列表、SQL 上线检查清单、`file:///` 路径链接或杂乱 Markdown 符号一律不进识海；仅沉淀未来决策/复用真正有用的长期知识（拍板结论、架构红线、承诺截止日、个人偏好、明确时间占用的日程、已验证的人物/系统关系）。\n")
	b.WriteString("   - 符合上述标准的高价值知识点，通过以下命令提交为待确认提案：\n")
	b.WriteString(fmt.Sprintf("     `aoa mind proposals create --realm %s --kind memory|relation|principle|entity --title \"<精准自包含的知识点标题>\" --summary \"<背景 + 核心约束 + 可复用结论的完整自然中文陈述>\" ...`\n", realmID))
	b.WriteString("   - 若今日未产生值得长期沉淀的新增知识点，请直接汇报“今日无新增高价值知识点”，不要硬凑提案。\n\n")

	b.WriteString("4. **复盘近期决策案例并提炼原则**：\n")
	b.WriteString(fmt.Sprintf("   - 调用 `aoa mind cases list --realm %s`，重点审阅本尊对已挂载工具工单的决策案例（尤其是 `agreed: false` 且带有 `user_reason` 的人工纠偏记录，以及重复出现的同类型放行/退回模式）。\n", realmID))
	b.WriteString("   - 若发现清晰的重复判断规律或值得长期固化的边界/红线/习惯，请通过 `aoa mind proposals create --realm " + realmID + " --kind principle --title \"<简洁原则标题>\" --summary \"<清晰的判定准则与适用边界>\"` 提交原则优化/新增提案留给本尊明日一键确认。\n\n")

	b.WriteString("5. **沙盒执行提示**：`aoa` 需读取技能目录旁的 `.token` 凭据并访问本机服务；若受限沙盒下返回 `Missing Astrorder agent token` 或网络被阻断，请直接以 `BypassSandbox: true` 重试该命令。")
	return b.String()
}

func isSystemGeneratedNightlyPrompt(prompt string) bool {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return true
	}
	return strings.HasPrefix(trimmed, "请执行「") &&
		(strings.Contains(trimmed, "的夜间整理与高价值记忆沉淀任务") ||
			strings.Contains(trimmed, "的夜间整理与高价值知识点沉淀任务"))
}

func nextDailyRunUTC(nowUTC time.Time, hour, minute int, tzName string) string {
	if hour < 0 || hour > 23 {
		hour = 3
	}
	if minute < 0 || minute > 59 {
		minute = 0
	}
	tz := strings.TrimSpace(tzName)
	if tz == "" {
		tz = defaultNightlyTimezone
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone(defaultNightlyTimezone, 8*3600)
	}
	localNow := nowUTC.UTC().In(loc)
	for dayOffset := 0; dayOffset <= 2; dayOffset++ {
		base := localNow.AddDate(0, 0, dayOffset)
		cand := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, loc)
		if cand.After(localNow) {
			return cand.UTC().Format(time.RFC3339)
		}
	}
	return localNow.Add(24 * time.Hour).UTC().Format(time.RFC3339)
}

// EnsureRealmNightlySchedule ensures a Realm session has its default daily nightly consolidation schedule.
// Returns (schedule, created, error); idempotent when an equivalent nightly schedule already exists on the session.
func EnsureRealmNightlySchedule(ctx context.Context, st *store.Store, realmID, agentID, sessionID string) (*store.SessionSchedule, bool, error) {
	if st == nil {
		return nil, false, fmt.Errorf("%w: store is required", ErrInvalidInput)
	}
	agentID = strings.TrimSpace(agentID)
	sessionID = strings.TrimSpace(sessionID)
	if agentID == "" || sessionID == "" {
		return nil, false, fmt.Errorf("%w: agent_id and session_id are required", ErrInvalidInput)
	}

	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		return nil, false, err
	}
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		return nil, false, err
	}
	resolvedID := repo.ResolveRealmID(ctx, realmID)
	var target *Realm
	for i := range realms {
		if realms[i].ID == resolvedID || strings.EqualFold(realms[i].Slug, strings.TrimSpace(realmID)) {
			cp := realms[i]
			target = &cp
			break
		}
	}
	if target == nil {
		return nil, false, fmt.Errorf("%w: realm %q not found", ErrNotFound, realmID)
	}

	existingList, err := st.ListSessionSchedules(ctx, agentID, sessionID)
	if err != nil {
		return nil, false, err
	}
	for i := range existingList {
		if IsRealmNightlySchedule(existingList[i].Name, *target) {
			cp := existingList[i]
			desiredPrompt := BuildRealmNightlyPrompt(*target)
			if isSystemGeneratedNightlyPrompt(cp.Prompt) && strings.TrimSpace(cp.Prompt) != strings.TrimSpace(desiredPrompt) {
				cp.Prompt = desiredPrompt
				if saved, uErr := st.UpdateSessionSchedule(ctx, cp); uErr == nil && saved != nil {
					cp = *saved
				}
			}
			return &cp, false, nil
		}
	}

	cfg := repo.GetScheduleConfig(ctx)
	dailyTime := fmt.Sprintf("%02d:%02d", cfg.DreamHour, cfg.DreamMinute)
	nextRunAt := nextDailyRunUTC(time.Now().UTC(), cfg.DreamHour, cfg.DreamMinute, defaultNightlyTimezone)

	created, err := st.CreateSessionSchedule(ctx, store.SessionSchedule{
		AgentID:         agentID,
		SessionID:       sessionID,
		Name:            NightlyScheduleName(*target),
		Prompt:          BuildRealmNightlyPrompt(*target),
		Enabled:         true,
		ScheduleKind:    "daily",
		DailyTime:       dailyTime,
		Timezone:        defaultNightlyTimezone,
		WhenBusy:        "queue",
		MisfirePolicy:   "skip",
		MisfireGraceSec: 900,
		NextRunAt:       nextRunAt,
	})
	if err != nil {
		return nil, false, err
	}
	// Nightly consolidation runs unattended at 03:00; default unset sessions to full_access
	// so Antigravity/Codex do not block waiting for human approval overnight.
	if sess, gErr := st.GetSession(ctx, agentID, sessionID); gErr == nil && sess != nil {
		if cur, _ := sess["selected_approval_mode"].(string); strings.TrimSpace(cur) == "" {
			_, _ = st.SetSessionApprovalModeBinding(ctx, agentID, sessionID, "full_access")
		}
	}
	return &created, true, nil
}

// SyncRealmNightlyScheduleTimes updates DailyTime & NextRunAt across all existing Realm nightly consolidation schedules
// whenever the user updates the global Nightly Dreamer time via PUT /api/v1/noosphere/schedule.
func SyncRealmNightlyScheduleTimes(ctx context.Context, st *store.Store, dreamHour, dreamMinute int) ([]store.SessionSchedule, error) {
	if st == nil {
		return nil, nil
	}
	if dreamHour < 0 || dreamHour > 23 {
		dreamHour = 3
	}
	if dreamMinute < 0 || dreamMinute > 59 {
		dreamMinute = 0
	}

	items, err := st.ListSessionSchedules(ctx, "", "")
	if err != nil {
		return nil, err
	}
	repo := NewRepository(st, nil)
	realms, _ := repo.ListRealms(ctx)

	newDailyTime := fmt.Sprintf("%02d:%02d", dreamHour, dreamMinute)
	nowUTC := time.Now().UTC()
	updated := make([]store.SessionSchedule, 0)

	for _, item := range items {
		matched := isAnyRealmNightlyScheduleName(item.Name)
		if !matched {
			for _, rm := range realms {
				if IsRealmNightlySchedule(item.Name, rm) {
					matched = true
					break
				}
			}
		}
		if !matched {
			continue
		}
		tz := strings.TrimSpace(item.Timezone)
		if tz == "" {
			tz = defaultNightlyTimezone
		}
		item.ScheduleKind = "daily"
		item.DailyTime = newDailyTime
		item.Timezone = tz
		if item.Enabled {
			item.NextRunAt = nextDailyRunUTC(nowUTC, dreamHour, dreamMinute, tz)
		}
		saved, uErr := st.UpdateSessionSchedule(ctx, item)
		if uErr == nil && saved != nil {
			updated = append(updated, *saved)
		}
	}
	return updated, nil
}

// HasActiveRealmNightlySchedule reports whether an enabled flagship nightly consolidation schedule
// exists for the given Realm so the legacy sensory Dreamer loop can yield cleanly without duplication.
func HasActiveRealmNightlySchedule(ctx context.Context, st *store.Store, realm Realm) bool {
	if st == nil {
		return false
	}
	items, err := st.ListSessionSchedules(ctx, "", "")
	if err != nil {
		return false
	}
	for _, item := range items {
		if item.Enabled && IsRealmNightlySchedule(item.Name, realm) {
			return true
		}
	}
	return false
}

// RealmNightlyScheduleStatus summarizes the active flagship Realm nightly consolidation schedule
// for UI presentation in the Noosphere "夜间整理" card.
type RealmNightlyScheduleStatus struct {
	Exists     bool   `json:"exists"`
	Enabled    bool   `json:"enabled"`
	ScheduleID string `json:"schedule_id,omitempty"`
	Name       string `json:"name,omitempty"`
	RealmID    string `json:"realm_id,omitempty"`
	RealmName  string `json:"realm_name,omitempty"`
	AgentID    string `json:"agent_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	SessionKey string `json:"session_key,omitempty"`
	DailyTime  string `json:"daily_time,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	LastRunAt  string `json:"last_run_at,omitempty"`
	NextRunAt  string `json:"next_run_at,omitempty"`
	LastStatus string `json:"last_status,omitempty"`
}

// GetRealmNightlyScheduleStatus inspects session_schedules and returns the flagship nightly
// consolidation schedule status for a concrete Realm (or the most recently active flagship
// schedule across realms when realmRef is empty).
func GetRealmNightlyScheduleStatus(ctx context.Context, st *store.Store, realmRef string) *RealmNightlyScheduleStatus {
	if st == nil {
		return nil
	}
	repo := NewRepository(st, nil)
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		return nil
	}
	targetRealmID := repo.ResolveRealmID(ctx, realmRef)
	items, err := st.ListSessionSchedules(ctx, "", "")
	if err != nil {
		return nil
	}

	var best *RealmNightlyScheduleStatus
	for _, item := range items {
		var matchedRealm *Realm
		for i := range realms {
			if IsRealmNightlySchedule(item.Name, realms[i]) {
				cp := realms[i]
				matchedRealm = &cp
				break
			}
		}
		if matchedRealm == nil {
			continue
		}
		if targetRealmID != "" && matchedRealm.ID != targetRealmID {
			continue
		}
		cand := &RealmNightlyScheduleStatus{
			Exists:     true,
			Enabled:    item.Enabled,
			ScheduleID: item.ID,
			Name:       item.Name,
			RealmID:    matchedRealm.ID,
			RealmName:  matchedRealm.Name,
			AgentID:    item.AgentID,
			SessionID:  item.SessionID,
			SessionKey: strings.TrimSpace(item.AgentID) + "::" + strings.TrimSpace(item.SessionID),
			DailyTime:  item.DailyTime,
			Timezone:   item.Timezone,
			LastRunAt:  item.LastRunAt,
			NextRunAt:  item.NextRunAt,
			LastStatus: item.LastStatus,
		}
		if best == nil {
			best = cand
			continue
		}
		// Prefer enabled schedules, then schedules with a more recent LastRunAt.
		if cand.Enabled != best.Enabled {
			if cand.Enabled {
				best = cand
			}
			continue
		}
		if cand.LastRunAt > best.LastRunAt {
			best = cand
		}
	}
	return best
}

// RefreshRealmNightlySchedulePrompts updates system-generated prompts on existing Realm nightly
// consolidation schedules to the latest self-contained knowledge-point standard while leaving
// any user-customized prompts untouched.
func RefreshRealmNightlySchedulePrompts(ctx context.Context, st *store.Store) (int, error) {
	if st == nil {
		return 0, nil
	}
	repo := NewRepository(st, nil)
	realms, err := repo.ListRealms(ctx)
	if err != nil {
		return 0, err
	}
	items, err := st.ListSessionSchedules(ctx, "", "")
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, item := range items {
		var matchedRealm *Realm
		for i := range realms {
			if IsRealmNightlySchedule(item.Name, realms[i]) {
				cp := realms[i]
				matchedRealm = &cp
				break
			}
		}
		if matchedRealm == nil || !isSystemGeneratedNightlyPrompt(item.Prompt) {
			continue
		}
		desired := BuildRealmNightlyPrompt(*matchedRealm)
		if strings.TrimSpace(item.Prompt) == strings.TrimSpace(desired) {
			continue
		}
		item.Prompt = desired
		if _, uErr := st.UpdateSessionSchedule(ctx, item); uErr == nil {
			updated++
		}
	}
	return updated, nil
}
