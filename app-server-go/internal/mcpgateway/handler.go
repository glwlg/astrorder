package mcpgateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"astrorder.dev/app-server/internal/jsoncodec"
)

const maxManageBodyBytes = 1 << 20 // 1 MiB

// Service owns the MCP Gateway vault, streaming reverse proxy, and management HTTP API.
type Service struct {
	store            *vaultStore
	options          Options
	httpClient       *http.Client
	logger           *slog.Logger
	pluginProviderMu sync.RWMutex
	pluginProvider   PluginMCPProvider
	pluginSyncMu     sync.Mutex
	pluginSyncRun    bool
	pluginSyncPend   bool
}

// NewService constructs an MCP Gateway service rooted at <DataDir>/mcp-gateway.
func NewService(options Options) *Service {
	dir := ""
	if strings.TrimSpace(options.DataDir) != "" {
		dir = filepath.Join(options.DataDir, "mcp-gateway")
	}
	client := options.HTTPClient
	if client == nil {
		client = newStreamingHTTPClient()
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		store:      newVaultStore(dir),
		options:    options,
		httpClient: client,
		logger:     logger,
	}
}

// Matches reports whether method + reqPath belong to the MCP Gateway proxy or management API.
func Matches(method, reqPath string) bool {
	if strings.HasPrefix(reqPath, ProxyPrefix) && len(reqPath) > len(ProxyPrefix) {
		return true
	}
	clean := strings.TrimRight(reqPath, "/")
	if !strings.HasPrefix(clean, BasePath+"/") {
		return false
	}
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 1:
		switch parts[0] {
		case "state":
			return method == http.MethodGet
		case "settings":
			return method == http.MethodPatch || method == http.MethodPost
		case "services":
			return method == http.MethodGet || method == http.MethodPost
		case "import":
			return method == http.MethodPost
		case "logs":
			return method == http.MethodGet
		}
	case 2:
		switch parts[0] {
		case "services":
			return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
		case "logs":
			return parts[1] == "clear" && method == http.MethodPost
		}
	case 3:
		if parts[0] == "services" {
			switch parts[2] {
			case "switch-account", "rotate-token", "probe", "dispatch":
				return method == http.MethodPost
			case "token":
				return method == http.MethodGet
			}
		}
	}
	return false
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, ProxyPrefix) {
		s.ServeProxyHTTP(w, r)
		return
	}

	if s.options.Authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.options.Authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	clean := strings.TrimRight(r.URL.Path, "/")
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")

	switch len(parts) {
	case 1:
		switch parts[0] {
		case "state":
			s.handleGetState(w, r)
		case "settings":
			s.handleUpdateSettings(w, r)
		case "services":
			if r.Method == http.MethodGet {
				s.handleGetState(w, r)
			} else {
				s.handleCreateService(w, r)
			}
		case "import":
			s.handleImport(w, r)
		case "logs":
			s.handleListLogs(w, r)
		default:
			writeJSONError(w, http.StatusNotFound, "Not Found")
		}
		return
	case 2:
		if parts[0] == "logs" && parts[1] == "clear" {
			var body struct {
				ServiceID string `json:"service_id"`
			}
			_ = decodeOptionalJSON(r, &body)
			s.store.ClearLogs(strings.TrimSpace(body.ServiceID))
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
		if parts[0] == "services" {
			id := parts[1]
			switch r.Method {
			case http.MethodGet:
				rec, _, err := s.store.GetServiceWithSecretsByID(id)
				if err != nil {
					writeDomainError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, rec)
			case http.MethodPatch:
				s.handleUpdateService(w, r, id)
			case http.MethodDelete:
				if err := s.store.DeleteService(id); err != nil {
					writeDomainError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			}
			return
		}
	case 3:
		if parts[0] == "services" {
			id := parts[1]
			switch parts[2] {
			case "switch-account":
				s.handleSwitchAccount(w, r, id)
			case "rotate-token":
				s.handleRotateToken(w, r, id)
			case "token":
				s.handleGetToken(w, r, id)
			case "probe":
				s.handleProbe(w, r, id)
			case "dispatch":
				s.handleDispatch(w, r, id)
			default:
				writeJSONError(w, http.StatusNotFound, "Not Found")
			}
			return
		}
	}
	writeJSONError(w, http.StatusNotFound, "Not Found")
}

func (s *Service) portString() string {
	if p := strings.TrimSpace(s.options.Port); p != "" {
		return p
	}
	if _, p, err := net.SplitHostPort(strings.TrimSpace(s.options.ListenAddr)); err == nil && p != "" {
		return p
	}
	return "30001"
}

func detectLANIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return []string{}
	}
	var primary, secondary []string
	seen := map[string]struct{}{}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		nameLower := strings.ToLower(iface.Name)
		if strings.Contains(nameLower, "docker") || strings.Contains(nameLower, "vethernet") || strings.Contains(nameLower, "wsl") {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			ipStr := ip4.String()
			if _, dup := seen[ipStr]; dup {
				continue
			}
			seen[ipStr] = struct{}{}
			if ip4[0] == 192 && ip4[1] == 168 {
				primary = append(primary, ipStr)
			} else if ip4[0] == 10 || (ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31) || (ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127) {
				secondary = append(secondary, ipStr)
			}
		}
	}
	sort.Strings(primary)
	sort.Strings(secondary)
	return append(primary, secondary...)
}

