package updater

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	studioRobotsComponentKey          = "studio-robots"
	studioRobotsDefaultFilename       = "astrorder-studio-robots.tar.gz"
	maxStudioRobotsArchiveBytes       = 32 * 1024 * 1024
	maxStudioRobotsTotalBytes         = 32 * 1024 * 1024
	maxStudioRobotsFileBytes          = 2 * 1024 * 1024
	studioRobotsPrefetchErrorCooldown = 60 * time.Second
)

var (
	validStudioRobotKindPattern = regexp.MustCompile(`^[a-z0-9_-]+$`)
	validStudioRobotFilePattern = regexp.MustCompile(`^[a-z0-9_-]+\.webp$`)
)

type studioRobotsPrefetchStateKey struct{}

type studioRobotsPrefetchState struct {
	inFlight    atomic.Bool
	mu          sync.Mutex
	lastErrorAt time.Time
	now         func() time.Time
}

func (st *studioRobotsPrefetchState) currentTime() time.Time {
	st.mu.Lock()
	fn := st.now
	st.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return time.Now()
}

func (st *studioRobotsPrefetchState) isInCooldown() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.lastErrorAt.IsZero() {
		return false
	}
	now := time.Now()
	if st.now != nil {
		now = st.now()
	}
	return now.Sub(st.lastErrorAt) < studioRobotsPrefetchErrorCooldown
}

func (s *Service) studioRobotsPrefetch() *studioRobotsPrefetchState {
	val, _ := s.componentLocks.LoadOrStore(studioRobotsPrefetchStateKey{}, &studioRobotsPrefetchState{})
	return val.(*studioRobotsPrefetchState)
}

// StudioRobotsCacheDir returns the on-demand studio-robots cache directory
// under <StateDir>/assets/studio-robots, or "" if StateDir is empty.
func (s *Service) StudioRobotsCacheDir() string {
	if s == nil || s.stateDir == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "assets", "studio-robots")
}

// ResolveCachedStudioRobot returns the full path to a cached non-default
// studio robot .webp file inside StudioRobotsCacheDir(), or "" if invalid
// or not present on disk.
func (s *Service) ResolveCachedStudioRobot(kind, filename string) string {
	cacheDir := s.StudioRobotsCacheDir()
	if cacheDir == "" {
		return ""
	}
	if kind == "" || kind == "default" || kind == ".." || !validStudioRobotKindPattern.MatchString(kind) {
		return ""
	}
	if !validStudioRobotFilePattern.MatchString(filename) {
		return ""
	}
	candidate := filepath.Join(cacheDir, kind, filename)
	info, err := os.Lstat(candidate)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return ""
	}
	return candidate
}

// EnsureStudioRobots ensures the on-demand studio-robots asset pack is downloaded,
// SHA-256 verified, and atomically installed into <StateDir>/assets/studio-robots.
func (s *Service) EnsureStudioRobots(ctx context.Context) (string, error) {
	cacheDir := s.StudioRobotsCacheDir()
	if cacheDir == "" {
		return "", errors.New("未配置状态目录，无法按需下载工作室机器人素材包")
	}
	if s.isCachedStudioRobotsFresh(cacheDir) {
		return cacheDir, nil
	}

	lock := s.componentLock("studio-robots")
	lock.Lock()
	defer lock.Unlock()

	if s.isCachedStudioRobotsFresh(cacheDir) {
		return cacheDir, nil
	}

	if ctx == nil {
		ctx = context.Background()
	}
	cfg := s.Config(ctx)
	dlCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()

	if err := s.downloadAndExtractStudioRobots(dlCtx, cfg, cacheDir); err != nil {
		return "", err
	}
	if !hasCachedNonDefaultStudioRobot(cacheDir) {
		return "", errors.New("已下载工作室机器人素材包，但未包含有效机器人资源")
	}
	return cacheDir, nil
}

// TriggerStudioRobotsPrefetch kicks off a non-blocking, single-flight background
// download of the studio-robots asset pack when not yet cached. After an error,
// subsequent triggers are suppressed for 60 seconds to avoid hammering GitHub
// while offline.
func (s *Service) TriggerStudioRobotsPrefetch(ctx context.Context) {
	cacheDir := s.StudioRobotsCacheDir()
	if cacheDir == "" {
		return
	}
	if s.isCachedStudioRobotsFresh(cacheDir) {
		return
	}
	state := s.studioRobotsPrefetch()
	if state.isInCooldown() {
		return
	}
	if !state.inFlight.CompareAndSwap(false, true) {
		return
	}
	if state.isInCooldown() {
		state.inFlight.Store(false)
		return
	}

	bgCtx := context.Background()
	if ctx != nil {
		bgCtx = context.WithoutCancel(ctx)
	}
	go func() {
		defer state.inFlight.Store(false)
		if _, err := s.EnsureStudioRobots(bgCtx); err != nil {
			now := state.currentTime()
			state.mu.Lock()
			state.lastErrorAt = now
			state.mu.Unlock()
			return
		}
		state.mu.Lock()
		state.lastErrorAt = time.Time{}
		state.mu.Unlock()
	}()
}

