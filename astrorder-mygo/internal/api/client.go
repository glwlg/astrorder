package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var commandSeq atomic.Uint64

// APIError represents an HTTP >= 400 error returned by the Astrorder server.
type APIError struct {
	Status  int
	Detail  string
	RawBody []byte
}

func (e *APIError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Detail)
}

// Client is a concurrency-safe REST & real-time client for Astrorder app-server-go.
type Client struct {
	mu      sync.RWMutex
	baseURL string
	token   string
	http    *http.Client
}

// NewClient constructs a Client from Config using the platform-appropriate HTTP transport.
func NewClient(cfg Config) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		token:   strings.TrimSpace(cfg.Token),
		http:    defaultHTTPClient(),
	}
}

// NewClientWithHTTP constructs a Client using a custom *http.Client (primarily for tests).
func NewClientWithHTTP(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = defaultHTTPClient()
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		http:    httpClient,
	}
}

// SetEndpoint updates the backend URL and auth token atomically.
func (c *Client) SetEndpoint(baseURL, token string) {
	c.mu.Lock()
	c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	c.token = strings.TrimSpace(token)
	c.mu.Unlock()
	c.CloseIdleConnections()
}

// CloseIdleConnections drops any pooled keep-alive TCP connections.
// Critical after iOS background suspension or LAN/WAN transitions so subsequent
// HTTP requests never stall on dead half-open sockets.
func (c *Client) CloseIdleConnections() {
	if c != nil && c.http != nil {
		c.http.CloseIdleConnections()
	}
}

// Endpoint returns the current configured base URL and bearer token.
func (c *Client) Endpoint() (baseURL, token string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL, c.token
}

// ResolveURL resolves a backend-relative path (such as /api/v1/attachments/...) against BaseURL.
func (c *Client) ResolveURL(rel string) string {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return ""
	}
	lower := strings.ToLower(rel)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return rel
	}
	if !strings.HasPrefix(rel, "/") {
		rel = "/" + rel
	}
	base, _ := c.Endpoint()
	return base + rel
}

