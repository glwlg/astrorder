package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxHelperArchiveBytes = 96 * 1024 * 1024
	maxHelperFileBytes    = 64 * 1024 * 1024
	maxPuttyBinaryBytes   = 32 * 1024 * 1024
)

var (
	validHelperPlatformPattern = regexp.MustCompile(`^(linux|darwin)-(amd64|arm64)$`)
	allowedHelperArchiveFiles  = map[string]os.FileMode{
		"astrorder-helper":       0o755,
		"astrorder-model-helper": 0o755,
		"astrorder-agent":        0o755,
		"SHA256SUMS":             0o644,
	}
)

type helperSourceConfig struct {
	Repo           string `json:"repo"`
	DownloadMirror string `json:"download_mirror,omitempty"`
	WebBase        string `json:"web_base,omitempty"`
	Version        string `json:"version,omitempty"`
}

func (s *Service) helpersCacheDir() string {
	if s.stateDir == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "helpers")
}

// SyncHelperSourceConfig writes <StateDir>/helpers/source.json so both app-server
// and session-daemon share the same GitHub repository and optional download mirror
// when fetching on-demand helper packs.
func (s *Service) SyncHelperSourceConfig(ctx context.Context) error {
	dir := s.helpersCacheDir()
	if dir == "" {
		return nil
	}
	cfg := s.Config(ctx)
	webBase := resolveManifestWebBase(cfg)
	if webBase == "" {
		webBase = DefaultWebBase
	}
	payload := helperSourceConfig{
		Repo:           cfg.Repo,
		DownloadMirror: cfg.DownloadMirror,
		WebBase:        webBase,
		Version:        strings.TrimSpace(s.currentVersion),
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(dir, "source.json"), raw, 0o600)
}

func isReleaseVersion(raw string) bool {
	clean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
	if clean == "" || strings.EqualFold(clean, "dev") || strings.Contains(strings.ToLower(clean), "-dev") {
		return false
	}
	_, err := ParseVersion(clean)
	return err == nil
}

func (s *Service) componentManifestForDownload(ctx context.Context, cfg Config) (*ReleaseManifest, string, error) {
	webBase := resolveManifestWebBase(cfg)
	if webBase == "" {
		webBase = DefaultWebBase
	}
	cleanWeb := strings.TrimRight(webBase, "/")
	var manifestURLs []string
	if isReleaseVersion(s.currentVersion) {
		tag := "v" + strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s.currentVersion), "v"), "V")
		manifestURLs = append(manifestURLs, fmt.Sprintf("%s/%s/releases/download/%s/release-manifest.json", cleanWeb, cfg.Repo, url.PathEscape(tag)))
	}
	manifestURLs = append(manifestURLs, fmt.Sprintf("%s/%s/releases/latest/download/release-manifest.json", cleanWeb, cfg.Repo))

	var lastErr error
	for _, mURL := range manifestURLs {
		manifest, err := fetchReleaseManifest(ctx, s.httpClient, mURL, cfg.DownloadMirror, cleanWeb, cfg.Repo, s.currentVersion)
		if err == nil && manifest != nil {
			return manifest, cleanWeb, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("无法获取 GitHub Release 组件清单")
	}
	return nil, cleanWeb, lastErr
}

