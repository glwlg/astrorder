package agentapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

type recordingPublisher struct {
	events []string
	data   []map[string]any
}

func (p *recordingPublisher) Publish(_ context.Context, eventType string, data map[string]any) error {
	p.events = append(p.events, eventType)
	p.data = append(p.data, data)
	return nil
}

func TestProjectsCreateIdempotentAndMkdir(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pub := &recordingPublisher{}
	rawHandler, err := NewHandler(Options{Store: st, Publisher: pub})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)
	ctx := context.Background()

	// 1. Create a brand new local project with create_dir=true
	newDir := filepath.Join(t.TempDir(), "alpha-project")
	res1, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace":  newDir,
		"create_dir": true,
	})
	if err != nil {
		t.Fatalf("projects.create failed: %v", err)
	}
	m1 := res1.(map[string]any)
	if m1["ok"] != true || m1["created"] != true || m1["dir_created"] != true {
		t.Fatalf("unexpected first create response: %#v", m1)
	}
	proj1 := m1["project"].(map[string]any)
	if proj1["project_name"] != "alpha-project" || proj1["source_id"] != "local" {
		t.Fatalf("unexpected created project: %#v", proj1)
	}
	if info, err := os.Stat(newDir); err != nil || !info.IsDir() {
		t.Fatalf("expected directory %s to exist on disk: %v", newDir, err)
	}
	if len(pub.events) != 1 || pub.events[0] != "project.upsert" {
		t.Fatalf("expected project.upsert event, got %#v", pub.events)
	}

	// 2. Re-creating same workspace with a custom name is idempotent (no duplicate row)
	res2, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace":  newDir + "/",
		"name":       "Alpha Renamed",
		"create_dir": true,
	})
	if err != nil {
		t.Fatalf("second projects.create failed: %v", err)
	}
	m2 := res2.(map[string]any)
	if m2["created"] != false || m2["dir_created"] != false {
		t.Fatalf("expected idempotent update, got %#v", m2)
	}
	proj2 := m2["project"].(map[string]any)
	if proj2["id"] != proj1["id"] || proj2["project_name"] != "Alpha Renamed" {
		t.Fatalf("expected same project id and updated name, got %#v vs %#v", proj2, proj1)
	}

	listed, err := h.Invoke(ctx, "projects.list", map[string]any{})
	if err != nil {
		t.Fatalf("projects.list failed: %v", err)
	}
	items := listed.(map[string]any)["items"].([]map[string]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 project after idempotent create, got %d: %#v", len(items), items)
	}
}

func TestProjectsCreateInheritsSSHCallerAndValidatesInputs(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	if _, err := st.SaveSSHConnection(ctx, map[string]any{
		"id":           "ssh-wsl",
		"display_name": "WSL",
		"host":         "127.0.0.1",
		"state":        "ready",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertAgent(ctx, map[string]any{
		"id":            "ssh-antigravity-wsl",
		"kind":          "antigravity-ssh",
		"name":          "WSL Antigravity",
		"connection_id": "ssh-wsl",
		"status":        "ready",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":            "sess-1",
		"agent_id":      "ssh-antigravity-wsl",
		"connection_id": "ssh-wsl",
		"profile_name":  "default",
		"title":         "caller",
		"workspace":     "/home/luwei/workspace/astrorder",
		"status":        "idle",
		"updated_at":    "2026-12-07T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	rawHandler, err := NewHandler(Options{Store: st, Publisher: &recordingPublisher{}})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)

	// 1. WSL/SSH caller omitting connection_id & agent_id automatically registers on ssh-wsl
	res, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": "/home/luwei/workspace/new-repo",
		"name":      "New WSL Repo",
		"caller": map[string]any{
			"agent_id":      "ssh-antigravity-wsl",
			"session_id":    "sess-1",
			"connection_id": "ssh-wsl",
			"profile_name":  "default",
			"runtime":       "antigravity",
		},
	})
	if err != nil {
		t.Fatalf("projects.create with SSH caller failed: %v", err)
	}
	proj := res.(map[string]any)["project"].(map[string]any)
	if proj["source_id"] != "ssh-wsl" || proj["connection_id"] != "ssh-wsl" || proj["agent_id"] != "ssh-antigravity-wsl" {
		t.Fatalf("expected SSH caller inheritance, got %#v", proj)
	}

	// 2. Remote connection_id rejects create_dir=true
	if _, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace":     "/home/luwei/workspace/remote-mkdir",
		"connection_id": "ssh-wsl",
		"create_dir":    true,
	}); err == nil || !strings.Contains(err.Error(), "only supported for local") {
		t.Fatalf("expected remote create_dir error, got %v", err)
	}

	// 3. Relative workspace rejected
	if _, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": "relative/path",
	}); err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Fatalf("expected relative path error, got %v", err)
	}

	// 4. Unknown connection_id rejected
	if _, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace":     "/tmp/demo",
		"connection_id": "ssh-nonexistent",
	}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected unknown connection error, got %v", err)
	}

	// 5. Unknown agent_id rejected
	if _, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": "/tmp/demo",
		"agent_id":  "ghost-agent",
	}); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected unknown agent error, got %v", err)
	}

	// 6. Regular file path rejects create_dir=true
	filePath := filepath.Join(t.TempDir(), "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace":  filePath,
		"create_dir": true,
	}); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Fatalf("expected regular file error, got %v", err)
	}
}

