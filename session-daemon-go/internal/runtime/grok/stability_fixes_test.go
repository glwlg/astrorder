package grok

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
	"astrorder.dev/session-daemon/internal/transport/ssh"
)

func TestGrokCrashFixtureHelper(t *testing.T) {
	if os.Getenv("ASTRORDER_GROK_CRASH_HELPER") != "1" {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for {
		var req map[string]any
		if err := dec.Decode(&req); err != nil {
			os.Exit(0)
		}
		id := req["id"]
		method, _ := req["method"].(string)
		params, _ := req["params"].(map[string]any)
		switch method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"protocolVersion": 1},
			})
		case "session/load":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"sessionId": params["sessionId"]},
			})
		case "session/prompt":
			promptBlocks, _ := params["prompt"].([]any)
			text := ""
			if len(promptBlocks) > 0 {
				if m, ok := promptBlocks[0].(map[string]any); ok {
					text, _ = m["text"].(string)
				}
			}
			if text == "crash-now" {
				_, _ = fmt.Fprintln(os.Stderr, "grok fatal: simulated process crash")
				time.Sleep(20 * time.Millisecond)
				os.Exit(2)
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      id,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		default:
			if id != nil {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			}
		}
	}
}

func TestGrokCrashEmitsSessionErrorAndSpawnRecovers(t *testing.T) {
	t.Setenv("ASTRORDER_GROK_CRASH_HELPER", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	root := t.TempDir()

	type evRec struct {
		event   string
		payload map[string]any
		status  string
	}
	var (
		mu       sync.Mutex
		events   []evRec
		errEvent = make(chan evRec, 4)
		doneTurn = make(chan evRec, 4)
	)
	a := New(Config{
		Executable: os.Args[0],
		Arguments:  []string{"-test.run=^TestGrokCrashFixtureHelper$"},
		Workspace:  root,
		Allowed:    []string{root},
		AgentID:    "local-grok",
		Emit: func(sessionID, event string, payload map[string]any, status string) error {
			rec := evRec{event: event, payload: payload, status: status}
			mu.Lock()
			events = append(events, rec)
			mu.Unlock()
			if event == "session.error" {
				select {
				case errEvent <- rec:
				default:
				}
			}
			if event == "grok.completed" {
				select {
				case doneTurn <- rec:
				default:
				}
			}
			return nil
		},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := a.Spawn(ctx, core.Request{SessionID: "s-crash", Fields: map[string]any{"cwd": root}}); err != nil {
		t.Fatalf("initial Spawn failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: "s-crash",
		Action:    "session.send",
		Fields:    map[string]any{"command_id": "cmd-crash-1", "prompt": "crash-now"},
	}); err != nil {
		t.Fatalf("send failed: %v", err)
	}

	var gotErr evRec
	select {
	case gotErr = <-errEvent:
	case <-ctx.Done():
		t.Fatal("timed out waiting for session.error on Grok crash")
	}
	if gotErr.status != "error" || gotErr.payload["command_id"] != "cmd-crash-1" || gotErr.payload["agent_id"] != "local-grok" {
		t.Fatalf("unexpected session.error event: %+v", gotErr)
	}
	if !strings.Contains(fmt.Sprint(gotErr.payload["error"]), "simulated process crash") {
		t.Fatalf("session.error missing stderr diagnostics: %+v", gotErr.payload)
	}

	// Verify active command also received terminal grok.completed failure.
	select {
	case comp := <-doneTurn:
		if comp.status != "error" || comp.payload["command_id"] != "cmd-crash-1" || comp.payload["error"] == nil {
			t.Fatalf("unexpected terminal grok.completed on crash: %+v", comp)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for terminal grok.completed on crash")
	}

	// Subsequent Spawn must replace the dead session and recover to idle.
	recovered, err := a.Spawn(ctx, core.Request{SessionID: "s-crash", Fields: map[string]any{"cwd": root}})
	if err != nil {
		t.Fatalf("Spawn after crash failed: %v", err)
	}
	if recovered.Status != "idle" {
		t.Fatalf("expected idle status after recovery Spawn, got %+v", recovered)
	}
	if snap := a.Snapshot()["s-crash"]; snap.Status != "idle" {
		t.Fatalf("snapshot not idle after recovery: %+v", snap)
	}

	// A follow-up prompt must execute cleanly on the recovered process.
	if _, err := a.Command(ctx, core.Request{
		SessionID: "s-crash",
		Action:    "session.send",
		Fields:    map[string]any{"command_id": "cmd-after-recover", "prompt": "hello again"},
	}); err != nil {
		t.Fatalf("send after recovery failed: %v", err)
	}
	select {
	case comp := <-doneTurn:
		if comp.status != "idle" || comp.payload["command_id"] != "cmd-after-recover" {
			t.Fatalf("unexpected completion after recovery: %+v", comp)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for completion after recovery")
	}
}

type unconfirmedGrokSSHSession struct {
	*fakeGrokSSHSession
	stderr      string
	unconfirmed bool
}

func (u *unconfirmedGrokSSHSession) Stderr() []byte { return []byte(u.stderr) }
func (u *unconfirmedGrokSSHSession) Wait() (ssh.ExitStatus, error) {
	<-u.done
	if u.unconfirmed {
		return ssh.ExitStatus{ConfirmedRemoteExit: false, ExitCode: 255}, fmt.Errorf("ssh connection dropped")
	}
	return ssh.ExitStatus{ConfirmedRemoteExit: true, ExitCode: 0}, nil
}

func TestGrokSSHDisconnectEmitsSessionErrorAndSpawnRecovers(t *testing.T) {
	var (
		mu       sync.Mutex
		sessions []*unconfirmedGrokSSHSession
		errCh    = make(chan map[string]any, 4)
	)
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		base := newFakeGrokSSHSession()
		u := &unconfirmedGrokSSHSession{
			fakeGrokSSHSession: base,
			stderr:             "ssh: broken pipe",
			unconfirmed:        len(sessions) == 0,
		}
		mu.Lock()
		sessions = append(sessions, u)
		mu.Unlock()
		return u, nil
	}

	a := NewWithSSHStarter(Config{
		Executable: "grok",
		Workspace:  "/remote/ws",
		Allowed:    []string{"/remote/ws"},
		AgentID:    "ssh-grok-1",
		Emit: func(sessionID, event string, payload map[string]any, status string) error {
			if event == "session.error" {
				errCh <- payload
			}
			return nil
		},
	}, starter)
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := a.Spawn(ctx, core.Request{SessionID: "s-ssh-1", Fields: map[string]any{"cwd": "/remote/ws"}}); err != nil {
		t.Fatalf("initial SSH Spawn failed: %v", err)
	}

	// Simulate unconfirmed SSH drop.
	mu.Lock()
	_ = sessions[0].Close()
	mu.Unlock()

	select {
	case payload := <-errCh:
		if payload["agent_id"] != "ssh-grok-1" || !strings.Contains(fmt.Sprint(payload["error"]), "broken pipe") {
			t.Fatalf("unexpected SSH disconnect session.error payload: %+v", payload)
		}
	case <-ctx.Done():
		t.Fatal("SSH disconnect did not emit session.error")
	}

	// Spawn must recover from the dead unconfirmed SSH session.
	res, err := a.Spawn(ctx, core.Request{SessionID: "s-ssh-1", Fields: map[string]any{"cwd": "/remote/ws"}})
	if err != nil || res.Status != "idle" {
		t.Fatalf("Spawn after SSH disconnect failed: res=%+v err=%v", res, err)
	}
	mu.Lock()
	startedCount := len(sessions)
	mu.Unlock()
	if startedCount != 2 {
		t.Fatalf("expected 2 SSH sessions started, got %d", startedCount)
	}
}

func TestGrokHistoryTimestampsPreserveMillisecondsNot1970(t *testing.T) {
	// Test parseGrokTimestampMs directly across all numeric representations.
	const wantMs int64 = 1735780000123
	wantTime := time.UnixMilli(wantMs).UTC().Format(time.RFC3339Nano)
	for _, input := range []any{
		json.Number("1735780000123"),
		float64(1735780000123),
		"1735780000123",
		"1.735780000123e+12",
		int64(1735780000123),
	} {
		got, ok := parseGrokTimestampMs(input)
		if !ok || got != wantMs {
			t.Fatalf("parseGrokTimestampMs(%T %v) = (%d, %v), want (%d, true)", input, input, got, ok, wantMs)
		}
	}

	// End-to-end replay through client.readLoop (UseNumber) -> handleHistoryPage.
	root := "/grok-ts"
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		sinR, sinW := io.Pipe()
		soutR, soutW := io.Pipe()
		sess := &fakeGrokSSHSession{stdinR: sinR, stdinW: sinW, stdoutR: soutR, stdoutW: soutW, done: make(chan struct{})}
		go func() {
			defer close(sess.done)
			dec := json.NewDecoder(sinR)
			enc := json.NewEncoder(soutW)
			for {
				var req map[string]any
				if dec.Decode(&req) != nil {
					return
				}
				id := req["id"]
				switch req["method"] {
				case "initialize":
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/load":
					_ = enc.Encode(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "s-ts",
							"_meta": map[string]any{
								"promptId":         "p1",
								"streamStartMs":    1735780000000,
								"agentTimestampMs": wantMs,
							},
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"content":       map[string]any{"text": "timestamped reply"},
							},
						},
					})
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "s-ts"}})
				}
			}
		}()
		return sess, nil
	}

	a := NewWithSSHStarter(Config{Workspace: root, Allowed: []string{root}}, starter)
	defer a.Close()

	res, err := a.handleHistoryPage(context.Background(), nil, "s-ts", core.Request{Fields: map[string]any{"limit": 10}})
	if err != nil {
		t.Fatalf("handleHistoryPage failed: %v", err)
	}
	items := res.Payload["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	item := items[0].(map[string]any)
	if item["created_at"] != wantTime {
		t.Fatalf("created_at=%v, want %s (must not collapse to 1970)", item["created_at"], wantTime)
	}
	if strings.Contains(fmt.Sprint(item["id"]), "e+") {
		t.Fatalf("stream item ID formatted in scientific notation: %v", item["id"])
	}
}

