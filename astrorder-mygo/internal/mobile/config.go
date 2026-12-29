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
	LANURL         string `json:"lan_url,omitempty"`
	WANURL         string `json:"wan_url,omitempty"`
	ActiveURL      string `json:"active_url,omitempty"`
	Token          string `json:"token,omitempty"`
	BiometricLock  bool   `json:"biometric_lock,omitempty"`
	VoiceKeepAlive bool   `json:"voice_keep_alive,omitempty"`
}

// Normalize cleans all URL and token fields in place and fills ActiveURL if empty.
func (c ServerConfig) normalized() ServerConfig {
	out := c
	out.LANURL = normalizeServerURL(out.LANURL)
	out.WANURL = normalizeServerURL(out.WANURL)
	out.ActiveURL = normalizeServerURL(out.ActiveURL)
	out.Token = strings.TrimSpace(out.Token)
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
	if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
		var cfg ServerConfig
		if err := json.Unmarshal(raw, &cfg); err == nil {
			norm := cfg.normalized()
			if norm.ActiveURL != "" || norm.LANURL != "" || norm.WANURL != "" || norm.Token != "" {
				return norm
			}
		}
	}
	if migrated, ok := loadLegacySwiftIOSConfig(filepath.Dir(p)); ok {
		return migrated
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
	encoded, err := json.MarshalIndent(norm, "", "  ")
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
	u.Path = strings.TrimRight(u.Path, "/") + "/api/v1/health"
	u.RawQuery = ""
	u.Fragment = ""

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Cache-Control", "no-cache")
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
		return false, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode <= 499 {
		return true, nil
	}
	return false, fmt.Errorf("HTTP %d", resp.StatusCode)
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
