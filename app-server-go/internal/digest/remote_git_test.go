package digest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

type shellCall struct {
	connectionID string
	args         []string
}

type mockTargetFSResolver struct {
	mu          sync.Mutex
	calls       []shellCall
	shellFn     func(ctx context.Context, connectionID string, input []byte, script string, args ...string) (targetfs.ShellResult, error)
	resolveFn   func(ctx context.Context, req targetfs.ResolveRequest) (targetfs.Resolved, error)
	workspaceTo map[string]string // remote workspace -> real local temp git repo dir
}

func (m *mockTargetFSResolver) Resolve(ctx context.Context, req targetfs.ResolveRequest) (targetfs.Resolved, error) {
	if m.resolveFn != nil {
		return m.resolveFn(ctx, req)
	}
	return targetfs.Resolved{}, errors.ErrUnsupported
}

func (m *mockTargetFSResolver) Shell(ctx context.Context, connectionID string, input []byte, script string, args ...string) (targetfs.ShellResult, error) {
	m.mu.Lock()
	m.calls = append(m.calls, shellCall{
		connectionID: connectionID,
		args:         append([]string(nil), args...),
	})
	mapped := ""
	if len(args) > 0 && m.workspaceTo != nil {
		mapped = m.workspaceTo[args[0]]
	}
	m.mu.Unlock()

	if m.shellFn != nil {
		return m.shellFn(ctx, connectionID, input, script, args...)
	}
	if mapped != "" {
		realArgs := append([]string(nil), args...)
		realArgs[0] = mapped
		cmdArgs := append([]string{"-c", script, "astrorder-digest-test"}, realArgs...)
		cmd := exec.CommandContext(ctx, "sh", cmdArgs...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		code := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				return targetfs.ShellResult{}, err
			}
		}
		return targetfs.ShellResult{
			Stdout:   stdout.Bytes(),
			Stderr:   stderr.Bytes(),
			ExitCode: code,
		}, nil
	}
	return targetfs.ShellResult{}, errors.ErrUnsupported
}

func (m *mockTargetFSResolver) recordedCalls() []shellCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]shellCall, len(m.calls))
	copy(out, m.calls)
	return out
}

type mockExecGitFS struct {
	execGitFn func(ctx context.Context, req targetfs.GitRequest) (targetfs.GitResult, error)
}

