package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Registration is the endpoint descriptor for browser routes.
type Registration struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
	Owner  string `json:"owner"`
}

// Registrations returns static registrations for all browser routes.
func Registrations() []Registration {
	return []Registration{
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/screenshot", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/visual-check", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/navigate", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/interact", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/design", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/page-content", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/diagnostics", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/tabs/select", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/tabs/new", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/tabs/close", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/tabs/unowned", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/tabs/adopt", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/tabs/detach", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/proxy", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/proxy", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/redaction/config", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPut, Path: "/api/v1/browser/redaction/config", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/redaction/stats", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/redaction/test", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/redaction/events", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodDelete, Path: "/api/v1/browser/redaction/events", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/browser/redaction/sandbox/status", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/redaction/sandbox/mount", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/browser/redaction/sandbox/unmount", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/system/open-browser", Auth: "browser", Owner: "go-app"},
	}
}

// Matches returns true if method and path correspond to browser endpoints.
func Matches(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	switch clean {
	case "/api/v1/browser/screenshot",
		"/api/v1/browser/page-content",
		"/api/v1/browser/diagnostics",
		"/api/v1/browser/tabs/unowned",
		"/api/v1/browser/redaction/stats",
		"/api/v1/browser/redaction/sandbox/status":
		return method == http.MethodGet
	case "/api/v1/browser/redaction/config":
		return method == http.MethodGet || method == http.MethodPut
	case "/api/v1/browser/redaction/events":
		return method == http.MethodPost || method == http.MethodDelete
	case "/api/v1/browser/navigate",
		"/api/v1/browser/interact",
		"/api/v1/browser/design",
		"/api/v1/browser/visual-check",
		"/api/v1/browser/tabs/select",
		"/api/v1/browser/tabs/new",
		"/api/v1/browser/tabs/close",
		"/api/v1/browser/tabs/adopt",
		"/api/v1/browser/tabs/detach",
		"/api/v1/browser/redaction/test",
		"/api/v1/browser/redaction/sandbox/mount",
		"/api/v1/browser/redaction/sandbox/unmount",
		"/api/v1/system/open-browser":
		return method == http.MethodPost
	case "/api/v1/browser/proxy":
		return method == http.MethodGet || method == http.MethodPost
	default:
		return false
	}
}

// Handler implements http.Handler for browser routes.
type Handler struct {
	options Options
	manager *SessionManager
}

// NewHandler constructs a browser handler.
func NewHandler(options Options) (http.Handler, error) {
	mgr := NewSessionManager(options.CDPURL, options.NoAutoExec)
	if options.Store != nil {
		mgr.SetStore(options.Store)
	}
	mgr.SetRedactionDeps(options.Store, options.Publisher, options.SecretValueProvider)
	return &Handler{
		options: options,
		manager: mgr,
	}, nil
}

// SetSecretValueProvider binds an optional callback returning unsealed vault values for local-only redaction.
func (h *Handler) SetSecretValueProvider(fn func() map[string]string) {
	if h == nil || h.manager == nil {
		return
	}
	h.manager.SetSecretValueProvider(fn)
}

// Manager exposes the underlying SessionManager.
func (h *Handler) Manager() *SessionManager {
	return h.manager
}

// CloseSession releases browser tabs and cached captures for a deleted session.
func (h *Handler) CloseSession(ctx context.Context, sessionKey string) {
	if err := h.manager.CloseSession(ctx, sessionKey); err != nil {
		slog.Error("close browser session failed", "error", err)
	}
}

// RunTask implements agentapi.BrowserManager interface.
func (h *Handler) RunTask(ctx context.Context, input map[string]any) (map[string]any, error) {
	res, err := h.Invoke(ctx, "browser.run", input)
	if err != nil {
		return nil, err
	}
	if taskRes, ok := res.(*BrowserTaskResult); ok {
		data, err := json.Marshal(taskRes)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		_ = json.Unmarshal(data, &m)
		return m, nil
	}
	if m, ok := res.(map[string]any); ok {
		return m, nil
	}
	return nil, fmt.Errorf("unexpected task result type: %T", res)
}

