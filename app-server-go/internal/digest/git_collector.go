package digest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

const (
	gitMarkerBranch = "===ASTRORDER_GIT_BRANCH==="
	gitMarkerLog    = "===ASTRORDER_GIT_LOG==="
	gitMarkerStatus = "===ASTRORDER_GIT_STATUS==="
	gitMarkerDiff   = "===ASTRORDER_GIT_DIFF==="
)

// remoteGitCollectScript inspects one remote (WSL/SSH) git workspace in a
// single POSIX sh round trip. Every dynamic value is passed as a positional
// argument by targetfs.Resolver.Shell to eliminate shell injection.
const remoteGitCollectScript = `PATH="$PATH:/usr/local/bin:/usr/bin:/bin"
ws=$1
want_log=$2
since=$3
until=$4
limit=$5
want_wip=$6
[ -d "$ws" ] || exit 1
git -C "$ws" rev-parse --is-inside-work-tree >/dev/null 2>&1 || exit 2
printf '` + gitMarkerBranch + `\n'
git -C "$ws" symbolic-ref --short -q HEAD 2>/dev/null || git -C "$ws" rev-parse --short HEAD 2>/dev/null || true
if [ "$want_log" = "1" ]; then
  printf '` + gitMarkerLog + `\n'
  git -C "$ws" log "--since=$since" "--until=$until" --no-merges -n "$limit" --date=iso-strict --pretty=format:'@@@%h%x1f%aI%x1f%an%x1f%ae%x1f%s' --shortstat 2>/dev/null || true
fi
if [ "$want_wip" = "1" ]; then
  printf '` + gitMarkerStatus + `\n'
  git -c core.quotepath=false -C "$ws" status --porcelain 2>/dev/null || true
  printf '` + gitMarkerDiff + `\n'
  if ! git -C "$ws" diff HEAD --shortstat 2>/dev/null; then
    git -C "$ws" diff --shortstat 2>/dev/null || true
    git -C "$ws" diff --cached --shortstat 2>/dev/null || true
  fi
fi`

type gitWIPSnapshot struct {
	branch         string
	modifiedCount  int
	stagedCount    int
	untrackedCount int
	files          []string
	filesChanged   int
	insertions     int
	deletions      int
	shortstat      string
}

func (w *gitWIPSnapshot) hasChanges() bool {
	if w == nil {
		return false
	}
	return len(w.files) > 0 || w.modifiedCount > 0 || w.stagedCount > 0 || w.untrackedCount > 0 ||
		w.filesChanged > 0 || w.insertions > 0 || w.deletions > 0
}

type gitWorkspaceResult struct {
	commits         []gitCommitRecord
	filteredCICount int
	wip             *gitWIPSnapshot
}

func isRemoteConnection(connectionID string) bool {
	cid := strings.TrimSpace(connectionID)
	return cid != "" && !strings.EqualFold(cid, targetfs.LocalConnectionID)
}

func remoteKindLabel(connectionID string) string {
	cid := strings.TrimSpace(connectionID)
	if !isRemoteConnection(cid) {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(cid), "wsl:") {
		return "wsl"
	}
	return "ssh"
}

// isCINoiseCommit reports whether a git commit looks like an automated CI
// manifest/image-pin commit that should be hidden when skip_ci_commits is enabled.
func isCINoiseCommit(author, authorEmail, subject string) bool {
	subj := strings.ToLower(strings.TrimSpace(subject))
	if strings.Contains(subj, "[skip ci]") ||
		strings.Contains(subj, "[ci skip]") ||
		strings.Contains(subj, "chore(ci): update k8s manifests") {
		return true
	}
	auth := strings.ToLower(strings.TrimSpace(author))
	if auth == "gitlab ci" ||
		strings.Contains(auth, "gitlab ci") ||
		auth == "github-actions[bot]" ||
		strings.Contains(auth, "github-actions[bot]") {
		return true
	}
	email := strings.ToLower(strings.TrimSpace(authorEmail))
	if strings.Contains(email, "github-actions[bot]") || strings.Contains(email, "gitlab-ci@") {
		return true
	}
	return false
}

