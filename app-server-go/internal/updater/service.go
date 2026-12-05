package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/buildinfo"
	"astrorder.dev/app-server/internal/lifecycle"
)

// PreferenceStore is the minimal subset of *store.Store required by Service to
// load and persist updater preferences without importing internal/store (SQLite).
// *store.Store satisfies this interface directly.
type PreferenceStore interface {
	ListPreferences(ctx context.Context) (map[string]any, error)
	SetPreference(ctx context.Context, key string, value any, overwrite bool) error
}

// preferenceRowQuerier is an optional single-row fast path satisfied by *store.Store
// so Config avoids scanning unrelated workspace preferences.
type preferenceRowQuerier interface {
	QueryRow(ctx context.Context, query string, args ...any) (map[string]any, error)
}

func normalizePreferenceStore(s PreferenceStore) PreferenceStore {
	if s == nil {
		return nil
	}
	v := reflect.ValueOf(s)
	switch v.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func:
		if v.IsNil() {
			return nil
		}
	}
	return s
}

// Options configures the in-process updater service hosted by astrorder-app.
type Options struct {
	Store          PreferenceStore
	StateDir       string
	RootDir        string
	ControllerPath string
	Packaged       bool
	HTTPClient     *http.Client
	CurrentVersion string
	DefaultRepo    string
	TargetOS       string
	TargetArch     string
	DesktopPID     int
	LaunchApply    func(ApplyOptions) error
}

// Service coordinates GitHub Releases checking, SHA-256 verified downloading,
// and detached handoff to astrorderctl update apply.
type Service struct {
	store          PreferenceStore
	stateDir       string
	rootDir        string
	controllerPath string
	packaged       bool
	httpClient     *http.Client
	currentVersion string
	defaultRepo    string
	targetOS       string
	targetArch     string
	desktopPID     int
	launchApply    func(ApplyOptions) error

	mu             sync.Mutex
	checking       bool
	lastCheckedAt  *time.Time
	checkError     string
	release        *ReleaseInfo
	download       DownloadState
	downloadCancel context.CancelFunc
	componentLocks sync.Map
}

func (s *Service) componentLock(key string) *sync.Mutex {
	val, _ := s.componentLocks.LoadOrStore(key, &sync.Mutex{})
	return val.(*sync.Mutex)
}

// NewService constructs a configured updater Service.
func NewService(opts Options) *Service {
	ver := strings.TrimSpace(opts.CurrentVersion)
	if ver == "" {
		ver = buildinfo.Version
	}
	repo := strings.TrimSpace(opts.DefaultRepo)
	if repo == "" {
		repo = strings.TrimSpace(os.Getenv("ASTRORDER_UPDATE_REPO"))
	}
	if repo == "" {
		repo = buildinfo.UpdateRepo
	}
	targetOS := opts.TargetOS
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	targetArch := opts.TargetArch
	if targetArch == "" {
		targetArch = runtime.GOARCH
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 0} // per-request contexts control timeouts
	}
	desktopPID := opts.DesktopPID
	if desktopPID <= 0 {
		if raw := strings.TrimSpace(os.Getenv("ASTRORDER_DESKTOP_PID")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				desktopPID = parsed
			}
		}
	}
	svc := &Service{
		store:          normalizePreferenceStore(opts.Store),
		stateDir:       strings.TrimSpace(opts.StateDir),
		rootDir:        strings.TrimSpace(opts.RootDir),
		controllerPath: strings.TrimSpace(opts.ControllerPath),
		packaged:       opts.Packaged,
		httpClient:     client,
		currentVersion: ver,
		defaultRepo:    repo,
		targetOS:       targetOS,
		targetArch:     targetArch,
		desktopPID:     desktopPID,
		launchApply:    opts.LaunchApply,
		download:       DownloadState{State: "idle"},
	}
	svc.restoreStagedState()
	return svc
}

func (s *Service) updatesDir() string {
	return filepath.Join(s.stateDir, "updates")
}

func (s *Service) stagedMetaPath() string {
	return filepath.Join(s.updatesDir(), "staged.json")
}

