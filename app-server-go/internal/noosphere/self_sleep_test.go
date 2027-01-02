package noosphere

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestSelfSleepConsolidatesAndUndoesCleanly(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	h := NewHandler(Options{Store: st, DataDir: t.TempDir()})
	nightNow := time.Date(2026, 12, 24, 2, 15, 0, 0, time.Local)
	h.repo.now = func() time.Time { return nightNow }

	// Seed overlapping memories, a pinned memory, an old routine preflight receipt,
	// overlapping principles (including a redline!), and overlapping knowledge items.
	oldProg, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work", Kind: "milestone",
		Title: "可信空间12.21渗透复测：剩1高危", Content: "20项修19项，剩1高危(3.7)，主空间暂不放行。",
	})
	if err != nil {
		t.Fatal(err)
	}
	newProg, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work", Kind: "milestone", Pinned: true,
		Title: "可信空间12.23安全闭环里程碑", Content: "全部高危已清零并闭环，进入双节点路由验收。",
	})
	if err != nil {
		t.Fatal(err)
	}
	pinnedSolo, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work", Kind: "decision", Pinned: true,
		Title: "关键置顶红线不可被单独废弃", Content: "必须保留。",
	})
	if err != nil {
		t.Fatal(err)
	}
	oldReceipt, err := h.repo.Capture(ctx, CaptureRequest{
		RealmID: "realm_work", Kind: "decision",
		Title: "预审结论（同 意）：IT基础设施权限申请-2026-12-01", Content: "常规审批通过。",
		SourceRef: "preflight:old1",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Backdate routine receipt to 20 days ago so deterministic compaction picks it up.
	oldReceipt.CreatedAt = nightNow.AddDate(0, 0, -20).UTC().Format(time.RFC3339)
	if err := h.repo.saveSleepMemory(ctx, oldReceipt); err != nil {
		t.Fatal(err)
	}

	priOld, err := h.repo.UpsertPrinciple(ctx, Principle{
		RealmID: "realm_work", Category: "redline", Active: true,
		Title: "OA 审批范围分流与随行放行原则", Statement: "非本组单据可随行放行，本组单据独立核验。",
	})
	if err != nil {
		t.Fatal(err)
	}
	priNew, err := h.repo.UpsertPrinciple(ctx, Principle{
		RealmID: "realm_work", Category: "heuristic", Active: true,
		Title: "OA 非本组流程随行放行细化", Statement: "单名兄弟小组长同意即随行放行。",
	})
	if err != nil {
		t.Fatal(err)
	}

	knowOld, err := h.repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID: "realm_work", Kind: "guide", Status: "active",
		Title: "公服权限语义初版", L0Summary: "旧口径说明", Body: "旧内容",
	})
	if err != nil {
		t.Fatal(err)
	}
	knowNew, err := h.repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID: "realm_work", Kind: "guide", Status: "active",
		Title: "公服权限语义终版", L0Summary: "补全未开启场景终版口径", Body: "新内容",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Setup native agent runner for sleep pure-thinking turn.
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id": "ssh-agy-1", "kind": "antigravity-ssh", "name": "Antigravity · WSL",
		"status": "ready", "capabilities": map[string]any{}, "control_state": "owned",
		"updated_at": nightNow.UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	var gotApprovalMode string
	var gotPrompt string
	h.SetSelfNativeAgent(func(_ context.Context, req SelfNativeTurnRequest) (SelfNativeTurnResult, error) {
		calls.Add(1)
		gotApprovalMode = req.ApprovalMode
		gotPrompt = req.Prompt
		plan := map[string]any{
			"merge_memories": []map[string]any{{
				"keep_id":    newProg.ID,
				"absorb_ids": []string{oldProg.ID},
				"title":      "可信空间安全渗透闭环与路由验收（12.21→12.23整合）",
				"content":    "12.21 剩1高危(3.7)已于12.23清零闭环，进入双节点路由验收。",
				"reason":     "同一项目安全进度新旧合并",
			}},
			// Attempt to supersede a pinned solo memory — guard MUST block this!
			"supersede_memories": []map[string]any{{
				"id":     pinnedSolo.ID,
				"reason": "不应废弃置顶记忆",
			}},
			// Merge a redline into a heuristic keeper — guard MUST preserve redline category!
			"merge_principles": []map[string]any{{
				"keep_id":    priNew.ID,
				"absorb_ids": []string{priOld.ID},
				"title":      "OA 审批范围分流与随行放行统一准则",
				"statement":  "非本组单据单名兄弟小组长同意即随行放行；本组单据独立核验。",
				"reason":     "整合两条重叠 OA 随行放行原则",
			}},
			"merge_knowledge": []map[string]any{{
				"keep_id":     knowNew.ID,
				"absorb_ids":  []string{knowOld.ID},
				"title":       "公服权限语义终版（含三态与未开启场景）",
				"l0_summary":  "统一三态展示与未开启场景鉴权语义",
				"l1_overview": "覆盖旧初版并补全未开启场景",
				"reason":      "新旧版本知识条目统一",
			}},
		}
		b, _ := json.Marshal(plan)
		return SelfNativeTurnResult{SessionID: "slp-sess-1", Content: string(b)}, nil
	}, nil)

	// Initialize chamber, bind self-hosted native agent, authorize realm_work, and enable autonomous thinking
	gov := store.DefaultProjectGovernanceConfig()
	gov.SelfHostedModels = []string{"gemini-4-neon-xhigh"}
	if _, err := st.SaveProjectGovernance(ctx, gov); err != nil {
		t.Fatal(err)
	}
	rev0 := 0
	if err := h.updateSelf(ctx, selfAction{Action: "initialize", Revision: &rev0, Realms: []string{}}); err != nil {
		t.Fatal(err)
	}
	s, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev1 := s.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action: "set_agent", Revision: &rev1,
		AgentID: "ssh-agy-1", AgentModel: "gemini-4-neon-xhigh", ApprovalMode: "auto",
	}); err != nil {
		t.Fatal(err)
	}
	s, err = h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rev2 := s.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "refresh", Revision: &rev2, Realms: []string{"realm_work"}}); err != nil {
		t.Fatal(err)
	}
	s, err = h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.attention.Enabled = true
	s.attention.Limit = 24
	s.attention.Day = nightNow.Format(time.DateOnly)
	s.attention.SleepState.DreamDisabled = true
	if err := h.repo.saveSelf(ctx, &s, false); err != nil {
		t.Fatal(err)
	}

	// 1. Auto nighttime tick at 02:15 triggers sleep once without consuming daytime turns
	if err := h.tickSelf(ctx, nightNow); err != nil {
		t.Fatalf("tickSelf sleep: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 sleep LLM call, got %d", calls.Load())
	}
	if gotApprovalMode != "read_only" || !strings.Contains(gotPrompt, "严禁调用任何终端") {
		t.Fatalf("expected pure-thinking read_only sleep turn, got mode=%q", gotApprovalMode)
	}

	// 2. Second tick at 03:30 same night MUST NOT re-trigger auto sleep
	if err := h.tickSelf(ctx, nightNow.Add(75*time.Minute)); err != nil {
		t.Fatalf("second tickSelf: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected auto sleep once per night, got %d calls", calls.Load())
	}

	// 3. Verify database state after sleep
	afterSelf, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterSelf.attention.Used != 0 {
		t.Fatalf("sleep must not consume daytime Used turns, got %d", afterSelf.attention.Used)
	}
	sl := afterSelf.attention.SleepState
	if len(sl.History) != 1 || sl.LastUndoID == "" {
		t.Fatalf("expected 1 sleep history entry with undo snapshot, got %+v", sl)
	}
	mems, _ := h.repo.ListMemories(ctx, "realm_work", 50)
	byID := map[string]Memory{}
	for _, m := range mems {
		byID[m.ID] = m
	}
	if byID[oldProg.ID].Status != "superseded" || byID[oldProg.ID].SupersededByID != newProg.ID {
		t.Fatalf("expected oldProg superseded by newProg, got %+v", byID[oldProg.ID])
	}
	if !byID[newProg.ID].Pinned || !strings.Contains(byID[newProg.ID].Title, "12.21→12.23") {
		t.Fatalf("expected newProg updated & pinned, got %+v", byID[newProg.ID])
	}
	if byID[pinnedSolo.ID].Status != "active" {
		t.Fatalf("guard failed: pinned solo memory was superseded: %+v", byID[pinnedSolo.ID])
	}
	if byID[oldReceipt.ID].Status != "superseded" {
		t.Fatalf("expected >14d routine receipt deterministically superseded, got %+v", byID[oldReceipt.ID])
	}

	pris, _ := h.repo.ListPrinciples(ctx, "realm_work", false)
	pByID := map[string]Principle{}
	for _, p := range pris {
		pByID[p.ID] = p
	}
	if pByID[priOld.ID].Active {
		t.Fatalf("expected absorbed principle deactivated")
	}
	if !pByID[priNew.ID].Active || pByID[priNew.ID].Category != "redline" {
		t.Fatalf("expected merged principle to preserve redline category, got %+v", pByID[priNew.ID])
	}

	knows, _ := h.repo.ListKnowledge(ctx, KnowledgeFilter{RealmID: "realm_work", Limit: 50})
	kByID := map[string]KnowledgeItem{}
	for _, k := range knows {
		kByID[k.ID] = k
	}
	if kByID[knowOld.ID].Status != "superseded" || kByID[knowOld.ID].SupersededByID != knowNew.ID {
		t.Fatalf("expected old knowledge superseded by new, got %+v", kByID[knowOld.ID])
	}

	// 4. One-click undo MUST restore 100% of original state verbatim
	revAfter := afterSelf.Revision
	if err := h.updateSelf(ctx, selfAction{
		Action: "sleep_undo", Revision: &revAfter, SleepID: sl.LastUndoID,
	}); err != nil {
		t.Fatalf("sleep_undo failed: %v", err)
	}
	mems2, _ := h.repo.ListMemories(ctx, "realm_work", 50)
	byID2 := map[string]Memory{}
	for _, m := range mems2 {
		byID2[m.ID] = m
	}
	if byID2[oldProg.ID].Status != "active" || byID2[oldProg.ID].SupersededByID != "" {
		t.Fatalf("undo did not restore oldProg: %+v", byID2[oldProg.ID])
	}
	if byID2[newProg.ID].Title != newProg.Title {
		t.Fatalf("undo did not restore newProg title: got %q want %q", byID2[newProg.ID].Title, newProg.Title)
	}
	if byID2[oldReceipt.ID].Status != "active" {
		t.Fatalf("undo did not restore oldReceipt: %+v", byID2[oldReceipt.ID])
	}
	pris2, _ := h.repo.ListPrinciples(ctx, "realm_work", false)
	pByID2 := map[string]Principle{}
	for _, p := range pris2 {
		pByID2[p.ID] = p
	}
	if !pByID2[priOld.ID].Active || pByID2[priNew.ID].Category != "heuristic" {
		t.Fatalf("undo did not restore principles: old=%+v new=%+v", pByID2[priOld.ID], pByID2[priNew.ID])
	}

	// 5. Manual sleep_now runs during daytime (14:00) even when Enabled==false & Stale==true,
	// via automatic triggerSelfNow() after selfMu unlock.
	daytime := time.Date(2026, 12, 24, 14, 0, 0, 0, time.Local)
	h.repo.now = func() time.Time { return daytime }
	curSelf, err := h.repo.loadSelf(ctx)
	if err != nil {
		t.Fatal(err)
	}
	curSelf.attention.Enabled = false
	if err := h.repo.saveSelf(ctx, &curSelf, false); err != nil {
		t.Fatal(err)
	}
	curRev := curSelf.Revision
	if err := h.updateSelf(ctx, selfAction{Action: "sleep_now", Revision: &curRev}); err != nil {
		t.Fatalf("daytime sleep_now failed: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s2, err := h.repo.loadSelf(ctx)
		if err == nil && !s2.attention.SleepState.Running && !s2.attention.SleepState.WantNow && calls.Load() == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected manual daytime sleep_now to trigger LLM call (calls=2), got %d", calls.Load())
	}
}
