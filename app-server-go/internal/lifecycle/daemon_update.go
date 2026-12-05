package lifecycle

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// DaemonBinaryName returns the platform-native session daemon binary filename.
func DaemonBinaryName() string {
	if runtime.GOOS == "windows" {
		return "astrorder-sessiond.exe"
	}
	return "astrorder-sessiond"
}

// RuntimeDaemonExecutablePath returns the user-writable runtime daemon path
// used on macOS so sealed .app bundles are never mutated during daemon updates.
func RuntimeDaemonExecutablePath(stateDir string) string {
	return filepath.Join(filepath.Clean(stateDir), "runtime", "bin", DaemonBinaryName())
}

// StageBundledDaemon bootstraps or stages a bundled daemon executable into a
// user-writable runtime location without interrupting an already-running daemon.
// Fresh installs copy directly to runtimeExe; existing installs stage .new only
// when the bundled SHA-256 differs from runtimeExe.
func StageBundledDaemon(bundledExe, runtimeExe string) (bool, error) {
	bundledInfo, err := os.Stat(bundledExe)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect bundled daemon executable: %w", err)
	}
	if !bundledInfo.Mode().IsRegular() || bundledInfo.Size() == 0 {
		return false, errors.New("bundled daemon executable must be a nonempty regular file")
	}
	if err := privateDir(filepath.Dir(runtimeExe)); err != nil {
		return false, fmt.Errorf("create runtime daemon directory: %w", err)
	}
	bundledHash, err := fileSHA256(bundledExe)
	if err != nil {
		return false, fmt.Errorf("hash bundled daemon executable: %w", err)
	}
	candidatePath := runtimeExe + ".new"
	if _, statErr := os.Stat(runtimeExe); errors.Is(statErr, os.ErrNotExist) {
		if err := copyExecutableAtomic(bundledExe, runtimeExe); err != nil {
			return false, fmt.Errorf("install runtime daemon executable: %w", err)
		}
		_ = os.Remove(candidatePath)
		return false, nil
	} else if statErr != nil {
		return false, fmt.Errorf("inspect runtime daemon executable: %w", statErr)
	}

	runtimeHash, err := fileSHA256(runtimeExe)
	if err != nil {
		return false, fmt.Errorf("hash runtime daemon executable: %w", err)
	}
	if runtimeHash == bundledHash {
		if existingCandidateHash, err := fileSHA256(candidatePath); err == nil && existingCandidateHash == runtimeHash {
			_ = os.Remove(candidatePath)
		}
		return false, nil
	}
	if existingCandidateHash, err := fileSHA256(candidatePath); err == nil && existingCandidateHash == bundledHash {
		return true, nil
	}
	if err := copyExecutableAtomic(bundledExe, candidatePath); err != nil {
		return false, fmt.Errorf("stage runtime daemon update: %w", err)
	}
	return true, nil
}

func fileSHA256(path string) (string, error) {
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

func copyExecutableAtomic(sourcePath, destPath string) error {
	src, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".astrorder-daemon-stage-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_, copyErr := io.Copy(tmp, src)
	chmodErr := tmp.Chmod(0o755)
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, chmodErr, syncErr, closeErr); err != nil {
		return err
	}
	return replaceFile(tmpName, destPath)
}

// DaemonUpdateResult is shared by the read-only check and the update command.
type DaemonUpdateResult struct {
	DaemonStatusResult
	UpdateAvailable bool   `json:"update_available"`
	Updated         bool   `json:"updated"`
	CandidatePath   string `json:"candidate_path"`
	BackupPath      string `json:"backup_path,omitempty"`
	Message         string `json:"message"`
}

func isAcceptedDaemonBaseName(base string) bool {
	if runtime.GOOS == "windows" {
		return base == "astrorder-sessiond.exe"
	}
	return base == "astrorder-sessiond" || base == "astrorder-sessiond.exe"
}

// CheckDaemonUpdate only inspects the candidate beside the installed executable.
// A missing update never requires credentials or contacts the running daemon.
func CheckDaemonUpdate(executable string) (DaemonUpdateResult, error) {
	result := DaemonUpdateResult{
		DaemonStatusResult: DaemonStatusResult{State: "no_update"},
		CandidatePath:      executable + ".new",
		Message:            "没有可用的小内核更新",
	}
	if !filepath.IsAbs(executable) || !isAcceptedDaemonBaseName(filepath.Base(executable)) {
		return result, fmt.Errorf("daemon update requires the installed %s path", DaemonBinaryName())
	}
	info, err := os.Lstat(result.CandidatePath)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("inspect daemon update: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return result, errors.New("daemon update must be a nonempty regular file")
	}
	result.State = "update_available"
	result.UpdateAvailable = true
	result.Message = "发现小内核更新"
	return result, nil
}

