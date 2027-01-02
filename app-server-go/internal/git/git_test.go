package git

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/targetfs"
)

type allowBrowser struct{}

func (allowBrowser) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type nilStore struct{}

func (nilStore) FindSessionByID(context.Context, string) (map[string]any, error)  { return nil, nil }
func (nilStore) GetSSHConnection(context.Context, string) (map[string]any, error) { return nil, nil }

type eventRecorder struct{ names []string }

func (p *eventRecorder) Publish(_ context.Context, name string, _ map[string]any) error {
	p.names = append(p.names, name)
	return nil
}

func TestRegistrationsExposeGitRoutes(t *testing.T) {
	registrations := Registrations()
	if len(registrations) != 16 {
		t.Fatalf("registrations=%#v", registrations)
	}
	seen := make(map[string]bool, len(registrations))
	for _, registration := range registrations {
		if registration.Kind != "http" || registration.Auth != "browser" || registration.Owner != "go-app" {
			t.Fatalf("registration=%#v", registration)
		}
		seen[registration.Method+" "+registration.Path] = true
	}
	for _, want := range []string{
		"POST /api/v1/git/stage",
		"POST /api/v1/git/unstage",
		"POST /api/v1/git/discard",
		"POST /api/v1/git/worktrees/managed",
		"DELETE /api/v1/git/worktrees/managed",
		"POST /api/v1/git/worktrees/sync-main",
		"GET /api/v1/git/worktrees/sync-status",
	} {
		if !seen[want] {
			t.Fatalf("missing registration %q in %#v", want, registrations)
		}
	}
}

func TestParseBranchesDoesNotInventCurrentBranch(t *testing.T) {
	current, branches := parseBranches(nil)
	if current != "" || len(branches) != 0 {
		t.Fatalf("empty branch output = %q, %v", current, branches)
	}
	current, branches = parseBranches([]byte("  main\n* feature/work\n"))
	if current != "feature/work" || len(branches) != 2 {
		t.Fatalf("branch output = %q, %v", current, branches)
	}
}

