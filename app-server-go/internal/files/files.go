package files

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/jsoncodec"
	"astrorder.dev/app-server/internal/targetfs"
)

const (
	maxJSONBody          = 1024 * 1024
	maxWriteJSONBody     = 16 << 20 // 16 MiB
	existsPathCacheTTL   = 60 * time.Second
	existsPathCacheMax   = 1024
	existsMaxConcurrency = 8
	headerFileMtimeMs    = "X-Astrorder-File-Mtime-Ms"
)

type Registration struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
	Owner  string `json:"owner"`
}

func Registrations() []Registration {
	return []Registration{
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/files/tree", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/files/search", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/stage", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/mkdir", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/rename", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/delete", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/upload", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/files/exists", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/files/raw", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/system/open-file", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/system/write-file", Auth: "browser", Owner: "go-app"},
	}
}

type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

type Publisher interface {
	Publish(context.Context, string, map[string]any) error
}

type Clipboard interface {
	SetFiles(context.Context, []string) error
}

type FileOpener interface {
	Open(context.Context, string, string) error
}

type Options struct {
	Authorizer  BrowserAuthorizer
	Resolver    *targetfs.Resolver
	Publisher   Publisher
	Clipboard   Clipboard
	Opener      FileOpener
	StagingRoot string
}

type existsCacheOutcome uint8

const (
	existsOutcomeMissing existsCacheOutcome = iota
	existsOutcomeFound
	existsOutcomeForbidden
	existsOutcomeDir
)

type existsCacheEntry struct {
	expiresAt    time.Time
	connectionID string
	outcome      existsCacheOutcome
	resolvedPath string
	modTimeMs    int64
}

func infoModTimeMs(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixMilli()
}

func setFileMtimeHeader(response http.ResponseWriter, modTime time.Time) {
	if ms := infoModTimeMs(modTime); ms > 0 {
		response.Header().Set(headerFileMtimeMs, strconv.FormatInt(ms, 10))
	}
}

type existsPathCache struct {
	mu      sync.Mutex
	entries map[string]existsCacheEntry
}

func (c *existsPathCache) get(key string) (existsCacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return existsCacheEntry{}, false
	}
	entry, ok := c.entries[key]
	if !ok {
		return existsCacheEntry{}, false
	}
	if time.Now().After(entry.expiresAt) {
		delete(c.entries, key)
		return existsCacheEntry{}, false
	}
	return entry, true
}

func (c *existsPathCache) set(key string, entry existsCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]existsCacheEntry)
	}
	if len(c.entries) >= existsPathCacheMax {
		now := time.Now()
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= existsPathCacheMax {
			c.entries = make(map[string]existsCacheEntry)
		}
	}
	c.entries[key] = entry
}

func (c *existsPathCache) invalidateConnection(connectionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return
	}
	if connectionID == "" {
		clear(c.entries)
		return
	}
	for k, v := range c.entries {
		if v.connectionID == connectionID {
			delete(c.entries, k)
		}
	}
}

type Handler struct {
	options         Options
	worktrees       worktreeLookupCache
	existsCache     existsPathCache
	resolveOverride func(context.Context, string, string, string) (targetfs.Resolved, error)
}

func NewHandler(options Options) http.Handler {
	return &Handler{options: options}
}

