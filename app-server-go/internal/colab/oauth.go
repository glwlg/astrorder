package colab

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/pluginhost"
)

const (
	// Official public InstalledApp OAuth client shipped by googlecolab/google-colab-cli (Apache-2.0)
	// and Google Cloud SDK, paired with Google's registered remote copy-paste redirect URI.
	oauthClientID     = "764086051850-6qr4p6gpi6hn506pt8ejuq83di341hur.apps.googleusercontent.com"
	oauthClientSecret = "d-FL95Q19q7MQmFpd7hHD0Ty"
	oauthRedirectURI  = "https://sdk.cloud.google.com/applicationdefaultauthcode.html"

	secretKeyOAuthToken = "google_oauth_token_json"
)

var oauthScopes = []string{
	"openid",
	"https://www.googleapis.com/auth/userinfo.profile",
	"https://www.googleapis.com/auth/userinfo.email",
	"https://www.googleapis.com/auth/cloud-platform",
	"https://www.googleapis.com/auth/colaboratory",
	"https://www.googleapis.com/auth/drive.file",
}

type storedOAuthToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type,omitempty"`
	Scope        string `json:"scope,omitempty"`
	ExpiresAt    string `json:"expires_at,omitempty"`
	Email        string `json:"email,omitempty"`
	ConnectedAt  string `json:"connected_at,omitempty"`
}

func (t *storedOAuthToken) isAccessTokenFresh(now time.Time) bool {
	if t == nil || strings.TrimSpace(t.AccessToken) == "" {
		return false
	}
	if strings.TrimSpace(t.ExpiresAt) == "" {
		return false
	}
	exp, err := time.Parse(time.RFC3339, t.ExpiresAt)
	if err != nil {
		return false
	}
	return exp.After(now.Add(2 * time.Minute))
}

// AuthFlowSession represents an active PKCE OAuth2 login attempt (loopback or remote copy-paste).
type AuthFlowSession struct {
	ID           string       `json:"id"`
	Mode         string       `json:"mode"` // loopback | remote
	AuthURL      string       `json:"auth_url"`
	RedirectURI  string       `json:"redirect_uri"`
	Status       string       `json:"status"` // pending | completed | failed | expired
	Error        string       `json:"error,omitempty"`
	Report       *ProbeReport `json:"report,omitempty"`
	CreatedAt    string       `json:"created_at"`
	ExpiresAt    string       `json:"expires_at"`
	codeVerifier string
	state        string
	server       *http.Server
}

func generatePKCEPair() (verifier string, challenge string) {
	b := make([]byte, 48)
	_, _ = rand.Read(b)
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge
}

// BuildOAuthAuthURLWithPKCE constructs an RFC 7636 S256 PKCE Google OAuth2 authorization URL.
// Google strictly enforces PKCE on sdk.cloud.google.com/applicationdefaultauthcode.html; omitting
// code_challenge causes HTTP 400 redirect_uri_mismatch.
func BuildOAuthAuthURLWithPKCE(redirectURI, codeChallenge, state string, isRemote bool) string {
	params := url.Values{}
	params.Set("client_id", oauthClientID)
	params.Set("redirect_uri", redirectURI)
	params.Set("response_type", "code")
	params.Set("scope", strings.Join(oauthScopes, " "))
	params.Set("access_type", "offline")
	params.Set("prompt", "consent")
	params.Set("code_challenge", codeChallenge)
	params.Set("code_challenge_method", "S256")
	if strings.TrimSpace(state) != "" {
		params.Set("state", state)
	}
	if isRemote {
		params.Set("token_usage", "remote")
	}
	return defaultOAuthAuthURI + "?" + params.Encode()
}

// BuildOAuthAuthURL builds a PKCE-enabled remote authorization URL (helper for display/fallbacks).
func BuildOAuthAuthURL() string {
	_, challenge := generatePKCEPair()
	return BuildOAuthAuthURLWithPKCE(oauthRedirectURI, challenge, randomHex(12), true)
}

// AuthManager persists encrypted Google OAuth2 tokens in Astrorder's secret vault
// and transparently refreshes expired access tokens.
type AuthManager struct {
	storage     *pluginhost.Storage
	tokenURI    string
	userInfoURI string
	httpClient  func() *http.Client

	mu           sync.Mutex
	cached       *storedOAuthToken
	loaded       bool
	nowFunc      func() time.Time
	activeFlow   *AuthFlowSession
	lastFlowDone *AuthFlowSession
}

