package connections

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type fakeHelperRunner struct {
	output []byte
	err    error
	conn   string
	args   []string
}

func (f *fakeHelperRunner) RunHelper(_ context.Context, connectionID string, args ...string) ([]byte, error) {
	f.conn, f.args = connectionID, args
	return f.output, f.err
}

func TestHookInstallerRunsInstallHooksOnRemoteAndToleratesShellNoise(t *testing.T) {
	runner := &fakeHelperRunner{output: []byte("Welcome to zsh\n{\"ok\":true,\"command\":\"/h observe --spool /s\",\"rewrite\":{\"files\":2,\"handlers\":20},\"trust\":{\"hooks\":10,\"trusted\":10,\"changed\":10}}\n")}
	installer := &NativeHookInstaller{Resolver: runner}
	result, err := installer.Install(context.Background(), map[string]any{"kind": "codex", "connection_id": "ssh-1"})
	if err != nil || !result.OK || result.Trust == nil || result.Trust.Trusted != 10 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if runner.conn != "ssh-1" || len(runner.args) != 1 || runner.args[0] != "install-hooks" {
		t.Fatalf("remote call = %q %v", runner.conn, runner.args)
	}
}

func TestHookInstallerRejectsNonCodexAndOldHelpers(t *testing.T) {
	installer := &NativeHookInstaller{Resolver: &fakeHelperRunner{output: []byte("astrorder-helper: --stdio is required\n")}}
	if _, err := installer.Install(context.Background(), map[string]any{"kind": "hermes", "connection_id": "ssh-1"}); err == nil {
		t.Fatal("only Codex agents have hooks to install")
	}
	_, err := installer.Install(context.Background(), map[string]any{"kind": "codex", "connection_id": "ssh-1"})
	if err == nil || !strings.Contains(err.Error(), "older") {
		t.Fatalf("an old helper without install-hooks must give a clear error, got %v", err)
	}
	failing := &NativeHookInstaller{Resolver: &fakeHelperRunner{err: errors.New("ssh down")}}
	if _, err := failing.Install(context.Background(), map[string]any{"kind": "codex", "connection_id": "ssh-1"}); err == nil {
		t.Fatal("transport failures must surface")
	}
}

func TestHookInstallerLocalNeedsHelperBinary(t *testing.T) {
	installer := &NativeHookInstaller{LocalHelper: "Z:/definitely/missing/astrorder-helper.exe"}
	if _, err := installer.Install(context.Background(), map[string]any{"kind": "codex"}); err == nil {
		t.Fatal("a missing local helper must be an explicit error, not hooks pointing at nothing")
	}
}

func TestNewNativeHookInstallerFallsBackToAstrorderctl(t *testing.T) {
	dir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	fakeApp := filepath.Join(dir, "astrorder-app"+ext)
	helperPath := filepath.Join(dir, "astrorder-helper"+ext)
	ctlPath := filepath.Join(dir, "astrorderctl"+ext)

	origExecutable := currentExecutable
	t.Cleanup(func() { currentExecutable = origExecutable })
	currentExecutable = func() (string, error) { return fakeApp, nil }

	// When neither exists, fall back to sibling astrorderctl and report an accurate missing error.
	installer := NewNativeHookInstaller(nil)
	if installer.LocalHelper != ctlPath {
		t.Fatalf("LocalHelper = %q, want fallback %q", installer.LocalHelper, ctlPath)
	}
	if _, err := installer.Install(context.Background(), map[string]any{"kind": "codex"}); err == nil || !strings.Contains(err.Error(), filepath.Base(ctlPath)) {
		t.Fatalf("expected error mentioning %s, got %v", filepath.Base(ctlPath), err)
	}

	// When only astrorderctl exists, fall back cleanly to astrorderctl.
	if err := os.WriteFile(ctlPath, []byte("ctl"), 0o755); err != nil {
		t.Fatal(err)
	}
	installer = NewNativeHookInstaller(nil)
	if installer.LocalHelper != ctlPath {
		t.Fatalf("LocalHelper = %q, want %q when astrorder-helper is absent", installer.LocalHelper, ctlPath)
	}

	// When astrorder-helper also exists, prefer astrorder-helper.
	if err := os.WriteFile(helperPath, []byte("helper"), 0o755); err != nil {
		t.Fatal(err)
	}
	installer = NewNativeHookInstaller(nil)
	if installer.LocalHelper != helperPath {
		t.Fatalf("LocalHelper = %q, want preferred %q when astrorder-helper exists", installer.LocalHelper, helperPath)
	}
}
