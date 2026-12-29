package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"astrorder.dev/mygo/internal/api"
)

const (
	defaultListenAddr = "127.0.0.1:30188"
	defaultDistDir    = "./dist/web"
	defaultBackendURL = "http://127.0.0.1:30001"
	previewConfigPath = "/__mygo_preview_config"
	sessionCookieName = "astrorder_session"
)

// Config configures the local MyGo Web preview server.
type Config struct {
	DistDir     string
	BackendURL  string
	Token       string
	ProbeClient *http.Client
	Logger      *log.Logger
}

type previewConfigResponse struct {
	Backend   string `json:"backend"`
	Connected bool   `json:"connected"`
	HasToken  bool   `json:"hasToken"`
}

type contextKey int

const originalOriginKey contextKey = 1

func main() {
	listenFlag := flag.String("listen", defaultListenAddr, "Local HTTP listen address")
	distFlag := flag.String("dist", defaultDistDir, "Directory containing built MyGo Web static assets")
	backendFlag := flag.String("backend", "", "Astrorder backend URL (default: auto-discovered via api.DiscoverConfig(), fallback http://127.0.0.1:30001)")
	tokenFlag := flag.String("token", "", "Astrorder auth token (default: auto-discovered via api.DiscoverConfig())")
	flag.Parse()

	visited := map[string]bool{}
	flag.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	backend := strings.TrimSpace(*backendFlag)
	token := strings.TrimSpace(*tokenFlag)
	if !visited["backend"] || !visited["token"] {
		discovered := api.DiscoverConfig()
		if !visited["backend"] && discovered.BaseURL != "" {
			backend = discovered.BaseURL
		}
		if !visited["token"] && discovered.Token != "" {
			token = discovered.Token
		}
	}
	if backend == "" {
		backend = defaultBackendURL
	}

	logger := log.New(os.Stdout, "[mygo-webpreview] ", log.LstdFlags)
	target, err := normalizeBackendURL(backend)
	if err != nil {
		logger.Fatalf("invalid -backend: %v", err)
	}

	cfg := Config{
		DistDir:    *distFlag,
		BackendURL: target.String(),
		Token:      token,
		Logger:     logger,
	}
	handler, err := NewHandler(cfg)
	if err != nil {
		logger.Fatalf("init preview server: %v", err)
	}

	absDist, err := filepath.Abs(cfg.DistDir)
	if err != nil {
		absDist = cfg.DistDir
	}
	distStatus := "ready"
	if fi, statErr := os.Stat(filepath.Join(absDist, "index.html")); statErr != nil || fi.IsDir() {
		distStatus = "index.html missing (build web assets into this directory)"
	}

	probeClient := newProbeClient()
	probeCtx, probeCancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	connected := probeBackendHealth(probeCtx, probeClient, target.String(), token)
	probeCancel()

	connStatus := "unreachable"
	if connected {
		connStatus = "connected"
	}
	authStatus := "none (no token discovered)"
	if token != "" {
		authStatus = "auto-injected Bearer token (configured)"
	}

	srv := &http.Server{
		Addr:              *listenFlag,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ln, err := net.Listen("tcp", *listenFlag)
	if err != nil {
		logger.Fatalf("listen %s: %v", *listenFlag, err)
	}

	displayURL := formatListenURL(ln.Addr().String())
	logger.Printf("listening on %s", displayURL)
	logger.Printf("  dist:    %s (%s)", absDist, distStatus)
	logger.Printf("  backend: %s (%s)", target.String(), connStatus)
	logger.Printf("  auth:    %s", authStatus)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		logger.Printf("shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if sErr := srv.Shutdown(shutdownCtx); sErr != nil {
			logger.Printf("shutdown error: %v", sErr)
		}
	case serveErr := <-errCh:
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			logger.Fatalf("server error: %v", serveErr)
		}
	}
}