func (f *mockExecGitFS) Read(context.Context, string) (*targetfs.ReadResult, error) {
	return nil, errors.ErrUnsupported
}
func (f *mockExecGitFS) WriteAtomic(context.Context, string, io.Reader, fs.FileMode) (targetfs.Info, error) {
	return targetfs.Info{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) Stat(context.Context, string) (targetfs.Info, error) {
	return targetfs.Info{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) List(context.Context, targetfs.ListRequest) (targetfs.ListResult, error) {
	return targetfs.ListResult{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) Mkdir(context.Context, targetfs.MkdirRequest) (targetfs.Info, error) {
	return targetfs.Info{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) Search(context.Context, targetfs.SearchRequest) (targetfs.SearchResult, error) {
	return targetfs.SearchResult{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) Stage(context.Context, targetfs.StageRequest) (targetfs.StageResult, error) {
	return targetfs.StageResult{}, errors.ErrUnsupported
}
func (f *mockExecGitFS) ExecGit(ctx context.Context, req targetfs.GitRequest) (targetfs.GitResult, error) {
	return f.execGitFn(ctx, req)
}

func runGitCommit(t *testing.T, dir, authorName, authorEmail, file, content, msg string) {
	t.Helper()
	fullPath := filepath.Join(dir, file)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", fullPath, err)
	}
	if err := os.WriteFile(fullPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", fullPath, err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME="+authorName,
			"GIT_AUTHOR_EMAIL="+authorEmail,
			"GIT_COMMITTER_NAME="+authorName,
			"GIT_COMMITTER_EMAIL="+authorEmail,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("add", file)
	run("commit", "-m", msg)
}

func TestRemoteGitCollectionViaTargetFSShell(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	// Prepare real git repos backing WSL and SSH virtual workspaces
	wslRepo := initTempGitRepo(t)
	runGitCommit(t, wslRepo, "Alice", "alice@example.com", "pkg/auth.go", "package pkg\nfunc Auth() {}\n", "feat(auth): support OIDC login")
	runGitCommit(t, wslRepo, "GitLab CI", "gitlab-ci@example.com", "deploy/values.yaml", "image: v2\n", "chore(ci): update k8s manifests [skip ci]")
	// Leave modified + untracked UTF-8 WIP files in WSL repo
	if err := os.WriteFile(filepath.Join(wslRepo, "pkg/auth.go"), []byte("package pkg\nfunc Auth() {}\nfunc Refresh() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wslRepo, "日报草稿.md"), []byte("# WIP\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	sshRepo := initTempGitRepo(t)
	runGitCommit(t, sshRepo, "Bob", "bob@example.com", "cmd/server.go", "package main\nfunc main() {}\n", "fix(api): prevent nil panic in handler")
	runGitCommit(t, sshRepo, "github-actions[bot]", "41898282+github-actions[bot]@users.noreply.github.com", "VERSION", "1.2.3\n", "chore: bump version")

	// Seed WSL and SSH projects in store
	if _, err := st.UpsertProject(ctx, map[string]any{
		"source_id":     "wsl:Ubuntu-24.04",
		"connection_id": "wsl:Ubuntu-24.04",
		"project_id":    "proj-opscore",
		"project_name":  "OpsCore",
		"workspace":     "/home/luwei/workspace/opscore",
		"updated_at":    ts,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertProject(ctx, map[string]any{
		"source_id":     "ssh-prod-1",
		"connection_id": "ssh-prod-1",
		"project_id":    "proj-gateway",
		"project_name":  "Gateway",
		"workspace":     "/srv/gateway",
		"updated_at":    ts,
	}); err != nil {
		t.Fatal(err)
	}

	mockResolver := &mockTargetFSResolver{
		workspaceTo: map[string]string{
			"/home/luwei/workspace/opscore": wslRepo,
			"/srv/gateway":                  sshRepo,
		},
	}

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowBrowser{},
		TargetFS:   mockResolver,
	})

	reqBody, _ := json.Marshal(CollectRequest{
		From: now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:   now.Add(1 * time.Hour).Format(time.RFC3339),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(reqBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("collect failed (%d): %s", rec.Code, rec.Body.String())
	}

	var bundle DigestBundle
	if err := json.Unmarshal(rec.Body.Bytes(), &bundle); err != nil {
		t.Fatalf("unmarshal bundle: %v", err)
	}

	if bundle.Stats.ProjectCount != 2 {
		t.Fatalf("expected 2 remote projects, got %d (%+v)", bundle.Stats.ProjectCount, bundle.Projects)
	}
	if bundle.Stats.FilteredCICount != 2 {
		t.Fatalf("expected 2 filtered CI commits, got %d", bundle.Stats.FilteredCICount)
	}
	if bundle.Stats.WIPCount != 1 {
		t.Fatalf("expected 1 WIP item (wslRepo only), got %d", bundle.Stats.WIPCount)
	}

	var opsCoreGroup, gwGroup *DigestProjectGroup
	for i := range bundle.Projects {
		switch bundle.Projects[i].ProjectName {
		case "OpsCore":
			opsCoreGroup = &bundle.Projects[i]
		case "Gateway":
			gwGroup = &bundle.Projects[i]
		}
	}
	if opsCoreGroup == nil || gwGroup == nil {
		t.Fatalf("expected both OpsCore and Gateway groups, got %+v", bundle.Projects)
	}
	if opsCoreGroup.RemoteKind != "wsl" || opsCoreGroup.ConnectionID != "wsl:Ubuntu-24.04" {
		t.Fatalf("expected OpsCore remote_kind=wsl, got %+v", opsCoreGroup)
	}
	if gwGroup.RemoteKind != "ssh" || gwGroup.ConnectionID != "ssh-prod-1" {
		t.Fatalf("expected Gateway remote_kind=ssh, got %+v", gwGroup)
	}

	foundOIDC := false
	foundWIP := false
	for _, it := range opsCoreGroup.Items {
		if it.Kind == "git_commit" {
			if strings.Contains(it.Title, "[skip ci]") {
				t.Fatalf("expected [skip ci] commit to be filtered out, got %+v", it)
			}
			if strings.Contains(it.Title, "support OIDC login") {
				foundOIDC = true
				if it.Meta["remote_kind"] != "wsl" || it.Meta["connection_id"] != "wsl:Ubuntu-24.04" {
					t.Fatalf("expected wsl metadata on remote git commit, got %+v", it.Meta)
				}
			}
		}
		if it.Kind == "git_wip" {
			foundWIP = true
			if it.Meta["remote_kind"] != "wsl" {
				t.Fatalf("expected wsl metadata on remote wip item, got %+v", it.Meta)
			}
			if !strings.Contains(it.Summary, "pkg/auth.go") || !strings.Contains(it.Summary, "日报草稿.md") {
				t.Fatalf("expected modified & utf8 untracked file in WIP summary, got %q", it.Summary)
			}
			if !strings.Contains(it.Summary, "+1") {
				t.Fatalf("expected diff insertion stat in WIP summary, got %q", it.Summary)
			}
		}
	}
	if !foundOIDC || !foundWIP {
		t.Fatalf("expected OIDC commit (%v) and WIP item (%v) in OpsCore, got %+v", foundOIDC, foundWIP, opsCoreGroup.Items)
	}

	// Verify Gateway filtered github-actions[bot] commit
	for _, it := range gwGroup.Items {
		if strings.Contains(it.Title, "bump version") {
			t.Fatalf("expected github-actions[bot] commit to be filtered, got %+v", it)
		}
	}

	// Verify both connection IDs were passed to targetfs.Shell
	calls := mockResolver.recordedCalls()
	if len(calls) != 2 {
		t.Fatalf("expected 2 Shell calls (1 per remote repo), got %d", len(calls))
	}
}

func TestRemoteGitFallbackWhenTargetFSNilAndSetTargetFS(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	localRepo := initTempGitRepo(t)
	remoteRepo := initTempGitRepo(t)
	runGitCommit(t, remoteRepo, "Dev", "dev@example.com", "main.go", "package main\n", "feat: remote feature")

	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"connection_id": "local",
		"project_id":    "p-local",
		"project_name":  "LocalProj",
		"workspace":     localRepo,
		"updated_at":    ts,
	})
	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id":     "wsl:Ubuntu",
		"connection_id": "wsl:Ubuntu",
		"project_id":    "p-wsl",
		"project_name":  "WSLProj",
		"workspace":     "/home/dev/wslproj",
		"updated_at":    ts,
	})

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowBrowser{},
		// TargetFS intentionally nil
	})

	reqBody, _ := json.Marshal(CollectRequest{
		From: now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:   now.Add(1 * time.Hour).Format(time.RFC3339),
	})

	// 1. With nil TargetFS: local git still works, remote safely skipped
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(reqBody)))
	if rec1.Code != http.StatusOK {
		t.Fatalf("collect failed: %d %s", rec1.Code, rec1.Body.String())
	}
	var b1 DigestBundle
	_ = json.Unmarshal(rec1.Body.Bytes(), &b1)
	if b1.Stats.ProjectCount != 1 || b1.Projects[0].ProjectName != "LocalProj" {
		t.Fatalf("expected only LocalProj when TargetFS is nil, got %+v", b1.Projects)
	}

	// 2. Wire TargetFS dynamically via SetTargetFS (also check concurrent safety under -race)
	setter, ok := h.(interface{ SetTargetFS(TargetFSResolver) })
	if !ok {
		t.Fatalf("expected handler to implement SetTargetFS")
	}
	mockResolver := &mockTargetFSResolver{
		workspaceTo: map[string]string{
			"/home/dev/wslproj": remoteRepo,
		},
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		setter.SetTargetFS(mockResolver)
	}()
	go func() {
		defer wg.Done()
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(reqBody)))
	}()
	wg.Wait()

	// After SetTargetFS completes, both LocalProj and WSLProj should be collected
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(reqBody)))
	var b2 DigestBundle
	_ = json.Unmarshal(rec2.Body.Bytes(), &b2)
	if b2.Stats.ProjectCount != 2 {
		t.Fatalf("expected both LocalProj and WSLProj after SetTargetFS, got %+v", b2.Projects)
	}
}

