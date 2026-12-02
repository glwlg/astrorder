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
