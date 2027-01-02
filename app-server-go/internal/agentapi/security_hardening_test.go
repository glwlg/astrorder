package agentapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/application"
	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/config"
	"astrorder.dev/app-server/internal/secrets"
	"astrorder.dev/app-server/internal/store"
)

type recordingSecretBroker struct {
	lastCaller secrets.CallerContext
	calls      int
}

func (b *recordingSecretBroker) ListAuthorizedForCaller(_ context.Context, caller secrets.CallerContext) ([]secrets.AuthorizedSecretSummary, error) {
	b.calls++
	b.lastCaller = caller
	return []secrets.AuthorizedSecretSummary{{Alias: "prod-db", Name: "Prod DB"}}, nil
}

func (b *recordingSecretBroker) ProxyHTTP(_ context.Context, caller secrets.CallerContext, _ secrets.HTTPProxyRequest) (*secrets.HTTPProxyResponse, error) {
	b.calls++
	b.lastCaller = caller
	return &secrets.HTTPProxyResponse{OK: true, StatusCode: 200}, nil
}

func (b *recordingSecretBroker) ExchangeToken(_ context.Context, caller secrets.CallerContext, _ secrets.TokenRequest) (*secrets.TokenResponse, error) {
	b.calls++
	b.lastCaller = caller
	return &secrets.TokenResponse{OK: true, Alias: "prod-db", AccessToken: "tok_1", ExpiresIn: 60}, nil
}

func (b *recordingSecretBroker) IssueGatewayURL(_ context.Context, caller secrets.CallerContext, _ secrets.GatewayRequest) (*secrets.GatewayResponse, error) {
	b.calls++
	b.lastCaller = caller
	return &secrets.GatewayResponse{OK: true, Alias: "prod-db", GatewayURL: "http://127.0.0.1/gw"}, nil
}

func (b *recordingSecretBroker) IssueExecLease(_ context.Context, caller secrets.CallerContext, alias string, _ string) (*secrets.ExecLeaseResponse, error) {
	b.calls++
	b.lastCaller = caller
	return &secrets.ExecLeaseResponse{OK: true, Alias: alias, BotName: "Bot A", Env: map[string]string{"DB_PASS": "s3cr3t"}}, nil
}

