package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"astrorder.dev/session-daemon/internal/process"
	core "astrorder.dev/session-daemon/internal/runtime"
	"astrorder.dev/session-daemon/internal/runtime/activity"
	codexrt "astrorder.dev/session-daemon/internal/runtime/codex"
	grokrt "astrorder.dev/session-daemon/internal/runtime/grok"
	sshtrans "astrorder.dev/session-daemon/internal/transport/ssh"
)

// ParseSSHConfig extracts and validates ssh.Config from an untrusted map.
func ParseSSHConfig(settings map[string]any) (sshtrans.Config, error) {
	cfg := sshtrans.Config{
		Binary:         "ssh",
		ConnectTimeout: 12 * time.Second,
		Options: map[string]string{
			"BatchMode": "yes",
		},
	}
	host, _ := settings["host"].(string)
	if host == "" {
		return cfg, fmt.Errorf("ssh host is required")
	}
	cfg.Host = host

	if user, ok := settings["user"].(string); ok && user != "" {
		cfg.User = user
	}
	switch port := settings["port"].(type) {
	case float64:
		if port > 0 {
			cfg.Port = int(port)
		}
	case int:
		if port > 0 {
			cfg.Port = port
		}
	case int64:
		if port > 0 {
			cfg.Port = int(port)
		}
	case json.Number:
		if n, err := strconv.Atoi(port.String()); err == nil && n > 0 {
			cfg.Port = n
		}
	}
	if key, ok := settings["identity_file"].(string); ok && key != "" {
		cfg.IdentityFile = key
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// NewRemoteCodexFactory returns a ChildFactory that spawns remote Codex app-server instances over SSH.
func NewRemoteCodexFactory(emit func(string, string, map[string]any, string) error) core.ChildFactory {
	return NewRemoteCodexFactoryWithActivity(emit, nil)
}

// NewRemoteCodexFactoryWithActivity also streams the host's hook events, so a
// remote Codex reports last-activity the same way the local one does. known
// reports whether the daemon already tracks a session; nil disables the stream.
func NewRemoteCodexFactoryWithActivity(emit func(string, string, map[string]any, string) error, known func(string) bool) core.ChildFactory {
	return NewRemoteCodexFactoryWithBatch(emit, nil, known)
}

// NewRemoteCodexFactoryWithBatch configures both ordered batch notification
// commits and remote hook observation while suppressing out-of-band Stop hooks
// for sessions currently owned by a live Codex app-server transport.
func NewRemoteCodexFactoryWithBatch(emit func(string, string, map[string]any, string) error, emitBatch codexrt.BatchEmitter, known func(string) bool) core.ChildFactory {
	return func(connID string, settings map[string]any) (core.Adapter, error) {
		executable, _ := settings["codex_executable"].(string)
		if executable == "" || strings.ContainsRune(executable, 0) || !strings.HasPrefix(executable, "/") {
			return nil, fmt.Errorf("remote Codex executable must be an absolute POSIX path")
		}
		sshCfg, err := ParseSSHConfig(settings)
		if err != nil {
			return nil, err
		}
		transport, err := sshtrans.New(sshCfg)
		if err != nil {
			return nil, err
		}

		starter := func(ctx context.Context, spec sshtrans.CommandSpec) (codexrt.SSHSession, error) {
			spec.Environment = map[string]string{}
			for _, entry := range process.NativeEnvironment() {
				name, value, _ := strings.Cut(entry, "=")
				switch strings.ToUpper(name) {
				case "OPENCODEX_API_AUTH_TOKEN", "MAGPIE_API_KEY", "STARSHIP_SESSION_KEY", "GROK45_API_KEY", "EMBED__API_KEY":
					if value != "" {
						spec.Environment[strings.ToUpper(name)] = value
					}
				}
			}
			spec.AugmentUserPath = true
			return transport.Start(ctx, spec)
		}

		dispName, _ := settings["display_name"].(string)
		if dispName == "" {
			dispName = connID
		}

		workspace, _ := settings["workspace"].(string)
		if workspace == "" {
			workspace = "/"
		}

		codexConfig := codexrt.Config{
			Executable:   executable,
			Workspace:    workspace,
			Allowed:      []string{"/"},
			AgentID:      fmt.Sprintf("ssh-codex-%s", connID),
			AgentName:    dispName + " · Codex",
			ConnectionID: connID,
		}

		adapter := codexrt.NewSSHAdapter(codexConfig, emit, starter)
		if emitBatch != nil {
			adapter.SetBatchEmitter(emitBatch)
		}
		if known != nil {
			tailCtx, cancel := context.WithCancel(context.Background())
			adapter.OnClose(cancel)
			go SuperviseTail(tailCtx, func(ctx context.Context, spec sshtrans.CommandSpec) (TailSession, error) {
				return transport.Start(ctx, spec)
			}, activity.Options{
				AgentID: codexConfig.AgentID,
				Emit:    activity.Emit(emit),
				Known:   known,
				OnStop:  codexrt.StopNotifierWithOwner(codexConfig.AgentID, emit, adapter.OwnsSession),
			}, nil)
		}
		return adapter, nil
	}
}

// NewRemoteGrokFactory returns a ChildFactory that spawns remote Grok instances over SSH.
func NewRemoteGrokFactory(emit func(string, string, map[string]any, string) error) core.ChildFactory {
	return func(connID string, settings map[string]any) (core.Adapter, error) {
		executable, _ := settings["grok_executable"].(string)
		if executable == "" || strings.ContainsRune(executable, 0) || !strings.HasPrefix(executable, "/") {
			return nil, fmt.Errorf("remote Grok executable must be an absolute POSIX path")
		}
		sshCfg, err := ParseSSHConfig(settings)
		if err != nil {
			return nil, err
		}
		transport, err := sshtrans.New(sshCfg)
		if err != nil {
			return nil, err
		}

		starter := func(ctx context.Context, spec sshtrans.CommandSpec) (grokrt.SSHSession, error) {
			spec.AugmentUserPath = true
			return transport.Start(ctx, spec)
		}

		workspace, _ := settings["workspace"].(string)
		if workspace == "" {
			workspace = "/"
		}

		grokConfig := grokrt.Config{
			Executable:   executable,
			Workspace:    workspace,
			Allowed:      []string{"/"},
			AgentID:      fmt.Sprintf("ssh-grok-%s", connID),
			AgentName:    "Grok · " + connID,
			ConnectionID: connID,
			Emit:         emit,
		}

		return grokrt.NewWithSSHStarter(grokConfig, starter), nil
	}
}