func (s *Service) restoreStagedState() {
	if s.stateDir == "" {
		return
	}
	raw, err := os.ReadFile(s.stagedMetaPath())
	if err != nil {
		return
	}
	var meta StagedMetadata
	if json.Unmarshal(raw, &meta) != nil || meta.FilePath == "" || meta.Version == "" {
		return
	}
	if meta.Platform != s.targetOS || meta.Arch != s.targetArch {
		return
	}
	newer, err := IsNewerVersion(meta.Version, s.currentVersion)
	if err != nil || !newer {
		_ = os.Remove(s.stagedMetaPath())
		return
	}
	info, err := os.Stat(meta.FilePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		_ = os.Remove(s.stagedMetaPath())
		return
	}
	s.download = DownloadState{
		State:           "ready",
		Version:         meta.Version,
		Filename:        meta.Filename,
		FilePath:        meta.FilePath,
		SHA256:          meta.SHA256,
		DownloadedBytes: info.Size(),
		TotalBytes:      info.Size(),
		Percent:         100,
		UpdatedAt:       meta.VerifiedAt,
	}
}

// Config loads persisted update preferences or returns defaults.
func (s *Service) Config(ctx context.Context) Config {
	cfg := Config{
		Repo:      s.defaultRepo,
		APIBase:   strings.TrimSpace(os.Getenv("ASTRORDER_UPDATE_API_BASE")),
		AutoCheck: true,
	}
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if s.store != nil {
		var val any
		var exists bool
		if querier, ok := s.store.(preferenceRowQuerier); ok {
			if row, err := querier.QueryRow(ctx, `SELECT "key",value FROM workspace_preferences WHERE "key"=?`, PrefConfigKey); err == nil && row != nil {
				val = row["value"]
				exists = true
			}
		} else if prefs, err := s.store.ListPreferences(ctx); err == nil {
			val, exists = prefs[PrefConfigKey]
		}
		if exists && val != nil {
			var raw []byte
			if sVal, ok := val.(string); ok {
				raw = []byte(sVal)
			} else {
				raw, _ = json.Marshal(val)
			}
			var saved Config
			if len(raw) > 0 && json.Unmarshal(raw, &saved) == nil {
				if strings.TrimSpace(saved.Repo) != "" {
					cfg.Repo = strings.TrimSpace(saved.Repo)
				}
				if strings.TrimSpace(saved.APIBase) != "" {
					cfg.APIBase = strings.TrimSpace(saved.APIBase)
				}
				cfg.DownloadMirror = strings.TrimSpace(saved.DownloadMirror)
				cfg.AutoCheck = saved.AutoCheck
				cfg.IncludePrerelease = saved.IncludePrerelease
			}
		}
	}
	if normalized, err := NormalizeConfig(cfg, s.defaultRepo); err == nil {
		return normalized
	}
	return cfg
}

// SaveConfig validates and persists update preferences.
func (s *Service) SaveConfig(ctx context.Context, next Config) (Config, error) {
	normalized, err := NormalizeConfig(next, s.defaultRepo)
	if err != nil {
		return Config{}, err
	}
	if s.store != nil {
		if err := s.store.SetPreference(ctx, PrefConfigKey, normalized, true); err != nil {
			return Config{}, fmt.Errorf("保存更新配置失败: %w", err)
		}
	}
	_ = s.SyncHelperSourceConfig(ctx)
	return normalized, nil
}

func (s *Service) canSelfUpdate() (bool, string) {
	if s.targetOS != "windows" && s.targetOS != "darwin" {
		return false, "当前平台仅支持查看新版本，自动安装支持 Windows 与 macOS 桌面客户端"
	}
	if !s.packaged {
		return false, "开发模式运行中，自动安装仅在已安装的桌面客户端内可用"
	}
	if s.stateDir == "" || s.rootDir == "" {
		return false, "缺少安装根目录或状态目录配置"
	}
	if s.launchApply == nil {
		if s.controllerPath == "" {
			return false, "未找到 astrorderctl 更新控制器"
		}
		if _, err := os.Stat(s.controllerPath); err != nil {
			return false, "更新控制器不可用：" + err.Error()
		}
	}
	return true, ""
}

