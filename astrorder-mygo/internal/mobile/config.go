// Package mobile implements the native iOS Braun ET66 shell, smart LAN/WAN
// routing, session drawer, and mobile workspace tabs for Astrorder MyGo.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Bottom tab identifiers shared across the mobile shell and feature tabs.
const (
	TabChat      = "chat"
	TabNoosphere = "noosphere"
	TabInbox     = "inbox"
	TabMore      = "more"
)

const (
	lanProbeTimeout = 650 * time.Millisecond
	wanProbeTimeout = 3 * time.Second
)

// ServerConfig stores persisted iOS server routing and native preferences.
type ServerConfig struct {
	LANURL               string `json:"lan_url,omitempty"`
	WANURL               string `json:"wan_url,omitempty"`
	ActiveURL            string `json:"active_url,omitempty"`
	Token                string `json:"token,omitempty"`
	BiometricLock        bool   `json:"biometric_lock,omitempty"`
	VoiceKeepAlive       bool   `json:"voice_keep_alive,omitempty"`
	ThemeMode            string `json:"theme_mode,omitempty"` // ""|"auto"|"light"|"dark"
	OledDark             bool   `json:"oled_dark,omitempty"`
	OfficeMode           bool   `json:"office_mode,omitempty"`
	NotificationsEnabled bool   `json:"notifications_enabled,omitempty"`
}

// ErrProbeUnauthorized indicates the probed server responded with HTTP 401
// (reachable Astrorder/protected host, but token is missing or invalid).
var ErrProbeUnauthorized = errors.New("服务端可达但访问令牌无效 (HTTP 401)")

const mobileSecretsService = "dev.astrorder.mobile"
const mobileSecretsTokenKey = "server_token"

func normalizeMobileThemeMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	case "auto", "system":
		return "auto"
	default:
		return ""
	}
}

// Normalize cleans all URL and token fields in place and fills ActiveURL if empty.
func (c ServerConfig) normalized() ServerConfig {
	out := c
	out.LANURL = normalizeServerURL(out.LANURL)
	out.WANURL = normalizeServerURL(out.WANURL)
	out.ActiveURL = normalizeServerURL(out.ActiveURL)
	out.Token = strings.TrimSpace(out.Token)
	out.ThemeMode = normalizeMobileThemeMode(out.ThemeMode)
	if out.ThemeMode == "light" {
		out.OledDark = false
	}
	if out.ActiveURL == "" {
		if out.LANURL != "" {
			out.ActiveURL = out.LANURL
		} else if out.WANURL != "" {
			out.ActiveURL = out.WANURL
		}
	}
	return out
}

// LoadServerConfig loads the saved ServerConfig from the platform app data directory.
// On first launch after upgrading in-place from the legacy Swift iOS app (dev.astrorder.mobile),
// it automatically migrates server URLs, Bearer token, and voice/biometric preferences from
// auth-bridge.v1.json and server-config.v1.json in the same Application Support/Astrorder directory.
func LoadServerConfig() ServerConfig {
	p, err := serverConfigFilePath()
	if err != nil || p == "" {
		return ServerConfig{}
	}
	var loaded ServerConfig
	var hasLoaded bool
	if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
		var cfg ServerConfig
		if err := json.Unmarshal(raw, &cfg); err == nil {
			loaded = cfg.normalized()
			hasLoaded = true
			if loaded.Token == "" && runtime.GOOS == "ios" && mygo.App.IsReady() {
				if sec, sErr := mygo.Secrets.Service(mobileSecretsService).Get(mobileSecretsTokenKey); sErr == nil && len(sec) > 0 {
					loaded.Token = strings.TrimSpace(string(sec))
				}
			}
			if loaded.ActiveURL != "" || loaded.LANURL != "" || loaded.WANURL != "" || loaded.Token != "" {
				return loaded
			}
		}
	}
	if migrated, ok := loadLegacySwiftIOSConfig(filepath.Dir(p)); ok {
		if hasLoaded {
			if loaded.ThemeMode != "" {
				migrated.ThemeMode = loaded.ThemeMode
			}
			if loaded.OledDark {
				migrated.OledDark = true
			}
			if loaded.OfficeMode {
				migrated.OfficeMode = true
			}
			if loaded.NotificationsEnabled {
				migrated.NotificationsEnabled = true
			}
			if loaded.BiometricLock {
				migrated.BiometricLock = true
			}
			if loaded.VoiceKeepAlive {
				migrated.VoiceKeepAlive = true
			}
		}
		return migrated.normalized()
	}
	if hasLoaded {
		return loaded
	}
	return ServerConfig{}
}

