package git

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/targetfs"
)

func initRepoWithOrigin(t *testing.T) (mainRepo string, bareOrigin string, branch string) {
	t.Helper()
	bareOrigin = filepath.Join(t.TempDir(), "origin.git")
	runGitCommand(t, filepath.Dir(bareOrigin), "init", "--bare", "-q", bareOrigin)

	mainRepo = initRepository(t)
	branch = strings.TrimSpace(runGitCommand(t, mainRepo, "branch", "--show-current"))
	if branch == "" {
		branch = "master"
	}
	runGitCommand(t, mainRepo, "remote", "add", "origin", bareOrigin)
	runGitCommand(t, mainRepo, "push", "-qu", "origin", branch)
	return mainRepo, bareOrigin, branch
}

func pushRemoteCommit(t *testing.T, bareOrigin, branch, relPath, content, message string) string {
	t.Helper()
	pusher := t.TempDir()
	runGitCommand(t, pusher, "clone", "-q", "--branch", branch, bareOrigin, pusher)
	fullPath := filepath.Join(pusher, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, pusher, "add", relPath)
	runGitCommand(t, pusher, "-c", "user.name=Remote Push", "-c", "user.email=remote@invalid", "commit", "-qm", message)
	runGitCommand(t, pusher, "push", "-q", "origin", branch)
	return strings.TrimSpace(runGitCommand(t, pusher, "rev-parse", "HEAD"))
}

