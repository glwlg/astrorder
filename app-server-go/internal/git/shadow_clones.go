package git

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/targetfs"
)

const (
	maxShadowCandidates  = 12
	maxGitConfigReadSize = 256 * 1024
)

func isPOSIXShadowPath(p string) bool {
	return strings.HasPrefix(strings.TrimSpace(p), "/")
}

func normalizeShadowPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if isPOSIXShadowPath(trimmed) {
		return path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	}
	return filepath.Clean(trimmed)
}

func sameShadowPath(a, b string) bool {
	na := normalizeShadowPath(a)
	nb := normalizeShadowPath(b)
	if na == "" || nb == "" {
		return false
	}
	if isPOSIXShadowPath(na) || isPOSIXShadowPath(nb) {
		return na == nb
	}
	return strings.EqualFold(na, nb)
}

func joinShadowPath(root, rel string) string {
	if isPOSIXShadowPath(root) {
		return path.Join(strings.ReplaceAll(root, "\\", "/"), rel)
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func parseCandidatePathsQuery(values []string, csv string) []string {
	raw := make([]string, 0, len(values)+4)
	for _, item := range values {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			raw = append(raw, trimmed)
		}
	}
	if strings.TrimSpace(csv) != "" {
		for _, part := range strings.Split(csv, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				raw = append(raw, trimmed)
			}
		}
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, item := range raw {
		cleaned := normalizeShadowPath(targetfs.CleanPath(item))
		if cleaned == "" {
			continue
		}
		key := cleaned
		if !isPOSIXShadowPath(cleaned) {
			key = strings.ToLower(cleaned)
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cleaned)
		if len(out) >= maxShadowCandidates {
			break
		}
	}
	return out
}

// normalizeRemoteIdentity normalizes a Git remote URL or local filesystem path so two
// checkouts of the same repository (whether cloned via HTTP, SSH, or local path) match reliably.
func normalizeRemoteIdentity(raw string) (canonicalURL string, localPath string) {
	trimmed := strings.TrimSpace(strings.Trim(raw, `"'`))
	if trimmed == "" {
		return "", ""
	}
	// Strip file:// scheme for local clones
	if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "file://") {
		local := targetfs.CleanPath(trimmed)
		local = strings.TrimSuffix(normalizeShadowPath(local), ".git")
		return "", local
	}
	// Local POSIX or Windows path
	if strings.HasPrefix(trimmed, "/") || (len(trimmed) >= 2 && trimmed[1] == ':') || strings.HasPrefix(trimmed, `\\`) {
		local := normalizeShadowPath(trimmed)
		local = strings.TrimSuffix(local, ".git")
		return "", local
	}
	// SCP-style SSH remote: git@host:org/repo.git
	if !strings.Contains(trimmed, "://") {
		if colonIdx := strings.IndexByte(trimmed, ':'); colonIdx > 0 {
			hostPart := trimmed[:colonIdx]
			pathPart := strings.TrimLeft(trimmed[colonIdx+1:], "/")
			if atIdx := strings.LastIndexByte(hostPart, '@'); atIdx >= 0 {
				hostPart = hostPart[atIdx+1:]
			}
			hostPart = strings.ToLower(strings.TrimSpace(hostPart))
			pathPart = strings.ToLower(strings.TrimSuffix(strings.TrimRight(pathPart, "/"), ".git"))
			if hostPart != "" && pathPart != "" {
				return hostPart + "/" + pathPart, ""
			}
		}
		return "", ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" {
		return "", ""
	}
	host := strings.ToLower(parsed.Host)
	// Strip default ports so http://host:80/org/repo matches http://host/org/repo
	host = strings.TrimSuffix(host, ":80")
	host = strings.TrimSuffix(host, ":443")
	host = strings.TrimSuffix(host, ":22")
	repoPath := strings.ToLower(strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git"))
	if repoPath == "" {
		return "", ""
	}
	return host + "/" + repoPath, ""
}

func parseGitConfigRemotes(content string) []string {
	var remotes []string
	inRemoteSection := false
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			header := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			inRemoteSection = strings.HasPrefix(header, "remote ") || header == "remote"
			continue
		}
		if !inRemoteSection {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if key != "url" {
			continue
		}
		val := strings.TrimSpace(line[eq+1:])
		if val != "" {
			remotes = append(remotes, val)
		}
	}
	return remotes
}

