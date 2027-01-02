package git

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

const (
	defaultSyncRemote       = "origin"
	maxManagedNameLen       = 48
	remoteGitExecScript     = `dir=$1; shift; GIT_TERMINAL_PROMPT=0 exec git -C "$dir" "$@"`
	syncBatchSepToken       = "\x1e__ASTRORDER_SYNC_SEP__\x1e"
	remoteSyncInspectScript = `dir=$1; remote=$2; req_branch=$3
sep=$(printf '\036__ASTRORDER_SYNC_SEP__\036')
export GIT_TERMINAL_PROMPT=0
git -C "$dir" status --porcelain=v1 -z --untracked-files=all
status_rc=$?
printf '%sSTATUS_RC=%d\n' "$sep" "$status_rc"
if [ "$status_rc" -ne 0 ]; then exit 0; fi
branch=$(git -C "$dir" symbolic-ref --quiet --short HEAD 2>/dev/null)
branch_rc=$?
head_sha=$(git -C "$dir" rev-parse --verify HEAD 2>/dev/null)
head_rc=$?
remote_url=$(git -C "$dir" remote get-url "$remote" 2>/dev/null)
remote_rc=$?
printf 'BRANCH_RC=%d\nBRANCH=%s\nHEAD_RC=%d\nHEAD=%s\nREMOTE_RC=%d\nREMOTE_URL=%s\n' "$branch_rc" "$branch" "$head_rc" "$head_sha" "$remote_rc" "$remote_url"
if [ "$remote_rc" -ne 0 ] || [ -z "$remote_url" ]; then exit 0; fi
target_branch="$req_branch"
if [ -z "$target_branch" ]; then target_branch="$branch"; fi
if [ "$branch_rc" -ne 0 ] || [ -z "$target_branch" ]; then exit 0; fi
remote_ref="$remote/$target_branch"
remote_sha=$(git -C "$dir" rev-parse --verify "${remote_ref}^{commit}" 2>/dev/null)
remote_sha_rc=$?
printf 'REMOTE_SHA_RC=%d\nREMOTE_SHA=%s\n' "$remote_sha_rc" "$remote_sha"
if [ "$remote_sha_rc" -ne 0 ] || [ -z "$head_sha" ]; then exit 0; fi
ab=$(git -C "$dir" rev-list --left-right --count "${remote_ref}...HEAD" 2>/dev/null)
ab_rc=$?
printf 'AB_RC=%d\nAB=%s\n' "$ab_rc" "$ab"
if [ "$ab_rc" -ne 0 ]; then exit 0; fi
set -- $ab
behind=$1
printf '%s' "$sep"
if [ -n "$behind" ] && [ "$behind" -gt 0 ] 2>/dev/null; then
  git -C "$dir" diff --name-only -z --no-renames "HEAD...${remote_ref}"
  diff_rc=$?
  printf '%sDIFF_RC=%d\n' "$sep" "$diff_rc"
else
  printf '%sDIFF_RC=0\n' "$sep"
fi`
	syncStatusCacheTTL           = 15 * time.Second
	syncStatusStaleTTL           = 2 * time.Minute
	syncStatusFetchCacheTTL      = 30 * time.Second
	syncStatusFetchStaleTTL      = 3 * time.Minute
	nonStrictFetchTimeout        = 8 * time.Second
)

var (
	safeRemoteNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	reservedManagedNames  = map[string]struct{}{
		"head": {},
		"con":  {},
		"prn":  {},
		"aux":  {},
		"nul":  {},
	}
)

type managedWorktreeCreateRequest struct {
	Workspace    string   `json:"workspace"`
	SessionID    string   `json:"session_id"`
	ConnectionID string   `json:"connection_id"`
	Name         string   `json:"name"`
	Branch       string   `json:"branch"`
	BaseBranch   string   `json:"base_branch"`
	BaseRef      string   `json:"base_ref"`
	CopyFiles    []string `json:"copy_files"`
}

type managedWorktreeResponse struct {
	Path          string   `json:"path"`
	Branch        string   `json:"branch"`
	BaseBranch    string   `json:"base_branch"`
	MainWorkspace string   `json:"main_workspace"`
	Head          string   `json:"head,omitempty"`
	Created       bool     `json:"created"`
	CopiedFiles   []string `json:"copied_files,omitempty"`
	SkippedFiles  []string `json:"skipped_files,omitempty"`
}

type managedWorktreeDeleteRequest struct {
	Workspace    string `json:"workspace"`
	SessionID    string `json:"session_id"`
	ConnectionID string `json:"connection_id"`
	TargetPath   string `json:"target_path"`
	Path         string `json:"path"`
	Name         string `json:"name"`
	Force        bool   `json:"force"`
	DeleteBranch bool   `json:"delete_branch"`
}

type syncStatusResponse struct {
	MainWorkspace  string   `json:"main_workspace"`
	Branch         string   `json:"branch"`
	Remote         string   `json:"remote"`
	RemoteRef      string   `json:"remote_ref"`
	HasRemote      bool     `json:"has_remote"`
	BehindCount    int      `json:"behind_count"`
	AheadCount     int      `json:"ahead_count"`
	DirtyCount     int      `json:"dirty_count"`
	DirtyFiles     []string `json:"dirty_files"`
	CurrentSHA     string   `json:"current_sha"`
	RemoteSHA      string   `json:"remote_sha"`
	CanFastForward bool     `json:"can_fast_forward"`
	RequiresStash  bool     `json:"requires_stash"`
	UpToDate       bool     `json:"up_to_date"`
	Diverged       bool     `json:"diverged"`
	DetachedHead   bool     `json:"detached_head"`
	IncomingFiles  []string `json:"incoming_files"`
	ConflictFiles  []string `json:"conflict_files"`
	FetchWarning   string   `json:"fetch_warning,omitempty"`
}

type syncMainRequest struct {
	Workspace     string `json:"workspace"`
	SessionID     string `json:"session_id"`
	ConnectionID  string `json:"connection_id"`
	Branch        string `json:"branch"`
	Remote        string `json:"remote"`
	DryRun        bool   `json:"dry_run"`
	PreserveDirty bool   `json:"preserve_dirty"`
}

