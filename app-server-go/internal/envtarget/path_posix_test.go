package envtarget

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNodeVersionManagerBinDirsOrdering(t *testing.T) {
	home := t.TempDir()
	mk := func(rel ...string) string {
		p := filepath.Join(append([]string{home}, rel...)...)
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	voltaBin := mk(".volta", "bin")
	nvm18 := mk(".nvm", "versions", "node", "v18.20.0", "bin")
	nvm20 := mk(".nvm", "versions", "node", "v20.11.0", "bin")
	nvm22 := mk(".nvm", "versions", "node", "v22.14.0", "bin")
	fnm22 := mk(".local", "share", "fnm", "node-versions", "v22.1.0", "installation", "bin")
	mise22 := mk(".local", "share", "mise", "installs", "node", "22.9.0", "bin")

	if err := os.MkdirAll(filepath.Join(home, ".nvm", "alias"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte("20\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := NodeVersionManagerBinDirs(home)
	indexOf := func(target string) int {
		for i, item := range got {
			if item == target {
				return i
			}
		}
		return -1
	}

	for _, want := range []string{voltaBin, nvm20, nvm22, nvm18, fnm22, mise22} {
		if indexOf(want) < 0 {
			t.Fatalf("missing expected dir %q in %v", want, got)
		}
	}
	if indexOf(nvm20) > indexOf(nvm22) {
		t.Fatalf("expected nvm default alias v20 before v22: %v", got)
	}
	if indexOf(nvm22) > indexOf(nvm18) {
		t.Fatalf("expected nvm v22 before v18: %v", got)
	}
	seen := map[string]bool{}
	for _, dir := range got {
		if seen[dir] {
			t.Fatalf("duplicate dir %q in %v", dir, got)
		}
		seen[dir] = true
	}
}

func TestRemotePOSIXPathBootstrapShells(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell bootstrap test")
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
			cmd := exec.Command(shell, "-c", RemotePOSIXPathBootstrap+`env`)
			cmd.Env = []string{"HOME=" + emptyHome, "PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s failed with empty HOME: %v\n%s", shellName, err, string(out))
			}
			text := string(out)
			for _, leaked := range []string{"_astr_p=", "_astr_def=", "_astr_v=", "_astr_fnm="} {
				if strings.Contains(text, leaked) {
					t.Fatalf("%s leaked helper variable %q:\n%s", shellName, leaked, text)
				}
			}
		})

		t.Run(shellName+"_nvm_env_node_shebang", func(t *testing.T) {
			home := t.TempDir()
			nvmBin := filepath.Join(home, ".nvm", "versions", "node", "v22.14.0", "bin")
			if err := os.MkdirAll(nvmBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(home, ".nvm", "alias"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, ".nvm", "alias", "default"), []byte("22\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			// Fake node & codex using #!/usr/bin/env node (reproduces macOS SSH exit 127).
			if err := os.WriteFile(filepath.Join(nvmBin, "node"), []byte("#!/bin/sh\nprintf 'codex-cli 0.118.0\\n'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(nvmBin, "codex"), []byte("#!/usr/bin/env node\nconsole.log('ignored')\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(shell, "-c", RemotePOSIXPathBootstrap+`codex --version`)
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s failed to run nvm codex: %v\n%s", shellName, err, string(out))
			}
			if got := strings.TrimSpace(string(out)); got != "codex-cli 0.118.0" {
				t.Fatalf("%s output = %q, want codex-cli 0.118.0", shellName, got)
			}
		})

		t.Run(shellName+"_split_local_bin_codex_and_fnm_node", func(t *testing.T) {
			home := t.TempDir()
			localBin := filepath.Join(home, ".local", "bin")
			fnmBin := filepath.Join(home, ".local", "share", "fnm", "node-versions", "v22.5.0", "installation", "bin")
			if err := os.MkdirAll(localBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(fnmBin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(fnmBin, "node"), []byte("#!/bin/sh\nprintf 'codex-cli 0.119.0\\n'\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(localBin, "codex"), []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(shell, "-c", RemotePOSIXPathBootstrap+`codex --version`)
			cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%s failed to run codex with fnm node: %v\n%s", shellName, err, string(out))
			}
			if got := strings.TrimSpace(string(out)); got != "codex-cli 0.119.0" {
				t.Fatalf("%s output = %q, want codex-cli 0.119.0", shellName, got)
			}
		})
	}
}

func TestLocalChildEnvRunsEnvNodeScriptOutsidePATH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shebang fixture")
	}
	dir := t.TempDir()
	nodePath := filepath.Join(dir, "node")
	codexPath := filepath.Join(dir, "codex")
	if err := os.WriteFile(nodePath, []byte("#!/bin/sh\nprintf 'codex 0.120.0\\n'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte("#!/usr/bin/env node\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(codexPath, "--version")
	cmd.Env = LocalChildEnv([]string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin"}, codexPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("LocalChildEnv failed to run sibling env-node script: %v\n%s", err, string(out))
	}
	if got := strings.TrimSpace(string(out)); got != "codex 0.120.0" {
		t.Fatalf("output = %q, want codex 0.120.0", got)
	}
}
