package bots

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	tailcatLatestReleaseAPI = "https://api.github.com/repos/tailscale/tailcat/releases/latest"
	maxTailcatArchiveBytes  = 80 << 20 // 80 MiB safety ceiling
)

// TailcatStatus reports whether the standalone tailcat CLI is available on the host.
type TailcatStatus struct {
	Installed  bool   `json:"installed"`
	Path       string `json:"path,omitempty"`
	Version    string `json:"version,omitempty"`
	Source     string `json:"source,omitempty"` // "managed", "path", "scoop", "homebrew", "go_bin"
	InstallDir string `json:"install_dir,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Error      string `json:"error,omitempty"`
}

func managedTailcatBinDir(dataDir string) string {
	if strings.TrimSpace(dataDir) != "" {
		return filepath.Join(filepath.Clean(dataDir), "bin")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if runtime.GOOS == "windows" {
			if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
				return filepath.Join(localAppData, "Astrorder", "bin")
			}
		}
		return filepath.Join(home, ".local", "bin")
	}
	return ""
}

func tailcatBinaryFileName() string {
	if runtime.GOOS == "windows" {
		return "tailcat.exe"
	}
	return "tailcat"
}

// DetectTailcat locates an installed tailcat binary on the host machine and probes its version.
func DetectTailcat(ctx context.Context, dataDir string) TailcatStatus {
	binDir := managedTailcatBinDir(dataDir)
	binName := tailcatBinaryFileName()
	status := TailcatStatus{
		InstallDir: binDir,
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
	}

	type candidate struct {
		path   string
		source string
	}
	candidates := make([]candidate, 0, 8)
	if binDir != "" {
		candidates = append(candidates, candidate{path: filepath.Join(binDir, binName), source: "managed"})
	}
	if looked, err := exec.LookPath(binName); err == nil && strings.TrimSpace(looked) != "" {
		candidates = append(candidates, candidate{path: looked, source: "path"})
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if runtime.GOOS == "windows" {
			candidates = append(candidates,
				candidate{path: filepath.Join(home, "scoop", "shims", "tailcat.exe"), source: "scoop"},
				candidate{path: filepath.Join(home, "go", "bin", "tailcat.exe"), source: "go_bin"},
			)
		} else {
			candidates = append(candidates,
				candidate{path: filepath.Join(home, ".local", "bin", "tailcat"), source: "local_bin"},
				candidate{path: filepath.Join(home, "go", "bin", "tailcat"), source: "go_bin"},
				candidate{path: "/opt/homebrew/bin/tailcat", source: "homebrew"},
				candidate{path: "/usr/local/bin/tailcat", source: "path"},
			)
		}
	}

	seen := map[string]struct{}{}
	for _, c := range candidates {
		clean := filepath.Clean(c.path)
		key := strings.ToLower(clean)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			continue
		}
		ver := probeTailcatVersion(ctx, clean)
		status.Installed = true
		status.Path = clean
		status.Source = c.source
		status.Version = ver
		return status
	}
	return status
}

func probeTailcatVersion(ctx context.Context, binPath string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for _, args := range [][]string{{"version"}, {"--version"}} {
		cmd := exec.CommandContext(probeCtx, binPath, args...)
		configureHiddenChildProcess(cmd)
		out, err := cmd.CombinedOutput()
		text := firstNonEmptyLine(strings.TrimSpace(string(out)), "")
		if err == nil && text != "" {
			return truncateRunes(text, 80)
		}
		if text != "" && strings.Contains(strings.ToLower(text), "tailcat") {
			return truncateRunes(text, 80)
		}
	}
	return ""
}

// InstallTailcat downloads the latest official GitHub release of tailscale/tailcat
// for the current OS/Arch into Astrorder's managed bin directory.
func InstallTailcat(ctx context.Context, client *http.Client, dataDir string) (TailcatStatus, error) {
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	binDir := managedTailcatBinDir(dataDir)
	if binDir == "" {
		return TailcatStatus{}, fmt.Errorf("无法确定本机 tailcat 安装目录")
	}
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return TailcatStatus{}, fmt.Errorf("创建安装目录失败: %w", err)
	}

	releaseURL := tailcatLatestReleaseAPI
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releaseURL, nil)
	if err != nil {
		return TailcatStatus{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Astrorder-BotShare/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return TailcatStatus{}, fmt.Errorf("获取 tailcat 发布信息失败（请检查网络是否可访问 GitHub）: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return TailcatStatus{}, fmt.Errorf("GitHub Releases 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var release struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&release); err != nil {
		return TailcatStatus{}, fmt.Errorf("解析 GitHub Release 元数据失败: %w", err)
	}

	assetName, downloadURL := selectTailcatReleaseAsset(release.Assets, runtime.GOOS, runtime.GOARCH)
	if downloadURL == "" {
		return TailcatStatus{}, fmt.Errorf("未在 tailcat %s 发布包中找到适配 %s/%s 的二进制", release.TagName, runtime.GOOS, runtime.GOARCH)
	}

	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return TailcatStatus{}, err
	}
	dlReq.Header.Set("User-Agent", "Astrorder-BotShare/1.0")
	dlResp, err := client.Do(dlReq)
	if err != nil {
		return TailcatStatus{}, fmt.Errorf("下载 %s 失败: %w", assetName, err)
	}
	defer dlResp.Body.Close()
	if dlResp.StatusCode < 200 || dlResp.StatusCode >= 300 {
		return TailcatStatus{}, fmt.Errorf("下载 %s 返回 HTTP %d", assetName, dlResp.StatusCode)
	}
	archiveBytes, err := io.ReadAll(io.LimitReader(dlResp.Body, maxTailcatArchiveBytes+1))
	if err != nil {
		return TailcatStatus{}, fmt.Errorf("读取 %s 失败: %w", assetName, err)
	}
	if len(archiveBytes) == 0 || len(archiveBytes) > maxTailcatArchiveBytes {
		return TailcatStatus{}, fmt.Errorf("下载文件 %s 体积异常", assetName)
	}

	binName := tailcatBinaryFileName()
	binBytes, err := extractTailcatBinary(assetName, archiveBytes, binName)
	if err != nil {
		return TailcatStatus{}, err
	}

	dstPath := filepath.Join(binDir, binName)
	tmpPath := dstPath + ".tmp-" + randomHex(3)
	if err := os.WriteFile(tmpPath, binBytes, 0o755); err != nil {
		return TailcatStatus{}, fmt.Errorf("写入 tailcat 可执行文件失败: %w", err)
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(dstPath)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		return TailcatStatus{}, fmt.Errorf("落盘 tailcat 失败: %w", err)
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(dstPath, 0o755)
	}

	status := DetectTailcat(ctx, dataDir)
	if status.Version == "" && release.TagName != "" {
		status.Version = release.TagName
	}
	return status, nil
}

func selectTailcatReleaseAsset(assets []struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}, goos, goarch string) (string, string) {
	osToken := strings.ToLower(goos)
	archTokens := []string{strings.ToLower(goarch)}
	switch archTokens[0] {
	case "amd64":
		archTokens = append(archTokens, "x86_64")
	case "arm64":
		archTokens = append(archTokens, "aarch64")
	}

	preferExt := ".tar.gz"
	if osToken == "windows" {
		preferExt = ".zip"
	}

	matchesArch := func(lower string) bool {
		for _, tok := range archTokens {
			if strings.Contains(lower, tok) {
				return true
			}
		}
		return false
	}

	// Pass 1: preferred archive extension (.zip on Windows, .tar.gz on Unix)
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if !strings.Contains(lower, osToken) || !matchesArch(lower) {
			continue
		}
		if strings.HasSuffix(lower, preferExt) {
			return a.Name, a.BrowserDownloadURL
		}
	}
	// Pass 2: raw binary or alternate archive
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		if !strings.Contains(lower, osToken) || !matchesArch(lower) {
			continue
		}
		if strings.HasSuffix(lower, ".deb") || strings.HasSuffix(lower, ".rpm") || strings.HasSuffix(lower, ".sha256") || strings.HasSuffix(lower, ".sig") {
			continue
		}
		return a.Name, a.BrowserDownloadURL
	}
	return "", ""
}

func extractTailcatBinary(assetName string, archiveBytes []byte, targetName string) ([]byte, error) {
	lower := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
		if err != nil {
			return nil, fmt.Errorf("解压 %s 失败: %w", assetName, err)
		}
		for _, f := range zr.File {
			if f.FileInfo().IsDir() {
				continue
			}
			if strings.EqualFold(filepath.Base(f.Name), targetName) {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, maxTailcatArchiveBytes))
			}
		}
		return nil, fmt.Errorf("压缩包 %s 中未找到 %s", assetName, targetName)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz"):
		gz, err := gzip.NewReader(bytes.NewReader(archiveBytes))
		if err != nil {
			return nil, fmt.Errorf("解压 gzip %s 失败: %w", assetName, err)
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("读取 tar %s 失败: %w", assetName, err)
			}
			if hdr.Typeflag != tar.TypeReg {
				continue
			}
			if strings.EqualFold(filepath.Base(hdr.Name), targetName) {
				return io.ReadAll(io.LimitReader(tr, maxTailcatArchiveBytes))
			}
		}
		return nil, fmt.Errorf("归档 %s 中未找到 %s", assetName, targetName)
	default:
		// Raw executable asset
		return archiveBytes, nil
	}
}
