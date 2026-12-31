package lifecycle

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/envtarget"
)

var daemonConfigMu sync.Mutex

type daemonConfigJSON struct {
	Runtimes    []daemonRuntimeJSON    `json:"runtimes"`
	ModelConfig *daemonModelConfigJSON `json:"model_config,omitempty"`
}

type daemonRuntimeJSON struct {
	Type       string   `json:"type"`
	Executable string   `json:"executable,omitempty"`
	Arguments  []string `json:"arguments,omitempty"`
	Workspace  string   `json:"workspace,omitempty"`
	Allowed    []string `json:"allowed"`
	AgentID    string   `json:"agent_id,omitempty"`
	Shell      string   `json:"shell,omitempty"`
}

type daemonModelConfigJSON struct {
	Home            string `json:"home"`
	HelperAssetsDir string `json:"helper_assets_dir,omitempty"`
}

func discoverLocalCLI(name, stateDir string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		if abs, absErr := filepath.Abs(p); absErr == nil {
			return abs
		}
		return p
	}
	var dirs []string
	seen := map[string]bool{}
	addDir := func(dir string) {
		dir = strings.TrimSpace(dir)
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
		seen[key] = true
		dirs = append(dirs, clean)
	}
	scanRuntimesRoot := func(root string) {
		root = strings.TrimSpace(root)
		if root == "" {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			sub := filepath.Join(root, entry.Name())
			addDir(sub)
			addDir(filepath.Join(sub, "bin"))
			addDir(filepath.Join(sub, "Scripts"))
			addDir(filepath.Join(sub, "cmd"))
		}
	}
	if override := strings.TrimSpace(os.Getenv("ASTRORDER_RUNTIMES_DIR")); override != "" {
		scanRuntimesRoot(override)
	}
	if stateDir != "" {
		addDir(filepath.Join(stateDir, "data", "bin"))
		addDir(filepath.Join(stateDir, "bin"))
		scanRuntimesRoot(filepath.Join(stateDir, "data", "runtimes"))
		scanRuntimesRoot(filepath.Join(stateDir, "runtimes"))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		addDir(filepath.Join(home, ".local", "bin"))
		addDir(filepath.Join(home, "bin"))
		addDir(filepath.Join(home, ".antigravity", "bin"))
		addDir(filepath.Join(home, ".hermes", "hermes-agent", "venv", "bin"))
		addDir(filepath.Join(home, ".grok", "bin"))
		addDir(filepath.Join(home, ".vite-plus", "bin"))
		addDir(filepath.Join(home, ".cargo", "bin"))
		addDir(filepath.Join(home, "go", "bin"))
		for _, dir := range envtarget.NodeVersionManagerBinDirs(home) {
			addDir(dir)
		}
	}
	for _, dir := range envtarget.DarwinSystemAndShellPaths() {
		addDir(dir)
	}
	if runtime.GOOS != "windows" {
		addDir("/opt/homebrew/bin")
		addDir("/opt/homebrew/sbin")
		addDir("/usr/local/bin")
		addDir("/usr/local/sbin")
		addDir("/opt/local/bin")
	} else {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			addDir(filepath.Join(base, "agy", "bin"))
			addDir(filepath.Join(base, "hermes", "bin"))
			addDir(filepath.Join(base, "hermes", "hermes-agent", "venv", "Scripts"))
			addDir(filepath.Join(base, "Programs", "nodejs"))
		}
		if base := os.Getenv("APPDATA"); base != "" {
			addDir(filepath.Join(base, "npm"))
		}
		if base := os.Getenv("ProgramFiles"); base != "" {
			addDir(filepath.Join(base, "nodejs"))
		}
	}

	candidates := []string{name}
	if runtime.GOOS == "windows" {
		candidates = []string{name + ".exe", name + ".cmd", name + ".bat", name}
	}
	for _, dir := range dirs {
		for _, file := range candidates {
			candidate := filepath.Join(dir, file)
			info, err := os.Stat(candidate)
			if err != nil || info.IsDir() {
				continue
			}
			if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
				continue
			}
			if abs, absErr := filepath.Abs(candidate); absErr == nil {
				return abs
			}
			return candidate
		}
	}
	return ""
}

