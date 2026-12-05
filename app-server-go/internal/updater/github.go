package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	validRepoPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	validSHA256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
	validAssetName     = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

type cachedGitHubResponse struct {
	etag string
	body []byte
}

var (
	githubAPICacheMu sync.Mutex
	githubAPICache   = make(map[string]cachedGitHubResponse)
)

func resetGitHubAPICache() {
	githubAPICacheMu.Lock()
	githubAPICache = make(map[string]cachedGitHubResponse)
	githubAPICacheMu.Unlock()
}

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
// For stable releases (IncludePrerelease == false), it prefers the quota-free static
// release-manifest.json endpoint on github.com (with optional DownloadMirror acceleration)
// so shared office NAT / proxy IPs never hit GitHub's 60 req/hr anonymous REST API limit.
// If the manifest is unavailable or prereleases are requested, it falls back to the
// GitHub REST API with ETag conditional request caching.
func CheckLatest(ctx context.Context, client *http.Client, cfg Config, currentVersion, targetOS, targetArch string) (*ReleaseInfo, error) {
	if client == nil {
		client = http.DefaultClient
	}
	normCfg, err := NormalizeConfig(cfg, cfg.Repo)
	if err != nil {
		return nil, err
	}

	if !normCfg.IncludePrerelease {
		if webBase := resolveManifestWebBase(normCfg); webBase != "" {
			if info, mErr := checkLatestViaManifest(ctx, client, normCfg, webBase, currentVersion, targetOS, targetArch); mErr == nil && info != nil {
				return info, nil
			}
		}
	}

	return checkLatestViaAPI(ctx, client, normCfg, currentVersion, targetOS, targetArch)
}

func resolveManifestWebBase(cfg Config) string {
	if raw := strings.TrimRight(strings.TrimSpace(os.Getenv("ASTRORDER_UPDATE_WEB_BASE")), "/"); raw != "" {
		if validateUpdateURL(raw) == nil {
			return raw
		}
	}
	if strings.EqualFold(strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/"), DefaultAPIBase) {
		return DefaultWebBase
	}
	return ""
}

func validateManifestAssetURL(rawURL, webBase, repo string) error {
	if err := validateUpdateURL(rawURL); err != nil {
		return err
	}
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	allowedPrefixes := []string{
		strings.ToLower(strings.TrimRight(webBase, "/") + "/" + repo + "/releases/download/"),
		strings.ToLower(DefaultWebBase + "/" + repo + "/releases/download/"),
	}
	for _, prefix := range allowedPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return nil
		}
	}
	return fmt.Errorf("不受信任的发布资产下载地址: %s", rawURL)
}

func checkLatestViaManifest(ctx context.Context, client *http.Client, cfg Config, webBase, currentVersion, targetOS, targetArch string) (*ReleaseInfo, error) {
	manifestURL := fmt.Sprintf("%s/%s/releases/latest/download/release-manifest.json", strings.TrimRight(webBase, "/"), cfg.Repo)
	manifest, err := fetchReleaseManifest(ctx, client, manifestURL, cfg.DownloadMirror, webBase, cfg.Repo, currentVersion)
	if err != nil {
		return nil, err
	}

	ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(manifest.Version), "v"), "V")
	if _, err := ParseVersion(ver); err != nil {
		return nil, fmt.Errorf("release-manifest.json 版本号无效 %q: %w", manifest.Version, err)
	}
	tag := strings.TrimSpace(manifest.Tag)
	if tag == "" {
		tag = "v" + ver
	}

	checksums := make(map[string]string, len(manifest.Assets)*2)
	normalizedAssets := make(map[string]ReleaseManifestItem, len(manifest.Assets))
	for k, item := range manifest.Assets {
		if item.Filename != "" {
			if strings.TrimSpace(item.URL) == "" {
				item.URL = fmt.Sprintf("%s/%s/releases/download/%s/%s", strings.TrimRight(webBase, "/"), cfg.Repo, url.PathEscape(tag), url.PathEscape(item.Filename))
			}
			if validSHA256Pattern.MatchString(strings.TrimSpace(item.SHA256)) {
				checksums[item.Filename] = strings.ToLower(strings.TrimSpace(item.SHA256))
			}
		}
		if item.DmgFilename != "" {
			if strings.TrimSpace(item.DmgURL) == "" {
				item.DmgURL = fmt.Sprintf("%s/%s/releases/download/%s/%s", strings.TrimRight(webBase, "/"), cfg.Repo, url.PathEscape(tag), url.PathEscape(item.DmgFilename))
			}
			if validSHA256Pattern.MatchString(strings.TrimSpace(item.DmgSHA256)) {
				checksums[item.DmgFilename] = strings.ToLower(strings.TrimSpace(item.DmgSHA256))
			}
		}
		normalizedAssets[k] = item
	}
	manifest.Assets = normalizedAssets

	primary, manual := selectPlatformAssets(nil, manifest, checksums, targetOS, targetArch)
	info := &ReleaseInfo{
		Tag:         tag,
		Version:     ver,
		Name:        "Astrorder " + tag,
		Notes:       strings.TrimSpace(manifest.Notes),
		HTMLURL:     fmt.Sprintf("%s/%s/releases/tag/%s", strings.TrimRight(webBase, "/"), cfg.Repo, url.PathEscape(tag)),
		PublishedAt: strings.TrimSpace(manifest.PublishedAt),
		Prerelease:  false,
		Asset:       primary,
		ManualAsset: manual,
		Delta:       normalizeManifestDelta(manifest.Delta, webBase, cfg.Repo, tag),
	}

	// Legacy releases published before notes were embedded in release-manifest.json:
	// only attempt a short, best-effort API lookup when a newer version is actually available,
	// and silently ignore any rate-limit or network failure so update checks never fail.
	if info.Notes == "" {
		if newer, err := IsNewerVersion(info.Version, currentVersion); err == nil && newer {
			enrichReleaseNotesBestEffort(ctx, client, cfg, currentVersion, info)
		}
	}

	return info, nil
}

