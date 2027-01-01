package mobile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"astrorder.dev/mygo/internal/api"
	"astrorder.dev/mygo/internal/state"
)

func TestMobileForegroundResumeWakesWSAndRefreshesSessionsAndMessages(t *testing.T) {
	var bootCount atomic.Int32
	var msgCount atomic.Int32
	var wsDials atomic.Int32
	wsConnected := make(chan int32, 8)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bootstrap":
			n := bootCount.Add(1)
			title := "休眠前标题"
			if n >= 2 {
				title = "唤醒后最新标题"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Cursor: int64(n * 10),
				Agents: []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity", Status: "ready"}},
				Sessions: []api.Session{{
					ID:        "sess-1",
					AgentID:   "agy-1",
					Title:     title,
					Status:    "idle",
					UpdatedAt: time.Now().UTC().Format(time.RFC3339),
				}},
			})
		case "/api/v1/sessions/sess-1/messages":
			n := msgCount.Add(1)
			msgs := []api.Message{{ID: "m-1", SessionID: "sess-1", AgentID: "agy-1", Role: "assistant", Kind: "message", Text: "休眠前消息"}}
			if n >= 2 {
				msgs = append(msgs, api.Message{ID: "m-2", SessionID: "sess-1", AgentID: "agy-1", Role: "assistant", Kind: "message", Text: "休眠期间产生的新回复"})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": msgs})
		case "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tk-1", "expires_in": 60})
		case "/ws/v1/events":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			wsConnected <- wsDials.Add(1)
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		app.Stop()
	}()
	app.Start(ctx)

	// Wait for initial WS connection and initial message load.
	select {
	case <-wsConnected:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for initial WS connection")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if msgCount.Load() >= 1 && bootCount.Load() >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Simulate iOS going to background and waking back up (firing both power_resume and did_become_active).
	app.HandleEnterBackground()
	app.HandleForegroundResume("power_resume")
	// Duplicate immediate callback within 800ms must debounce cleanly.
	app.HandleForegroundResume("did_become_active")

	// WS must immediately tear down the old socket and dial a fresh one!
	select {
	case dialN := <-wsConnected:
		if dialN < 2 {
			t.Fatalf("expected fresh WS dial #2 on resume, got #%d", dialN)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for WS reconnect after foreground resume")
	}

	// Both session metadata AND active session messages must refresh automatically!
	deadline = time.Now().Add(4 * time.Second)
	var gotTitle string
	var gotMsgCount int
	for time.Now().Before(deadline) {
		st.Read(func(s *state.State) {
			key := api.ScopeKey("agy-1", "sess-1")
			gotTitle = s.Sessions[key].Title
			gotMsgCount = len(s.Messages[key])
		})
		if gotTitle == "唤醒后最新标题" && gotMsgCount == 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if gotTitle != "唤醒后最新标题" || gotMsgCount != 2 {
		t.Fatalf("expected refreshed session & messages after resume, got title=%q msgs=%d (boot=%d msgCalls=%d)",
			gotTitle, gotMsgCount, bootCount.Load(), msgCount.Load())
	}
}

func TestMobileWSDisconnectReconnectTriggersAutomaticResync(t *testing.T) {
	var bootCount atomic.Int32
	var wsDials atomic.Int32
	firstConnCh := make(chan *websocket.Conn, 1)
	reconnectedCh := make(chan struct{}, 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bootstrap":
			n := bootCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(api.BootstrapPayload{
				Cursor: int64(n * 5),
				Agents: []api.Agent{{ID: "agy-1", Kind: "antigravity", Name: "Antigravity", Status: "ready"}},
				Sessions: []api.Session{{
					ID:        "sess-r",
					AgentID:   "agy-1",
					Title:     "重连同步测试",
					Status:    "idle",
					UpdatedAt: time.Now().UTC().Format(time.RFC3339),
				}},
			})
		case "/api/v1/auth/ws-ticket":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "tk-r", "expires_in": 60})
		case "/ws/v1/events":
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			dial := wsDials.Add(1)
			if dial == 1 {
				firstConnCh <- conn
			} else {
				reconnectedCh <- struct{}{}
			}
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	defer srv.Close()

	st := state.NewStore()
	cl := api.NewClientWithHTTP(srv.URL, "tok", srv.Client())
	app := NewMobileApp(st, cl, ServerConfig{ActiveURL: srv.URL, Token: "tok"})

	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		app.Stop()
	}()
	app.Start(ctx)

	var firstConn *websocket.Conn
	select {
	case firstConn = <-firstConnCh:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for first WS conn")
	}

	// Simulate silent network drop on server side -> client reconnects -> must auto-resync bootstrap!
	_ = firstConn.Close(websocket.StatusGoingAway, "sleep drop")

	select {
	case <-reconnectedCh:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for automatic WS reconnect")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if bootCount.Load() >= 2 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if bootCount.Load() < 2 {
		t.Fatalf("expected automatic bootstrap resync after WS reconnect, got bootCount=%d", bootCount.Load())
	}
}
