package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestStaticServingWASMAndHTML(t *testing.T) {
	distDir := t.TempDir()
	htmlBody := []byte("<!doctype html><html><body>MyGo Preview</body></html>")
	wasmBody := []byte{0x00, 'a', 's', 'm', 0x01, 0x00, 0x00, 0x00}
	jsBody := []byte("console.log('wasm_exec');")

	if err := os.WriteFile(filepath.Join(distDir, "index.html"), htmlBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "astrorder.wasm"), wasmBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "wasm_exec.js"), jsBody, 0o644); err != nil {
		t.Fatal(err)
	}

	h, err := NewHandler(Config{
		DistDir:    distDir,
		BackendURL: "http://127.0.0.1:30001",
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// 1. Root serves index.html with text/html, COOP, and no-store.
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	gotHTML, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/html" {
		t.Errorf("GET / Content-Type = %q, want text/html", resp.Header.Get("Content-Type"))
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET / Cache-Control = %q, want no-store", got)
	}
	if got := resp.Header.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("GET / COOP = %q, want same-origin", got)
	}
	if !bytes.Equal(gotHTML, htmlBody) {
		t.Errorf("GET / body mismatch: got %q", gotHTML)
	}

	// 2. WASM asset serves exact application/wasm and no-store.
	resp, err = http.Get(ts.URL + "/astrorder.wasm")
	if err != nil {
		t.Fatalf("GET /astrorder.wasm: %v", err)
	}
	gotWASM, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /astrorder.wasm status = %d, want 200", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Type"); got != "application/wasm" {
		t.Errorf("GET /astrorder.wasm Content-Type = %q, want application/wasm", got)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("GET /astrorder.wasm Cache-Control = %q, want no-store", got)
	}
	if got := resp.Header.Get("Cross-Origin-Opener-Policy"); got != "same-origin" {
		t.Errorf("GET /astrorder.wasm COOP = %q, want same-origin", got)
	}
	if !bytes.Equal(gotWASM, wasmBody) {
		t.Errorf("GET /astrorder.wasm body mismatch")
	}

	// 3. JS asset serves application/javascript.
	resp, err = http.Get(ts.URL + "/wasm_exec.js")
	if err != nil {
		t.Fatalf("GET /wasm_exec.js: %v", err)
	}
	gotJS, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /wasm_exec.js status = %d, want 200", resp.StatusCode)
	}
	jsType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || jsType != "application/javascript" {
		t.Errorf("GET /wasm_exec.js Content-Type = %q, want application/javascript", resp.Header.Get("Content-Type"))
	}
	if !bytes.Equal(gotJS, jsBody) {
		t.Errorf("GET /wasm_exec.js body mismatch")
	}

	// 4. Missing asset with extension returns 404 (never HTML fallback).
	resp, err = http.Get(ts.URL + "/missing.wasm")
	if err != nil {
		t.Fatalf("GET /missing.wasm: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /missing.wasm status = %d, want 404", resp.StatusCode)
	}

	// 5. Path traversal attempt is rejected.
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/../escape.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Send raw path without client-side cleaning using httptest.ResponseRecorder.
	rr := httptest.NewRecorder()
	req.URL.Path = "/../escape.txt"
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Errorf("path traversal status = %d, want 403", rr.Code)
	}
}

func TestPreviewConfigEndpoint(t *testing.T) {
	const secret = "super-secret-browser-token-999"

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer backend.Close()

	h, err := NewHandler(Config{
		DistDir:    t.TempDir(),
		BackendURL: backend.URL,
		Token:      secret,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	resp, err := http.Get(ts.URL + previewConfigPath)
	if err != nil {
		t.Fatalf("GET %s: %v", previewConfigPath, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("preview config leaked raw secret token in JSON: %s", string(raw))
	}
	var cfg previewConfigResponse
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal preview config: %v (raw=%s)", err, string(raw))
	}
	if cfg.Backend != backend.URL || !cfg.Connected || !cfg.HasToken {
		t.Errorf("got config %+v, want backend=%q connected=true hasToken=true", cfg, backend.URL)
	}

	// Verify unreachable backend reports connected=false and hasToken=false when no token configured.
	backend.Close()
	hDown, err := NewHandler(Config{
		DistDir:    t.TempDir(),
		BackendURL: backend.URL,
		Token:      "",
	})
	if err != nil {
		t.Fatalf("NewHandler (down): %v", err)
	}
	rr := httptest.NewRecorder()
	hDown.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, previewConfigPath, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("down status = %d, want 200", rr.Code)
	}
	var downCfg previewConfigResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &downCfg); err != nil {
		t.Fatalf("unmarshal down config: %v", err)
	}
	if downCfg.Connected || downCfg.HasToken {
		t.Errorf("got down config %+v, want connected=false hasToken=false", downCfg)
	}
}

