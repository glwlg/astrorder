package sessions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/lifecycle"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("rand-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func (h *Handler) deleteNativeSession(ctx context.Context, agentID, sessionID string) error {
	if agentID == "" || sessionID == "" {
		return errors.New("agent_id and session_id are required")
	}
	existing, err := h.store.GetSession(ctx, agentID, sessionID)
	if err != nil {
		return err
	}
	if existing == nil {
		return errors.New("session not found")
	}
	if h.client == nil || h.client.Session == nil {
		return errors.New("session daemon client is not configured")
	}

	agent, agentErr := h.store.GetAgent(ctx, agentID)
	if agentErr != nil {
		return agentErr
	}
	agentKind := stringValue(agent, "kind")
	isAntigravity := agentKind == "antigravity" || agentKind == "antigravity-ssh"
	isGrok := agentKind == "grok" || agentKind == "grok-ssh"
	isCodex := agentKind == "codex" || agentKind == "codex-ssh"
	if isAntigravity || isCodex || isGrok {
		if err := h.ensureNativeBindingForDelete(ctx, existing); err != nil {
			return fmt.Errorf("native session binding unavailable: %w", err)
		}
	}

	connID, _ := existing["connection_id"].(string)
	ref := buildSessionRef(agentID, sessionID, connID)
	delReq := &sessiondv1.DeleteSessionRequest{
		Meta:    newCommandMeta("", ""),
		Session: ref,
	}
	receipt, err := h.client.Session.DeleteSession(ctx, delReq)
	if err != nil {
		if isGrok || isAntigravity || status.Code(err) != codes.NotFound && !strings.Contains(err.Error(), "session is not daemon-owned") {
			return fmt.Errorf("daemon delete failed: %w", err)
		}
	} else if err := confirmedReceipt(receipt); err != nil {
		if isGrok || isAntigravity || !strings.Contains(err.Error(), "session is not daemon-owned") {
			return err
		}
	}

	if _, err := h.store.DeleteSession(ctx, agentID, sessionID); err != nil {
		return fmt.Errorf("store delete failed: %w", err)
	}
	h.publishEvent(ctx, "session.delete", map[string]any{"id": sessionID, "agent_id": agentID})
	return nil
}

type batchDeletePayload struct {
	Sessions []map[string]string `json:"sessions"`
}

