package git

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"astrorder.dev/app-server/internal/targetfs"
)

func (h *Handler) publishWorktreesChanged(request *http.Request, resolved targetfs.Resolved, workspace string) {
	if h.options.Publisher == nil {
		return
	}
	if workspace == "" {
		workspace = resolved.Workspace
	}
	_ = h.options.Publisher.Publish(request.Context(), "git.worktrees.changed", map[string]any{
		"workspace":     workspace,
		"connection_id": resolved.ConnectionID,
	})
}

func (h *Handler) listWorktrees(response http.ResponseWriter, request *http.Request) error {
	query := request.URL.Query()
	sessionID := query.Get("session_id")
	connectionID := query.Get("connection_id")
	resolved, err := h.resolve(request, query.Get("workspace"), sessionID, connectionID)
	if err != nil {
		return err
	}
	includeStatuses := query.Get("include_statuses") != "0" && query.Get("include_statuses") != "false"
	bypassCache := query.Get("refresh") == "1" || query.Get("refresh") == "true"
	candidatePaths := parseCandidatePathsQuery(query["candidate_path"], query.Get("candidate_paths"))
	cacheKey := "worktrees\x00" + resolved.ConnectionID + "\x00" + resolved.Workspace + "\x00" + strconv.FormatBool(includeStatuses)
	if len(candidatePaths) > 0 {
		sortedCandidates := append([]string(nil), candidatePaths...)
		sort.Strings(sortedCandidates)
		cacheKey += "\x00" + strings.Join(sortedCandidates, "\x01")
	}
	payload, err := h.cachedSingleflightSWR(
		request.Context(),
		resolved.ConnectionID,
		cacheKey,
		gitWorktreesCacheTTL,
		gitWorktreesStaleTTL,
		bypassCache,
		func(ctx context.Context) (any, error) {
			res, runErr := runGit(ctx, resolved, targetfs.GitRequest{
				Operation:       targetfs.GitWorktreeList,
				Workspace:       resolved.Workspace,
				IncludeStatuses: includeStatuses,
			})
			if runErr != nil {
				return nil, runErr
			}
			var out targetfs.WorktreeListWire
			if unmarshalErr := json.Unmarshal(res.Stdout, &out); unmarshalErr != nil {
				return nil, &targetfs.Error{Status: 502, Code: "invalid_worktree_list", Detail: "无法解析 Git Worktree 列表", Err: unmarshalErr}
			}
			if out.IsGitRepo {
				h.enrichWithShadowClones(ctx, resolved, &out, candidatePaths, sessionID, connectionID)
			}
			return out, nil
		},
	)
	if err != nil {
		return err
	}
	writeRawJSON(response, http.StatusOK, payload)
	return nil
}

func (h *Handler) createWorktree(response http.ResponseWriter, request *http.Request) error {
	var body struct {
		Workspace    string   `json:"workspace"`
		SessionID    string   `json:"session_id"`
		ConnectionID string   `json:"connection_id"`
		Branch       string   `json:"branch"`
		BaseRef      string   `json:"base_ref"`
		CreateBranch *bool    `json:"create_branch"`
		TargetPath   string   `json:"target_path"`
		Layout       string   `json:"layout"`
		CopyFiles    []string `json:"copy_files"`
	}
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	createBranch := true
	if body.CreateBranch != nil {
		createBranch = *body.CreateBranch
	}
	res, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:  targetfs.GitWorktreeAdd,
		Workspace:  resolved.Workspace,
		Branch:     strings.TrimSpace(body.Branch),
		BaseBranch: strings.TrimSpace(body.BaseRef),
		Create:     createBranch,
		TargetPath: strings.TrimSpace(body.TargetPath),
		Layout:     strings.TrimSpace(body.Layout),
		CopyFiles:  body.CopyFiles,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreeAddWire
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_add", Detail: "无法解析 Worktree 创建结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, out.MainWorkspace)
	writeJSON(response, http.StatusOK, out)
	return nil
}

