package auth

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/config"
)

type lookupFunc func(context.Context) (OriginPreferences, error)

func (f lookupFunc) LookupOriginPreferences(ctx context.Context) (OriginPreferences, error) {
	return f(ctx)
}

func testAuthenticator(lookup DynamicOriginLookup) *Authenticator {
	return New(config.Config{
		Listen:          "127.0.0.1:30002",
		BrowserSecret:   "browser-secret",
		ConnectorSecret: "connector-secret",
		AllowedOrigins:  []string{"http://configured.example/"},
	}, lookup)
}

func TestBrowserCredentialPrecedenceMatchesExistingContract(t *testing.T) {
	a := testAuthenticator(nil)
	req, _ := http.NewRequest(http.MethodGet, "http://service.test/private?token=browser-secret", nil)
	req.Header.Set("Authorization", "Bearer browser-secret")
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "wrong-cookie"})
	if a.IsBrowserAuthenticated(req) {
		t.Fatal("a non-empty invalid cookie must take precedence over bearer and query credentials")
	}

	for name, configure := range map[string]func(*http.Request){
		"bearer": func(req *http.Request) { req.Header.Set("Authorization", "Bearer browser-secret") },
		"query":  func(*http.Request) {},
	} {
		t.Run("empty cookie falls through to "+name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "http://service.test/private?token=browser-secret", nil)
			configure(req)
			req.AddCookie(&http.Cookie{Name: CookieName, Value: ""})
			if err := a.AuthorizeBrowser(req); err != nil {
				t.Fatalf("empty cookie blocked %s credential: %v", name, err)
			}
		})
	}
}

func TestAgentEmptyCookieFallsThroughWithoutChangingNonEmptyPrecedence(t *testing.T) {
	a := testAuthenticator(nil)
	req, _ := http.NewRequest(http.MethodGet, "http://service.test/private", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: ""})
	req.Header.Set("Authorization", "Bearer connector-secret")
	principal, failure := a.AuthorizeAgent(req)
	if failure != nil || principal != PrincipalConnector {
		t.Fatalf("empty cookie agent authorization = %q, %v", principal, failure)
	}

	req, _ = http.NewRequest(http.MethodGet, "http://service.test/private", nil)
	req.AddCookie(&http.Cookie{Name: CookieName, Value: "invalid"})
	req.Header.Set("Authorization", "Bearer connector-secret")
	if _, failure := a.AuthorizeAgent(req); failure == nil || failure.Status != http.StatusUnauthorized {
		t.Fatalf("non-empty invalid cookie did not retain precedence: %v", failure)
	}
}

func TestBrowserAndConnectorCredentialsRemainSeparate(t *testing.T) {
	a := testAuthenticator(nil)
	browser, _ := http.NewRequest(http.MethodGet, "http://service.test/private", nil)
	browser.Header.Set("Authorization", "Bearer browser-secret")
	if err := a.AuthorizeConnector(browser); err == nil || err.Status != http.StatusUnauthorized {
		t.Fatalf("browser credential authorized connector: %v", err)
	}

	connector, _ := http.NewRequest(http.MethodGet, "http://service.test/private?token=connector-secret", nil)
	connector.Header.Set("Authorization", "Bearer connector-secret")
	if err := a.AuthorizeConnector(connector); err != nil {
		t.Fatalf("connector bearer rejected: %v", err)
	}
	connector.Header.Del("Authorization")
	if err := a.AuthorizeConnector(connector); err == nil {
		t.Fatal("connector query credential must not be accepted")
	}

	agent, _ := http.NewRequest(http.MethodGet, "http://service.test/private", nil)
	agent.Header.Set("Authorization", "Bearer connector-secret")
	principal, err := a.AuthorizeAgent(agent)
	if err != nil || principal != PrincipalConnector {
		t.Fatalf("agent connector authorization = %q, %v", principal, err)
	}
}

