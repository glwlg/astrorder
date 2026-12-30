package capabilities

import (
	"bytes"
	"context"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/envtarget"
)

const mcpTargetProbeTimeout = 12 * time.Second

// TargetMCPInfo describes one reachable machine and its installed agents for MCP auto-sync.
type TargetMCPInfo struct {
	TargetID        string
	TargetName      string
	InstalledAgents []string
}

// RawMCPConfig represents an unredacted MCP entry read from an agent config file,
// used exclusively server-side by the MCP Gateway import flow (never returned raw to clients).
type RawMCPConfig struct {
	TargetID   string
	TargetName string
	Agent      string
	Name       string
	Transport  string
	URL        string
	Headers    map[string]string
	Enabled    bool
}

// ReadRawMCP reads one MCP server entry (including unredacted headers) from the specified target & agent.
func (s *Service) ReadRawMCP(ctx context.Context, targetID, agent, name string) (*RawMCPConfig, error) {
	agent = strings.TrimSpace(strings.ToLower(agent))
	name = strings.TrimSpace(name)
	if !validAgent(agent) {
		return nil, envtarget.Errorf(422, "不支持的 Agent：%s", agent)
	}
	if !mcpNameRE.MatchString(name) {
		return nil, envtarget.Errorf(422, "MCP 服务名称无效")
	}
	env, err := s.open(ctx, targetID)
	if err != nil {
		return nil, err
	}
	stored, err := s.storedMCP(ctx, env, agent, name)
	if err != nil {
		return nil, err
	}
	headers := make(map[string]string, len(stored.Headers))
	for k, v := range stored.Headers {
		headers[k] = v
	}
	return &RawMCPConfig{
		TargetID:   env.Target().ID,
		TargetName: env.Target().Name,
		Agent:      agent,
		Name:       stored.Name,
		Transport:  stored.Transport,
		URL:        strings.TrimSpace(stored.URL),
		Headers:    headers,
		Enabled:    stored.Enabled,
	}, nil
}

// ResolveReachableBaseURL determines the HTTP base URL through which targetID can reach Astrorder.
// Precedence:
//  1. Local machine -> http://127.0.0.1:<port>
//  2. Explicit override/public URL (if configured)
//  3. Auto-detected host IP via $SSH_CONNECTION or default route gateway on the target machine.
func (s *Service) ResolveReachableBaseURL(ctx context.Context, targetID, port, preferredPublicURL string) (string, string, error) {
	port = strings.TrimSpace(port)
	if port == "" {
		port = "30001"
	}
	env, err := s.open(ctx, targetID)
	if err != nil {
		return "", "", err
	}
	targetName := env.Target().Name
	if env.IsLocal() {
		return "http://127.0.0.1:" + port, targetName, nil
	}
	preferred := strings.TrimRight(strings.TrimSpace(preferredPublicURL), "/")
	if preferred != "" {
		parsed, pErr := url.Parse(preferred)
		if pErr == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			return preferred, targetName, nil
		}
	}
	result, err := env.Shell(ctx, `if [ -n "$SSH_CONNECTION" ]; then printf '%s' "${SSH_CONNECTION%% *}"; else ip route show default | cut -d ' ' -f 3; fi`, nil)
	if err != nil {
		return "", targetName, err
	}
	host := strings.TrimSpace(result.Stdout)
	if result.Code != 0 || net.ParseIP(host) == nil {
		return "", targetName, envtarget.Errorf(422, "无法自动确定目标节点 %s 可访问的星序宿主机地址，请在 MCP 网关顶部配置「跨机访问基地址」", targetName)
	}
	return "http://" + net.JoinHostPort(host, port), targetName, nil
}

// WriteGatewayMCP writes an HTTP/SSE MCP server pointing at the Astrorder MCP Gateway into the target agent config.
func (s *Service) WriteGatewayMCP(ctx context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (*MCPResult, string, error) {
	agent = strings.TrimSpace(strings.ToLower(agent))
	name = strings.TrimSpace(name)
	if !validAgent(agent) {
		return nil, "", envtarget.Errorf(422, "不支持的 Agent：%s", agent)
	}
	env, err := s.open(ctx, targetID)
	if err != nil {
		return nil, "", err
	}
	rawHeaders := make(map[string]any, len(headers))
	for k, v := range headers {
		rawHeaders[k] = v
	}
	res, err := s.UpdateMCP(ctx, targetID, agent, "save", map[string]any{
		"name":      name,
		"transport": "sse/http",
		"url":       gatewayURL,
		"headers":   rawHeaders,
		"enabled":   enabled,
	})
	if err != nil {
		return nil, env.Target().Name, err
	}
	return res, env.Target().Name, nil
}

// ListMCPTargets enumerates reachable machines and detects which MCP-capable agents are installed
// on each machine (config file exists, agent home directory exists, or CLI binary is on PATH).
// Unreachable targets and uninstalled agents are skipped cleanly without creating empty config files.
func (s *Service) ListMCPTargets(ctx context.Context) ([]TargetMCPInfo, error) {
	if s == nil || s.Targets == nil {
		return nil, nil
	}
	targets, err := s.Targets.List(ctx)
	if err != nil || len(targets) == 0 {
		return nil, err
	}

	results := make([]TargetMCPInfo, len(targets))
	present := make([]bool, len(targets))
	sem := make(chan struct{}, autoSyncMaxConcurrency)
	var wg sync.WaitGroup

	for i, target := range targets {
		if ctx.Err() != nil {
			break
		}
		i, target := i, target
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			mCtx, cancel := context.WithTimeout(ctx, mcpTargetProbeTimeout)
			defer cancel()

			env, openErr := s.open(mCtx, target.ID)
			if openErr != nil {
				return
			}
			paths, pErr := env.Paths(mCtx)
			if pErr != nil {
				return
			}
			installed := detectInstalledMCPAgents(mCtx, env, paths)
			if len(installed) == 0 {
				return
			}
			results[i] = TargetMCPInfo{
				TargetID:        env.Target().ID,
				TargetName:      env.Target().Name,
				InstalledAgents: installed,
			}
			present[i] = true
		}()
	}
	wg.Wait()

	out := make([]TargetMCPInfo, 0, len(targets))
	for i, ok := range present {
		if ok {
			out = append(out, results[i])
		}
	}
	return out, nil
}

