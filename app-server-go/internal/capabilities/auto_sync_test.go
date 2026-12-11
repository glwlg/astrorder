package capabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/agentskill"
	"astrorder.dev/app-server/internal/capabilities/officialskills"
	"astrorder.dev/app-server/internal/envtarget"
	"astrorder.dev/app-server/internal/envtarget/envtargettest"
)

type multiTargetOpener struct {
	targets []envtarget.Target
	envs    map[string]envtarget.Env
	errs    map[string]error
}

func (m *multiTargetOpener) List(context.Context) ([]envtarget.Target, error) {
	return m.targets, nil
}

func (m *multiTargetOpener) Open(_ context.Context, id string) (envtarget.Env, error) {
	if err, ok := m.errs[id]; ok {
		return nil, err
	}
	env, ok := m.envs[id]
	if !ok {
		return nil, envtarget.Errorf(404, "missing target %s", id)
	}
	return env, nil
}

func TestAutoSyncManagedSkillsUpgradesOfficialInstallsPluginsAndCleansDisabled(t *testing.T) {
	ctx := context.Background()
	env := envtargettest.New("ssh-wsl")
	env.Info.Name = "WSL"
	env.Info.ConnectionID = "ssh-wsl"
	env.Shell_ = func(script string, _ []byte, _ []string, _ *envtargettest.Env) (envtarget.Result, error) {
		return envtarget.Result{Code: 0}, nil
	}
	sharedBin := path.Join(env.P.Grok, "bin", "astrorder-agent")
	env.Bins[sharedBin] = sharedBin
	env.Run_ = func(cmd envtarget.Command, _ *envtargettest.Env) (envtarget.Result, error) {
		if strings.Contains(cmd.Name, "astrorder-agent") && len(cmd.Args) == 1 && cmd.Args[0] == "--help" {
			return envtarget.Result{Code: 0, Stdout: "astrorder-agent help"}, nil
		}
		return envtarget.Result{Code: 0}, nil
	}

	codexHome := env.P.Grok
	callerRaw := []byte(`{"agent_id":"grok-wsl","connection_id":"ssh-wsl","profile_name":"default","runtime":"grok"}` + "\n")
	env.Files[path.Join(codexHome, agentskill.CallerFile)] = callerRaw

	// Seed an outdated official skill (old SKILL.md + old astrorder-agent binary).
	oldMD := []byte("---\nname: astrorder-sessions\ndescription: old\n---\nold content\n")
	oldCLI := []byte("old-astrorder-agent-binary")
	sessDir := path.Join(codexHome, "skills", "astrorder-sessions")
	env.Files[path.Join(sessDir, "SKILL.md")] = oldMD
	env.Files[path.Join(sessDir, "scripts", "astrorder-agent")] = oldCLI
	oldManifest, _ := json.Marshal(officialManifest{
		CallerHash: payloadHash(callerRaw),
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Skill:      "astrorder-sessions",
		Agent:      "grok",
		Files: map[string]string{
			"SKILL.md":                payloadHash(oldMD),
			"scripts/astrorder-agent": payloadHash(oldCLI),
		},
	})
	env.Files[path.Join(sessDir, officialManifestFile)] = oldManifest

	// Seed an unmanaged user-authored namesake skill (no Astrorder manifest) that MUST NOT be overwritten.
	browserDir := path.Join(codexHome, "skills", "astrorder-browser")
	env.Files[path.Join(browserDir, "SKILL.md")] = []byte("user hand-edited skill")

	// Also add an unreachable offline SSH host to prove it never blocks reachable machines.
	opener := &multiTargetOpener{
		targets: []envtarget.Target{
			{ID: "ssh-offline", Name: "Offline", Kind: "ssh", ConnectionID: "ssh-offline"},
			{ID: "ssh-wsl", Name: "WSL", Kind: "ssh", ConnectionID: "ssh-wsl"},
		},
		envs: map[string]envtarget.Env{"ssh-wsl": env},
		errs: map[string]error{"ssh-offline": errors.New("ssh dial timeout")},
	}

	newCLI := []byte("new-astrorder-agent-binary-v2")
	enabledPlugins := []PluginSkill{
		{
			PluginID:    "gitlab-ci-viewer",
			Name:        "astrorder-gitlab-ci",
			DisplayName: "GitLab CI",
			Description: "Query GitLab CI",
			Content:     "---\nname: astrorder-gitlab-ci\ndescription: gitlab\n---\nCaller: {{CALLER_CONFIG_PATH}}\n",
		},
	}

	svc := New(opener)
	svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
		return "astrorder-agent", newCLI, nil
	}
	svc.SetPluginSkillProvider(PluginSkillProviderFunc(func(context.Context) []PluginSkill {
		return enabledPlugins
	}))

	// Pass 1: upgrades astrorder-sessions, installs astrorder-gitlab-ci, skips offline host & user-edited browser skill.
	rep1 := svc.AutoSyncManagedSkills(ctx)
	if rep1.MachinesChecked != 1 || rep1.MachinesSkipped != 1 {
		t.Fatalf("unexpected machine counts: %+v", rep1)
	}
	if len(rep1.SkillsUpdated) != 2 || rep1.SkillsUpdated[0] != "ssh-wsl/grok/astrorder-sessions" || rep1.SkillsUpdated[1] != "ssh-wsl/grok/shared-cli" {
		t.Fatalf("expected astrorder-sessions and shared-cli updated, got %+v", rep1)
	}
	if len(rep1.SkillsInstalled) != 1 || rep1.SkillsInstalled[0] != "ssh-wsl/grok/astrorder-gitlab-ci" {
		t.Fatalf("expected astrorder-gitlab-ci installed, got %+v", rep1)
	}
	if string(env.Files[sharedBin]) != string(newCLI) {
		t.Fatalf("expected single shared <home>/bin/astrorder-agent upgraded")
	}
	if _, dup := env.Files[path.Join(sessDir, "scripts", "astrorder-agent")]; dup {
		t.Fatalf("expected legacy per-skill binary removed from astrorder-sessions")
	}
	sessSkill, _ := officialskills.GetOfficialSkill("astrorder-sessions")
	if string(env.Files[path.Join(sessDir, "SKILL.md")]) != string(renderLooseSkillMD(sessSkill.Content, codexHome, "astrorder-agent")) {
		t.Fatalf("expected astrorder-sessions SKILL.md upgraded to reference shared CLI")
	}
	if string(env.Files[path.Join(browserDir, "SKILL.md")]) != "user hand-edited skill" {
		t.Fatalf("user-edited SKILL.md must NEVER be overwritten")
	}
	glDir := path.Join(codexHome, "skills", "astrorder-gitlab-ci")
	if !strings.Contains(string(env.Files[path.Join(glDir, "SKILL.md")]), path.Join(codexHome, "astrorder-caller.json")) {
		t.Fatalf("expected placeholder rendered in plugin SKILL.md, got %q", string(env.Files[path.Join(glDir, "SKILL.md")]))
	}
	if _, dup := env.Files[path.Join(glDir, "scripts", "astrorder-agent")]; dup {
		t.Fatalf("plugin skill should share <home>/bin CLI instead of duplicating per-skill binary")
	}
	// Verify static astrorder-caller.json was mirrored into both synced skill directories.
	for _, skillDir := range []string{sessDir, glDir} {
		mirrored, ok := env.Files[path.Join(skillDir, agentskill.CallerFile)]
		if !ok {
			t.Fatalf("expected mirrored %s in %s", agentskill.CallerFile, skillDir)
		}
		if !bytes.Equal(mirrored, callerRaw) {
			t.Fatalf("mirrored caller config in %s differs from home caller config", skillDir)
		}
		var m managedSkillManifest
		if err := json.Unmarshal(env.Files[path.Join(skillDir, officialManifestFile)], &m); err != nil {
			t.Fatalf("unmarshal manifest in %s: %v", skillDir, err)
		}
		if m.Files[agentskill.CallerFile] != payloadHash(callerRaw) {
			t.Fatalf("manifest missing caller mirror hash in %s: %+v", skillDir, m.Files)
		}
	}

	// Pass 2 (idempotency): zero updates/installs, both unchanged!
	rep2 := svc.AutoSyncManagedSkills(ctx)
	if len(rep2.SkillsUpdated) != 0 || len(rep2.SkillsInstalled) != 0 || len(rep2.SkillsRemoved) != 0 || rep2.SkillsUnchanged != 2 {
		t.Fatalf("expected idempotent no-op pass, got %+v", rep2)
	}

	// Verify Summary rolls installed plugin skill into InstalledAgents instead of duplicating.
	summary, err := svc.Summary(ctx, "ssh-wsl", "all")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	pluginMatches := 0
	for _, sk := range summary.Skills {
		if sk.Name == "astrorder-gitlab-ci" {
			pluginMatches++
			if sk.Source != "plugin" || len(sk.InstalledAgents) != 1 || sk.InstalledAgents[0] != "grok" {
				t.Fatalf("unexpected plugin skill summary entry: %+v", sk)
			}
		}
	}
	if pluginMatches != 1 {
		t.Fatalf("expected exactly 1 merged plugin skill entry, got %d", pluginMatches)
	}

	// Pass 3: disable the plugin -> auto-removes unmodified plugin skill directory cleanly!
	enabledPlugins = nil
	rep3 := svc.AutoSyncManagedSkills(ctx)
	if len(rep3.SkillsRemoved) != 1 || rep3.SkillsRemoved[0] != "ssh-wsl/grok/astrorder-gitlab-ci" {
		t.Fatalf("expected disabled plugin skill removed, got %+v", rep3)
	}
	if _, stillThere := env.Files[path.Join(glDir, "SKILL.md")]; stillThere {
		t.Fatalf("expected plugin skill files deleted on disable")
	}
	if _, stillThere := env.Files[path.Join(glDir, agentskill.CallerFile)]; stillThere {
		t.Fatalf("expected mirrored caller config removed on disable")
	}
}

