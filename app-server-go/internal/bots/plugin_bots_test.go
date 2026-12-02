package bots

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/store"
)

func TestPluginBotLifecyclePreservesCustomWorkspace(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := NewService(Options{Store: st})

	// 1. Create a user-owned bot first to make sure plugin sync never touches it.
	userWs := t.TempDir()
	userBot, err := svc.registry.Create(ctx, CreateBotRequest{
		Name:           "User Custom Bot",
		Workspace:      userWs,
		DefaultAgentID: "codex",
	})
	if err != nil {
		t.Fatalf("create user bot: %v", err)
	}

	// 2. Enable a plugin injecting a specialist bot.
	spec := PluginBotSpec{
		PluginID:      "web-sentinel",
		ID:            "plugin-bot-web-sentinel",
		Slug:          "web-sentinel",
		Name:          "网页哨兵专才",
		Description:   "Web Sentinel specialist",
		DefaultSubdir: "web-sentinel-test-" + filepath.Base(t.TempDir()),
		Tags:          []string{"网页哨兵"},
		AgentsMD:      "# Sentinel Bot Charter\n",
		Skills: []PluginBotSkill{
			{
				Slug:    "astrorder-web-sentinel",
				Content: "---\nname: astrorder-web-sentinel\ndescription: Sentinel CLI skill\n---\n# Body\n",
			},
			{
				Slug:    "web-sentinel-scrape-playbook",
				Content: "---\nname: web-sentinel-scrape-playbook\ndescription: Scrape playbook\n---\n# SOP\n",
			},
		},
	}
	if err := svc.SyncPluginBots(ctx, []PluginBotSpec{spec}); err != nil {
		t.Fatalf("sync enable: %v", err)
	}

	got, err := svc.GetPluginBot(ctx, "web-sentinel")
	if err != nil {
		t.Fatalf("GetPluginBot after enable: %v", err)
	}
	if !strings.HasPrefix(got.Workspace, filepath.Join(os.TempDir(), "astrorder-plugin-bots")) {
		t.Fatalf("expected temp dir workspace, got %q", got.Workspace)
	}
	defer os.RemoveAll(got.Workspace)
	if _, err := os.Stat(filepath.Join(got.Workspace, "AGENTS.md")); err != nil {
		t.Fatalf("expected AGENTS.md seeded in default workspace: %v", err)
	}
	for _, slug := range []string{"astrorder-web-sentinel", "web-sentinel-scrape-playbook"} {
		skillPath := filepath.Join(got.Workspace, ".agents", "skills", slug, "SKILL.md")
		if _, err := os.Stat(skillPath); err != nil {
			t.Fatalf("expected skill %s seeded in default workspace: %v", slug, err)
		}
	}

	// 3. User customizes the plugin bot's workspace path.
	customWs := filepath.Join(t.TempDir(), "my-sentinel-project")
	updated, err := svc.UpdatePluginBotWorkspace(ctx, "web-sentinel", customWs, spec.AgentsMD, spec.Skills...)
	if err != nil {
		t.Fatalf("UpdatePluginBotWorkspace: %v", err)
	}
	if updated.Workspace != customWs {
		t.Fatalf("expected custom workspace %q, got %q", customWs, updated.Workspace)
	}
	if _, err := os.Stat(filepath.Join(customWs, "AGENTS.md")); err != nil {
		t.Fatalf("expected AGENTS.md seeded in custom workspace: %v", err)
	}
	customSkillPath := filepath.Join(customWs, ".agents", "skills", "astrorder-web-sentinel", "SKILL.md")
	if _, err := os.Stat(customSkillPath); err != nil {
		t.Fatalf("expected skill seeded in custom workspace: %v", err)
	}
	// Verify user edits to a seeded skill are never clobbered on subsequent sync.
	if err := os.WriteFile(customSkillPath, []byte("# user customized skill\n"), 0o644); err != nil {
		t.Fatalf("write custom skill edit: %v", err)
	}

	// 4. Disable the plugin: bot disappears from active list/find, user bot stays.
	if err := svc.SyncPluginBots(ctx, nil); err != nil {
		t.Fatalf("sync disable: %v", err)
	}
	if _, err := svc.GetPluginBot(ctx, "web-sentinel"); err == nil {
		t.Fatalf("expected GetPluginBot to return not found while disabled")
	}
	if _, err := svc.registry.Find(ctx, "web-sentinel"); err == nil {
		t.Fatalf("expected Find(slug) to hide disabled plugin bot")
	}
	activeList, err := svc.registry.List(ctx)
	if err != nil {
		t.Fatalf("list after disable: %v", err)
	}
	if len(activeList) != 1 || activeList[0].ID != userBot.ID {
		t.Fatalf("expected only user bot to remain active, got %+v", activeList)
	}

	// 5. Re-enable the plugin: bot returns with the user's custom workspace strictly preserved!
	if err := svc.SyncPluginBots(ctx, []PluginBotSpec{spec}); err != nil {
		t.Fatalf("sync re-enable: %v", err)
	}
	restored, err := svc.GetPluginBot(ctx, "web-sentinel")
	if err != nil {
		t.Fatalf("GetPluginBot after re-enable: %v", err)
	}
	if restored.Workspace != customWs {
		t.Fatalf("expected custom workspace %q preserved across toggle, got %q", customWs, restored.Workspace)
	}
	if data, err := os.ReadFile(customSkillPath); err != nil || string(data) != "# user customized skill\n" {
		t.Fatalf("expected user-edited skill preserved across sync, got err=%v content=%q", err, string(data))
	}
}
