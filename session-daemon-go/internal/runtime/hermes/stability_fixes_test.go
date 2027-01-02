package hermes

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

func TestHermesCrashFixtureHelper(t *testing.T) {
	if os.Getenv("ASTRORDER_HERMES_CRASH_HELPER") != "1" {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{"type": "gateway.ready"}})
	dec := json.NewDecoder(os.Stdin)
	for {
		var req map[string]any
		if err := dec.Decode(&req); err != nil {
			os.Exit(0)
		}
		id := req["id"]
		method, _ := req["method"].(string)
		params, _ := req["params"].(map[string]any)
		switch method {
		case "session.create":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"session_id": "live-crash", "stored_session_id": "durable-crash"}})
		case "session.resume":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{
				"session_id": "live-crash",
				"info":       map[string]any{"cwd": os.Getenv("ASTRORDER_HERMES_CRASH_CWD")},
			}})
		case "prompt.submit":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"accepted": true}})
			if text, _ := params["text"].(string); text == "crash-now" {
				_, _ = fmt.Fprintln(os.Stderr, "fatal: simulated hermes segfault")
				time.Sleep(20 * time.Millisecond)
				os.Exit(2)
			}
		case "session.list":
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessions": []any{map[string]any{"pid": os.Getpid()}}}})
		default:
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"ok": true}})
		}
	}
}

func TestHermesTransportCrashEmitsSessionError(t *testing.T) {
	root := t.TempDir()
	type emittedEvent struct {
		sid     string
		event   string
		payload map[string]any
		status  string
	}
	var (
		mu      sync.Mutex
		errors  []emittedEvent
		errDone = make(chan struct{}, 4)
	)
	a := New(Config{
		Executable:  os.Args[0],
		Arguments:   []string{"-test.run=^TestHermesCrashFixtureHelper$"},
		Environment: []string{"ASTRORDER_HERMES_CRASH_HELPER=1", "ASTRORDER_HERMES_CRASH_CWD=" + root, "GORACE=atexit_sleep_ms=0"},
		Workspace:   root,
		Allowed:     []string{root},
		AgentID:     "local-hermes",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "session.error" {
				mu.Lock()
				errors = append(errors, emittedEvent{sid: sid, event: event, payload: payload, status: status})
				mu.Unlock()
				select {
				case errDone <- struct{}{}:
				default:
				}
			}
			return nil
		},
	})
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	created, err := a.Create(ctx, core.Request{Fields: map[string]any{"cwd": root}})
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := a.Command(ctx, core.Request{
		SessionID: created.SessionID,
		Action:    "session.send",
		Fields:    map[string]any{"command_id": "cmd-crash-1", "text": "crash-now"},
	}); err != nil {
		t.Fatalf("send failed: %v", err)
	}

	select {
	case <-errDone:
	case <-ctx.Done():
		t.Fatal("timed out waiting for session.error on hermes crash")
	}

	waitForHermesExited(t, a, 2*time.Second)
	// Allow any racing waitProcess / readStdout paths to settle and ensure no duplicate session.error.
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(errors) != 1 {
		t.Fatalf("expected exactly 1 session.error event, got %d: %+v", len(errors), errors)
	}
	ev := errors[0]
	if ev.sid != created.SessionID || ev.status != "error" {
		t.Fatalf("unexpected session.error envelope: %+v", ev)
	}
	if ev.payload["agent_id"] != "local-hermes" || ev.payload["session_id"] != created.SessionID || ev.payload["command_id"] != "cmd-crash-1" {
		t.Fatalf("session.error missing attribution fields: %+v", ev.payload)
	}
	errStr, _ := ev.payload["error"].(string)
	if strings.TrimSpace(errStr) == "" {
		t.Fatalf("session.error missing error detail: %+v", ev.payload)
	}
	if snap := a.Snapshot()[created.SessionID]; snap.Status != "error" {
		t.Fatalf("expected error snapshot, got %+v", snap)
	}
}

