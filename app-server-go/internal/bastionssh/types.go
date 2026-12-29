// Package bastionssh implements the hot-pluggable Astrorder Bastion SSH Terminal plugin.
// It receives authorized Windows bastion SSO launches via a PuTTY-compatible bridge binary,
// establishes the SSH PTY directly to the company bastion (preserving full bastion auth & audit),
// immediately zeroes ephemeral credentials from memory without persisting or exposing them,
// and streams the live PTY to Astrorder's Sidecar terminal and controlled command runner.
package bastionssh

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
)

const (
	PluginID           = "bastion-ssh"
	PanelID            = "bastion-terminal-panel"
	MediaType          = "application/x-bastion-ssh"
	HandoffPath        = "/api/v1/bastion-ssh/handoff"
	ClientBridgePrefix = "/api/v1/bastion-ssh/client/"
	WSPathPrefix       = "/ws/v1/bastion-ssh/sessions/"

	ClientDirectSSH = "direct_ssh"
	ClientXshell    = "xshell"
	ClientSecureCRT = "securecrt"

	PolicyManual       = "manual"
	PolicyReadOnlyAuto = "readonly_auto"

	RiskReadOnly  = "readonly"
	RiskWrite     = "write"
	RiskDangerous = "dangerous"

	PrefConfigKey = "bastion_ssh:config"
)

// MatchesBridge reports whether path targets the loopback bastion bridge endpoints
// (either PuTTY handoff or official Xshell/SecureCRT client script relay).
func MatchesBridge(path string) bool {
	return path == HandoffPath || strings.HasPrefix(path, ClientBridgePrefix)
}

// EventPublisher emits real-time events to connected Astrorder browser/desktop clients.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, payload map[string]any) error
}

// BrowserWSAuthorizer authorizes WebSocket connections from the Astrorder UI.
type BrowserWSAuthorizer interface {
	AuthorizeBrowserWebSocket(*http.Request) *auth.Error
}

// EnabledChecker reports whether the bastion-ssh plugin is currently enabled in pluginhost.
type EnabledChecker func(ctx context.Context) bool

// Options configure the Bastion SSH builtin plugin service.
type Options struct {
	Store                *store.Store
	DataDir              string
	ServerURL            string
	BridgeExePath        string
	EnsureBridgeExe      func(ctx context.Context, destPath string) (string, error)
	XshellScriptPath     string
	SecureCRTScriptPath  string
	RelayHeartbeatWindow time.Duration // optional override for tests (default 20s)
	EventPub             EventPublisher
	WSAuthorizer         BrowserWSAuthorizer
	IsEnabled            EnabledChecker
	HTTPClient           *http.Client
	CommandDecision      CommandDecisionEvaluator // optional override for tests
	ActiveChatSession    func() (agentID, sessionID, title string, at time.Time)
	Logger               *slog.Logger
	ConnectSession       func(ctx context.Context, cfg DialConfig) (*SSHSession, error) // test hook
}

// Config holds user-configurable settings for the Bastion SSH plugin.
type Config struct {
	Policy            string `json:"policy"`                        // "manual" (default) | "readonly_auto"
	FallbackPuttyPath string `json:"fallback_putty_path,omitempty"` // optional real putty.exe when Astrorder is offline
	DefaultTimeoutSec int    `json:"default_timeout_sec,omitempty"` // default 60
}

// DialConfig carries ephemeral connection parameters parsed from a bastion PuTTY invocation.
// Sensitive fields (Password, PrivateKeyPEM) are consumed once during SSH handshake and immediately zeroed.
type DialConfig struct {
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	Password      string   `json:"password,omitempty"`
	PrivateKeyPEM string   `json:"private_key_pem,omitempty"`
	Title             string   `json:"title,omitempty"`
	Protocol          string   `json:"protocol,omitempty"` // "ssh"
	SanitizedArgs     []string `json:"sanitized_args,omitempty"`
	BoundAgentID      string   `json:"bound_agent_id,omitempty"`
	BoundSessionID    string   `json:"bound_session_id,omitempty"`
	BoundSessionTitle string   `json:"bound_session_title,omitempty"`
	BoundClientKind   string   `json:"bound_client_kind,omitempty"`
}

// BridgeTokenFile is written with 0600 permissions under <DataDir>/bastion-ssh/bridge-token.json
// so the local PuTTY bridge executable can hand off sessions strictly over loopback.
type BridgeTokenFile struct {
	ServerURL         string `json:"server_url"`
	Token             string `json:"token"`
	FallbackPuttyPath string `json:"fallback_putty_path,omitempty"`
	UpdatedAt         string `json:"updated_at"`
}