func NewAuthManager(storage *pluginhost.Storage, tokenURI, userInfoURI string, clientFn func() *http.Client) *AuthManager {
	if strings.TrimSpace(tokenURI) == "" {
		tokenURI = defaultOAuthTokenURI
	}
	if strings.TrimSpace(userInfoURI) == "" {
		userInfoURI = defaultUserInfoURI
	}
	return &AuthManager{
		storage:     storage,
		tokenURI:    tokenURI,
		userInfoURI: userInfoURI,
		httpClient:  clientFn,
		nowFunc:     time.Now,
	}
}

func (a *AuthManager) loadLocked(ctx context.Context) (*storedOAuthToken, error) {
	if a.loaded {
		return a.cached, nil
	}
	a.loaded = true
	if a.storage == nil {
		return nil, nil
	}
	secrets, err := a.storage.GetRawSecrets(ctx, PluginID)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(secrets[secretKeyOAuthToken])
	if raw == "" {
		return nil, nil
	}
	var tok storedOAuthToken
	if err := json.Unmarshal([]byte(raw), &tok); err != nil {
		return nil, fmt.Errorf("decode stored google oauth token: %w", err)
	}
	a.cached = &tok
	return a.cached, nil
}

func (a *AuthManager) saveLocked(ctx context.Context, tok *storedOAuthToken) error {
	a.cached = tok
	a.loaded = true
	if a.storage == nil {
		return nil
	}
	if tok == nil {
		return a.storage.SetSecrets(ctx, PluginID, map[string]string{secretKeyOAuthToken: ""})
	}
	encoded, err := json.Marshal(tok)
	if err != nil {
		return err
	}
	return a.storage.SetSecrets(ctx, PluginID, map[string]string{
		secretKeyOAuthToken: string(encoded),
	})
}

// Status returns a secret-safe view of whether a Google account is bound.
func (a *AuthManager) Status(ctx context.Context) (AccountStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tok, err := a.loadLocked(ctx)
	if err != nil {
		return AccountStatus{Connected: false, LastError: err.Error()}, err
	}
	if tok == nil || (strings.TrimSpace(tok.RefreshToken) == "" && strings.TrimSpace(tok.AccessToken) == "") {
		return AccountStatus{Connected: false}, nil
	}
	return AccountStatus{
		Connected:   true,
		Email:       tok.Email,
		MaskedEmail: maskEmail(tok.Email),
		ConnectedAt: tok.ConnectedAt,
	}, nil
}

// Disconnect deletes the stored OAuth token from the encrypted vault.
func (a *AuthManager) Disconnect(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.saveLocked(ctx, nil)
}

// ExchangeCode exchanges a pasted Google authorization code for access + refresh tokens,
// resolves the Google email address, and stores the credentials encrypted.
func (a *AuthManager) ExchangeCode(ctx context.Context, rawCode string) (AccountStatus, error) {
	return a.ExchangeCodeWithPKCE(ctx, rawCode, "", "")
}

