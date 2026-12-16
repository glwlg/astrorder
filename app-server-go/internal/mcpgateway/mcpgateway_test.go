package mcpgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"astrorder.dev/app-server/internal/auth"
)

type allowAllAuth struct{}

func (allowAllAuth) AuthorizeBrowser(*http.Request) *auth.Error { return nil }

type mockCapBridge struct {
	mu      sync.Mutex
	raws    map[string]*RawAgentMCP
	bases   map[string]string
	written []struct {
		TargetID string
		Agent    string
		Name     string
		URL      string
		Headers  map[string]string
		Enabled  bool
	}
}

func (m *mockCapBridge) ReadRawMCP(_ context.Context, targetID, agent, name string) (*RawAgentMCP, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if item, ok := m.raws[targetID+"|"+agent+"|"+name]; ok {
		return item, nil
	}
	return nil, ErrNotFound
}

func (m *mockCapBridge) ResolveReachableBaseURL(_ context.Context, targetID, port, preferred string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if targetID == "local" {
		return "http://127.0.0.1:" + port, "本机", nil
	}
	if preferred != "" {
		return preferred, "远端-" + targetID, nil
	}
	if base, ok := m.bases[targetID]; ok {
		return base, "远端-" + targetID, nil
	}
	return "http://192.168.1.50:" + port, "远端-" + targetID, nil
}

func (m *mockCapBridge) WriteGatewayMCP(_ context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := map[string]string{}
	for k, v := range headers {
		cp[k] = v
	}
	m.written = append(m.written, struct {
		TargetID string
		Agent    string
		Name     string
		URL      string
		Headers  map[string]string
		Enabled  bool
	}{TargetID: targetID, Agent: agent, Name: name, URL: gatewayURL, Headers: cp, Enabled: enabled})
	return "节点-" + targetID, nil
}

