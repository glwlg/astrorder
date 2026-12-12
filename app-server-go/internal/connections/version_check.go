package connections

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/envtarget"
)

type VersionCheck struct {
	Current   string
	Latest    string
	HasUpdate bool
	Error     string
}

type UpgradeVersionInspector interface {
	CheckUpgrade(context.Context, string, string, map[string]any) VersionCheck
}

func (e *NativeVersionExecutor) CheckUpgrade(ctx context.Context, kind, connID string, conn map[string]any) VersionCheck {
	if kind == "grok" {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var cmd *exec.Cmd
		if connID != "" && connID != "local" {
			target, args, err := sshProbeTarget(conn)
			if err != nil {
				return VersionCheck{Error: err.Error()}
			}
			binary := e.SSHBinary
			if binary == "" {
				binary = "ssh"
			}
			cmd = exec.CommandContext(ctx, binary, append(args, target, remoteAgentSetup(kind)+`exec "$p" update --check --json`)...)
		} else {
			binary, err := localAgentExecutable(ctx, kind)
			if err != nil {
				return VersionCheck{Error: err.Error()}
			}
			cmd = exec.CommandContext(ctx, binary, "update", "--check", "--json")
			cmd.Env = envtarget.LocalChildEnv(os.Environ(), binary)
		}
		configureChildProcess(cmd)
		out, err := cmd.Output()
		if err != nil {
			return VersionCheck{Error: err.Error()}
		}
		return parseGrokVersionCheck(out)
	}
	out, err := e.versionOutput(ctx, kind, connID, conn)
	if err != nil {
		return VersionCheck{Error: err.Error()}
	}
	current, upToDate, err := parseAgentVersionOutput(kind, out)
	if err != nil {
		return VersionCheck{Error: err.Error()}
	}
	var url string
	switch kind {
	case "codex":
		url = "https://registry.npmjs.org/@openai/codex/latest"
	case "hermes":
		if strings.Contains(out, "· canary") || strings.Contains(out, "· upstream") {
			if upToDate {
				return VersionCheck{Current: current, Latest: current}
			}
			return VersionCheck{Current: current, Error: "Hermes 非稳定通道，请使用 hermes update --check 检查"}
		}
		url = "https://api.github.com/repos/NousResearch/hermes-agent/releases/latest"
	case "antigravity":
		platform := agyPlatform(connID, out)
		if platform == "" {
			return VersionCheck{Current: current, Error: "无法识别 Antigravity 目标平台"}
		}
		url = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app/manifests/" + platform + ".json"
	}
	latest := e.releases[url]
	if latest == "" {
		latest, err = fetchLatest(ctx, http.DefaultClient, kind, url)
		if err != nil {
			return VersionCheck{Current: current, Error: err.Error()}
		}
		if e.releases != nil {
			e.releases[url] = latest
		}
	}
	return compareVersionCheck(current, latest)
}

// Match Google's CLI installer. The manifest is for the target, not the app server.
func agyPlatform(connID, out string) string {
	osName, arch := runtime.GOOS, runtime.GOARCH
	musl := false
	if connID != "" && connID != "local" {
		_, after, ok := strings.Cut(out, "AGY_PLATFORM=")
		line, _, _ := strings.Cut(after, "\n")
		fields := strings.Fields(line)
		if !ok || len(fields) < 2 {
			return ""
		}
		osName, arch = strings.ToLower(fields[0]), fields[1]
		musl = len(fields) == 3 && fields[2] == "musl"
	} else if osName == "linux" {
		_, x := os.Stat("/lib/libc.musl-x86_64.so.1")
		_, a := os.Stat("/lib/libc.musl-aarch64.so.1")
		musl = x == nil || a == nil
	}
	if osName != "linux" && osName != "darwin" && osName != "windows" {
		return ""
	}
	switch arch {
	case "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	default:
		return ""
	}
	if osName == "linux" && musl {
		arch += "_musl"
	}
	return osName + "_" + arch
}

func fetchLatest(ctx context.Context, client *http.Client, kind, url string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cache-Control", "no-cache")
	response, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("查询 %s 发布版本: %w", kind, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("查询 %s 发布版本: HTTP %d", kind, response.StatusCode)
	}
	var body struct {
		Version string `json:"version"`
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); err != nil {
		return "", err
	}
	if kind == "hermes" {
		body.Version = strings.TrimPrefix(body.TagName, "v")
	}
	if _, _, ok := splitVersion(body.Version); !ok {
		return "", fmt.Errorf("无效的 %s 发布版本", kind)
	}
	return body.Version, nil
}

func parseGrokVersionCheck(out []byte) VersionCheck {
	var body struct {
		Current   string `json:"currentVersion"`
		Latest    string `json:"latestVersion"`
		Available *bool  `json:"updateAvailable"`
		Error     string `json:"error"`
	}
	if err := json.Unmarshal(out, &body); err != nil {
		return VersionCheck{Error: "无法解析 Grok 原生更新检查: " + err.Error()}
	}
	result := compareVersionCheck(body.Current, body.Latest)
	if body.Error != "" {
		result.Error = body.Error
		result.HasUpdate = false
	}
	if body.Available == nil {
		result.Error = "Grok 未返回更新检查结果"
		result.HasUpdate = false
	}
	if body.Available != nil && !*body.Available {
		result.HasUpdate = false
	}
	return result
}

func splitVersion(value string) ([]int, string, bool) {
	value = strings.TrimPrefix(value, "v")
	value = strings.SplitN(value, "+", 2)[0]
	parts := strings.SplitN(value, "-", 2)
	numbers := strings.Split(parts[0], ".")
	if len(numbers) != 3 {
		return nil, "", false
	}
	core := make([]int, 3)
	for i, n := range numbers {
		v, err := strconv.Atoi(n)
		if err != nil || v < 0 {
			return nil, "", false
		}
		core[i] = v
	}
	pre := ""
	if len(parts) == 2 {
		pre = parts[1]
		if pre == "" {
			return nil, "", false
		}
	}
	return core, pre, true
}

func compareVersionCheck(current, latest string) VersionCheck {
	result := VersionCheck{Current: current, Latest: latest}
	a, ap, ok := splitVersion(current)
	b, bp, bok := splitVersion(latest)
	if !ok || !bok {
		result.Error = "无法比较实际版本号"
		return result
	}
	for i := range a {
		if a[i] != b[i] {
			result.HasUpdate = a[i] < b[i]
			return result
		}
	}
	if ap == bp || bp != "" && ap == "" {
		return result
	}
	if bp == "" {
		result.HasUpdate = true
		return result
	}
	aa, bb := strings.Split(ap, "."), strings.Split(bp, ".")
	for i := 0; i < len(aa) && i < len(bb); i++ {
		if aa[i] == bb[i] {
			continue
		}
		an, ae := strconv.Atoi(aa[i])
		bn, be := strconv.Atoi(bb[i])
		if ae == nil && be == nil {
			result.HasUpdate = an < bn
		} else if ae == nil {
			result.HasUpdate = true
		} else if be != nil {
			result.HasUpdate = aa[i] < bb[i]
		}
		return result
	}
	result.HasUpdate = len(aa) < len(bb)
	return result
}