func fetchReleaseManifest(ctx context.Context, client *http.Client, manifestURL, mirror, webBase, repo, currentVersion string) (*ReleaseManifest, error) {
	candidates := candidateDownloadURLs(manifestURL, mirror)
	var lastErr error
	for idx, u := range candidates {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(candidates) > 1 && idx < len(candidates)-1 {
			// Bound mirror latency so a slow/unreachable mirror always leaves budget for direct GitHub.
			attemptCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		}
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, u, nil)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(currentVersion))
		if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" && u == manifestURL {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if cancel != nil {
			cancel()
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("manifest %s status %d", u, resp.StatusCode)
			continue
		}
		var parsed ReleaseManifest
		if err := json.Unmarshal(data, &parsed); err != nil {
			lastErr = fmt.Errorf("invalid manifest JSON from %s: %w", u, err)
			continue
		}
		ver := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(parsed.Version), "v"), "V")
		if ver == "" {
			lastErr = fmt.Errorf("manifest from %s missing version", u)
			continue
		}
		if _, err := ParseVersion(ver); err != nil {
			lastErr = fmt.Errorf("manifest from %s has invalid version %q: %w", u, parsed.Version, err)
			continue
		}
		if len(parsed.Assets) == 0 && len(parsed.Components) == 0 {
			lastErr = fmt.Errorf("manifest from %s has no assets or components", u)
			continue
		}
		validURLs := true
		for _, item := range parsed.Assets {
			if strings.TrimSpace(item.URL) != "" && validateManifestAssetURL(item.URL, webBase, repo) != nil {
				validURLs = false
				break
			}
			if strings.TrimSpace(item.DmgURL) != "" && validateManifestAssetURL(item.DmgURL, webBase, repo) != nil {
				validURLs = false
				break
			}
		}
		if validURLs {
			for _, comp := range parsed.Components {
				if strings.TrimSpace(comp.URL) != "" && validateManifestAssetURL(comp.URL, webBase, repo) != nil {
					validURLs = false
					break
				}
			}
		}
		if validURLs {
			for _, dp := range parsed.Delta {
				if strings.TrimSpace(dp.URL) != "" && validateManifestAssetURL(dp.URL, webBase, repo) != nil {
					validURLs = false
					break
				}
			}
		}
		if !validURLs {
			lastErr = fmt.Errorf("manifest from %s contains untrusted asset URL", u)
			continue
		}
		return &parsed, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no manifest candidate available")
	}
	return nil, lastErr
}

func enrichReleaseNotesBestEffort(ctx context.Context, client *http.Client, cfg Config, currentVersion string, info *ReleaseInfo) {
	if info == nil || strings.TrimSpace(info.Tag) == "" {
		return
	}
	enrichCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	endpoint := fmt.Sprintf("%s/repos/%s/releases/tags/%s", cfg.APIBase, cfg.Repo, url.PathEscape(info.Tag))
	body, err := fetchGitHubJSON(enrichCtx, client, endpoint, currentVersion)
	if err != nil {
		return
	}
	var rel githubReleaseDTO
	if json.Unmarshal(body, &rel) != nil {
		return
	}
	if notes := strings.TrimSpace(rel.Body); notes != "" {
		info.Notes = notes
	}
	if name := strings.TrimSpace(rel.Name); name != "" {
		info.Name = name
	}
	if info.PublishedAt == "" && strings.TrimSpace(rel.PublishedAt) != "" {
		info.PublishedAt = strings.TrimSpace(rel.PublishedAt)
	}
}

func checkLatestViaAPI(ctx context.Context, client *http.Client, normCfg Config, currentVersion, targetOS, targetArch string) (*ReleaseInfo, error) {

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
	if manifest != nil && len(manifest.Delta) > 0 {
		webBase := resolveManifestWebBase(normCfg)
		if webBase == "" {
			webBase = DefaultWebBase
		}
		info.Delta = normalizeManifestDelta(manifest.Delta, webBase, normCfg.Repo, info.Tag)
	}
	return info, nil
}

