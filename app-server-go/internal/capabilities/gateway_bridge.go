package capabilities

import (
	"context"
	"net"
	"net/url"
	"strings"

	"astrorder.dev/app-server/internal/envtarget"
)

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