// ExchangeCodeWithPKCE exchanges an OAuth2 code using optional PKCE code_verifier & redirect_uri.
func (a *AuthManager) ExchangeCodeWithPKCE(ctx context.Context, rawCode, redirectURI, codeVerifier string) (AccountStatus, error) {
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return AccountStatus{}, fmt.Errorf("%w: authorization code is required", ErrInvalid)
	}
	// If caller did not pass explicit verifier/redirect, reuse the active pending remote PKCE flow.
	if redirectURI == "" || codeVerifier == "" {
		a.mu.Lock()
		if a.activeFlow != nil && a.activeFlow.Status == "pending" {
			if redirectURI == "" {
				redirectURI = a.activeFlow.RedirectURI
			}
			if codeVerifier == "" {
				codeVerifier = a.activeFlow.codeVerifier
			}
		}
		a.mu.Unlock()
	}
	if strings.TrimSpace(redirectURI) == "" {
		redirectURI = oauthRedirectURI
	}

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", oauthClientID)
	form.Set("client_secret", oauthClientSecret)
	form.Set("redirect_uri", redirectURI)
	form.Set("grant_type", "authorization_code")
	if strings.TrimSpace(codeVerifier) != "" {
		form.Set("code_verifier", strings.TrimSpace(codeVerifier))
	}

	tokResp, err := a.postTokenForm(ctx, form)
	if err != nil {
		return AccountStatus{}, err
	}
	now := a.nowFunc().UTC()
	expiresAt := now.Add(time.Duration(max(tokResp.ExpiresIn, 300)) * time.Second)
	tok := &storedOAuthToken{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tokResp.RefreshToken,
		TokenType:    tokResp.TokenType,
		Scope:        tokResp.Scope,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
		ConnectedAt:  now.Format(time.RFC3339),
	}

	if email, emailErr := a.fetchEmail(ctx, tok.AccessToken); emailErr == nil && email != "" {
		tok.Email = email
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	// Preserve an existing refresh token if Google omitted refresh_token on re-consent.
	if tok.RefreshToken == "" && a.cached != nil && a.cached.RefreshToken != "" {
		tok.RefreshToken = a.cached.RefreshToken
	}
	if err := a.saveLocked(ctx, tok); err != nil {
		return AccountStatus{}, err
	}
	return AccountStatus{
		Connected:      true,
		Email:          tok.Email,
		MaskedEmail:    maskEmail(tok.Email),
		ConnectedAt:    tok.ConnectedAt,
		LastVerifiedAt: now.Format(time.RFC3339),
	}, nil
}

// StartAuthFlow starts either a one-click localhost loopback PKCE OAuth2 flow (zero copy-paste!)
// or a PKCE remote copy-paste flow (for headless/remote browsers).
func (a *AuthManager) StartAuthFlow(mode string, onCodeReceived func(ctx context.Context, code, redirectURI, verifier string) (*ProbeReport, error)) (*AuthFlowSession, error) {
	cleanMode := strings.ToLower(strings.TrimSpace(mode))
	if cleanMode == "" {
		cleanMode = "loopback"
	}
	if cleanMode != "loopback" && cleanMode != "remote" {
		return nil, fmt.Errorf("%w: unsupported auth mode %q", ErrInvalid, mode)
	}

	verifier, challenge := generatePKCEPair()
	state := randomHex(16)
	now := a.nowFunc().UTC()
	expires := now.Add(10 * time.Minute)
	flowID := "auth-" + randomHex(6)

	flow := &AuthFlowSession{
		ID:           flowID,
		Mode:         cleanMode,
		Status:       "pending",
		CreatedAt:    now.Format(time.RFC3339),
		ExpiresAt:    expires.Format(time.RFC3339),
		codeVerifier: verifier,
		state:        state,
	}

	if cleanMode == "remote" {
		flow.RedirectURI = oauthRedirectURI
		flow.AuthURL = BuildOAuthAuthURLWithPKCE(oauthRedirectURI, challenge, state, true)
		a.replaceActiveFlow(flow)
		return cloneFlowSession(flow), nil
	}

	// Start an ephemeral loopback HTTP listener on 127.0.0.1:0 -> redirect_uri http://localhost:<port>/callback.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		// Gracefully fall back to PKCE remote copy-paste flow if loopback bind is restricted.
		flow.Mode = "remote"
		flow.RedirectURI = oauthRedirectURI
		flow.AuthURL = BuildOAuthAuthURLWithPKCE(oauthRedirectURI, challenge, state, true)
		a.replaceActiveFlow(flow)
		return cloneFlowSession(flow), nil
	}
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://localhost:%d/callback", port)
	flow.RedirectURI = redirectURI
	flow.AuthURL = BuildOAuthAuthURLWithPKCE(redirectURI, challenge, state, false)

	mux := http.NewServeMux()
	srv := &http.Server{Handler: mux}
	flow.server = srv

	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			renderOAuthCallbackHTML(w, false, "授权状态校验失败（state mismatch），请返回星序重试。")
			return
		}
		if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
			msg := "Google 授权未完成：" + errParam
			a.finishFlow(flowID, "failed", msg, nil)
			renderOAuthCallbackHTML(w, false, msg)
			go func() { _ = srv.Close() }()
			return
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			msg := "未收到 Google 授权码，请返回星序重试。"
			a.finishFlow(flowID, "failed", msg, nil)
			renderOAuthCallbackHTML(w, false, msg)
			go func() { _ = srv.Close() }()
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, exErr := onCodeReceived(ctx, code, redirectURI, verifier)
		if exErr != nil {
			a.finishFlow(flowID, "failed", exErr.Error(), nil)
			renderOAuthCallbackHTML(w, false, "绑定失败："+exErr.Error())
		} else {
			a.finishFlow(flowID, "completed", "", report)
			summary := "Google Colab 账号已完成加密绑定，您可以关闭此页面并返回星序。"
			if report != nil && report.Message != "" {
				summary = report.Message + " — 您可以关闭此页面并返回星序。"
			}
			renderOAuthCallbackHTML(w, true, summary)
		}
		go func() {
			time.Sleep(500 * time.Millisecond)
			_ = srv.Close()
		}()
	})

	a.replaceActiveFlow(flow)
	go func() {
		_ = srv.Serve(ln)
	}()
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		<-timer.C
		a.expireFlowIfPending(flowID)
	}()

	return cloneFlowSession(flow), nil
}