func TestAutoSyncDetectsAndRepairsTruncatedBinaryEvenWhenManifestMatches(t *testing.T) {
	ctx := context.Background()
	env := envtargettest.New("ssh-wsl")
	env.Info.Name = "WSL"
	env.Info.ConnectionID = "ssh-wsl"
	env.Shell_ = func(string, []byte, []string, *envtargettest.Env) (envtarget.Result, error) {
		return envtarget.Result{Code: 0}, nil
	}

	agyHome := env.P.Grok
	callerRaw := []byte(`{"agent_id":"grok-wsl","connection_id":"ssh-wsl","profile_name":"default","runtime":"grok"}` + "\n")
	env.Files[path.Join(agyHome, agentskill.CallerFile)] = callerRaw

	fullCLI := bytes.Repeat([]byte("ELF-VALID-CLI-PAYLOAD-"), 512)
	truncatedCLI := fullCLI[:128] // partial/corrupted upload!

	sessSkill, _ := officialskills.GetOfficialSkill("astrorder-sessions")
	renderedSessMD := renderLooseSkillMD(sessSkill.Content, agyHome, "astrorder-agent")
	sessDir := path.Join(agyHome, "skills", "astrorder-sessions")
	sharedBin := path.Join(agyHome, "bin", "astrorder-agent")
	env.Bins[sharedBin] = sharedBin

	pluginSkill := PluginSkill{
		PluginID: "gitlab-ci-viewer",
		Name:     "astrorder-gitlab-ci",
		Content:  "---\nname: astrorder-gitlab-ci\ndescription: gitlab\n---\nCaller: {{CALLER_CONFIG_PATH}}\n",
	}
	renderedPluginMD := renderLooseSkillMD(pluginSkill.Content, agyHome, "astrorder-agent")
	pluginDir := path.Join(agyHome, "skills", pluginSkill.Name)

	env.Run_ = func(cmd envtarget.Command, e *envtargettest.Env) (envtarget.Result, error) {
		// Truncated binary crashes with SIGSEGV (exit 139); full binary exits 0!
		if data := e.Files[cmd.Name]; len(data) != len(fullCLI) {
			return envtarget.Result{Code: 139, Stderr: "segmentation fault"}, nil
		}
		return envtarget.Result{Code: 0, Stdout: "astrorder-agent help"}, nil
	}

	// Seed shared CLI manifest claiming fullCLI while actual file on disk is truncated!
	env.Files[sharedBin] = append([]byte(nil), truncatedCLI...)
	sharedManifestBytes, _ := json.Marshal(sharedCLIManifest{
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Agent:      "grok",
		CallerHash: payloadHash(callerRaw),
		BinName:    "astrorder-agent",
		SHA256:     payloadHash(fullCLI),
		Size:       int64(len(fullCLI)),
	})
	env.Files[path.Join(agyHome, "bin", sharedCLIManifestFile)] = sharedManifestBytes

	for _, item := range []struct {
		dir      string
		skill    string
		pluginID string
		md       []byte
	}{
		{sessDir, "astrorder-sessions", "", renderedSessMD},
		{pluginDir, pluginSkill.Name, pluginSkill.PluginID, renderedPluginMD},
	} {
		env.Files[path.Join(item.dir, "SKILL.md")] = item.md
		env.Files[path.Join(item.dir, agentskill.CallerFile)] = callerRaw
		manifestBytes, _ := json.Marshal(managedSkillManifest{
			CallerHash: payloadHash(callerRaw),
			Owner:      officialManifestOwner,
			Version:    officialManifestVersion,
			Skill:      item.skill,
			Agent:      "grok",
			PluginID:   item.pluginID,
			Files: map[string]string{
				"SKILL.md":            payloadHash(item.md),
				agentskill.CallerFile: payloadHash(callerRaw),
			},
			FileSizes: map[string]int64{
				"SKILL.md":            int64(len(item.md)),
				agentskill.CallerFile: int64(len(callerRaw)),
			},
		})
		env.Files[path.Join(item.dir, officialManifestFile)] = manifestBytes
	}

	svc := New(&multiTargetOpener{
		targets: []envtarget.Target{{ID: "ssh-wsl", Name: "WSL", Kind: "ssh", ConnectionID: "ssh-wsl"}},
		envs:    map[string]envtarget.Env{"ssh-wsl": env},
	})
	svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
		return "astrorder-agent", fullCLI, nil
	}
	svc.SetPluginSkillProvider(PluginSkillProviderFunc(func(context.Context) []PluginSkill {
		return []PluginSkill{pluginSkill}
	}))

	rep := svc.AutoSyncManagedSkills(ctx)
	if len(rep.Errors) != 0 {
		t.Fatalf("unexpected auto-sync errors: %+v", rep.Errors)
	}
	if len(rep.SkillsUpdated) != 1 || rep.SkillsUpdated[0] != "ssh-wsl/grok/shared-cli" {
		t.Fatalf("expected truncated shared CLI repaired once, got %+v", rep)
	}
	if !bytes.Equal(env.Files[sharedBin], fullCLI) {
		t.Fatalf("shared CLI binary not repaired: len=%d want=%d", len(env.Files[sharedBin]), len(fullCLI))
	}

	// Next pass must be a clean idempotent no-op.
	rep2 := svc.AutoSyncManagedSkills(ctx)
	if len(rep2.SkillsUpdated) != 0 || rep2.SkillsUnchanged != 2 || len(rep2.Errors) != 0 {
		t.Fatalf("expected idempotent pass after repair, got %+v", rep2)
	}
}

