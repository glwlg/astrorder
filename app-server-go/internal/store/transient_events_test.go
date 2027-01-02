package store

import (
	"fmt"
	"sync"
	"testing"
)

func TestTransientEventRingPreservesToolUpsertsUnderDeltaBurst(t *testing.T) {
	ring := NewTransientEventRing(64)

	const toolCount = 20
	// Flood with deltas interleaved with tool message.upsert and task.live frames.
	for i := 0; i < 500; i++ {
		ring.Push(&Event{
			ID:        fmt.Sprintf("delta-%d", i),
			Type:      "message.delta",
			AgentID:   "codex",
			SessionID: "sess-1",
			Data:      map[string]any{"delta": "chunk"},
		})
		if i < toolCount {
			ring.Push(&Event{
				ID:        fmt.Sprintf("tool-ev-%d", i),
				Type:      "message.upsert",
				AgentID:   "codex",
				SessionID: "sess-1",
				Data:      map[string]any{"id": fmt.Sprintf("tool-%d", i), "kind": "tool"},
			})
		}
		if i%5 == 0 {
			ring.Push(&Event{
				ID:        fmt.Sprintf("notif-%d", i),
				Type:      "codex.notification",
				AgentID:   "codex",
				SessionID: "sess-1",
			})
		}
	}

	drained := ring.Drain(0)
	if len(drained) != 64 {
		t.Fatalf("expected full ring of 64 events (no batch wipe), got %d", len(drained))
	}
	seenTools := make(map[string]bool)
	for _, ev := range drained {
		if ev.Type == "message.upsert" {
			seenTools[ev.ID] = true
		}
	}
	if len(seenTools) != toolCount {
		t.Fatalf("lost tool message.upsert frames under delta burst: got %d/%d", len(seenTools), toolCount)
	}
	stats := ring.Stats()
	if stats.DroppedDeltas == 0 || stats.CriticalEvictions != 0 {
		t.Fatalf("expected only droppable deltas evicted, got stats=%+v", stats)
	}
}

func TestTransientEventRingNeverWipesBatchWhenFullOfCriticalFrames(t *testing.T) {
	ring := NewTransientEventRing(8)
	for i := 0; i < 10; i++ {
		ring.Push(&Event{
			ID:   fmt.Sprintf("upsert-%d", i),
			Type: "message.upsert",
		})
	}
	// Incoming droppable delta must be shed rather than evicting any critical frame.
	if ok := ring.Push(&Event{ID: "late-delta", Type: "message.delta"}); ok {
		t.Fatal("expected droppable delta to be shed when ring is full of non-droppable events")
	}

	drained := ring.Drain(0)
	if len(drained) != 8 {
		t.Fatalf("expected 8 most recent critical events preserved, got %d", len(drained))
	}
	// Oldest two (0, 1) ring-evicted individually; 2..9 must all remain in order.
	for idx, ev := range drained {
		want := fmt.Sprintf("upsert-%d", idx+2)
		if ev.ID != want {
			t.Fatalf("drained[%d]=%q want %q", idx, ev.ID, want)
		}
	}
	stats := ring.Stats()
	if stats.CriticalEvictions != 2 || stats.DroppedDeltas != 1 {
		t.Fatalf("unexpected stats=%+v", stats)
	}
}

func TestTransientEventRingConcurrentPushPopRace(t *testing.T) {
	ring := NewTransientEventRing(128)
	cache := NewTransientSessionCache(8, 32)

	var wg sync.WaitGroup
	// 4 producers pushing mixed deltas & tool upserts.
	for p := 0; p < 4; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			sid := fmt.Sprintf("sess-%d", p)
			for i := 0; i < 200; i++ {
				delta := &Event{
					ID:        fmt.Sprintf("p%d-d%d", p, i),
					Type:      "message.delta",
					AgentID:   "codex",
					SessionID: sid,
					Data:      map[string]any{"delta": "x"},
				}
				ring.Push(delta)
				cache.Record(*delta)
				if i%10 == 0 {
					tool := &Event{
						ID:        fmt.Sprintf("p%d-t%d", p, i),
						Type:      "message.upsert",
						AgentID:   "codex",
						SessionID: sid,
						Data:      map[string]any{"id": fmt.Sprintf("tool-%d", i/10), "status": "completed"},
					}
					ring.Push(tool)
					cache.Record(*tool)
				}
			}
		}(p)
	}

	// 2 consumers draining & reading snapshots concurrently.
	done := make(chan struct{})
	var consumerWG sync.WaitGroup
	for c := 0; c < 2; c++ {
		consumerWG.Add(1)
		go func(c int) {
			defer consumerWG.Done()
			for {
				select {
				case <-done:
					_ = ring.Drain(0)
					return
				default:
					if ev, ok := ring.Pop(); ok && ev == nil {
						t.Error("Pop returned nil event with ok=true")
					}
					_ = ring.Drain(16)
					_ = cache.Snapshot("codex", fmt.Sprintf("sess-%d", c))
					_ = ring.Stats()
				}
			}
		}(c)
	}

	wg.Wait()
	close(done)
	consumerWG.Wait()

	// Verify cache retained all 20 tool upserts per session (never displaced by deltas).
	for p := 0; p < 4; p++ {
		snap := cache.Snapshot("codex", fmt.Sprintf("sess-%d", p))
		if len(snap) != 20 {
			t.Fatalf("sess-%d cached tool snapshots=%d want 20", p, len(snap))
		}
		for _, ev := range snap {
			if ev.Type != "message.upsert" {
				t.Fatalf("unexpected non-upsert cached: %+v", ev)
			}
		}
	}

	// Updating same tool ID updates in place without duplicating.
	cache.Record(Event{
		ID:        "upd",
		Type:      "message.upsert",
		AgentID:   "codex",
		SessionID: "sess-0",
		Data:      map[string]any{"id": "tool-0", "status": "updated"},
	})
	snap0 := cache.Snapshot("codex", "sess-0")
	if len(snap0) != 20 || snap0[0].Data["status"] != "updated" {
		t.Fatalf("in-place tool update failed: len=%d first=%+v", len(snap0), snap0[0])
	}

	cache.ClearSession("codex", "sess-0")
	if got := cache.Snapshot("codex", "sess-0"); len(got) != 0 {
		t.Fatalf("ClearSession left %d items", len(got))
	}
}