func TestGrokToolCallUpdatePreservesRawInputAndFields(t *testing.T) {
	var emittedFrames []map[string]any
	a := New(Config{
		AgentID: "local-grok",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "grok.notification" {
				if frame, ok := payload["frame"].(map[string]any); ok {
					emittedFrames = append(emittedFrames, frame)
				}
			}
			return nil
		},
	})
	owned := &ownedSession{
		sessionID: "s-tool",
		status:    "running",
		toolCalls: make(map[string]map[string]any),
	}

	// 1. Initial tool_call carries rawInput, title, kind, locations.
	a.handleFrameNotification(owned, "s-tool", map[string]any{
		"method": "session/update",
		"params": map[string]any{
			"sessionId": "s-tool",
			"update": map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "tc-1",
				"title":         "Run tests",
				"kind":          "execute",
				"status":        "in_progress",
				"rawInput":      map[string]any{"command": "go test ./..."},
				"locations":     []any{map[string]any{"path": "main.go"}},
			},
		},
	})

	// 2. Subsequent incremental tool_call_update omits rawInput, title, kind, locations.
	a.handleFrameNotification(owned, "s-tool", map[string]any{
		"method": "session/update",
		"params": map[string]any{
			"sessionId": "s-tool",
			"update": map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "tc-1",
				"status":        "completed",
				"rawOutput":     "PASS",
			},
		},
	})

	if len(emittedFrames) != 2 {
		t.Fatalf("expected 2 emitted frames, got %d", len(emittedFrames))
	}
	secondUpdate := emittedFrames[1]["params"].(map[string]any)["update"].(map[string]any)
	rawInput, _ := secondUpdate["rawInput"].(map[string]any)
	if rawInput == nil || rawInput["command"] != "go test ./..." {
		t.Fatalf("tool_call_update lost rawInput/command: %+v", secondUpdate)
	}
	if secondUpdate["title"] != "Run tests" || secondUpdate["kind"] != "execute" || secondUpdate["locations"] == nil {
		t.Fatalf("tool_call_update lost preserved metadata: %+v", secondUpdate)
	}

	// Verify mergeGrokReplayItem also preserves non-empty fields against empty incremental updates.
	oldItem := map[string]any{"kind": "tool", "tool": map[string]any{"id": "tc-1", "name": "Run tests", "output": "line1"}}
	mergeGrokReplayItem(oldItem, map[string]any{"kind": "tool", "tool": map[string]any{"id": "tc-1", "name": "", "output": "", "status": "completed"}})
	mergedTool := oldItem["tool"].(map[string]any)
	if mergedTool["name"] != "Run tests" || mergedTool["output"] != "line1" || mergedTool["status"] != "completed" {
		t.Fatalf("mergeGrokReplayItem overwrote non-empty fields: %+v", mergedTool)
	}
}