func TestHermesSSHDisconnectEmitsSessionErrorAndRecovers(t *testing.T) {
	workspace := "/home/luwei/workspace/glwlg/astrorder"
	var (
		mu          sync.Mutex
		sessions    []*mockRemoteSession
		errorEvents []map[string]any
		errCh       = make(chan struct{}, 8)
	)
	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		mu.Lock()
		defer mu.Unlock()
		ms := newMockRemoteSession()
		simulateCanonicalHermesGateway(ms, workspace, false)
		sessions = append(sessions, ms)
		return ms, nil
	}

	a := NewWithCanonicalSSHStarter(Config{
		Executable:   "hermes",
		Workspace:    workspace,
		Allowed:      []string{"/"},
		AgentID:      "ssh-hermes-test",
		ConnectionID: "ssh-test",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "session.error" && sid == "local-ssh-1" {
				mu.Lock()
				errorEvents = append(errorEvents, payload)
				mu.Unlock()
				select {
				case errCh <- struct{}{}:
				default:
				}
			}
			return nil
		},
	}, starter)
	defer a.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	chatReq := core.Request{SessionID: "local-ssh-1", Fields: map[string]any{"cwd": workspace}}
	if _, err := a.Spawn(ctx, chatReq); err != nil {
		t.Fatalf("initial spawn failed: %v", err)
	}

	a.mu.Lock()
	a.sessions["local-ssh-1"].Status = "running"
	a.sessions["local-ssh-1"].CommandID = "cmd-ssh-1"
	a.mu.Unlock()

	mu.Lock()
	_ = sessions[0].Close()
	mu.Unlock()

	select {
	case <-errCh:
	case <-ctx.Done():
		t.Fatal("SSH disconnect never emitted session.error")
	}
	waitForHermesExited(t, a, 2*time.Second)

	mu.Lock()
	firstCount := len(errorEvents)
	firstPayload := errorEvents[0]
	mu.Unlock()
	if firstCount != 1 || firstPayload["command_id"] != "cmd-ssh-1" || firstPayload["agent_id"] != "ssh-hermes-test" {
		t.Fatalf("unexpected first SSH disconnect error payload: count=%d payload=%+v", firstCount, firstPayload)
	}

	// Reconnect and verify a second disconnect also emits session.error (errorEmitted reset).
	if _, err := a.Spawn(ctx, chatReq); err != nil {
		t.Fatalf("reconnect spawn failed: %v", err)
	}
	mu.Lock()
	_ = sessions[1].Close()
	mu.Unlock()
	select {
	case <-errCh:
	case <-ctx.Done():
		t.Fatal("second SSH disconnect did not emit session.error after reconnect")
	}
}