func TestSanitizeManagedWorktreeName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "Feat/Job Scheduler!", want: "feat-job-scheduler"},
		{in: "wt/my-task", want: "my-task"},
		{in: "  ..bad..name.. ", want: "bad-name"},
		{in: "HEAD", want: "head-wt"},
		{in: "中文标题", want: ""},
		{in: strings.Repeat("a", 80), want: strings.Repeat("a", maxManagedNameLen)},
	}
	for _, tc := range cases {
		if got := sanitizeManagedWorktreeName(tc.in); got != tc.want {
			t.Errorf("sanitizeManagedWorktreeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParsePorcelainDirtyPathsAndOverlapDetection(t *testing.T) {
	// Includes modified, untracked, and renamed (both new & old paths captured)
	raw := []byte(" M a.txt\x00R  new/name.go\x00old/name.go\x00?? docs/draft.md\x00")
	dirty := parsePorcelainDirtyPaths(raw)
	want := []string{"a.txt", "docs/draft.md", "new/name.go", "old/name.go"}
	if strings.Join(dirty, ",") != strings.Join(want, ",") {
		t.Fatalf("dirty=%v want %v", dirty, want)
	}

	// Exact match and file-vs-directory prefix overlap (POSIX case-sensitive)
	overlaps := findOverlappingPaths(
		[]string{"docs/draft.md", "old/name.go", "safe.txt", "docs/Readme.md"},
		[]string{"docs", "old/name.go", "other.go", "docs/README.md"},
		false,
	)
	wantOverlaps := []string{"docs/Readme.md", "docs/draft.md", "old/name.go"}
	if strings.Join(overlaps, ",") != strings.Join(wantOverlaps, ",") {
		t.Fatalf("overlaps=%v want %v", overlaps, wantOverlaps)
	}

	// Case-sensitive vs case-insensitive (NTFS/Windows) overlap checks
	posixNoMatch := findOverlappingPaths([]string{"docs/Readme.md"}, []string{"docs/README.md"}, false)
	if len(posixNoMatch) != 0 {
		t.Fatalf("expected POSIX case-sensitive no match, got %v", posixNoMatch)
	}
	winMatch := findOverlappingPaths(
		[]string{"docs/Readme.md", "Docs/Sub/a.go", "safe.txt"},
		[]string{"docs/README.md", "docs/sub"},
		true,
	)
	wantWin := []string{"Docs/Sub/a.go", "docs/Readme.md"}
	if strings.Join(winMatch, ",") != strings.Join(wantWin, ",") {
		t.Fatalf("windows overlaps=%v want %v", winMatch, wantWin)
	}
}

func TestInspectMainSyncStateCaseInsensitiveOnWindowsRoot(t *testing.T) {
	h := &Handler{}
	h.repoGitRunner = func(_ context.Context, _ targetfs.Resolved, _ string, args ...string) (targetfs.GitResult, error) {
		key := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(key, "status --porcelain"):
			return targetfs.GitResult{Stdout: []byte(" M docs/Readme.md\x00")}, nil
		case strings.HasPrefix(key, "symbolic-ref "):
			return targetfs.GitResult{Stdout: []byte("master\n")}, nil
		case key == "rev-parse --verify HEAD":
			return targetfs.GitResult{Stdout: []byte("1111111111111111\n")}, nil
		case key == "remote get-url origin":
			return targetfs.GitResult{Stdout: []byte("https://example.invalid/repo.git\n")}, nil
		case key == "rev-parse --verify origin/master^{commit}":
			return targetfs.GitResult{Stdout: []byte("2222222222222222\n")}, nil
		case strings.HasPrefix(key, "rev-list --left-right --count "):
			return targetfs.GitResult{Stdout: []byte("1\t0\n")}, nil
		case strings.HasPrefix(key, "diff --name-only -z --no-renames "):
			return targetfs.GitResult{Stdout: []byte("docs/README.md\x00")}, nil
		default:
			return targetfs.GitResult{}, nil
		}
	}

	winState, err := h.inspectMainSyncState(context.Background(), targetfs.Resolved{Kind: "local"}, `C:\repo`, "", "origin", false, false)
	if err != nil {
		t.Fatalf("inspect windows sync state: %v", err)
	}
	if winState.canFastForward || len(winState.conflictFiles) != 1 || winState.conflictFiles[0] != "docs/Readme.md" {
		t.Fatalf("expected case-insensitive conflict on Windows root, got %+v", winState)
	}

	posixState, err := h.inspectMainSyncState(context.Background(), targetfs.Resolved{Kind: "local"}, "/repo", "", "origin", false, false)
	if err != nil {
		t.Fatalf("inspect posix sync state: %v", err)
	}
	if !posixState.canFastForward || len(posixState.conflictFiles) != 0 {
		t.Fatalf("expected case-sensitive non-conflict on POSIX root, got %+v", posixState)
	}
}

func TestManagedWorktreeDeleteBlocksSymlinkEscapeAndWindowsTraversal(t *testing.T) {
	// 1. Backslash `..` traversal checks (must work identically on Linux and Windows hosts)
	traversalCases := []struct {
		target string
		base   string
		want   bool
	}{
		{target: `C:\repo\.worktrees\..\outside`, base: `C:\repo\.worktrees`, want: false},
		{target: `C:\repo\.worktrees\sub\..\..\outside`, base: `C:\repo\.worktrees`, want: false},
		{target: `C:\repo\.worktrees`, base: `C:\repo\.worktrees`, want: false},
		{target: `C:\repo\.worktrees\valid-wt`, base: `C:\repo\.worktrees`, want: true},
		{target: `\\server\share\repo\.worktrees\..\outside`, base: `\\server\share\repo\.worktrees`, want: false},
		{target: `\\server\share\repo\.worktrees\valid-wt`, base: `\\server\share\repo\.worktrees`, want: true},
		{target: `/repo/.worktrees/../outside`, base: `/repo/.worktrees`, want: false},
		{target: `/repo/.worktrees/valid-wt`, base: `/repo/.worktrees`, want: true},
	}
	for _, tc := range traversalCases {
		if got := isWithinManagedWorktreesDir(tc.target, tc.base); got != tc.want {
			t.Errorf("isWithinManagedWorktreesDir(%q, %q) = %v, want %v", tc.target, tc.base, got, tc.want)
		}
	}

	// 2. Symlink inside .worktrees/ pointing to an unmanaged sibling worktree must NOT delete the sibling!
	mainRepo := initRepository(t)
	handler := testGitHandler(mainRepo, nil)

	// Create an unmanaged sibling worktree via standard worktrees endpoint
	siblingResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"branch":"feat/unmanaged-sibling","layout":"sibling"}`,
	))
	if siblingResp.Code != http.StatusOK {
		t.Fatalf("create sibling worktree: %d %s", siblingResp.Code, siblingResp.Body.String())
	}
	var sibling targetfs.WorktreeAddWire
	if err := json.Unmarshal(siblingResp.Body.Bytes(), &sibling); err != nil {
		t.Fatal(err)
	}

	// Plant a symlink inside <repo>/.worktrees/ pointing at the unmanaged sibling worktree
	insideDir := filepath.Join(mainRepo, ".worktrees")
	if err := os.MkdirAll(insideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkPath := filepath.Join(insideDir, "escape-link")
	if err := os.Symlink(sibling.Path, symlinkPath); err != nil {
		t.Skipf("symlink unsupported in environment: %v", err)
	}

	// Attempt to delete via target_path AND via name — both must be rejected and preserve the sibling worktree!
	for _, body := range []string{
		`{"workspace":` + quote(mainRepo) + `,"target_path":` + quote(symlinkPath) + `,"force":true}`,
		`{"workspace":` + quote(mainRepo) + `,"name":"escape-link","force":true}`,
	} {
		delResp := gitCall(t, handler, http.MethodDelete, "/api/v1/git/worktrees/managed", strings.NewReader(body))
		if delResp.Code != http.StatusForbidden {
			t.Fatalf("expected 403 rejecting symlink escape for %s, got %d %s", body, delResp.Code, delResp.Body.String())
		}
	}
	if _, err := os.Stat(sibling.Path); err != nil {
		t.Fatalf("unmanaged sibling worktree was deleted via symlink escape! stat err=%v", err)
	}
}

func TestManagedWorktreeCreateIdempotentAndDelete(t *testing.T) {
	mainRepo, _, defaultBranch := initRepoWithOrigin(t)
	pub := &eventRecorder{}
	handler := testGitHandler(mainRepo, pub)

	// 1. Create managed worktree under <repo>/.worktrees/<sanitized-name>, branch wt/<name>
	createBody := `{"workspace":` + quote(mainRepo) + `,"name":"Fix / Lock Bug #12"}`
	resp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/managed", strings.NewReader(createBody))
	if resp.Code != http.StatusOK {
		t.Fatalf("create managed status=%d body=%s", resp.Code, resp.Body.String())
	}
	var created managedWorktreeResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if !created.Created {
		t.Fatalf("expected created=true, got %+v", created)
	}
	if created.Branch != "wt/fix-lock-bug-12" {
		t.Fatalf("branch=%q want wt/fix-lock-bug-12", created.Branch)
	}
	if created.BaseBranch != defaultBranch {
		t.Fatalf("base_branch=%q want %q", created.BaseBranch, defaultBranch)
	}
	expectedPath := filepath.Join(mainRepo, ".worktrees", "fix-lock-bug-12")
	if !sameShadowPath(created.Path, expectedPath) {
		t.Fatalf("path=%q want %q", created.Path, expectedPath)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Fatalf("expected managed worktree directory to exist: %v", err)
	}

	// 2. Repeat creation is idempotent and returns created=false
	repeat := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/managed", strings.NewReader(createBody))
	if repeat.Code != http.StatusOK {
		t.Fatalf("repeat managed status=%d body=%s", repeat.Code, repeat.Body.String())
	}
	var reused managedWorktreeResponse
	if err := json.Unmarshal(repeat.Body.Bytes(), &reused); err != nil {
		t.Fatalf("decode repeat: %v", err)
	}
	if reused.Created || !sameShadowPath(reused.Path, created.Path) || reused.Branch != created.Branch {
		t.Fatalf("expected idempotent reuse, got %+v", reused)
	}

	// 3. Reject deleting main workspace via managed endpoint
	badDelBody := `{"workspace":` + quote(mainRepo) + `,"target_path":` + quote(mainRepo) + `}`
	badDel := gitCall(t, handler, http.MethodDelete, "/api/v1/git/worktrees/managed", strings.NewReader(badDelBody))
	if badDel.Code != http.StatusForbidden {
		t.Fatalf("expected 403 deleting main workspace, got %d %s", badDel.Code, badDel.Body.String())
	}

	// 4. Dirty managed worktree refuses delete unless force=true
	if err := os.WriteFile(filepath.Join(created.Path, "uncommitted.txt"), []byte("wip\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirtyDelBody := `{"workspace":` + quote(mainRepo) + `,"name":"Fix / Lock Bug #12","delete_branch":true}`
	dirtyDel := gitCall(t, handler, http.MethodDelete, "/api/v1/git/worktrees/managed", strings.NewReader(dirtyDelBody))
	if dirtyDel.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting dirty managed worktree, got %d %s", dirtyDel.Code, dirtyDel.Body.String())
	}

	// 5. Force delete cleans up directory and branch
	forceDelURL := "/api/v1/git/worktrees/managed?workspace=" + queryEscape(mainRepo) + "&name=fix-lock-bug-12&force=true&delete_branch=true"
	forceDel := gitCall(t, handler, http.MethodDelete, forceDelURL, nil)
	if forceDel.Code != http.StatusOK {
		t.Fatalf("force delete status=%d body=%s", forceDel.Code, forceDel.Body.String())
	}
	var removed targetfs.WorktreeRemoveWire
	if err := json.Unmarshal(forceDel.Body.Bytes(), &removed); err != nil {
		t.Fatalf("decode delete: %v", err)
	}
	if !removed.Removed || !removed.BranchDeleted {
		t.Fatalf("expected removed & branch deleted, got %+v", removed)
	}
	if _, err := os.Stat(created.Path); !os.IsNotExist(err) {
		t.Fatalf("expected worktree dir to be removed, stat err=%v", err)
	}
}

type stubSessionStore struct {
	sessions map[string]map[string]any
}

func (s stubSessionStore) FindSessionByID(_ context.Context, id string) (map[string]any, error) {
	return s.sessions[id], nil
}

func (s stubSessionStore) GetSSHConnection(context.Context, string) (map[string]any, error) {
	return nil, nil
}

func TestManagedWorktreeDerivesNameFromSessionAndReattachesUnoccupiedBranch(t *testing.T) {
	mainRepo := initRepository(t)
	store := stubSessionStore{
		sessions: map[string]map[string]any{
			"sess-42": {"id": "sess-42", "workspace": mainRepo, "connection_id": "local"},
		},
	}
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{
		Store:            store,
		DefaultWorkspace: mainRepo,
		AllowedRoots:     []string{mainRepo},
	})
	handler := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver})

	// 1. Omit name & workspace -> resolves workspace from session and derives wt/session-sess-42
	resp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/managed", strings.NewReader(`{"session_id":"sess-42"}`))
	if resp.Code != http.StatusOK {
		t.Fatalf("session-derived managed create: %d %s", resp.Code, resp.Body.String())
	}
	var created managedWorktreeResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.Created || created.Branch != "wt/session-sess-42" || !sameShadowPath(created.Path, filepath.Join(mainRepo, ".worktrees", "session-sess-42")) {
		t.Fatalf("unexpected session-derived worktree: %+v", created)
	}

	// 2. Remove worktree WITHOUT deleting branch, then recreate -> cleanly reattaches existing branch!
	delResp := gitCall(t, handler, http.MethodDelete, "/api/v1/git/worktrees/managed", strings.NewReader(
		`{"session_id":"sess-42","target_path":`+quote(created.Path)+`,"delete_branch":false}`,
	))
	if delResp.Code != http.StatusOK {
		t.Fatalf("delete keep branch: %d %s", delResp.Code, delResp.Body.String())
	}
	recreate := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/managed", strings.NewReader(`{"session_id":"sess-42"}`))
	if recreate.Code != http.StatusOK {
		t.Fatalf("reattach existing branch: %d %s", recreate.Code, recreate.Body.String())
	}
	var reattached managedWorktreeResponse
	if err := json.Unmarshal(recreate.Body.Bytes(), &reattached); err != nil {
		t.Fatal(err)
	}
	if !reattached.Created || reattached.Branch != "wt/session-sess-42" {
		t.Fatalf("unexpected reattach response: %+v", reattached)
	}
}

func TestSyncStatusAndCleanFastForwardFromWorktree(t *testing.T) {
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	handler := testGitHandler(mainRepo, &eventRecorder{})

	beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))

	// Create a managed worktree first, then push 2 commits to origin/<branch>
	wtResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/managed", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"name":"sync-test"}`,
	))
	if wtResp.Code != http.StatusOK {
		t.Fatalf("create managed: %d %s", wtResp.Code, wtResp.Body.String())
	}
	var wt managedWorktreeResponse
	if err := json.Unmarshal(wtResp.Body.Bytes(), &wt); err != nil {
		t.Fatal(err)
	}

	pushRemoteCommit(t, bareOrigin, branch, "docs/one.md", "one\n", "remote commit 1")
	latestRemoteSHA := pushRemoteCommit(t, bareOrigin, branch, "docs/two.md", "two\n", "remote commit 2")

	// Check sync-status with fetch=1 while querying from the linked worktree path!
	statusResp := gitCall(t, handler, http.MethodGet, "/api/v1/git/worktrees/sync-status?workspace="+queryEscape(wt.Path)+"&fetch=1", nil)
	if statusResp.Code != http.StatusOK {
		t.Fatalf("sync-status=%d %s", statusResp.Code, statusResp.Body.String())
	}
	var st syncStatusResponse
	if err := json.Unmarshal(statusResp.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.BehindCount != 2 || st.AheadCount != 0 || st.DirtyCount != 0 || !st.CanFastForward {
		t.Fatalf("unexpected sync status: %+v", st)
	}
	if st.CurrentSHA != beforeSHA || st.RemoteSHA != latestRemoteSHA {
		t.Fatalf("SHAs mismatch: got current=%s remote=%s want %s / %s", st.CurrentSHA, st.RemoteSHA, beforeSHA, latestRemoteSHA)
	}

	// Dry-run preview must NOT advance HEAD
	dryResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(wt.Path)+`,"dry_run":true}`,
	))
	if dryResp.Code != http.StatusOK {
		t.Fatalf("dry-run=%d %s", dryResp.Code, dryResp.Body.String())
	}
	var dry syncMainResponse
	if err := json.Unmarshal(dryResp.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if dry.Status != "dry_run" || dry.Synced || !dry.CanFastForward || dry.CommitCount != 2 {
		t.Fatalf("unexpected dry run: %+v", dry)
	}
	if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != beforeSHA {
		t.Fatalf("dry_run mutated HEAD: got %s want %s", cur, beforeSHA)
	}

	// Actual sync-main advances main workspace cleanly
	syncResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(wt.Path)+`}`,
	))
	if syncResp.Code != http.StatusOK {
		t.Fatalf("sync-main=%d %s", syncResp.Code, syncResp.Body.String())
	}
	var synced syncMainResponse
	if err := json.Unmarshal(syncResp.Body.Bytes(), &synced); err != nil {
		t.Fatal(err)
	}
	if !synced.Synced || synced.Status != "synced" || synced.BeforeSHA != beforeSHA || synced.AfterSHA != latestRemoteSHA || synced.CommitCount != 2 {
		t.Fatalf("unexpected sync result: %+v", synced)
	}
	if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != latestRemoteSHA {
		t.Fatalf("main HEAD not updated: got %s want %s", cur, latestRemoteSHA)
	}
}

