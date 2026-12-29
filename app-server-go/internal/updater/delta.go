package updater

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	componentStateRelPath = "server/component-state.json"
	maxDeltaArchiveBytes  = 128 * 1024 * 1024
	maxDeltaEntryBytes    = 128 * 1024 * 1024
)

var requiredWindowsDeltaKeys = []string{
	"frontend",
	"plugins-official",
	"windows-amd64-desktop",
	"windows-amd64-app",
	"windows-amd64-sessiond",
	"windows-amd64-tools",
}

// optionalWindowsDeltaKeys are incrementally synced whenever present in a release manifest
// (e.g. unpacked Chrome/Edge MV3 Web Sentinel extension dist), while remaining optional for
// backwards compatibility with older releases that predate them.
var optionalWindowsDeltaKeys = []string{
	"web-sentinel-ext",
	"mygo-web",
}

// WindowsDeltaSelection holds the minimal set of changed component packages for a Windows install.
type WindowsDeltaSelection struct {
	Packages           []selectedDeltaPackage
	TotalBytes         int64
	NextComponentState map[string]string
}

type selectedDeltaPackage struct {
	Key         string
	Package     DeltaPackage
	StageDaemon bool
}

// ReadComponentState loads <installDir>/server/component-state.json when present.
func ReadComponentState(installDir string) ComponentState {
	state := ComponentState{Components: map[string]string{}}
	if strings.TrimSpace(installDir) == "" {
		return state
	}
	raw, err := os.ReadFile(filepath.Join(installDir, filepath.FromSlash(componentStateRelPath)))
	if err != nil {
		return state
	}
	var parsed ComponentState
	if json.Unmarshal(raw, &parsed) == nil && parsed.Components != nil {
		return parsed
	}
	return state
}

// WriteComponentState atomically writes <installDir>/server/component-state.json.
func WriteComponentState(installDir string, state ComponentState) error {
	if strings.TrimSpace(installDir) == "" {
		return errors.New("install directory is required")
	}
	if state.Components == nil {
		state.Components = map[string]string{}
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(installDir, filepath.FromSlash(componentStateRelPath)), raw, 0o644)
}