func filterGitCommits(raw []gitCommitRecord, skipCI bool, limit int) ([]gitCommitRecord, int) {
	if limit <= 0 {
		limit = 50
	}
	out := make([]gitCommitRecord, 0, min(len(raw), limit))
	filtered := 0
	for _, c := range raw {
		if skipCI && isCINoiseCommit(c.author, c.authorEmail, c.subject) {
			filtered++
			continue
		}
		if len(out) < limit {
			out = append(out, c)
		}
	}
	return out, filtered
}

func collectWorkspaceGit(
	ctx context.Context,
	resolver TargetFSResolver,
	connectionID string,
	workspace string,
	from, to time.Time,
	limit int,
	wantLog bool,
	skipCI bool,
	wantWIP bool,
) gitWorkspaceResult {
	ws := strings.TrimSpace(workspace)
	if ws == "" || (!wantLog && !wantWIP) {
		return gitWorkspaceResult{}
	}
	if limit <= 0 {
		limit = 50
	}
	rawLimit := limit
	if skipCI && rawLimit < 200 {
		rawLimit = min(limit*4, 200)
	}

	if isRemoteConnection(connectionID) {
		if resolver == nil {
			return gitWorkspaceResult{}
		}
		return collectRemoteWorkspaceGit(ctx, resolver, strings.TrimSpace(connectionID), ws, from, to, limit, rawLimit, wantLog, skipCI, wantWIP)
	}

	var res gitWorkspaceResult
	if wantLog {
		rawCommits := collectLocalGitCommits(ctx, ws, from, to, rawLimit)
		res.commits, res.filteredCICount = filterGitCommits(rawCommits, skipCI, limit)
	}
	if wantWIP {
		var wip *gitWIPSnapshot
		if resolver != nil {
			resolvedWIP, err := collectWIPViaTargetFSExecGit(ctx, resolver, targetfs.LocalConnectionID, ws)
			if err == nil {
				wip = resolvedWIP
			} else {
				// Gracefully fall back to direct local git when resolver scope/setup cannot open workspace.
				wip = collectLocalGitWIP(ctx, ws)
			}
		} else {
			wip = collectLocalGitWIP(ctx, ws)
		}
		if wip.hasChanges() {
			res.wip = wip
		}
	}
	return res
}

func collectRemoteWorkspaceGit(
	ctx context.Context,
	resolver TargetFSResolver,
	connectionID string,
	workspace string,
	from, to time.Time,
	limit, rawLimit int,
	wantLog, skipCI, wantWIP bool,
) gitWorkspaceResult {
	gitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	wantLogArg := "0"
	if wantLog {
		wantLogArg = "1"
	}
	wantWIPArg := "0"
	if wantWIP {
		wantWIPArg = "1"
	}

	shellRes, err := resolver.Shell(
		gitCtx,
		connectionID,
		nil,
		remoteGitCollectScript,
		workspace,
		wantLogArg,
		from.Format(time.RFC3339),
		to.Format(time.RFC3339),
		strconv.Itoa(rawLimit),
		wantWIPArg,
	)
	if err != nil {
		// If the resolver only exposes Resolve/ExecGit (e.g. specialized test double),
		// still collect WIP via targetfs.FileSystem.ExecGit.
		if errors.Is(err, errors.ErrUnsupported) && wantWIP {
			if wip, wipErr := collectWIPViaTargetFSExecGit(gitCtx, resolver, connectionID, workspace); wipErr == nil && wip.hasChanges() {
				return gitWorkspaceResult{wip: wip}
			}
		}
		return gitWorkspaceResult{}
	}
	if shellRes.ExitCode != 0 || len(shellRes.Stdout) == 0 {
		return gitWorkspaceResult{}
	}

	sections := parseRemoteGitSections(string(shellRes.Stdout))
	var res gitWorkspaceResult
	if wantLog && sections.log != "" {
		rawCommits := parseGitLogOutput(sections.log)
		res.commits, res.filteredCICount = filterGitCommits(rawCommits, skipCI, limit)
	}
	if wantWIP {
		wip := buildWIPFromPorcelainAndShortstat(sections.branch, sections.status, sections.diff)
		if wip.hasChanges() {
			res.wip = wip
		}
	}
	return res
}

