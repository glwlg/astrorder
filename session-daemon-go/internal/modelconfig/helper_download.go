package modelconfig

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
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"astrorder.dev/session-daemon/internal/buildinfo"
)

const (
	defaultHelperWebBase        = "https://github.com"
	defaultHelperUpdateRepo     = "glwlg/astrorder"
	maxHelperManifestBytes      = 1 << 20
	maxHelperArchiveBytes       = maxModelHelperBytes * 3
	maxHelperChecksumsBytes     = 64 * 1024
	maxHelperArchiveEntries     = 16
	helperMirrorManifestTimeout = 10 * time.Second
	helperMirrorArchiveTimeout  = 30 * time.Second
)

var (
	validHelperRepoPattern   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	validHelperSHA256Pattern = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)

	allowedHelperArchiveFiles = map[string]bool{
		"astrorder-model-helper": true,
		"astrorder-helper":       true,
		"astrorder-agent":        true,
		"aoa":                    true,
		"SHA256SUMS":             true,
	}

	helperDownloadLocksMu sync.Mutex
	helperDownloadLocks   = make(map[string]*sync.Mutex)

	helperDownloadHTTPClient = &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if err := validateHelperURL(req.URL.String()); err != nil {
				return fmt.Errorf("disallowed redirect target: %w", err)
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
)

type helperSourceConfig struct {
	Repo           string `json:"repo,omitempty"`
	DownloadMirror string `json:"download_mirror,omitempty"`
	WebBase        string `json:"web_base,omitempty"`
	Version        string `json:"version,omitempty"`
}

type helperReleaseManifest struct {
	Version    string                             `json:"version"`
	Tag        string                             `json:"tag"`
	Components map[string]helperManifestComponent `json:"components"`
}

type helperManifestComponent struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Kind     string `json:"kind"`
}

func isSupportedHelperPlatform(platform string) bool {
	return platform == "linux-amd64" || platform == "linux-arm64"
}

func hasModelHelperBinary(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "astrorder-model-helper"))
	return err == nil && !info.IsDir()
}

func findBundledHelperDir(targetDir, platform string) string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	bundledDir := filepath.Join(filepath.Dir(exe), "helpers", platform)
	if filepath.Clean(bundledDir) == filepath.Clean(targetDir) {
		return ""
	}
	if hasModelHelperBinary(bundledDir) {
		return bundledDir
	}
	return ""
}

func normalizeReleaseVersion(raw string) string {
	v := strings.TrimSpace(raw)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if v == "" || strings.EqualFold(v, "dev") || strings.HasSuffix(strings.ToLower(v), "-dev") {
		return ""
	}
	if strings.ContainsAny(v, "/\\ \t\r\n?#") {
		return ""
	}
	return v
}

func canAttemptHelperDownload(assetsDir string) bool {
	if os.Getenv("ASTRORDER_DISABLE_HELPER_DOWNLOAD") == "1" {
		return false
	}
	if strings.TrimSpace(assetsDir) == "" {
		return false
	}
	if strings.TrimSpace(os.Getenv("ASTRORDER_UPDATE_WEB_BASE")) != "" {
		return true
	}
	if info, err := os.Stat(filepath.Join(assetsDir, "source.json")); err == nil && !info.IsDir() {
		return true
	}
	return normalizeReleaseVersion(buildinfo.Version) != ""
}

func lockHelperDownload(assetsDir, platform string) func() {
	cleaned := filepath.Clean(assetsDir)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	key := cleaned + "\x00" + platform

	helperDownloadLocksMu.Lock()
	mu, ok := helperDownloadLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		helperDownloadLocks[key] = mu
	}
	helperDownloadLocksMu.Unlock()

	mu.Lock()
	return mu.Unlock
}