func (s *Service) buildNetworkInfo(ctx context.Context, settings GatewaySettings) NetworkInfo {
	port := s.portString()
	listen := strings.TrimSpace(s.options.ListenAddr)
	if listen == "" {
		listen = "127.0.0.1:" + port
	}
	host, _, err := net.SplitHostPort(listen)
	if err != nil {
		host = listen
	}
	lanAccessible := host == "0.0.0.0" || host == "::" || host == "" || (!strings.EqualFold(host, "localhost") && host != "127.0.0.1" && host != "::1")
	lanIPs := detectLANIPs()
	lanBase := ""
	if len(lanIPs) > 0 {
		lanBase = "http://" + net.JoinHostPort(lanIPs[0], port)
	}
	publicURL := ""
	if s.options.PublicURLFn != nil {
		publicURL = strings.TrimRight(strings.TrimSpace(s.options.PublicURLFn(ctx)), "/")
	}
	localBase := "http://127.0.0.1:" + port
	effectiveLAN := settings.CustomBaseURL
	if effectiveLAN == "" {
		effectiveLAN = publicURL
	}
	if effectiveLAN == "" {
		effectiveLAN = lanBase
	}
	if effectiveLAN == "" {
		effectiveLAN = localBase
	}
	return NetworkInfo{
		ListenAddr:    listen,
		Port:          port,
		LocalBaseURL:  localBase,
		LANBaseURL:    lanBase,
		PublicURL:     publicURL,
		CustomBaseURL: settings.CustomBaseURL,
		EffectiveLAN:  effectiveLAN,
		LANAccessible: lanAccessible,
		LANIPs:        lanIPs,
	}
}

func (s *Service) handleGetState(w http.ResponseWriter, r *http.Request) {
	settings, services, err := s.store.ListState()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	logs := s.store.ListLogs(60, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": settings,
		"network":  s.buildNetworkInfo(r.Context(), settings),
		"services": services,
		"logs":     logs,
	})
}

func (s *Service) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body GatewaySettings
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	settings, err := s.store.UpdateSettings(body.CustomBaseURL)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": settings,
		"network":  s.buildNetworkInfo(r.Context(), settings),
	})
}

