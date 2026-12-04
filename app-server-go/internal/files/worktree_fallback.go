package files

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

const (
	headerResolvedPath   = "X-Astrorder-Resolved-Path"
	headerWorktreePath   = "X-Astrorder-Worktree-Path"
	headerWorktreeBranch = "X-Astrorder-Worktree-Branch"

	worktreeCacheTTL = 60 * time.Second
)

type worktreeCacheEntry struct {
	expiresAt time.Time
	topLevel  string
	entries   []targetfs.WorktreeEntryWire
}

type worktreeFallbackMatch struct {
	FileSystem     targetfs.FileSystem
	Kind           string
	ResolvedPath   string
	WorktreePath   string
	WorktreeBranch string
	Info           targetfs.Info
}

type worktreeListFlight struct {
	done     chan struct{}
	topLevel string
	entries  []targetfs.WorktreeEntryWire
}

type worktreeLookupCache struct {
	mu      sync.Mutex
	entries map[string]worktreeCacheEntry
	flights map[string]*worktreeListFlight
}

func (c *worktreeLookupCache) get(key string) (worktreeCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return worktreeCacheEntry{}, false
	}
	entry, ok := c.entries[key]
	if !ok || time.Now().After(entry.expiresAt) {
		if ok {
			delete(c.entries, key)
		}
		return worktreeCacheEntry{}, false
	}
	return entry, true
}

func (c *worktreeLookupCache) set(key string, topLevel string, entries []targetfs.WorktreeEntryWire) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]worktreeCacheEntry)
	}
	if len(c.entries) > 64 {
		now := time.Now()
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) > 64 {
			c.entries = make(map[string]worktreeCacheEntry)
		}
	}
	c.entries[key] = worktreeCacheEntry{
		expiresAt: time.Now().Add(worktreeCacheTTL),
		topLevel:  topLevel,
		entries:   entries,
	}
}

func isMissingPathOrWorkspaceError(err error) bool {
	if err == nil {
		return false
	}
	if targetfs.IsNotFound(err) {
		return true
	}
	var targetErr *targetfs.Error
	if errors.As(err, &targetErr) {
		return targetErr.Code == "invalid_workspace"
	}
	return false
}

func isWorkspaceOutOfScopeError(err error) bool {
	var targetErr *targetfs.Error
	return errors.As(err, &targetErr) && targetErr.Code == "workspace_out_of_scope"
}

func isPOSIXPath(p string) bool {
	return strings.HasPrefix(strings.TrimSpace(p), "/")
}

func normalizeSlashPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if isPOSIXPath(trimmed) {
		return path.Clean(strings.ReplaceAll(trimmed, "\\", "/"))
	}
	return filepath.Clean(trimmed)
}

func sameNormalizedPath(a, b string) bool {
	na := normalizeSlashPath(a)
	nb := normalizeSlashPath(b)
	if na == "" || nb == "" {
		return false
	}
	if isPOSIXPath(na) || isPOSIXPath(nb) {
		return na == nb
	}
	return strings.EqualFold(na, nb)
}

