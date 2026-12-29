package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// FileTreeOptions configures GET /api/v1/files/tree for the Sidecar File Explorer.
type FileTreeOptions struct {
	Path         string
	SessionID    string
	ConnectionID string
	Depth        int
	HideHidden   bool
	RevealPath   string
}

// GetFileTreeWithOptions fetches a workspace directory tree via GET /api/v1/files/tree
// with optional hidden-file filtering and reveal_path expansion.
func (c *Client) GetFileTreeWithOptions(ctx context.Context, opts FileTreeOptions) (FileTree, error) {
	q := url.Values{}
	if p := strings.TrimSpace(opts.Path); p != "" {
		q.Set("path", p)
	}
	if sid := strings.TrimSpace(opts.SessionID); sid != "" {
		q.Set("session_id", sid)
	}
	if cid := strings.TrimSpace(opts.ConnectionID); cid != "" {
		q.Set("connection_id", cid)
	}
	if opts.Depth > 0 {
		q.Set("depth", strconv.Itoa(opts.Depth))
	}
	if opts.HideHidden {
		q.Set("hide_hidden", "1")
	}
	if rp := strings.TrimSpace(opts.RevealPath); rp != "" {
		q.Set("reveal_path", rp)
	}
	var res FileTree
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/files/tree?"+q.Encode(), nil, &res)
	return res, err
}

// RenameFileResult matches POST /api/v1/files/rename.
type RenameFileResult struct {
	OK   bool   `json:"ok"`
	Path string `json:"path"`
	Name string `json:"name"`
}

// RenameFile renames a file or directory in-place via POST /api/v1/files/rename.
func (c *Client) RenameFile(ctx context.Context, targetPath, newName, sessionID, connectionID string) (RenameFileResult, error) {
	payload := struct {
		Path         string `json:"path"`
		Name         string `json:"name"`
		SessionID    string `json:"session_id,omitempty"`
		ConnectionID string `json:"connection_id,omitempty"`
	}{
		Path:         strings.TrimSpace(targetPath),
		Name:         strings.TrimSpace(newName),
		SessionID:    strings.TrimSpace(sessionID),
		ConnectionID: strings.TrimSpace(connectionID),
	}
	var res RenameFileResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/files/rename", payload, &res)
	return res, err
}

// DeleteFileResult matches POST /api/v1/files/delete.
type DeleteFileResult struct {
	OK   bool   `json:"ok"`
	Path string `json:"path"`
}

// DeleteFile deletes a file or directory recursively via POST /api/v1/files/delete.
func (c *Client) DeleteFile(ctx context.Context, targetPath, sessionID, connectionID string) (DeleteFileResult, error) {
	payload := struct {
		Path         string `json:"path"`
		SessionID    string `json:"session_id,omitempty"`
		ConnectionID string `json:"connection_id,omitempty"`
	}{
		Path:         strings.TrimSpace(targetPath),
		SessionID:    strings.TrimSpace(sessionID),
		ConnectionID: strings.TrimSpace(connectionID),
	}
	var res DeleteFileResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/files/delete", payload, &res)
	return res, err
}

// UploadWorkspaceFileResult matches POST /api/v1/files/upload.
type UploadWorkspaceFileResult struct {
	OK   bool   `json:"ok"`
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// UploadWorkspaceFile uploads raw bytes into parentDir via multipart POST /api/v1/files/upload.
func (c *Client) UploadWorkspaceFile(
	ctx context.Context,
	parentDir, fileName string,
	data []byte,
	sessionID, connectionID string,
	overwrite bool,
) (UploadWorkspaceFileResult, error) {
	baseName := strings.TrimSpace(filepath.Base(strings.ReplaceAll(fileName, `\`, "/")))
	if baseName == "" || baseName == "." || baseName == ".." {
		return UploadWorkspaceFileResult{}, fmt.Errorf("invalid upload file name")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if p := strings.TrimSpace(parentDir); p != "" {
		if err := mw.WriteField("parent", p); err != nil {
			return UploadWorkspaceFileResult{}, err
		}
	}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		if err := mw.WriteField("session_id", sid); err != nil {
			return UploadWorkspaceFileResult{}, err
		}
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		if err := mw.WriteField("connection_id", cid); err != nil {
			return UploadWorkspaceFileResult{}, err
		}
	}
	if overwrite {
		if err := mw.WriteField("overwrite", "true"); err != nil {
			return UploadWorkspaceFileResult{}, err
		}
	}
	fw, err := mw.CreateFormFile("file", baseName)
	if err != nil {
		return UploadWorkspaceFileResult{}, err
	}
	if _, err := fw.Write(data); err != nil {
		return UploadWorkspaceFileResult{}, err
	}
	if err := mw.Close(); err != nil {
		return UploadWorkspaceFileResult{}, err
	}

	raw, _, err := c.doRaw(ctx, http.MethodPost, "/api/v1/files/upload", &buf, mw.FormDataContentType(), 2<<20)
	if err != nil {
		return UploadWorkspaceFileResult{}, err
	}
	var res UploadWorkspaceFileResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return UploadWorkspaceFileResult{}, err
	}
	return res, nil
}

// StageFilesResult matches POST /api/v1/files/stage.
type StageFilesResult struct {
	OK           bool     `json:"ok"`
	LocalPaths   []string `json:"local_paths"`
	ClipboardSet bool     `json:"clipboard_set"`
}

// StageFiles stages workspace/remote files locally and optionally places them on the OS file clipboard
// via POST /api/v1/files/stage.
func (c *Client) StageFiles(
	ctx context.Context,
	paths []string,
	sessionID, connectionID string,
	copyToClipboard bool,
) (StageFilesResult, error) {
	cleaned := make([]string, 0, len(paths))
	for _, p := range paths {
		if t := strings.TrimSpace(p); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	payload := struct {
		Paths           []string `json:"paths"`
		SessionID       string   `json:"session_id,omitempty"`
		ConnectionID    string   `json:"connection_id,omitempty"`
		CopyToClipboard bool     `json:"copy_to_clipboard"`
	}{
		Paths:           cleaned,
		SessionID:       strings.TrimSpace(sessionID),
		ConnectionID:    strings.TrimSpace(connectionID),
		CopyToClipboard: copyToClipboard,
	}
	var res StageFilesResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/files/stage", payload, &res)
	return res, err
}
