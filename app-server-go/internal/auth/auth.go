// Package auth implements Astrorder browser and connector authentication.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/config"
)

const (
	CookieName         = "astrorder_session"
	CallerTokenHeader  = "X-Astrorder-Caller-Token"
	CallerTokenPrefix  = "aoc1."
	defaultCookieAge   = 60 * 60 * 24 * 30
	loginMaxFailures   = 10
	loginFailureWindow = 5 * time.Minute
	loginLockoutBase   = 1 * time.Minute
	loginLockoutMax    = 15 * time.Minute
	loginMaxEntries    = 4096
)

// CallerClaims represents cryptographically bound caller session identity
// carried in a signed per-session caller token (aoc1.<payload>.<sig>).
type CallerClaims struct {
	AgentID      string `json:"agent_id"`
	SessionID    string `json:"session_id"`
	ConnectionID string `json:"connection_id"`
	ProfileName  string `json:"profile_name"`
	Runtime      string `json:"runtime"`
	Workspace    string `json:"workspace,omitempty"`
	IssuedAt     int64  `json:"iat"`
	ExpiresAt    int64  `json:"exp"`
}

type Principal string

const (
	PrincipalBrowser   Principal = "browser"
	PrincipalConnector Principal = "connector"
)

// OriginPreferences is the dynamic network preference projection needed by
// authentication. Its implementation remains owned by the future store layer.
type OriginPreferences struct {
	AllowedOrigins []string
	PublicURL      string
}

// DynamicOriginLookup supplies current network preferences without making the
// P4 foundation a persistence owner.
type DynamicOriginLookup interface {
	LookupOriginPreferences(context.Context) (OriginPreferences, error)
}

// OriginLookupFunc adapts a function to DynamicOriginLookup.
type OriginLookupFunc func(context.Context) (OriginPreferences, error)

func (f OriginLookupFunc) LookupOriginPreferences(ctx context.Context) (OriginPreferences, error) {
	return f(ctx)
}

// Error is an authentication failure with the existing HTTP status/detail
// contract.
type Error struct {
	Status int
	Detail string
}

func (e *Error) Error() string { return e.Detail }

type loginAttemptState struct {
	failures    []time.Time
	lockedUntil time.Time
	lockouts    int
	lastSeen    time.Time
}

// Authenticator is safe for concurrent use when its injected lookup is safe for
// concurrent use.
type Authenticator struct {
	config      config.Config
	lookup      DynamicOriginLookup
	wsMu        sync.Mutex
	wsTickets   map[string]time.Time
	loginMu     sync.Mutex
	loginStates map[string]*loginAttemptState
	nowFunc     func() time.Time
}

const (
	wsTicketTTLSeconds = 60
	wsTicketMaxEntries = 256
)

func New(cfg config.Config, lookup DynamicOriginLookup) *Authenticator {
	return &Authenticator{
		config:      cfg,
		lookup:      lookup,
		wsTickets:   make(map[string]time.Time),
		loginStates: make(map[string]*loginAttemptState),
		nowFunc:     time.Now,
	}
}

func (a *Authenticator) now() time.Time {
	if a != nil && a.nowFunc != nil {
		return a.nowFunc()
	}
	return time.Now()
}

// IsSecureRequest reports whether the incoming request arrived over HTTPS,
// either directly via TLS or via a reverse proxy forwarding HTTPS headers.
func IsSecureRequest(request *http.Request) bool {
	if request == nil {
		return false
	}
	if request.TLS != nil {
		return true
	}
	if proto := firstHeaderToken(request.Header.Get("X-Forwarded-Proto")); strings.EqualFold(proto, "https") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(request.Header.Get("X-Forwarded-Ssl")), "on") {
		return true
	}
	if strings.EqualFold(forwardedParam(request.Header.Get("Forwarded"), "proto"), "https") {
		return true
	}
	return false
}

// NewBrowserCookie constructs the browser session cookie with HttpOnly,
// SameSite=Lax, and a Secure flag dynamically derived from TLS / X-Forwarded-Proto.
func NewBrowserCookie(request *http.Request, token string) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   defaultCookieAge,
		HttpOnly: true,
		Secure:   IsSecureRequest(request),
		SameSite: http.SameSiteLaxMode,
	}
}