func (a *AuthManager) replaceActiveFlow(next *AuthFlowSession) {
	a.mu.Lock()
	old := a.activeFlow
	a.activeFlow = next
	a.mu.Unlock()
	if old != nil && old.server != nil {
		_ = old.server.Close()
	}
}

func (a *AuthManager) finishFlow(flowID, status, errMsg string, report *ProbeReport) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeFlow != nil && a.activeFlow.ID == flowID {
		a.activeFlow.Status = status
		a.activeFlow.Error = errMsg
		a.activeFlow.Report = report
		a.lastFlowDone = cloneFlowSession(a.activeFlow)
	}
}

func (a *AuthManager) expireFlowIfPending(flowID string) {
	a.mu.Lock()
	var srv *http.Server
	if a.activeFlow != nil && a.activeFlow.ID == flowID && a.activeFlow.Status == "pending" {
		a.activeFlow.Status = "expired"
		a.activeFlow.Error = "登录超时（超过 10 分钟），请重新点击登录"
		srv = a.activeFlow.server
		a.activeFlow.server = nil
	}
	a.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

// ActiveFlow returns the current/most recent OAuth2 login session status for UI polling.
func (a *AuthManager) ActiveFlow() *AuthFlowSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.activeFlow != nil {
		return cloneFlowSession(a.activeFlow)
	}
	if a.lastFlowDone != nil {
		return cloneFlowSession(a.lastFlowDone)
	}
	return nil
}

