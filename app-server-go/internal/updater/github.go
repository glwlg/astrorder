package updater

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
)

var (
	validRepoPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	validSHA256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
	validAssetName     = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type githubReleaseDTO struct {
	TagName     string           `json:"tag_name"`
	Name        string           `json:"name"`
	Body        string           `json:"body"`
	HTMLURL     string           `json:"html_url"`
	Draft       bool             `json:"draft"`
	Prerelease  bool             `json:"prerelease"`
	PublishedAt string           `json:"published_at"`
	Assets      []githubAssetDTO `json:"assets"`
}

type githubAssetDTO struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest,omitempty"`
}

// NormalizeConfig fills defaults and validates repo / URLs.
func NormalizeConfig(cfg Config, defaultRepo string) (Config, error) {
	repo := strings.TrimSpace(cfg.Repo)
	if repo == "" {
		repo = strings.TrimSpace(defaultRepo)
	}
	if repo == "" {
		repo = "glwlg/astrorder"
	}
	if !validRepoPattern.MatchString(repo) {
		return Config{}, fmt.Errorf("无效的 GitHub 仓库格式 %q，应为 owner/repo", repo)
	}
	apiBase := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBase
	}
	if err := validateUpdateURL(apiBase); err != nil {
		return Config{}, fmt.Errorf("无效的 GitHub API 地址: %w", err)
	}
	mirror := strings.TrimSpace(cfg.DownloadMirror)
	if mirror != "" {
		if err := validateMirrorSpec(mirror); err != nil {
			return Config{}, fmt.Errorf("无效的下载加速镜像地址: %w", err)
		}
	}
	return Config{
		Repo:              repo,
		APIBase:           apiBase,
		DownloadMirror:    mirror,
		AutoCheck:         cfg.AutoCheck,
		IncludePrerelease: cfg.IncludePrerelease,
	}, nil
}

func validateUpdateURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return errors.New("必须是有效的绝对 URL")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	if parsed.Scheme == "http" {
		host := parsed.Hostname()
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("仅允许 HTTPS 地址（本地回环测试除外）")
}

func validateMirrorSpec(raw string) error {
	sample := ApplyDownloadMirror("https://github.com/glwlg/astrorder/releases/download/v0.1.0/test.zip", raw)
	if sample == "" {
		return errors.New("镜像模板为空")
	}
	return validateUpdateURL(sample)
}

// ApplyDownloadMirror wraps a GitHub download URL with an optional user-configured proxy/mirror.
func ApplyDownloadMirror(rawURL, mirror string) string {
	m := strings.TrimSpace(mirror)
	if m == "" {
		return ""
	}
	if strings.Contains(m, "{url}") {
		return strings.ReplaceAll(m, "{url}", rawURL)
	}
	lower := strings.ToLower(m)
	if strings.HasSuffix(lower, "/https://") || strings.HasSuffix(lower, "/http://") {
		idx := strings.LastIndex(lower, "/http")
		return m[:idx+1] + rawURL
	}
	return strings.TrimRight(m, "/") + "/" + rawURL
}

