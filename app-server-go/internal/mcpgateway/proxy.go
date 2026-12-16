package mcpgateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxBufferedRPCBody = 4 << 20 // 4 MiB for JSON-RPC inspection & 401/429 retry
	maxErrorLogSnippet = 240
)

var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"trailers":            {},
	"transfer-encoding":   {},
	"upgrade":             {},
}

func newStreamingHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		ResponseHeaderTimeout: 90 * time.Second,
	}
	return &http.Client{Transport: transport}
}

func splitProxyPath(reqPath string) (slug string, rest string, ok bool) {
	if !strings.HasPrefix(reqPath, ProxyPrefix) {
		return "", "", false
	}
	trimmed := strings.TrimPrefix(reqPath, ProxyPrefix)
	if trimmed == "" {
		return "", "", false
	}
	parts := strings.SplitN(trimmed, "/", 2)
	slug = strings.ToLower(strings.TrimSpace(parts[0]))
	if slug == "" || !slugPattern.MatchString(slug) {
		return "", "", false
	}
	if len(parts) == 2 && parts[1] != "" {
		rest = "/" + parts[1]
	}
	return slug, rest, true
}

func extractDownstreamToken(r *http.Request) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authHeader) > 7 && strings.EqualFold(authHeader[:7], "Bearer ") {
		return strings.TrimSpace(authHeader[7:])
	}
	if key := strings.TrimSpace(r.Header.Get("X-Astrorder-MCP-Key")); key != "" {
		return key
	}
	if q := strings.TrimSpace(r.URL.Query().Get("gateway_token")); q != "" {
		return q
	}
	return ""
}