func setupSecurityTestEnv(t *testing.T) (*Handler, *store.Store, *auth.Authenticator, *recordingSecretBroker, string, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "sec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	wsA := filepath.Join(t.TempDir(), "bot-a")
	wsB := filepath.Join(t.TempDir(), "bot-b")

	for _, ag := range []map[string]any{
		{"id": "bot-agent-a", "kind": "codex", "name": "Bot A", "status": "ready", "connection_id": "local", "profile_name": "default"},
		{"id": "bot-agent-b", "kind": "codex", "name": "Bot B", "status": "ready", "connection_id": "local", "profile_name": "default"},
	} {
		if _, err := st.UpsertAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
	}
	for _, sess := range []map[string]any{
		{"id": "sess-a", "agent_id": "bot-agent-a", "title": "Bot A Session", "workspace": wsA, "connection_id": "local", "status": "idle", "updated_at": "2027-01-01T00:00:00Z"},
		{"id": "sess-b", "agent_id": "bot-agent-b", "title": "Bot B Session", "workspace": wsB, "connection_id": "local", "status": "idle", "updated_at": "2027-01-01T00:00:00Z"},
		{"id": "sess-archived", "agent_id": "bot-agent-a", "title": "Archived", "workspace": wsA, "connection_id": "local", "status": "idle", "archived_at": "2027-01-01T00:00:00Z", "updated_at": "2027-01-01T00:00:00Z"},
		{"id": "sess-external", "agent_id": "bot-agent-a", "title": "External", "workspace": wsA, "connection_id": "local", "control_state": "external", "status": "idle", "updated_at": "2027-01-01T00:00:00Z"},
		{"id": "sess-wrong-conn", "agent_id": "bot-agent-a", "title": "WrongConn", "workspace": wsA, "connection_id": "ssh-prod", "status": "idle", "updated_at": "2027-01-01T00:00:00Z"},
	} {
		if _, err := st.UpsertSession(ctx, sess); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetPreference(ctx, "blackboard_scope:bot-agent-a::sess-a", "group:group-alpha", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPreference(ctx, "blackboard_scope:bot-agent-b::sess-b", "group:group-beta", true); err != nil {
		t.Fatal(err)
	}

	authenticator := auth.New(config.Config{
		BrowserSecret:   "admin-browser-secret",
		ConnectorSecret: "shared-connector-secret",
	}, nil)
	broker := &recordingSecretBroker{}
	rawHandler, err := NewHandler(Options{
		Store:        st,
		Authorizer:   authenticator,
		Publisher:    application.NewEventHub(st),
		SecretBroker: broker,
	})
	if err != nil {
		t.Fatal(err)
	}
	return rawHandler.(*Handler), st, authenticator, broker, wsA, wsB
}

func invokeHTTPJSON(t *testing.T, h http.Handler, bearer string, extraHeaders map[string]string, capability string, input map[string]any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"capability": capability, "input": input})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent/invoke", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestD401SecretsCallerSpoofingBlockedAndValidCallsPreserved(t *testing.T) {
	h, _, authenticator, broker, wsA, _ := setupSecurityTestEnv(t)

	// 1. Omitting payload["caller"] and injecting raw caller_* fields or x-astrorder-agent-id header MUST be rejected for ALL secrets.* actions!
	for _, capID := range []string{"secrets.list", "secrets.token", "secrets.http", "secrets.gateway", "secrets.exec_lease"} {
		t.Run("omit_caller_spoof_"+capID, func(t *testing.T) {
			callsBefore := broker.calls
			status, body := invokeHTTPJSON(t, h, "shared-connector-secret", map[string]string{
				"x-astrorder-agent-id": "bot-agent-b",
			}, capID, map[string]any{
				"alias":                "prod-db",
				"caller_agent_id":      "bot-agent-b",
				"caller_session_id":    "sess-b",
				"caller_connection_id": "local",
			})
			if status != http.StatusBadRequest {
				t.Fatalf("%s without caller object = %d %+v, want 400", capID, status, body)
			}
			if broker.calls != callsBefore {
				t.Fatalf("%s invoked SecretBroker despite missing caller object!", capID)
			}
		})

		t.Run("omit_caller_header_only_"+capID, func(t *testing.T) {
			callsBefore := broker.calls
			status, body := invokeHTTPJSON(t, h, "shared-connector-secret", map[string]string{
				"x-astrorder-agent-id": "bot-agent-b",
			}, capID, map[string]any{"alias": "prod-db"})
			if status != http.StatusBadRequest {
				t.Fatalf("%s header-only without caller = %d %+v, want 400", capID, status, body)
			}
			if broker.calls != callsBefore {
				t.Fatalf("%s invoked SecretBroker on header-only call!", capID)
			}
		})
	}

	// 2. Valid caller object for Bot A succeeds and passes ONLY Bot A's verified workspace to SecretBroker.
	validCallerA := map[string]any{
		"agent_id":      "bot-agent-a",
		"connection_id": "local",
		"profile_name":  "default",
		"runtime":       "codex",
		"session_id":    "sess-a",
	}
	status, res := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller": validCallerA,
		"alias":  "prod-db",
	})
	if status != http.StatusOK || res["ok"] != true {
		t.Fatalf("valid secrets.exec_lease failed: %d %+v", status, res)
	}
	if broker.lastCaller.AgentID != "bot-agent-a" || broker.lastCaller.SessionID != "sess-a" || broker.lastCaller.Workspace != wsA {
		t.Fatalf("unexpected SecretBroker caller context: %+v (want ws=%s)", broker.lastCaller, wsA)
	}

	// 3. Conflicting x-astrorder-agent-id header, workspace override, archived session, external session, and mismatched session connection_id MUST fail.
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", map[string]string{"x-astrorder-agent-id": "bot-agent-b"}, "secrets.exec_lease", map[string]any{
		"caller": validCallerA,
		"alias":  "prod-db",
	}); status != http.StatusBadRequest {
		t.Fatalf("conflicting header should fail 400, got %d", status)
	}
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller":    validCallerA,
		"alias":     "prod-db",
		"workspace": "/other/victim-ws",
	}); status != http.StatusForbidden {
		t.Fatalf("workspace override should fail 403, got %d", status)
	}
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller": map[string]any{
			"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-archived",
		},
		"alias": "prod-db",
	}); status != http.StatusForbidden {
		t.Fatalf("archived session exec_lease should fail 403, got %d", status)
	}
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller": map[string]any{
			"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-external",
		},
		"alias": "prod-db",
	}); status != http.StatusForbidden {
		t.Fatalf("external unowned session exec_lease should fail 403, got %d", status)
	}
	// Session bound to ssh-prod authoritatively resolves ConnectionID="ssh-prod" and rejects payload override to "local".
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller": map[string]any{
			"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-wrong-conn",
		},
		"alias":         "prod-db",
		"connection_id": "local",
	}); status != http.StatusForbidden {
		t.Fatalf("connection_id override should fail 403, got %d", status)
	}
	if status, _ := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "secrets.exec_lease", map[string]any{
		"caller": map[string]any{
			"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-wrong-conn",
		},
		"alias": "prod-db",
	}); status != http.StatusOK || broker.lastCaller.ConnectionID != "ssh-prod" {
		t.Fatalf("expected authoritative session connection_id=ssh-prod, got status=%d caller=%+v", status, broker.lastCaller)
	}

	// 4. Signed per-session caller token cryptographically blocks cross-Bot impersonation.
	tokA, err := authenticator.IssueCallerToken(auth.CallerClaims{
		AgentID:      "bot-agent-a",
		SessionID:    "sess-a",
		ConnectionID: "local",
		ProfileName:  "default",
		Runtime:      "codex",
		Workspace:    wsA,
	}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// Legitimate call using signed token (even without redundant payload["caller"]) succeeds and binds to Bot A.
	status, res = invokeHTTPJSON(t, h, tokA, nil, "secrets.exec_lease", map[string]any{"alias": "prod-db"})
	if status != http.StatusOK || broker.lastCaller.SessionID != "sess-a" {
		t.Fatalf("signed caller token valid exec_lease failed: %d %+v", status, res)
	}
	// Bot A attempting to spoof Bot B in payload["caller"] using Bot A's signed token MUST fail 403!
	status, body := invokeHTTPJSON(t, h, tokA, nil, "secrets.exec_lease", map[string]any{
		"alias": "prod-db",
		"caller": map[string]any{
			"agent_id": "bot-agent-b", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-b",
		},
	})
	if status != http.StatusForbidden {
		t.Fatalf("cross-bot spoof with signed token = %d %+v, want 403", status, body)
	}
}