// SetBrowserCookie writes the authenticated browser session cookie.
func SetBrowserCookie(w http.ResponseWriter, request *http.Request, token string) {
	http.SetCookie(w, NewBrowserCookie(request, token))
}

// DeleteBrowserCookie clears the browser session cookie with matching attributes.
func DeleteBrowserCookie(w http.ResponseWriter, request *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
		HttpOnly: true,
		Secure:   IsSecureRequest(request),
		SameSite: http.SameSiteLaxMode,
	})
}

// ClientIP extracts the caller IP for rate limiting. Proxy forwarding headers
// (X-Forwarded-For / X-Real-IP) are honored only when RemoteAddr is a local or
// private reverse proxy address so direct internet clients cannot spoof IPs.
func ClientIP(request *http.Request) string {
	if request == nil {
		return "unknown"
	}
	remote := extractIP(request.RemoteAddr)
	if remote != nil && (remote.IsLoopback() || isLANPrivateIP(remote)) {
		if xff := request.Header.Get("X-Forwarded-For"); xff != "" {
			if forwarded := extractIP(firstHeaderToken(xff)); forwarded != nil {
				return forwarded.String()
			}
		}
		if xri := strings.TrimSpace(request.Header.Get("X-Real-IP")); xri != "" {
			if realIP := extractIP(xri); realIP != nil {
				return realIP.String()
			}
		}
	}
	if remote != nil {
		return remote.String()
	}
	trimmed := strings.TrimSpace(request.RemoteAddr)
	if trimmed == "" {
		return "unknown"
	}
	return trimmed
}

// CheckLoginRateLimit reports whether the caller IP may attempt login. When
// rate-limited, allowed is false and retryAfter indicates how long to wait.
func (a *Authenticator) CheckLoginRateLimit(request *http.Request) (allowed bool, retryAfter time.Duration) {
	if a == nil {
		return true, 0
	}
	ip := ClientIP(request)
	now := a.now()
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginStates == nil {
		return true, 0
	}
	st, ok := a.loginStates[ip]
	if !ok {
		return true, 0
	}
	if now.Before(st.lockedUntil) {
		return false, st.lockedUntil.Sub(now)
	}
	return true, 0
}

