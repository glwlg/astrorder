package noosphere

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/aiprovider"
	"astrorder.dev/app-server/internal/store"
)

func openUnifiedMemoryTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "noosphere.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestSQLiteMigrationIdempotentAndPreservesLegacyBackup(t *testing.T) {
	ctx := context.Background()
	st := openUnifiedMemoryTestStore(t)

	// Seed legacy workspace_preferences blobs directly (simulating pre-v13 store).
	legacyEntities := []Entity{
		{ID: "ent_legacy_1", RealmID: "realm_work", Kind: "project", Name: "星序中枢", Summary: "核心项目架构", Importance: 5, Status: "active", CreatedAt: "2026-10-01T00:00:00Z", UpdatedAt: "2026-10-01T00:00:00Z"},
		{ID: "ent_legacy_2", RealmID: "realm_work", Kind: "person", Name: "张工", Summary: "中间件运维负责人", Importance: 4, Status: "active", CreatedAt: "2026-10-01T00:00:00Z", UpdatedAt: "2026-10-01T00:00:00Z"},
	}
	legacyRelations := []Relation{
		{ID: "rel_legacy_1", RealmID: "realm_work", FromID: "ent_legacy_2", ToID: "ent_legacy_1", Rel: "ops_a", Label: "运维 A 岗", Weight: 4, CreatedAt: "2026-10-01T00:00:00Z", UpdatedAt: "2026-10-01T00:00:00Z"},
	}
	legacyMemories := []Memory{
		{ID: "mem_legacy_1", RealmID: "realm_work", Kind: "decision", Title: "暂不拉双专线", Content: "初期业务量小，暂不采购双专线方案", Impact: "high", Status: "active", OccurredAt: "2026-10-02T00:00:00Z", EntityIDs: []string{"ent_legacy_1"}, CreatedAt: "2026-10-02T00:00:00Z", UpdatedAt: "2026-10-02T00:00:00Z"},
	}
	legacyPrinciples := []Principle{
		{ID: "pri_legacy_1", RealmID: "realm_work", Category: "redline", Title: "管理端禁止公网暴露", Statement: "所有生产后台管理端严禁通过 SLB 暴露公网", Confidence: 0.95, EvidenceCount: 2, Active: true, CreatedAt: "2026-10-01T00:00:00Z", UpdatedAt: "2026-10-01T00:00:00Z"},
	}
	if err := st.SetPreference(ctx, PrefEntities, legacyEntities, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, PrefRelations, legacyRelations, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, PrefMemories, legacyMemories, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, PrefPrinciples, legacyPrinciples, true); err != nil {
		t.Fatal(err)
	}

	repo := NewRepository(st, nil)
	ents, err := repo.ListEntities(ctx, "realm_work")
	if err != nil {
		t.Fatalf("ListEntities after migration: %v", err)
	}
	if len(ents) != 2 {
		t.Fatalf("expected 2 migrated entities, got %d", len(ents))
	}
	rels, _ := repo.ListRelations(ctx, "realm_work")
	mems, _ := repo.ListMemories(ctx, "realm_work", 10)
	pris, _ := repo.ListPrinciples(ctx, "realm_work", true)
	if len(rels) != 1 || len(mems) != 1 || len(pris) != 1 {
		t.Fatalf("migration counts mismatch: rels=%d mems=%d pris=%d", len(rels), len(mems), len(pris))
	}

	// Sentinel must be set, and legacy preferences must remain untouched as read-only backup.
	sent, err := st.GetPreference(ctx, PrefSQLMigratedV1)
	if err != nil || !sent.Exists || sent.Value != true {
		t.Fatalf("expected sentinel %s=true, got %+v err=%v", PrefSQLMigratedV1, sent, err)
	}
	backup, err := st.GetPreference(ctx, PrefEntities)
	if err != nil || !backup.Exists {
		t.Fatalf("expected legacy backup preference %s to remain untouched", PrefEntities)
	}

	// FTS5 table must have been populated during migration so CJK BM25 recall finds migrated data immediately.
	recallResp, err := repo.Recall(ctx, RecallRequest{Query: "双专线", RealmID: "realm_work"})
	if err != nil {
		t.Fatalf("Recall on migrated memory failed: %v", err)
	}
	if len(recallResp.Hits) == 0 || recallResp.Hits[0].ID != "mem_legacy_1" {
		t.Fatalf("expected migrated memory mem_legacy_1 to match via FTS5, got %+v", recallResp.Hits)
	}

	// Second repository instance against same DB must be completely idempotent (no duplicates).
	repo2 := NewRepository(st, nil)
	ents2, _ := repo2.ListEntities(ctx, "realm_work")
	if len(ents2) != 2 {
		t.Fatalf("expected idempotent 2 entities on fresh repo, got %d", len(ents2))
	}

	// Verify old 500-principle cap is removed in SQLite storage.
	for i := 0; i < 520; i++ {
		if _, err := repo.UpsertPrinciple(ctx, Principle{
			RealmID:   "realm_work",
			Category:  "heuristic",
			Title:     fmt.Sprintf("规模测试原则-%03d", i),
			Statement: fmt.Sprintf("原则内容-%03d", i),
			Active:    true,
		}); err != nil {
			t.Fatalf("UpsertPrinciple %d failed: %v", i, err)
		}
	}
	allPris, err := repo.ListPrinciples(ctx, "realm_work", true)
	if err != nil {
		t.Fatalf("ListPrinciples: %v", err)
	}
	if len(allPris) != 521 {
		t.Fatalf("expected 521 principles (old cap 500 removed), got %d", len(allPris))
	}

	// Verify Vault v2 export + v1 backward-compatible import.
	if _, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "astrorder",
		TopicKey:   "vault-v2-check",
		Kind:       "guide",
		Title:      "Vault V2 检查指南",
		L0Summary:  "验证导出包含 L2 Knowledge",
		Body:       "详细正文",
	}); err != nil {
		t.Fatalf("UpsertKnowledge: %v", err)
	}
	snap, err := repo.ExportVault(ctx)
	if err != nil {
		t.Fatalf("ExportVault: %v", err)
	}
	if snap.Schema != VaultSchemaVersion {
		t.Fatalf("unexpected vault schema: %q", snap.Schema)
	}
	if len(snap.Knowledge) != 1 {
		t.Fatalf("expected 1 knowledge item in v2 vault export, got %d", len(snap.Knowledge))
	}

	// Import a v1 snapshot (replace=true) into a fresh store and confirm backward compatibility.
	st2 := openUnifiedMemoryTestStore(t)
	repoV1 := NewRepository(st2, nil)
	v1Snap := VaultSnapshot{
		Schema:     "astrorder.noosphere.v1",
		Identity:   Identity{OwnerName: "V1用户"},
		Realms:     snap.Realms,
		Entities:   legacyEntities,
		Relations:  legacyRelations,
		Memories:   legacyMemories,
		Principles: legacyPrinciples,
	}
	imported, err := repoV1.ImportVault(ctx, v1Snap, true)
	if err != nil {
		t.Fatalf("ImportVault v1 failed: %v", err)
	}
	if len(imported.Entities) != 2 || len(imported.Principles) != 1 || imported.Schema != VaultSchemaVersion {
		t.Fatalf("unexpected imported v1 snapshot: entities=%d principles=%d schema=%s", len(imported.Entities), len(imported.Principles), imported.Schema)
	}
}

