package bastionssh

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	maxHandoffBodyBytes = 256 * 1024
	maxAuditEntries     = 200
	maxDiagnostics      = 20
	approvalWaitTimeout = 120 * time.Second
)

type pendingApproval struct {
	item     ApprovalItem
	decision chan bool
}

// Service manages active bastion SSH sessions, local PuTTY bridge handoffs,
// WebSocket terminal streams, Agent command approvals, and audit logging.
type Service struct {
	options       Options
	logger        *slog.Logger
	httpClient    *http.Client
	bridgeToken   string
	tokenFile     string
	logsDir       string
	decisionCache commandDecisionCache

	mu                  sync.RWMutex
	config              Config
	sessions            map[string]*SSHSession
	approvals           map[string]*pendingApproval
	audit               []AuditEntry
	diagnostics         []LaunchDiagnostic
	activeChatAgentID    string
	activeChatSessionID  string
	activeChatTitle      string
	activeChatClientKind string
	activeChatAt         time.Time
	nativeChatAgentID    string
	nativeChatSessionID  string
	nativeChatTitle      string
	nativeChatAt         time.Time
}

// NewService constructs a Bastion SSH service and writes the per-user loopback bridge token file.
func NewService(opts Options) *Service {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: decisionCallTimeout + 2*time.Second}
	}
	s := &Service{
		options:    opts,
		logger:     logger,
		httpClient: httpClient,
		config:     Config{Policy: PolicyManual, DefaultTimeoutSec: 60},
		sessions:   make(map[string]*SSHSession),
		approvals:  make(map[string]*pendingApproval),
	}
	s.loadConfig()
	s.initBridgeToken()
	return s
}

func (s *Service) loadConfig() {
	if s.options.Store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pref, err := s.options.Store.GetPreference(ctx, PrefConfigKey)
	if err != nil || !pref.Exists || pref.Value == nil {
		return
	}
	raw, err := json.Marshal(pref.Value)
	if err != nil {
		return
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return
	}
	s.mu.Lock()
	s.config = normalizeConfig(cfg)
	s.mu.Unlock()
}

func normalizeConfig(cfg Config) Config {
	if cfg.Policy != PolicyReadOnlyAuto {
		cfg.Policy = PolicyManual
	}
	cfg.FallbackPuttyPath = strings.TrimSpace(cfg.FallbackPuttyPath)
	if cfg.DefaultTimeoutSec <= 0 {
		cfg.DefaultTimeoutSec = 60
	}
	if cfg.DefaultTimeoutSec > 300 {
		cfg.DefaultTimeoutSec = 300
	}
	return cfg
}

func (s *Service) initBridgeToken() {
	if strings.TrimSpace(s.options.DataDir) == "" {
		s.bridgeToken = randomHex(32)
		return
	}
	dir := filepath.Join(s.options.DataDir, "bastion-ssh")
	s.tokenFile = filepath.Join(dir, "bridge-token.json")
	s.logsDir = filepath.Join(dir, "logs")
	s.cleanupStaleLogs()
	if raw, err := os.ReadFile(s.tokenFile); err == nil {
		var existing BridgeTokenFile
		if json.Unmarshal(raw, &existing) == nil && len(existing.Token) >= 32 {
			s.bridgeToken = existing.Token
		}
	}
	if s.bridgeToken == "" {
		s.bridgeToken = randomHex(32)
	}
	s.writeBridgeTokenFile()
}

func (s *Service) writeBridgeTokenFile() {
	if s.tokenFile == "" {
		return
	}
	s.mu.RLock()
	fallback := s.config.FallbackPuttyPath
	s.mu.RUnlock()

	payload := BridgeTokenFile{
		ServerURL:         strings.TrimRight(strings.TrimSpace(s.options.ServerURL), "/"),
		Token:             s.bridgeToken,
		FallbackPuttyPath: fallback,
		UpdatedAt:         time.Now().UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(s.tokenFile)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.logger.Warn("create bastion-ssh bridge dir failed", "error", err)
		return
	}
	tmp := s.tokenFile + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		s.logger.Warn("write bastion-ssh bridge token failed", "error", err)
		return
	}
	if err := os.Rename(tmp, s.tokenFile); err != nil {
		_ = os.WriteFile(s.tokenFile, data, 0o600)
		_ = os.Remove(tmp)
	}
}

func (s *Service) cleanupStaleLogs() {
	if s.logsDir == "" {
		return
	}
	entries, err := os.ReadDir(s.logsDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		if info, statErr := entry.Info(); statErr == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(s.logsDir, entry.Name()))
		}
	}
}

// BridgeToken returns the loopback bridge token (used in unit tests).
func (s *Service) BridgeToken() string {
	return s.bridgeToken
}

// Close terminates all active bastion SSH sessions cleanly on app shutdown.
func (s *Service) Close() {
	s.mu.Lock()
	all := make([]*SSHSession, 0, len(s.sessions))
	for _, sess := range s.sessions {
		all = append(all, sess)
	}
	for id, pa := range s.approvals {
		select {
		case pa.decision <- false:
		default:
		}
		delete(s.approvals, id)
	}
	s.mu.Unlock()
	for _, sess := range all {
		sess.Close("星序服务已关闭")
	}
}

func (s *Service) isPluginEnabled(ctx context.Context) bool {
	if s.options.IsEnabled == nil {
		return true
	}
	return s.options.IsEnabled(ctx)
}

func (s *Service) publishEvent(eventType string, payload map[string]any) {
	if s.options.EventPub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.options.EventPub.Publish(ctx, eventType, payload)
}

func (s *Service) recordAudit(entry AuditEntry) {
	if entry.ID == "" {
		entry.ID = "ba_" + randomHex(5)
	}
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	s.audit = append([]AuditEntry{entry}, s.audit...)
	if len(s.audit) > maxAuditEntries {
		s.audit = s.audit[:maxAuditEntries]
	}
	s.mu.Unlock()
}