// ensureModelHelperAsset resolves the local directory containing astrorder-model-helper
// and SHA256SUMS for platform ("linux-amd64" or "linux-arm64").
//
// Resolution order:
//  1. Existing <assetsDir>/<platform>/astrorder-model-helper (never overwritten).
//  2. Offline bundled fallback <ExeDir>/helpers/<platform>/astrorder-model-helper.
//  3. On-demand download from GitHub Releases (when allowed) into <assetsDir>/<platform>.
func ensureModelHelperAsset(ctx context.Context, assetsDir, platform string) (string, error) {
	if !isSupportedHelperPlatform(platform) {
		return "", fmt.Errorf("unsupported helper platform %q", platform)
	}
	assetsDir = strings.TrimSpace(assetsDir)
	if assetsDir == "" {
		return "", errors.New("helper assets directory is empty")
	}

	targetDir := filepath.Join(assetsDir, platform)
	if hasModelHelperBinary(targetDir) {
		return targetDir, nil
	}
	if bundledDir := findBundledHelperDir(targetDir, platform); bundledDir != "" {
		return bundledDir, nil
	}
	if !canAttemptHelperDownload(assetsDir) {
		return "", fmt.Errorf("helper binary not found in %s", targetDir)
	}

	unlock := lockHelperDownload(assetsDir, platform)
	defer unlock()

	if hasModelHelperBinary(targetDir) {
		return targetDir, nil
	}
	if bundledDir := findBundledHelperDir(targetDir, platform); bundledDir != "" {
		return bundledDir, nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	cfg, err := resolveHelperDownloadConfig(assetsDir)
	if err != nil {
		return "", err
	}

	manifest, comp, mirrorUntrusted, err := fetchHelperReleaseManifest(ctx, helperDownloadHTTPClient, cfg, platform)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(assetsDir, 0o700); err != nil {
		return "", fmt.Errorf("prepare helper cache dir: %w", err)
	}

	effectiveMirror := cfg.DownloadMirror
	if mirrorUntrusted {
		effectiveMirror = ""
	}
	archivePath, err := downloadHelperArchive(ctx, helperDownloadHTTPClient, assetsDir, platform, comp.URL, comp.SHA256, effectiveMirror)
	if err != nil {
		return "", err
	}
	defer os.Remove(archivePath)

	releaseVersion := strings.TrimSpace(manifest.Version)
	if releaseVersion == "" {
		releaseVersion = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(manifest.Tag), "v"), "V")
	}
	if releaseVersion == "" {
		releaseVersion = "unknown"
	}

	if err := extractAndPublishHelperArchive(assetsDir, targetDir, platform, archivePath, releaseVersion); err != nil {
		return "", err
	}
	return targetDir, nil
}

func resolveHelperDownloadConfig(assetsDir string) (helperSourceConfig, error) {
	var fileCfg helperSourceConfig
	raw, err := os.ReadFile(filepath.Join(assetsDir, "source.json"))
	if err == nil {
		if unmarshalErr := json.Unmarshal(raw, &fileCfg); unmarshalErr != nil {
			return helperSourceConfig{}, fmt.Errorf("invalid helper source.json: %w", unmarshalErr)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return helperSourceConfig{}, fmt.Errorf("read helper source.json: %w", err)
	}

	repo := strings.TrimSpace(fileCfg.Repo)
	if repo == "" {
		repo = strings.TrimSpace(buildinfo.UpdateRepo)
	}
	if repo == "" {
		repo = defaultHelperUpdateRepo
	}
	if !validHelperRepoPattern.MatchString(repo) {
		return helperSourceConfig{}, fmt.Errorf("invalid helper update repo %q", repo)
	}

	webBase := strings.TrimSpace(os.Getenv("ASTRORDER_UPDATE_WEB_BASE"))
	if webBase == "" {
		webBase = strings.TrimSpace(fileCfg.WebBase)
	}
	if webBase == "" {
		webBase = defaultHelperWebBase
	}
	webBase = strings.TrimRight(webBase, "/")
	if err := validateHelperURL(webBase); err != nil {
		return helperSourceConfig{}, fmt.Errorf("invalid helper update web_base %q: %w", webBase, err)
	}

	mirror := strings.TrimSpace(fileCfg.DownloadMirror)
	if mirror != "" {
		if err := validateHelperMirrorSpec(mirror); err != nil {
			mirror = ""
		}
	}

	version := normalizeReleaseVersion(fileCfg.Version)
	if version == "" {
		version = normalizeReleaseVersion(buildinfo.Version)
	}

	return helperSourceConfig{
		Repo:           repo,
		DownloadMirror: mirror,
		WebBase:        webBase,
		Version:        version,
	}, nil
}

func validateHelperURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return errors.New("must be a valid absolute URL without userinfo")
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
	return errors.New("only HTTPS URLs (or loopback HTTP for tests) are allowed")
}

