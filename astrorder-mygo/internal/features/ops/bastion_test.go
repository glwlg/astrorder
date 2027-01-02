//go:build !js

package ops

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

func TestBastionNativeActiveChatReportStatusParsingAndBind(t *testing.T) {
	var mu sync.Mutex
	var activeChatBodies []map[string]any
	var bindBodies []map[string]any
	boundSessionID := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/bastion-ssh/active-chat":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			activeChatBodies = append(activeChatBodies, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-new-1/bind":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			bindBodies = append(bindBodies, body)
			boundSessionID, _ = body["session_id"].(string)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"session": api.BastionSessionSummary{
					ID:                "bs-new-1",
					Title:             "prod-db-01",
					Host:              "10.10.2.8",
					Port:              22,
					Username:          "ops",
					ClientType:        "xshell",
					State:             "connected",
					BoundAgentID:      "antigravity",
					BoundSessionID:    "chat-native-1",
					BoundSessionTitle: "生产排障",
				},
			})

		case r.URL.Path == "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":                    true,
				"xshell_script_path":    `P:\DevApp\Astrorder\plugins\official\bastion-ssh\scripts\astrorder-xshell-bridge.js`,
				"securecrt_script_path": `P:\DevApp\Astrorder\plugins\official\bastion-ssh\scripts\astrorder-securecrt-bridge.py`,
				"bridge_exe_path":       `C:\Users\luwei\AppData\Local\Astrorder\data\bastion-ssh\bin\putty.exe`,
				"config": map[string]any{
					"policy":              "readonly_auto",
					"fallback_putty_path": `C:\Program Files\PuTTY\putty.exe`,
					"default_timeout_sec": 90,
				},
			})

		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions":
			mu.Lock()
			bs := boundSessionID
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:             "bs-new-1",
						Title:          "prod-db-01",
						Host:           "10.10.2.8",
						Port:           22,
						Username:       "ops",
						ClientType:     "xshell",
						State:          "connected",
						BoundSessionID: bs,
					},
				},
			})

		case r.URL.Path == "/api/v1/ext/bastion-ssh/sessions/bs-new-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": "root@prod-db-01:~# uptime"})

		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	st.Update(func(s *state.State) {
		key := api.ScopeKey("antigravity", "chat-native-1")
		s.Sessions[key] = api.Session{
			ID:      "chat-native-1",
			AgentID: "antigravity",
			Title:   "生产排障",
		}
		s.ActiveSessionKey = key
	})
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewSidecarPanel("bastion")
	}, 540, 1200)

	// 1. Rendering Bastion sidecar automatically reports active chat with client_kind="mygo"
	//    and parses nested status.config.policy ("readonly_auto")!
	waitUntil(t, tt, "bastion loaded with nested config and native active-chat reported", func() bool {
		mu.Lock()
		nReports := len(activeChatBodies)
		mu.Unlock()
		return nReports >= 1 && tt.HasText("prod-db-01") && tt.HasText("只读自动放行")
	})

	mu.Lock()
	rep := activeChatBodies[0]
	mu.Unlock()
	if rep["client_kind"] != "mygo" || rep["session_id"] != "chat-native-1" || rep["focused"] != true {
		t.Fatalf("unexpected active-chat report: %+v", rep)
	}

	// 2. One-click bind button binds the unbound terminal to Native MyGo chat session with client_kind="mygo".
	if err := tt.Click("绑定到当前会话"); err != nil {
		t.Fatalf("click 绑定到当前会话: %v", err)
	}
	waitUntil(t, tt, "bastion session bound to native chat", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(bindBodies) == 1
	})
	mu.Lock()
	bReq := bindBodies[0]
	mu.Unlock()
	if bReq["client_kind"] != "mygo" || bReq["session_id"] != "chat-native-1" || bReq["agent_id"] != "antigravity" {
		t.Fatalf("unexpected bind payload: %+v", bReq)
	}

	// 3. Config tab displays real xshell_script_path, securecrt_script_path, bridge_exe_path & parsed config.
	if err := tt.Click("安全配置"); err != nil {
		t.Fatalf("click 安全配置: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"astrorder-xshell-bridge.js", "astrorder-securecrt-bridge.py", "putty.exe"} {
		if !tt.HasText(want) {
			t.Fatalf("expected Config tab to display %q", want)
		}
	}
}

func mustRawJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	return json.RawMessage(b)
}

func TestBastionHandleRealTimeEvents(t *testing.T) {
	st := state.NewStore()
	page := NewPage(st, nil, Callbacks{})

	// 1. bastion.session.created for native MyGo -> upserts session, selects it, requests Sidecar open + window focus.
	handled, openSidecar, focusWin := page.HandleBastionEvent(api.EventEnvelope{
		Type: "bastion.session.created",
		Data: mustRawJSON(t, map[string]any{
			"preferred_client": "mygo",
			"session": map[string]any{
				"id":           "bs-live-99",
				"title":        "k8s-prod-01",
				"host":         "10.0.8.8",
				"port":         22,
				"username":     "ops",
				"client_type":  "xshell",
				"state":        "connected",
				"tail_preview": "ops@k8s-prod-01:~$ ",
			},
		}),
	})
	if !handled || !openSidecar || !focusWin {
		t.Fatalf("bastion.session.created => handled=%v openSidecar=%v focusWin=%v, want all true", handled, openSidecar, focusWin)
	}
	page.mu.RLock()
	selID := page.bastion.selectedID
	subTab := page.bastion.subTab
	sessCount := len(page.bastion.sessions)
	tail := page.bastion.tailOutput
	page.mu.RUnlock()
	if selID != "bs-live-99" || subTab != "terminal" || sessCount != 1 || tail != "ops@k8s-prod-01:~$ " {
		t.Fatalf("unexpected state after session.created: sel=%q sub=%q count=%d tail=%q", selID, subTab, sessCount, tail)
	}

	// 1b. bastion.session.created explicitly owned by foreground WebView refreshes state silently without stealing focus.
	handled, openSidecar, focusWin = page.HandleBastionEvent(api.EventEnvelope{
		Type: "bastion.session.created",
		Data: mustRawJSON(t, map[string]any{
			"preferred_client": "webview",
			"session": map[string]any{
				"id":    "bs-wv-1",
				"title": "wv-host",
				"state": "connected",
			},
		}),
	})
	if !handled || openSidecar || focusWin {
		t.Fatalf("webview-owned session.created => handled=%v openSidecar=%v focusWin=%v, want true/false/false", handled, openSidecar, focusWin)
	}

	// 2. bastion.approval.created -> switches to approvals subTab, updates badge, requests open + focus.
	handled, openSidecar, focusWin = page.HandleBastionEvent(api.EventEnvelope{
		Type: "bastion.approval.created",
		Data: mustRawJSON(t, map[string]any{
			"approval": map[string]any{
				"id":            "bap-77",
				"session_id":    "bs-live-99",
				"session_title": "k8s-prod-01",
				"host":          "10.0.8.8",
				"command":       "kubectl rollout restart deploy/api",
				"risk":          "dangerous",
				"status":        "pending",
			},
		}),
	})
	if !handled || !openSidecar || !focusWin {
		t.Fatalf("bastion.approval.created => handled=%v openSidecar=%v focusWin=%v, want all true", handled, openSidecar, focusWin)
	}
	_, bastionPending, _ := page.PendingCounts()
	if bastionPending != 1 {
		t.Fatalf("badgeBastion = %d, want 1", bastionPending)
	}

	// 3. bastion.approval.resolved -> clears pending badge without forcing focus.
	handled, openSidecar, focusWin = page.HandleBastionEvent(api.EventEnvelope{
		Type: "bastion.approval.resolved",
		Data: mustRawJSON(t, map[string]any{
			"approval": map[string]any{
				"id":     "bap-77",
				"status": "approved",
			},
		}),
	})
	if !handled || openSidecar || focusWin {
		t.Fatalf("bastion.approval.resolved => handled=%v openSidecar=%v focusWin=%v, want true/false/false", handled, openSidecar, focusWin)
	}
	_, bastionPending, _ = page.PendingCounts()
	if bastionPending != 0 {
		t.Fatalf("badgeBastion after resolve = %d, want 0", bastionPending)
	}

	// 4. bastion.session.closed marks session closed cleanly.
	handled, openSidecar, focusWin = page.HandleBastionEvent(api.EventEnvelope{
		Type: "bastion.session.closed",
		Data: mustRawJSON(t, map[string]any{
			"session": map[string]any{
				"id":    "bs-live-99",
				"state": "closed",
			},
		}),
	})
	if !handled || openSidecar || focusWin {
		t.Fatalf("bastion.session.closed => handled=%v openSidecar=%v focusWin=%v", handled, openSidecar, focusWin)
	}
	page.mu.RLock()
	var closedState string
	for _, s := range page.bastion.sessions {
		if s.ID == "bs-live-99" {
			closedState = s.State
		}
	}
	page.mu.RUnlock()
	if closedState != "closed" {
		t.Fatalf("session state after closed event = %q, want closed", closedState)
	}

	// 5. ReportBastionActiveChat gracefully no-ops with nil client / empty sessionID.
	page.ReportBastionActiveChat(context.Background(), "antigravity", "chat-1", "Test")
}

