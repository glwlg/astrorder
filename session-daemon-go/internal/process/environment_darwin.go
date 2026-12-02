//go:build darwin

package process

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	darwinPathCacheTTL    = 60 * time.Second
	darwinShellProbeLimit = 1500 * time.Millisecond
	darwinPathStartMarker = "__ASTR_PATH_START__"
	darwinPathEndMarker   = "__ASTR_PATH_END__"
)

var darwinPathCache struct {
	mu      sync.Mutex
	fetched time.Time
	value   string
}

func systemEnvironment() []string {
	if p := systemPath(); p != "" {
		return []string{"PATH=" + p}
	}
	return nil
}

// systemPath returns a merged PATH suitable for macOS GUI/LaunchAgent daemons
// that start with minimal /usr/bin:/bin:/usr/sbin:/sbin. It combines the user's
// login-shell PATH, /etc/paths + /etc/paths.d/*, Homebrew, and common Node/user
// toolchain directories.
func systemPath() string {
	darwinPathCache.mu.Lock()
	if !darwinPathCache.fetched.IsZero() && time.Since(darwinPathCache.fetched) < darwinPathCacheTTL {
		cached := darwinPathCache.value
		darwinPathCache.mu.Unlock()
		return cached
	}
	darwinPathCache.mu.Unlock()

	var segments []string
	if shellPath := probeDarwinLoginShellPath(); shellPath != "" {
		segments = append(segments, shellPath)
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		segments = append(segments, existingDirs(darwinUserAndVersionManagerDirs(home))...)
	}
	segments = append(segments, existingDirs(darwinEtcPaths())...)
	segments = append(segments, existingDirs([]string{
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/opt/homebrew/opt/node/bin",
		"/opt/homebrew/opt/node@24/bin",
		"/opt/homebrew/opt/node@22/bin",
		"/opt/homebrew/opt/node@20/bin",
		"/opt/homebrew/opt/node@18/bin",
		"/usr/local/bin",
		"/usr/local/sbin",
		"/usr/local/opt/node/bin",
		"/usr/local/opt/node@24/bin",
		"/usr/local/opt/node@22/bin",
		"/usr/local/opt/node@20/bin",
		"/usr/local/opt/node@18/bin",
		"/usr/local/go/bin",
		"/opt/local/bin",
		"/nix/var/nix/profiles/default/bin",
	})...)

	merged := MergePath(segments...)

	darwinPathCache.mu.Lock()
	darwinPathCache.fetched = time.Now()
	darwinPathCache.value = merged
	darwinPathCache.mu.Unlock()
	return merged
}

func expandEnvironment(env []string) []string { return env }

func probeDarwinLoginShellPath() string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" || !filepath.IsAbs(shell) {
		shell = "/bin/zsh"
	}
	if info, err := os.Stat(shell); err != nil || info.IsDir() {
		shell = "/bin/zsh"
		if info2, err2 := os.Stat(shell); err2 != nil || info2.IsDir() {
			shell = "/bin/sh"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), darwinShellProbeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lc", `printf '`+darwinPathStartMarker+`%s`+darwinPathEndMarker+`' "$PATH"`)
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	raw := string(out)
	start := strings.Index(raw, darwinPathStartMarker)
	if start < 0 {
		return ""
	}
	rest := raw[start+len(darwinPathStartMarker):]
	end := strings.Index(rest, darwinPathEndMarker)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func darwinEtcPaths() []string {
	var out []string
	readLines := func(filePath string) {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(raw), "\n") {
			entry := strings.TrimSpace(line)
			if entry == "" || strings.HasPrefix(entry, "#") {
				continue
			}
			out = append(out, entry)
		}
	}
	readLines("/etc/paths")
	if entries, err := os.ReadDir("/etc/paths.d"); err == nil {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			if !entry.IsDir() {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			readLines(filepath.Join("/etc/paths.d", name))
		}
	}
	return out
}

func darwinUserAndVersionManagerDirs(home string) []string {
	home = filepath.Clean(home)
	dirs := []string{
		filepath.Join(home, "Library", "Application Support", "Astrorder", "data", "runtimes", "npm-global", "bin"),
		filepath.Join(home, "Library", "Application Support", "Astrorder", "data", "runtimes", "node", "bin"),
		filepath.Join(home, "Library", "Application Support", "Astrorder", "data", "runtimes", "uv", "bin"),
		filepath.Join(home, "Library", "Application Support", "Astrorder", "data", "runtimes", "bin"),
		filepath.Join(home, ".local", "bin"),
		filepath.Join(home, "bin"),
		filepath.Join(home, ".antigravity", "bin"),
		filepath.Join(home, ".hermes", "hermes-agent", "venv", "bin"),
		filepath.Join(home, ".grok", "bin"),
		filepath.Join(home, ".vite-plus", "bin"),
		filepath.Join(home, ".cargo", "bin"),
		filepath.Join(home, "go", "bin"),
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".nodenv", "shims"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".npm", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, "Library", "pnpm"),
		filepath.Join(home, ".local", "share", "pnpm"),
		filepath.Join(home, ".n", "bin"),
		filepath.Join(home, ".fnm", "current", "bin"),
		filepath.Join(home, "Library", "Application Support", "fnm", "aliases", "default", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "aliases", "default", "bin"),
		filepath.Join(home, ".nvm", "current", "bin"),
		filepath.Join(home, ".nix-profile", "bin"),
	}

	nvmVersionsDir := filepath.Join(home, ".nvm", "versions", "node")
	nvmDirs := sortedDarwinVersionSubdirs(nvmVersionsDir, "bin")
	if rawAlias, err := os.ReadFile(filepath.Join(home, ".nvm", "alias", "default")); err == nil {
		alias := strings.TrimPrefix(strings.TrimSpace(string(rawAlias)), "v")
		if alias != "" && alias[0] >= '0' && alias[0] <= '9' {
			for _, dir := range nvmDirs {
				ver := strings.TrimPrefix(filepath.Base(filepath.Dir(dir)), "v")
				if ver == alias || strings.HasPrefix(ver, alias+".") {
					dirs = append(dirs, dir)
					break
				}
			}
		}
	}
	dirs = append(dirs, nvmDirs...)
	dirs = append(dirs, sortedDarwinVersionSubdirs(filepath.Join(home, "Library", "Application Support", "fnm", "node-versions"), filepath.Join("installation", "bin"))...)
	dirs = append(dirs, sortedDarwinVersionSubdirs(filepath.Join(home, ".local", "share", "fnm", "node-versions"), filepath.Join("installation", "bin"))...)
	dirs = append(dirs, sortedDarwinVersionSubdirs(filepath.Join(home, ".local", "share", "mise", "installs", "node"), "bin")...)
	return dirs
}

func existingDirs(candidates []string) []string {
	var out []string
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

func sortedDarwinVersionSubdirs(parent, relBin string) []string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	type verDir struct {
		name string
		path string
		nums [3]int
	}
	var list []verDir
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(parent, entry.Name(), relBin)
		if info, err := os.Stat(candidate); err != nil || !info.IsDir() {
			continue
		}
		list = append(list, verDir{
			name: entry.Name(),
			path: candidate,
			nums: parseDarwinSemverTriplet(entry.Name()),
		})
	}
	sort.Slice(list, func(i, j int) bool {
		for k := 0; k < 3; k++ {
			if list[i].nums[k] != list[j].nums[k] {
				return list[i].nums[k] > list[j].nums[k]
			}
		}
		return list[i].name > list[j].name
	})
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = item.path
	}
	return out
}

func parseDarwinSemverTriplet(raw string) [3]int {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}