func (s *Service) daemonPendingStatus() (bool, string) {
	if s.rootDir == "" && s.stateDir == "" {
		return false, ""
	}
	var candidates []string
	if s.stateDir != "" {
		candidates = append(candidates, lifecycle.RuntimeDaemonExecutablePath(s.stateDir))
	}
	if s.rootDir != "" {
		candidates = append(candidates, filepath.Join(s.rootDir, "bin", lifecycle.DaemonBinaryName()))
	}
	for _, exe := range candidates {
		if !filepath.IsAbs(exe) {
			continue
		}
		if _, err := os.Stat(exe); err != nil {
			continue
		}
		res, err := lifecycle.CheckDaemonUpdate(exe)
		if err == nil && res.UpdateAvailable {
			return true, res.Message
		}
	}
	return false, ""
}

// Status returns the current snapshot of updater version, GitHub check result, and download state.
func (s *Service) Status(ctx context.Context) StatusSnapshot {
	cfg := s.Config(ctx)
	canUpdate, reason := s.canSelfUpdate()
	daemonPending, daemonMsg := s.daemonPendingStatus()

	s.mu.Lock()
	defer s.mu.Unlock()

	var releaseCopy *ReleaseInfo
	if s.release != nil {
		c := *s.release
		if c.Asset != nil {
			a := *c.Asset
			c.Asset = &a
		}
		if c.ManualAsset != nil {
			m := *c.ManualAsset
			c.ManualAsset = &m
		}
		if len(c.Delta) > 0 {
			dc := make(map[string]DeltaPackage, len(c.Delta))
			for k, v := range c.Delta {
				dc[k] = v
			}
			c.Delta = dc
		}
		releaseCopy = &c
	}
	var checkedAt *time.Time
	if s.lastCheckedAt != nil {
		t := *s.lastCheckedAt
		checkedAt = &t
	}
	updateAvailable := false
	if releaseCopy != nil {
		if newer, err := IsNewerVersion(releaseCopy.Version, s.currentVersion); err == nil && newer {
			updateAvailable = true
		}
	}
	return StatusSnapshot{
		CurrentVersion:      s.currentVersion,
		Commit:              buildinfo.Commit,
		BuildDate:           buildinfo.BuildDate,
		Platform:            s.targetOS,
		Arch:                s.targetArch,
		Packaged:            s.packaged,
		CanSelfUpdate:       canUpdate,
		UnsupportedReason:   reason,
		Config:              cfg,
		Checking:            s.checking,
		LastCheckedAt:       checkedAt,
		CheckError:          s.checkError,
		UpdateAvailable:     updateAvailable,
		Release:             releaseCopy,
		Download:            s.download,
		DaemonUpdatePending: daemonPending,
		DaemonUpdateMessage: daemonMsg,
	}
}

// Check queries GitHub Releases immediately and updates the cached status snapshot.
func (s *Service) Check(ctx context.Context) (StatusSnapshot, error) {
	cfg := s.Config(ctx)

	s.mu.Lock()
	if s.checking {
		s.mu.Unlock()
		return s.Status(ctx), ErrBusy
	}
	s.checking = true
	s.checkError = ""
	s.mu.Unlock()

	checkCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	release, err := CheckLatest(checkCtx, s.httpClient, cfg, s.currentVersion, s.targetOS, s.targetArch)
	now := time.Now().UTC()

	s.mu.Lock()
	s.checking = false
	s.lastCheckedAt = &now
	if err != nil {
		s.checkError = err.Error()
		s.mu.Unlock()
		return s.Status(ctx), err
	}
	s.release = release
	s.checkError = ""
	s.mu.Unlock()

	return s.Status(ctx), nil
}

