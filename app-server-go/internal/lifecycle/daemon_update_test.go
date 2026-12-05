package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDaemonUpdateRejectsInvalidBinaryBeforeLifecycle(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "astrorder-sessiond.exe")
	if err := os.WriteFile(executable, []byte("existing daemon"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(executable+".new", []byte("not an executable"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := UpdateDaemonWithLifecycle(context.Background(), DaemonOptions{ExecutablePath: executable}, false)
	if err == nil || result.Updated {
		t.Fatalf("invalid candidate accepted: %+v err=%v", result, err)
	}
	body, err := os.ReadFile(executable)
	if err != nil || string(body) != "existing daemon" {
		t.Fatalf("invalid update changed existing executable: %v", err)
	}
}

func TestStageBundledDaemonLifecycle(t *testing.T) {
	dir := t.TempDir()
	bundled := filepath.Join(dir, "bundled", DaemonBinaryName())
	runtimeExe := filepath.Join(dir, "state", "runtime", "bin", DaemonBinaryName())
	if err := os.MkdirAll(filepath.Dir(bundled), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundled, []byte("daemon-v1"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Fresh install copies directly to runtimeExe without staging .new.
	staged, err := StageBundledDaemon(bundled, runtimeExe)
	if err != nil || staged {
		t.Fatalf("fresh stage = (%v, %v), want (false, nil)", staged, err)
	}
	if data, err := os.ReadFile(runtimeExe); err != nil || string(data) != "daemon-v1" {
		t.Fatalf("unexpected runtime daemon after fresh install: %q err=%v", data, err)
	}
	if _, err := os.Stat(runtimeExe + ".new"); !os.IsNotExist(err) {
		t.Fatalf("unexpected .new file on fresh install: %v", err)
	}

	// Identical bundled binary stages nothing.
	staged, err = StageBundledDaemon(bundled, runtimeExe)
	if err != nil || staged {
		t.Fatalf("identical stage = (%v, %v), want (false, nil)", staged, err)
	}

	// Upgraded bundled binary leaves live runtimeExe untouched and stages .new.
	if err := os.WriteFile(bundled, []byte("daemon-v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	staged, err = StageBundledDaemon(bundled, runtimeExe)
	if err != nil || !staged {
		t.Fatalf("upgrade stage = (%v, %v), want (true, nil)", staged, err)
	}
	if data, err := os.ReadFile(runtimeExe); err != nil || string(data) != "daemon-v1" {
		t.Fatalf("upgrade mutated live daemon executable: %q err=%v", data, err)
	}
	if data, err := os.ReadFile(runtimeExe + ".new"); err != nil || string(data) != "daemon-v2" {
		t.Fatalf("staged .new mismatch: %q err=%v", data, err)
	}
}

func TestPruneOldDaemonBackupsKeepsNewestTwo(t *testing.T) {
	dir := t.TempDir()
	prefix := "astrorder-sessiond.exe.backup-"
	base := time.Now().Add(-10 * time.Minute)
	names := []string{prefix + "1", prefix + "2", prefix + "3", prefix + "4"}
	for idx, name := range names {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("bak"), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := base.Add(time.Duration(idx) * time.Minute)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	keepPath := filepath.Join(dir, names[3])
	pruneOldDaemonBackups(dir, prefix, keepPath, 2)
	for _, removed := range names[:2] {
		if _, err := os.Stat(filepath.Join(dir, removed)); !os.IsNotExist(err) {
			t.Fatalf("expected old backup %s to be pruned", removed)
		}
	}
	for _, kept := range names[2:] {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Fatalf("expected recent backup %s to be preserved: %v", kept, err)
		}
	}
}

func TestEnsureDaemonConfigMigratesRemovedLegacyHelpersDir(t *testing.T) {
	stateDir := t.TempDir()
	rootDir := t.TempDir()
	legacyDir := filepath.Join(rootDir, "bin", "helpers")
	cfgPath := filepath.Join(stateDir, "session-daemon.json")
	initial := "{\n  \"runtimes\": [],\n  \"model_config\": {\n    \"home\": \"/tmp\",\n    \"helper_assets_dir\": \"" + filepath.ToSlash(legacyDir) + "\"\n  }\n}\n"
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	gotPath, err := EnsureDaemonConfig(stateDir, rootDir)
	if err != nil || gotPath != cfgPath {
		t.Fatalf("EnsureDaemonConfig = (%q, %v)", gotPath, err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(stateDir, "helpers")
	if !strings.Contains(string(raw), wantDir) && !strings.Contains(string(raw), strings.ReplaceAll(wantDir, `\`, `\\`)) {
		t.Fatalf("expected migrated helper_assets_dir %q in %s", wantDir, string(raw))
	}
}