func tokenMatches(actual, expected string) bool {
	if actual == "" || expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func parseRPCMethod(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var rpc struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(body, &rpc) != nil || rpc.Method == "" {
		return ""
	}
	if rpc.Method == "tools/call" && len(rpc.Params) > 0 {
		var p struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(rpc.Params, &p) == nil && strings.TrimSpace(p.Name) != "" {
			return "tools/call:" + strings.TrimSpace(p.Name)
		}
	}
	return rpc.Method
}

func resolveClientHint(r *http.Request) string {
	if aid := strings.TrimSpace(r.Header.Get("X-Astrorder-Agent-Id")); aid != "" {
		return aid
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	ua := strings.TrimSpace(r.Header.Get("User-Agent"))
	if len(ua) > 32 {
		ua = ua[:32]
	}
	if host != "" && ua != "" {
		return host + " · " + ua
	}
	if host != "" {
		return host
	}
	return ua
}

func buildTargetURL(baseRaw, subpath string, incomingQuery url.Values, secretQuery map[string]string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", errors.New("上游 MCP 地址无效")
	}
	if strings.HasPrefix(subpath, "/__abs/") {
		u.Path = "/" + strings.TrimPrefix(subpath, "/__abs/")
	} else if subpath != "" && subpath != "/" {
		u.Path = strings.TrimRight(u.Path, "/") + subpath
	}
	q := u.Query()
	for k, vals := range incomingQuery {
		if k == "gateway_token" {
			continue
		}
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	for k, v := range secretQuery {
		if strings.TrimSpace(k) != "" && v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func collectSecretValues(sec AccountSecrets) []string {
	out := make([]string, 0, len(sec.Headers)+len(sec.QueryParams))
	for _, v := range sec.Headers {
		if len(v) >= 6 {
			out = append(out, v)
			if len(v) > 7 && strings.EqualFold(v[:7], "Bearer ") {
				trimmed := strings.TrimSpace(v[7:])
				if len(trimmed) >= 6 {
					out = append(out, trimmed)
				}
			}
		}
	}
	for _, v := range sec.QueryParams {
		if len(v) >= 6 {
			out = append(out, v)
		}
	}
	return out
}

func redactSecrets(text string, secretVals []string) string {
	out := text
	for _, s := range secretVals {
		if s != "" && strings.Contains(out, s) {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}

func copyForwardHeaders(dst, src http.Header, staticHeaders, secretHeaders map[string]string) {
	connTokens := map[string]struct{}{}
	for _, connVal := range src.Values("Connection") {
		for _, tok := range strings.Split(connVal, ",") {
			if clean := strings.ToLower(strings.TrimSpace(tok)); clean != "" {
				connTokens[clean] = struct{}{}
			}
		}
	}
	for k, vals := range src {
		lk := strings.ToLower(k)
		if _, hop := hopByHopHeaders[lk]; hop {
			continue
		}
		if _, hop := connTokens[lk]; hop {
			continue
		}
		// Never leak downstream gateway auth or browser cookies to third-party MCP servers.
		if lk == "authorization" || lk == "x-astrorder-mcp-key" || lk == "cookie" || lk == "origin" || lk == "host" {
			continue
		}
		// Let upstream transport handle decompression cleanly when proxying SSE or rewriting.
		if lk == "accept-encoding" {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
	for k, v := range staticHeaders {
		if strings.TrimSpace(k) != "" && v != "" {
			dst.Set(k, v)
		}
	}
	for k, v := range secretHeaders {
		if strings.TrimSpace(k) != "" && v != "" {
			dst.Set(k, v)
		}
	}
}

func copyResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		lk := strings.ToLower(k)
		if _, hop := hopByHopHeaders[lk]; hop {
			continue
		}
		if lk == "content-length" || lk == "content-encoding" {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func rewriteSSEEndpointData(rawData, slug string, upstreamBase *url.URL) string {
	trimmed := strings.TrimSpace(rawData)
	if trimmed == "" || upstreamBase == nil {
		return rawData
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return rawData
	}
	var resolved *url.URL
	if parsed.IsAbs() {
		// Only rewrite if pointing at the same upstream origin.
		if !strings.EqualFold(parsed.Host, upstreamBase.Host) {
			return rawData
		}
		resolved = parsed
	} else {
		resolved = upstreamBase.ResolveReference(parsed)
	}
	rewritten := ProxyPrefix + slug + "/__abs/" + strings.TrimPrefix(resolved.Path, "/")
	if resolved.RawQuery != "" {
		rewritten += "?" + resolved.RawQuery
	}
	return rewritten
}

func streamSSEResponse(w http.ResponseWriter, body io.Reader, slug string, upstreamBase *url.URL) {
	flusher, _ := w.(http.Flusher)
	reader := bufio.NewReaderSize(body, 16*1024)
	isEndpointEvent := false
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				isEndpointEvent = false
				_, _ = io.WriteString(w, line)
			} else if strings.HasPrefix(trimmed, "event:") {
				evName := strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
				isEndpointEvent = strings.EqualFold(evName, "endpoint")
				_, _ = io.WriteString(w, line)
			} else if isEndpointEvent && strings.HasPrefix(trimmed, "data:") {
				rawData := strings.TrimPrefix(trimmed, "data:")
				rewritten := rewriteSSEEndpointData(rawData, slug, upstreamBase)
				_, _ = io.WriteString(w, "data: "+rewritten+"\n")
			} else {
				_, _ = io.WriteString(w, line)
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func orderedAccountsForCall(rec ServiceRecord) []AccountMeta {
	if len(rec.Accounts) == 0 {
		return nil
	}
	out := make([]AccountMeta, 0, len(rec.Accounts))
	for _, acc := range rec.Accounts {
		if acc.ID == rec.ActiveAccountID && acc.Enabled {
			out = append(out, acc)
			break
		}
	}
	for _, acc := range rec.Accounts {
		if acc.ID == rec.ActiveAccountID || !acc.Enabled {
			continue
		}
		out = append(out, acc)
	}
	if len(out) == 0 {
		// Fall back to active account even if marked disabled only if nothing else enabled.
		for _, acc := range rec.Accounts {
			if acc.ID == rec.ActiveAccountID {
				return []AccountMeta{acc}
			}
		}
	}
	return out
}

func shouldFailoverStatus(code int) bool {
	return code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusTooManyRequests
}

// ServeProxyHTTP handles downstream MCP requests at /mcp/{slug}[/...].
func (s *Service) ServeProxyHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	slug, subpath, ok := splitProxyPath(r.URL.Path)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "未知的 MCP 网关路由")
		return
	}

	rec, vaultPayload, err := s.store.GetServiceWithSecretsBySlug(slug)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "MCP 网关服务不存在："+slug)
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "加载 MCP 网关配置失败")
		return
	}
	if !rec.Enabled {
		writeJSONError(w, http.StatusServiceUnavailable, "MCP 网关服务 "+rec.DisplayName+" 已停用")
		return
	}
	if rec.RequireAuth {
		provided := extractDownstreamToken(r)
		if !tokenMatches(provided, vaultPayload.GatewayToken) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="astrorder-mcp-gateway"`)
			writeJSONError(w, http.StatusUnauthorized, "MCP 网关认证失败：缺少或无效的网关 Token")
			return
		}
	}

	candidates := orderedAccountsForCall(rec)
	if len(candidates) == 0 {
		writeJSONError(w, http.StatusServiceUnavailable, "MCP 网关服务 "+rec.DisplayName+" 没有可用的上游账号")
		return
	}

	var bodyBytes []byte
	var bodyBuffered bool
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		limited, readErr := io.ReadAll(io.LimitReader(r.Body, maxBufferedRPCBody+1))
		if readErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取 MCP 请求体失败")
			return
		}
		if int64(len(limited)) <= maxBufferedRPCBody {
			bodyBytes = limited
			bodyBuffered = true
		} else {
			// Exceeded buffer cap; stream directly without failover retry.
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(limited), r.Body))
		}
	}

	rpcMethod := parseRPCMethod(bodyBytes)
	clientHint := resolveClientHint(r)
	started := time.Now()

	maxAttempts := 1
	if rec.AutoFailover && bodyBuffered && len(candidates) > 1 {
		maxAttempts = len(candidates)
	}

	var (
		finalResp      *http.Response
		finalAcc       AccountMeta
		finalSec       AccountSecrets
		finalBaseURL   *url.URL
		failoverUsed   bool
		failoverDetail string
		lastErr        error
	)

	for attempt := 0; attempt < maxAttempts; attempt++ {
		acc := candidates[attempt]
		sec := vaultPayload.AccountSecrets[acc.ID]
		upstreamBase := rec.UpstreamURL
		if strings.TrimSpace(acc.UpstreamURLOverride) != "" {
			upstreamBase = acc.UpstreamURLOverride
		}
		targetStr, uErr := buildTargetURL(upstreamBase, subpath, r.URL.Query(), sec.QueryParams)
		if uErr != nil {
			lastErr = uErr
			continue
		}
		parsedBase, _ := url.Parse(upstreamBase)

		var reqBody io.Reader
		if bodyBuffered {
			if len(bodyBytes) > 0 {
				reqBody = bytes.NewReader(bodyBytes)
			}
		} else if r.Body != nil {
			reqBody = r.Body
		}
		upReq, reqErr := http.NewRequestWithContext(r.Context(), r.Method, targetStr, reqBody)
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		copyForwardHeaders(upReq.Header, r.Header, rec.StaticHeaders, sec.Headers)

		resp, doErr := s.httpClient.Do(upReq)
		if doErr != nil {
			lastErr = doErr
			if attempt+1 < maxAttempts {
				failoverUsed = true
				failoverDetail = fmt.Sprintf("%s (连接失败) → %s", acc.Name, candidates[attempt+1].Name)
				continue
			}
			break
		}

		if shouldFailoverStatus(resp.StatusCode) && attempt+1 < maxAttempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			failoverUsed = true
			failoverDetail = fmt.Sprintf("%s (HTTP %d) → %s", acc.Name, resp.StatusCode, candidates[attempt+1].Name)
			continue
		}

		finalResp = resp
		finalAcc = acc
		finalSec = sec
		finalBaseURL = parsedBase
		break
	}

	latencyMS := time.Since(started).Milliseconds()
	if finalResp == nil {
		errMsg := "连接上游 MCP 失败"
		if lastErr != nil {
			errMsg = redactSecrets(lastErr.Error(), collectSecretValues(finalSec))
			if len(errMsg) > maxErrorLogSnippet {
				errMsg = errMsg[:maxErrorLogSnippet]
			}
		}
		acc := candidates[0]
		s.store.RecordCallStats(rec.ID, acc.ID, "", http.StatusBadGateway, latencyMS, errMsg)
		s.store.AppendLog(CallLogEntry{
			ServiceID:      rec.ID,
			ServiceSlug:    rec.Slug,
			AccountID:      acc.ID,
			AccountName:    acc.Name,
			Method:         r.Method,
			RPCMethod:      rpcMethod,
			ClientHint:     clientHint,
			StatusCode:     http.StatusBadGateway,
			LatencyMS:      latencyMS,
			Failover:       failoverUsed,
			FailoverDetail: failoverDetail,
			Error:          errMsg,
		})
		writeJSONError(w, http.StatusBadGateway, "上游 MCP 服务不可达："+errMsg)
		return
	}
	defer finalResp.Body.Close()

	promotedID := ""
	if failoverUsed && finalResp.StatusCode < 400 && finalAcc.ID != rec.ActiveAccountID {
		promotedID = finalAcc.ID
	}

	copyResponseHeaders(w.Header(), finalResp.Header)
	w.Header().Set("X-Astrorder-MCP-Account", finalAcc.Name)
	if failoverUsed {
		w.Header().Set("X-Astrorder-MCP-Failover", "1")
	}

	ct := strings.ToLower(finalResp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(finalResp.StatusCode)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		s.store.RecordCallStats(rec.ID, finalAcc.ID, promotedID, finalResp.StatusCode, latencyMS, "")
		s.store.AppendLog(CallLogEntry{
			ServiceID:      rec.ID,
			ServiceSlug:    rec.Slug,
			AccountID:      finalAcc.ID,
			AccountName:    finalAcc.Name,
			Method:         r.Method,
			RPCMethod:      rpcMethod,
			ClientHint:     clientHint,
			StatusCode:     finalResp.StatusCode,
			LatencyMS:      latencyMS,
			Failover:       failoverUsed,
			FailoverDetail: failoverDetail,
		})
		streamSSEResponse(w, finalResp.Body, rec.Slug, finalBaseURL)
		return
	}

	var errSummary string
	if finalResp.StatusCode >= 400 {
		rawErr, _ := io.ReadAll(io.LimitReader(finalResp.Body, 1<<20))
		redacted := redactSecrets(string(rawErr), collectSecretValues(finalSec))
		errSummary = strings.TrimSpace(redacted)
		if len(errSummary) > maxErrorLogSnippet {
			errSummary = errSummary[:maxErrorLogSnippet]
		}
		w.WriteHeader(finalResp.StatusCode)
		_, _ = io.WriteString(w, redacted)
	} else {
		w.WriteHeader(finalResp.StatusCode)
		_, _ = io.Copy(w, finalResp.Body)
	}

	s.store.RecordCallStats(rec.ID, finalAcc.ID, promotedID, finalResp.StatusCode, latencyMS, errSummary)
	s.store.AppendLog(CallLogEntry{
		ServiceID:      rec.ID,
		ServiceSlug:    rec.Slug,
		AccountID:      finalAcc.ID,
		AccountName:    finalAcc.Name,
		Method:         r.Method,
		RPCMethod:      rpcMethod,
		ClientHint:     clientHint,
		StatusCode:     finalResp.StatusCode,
		LatencyMS:      latencyMS,
		Failover:       failoverUsed,
		FailoverDetail: failoverDetail,
		Error:          errSummary,
	})
}

func extractFirstJSONRPCMessage(contentType string, raw []byte) []byte {
	ct := strings.ToLower(contentType)
	if !strings.Contains(ct, "text/event-stream") {
		return bytes.TrimSpace(raw)
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 16*1024), 2<<20)
	var dataLines []string
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			if len(dataLines) > 0 {
				joined := strings.TrimSpace(strings.Join(dataLines, "\n"))
				if strings.HasPrefix(joined, "{") {
					return []byte(joined)
				}
				dataLines = nil
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if len(dataLines) > 0 {
		return []byte(strings.TrimSpace(strings.Join(dataLines, "\n")))
	}
	return nil
}

// ProbeService runs a real MCP initialize + tools/list handshake against a specific (or active) account.
func (s *Service) ProbeService(ctx context.Context, serviceID, accountID string) (*ProbeResult, error) {
	rec, vaultPayload, err := s.store.GetServiceWithSecretsByID(serviceID)
	if err != nil {
		return nil, err
	}
	targetAccID := strings.TrimSpace(accountID)
	if targetAccID == "" {
		targetAccID = rec.ActiveAccountID
	}
	var acc *AccountMeta
	for i := range rec.Accounts {
		if rec.Accounts[i].ID == targetAccID {
			a := rec.Accounts[i]
			acc = &a
			break
		}
	}
	if acc == nil && len(rec.Accounts) > 0 {
		a := rec.Accounts[0]
		acc = &a
	}
	if acc == nil {
		return &ProbeResult{OK: false, Message: "该 MCP 服务尚未配置任何账号"}, nil
	}

	sec := vaultPayload.AccountSecrets[acc.ID]
	secretVals := collectSecretValues(sec)
	upstreamBase := rec.UpstreamURL
	if strings.TrimSpace(acc.UpstreamURLOverride) != "" {
		upstreamBase = acc.UpstreamURLOverride
	}
	targetStr, uErr := buildTargetURL(upstreamBase, "", nil, sec.QueryParams)
	if uErr != nil {
		return &ProbeResult{OK: false, AccountID: acc.ID, AccountName: acc.Name, Message: uErr.Error()}, nil
	}

	probeCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	started := time.Now()

	initPayload := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"astrorder-mcp-gateway","version":"1.0.0"}}}`
	initReq, err := http.NewRequestWithContext(probeCtx, http.MethodPost, targetStr, strings.NewReader(initPayload))
	if err != nil {
		return &ProbeResult{OK: false, AccountID: acc.ID, AccountName: acc.Name, Message: err.Error()}, nil
	}
	initReq.Header.Set("Content-Type", "application/json")
	initReq.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range rec.StaticHeaders {
		initReq.Header.Set(k, v)
	}
	for k, v := range sec.Headers {
		initReq.Header.Set(k, v)
	}

	initResp, err := s.httpClient.Do(initReq)
	if err != nil {
		return &ProbeResult{
			OK:          false,
			AccountID:   acc.ID,
			AccountName: acc.Name,
			LatencyMS:   time.Since(started).Milliseconds(),
			Message:     "连接失败：" + redactSecrets(err.Error(), secretVals),
		}, nil
	}
	initBody, _ := io.ReadAll(io.LimitReader(initResp.Body, 512<<10))
	_ = initResp.Body.Close()

	// Legacy GET-only SSE fallback if POST returned 405 Method Not Allowed.
	if initResp.StatusCode == http.StatusMethodNotAllowed {
		sseReq, sErr := http.NewRequestWithContext(probeCtx, http.MethodGet, targetStr, nil)
		if sErr == nil {
			sseReq.Header.Set("Accept", "text/event-stream")
			for k, v := range rec.StaticHeaders {
				sseReq.Header.Set(k, v)
			}
			for k, v := range sec.Headers {
				sseReq.Header.Set(k, v)
			}
			sseResp, sseErr := s.httpClient.Do(sseReq)
			if sseErr == nil {
				code := sseResp.StatusCode
				ct := sseResp.Header.Get("Content-Type")
				_ = sseResp.Body.Close()
				latency := time.Since(started).Milliseconds()
				if code >= 200 && code < 300 {
					return &ProbeResult{
						OK:          true,
						AccountID:   acc.ID,
						AccountName: acc.Name,
						StatusCode:  code,
						LatencyMS:   latency,
						Tools:       []string{},
						Message:     fmt.Sprintf("SSE 端点连通正常 (%s)", ct),
					}, nil
				}
			}
		}
	}

	latency := time.Since(started).Milliseconds()
	if initResp.StatusCode < 200 || initResp.StatusCode >= 300 {
		snippet := redactSecrets(strings.TrimSpace(string(initBody)), secretVals)
		if len(snippet) > 160 {
			snippet = snippet[:160] + "…"
		}
		msg := fmt.Sprintf("上游返回 HTTP %d", initResp.StatusCode)
		if snippet != "" {
			msg += "：" + snippet
		}
		return &ProbeResult{
			OK:          false,
			AccountID:   acc.ID,
			AccountName: acc.Name,
			StatusCode:  initResp.StatusCode,
			LatencyMS:   latency,
			Tools:       []string{},
			Message:     msg,
		}, nil
	}

	res := &ProbeResult{
		OK:          true,
		AccountID:   acc.ID,
		AccountName: acc.Name,
		StatusCode:  initResp.StatusCode,
		LatencyMS:   latency,
		Tools:       []string{},
		Message:     "MCP 握手成功",
	}

	msgBytes := extractFirstJSONRPCMessage(initResp.Header.Get("Content-Type"), initBody)
	if len(msgBytes) > 0 {
		var parsed struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
				ServerInfo      struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"serverInfo"`
			} `json:"result"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(msgBytes, &parsed) == nil {
			if parsed.Error != nil {
				res.OK = false
				res.Message = fmt.Sprintf("MCP 错误 (%d)：%s", parsed.Error.Code, redactSecrets(parsed.Error.Message, secretVals))
				return res, nil
			}
			res.ProtocolVersion = parsed.Result.ProtocolVersion
			res.ServerName = parsed.Result.ServerInfo.Name
			res.ServerVersion = parsed.Result.ServerInfo.Version
		}
	}

	// Best-effort tools/list discovery using the negotiated session ID.
	sessionID := strings.TrimSpace(initResp.Header.Get("Mcp-Session-Id"))
	sendJSONRPC := func(payload string) (*http.Response, []byte, error) {
		rq, err := http.NewRequestWithContext(probeCtx, http.MethodPost, targetStr, strings.NewReader(payload))
		if err != nil {
			return nil, nil, err
		}
		rq.Header.Set("Content-Type", "application/json")
		rq.Header.Set("Accept", "application/json, text/event-stream")
		if sessionID != "" {
			rq.Header.Set("Mcp-Session-Id", sessionID)
		}
		if res.ProtocolVersion != "" {
			rq.Header.Set("MCP-Protocol-Version", res.ProtocolVersion)
		}
		for k, v := range rec.StaticHeaders {
			rq.Header.Set(k, v)
		}
		for k, v := range sec.Headers {
			rq.Header.Set(k, v)
		}
		rp, err := s.httpClient.Do(rq)
		if err != nil {
			return nil, nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(rp.Body, 512<<10))
		_ = rp.Body.Close()
		return rp, b, nil
	}

	_, _, _ = sendJSONRPC(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`)
	if listResp, listBody, listErr := sendJSONRPC(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`); listErr == nil && listResp.StatusCode >= 200 && listResp.StatusCode < 300 {
		listMsg := extractFirstJSONRPCMessage(listResp.Header.Get("Content-Type"), listBody)
		var toolsParsed struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if json.Unmarshal(listMsg, &toolsParsed) == nil {
			names := make([]string, 0, len(toolsParsed.Result.Tools))
			for _, t := range toolsParsed.Result.Tools {
				if strings.TrimSpace(t.Name) != "" {
					names = append(names, strings.TrimSpace(t.Name))
				}
			}
			res.Tools = names
			res.ToolsCount = len(names)
		}
	}

	res.LatencyMS = time.Since(started).Milliseconds()
	if res.ToolsCount > 0 {
		res.Message = fmt.Sprintf("连通正常 · 发现 %d 个工具", res.ToolsCount)
	} else if res.ServerName != "" {
		res.Message = fmt.Sprintf("连通正常 · %s", res.ServerName)
	}
	return res, nil
}