// UpdateDaemonWithLifecycle owns the entire stop/replace/start transaction under
// the same lock used by normal starts and stops. Call it from the independent ctl.
func UpdateDaemonWithLifecycle(ctx context.Context, options DaemonOptions, confirmActive bool) (DaemonUpdateResult, error) {
	result, err := CheckDaemonUpdate(options.ExecutablePath)
	if err != nil || !result.UpdateAvailable {
		return result, err
	}
	if err := validateDaemonUpdateBinary(result.CandidatePath); err != nil {
		return result, err
	}
	validated, err := validateDaemonOptions(options)
	if err != nil {
		return result, err
	}
	unlock, err := acquireLifecycleLock(ctx, validated.StateDir)
	if err != nil {
		return result, err
	}
	defer unlock()

	// Copy a fixed snapshot before shutdown, so a concurrently staged .new
	// cannot alter the bytes that were checked for this operation.
	source, err := os.Open(result.CandidatePath)
	if err != nil {
		return result, err
	}
	defer source.Close()
	candidateInfo, err := source.Stat()
	if err != nil {
		return result, err
	}
	stagedPattern := ".astrorder-update-*"
	backupPattern := DaemonBinaryName() + ".backup-*"
	if runtime.GOOS == "windows" {
		stagedPattern = ".astrorder-update-*.exe"
	}
	staged, err := os.CreateTemp(filepath.Dir(options.ExecutablePath), stagedPattern)
	if err != nil {
		return result, fmt.Errorf("prepare daemon update: %w", err)
	}
	defer os.Remove(staged.Name())
	_, copyErr := io.Copy(staged, source)
	var chmodErr error
	if runtime.GOOS != "windows" {
		chmodErr = staged.Chmod(0o755)
	}
	syncErr := staged.Sync()
	closeErr := staged.Close()
	if err := errors.Join(copyErr, chmodErr, syncErr, closeErr); err != nil {
		return result, fmt.Errorf("stage daemon update: %w", err)
	}
	if err := validateDaemonUpdateBinary(staged.Name()); err != nil {
		return result, err
	}

	status, err := daemonStatus(ctx, validated)
	if err != nil {
		return result, err
	}
	if status.State != StateStopped && (!status.IdentityVerified || !status.PortOwned) {
		return result, errors.New("refusing daemon update without exact process and listener ownership")
	}

	// A unique backup is prepared before stopping; a disk/write failure leaves
	// the original daemon running and its executable untouched.
	original, err := os.Open(options.ExecutablePath)
	if err != nil {
		return result, err
	}
	backup, err := os.CreateTemp(filepath.Dir(options.ExecutablePath), backupPattern)
	if err != nil {
		original.Close()
		return result, err
	}
	_, copyErr = io.Copy(backup, original)
	original.Close()
	chmodErr = nil
	if runtime.GOOS != "windows" {
		chmodErr = backup.Chmod(0o755)
	}
	syncErr = backup.Sync()
	closeErr = backup.Close()
	if err := errors.Join(copyErr, chmodErr, syncErr, closeErr); err != nil {
		os.Remove(backup.Name())
		return result, fmt.Errorf("back up daemon executable: %w", err)
	}
	result.BackupPath = backup.Name()
	if _, err := stopDaemonLocked(ctx, validated, confirmActive); err != nil {
		os.Remove(backup.Name())
		result.BackupPath = ""
		return result, fmt.Errorf("stop daemon before update: %w", err)
	}
	if err := replaceDaemonExecutable(ctx, staged.Name(), options.ExecutablePath); err != nil {
		recoveryCtx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		_, recoveryErr := startDaemonLocked(recoveryCtx, validated)
		return result, errors.Join(fmt.Errorf("replace daemon executable: %w", err), recoveryErr)
	}
	status, startErr := startDaemonLocked(ctx, validated)
	if startErr != nil {
		recoveryCtx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		if err := replaceDaemonExecutable(recoveryCtx, result.BackupPath, options.ExecutablePath); err != nil {
			return result, errors.Join(startErr, fmt.Errorf("restore daemon executable from %s: %w", result.BackupPath, err))
		}
		status, recoveryErr := startDaemonLocked(recoveryCtx, validated)
		result.DaemonStatusResult = status
		return result, errors.Join(fmt.Errorf("updated daemon failed to start; previous executable restored: %w", startErr), recoveryErr)
	}
	result.DaemonStatusResult = status
	result.Updated = true
	result.Message = "小内核更新完成"
	// Keep a newly staged candidate if it replaced the file while we worked.
	source.Close()
	if current, statErr := os.Stat(result.CandidatePath); statErr == nil && os.SameFile(candidateInfo, current) && current.Size() == candidateInfo.Size() && current.ModTime() == candidateInfo.ModTime() {
		if err := os.Remove(result.CandidatePath); err != nil {
			result.Message += "；待更新文件清理失败：" + err.Error()
		} else {
			result.UpdateAvailable = false
		}
	}
	pruneOldDaemonBackups(filepath.Dir(options.ExecutablePath), filepath.Base(options.ExecutablePath)+".backup-", result.BackupPath, 2)
	return result, nil
}

