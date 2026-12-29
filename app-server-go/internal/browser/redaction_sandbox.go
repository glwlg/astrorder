package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// FileSandboxMountStatus reports live runtime mount status for one protected document folder.
type FileSandboxMountStatus struct {
	ID              string `json:"id"`
	SourcePath      string `json:"source_path"`
	POSIXSourcePath string `json:"posix_source_path"`
	MountPath       string `json:"mount_path"`
	WindowsMountUNC string `json:"windows_mount_unc,omitempty"`
	Note            string `json:"note,omitempty"`
	Mounted         bool   `json:"mounted"`
	ExecCommand     string `json:"exec_command"`
	Error           string `json:"error,omitempty"`
}

// FileSandboxStatus describes environment readiness and active FUSE mounts for astrorder-redactfs.
type FileSandboxStatus struct {
	Supported      bool                     `json:"supported"`
	Runtime        string                   `json:"runtime"` // linux-fuse | wsl-fuse | unsupported
	WSLDistro      string                   `json:"wsl_distro,omitempty"`
	BinaryFound    bool                     `json:"binary_found"`
	BinaryPath     string                   `json:"binary_path,omitempty"`
	FuseAvailable  bool                     `json:"fuse_available"`
	BwrapAvailable bool                     `json:"bwrap_available"`
	ConfigFilePath string                   `json:"config_file_path,omitempty"`
	Detail         string                   `json:"detail,omitempty"`
	Mounts         []FileSandboxMountStatus `json:"mounts"`
}

// ToWSLPOSIXPath converts Windows drive paths (`D:\docs`) or WSL UNC paths (`\\wsl.localhost\Ubuntu\home\...`)
// into POSIX paths usable by `astrorder-redactfs` inside Linux/WSL2.
func ToWSLPOSIXPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "/") {
		return path.Clean(s)
	}
	norm := strings.ReplaceAll(s, "\\", "/")
	low := strings.ToLower(norm)
	for _, prefix := range []string{"//wsl.localhost/", "//wsl$/"} {
		if strings.HasPrefix(low, prefix) {
			rest := norm[len(prefix):]
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				return path.Clean(rest[slash:])
			}
			return "/"
		}
	}
	if len(norm) >= 2 && norm[1] == ':' && ((norm[0] >= 'a' && norm[0] <= 'z') || (norm[0] >= 'A' && norm[0] <= 'Z')) {
		drive := strings.ToLower(norm[:1])
		tail := strings.TrimPrefix(norm[2:], "/")
		if tail == "" {
			return "/mnt/" + drive
		}
		return path.Clean("/mnt/" + drive + "/" + tail)
	}
	return path.Clean(norm)
}