type faultyWriteEnv struct {
	*envtargettest.Env
	onWrite func(ctx context.Context, name string, data []byte, mode fs.FileMode) error
}

func (f *faultyWriteEnv) Write(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
	if f.onWrite != nil {
		return f.onWrite(ctx, name, data, mode)
	}
	return f.Env.Write(ctx, name, data, mode)
}

func TestAutoSyncAtomicWriteFailureLeavesExistingBinaryIntact(t *testing.T) {
	ctx := context.Background()
	oldCLI := []byte("healthy-existing-astrorder-agent-v1-complete")
	newCLI := []byte("brand-new-astrorder-agent-v2-complete-payload")

	setup := func(t *testing.T) (*envtargettest.Env, string, string, []byte) {
		t.Helper()
		env := localEnv("local")
		agyHome := env.P.Antigravity
		callerRaw := []byte(`{"agent_id":"agy-local","connection_id":"local","profile_name":"default","runtime":"antigravity"}` + "\n")
		env.Files[path.Join(agyHome, agentskill.CallerFile)] = callerRaw

		sessSkill, _ := officialskills.GetOfficialSkill("astrorder-sessions")
		renderedMD := officialskills.RenderOfficialSkill(*sessSkill, agyHome)
		sessDir := path.Join(agyHome, "skills", "astrorder-sessions")
		sessBin := path.Join(sessDir, "scripts", "astrorder-agent")
		env.Bins[sessBin] = sessBin
		env.Run_ = func(cmd envtarget.Command, _ *envtargettest.Env) (envtarget.Result, error) {
			return envtarget.Result{Code: 0, Stdout: "help"}, nil
		}

		env.Files[path.Join(sessDir, "SKILL.md")] = renderedMD
		env.Files[path.Join(sessDir, agentskill.CallerFile)] = callerRaw
		env.Files[sessBin] = append([]byte(nil), oldCLI...)
		oldManifest, _ := json.Marshal(managedSkillManifest{
			CallerHash: payloadHash(callerRaw),
			Owner:      officialManifestOwner,
			Version:    officialManifestVersion,
			Skill:      "astrorder-sessions",
			Agent:      "antigravity",
			Files: map[string]string{
				"SKILL.md":                payloadHash(renderedMD),
				agentskill.CallerFile:     payloadHash(callerRaw),
				"scripts/astrorder-agent": payloadHash(oldCLI),
			},
			FileSizes: map[string]int64{
				"SKILL.md":                int64(len(renderedMD)),
				agentskill.CallerFile:     int64(len(callerRaw)),
				"scripts/astrorder-agent": int64(len(oldCLI)),
			},
		})
		env.Files[path.Join(sessDir, officialManifestFile)] = oldManifest
		return env, sessDir, sessBin, oldManifest
	}

	t.Run("truncated temp file write rejected before rename leaves old binary intact", func(t *testing.T) {
		base, sessDir, sessBin, oldManifest := setup(t)
		wrapped := &faultyWriteEnv{
			Env: base,
			onWrite: func(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
				if strings.Contains(name, ".astrorder-agent.astrorder-tmp-") {
					// Simulate short/truncated write into temp file.
					return base.Write(ctx, name, data[:10], mode)
				}
				return base.Write(ctx, name, data, mode)
			},
		}
		svc := New(&multiTargetOpener{
			targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
			envs:    map[string]envtarget.Env{"local": wrapped},
		})
		svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
			return "astrorder-agent", newCLI, nil
		}

		rep := svc.AutoSyncManagedSkills(ctx)
		if len(rep.SkillsUpdated) != 0 || len(rep.Errors) == 0 {
			t.Fatalf("expected atomic write verification error, got %+v", rep)
		}
		if !bytes.Equal(base.Files[sessBin], oldCLI) {
			t.Fatalf("old binary was corrupted/overwritten! got %q want %q", string(base.Files[sessBin]), string(oldCLI))
		}
		if !bytes.Equal(base.Files[path.Join(sessDir, officialManifestFile)], oldManifest) {
			t.Fatalf("manifest should remain unchanged after failed binary write")
		}
		for k := range base.Files {
			if strings.Contains(k, ".astrorder-tmp-") {
				t.Fatalf("leftover temp file not cleaned up: %s", k)
			}
		}
	})

	t.Run("corrupted same-size temp file rejected by SHA256 before rename", func(t *testing.T) {
		base, _, sessBin, _ := setup(t)
		wrapped := &faultyWriteEnv{
			Env: base,
			onWrite: func(ctx context.Context, name string, data []byte, mode fs.FileMode) error {
				if strings.Contains(name, ".astrorder-agent.astrorder-tmp-") {
					corrupted := append([]byte(nil), data...)
					corrupted[len(corrupted)-1] ^= 0xff
					return base.Write(ctx, name, corrupted, mode)
				}
				return base.Write(ctx, name, data, mode)
			},
		}
		svc := New(&multiTargetOpener{
			targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
			envs:    map[string]envtarget.Env{"local": wrapped},
		})
		svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
			return "astrorder-agent", newCLI, nil
		}

		rep := svc.AutoSyncManagedSkills(ctx)
		if len(rep.SkillsUpdated) != 0 || len(rep.Errors) == 0 {
			t.Fatalf("expected sha256 verification error, got %+v", rep)
		}
		if !bytes.Equal(base.Files[sessBin], oldCLI) {
			t.Fatalf("old binary was modified on corrupted temp write")
		}
	})

	t.Run("post-write exec verification failure rolls back to previous binary", func(t *testing.T) {
		base, sessDir, sessBin, oldManifest := setup(t)
		base.Run_ = func(cmd envtarget.Command, _ *envtargettest.Env) (envtarget.Result, error) {
			return envtarget.Result{Code: 139, Stderr: "SIGSEGV"}, nil
		}
		svc := New(&multiTargetOpener{
			targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
			envs:    map[string]envtarget.Env{"local": base},
		})
		svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
			return "astrorder-agent", newCLI, nil
		}

		rep := svc.AutoSyncManagedSkills(ctx)
		if len(rep.SkillsUpdated) != 0 || len(rep.Errors) == 0 {
			t.Fatalf("expected --help failure to abort sync, got %+v", rep)
		}
		if !bytes.Equal(base.Files[sessBin], oldCLI) {
			t.Fatalf("rollback failed to restore old binary: got %q want %q", string(base.Files[sessBin]), string(oldCLI))
		}
		if !bytes.Equal(base.Files[path.Join(sessDir, officialManifestFile)], oldManifest) {
			t.Fatalf("manifest was unexpectedly altered on exec probe failure")
		}
	})
}