func TestReverseProxyHTTPAndAuthInjection(t *testing.T) {
	const secret = "discovered-bearer-token"

	type captured struct {
		Method   string `json:"method"`
		Path     string `json:"path"`
		Query    string `json:"query"`
		Auth     string `json:"auth"`
		Origin   string `json:"origin"`
		Host     string `json:"host"`
		Cookie   string `json:"cookie"`
		Body     string `json:"body"`
	}

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(captured{
			Method: r.Method,
			Path:   r.URL.Path,
			Query:  r.URL.RawQuery,
			Auth:   r.Header.Get("Authorization"),
			Origin: r.Header.Get("Origin"),
			Host:   r.Host,
			Cookie: r.Header.Get("Cookie"),
			Body:   string(body),
		})
	}))
	defer backend.Close()

	h, err := NewHandler(Config{
		DistDir:    t.TempDir(),
		BackendURL: backend.URL,
		Token:      secret,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	// 1. Verify all Astrorder backend paths proxy with auto Bearer auth + backend Origin.
	paths := []string{
		"/api/v1/bootstrap",
		"/health",
		"/sessions/s1",
		"/projects/p1",
		"/files/tree",
		"/git/status",
		"/attachments/img.png",
		"/agy-accounts",
		"/agy-accounts-quota",
		"/analytics/summary",
		"/skills/list",
		"/commands",
		"/commands/c1",
		"/presence",
		"/presence/live",
		"/noosphere",
		"/noosphere/overview",
	}
	for _, p := range paths {
		resp, err := http.Get(ts.URL + p + "?k=v")
		if err != nil {
			t.Fatalf("GET %s: %v", p, err)
		}
		var got captured
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			resp.Body.Close()
			t.Fatalf("decode %s: %v", p, err)
		}
		resp.Body.Close()
		if got.Path != p || got.Query != "k=v" {
			t.Errorf("%s: got path=%q query=%q", p, got.Path, got.Query)
		}
		if got.Auth != "Bearer "+secret {
			t.Errorf("%s: Authorization = %q, want %q", p, got.Auth, "Bearer "+secret)
		}
		if got.Origin != backend.URL {
			t.Errorf("%s: Origin = %q, want %q", p, got.Origin, backend.URL)
		}
	}

	// 2. Browser POST carrying preview Origin and stale astrorder_session cookie gets
	//    rewritten Origin, injected Bearer token, and stripped astrorder_session cookie.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/commands", strings.NewReader(`{"text":"hello"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1:30188")
	req.Header.Set("Cookie", "astrorder_session=stale-cookie; ui_pref=compact")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /api/v1/commands: %v", err)
	}
	var postGot captured
	_ = json.NewDecoder(resp.Body).Decode(&postGot)
	resp.Body.Close()

	if postGot.Method != http.MethodPost || postGot.Body != `{"text":"hello"}` {
		t.Errorf("POST forwarding mismatch: %+v", postGot)
	}
	if postGot.Origin != backend.URL {
		t.Errorf("POST Origin = %q, want %q", postGot.Origin, backend.URL)
	}
	if postGot.Auth != "Bearer "+secret {
		t.Errorf("POST Auth = %q, want %q", postGot.Auth, "Bearer "+secret)
	}
	if strings.Contains(postGot.Cookie, "astrorder_session") || !strings.Contains(postGot.Cookie, "ui_pref=compact") {
		t.Errorf("POST Cookie = %q, want stale astrorder_session stripped and ui_pref kept", postGot.Cookie)
	}

	// 3. Explicit Authorization header from caller is preserved (not overwritten).
	customReq, err := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	customReq.Header.Set("Authorization", "Bearer caller-supplied-token")
	resp, err = http.DefaultClient.Do(customReq)
	if err != nil {
		t.Fatalf("GET with custom auth: %v", err)
	}
	var customGot captured
	_ = json.NewDecoder(resp.Body).Decode(&customGot)
	resp.Body.Close()
	if customGot.Auth != "Bearer caller-supplied-token" {
		t.Errorf("custom Authorization = %q, want caller-supplied-token preserved", customGot.Auth)
	}
}

