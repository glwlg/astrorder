package antigravity

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"astrorder.dev/session-daemon/internal/process"
)

const (
	agyDisableAutoUpdateEnv = "AGY_CLI_DISABLE_AUTO_UPDATE"
	localBinaryProbeTTL     = 3 * time.Second
	remoteBinaryProbeTTL    = 5 * time.Second
	remoteBinaryProbeLimit  = 2 * time.Second
)

// agyLocalEnv injects AGY_CLI_DISABLE_AUTO_UPDATE=true into Astrorder-managed local
// agy subprocesses unless the caller or host environment explicitly set it.
func agyLocalEnv(base []string) []string {
	env := process.NativeEnvironment(base)
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		if strings.EqualFold(strings.TrimSpace(k), agyDisableAutoUpdateEnv) {
			return env
		}
	}
	return append(env, agyDisableAutoUpdateEnv+"=true")
}

// agySSHEnv returns the remote bootstrap env disabling silent agy self-updates
// inside managed SSH ACP/CLI subprocesses unless explicitly disabled in config.
// Note that remote shell values take precedence via ssh.environmentCommand.
func (a *Adapter) agySSHEnv() map[string]string {
	for _, entry := range a.config.Environment {
		k, v, hasEq := strings.Cut(entry, "=")
		if hasEq && strings.EqualFold(strings.TrimSpace(k), agyDisableAutoUpdateEnv) {
			trimmed := strings.TrimSpace(v)
			if trimmed == "" || strings.EqualFold(trimmed, "false") || trimmed == "0" {
				return nil
			}
			return map[string]string{agyDisableAutoUpdateEnv: trimmed}
		}
	}
	return map[string]string{agyDisableAutoUpdateEnv: "true"}
}

// localBinaryFingerprint returns a stable on-disk identity string (size + mtime_ns + unix inode)
// for the resolved executable path, or "" if the file cannot be inspected.
func localBinaryFingerprint(executable string) string {
	exe := strings.TrimSpace(executable)
	if exe == "" {
		return ""
	}
	resolved := exe
	if !strings.ContainsAny(exe, `/\`) {
		if found, err := exec.LookPath(exe); err == nil && found != "" {
			resolved = found
		}
	}
	info, err := os.Stat(resolved)
	if err != nil || info == nil || info.IsDir() {
		return ""
	}
	id := fileInodeIdentity(info)
	if id != "" {
		return fmt.Sprintf("%d:%d:%s", info.Size(), info.ModTime().UnixNano(), id)
	}
	return fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
}

// probeBinaryFingerprint inspects the current on-disk agy binary (local or via SSH helper)
// with short TTL caching so idle turns can detect upgrades before dispatching a prompt.
func (a *Adapter) probeBinaryFingerprint(ctx context.Context, bypassCache bool) string {
	if strings.TrimSpace(a.config.Executable) == "" {
		return ""
	}
	ttl := localBinaryProbeTTL
	if a.sshStarter != nil {
		ttl = remoteBinaryProbeTTL
	}

	a.binaryProbeMu.Lock()
	if a.sshStarter != nil && a.binaryProbeUnsupported {
		a.binaryProbeMu.Unlock()
		return ""
	}
	if !bypassCache && !a.binaryProbeAt.IsZero() && time.Since(a.binaryProbeAt) < ttl {
		cached := a.binaryProbeVal
		a.binaryProbeMu.Unlock()
		return cached
	}
	a.binaryProbeMu.Unlock()

	var fp string
	if a.sshStarter == nil {
		fp = localBinaryFingerprint(a.config.Executable)
	} else if a.remoteHelper != nil {
		probeCtx, cancel := context.WithTimeout(ctx, remoteBinaryProbeLimit)
		resp, err := a.remoteHelper(probeCtx, map[string]any{
			"action":     "binary_fingerprint",
			"executable": a.config.Executable,
		})
		cancel()
		if err != nil {
			lower := strings.ToLower(err.Error())
			if strings.Contains(lower, "unsupported") || strings.Contains(lower, "unknown") || strings.Contains(lower, "unexpected helper action") {
				a.binaryProbeMu.Lock()
				a.binaryProbeUnsupported = true
				a.binaryProbeMu.Unlock()
			}
			return ""
		}
		fp = strings.TrimSpace(str(resp, "fingerprint"))
	} else {
		return ""
	}

	a.binaryProbeMu.Lock()
	a.binaryProbeVal = fp
	a.binaryProbeAt = time.Now()
	a.binaryProbeMu.Unlock()
	return fp
}

// isClientBinaryStale reports whether c was flagged stale (e.g. from a tool/worker
// `.old` error) or whether the on-disk agy executable changed since c launched.
func (a *Adapter) isClientBinaryStale(ctx context.Context, c *acpClient) bool {
	if c == nil || c.exited() {
		return false
	}
	if c.isBinaryStale() {
		return true
	}
	if c.binaryFingerprint == "" {
		return false
	}
	cur := a.probeBinaryFingerprint(ctx, false)
	if cur != "" && cur != c.binaryFingerprint {
		c.markStaleBinary()
		return true
	}
	return false
}

// isStaleWorkerBinaryText detects error strings produced when a running agy process
// tries to re-exec itself via /proc/self/exe after an in-place upgrade deleted `.old`.
func isStaleWorkerBinaryText(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "starting worker") {
		for _, needle := range []string{
			"no such file or directory",
			"cannot find the file",
			"cannot find the path",
			"system cannot find",
			"executable file not found",
			"text file busy",
			".old",
			"(deleted)",
		} {
			if strings.Contains(lower, needle) {
				return true
			}
		}
	}
	if strings.Contains(lower, "fork/exec") && (strings.Contains(lower, ".old") || strings.Contains(lower, "(deleted)")) {
		return true
	}
	if strings.Contains(lower, "createprocess") && strings.Contains(lower, ".old") {
		return true
	}
	return false
}