// EnsureHelperBinary returns the local path to an on-demand remote helper binary
// (astrorder-helper, astrorder-model-helper, or astrorder-agent) for the requested
// platform (e.g. linux-amd64, linux-arm64). It prefers bundled offline assets,
// then the local <StateDir>/helpers/<platform> cache, and downloads + SHA-256
// verifies astrorder-helpers-<platform>.tar.gz from GitHub Releases on cache miss.
func (s *Service) EnsureHelperBinary(ctx context.Context, platform, binaryName string) (string, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	binaryName = strings.TrimSpace(binaryName)
	if !validHelperPlatformPattern.MatchString(platform) {
		return "", fmt.Errorf("不支持的远程辅助工具平台 %q", platform)
	}
	if _, ok := allowedHelperArchiveFiles[binaryName]; !ok || binaryName == "SHA256SUMS" {
		return "", fmt.Errorf("不支持的辅助工具二进制 %q", binaryName)
	}

	// 1. Prefer bundled offline helper next to running executable or install root.
	for _, bundled := range s.bundledHelperCandidates(platform, binaryName) {
		if info, err := os.Stat(bundled); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return bundled, nil
		}
	}

	cacheRoot := s.helpersCacheDir()
	if cacheRoot == "" {
		return "", fmt.Errorf("未配置状态目录，无法按需下载 %s (%s)", binaryName, platform)
	}

	// 2. Fast-path local cache check when already matching current release version.
	cachedFile := filepath.Join(cacheRoot, platform, binaryName)
	if s.isCachedHelperFresh(filepath.Join(cacheRoot, platform), cachedFile) {
		return cachedFile, nil
	}

	// Serialize per-platform download to prevent concurrent duplicate transfers.
	lock := s.componentLock("helper:" + platform)
	lock.Lock()
	defer lock.Unlock()

	if s.isCachedHelperFresh(filepath.Join(cacheRoot, platform), cachedFile) {
		return cachedFile, nil
	}

	haveStaleCache := false
	if info, err := os.Stat(cachedFile); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		haveStaleCache = true
	}

	if strings.TrimSpace(os.Getenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD")) == "1" {
		if haveStaleCache {
			return cachedFile, nil
		}
		return "", fmt.Errorf("缺少 %s 辅助工具 %s，且已禁用按需下载", platform, binaryName)
	}

	cfg := s.Config(ctx)
	dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	if err := s.downloadAndExtractHelperPack(dlCtx, cfg, cacheRoot, platform); err != nil {
		if haveStaleCache {
			return cachedFile, nil
		}
		return "", err
	}

	if info, err := os.Stat(cachedFile); err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", fmt.Errorf("已下载 %s 辅助工具包，但缺少 %s", platform, binaryName)
	}
	return cachedFile, nil
}

func (s *Service) bundledHelperCandidates(platform, binaryName string) []string {
	var out []string
	if s.rootDir != "" {
		out = append(out, filepath.Join(s.rootDir, "bin", "helpers", platform, binaryName))
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		out = append(out, filepath.Join(filepath.Dir(exe), "helpers", platform, binaryName))
	}
	return out
}

func (s *Service) isCachedHelperFresh(platformDir, binaryPath string) bool {
	info, err := os.Stat(binaryPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return false
	}
	if !isReleaseVersion(s.currentVersion) {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(platformDir, ".release-version"))
	if err != nil {
		return false
	}
	want := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s.currentVersion), "v"), "V")
	got := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"), "V")
	return got != "" && strings.EqualFold(got, want)
}