// relativeUnderRoot returns the clean relative path of candidate under root, or ok=false.
func relativeUnderRoot(root, candidate string) (string, bool) {
	cleanRoot := normalizeSlashPath(root)
	cleanCand := normalizeSlashPath(candidate)
	if cleanRoot == "" || cleanCand == "" {
		return "", false
	}
	if isPOSIXPath(cleanRoot) || isPOSIXPath(cleanCand) {
		r := strings.TrimRight(strings.ReplaceAll(cleanRoot, "\\", "/"), "/")
		c := strings.ReplaceAll(cleanCand, "\\", "/")
		if c == r {
			return "", false
		}
		prefix := r + "/"
		if !strings.HasPrefix(c, prefix) {
			return "", false
		}
		rel := strings.TrimPrefix(c, prefix)
		if rel == "" || strings.HasPrefix(rel, "..") || strings.Contains("/"+rel+"/", "/../") {
			return "", false
		}
		return rel, true
	}
	rel, err := filepath.Rel(cleanRoot, cleanCand)
	if err != nil || rel == "." || rel == "" || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func joinTargetPath(root, relSlash string) string {
	if isPOSIXPath(root) {
		return path.Join(strings.ReplaceAll(root, "\\", "/"), relSlash)
	}
	return filepath.Join(root, filepath.FromSlash(relSlash))
}

func setWorktreeHeaders(response http.ResponseWriter, match worktreeFallbackMatch) {
	if match.ResolvedPath != "" {
		response.Header().Set(headerResolvedPath, url.QueryEscape(match.ResolvedPath))
	}
	if match.WorktreePath != "" {
		response.Header().Set(headerWorktreePath, url.QueryEscape(match.WorktreePath))
	}
	if match.WorktreeBranch != "" {
		response.Header().Set(headerWorktreeBranch, url.QueryEscape(match.WorktreeBranch))
	}
}

func mergeRegisteredShadowCheckouts(connectionID, topLevel string, entries []targetfs.WorktreeEntryWire) []targetfs.WorktreeEntryWire {
	extras := targetfs.ShadowCheckoutsForRepo(connectionID, topLevel)
	if len(extras) == 0 {
		return entries
	}
	merged := append([]targetfs.WorktreeEntryWire(nil), entries...)
	for _, extra := range extras {
		dup := false
		for _, existing := range merged {
			if sameNormalizedPath(existing.Path, extra.Path) {
				dup = true
				break
			}
		}
		if !dup {
			merged = append(merged, extra)
		}
	}
	return merged
}

func (h *Handler) listLinkedWorktrees(ctx context.Context, resolved targetfs.Resolved, workspace string) (string, []targetfs.WorktreeEntryWire) {
	cleanWS := normalizeSlashPath(workspace)
	if cleanWS == "" {
		return "", nil
	}
	cacheKey := resolved.ConnectionID + "\x00" + cleanWS
	h.worktrees.mu.Lock()
	if h.worktrees.entries != nil {
		if cached, ok := h.worktrees.entries[cacheKey]; ok {
			if time.Now().Before(cached.expiresAt) {
				h.worktrees.mu.Unlock()
				return cached.topLevel, mergeRegisteredShadowCheckouts(resolved.ConnectionID, cached.topLevel, cached.entries)
			}
			delete(h.worktrees.entries, cacheKey)
		}
	}
	if h.worktrees.flights == nil {
		h.worktrees.flights = make(map[string]*worktreeListFlight)
	}
	if flight, ok := h.worktrees.flights[cacheKey]; ok {
		h.worktrees.mu.Unlock()
		select {
		case <-flight.done:
			return flight.topLevel, mergeRegisteredShadowCheckouts(resolved.ConnectionID, flight.topLevel, flight.entries)
		case <-ctx.Done():
			return "", nil
		}
	}
	flight := &worktreeListFlight{done: make(chan struct{})}
	h.worktrees.flights[cacheKey] = flight
	h.worktrees.mu.Unlock()

	var topLevel string
	var entries []targetfs.WorktreeEntryWire
	gitRes, err := resolved.FileSystem.ExecGit(ctx, targetfs.GitRequest{
		Operation:       targetfs.GitWorktreeList,
		Workspace:       cleanWS,
		IncludeStatuses: false,
	})
	if err == nil && gitRes.ExitCode == 0 && len(gitRes.Stdout) > 0 {
		var wire targetfs.WorktreeListWire
		if json.Unmarshal(gitRes.Stdout, &wire) == nil && wire.IsGitRepo {
			topLevel = normalizeSlashPath(wire.Workspace)
			if topLevel == "" {
				topLevel = cleanWS
			}
			entries = wire.Worktrees
		}
	}

	h.worktrees.mu.Lock()
	flight.topLevel = topLevel
	flight.entries = entries
	delete(h.worktrees.flights, cacheKey)
	close(flight.done)
	h.worktrees.mu.Unlock()

	// Do not poison cache if the caller cancelled mid-flight.
	if ctx.Err() == nil {
		h.worktrees.set(cacheKey, topLevel, entries)
	}
	return topLevel, mergeRegisteredShadowCheckouts(resolved.ConnectionID, topLevel, entries)
}

// resolveNearestExistingAncestor walks upward from start until Resolver.Resolve finds
// an existing allowed directory (bounded to 12 hops). Non-missing errors (e.g., 403 or
// unknown SSH connection) stop immediately.
func (h *Handler) resolveNearestExistingAncestor(
	ctx context.Context,
	start string,
	sessionID string,
	connectionID string,
) (targetfs.Resolved, string, bool) {
	cur := normalizeSlashPath(start)
	for depth := 0; depth < 12 && cur != ""; depth++ {
		res, err := h.resolve(ctx, cur, sessionID, connectionID)
		if err == nil {
			return res, cur, true
		}
		if !isMissingPathOrWorkspaceError(err) {
			return targetfs.Resolved{}, "", false
		}
		next := fileParent(cur)
		if next == "" || sameNormalizedPath(next, cur) {
			break
		}
		cur = next
	}
	return targetfs.Resolved{}, "", false
}

// resolveLinkedWorktreeScope resolves requestedWorkspace when it is directly inside a
// registered linked Git worktree of the session's repository (used when switching the
// active workspace view to a linked worktree located outside default AllowedRoots).
func (h *Handler) resolveLinkedWorktreeScope(
	ctx context.Context,
	requestedWorkspace string,
	sessionID string,
	connectionID string,
) (targetfs.Resolved, bool) {
	cleanReq := normalizeSlashPath(requestedWorkspace)
	if cleanReq == "" || strings.TrimSpace(sessionID) == "" {
		return targetfs.Resolved{}, false
	}
	baseResolved, err := h.resolve(ctx, "", sessionID, connectionID)
	if err != nil || baseResolved.Workspace == "" {
		return targetfs.Resolved{}, false
	}
	_, entries := h.listLinkedWorktrees(ctx, baseResolved, baseResolved.Workspace)
	for _, entry := range entries {
		if entry.Bare || entry.Prunable || entry.Path == "" {
			continue
		}
		if sameNormalizedPath(cleanReq, entry.Path) {
			wtResolved, resErr := h.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
				Workspace:    cleanReq,
				ConnectionID: baseResolved.ConnectionID,
				ExtraRoots:   []string{entry.Path},
			})
			if resErr == nil {
				return wtResolved, true
			}
			return targetfs.Resolved{}, false
		}
		if _, under := relativeUnderRoot(entry.Path, cleanReq); under {
			wtResolved, resErr := h.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
				Workspace:    cleanReq,
				ConnectionID: baseResolved.ConnectionID,
				ExtraRoots:   []string{entry.Path},
			})
			if resErr == nil {
				return wtResolved, true
			}
			return targetfs.Resolved{}, false
		}
	}
	return targetfs.Resolved{}, false
}