func applyHelperDownloadMirror(rawURL, mirror string) string {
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

func validateHelperMirrorSpec(raw string) error {
	sample := applyHelperDownloadMirror(defaultHelperWebBase+"/glwlg/astrorder/releases/download/v0.1.0/test.tar.gz", raw)
	if sample == "" {
		return errors.New("empty mirror template")
	}
	return validateHelperURL(sample)
}

func candidateHelperDownloadURLs(rawURL, mirror string) []string {
	var list []string
	if m := applyHelperDownloadMirror(rawURL, mirror); m != "" && m != rawURL {
		list = append(list, m)
	}
	list = append(list, rawURL)
	return list
}

func validateHelperComponentURL(rawURL, webBase, repo string) error {
	trimmed := strings.TrimSpace(rawURL)
	if err := validateHelperURL(trimmed); err != nil {
		return err
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return err
	}
	if strings.Contains(parsed.Path, "..") || strings.Contains(parsed.RawPath, "..") || strings.ContainsAny(parsed.Path, "\\\x00") {
		return fmt.Errorf("unsafe path in component URL: %s", rawURL)
	}

	allowedBases := []string{strings.TrimRight(webBase, "/"), defaultHelperWebBase}
	for _, base := range allowedBases {
		bp, bErr := url.Parse(base)
		if bErr != nil || bp.Host == "" {
			continue
		}
		if !strings.EqualFold(parsed.Scheme, bp.Scheme) || !strings.EqualFold(parsed.Host, bp.Host) {
			continue
		}
		expectedPrefix := strings.TrimRight(bp.Path, "/") + "/" + repo + "/releases/download/"
		if strings.HasPrefix(strings.ToLower(parsed.Path), strings.ToLower(expectedPrefix)) && len(parsed.Path) > len(expectedPrefix) {
			return nil
		}
	}
	return fmt.Errorf("untrusted helper component URL: %s", rawURL)
}

func fetchHelperReleaseManifest(ctx context.Context, client *http.Client, cfg helperSourceConfig, platform string) (*helperReleaseManifest, *helperManifestComponent, bool, error) {
	var manifestURLs []string
	if cfg.Version != "" {
		manifestURLs = append(manifestURLs, fmt.Sprintf("%s/%s/releases/download/%s/release-manifest.json", cfg.WebBase, cfg.Repo, url.PathEscape("v"+cfg.Version)))
	}
	manifestURLs = append(manifestURLs, fmt.Sprintf("%s/%s/releases/latest/download/release-manifest.json", cfg.WebBase, cfg.Repo))

	compKey := "helpers-" + platform
	var lastErr error
	mirrorUntrusted := false

	for _, manifestURL := range manifestURLs {
		effectiveMirror := cfg.DownloadMirror
		if mirrorUntrusted {
			effectiveMirror = ""
		}
		candidates := candidateHelperDownloadURLs(manifestURL, effectiveMirror)
		for idx, u := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, nil, mirrorUntrusted, err
			}
			isMirror := u != manifestURL
			attemptCtx := ctx
			var cancel context.CancelFunc
			if len(candidates) > 1 && idx < len(candidates)-1 {
				attemptCtx, cancel = context.WithTimeout(ctx, helperMirrorManifestTimeout)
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
			req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(buildinfo.Version))
			if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" && !isMirror {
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
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxHelperManifestBytes+1))
			resp.Body.Close()
			if cancel != nil {
				cancel()
			}
			if readErr != nil {
				lastErr = readErr
				continue
			}
			if len(body) > maxHelperManifestBytes {
				lastErr = fmt.Errorf("manifest from %s exceeds size limit", u)
				continue
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				lastErr = fmt.Errorf("manifest %s returned status %d", u, resp.StatusCode)
				continue
			}

			var manifest helperReleaseManifest
			if err := json.Unmarshal(body, &manifest); err != nil {
				lastErr = fmt.Errorf("invalid manifest JSON from %s: %w", u, err)
				continue
			}

			comp, ok := manifest.Components[compKey]
			if !ok {
				lastErr = fmt.Errorf("manifest from %s missing component %s", u, compKey)
				continue
			}
			comp.SHA256 = strings.ToLower(strings.TrimSpace(comp.SHA256))
			if !validHelperSHA256Pattern.MatchString(comp.SHA256) {
				lastErr = fmt.Errorf("manifest component %s has invalid sha256", compKey)
				continue
			}
			if comp.Kind != "" && comp.Kind != "helpers-tar-gz" {
				lastErr = fmt.Errorf("manifest component %s has unsupported kind %q", compKey, comp.Kind)
				continue
			}
			if comp.Size < 0 || comp.Size > maxHelperArchiveBytes {
				lastErr = fmt.Errorf("manifest component %s has invalid size %d", compKey, comp.Size)
				continue
			}
			comp.URL = strings.TrimSpace(comp.URL)
			if err := validateHelperComponentURL(comp.URL, cfg.WebBase, cfg.Repo); err != nil {
				if isMirror {
					mirrorUntrusted = true
				}
				lastErr = err
				continue
			}
			return &manifest, &comp, mirrorUntrusted, nil
		}
	}

	if lastErr == nil {
		lastErr = errors.New("no helper release manifest available")
	}
	return nil, nil, mirrorUntrusted, lastErr
}

