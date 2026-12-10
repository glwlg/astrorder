package application

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"astrorder.dev/app-server/internal/store"
)

func TestEventHubPublishAndReplay(t *testing.T) {
	tempDir := t.TempDir()
	st, err := store.Open(filepath.Join(tempDir, "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := NewEventHub(st)
	ch, unsub := hub.subscribe()
	defer unsub()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err = hub.Publish(ctx, "test.event", map[string]any{"key": "value"})
	if err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case ev := <-ch:
		if ev.Type != "test.event" || ev.Cursor <= 0 {
			t.Fatalf("unexpected event: %#v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
	}

	resync, events, err := st.ReplayEvents(context.Background(), 0)
	if err != nil || resync || len(events) == 0 {
		t.Fatalf("replay failed: resync=%v, events=%d, err=%v", resync, len(events), err)
	}
}
