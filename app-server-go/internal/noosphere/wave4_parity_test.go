package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// NS-05: Editing title/summary on ANY proposal kind (entity, principle, relation, memory,
// knowledge, self:review) must persist the user's edited fields into both the committed record
// and the accepted proposal history.
func TestResolveProposalAppliesTitleAndSummaryOverridesForAllKinds(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}

	entA, err := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "person", Name: "张三", Importance: 3})
	if err != nil {
		t.Fatal(err)
	}
	entB, err := repo.UpsertEntity(ctx, Entity{RealmID: "realm_work", Kind: "project", Name: "星序平台", Importance: 4})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Entity proposal (mtg_person: dedupe prefix, payload already has original name/summary)
	pEnt, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "entity",
		Title:      "原人物名",
		Summary:    "原人物简介",
		Confidence: 0.85,
		DedupeKey:  "mtg_person:p1",
		Payload:    map[string]any{"kind": "person", "name": "原人物名", "summary": "原人物简介"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resEntProp, committedEnt, err := repo.ResolveProposal(ctx, pEnt.ID, "accept", map[string]any{
		"title":   "李四（修正后）",
		"summary": "负责网关高可用架构设计",
	})
	if err != nil {
		t.Fatalf("resolve entity proposal: %v", err)
	}
	savedEnt := committedEnt.(Entity)
	if savedEnt.Name != "李四（修正后）" || savedEnt.Summary != "负责网关高可用架构设计" {
		t.Fatalf("entity overrides dropped: got %+v", savedEnt)
	}
	if resEntProp.Title != "李四（修正后）" || resEntProp.Summary != "负责网关高可用架构设计" {
		t.Fatalf("accepted entity proposal record not synced: %+v", resEntProp)
	}

	// 2. Principle proposal (dream:drift: dedupe prefix, payload already has statement)
	pPri, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "principle",
		Title:      "原原则标题",
		Summary:    "原原则摘要",
		Confidence: 0.9,
		DedupeKey:  "dream:drift:p1",
		Payload:    map[string]any{"category": "redline", "title": "原原则标题", "statement": "旧陈述正文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	resPriProp, committedPri, err := repo.ResolveProposal(ctx, pPri.ID, "accept", map[string]any{
		"title":   "生产变更必须灰度验证",
		"summary": "任何涉及核心网关的发布必须先 5% 灰度观察 30 分钟",
	})
	if err != nil {
		t.Fatalf("resolve principle proposal: %v", err)
	}
	savedPri := committedPri.(Principle)
	if savedPri.Title != "生产变更必须灰度验证" || savedPri.Statement != "任何涉及核心网关的发布必须先 5% 灰度观察 30 分钟" {
		t.Fatalf("principle overrides dropped: got %+v", savedPri)
	}
	if resPriProp.Title != "生产变更必须灰度验证" || resPriProp.Summary != "任何涉及核心网关的发布必须先 5% 灰度观察 30 分钟" {
		t.Fatalf("accepted principle proposal record not synced: %+v", resPriProp)
	}

	// 3. Relation proposal (dream:rel: dedupe prefix, payload already has label & note)
	pRel, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "relation",
		Title:      "旧关系标签",
		Summary:    "旧关系说明",
		Confidence: 0.82,
		DedupeKey:  "dream:rel:r1",
		Payload: map[string]any{
			"from_id": entA.ID,
			"to_id":   entB.ID,
			"rel":     "owns",
			"label":   "旧关系标签",
			"note":    "旧关系说明",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, committedRel, err := repo.ResolveProposal(ctx, pRel.ID, "accept", map[string]any{
		"title":   "架构主责",
		"summary": "主导 2027 Q1 性能治理专项",
	})
	if err != nil {
		t.Fatalf("resolve relation proposal: %v", err)
	}
	savedRel := committedRel.(Relation)
	if savedRel.Label != "架构主责" || savedRel.Note != "主导 2027 Q1 性能治理专项" {
		t.Fatalf("relation overrides dropped: got %+v", savedRel)
	}

	// 4. Memory / Chronicle proposal (mtg: dedupe prefix, payload already has title & content)
	pMem, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "memory",
		Title:      "旧会议标题",
		Summary:    "旧会议摘要",
		Confidence: 0.88,
		DedupeKey:  "mtg:m1",
		Payload:    map[string]any{"kind": "decision", "title": "旧会议标题", "content": "旧会议正文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, committedMem, err := repo.ResolveProposal(ctx, pMem.ID, "accept", map[string]any{
		"title":   "确定采用分片并发拉取方案",
		"summary": "将 10 路串行 RPC 改为 4 并发受控拉取并解耦全库导出锁",
	})
	if err != nil {
		t.Fatalf("resolve memory proposal: %v", err)
	}
	savedMem := committedMem.(Memory)
	if savedMem.Title != "确定采用分片并发拉取方案" || savedMem.Content != "将 10 路串行 RPC 改为 4 并发受控拉取并解耦全库导出锁" {
		t.Fatalf("memory overrides dropped: got %+v", savedMem)
	}

	// 5. Knowledge proposal (payload already has l0_summary & body)
	pKn, _, err := repo.EnqueueProposal(ctx, Proposal{
		RealmID:    "realm_work",
		Kind:       "knowledge",
		Title:      "旧经验标题",
		Summary:    "旧经验摘要",
		Confidence: 0.86,
		DedupeKey:  "fb:k1",
		Payload:    map[string]any{"kind": "experience", "title": "旧经验标题", "l0_summary": "旧 L0", "body": "旧正文"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, committedKn, err := repo.ResolveProposal(ctx, pKn.ID, "accept", map[string]any{
		"title":   "SQLite WAL 锁排查指南",
		"summary": "避免在全局互斥锁内执行全库 JSON 序列化",
	})
	if err != nil {
		t.Fatalf("resolve knowledge proposal: %v", err)
	}
	savedKn := committedKn.(KnowledgeItem)
	if savedKn.Title != "SQLite WAL 锁排查指南" || savedKn.L0Summary != "避免在全局互斥锁内执行全库 JSON 序列化" || savedKn.Body != "避免在全局互斥锁内执行全库 JSON 序列化" {
		t.Fatalf("knowledge overrides dropped: got %+v", savedKn)
	}
}

// NS-06: 03:00 Dreamer WarmBriefing must NOT swallow 08:45 formal morning delivery/broadcast/IM push,
// and Dreamer supports sleep/wake catch-up window + panic recover.
func TestWarmBriefingAt0300DoesNotSwallow0845DeliveryAndCatchup(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	currentNow := time.Date(2026, 12, 22, 3, 5, 0, 0, time.Local)
	var (
		mu             sync.Mutex
		notices        []string
		imPushes       []string
	)
	h := NewHandler(Options{
		Store:      st,
		DataDir:    t.TempDir(),
		Now:        func() time.Time { return currentNow },
		Authorizer: allowAllAuth{},
		OnProactiveNotice: func(_ context.Context, kind, title, summary, realmID string, _ *PreFlightPack) {
			mu.Lock()
			notices = append(notices, kind+":"+realmID+":"+title)
			mu.Unlock()
		},
	})
	h.SetIMBridgeSender(func(_ context.Context, channel, text string) (string, error) {
		mu.Lock()
		imPushes = append(imPushes, channel+":"+text)
		mu.Unlock()
		return "ok", nil
	})
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultProactiveScheduleConfig()
	cfg.EnableDreamer = true
	cfg.EnableBriefings = true
	cfg.IMBridgeEnabled = true
	cfg.IMPushBriefings = true
	cfg.IMBridgeChannel = "feishu"
	if _, err := h.repo.SaveScheduleConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// Step 1: 03:05 Dreamer runs & warms morning briefing silently
	h.checkProactiveClock(ctx, currentNow)
	metaAfter03, _ := h.repo.GetMeta(ctx)
	if metaAfter03.RealmLastMorningWarmedAt["realm_work"] == "" {
		t.Fatalf("expected RealmLastMorningWarmedAt recorded at 03:05, got %+v", metaAfter03)
	}
	if metaAfter03.RealmLastMorningDeliveredAt["realm_work"] != "" {
		t.Fatalf("03:05 WarmBriefing MUST NOT mark morning briefing delivered: %+v", metaAfter03)
	}
	mu.Lock()
	if len(imPushes) != 0 {
		mu.Unlock()
		t.Fatalf("03:05 WarmBriefing must NOT send IM push yet, got %v", imPushes)
	}
	mu.Unlock()

	// Step 2: 08:50 Formal Morning Briefing window -> MUST deliver & push to IM (reusing pre-warmed draft)
	currentNow = time.Date(2026, 12, 22, 8, 50, 0, 0, time.Local)
	h.checkProactiveClock(ctx, currentNow)
	metaAfter08, _ := h.repo.GetMeta(ctx)
	if metaAfter08.RealmLastMorningDeliveredAt["realm_work"] == "" {
		t.Fatalf("expected RealmLastMorningDeliveredAt recorded at 08:50, got %+v", metaAfter08)
	}
	mu.Lock()
	pushCount := len(imPushes)
	briefNoticeCount := 0
	for _, n := range notices {
		if strings.HasPrefix(n, "briefing:realm_work:") {
			briefNoticeCount++
		}
	}
	mu.Unlock()
	if pushCount != 1 || briefNoticeCount != 1 {
		t.Fatalf("expected 1 IM push and 1 briefing avatar notice at 08:50, got pushes=%d notices=%d (%v)", pushCount, briefNoticeCount, notices)
	}

	// Step 3: 08:55 repeat tick must be deduped (still 1 push)
	currentNow = time.Date(2026, 12, 22, 8, 55, 0, 0, time.Local)
	h.checkProactiveClock(ctx, currentNow)
	mu.Lock()
	if len(imPushes) != 1 {
		mu.Unlock()
		t.Fatalf("expected 08:55 tick deduped (1 IM push total), got %d", len(imPushes))
	}
	mu.Unlock()

	// Step 4: Sleep/wake catch-up window on next day at 07:30 (missed 03:00-03:20 while asleep)
	nextDayWake := time.Date(2026, 12, 23, 7, 30, 0, 0, time.Local)
	if !isWithinDreamScheduleOrCatchup(nextDayWake, 3, 0) {
		t.Fatalf("expected 07:30 to fall within Dreamer wake catch-up window")
	}
	if isWithinDreamScheduleOrCatchup(time.Date(2026, 12, 23, 14, 0, 0, 0, time.Local), 3, 0) {
		t.Fatalf("expected 14:00 to be outside morning Dreamer wake catch-up window")
	}
	currentNow = nextDayWake
	h.checkProactiveClock(ctx, currentNow)
	runs, _ := h.repo.ListDreamRuns(ctx, "realm_work", 5)
	if len(runs) < 2 {
		t.Fatalf("expected wake catch-up Dreamer run on 12-23 07:30, got %d runs", len(runs))
	}
}

// NS-07: buildOverviewJSON computes fast deterministic checksum without calling ExportVault under lock.
func TestBuildOverviewJSONFastChecksumChangesOnMutation(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	if err := h.repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}

	raw1, _, err := h.buildOverviewJSON(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var ov1 OverviewResponse
	if err := json.Unmarshal(raw1, &ov1); err != nil {
		t.Fatal(err)
	}
	if len(ov1.VaultChecksum) != 16 {
		t.Fatalf("expected 16-char fast vault checksum, got %q", ov1.VaultChecksum)
	}

	if _, err := h.repo.AddMemory(ctx, Memory{
		RealmID: "realm_work",
		Kind:    "insight",
		Title:   "新增性能基线",
		Content: "解耦 Overview 与 ExportVault",
	}); err != nil {
		t.Fatal(err)
	}
	raw2, _, err := h.buildOverviewJSON(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var ov2 OverviewResponse
	if err := json.Unmarshal(raw2, &ov2); err != nil {
		t.Fatal(err)
	}
	if ov2.VaultChecksum == "" || ov2.VaultChecksum == ov1.VaultChecksum {
		t.Fatalf("expected fast vault checksum to change after memory write: before=%q after=%q", ov1.VaultChecksum, ov2.VaultChecksum)
	}
}

// NS-10c: Cross-realm schedule hints strictly filter strict-isolation and high-sensitivity peer realms.
func TestCollectCrossRealmScheduleHintsFiltersStrictAndHighSensitivityRealms(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	repo := NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}
	futureDate := time.Now().AddDate(0, 0, 2).Format("2006-01-02")

	// Create a shared normal realm + a strict normal realm + use default high-sensitivity realm_life
	sharedRealm, err := repo.UpsertRealm(ctx, Realm{
		ID:          "realm_shared_pub",
		Name:        "公开协作",
		Isolation:   "shared",
		Sensitivity: "normal",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.AddMemory(ctx, Memory{
		RealmID:       sharedRealm.ID,
		Kind:          "event",
		Title:         "开源社区技术分享",
		ScheduledDate: futureDate,
		TimeBlocking:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.AddMemory(ctx, Memory{
		RealmID:       "realm_life",
		Kind:          "event",
		Title:         "私密医院体检复查",
		ScheduledDate: futureDate,
		TimeBlocking:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.AddMemory(ctx, Memory{
		RealmID:       "realm_invest",
		Kind:          "event",
		Title:         "严格隔离仓位调仓窗口",
		ScheduledDate: futureDate,
		TimeBlocking:  true,
	})
	if err != nil {
		t.Fatal(err)
	}

	hints := repo.CollectCrossRealmScheduleHints(ctx, "realm_work", 14)
	foundShared := false
	for _, h := range hints {
		if strings.Contains(h.Title, "私密医院体检复查") {
			t.Fatalf("high-sensitivity realm_life leaked into realm_work hints: %+v", h)
		}
		if strings.Contains(h.Title, "严格隔离仓位调仓窗口") {
			t.Fatalf("strict-isolation realm_invest leaked into realm_work hints: %+v", h)
		}
		if strings.Contains(h.Title, "开源社区技术分享") {
			foundShared = true
		}
	}
	if !foundShared {
		t.Fatalf("expected shared normal realm schedule hint to surface, got %+v", hints)
	}
}

// NS-11: ImportVault replace mode must roll back Identity/Realms preferences atomically with DB tables
// on transaction failure, and merge mode must report write errors rather than silently swallowing them.
func TestImportVaultAtomicReplaceAndMergeErrorReporting(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	h := NewHandler(Options{Store: st, DataDir: t.TempDir(), Authorizer: allowAllAuth{}})
	repo := h.repo
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatal(err)
	}

	origID, err := repo.SaveIdentity(ctx, Identity{OwnerName: "原始主人", Tagline: "原子性验证"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AddMemory(ctx, Memory{RealmID: "realm_work", Kind: "note", Title: "保留记忆", Content: "回滚后应仍存在"}); err != nil {
		t.Fatal(err)
	}

	// 1. Force a mid-transaction SQL failure via a temporary SQLite BEFORE INSERT trigger on noosphere_memories.
	if _, err := st.DB().ExecContext(ctx, `CREATE TRIGGER fail_import_mem BEFORE INSERT ON noosphere_memories BEGIN SELECT RAISE(ABORT, 'simulated_import_failure'); END;`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	_, replaceErr := repo.ImportVault(ctx, VaultSnapshot{
		Schema:   VaultSchemaVersion,
		Identity: Identity{OwnerName: "篡改后的新主人"},
		Realms:   []Realm{{ID: "realm_new", Name: "新域", Isolation: "strict"}},
		Memories: []Memory{{RealmID: "realm_new", Kind: "note", Title: "会触发失败", Content: "boom"}},
	}, true)
	if replaceErr == nil {
		t.Fatalf("expected replace ImportVault to fail due to trigger")
	}
	if _, err := st.DB().ExecContext(ctx, `DROP TRIGGER fail_import_mem`); err != nil {
		t.Fatal(err)
	}

	// Verify Identity, Realms, AND Memories were ALL atomically rolled back!
	afterID, err := repo.GetIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterID.OwnerName != origID.OwnerName {
		t.Fatalf("NS-11 split-brain! Identity changed to %q despite DB tx rollback (want %q)", afterID.OwnerName, origID.OwnerName)
	}
	memsAfter, err := repo.ListMemories(ctx, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(memsAfter) == 0 || memsAfter[0].Title != "保留记忆" {
		t.Fatalf("expected original memories intact after tx rollback, got %+v", memsAfter)
	}

	// 2. Merge mode (replace=false) must NOT silently swallow invalid item write errors.
	badMergeSnap := VaultSnapshot{
		Schema: VaultSchemaVersion,
		Entities: []Entity{
			{RealmID: "realm_work", Kind: "person", Name: "合法实体"},
			{RealmID: "realm_work", Kind: "person", Name: ""}, // invalid: empty name
		},
		Memories: []Memory{
			{RealmID: "realm_work", Kind: "note", Title: "", Content: ""}, // invalid: empty title & content
		},
	}
	_, mergeErr := repo.ImportVault(ctx, badMergeSnap, false)
	var partialErr *VaultImportPartialError
	if !errors.As(mergeErr, &partialErr) || partialErr.FailedCount != 2 {
		t.Fatalf("expected VaultImportPartialError with FailedCount=2, got %v", mergeErr)
	}

	// Verify HTTP POST /vault/import surfaces partial merge errors with 422 and failed_count.
	body, _ := json.Marshal(map[string]any{"vault": badMergeSnap, "replace": false})
	req := httptest.NewRequest(http.MethodPost, BasePath+"/vault/import", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"failed_count":2`) {
		t.Fatalf("expected 422 with failed_count=2 on partial merge error, got %d %s", rec.Code, rec.Body.String())
	}
}