func TestProjectsRenameDisplayNameOnlyWithoutTouchingWorkspace(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()

	pub := &recordingPublisher{}
	rawHandler, err := NewHandler(Options{Store: st, Publisher: pub})
	if err != nil {
		t.Fatal(err)
	}
	h := rawHandler.(*Handler)

	wsDir := filepath.Join(t.TempDir(), "original-folder")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	createdRes, err := h.Invoke(ctx, "projects.create", map[string]any{
		"workspace": wsDir,
		"name":      "Old Name",
	})
	if err != nil {
		t.Fatal(err)
	}
	createdProj := createdRes.(map[string]any)["project"].(map[string]any)
	// Also seed a session inside this workspace
	if _, err := st.UpsertSession(ctx, map[string]any{
		"id":           "s-rename-1",
		"agent_id":     "codex",
		"title":        "work",
		"workspace":    wsDir,
		"project_id":   createdProj["project_id"],
		"project_name": "Old Name",
		"status":       "idle",
		"updated_at":   "2026-12-07T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}

	// Rename by project_key -> updates display name ONLY, keeps exact workspace path on disk & DB
	renamedRes, err := h.Invoke(ctx, "projects.rename", map[string]any{
		"project_key": createdProj["id"],
		"name":        "星序显示名",
	})
	if err != nil {
		t.Fatalf("projects.rename failed: %v", err)
	}
	renamedProj := renamedRes.(map[string]any)["project"].(map[string]any)
	if renamedProj["project_name"] != "星序显示名" || renamedProj["workspace"] != wsDir || renamedProj["id"] != createdProj["id"] {
		t.Fatalf("unexpected renamed project: %#v", renamedProj)
	}
	if _, err := os.Stat(wsDir); err != nil {
		t.Fatalf("filesystem directory should remain untouched at %s: %v", wsDir, err)
	}
	sess, err := st.GetSession(ctx, "codex", "s-rename-1")
	if err != nil || sess["project_name"] != "星序显示名" || sess["workspace"] != wsDir {
		t.Fatalf("expected session display project_name updated without changing workspace, got %#v err=%v", sess, err)
	}

	// Renaming an implicit workspace (no existing row in projects table) promotes it into projects table
	implicitWS := filepath.Join(t.TempDir(), "implicit-repo")
	implicitRes, err := h.Invoke(ctx, "projects.rename", map[string]any{
		"workspace": implicitWS,
		"name":      "隐式项目新名称",
	})
	if err != nil {
		t.Fatalf("implicit projects.rename failed: %v", err)
	}
	implicitProj := implicitRes.(map[string]any)["project"].(map[string]any)
	if implicitProj["project_name"] != "隐式项目新名称" || implicitProj["workspace"] != implicitWS {
		t.Fatalf("unexpected implicit renamed project: %#v", implicitProj)
	}
}
