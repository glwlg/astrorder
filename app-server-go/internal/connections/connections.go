package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/agentaccounts"
	"astrorder.dev/app-server/internal/agyaccounts"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/daemonclient"
	"astrorder.dev/app-server/internal/envtarget"
	"astrorder.dev/app-server/internal/store"
	sessiondv1 "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Publisher broadcasts business events.
type Publisher interface {
	Publish(ctx context.Context, eventType string, payload map[string]any) error
	PublishCommitted(events []store.Event)
}

// VersionExecutor executes version queries against agent binaries or SSH.
type VersionExecutor interface {
	GetVersion(ctx context.Context, kind, connID string, sshConn map[string]any) (version string, isUpToDate bool, err error)
}

// NativeVersionExecutor implements VersionExecutor via actual local/remote CLI execution.
type NativeVersionExecutor struct {
	SSHBinary string
	releases  map[string]string // scoped to one sequential batch
}

func (e *NativeVersionExecutor) GetVersion(ctx context.Context, kind, connID string, sshConn map[string]any) (string, bool, error) {
	out, err := e.versionOutput(ctx, strings.ToLower(kind), connID, sshConn)
	if err != nil {
		return "", false, err
	}
	return parseAgentVersionOutput(strings.ToLower(kind), out)
}

func (e *NativeVersionExecutor) versionOutput(ctx context.Context, kind, connID string, sshConn map[string]any) (string, error) {
	binName := kind
	remote := connID != "" && connID != "local"
	timeout := 4 * time.Second
	if remote {
		timeout = 5 * time.Second
	}
	switch kind {
	case "codex", "grok":
	case "hermes":
		// Python cold start plus a synchronous update check after the version banner.
		timeout = 12 * time.Second
	case "antigravity":
		binName = "agy"
	default:
		return "", fmt.Errorf("unsupported agent kind %q", kind)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var cmd *exec.Cmd
	if remote {
		if sshConn == nil {
			return "", errors.New("ssh connection data is required")
		}
		targetHost, baseArgs, err := sshProbeTarget(sshConn)
		if err != nil {
			return "", err
		}
		sshBin := e.SSHBinary
		if sshBin == "" {
			sshBin = "ssh"
		}
		script := remoteAgentSetup(binName)
		switch kind {
		case "hermes":
			script += `export PYTHONUNBUFFERED=1 PYTHONIOENCODING=utf-8; `
		case "antigravity":
			script += `printf 'AGY_PLATFORM=%s %s' "$(uname -s)" "$(uname -m)"; if [ -f /lib/libc.musl-x86_64.so.1 ] || [ -f /lib/libc.musl-aarch64.so.1 ]; then printf ' musl'; fi; printf '\n'; `
		}
		cmd = exec.CommandContext(cmdCtx, sshBin, append(baseArgs, targetHost, script+`exec "$p"`, "--version")...)
	} else {
		binary, err := localAgentExecutable(cmdCtx, binName)
		if err != nil {
			return "", err
		}
		cmd = exec.CommandContext(cmdCtx, binary, "--version")
		cmd.Env = envtarget.LocalChildEnv(os.Environ(), binary)
		if kind == "hermes" {
			cmd.Env = append(cmd.Env, "PYTHONUNBUFFERED=1", "PYTHONIOENCODING=utf-8")
		}
	}
	configureChildProcess(cmd)
	cmd.WaitDelay = time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if cmdCtx.Err() != nil {
			if kind == "hermes" && hermesBanner.Match(out) {
				return string(out), nil
			}
			return "", fmt.Errorf("%s --version 检测超时", binName)
		}
		return "", fmt.Errorf("%s --version: %w", binName, err)
	}
	return (envtarget.Result{Stdout: string(out), Stderr: stderr.String()}).Output(), nil
}

