package lifecycle

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestEnsureDaemonConfigPreservesExistingConfig(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, "session-daemon.json")
	original := []byte("{\"runtimes\":[],\"model_config\":{\"home\":\"existing-user-home\"},\"journal\":{\"total_bytes\":123}}\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	actual, err := EnsureDaemonConfig(state, t.TempDir())
	if err != nil || actual != path {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, original) {
		t.Fatal("provision replaced existing daemon configuration", err)
	}
}

func TestEnsureDaemonConfigDiscoversNVMCLIWithBarePATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX nvm layout fixture")
	}
	fakeHome := t.TempDir()
	nvmBin := filepath.Join(fakeHome, ".nvm", "versions", "node", "v22.14.0", "bin")
	if err := os.MkdirAll(nvmBin, 0o755); err != nil {
		t.Fatal(err)
	}
	codexPath := filepath.Join(nvmBin, "codex")
	if err := os.WriteFile(codexPath, []byte("#!/bin/sh\necho codex 0.118.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", "/usr/bin:/bin")

	stateDir := t.TempDir()
	rootDir := t.TempDir()
	cfgPath, err := EnsureDaemonConfig(stateDir, rootDir)
	if err != nil {
		t.Fatalf("EnsureDaemonConfig error: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg daemonConfigJSON
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	var found string
	for _, rt := range cfg.Runtimes {
		if rt.Type == "codex" {
			found = rt.Executable
		}
	}
	if found != codexPath {
		t.Fatalf("expected codex executable %q, got %q (runtimes=%+v)", codexPath, found, cfg.Runtimes)
	}
}

func TestEnsureAllowedWorkspaceAddsNewRootAndPreservesOtherFields(t *testing.T) {
	stateDir := t.TempDir()
	existingRoot := t.TempDir()
	newProjectDir := t.TempDir()
	nestedChild := filepath.Join(newProjectDir, "sub")
	if err := os.MkdirAll(nestedChild, 0o755); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(stateDir, "session-daemon.json")
	original := map[string]any{
		"journal": map[string]any{"total_bytes": 123456},
		"model_config": map[string]any{
			"home": existingRoot,
		},
		"runtimes": []map[string]any{
			{"type": "pty", "allowed": []string{existingRoot}},
			{"type": "codex", "executable": "/usr/local/bin/codex", "workspace": existingRoot, "allowed": []string{existingRoot}, "agent_id": "local-codex"},
		},
	}
	raw, _ := json.MarshalIndent(original, "", "  ")
	if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	// First call for a directory outside existingRoot should update all runtimes.
	changed, err := EnsureAllowedWorkspace(stateDir, newProjectDir)
	if err != nil || !changed {
		t.Fatalf("EnsureAllowedWorkspace(newProjectDir) = (%v, %v), want (true, nil)", changed, err)
	}

	// Nested child of newProjectDir is already covered -> must be a no-op.
	changedAgain, err := EnsureAllowedWorkspace(stateDir, nestedChild)
	if err != nil || changedAgain {
		t.Fatalf("EnsureAllowedWorkspace(nestedChild) = (%v, %v), want (false, nil)", changedAgain, err)
	}

	// Verify journal field preserved and both runtimes include newProjectDir.
	updatedRaw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Journal  map[string]any      `json:"journal"`
		Runtimes []daemonRuntimeJSON `json:"runtimes"`
	}
	if err := json.Unmarshal(updatedRaw, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed.Journal["total_bytes"] != float64(123456) {
		t.Fatalf("expected journal field preserved, got %+v", parsed.Journal)
	}
	if len(parsed.Runtimes) != 2 {
		t.Fatalf("expected 2 runtimes, got %d", len(parsed.Runtimes))
	}
	for _, rt := range parsed.Runtimes {
		if len(rt.Allowed) != 2 {
			t.Fatalf("expected runtime %s to have 2 allowed roots, got %v", rt.Type, rt.Allowed)
		}
	}
}
