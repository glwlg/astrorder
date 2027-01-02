package noosphere

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/llmcompat"
)

const (
	defaultSleepStartHour = 1
	defaultSleepEndHour   = 5
	maxSleepHistory       = 7
	maxSleepChangesPerRun = 24
	sleepReceiptMaxAgeDay = 14
)

type selfSleepChange struct {
	Kind        string   `json:"kind"` // "merge_memories" | "supersede_memories" | "merge_principles" | "merge_knowledge"
	RealmID     string   `json:"realm_id"`
	KeepID      string   `json:"keep_id,omitempty"`
	KeepTitle   string   `json:"keep_title,omitempty"`
	AbsorbedIDs []string `json:"absorbed_ids"`
	Absorbed    []string `json:"absorbed_titles,omitempty"`
	Reason      string   `json:"reason"`
}

type selfSleepUndoItem struct {
	Kind      string         `json:"kind"` // "memory" | "principle" | "knowledge"
	Memory    *Memory        `json:"memory,omitempty"`
	Principle *Principle     `json:"principle,omitempty"`
	Knowledge *KnowledgeItem `json:"knowledge,omitempty"`
}

type selfSleepRun struct {
	ID               string            `json:"id"`
	Day              string            `json:"day"`
	Trigger          string            `json:"trigger"` // "auto" | "manual"
	StartedAt        int64             `json:"started_at"`
	FinishedAt       int64             `json:"finished_at"`
	Summary          string            `json:"summary"`
	MemoriesBefore   int               `json:"memories_before"`
	MemoriesAfter    int               `json:"memories_after"`
	PrinciplesBefore int               `json:"principles_before"`
	PrinciplesAfter  int               `json:"principles_after"`
	KnowledgeBefore  int               `json:"knowledge_before"`
	KnowledgeAfter   int               `json:"knowledge_after"`
	Changes          []selfSleepChange `json:"changes,omitempty"`
	Undone           bool              `json:"undone,omitempty"`
}

type selfSleepState struct {
	Disabled      bool                `json:"disabled,omitempty"`
	DreamDisabled bool                `json:"dream_disabled,omitempty"`
	StartHour     int                 `json:"start_hour,omitempty"`
	EndHour       int                 `json:"end_hour,omitempty"`
	WantNow       bool                `json:"want_now,omitempty"`
	WantDreamNow  bool                `json:"want_dream_now,omitempty"`
	Running       bool                `json:"running,omitempty"`
	LastDay       string              `json:"last_day,omitempty"`
	LastAt        int64               `json:"last_at,omitempty"`
	Status        string              `json:"status,omitempty"`
	History       []selfSleepRun      `json:"history,omitempty"`
	Dreams        []selfDream         `json:"dreams,omitempty"`
	LastUndoID    string              `json:"last_undo_id,omitempty"`
	LastUndo      []selfSleepUndoItem `json:"last_undo,omitempty"`
}

type selfSleepView struct {
	Enabled      bool           `json:"enabled"`
	DreamEnabled bool           `json:"dream_enabled"`
	StartHour    int            `json:"start_hour"`
	EndHour      int            `json:"end_hour"`
	Running      bool           `json:"running"`
	LastDay      string         `json:"last_day,omitempty"`
	LastAt       int64          `json:"last_at,omitempty"`
	Status       string         `json:"status,omitempty"`
	CanUndoID    string         `json:"can_undo_id,omitempty"`
	History      []selfSleepRun `json:"history,omitempty"`
	Dreams       []selfDream    `json:"dreams,omitempty"`
}

func (s *selfSleepState) window() (int, int) {
	start := s.StartHour
	end := s.EndHour
	if start == 0 && end == 0 {
		return defaultSleepStartHour, defaultSleepEndHour
	}
	if start < 0 || start > 23 {
		start = defaultSleepStartHour
	}
	if end < 0 || end > 23 || end == start {
		end = (start + 4) % 24
	}
	return start, end
}

func (s *selfSleepState) inWindow(hour int) bool {
	start, end := s.window()
	if start < end {
		return hour >= start && hour < end
	}
	return hour >= start || hour < end
}

func (s *selfSleepState) view() *selfSleepView {
	start, end := s.window()
	canUndo := ""
	if s.LastUndoID != "" && len(s.LastUndo) > 0 {
		for _, run := range s.History {
			if run.ID == s.LastUndoID && !run.Undone {
				canUndo = s.LastUndoID
				break
			}
		}
	}
	return &selfSleepView{
		Enabled:      !s.Disabled,
		DreamEnabled: !s.DreamDisabled,
		StartHour:    start,
		EndHour:      end,
		Running:      s.Running || s.WantNow || s.WantDreamNow,
		LastDay:      s.LastDay,
		LastAt:       s.LastAt,
		Status:       s.Status,
		CanUndoID:    canUndo,
		History:      slices.Clone(s.History),
		Dreams:       slices.Clone(s.Dreams),
	}
}