// RecordLoginFailure records a failed login attempt for the caller IP and
// activates progressive lockout once the sliding-window failure budget is exceeded.
func (a *Authenticator) RecordLoginFailure(request *http.Request) {
	if a == nil {
		return
	}
	ip := ClientIP(request)
	now := a.now()
	cutoff := now.Add(-loginFailureWindow)

	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginStates == nil {
		a.loginStates = make(map[string]*loginAttemptState)
	}
	a.pruneLoginStatesLocked(now, cutoff)

	st, ok := a.loginStates[ip]
	if !ok {
		if len(a.loginStates) >= loginMaxEntries {
			a.evictOldestLoginStateLocked()
		}
		st = &loginAttemptState{}
		a.loginStates[ip] = st
	}
	kept := st.failures[:0]
	for _, ts := range st.failures {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	st.failures = kept
	st.lastSeen = now

	if len(st.failures) >= loginMaxFailures {
		st.lockouts++
		backoff := loginLockoutBase
		for i := 1; i < st.lockouts && backoff < loginLockoutMax; i++ {
			backoff *= 2
		}
		if backoff > loginLockoutMax {
			backoff = loginLockoutMax
		}
		st.lockedUntil = now.Add(backoff)
		st.failures = nil
	}
}

// RecordLoginSuccess clears accumulated login failures for the caller IP.
func (a *Authenticator) RecordLoginSuccess(request *http.Request) {
	if a == nil {
		return
	}
	ip := ClientIP(request)
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if a.loginStates != nil {
		delete(a.loginStates, ip)
	}
}

// VerifyBrowserLogin validates configuration, origin, brute-force rate limit,
// and browser secret in constant time, recording login outcomes automatically.
func (a *Authenticator) VerifyBrowserLogin(request *http.Request, token string) (time.Duration, *Error) {
	if a == nil || a.config.BrowserSecret == "" {
		return 0, &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
	}
	if !a.IsAllowedOriginForRequest(request) {
		return 0, &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
	}
	if allowed, retryAfter := a.CheckLoginRateLimit(request); !allowed {
		return retryAfter, &Error{Status: http.StatusTooManyRequests, Detail: "Too many failed login attempts; please retry later"}
	}
	if !matches(token, a.config.BrowserSecret) {
		a.RecordLoginFailure(request)
		return 0, &Error{Status: http.StatusUnauthorized, Detail: "Invalid authentication token"}
	}
	a.RecordLoginSuccess(request)
	return 0, nil
}

func (a *Authenticator) pruneLoginStatesLocked(now, cutoff time.Time) {
	for key, st := range a.loginStates {
		if now.Before(st.lockedUntil) {
			continue
		}
		if !st.lastSeen.After(cutoff) {
			delete(a.loginStates, key)
		}
	}
}

func (a *Authenticator) evictOldestLoginStateLocked() {
	var oldestKey string
	var oldestTime time.Time
	for key, st := range a.loginStates {
		if oldestKey == "" || st.lastSeen.Before(oldestTime) {
			oldestKey = key
			oldestTime = st.lastSeen
		}
	}
	if oldestKey != "" {
		delete(a.loginStates, oldestKey)
	}
}

// IssueCallerToken signs a short-lived HMAC-SHA256 caller token bound to a
// specific (agent_id, session_id, connection_id, profile_name, runtime, workspace).
func (a *Authenticator) IssueCallerToken(claims CallerClaims, ttl time.Duration) (string, error) {
	if a == nil || a.config.ConnectorSecret == "" {
		return "", errors.New("connector secret is not configured")
	}
	if strings.TrimSpace(claims.AgentID) == "" ||
		strings.TrimSpace(claims.SessionID) == "" ||
		strings.TrimSpace(claims.ConnectionID) == "" ||
		strings.TrimSpace(claims.ProfileName) == "" ||
		strings.TrimSpace(claims.Runtime) == "" {
		return "", errors.New("caller claims require agent_id, session_id, connection_id, profile_name, and runtime")
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	now := a.now().UTC()
	claims.IssuedAt = now.Unix()
	claims.ExpiresAt = now.Add(ttl).Unix()
	rawPayload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(rawPayload)
	sig := computeCallerMAC(a.config.ConnectorSecret, encodedPayload)
	return CallerTokenPrefix + encodedPayload + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyCallerToken validates an HMAC-SHA256 caller token issued by IssueCallerToken.
func (a *Authenticator) VerifyCallerToken(token string) (*CallerClaims, error) {
	if a == nil || a.config.ConnectorSecret == "" {
		return nil, errors.New("connector secret is not configured")
	}
	if !strings.HasPrefix(token, CallerTokenPrefix) {
		return nil, errors.New("invalid caller token prefix")
	}
	body := strings.TrimPrefix(token, CallerTokenPrefix)
	encodedPayload, encodedSig, ok := strings.Cut(body, ".")
	if !ok || encodedPayload == "" || encodedSig == "" || strings.Contains(encodedSig, ".") {
		return nil, errors.New("malformed caller token")
	}
	providedSig, err := base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil {
		return nil, errors.New("invalid caller token signature encoding")
	}
	expectedSig := computeCallerMAC(a.config.ConnectorSecret, encodedPayload)
	if !hmac.Equal(providedSig, expectedSig) {
		return nil, errors.New("invalid caller token signature")
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return nil, errors.New("invalid caller token payload encoding")
	}
	var claims CallerClaims
	if err := json.Unmarshal(rawPayload, &claims); err != nil {
		return nil, errors.New("invalid caller token payload")
	}
	if claims.ExpiresAt <= a.now().UTC().Unix() {
		return nil, errors.New("caller token expired")
	}
	if strings.TrimSpace(claims.AgentID) == "" ||
		strings.TrimSpace(claims.SessionID) == "" ||
		strings.TrimSpace(claims.ConnectionID) == "" ||
		strings.TrimSpace(claims.ProfileName) == "" ||
		strings.TrimSpace(claims.Runtime) == "" {
		return nil, errors.New("incomplete caller token claims")
	}
	return &claims, nil
}

func computeCallerMAC(secret, encodedPayload string) []byte {
	mac := hmac.New(sha256.New, []byte("astrorder-caller-v1:"+secret))
	_, _ = mac.Write([]byte(encodedPayload))
	return mac.Sum(nil)
}

// IssueWSTicket creates a short-lived, single-use ticket scoped strictly to
// browser WebSocket upgrades (never accepted by REST AuthorizeBrowser).
func (a *Authenticator) IssueWSTicket() (string, int, error) {
	if a.config.BrowserSecret == "" {
		return "", 0, errors.New("Authentication is not configured")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", 0, err
	}
	ticket := hex.EncodeToString(raw[:])
	now := time.Now()
	expiresAt := now.Add(wsTicketTTLSeconds * time.Second)

	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.wsTickets == nil {
		a.wsTickets = make(map[string]time.Time)
	}
	for existing, exp := range a.wsTickets {
		if !now.Before(exp) {
			delete(a.wsTickets, existing)
		}
	}
	for len(a.wsTickets) >= wsTicketMaxEntries {
		var oldestKey string
		var oldestExp time.Time
		for existing, exp := range a.wsTickets {
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = existing
				oldestExp = exp
			}
		}
		if oldestKey == "" {
			break
		}
		delete(a.wsTickets, oldestKey)
	}
	a.wsTickets[ticket] = expiresAt
	return ticket, wsTicketTTLSeconds, nil
}

func (a *Authenticator) consumeWSTicket(ticket string) bool {
	if len(ticket) != 64 {
		return false
	}
	now := time.Now()
	a.wsMu.Lock()
	defer a.wsMu.Unlock()
	if a.wsTickets == nil {
		return false
	}
	exp, ok := a.wsTickets[ticket]
	if !ok {
		return false
	}
	delete(a.wsTickets, ticket)
	return now.Before(exp)
}

func (a *Authenticator) AuthorizeBrowser(request *http.Request) *Error {
	if a.config.BrowserSecret == "" {
		return &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
	}
	if !a.IsAllowedOriginForRequest(request) {
		return &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
	}
	if !matches(requestToken(request), a.config.BrowserSecret) {
		return &Error{Status: http.StatusUnauthorized, Detail: "Authentication required"}
	}
	return nil
}

// AuthorizeBrowserWebSocket validates browser WebSocket upgrades via standard
// cookie/Bearer/query credentials or a short-lived single-use WS ticket issued
// by POST /api/v1/auth/ws-ticket.
func (a *Authenticator) AuthorizeBrowserWebSocket(request *http.Request) *Error {
	if a.config.BrowserSecret == "" {
		return &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
	}
	if !a.IsAllowedOriginForRequest(request) {
		return &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
	}
	if matches(requestToken(request), a.config.BrowserSecret) {
		return nil
	}
	q := request.URL.Query()
	if a.consumeWSTicket(q.Get("token")) || a.consumeWSTicket(q.Get("ticket")) {
		return nil
	}
	return &Error{Status: http.StatusUnauthorized, Detail: "Authentication required"}
}

// AuthorizeConnector accepts only a connector Bearer credential and validates
// Origin. This is the external Connector WebSocket contract.
func (a *Authenticator) AuthorizeConnector(request *http.Request) *Error {
	if a.config.ConnectorSecret == "" {
		return &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
	}
	if !a.IsAllowedOriginForRequest(request) {
		return &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
	}
	if !matches(bearer(request.Header), a.config.ConnectorSecret) {
		return &Error{Status: http.StatusUnauthorized, Detail: "Authentication required"}
	}
	return nil
}

// AuthorizeAgentCaller authenticates an Agent API request and, when a signed
// per-session caller token (aoc1.*) is presented via X-Astrorder-Caller-Token
// or Authorization Bearer, returns the cryptographically verified CallerClaims.
func (a *Authenticator) AuthorizeAgentCaller(request *http.Request) (Principal, *CallerClaims, *Error) {
	if callerTok := strings.TrimSpace(request.Header.Get(CallerTokenHeader)); callerTok != "" {
		if a.config.ConnectorSecret == "" {
			return "", nil, &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
		}
		claims, err := a.VerifyCallerToken(callerTok)
		if err != nil {
			return "", nil, &Error{Status: http.StatusUnauthorized, Detail: "Invalid caller token"}
		}
		if request.Header.Get("Origin") != "" && !a.IsAllowedOriginForRequest(request) {
			return "", nil, &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
		}
		return PrincipalConnector, claims, nil
	}

	token := requestToken(request)
	if strings.HasPrefix(token, CallerTokenPrefix) {
		if a.config.ConnectorSecret == "" {
			return "", nil, &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
		}
		claims, err := a.VerifyCallerToken(token)
		if err != nil {
			return "", nil, &Error{Status: http.StatusUnauthorized, Detail: "Invalid caller token"}
		}
		if request.Header.Get("Origin") != "" && !a.IsAllowedOriginForRequest(request) {
			return "", nil, &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
		}
		return PrincipalConnector, claims, nil
	}

	if matches(token, a.config.ConnectorSecret) {
		if request.Header.Get("Origin") != "" && !a.IsAllowedOriginForRequest(request) {
			return "", nil, &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
		}
		return PrincipalConnector, nil, nil
	}
	if matches(token, a.config.BrowserSecret) {
		if request.Header.Get("Origin") != "" && !a.IsAllowedOriginForRequest(request) {
			return "", nil, &Error{Status: http.StatusForbidden, Detail: "Origin is not allowed"}
		}
		return PrincipalBrowser, nil, nil
	}
	if a.config.BrowserSecret == "" && a.config.ConnectorSecret == "" {
		return "", nil, &Error{Status: http.StatusServiceUnavailable, Detail: "Authentication is not configured"}
	}
	return "", nil, &Error{Status: http.StatusUnauthorized, Detail: "Authentication required"}
}

// AuthorizeAgent preserves the existing cookie/Bearer/query credential order.
// Connector credentials take precedence; both browser and connector credentials
// with an Origin header receive origin validation.
func (a *Authenticator) AuthorizeAgent(request *http.Request) (Principal, *Error) {
	principal, _, err := a.AuthorizeAgentCaller(request)
	return principal, err
}

func (a *Authenticator) IsBrowserAuthenticated(request *http.Request) bool {
	return a.config.BrowserSecret != "" && matches(requestToken(request), a.config.BrowserSecret)
}

func (a *Authenticator) IsBrowserBearer(request *http.Request) bool {
	return a.config.BrowserSecret != "" && matches(bearer(request.Header), a.config.BrowserSecret)
}

// ForwardedHost extracts and validates the external host from reverse-proxy
// headers (X-Forwarded-Host or RFC 7239 Forwarded host=...). Returns "" when
// absent or syntactically invalid.
func ForwardedHost(request *http.Request) string {
	if request == nil {
		return ""
	}
	if raw := firstHeaderToken(request.Header.Get("X-Forwarded-Host")); raw != "" {
		if clean, ok := sanitizeHostHeader(raw); ok {
			return clean
		}
	}
	if raw := forwardedParam(request.Header.Get("Forwarded"), "host"); raw != "" {
		if clean, ok := sanitizeHostHeader(raw); ok {
			return clean
		}
	}
	return ""
}

// EffectiveHost returns the validated reverse-proxy host when present, falling
// back to request.Host.
func EffectiveHost(request *http.Request) string {
	if request == nil {
		return ""
	}
	if fwd := ForwardedHost(request); fwd != "" {
		return fwd
	}
	return strings.TrimSpace(request.Host)
}

// IsAllowedOriginForRequest validates the request's Origin against explicit
// allowlists, request.Host, reverse-proxy X-Forwarded-Host, and strict LAN rules.
func (a *Authenticator) IsAllowedOriginForRequest(request *http.Request) bool {
	if request == nil {
		return false
	}
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	if fwd := ForwardedHost(request); fwd != "" {
		if a.IsAllowedOrigin(request.Context(), origin, fwd) {
			return true
		}
	}
	return a.IsAllowedOrigin(request.Context(), origin, request.Host)
}

// IsCORSOriginForRequest validates CORS eligibility for an incoming request,
// honoring reverse-proxy X-Forwarded-Host alongside request.Host.
func (a *Authenticator) IsCORSOriginForRequest(request *http.Request) bool {
	if request == nil {
		return false
	}
	origin := request.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if fwd := ForwardedHost(request); fwd != "" {
		if a.IsCORSOrigin(request.Context(), origin, fwd) {
			return true
		}
	}
	return a.IsCORSOrigin(request.Context(), origin, request.Host)
}

func (a *Authenticator) IsAllowedOrigin(ctx context.Context, origin, host string) bool {
	if origin == "" {
		return true
	}
	normalized := normalizeOrigin(origin)
	for _, allowed := range a.allowedOrigins(ctx) {
		if normalized == normalizeOrigin(allowed) {
			return true
		}
	}

	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if hostMatches(parsed, host) {
		return true
	}

	hostname := parsed.Hostname()
	if strings.EqualFold(hostname, "localhost") {
		return a.isAllowedPort(parsed)
	}
	ip := net.ParseIP(hostname)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return a.isAllowedPort(parsed)
	}
	if !isLANPrivateIP(ip) {
		return false
	}
	if !a.isAllowedPort(parsed) {
		return false
	}
	return lanOriginMatchesTargetHost(ip, host)
}

// IsCORSOrigin validates whether origin may receive credentialed CORS headers.
// It permits explicit allowlist/PublicURL entries, exact same-host (including
// reverse-proxy X-Forwarded-Host domains), loopback, and same-host/local-proxy
// LAN IPs restricted to Astrorder/standard HTTP(S) ports.
func (a *Authenticator) IsCORSOrigin(ctx context.Context, origin, host string) bool {
	if strings.TrimSpace(origin) == "" {
		return false
	}
	normalized := normalizeOrigin(origin)
	for _, allowed := range a.allowedOrigins(ctx) {
		if normalized == normalizeOrigin(allowed) {
			return true
		}
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if hostMatches(parsed, host) {
		return true
	}
	hostname := parsed.Hostname()
	if strings.EqualFold(hostname, "localhost") {
		return true
	}
	ip := net.ParseIP(hostname)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if !isLANPrivateIP(ip) {
		return false
	}
	if !a.isAllowedPort(parsed) {
		return false
	}
	return lanOriginMatchesTargetHost(ip, host)
}

func (a *Authenticator) isAllowedPort(parsed *url.URL) bool {
	port, hasPort := originPort(parsed)
	if !hasPort {
		return true
	}
	if port == 80 || port == 443 || port == 30001 || port == 30002 {
		return true
	}
	_, configuredPort, err := net.SplitHostPort(a.config.Listen)
	return err == nil && configuredPort != "" && configuredPort == strconv.Itoa(port)
}

func (a *Authenticator) allowedOrigins(ctx context.Context) []string {
	origins := append([]string(nil), a.config.AllowedOrigins...)
	if a.lookup == nil {
		return origins
	}
	preferences, err := a.lookup.LookupOriginPreferences(ctx)
	if err != nil {
		return origins
	}
	origins = append(origins, preferences.AllowedOrigins...)
	if strings.TrimSpace(preferences.PublicURL) != "" {
		origins = append(origins, preferences.PublicURL)
	}
	return origins
}

func requestToken(request *http.Request) string {
	if cookie, err := request.Cookie(CookieName); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	if token := bearer(request.Header); token != "" {
		return token
	}
	return request.URL.Query().Get("token")
}

func bearer(header http.Header) string {
	value := header.Get("Authorization")
	if !strings.HasPrefix(value, "Bearer ") {
		return ""
	}
	return strings.TrimPrefix(value, "Bearer ")
}

func matches(token, secret string) bool {
	if token == "" || secret == "" || len(token) != len(secret) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}

var lanPrivateNetworks = mustIPNetworks(
	"10.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.168.0.0/16",
	"fc00::/7",
	"fe80::/10",
)

func isLANPrivateIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if mapped := ip.To4(); mapped != nil {
		ip = mapped
	}
	for _, network := range lanPrivateNetworks {
		if len(network.Mask) != len(ip) {
			continue
		}
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func mustIPNetworks(values ...string) []*net.IPNet {
	networks := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			panic("invalid private network table: " + value)
		}
		networks = append(networks, network)
	}
	return networks
}

func normalizeOrigin(value string) string {
	return strings.TrimSuffix(strings.TrimSpace(value), "/")
}

func originPort(parsed *url.URL) (int, bool) {
	raw := parsed.Port()
	if raw == "" {
		return 0, false
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		return 0, true
	}
	return port, true
}

func firstHeaderToken(raw string) string {
	if raw == "" {
		return ""
	}
	if first, _, ok := strings.Cut(raw, ","); ok {
		return strings.TrimSpace(first)
	}
	return strings.TrimSpace(raw)
}

func forwardedParam(headerValue, key string) string {
	first := firstHeaderToken(headerValue)
	if first == "" {
		return ""
	}
	for _, part := range strings.Split(first, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), key) {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"`)
		return strings.TrimSpace(v)
	}
	return ""
}

