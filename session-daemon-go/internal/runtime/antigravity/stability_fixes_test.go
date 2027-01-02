package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func TestStreamingUsesLinearMessageDeltasAndBoundaryUpsert(t *testing.T) {
	var mu sync.Mutex
	var deltas []map[string]any
	var upserts []map[string]any
	var totalBytes int

	a := New(Config{
		AgentID: "local-antigravity",
		Emit: func(_, kind string, payload map[string]any, _ string) error {
			if kind != "connector.event" {
				return nil
			}
			raw, _ := json.Marshal(payload)
			mu.Lock()
			defer mu.Unlock()
			totalBytes += len(raw)
			evType := str(payload, "type")
			data, _ := payload["data"].(map[string]any)
			switch evType {
			case "message.delta":
				deltas = append(deltas, data)
			case "message.upsert":
				if str(data, "role") == "assistant" {
					upserts = append(upserts, data)
				}
			}
			return nil
		},
	})

	s := newSession("11111111-1111-4111-8111-111111111111", "", nil)
	defer s.stopWorker()

	const (
		thoughtChunks = 100
		textChunks    = 400
	)
	chunk := strings.Repeat("x", 100) // 100B per chunk -> 50KB total raw content
	for i := 0; i < thoughtChunks; i++ {
		a.handleSessionUpdate(s, map[string]any{
			"sessionUpdate": "agent_thought_chunk",
			"content":       map[string]any{"type": "text", "text": chunk},
		})
	}
	for i := 0; i < textChunks; i++ {
		a.handleSessionUpdate(s, map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": chunk},
		})
	}
	// Phase boundary 1: tool_call flushes accumulated assistant message once.
	a.handleSessionUpdate(s, map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "tc-1",
		"kind":          "execute",
		"title":         "run",
		"status":        "completed",
	})
	// Second assistant segment after tool call.
	for i := 0; i < 10; i++ {
		a.handleSessionUpdate(s, map[string]any{
			"sessionUpdate": "agent_message_chunk",
			"content":       map[string]any{"type": "text", "text": "tail-"},
		})
	}
	// Phase boundary 2: turn end flush.
	a.flushActiveMessage(s)

	mu.Lock()
	defer mu.Unlock()
	if len(deltas) != thoughtChunks+textChunks+10 {
		t.Fatalf("expected %d message.delta events, got %d", thoughtChunks+textChunks+10, len(deltas))
	}
	if len(upserts) != 2 {
		t.Fatalf("expected 2 boundary assistant message.upsert events, got %d", len(upserts))
	}
	if got := len(str(upserts[0], "thinking")); got != thoughtChunks*len(chunk) {
		t.Fatalf("first boundary upsert thinking len=%d, want %d", got, thoughtChunks*len(chunk))
	}
	if got := len(str(upserts[0], "text")); got != textChunks*len(chunk) {
		t.Fatalf("first boundary upsert text len=%d, want %d", got, textChunks*len(chunk))
	}
	if got := str(upserts[1], "text"); got != strings.Repeat("tail-", 10) {
		t.Fatalf("second boundary upsert text=%q", got)
	}
	// With O(N^2) cumulative upserts, 500 chunks of 100B would emit ~12.5MB+.
	// With O(N) deltas + single boundary upsert, total bytes must stay well below 512KB.
	if totalBytes > 512*1024 {
		t.Fatalf("O(N^2) write amplification detected: totalBytes=%d (>512KB)", totalBytes)
	}
}

func TestClientExitClosesDoneBeforeHandleClientExit(t *testing.T) {
	sid := "22222222-2222-4222-8222-222222222222"
	var sawTransportExited atomic.Bool
	var emitCalled atomic.Bool

	var a *Adapter
	var sess *session
	a = New(Config{
		AgentID: "local-antigravity",
		Emit: func(_, kind string, payload map[string]any, status string) error {
			if status == "error" || (kind == "connector.event" && str(payload, "type") == "session.upsert") {
				emitCalled.Store(true)
				if sess != nil && sess.transportExited() {
					sawTransportExited.Store(true)
				}
			}
			return nil
		},
	})

	pr, pw := io.Pipe()
	c := &acpClient{
		adapter: a,
		done:    make(chan struct{}),
		pending: make(map[string]chan acpCallResult),
	}
	sess = newSession(sid, "", c)
	defer sess.stopWorker()
	a.sessions[sid] = sess

	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		c.readLoop(pr)
	}()

	// Trigger unexpected EOF on ACP stdout pipe.
	_ = pw.Close()

	select {
	case <-loopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("readLoop did not exit after stdout EOF")
	}
	if !emitCalled.Load() {
		t.Fatal("expected handleClientExit to emit failure event")
	}
	if !sawTransportExited.Load() {
		t.Fatal("c.done was NOT closed before handleClientExit emitted error event (reconnect race)")
	}
}

type failWriteCloser struct {
	err error
}

