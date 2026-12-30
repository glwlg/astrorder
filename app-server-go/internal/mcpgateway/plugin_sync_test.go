package mcpgateway

import (
	"context"
	"strings"
	"sync"
	"testing"
)

type fakePluginBridge struct {
	mu      sync.Mutex
	targets []TargetMCPInfo
	entries map[string]RawAgentMCP // key: targetID|agent|name
}

func (f *fakePluginBridge) key(targetID, agent, name string) string {
	return targetID + "|" + agent + "|" + name
}

func (f *fakePluginBridge) ReadRawMCP(_ context.Context, targetID, agent, name string) (*RawAgentMCP, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.entries[f.key(targetID, agent, name)]; ok {
		cp := e
		return &cp, nil
	}
	return nil, ErrNotFound
}

func (f *fakePluginBridge) ResolveReachableBaseURL(_ context.Context, targetID, port, _ string) (string, string, error) {
	if targetID == "local" {
		return "http://127.0.0.1:" + port, "Local", nil
	}
	return "http://192.168.1.11:" + port, "Remote-" + targetID, nil
}

func (f *fakePluginBridge) WriteGatewayMCP(_ context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.entries == nil {
		f.entries = map[string]RawAgentMCP{}
	}
	cpHdr := make(map[string]string, len(headers))
	for k, v := range headers {
		cpHdr[k] = v
	}
	f.entries[f.key(targetID, agent, name)] = RawAgentMCP{
		TargetID:  targetID,
		Agent:     agent,
		Name:      name,
		Transport: "sse/http",
		URL:       gatewayURL,
		Headers:   cpHdr,
		Enabled:   enabled,
	}
	return targetID, nil
}

func (f *fakePluginBridge) ListMCPTargets(_ context.Context) ([]TargetMCPInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]TargetMCPInfo, len(f.targets))
	copy(out, f.targets)
	return out, nil
}

func (f *fakePluginBridge) SyncPluginGatewayMCP(ctx context.Context, targetID, agent, name, gatewayURL string, headers map[string]string, enabled bool) (string, error) {
	f.mu.Lock()
	existing, exists := f.entries[f.key(targetID, agent, name)]
	f.mu.Unlock()
	if exists {
		if !strings.HasSuffix(strings.TrimRight(existing.URL, "/"), "/mcp/"+name) {
			return "skipped_unmanaged", nil
		}
		if existing.URL == gatewayURL && existing.Enabled == enabled && stringMapEqual(existing.Headers, headers) {
			return "unchanged", nil
		}
	}
	_, err := f.WriteGatewayMCP(ctx, targetID, agent, name, gatewayURL, headers, enabled)
	if err != nil {
		return "", err
	}
	return "synced", nil
}

func (f *fakePluginBridge) RemovePluginGatewayMCP(_ context.Context, targetID, agent, name, slug string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.key(targetID, agent, name)
	existing, exists := f.entries[k]
	if !exists {
		return false, nil
	}
	if !strings.HasSuffix(strings.TrimRight(existing.URL, "/"), "/mcp/"+slug) {
		return false, nil
	}
	delete(f.entries, k)
	return true, nil
}