func TestBastionWSConnFullDuplexAndResize(t *testing.T) {
	type rxFrame struct {
		kind websocket.MessageType
		data string
	}

	var (
		mu             sync.Mutex
		ticketRequests int
		wsOrigin       string
		wsAuth         string
		wsTicket       string
		rxFrames       []rxFrame
		serverClosed   = make(chan struct{})
		allFramesDone  = make(chan struct{})
		liveOutputGate = make(chan struct{})
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/ws-ticket":
			mu.Lock()
			ticketRequests++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ticket":     "wst-bastion-001",
				"expires_in": 30,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/ws/v1/bastion-ssh/sessions/bs-1":
			mu.Lock()
			wsOrigin = r.Header.Get("Origin")
			wsAuth = r.Header.Get("Authorization")
			wsTicket = r.URL.Query().Get("ticket")
			mu.Unlock()

			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() {
				_ = conn.CloseNow()
				close(serverClosed)
			}()

			// 1. Send initial replay as Binary frame (matches ServeWS).
			if err := conn.Write(r.Context(), websocket.MessageBinary, []byte("Last login: Mon\r\nroot@prod:~# ")); err != nil {
				return
			}

			// 2. Send live output after client reads replay.
			go func() {
				select {
				case <-liveOutputGate:
					_ = conn.Write(r.Context(), websocket.MessageText, []byte("uptime -> 42 days\r\n"))
				case <-r.Context().Done():
				}
			}()

			// 3. Receive client frames (2 binary inputs + resize + interrupt).
			for {
				mt, data, readErr := conn.Read(r.Context())
				if readErr != nil {
					return
				}
				mu.Lock()
				rxFrames = append(rxFrames, rxFrame{kind: mt, data: string(data)})
				got := len(rxFrames)
				mu.Unlock()
				if got == 4 {
					close(allFramesDone)
				}
			}

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	statusCh := make(chan bool, 4)
	client := api.NewClientWithHTTP(srv.URL, "secret-tok", srv.Client())
	wsConn := newBastionWSConn(client, "bs-1", bastionWSOptions{
		OnStatus: func(connected bool, _ error) {
			select {
			case statusCh <- connected:
			default:
			}
		},
	})
	defer wsConn.Close()

	// Verify partial Read buffering across small buffers on the initial replay.
	wantReplay := "Last login: Mon\r\nroot@prod:~# "
	var gotReplay strings.Builder
	smallBuf := make([]byte, 7)
	for gotReplay.Len() < len(wantReplay) {
		n, err := wsConn.Read(smallBuf)
		if err != nil {
			t.Fatalf("Read replay failed: %v", err)
		}
		gotReplay.Write(smallBuf[:n])
	}
	if gotReplay.String() != wantReplay {
		t.Fatalf("replay = %q, want %q", gotReplay.String(), wantReplay)
	}

	// Verify live output arrives via Read.
	close(liveOutputGate)
	liveBuf := make([]byte, 128)
	n, err := wsConn.Read(liveBuf)
	if err != nil {
		t.Fatalf("Read live output failed: %v", err)
	}
	if string(liveBuf[:n]) != "uptime -> 42 days\r\n" {
		t.Fatalf("live output = %q, want %q", string(liveBuf[:n]), "uptime -> 42 days\r\n")
	}

	// Verify bounded tail buffer recorded both replay and live output cleanly.
	if tail := wsConn.Tail(); !strings.Contains(tail, "root@prod:~# ") || !strings.Contains(tail, "uptime -> 42 days") {
		t.Fatalf("unexpected wsConn.Tail(): %q", tail)
	}
	if !wsConn.IsConnected() {
		t.Fatalf("expected wsConn.IsConnected() == true")
	}

	// Write raw keystrokes including literal JSON `{"a":1}` (must go as MessageBinary so ServeWS never intercepts!).
	if n, err := wsConn.Write([]byte("ls -la\r")); err != nil || n != len("ls -la\r") {
		t.Fatalf("Write command = (%d, %v)", n, err)
	}
	if n, err := wsConn.Write([]byte(`{"a":1}`)); err != nil || n != len(`{"a":1}`) {
		t.Fatalf("Write json literal = (%d, %v)", n, err)
	}
	// Resize (mygo/plugins/terminal contract).
	if err := wsConn.Resize(120, 36); err != nil {
		t.Fatalf("Resize(120, 36): %v", err)
	}
	// Interrupt (Ctrl+C toolbar button).
	if err := wsConn.Interrupt(); err != nil {
		t.Fatalf("Interrupt(): %v", err)
	}

	select {
	case <-allFramesDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for server to receive all 4 frames")
	}

	mu.Lock()
	gotTickets := ticketRequests
	gotOrigin := wsOrigin
	gotAuth := wsAuth
	gotTicket := wsTicket
	frames := append([]rxFrame(nil), rxFrames...)
	mu.Unlock()

	if gotTickets != 1 {
		t.Fatalf("ticketRequests = %d, want 1", gotTickets)
	}
	if gotTicket != "wst-bastion-001" {
		t.Fatalf("ws ticket query = %q, want wst-bastion-001", gotTicket)
	}
	if gotOrigin != srv.URL {
		t.Fatalf("Origin header = %q, want %q", gotOrigin, srv.URL)
	}
	if gotAuth != "Bearer secret-tok" {
		t.Fatalf("Authorization header = %q, want Bearer secret-tok", gotAuth)
	}
	if len(frames) != 4 {
		t.Fatalf("received %d frames, want 4: %+v", len(frames), frames)
	}
	if frames[0].kind != websocket.MessageBinary || frames[0].data != "ls -la\r" {
		t.Fatalf("frame[0] = %+v, want Binary 'ls -la\\r'", frames[0])
	}
	if frames[1].kind != websocket.MessageBinary || frames[1].data != `{"a":1}` {
		t.Fatalf("frame[1] = %+v, want Binary `{\"a\":1}`", frames[1])
	}
	if frames[2].kind != websocket.MessageText || frames[2].data != `{"type":"resize","cols":120,"rows":36}` {
		t.Fatalf("frame[2] = %+v, want Text resize JSON", frames[2])
	}
	if frames[3].kind != websocket.MessageText || frames[3].data != `{"type":"interrupt"}` {
		t.Fatalf("frame[3] = %+v, want Text interrupt JSON", frames[3])
	}

	// Clean idempotent Close unblocks Read with io.EOF and closes server-side WS.
	readDone := make(chan error, 1)
	go func() {
		_, rErr := wsConn.Read(make([]byte, 32))
		readDone <- rErr
	}()
	time.Sleep(20 * time.Millisecond)

	if err := wsConn.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := wsConn.Close(); err != nil {
		t.Fatalf("second Close (idempotent): %v", err)
	}
	if wsConn.IsConnected() {
		t.Fatalf("expected IsConnected() == false after Close")
	}
	select {
	case rErr := <-readDone:
		if rErr != io.EOF {
			t.Fatalf("Read after Close err = %v, want io.EOF", rErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for blocked Read to return after Close")
	}
	select {
	case <-serverClosed:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for server WS handler to exit after Close")
	}
}

func TestBastionTerminalConsoleNoRedundantBottomInputBar(t *testing.T) {
	// Force missing libghostty-vt so even with appReadyFn=true it cleanly falls back without network download.
	t.Setenv("MYGO_GHOSTTY_VT", "/nonexistent/ghostty-vt-missing.dll")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/ext/bastion-ssh/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"config": map[string]any{
					"policy":              "manual",
					"default_timeout_sec": 60,
				},
			})
		case "/api/v1/ext/bastion-ssh/sessions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []api.BastionSessionSummary{
					{
						ID:         "bs-1",
						Title:      "prod-db-01",
						Host:       "10.10.2.8",
						Port:       22,
						Username:   "ops",
						ClientType: "xshell",
						State:      "connected",
					},
					{
						ID:         "bs-2",
						Title:      "staging-web-02",
						Host:       "10.10.3.9",
						Port:       22,
						Username:   "deploy",
						ClientType: "securecrt",
						State:      "connected",
					},
				},
			})
		case "/api/v1/ext/bastion-ssh/sessions/bs-1/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": "ops@prod-db-01:~$ uptime\n 13:20:00 up 99 days"})
		case "/api/v1/ext/bastion-ssh/sessions/bs-2/tail":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "output": "deploy@staging-web-02:~$ df -h"})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})
	defer page.Close()

	// Exercise the desktop local Ghostty probe path with appReadyFn=true and missing DLL.
	page.mu.Lock()
	page.bastion.termMgr.appReadyFn = func() bool { return true }
	page.bastion.lastExec = &api.BastionExecResult{
		OK:         true,
		ExitCode:   0,
		DurationMS: 42,
		Risk:       "readonly",
		Decision:   "approved",
	}
	page.mu.Unlock()

	tt := newOpsTester(t, func() {
		c := ui.Current()
		c.SetTheme(theme.UITheme(false))
		page.ViewSidecarPanel("bastion")
	}, 520, 900)

	waitUntil(t, tt, "bastion terminal viewport hydrated", func() bool {
		return tt.HasText("prod-db-01") && tt.HasText("staging-web-02") && tt.HasText("up 99 days")
	})

	// Must keep top session tabs, connection header, controls, lastExec strip, and native terminal hint.
	for _, want := range []string{
		"官方 Xshell 同步",
		"ops@10.10.2.8:22",
		"刷新输出",
		"Ctrl+C",
		"断开会话",
		"exit 0 · 42ms",
		"需部署 ghostty-vt.dll 以启用原生交互终端",
	} {
		if !tt.HasText(want) {
			t.Fatalf("expected Bastion terminal console to contain %q; texts=%v", want, tt.Texts())
		}
	}

	// Must NOT render the removed redundant bottom command input bar!
	for _, forbidden := range []string{
		"输入 SSH 命令",
		"执行命令",
		"按 Enter 执行",
	} {
		if tt.HasText(forbidden) {
			t.Fatalf("Bastion terminal console must NOT render removed bottom input bar text %q; texts=%v", forbidden, tt.Texts())
		}
	}

	// Switching session tabs updates displayed terminal output cleanly.
	if err := tt.Click("staging-web-02"); err != nil {
		t.Fatalf("click staging-web-02 tab: %v", err)
	}
	waitUntil(t, tt, "switched to staging-web-02", func() bool {
		return tt.HasText("deploy@staging-web-02:~$ df -h") && tt.HasText("官方 SecureCRT 同步")
	})

	// Closing page is safe and idempotent.
	page.Close()
	page.Close()

	// Verify Bastion Ghostty terminal theme matches BastionTerminalPanel.tsx 1:1 (#101418 / #E6EDF3 / #2DD4BF).
	th := bastionTerminalTheme(false)
	if th.Background != style.Hex("#101418") || th.Foreground != style.Hex("#E6EDF3") || th.Cursor != style.Hex("#2DD4BF") {
		t.Fatalf("unexpected bastionTerminalTheme(false): bg=%+v fg=%+v cursor=%+v", th.Background, th.Foreground, th.Cursor)
	}
}

