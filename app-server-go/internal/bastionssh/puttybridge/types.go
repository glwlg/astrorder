// Package puttybridge holds the minimal, zero-server-dependency PuTTY argument parser,
// Windows registry saved-session loader, and loopback handoff payload types shared by
// the standalone astrorder-bastion-putty launcher and the server-side bastionssh plugin.
package puttybridge

const (
	// HandoffPath is the loopback HTTP endpoint on astrorder-app that accepts PuTTY handoffs.
	HandoffPath = "/api/v1/bastion-ssh/handoff"
)

// DialConfig carries ephemeral connection parameters parsed from a bastion PuTTY invocation.
// Sensitive fields (Password, PrivateKeyPEM) are consumed once during SSH handshake and immediately zeroed.
type DialConfig struct {
	Host              string   `json:"host"`
	Port              int      `json:"port"`
	Username          string   `json:"username"`
	Password          string   `json:"password,omitempty"`
	PrivateKeyPEM     string   `json:"private_key_pem,omitempty"`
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

// PuttySavedSession holds fields resolved from a saved PuTTY session (Windows Registry).
type PuttySavedSession struct {
	HostName      string
	PortNumber    int
	UserName      string
	WinTitle      string
	PublicKeyFile string
	Protocol      string
}

// PuttySessionLoader resolves a PuTTY -load <name> session; nil defaults to loadPuttyRegistrySession.
type PuttySessionLoader func(name string) (*PuttySavedSession, error)