func (f *failWriteCloser) Write([]byte) (int, error) { return 0, f.err }
func (f *failWriteCloser) Close() error              { return nil }

func TestRespondApprovalWriteFailurePreservesPendingApproval(t *testing.T) {
	sid := "33333333-3333-4333-8333-333333333333"
	a := New(Config{AgentID: "local-antigravity"})
	c := &acpClient{
		adapter: a,
		stdin:   &failWriteCloser{err: errors.New("broken pipe")},
		done:    make(chan struct{}),
		pending: make(map[string]chan acpCallResult),
	}
	s := newSession(sid, "", c)
	defer s.stopWorker()

	appID := "antigravity:" + sid + ":42"
	s.status = "waiting_approval"
	s.approvals[appID] = &pendingApproval{
		id:      appID,
		rawID:   42,
		options: []acpPermissionOption{{OptionID: "allow_once", Kind: "allow_once"}},
		title:   "Run command",
	}

	_, err := a.respondApproval(s, map[string]any{
		"approval_id": appID,
		"decision":    "accept",
	})
	if err == nil {
		t.Fatal("expected error when ACP stdin write fails")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	appr := s.approvals[appID]
	if appr == nil {
		t.Fatal("approval was deleted despite failed RPC write")
	}
	if appr.responding {
		t.Fatal("approval remained stuck in responding=true after failed write")
	}
	if s.status != "waiting_approval" {
		t.Fatalf("session status mutated to %q despite failed approval RPC", s.status)
	}
}

func TestSessionCloseRPCFailureRollsBackWithoutZombie(t *testing.T) {
	sid := "44444444-4444-4444-8444-444444444444"
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()

	a := New(Config{AgentID: "local-antigravity"})
	c := &acpClient{
		adapter:  a,
		stdin:    inW,
		done:     make(chan struct{}),
		pending:  make(map[string]chan acpCallResult),
		hasClose: true,
	}
	s := newSession(sid, "", c)
	a.sessions[sid] = s

	go c.readLoop(outR)

	// Fake ACP peer: fail first session/close, succeed on second.
	var closeCalls atomic.Int32
	peerDone := make(chan struct{})
	go func() {
		defer close(peerDone)
		dec := json.NewDecoder(inR)
		for {
			var req map[string]any
			if err := dec.Decode(&req); err != nil {
				return
			}
			if str(req, "method") == "session/close" {
				n := closeCalls.Add(1)
				if n == 1 {
					_ = json.NewEncoder(outW).Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req["id"],
						"error":   map[string]any{"code": -32000, "message": "temporary close failure"},
					})
				} else {
					_ = json.NewEncoder(outW).Encode(map[string]any{
						"jsonrpc": "2.0",
						"id":      req["id"],
						"result":  map[string]any{},
					})
				}
			}
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. First close fails at RPC level -> must NOT zombie the session or kill its worker.
	if _, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.close"}); err == nil {
		t.Fatal("expected first session.close to fail")
	}
	s.mu.Lock()
	closedAfterFail := s.closed
	closingAfterFail := s.closing
	s.mu.Unlock()
	if closedAfterFail || closingAfterFail {
		t.Fatalf("failed session.close left zombie state: closed=%v closing=%v", closedAfterFail, closingAfterFail)
	}
	workerAlive := make(chan struct{})
	s.enqueue(func() { close(workerAlive) })
	select {
	case <-workerAlive:
	case <-time.After(time.Second):
		t.Fatal("event worker was stopped on failed session.close")
	}

	// 2. Second close succeeds cleanly and removes the session.
	res, err := a.Command(ctx, core.Request{SessionID: sid, Action: "session.close"})
	if err != nil || res.Payload["closed"] != true {
		t.Fatalf("second session.close failed: res=%+v err=%v", res, err)
	}
	a.mu.Lock()
	_, stillRegistered := a.sessions[sid]
	a.mu.Unlock()
	if stillRegistered {
		t.Fatal("session remained registered after successful close")
	}

	_ = inW.Close()
	_ = outW.Close()
	<-c.done
	<-peerDone
}

