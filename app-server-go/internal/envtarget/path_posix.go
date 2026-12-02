package envtarget

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// RemotePOSIXPathBootstrap augments PATH on non-interactive POSIX/zsh shells
// (SSH / WSL / macOS / Linux) with Homebrew, standard user bin directories,
// Astrorder managed runtimes, and common Node.js version managers (nvm, fnm,
// volta, mise, asdf, nodenv, pnpm, bun, npm-global). It avoids bare filename
// globs so macOS zsh login shells never abort with "no matches found", and
// unsets all temporary variables/functions before exec.
const RemotePOSIXPathBootstrap = `_astr_add_path() { [ -d "$1" ] || return 0; case ":${PATH:-}:" in *":$1:"*) ;; *) PATH="${PATH:+$PATH:}$1" ;; esac; }; ` +
	`for _astr_p in ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/npm-global/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/node/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/uv/bin" ` +
	`"$HOME/Library/Application Support/Astrorder/data/runtimes/bin" ` +
	`"$HOME/.astrorder/data/runtimes/npm-global/bin" ` +
	`"$HOME/.astrorder/data/runtimes/node/bin" ` +
	`"$HOME/.astrorder/data/runtimes/uv/bin" ` +
	`"$HOME/.astrorder/data/runtimes/bin" ` +
	`"$HOME/.local/bin" "$HOME/bin" "$HOME/.antigravity/bin" ` +
	`"$HOME/.hermes/hermes-agent/venv/bin" "$HOME/.grok/bin" ` +
	`"$HOME/.vite-plus/bin" "$HOME/.cargo/bin" "$HOME/go/bin" ` +
	`"$HOME/.volta/bin" "$HOME/.local/share/mise/shims" "$HOME/.mise/shims" ` +
	`"$HOME/.asdf/shims" "$HOME/.nodenv/shims" ` +
	`"$HOME/.npm-global/bin" "$HOME/.npm/bin" "$HOME/.bun/bin" ` +
	`"$HOME/Library/pnpm" "$HOME/.local/share/pnpm" "$HOME/.n/bin" ` +
	`"$HOME/.fnm/current/bin" "$HOME/Library/Application Support/fnm/aliases/default/bin" ` +
	`"$HOME/.local/share/fnm/aliases/default/bin" ` +
	`"$HOME/.nvm/current/bin"; do ` +
	`_astr_add_path "$_astr_p"; done; ` +
	`if [ -d "$HOME/.nvm/versions/node" ]; then ` +
	`if [ -r "$HOME/.nvm/alias/default" ]; then ` +
	`_astr_def=$(tr -d '\r\n' < "$HOME/.nvm/alias/default" 2>/dev/null || true); ` +
	`_astr_def="${_astr_def#v}"; ` +
	`if [ -n "$_astr_def" ]; then ` +
	`for _astr_v in $(command ls -1r "$HOME/.nvm/versions/node" 2>/dev/null); do ` +
	`case "${_astr_v#v}" in "$_astr_def"|${_astr_def}.*) _astr_add_path "$HOME/.nvm/versions/node/$_astr_v/bin"; break ;; esac; ` +
	`done; fi; fi; ` +
	`for _astr_v in $(command ls -1r "$HOME/.nvm/versions/node" 2>/dev/null); do _astr_add_path "$HOME/.nvm/versions/node/$_astr_v/bin"; done; ` +
	`fi; ` +
	`for _astr_fnm in "$HOME/Library/Application Support/fnm/node-versions" "$HOME/.local/share/fnm/node-versions"; do ` +
	`[ -d "$_astr_fnm" ] || continue; ` +
	`for _astr_v in $(command ls -1r "$_astr_fnm" 2>/dev/null); do _astr_add_path "$_astr_fnm/$_astr_v/installation/bin"; done; ` +
	`done; ` +
	`if [ -d "$HOME/.local/share/mise/installs/node" ]; then ` +
	`for _astr_v in $(command ls -1r "$HOME/.local/share/mise/installs/node" 2>/dev/null); do _astr_add_path "$HOME/.local/share/mise/installs/node/$_astr_v/bin"; done; ` +
	`fi; ` +
	`for _astr_p in ` +
	`"/opt/homebrew/bin" "/opt/homebrew/sbin" ` +
	`"/opt/homebrew/opt/node/bin" "/opt/homebrew/opt/node@24/bin" "/opt/homebrew/opt/node@22/bin" "/opt/homebrew/opt/node@20/bin" "/opt/homebrew/opt/node@18/bin" ` +
	`"/usr/local/bin" "/usr/local/sbin" ` +
	`"/usr/local/opt/node/bin" "/usr/local/opt/node@24/bin" "/usr/local/opt/node@22/bin" "/usr/local/opt/node@20/bin" "/usr/local/opt/node@18/bin" ` +
	`"/usr/local/go/bin" "/opt/local/bin" "$HOME/.nix-profile/bin" "/nix/var/nix/profiles/default/bin"; do ` +
	`_astr_add_path "$_astr_p"; done; ` +
	`unset _astr_p _astr_def _astr_v _astr_fnm; unset -f _astr_add_path 2>/dev/null || true; export PATH; `

