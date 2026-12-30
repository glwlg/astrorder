package pluginhost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var mcpTemplateVarPattern = regexp.MustCompile(`\$\{([A-Za-z0-9_.-]+)\}`)

const (
	mcpProbeTimeout       = 8 * time.Second
	mcpProbeMaxBodyBytes  = 64 << 10
	mcpProbeProtocolVer   = "2025-03-26"
	builtinMCPTestSubpath = "/_mcp/test"
)

// ListEnabledMCPServers collects and resolves all MCP servers contributed by currently enabled
// builtin, official, and external plugins (strictly gated on enabled state & granted permissions).
// Template placeholders (${key}) are resolved strictly from each plugin's own KV settings
// (with settings.schema defaults) and encrypted secrets — never from host environment variables.
func (m *Manager) ListEnabledMCPServers(ctx context.Context) []PluginMCPServerEntry {
	enabledMap, _ := m.storage.GetEnabledMap(ctx)
	permMap, _ := m.storage.GetAllGrantedPermissions(ctx)

	m.mu.RLock()
	builtins := make([]BuiltinPlugin, 0, len(m.builtins))
	for _, b := range m.builtins {
		builtins = append(builtins, b)
	}
	m.mu.RUnlock()
	externals := m.snapshotDiskPlugins()

	sort.Slice(builtins, func(i, j int) bool {
		return builtins[i].Manifest().ID < builtins[j].Manifest().ID
	})
	sort.Slice(externals, func(i, j int) bool {
		return externals[i].manifest.ID < externals[j].manifest.ID
	})

	entries := []PluginMCPServerEntry{}
	seenSlugs := map[string]bool{}

	appendResolved := func(manifest Manifest) {
		if len(manifest.Contributes.MCPServers) == 0 {
			return
		}
		kv, _ := m.storage.GetKV(ctx, manifest.ID)
		rawSecrets, _ := m.storage.GetRawSecrets(ctx, manifest.ID)
		for _, spec := range manifest.Contributes.MCPServers {
			entry := resolvePluginMCPServer(manifest, spec, kv, rawSecrets)
			if entry.Slug == "" || seenSlugs[entry.Slug] {
				continue
			}
			seenSlugs[entry.Slug] = true
			entries = append(entries, entry)
		}
	}

	for _, b := range builtins {
		manifest := b.Manifest()
		manifest.Normalize()
		if !isPluginEnabledInMap(enabledMap, manifest.ID, EffectiveDefaultEnabled(SourceBuiltin, manifest)) {
			continue
		}
		if provider, ok := b.(BuiltinMCPProvider); ok {
			for _, item := range provider.MCPServers(ctx) {
				slug := strings.ToLower(strings.TrimSpace(item.Slug))
				if slug == "" || seenSlugs[slug] {
					continue
				}
				item.Slug = slug
				if item.PluginID == "" {
					item.PluginID = manifest.ID
				}
				if item.PluginName == "" {
					item.PluginName = manifest.Name
				}
				if item.DisplayName == "" {
					item.DisplayName = slug
				}
				seenSlugs[slug] = true
				entries = append(entries, item)
			}
		}
		appendResolved(manifest)
	}

	for _, ext := range externals {
		manifest := ext.manifest
		if len(manifest.Contributes.MCPServers) == 0 {
			continue
		}
		if !isPluginEnabledInMap(enabledMap, manifest.ID, EffectiveDefaultEnabled(ext.source, manifest)) {
			continue
		}
		reqPerms := effectiveRequiredPermissions(ext.source, manifest, ext.signatureVerified)
		_, pending := computePermissionState(reqPerms, permMap[manifest.ID])
		if len(pending) > 0 {
			continue
		}
		appendResolved(manifest)
	}

	return entries
}