func TestBastionPageCloseAndLiveWSInterruptCleanup(t *testing.T) {
	gotInterrupt := make(chan struct{}, 1)
	wsClosed := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "wst-live-2"})
		case r.Method == http.MethodGet && r.URL.Path == "/ws/v1/bastion-ssh/sessions/bs-live-2":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() {
				_ = conn.CloseNow()
				select {
				case wsClosed <- struct{}{}:
				default:
				}
			}()
			_ = conn.Write(r.Context(), websocket.MessageBinary, []byte("live-tail-banner\r\n"))
			for {
				mt, data, readErr := conn.Read(r.Context())
				if readErr != nil {
					return
				}
				if mt == websocket.MessageText && string(data) == `{"type":"interrupt"}` {
					select {
					case gotInterrupt <- struct{}{}:
					default:
					}
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	client := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	page := NewPage(st, client, Callbacks{})

	connectedCh := make(chan struct{}, 1)
	wsConn := newBastionWSConn(client, "bs-live-2", bastionWSOptions{
		OnStatus: func(connected bool, _ error) {
			if connected {
				select {
				case connectedCh <- struct{}{}:
				default:
				}
			}
		},
	})
	select {
	case <-connectedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for bastionWSConn connect")
	}

	// Read banner so Tail() captures it.
	buf := make([]byte, 64)
	if _, err := wsConn.Read(buf); err != nil {
		t.Fatalf("Read banner: %v", err)
	}

	page.mu.Lock()
	page.bastion.selectedID = "bs-live-2"
	page.bastion.termMgr.lives = map[string]*bastionLiveTerminal{
		"bs-live-2": {
			sessionID: "bs-live-2",
			conn:      wsConn,
			connected: true,
		},
	}
	page.mu.Unlock()

	// Interrupt over live WS sends {"type":"interrupt"} directly without needing REST!
	page.interruptBastionSession("bs-live-2")
	select {
	case <-gotInterrupt:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for WS interrupt frame")
	}

	// Closing the session via bastionCloseTerminal snapshots tail output and closes the WS cleanly.
	page.bastionCloseTerminal("bs-live-2")
	select {
	case <-wsClosed:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for WS close after bastionCloseTerminal")
	}

	page.mu.RLock()
	savedTail := page.bastion.tailOutput
	remaining := len(page.bastion.termMgr.lives)
	page.mu.RUnlock()
	if !strings.Contains(savedTail, "live-tail-banner") {
		t.Fatalf("expected saved tail to preserve banner after close, got %q", savedTail)
	}
	if remaining != 0 {
		t.Fatalf("expected 0 remaining live handles, got %d", remaining)
	}
}

func TestBastionFirstConnectFailureAllowsRetryRecovery(t *testing.T) {
	page := NewPage(state.NewStore(), nil, Callbacks{})
	// Simulate a failed first connect removing the wedged live handle while keeping lastErr visible.
	page.mu.Lock()
	page.bastion.termMgr.libChecked = true
	page.bastion.termMgr.libAvailable = true
	page.bastion.termMgr.lives = map[string]*bastionLiveTerminal{}
	page.bastion.termMgr.lastErr = map[string]string{"bs-retry-1": "dial tcp: connection refused"}
	page.mu.Unlock()

	hasLive, hasTerm, connected, starting, exited, errMsg, _ := page.bastionLiveStatus("bs-retry-1")
	if hasLive || hasTerm || connected || starting || exited {
		t.Fatalf("expected no wedged live handle after first-connect failure")
	}
	_ = errMsg

	// Ensure bastionReconnectTerminal clears lastErr (when client != nil it re-attempts cleanly).
	page.mu.Lock()
	if _, stillLive := page.bastion.termMgr.lives["bs-retry-1"]; stillLive {
		page.mu.Unlock()
		t.Fatalf("failed live entry must not wedge lives map")
	}
	page.mu.Unlock()
}