// NewHandler builds the combined static asset, preview config, and backend reverse proxy handler.
func NewHandler(cfg Config) (http.Handler, error) {
	target, err := normalizeBackendURL(cfg.BackendURL)
	if err != nil {
		return nil, err
	}
	distDir := strings.TrimSpace(cfg.DistDir)
	if distDir == "" {
		distDir = defaultDistDir
	}
	absDist, err := filepath.Abs(distDir)
	if err != nil {
		return nil, fmt.Errorf("resolve dist directory %q: %w", distDir, err)
	}

	logger := cfg.Logger
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	probeClient := cfg.ProbeClient
	if probeClient == nil {
		probeClient = newProbeClient()
	}

	token := strings.TrimSpace(cfg.Token)
	backendOrigin := target.Scheme + "://" + target.Host
	proxy := newBackendProxy(target, backendOrigin, token, logger)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == previewConfigPath {
			servePreviewConfig(w, r, probeClient, target.String(), token)
			return
		}
		if isBackendPath(r.URL.Path) {
			if origOrigin := strings.TrimSpace(r.Header.Get("Origin")); origOrigin != "" {
				r = r.WithContext(context.WithValue(r.Context(), originalOriginKey, origOrigin))
			}
			proxy.ServeHTTP(w, r)
			return
		}
		serveStaticAsset(w, r, absDist)
	}), nil
}

func newBackendProxy(target *url.URL, backendOrigin, token string, logger *log.Logger) *httputil.ReverseProxy {
	transport := newProxyTransport()
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = target.Host
			// Align Origin with the backend so Astrorder's Origin check accepts both
			// browser requests from the preview server port and missing-Origin requests.
			pr.Out.Header.Set("Origin", backendOrigin)
			if token != "" && strings.TrimSpace(pr.Out.Header.Get("Authorization")) == "" {
				pr.Out.Header.Set("Authorization", "Bearer "+token)
				stripSessionCookie(pr.Out)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// If the incoming loopback request carried a preview Origin (e.g. localhost vs 127.0.0.1),
			// reflect it back when the backend echoed backendOrigin.
			if orig, ok := resp.Request.Context().Value(originalOriginKey).(string); ok && orig != "" {
				if isLoopbackOrigin(orig) && resp.Header.Get("Access-Control-Allow-Origin") == backendOrigin {
					resp.Header.Set("Access-Control-Allow-Origin", orig)
				}
			}
			return nil
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorLog:      logger,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			logger.Printf("proxy error %s %s: %v", r.Method, r.URL.Path, err)
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusBadGateway)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"detail": fmt.Sprintf("backend proxy error: %v", err),
			})
		},
	}
}

func newProxyTransport() *http.Transport {
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if isLoopbackHost(req.URL.Hostname()) {
				return nil, nil
			}
			return http.ProxyFromEnvironment(req)
		},
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		// Keep HTTP/1.1 active so WebSocket Upgrade (101 Switching Protocols) works over http and https.
		ForceAttemptHTTP2:     false,
		DisableCompression:    true,
		MaxIdleConns:          64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func newProbeClient() *http.Client {
	return &http.Client{
		Transport: newProxyTransport(),
		Timeout:   1500 * time.Millisecond,
	}
}

func servePreviewConfig(w http.ResponseWriter, r *http.Request, client *http.Client, backendURL, token string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 1500*time.Millisecond)
	connected := probeBackendHealth(ctx, client, backendURL, token)
	cancel()

	payload := previewConfigResponse{
		Backend:   backendURL,
		Connected: connected,
		HasToken:  token != "",
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_ = json.NewEncoder(w).Encode(payload)
}