func TestHermesQueueOverflowEmitsSessionErrorAndClearsApprovals(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	errCh := make(chan map[string]any, 2)
	var enteredOnce sync.Once

	a := New(Config{
		AgentID: "overflow-hermes",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "hermes.stream" {
				enteredOnce.Do(func() { close(entered) })
				<-release
				return nil
			}
			if event == "session.error" {
				errCh <- payload
			}
			return nil
		},
	})
	defer a.Close()

	a.sessions["sess-ovf"] = &SessionState{
		SessionID: "sess-ovf",
		Handle:    "live-ovf",
		CommandID: "cmd-ovf",
		Status:    "running",
		Metadata:  map[string]any{},
	}
	a.handleToSession["live-ovf"] = "sess-ovf"
	a.pendingApprovals["appr-1"] = &approvalRecord{NativeID: "srq-1", SessionID: "sess-ovf"}

	a.mu.Lock()
	a.eventStarted = true
	queue, stop, done := a.eventQueue, a.eventStop, a.eventDone
	a.mu.Unlock()
	go a.dispatchEvents(queue, stop, done)

	frame := &rpcMessage{Method: "event", Params: map[string]any{"type": "hermes.stream", "session_id": "live-ovf"}}
	a.queueEvent(frame)
	<-entered

	for range cap(queue) {
		if !a.queueEvent(frame) {
			t.Fatal("queue failed before reaching capacity")
		}
	}
	if a.queueEvent(frame) {
		t.Fatal("overflow was silently accepted")
	}

	a.mu.RLock()
	remainingApprovals := len(a.pendingApprovals)
	a.mu.RUnlock()
	if remainingApprovals != 0 {
		t.Fatalf("overflow did not clear pendingApprovals: %d", remainingApprovals)
	}

	close(release)
	select {
	case payload := <-errCh:
		if payload["command_id"] != "cmd-ovf" || payload["reason"] != "queue_overflow" || payload["agent_id"] != "overflow-hermes" {
			t.Fatalf("unexpected overflow session.error payload: %+v", payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for overflow session.error")
	}
}

func TestHermesApprovalSettledResolvesHandleAndIncludesIdentity(t *testing.T) {
	var (
		mu       sync.Mutex
		reqEv    map[string]any
		resEv    map[string]any
		resStat  string
		resSID   string
	)
	a := New(Config{
		AgentID: "hermes-ident",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			mu.Lock()
			defer mu.Unlock()
			switch event {
			case "hermes.approval_request":
				reqEv = payload
			case "hermes.approval_resolved":
				resEv = payload
				resStat = status
				resSID = sid
			}
			return nil
		},
	})
	a.canonical = true
	a.sessions["durable-1"] = &SessionState{SessionID: "durable-1", Handle: "live-handle-1", Status: "running", Metadata: map[string]any{}}
	a.handleToSession["live-handle-1"] = "durable-1"

	a.handleGatewayEvent(map[string]any{
		"type":       "approval.request",
		"session_id": "live-handle-1",
		"payload":    map[string]any{"prompt_id": "prompt-handle-1", "command": "rm -rf /tmp/x"},
	})

	mu.Lock()
	gotReq := reqEv
	mu.Unlock()
	if gotReq == nil || gotReq["agent_id"] != "hermes-ident" || gotReq["session_id"] != "durable-1" {
		t.Fatalf("hermes.approval_request missing agent_id/session_id: %+v", gotReq)
	}
	if a.sessions["durable-1"].Status != "waiting_approval" {
		t.Fatalf("expected waiting_approval, got %s", a.sessions["durable-1"].Status)
	}

	// approval.settled arrives with runtime handle "live-handle-1" instead of durableID "durable-1".
	a.handleGatewayEvent(map[string]any{
		"type":       "approval.settled",
		"session_id": "live-handle-1",
		"payload":    map[string]any{"prompt_id": "prompt-handle-1"},
	})

	mu.Lock()
	gotRes, gotStat, gotSID := resEv, resStat, resSID
	mu.Unlock()
	if gotRes == nil || gotSID != "durable-1" || gotStat != "running" || gotRes["approval_id"] != "prompt-handle-1" {
		t.Fatalf("approval.settled failed handle->durableID resolution: sid=%q status=%q payload=%+v", gotSID, gotStat, gotRes)
	}
	if len(a.pendingApprovals) != 0 || a.sessions["durable-1"].Status != "running" {
		t.Fatalf("pendingApprovals or status not cleared after settled: approvals=%d status=%s", len(a.pendingApprovals), a.sessions["durable-1"].Status)
	}
}