func (s *Service) recordDiagnostic(diag LaunchDiagnostic) {
	if diag.Timestamp == "" {
		diag.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	s.mu.Lock()
	s.diagnostics = append([]LaunchDiagnostic{diag}, s.diagnostics...)
	if len(s.diagnostics) > maxDiagnostics {
		s.diagnostics = s.diagnostics[:maxDiagnostics]
	}
	s.mu.Unlock()
}

func (s *Service) connect(ctx context.Context, cfg DialConfig) (*SSHSession, error) {
	onClose := func(closedSess *SSHSession) {
		s.publishEvent("bastion.session.closed", map[string]any{
			"session": closedSess.Summary(),
		})
	}
	if s.options.ConnectSession != nil {
		sess, err := s.options.ConnectSession(ctx, cfg)
		if err != nil {
			return nil, err
		}
		sess.mu.Lock()
		sess.onClose = onClose
		sess.mu.Unlock()
		return sess, nil
	}
	return DialSSHSession(ctx, cfg, onClose)
}

func normalizeClientKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mygo", "native", "desktop-mygo":
		return "mygo"
	case "webview", "wails", "classic":
		return "webview"
	case "browser", "web":
		return "browser"
	case "mobile", "ios", "android":
		return "mobile"
	default:
		return ""
	}
}

// SetActiveChatSession records the chat session currently focused in the user's UI
// so newly bridged Xshell/SecureCRT/PuTTY sessions bind automatically to that session.
func (s *Service) SetActiveChatSession(agentID, sessionID, title string) {
	s.SetActiveChatSessionWithClient(agentID, sessionID, title, "", true)
}

// SetActiveChatSessionWithClient records the active chat session along with the reporting
// UI client kind ("mygo" | "webview" | "browser") and whether that client window actually
// held foreground focus. Unfocused background WebView reports never override an active
// native MyGo session.
func (s *Service) SetActiveChatSessionWithClient(agentID, sessionID, title, clientKind string, focused bool) {
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	stitle := strings.TrimSpace(title)
	ckind := normalizeClientKind(clientKind)
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()
	if sid == "" {
		if ckind == "mygo" {
			s.nativeChatAgentID = ""
			s.nativeChatSessionID = ""
			s.nativeChatTitle = ""
			s.nativeChatAt = time.Time{}
			if s.activeChatClientKind == "mygo" {
				s.activeChatAgentID = ""
				s.activeChatSessionID = ""
				s.activeChatTitle = ""
				s.activeChatClientKind = ""
				s.activeChatAt = time.Time{}
			}
			return
		}
		s.activeChatAgentID = ""
		s.activeChatSessionID = ""
		s.activeChatTitle = ""
		s.activeChatClientKind = ""
		s.activeChatAt = time.Time{}
		return
	}
	if ckind == "mygo" {
		s.nativeChatAgentID = aid
		s.nativeChatSessionID = sid
		s.nativeChatTitle = stitle
		s.nativeChatAt = now
		s.activeChatAgentID = aid
		s.activeChatSessionID = sid
		s.activeChatTitle = stitle
		s.activeChatClientKind = "mygo"
		s.activeChatAt = now
		return
	}
	// Background/unfocused WebView or browser tabs must never steal active-chat ownership.
	if !focused {
		return
	}
	s.activeChatAgentID = aid
	s.activeChatSessionID = sid
	s.activeChatTitle = stitle
	s.activeChatClientKind = ckind
	s.activeChatAt = now
}

func (s *Service) lookupChatSessionTitle(ctx context.Context, agentID, sessionID string) string {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || s.options.Store == nil {
		return ""
	}
	aid := strings.TrimSpace(agentID)
	if ctx == nil {
		ctx = context.Background()
	}
	qctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if aid != "" {
		if row, err := s.options.Store.GetSession(qctx, aid, sid); err == nil && row != nil {
			if rawTitle, ok := row["title"].(string); ok {
				return strings.TrimSpace(rawTitle)
			}
		}
	}
	return ""
}

func (s *Service) resolveActiveChatSession(ctx context.Context) (agentID, sessionID, title, clientKind string) {
	const explicitFreshWindow = 5 * time.Minute

	s.mu.RLock()
	expAgent := s.activeChatAgentID
	expSession := s.activeChatSessionID
	expTitle := s.activeChatTitle
	expKind := s.activeChatClientKind
	expAt := s.activeChatAt
	nativeAgent := s.nativeChatAgentID
	nativeSession := s.nativeChatSessionID
	nativeTitle := s.nativeChatTitle
	nativeAt := s.nativeChatAt
	s.mu.RUnlock()

	if expSession != "" && !expAt.IsZero() && time.Since(expAt) > explicitFreshWindow {
		expAgent, expSession, expTitle, expKind, expAt = "", "", "", "", time.Time{}
	}
	if nativeSession != "" && !nativeAt.IsZero() && time.Since(nativeAt) > explicitFreshWindow {
		nativeAgent, nativeSession, nativeTitle, nativeAt = "", "", "", time.Time{}
	}

	var viewAgent, viewSession, viewTitle string
	var viewAt time.Time
	if s.options.ActiveChatSession != nil {
		viewAgent, viewSession, viewTitle, viewAt = s.options.ActiveChatSession()
		viewAgent = strings.TrimSpace(viewAgent)
		viewSession = strings.TrimSpace(viewSession)
		viewTitle = strings.TrimSpace(viewTitle)
	}

	switch {
	// If the user explicitly focused a non-MyGo client strictly after the latest native MyGo report, respect that focus.
	case expSession != "" && expKind != "mygo" && (nativeSession == "" || expAt.After(nativeAt)) && (nativeSession != "" || !viewAt.After(expAt)):
		agentID, sessionID, title, clientKind = expAgent, expSession, expTitle, expKind
	// Whenever Native MyGo has a fresh active session, prefer it over passive background view-lease polling
	// (Wails WebView renews view-lease every 30s even while unfocused behind MyGo on Windows).
	case nativeSession != "":
		agentID, sessionID, title, clientKind = nativeAgent, nativeSession, nativeTitle, "mygo"
	case viewSession != "" && expSession != "":
		if viewAt.After(expAt) {
			agentID, sessionID, title = viewAgent, viewSession, viewTitle
		} else {
			agentID, sessionID, title, clientKind = expAgent, expSession, expTitle, expKind
		}
	case viewSession != "":
		agentID, sessionID, title = viewAgent, viewSession, viewTitle
	case expSession != "":
		agentID, sessionID, title, clientKind = expAgent, expSession, expTitle, expKind
	}

	if sessionID != "" && title == "" {
		title = s.lookupChatSessionTitle(ctx, agentID, sessionID)
	}
	return agentID, sessionID, title, clientKind
}