func (h *Handler) handleBatchDeleteSessions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var payload batchDeletePayload
	if err := decodeJSON(r.Body, &payload); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
		return
	}

	deleted := make([]map[string]string, 0)
	failed := make([]map[string]string, 0)

	type deleteTask struct {
		idx int
		aid string
		sid string
	}
	var validTasks []deleteTask
	for _, item := range payload.Sessions {
		aid := item["agent_id"]
		sid := item["session_id"]
		if sid == "" {
			sid = item["id"]
		}
		if aid == "" || sid == "" {
			continue
		}
		sess, err := h.store.GetSession(ctx, aid, sid)
		if err != nil || sess == nil {
			continue
		}
		validTasks = append(validTasks, deleteTask{idx: len(validTasks), aid: aid, sid: sid})
	}

	results := make([]error, len(validTasks))
	const maxConcurrentDeletes = 4
	sem := make(chan struct{}, maxConcurrentDeletes)
	var wg sync.WaitGroup
	for _, t := range validTasks {
		t := t
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[t.idx] = h.deleteNativeSession(ctx, t.aid, t.sid)
		}()
	}
	wg.Wait()

	for _, t := range validTasks {
		if err := results[t.idx]; err != nil {
			failed = append(failed, map[string]string{
				"agent_id": t.aid,
				"id":       t.sid,
				"error":    err.Error(),
			})
		} else {
			deleted = append(deleted, map[string]string{
				"agent_id": t.aid,
				"id":       t.sid,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": deleted,
		"failed":  failed,
	})
}

type createProjectPayload struct {
	Workspace    string `json:"workspace"`
	Name         string `json:"name"`
	ConnectionID string `json:"connection_id"`
	AgentID      string `json:"agent_id"`
}

func (h *Handler) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var payload createProjectPayload
	if err := decodeJSON(r.Body, &payload); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
		return
	}
	ws := strings.TrimSpace(payload.Workspace)
	if ws == "" {
		ws = h.defaultWorkspace
	}
	if ws == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "workspace is required")
		return
	}

	normWS := strings.TrimRight(strings.ReplaceAll(ws, "\\", "/"), "/")
	folderName := normWS
	if idx := strings.LastIndex(normWS, "/"); idx >= 0 {
		folderName = normWS[idx+1:]
	}
	pName := strings.TrimSpace(payload.Name)
	if pName == "" {
		pName = folderName
	}
	connID := payload.ConnectionID
	sourceID := "local"
	var connPtr any = nil
	if connID != "" && connID != "local" {
		sourceID = connID
		connPtr = connID
	}
	agentID := payload.AgentID
	if agentID == "" {
		agentID = "codex"
	}
	projectID := randomHex(16)
	now := time.Now().UTC().Format(time.RFC3339)
	projectData := map[string]any{
		"project_id":    projectID,
		"project_name":  pName,
		"workspace":     ws,
		"source_id":     sourceID,
		"connection_id": connPtr,
		"agent_id":      agentID,
		"session_count": 0,
		"updated_at":    now,
	}

	canonical, err := h.store.UpsertProject(ctx, projectData)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to upsert project: "+err.Error())
		return
	}
	if sourceID == "local" {
		h.ensureLocalWorkspaceAllowed(ctx, ws, false)
	}
	h.publishEvent(ctx, "project.upsert", canonical)
	writeJSON(w, http.StatusOK, map[string]any{"project": canonical})
}

// ensureLocalWorkspaceAllowed makes sure an explicitly added/used local project
// directory is present in session-daemon.json's allowed roots and triggers a
// non-disruptive hot ReloadConfig on the Session Daemon when needed.
func (h *Handler) ensureLocalWorkspaceAllowed(ctx context.Context, workspace string, forceReload bool) (changed bool, reloaded bool) {
	if strings.TrimSpace(h.stateDir) == "" || strings.TrimSpace(workspace) == "" {
		return false, false
	}
	var err error
	changed, err = lifecycle.EnsureAllowedWorkspace(h.stateDir, workspace)
	if err != nil {
		slog.Warn("failed to update session-daemon.json allowed workspaces",
			"workspace", workspace,
			"error", err,
		)
		return false, false
	}
	if (changed || forceReload) && h.client != nil && h.client.SupportsReloadConfig() {
		reloadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, reloadErr := h.client.ReloadConfig(reloadCtx); reloadErr != nil {
			slog.Warn("failed to hot-reload session daemon after updating allowed workspaces",
				"workspace", workspace,
				"error", reloadErr,
			)
		} else {
			reloaded = true
		}
	}
	return changed, reloaded
}

func isWorkspaceOutsideAllowlistErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "workspace is outside the allowlist")
}

type renameProjectPayload struct {
	ProjectKey   string `json:"project_key"`
	ProjectID    string `json:"project_id"`
	SourceID     string `json:"source_id"`
	ConnectionID string `json:"connection_id"`
	AgentID      string `json:"agent_id"`
	Workspace    string `json:"workspace"`
	Name         string `json:"name"`
}

func normalizeProjectWSKey(ws string) string {
	norm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/"), "/")
	if norm == "" && strings.HasPrefix(strings.TrimSpace(ws), "/") {
		return "/"
	}
	if len(norm) >= 2 &&
		((norm[0] >= 'a' && norm[0] <= 'z') || (norm[0] >= 'A' && norm[0] <= 'Z')) &&
		norm[1] == ':' {
		return strings.ToLower(norm)
	}
	return norm
}