func downloadHelperArchive(ctx context.Context, client *http.Client, assetsDir, platform, directURL, expectedSHA256, mirror string) (string, error) {
	candidates := candidateHelperDownloadURLs(directURL, mirror)
	var lastErr error

	for idx, u := range candidates {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		isMirror := u != directURL
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(candidates) > 1 && idx < len(candidates)-1 {
			attemptCtx, cancel = context.WithTimeout(ctx, helperMirrorArchiveTimeout)
		}

		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, u, nil)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "Astrorder/"+strings.TrimSpace(buildinfo.Version))
		if token := strings.TrimSpace(os.Getenv("ASTRORDER_GITHUB_TOKEN")); token != "" && !isMirror {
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

		tmpPath, dlErr := saveVerifiedArchiveResponse(resp, assetsDir, platform, expectedSHA256)
		resp.Body.Close()
		if cancel != nil {
			cancel()
		}
		if dlErr != nil {
			lastErr = dlErr
			continue
		}
		return tmpPath, nil
	}

	if lastErr == nil {
		lastErr = errors.New("helper archive download failed")
	}
	return "", lastErr
}

func saveVerifiedArchiveResponse(resp *http.Response, assetsDir, platform, expectedSHA256 string) (string, error) {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("helper archive download returned status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxHelperArchiveBytes {
		return "", fmt.Errorf("helper archive size %d exceeds limit", resp.ContentLength)
	}

	tmpFile, err := os.CreateTemp(assetsDir, ".download-"+platform+"-*.tar.gz")
	if err != nil {
		return "", fmt.Errorf("create temp archive file: %w", err)
	}
	tmpPath := tmpFile.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(resp.Body, maxHelperArchiveBytes+1))
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return "", fmt.Errorf("download helper archive: %w", copyErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("close helper archive: %w", closeErr)
	}
	if written == 0 || written > maxHelperArchiveBytes {
		return "", fmt.Errorf("helper archive has invalid size %d", written)
	}

	actualSHA256 := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA256 != strings.ToLower(strings.TrimSpace(expectedSHA256)) {
		return "", fmt.Errorf("helper archive sha256 mismatch: got %s want %s", actualSHA256, expectedSHA256)
	}

	keep = true
	return tmpPath, nil
}