func TestHermesMessageCompleteAndInterruptClearPendingApprovals(t *testing.T) {
	var resolvedIDs []string
	a := New(Config{
		AgentID: "hermes-clean",
		Emit: func(sid, event string, payload map[string]any, status string) error {
			if event == "hermes.approval_resolved" {
				resolvedIDs = append(resolvedIDs, fmt.Sprint(payload["approval_id"]))
			}
			return nil
		},
	})
	a.canonical = true
	a.sessions["s1"] = &SessionState{SessionID: "s1", Handle: "h1", CommandID: "cmd-1", SubmissionID: "cmd-1", Status: "waiting_approval", Metadata: map[string]any{}}
	a.sessions["s2"] = &SessionState{SessionID: "s2", Handle: "h2", Status: "waiting_approval", Metadata: map[string]any{}}
	a.handleToSession["h1"] = "s1"
	a.handleToSession["h2"] = "s2"
	a.pendingApprovals["p1"] = &approvalRecord{NativeID: "p1", SessionID: "s1"}
	a.pendingApprovals["p2"] = &approvalRecord{NativeID: "p2", SessionID: "s2"}

	// message.complete for s1 clears p1 while leaving s2's p2 untouched.
	a.handleGatewayEvent(map[string]any{
		"type":       "message.complete",
		"session_id": "h1",
		"payload":    map[string]any{"persisted_turn": map[string]any{"submission_id": "cmd-1"}},
	})
	if _, exists := a.pendingApprovals["p1"]; exists {
		t.Fatal("message.complete leaked pending approval p1")
	}
	if _, exists := a.pendingApprovals["p2"]; !exists {
		t.Fatal("message.complete wrongly deleted sibling session approval p2")
	}
	// Closing idle s1 must succeed even though sibling s2 still has pending approval p2.
	if res, err := a.Command(context.Background(), core.Request{SessionID: "s1", Action: "session.close"}); err != nil || res.Payload["closed"] != true {
		t.Fatalf("session.close for idle s1 was blocked by sibling pending approval: res=%+v err=%v", res, err)
	}

	// Interrupting s2 must clear p2 and allow subsequent session.close.
	cleanup := startInlineRPC(a, func(method string, params map[string]any) (map[string]any, *rpcErrorObject) {
		switch method {
		case "session.resume":
			return map[string]any{"session_id": "h2", "execution_generation": json.Number("1")}, nil
		case "session.active_list":
			return map[string]any{"sessions": []any{map[string]any{"id": "h2", "session_key": "s2"}}}, nil
		case "session.interrupt":
			return map[string]any{"status": "interrupted"}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	})
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := a.Command(ctx, core.Request{SessionID: "s2", Action: "session.interrupt"}); err != nil {
		t.Fatalf("interrupt s2 failed: %v", err)
	}
	if len(a.pendingApprovals) != 0 {
		t.Fatalf("handleInterrupt leaked pendingApprovals: %+v", a.pendingApprovals)
	}
	if len(resolvedIDs) != 2 {
		t.Fatalf("expected 2 approval_resolved cleanup events, got %v", resolvedIDs)
	}
	if res, err := a.Command(ctx, core.Request{SessionID: "s2", Action: "session.close"}); err != nil || res.Payload["closed"] != true {
		t.Fatalf("session.close after interrupt failed: res=%+v err=%v", res, err)
	}
}

func TestHermesCanonicalCompletionAttributionNoDuplicateAndStructuredError(t *testing.T) {
	t.Run("fallback_attribution_and_structured_error", func(t *testing.T) {
		var completes []map[string]any
		var statuses []string
		a := New(Config{
			AgentID: "hermes-can",
			Emit: func(sid, event string, payload map[string]any, status string) error {
				if event == "hermes.command_complete" {
					completes = append(completes, payload)
					statuses = append(statuses, status)
				}
				return nil
			},
		})
		a.canonical = true
		s := &SessionState{
			SessionID:    "s-fail",
			Handle:       "s-fail",
			CommandID:    "cmd-fail-1",
			SubmissionID: "cmd-fail-1",
			AdmissionID:  "adm-1",
			Status:       "running",
			Metadata:     map[string]any{},
		}
		a.sessions["s-fail"] = s

		// Failed message.complete without submission_id or admission_id, carrying a structured error object.
		a.handleGatewayEvent(map[string]any{
			"type":       "message.complete",
			"session_id": "s-fail",
			"payload": map[string]any{
				"error": map[string]any{
					"code":    "rate_limit",
					"message": "upstream quota exceeded",
				},
			},
		})

		if len(completes) != 1 {
			t.Fatalf("expected 1 completion, got %d: %+v", len(completes), completes)
		}
		if statuses[0] != "idle" || s.Status != "idle" || s.CommandID != "" {
			t.Fatalf("session remained stuck after failed completion: status=%s cmd=%s emittedStatus=%s", s.Status, s.CommandID, statuses[0])
		}
		if completes[0]["command_id"] != "cmd-fail-1" {
			t.Fatalf("lost command_id attribution: %+v", completes[0])
		}
		if completes[0]["error"] != "upstream quota exceeded" || completes[0]["failure_reason"] != "rate_limit" || completes[0]["outcome"] != "failed" {
			t.Fatalf("structured error was not normalized: %+v", completes[0])
		}
		if completes[0]["error_detail"] == nil {
			t.Fatalf("structured error_detail not preserved: %+v", completes[0])
		}
	})

	t.Run("early_admission_emits_only_once", func(t *testing.T) {
		var completeCount int
		var lastStatus string
		var lastCommandID any
		a := New(Config{
			AgentID: "hermes-can",
			Emit: func(_, event string, payload map[string]any, status string) error {
				if event == "hermes.command_complete" {
					completeCount++
					lastStatus = status
					lastCommandID = payload["command_id"]
				}
				return nil
			},
		})
		a.canonical = true
		s := &SessionState{SessionID: "s-early", Handle: "s-early", Status: "idle", Metadata: map[string]any{}}
		a.sessions["s-early"] = s
		r, w := io.Pipe()
		a.stdin = w
		a.processDone = make(chan struct{})
		defer r.Close()
		defer w.Close()

		complete := map[string]any{
			"type":       "message.complete",
			"session_id": "s-early",
			"payload":    map[string]any{"admission_id": "adm-early", "outcome": "failed"},
		}
		go func() {
			var req map[string]any
			if json.NewDecoder(r).Decode(&req) != nil {
				return
			}
			a.handleGatewayEvent(complete)
			a.mu.RLock()
			pending := a.pending[req["id"].(string)]
			a.mu.RUnlock()
			pending.ch <- &rpcMessage{Result: map[string]any{"accepted": true, "admission_id": "adm-early"}}
		}()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := a.handleSend(ctx, s, core.Request{Fields: map[string]any{"command_id": "cmd-early", "text": "hello"}}); err != nil {
			t.Fatal(err)
		}
		if completeCount != 1 {
			t.Fatalf("expected exactly 1 hermes.command_complete (no duplicate), got %d", completeCount)
		}
		if lastCommandID != "cmd-early" || lastStatus != "idle" || s.Status != "idle" || s.CommandID != "" {
			t.Fatalf("unexpected completion state: cmd=%v status=%s state=%+v", lastCommandID, lastStatus, s)
		}
	})

	t.Run("prompt_submit_failure_resets_submission_state", func(t *testing.T) {
		var errPayload map[string]any
		a := New(Config{
			AgentID: "hermes-can",
			Emit: func(_, event string, payload map[string]any, _ string) error {
				if event == "session.error" {
					errPayload = payload
				}
				return nil
			},
		})
		a.canonical = true
		s := &SessionState{SessionID: "s-subfail", Handle: "s-subfail", Status: "idle", Metadata: map[string]any{}}
		a.sessions["s-subfail"] = s
		cleanup := startInlineRPC(a, func(method string, params map[string]any) (map[string]any, *rpcErrorObject) {
			return nil, &rpcErrorObject{Code: -32000, Message: "submit rejected"}
		})
		defer cleanup()

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if _, err := a.handleSend(ctx, s, core.Request{Fields: map[string]any{"command_id": "cmd-subfail", "text": "hi"}}); err == nil {
			t.Fatal("expected prompt.submit error")
		}
		if s.CommandID != "" || s.SubmissionID != "" || s.AdmissionID != "" || s.completions != nil {
			t.Fatalf("dirty submission fields leaked after prompt.submit failure: %+v", s)
		}
		if errPayload == nil || errPayload["command_id"] != "cmd-subfail" || errPayload["error"] == nil {
			t.Fatalf("session.error on prompt.submit failure missing fields: %+v", errPayload)
		}
	})
}

func TestHermesSSHDialDoesNotBlockSnapshot(t *testing.T) {
	dialEntered := make(chan struct{})
	releaseDial := make(chan struct{})
	defer close(releaseDial)

	starter := func(ctx context.Context, spec ssh.CommandSpec) (SSHSession, error) {
		close(dialEntered)
		<-releaseDial
		ms := newMockRemoteSession()
		simulateCanonicalHermesGateway(ms, "/work", false)
		return ms, nil
	}

	a := NewWithCanonicalSSHStarter(Config{
		Executable: "hermes",
		Workspace:  "/work",
		Allowed:    []string{"/"},
		AgentID:    "ssh-hermes-dial",
	}, starter)
	defer a.Close()

	a.sessions["existing"] = &SessionState{SessionID: "existing", Status: "idle", Metadata: map[string]any{}}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := a.Spawn(ctx, core.Request{SessionID: "probe", Fields: map[string]any{"params": map[string]any{"runtime_control": true}}})
		done <- err
	}()

	select {
	case <-dialEntered:
	case <-time.After(time.Second):
		t.Fatal("sshStarter not reached")
	}

	// Snapshot must return immediately without blocking on the in-flight SSH dial.
	snapDone := make(chan struct{})
	go func() {
		snap := a.Snapshot()
		if snap["existing"].Status != "idle" {
			t.Errorf("unexpected snapshot during dial: %+v", snap)
		}
		close(snapDone)
	}()
	select {
	case <-snapDone:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Snapshot blocked on global lock during SSH dial")
	}
}