func TestOriginValidationSupportsConfiguredDynamicSameHostAndLAN(t *testing.T) {
	lookup := lookupFunc(func(context.Context) (OriginPreferences, error) {
		return OriginPreferences{
			AllowedOrigins: []string{"https://dynamic.example/"},
			PublicURL:      "https://public.example/",
		}, nil
	})
	a := testAuthenticator(lookup)
	cases := []struct {
		origin string
		host   string
		want   bool
	}{
		{"", "service.test", true},
		{"http://configured.example", "service.test", true},
		{"https://dynamic.example", "service.test", true},
		{"https://public.example", "service.test", true},
		{"http://service.test", "service.test", true},
		{"https://ao.651971564.xyz", "ao.651971564.xyz", true},
		{"https://ao.651971564.xyz", "ao.651971564.xyz:443", true},
		{"https://ao.651971564.xyz:8443", "ao.651971564.xyz", false},
		// Non-HTTP(S) schemes must be rejected even on same host.
		{"file://service.test", "service.test", false},
		// Direct LAN IP same-host & same-IP Astrorder port.
		{"http://192.168.1.25:30002", "192.168.1.25:30002", true},
		{"http://192.168.1.25:30001", "192.168.1.25:30002", true},
		{"http://192.168.1.25:30002", "127.0.0.1:30002", true},
		{"http://10.1.2.3", "127.0.0.1:30002", true},
		{"http://169.254.1.2:30002", "127.0.0.1:30002", true},
		{"http://[fe80::1]:30002", "127.0.0.1:30002", true},
		// Cross-LAN-host and LAN-to-public-domain requests must be rejected.
		{"http://192.168.1.99:30002", "192.168.1.25:30002", false},
		{"http://192.168.1.25:30002", "ao.651971564.xyz", false},
		{"http://192.168.1.25:30002", "service.test", false},
		// Non-LAN documentation/public/CGNAT IPs must be rejected.
		{"http://192.0.2.10:30002", "127.0.0.1:30002", false},
		{"http://198.51.100.10:30002", "127.0.0.1:30002", false},
		{"http://203.0.113.10:30002", "127.0.0.1:30002", false},
		{"http://[2001:db8::1]:30002", "127.0.0.1:30002", false},
		{"http://[2001:20::1]:30002", "127.0.0.1:30002", false},
		{"http://[::ffff:192.0.2.1]:30002", "127.0.0.1:30002", false},
		{"http://[::ffff:8.8.8.8]:30002", "127.0.0.1:30002", false},
		{"http://[::ffff:100.64.0.1]:30002", "127.0.0.1:30002", false},
		{"http://[::ffff:192.0.0.9]:30002", "127.0.0.1:30002", false},
		{"http://100.64.0.1:30002", "127.0.0.1:30002", false},
		{"http://192.0.0.9:30002", "127.0.0.1:30002", false},
		// Arbitrary LAN port must be rejected.
		{"http://192.168.1.25:4444", "192.168.1.25:30002", false},
		{"http://192.168.1.25:4444", "127.0.0.1:30002", false},
		{"https://evil.example", "service.test", false},
	}
	for _, tc := range cases {
		if got := a.IsAllowedOrigin(context.Background(), tc.origin, tc.host); got != tc.want {
			t.Errorf("IsAllowedOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}
}

func TestCORSAndForwardedHostHardening(t *testing.T) {
	a := testAuthenticator(nil)

	// 1. Reverse proxy domain (ao.651971564.xyz) via X-Forwarded-Host succeeds for Origin, CORS, and AuthorizeBrowser.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:30002/api/v1/sessions", nil)
	req.Host = "127.0.0.1:30002"
	req.Header.Set("X-Forwarded-Host", "ao.651971564.xyz")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("Origin", "https://ao.651971564.xyz")
	req.Header.Set("Authorization", "Bearer browser-secret")
	if !a.IsAllowedOriginForRequest(req) {
		t.Fatal("expected reverse-proxy X-Forwarded-Host origin to be allowed")
	}
	if !a.IsCORSOriginForRequest(req) {
		t.Fatal("expected reverse-proxy X-Forwarded-Host CORS origin to be allowed")
	}
	if err := a.AuthorizeBrowser(req); err != nil {
		t.Fatalf("AuthorizeBrowser behind reverse proxy failed: %v", err)
	}
	if got := EffectiveHost(req); got != "ao.651971564.xyz" {
		t.Fatalf("EffectiveHost = %q, want ao.651971564.xyz", got)
	}

	// 2. RFC 7239 Forwarded header host=... also works.
	fwdReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:30002/api/v1/sessions", nil)
	fwdReq.Host = "127.0.0.1:30002"
	fwdReq.Header.Set("Forwarded", `for=203.0.113.9;host="ao.651971564.xyz:443";proto=https`)
	fwdReq.Header.Set("Origin", "https://ao.651971564.xyz")
	if !a.IsAllowedOriginForRequest(fwdReq) || !a.IsCORSOriginForRequest(fwdReq) {
		t.Fatal("expected RFC 7239 Forwarded host origin to be allowed")
	}

	// 3. Malformed X-Forwarded-Host must be ignored (cannot poison host matching).
	badFwd := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:30002/api/v1/sessions", nil)
	badFwd.Header.Set("X-Forwarded-Host", "evil.example/path")
	badFwd.Header.Set("Origin", "https://evil.example")
	if a.IsAllowedOriginForRequest(badFwd) || a.IsCORSOriginForRequest(badFwd) {
		t.Fatal("malformed X-Forwarded-Host must not authorize evil origin")
	}

	// 4. CORS boundary tightening: arbitrary RFC1918 ports & cross-LAN hosts must be rejected,
	// while loopback, same-host LAN IP, and reverse-proxy domain stay allowed.
	corsCases := []struct {
		origin string
		host   string
		want   bool
	}{
		{"http://localhost:5173", "127.0.0.1:30002", true},
		{"http://127.0.0.1:30001", "127.0.0.1:30002", true},
		{"https://ao.651971564.xyz", "ao.651971564.xyz", true},
		{"http://192.168.1.25:30002", "192.168.1.25:30002", true},
		{"http://192.168.1.25:30001", "192.168.1.25:30002", true},
		{"http://192.168.1.25:30002", "127.0.0.1:30002", true},
		{"http://192.168.1.25:8888", "192.168.1.25:30002", false},
		{"http://10.20.30.40:9999", "127.0.0.1:30002", false},
		{"http://192.168.1.99:30002", "192.168.1.25:30002", false},
		{"http://192.168.1.25:30002", "ao.651971564.xyz", false},
		{"https://evil.example", "ao.651971564.xyz", false},
	}
	for _, tc := range corsCases {
		if got := a.IsCORSOrigin(context.Background(), tc.origin, tc.host); got != tc.want {
			t.Errorf("IsCORSOrigin(%q, %q) = %v, want %v", tc.origin, tc.host, got, tc.want)
		}
	}

	// 5. AuthorizeAgent rejects evil browser Origin even with valid ConnectorSecret.
	evilAgent := httptest.NewRequest(http.MethodPost, "https://ao.651971564.xyz/api/v1/agent/invoke", nil)
	evilAgent.Header.Set("Authorization", "Bearer connector-secret")
	evilAgent.Header.Set("Origin", "https://evil.example")
	if _, err := a.AuthorizeAgent(evilAgent); err == nil || err.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for connector request with evil Origin, got %v", err)
	}
}

func TestDynamicBrowserCookieSecureFlag(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(*http.Request)
		wantSecure bool
	}{
		{
			name:       "plain_http",
			setup:      func(*http.Request) {},
			wantSecure: false,
		},
		{
			name:       "direct_tls",
			setup:      func(r *http.Request) { r.TLS = &tls.ConnectionState{} },
			wantSecure: true,
		},
		{
			name:       "x_forwarded_proto_https",
			setup:      func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") },
			wantSecure: true,
		},
		{
			name:       "x_forwarded_proto_chain",
			setup:      func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https, http") },
			wantSecure: true,
		},
		{
			name:       "x_forwarded_proto_http",
			setup:      func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
			wantSecure: false,
		},
		{
			name:       "x_forwarded_ssl_on",
			setup:      func(r *http.Request) { r.Header.Set("X-Forwarded-Ssl", "on") },
			wantSecure: true,
		},
		{
			name:       "rfc7239_forwarded_https",
			setup:      func(r *http.Request) { r.Header.Set("Forwarded", "for=1.2.3.4;proto=https;host=ao.651971564.xyz") },
			wantSecure: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:30002/api/v1/auth/session", nil)
			tc.setup(req)
			if got := IsSecureRequest(req); got != tc.wantSecure {
				t.Fatalf("IsSecureRequest = %v, want %v", got, tc.wantSecure)
			}
			rec := httptest.NewRecorder()
			SetBrowserCookie(rec, req, "browser-secret")
			cookies := rec.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatalf("expected 1 cookie, got %d", len(cookies))
			}
			c := cookies[0]
			if c.Name != CookieName || c.Value != "browser-secret" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != tc.wantSecure {
				t.Fatalf("unexpected cookie: %+v (want Secure=%v)", c, tc.wantSecure)
			}
			delRec := httptest.NewRecorder()
			DeleteBrowserCookie(delRec, req)
			delCookies := delRec.Result().Cookies()
			if len(delCookies) != 1 || delCookies[0].MaxAge != -1 || delCookies[0].Secure != tc.wantSecure {
				t.Fatalf("unexpected delete cookie: %+v", delCookies)
			}
		})
	}
}