func TestAutoSyncMirrorsStaticCallerConfigAndRejectsSessionID(t *testing.T) {
	ctx := context.Background()

	t.Run("re-mirrors missing or corrupted skill caller config without overwriting SKILL.md", func(t *testing.T) {
		env := localEnv("local")
		agyHome := env.P.Grok
		callerRaw := []byte(`{"agent_id":"grok-local","connection_id":"local","profile_name":"default","runtime":"grok"}` + "\n")
		env.Files[path.Join(agyHome, agentskill.CallerFile)] = callerRaw

		cliBytes := []byte("valid-cli-binary")
		sessSkill, _ := officialskills.GetOfficialSkill("astrorder-sessions")
		renderedMD := renderLooseSkillMD(sessSkill.Content, agyHome, "astrorder-agent")
		sessDir := path.Join(agyHome, "skills", "astrorder-sessions")
		sharedBin := path.Join(agyHome, "bin", "astrorder-agent")
		env.Bins[sharedBin] = sharedBin
		env.Run_ = func(envtarget.Command, *envtargettest.Env) (envtarget.Result, error) {
			return envtarget.Result{Code: 0}, nil
		}
		env.Files[path.Join(sessDir, "SKILL.md")] = renderedMD
		env.Files[sharedBin] = cliBytes
		sharedManifestBytes, _ := json.Marshal(sharedCLIManifest{
			Owner:      officialManifestOwner,
			Version:    officialManifestVersion,
			Agent:      "grok",
			CallerHash: payloadHash(callerRaw),
			BinName:    "astrorder-agent",
			SHA256:     payloadHash(cliBytes),
			Size:       int64(len(cliBytes)),
		})
		env.Files[path.Join(agyHome, "bin", sharedCLIManifestFile)] = sharedManifestBytes
		// Manifest has SKILL.md matching, but NO astrorder-caller.json yet.
		manifestBytes, _ := json.Marshal(officialManifest{
			CallerHash: payloadHash(callerRaw),
			Owner:      officialManifestOwner,
			Version:    officialManifestVersion,
			Skill:      "astrorder-sessions",
			Agent:      "grok",
			Files: map[string]string{
				"SKILL.md": payloadHash(renderedMD),
			},
		})
		env.Files[path.Join(sessDir, officialManifestFile)] = manifestBytes

		svc := New(&multiTargetOpener{
			targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
			envs:    map[string]envtarget.Env{"local": env},
		})
		svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
			return "astrorder-agent", cliBytes, nil
		}

		rep := svc.AutoSyncManagedSkills(ctx)
		if len(rep.Errors) != 0 || len(rep.SkillsUpdated) != 1 {
			t.Fatalf("expected caller mirror update, got %+v", rep)
		}
		mirrored := env.Files[path.Join(sessDir, agentskill.CallerFile)]
		if !bytes.Equal(mirrored, callerRaw) {
			t.Fatalf("caller mirror mismatch: got %q want %q", string(mirrored), string(callerRaw))
		}
		// Deleting the mirrored caller config is automatically healed on next pass.
		delete(env.Files, path.Join(sessDir, agentskill.CallerFile))
		rep2 := svc.AutoSyncManagedSkills(ctx)
		if len(rep2.Errors) != 0 || len(rep2.SkillsUpdated) != 1 {
			t.Fatalf("expected deleted caller mirror healed, got %+v", rep2)
		}
		if !bytes.Equal(env.Files[path.Join(sessDir, agentskill.CallerFile)], callerRaw) {
			t.Fatalf("deleted caller mirror not restored")
		}
	})

	t.Run("home caller config containing session_id is rejected and never mirrored", func(t *testing.T) {
		env := localEnv("local")
		agyHome := env.P.Antigravity
		badCaller := []byte(`{"agent_id":"agy-local","connection_id":"local","profile_name":"default","runtime":"antigravity","session_id":"forbidden"}` + "\n")
		env.Files[path.Join(agyHome, agentskill.CallerFile)] = badCaller

		svc := New(&multiTargetOpener{
			targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
			envs:    map[string]envtarget.Env{"local": env},
		})
		svc.SetPluginSkillProvider(PluginSkillProviderFunc(func(context.Context) []PluginSkill {
			return []PluginSkill{{PluginID: "p1", Name: "astrorder-demo", Content: "---\nname: astrorder-demo\n---\nhi\n"}}
		}))
		rep := svc.AutoSyncManagedSkills(ctx)
		if len(rep.SkillsInstalled) != 0 || len(rep.SkillsUpdated) != 0 {
			t.Fatalf("expected invalid caller binding with session_id to be skipped, got %+v", rep)
		}
		if _, exists := env.Files[path.Join(agyHome, "skills", "astrorder-demo", agentskill.CallerFile)]; exists {
			t.Fatalf("caller config with session_id must never be mirrored")
		}
	})
}