func (h *Handler) removeWorktree(response http.ResponseWriter, request *http.Request) error {
	var body struct {
		Workspace    string `json:"workspace"`
		SessionID    string `json:"session_id"`
		ConnectionID string `json:"connection_id"`
		TargetPath   string `json:"target_path"`
		Force        bool   `json:"force"`
		DeleteBranch bool   `json:"delete_branch"`
	}
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	res, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:    targetfs.GitWorktreeRemove,
		Workspace:    resolved.Workspace,
		TargetPath:   strings.TrimSpace(body.TargetPath),
		Force:        body.Force,
		DeleteBranch: body.DeleteBranch,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreeRemoveWire
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_remove", Detail: "无法解析 Worktree 移除结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, resolved.Workspace)
	writeJSON(response, http.StatusOK, out)
	return nil
}

func (h *Handler) pruneWorktrees(response http.ResponseWriter, request *http.Request) error {
	var body struct {
		Workspace    string `json:"workspace"`
		SessionID    string `json:"session_id"`
		ConnectionID string `json:"connection_id"`
	}
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	res, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation: targetfs.GitWorktreePrune,
		Workspace: resolved.Workspace,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreePruneWire
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_prune", Detail: "无法解析 Worktree 清理结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	h.publishWorktreesChanged(request, resolved, resolved.Workspace)
	writeJSON(response, http.StatusOK, out)
	return nil
}

func (h *Handler) mergeWorktree(response http.ResponseWriter, request *http.Request) error {
	var body struct {
		Workspace    string `json:"workspace"`
		SessionID    string `json:"session_id"`
		ConnectionID string `json:"connection_id"`
		SourceBranch string `json:"source_branch"`
		TargetBranch string `json:"target_branch"`
		Strategy     string `json:"strategy"`
		Force        bool   `json:"force"`
	}
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	res, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:     targetfs.GitWorktreeMerge,
		Workspace:     resolved.Workspace,
		Branch:        strings.TrimSpace(body.SourceBranch),
		BaseBranch:    strings.TrimSpace(body.TargetBranch),
		MergeStrategy: strings.TrimSpace(body.Strategy),
		Force:         body.Force,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreeMergeWire
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_merge", Detail: "无法解析 Worktree 合并结果", Err: err}
	}
	if out.Merged {
		h.invalidateConnectionCache(resolved.ConnectionID)
		h.publishWorktreesChanged(request, resolved, resolved.Workspace)
	}
	writeJSON(response, http.StatusOK, out)
	return nil
}

func (h *Handler) bootstrapWorktree(response http.ResponseWriter, request *http.Request) error {
	var body struct {
		Workspace    string   `json:"workspace"`
		SessionID    string   `json:"session_id"`
		ConnectionID string   `json:"connection_id"`
		TargetPath   string   `json:"target_path"`
		CopyFiles    []string `json:"copy_files"`
	}
	if err := decodeJSON(response, request, &body); err != nil {
		return err
	}
	resolved, err := h.resolve(request, body.Workspace, body.SessionID, body.ConnectionID)
	if err != nil {
		return err
	}
	res, err := runGit(request.Context(), resolved, targetfs.GitRequest{
		Operation:  targetfs.GitWorktreeBootstrap,
		Workspace:  resolved.Workspace,
		TargetPath: strings.TrimSpace(body.TargetPath),
		CopyFiles:  body.CopyFiles,
	})
	if err != nil {
		return err
	}
	var out targetfs.WorktreeBootstrapWire
	if err := json.Unmarshal(res.Stdout, &out); err != nil {
		return &targetfs.Error{Status: 502, Code: "invalid_worktree_bootstrap", Detail: "无法解析配置同步结果", Err: err}
	}
	h.invalidateConnectionCache(resolved.ConnectionID)
	writeJSON(response, http.StatusOK, out)
	return nil
}
