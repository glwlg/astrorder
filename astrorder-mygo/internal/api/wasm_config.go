package api

import (
	"log"
	"net"
	"net/url"
	"strings"
)

// ValidateBrowserAPIURL strictly validates an ?api= / ?backend= override URL in
// browser WASM builds so a crafted link (e.g. https://astrorder.host/?api=https://evil.tld)
// can never redirect authenticated requests and exfiltrate the localStorage master secret.
//
// Only the following targets are allowed:
//   - Empty or root-relative "/" (same-origin)
//   - Exact same-origin as pageOrigin (matching scheme, host, and effective port)
//   - Local loopback addresses (localhost, 127.0.0.0/8, ::1) over http/https
//
// All third-party external domains, non-same-origin LAN IPs, userinfo credentials,
// non-http(s) schemes, protocol-relative URLs, and malformed values are rejected.
func ValidateBrowserAPIURL(rawURL, pageOrigin string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || trimmed == "/" {
		return "", true
	}
	if strings.ContainsAny(trimmed, "\\\r\n\x00") || strings.HasPrefix(trimmed, "//") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	if u.User != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := u.Hostname()
	if u.Host == "" || host == "" {
		return "", false
	}

	normalized := normalizeBrowserBaseURL(u)
	if isSameOriginURL(u, pageOrigin) || isLoopbackHostname(host) {
		return normalized, true
	}
	return "", false
}

// ShouldReuseBrowserStoredToken reports whether a browser WASM session may safely
// attach a token loaded from window.localStorage to requests targeting validatedBaseURL.
// Same-origin targets and local-dev loopback->loopback targets may reuse the stored token;
// cross-origin loopback overrides from a remote page origin require an explicit ?token=.
func ShouldReuseBrowserStoredToken(validatedBaseURL, pageOrigin string) bool {
	if strings.TrimSpace(validatedBaseURL) == "" {
		return true
	}
	u, err := url.Parse(validatedBaseURL)
	if err != nil {
		return false
	}
	if isSameOriginURL(u, pageOrigin) {
		return true
	}
	if !isLoopbackHostname(u.Hostname()) {
		return false
	}
	orig, err := url.Parse(strings.TrimSpace(pageOrigin))
	if err != nil {
		return false
	}
	return isLoopbackHostname(orig.Hostname())
}

// DiscoverBrowserConfig parses browser WASM query parameters and optional localStorage
// fallback with strict same-origin / loopback enforcement on ?api= / ?backend=.
// Returns the resolved Config and whether a ?token= query parameter was present (so the
// caller can scrub it from window.history).
func DiscoverBrowserConfig(search, pageOrigin string, readStorage func(key string) string) (Config, bool) {
	baseURL := ""
	token := ""
	hadQueryToken := false
	if q, err := url.ParseQuery(strings.TrimPrefix(search, "?")); err == nil {
		if rawAPI := firstNonEmpty(q.Get("api"), q.Get("backend")); rawAPI != "" {
			if validated, ok := ValidateBrowserAPIURL(rawAPI, pageOrigin); ok {
				baseURL = validated
			} else {
				log.Printf("api: rejected untrusted browser ?api=/?backend= override %q for origin %q", rawAPI, pageOrigin)
			}
		}
		if t := strings.TrimSpace(q.Get("token")); t != "" {
			token = t
			hadQueryToken = true
		}
	}
	if token == "" && readStorage != nil && ShouldReuseBrowserStoredToken(baseURL, pageOrigin) {
		for _, key := range []string{"astrorder:token", "astrorder_token"} {
			if s := strings.TrimSpace(readStorage(key)); s != "" {
				token = s
				break
			}
		}
	}
	return Config{
		BaseURL: baseURL,
		Token:   token,
	}, hadQueryToken
}

// SanitizeBrowserConfig enforces browser WASM BaseURL origin/loopback validation as
// defense-in-depth after launch options and discovery are merged in main().
func SanitizeBrowserConfig(cfg *Config) {
	if cfg == nil || !allowRelativeBaseURL {
		return
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return
	}
	pageOrigin := browserOriginFallback()
	if validated, ok := ValidateBrowserAPIURL(cfg.BaseURL, pageOrigin); ok {
		cfg.BaseURL = validated
		return
	}
	log.Printf("api: cleared untrusted browser BaseURL %q for origin %q", cfg.BaseURL, pageOrigin)
	cfg.BaseURL = ""
}

func normalizeBrowserBaseURL(u *url.URL) string {
	clean := url.URL{
		Scheme: strings.ToLower(u.Scheme),
		Host:   u.Host,
		Path:   strings.TrimRight(u.Path, "/"),
	}
	return strings.TrimRight(clean.String(), "/")
}

func isSameOriginURL(target *url.URL, pageOrigin string) bool {
	if target == nil || strings.TrimSpace(pageOrigin) == "" {
		return false
	}
	orig, err := url.Parse(strings.TrimSpace(pageOrigin))
	if err != nil || orig.Host == "" || orig.Hostname() == "" {
		return false
	}
	tScheme := strings.ToLower(target.Scheme)
	oScheme := strings.ToLower(orig.Scheme)
	if (tScheme != "http" && tScheme != "https") || tScheme != oScheme {
		return false
	}
	if !strings.EqualFold(target.Hostname(), orig.Hostname()) {
		return false
	}
	return effectiveURLPort(target) == effectiveURLPort(orig)
}

func effectiveURLPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(u.Scheme, "http") {
		return "80"
	}
	return ""
}

func isLoopbackHostname(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