// CaptureScreenshot implements agentapi.BrowserManager interface (model-facing: auto-redacted).
func (h *Handler) CaptureScreenshot(ctx context.Context, sessionKey string, requireOwner bool, targetID string) (*Snapshot, error) {
	snap, err := h.manager.CaptureRedactedScreenshot(ctx, sessionKey, requireOwner, targetID, "browser.screenshot")
	if err != nil {
		return nil, err
	}
	h.attachSnapshotVisualGuard(ctx, snap, "")
	return snap, nil
}

func (h *Handler) attachSnapshotVisualGuard(ctx context.Context, snap *Snapshot, expectedGoal string) {
	if h.options.VisualGuard == nil || snap == nil || strings.TrimSpace(snap.Screenshot) == "" {
		return
	}
	guardCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if verdict, err := h.options.VisualGuard(guardCtx, snap.Screenshot, snap.MimeType, snap.URL, snap.Title, expectedGoal); err == nil && verdict != nil {
		snap.VisualGuard = verdict
	}
}

// CallCDP implements agentapi.BrowserManager interface.
func (h *Handler) CallCDP(ctx context.Context, sessionKey string, method string, params map[string]any, targetID string) (map[string]any, error) {
	return h.manager.CallCDP(ctx, sessionKey, method, params, targetID)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimRight(r.URL.Path, "/")
	if !Matches(r.Method, path) {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}

	if h.options.Authorizer == nil {
		writeError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := h.options.Authorizer.AuthorizeBrowser(r); failure != nil {
		writeError(w, failure.Status, failure.Detail)
		return
	}

	var err error
	switch path {
	case "/api/v1/browser/screenshot":
		err = h.handleScreenshot(w, r)
	case "/api/v1/browser/visual-check":
		err = h.handleVisualCheck(w, r)
	case "/api/v1/browser/navigate":
		err = h.handleNavigate(w, r)
	case "/api/v1/browser/interact":
		err = h.handleInteract(w, r)
	case "/api/v1/browser/design":
		err = h.handleDesign(w, r)
	case "/api/v1/browser/page-content":
		err = h.handlePageContent(w, r)
	case "/api/v1/browser/diagnostics":
		err = h.handleDiagnostics(w, r)
	case "/api/v1/browser/tabs/select":
		err = h.handleTabSelect(w, r)
	case "/api/v1/browser/tabs/new":
		err = h.handleTabNew(w, r)
	case "/api/v1/browser/tabs/close":
		err = h.handleTabClose(w, r)
	case "/api/v1/browser/tabs/unowned":
		err = h.handleTabsUnowned(w, r)
	case "/api/v1/browser/tabs/adopt":
		err = h.handleTabAdopt(w, r)
	case "/api/v1/browser/tabs/detach":
		err = h.handleTabDetach(w, r)
	case "/api/v1/browser/proxy":
		err = h.handleProxy(w, r)
	case "/api/v1/browser/redaction/config":
		if r.Method == http.MethodPut {
			err = h.handleRedactionConfigPut(w, r)
		} else {
			err = h.handleRedactionConfigGet(w, r)
		}
	case "/api/v1/browser/redaction/stats":
		err = h.handleRedactionStats(w, r)
	case "/api/v1/browser/redaction/test":
		err = h.handleRedactionTest(w, r)
	case "/api/v1/browser/redaction/events":
		if r.Method == http.MethodPost {
			err = h.handleRedactionEventIngest(w, r)
		} else {
			err = h.handleRedactionClear(w, r)
		}
	case "/api/v1/browser/redaction/sandbox/status":
		err = h.handleRedactionSandboxStatus(w, r)
	case "/api/v1/browser/redaction/sandbox/mount":
		err = h.handleRedactionSandboxMount(w, r)
	case "/api/v1/browser/redaction/sandbox/unmount":
		err = h.handleRedactionSandboxUnmount(w, r)
	case "/api/v1/system/open-browser":
		err = h.handleOpenBrowser(w, r)
	}

	if err != nil {
		writeTargetError(w, err)
	}
}

func (h *Handler) verifySession(ctx context.Context, agentID, sessionID string) error {
	if h.options.Store == nil {
		return nil
	}
	sess, err := h.options.Store.GetSession(ctx, agentID, sessionID)
	if err != nil || sess == nil {
		return &httpError{status: http.StatusNotFound, message: "Session not found"}
	}
	return nil
}

func (h *Handler) publishMirrorUpdated(ctx context.Context, agentID, sessionID string, snap *Snapshot) {
	if h.options.Publisher == nil || snap == nil {
		return
	}
	_ = h.options.Publisher.Publish(ctx, "browser.mirror.updated", map[string]any{
		"agent_id":   agentID,
		"session_id": sessionID,
		"data": map[string]any{
			"revision":    snap.Revision,
			"url":         snap.URL,
			"title":       snap.Title,
			"session_key": snap.SessionKey,
		},
	})
}

func (h *Handler) handleScreenshot(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	agentID := q.Get("agent_id")
	sessionID := q.Get("session_id")
	if agentID == "" || sessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "agent_id and session_id are required"}
	}
	if err := h.verifySession(r.Context(), agentID, sessionID); err != nil {
		return err
	}

	sessionKey := agentID + "::" + sessionID
	refresh := q.Get("refresh") == "true"
	targetID := q.Get("target_id")
	cfg := h.manager.GetRedactionConfig(r.Context())
	wantRedactedMirror := cfg.Enabled && (cfg.Scope == "all" || q.Get("redacted") == "true")

	snap, err := h.manager.LatestScreenshot(r.Context(), sessionKey, targetID)
	if err != nil {
		return err
	}
	if refresh || (wantRedactedMirror && (snap == nil || snap.Redaction == nil)) {
		var newSnap *Snapshot
		if wantRedactedMirror {
			newSnap, err = h.manager.CaptureRedactedScreenshot(r.Context(), sessionKey, true, targetID, "browser.screenshot")
		} else {
			newSnap, err = h.manager.CaptureScreenshot(r.Context(), sessionKey, true, targetID)
		}
		if err == nil {
			snap = newSnap
		} else if snap == nil {
			return &httpError{status: http.StatusConflict, message: err.Error()}
		}
	}

	if snap == nil {
		return &httpError{status: http.StatusNotFound, message: "该会话还没有浏览器画面"}
	}
	if q.Get("visual_guard") == "true" {
		guardSnap := snap
		if cfg.Enabled && !wantRedactedMirror {
			if redSnap, rErr := h.manager.CaptureRedactedScreenshot(r.Context(), sessionKey, true, targetID, "browser.visual_guard"); rErr == nil && redSnap != nil {
				guardSnap = redSnap
			}
		}
		h.attachSnapshotVisualGuard(r.Context(), guardSnap, q.Get("expected_goal"))
		snap.VisualGuard = guardSnap.VisualGuard
	}

	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleVisualCheck(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID      string   `json:"agent_id"`
		SessionID    string   `json:"session_id"`
		SessionKey   string   `json:"session_key"`
		TargetID     string   `json:"target_id"`
		ImagePaths   []string `json:"image_paths"`
		Images       []string `json:"images"`
		Context      string   `json:"context"`
		ViewportHint string   `json:"viewport_hint"`
		ExpectedGoal string   `json:"expected_goal"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid visual-check payload"}
	}
	sessionKey := strings.TrimSpace(payload.SessionKey)
	if sessionKey == "" && payload.AgentID != "" && payload.SessionID != "" {
		if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
			return err
		}
		sessionKey = payload.AgentID + "::" + payload.SessionID
	}

	invokeInput := map[string]any{
		"context":       payload.Context,
		"viewport_hint": payload.ViewportHint,
		"expected_goal": payload.ExpectedGoal,
	}
	if sessionKey != "" {
		invokeInput["session_key"] = sessionKey
	}
	if payload.TargetID != "" {
		invokeInput["target_id"] = payload.TargetID
	}
	if len(payload.ImagePaths) > 0 {
		invokeInput["image_paths"] = payload.ImagePaths
	}
	if len(payload.Images) > 0 {
		invokeInput["images"] = payload.Images
	}

	res, err := h.Invoke(r.Context(), "browser.visual_check", invokeInput)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}
	writeJSON(w, http.StatusOK, res)
	return nil
}

func (h *Handler) handleNavigate(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		URL       string `json:"url"`
		TargetID  string `json:"target_id"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" || payload.URL == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}

	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	snap, err := h.manager.Navigate(r.Context(), sessionKey, payload.URL, payload.TargetID)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleInteract(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string   `json:"agent_id"`
		SessionID string   `json:"session_id"`
		Action    string   `json:"action"`
		TargetID  *string  `json:"target_id"`
		X         *float64 `json:"x"`
		Y         *float64 `json:"y"`
		RatioX    *float64 `json:"ratio_x"`
		RatioY    *float64 `json:"ratio_y"`
		DeltaY    *float64 `json:"delta_y"`
		Text      *string  `json:"text"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" || payload.Action == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}

	switch payload.Action {
	case "click", "wheel", "text", "back", "forward":
	default:
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid action pattern"}
	}

	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	tid := ""
	if payload.TargetID != nil {
		tid = *payload.TargetID
	}

	snap, err := h.manager.Interact(r.Context(), sessionKey, payload.Action, tid, payload.X, payload.Y, payload.RatioX, payload.RatioY, payload.DeltaY, payload.Text)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handlePageContent(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	agentID := q.Get("agent_id")
	sessionID := q.Get("session_id")
	if agentID == "" || sessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "agent_id and session_id are required"}
	}
	if err := h.verifySession(r.Context(), agentID, sessionID); err != nil {
		return err
	}

	sessionKey := agentID + "::" + sessionID
	targetID := q.Get("target_id")

	content, err := h.manager.ExtractPageContentForChannel(r.Context(), sessionKey, targetID, "browser.page_content")
	if err != nil {
		return &httpError{status: http.StatusConflict, message: err.Error()}
	}

	writeJSON(w, http.StatusOK, content)
	return nil
}

func (h *Handler) handleDiagnostics(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	agentID := q.Get("agent_id")
	sessionID := q.Get("session_id")
	if agentID == "" || sessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "agent_id and session_id are required"}
	}
	if err := h.verifySession(r.Context(), agentID, sessionID); err != nil {
		return err
	}

	sessionKey := agentID + "::" + sessionID
	targetID := q.Get("target_id")

	diag, err := h.manager.Diagnostics(r.Context(), sessionKey, targetID)
	if err != nil {
		return &httpError{status: http.StatusInternalServerError, message: err.Error()}
	}

	writeJSON(w, http.StatusOK, diag)
	return nil
}

func (h *Handler) handleTabSelect(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		TargetID  string `json:"target_id"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}
	if payload.TargetID == "" {
		return &httpError{status: http.StatusBadRequest, message: "target_id is required"}
	}

	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	snap, err := h.manager.SelectTab(r.Context(), sessionKey, payload.TargetID)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleTabNew(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string  `json:"agent_id"`
		SessionID string  `json:"session_id"`
		URL       *string `json:"url"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}

	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	targetURL := "about:blank"
	if payload.URL != nil && *payload.URL != "" {
		targetURL = *payload.URL
	}

	snap, err := h.manager.NewTab(r.Context(), sessionKey, targetURL)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleTabClose(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		TargetID  string `json:"target_id"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}
	if payload.TargetID == "" {
		return &httpError{status: http.StatusBadRequest, message: "target_id is required"}
	}

	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	snap, err := h.manager.CloseTab(r.Context(), sessionKey, payload.TargetID)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleTabsUnowned(w http.ResponseWriter, r *http.Request) error {
	tabs, err := h.manager.ListUnownedTabs(r.Context())
	if err != nil {
		// Return empty list gracefully when the managed browser isn't running yet.
		writeJSON(w, http.StatusOK, map[string]any{"tabs": []Tab{}})
		return nil
	}
	if tabs == nil {
		tabs = []Tab{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tabs": tabs})
	return nil
}

func (h *Handler) handleTabAdopt(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		TargetID  string `json:"target_id"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}
	if strings.TrimSpace(payload.TargetID) == "" {
		return &httpError{status: http.StatusBadRequest, message: "target_id is required"}
	}
	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	snap, err := h.manager.AdoptTab(r.Context(), sessionKey, payload.TargetID)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleTabDetach(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		AgentID   string `json:"agent_id"`
		SessionID string `json:"session_id"`
		TargetID  string `json:"target_id"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil || payload.AgentID == "" || payload.SessionID == "" {
		return &httpError{status: http.StatusUnprocessableEntity, message: "Invalid payload"}
	}
	if strings.TrimSpace(payload.TargetID) == "" {
		return &httpError{status: http.StatusBadRequest, message: "target_id is required"}
	}
	if err := h.verifySession(r.Context(), payload.AgentID, payload.SessionID); err != nil {
		return err
	}

	sessionKey := payload.AgentID + "::" + payload.SessionID
	snap, err := h.manager.DetachTab(r.Context(), sessionKey, payload.TargetID)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}

	h.publishMirrorUpdated(r.Context(), payload.AgentID, payload.SessionID, snap)
	writeJSON(w, http.StatusOK, snap)
	return nil
}

func (h *Handler) handleProxy(w http.ResponseWriter, r *http.Request) error {
	targetURL := ""
	if r.Method == http.MethodPost {
		var payload map[string]any
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		if dec.Decode(&payload) == nil {
			if u, ok := payload["url"].(string); ok {
				targetURL = strings.TrimSpace(u)
			}
		}
	}
	if targetURL == "" {
		targetURL = strings.TrimSpace(r.URL.Query().Get("url"))
	}
	if targetURL == "" {
		return &httpError{status: http.StatusBadRequest, message: "URL is required"}
	}

	ProxyBrowser(w, r, targetURL)
	return nil
}

func (h *Handler) handleOpenBrowser(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		URL string `json:"url"`
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return &httpError{status: http.StatusBadRequest, message: "Invalid JSON"}
	}
	urlStr := strings.TrimSpace(payload.URL)
	if urlStr == "" {
		return &httpError{status: http.StatusBadRequest, message: "URL is required"}
	}

	if err := OpenSystemURL(urlStr); err != nil {
		return &httpError{status: http.StatusInternalServerError, message: fmt.Sprintf("Failed to open browser: %v", err)}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"opened": urlStr,
	})
	return nil
}