type syncMainResponse struct {
	Status         string   `json:"status"`
	Synced         bool     `json:"synced"`
	DryRun         bool     `json:"dry_run"`
	MainWorkspace  string   `json:"main_workspace"`
	Branch         string   `json:"branch"`
	Remote         string   `json:"remote"`
	RemoteRef      string   `json:"remote_ref"`
	BeforeSHA      string   `json:"before_sha"`
	AfterSHA       string   `json:"after_sha"`
	RemoteSHA      string   `json:"remote_sha"`
	CommitCount    int      `json:"commit_count"`
	BehindCount    int      `json:"behind_count"`
	AheadCount     int      `json:"ahead_count"`
	DirtyCount     int      `json:"dirty_count"`
	DirtyFiles     []string `json:"dirty_files"`
	IncomingFiles  []string `json:"incoming_files"`
	ConflictFiles  []string `json:"conflict_files"`
	CanFastForward bool     `json:"can_fast_forward"`
	RequiresStash  bool     `json:"requires_stash"`
	Stashed        bool     `json:"stashed"`
	StashRestored  bool     `json:"stash_restored"`
	Message        string   `json:"message"`
	Detail         string   `json:"detail,omitempty"`
}

type mainSyncState struct {
	mainWorkspace  string
	currentBranch  string
	targetBranch   string
	remote         string
	remoteRef      string
	hasRemote      bool
	detachedHead   bool
	branchMismatch bool
	remoteMissing  bool
	currentSHA     string
	remoteSHA      string
	behindCount    int
	aheadCount     int
	dirtyFiles     []string
	incomingFiles  []string
	conflictFiles  []string
	canFastForward bool
	requiresStash  bool
	upToDate       bool
	diverged       bool
	fetchWarning   string
}

func (h *Handler) lockWorkspaceSync(connectionID, mainRoot string) func() {
	key := connectionID + "\x00" + normalizeShadowPath(mainRoot)
	if !isPOSIXShadowPath(mainRoot) {
		key = connectionID + "\x00" + strings.ToLower(normalizeShadowPath(mainRoot))
	}
	actual, _ := h.syncLocks.LoadOrStore(key, &sync.Mutex{})
	mu := actual.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func sanitizeManagedWorktreeName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "wt/") {
		trimmed = trimmed[3:]
		lower = lower[3:]
	}
	var b strings.Builder
	b.Grow(len(lower))
	lastDash := false
	for _, r := range lower {
		isSafe := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-'
		if isSafe {
			if r == '-' {
				if !lastDash {
					b.WriteByte('-')
					lastDash = true
				}
			} else {
				b.WriteRune(r)
				lastDash = false
			}
			continue
		}
		if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := b.String()
	for strings.Contains(out, "..") {
		out = strings.ReplaceAll(out, "..", "-")
	}
	for strings.Contains(out, "--") {
		out = strings.ReplaceAll(out, "--", "-")
	}
	out = strings.Trim(out, "-._")
	if len(out) > maxManagedNameLen {
		out = strings.Trim(out[:maxManagedNameLen], "-._")
	}
	if out == "" {
		return ""
	}
	if _, reserved := reservedManagedNames[out]; reserved {
		out += "-wt"
	}
	return out
}

func cleanCrossPlatformSlashPath(raw string) (cleaned string, isPOSIX bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsRune(trimmed, 0) {
		return "", false
	}
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		return path.Clean(strings.ReplaceAll(trimmed, "\\", "/")), true
	}
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(slashed, "//") {
		// Preserve UNC prefix `//server/share/...` while cleaning `..` segments safely.
		rest := strings.TrimLeft(slashed, "/")
		if rest == "" {
			return "", false
		}
		cleanedRest := path.Clean("/" + rest)
		return "/" + cleanedRest, false
	}
	// Windows drive path (e.g. C:/repo/.worktrees/../outside) -> clean relative segments
	// anchored at the drive root so `..` cannot escape above `C:/`.
	if len(slashed) >= 2 && slashed[1] == ':' {
		drive := strings.ToLower(slashed[:2])
		tail := slashed[2:]
		if !strings.HasPrefix(tail, "/") {
			tail = "/" + tail
		}
		return drive + path.Clean(tail), false
	}
	return path.Clean(slashed), false
}

func isWithinManagedWorktreesDir(targetPath, insideBase string) bool {
	nt, ntPOSIX := cleanCrossPlatformSlashPath(targetPath)
	nb, nbPOSIX := cleanCrossPlatformSlashPath(insideBase)
	if nt == "" || nb == "" || ntPOSIX != nbPOSIX {
		return false
	}
	if ntPOSIX {
		if nt == nb {
			return false
		}
		prefix := strings.TrimRight(nb, "/") + "/"
		return strings.HasPrefix(nt, prefix)
	}
	ntLower := strings.ToLower(nt)
	nbLower := strings.ToLower(nb)
	if ntLower == nbLower {
		return false
	}
	prefix := strings.TrimRight(nbLower, "/") + "/"
	return strings.HasPrefix(ntLower, prefix)
}

func validateRemoteName(raw string) (string, error) {
	remote := strings.TrimSpace(raw)
	if remote == "" {
		return defaultSyncRemote, nil
	}
	if !safeRemoteNamePattern.MatchString(remote) || strings.HasPrefix(remote, "-") {
		return "", &targetfs.Error{Status: 400, Code: "invalid_remote", Detail: fmt.Sprintf("远程仓库名称 %q 不合法", remote)}
	}
	return remote, nil
}

func validateBranchInput(raw string) (string, error) {
	branch := strings.TrimSpace(raw)
	if branch == "" {
		return "", nil
	}
	if strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\r\n\x00~^:?*[\\") || strings.Contains(branch, "..") {
		return "", &targetfs.Error{Status: 400, Code: "invalid_branch", Detail: fmt.Sprintf("分支名称 %q 不合法", branch)}
	}
	return branch, nil
}

func (h *Handler) fetchWorktreeListWire(ctx context.Context, resolved targetfs.Resolved) (targetfs.WorktreeListWire, error) {
	res, err := runGit(ctx, resolved, targetfs.GitRequest{
		Operation:       targetfs.GitWorktreeList,
		Workspace:       resolved.Workspace,
		IncludeStatuses: false,
	})
	if err != nil {
		return targetfs.WorktreeListWire{}, err
	}
	var listed targetfs.WorktreeListWire
	if err := json.Unmarshal(res.Stdout, &listed); err != nil {
		return targetfs.WorktreeListWire{}, &targetfs.Error{Status: 502, Code: "invalid_worktree_list", Detail: "无法解析 Git Worktree 列表", Err: err}
	}
	if !listed.IsGitRepo {
		return targetfs.WorktreeListWire{}, &targetfs.Error{Status: 422, Code: "not_a_git_repo", Detail: "当前工作区不是 Git 仓库"}
	}
	return listed, nil
}