func readFileTextBounded(ctx context.Context, fs targetfs.FileSystem, filePath string) (string, bool) {
	res, err := fs.Read(ctx, filePath)
	if err != nil || res == nil || res.Reader == nil {
		return "", false
	}
	defer res.Reader.Close()
	data, err := io.ReadAll(io.LimitReader(res.Reader, maxGitConfigReadSize))
	if err != nil {
		return "", false
	}
	return string(data), true
}

func readRepoRemotes(ctx context.Context, fs targetfs.FileSystem, repoRoot string) []string {
	if fs == nil || strings.TrimSpace(repoRoot) == "" {
		return nil
	}
	if cfg, ok := readFileTextBounded(ctx, fs, joinShadowPath(repoRoot, ".git/config")); ok {
		return parseGitConfigRemotes(cfg)
	}
	// Handle linked worktree `.git` file pointing to `gitdir: ...`
	dotGit, ok := readFileTextBounded(ctx, fs, joinShadowPath(repoRoot, ".git"))
	if !ok {
		return nil
	}
	line := strings.TrimSpace(dotGit)
	if !strings.HasPrefix(strings.ToLower(line), "gitdir:") {
		return nil
	}
	gitDir := strings.TrimSpace(line[len("gitdir:"):])
	if gitDir == "" {
		return nil
	}
	if !isPOSIXShadowPath(gitDir) && !(len(gitDir) >= 2 && gitDir[1] == ':') {
		gitDir = joinShadowPath(repoRoot, gitDir)
	}
	if cfg, ok := readFileTextBounded(ctx, fs, joinShadowPath(gitDir, "config")); ok {
		return parseGitConfigRemotes(cfg)
	}
	if common, ok := readFileTextBounded(ctx, fs, joinShadowPath(gitDir, "commondir")); ok {
		commonDir := strings.TrimSpace(common)
		if commonDir != "" {
			if !isPOSIXShadowPath(commonDir) && !(len(commonDir) >= 2 && commonDir[1] == ':') {
				commonDir = joinShadowPath(gitDir, commonDir)
			}
			if cfg, ok := readFileTextBounded(ctx, fs, joinShadowPath(commonDir, "config")); ok {
				return parseGitConfigRemotes(cfg)
			}
		}
	}
	return nil
}

func remotesMatchMainRepo(mainRoot string, mainRemotes, candRemotes []string) bool {
	normMain := strings.TrimSuffix(normalizeShadowPath(mainRoot), ".git")
	mainURLs := make(map[string]struct{}, len(mainRemotes))
	mainPaths := make(map[string]struct{}, len(mainRemotes)+1)
	if normMain != "" {
		if isPOSIXShadowPath(normMain) {
			mainPaths[normMain] = struct{}{}
		} else {
			mainPaths[strings.ToLower(normMain)] = struct{}{}
		}
	}
	for _, r := range mainRemotes {
		u, lp := normalizeRemoteIdentity(r)
		if u != "" {
			mainURLs[u] = struct{}{}
		}
		if lp != "" {
			if isPOSIXShadowPath(lp) {
				mainPaths[lp] = struct{}{}
			} else {
				mainPaths[strings.ToLower(lp)] = struct{}{}
			}
		}
	}
	for _, r := range candRemotes {
		u, lp := normalizeRemoteIdentity(r)
		if u != "" {
			if _, ok := mainURLs[u]; ok {
				return true
			}
		}
		if lp != "" {
			key := lp
			if !isPOSIXShadowPath(lp) {
				key = strings.ToLower(lp)
			}
			if _, ok := mainPaths[key]; ok {
				return true
			}
		}
	}
	return false
}