type resolvedWorktreeTarget struct {
	entry    targetfs.WorktreeEntryWire
	resolved targetfs.Resolved
}

// preparedWorktreeFallback caches resolved linked worktree targets across a batch of
// paths (such as POST /api/v1/files/exists) so git worktree listing and per-worktree
// root resolution execute once per request rather than once per missing path.
type preparedWorktreeFallback struct {
	topLevel string
	targets  []resolvedWorktreeTarget
}

func (h *Handler) prepareWorktreeFallback(
	ctx context.Context,
	baseResolved targetfs.Resolved,
	baseWorkspace string,
	sessionID string,
	connectionID string,
) *preparedWorktreeFallback {
	anchorWS := targetfs.CleanPath(baseWorkspace)
	resolved := baseResolved
	if strings.TrimSpace(sessionID) != "" && resolved.FileSystem == nil {
		if r, err := h.resolve(ctx, "", sessionID, connectionID); err == nil {
			resolved = r
			if r.Workspace != "" {
				anchorWS = r.Workspace
			}
		}
	}
	if anchorWS == "" && resolved.Workspace != "" {
		anchorWS = resolved.Workspace
	}
	if resolved.FileSystem == nil {
		res, existingDir, ok := h.resolveNearestExistingAncestor(ctx, anchorWS, sessionID, connectionID)
		if !ok {
			return &preparedWorktreeFallback{}
		}
		resolved = res
		anchorWS = existingDir
	}

	topLevel, entries := h.listLinkedWorktrees(ctx, resolved, anchorWS)
	if topLevel == "" || len(entries) <= 1 {
		return &preparedWorktreeFallback{}
	}

	candidates := make([]targetfs.WorktreeEntryWire, 0, len(entries))
	for _, entry := range entries {
		if entry.Bare || entry.Prunable || entry.Path == "" {
			continue
		}
		if sameNormalizedPath(entry.Path, topLevel) {
			continue
		}
		candidates = append(candidates, entry)
	}
	if len(candidates) == 0 {
		return &preparedWorktreeFallback{topLevel: topLevel}
	}

	results := make([]resolvedWorktreeTarget, len(candidates))
	valid := make([]bool, len(candidates))
	var wg sync.WaitGroup
	for i, entry := range candidates {
		wg.Add(1)
		go func(idx int, ent targetfs.WorktreeEntryWire) {
			defer wg.Done()
			wtResolved, err := h.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
				Workspace:    ent.Path,
				ConnectionID: resolved.ConnectionID,
				ExtraRoots:   []string{ent.Path},
			})
			if err != nil {
				return
			}
			results[idx] = resolvedWorktreeTarget{entry: ent, resolved: wtResolved}
			valid[idx] = true
		}(i, entry)
	}
	wg.Wait()

	targets := make([]resolvedWorktreeTarget, 0, len(candidates))
	for i, ok := range valid {
		if ok {
			targets = append(targets, results[i])
		}
	}
	return &preparedWorktreeFallback{topLevel: topLevel, targets: targets}
}