func probeBackendHealth(ctx context.Context, client *http.Client, backendURL, token string) bool {
	base := strings.TrimRight(backendURL, "/")
	for _, healthPath := range []string{"/health", "/api/v1/health"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+healthPath, nil)
		if err != nil {
			continue
		}
		if u, parseErr := url.Parse(base); parseErr == nil && u.Scheme != "" && u.Host != "" {
			req.Header.Set("Origin", u.Scheme+"://"+u.Host)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return false
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return true
		}
		if resp.StatusCode != http.StatusNotFound {
			return false
		}
	}
	return false
}

// isBackendPath reports whether the request path belongs to the Astrorder backend API/WS surface.
func isBackendPath(p string) bool {
	if p == "" {
		return false
	}
	for _, prefix := range []string{
		"/api",
		"/ws",
		"/health",
		"/sessions",
		"/projects",
		"/files",
		"/git",
		"/attachments",
		"/analytics",
		"/skills",
	} {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
			return true
		}
	}
	for _, prefix := range []string{
		"/agy-accounts",
		"/commands",
		"/presence",
		"/noosphere",
	} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

func serveStaticAsset(w http.ResponseWriter, r *http.Request, absDist string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	filePath, err := resolveStaticFile(absDist, r.URL.Path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.Error(w, "static asset not found", http.StatusNotFound)
		return
	}

	f, err := os.Open(filePath)
	if err != nil {
		http.Error(w, "static asset not found", http.StatusNotFound)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		http.Error(w, "static asset not found", http.StatusNotFound)
		return
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	if contentType := staticContentType(ext); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", staticCacheControl(ext))

	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func resolveStaticFile(absDist, rawURLPath string) (string, error) {
	// Reject raw traversal segments before path.Clean collapses them.
	for _, seg := range strings.Split(strings.ReplaceAll(rawURLPath, "\\", "/"), "/") {
		if seg == ".." {
			return "", os.ErrPermission
		}
	}

	cleanURL := path.Clean("/" + rawURLPath)
	rel := strings.TrimPrefix(cleanURL, "/")
	if rel == "" {
		rel = "index.html"
	}

	candidate := filepath.Join(absDist, filepath.FromSlash(rel))
	relCheck, err := filepath.Rel(absDist, candidate)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", os.ErrPermission
	}

	if fi, statErr := os.Stat(candidate); statErr == nil {
		if !fi.IsDir() {
			return candidate, nil
		}
		indexInDir := filepath.Join(candidate, "index.html")
		if ifi, iErr := os.Stat(indexInDir); iErr == nil && !ifi.IsDir() {
			return indexInDir, nil
		}
		return "", os.ErrNotExist
	}

	// Never fall back to index.html for explicit asset requests with an extension.
	if path.Ext(cleanURL) != "" {
		return "", os.ErrNotExist
	}
	fallback := filepath.Join(absDist, "index.html")
	if fi, statErr := os.Stat(fallback); statErr == nil && !fi.IsDir() {
		return fallback, nil
	}
	return "", os.ErrNotExist
}

func staticContentType(ext string) string {
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	default:
		return ""
	}
}

func staticCacheControl(ext string) string {
	switch ext {
	case ".html", ".htm", ".wasm":
		return "no-store"
	default:
		return "no-cache"
	}
}

func stripSessionCookie(req *http.Request) {
	cookies := req.Cookies()
	if len(cookies) == 0 {
		return
	}
	kept := make([]string, 0, len(cookies))
	removed := false
	for _, c := range cookies {
		if c.Name == sessionCookieName {
			removed = true
			continue
		}
		kept = append(kept, c.String())
	}
	if !removed {
		return
	}
	if len(kept) == 0 {
		req.Header.Del("Cookie")
		return
	}
	req.Header.Set("Cookie", strings.Join(kept, "; "))
}

func normalizeBackendURL(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = defaultBackendURL
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, fmt.Errorf("invalid backend URL %q: %w", raw, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported backend URL scheme %q (expected http or https)", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("backend URL %q missing host", raw)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return u, nil
}

func isLoopbackHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return isLoopbackHost(u.Hostname())
}

func formatListenURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}