func (h *Handler) createManagedWorktree(response http.ResponseWriter, request *http.Request) error {
	var body managedWorktreeCreateRequest
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	listed, err := h.fetchWorktreeListWire(request.Context(), resolved)
	if err != nil {
		return err
	}

	mainRoot := strings.TrimSpace(listed.MainWorkspace)
	if mainRoot == "" {
		mainRoot = strings.TrimSpace(listed.Workspace)
	}
	insideBase := strings.TrimSpace(listed.DefaultInsideBase)
	if insideBase == "" {
		insideBase = joinShadowPath(mainRoot, ".worktrees")
	}

	baseBranch := strings.TrimSpace(body.BaseBranch)
	if baseBranch == "" {
		baseBranch = strings.TrimSpace(body.BaseRef)
	}
	if baseBranch == "" {
		baseBranch = strings.TrimSpace(listed.DefaultBranch)
	}
	if baseBranch == "" {
		baseBranch = strings.TrimSpace(listed.CurrentBranch)
	}

	explicitBranch, err := validateBranchInput(body.Branch)
	if err != nil {
		return err
	}

	sanitizedName := sanitizeManagedWorktreeName(body.Name)
	if sanitizedName == "" && explicitBranch != "" {
		sanitizedName = sanitizeManagedWorktreeName(explicitBranch)
	}
	if sanitizedName == "" && strings.TrimSpace(body.SessionID) != "" {
		sanitizedName = sanitizeManagedWorktreeName("session-" + body.SessionID)
	}
	if sanitizedName == "" {
		sanitizedName = fmt.Sprintf("session-%d", time.Now().UnixMilli())
	}

	branch := explicitBranch
	if branch == "" {
		branch = "wt/" + sanitizedName
	}
	targetPath := joinShadowPath(insideBase, sanitizedName)

	needPrune := false
	for _, wt := range listed.Worktrees {
		matchesPath := sameShadowPath(wt.Path, targetPath)
		matchesBranch := wt.Branch != "" && wt.Branch == branch
		if wt.Prunable {
			if matchesPath || matchesBranch {
				needPrune = true
			}
			continue
		}
		if matchesPath || (matchesBranch && isWithinManagedWorktreesDir(wt.Path, insideBase)) {
			writeJSON(response, http.StatusOK, managedWorktreeResponse{
				Path:          wt.Path,
				Branch:        wt.Branch,
				BaseBranch:    baseBranch,
				MainWorkspace: mainRoot,
				Head:          wt.Head,
				Created:       false,
			})
			return nil
		}
		if matchesBranch {
			return &targetfs.Error{
				Status: 409,
				Code:   "branch_already_used",
				Detail: fmt.Sprintf("分支 %q 已被其他 Worktree（%s）占用", branch, wt.Path),
			}
		}
	}

	if needPrune {
		_, _ = runGit(request.Context(), resolved, targetfs.GitRequest{
			Operation: targetfs.GitWorktreePrune,
			Workspace: resolved.Workspace,
		})
	}

	createBranch := true
	for _, b := range listed.Branches {
		if b.Name == branch && strings.TrimSpace(b.OccupiedByPath) == "" {
			createBranch = false
			break
		}
	}

	copyFiles := body.CopyFiles
	if len(copyFiles) == 0 && listed.RepoConfig != nil && len(listed.RepoConfig.CopyFiles) > 0 {
		copyFiles = listed.RepoConfig.CopyFiles
	}
	if len(copyFiles) == 0 {
		for _, candidate := range listed.CopyableFiles {
			if candidate.Source == "worktreeinclude" {
				copyFiles = append(copyFiles, candidate.Path)
			}
		}
	}

	addRes, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:  targetfs.GitWorktreeAdd,
		Workspace:  resolved.Workspace,
		Branch:     branch,
		BaseBranch: baseBranch,
		Create:     createBranch,
		TargetPath: targetPath,
		Layout:     "inside",
		CopyFiles:  copyFiles,
	})
	if err != nil {
		return err
	}
	var created targetfs.WorktreeAddWire
	if err := json.Unmarshal(addRes.Stdout, &created); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_add", Detail: "无法解析托管 Worktree 创建结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, created.MainWorkspace)
	writeJSON(response, http.StatusOK, managedWorktreeResponse{
		Path:          created.Path,
		Branch:        created.Branch,
		BaseBranch:    baseBranch,
		MainWorkspace: created.MainWorkspace,
		Head:          created.Head,
		Created:       true,
		CopiedFiles:   created.CopiedFiles,
		SkippedFiles:  created.SkippedFiles,
	})
	return nil
}

func (h *Handler) deleteManagedWorktree(response http.ResponseWriter, request *http.Request) error {
	var body managedWorktreeDeleteRequest
	if request.Body != nil {
		raw, readErr := io.ReadAll(io.LimitReader(request.Body, maxJSONBody+1))
		if readErr != nil {
			return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON", Err: readErr}
		}
		if len(raw) > maxJSONBody {
			return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON"}
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&body); err != nil {
				return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON", Err: err}
			}
			var trailing any
			if decoder.Decode(&trailing) != io.EOF {
				return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON"}
			}
		}
	}
	query := request.URL.Query()
	if body.Workspace == "" {
		body.Workspace = query.Get("workspace")
	}
	if body.SessionID == "" {
		body.SessionID = query.Get("session_id")
	}
	if body.ConnectionID == "" {
		body.ConnectionID = query.Get("connection_id")
	}
	if body.TargetPath == "" {
		body.TargetPath = body.Path
	}
	if body.TargetPath == "" {
		body.TargetPath = query.Get("target_path")
	}
	if body.TargetPath == "" {
		body.TargetPath = query.Get("path")
	}
	if body.Name == "" {
		body.Name = query.Get("name")
	}
	if !body.Force && (query.Get("force") == "1" || query.Get("force") == "true") {
		body.Force = true
	}
	if !body.DeleteBranch && (query.Get("delete_branch") == "1" || query.Get("delete_branch") == "true") {
		body.DeleteBranch = true
	}

	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	listed, err := h.fetchWorktreeListWire(request.Context(), resolved)
	if err != nil {
		return err
	}
	mainRoot := strings.TrimSpace(listed.MainWorkspace)
	if mainRoot == "" {
		mainRoot = strings.TrimSpace(listed.Workspace)
	}
	insideBase := strings.TrimSpace(listed.DefaultInsideBase)
	if insideBase == "" {
		insideBase = joinShadowPath(mainRoot, ".worktrees")
	}

	targetPath := strings.TrimSpace(body.TargetPath)
	if targetPath == "" && strings.TrimSpace(body.Name) != "" {
		sanitized := sanitizeManagedWorktreeName(body.Name)
		if sanitized != "" {
			targetPath = joinShadowPath(insideBase, sanitized)
		}
	}
	if targetPath == "" {
		return &targetfs.Error{Status: 400, Code: "target_path_required", Detail: "需要指定要清理的托管 Worktree 路径或名称"}
	}
	if !isWithinManagedWorktreesDir(targetPath, insideBase) {
		return &targetfs.Error{Status: 403, Code: "not_a_managed_worktree", Detail: "只能通过托管接口清理 .worktrees/ 目录下的托管 Worktree"}
	}

	// Guard against symlink escapes on local filesystems before matching against listed.Worktrees.
	if resolved.Kind == "" || resolved.Kind == "local" || resolved.ConnectionID == "" || resolved.ConnectionID == targetfs.LocalConnectionID {
		if info, statErr := os.Lstat(targetPath); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return &targetfs.Error{Status: 403, Code: "not_a_managed_worktree", Detail: "禁止通过符号链接清理托管 Worktree 目录之外的路径"}
		}
	}

	// Match strictly against the canonical worktrees reported by git worktree list,
	// ensuring the canonical path itself resides inside .worktrees/ and is not main.
	var matched *targetfs.WorktreeEntryWire
	for i := range listed.Worktrees {
		wt := &listed.Worktrees[i]
		if sameShadowPath(wt.Path, targetPath) {
			matched = wt
			break
		}
	}
	if matched == nil {
		return &targetfs.Error{Status: 404, Code: "worktree_not_found", Detail: "未在 .worktrees/ 下找到对应的托管 Worktree"}
	}
	if matched.IsMain || !isWithinManagedWorktreesDir(matched.Path, insideBase) {
		return &targetfs.Error{Status: 403, Code: "not_a_managed_worktree", Detail: "只能通过托管接口清理 .worktrees/ 目录下的托管 Worktree"}
	}

	rmRes, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:    targetfs.GitWorktreeRemove,
		Workspace:    resolved.Workspace,
		TargetPath:   matched.Path,
		Force:        body.Force,
		DeleteBranch: body.DeleteBranch,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreeRemoveWire
	if err := json.Unmarshal(rmRes.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_remove", Detail: "无法解析托管 Worktree 清理结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, mainRoot)
	writeJSON(response, http.StatusOK, out)
	return nil
}