type legacySwiftAuthBridge struct {
	BaseURL         string `json:"baseURL"`
	FallbackBaseURL string `json:"fallbackBaseURL"`
	LANURL          string `json:"lanURL"`
	BearerToken     string `json:"bearerToken"`
	CookieHeader    string `json:"cookieHeader"`
}

type legacySwiftServerProfile struct {
	ID      string `json:"id"`
	BaseURL string `json:"baseURL"`
	LANURL  string `json:"lanURL"`
}

type legacySwiftServerConfig struct {
	Profiles                 []legacySwiftServerProfile `json:"profiles"`
	ActiveProfileID          string                     `json:"activeProfileID"`
	VoiceBackgroundKeepAlive *bool                      `json:"voiceBackgroundKeepAlive"`
	BiometricLockEnabled     *bool                      `json:"biometricLockEnabled"`
}

func loadLegacySwiftIOSConfig(primaryDir string) (ServerConfig, bool) {
	dirs := []string{primaryDir}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		appSup := filepath.Join(home, "Library", "Application Support", "Astrorder")
		if appSup != primaryDir {
			dirs = append(dirs, appSup)
		}
	}

	var cfg ServerConfig
	var found bool

	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "server-config.v1.json")); err == nil && len(raw) > 0 {
			var sc legacySwiftServerConfig
			if json.Unmarshal(raw, &sc) == nil {
				var active *legacySwiftServerProfile
				for i := range sc.Profiles {
					if sc.ActiveProfileID != "" && strings.EqualFold(sc.Profiles[i].ID, sc.ActiveProfileID) {
						active = &sc.Profiles[i]
						break
					}
				}
				if active == nil && len(sc.Profiles) > 0 {
					active = &sc.Profiles[0]
				}
				if active != nil {
					if cfg.WANURL == "" {
						cfg.WANURL = active.BaseURL
					}
					if cfg.LANURL == "" {
						cfg.LANURL = active.LANURL
					}
					if cfg.ActiveURL == "" {
						cfg.ActiveURL = active.BaseURL
					}
					found = true
				}
				if sc.VoiceBackgroundKeepAlive != nil {
					cfg.VoiceKeepAlive = *sc.VoiceBackgroundKeepAlive
				}
				if sc.BiometricLockEnabled != nil {
					cfg.BiometricLock = *sc.BiometricLockEnabled
				}
			}
		}

		if raw, err := os.ReadFile(filepath.Join(dir, "auth-bridge.v1.json")); err == nil && len(raw) > 0 {
			var ab legacySwiftAuthBridge
			if json.Unmarshal(raw, &ab) == nil {
				if ab.LANURL != "" && cfg.LANURL == "" {
					cfg.LANURL = ab.LANURL
				}
				if ab.BaseURL != "" {
					cfg.ActiveURL = ab.BaseURL
					if cfg.WANURL == "" {
						if ab.FallbackBaseURL != "" && !strings.EqualFold(ab.FallbackBaseURL, ab.LANURL) {
							cfg.WANURL = ab.FallbackBaseURL
						} else if !strings.EqualFold(ab.BaseURL, ab.LANURL) {
							cfg.WANURL = ab.BaseURL
						}
					}
					found = true
				}
				if tok := strings.TrimSpace(ab.BearerToken); tok != "" {
					cfg.Token = tok
					found = true
				}
			}
		}
		if found {
			break
		}
	}

	if !found {
		return ServerConfig{}, false
	}
	return cfg.normalized(), true
}