// BindSession binds or rebinds a bridged SSH session to a specific Astrorder chat session.
func (s *Service) BindSession(ctx context.Context, bastionSessionID, agentID, sessionID, title string) (SessionSummary, error) {
	return s.BindSessionWithClient(ctx, bastionSessionID, agentID, sessionID, title, "")
}

// BindSessionWithClient binds or rebinds a bridged SSH session to a specific chat session
// and records which UI client ("mygo" | "webview" | "browser") owns the binding.
func (s *Service) BindSessionWithClient(ctx context.Context, bastionSessionID, agentID, sessionID, title, clientKind string) (SessionSummary, error) {
	sess := s.getSession(strings.TrimSpace(bastionSessionID))
	if sess == nil {
		return SessionSummary{}, errors.New("SSH 桥接终端会话不存在")
	}
	aid := strings.TrimSpace(agentID)
	sid := strings.TrimSpace(sessionID)
	stitle := strings.TrimSpace(title)
	if sid != "" && stitle == "" {
		stitle = s.lookupChatSessionTitle(ctx, aid, sid)
	}
	sess.BindChatSessionWithClient(aid, sid, stitle, clientKind)
	summary := sess.Summary()
	s.publishEvent("bastion.session.updated", map[string]any{
		"session": summary,
	})
	return summary, nil
}

func matchesChatBinding(boundAgent, boundSess, chatAgent, chatSess string) bool {
	cs := strings.TrimSpace(chatSess)
	if cs == "" {
		return true
	}
	bs := strings.TrimSpace(boundSess)
	if bs == "" || bs != cs {
		return false
	}
	ba := strings.TrimSpace(boundAgent)
	ca := strings.TrimSpace(chatAgent)
	if ba != "" && ca != "" && ba != ca {
		return false
	}
	return true
}

// Handoff establishes a new bastion SSH session from a PuTTY bridge payload,
// immediately discarding ephemeral credentials after dialing.
func (s *Service) Handoff(ctx context.Context, cfg DialConfig) (SessionSummary, error) {
	if strings.TrimSpace(cfg.BoundSessionID) == "" {
		cfg.BoundAgentID, cfg.BoundSessionID, cfg.BoundSessionTitle, cfg.BoundClientKind = s.resolveActiveChatSession(ctx)
	} else if strings.TrimSpace(cfg.BoundSessionTitle) == "" {
		cfg.BoundSessionTitle = s.lookupChatSessionTitle(ctx, cfg.BoundAgentID, cfg.BoundSessionID)
	}
	diag := LaunchDiagnostic{
		Host:          cfg.Host,
		Port:          cfg.Port,
		Username:      cfg.Username,
		Title:         cfg.Title,
		SanitizedArgs: append([]string(nil), cfg.SanitizedArgs...),
	}
	sess, err := s.connect(ctx, cfg)
	// Ensure caller copy cannot retain secrets in memory.
	cfg.Password = ""
	cfg.PrivateKeyPEM = ""
	if err != nil {
		diag.OK = false
		diag.Error = err.Error()
		s.recordDiagnostic(diag)
		return SessionSummary{}, err
	}
	if strings.TrimSpace(cfg.BoundSessionID) != "" {
		sess.BindChatSessionWithClient(cfg.BoundAgentID, cfg.BoundSessionID, cfg.BoundSessionTitle, cfg.BoundClientKind)
	}

	s.mu.Lock()
	s.sessions[sess.ID] = sess
	s.mu.Unlock()

	summary := sess.Summary()
	diag.OK = true
	diag.SessionID = summary.ID
	s.recordDiagnostic(diag)
	evPayload := map[string]any{
		"session": summary,
	}
	if summary.BoundClientKind != "" {
		evPayload["preferred_client"] = summary.BoundClientKind
	}
	s.publishEvent("bastion.session.created", evPayload)
	return summary, nil
}

func (s *Service) authorizeBridgeRequest(w http.ResponseWriter, r *http.Request) bool {
	if !isLoopbackRemote(r.RemoteAddr) {
		writeJSONError(w, http.StatusForbidden, "Bastion bridge only accepts loopback requests")
		return false
	}
	gotToken := strings.TrimSpace(r.Header.Get("X-Bastion-Bridge-Token"))
	if gotToken == "" || subtle.ConstantTimeCompare([]byte(gotToken), []byte(s.bridgeToken)) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "Invalid bastion bridge token")
		return false
	}
	if !s.isPluginEnabled(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "SSH 桥接插件当前已停用，请在星序「功能与插件」中启用")
		return false
	}
	return true
}