func normalizeManifestDelta(raw map[string]DeltaPackage, webBase, repo, tag string) map[string]DeltaPackage {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]DeltaPackage, len(raw))
	cleanWeb := strings.TrimRight(strings.TrimSpace(webBase), "/")
	for key, item := range raw {
		item.Filename = strings.TrimSpace(item.Filename)
		item.SHA256 = strings.ToLower(strings.TrimSpace(item.SHA256))
		item.ContentSHA256 = strings.ToLower(strings.TrimSpace(item.ContentSHA256))
		item.URL = strings.TrimSpace(item.URL)
		if item.Filename == "" || !validAssetName.MatchString(item.Filename) || !validSHA256Pattern.MatchString(item.SHA256) {
			continue
		}
		if item.URL == "" && cleanWeb != "" {
			item.URL = fmt.Sprintf("%s/%s/releases/download/%s/%s", cleanWeb, repo, url.PathEscape(tag), url.PathEscape(item.Filename))
		}
		if validateUpdateURL(item.URL) != nil {
			continue
		}
		out[key] = item
	}
	if len(out) == 0 {
		return nil
	}
	return out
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

func githubAPICacheKey(endpoint, token string) string {
	if token == "" {
		return endpoint + "\x00anon"
	}
	sum := sha256.Sum256([]byte(token))
	return endpoint + "\x00" + hex.EncodeToString(sum[:8])
}

func fetchGitHubJSON(ctx context.Context, client *http.Client, endpoint, currentVersion string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(currentVersion))
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN"))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	cacheKey := githubAPICacheKey(endpoint, token)
	githubAPICacheMu.Lock()
	cached, hasCached := githubAPICache[cacheKey]
	githubAPICacheMu.Unlock()
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 GitHub Releases 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && hasCached && len(cached.body) > 0 {
		out := make([]byte, len(cached.body))
		copy(out, cached.body)
		return out, nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub Releases 响应失败: %w", err)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, errors.New("未找到已发布的 Release（请确认仓库名称及 Release 已公开发布）")
	}
	if rateLimitErr := formatGitHubRateLimitError(resp, body, token != ""); rateLimitErr != nil {
		return nil, rateLimitErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GitHub API 返回异常状态 %d", resp.StatusCode)
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" && len(body) > 0 {
		stored := make([]byte, len(body))
		copy(stored, body)
		githubAPICacheMu.Lock()
		if len(githubAPICache) >= 32 {
			githubAPICache = make(map[string]cachedGitHubResponse)
		}
		githubAPICache[cacheKey] = cachedGitHubResponse{etag: etag, body: stored}
		githubAPICacheMu.Unlock()
	}
	return body, nil
}

func formatGitHubRateLimitError(resp *http.Response, body []byte, authenticated bool) error {
	isRateLimited := resp.StatusCode == http.StatusTooManyRequests ||
		(resp.StatusCode == http.StatusForbidden &&
			(strings.TrimSpace(resp.Header.Get("X-RateLimit-Remaining")) == "0" ||
				strings.Contains(strings.ToLower(string(body)), "rate limit")))
	if !isRateLimited {
		return nil
	}

	var resetAt time.Time
	if rawReset := strings.TrimSpace(resp.Header.Get("X-RateLimit-Reset")); rawReset != "" {
		if sec, err := strconv.ParseInt(rawReset, 10, 64); err == nil && sec > 0 {
			resetAt = time.Unix(sec, 0)
		}
	} else if rawRetry := strings.TrimSpace(resp.Header.Get("Retry-After")); rawRetry != "" {
		if sec, err := strconv.ParseInt(rawRetry, 10, 64); err == nil && sec > 0 {
			resetAt = time.Now().Add(time.Duration(sec) * time.Second)
		}
	}

	prefix := "GitHub API 匿名请求配额已达上限"
	tokenHint := "；也可配置环境变量 ASTRORDER_GITHUB_TOKEN 提升额度"
	if authenticated {
		prefix = "GitHub API 请求配额已达上限"
		tokenHint = "，请稍后再试"
	}

	now := time.Now()
	if !resetAt.IsZero() && resetAt.After(now) && resetAt.Sub(now) <= 24*time.Hour {
		waitMins := int(math.Ceil(resetAt.Sub(now).Minutes()))
		if waitMins < 1 {
			waitMins = 1
		}
		return fmt.Errorf("%s，预计约 %d 分钟后（%s）重置%s", prefix, waitMins, resetAt.Local().Format("15:04"), tokenHint)
	}
	if authenticated {
		return errors.New("GitHub API 请求配额已达上限，请稍后再试")
	}
	return errors.New("GitHub API 匿名请求配额已达上限，请稍后再试或配置环境变量 ASTRORDER_GITHUB_TOKEN")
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
