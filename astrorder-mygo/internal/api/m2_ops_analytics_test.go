package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetDirectSessionUsageAndAgentUsage(t *testing.T) {
	var gotDirectQueries []string
	var gotAgentQueries []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/analytics/usage":
			gotDirectQueries = append(gotDirectQueries, r.URL.RawQuery)
			// Exact live camelCase payload shape verified from http://127.0.0.1:30188
			_, _ = w.Write([]byte(`{
				"gatewayType": "sessions",
				"bucket": "day",
				"range": "7d",
				"surface": "all",
				"connectionId": "all",
				"since": 1766275200000,
				"generatedAt": "2026-12-28T08:00:00Z",
				"daemonUpgradeRequired": true,
				"summary": {
					"totalTokens": 2720000000,
					"inputTokens": 112400000,
					"outputTokens": 26300000,
					"cachedInputTokens": 2581300000,
					"cacheReadInputTokens": 2581300000,
					"cacheCreationInputTokens": 12400,
					"reasoningOutputTokens": 18400000,
					"requests": 9674,
					"errors": 7,
					"cacheHitRate": 0.949,
					"estimatedCostUsd": 42.85,
					"activeSessions": 75,
					"activeAgents": 5,
					"activeServers": 3
				},
				"days": [
					{"date": "2026-12-27", "requests": 4200, "totalTokens": 478600000, "inputTokens": 20000000, "outputTokens": 5000000, "cacheReadInputTokens": 453600000},
					{"date": "2026-12-28", "requests": 5474, "totalTokens": 312000000, "inputTokens": 15000000, "outputTokens": 4000000, "cacheReadInputTokens": 293000000}
				],
				"models": [
					{
						"provider": "anthropic",
						"model": "claude-opus-4",
						"requests": 5120,
						"totalTokens": 1840000000,
						"inputTokens": 71000000,
						"outputTokens": 17000000,
						"cacheReadInputTokens": 1752000000,
						"cacheHitRate": 0.961,
						"shareRatio": 0.6765,
						"estimatedCostUsd": 31.2
					}
				],
				"directAgents": [
					{
						"agentId": "agy-local",
						"name": "Antigravity Local",
						"kind": "antigravity",
						"connectionId": "local",
						"connectionName": "本机",
						"sessions": 48,
						"requests": 6400,
						"totalTokens": 1900000000,
						"inputTokens": 80000000,
						"outputTokens": 18000000,
						"cacheReadInputTokens": 1802000000,
						"cacheHitRate": 0.957,
						"shareRatio": 0.6985
					}
				],
				"directSessions": [
					{
						"sessionId": "sess-top-1",
						"agentId": "agy-local",
						"agentName": "Antigravity Local",
						"agentKind": "antigravity",
						"connectionId": "local",
						"connectionName": "本机",
						"title": "MyGo Analytics Parity",
						"workspace": "/repo/astrorder",
						"model": "claude-opus-4",
						"updatedAt": "2026-12-28T07:55:00Z",
						"requests": 420,
						"inputTokens": 12400,
						"outputTokens": 380000,
						"cacheReadInputTokens": 478200000,
						"cacheCreationInputTokens": 0,
						"reasoningOutputTokens": 92000,
						"totalTokens": 478600000
					}
				],
				"servers": [
					{"id": "local", "name": "本机"},
					{"id": "ssh-gpu-1", "name": "GPU 服务器"}
				]
			}`))
		case "/api/v1/agent/usage":
			gotAgentQueries = append(gotAgentQueries, r.URL.RawQuery)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"range": "7d",
				"summary": map[string]any{
					"calls":         716,
					"succeeded":     702,
					"failed":        14,
					"active_agents": 4,
				},
				"agents": []map[string]any{
					{"agent_id": "agy-cli", "name": "Antigravity CLI", "runtime": "cli", "calls": 512, "succeeded": 506, "failed": 6},
					{"agent_id": "", "name": "", "runtime": "http", "calls": 204, "succeeded": 196, "failed": 8},
				},
				"capabilities": []map[string]any{
					{"capability": "browser.cdp", "calls": 340, "succeeded": 336, "failed": 4},
					{"capability": "swarm.telemetry.get", "calls": 180, "succeeded": 176, "failed": 4},
				},
				"recent": []map[string]any{
					{
						"occurred_at": "2026-12-28T07:59:12Z",
						"agent_id":    "agy-cli",
						"name":        "Antigravity CLI",
						"runtime":     "cli",
						"capability":  "browser.cdp",
						"success":     true,
						"duration_ms": 142,
					},
					{
						"occurred_at": "2026-12-28T07:58:00Z",
						"agent_id":    "codex-cli",
						"name":        "Codex CLI",
						"runtime":     "cli",
						"capability":  "repo.grep",
						"success":     false,
						"duration_ms": 1850,
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "test-tok", srv.Client())
	ctx := context.Background()

	// 1. Direct session usage with default all connection (connection_id must be omitted)
	usage, err := client.GetDirectSessionUsage(ctx, "7d", "all", "all")
	if err != nil {
		t.Fatalf("GetDirectSessionUsage(all): %v", err)
	}
	if usage.GatewayType != "sessions" || usage.Range != "7d" || usage.Surface != "all" || usage.ConnectionID != "all" {
		t.Fatalf("unexpected header fields: %+v", usage)
	}
	if !usage.DaemonUpgradeRequired {
		t.Fatalf("expected daemonUpgradeRequired=true")
	}
	if usage.Summary.TotalTokens != 2720000000 ||
		usage.Summary.InputTokens != 112400000 ||
		usage.Summary.OutputTokens != 26300000 ||
		usage.Summary.CachedInputTokens != 2581300000 ||
		usage.Summary.CacheReadInputTokens != 2581300000 ||
		usage.Summary.CacheCreationInputTokens != 12400 ||
		usage.Summary.ReasoningOutputTokens != 18400000 ||
		usage.Summary.Requests != 9674 ||
		usage.Summary.Errors != 7 ||
		usage.Summary.CacheHitRate != 0.949 ||
		usage.Summary.EstimatedCostUSD != 42.85 ||
		usage.Summary.ActiveSessions != 75 ||
		usage.Summary.ActiveAgents != 5 ||
		usage.Summary.ActiveServers != 3 {
		t.Fatalf("unexpected DirectUsageSummary: %+v", usage.Summary)
	}
	if len(usage.Days) != 2 || usage.Days[0].Date != "2026-12-27" || usage.Days[0].TotalTokens != 478600000 {
		t.Fatalf("unexpected Days: %+v", usage.Days)
	}
	if len(usage.Models) != 1 || usage.Models[0].Model != "claude-opus-4" || usage.Models[0].ShareRatio != 0.6765 {
		t.Fatalf("unexpected Models: %+v", usage.Models)
	}
	if len(usage.DirectAgents) != 1 || usage.DirectAgents[0].AgentID != "agy-local" || usage.DirectAgents[0].Sessions != 48 {
		t.Fatalf("unexpected DirectAgents: %+v", usage.DirectAgents)
	}
	if len(usage.DirectSessions) != 1 || usage.DirectSessions[0].SessionID != "sess-top-1" || usage.DirectSessions[0].TotalTokens != 478600000 {
		t.Fatalf("unexpected DirectSessions: %+v", usage.DirectSessions)
	}
	if len(usage.Servers) != 2 || usage.Servers[1].ID != "ssh-gpu-1" || usage.Servers[1].Name != "GPU 服务器" {
		t.Fatalf("unexpected Servers: %+v", usage.Servers)
	}
	if gotDirectQueries[0] != "range=7d&source=sessions&surface=all" {
		t.Fatalf("unexpected query without connection_id: %q", gotDirectQueries[0])
	}

	// 2. Direct session usage with explicit connection_id & surface
	if _, err := client.GetDirectSessionUsage(ctx, "today", "codex", "ssh-gpu-1"); err != nil {
		t.Fatalf("GetDirectSessionUsage(ssh-gpu-1): %v", err)
	}
	if gotDirectQueries[1] != "connection_id=ssh-gpu-1&range=today&source=sessions&surface=codex" {
		t.Fatalf("unexpected filtered query: %q", gotDirectQueries[1])
	}

	// 3. CLI Agent Usage
	rep, err := client.GetAgentUsage(ctx, "7d")
	if err != nil {
		t.Fatalf("GetAgentUsage: %v", err)
	}
	if rep.Range != "7d" || rep.Summary.Calls != 716 || rep.Summary.Succeeded != 702 || rep.Summary.Failed != 14 || rep.Summary.ActiveAgents != 4 {
		t.Fatalf("unexpected AgentUsageReport summary: %+v", rep)
	}
	if len(rep.Agents) != 2 || rep.Agents[0].AgentID != "agy-cli" || rep.Agents[0].Runtime != "cli" {
		t.Fatalf("unexpected Agents: %+v", rep.Agents)
	}
	if len(rep.Capabilities) != 2 || rep.Capabilities[0].Capability != "browser.cdp" || rep.Capabilities[0].Calls != 340 {
		t.Fatalf("unexpected Capabilities: %+v", rep.Capabilities)
	}
	if len(rep.Recent) != 2 || !rep.Recent[0].Success || rep.Recent[0].DurationMS != 142 || rep.Recent[1].Success || rep.Recent[1].DurationMS != 1850 {
		t.Fatalf("unexpected Recent: %+v", rep.Recent)
	}
	if len(gotAgentQueries) != 1 || gotAgentQueries[0] != "range=7d" {
		t.Fatalf("unexpected agent usage queries: %v", gotAgentQueries)
	}
}
