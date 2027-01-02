package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
	"github.com/coder/websocket"
)

func TestEventHubInitPublishedThroughAvoidsStartupFalseResync(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Simulate an existing database whose events table already rolled past the 1000-row
	// retention window (oldest cursor > 1).
	for c := int64(501); c <= 510; c++ {
		if _, err := st.DB().ExecContext(ctx,
			`INSERT INTO events(cursor,event_id,type,data,created_at) VALUES(?,?,?,?,datetime('now'))`,
			c, fmt.Sprintf("old-%d", c), "fixture.old", `{}`,
		); err != nil {
			t.Fatal(err)
		}
	}

	hub := NewEventHub(st)
	ch, unsub := hub.subscribe()
	defer unsub()

	nextEv, err := st.AppendEvent(ctx, store.Event{ID: "after-restart", Type: "session.upsert", AgentID: "a", SessionID: "s", Data: map[string]any{"status": "idle"}})
	if err != nil {
		t.Fatal(err)
	}
	hub.PublishCommitted([]store.Event{*nextEv})

	select {
	case got := <-ch:
		if got.Type == "resync_required" {
			t.Fatalf("startup emitted false resync_required instead of new committed event: %+v", got)
		}
		if got.Cursor != nextEv.Cursor || got.ID != "after-restart" {
			t.Fatalf("expected committed event cursor=%d, got %+v", nextEv.Cursor, got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for first post-startup event")
	}
}

func TestEventHubPureTransientBatchSkipsPublishMuAndSQLite(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := NewEventHub(st)
	ch, unsub := hub.subscribe()
	defer unsub()

	// Hold publishMu continuously to prove pure transient batches bypass publishMu & SQLite.
	hub.publishMu.Lock()
	defer hub.publishMu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		hub.PublishCommitted([]store.Event{
			{ID: "d1", Type: "message.delta", AgentID: "a", SessionID: "s", Data: map[string]any{"id": "m1", "text": "hello "}},
			{ID: "d2", Type: "message.delta", AgentID: "a", SessionID: "s", Data: map[string]any{"id": "m1", "text": "world"}},
		})
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("pure transient PublishCommitted blocked on publishMu")
	}

	got1 := <-ch
	got2 := <-ch
	if got1.Data["text"] != "hello " || got2.Data["text"] != "world" {
		t.Fatalf("unexpected transient events: %+v, %+v", got1, got2)
	}
}

func TestEventHubOverflowPreservesToolUpsertsAndCoalescesDeltas(t *testing.T) {
	hub := NewEventHub(nil)
	ch, unsub := hub.subscribeWithCapacity(16)
	defer unsub()

	// Enqueue initial tool message.upsert, then flood 100 low-priority codex.notification
	// and 100 message.delta chunks, then final completed tool message.upsert without draining.
	hub.broadcast(&store.Event{
		ID: "tool-start", Type: "message.upsert", AgentID: "a", SessionID: "s",
		Data: map[string]any{"id": "cmd-1", "role": "tool", "kind": "tool", "tool": map[string]any{"name": "commandExecution", "status": "running"}},
	})
	var expectedDelta strings.Builder
	for i := 0; i < 100; i++ {
		chunk := fmt.Sprintf("line-%d\n", i)
		expectedDelta.WriteString(chunk)
		hub.broadcast(&store.Event{
			ID: fmt.Sprintf("notif-%d", i), Type: "codex.notification", AgentID: "a", SessionID: "s",
			Data: map[string]any{"method": "item/commandExecution/outputDelta"},
		})
		hub.broadcast(&store.Event{
			ID: fmt.Sprintf("delta-%d", i), Type: "message.delta", AgentID: "a", SessionID: "s",
			Data: map[string]any{"id": "cmd-1", "role": "tool", "kind": "tool", "text": chunk},
		})
	}
	hub.broadcast(&store.Event{
		ID: "tool-done", Type: "message.upsert", AgentID: "a", SessionID: "s",
		Data: map[string]any{"id": "cmd-1", "role": "tool", "kind": "tool", "text": expectedDelta.String(), "tool": map[string]any{"name": "commandExecution", "status": "completed"}},
	})

	var got []*store.Event
	for {
		select {
		case ev := <-ch:
			got = append(got, ev)
		default:
			goto DONE
		}
	}
DONE:
	var sawStart, sawDone bool
	var coalescedText strings.Builder
	for _, ev := range got {
		if ev.Type == "resync_required" {
			t.Fatalf("burst transient deltas triggered destructive resync_required wipe: %+v", got)
		}
		if ev.Type == "message.upsert" && ev.ID == "tool-start" {
			sawStart = true
		}
		if ev.Type == "message.upsert" && ev.ID == "tool-done" {
			sawDone = true
		}
		if ev.Type == "message.delta" && ev.Data["id"] == "cmd-1" {
			s, _ := ev.Data["text"].(string)
			coalescedText.WriteString(s)
		}
	}
	if !sawStart || !sawDone {
		t.Fatalf("tool message.upsert transitions dropped during overflow: start=%v done=%v (got %d events)", sawStart, sawDone, len(got))
	}
	if coalescedText.String() != expectedDelta.String() {
		t.Fatalf("coalesced delta text mismatch: len=%d want=%d", coalescedText.Len(), expectedDelta.Len())
	}
}

func TestEventHubSlowReplayClientDoesNotOverflowDuringCatchup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := NewEventHub(st)
	hub.SetWSKeepalive(0, 0)

	const historyCount = 300
	for i := 1; i <= historyCount; i++ {
		if err := hub.Publish(ctx, "fixture.hist", map[string]any{"n": i}); err != nil {
			t.Fatal(err)
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub.ServeWebSocket(w, r, nil)
	}))
	defer server.Close()

	// Concurrently flood live transient bursts while the WS client replays 300 historical events.
	stopFlood := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 600; i++ {
			select {
			case <-stopFlood:
				return
			default:
				hub.PublishCommitted([]store.Event{{
					ID: fmt.Sprintf("flood-%d", i), Type: "codex.notification", AgentID: "a", SessionID: "s",
					Data: map[string]any{"i": i},
				}})
				time.Sleep(time.Millisecond)
			}
		}
	}()

	conn, _, err := websocket.Dial(ctx, strings.Replace(server.URL, "http:", "ws:", 1)+"?after=0", nil)
	if err != nil {
		close(stopFlood)
		wg.Wait()
		t.Fatal(err)
	}
	defer conn.CloseNow()

	replayed := 0
	for replayed < historyCount {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			close(stopFlood)
			wg.Wait()
			t.Fatalf("read replay %d: %v", replayed, err)
		}
		var wire struct {
			Cursor int64  `json:"cursor"`
			Type   string `json:"type"`
		}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if wire.Type == "resync_required" {
			close(stopFlood)
			wg.Wait()
			t.Fatalf("received spurious resync_required during replay at %d", replayed)
		}
		if wire.Type == "fixture.hist" {
			replayed++
		}
	}
	close(stopFlood)
	wg.Wait()

	// After catch-up, live durable event must still arrive cleanly.
	if err := hub.Publish(ctx, "fixture.live_after_replay", map[string]any{"ok": true}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatalf("read live after replay: %v", err)
		}
		var wire struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(raw, &wire) == nil {
			if wire.Type == "resync_required" {
				t.Fatal("received resync_required after replay")
			}
			if wire.Type == "fixture.live_after_replay" {
				return
			}
		}
	}
	t.Fatal("did not receive live event after replay")
}