func TestLoginRateLimitingAndProxyClientIP(t *testing.T) {
	a := testAuthenticator(nil)
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	a.nowFunc = func() time.Time { return now }

	makeReq := func(remoteAddr, xff string) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:30002/api/v1/auth/session", nil)
		req.RemoteAddr = remoteAddr
		req.Header.Set("Origin", "http://configured.example")
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		return req
	}

	// 1. Public RemoteAddr cannot bypass rate limiting by rotating X-Forwarded-For.
	for i := 0; i < loginMaxFailures; i++ {
		req := makeReq("203.0.113.55:41000", "1.2.3."+string(rune('1'+i)))
		if _, err := a.VerifyBrowserLogin(req, "wrong"); err == nil || err.Status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %v", i+1, err)
		}
	}
	// Next attempt from same public IP (even with valid secret!) must be 429 locked out.
	retryAfter, err := a.VerifyBrowserLogin(makeReq("203.0.113.55:41001", "9.9.9.9"), "browser-secret")
	if err == nil || err.Status != http.StatusTooManyRequests || retryAfter <= 0 {
		t.Fatalf("expected 429 lockout with retryAfter>0, got retry=%v err=%v", retryAfter, err)
	}

	// 2. Different client IP behind loopback reverse proxy is unaffected and honors X-Forwarded-For.
	proxyGood := makeReq("127.0.0.1:50000", "198.51.100.77")
	if ClientIP(proxyGood) != "198.51.100.77" {
		t.Fatalf("expected proxy ClientIP=198.51.100.77, got %q", ClientIP(proxyGood))
	}
	if _, err := a.VerifyBrowserLogin(proxyGood, "browser-secret"); err != nil {
		t.Fatalf("expected clean IP behind proxy to login, got %v", err)
	}

	// 3. After lockout window expires, exponential backoff doubles on second violation and clears on success.
	now = now.Add(loginLockoutBase + time.Second)
	if allowed, _ := a.CheckLoginRateLimit(makeReq("203.0.113.55:41002", "")); !allowed {
		t.Fatal("expected lockout to expire after base duration")
	}
	for i := 0; i < loginMaxFailures; i++ {
		_, _ = a.VerifyBrowserLogin(makeReq("203.0.113.55:41003", ""), "wrong")
	}
	retry2, err2 := a.VerifyBrowserLogin(makeReq("203.0.113.55:41004", ""), "wrong")
	if err2 == nil || err2.Status != http.StatusTooManyRequests || retry2 < 2*loginLockoutBase-time.Second {
		t.Fatalf("expected doubled backoff >= %v, got retry=%v err=%v", 2*loginLockoutBase, retry2, err2)
	}
	now = now.Add(retry2 + time.Second)
	if _, err := a.VerifyBrowserLogin(makeReq("203.0.113.55:41005", ""), "browser-secret"); err != nil {
		t.Fatalf("expected login success after expiry, got %v", err)
	}
}