func TestSkipCICommitsFiltering(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	repo := initTempGitRepo(t)
	runGitCommit(t, repo, "Dev", "dev@example.com", "a.txt", "1\n", "feat: real business feature")
	runGitCommit(t, repo, "Dev", "dev@example.com", "b.txt", "2\n", "ci: pin image tag [skip ci]")
	runGitCommit(t, repo, "Dev", "dev@example.com", "c.txt", "3\n", "ci: rebuild docs [CI SKIP]")
	runGitCommit(t, repo, "Deployer", "deploy@example.com", "k8s.yaml", "img: 1\n", "chore(ci): update k8s manifests for staging")
	runGitCommit(t, repo, "GitLab CI", "ci@example.com", "tag.txt", "v1\n", "update release tag")
	runGitCommit(t, repo, "github-actions[bot]", "bot@users.noreply.github.com", "lock.txt", "v2\n", "auto format")

	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"connection_id": "local",
		"project_id":    "p-ci",
		"project_name":  "CIFilterRepo",
		"workspace":     repo,
		"updated_at":    ts,
	})

	h := NewHandler(Options{Store: st, Authorizer: allowBrowser{}})
	falseVal := false

	// Default (SkipCICommits == nil -> true): only 2 real commits (init + real business feature)
	bodyDefault, _ := json.Marshal(CollectRequest{
		From:               now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:                 now.Add(1 * time.Hour).Format(time.RFC3339),
		IncludeUncommitted: &falseVal,
	})
	recDefault := httptest.NewRecorder()
	h.ServeHTTP(recDefault, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(bodyDefault)))
	var bDefault DigestBundle
	_ = json.Unmarshal(recDefault.Body.Bytes(), &bDefault)
	if bDefault.Stats.CommitCount != 2 || bDefault.Stats.FilteredCICount != 5 {
		t.Fatalf("expected 2 real commits & 5 filtered CI commits, got commits=%d filtered=%d", bDefault.Stats.CommitCount, bDefault.Stats.FilteredCICount)
	}

	// SkipCICommits == false: all 7 commits appear
	bodyAll, _ := json.Marshal(CollectRequest{
		From:               now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:                 now.Add(1 * time.Hour).Format(time.RFC3339),
		IncludeUncommitted: &falseVal,
		SkipCICommits:      &falseVal,
	})
	recAll := httptest.NewRecorder()
	h.ServeHTTP(recAll, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(bodyAll)))
	var bAll DigestBundle
	_ = json.Unmarshal(recAll.Body.Bytes(), &bAll)
	if bAll.Stats.CommitCount != 7 || bAll.Stats.FilteredCICount != 0 {
		t.Fatalf("expected 7 commits & 0 filtered when skip_ci_commits=false, got commits=%d filtered=%d", bAll.Stats.CommitCount, bAll.Stats.FilteredCICount)
	}
}