var hermesBanner = regexp.MustCompile(`(?im)^\s*Hermes(?: Agent)?\s+v?(\d+\.\d+\.\d+(?:[-+][\w.-]+)?)(?:\s|$)`)
var versionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?[a-zA-Z0-9_\-.]*`)

func parseAgentVersionOutput(kind, out string) (string, bool, error) {
	trimmed := strings.TrimSpace(out)
	lower := strings.ToLower(trimmed)
	upToDate := strings.Contains(lower, "up to date") && !strings.Contains(lower, "update available")
	if kind == "hermes" {
		// SSH diagnostics, the release date, Python and the SDK also contain numbers.
		if match := hermesBanner.FindStringSubmatch(trimmed); match != nil {
			return match[1], upToDate, nil
		}
		if _, _, ok := splitVersion(trimmed); !ok {
			return "", false, errors.New("无法识别 Hermes 版本")
		}
	}
	if kind == "antigravity" {
		if _, platform, ok := strings.Cut(trimmed, "AGY_PLATFORM="); ok {
			_, trimmed, _ = strings.Cut(platform, "\n")
		}
		if !versionPattern.MatchString(trimmed) {
			return "", false, errors.New("无法识别 Antigravity 版本")
		}
	}
	if trimmed == "" {
		return "未知", false, nil
	}
	ver := versionPattern.FindString(trimmed)
	if ver == "" {
		ver, _, _ = strings.Cut(trimmed, "\n")
	}
	return strings.TrimSpace(ver), upToDate, nil
}

// Options configures the connections product service.
type Options struct {
	Store           *store.Store
	Client          *daemonclient.Client
	Authorizer      *auth.Authenticator
	Publisher       Publisher
	VersionExecutor VersionExecutor
	UpgradeExecutor UpgradeExecutor
	OSProber        OSProber
	SSHBinary       string
	// RemoteExecutable resolves remote codex/grok CLI paths before attach.
	RemoteExecutable RemoteExecutableResolver
	// EnvResolver opens local/SSH target environments for platform account vaults.
	EnvResolver AccountEnvOpener
	// PlatformQuota overrides isolated Codex/Grok quota probing in tests.
	PlatformQuota PlatformQuotaQuerier
	// Hooks installs native Codex hooks; nil keeps the observer endpoint inert.
	Hooks HookInstaller
	// DegradedReason optionally reports why the Session Daemon client is currently unavailable.
	DegradedReason func() string
}

// Handler manages /api/v1/connections, /api/v1/environments, and /api/v1/agents endpoints.
type Handler struct {
	store             *store.Store
	client            *daemonclient.Client
	degradedReason    func() string
	authorizer        *auth.Authenticator
	publisher         Publisher
	versioner         VersionExecutor
	upgrader          UpgradeExecutor
	osProber          OSProber
	sshBinary         string
	executables       RemoteExecutableResolver
	envResolver       AccountEnvOpener
	platformQuota     PlatformQuotaQuerier
	hooks             HookInstaller
	discovery         *discoveryCache
	restoreMu         sync.Mutex
	agyVault          *agyaccounts.Vault
	agyReadCache      agyReadCache
	codexVault        *agentaccounts.Vault
	grokVault         *agentaccounts.Vault
	platformReadCache platformReadCache
	idleReconnect     idleReconnectManager
	autoOnce          sync.Once
	recovery          sessionRecovery
	upgradeMu         sync.Mutex
	upgradeJobs       map[string]*upgradeJob
	upgradeContext    context.Context
	upgradeCancel     context.CancelFunc
	upgradeWG         sync.WaitGroup
}

// NewHandler creates a new connections HTTP handler.
func NewHandler(opts Options) (*Handler, error) {
	if opts.Store == nil {
		return nil, errors.New("store is required")
	}
	versioner := opts.VersionExecutor
	if versioner == nil {
		versioner = &NativeVersionExecutor{SSHBinary: opts.SSHBinary}
	}
	upgrader := opts.UpgradeExecutor
	if upgrader == nil {
		upgrader = &NativeUpgradeExecutor{SSHBinary: opts.SSHBinary}
	}
	osProber := opts.OSProber
	if osProber == nil {
		osProber = &NativeOSProber{SSHBinary: opts.SSHBinary}
	}
	executables := opts.RemoteExecutable
	if executables == nil {
		executables = &NativeRemoteExecutableResolver{SSHBinary: opts.SSHBinary}
	}
	envResolver := opts.EnvResolver
	if envResolver == nil {
		envResolver = &envtarget.Resolver{Store: opts.Store}
	}
	upgradeContext, upgradeCancel := context.WithCancel(context.Background())
	return &Handler{
		upgradeJobs:    make(map[string]*upgradeJob),
		upgradeContext: upgradeContext,
		upgradeCancel:  upgradeCancel,
		store:          opts.Store,
		agyVault:       agyaccounts.New(opts.Store.Path() + ".agy-accounts"),
		agyReadCache:   newAgyReadCache(opts.Store.Path()),
		codexVault:     agentaccounts.NewVault(opts.Store.Path()+".codex-accounts", "Codex", agentaccounts.CodexIdentity),
		grokVault:      agentaccounts.NewVault(opts.Store.Path()+".grok-accounts", "Grok", agentaccounts.GrokIdentity),
		client:         opts.Client,
		degradedReason: opts.DegradedReason,
		authorizer:     opts.Authorizer,
		publisher:      opts.Publisher,
		versioner:      versioner,
		upgrader:       upgrader,
		osProber:       osProber,
		sshBinary:      opts.SSHBinary,
		executables:    executables,
		envResolver:    envResolver,
		platformQuota:  opts.PlatformQuota,
		hooks:          opts.Hooks,
		discovery:      newDiscoveryCache(),
	}, nil
}

func (h *Handler) daemonUnavailableMessage() string {
	const base = "Session daemon client is unavailable"
	if h == nil || h.degradedReason == nil {
		return base
	}
	reason := strings.TrimSpace(h.degradedReason())
	if reason == "" {
		return base
	}
	return base + ": " + reason
}

// Matches checks if the method and path match the connections/environments/agents routes.
func Matches(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	if matchesAgyAccounts(clean) || matchesPlatformAccounts(clean) {
		return true
	}
	if clean == "/api/v1/agents" {
		return method == http.MethodGet
	}
	if strings.HasPrefix(clean, "/api/v1/agents/") {
		return true
	}
	if clean == "/api/v1/connections" || clean == "/api/v1/environments" {
		return method == http.MethodGet
	}
	if strings.HasPrefix(clean, "/api/v1/connections/") || strings.HasPrefix(clean, "/api/v1/environments/") {
		return true
	}
	return false
}

func parseSSHConfig(conn map[string]any) *sessiondv1.SshConnectConfig {
	if conn == nil {
		return nil
	}
	settings, _ := conn["settings"].(map[string]any)
	if settings == nil {
		settings = conn
	}
	host, _ := settings["host"].(string)
	if host == "" {
		host, _ = conn["host"].(string)
	}
	port, _ := sshPort(settings["port"])

	var userPtr, aliasPtr, idFilePtr, wsPtr *string
	if u, ok := settings["user"].(string); ok && u != "" {
		userPtr = &u
	}
	if a, ok := settings["ssh_config_alias"].(string); ok && a != "" {
		aliasPtr = &a
	}
	if i, ok := settings["identity_file"].(string); ok && i != "" {
		idFilePtr = &i
	}
	if w, ok := settings["workspace"].(string); ok && w != "" {
		wsPtr = &w
	}

	return &sessiondv1.SshConnectConfig{
		Host:                  host,
		Port:                  port,
		User:                  userPtr,
		SshConfigAlias:        aliasPtr,
		IdentityFile:          idFilePtr,
		Workspace:             wsPtr,
		ProfileName:           sshConfigText(settings, conn, "profile_name"),
		DisplayName:           sshConfigText(settings, conn, "display_name"),
		HermesPath:            sshConfigText(settings, conn, "hermes_path"),
		HermesExecutable:      sshConfigText(settings, conn, "hermes_executable"),
		CodexExecutable:       sshConfigText(settings, conn, "codex_executable"),
		GrokExecutable:        sshConfigText(settings, conn, "grok_executable"),
		AntigravityExecutable: sshConfigText(settings, conn, "antigravity_executable"),
	}
}

func sshConfigText(settings, conn map[string]any, key string) *string {
	value, _ := settings[key].(string)
	if value == "" {
		value, _ = conn[key].(string)
	}
	if value == "" {
		return nil
	}
	return &value
}

func runtimeTarget(agentType string, connID *string, sshConn map[string]any) *sessiondv1.RuntimeTarget {
	kind := sessiondv1.RuntimeKind_RUNTIME_KIND_UNSPECIFIED
	isRemote := connID != nil && *connID != "" && *connID != "local"
	switch strings.ToLower(agentType) {
	case "codex":
		if isRemote {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX_SSH
		} else {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX
		}
	case "hermes":
		if isRemote {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_SSH_HERMES
		} else {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_HERMES
		}
	case "antigravity":
		if isRemote {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY_SSH
		} else {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_ANTIGRAVITY
		}
	case "grok":
		if isRemote {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_GROK_SSH
		} else {
			kind = sessiondv1.RuntimeKind_RUNTIME_KIND_GROK
		}
	}
	var sshCfg *sessiondv1.SshConnectConfig
	var targetConnID *string
	if isRemote {
		targetConnID = connID
		if sshConn != nil {
			sshCfg = parseSSHConfig(sshConn)
		}
	}
	return &sessiondv1.RuntimeTarget{
		Runtime:      kind,
		ConnectionId: targetConnID,
		Ssh:          sshCfg,
	}
}

func canonicalMeta(operationID string) *sessiondv1.CommandMeta {
	return &sessiondv1.CommandMeta{
		OperationId:      operationID,
		Canonicalization: sessiondv1.CanonicalizationVersion_CANONICALIZATION_VERSION_ASTRORDER_OPERATION_V1,
	}
}

func formatDaemonRuntimeError(kind, connID string, err error) string {
	if err == nil {
		return ""
	}
	if (connID == "" || connID == "local") && strings.Contains(strings.ToLower(err.Error()), "runtime does not support spawn") {
		return fmt.Sprintf("本机尚未安装或未注册 %s 运行时，请先前往「设置 → 功能与插件 → 本地运行时与工具链」一键安装，或点击「探测 Agent」重新扫描。", kind)
	}
	if kind == "antigravity" && connID != "" && connID != "local" {
		if code := status.Code(err); code == codes.InvalidArgument || code == codes.Unimplemented {
			return "当前小内核尚不支持远程 Antigravity，请先通过系统托盘更新小内核: " + err.Error()
		}
	}
	return err.Error()
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.authorizer != nil {
		if failure := h.authorizer.AuthorizeBrowser(r); failure != nil {
			writeError(w, failure.Status, "unauthorized", failure.Detail)
			return
		}
	}

	path := strings.TrimRight(r.URL.Path, "/")
	// Serialize user connection changes with automatic reconciliation so a
	// confirmed disconnect cannot be overtaken by an already queued attach.
	if r.Method != http.MethodGet && !matchesIdleReconnect(path) && (path == agyAccountsPath || matchesPlatformAccounts(path) || strings.HasPrefix(path, "/api/v1/connections/") ||
		strings.HasPrefix(path, "/api/v1/environments/") && strings.Contains(path, "/agents/")) {
		h.restoreMu.Lock()
		defer h.restoreMu.Unlock()
	}
	switch {
	case matchesIdleReconnect(path):
		h.handleIdleReconnect(w, r, path)
	case matchesAgyAccounts(path):
		h.handleAgyAccounts(w, r, path)
	case matchesPlatformAccounts(path):
		h.handlePlatformAccounts(w, r, path)
	// Agents
	case r.Method == http.MethodGet && path == "/api/v1/agents":
		h.handleListAgents(w, r)
	case r.Method == http.MethodGet && path == "/api/v1/agents/upgrade/targets":
		h.handleAgentUpgradeTargets(w, r)
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && path == "/api/v1/agents/upgrade/jobs":
		h.handleUpgradeJobs(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/agents/upgrade/jobs/") && strings.HasSuffix(path, "/cancel"):
		h.handleCancelUpgradeJob(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/observations"):
		h.handleAgentObservations(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/observer"):
		h.handleAgentObserver(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/agents/") && strings.HasSuffix(path, "/upgrade"):
		h.handleAgentUpgrade(w, r)

	// Environments
	case r.Method == http.MethodGet && path == "/api/v1/environments":
		h.handleListEnvironments(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/environments/") && strings.HasSuffix(path, "/discover"):
		h.handleDiscoverEnvironment(w, r)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/environments/") && strings.Contains(path, "/agents/"):
		h.handleEnvironmentAgentAction(w, r)

	// Connections
	case r.Method == http.MethodGet && path == "/api/v1/connections":
		h.handleConnectionsSnapshot(w, r)
	case r.Method == http.MethodGet && path == "/api/v1/connections/codex":
		h.handleCodexConnection(w, r)
	case r.Method == http.MethodPost && path == "/api/v1/connections/codex/connect":
		h.handleConnectCodex(w, r)
	case r.Method == http.MethodPost && path == "/api/v1/connections/codex/disconnect":
		h.handleDisconnectCodex(w, r)
	case r.Method == http.MethodPost && path == "/api/v1/connections/local/connect":
		h.handleConnectLocal(w, r)
	case r.Method == http.MethodPost && path == "/api/v1/connections/local/disconnect":
		h.handleDisconnectLocal(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/api/v1/connections/") && strings.HasSuffix(path, "/history"):
		h.handleConnectionHistory(w, r)

	// SSH connections
	case r.Method == http.MethodPut && path == "/api/v1/connections/ssh":
		h.handleSaveSSHConnection(w, r, "")
	case r.Method == http.MethodPost && path == "/api/v1/connections/ssh/test":
		h.handleTestSSHConnection(w, r, "")
	case r.Method == http.MethodPost && path == "/api/v1/connections/ssh/connect":
		h.handleConnectSSHConnection(w, r, "")
	case r.Method == http.MethodPost && path == "/api/v1/connections/ssh/disconnect":
		h.handleDisconnectSSHConnection(w, r, "")

	case r.Method == http.MethodPut && strings.HasPrefix(path, "/api/v1/connections/ssh/"):
		connID := strings.TrimPrefix(path, "/api/v1/connections/ssh/")
		h.handleSaveSSHConnection(w, r, connID)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/connections/ssh/") && strings.HasSuffix(path, "/test"):
		connID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/connections/ssh/"), "/test")
		h.handleTestSSHConnection(w, r, connID)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/connections/ssh/") && strings.HasSuffix(path, "/connect"):
		connID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/connections/ssh/"), "/connect")
		h.handleConnectSSHConnection(w, r, connID)
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/api/v1/connections/ssh/") && strings.HasSuffix(path, "/disconnect"):
		connID := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/connections/ssh/"), "/disconnect")
		h.handleDisconnectSSHConnection(w, r, connID)
	case r.Method == http.MethodDelete && strings.HasPrefix(path, "/api/v1/connections/ssh/"):
		connID := strings.TrimPrefix(path, "/api/v1/connections/ssh/")
		h.handleDeleteSSHConnection(w, r, connID)

	default:
		writeError(w, http.StatusNotFound, "not_found", "Route not found")
	}
}

// handleListAgents lists agents from the persistent store.
func (h *Handler) handleListAgents(w http.ResponseWriter, r *http.Request) {
	agents, err := h.store.ListCurrentAgents(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": agents})
}

// handleAgentUpgradeTargets returns actual inspected upgrade targets with versions.
func (h *Handler) handleAgentUpgradeTargets(w http.ResponseWriter, r *http.Request) {
	agents, err := h.store.ListCurrentAgents(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	inspector, _ := h.versioner.(UpgradeVersionInspector)
	if native, ok := inspector.(*NativeVersionExecutor); ok {
		inspector = &NativeVersionExecutor{SSHBinary: native.SSHBinary, releases: make(map[string]string)}
	}
	items := make([]map[string]any, 0, len(agents))
	for _, a := range agents {
		kind := strings.ToLower(fmt.Sprint(a["kind"]))
		if kind != "codex" && kind != "hermes" && kind != "grok" && kind != "antigravity" {
			continue
		}
		connID, _ := a["connection_id"].(string)
		if connID == "" {
			connID = "local"
		}

		var sshConn map[string]any
		if connID != "local" {
			sshConn, err = h.store.GetSSHConnection(r.Context(), connID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "store_error", err.Error())
				return
			}
			// Historical registrations retain their sessions, but a removed
			// machine has no installation that can be inspected or upgraded.
			if sshConn == nil {
				continue
			}
		}

		check := VersionCheck{}
		if inspector != nil {
			check = inspector.CheckUpgrade(r.Context(), kind, connID, sshConn)
		} else {
			current, upToDate, err := h.versioner.GetVersion(r.Context(), kind, connID, sshConn)
			check.Current = current
			if err != nil {
				check.Error = err.Error()
			} else if upToDate {
				check.Latest = current
			} else {
				check.Error = "原生版本输出未确认更新状态"
			}
		}
		if check.Current == "" {
			check.Current = "未知"
		}
		if check.Latest == "" {
			check.Latest = "未知"
		}

		items = append(items, map[string]any{
			"id":              a["id"],
			"name":            a["name"],
			"kind":            kind,
			"status":          a["status"],
			"connection_id":   connID,
			"current_version": check.Current,
			"latest_version":  check.Latest,
			"has_update":      check.Error == "" && check.HasUpdate,
			"version_error":   check.Error,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) handleAgentObservations(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid agent ID")
		return
	}
	agentID := parts[3]
	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if agent == nil {
		writeError(w, http.StatusNotFound, "agent_not_found", "Agent not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status": agent["status"],
		"items":  []any{},
	})
}

func (h *Handler) handleAgentObserver(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid agent ID")
		return
	}
	agentID := parts[3]
	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if agent == nil {
		writeError(w, http.StatusNotFound, "agent_not_found", "Agent not found")
		return
	}
	if h.hooks == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "agent_id": agentID})
		return
	}
	result, err := h.hooks.Install(r.Context(), agent)
	if err != nil {
		writeError(w, http.StatusBadGateway, "hook_install_failed", err.Error())
		return
	}
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]any{
		"ok": result.OK, "agent_id": agentID, "error": result.Error, "rewrite": result.Rewrite,
		"trust": result.Trust, "trust_error": result.TrustError,
		"installed": result.OK, "trusted": result.Trust != nil && result.TrustError == "",
		"needs_review": result.OK && result.TrustError != "",
	})
}

func (h *Handler) handleAgentUpgrade(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid agent ID")
		return
	}
	agentID := parts[3]
	agent, err := h.store.GetAgent(r.Context(), agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if agent == nil {
		writeError(w, http.StatusNotFound, "agent_not_found", "Agent not found")
		return
	}
	kind := strings.ToLower(fmt.Sprint(agent["kind"]))
	connID, _ := agent["connection_id"].(string)
	var sshConn map[string]any
	if connID != "" && connID != "local" {
		sshConn, err = h.store.GetSSHConnection(r.Context(), connID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", err.Error())
			return
		}
		if sshConn == nil {
			writeError(w, http.StatusConflict, "connection_removed", "Agent 所属环境已移除，无法升级")
			return
		}
	}
	h.streamAgentUpgrade(w, r, kind, connID, sshConn)
}

// handleListEnvironments returns the environments page snapshot contract.
func (h *Handler) handleListEnvironments(w http.ResponseWriter, r *http.Request) {
	items, err := h.environmentSnapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// handleDiscoverEnvironment executes real availability probes and returns the
// same environment item structure as the listing.
func (h *Handler) handleDiscoverEnvironment(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid connection ID")
		return
	}
	connID := parts[3]
	if connID == "local" {
		result := h.probeLocal(r.Context())
		h.discovery.set(discoveryKey("local", nil), result)
		if h.client != nil && h.client.SupportsReloadConfig() {
			var extraDirs []string
			seenDirs := map[string]bool{}
			for _, exe := range result.Executables {
				if dir := filepath.Dir(exe); dir != "" && dir != "." && !seenDirs[dir] {
					seenDirs[dir] = true
					extraDirs = append(extraDirs, dir)
				}
			}
			reloadCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			probe := true
			_, _ = h.client.ReloadConfigWithOptions(reloadCtx, daemonclient.ReloadConfigOptions{
				ProbePath:     &probe,
				ExtraPathDirs: extraDirs,
			})
			cancel()
		}
		items, err := h.environmentSnapshot(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, items[0])
		return
	}

	conn, err := h.store.GetSSHConnection(r.Context(), connID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if conn == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}

	result, answered := h.probeRemote(r.Context(), connID, conn)
	if !answered {
		// A fully unreachable probe run must not leave a stale successful
		// discovery behind: clear the cached result for this exact target so
		// the listing cannot keep claiming old availability.
		h.discovery.forget(discoveryKey(connID, conn))
		writeError(w, http.StatusBadGateway, "discovery_unreachable", "SSH 探测未确认：未获得任何远端应答，未保留发现结果。")
		return
	}
	h.discovery.set(discoveryKey(connID, conn), result)
	item, err := h.remoteEnvironmentItem(r.Context(), connID, conn, result, true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) handleEnvironmentAgentAction(w http.ResponseWriter, r *http.Request) {
	// /api/v1/environments/{connection_id}/agents/{kind}/{action}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 7 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid route arguments")
		return
	}
	connID := parts[3]
	kind := parts[5]
	action := parts[6]
	var options struct {
		ConfirmActive bool `json:"confirm_active"`
	}
	if action == "restart" && r.Body != nil {
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		body.DisallowUnknownFields()
		if err := body.Decode(&options); err != io.EOF {
			if err != nil || body.Decode(new(any)) != io.EOF {
				writeError(w, http.StatusUnprocessableEntity, "invalid_restart_options", "重启确认参数无效。")
				return
			}
		}
	}
	if err := h.changeEnvironmentAgent(r.Context(), connID, kind, action, options.ConfirmActive); err != nil {
		writeError(w, err.status, err.code, err.detail)
		return
	}
	items, err := h.environmentSnapshot(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type environmentActionError struct {
	status int
	code   string
	detail string
}

func (e *environmentActionError) Error() string { return e.detail }

// RestartEnvironmentAgent applies the same runtime control as a manual restart
// from the environments page, without fetching an unrelated environment list.
func (h *Handler) RestartEnvironmentAgent(ctx context.Context, connID, kind string) error {
	h.restoreMu.Lock()
	defer h.restoreMu.Unlock()
	if err := h.changeEnvironmentAgent(ctx, connID, kind, "restart", false); err != nil {
		return err
	}
	return nil
}

// ConnectEnvironmentAgent attaches the runtime control channel for an
// environment agent using the exact same authoritative path as the environments
// page connect button (used by onboarding and auto-setup flows).
func (h *Handler) ConnectEnvironmentAgent(ctx context.Context, connID, kind string) error {
	h.restoreMu.Lock()
	defer h.restoreMu.Unlock()
	if err := h.changeEnvironmentAgent(ctx, connID, kind, "connect", false); err != nil {
		return err
	}
	return nil
}

func (h *Handler) changeEnvironmentAgent(ctx context.Context, connID, kind, action string, confirmActive bool) *environmentActionError {
	if kind != "hermes" && kind != "codex" && kind != "grok" && kind != "antigravity" {
		return &environmentActionError{http.StatusUnprocessableEntity, "invalid_kind", "Unsupported agent kind"}
	}

	if action != "connect" && action != "disconnect" && action != "restart" {
		return &environmentActionError{http.StatusUnprocessableEntity, "invalid_action", "不支持的连接操作。"}
	}
	if confirmActive && (action != "restart" || kind != "antigravity") {
		return &environmentActionError{http.StatusUnprocessableEntity, "force_restart_unsupported", "当前仅 Antigravity 支持强制重启。"}
	}

	var connPtr *string
	var sshConn map[string]any
	if connID != "local" {
		connPtr = &connID
		var err error
		sshConn, err = h.store.GetSSHConnection(ctx, connID)
		if err != nil {
			return &environmentActionError{http.StatusInternalServerError, "store_error", err.Error()}
		}
		if sshConn == nil {
			return &environmentActionError{http.StatusNotFound, "connection_not_found", "Connection not found"}
		}
		settings, _ := sshConn["settings"].(map[string]any)
		if _, err := validateSSHSettings(settings); err != nil {
			return &environmentActionError{http.StatusUnprocessableEntity, "invalid_settings", err.Error()}
		}
	}

	if h.client == nil {
		return &environmentActionError{http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage()}
	}

	// Remote codex/grok/antigravity attach needs the actual CLI path: resolve it
	// with one read-only probe before the target is built, and only for operations
	// that attach. A failed resolution never disconnects or persists anything.
	if connID != "local" && (kind == "codex" || kind == "grok" || kind == "antigravity") && (action == "connect" || action == "restart") {
		resolver := h.executables
		if resolver == nil {
			resolver = &NativeRemoteExecutableResolver{SSHBinary: h.sshBinary}
		}
		executable, err := resolver.Resolve(ctx, kind, sshConn)
		if err != nil {
			return &environmentActionError{http.StatusBadGateway, "executable_unresolved", err.Error()}
		}
		sshConn = withResolvedExecutable(sshConn, kind, executable)
	}

	target := runtimeTarget(kind, connPtr, sshConn)

	switch action {
	case "disconnect":
		opID := fmt.Sprintf("disconnect-%s-%s-%d", kind, connID, time.Now().UnixNano())
		resp, err := h.client.Runtime.DisconnectRuntime(ctx, &sessiondv1.DisconnectRuntimeRequest{
			Meta:   canonicalMeta(opID),
			Target: target,
		})
		if err := h.disconnectReceipt(resp, err); err != nil {
			return &environmentActionError{http.StatusConflict, "disconnect_refused", formatDaemonRuntimeError(kind, connID, err)}
		}

	case "connect":
		expected := &sessiondv1.SessionRef{
			SessionId:    fmt.Sprintf("probe-%s-%s", kind, connID),
			ConnectionId: connPtr,
		}
		receipt, err := h.client.Session.AttachSession(ctx, &sessiondv1.AttachSessionRequest{
			Session:        expected,
			Target:         target,
			RuntimeControl: true,
		})
		if err != nil && connID == "local" && h.client.SupportsReloadConfig() && strings.Contains(strings.ToLower(err.Error()), "runtime does not support spawn") {
			result := h.probeLocal(ctx)
			h.discovery.set(discoveryKey("local", nil), result)
			var extraDirs []string
			seenDirs := map[string]bool{}
			for _, exe := range result.Executables {
				if dir := filepath.Dir(exe); dir != "" && dir != "." && !seenDirs[dir] {
					seenDirs[dir] = true
					extraDirs = append(extraDirs, dir)
				}
			}
			reloadCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			probe := true
			_, reloadErr := h.client.ReloadConfigWithOptions(reloadCtx, daemonclient.ReloadConfigOptions{
				ProbePath:     &probe,
				ExtraPathDirs: extraDirs,
			})
			cancel()
			if reloadErr == nil {
				receipt, err = h.client.Session.AttachSession(ctx, &sessiondv1.AttachSessionRequest{
					Session:        expected,
					Target:         target,
					RuntimeControl: true,
				})
			}
		}
		if err != nil {
			return &environmentActionError{http.StatusBadGateway, "attach_failed", formatDaemonRuntimeError(kind, connID, err)}
		}
		if err := h.attachReceipt(receipt, expected); err != nil {
			return &environmentActionError{http.StatusBadGateway, "attach_unconfirmed", err.Error()}
		}

	case "restart":
		// Restart performs clean authoritative disconnect followed by attach
		opID := fmt.Sprintf("restart-disconnect-%s-%s-%d", kind, connID, time.Now().UnixNano())
		resp, err := h.client.Runtime.DisconnectRuntime(ctx, &sessiondv1.DisconnectRuntimeRequest{
			Meta:          canonicalMeta(opID),
			Target:        target,
			ConfirmActive: confirmActive,
		})
		if err := h.disconnectReceipt(resp, err); err != nil {
			return &environmentActionError{http.StatusConflict, "disconnect_refused", formatDaemonRuntimeError(kind, connID, err)}
		}
		// The old runtime is authoritatively released; until the re-attach is
		// confirmed the environment may not keep claiming the previous
		// connected state.
		if connID != "local" && kind == "hermes" {
			if _, err := h.store.UpdateSSHConnectionState(ctx, connID, "connecting", "重启进行中：旧运行时已断开，等待重新接入确认。", nil); err != nil {
				return &environmentActionError{http.StatusInternalServerError, "store_error", err.Error()}
			}
		}
		expected := &sessiondv1.SessionRef{
			SessionId:    fmt.Sprintf("probe-%s-%s", kind, connID),
			ConnectionId: connPtr,
		}
		receipt, err := h.client.Session.AttachSession(ctx, &sessiondv1.AttachSessionRequest{
			Session:        expected,
			Target:         target,
			RuntimeControl: true,
		})
		if err != nil {
			return &environmentActionError{http.StatusBadGateway, "restart_attach_failed", formatDaemonRuntimeError(kind, connID, err)}
		}
		if err := h.attachReceipt(receipt, expected); err != nil {
			return &environmentActionError{http.StatusBadGateway, "attach_unconfirmed", err.Error()}
		}
	}

	// The SSH row is the app-owned persisted state for the remote Hermes
	// environment; update it only after the daemon confirmed the operation.
	if connID != "local" && kind == "hermes" {
		state, detail, event := "connected", "Connected successfully", "ssh_connection.connected"
		if action == "disconnect" {
			state, detail, event = "disconnected", "Disconnected explicitly", "ssh_connection.disconnected"
		}
		updated, err := h.store.UpdateSSHConnectionState(ctx, connID, state, detail, nil)
		if err != nil {
			return &environmentActionError{http.StatusInternalServerError, "store_error", err.Error()}
		}
		if updated == nil {
			return &environmentActionError{http.StatusNotFound, "connection_not_found", "Connection not found"}
		}
		if h.publisher != nil {
			_ = h.publisher.Publish(ctx, event, updated)
		}
	}

	// Only an authoritative success reaches this point; refused or unconfirmed
	// operations already returned above without touching the persisted choice.
	if err := h.recordAgentConnectionChoice(ctx, connID+":"+kind, action != "disconnect"); err != nil {
		return &environmentActionError{http.StatusInternalServerError, "store_error", err.Error()}
	}
	if action == "disconnect" {
		h.forgetSessionRecovery(connID, kind)
	} else {
		if kind == "codex" {
			h.ensureCodexAgentProjected(ctx, connID, sshConn)
		}
		h.scheduleSessionRecovery(connID, kind, true)
	}

	return nil
}

// ensureCodexAgentProjected guarantees that a live daemon-owned Codex control
// attachment is reflected in the SQLite agents projection. Newer daemons emit
// connector.hello on runtime_control spawn; we first give the projection loop a
// short window to consume it, and only fall back to upserting when GetStatus
// explicitly confirms live Codex ownership (handling older running daemons that
// have not yet been restarted).
func (h *Handler) ensureCodexAgentProjected(ctx context.Context, connID string, sshConn map[string]any) {
	if h.store == nil || h.client == nil {
		return
	}
	hasProjected := func() bool {
		agents, err := h.store.ListAgents(ctx)
		if err != nil {
			return false
		}
		for _, a := range agents {
			if a["kind"] != "codex" {
				continue
			}
			cid, _ := a["connection_id"].(string)
			if connID == "" || connID == "local" {
				if cid == "" || cid == "local" {
					return true
				}
			} else if cid == connID {
				return true
			}
		}
		return false
	}
	if hasProjected() {
		return
	}
	for i := 0; i < 6; i++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
		if hasProjected() {
			return
		}
	}
	status, err := h.client.Daemon.GetStatus(ctx, &sessiondv1.GetStatusRequest{})
	if err != nil || status == nil || status.GetDaemonId() != h.client.DaemonID() {
		return
	}
	isLocal := connID == "" || connID == "local"
	confirmedOwned := false
	if isLocal {
		for _, rt := range status.Runtimes {
			if rt.GetRuntime() == sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX && rt.GetRegistered() && rt.GetOwnedSessions() > 0 {
				confirmedOwned = true
				break
			}
		}
	} else {
		controlID := "probe-codex-" + connID
		for _, sess := range status.Sessions {
			if sess.GetSession().GetSessionId() == controlID &&
				sess.GetSession().GetConnectionId() == connID &&
				sess.GetRuntime() == sessiondv1.RuntimeKind_RUNTIME_KIND_CODEX_SSH &&
				sess.RuntimeOwned != nil && sess.GetRuntimeOwned() {
				confirmedOwned = true
				break
			}
		}
	}
	if !confirmedOwned {
		return
	}
	agentID := "local-codex"
	agentName := "Codex"
	var storedConn any
	if !isLocal {
		agentID = "ssh-codex-" + connID
		dispName := connID
		if sshConn != nil {
			if n, _ := sshConn["display_name"].(string); strings.TrimSpace(n) != "" {
				dispName = strings.TrimSpace(n)
			}
		}
		agentName = dispName + " · Codex"
		storedConn = connID
	}
	row, err := h.store.UpsertAgent(ctx, map[string]any{
		"id":            agentID,
		"kind":          "codex",
		"name":          agentName,
		"status":        "ready",
		"control_state": "owned",
		"source_id":     agentID,
		"runtime_id":    agentID,
		"connection_id": storedConn,
		"capabilities":  []string{"chat", "events", "history", "launch", "stop", "delete", "queue", "approvals", "task_events", "attachments"},
	})
	if err == nil && row != nil && h.publisher != nil {
		_ = h.publisher.Publish(ctx, "agent.upsert", row)
	}
}

func (h *Handler) recordAgentConnectionChoice(ctx context.Context, key string, enabled bool) error {
	events, err := h.store.RecordAgentConnectionChoice(ctx, key, enabled)
	if err != nil {
		return err
	}
	if h.publisher != nil {
		h.publisher.PublishCommitted(events)
	}
	return nil
}

// handleConnectionsSnapshot returns connections state snapshot.
func (h *Handler) handleConnectionsSnapshot(w http.ResponseWriter, r *http.Request) {
	connections, err := h.store.ListSSHConnections(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	local, err := h.localConnection(r.Context(), "hermes")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	ssh := map[string]any{"items": connections, "state": "unconfigured", "settings": nil, "detail": "尚未配置远程 SSH 连接。"}
	if len(connections) > 0 {
		for _, key := range []string{"state", "settings", "detail"} {
			ssh[key] = connections[0][key]
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"local": local,
		"ssh":   ssh,
	})
}

func (h *Handler) handleCodexConnection(w http.ResponseWriter, r *http.Request) {
	snapshot, err := h.localConnection(r.Context(), "codex")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (h *Handler) handleConnectCodex(w http.ResponseWriter, r *http.Request) {
	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}
	expected := &sessiondv1.SessionRef{SessionId: "probe-codex-local"}
	receipt, err := h.client.Session.AttachSession(r.Context(), &sessiondv1.AttachSessionRequest{
		Session:        expected,
		Target:         runtimeTarget("codex", nil, nil),
		RuntimeControl: true,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "attach_failed", err.Error())
		return
	}
	if err := h.attachReceipt(receipt, expected); err != nil {
		writeError(w, http.StatusBadGateway, "attach_unconfirmed", err.Error())
		return
	}
	if err := h.recordAgentConnectionChoice(r.Context(), "local:codex", true); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.ensureCodexAgentProjected(r.Context(), "local", nil)
	h.scheduleSessionRecovery("local", "codex", true)
	h.handleCodexConnection(w, r)
}

func (h *Handler) handleDisconnectCodex(w http.ResponseWriter, r *http.Request) {
	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}
	opID := fmt.Sprintf("disconnect-codex-%d", time.Now().UnixNano())
	resp, err := h.client.Runtime.DisconnectRuntime(r.Context(), &sessiondv1.DisconnectRuntimeRequest{
		Meta:   canonicalMeta(opID),
		Target: runtimeTarget("codex", nil, nil),
	})
	if err := h.disconnectReceipt(resp, err); err != nil {
		writeError(w, http.StatusConflict, "disconnect_refused", err.Error())
		return
	}
	if err := h.recordAgentConnectionChoice(r.Context(), "local:codex", false); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.forgetSessionRecovery("local", "codex")
	h.handleCodexConnection(w, r)
}

func (h *Handler) handleConnectLocal(w http.ResponseWriter, r *http.Request) {
	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}
	expected := &sessiondv1.SessionRef{SessionId: "probe-hermes-local"}
	receipt, err := h.client.Session.AttachSession(r.Context(), &sessiondv1.AttachSessionRequest{
		Session:        expected,
		Target:         runtimeTarget("hermes", nil, nil),
		RuntimeControl: true,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "attach_failed", err.Error())
		return
	}
	if err := h.attachReceipt(receipt, expected); err != nil {
		writeError(w, http.StatusBadGateway, "attach_unconfirmed", err.Error())
		return
	}
	if err := h.recordAgentConnectionChoice(r.Context(), "local:hermes", true); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.scheduleSessionRecovery("local", "hermes", true)
	h.handleConnectionsSnapshot(w, r)
}

func (h *Handler) handleDisconnectLocal(w http.ResponseWriter, r *http.Request) {
	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}
	opID := fmt.Sprintf("disconnect-local-%d", time.Now().UnixNano())
	resp, err := h.client.Runtime.DisconnectRuntime(r.Context(), &sessiondv1.DisconnectRuntimeRequest{
		Meta:   canonicalMeta(opID),
		Target: runtimeTarget("hermes", nil, nil),
	})
	if err := h.disconnectReceipt(resp, err); err != nil {
		writeError(w, http.StatusConflict, "disconnect_refused", err.Error())
		return
	}
	if err := h.recordAgentConnectionChoice(r.Context(), "local:hermes", false); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.forgetSessionRecovery("local", "hermes")
	h.handleConnectionsSnapshot(w, r)
}

func (h *Handler) handleConnectionHistory(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 4 {
		writeError(w, http.StatusBadRequest, "invalid_path", "Invalid connection ID")
		return
	}
	connID := parts[3]
	conn, err := h.store.GetSSHConnection(r.Context(), connID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if conn == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection was not found")
		return
	}
	limit := 50
	if l := r.URL.Query().Get("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed >= 1 && parsed <= 200 {
			limit = parsed
		}
	}
	before := r.URL.Query().Get("before")
	items, nextCursor, err := h.store.ListConnectionHistory(r.Context(), connID, before, limit)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_cursor", "Invalid history cursor")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"next_cursor": nextCursor,
	})
}

// SSH CRUD & Operations

func (h *Handler) handleSaveSSHConnection(w http.ResponseWriter, r *http.Request, connID string) {
	var payload map[string]any
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.UseNumber()
	if err := decoder.Decode(&payload); err != nil || payload == nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "Invalid JSON request")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid_json", "Expected one JSON object")
		return
	}
	settings, err := validateSSHSettings(payload)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_settings", err.Error())
		return
	}
	if connID == "" {
		if raw := payload["connection_id"]; raw != nil {
			var ok bool
			connID, ok = raw.(string)
			if !ok {
				writeError(w, http.StatusUnprocessableEntity, "invalid_settings", "connection_id must be text")
				return
			}
		}
	}
	if connID != "" {
		existing, err := h.store.GetSSHConnection(r.Context(), connID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", err.Error())
			return
		}
		if existing == nil {
			writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
			return
		}
		if existing["state"] == "connected" || existing["state"] == "connecting" {
			writeError(w, http.StatusConflict, "connection_in_use", "Disconnect the SSH connection before editing its settings")
			return
		}
		settings["id"] = connID
	} else if id, ok := payload["id"].(string); ok && id != "" {
		existing, err := h.store.GetSSHConnection(r.Context(), id)
		if err != nil || existing != nil {
			writeError(w, http.StatusConflict, "connection_exists", "Use connection_id to update an existing connection")
			return
		}
		settings["id"] = id
	}
	settings["state"] = "configured"
	settings["detail"] = "SSH 配置已保存，尚未连接远端。"
	saved, err := h.store.SaveSSHConnection(r.Context(), settings)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "save_failed", err.Error())
		return
	}
	if h.publisher != nil {
		_ = h.publisher.Publish(r.Context(), "ssh_connection.updated", saved)
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h *Handler) handleTestSSHConnection(w http.ResponseWriter, r *http.Request, connID string) {
	var (
		payload    map[string]any
		hasPayload bool
	)
	if r.Body != nil {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", "Failed to read request body")
			return
		}
		if len(bytes.TrimSpace(rawBody)) > 0 {
			dec := json.NewDecoder(bytes.NewReader(rawBody))
			dec.UseNumber()
			if err := dec.Decode(&payload); err != nil || payload == nil {
				writeError(w, http.StatusUnprocessableEntity, "invalid_settings", "Invalid SSH test payload")
				return
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				writeError(w, http.StatusUnprocessableEntity, "invalid_settings", "Unexpected trailing JSON data")
				return
			}
			hasPayload = len(payload) > 0
		}
	}

	var (
		conn        map[string]any
		settings    map[string]any
		persistToDB bool
	)
	if hasPayload {
		// When client submits explicit form fields:
		// - For a new unsaved connection (connID == ""), NEVER fall back to GetSSHConnection(ctx, "") (LIMIT 1).
		// - For an existing connection (connID != ""), load saved fields as base and overlay submitted form edits.
		settings = make(map[string]any)
		if connID != "" {
			var err error
			conn, err = h.store.GetSSHConnection(r.Context(), connID)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "store_error", err.Error())
				return
			}
			if conn == nil {
				writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
				return
			}
			if existingSettings, ok := conn["settings"].(map[string]any); ok {
				for k, v := range existingSettings {
					settings[k] = v
				}
			}
		}
		for k, v := range payload {
			settings[k] = v
		}
		if _, hasIDFile := payload["identity_file"]; !hasIDFile {
			if kp, ok := payload["key_path"]; ok {
				settings["identity_file"] = kp
			}
		}
	} else {
		var err error
		conn, err = h.store.GetSSHConnection(r.Context(), connID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", err.Error())
			return
		}
		if conn == nil {
			writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
			return
		}
		settings, _ = conn["settings"].(map[string]any)
		persistToDB = true
	}

	validated, err := validateSSHSettings(settings)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_settings", err.Error())
		return
	}
	port, _ := sshPort(validated["port"])
	target, _ := validated["ssh_config_alias"].(string)
	if target == "" {
		target, _ = validated["host"].(string)
	}
	args := []string{"-G", "-p", strconv.Itoa(int(port))}
	for _, option := range []struct{ key, flag string }{{"user", "-l"}, {"identity_file", "-i"}} {
		if value, _ := validated[option.key].(string); value != "" {
			args = append(args, option.flag, value)
		}
	}
	args = append(args, target)
	binary := h.sshBinary
	if binary == "" {
		binary = "ssh"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	configureChildProcess(cmd)
	err = cmd.Run()
	state, detail := "validated", "OpenSSH 配置已校验；尚未连接或启动远端 Hermes。"
	statusCode := http.StatusOK
	if err != nil {
		state, detail = "error", "SSH 配置校验失败；未建立远程连接。"
		statusCode = http.StatusUnprocessableEntity
		var exitError *exec.ExitError
		if !errors.As(err, &exitError) || ctx.Err() != nil {
			statusCode, detail = http.StatusServiceUnavailable, "SSH 配置校验未完成或 OpenSSH 客户端不可用。"
		}
	}
	if !persistToDB {
		if err != nil {
			writeError(w, statusCode, "validation_failed", detail)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"state":    state,
			"detail":   detail,
			"settings": validated,
		})
		return
	}
	actualID, _ := conn["id"].(string)
	updated, storeErr := h.store.UpdateSSHConnectionState(r.Context(), actualID, state, detail, nil)
	if storeErr != nil {
		writeError(w, http.StatusInternalServerError, "store_error", storeErr.Error())
		return
	}
	if updated == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}
	if err != nil {
		writeError(w, statusCode, "validation_failed", detail)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) handleConnectSSHConnection(w http.ResponseWriter, r *http.Request, connID string) {
	conn, err := h.store.GetSSHConnection(r.Context(), connID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if conn == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}
	actualID, _ := conn["id"].(string)

	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}

	target := runtimeTarget("hermes", &actualID, conn)
	expected := &sessiondv1.SessionRef{
		SessionId:    "probe-hermes-" + actualID,
		ConnectionId: &actualID,
	}
	receipt, err := h.client.Session.AttachSession(r.Context(), &sessiondv1.AttachSessionRequest{
		Session:        expected,
		Target:         target,
		RuntimeControl: true,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "attach_failed", err.Error())
		return
	}
	if err := h.attachReceipt(receipt, expected); err != nil {
		writeError(w, http.StatusBadGateway, "attach_unconfirmed", err.Error())
		return
	}

	if err := h.recordAgentConnectionChoice(r.Context(), actualID+":hermes", true); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.scheduleSessionRecovery(actualID, "hermes", true)
	updated, err := h.store.UpdateSSHConnectionState(r.Context(), actualID, "connected", "Connected successfully", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if h.publisher != nil {
		_ = h.publisher.Publish(r.Context(), "ssh_connection.connected", updated)
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) handleDisconnectSSHConnection(w http.ResponseWriter, r *http.Request, connID string) {
	conn, err := h.store.GetSSHConnection(r.Context(), connID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if conn == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}
	actualID, _ := conn["id"].(string)

	if h.client == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", h.daemonUnavailableMessage())
		return
	}

	opID := fmt.Sprintf("disconnect-ssh-%s-%d", actualID, time.Now().UnixNano())
	resp, err := h.client.Runtime.DisconnectRuntime(r.Context(), &sessiondv1.DisconnectRuntimeRequest{
		Meta:   canonicalMeta(opID),
		Target: runtimeTarget("hermes", &actualID, conn),
	})
	if err := h.disconnectReceipt(resp, err); err != nil {
		writeError(w, http.StatusConflict, "disconnect_refused", err.Error())
		return
	}

	if err := h.recordAgentConnectionChoice(r.Context(), actualID+":hermes", false); err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	h.forgetSessionRecovery(actualID, "hermes")
	updated, err := h.store.UpdateSSHConnectionState(r.Context(), actualID, "disconnected", "Disconnected explicitly", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if h.publisher != nil {
		_ = h.publisher.Publish(r.Context(), "ssh_connection.disconnected", updated)
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *Handler) handleDeleteSSHConnection(w http.ResponseWriter, r *http.Request, connID string) {
	conn, err := h.store.GetSSHConnection(r.Context(), connID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if conn == nil {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}
	actualID, _ := conn["id"].(string)

	if h.client != nil {
		opID := fmt.Sprintf("delete-ssh-%s-%d", actualID, time.Now().UnixNano())
		resp, err := h.client.Runtime.DisconnectRuntime(r.Context(), &sessiondv1.DisconnectRuntimeRequest{
			Meta:   canonicalMeta(opID),
			Target: runtimeTarget("hermes", &actualID, conn),
		})
		if err := h.disconnectReceipt(resp, err); err != nil {
			writeError(w, http.StatusConflict, "disconnect_refused", err.Error())
			return
		}
	}

	ok, err := h.store.DeleteSSHConnection(r.Context(), actualID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", err.Error())
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "connection_not_found", "Connection not found")
		return
	}
	if h.publisher != nil {
		_ = h.publisher.Publish(r.Context(), "ssh_connection.deleted", map[string]any{"id": actualID})
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": actualID})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"detail": message,
		"code":   code,
	})
}
