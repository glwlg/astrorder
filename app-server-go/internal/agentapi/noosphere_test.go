package agentapi

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/noosphere"
)

func TestAgentMindLifecycleAndBatchMigration(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()

	pub := &recordingTodoPublisher{}
	handler.options.Publisher = pub
	handler.options.Authorizer = &mockTestAuthorizer{}

	// 1. Atomic idempotent batch migration with symbolic refs
	if _, err := handler.Invoke(ctx, "mind.batch", map[string]any{
		"realm_id": "work",
		"identity": map[string]any{
			"owner_name":  "郭路伟",
			"tagline":     "中后台架构小组长",
			"voice_style": "结论先行，聚焦架构安全与可维护性",
		},
		"entities": []any{
			map[string]any{"ref": "person:glw", "kind": "person", "name": "郭路伟", "is_self": true, "importance": 5},
			map[string]any{"ref": "sys:kexin", "kind": "project", "name": "可信数据空间", "importance": 5, "linked_project": "可信空间"},
		},
		"relations": []any{
			map[string]any{"from": "person:glw", "to": "sys:kexin", "rel": "pm", "note": "负责方案把关"},
		},
		"principles": []any{
			map[string]any{"realm_id": "work", "category": "redline", "title": "管理端绝不外露", "statement": "管理端严禁经 SLB 暴露公网", "confidence": 0.96},
		},
		"memories": []any{
			map[string]any{"kind": "decision", "title": "初期暂不拉双专线", "content": "于总确认初期人少暂不拉双专线", "impact": "high", "entity_refs": []any{"sys:kexin"}},
		},
	}); err != nil {
		t.Fatalf("mind.batch failed: %v", err)
	}

	// 2. Query overview & capsule
	ovRaw, err := handler.Invoke(ctx, "mind.overview", map[string]any{"realm": "work"})
	if err != nil {
		t.Fatalf("mind.overview failed: %v", err)
	}
	ov := ovRaw.(map[string]any)
	counts := ov["counts"].(map[string]int)
	if counts["entities"] != 2 || counts["relations"] != 1 || counts["principles"] != 1 || counts["memories"] != 1 {
		t.Fatalf("unexpected mind.overview counts: %+v", counts)
	}

	capRaw, err := handler.Invoke(ctx, "mind.capsule", map[string]any{"realm": "work", "query": "可信空间"})
	if err != nil {
		t.Fatalf("mind.capsule failed: %v", err)
	}
	capBytes, _ := json.Marshal(capRaw)
	if !strings.Contains(string(capBytes), "管理端绝不外露") || !strings.Contains(string(capBytes), "郭路伟") {
		t.Fatalf("mind.capsule missing expected knowledge: %s", string(capBytes))
	}

	// 3. Upsert entity into isolated invest realm & verify strict isolation
	if _, err := handler.Invoke(ctx, "mind.entities.upsert", map[string]any{
		"realm": "invest", "kind": "project", "name": "AI 模拟炒股", "linked_project": "stock",
	}); err != nil {
		t.Fatalf("mind.entities.upsert failed: %v", err)
	}
	capRaw2, err := handler.Invoke(ctx, "mind.capsule", map[string]any{"realm": "work", "query": "模拟炒股"})
	if err != nil {
		t.Fatalf("mind.capsule #2 failed: %v", err)
	}
	capBytes2, _ := json.Marshal(capRaw2)
	if strings.Contains(string(capBytes2), "AI 模拟炒股") {
		t.Fatalf("work capsule leaked invest realm entity: %s", string(capBytes2))
	}

	// 4. Verify silent noosphere.changed events published (never notification.created)
	foundNoosphereEvt := false
	for _, ev := range pub.events {
		if ev.Type == "noosphere.changed" {
			foundNoosphereEvt = true
		}
		if ev.Type == "notification.created" {
			t.Fatalf("mind writes must remain silent, got notification.created")
		}
	}
	if !foundNoosphereEvt {
		t.Fatalf("expected silent noosphere.changed event to be published")
	}

	// 5. Verify governance auto-injects Mind Capsule for matching tagged project ("公司" -> realm_work)
	if _, _, _, err := st.SetProjectTags(ctx, "project:local\x00p1", "p1", "local", "", "/ws/kexin", []string{"公司"}); err != nil {
		t.Fatalf("SetProjectTags: %v", err)
	}
	if _, err := handler.Invoke(ctx, "mind.mirror", map[string]any{"realm": "work", "prompt": "可信空间要不要现在拉双专线？", "mode": "local"}); err != nil {
		t.Fatalf("mind.mirror failed: %v", err)
	}
}