func TestGrokApprovalModeEnforcementFallbackAndActionOrder(t *testing.T) {
	// 1. findOptionID fallback to exact "allow" / "reject" without escalating to "allow_always".
	if id := findOptionID(map[string]any{"options": []any{map[string]any{"kind": "allow", "optionId": "opt-allow"}}}, "allow_once", "allow"); id != "opt-allow" {
		t.Fatalf("findOptionID missed fallback allow kind: got %q", id)
	}
	if id := findOptionID(map[string]any{"options": []any{map[string]any{"kind": "reject", "optionId": "opt-reject"}}}, "reject_once", "reject"); id != "opt-reject" {
		t.Fatalf("findOptionID missed fallback reject kind: got %q", id)
	}

	// 2. session.approval.set pushes session/set_mode AND enforces auto-approval in full_access & auto modes.
	sinR, sinW := io.Pipe()
	defer sinR.Close()
	defer sinW.Close()

	var (
		mu             sync.Mutex
		sentFrames     []map[string]any
		emittedNotifs  int
		emittedResolve int
		modeSetCalled  atomic.Int32
	)

	c := newClient(nil, sinW, nil)
	defer c.close()

	go func() {
		dec := json.NewDecoder(sinR)
		dec.UseNumber()
		for {
			var frame map[string]any
			if dec.Decode(&frame) != nil {
				return
			}
			mu.Lock()
			sentFrames = append(sentFrames, frame)
			mu.Unlock()
			if method, _ := frame["method"].(string); method == "session/set_mode" {
				modeSetCalled.Add(1)
				id := toInt(frame["id"])
				c.mu.Lock()
				w := c.pending[id]
				delete(c.pending, id)
				c.mu.Unlock()
				if w.response != nil {
					w.response <- map[string]any{"ok": true}
				}
			}
		}
	}()

	a := New(Config{
		AgentID: "local-grok",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			mu.Lock()
			defer mu.Unlock()
			if event == "grok.notification" {
				emittedNotifs++
			}
			if event == "grok.approval_resolved" {
				emittedResolve++
			}
			return nil
		},
	})
	owned := &ownedSession{
		sessionID:        "s-mode",
		status:           "running",
		promptRunning:    true,
		client:           c,
		pendingApprovals: make(map[string]*pendingApproval),
		approvalKinds:    make(map[string]string),
		availableModes:   []string{"default", "auto", "bypassPermissions"},
	}
	a.sessions["s-mode"] = owned

	// Queue a pending approval in manual mode, then switch to full_access -> should auto-resolve it!
	a.handleFrameNotification(owned, "s-mode", map[string]any{
		"jsonrpc": "2.0",
		"id":      json.Number("10"),
		"method":  "session/request_permission",
		"params": map[string]any{
			"sessionId": "s-mode",
			"options":   []any{map[string]any{"optionId": "opt-once", "kind": "allow_once"}},
		},
	})
	if owned.status != "waiting_approval" || len(owned.pendingApprovals) != 1 {
		t.Fatalf("expected pending approval in manual mode: status=%s pending=%d", owned.status, len(owned.pendingApprovals))
	}

	res, err := a.Command(context.Background(), core.Request{
		SessionID: "s-mode",
		Action:    "session.approval.set",
		Fields:    map[string]any{"mode": "full_access"},
	})
	if err != nil || res.Payload["mode"] != "full_access" {
		t.Fatalf("session.approval.set failed: res=%+v err=%v", res, err)
	}
	if modeSetCalled.Load() != 1 {
		t.Fatalf("expected session/set_mode to be sent once, got %d", modeSetCalled.Load())
	}
	if owned.status != "running" || len(owned.pendingApprovals) != 0 {
		t.Fatalf("switching to full_access did not auto-resolve pending approval: status=%s pending=%d", owned.status, len(owned.pendingApprovals))
	}

	// Next incoming permission request under full_access must be auto-approved without emitting waiting_approval notification.
	mu.Lock()
	notifsBefore := emittedNotifs
	mu.Unlock()
	a.handleFrameNotification(owned, "s-mode", map[string]any{
		"jsonrpc": "2.0",
		"id":      json.Number("11"),
		"method":  "session/request_permission",
		"params": map[string]any{
			"sessionId": "s-mode",
			"options":   []any{map[string]any{"optionId": "opt-always", "kind": "allow_always"}},
		},
	})
	if owned.status != "running" || len(owned.pendingApprovals) != 0 {
		t.Fatalf("full_access failed to auto-approve new request: status=%s pending=%d", owned.status, len(owned.pendingApprovals))
	}
	mu.Lock()
	notifsAfter := emittedNotifs
	mu.Unlock()
	if notifsAfter != notifsBefore {
		t.Fatalf("auto-approved permission should not emit pending grok.notification: before=%d after=%d", notifsBefore, notifsAfter)
	}

	// 3. Action fallback from Fields["action"] must work on failed sessions (e.g. session.close).
	owned.mu.Lock()
	owned.failed = true
	owned.status = "error"
	owned.mu.Unlock()
	closeRes, err := a.Command(context.Background(), core.Request{
		SessionID: "s-mode",
		Action:    "",
		Fields:    map[string]any{"action": "session.close"},
	})
	if err != nil || closeRes.Payload["closed"] != true {
		t.Fatalf("Fields[action]=session.close on failed session was wrongly rejected: res=%+v err=%v", closeRes, err)
	}
}