type remoteGitSections struct {
	branch string
	log    string
	status string
	diff   string
}

func parseRemoteGitSections(raw string) remoteGitSections {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	var current string
	var branchLines, logLines, statusLines, diffLines []string

	for _, line := range lines {
		switch strings.TrimSpace(line) {
		case gitMarkerBranch:
			current = gitMarkerBranch
			continue
		case gitMarkerLog:
			current = gitMarkerLog
			continue
		case gitMarkerStatus:
			current = gitMarkerStatus
			continue
		case gitMarkerDiff:
			current = gitMarkerDiff
			continue
		}
		switch current {
		case gitMarkerBranch:
			if t := strings.TrimSpace(line); t != "" {
				branchLines = append(branchLines, t)
			}
		case gitMarkerLog:
			logLines = append(logLines, line)
		case gitMarkerStatus:
			statusLines = append(statusLines, line)
		case gitMarkerDiff:
			diffLines = append(diffLines, line)
		}
	}

	branch := ""
	if len(branchLines) > 0 {
		branch = branchLines[0]
	}
	return remoteGitSections{
		branch: branch,
		log:    strings.Join(logLines, "\n"),
		status: strings.Join(statusLines, "\n"),
		diff:   strings.Join(diffLines, "\n"),
	}
}

func collectLocalGitWIP(ctx context.Context, workspace string) *gitWIPSnapshot {
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return nil
	}
	gitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	statusCmd := exec.CommandContext(gitCtx, "git", "-c", "core.quotepath=false", "-C", workspace, "status", "--porcelain")
	configureSubprocess(statusCmd)
	statusOut, err := statusCmd.Output()
	if err != nil {
		return nil
	}

	var diffRaw string
	diffCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "diff", "HEAD", "--shortstat")
	configureSubprocess(diffCmd)
	if diffOut, diffErr := diffCmd.Output(); diffErr == nil {
		diffRaw = string(diffOut)
	} else {
		// Unborn HEAD (no commits yet): combine unstaged + staged shortstats.
		var parts []string
		uCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "diff", "--shortstat")
		configureSubprocess(uCmd)
		if out, e := uCmd.Output(); e == nil && len(out) > 0 {
			parts = append(parts, string(out))
		}
		cCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "diff", "--cached", "--shortstat")
		configureSubprocess(cCmd)
		if out, e := cCmd.Output(); e == nil && len(out) > 0 {
			parts = append(parts, string(out))
		}
		diffRaw = strings.Join(parts, "\n")
	}

	branch := ""
	branchCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "symbolic-ref", "--short", "-q", "HEAD")
	configureSubprocess(branchCmd)
	if out, bErr := branchCmd.Output(); bErr == nil {
		branch = strings.TrimSpace(string(out))
	} else {
		revCmd := exec.CommandContext(gitCtx, "git", "-C", workspace, "rev-parse", "--short", "HEAD")
		configureSubprocess(revCmd)
		if out, rErr := revCmd.Output(); rErr == nil {
			branch = strings.TrimSpace(string(out))
		}
	}

	wip := buildWIPFromPorcelainAndShortstat(branch, string(statusOut), diffRaw)
	if !wip.hasChanges() {
		return nil
	}
	return wip
}

