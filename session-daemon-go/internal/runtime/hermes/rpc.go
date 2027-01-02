package hermes

import (
	nativeprocess "astrorder.dev/session-daemon/internal/process"
	"astrorder.dev/session-daemon/internal/transport/ssh"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  map[string]any  `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErrorObject `json:"error,omitempty"`
}

type rpcErrorObject struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *rpcErrorObject) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("RPC error %d: %s", e.Code, e.Message)
}

type pendingRequest struct {
	ch chan *rpcMessage
}

type approvalRecord struct {
	Resolving bool
	NativeID  any
	SessionID string
	Method    string
	Params    map[string]any
}

func (a *Adapter) startProcess(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			return fmt.Errorf("hermes adapter is closed")
		}
		if waitCh := a.startingCh; waitCh != nil {
			a.mu.Unlock()
			select {
			case <-waitCh:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if a.failed {
			if a.sshStarter != nil && a.exitedForReattachLocked() {
				oldSess := a.resetExitedSSHTransportLocked()
				agentID := a.config.AgentID
				startCh := make(chan struct{})
				a.startingCh = startCh
				a.mu.Unlock()
				if oldSess != nil {
					_ = oldSess.Close()
				}
				log.Printf("hermes: resetting exited remote SSH transport for reconnect agent=%s", agentID)
				return a.launchTransport(ctx, startCh)
			}
			a.mu.Unlock()
			return fmt.Errorf("hermes adapter is closed")
		}
		if a.canonicalSocket != nil || (a.cmd != nil && a.cmd.Process != nil) || a.sshSession != nil {
			ready, done := a.readyCh, a.processDone
			a.mu.Unlock()
			return waitGatewayReady(ctx, ready, done)
		}
		startCh := make(chan struct{})
		a.startingCh = startCh
		a.mu.Unlock()
		return a.launchTransport(ctx, startCh)
	}
}

func (a *Adapter) releaseStartupSlot(startCh chan struct{}) {
	a.mu.Lock()
	if a.startingCh == startCh {
		a.startingCh = nil
	}
	a.mu.Unlock()
	select {
	case <-startCh:
	default:
		close(startCh)
	}
}

func (a *Adapter) launchTransport(ctx context.Context, startCh chan struct{}) error {
	defer a.releaseStartupSlot(startCh)

	a.mu.RLock()
	sshStarter := a.sshStarter
	cfg := a.config
	a.mu.RUnlock()

	if sshStarter != nil {
		spec := ssh.CommandSpec{
			Executable: cfg.Executable,
			Args:       cfg.Arguments,
			Dir:        cfg.Workspace,
		}
		// Dial SSH outside a.mu so Snapshot() and concurrent callers never block on network I/O.
		// Close retires the owned transport independently of this request.
		sess, err := sshStarter(context.WithoutCancel(ctx), spec)
		if err != nil {
			a.mu.Lock()
			if len(a.sessions) > 0 {
				a.restoreExitedSSHTransportLocked()
			}
			a.mu.Unlock()
			return fmt.Errorf("failed to start remote hermes over ssh: %w", err)
		}
		readyCh := make(chan struct{})
		processDone := make(chan struct{})
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			_ = sess.Close()
			return fmt.Errorf("hermes adapter is closed")
		}
		eventQueue := a.eventQueue
		eventStop := a.eventStop
		eventDone := a.eventDone
		a.sshSession = sess
		a.stdin = sess.Stdin()
		a.stdout = sess.Stdout()
		a.readyCh = readyCh
		a.processDone = processDone
		if a.startingCh == startCh {
			a.startingCh = nil
		}
		a.mu.Unlock()
		close(startCh)

		go a.readStdoutSession(sess.Stdout(), sess, eventQueue, eventStop, eventDone)
		go func() {
			status, waitErr := sess.Wait()
			stderr := strings.TrimSpace(string(sess.Stderr()))
			if len(stderr) > 300 {
				stderr = stderr[len(stderr)-300:]
			}
			a.mu.Lock()
			if a.sshSession == sess && stderr != "" {
				a.stderrBuf = stderr
			}
			closed := a.closed
			a.mu.Unlock()
			if waitErr != nil || status.ExitCode != 0 {
				log.Printf("hermes: remote SSH transport exited agent=%s confirmed=%v code=%d err=%v stderr=%q", cfg.AgentID, status.ConfirmedRemoteExit, status.ExitCode, waitErr, stderr)
			}
			if !closed {
				exitErr := fmt.Errorf("remote Hermes SSH transport exited (confirmed=%v, code=%d)", status.ConfirmedRemoteExit, status.ExitCode)
				if waitErr != nil {
					exitErr = fmt.Errorf("remote Hermes SSH transport exited (confirmed=%v, code=%d): %w", status.ConfirmedRemoteExit, status.ExitCode, waitErr)
				}
				a.failTransportWithReason(sess, "ssh_disconnect", exitErr)
			}
			a.mu.Lock()
			select {
			case <-processDone:
			default:
				close(processDone)
			}
			a.mu.Unlock()
		}()

		// Transport-owned startup watchdog: a single caller cancelling or hitting its own
		// request deadline must not kill the shared SSH transport for sibling requests.
		go func() {
			timer := time.NewTimer(20 * time.Second)
			defer timer.Stop()
			select {
			case <-readyCh:
			case <-processDone:
			case <-timer.C:
				_ = sess.Close()
			}
		}()

		return waitGatewayReady(ctx, readyCh, processDone)
	}

	if cfg.Executable == "" {
		return fmt.Errorf("hermes executable is not configured")
	}

	if arguments, ok := canonicalDiscoveryArguments(cfg.Arguments); ok {
		transport, err := a.discoverCanonical(ctx, arguments)
		if err != nil {
			return err
		}
		readyCh, processDone := make(chan struct{}), make(chan struct{})
		a.mu.Lock()
		if a.closed {
			a.mu.Unlock()
			_ = transport.Close()
			return fmt.Errorf("hermes adapter is closed")
		}
		a.canonical = true
		a.canonicalSocket = transport
		a.stdin, a.stdout = transport, transport
		a.readyCh, a.processDone = readyCh, processDone
		if a.startingCh == startCh {
			a.startingCh = nil
		}
		a.mu.Unlock()
		close(startCh)

		go func() {
			a.readStdout(transport)
			_ = transport.Close()
			select {
			case <-processDone:
			default:
				close(processDone)
			}
		}()
		if _, err := a.rpc(ctx, "ping", map[string]any{}); err != nil {
			_ = transport.Close()
			return fmt.Errorf("Hermes owner readiness failed: %w", err)
		}
		a.mu.Lock()
		select {
		case <-readyCh:
		default:
			close(readyCh)
		}
		a.mu.Unlock()
		return waitGatewayReady(ctx, readyCh, processDone)
	}

	cmd := exec.Command(cfg.Executable, cfg.Arguments...)
	if cfg.Workspace != "" {
		cmd.Dir = cfg.Workspace
	}
	cmd.Env = nativeprocess.NativeEnvironment(cfg.Environment)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("stdin pipe failed: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("stdout pipe failed: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return fmt.Errorf("stderr pipe failed: %w", err)
	}

	owner, err := nativeprocess.StartOwnedCommand(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return fmt.Errorf("failed to start hermes process: %w", err)
	}

	readyCh := make(chan struct{})
	processDone := make(chan struct{})
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		_ = owner.Close()
		_ = cmd.Wait()
		return fmt.Errorf("hermes adapter is closed")
	}
	a.cmd = cmd
	a.owner = owner
	a.stdin = stdin
	a.stdout = stdout
	a.stderr = stderr
	a.readyCh = readyCh
	a.processDone = processDone
	if a.startingCh == startCh {
		a.startingCh = nil
	}
	a.mu.Unlock()
	close(startCh)

	go a.drainStderr(stderr)
	go a.readStdout(stdout)
	go a.waitProcess(cmd, processDone)

	return waitGatewayReady(ctx, readyCh, processDone)
}

func waitGatewayReady(ctx context.Context, ready, done <-chan struct{}) error {
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return fmt.Errorf("hermes transport exited before readiness")
	case <-ready:
		select {
		case <-done:
			return fmt.Errorf("hermes transport is unavailable")
		default:
			return nil
		}
	case <-timer.C:
		return fmt.Errorf("hermes gateway readiness timed out")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Adapter) drainStderr(r io.Reader) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()
		a.mu.Lock()
		if len(line) > 300 {
			line = line[len(line)-300:]
		}
		a.stderrBuf = line
		a.mu.Unlock()
	}
}

func (a *Adapter) lastStderr() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.stderrBuf
}

func (a *Adapter) waitProcess(cmd *exec.Cmd, processDone chan struct{}) {
	a.mu.RLock()
	owner := a.owner
	a.mu.RUnlock()
	var cleanupErr error
	var waitErr error
	if owner != nil {
		cleanupErr = owner.WaitAndClose(cmd)
	} else {
		waitErr = cmd.Wait()
	}
	exitCode := -1
	if cmd.ProcessState != nil {
		exitCode = cmd.ProcessState.ExitCode()
	}
	exitErr := fmt.Errorf("native Hermes process exited (code=%d)", exitCode)
	if waitErr != nil {
		exitErr = fmt.Errorf("native Hermes process exited (code=%d): %w", exitCode, waitErr)
	} else if cleanupErr != nil {
		exitErr = fmt.Errorf("native Hermes process exited (code=%d): %w", exitCode, cleanupErr)
	}
	a.mu.Lock()
	a.cleanupErr = cleanupErr
	closed := a.closed
	a.mu.Unlock()
	if !closed {
		a.failTransportWithReason(nil, "process_exit", exitErr)
	}
	a.mu.Lock()
	for id, req := range a.pending {
		close(req.ch)
		delete(a.pending, id)
	}
	select {
	case <-processDone:
	default:
		close(processDone)
	}
	a.mu.Unlock()
}

func (a *Adapter) readStdout(r io.Reader) {
	a.mu.RLock()
	queue, stop, done := a.eventQueue, a.eventStop, a.eventDone
	a.mu.RUnlock()
	a.readStdoutSession(r, nil, queue, stop, done)
}

func (a *Adapter) readStdoutSession(r io.Reader, sshSess SSHSession, queue chan *rpcMessage, stop, done chan struct{}) {
	transportErr := fmt.Errorf("native Hermes stdout closed")
	failReason := "transport_eof"
	defer func() { a.failTransportWithReason(sshSess, failReason, transportErr) }()
	a.mu.Lock()
	a.eventOnce.Do(func() {
		a.eventStarted = true
		go a.dispatchEvents(queue, stop, done)
	})
	a.mu.Unlock()
	scanner := bufio.NewScanner(r)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 32*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}

		var msg rpcMessage
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.UseNumber()
		if err := decoder.Decode(&msg); err != nil {
			continue
		}

		// 1. Response frame with matching ID
		if msg.ID != nil && msg.Method == "" {
			idStr := fmt.Sprint(msg.ID)
			a.mu.Lock()
			waiter, ok := a.pending[idStr]
			if ok {
				delete(a.pending, idStr)
			}
			a.mu.Unlock()
			if ok {
				waiter.ch <- &msg
				continue
			}
		}

		// 2. Event notification: method == "event"
		if msg.Method == "event" && msg.Params != nil {
			if !isHandledGatewayEvent(msg.Params) {
				continue
			}
			if !a.queueEventTo(&msg, queue, stop) {
				return
			}
			continue
		}

		// 3. Server-initiated request (e.g. approval, clarify)
		if msg.Method != "" && msg.ID != nil {
			if !a.queueEventTo(&msg, queue, stop) {
				return
			}
			continue
		}
	}
	if err := scanner.Err(); err != nil {
		failReason = "transport_read_error"
		transportErr = fmt.Errorf("native Hermes stdout read failed: %w", err)
		if sshSess != nil {
			go func() { _ = sshSess.Close() }()
		}
	}
}

func (a *Adapter) handleGatewayEvent(params map[string]any) {
	a.mu.RLock()
	canonical := a.canonical
	unavailable := a.closed || a.failed
	a.mu.RUnlock()
	if unavailable {
		return
	}
	eventType, _ := params["type"].(string)
	if eventType != "gateway.ready" {
		sid, _ := params["session_id"].(string)
		a.mu.RLock()
		id := a.handleToSession[sid]
		if id == "" {
			id = sid
		}
		owned := a.sessions[id] != nil
		a.mu.RUnlock()
		if !owned {
			return
		}
	}
	if canonical {
		if eventType == "message.start" {
			sid, _ := params["session_id"].(string)
			a.mu.Lock()
			id := a.handleToSession[sid]
			if id == "" {
				id = sid
			}
			s := a.sessions[id]
			if s == nil {
				a.mu.Unlock()
				return
			}
			s.Status = "running"
			s.StreamID = ""
			a.mu.Unlock()
			if a.config.Emit != nil {
				if err := a.config.Emit(id, "session.active", map[string]any{"agent_id": a.config.AgentID, "session_id": id}, "running"); err != nil {
					a.failCloseSession(id, err)
				}
			}
			return
		}
		if eventType == "approval.request" {
			payload, _ := params["payload"].(map[string]any)
			data := make(map[string]any, len(payload)+2)
			for key, value := range payload {
				data[key] = value
			}
			data["session_id"] = params["session_id"]
			data["request_id"] = payload["prompt_id"]
			a.handleServerRequest(&rpcMessage{Method: "approval.request", ID: payload["prompt_id"], Params: data})
			return
		}
	}
	if eventType == "approval.settled" {
		payload, _ := params["payload"].(map[string]any)
		key := ""
		for _, field := range []string{"prompt_id", "request_id", "approval_id"} {
			if val, ok := payload[field]; ok && val != nil {
				if s := strings.TrimSpace(fmt.Sprint(val)); s != "" && s != "<nil>" {
					key = s
					break
				}
			}
		}
		if key == "" {
			return
		}
		sid, _ := params["session_id"].(string)
		a.mu.Lock()
		durableID := a.resolveSessionIDLocked(sid)
		record := a.pendingApprovals[key]
		if record == nil || record.SessionID != durableID {
			a.mu.Unlock()
			return
		}
		delete(a.pendingApprovals, key)
		session := a.sessions[record.SessionID]
		current := "idle"
		if session != nil {
			if session.Status == "waiting_approval" {
				session.Status = "running"
				for _, pending := range a.pendingApprovals {
					if pending != nil && pending.SessionID == record.SessionID {
						session.Status = "waiting_approval"
						break
					}
				}
			}
			current = session.Status
		}
		a.mu.Unlock()
		if a.config.Emit != nil {
			if err := a.config.Emit(record.SessionID, "hermes.approval_resolved", map[string]any{"agent_id": a.config.AgentID, "session_id": record.SessionID, "approval_id": key, "native_id": record.NativeID, "state": "resolved"}, current); err != nil {
				a.failCloseSession(record.SessionID, err)
			}
		}
		return
	}
	if strings.HasPrefix(eventType, "hermes.") && eventType != "hermes.compaction" {
		sid, _ := params["session_id"].(string)
		a.mu.RLock()
		id := a.handleToSession[sid]
		if id == "" {
			id = sid
		}
		s := a.sessions[id]
		if s == nil || a.closed || a.failed {
			a.mu.RUnlock()
			return
		}
		status := s.Status
		a.mu.RUnlock()
		if a.config.Emit != nil {
			payload := map[string]any{"agent_id": a.config.AgentID, "session_id": id, "frame": params}
			if value, ok := params["payload"].(map[string]any); ok {
				for k, v := range value {
					payload[k] = v
				}
			}
			if err := a.config.Emit(id, eventType, payload, status); err != nil {
				a.failCloseSession(id, err)
			}
		}
		return
	}

	switch eventType {
	case "tool.start", "tool.complete", "session.usage", "session.control.update", "todo.updated",
		"subagent.spawn_requested", "subagent.start", "subagent.progress", "subagent.thinking", "subagent.tool", "subagent.complete":
		sid, _ := params["session_id"].(string)
		a.mu.RLock()
		id := a.handleToSession[sid]
		if id == "" {
			id = sid
		}
		session := a.sessions[id]
		if session == nil {
			a.mu.RUnlock()
			return
		}
		commandID, status := session.CommandID, session.Status
		a.mu.RUnlock()
		if a.config.Emit != nil {
			if err := a.config.Emit(id, "hermes.notification", map[string]any{"agent_id": a.config.AgentID, "session_id": id, "command_id": commandID, "frame": params}, status); err != nil {
				a.failCloseSession(id, err)
			}
		}
	case "message.delta":
		sid, _ := params["session_id"].(string)
		data, _ := params["payload"].(map[string]any)
		delta, _ := data["text"].(string)
		if delta == "" {
			return
		}
		a.mu.Lock()
		durableID := a.handleToSession[sid]
		if durableID == "" {
			durableID = sid
		}
		session := a.sessions[durableID]
		if session == nil {
			a.mu.Unlock()
			return
		}
		commandID, currentStatus := session.CommandID, session.Status
		streamID := ""
		if commandID == "" && a.canonical {
			if session.StreamID == "" {
				if admission, _ := data["admission_id"].(string); admission != "" {
					session.StreamID = "live-" + admission
				} else if admission, _ := params["admission_id"].(string); admission != "" {
					session.StreamID = "live-" + admission
				} else {
					session.StreamID = "live-" + rand.Text()
				}
			}
			streamID = session.StreamID
		}
		a.mu.Unlock()
		if commandID == "" && streamID == "" {
			return
		}
		if a.config.Emit != nil {
			payload := map[string]any{"agent_id": a.config.AgentID, "session_id": durableID, "delta": delta}
			if commandID != "" {
				payload["command_id"] = commandID
			} else {
				payload["id"] = "hermes-stream-" + streamID
				payload["stream_id"] = streamID
			}
			if err := a.config.Emit(durableID, "hermes.stream", payload, currentStatus); err != nil {
				a.failCloseSession(durableID, err)
			}
		}
	case "gateway.ready":
		a.mu.Lock()
		select {
		case <-a.readyCh:
		default:
			close(a.readyCh)
		}
		a.mu.Unlock()

	case "message.complete":
		sid, _ := params["session_id"].(string)
		rawPayload, _ := params["payload"].(map[string]any)
		normalizedPayload := make(map[string]any, len(rawPayload)+2)
		for k, v := range rawPayload {
			normalizedPayload[k] = v
		}
		normalizeHermesCompletePayload(normalizedPayload)

		a.mu.Lock()
		durableID := a.resolveSessionIDLocked(sid)
		session := a.sessions[durableID]
		if session == nil || a.closed || a.failed {
			a.mu.Unlock()
			return
		}
		matches := true
		if a.canonical && session.CommandID != "" {
			turn, _ := normalizedPayload["persisted_turn"].(map[string]any)
			submission, _ := turn["submission_id"].(string)
			admission, _ := normalizedPayload["admission_id"].(string)
			explicitMatch := (submission != "" && session.SubmissionID != "" && submission == session.SubmissionID) ||
				(admission != "" && session.AdmissionID != "" && admission == session.AdmissionID)
			explicitForeign := (submission != "" && session.SubmissionID != "" && submission != session.SubmissionID) ||
				(admission != "" && session.AdmissionID != "" && admission != session.AdmissionID)
			promptInFlight := session.completions != nil

			if explicitMatch {
				matches = true
			} else if explicitForeign {
				matches = false
			} else if promptInFlight && (admission != "" || isHermesFailurePayload(normalizedPayload)) {
				// Early completion racing prompt.submit reply: hold until prompt.submit
				// returns the matching receipt so we neither misattribute nor emit twice.
				if len(session.completions) < 16 {
					session.completions[admission] = params
				}
				a.mu.Unlock()
				return
			} else if !promptInFlight {
				// Fallback attribution for the session's single active turn when canonical
				// Hermes omits submission_id/admission_id (e.g. failed turn without persisted rows).
				matches = true
			} else {
				matches = false
			}
		}
		commandID := ""
		streamID := ""
		var clearedApprovals []clearedApproval
		if matches {
			session.Status = "idle"
			commandID = session.CommandID
			streamID = session.StreamID
			session.CommandID = ""
			session.StreamID = ""
			session.SubmissionID = ""
			session.AdmissionID = ""
			session.completions = nil
			clearedApprovals = a.clearPendingApprovalsLocked(durableID)
		}
		currentStatus := session.Status
		emit := a.config.Emit
		agentID := a.config.AgentID
		a.mu.Unlock()

		if emit != nil && durableID != "" {
			for _, appr := range clearedApprovals {
				if appr.resolving {
					continue
				}
				if err := emit(durableID, "hermes.approval_resolved", map[string]any{
					"agent_id":    agentID,
					"session_id":  durableID,
					"approval_id": appr.key,
					"native_id":   appr.nativeID,
					"state":       "resolved",
				}, currentStatus); err != nil {
					a.failCloseSession(durableID, err)
					return
				}
			}
			payload := normalizedPayload
			payload["agent_id"], payload["session_id"] = agentID, durableID
			if payload["usage"] != nil {
				if err := emit(durableID, "hermes.notification", map[string]any{"agent_id": agentID, "session_id": durableID, "frame": map[string]any{"type": "session.usage", "payload": payload}}, currentStatus); err != nil {
					a.failCloseSession(durableID, err)
					return
				}
			}
			delete(payload, "command_id")
			if commandID != "" {
				payload["command_id"] = commandID
			} else if streamID != "" {
				payload["stream_id"] = streamID
			}
			if err := emit(durableID, "hermes.command_complete", payload, currentStatus); err != nil {
				a.failCloseSession(durableID, err)
			}
		}

	case "hermes.compaction":
		sid, _ := params["session_id"].(string)
		a.mu.Lock()
		durableID := a.handleToSession[sid]
		if durableID == "" {
			durableID = sid
		}
		emit := a.config.Emit
		agentID := a.config.AgentID
		a.mu.Unlock()

		if emit != nil && durableID != "" {
			payload := map[string]any{
				"agent_id":   agentID,
				"session_id": durableID,
			}
			if p, ok := params["payload"].(map[string]any); ok {
				for k, v := range p {
					payload[k] = v
				}
			}
			if err := emit(durableID, "hermes.compaction", payload, "running"); err != nil {
				a.failCloseSession(durableID, err)
			}
		}
	}
}

func (a *Adapter) handleServerRequest(msg *rpcMessage) {
	method := msg.Method
	params := msg.Params
	nativeID := msg.ID

	if method == "approval" || method == "approval.request" {
		sid, _ := params["session_id"].(string)
		a.mu.Lock()
		durableID := a.handleToSession[sid]
		if durableID == "" {
			durableID = sid
		}
		approvalKey := fmt.Sprint(nativeID)
		if a.sessions[durableID] == nil || a.closed || a.failed {
			a.mu.Unlock()
			return
		}
		if reqID, ok := params["request_id"].(string); ok && reqID != "" {
			approvalKey = reqID
		}

		a.pendingApprovals[approvalKey] = &approvalRecord{
			NativeID:  nativeID,
			SessionID: durableID,
			Method:    method,
			Params:    params,
		}

		if session := a.sessions[durableID]; session != nil {
			session.Status = "waiting_approval"
		}
		emit := a.config.Emit
		agentID := a.config.AgentID
		a.mu.Unlock()

		if emit != nil && durableID != "" {
			err := emit(durableID, "hermes.approval_request", map[string]any{
				"agent_id":    agentID,
				"session_id":  durableID,
				"approval_id": approvalKey,
				"native_id":   nativeID,
				"method":      method,
				"params":      params,
			}, "waiting_approval")
			if err != nil {
				a.failCloseSession(durableID, err)
			}
		}
	} else {
		_ = a.sendRaw(map[string]any{
			"jsonrpc": "2.0",
			"id":      nativeID,
			"error": map[string]any{
				"code":    -32601,
				"message": "server request is not implemented",
			},
		})
	}
}

func (a *Adapter) failCloseSession(sessionID string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.sessions[sessionID]; ok {
		s.Status = "error"
		s.Metadata["last_error"] = err.Error()
	}
}

func (a *Adapter) sendRaw(frame map[string]any) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()

	a.mu.RLock()
	stdin := a.stdin
	closed := a.closed || a.failed
	a.mu.RUnlock()

	if closed || stdin == nil {
		return fmt.Errorf("hermes runtime is closed")
	}

	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = stdin.Write(data)
	return err
}

var nextReqID atomic.Int64

func (a *Adapter) rpc(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	originalMethod := method
	a.mu.RLock()
	canonical := a.canonical
	a.mu.RUnlock()
	if canonical {
		var err error
		method, params, err = a.canonicalRequest(ctx, method, params)
		if err != nil {
			return nil, err
		}
	}
	idNum := nextReqID.Add(1)
	idStr := fmt.Sprintf("req-%d", idNum)

	ch := make(chan *rpcMessage, 1)
	a.mu.Lock()
	if a.closed || a.failed {
		a.mu.Unlock()
		return nil, fmt.Errorf("hermes runtime is closed")
	}
	processDone := a.processDone
	a.pending[idStr] = pendingRequest{ch: ch}
	a.mu.Unlock()

	frame := map[string]any{
		"jsonrpc": "2.0",
		"id":      idStr,
		"method":  method,
		"params":  params,
	}

	if err := a.sendRaw(frame); err != nil {
		a.mu.Lock()
		delete(a.pending, idStr)
		a.mu.Unlock()
		return nil, err
	}

	select {
	case resp, ok := <-ch:
		if !ok || resp == nil {
			return nil, fmt.Errorf("hermes process connection closed")
		}
		if resp.Error != nil {
			return nil, resp.Error
		}
		if resMap, ok := resp.Result.(map[string]any); ok {
			if canonical {
				return canonicalResult(originalMethod, resMap), nil
			}
			return resMap, nil
		}
		return map[string]any{"result": resp.Result}, nil

	case <-ctx.Done():
		a.mu.Lock()
		delete(a.pending, idStr)
		a.mu.Unlock()
		return nil, ctx.Err()

	case <-processDone:
		a.mu.Lock()
		delete(a.pending, idStr)
		a.mu.Unlock()
		return nil, fmt.Errorf("hermes process terminated: %s", a.lastStderr())
	}
}