func (h *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	registration, ok := match(request.Method, request.URL.Path)
	if !ok {
		writeError(response, http.StatusNotFound, "Not Found")
		return
	}
	if h.options.Authorizer == nil {
		writeError(response, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := h.options.Authorizer.AuthorizeBrowser(request); failure != nil {
		writeError(response, failure.Status, failure.Detail)
		return
	}
	if h.options.Resolver == nil && h.resolveOverride == nil {
		writeError(response, http.StatusServiceUnavailable, "Target filesystem is not configured")
		return
	}
	var err error
	switch registration.Path {
	case "/api/v1/files/tree":
		err = h.tree(response, request)
	case "/api/v1/files/search":
		err = h.search(response, request)
	case "/api/v1/files/stage":
		err = h.stage(response, request)
	case "/api/v1/files/mkdir":
		err = h.mkdir(response, request)
	case "/api/v1/files/rename":
		err = h.rename(response, request)
	case "/api/v1/files/delete":
		err = h.delete(response, request)
	case "/api/v1/files/upload":
		err = h.upload(response, request)
	case "/api/v1/files/exists":
		err = h.exists(response, request)
	case "/api/v1/files/raw":
		err = h.raw(response, request)
	case "/api/v1/system/open-file":
		err = h.open(response, request)
	case "/api/v1/system/write-file":
		err = h.write(response, request)
	}
	if err != nil {
		writeTargetError(response, err)
	}
}

func match(method, path string) (Registration, bool) {
	for _, registration := range Registrations() {
		if registration.Path == path && (registration.Method == method || (path == "/api/v1/files/raw" && method == http.MethodHead)) {
			return registration, true
		}
	}
	return Registration{}, false
}

func (h *Handler) resolve(ctx context.Context, workspace, sessionID, connectionID string) (targetfs.Resolved, error) {
	if h.resolveOverride != nil {
		return h.resolveOverride(ctx, workspace, sessionID, connectionID)
	}
	return h.options.Resolver.Resolve(ctx, targetfs.ResolveRequest{
		Workspace: targetfs.CleanPath(workspace), SessionID: strings.TrimSpace(sessionID), ConnectionID: strings.TrimSpace(connectionID),
	})
}

func (h *Handler) resolveWithWorktreeScope(ctx context.Context, workspace, sessionID, connectionID string) (targetfs.Resolved, error) {
	resolved, err := h.resolve(ctx, workspace, sessionID, connectionID)
	if err != nil && isWorkspaceOutOfScopeError(err) && h.options.Resolver != nil {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(ctx, workspace, sessionID, connectionID); ok {
			return wtResolved, nil
		}
	}
	return resolved, err
}

func (h *Handler) tree(response http.ResponseWriter, request *http.Request) error {
	query := request.URL.Query()
	depth := 6
	if raw := query.Get("depth"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			return &targetfs.Error{Status: 422, Code: "invalid_depth", Detail: "depth must be an integer", Err: err}
		}
		depth = value
	}
	hideHidden := queryBool(query.Get("hide_hidden"))
	defaultHome := queryBool(query.Get("default_home"))
	sessionID := strings.TrimSpace(query.Get("session_id"))
	connectionID := strings.TrimSpace(query.Get("connection_id"))
	isLocal := connectionID == "" || connectionID == targetfs.LocalConnectionID
	rawPath := normalizeRemotePOSIXPath(targetfs.CleanPath(query.Get("path")), connectionID)

	if isLocal {
		if expanded, ok := expandLocalTilde(rawPath); ok {
			rawPath = expanded
		}
		if runtime.GOOS == "windows" {
			rawPath = normalizeWindowsDrivePath(rawPath)
		}
	}

	workspace := rawPath
	// On local POSIX hosts, folder pickers requesting default_home start in the
	// current user's home directory when allowed by scope.
	localDefaultedHome := false
	if isLocal && sessionID == "" && workspace == "" && defaultHome && runtime.GOOS != "windows" {
		if home, homeErr := os.UserHomeDir(); homeErr == nil && strings.TrimSpace(home) != "" {
			workspace = filepath.Clean(home)
			localDefaultedHome = true
		}
	}
	// A project picker navigates within the connection's scope, rather than
	// making each visited directory a new scope that hides its parent.
	if sessionID == "" && !isLocal {
		workspace = ""
	}

	var extraRoots []string
	if isLocal && sessionID == "" && (hideHidden || defaultHome) && !h.options.Resolver.HasAllowedRoots() {
		extraRoots = targetfs.LocalBrowseRoots()
	}

	resolved, err := h.options.Resolver.Resolve(request.Context(), targetfs.ResolveRequest{
		Workspace:    workspace,
		SessionID:    sessionID,
		ConnectionID: connectionID,
		ExtraRoots:   extraRoots,
	})
	if err != nil && localDefaultedHome {
		// If user home is outside configured AllowedRoots, gracefully fall back to DefaultWorkspace.
		localDefaultedHome = false
		workspace = ""
		resolved, err = h.options.Resolver.Resolve(request.Context(), targetfs.ResolveRequest{
			Workspace:    "",
			SessionID:    sessionID,
			ConnectionID: connectionID,
			ExtraRoots:   extraRoots,
		})
	}
	if err != nil && isWorkspaceOutOfScopeError(err) {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(request.Context(), workspace, sessionID, connectionID); ok {
			resolved = wtResolved
			err = nil
		}
	}
	if err != nil {
		return err
	}

	listPath := rawPath
	if localDefaultedHome {
		listPath = workspace
	}
	usedRemoteDefaultHome := false
	if !isLocal && resolved.HomeDir != "" {
		if expanded, ok := expandPOSIXTilde(listPath, resolved.HomeDir); ok {
			listPath = expanded
		} else if listPath == "" && defaultHome && (resolved.Workspace == "" || resolved.Workspace == "/") {
			listPath = resolved.HomeDir
			usedRemoteDefaultHome = true
		}
	}

	listReq := targetfs.ListRequest{
		Path:       listPath,
		Depth:      depth,
		RevealPath: targetfs.CleanPath(query.Get("reveal_path")),
		HideHidden: hideHidden,
	}
	result, err := resolved.FileSystem.List(request.Context(), listReq)
	if err != nil && usedRemoteDefaultHome {
		// Fall back to the connection's default root if the inferred home directory does not exist.
		listReq.Path = ""
		result, err = resolved.FileSystem.List(request.Context(), listReq)
	}
	if err != nil {
		return err
	}
	if hideHidden {
		result.Items = filterHiddenEntries(result.Root, result.Items)
	}
	writeJSON(response, http.StatusOK, result)
	return nil
}

func queryBool(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func expandLocalTilde(raw string) (string, bool) {
	if raw != "~" && !strings.HasPrefix(raw, "~/") && !strings.HasPrefix(raw, `~\`) {
		return raw, false
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return raw, false
	}
	if raw == "~" {
		return filepath.Clean(home), true
	}
	return filepath.Join(filepath.Clean(home), raw[2:]), true
}

func expandPOSIXTilde(raw, homeDir string) (string, bool) {
	home := strings.TrimRight(strings.TrimSpace(homeDir), "/")
	if home == "" || (raw != "~" && !strings.HasPrefix(raw, "~/")) {
		return raw, false
	}
	if raw == "~" {
		return home, true
	}
	suffix := strings.TrimLeft(raw[2:], "/")
	if suffix == "" {
		return home, true
	}
	return home + "/" + suffix, true
}

func normalizeWindowsDrivePath(raw string) string {
	if len(raw) == 2 && ((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) && raw[1] == ':' {
		return raw + `\`
	}
	return raw
}

func filterHiddenEntries(parentDir string, entries []targetfs.Entry) []targetfs.Entry {
	if len(entries) == 0 {
		return entries
	}
	filtered := make([]targetfs.Entry, 0, len(entries))
	for _, entry := range entries {
		if targetfs.IsHiddenOrSystemEntry(parentDir, entry.Name, nil) {
			continue
		}
		if entry.Children != nil {
			children := filterHiddenEntries(entry.Path, *entry.Children)
			entry.Children = &children
		}
		filtered = append(filtered, entry)
	}
	return filtered
}

func (h *Handler) search(response http.ResponseWriter, request *http.Request) error {
	query := request.URL.Query()
	limit := 30
	if raw := query.Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			return &targetfs.Error{Status: 422, Code: "invalid_limit", Detail: "limit must be between 1 and 100", Err: err}
		}
		limit = value
	}
	if len(query.Get("q")) > 256 {
		return &targetfs.Error{Status: 422, Code: "invalid_query", Detail: "q must be at most 256 characters"}
	}
	resolved, err := h.resolve(request.Context(), "", query.Get("session_id"), query.Get("connection_id"))
	if err != nil {
		return err
	}
	result, err := resolved.FileSystem.Search(request.Context(), targetfs.SearchRequest{
		Root:          resolved.Workspace,
		Query:         query.Get("q"),
		Limit:         limit,
		IncludeHidden: queryBool(query.Get("include_hidden")),
	})
	if err != nil {
		return err
	}
	writeJSON(response, http.StatusOK, result)
	return nil
}

type stagePayload struct {
	Paths           []string `json:"paths"`
	SessionID       string   `json:"session_id"`
	ConnectionID    string   `json:"connection_id"`
	CopyToClipboard *bool    `json:"copy_to_clipboard"`
}

func (h *Handler) stage(response http.ResponseWriter, request *http.Request) error {
	var payload stagePayload
	if err := decodeJSON(response, request, &payload); err != nil {
		return err
	}
	if len(payload.Paths) == 0 || len(payload.Paths) > 100 {
		return &targetfs.Error{Status: 400, Code: "invalid_paths", Detail: "At least one and at most 100 paths are required"}
	}
	resolved, err := h.resolve(request.Context(), fileParent(targetfs.CleanPath(payload.Paths[0])), payload.SessionID, payload.ConnectionID)
	if err != nil && isWorkspaceOutOfScopeError(err) {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(request.Context(), fileParent(targetfs.CleanPath(payload.Paths[0])), payload.SessionID, payload.ConnectionID); ok {
			resolved = wtResolved
			err = nil
		}
	}
	if err != nil && isMissingPathOrWorkspaceError(err) {
		if strings.TrimSpace(payload.SessionID) != "" {
			if sessionResolved, sErr := h.resolve(request.Context(), "", payload.SessionID, payload.ConnectionID); sErr == nil {
				resolved = sessionResolved
				err = nil
			}
		}
	}
	if err != nil {
		// Even without session_id (or if primary parent dir does not exist), allow staging if
		// every requested path resolves cleanly through a linked Git worktree.
		if isMissingPathOrWorkspaceError(err) {
			staged := make([]string, 0, len(payload.Paths))
			for _, rawPath := range payload.Paths {
				clean := targetfs.CleanPath(rawPath)
				match, found := h.resolveWorktreeFallback(request.Context(), clean, "", payload.SessionID, payload.ConnectionID)
				if !found {
					return err
				}
				dest := ""
				if match.Kind != "local" {
					dest = h.options.StagingRoot
				}
				wtRes, wtErr := match.FileSystem.Stage(request.Context(), targetfs.StageRequest{
					Paths:       []string{match.ResolvedPath},
					Destination: dest,
				})
				if wtErr != nil {
					return wtErr
				}
				staged = append(staged, wtRes.Paths...)
			}
			copyToClipboard := payload.CopyToClipboard == nil || *payload.CopyToClipboard
			clipboardSet := false
			if copyToClipboard && len(staged) > 0 {
				if h.options.Clipboard == nil {
					return &targetfs.Error{Status: 503, Code: "clipboard_unavailable", Detail: "File clipboard is unavailable"}
				}
				if clipErr := h.options.Clipboard.SetFiles(request.Context(), staged); clipErr != nil {
					return &targetfs.Error{Status: 500, Code: "clipboard_failed", Detail: "Failed to copy files to clipboard", Err: clipErr}
				}
				clipboardSet = true
			}
			writeJSON(response, http.StatusOK, map[string]any{"ok": true, "local_paths": staged, "clipboard_set": clipboardSet})
			return nil
		}
		return err
	}
	destination := func() string {
		if resolved.Kind == "local" {
			return ""
		}
		return h.options.StagingRoot
	}()
	staged := make([]string, 0, len(payload.Paths))
	var batchPrimary []string
	flushPrimary := func() error {
		if len(batchPrimary) == 0 {
			return nil
		}
		res, sErr := resolved.FileSystem.Stage(request.Context(), targetfs.StageRequest{Paths: batchPrimary, Destination: destination})
		if sErr != nil {
			return sErr
		}
		staged = append(staged, res.Paths...)
		batchPrimary = batchPrimary[:0]
		return nil
	}
	for _, rawPath := range payload.Paths {
		clean := targetfs.CleanPath(rawPath)
		if info, statErr := resolved.FileSystem.Stat(request.Context(), clean); statErr == nil && !info.IsDir {
			batchPrimary = append(batchPrimary, clean)
			continue
		} else if statErr != nil && targetfs.IsNotFound(statErr) {
			if match, found := h.resolveWorktreeFallback(request.Context(), clean, "", payload.SessionID, payload.ConnectionID); found {
				if err := flushPrimary(); err != nil {
					return err
				}
				wtRes, wtErr := match.FileSystem.Stage(request.Context(), targetfs.StageRequest{
					Paths:       []string{match.ResolvedPath},
					Destination: destination,
				})
				if wtErr != nil {
					return wtErr
				}
				staged = append(staged, wtRes.Paths...)
				continue
			}
		}
		batchPrimary = append(batchPrimary, clean)
	}
	if err := flushPrimary(); err != nil {
		return err
	}
	copyToClipboard := payload.CopyToClipboard == nil || *payload.CopyToClipboard
	clipboardSet := false
	if copyToClipboard && len(staged) > 0 {
		if h.options.Clipboard == nil {
			return &targetfs.Error{Status: 503, Code: "clipboard_unavailable", Detail: "File clipboard is unavailable"}
		}
		if err := h.options.Clipboard.SetFiles(request.Context(), staged); err != nil {
			return &targetfs.Error{Status: 500, Code: "clipboard_failed", Detail: "Failed to copy files to clipboard", Err: err}
		}
		clipboardSet = true
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "local_paths": staged, "clipboard_set": clipboardSet})
	return nil
}

func (h *Handler) mkdir(response http.ResponseWriter, request *http.Request) error {
	var payload struct {
		ParentPath   string `json:"parent_path"`
		Name         string `json:"name"`
		SessionID    string `json:"session_id"`
		ConnectionID string `json:"connection_id"`
	}
	if err := decodeJSON(response, request, &payload); err != nil {
		return err
	}
	parent := normalizeRemotePOSIXPath(targetfs.CleanPath(payload.ParentPath), payload.ConnectionID)
	resolved, err := h.resolveWithWorktreeScope(request.Context(), parent, payload.SessionID, payload.ConnectionID)
	if err != nil {
		return err
	}
	result, err := resolved.FileSystem.Mkdir(request.Context(), targetfs.MkdirRequest{Parent: parent, Name: payload.Name})
	if err != nil {
		return err
	}
	if err := h.publish(request.Context(), "files.changed", map[string]any{"action": "mkdir", "path": result.Path, "connection_id": resolved.ConnectionID}); err != nil {
		return err
	}
	writeJSON(response, http.StatusOK, map[string]any{"ok": true, "path": result.Path})
	return nil
}

func (h *Handler) exists(response http.ResponseWriter, request *http.Request) error {
	var payload struct {
		Workspace    string   `json:"workspace"`
		Paths        []string `json:"paths"`
		SessionID    string   `json:"session_id"`
		ConnectionID string   `json:"connection_id"`
		Fresh        bool     `json:"fresh,omitempty"`
	}
	if err := decodeJSON(response, request, &payload); err != nil {
		return err
	}
	if (strings.TrimSpace(payload.Workspace) == "" && strings.TrimSpace(payload.SessionID) == "") || len(payload.Paths) > 100 {
		return &targetfs.Error{Status: 400, Code: "invalid_file_path", Detail: "Invalid file path"}
	}
	for _, raw := range payload.Paths {
		if raw == "" || len(raw) > 1024 || strings.ContainsRune(raw, 0) {
			return &targetfs.Error{Status: 400, Code: "invalid_file_path", Detail: "Invalid file path"}
		}
	}
	resolved, err := h.resolve(request.Context(), payload.Workspace, payload.SessionID, payload.ConnectionID)
	if err != nil && isWorkspaceOutOfScopeError(err) {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(request.Context(), payload.Workspace, payload.SessionID, payload.ConnectionID); ok {
			resolved = wtResolved
			err = nil
		}
	}
	if err != nil {
		return err
	}

	type itemResult struct {
		exists       bool
		resolvedPath string
		modTimeMs    int64
		err          error
	}
	results := make([]itemResult, len(payload.Paths))
	if len(payload.Paths) > 0 {
		shadowCount := len(targetfs.ShadowCheckoutsForRepo(resolved.ConnectionID, resolved.Workspace))
		cachePrefix := resolved.ConnectionID + "\x00" + resolved.Workspace + "\x00" + payload.SessionID + "\x00" + strconv.Itoa(shadowCount) + "\x00"

		var (
			fallbackOnce sync.Once
			preparedWT   *preparedWorktreeFallback
		)
		getFallback := func(ctx context.Context) *preparedWorktreeFallback {
			fallbackOnce.Do(func() {
				baseRes := resolved
				if strings.TrimSpace(payload.SessionID) != "" {
					if r, rErr := h.resolve(ctx, "", payload.SessionID, payload.ConnectionID); rErr == nil {
						baseRes = r
					}
				}
				anchorWS := resolved.Workspace
				if baseRes.Workspace != "" {
					anchorWS = baseRes.Workspace
				}
				preparedWT = h.prepareWorktreeFallback(ctx, baseRes, anchorWS, payload.SessionID, payload.ConnectionID)
			})
			return preparedWT
		}

		ctx := request.Context()
		workers := existsMaxConcurrency
		if len(payload.Paths) < workers {
			workers = len(payload.Paths)
		}
		sem := make(chan struct{}, workers)
		var wg sync.WaitGroup
		for i, raw := range payload.Paths {
			wg.Add(1)
			go func(idx int, rawPath string) {
				defer wg.Done()
				candidate := targetfs.CleanPath(rawPath)
				if !filepath.IsAbs(candidate) && !strings.HasPrefix(candidate, "/") {
					candidate = joinTargetPath(resolved.Workspace, candidate)
				}
				cacheKey := cachePrefix + candidate
				if !payload.Fresh {
					if cached, ok := h.existsCache.get(cacheKey); ok {
						if cached.outcome == existsOutcomeFound {
							results[idx] = itemResult{
								exists:       true,
								resolvedPath: cached.resolvedPath,
								modTimeMs:    cached.modTimeMs,
							}
						}
						return
					}
				}

				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					results[idx] = itemResult{err: ctx.Err()}
					return
				}

				info, statErr := resolved.FileSystem.Stat(ctx, candidate)
				if statErr == nil && !info.IsDir {
					modTimeMs := infoModTimeMs(info.ModTime)
					h.existsCache.set(cacheKey, existsCacheEntry{
						expiresAt:    time.Now().Add(existsPathCacheTTL),
						connectionID: resolved.ConnectionID,
						outcome:      existsOutcomeFound,
						modTimeMs:    modTimeMs,
					})
					results[idx] = itemResult{exists: true, modTimeMs: modTimeMs}
					return
				}
				if statErr != nil && targetfs.IsNotFound(statErr) {
					if match, found := getFallback(ctx).match(ctx, candidate); found {
						modTimeMs := infoModTimeMs(match.Info.ModTime)
						h.existsCache.set(cacheKey, existsCacheEntry{
							expiresAt:    time.Now().Add(existsPathCacheTTL),
							connectionID: resolved.ConnectionID,
							outcome:      existsOutcomeFound,
							resolvedPath: match.ResolvedPath,
							modTimeMs:    modTimeMs,
						})
						results[idx] = itemResult{
							exists:       true,
							resolvedPath: match.ResolvedPath,
							modTimeMs:    modTimeMs,
						}
						return
					}
					if ctx.Err() == nil {
						h.existsCache.set(cacheKey, existsCacheEntry{
							expiresAt:    time.Now().Add(existsPathCacheTTL),
							connectionID: resolved.ConnectionID,
							outcome:      existsOutcomeMissing,
						})
					}
					return
				}
				if statErr != nil && targetfs.IsForbidden(statErr) {
					h.existsCache.set(cacheKey, existsCacheEntry{
						expiresAt:    time.Now().Add(existsPathCacheTTL),
						connectionID: resolved.ConnectionID,
						outcome:      existsOutcomeForbidden,
					})
					return
				}
				if statErr != nil {
					results[idx] = itemResult{err: statErr}
					return
				}
				// Directory paths are not files; skip them like forbidden/missing entries instead of failing the batch.
				h.existsCache.set(cacheKey, existsCacheEntry{
					expiresAt:    time.Now().Add(existsPathCacheTTL),
					connectionID: resolved.ConnectionID,
					outcome:      existsOutcomeDir,
				})
			}(i, raw)
		}
		wg.Wait()
	}

	existing := make([]string, 0)
	resolvedMap := make(map[string]string)
	mtimesMap := make(map[string]int64)
	for i, res := range results {
		if res.err != nil {
			return res.err
		}
		if res.exists {
			raw := payload.Paths[i]
			existing = append(existing, raw)
			if res.resolvedPath != "" {
				resolvedMap[raw] = res.resolvedPath
			}
			if res.modTimeMs > 0 {
				mtimesMap[raw] = res.modTimeMs
			}
		}
	}
	respBody := map[string]any{"existing": existing}
	if len(resolvedMap) > 0 {
		respBody["resolved_paths"] = resolvedMap
	}
	if len(mtimesMap) > 0 {
		respBody["mtimes"] = mtimesMap
	}
	writeJSON(response, http.StatusOK, respBody)
	return nil
}

func mediaContentTypeFallback(name, detected string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".tsv":
		return "text/tab-separated-values; charset=utf-8"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ogv":
		return "video/ogg"
	case ".mkv":
		return "video/x-matroska"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	case ".ogg":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".opus":
		return "audio/opus"
	case ".srt":
		return "text/plain; charset=utf-8"
	case ".vtt":
		return "text/vtt; charset=utf-8"
	}
	if strings.TrimSpace(detected) != "" {
		return detected
	}
	return "application/octet-stream"
}

const rawActiveDocumentCSP = "sandbox; default-src 'none'; img-src 'self' data: blob:; style-src 'unsafe-inline'"

func applyRawSecurityHeaders(response http.ResponseWriter, fileName, contentType string) {
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("Referrer-Policy", "no-referrer")
	if isScriptableDocumentType(fileName, contentType) {
		response.Header().Set("Content-Security-Policy", rawActiveDocumentCSP)
	}
}

func isScriptableDocumentType(fileName, contentType string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(fileName))) {
	case ".html", ".htm", ".xhtml", ".xht", ".shtml", ".shtm",
		".svg", ".svgz",
		".xml", ".xsl", ".xslt", ".xsd", ".dtd", ".rdf", ".rss", ".atom", ".mathml", ".mml", ".xul",
		".mhtml", ".mht",
		".swf":
		return true
	}

	rawCT := strings.TrimSpace(contentType)
	if rawCT == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(rawCT)
	if err != nil {
		if semi := strings.IndexByte(rawCT, ';'); semi >= 0 {
			mediaType = rawCT[:semi]
		} else {
			mediaType = rawCT
		}
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	switch mediaType {
	case "text/html",
		"application/xhtml+xml",
		"image/svg+xml",
		"text/xml",
		"application/xml",
		"text/xsl",
		"application/xslt+xml",
		"application/rss+xml",
		"application/atom+xml",
		"application/rdf+xml",
		"application/mathml+xml",
		"application/vnd.mozilla.xul+xml",
		"multipart/related",
		"message/rfc822",
		"application/x-mimearchive",
		"application/x-shockwave-flash":
		return true
	}
	return strings.HasSuffix(mediaType, "+xml")
}

// parseSingleByteRange parses an RFC 9110 single byte range header ("bytes=start-end",
// "bytes=start-", or "bytes=-suffix"). ok=false means ignore Range (treat as full 200);
// unsatisfiable=true means respond 416 Range Not Satisfiable.
func parseSingleByteRange(header string, totalSize int64) (start, end int64, ok bool, unsatisfiable bool) {
	trimmed := strings.TrimSpace(header)
	if !strings.HasPrefix(trimmed, "bytes=") {
		return 0, 0, false, false
	}
	spec := strings.TrimSpace(strings.TrimPrefix(trimmed, "bytes="))
	if spec == "" || strings.Contains(spec, ",") {
		// Multi-range requests are rare for media; fall back cleanly to 200 full response.
		return 0, 0, false, false
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return 0, 0, false, false
	}
	if totalSize <= 0 {
		return 0, 0, false, true
	}
	startStr := strings.TrimSpace(spec[:dash])
	endStr := strings.TrimSpace(spec[dash+1:])
	if startStr == "" {
		suffix, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || suffix <= 0 {
			return 0, 0, false, true
		}
		if suffix >= totalSize {
			return 0, totalSize - 1, true, false
		}
		return totalSize - suffix, totalSize - 1, true, false
	}
	parsedStart, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || parsedStart < 0 {
		return 0, 0, false, true
	}
	if parsedStart >= totalSize {
		return 0, 0, false, true
	}
	if endStr == "" {
		return parsedStart, totalSize - 1, true, false
	}
	parsedEnd, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || parsedEnd < parsedStart {
		return 0, 0, false, true
	}
	if parsedEnd >= totalSize {
		parsedEnd = totalSize - 1
	}
	return parsedStart, parsedEnd, true, false
}

func (h *Handler) raw(response http.ResponseWriter, request *http.Request) error {
	query := request.URL.Query()
	reqPath := targetfs.CleanPath(query.Get("path"))
	if reqPath == "" {
		return &targetfs.Error{Status: 422, Code: "path_required", Detail: "path is required"}
	}
	sessionID := query.Get("session_id")
	connectionID := query.Get("connection_id")
	reqPath = normalizeRemotePOSIXPath(reqPath, connectionID)
	resolved, err := h.resolve(request.Context(), fileParent(reqPath), sessionID, connectionID)
	if err != nil && isWorkspaceOutOfScopeError(err) {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(request.Context(), fileParent(reqPath), sessionID, connectionID); ok {
			resolved = wtResolved
			err = nil
		}
	}
	var targetFS targetfs.FileSystem
	targetPath := reqPath
	if err != nil {
		if isMissingPathOrWorkspaceError(err) {
			if match, found := h.resolveWorktreeFallback(request.Context(), reqPath, "", sessionID, connectionID); found {
				targetFS = match.FileSystem
				targetPath = match.ResolvedPath
				setWorktreeHeaders(response, match)
				err = nil
			}
		}
		if err != nil {
			return err
		}
	} else {
		targetFS = resolved.FileSystem
		// Check primary path first; if missing (404), fall back to linked Git worktrees of the same repo.
		if primaryInfo, statErr := targetFS.Stat(request.Context(), targetPath); statErr != nil && targetfs.IsNotFound(statErr) {
			if match, found := h.resolveWorktreeFallback(request.Context(), targetPath, "", sessionID, connectionID); found {
				targetFS = match.FileSystem
				targetPath = match.ResolvedPath
				setWorktreeHeaders(response, match)
			}
		} else if statErr == nil && primaryInfo.IsDir {
			return &targetfs.Error{Status: 404, Code: "file_not_found", Detail: "File was not found"}
		}
	}

	download := parseBool(query.Get("download"))
	rangeHeader := strings.TrimSpace(request.Header.Get("Range"))

	// Fast HEAD path for remote/non-seekable targets or any target to avoid opening body needlessly.
	if request.Method == http.MethodHead {
		info, statErr := targetFS.Stat(request.Context(), targetPath)
		if statErr != nil {
			return statErr
		}
		if info.IsDir {
			return &targetfs.Error{Status: 404, Code: "file_not_found", Detail: "File was not found"}
		}
		ct := mediaContentTypeFallback(info.Name, mime.TypeByExtension(filepath.Ext(info.Name)))
		response.Header().Set("Content-Type", ct)
		applyRawSecurityHeaders(response, info.Name, ct)
		response.Header().Set("Accept-Ranges", "bytes")
		response.Header().Set("Content-Length", strconv.FormatInt(info.Size, 10))
		setFileMtimeHeader(response, info.ModTime)
		if download {
			response.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": info.Name}))
		}
		response.WriteHeader(http.StatusOK)
		return nil
	}

	// Remote/Range-capable path when the client asks for a byte range (video streaming/seeking & iOS Safari).
	if rangeHeader != "" {
		if rangeReader, supportsRange := targetFS.(targetfs.RangeReader); supportsRange {
			info, statErr := targetFS.Stat(request.Context(), targetPath)
			if statErr != nil {
				return statErr
			}
			if info.IsDir {
				return &targetfs.Error{Status: 404, Code: "file_not_found", Detail: "File was not found"}
			}
			start, end, ok, unsatisfiable := parseSingleByteRange(rangeHeader, info.Size)
			if unsatisfiable {
				response.Header().Set("Accept-Ranges", "bytes")
				response.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", info.Size))
				response.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return nil
			}
			if ok {
				chunkLen := end - start + 1
				result, rangeErr := rangeReader.ReadRange(request.Context(), targetPath, start, chunkLen)
				if rangeErr != nil {
					var targetErr *targetfs.Error
					// Backward compatibility when an older remote helper does not implement read_range yet.
					if errors.As(rangeErr, &targetErr) && targetErr.Code == "unsupported_action" {
						full, fullErr := targetFS.Read(request.Context(), targetPath)
						if fullErr != nil {
							return fullErr
						}
						defer full.Reader.Close()
						if start > 0 {
							if _, skipErr := io.CopyN(io.Discard, full.Reader, start); skipErr != nil {
								return skipErr
							}
						}
						ct := mediaContentTypeFallback(full.Info.Name, full.ContentType)
						response.Header().Set("Content-Type", ct)
						applyRawSecurityHeaders(response, full.Info.Name, ct)
						response.Header().Set("Accept-Ranges", "bytes")
						response.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, info.Size))
						response.Header().Set("Content-Length", strconv.FormatInt(chunkLen, 10))
						if download {
							response.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": full.Info.Name}))
						}
						response.WriteHeader(http.StatusPartialContent)
						_, err = copyHTTP(request.Context(), response, io.LimitReader(full.Reader, chunkLen))
						return err
					}
					return rangeErr
				}
				defer result.Reader.Close()
				ct := mediaContentTypeFallback(result.Info.Name, result.ContentType)
				response.Header().Set("Content-Type", ct)
				applyRawSecurityHeaders(response, result.Info.Name, ct)
				response.Header().Set("Accept-Ranges", "bytes")
				response.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, info.Size))
				response.Header().Set("Content-Length", strconv.FormatInt(chunkLen, 10))
				if download {
					response.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": result.Info.Name}))
				}
				response.WriteHeader(http.StatusPartialContent)
				_, err = copyHTTP(request.Context(), response, result.Reader)
				return err
			}
		}
	}

	result, err := targetFS.Read(request.Context(), targetPath)
	if err != nil {
		return err
	}
	defer result.Reader.Close()
	contentType := mediaContentTypeFallback(result.Info.Name, result.ContentType)
	response.Header().Set("Content-Type", contentType)
	applyRawSecurityHeaders(response, result.Info.Name, contentType)
	response.Header().Set("Accept-Ranges", "bytes")
	setFileMtimeHeader(response, result.Info.ModTime)
	if download {
		response.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": result.Info.Name}))
	}
	if seeker, ok := result.Reader.(io.ReadSeeker); ok && !download {
		http.ServeContent(response, request, result.Info.Name, result.Info.ModTime, seeker)
		return nil
	}
	response.Header().Set("Content-Length", strconv.FormatInt(result.Info.Size, 10))
	response.WriteHeader(http.StatusOK)
	_, err = copyHTTP(request.Context(), response, result.Reader)
	return err
}

func (h *Handler) open(response http.ResponseWriter, request *http.Request) error {
	var payload struct {
		Path         string `json:"path"`
		Action       string `json:"action"`
		SessionID    string `json:"session_id,omitempty"`
		ConnectionID string `json:"connection_id,omitempty"`
	}
	if err := decodeJSON(response, request, &payload); err != nil {
		return err
	}
	reqPath := targetfs.CleanPath(payload.Path)
	if reqPath == "" {
		return &targetfs.Error{Status: 400, Code: "path_required", Detail: "Path is required"}
	}
	action := payload.Action
	if action == "" {
		action = "open"
	}
	if action != "open" && action != "reveal" {
		return &targetfs.Error{Status: 400, Code: "invalid_action", Detail: "Unsupported open action"}
	}
	if h.options.Opener == nil {
		return &targetfs.Error{Status: 503, Code: "opener_unavailable", Detail: "System file opener is unavailable"}
	}

	connID := strings.TrimSpace(payload.ConnectionID)
	sessionID := strings.TrimSpace(payload.SessionID)
	if connID == "" && sessionID == "" {
		connID = targetfs.LocalConnectionID
	}

	resolved, err := h.resolve(request.Context(), fileParent(reqPath), sessionID, connID)
	if err != nil && isWorkspaceOutOfScopeError(err) {
		if wtResolved, ok := h.resolveLinkedWorktreeScope(request.Context(), fileParent(reqPath), sessionID, connID); ok {
			resolved = wtResolved
			err = nil
		}
	}
	if err != nil && isMissingPathOrWorkspaceError(err) && sessionID != "" {
		if sessionResolved, sErr := h.resolve(request.Context(), "", sessionID, connID); sErr == nil {
			resolved = sessionResolved
			err = nil
		}
	}

	var (
		targetFS   targetfs.FileSystem
		targetKind string
		info       targetfs.Info
	)
	if err != nil {
		if isMissingPathOrWorkspaceError(err) {
			if match, found := h.resolveWorktreeFallback(request.Context(), reqPath, "", sessionID, connID); found {
				targetFS = match.FileSystem
				targetKind = match.Kind
				info = match.Info
				err = nil
			}
		}
		if err != nil {
			return err
		}
	} else {
		targetFS = resolved.FileSystem
		targetKind = resolved.Kind
		info, err = targetFS.Stat(request.Context(), reqPath)
		if err != nil && targetfs.IsNotFound(err) {
			if match, found := h.resolveWorktreeFallback(request.Context(), reqPath, "", sessionID, connID); found {
				targetFS = match.FileSystem
				targetKind = match.Kind
				info = match.Info
				err = nil
			}
		}
		if err != nil {
			return err
		}
	}

	openPath := info.Path
	staged := false
	if targetKind != "local" {
		if info.IsDir {
			return &targetfs.Error{Status: 400, Code: "directory_not_supported", Detail: "远程目录不支持直接用本机默认应用打开，请选择具体文件"}
		}
		if h.options.StagingRoot != "" {
			_ = os.MkdirAll(h.options.StagingRoot, 0o700)
		}
		stageRes, stageErr := targetFS.Stage(request.Context(), targetfs.StageRequest{
			Paths:       []string{info.Path},
			Destination: h.options.StagingRoot,
		})
		if stageErr != nil {
			return stageErr
		}
		if len(stageRes.Paths) == 0 || strings.TrimSpace(stageRes.Paths[0]) == "" {
			return &targetfs.Error{Status: 500, Code: "stage_failed", Detail: "Failed to stage remote file for local open"}
		}
		openPath = stageRes.Paths[0]
		staged = true
	}

	if err := h.options.Opener.Open(request.Context(), openPath, action); err != nil {
		return &targetfs.Error{Status: 500, Code: "open_failed", Detail: "Failed to open file", Err: err}
	}
	resp := map[string]any{"status": "ok", "opened": openPath}
	if staged {
		resp["staged"] = true
	}
	writeJSON(response, http.StatusOK, resp)
	return nil
}

var writeExtensions = map[string]bool{
	".drawio": true, ".xml": true, ".svg": true, ".json": true, ".jsonc": true, ".json5": true, ".jsonl": true, ".ndjson": true,
	".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true, ".org": true, ".tex": true, ".bib": true,
	".py": true, ".pyi": true, ".ts": true, ".tsx": true, ".mts": true, ".cts": true,
	".js": true, ".jsx": true, ".mjs": true, ".cjs": true, ".vue": true, ".svelte": true, ".astro": true,
	".rs": true, ".go": true, ".java": true, ".kt": true, ".kts": true, ".swift": true, ".scala": true, ".cs": true,
	".rb": true, ".php": true, ".lua": true, ".dart": true, ".zig": true, ".r": true, ".jl": true, ".pl": true, ".pm": true,
	".ex": true, ".exs": true, ".erl": true, ".hrl": true, ".clj": true, ".cljs": true, ".hs": true, ".ml": true, ".mli": true,
	".fs": true, ".fsx": true, ".groovy": true, ".gradle": true, ".nim": true, ".odin": true, ".gleam": true,
	".c": true, ".cpp": true, ".cc": true, ".cxx": true, ".h": true, ".hpp": true, ".hh": true, ".hxx": true, ".m": true, ".mm": true,
	".css": true, ".scss": true, ".sass": true, ".less": true, ".styl": true, ".html": true, ".htm": true, ".xhtml": true,
	".sql": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true, ".conf": true, ".cfg": true, ".properties": true,
	".csv": true, ".tsv": true, ".log": true, ".diff": true, ".patch": true, ".mod": true, ".sum": true, ".lock": true,
	".proto": true, ".graphql": true, ".gql": true, ".prisma": true, ".tf": true, ".tfvars": true, ".hcl": true, ".nix": true, ".cue": true, ".cmake": true, ".mk": true,
	".sh": true, ".bash": true, ".zsh": true, ".fish": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true,
	".env": true, ".dockerfile": true, ".dockerignore": true, ".gitignore": true, ".gitattributes": true, ".editorconfig": true,
	".mmd": true, ".mermaid": true, ".excalidraw": true, ".dot": true, ".gv": true, ".puml": true, ".d2": true,
	".srt": true, ".vtt": true, ".service": true, ".plist": true, ".tmpl": true, ".tpl": true, ".gotmpl": true, ".j2": true,
	".glsl": true, ".wgsl": true, ".hlsl": true, ".vert": true, ".frag": true, ".sol": true, ".obj": true, ".mtl": true,
}

var blockedWriteExtensions = map[string]bool{
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true, ".o": true, ".a": true, ".lib": true, ".msi": true, ".dmg": true, ".iso": true, ".deb": true, ".rpm": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".ico": true, ".tif": true, ".tiff": true, ".avif": true, ".heic": true, ".psd": true,
	".pdf": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true, ".epub": true,
	".zip": true, ".tar": true, ".gz": true, ".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".rar": true, ".zst": true,
	".wasm": true, ".class": true, ".jar": true, ".war": true, ".ear": true, ".pyc": true, ".pyo": true, ".whl": true,
	".db": true, ".sqlite": true, ".sqlite3": true, ".parquet": true,
	".mp3": true, ".mp4": true, ".m4a": true, ".m4v": true, ".mov": true, ".avi": true, ".mkv": true, ".webm": true, ".wav": true, ".flac": true, ".ogg": true, ".ogv": true, ".aac": true, ".opus": true,
	".ttf": true, ".otf": true, ".woff": true, ".woff2": true, ".eot": true,
}

var writeFilenames = map[string]bool{
	"makefile": true, "gnumakefile": true, "dockerfile": true, "containerfile": true,
	"jenkinsfile": true, "vagrantfile": true, "procfile": true, "brewfile": true,
	"gemfile": true, "rakefile": true, "podfile": true, "fastfile": true,
	"justfile": true, "taskfile": true, "caddyfile": true, "earthfile": true,
	"license": true, "licence": true, "readme": true, "changelog": true,
	"codeowners": true, "authors": true, "notice": true, "contributing": true,
	"security": true, "cmakelists.txt": true, "build": true, "workspace": true,
	".gitignore": true, ".gitattributes": true, ".gitmodules": true, ".dockerignore": true,
	".editorconfig": true, ".npmignore": true, ".prettierignore": true, ".eslintignore": true,
	".helmignore": true, ".env": true, ".bashrc": true, ".zshrc": true, ".profile": true,
	".bash_profile": true, ".zprofile": true, ".npmrc": true, ".yarnrc": true, ".nvmrc": true,
	".prettierrc": true, ".eslintrc": true, ".babelrc": true, ".clang-format": true, ".clang-tidy": true,
	".tool-versions": true, ".python-version": true, ".node-version": true, ".ruby-version": true, ".go-version": true,
}

func isAllowedWritePath(rawPath string) bool {
	base := rawPath
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	lowerBase := strings.ToLower(strings.TrimSpace(base))
	if lowerBase == "" || lowerBase == "." || lowerBase == ".." {
		return false
	}
	ext := strings.ToLower(path.Ext(lowerBase))
	if blockedWriteExtensions[ext] {
		return false
	}
	if writeExtensions[ext] || writeFilenames[lowerBase] {
		return true
	}
	for _, prefix := range []string{
		".env.", "dockerfile.", "makefile.", "containerfile.", "jenkinsfile.", "vagrantfile.",
		"readme.", "license.", "licence.", "changelog.",
	} {
		if strings.HasPrefix(lowerBase, prefix) {
			return true
		}
	}
	for _, suffix := range []string{
		".env.example", ".env.local", ".env.sample", ".env.template",
	} {
		if strings.HasSuffix(lowerBase, suffix) {
			return true
		}
	}
	return false
}

func readFileSHA256(ctx context.Context, filesystem targetfs.FileSystem, filePath string) (string, error) {
	readRes, err := filesystem.Read(ctx, filePath)
	if err != nil {
		return "", err
	}
	defer readRes.Reader.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, readRes.Reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func (h *Handler) write(response http.ResponseWriter, request *http.Request) error {
	var payload struct {
		Path            string  `json:"path"`
		Content         *string `json:"content"`
		SessionID       string  `json:"session_id"`
		ConnectionID    string  `json:"connection_id"`
		ExpectedMtimeMs *int64  `json:"expected_mtime_ms,omitempty"`
		ExpectedSHA256  string  `json:"expected_sha256,omitempty"`
	}
	if err := decodeJSONWithLimit(response, request, maxWriteJSONBody, &payload); err != nil {
		return err
	}
	targetPath := normalizeRemotePOSIXPath(targetfs.CleanPath(payload.Path), payload.ConnectionID)
	if targetPath == "" || payload.Content == nil {
		return &targetfs.Error{Status: 400, Code: "path_content_required", Detail: "Path and content are required"}
	}
	if !isAllowedWritePath(targetPath) {
		return &targetfs.Error{Status: 403, Code: "extension_not_allowed", Detail: fmt.Sprintf("Extension %s is not allowed for write", filepath.Ext(targetPath))}
	}
	content := *payload.Content
	if strings.IndexByte(content, 0) >= 0 || !utf8.ValidString(content) {
		return &targetfs.Error{Status: 400, Code: "invalid_text_content", Detail: "File content contains NUL bytes or invalid UTF-8"}
	}
	resolved, err := h.resolveWithWorktreeScope(request.Context(), fileParent(targetPath), payload.SessionID, payload.ConnectionID)
	if err != nil {
		return err
	}

	writeMode := fs.FileMode(0o600)
	existingInfo, statErr := resolved.FileSystem.Stat(request.Context(), targetPath)
	if statErr == nil {
		if existingInfo.IsDir {
			return &targetfs.Error{Status: 400, Code: "is_directory", Detail: "Cannot write text content to a directory"}
		}
		if perm := existingInfo.Mode.Perm(); perm != 0 {
			writeMode = perm
		}
		expectedSHA := strings.ToLower(strings.TrimSpace(payload.ExpectedSHA256))
		checkMtime := payload.ExpectedMtimeMs != nil
		checkSHA := expectedSHA != ""
		if checkMtime || checkSHA {
			currentMtimeMs := infoModTimeMs(existingInfo.ModTime)
			currentSHA := ""
			conflict := false
			if checkMtime && currentMtimeMs != *payload.ExpectedMtimeMs {
				conflict = true
			}
			if checkSHA || conflict {
				if sha, shaErr := readFileSHA256(request.Context(), resolved.FileSystem, targetPath); shaErr == nil {
					currentSHA = sha
				}
			}
			if checkSHA && currentSHA != expectedSHA {
				conflict = true
			}
			if conflict {
				writeJSON(response, http.StatusConflict, map[string]any{
					"detail":           "文件已被外部修改，请刷新或确认覆盖",
					"code":             "file_conflict",
					"current_mtime_ms": currentMtimeMs,
					"current_sha256":   currentSHA,
				})
				return nil
			}
		}
	} else if !targetfs.IsNotFound(statErr) {
		return statErr
	}

	info, err := resolved.FileSystem.WriteAtomic(request.Context(), targetPath, strings.NewReader(content), writeMode)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(content))
	writtenSHA := hex.EncodeToString(sum[:])
	if err := h.publish(request.Context(), "files.changed", map[string]any{"action": "write", "path": info.Path, "connection_id": resolved.ConnectionID}); err != nil {
		return err
	}
	writeJSON(response, http.StatusOK, map[string]any{
		"status":   "ok",
		"path":     info.Path,
		"mtime_ms": infoModTimeMs(info.ModTime),
		"sha256":   writtenSHA,
	})
	return nil
}

func (h *Handler) publish(ctx context.Context, event string, data map[string]any) error {
	if event == "files.changed" {
		connID, _ := data["connection_id"].(string)
		h.existsCache.invalidateConnection(connID)
	}
	if h.options.Publisher == nil {
		return nil
	}
	if err := h.options.Publisher.Publish(ctx, event, data); err != nil {
		return &targetfs.Error{Status: 500, Code: "publish_failed", Detail: "File change could not be published", Err: err}
	}
	return nil
}

func decodeJSON(response http.ResponseWriter, request *http.Request, destination any) error {
	return decodeJSONWithLimit(response, request, maxJSONBody, destination)
}

func decodeJSONWithLimit(response http.ResponseWriter, request *http.Request, limit int64, destination any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(response, request.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON", Err: err}
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return &targetfs.Error{Status: 400, Code: "invalid_json", Detail: "Invalid JSON"}
	}
	return nil
}

func writeTargetError(response http.ResponseWriter, err error) {
	var target *targetfs.Error
	if errors.As(err, &target) {
		writeError(response, target.Status, target.Detail)
		return
	}
	if errors.Is(err, context.Canceled) {
		writeError(response, 499, "Request cancelled")
		return
	}
	writeError(response, http.StatusInternalServerError, "Internal server error")
}

func writeError(response http.ResponseWriter, status int, detail string) {
	writeJSON(response, status, map[string]string{"detail": detail})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	if err := jsoncodec.MarshalWrite(response, value); err == nil {
		_, _ = response.Write([]byte{'\n'})
	}
}

func parseBool(value string) bool {
	parsed, _ := strconv.ParseBool(value)
	return parsed
}

func copyHTTP(ctx context.Context, destination io.Writer, source io.Reader) (int64, error) {
	buffer := make([]byte, 128*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		length, readErr := source.Read(buffer)
		if length > 0 {
			written, writeErr := destination.Write(buffer[:length])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
		}
		if errors.Is(readErr, io.EOF) {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

type NativeOpener struct{}

func (NativeOpener) Open(ctx context.Context, path, action string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The system window outlives this HTTP request. CommandContext would kill
	// the launcher as soon as ServeHTTP returns and cancels the request.
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		winPath := filepath.FromSlash(filepath.Clean(path))
		if action == "reveal" && !isDirectory(winPath) {
			command = exec.Command("explorer.exe", "/select,", winPath)
		} else {
			command = exec.Command("explorer.exe", winPath)
		}
	case "darwin":
		if action == "reveal" && !isDirectory(path) {
			command = exec.Command("open", "-R", path)
		} else {
			command = exec.Command("open", path)
		}
	default:
		target := path
		if action == "reveal" && !isDirectory(path) {
			target = filepath.Dir(path)
		}
		command = exec.Command("xdg-open", target)
	}
	configureProcess(command)
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func URLPath(value string) string {
	decoded, err := url.PathUnescape(value)
	if err != nil {
		return value
	}
	return targetfs.CleanPath(decoded)
}