func sanitizeHostHeader(raw string) (string, bool) {
	candidate := strings.TrimSpace(raw)
	if candidate == "" || len(candidate) > 255 {
		return "", false
	}
	if strings.ContainsAny(candidate, " \t\r\n/\\@?#'\"") {
		return "", false
	}
	parsed, err := url.Parse("http://" + candidate)
	if err != nil || parsed.Host == "" || parsed.Hostname() == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	if portStr := parsed.Port(); portStr != "" {
		p, pErr := strconv.Atoi(portStr)
		if pErr != nil || p < 1 || p > 65535 {
			return "", false
		}
	}
	return parsed.Host, true
}

func canonicalHostForScheme(scheme, rawHost string) string {
	clean, ok := sanitizeHostHeader(rawHost)
	if !ok {
		return ""
	}
	hostName, port, err := net.SplitHostPort(clean)
	if err != nil {
		return strings.ToLower(clean)
	}
	if (strings.EqualFold(scheme, "http") && port == "80") || (strings.EqualFold(scheme, "https") && port == "443") {
		if strings.Contains(hostName, ":") {
			return "[" + strings.ToLower(hostName) + "]"
		}
		return strings.ToLower(hostName)
	}
	if strings.Contains(hostName, ":") {
		return "[" + strings.ToLower(hostName) + "]:" + port
	}
	return strings.ToLower(hostName) + ":" + port
}