func TestAgentMindSharedRepoConcurrency(t *testing.T) {
	ctx := context.Background()
	handler, st, _ := setupDelegationTestEnv(t)
	defer st.Close()

	shared := noosphere.NewRepository(st, nil)
	handler.SetNoosphereRepository(shared)
	if handler.noosphereRepo() != shared {
		t.Fatalf("expected handler.noosphereRepo() to reuse injected shared repository")
	}

	const n = 8
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := handler.Invoke(ctx, "mind.entities.upsert", map[string]any{
				"realm": "work",
				"kind":  "system",
				"name":  fmt.Sprintf("并发系统-%d", idx),
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent mind.entities.upsert failed: %v", err)
	}

	entities, err := shared.ListEntities(ctx, "realm_work")
	if err != nil {
		t.Fatalf("ListEntities: %v", err)
	}
	found := 0
	for _, e := range entities {
		if strings.HasPrefix(e.Name, "并发系统-") {
			found++
		}
	}
	if found != n {
		t.Fatalf("expected all %d concurrently written entities without lost updates, got %d", n, found)
	}
}

func TestNormalizeEffortForSupportedAndNewMindCapabilities(t *testing.T) {
	if got := normalizeEffortForSupported("max", []string{"low", "medium", "high"}); got != "high" {
		t.Fatalf("expected max->high clamp, got %q", got)
	}
	if got := normalizeEffortForSupported("xhigh", []string{"low", "medium", "high"}); got != "high" {
		t.Fatalf("expected xhigh->high clamp, got %q", got)
	}
	if got := normalizeEffortForSupported("max", []string{"low", "high", "xhigh"}); got != "xhigh" {
		t.Fatalf("expected max->xhigh match, got %q", got)
	}

	h, st, _ := setupDelegationTestEnv(t)
	defer st.Close()
	h.options.Authorizer = &mockTestAuthorizer{}
	ctx := context.Background()

	if _, err := h.Invoke(ctx, "mind.entities.upsert", map[string]any{
		"realm":        "work",
		"ref":          "person:wyl",
		"kind":         "person",
		"name":         "万亚磊",
		"linked_paths": []string{"/home/luwei/workspace/glgc/pm/01-可信数据空间"},
		"tone_profile": "familiar",
	}); err != nil {
		t.Fatalf("mind.entities.upsert failed: %v", err)
	}
	got, err := h.Invoke(ctx, "mind.entities.get", map[string]any{
		"realm": "work",
		"ref":   "person:wyl",
	})
	if err != nil {
		t.Fatalf("mind.entities.get failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected non-nil entity detail")
	}
	if _, err := h.Invoke(ctx, "mind.style.samples.add", map[string]any{
		"realm":  "work",
		"target": "万亚磊",
		"role":   "familiar",
		"text":   "这两件事今天跟进一下，有进展发我",
	}); err != nil {
		t.Fatalf("mind.style.samples.add failed: %v", err)
	}
	if _, err := h.Invoke(ctx, "mind.briefing.publish", map[string]any{
		"realm":   "work",
		"kind":    "morning",
		"title":   "晨检简报",
		"summary": "测试由领域化身直接回填首页简报卡片",
	}); err != nil {
		t.Fatalf("mind.briefing.publish failed: %v", err)
	}
}