func collectWIPViaTargetFSExecGit(ctx context.Context, resolver TargetFSResolver, connectionID, workspace string) (*gitWIPSnapshot, error) {
	gitCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	resolved, err := resolver.Resolve(gitCtx, targetfs.ResolveRequest{
		Workspace:    workspace,
		ConnectionID: connectionID,
	})
	if err != nil {
		return nil, err
	}
	if resolved.FileSystem == nil {
		return nil, errors.New("resolved targetfs filesystem is nil")
	}
	ws := resolved.Workspace
	if strings.TrimSpace(ws) == "" {
		ws = workspace
	}

	statusRes, err := resolved.FileSystem.ExecGit(gitCtx, targetfs.GitRequest{
		Operation: targetfs.GitStatus,
		Workspace: ws,
	})
	if err != nil {
		return nil, err
	}
	if statusRes.ExitCode != 0 {
		// Not a git repository or git status exited non-zero: cleanly report no WIP.
		return nil, nil
	}

	modified, staged, untracked, files := parseGitPorcelainZ(statusRes.Stdout)
	if len(files) == 0 && modified == 0 && staged == 0 && untracked == 0 {
		return nil, nil
	}

	seenDiffFiles := make(map[string]bool)
	totalIns, totalDel := 0, 0
	if numRes, numErr := resolved.FileSystem.ExecGit(gitCtx, targetfs.GitRequest{
		Operation: targetfs.GitNumstat,
		Workspace: ws,
		Cached:    false,
	}); numErr == nil && numRes.ExitCode == 0 {
		ins, del := parseGitNumstatZ(numRes.Stdout, seenDiffFiles)
		totalIns += ins
		totalDel += del
	}
	if cachedRes, cachedErr := resolved.FileSystem.ExecGit(gitCtx, targetfs.GitRequest{
		Operation: targetfs.GitNumstat,
		Workspace: ws,
		Cached:    true,
	}); cachedErr == nil && cachedRes.ExitCode == 0 {
		ins, del := parseGitNumstatZ(cachedRes.Stdout, seenDiffFiles)
		totalIns += ins
		totalDel += del
	}

	branch := ""
	if brRes, brErr := resolved.FileSystem.ExecGit(gitCtx, targetfs.GitRequest{
		Operation: targetfs.GitBranches,
		Workspace: ws,
	}); brErr == nil && brRes.ExitCode == 0 {
		branch = extractCurrentBranchFromOutput(string(brRes.Stdout))
	}

	filesChanged := len(seenDiffFiles)
	if filesChanged == 0 && (modified > 0 || staged > 0) {
		filesChanged = max(modified, staged)
	}

	wip := &gitWIPSnapshot{
		branch:         branch,
		modifiedCount:  modified,
		stagedCount:    staged,
		untrackedCount: untracked,
		files:          files,
		filesChanged:   filesChanged,
		insertions:     totalIns,
		deletions:      totalDel,
	}
	if !wip.hasChanges() {
		return nil, nil
	}
	return wip, nil
}

func buildWIPFromPorcelainAndShortstat(branch, statusRaw, diffRaw string) *gitWIPSnapshot {
	modified, staged, untracked, files := parseGitPorcelain(statusRaw)
	filesChanged, ins, del := parseGitShortstat(diffRaw)
	return &gitWIPSnapshot{
		branch:         strings.TrimSpace(branch),
		modifiedCount:  modified,
		stagedCount:    staged,
		untrackedCount: untracked,
		files:          files,
		filesChanged:   filesChanged,
		insertions:     ins,
		deletions:      del,
		shortstat:      strings.TrimSpace(diffRaw),
	}
}

