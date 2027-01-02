package sidecar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/mygo/internal/api"
)

// fileSaveConflictError represents HTTP 409 Conflict from POST /api/v1/system/write-file
// when optimistic concurrency detects that the file changed on disk since it was loaded.
type fileSaveConflictError struct {
	Detail         string
	CurrentMtimeMs int64
	CurrentSHA256  string
}

func (e *fileSaveConflictError) Error() string {
	if e == nil || e.Detail == "" {
		return "文件已被外部修改，请刷新或确认覆盖"
	}
	return e.Detail
}

type writeFileResult struct {
	Path    string `json:"path"`
	MtimeMs int64  `json:"mtime_ms,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

func sha256HexString(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (p *Panel) sidecarHTTPRequest(
	ctx context.Context,
	method string,
	pathStr string,
	payload any,
	maxBytes int64,
) (int, []byte, http.Header, error) {
	if p == nil || p.client == nil {
		return 0, nil, nil, errors.New("未连接后端服务")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
	}
	base, tok := p.client.Endpoint()
	if base == "" && runtime.GOOS != "js" {
		return 0, nil, nil, errors.New("后端服务地址未配置")
	}
	target := pathStr
	if !strings.HasPrefix(strings.ToLower(pathStr), "http://") && !strings.HasPrefix(strings.ToLower(pathStr), "https://") {
		if !strings.HasPrefix(pathStr, "/") {
			pathStr = "/" + pathStr
		}
		target = strings.TrimRight(base, "/") + pathStr
	}

	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, nil, err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return 0, nil, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if u, parseErr := url.Parse(base); parseErr == nil && u.Scheme != "" && u.Host != "" {
		req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()

	if maxBytes <= 0 {
		maxBytes = 16 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, err
	}
	return resp.StatusCode, raw, resp.Header, nil
}

func decodeDetailError(status int, raw []byte) error {
	var body struct {
		Detail string `json:"detail"`
		Error  string `json:"error"`
	}
	if json.Unmarshal(raw, &body) == nil {
		msg := strings.TrimSpace(body.Detail)
		if msg == "" {
			msg = strings.TrimSpace(body.Error)
		}
		if msg != "" {
			return fmt.Errorf("HTTP %d: %s", status, msg)
		}
	}
	return fmt.Errorf("HTTP %d", status)
}

func (p *Panel) readFileWithMeta(ctx context.Context, fullPath, sessionID, connectionID string) (content string, mtimeMs int64, err error) {
	q := url.Values{}
	q.Set("path", fullPath)
	if s := strings.TrimSpace(sessionID); s != "" {
		q.Set("session_id", s)
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}
	status, raw, hdr, reqErr := p.sidecarHTTPRequest(ctx, http.MethodGet, "/api/v1/files/raw?"+q.Encode(), nil, 4<<20)
	if reqErr != nil {
		// Fall back to api.Client.ReadFile when custom http.Client transport is used in tests.
		text, fbErr := p.client.ReadFile(ctx, fullPath, sessionID, connectionID)
		return text, 0, fbErr
	}
	if status >= 400 {
		return "", 0, decodeDetailError(status, raw)
	}
	if hdr != nil {
		if rawMs := strings.TrimSpace(hdr.Get("X-Astrorder-File-Mtime-Ms")); rawMs != "" {
			if parsed, pErr := strconv.ParseInt(rawMs, 10, 64); pErr == nil && parsed > 0 {
				mtimeMs = parsed
			}
		}
	}
	return string(raw), mtimeMs, nil
}

func (p *Panel) writeFileWithConflictCheck(
	ctx context.Context,
	fullPath, content, sessionID, connectionID string,
	expectedMtimeMs int64,
	expectedSHA256 string,
) (writeFileResult, error) {
	payload := map[string]any{
		"path":    fullPath,
		"content": content,
	}
	if s := strings.TrimSpace(sessionID); s != "" {
		payload["session_id"] = s
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		payload["connection_id"] = cid
	}
	if expectedMtimeMs > 0 {
		payload["expected_mtime_ms"] = expectedMtimeMs
	}
	if strings.TrimSpace(expectedSHA256) != "" {
		payload["expected_sha256"] = strings.TrimSpace(expectedSHA256)
	}
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodPost, "/api/v1/system/write-file", payload, 1<<20)
	if err != nil {
		return writeFileResult{}, err
	}
	if status == http.StatusConflict {
		var cf struct {
			Detail         string `json:"detail"`
			CurrentMtimeMs int64  `json:"current_mtime_ms"`
			CurrentSHA256  string `json:"current_sha256"`
		}
		_ = json.Unmarshal(raw, &cf)
		return writeFileResult{}, &fileSaveConflictError{
			Detail:         cf.Detail,
			CurrentMtimeMs: cf.CurrentMtimeMs,
			CurrentSHA256:  cf.CurrentSHA256,
		}
	}
	if status >= 400 {
		return writeFileResult{}, decodeDetailError(status, raw)
	}
	var res writeFileResult
	_ = json.Unmarshal(raw, &res)
	if res.SHA256 == "" {
		res.SHA256 = sha256HexString(content)
	}
	return res, nil
}

// --- Extended Git Status / Diff / Write Helpers ---

type gitFileMeta struct {
	OldPath        string `json:"old_path,omitempty"`
	IndexStatus    string `json:"index_status,omitempty"`
	WorktreeStatus string `json:"worktree_status,omitempty"`
	Unstaged       bool   `json:"unstaged,omitempty"`
}

func (p *Panel) fetchGitStatusDetailed(
	ctx context.Context,
	workspace, sessionID, connectionID string,
	refresh bool,
) (api.GitStatus, map[string]gitFileMeta, error) {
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
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodGet, "/api/v1/git/status?"+q.Encode(), nil, 4<<20)
	if err != nil {
		gs, fbErr := p.client.GetGitStatus(ctx, workspace, sessionID, connectionID, refresh)
		return gs, nil, fbErr
	}
	if status >= 400 {
		return api.GitStatus{}, nil, decodeDetailError(status, raw)
	}
	var gs api.GitStatus
	if err := json.Unmarshal(raw, &gs); err != nil {
		return api.GitStatus{}, nil, err
	}
	var ext struct {
		Files []struct {
			Path           string `json:"path"`
			OldPath        string `json:"old_path,omitempty"`
			IndexStatus    string `json:"index_status,omitempty"`
			WorktreeStatus string `json:"worktree_status,omitempty"`
			Unstaged       bool   `json:"unstaged,omitempty"`
		} `json:"files"`
	}
	metaMap := make(map[string]gitFileMeta, len(gs.Files))
	if json.Unmarshal(raw, &ext) == nil {
		for _, f := range ext.Files {
			if f.Path != "" {
				metaMap[f.Path] = gitFileMeta{
					OldPath:        f.OldPath,
					IndexStatus:    f.IndexStatus,
					WorktreeStatus: f.WorktreeStatus,
					Unstaged:       f.Unstaged,
				}
			}
		}
	}
	return gs, metaMap, nil
}

func (p *Panel) fetchGitDiffScoped(
	ctx context.Context,
	workspace, filePath, sessionID, connectionID, baseBranch, scope string,
) (string, error) {
	if scope == "" || scope == "all" {
		return p.client.GetGitDiff(ctx, workspace, filePath, sessionID, connectionID, baseBranch)
	}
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
	q.Set("scope", scope)
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodGet, "/api/v1/git/diff-raw?"+q.Encode(), nil, 8<<20)
	if err != nil {
		return "", err
	}
	if status >= 400 {
		return "", decodeDetailError(status, raw)
	}
	return string(raw), nil
}

func (p *Panel) postGitAction(
	ctx context.Context,
	endpoint string,
	payload map[string]any,
) error {
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodPost, endpoint, payload, 1<<20)
	if err != nil {
		return err
	}
	if status >= 400 {
		return decodeDetailError(status, raw)
	}
	return nil
}

type worktreeRemoveResult struct {
	RemovedPath   string `json:"removed_path"`
	DeletedBranch string `json:"deleted_branch,omitempty"`
}

type worktreePruneResult struct {
	Pruned bool   `json:"pruned"`
	Output string `json:"output,omitempty"`
}

type worktreeSyncResult struct {
	Synced        bool     `json:"synced"`
	Conflict      bool     `json:"conflict"`
	ConflictFiles []string `json:"conflict_files,omitempty"`
	Detail        string   `json:"detail,omitempty"`
	Status        string   `json:"status,omitempty"`
}

func (p *Panel) callRemoveWorktree(
	ctx context.Context,
	workspace, sessionID, connectionID, targetPath string,
	force, deleteBranch bool,
) (worktreeRemoveResult, error) {
	payload := map[string]any{
		"workspace":     workspace,
		"session_id":    sessionID,
		"connection_id": connectionID,
		"target_path":   targetPath,
		"force":         force,
		"delete_branch": deleteBranch,
	}
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodPost, "/api/v1/git/worktrees/remove", payload, 1<<20)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	if status >= 400 {
		return worktreeRemoveResult{}, decodeDetailError(status, raw)
	}
	var out worktreeRemoveResult
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (p *Panel) callPruneWorktrees(ctx context.Context, workspace, sessionID, connectionID string) (worktreePruneResult, error) {
	payload := map[string]any{
		"workspace":     workspace,
		"session_id":    sessionID,
		"connection_id": connectionID,
	}
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodPost, "/api/v1/git/worktrees/prune", payload, 1<<20)
	if err != nil {
		return worktreePruneResult{}, err
	}
	if status >= 400 {
		return worktreePruneResult{}, decodeDetailError(status, raw)
	}
	var out worktreePruneResult
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

func (p *Panel) callSyncMainWorktree(ctx context.Context, workspace, sessionID, connectionID string) (worktreeSyncResult, error) {
	payload := map[string]any{
		"workspace":     workspace,
		"session_id":    sessionID,
		"connection_id": connectionID,
	}
	status, raw, _, err := p.sidecarHTTPRequest(ctx, http.MethodPost, "/api/v1/git/worktrees/sync-main", payload, 1<<20)
	if err != nil {
		return worktreeSyncResult{}, err
	}
	if status >= 400 {
		return worktreeSyncResult{}, decodeDetailError(status, raw)
	}
	var out worktreeSyncResult
	_ = json.Unmarshal(raw, &out)
	return out, nil
}