func (p *preparedWorktreeFallback) match(ctx context.Context, originalPath string) (worktreeFallbackMatch, bool) {
	if p == nil || p.topLevel == "" || len(p.targets) == 0 {
		return worktreeFallbackMatch{}, false
	}
	cleanPath := targetfs.CleanPath(originalPath)
	if cleanPath == "" {
		return worktreeFallbackMatch{}, false
	}
	relPath, ok := relativeUnderRoot(p.topLevel, cleanPath)
	if !ok {
		return worktreeFallbackMatch{}, false
	}

	found := make([]worktreeFallbackMatch, len(p.targets))
	hit := make([]bool, len(p.targets))
	var wg sync.WaitGroup
	for i, target := range p.targets {
		wg.Add(1)
		go func(idx int, tgt resolvedWorktreeTarget) {
			defer wg.Done()
			candidatePath := joinTargetPath(tgt.entry.Path, relPath)
			info, statErr := tgt.resolved.FileSystem.Stat(ctx, candidatePath)
			if statErr != nil || info.IsDir {
				return
			}
			branch := strings.TrimSpace(tgt.entry.Branch)
			if branch == "" && len(tgt.entry.Head) >= 7 {
				branch = tgt.entry.Head[:7]
			}
			found[idx] = worktreeFallbackMatch{
				FileSystem:     tgt.resolved.FileSystem,
				Kind:           tgt.resolved.Kind,
				ResolvedPath:   info.Path,
				WorktreePath:   tgt.entry.Path,
				WorktreeBranch: branch,
				Info:           info,
			}
			hit[idx] = true
		}(i, target)
	}
	wg.Wait()

	var matches []worktreeFallbackMatch
	for i, ok := range hit {
		if ok {
			matches = append(matches, found[i])
		}
	}
	if len(matches) == 0 {
		return worktreeFallbackMatch{}, false
	}
	if len(matches) > 1 {
		sort.SliceStable(matches, func(i, j int) bool {
			return matches[i].Info.ModTime.After(matches[j].Info.ModTime)
		})
	}
	return matches[0], true
}

// resolveWorktreeFallback attempts to locate a missing file in another linked Git worktree
// registered to the same repository. Only linked worktrees returned by `git worktree list`
// are inspected, preserving sandbox/repository boundaries.
func (h *Handler) resolveWorktreeFallback(
	ctx context.Context,
	originalPath string,
	baseWorkspace string,
	sessionID string,
	connectionID string,
) (worktreeFallbackMatch, bool) {
	cleanPath := targetfs.CleanPath(originalPath)
	if cleanPath == "" {
		return worktreeFallbackMatch{}, false
	}

	// Determine the anchor workspace (preferring the session's bound workspace when provided).
	anchorWS := targetfs.CleanPath(baseWorkspace)
	var baseResolved targetfs.Resolved
	var resolveErr error
	if strings.TrimSpace(sessionID) != "" {
		baseResolved, resolveErr = h.resolve(ctx, "", sessionID, connectionID)
		if resolveErr == nil && baseResolved.Workspace != "" {
			anchorWS = baseResolved.Workspace
		}
	}
	if anchorWS == "" {
		anchorWS = fileParent(cleanPath)
	}
	prepared := h.prepareWorktreeFallback(ctx, baseResolved, anchorWS, sessionID, connectionID)
	return prepared.match(ctx, cleanPath)
}
