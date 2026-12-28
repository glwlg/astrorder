package chat

import (
	"bytes"
	"context"
	"encoding/binary"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

// Testable hooks for cross-platform workspace opening.
var (
	runtimeGOOSFunc          = func() string { return runtime.GOOS }
	defaultWSLDistroFunc     = detectDefaultWSLDistro
	openPathFunc             = func(path string) error { return mygo.Shell.OpenPath(path) }
	openPlatformFallbackFunc = openPathWithPlatformFallback
)

func isSSHConnectionID(connID string) bool {
	lc := strings.ToLower(strings.TrimSpace(connID))
	return strings.HasPrefix(lc, "ssh:") || strings.HasPrefix(lc, "ssh-")
}

func extractWSLDistroFromConnID(connID string) string {
	trimmed := strings.TrimSpace(connID)
	if len(trimmed) > 4 && strings.EqualFold(trimmed[:4], "wsl:") {
		return strings.TrimSpace(trimmed[4:])
	}
	return ""
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// parseWSLDistroList parses output from `wsl.exe -l -q`, stripping UTF-16LE NUL bytes,
// UTF-16LE/UTF-8 BOMs, leading '*' markers, and blank lines, returning the default distro.
func parseWSLDistroList(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	hasUTF16BOM := len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE
	hasNUL := bytes.IndexByte(raw, 0) >= 0
	if hasUTF16BOM || (hasNUL && len(raw) >= 2) {
		data := raw
		if hasUTF16BOM {
			data = data[2:]
		}
		if len(data)%2 == 0 {
			u16 := make([]uint16, len(data)/2)
			for i := 0; i < len(u16); i++ {
				u16[i] = binary.LittleEndian.Uint16(data[i*2 : i*2+2])
			}
			text = string(utf16.Decode(u16))
		} else {
			text = string(bytes.ReplaceAll(data, []byte{0}, nil))
		}
	} else {
		text = string(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	}

	for _, line := range strings.Split(text, "\n") {
		clean := strings.TrimSpace(strings.Trim(line, "\r\x00\ufeff"))
		clean = strings.TrimSpace(strings.TrimPrefix(clean, "*"))
		if clean == "" {
			continue
		}
		return clean
	}
	return ""
}

// extractWSLDistroFromEnvironments picks the best WSL distro name from GET /api/v1/environments.
func extractWSLDistroFromEnvironments(envs []api.EnvironmentInfo) string {
	var fallbackName string
	for _, env := range envs {
		if !strings.EqualFold(strings.TrimSpace(env.Kind), "wsl") {
			continue
		}
		if d := extractWSLDistroFromConnID(env.ID); d != "" {
			return d
		}
		name := strings.TrimSpace(env.Name)
		if name == "" {
			continue
		}
		// Normalize labels like "WSL · Ubuntu-26.04" or "WSL (Ubuntu-26.04)".
		lower := strings.ToLower(name)
		switch {
		case strings.HasPrefix(lower, "wsl · "):
			name = strings.TrimSpace(name[len("WSL · "):])
		case strings.HasPrefix(lower, "wsl·"):
			name = strings.TrimSpace(name[len("WSL·"):])
		case strings.HasPrefix(lower, "wsl:"):
			name = strings.TrimSpace(name[4:])
		case strings.HasPrefix(lower, "wsl - "):
			name = strings.TrimSpace(name[6:])
		case strings.HasPrefix(lower, "wsl (") && strings.HasSuffix(name, ")"):
			name = strings.TrimSpace(name[5 : len(name)-1])
		}
		if name != "" && !strings.EqualFold(name, "wsl") && fallbackName == "" {
			fallbackName = name
		}
	}
	return fallbackName
}

// resolveWorkspaceOpenTarget resolves a session workspace path to a platform-openable path
// (including Windows UNC paths for WSL POSIX workspaces and drive paths for /mnt/<drive>).
// When the workspace belongs to an SSH remote connection, it returns ("", true).
func resolveWorkspaceOpenTarget(goos, ws, sessConnID, agentConnID, envDistro string) (resolvedPath string, isSSH bool) {
	ws = strings.TrimSpace(ws)
	if ws == "" {
		return "", false
	}
	if isSSHConnectionID(sessConnID) || isSSHConnectionID(agentConnID) {
		return "", true
	}

	if goos != "windows" {
		return ws, false
	}

	// Already a UNC path (e.g. \\wsl.localhost\Ubuntu\... or //wsl.localhost/...)
	if strings.HasPrefix(ws, `\\`) || strings.HasPrefix(ws, "//") {
		return strings.ReplaceAll(ws, "/", `\`), false
	}

	// WSL Windows mount path: /mnt/<single-letter> or /mnt/<single-letter>/...
	if len(ws) >= 6 && strings.EqualFold(ws[:5], "/mnt/") && isASCIIAlpha(ws[5]) && (len(ws) == 6 || ws[6] == '/') {
		drive := strings.ToUpper(ws[5:6])
		rest := ""
		if len(ws) > 6 {
			rest = strings.TrimLeft(ws[6:], "/")
			rest = strings.TrimRight(rest, "/")
		}
		if rest == "" {
			return drive + `:\`, false
		}
		return drive + `:\` + strings.ReplaceAll(rest, "/", `\`), false
	}

	// WSL POSIX path: /home/... or /
	if strings.HasPrefix(ws, "/") {
		distro := extractWSLDistroFromConnID(sessConnID)
		if distro == "" {
			distro = extractWSLDistroFromConnID(agentConnID)
		}
		if distro == "" {
			distro = strings.TrimSpace(envDistro)
		}
		if distro == "" && defaultWSLDistroFunc != nil {
			distro = strings.TrimSpace(defaultWSLDistroFunc())
		}
		if distro == "" {
			return ws, false
		}
		rel := strings.Trim(ws, "/")
		if rel == "" {
			return `\\wsl.localhost\` + distro, false
		}
		return `\\wsl.localhost\` + distro + `\` + strings.ReplaceAll(rel, "/", `\`), false
	}

	// Standard Windows path (C:/Projects/foo or P:\bar)
	return strings.ReplaceAll(ws, "/", `\`), false
}

func (v *View) cachedWSLDistro(ctx context.Context) string {
	v.changesMu.RLock()
	fetched := v.wslEnvFetched
	distro := v.wslEnvDistro
	v.changesMu.RUnlock()
	if fetched || v.client == nil {
		return distro
	}
	envs, err := v.client.ListEnvironments(ctx)
	if err == nil {
		distro = extractWSLDistroFromEnvironments(envs)
		v.changesMu.Lock()
		v.wslEnvDistro = distro
		v.wslEnvFetched = true
		v.changesMu.Unlock()
	}
	return distro
}

// openWorkspaceFolder resolves and opens the active session's workspace directory across
// Windows (local, /mnt/<drive>, WSL UNC), Linux/macOS, SSH remote (Sidecar Files), and WASM.
func (v *View) openWorkspaceFolder(snap viewSnapshot) {
	ws := strings.TrimSpace(snap.Session.Workspace)
	if ws == "" {
		ws = strings.TrimSpace(snap.Project.Workspace)
	}
	if ws == "" {
		v.store.PushToast("当前会话未绑定工作区路径", state.ToastWarning, 2500*time.Millisecond)
		v.invalidate()
		return
	}

	if isSSHConnectionID(snap.Session.ConnectionID) || isSSHConnectionID(snap.Agent.ConnectionID) {
		v.openSidecar(state.SidecarFiles)
		v.store.PushToast("远程 SSH 目录暂不支持用本机资源管理器打开，已打开右侧文件树", state.ToastInfo, 3500*time.Millisecond)
		v.invalidate()
		return
	}

	goos := runtimeGOOSFunc()
	sessID := snap.Session.ID
	sessConn := snap.Session.ConnectionID
	agentConn := snap.Agent.ConnectionID

	go func() {
		if goos == "js" {
			if v.client == nil {
				v.store.PushToast("打开工作区失败：未连接后端服务", state.ToastWarning, 3*time.Second)
				v.invalidate()
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := v.client.OpenSystemFile(ctx, ws, "open", sessID, sessConn); err != nil {
				v.store.PushToast("打开工作区失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
				v.invalidate()
			}
			return
		}

		if goos == "windows" {
			envDistro := ""
			if strings.HasPrefix(ws, "/") &&
				extractWSLDistroFromConnID(sessConn) == "" &&
				extractWSLDistroFromConnID(agentConn) == "" {
				ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				envDistro = v.cachedWSLDistro(ctx)
				cancel()
			}
			target, isSSH := resolveWorkspaceOpenTarget("windows", ws, sessConn, agentConn, envDistro)
			if isSSH {
				v.openSidecar(state.SidecarFiles)
				v.store.PushToast("远程 SSH 目录暂不支持用本机资源管理器打开，已打开右侧文件树", state.ToastInfo, 3500*time.Millisecond)
				v.invalidate()
				return
			}
			if err := openPathFunc(target); err != nil {
				if fbErr := openPlatformFallbackFunc(target); fbErr != nil {
					v.store.PushToast("打开工作区失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
					v.invalidate()
				}
			}
			return
		}

		// Linux / macOS / other native platforms
		if err := openPathFunc(ws); err != nil {
			if v.client != nil {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				_, apiErr := v.client.OpenSystemFile(ctx, ws, "open", sessID, sessConn)
				cancel()
				if apiErr == nil {
					return
				}
			}
			v.store.PushToast("打开工作区失败："+err.Error(), state.ToastWarning, 3500*time.Millisecond)
			v.invalidate()
		}
	}()
}