func parseGitLogOutput(raw string) []gitCommitRecord {
	var records []gitCommitRecord
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "@@@") {
			parts := strings.Split(strings.TrimPrefix(trimmed, "@@@"), "\x1f")
			if len(parts) >= 5 {
				records = append(records, gitCommitRecord{
					hash:        strings.TrimSpace(parts[0]),
					dateISO:     strings.TrimSpace(parts[1]),
					author:      strings.TrimSpace(parts[2]),
					authorEmail: strings.TrimSpace(parts[3]),
					subject:     strings.TrimSpace(strings.Join(parts[4:], "\x1f")),
				})
			} else if len(parts) == 4 {
				records = append(records, gitCommitRecord{
					hash:    strings.TrimSpace(parts[0]),
					dateISO: strings.TrimSpace(parts[1]),
					author:  strings.TrimSpace(parts[2]),
					subject: strings.TrimSpace(parts[3]),
				})
			}
		} else if len(records) > 0 && strings.Contains(trimmed, "changed") {
			cur := &records[len(records)-1]
			if m := gitFilesRe.FindStringSubmatch(trimmed); m != nil {
				cur.filesChanged, _ = strconv.Atoi(m[1])
			}
			if m := gitInsRe.FindStringSubmatch(trimmed); m != nil {
				cur.insertions, _ = strconv.Atoi(m[1])
			}
			if m := gitDelRe.FindStringSubmatch(trimmed); m != nil {
				cur.deletions, _ = strconv.Atoi(m[1])
			}
		}
	}
	return records
}

func parseGitPorcelain(raw string) (modified, staged, untracked int, files []string) {
	seen := make(map[string]bool)
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for _, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if len(line) < 4 || line[2] != ' ' {
			continue
		}
		x, y := line[0], line[1]
		if x == '!' && y == '!' {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if pathPart == "" {
			continue
		}
		if idx := strings.LastIndex(pathPart, " -> "); idx >= 0 {
			pathPart = strings.TrimSpace(pathPart[idx+4:])
		}
		pathPart = trimGitQuotedPath(pathPart)
		if pathPart == "" {
			continue
		}
		if x == '?' && y == '?' {
			untracked++
		} else {
			if x != ' ' && x != '?' {
				staged++
			}
			if y != ' ' && y != '?' {
				modified++
			}
		}
		if !seen[pathPart] {
			seen[pathPart] = true
			files = append(files, pathPart)
		}
	}
	return modified, staged, untracked, files
}

func parseGitPorcelainZ(raw []byte) (modified, staged, untracked int, files []string) {
	if len(raw) == 0 {
		return 0, 0, 0, nil
	}
	seen := make(map[string]bool)
	entries := bytes.Split(raw, []byte{0})
	for i := 0; i < len(entries); i++ {
		entry := string(entries[i])
		if len(entry) < 4 || entry[2] != ' ' {
			continue
		}
		x, y := entry[0], entry[1]
		if x == '!' && y == '!' {
			continue
		}
		filePath := entry[3:]
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			// In porcelain -z, rename/copy emits destination then NUL then source path.
			i++
		}
		if filePath == "" {
			continue
		}
		if x == '?' && y == '?' {
			untracked++
		} else {
			if x != ' ' && x != '?' {
				staged++
			}
			if y != ' ' && y != '?' {
				modified++
			}
		}
		if !seen[filePath] {
			seen[filePath] = true
			files = append(files, filePath)
		}
	}
	return modified, staged, untracked, files
}

func parseGitShortstat(raw string) (filesChanged, insertions, deletions int) {
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || !strings.Contains(trimmed, "changed") {
			continue
		}
		if m := gitFilesRe.FindStringSubmatch(trimmed); m != nil {
			n, _ := strconv.Atoi(m[1])
			filesChanged += n
		}
		if m := gitInsRe.FindStringSubmatch(trimmed); m != nil {
			n, _ := strconv.Atoi(m[1])
			insertions += n
		}
		if m := gitDelRe.FindStringSubmatch(trimmed); m != nil {
			n, _ := strconv.Atoi(m[1])
			deletions += n
		}
	}
	return filesChanged, insertions, deletions
}

