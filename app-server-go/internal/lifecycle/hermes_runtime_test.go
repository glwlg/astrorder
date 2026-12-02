package lifecycle

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestHermesRuntimeResolvesItsOwnInterpreter(t *testing.T) {
	root := t.TempDir()
	launcher := filepath.Join(root, "hermes")
	python := filepath.Join(root, "python")
	if runtime.GOOS == "windows" {
		launcher += ".exe"
		python += ".exe"
	}
	for _, path := range []string{launcher, python} {
		if err := os.WriteFile(path, []byte("private fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	wantPython := python
	if resolved, evalErr := filepath.EvalSymlinks(python); evalErr == nil {
		wantPython = resolved
	}
	var calls []string
	executable, args, err := resolveHermesRuntime(launcher, func(command string, arguments []string) ([]byte, error) {
		calls = append(calls, command+" "+strings.Join(arguments, " "))
		if command == launcher {
			return nil, errors.New("unsupported launcher flag")
		}
		if command != wantPython || len(arguments) < 2 || arguments[0] != "-I" {
			t.Fatalf("probe escaped Hermes interpreter: %s %v (want %s)", command, arguments, wantPython)
		}
		return json.Marshal([]string{wantPython, "-u", "-m", "tui_gateway.entry"})
	})
	if err != nil || executable != wantPython || !reflect.DeepEqual(args, []string{"-u", "-m", "tui_gateway.entry"}) {
		t.Fatalf("wrong Hermes stdio runtime: %q %v %v", executable, args, err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected launcher discovery and module probe, got %d", len(calls))
	}
}

func TestHermesRuntimeHonorsLauncherReportedInterpreter(t *testing.T) {
	root := t.TempDir()
	launcher, python := filepath.Join(root, "hermes"), filepath.Join(root, "managed-python")
	if err := os.WriteFile(python, []byte("private fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	argv := []string{python, "-I", "-c", "native Hermes bootstrap with spaces"}
	executable, arguments, err := resolveHermesRuntime(launcher, func(command string, args []string) ([]byte, error) {
		if command == launcher {
			if !reflect.DeepEqual(args, []string{"--print-runtime-command", "--module", "tui_gateway.entry"}) {
				t.Fatal("discovery did not select gateway module", args)
			}
			return json.Marshal(argv)
		}
		if command != python {
			t.Fatal("ignored launcher-reported interpreter")
		}
		return nil, nil
	})
	if err != nil || executable != python || !reflect.DeepEqual(arguments, argv[1:]) {
		t.Fatal("managed interpreter resolution failed", err)
	}
}

func TestHermesRuntimeUsesInstallationGeneratedBootstrap(t *testing.T) {
	root := t.TempDir()
	launcher := filepath.Join(root, "hermes")
	legacy := filepath.Join(root, "python")
	managed := filepath.Join(root, "managed-python")
	if runtime.GOOS == "windows" {
		legacy += ".exe"
	}
	for _, file := range []string{legacy, managed} {
		if err := os.WriteFile(file, []byte("private fixture"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	argv := []string{managed, "-I", "-c", "native installation bootstrap"}
	executable, args, err := resolveHermesRuntime(launcher, func(command string, arguments []string) ([]byte, error) {
		if command == launcher {
			return nil, errors.New("legacy launcher lacks introspection")
		}
		if command != legacy || !strings.Contains(strings.Join(arguments, " "), "runtime_command") {
			t.Fatal("missing native installation command discovery")
		}
		return json.Marshal(argv)
	})
	if err != nil || executable != managed || !reflect.DeepEqual(args, argv[1:]) {
		t.Fatal("legacy interpreter captured instead of native bootstrap", executable, args, err)
	}
}

func TestHermesRuntimeMissingGatewayIsExplicit(t *testing.T) {
	root := t.TempDir()
	launcher := filepath.Join(root, "hermes")
	python := filepath.Join(root, "python")
	if runtime.GOOS == "windows" {
		python += ".exe"
	}
	if err := os.WriteFile(python, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	_, _, err := resolveHermesRuntime(launcher, func(string, []string) ([]byte, error) { return nil, errors.New("gateway absent") })
	if err == nil || !strings.Contains(err.Error(), "Hermes") {
		t.Fatal("missing Hermes gateway silently accepted", err)
	}
}

func TestProbeHermesRuntimeMarksBrokenInstallationUnavailableWithStructuredWarning(t *testing.T) {
	root := t.TempDir()
	launcher := filepath.Join(root, "hermes")
	if err := os.WriteFile(launcher, []byte("broken fixture"), 0o700); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	st := ProbeHermesRuntime(launcher, func(string, []string) ([]byte, error) {
		return nil, errors.New("damaged hermes venv")
	}, logger)

	if st.Available {
		t.Fatalf("expected broken Hermes to be marked unavailable: %+v", st)
	}
	if st.Launcher != launcher || !strings.Contains(st.Reason, "Hermes") {
		t.Fatalf("unexpected Hermes status: %+v", st)
	}
	last := LastHermesRuntimeStatus()
	if last == nil || last.Available || last.Launcher != launcher {
		t.Fatalf("expected LastHermesRuntimeStatus to record unavailable state, got %+v", last)
	}
	logOutput := logBuf.String()
	if !strings.Contains(logOutput, `"level":"WARN"`) || !strings.Contains(logOutput, `"component":"lifecycle.hermes_runtime"`) || !strings.Contains(logOutput, `"status":"unavailable"`) {
		t.Fatalf("expected structured warning log, got: %s", logOutput)
	}
}

func TestEnsureDaemonConfigContinuesWhenHermesBroken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	binDir := t.TempDir()
	brokenHermes := filepath.Join(binDir, "hermes")
	if err := os.WriteFile(brokenHermes, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakeCodex := filepath.Join(binDir, "codex")
	if err := os.WriteFile(fakeCodex, []byte("#!/bin/sh\necho codex 1.0.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	stateDir := t.TempDir()
	rootDir := t.TempDir()
	cfgPath, err := EnsureDaemonConfig(stateDir, rootDir)
	if err != nil {
		t.Fatalf("broken Hermes must not block EnsureDaemonConfig: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var cfg daemonConfigJSON
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	foundCodex := false
	foundPTY := false
	for _, rt := range cfg.Runtimes {
		switch rt.Type {
		case "hermes":
			t.Fatalf("broken hermes should not be registered in session-daemon.json: %+v", rt)
		case "codex":
			foundCodex = true
		case "pty":
			foundPTY = true
		}
	}
	if !foundCodex || !foundPTY {
		t.Fatalf("expected codex and pty to continue registering normally, got %+v", cfg.Runtimes)
	}
	last := LastHermesRuntimeStatus()
	if last == nil || last.Available {
		t.Fatalf("expected Hermes marked unavailable after EnsureDaemonConfig, got %+v", last)
	}
}
