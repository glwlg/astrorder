package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const (
	defaultRunnerPruneGrace = 2 * time.Minute
	defaultMaxDaemonLogs    = 5
	defaultMaxKernelOps     = 20
)

// CleanupReport summarizes stale update artifacts pruned on startup.
type CleanupReport struct {
	RemovedUpdateDirs int
	RemovedRunners    int
	RemovedDaemonLogs int
	RemovedKernelOps  int
}

// PruneStaleArtifacts removes obsolete downloaded update installers, old
// detached updater runner copies, excessive daemon-update-*.log files, and old
// finished kernel-operation records under StateDir while preserving any active
// or staged pending update.
func (s *Service) PruneStaleArtifacts() CleanupReport {
	return s.pruneStaleArtifactsAt(time.Now(), defaultRunnerPruneGrace)
}

func (s *Service) pruneStaleArtifactsAt(now time.Time, runnerGrace time.Duration) CleanupReport {
	var report CleanupReport
	if s == nil || strings.TrimSpace(s.stateDir) == "" {
		return report
	}

	s.mu.Lock()
	activeTransfer := s.download.State == "downloading" || s.download.State == "verifying" || s.download.State == "applying"
	stagedFilePath := ""
	if s.download.State == "ready" {
		stagedFilePath = strings.TrimSpace(s.download.FilePath)
	}
	s.mu.Unlock()

	if !activeTransfer {
		report.RemovedUpdateDirs, report.RemovedRunners = s.pruneUpdatesDir(now, runnerGrace, stagedFilePath)
	}
	report.RemovedDaemonLogs = pruneDaemonUpdateLogs(s.stateDir, defaultMaxDaemonLogs)
	report.RemovedKernelOps = pruneKernelOperations(filepath.Join(s.stateDir, "kernel-operations"), defaultMaxKernelOps)
	return report
}

func (s *Service) pruneUpdatesDir(now time.Time, runnerGrace time.Duration, stagedFilePath string) (removedDirs int, removedRunners int) {
	updatesRoot := s.updatesDir()
	entries, err := os.ReadDir(updatesRoot)
	if err != nil {
		return 0, 0
	}

	keepChild := childDirUnder(updatesRoot, stagedFilePath)
	if keepChild == "" {
		if raw, err := os.ReadFile(s.stagedMetaPath()); err == nil {
			var meta StagedMetadata
			if json.Unmarshal(raw, &meta) == nil && meta.FilePath != "" && meta.Version != "" {
				if newer, err := IsNewerVersion(meta.Version, s.currentVersion); err == nil && newer {
					keepChild = childDirUnder(updatesRoot, meta.FilePath)
				}
			}
		}
	}

	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(name, "staged.json") {
			continue
		}
		fullPath := filepath.Join(updatesRoot, name)
		if strings.EqualFold(name, "runner") && entry.IsDir() {
			removedRunners += pruneRunnerDir(fullPath, now, runnerGrace)
			continue
		}
		if keepChild != "" && samePathSegment(name, keepChild) {
			continue
		}
		if err := os.RemoveAll(fullPath); err == nil {
			removedDirs++
		}
	}
	return removedDirs, removedRunners
}

func pruneRunnerDir(runnerDir string, now time.Time, grace time.Duration) int {
	entries, err := os.ReadDir(runnerDir)
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if grace > 0 && now.Sub(info.ModTime()) < grace {
			continue
		}
		if err := os.Remove(filepath.Join(runnerDir, entry.Name())); err == nil {
			removed++
		}
	}
	return removed
}

func pruneDaemonUpdateLogs(stateDir string, maxKeep int) int {
	if stateDir == "" || maxKeep <= 0 {
		return 0
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		return 0
	}
	type logFile struct {
		path    string
		modTime time.Time
	}
	var items []logFile
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "daemon-update-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		items = append(items, logFile{
			path:    filepath.Join(stateDir, name),
			modTime: info.ModTime(),
		})
	}
	if len(items) <= maxKeep {
		return 0
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].modTime.After(items[j].modTime)
	})
	removed := 0
	for _, item := range items[maxKeep:] {
		if err := os.Remove(item.path); err == nil {
			removed++
		}
	}
	return removed
}

func pruneKernelOperations(opsDir string, maxKeep int) int {
	if opsDir == "" || maxKeep <= 0 {
		return 0
	}
	entries, err := os.ReadDir(opsDir)
	if err != nil {
		return 0
	}
	activeID := ""
	if raw, err := os.ReadFile(filepath.Join(opsDir, "active.json")); err == nil {
		var active struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &active) == nil {
			activeID = strings.TrimSpace(active.ID)
		}
	}

	type opEntry struct {
		id      string
		modTime time.Time
	}
	var ops []opEntry
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.EqualFold(name, "active.json") || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if id == "" || (activeID != "" && id == activeID) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		ops = append(ops, opEntry{id: id, modTime: info.ModTime()})
	}
	if len(ops) <= maxKeep {
		return 0
	}
	sort.Slice(ops, func(i, j int) bool {
		return ops[i].modTime.After(ops[j].modTime)
	})
	removed := 0
	for _, item := range ops[maxKeep:] {
		_ = os.Remove(filepath.Join(opsDir, item.id+".claim"))
		if err := os.Remove(filepath.Join(opsDir, item.id+".json")); err == nil {
			removed++
		}
	}
	return removed
}

func childDirUnder(parentDir, targetPath string) string {
	if parentDir == "" || targetPath == "" {
		return ""
	}
	rel, err := filepath.Rel(filepath.Clean(parentDir), filepath.Clean(targetPath))
	if err != nil || rel == "" || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[0]
}

func samePathSegment(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