// Invoke handles agentapi/mcp invocation for browser capabilities.
func (h *Handler) Invoke(ctx context.Context, capability string, input map[string]any) (any, error) {
	switch capability {
	case "browser.run":
		u, _ := input["url"].(string)
		goal, _ := input["goal"].(string)
		if u == "" || goal == "" {
			return nil, errors.New("url and goal are required")
		}

		inputsMap := make(map[string]string)
		if rawInputs, ok := input["inputs"].(map[string]any); ok {
			for k, v := range rawInputs {
				inputsMap[k] = fmt.Sprintf("%v", v)
			}
		}

		maxSteps := 30
		if ms, ok := input["max_steps"].(json.Number); ok {
			if n, err := ms.Int64(); err == nil {
				maxSteps = int(n)
			}
		} else if ms, ok := input["max_steps"].(float64); ok {
			maxSteps = int(ms)
		}

		reset, _ := input["reset"].(bool)
		noAdopt, _ := input["no_adopt"].(bool)
		includeScreenshot, _ := input["include_screenshot"].(bool)

		sessionKey, err := h.resolveSessionKey(ctx, input)
		if err != nil {
			return nil, err
		}

		res, err := h.manager.RunExternalBrowserTask(ctx, BrowserTaskRequest{
			URL:               u,
			Goal:              goal,
			Inputs:            inputsMap,
			MaxSteps:          maxSteps,
			Reset:             reset,
			NoAdopt:           noAdopt,
			IncludeScreenshot: includeScreenshot,
			SessionKey:        sessionKey,
		}, h.options.Store)
		if err != nil {
			return nil, err
		}

		if res.ScreenshotRevision != 0 && h.options.Publisher != nil {
			parts := strings.SplitN(sessionKey, "::", 2)
			aid, sid := "", ""
			if len(parts) == 2 {
				aid, sid = parts[0], parts[1]
			}
			_ = h.options.Publisher.Publish(ctx, "browser.mirror.updated", map[string]any{
				"agent_id":   aid,
				"session_id": sid,
				"data": map[string]any{
					"revision":    res.ScreenshotRevision,
					"url":         res.URL,
					"title":       res.Title,
					"session_key": sessionKey,
				},
			})
		}
		if res.Screenshot != "" && h.options.VisualGuard != nil {
			guardCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			if verdict, gErr := h.options.VisualGuard(guardCtx, res.Screenshot, res.MimeType, res.URL, res.Title, goal); gErr == nil && verdict != nil {
				res.VisualGuard = verdict
			}
			cancel()
		}
		return res, nil

	case "browser.screenshot":
		sessionKey, err := h.resolveSessionKey(ctx, input)
		if err != nil {
			return nil, err
		}
		snap, err := h.manager.CaptureRedactedScreenshot(ctx, sessionKey, false, "", "browser.screenshot")
		if err != nil {
			return nil, err
		}
		skipGuard, _ := input["skip_visual_guard"].(bool)
		if !skipGuard {
			goal, _ := input["expected_goal"].(string)
			h.attachSnapshotVisualGuard(ctx, snap, goal)
		}
		return snap, nil

	case "browser.visual_check":
		return h.invokeVisualCheck(ctx, input)

	case "browser.cdp":
		method, _ := input["method"].(string)
		if method == "" {
			return nil, errors.New("method is required")
		}
		params, _ := input["params"].(map[string]any)
		sessionKey, err := h.resolveSessionKey(ctx, input)
		if err != nil {
			return nil, err
		}
		return h.manager.CallCDP(ctx, sessionKey, method, params, "")

	case "browser.action":
		return h.invokeAction(ctx, input)

	default:
		return nil, fmt.Errorf("unknown browser capability: %s", capability)
	}
}