func TestGrokCreateClosesInitClientOnFailure(t *testing.T) {
	var closed atomic.Bool
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		sinR, sinW := io.Pipe()
		soutR, soutW := io.Pipe()
		base := &fakeGrokSSHSession{stdinR: sinR, stdinW: sinW, stdoutR: soutR, stdoutW: soutW, done: make(chan struct{})}
		wrapped := &closeTrackingSSHSession{fakeGrokSSHSession: base, closed: &closed}
		go func() {
			defer close(base.done)
			dec := json.NewDecoder(sinR)
			enc := json.NewEncoder(soutW)
			for {
				var req map[string]any
				if dec.Decode(&req) != nil {
					return
				}
				id := req["id"]
				switch req["method"] {
				case "initialize":
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": "create failed"}})
				}
			}
		}()
		return wrapped, nil
	}

	a := NewWithSSHStarter(Config{Workspace: "/ws", Allowed: []string{"/ws"}}, starter)
	defer a.Close()

	if _, err := a.Create(context.Background(), core.Request{Fields: map[string]any{"cwd": "/ws"}}); err == nil {
		t.Fatal("expected Create failure")
	}
	if !closed.Load() {
		t.Fatal("Create leaked initClient SSH session on session/new failure")
	}
	a.mu.RLock()
	remaining := len(a.clients)
	a.mu.RUnlock()
	if remaining != 0 {
		t.Fatalf("Create leaked client entry in a.clients: %d", remaining)
	}
}