// StartDownload downloads and SHA-256 verifies the latest discovered release asset asynchronously.
func (s *Service) StartDownload(ctx context.Context) (StatusSnapshot, error) {
	if s.stateDir == "" {
		return s.Status(ctx), ErrUnavailable
	}
	cfg := s.Config(ctx)

	s.mu.Lock()
	if s.download.State == "downloading" || s.download.State == "verifying" || s.download.State == "applying" {
		s.mu.Unlock()
		return s.Status(ctx), ErrBusy
	}
	release := s.release
	s.mu.Unlock()

	if release == nil {
		if _, err := s.Check(ctx); err != nil {
			return s.Status(ctx), err
		}
		s.mu.Lock()
		release = s.release
		s.mu.Unlock()
	}
	if release == nil {
		return s.Status(ctx), errors.New("未获取到可下载的 Release 信息")
	}
	newer, err := IsNewerVersion(release.Version, s.currentVersion)
	if err != nil || !newer {
		return s.Status(ctx), errors.New("当前已是最新版本")
	}
	if release.Asset == nil || release.Asset.URL == "" {
		return s.Status(ctx), ErrNoUpdateAsset
	}
	asset := *release.Asset
	if asset.SHA256 == "" {
		return s.Status(ctx), errors.New("该 Release 缺少 SHA-256 校验摘要，为确保安全拒绝自动下载")
	}

	versionDir := filepath.Join(s.updatesDir(), release.Version)
	if err := os.MkdirAll(versionDir, 0o700); err != nil {
		return s.Status(ctx), fmt.Errorf("创建更新缓存目录失败: %w", err)
	}

	// On Windows packaged installs, prefer component-level incremental delta updates
	// when manifest.Delta is present and reduces download transfer (< 85% of full NSIS).
	if s.targetOS == "windows" && s.packaged && s.rootDir != "" && len(release.Delta) > 0 {
		installDir := ResolveInstallDir(s.rootDir, "windows")
		if selection := PlanWindowsDelta(installDir, release); selection != nil {
			dlCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			planPath := filepath.Join(versionDir, "delta-plan.json")
			s.mu.Lock()
			s.downloadCancel = cancel
			s.download = DownloadState{
				State:      "downloading",
				Version:    release.Version,
				Filename:   fmt.Sprintf("增量更新 (%d 个变更组件)", len(selection.Packages)),
				FilePath:   planPath,
				TotalBytes: selection.TotalBytes,
				Percent:    0,
				UpdatedAt:  time.Now().UTC(),
			}
			s.mu.Unlock()
			go s.runDeltaDownload(dlCtx, cancel, cfg, *release, selection, versionDir, planPath)
			return s.Status(ctx), nil
		}
	}

	targetFile := filepath.Join(versionDir, asset.Filename)

	// Fast path: reuse already downloaded and SHA-256 verified archive.
	if actualHash, err := ComputeFileSHA256(targetFile); err == nil && strings.EqualFold(actualHash, asset.SHA256) {
		info, _ := os.Stat(targetFile)
		var size int64
		if info != nil {
			size = info.Size()
		}
		now := time.Now().UTC()
		_ = s.writeStagedMeta(StagedMetadata{
			Version:    release.Version,
			Tag:        release.Tag,
			Filename:   asset.Filename,
			FilePath:   targetFile,
			SHA256:     strings.ToLower(asset.SHA256),
			Size:       size,
			Kind:       asset.Kind,
			Platform:   asset.Platform,
			Arch:       asset.Arch,
			VerifiedAt: now,
		})
		s.mu.Lock()
		s.download = DownloadState{
			State:           "ready",
			Version:         release.Version,
			Filename:        asset.Filename,
			FilePath:        targetFile,
			SHA256:          strings.ToLower(asset.SHA256),
			DownloadedBytes: size,
			TotalBytes:      size,
			Percent:         100,
			UpdatedAt:       now,
		}
		s.mu.Unlock()
		return s.Status(ctx), nil
	}

	dlCtx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	s.mu.Lock()
	s.downloadCancel = cancel
	s.download = DownloadState{
		State:      "downloading",
		Version:    release.Version,
		Filename:   asset.Filename,
		FilePath:   targetFile,
		SHA256:     strings.ToLower(asset.SHA256),
		TotalBytes: asset.Size,
		Percent:    0,
		UpdatedAt:  time.Now().UTC(),
	}
	s.mu.Unlock()

	go s.runDownload(dlCtx, cancel, cfg, *release, asset, targetFile)
	return s.Status(ctx), nil
}