func (h *Handler) resolveSessionKey(ctx context.Context, input map[string]any) (string, error) {
	if sKey, ok := input["session_key"].(string); ok && strings.TrimSpace(sKey) != "" {
		return strings.TrimSpace(sKey), nil
	}
	agentID, _ := input["agent_id"].(string)
	sessionID, _ := input["session_id"].(string)
	if sessionID == "" {
		sessionID, _ = input["caller_session_id"].(string)
	}
	if agentID != "" && sessionID != "" {
		if h.options.Store != nil {
			sess, _ := h.options.Store.GetSession(ctx, agentID, sessionID)
			if sess != nil {
				return agentID + "::" + sessionID, nil
			}
		} else {
			return agentID + "::" + sessionID, nil
		}
	}
	if agentID != "" && h.options.Store != nil {
		sessions, _ := h.options.Store.ListSessions(ctx, agentID)
		var active []map[string]any
		for _, s := range sessions {
			status, _ := s["status"].(string)
			if status == "running" || status == "waiting_approval" {
				active = append(active, s)
			}
		}
		if len(active) == 1 {
			id, _ := active[0]["id"].(string)
			return agentID + "::" + id, nil
		}
	}
	return "", errors.New("browser capability requires session_key because the calling session is ambiguous")
}

func (h *Handler) invokeVisualCheck(ctx context.Context, input map[string]any) (any, error) {
	if h.options.VisualCheck == nil {
		return nil, errors.New("visual check evaluator is not configured")
	}
	images := make([]VisualCheckImage, 0, 4)
	for _, p := range extractStringList(input["image_paths"]) {
		images = append(images, VisualCheckImage{FilePath: p, Label: p})
	}
	if single, _ := input["image_path"].(string); strings.TrimSpace(single) != "" {
		images = append([]VisualCheckImage{{FilePath: strings.TrimSpace(single), Label: strings.TrimSpace(single)}}, images...)
	}
	for i, raw := range extractStringList(input["images"]) {
		images = append(images, VisualCheckImage{DataURI: raw, Label: fmt.Sprintf("image_%d", i+1)})
	}

	var snap *Snapshot
	sessionKey := ""
	if len(images) == 0 {
		var err error
		sessionKey, err = h.resolveSessionKey(ctx, input)
		if err != nil {
			return nil, err
		}
		targetID, _ := input["target_id"].(string)
		snap, err = h.manager.CaptureRedactedScreenshot(ctx, sessionKey, false, targetID, "browser.visual_check")
		if err != nil {
			return nil, err
		}
		if snap == nil || strings.TrimSpace(snap.Screenshot) == "" {
			return nil, errors.New("browser screenshot is empty")
		}
		images = append(images, VisualCheckImage{
			DataURI:   snap.Screenshot,
			MediaType: snap.MimeType,
			Label:     snap.URL,
		})
	}

	contextHint, _ := input["context"].(string)
	viewportHint, _ := input["viewport_hint"].(string)
	expectedGoal, _ := input["expected_goal"].(string)

	verdict, err := h.options.VisualCheck(ctx, images, contextHint, viewportHint)
	if err != nil {
		if errors.Is(err, ErrVisualCheckUnavailable) || errors.Is(err, ErrVisualCheckBlockedExternal) {
			reason := "decision_model_unconfigured"
			msg := "未配置多模态决策模型，已跳过自动视觉评分；请调用方 Agent 直接通过 browser screenshot --output <路径.png> 保存并自行核验页面截图（无需网关或决策模型）。"
			if errors.Is(err, ErrVisualCheckBlockedExternal) {
				reason = "external_channel_blocked"
				msg = "当前决策模型通道受脱敏安全策略限制，已跳过自动视觉评分；请调用方 Agent 直接通过 browser screenshot --output <路径.png> 自行核验页面截图。"
			}
			out := map[string]any{
				"ok":          true,
				"skipped":     true,
				"skip_reason": reason,
				"message":     msg,
				"image_count": len(images),
			}
			if snap != nil {
				out["url"] = snap.URL
				out["title"] = snap.Title
				out["session_key"] = snap.SessionKey
			} else if sessionKey != "" {
				out["session_key"] = sessionKey
			}
			return out, nil
		}
		return nil, err
	}

	out := map[string]any{
		"ok":           true,
		"visual_check": verdict,
		"image_count":  len(images),
	}
	if snap != nil {
		out["url"] = snap.URL
		out["title"] = snap.Title
		out["session_key"] = snap.SessionKey
		if h.options.VisualGuard != nil {
			guardCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			if gv, gErr := h.options.VisualGuard(guardCtx, snap.Screenshot, snap.MimeType, snap.URL, snap.Title, expectedGoal); gErr == nil && gv != nil {
				out["visual_guard"] = gv
			}
			cancel()
		}
	} else if sessionKey != "" {
		out["session_key"] = sessionKey
	}
	return out, nil
}

