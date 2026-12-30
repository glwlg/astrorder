package pluginhost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestManifestMCPServersValidationAndNormalization(t *testing.T) {
	t.Run("valid schema MCP plugin auto-defaults test_endpoint", func(t *testing.T) {
		raw := []byte(`{
			"schema_version": 1,
			"id": "demo-docs",
			"name": "Demo Docs",
			"version": "1.0.0",
			"backend": {"type": "none"},
			"settings": {
				"mode": "schema",
				"schema": [
					{"key": "mcp_url", "label": "URL", "type": "string", "required": true},
					{"key": "api_token", "label": "Token", "type": "secret", "required": true}
				]
			},
			"contributes": {
				"mcp_servers": [
					{
						"slug": " Demo-Docs ",
						"display_name": " Demo Docs MCP ",
						"url": "${mcp_url}",
						"headers": {"Authorization": "Bearer ${api_token}"},
						"agents": ["Antigravity", "CODEX", "codex"]
					}
				]
			}
		}`)
		m, err := ParseManifest(raw)
		if err != nil {
			t.Fatalf("ParseManifest failed: %v", err)
		}
		if m.Settings.TestEndpoint != "_mcp/test" {
			t.Fatalf("expected default test_endpoint _mcp/test, got %q", m.Settings.TestEndpoint)
		}
		if len(m.Contributes.MCPServers) != 1 {
			t.Fatalf("expected 1 mcp server, got %d", len(m.Contributes.MCPServers))
		}
		ms := m.Contributes.MCPServers[0]
		if ms.Slug != "demo-docs" {
			t.Fatalf("expected normalized slug demo-docs, got %q", ms.Slug)
		}
		if len(ms.Agents) != 2 || ms.Agents[0] != "antigravity" || ms.Agents[1] != "codex" {
			t.Fatalf("unexpected normalized agents: %v", ms.Agents)
		}
	})

	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "invalid slug",
			raw:  `{"schema_version":1,"id":"p1","name":"P1","version":"1.0.0","backend":{"type":"none"},"contributes":{"mcp_servers":[{"slug":"bad/slug","url":"http://127.0.0.1:8080/mcp"}]}}`,
		},
		{
			name: "duplicate slug",
			raw:  `{"schema_version":1,"id":"p1","name":"P1","version":"1.0.0","backend":{"type":"none"},"contributes":{"mcp_servers":[{"slug":"dup","url":"http://127.0.0.1:8080/mcp"},{"slug":"dup","url":"http://127.0.0.1:8081/mcp"}]}}`,
		},
		{
			name: "invalid non-http url",
			raw:  `{"schema_version":1,"id":"p1","name":"P1","version":"1.0.0","backend":{"type":"none"},"contributes":{"mcp_servers":[{"slug":"docs","url":"file:///etc/passwd"}]}}`,
		},
		{
			name: "header injection rejected",
			raw:  `{"schema_version":1,"id":"p1","name":"P1","version":"1.0.0","backend":{"type":"none"},"contributes":{"mcp_servers":[{"slug":"docs","url":"http://127.0.0.1:8080/mcp","headers":{"X-Test":"a\r\nb"}}]}}`,
		},
		{
			name: "unsupported agent rejected",
			raw:  `{"schema_version":1,"id":"p1","name":"P1","version":"1.0.0","backend":{"type":"none"},"contributes":{"mcp_servers":[{"slug":"docs","url":"http://127.0.0.1:8080/mcp","agents":["unknown-agent"]}]}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseManifest([]byte(tc.raw)); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

func TestExternalMCPServerLifecycleResolutionAndProbe(t *testing.T) {
	t.Setenv("LEAKED_HOST_TOKEN", "must-never-be-resolved")

	st := newTestStore(t)
	mgr := NewManager(Options{
		Store:      st,
		Authorizer: stubAuthorizer{expectedToken: testBrowserToken},
		PluginsDir: filepath.Join(t.TempDir(), "plugins"),
	})
	defer mgr.Close()

	var mcpChangedCalls atomic.Int32
	mgr.SetOnMCPChanged(func() {
		mcpChangedCalls.Add(1)
	})

	// Spin up a local mock MCP Streamable-HTTP server supporting initialize.
	var lastAuth atomic.Value
	mockMCP := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		lastAuth.Store(auth)
		if auth != "Bearer secret-token-123" && auth != "Bearer draft-token-456" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		if r.URL.Path == "/sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"serverInfo\":{\"name\":\"mock-sse-mcp\",\"version\":\"2.1.0\"}}}\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"serverInfo":{"name":"mock-docs-mcp","version":"1.2.3"}}}`))
	}))
	defer mockMCP.Close()

	// Create an external plugin directory declaring contributes.mcp_servers WITHOUT listing permissions,
	// to verify effectiveRequiredPermissions forces network:outbound + agent:capabilities.
	srcDir := t.TempDir()
	manifestJSON := `{
		"schema_version": 1,
		"id": "ext-docs",
		"name": "External Docs",
		"version": "1.0.0",
		"backend": {"type": "none"},
		"settings": {
			"mode": "schema",
			"schema": [
				{"key": "mcp_url", "label": "MCP URL", "type": "string", "required": true, "default_value": "` + mockMCP.URL + `"},
				{"key": "token", "label": "Token", "type": "secret", "required": true},
				{"key": "optional_hdr", "label": "Optional Header", "type": "string", "required": false}
			]
		},
		"contributes": {
			"mcp_servers": [
				{
					"slug": "ext-docs",
					"display_name": "External Docs MCP",
					"description": "Read-write redacted docs",
					"url": "${mcp_url}",
					"headers": {
						"Authorization": "Bearer ${token}",
						"X-Env-Attempt": "${LEAKED_HOST_TOKEN}",
						"X-Optional": "${optional_hdr}"
					}
				}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(srcDir, "plugin.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatalf("write plugin.json: %v", err)
	}

	ctx := context.Background()
	view, err := mgr.InstallFromDir(ctx, srcDir)
	if err != nil {
		t.Fatalf("InstallFromDir failed: %v", err)
	}
	if view.Settings.TestEndpoint != "_mcp/test" {
		t.Fatalf("expected auto test_endpoint _mcp/test, got %q", view.Settings.TestEndpoint)
	}

	// Probe BEFORE enabling, passing unsaved draft secret.
	probeBody, _ := json.Marshal(map[string]any{
		"values":  map[string]any{"mcp_url": mockMCP.URL + "/sse"},
		"secrets": map[string]string{"token": "draft-token-456"},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ext/ext-docs/_mcp/test", bytes.NewReader(probeBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testBrowserToken)
	rec := httptest.NewRecorder()
	mgr.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("probe expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var probeResp struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeResp); err != nil {
		t.Fatalf("decode probe resp: %v", err)
	}
	if !probeResp.OK || !strings.Contains(probeResp.Message, "mock-sse-mcp") {
		t.Fatalf("unexpected probe response: %+v", probeResp)
	}

	// Enabling without granting required permissions must fail with ErrPermissionGrantRequired
	// requesting BOTH network:outbound and agent:capabilities.
	_, pending, err := mgr.SetEnabled(ctx, "ext-docs", true, nil)
	if !errors.Is(err, ErrPermissionGrantRequired) {
		t.Fatalf("expected ErrPermissionGrantRequired, got %v", err)
	}
	if !hasPermission(pending, PermNetworkOutbound) || !hasPermission(pending, PermAgentCapabilities) {
		t.Fatalf("expected network:outbound + agent:capabilities in pending, got %v", pending)
	}

	// Grant permissions and enable.
	if _, _, err := mgr.SetEnabled(ctx, "ext-docs", true, pending); err != nil {
		t.Fatalf("SetEnabled with grant failed: %v", err)
	}

	// Before setting required token secret, entry is returned with Configured=false and MissingFields=["token"].
	entries := mgr.ListEnabledMCPServers(ctx)
	if len(entries) != 1 {
		t.Fatalf("expected 1 enabled mcp entry, got %d", len(entries))
	}
	if entries[0].Configured {
		t.Fatalf("expected Configured=false before token is set")
	}
	if len(entries[0].MissingFields) != 1 || entries[0].MissingFields[0] != "token" {
		t.Fatalf("expected missing [token], got %v", entries[0].MissingFields)
	}
	if _, leaked := entries[0].Headers["X-Env-Attempt"]; leaked {
		t.Fatalf("host env var must NEVER be resolved into plugin MCP headers")
	}

	// Save secret via UpdateConfig; verify callback fires and entry becomes Configured=true.
	beforeCalls := mcpChangedCalls.Load()
	if _, err := mgr.UpdateConfig(ctx, "ext-docs", map[string]any{"mcp_url": mockMCP.URL}, map[string]string{"token": "secret-token-123"}); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for mcpChangedCalls.Load() <= beforeCalls && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if mcpChangedCalls.Load() <= beforeCalls {
		t.Fatalf("expected UpdateConfig to trigger OnMCPChanged callback")
	}

	entries = mgr.ListEnabledMCPServers(ctx)
	if len(entries) != 1 || !entries[0].Configured {
		t.Fatalf("expected 1 configured entry, got %+v", entries)
	}
	if entries[0].UpstreamURL != mockMCP.URL {
		t.Fatalf("expected url %q, got %q", mockMCP.URL, entries[0].UpstreamURL)
	}
	if entries[0].Headers["Authorization"] != "Bearer secret-token-123" {
		t.Fatalf("unexpected Authorization header: %q", entries[0].Headers["Authorization"])
	}
	if _, hasOpt := entries[0].Headers["X-Optional"]; hasOpt {
		t.Fatalf("unset optional header should be omitted")
	}
	if _, leaked := entries[0].Headers["X-Env-Attempt"]; leaked {
		t.Fatalf("host env var leaked into headers")
	}

	// Probe using saved secret (empty body) should hit JSON MCP endpoint and succeed.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/ext/ext-docs/_mcp/test", bytes.NewReader([]byte(`{}`)))
	req2.Header.Set("Authorization", "Bearer "+testBrowserToken)
	rec2 := httptest.NewRecorder()
	mgr.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("probe2 expected 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &probeResp); err != nil || !probeResp.OK || !strings.Contains(probeResp.Message, "mock-docs-mcp") {
		t.Fatalf("unexpected probe2 response: %s", rec2.Body.String())
	}

	// Probe with bad draft token should return ok=false with auth error message.
	badBody, _ := json.Marshal(map[string]any{"secrets": map[string]string{"token": "wrong-token"}})
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/ext/ext-docs/_mcp/test", bytes.NewReader(badBody))
	req3.Header.Set("Authorization", "Bearer "+testBrowserToken)
	rec3 := httptest.NewRecorder()
	mgr.ServeHTTP(rec3, req3)
	if err := json.Unmarshal(rec3.Body.Bytes(), &probeResp); err != nil || probeResp.OK || !strings.Contains(probeResp.Message, "401") {
		t.Fatalf("expected HTTP 401 failure message, got %s", rec3.Body.String())
	}

	// Disable plugin -> ListEnabledMCPServers becomes empty.
	if _, _, err := mgr.SetEnabled(ctx, "ext-docs", false, nil); err != nil {
		t.Fatalf("SetEnabled(false) failed: %v", err)
	}
	if got := mgr.ListEnabledMCPServers(ctx); len(got) != 0 {
		t.Fatalf("expected 0 enabled MCP servers after disable, got %d", len(got))
	}
}