func (c *Client) originFor(base string) string {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func (c *Client) doRaw(ctx context.Context, method, pathStr string, body io.Reader, contentType string, maxBytes int64) ([]byte, http.Header, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
	}
	base, tok := c.Endpoint()
	if base == "" && !allowRelativeBaseURL {
		return nil, nil, fmt.Errorf("api: backend URL not configured")
	}
	target := pathStr
	if !strings.HasPrefix(strings.ToLower(pathStr), "http://") && !strings.HasPrefix(strings.ToLower(pathStr), "https://") {
		if !strings.HasPrefix(pathStr, "/") {
			pathStr = "/" + pathStr
		}
		target = base + pathStr
	}

	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin := c.originFor(base); origin != "" {
		req.Header.Set("Origin", origin)
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	if maxBytes <= 0 {
		maxBytes = 24 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, resp.Header, err
	}
	if resp.StatusCode >= 400 {
		return nil, resp.Header, parseAPIError(resp.StatusCode, resp.Status, raw)
	}
	return raw, resp.Header, nil
}

func (c *Client) doJSON(ctx context.Context, method, pathStr string, payload any, out any) error {
	var body io.Reader
	contentType := ""
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(encoded)
		contentType = "application/json"
	}
	raw, _, err := c.doRaw(ctx, method, pathStr, body, contentType, 24<<20)
	if err != nil {
		return err
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func parseAPIError(status int, statusText string, raw []byte) *APIError {
	var parsed struct {
		Detail  string `json:"detail"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &parsed)
	detail := firstNonEmpty(parsed.Detail, parsed.Error, parsed.Message)
	if detail == "" {
		detail = strings.TrimSpace(string(raw))
		if len(detail) > 200 {
			detail = detail[:200]
		}
	}
	if detail == "" {
		detail = statusText
	}
	return &APIError{Status: status, Detail: detail, RawBody: append([]byte(nil), raw...)}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func newCommandID() string {
	return fmt.Sprintf("mygo-%d-%d", time.Now().UnixNano(), commandSeq.Add(1))
}

// --- Core Health & Bootstrap ---

// Health checks GET /api/v1/health.
func (c *Client) Health(ctx context.Context) (HealthInfo, error) {
	var res HealthInfo
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &res)
	return res, err
}

// Bootstrap fetches the initial workspace snapshot from GET /api/v1/bootstrap.
func (c *Client) Bootstrap(ctx context.Context) (BootstrapPayload, error) {
	var res BootstrapPayload
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/bootstrap", nil, &res)
	return res, err
}

// --- Preferences & Projects ---

// GetPreferences fetches GET /api/v1/preferences.
func (c *Client) GetPreferences(ctx context.Context) (WorkspacePreferences, error) {
	var res WorkspacePreferences
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/preferences", nil, &res)
	return res, err
}

// UpdatePreferences applies a partial patch via PATCH /api/v1/preferences.
func (c *Client) UpdatePreferences(ctx context.Context, patch PreferencePatch) (WorkspacePreferences, error) {
	var res WorkspacePreferences
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/preferences", patch, &res)
	return res, err
}

// ListProjects returns projects from GET /api/v1/bootstrap.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	b, err := c.Bootstrap(ctx)
	if err != nil {
		return nil, err
	}
	return b.Projects, nil
}

// CreateProject registers a workspace project via POST /api/v1/projects.
func (c *Client) CreateProject(ctx context.Context, req CreateProjectRequest) (Project, error) {
	var res struct {
		Project Project `json:"project"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects", req, &res)
	return res.Project, err
}

// RenameProject renames a project via POST /api/v1/projects/rename.
func (c *Client) RenameProject(ctx context.Context, req RenameProjectRequest) (Project, error) {
	var res struct {
		OK      bool    `json:"ok"`
		Project Project `json:"project"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/projects/rename", req, &res)
	return res.Project, err
}

// DeleteProject removes a project via POST /api/v1/projects/delete.
func (c *Client) DeleteProject(ctx context.Context, req DeleteProjectRequest) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/projects/delete", req, nil)
}

// UpdateProjectAppearance updates a project's custom icon/color via PATCH /api/v1/preferences.
// Pass nil appearance to reset to default.
func (c *Client) UpdateProjectAppearance(ctx context.Context, projectKey string, appearance *ProjectAppearance) (WorkspacePreferences, error) {
	return c.UpdatePreferences(ctx, PreferencePatch{
		Appearance: map[string]*ProjectAppearance{
			projectKey: appearance,
		},
	})
}

// --- Sessions ---

// ListSessions lists sessions via GET /api/v1/sessions (optionally filtered by agentID).
func (c *Client) ListSessions(ctx context.Context, agentID string) ([]Session, error) {
	pathStr := "/api/v1/sessions"
	if strings.TrimSpace(agentID) != "" {
		pathStr += "?agent_id=" + url.QueryEscape(agentID)
	}
	var res struct {
		Items []Session `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// CreateSession creates a new session via POST /api/v1/sessions.
func (c *Client) CreateSession(ctx context.Context, req CreateSessionRequest) (Session, error) {
	var res Session
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions", req, &res)
	return res, err
}

// UpdateSession updates a session's title, workspace, or status via PATCH /api/v1/sessions/{id}.
func (c *Client) UpdateSession(ctx context.Context, sessionID string, req UpdateSessionRequest) (Session, error) {
	var res Session
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/sessions/"+url.PathEscape(sessionID), req, &res)
	return res, err
}

// RenameSession updates a session's title via PATCH /api/v1/sessions/{id}.
func (c *Client) RenameSession(ctx context.Context, sessionID, agentID, title string) (Session, error) {
	return c.UpdateSession(ctx, sessionID, UpdateSessionRequest{
		AgentID: agentID,
		Title:   &title,
	})
}

// PinSession pins or unpins a session via PATCH /api/v1/preferences.
func (c *Client) PinSession(ctx context.Context, agentID, sessionID string, pinned bool) (WorkspacePreferences, error) {
	return c.UpdatePreferences(ctx, PreferencePatch{
		SessionPins: map[string]bool{
			ScopeKey(agentID, sessionID): pinned,
		},
	})
}

// ArchiveSession archives or unarchives a session via POST /api/v1/sessions/{id}/archive or /unarchive.
func (c *Client) ArchiveSession(ctx context.Context, sessionID, agentID string, archived bool) (Session, error) {
	suffix := "/archive"
	if !archived {
		suffix = "/unarchive"
	}
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + suffix + "?agent_id=" + url.QueryEscape(agentID)
	var res struct {
		OK      bool    `json:"ok"`
		Session Session `json:"session"`
	}
	err := c.doJSON(ctx, http.MethodPost, pathStr, map[string]any{"agent_id": agentID}, &res)
	return res.Session, err
}

// SyncSession forces a live history/status sync via POST /api/v1/sessions/{id}/sync.
func (c *Client) SyncSession(ctx context.Context, sessionID, agentID string) (Session, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/sync?agent_id=" + url.QueryEscape(agentID)
	var res Session
	err := c.doJSON(ctx, http.MethodPost, pathStr, nil, &res)
	return res, err
}

// DeleteSession deletes a session via DELETE /api/v1/sessions/{id}.
func (c *Client) DeleteSession(ctx context.Context, sessionID, agentID string, opts DeleteSessionOptions) error {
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
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/sessions/"+url.PathEscape(sessionID)+"?"+q.Encode(), nil, nil)
}

// GetReadMarkers fetches GET /api/v1/sessions/read-markers.
func (c *Client) GetReadMarkers(ctx context.Context) (map[string]SessionReadMarker, error) {
	var res struct {
		Markers map[string]SessionReadMarker `json:"markers"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/read-markers", nil, &res)
	return res.Markers, err
}

// MarkSessionRead persists a single session's read marker via POST /api/v1/sessions/read-markers.
func (c *Client) MarkSessionRead(ctx context.Context, sessionKey string, marker SessionReadMarker) (map[string]SessionReadMarker, error) {
	return c.MarkAllSessionsRead(ctx, map[string]SessionReadMarker{sessionKey: marker})
}

// MarkAllSessionsRead persists read markers for multiple sessions via POST /api/v1/sessions/read-markers.
func (c *Client) MarkAllSessionsRead(ctx context.Context, markers map[string]SessionReadMarker) (map[string]SessionReadMarker, error) {
	var res struct {
		Markers map[string]SessionReadMarker `json:"markers"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/read-markers", map[string]any{"markers": markers}, &res)
	return res.Markers, err
}

// RenewSessionView informs app-server that the user is actively viewing this session
// via POST /api/v1/sessions/{id}/view-lease?agent_id=... so the native stream stays warm.
func (c *Client) RenewSessionView(ctx context.Context, sessionID, agentID string) error {
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(agentID) == "" {
		return nil
	}
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/view-lease?agent_id=" + url.QueryEscape(agentID)
	return c.doJSON(ctx, http.MethodPost, pathStr, nil, nil)
}

// GetSessionUsage fetches token/context usage via GET /api/v1/sessions/{id}/usage.
func (c *Client) GetSessionUsage(ctx context.Context, sessionID, agentID string) (SessionUsage, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/usage"
	if agentID != "" {
		pathStr += "?agent_id=" + url.QueryEscape(agentID)
	}
	var res SessionUsage
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetSessionApprovalMode fetches GET /api/v1/sessions/{id}/approval-mode.
func (c *Client) GetSessionApprovalMode(ctx context.Context, sessionID, agentID string) (string, error) {
	var res struct {
		Mode string `json:"mode"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/approval-mode?agent_id="+url.QueryEscape(agentID), nil, &res)
	return res.Mode, err
}

// SetSessionApprovalMode updates the approval mode via POST /api/v1/sessions/{id}/approval-mode.
func (c *Client) SetSessionApprovalMode(ctx context.Context, sessionID, agentID, mode string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/approval-mode", map[string]any{
		"agent_id": agentID,
		"mode":     mode,
	}, nil)
}

// SetSessionGoal sets a long-running goal objective via PUT /api/v1/sessions/{id}/goal.
func (c *Client) SetSessionGoal(ctx context.Context, sessionID, agentID, objective string) error {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/goal?agent_id=" + url.QueryEscape(agentID)
	return c.doJSON(ctx, http.MethodPut, pathStr, map[string]any{"objective": objective}, nil)
}

// SetSessionGoalStatus pauses or resumes a session goal via PUT /api/v1/sessions/{id}/goal.
func (c *Client) SetSessionGoalStatus(ctx context.Context, sessionID, agentID, status string) error {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/goal?agent_id=" + url.QueryEscape(agentID)
	return c.doJSON(ctx, http.MethodPut, pathStr, map[string]any{"status": status}, nil)
}

// ClearSessionGoal clears the session goal via DELETE /api/v1/sessions/{id}/goal.
func (c *Client) ClearSessionGoal(ctx context.Context, sessionID, agentID string) error {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/goal?agent_id=" + url.QueryEscape(agentID)
	return c.doJSON(ctx, http.MethodDelete, pathStr, nil, nil)
}

// GetSessionSwarm fetches swarm status via GET /api/v1/sessions/{id}/swarm.
func (c *Client) GetSessionSwarm(ctx context.Context, sessionID, agentID string) (SessionSwarm, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/swarm?agent_id=" + url.QueryEscape(agentID)
	var res SessionSwarm
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// SessionSwarmSummary summarizes member states returned by GET /api/v1/sessions/{id}/swarm.
type SessionSwarmSummary struct {
	Total   int `json:"total"`
	Working int `json:"working"`
	Waiting int `json:"waiting"`
	Stopped int `json:"stopped"`
	Killed  int `json:"killed"`
}

// SessionSwarmMember represents one worker or coordinator in GET /api/v1/sessions/{id}/swarm.
type SessionSwarmMember struct {
	Name                 string `json:"name"`
	Role                 string `json:"role,omitempty"`
	IsCoordinator        bool   `json:"is_coordinator,omitempty"`
	ConversationID       string `json:"conversation_id,omitempty"`
	ParentConversationID string `json:"parent_conversation_id,omitempty"`
	AgentID              string `json:"agent_id,omitempty"`
	InCatalog            bool   `json:"in_catalog,omitempty"`
	Model                string `json:"model,omitempty"`
	WorkspaceMode        string `json:"workspace_mode,omitempty"`
	State                string `json:"state"` // working | waiting | stopped | killed
	Brief                string `json:"brief,omitempty"`
	Title                string `json:"title,omitempty"`
	LastMessage          string `json:"last_message,omitempty"`
	UpdatedAt            string `json:"updated_at,omitempty"`
	SpawnedBy            string `json:"spawned_by,omitempty"`
	NestingDepth         int    `json:"nesting_depth,omitempty"`
}

// SessionSwarmBoardItem represents a shared message-board item in GET /api/v1/sessions/{id}/swarm.
type SessionSwarmBoardItem struct {
	ID                   string   `json:"id"`
	Kind                 string   `json:"kind"` // brief | message | model_change | kill
	Author               string   `json:"author"`
	AuthorConversationID string   `json:"author_conversation_id,omitempty"`
	Targets              []string `json:"targets,omitempty"`
	Text                 string   `json:"text"`
	CreatedAt            string   `json:"created_at,omitempty"`
}

// SessionSwarmMemberMessage represents one read-only preview message for a swarm member.
type SessionSwarmMemberMessage struct {
	ID         string `json:"id"`
	Role       string `json:"role"`
	Kind       string `json:"kind"`
	Text       string `json:"text"`
	CreatedAt  string `json:"created_at,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	ToolStatus string `json:"tool_status,omitempty"`
}

// SessionSwarmDetail matches the full response of GET /api/v1/sessions/{id}/swarm.
type SessionSwarmDetail struct {
	Supported            bool                        `json:"supported"`
	Available            bool                        `json:"available"`
	Active               bool                        `json:"active"`
	NeedsDaemonUpgrade   bool                        `json:"needs_daemon_upgrade,omitempty"`
	Kind                 string                      `json:"kind,omitempty"` // swarm | subagents | none
	Title                string                      `json:"title,omitempty"`
	Goal                 string                      `json:"goal,omitempty"`
	CoordinatorSessionID string                      `json:"coordinator_session_id,omitempty"`
	CurrentSessionID     string                      `json:"current_session_id,omitempty"`
	IsCoordinator        bool                        `json:"is_coordinator,omitempty"`
	Summary              SessionSwarmSummary         `json:"summary"`
	Members              []SessionSwarmMember        `json:"members,omitempty"`
	Board                []SessionSwarmBoardItem     `json:"board,omitempty"`
	UpdatedAt            string                      `json:"updated_at,omitempty"`
	MemberConversationID string                      `json:"member_conversation_id,omitempty"`
	MemberMessages       []SessionSwarmMemberMessage `json:"member_messages,omitempty"`
}

// GetSessionSwarmDetail fetches full swarm / subagent details via GET /api/v1/sessions/{id}/swarm.
func (c *Client) GetSessionSwarmDetail(ctx context.Context, sessionID, agentID string) (SessionSwarmDetail, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/swarm?agent_id=" + url.QueryEscape(agentID)
	var res SessionSwarmDetail
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// --- Messages & Commands ---

// ListMessages lists session messages with cursor pagination via GET /api/v1/sessions/{id}/messages.
func (c *Client) ListMessages(ctx context.Context, sessionID, agentID, before string, limit int) ([]Message, string, error) {
	q := url.Values{}
	if agentID != "" {
		q.Set("agent_id", agentID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if before != "" {
		q.Set("before", before)
	}
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/messages"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		Items      []Message `json:"items"`
		Messages   []Message `json:"messages"`
		NextCursor string    `json:"next_cursor"`
	}
	if err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res); err != nil {
		return nil, "", err
	}
	items := res.Items
	if len(items) == 0 {
		items = res.Messages
	}
	return items, res.NextCursor, nil
}

// CreateCommand submits a command to POST /api/v1/commands.
func (c *Client) CreateCommand(ctx context.Context, payload CommandPayload) (Command, error) {
	if strings.TrimSpace(payload.ID) == "" {
		payload.ID = newCommandID()
	}
	if payload.AttachmentIDs == nil {
		payload.AttachmentIDs = []string{}
	}
	var res Command
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/commands", payload, &res)
	return res, err
}

// SendMessage sends (or enqueues) a message with optional pre-send model/effort/worktree/skills configuration.
func (c *Client) SendMessage(ctx context.Context, req SendMessageRequest) (Command, error) {
	if req.WorktreePath != "" {
		if _, err := c.SwitchWorktree(ctx, req.SessionID, req.AgentID, req.WorktreePath); err != nil {
			return Command{}, err
		}
	}
	if req.Model != "" && req.Provider != "" {
		if _, err := c.SetSessionModel(ctx, req.SessionID, req.AgentID, req.Provider, req.Model); err != nil {
			return Command{}, err
		}
	}
	if req.Effort != "" {
		if err := c.SetSessionReasoning(ctx, req.SessionID, req.AgentID, req.Effort); err != nil {
			return Command{}, err
		}
	}
	text := req.Text
	if len(req.Skills) > 0 {
		var prefixes []string
		for _, sk := range req.Skills {
			sk = strings.TrimSpace(sk)
			if sk == "" {
				continue
			}
			token := sk
			if !strings.HasPrefix(token, "/") && !strings.HasPrefix(token, "@") {
				token = "/" + token
			}
			if !strings.Contains(text, token) {
				prefixes = append(prefixes, token)
			}
		}
		if len(prefixes) > 0 {
			if strings.TrimSpace(text) == "" {
				text = strings.Join(prefixes, " ")
			} else {
				text = strings.Join(prefixes, " ") + " " + text
			}
		}
	}
	action := "send"
	if req.Enqueue {
		action = "enqueue"
	}
	return c.CreateCommand(ctx, CommandPayload{
		ID:            req.CommandID,
		AgentID:       req.AgentID,
		SessionID:     req.SessionID,
		Action:        action,
		Text:          text,
		AttachmentIDs: req.AttachmentIDs,
	})
}

// QueueMessage enqueues a message while the session is busy.
func (c *Client) QueueMessage(ctx context.Context, sessionID, agentID, text string, attachmentIDs []string) (Command, error) {
	return c.CreateCommand(ctx, CommandPayload{
		AgentID:       agentID,
		SessionID:     sessionID,
		Action:        "enqueue",
		Text:          text,
		AttachmentIDs: attachmentIDs,
	})
}

// StopSession stops the active turn in a session via POST /api/v1/commands (action:"stop").
func (c *Client) StopSession(ctx context.Context, sessionID, agentID string) (Command, error) {
	target := sessionID
	return c.CreateCommand(ctx, CommandPayload{
		AgentID:   agentID,
		SessionID: sessionID,
		Action:    "stop",
		TargetID:  &target,
	})
}

// CancelCommand deletes a queued command via DELETE /api/v1/commands/{id}.
func (c *Client) CancelCommand(ctx context.Context, commandID, sessionID, agentID string) error {
	q := url.Values{}
	q.Set("agent_id", agentID)
	q.Set("session_id", sessionID)
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/commands/"+url.PathEscape(commandID)+"?"+q.Encode(), nil, nil)
}

// SendQueuedCommand immediately promotes and sends a queued command via POST /api/v1/commands/{id}/send.
func (c *Client) SendQueuedCommand(ctx context.Context, commandID, sessionID, agentID string) (Command, error) {
	var res Command
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/commands/"+url.PathEscape(commandID)+"/send", map[string]any{
		"agent_id":   agentID,
		"session_id": sessionID,
	}, &res)
	return res, err
}

// EditQueuedCommand edits a queued command's text via PATCH /api/v1/commands/{id}.
func (c *Client) EditQueuedCommand(ctx context.Context, commandID, sessionID, agentID, text string) (Command, error) {
	var res Command
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/commands/"+url.PathEscape(commandID), map[string]any{
		"agent_id":   agentID,
		"session_id": sessionID,
		"text":       text,
	}, &res)
	return res, err
}

// Approve approves a pending approval request via POST /api/v1/commands (action:"approve").
func (c *Client) Approve(ctx context.Context, sessionID, agentID, targetID string) (Command, error) {
	var tid *string
	if strings.TrimSpace(targetID) != "" {
		t := strings.TrimSpace(targetID)
		tid = &t
	}
	return c.CreateCommand(ctx, CommandPayload{
		AgentID:   agentID,
		SessionID: sessionID,
		Action:    "approve",
		TargetID:  tid,
	})
}

// Reject rejects/cancels a pending approval request via POST /api/v1/commands (action:"cancel").
func (c *Client) Reject(ctx context.Context, sessionID, agentID, targetID string) (Command, error) {
	var tid *string
	if strings.TrimSpace(targetID) != "" {
		t := strings.TrimSpace(targetID)
		tid = &t
	}
	return c.CreateCommand(ctx, CommandPayload{
		AgentID:   agentID,
		SessionID: sessionID,
		Action:    "cancel",
		TargetID:  tid,
	})
}

// UserInputAnswer wraps answer strings for one synchronous requestUserInput question.
type UserInputAnswer struct {
	Answers []string `json:"answers"`
}

// RespondUserInputPayload matches POST /api/v1/sessions/{id}/user-input.
type RespondUserInputPayload struct {
	ID        string                     `json:"id"`
	AgentID   string                     `json:"agent_id"`
	RequestID string                     `json:"request_id"`
	Answers   map[string]UserInputAnswer `json:"answers"`
}

// RespondUserInput submits answers for a pending Codex item/tool/requestUserInput prompt.
func (c *Client) RespondUserInput(ctx context.Context, sessionID string, payload RespondUserInputPayload) (bool, error) {
	var res struct {
		Accepted  bool   `json:"accepted"`
		RequestID string `json:"request_id"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/user-input", payload, &res)
	return res.Accepted, err
}

// ListCommands fetches queued/recent commands via GET /api/v1/sessions/{id}/commands.
func (c *Client) ListCommands(ctx context.Context, sessionID, agentID string) ([]Command, error) {
	var res struct {
		Items []Command `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/commands?agent_id="+url.QueryEscape(agentID), nil, &res)
	return res.Items, err
}

// ListTasks fetches session tasks via GET /api/v1/sessions/{id}/tasks.
func (c *Client) ListTasks(ctx context.Context, sessionID, agentID string) ([]Task, error) {
	var res struct {
		Items []Task `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/tasks?agent_id="+url.QueryEscape(agentID), nil, &res)
	return res.Items, err
}

// --- Models & Antigravity Quota ---

// ListSessionModels fetches available model choices from GET /api/v1/sessions/{id}/models.
func (c *Client) ListSessionModels(ctx context.Context, sessionID, agentID string) ([]ModelChoice, error) {
	var res struct {
		Items  []ModelChoice `json:"items"`
		Models []ModelChoice `json:"models"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/models?agent_id="+url.QueryEscape(agentID), nil, &res)
	if err != nil {
		return nil, err
	}
	if len(res.Items) > 0 {
		return res.Items, nil
	}
	return res.Models, nil
}

// GetSessionModel fetches the active model binding from GET /api/v1/sessions/{id}/model.
func (c *Client) GetSessionModel(ctx context.Context, sessionID, agentID string) (SessionModelBinding, error) {
	var res SessionModelBinding
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/model?agent_id="+url.QueryEscape(agentID), nil, &res)
	return res, err
}

// SetSessionModel changes the session's active model via POST /api/v1/sessions/{id}/model.
func (c *Client) SetSessionModel(ctx context.Context, sessionID, agentID, provider, model string) (SessionModelBinding, error) {
	var res SessionModelBinding
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/model", map[string]any{
		"agent_id": agentID,
		"provider": provider,
		"model":    model,
	}, &res)
	return res, err
}

// SetSessionReasoning changes the session's reasoning effort via POST /api/v1/sessions/{id}/reasoning.
func (c *Client) SetSessionReasoning(ctx context.Context, sessionID, agentID, effort string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/reasoning", map[string]any{
		"agent_id": agentID,
		"effort":   effort,
	}, nil)
}

// ListAgyAccounts fetches saved Antigravity accounts via GET /api/v1/agy-accounts.
func (c *Client) ListAgyAccounts(ctx context.Context) ([]AgyAccount, error) {
	var res struct {
		Items []AgyAccount `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agy-accounts", nil, &res)
	return res.Items, err
}

// GetAgyQuota fetches Antigravity account quota via GET /api/v1/agy-accounts?environment_id=...&account_id=...
func (c *Client) GetAgyQuota(ctx context.Context, environmentID, accountID string, fresh bool) (AgyQuota, error) {
	return c.GetAgyQuotaManual(ctx, environmentID, accountID, fresh, false)
}

// GetAgyQuotaManual fetches Antigravity account quota, passing manual=1 when explicitly requested
// so isolated non-active account queries are permitted by the backend.
func (c *Client) GetAgyQuotaManual(ctx context.Context, environmentID, accountID string, fresh, manual bool) (AgyQuota, error) {
	q := url.Values{}
	if environmentID != "" {
		q.Set("environment_id", environmentID)
	}
	if accountID != "" {
		q.Set("account_id", accountID)
	}
	if fresh {
		q.Set("fresh", "1")
	}
	if manual {
		q.Set("manual", "1")
	}
	var res AgyQuota
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agy-accounts?"+q.Encode(), nil, &res)
	return res, err
}

// GetModelQuota fetches model quota summary via GET /api/v1/analytics/model-quota.
func (c *Client) GetModelQuota(ctx context.Context, modelRoute, agentID string) (ModelQuotaResponse, error) {
	q := url.Values{}
	q.Set("model", modelRoute)
	if agentID != "" {
		q.Set("agent_id", agentID)
	}
	var res ModelQuotaResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/analytics/model-quota?"+q.Encode(), nil, &res)
	return res, err
}

// --- Draft Shelf ---

// GetDraftShelf loads a project-scoped draft shelf via GET /api/v1/draft-shelf?scope=...
func (c *Client) GetDraftShelf(ctx context.Context, scope string) (DraftShelf, error) {
	var res DraftShelf
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/draft-shelf?scope="+url.QueryEscape(scope), nil, &res)
	if res.Entries == nil {
		res.Entries = []DraftShelfEntry{}
	}
	return res, err
}

// SaveDraftShelf persists a project-scoped draft shelf via PUT /api/v1/draft-shelf?scope=...
// Strictly sends only {revision, entries} in the JSON body to satisfy server DisallowUnknownFields.
func (c *Client) SaveDraftShelf(ctx context.Context, scope string, revision int64, entries []DraftShelfEntry) (DraftShelf, error) {
	if entries == nil {
		entries = []DraftShelfEntry{}
	}
	for i := range entries {
		if entries[i].Draft.Attachments == nil {
			entries[i].Draft.Attachments = []DraftAttachment{}
		}
	}
	var res DraftShelf
	err := c.doJSON(ctx, http.MethodPut, "/api/v1/draft-shelf?scope="+url.QueryEscape(scope), DraftShelf{
		Revision: revision,
		Entries:  entries,
	}, &res)
	if res.Entries == nil {
		res.Entries = []DraftShelfEntry{}
	}
	return res, err
}

// --- Skills, Commands & Mentions ---

// ListAgentCommands fetches slash commands via GET /api/v1/sessions/{id}/agent-commands.
func (c *Client) ListAgentCommands(ctx context.Context, sessionID, agentID string) ([]AgentCommand, error) {
	var res struct {
		Items    []AgentCommand `json:"items"`
		Commands []AgentCommand `json:"commands"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/agent-commands?agent_id="+url.QueryEscape(agentID), nil, &res)
	if len(res.Items) > 0 {
		return res.Items, err
	}
	return res.Commands, err
}

// ListAgentMentions fetches @ mentions via GET /api/v1/sessions/{id}/agent-mentions.
func (c *Client) ListAgentMentions(ctx context.Context, sessionID, agentID string) ([]AgentMention, error) {
	var res struct {
		Items []AgentMention `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sessions/"+url.PathEscape(sessionID)+"/agent-mentions?agent_id="+url.QueryEscape(agentID), nil, &res)
	return res.Items, err
}

// ListSessionSkills fetches available skills via GET /api/v1/skills/session.
func (c *Client) ListSessionSkills(ctx context.Context, params SessionSkillsParams) ([]SessionSkill, error) {
	q := url.Values{}
	if params.AgentID != "" {
		q.Set("agent_id", params.AgentID)
	}
	if params.AgentKind != "" {
		q.Set("agent_kind", params.AgentKind)
	}
	if params.ConnectionID != "" {
		q.Set("connection_id", params.ConnectionID)
	}
	if params.Workspace != "" {
		q.Set("workspace", params.Workspace)
	}
	if params.Refresh {
		q.Set("refresh", "1")
	}
	pathStr := "/api/v1/skills/session"
	if enc := q.Encode(); enc != "" {
		pathStr += "?" + enc
	}
	var res struct {
		Items []SessionSkill `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res.Items, err
}

// --- Git & Worktrees ---

// GetGitStatus fetches git working-tree status via GET /api/v1/git/status.
func (c *Client) GetGitStatus(ctx context.Context, workspace, sessionID, connectionID string, refresh bool) (GitStatus, error) {
	q := url.Values{}
	if workspace != "" {
		q.Set("workspace", workspace)
	}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	if refresh {
		q.Set("refresh", "1")
	}
	var res GitStatus
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/git/status?"+q.Encode(), nil, &res)
	return res, err
}

// GetGitDiff fetches unified diff text via GET /api/v1/git/diff-raw (plain text response).
func (c *Client) GetGitDiff(ctx context.Context, workspace, filePath, sessionID, connectionID, baseBranch string) (string, error) {
	q := url.Values{}
	if workspace != "" {
		q.Set("workspace", workspace)
	}
	if filePath != "" {
		q.Set("path", filePath)
	}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	if baseBranch != "" {
		q.Set("base_branch", baseBranch)
	}
	raw, _, err := c.doRaw(ctx, http.MethodGet, "/api/v1/git/diff-raw?"+q.Encode(), nil, "", 8<<20)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// SwitchGitBranch switches or creates a git branch via POST /api/v1/git/branch.
func (c *Client) SwitchGitBranch(ctx context.Context, workspace, sessionID, connectionID, branch string, create bool) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/git/branch", map[string]any{
		"workspace":     workspace,
		"session_id":    sessionID,
		"connection_id": connectionID,
		"branch":        branch,
		"create":        create,
	}, nil)
}

// ListGitWorktrees lists git worktrees via GET /api/v1/git/worktrees.
func (c *Client) ListGitWorktrees(ctx context.Context, workspace, sessionID, connectionID string) (GitWorktreesResponse, error) {
	return c.ListGitWorktreesWithStatus(ctx, workspace, sessionID, connectionID, false)
}

// ListGitWorktreesWithStatus lists git worktrees via GET /api/v1/git/worktrees with optional status probing.
func (c *Client) ListGitWorktreesWithStatus(ctx context.Context, workspace, sessionID, connectionID string, includeStatuses bool) (GitWorktreesResponse, error) {
	q := url.Values{}
	if workspace != "" {
		q.Set("workspace", workspace)
	}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" && connectionID != "local" {
		q.Set("connection_id", connectionID)
	}
	if includeStatuses {
		q.Set("include_statuses", "1")
	}
	var res GitWorktreesResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/git/worktrees?"+q.Encode(), nil, &res)
	return res, err
}

// CreateGitWorktree creates a git worktree via POST /api/v1/git/worktrees.
func (c *Client) CreateGitWorktree(ctx context.Context, req CreateWorktreeRequest) (GitWorktreeAddResult, error) {
	var res GitWorktreeAddResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/git/worktrees", req, &res)
	return res, err
}

// SwitchWorktree binds a session to a different worktree path via PATCH /api/v1/sessions/{id}.
func (c *Client) SwitchWorktree(ctx context.Context, sessionID, agentID, worktreePath string) (Session, error) {
	return c.UpdateSession(ctx, sessionID, UpdateSessionRequest{
		AgentID:   agentID,
		Workspace: &worktreePath,
	})
}

// --- Files ---

// GetFileTree lists workspace files via GET /api/v1/files/tree.
func (c *Client) GetFileTree(ctx context.Context, workspace, dir, sessionID, connectionID string, depth int) (FileTree, error) {
	q := url.Values{}
	targetPath := dir
	if targetPath == "" {
		targetPath = workspace
	}
	if targetPath != "" {
		q.Set("path", targetPath)
	}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	if depth > 0 {
		q.Set("depth", strconv.Itoa(depth))
	}
	var res FileTree
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/files/tree?"+q.Encode(), nil, &res)
	return res, err
}

// BrowseDirectoryTree lists one directory level via GET /api/v1/files/tree for interactive folder pickers.
func (c *Client) BrowseDirectoryTree(ctx context.Context, opts BrowseFileTreeOptions) (FileTree, error) {
	q := url.Values{}
	trimmedPath := strings.TrimSpace(opts.Path)
	if trimmedPath != "" {
		q.Set("path", trimmedPath)
	}
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		q.Set("session_id", sid)
	}
	if cid := strings.TrimSpace(opts.ConnectionID); cid != "" && cid != "local" {
		q.Set("connection_id", cid)
	}
	depth := opts.Depth
	if depth <= 0 {
		depth = 1
	}
	q.Set("depth", strconv.Itoa(depth))
	if opts.HideHidden {
		q.Set("hide_hidden", "1")
	}
	if opts.DefaultHome && trimmedPath == "" {
		q.Set("default_home", "1")
	}
	var res FileTree
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/files/tree?"+q.Encode(), nil, &res)
	return res, err
}

// CreateDirectory creates a subdirectory via POST /api/v1/files/mkdir.
func (c *Client) CreateDirectory(ctx context.Context, parentPath, name, connectionID string) (CreateDirectoryResult, error) {
	payload := map[string]any{
		"parent_path": strings.TrimSpace(parentPath),
		"name":        strings.TrimSpace(name),
	}
	if cid := strings.TrimSpace(connectionID); cid != "" && cid != "local" {
		payload["connection_id"] = cid
	}
	var res CreateDirectoryResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/files/mkdir", payload, &res)
	return res, err
}

// ReadFile reads raw UTF-8 text from GET /api/v1/files/raw (capped at 512 KB for UI preview).
func (c *Client) ReadFile(ctx context.Context, fullPath, sessionID, connectionID string) (string, error) {
	raw, _, err := c.ReadFileBytes(ctx, fullPath, sessionID, connectionID, 512*1024)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// ReadFileBytes reads raw file bytes (e.g. PNG/JPEG/WebP images or files) from GET /api/v1/files/raw.
// When maxBytes <= 0 it defaults to 12 MB.
func (c *Client) ReadFileBytes(ctx context.Context, fullPath, sessionID, connectionID string, maxBytes int64) ([]byte, string, error) {
	if maxBytes <= 0 {
		maxBytes = 12 * 1024 * 1024
	}
	q := url.Values{}
	q.Set("path", fullPath)
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	raw, hdr, err := c.doRaw(ctx, http.MethodGet, "/api/v1/files/raw?"+q.Encode(), nil, "", maxBytes)
	var ct string
	if hdr != nil {
		ct = hdr.Get("Content-Type")
	}
	return raw, ct, err
}

// SheetTabPreview matches app-server-go's SheetTabPreview from GET /api/v1/office/preview/sheet.
type SheetTabPreview struct {
	Name      string   `json:"name"`
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	TotalRows int      `json:"total_rows"`
	TotalCols int      `json:"total_cols"`
	Truncated bool     `json:"truncated"`
}

// SheetPreviewResponse matches GET /api/v1/office/preview/sheet.
type SheetPreviewResponse struct {
	Path     string            `json:"path"`
	Name     string            `json:"name"`
	Format   string            `json:"format"`
	Encoding string            `json:"encoding"`
	Sheets   []SheetTabPreview `json:"sheets"`
}

// PreviewSheet fetches parsed multi-sheet spreadsheet data (.xlsx / .csv / .tsv)
// directly from GET /api/v1/office/preview/sheet so MyGo can render spreadsheets
// 100% natively without spawning WebView2.
func (c *Client) PreviewSheet(ctx context.Context, fullPath, sessionID, connectionID string, maxRows, maxCols int) (SheetPreviewResponse, error) {
	q := url.Values{}
	q.Set("path", fullPath)
	if s := strings.TrimSpace(sessionID); s != "" {
		q.Set("session_id", s)
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}
	if maxRows > 0 {
		q.Set("max_rows", strconv.Itoa(maxRows))
	}
	if maxCols > 0 {
		q.Set("max_cols", strconv.Itoa(maxCols))
	}
	var res SheetPreviewResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/office/preview/sheet?"+q.Encode(), nil, &res)
	return res, err
}

// WriteFile atomically writes UTF-8 text via POST /api/v1/system/write-file.
func (c *Client) WriteFile(ctx context.Context, path, content, sessionID, connectionID string) error {
	payload := struct {
		Path         string `json:"path"`
		Content      string `json:"content"`
		SessionID    string `json:"session_id,omitempty"`
		ConnectionID string `json:"connection_id,omitempty"`
	}{
		Path:         path,
		Content:      content,
		SessionID:    strings.TrimSpace(sessionID),
		ConnectionID: strings.TrimSpace(connectionID),
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/system/write-file", payload, nil)
}

// OpenSystemFileResponse matches POST /api/v1/system/open-file.
type OpenSystemFileResponse struct {
	Status string `json:"status"`
	Opened string `json:"opened"`
	Staged bool   `json:"staged,omitempty"`
}

// OpenSystemFile asks the backend host to open or reveal a file or directory via POST /api/v1/system/open-file.
func (c *Client) OpenSystemFile(ctx context.Context, path, action, sessionID, connectionID string) (OpenSystemFileResponse, error) {
	action = strings.TrimSpace(action)
	if action == "" {
		action = "open"
	}
	payload := struct {
		Path         string `json:"path"`
		Action       string `json:"action"`
		SessionID    string `json:"session_id,omitempty"`
		ConnectionID string `json:"connection_id,omitempty"`
	}{
		Path:         path,
		Action:       action,
		SessionID:    strings.TrimSpace(sessionID),
		ConnectionID: strings.TrimSpace(connectionID),
	}
	var res OpenSystemFileResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/system/open-file", payload, &res)
	return res, err
}

// CheckWorkspaceFilesResult mirrors POST /api/v1/files/exists response.
type CheckWorkspaceFilesResult struct {
	Existing      []string          `json:"existing"`
	ResolvedPaths map[string]string `json:"resolved_paths,omitempty"`
	Mtimes        map[string]int64  `json:"mtimes,omitempty"`
}

// CheckWorkspaceFiles checks file existence and fresh modification times (Unix ms)
// via POST /api/v1/files/exists (used by SQL Runbook staleness detection).
func (c *Client) CheckWorkspaceFiles(ctx context.Context, workspace string, paths []string, connectionID, sessionID string, fresh bool) (CheckWorkspaceFilesResult, error) {
	payload := struct {
		Workspace    string   `json:"workspace"`
		Paths        []string `json:"paths"`
		ConnectionID string   `json:"connection_id,omitempty"`
		SessionID    string   `json:"session_id,omitempty"`
		Fresh        bool     `json:"fresh,omitempty"`
	}{
		Workspace:    strings.TrimSpace(workspace),
		Paths:        paths,
		ConnectionID: strings.TrimSpace(connectionID),
		SessionID:    strings.TrimSpace(sessionID),
		Fresh:        fresh,
	}
	var res CheckWorkspaceFilesResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/files/exists", payload, &res)
	return res, err
}

// SearchFiles searches workspace files via GET /api/v1/files/search.
func (c *Client) SearchFiles(ctx context.Context, query, sessionID, connectionID string, limit int) ([]FileTreeEntry, error) {
	q := url.Values{}
	if query != "" {
		q.Set("q", query)
	}
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var res struct {
		Items []FileTreeEntry `json:"items"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/files/search?"+q.Encode(), nil, &res)
	return res.Items, err
}

// --- Attachments ---

// UploadAttachment uploads binary bytes as multipart form-data to POST /api/v1/attachments.
func (c *Client) UploadAttachment(ctx context.Context, name, mediaType string, data []byte) (Attachment, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if strings.TrimSpace(name) == "" {
		name = "clipboard.png"
	}
	fw, err := mw.CreateFormFile("file", filepath.Base(name))
	if err != nil {
		return Attachment{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return Attachment{}, err
	}
	if err := mw.Close(); err != nil {
		return Attachment{}, err
	}
	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/attachments", &buf, mw.FormDataContentType(), 8<<20)
	if err != nil {
		return Attachment{}, err
	}
	var att Attachment
	if err := json.Unmarshal(raw, &att); err != nil {
		return Attachment{}, err
	}
	if att.MediaType == "" {
		att.MediaType = mediaType
	}
	return att, nil
}

// FetchBytes downloads raw bytes (images for Lightbox/inline rendering, raw files) with auth.
func (c *Client) FetchBytes(ctx context.Context, pathOrURL string) ([]byte, error) {
	raw, _, err := c.doRaw(ctx, http.MethodGet, pathOrURL, nil, "", 24<<20)
	return raw, err
}

// --- Blackboard ---

// GetBlackboard reads key-value entries via GET /api/v1/blackboard?namespace=...
func (c *Client) GetBlackboard(ctx context.Context, namespace string) (BlackboardResponse, error) {
	if strings.TrimSpace(namespace) == "" {
		namespace = "global"
	}
	var res BlackboardResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/blackboard?namespace="+url.QueryEscape(namespace), nil, &res)
	if err != nil {
		return res, err
	}
	keys := make([]string, 0, len(res.Items))
	for k := range res.Items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	res.Entries = make([]BlackboardEntry, 0, len(keys))
	for _, k := range keys {
		v := res.Items[k]
		var str string
		if s, ok := v.(string); ok {
			str = s
		} else if encoded, mErr := json.MarshalIndent(v, "", "  "); mErr == nil {
			str = string(encoded)
		}
		res.Entries = append(res.Entries, BlackboardEntry{Key: k, Value: str, Raw: v})
	}
	return res, nil
}

// SetBlackboard writes a key to a blackboard namespace via POST /api/v1/agent/invoke.
func (c *Client) SetBlackboard(ctx context.Context, namespace, key string, value any) error {
	if strings.TrimSpace(namespace) == "" {
		namespace = "global"
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "blackboard.set",
		"input": map[string]any{
			"namespace": namespace,
			"key":       key,
			"value":     value,
		},
	}, nil)
}

// DeleteBlackboard deletes a key from a blackboard namespace via POST /api/v1/agent/invoke.
func (c *Client) DeleteBlackboard(ctx context.Context, namespace, key string) error {
	if strings.TrimSpace(namespace) == "" {
		namespace = "global"
	}
	return c.doJSON(ctx, http.MethodPost, "/api/v1/agent/invoke", map[string]any{
		"capability": "blackboard.delete",
		"input": map[string]any{
			"namespace": namespace,
			"key":       key,
		},
	}, nil)
}

// SessionCheckpointFile describes one file delta inside a checkpoint or checkpoint diff.
type SessionCheckpointFile struct {
	Path       string `json:"path"`
	Status     string `json:"status"`
	Insertions int    `json:"insertions"`
	Deletions  int    `json:"deletions"`
}

// SessionCheckpoint matches items returned by GET/POST /api/v1/sessions/{id}/checkpoints.
type SessionCheckpoint struct {
	ID           string                  `json:"id"`
	AgentID      string                  `json:"agent_id,omitempty"`
	SessionID    string                  `json:"session_id,omitempty"`
	TurnNumber   int                     `json:"turn_number,omitempty"`
	Kind         string                  `json:"kind,omitempty"`
	CommandID    string                  `json:"command_id,omitempty"`
	Label        string                  `json:"label,omitempty"`
	Workspace    string                  `json:"workspace,omitempty"`
	RepoRoot     string                  `json:"repo_root,omitempty"`
	Branch       string                  `json:"branch,omitempty"`
	HeadSHA      string                  `json:"head_sha,omitempty"`
	TreeSHA      string                  `json:"tree_sha,omitempty"`
	CommitSHA    string                  `json:"commit_sha,omitempty"`
	RefName      string                  `json:"ref_name,omitempty"`
	PrevTreeSHA  string                  `json:"prev_tree_sha,omitempty"`
	FilesChanged int                     `json:"files_changed,omitempty"`
	Insertions   int                     `json:"insertions,omitempty"`
	Deletions    int                     `json:"deletions,omitempty"`
	Files        []SessionCheckpointFile `json:"files,omitempty"`
	CreatedAt    string                  `json:"created_at,omitempty"`
	Summary      string                  `json:"summary,omitempty"`
}

// CreateSessionCheckpointRequest matches POST /api/v1/sessions/{id}/checkpoints.
type CreateSessionCheckpointRequest struct {
	AgentID   string `json:"agent_id"`
	Label     string `json:"label,omitempty"`
	Kind      string `json:"kind,omitempty"`
	CommandID string `json:"command_id,omitempty"`
}

// CreateSessionCheckpointResponse matches POST /api/v1/sessions/{id}/checkpoints response.
type CreateSessionCheckpointResponse struct {
	Checkpoint SessionCheckpoint `json:"checkpoint"`
	Created    bool              `json:"created"`
}

// SessionCheckpointDiff matches GET /api/v1/sessions/{id}/checkpoints/diff response.
type SessionCheckpointDiff struct {
	FromTree     string                  `json:"from_tree"`
	ToTree       string                  `json:"to_tree"`
	FilesChanged int                     `json:"files_changed"`
	Insertions   int                     `json:"insertions"`
	Deletions    int                     `json:"deletions"`
	Files        []SessionCheckpointFile `json:"files"`
	Diff         string                  `json:"diff"`
	Truncated    bool                    `json:"truncated,omitempty"`
}

// SessionCheckpointRestoreResponse matches POST /api/v1/sessions/{id}/checkpoints/{checkpoint_id}/restore.
type SessionCheckpointRestoreResponse struct {
	OK           bool               `json:"ok"`
	Restored     SessionCheckpoint  `json:"restored"`
	RestoredPath string             `json:"restored_path,omitempty"`
	RemovedFiles int                `json:"removed_files,omitempty"`
	Backup       *SessionCheckpoint `json:"backup,omitempty"`
}

// ListSessionCheckpoints fetches code checkpoints via GET /api/v1/sessions/{id}/checkpoints.
func (c *Client) ListSessionCheckpoints(ctx context.Context, sessionID, agentID string) ([]SessionCheckpoint, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/checkpoints"
	if strings.TrimSpace(agentID) != "" {
		pathStr += "?agent_id=" + url.QueryEscape(agentID)
	}
	var res struct {
		Items []SessionCheckpoint `json:"items"`
	}
	if err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// CreateSessionCheckpoint captures a checkpoint via POST /api/v1/sessions/{id}/checkpoints.
func (c *Client) CreateSessionCheckpoint(ctx context.Context, sessionID string, req CreateSessionCheckpointRequest) (CreateSessionCheckpointResponse, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/checkpoints"
	var res CreateSessionCheckpointResponse
	err := c.doJSON(ctx, http.MethodPost, pathStr, req, &res)
	return res, err
}

// DiffSessionCheckpoint compares two checkpoint trees (or a checkpoint vs working tree when toTree is "" or "working")
// via GET /api/v1/sessions/{id}/checkpoints/diff.
func (c *Client) DiffSessionCheckpoint(ctx context.Context, sessionID, agentID, fromTree, toTree, filePath string) (SessionCheckpointDiff, error) {
	q := url.Values{}
	if strings.TrimSpace(agentID) != "" {
		q.Set("agent_id", strings.TrimSpace(agentID))
	}
	q.Set("from", strings.TrimSpace(fromTree))
	if strings.TrimSpace(toTree) != "" {
		q.Set("to", strings.TrimSpace(toTree))
	}
	if strings.TrimSpace(filePath) != "" {
		q.Set("path", strings.TrimSpace(filePath))
	}
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/checkpoints/diff?" + q.Encode()
	var res SessionCheckpointDiff
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// RestoreSessionCheckpoint restores the workspace (or a single file when filePath != "") to checkpointID
// via POST /api/v1/sessions/{id}/checkpoints/{checkpoint_id}/restore.
func (c *Client) RestoreSessionCheckpoint(ctx context.Context, sessionID, checkpointID, agentID, filePath string) (SessionCheckpointRestoreResponse, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/checkpoints/" + url.PathEscape(checkpointID) + "/restore"
	payload := map[string]any{}
	if aid := strings.TrimSpace(agentID); aid != "" {
		payload["agent_id"] = aid
	}
	if fp := strings.TrimSpace(filePath); fp != "" {
		payload["path"] = fp
	}
	var res SessionCheckpointRestoreResponse
	err := c.doJSON(ctx, http.MethodPost, pathStr, payload, &res)
	return res, err
}

// DeleteSessionCheckpoint deletes a checkpoint via DELETE /api/v1/sessions/{id}/checkpoints/{checkpoint_id}.
func (c *Client) DeleteSessionCheckpoint(ctx context.Context, sessionID, checkpointID, agentID string) error {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/checkpoints/" + url.PathEscape(checkpointID)
	if aid := strings.TrimSpace(agentID); aid != "" {
		pathStr += "?agent_id=" + url.QueryEscape(aid)
	}
	return c.doJSON(ctx, http.MethodDelete, pathStr, nil, nil)
}

// SessionHandoffContext matches GET /api/v1/sessions/{id}/handoff-context.
type SessionHandoffContext struct {
	Available          bool   `json:"available"`
	Mode               string `json:"mode,omitempty"`
	Summary            string `json:"summary,omitempty"`
	Consumed           bool   `json:"consumed,omitempty"`
	SourceAgentID      string `json:"source_agent_id,omitempty"`
	SourceAgentKind    string `json:"source_agent_kind,omitempty"`
	SourceAgentName    string `json:"source_agent_name,omitempty"`
	SourceSessionID    string `json:"source_session_id,omitempty"`
	SourceSessionTitle string `json:"source_session_title,omitempty"`
	Workspace          string `json:"workspace,omitempty"`
}

// GetSessionHandoffContext fetches the lazy-loaded handoff context for a handed-off session
// via GET /api/v1/sessions/{id}/handoff-context?agent_id=...
func (c *Client) GetSessionHandoffContext(ctx context.Context, sessionID, agentID string) (SessionHandoffContext, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/handoff-context"
	if aid := strings.TrimSpace(agentID); aid != "" {
		pathStr += "?agent_id=" + url.QueryEscape(aid)
	}
	var res SessionHandoffContext
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// QRLoginInspectResponse matches POST /api/v1/auth/qr/inspect.
type QRLoginInspectResponse struct {
	Status           string `json:"status"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	ConfirmationCode string `json:"confirmation_code,omitempty"`
	Device           string `json:"device,omitempty"`
}

// InspectQRLogin inspects a desktop QR login challenge via POST /api/v1/auth/qr/inspect.
func (c *Client) InspectQRLogin(ctx context.Context, id, scanSecret string) (QRLoginInspectResponse, error) {
	var res QRLoginInspectResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/qr/inspect", struct {
		ID         string `json:"id"`
		ScanSecret string `json:"scan_secret"`
	}{
		ID:         strings.TrimSpace(id),
		ScanSecret: strings.TrimSpace(scanSecret),
	}, &res)
	return res, err
}

// ApproveQRLogin approves or rejects a desktop QR login challenge via POST /api/v1/auth/qr/approve.
func (c *Client) ApproveQRLogin(ctx context.Context, id, scanSecret, decision string) (string, error) {
	var res struct {
		Status string `json:"status"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/auth/qr/approve", struct {
		ID         string `json:"id"`
		ScanSecret string `json:"scan_secret"`
		Decision   string `json:"decision"`
	}{
		ID:         strings.TrimSpace(id),
		ScanSecret: strings.TrimSpace(scanSecret),
		Decision:   strings.TrimSpace(decision),
	}, &res)
	return res.Status, err
}

// BrowserTab represents an open browser tab in Browser Mirror responses.
type BrowserTab struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Active  bool   `json:"active"`
	Adopted bool   `json:"adopted,omitempty"`
}

// BrowserSnapshot represents a captured browser mirror frame from /api/v1/browser/*.
type BrowserSnapshot struct {
	URL               string       `json:"url"`
	Title             string       `json:"title"`
	Screenshot        string       `json:"screenshot"`
	MimeType          string       `json:"mime_type"`
	Revision          int64        `json:"revision"`
	CapturedAt        float64      `json:"captured_at"`
	SessionKey        string       `json:"session_key"`
	TargetID          string       `json:"target_id,omitempty"`
	ActiveTargetID    string       `json:"active_target_id,omitempty"`
	Tabs              []BrowserTab `json:"tabs"`
	ErrorCount        int          `json:"error_count"`
	Adopted           bool         `json:"adopted,omitempty"`
	SkippedNavigation bool         `json:"skipped_navigation,omitempty"`
}

// BrowserInteractRequest matches POST /api/v1/browser/interact.
type BrowserInteractRequest struct {
	AgentID   string   `json:"agent_id"`
	SessionID string   `json:"session_id"`
	Action    string   `json:"action"` // click | wheel | text | back | forward
	TargetID  *string  `json:"target_id,omitempty"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
	RatioX    *float64 `json:"ratio_x,omitempty"`
	RatioY    *float64 `json:"ratio_y,omitempty"`
	DeltaY    *float64 `json:"delta_y,omitempty"`
	Text      *string  `json:"text,omitempty"`
}

// BrowserLogEntry represents one console/network diagnostic entry in Browser Mirror.
type BrowserLogEntry struct {
	Type string  `json:"type"`
	Text string  `json:"text"`
	Time float64 `json:"time"`
}

// BrowserDiagnostics matches GET /api/v1/browser/diagnostics.
type BrowserDiagnostics struct {
	SessionKey string            `json:"session_key"`
	TargetID   string            `json:"target_id"`
	Logs       []BrowserLogEntry `json:"logs"`
}

// GetBrowserScreenshot fetches the latest or refreshed browser screenshot via GET /api/v1/browser/screenshot.
func (c *Client) GetBrowserScreenshot(ctx context.Context, agentID, sessionID string, refresh bool, targetID string) (BrowserSnapshot, error) {
	q := url.Values{}
	q.Set("agent_id", strings.TrimSpace(agentID))
	q.Set("session_id", strings.TrimSpace(sessionID))
	if refresh {
		q.Set("refresh", "true")
	}
	if tid := strings.TrimSpace(targetID); tid != "" {
		q.Set("target_id", tid)
	}
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/browser/screenshot?"+q.Encode(), nil, &res)
	return res, err
}

// NavigateBrowser navigates the session's browser mirror to targetURL via POST /api/v1/browser/navigate.
func (c *Client) NavigateBrowser(ctx context.Context, agentID, sessionID, targetURL, targetID string) (BrowserSnapshot, error) {
	payload := map[string]any{
		"agent_id":   strings.TrimSpace(agentID),
		"session_id": strings.TrimSpace(sessionID),
		"url":        strings.TrimSpace(targetURL),
	}
	if tid := strings.TrimSpace(targetID); tid != "" {
		payload["target_id"] = tid
	}
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/navigate", payload, &res)
	return res, err
}

// InteractBrowser dispatches a click/wheel/text/back/forward interaction via POST /api/v1/browser/interact.
func (c *Client) InteractBrowser(ctx context.Context, req BrowserInteractRequest) (BrowserSnapshot, error) {
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/interact", req, &res)
	return res, err
}

// SelectBrowserTab switches the active browser mirror tab via POST /api/v1/browser/tabs/select.
func (c *Client) SelectBrowserTab(ctx context.Context, agentID, sessionID, targetID string) (BrowserSnapshot, error) {
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/tabs/select", map[string]any{
		"agent_id":   strings.TrimSpace(agentID),
		"session_id": strings.TrimSpace(sessionID),
		"target_id":  strings.TrimSpace(targetID),
	}, &res)
	return res, err
}

// NewBrowserTab opens a new browser mirror tab via POST /api/v1/browser/tabs/new.
func (c *Client) NewBrowserTab(ctx context.Context, agentID, sessionID, targetURL string) (BrowserSnapshot, error) {
	payload := map[string]any{
		"agent_id":   strings.TrimSpace(agentID),
		"session_id": strings.TrimSpace(sessionID),
	}
	if u := strings.TrimSpace(targetURL); u != "" {
		payload["url"] = u
	}
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/tabs/new", payload, &res)
	return res, err
}

// CloseBrowserTab closes a browser mirror tab via POST /api/v1/browser/tabs/close.
func (c *Client) CloseBrowserTab(ctx context.Context, agentID, sessionID, targetID string) (BrowserSnapshot, error) {
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/tabs/close", map[string]any{
		"agent_id":   strings.TrimSpace(agentID),
		"session_id": strings.TrimSpace(sessionID),
		"target_id":  strings.TrimSpace(targetID),
	}, &res)
	return res, err
}