func (s *Service) isCachedStudioRobotsFresh(cacheDir string) bool {
	if !hasCachedNonDefaultStudioRobot(cacheDir) {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, ".release-version"))
	if err != nil {
		return false
	}
	got := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"), "V")
	if got == "" {
		return false
	}
	if !isReleaseVersion(s.currentVersion) {
		return true
	}
	want := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s.currentVersion), "v"), "V")
	return strings.EqualFold(got, want)
}

func hasCachedNonDefaultStudioRobot(cacheDir string) bool {
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		kind := entry.Name()
		if kind == "default" || !validStudioRobotKindPattern.MatchString(kind) {
			continue
		}
		kindDir := filepath.Join(cacheDir, kind)
		files, err := os.ReadDir(kindDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !validStudioRobotFilePattern.MatchString(f.Name()) {
				continue
			}
			info, err := os.Lstat(filepath.Join(kindDir, f.Name()))
			if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				return true
			}
		}
	}
	return false
}

func (s *Service) downloadAndExtractStudioRobots(ctx context.Context, cfg Config, targetDir string) error {
	manifest, webBase, err := s.componentManifestForDownload(ctx, cfg)
	if err != nil {
		return fmt.Errorf("获取工作室机器人素材包清单失败: %w", err)
	}
	comp, ok := manifest.Components[studioRobotsComponentKey]
	if !ok {
		return fmt.Errorf("GitHub Release %s 未提供 %s 素材包", manifest.Tag, studioRobotsComponentKey)
	}
	shaExpected := strings.ToLower(strings.TrimSpace(comp.SHA256))
	if !validSHA256Pattern.MatchString(shaExpected) {
		return fmt.Errorf("组件 %s 缺少有效的 SHA-256 校验摘要", studioRobotsComponentKey)
	}
	tag := strings.TrimSpace(manifest.Tag)
	if tag == "" && strings.TrimSpace(manifest.Version) != "" {
		tag = "v" + strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(manifest.Version), "v"), "V")
	}
	downloadURL := strings.TrimSpace(comp.URL)
	if downloadURL == "" {
		filename := strings.TrimSpace(comp.Filename)
		if filename == "" {
			filename = studioRobotsDefaultFilename
		}
		downloadURL = fmt.Sprintf("%s/%s/releases/download/%s/%s", webBase, cfg.Repo, url.PathEscape(tag), url.PathEscape(filename))
	}
	if err := validateManifestAssetURL(downloadURL, webBase, cfg.Repo); err != nil {
		return err
	}

	// Cross-version content-hash fast path: if the cached studio-robots directory was
	// extracted from the exact same archive SHA-256, refresh .release-version and skip
	// re-downloading and re-extracting.
	if hasCachedNonDefaultStudioRobot(targetDir) && isSHA256MarkerMatch(filepath.Join(targetDir, ".archive-sha256"), shaExpected) {
		ver := resolvedComponentVersion(manifest, s.currentVersion)
		if ver == "" {
			ver = "downloaded"
		}
		_ = writeFileAtomic(filepath.Join(targetDir, ".release-version"), []byte(ver+"\n"), 0o600)
		return nil
	}

	assetsRoot := filepath.Dir(targetDir)
	if err := os.MkdirAll(assetsRoot, 0o700); err != nil {
		return fmt.Errorf("创建工作室机器人缓存目录失败: %w", err)
	}
	archiveFile, err := os.CreateTemp(assetsRoot, ".studio-robots-*.tar.gz")
	if err != nil {
		return err
	}
	archivePath := archiveFile.Name()
	_ = archiveFile.Close()
	defer os.Remove(archivePath)

	if err := s.downloadVerifiedFile(ctx, cfg, downloadURL, shaExpected, archivePath, maxStudioRobotsArchiveBytes); err != nil {
		return fmt.Errorf("下载工作室机器人素材包失败: %w", err)
	}

	stageDir, err := os.MkdirTemp(assetsRoot, ".stage-studio-robots-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)

	if err := extractStudioRobotsArchive(archivePath, stageDir); err != nil {
		return fmt.Errorf("解压工作室机器人素材包失败: %w", err)
	}

	ver := resolvedComponentVersion(manifest, s.currentVersion)
	if ver == "" {
		ver = "downloaded"
	}
	if err := os.WriteFile(filepath.Join(stageDir, ".release-version"), []byte(ver+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageDir, ".archive-sha256"), []byte(shaExpected+"\n"), 0o600); err != nil {
		return err
	}

	return swapStudioRobotsDirAtomic(stageDir, targetDir)
}

