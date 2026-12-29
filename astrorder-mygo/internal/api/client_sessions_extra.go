package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// ForkSessionRequest matches POST /api/v1/sessions/{session_id}/fork.
type ForkSessionRequest struct {
	AgentID           string                  `json:"agent_id"`
	Title             string                  `json:"title,omitempty"`
	TargetMessageID   *string                 `json:"target_message_id,omitempty"`
	TurnIndex         *int                    `json:"turn_index,omitempty"`
	CreateWorktree    bool                    `json:"create_worktree,omitempty"`
	WorktreeBranch    string                  `json:"worktree_branch,omitempty"`
	WorktreePath      string                  `json:"worktree_path,omitempty"`
	WorktreeBaseRef   string                  `json:"worktree_base_ref,omitempty"`
	WorktreeLayout    string                  `json:"worktree_layout,omitempty"`
	WorktreeCopyFiles []string                `json:"worktree_copy_files,omitempty"`
	Worktree          *SessionWorktreePayload `json:"worktree,omitempty"`
}

// ContextBranchRequest matches POST /api/v1/sessions/{session_id}/context-branch.
type ContextBranchRequest struct {
	AgentID           string                  `json:"agent_id"`
	Title             string                  `json:"title,omitempty"`
	TargetMessageID   *string                 `json:"target_message_id,omitempty"`
	CreateWorktree    bool                    `json:"create_worktree,omitempty"`
	WorktreeBranch    string                  `json:"worktree_branch,omitempty"`
	WorktreePath      string                  `json:"worktree_path,omitempty"`
	WorktreeBaseRef   string                  `json:"worktree_base_ref,omitempty"`
	WorktreeLayout    string                  `json:"worktree_layout,omitempty"`
	WorktreeCopyFiles []string                `json:"worktree_copy_files,omitempty"`
	Worktree          *SessionWorktreePayload `json:"worktree,omitempty"`
}

// HandoffSessionRequest matches POST /api/v1/sessions/{session_id}/handoff.
type HandoffSessionRequest struct {
	OperationID      string `json:"operation_id"`
	SourceAgentID    string `json:"source_agent_id"`
	TargetAgentID    string `json:"target_agent_id"`
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Effort           string `json:"effort"`
	ArchiveSource    bool   `json:"archive_source,omitempty"`
	MigrateSchedules bool   `json:"migrate_schedules,omitempty"`
}

// HandoffSessionResponse matches the Session payload returned by POST /api/v1/sessions/{id}/handoff.
type HandoffSessionResponse struct {
	Session
	MigratedSchedulesCount int `json:"migrated_schedules_count,omitempty"`
}

// SessionKeyRef identifies one session by (agent_id, id) for batch/project endpoints.
type SessionKeyRef struct {
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
}

// BatchDeleteFailedItem describes one failed session deletion from POST /api/v1/sessions/batch-delete.
type BatchDeleteFailedItem struct {
	AgentID string `json:"agent_id"`
	ID      string `json:"id"`
	Error   string `json:"error"`
}

// BatchDeleteSessionsResponse matches POST /api/v1/sessions/batch-delete.
type BatchDeleteSessionsResponse struct {
	OK      bool                    `json:"ok"`
	Deleted []SessionKeyRef         `json:"deleted"`
	Failed  []BatchDeleteFailedItem `json:"failed"`
}

// DeleteSessionResponse matches DELETE /api/v1/sessions/{id} including worktree cleanup outcome.
type DeleteSessionResponse struct {
	OK                    bool   `json:"ok"`
	ID                    string `json:"id"`
	WorktreeRemoved       bool   `json:"worktree_removed,omitempty"`
	WorktreeBranchDeleted bool   `json:"worktree_branch_deleted,omitempty"`
	WorktreeError         string `json:"worktree_error,omitempty"`
}

// DeleteProjectFullRequest matches POST /api/v1/projects/delete with explicit session_keys support.
type DeleteProjectFullRequest struct {
	ProjectKey     string          `json:"project_key,omitempty"`
	ProjectID      string          `json:"project_id,omitempty"`
	SourceID       string          `json:"source_id,omitempty"`
	Workspace      string          `json:"workspace,omitempty"`
	SessionKeys    []SessionKeyRef `json:"session_keys,omitempty"`
	DeleteSessions *bool           `json:"delete_sessions,omitempty"`
}