func discoverAntigravity(stateDir string) string {
	return discoverLocalCLI("agy", stateDir)
}

// EnsureDaemonConfig writes session-daemon.json with discovered native runtimes if not present.
func EnsureDaemonConfig(stateDir, rootDir string) (string, error) {
	cfgPath := filepath.Join(stateDir, "session-daemon.json")
	if _, err := os.Stat(cfgPath); err == nil {
		migrateStaleHelperAssetsDir(cfgPath, stateDir, rootDir)
		return cfgPath, nil
	}

	userHome, err := os.UserHomeDir()
	if err != nil || userHome == "" {
		userHome = filepath.Dir(stateDir)
	}

	allowed := []string{
		rootDir,
		userHome,
	}

	runtimes := make([]daemonRuntimeJSON, 0, 4)

	// Discover codex
	if codexPath := discoverLocalCLI("codex", stateDir); codexPath != "" {
		runtimes = append(runtimes, daemonRuntimeJSON{
			Type:       "codex",
			Executable: codexPath,
			Arguments:  []string{},
			Workspace:  rootDir,
			Allowed:    allowed,
			AgentID:    "local-codex",
		})
	}

	// Discover hermes (fault-tolerant: damaged/incomplete Hermes must never block provision or other engines)
	if hermesPath := discoverLocalCLI("hermes", stateDir); hermesPath != "" {
		hermesStatus := ProbeHermesRuntime(hermesPath, probeNativeRuntime, slog.Default())
		if hermesStatus.Available {
			runtimes = append(runtimes, daemonRuntimeJSON{
				Type:       "hermes",
				Executable: hermesStatus.Executable,
				Arguments:  hermesStatus.Arguments,
				Workspace:  rootDir,
				Allowed:    allowed,
				AgentID:    "local-hermes-default",
			})
		}
	}

	// Discover grok
	if grokPath := discoverLocalCLI("grok", stateDir); grokPath != "" {
		runtimes = append(runtimes, daemonRuntimeJSON{
			Type:       "grok",
			Executable: grokPath,
			Arguments:  []string{},
			Workspace:  rootDir,
			Allowed:    allowed,
			AgentID:    "local-grok",
		})
	}

	// Discover the native Antigravity CLI without changing its settings.
	if agyPath := discoverAntigravity(stateDir); agyPath != "" {
		runtimes = append(runtimes, daemonRuntimeJSON{Type: "antigravity", Executable: agyPath, Workspace: rootDir, Allowed: allowed, AgentID: "local-antigravity"})
	}

	// PTY runtime is always enabled
	runtimes = append(runtimes, daemonRuntimeJSON{
		Type:    "pty",
		Allowed: allowed,
	})

	cfg := daemonConfigJSON{
		Runtimes: runtimes,
		ModelConfig: &daemonModelConfigJSON{
			Home: userHome,
		},
	}
	if info, err := os.Stat(filepath.Join(rootDir, "bin", "helpers")); err == nil && info.IsDir() {
		cfg.ModelConfig.HelperAssetsDir = filepath.Join(rootDir, "bin", "helpers")
	} else if stateDir != "" {
		cfg.ModelConfig.HelperAssetsDir = filepath.Join(stateDir, "helpers")
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal daemon config: %w", err)
	}
	data = append(data, '\n')

	if err := atomicWrite(cfgPath, data, 0o600); err != nil {
		return "", fmt.Errorf("write session-daemon.json: %w", err)
	}
	if runtime.GOOS == "windows" {
		_ = privateFile(cfgPath)
	}

	return cfgPath, nil
}

// ReadLocalRuntimeExecutable reads the executable configured in session-daemon.json
// for a given local runtime kind ("codex" | "hermes" | "grok" | "antigravity").
func ReadLocalRuntimeExecutable(stateDir, kind string) string {
	if stateDir == "" || kind == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "session-daemon.json"))
	if err != nil {
		return ""
	}
	var cfg daemonConfigJSON
	if json.Unmarshal(raw, &cfg) != nil {
		return ""
	}
	for _, rt := range cfg.Runtimes {
		if rt.Type == kind {
			return rt.Executable
		}
	}
	return ""
}