func (s *Service) runDownload(ctx context.Context, cancel context.CancelFunc, cfg Config, release ReleaseInfo, asset AssetInfo, targetFile string) {
	defer cancel()
	partFile := targetFile + ".part"
	defer os.Remove(partFile)

	candidates := candidateDownloadURLs(asset.URL, cfg.DownloadMirror)
	var lastErr error
	downloaded := false

	for _, candidateURL := range candidates {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		if err := s.streamDownload(ctx, candidateURL, asset.URL, partFile, asset.Size); err != nil {
			lastErr = err
			_ = os.Remove(partFile)
			continue
		}
		downloaded = true
		break
	}

	if !downloaded {
		s.setDownloadError(fmt.Errorf("下载更新包失败: %w", lastErr))
		return
	}

	s.mu.Lock()
	s.download.State = "verifying"
	s.download.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()

	actualHash, err := ComputeFileSHA256(partFile)
	if err != nil {
		s.setDownloadError(fmt.Errorf("校验更新包失败: %w", err))
		return
	}
	if !strings.EqualFold(actualHash, asset.SHA256) {
		s.setDownloadError(fmt.Errorf("更新包 SHA-256 校验不匹配（期望 %s，实际 %s）", asset.SHA256[:12], actualHash[:12]))
		return
	}
	info, err := os.Stat(partFile)
	if err != nil {
		s.setDownloadError(err)
		return
	}
	if err := os.Rename(partFile, targetFile); err != nil {
		s.setDownloadError(fmt.Errorf("保存更新包失败: %w", err))
		return
	}

	now := time.Now().UTC()
	meta := StagedMetadata{
		Version:    release.Version,
		Tag:        release.Tag,
		Filename:   asset.Filename,
		FilePath:   targetFile,
		SHA256:     strings.ToLower(asset.SHA256),
		Size:       info.Size(),
		Kind:       asset.Kind,
		Platform:   asset.Platform,
		Arch:       asset.Arch,
		VerifiedAt: now,
	}
	if err := s.writeStagedMeta(meta); err != nil {
		s.setDownloadError(err)
		return
	}

	s.mu.Lock()
	s.download = DownloadState{
		State:           "ready",
		Version:         release.Version,
		Filename:        asset.Filename,
		FilePath:        targetFile,
		SHA256:          strings.ToLower(asset.SHA256),
		DownloadedBytes: info.Size(),
		TotalBytes:      info.Size(),
		Percent:         100,
		UpdatedAt:       now,
	}
	s.mu.Unlock()
}