func TestReverseProxySSEStreaming(t *testing.T) {
	const secret = "sse-stream-secret"
	sendSecond := make(chan struct{})
	var gotAuth, gotOrigin string

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotOrigin = r.Header.Get("Origin")
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)

		_, _ = fmt.Fprint(w, "event: message.delta\ndata: {\"cursor\":1,\"chunk\":\"first\"}\n\n")
		flusher.Flush()

		select {
		case <-sendSecond:
		case <-r.Context().Done():
			return
		}

		_, _ = fmt.Fprint(w, "event: message.delta\ndata: {\"cursor\":2,\"chunk\":\"second\"}\n\n")
		flusher.Flush()
	}))
	defer backend.Close()

	h, err := NewHandler(Config{
		DistDir:    t.TempDir(),
		BackendURL: backend.URL,
		Token:      secret,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET SSE: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("SSE Content-Type = %q, want text/event-stream", ct)
	}

	readEvent := func(br *bufio.Reader) (string, error) {
		var lines []string
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				return "", err
			}
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				return strings.Join(lines, "\n"), nil
			}
			lines = append(lines, line)
		}
	}

	br := bufio.NewReader(resp.Body)

	// Event 1 must arrive immediately BEFORE we unblock sendSecond (proves FlushInterval: -1).
	firstCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		ev, err := readEvent(br)
		if err != nil {
			errCh <- err
			return
		}
		firstCh <- ev
	}()

	select {
	case err := <-errCh:
		t.Fatalf("read first SSE event: %v", err)
	case ev1 := <-firstCh:
		if !strings.Contains(ev1, `"chunk":"first"`) {
			t.Fatalf("unexpected first SSE event: %q", ev1)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first SSE event before stream close (proxy is buffering!)")
	}

	close(sendSecond)
	ev2, err := readEvent(br)
	if err != nil {
		t.Fatalf("read second SSE event: %v", err)
	}
	if !strings.Contains(ev2, `"chunk":"second"`) {
		t.Fatalf("unexpected second SSE event: %q", ev2)
	}
	if gotAuth != "Bearer "+secret {
		t.Errorf("SSE backend Authorization = %q, want %q", gotAuth, "Bearer "+secret)
	}
	if gotOrigin != backend.URL {
		t.Errorf("SSE backend Origin = %q, want %q", gotOrigin, backend.URL)
	}
}

func TestReverseProxyWebSocketUpgrade(t *testing.T) {
	const secret = "ws-upgrade-secret"
	var backendURL string

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/v1/events" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Origin") != backendURL {
			http.Error(w, "origin not allowed: "+r.Header.Get("Origin"), http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("after") != "42" {
			http.Error(w, "unexpected after query", http.StatusBadRequest)
			return
		}

		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()

		// Push an initial server event immediately after upgrade.
		if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"event.cursor","cursor":42}`)); err != nil {
			return
		}
		// Echo one client message back with a prefix to verify full-duplex tunneling.
		mt, msg, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), mt, append([]byte("echo:"), msg...))
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}))
	defer backend.Close()
	backendURL = backend.URL

	h, err := NewHandler(Config{
		DistDir:    t.TempDir(),
		BackendURL: backend.URL,
		Token:      secret,
	})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	ts := httptest.NewServer(h)
	defer ts.Close()

	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/v1/events?after=42"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Simulate a browser WASM client: sends preview Origin and NO Authorization header.
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{
			"Origin": []string{"http://127.0.0.1:30188"},
		},
	})
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("websocket.Dial failed (status=%d): %v", status, err)
	}
	defer conn.CloseNow()

	mt, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("ws read server push: %v", err)
	}
	if mt != websocket.MessageText || string(data) != `{"type":"event.cursor","cursor":42}` {
		t.Fatalf("unexpected server push: mt=%v data=%q", mt, string(data))
	}

	if err := conn.Write(ctx, websocket.MessageText, []byte("ping-mygo")); err != nil {
		t.Fatalf("ws write: %v", err)
	}
	mt, echoed, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("ws read echo: %v", err)
	}
	if mt != websocket.MessageText || string(echoed) != "echo:ping-mygo" {
		t.Fatalf("unexpected echo: mt=%v data=%q", mt, string(echoed))
	}
}
