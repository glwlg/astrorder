package capabilities

import (
	"context"
	"errors"
	"testing"

	"astrorder.dev/app-server/internal/envtarget"
	"astrorder.dev/app-server/internal/envtarget/envtargettest"
)

func TestPluginMCPBridgeDiscoverySyncAndSafeRemoval(t *testing.T) {
	ctx := context.Background()

	localEnv := envtargettest.New("local")
	localEnv.Info.Name = "Local"
	localEnv.Info.Kind = "local"
	// Antigravity has existing config file; Codex is installed via CLI binary only; Hermes & Grok are NOT installed.
	localEnv.Files[configPath(localEnv.P, "antigravity")] = []byte(`{"mcpServers":{"manual-mcp":{"serverUrl":"http://10.0.0.1:9000/mcp"}}}`)
	localEnv.Bins["codex"] = "/usr/local/bin/codex"

	opener := &multiTargetOpener{
		targets: []envtarget.Target{
			{ID: "offline", Name: "Offline", Kind: "ssh"},
			{ID: "local", Name: "Local", Kind: "local"},
		},
		envs: map[string]envtarget.Env{"local": localEnv},
		errs: map[string]error{"offline": errors.New("connection refused")},
	}

	svc := New(opener)

	targets, err := svc.ListMCPTargets(ctx)
	if err != nil {
		t.Fatalf("ListMCPTargets failed: %v", err)
	}
	if len(targets) != 1 || targets[0].TargetID != "local" {
		t.Fatalf("expected only reachable local target, got %+v", targets)
	}
	if len(targets[0].InstalledAgents) != 2 || targets[0].InstalledAgents[0] != "antigravity" || targets[0].InstalledAgents[1] != "codex" {
		t.Fatalf("expected [antigravity codex], got %v", targets[0].InstalledAgents)
	}

	// Sync a plugin-managed gateway MCP into antigravity and codex.
	gwURL := "http://127.0.0.1:30001/mcp/ext-docs"
	hdrs := map[string]string{"Authorization": "Bearer ao_mcp_testtoken"}

	status, err := svc.SyncPluginGatewayMCP(ctx, "local", "antigravity", "ext-docs", gwURL, hdrs, true)
	if err != nil || status != "synced" {
		t.Fatalf("antigravity first sync expected synced, got %q err=%v", status, err)
	}
	status, err = svc.SyncPluginGatewayMCP(ctx, "local", "codex", "ext-docs", gwURL, hdrs, true)
	if err != nil || status != "synced" {
		t.Fatalf("codex first sync expected synced, got %q err=%v", status, err)
	}

	// Second sync with identical values must be a no-op ("unchanged").
	status, err = svc.SyncPluginGatewayMCP(ctx, "local", "antigravity", "ext-docs", gwURL, hdrs, true)
	if err != nil || status != "unchanged" {
		t.Fatalf("antigravity second sync expected unchanged, got %q err=%v", status, err)
	}
	status, err = svc.SyncPluginGatewayMCP(ctx, "local", "codex", "ext-docs", gwURL, hdrs, true)
	if err != nil || status != "unchanged" {
		t.Fatalf("codex second sync expected unchanged, got %q err=%v", status, err)
	}

	// Attempting to sync over a user's manually configured non-gateway MCP ("manual-mcp") must skip safely.
	status, err = svc.SyncPluginGatewayMCP(ctx, "local", "antigravity", "manual-mcp", "http://127.0.0.1:30001/mcp/manual-mcp", hdrs, true)
	if err != nil || status != "skipped_unmanaged" {
		t.Fatalf("expected skipped_unmanaged for manual-mcp, got %q err=%v", status, err)
	}

	// RemovePluginGatewayMCP MUST NOT delete the user's manual-mcp.
	removed, err := svc.RemovePluginGatewayMCP(ctx, "local", "antigravity", "manual-mcp", "manual-mcp")
	if err != nil || removed {
		t.Fatalf("expected manual-mcp not removed, got removed=%v err=%v", removed, err)
	}
	if _, readErr := svc.ReadRawMCP(ctx, "local", "antigravity", "manual-mcp"); readErr != nil {
		t.Fatalf("manual-mcp should still exist, got err=%v", readErr)
	}

	// RemovePluginGatewayMCP MUST delete gateway-pointed ext-docs on both antigravity and codex.
	removed, err = svc.RemovePluginGatewayMCP(ctx, "local", "antigravity", "ext-docs", "ext-docs")
	if err != nil || !removed {
		t.Fatalf("expected antigravity ext-docs removed, got removed=%v err=%v", removed, err)
	}
	removed, err = svc.RemovePluginGatewayMCP(ctx, "local", "codex", "ext-docs", "ext-docs")
	if err != nil || !removed {
		t.Fatalf("expected codex ext-docs removed, got removed=%v err=%v", removed, err)
	}
	// Removing again is a clean idempotent false, nil.
	removed, err = svc.RemovePluginGatewayMCP(ctx, "local", "codex", "ext-docs", "ext-docs")
	if err != nil || removed {
		t.Fatalf("expected second removal to be no-op, got removed=%v err=%v", removed, err)
	}
}