func pruneOldDaemonBackups(dir, prefix, keepPath string, maxKeep int) {
	if dir == "" || prefix == "" || maxKeep <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type backupItem struct {
		path    string
		modTime time.Time
		isKeep  bool
	}
	keepClean := ""
	if keepPath != "" {
		keepClean = filepath.Clean(keepPath)
	}
	var items []backupItem
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		full := filepath.Clean(filepath.Join(dir, entry.Name()))
		isKeep := keepClean != "" && (full == keepClean || (runtime.GOOS == "windows" && strings.EqualFold(full, keepClean)))
		items = append(items, backupItem{path: full, modTime: info.ModTime(), isKeep: isKeep})
	}
	if len(items) <= maxKeep {
		return
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].isKeep != items[j].isKeep {
			return items[i].isKeep
		}
		return items[i].modTime.After(items[j].modTime)
	})
	for _, item := range items[maxKeep:] {
		_ = os.Remove(item.path)
	}
}

func replaceDaemonExecutable(ctx context.Context, source, destination string) error {
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := replaceFile(source, destination)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func validateDaemonUpdateBinary(path string) error {
	switch runtime.GOOS {
	case "windows":
		binary, err := pe.Open(path)
		if err != nil {
			return fmt.Errorf("invalid daemon update executable: %w", err)
		}
		defer binary.Close()
		machine := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64, "386": pe.IMAGE_FILE_MACHINE_I386}[runtime.GOARCH]
		if binary.Machine != machine || binary.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || binary.Characteristics&pe.IMAGE_FILE_DLL != 0 || binary.OptionalHeader == nil {
			return errors.New("daemon update is not a compatible Windows executable")
		}
		return nil
	case "darwin":
		wantCPU, ok := map[string]macho.Cpu{
			"arm64": macho.CpuArm64,
			"amd64": macho.CpuAmd64,
		}[runtime.GOARCH]
		if !ok {
			return fmt.Errorf("unsupported macOS architecture %s", runtime.GOARCH)
		}
		if fat, fatErr := macho.OpenFat(path); fatErr == nil {
			defer fat.Close()
			for _, arch := range fat.Arches {
				if arch.Cpu == wantCPU && arch.Type == macho.TypeExec {
					return nil
				}
			}
			return errors.New("daemon update universal binary does not contain a compatible macOS slice")
		}
		binary, err := macho.Open(path)
		if err != nil {
			return fmt.Errorf("invalid macOS daemon update executable: %w", err)
		}
		defer binary.Close()
		if binary.Cpu != wantCPU || binary.Type != macho.TypeExec {
			return errors.New("daemon update is not a compatible macOS executable")
		}
		return nil
	default:
		binary, err := elf.Open(path)
		if err != nil {
			return fmt.Errorf("invalid daemon update executable: %w", err)
		}
		defer binary.Close()
		wantMachine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[runtime.GOARCH]
		if binary.Machine != wantMachine || (binary.Type != elf.ET_EXEC && binary.Type != elf.ET_DYN) {
			return errors.New("daemon update is not a compatible ELF executable")
		}
		return nil
	}
}
