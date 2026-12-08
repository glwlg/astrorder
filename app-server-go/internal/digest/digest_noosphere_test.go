package digest

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/noosphere"
	"astrorder.dev/app-server/internal/store"
)

func TestResolveDigestMindCapsuleDynamicRealmIsolation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "digest_noo.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	repo := noosphere.NewRepository(st, nil)
	if err := repo.EnsureBootstrapped(ctx); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	_, _ = repo.UpsertPrinciple(ctx, noosphere.Principle{
		RealmID: "realm_work", Category: "redline", Title: "工作红线", Statement: "管理端绝不外露", Confidence: 0.95, Active: true,
	})
	_, _ = repo.UpsertPrinciple(ctx, noosphere.Principle{
		RealmID: "realm_invest", Category: "redline", Title: "投资风控", Statement: "单只标的仓位不超过15%", Confidence: 0.95, Active: true,
	})

	// Seed 3 projects: OpsCore (tag=公司 -> realm_work), stock (name=stock -> realm_invest), diary (unbound personal)
	if _, err := st.UpsertAgent(ctx, map[string]any{"id": "agy", "name": "Agy", "kind": "antigravity", "status": "ready"}); err != nil {
		t.Fatalf("upsert agent: %v", err)
	}
	for _, p := range []map[string]any{
		{"source_id": "agy", "project_id": "opscore", "project_name": "OpsCore", "workspace": "/w/opscore", "updated_at": "2026-12-07T09:00:00Z"},
		{"source_id": "agy", "project_id": "stock", "project_name": "stock", "workspace": "/w/stock", "updated_at": "2026-12-07T09:00:00Z"},
		{"source_id": "agy", "project_id": "diary", "project_name": "diary", "workspace": "/w/diary", "updated_at": "2026-12-07T09:00:00Z"},
	} {
		row, err := st.UpsertProject(ctx, p)
		if err != nil {
			t.Fatalf("upsert project: %v", err)
		}
		if p["project_name"] == "OpsCore" {
			id, _ := row["id"].(string)
			_, _, _, _ = st.SetProjectTags(ctx, id, "opscore", "agy", "", "/w/opscore", []string{"公司"})
		}
	}

	// 1. Company project -> realm_work capsule
	capWork := resolveDigestMindCapsule(ctx, st, []DigestItem{{ProjectName: "OpsCore", Selected: true}}, "本周工作复盘")
	if !strings.Contains(capWork, "工作红线") || strings.Contains(capWork, "投资风控") {
		t.Fatalf("expected strictly work capsule, got:\n%s", capWork)
	}

	// 2. Stock project -> realm_invest capsule (NOT hardcoded realm_work!)
	capInvest := resolveDigestMindCapsule(ctx, st, []DigestItem{{ProjectName: "stock", Selected: true}}, "模拟盘周复盘")
	if !strings.Contains(capInvest, "投资风控") || strings.Contains(capInvest, "工作红线") {
		t.Fatalf("expected strictly invest capsule, got:\n%s", capInvest)
	}

	// 3. Unbound personal project -> empty (NO hardcoded "公司" fallback!)
	capUnbound := resolveDigestMindCapsule(ctx, st, []DigestItem{{ProjectName: "diary", Selected: true}}, "个人随笔")
	if capUnbound != "" {
		t.Fatalf("expected empty capsule for unbound project, got:\n%s", capUnbound)
	}

	// 4. Mixed work + invest items -> empty to preserve strict realm isolation
	capMixed := resolveDigestMindCapsule(ctx, st, []DigestItem{
		{ProjectName: "OpsCore", Selected: true},
		{ProjectName: "stock", Selected: true},
	}, "混合汇总")
	if capMixed != "" {
		t.Fatalf("expected empty capsule when mixing strictly isolated realms, got:\n%s", capMixed)
	}
}