func extractAndPublishHelperArchive(assetsDir, targetDir, platform, archivePath, releaseVersion string) error {
	stageDir, err := os.MkdirTemp(assetsDir, ".stage-"+platform+"-*")
	if err != nil {
		return fmt.Errorf("create helper staging dir: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	if err := extractVerifiedHelperTarGz(archivePath, stageDir); err != nil {
		return err
	}

	ver := strings.TrimSpace(releaseVersion)
	if ver == "" {
		ver = "unknown"
	}
	if err := os.WriteFile(filepath.Join(stageDir, ".release-version"), []byte(ver+"\n"), 0o600); err != nil {
		return fmt.Errorf("write .release-version: %w", err)
	}

	if err := publishHelperStageDir(stageDir, targetDir); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func extractVerifiedHelperTarGz(archivePath, stageDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open helper archive: %w", err)
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("decompress helper archive: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	seen := make(map[string]bool)
	extractedDigests := make(map[string]string)
	var sumsContent string
	var totalBytes int64
	entryCount := 0

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read helper archive: %w", err)
		}
		entryCount++
		if entryCount > maxHelperArchiveEntries {
			return errors.New("helper archive has too many entries")
		}

		name, skip, err := sanitizeHelperTarEntry(hdr)
		if err != nil {
			return err
		}
		if skip {
			continue
		}
		if seen[name] {
			return fmt.Errorf("duplicate entry %q in helper archive", name)
		}
		seen[name] = true

		maxEntryBytes := int64(maxModelHelperBytes)
		mode := os.FileMode(0o700)
		if name == "SHA256SUMS" {
			maxEntryBytes = maxHelperChecksumsBytes
			mode = 0o600
		}
		if hdr.Size < 0 || hdr.Size > maxEntryBytes {
			return fmt.Errorf("helper archive entry %q has invalid size %d", name, hdr.Size)
		}

		destPath := filepath.Join(stageDir, name)
		digest, written, rawText, err := extractSingleHelperFile(tr, destPath, mode, maxEntryBytes, name == "SHA256SUMS")
		if err != nil {
			return fmt.Errorf("extract %q: %w", name, err)
		}
		totalBytes += written
		if totalBytes > int64(maxModelHelperBytes)*4 {
			return errors.New("helper archive extracted size exceeds limit")
		}
		if name == "SHA256SUMS" {
			sumsContent = rawText
		} else {
			if written == 0 {
				return fmt.Errorf("helper archive entry %q is empty", name)
			}
			extractedDigests[name] = digest
		}
	}

	if err := gzr.Close(); err != nil {
		return fmt.Errorf("verify helper archive gzip stream: %w", err)
	}

	modelDigest, ok := extractedDigests["astrorder-model-helper"]
	if !ok {
		return errors.New("helper archive missing astrorder-model-helper")
	}

	canonicalSums := modelDigest + "  astrorder-model-helper\n"
	if seen["SHA256SUMS"] {
		if err := verifyHelperSHA256SUMS(sumsContent, extractedDigests); err != nil {
			return err
		}
		if strings.TrimSpace(sumsContent) != modelDigest+"  astrorder-model-helper" {
			if err := os.WriteFile(filepath.Join(stageDir, "SHA256SUMS"), []byte(canonicalSums), 0o600); err != nil {
				return fmt.Errorf("normalize SHA256SUMS: %w", err)
			}
		}
	} else {
		if err := os.WriteFile(filepath.Join(stageDir, "SHA256SUMS"), []byte(canonicalSums), 0o600); err != nil {
			return fmt.Errorf("write SHA256SUMS: %w", err)
		}
	}

	return nil
}

func sanitizeHelperTarEntry(hdr *tar.Header) (string, bool, error) {
	rawName := hdr.Name
	if rawName == "" || strings.ContainsAny(rawName, "\x00\\") || strings.HasPrefix(rawName, "/") {
		return "", false, fmt.Errorf("unsafe path in helper archive: %q", rawName)
	}
	for _, seg := range strings.Split(rawName, "/") {
		if seg == ".." {
			return "", false, fmt.Errorf("path traversal in helper archive: %q", rawName)
		}
	}
	if hdr.Typeflag == tar.TypeDir {
		if strings.TrimSuffix(rawName, "/") == "." {
			return "", true, nil
		}
		return "", false, fmt.Errorf("unexpected directory in helper archive: %q", rawName)
	}
	if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
		return "", false, fmt.Errorf("disallowed non-regular entry %q in helper archive", rawName)
	}
	name := strings.TrimPrefix(rawName, "./")
	if strings.Contains(name, "/") {
		return "", false, fmt.Errorf("nested path not allowed in helper archive: %q", rawName)
	}
	if !allowedHelperArchiveFiles[name] {
		return "", false, fmt.Errorf("disallowed file %q in helper archive", rawName)
	}
	return name, false, nil
}