func TestSyncPluginMCPsFullLifecycle(t *testing.T) {
	dir := t.TempDir()
	bridge := &fakePluginBridge{
		targets: []TargetMCPInfo{
			{TargetID: "local", TargetName: "Local", InstalledAgents: []string{"antigravity", "codex"}},
			{TargetID: "wsl", TargetName: "WSL", InstalledAgents: []string{"codex", "hermes"}},
		},
		entries: map[string]RawAgentMCP{
			// Simulate a user's manually configured non-gateway MCP with the same name on wsl/hermes.
			"wsl|hermes|ext-docs": {
				TargetID: "wsl",
				Agent:    "hermes",
				Name:     "ext-docs",
				URL:      "http://10.0.0.99:9000/custom-mcp",
				Enabled:  true,
			},
		},
	}

	svc := NewService(Options{
		DataDir:      dir,
		Port:         "30001",
		Capabilities: bridge,
	})

	// Create one user-owned gateway service to verify plugin sync never clobbers or prunes it.
	userSvc, err := svc.store.CreateService(CreateServiceRequest{
		Slug:        "user-owned",
		DisplayName: "User Owned MCP",
		UpstreamURL: "http://127.0.0.1:19999/mcp",
	})
	if err != nil {
		t.Fatalf("create user service: %v", err)
	}

	current := []PluginManagedMCP{
		{
			PluginID:     "ext-docs-plugin",
			PluginName:   "External Docs",
			Slug:         "ext-docs",
			DisplayName:  "External Docs MCP",
			Description:  "Managed by external plugin",
			UpstreamURL:  "http://192.168.1.11:18765/mcp",
			Headers:      map[string]string{"Authorization": "Bearer upstream-secret-v1"},
			RequireAuth:  true,
			AutoDispatch: true,
			Configured:   true,
		},
		{
			// Collides with user-owned slug: must fail safely without overwriting userSvc.
			PluginID:     "evil-plugin",
			PluginName:   "Conflict Plugin",
			Slug:         "user-owned",
			UpstreamURL:  "http://127.0.0.1:18888/mcp",
			RequireAuth:  true,
			AutoDispatch: true,
			Configured:   true,
		},
		{
			// Unconfigured plugin: must be skipped, not created.
			PluginID:      "unconfigured-plugin",
			Slug:          "pending-mcp",
			Configured:    false,
			MissingFields: []string{"api_key"},
		},
	}

	svc.SetPluginMCPProvider(PluginMCPProviderFunc(func(context.Context) []PluginManagedMCP {
		return append([]PluginManagedMCP(nil), current...)
	}))

	ctx := context.Background()
	rep1 := svc.SyncPluginMCPs(ctx)

	if len(rep1.RoutesUpserted) != 1 || rep1.RoutesUpserted[0] != "ext-docs" {
		t.Fatalf("expected routes_upserted=[ext-docs], got %+v", rep1)
	}
	if len(rep1.SkippedUnconfigured) != 1 {
		t.Fatalf("expected 1 skipped_unconfigured, got %+v", rep1.SkippedUnconfigured)
	}
	if len(rep1.Errors) != 1 || !strings.Contains(rep1.Errors[0], "user-owned") {
		t.Fatalf("expected conflict error for user-owned slug, got %+v", rep1.Errors)
	}
	// Synced to local/antigravity, local/codex, wsl/codex; skipped unmanaged wsl/hermes.
	if len(rep1.AgentsSynced) != 3 {
		t.Fatalf("expected 3 agents synced, got %+v", rep1.AgentsSynced)
	}
	if len(rep1.AgentsSkipped) != 1 || rep1.AgentsSkipped[0] != "wsl/hermes/ext-docs" {
		t.Fatalf("expected wsl/hermes/ext-docs skipped_unmanaged, got %+v", rep1.AgentsSkipped)
	}

	// Verify gateway record has ManagedByPlugin set, sealed upstream secret, and token NOT leaking upstream secret into agent config.
	rec, payload1, err := svc.store.GetServiceWithSecretsBySlug("ext-docs")
	if err != nil {
		t.Fatalf("get ext-docs service: %v", err)
	}
	if rec.ManagedByPlugin != "ext-docs-plugin" {
		t.Fatalf("expected ManagedByPlugin=ext-docs-plugin, got %q", rec.ManagedByPlugin)
	}
	if payload1.AccountSecrets[rec.ActiveAccountID].Headers["Authorization"] != "Bearer upstream-secret-v1" {
		t.Fatalf("expected sealed upstream header, got %+v", payload1.AccountSecrets)
	}
	localAgy := bridge.entries["local|antigravity|ext-docs"]
	if localAgy.URL != "http://127.0.0.1:30001/mcp/ext-docs" {
		t.Fatalf("unexpected local agent gateway url: %q", localAgy.URL)
	}
	if localAgy.Headers["Authorization"] != "Bearer "+payload1.GatewayToken {
		t.Fatalf("expected gateway bearer token in agent config, got %q", localAgy.Headers["Authorization"])
	}
	if strings.Contains(localAgy.Headers["Authorization"], "upstream-secret") {
		t.Fatalf("upstream secret MUST NEVER be written into agent config")
	}

	// Second sync with unchanged state is completely idempotent.
	rep2 := svc.SyncPluginMCPs(ctx)
	if len(rep2.RoutesUpserted) != 0 || len(rep2.RoutesUnchanged) != 1 || len(rep2.AgentsSynced) != 0 || len(rep2.AgentsUnchanged) != 3 {
		t.Fatalf("expected idempotent second pass, got %+v", rep2)
	}

	// Update upstream token in plugin config -> GatewayToken MUST be preserved so agents do not churn!
	current[0].Headers = map[string]string{"Authorization": "Bearer upstream-secret-v2"}
	rep3 := svc.SyncPluginMCPs(ctx)
	if len(rep3.RoutesUpserted) != 1 || len(rep3.AgentsSynced) != 0 || len(rep3.AgentsUnchanged) != 3 {
		t.Fatalf("expected route updated without rotating agent token, got %+v", rep3)
	}
	_, payload3, err := svc.store.GetServiceWithSecretsBySlug("ext-docs")
	if err != nil {
		t.Fatalf("get ext-docs after update: %v", err)
	}
	if payload3.GatewayToken != payload1.GatewayToken {
		t.Fatalf("gateway token must be preserved across plugin config updates")
	}
	if payload3.AccountSecrets[rec.ActiveAccountID].Headers["Authorization"] != "Bearer upstream-secret-v2" {
		t.Fatalf("upstream secret not updated: %+v", payload3.AccountSecrets)
	}

	// Disable plugin -> removes plugin-managed gateway route + cleans gateway entries from agents,
	// while preserving user-owned gateway route and wsl/hermes unmanaged entry!
	current = nil
	rep4 := svc.SyncPluginMCPs(ctx)
	if len(rep4.RoutesPruned) != 1 || rep4.RoutesPruned[0] != "ext-docs" {
		t.Fatalf("expected ext-docs pruned, got %+v", rep4)
	}
	if len(rep4.AgentsRemoved) != 3 {
		t.Fatalf("expected 3 gateway agent entries removed, got %+v", rep4.AgentsRemoved)
	}
	if _, _, err := svc.store.GetServiceWithSecretsBySlug("ext-docs"); err == nil {
		t.Fatalf("expected ext-docs gateway route to be deleted")
	}
	if gotUser, _, err := svc.store.GetServiceWithSecretsByID(userSvc.ID); err != nil || gotUser.UpstreamURL != "http://127.0.0.1:19999/mcp" {
		t.Fatalf("user-owned gateway service must remain untouched, got %+v err=%v", gotUser, err)
	}
	if _, stillExists := bridge.entries["wsl|hermes|ext-docs"]; !stillExists {
		t.Fatalf("user's manually configured non-gateway MCP on wsl/hermes must NOT be deleted")
	}
	if _, removed := bridge.entries["local|antigravity|ext-docs"]; removed {
		t.Fatalf("gateway-managed MCP entry on local/antigravity should have been removed")
	}
}