func doReq(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var rBody io.Reader
	if body != "" {
		rBody = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rBody)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestMCPGatewayHotSwitchFailoverSSEProbeImportAndDispatch(t *testing.T) {
	// Mock upstream MCP server supporting Streamable HTTP, 429 failover, SSE endpoint rewrite, and initialize/tools/list.
	var mu sync.Mutex
	var seenKeys []string
	var seenAuthHeaders []string
	var seenPaths []string
	force429ForKeyA := false

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Goog-Api-Key")
		mu.Lock()
		seenKeys = append(seenKeys, key)
		seenAuthHeaders = append(seenAuthHeaders, r.Header.Get("Authorization"))
		seenPaths = append(seenPaths, r.URL.Path+"?"+r.URL.RawQuery)
		rateLimited := force429ForKeyA && key == "AQ.secret-account-A"
		mu.Unlock()

		if rateLimited {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "quota exhausted for AQ.secret-account-A")
			return
		}
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "event: endpoint\ndata: /legacy/messages?sessionId=s42\n\n")
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var rpc struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.Unmarshal(raw, &rpc)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "sess-up-99")
		switch rpc.Method {
		case "initialize":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26","serverInfo":{"name":"stitch-mock","version":"1.2.0"}}}`)
		case "tools/list":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"create_project"},{"name":"generate_screen_from_text"}]}}`)
		default:
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":3,"result":{"used_key_tail":"`+key[len(key)-1:]+`","path":"`+r.URL.Path+`"}}`)
		}
	}))
	defer upstream.Close()

	dataDir := t.TempDir()
	capBridge := &mockCapBridge{
		raws: map[string]*RawAgentMCP{
			"ssh:dev|antigravity|stitch": {
				TargetID:   "ssh:dev",
				TargetName: "Dev-Linux",
				Agent:      "antigravity",
				Name:       "stitch",
				Transport:  "sse/http",
				URL:        upstream.URL + "/mcp",
				Headers:    map[string]string{"X-Goog-Api-Key": "AQ.imported-from-dev"},
				Enabled:    true,
			},
		},
	}

	svc := NewService(Options{
		DataDir:      dataDir,
		Authorizer:   allowAllAuth{},
		ListenAddr:   "0.0.0.0:30001",
		Port:         "30001",
		Capabilities: capBridge,
		HTTPClient:   upstream.Client(),
	})

	// 1. Create a managed MCP gateway service with 2 accounts + auto_failover=true.
	autoFailover := true
	createBody, _ := json.Marshal(CreateServiceRequest{
		Slug:         "stitch",
		DisplayName:  "Google Stitch",
		UpstreamURL:  upstream.URL + "/mcp",
		AutoFailover: &autoFailover,
		Accounts: []AccountInput{
			{Name: "主账号", Headers: map[string]string{"X-Goog-Api-Key": "AQ.secret-account-A"}},
			{Name: "备用账号", Headers: map[string]string{"X-Goog-Api-Key": "AQ.secret-account-B"}},
		},
	})
	rec := doReq(t, svc, http.MethodPost, BasePath+"/services", string(createBody), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create failed: %d %s", rec.Code, rec.Body.String())
	}
	var created ServiceRecord
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Accounts) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(created.Accounts))
	}
	// Verify raw secrets never appear in index.json or API response.
	if strings.Contains(rec.Body.String(), "AQ.secret-account-A") {
		t.Fatalf("raw upstream secret leaked in REST response: %s", rec.Body.String())
	}
	indexBytes, err := os.ReadFile(filepath.Join(dataDir, "mcp-gateway", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(indexBytes, []byte("AQ.secret-account-A")) || bytes.Contains(indexBytes, []byte("ao_mcp_")) {
		t.Fatalf("secrets leaked into plaintext index.json!")
	}

	// Reveal downstream gateway token via authenticated browser endpoint.
	tokRec := doReq(t, svc, http.MethodGet, BasePath+"/services/"+created.ID+"/token", "", nil)
	if tokRec.Code != http.StatusOK {
		t.Fatalf("get token failed: %d %s", tokRec.Code, tokRec.Body.String())
	}
	var tokResp struct {
		GatewayToken string `json:"gateway_token"`
	}
	_ = json.Unmarshal(tokRec.Body.Bytes(), &tokResp)
	if !strings.HasPrefix(tokResp.GatewayToken, "ao_mcp_") {
		t.Fatalf("unexpected gateway token: %q", tokResp.GatewayToken)
	}

	// 2. Reject missing/invalid downstream gateway token.
	unauth := doReq(t, svc, http.MethodPost, "/mcp/stitch", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", unauth.Code)
	}

	// 3. Call with valid downstream token -> routes using Account A, strips downstream Authorization header.
	okCall := doReq(t, svc, http.MethodPost, "/mcp/stitch", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_project"}}`, map[string]string{
		"Authorization": "Bearer " + tokResp.GatewayToken,
	})
	if okCall.Code != http.StatusOK {
		t.Fatalf("proxy call failed: %d %s", okCall.Code, okCall.Body.String())
	}
	if okCall.Header().Get("Mcp-Session-Id") != "sess-up-99" {
		t.Fatalf("Mcp-Session-Id was not forwarded: %q", okCall.Header().Get("Mcp-Session-Id"))
	}
	if !strings.Contains(okCall.Body.String(), `"used_key_tail":"A"`) {
		t.Fatalf("expected account A, got %s", okCall.Body.String())
	}
	mu.Lock()
	if seenAuthHeaders[len(seenAuthHeaders)-1] != "" {
		t.Fatalf("downstream gateway Authorization header leaked upstream: %q", seenAuthHeaders[len(seenAuthHeaders)-1])
	}
	mu.Unlock()

	// 4. Instant hot-switch to Account B -> next call uses Account B immediately with same gateway token!
	swRec := doReq(t, svc, http.MethodPost, BasePath+"/services/"+created.ID+"/switch-account", `{"account_id":"`+created.Accounts[1].ID+`"}`, nil)
	if swRec.Code != http.StatusOK {
		t.Fatalf("switch-account failed: %d %s", swRec.Code, swRec.Body.String())
	}
	callB := doReq(t, svc, http.MethodPost, "/mcp/stitch", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_project"}}`, map[string]string{
		"Authorization": "Bearer " + tokResp.GatewayToken,
	})
	if !strings.Contains(callB.Body.String(), `"used_key_tail":"B"`) {
		t.Fatalf("expected account B after hot-switch, got %s", callB.Body.String())
	}

	// 5. Switch back to A, simulate 429 on A -> auto-failover retries with B, succeeds, and promotes B!
	_ = doReq(t, svc, http.MethodPost, BasePath+"/services/"+created.ID+"/switch-account", `{"account_id":"`+created.Accounts[0].ID+`"}`, nil)
	mu.Lock()
	force429ForKeyA = true
	mu.Unlock()
	failoverCall := doReq(t, svc, http.MethodPost, "/mcp/stitch", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"generate_screen_from_text"}}`, map[string]string{
		"Authorization": "Bearer " + tokResp.GatewayToken,
	})
	if failoverCall.Code != http.StatusOK || !strings.Contains(failoverCall.Body.String(), `"used_key_tail":"B"`) {
		t.Fatalf("auto-failover failed: code=%d body=%s", failoverCall.Code, failoverCall.Body.String())
	}
	if failoverCall.Header().Get("X-Astrorder-MCP-Failover") != "1" {
		t.Fatalf("missing X-Astrorder-MCP-Failover header")
	}
	// Verify Account B was promoted to ActiveAccountID.
	getRec := doReq(t, svc, http.MethodGet, BasePath+"/services/"+created.ID, "", nil)
	var afterFailover ServiceRecord
	_ = json.Unmarshal(getRec.Body.Bytes(), &afterFailover)
	if afterFailover.ActiveAccountID != created.Accounts[1].ID {
		t.Fatalf("expected Account B promoted to active, got %s", afterFailover.ActiveAccountID)
	}

	// 6. Legacy SSE endpoint rewriting + /__abs/ follow-up POST.
	sseRec := doReq(t, svc, http.MethodGet, "/mcp/stitch", "", map[string]string{
		"Authorization": "Bearer " + tokResp.GatewayToken,
		"Accept":        "text/event-stream",
	})
	if sseRec.Code != http.StatusOK {
		t.Fatalf("SSE failed: %d", sseRec.Code)
	}
	if !strings.Contains(sseRec.Body.String(), "data: /mcp/stitch/__abs/legacy/messages?sessionId=s42") {
		t.Fatalf("SSE endpoint was not rewritten cleanly: %q", sseRec.Body.String())
	}
	absPost := doReq(t, svc, http.MethodPost, "/mcp/stitch/__abs/legacy/messages?sessionId=s42", `{"jsonrpc":"2.0","id":3,"method":"ping"}`, map[string]string{
		"Authorization": "Bearer " + tokResp.GatewayToken,
	})
	if absPost.Code != http.StatusOK || !strings.Contains(absPost.Body.String(), `"/legacy/messages"`) {
		t.Fatalf("SSE /__abs/ follow-up post failed: %d %s", absPost.Code, absPost.Body.String())
	}

	// 7. Live MCP Probe (initialize + tools/list).
	probeRec := doReq(t, svc, http.MethodPost, BasePath+"/services/"+created.ID+"/probe", `{"account_id":"`+created.Accounts[1].ID+`"}`, nil)
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe failed: %d %s", probeRec.Code, probeRec.Body.String())
	}
	var probe ProbeResult
	_ = json.Unmarshal(probeRec.Body.Bytes(), &probe)
	if !probe.OK || probe.ToolsCount != 2 || probe.ServerName != "stitch-mock" {
		t.Fatalf("unexpected probe result: %+v", probe)
	}

	// 8. Multi-machine batch dispatch (local + remote SSH).
	dispBody, _ := json.Marshal(DispatchRequest{
		ServerName: "stitch",
		Targets: []DispatchTarget{
			{TargetID: "local", Agent: "antigravity"},
			{TargetID: "ssh:dev", Agent: "codex"},
		},
	})
	dispRec := doReq(t, svc, http.MethodPost, BasePath+"/services/"+created.ID+"/dispatch", string(dispBody), nil)
	if dispRec.Code != http.StatusOK {
		t.Fatalf("dispatch failed: %d %s", dispRec.Code, dispRec.Body.String())
	}
	var disp DispatchResponse
	_ = json.Unmarshal(dispRec.Body.Bytes(), &disp)
	if !disp.OK || disp.SuccessCount != 2 || len(capBridge.written) != 2 {
		t.Fatalf("unexpected dispatch result: %+v written=%d", disp, len(capBridge.written))
	}
	if capBridge.written[0].URL != "http://127.0.0.1:30001/mcp/stitch" || capBridge.written[1].URL != "http://192.168.1.50:30001/mcp/stitch" {
		t.Fatalf("unexpected resolved URLs: %+v", capBridge.written)
	}
	if capBridge.written[0].Headers["Authorization"] != "Bearer "+tokResp.GatewayToken {
		t.Fatalf("dispatch did not write gateway token header")
	}

	// 9. Import from existing Agent (append as 3rd account + replace source MCP).
	impBody, _ := json.Marshal(ImportRequest{
		TargetID:         "ssh:dev",
		Agent:            "antigravity",
		ServerName:       "stitch",
		AccountName:      "Dev 机器导入账号",
		AppendToService:  created.ID,
		ReplaceSourceMCP: true,
	})
	impRec := doReq(t, svc, http.MethodPost, BasePath+"/import", string(impBody), nil)
	if impRec.Code != http.StatusOK {
		t.Fatalf("import failed: %d %s", impRec.Code, impRec.Body.String())
	}
	var impResp struct {
		Service        ServiceRecord `json:"service"`
		ReplacedSource bool          `json:"replaced_source"`
	}
	_ = json.Unmarshal(impRec.Body.Bytes(), &impResp)
	if len(impResp.Service.Accounts) != 3 || !impResp.ReplacedSource {
		t.Fatalf("unexpected import result: %+v", impResp)
	}

	// 10. Reject self-loop upstream URL.
	loopRec := doReq(t, svc, http.MethodPost, BasePath+"/services", `{"slug":"loop","display_name":"Loop","upstream_url":"http://127.0.0.1:30001/mcp/loop"}`, nil)
	if loopRec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for self-loop, got %d %s", loopRec.Code, loopRec.Body.String())
	}
}