func extractStringList(raw any) []string {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, item := range parts {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func (h *Handler) handleRedactionConfigGet(w http.ResponseWriter, r *http.Request) error {
	cfg := h.manager.GetRedactionConfig(r.Context())
	writeJSON(w, http.StatusOK, cfg)
	return nil
}

func (h *Handler) handleRedactionConfigPut(w http.ResponseWriter, r *http.Request) error {
	var cfg RedactionConfig
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	if err := dec.Decode(&cfg); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "无效的脱敏配置 JSON"}
	}
	saved, err := h.manager.SaveRedactionConfig(r.Context(), cfg)
	if err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: err.Error()}
	}
	// Best-effort live sync to astrorder-redactfs config file so active FUSE mounts hot-reload immediately.
	go func(c RedactionConfig) {
		syncCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_, _ = h.manager.SyncSandboxConfigFile(syncCtx, c)
	}(saved)
	writeJSON(w, http.StatusOK, saved)
	return nil
}

func (h *Handler) handleRedactionStats(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	days, _ := strconv.Atoi(q.Get("days"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	cfg := h.manager.GetRedactionConfig(r.Context())
	stats, err := QueryRedactionStats(r.Context(), h.options.Store, cfg, RedactionStatsQuery{
		Days:     days,
		AgentID:  q.Get("agent_id"),
		Category: q.Get("category"),
		Domain:   q.Get("domain"),
		Search:   q.Get("search"),
		Limit:    limit,
	})
	if err != nil {
		return &httpError{status: http.StatusInternalServerError, message: err.Error()}
	}
	writeJSON(w, http.StatusOK, stats)
	return nil
}

func (h *Handler) handleRedactionTest(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		Text   string           `json:"text"`
		URL    string           `json:"url"`
		Config *RedactionConfig `json:"config"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&payload); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "无效的测试请求"}
	}
	cfg := h.manager.GetRedactionConfig(r.Context())
	if payload.Config != nil {
		cfg = *payload.Config
		if err := cfg.NormalizeAndValidate(); err != nil {
			return &httpError{status: http.StatusUnprocessableEntity, message: err.Error()}
		}
	}
	tmpReg := newRedactionRegistry()
	acc := make(map[string]*RedactedHitItem)
	vaultSecrets := h.manager.collectVaultSecrets()
	redacted := RedactText(tmpReg, "preview", payload.Text, cfg, vaultSecrets, acc)
	summary := buildRedactionSummary(cfg.Enabled, acc, "浏览器截图")
	previewImg := RenderSampleRedactionPreview(summary.Items, cfg)

	writeJSON(w, http.StatusOK, map[string]any{
		"redacted_text": redacted,
		"summary":       summary,
		"preview_image": previewImg,
	})
	return nil
}

func (h *Handler) handleRedactionEventIngest(w http.ResponseWriter, r *http.Request) error {
	var ev RedactionEventRecord
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&ev); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "无效的脱敏事件 JSON"}
	}
	if strings.TrimSpace(ev.Channel) == "" {
		ev.Channel = "file.sandbox"
	}
	if strings.TrimSpace(ev.Kind) == "" {
		ev.Kind = "file"
	}
	if strings.TrimSpace(ev.AgentName) == "" {
		ev.AgentName = "文档沙箱"
	}
	if ev.UniqueValues == 0 && len(ev.Items) > 0 {
		ev.UniqueValues = len(ev.Items)
	}
	if ev.HitCount == 0 && len(ev.Items) > 0 {
		for _, it := range ev.Items {
			ev.HitCount += it.Count
		}
	}
	if err := RecordRedactionEvent(r.Context(), h.options.Store, ev); err != nil {
		return &httpError{status: http.StatusInternalServerError, message: err.Error()}
	}
	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(r.Context(), "browser.redaction.updated", map[string]any{
			"channel":   ev.Channel,
			"kind":      ev.Kind,
			"domain":    ev.Domain,
			"hit_count": ev.HitCount,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

func (h *Handler) handleRedactionSandboxStatus(w http.ResponseWriter, r *http.Request) error {
	status := h.manager.GetFileSandboxStatus(r.Context())
	writeJSON(w, http.StatusOK, status)
	return nil
}

func (h *Handler) handleRedactionSandboxMount(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		ID         string `json:"id"`
		SourcePath string `json:"source_path"`
		MountPath  string `json:"mount_path"`
		Note       string `json:"note"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	if err := dec.Decode(&payload); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "无效的挂载请求 JSON"}
	}
	apiURL := "http://127.0.0.1:30001"
	if host := strings.TrimSpace(r.Host); host != "" {
		apiURL = "http://" + host
	}
	apiToken := ""
	if authHdr := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
		apiToken = strings.TrimSpace(authHdr[7:])
	}
	status, cfg, err := h.manager.MountFileSandboxDir(
		r.Context(), payload.ID, payload.SourcePath, payload.MountPath, payload.Note, apiURL, apiToken,
	)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": status,
		"config": cfg,
	})
	return nil
}