func parseGitNumstatZ(raw []byte, seenFiles map[string]bool) (insertions, deletions int) {
	if len(raw) == 0 {
		return 0, 0
	}
	tokens := bytes.Split(raw, []byte{0})
	for i := 0; i < len(tokens); i++ {
		tok := string(tokens[i])
		if tok == "" {
			continue
		}
		parts := strings.SplitN(tok, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		ins, _ := strconv.Atoi(strings.TrimSpace(parts[0]))
		del, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		filePath := parts[2]
		if filePath == "" {
			// Rename format in numstat -z: "<ins>\t<del>\t\0old\0new\0".
			if i+2 < len(tokens) {
				filePath = string(tokens[i+2])
				i += 2
			}
		}
		insertions += ins
		deletions += del
		if seenFiles != nil && filePath != "" {
			seenFiles[filePath] = true
		}
	}
	return insertions, deletions
}

func trimGitQuotedPath(p string) string {
	if len(p) >= 2 && p[0] == '"' && p[len(p)-1] == '"' {
		if unquoted, err := strconv.Unquote(p); err == nil {
			return unquoted
		}
		return p[1 : len(p)-1]
	}
	return p
}

func extractCurrentBranchFromOutput(stdout string) string {
	for _, raw := range strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "*") {
			b := strings.TrimSpace(strings.TrimPrefix(line, "*"))
			if strings.HasPrefix(b, "(HEAD detached") {
				return ""
			}
			return b
		}
	}
	return ""
}

func formatWIPDigestItem(b *projectBucket, wip *gitWIPSnapshot, now time.Time) DigestItem {
	totalFiles := len(wip.files)
	if totalFiles == 0 {
		totalFiles = max(wip.filesChanged, wip.modifiedCount+wip.stagedCount+wip.untrackedCount)
	}

	title := fmt.Sprintf("未提交改动（%d 个文件）", totalFiles)
	if wip.branch != "" {
		title = fmt.Sprintf("未提交改动 · %s（%d 个文件）", wip.branch, totalFiles)
	}

	var statusParts []string
	if wip.stagedCount > 0 {
		statusParts = append(statusParts, fmt.Sprintf("已暂存 %d 个", wip.stagedCount))
	}
	if wip.modifiedCount > 0 {
		statusParts = append(statusParts, fmt.Sprintf("已修改 %d 个", wip.modifiedCount))
	}
	if wip.untrackedCount > 0 {
		statusParts = append(statusParts, fmt.Sprintf("未跟踪 %d 个", wip.untrackedCount))
	}
	header := strings.Join(statusParts, "、")
	if header == "" {
		header = fmt.Sprintf("工作区有 %d 个未提交变动", totalFiles)
	}
	if wip.insertions > 0 || wip.deletions > 0 {
		header += fmt.Sprintf(" · +%d / -%d 行", wip.insertions, wip.deletions)
	} else if wip.filesChanged > 0 {
		header += fmt.Sprintf(" · %d 个跟踪文件改动", wip.filesChanged)
	}

	var summaryLines []string
	summaryLines = append(summaryLines, header)
	if len(wip.files) > 0 {
		shown := wip.files
		suffix := ""
		if len(shown) > 8 {
			shown = shown[:8]
			suffix = fmt.Sprintf(" 等共 %d 个文件", len(wip.files))
		}
		summaryLines = append(summaryLines, "涉及文件："+strings.Join(shown, "、")+suffix)
	}

	sampleFiles := wip.files
	if len(sampleFiles) > 12 {
		sampleFiles = sampleFiles[:12]
	}

	meta := map[string]any{
		"branch":          wip.branch,
		"modified_count":  wip.modifiedCount,
		"staged_count":    wip.stagedCount,
		"untracked_count": wip.untrackedCount,
		"total_files":     totalFiles,
		"files":           append([]string(nil), sampleFiles...),
		"files_changed":   wip.filesChanged,
		"insertions":      wip.insertions,
		"deletions":       wip.deletions,
	}
	if b.remote {
		meta["is_remote"] = true
		meta["connection_id"] = b.connectionID
		meta["remote_kind"] = remoteKindLabel(b.connectionID)
	}

	return DigestItem{
		ItemID:    stableItemID("git_wip", b.key, b.connectionID),
		Kind:      "git_wip",
		Title:     title,
		Summary:   strings.Join(summaryLines, "\n"),
		Timestamp: now.UTC().Format(time.RFC3339),
		Meta:      meta,
	}
}