func (s *Service) downloadAndExtractHelperPack(ctx context.Context, cfg Config, cacheRoot, platform string) error {
	manifest, webBase, err := s.componentManifestForDownload(ctx, cfg)
	if err != nil {
		return fmt.Errorf("获取远程辅助工具清单失败: %w", err)
	}
	compKey := "helpers-" + platform
	comp, ok := manifest.Components[compKey]
	if !ok {
		return fmt.Errorf("GitHub Release %s 未提供 %s 辅助工具包", manifest.Tag, platform)
	}
	shaExpected := strings.ToLower(strings.TrimSpace(comp.SHA256))
	if !validSHA256Pattern.MatchString(shaExpected) {
		return fmt.Errorf("组件 %s 缺少有效的 SHA-256 校验摘要", compKey)
	}
	downloadURL := strings.TrimSpace(comp.URL)
	if downloadURL == "" && comp.Filename != "" {
		downloadURL = fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, cfg.Repo, url.PathEscape(manifest.Tag), url.PathEscape(comp.Filename))
	}
	if err := validateManifestAssetURL(downloadURL, webBase, cfg.Repo); err != nil {
		return err
	}

	targetDir := filepath.Join(cacheRoot, platform)
	if isHelperPackContentCached(targetDir, shaExpected) {
		if ver := resolvedComponentVersion(manifest, s.currentVersion); ver != "" {
			_ = writeFileAtomic(filepath.Join(targetDir, ".release-version"), []byte(ver+"\n"), 0o600)
		}
		return nil
	}

	if err := os.MkdirAll(cacheRoot, 0o700); err != nil {
		return fmt.Errorf("创建辅助工具缓存目录失败: %w", err)
	}
	archiveFile, err := os.CreateTemp(cacheRoot, ".helpers-"+platform+"-*.tar.gz")
	if err != nil {
		return err
	}
	archivePath := archiveFile.Name()
	_ = archiveFile.Close()
	defer os.Remove(archivePath)

	if err := s.downloadVerifiedFile(ctx, cfg, downloadURL, shaExpected, archivePath, maxHelperArchiveBytes); err != nil {
		return fmt.Errorf("下载 %s 辅助工具包失败: %w", platform, err)
	}

	stageDir, err := os.MkdirTemp(cacheRoot, ".stage-"+platform+"-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	if err := extractAllowedHelperArchive(archivePath, stageDir); err != nil {
		return fmt.Errorf("解压 %s 辅助工具包失败: %w", platform, err)
	}

	// Ensure SHA256SUMS for astrorder-model-helper is always present and accurate.
	modelHelperPath := filepath.Join(stageDir, "astrorder-model-helper")
	if sum, err := ComputeFileSHA256(modelHelperPath); err == nil {
		sumsContent := sum + "  astrorder-model-helper\n"
		if err := os.WriteFile(filepath.Join(stageDir, "SHA256SUMS"), []byte(sumsContent), 0o600); err != nil {
			return err
		}
	}
	ver := resolvedComponentVersion(manifest, s.currentVersion)
	if err := os.WriteFile(filepath.Join(stageDir, ".release-version"), []byte(ver+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageDir, ".archive-sha256"), []byte(shaExpected+"\n"), 0o600); err != nil {
		return err
	}

	return swapDirectoryAtomic(stageDir, targetDir)
}