// CheckLatest queries GitHub Releases for the latest release matching targetOS/targetArch.
func CheckLatest(ctx context.Context, client *http.Client, cfg Config, currentVersion, targetOS, targetArch string) (*ReleaseInfo, error) {
	if client == nil {
		client = http.DefaultClient
	}
	normCfg, err := NormalizeConfig(cfg, cfg.Repo)
	if err != nil {
		return nil, err
	}

	var release *githubReleaseDTO
	if normCfg.IncludePrerelease {
		endpoint := fmt.Sprintf("%s/repos/%s/releases?per_page=10", normCfg.APIBase, normCfg.Repo)
		body, err := fetchGitHubJSON(ctx, client, endpoint, currentVersion)
		if err != nil {
			return nil, err
		}
		var list []githubReleaseDTO
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("解析 GitHub Release 列表失败: %w", err)
		}
		for i := range list {
			if list[i].Draft {
				continue
			}
			release = &list[i]
			break
		}
	} else {
		endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", normCfg.APIBase, normCfg.Repo)
		body, err := fetchGitHubJSON(ctx, client, endpoint, currentVersion)
		if err != nil {
			return nil, err
		}
		var latest githubReleaseDTO
		if err := json.Unmarshal(body, &latest); err != nil {
			return nil, fmt.Errorf("解析 GitHub Release 元数据失败: %w", err)
		}
		if !latest.Draft {
			release = &latest
		}
	}

	if release == nil {
		return nil, errors.New("GitHub 仓库尚无已发布的 Release")
	}

	ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(release.TagName), "v"), "V")
	if _, err := ParseVersion(ver); err != nil {
		return nil, fmt.Errorf("Release 标签 %q 不是合法语义化版本号: %w", release.TagName, err)
	}

	info := &ReleaseInfo{
		Tag:         release.TagName,
		Version:     ver,
		Name:        strings.TrimSpace(release.Name),
		Notes:       strings.TrimSpace(release.Body),
		HTMLURL:     strings.TrimSpace(release.HTMLURL),
		PublishedAt: strings.TrimSpace(release.PublishedAt),
		Prerelease:  release.Prerelease,
	}
	if info.Name == "" {
		info.Name = info.Tag
	}

	checksums := make(map[string]string)
	var manifest *ReleaseManifest

	assetByName := make(map[string]githubAssetDTO, len(release.Assets))
	for _, a := range release.Assets {
		name := strings.TrimSpace(a.Name)
		if name == "" {
			continue
		}
		assetByName[name] = a
		if digest := strings.TrimSpace(a.Digest); strings.HasPrefix(strings.ToLower(digest), "sha256:") {
			hexDigest := strings.ToLower(strings.TrimPrefix(strings.ToLower(digest), "sha256:"))
			if validSHA256Pattern.MatchString(hexDigest) {
				checksums[name] = hexDigest
			}
		}
	}

	if mAsset, ok := assetByName["release-manifest.json"]; ok && mAsset.BrowserDownloadURL != "" {
		if raw, err := fetchOptionalAssetText(ctx, client, mAsset.BrowserDownloadURL, normCfg.DownloadMirror, currentVersion, 1<<20); err == nil {
			var parsed ReleaseManifest
			if json.Unmarshal(raw, &parsed) == nil {
				manifest = &parsed
				for _, item := range parsed.Assets {
					if item.Filename != "" && validSHA256Pattern.MatchString(item.SHA256) {
						checksums[item.Filename] = strings.ToLower(item.SHA256)
					}
					if item.DmgFilename != "" && validSHA256Pattern.MatchString(item.DmgSHA256) {
						checksums[item.DmgFilename] = strings.ToLower(item.DmgSHA256)
					}
				}
			}
		}
	}

	if sumsAsset, ok := assetByName["SHA256SUMS"]; ok && sumsAsset.BrowserDownloadURL != "" {
		if raw, err := fetchOptionalAssetText(ctx, client, sumsAsset.BrowserDownloadURL, normCfg.DownloadMirror, currentVersion, 256<<10); err == nil {
			for k, v := range parseSHA256Sums(string(raw)) {
				if _, exists := checksums[k]; !exists {
					checksums[k] = v
				}
			}
		}
	}

	primary, manual := selectPlatformAssets(release.Assets, manifest, checksums, targetOS, targetArch)
	info.Asset = primary
	info.ManualAsset = manual
	return info, nil
}