func TestSyncMainDirtyNonOverlappingPreserveAndRollback(t *testing.T) {
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	handler := testGitHandler(mainRepo, &eventRecorder{})
	beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))

	// Create local staged, unstaged, and untracked changes that do NOT overlap remote commit
	if err := os.WriteFile(filepath.Join(mainRepo, "base.txt"), []byte("base\nlocal-edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mainRepo, "staged.txt"), []byte("staged-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, mainRepo, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(mainRepo, "notes-untracked.txt"), []byte("keep-me\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	remoteSHA := pushRemoteCommit(t, bareOrigin, branch, "remote-only.txt", "from-origin\n", "non-overlapping remote commit")

	// 1. Without preserve_dirty -> blocked (409), nothing modified
	blockedResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":false}`,
	))
	if blockedResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 without preserve_dirty, got %d %s", blockedResp.Code, blockedResp.Body.String())
	}
	var blocked syncMainResponse
	if err := json.Unmarshal(blockedResp.Body.Bytes(), &blocked); err != nil {
		t.Fatal(err)
	}
	if blocked.Synced || blocked.Status != "blocked" || !blocked.RequiresStash || len(blocked.ConflictFiles) != 0 {
		t.Fatalf("unexpected blocked response: %+v", blocked)
	}

	// 2. Dry-run preview reports requires_stash=true and zero conflict_files
	dryResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"dry_run":true,"preserve_dirty":true}`,
	))
	if dryResp.Code != http.StatusOK {
		t.Fatalf("dry-run=%d %s", dryResp.Code, dryResp.Body.String())
	}
	var dry syncMainResponse
	if err := json.Unmarshal(dryResp.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if !dry.CanFastForward || !dry.RequiresStash || len(dry.ConflictFiles) != 0 || dry.DirtyCount != 3 {
		t.Fatalf("unexpected dirty dry-run: %+v", dry)
	}

	// 3. Execute with preserve_dirty=true -> stash -> ff-only -> pop, ALL local changes preserved!
	syncResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
	))
	if syncResp.Code != http.StatusOK {
		t.Fatalf("preserve_dirty sync=%d %s", syncResp.Code, syncResp.Body.String())
	}
	var synced syncMainResponse
	if err := json.Unmarshal(syncResp.Body.Bytes(), &synced); err != nil {
		t.Fatal(err)
	}
	if !synced.Synced || !synced.Stashed || !synced.StashRestored || synced.BeforeSHA != beforeSHA || synced.AfterSHA != remoteSHA {
		t.Fatalf("unexpected preserve_dirty result: %+v", synced)
	}
	// Verify all 3 local edits + the incoming remote file exist with exact content
	assertFileContent(t, filepath.Join(mainRepo, "base.txt"), "base\nlocal-edit\n")
	assertFileContent(t, filepath.Join(mainRepo, "staged.txt"), "staged-content\n")
	assertFileContent(t, filepath.Join(mainRepo, "notes-untracked.txt"), "keep-me\n")
	assertFileContent(t, filepath.Join(mainRepo, "remote-only.txt"), "from-origin\n")
}

func TestSyncMainDirtyConflictingNeverDiscardsChanges(t *testing.T) {
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	handler := testGitHandler(mainRepo, &eventRecorder{})
	beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))

	// Edit base.txt locally AND update base.txt on origin -> overlap!
	if err := os.WriteFile(filepath.Join(mainRepo, "base.txt"), []byte("local-precious-edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pushRemoteCommit(t, bareOrigin, branch, "base.txt", "remote-conflicting-edit\n", "update base.txt on origin")

	// Dry-run reports conflicted with exact conflict file
	dryResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"dry_run":true,"preserve_dirty":true}`,
	))
	if dryResp.Code != http.StatusOK {
		t.Fatalf("dry-run=%d %s", dryResp.Code, dryResp.Body.String())
	}
	var dry syncMainResponse
	if err := json.Unmarshal(dryResp.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if dry.Status != "conflicted" || dry.CanFastForward || len(dry.ConflictFiles) != 1 || dry.ConflictFiles[0] != "base.txt" {
		t.Fatalf("expected conflict on base.txt, got %+v", dry)
	}

	// Execute even with preserve_dirty=true MUST refuse (409) and keep local file intact
	execResp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
	))
	if execResp.Code != http.StatusConflict {
		t.Fatalf("expected 409 on conflict, got %d %s", execResp.Code, execResp.Body.String())
	}
	var conflicted syncMainResponse
	if err := json.Unmarshal(execResp.Body.Bytes(), &conflicted); err != nil {
		t.Fatal(err)
	}
	if conflicted.Synced || conflicted.Status != "conflicted" || len(conflicted.ConflictFiles) != 1 || conflicted.ConflictFiles[0] != "base.txt" {
		t.Fatalf("unexpected conflict response: %+v", conflicted)
	}
	assertFileContent(t, filepath.Join(mainRepo, "base.txt"), "local-precious-edit\n")
	if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != beforeSHA {
		t.Fatalf("HEAD changed despite conflict: %s != %s", cur, beforeSHA)
	}
}