func resolvePluginMCPServer(
	manifest Manifest,
	spec MCPServerContribution,
	kv map[string]any,
	rawSecrets map[string]string,
) PluginMCPServerEntry {
	slug := strings.ToLower(strings.TrimSpace(spec.Slug))
	displayName := strings.TrimSpace(spec.DisplayName)
	if displayName == "" {
		displayName = slug
	}
	requireAuth := true
	if spec.RequireAuth != nil {
		requireAuth = *spec.RequireAuth
	}
	autoDispatch := true
	if spec.AutoDispatch != nil {
		autoDispatch = *spec.AutoDispatch
	}

	// Build scoped lookup strictly from schema defaults -> KV -> encrypted secrets.
	// Never consult os.Environ().
	lookup := make(map[string]string, len(manifest.Settings.Schema)+len(kv)+len(rawSecrets))
	requiredKeys := make(map[string]bool, len(manifest.Settings.Schema))
	for _, field := range manifest.Settings.Schema {
		k := strings.TrimSpace(field.Key)
		if k == "" {
			continue
		}
		if field.Required {
			requiredKeys[k] = true
		}
		if field.DefaultValue != nil {
			if formatted := formatSettingScalar(field.DefaultValue); formatted != "" {
				lookup[k] = formatted
			}
		}
	}
	for k, v := range kv {
		ck := strings.TrimSpace(k)
		if ck == "" || v == nil {
			continue
		}
		if formatted := formatSettingScalar(v); formatted != "" {
			lookup[ck] = formatted
		}
	}
	for k, v := range rawSecrets {
		ck := strings.TrimSpace(k)
		cv := strings.TrimSpace(v)
		if ck != "" && cv != "" {
			lookup[ck] = cv
		}
	}

	missingSet := map[string]bool{}
	addMissing := func(key string) {
		if key != "" {
			missingSet[key] = true
		}
	}

	resolvedURL, urlMissing := interpolateMCPTemplate(spec.URL, lookup)
	resolvedURL = strings.TrimSpace(resolvedURL)
	for _, mk := range urlMissing {
		addMissing(mk)
	}

	resolveHeaderMap := func(in map[string]string) map[string]string {
		out := make(map[string]string, len(in))
		for hk, tmpl := range in {
			ck := strings.TrimSpace(hk)
			if ck == "" || strings.ContainsAny(ck, ":\r\n\x00") {
				continue
			}
			val, missing := interpolateMCPTemplate(tmpl, lookup)
			if len(missing) > 0 {
				for _, mk := range missing {
					if requiredKeys[mk] {
						addMissing(mk)
					}
				}
				// Omit header when any referenced placeholder is unset so we never send
				// malformed values such as "Bearer ".
				continue
			}
			val = strings.TrimSpace(val)
			if val == "" || strings.ContainsAny(val, "\r\n\x00") {
				continue
			}
			out[ck] = val
		}
		return out
	}

	headers := resolveHeaderMap(spec.Headers)
	staticHeaders := resolveHeaderMap(spec.StaticHeaders)

	missing := make([]string, 0, len(missingSet))
	for k := range missingSet {
		missing = append(missing, k)
	}
	sort.Strings(missing)

	urlValid := isValidResolvedHTTPURL(resolvedURL)
	configured := urlValid && len(missing) == 0

	var agents []string
	if len(spec.Agents) > 0 {
		agents = append([]string(nil), spec.Agents...)
	}

	return PluginMCPServerEntry{
		PluginID:      manifest.ID,
		PluginName:    manifest.Name,
		Slug:          slug,
		DisplayName:   displayName,
		Description:   strings.TrimSpace(spec.Description),
		UpstreamURL:   resolvedURL,
		Headers:       headers,
		StaticHeaders: staticHeaders,
		RequireAuth:   requireAuth,
		AutoDispatch:  autoDispatch,
		Agents:        agents,
		Configured:    configured,
		MissingFields: missing,
	}
}

func interpolateMCPTemplate(tmpl string, lookup map[string]string) (string, []string) {
	if !strings.Contains(tmpl, "${") {
		return tmpl, nil
	}
	var missing []string
	seenMissing := map[string]bool{}
	replaced := mcpTemplateVarPattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		sub := mcpTemplateVarPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		key := sub[1]
		val := strings.TrimSpace(lookup[key])
		if val == "" {
			if !seenMissing[key] {
				seenMissing[key] = true
				missing = append(missing, key)
			}
			return ""
		}
		return val
	})
	return replaced, missing
}