func TestUncommittedWIPCollectionLocalAndExecGitFallback(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)

	// 1. Local repo with staged, unstaged, and untracked files
	localRepo := initTempGitRepo(t)
	if err := os.WriteFile(filepath.Join(localRepo, "staged.go"), []byte("package main\nfunc Staged() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "-C", localRepo, "add", "staged.go")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git add staged.go: %v %s", err, string(out))
	}
	if err := os.WriteFile(filepath.Join(localRepo, "README.md"), []byte("# Demo\nhello\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRepo, "draft.txt"), []byte("untracked\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id":     "local",
		"connection_id": "local",
		"project_id":    "p-wip-local",
		"project_name":  "LocalWIP",
		"workspace":     localRepo,
		"updated_at":    ts,
	})

	// 2. Remote repo exercising targetfs.FileSystem.ExecGit fallback (when Shell returns ErrUnsupported)
	_, _ = st.UpsertProject(ctx, map[string]any{
		"source_id":     "ssh-execgit",
		"connection_id": "ssh-execgit",
		"project_id":    "p-wip-remote",
		"project_name":  "RemoteExecGit",
		"workspace":     "/srv/execgit",
		"updated_at":    ts,
	})

	mockFS := &mockExecGitFS{
		execGitFn: func(_ context.Context, req targetfs.GitRequest) (targetfs.GitResult, error) {
			switch req.Operation {
			case targetfs.GitStatus:
				// M  staged.go,  M modified.go, ?? new_note.md, R  dest.go\0src.go\0
				stdout := []byte("M  staged.go\x00 M modified.go\x00?? new_note.md\x00R  dest.go\x00src.go\x00")
				return targetfs.GitResult{ExitCode: 0, Stdout: stdout}, nil
			case targetfs.GitNumstat:
				if req.Cached {
					return targetfs.GitResult{ExitCode: 0, Stdout: []byte("15\t2\tstaged.go\x005\t0\t\x00src.go\x00dest.go\x00")}, nil
				}
				return targetfs.GitResult{ExitCode: 0, Stdout: []byte("10\t3\tmodified.go\x00")}, nil
			case targetfs.GitBranches:
				return targetfs.GitResult{ExitCode: 0, Stdout: []byte("  main\n* feat/digest-wip\n")}, nil
			default:
				return targetfs.GitResult{ExitCode: 1}, nil
			}
		},
	}

	mockResolver := &mockTargetFSResolver{
		resolveFn: func(_ context.Context, req targetfs.ResolveRequest) (targetfs.Resolved, error) {
			if req.ConnectionID == "ssh-execgit" {
				return targetfs.Resolved{
					FileSystem:   mockFS,
					Workspace:    req.Workspace,
					ConnectionID: req.ConnectionID,
					Kind:         "ssh",
				}, nil
			}
			// For local, return error so local gracefully falls back to direct local git
			return targetfs.Resolved{}, errors.ErrUnsupported
		},
	}

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowBrowser{},
		TargetFS:   mockResolver,
	})

	trueVal := true
	falseVal := false

	// With IncludeUncommitted=true (default)
	body, _ := json.Marshal(CollectRequest{
		From:               now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:                 now.Add(1 * time.Hour).Format(time.RFC3339),
		IncludeUncommitted: &trueVal,
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("collect failed: %d %s", rec.Code, rec.Body.String())
	}
	var bundle DigestBundle
	_ = json.Unmarshal(rec.Body.Bytes(), &bundle)
	if bundle.Stats.WIPCount != 2 {
		t.Fatalf("expected 2 WIP items (local + remote ExecGit), got %d (%+v)", bundle.Stats.WIPCount, bundle.Projects)
	}

	var localWIP, remoteWIP *DigestItem
	for _, g := range bundle.Projects {
		for i := range g.Items {
			it := g.Items[i]
			if it.Kind == "git_wip" {
				if g.ProjectName == "LocalWIP" {
					localWIP = &it
				} else if g.ProjectName == "RemoteExecGit" {
					remoteWIP = &it
				}
			}
		}
	}
	if localWIP == nil {
		t.Fatalf("missing LocalWIP git_wip item")
	}
	if !strings.Contains(localWIP.Summary, "已暂存 1 个") || !strings.Contains(localWIP.Summary, "已修改 1 个") || !strings.Contains(localWIP.Summary, "未跟踪 1 个") {
		t.Fatalf("unexpected LocalWIP summary: %q", localWIP.Summary)
	}
	if !strings.Contains(localWIP.Summary, "staged.go") || !strings.Contains(localWIP.Summary, "README.md") || !strings.Contains(localWIP.Summary, "draft.txt") {
		t.Fatalf("expected all 3 dirty files in LocalWIP summary, got %q", localWIP.Summary)
	}

	if remoteWIP == nil {
		t.Fatalf("missing RemoteExecGit git_wip item")
	}
	if !strings.Contains(remoteWIP.Title, "feat/digest-wip") {
		t.Fatalf("expected branch in RemoteExecGit WIP title, got %q", remoteWIP.Title)
	}
	if remoteWIP.Meta["remote_kind"] != "ssh" {
		t.Fatalf("expected remote_kind=ssh on ExecGit WIP item, got %+v", remoteWIP.Meta)
	}
	// +15+5+10 = +30, -2-0-3 = -5
	if !strings.Contains(remoteWIP.Summary, "+30 / -5") {
		t.Fatalf("expected +30 / -5 diff stats on ExecGit WIP item, got %q", remoteWIP.Summary)
	}

	// With IncludeUncommitted=false -> zero WIP items
	bodyNoWIP, _ := json.Marshal(CollectRequest{
		From:               now.Add(-1 * time.Hour).Format(time.RFC3339),
		To:                 now.Add(1 * time.Hour).Format(time.RFC3339),
		IncludeUncommitted: &falseVal,
	})
	recNoWIP := httptest.NewRecorder()
	h.ServeHTTP(recNoWIP, httptest.NewRequest(http.MethodPost, BasePath+"/collect", bytes.NewReader(bodyNoWIP)))
	var bNoWIP DigestBundle
	_ = json.Unmarshal(recNoWIP.Body.Bytes(), &bNoWIP)
	if bNoWIP.Stats.WIPCount != 0 {
		t.Fatalf("expected 0 WIP items when include_uncommitted=false, got %d", bNoWIP.Stats.WIPCount)
	}
}