func sandboxSlug(sourcePath, id string) string {
	posix := ToWSLPOSIXPath(sourcePath)
	base := path.Base(posix)
	var b strings.Builder
	for _, r := range base {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	slug := strings.Trim(b.String(), "-_")
	if slug == "" {
		slug = "docs"
	}
	if len(slug) > 24 {
		slug = slug[:24]
	}
	short := strings.TrimPrefix(strings.TrimSpace(id), "mnt_")
	if len(short) > 6 {
		short = short[:6]
	}
	if short == "" {
		short = "01"
	}
	return slug + "-" + short
}

func defaultSandboxMountPath(homeDir, id, sourcePath string) string {
	h := strings.TrimRight(strings.TrimSpace(homeDir), "/")
	if h == "" {
		h = "/tmp"
	}
	return h + "/.astrorder/redacted/" + sandboxSlug(sourcePath, id)
}

func posixToWSLUNC(distro, posixPath string) string {
	d := strings.TrimSpace(distro)
	p := strings.TrimSpace(posixPath)
	if d == "" || !strings.HasPrefix(p, "/") {
		return ""
	}
	return `\\wsl.localhost\` + d + strings.ReplaceAll(p, "/", `\`)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func buildSandboxExecCommand(binPath, posixSource, cfgPath string) string {
	bin := strings.TrimSpace(binPath)
	if bin == "" {
		bin = "astrorder-redactfs"
	}
	parts := []string{
		shellSingleQuote(bin),
		"exec",
		"--source", shellSingleQuote(posixSource),
	}
	if strings.TrimSpace(cfgPath) != "" {
		parts = append(parts, "--config", shellSingleQuote(cfgPath))
	}
	parts = append(parts, "--", "bash")
	return strings.Join(parts, " ")
}

// buildSandboxConfigJSON exports Astrorder's RedactionConfig into the exact JSON schema
// consumed by `astrorder-redactfs` (shared company wordbook + builtin rules + sandbox policy).
func buildSandboxConfigJSON(cfg RedactionConfig) ([]byte, error) {
	maxMB := cfg.FileSandbox.MaxFileMB
	if maxMB <= 0 {
		maxMB = 30
	}
	exts := cfg.FileSandbox.Extensions
	if len(exts) == 0 {
		exts = defaultFileSandboxExtensions()
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.RenderMode))
	if mode != "label" {
		mode = "inline"
	}
	payload := map[string]any{
		"enabled":           cfg.Enabled && cfg.FileSandbox.Enabled,
		"render_mode":       mode,
		"builtin_rules":     cfg.BuiltinRules,
		"custom_terms":      cfg.CustomTerms,
		"extensions":        exts,
		"max_file_bytes":    int64(maxMB) * 1024 * 1024,
		"readonly_redacted": cfg.FileSandbox.ReadonlyRedacted,
		"redact_filenames":  cfg.FileSandbox.RedactFilenames,
	}
	return json.MarshalIndent(payload, "", "  ")
}

// runPOSIXShell executes a short POSIX sh snippet locally on Linux, or inside the default WSL2 distro on Windows.
// Uses `wsl.exe --exec /bin/sh -lc` (NOT `--`) to avoid WSL's default-shell double expansion of `$var`,
// and leaves Stdin = nil when no stdinBytes are supplied to avoid WSL PTY cursor-query hangs.
func runPOSIXShell(ctx context.Context, script string, stdinBytes []byte, extraEnv map[string]string) (stdout string, stderr string, err error) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "wsl.exe", "--exec", "/bin/sh", "-lc", script)
	} else if runtime.GOOS == "linux" {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-lc", script)
	} else {
		return "", "", fmt.Errorf("file sandbox FUSE is supported on Linux and Windows WSL2")
	}
	configureHiddenSandboxCmd(cmd)
	if len(stdinBytes) > 0 {
		cmd.Stdin = bytes.NewReader(stdinBytes)
	} else {
		cmd.Stdin = nil
	}
	if len(extraEnv) > 0 {
		env := append([]string(nil), os.Environ()...)
		for k, v := range extraEnv {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

func candidateRedactfsBinaryPaths() []string {
	var cands []string
	if envBin := strings.TrimSpace(os.Getenv("ASTRORDER_REDACTFS_BIN")); envBin != "" {
		cands = append(cands, ToWSLPOSIXPath(envBin))
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" {
		// Check both repo root and app-server-go subdirectory
		for _, rel := range []string{
			filepath.Join(cwd, "tools", "redactfs-rs", "target", "release", "astrorder-redactfs"),
			filepath.Join(cwd, "..", "tools", "redactfs-rs", "target", "release", "astrorder-redactfs"),
		} {
			cands = append(cands, ToWSLPOSIXPath(rel))
		}
	}
	return cands
}

type posixProbeInfo struct {
	Home       string
	Distro     string
	BinaryPath string
	HasFuse    bool
	HasBwrap   bool
	MountsText string
}

func probePOSIXSandboxEnv(ctx context.Context) (posixProbeInfo, error) {
	var info posixProbeInfo
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return info, fmt.Errorf("unsupported OS: %s", runtime.GOOS)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var checks strings.Builder
	checks.WriteString(`printf 'HOME=%s\n' "$HOME"; `)
	checks.WriteString(`printf 'DISTRO=%s\n' "${WSL_DISTRO_NAME:-}"; `)
	checks.WriteString(`if [ -e /dev/fuse ] && (command -v fusermount3 >/dev/null 2>&1 || command -v fusermount >/dev/null 2>&1); then echo 'FUSE=1'; else echo 'FUSE=0'; fi; `)
	checks.WriteString(`if command -v bwrap >/dev/null 2>&1; then echo 'BWRAP=1'; else echo 'BWRAP=0'; fi; `)
	checks.WriteString(`BIN=""; `)
	checks.WriteString(`for c in "$HOME/.local/bin/astrorder-redactfs" "$HOME/.astrorder/bin/astrorder-redactfs" `)
	for _, cand := range candidateRedactfsBinaryPaths() {
		checks.WriteString(shellSingleQuote(cand))
		checks.WriteByte(' ')
	}
	checks.WriteString(`"$(command -v astrorder-redactfs 2>/dev/null || true)"; do if [ -n "$c" ] && [ -x "$c" ]; then BIN="$c"; break; fi; done; `)
	checks.WriteString(`printf 'BIN=%s\n' "$BIN"; `)
	checks.WriteString(`echo '---MOUNTS---'; grep 'redactfs' /proc/mounts 2>/dev/null || true`)

	out, stderr, err := runPOSIXShell(probeCtx, checks.String(), nil, nil)
	if err != nil && strings.TrimSpace(out) == "" {
		return info, fmt.Errorf("probe sandbox env failed: %v (%s)", err, strings.TrimSpace(stderr))
	}

	inMounts := false
	var mountsLines []string
	for _, rawLine := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "---MOUNTS---" {
			inMounts = true
			continue
		}
		if inMounts {
			if line != "" {
				mountsLines = append(mountsLines, line)
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "HOME="):
			info.Home = strings.TrimPrefix(line, "HOME=")
		case strings.HasPrefix(line, "DISTRO="):
			info.Distro = strings.TrimPrefix(line, "DISTRO=")
		case line == "FUSE=1":
			info.HasFuse = true
		case line == "BWRAP=1":
			info.HasBwrap = true
		case strings.HasPrefix(line, "BIN="):
			info.BinaryPath = strings.TrimPrefix(line, "BIN=")
		}
	}
	info.MountsText = strings.Join(mountsLines, "\n")
	return info, nil
}

func isMountPointActive(mountsText, mountPath string) bool {
	target := path.Clean(strings.TrimSpace(mountPath))
	if target == "" || target == "." || mountsText == "" {
		return false
	}
	for _, line := range strings.Split(mountsText, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && path.Clean(fields[1]) == target {
			return true
		}
	}
	return false
}

// SyncSandboxConfigFile writes Astrorder's latest RedactionConfig JSON to `$HOME/.astrorder/redactfs-config.json`
// so all running `astrorder-redactfs` FUSE mounts hot-reload updated company words within ~1.5s.
func (m *SessionManager) SyncSandboxConfigFile(ctx context.Context, cfg RedactionConfig) (string, error) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return "", nil
	}
	data, err := buildSandboxConfigJSON(cfg)
	if err != nil {
		return "", err
	}
	syncCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	script := `mkdir -p "$HOME/.astrorder" && tmp="$HOME/.astrorder/.redactfs-config.json.tmp" && cat > "$tmp" && mv -f "$tmp" "$HOME/.astrorder/redactfs-config.json" && printf '%s' "$HOME/.astrorder/redactfs-config.json"`
	out, stderr, err := runPOSIXShell(syncCtx, script, data, nil)
	if err != nil {
		return "", fmt.Errorf("sync redactfs config failed: %v (%s)", err, strings.TrimSpace(stderr))
	}
	return strings.TrimSpace(out), nil
}

// GetFileSandboxStatus inspects Linux/WSL2 readiness and live mount states for configured document directories.
func (m *SessionManager) GetFileSandboxStatus(ctx context.Context) FileSandboxStatus {
	cfg := m.GetRedactionConfig(ctx)
	status := FileSandboxStatus{
		Runtime: "unsupported",
		Mounts:  []FileSandboxMountStatus{},
	}
	if runtime.GOOS == "linux" {
		status.Runtime = "linux-fuse"
	} else if runtime.GOOS == "windows" {
		status.Runtime = "wsl-fuse"
	} else {
		status.Detail = "当前系统暂不支持 FUSE 文档沙箱（支持 Linux 与 Windows WSL2）"
		return status
	}

	probe, err := probePOSIXSandboxEnv(ctx)
	if err != nil {
		status.Detail = err.Error()
		return status
	}
	status.WSLDistro = probe.Distro
	status.BinaryFound = probe.BinaryPath != ""
	status.BinaryPath = probe.BinaryPath
	status.FuseAvailable = probe.HasFuse
	status.BwrapAvailable = probe.HasBwrap
	status.Supported = probe.HasFuse && probe.BinaryPath != ""
	if probe.Home != "" {
		status.ConfigFilePath = strings.TrimRight(probe.Home, "/") + "/.astrorder/redactfs-config.json"
	}
	if !probe.HasFuse {
		status.Detail = "未检测到 /dev/fuse 或 fusermount3（请安装 fuse3）"
	} else if !status.BinaryFound {
		status.Detail = "未检测到 astrorder-redactfs 二进制（请先编译 tools/redactfs-rs 或放置于 ~/.local/bin/astrorder-redactfs）"
	}

	for _, mnt := range cfg.FileSandbox.Mounts {
		posixSrc := ToWSLPOSIXPath(mnt.SourcePath)
		mntPath := strings.TrimSpace(mnt.MountPath)
		if mntPath == "" {
			mntPath = defaultSandboxMountPath(probe.Home, mnt.ID, mnt.SourcePath)
		} else {
			mntPath = ToWSLPOSIXPath(mntPath)
		}
		mounted := isMountPointActive(probe.MountsText, mntPath)
		unc := ""
		if runtime.GOOS == "windows" && probe.Distro != "" {
			unc = posixToWSLUNC(probe.Distro, mntPath)
		}
		status.Mounts = append(status.Mounts, FileSandboxMountStatus{
			ID:              mnt.ID,
			SourcePath:      mnt.SourcePath,
			POSIXSourcePath: posixSrc,
			MountPath:       mntPath,
			WindowsMountUNC: unc,
			Note:            mnt.Note,
			Mounted:         mounted,
			ExecCommand:     buildSandboxExecCommand(probe.BinaryPath, posixSrc, status.ConfigFilePath),
		})
	}
	return status
}

// MountFileSandboxDir mounts (or ensures mounted) a document directory through astrorder-redactfs,
// persists the mount in RedactionConfig, syncs the live config file, and connects telemetry back to Astrorder.
func (m *SessionManager) MountFileSandboxDir(
	ctx context.Context,
	mountID string,
	sourcePath string,
	mountPath string,
	note string,
	apiURL string,
	apiToken string,
) (FileSandboxStatus, RedactionConfig, error) {
	cfg := m.GetRedactionConfig(ctx)
	probe, err := probePOSIXSandboxEnv(ctx)
	if err != nil {
		return m.GetFileSandboxStatus(ctx), cfg, err
	}
	if !probe.HasFuse {
		return m.GetFileSandboxStatus(ctx), cfg, fmt.Errorf("未检测到 /dev/fuse 或 fusermount3，无法挂载文档脱敏沙箱")
	}
	if probe.BinaryPath == "" {
		return m.GetFileSandboxStatus(ctx), cfg, fmt.Errorf("未找到 astrorder-redactfs 可执行文件")
	}

	// Find existing or create new mount entry
	idx := -1
	cleanID := strings.TrimSpace(mountID)
	cleanSrc := strings.TrimSpace(sourcePath)
	for i, existing := range cfg.FileSandbox.Mounts {
		if (cleanID != "" && existing.ID == cleanID) || (cleanSrc != "" && strings.EqualFold(existing.SourcePath, cleanSrc)) {
			idx = i
			break
		}
	}
	if idx < 0 {
		if cleanSrc == "" {
			return m.GetFileSandboxStatus(ctx), cfg, fmt.Errorf("请填写需要保护的文档目录路径")
		}
		if cleanID == "" {
			cleanID = randomShortID("mnt")
		}
		cfg.FileSandbox.Mounts = append(cfg.FileSandbox.Mounts, RedactionFileSandboxMount{
			ID:         cleanID,
			SourcePath: cleanSrc,
			MountPath:  strings.TrimSpace(mountPath),
			Note:       strings.TrimSpace(note),
			Enabled:    true,
		})
		idx = len(cfg.FileSandbox.Mounts) - 1
	} else {
		if cleanSrc != "" {
			cfg.FileSandbox.Mounts[idx].SourcePath = cleanSrc
		}
		if strings.TrimSpace(mountPath) != "" {
			cfg.FileSandbox.Mounts[idx].MountPath = strings.TrimSpace(mountPath)
		}
		if strings.TrimSpace(note) != "" {
			cfg.FileSandbox.Mounts[idx].Note = strings.TrimSpace(note)
		}
		cfg.FileSandbox.Mounts[idx].Enabled = true
	}

	entry := &cfg.FileSandbox.Mounts[idx]
	posixSrc := ToWSLPOSIXPath(entry.SourcePath)
	posixMnt := strings.TrimSpace(entry.MountPath)
	if posixMnt == "" {
		posixMnt = defaultSandboxMountPath(probe.Home, entry.ID, entry.SourcePath)
		entry.MountPath = posixMnt
	} else {
		posixMnt = ToWSLPOSIXPath(posixMnt)
		entry.MountPath = posixMnt
	}

	cfg.FileSandbox.Enabled = true
	savedCfg, err := m.SaveRedactionConfig(ctx, cfg)
	if err != nil {
		return m.GetFileSandboxStatus(ctx), cfg, err
	}

	cfgPath, err := m.SyncSandboxConfigFile(ctx, savedCfg)
	if err != nil {
		return m.GetFileSandboxStatus(ctx), savedCfg, err
	}

	// Already mounted? Just return updated status (config hot-reloads automatically).
	if isMountPointActive(probe.MountsText, posixMnt) {
		return m.GetFileSandboxStatus(ctx), savedCfg, nil
	}

	wsLabel := path.Base(posixSrc)
	if wsLabel == "" || wsLabel == "/" || wsLabel == "." {
		wsLabel = "local-docs"
	}
	logFile := fmt.Sprintf("/tmp/astrorder-redactfs-%s.log", sandboxSlug(entry.SourcePath, entry.ID))

	// Verify source exists, create mountpoint, spawn detached daemon without putting token on CLI args.
	script := fmt.Sprintf(
		`if [ ! -d %s ]; then echo "源目录不存在: %s" >&2; exit 2; fi; `+
			`mkdir -p %s; `+
			`IFS= read -r ASTRORDER_API_TOKEN || true; export ASTRORDER_API_TOKEN; `+
			`nohup %s mount --source %s --mountpoint %s --config %s --api-url %s --workspace-label %s --agent-name %s > %s 2>&1 </dev/null & `+
			`for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do `+
			`  if grep -F %s /proc/mounts >/dev/null 2>&1; then echo "MOUNTED_OK"; exit 0; fi; `+
			`  sleep 0.15; `+
			`done; `+
			`cat %s >&2; exit 1`,
		shellSingleQuote(posixSrc),
		strings.ReplaceAll(posixSrc, `"`, `'`),
		shellSingleQuote(posixMnt),
		shellSingleQuote(probe.BinaryPath),
		shellSingleQuote(posixSrc),
		shellSingleQuote(posixMnt),
		shellSingleQuote(cfgPath),
		shellSingleQuote(apiURL),
		shellSingleQuote(wsLabel),
		shellSingleQuote("文档沙箱"),
		shellSingleQuote(logFile),
		shellSingleQuote(posixMnt),
		shellSingleQuote(logFile),
	)

	mountCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, stderr, runErr := runPOSIXShell(mountCtx, script, []byte(apiToken+"\n"), nil)
	if runErr != nil {
		msg := strings.TrimSpace(stderr)
		if msg == "" {
			msg = runErr.Error()
		}
		return m.GetFileSandboxStatus(ctx), savedCfg, fmt.Errorf("挂载文档脱敏沙箱失败: %s", msg)
	}
	return m.GetFileSandboxStatus(ctx), savedCfg, nil
}