type closeTrackingSSHSession struct {
	*fakeGrokSSHSession
	closed *atomic.Bool
}

func (c *closeTrackingSSHSession) Close() error {
	c.closed.Store(true)
	return c.fakeGrokSSHSession.Close()
}

func TestGrokHistoryPageCachesReplayAcrossPages(t *testing.T) {
	root := "/grok-page"
	var starts atomic.Int32
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		starts.Add(1)
		sinR, sinW := io.Pipe()
		soutR, soutW := io.Pipe()
		sess := &fakeGrokSSHSession{stdinR: sinR, stdinW: sinW, stdoutR: soutR, stdoutW: soutW, done: make(chan struct{})}
		go func() {
			defer close(sess.done)
			dec := json.NewDecoder(sinR)
			enc := json.NewEncoder(soutW)
			for {
				var req map[string]any
				if dec.Decode(&req) != nil {
					return
				}
				id := req["id"]
				switch req["method"] {
				case "initialize":
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/load":
					for i := 1; i <= 4; i++ {
						_ = enc.Encode(map[string]any{
							"jsonrpc": "2.0",
							"method":  "session/update",
							"params": map[string]any{
								"sessionId": "s-page",
								"update": map[string]any{
									"item": map[string]any{
										"role":    "user",
										"content": fmt.Sprintf("msg-%d", i),
										"_meta":   map[string]any{"astrorderItemId": fmt.Sprintf("item-%d", i)},
									},
								},
							},
						})
					}
					_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "s-page"}})
				}
			}
		}()
		return sess, nil
	}

	a := NewWithSSHStarter(Config{Workspace: root, Allowed: []string{root}}, starter)
	defer a.Close()

	// Page 1 (before == "") replays and populates the short-lived snapshot cache.
	p1, err := a.handleHistoryPage(context.Background(), nil, "s-page", core.Request{Fields: map[string]any{"limit": 2}})
	if err != nil {
		t.Fatalf("page 1 failed: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 start for page 1, got %d", starts.Load())
	}
	cursor, _ := p1.Payload["next_cursor"].(string)
	if cursor == "" {
		t.Fatalf("expected next_cursor from page 1: %+v", p1.Payload)
	}

	// Page 2 (before == cursor) must reuse cached snapshot with zero extra cold starts.
	p2, err := a.handleHistoryPage(context.Background(), nil, "s-page", core.Request{Fields: map[string]any{"limit": 2, "before": cursor}})
	if err != nil {
		t.Fatalf("page 2 failed: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("page 2 cold-started another Grok process: starts=%d", starts.Load())
	}
	items2 := p2.Payload["items"].([]any)
	if len(items2) != 2 || items2[0].(map[string]any)["id"] != "item-1" || items2[1].(map[string]any)["id"] != "item-2" {
		t.Fatalf("unexpected page 2 items: %+v", items2)
	}
	if p2.Payload["has_more"] != false {
		t.Fatalf("expected has_more=false on final page, got %+v", p2.Payload)
	}
}