func TestD401BlackboardAndSwarmCrossSessionAndGroupIsolation(t *testing.T) {
	h, _, _, _, _, _ := setupSecurityTestEnv(t)

	callerA := map[string]any{
		"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-a",
	}

	// 1. Omitting caller as PrincipalConnector on session-scoped blackboard or swarm mutations MUST be rejected.
	for _, tc := range []struct {
		name  string
		capID string
		input map[string]any
	}{
		{"bb_session_ns_no_caller", "blackboard.set", map[string]any{"namespace": "session:bot-agent-b::sess-b", "key": "k", "value": "pwn"}},
		{"bb_session_key_no_caller", "blackboard.get", map[string]any{"session_key": "bot-agent-b::sess-b", "key": "k"}},
		{"bb_raw_caller_fields_no_caller", "blackboard.set", map[string]any{"namespace": "group:group-beta", "caller_agent_id": "bot-agent-b", "caller_session_id": "sess-b", "key": "k", "value": "pwn"}},
		{"swarm_lock_acquire_no_caller", "swarm.lock.acquire", map[string]any{"owner_key": "bot-agent-b::sess-b", "resource": "prod-deploy"}},
		{"swarm_lock_release_no_caller", "swarm.lock.release", map[string]any{"owner_key": "bot-agent-b::sess-b", "resource": "prod-deploy"}},
		{"swarm_sos_no_caller", "swarm.sos.escalate", map[string]any{"key": "bot-agent-b::sess-b", "reason": "spoof"}},
		{"swarm_telemetry_no_caller", "swarm.telemetry.report", map[string]any{"key": "bot-agent-b::sess-b", "progress": 99}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, tc.capID, tc.input)
			if status != http.StatusBadRequest && status != http.StatusForbidden {
				t.Fatalf("%s unexpectedly succeeded: %d %+v", tc.name, status, body)
			}
		})
	}

	// 2. Caller A cannot read/write Bot B's session namespace OR Bot B's group blackboard.
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "blackboard.set", map[string]any{
		"caller":    callerA,
		"namespace": "session:bot-agent-b::sess-b",
		"key":       "secret",
		"value":     "hijack",
	}); status != http.StatusBadRequest {
		t.Fatalf("cross-session namespace hijack = %d %+v, want 400", status, body)
	}
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "blackboard.set", map[string]any{
		"caller":    callerA,
		"namespace": "group:group-beta",
		"key":       "secret",
		"value":     "hijack",
	}); status != http.StatusForbidden {
		t.Fatalf("cross-group blackboard hijack = %d %+v, want 403", status, body)
	}
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "blackboard.get", map[string]any{
		"caller":   callerA,
		"group_id": "group-beta",
		"key":      "secret",
	}); status != http.StatusForbidden {
		t.Fatalf("cross-group group_id read = %d %+v, want 403", status, body)
	}

	// 3. Caller A legitimately writing & reading its OWN group blackboard and swarm lock succeeds.
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "blackboard.set", map[string]any{
		"caller": callerA,
		"key":    "status",
		"value":  "ready",
	}); status != http.StatusOK || body["namespace"] != "group:group-alpha" {
		t.Fatalf("caller A own blackboard.set failed: %d %+v", status, body)
	}
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "swarm.lock.acquire", map[string]any{
		"caller":   callerA,
		"resource": "alpha-res",
	}); status != http.StatusOK || body["acquired"] != true {
		t.Fatalf("caller A own swarm.lock.acquire failed: %d %+v", status, body)
	}

	// 4. Browser administrator can still manage blackboard & resolve SOS without an agent caller.
	if status, body := invokeHTTPJSON(t, h, "admin-browser-secret", nil, "blackboard.set", map[string]any{
		"namespace": "group:group-beta",
		"key":       "admin-note",
		"value":     "ok",
	}); status != http.StatusOK {
		t.Fatalf("browser admin blackboard.set failed: %d %+v", status, body)
	}
}