func projectLocationScope(sourceID, connID string) string {
	c := strings.TrimSpace(connID)
	if c != "" && c != "local" {
		return c
	}
	s := strings.TrimSpace(sourceID)
	if s == "" || s == "local" || strings.HasPrefix(s, "local-") || strings.HasPrefix(s, "hermes-local-") {
		return "local"
	}
	switch s {
	case "codex", "hermes", "antigravity", "grok":
		return "local"
	}
	return s
}

func (h *Handler) handleRenameProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var payload renameProjectPayload
	if err := decodeJSON(r.Body, &payload); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
		return
	}
	newName := strings.TrimSpace(payload.Name)
	if newName == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "name is required")
		return
	}
	if len(newName) > 256 || strings.ContainsAny(newName, "\x00\r\n") {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid project name")
		return
	}

	projectKey := strings.TrimSpace(payload.ProjectKey)
	projectID := strings.TrimSpace(payload.ProjectID)
	sourceID := strings.TrimSpace(payload.SourceID)
	connID := strings.TrimSpace(payload.ConnectionID)
	agentID := strings.TrimSpace(payload.AgentID)
	ws := strings.TrimSpace(payload.Workspace)

	if strings.HasPrefix(projectKey, "workspace:") {
		rest := strings.TrimPrefix(projectKey, "workspace:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			loc := strings.TrimSpace(parts[0])
			loc = strings.TrimPrefix(loc, "connection:")
			loc = strings.TrimPrefix(loc, "source:")
			if connID == "" && sourceID == "" && loc != "" && loc != "local" {
				connID = loc
				sourceID = loc
			}
			if ws == "" {
				ws = strings.TrimSpace(parts[1])
			}
		}
	} else if strings.HasPrefix(projectKey, "project:") {
		rest := strings.TrimPrefix(projectKey, "project:")
		if parts := strings.SplitN(rest, "\x00", 2); len(parts) == 2 {
			if sourceID == "" {
				sourceID = parts[0]
			}
			if projectID == "" {
				projectID = parts[1]
			}
		}
	}

	if projectKey == "" && projectID == "" && ws == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "project_key, project_id, or workspace is required")
		return
	}

	allProjects, err := h.store.ListProjects(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to read projects: "+err.Error())
		return
	}

	normWS := normalizeProjectWSKey(ws)
	hasScopeFilter := connID != "" || sourceID != ""
	wantScope := projectLocationScope(sourceID, connID)

	matched := make([]map[string]any, 0)
	seenIDs := map[string]bool{}
	addMatch := func(row map[string]any) {
		id := stringValue(row, "id")
		if id != "" && !seenIDs[id] {
			seenIDs[id] = true
			matched = append(matched, row)
		}
	}

	for _, p := range allProjects {
		if projectKey != "" && stringValue(p, "id") == projectKey {
			addMatch(p)
			continue
		}
		if projectID != "" && stringValue(p, "project_id") == projectID {
			if !hasScopeFilter || projectLocationScope(stringValue(p, "source_id"), stringValue(p, "connection_id")) == wantScope {
				addMatch(p)
				continue
			}
		}
		if normWS != "" && normalizeProjectWSKey(stringValue(p, "workspace")) == normWS {
			if !hasScopeFilter || projectLocationScope(stringValue(p, "source_id"), stringValue(p, "connection_id")) == wantScope {
				addMatch(p)
			}
		}
	}

	// Reject ambiguous matches across distinct machines when caller did not disambiguate
	if !hasScopeFilter && projectKey == "" && len(matched) > 1 {
		firstScope := projectLocationScope(stringValue(matched[0], "source_id"), stringValue(matched[0], "connection_id"))
		for _, p := range matched[1:] {
			if projectLocationScope(stringValue(p, "source_id"), stringValue(p, "connection_id")) != firstScope {
				writeJSONError(w, http.StatusConflict, "Project identity is ambiguous across machines; provide project_key or connection_id")
				return
			}
		}
	}

	// Also include sibling catalog rows on the same machine & workspace so merged sidebar groups stay consistent
	if len(matched) > 0 {
		primary := matched[0]
		primaryScope := projectLocationScope(stringValue(primary, "source_id"), stringValue(primary, "connection_id"))
		primaryWS := normalizeProjectWSKey(stringValue(primary, "workspace"))
		if primaryWS != "" {
			for _, p := range allProjects {
				if normalizeProjectWSKey(stringValue(p, "workspace")) == primaryWS &&
					projectLocationScope(stringValue(p, "source_id"), stringValue(p, "connection_id")) == primaryScope {
					addMatch(p)
				}
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	updatedRows := make([]map[string]any, 0, len(matched)+1)

	if len(matched) == 0 {
		if ws == "" {
			writeJSONError(w, http.StatusNotFound, "Project not found")
			return
		}
		// Promote implicit session-only workspace group into the projects catalog (Astrorder display name only, disk untouched)
		effSource := "local"
		var effConn any = nil
		if connID != "" && connID != "local" {
			effSource = connID
			effConn = connID
		} else if sourceID != "" && sourceID != "local" {
			effSource = sourceID
			if !strings.HasPrefix(sourceID, "local-") {
				effConn = sourceID
			}
		}
		effAgent := agentID
		if effAgent == "" {
			effAgent = "codex"
		}
		projectData := map[string]any{
			"project_id":    randomHex(16),
			"project_name":  newName,
			"workspace":     ws,
			"source_id":     effSource,
			"connection_id": effConn,
			"agent_id":      effAgent,
			"session_count": 0,
			"updated_at":    now,
		}
		canonical, err := h.store.UpsertProject(ctx, projectData)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Failed to save renamed project: "+err.Error())
			return
		}
		h.publishEvent(ctx, "project.upsert", canonical)
		_, _ = h.store.UpdateSessionsProjectName(ctx, effSource, stringValue(canonical, "connection_id"), stringValue(canonical, "project_id"), ws, newName)
		updatedRows = append(updatedRows, canonical)
	} else {
		for _, p := range matched {
			projectData := map[string]any{
				"project_id":    p["project_id"],
				"project_name":  newName,
				"workspace":     p["workspace"],
				"source_id":     p["source_id"],
				"connection_id": p["connection_id"],
				"agent_id":      p["agent_id"],
				"profile_name":  p["profile_name"],
				"session_count": p["session_count"],
				"updated_at":    now,
			}
			canonical, err := h.store.UpsertProject(ctx, projectData)
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "Failed to rename project: "+err.Error())
				return
			}
			h.publishEvent(ctx, "project.upsert", canonical)
			_, _ = h.store.UpdateSessionsProjectName(
				ctx,
				stringValue(canonical, "source_id"),
				stringValue(canonical, "connection_id"),
				stringValue(canonical, "project_id"),
				stringValue(canonical, "workspace"),
				newName,
			)
			updatedRows = append(updatedRows, canonical)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"project":  updatedRows[0],
		"projects": updatedRows,
	})
}