// UnmountFileSandboxDir cleanly unmounts a FUSE mountpoint and optionally removes it from saved config.
func (m *SessionManager) UnmountFileSandboxDir(
	ctx context.Context,
	mountID string,
	removeFromConfig bool,
) (FileSandboxStatus, RedactionConfig, error) {
	cfg := m.GetRedactionConfig(ctx)
	probe, _ := probePOSIXSandboxEnv(ctx)

	cleanID := strings.TrimSpace(mountID)
	var targetMnt string
	nextMounts := make([]RedactionFileSandboxMount, 0, len(cfg.FileSandbox.Mounts))
	for _, item := range cfg.FileSandbox.Mounts {
		if item.ID == cleanID {
			if strings.TrimSpace(item.MountPath) != "" {
				targetMnt = ToWSLPOSIXPath(item.MountPath)
			} else {
				targetMnt = defaultSandboxMountPath(probe.Home, item.ID, item.SourcePath)
			}
			if !removeFromConfig {
				item.Enabled = false
				nextMounts = append(nextMounts, item)
			}
			continue
		}
		nextMounts = append(nextMounts, item)
	}

	if targetMnt != "" {
		unmountCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		script := fmt.Sprintf(
			`if grep -F %s /proc/mounts >/dev/null 2>&1; then (fusermount3 -u %s || fusermount -u %s || fusermount3 -uz %s); fi`,
			shellSingleQuote(targetMnt),
			shellSingleQuote(targetMnt),
			shellSingleQuote(targetMnt),
			shellSingleQuote(targetMnt),
		)
		_, stderr, err := runPOSIXShell(unmountCtx, script, nil, nil)
		if err != nil {
			return m.GetFileSandboxStatus(ctx), cfg, fmt.Errorf("卸载失败: %s (%v)", strings.TrimSpace(stderr), err)
		}
	}

	cfg.FileSandbox.Mounts = nextMounts
	savedCfg, err := m.SaveRedactionConfig(ctx, cfg)
	if err != nil {
		return m.GetFileSandboxStatus(ctx), cfg, err
	}
	return m.GetFileSandboxStatus(ctx), savedCfg, nil
}