func formatSettingScalar(v any) string {
	switch n := v.(type) {
	case string:
		return strings.TrimSpace(n)
	case bool:
		return strconv.FormatBool(n)
	case int:
		return strconv.Itoa(n)
	case int64:
		return strconv.FormatInt(n, 10)
	case float64:
		if n == float64(int64(n)) {
			return strconv.FormatInt(int64(n), 10)
		}
		return strconv.FormatFloat(n, 'f', -1, 64)
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func isValidResolvedHTTPURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") {
		return false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return strings.TrimSpace(parsed.Host) != ""
}

func isBuiltinMCPTestPath(subpath string) (slugFilter string, matched bool) {
	clean := "/" + strings.TrimLeft(strings.TrimSpace(subpath), "/")
	clean = strings.TrimRight(clean, "/")
	if clean == builtinMCPTestSubpath {
		return "", true
	}
	if strings.HasPrefix(clean, builtinMCPTestSubpath+"/") {
		rest := strings.TrimPrefix(clean, builtinMCPTestSubpath+"/")
		if rest != "" && !strings.Contains(rest, "/") {
			return strings.ToLower(strings.TrimSpace(rest)), true
		}
	}
	return "", false
}

type mcpProbeServerResult struct {
	Slug          string `json:"slug"`
	DisplayName   string `json:"display_name,omitempty"`
	OK            bool   `json:"ok"`
	StatusCode    int    `json:"status_code,omitempty"`
	LatencyMS     int64  `json:"latency_ms,omitempty"`
	ServerName    string `json:"server_name,omitempty"`
	ServerVersion string `json:"server_version,omitempty"`
	Message       string `json:"message"`
}

// handleBuiltinMCPTest executes a live MCP Streamable-HTTP initialize handshake against
// the plugin's declared contributes.mcp_servers using stored settings overlaid with any
// unsaved draft values/secrets supplied by the settings drawer.
func (m *Manager) handleBuiltinMCPTest(w http.ResponseWriter, r *http.Request, manifest Manifest, slugFilter string) {
	if r.Method != http.MethodPost {
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if len(manifest.Contributes.MCPServers) == 0 {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("Plugin %q does not contribute MCP servers", manifest.ID))
		return
	}

	var draft struct {
		Values  map[string]any    `json:"values"`
		Secrets map[string]string `json:"secrets"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, maxAdminJSONBytes))
		if err == nil && len(bytes.TrimSpace(raw)) > 0 {
			_ = json.Unmarshal(raw, &draft)
		}
	}

	kv, _ := m.storage.GetKV(r.Context(), manifest.ID)
	mergedKV := make(map[string]any, len(kv)+len(draft.Values))
	for k, v := range kv {
		mergedKV[k] = v
	}
	for k, v := range draft.Values {
		mergedKV[k] = v
	}

	rawSecrets, _ := m.storage.GetRawSecrets(r.Context(), manifest.ID)
	mergedSecrets := make(map[string]string, len(rawSecrets)+len(draft.Secrets))
	for k, v := range rawSecrets {
		mergedSecrets[k] = v
	}
	for k, v := range draft.Secrets {
		if strings.TrimSpace(v) != "" {
			mergedSecrets[k] = strings.TrimSpace(v)
		}
	}

	targets := make([]MCPServerContribution, 0, len(manifest.Contributes.MCPServers))
	for _, spec := range manifest.Contributes.MCPServers {
		if slugFilter != "" && strings.ToLower(strings.TrimSpace(spec.Slug)) != slugFilter {
			continue
		}
		targets = append(targets, spec)
	}
	if len(targets) == 0 {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("MCP server %q not found on plugin %q", slugFilter, manifest.ID))
		return
	}

	results := make([]mcpProbeServerResult, 0, len(targets))
	allOK := true
	for _, spec := range targets {
		entry := resolvePluginMCPServer(manifest, spec, mergedKV, mergedSecrets)
		res := m.probePluginMCPServer(r.Context(), entry)
		if !res.OK {
			allOK = false
		}
		results = append(results, res)
	}

	msg := ""
	if len(results) == 1 {
		msg = results[0].Message
	} else {
		passed := 0
		for _, res := range results {
			if res.OK {
				passed++
			}
		}
		if allOK {
			msg = fmt.Sprintf("全部 %d 个 MCP 服务连接成功", passed)
		} else {
			msg = fmt.Sprintf("%d/%d 个 MCP 服务连接成功：%s", passed, len(results), firstFailedProbeMessage(results))
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      allOK,
		"message": msg,
		"servers": results,
	})
}

func firstFailedProbeMessage(results []mcpProbeServerResult) string {
	for _, r := range results {
		if !r.OK {
			return fmt.Sprintf("%s: %s", r.Slug, r.Message)
		}
	}
	return ""
}

func (m *Manager) probePluginMCPServer(ctx context.Context, entry PluginMCPServerEntry) mcpProbeServerResult {
	res := mcpProbeServerResult{
		Slug:        entry.Slug,
		DisplayName: entry.DisplayName,
	}
	if !entry.Configured {
		if len(entry.MissingFields) > 0 {
			res.Message = "缺少必填配置项：" + strings.Join(entry.MissingFields, ", ")
		} else {
			res.Message = "MCP 服务地址无效（需要有效的 http:// 或 https:// 地址）"
		}
		return res
	}

	probeCtx, cancel := context.WithTimeout(ctx, mcpProbeTimeout)
	defer cancel()

	initPayload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": mcpProbeProtocolVer,
			"capabilities":    map[string]any{},
			"clientInfo": map[string]any{
				"name":    "astrorder-plugin-probe",
				"version": "1.0",
			},
		},
	}
	bodyBytes, _ := json.Marshal(initPayload)

	req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, entry.UpstreamURL, bytes.NewReader(bodyBytes))
	if err != nil {
		res.Message = "构造请求失败：" + err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range entry.StaticHeaders {
		req.Header.Set(k, v)
	}
	for k, v := range entry.Headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{
		Timeout: mcpProbeTimeout,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
				return errors.New("redirect to non-http scheme blocked")
			}
			return nil
		},
	}
	if m.rpcClient != nil && m.rpcClient.Transport != nil {
		client.Transport = m.rpcClient.Transport
	}

	started := time.Now()
	resp, err := client.Do(req)
	res.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		res.Message = "连接失败：" + err.Error()
		return res
	}
	defer resp.Body.Close()

	res.StatusCode = resp.StatusCode
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, mcpProbeMaxBodyBytes))

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		res.Message = fmt.Sprintf("鉴权失败（HTTP %d），请检查 Token 或请求头配置", resp.StatusCode)
		return res
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := strings.TrimSpace(string(respBytes))
		if len(snippet) > 160 {
			snippet = snippet[:160] + "…"
		}
		if snippet != "" {
			res.Message = fmt.Sprintf("上游返回 HTTP %d：%s", resp.StatusCode, snippet)
		} else {
			res.Message = fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)
		}
		return res
	}

	jsonBody := extractMCPJSONPayload(resp.Header.Get("Content-Type"), respBytes)
	if len(jsonBody) > 0 {
		var rpcResp struct {
			Result *struct {
				ServerInfo struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"serverInfo"`
			} `json:"result"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(jsonBody, &rpcResp) == nil {
			if rpcResp.Error != nil {
				res.Message = fmt.Sprintf("MCP 返回错误（%d）：%s", rpcResp.Error.Code, strings.TrimSpace(rpcResp.Error.Message))
				return res
			}
			if rpcResp.Result != nil {
				res.ServerName = strings.TrimSpace(rpcResp.Result.ServerInfo.Name)
				res.ServerVersion = strings.TrimSpace(rpcResp.Result.ServerInfo.Version)
			}
		}
	}

	res.OK = true
	if res.ServerName != "" {
		ver := ""
		if res.ServerVersion != "" {
			ver = " v" + strings.TrimPrefix(res.ServerVersion, "v")
		}
		res.Message = fmt.Sprintf("MCP 连接成功（%s%s，%dms）", res.ServerName, ver, res.LatencyMS)
	} else {
		res.Message = fmt.Sprintf("MCP 连接成功（HTTP %d，%dms）", resp.StatusCode, res.LatencyMS)
	}
	return res
}

func extractMCPJSONPayload(contentType string, raw []byte) []byte {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") || bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte("data:")) {
		scanner := bufio.NewScanner(bytes.NewReader(trimmed))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "data:") {
				candidate := bytes.TrimSpace([]byte(strings.TrimPrefix(line, "data:")))
				if len(candidate) > 0 && candidate[0] == '{' {
					return candidate
				}
			}
		}
	}
	return trimmed
}

func cloneMCPServerContribution(ms MCPServerContribution) MCPServerContribution {
	cp := ms
	if len(ms.Headers) > 0 {
		cp.Headers = make(map[string]string, len(ms.Headers))
		for k, v := range ms.Headers {
			cp.Headers[k] = v
		}
	}
	if len(ms.StaticHeaders) > 0 {
		cp.StaticHeaders = make(map[string]string, len(ms.StaticHeaders))
		for k, v := range ms.StaticHeaders {
			cp.StaticHeaders[k] = v
		}
	}
	if len(ms.Agents) > 0 {
		cp.Agents = append([]string(nil), ms.Agents...)
	}
	if ms.RequireAuth != nil {
		v := *ms.RequireAuth
		cp.RequireAuth = &v
	}
	if ms.AutoDispatch != nil {
		v := *ms.AutoDispatch
		cp.AutoDispatch = &v
	}
	return cp
}