type sleepMergeMemoriesOp struct {
	KeepID    string   `json:"keep_id"`
	AbsorbIDs []string `json:"absorb_ids"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Reason    string   `json:"reason"`
}

type sleepSupersedeMemoryOp struct {
	ID             string `json:"id"`
	SupersededByID string `json:"superseded_by_id"`
	Reason         string `json:"reason"`
}

type sleepMergePrinciplesOp struct {
	KeepID    string   `json:"keep_id"`
	AbsorbIDs []string `json:"absorb_ids"`
	Title     string   `json:"title"`
	Statement string   `json:"statement"`
	Reason    string   `json:"reason"`
}

type sleepMergeKnowledgeOp struct {
	KeepID     string   `json:"keep_id"`
	AbsorbIDs  []string `json:"absorb_ids"`
	Title      string   `json:"title"`
	L0Summary  string   `json:"l0_summary"`
	L1Overview string   `json:"l1_overview"`
	Reason     string   `json:"reason"`
}

type sleepPlan struct {
	MergeMemories     []sleepMergeMemoriesOp   `json:"merge_memories"`
	SupersedeMemories []sleepSupersedeMemoryOp `json:"supersede_memories"`
	MergePrinciples   []sleepMergePrinciplesOp `json:"merge_principles"`
	MergeKnowledge    []sleepMergeKnowledgeOp  `json:"merge_knowledge"`
}

func isRoutinePreflightMemory(m Memory) bool {
	if m.Pinned {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(m.Title), "预审结论") ||
		strings.HasPrefix(strings.TrimSpace(m.SourceRef), "preflight")
}

func parseMemoryAgeDays(m Memory, now time.Time) float64 {
	for _, raw := range []string{m.CreatedAt, m.OccurredAt, m.UpdatedAt} {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			return now.Sub(t).Hours() / 24
		}
		if t, err := time.Parse(time.DateOnly, raw); err == nil {
			return now.Sub(t).Hours() / 24
		}
	}
	return 0
}

func buildSleepMessages(realmName, realmID string, memories []Memory, principles []Principle, knowledge []KnowledgeItem) []llmcompat.ChatMessage {
	type memCard struct {
		ID      string `json:"id"`
		Kind    string `json:"kind"`
		Date    string `json:"date"`
		Pinned  bool   `json:"pinned,omitempty"`
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	type priCard struct {
		ID        string `json:"id"`
		Category  string `json:"category"`
		Date      string `json:"date"`
		Title     string `json:"title"`
		Statement string `json:"statement"`
	}
	type knowCard struct {
		ID        string `json:"id"`
		Kind      string `json:"kind"`
		Date      string `json:"date"`
		Title     string `json:"title"`
		L0Summary string `json:"l0_summary"`
	}

	mCards := make([]memCard, 0, len(memories))
	for _, m := range memories {
		if len(mCards) >= 80 {
			break
		}
		d := m.CreatedAt
		if len(d) >= 10 {
			d = d[:10]
		}
		mCards = append(mCards, memCard{
			ID:      m.ID,
			Kind:    m.Kind,
			Date:    d,
			Pinned:  m.Pinned,
			Title:   trimRunes(m.Title, 80),
			Content: trimRunes(m.Content, 240),
		})
	}
	pCards := make([]priCard, 0, len(principles))
	for _, p := range principles {
		if len(pCards) >= 60 {
			break
		}
		d := p.UpdatedAt
		if len(d) >= 10 {
			d = d[:10]
		}
		pCards = append(pCards, priCard{
			ID:        p.ID,
			Category:  p.Category,
			Date:      d,
			Title:     trimRunes(p.Title, 80),
			Statement: trimRunes(p.Statement, 220),
		})
	}
	kCards := make([]knowCard, 0, len(knowledge))
	for _, k := range knowledge {
		if len(kCards) >= 50 {
			break
		}
		d := k.UpdatedAt
		if len(d) >= 10 {
			d = d[:10]
		}
		kCards = append(kCards, knowCard{
			ID:        k.ID,
			Kind:      k.Kind,
			Date:      d,
			Title:     trimRunes(k.Title, 80),
			L0Summary: trimRunes(k.L0Summary, 180),
		})
	}

	payload, _ := json.Marshal(map[string]any{
		"realm":      realmName,
		"realm_id":   realmID,
		"memories":   mCards,
		"principles": pCards,
		"knowledge":  kCards,
	})

	sys := `你正在执行星序「识海」的夜间睡眠记忆整合（类似人类睡眠中的慢波记忆巩固）。
这不是白天工作，严禁新增无关记忆，也不要调用任何外部工具。
唯一目标：对本域已有记忆（memories）、原则（principles）与知识（knowledge）做【去重、新旧交替整合、碎片合并、过期阶段清理】，让长期记忆更精炼统一。

必须遵守的四条铁律：
1. 仅合并确定属于同一主题、同一规则或同一项目先后演进的条目（例如连续多天同一项目的旧进度与最新闭环、同一类审批规则的多条零散细化、新纠偏覆盖旧口径）；宁可保守保留，绝不把不同主题硬拼。
2. 合并后的保留条目（keep_id，优先保留最新或已置顶 pinned=true 的那条）必须完整保留所有依然有效的关键数字、日期、人名、边界与红线，严禁丢掉重要结论。
3. 严禁单独废弃 pinned=true 的记忆（只能将它与同主题记忆合并，系统会自动保留置顶）；严禁把 category="redline" 的红线原则降级或丢失。
4. 若本域目前已经很整洁、没有明显重复或新旧覆盖，直接返回空 JSON 对象 {}。

仅输出一个严格合法的 JSON 对象（不要输出任何额外解释）：
{
  "merge_memories": [
    {"keep_id": "mem_...", "absorb_ids": ["mem_..."], "title": "合并后的精准标题", "content": "整合后的完整自然中文内容", "reason": "合并原因"}
  ],
  "supersede_memories": [
    {"id": "mem_...", "superseded_by_id": "mem_...(可选)", "reason": "已被最新状态覆盖或过时原因"}
  ],
  "merge_principles": [
    {"keep_id": "pri_...", "absorb_ids": ["pri_..."], "title": "整合后的统一原则标题", "statement": "完整统一的判定准则与适用边界", "reason": "合并原因"}
  ],
  "merge_knowledge": [
    {"keep_id": "know_...", "absorb_ids": ["know_..."], "title": "整合后的知识标题", "l0_summary": "一句话摘要", "l1_overview": "精炼核心要点", "reason": "合并原因"}
  ]
}`
	return []llmcompat.ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(payload)},
	}
}

func (r *Repository) runSelfSleepRealm(
	ctx context.Context,
	model aiprovider.ResolvedModel,
	realmID, realmName string,
	now time.Time,
	maxOps int,
) (changes []selfSleepChange, undoItems []selfSleepUndoItem, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter int, err error) {
	allMem, err := r.ListMemories(ctx, realmID, 500)
	if err != nil {
		return nil, nil, 0, 0, 0, 0, 0, 0, err
	}
	activeMem := make([]Memory, 0, len(allMem))
	coreMem := make([]Memory, 0, len(allMem))
	staleReceipts := make([]Memory, 0)
	for _, m := range allMem {
		if m.RealmID != realmID || isSupersededMemory(m) || m.SupersededByID != "" {
			continue
		}
		activeMem = append(activeMem, m)
		if isRoutinePreflightMemory(m) {
			if parseMemoryAgeDays(m, now) >= sleepReceiptMaxAgeDay {
				staleReceipts = append(staleReceipts, m)
			}
			continue
		}
		coreMem = append(coreMem, m)
	}
	allPri, err := r.ListPrinciples(ctx, realmID, false)
	if err != nil {
		return nil, nil, 0, 0, 0, 0, 0, 0, err
	}
	activePri := make([]Principle, 0, len(allPri))
	for _, p := range allPri {
		if p.Active && p.RealmID == realmID {
			activePri = append(activePri, p)
		}
	}
	allKnow, err := r.ListKnowledge(ctx, KnowledgeFilter{RealmID: realmID, Status: "active", Limit: 100})
	if err != nil {
		return nil, nil, 0, 0, 0, 0, 0, 0, err
	}
	activeKnow := make([]KnowledgeItem, 0, len(allKnow))
	for _, k := range allKnow {
		if k.RealmID == realmID && k.Status == "active" && k.SupersededByID == "" {
			activeKnow = append(activeKnow, k)
		}
	}

	memBefore = len(activeMem)
	priBefore = len(activePri)
	knowBefore = len(activeKnow)
	memAfter, priAfter, knowAfter = memBefore, priBefore, knowBefore

	// 1. Deterministically compact expired (>14d) routine non-pinned preflight receipts without LLM cost.
	touchedMem := map[string]bool{}
	if len(staleReceipts) > 0 {
		absorbedIDs := make([]string, 0, len(staleReceipts))
		absorbedTitles := make([]string, 0, min(len(staleReceipts), 5))
		nowRFC := r.nowRFC3339()
		for _, m := range staleReceipts {
			orig := m
			undoItems = append(undoItems, selfSleepUndoItem{Kind: "memory", Memory: &orig})
			m.Status = "superseded"
			m.SupersededReason = fmt.Sprintf("夜间睡眠精简：超过 %d 天的例行预审流水，规律已沉淀至原则", sleepReceiptMaxAgeDay)
			m.UpdatedAt = nowRFC
			if err := r.saveSleepMemory(ctx, m); err != nil {
				return nil, nil, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
			}
			touchedMem[m.ID] = true
			absorbedIDs = append(absorbedIDs, m.ID)
			if len(absorbedTitles) < 5 {
				absorbedTitles = append(absorbedTitles, trimRunes(m.Title, 48))
			}
			memAfter--
		}
		changes = append(changes, selfSleepChange{
			Kind:        "supersede_memories",
			RealmID:     realmID,
			AbsorbedIDs: absorbedIDs,
			Absorbed:    absorbedTitles,
			Reason:      fmt.Sprintf("自动归档 %d 条超过 %d 天的例行预审流水（可一键撤销）", len(absorbedIDs), sleepReceiptMaxAgeDay),
		})
	}

	// 2. Skip LLM call when realm has too few active items to consolidate.
	if len(coreMem) < 2 && len(activePri) < 2 && len(activeKnow) < 2 {
		return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, nil
	}

	// Sort newest first so the consolidation window prioritizes recent overlapping items.
	sort.Slice(coreMem, func(i, j int) bool { return coreMem[i].CreatedAt > coreMem[j].CreatedAt })
	sort.Slice(activePri, func(i, j int) bool { return activePri[i].UpdatedAt > activePri[j].UpdatedAt })
	sort.Slice(activeKnow, func(i, j int) bool { return activeKnow[i].UpdatedAt > activeKnow[j].UpdatedAt })

	raw, err := r.selfCompletion(ctx, model, buildSleepMessages(realmName, realmID, coreMem, activePri, activeKnow))
	if err != nil {
		return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
	}
	var plan sleepPlan
	if err := decodeSelfJSON(raw, &plan); err != nil {
		return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
	}

	memMap := make(map[string]Memory, len(coreMem))
	for _, m := range coreMem {
		memMap[m.ID] = m
	}
	priMap := make(map[string]Principle, len(activePri))
	for _, p := range activePri {
		priMap[p.ID] = p
	}
	knowMap := make(map[string]KnowledgeItem, len(activeKnow))
	for _, k := range activeKnow {
		knowMap[k.ID] = k
	}

	touchedPri := map[string]bool{}
	touchedKnow := map[string]bool{}
	nowRFC := r.nowRFC3339()
	opsApplied := 0

	// 3a. Merge memories
	for _, op := range plan.MergeMemories {
		if opsApplied >= maxOps {
			break
		}
		keepID := strings.TrimSpace(op.KeepID)
		keep, ok := memMap[keepID]
		if !ok || touchedMem[keepID] || strings.TrimSpace(op.Title) == "" || strings.TrimSpace(op.Content) == "" {
			continue
		}
		var absorbed []Memory
		seenAbs := map[string]bool{}
		for _, aid := range op.AbsorbIDs {
			aid = strings.TrimSpace(aid)
			if aid == "" || aid == keepID || seenAbs[aid] || touchedMem[aid] {
				continue
			}
			if m, exists := memMap[aid]; exists {
				seenAbs[aid] = true
				absorbed = append(absorbed, m)
			}
		}
		if len(absorbed) == 0 {
			continue
		}

		origKeep := keep
		undoItems = append(undoItems, selfSleepUndoItem{Kind: "memory", Memory: &origKeep})
		tags := append([]string(nil), keep.Tags...)
		eids := append([]string(nil), keep.EntityIDs...)
		pinned := keep.Pinned
		absIDs := make([]string, 0, len(absorbed))
		absTitles := make([]string, 0, len(absorbed))
		for _, am := range absorbed {
			origAbs := am
			undoItems = append(undoItems, selfSleepUndoItem{Kind: "memory", Memory: &origAbs})
			if am.Pinned {
				pinned = true
			}
			tags = append(tags, am.Tags...)
			eids = append(eids, am.EntityIDs...)
			absIDs = append(absIDs, am.ID)
			absTitles = append(absTitles, trimRunes(am.Title, 48))
		}
		keep.Title = strings.TrimSpace(op.Title)
		keep.Content = strings.TrimSpace(op.Content)
		keep.Pinned = pinned
		keep.Tags = cleanStrings(tags)
		keep.EntityIDs = cleanStrings(eids)
		keep.UpdatedAt = nowRFC
		if err := r.saveSleepMemory(ctx, keep); err != nil {
			return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
		}
		touchedMem[keep.ID] = true
		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "同主题新旧记忆整合"
		}
		for _, am := range absorbed {
			am.Status = "superseded"
			am.SupersededByID = keep.ID
			am.SupersededReason = "夜间睡眠整合：" + trimRunes(reason, 100)
			am.UpdatedAt = nowRFC
			if err := r.saveSleepMemory(ctx, am); err != nil {
				return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
			}
			touchedMem[am.ID] = true
			memAfter--
		}
		changes = append(changes, selfSleepChange{
			Kind:        "merge_memories",
			RealmID:     realmID,
			KeepID:      keep.ID,
			KeepTitle:   trimRunes(keep.Title, 64),
			AbsorbedIDs: absIDs,
			Absorbed:    absTitles,
			Reason:      trimRunes(reason, 120),
		})
		opsApplied++
	}

	// 3b. Supersede obsolete non-pinned memories
	for _, op := range plan.SupersedeMemories {
		if opsApplied >= maxOps {
			break
		}
		id := strings.TrimSpace(op.ID)
		m, ok := memMap[id]
		if !ok || touchedMem[id] || m.Pinned {
			continue
		}
		byID := strings.TrimSpace(op.SupersededByID)
		if byID != "" {
			if _, validBy := memMap[byID]; !validBy || byID == id {
				byID = ""
			}
		}
		orig := m
		undoItems = append(undoItems, selfSleepUndoItem{Kind: "memory", Memory: &orig})
		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "已被更新事实覆盖"
		}
		m.Status = "superseded"
		m.SupersededByID = byID
		m.SupersededReason = "夜间睡眠精简：" + trimRunes(reason, 100)
		m.UpdatedAt = nowRFC
		if err := r.saveSleepMemory(ctx, m); err != nil {
			return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
		}
		touchedMem[id] = true
		memAfter--
		changes = append(changes, selfSleepChange{
			Kind:        "supersede_memories",
			RealmID:     realmID,
			KeepID:      byID,
			AbsorbedIDs: []string{m.ID},
			Absorbed:    []string{trimRunes(m.Title, 64)},
			Reason:      trimRunes(reason, 120),
		})
		opsApplied++
	}

	// 3c. Merge overlapping principles (preserving redline category strictly)
	for _, op := range plan.MergePrinciples {
		if opsApplied >= maxOps {
			break
		}
		keepID := strings.TrimSpace(op.KeepID)
		keep, ok := priMap[keepID]
		if !ok || touchedPri[keepID] || strings.TrimSpace(op.Title) == "" || strings.TrimSpace(op.Statement) == "" {
			continue
		}
		var absorbed []Principle
		seenAbs := map[string]bool{}
		for _, aid := range op.AbsorbIDs {
			aid = strings.TrimSpace(aid)
			if aid == "" || aid == keepID || seenAbs[aid] || touchedPri[aid] {
				continue
			}
			if p, exists := priMap[aid]; exists {
				seenAbs[aid] = true
				absorbed = append(absorbed, p)
			}
		}
		if len(absorbed) == 0 {
			continue
		}

		origKeep := keep
		undoItems = append(undoItems, selfSleepUndoItem{Kind: "principle", Principle: &origKeep})
		tags := append([]string(nil), keep.Tags...)
		evIDs := append([]string(nil), keep.EvidenceMemoryIDs...)
		evCount := keep.EvidenceCount
		isRedline := keep.Category == "redline"
		absIDs := make([]string, 0, len(absorbed))
		absTitles := make([]string, 0, len(absorbed))
		for _, ap := range absorbed {
			origAbs := ap
			undoItems = append(undoItems, selfSleepUndoItem{Kind: "principle", Principle: &origAbs})
			if ap.Category == "redline" {
				isRedline = true
			}
			tags = append(tags, ap.Tags...)
			evIDs = append(evIDs, ap.EvidenceMemoryIDs...)
			evCount += max(ap.EvidenceCount, 1)
			absIDs = append(absIDs, ap.ID)
			absTitles = append(absTitles, trimRunes(ap.Title, 48))
		}
		keep.Title = strings.TrimSpace(op.Title)
		keep.Statement = strings.TrimSpace(op.Statement)
		if isRedline {
			keep.Category = "redline"
		}
		keep.Tags = cleanStrings(tags)
		keep.EvidenceMemoryIDs = cleanStrings(evIDs)
		keep.EvidenceCount = evCount
		keep.Active = true
		keep.UpdatedAt = nowRFC
		if err := r.saveSleepPrinciple(ctx, keep); err != nil {
			return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
		}
		touchedPri[keep.ID] = true
		for _, ap := range absorbed {
			ap.Active = false
			ap.UpdatedAt = nowRFC
			if err := r.saveSleepPrinciple(ctx, ap); err != nil {
				return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
			}
			touchedPri[ap.ID] = true
			priAfter--
		}
		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "同规则碎片原则统一合并"
		}
		changes = append(changes, selfSleepChange{
			Kind:        "merge_principles",
			RealmID:     realmID,
			KeepID:      keep.ID,
			KeepTitle:   trimRunes(keep.Title, 64),
			AbsorbedIDs: absIDs,
			Absorbed:    absTitles,
			Reason:      trimRunes(reason, 120),
		})
		opsApplied++
	}

	// 3d. Merge overlapping knowledge items
	for _, op := range plan.MergeKnowledge {
		if opsApplied >= maxOps {
			break
		}
		keepID := strings.TrimSpace(op.KeepID)
		keep, ok := knowMap[keepID]
		if !ok || touchedKnow[keepID] || strings.TrimSpace(op.Title) == "" || strings.TrimSpace(op.L0Summary) == "" {
			continue
		}
		var absorbed []KnowledgeItem
		seenAbs := map[string]bool{}
		for _, aid := range op.AbsorbIDs {
			aid = strings.TrimSpace(aid)
			if aid == "" || aid == keepID || seenAbs[aid] || touchedKnow[aid] {
				continue
			}
			if k, exists := knowMap[aid]; exists {
				seenAbs[aid] = true
				absorbed = append(absorbed, k)
			}
		}
		if len(absorbed) == 0 {
			continue
		}

		origKeep := keep
		undoItems = append(undoItems, selfSleepUndoItem{Kind: "knowledge", Knowledge: &origKeep})
		tags := append([]string(nil), keep.Tags...)
		absIDs := make([]string, 0, len(absorbed))
		absTitles := make([]string, 0, len(absorbed))
		for _, ak := range absorbed {
			origAbs := ak
			undoItems = append(undoItems, selfSleepUndoItem{Kind: "knowledge", Knowledge: &origAbs})
			tags = append(tags, ak.Tags...)
			absIDs = append(absIDs, ak.ID)
			absTitles = append(absTitles, trimRunes(ak.Title, 48))
		}
		keep.Title = strings.TrimSpace(op.Title)
		keep.L0Summary = strings.TrimSpace(op.L0Summary)
		if ov := strings.TrimSpace(op.L1Overview); ov != "" {
			keep.L1Overview = ov
		}
		keep.Tags = cleanStrings(tags)
		keep.UpdatedAt = nowRFC
		keep.VerifiedAt = nowRFC
		if err := r.saveSleepKnowledge(ctx, keep); err != nil {
			return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
		}
		touchedKnow[keep.ID] = true
		for _, ak := range absorbed {
			ak.Status = "superseded"
			ak.SupersededByID = keep.ID
			ak.UpdatedAt = nowRFC
			if err := r.saveSleepKnowledge(ctx, ak); err != nil {
				return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, err
			}
			touchedKnow[ak.ID] = true
			knowAfter--
		}
		reason := strings.TrimSpace(op.Reason)
		if reason == "" {
			reason = "同主题知识条目整合去重"
		}
		changes = append(changes, selfSleepChange{
			Kind:        "merge_knowledge",
			RealmID:     realmID,
			KeepID:      keep.ID,
			KeepTitle:   trimRunes(keep.Title, 64),
			AbsorbedIDs: absIDs,
			Absorbed:    absTitles,
			Reason:      trimRunes(reason, 120),
		})
		opsApplied++
	}

	return changes, undoItems, memBefore, memAfter, priBefore, priAfter, knowBefore, knowAfter, nil
}

func (r *Repository) saveSleepMemory(ctx context.Context, m Memory) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil || r.store.DB() == nil {
		return errors.New("store unavailable")
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return err
	}
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := sqlUpsertMemoryTx(ctx, tx, m, false); err != nil {
			return err
		}
		if err := syncMemoryFTSTx(ctx, tx, m); err != nil {
			return err
		}
		if isSupersededMemory(m) {
			_ = deleteEmbeddingRowTx(ctx, tx, "memory", m.ID)
		}
		return nil
	})
	if err == nil && !isSupersededMemory(m) {
		r.enqueueEmbedItem("memory", m.ID)
	}
	return err
}

func (r *Repository) saveSleepPrinciple(ctx context.Context, p Principle) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil || r.store.DB() == nil {
		return errors.New("store unavailable")
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return err
	}
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := sqlUpsertPrincipleTx(ctx, tx, p, false); err != nil {
			return err
		}
		if err := syncPrincipleFTSTx(ctx, tx, p); err != nil {
			return err
		}
		if !p.Active {
			_ = deleteEmbeddingRowTx(ctx, tx, "principle", p.ID)
		}
		return nil
	})
	if err == nil && p.Active {
		r.enqueueEmbedItem("principle", p.ID)
	}
	return err
}

func (r *Repository) saveSleepKnowledge(ctx context.Context, k KnowledgeItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.store == nil || r.store.DB() == nil {
		return errors.New("store unavailable")
	}
	if err := r.ensureSQLMigratedLocked(ctx); err != nil {
		return err
	}
	err := r.store.WithTx(ctx, func(tx *sql.Tx) error {
		if err := sqlUpsertKnowledgeTx(ctx, tx, k, false); err != nil {
			return err
		}
		if err := syncKnowledgeFTSTx(ctx, tx, k); err != nil {
			return err
		}
		if k.Status != "active" {
			_ = deleteEmbeddingRowTx(ctx, tx, "knowledge", k.ID)
		}
		return nil
	})
	if err == nil && k.Status == "active" {
		r.enqueueEmbedItem("knowledge", k.ID)
	}
	return err
}

func (r *Repository) undoLastSleep(ctx context.Context, s *selfSession, sleepID string) error {
	sl := &s.attention.SleepState
	if sl.Running || sl.WantNow {
		return errSelfConflict
	}
	if sleepID == "" {
		sleepID = sl.LastUndoID
	}
	if sleepID == "" || sleepID != sl.LastUndoID || len(sl.LastUndo) == 0 {
		return ErrNotFound
	}
	for _, item := range sl.LastUndo {
		switch item.Kind {
		case "memory":
			if item.Memory != nil {
				if err := r.saveSleepMemory(ctx, *item.Memory); err != nil {
					return err
				}
			}
		case "principle":
			if item.Principle != nil {
				if err := r.saveSleepPrinciple(ctx, *item.Principle); err != nil {
					return err
				}
			}
		case "knowledge":
			if item.Knowledge != nil {
				if err := r.saveSleepKnowledge(ctx, *item.Knowledge); err != nil {
					return err
				}
			}
		}
	}
	for i := range sl.History {
		if sl.History[i].ID == sleepID {
			sl.History[i].Undone = true
			break
		}
	}
	sl.LastUndo = nil
	sl.LastUndoID = ""
	sl.Status = "已撤销最近一次睡眠整理，全部记忆已恢复原貌"
	return nil
}

func (h *Handler) runSelfSleep(ctx context.Context, s *selfSession, now time.Time, trigger string) error {
	r := h.repo
	a := &s.attention
	if err := r.selfSources(ctx, s); err != nil {
		return err
	}
	authorizedRealms := make([]string, 0, len(s.Realms))
	for _, rid := range s.Realms {
		if strings.TrimSpace(s.Sources[rid]) != "" {
			authorizedRealms = append(authorizedRealms, rid)
		}
	}
	if len(authorizedRealms) == 0 {
		a.SleepState.WantNow = false
		a.SleepState.Running = false
		if trigger == "auto" {
			a.SleepState.LastDay = now.Local().Format(time.DateOnly)
		}
		if len(s.Realms) == 0 {
			a.SleepState.Status = "未授权任何共享域，本次睡眠整理已跳过"
		} else {
			a.SleepState.Status = "当前思考引擎无权访问已选共享域，本次睡眠整理已跳过"
		}
		return r.saveSelf(ctx, s, false)
	}
	model, ok := r.selfModel(ctx, s)
	if !ok {
		a.SleepState.WantNow = false
		a.SleepState.Running = false
		a.SleepState.Status = "缺少可用思考引擎，本次睡眠整理已跳过"
		return r.saveSelf(ctx, s, false)
	}
	startedAt := now.Unix()
	today := now.Local().Format(time.DateOnly)
	a.SleepState.WantNow = false
	a.SleepState.Running = true
	a.SleepState.Status = "正在睡眠整理与去重记忆..."
	a.Runs = append([]privateRun{{
		ID:         randomID("slprun"),
		Generation: s.Generation,
		Trigger:    "睡眠整理",
		Started:    startedAt,
		Requests:   1,
		State:      "running",
	}}, a.Runs[:min(len(a.Runs), 11)]...)
	if err := r.saveSelf(ctx, s, false); err != nil {
		return err
	}

	turnCtx, stop := h.startSelfTurn(ctx, s, -1)
	defer stop()
	defer h.invalidateOverviewCache()
	turnCtx = withSelfSleepTurn(turnCtx, s)

	var allChanges []selfSleepChange
	var allUndo []selfSleepUndoItem
	var memB, memA, priB, priA, knowB, knowA int
	var lastErr error
	remainingOps := maxSleepChangesPerRun

	for _, rid := range authorizedRealms {
		if remainingOps <= 0 {
			break
		}
		name, ok := s.Sources[rid]
		if !ok || strings.TrimSpace(name) == "" {
			continue
		}
		ch, undo, mb, ma, pb, pa, kb, ka, err := r.runSelfSleepRealm(turnCtx, model, rid, name, now, remainingOps)
		memB += mb
		memA += ma
		priB += pb
		priA += pa
		knowB += kb
		knowA += ka
		allChanges = append(allChanges, ch...)
		allUndo = append(allUndo, undo...)
		remainingOps -= len(ch)
		if err != nil {
			lastErr = err
			if errors.Is(turnCtx.Err(), context.Canceled) {
				break
			}
		}
	}

	// REM dreaming phase: after NREM consolidation, weave one quiet metaphorical dream
	// (with optional surreal painting) without ever mutating formal Noosphere memory.
	var nightDream *selfDream
	if !a.SleepState.DreamDisabled && turnCtx.Err() == nil {
		if drm, dErr := h.runSelfDream(turnCtx, s, model, now); dErr == nil && drm != nil {
			nightDream = drm
		}
	}

	// Reload latest chamber revision before persisting sleep result (user may have paused).
	createdNativeSID := strings.TrimSpace(a.NativeSession)
	fresh, loadErr := r.loadSelf(ctx)
	if loadErr == nil && fresh.Generation == s.Generation {
		*s = fresh
		a = &s.attention
		if createdNativeSID != "" && strings.TrimSpace(a.NativeSession) == "" {
			a.NativeSession = createdNativeSID
		}
	}
	doneAt := r.now().Unix()
	a.SleepState.Running = false
	a.SleepState.WantNow = false
	a.SleepState.LastAt = doneAt
	if trigger == "auto" {
		a.SleepState.LastDay = today
	}
	if nightDream != nil {
		r.appendDream(a, *nightDream)
	}

	if lastErr != nil && len(allChanges) == 0 {
		a.SleepState.Status = "睡眠整理未完成：" + trimRunes(lastErr.Error(), 64)
		a.finishRun("failed", doneAt, a.SleepState.Status, "", "")
		return r.saveSelf(ctx, s, false)
	}

	memReduced := memB - memA
	priReduced := priB - priA
	knowReduced := knowB - knowA
	summary := "记忆已很精炼，本轮无需合并"
	if len(allChanges) > 0 {
		parts := []string{}
		if memReduced > 0 {
			parts = append(parts, fmt.Sprintf("精简记忆 %d 条（%d→%d）", memReduced, memB, memA))
		}
		if priReduced > 0 {
			parts = append(parts, fmt.Sprintf("合并原则 %d 条（%d→%d）", priReduced, priB, priA))
		}
		if knowReduced > 0 {
			parts = append(parts, fmt.Sprintf("整合知识 %d 条（%d→%d）", knowReduced, knowB, knowA))
		}
		if len(parts) == 0 {
			parts = append(parts, fmt.Sprintf("完成 %d 项记忆整合", len(allChanges)))
		}
		summary = strings.Join(parts, "，")
	}
	runID := randomID("slp")
	run := selfSleepRun{
		ID:               runID,
		Day:              today,
		Trigger:          trigger,
		StartedAt:        startedAt,
		FinishedAt:       doneAt,
		Summary:          summary,
		MemoriesBefore:   memB,
		MemoriesAfter:    memA,
		PrinciplesBefore: priB,
		PrinciplesAfter:  priA,
		KnowledgeBefore:  knowB,
		KnowledgeAfter:   knowA,
		Changes:          allChanges,
	}
	a.SleepState.History = append([]selfSleepRun{run}, a.SleepState.History...)
	if len(a.SleepState.History) > maxSleepHistory {
		a.SleepState.History = a.SleepState.History[:maxSleepHistory]
	}
	if len(allUndo) > 0 {
		a.SleepState.LastUndoID = runID
		a.SleepState.LastUndo = allUndo
	} else {
		a.SleepState.LastUndoID = ""
		a.SleepState.LastUndo = nil
	}
	a.SleepState.Status = summary
	a.finishRun("completed", doneAt, "睡眠整理："+summary, "", "")
	return r.saveSelf(ctx, s, false)
}
