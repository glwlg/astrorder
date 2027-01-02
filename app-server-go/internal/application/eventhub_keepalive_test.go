package application

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

func TestEventHubWebSocketKeepaliveAndPingPong(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := NewEventHub(st)
	hub.SetWSKeepalive(60*time.Millisecond, 500*time.Millisecond)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeWebSocket(w, r, nil)
	}))
	defer server.Close()

	conn, _, err := websocket.Dial(ctx, strings.Replace(server.URL, "http:", "ws:", 1)+"?after=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	// 1. Client receives periodic application-level keepalive frames (without id/cursor
	//    so React's isEventEnvelope ignores them cleanly while browser WASM tracks liveness).
	_, raw, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("expected keepalive frame, got err: %v", err)
	}
	var ka map[string]any
	if err := json.Unmarshal(raw, &ka); err != nil {
		t.Fatalf("unmarshal keepalive: %v (%q)", err, raw)
	}
	if ka["type"] != "keepalive" {
		t.Fatalf("first frame type = %v, want keepalive", ka["type"])
	}
	if _, hasID := ka["id"]; hasID {
		t.Fatalf("keepalive frame should not include id field: %v", ka)
	}

	// 2. Client application-level ping elicits an immediate pong frame.
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"ping"}`)); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	gotPong := false
	for i := 0; i < 6; i++ {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read waiting for pong: %v", err)
		}
		var f map[string]any
		if json.Unmarshal(msg, &f) == nil && f["type"] == "pong" {
			gotPong = true
			break
		}
	}
	if !gotPong {
		t.Fatal("did not receive pong reply to client ping")
	}

	// 3. Real domain events still stream uninterrupted alongside keepalive frames.
	if err := hub.Publish(ctx, "fixture.keepalive_ok", map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	gotEvent := false
	for i := 0; i < 8; i++ {
		_, msg, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read waiting for event: %v", err)
		}
		var f map[string]any
		if json.Unmarshal(msg, &f) == nil && f["type"] == "fixture.keepalive_ok" {
			gotEvent = true
			break
		}
	}
	if !gotEvent {
		t.Fatal("did not receive published event while keepalive active")
	}
}

func TestEventHubWebSocketEvictsDeadClientOnPingTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	hub := NewEventHub(nil)
	hub.SetWSKeepalive(40*time.Millisecond, 80*time.Millisecond)

	handlerDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		hub.ServeWebSocket(w, r, nil)
	}))
	defer server.Close()

	// Dial and intentionally never call conn.Read so RFC 6455 Ping receives no Pong.
	conn, _, err := websocket.Dial(ctx, strings.Replace(server.URL, "http:", "ws:", 1)+"?after=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("expected ServeWebSocket to evict unresponsive peer after ping timeout")
	}

	hub.mu.RLock()
	subs := len(hub.subscribers)
	hub.mu.RUnlock()
	if subs != 0 {
		t.Fatalf("expected 0 subscribers after eviction, got %d", subs)
	}
}