// CloseFlow shuts down any lingering ephemeral OAuth loopback listener.
func (a *AuthManager) CloseFlow() {
	a.mu.Lock()
	var srv *http.Server
	if a.activeFlow != nil {
		srv = a.activeFlow.server
		a.activeFlow.server = nil
	}
	a.mu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

func cloneFlowSession(f *AuthFlowSession) *AuthFlowSession {
	if f == nil {
		return nil
	}
	cp := *f
	cp.codeVerifier = ""
	cp.state = ""
	cp.server = nil
	return &cp
}

func renderOAuthCallbackHTML(w http.ResponseWriter, ok bool, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	statusColor := "#15803d"
	badge := "授权成功"
	if !ok {
		statusColor = "#c92a2a"
		badge = "授权失败"
		w.WriteHeader(http.StatusBadRequest)
	} else {
		w.WriteHeader(http.StatusOK)
	}
	page := fmt.Sprintf(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>星序 · Colab 算力台授权</title>
<style>
body{margin:0;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC",sans-serif;background:#f8f9fb;color:#111114;display:flex;align-items:center;justify-content:center;min-height:100vh}
.card{max-width:460px;background:#fff;border:1px solid #e4e6eb;border-radius:14px;padding:28px 30px;box-shadow:0 8px 28px rgba(17,17,20,.05)}
.badge{display:inline-block;padding:3px 10px;border-radius:6px;font-size:12px;font-weight:600;color:%s;background:%s14;border:1px solid %s33;margin-bottom:14px}
h1{margin:0 0 10px;font-size:18px;font-weight:650}
p{margin:0;font-size:13.5px;line-height:1.65;color:#525866}
</style></head><body><div class="card"><div class="badge">%s</div><h1>星序 · Colab 算力台</h1><p>%s</p></div></body></html>`,
		statusColor, statusColor, statusColor, badge, html.EscapeString(message))
	_, _ = io.WriteString(w, page)
}

// AccessToken returns a valid Bearer access token, refreshing it automatically when expired.
func (a *AuthManager) AccessToken(ctx context.Context, forceRefresh bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	tok, err := a.loadLocked(ctx)
	if err != nil {
		return "", err
	}
	if tok == nil || (strings.TrimSpace(tok.AccessToken) == "" && strings.TrimSpace(tok.RefreshToken) == "") {
		return "", ErrUnauthorized
	}

	now := a.nowFunc().UTC()
	if !forceRefresh && tok.isAccessTokenFresh(now) {
		return tok.AccessToken, nil
	}
	if strings.TrimSpace(tok.RefreshToken) == "" {
		if !forceRefresh && strings.TrimSpace(tok.AccessToken) != "" {
			return tok.AccessToken, nil
		}
		return "", ErrUnauthorized
	}

	form := url.Values{}
	form.Set("refresh_token", tok.RefreshToken)
	form.Set("client_id", oauthClientID)
	form.Set("client_secret", oauthClientSecret)
	form.Set("grant_type", "refresh_token")

	refreshed, err := a.postTokenForm(ctx, form)
	if err != nil {
		return "", err
	}
	updated := *tok
	updated.AccessToken = refreshed.AccessToken
	if refreshed.RefreshToken != "" {
		updated.RefreshToken = refreshed.RefreshToken
	}
	if refreshed.Scope != "" {
		updated.Scope = refreshed.Scope
	}
	updated.ExpiresAt = now.Add(time.Duration(max(refreshed.ExpiresIn, 300)) * time.Second).Format(time.RFC3339)
	if updated.Email == "" {
		if email, emailErr := a.fetchEmail(ctx, updated.AccessToken); emailErr == nil && email != "" {
			updated.Email = email
		}
	}
	if err := a.saveLocked(ctx, &updated); err != nil {
		return "", err
	}
	return updated.AccessToken, nil
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
	Error        string `json:"error"`
	ErrorDesc    string `json:"error_description"`
}

func (a *AuthManager) postTokenForm(ctx context.Context, form url.Values) (*oauthTokenResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.tokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	client := a.httpClient()
	resp, err := client.Do(req)
	if err != nil {
		return nil, &APIError{
			Endpoint:   a.tokenURI,
			StatusCode: 0,
			Category:   ErrCategoryTransient,
			Message:    fmt.Sprintf("failed to reach Google OAuth endpoint: %v", err),
		}
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var parsed oauthTokenResponse
	_ = json.Unmarshal(body, &parsed)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(parsed.ErrorDesc)
		if msg == "" {
			msg = strings.TrimSpace(parsed.Error)
		}
		if msg == "" {
			msg = strings.TrimSpace(string(body))
		}
		cat := ErrCategoryAuth
		if resp.StatusCode >= 500 {
			cat = ErrCategoryTransient
		}
		return nil, &APIError{
			Endpoint:   a.tokenURI,
			StatusCode: resp.StatusCode,
			Category:   cat,
			Message:    msg,
			RawBody:    truncateText(string(body), 400),
		}
	}
	if strings.TrimSpace(parsed.AccessToken) == "" {
		return nil, &APIError{
			Endpoint:   a.tokenURI,
			StatusCode: resp.StatusCode,
			Category:   ErrCategoryAuth,
			Message:    "Google OAuth response did not include access_token",
		}
	}
	return &parsed, nil
}

func (a *AuthManager) fetchEmail(ctx context.Context, accessToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.userInfoURI, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := a.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("userinfo HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil {
		return "", err
	}
	return strings.TrimSpace(payload.Email), nil
}

func maskEmail(email string) string {
	clean := strings.TrimSpace(email)
	if clean == "" {
		return ""
	}
	parts := strings.SplitN(clean, "@", 2)
	if len(parts) != 2 {
		return "***"
	}
	local := []rune(parts[0])
	if len(local) <= 2 {
		return string(local[:1]) + "***@" + parts[1]
	}
	return string(local[:2]) + "***@" + parts[1]
}

func truncateText(s string, maxLen int) string {
	trimmed := strings.TrimSpace(s)
	if maxLen <= 0 || len(trimmed) <= maxLen {
		return trimmed
	}
	return trimmed[:maxLen] + "..."
}