// realPOSIXRemoteEnv wraps a real temporary directory as a remote SSH/WSL env
// backed by real /bin/sh so remoteAtomicWriteScript and remoteProbeFileScript
// are exercised end-to-end.
type realPOSIXRemoteEnv struct {
	target envtarget.Target
	paths  envtarget.Paths
}

func (e *realPOSIXRemoteEnv) Target() envtarget.Target                   { return e.target }
func (e *realPOSIXRemoteEnv) IsLocal() bool                              { return false }
func (e *realPOSIXRemoteEnv) Paths(context.Context) (envtarget.Paths, error) { return e.paths, nil }
func (e *realPOSIXRemoteEnv) Read(_ context.Context, name string) ([]byte, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, envtarget.ErrNotExist
	}
	return data, err
}
func (e *realPOSIXRemoteEnv) Write(_ context.Context, name string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return err
	}
	return os.WriteFile(name, data, mode)
}
func (e *realPOSIXRemoteEnv) Remove(_ context.Context, name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
func (e *realPOSIXRemoteEnv) RemoveAll(_ context.Context, name string) error {
	return os.RemoveAll(name)
}
func (e *realPOSIXRemoteEnv) IsDir(_ context.Context, name string) bool {
	st, err := os.Stat(name)
	return err == nil && st.IsDir()
}
func (e *realPOSIXRemoteEnv) Rename(_ context.Context, from, to string) error {
	return os.Rename(from, to)
}
func (e *realPOSIXRemoteEnv) ListDir(_ context.Context, dir string) ([]envtarget.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]envtarget.DirEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, envtarget.DirEntry{Name: entry.Name(), Dir: entry.IsDir()})
	}
	return out, nil
}
func (e *realPOSIXRemoteEnv) ReadMany(ctx context.Context, names []string) (map[string][]byte, error) {
	out := map[string][]byte{}
	for _, n := range names {
		if d, err := e.Read(ctx, n); err == nil {
			out[n] = d
		}
	}
	return out, nil
}
func (e *realPOSIXRemoteEnv) Which(_ context.Context, name string) (string, bool) { return name, true }
func (e *realPOSIXRemoteEnv) PackDir(context.Context, string) ([]byte, error)     { return nil, nil }
func (e *realPOSIXRemoteEnv) UnpackDir(context.Context, string, string, []byte) error {
	return nil
}
func (e *realPOSIXRemoteEnv) Find(context.Context, []string, string, int, int) ([]envtarget.Found, error) {
	return nil, nil
}
func (e *realPOSIXRemoteEnv) Shell(ctx context.Context, script string, stdin []byte, args ...string) (envtarget.Result, error) {
	cmdArgs := append([]string{"-c", script, "sh"}, args...)
	cmd := exec.CommandContext(ctx, "/bin/sh", cmdArgs...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return envtarget.Result{}, err
	}
	return envtarget.Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}, nil
}
func (e *realPOSIXRemoteEnv) Run(ctx context.Context, command envtarget.Command) (envtarget.Result, error) {
	cmd := exec.CommandContext(ctx, command.Name, command.Args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return envtarget.Result{}, err
	}
	return envtarget.Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}, nil
}