func hostMatches(parsed *url.URL, rawHostHeader string) bool {
	if parsed == nil || parsed.Host == "" || strings.TrimSpace(rawHostHeader) == "" {
		return false
	}
	originHost := canonicalHostForScheme(parsed.Scheme, parsed.Host)
	if originHost == "" {
		return false
	}
	for _, candidate := range strings.Split(rawHostHeader, ",") {
		cand := canonicalHostForScheme(parsed.Scheme, candidate)
		if cand != "" && cand == originHost {
			return true
		}
	}
	return false
}

func lanOriginMatchesTargetHost(originIP net.IP, rawHostHeader string) bool {
	first := firstHeaderToken(rawHostHeader)
	if first == "" {
		return true
	}
	clean, ok := sanitizeHostHeader(first)
	if !ok {
		return false
	}
	parsed, err := url.Parse("http://" + clean)
	if err != nil {
		return false
	}
	targetHost := parsed.Hostname()
	if strings.EqualFold(targetHost, "localhost") {
		return true
	}
	targetIP := net.ParseIP(targetHost)
	if targetIP == nil {
		// Target is a named/public domain (e.g. ao.651971564.xyz): do not allow
		// unrelated LAN IPs to bypass origin/CORS isolation unless explicitly listed.
		return false
	}
	if targetIP.IsLoopback() {
		return true
	}
	return originIP.Equal(targetIP)
}

func extractIP(raw string) net.IP {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		trimmed = host
	}
	trimmed = strings.Trim(trimmed, "[]")
	return net.ParseIP(trimmed)
}