func TestKnowledgeVaultLifecycleAndCapsuleIsolation(t *testing.T) {
	ctx := context.Background()
	st := openUnifiedMemoryTestStore(t)
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	repo := NewRepository(st, func() time.Time { return now })

	// 1. Create L2 knowledge entry
	k1, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "work",
		ProjectKey: "astrorder",
		TopicKey:   "sqlite-fts5-cjk",
		Kind:       "pattern",
		Title:      "SQLite FTS5 中文分词最佳实践",
		L0Summary:  "写入 search_tokens 拼接 CJK 2/3-gram 让 unicode61 精准命中中文二字词",
		L1Overview: "- 使用 tokenizeHybrid\n- 禁用外部 CGO 分词器",
		Body:       "详细正文：第一版 SQLite FTS5 实践方案。",
		Tags:       []string{"sqlite", "fts5"},
		SourceRef:  "doc:fts5-v1",
	})
	if err != nil {
		t.Fatalf("UpsertKnowledge #1 failed: %v", err)
	}
	if !strings.HasPrefix(k1.ID, "know_") || k1.RealmID != "realm_work" || k1.Status != "active" {
		t.Fatalf("unexpected k1: %+v", k1)
	}

	// 2. Re-upsert with same (realm_id, project_key, topic_key) -> in-place overwrite, refreshed verified_at, zero duplicates
	now = now.Add(2 * time.Hour)
	k1Updated, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "astrorder",
		TopicKey:   "sqlite-fts5-cjk",
		Kind:       "pattern",
		Title:      "SQLite FTS5 中文分词最佳实践（更新）",
		L0Summary:  "写入 search_tokens 拼接 CJK 2/3-gram 并对查询词加双引号防语法错",
		Body:       "详细正文：第二版 SQLite FTS5 实践方案，补充引号转义。",
		Tags:       []string{"unicode61"},
	})
	if err != nil {
		t.Fatalf("UpsertKnowledge in-place overwrite failed: %v", err)
	}
	if k1Updated.ID != k1.ID {
		t.Fatalf("expected in-place update preserving ID %s, got %s", k1.ID, k1Updated.ID)
	}
	if k1Updated.VerifiedAt <= k1.VerifiedAt {
		t.Fatalf("expected verified_at to advance: old=%s new=%s", k1.VerifiedAt, k1Updated.VerifiedAt)
	}
	listed, err := repo.ListKnowledge(ctx, KnowledgeFilter{RealmID: "work", ProjectKey: "astrorder"})
	if err != nil || len(listed) != 1 {
		t.Fatalf("expected 1 knowledge item after topic_key overwrite, got %d err=%v", len(listed), err)
	}

	// 3. Supersede chain: create new entry superseding k1 by topic_key
	now = now.Add(24 * time.Hour)
	k2, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:      "realm_work",
		ProjectKey:   "astrorder",
		TopicKey:     "sqlite-fts5-cjk",
		Kind:         "guide",
		Title:        "SQLite FTS5 + Embedding RRF 升级指南",
		L0Summary:    "结合 FTS5 BM25 与向量余弦 RRF 融合",
		Body:         "新版统一检索架构正文。",
		SupersedesID: "sqlite-fts5-cjk",
	})
	if err != nil {
		t.Fatalf("UpsertKnowledge with supersedes failed: %v", err)
	}
	if k2.ID == k1.ID || k2.SupersedesID != k1.ID {
		t.Fatalf("expected new item superseding %s, got %+v", k1.ID, k2)
	}
	oldCheck, err := repo.GetKnowledge(ctx, k1.ID)
	if err != nil {
		t.Fatalf("GetKnowledge old item: %v", err)
	}
	if oldCheck.Status != "superseded" || oldCheck.SupersededByID != k2.ID {
		t.Fatalf("expected old item marked superseded by %s, got status=%s superseded_by=%s", k2.ID, oldCheck.Status, oldCheck.SupersededByID)
	}

	// 4. Mark k2 stale, verify default Recall excludes both stale and superseded, and include_stale includes them
	if _, err := repo.SetKnowledgeStatus(ctx, k2.ID, "stale", false); err != nil {
		t.Fatalf("SetKnowledgeStatus stale: %v", err)
	}
	recDefault, err := repo.Recall(ctx, RecallRequest{Query: "SQLite FTS5", RealmID: "realm_work", Layer: "l2"})
	if err != nil {
		t.Fatalf("Recall default: %v", err)
	}
	if len(recDefault.Hits) != 0 {
		t.Fatalf("expected default recall to exclude stale & superseded items, got %+v", recDefault.Hits)
	}
	recStale, err := repo.Recall(ctx, RecallRequest{Query: "SQLite FTS5", RealmID: "realm_work", Layer: "l2", IncludeStale: true})
	if err != nil {
		t.Fatalf("Recall include_stale: %v", err)
	}
	if len(recStale.Hits) < 1 {
		t.Fatalf("expected include_stale=true to return stale/superseded items")
	}

	// Restore k2 to active + verify timestamp refresh
	now = now.Add(time.Hour)
	restored, err := repo.SetKnowledgeStatus(ctx, k2.ID, "active", true)
	if err != nil || restored.Status != "active" || restored.VerifiedAt != now.UTC().Format(time.RFC3339) {
		t.Fatalf("expected restored active item with refreshed verified_at, got %+v err=%v", restored, err)
	}

	// 5. CRITICAL: L2 Knowledge must NEVER appear in BuildMindCapsule!
	if _, err := repo.UpsertPrinciple(ctx, Principle{
		RealmID: "realm_work", Category: "redline", Title: "L1原则标题", Statement: "L1核心原则正文", Active: true,
	}); err != nil {
		t.Fatal(err)
	}
	capsule, err := repo.BuildMindCapsule(ctx, CapsuleOptions{RealmID: "realm_work", Query: "SQLite FTS5"})
	if err != nil {
		t.Fatalf("BuildMindCapsule: %v", err)
	}
	if strings.Contains(capsule.Text, "SQLite FTS5") || strings.Contains(capsule.Text, "新版统一检索架构正文") {
		t.Fatalf("L2 Knowledge leaked into Mind Capsule! text=%s", capsule.Text)
	}

	// 6. DeleteKnowledge removes item cleanly
	if err := repo.DeleteKnowledge(ctx, k1.ID); err != nil {
		t.Fatalf("DeleteKnowledge: %v", err)
	}
	if _, err := repo.GetKnowledge(ctx, k1.ID); err == nil {
		t.Fatalf("expected ErrNotFound after DeleteKnowledge")
	}
}