// SaveServerConfig atomically persists cfg to the platform app data directory.
func SaveServerConfig(cfg ServerConfig) error {
	norm := cfg.normalized()
	p, err := serverConfigFilePath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	toDisk := norm
	if runtime.GOOS == "ios" && mygo.App.IsReady() {
		secStore := mygo.Secrets.Service(mobileSecretsService)
		if norm.Token != "" {
			if secErr := secStore.Set(mobileSecretsTokenKey, []byte(norm.Token)); secErr == nil {
				toDisk.Token = ""
			}
		} else {
			_ = secStore.Delete(mobileSecretsTokenKey)
		}
	}
	encoded, err := json.MarshalIndent(toDisk, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func serverConfigFilePath() (string, error) {
	if override := strings.TrimSpace(os.Getenv("ASTRORDER_MOBILE_CONFIG_PATH")); override != "" {
		return override, nil
	}
	if mygo.App.IsReady() {
		if dir, err := mygo.App.Path(mygo.PathUserData); err == nil && strings.TrimSpace(dir) != "" {
			return filepath.Join(dir, "mobile-server-config.v1.json"), nil
		}
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "Astrorder", "mobile-server-config.v1.json"), nil
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if runtime.GOOS == "ios" || runtime.GOOS == "darwin" {
			return filepath.Join(home, "Library", "Application Support", "Astrorder", "mobile-server-config.v1.json"), nil
		}
		return filepath.Join(home, ".config", "Astrorder", "mobile-server-config.v1.json"), nil
	}
	return "", errors.New("mobile: unable to determine server config directory")
}

// ProbeBestServerURL probes LAN (650ms fast path), WAN, and ActiveURL health endpoints
// to choose the fastest reachable route. Returns routeKind in {"lan", "wan", "active"}.
func ProbeBestServerURL(ctx context.Context, cfg ServerConfig) (bestURL string, routeKind string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	norm := cfg.normalized()
	lan := norm.LANURL
	wan := norm.WANURL
	active := norm.ActiveURL
	token := norm.Token

	if lan == "" && wan == "" && active == "" {
		return "", "", errors.New("未配置服务器地址")
	}

	// Fast dual-route race matching SmartRouteManager.swift:
	// Launch LAN (650ms) and WAN (3s) concurrently; always prefer LAN if it responds in time,
	// otherwise seamlessly take the already-in-flight WAN result.
	if lan != "" && wan != "" && !strings.EqualFold(lan, wan) {
		probeCtx, cancelAll := context.WithCancel(ctx)
		defer cancelAll()

		type probeResult struct {
			ok  bool
			err error
		}
		lanCh := make(chan probeResult, 1)
		wanCh := make(chan probeResult, 1)

		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			lCtx, lCancel := context.WithTimeout(probeCtx, lanProbeTimeout)
			defer lCancel()
			ok, pErr := probeHealthEndpoint(lCtx, lan, token)
			lanCh <- probeResult{ok: ok, err: pErr}
		}()
		go func() {
			defer wg.Done()
			wCtx, wCancel := context.WithTimeout(probeCtx, wanProbeTimeout)
			defer wCancel()
			ok, pErr := probeHealthEndpoint(wCtx, wan, token)
			wanCh <- probeResult{ok: ok, err: pErr}
		}()

		lanRes := <-lanCh
		if lanRes.ok {
			cancelAll()
			wg.Wait()
			return lan, "lan", nil
		}
		wanRes := <-wanCh
		cancelAll()
		wg.Wait()
		if wanRes.ok {
			return wan, "wan", nil
		}

		// Try distinct ActiveURL if user set a third URL.
		if active != "" && !strings.EqualFold(active, lan) && !strings.EqualFold(active, wan) {
			aCtx, aCancel := context.WithTimeout(ctx, wanProbeTimeout)
			ok, aErr := probeHealthEndpoint(aCtx, active, token)
			aCancel()
			if ok {
				return active, "active", nil
			}
			if aErr != nil {
				return active, "active", aErr
			}
		}
		lastErr := wanRes.err
		if lastErr == nil {
			lastErr = lanRes.err
		}
		if lastErr == nil {
			lastErr = errors.New("LAN 与 WAN 线路均不可达")
		}
		return wan, "wan", lastErr
	}

	type candidate struct {
		url     string
		kind    string
		timeout time.Duration
	}
	var candidates []candidate
	addCand := func(u, kind string, timeout time.Duration) {
		if u == "" {
			return
		}
		for _, ex := range candidates {
			if strings.EqualFold(ex.url, u) {
				return
			}
		}
		candidates = append(candidates, candidate{url: u, kind: kind, timeout: timeout})
	}
	addCand(lan, "lan", lanProbeTimeout)
	addCand(wan, "wan", wanProbeTimeout)
	addCand(active, "active", wanProbeTimeout)

	var lastErr error
	for _, cand := range candidates {
		pCtx, cancel := context.WithTimeout(ctx, cand.timeout)
		ok, pErr := probeHealthEndpoint(pCtx, cand.url, token)
		cancel()
		if ok {
			return cand.url, cand.kind, nil
		}
		if pErr != nil {
			lastErr = pErr
		}
	}

	fallback := candidates[len(candidates)-1]
	if lastErr == nil {
		lastErr = fmt.Errorf("服务器不可达: %s", fallback.url)
	}
	return fallback.url, fallback.kind, lastErr
}