func (s *Service) runDeltaDownload(ctx context.Context, cancel context.CancelFunc, cfg Config, release ReleaseInfo, selection *WindowsDeltaSelection, versionDir, planPath string) {
	defer cancel()
	deltaDir := filepath.Join(versionDir, "delta")
	if err := os.MkdirAll(deltaDir, 0o700); err != nil {
		s.setDownloadError(fmt.Errorf("创建增量更新目录失败: %w", err))
		return
	}

	steps := make([]DeltaPlanStep, 0, len(selection.Packages))
	var completedBytes int64
	totalBytes := selection.TotalBytes
	if totalBytes <= 0 {
		for _, item := range selection.Packages {
			totalBytes += item.Package.Size
		}
	}

	for _, item := range selection.Packages {
		if ctx.Err() != nil {
			s.setDownloadError(ctx.Err())
			return
		}
		archivePath := filepath.Join(deltaDir, item.Package.Filename)
		// Reuse already verified delta archive if present.
		if actual, err := ComputeFileSHA256(archivePath); err != nil || !strings.EqualFold(actual, item.Package.SHA256) {
			partFile := archivePath + ".part"
			_ = os.Remove(partFile)
			if err := s.downloadVerifiedFile(ctx, cfg, item.Package.URL, item.Package.SHA256, partFile, maxDeltaArchiveBytes); err != nil {
				_ = os.Remove(partFile)
				s.setDownloadError(fmt.Errorf("下载增量组件 %s 失败: %w", item.Key, err))
				return
			}
			if err := replaceFileAtomic(partFile, archivePath); err != nil {
				_ = os.Remove(partFile)
				s.setDownloadError(fmt.Errorf("保存增量组件 %s 失败: %w", item.Key, err))
				return
			}
		}
		info, _ := os.Stat(archivePath)
		if info != nil {
			completedBytes += info.Size()
		} else {
			completedBytes += item.Package.Size
		}
		pct := 0.0
		if totalBytes > 0 {
			pct = float64(completedBytes) * 100.0 / float64(totalBytes)
			if pct > 99.9 {
				pct = 99.9
			}
		}
		s.mu.Lock()
		s.download.DownloadedBytes = completedBytes
		s.download.TotalBytes = totalBytes
		s.download.Percent = pct
		s.download.UpdatedAt = time.Now().UTC()
		s.mu.Unlock()

		steps = append(steps, DeltaPlanStep{
			Key:           item.Key,
			Kind:          item.Package.Kind,
			Target:        item.Package.Target,
			ArchivePath:   archivePath,
			ArchiveSHA256: strings.ToLower(item.Package.SHA256),
			ContentSHA256: strings.ToLower(item.Package.ContentSHA256),
			Files:         item.Package.Files,
			StageDaemon:   item.StageDaemon,
		})
	}

	s.mu.Lock()
	s.download.State = "verifying"
	s.download.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()

	plan := DeltaPlan{
		Version:            release.Version,
		Tag:                release.Tag,
		Platform:           s.targetOS,
		Arch:               s.targetArch,
		Steps:              steps,
		NextComponentState: selection.NextComponentState,
	}
	planRaw, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		s.setDownloadError(fmt.Errorf("生成增量更新计划失败: %w", err))
		return
	}
	planRaw = append(planRaw, '\n')
	if err := writeFileAtomic(planPath, planRaw, 0o600); err != nil {
		s.setDownloadError(fmt.Errorf("写入增量更新计划失败: %w", err))
		return
	}
	planHash, err := ComputeFileSHA256(planPath)
	if err != nil {
		s.setDownloadError(fmt.Errorf("校验增量更新计划失败: %w", err))
		return
	}

	now := time.Now().UTC()
	label := fmt.Sprintf("增量更新 (%d 个变更组件)", len(steps))
	meta := StagedMetadata{
		Version:    release.Version,
		Tag:        release.Tag,
		Filename:   label,
		FilePath:   planPath,
		SHA256:     planHash,
		Size:       completedBytes,
		Kind:       "windows-delta",
		Platform:   s.targetOS,
		Arch:       s.targetArch,
		VerifiedAt: now,
	}
	if err := s.writeStagedMeta(meta); err != nil {
		s.setDownloadError(err)
		return
	}

	s.mu.Lock()
	s.download = DownloadState{
		State:           "ready",
		Version:         release.Version,
		Filename:        label,
		FilePath:        planPath,
		SHA256:          planHash,
		DownloadedBytes: completedBytes,
		TotalBytes:      completedBytes,
		Percent:         100,
		UpdatedAt:       now,
	}
	s.mu.Unlock()
}