func extractSingleHelperFile(r io.Reader, destPath string, mode os.FileMode, maxBytes int64, captureText bool) (string, int64, string, error) {
	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return "", 0, "", err
	}
	hasher := sha256.New()
	var buf strings.Builder
	var dst io.Writer = io.MultiWriter(out, hasher)
	if captureText {
		dst = io.MultiWriter(out, hasher, &buf)
	}
	written, copyErr := io.Copy(dst, io.LimitReader(r, maxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return "", written, "", copyErr
	}
	if closeErr != nil {
		return "", written, "", closeErr
	}
	if written > maxBytes {
		return "", written, "", fmt.Errorf("size exceeds limit (%d bytes)", maxBytes)
	}
	return hex.EncodeToString(hasher.Sum(nil)), written, buf.String(), nil
}

func verifyHelperSHA256SUMS(sumsRaw string, extractedDigests map[string]string) error {
	lines := strings.Split(strings.ReplaceAll(sumsRaw, "\r\n", "\n"), "\n")
	verified := make(map[string]string)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		idx := strings.IndexAny(trimmed, " \t")
		if idx <= 0 {
			return errors.New("malformed SHA256SUMS entry in helper archive")
		}
		digest := strings.ToLower(trimmed[:idx])
		if !validHelperSHA256Pattern.MatchString(digest) {
			return errors.New("invalid SHA256SUMS digest in helper archive")
		}
		filename := strings.TrimSpace(trimmed[idx+1:])
		filename = strings.TrimPrefix(filename, "*")
		filename = strings.TrimPrefix(filename, "./")
		if filename == "" || strings.ContainsAny(filename, "/\\\x00") {
			return fmt.Errorf("invalid SHA256SUMS filename %q in helper archive", filename)
		}
		if prev, dup := verified[filename]; dup && prev != digest {
			return fmt.Errorf("conflicting SHA256SUMS entries for %q", filename)
		}
		verified[filename] = digest
		if actual, ok := extractedDigests[filename]; ok && actual != digest {
			return fmt.Errorf("helper archive SHA256SUMS mismatch for %s", filename)
		}
	}

	modelDigest, ok := verified["astrorder-model-helper"]
	if !ok {
		return errors.New("helper archive SHA256SUMS missing astrorder-model-helper")
	}
	if actual := extractedDigests["astrorder-model-helper"]; actual != modelDigest {
		return errors.New("helper archive astrorder-model-helper checksum mismatch")
	}
	return nil
}

func publishHelperStageDir(stageDir, targetDir string) error {
	if err := os.Rename(stageDir, targetDir); err == nil {
		return nil
	} else {
		if hasModelHelperBinary(targetDir) {
			// Another process published the helper concurrently.
			_ = os.RemoveAll(stageDir)
			return nil
		}
		// On Windows, os.Rename fails if an empty target directory already exists.
		if entries, readErr := os.ReadDir(targetDir); readErr == nil && len(entries) == 0 {
			_ = os.Remove(targetDir)
			if retryErr := os.Rename(stageDir, targetDir); retryErr == nil {
				return nil
			}
			if hasModelHelperBinary(targetDir) {
				_ = os.RemoveAll(stageDir)
				return nil
			}
		}
		return fmt.Errorf("publish downloaded helper to %s: %w", targetDir, err)
	}
}