// UpsertLocalRuntime atomically inserts or updates one local Agent runtime
// entry in session-daemon.json without disturbing existing allowed roots or
// other runtimes. It returns changed=true when the file was modified.
func UpsertLocalRuntime(stateDir, rootDir, kind, executable string) (bool, error) {
	daemonConfigMu.Lock()
	defer daemonConfigMu.Unlock()
	if stateDir == "" {
		return false, fmt.Errorf("stateDir is required")
	}
	switch kind {
	case "codex", "hermes", "grok", "antigravity":
	default:
		return false, fmt.Errorf("unsupported local runtime kind: %s", kind)
	}
	if executable == "" {
		return false, fmt.Errorf("executable is required")
	}
	absExec, err := filepath.Abs(executable)
	if err != nil {
		return false, fmt.Errorf("resolve executable: %w", err)
	}

	userHome, _ := os.UserHomeDir()
	if rootDir == "" {
		rootDir = userHome
	}
	if rootDir == "" {
		rootDir = filepath.Dir(stateDir)
	}

	cfgPath, err := EnsureDaemonConfig(stateDir, rootDir)
	if err != nil {
		return false, err
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return false, fmt.Errorf("read session-daemon.json: %w", err)
	}
	var cfg daemonConfigJSON
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return false, fmt.Errorf("parse session-daemon.json: %w", err)
	}

	resolvedExec := absExec
	args := []string{}
	if kind == "hermes" {
		hermesStatus := ProbeHermesRuntime(absExec, probeNativeRuntime, slog.Default())
		if hermesStatus.Available && hermesStatus.Executable != "" {
			resolvedExec = hermesStatus.Executable
			args = hermesStatus.Arguments
		}
	}

	agentIDs := map[string]string{
		"codex":       "local-codex",
		"hermes":      "local-hermes-default",
		"grok":        "local-grok",
		"antigravity": "local-antigravity",
	}

	// Preserve existing allowed roots from any existing runtime entry.
	var allowed []string
	var workspace string
	for _, rt := range cfg.Runtimes {
		if len(allowed) == 0 && len(rt.Allowed) > 0 {
			allowed = append([]string(nil), rt.Allowed...)
		}
		if workspace == "" && rt.Workspace != "" {
			workspace = rt.Workspace
		}
	}
	if len(allowed) == 0 {
		allowed = []string{rootDir}
		if userHome != "" && userHome != rootDir {
			allowed = append(allowed, userHome)
		}
	}
	if workspace == "" {
		workspace = allowed[0]
	}

	updated := false
	changed := false
	for i := range cfg.Runtimes {
		if cfg.Runtimes[i].Type == kind {
			updated = true
			if cfg.Runtimes[i].Executable != resolvedExec || !sameStringSlice(cfg.Runtimes[i].Arguments, args) {
				cfg.Runtimes[i].Executable = resolvedExec
				cfg.Runtimes[i].Arguments = args
				changed = true
			}
			break
		}
	}
	if !updated {
		cfg.Runtimes = append(cfg.Runtimes, daemonRuntimeJSON{
			Type:       kind,
			Executable: resolvedExec,
			Arguments:  args,
			Workspace:  workspace,
			Allowed:    allowed,
			AgentID:    agentIDs[kind],
		})
		changed = true
	}
	if !changed {
		return false, nil
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false, fmt.Errorf("marshal session-daemon.json: %w", err)
	}
	data = append(data, '\n')
	if err := atomicWrite(cfgPath, data, 0o600); err != nil {
		return false, fmt.Errorf("write session-daemon.json: %w", err)
	}
	if runtime.GOOS == "windows" {
		_ = privateFile(cfgPath)
	}
	return true, nil
}