// DeleteProjectResponse matches POST /api/v1/projects/delete.
type DeleteProjectResponse struct {
	OK              bool            `json:"ok"`
	DeletedSessions []SessionKeyRef `json:"deleted_sessions,omitempty"`
}

// RefreshActivityAgentReport reports per-agent outcome from POST /api/v1/sessions/refresh-activity.
type RefreshActivityAgentReport struct {
	AgentID string `json:"agent_id"`
	Kind    string `json:"kind"`
	Updated int    `json:"updated,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RefreshActivityResponse matches POST /api/v1/sessions/refresh-activity.
type RefreshActivityResponse struct {
	Updated int                          `json:"updated"`
	Agents  []RefreshActivityAgentReport `json:"agents,omitempty"`
}

// ForkSession forks an existing session natively via POST /api/v1/sessions/{session_id}/fork.
func (c *Client) ForkSession(ctx context.Context, sessionID string, req ForkSessionRequest) (Session, error) {
	var res Session
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/fork"
	err := c.doJSON(ctx, http.MethodPost, pathStr, req, &res)
	return res, err
}

// BranchSessionWithContext creates a new context-branched session via
// POST /api/v1/sessions/{session_id}/context-branch.
func (c *Client) BranchSessionWithContext(ctx context.Context, sessionID string, req ContextBranchRequest) (Session, error) {
	var res Session
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/context-branch"
	err := c.doJSON(ctx, http.MethodPost, pathStr, req, &res)
	return res, err
}

// HandoffSessionWithOptions hands off an idle session to a target agent/model via
// POST /api/v1/sessions/{session_id}/handoff with full options (operation_id, archive_source, migrate_schedules).
func (c *Client) HandoffSessionWithOptions(ctx context.Context, sessionID string, req HandoffSessionRequest) (HandoffSessionResponse, error) {
	var res HandoffSessionResponse
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/handoff"
	err := c.doJSON(ctx, http.MethodPost, pathStr, req, &res)
	return res, err
}

// CancelHandoff cancels an in-flight handoff operation via
// POST /api/v1/handoffs/{operation_id}/cancel.
func (c *Client) CancelHandoff(ctx context.Context, operationID string) (bool, error) {
	var res struct {
		Cancelled bool `json:"cancelled"`
	}
	pathStr := "/api/v1/handoffs/" + url.PathEscape(operationID) + "/cancel"
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{}, &res)
	return res.Cancelled, err
}

// BatchDeleteSessions deletes multiple sessions via POST /api/v1/sessions/batch-delete.
func (c *Client) BatchDeleteSessions(ctx context.Context, sessions []SessionKeyRef) (BatchDeleteSessionsResponse, error) {
	var res BatchDeleteSessionsResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/batch-delete", map[string]any{
		"sessions": sessions,
	}, &res)
	return res, err
}

// DeleteSessionDetailed deletes a session via DELETE /api/v1/sessions/{id} and parses
// the worktree cleanup result fields returned by the backend.
func (c *Client) DeleteSessionDetailed(ctx context.Context, sessionID, agentID string, opts DeleteSessionOptions) (DeleteSessionResponse, error) {
	q := url.Values{}
	q.Set("agent_id", agentID)
	if opts.RemoveWorktree {
		q.Set("remove_worktree", "1")
	}
	if opts.DeleteWorktreeBranch {
		q.Set("delete_worktree_branch", "1")
	}
	if opts.ForceRemoveWorktree {
		q.Set("force_remove_worktree", "1")
	}
	var res DeleteSessionResponse
	err := c.doJSON(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(sessionID)+"?"+q.Encode(), nil, &res)
	return res, err
}

// DeleteProjectFull removes a project (and optionally its sessions) via POST /api/v1/projects/delete.
func (c *Client) DeleteProjectFull(ctx context.Context, req DeleteProjectFullRequest) (DeleteProjectResponse, error) {
	var res DeleteProjectResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects/delete", req, &res)
	return res, err
}

// RefreshSessionActivity refreshes native last-activity timestamps via
// POST /api/v1/sessions/refresh-activity.
func (c *Client) RefreshSessionActivity(ctx context.Context, agentID string) (RefreshActivityResponse, error) {
	pathStr := "/api/v1/sessions/refresh-activity"
	if aid := strings.TrimSpace(agentID); aid != "" {
		pathStr += "?agent_id=" + url.QueryEscape(aid)
	}
	var res RefreshActivityResponse
	err := c.doJSON(ctx, http.MethodPost, pathStr, nil, &res)
	return res, err
}