func TestHermesIsolatedControlWorkerSelfHealsOnQuery(t *testing.T) {
	root := t.TempDir()
	pool := NewIsolated(Config{
		Executable:  os.Args[0],
		Arguments:   []string{"-test.run=^TestHermesCrashFixtureHelper$"},
		Environment: []string{"ASTRORDER_HERMES_CRASH_HELPER=1", "ASTRORDER_HERMES_CRASH_CWD=" + root, "GORACE=atexit_sleep_ms=0"},
		Workspace:   root,
		Allowed:     []string{root},
		AgentID:     "local-hermes-heal",
	})
	defer pool.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	controlReq := core.Request{
		SessionID: "control-heal",
		Fields:    map[string]any{"params": map[string]any{"runtime_control": true}},
	}
	if _, err := pool.Spawn(ctx, controlReq); err != nil {
		t.Fatalf("initial control spawn failed: %v", err)
	}
	firstWorker := pool.workers["control-heal"]
	firstPID := firstWorker.cmd.Process.Pid

	// Kill the local control worker process to simulate an unexpected crash.
	if err := firstWorker.cmd.Process.Kill(); err != nil {
		t.Fatalf("kill control worker failed: %v", err)
	}
	waitForHermesExited(t, firstWorker, 3*time.Second)

	// Concurrent Queries on the dead control worker must self-heal once and succeed.
	var wg sync.WaitGroup
	var errCount atomic.Int32
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := pool.Query(ctx, core.Request{Fields: map[string]any{"method": "session.list"}})
			if err != nil || out["result"] == nil {
				errCount.Add(1)
				t.Errorf("self-healed Query failed: out=%+v err=%v", out, err)
			}
		}()
	}
	wg.Wait()
	if errCount.Load() != 0 {
		t.Fatalf("expected 0 query errors during control self-heal, got %d", errCount.Load())
	}

	pool.mu.Lock()
	healedWorker := pool.workers["control-heal"]
	pool.mu.Unlock()
	if healedWorker == nil || healedWorker == firstWorker || healedWorker.cmd.Process.Pid == firstPID {
		t.Fatalf("control worker was not replaced: firstPID=%d healed=%v", firstPID, healedWorker)
	}
}