func extractStudioRobotsArchive(archivePath, destDir string) error {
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

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	var totalBytes int64
	extracted := 0
	extractedNonDefault := 0

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}

		rawName := strings.ReplaceAll(hdr.Name, "\\", "/")
		if rawName == "" || rawName != strings.TrimSpace(rawName) {
			return fmt.Errorf("归档包含非法路径 %q", hdr.Name)
		}
		if strings.HasPrefix(rawName, "/") {
			return fmt.Errorf("归档包含绝对路径 %q", hdr.Name)
		}

		if hdr.Typeflag == tar.TypeDir {
			rel := strings.TrimPrefix(rawName, "./")
			rel = strings.TrimSuffix(rel, "/")
			if rel == "" || rel == "." {
				continue
			}
			if !validStudioRobotKindPattern.MatchString(rel) {
				return fmt.Errorf("归档包含非法目录路径 %q", hdr.Name)
			}
			continue
		}

		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("归档包含非法条目类型 %q", hdr.Name)
		}

		if strings.HasSuffix(rawName, "/") {
			return fmt.Errorf("归档包含非法文件路径 %q", hdr.Name)
		}
		rel := strings.TrimPrefix(rawName, "./")
		parts := strings.Split(rel, "/")
		if len(parts) != 2 {
			return fmt.Errorf("归档包含非法路径层级 %q", hdr.Name)
		}
		kind, filename := parts[0], parts[1]
		if !validStudioRobotKindPattern.MatchString(kind) || !validStudioRobotFilePattern.MatchString(filename) {
			return fmt.Errorf("归档包含未授权文件 %q", hdr.Name)
		}

		if hdr.Size <= 0 || hdr.Size > maxStudioRobotsFileBytes {
			return fmt.Errorf("归档文件 %s/%s 体积超出限制 (%d 字节)", kind, filename, hdr.Size)
		}
		if hdr.Size > maxStudioRobotsTotalBytes-totalBytes {
			return fmt.Errorf("归档解压总体积超出 %d 字节限制", maxStudioRobotsTotalBytes)
		}

		kindDir := filepath.Join(absDest, kind)
		outPath := filepath.Join(kindDir, filename)
		relCheck, err := filepath.Rel(absDest, outPath)
		if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
			return fmt.Errorf("归档路径逃逸目标目录 %q", hdr.Name)
		}
		if err := os.MkdirAll(kindDir, 0o700); err != nil {
			return err
		}

		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		remaining := maxStudioRobotsTotalBytes - totalBytes
		copyLimit := int64(maxStudioRobotsFileBytes)
		if remaining < copyLimit {
			copyLimit = remaining
		}
		n, copyErr := io.Copy(out, io.LimitReader(tr, copyLimit+1))
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n <= 0 || n > maxStudioRobotsFileBytes {
			return fmt.Errorf("归档文件 %s/%s 解压体积超出限制", kind, filename)
		}
		if n > remaining {
			return fmt.Errorf("归档解压总体积超出 %d 字节限制", maxStudioRobotsTotalBytes)
		}
		totalBytes += n
		extracted++
		if kind != "default" {
			extractedNonDefault++
		}
	}

	if extracted == 0 || extractedNonDefault == 0 {
		return errors.New("工作室机器人归档未包含有效的扩展机器人素材")
	}
	return nil
}

func swapStudioRobotsDirAtomic(stageDir, targetDir string) error {
	backup := targetDir + fmt.Sprintf(".prev-%d", time.Now().UnixNano())
	hadTarget := false
	if _, err := os.Stat(targetDir); err == nil {
		if err := os.Rename(targetDir, backup); err != nil {
			return syncStudioRobotsTreeAtomic(stageDir, targetDir)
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

func syncStudioRobotsTreeAtomic(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	var markerData []byte
	hasMarker := false
	for _, entry := range entries {
		name := entry.Name()
		srcPath := filepath.Join(srcDir, name)
		if entry.IsDir() {
			if err := syncStudioRobotsTreeAtomic(srcPath, filepath.Join(dstDir, name)); err != nil {
				return err
			}
			continue
		}
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		if name == ".release-version" {
			markerData = data
			hasMarker = true
			continue
		}
		mode := os.FileMode(0o644)
		if info, err := entry.Info(); err == nil {
			mode = info.Mode().Perm()
		}
		if err := writeFileAtomic(filepath.Join(dstDir, name), data, mode); err != nil {
			return err
		}
	}
	if hasMarker {
		if err := writeFileAtomic(filepath.Join(dstDir, ".release-version"), markerData, 0o600); err != nil {
			return err
		}
	}
	return nil
}