// NodeVersionManagerBinDirs returns existing local Node.js / JS package and
// version manager bin directories under home, ordered so preferred/newest
// installations appear first.
func NodeVersionManagerBinDirs(home string) []string {
	home = strings.TrimSpace(home)
	if home == "" {
		return nil
	}
	home = filepath.Clean(home)
	var out []string
	seen := map[string]bool{}
	addIfDir := func(dir string) {
		if dir == "" {
			return
		}
		clean := filepath.Clean(dir)
		key := clean
		if runtime.GOOS == "windows" {
			key = strings.ToLower(clean)
		}
		if seen[key] {
			return
		}
		if info, err := os.Stat(clean); err == nil && info.IsDir() {
			seen[key] = true
			out = append(out, clean)
		}
	}

	staticDirs := []string{
		filepath.Join(home, ".volta", "bin"),
		filepath.Join(home, ".local", "share", "mise", "shims"),
		filepath.Join(home, ".mise", "shims"),
		filepath.Join(home, ".asdf", "shims"),
		filepath.Join(home, ".nodenv", "shims"),
		filepath.Join(home, ".npm-global", "bin"),
		filepath.Join(home, ".npm", "bin"),
		filepath.Join(home, ".bun", "bin"),
		filepath.Join(home, ".local", "share", "pnpm"),
		filepath.Join(home, ".n", "bin"),
		filepath.Join(home, ".fnm", "current", "bin"),
		filepath.Join(home, ".local", "share", "fnm", "aliases", "default", "bin"),
		filepath.Join(home, ".nvm", "current", "bin"),
	}
	if runtime.GOOS == "darwin" {
		staticDirs = append(staticDirs,
			filepath.Join(home, "Library", "pnpm"),
			filepath.Join(home, "Library", "Application Support", "fnm", "aliases", "default", "bin"),
		)
	}
	for _, dir := range staticDirs {
		addIfDir(dir)
	}

	// nvm default alias (if numeric/version prefix) takes precedence over raw scan.
	nvmVersionsDir := filepath.Join(home, ".nvm", "versions", "node")
	if rawAlias, err := os.ReadFile(filepath.Join(home, ".nvm", "alias", "default")); err == nil {
		alias := strings.TrimSpace(string(rawAlias))
		alias = strings.TrimPrefix(alias, "v")
		if alias != "" && alias[0] >= '0' && alias[0] <= '9' {
			for _, dir := range sortedVersionSubdirs(nvmVersionsDir, "bin") {
				ver := strings.TrimPrefix(filepath.Base(filepath.Dir(dir)), "v")
				if ver == alias || strings.HasPrefix(ver, alias+".") {
					addIfDir(dir)
					break
				}
			}
		}
	}
	for _, dir := range sortedVersionSubdirs(nvmVersionsDir, "bin") {
		addIfDir(dir)
	}

	// fnm installed Node versions (macOS default Library/Application Support/fnm + Linux ~/.local/share/fnm).
	fnmRoots := []string{
		filepath.Join(home, ".local", "share", "fnm", "node-versions"),
	}
	if runtime.GOOS == "darwin" {
		fnmRoots = append([]string{
			filepath.Join(home, "Library", "Application Support", "fnm", "node-versions"),
		}, fnmRoots...)
	}
	for _, root := range fnmRoots {
		for _, dir := range sortedVersionSubdirs(root, filepath.Join("installation", "bin")) {
			addIfDir(dir)
		}
	}
	for _, dir := range sortedVersionSubdirs(filepath.Join(home, ".local", "share", "mise", "installs", "node"), "bin") {
		addIfDir(dir)
	}
	if runtime.GOOS == "darwin" {
		for _, keg := range []string{
			"/opt/homebrew/opt/node/bin",
			"/opt/homebrew/opt/node@24/bin",
			"/opt/homebrew/opt/node@22/bin",
			"/opt/homebrew/opt/node@20/bin",
			"/opt/homebrew/opt/node@18/bin",
			"/usr/local/opt/node/bin",
			"/usr/local/opt/node@24/bin",
			"/usr/local/opt/node@22/bin",
			"/usr/local/opt/node@20/bin",
			"/usr/local/opt/node@18/bin",
		} {
			addIfDir(keg)
		}
	}
	return out
}

func sortedVersionSubdirs(parent, relBin string) []string {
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
		if info, statErr := os.Stat(candidate); statErr != nil || !info.IsDir() {
			continue
		}
		list = append(list, verDir{
			name: entry.Name(),
			path: candidate,
			nums: parseSemverTriplet(entry.Name()),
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

func parseSemverTriplet(raw string) [3]int {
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