// EnsureBastionPutty ensures the optional Windows PuTTY bridge executable exists at
// destPath, downloading and SHA-256 verifying astrorder-bastion-putty-windows-amd64.exe
// on-demand from GitHub Releases when not yet present.
func (s *Service) EnsureBastionPutty(ctx context.Context, destPath string) (string, error) {
	if s.targetOS != "windows" {
		return "", errors.New("PuTTY 桥接程序仅适用于 Windows 系统")
	}
	target := strings.TrimSpace(destPath)
	if target == "" {
		if s.stateDir == "" {
			return "", errors.New("未配置状态目录，无法保存 putty.exe")
		}
		target = filepath.Join(s.stateDir, "data", "bastion-ssh", "bin", "putty.exe")
	}
	target = filepath.Clean(target)
	versionMarker := filepath.Join(filepath.Dir(target), ".putty-release-version")

	if isValidWindowsPEFile(target) && s.isVersionMarkerFresh(versionMarker) {
		return target, nil
	}

	lock := s.componentLock("bastion-putty")
	lock.Lock()
	defer lock.Unlock()

	if isValidWindowsPEFile(target) && s.isVersionMarkerFresh(versionMarker) {
		return target, nil
	}
	haveExisting := isValidWindowsPEFile(target)

	cfg := s.Config(ctx)
	dlCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	manifest, webBase, err := s.componentManifestForDownload(dlCtx, cfg)
	if err != nil {
		if haveExisting {
			return target, nil
		}
		return "", fmt.Errorf("获取 PuTTY 桥接组件清单失败: %w", err)
	}
	const compKey = "bastion-putty-windows-amd64"
	comp, ok := manifest.Components[compKey]
	if !ok {
		if haveExisting {
			return target, nil
		}
		return "", fmt.Errorf("当前 Release (%s) 未包含 %s 按需组件", manifest.Tag, compKey)
	}
	shaExpected := strings.ToLower(strings.TrimSpace(comp.SHA256))
	if !validSHA256Pattern.MatchString(shaExpected) {
		return "", fmt.Errorf("组件 %s 缺少有效的 SHA-256 校验摘要", compKey)
	}
	downloadURL := strings.TrimSpace(comp.URL)
	if downloadURL == "" && comp.Filename != "" {
		downloadURL = fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, cfg.Repo, url.PathEscape(manifest.Tag), url.PathEscape(comp.Filename))
	}
	if err := validateManifestAssetURL(downloadURL, webBase, cfg.Repo); err != nil {
		return "", err
	}

	// Cross-version content-hash fast path: if the existing putty.exe already matches
	// the SHA-256 published in the current release manifest, refresh the version marker
	// and skip re-downloading the executable.
	if haveExisting {
		if localSHA, hashErr := ComputeFileSHA256(target); hashErr == nil && strings.EqualFold(localSHA, shaExpected) {
			if ver := resolvedComponentVersion(manifest, s.currentVersion); ver != "" {
				_ = writeFileAtomic(versionMarker, []byte(ver+"\n"), 0o600)
			}
			return target, nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return "", fmt.Errorf("创建 PuTTY 桥接目录失败: %w", err)
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(target), ".putty-*.exe.part")
	if err != nil {
		return "", err
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	if err := s.downloadVerifiedFile(dlCtx, cfg, downloadURL, shaExpected, tmpPath, maxPuttyBinaryBytes); err != nil {
		if haveExisting {
			return target, nil
		}
		return "", fmt.Errorf("下载 putty.exe 桥接程序失败: %w", err)
	}
	if !isValidWindowsPEFile(tmpPath) {
		return "", errors.New("下载的 putty.exe 不是有效的 Windows 可执行文件")
	}
	_ = os.Chmod(tmpPath, 0o755)
	if err := replaceFileAtomic(tmpPath, target); err != nil {
		return "", fmt.Errorf("保存 putty.exe 失败: %w", err)
	}
	if ver := resolvedComponentVersion(manifest, s.currentVersion); ver != "" {
		_ = writeFileAtomic(versionMarker, []byte(ver+"\n"), 0o600)
	}
	return target, nil
}

func resolvedComponentVersion(manifest *ReleaseManifest, fallbackVersion string) string {
	ver := ""
	if manifest != nil {
		ver = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(manifest.Version), "v"), "V")
	}
	if ver == "" {
		ver = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(fallbackVersion), "v"), "V")
	}
	return ver
}

func isSHA256MarkerMatch(markerPath, expectedSHA string) bool {
	if !validSHA256Pattern.MatchString(expectedSHA) {
		return false
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return false
	}
	got := strings.ToLower(strings.TrimSpace(string(raw)))
	return got != "" && got == strings.ToLower(strings.TrimSpace(expectedSHA))
}

func isHelperPackContentCached(platformDir, expectedSHA string) bool {
	if !isSHA256MarkerMatch(filepath.Join(platformDir, ".archive-sha256"), expectedSHA) {
		return false
	}
	for name := range allowedHelperArchiveFiles {
		if name == "SHA256SUMS" {
			continue
		}
		info, err := os.Stat(filepath.Join(platformDir, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			return false
		}
	}
	return true
}

func (s *Service) isVersionMarkerFresh(markerPath string) bool {
	if !isReleaseVersion(s.currentVersion) {
		return true
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return false
	}
	want := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s.currentVersion), "v"), "V")
	got := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"), "V")
	return got != "" && strings.EqualFold(got, want)
}