func TestHermesHistorySQLiteBusyTimeoutAndPoolReuse(t *testing.T) {
	writerDB, path := historyFixture(t)
	if _, err := writerDB.Exec("PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatal(err)
	}

	a := New(Config{StateDBPath: path})
	defer a.Close()

	// Hold an EXCLUSIVE write transaction briefly so a reader without busy_timeout would immediately fail with SQLITE_BUSY.
	tx, err := writerDB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO messages(id,session_id,role,content,timestamp) VALUES (5,'tip','user','during-lock',5)`); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = tx.Commit()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session := &SessionState{SessionID: "tip", Status: "idle"}
	page1, err := a.handleHistoryPage(ctx, session, core.Request{Fields: map[string]any{"limit": 2}})
	if err != nil {
		t.Fatalf("history page failed under concurrent write lock (missing busy_timeout?): %v", err)
	}
	firstDB, err := a.historyDB.get(path)
	if err != nil || firstDB == nil {
		t.Fatalf("expected cached read-only DB pool: %v", err)
	}

	nextCursor, _ := page1.Payload["next_cursor"].(string)
	if nextCursor == "" {
		t.Fatalf("expected next_cursor from page1: %+v", page1.Payload)
	}
	if _, err := a.handleHistoryPage(ctx, session, core.Request{Fields: map[string]any{"limit": 2, "before": nextCursor}}); err != nil {
		t.Fatalf("second history page failed: %v", err)
	}
	secondDB, err := a.historyDB.get(path)
	if err != nil || secondDB != firstDB {
		t.Fatalf("history DB pool was not reused across pages: %p vs %p (err=%v)", firstDB, secondDB, err)
	}
}