// EnsureAllowedWorkspace ensures an existing local workspace directory is
// covered by every local runtime's allowed roots in session-daemon.json,
// preserving all other config fields. Returns changed=true when updated.
func EnsureAllowedWorkspace(stateDir, workspace string) (bool, error) {
	stateDir = strings.TrimSpace(stateDir)
	workspace = strings.TrimSpace(workspace)
	if stateDir == "" || workspace == "" {
		return false, nil
	}
	absWS, err := filepath.Abs(workspace)
	if err != nil {
		return false, fmt.Errorf("resolve workspace %q: %w", workspace, err)
	}
	info, err := os.Stat(absWS)
	if err != nil || !info.IsDir() {
		return false, nil
	}
	canonicalWS := absWS
	if resolved, evalErr := filepath.EvalSymlinks(absWS); evalErr == nil && resolved != "" {
		canonicalWS = resolved
	}

	daemonConfigMu.Lock()
	defer daemonConfigMu.Unlock()

	cfgPath := filepath.Join(stateDir, "session-daemon.json")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read session-daemon.json: %w", err)
	}

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return false, fmt.Errorf("parse session-daemon.json: %w", err)
	}
	runtimesRaw, ok := doc["runtimes"]
	if !ok || len(runtimesRaw) == 0 {
		return false, nil
	}
	var runtimes []map[string]json.RawMessage
	if err := json.Unmarshal(runtimesRaw, &runtimes); err != nil {
		return false, fmt.Errorf("parse session-daemon.json runtimes: %w", err)
	}

	changed := false
	for i := range runtimes {
		var allowed []string
		if rawAllowed, exists := runtimes[i]["allowed"]; exists && len(rawAllowed) > 0 {
			if err := json.Unmarshal(rawAllowed, &allowed); err != nil {
				continue
			}
		}
		covered := false
		for _, root := range allowed {
			if isPathInsideRoot(canonicalWS, root) {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		allowed = append(allowed, canonicalWS)
		encoded, err := json.Marshal(allowed)
		if err != nil {
			return false, fmt.Errorf("marshal allowed roots: %w", err)
		}
		runtimes[i]["allowed"] = encoded
		changed = true
	}
	if !changed {
		return false, nil
	}

	updatedRuntimes, err := json.Marshal(runtimes)
	if err != nil {
		return false, fmt.Errorf("marshal runtimes: %w", err)
	}
	doc["runtimes"] = updatedRuntimes
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false, fmt.Errorf("marshal session-daemon.json: %w", err)
	}
	data = append(data, '\n')
	if err := atomicWrite(cfgPath, data, 0o600); err != nil {
		return false, fmt.Errorf("write session-daemon.json: %w", err)
	}
	if runtime.GOOS == "windows" {
		_ = privateFile(cfgPath)
	}
	return true, nil
}

func isPathInsideRoot(candidate, root string) bool {
	root = strings.TrimSpace(root)
	if root == "" {
		return false
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	if resolved, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil && resolved != "" {
		absRoot = resolved
	}
	cand := candidate
	if runtime.GOOS == "windows" {
		cand, absRoot = strings.ToLower(cand), strings.ToLower(absRoot)
	}
	rel, err := filepath.Rel(absRoot, cand)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// migrateStaleHelperAssetsDir rewrites model_config.helper_assets_dir from a
// removed legacy <rootDir>/bin/helpers directory to the writable <stateDir>/helpers
// cache without disturbing any other fields in session-daemon.json.
func migrateStaleHelperAssetsDir(cfgPath, stateDir, rootDir string) {
	if stateDir == "" || rootDir == "" {
		return
	}
	legacyHelpers := filepath.Clean(filepath.Join(rootDir, "bin", "helpers"))
	if info, err := os.Stat(legacyHelpers); err == nil && info.IsDir() {
		return
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return
	}
	mc, ok := doc["model_config"].(map[string]any)
	if !ok || mc == nil {
		return
	}
	current, _ := mc["helper_assets_dir"].(string)
	currentClean := filepath.Clean(strings.TrimSpace(current))
	same := currentClean == legacyHelpers || (runtime.GOOS == "windows" && strings.EqualFold(currentClean, legacyHelpers))
	if !same {
		return
	}
	mc["helper_assets_dir"] = filepath.Join(stateDir, "helpers")
	updated, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return
	}
	updated = append(updated, '\n')
	if err := atomicWrite(cfgPath, updated, 0o600); err == nil && runtime.GOOS == "windows" {
		_ = privateFile(cfgPath)
	}
}