func probeHealthEndpoint(ctx context.Context, baseURL, token string) (bool, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false, fmt.Errorf("无效地址: %s", baseURL)
	}
	// Real Astrorder app-server serves GET /health; legacy mocks may serve GET /api/v1/health.
	status, ok, pErr := probeHealthPath(ctx, u, "/health", token)
	if ok {
		return true, nil
	}
	if status == http.StatusNotFound {
		_, ok2, pErr2 := probeHealthPath(ctx, u, "/api/v1/health", token)
		if ok2 {
			return true, nil
		}
		if pErr2 != nil {
			return false, pErr2
		}
	}
	return false, pErr
}

func probeHealthPath(ctx context.Context, baseParsed *url.URL, suffix, token string) (int, bool, error) {
	u := *baseParsed
	u.Path = strings.TrimRight(u.Path, "/") + suffix
	u.RawQuery = ""
	u.Fragment = ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: (&net.Dialer{
			Timeout: 600 * time.Millisecond,
		}).DialContext,
	}
	client := &http.Client{Transport: tr}
	defer tr.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		return 0, false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return resp.StatusCode, false, ErrProbeUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if !isValidAstrorderHealthBody(body) {
		return resp.StatusCode, false, errors.New("非星序健康检查响应")
	}
	return resp.StatusCode, true, nil
}

func isValidAstrorderHealthBody(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return false
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil || payload == nil {
		return false
	}
	if svc, ok := payload["service"].(string); ok && strings.TrimSpace(svc) != "" {
		if !strings.Contains(strings.ToLower(svc), "astrorder") {
			return false
		}
	}
	if st, ok := payload["status"].(string); ok {
		low := strings.ToLower(strings.TrimSpace(st))
		if low == "ok" || low == "healthy" || low == "ready" {
			return true
		}
	}
	if okFlag, ok := payload["ok"].(bool); ok && okFlag {
		return true
	}
	return false
}

// normalizeServerURL mirrors ServerConfigStore.parseInput: supports JSON QR payloads,
// bare IP:port / local hosts (defaulting to http://), and remote domains (defaulting to https://).
func normalizeServerURL(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	if strings.HasPrefix(text, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(text), &obj) == nil {
			for _, k := range []string{"url", "server", "origin", "active_url", "wan_url", "lan_url"} {
				if v, ok := obj[k].(string); ok && strings.TrimSpace(v) != "" {
					text = strings.TrimSpace(v)
					break
				}
			}
		}
	}
	if !strings.Contains(text, "://") {
		if looksLocalHost(text) {
			text = "http://" + text
		} else {
			text = "https://" + text
		}
	}
	u, err := url.Parse(text)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	u.Scheme = scheme
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "/mobile" {
		u.Path = ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/")
}

func looksLocalHost(hostOrAddr string) bool {
	lower := strings.ToLower(strings.TrimSpace(hostOrAddr))
	return strings.HasPrefix(lower, "192.168.") ||
		strings.HasPrefix(lower, "10.") ||
		strings.HasPrefix(lower, "172.") ||
		strings.HasPrefix(lower, "100.") ||
		strings.HasPrefix(lower, "127.") ||
		strings.HasPrefix(lower, "localhost") ||
		strings.Contains(lower, ".local") ||
		strings.Contains(lower, ":")
}

func inferRouteKind(cfg ServerConfig) string {
	norm := cfg.normalized()
	if norm.ActiveURL != "" {
		if norm.LANURL != "" && strings.EqualFold(norm.ActiveURL, norm.LANURL) {
			return "lan"
		}
		if norm.WANURL != "" && strings.EqualFold(norm.ActiveURL, norm.WANURL) {
			return "wan"
		}
		if u, err := url.Parse(norm.ActiveURL); err == nil {
			h := strings.ToLower(u.Hostname())
			if h == "127.0.0.1" || h == "localhost" || h == "::1" {
				return "local"
			}
			if looksLocalHost(h) {
				return "lan"
			}
			return "wan"
		}
	}
	if norm.LANURL != "" {
		return "lan"
	}
	if norm.WANURL != "" {
		return "wan"
	}
	return "local"
}

func routeKindDisplayLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "lan":
		return "LAN"
	case "wan":
		return "WAN"
	case "active":
		return "直连"
	case "local":
		return "本地"
	default:
		return "直连"
	}
}

func serverHostLabel(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "未配置服务器"
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	return u.Host
}