func TestDevDailyDualTemplateBuiltinAndGenerate(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	var capturedSystemPrompt, capturedUserPrompt string
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, m := range body.Messages {
			if m.Role == "system" {
				capturedSystemPrompt = m.Content
			} else if m.Role == "user" {
				capturedUserPrompt = m.Content
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "mock-gpt",
			"choices": []map[string]any{
				{
					"message": map[string]any{
						"content": "## 详细进展\n\n### OpsCore 认证模块\n- 完成 OIDC 登录支持。\n- 完善 Token 刷新逻辑（进行中 / 未提交）。\n\n【总结版】今日完成 OpsCore OIDC 登录接入，并推进 Token 刷新逻辑改造（未提交）。",
					},
				},
			},
		})
	}))
	defer mockLLM.Close()

	h := NewHandler(Options{
		Store:      st,
		Authorizer: allowBrowser{},
		HTTPClient: mockLLM.Client(),
	})

	// 1. Listed as built-in template
	recList := httptest.NewRecorder()
	h.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, BasePath+"/templates", nil))
	if recList.Code != http.StatusOK {
		t.Fatalf("list templates failed: %d", recList.Code)
	}
	var tplList struct {
		Items []DigestTemplate `json:"items"`
	}
	_ = json.Unmarshal(recList.Body.Bytes(), &tplList)
	var dualTpl *DigestTemplate
	for i := range tplList.Items {
		if tplList.Items[i].ID == "dev_daily_dual" {
			dualTpl = &tplList.Items[i]
			break
		}
	}
	if dualTpl == nil {
		t.Fatalf("expected built-in dev_daily_dual template in list: %+v", tplList.Items)
	}
	if dualTpl.Name != "开发日报（详细版 + 一句话总结）" || !dualTpl.BuiltIn {
		t.Fatalf("unexpected dev_daily_dual template metadata: %+v", dualTpl)
	}

	// 2. Built-in template cannot be deleted
	recDel := httptest.NewRecorder()
	h.ServeHTTP(recDel, httptest.NewRequest(http.MethodDelete, BasePath+"/templates?id=dev_daily_dual", nil))
	if recDel.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting built-in dev_daily_dual, got %d", recDel.Code)
	}

	items := []DigestItem{
		{
			ItemID:      "c1",
			Kind:        "git_commit",
			ProjectKey:  "/home/luwei/workspace/opscore",
			ProjectName: "OpsCore",
			Title:       "feat(auth): support OIDC login",
			Summary:     "提交 abc1234（作者：Alice） · 2 个文件 (+40 / -5)",
			Timestamp:   "2026-11-30T10:00:00Z",
			Meta:        map[string]any{"remote_kind": "wsl", "is_remote": true},
			Selected:    true,
		},
		{
			ItemID:      "w1",
			Kind:        "git_wip",
			ProjectKey:  "/home/luwei/workspace/opscore",
			ProjectName: "OpsCore",
			Title:       "未提交改动 · main（2 个文件）",
			Summary:     "已修改 1 个、未跟踪 1 个 · +18 / -2 行\n涉及文件：pkg/auth.go、docs/notes.md",
			Timestamp:   "2026-11-30T12:00:00Z",
			Meta:        map[string]any{"remote_kind": "wsl", "is_remote": true},
			Selected:    true,
		},
	}

	// 3. Offline prompt_only mode produces dual format with 【总结版】
	bodyOffline, _ := json.Marshal(GenerateRequest{
		From:       "2026-11-30",
		To:         "2026-11-30",
		TemplateID: "dev_daily_dual",
		Items:      items,
		Mode:       "prompt_only",
	})
	recOffline := httptest.NewRecorder()
	h.ServeHTTP(recOffline, httptest.NewRequest(http.MethodPost, BasePath+"/generate", bytes.NewReader(bodyOffline)))
	if recOffline.Code != http.StatusOK {
		t.Fatalf("offline generate failed: %d %s", recOffline.Code, recOffline.Body.String())
	}
	var offlineResp GenerateResponse
	_ = json.Unmarshal(recOffline.Body.Bytes(), &offlineResp)
	if !strings.Contains(offlineResp.Markdown, "## 详细进展") || !strings.Contains(offlineResp.Markdown, "【总结版】") || !strings.Contains(offlineResp.Markdown, "WIP / 未提交") {
		t.Fatalf("unexpected dual offline draft:\n%s", offlineResp.Markdown)
	}

	// 4. LLM mode passes dual system prompt & remote-annotated user prompt
	_ = st.SetPreference(ctx, "services:llm", map[string]string{
		"base_url": mockLLM.URL + "/v1",
		"api_key":  "sk-test",
		"model":    "mock-gpt",
	}, true)
	bodyLLM, _ := json.Marshal(GenerateRequest{
		From:       "2026-11-30",
		To:         "2026-11-30",
		TemplateID: "dev_daily_dual",
		Items:      items,
		Mode:       "llm",
	})
	recLLM := httptest.NewRecorder()
	h.ServeHTTP(recLLM, httptest.NewRequest(http.MethodPost, BasePath+"/generate", bytes.NewReader(bodyLLM)))
	if recLLM.Code != http.StatusOK {
		t.Fatalf("llm generate failed: %d %s", recLLM.Code, recLLM.Body.String())
	}
	if !strings.Contains(capturedSystemPrompt, "【总结版】") || !strings.Contains(capturedSystemPrompt, "WIP / 未提交") {
		t.Fatalf("expected dual template instructions in system prompt, got:\n%s", capturedSystemPrompt)
	}
	if !strings.Contains(capturedUserPrompt, "Git 提交 · WSL") || !strings.Contains(capturedUserPrompt, "WIP / 未提交 · WSL") {
		t.Fatalf("expected remote WSL labels in user prompt, got:\n%s", capturedUserPrompt)
	}
}