func TestSyncMainDivergedBranchIsBlocked(t *testing.T) {
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	handler := testGitHandler(mainRepo, &eventRecorder{})

	// Local commit on mainRepo
	if err := os.WriteFile(filepath.Join(mainRepo, "local.txt"), []byte("local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, mainRepo, "add", "local.txt")
	runGitCommand(t, mainRepo, "-c", "user.name=Test", "-c", "user.email=test@invalid", "commit", "-qm", "local commit")
	localSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))

	// Separate commit on origin
	pushRemoteCommit(t, bareOrigin, branch, "remote.txt", "remote\n", "remote commit")

	resp := gitCall(t, handler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`}`,
	))
	if resp.Code != http.StatusConflict {
		t.Fatalf("expected 409 on diverged branch, got %d %s", resp.Code, resp.Body.String())
	}
	var out syncMainResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Synced || out.CanFastForward || out.AheadCount != 1 || out.BehindCount != 1 {
		t.Fatalf("unexpected diverged response: %+v", out)
	}
	if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != localSHA {
		t.Fatalf("HEAD mutated on diverged branch")
	}
}

func TestSyncMainRollbackWhenStashPopFails(t *testing.T) {
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: nilStore{}, DefaultWorkspace: mainRepo, AllowedRoots: []string{mainRepo}})
	h := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver}).(*Handler)

	beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))
	if err := os.WriteFile(filepath.Join(mainRepo, "local-keep.txt"), []byte("must-survive\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pushRemoteCommit(t, bareOrigin, branch, "incoming.txt", "incoming\n", "incoming commit")

	// Inject a failure on the first `stash pop --index` right after fast-forward, then allow rollback!
	var mu sync.Mutex
	failedFirstPop := false
	h.repoGitRunner = func(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
		if len(args) >= 3 && args[0] == "stash" && args[1] == "pop" && args[2] == "--index" {
			mu.Lock()
			shouldFail := !failedFirstPop
			failedFirstPop = true
			mu.Unlock()
			if shouldFail {
				return targetfs.GitResult{ExitCode: 1, Stderr: []byte("simulated pop conflict")}, nil
			}
		}
		return h.execRepoGitDirect(ctx, resolved, repoDir, args...)
	}

	resp := gitCall(t, h, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
		`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
	))
	if resp.Code != http.StatusConflict {
		t.Fatalf("expected 409 when stash pop fails, got %d %s", resp.Code, resp.Body.String())
	}
	var out syncMainResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Synced || !out.Stashed || !out.StashRestored || out.AfterSHA != beforeSHA {
		t.Fatalf("expected clean rollback with stash restored, got %+v", out)
	}
	if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != beforeSHA {
		t.Fatalf("HEAD not rolled back: got %s want %s", cur, beforeSHA)
	}
	assertFileContent(t, filepath.Join(mainRepo, "local-keep.txt"), "must-survive\n")
}

func TestSyncMainRollbackCompletesOnCanceledContextAndReportsActualHead(t *testing.T) {
	t.Run("canceling request ctx during merge still restores stashed edits", func(t *testing.T) {
		mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
		resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: nilStore{}, DefaultWorkspace: mainRepo, AllowedRoots: []string{mainRepo}})
		h := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver}).(*Handler)

		beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))
		if err := os.WriteFile(filepath.Join(mainRepo, "local-cancel.txt"), []byte("keep-on-cancel\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		pushRemoteCommit(t, bareOrigin, branch, "incoming.txt", "incoming\n", "incoming commit")

		reqCtx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var runner func(context.Context, targetfs.Resolved, string, ...string) (targetfs.GitResult, error)
		runner = func(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
			if len(args) >= 2 && args[0] == "merge" && args[1] == "--ff-only" {
				// Simulate client disconnect right as merge starts
				cancel()
				return targetfs.GitResult{}, context.Canceled
			}
			return h.execRepoGitDirect(ctx, resolved, repoDir, args...)
		}
		h.repoGitRunner = runner

		req := httptest.NewRequest(http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
			`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
		)).WithContext(reqCtx)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != 499 {
			t.Fatalf("expected 499 on canceled request, got %d %s", rec.Code, rec.Body.String())
		}
		if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != beforeSHA {
			t.Fatalf("HEAD=%s want %s", cur, beforeSHA)
		}
		assertFileContent(t, filepath.Join(mainRepo, "local-cancel.txt"), "keep-on-cancel\n")
		if stashList := strings.TrimSpace(runGitCommand(t, mainRepo, "stash", "list")); stashList != "" {
			t.Fatalf("expected stash popped cleanly after canceled merge, still found: %s", stashList)
		}
	})

	t.Run("canceling request ctx during stash pop rolls back HEAD and restores edits", func(t *testing.T) {
		mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
		resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: nilStore{}, DefaultWorkspace: mainRepo, AllowedRoots: []string{mainRepo}})
		h := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver}).(*Handler)

		beforeSHA := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD"))
		if err := os.WriteFile(filepath.Join(mainRepo, "local-pop-cancel.txt"), []byte("survive-pop-cancel\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		pushRemoteCommit(t, bareOrigin, branch, "incoming2.txt", "incoming2\n", "incoming commit 2")

		reqCtx, cancel := context.WithCancel(context.Background())
		defer cancel()

		canceledOnce := false
		var runner func(context.Context, targetfs.Resolved, string, ...string) (targetfs.GitResult, error)
		runner = func(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
			if len(args) >= 3 && args[0] == "stash" && args[1] == "pop" && args[2] == "--index" && !canceledOnce {
				canceledOnce = true
				cancel()
				return targetfs.GitResult{}, context.Canceled
			}
			return h.execRepoGitDirect(ctx, resolved, repoDir, args...)
		}
		h.repoGitRunner = runner

		req := httptest.NewRequest(http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
			`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
		)).WithContext(reqCtx)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusConflict {
			t.Fatalf("expected 409 after rollback, got %d %s", rec.Code, rec.Body.String())
		}
		var out syncMainResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if !out.StashRestored || out.AfterSHA != beforeSHA {
			t.Fatalf("expected rollback to restore stash & report beforeSHA, got %+v", out)
		}
		if cur := strings.TrimSpace(runGitCommand(t, mainRepo, "rev-parse", "HEAD")); cur != beforeSHA {
			t.Fatalf("HEAD not rolled back: got %s want %s", cur, beforeSHA)
		}
		assertFileContent(t, filepath.Join(mainRepo, "local-pop-cancel.txt"), "survive-pop-cancel\n")
	})

	t.Run("when rollback cannot reset HEAD, AfterSHA reports actual HEAD instead of beforeSHA", func(t *testing.T) {
		mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
		resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: nilStore{}, DefaultWorkspace: mainRepo, AllowedRoots: []string{mainRepo}})
		h := NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver}).(*Handler)

		if err := os.WriteFile(filepath.Join(mainRepo, "local-noreset.txt"), []byte("keep\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		remoteSHA := pushRemoteCommit(t, bareOrigin, branch, "incoming3.txt", "incoming3\n", "incoming commit 3")

		var runner func(context.Context, targetfs.Resolved, string, ...string) (targetfs.GitResult, error)
		runner = func(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
			if len(args) >= 3 && args[0] == "stash" && args[1] == "pop" && args[2] == "--index" {
				return targetfs.GitResult{ExitCode: 1, Stderr: []byte("simulated pop failure")}, nil
			}
			if len(args) >= 2 && args[0] == "reset" && args[1] == "--hard" {
				return targetfs.GitResult{ExitCode: 1, Stderr: []byte("simulated reset failure")}, nil
			}
			return h.execRepoGitDirect(ctx, resolved, repoDir, args...)
		}
		h.repoGitRunner = runner

		resp := gitCall(t, h, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
			`{"workspace":`+quote(mainRepo)+`,"preserve_dirty":true}`,
		))
		if resp.Code != http.StatusConflict {
			t.Fatalf("expected 409, got %d %s", resp.Code, resp.Body.String())
		}
		var out syncMainResponse
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.StashRestored || out.AfterSHA != remoteSHA {
			t.Fatalf("expected StashRestored=false and AfterSHA=%s (actual HEAD), got %+v", remoteSHA, out)
		}
	})
}

func TestSyncStatusNoOriginAndConcurrentSafety(t *testing.T) {
	noOriginRepo := initRepository(t)
	handler := testGitHandler(noOriginRepo, nil)

	resp := gitCall(t, handler, http.MethodGet, "/api/v1/git/worktrees/sync-status?workspace="+queryEscape(noOriginRepo), nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("no-origin status=%d %s", resp.Code, resp.Body.String())
	}
	var st syncStatusResponse
	if err := json.Unmarshal(resp.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.HasRemote || st.CanFastForward || st.BehindCount != 0 {
		t.Fatalf("unexpected no-origin status: %+v", st)
	}

	// Concurrent sync-main calls on the same repo serialize cleanly under -race
	mainRepo, bareOrigin, branch := initRepoWithOrigin(t)
	pushRemoteCommit(t, bareOrigin, branch, "concurrent.txt", "ok\n", "concurrent commit")
	syncHandler := testGitHandler(mainRepo, &eventRecorder{})

	var wg sync.WaitGroup
	codes := make([]int, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := gitCall(t, syncHandler, http.MethodPost, "/api/v1/git/worktrees/sync-main", strings.NewReader(
				`{"workspace":`+quote(mainRepo)+`}`,
			))
			codes[idx] = r.Code
		}(i)
	}
	wg.Wait()
	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("concurrent sync[%d] status=%d want 200", i, code)
		}
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(data) != want {
		t.Fatalf("file %s = %q, want %q", path, string(data), want)
	}
}

func TestParseBatchedMainSyncOutput(t *testing.T) {
	sep := syncBatchSepToken
	stdout := []byte(
		" M dirty.txt\x00?? untracked.txt\x00" +
			sep +
			"STATUS_RC=0\nBRANCH_RC=0\nBRANCH=main\nHEAD_RC=0\nHEAD=aaaa1111\nREMOTE_RC=0\nREMOTE_URL=git@example.com:repo.git\nREMOTE_SHA_RC=0\nREMOTE_SHA=bbbb2222\nAB_RC=0\nAB=2\t0\n" +
			sep +
			"incoming.txt\x00dirty.txt\x00" +
			sep +
			"DIFF_RC=0\n",
	)
	state, parsed, err := parseBatchedMainSyncOutput("/repo", "", "origin", false, stdout, nil)
	if err != nil || !parsed {
		t.Fatalf("parseBatchedMainSyncOutput parsed=%v err=%v", parsed, err)
	}
	if !state.hasRemote || state.currentBranch != "main" || state.behindCount != 2 || state.aheadCount != 0 {
		t.Fatalf("unexpected sync state: %+v", state)
	}
	if len(state.dirtyFiles) != 2 || len(state.incomingFiles) != 2 || len(state.conflictFiles) != 1 || state.conflictFiles[0] != "dirty.txt" {
		t.Fatalf("unexpected file overlap state: dirty=%v incoming=%v conflict=%v", state.dirtyFiles, state.incomingFiles, state.conflictFiles)
	}
	if state.canFastForward {
		t.Fatalf("expected canFastForward=false when dirty file conflicts with incoming diff")
	}

	// Missing separator must decline parsing so caller falls back cleanly.
	if _, ok, _ := parseBatchedMainSyncOutput("/repo", "", "origin", false, []byte("garbled"), nil); ok {
		t.Fatal("expected parsed=false on malformed batched output")
	}
}
