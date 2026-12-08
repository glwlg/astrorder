package agentapi

import (
	"context"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestProjectsTagsLiveCountsAndUpdate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	pub := &recordingPublisher{}
	rawH, err := NewHandler(Options{Store: st, Publisher: pub})
	if err != nil {
		t.Fatal(err)
	}
	h := rawH.(*Handler)

	officeWS := filepath.Join(t.TempDir(), "office-hub")
	devWS := filepath.Join(t.TempDir(), "k8s-ops")

	// 1. Create project tagged "办公" directly -> syncs UI office-workspace-mode
	c1, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": officeWS,
		"name":      "日常办公中枢",
		"tags":      []string{"办公", "中枢"},
	})
	if err != nil {
		t.Fatalf("projects.create office failed: %v", err)
	}
	p1 := c1.(map[string]any)["project"].(map[string]any)
	if p1["office_mode"] != true || p1["category"] != "office" {
		t.Fatalf("expected office_mode=true category=office, got %#v", p1)
	}

	// Verify UI office-workspace-mode preference was updated automatically
	_, officeReg, err := st.ReadAllProjectTags(ctx)
	if err != nil || len(officeReg.Keys) == 0 || len(officeReg.Workspaces) == 0 {
		t.Fatalf("expected office-workspace-mode registry synced, got %+v err=%v", officeReg, err)
	}

	// 2. Create dev project & add 2 sessions (verify live session_count != 0 and last_active_at)
	c2, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": devWS,
		"name":      "k8s",
	})
	if err != nil {
		t.Fatal(err)
	}
	p2 := c2.(map[string]any)["project"].(map[string]any)

	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "s-k8s-1",
		"agent_id":   "codex",
		"title":      "节点排查",
		"workspace":  devWS,
		"status":     "idle",
		"updated_at": "2026-12-07T02:00:00Z",
	})
	_, _ = st.UpsertSession(ctx, map[string]any{
		"id":         "s-k8s-2",
		"agent_id":   "antigravity",
		"title":      "告警收敛",
		"workspace":  devWS,
		"status":     "idle",
		"updated_at": "2026-12-07T05:30:00Z",
	})

	// 3. projects.list returns accurate live session_count & last_active_at
	allRes, err := h.Invoke(ctx, "projects.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	allItems := allRes.(map[string]any)["items"].([]map[string]any)
	if len(allItems) != 2 {
		t.Fatalf("expected 2 projects, got %d: %#v", len(allItems), allItems)
	}
	var k8sItem map[string]any
	for _, it := range allItems {
		if it["project_name"] == "k8s" {
			k8sItem = it
		}
	}
	if k8sItem == nil || k8sItem["session_count"] != 2 || (k8sItem["last_active_at"] != "2026-12-07T05:30:00Z" && k8sItem["last_active_at"] != "2026-12-07T05:30:00.000Z") {
		t.Fatalf("expected k8s session_count=2 and last_active_at=2026-12-07T05:30:00(.000)Z, got %#v", k8sItem)
	}

	// 4. Filter by tag "办公"
	officeList, err := h.Invoke(ctx, "projects.list", map[string]any{"tag": "办公"})
	if err != nil {
		t.Fatal(err)
	}
	officeItems := officeList.(map[string]any)["items"].([]map[string]any)
	if len(officeItems) != 1 || officeItems[0]["project_name"] != "日常办公中枢" {
		t.Fatalf("expected only 日常办公中枢 when filtering tag=办公, got %#v", officeItems)
	}

	// 5. projects.update toggles office_mode & adds tags on k8s
	updRes, err := h.Invoke(ctx, "projects.update", map[string]any{
		"project":     "k8s",
		"add_tags":    "运维,办公",
		"office_mode": true,
	})
	if err != nil {
		t.Fatalf("projects.update failed: %v", err)
	}
	updProj := updRes.(map[string]any)["project"].(map[string]any)
	if updProj["id"] != p2["id"] || updProj["office_mode"] != true {
		t.Fatalf("unexpected updated k8s project: %#v", updProj)
	}

	// Remove office mode via projects.update
	updRes2, err := h.Invoke(ctx, "projects.update", map[string]any{
		"project_key": p2["id"],
		"office_mode": false,
	})
	if err != nil {
		t.Fatalf("projects.update office_mode=false failed: %v", err)
	}
	if updRes2.(map[string]any)["project"].(map[string]any)["office_mode"] != false {
		t.Fatalf("expected office_mode=false after update, got %#v", updRes2)
	}
}
