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
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return fmt.Errorf("hermes adapter is closed")
	}
	if a.failed {
		if a.sshStarter != nil && a.exitedForReattachLocked() {
			oldSess := a.resetExitedSSHTransportLocked()
			agentID := a.config.AgentID
			a.mu.Unlock()
			if oldSess != nil {
				_ = oldSess.Close()
			}
			log.Printf("hermes: resetting exited remote SSH transport for reconnect agent=%s", agentID)
			a.mu.Lock()
			if a.closed {
				a.mu.Unlock()
				return fmt.Errorf("hermes adapter is closed")
			}
			if a.failed {
				a.mu.Unlock()
				return fmt.Errorf("hermes adapter is closed")
			}
		} else {
			a.mu.Unlock()
			return fmt.Errorf("hermes adapter is closed")
		}
	}
	if a.canonicalSocket != nil {
		ready, done := a.readyCh, a.processDone
		a.mu.Unlock()
		return waitGatewayReady(ctx, ready, done)
	}
	if a.cmd != nil && a.cmd.Process != nil {
		ready, done := a.readyCh, a.processDone
		a.mu.Unlock()
		return waitGatewayReady(ctx, ready, done)
	}
	if a.sshSession != nil {
		ready, done := a.readyCh, a.processDone
		a.mu.Unlock()
		return waitGatewayReady(ctx, ready, done)
	}

	if a.sshStarter != nil {
		spec := ssh.CommandSpec{
			Executable: a.config.Executable,
			Args:       a.config.Arguments,
			Dir:        a.config.Workspace,
		}
		// Close retires the owned transport independently of this request.
		sess, err := a.sshStarter(context.WithoutCancel(ctx), spec)
		if err != nil {
			if len(a.sessions) > 0 {
				a.restoreExitedSSHTransportLocked()
			}
			a.mu.Unlock()
			return fmt.Errorf("failed to start remote hermes over ssh: %w", err)
		}
		readyCh := make(chan struct{})
		processDone := make(chan struct{})
		eventQueue := a.eventQueue
		eventStop := a.eventStop
		eventDone := a.eventDone
		a.sshSession = sess
		a.stdin = sess.Stdin()
		a.stdout = sess.Stdout()
		a.readyCh = readyCh
		a.processDone = processDone
		a.mu.Unlock()

		go a.readStdoutSession(sess.Stdout(), sess, eventQueue, eventStop, eventDone)
		go func() {
			status, waitErr := sess.Wait()
			stderr := strings.TrimSpace(string(sess.Stderr()))
			if len(stderr) > 300 {
				stderr = stderr[len(stderr)-300:]
			}
			a.mu.Lock()
			if a.sshSession == sess {
				a.failed = true
				if stderr != "" {
					a.stderrBuf = stderr
				}
			}
			select {
			case <-processDone:
			default:
				close(processDone)
			}
			a.mu.Unlock()
			if waitErr != nil || status.ExitCode != 0 {
				log.Printf("hermes: remote SSH transport exited agent=%s confirmed=%v code=%d err=%v stderr=%q", a.config.AgentID, status.ConfirmedRemoteExit, status.ExitCode, waitErr, stderr)
			}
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

		if err := waitGatewayReady(ctx, readyCh, processDone); err != nil {
			return err
		}
		return nil
	}

	if a.config.Executable == "" {
		a.mu.Unlock()
		return fmt.Errorf("hermes executable is not configured")
	}

	if arguments, ok := canonicalDiscoveryArguments(a.config.Arguments); ok {
		transport, err := a.discoverCanonical(ctx, arguments)
		if err != nil {
			a.mu.Unlock()
			return err
		}
		a.canonical = true
		a.canonicalSocket = transport
		a.stdin, a.stdout = transport, transport
		a.readyCh, a.processDone = make(chan struct{}), make(chan struct{})
		a.mu.Unlock()
		go func() {
			a.readStdout(transport)
			_ = transport.Close()
			close(a.processDone)
		}()
		if _, err := a.rpc(ctx, "ping", map[string]any{}); err != nil {
			_ = transport.Close()
			return fmt.Errorf("Hermes owner readiness failed: %w", err)
		}
		a.mu.Lock()
		select {
		case <-a.readyCh:
		default:
			close(a.readyCh)
		}
		a.mu.Unlock()
		return waitGatewayReady(ctx, a.readyCh, a.processDone)
	}

	cmd := exec.Command(a.config.Executable, a.config.Arguments...)
	if a.config.Workspace != "" {
		cmd.Dir = a.config.Workspace
	}
	cmd.Env = nativeprocess.NativeEnvironment(a.config.Environment)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("stdin pipe failed: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		a.mu.Unlock()
		return fmt.Errorf("stdout pipe failed: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		a.mu.Unlock()
		return fmt.Errorf("stderr pipe failed: %w", err)
	}

	owner, err := nativeprocess.StartOwnedCommand(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		a.mu.Unlock()
		return fmt.Errorf("failed to start hermes process: %w", err)
	}

	a.cmd = cmd
	a.owner = owner
	a.stdin = stdin
	a.stdout = stdout
	a.stderr = stderr
	a.readyCh = make(chan struct{})
	a.processDone = make(chan struct{})
	a.mu.Unlock()

	go a.drainStderr(stderr)
	go a.readStdout(stdout)
	go a.waitProcess(cmd)

	return waitGatewayReady(ctx, a.readyCh, a.processDone)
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

func (a *Adapter) waitProcess(cmd *exec.Cmd) {
	a.mu.RLock()
	owner := a.owner
	a.mu.RUnlock()
	var cleanupErr error
	if owner != nil {
		cleanupErr = owner.WaitAndClose(cmd)
	} else {
		_ = cmd.Wait()
	}
	a.mu.Lock()
	a.cleanupErr = cleanupErr
	close(a.processDone)
	for id, req := range a.pending {
		close(req.ch)
		delete(a.pending, id)
	}
	for _, s := range a.sessions {
		if s.Status == "running" || s.Status == "waiting_approval" {
			s.Status = "error"
		}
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
	defer func() { a.failTransportForSession(sshSess, transportErr) }()
	a.mu.Lock()
	a.eventOnce.Do(func() { go a.dispatchEvents(queue, stop, done) })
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
		if eventType == "approval.settled" {
			payload, _ := params["payload"].(map[string]any)
			key := fmt.Sprint(payload["prompt_id"])
			a.mu.Lock()
			record := a.pendingApprovals[key]
			if record == nil || record.SessionID != params["session_id"] {
				a.mu.Unlock()
				return
			}
			delete(a.pendingApprovals, key)
			session := a.sessions[record.SessionID]
			if session.Status == "waiting_approval" {
				session.Status = "running"
				for _, pending := range a.pendingApprovals {
					if pending.SessionID == record.SessionID {
						session.Status = "waiting_approval"
					}
				}
			}
			current := session.Status
			a.mu.Unlock()
			if a.config.Emit != nil {
				if err := a.config.Emit(record.SessionID, "hermes.approval_resolved", map[string]any{"agent_id": a.config.AgentID, "session_id": record.SessionID, "approval_id": key, "native_id": record.NativeID, "state": "resolved"}, current); err != nil {
					a.failCloseSession(record.SessionID, err)
				}
			}
			return
		}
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
		a.mu.Lock()
		durableID := a.handleToSession[sid]
		if durableID == "" {
			durableID = sid
		}
		session := a.sessions[durableID]
		if session == nil || a.closed || a.failed {
			a.mu.Unlock()
			return
		}
		matches := true
		if a.canonical && session.CommandID != "" {
			payload, _ := params["payload"].(map[string]any)
			turn, _ := payload["persisted_turn"].(map[string]any)
			submission, _ := turn["submission_id"].(string)
			admission, _ := payload["admission_id"].(string)
			matches = session.SubmissionID != "" && submission == session.SubmissionID || session.AdmissionID != "" && admission == session.AdmissionID
			if !matches && admission != "" && session.completions != nil && len(session.completions) < 16 {
				// A terminal error can have no persisted rows. Hold its exact
				// admission until prompt.submit returns the matching receipt.
				session.completions[admission] = params
			}
		}
		commandID := ""
		streamID := ""
		if matches {
			session.Status = "idle"
			commandID = session.CommandID
			streamID = session.StreamID
			session.CommandID = ""
			session.StreamID = ""
			session.SubmissionID = ""
			session.AdmissionID = ""
		}
		currentStatus := session.Status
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
		a.mu.Unlock()

		if emit != nil && durableID != "" {
			err := emit(durableID, "hermes.approval_request", map[string]any{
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
