package updater

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneStaleArtifactsPreservesPendingStagedAndPrunesOldCaches(t *testing.T) {
	stateDir := t.TempDir()
	updatesDir := filepath.Join(stateDir, "updates")

	// Seed old applied version dirs and one newer pending staged dir.
	for _, ver := range []string{"0.1.1", "0.1.14", "0.1.16", "0.1.17"} {
		dir := filepath.Join(updatesDir, ver)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Astrorder-Setup-"+ver+".exe"), []byte("installer-"+ver), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pendingPkg := filepath.Join(updatesDir, "0.1.17", "Astrorder-Setup-0.1.17.exe")
	metaBytes, err := json.Marshal(StagedMetadata{
		Version:  "0.1.17",
		Filename: "Astrorder-Setup-0.1.17.exe",
		FilePath: pendingPkg,
		Platform: "windows",
		Arch:     "amd64",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(updatesDir, "staged.json"), metaBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Seed runner dir with one stale runner (>2m old) and one fresh runner (<2m old).
	runnerDir := filepath.Join(updatesDir, "runner")
	if err := os.MkdirAll(runnerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	oldRunner := filepath.Join(runnerDir, "astrorderctl-updater-old.exe")
	newRunner := filepath.Join(runnerDir, "astrorderctl-updater-new.exe")
	if err := os.WriteFile(oldRunner, []byte("old-runner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newRunner, []byte("new-runner"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldTime := now.Add(-10 * time.Minute)
	if err := os.Chtimes(oldRunner, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Seed 8 daemon-update-*.log files (newest 5 should remain).
	for i := 0; i < 8; i++ {
		logPath := filepath.Join(stateDir, fmt.Sprintf("daemon-update-%d.log", i))
		if err := os.WriteFile(logPath, []byte("log"), 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(time.Duration(i-10) * time.Minute)
		if err := os.Chtimes(logPath, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	// Seed 24 kernel-operations + active.json pointing to op-0 (even though oldest!).
	opsDir := filepath.Join(stateDir, "kernel-operations")
	if err := os.MkdirAll(opsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(opsDir, "active.json"), []byte(`{"id":"op00"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 24; i++ {
		id := fmt.Sprintf("op%02d", i)
		jp := filepath.Join(opsDir, id+".json")
		cp := filepath.Join(opsDir, id+".claim")
		if err := os.WriteFile(jp, []byte(`{"id":"`+id+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cp, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		ts := now.Add(time.Duration(i-30) * time.Minute)
		_ = os.Chtimes(jp, ts, ts)
		_ = os.Chtimes(cp, ts, ts)
	}

	svc := NewService(Options{
		StateDir:       stateDir,
		CurrentVersion: "0.1.16",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	report := svc.pruneStaleArtifactsAt(now, 2*time.Minute)

	if report.RemovedUpdateDirs != 3 {
		t.Fatalf("RemovedUpdateDirs = %d, want 3", report.RemovedUpdateDirs)
	}
	if report.RemovedRunners != 1 {
		t.Fatalf("RemovedRunners = %d, want 1", report.RemovedRunners)
	}
	if report.RemovedDaemonLogs != 3 {
		t.Fatalf("RemovedDaemonLogs = %d, want 3", report.RemovedDaemonLogs)
	}
	if report.RemovedKernelOps != 3 {
		t.Fatalf("RemovedKernelOps = %d, want 3 (23 non-active - 20 kept)", report.RemovedKernelOps)
	}

	// Verify pending 0.1.17, fresh runner, active op00, and newest logs were preserved.
	if _, err := os.Stat(pendingPkg); err != nil {
		t.Fatalf("pending staged installer was unexpectedly removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(updatesDir, "0.1.16")); !os.IsNotExist(err) {
		t.Fatal("already-applied 0.1.16 directory should have been pruned")
	}
	if _, err := os.Stat(oldRunner); !os.IsNotExist(err) {
		t.Fatal("stale runner should have been pruned")
	}
	if _, err := os.Stat(newRunner); err != nil {
		t.Fatalf("fresh runner within grace window should be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(opsDir, "op00.json")); err != nil {
		t.Fatalf("active kernel operation op00 must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(opsDir, "op01.json")); !os.IsNotExist(err) {
		t.Fatal("oldest inactive kernel operation op01 should have been pruned")
	}
}

func TestPruneStaleArtifactsSkipsUpdatesDuringActiveDownload(t *testing.T) {
	stateDir := t.TempDir()
	dir := filepath.Join(stateDir, "updates", "0.1.17")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	svc := NewService(Options{
		StateDir:       stateDir,
		CurrentVersion: "0.1.16",
		TargetOS:       "windows",
		TargetArch:     "amd64",
	})
	svc.mu.Lock()
	svc.download.State = "downloading"
	svc.mu.Unlock()

	report := svc.PruneStaleArtifacts()
	if report.RemovedUpdateDirs != 0 {
		t.Fatalf("expected 0 removed dirs during active download, got %d", report.RemovedUpdateDirs)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("active download dir was removed: %v", err)
	}
}