func detectInstalledMCPAgents(ctx context.Context, env envtarget.Env, paths envtarget.Paths) []string {
	cfgFiles := make([]string, 0, len(agents))
	for _, agent := range agents {
		if p := configPath(paths, agent); p != "" {
			cfgFiles = append(cfgFiles, p)
		}
	}
	rawFiles, _ := env.ReadMany(ctx, cfgFiles)

	installed := make([]string, 0, len(agents))
	for _, agent := range agents {
		cfgFile := configPath(paths, agent)
		if cfgFile != "" && len(bytes.TrimSpace(rawFiles[cfgFile])) > 0 {
			installed = append(installed, agent)
			continue
		}
		if homeDir := agentMCPHomeDir(paths, agent); homeDir != "" && env.IsDir(ctx, homeDir) {
			installed = append(installed, agent)
			continue
		}
		if bin := agentCLIBinaryName(agent); bin != "" {
			if _, ok := env.Which(ctx, bin); ok {
				installed = append(installed, agent)
				continue
			}
		}
	}
	sort.Strings(installed)
	return installed
}

func agentMCPHomeDir(p envtarget.Paths, agent string) string {
	switch agent {
	case "codex":
		return p.Codex
	case "hermes":
		return p.Hermes
	case "antigravity":
		return antigravityConfigRoot(p)
	case "grok":
		return p.Grok
	default:
		return ""
	}
}

func agentCLIBinaryName(agent string) string {
	switch agent {
	case "antigravity":
		return "agy"
	case "codex", "hermes", "grok":
		return agent
	default:
		return ""
	}
}

func isGatewayMCPURL(rawURL, slug string) bool {
	cleanSlug := strings.ToLower(strings.TrimSpace(slug))
	if cleanSlug == "" {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	cleanPath := strings.TrimRight(strings.ToLower(parsed.Path), "/")
	suffix := "/mcp/" + cleanSlug
	return cleanPath == suffix || strings.HasSuffix(cleanPath, suffix)
}

func mcpHeadersEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

// SyncPluginGatewayMCP idempotently writes a plugin-managed gateway MCP entry to one agent on targetID.
// Returns "synced", "unchanged", or "skipped_unmanaged" (when a non-gateway user entry already uses name).
func (s *Service) SyncPluginGatewayMCP(ctx context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (string, error) {
	agent = strings.TrimSpace(strings.ToLower(agent))
	name = strings.TrimSpace(name)
	if !validAgent(agent) {
		return "", envtarget.Errorf(422, "不支持的 Agent：%s", agent)
	}
	if !mcpNameRE.MatchString(name) {
		return "", envtarget.Errorf(422, "MCP 服务名称无效")
	}
	env, err := s.open(ctx, targetID)
	if err != nil {
		return "", err
	}
	existing, readErr := s.storedMCP(ctx, env, agent, name)
	if readErr == nil && existing != nil {
		if !isGatewayMCPURL(existing.URL, name) {
			return "skipped_unmanaged", nil
		}
		if strings.TrimRight(strings.TrimSpace(existing.URL), "/") == strings.TrimRight(strings.TrimSpace(gatewayURL), "/") &&
			existing.Enabled == enabled &&
			mcpHeadersEqual(existing.Headers, headers) {
			return "unchanged", nil
		}
	} else if readErr != nil {
		if code, _ := statusOf(readErr); code != 404 {
			return "", readErr
		}
	}
	if _, _, err := s.WriteGatewayMCP(ctx, targetID, agent, name, gatewayURL, headers, enabled); err != nil {
		return "", err
	}
	return "synced", nil
}

// RemovePluginGatewayMCP safely deletes a plugin-managed MCP entry ONLY if its stored URL
// currently points at the Astrorder MCP Gateway route /mcp/<slug>. User-managed entries are never touched.
func (s *Service) RemovePluginGatewayMCP(ctx context.Context, targetID, agent, name, slug string) (bool, error) {
	agent = strings.TrimSpace(strings.ToLower(agent))
	name = strings.TrimSpace(name)
	if !validAgent(agent) {
		return false, envtarget.Errorf(422, "不支持的 Agent：%s", agent)
	}
	if !mcpNameRE.MatchString(name) {
		return false, envtarget.Errorf(422, "MCP 服务名称无效")
	}
	env, err := s.open(ctx, targetID)
	if err != nil {
		return false, err
	}
	existing, readErr := s.storedMCP(ctx, env, agent, name)
	if readErr != nil {
		if code, _ := statusOf(readErr); code == 404 {
			return false, nil
		}
		return false, readErr
	}
	if existing == nil || !isGatewayMCPURL(existing.URL, slug) {
		return false, nil
	}
	if _, err := s.UpdateMCP(ctx, targetID, agent, "delete", map[string]any{"name": name}); err != nil {
		return false, err
	}
	return true, nil
}