func (h *Handler) execRepoGit(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
	if err := ctx.Err(); err != nil {
		return targetfs.GitResult{}, err
	}
	if h.repoGitRunner != nil {
		return h.repoGitRunner(ctx, resolved, repoDir, args...)
	}
	return h.execRepoGitDirect(ctx, resolved, repoDir, args...)
}

func (h *Handler) execRepoGitDirect(ctx context.Context, resolved targetfs.Resolved, repoDir string, args ...string) (targetfs.GitResult, error) {
	if err := ctx.Err(); err != nil {
		return targetfs.GitResult{}, err
	}
	if resolved.Kind == "" || resolved.Kind == "local" || resolved.ConnectionID == "" || resolved.ConnectionID == targetfs.LocalConnectionID {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		configureChildProcess(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return targetfs.GitResult{}, ctxErr
		}
		code := 0
		if err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				return targetfs.GitResult{}, &targetfs.Error{Status: 503, Code: "git_unavailable", Detail: "Git executable is unavailable", Err: err}
			}
			code = exitErr.ExitCode()
		}
		return targetfs.GitResult{
			ExitCode: code,
			Stdout:   stdout.Bytes(),
			Stderr:   stderr.Bytes(),
		}, nil
	}
	shellArgs := make([]string, 0, len(args)+1)
	shellArgs = append(shellArgs, repoDir)
	shellArgs = append(shellArgs, args...)
	shellRes, err := h.options.Resolver.Shell(ctx, resolved.ConnectionID, nil, remoteGitExecScript, shellArgs...)
	if err != nil {
		return targetfs.GitResult{}, err
	}
	return targetfs.GitResult{
		ExitCode: shellRes.ExitCode,
		Stdout:   shellRes.Stdout,
		Stderr:   shellRes.Stderr,
	}, nil
}

