package capabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/agentskill"
	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
	"astrorder.dev/app-server/internal/envtarget/envtargettest"
)

func TestAutoSyncPluginPackCodexHermesAntigravityAndCleanup(t *testing.T) {
	ctx := context.Background()
	env := envtargettest.New("ssh-wsl")
	env.Info.Name = "WSL"
	env.Info.ConnectionID = "ssh-wsl"
	env.Shell_ = func(string, []byte, []string, *envtargettest.Env) (envtarget.Result, error) {
		return envtarget.Result{Code: 0}, nil
	}

	cliBin := []byte("#!/bin/sh\necho aoa-v2\n")
	for _, item := range []struct {
		agent string
		home  string
	}{
		{"codex", env.P.Codex},
		{"hermes", env.P.Hermes},
		{"antigravity", env.P.Antigravity},
	} {
		caller := []byte(`{"agent_id":"` + item.agent + `-wsl","connection_id":"ssh-wsl","profile_name":"default","runtime":"` + item.agent + `"}` + "\n")
		env.Files[path.Join(item.home, agentskill.CallerFile)] = caller
		packBin := path.Join(pluginPackRoot(item.home, item.agent), "scripts", "aoa")
		env.Bins[packBin] = packBin

		// Seed a legacy Astrorder-managed loose skill dir (MUST be cleaned after pack install)
		legacyDir := path.Join(item.home, "skills", "astrorder-sessions")
		env.Files[path.Join(legacyDir, "SKILL.md")] = []byte("old loose")
		env.Files[path.Join(legacyDir, "scripts", "aoa")] = []byte("old bin")
		mBytes, _ := json.Marshal(officialManifest{
			Owner:   officialManifestOwner,
			Version: officialManifestVersion,
			Skill:   "astrorder-sessions",
			Agent:   item.agent,
			Files:   map[string]string{"SKILL.md": payloadHash([]byte("old loose")), "scripts/aoa": payloadHash([]byte("old bin"))},
		})
		env.Files[path.Join(legacyDir, officialManifestFile)] = mBytes

		// Seed an ancient combined <home>/skills/astrorder dir (astrorder-manifest.json + scripts/astrorder-agent)
		ancientDir := path.Join(item.home, "skills", "astrorder")
		env.Files[path.Join(ancientDir, "SKILL.md")] = []byte("ancient combined skill")
		env.Files[path.Join(ancientDir, "scripts", "astrorder-agent")] = []byte("ancient astrorder-agent")
		ancientManifest, _ := json.Marshal(agentskill.Manifest{
			Owner:         agentskill.ManifestOwner,
			FormatVersion: agentskill.ManifestVersion,
			Runtime:       item.agent,
		})
		env.Files[path.Join(ancientDir, agentskill.ManifestFile)] = ancientManifest

		// Seed a user-authored custom skill (MUST stay untouched!)
		env.Files[path.Join(item.home, "skills", "my-custom-skill", "SKILL.md")] = []byte("---\nname: my-custom-skill\n---\ncustom\n")
	}
	// Seed existing Codex config.toml with user settings & old observer plugin
	env.Files[path.Join(env.P.Codex, "config.toml")] = []byte("model = \"gpt-5.4\"\n\n[plugins.\"astrorder@astrorder-local\"]\nenabled = true\n")
	// Seed stale observer MCP skill that collides with astrorder-skills
	env.Files[path.Join(env.P.Codex, "plugins", "cache", "astrorder-local", "astrorder", "0.2.1", "skills", "astrorder", "SKILL.md")] = []byte("stale mcp:astrorder skill")
	// Seed Hermes config.yaml with existing enabled plugins
	env.Files[path.Join(env.P.Hermes, "config.yaml")] = []byte("model: test\nplugins:\n  enabled:\n  - ponytail\n")

	env.Run_ = func(cmd envtarget.Command, _ *envtargettest.Env) (envtarget.Result, error) {
		if len(cmd.Args) == 1 && cmd.Args[0] == "--help" {
			return envtarget.Result{Code: 0, Stdout: "aoa help"}, nil
		}
		return envtarget.Result{Code: 1}, nil
	}

	enabledPlugins := []PluginSkill{
		{
			PluginID:    "workspace-noosphere",
			Name:        "astrorder-noosphere",
			DisplayName: "识海记忆",
			Description: "Noosphere",
			Content:     "---\nname: astrorder-noosphere\ndescription: Noosphere\n---\nRun `scripts/aoa --help` with {{CALLER_CONFIG_PATH}}\n",
		},
	}

	svc := New(&multiTargetOpener{
		targets: []envtarget.Target{{ID: "ssh-wsl", Name: "WSL", Kind: "ssh", ConnectionID: "ssh-wsl"}},
		envs:    map[string]envtarget.Env{"ssh-wsl": env},
	})
	svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
		return "aoa", cliBin, nil
	}
	svc.SetPluginSkillProvider(PluginSkillProviderFunc(func(context.Context) []PluginSkill {
		return enabledPlugins
	}))

	// Pass 1: installs single unified plugin pack for codex, hermes, antigravity + cleans legacy loose dirs.
	rep := svc.AutoSyncManagedSkills(ctx)
	if len(rep.Errors) != 0 {
		t.Fatalf("AutoSync errors: %+v", rep.Errors)
	}
	wantSkillCount := len(officialskills.ListOfficialSkills()) + 1
	if len(rep.SkillsUpdated) != wantSkillCount*3 {
		t.Fatalf("expected %d updated skills across 3 agents, got %d: %+v", wantSkillCount*3, len(rep.SkillsUpdated), rep)
	}

	for _, item := range []struct {
		agent string
		home  string
	}{
		{"codex", env.P.Codex},
		{"hermes", env.P.Hermes},
		{"antigravity", env.P.Antigravity},
	} {
		packRoot := pluginPackRoot(item.home, item.agent)
		// Single shared CLI binary exists ONLY inside packRoot/scripts/aoa.
		if !bytes.Equal(env.Files[path.Join(packRoot, "scripts", "aoa")], cliBin) {
			t.Fatalf("%s missing shared scripts/aoa in pack", item.agent)
		}
		// Rendered SKILL.md points directly to the pack's single shared scripts/aoa and injects caller config path.
		nooMD := string(env.Files[path.Join(packRoot, "skills", "astrorder-noosphere", "SKILL.md")])
		if !strings.Contains(nooMD, path.Join(packRoot, "scripts", "aoa")) || !strings.Contains(nooMD, path.Join(item.home, agentskill.CallerFile)) {
			t.Fatalf("%s plugin SKILL.md not properly rendered: %q", item.agent, nooMD)
		}
		// Legacy managed loose skill AND ancient combined skills/astrorder were cleaned up; custom user skill stayed untouched.
		if _, stillLoose := env.Files[path.Join(item.home, "skills", "astrorder-sessions", "SKILL.md")]; stillLoose {
			t.Fatalf("%s legacy loose astrorder-sessions was not cleaned", item.agent)
		}
		if _, stillAncient := env.Files[path.Join(item.home, "skills", "astrorder", "scripts", "astrorder-agent")]; stillAncient {
			t.Fatalf("%s ancient combined skills/astrorder was not cleaned", item.agent)
		}
		if got := string(env.Files[path.Join(item.home, "skills", "my-custom-skill", "SKILL.md")]); !strings.Contains(got, "custom") {
			t.Fatalf("%s user custom skill was harmed: %q", item.agent, got)
		}
	}

	// Verify native registrations:
	// 1) Codex config.toml + .codex-plugin/plugin.json + marketplace.json + stale MCP skill gone.
	codexCfg := string(env.Files[path.Join(env.P.Codex, "config.toml")])
	parsedTOML, pErr := parseTOML([]byte(codexCfg))
	if pErr != nil {
		t.Fatalf("codex config.toml invalid TOML: %v\n%s", pErr, codexCfg)
	}
	mkts, _ := parsedTOML["marketplaces"].(map[string]any)
	if _, ok := mkts[astrorderPluginPackName]; !ok {
		t.Fatalf("codex config.toml missing marketplace registration:\n%s", codexCfg)
	}
	plugs, _ := parsedTOML["plugins"].(map[string]any)
	if _, ok := plugs[astrorderCodexPluginID]; !ok {
		t.Fatalf("codex config.toml missing plugin registration:\n%s", codexCfg)
	}
	if _, ok := env.Files[path.Join(pluginPackRoot(env.P.Codex, "codex"), ".codex-plugin", "plugin.json")]; !ok {
		t.Fatal("missing codex .codex-plugin/plugin.json")
	}
	if _, ok := env.Files[path.Join(codexSkillsMarketplaceDir(env.P.Codex), ".agents", "plugins", "marketplace.json")]; !ok {
		t.Fatal("missing codex marketplace.json")
	}
	if _, stale := env.Files[path.Join(env.P.Codex, "plugins", "cache", "astrorder-local", "astrorder", "0.2.1", "skills", "astrorder", "SKILL.md")]; stale {
		t.Fatal("stale Codex observer MCP skill was not removed")
	}
	// 2) Hermes plugin.json + config.yaml plugins.enabled
	if _, ok := env.Files[path.Join(pluginPackRoot(env.P.Hermes, "hermes"), "plugin.json")]; !ok {
		t.Fatal("missing hermes plugin.json")
	}
	hermesCfg := string(env.Files[path.Join(env.P.Hermes, "config.yaml")])
	if !strings.Contains(hermesCfg, "ponytail") || !strings.Contains(hermesCfg, astrorderPluginPackName) {
		t.Fatalf("hermes config.yaml missing plugins.enabled update:\n%s", hermesCfg)
	}
	// 3) Antigravity plugin.json
	if _, ok := env.Files[path.Join(pluginPackRoot(env.P.Antigravity, "antigravity"), "plugin.json")]; !ok {
		t.Fatal("missing antigravity plugin.json")
	}

	// Verify Summary() discovers ALL plugin-pack skills across all 3 agents cleanly without duplicates!
	summary, err := svc.Summary(ctx, "ssh-wsl", "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	for _, wantName := range []string{"astrorder-sessions", "astrorder-noosphere"} {
		matches := 0
		for _, sk := range summary.Skills {
			if sk.Name == wantName {
				matches++
				if len(sk.InstalledAgents) != 3 {
					t.Fatalf("skill %s expected InstalledAgents=3, got %v", wantName, sk.InstalledAgents)
				}
			}
		}
		if matches != 1 {
			t.Fatalf("skill %s expected 1 merged entry in Summary, got %d", wantName, matches)
		}
	}

	// Pass 2: idempotent no-op!
	rep2 := svc.AutoSyncManagedSkills(ctx)
	if len(rep2.Errors) != 0 || len(rep2.SkillsUpdated) != 0 || len(rep2.SkillsRemoved) != 0 || rep2.SkillsUnchanged != wantSkillCount*3 {
		t.Fatalf("expected idempotent pass, got %+v", rep2)
	}

	// Pass 3: disabling workspace-noosphere removes astrorder-noosphere from all 3 packs while keeping shared aoa!
	enabledPlugins = nil
	rep3 := svc.AutoSyncManagedSkills(ctx)
	if len(rep3.Errors) != 0 || len(rep3.SkillsRemoved) != 3 {
		t.Fatalf("expected 3 removed plugin skills, got %+v", rep3)
	}
	for _, item := range []struct {
		agent string
		home  string
	}{
		{"codex", env.P.Codex},
		{"hermes", env.P.Hermes},
		{"antigravity", env.P.Antigravity},
	} {
		packRoot := pluginPackRoot(item.home, item.agent)
		if _, exists := env.Files[path.Join(packRoot, "skills", "astrorder-noosphere", "SKILL.md")]; exists {
			t.Fatalf("%s disabled plugin skill still present in pack", item.agent)
		}
		if _, exists := env.Files[path.Join(packRoot, "scripts", "aoa")]; !exists {
			t.Fatalf("%s shared aoa should remain in pack", item.agent)
		}
	}
}

func TestRenderSharedCLISkillMDInjectsSandboxNoteOnce(t *testing.T) {
	raw := "---\nname: demo\n---\n\n# Demo\nRun `aoa ext call demo ping`.\n"
	rendered := string(renderPluginPackSkillMD(raw, "/home/u/.gemini/config", "/home/u/.gemini/config/plugins/astrorder-skills", "aoa"))
	if !strings.Contains(rendered, "/home/u/.gemini/config/plugins/astrorder-skills/scripts/aoa") {
		t.Fatalf("missing resolved aoa path:\n%s", rendered)
	}
	if strings.Count(rendered, "BypassSandbox") != 1 {
		t.Fatalf("expected exactly one BypassSandbox hint, got:\n%s", rendered)
	}
	rawWithHint := "---\nname: demo2\n---\n\nUse `<skill_dir>/scripts/aoa` with `BypassSandbox: true`.\n"
	rendered2 := string(renderPluginPackSkillMD(rawWithHint, "/home/u/.gemini/config", "/home/u/.gemini/config/plugins/astrorder-skills", "aoa"))
	if strings.Count(rendered2, "BypassSandbox") != 1 {
		t.Fatalf("should not duplicate existing BypassSandbox hint:\n%s", rendered2)
	}
}