func selectPlatformAssets(assets []githubAssetDTO, manifest *ReleaseManifest, checksums map[string]string, targetOS, targetArch string) (primary *AssetInfo, manual *AssetInfo) {
	platformKey := targetOS + "-" + targetArch
	assetByName := make(map[string]githubAssetDTO, len(assets))
	for _, a := range assets {
		assetByName[a.Name] = a
	}

	// 1. Prefer structured manifest entry if present.
	if manifest != nil {
		if item, ok := manifest.Assets[platformKey]; ok && item.Filename != "" && validAssetName.MatchString(item.Filename) {
			urlStr := strings.TrimSpace(item.URL)
			size := item.Size
			if ga, found := assetByName[item.Filename]; found {
				if urlStr == "" {
					urlStr = ga.BrowserDownloadURL
				}
				if size == 0 {
					size = ga.Size
				}
			}
			if urlStr != "" && validateUpdateURL(urlStr) == nil {
				sha := strings.ToLower(strings.TrimSpace(item.SHA256))
				if sha == "" {
					sha = checksums[item.Filename]
				}
				primary = &AssetInfo{
					Filename: item.Filename,
					URL:      urlStr,
					SHA256:   sha,
					Size:     size,
					Kind:     item.Kind,
					Platform: targetOS,
					Arch:     targetArch,
				}
			}
			if item.DmgFilename != "" && validAssetName.MatchString(item.DmgFilename) {
				dmgURL := strings.TrimSpace(item.DmgURL)
				dmgSize := item.DmgSize
				if ga, found := assetByName[item.DmgFilename]; found {
					if dmgURL == "" {
						dmgURL = ga.BrowserDownloadURL
					}
					if dmgSize == 0 {
						dmgSize = ga.Size
					}
				}
				if dmgURL != "" && validateUpdateURL(dmgURL) == nil {
					sha := strings.ToLower(strings.TrimSpace(item.DmgSHA256))
					if sha == "" {
						sha = checksums[item.DmgFilename]
					}
					manual = &AssetInfo{
						Filename: item.DmgFilename,
						URL:      dmgURL,
						SHA256:   sha,
						Size:     dmgSize,
						Kind:     "macos-dmg",
						Platform: targetOS,
						Arch:     targetArch,
					}
				}
			}
			if primary != nil {
				return primary, manual
			}
		}
	}

	// 2. Fallback to deterministic filename convention matching on GitHub Release assets.
	for _, a := range assets {
		name := strings.TrimSpace(a.Name)
		lower := strings.ToLower(name)
		if !validAssetName.MatchString(name) || validateUpdateURL(a.BrowserDownloadURL) != nil {
			continue
		}
		switch targetOS {
		case "windows":
			if targetArch == "amd64" && strings.HasPrefix(lower, "astrorder-setup-") && strings.HasSuffix(lower, ".exe") {
				primary = &AssetInfo{
					Filename: name,
					URL:      a.BrowserDownloadURL,
					SHA256:   checksums[name],
					Size:     a.Size,
					Kind:     "nsis",
					Platform: targetOS,
					Arch:     targetArch,
				}
			}
		case "darwin":
			suffixZip := fmt.Sprintf("-darwin-%s.zip", targetArch)
			suffixDmg := fmt.Sprintf("-darwin-%s.dmg", targetArch)
			if strings.HasPrefix(lower, "astrorder-") && strings.HasSuffix(lower, suffixZip) {
				primary = &AssetInfo{
					Filename: name,
					URL:      a.BrowserDownloadURL,
					SHA256:   checksums[name],
					Size:     a.Size,
					Kind:     "macos-app-zip",
					Platform: targetOS,
					Arch:     targetArch,
				}
			} else if strings.HasPrefix(lower, "astrorder-") && strings.HasSuffix(lower, suffixDmg) {
				manual = &AssetInfo{
					Filename: name,
					URL:      a.BrowserDownloadURL,
					SHA256:   checksums[name],
					Size:     a.Size,
					Kind:     "macos-dmg",
					Platform: targetOS,
					Arch:     targetArch,
				}
			}
		}
	}
	return primary, manual
}

func parseSHA256Sums(content string) map[string]string {
	out := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(fields[0]))
		name := strings.TrimPrefix(strings.TrimSpace(fields[1]), "*")
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
		if validSHA256Pattern.MatchString(hash) && validAssetName.MatchString(name) {
			out[name] = hash
		}
	}
	return out
}

func fetchGitHubJSON(ctx context.Context, client *http.Client, endpoint, currentVersion string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(currentVersion))
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 GitHub Releases 失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub Releases 响应失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("未找到已发布的 Release（请确认仓库名称及 Release 已公开发布）")
	}
	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return nil, errors.New("GitHub API 匿名请求配额已达上限，请稍后再试")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API 返回异常状态 %d", resp.StatusCode)
	}
	return body, nil
}

func fetchOptionalAssetText(ctx context.Context, client *http.Client, rawURL, mirror, currentVersion string, limit int64) ([]byte, error) {
	candidates := candidateDownloadURLs(rawURL, mirror)
	var lastErr error
	for _, u := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(currentVersion))
		if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" && u == rawURL {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, limit))
		resp.Body.Close()
		if readErr == nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return data, nil
		}
		lastErr = fmt.Errorf("download %s status %d", u, resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("no download candidate")
	}
	return nil, lastErr
}

func candidateDownloadURLs(rawURL, mirror string) []string {
	var list []string
	if m := ApplyDownloadMirror(rawURL, mirror); m != "" && m != rawURL {
		list = append(list, m)
	}
	list = append(list, rawURL)
	return list
}