type deleteProjectPayload struct {
	ProjectKey     string              `json:"project_key"`
	ProjectID      string              `json:"project_id"`
	SourceID       string              `json:"source_id"`
	Workspace      string              `json:"workspace"`
	SessionKeys    []map[string]string `json:"session_keys"`
	DeleteSessions *bool               `json:"delete_sessions"`
}

func (h *Handler) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var payload deleteProjectPayload
	if r.Body != nil {
		if err := decodeJSON(r.Body, &payload); err != nil && !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusUnprocessableEntity, "Invalid request payload")
			return
		}
	}
	if payload.ProjectKey == "" {
		payload.ProjectKey = r.URL.Query().Get("project_key")
	}
	if payload.ProjectID == "" {
		payload.ProjectID = r.URL.Query().Get("project_id")
	}
	if payload.SourceID == "" {
		payload.SourceID = r.URL.Query().Get("source_id")
	}
	if payload.Workspace == "" {
		payload.Workspace = r.URL.Query().Get("workspace")
	}
	delSessions := true
	if payload.DeleteSessions != nil {
		delSessions = *payload.DeleteSessions
	} else if q := r.URL.Query().Get("delete_sessions"); q == "false" {
		delSessions = false
	}

	if payload.ProjectKey == "" && payload.ProjectID == "" && payload.Workspace == "" && len(payload.SessionKeys) == 0 {
		writeJSONError(w, http.StatusUnprocessableEntity, "Project identity or session_keys is required")
		return
	}
	allProjects, err := h.store.ListProjects(ctx)
	if err != nil {
		writeJSONError(w, 500, "Failed to read projects: "+err.Error())
		return
	}
	projects := make([]map[string]any, 0)
	for _, p := range allProjects {
		matches := false
		switch {
		case payload.ProjectKey != "":
			matches = p["id"] == payload.ProjectKey
		case payload.ProjectID != "":
			matches = p["project_id"] == payload.ProjectID
		case payload.Workspace != "":
			matches = p["workspace"] == payload.Workspace
		}
		if matches && (payload.SourceID == "" || p["source_id"] == payload.SourceID) {
			if payload.ProjectID != "" && p["project_id"] != payload.ProjectID {
				writeJSONError(w, 422, "Conflicting project identity")
				return
			}
			projects = append(projects, p)
		}
	}
	if payload.SourceID == "" && len(projects) > 1 {
		source := projects[0]["source_id"]
		for _, p := range projects[1:] {
			if p["source_id"] != source {
				writeJSONError(w, http.StatusConflict, "Project identity is ambiguous; source_id or project_key is required")
				return
			}
		}
	}
	// Resolve and deduplicate every target before the first native mutation.
	targets := make([][2]string, 0)
	seen := make(map[[2]string]bool)
	addTarget := func(aid, sid string) {
		key := [2]string{aid, sid}
		if !seen[key] {
			seen[key] = true
			targets = append(targets, key)
		}
	}
	if delSessions {
		for _, item := range payload.SessionKeys {
			aid, sid := item["agent_id"], item["id"]
			if sid == "" {
				sid = item["session_id"]
			}
			if aid == "" || sid == "" {
				writeJSONError(w, 422, "session_keys requires exact agent_id and id")
				return
			}
			row, err := h.store.GetSession(ctx, aid, sid)
			if err != nil {
				writeJSONError(w, 500, err.Error())
				return
			}
			if row != nil {
				addTarget(aid, sid)
			}
		}
		sessions, err := h.store.ListSessions(ctx, "")
		if err != nil {
			writeJSONError(w, 500, err.Error())
			return
		}
		for _, row := range sessions {
			for _, p := range projects {
				if row["source_id"] != p["source_id"] {
					continue
				}
				matches := row["project_id"] == p["project_id"] && p["project_id"] != "__no_project__"
				if p["project_id"] == "__no_project__" {
					matches = p["workspace"] != nil && p["workspace"] != "" && row["workspace"] == p["workspace"]
				}
				if matches {
					addTarget(stringValue(row, "agent_id"), stringValue(row, "id"))
				}
			}
		}
	}
	deletedSessions := make([]map[string]string, 0)
	failed := make([]map[string]string, 0)
	for _, key := range targets {
		if err := h.deleteNativeSession(ctx, key[0], key[1]); err != nil {
			failed = append(failed, map[string]string{"agent_id": key[0], "id": key[1], "error": err.Error()})
		} else {
			deletedSessions = append(deletedSessions, map[string]string{"agent_id": key[0], "id": key[1]})
		}
	}
	if len(failed) > 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "detail": "Native session deletion failed; project retained", "deleted_sessions": deletedSessions, "failed": failed})
		return
	}
	ok := len(deletedSessions) > 0
	for _, p := range projects {
		affected, err := h.store.DeleteProject(ctx, stringValue(p, "id"))
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "detail": "Failed to delete project: " + err.Error(), "deleted_sessions": deletedSessions})
			return
		}
		if affected {
			ok = true
			// Exact keys keep a project event from deleting another source's same path.
			h.publishEvent(ctx, "project.delete", map[string]any{"project_key": p["id"], "deleted_sessions": deletedSessions})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "deleted_sessions": deletedSessions})
}