func (s *Service) streamDownload(ctx context.Context, downloadURL, canonicalURL, partFile string, expectedSize int64) error {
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

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	f, err := os.OpenFile(partFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	buf := make([]byte, 128*1024)
	var written int64
	lastTick := time.Now()
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				f.Close()
				return wErr
			}
			written += int64(n)
			if time.Since(lastTick) >= 150*time.Millisecond || readErr == io.EOF {
				lastTick = time.Now()
				pct := 0.0
				if total > 0 {
					pct = float64(written) * 100.0 / float64(total)
					if pct > 99.9 {
						pct = 99.9
					}
				}
				s.mu.Lock()
				s.download.DownloadedBytes = written
				s.download.TotalBytes = total
				s.download.Percent = pct
				s.download.UpdatedAt = time.Now().UTC()
				s.mu.Unlock()
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			f.Close()
			return readErr
		}
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (s *Service) setDownloadError(err error) {
	s.mu.Lock()
	s.download.State = "error"
	s.download.Error = err.Error()
	s.download.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()
}

func (s *Service) writeStagedMeta(meta StagedMetadata) error {
	if err := os.MkdirAll(s.updatesDir(), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(s.updatesDir(), ".staged-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.stagedMetaPath())
}

// Apply verifies the staged update package and launches the detached astrorderctl updater.
func (s *Service) Apply(ctx context.Context, desktopPID int) (StatusSnapshot, error) {
	if ok, reason := s.canSelfUpdate(); !ok {
		return s.Status(ctx), errors.New(reason)
	}

	s.mu.Lock()
	if s.download.State == "downloading" || s.download.State == "verifying" || s.download.State == "applying" {
		s.mu.Unlock()
		return s.Status(ctx), ErrBusy
	}
	if s.download.State != "ready" || s.download.FilePath == "" {
		s.mu.Unlock()
		return s.Status(ctx), ErrNoStagedUpdate
	}
	dl := s.download
	s.download.State = "applying"
	s.download.Error = ""
	s.download.UpdatedAt = time.Now().UTC()
	s.mu.Unlock()

	actualHash, err := ComputeFileSHA256(dl.FilePath)
	if err != nil || !strings.EqualFold(actualHash, dl.SHA256) {
		s.setDownloadError(errors.New("已下载的更新包完整性校验失败，请重新下载"))
		return s.Status(ctx), errors.New("已下载的更新包完整性校验失败，请重新下载")
	}

	pid := desktopPID
	if pid <= 0 {
		pid = s.desktopPID
	}
	opts := ApplyOptions{
		RootDir:        s.rootDir,
		StateDir:       s.stateDir,
		InstallDir:     ResolveInstallDir(s.rootDir, s.targetOS),
		PackagePath:    dl.FilePath,
		Version:        dl.Version,
		ExpectedSHA256: dl.SHA256,
		DesktopPID:     pid,
		Relaunch:       true,
	}

	launcher := s.launchApply
	if launcher == nil {
		launcher = s.spawnDetachedApply
	}
	if err := launcher(opts); err != nil {
		s.setDownloadError(fmt.Errorf("启动独立更新程序失败: %w", err))
		return s.Status(ctx), err
	}
	return s.Status(ctx), nil
}

func (s *Service) spawnDetachedApply(opts ApplyOptions) error {
	args := []string{
		"update", "apply",
		"--root", opts.RootDir,
		"--state-dir", opts.StateDir,
		"--package", opts.PackagePath,
		"--version", opts.Version,
		"--sha256", opts.ExpectedSHA256,
	}
	if opts.InstallDir != "" {
		args = append(args, "--install-dir", opts.InstallDir)
	}
	if opts.DesktopPID > 0 {
		args = append(args, "--desktop-pid", strconv.Itoa(opts.DesktopPID))
	}
	if opts.Relaunch {
		args = append(args, "--relaunch")
	}

	logDir := filepath.Join(opts.StateDir, "logs")
	_ = os.MkdirAll(logDir, 0o700)
	logFile, err := os.OpenFile(filepath.Join(logDir, "app-update.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}

	// Copy astrorderctl to a temp location outside the install directory before
	// invoking it so replacing the installation tree cannot collide with the
	// running updater controller image on Windows or macOS.
	runnerPath, err := copyControllerForSelfUpdate(s.controllerPath, opts.StateDir)
	if err != nil {
		logFile.Close()
		return err
	}

	cmd, err := startIndependentProcess(func() *exec.Cmd {
		c := exec.Command(runnerPath, args...)
		c.Dir = opts.StateDir
		c.Stdout = logFile
		c.Stderr = logFile
		return c
	})
	if err != nil {
		logFile.Close()
		return err
	}
	_ = logFile.Close()
	return cmd.Process.Release()
}

func copyControllerForSelfUpdate(ctlPath, stateDir string) (string, error) {
	dir := filepath.Join(stateDir, "updates", "runner")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "astrorderctl-updater"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dest := filepath.Join(dir, fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, filepath.Ext(name)), time.Now().UnixNano(), filepath.Ext(name)))
	src, err := os.Open(ctlPath)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := dst.Sync(); err != nil {
		dst.Close()
		_ = os.Remove(dest)
		return "", err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(dest)
		return "", err
	}
	return dest, nil
}

// ResolveInstallDir computes the install root (Windows install dir or macOS .app bundle) from server RootDir.
func ResolveInstallDir(rootDir, targetOS string) string {
	clean := filepath.Clean(rootDir)
	if targetOS == "darwin" {
		// Standard bundle layout: <dir>/Astrorder.app/Contents/Resources/server
		cur := clean
		for i := 0; i < 6; i++ {
			if strings.HasSuffix(strings.ToLower(cur), ".app") {
				return cur
			}
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
		return filepath.Dir(clean)
	}
	if strings.EqualFold(filepath.Base(clean), "server") {
		return filepath.Dir(clean)
	}
	return clean
}

// ComputeFileSHA256 computes the lowercase hex SHA-256 digest of a file.
func ComputeFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