// ListUnownedBrowserTabs lists browser tabs not yet owned by a session via GET /api/v1/browser/tabs/unowned.
func (c *Client) ListUnownedBrowserTabs(ctx context.Context) ([]BrowserTab, error) {
	var res struct {
		Tabs []BrowserTab `json:"tabs"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/browser/tabs/unowned", nil, &res)
	return res.Tabs, err
}

// AdoptBrowserTab adopts an unowned browser tab into a session via POST /api/v1/browser/tabs/adopt.
func (c *Client) AdoptBrowserTab(ctx context.Context, agentID, sessionID, targetID string) (BrowserSnapshot, error) {
	var res BrowserSnapshot
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/browser/tabs/adopt", map[string]any{
		"agent_id":   strings.TrimSpace(agentID),
		"session_id": strings.TrimSpace(sessionID),
		"target_id":  strings.TrimSpace(targetID),
	}, &res)
	return res, err
}

// GetBrowserDiagnostics fetches browser console/network logs via GET /api/v1/browser/diagnostics.
func (c *Client) GetBrowserDiagnostics(ctx context.Context, agentID, sessionID, targetID string) (BrowserDiagnostics, error) {
	q := url.Values{}
	q.Set("agent_id", strings.TrimSpace(agentID))
	q.Set("session_id", strings.TrimSpace(sessionID))
	if tid := strings.TrimSpace(targetID); tid != "" {
		q.Set("target_id", tid)
	}
	var res BrowserDiagnostics
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/browser/diagnostics?"+q.Encode(), nil, &res)
	return res, err
}

// HandoffSession transfers a session to another agent via POST /api/v1/sessions/{id}/handoff.
func (c *Client) HandoffSession(ctx context.Context, sessionID, sourceAgentID, targetAgentID, provider, model, effort string) (Session, error) {
	pathStr := "/api/v1/sessions/" + url.PathEscape(sessionID) + "/handoff"
	payload := map[string]any{
		"operation_id":    newCommandID(),
		"source_agent_id": sourceAgentID,
		"target_agent_id": targetAgentID,
		"provider":        provider,
		"model":           model,
		"effort":          effort,
	}
	var created Session
	if err := c.doJSON(ctx, http.MethodPost, pathStr, payload, &created); err != nil {
		return Session{}, err
	}
	return created, nil
}

// --- Noosphere ---

// GetNoosphereOverview fetches GET /api/v1/noosphere/overview (optionally scoped to realmID).
func (c *Client) GetNoosphereOverview(ctx context.Context, realmID string) (NoosphereOverview, error) {
	pathStr := "/api/v1/noosphere/overview"
	if strings.TrimSpace(realmID) != "" {
		pathStr += "?realm_id=" + url.QueryEscape(realmID)
	}
	var res NoosphereOverview
	err := c.doJSON(ctx, http.MethodGet, pathStr, nil, &res)
	return res, err
}

// GetNoosphereSelf fetches GET /api/v1/noosphere/self.
func (c *Client) GetNoosphereSelf(ctx context.Context) (NoosphereSelf, error) {
	var res NoosphereSelf
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/noosphere/self", nil, &res)
	return res, err
}

// GetNoosphereGlance returns a compact glance strip summary from GET /api/v1/noosphere/overview.
func (c *Client) GetNoosphereGlance(ctx context.Context, realmID string) (NoosphereGlance, error) {
	ov, err := c.GetNoosphereOverview(ctx, realmID)
	if err != nil {
		return NoosphereGlance{}, err
	}
	activeID := ov.ActiveRealmID
	if activeID == "" {
		activeID = realmID
	}
	activeName := ""
	for _, r := range ov.Realms {
		if r.ID == activeID || (activeID != "" && strings.EqualFold(r.Slug, activeID)) {
			activeName = r.Name
			break
		}
	}
	pending := ov.Stats.PendingProposals
	if pending == 0 {
		pending = ov.Stats.PendingCount
	}
	if pending == 0 && len(ov.Proposals) > 0 {
		for _, p := range ov.Proposals {
			if p.Status == "" || p.Status == "pending" {
				pending++
			}
		}
	}
	memCount := ov.Stats.MemoryCount
	if memCount == 0 {
		memCount = len(ov.Memories)
	}
	prinCount := ov.Stats.PrincipleCount
	if prinCount == 0 {
		prinCount = len(ov.Principles)
	}
	entCount := ov.Stats.EntityCount
	if entCount == 0 {
		entCount = len(ov.Entities)
	}
	return NoosphereGlance{
		ActiveRealmID:   activeID,
		ActiveRealmName: activeName,
		Realms:          ov.Realms,
		LiveSessions:    ov.LiveSessions,
		MemoryCount:     memCount,
		PrincipleCount:  prinCount,
		PendingCount:    pending,
		ConflictCount:   ov.Stats.ConflictCount,
		EntityCount:     entCount,
		GeneratedAt:     ov.GeneratedAt,
	}, nil
}

// LookupNoosphereChatSession finds the authoritative Astrorder chat session bound to a Noosphere
// realm (or the latest active Noosphere session when realmID is empty) using GET /api/v1/concierge/state
// and managed realm workspaces (never consulting overview.live_sessions coding project signals).
func (c *Client) LookupNoosphereChatSession(ctx context.Context, sessions []Session, realmID string) (*Session, error) {
	found, _, _, err := c.LookupNoosphereChatSessionWithState(ctx, sessions, realmID)
	return found, err
}

// QuickConfirmDetectResponse matches POST /api/v1/services/jev/quick-confirm.
type QuickConfirmDetectResponse struct {
	Configured   bool    `json:"configured"`
	Source       string  `json:"source"` // decision_model | unconfigured | fallback
	NeedsConfirm bool    `json:"needs_confirm"`
	Kind         string  `json:"kind,omitempty"`
	Confidence   float64 `json:"confidence,omitempty"`
}

// DetectQuickConfirm asks the backend fast decision model whether the trailing assistant
// text requests explicit user confirmation (matching frontend/src/api/client.ts detectQuickConfirm).
func (c *Client) DetectQuickConfirm(ctx context.Context, text string) (QuickConfirmDetectResponse, error) {
	var res QuickConfirmDetectResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/jev/quick-confirm", map[string]any{
		"text": text,
	}, &res)
	return res, err
}