// ServeBridge dispatches all loopback bridge endpoints (/handoff and /client/*).
func (s *Service) ServeBridge(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == HandoffPath {
		s.ServeHandoff(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, ClientBridgePrefix) {
		s.ServeClientBridge(w, r)
		return
	}
	writeJSONError(w, http.StatusNotFound, "Unknown bastion bridge endpoint")
}

// RegisterClientSession creates a bridged session backed by an official Xshell / SecureCRT script.
func (s *Service) RegisterClientSession(req ClientRegisterRequest) (SessionSummary, string, error) {
	if strings.TrimSpace(req.BoundSessionID) == "" {
		req.BoundAgentID, req.BoundSessionID, req.BoundSessionTitle, req.BoundClientKind = s.resolveActiveChatSession(context.Background())
	} else if strings.TrimSpace(req.BoundSessionTitle) == "" {
		req.BoundSessionTitle = s.lookupChatSessionTitle(context.Background(), req.BoundAgentID, req.BoundSessionID)
	}
	onClose := func(closedSess *SSHSession) {
		s.publishEvent("bastion.session.closed", map[string]any{
			"session": closedSess.Summary(),
		})
	}
	logsDir := s.logsDir
	if logsDir == "" && strings.TrimSpace(s.options.DataDir) != "" {
		logsDir = filepath.Join(s.options.DataDir, "bastion-ssh", "logs")
	}
	sess, err := NewClientRelaySession(ClientRelayConfig{
		ClientType:        req.ClientType,
		Title:             req.Title,
		Host:              req.Host,
		Username:          req.Username,
		LogsDir:           logsDir,
		InitialScreen:     req.InitialScreen,
		InitialLiveLine:   req.InitialLiveLine,
		HeartbeatWindow:   s.options.RelayHeartbeatWindow,
		BoundAgentID:      req.BoundAgentID,
		BoundSessionID:    req.BoundSessionID,
		BoundSessionTitle: req.BoundSessionTitle,
		BoundClientKind:   req.BoundClientKind,
	}, onClose)
	if err != nil {
		return SessionSummary{}, "", err
	}

	s.mu.Lock()
	s.sessions[sess.ID] = sess
	s.mu.Unlock()

	summary := sess.Summary()
	s.recordDiagnostic(LaunchDiagnostic{
		Host:          summary.Host,
		Port:          summary.Port,
		Username:      summary.Username,
		Title:         summary.Title,
		SanitizedArgs: []string{"official-client:" + summary.ClientType},
		OK:            true,
		SessionID:     summary.ID,
	})
	evPayload := map[string]any{
		"session": summary,
	}
	if summary.BoundClientKind != "" {
		evPayload["preferred_client"] = summary.BoundClientKind
	}
	s.publishEvent("bastion.session.created", evPayload)
	return summary, sess.LogFilePath(), nil
}

// ServeClientBridge handles loopback official-client script endpoints under /api/v1/bastion-ssh/client/*.
// All poll requests return immediately (non-blocking) so Xshell/SecureCRT's UI thread never freezes.
func (s *Service) ServeClientBridge(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeBridgeRequest(w, r) {
		return
	}

	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, ClientBridgePrefix), "/")
	formatText := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("format")), "text")

	if rest == "register" {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		var req ClientRegisterRequest
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxHandoffBodyBytes+1))
		if err != nil || int64(len(raw)) > maxHandoffBodyBytes {
			writeJSONError(w, http.StatusBadRequest, "Invalid register payload")
			return
		}
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.Contains(ct, "application/json") && len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
				return
			}
		} else {
			req.ClientType = r.URL.Query().Get("client")
			req.Title = r.URL.Query().Get("title")
			req.Host = r.URL.Query().Get("host")
			req.Username = r.URL.Query().Get("username")
			req.InitialLiveLine = r.URL.Query().Get("line")
			req.BoundAgentID = r.URL.Query().Get("chat_agent_id")
			req.BoundSessionID = r.URL.Query().Get("chat_session_id")
			req.BoundSessionTitle = r.URL.Query().Get("chat_session_title")
			if len(raw) > 0 {
				req.InitialScreen = string(raw)
			}
		}
		summary, logPath, err := s.RegisterClientSession(req)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if formatText {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprintf(w, "SESSION_ID=%s\nLOG_PATH=%s\n", summary.ID, logPath)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"session":  summary,
			"log_path": logPath,
		})
		return
	}

	parts := strings.Split(rest, "/")
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		writeJSONError(w, http.StatusNotFound, "Unknown client bridge route")
		return
	}
	sessionID := strings.TrimSpace(parts[0])
	action := strings.TrimSpace(parts[1])

	switch action {
	case "poll":
		if r.Method != http.MethodGet {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		sess := s.getSession(sessionID)
		if sess == nil {
			writeJSONError(w, http.StatusGone, "session closed")
			return
		}
		if newTitle := strings.TrimSpace(r.URL.Query().Get("title")); newTitle != "" {
			if sess.UpdateTitle(newTitle) {
				s.publishEvent("bastion.session.updated", map[string]any{
					"session": sess.Summary(),
				})
			}
		}
		if r.URL.Query().Has("line") {
			sess.UpdateLiveLine(r.URL.Query().Get("line"))
		}
		data, closed := sess.DrainPendingInput()
		if closed {
			writeJSONError(w, http.StatusGone, "session closed")
			return
		}
		if formatText {
			if len(data) == 0 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"data": string(data),
		})
		return

	case "output":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		sess := s.getSession(sessionID)
		if sess == nil {
			writeJSONError(w, http.StatusGone, "session closed")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxHandoffBodyBytes+1))
		if err != nil || int64(len(raw)) > maxHandoffBodyBytes {
			writeJSONError(w, http.StatusBadRequest, "Output payload too large")
			return
		}
		chunk := raw
		if strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			var body struct {
				Data string `json:"data"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
				return
			}
			chunk = []byte(body.Data)
		}
		if err := sess.PushClientOutput(chunk); err != nil {
			writeJSONError(w, http.StatusGone, err.Error())
			return
		}
		w.WriteHeader(http.StatusOK)
		return

	case "close":
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
			return
		}
		if sess := s.getSession(sessionID); sess != nil {
			sess.Close("官方终端脚本已断开")
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	writeJSONError(w, http.StatusNotFound, "Unknown client bridge action")
}

// ServeHandoff handles POST /api/v1/bastion-ssh/handoff strictly from loopback callers
// authenticated with the per-user X-Bastion-Bridge-Token.
func (s *Service) ServeHandoff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !s.authorizeBridgeRequest(w, r) {
		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, maxHandoffBodyBytes+1))
	if err != nil || int64(len(raw)) > maxHandoffBodyBytes {
		writeJSONError(w, http.StatusBadRequest, "Invalid handoff payload")
		return
	}
	var cfg DialConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON payload")
		return
	}
	// Scrub raw body buffer after unmarshaling.
	for i := range raw {
		raw[i] = 0
	}

	summary, err := s.Handoff(r.Context(), cfg)
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"session": summary,
	})
}

// ServeWS streams live interactive xterm.js terminal I/O over WebSocket for a bastion session.
func (s *Service) ServeWS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if s.options.WSAuthorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "WebSocket auth unavailable")
		return
	}
	if failure := s.options.WSAuthorizer.AuthorizeBrowserWebSocket(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}
	if !s.isPluginEnabled(r.Context()) {
		writeJSONError(w, http.StatusForbidden, "Plugin bastion-ssh is disabled")
		return
	}

	sessionID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, WSPathPrefix))
	sessionID = strings.Trim(sessionID, "/")
	sess := s.getSession(sessionID)
	if sess == nil {
		writeJSONError(w, http.StatusNotFound, "SSH 桥接终端会话不存在")
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(256 * 1024)

	replay, ch, unsub, closed := sess.Subscribe()
	defer unsub()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	if len(replay) > 0 {
		_ = conn.Write(ctx, websocket.MessageBinary, replay)
	}
	if closed {
		_ = conn.Write(ctx, websocket.MessageText, []byte("\r\n\x1b[33m[终端桥接连接已断开]\x1b[0m\r\n"))
		_ = conn.Close(websocket.StatusNormalClosure, "session closed")
		return
	}

	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case chunk, ok := <-ch:
				if !ok {
					_ = conn.Write(context.Background(), websocket.MessageText, []byte("\r\n\x1b[33m[终端桥接连接已断开]\x1b[0m\r\n"))
					_ = conn.Close(websocket.StatusNormalClosure, "session closed")
					return
				}
				writeCtx, wCancel := context.WithTimeout(ctx, 10*time.Second)
				wErr := conn.Write(writeCtx, websocket.MessageBinary, chunk)
				wCancel()
				if wErr != nil {
					return
				}
			}
		}
	}()

	for {
		kind, data, readErr := conn.Read(ctx)
		if readErr != nil {
			return
		}
		if kind == websocket.MessageText && len(data) > 0 && data[0] == '{' {
			var ctrl struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &ctrl) == nil {
				switch ctrl.Type {
				case "resize":
					_ = sess.Resize(ctrl.Cols, ctrl.Rows)
					continue
				case "interrupt":
					_ = sess.Interrupt()
					continue
				case "close":
					sess.Close("终端标签页主动断开")
					return
				}
			}
		}
		if err := sess.WriteInput(data); err != nil {
			return
		}
	}
}

func (s *Service) getSession(id string) *SSHSession {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id == "" {
		// Return most recently active connected session when omitted.
		var best *SSHSession
		for _, sess := range s.sessions {
			sess.mu.RLock()
			closed := sess.closed
			la := sess.lastActive
			sess.mu.RUnlock()
			if closed {
				continue
			}
			if best == nil {
				best = sess
				continue
			}
			best.mu.RLock()
			bestLA := best.lastActive
			best.mu.RUnlock()
			if la.After(bestLA) {
				best = sess
			}
		}
		return best
	}
	return s.sessions[id]
}

// getSessionForChat resolves a bridged SSH session strictly within the caller chat session's scope.
// Sessions bound to a different chat session are never returned or hijacked.
func (s *Service) getSessionForChat(bastionID, chatAgentID, chatSessionID string) (*SSHSession, error) {
	bid := strings.TrimSpace(bastionID)
	ca := strings.TrimSpace(chatAgentID)
	cs := strings.TrimSpace(chatSessionID)
	if cs == "" {
		sess := s.getSession(bid)
		if sess == nil {
			return nil, errors.New("当前没有在线的 SSH 桥接终端会话；请提示用户先在官方 Xshell / SecureCRT 登录目标主机并运行桥接脚本")
		}
		return sess, nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if bid != "" {
		sess := s.sessions[bid]
		if sess == nil {
			return nil, errors.New("未找到指定的 SSH 桥接终端会话")
		}
		bAgent, bSess, bTitle := sess.BoundChatSession()
		if bSess != "" && !matchesChatBinding(bAgent, bSess, ca, cs) {
			owner := bTitle
			if owner == "" {
				owner = bSess
			}
			return nil, fmt.Errorf("终端「%s」已绑定到其他会话（%s），当前会话无权操作；如需在本会话使用，请先在当前会话的「SSH 桥接 → 接入与策略」中转绑", sess.GetTitle(), owner)
		}
		return sess, nil
	}

	var bestBound *SSHSession
	var bestBoundLA time.Time
	var bestUnbound *SSHSession
	var bestUnboundLA time.Time
	otherConnected := 0

	for _, sess := range s.sessions {
		sess.mu.RLock()
		closed := sess.closed
		la := sess.lastActive
		bAgent := sess.boundAgentID
		bSess := sess.boundSessionID
		sess.mu.RUnlock()
		if closed {
			continue
		}
		if matchesChatBinding(bAgent, bSess, ca, cs) {
			if bestBound == nil || la.After(bestBoundLA) {
				bestBound = sess
				bestBoundLA = la
			}
		} else if bSess == "" {
			if bestUnbound == nil || la.After(bestUnboundLA) {
				bestUnbound = sess
				bestUnboundLA = la
			}
		} else {
			otherConnected++
		}
	}

	if bestBound != nil {
		return bestBound, nil
	}
	if bestUnbound != nil {
		return bestUnbound, nil
	}
	if otherConnected > 0 {
		return nil, fmt.Errorf("当前会话暂无已绑定的在线 SSH 桥接终端（其他会话有 %d 台在线终端；请在当前会话重新桥接，或在「SSH 桥接 → 接入与策略」中将其转绑到当前会话）", otherConnected)
	}
	return nil, errors.New("当前没有在线的 SSH 桥接终端会话；请提示用户先在官方 Xshell / SecureCRT 登录目标主机并运行桥接脚本")
}

// ListSessionsForChat returns sessions visible to a chat session (bound to it or unbound),
// along with the count of connected sessions currently bound to other chat sessions.
func (s *Service) ListSessionsForChat(chatAgentID, chatSessionID string) (visible []SessionSummary, otherConnected int) {
	all := s.ListSessions()
	cs := strings.TrimSpace(chatSessionID)
	if cs == "" {
		return all, 0
	}
	visible = make([]SessionSummary, 0, len(all))
	for _, item := range all {
		if matchesChatBinding(item.BoundAgentID, item.BoundSessionID, chatAgentID, cs) || item.BoundSessionID == "" {
			visible = append(visible, item)
		} else if item.State == "connected" {
			otherConnected++
		}
	}
	return visible, otherConnected
}

// ListSessions returns all connected sessions first, followed by recently closed sessions.
func (s *Service) ListSessions() []SessionSummary {
	s.mu.RLock()
	items := make([]SessionSummary, 0, len(s.sessions))
	for _, sess := range s.sessions {
		items = append(items, sess.Summary())
	}
	s.mu.RUnlock()

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].State != items[j].State {
			return items[i].State == "connected"
		}
		return items[i].LastActiveAt > items[j].LastActiveAt
	})
	return items
}

func (s *Service) ListPendingApprovals() []ApprovalItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ApprovalItem, 0, len(s.approvals))
	for _, pa := range s.approvals {
		if pa.item.Status == "pending" {
			out = append(out, pa.item)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out
}

func (s *Service) DecideApproval(approvalID string, approve bool) (ApprovalItem, error) {
	s.mu.Lock()
	pa, ok := s.approvals[approvalID]
	if !ok {
		s.mu.Unlock()
		return ApprovalItem{}, errors.New("审批请求不存在或已过期")
	}
	if approve {
		pa.item.Status = "approved"
	} else {
		pa.item.Status = "rejected"
	}
	item := pa.item
	delete(s.approvals, approvalID)
	s.mu.Unlock()

	select {
	case pa.decision <- approve:
	default:
	}
	s.publishEvent("bastion.approval.resolved", map[string]any{
		"approval": item,
	})
	return item, nil
}

// ExecuteForUser runs a command directly triggered by the human user in Astrorder UI.
func (s *Service) ExecuteForUser(ctx context.Context, sessionID string, req ExecRequest) (*ExecResult, error) {
	sess := s.getSession(sessionID)
	if sess == nil {
		return nil, errors.New("未找到在线的 SSH 桥接终端会话，请先在 Xshell / SecureCRT 中运行桥接脚本")
	}
	risk, _ := ClassifyCommand(req.Command)
	start := time.Now()
	runID := "brun_" + randomHex(5)

	if req.Raw {
		sendEnter := true
		if req.SendEnter != nil {
			sendEnter = *req.SendEnter
		}
		payload := req.Command
		if sendEnter && !strings.HasSuffix(payload, "\n") && !strings.HasSuffix(payload, "\r") {
			payload += "\r"
		}
		if err := sess.WriteInput([]byte(payload)); err != nil {
			return nil, err
		}
		dur := time.Since(start).Milliseconds()
		s.recordAudit(AuditEntry{
			SessionID:    sess.ID,
			SessionTitle: sess.GetTitle(),
			Source:       "user",
			Command:      req.Command,
			Risk:         risk,
			Decision:     "executed",
			ExitCode:     0,
			DurationMS:   dur,
			Detail:       fmt.Sprintf("raw send_enter=%v", sendEnter),
		})
		return &ExecResult{
			RunID:      runID,
			SessionID:  sess.ID,
			OK:         true,
			Command:    req.Command,
			Risk:       risk,
			Output:     "",
			ExitCode:   0,
			Raw:        true,
			DurationMS: dur,
		}, nil
	}

	s.mu.RLock()
	defaultTimeout := s.config.DefaultTimeoutSec
	s.mu.RUnlock()
	timeoutSec := req.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = defaultTimeout
	}

	out, rc, timedOut, err := sess.ExecCommand(ctx, req.Command, time.Duration(timeoutSec)*time.Second)
	dur := time.Since(start).Milliseconds()
	decision := "executed"
	detail := ""
	if err != nil {
		decision = "failed"
		detail = err.Error()
	} else if timedOut {
		detail = "command timed out; partial output captured"
	}
	s.recordAudit(AuditEntry{
		SessionID:    sess.ID,
		SessionTitle: sess.GetTitle(),
		Source:       "user",
		Command:      req.Command,
		Risk:         risk,
		Decision:     decision,
		ExitCode:     rc,
		DurationMS:   dur,
		Detail:       detail,
	})
	if err != nil {
		return nil, err
	}
	return &ExecResult{
		RunID:      runID,
		SessionID:  sess.ID,
		OK:         !timedOut && (rc == 0 || rc < 0),
		Command:    req.Command,
		Risk:       risk,
		Output:     out,
		ExitCode:   rc,
		TimedOut:   timedOut,
		DurationMS: dur,
	}, nil
}

// ExecuteForAgent runs a command requested by an Agent through bastion-ssh.exec,
// enforcing the configured manual vs readonly_auto approval gate (with Decision Model
// read-only verification for multi-line/complex diagnostic scripts).
func (s *Service) ExecuteForAgent(ctx context.Context, sessionID, command, callerAgent string, timeoutSec int) (*ExecResult, error) {
	return s.ExecuteForAgentInChat(ctx, sessionID, command, callerAgent, "", timeoutSec)
}

// ExecuteForAgentInChat runs a command requested by an Agent scoped strictly to the caller chat session,
// binding any generated approval card to the owning chat session so unrelated sessions are never interrupted.
func (s *Service) ExecuteForAgentInChat(ctx context.Context, sessionID, command, callerAgent, callerSessionID string, timeoutSec int) (*ExecResult, error) {
	sess, err := s.getSessionForChat(sessionID, callerAgent, callerSessionID)
	if err != nil {
		return nil, err
	}
	risk, reason := ClassifyCommand(command)
	s.mu.RLock()
	policy := s.config.Policy
	defaultTimeout := s.config.DefaultTimeoutSec
	s.mu.RUnlock()

	autoAllowed := false
	decisionTag := "auto_readonly"
	auditDetail := reason

	switch {
	case policy == PolicyReadOnlyAuto && risk == RiskReadOnly:
		autoAllowed = true
		decisionTag = "auto_readonly"
		auditDetail = reason

	case policy == PolicyReadOnlyAuto && risk == RiskWrite:
		// Stage 1.5: deterministic guardrails that the Decision Model must never bypass.
		if blockRisk, blockReason, blocked := isHardBlockedForDecisionReadOnly(command); blocked {
			risk = blockRisk
			reason = blockReason
			auditDetail = blockReason
		} else {
			// Stage 2: invoke Astrorder's Decision Model (System One) in fail-closed mode.
			verdict, evalErr := s.evaluateCommandWithDecisionModel(ctx, CommandDecisionRequest{
				Command:      command,
				Host:         sess.Host,
				SessionTitle: sess.GetTitle(),
				StaticRisk:   risk,
				StaticReason: reason,
			})
			switch {
			case evalErr == nil && verdict.ReadOnly && verdict.Risk == RiskReadOnly:
				risk = RiskReadOnly
				if strings.TrimSpace(verdict.Reason) != "" {
					reason = verdict.Reason
				} else {
					reason = "决策模型校验通过：纯只读诊断脚本"
				}
				autoAllowed = true
				decisionTag = "auto_readonly_decision"
				auditDetail = reason

			case evalErr == nil:
				if verdict.Risk == RiskDangerous {
					risk = RiskDangerous
				}
				if strings.TrimSpace(verdict.Reason) != "" {
					reason = verdict.Reason
				} else {
					reason = "决策模型判定非纯只读脚本，请人工审批确认"
				}
				auditDetail = reason

			case errors.Is(evalErr, ErrDecisionModelUnconfigured):
				reason = "未配置决策模型，复杂/多行命令已转人工审批（可在「设置 → AI 供应商 → 决策模型服务」中配置）"
				auditDetail = reason

			default:
				s.logger.Warn("bastion-ssh decision model command evaluation failed; falling back to manual approval", "error", evalErr)
				reason = "决策模型校验超时或不可用，已保守转人工审批"
				auditDetail = reason
			}
		}
	}

	if !autoAllowed {
		chatAgent, chatSession, chatTitle := sess.BoundChatSession()
		if chatSession == "" && strings.TrimSpace(callerSessionID) != "" {
			chatAgent = strings.TrimSpace(callerAgent)
			chatSession = strings.TrimSpace(callerSessionID)
			chatTitle = s.lookupChatSessionTitle(ctx, chatAgent, chatSession)
		} else if chatSession != "" && chatTitle == "" {
			chatTitle = s.lookupChatSessionTitle(ctx, chatAgent, chatSession)
		}
		approvalID := "bap_" + randomHex(5)
		pa := &pendingApproval{
			item: ApprovalItem{
				ID:               approvalID,
				SessionID:        sess.ID,
				SessionTitle:     sess.GetTitle(),
				Host:             sess.Host,
				Command:          command,
				Risk:             risk,
				Reason:           reason,
				CallerAgent:      callerAgent,
				ChatAgentID:      chatAgent,
				ChatSessionID:    chatSession,
				ChatSessionTitle: chatTitle,
				ChatClientKind:   sess.BoundClientKind(),
				Status:           "pending",
				CreatedAt:        time.Now().UTC().Format(time.RFC3339),
			},
			decision: make(chan bool, 1),
		}
		itemCopy := pa.item
		s.mu.Lock()
		s.approvals[approvalID] = pa
		s.mu.Unlock()

		s.publishEvent("bastion.approval.created", map[string]any{
			"approval": itemCopy,
		})

		waitTimer := time.NewTimer(approvalWaitTimeout)
		defer waitTimer.Stop()

		var approved bool
		select {
		case approved = <-pa.decision:
		case <-waitTimer.C:
			s.mu.Lock()
			if cur, exists := s.approvals[approvalID]; exists {
				cur.item.Status = "expired"
				delete(s.approvals, approvalID)
				s.publishEvent("bastion.approval.resolved", map[string]any{"approval": cur.item})
			}
			s.mu.Unlock()
			s.recordAudit(AuditEntry{
				SessionID:    sess.ID,
				SessionTitle: sess.GetTitle(),
				Source:       "agent",
				Command:      command,
				Risk:         risk,
				Decision:     "rejected",
				ExitCode:     -1,
				Detail:       "等待用户审批超时（120秒）",
			})
			return nil, errors.New("等待用户在星序中批准远程终端命令超时，请提醒用户确认")
		case <-ctx.Done():
			s.mu.Lock()
			delete(s.approvals, approvalID)
			s.mu.Unlock()
			return nil, ctx.Err()
		}

		if !approved {
			s.recordAudit(AuditEntry{
				SessionID:    sess.ID,
				SessionTitle: sess.GetTitle(),
				Source:       "agent",
				Command:      command,
				Risk:         risk,
				Decision:     "rejected",
				ExitCode:     -1,
				Detail:       "用户拒绝执行该远程终端命令",
			})
			return nil, errors.New("用户已拒绝在远程终端执行该命令")
		}
		decisionTag = "approved"
		auditDetail = reason
	}

	if timeoutSec <= 0 {
		timeoutSec = defaultTimeout
	}
	start := time.Now()
	out, rc, timedOut, err := sess.ExecCommand(ctx, command, time.Duration(timeoutSec)*time.Second)
	dur := time.Since(start).Milliseconds()
	if err != nil {
		s.recordAudit(AuditEntry{
			SessionID:    sess.ID,
			SessionTitle: sess.GetTitle(),
			Source:       "agent",
			Command:      command,
			Risk:         risk,
			Decision:     "failed",
			ExitCode:     -1,
			DurationMS:   dur,
			Detail:       err.Error(),
		})
		return nil, err
	}
	s.recordAudit(AuditEntry{
		SessionID:    sess.ID,
		SessionTitle: sess.GetTitle(),
		Source:       "agent",
		Command:      command,
		Risk:         risk,
		Decision:     decisionTag,
		ExitCode:     rc,
		DurationMS:   dur,
		Detail:       auditDetail,
	})
	return &ExecResult{
		RunID:          "brun_" + randomHex(5),
		SessionID:      sess.ID,
		OK:             !timedOut && (rc == 0 || rc < 0),
		Command:        command,
		Risk:           risk,
		Decision:       decisionTag,
		DecisionReason: auditDetail,
		Output:         out,
		ExitCode:       rc,
		TimedOut:       timedOut,
		DurationMS:     dur,
	}, nil
}

func (s *Service) UpdateConfig(ctx context.Context, cfg Config) (Config, error) {
	normalized := normalizeConfig(cfg)
	if s.options.Store != nil {
		if err := s.options.Store.SetPreference(ctx, PrefConfigKey, normalized, true); err != nil {
			return Config{}, err
		}
	}
	s.mu.Lock()
	s.config = normalized
	s.mu.Unlock()
	s.writeBridgeTokenFile()
	return normalized, nil
}

func (s *Service) resolveBridgeExePath() (string, bool) {
	candidates := []string{}
	if strings.TrimSpace(s.options.DataDir) != "" {
		candidates = append(candidates, filepath.Join(s.options.DataDir, "bastion-ssh", "bin", "putty.exe"))
	}
	if strings.TrimSpace(s.options.BridgeExePath) != "" {
		candidates = append(candidates, filepath.Clean(s.options.BridgeExePath))
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return p, true
		}
	}
	if len(candidates) > 0 {
		return candidates[0], false
	}
	return "", false
}

// EnsureBridgeExecutable downloads putty.exe on demand (Windows only) into the writable data directory.
func (s *Service) EnsureBridgeExecutable(ctx context.Context) (string, error) {
	if p, ok := s.resolveBridgeExePath(); ok {
		return p, nil
	}
	if s.options.EnsureBridgeExe == nil {
		if runtime.GOOS != "windows" {
			return "", errors.New("PuTTY 桥接程序仅适用于 Windows 系统")
		}
		return "", errors.New("未配置 PuTTY 桥接程序按需下载器")
	}
	dest := ""
	if strings.TrimSpace(s.options.DataDir) != "" {
		dest = filepath.Join(s.options.DataDir, "bastion-ssh", "bin", "putty.exe")
	} else {
		dest = strings.TrimSpace(s.options.BridgeExePath)
	}
	return s.options.EnsureBridgeExe(ctx, dest)
}

func (s *Service) StatusSnapshot() map[string]any {
	s.mu.RLock()
	cfg := s.config
	diags := append([]LaunchDiagnostic(nil), s.diagnostics...)
	s.mu.RUnlock()

	sessions := s.ListSessions()
	connectedCount := 0
	for _, sess := range sessions {
		if sess.State == "connected" {
			connectedCount++
		}
	}
	bridgePath, bridgeInstalled := s.resolveBridgeExePath()
	displayBridgePath := ""
	if bridgeInstalled {
		displayBridgePath = bridgePath
	} else if s.options.EnsureBridgeExe == nil {
		// Preserve legacy explicit path in unit tests without downloader configured.
		displayBridgePath = strings.TrimSpace(s.options.BridgeExePath)
	}
	statusCtx, statusCancel := context.WithTimeout(context.Background(), 1*time.Second)
	decisionConfigured, decisionModel := s.DecisionModelStatus(statusCtx)
	statusCancel()

	return map[string]any{
		"ok":                        true,
		"bridge_exe_path":           displayBridgePath,
		"bridge_exe_installed":      bridgeInstalled,
		"bridge_exe_supported":      runtime.GOOS == "windows",
		"xshell_script_path":        s.options.XshellScriptPath,
		"securecrt_script_path":     s.options.SecureCRTScriptPath,
		"bridge_token_file":         s.tokenFile,
		"config":                    cfg,
		"decision_model_configured": decisionConfigured,
		"decision_model_name":       decisionModel,
		"connected_count":           connectedCount,
		"sessions":                  sessions,
		"pending_approvals":         s.ListPendingApprovals(),
		"diagnostics":               diags,
	}
}

func isLoopbackRemote(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": msg, "detail": msg})
}

func parsePositiveInt(raw string, fallback int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && v > 0 {
		return v
	}
	return fallback
}