func (h *Handler) handleRedactionSandboxUnmount(w http.ResponseWriter, r *http.Request) error {
	var payload struct {
		ID     string `json:"id"`
		Remove bool   `json:"remove"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	if err := dec.Decode(&payload); err != nil {
		return &httpError{status: http.StatusUnprocessableEntity, message: "无效的卸载请求 JSON"}
	}
	status, cfg, err := h.manager.UnmountFileSandboxDir(r.Context(), payload.ID, payload.Remove)
	if err != nil {
		return &httpError{status: http.StatusBadRequest, message: err.Error()}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": status,
		"config": cfg,
	})
	return nil
}

func (h *Handler) handleRedactionClear(w http.ResponseWriter, r *http.Request) error {
	if err := ClearRedactionEvents(r.Context(), h.options.Store); err != nil {
		return &httpError{status: http.StatusInternalServerError, message: err.Error()}
	}
	if h.options.Publisher != nil {
		_ = h.options.Publisher.Publish(r.Context(), "browser.redaction.updated", map[string]any{
			"cleared": true,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	return nil
}

type httpError struct {
	status  int
	message string
}

func (e *httpError) Error() string { return e.message }

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}

func writeTargetError(w http.ResponseWriter, err error) {
	var httpErr *httpError
	if errors.As(err, &httpErr) {
		writeError(w, httpErr.status, httpErr.message)
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}
