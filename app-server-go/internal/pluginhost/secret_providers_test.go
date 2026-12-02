package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSecretProviderManifestValidation(t *testing.T) {
	// Missing fields should fail validation.
	if _, err := ParseManifest([]byte(`{
		"schema_version": 1,
		"id": "bad-secret-plugin",
		"name": "Bad Secret Plugin",
		"version": "1.0.0",
		"backend": {"type": "none"},
		"contributes": {
			"secret_providers": [
				{"id": "demo-provider", "name": "Demo Provider", "fields": []}
			]
		}
	}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty secret_provider fields, got %v", err)
	}

	// Unsafe test_endpoint (traversal / non-leading slash) should fail validation.
	if _, err := ParseManifest([]byte(`{
		"schema_version": 1,
		"id": "bad-secret-endpoint",
		"name": "Bad Endpoint",
		"version": "1.0.0",
		"backend": {"type": "none"},
		"contributes": {
			"secret_providers": [
				{
					"id": "demo-provider",
					"name": "Demo Provider",
					"test_endpoint": "/../steal",
					"fields": [{"key": "token", "label": "Token", "sensitive": true}]
				}
			]
		}
	}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for unsafe test_endpoint, got %v", err)
	}

	// Valid manifest parses cleanly.
	m, err := ParseManifest([]byte(`{
		"schema_version": 1,
		"id": "good-secret-plugin",
		"name": "Good Secret Plugin",
		"version": "1.0.0",
		"default_enabled": false,
		"backend": {"type": "none"},
		"contributes": {
			"secret_providers": [
				{
					"id": "demo-provider",
					"name": "Demo Provider",
					"default_allowed_hosts": ["api.example.com"],
					"test_endpoint": "/secret-test",
					"fields": [
						{"key": "client_id", "label": "Client ID", "sensitive": false, "required": true},
						{"key": "client_secret", "label": "Client Secret", "sensitive": true, "required": true}
					],
					"error_hints": [
						{"match": "code=40164.*ip\\s+([0-9.]+)", "hint": "Whitelist IP $1"}
					]
				}
			]
		}
	}`))
	if err != nil {
		t.Fatalf("expected valid secret_provider manifest, got %v", err)
	}
	if len(m.Contributes.SecretProviders) != 1 || m.Contributes.SecretProviders[0].ID != "demo-provider" {
		t.Fatalf("unexpected parsed secret providers: %+v", m.Contributes.SecretProviders)
	}
}

func TestSecretProvidersEnabledGatingAndOfficialDist(t *testing.T) {
	officialDistDir := filepath.Join("..", "..", "..", "plugins", "official-dist")
	if _, err := os.Stat(filepath.Join(officialDistDir, "wechat-mp-secret", "plugin.json")); errors.Is(err, os.ErrNotExist) {
		t.Skip("official-dist/wechat-mp-secret not built yet")
	}

	st := newTestStore(t)
	ctx := context.Background()
	mgr := NewManager(Options{
		Store:              st,
		Authorizer:         cookieOrBearerAuthorizer{expectedToken: testBrowserToken},
		OfficialPluginsDir: officialDistDir,
	})
	defer mgr.Close()

	// By default, default_enabled=false so wechat-mp MUST NOT appear in enabled providers.
	initial := mgr.ListEnabledSecretProviders(ctx)
	for _, entry := range initial {
		if entry.PluginID == "wechat-mp-secret" || entry.ID == "wechat-mp" {
			t.Fatalf("expected disabled plugin secret provider to be hidden, got %+v", entry)
		}
	}

	// Enable the official plugin -> provider appears immediately.
	view, pending, err := mgr.SetEnabled(ctx, "wechat-mp-secret", true, nil)
	if err != nil || len(pending) > 0 || !view.Enabled {
		t.Fatalf("enable wechat-mp-secret failed: view=%+v pending=%v err=%v", view, pending, err)
	}

	afterEnable := mgr.ListEnabledSecretProviders(ctx)
	var found *PluginSecretProviderEntry
	for i := range afterEnable {
		if afterEnable[i].ID == "wechat-mp" {
			found = &afterEnable[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected wechat-mp provider after enabling plugin, got %+v", afterEnable)
	}
	if found.PluginID != "wechat-mp-secret" || found.TokenExchange == nil || len(found.ErrorHints) == 0 {
		t.Fatalf("unexpected wechat-mp provider payload: %+v", found)
	}

	// Disable again -> provider disappears cleanly.
	if _, _, err := mgr.SetEnabled(ctx, "wechat-mp-secret", false, nil); err != nil {
		t.Fatalf("disable wechat-mp-secret: %v", err)
	}
	afterDisable := mgr.ListEnabledSecretProviders(ctx)
	for _, entry := range afterDisable {
		if entry.ID == "wechat-mp" {
			t.Fatalf("expected wechat-mp provider to disappear after disabling plugin")
		}
	}
}

func TestInvokeSecretTestDelegatesToEnabledHTTPPluginBackend(t *testing.T) {
	backendSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/secret-test" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fields, _ := body["fields"].(map[string]any)
		if fields["api_key"] != "valid_key_99" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":      false,
				"message": "sdk auth failed",
				"hint":    "check api_key",
			})
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":         true,
			"message":    "SDK 连通校验通过",
			"expires_in": 3600,
		})
	}))
	defer backendSrv.Close()

	extRoot := t.TempDir()
	plugDir := filepath.Join(extRoot, "sdk-checker")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestJSON := `{
		"schema_version": 1,
		"id": "sdk-checker",
		"name": "SDK 校验插件",
		"version": "1.0.0",
		"default_enabled": false,
		"backend": {"type": "http", "url": "` + backendSrv.URL + `"},
		"permissions": [],
		"contributes": {
			"secret_providers": [
				{
					"id": "custom-sdk",
					"name": "Custom SDK",
					"test_endpoint": "/secret-test",
					"fields": [
						{"key": "api_key", "label": "API Key", "sensitive": true, "required": true}
					]
				}
			]
		}
	}`
	if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	st := newTestStore(t)
	ctx := context.Background()
	mgr := NewManager(Options{
		Store:      st,
		Authorizer: cookieOrBearerAuthorizer{expectedToken: testBrowserToken},
		PluginsDir: extRoot,
	})
	defer mgr.Close()

	// Disabled plugin must reject InvokeSecretTest.
	if _, err := mgr.InvokeSecretTest(ctx, "sdk-checker", "/secret-test", map[string]any{}); !errors.Is(err, ErrPluginDisabled) {
		t.Fatalf("expected ErrPluginDisabled while plugin disabled, got %v", err)
	}

	// Enable plugin -> InvokeSecretTest delegates cleanly.
	if _, _, err := mgr.SetEnabled(ctx, "sdk-checker", true, nil); err != nil {
		t.Fatalf("enable sdk-checker: %v", err)
	}
	resp, err := mgr.InvokeSecretTest(ctx, "sdk-checker", "/secret-test", map[string]any{
		"provider_id": "custom-sdk",
		"fields":      map[string]any{"api_key": "valid_key_99"},
	})
	if err != nil {
		t.Fatalf("InvokeSecretTest failed: %v", err)
	}
	if ok, _ := resp["ok"].(bool); !ok {
		t.Fatalf("expected ok=true from plugin backend, got %+v", resp)
	}
	if msg, _ := resp["message"].(string); msg != "SDK 连通校验通过" {
		t.Fatalf("unexpected plugin message: %+v", resp)
	}
}