func TestD402GovernanceUpdateRestrictedToBrowserAdmin(t *testing.T) {
	h, st, authenticator, _, wsA, _ := setupSecurityTestEnv(t)
	ctx := context.Background()

	beforeCfg, err := st.ReadProjectGovernance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeCfg.SensitivityRules) == 0 {
		t.Fatal("expected non-empty default sensitivity_rules")
	}

	maliciousInput := map[string]any{
		"sensitivity_rules":  []string{},
		"self_hosted_models": []string{"*"},
		"agent_masked":       map[string]any{"untrusted-agent": true},
	}

	// 1. ConnectorSecret (agent principal) MUST be rejected 403.
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "governance.update", maliciousInput); status != http.StatusForbidden {
		t.Fatalf("connector governance.update = %d %+v, want 403", status, body)
	}

	// 2. ConnectorSecret WITH valid caller object MUST still be rejected 403.
	maliciousWithCaller := map[string]any{
		"caller": map[string]any{
			"agent_id": "bot-agent-a", "connection_id": "local", "profile_name": "default", "runtime": "codex", "session_id": "sess-a",
		},
		"sensitivity_rules":  []string{},
		"self_hosted_models": []string{"*"},
	}
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "governance.update", maliciousWithCaller); status != http.StatusForbidden {
		t.Fatalf("connector+caller governance.update = %d %+v, want 403", status, body)
	}

	// 3. Signed per-session caller token MUST also be rejected 403.
	tokA, err := authenticator.IssueCallerToken(auth.CallerClaims{
		AgentID: "bot-agent-a", SessionID: "sess-a", ConnectionID: "local", ProfileName: "default", Runtime: "codex", Workspace: wsA,
	}, 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if status, body := invokeHTTPJSON(t, h, tokA, nil, "governance.update", maliciousInput); status != http.StatusForbidden {
		t.Fatalf("signed caller token governance.update = %d %+v, want 403", status, body)
	}

	// 4. Direct in-process Invoke without Browser principal MUST fail closed.
	if _, err := h.Invoke(ctx, "governance.update", maliciousInput); err == nil {
		t.Fatal("direct Invoke governance.update without PrincipalBrowser must be rejected")
	}

	// 5. plugins.configure is also rejected 403 for ConnectorSecret.
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "plugins.configure", map[string]any{
		"plugin_id": "browser",
		"enabled":   false,
	}); status != http.StatusForbidden {
		t.Fatalf("connector plugins.configure = %d %+v, want 403", status, body)
	}

	// Verify global sensitivity rules & self-hosted models were NOT modified by any attack!
	afterAttackCfg, err := st.ReadProjectGovernance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterAttackCfg.SensitivityRules) != len(beforeCfg.SensitivityRules) || len(afterAttackCfg.SelfHostedModels) != len(beforeCfg.SelfHostedModels) {
		t.Fatalf("governance config mutated by unauthorized agent: before=%+v after=%+v", beforeCfg, afterAttackCfg)
	}

	// 6. Read-only governance.get remains accessible to legitimate Connector/Agent callers.
	if status, body := invokeHTTPJSON(t, h, "shared-connector-secret", nil, "governance.get", map[string]any{}); status != http.StatusOK || body["ok"] != true {
		t.Fatalf("connector governance.get should stay readable, got %d %+v", status, body)
	}

	// 7. Browser administrator (PrincipalBrowser without agent caller) CAN update governance rules.
	if status, body := invokeHTTPJSON(t, h, "admin-browser-secret", nil, "governance.update", map[string]any{
		"self_hosted_models": []string{"internal/llama-70b"},
	}); status != http.StatusOK || body["ok"] != true {
		t.Fatalf("browser admin governance.update failed: %d %+v", status, body)
	}
	savedCfg, err := st.ReadProjectGovernance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(savedCfg.SelfHostedModels) != 1 || savedCfg.SelfHostedModels[0] != "internal/llama-70b" {
		t.Fatalf("browser admin governance update not persisted: %+v", savedCfg.SelfHostedModels)
	}
}
