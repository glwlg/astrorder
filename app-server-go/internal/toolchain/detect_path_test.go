package toolchain

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"astrorder.dev/app-server/internal/envtarget"
	"astrorder.dev/app-server/internal/envtarget/envtargettest"
)

func TestRemoteLocateAndProbeEnvNodeOnStrippedPATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX remote shell fixture")
	}
	shells := []string{"/bin/sh"}
	if zshPath, err := exec.LookPath("zsh"); err == nil {
		shells = append(shells, zshPath)
	}

	spec, ok := LookupSpec("codex")
	if !ok {
		t.Fatal("codex spec missing")
	}
	svc := NewService(Options{})
	defer svc.Close(context.Background())

	for _, shell := range shells {
		shellName := filepath.Base(shell)
		t.Run(shellName+"_codex_and_node_in_nvm", func(t *testing.T) {
			fakeHome := t.TempDir()
			nvmBin := filepath.Join(fakeHome, ".nvm", "versions", "node", "v22.14.0", "bin")
			if err := os.MkdirAll(nvmBin, 0o755); err != nil {
				t.Fatal(err)
			}
			nodePath := filepath.Join(nvmBin, "node")
			codexPath := filepath.Join(nvmBin, "codex")
			if err := os.WriteFile(nodePath, []byte("#!/bin/sh\nprintf 'codex-cli 0.118.0\\n'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(codexPath, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			remote := envtargettest.New("mac-1")
			remote.P.Home = fakeHome
			remote.Shell_ = func(script string, stdin []byte, args []string, _ *envtargettest.Env) (envtarget.Result, error) {
				cmdArgs := append([]string{"-c", script, "astrorder"}, args...)
				cmd := exec.Command(shell, cmdArgs...)
				cmd.Env = []string{"HOME=" + fakeHome, "PATH=/usr/bin:/bin"}
				if len(stdin) > 0 {
					cmd.Stdin = bytes.NewReader(stdin)
				}
				var stdout, stderr bytes.Buffer
				cmd.Stdout = &stdout
				cmd.Stderr = &stderr
				err := cmd.Run()
				code := 0
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					code = exitErr.ExitCode()
					err = nil
				}
				return envtarget.Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}, err
			}

			found, ok := svc.locateBinary(context.Background(), remote, spec)
			if !ok || found != codexPath {
				t.Fatalf("%s locateBinary = (%q, %v), want (%q, true)", shellName, found, ok, codexPath)
			}

			val := svc.probeCandidate(context.Background(), remote, spec, found)
			if !val.Valid || val.Version != "0.118.0" || val.ResolvedPath != codexPath {
				t.Fatalf("%s probeCandidate failed: %+v", shellName, val)
			}
		})

		t.Run(shellName+"_codex_in_custom_dir_node_in_fnm", func(t *testing.T) {
			fakeHome := t.TempDir()
			customBin := filepath.Join(fakeHome, "custom-tools", "bin")
			fnmBin := filepath.Join(fakeHome, ".local", "share", "fnm", "node-versions", "v22.5.0", "installation", "bin")
			if err := os.MkdirAll(customBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(fnmBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(fnmBin, "node"), []byte("#!/bin/sh\nprintf 'codex-cli 0.119.2\\n'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			codexPath := filepath.Join(customBin, "codex")
			if err := os.WriteFile(codexPath, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			remote := envtargettest.New("mac-1")
			remote.P.Home = fakeHome
			remote.Shell_ = func(script string, stdin []byte, args []string, _ *envtargettest.Env) (envtarget.Result, error) {
				cmdArgs := append([]string{"-c", script, "astrorder"}, args...)
				cmd := exec.Command(shell, cmdArgs...)
				cmd.Env = []string{"HOME=" + fakeHome, "PATH=/usr/bin:/bin"}
				var stdout, stderr bytes.Buffer
				cmd.Stdout = &stdout
				cmd.Stderr = &stderr
				err := cmd.Run()
				code := 0
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					code = exitErr.ExitCode()
					err = nil
				}
				return envtarget.Result{Stdout: stdout.String(), Stderr: stderr.String(), Code: code}, err
			}

			val := svc.probeCandidate(context.Background(), remote, spec, codexPath)
			if !val.Valid || val.Version != "0.119.2" {
				t.Fatalf("%s probeCandidate split dir failed: %+v", shellName, val)
			}
		})
	}
}

func TestValidateLocalEnvNodeScriptOutsidePATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shebang fixture")
	}
	fakeHome := t.TempDir()
	nvmBin := filepath.Join(fakeHome, ".nvm", "versions", "node", "v22.14.0", "bin")
	if err := os.MkdirAll(nvmBin, 0o755); err != nil {
		t.Fatal(err)
	}
	nodePath := filepath.Join(nvmBin, "node")
	codexPath := filepath.Join(nvmBin, "codex")
	if err := os.WriteFile(nodePath, []byte("#!/bin/sh\nprintf 'codex-cli 0.118.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeHome)
	t.Setenv("PATH", "/usr/bin:/bin")

	svc := NewService(Options{})
	defer svc.Close(context.Background())

	val, err := svc.ValidateExecutable(context.Background(), "local", "codex", codexPath)
	if err != nil {
		t.Fatalf("ValidateExecutable error: %v", err)
	}
	if !val.Valid || val.Version != "0.118.0" || !strings.HasSuffix(val.ResolvedPath, "codex") {
		t.Fatalf("expected valid local env-node codex, got %+v", val)
	}
}