func (s *Service) handleCreateService(w http.ResponseWriter, r *http.Request) {
	var req CreateServiceRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := s.store.CreateService(req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Service) handleUpdateService(w http.ResponseWriter, r *http.Request, id string) {
	var req UpdateServiceRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := s.store.UpdateService(id, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) handleSwitchAccount(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		AccountID string `json:"account_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := s.store.SwitchAccount(id, body.AccountID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Service) handleRotateToken(w http.ResponseWriter, r *http.Request, id string) {
	rec, token, err := s.store.RotateToken(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service":       rec,
		"gateway_token": token,
	})
}

func (s *Service) handleGetToken(w http.ResponseWriter, r *http.Request, id string) {
	rec, payload, err := s.store.GetServiceWithSecretsByID(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	settings, _, _ := s.store.ListState()
	netInfo := s.buildNetworkInfo(r.Context(), settings)
	writeJSON(w, http.StatusOK, map[string]any{
		"service_id":    rec.ID,
		"slug":          rec.Slug,
		"gateway_token": payload.GatewayToken,
		"local_url":     netInfo.LocalBaseURL + ProxyPrefix + rec.Slug,
		"lan_url":       netInfo.EffectiveLAN + ProxyPrefix + rec.Slug,
		"require_auth":  rec.RequireAuth,
	})
}

func (s *Service) handleProbe(w http.ResponseWriter, r *http.Request, id string) {
	var body struct {
		AccountID string `json:"account_id"`
	}
	_ = decodeOptionalJSON(r, &body)
	res, err := s.ProbeService(r.Context(), id, body.AccountID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleDispatch(w http.ResponseWriter, r *http.Request, id string) {
	if s.options.Capabilities == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "跨机 Agent 配置桥接未启用")
		return
	}
	var req DispatchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Targets) == 0 {
		writeJSONError(w, http.StatusUnprocessableEntity, "请至少选择一个目标机器和 Agent")
		return
	}
	if len(req.Targets) > 64 {
		writeJSONError(w, http.StatusUnprocessableEntity, "单次最多下发到 64 个目标")
		return
	}

	rec, payload, err := s.store.GetServiceWithSecretsByID(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	settings, _, _ := s.store.ListState()
	preferredRemoteBase := strings.TrimSpace(settings.CustomBaseURL)
	if preferredRemoteBase == "" && s.options.PublicURLFn != nil {
		preferredRemoteBase = strings.TrimSpace(s.options.PublicURLFn(r.Context()))
	}
	port := s.portString()

	serverName := strings.TrimSpace(req.ServerName)
	if serverName == "" {
		serverName = rec.Slug
	}
	headers := map[string]string{}
	if rec.RequireAuth && payload.GatewayToken != "" {
		headers["Authorization"] = "Bearer " + payload.GatewayToken
	}

	out := DispatchResponse{
		ServiceID:    rec.ID,
		ServerName:   serverName,
		TotalTargets: len(req.Targets),
		Reports:      make([]DispatchReport, 0, len(req.Targets)),
	}

	// Cache resolved base URL per target machine in this batch to avoid redundant SSH shell calls.
	baseByTarget := map[string]struct {
		url        string
		targetName string
		err        error
	}{}

	for _, t := range req.Targets {
		rep := DispatchReport{TargetID: t.TargetID, Agent: t.Agent}
		cached, ok := baseByTarget[t.TargetID]
		if !ok {
			u, name, rErr := s.options.Capabilities.ResolveReachableBaseURL(r.Context(), t.TargetID, port, preferredRemoteBase)
			cached = struct {
				url        string
				targetName string
				err        error
			}{url: u, targetName: name, err: rErr}
			baseByTarget[t.TargetID] = cached
		}
		rep.TargetName = cached.targetName
		if cached.err != nil {
			rep.Message = cached.err.Error()
			out.Reports = append(out.Reports, rep)
			continue
		}
		gwURL := strings.TrimRight(cached.url, "/") + ProxyPrefix + rec.Slug
		rep.GatewayURL = gwURL
		tName, wErr := s.options.Capabilities.WriteGatewayMCP(r.Context(), t.TargetID, t.Agent, serverName, gwURL, headers, true)
		if tName != "" {
			rep.TargetName = tName
		}
		if wErr != nil {
			rep.Message = wErr.Error()
		} else {
			rep.OK = true
			rep.Message = "已下发网关配置并校验通过"
			out.SuccessCount++
		}
		out.Reports = append(out.Reports, rep)
	}
	out.OK = out.SuccessCount > 0
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) handleImport(w http.ResponseWriter, r *http.Request) {
	if s.options.Capabilities == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "跨机 Agent 配置桥接未启用")
		return
	}
	var req ImportRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	rawMCP, err := s.options.Capabilities.ReadRawMCP(r.Context(), req.TargetID, req.Agent, req.ServerName)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if strings.TrimSpace(rawMCP.URL) == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "仅支持导入 HTTP / Streamable HTTP / SSE 类型的 MCP（当前选中的是本地 stdio MCP）")
		return
	}
	accName := strings.TrimSpace(req.AccountName)
	if accName == "" {
		accName = fmt.Sprintf("来自 %s (%s)", rawMCP.TargetName, rawMCP.Agent)
	}

	var result ServiceRecord
	if strings.TrimSpace(req.AppendToService) != "" {
		existing, _, gErr := s.store.GetServiceWithSecretsByID(req.AppendToService)
		if gErr != nil {
			writeDomainError(w, gErr)
			return
		}
		overrideURL := ""
		if strings.TrimRight(rawMCP.URL, "/") != strings.TrimRight(existing.UpstreamURL, "/") {
			overrideURL = rawMCP.URL
		}
		result, err = s.store.AppendAccount(existing.ID, AccountInput{
			Name:                accName,
			Note:                "从 Agent 配置导入",
			UpstreamURLOverride: overrideURL,
			Headers:             rawMCP.Headers,
		}, false)
		if err != nil {
			writeDomainError(w, err)
			return
		}
	} else {
		slug := strings.TrimSpace(req.Slug)
		if slug == "" {
			slug = sanitizeSlugFromName(rawMCP.Name)
		}
		displayName := strings.TrimSpace(req.DisplayName)
		if displayName == "" {
			displayName = rawMCP.Name
		}
		result, err = s.store.CreateService(CreateServiceRequest{
			Slug:        slug,
			DisplayName: displayName,
			Description: fmt.Sprintf("从 %s (%s) 导入", rawMCP.TargetName, rawMCP.Agent),
			UpstreamURL: rawMCP.URL,
			Accounts: []AccountInput{{
				Name:    accName,
				Note:    "导入的初始账号",
				Headers: rawMCP.Headers,
			}},
		})
		if err != nil {
			writeDomainError(w, err)
			return
		}
	}

	replaced := false
	replaceMsg := ""
	if req.ReplaceSourceMCP {
		_, payload, pErr := s.store.GetServiceWithSecretsByID(result.ID)
		if pErr == nil {
			settings, _, _ := s.store.ListState()
			preferred := strings.TrimSpace(settings.CustomBaseURL)
			if preferred == "" && s.options.PublicURLFn != nil {
				preferred = strings.TrimSpace(s.options.PublicURLFn(r.Context()))
			}
			base, _, bErr := s.options.Capabilities.ResolveReachableBaseURL(r.Context(), req.TargetID, s.portString(), preferred)
			if bErr != nil {
				replaceMsg = bErr.Error()
			} else {
				gwURL := strings.TrimRight(base, "/") + ProxyPrefix + result.Slug
				headers := map[string]string{}
				if result.RequireAuth && payload.GatewayToken != "" {
					headers["Authorization"] = "Bearer " + payload.GatewayToken
				}
				if _, wErr := s.options.Capabilities.WriteGatewayMCP(r.Context(), req.TargetID, req.Agent, rawMCP.Name, gwURL, headers, true); wErr != nil {
					replaceMsg = wErr.Error()
				} else {
					replaced = true
					replaceMsg = "已自动将源 Agent 切换至星序 MCP 网关"
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"service":         result,
		"replaced_source": replaced,
		"replace_message": replaceMsg,
	})
}

func (s *Service) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limit := 60
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	serviceID := strings.TrimSpace(r.URL.Query().Get("service_id"))
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.store.ListLogs(limit, serviceID),
	})
}

func decodeJSON(r *http.Request, into any) error {
	if r.Body == nil {
		return errors.New("请求体为空")
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxManageBodyBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > maxManageBodyBytes {
		return errors.New("请求体过大")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("请求体为空")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("JSON 格式无效：%w", err)
	}
	return nil
}

func decodeOptionalJSON(r *http.Request, into any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxManageBodyBytes))
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, into)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := jsoncodec.MarshalWrite(w, value); err == nil {
		_, _ = w.Write([]byte{'\n'})
	}
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrInvalid):
		writeJSONError(w, http.StatusUnprocessableEntity, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}