func (s *Service) downloadVerifiedFile(ctx context.Context, cfg Config, canonicalURL, expectedSHA256, destPath string, maxBytes int64) error {
	candidates := candidateDownloadURLs(canonicalURL, cfg.DownloadMirror)
	var lastErr error
	for idx, candidateURL := range candidates {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(candidates) > 1 && idx < len(candidates)-1 {
			attemptCtx, cancel = context.WithTimeout(ctx, 45*time.Second)
		}
		err := s.downloadSingleCandidateVerified(attemptCtx, candidateURL, canonicalURL, expectedSHA256, destPath, maxBytes)
		if cancel != nil {
			cancel()
		}
		if err == nil {
			return nil
		}
		lastErr = err
		_ = os.Remove(destPath)
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的下载地址")
	}
	return lastErr
}

func (s *Service) downloadSingleCandidateVerified(ctx context.Context, downloadURL, canonicalURL, expectedSHA256, destPath string, maxBytes int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(s.currentVersion))
	if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" && downloadURL == canonicalURL {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBytes+1)
	n, copyErr := io.Copy(io.MultiWriter(out, hasher), limited)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n <= 0 || n > maxBytes {
		return fmt.Errorf("下载文件体积异常（%d 字节）", n)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actual, expectedSHA256) {
		return fmt.Errorf("SHA-256 校验不匹配（期望 %s，实际 %s）", expectedSHA256[:12], actual[:12])
	}
	return nil
}

func extractAllowedHelperArchive(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	extracted := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("归档包含非法条目类型 %q", hdr.Name)
		}
		clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(hdr.Name), "\\", "/"))
		clean = strings.TrimPrefix(clean, "./")
		if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.Contains(clean, "..") || strings.Contains(clean, "/") {
			return fmt.Errorf("归档包含非法路径 %q", hdr.Name)
		}
		mode, allowed := allowedHelperArchiveFiles[clean]
		if !allowed {
			return fmt.Errorf("归档包含未授权文件 %q", clean)
		}
		if hdr.Size < 0 || hdr.Size > maxHelperFileBytes {
			return fmt.Errorf("归档文件 %s 体积超出限制", clean)
		}
		outPath := filepath.Join(destDir, clean)
		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(out, io.LimitReader(tr, maxHelperFileBytes+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n > maxHelperFileBytes {
			return fmt.Errorf("归档文件 %s 解压超出限制", clean)
		}
		extracted++
	}
	if extracted == 0 {
		return errors.New("辅助工具归档为空")
	}
	return nil
}

func isValidWindowsPEFile(filePath string) bool {
	info, err := os.Stat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 64 {
		return false
	}
	f, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 'M' && magic[1] == 'Z'
}

func writeFileAtomic(dest string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".atomic-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Chmod(perm)
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return replaceFileAtomic(tmpName, dest)
}

func replaceFileAtomic(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Windows cannot rename over an existing file directly in older/locked cases.
	backup := dst + fmt.Sprintf(".bak-%d", time.Now().UnixNano())
	if err := os.Rename(dst, backup); err == nil {
		if err2 := os.Rename(src, dst); err2 == nil {
			_ = os.Remove(backup)
			return nil
		} else {
			_ = os.Rename(backup, dst)
			return err2
		}
	}
	_ = os.Remove(dst)
	return os.Rename(src, dst)
}

func swapDirectoryAtomic(stageDir, targetDir string) error {
	backup := targetDir + fmt.Sprintf(".prev-%d", time.Now().UnixNano())
	hadTarget := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, backup); err != nil {
			// Concurrent writer or locked file: fall back to per-file atomic copy.
			return syncDirFilesAtomic(stageDir, targetDir)
		}
		hadTarget = true
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if hadTarget {
			_ = os.Rename(backup, targetDir)
		}
		return err
	}
	if hadTarget {
		_ = os.RemoveAll(backup)
	}
	return nil
}

func syncDirFilesAtomic(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(srcDir, entry.Name()))
		if err != nil {
			return err
		}
		info, err := entry.Info()
		mode := os.FileMode(0o644)
		if err == nil {
			mode = info.Mode().Perm()
		}
		if err := writeFileAtomic(filepath.Join(dstDir, entry.Name()), data, mode); err != nil {
			return err
		}
	}
	return nil
}