// PlanWindowsDelta inspects local installed files against release.Delta and returns
// an incremental update selection when delta transfer saves meaningful bandwidth
// (< 85% of the full NSIS installer size). Returns nil when a full installer should be used.
func PlanWindowsDelta(installDir string, release *ReleaseInfo) *WindowsDeltaSelection {
	installDir = strings.TrimSpace(installDir)
	if installDir == "" || release == nil || len(release.Delta) == 0 {
		return nil
	}
	for _, key := range requiredWindowsDeltaKeys {
		pkg, ok := release.Delta[key]
		if !ok || pkg.Filename == "" || pkg.URL == "" || !validSHA256Pattern.MatchString(pkg.SHA256) {
			return nil
		}
	}

	deltaKeys := make([]string, 0, len(requiredWindowsDeltaKeys)+len(optionalWindowsDeltaKeys))
	deltaKeys = append(deltaKeys, requiredWindowsDeltaKeys...)
	for _, key := range optionalWindowsDeltaKeys {
		if pkg, ok := release.Delta[key]; ok && pkg.Filename != "" && pkg.URL != "" && validSHA256Pattern.MatchString(pkg.SHA256) {
			deltaKeys = append(deltaKeys, key)
		}
	}

	state := ReadComponentState(installDir)
	nextState := make(map[string]string, 4)
	var selected []selectedDeltaPackage
	var totalBytes int64

	for _, key := range deltaKeys {
		pkg := release.Delta[key]
		needsUpdate := false

		switch pkg.Kind {
		case "dir-tar-gz":
			targetRel := cleanSafeRelPath(pkg.Target)
			if targetRel == "" {
				return nil
			}
			if pkg.ContentSHA256 != "" {
				nextState[key] = strings.ToLower(pkg.ContentSHA256)
			}
			targetAbs := filepath.Join(installDir, filepath.FromSlash(targetRel))
			info, err := os.Stat(targetAbs)
			if err != nil || !info.IsDir() {
				needsUpdate = true
			} else if pkg.ContentSHA256 == "" || !strings.EqualFold(state.Components[key], pkg.ContentSHA256) {
				needsUpdate = true
			}

		case "files-tar-gz":
			if len(pkg.Files) == 0 {
				return nil
			}
			isDaemonPkg := key == "windows-amd64-sessiond"
			for relPath, wantHash := range pkg.Files {
				cleanRel := cleanSafeRelPath(relPath)
				wantHash = strings.ToLower(strings.TrimSpace(wantHash))
				if cleanRel == "" || !validSHA256Pattern.MatchString(wantHash) {
					return nil
				}
				localPath := filepath.Join(installDir, filepath.FromSlash(cleanRel))
				actualHash, err := ComputeFileSHA256(localPath)
				if err == nil && strings.EqualFold(actualHash, wantHash) {
					continue
				}
				// If a matching daemon update is already staged as .new, no need to re-download sessiond.
				if isDaemonPkg {
					stagedPath := localPath + ".new"
					if stagedHash, sErr := ComputeFileSHA256(stagedPath); sErr == nil && strings.EqualFold(stagedHash, wantHash) {
						continue
					}
				}
				needsUpdate = true
				break
			}

		default:
			return nil
		}

		if needsUpdate {
			selected = append(selected, selectedDeltaPackage{
				Key:         key,
				Package:     pkg,
				StageDaemon: key == "windows-amd64-sessiond",
			})
			totalBytes += pkg.Size
		}
	}

	if len(selected) == 0 {
		return nil
	}
	if release.Asset != nil && release.Asset.Size > 0 && totalBytes >= (release.Asset.Size*85)/100 {
		return nil
	}
	return &WindowsDeltaSelection{
		Packages:           selected,
		TotalBytes:         totalBytes,
		NextComponentState: nextState,
	}
}

func cleanSafeRelPath(raw string) string {
	clean := path.Clean(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	clean = strings.TrimPrefix(clean, "./")
	if clean == "" || clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") || clean == ".." {
		return ""
	}
	if strings.Contains(clean, ":") {
		return ""
	}
	return clean
}

// extractSafeTarGz extracts regular files and directories from a .tar.gz archive into destDir,
// strictly rejecting path traversal, symlinks, and oversized entries.
func extractSafeTarGz(archivePath, destDir string) error {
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

	cleanDest := filepath.Clean(destDir)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		rel := cleanSafeRelPath(hdr.Name)
		if rel == "" {
			if hdr.Typeflag == tar.TypeDir {
				continue
			}
			return fmt.Errorf("归档包含非法路径 %q", hdr.Name)
		}
		targetPath := filepath.Join(cleanDest, filepath.FromSlash(rel))
		if targetPath != cleanDest && !strings.HasPrefix(targetPath, cleanDest+string(filepath.Separator)) {
			return fmt.Errorf("归档路径越界 %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if hdr.Size < 0 || hdr.Size > maxDeltaEntryBytes {
				return fmt.Errorf("归档文件 %s 超出体积限制", rel)
			}
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if hdr.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := os.OpenFile(targetPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(out, io.LimitReader(tr, maxDeltaEntryBytes+1))
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
			if n > maxDeltaEntryBytes {
				return fmt.Errorf("归档文件 %s 解压超出限制", rel)
			}
		default:
			return fmt.Errorf("归档包含不支持的条目类型 %q", hdr.Name)
		}
	}
	return nil
}

