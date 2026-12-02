package connections

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRemoteVersionFindsAgentOutsideNoninteractivePATH(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	home := filepath.ToSlash(t.TempDir())
	for kind, path := range map[string]string{
		"hermes":      "/.hermes/hermes-agent/venv/bin/hermes",
		"grok":        "/.grok/bin/grok",
		"codex":       "/.local/bin/codex",
		"antigravity": "/.antigravity/bin/agy",
	} {
		t.Run(kind, func(t *testing.T) {
			full := filepath.FromSlash(home + path)
			if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("#!/bin/sh\nprintf '%s\\n' '"+kind+" 1.2.3'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(sh, "--noprofile", "--norc", "-c", remoteAgentSetup(kind)+`exec "$p" --version`)
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH=/usr/bin:/bin")
			out, err := cmd.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != kind+" 1.2.3" {
				t.Fatalf("noninteractive %s probe: %v %s", kind, err, out)
			}
		})
	}
}

func TestUpgradeProcessStreamsRealExitAndCancellation(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	var output bytes.Buffer
	code, err := runUpgradeProcess(context.Background(), exec.Command(sh, "--noprofile", "--norc", "-c", "printf 'stdout'; printf 'stderr' >&2; exit 7"), &output)
	if err != nil || code != 7 || !strings.Contains(output.String(), "stdout") || !strings.Contains(output.String(), "stderr") {
		t.Fatalf("code=%d err=%v output=%q", code, err, output.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	code, err = runUpgradeProcess(ctx, exec.CommandContext(ctx, sh, "-c", "exit 0"), &output)
	if code != -1 || err != context.Canceled {
		t.Fatalf("canceled updater returned %d %v", code, err)
	}
}

func TestLocalUpdaterResolvesNativeLauncher(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows launcher layout")
	}
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", home)
	t.Setenv("PATH", t.TempDir())
	path := filepath.Join(home, "hermes", "bin", "hermes.exe")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	got, err := localAgentExecutable(context.Background(), "hermes")
	if err != nil || got != path {
		t.Fatalf("launcher resolution: %q %v", got, err)
	}
}

func TestRemoteAgentProbeAndSetupZshSafeAndFindsEnvNode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	shells := []string{"/bin/sh"}
	for _, name := range []string{"bash", "zsh"} {
		if p, err := exec.LookPath(name); err == nil {
			shells = append(shells, p)
		}
	}
	for _, shell := range shells {
		shellName := filepath.Base(shell)
		t.Run(shellName+"_empty_home_no_glob_error", func(t *testing.T) {
			emptyHome := t.TempDir()
			cmd := exec.Command(shell, "-c", remoteExecutableProbeScripts["codex"])
			cmd.Env = []string{"HOME=" + emptyHome, "PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s probe crashed on empty HOME: %v\n%s", shellName, err, string(out))
			}
			if got := strings.TrimSpace(string(out)); got != "" {
				t.Fatalf("%s probe returned unexpected output on empty HOME: %q", shellName, got)
			}
		})

		t.Run(shellName+"_nvm_env_node_codex", func(t *testing.T) {
			home := t.TempDir()
			nvmBin := filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin")
			if err := os.MkdirAll(nvmBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(nvmBin, "node"), []byte("#!/bin/sh\nprintf 'codex-cli 0.118.0\\n'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			codexPath := filepath.Join(nvmBin, "codex")
			if err := os.WriteFile(codexPath, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
				t.Fatal(err)
			}

			probeCmd := exec.Command(shell, "-c", remoteExecutableProbeScripts["codex"])
			probeCmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			probeOut, err := probeCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s probe failed: %v\n%s", shellName, err, string(probeOut))
			}
			if got := strings.TrimSpace(string(probeOut)); got != codexPath {
				t.Fatalf("%s probe = %q, want %q", shellName, got, codexPath)
			}

			verCmd := exec.Command(shell, "-c", remoteAgentSetup("codex")+`exec "$p" --version`)
			verCmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			verOut, err := verCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s remoteAgentSetup failed: %v\n%s", shellName, err, string(verOut))
			}
			if got := strings.TrimSpace(string(verOut)); got != "codex-cli 0.118.0" {
				t.Fatalf("%s version = %q, want codex-cli 0.118.0", shellName, got)
			}
		})
	}
}