func parsePorcelainDirtyPaths(output []byte) []string {
	if len(output) == 0 {
		return []string{}
	}
	fields := bytes.Split(output, []byte{0})
	seen := make(map[string]struct{})
	paths := make([]string, 0)
	addPath := func(raw string) {
		p := strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
		p = strings.TrimPrefix(p, "./")
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	for i := 0; i < len(fields); i++ {
		field := fields[i]
		if len(field) < 4 || field[2] != ' ' {
			continue
		}
		x := field[0]
		addPath(string(field[3:]))
		if x == 'R' || x == 'C' {
			if i+1 < len(fields) && len(fields[i+1]) > 0 {
				addPath(string(fields[i+1]))
				i++
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func parseNullTerminatedPaths(output []byte) []string {
	if len(output) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{})
	paths := make([]string, 0)
	for _, entry := range bytes.Split(output, []byte{0}) {
		p := strings.TrimSpace(strings.ReplaceAll(string(entry), "\\", "/"))
		p = strings.TrimPrefix(p, "./")
		p = strings.TrimSuffix(p, "/")
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

func pathsOverlap(a, b string, caseInsensitive bool) bool {
	if caseInsensitive {
		a = strings.ToLower(a)
		b = strings.ToLower(b)
	}
	if a == b {
		return true
	}
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func findOverlappingPaths(dirtyFiles, incomingFiles []string, caseInsensitive bool) []string {
	if len(dirtyFiles) == 0 || len(incomingFiles) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{})
	conflicts := make([]string, 0)
	for _, dirty := range dirtyFiles {
		for _, incoming := range incomingFiles {
			if pathsOverlap(dirty, incoming, caseInsensitive) {
				if _, dup := seen[dirty]; !dup {
					seen[dirty] = struct{}{}
					conflicts = append(conflicts, dirty)
				}
				break
			}
		}
	}
	sort.Strings(conflicts)
	return conflicts
}

func (h *Handler) gitIdentityPrefixArgs(ctx context.Context, resolved targetfs.Resolved, repoDir string) []string {
	var prefix []string
	if nameRes, err := h.execRepoGit(ctx, resolved, repoDir, "config", "--get", "user.name"); err != nil || nameRes.ExitCode != 0 || strings.TrimSpace(string(nameRes.Stdout)) == "" {
		prefix = append(prefix, "-c", "user.name=Astrorder")
	}
	if emailRes, err := h.execRepoGit(ctx, resolved, repoDir, "config", "--get", "user.email"); err != nil || emailRes.ExitCode != 0 || strings.TrimSpace(string(emailRes.Stdout)) == "" {
		prefix = append(prefix, "-c", "user.email=worktree@astrorder.local")
	}
	return prefix
}

func parseBatchedMainSyncOutput(
	mainRoot string,
	requestedBranch string,
	remote string,
	strictFetch bool,
	stdout []byte,
	stderr []byte,
) (mainSyncState, bool, error) {
	state := mainSyncState{
		mainWorkspace: mainRoot,
		remote:        remote,
		dirtyFiles:    []string{},
		incomingFiles: []string{},
		conflictFiles: []string{},
	}
	parts := bytes.Split(stdout, []byte(syncBatchSepToken))
	if len(parts) < 2 {
		return state, false, nil
	}
	kv := make(map[string]string, 12)
	for _, line := range strings.Split(string(parts[1]), "\n") {
		if k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), "="); ok {
			kv[k] = v
		}
	}
	statusRC, err := strconv.Atoi(strings.TrimSpace(kv["STATUS_RC"]))
	if err != nil {
		return state, false, nil
	}
	if statusRC != 0 {
		return state, true, gitCommandError(targetfs.GitResult{ExitCode: statusRC, Stderr: stderr})
	}
	state.dirtyFiles = parsePorcelainDirtyPaths(parts[0])

	branchRC, err := strconv.Atoi(strings.TrimSpace(kv["BRANCH_RC"]))
	if err != nil {
		return state, false, nil
	}
	if branchRC != 0 {
		state.detachedHead = true
	} else {
		state.currentBranch = strings.TrimSpace(kv["BRANCH"])
	}

	headRC, err := strconv.Atoi(strings.TrimSpace(kv["HEAD_RC"]))
	if err != nil {
		return state, false, nil
	}
	if headRC == 0 {
		state.currentSHA = strings.TrimSpace(kv["HEAD"])
	}

	targetBranch := requestedBranch
	if targetBranch == "" {
		targetBranch = state.currentBranch
	}
	state.targetBranch = targetBranch
	if requestedBranch != "" && !state.detachedHead && requestedBranch != state.currentBranch {
		state.branchMismatch = true
	}
	if targetBranch != "" {
		state.remoteRef = remote + "/" + targetBranch
	}

	remoteRC, err := strconv.Atoi(strings.TrimSpace(kv["REMOTE_RC"]))
	if err != nil {
		return state, false, nil
	}
	state.hasRemote = remoteRC == 0 && strings.TrimSpace(kv["REMOTE_URL"]) != ""
	if !state.hasRemote {
		if strictFetch {
			return state, true, &targetfs.Error{Status: 422, Code: "remote_not_found", Detail: fmt.Sprintf("未配置远程仓库 %q，无法同步主工作区", remote)}
		}
		return state, true, nil
	}
	if state.detachedHead || targetBranch == "" {
		return state, true, nil
	}

	remoteSHARC, err := strconv.Atoi(strings.TrimSpace(kv["REMOTE_SHA_RC"]))
	if err != nil {
		return state, false, nil
	}
	if remoteSHARC != 0 {
		state.remoteMissing = true
		return state, true, nil
	}
	state.remoteSHA = strings.TrimSpace(kv["REMOTE_SHA"])
	if state.currentSHA == "" {
		return state, true, nil
	}

	abRC, err := strconv.Atoi(strings.TrimSpace(kv["AB_RC"]))
	if err != nil {
		return state, false, nil
	}
	if abRC != 0 {
		return state, true, gitCommandError(targetfs.GitResult{ExitCode: abRC, Stderr: stderr})
	}
	state.behindCount, state.aheadCount = parseAheadBehind([]byte(kv["AB"]))
	state.diverged = state.aheadCount > 0 && state.behindCount > 0

	if state.behindCount > 0 && len(parts) >= 4 {
		diffRC := 0
		for _, line := range strings.Split(string(parts[3]), "\n") {
			if k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), "="); ok && k == "DIFF_RC" {
				if parsed, parseErr := strconv.Atoi(strings.TrimSpace(v)); parseErr == nil {
					diffRC = parsed
				}
			}
		}
		if diffRC == 0 {
			state.incomingFiles = parseNullTerminatedPaths(parts[2])
		}
		state.conflictFiles = findOverlappingPaths(state.dirtyFiles, state.incomingFiles, !isPOSIXShadowPath(mainRoot))
	}

	state.upToDate = !state.branchMismatch && state.behindCount == 0 && state.aheadCount == 0
	state.canFastForward = !state.detachedHead && !state.branchMismatch && !state.remoteMissing && state.behindCount > 0 && state.aheadCount == 0 && len(state.conflictFiles) == 0
	state.requiresStash = state.canFastForward && len(state.dirtyFiles) > 0
	return state, true, nil
}

func (h *Handler) inspectMainSyncState(
	ctx context.Context,
	resolved targetfs.Resolved,
	mainRoot string,
	requestedBranch string,
	remote string,
	doFetch bool,
	strictFetch bool,
) (mainSyncState, error) {
	isRemote := resolved.Kind != "" && resolved.Kind != "local" && resolved.ConnectionID != "" && resolved.ConnectionID != targetfs.LocalConnectionID
	if !doFetch && isRemote && h.repoGitRunner == nil && h.options.Resolver != nil {
		shellRes, shellErr := h.options.Resolver.Shell(ctx, resolved.ConnectionID, nil, remoteSyncInspectScript, mainRoot, remote, requestedBranch)
		if shellErr == nil && shellRes.ExitCode == 0 {
			if state, parsed, parseErr := parseBatchedMainSyncOutput(mainRoot, requestedBranch, remote, strictFetch, shellRes.Stdout, shellRes.Stderr); parsed {
				return state, parseErr
			}
		}
	}

	state := mainSyncState{
		mainWorkspace: mainRoot,
		remote:        remote,
		dirtyFiles:    []string{},
		incomingFiles: []string{},
		conflictFiles: []string{},
	}

	// 1-3. Run the four independent read-only checks in parallel to cut SSH/git latency 3-4x.
	var (
		statusRes    targetfs.GitResult
		statusErr    error
		branchRes    targetfs.GitResult
		branchErr    error
		headRes      targetfs.GitResult
		headErr      error
		remoteURLRes targetfs.GitResult
		remoteURLErr error
	)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		statusRes, statusErr = h.execRepoGit(ctx, resolved, mainRoot, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	}()
	go func() {
		defer wg.Done()
		branchRes, branchErr = h.execRepoGit(ctx, resolved, mainRoot, "symbolic-ref", "--quiet", "--short", "HEAD")
	}()
	go func() {
		defer wg.Done()
		headRes, headErr = h.execRepoGit(ctx, resolved, mainRoot, "rev-parse", "--verify", "HEAD")
	}()
	go func() {
		defer wg.Done()
		remoteURLRes, remoteURLErr = h.execRepoGit(ctx, resolved, mainRoot, "remote", "get-url", remote)
	}()
	wg.Wait()

	if statusErr != nil {
		return state, statusErr
	}
	if statusRes.ExitCode != 0 {
		return state, gitCommandError(statusRes)
	}
	state.dirtyFiles = parsePorcelainDirtyPaths(statusRes.Stdout)

	if branchErr != nil {
		return state, branchErr
	}
	if branchRes.ExitCode != 0 {
		state.detachedHead = true
	} else {
		state.currentBranch = strings.TrimSpace(string(branchRes.Stdout))
	}

	if headErr != nil {
		return state, headErr
	}
	if headRes.ExitCode == 0 {
		state.currentSHA = strings.TrimSpace(string(headRes.Stdout))
	}

	targetBranch := requestedBranch
	if targetBranch == "" {
		targetBranch = state.currentBranch
	}
	state.targetBranch = targetBranch
	if requestedBranch != "" && !state.detachedHead && requestedBranch != state.currentBranch {
		state.branchMismatch = true
	}
	if targetBranch != "" {
		state.remoteRef = remote + "/" + targetBranch
	}

	if remoteURLErr != nil {
		return state, remoteURLErr
	}
	state.hasRemote = remoteURLRes.ExitCode == 0 && strings.TrimSpace(string(remoteURLRes.Stdout)) != ""
	if !state.hasRemote {
		if strictFetch {
			return state, &targetfs.Error{Status: 422, Code: "remote_not_found", Detail: fmt.Sprintf("未配置远程仓库 %q，无法同步主工作区", remote)}
		}
		return state, nil
	}

	// 4. Fetch remote if requested. Non-strict status probes use a short fetch timeout
	// so slow SSH/remote networks degrade into fetch_warning instead of HTTP 504.
	if doFetch {
		fetchCtx := ctx
		var cancelFetch context.CancelFunc
		if !strictFetch {
			fetchCtx, cancelFetch = context.WithTimeout(ctx, nonStrictFetchTimeout)
		}
		fetchRes, fetchErr := h.execRepoGit(fetchCtx, resolved, mainRoot, "fetch", remote)
		if cancelFetch != nil {
			cancelFetch()
		}
		if fetchErr != nil {
			if strictFetch {
				return state, fetchErr
			}
			if errors.Is(fetchErr, context.DeadlineExceeded) {
				state.fetchWarning = fmt.Sprintf("拉取远程仓库 %s 超时，已展示本地跟踪分支状态", remote)
			} else {
				state.fetchWarning = fetchErr.Error()
			}
		} else if fetchRes.ExitCode != 0 {
			detail := strings.TrimSpace(string(fetchRes.Stderr))
			if detail == "" {
				detail = strings.TrimSpace(string(fetchRes.Stdout))
			}
			if detail == "" {
				detail = fmt.Sprintf("git fetch %s 失败（退出码 %d）", remote, fetchRes.ExitCode)
			}
			if strictFetch {
				return state, &targetfs.Error{Status: 502, Code: "git_fetch_failed", Detail: "拉取远程更新失败：" + detail}
			}
			state.fetchWarning = detail
		}
	}

	if state.detachedHead || targetBranch == "" {
		return state, nil
	}

	// 5. Inspect remote tracking ref.
	remoteSHARes, err := h.execRepoGit(ctx, resolved, mainRoot, "rev-parse", "--verify", state.remoteRef+"^{commit}")
	if err != nil {
		return state, err
	}
	if remoteSHARes.ExitCode != 0 {
		state.remoteMissing = true
		return state, nil
	}
	state.remoteSHA = strings.TrimSpace(string(remoteSHARes.Stdout))

	if state.currentSHA == "" {
		return state, nil
	}

	// 6. Compute behind / ahead commit counts.
	abRes, err := h.execRepoGit(ctx, resolved, mainRoot, "rev-list", "--left-right", "--count", state.remoteRef+"...HEAD")
	if err != nil {
		return state, err
	}
	if abRes.ExitCode != 0 {
		return state, gitCommandError(abRes)
	}
	state.behindCount, state.aheadCount = parseAheadBehind(abRes.Stdout)
	state.diverged = state.aheadCount > 0 && state.behindCount > 0

	// 7. Compute incoming changed files and check overlap against dirty working tree files.
	if state.behindCount > 0 {
		diffRes, diffErr := h.execRepoGit(ctx, resolved, mainRoot, "diff", "--name-only", "-z", "--no-renames", "HEAD..."+state.remoteRef)
		if diffErr != nil {
			return state, diffErr
		}
		if diffRes.ExitCode == 0 {
			state.incomingFiles = parseNullTerminatedPaths(diffRes.Stdout)
		}
		state.conflictFiles = findOverlappingPaths(state.dirtyFiles, state.incomingFiles, !isPOSIXShadowPath(mainRoot))
	}

	state.upToDate = !state.branchMismatch && state.behindCount == 0 && state.aheadCount == 0
	state.canFastForward = !state.detachedHead && !state.branchMismatch && !state.remoteMissing && state.behindCount > 0 && state.aheadCount == 0 && len(state.conflictFiles) == 0
	state.requiresStash = state.canFastForward && len(state.dirtyFiles) > 0
	return state, nil
}

func (h *Handler) syncMainStatus(response http.ResponseWriter, request *http.Request) error {
	query := request.URL.Query()
	resolved, err := h.resolve(request, query.Get("workspace"), query.Get("session_id"), query.Get("connection_id"))
	if err != nil {
		return err
	}
	remote, err := validateRemoteName(query.Get("remote"))
	if err != nil {
		return err
	}
	requestedBranch, err := validateBranchInput(query.Get("branch"))
	if err != nil {
		return err
	}
	doFetch := query.Get("fetch") == "1" || query.Get("fetch") == "true"
	bypassCache := query.Get("refresh") == "1" || query.Get("refresh") == "true"
	freshTTL := syncStatusCacheTTL
	staleTTL := syncStatusStaleTTL
	if doFetch {
		freshTTL = syncStatusFetchCacheTTL
		staleTTL = syncStatusFetchStaleTTL
	}
	cacheKey := "sync-status\x00" + resolved.ConnectionID + "\x00" + resolved.Workspace + "\x00" + remote + "\x00" + requestedBranch + "\x00" + strconv.FormatBool(doFetch)

	payload, err := h.cachedSingleflightSWR(
		request.Context(),
		resolved.ConnectionID,
		cacheKey,
		freshTTL,
		staleTTL,
		bypassCache,
		func(ctx context.Context) (any, error) {
			listed, listErr := h.fetchWorktreeListWire(ctx, resolved)
			if listErr != nil {
				return nil, listErr
			}
			mainRoot := strings.TrimSpace(listed.MainWorkspace)
			if mainRoot == "" {
				mainRoot = strings.TrimSpace(listed.Workspace)
			}
			state, stateErr := h.inspectMainSyncState(ctx, resolved, mainRoot, requestedBranch, remote, doFetch, false)
			if stateErr != nil {
				return nil, stateErr
			}
			return syncStatusResponse{
				MainWorkspace:  state.mainWorkspace,
				Branch:         state.targetBranch,
				Remote:         state.remote,
				RemoteRef:      state.remoteRef,
				HasRemote:      state.hasRemote,
				BehindCount:    state.behindCount,
				AheadCount:     state.aheadCount,
				DirtyCount:     len(state.dirtyFiles),
				DirtyFiles:     state.dirtyFiles,
				CurrentSHA:     state.currentSHA,
				RemoteSHA:      state.remoteSHA,
				CanFastForward: state.canFastForward,
				RequiresStash:  state.requiresStash,
				UpToDate:       state.upToDate,
				Diverged:       state.diverged,
				DetachedHead:   state.detachedHead,
				IncomingFiles:  state.incomingFiles,
				ConflictFiles:  state.conflictFiles,
				FetchWarning:   state.fetchWarning,
			}, nil
		},
	)
	if err != nil {
		return err
	}
	writeRawJSON(response, http.StatusOK, payload)
	return nil
}

func buildSyncResponseFromState(state mainSyncState, dryRun bool) syncMainResponse {
	return syncMainResponse{
		DryRun:         dryRun,
		MainWorkspace:  state.mainWorkspace,
		Branch:         state.targetBranch,
		Remote:         state.remote,
		RemoteRef:      state.remoteRef,
		BeforeSHA:      state.currentSHA,
		AfterSHA:       state.currentSHA,
		RemoteSHA:      state.remoteSHA,
		CommitCount:    0,
		BehindCount:    state.behindCount,
		AheadCount:     state.aheadCount,
		DirtyCount:     len(state.dirtyFiles),
		DirtyFiles:     state.dirtyFiles,
		IncomingFiles:  state.incomingFiles,
		ConflictFiles:  state.conflictFiles,
		CanFastForward: state.canFastForward,
		RequiresStash:  state.requiresStash,
	}
}

func formatConflictSample(files []string) string {
	if len(files) == 0 {
		return ""
	}
	if len(files) <= 3 {
		return strings.Join(files, ", ")
	}
	return strings.Join(files[:3], ", ") + fmt.Sprintf(" 等 %d 个文件", len(files))
}

func (h *Handler) currentStashRef(ctx context.Context, resolved targetfs.Resolved, repoDir string) string {
	res, err := h.execRepoGit(ctx, resolved, repoDir, "rev-parse", "--verify", "--quiet", "refs/stash")
	if err != nil || res.ExitCode != 0 {
		return ""
	}
	return strings.TrimSpace(string(res.Stdout))
}

func (h *Handler) syncMainWorkspace(response http.ResponseWriter, request *http.Request) error {
	var body syncMainRequest
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	remote, err := validateRemoteName(body.Remote)
	if err != nil {
		return err
	}
	requestedBranch, err := validateBranchInput(body.Branch)
	if err != nil {
		return err
	}
	listed, err := h.fetchWorktreeListWire(request.Context(), resolved)
	if err != nil {
		return err
	}
	mainRoot := strings.TrimSpace(listed.MainWorkspace)
	if mainRoot == "" {
		mainRoot = strings.TrimSpace(listed.Workspace)
	}

	if !body.DryRun {
		unlock := h.lockWorkspaceSync(resolved.ConnectionID, mainRoot)
		defer unlock()
	}

	state, err := h.inspectMainSyncState(request.Context(), resolved, mainRoot, requestedBranch, remote, true, true)
	if err != nil {
		return err
	}

	out := buildSyncResponseFromState(state, body.DryRun)
	writeBlocked := func(httpCode int, status, msg string) {
		out.Status = status
		out.Synced = false
		out.Message = msg
		if body.DryRun {
			writeJSON(response, http.StatusOK, out)
			return
		}
		out.Detail = msg
		writeJSON(response, httpCode, out)
	}

	if state.detachedHead {
		writeBlocked(http.StatusConflict, "blocked", "主工作区处于游离 HEAD 状态，请先切换到本地分支后再同步。")
		return nil
	}
	if state.branchMismatch {
		writeBlocked(http.StatusConflict, "blocked", fmt.Sprintf("主工作区当前分支为 %s，与目标分支 %s 不一致；请先切换主工作区分支。", state.currentBranch, state.targetBranch))
		return nil
	}
	if state.remoteMissing {
		writeBlocked(http.StatusNotFound, "blocked", fmt.Sprintf("远程分支 %s 不存在，无法同步主工作区。", state.remoteRef))
		return nil
	}
	if state.upToDate {
		out.Status = "up_to_date"
		out.Synced = false
		out.Message = fmt.Sprintf("主工作区（%s）已与 %s 同步，无需更新。", state.targetBranch, state.remoteRef)
		writeJSON(response, http.StatusOK, out)
		return nil
	}
	if state.aheadCount > 0 {
		msg := fmt.Sprintf("主工作区领先 %s %d 个提交，无需向后快进。", state.remoteRef, state.aheadCount)
		if state.behindCount > 0 {
			msg = fmt.Sprintf("主工作区与 %s 已分叉（本地领先 %d / 落后 %d 个提交），无法安全 fast-forward，请手动 rebase 或合并。", state.remoteRef, state.aheadCount, state.behindCount)
		}
		writeBlocked(http.StatusConflict, "blocked", msg)
		return nil
	}

	// Now behindCount > 0 && aheadCount == 0.
	if len(state.dirtyFiles) > 0 && len(state.conflictFiles) > 0 {
		msg := fmt.Sprintf(
			"主工作区有 %d 个未提交文件与远程更新（HEAD..%s）冲突（%s），已中止同步以保护本地改动；请先提交或手动处理冲突文件。",
			len(state.conflictFiles),
			state.remoteRef,
			formatConflictSample(state.conflictFiles),
		)
		writeBlocked(http.StatusConflict, "conflicted", msg)
		return nil
	}

	if body.DryRun {
		out.Status = "dry_run"
		out.AfterSHA = state.remoteSHA
		out.CommitCount = state.behindCount
		if len(state.dirtyFiles) == 0 {
			out.Message = fmt.Sprintf("主工作区干净，可安全 fast-forward %d 个提交至 %s。", state.behindCount, state.remoteRef)
		} else {
			out.Message = fmt.Sprintf("主工作区有 %d 个未提交改动，与 %s 的 %d 个新提交无文件重叠；启用保留未提交改动后将通过临时 Stash 安全快进并恢复。", len(state.dirtyFiles), state.remoteRef, state.behindCount)
		}
		writeJSON(response, http.StatusOK, out)
		return nil
	}

	// Non-dry-run with dirty non-overlapping working tree requires explicit preserve_dirty opt-in.
	if len(state.dirtyFiles) > 0 && !body.PreserveDirty {
		msg := fmt.Sprintf(
			"主工作区存在 %d 个未提交改动（与 %s 无文件冲突）；为防止误操作，请勾选「保留未提交改动」后重试，或先提交本地改动。",
			len(state.dirtyFiles),
			state.remoteRef,
		)
		writeBlocked(http.StatusConflict, "blocked", msg)
		return nil
	}

	ctx := request.Context()
	createdStash := false
	afterStashSHA := ""

	if len(state.dirtyFiles) > 0 && body.PreserveDirty {
		beforeStashSHA := h.currentStashRef(ctx, resolved, mainRoot)
		identityArgs := h.gitIdentityPrefixArgs(ctx, resolved, mainRoot)
		stashMsg := "astrorder-sync-main-" + strconv.FormatInt(time.Now().UnixMilli(), 10)
		stashArgs := append(append([]string{}, identityArgs...), "stash", "push", "-u", "-m", stashMsg)
		stashRes, stashErr := h.execRepoGit(ctx, resolved, mainRoot, stashArgs...)
		if stashErr != nil {
			return stashErr
		}
		if stashRes.ExitCode != 0 {
			detail := strings.TrimSpace(string(stashRes.Stderr))
			if detail == "" {
				detail = strings.TrimSpace(string(stashRes.Stdout))
			}
			writeBlocked(http.StatusConflict, "blocked", "暂存主工作区未提交改动失败，已中止同步："+detail)
			return nil
		}
		afterStashSHA = h.currentStashRef(ctx, resolved, mainRoot)
		createdStash = afterStashSHA != "" && afterStashSHA != beforeStashSHA
		out.Stashed = createdStash
	}

	mergeRes, mergeErr := h.execRepoGit(ctx, resolved, mainRoot, "merge", "--ff-only", state.remoteRef)
	if mergeErr != nil {
		if createdStash {
			out.StashRestored, _ = h.restoreStashAfterFailure(ctx, resolved, mainRoot, state.currentSHA, afterStashSHA)
		}
		return mergeErr
	}
	if mergeRes.ExitCode != 0 {
		detail := strings.TrimSpace(string(mergeRes.Stderr))
		if detail == "" {
			detail = strings.TrimSpace(string(mergeRes.Stdout))
		}
		if createdStash {
			out.StashRestored, _ = h.restoreStashAfterFailure(ctx, resolved, mainRoot, state.currentSHA, afterStashSHA)
			if out.StashRestored {
				writeBlocked(http.StatusConflict, "blocked", "快进同步失败，已自动恢复暂存的本地改动："+detail)
			} else {
				writeBlocked(http.StatusConflict, "blocked", "快进同步失败且临时 Stash 仍保留在 git stash 列表中，请检查 git stash list："+detail)
			}
			return nil
		}
		writeBlocked(http.StatusConflict, "blocked", "主工作区 fast-forward 失败："+detail)
		return nil
	}

	if createdStash {
		popRes, popErr := h.execRepoGit(ctx, resolved, mainRoot, "stash", "pop", "--index")
		if popErr != nil || popRes.ExitCode != 0 {
			// Roll back HEAD to BeforeSHA only if the stash entry is still safely preserved.
			restored, actualHead := h.restoreStashAfterFailure(ctx, resolved, mainRoot, state.currentSHA, afterStashSHA)
			out.StashRestored = restored
			if actualHead != "" {
				out.AfterSHA = actualHead
			} else if restored {
				out.AfterSHA = state.currentSHA
			} else {
				out.AfterSHA = state.remoteSHA
			}
			if restored {
				writeBlocked(http.StatusConflict, "conflicted", "恢复未提交改动时发生冲突，已将主工作区回滚至同步前提交并恢复本地改动，请先提交后再同步。")
			} else {
				writeBlocked(http.StatusConflict, "conflicted", "快进后恢复临时 Stash 失败；改动仍保留在 git stash 中，请手动执行 git stash list 检查恢复。")
			}
			return nil
		}
		out.StashRestored = true
	}

	afterSHA := state.remoteSHA
	if headRes, headErr := h.execRepoGit(ctx, resolved, mainRoot, "rev-parse", "--verify", "HEAD"); headErr == nil && headRes.ExitCode == 0 {
		if trimmed := strings.TrimSpace(string(headRes.Stdout)); trimmed != "" {
			afterSHA = trimmed
		}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)

	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, mainRoot)

	out.Status = "synced"
	out.Synced = true
	out.AfterSHA = afterSHA
	out.CommitCount = state.behindCount
	if createdStash {
		out.Message = fmt.Sprintf("主工作区（%s）已通过临时 Stash 安全快进 %d 个提交，并已恢复 %d 个未提交改动。", state.targetBranch, state.behindCount, len(state.dirtyFiles))
	} else {
		out.Message = fmt.Sprintf("主工作区（%s）已安全快进 %d 个提交至 %s。", state.targetBranch, state.behindCount, state.remoteRef)
	}
	writeJSON(response, http.StatusOK, out)
	return nil
}

// restoreStashAfterFailure restores the stash created by syncMainWorkspace using a
// non-canceled bounded context so client disconnect/timeout cannot abort rollback.
// If resetToSHA is non-empty, it first verifies refs/stash still matches expectedStashSHA
// before resetting HEAD back to resetToSHA and re-applying the stash so local edits are never lost.
// Returns (stashRestored, actualHeadSHA).
func (h *Handler) restoreStashAfterFailure(
	ctx context.Context,
	resolved targetfs.Resolved,
	repoDir string,
	resetToSHA string,
	expectedStashSHA string,
) (bool, string) {
	restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()

	readHead := func() string {
		if res, err := h.execRepoGit(restoreCtx, resolved, repoDir, "rev-parse", "--verify", "HEAD"); err == nil && res.ExitCode == 0 {
			return strings.TrimSpace(string(res.Stdout))
		}
		return ""
	}

	if expectedStashSHA == "" {
		return false, readHead()
	}
	if current := h.currentStashRef(restoreCtx, resolved, repoDir); current != expectedStashSHA {
		return false, readHead()
	}
	if resetToSHA != "" {
		if head := readHead(); head != resetToSHA {
			resetRes, err := h.execRepoGit(restoreCtx, resolved, repoDir, "reset", "--hard", resetToSHA)
			if err != nil || resetRes.ExitCode != 0 {
				return false, readHead()
			}
		}
	}
	if popRes, err := h.execRepoGit(restoreCtx, resolved, repoDir, "stash", "pop", "--index"); err == nil && popRes.ExitCode == 0 {
		return true, readHead()
	}
	if popRes, err := h.execRepoGit(restoreCtx, resolved, repoDir, "stash", "pop"); err == nil && popRes.ExitCode == 0 {
		return true, readHead()
	}
	return false, readHead()
}