type parsedDeepLink struct {
	hasConfig   bool
	lanURL      string
	wanURL      string
	activeURL   string
	token       string
	tab         string
	agentID     string
	sessionID   string
	openSetup   bool
	isShareFile bool
	filePath    string
	isShareText bool
	shareTitle  string
	shareText   string
	shareURL    string
}

func parseDeepLinkURL(rawURL string) parsedDeepLink {
	var out parsedDeepLink
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return out
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return out
	}

	// Incoming local file from iOS "Open in Astrorder" / WeChat document forward: file:///...
	if strings.EqualFold(u.Scheme, "file") {
		p := u.Path
		if unesc, uErr := url.PathUnescape(p); uErr == nil && unesc != "" {
			p = unesc
		}
		if p != "" {
			out.isShareFile = true
			out.filePath = p
		}
		return out
	}

	q := u.Query()
	host := strings.ToLower(strings.TrimSpace(u.Host))
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")

	// Incoming text/URL share: astrorder://share?title=...&text=...&url=...
	if host == "share" {
		out.shareTitle = strings.TrimSpace(q.Get("title"))
		out.shareText = strings.TrimSpace(q.Get("text"))
		out.shareURL = strings.TrimSpace(q.Get("url"))
		if out.shareTitle != "" || out.shareText != "" || out.shareURL != "" {
			out.isShareText = true
		}
		return out
	}

	if v := firstNonEmpty(q.Get("lan"), q.Get("lan_url")); v != "" {
		out.lanURL = normalizeServerURL(v)
		out.hasConfig = true
	}
	if v := firstNonEmpty(q.Get("wan"), q.Get("wan_url"), q.Get("url"), q.Get("server")); v != "" {
		out.wanURL = normalizeServerURL(v)
		out.hasConfig = true
	}
	if v := firstNonEmpty(q.Get("active"), q.Get("active_url")); v != "" {
		out.activeURL = normalizeServerURL(v)
		out.hasConfig = true
	}
	if v := firstNonEmpty(q.Get("token"), q.Get("secret")); v != "" {
		out.token = strings.TrimSpace(v)
		out.hasConfig = true
	}

	if t := strings.ToLower(strings.TrimSpace(q.Get("tab"))); t != "" {
		out.tab = normalizeTabID(t)
	}
	if aid := strings.TrimSpace(q.Get("agent_id")); aid != "" {
		out.agentID = aid
	}
	if sid := strings.TrimSpace(q.Get("session_id")); sid != "" {
		out.sessionID = sid
	}

	switch host {
	case "setup", "server", "connect":
		if !out.hasConfig {
			out.openSetup = true
		}
	case "tab":
		if len(segs) > 0 && segs[0] != "" {
			out.tab = normalizeTabID(segs[0])
		}
	case "session":
		if len(segs) >= 2 && segs[0] != "" && segs[1] != "" {
			out.agentID = segs[0]
			out.sessionID = segs[1]
		} else if len(segs) == 1 && segs[0] != "" && out.sessionID == "" {
			out.sessionID = segs[0]
		}
	case TabChat, TabNoosphere, TabInbox, TabMore:
		out.tab = host
	}
	return out
}

func normalizeTabID(tab string) string {
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case TabNoosphere:
		return TabNoosphere
	case TabInbox, "todos", "todo":
		return TabInbox
	case TabMore, "settings":
		return TabMore
	case TabChat, "sessions":
		return TabChat
	default:
		return ""
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// --- Persistent Incoming Share Queue (P0-5 & P2-5) ---

type pendingShareEntry struct {
	Kind      string `json:"kind"` // "file" | "text"
	FilePath  string `json:"file_path,omitempty"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
	URL       string `json:"url,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

var pendingShareDiskMu sync.Mutex

// resolveIncomingLocalFilePath resolves a local file path coming from iOS
// mygo.App.OnOpenFile or file:// URLs, decoding percent-encoded CJK and space
// characters when needed.
func resolveIncomingLocalFilePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil && u.Path != "" {
			s = u.Path
		} else {
			s = strings.TrimPrefix(s, "file://")
			s = strings.TrimPrefix(s, "FILE://")
		}
	}
	if _, err := os.Stat(s); err == nil {
		return s
	}
	if unesc, err := url.PathUnescape(s); err == nil && unesc != "" {
		if _, stErr := os.Stat(unesc); stErr == nil {
			return unesc
		}
		return unesc
	}
	return s
}

func pendingShareBaseDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("ASTRORDER_MOBILE_SHARE_DIR")); override != "" {
		return override, nil
	}
	cfgPath, err := serverConfigFilePath()
	if err != nil || cfgPath == "" {
		return "", errors.New("mobile: unable to resolve persistent share directory")
	}
	return filepath.Join(filepath.Dir(cfgPath), "pending-shares"), nil
}

func pendingShareQueuePath() (string, error) {
	dir, err := pendingShareBaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "queue.v1.json"), nil
}

func stagePendingShareFileToDisk(srcPath string) (string, error) {
	resolved := resolveIncomingLocalFilePath(srcPath)
	if resolved == "" {
		return "", errors.New("empty share file path")
	}
	baseDir, err := pendingShareBaseDir()
	if err != nil {
		return resolved, err
	}
	filesDir := filepath.Join(baseDir, "astrorder-incoming-share")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return resolved, err
	}
	cleanSrc := filepath.Clean(resolved)
	cleanFilesDir := filepath.Clean(filesDir)
	if strings.HasPrefix(cleanSrc, cleanFilesDir+string(os.PathSeparator)) {
		return cleanSrc, nil
	}

	fi, err := os.Stat(cleanSrc)
	if err != nil || fi.IsDir() {
		return cleanSrc, err
	}
	src, err := os.Open(cleanSrc)
	if err != nil {
		return cleanSrc, err
	}
	defer src.Close()

	baseName := filepath.Base(cleanSrc)
	if baseName == "" || baseName == "." || baseName == string(os.PathSeparator) {
		baseName = "shared-file"
	}
	itemDir := filepath.Join(filesDir, fmt.Sprintf("%d", time.Now().UnixNano()))
	if err := os.MkdirAll(itemDir, 0o700); err != nil {
		return cleanSrc, err
	}
	dest := filepath.Join(itemDir, baseName)
	dst, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return cleanSrc, err
	}
	buf := make([]byte, 64*1024)
	if _, err := io.CopyBuffer(dst, src, buf); err != nil {
		_ = dst.Close()
		_ = os.Remove(dest)
		return cleanSrc, err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(dest)
		return cleanSrc, err
	}
	// Remove transient tmp copy once safely persisted in App Support.
	if strings.Contains(cleanSrc, "astrorder-incoming-share") {
		_ = os.Remove(cleanSrc)
	}
	return dest, nil
}

func loadPendingSharesFromDisk() []pendingShareEntry {
	pendingShareDiskMu.Lock()
	defer pendingShareDiskMu.Unlock()
	p, err := pendingShareQueuePath()
	if err != nil || p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var entries []pendingShareEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil
	}
	out := make([]pendingShareEntry, 0, len(entries))
	for _, e := range entries {
		switch e.Kind {
		case "file":
			if strings.TrimSpace(e.FilePath) != "" {
				out = append(out, e)
			}
		case "text":
			if strings.TrimSpace(e.Title) != "" || strings.TrimSpace(e.Text) != "" || strings.TrimSpace(e.URL) != "" {
				out = append(out, e)
			}
		}
	}
	return out
}

func savePendingSharesToDisk(entries []pendingShareEntry) error {
	pendingShareDiskMu.Lock()
	defer pendingShareDiskMu.Unlock()
	p, err := pendingShareQueuePath()
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, p); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func pruneStalePendingShareFiles(keep []pendingShareEntry, maxAge time.Duration) {
	baseDir, err := pendingShareBaseDir()
	if err != nil || baseDir == "" {
		return
	}
	keepFiles := make(map[string]bool, len(keep))
	keepDirs := make(map[string]bool, len(keep))
	for _, e := range keep {
		if e.Kind == "file" && e.FilePath != "" {
			clean := filepath.Clean(e.FilePath)
			keepFiles[clean] = true
			keepDirs[filepath.Dir(clean)] = true
		}
	}
	cutoff := time.Now().Add(-maxAge)
	for _, sub := range []string{"astrorder-incoming-share", "files"} {
		dir := filepath.Join(baseDir, sub)
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range ents {
			full := filepath.Clean(filepath.Join(dir, ent.Name()))
			if ent.IsDir() {
				if keepDirs[full] {
					continue
				}
				if fi, err := ent.Info(); err == nil && fi.ModTime().Before(cutoff) {
					_ = os.RemoveAll(full)
				}
				continue
			}
			if keepFiles[full] {
				continue
			}
			if fi, err := ent.Info(); err == nil && fi.ModTime().Before(cutoff) {
				_ = os.Remove(full)
			}
		}
	}
}
