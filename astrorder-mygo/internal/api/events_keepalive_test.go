package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestSubscribeEventsAppKeepalivePingPongAndFilter(t *testing.T) {
	var pingsReceived atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/ws-ticket" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "t-ka", "expires_in": 60})
			return
		}
		if r.URL.Path != "/ws/v1/events" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		// Send an unsolicited server keepalive frame first.
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"keepalive","ts":1}`))

		// Read client application-level pings and reply pong; after first ping send a real event.
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var f struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &f) == nil && f.Type == "ping" {
				n := pingsReceived.Add(1)
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"pong","ts":2}`))
				if n == 2 {
					ev, _ := json.Marshal(EventEnvelope{
						ID:     "ev-after-ka",
						Cursor: 55,
						Type:   "session.upsert",
						Data:   json.RawMessage(`{"id":"s-ka"}`),
					})
					_ = conn.Write(r.Context(), websocket.MessageText, ev)
				}
			}
		}
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var disconnects atomic.Int32
	got := make(chan EventEnvelope, 4)
	go client.SubscribeEvents(
		ctx,
		func(ev EventEnvelope) { got <- ev },
		WithAppLevelKeepalive(true),
		WithPingInterval(40*time.Millisecond, 120*time.Millisecond),
		WithBackoff(20*time.Millisecond, 50*time.Millisecond),
		WithOnStatus(func(connected bool, _ error) {
			if !connected && ctx.Err() == nil {
				disconnects.Add(1)
			}
		}),
	)

	select {
	case ev := <-got:
		if ev.Type != "session.upsert" || ev.Cursor != 55 {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event after app-level keepalive pings")
	}
	cancel()

	if pingsReceived.Load() < 2 {
		t.Fatalf("expected >=2 app-level pings, got %d", pingsReceived.Load())
	}
	if disconnects.Load() != 0 {
		t.Fatalf("expected 0 disconnects while server responds to keepalive, got %d", disconnects.Load())
	}
}

func TestSubscribeEventsAppKeepaliveTimeoutTriggersReconnect(t *testing.T) {
	var connCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/ws-ticket" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": "t-timeout", "expires_in": 60})
			return
		}
		if r.URL.Path != "/ws/v1/events" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		n := connCount.Add(1)
		if n == 1 {
			// Simulate silent reverse-proxy blackhole: drain client writes silently without sending anything back.
			for {
				if _, _, err := conn.Read(r.Context()); err != nil {
					return
				}
			}
		}

		// Second connection is healthy and delivers an event immediately.
		ev, _ := json.Marshal(EventEnvelope{
			ID:     "ev-recovered",
			Cursor: 88,
			Type:   "session.upsert",
			Data:   json.RawMessage(`{"id":"s-recovered"}`),
		})
		_ = conn.Write(r.Context(), websocket.MessageText, ev)
		<-r.Context().Done()
	}))
	defer srv.Close()

	client := NewClientWithHTTP(srv.URL, "tok", srv.Client())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var sawTimeoutErr atomic.Bool
	got := make(chan EventEnvelope, 2)
	go client.SubscribeEvents(
		ctx,
		func(ev EventEnvelope) { got <- ev },
		WithAppLevelKeepalive(true),
		WithPingInterval(50*time.Millisecond, 50*time.Millisecond),
		WithBackoff(20*time.Millisecond, 50*time.Millisecond),
		WithOnStatus(func(connected bool, err error) {
			if !connected && err != nil && strings.Contains(err.Error(), "heartbeat timeout") {
				sawTimeoutErr.Store(true)
			}
		}),
	)

	select {
	case ev := <-got:
		if ev.Type != "session.upsert" || ev.Cursor != 88 {
			t.Fatalf("unexpected recovered event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto-reconnect after heartbeat timeout")
	}
	cancel()

	if connCount.Load() < 2 {
		t.Fatalf("expected reconnect (connCount >= 2), got %d", connCount.Load())
	}
	if !sawTimeoutErr.Load() {
		t.Fatal("expected heartbeat timeout disconnect error to be reported")
	}
}