func TestGitHTTPStatusPreservesQuotedUnicodeAndCountsBothColumns(t *testing.T) {
	repository := initRepository(t)
	if err := os.WriteFile(filepath.Join(repository, "空 格.txt"), []byte("first\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "空 格.txt")
	if err := os.WriteFile(filepath.Join(repository, "空 格.txt"), []byte("staged\nthen modified\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "未跟踪.txt"), []byte("new\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := testGitHandler(repository, nil)
	response := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	if response.Code != 200 {
		t.Fatalf("status=%d %s", response.Code, response.Body.String())
	}
	var result statusResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ChangedFiles != 2 || result.StagedCount != 1 || result.UnstagedCount != 1 || result.UntrackedCount != 1 || result.Clean {
		t.Fatalf("counts=%+v", result)
	}
	if result.Files[0].Path != "空 格.txt" || result.Files[1].Path != "未跟踪.txt" {
		t.Fatalf("files=%+v", result.Files)
	}
}

func TestGitHTTPBranchMutatesOnlyTemporaryRepository(t *testing.T) {
	repository := initRepository(t)
	publisher := &eventRecorder{}
	handler := testGitHandler(repository, publisher)
	body := `{"workspace":` + quote(repository) + `,"branch":"feature/测试","create":true}`
	missing := httptest.NewRecorder()
	missingRequest := httptest.NewRequest(http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(repository)+"&path=missing.txt", nil)
	handler.ServeHTTP(missing, missingRequest)
	if missing.Code != 404 || !strings.Contains(missing.Body.String(), `"detail"`) {
		t.Fatalf("missing diff=%d %s", missing.Code, missing.Body.String())
	}
	traversal := httptest.NewRecorder()
	traversalRequest := httptest.NewRequest(http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(repository)+"&path=../outside.txt", nil)
	handler.ServeHTTP(traversal, traversalRequest)
	if traversal.Code != 400 {
		t.Fatalf("traversal diff=%d %s", traversal.Code, traversal.Body.String())
	}

	response := gitCall(t, handler, http.MethodPost, "/api/v1/git/branch", strings.NewReader(body))
	if response.Code != 200 {
		t.Fatalf("branch=%d %s", response.Code, response.Body.String())
	}
	current := strings.TrimSpace(runGitCommand(t, repository, "branch", "--show-current"))
	if current != "feature/测试" {
		t.Fatalf("branch=%q", current)
	}
	if len(publisher.names) != 1 || publisher.names[0] != "git.branch.changed" {
		t.Fatalf("events=%v", publisher.names)
	}
}

func TestGitHTTPDiffRawHandlesUntrackedUnicodeWithoutArgumentInterpolation(t *testing.T) {
	repository := initRepository(t)
	name := "new name ü.txt"
	if err := os.WriteFile(filepath.Join(repository, name), []byte("第一行\nsecond\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := "/api/v1/git/diff-raw?workspace=" + queryEscape(repository) + "&path=" + queryEscape(name)
	response := gitCall(t, testGitHandler(repository, nil), http.MethodGet, target, nil)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "+++ b/"+name) || !strings.Contains(response.Body.String(), "+第一行") {
		t.Fatalf("diff=%d %s", response.Code, response.Body.String())
	}
}

func TestGitHTTPFailsForNonRepositoryAndUnknownRemote(t *testing.T) {
	root := t.TempDir()
	// GOTMPDIR may be inside a checkout. Stop discovery at the fixture parent
	// so this empty directory cannot accidentally select the real repository.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	handler := testGitHandler(root, nil)
	response := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(root), nil)
	if response.Code != 422 || !strings.Contains(response.Body.String(), "Git 状态") {
		t.Fatalf("nonrepo=%d %s", response.Code, response.Body.String())
	}
	response = gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(root)+"&connection_id=missing", nil)
	if response.Code != 404 {
		t.Fatalf("remote=%d %s", response.Code, response.Body.String())
	}
}

func TestGitHTTPStatusCachesAndInvalidatesOnBranchChange(t *testing.T) {
	repository := initRepository(t)
	handler := testGitHandler(repository, &eventRecorder{})

	// Concurrent requests share a singleflight/cached execution and return identical branch state.
	var wg sync.WaitGroup
	results := make([]statusResponse, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			resp := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
			if resp.Code != http.StatusOK {
				t.Errorf("concurrent status[%d]=%d %s", idx, resp.Code, resp.Body.String())
				return
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &results[idx]); err != nil {
				t.Errorf("decode status[%d]: %v", idx, err)
			}
		}(i)
	}
	wg.Wait()
	initialBranch := results[0].CurrentBranch
	if initialBranch == "" {
		t.Fatalf("expected non-empty initial branch, got %+v", results[0])
	}
	for i := 1; i < len(results); i++ {
		if results[i].CurrentBranch != initialBranch {
			t.Fatalf("mismatch branch[%d]=%q want %q", i, results[i].CurrentBranch, initialBranch)
		}
	}

	// Branch mutation immediately invalidates cached status so follow-up GET sees the new branch.
	body := `{"workspace":` + quote(repository) + `,"branch":"feature/cache-invalidation","create":true}`
	resp := gitCall(t, handler, http.MethodPost, "/api/v1/git/branch", strings.NewReader(body))
	if resp.Code != http.StatusOK {
		t.Fatalf("branch=%d %s", resp.Code, resp.Body.String())
	}
	after := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	if after.Code != http.StatusOK {
		t.Fatalf("after status=%d %s", after.Code, after.Body.String())
	}
	var updated statusResponse
	if err := json.Unmarshal(after.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.CurrentBranch != "feature/cache-invalidation" {
		t.Fatalf("expected invalidated branch, got %+v", updated)
	}
}

func TestWriteTargetErrorMapsContextCancellationAndTimeout(t *testing.T) {
	canceled := httptest.NewRecorder()
	writeTargetError(canceled, context.Canceled)
	if canceled.Code != 499 {
		t.Fatalf("canceled status=%d want 499 body=%s", canceled.Code, canceled.Body.String())
	}
	timeout := httptest.NewRecorder()
	writeTargetError(timeout, context.DeadlineExceeded)
	if timeout.Code != http.StatusGatewayTimeout {
		t.Fatalf("timeout status=%d want 504 body=%s", timeout.Code, timeout.Body.String())
	}
}

func TestParseStatusAndComputeStatusRenamesAndPerFileNumstat(t *testing.T) {
	repository := initRepository(t)
	if err := os.WriteFile(filepath.Join(repository, "base.txt"), []byte("base\nline2\nline3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "base.txt")
	runGitCommand(t, repository, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "more lines")

	// Rename base.txt -> renamed.txt and add one line.
	runGitCommand(t, repository, "mv", "base.txt", "renamed.txt")
	if err := os.WriteFile(filepath.Join(repository, "renamed.txt"), []byte("base\nline2\nline3\nline4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "renamed.txt")

	handler := testGitHandler(repository, nil)
	res := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	if res.Code != http.StatusOK {
		t.Fatalf("status=%d %s", res.Code, res.Body.String())
	}
	var status statusResponse
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if len(status.Files) != 1 {
		t.Fatalf("expected 1 renamed file, got %+v", status.Files)
	}
	f := status.Files[0]
	if f.Path != "renamed.txt" || f.OldPath != "base.txt" || f.Status != "renamed" || f.IndexStatus != "R" || !f.Staged || f.Unstaged {
		t.Fatalf("unexpected renamed file entry: %+v", f)
	}
	if f.Insertions != 1 || f.Deletions != 0 {
		t.Fatalf("expected per-file numstat +1/-0 for renamed.txt, got %+v", f)
	}

	// Diff on the new path succeeds (not 404).
	diffRes := gitCall(t, handler, http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(repository)+"&path=renamed.txt", nil)
	if diffRes.Code != http.StatusOK || !strings.Contains(diffRes.Body.String(), "+line4") {
		t.Fatalf("renamed diff=%d %s", diffRes.Code, diffRes.Body.String())
	}
}

func TestGitDiffScopeAndMMShowsBothStagedAndUnstaged(t *testing.T) {
	repository := initRepository(t)
	initial := "line1\nline2\nline3\nline4\nline5\n"
	if err := os.WriteFile(filepath.Join(repository, "multi.txt"), []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "multi.txt")
	runGitCommand(t, repository, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "add multi")

	// Stage change on line1, then make unstaged change on line5 -> MM.
	if err := os.WriteFile(filepath.Join(repository, "multi.txt"), []byte("LINE1_STAGED\nline2\nline3\nline4\nline5\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "multi.txt")
	if err := os.WriteFile(filepath.Join(repository, "multi.txt"), []byte("LINE1_STAGED\nline2\nline3\nline4\nLINE5_UNSTAGED\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	handler := testGitHandler(repository, nil)
	baseURL := "/api/v1/git/diff-raw?workspace=" + queryEscape(repository) + "&path=multi.txt"

	// Default (all) shows BOTH staged and unstaged hunks.
	allRes := gitCall(t, handler, http.MethodGet, baseURL, nil)
	if allRes.Code != http.StatusOK || !strings.Contains(allRes.Body.String(), "+LINE1_STAGED") || !strings.Contains(allRes.Body.String(), "+LINE5_UNSTAGED") {
		t.Fatalf("MM default diff must include both hunks: %d %s", allRes.Code, allRes.Body.String())
	}

	// scope=staged shows ONLY staged hunk.
	stagedRes := gitCall(t, handler, http.MethodGet, baseURL+"&scope=staged", nil)
	if stagedRes.Code != http.StatusOK || !strings.Contains(stagedRes.Body.String(), "+LINE1_STAGED") || strings.Contains(stagedRes.Body.String(), "+LINE5_UNSTAGED") {
		t.Fatalf("staged diff=%d %s", stagedRes.Code, stagedRes.Body.String())
	}

	// scope=unstaged shows ONLY unstaged hunk.
	unstagedRes := gitCall(t, handler, http.MethodGet, baseURL+"&scope=unstaged", nil)
	if unstagedRes.Code != http.StatusOK || strings.Contains(unstagedRes.Body.String(), "+LINE1_STAGED") || !strings.Contains(unstagedRes.Body.String(), "+LINE5_UNSTAGED") {
		t.Fatalf("unstaged diff=%d %s", unstagedRes.Code, unstagedRes.Body.String())
	}

	// Unborn HEAD AM fallback merges staged + unstaged without error.
	unborn := t.TempDir()
	runGitCommand(t, unborn, "init", "-q")
	if err := os.WriteFile(filepath.Join(unborn, "draft.txt"), []byte("staged_part\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, unborn, "add", "draft.txt")
	if err := os.WriteFile(filepath.Join(unborn, "draft.txt"), []byte("staged_part\nunstaged_part\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unbornRes := gitCall(t, testGitHandler(unborn, nil), http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(unborn)+"&path=draft.txt", nil)
	if unbornRes.Code != http.StatusOK || !strings.Contains(unbornRes.Body.String(), "+staged_part") || !strings.Contains(unbornRes.Body.String(), "+unstaged_part") {
		t.Fatalf("unborn AM diff=%d %s", unbornRes.Code, unbornRes.Body.String())
	}
}

func TestGitDiffUntrackedBinaryAndLargeFileProtection(t *testing.T) {
	repository := initRepository(t)
	if err := os.WriteFile(filepath.Join(repository, "blob.bin"), []byte{'P', 'N', 'G', 0x00, 0x01, 0x02}, 0o600); err != nil {
		t.Fatal(err)
	}
	largePayload := strings.Repeat("0123456789abcdef\n", 140000) // > 2 MiB
	if err := os.WriteFile(filepath.Join(repository, "huge.log"), []byte(largePayload), 0o600); err != nil {
		t.Fatal(err)
	}
	handler := testGitHandler(repository, nil)

	binRes := gitCall(t, handler, http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(repository)+"&path=blob.bin", nil)
	if binRes.Code != http.StatusOK || binRes.Body.String() != "Binary files /dev/null and b/blob.bin differ\n" {
		t.Fatalf("binary untracked diff=%d %q", binRes.Code, binRes.Body.String())
	}

	largeRes := gitCall(t, handler, http.MethodGet, "/api/v1/git/diff-raw?workspace="+queryEscape(repository)+"&path=huge.log", nil)
	if largeRes.Code != http.StatusOK || len(largeRes.Body.Bytes()) > 1024 || !strings.Contains(largeRes.Body.String(), "2 MiB") {
		t.Fatalf("large untracked diff=%d len=%d body=%q", largeRes.Code, largeRes.Body.Len(), largeRes.Body.String())
	}
}

func TestGitHTTPStageUnstageDiscardAndUntrackedSafety(t *testing.T) {
	repository := initRepository(t)
	publisher := &eventRecorder{}
	handler := testGitHandler(repository, publisher)

	if err := os.WriteFile(filepath.Join(repository, "base.txt"), []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repository, "scratch.txt"), []byte("temp\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Prime status cache first.
	prime := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	if prime.Code != http.StatusOK {
		t.Fatalf("prime status=%d", prime.Code)
	}

	// 1. Stage base.txt.
	stageBody := `{"workspace":` + quote(repository) + `,"path":"base.txt"}`
	stageRes := gitCall(t, handler, http.MethodPost, "/api/v1/git/stage", strings.NewReader(stageBody))
	if stageRes.Code != http.StatusOK {
		t.Fatalf("stage=%d %s", stageRes.Code, stageRes.Body.String())
	}
	afterStage := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	var st statusResponse
	if err := json.Unmarshal(afterStage.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.StagedCount != 1 || st.UnstagedCount != 0 {
		t.Fatalf("expected base.txt staged after cache invalidation, got %+v", st)
	}

	// 2. Unstage base.txt.
	unstageRes := gitCall(t, handler, http.MethodPost, "/api/v1/git/unstage", strings.NewReader(stageBody))
	if unstageRes.Code != http.StatusOK {
		t.Fatalf("unstage=%d %s", unstageRes.Code, unstageRes.Body.String())
	}
	afterUnstage := gitCall(t, handler, http.MethodGet, "/api/v1/git/status?workspace="+queryEscape(repository), nil)
	if err := json.Unmarshal(afterUnstage.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.StagedCount != 0 || st.UnstagedCount != 1 {
		t.Fatalf("expected base.txt unstaged, got %+v", st)
	}

	// 3. Attempting untracked=true discard on a TRACKED file must fail (400) and preserve it.
	badDiscard := gitCall(t, handler, http.MethodPost, "/api/v1/git/discard", strings.NewReader(`{"workspace":`+quote(repository)+`,"path":"base.txt","untracked":true}`))
	if badDiscard.Code != http.StatusBadRequest {
		t.Fatalf("untracked discard on tracked file expected 400, got %d %s", badDiscard.Code, badDiscard.Body.String())
	}
	if _, err := os.Stat(filepath.Join(repository, "base.txt")); err != nil {
		t.Fatalf("tracked file was wrongly deleted: %v", err)
	}

	// 4. Discard tracked base.txt restores original committed content.
	discardTracked := gitCall(t, handler, http.MethodPost, "/api/v1/git/discard", strings.NewReader(`{"workspace":`+quote(repository)+`,"path":"base.txt"}`))
	if discardTracked.Code != http.StatusOK {
		t.Fatalf("discard tracked=%d %s", discardTracked.Code, discardTracked.Body.String())
	}
	if got, err := os.ReadFile(filepath.Join(repository, "base.txt")); err != nil || string(got) != "base\n" {
		t.Fatalf("discarded content=%q err=%v", got, err)
	}

	// 5. Discard untracked scratch.txt with untracked=true deletes it cleanly.
	discardUntracked := gitCall(t, handler, http.MethodPost, "/api/v1/git/discard", strings.NewReader(`{"workspace":`+quote(repository)+`,"path":"scratch.txt","untracked":true}`))
	if discardUntracked.Code != http.StatusOK {
		t.Fatalf("discard untracked=%d %s", discardUntracked.Code, discardUntracked.Body.String())
	}
	if _, err := os.Stat(filepath.Join(repository, "scratch.txt")); !os.IsNotExist(err) {
		t.Fatalf("untracked file remained: %v", err)
	}

	// Verify git.status.changed published for all 4 successful mutations.
	if len(publisher.names) != 4 {
		t.Fatalf("expected 4 git.status.changed events, got %v", publisher.names)
	}
	for _, name := range publisher.names {
		if name != "git.status.changed" {
			t.Fatalf("unexpected event %q in %v", name, publisher.names)
		}
	}
}

func initRepository(t *testing.T) string {
	t.Helper()
	repository := t.TempDir()
	runGitCommand(t, repository, "init", "-q")
	if err := os.WriteFile(filepath.Join(repository, "base.txt"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitCommand(t, repository, "add", "base.txt")
	runGitCommand(t, repository, "-c", "user.name=Astrorder Test", "-c", "user.email=test@invalid", "commit", "-qm", "base")
	return repository
}

func runGitCommand(t *testing.T, directory string, arguments ...string) string {
	t.Helper()
	command := exec.Command("git", arguments...)
	command.Dir = directory
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", arguments, err, output)
	}
	return string(output)
}

func testGitHandler(root string, publisher Publisher) http.Handler {
	resolver := targetfs.NewResolver(targetfs.ResolverOptions{Store: nilStore{}, DefaultWorkspace: root, AllowedRoots: []string{root}})
	return NewHandler(Options{Authorizer: allowBrowser{}, Resolver: resolver, Publisher: publisher})
}

func gitCall(t *testing.T, handler http.Handler, method, target string, body io.Reader) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, target, body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func quote(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func queryEscape(value string) string {
	replacer := strings.NewReplacer("%", "%25", " ", "%20", "\\", "%5C", "/", "%2F", "ü", "%C3%BC", "测", "%E6%B5%8B", "试", "%E8%AF%95")
	return replacer.Replace(value)
}