func TestAutoSyncRemotePOSIXShellAtomicWriteAndProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX /bin/sh remote test runs on Unix")
	}
	ctx := context.Background()
	root := filepath.ToSlash(t.TempDir())
	agyHome := path.Join(root, ".grok")
	env := &realPOSIXRemoteEnv{
		target: envtarget.Target{ID: "ssh-wsl", Kind: "ssh", Name: "WSL", ConnectionID: "ssh-wsl"},
		paths: envtarget.Paths{
			Home: root,
			Grok: agyHome,
		},
	}

	// Build a genuine tiny executable script that exits 0 on --help.
	fullCLI := []byte("#!/bin/sh\n# padding " + strings.Repeat("A", 4096) + "\nexit 0\n")
	existingGood := []byte("#!/bin/sh\necho keep-me\nexit 0\n")

	// 1. Direct verification of remoteAtomicWriteScript rejecting truncated stream & wrong SHA256.
	binTarget := path.Join(agyHome, "bin", "astrorder-agent")
	if err := os.MkdirAll(filepath.Dir(binTarget), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binTarget, existingGood, 0755); err != nil {
		t.Fatal(err)
	}

	// Truncated stdin (200 bytes) while expecting len(fullCLI): must exit 13 and keep existingGood!
	res, err := env.Shell(ctx, remoteAtomicWriteScript, fullCLI[:200], binTarget, "0755", strconv.Itoa(len(fullCLI)), payloadHash(fullCLI))
	if err != nil || res.Code != 13 {
		t.Fatalf("expected remote size mismatch exit 13, got code=%d err=%v stderr=%q", res.Code, err, res.Stderr)
	}
	if got, _ := os.ReadFile(binTarget); !bytes.Equal(got, existingGood) {
		t.Fatalf("existing binary was altered after truncated remote write!")
	}

	// Wrong SHA256 with matching size: must exit 14 and keep existingGood!
	badSHA := strings.Repeat("0", 64)
	res, err = env.Shell(ctx, remoteAtomicWriteScript, fullCLI, binTarget, "0755", strconv.Itoa(len(fullCLI)), badSHA)
	if err != nil || res.Code != 14 {
		t.Fatalf("expected remote sha256 mismatch exit 14, got code=%d err=%v stderr=%q", res.Code, err, res.Stderr)
	}
	if got, _ := os.ReadFile(binTarget); !bytes.Equal(got, existingGood) {
		t.Fatalf("existing binary was altered after sha256 mismatch!")
	}
	// Verify no temp files left behind.
	entries, _ := os.ReadDir(filepath.Dir(binTarget))
	if len(entries) != 1 || entries[0].Name() != "astrorder-agent" {
		t.Fatalf("leftover remote temp files: %v", entries)
	}

	// 2. End-to-end AutoSyncManagedSkills over real POSIX sh:
	//    Seed a truncated shared CLI binary on disk while manifest still has fullCLI hash -> must auto-repair!
	callerRaw := []byte(`{"agent_id":"grok-wsl","connection_id":"ssh-wsl","profile_name":"default","runtime":"grok"}` + "\n")
	if err := os.WriteFile(path.Join(agyHome, agentskill.CallerFile), callerRaw, 0600); err != nil {
		t.Fatal(err)
	}
	sessSkill, _ := officialskills.GetOfficialSkill("astrorder-sessions")
	renderedMD := renderLooseSkillMD(sessSkill.Content, agyHome, "astrorder-agent")
	sessDir := path.Join(agyHome, "skills", "astrorder-sessions")
	if err := os.MkdirAll(sessDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(sessDir, "SKILL.md"), renderedMD, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binTarget, fullCLI[:128], 0755); err != nil {
		t.Fatal(err)
	}
	sharedManifestBytes, _ := json.Marshal(sharedCLIManifest{
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Agent:      "grok",
		CallerHash: payloadHash(callerRaw),
		BinName:    "astrorder-agent",
		SHA256:     payloadHash(fullCLI),
		Size:       int64(len(fullCLI)),
	})
	if err := os.WriteFile(path.Join(agyHome, "bin", sharedCLIManifestFile), sharedManifestBytes, 0644); err != nil {
		t.Fatal(err)
	}
	manifestBytes, _ := json.Marshal(managedSkillManifest{
		CallerHash: payloadHash(callerRaw),
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Skill:      "astrorder-sessions",
		Agent:      "grok",
		Files: map[string]string{
			"SKILL.md": payloadHash(renderedMD),
		},
		FileSizes: map[string]int64{
			"SKILL.md": int64(len(renderedMD)),
		},
	})
	if err := os.WriteFile(path.Join(sessDir, officialManifestFile), manifestBytes, 0644); err != nil {
		t.Fatal(err)
	}

	svc := New(&multiTargetOpener{
		targets: []envtarget.Target{env.target},
		envs:    map[string]envtarget.Env{env.target.ID: env},
	})
	svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
		return "astrorder-agent", fullCLI, nil
	}

	rep := svc.AutoSyncManagedSkills(ctx)
	if len(rep.Errors) != 0 || len(rep.SkillsUpdated) != 2 {
		t.Fatalf("expected remote truncated shared binary + caller mirror auto-repaired, got %+v", rep)
	}
	gotBin, err := os.ReadFile(binTarget)
	if err != nil || !bytes.Equal(gotBin, fullCLI) {
		t.Fatalf("remote binary not repaired: len=%d err=%v", len(gotBin), err)
	}
	st, err := os.Stat(binTarget)
	if err != nil || st.Mode().Perm()&0111 == 0 {
		t.Fatalf("repaired remote binary missing +x permission: mode=%v err=%v", st.Mode(), err)
	}
	mirroredCaller, err := os.ReadFile(path.Join(sessDir, agentskill.CallerFile))
	if err != nil || !bytes.Equal(mirroredCaller, callerRaw) {
		t.Fatalf("mirrored caller config missing or mismatched: err=%v", err)
	}

	// 3. Losing +x permission (chmod 0644) must also be detected by remoteProbeFileScript and repaired!
	if err := os.Chmod(binTarget, 0644); err != nil {
		t.Fatal(err)
	}
	repChmod := svc.AutoSyncManagedSkills(ctx)
	if len(repChmod.Errors) != 0 || len(repChmod.SkillsUpdated) != 1 || repChmod.SkillsUpdated[0] != "ssh-wsl/grok/shared-cli" {
		t.Fatalf("expected non-executable remote shared binary to be repaired, got %+v", repChmod)
	}
	st, err = os.Stat(binTarget)
	if err != nil || st.Mode().Perm()&0111 == 0 {
		t.Fatalf("repaired remote binary still lacks +x: mode=%v err=%v", st.Mode(), err)
	}
}