func TestSignedCallerTokenLifecycle(t *testing.T) {
	a := testAuthenticator(nil)
	now := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	a.nowFunc = func() time.Time { return now }

	tok, err := a.IssueCallerToken(CallerClaims{
		AgentID:      "local-codex",
		SessionID:    "sess-bot-1",
		ConnectionID: "local",
		ProfileName:  "default",
		Runtime:      "codex",
		Workspace:    "/work/bot-a",
	}, 10*time.Minute)
	if err != nil {
		t.Fatalf("IssueCallerToken failed: %v", err)
	}
	if !strings.HasPrefix(tok, CallerTokenPrefix) {
		t.Fatalf("unexpected token prefix: %q", tok)
	}

	// Valid request via Authorization Bearer returns PrincipalConnector + verified claims.
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:30002/api/v1/agent/invoke", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	principal, claims, authErr := a.AuthorizeAgentCaller(req)
	if authErr != nil || principal != PrincipalConnector || claims == nil || claims.SessionID != "sess-bot-1" || claims.Workspace != "/work/bot-a" {
		t.Fatalf("AuthorizeAgentCaller = %q, %+v, %v", principal, claims, authErr)
	}

	// Tampered token must be rejected 401.
	tampered := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:30002/api/v1/agent/invoke", nil)
	tampered.Header.Set("Authorization", "Bearer "+tok+"x")
	if _, _, authErr := a.AuthorizeAgentCaller(tampered); authErr == nil || authErr.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered caller token, got %v", authErr)
	}

	// Expired token must be rejected 401.
	now = now.Add(11 * time.Minute)
	if _, _, authErr := a.AuthorizeAgentCaller(req); authErr == nil || authErr.Status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired caller token, got %v", authErr)
	}
}

func TestMissingBrowserConfigurationFailsClosed(t *testing.T) {
	a := New(config.Config{}, nil)
	req, _ := http.NewRequest(http.MethodGet, "http://service.test/private", nil)
	if err := a.AuthorizeBrowser(req); err == nil || err.Status != http.StatusServiceUnavailable {
		t.Fatalf("AuthorizeBrowser error = %v", err)
	}
}
