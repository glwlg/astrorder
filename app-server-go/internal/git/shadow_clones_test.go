package git

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"astrorder.dev/app-server/internal/targetfs"
)

func TestGitWorktreesDiscoversVerifiedShadowClonesAndRejectsUnrelatedRepos(t *testing.T) {
	base := t.TempDir()
	mainRepo := filepath.Join(base, "OpsCore")
	if err := os.MkdirAll(mainRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainRepo, "README.md"), []byte("# OpsCore\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, mainRepo, "init", "-b", "master")
	runGitCommand(t, mainRepo, "add", "README.md")
	runGitCommand(t, mainRepo, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "init")
	runGitCommand(t, mainRepo, "remote", "add", "gitlab", "http://10.20.10.122:9080/ops/OpsCore.git")

	// 1. Isolated local clone (origin = mainRepo), matching how agents create `/tmp/opscore-jobscheduler`
	localClone := filepath.Join(base, "opscore-jobscheduler")
	runGitCommand(t, base, "clone", "-q", mainRepo, localClone)
	runGitCommand(t, localClone, "checkout", "-q", "-b", "feat/jobscheduler")

	// 2. Shared-remote clone (same gitlab URL, different local origin)
	sharedRemoteClone := filepath.Join(base, "opscore-remote-copy")
	if err := os.MkdirAll(sharedRemoteClone, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sharedRemoteClone, "README.md"), []byte("# Copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, sharedRemoteClone, "init", "-b", "feat/shared-url")
	runGitCommand(t, sharedRemoteClone, "add", "README.md")
	runGitCommand(t, sharedRemoteClone, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "init")
	runGitCommand(t, sharedRemoteClone, "remote", "add", "origin", "http://10.20.10.122:9080/ops/opscore")

	// 3. Completely unrelated Git repo (MUST BE REJECTED!)
	unrelatedRepo := filepath.Join(base, "other-secret-repo")
	if err := os.MkdirAll(unrelatedRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unrelatedRepo, "README.md"), []byte("# Other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, unrelatedRepo, "init", "-b", "main")
	runGitCommand(t, unrelatedRepo, "add", "README.md")
	runGitCommand(t, unrelatedRepo, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "init")
	runGitCommand(t, unrelatedRepo, "remote", "add", "origin", "https://example.com/other/repo.git")

	defer func() {
		targetfs.UnregisterShadowCheckout(targetfs.LocalConnectionID, mainRepo, localClone)
		targetfs.UnregisterShadowCheckout(targetfs.LocalConnectionID, mainRepo, sharedRemoteClone)
	}()

	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		DefaultWorkspace: mainRepo,
		AllowedRoots:     []string{base},
		AllowTempDirs:    true,
	})
	handler := NewHandler(Options{
		Authorizer: allowBrowser{},
		Resolver:   resolver,
		Publisher:  &eventRecorder{},
	})

	reqURL := "/api/v1/git/worktrees?workspace=" + queryEscape(mainRepo) +
		"&include_statuses=0" +
		"&candidate_path=" + queryEscape(localClone) +
		"&candidate_path=" + queryEscape(sharedRemoteClone) +
		"&candidate_path=" + queryEscape(unrelatedRepo)
	resp := gitCall(t, handler, http.MethodGet, reqURL, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("list worktrees status=%d body=%s", resp.Code, resp.Body.String())
	}
	var listed targetfs.WorktreeListWire
	if err := json.Unmarshal(resp.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}

	foundLocal := false
	foundShared := false
	for _, wt := range listed.Worktrees {
		if sameShadowPath(wt.Path, unrelatedRepo) {
			t.Fatalf("unrelated repo MUST NOT be included in worktrees: %+v", wt)
		}
		if sameShadowPath(wt.Path, localClone) {
			foundLocal = true
			if !wt.IsClone || wt.Branch != "feat/jobscheduler" {
				t.Fatalf("unexpected local clone entry: %+v", wt)
			}
		}
		if sameShadowPath(wt.Path, sharedRemoteClone) {
			foundShared = true
			if !wt.IsClone || wt.Branch != "feat/shared-url" {
				t.Fatalf("unexpected shared-remote clone entry: %+v", wt)
			}
		}
	}
	if !foundLocal {
		t.Fatalf("expected local clone %q to be detected, got worktrees: %+v", localClone, listed.Worktrees)
	}
	if !foundShared {
		t.Fatalf("expected shared-remote clone %q to be detected, got worktrees: %+v", sharedRemoteClone, listed.Worktrees)
	}

	// Verify shadow checkouts were registered for files/worktree_fallback.go
	registered := targetfs.ShadowCheckoutsForRepo(targetfs.LocalConnectionID, mainRepo)
	if len(registered) < 2 {
		t.Fatalf("expected registered shadow checkouts, got: %+v", registered)
	}
}