func TestAutoSyncMigratesLegacyAstrorderAgentToAOA(t *testing.T) {
	ctx := context.Background()
	env := envtargettest.New("local")
	env.Info.Name = "Local"
	env.Info.ConnectionID = "local"
	env.Shell_ = func(string, []byte, []string, *envtargettest.Env) (envtarget.Result, error) {
		return envtarget.Result{Code: 0}, nil
	}
	codexHome := env.P.Grok
	callerRaw := []byte(`{"agent_id":"grok-local","connection_id":"local","profile_name":"default","runtime":"grok"}` + "\n")
	env.Files[path.Join(codexHome, agentskill.CallerFile)] = callerRaw

	sessDir := path.Join(codexHome, "skills", "astrorder-sessions")
	oldMD := []byte("legacy SKILL.md referencing astrorder-agent")
	oldCLI := []byte("legacy-astrorder-agent-v1")
	env.Files[path.Join(sessDir, "SKILL.md")] = oldMD
	env.Files[path.Join(sessDir, "scripts", "astrorder-agent")] = oldCLI
	manifestBytes, _ := json.Marshal(officialManifest{
		CallerHash: payloadHash(callerRaw),
		Owner:      officialManifestOwner,
		Version:    officialManifestVersion,
		Skill:      "astrorder-sessions",
		Agent:      "grok",
		Files: map[string]string{
			"SKILL.md":                payloadHash(oldMD),
			"scripts/astrorder-agent": payloadHash(oldCLI),
		},
	})
	env.Files[path.Join(sessDir, officialManifestFile)] = manifestBytes

	newAOA := []byte("new-aoa-binary-v2")
	aoaPath := path.Join(codexHome, "bin", "aoa")
	env.Bins[aoaPath] = aoaPath
	env.Run_ = func(cmd envtarget.Command, _ *envtargettest.Env) (envtarget.Result, error) {
		if cmd.Name == aoaPath && len(cmd.Args) == 1 && cmd.Args[0] == "--help" {
			return envtarget.Result{Code: 0, Stdout: "usage: aoa ..."}, nil
		}
		return envtarget.Result{Code: 1, Stderr: "unexpected: " + cmd.Name}, nil
	}

	opener := &multiTargetOpener{
		targets: []envtarget.Target{{ID: "local", Name: "Local", Kind: "local", ConnectionID: "local"}},
		envs:    map[string]envtarget.Env{"local": env},
	}
	svc := New(opener)
	svc.CLIBinary = func(context.Context, envtarget.Env) (string, []byte, error) {
		return "aoa", newAOA, nil
	}

	rep := svc.AutoSyncManagedSkills(ctx)
	if len(rep.Errors) != 0 || len(rep.SkillsUpdated) != 2 || rep.SkillsUpdated[0] != "local/grok/astrorder-sessions" || rep.SkillsUpdated[1] != "local/grok/shared-cli" {
		t.Fatalf("migration report = %+v", rep)
	}
	if got := env.Files[aoaPath]; !bytes.Equal(got, newAOA) {
		t.Fatalf("shared bin/aoa missing or wrong: %q", string(got))
	}
	if _, stillExists := env.Files[path.Join(sessDir, "scripts", "astrorder-agent")]; stillExists {
		t.Fatal("legacy scripts/astrorder-agent should be removed after migration to shared bin/aoa")
	}
	// Second pass must be a no-op
	rep2 := svc.AutoSyncManagedSkills(ctx)
	if len(rep2.SkillsUpdated) != 0 || rep2.SkillsUnchanged != 1 || len(rep2.Errors) != 0 {
		t.Fatalf("second pass should be unchanged, got %+v", rep2)
	}
}