func TestRecallFTS5CJKSpecialCharsProjectBoostAndRealmIsolation(t *testing.T) {
	ctx := context.Background()
	st := openUnifiedMemoryTestStore(t)
	repo := NewRepository(st, nil)

	// Register a real project tagged "公司" (maps to realm_work)
	if _, _, _, err := st.SetProjectTags(ctx, "project:local\x00astrorder", "astrorder", "local", "", "/ws/astrorder", []string{"公司"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertProject(ctx, map[string]any{
		"id": "project:local\x00astrorder", "source_id": "local", "project_id": "astrorder",
		"project_name": "astrorder", "workspace": "/ws/astrorder", "session_count": 1, "updated_at": "2026-12-10T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// Seed work project-specific L2, work cross-project L2, and invest realm L2 (same keywords!)
	kProj, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "astrorder",
		TopicKey:   "magpie-group-eb",
		Kind:       "project_rule",
		Title:      "星序接入 Magpie group/eb 向量脱敏规范",
		L0Summary:  "星序使用 Magpie group/eb 做语义向量检索，严格遵守脱敏网关约束",
		Body:       "完整长正文：星序项目配置 group/eb 向量模型与 k8s-oom:v2 排查步骤。",
		Tags:       []string{"magpie", "脱敏"},
	})
	if err != nil {
		t.Fatal(err)
	}
	kCross, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "",
		TopicKey:   "work-cross-project-desensitize",
		Kind:       "guide",
		Title:      "工作域通用脱敏通道指引",
		L0Summary:  "跨项目通用脱敏通道检查清单",
		Body:       "所有公司项目共享的脱敏通道指引。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_invest",
		ProjectKey: "stock",
		TopicKey:   "invest-secret-desensitize",
		Kind:       "experience",
		Title:      "个人投资脱敏通道私密复盘",
		L0Summary:  "严禁泄露到工作域的个人仓位复盘",
		Body:       "投资域私密内容。",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Query with workspace only (no realm_id) -> auto-infers realm_work, boosts astrorder, includes cross-project, NEVER leaks realm_invest!
	resp, err := repo.Recall(ctx, RecallRequest{
		Query:     "脱敏",
		Workspace: "/ws/astrorder",
		Layer:     "l2",
		Detail:    "l0",
		Limit:     10,
	})
	if err != nil {
		t.Fatalf("Recall failed: %v", err)
	}
	if resp.RealmID != "realm_work" {
		t.Fatalf("expected auto-inferred realm_work, got %q", resp.RealmID)
	}
	if len(resp.Hits) != 2 {
		t.Fatalf("expected 2 work hits (project + cross-project, zero invest leak), got %d: %+v", len(resp.Hits), resp.Hits)
	}
	if resp.Hits[0].ID != kProj.ID {
		t.Fatalf("expected project-matching item %s boosted to #1, got %s", kProj.ID, resp.Hits[0].ID)
	}
	if resp.Hits[0].Body != "" {
		t.Fatalf("expected detail=l0 to omit body, got %q", resp.Hits[0].Body)
	}
	foundCross := false
	for _, h := range resp.Hits {
		if h.RealmID == "realm_invest" {
			t.Fatalf("REALM LEAKAGE: invest item returned in work recall: %+v", h)
		}
		if h.ID == kCross.ID {
			foundCross = true
		}
	}
	if !foundCross {
		t.Fatalf("expected cross-project work item %s to be included", kCross.ID)
	}

	// 2. Special FTS5 syntax hazard characters must NEVER error and must match technical tokens!
	hazardResp, err := repo.Recall(ctx, RecallRequest{
		Query:   `"group/eb" AND OR NOT (k8s-oom:v2) * + - : /`,
		RealmID: "realm_work",
		Detail:  "full",
	})
	if err != nil {
		t.Fatalf("Recall with FTS5 hazard chars failed: %v", err)
	}
	if len(hazardResp.Hits) == 0 || hazardResp.Hits[0].ID != kProj.ID {
		t.Fatalf("expected hazard query to match %s cleanly, got %+v", kProj.ID, hazardResp.Hits)
	}
	if !strings.Contains(hazardResp.Hits[0].Body, "完整长正文") {
		t.Fatalf("expected detail=full to include full body, got %q", hazardResp.Hits[0].Body)
	}
}

func TestEmbeddingIndexerRRFAndSensitivityGuard(t *testing.T) {
	ctx := context.Background()
	st := openUnifiedMemoryTestStore(t)

	// Mock OpenAI /embeddings endpoint mapping semantic domains to orthogonal 4D vectors.
	var embedCalls atomic.Int32
	var receivedInputs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			http.NotFound(w, r)
			return
		}
		embedCalls.Add(1)
		var req struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		receivedInputs = append(receivedInputs, req.Input...)
		type item struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		}
		data := make([]item, len(req.Input))
		for i, text := range req.Input {
			vec := []float32{0.1, 0.1, 0.1, 0.9}
			lower := strings.ToLower(text)
			switch {
			case strings.Contains(lower, "oomkilled") || strings.Contains(text, "内存爆了") || strings.Contains(text, "容器重启"):
				vec = []float32{0.98, 0.05, 0.0, 0.0}
			case strings.Contains(lower, "redis") || strings.Contains(text, "缓存穿透"):
				vec = []float32{0.0, 0.98, 0.05, 0.0}
			case strings.Contains(lower, "portfolio") || strings.Contains(text, "止损仓位"):
				vec = []float32{0.0, 0.0, 0.98, 0.05}
			}
			data[i] = item{Index: i, Embedding: vec}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "data": data})
	}))
	defer srv.Close()

	// Configure Magpie gateway with group/eb (company/private safe channel).
	enabled := true
	apiKey := "magpie-test-key"
	cfg, _, err := aiprovider.UpsertProvider(ctx, st, aiprovider.ProviderPatch{
		Name:     "Magpie 内网网关",
		Protocol: "openai",
		Vendor:   aiprovider.VendorMagpie,
		BaseURL:  srv.URL + "/v1",
		APIKey:   &apiKey,
		Models:   []string{"group/eb"},
		Enabled:  &enabled,
	})
	if err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	if _, err := aiprovider.SetEmbeddingDefault(ctx, st, cfg.Providers[0].ID, "group/eb"); err != nil {
		t.Fatalf("SetEmbeddingDefault: %v", err)
	}

	repo := NewRepository(st, nil)
	repo.SetHTTPClient(srv.Client())

	// Seed L2 knowledge whose text shares ZERO lexical overlap with Chinese synonym query "内存爆了容器重启"!
	kOOM, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "opscore",
		TopicKey:   "pod-oomkilled",
		Kind:       "pattern",
		Title:      "OOMKilled cgroup limit triage",
		L0Summary:  "Check pod exit code 137 and tune GOMEMLIMIT",
		Body:       "Inspect dmesg and cgroup v2 memory.events for OOMKilled events.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:    "realm_work",
		ProjectKey: "opscore",
		TopicKey:   "redis-cache-miss",
		Kind:       "pattern",
		Title:      "Redis 缓存穿透防护",
		L0Summary:  "布隆过滤器与空值短 TTL 缓存",
		Body:       "针对热点缺失键使用 singleflight 与空值缓存。",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpsertPrinciple(ctx, Principle{
		RealmID:   "realm_invest",
		Category:  "redline",
		Title:     "单票止损仓位红线",
		Statement: "单票回撤达到 8% 无条件减仓",
		Active:    true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Reindex all items via Magpie group/eb
	reindexRes, err := repo.ReindexEmbeddings(ctx, false, "")
	if err != nil {
		t.Fatalf("ReindexEmbeddings failed: %v", err)
	}
	if reindexRes.Indexed != 3 || reindexRes.Failed != 0 || reindexRes.Model != "group/eb" || reindexRes.Dims != 4 {
		t.Fatalf("unexpected reindex result: %+v", reindexRes)
	}
	if !reindexRes.Status.Configured || reindexRes.Status.IndexedTotal != 3 || reindexRes.Status.ExpectedTotal != 3 {
		t.Fatalf("unexpected index status: %+v", reindexRes.Status)
	}

	// 2. Second non-forced reindex must skip all unchanged items via SHA-256 content_hash!
	callsBefore := embedCalls.Load()
	reindexRes2, err := repo.ReindexEmbeddings(ctx, false, "")
	if err != nil {
		t.Fatalf("ReindexEmbeddings #2 failed: %v", err)
	}
	if reindexRes2.Indexed != 0 || reindexRes2.Skipped != 3 || embedCalls.Load() != callsBefore {
		t.Fatalf("expected unchanged items skipped via content_hash: res=%+v callsDelta=%d", reindexRes2, embedCalls.Load()-callsBefore)
	}

	// 3. Synonym query with ZERO lexical overlap must surface kOOM as #1 via Vector Cosine RRF!
	recResp, err := repo.Recall(ctx, RecallRequest{
		Query:   "内存爆了容器重启",
		RealmID: "realm_work",
		Limit:   5,
	})
	if err != nil {
		t.Fatalf("Recall vector synonym failed: %v", err)
	}
	if recResp.EmbeddingModel != "group/eb" || (recResp.Mode != "hybrid_vector_fts_graph" && recResp.Mode != "vector_graph") {
		t.Fatalf("expected vector recall mode with group/eb, got mode=%q model=%q", recResp.Mode, recResp.EmbeddingModel)
	}
	if len(recResp.Hits) == 0 || recResp.Hits[0].ID != kOOM.ID {
		t.Fatalf("expected zero-lexical-overlap synonym query to surface %s at #1, got %+v", kOOM.ID, recResp.Hits)
	}

	// 4. Test async EmbeddingIndexer on newly written item
	idxCtx, idxCancel := context.WithCancel(ctx)
	repo.StartEmbeddingIndexer(idxCtx)
	kAsync, err := repo.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:   "realm_work",
		TopicKey:  "async-redis-check",
		Title:     "Redis 异步向量入库检查",
		L0Summary: "验证写入后后台队列自动计算向量",
		Body:      "Redis singleflight 细节",
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stIdx := repo.GetEmbeddingIndexStatus(ctx)
		if stIdx.IndexedTotal >= 4 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	idxCancel()
	repo.StopEmbeddingIndexer()
	if stIdx := repo.GetEmbeddingIndexStatus(ctx); stIdx.IndexedTotal < 4 {
		t.Fatalf("expected async indexer to embed %s (total >= 4), got %+v", kAsync.ID, stIdx)
	}

	// 5. Sensitive-realm external unmasked embedding guard:
	// Verify EvaluateEmbeddingChannelSafety blocks unmasked external endpoints on realm_work & realm_life
	// while allowing Magpie / private / SensitiveSafe=true channels.
	workRealm := &Realm{ID: "realm_work", Slug: "work", Name: "工作", Sensitivity: "normal"}
	lifeRealm := &Realm{ID: "realm_life", Slug: "life", Name: "生活", Sensitivity: "high"}
	investRealm := &Realm{ID: "realm_invest", Slug: "invest", Name: "投资", Sensitivity: "normal"}

	extUnmasked := aiprovider.ResolvedModel{
		ProviderName: "Public OpenAI",
		Protocol:     "openai",
		Vendor:       "",
		BaseURL:      "https://api.openai.com/v1",
		APIKey:       "sk-ext",
		Model:        "text-embedding-3-small",
	}
	if s := EvaluateEmbeddingChannelSafety(ctx, st, workRealm, "公司专线架构", extUnmasked); !s.RequiresGuard || s.SafeForSensitive {
		t.Fatalf("expected work realm blocked on unmasked external embedding, got %+v", s)
	}
	if s := EvaluateEmbeddingChannelSafety(ctx, st, lifeRealm, "家庭体检", extUnmasked); !s.RequiresGuard || s.SafeForSensitive {
		t.Fatalf("expected high-sensitivity life realm blocked on unmasked external embedding, got %+v", s)
	}
	if s := EvaluateEmbeddingChannelSafety(ctx, st, investRealm, "复盘记录", extUnmasked); s.RequiresGuard {
		t.Fatalf("expected normal non-work realm not guarded, got %+v", s)
	}
	magpiePublic := aiprovider.ResolvedModel{
		ProviderName: "Magpie 网关",
		Protocol:     "openai",
		Vendor:       aiprovider.VendorMagpie,
		BaseURL:      "https://magpie.corp.example.com/v1",
		APIKey:       "mk",
		Model:        "group/eb",
	}
	if s := EvaluateEmbeddingChannelSafety(ctx, st, workRealm, "公司专线架构", magpiePublic); !s.SafeForSensitive {
		t.Fatalf("expected VendorMagpie to be safe for sensitive work realm, got %+v", s)
	}

	// Switch active embedding provider to an unmasked external URL and verify Recall on realm_work
	// degrades cleanly to fts_graph without calling the external embedding server!
	stExt := openUnifiedMemoryTestStore(t)
	var extHits atomic.Int32
	extTransport := embedTestRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		extHits.Add(1)
		return nil, fmt.Errorf("external unmasked embedding must not be called for sensitive realm")
	})
	extKey := "sk-public-test"
	extCfg, _, err := aiprovider.UpsertProvider(ctx, stExt, aiprovider.ProviderPatch{
		Name:     "External Public OpenAI",
		Protocol: "openai",
		BaseURL:  "https://api.openai.com/v1",
		APIKey:   &extKey,
		Models:   []string{"text-embedding-3-small"},
		Enabled:  &enabled,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := aiprovider.SetEmbeddingDefault(ctx, stExt, extCfg.Providers[0].ID, "text-embedding-3-small"); err != nil {
		t.Fatal(err)
	}
	repoExt := NewRepository(stExt, nil)
	repoExt.SetHTTPClient(&http.Client{Transport: extTransport})
	if _, err := repoExt.UpsertKnowledge(ctx, KnowledgeItem{
		RealmID:   "realm_work",
		TopicKey:  "corp-secret-guide",
		Title:     "公司内网堡垒机规范",
		L0Summary: "严禁外传的公司堡垒机接入规范",
		Body:      "公司机密堡垒机配置。",
	}); err != nil {
		t.Fatal(err)
	}
	extReindex, err := repoExt.ReindexEmbeddings(ctx, true, "realm_work")
	if err != nil {
		t.Fatalf("ReindexEmbeddings on guarded realm should degrade cleanly, got err=%v", err)
	}
	if extReindex.Indexed != 0 || extReindex.Skipped == 0 || extHits.Load() != 0 {
		t.Fatalf("expected external unmasked embedding skipped for realm_work: res=%+v httpCalls=%d", extReindex, extHits.Load())
	}
	extRecall, err := repoExt.Recall(ctx, RecallRequest{Query: "堡垒机规范", RealmID: "realm_work"})
	if err != nil {
		t.Fatalf("Recall degraded fallback failed: %v", err)
	}
	if extRecall.Mode != "fts_graph" || len(extRecall.Hits) == 0 || extHits.Load() != 0 {
		t.Fatalf("expected clean fallback to fts_graph with 0 external calls, got mode=%s hits=%d calls=%d", extRecall.Mode, len(extRecall.Hits), extHits.Load())
	}
}

type embedTestRoundTripFunc func(*http.Request) (*http.Response, error)

func (f embedTestRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNoosphereUnifiedMemoryHTTPRoutes(t *testing.T) {
	st := openUnifiedMemoryTestStore(t)
	h := NewHandler(Options{Store: st, Authorizer: allowAllAuth{}})

	doReq := func(method, path string, body any) (int, map[string]any) {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, BasePath+path, reader)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1. POST /knowledge
	code, created := doReq(http.MethodPost, "/knowledge", map[string]any{
		"realm_id":    "work",
		"project_key": "astrorder",
		"topic_key":   "http-route-test",
		"kind":        "guide",
		"title":       "HTTP 接口联调指南",
		"l0_summary":  "验证全部识海 L2 路由契约",
		"body":        "完整正文内容。",
		"tags":        []string{"http", "api"},
	})
	if code != http.StatusOK || created["ok"] != true {
		t.Fatalf("POST /knowledge failed: code=%d resp=%+v", code, created)
	}
	itemMap := created["item"].(map[string]any)
	knowID := itemMap["id"].(string)

	// 2. GET /knowledge
	code, listResp := doReq(http.MethodGet, "/knowledge?realm_id=work&project_key=astrorder&status=active&q=联调&limit=20", nil)
	if code != http.StatusOK || listResp["total"].(float64) != 1 {
		t.Fatalf("GET /knowledge failed: code=%d resp=%+v", code, listResp)
	}

	// 3. GET /knowledge/{id}
	code, getResp := doReq(http.MethodGet, "/knowledge/"+knowID, nil)
	if code != http.StatusOK || getResp["item"].(map[string]any)["id"] != knowID {
		t.Fatalf("GET /knowledge/{id} failed: code=%d resp=%+v", code, getResp)
	}

	// 4. Partial PUT /knowledge/{id} (title only) must preserve existing realm_id, kind, l0_summary, body, and tags!
	code, partialPutResp := doReq(http.MethodPut, "/knowledge/"+knowID, map[string]any{
		"title": "HTTP 接口联调指南 v2",
	})
	if code != http.StatusOK {
		t.Fatalf("partial PUT /knowledge/{id} failed: code=%d resp=%+v", code, partialPutResp)
	}
	partialItem := partialPutResp["item"].(map[string]any)
	if partialItem["title"] != "HTTP 接口联调指南 v2" ||
		partialItem["realm_id"] != "realm_work" ||
		partialItem["kind"] != "guide" ||
		partialItem["l0_summary"] != "验证全部识海 L2 路由契约" ||
		partialItem["body"] != "完整正文内容。" {
		t.Fatalf("partial PUT clobbered omitted fields: %+v", partialItem)
	}
	if tags, _ := partialItem["tags"].([]any); len(tags) != 2 {
		t.Fatalf("partial PUT without tags should preserve existing tags, got %+v", partialItem["tags"])
	}

	// 4b. PUT /knowledge/{id} with explicit tags replaces old tags (allows removing tags in UI)
	code, putResp := doReq(http.MethodPut, "/knowledge/"+knowID, map[string]any{
		"realm_id":    "work",
		"project_key": "astrorder",
		"title":       "HTTP 接口联调指南 v2",
		"l0_summary":  "更新后的 L0 摘要",
		"body":        "更新后的完整正文。",
		"tags":        []string{"api-v2"},
	})
	if code != http.StatusOK || putResp["item"].(map[string]any)["title"] != "HTTP 接口联调指南 v2" {
		t.Fatalf("PUT /knowledge/{id} failed: code=%d resp=%+v", code, putResp)
	}
	if tags, _ := putResp["item"].(map[string]any)["tags"].([]any); len(tags) != 1 || tags[0] != "api-v2" {
		t.Fatalf("PUT with explicit tags should replace existing tags (removing old 'http'/'api'), got %+v", putResp["item"].(map[string]any)["tags"])
	}

	// 5. POST /recall
	code, recallResp := doReq(http.MethodPost, "/recall", map[string]any{
		"query":       "接口联调",
		"realm_id":    "work",
		"project_key": "astrorder",
		"layer":       "all",
		"detail":      "l0",
		"limit":       5,
	})
	if code != http.StatusOK || recallResp["ok"] != true {
		t.Fatalf("POST /recall failed: code=%d resp=%+v", code, recallResp)
	}
	hits := recallResp["hits"].([]any)
	if len(hits) == 0 || hits[0].(map[string]any)["id"] != knowID {
		t.Fatalf("POST /recall missing expected hit %s: %+v", knowID, recallResp)
	}

	// 6. POST /knowledge/{id}/status
	code, statusResp := doReq(http.MethodPost, "/knowledge/"+knowID+"/status", map[string]any{
		"status": "stale",
		"verify": true,
	})
	if code != http.StatusOK || statusResp["item"].(map[string]any)["status"] != "stale" {
		t.Fatalf("POST /knowledge/{id}/status failed: code=%d resp=%+v", code, statusResp)
	}

	// 7. GET /embeddings/status & POST /embeddings/reindex (unconfigured degrades cleanly)
	code, embStatus := doReq(http.MethodGet, "/embeddings/status", nil)
	if code != http.StatusOK || embStatus["ok"] != true || embStatus["configured"] != false {
		t.Fatalf("GET /embeddings/status failed: code=%d resp=%+v", code, embStatus)
	}
	code, embReindex := doReq(http.MethodPost, "/embeddings/reindex", map[string]any{"force": false})
	if code != http.StatusOK || embReindex["ok"] != true {
		t.Fatalf("POST /embeddings/reindex failed: code=%d resp=%+v", code, embReindex)
	}

	// 8. DELETE /knowledge/{id}
	code, delResp := doReq(http.MethodDelete, "/knowledge/"+knowID, nil)
	if code != http.StatusOK || delResp["deleted_id"] != knowID {
		t.Fatalf("DELETE /knowledge/{id} failed: code=%d resp=%+v", code, delResp)
	}
}

func TestBatchUpsertKnowledgeUniversalAndRealmScoped(t *testing.T) {
	ctx := context.Background()
	st := openUnifiedMemoryTestStore(t)
	repo := NewRepository(st, nil)

	// 1. DefaultRealmID == "" must preserve universal (realm_id == "") L2 knowledge items
	resp, err := repo.BatchUpsert(ctx, BatchRequest{
		Knowledge: []KnowledgeItem{
			{
				RealmID:   "",
				TopicKey:  "windows-headless-subprocess-guide",
				Kind:      "guide",
				Title:     "Windows 无窗口子进程启动指南",
				L0Summary: "HideWindow 与 CREATE_NO_WINDOW 规范",
				Body:      "跨领域通用 Windows 子进程经验。",
			},
			{
				RealmID:    "work",
				ProjectKey: "astrorder",
				TopicKey:   "work-only-deploy",
				Kind:       "project_rule",
				Title:      "星序发布门禁",
				L0Summary:  "仅工作域可见的发布规则",
				Body:       "deploy-local.mjs + verify-local-release.mjs",
			},
			{
				RealmID:    "invest",
				ProjectKey: "stock",
				TopicKey:   "invest-only-rule",
				Kind:       "experience",
				Title:      "仓位控制纪律",
				L0Summary:  "仅投资域可见的仓位经验",
				Body:       "投资域纪律。",
			},
		},
	})
	if err != nil {
		t.Fatalf("BatchUpsert failed: %v", err)
	}
	if resp.KnowledgeUpserted != 3 {
		t.Fatalf("expected KnowledgeUpserted=3, got %+v", resp)
	}

	uni, err := repo.GetKnowledge(ctx, "windows-headless-subprocess-guide")
	if err != nil {
		t.Fatalf("GetKnowledge universal: %v", err)
	}
	if uni.RealmID != "" {
		t.Fatalf("expected universal knowledge to preserve empty realm_id, got %q", uni.RealmID)
	}
	workItem, err := repo.GetKnowledge(ctx, "work-only-deploy")
	if err != nil || workItem.RealmID != "realm_work" {
		t.Fatalf("expected work-only item in realm_work, got %+v err=%v", workItem, err)
	}
	investItem, err := repo.GetKnowledge(ctx, "invest-only-rule")
	if err != nil || investItem.RealmID != "realm_invest" {
		t.Fatalf("expected invest-only item in realm_invest, got %+v err=%v", investItem, err)
	}

	// Universal item must be recallable from BOTH work and invest realms
	recInvest, err := repo.Recall(ctx, RecallRequest{Query: "Windows 无窗口子进程", RealmID: "realm_invest", Layer: "l2"})
	if err != nil || len(recInvest.Hits) == 0 || recInvest.Hits[0].ID != uni.ID {
		t.Fatalf("expected universal L2 item to be visible in invest recall, got %+v err=%v", recInvest.Hits, err)
	}

	// 2. Explicit DefaultRealmID == "work" applies to empty realm_id items while "universal" stays ""
	resp2, err := repo.BatchUpsert(ctx, BatchRequest{
		DefaultRealmID: "work",
		Knowledge: []KnowledgeItem{
			{RealmID: "", TopicKey: "default-inherits-work", Title: "继承默认工作域", Body: "正文"},
			{RealmID: "universal", TopicKey: "explicit-universal", Title: "显式全域通用", Body: "正文"},
		},
	})
	if err != nil || resp2.KnowledgeUpserted != 2 {
		t.Fatalf("BatchUpsert #2 failed: resp=%+v err=%v", resp2, err)
	}
	inherited, _ := repo.GetKnowledge(ctx, "default-inherits-work")
	explicitUni, _ := repo.GetKnowledge(ctx, "explicit-universal")
	if inherited.RealmID != "realm_work" || explicitUni.RealmID != "" {
		t.Fatalf("unexpected explicit DefaultRealmID behavior: inherited=%q explicitUni=%q", inherited.RealmID, explicitUni.RealmID)
	}
}