func TestEarlyUpdatesEvictsByLRUAndTTL(t *testing.T) {
	a := New(Config{AgentID: "local-antigravity"})
	c := &acpClient{done: make(chan struct{})}

	// Flood 40 orphan session IDs (> earlyUpdatesMaxKeys = 32).
	for i := 0; i < 40; i++ {
		sid := "orphan-" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		a.routeNotification(c, "session/update", map[string]any{
			"sessionId": sid,
			"update":    map[string]any{"sessionUpdate": "usage_update", "used": i},
		})
	}

	a.mu.Lock()
	if len(a.earlyUpdates) > earlyUpdatesMaxKeys {
		a.mu.Unlock()
		t.Fatalf("earlyUpdates exceeded max keys: %d", len(a.earlyUpdates))
	}
	// Latest key must be retained (not permanently dropped after 32 orphans).
	lastKey := "orphan-" + string(rune('A'+39/26)) + string(rune('a'+39%26))
	if a.earlyUpdates[lastKey] == nil {
		a.mu.Unlock()
		t.Fatalf("expected newest early update key %q to be retained via LRU eviction", lastKey)
	}
	// Age out all entries beyond TTL and verify next notification prunes them.
	expiredAt := time.Now().Add(-(earlyUpdatesTTL + time.Minute))
	for _, b := range a.earlyUpdates {
		b.updatedAt = expiredAt
	}
	a.mu.Unlock()

	a.routeNotification(c, "session/update", map[string]any{
		"sessionId": "fresh-sid",
		"update":    map[string]any{"sessionUpdate": "usage_update", "used": 99},
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.earlyUpdates) != 1 || a.earlyUpdates["fresh-sid"] == nil {
		t.Fatalf("expected expired earlyUpdates to be pruned, got %d keys", len(a.earlyUpdates))
	}
}

func TestStopActiveWriteMuPreventsStdinRace(t *testing.T) {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.Copy(io.Discard, pr)
	}()

	c := &acpClient{
		stdin:         pw,
		done:          make(chan struct{}),
		exitConfirmed: true,
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = c.writeFrame(map[string]any{"jsonrpc": "2.0", "method": "ping"})
		}
	}()
	go func() {
		defer wg.Done()
		time.Sleep(time.Millisecond)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		go func() {
			time.Sleep(5 * time.Millisecond)
			c.closeDone()
		}()
		_ = c.stopActive(ctx)
	}()
	wg.Wait()
	_ = pr.Close()
}

func TestMonitorReactiveCompletionExitsPromptlyOnStopAndHardTimeout(t *testing.T) {
	t.Run("exits immediately when session stops without sleeping full backoff", func(t *testing.T) {
		a := New(Config{AgentID: "local-antigravity"})
		c := &acpClient{done: make(chan struct{})}
		s := newSession("55555555-5555-4555-8555-555555555555", "", c)
		s.status = "running"
		s.reactiveWaiting = true
		s.reactiveMonitorGen = 1
		s.lastUpdateAt = time.Now()

		done := make(chan struct{})
		go func() {
			defer close(done)
			a.monitorReactiveCompletion(s, c, 1)
		}()

		time.Sleep(10 * time.Millisecond)
		start := time.Now()
		s.stopWorker()
		select {
		case <-done:
			if elapsed := time.Since(start); elapsed > 120*time.Millisecond {
				t.Fatalf("monitorReactiveCompletion did not exit promptly on stop: %v", elapsed)
			}
		case <-time.After(time.Second):
			t.Fatal("monitorReactiveCompletion hung after session stop")
		}
	})

	t.Run("hard timeout settles stuck reactive session to idle", func(t *testing.T) {
		origTotal := reactiveMonitorMaxTotal
		origSilence := reactiveMonitorMaxSilence
		reactiveMonitorMaxTotal = 120 * time.Millisecond
		reactiveMonitorMaxSilence = 120 * time.Millisecond
		defer func() {
			reactiveMonitorMaxTotal = origTotal
			reactiveMonitorMaxSilence = origSilence
		}()

		a := New(Config{AgentID: "local-antigravity"})
		c := &acpClient{done: make(chan struct{})}
		s := newSession("66666666-6666-4666-8666-666666666666", "", c)
		defer s.stopWorker()
		s.status = "running"
		s.reactiveWaiting = true
		s.reactiveMonitorGen = 1
		s.lastUpdateAt = time.Now()

		done := make(chan struct{})
		go func() {
			defer close(done)
			a.monitorReactiveCompletion(s, c, 1)
		}()

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("monitorReactiveCompletion did not settle on hard timeout")
		}
		s.mu.Lock()
		st := s.status
		waiting := s.reactiveWaiting
		s.mu.Unlock()
		if st != "idle" || waiting {
			t.Fatalf("expected settled idle status after hard timeout, got status=%q reactiveWaiting=%v", st, waiting)
		}
	})
}

func TestAnnounceFailureCleansUpRegisteredSession(t *testing.T) {
	exe, _ := os.Executable()
	ws := t.TempDir()
	a := New(Config{
		Executable:  exe,
		Arguments:   []string{"-test.run=TestStreamHelper", "--"},
		Environment: []string{"ASTRORDER_AGY_HELPER=1"},
		Workspace:   ws,
		Allowed:     []string{ws},
		Emit: func(_, kind string, payload map[string]any, _ string) error {
			if kind == "connector.event" && str(payload, "type") == "session.upsert" {
				return errors.New("simulated journal announce failure")
			}
			return nil
		},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := a.Create(ctx, core.Request{}); err == nil {
		t.Fatal("expected Create to fail when announce returns an error")
	}
	a.mu.Lock()
	remaining := len(a.sessions)
	a.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected failed announce to clean up a.sessions, still have %d session(s)", remaining)
	}
}
