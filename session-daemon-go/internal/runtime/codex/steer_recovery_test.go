package codex

import (
	"context"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func TestLateNativeCompletionReconcilesUnconfirmedSendAdmission(t *testing.T) {
	rt := New(Config{})
	defer rt.Close()
	rt.setSession("thread", "idle")
	frames := make(chan map[string]any, 2)
	rt.stdin = captureWriter{frames}
	a := NewAdapter(Config{}, nil)
	a.sessions["thread"] = &adapterSession{runtime: rt, inputUnconfirmed: true}
	defer a.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := a.Command(ctx, core.Request{Action: "session.send", SessionID: "thread", Fields: map[string]any{"prompt": "blocked"}}); err == nil || len(frames) != 0 {
		t.Fatalf("unconfirmed send bypassed admission: %v", err)
	}
	rt.handleNotification("turn/started", map[string]any{"params": map[string]any{"threadId": "thread", "turn": map[string]any{"id": "late-turn"}}})
	rt.handleNotification("turn/completed", map[string]any{"params": map[string]any{"threadId": "thread", "turn": map[string]any{"id": "late-turn", "status": "completed"}}})
	go func() {
		select {
		case frame := <-frames:
			if frame["method"] != "turn/start" {
				t.Errorf("new idle input did not start: %v", frame)
			}
			id := int(frame["id"].(float64))
			rt.mu.Lock()
			waiter := rt.pending[id]
			delete(rt.pending, id)
			rt.mu.Unlock()
			waiter.response <- map[string]any{"turn": map[string]any{"id": "new-turn"}}
		case <-ctx.Done():
		}
	}()
	if _, err := a.Command(ctx, core.Request{Action: "session.send", SessionID: "thread", Fields: map[string]any{"prompt": "new intentional input"}}); err != nil {
		t.Fatalf("late authoritative completion left input permanently locked: %v", err)
	}
}

func TestConfirmedRPCRejectionDoesNotLockOutSubsequentCodexSends(t *testing.T) {
	rt := New(Config{})
	defer rt.Close()
	rt.setSession("thread-rpc", "idle")
	frames := make(chan map[string]any, 4)
	rt.stdin = captureWriter{frames}
	a := NewAdapter(Config{}, nil)
	a.sessions["thread-rpc"] = &adapterSession{runtime: rt}
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// 1. First turn/start receives a confirmed JSON-RPC error response from Codex.
	go func() {
		select {
		case frame := <-frames:
			id := int(frame["id"].(float64))
			rt.mu.Lock()
			waiter := rt.pending[id]
			delete(rt.pending, id)
			rt.mu.Unlock()
			waiter.err <- &nativeRPCError{code: "-32602", message: "invalid input payload", raw: map[string]any{"code": -32602, "message": "invalid input payload"}}
		case <-ctx.Done():
		}
	}()
	if _, err := a.Command(ctx, core.Request{Action: "session.send", SessionID: "thread-rpc", Fields: map[string]any{"prompt": "first attempt"}}); err == nil {
		t.Fatal("expected first send to return confirmed RPC error")
	}

	// 2. Subsequent send must NOT be permanently blocked by inputUnconfirmed.
	go func() {
		select {
		case frame := <-frames:
			if frame["method"] != "turn/start" {
				t.Errorf("expected second turn/start, got %v", frame)
			}
			id := int(frame["id"].(float64))
			rt.mu.Lock()
			waiter := rt.pending[id]
			delete(rt.pending, id)
			rt.mu.Unlock()
			waiter.response <- map[string]any{"turn": map[string]any{"id": "turn-ok"}}
		case <-ctx.Done():
		}
	}()
	if _, err := a.Command(ctx, core.Request{Action: "session.send", SessionID: "thread-rpc", Fields: map[string]any{"prompt": "retry attempt"}}); err != nil {
		t.Fatalf("confirmed RPC rejection permanently locked Codex session: %v", err)
	}
}
