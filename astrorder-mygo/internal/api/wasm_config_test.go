package api

import "testing"

func TestValidateBrowserAPIURL(t *testing.T) {
	const prodOrigin = "https://ao.651971564.xyz"

	allowedCases := []struct {
		name   string
		raw    string
		origin string
		want   string
	}{
		{"empty", "", prodOrigin, ""},
		{"slash", "/", prodOrigin, ""},
		{"same origin exact", "https://ao.651971564.xyz", prodOrigin, "https://ao.651971564.xyz"},
		{"same origin explicit 443", "https://ao.651971564.xyz:443/", prodOrigin, "https://ao.651971564.xyz:443"},
		{"same origin subpath strips query", "https://ao.651971564.xyz/sub/?foo=1#bar", prodOrigin, "https://ao.651971564.xyz/sub"},
		{"same origin LAN", "http://192.168.1.10:30002", "http://192.168.1.10:30002", "http://192.168.1.10:30002"},
		{"loopback ipv4", "http://127.0.0.1:30002/", prodOrigin, "http://127.0.0.1:30002"},
		{"loopback localhost", "http://localhost:30002", prodOrigin, "http://localhost:30002"},
		{"loopback ipv6", "http://[::1]:30002", prodOrigin, "http://[::1]:30002"},
		{"loopback 127/8 https", "https://127.0.0.5:8443", prodOrigin, "https://127.0.0.5:8443"},
	}
	for _, tc := range allowedCases {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			got, ok := ValidateBrowserAPIURL(tc.raw, tc.origin)
			if !ok || got != tc.want {
				t.Fatalf("ValidateBrowserAPIURL(%q, %q) = (%q, %v), want (%q, true)", tc.raw, tc.origin, got, ok, tc.want)
			}
		})
	}

	rejectedCases := []struct {
		name   string
		raw    string
		origin string
	}{
		{"external domain", "https://attacker.tld", prodOrigin},
		{"subdomain spoof", "https://ao.651971564.xyz.attacker.tld", prodOrigin},
		{"localhost prefix spoof", "http://localhost.evil.com", prodOrigin},
		{"loopback prefix spoof", "http://127.0.0.1.evil.com", prodOrigin},
		{"userinfo spoof", "http://127.0.0.1@evil.com", prodOrigin},
		{"userinfo same origin", "https://user:pass@ao.651971564.xyz", prodOrigin},
		{"cross origin LAN", "http://192.168.1.99:30002", prodOrigin},
		{"scheme downgrade", "http://ao.651971564.xyz", prodOrigin},
		{"different port same host", "https://ao.651971564.xyz:8443", prodOrigin},
		{"protocol relative", "//evil.com", prodOrigin},
		{"backslash bypass", `https://evil.com\127.0.0.1`, prodOrigin},
		{"javascript scheme", "javascript:alert(1)", prodOrigin},
		{"file scheme", "file:///etc/passwd", prodOrigin},
		{"zero addr", "http://0.0.0.0:30002", prodOrigin},
		{"metadata ip", "http://169.254.169.254", prodOrigin},
		{"control char", "http://127.0.0.1:30002\r\nX-Injected: 1", prodOrigin},
	}
	for _, tc := range rejectedCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			got, ok := ValidateBrowserAPIURL(tc.raw, tc.origin)
			if ok || got != "" {
				t.Fatalf("ValidateBrowserAPIURL(%q, %q) = (%q, %v), want (\"\", false)", tc.raw, tc.origin, got, ok)
			}
		})
	}
}

func TestDiscoverBrowserConfigBlocksTokenExfiltration(t *testing.T) {
	storage := func(key string) string {
		if key == "astrorder:token" {
			return "master-browser-secret"
		}
		return ""
	}

	// 1. Phishing link with ?api=https://attacker.tld must NOT direct requests to attacker.tld.
	cfg, hadTok := DiscoverBrowserConfig("?api=https://attacker.tld", "https://ao.651971564.xyz", storage)
	if cfg.BaseURL != "" {
		t.Fatalf("phishing ?api= accepted: BaseURL=%q, want empty same-origin", cfg.BaseURL)
	}
	if cfg.Token != "master-browser-secret" || hadTok {
		t.Fatalf("unexpected token result: cfg=%+v hadTok=%v", cfg, hadTok)
	}

	// 2. Phishing link with ?backend=https://attacker.tld is equally rejected.
	cfg2, _ := DiscoverBrowserConfig("?backend=https://attacker.tld", "https://ao.651971564.xyz", storage)
	if cfg2.BaseURL != "" {
		t.Fatalf("phishing ?backend= accepted: BaseURL=%q, want empty", cfg2.BaseURL)
	}

	// 3. Cross-origin loopback override from a remote origin is allowed as BaseURL,
	//    but must NOT automatically leak the remote origin's localStorage master secret.
	cfg3, _ := DiscoverBrowserConfig("?api=http://127.0.0.1:9999", "https://ao.651971564.xyz", storage)
	if cfg3.BaseURL != "http://127.0.0.1:9999" {
		t.Fatalf("loopback BaseURL = %q, want http://127.0.0.1:9999", cfg3.BaseURL)
	}
	if cfg3.Token != "" {
		t.Fatalf("cross-origin loopback leaked remote localStorage token: %q", cfg3.Token)
	}

	// 4. Local development loopback -> loopback preserves localStorage token convenience.
	cfg4, _ := DiscoverBrowserConfig("?api=http://127.0.0.1:30002", "http://localhost:30001", storage)
	if cfg4.BaseURL != "http://127.0.0.1:30002" || cfg4.Token != "master-browser-secret" {
		t.Fatalf("local dev loopback discovery = %+v", cfg4)
	}

	// 5. Same-origin ?api= preserves localStorage token; explicit ?token= flags history scrub.
	cfg5, hadTok5 := DiscoverBrowserConfig("?api=https://ao.651971564.xyz&token=explicit-tok", "https://ao.651971564.xyz", storage)
	if cfg5.BaseURL != "https://ao.651971564.xyz" || cfg5.Token != "explicit-tok" || !hadTok5 {
		t.Fatalf("same-origin explicit token discovery = %+v hadTok=%v", cfg5, hadTok5)
	}
}