// enrichWithShadowClones verifies candidate checkout paths referenced in chat messages
// (e.g. `git clone /home/user/repo /tmp/repo-branch`) against the main repository's identity
// and appends verified same-repo isolated checkouts to `out.Worktrees`.
func (h *Handler) enrichWithShadowClones(
	ctx context.Context,
	mainResolved targetfs.Resolved,
	out *targetfs.WorktreeListWire,
	candidatePaths []string,
	sessionID string,
	connectionID string,
) {
	if out == nil || !out.IsGitRepo {
		return
	}
	mainRoot := normalizeShadowPath(out.MainWorkspace)
	if mainRoot == "" {
		mainRoot = normalizeShadowPath(out.Workspace)
	}
	if mainRoot == "" {
		return
	}

	known := make(map[string]struct{}, len(out.Worktrees)+len(candidatePaths))
	markKnown := func(p string) bool {
		np := normalizeShadowPath(p)
		if np == "" {
			return true
		}
		key := np
		if !isPOSIXShadowPath(np) {
			key = strings.ToLower(np)
		}
		if _, dup := known[key]; dup {
			return true
		}
		known[key] = struct{}{}
		return false
	}
	markKnown(mainRoot)
	for _, wt := range out.Worktrees {
		markKnown(wt.Path)
	}

	var (
		mainRemotes     []string
		mainRemotesOnce sync.Once
	)
	ensureMainRemotes := func() []string {
		mainRemotesOnce.Do(func() {
			mainRemotes = readRepoRemotes(ctx, mainResolved.FileSystem, mainRoot)
		})
		return mainRemotes
	}

	type verifiedCandidate struct {
		entry      targetfs.WorktreeEntryWire
		linkedMain bool
		ok         bool
	}
	toProbe := make([]string, 0, len(candidatePaths))
	for _, cand := range candidatePaths {
		if sameShadowPath(cand, mainRoot) {
			continue
		}
		toProbe = append(toProbe, cand)
	}
	results := make([]verifiedCandidate, len(toProbe))
	if len(toProbe) > 0 {
		const maxParallelProbes = 4
		sem := make(chan struct{}, maxParallelProbes)
		var wg sync.WaitGroup
		for idx, cand := range toProbe {
			wg.Add(1)
			go func(i int, candPath string) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				candResolved, err := h.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
					Workspace:    candPath,
					SessionID:    sessionID,
					ConnectionID: connectionID,
				})
				if err != nil || candResolved.FileSystem == nil {
					targetfs.UnregisterShadowCheckout(mainResolved.ConnectionID, mainRoot, candPath)
					return
				}
				res, gitErr := candResolved.FileSystem.ExecGit(ctx, targetfs.GitRequest{
					Operation:       targetfs.GitWorktreeList,
					Workspace:       candPath,
					IncludeStatuses: false,
				})
				if gitErr != nil || res.ExitCode != 0 || len(res.Stdout) == 0 {
					targetfs.UnregisterShadowCheckout(mainResolved.ConnectionID, mainRoot, candPath)
					return
				}
				var candWire targetfs.WorktreeListWire
				if unmarshalErr := json.Unmarshal(res.Stdout, &candWire); unmarshalErr != nil || !candWire.IsGitRepo {
					return
				}
				candTop := normalizeShadowPath(candWire.Workspace)
				if candTop == "" || sameShadowPath(candTop, mainRoot) {
					return
				}

				// Verify candidate belongs to the same repository as mainRoot.
				isLinkedToMain := sameShadowPath(candWire.MainWorkspace, mainRoot)
				isSameRepoClone := false
				if !isLinkedToMain {
					candRemotes := readRepoRemotes(ctx, candResolved.FileSystem, candTop)
					isSameRepoClone = remotesMatchMainRepo(mainRoot, ensureMainRemotes(), candRemotes)
				}
				if !isLinkedToMain && !isSameRepoClone {
					return
				}

				branch := strings.TrimSpace(candWire.CurrentBranch)
				head := ""
				detached := false
				for _, wt := range candWire.Worktrees {
					if sameShadowPath(wt.Path, candTop) {
						if wt.Branch != "" {
							branch = wt.Branch
						}
						head = wt.Head
						detached = wt.Detached
						break
					}
				}
				results[i] = verifiedCandidate{
					entry: targetfs.WorktreeEntryWire{
						Path:     candTop,
						Head:     head,
						Branch:   branch,
						Detached: detached,
						IsMain:   false,
						IsClone:  !isLinkedToMain,
					},
					linkedMain: isLinkedToMain,
					ok:         true,
				}
			}(idx, cand)
		}
		wg.Wait()
	}

	for _, r := range results {
		if !r.ok {
			continue
		}
		if markKnown(r.entry.Path) {
			continue
		}
		if !r.linkedMain {
			targetfs.RegisterShadowCheckout(mainResolved.ConnectionID, mainRoot, r.entry)
		}
		out.Worktrees = append(out.Worktrees, r.entry)
	}

	// Also surface any recently verified shadow checkouts for this repo so polling without
	// candidate_paths stays consistent while the clone still exists.
	for _, cached := range targetfs.ShadowCheckoutsForRepo(mainResolved.ConnectionID, mainRoot) {
		if markKnown(cached.Path) {
			continue
		}
		out.Worktrees = append(out.Worktrees, cached)
	}
}