// applyDeltaStepsToInstallDir applies verified delta steps into installDir.
// Daemon files marked StageDaemon are written to `<path>.new` (never replacing a running daemon).
func applyDeltaStepsToInstallDir(installDir string, plan DeltaPlan) (daemonStaged bool, err error) {
	if strings.TrimSpace(installDir) == "" {
		return false, errors.New("install directory is required")
	}
	// Pre-verify every archive's SHA-256 before mutating installDir.
	for _, step := range plan.Steps {
		if step.ArchivePath == "" || !validSHA256Pattern.MatchString(step.ArchiveSHA256) {
			return false, fmt.Errorf("增量更新步骤 %s 缺少有效归档或校验摘要", step.Key)
		}
		actual, hErr := ComputeFileSHA256(step.ArchivePath)
		if hErr != nil || !strings.EqualFold(actual, step.ArchiveSHA256) {
			return false, fmt.Errorf("增量更新归档 %s SHA-256 校验失败", step.Key)
		}
	}

	stageBase, err := os.MkdirTemp(filepath.Dir(plan.Steps[0].ArchivePath), ".delta-apply-*")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(stageBase)

	for _, step := range plan.Steps {
		stepStage := filepath.Join(stageBase, step.Key)
		if err := os.MkdirAll(stepStage, 0o755); err != nil {
			return false, err
		}
		if err := extractSafeTarGz(step.ArchivePath, stepStage); err != nil {
			return false, fmt.Errorf("解压增量包 %s 失败: %w", step.Key, err)
		}

		switch step.Kind {
		case "dir-tar-gz":
			targetRel := cleanSafeRelPath(step.Target)
			if targetRel == "" {
				return false, fmt.Errorf("增量目录目标路径非法: %q", step.Target)
			}
			targetAbs := filepath.Join(installDir, filepath.FromSlash(targetRel))
			if err := os.MkdirAll(filepath.Dir(targetAbs), 0o755); err != nil {
				return false, err
			}
			// Stage inside target parent for atomic rename on same volume.
			localStage, err := os.MkdirTemp(filepath.Dir(targetAbs), ".swap-*")
			if err != nil {
				return false, err
			}
			_ = os.RemoveAll(localStage)
			if err := copyDirRecursive(stepStage, localStage); err != nil {
				_ = os.RemoveAll(localStage)
				return false, fmt.Errorf("暂存目录 %s 失败: %w", step.Key, err)
			}
			if err := swapDirectoryAtomic(localStage, targetAbs); err != nil {
				_ = os.RemoveAll(localStage)
				return false, fmt.Errorf("替换目录 %s 失败: %w", step.Key, err)
			}

		case "files-tar-gz":
			for relPath, wantHash := range step.Files {
				cleanRel := cleanSafeRelPath(relPath)
				if cleanRel == "" {
					return false, fmt.Errorf("增量文件路径非法: %q", relPath)
				}
				srcFile := filepath.Join(stepStage, filepath.FromSlash(cleanRel))
				actual, hErr := ComputeFileSHA256(srcFile)
				if hErr != nil || !strings.EqualFold(actual, wantHash) {
					return false, fmt.Errorf("增量文件 %s SHA-256 校验不匹配", cleanRel)
				}
				dstFile := filepath.Join(installDir, filepath.FromSlash(cleanRel))
				if step.StageDaemon {
					// Never touch running astrorder-sessiond.exe: stage as .new when existing daemon is present.
					if _, statErr := os.Stat(dstFile); statErr == nil {
						dstFile = dstFile + ".new"
						daemonStaged = true
					}
				}
				data, rErr := os.ReadFile(srcFile)
				if rErr != nil {
					return false, rErr
				}
				if err := writeFileAtomic(dstFile, data, 0o755); err != nil {
					return false, fmt.Errorf("写入增量文件 %s 失败: %w", cleanRel, err)
				}
			}

		default:
			return false, fmt.Errorf("不支持的增量包类型 %q", step.Kind)
		}
	}

	if len(plan.NextComponentState) > 0 {
		state := ReadComponentState(installDir)
		state.Version = plan.Version
		if state.Components == nil {
			state.Components = map[string]string{}
		}
		for k, v := range plan.NextComponentState {
			state.Components[k] = v
		}
		if err := WriteComponentState(installDir, state); err != nil {
			return daemonStaged, fmt.Errorf("更新组件状态文件失败: %w", err)
		}
	}
	return daemonStaged, nil
}

func copyDirRecursive(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if info, iErr := d.Info(); iErr == nil && info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, mode)
	})
}