// SessionSummary is the non-secret view of an active or recently closed bastion SSH session.
type SessionSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	ClientType   string `json:"client_type,omitempty"` // "direct_ssh" | "xshell" | "securecrt"
	State        string `json:"state"`                 // "connected" | "closed"
	ConnectedAt  string `json:"connected_at"`
	LastActiveAt string `json:"last_active_at"`
	ClosedAt     string `json:"closed_at,omitempty"`
	CloseReason       string `json:"close_reason,omitempty"`
	TailPreview       string `json:"tail_preview,omitempty"`
	Busy              bool   `json:"busy"`
	BoundAgentID      string `json:"bound_agent_id,omitempty"`
	BoundSessionID    string `json:"bound_session_id,omitempty"`
	BoundSessionTitle string `json:"bound_session_title,omitempty"`
	BoundClientKind   string `json:"bound_client_kind,omitempty"`
}

// ClientRegisterRequest registers an already-logged-in official terminal client tab (Xshell / SecureCRT).
type ClientRegisterRequest struct {
	ClientType        string `json:"client_type"`
	Title             string `json:"title"`
	Host              string `json:"host,omitempty"`
	Username          string `json:"username,omitempty"`
	InitialScreen     string `json:"initial_screen,omitempty"`
	InitialLiveLine   string `json:"initial_live_line,omitempty"`
	BoundAgentID      string `json:"bound_agent_id,omitempty"`
	BoundSessionID    string `json:"bound_session_id,omitempty"`
	BoundSessionTitle string `json:"bound_session_title,omitempty"`
	BoundClientKind   string `json:"bound_client_kind,omitempty"`
}

// ExecRequest requests running a command inside an active bastion PTY session.
type ExecRequest struct {
	Command    string `json:"command"`
	Raw        bool   `json:"raw,omitempty"`        // true: send raw text to PTY without sentinel capture
	SendEnter  *bool  `json:"send_enter,omitempty"` // for raw mode: default true; false fills input without pressing Enter
	TimeoutSec int    `json:"timeout_sec,omitempty"`
}

// ExecResult reports captured output & exit status from a bastion command execution.
type ExecResult struct {
	RunID          string `json:"run_id"`
	SessionID      string `json:"session_id"`
	OK             bool   `json:"ok"`
	Command        string `json:"command"`
	Risk           string `json:"risk"`
	Decision       string `json:"decision,omitempty"`
	DecisionReason string `json:"decision_reason,omitempty"`
	Output         string `json:"output"`
	ExitCode       int    `json:"exit_code"`
	TimedOut       bool   `json:"timed_out,omitempty"`
	Raw            bool   `json:"raw,omitempty"`
	DurationMS     int64  `json:"duration_ms"`
}

// ApprovalItem represents a pending Agent bastion.exec command awaiting explicit user approval.
type ApprovalItem struct {
	ID           string `json:"id"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	Host         string `json:"host"`
	Command      string `json:"command"`
	Risk         string `json:"risk"`
	Reason           string `json:"reason"`
	CallerAgent      string `json:"caller_agent,omitempty"`
	ChatAgentID      string `json:"chat_agent_id,omitempty"`
	ChatSessionID    string `json:"chat_session_id,omitempty"`
	ChatSessionTitle string `json:"chat_session_title,omitempty"`
	ChatClientKind   string `json:"chat_client_kind,omitempty"`
	Status           string `json:"status"` // "pending" | "approved" | "rejected" | "expired"
	CreatedAt        string `json:"created_at"`
}

// AuditEntry logs every user or Agent command executed through the bastion SSH plugin.
type AuditEntry struct {
	ID           string `json:"id"`
	Timestamp    string `json:"timestamp"`
	SessionID    string `json:"session_id"`
	SessionTitle string `json:"session_title"`
	Source       string `json:"source"` // "user" | "agent"
	Command      string `json:"command"`
	Risk         string `json:"risk"`
	Decision     string `json:"decision"` // "executed" | "approved" | "auto_readonly" | "auto_readonly_decision" | "rejected" | "failed"
	ExitCode     int    `json:"exit_code"`
	DurationMS   int64  `json:"duration_ms"`
	Detail       string `json:"detail,omitempty"`
}

// LaunchDiagnostic records sanitized (secret-free) metadata about recent bastion SSO handoffs
// to aid first-time bastion compatibility troubleshooting without ever recording passwords.
type LaunchDiagnostic struct {
	Timestamp     string   `json:"timestamp"`
	Host          string   `json:"host"`
	Port          int      `json:"port"`
	Username      string   `json:"username"`
	Title         string   `json:"title,omitempty"`
	SanitizedArgs []string `json:"sanitized_args,omitempty"`
	OK            bool     `json:"ok"`
	SessionID     string   `json:"session_id,omitempty"`
	Error         string   `json:"error,omitempty"`
}
