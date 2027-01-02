package hermes

import (
	"fmt"
	"strings"
	"sync"
)

type terminalSessionError struct {
	sessionID string
	commandID string
	errMsg    string
	reason    string
}

func buildSessionErrorPayload(agentID string, item terminalSessionError) map[string]any {
	payload := map[string]any{
		"agent_id":   agentID,
		"session_id": item.sessionID,
		"error":      item.errMsg,
	}
	if item.commandID != "" {
		payload["command_id"] = item.commandID
	}
	if item.reason != "" {
		payload["reason"] = item.reason
	}
	return payload
}

func (a *Adapter) resolveSessionIDLocked(sid string) string {
	if id := a.handleToSession[sid]; id != "" {
		return id
	}
	return sid
}

func (a *Adapter) hasPendingApprovalsLocked(durableID string) bool {
	for _, record := range a.pendingApprovals {
		if record != nil && record.SessionID == durableID {
			return true
		}
	}
	return false
}

type clearedApproval struct {
	key       string
	nativeID  any
	resolving bool
}

func (a *Adapter) clearPendingApprovalsLocked(durableID string) []clearedApproval {
	var cleared []clearedApproval
	for key, record := range a.pendingApprovals {
		if record != nil && record.SessionID == durableID {
			cleared = append(cleared, clearedApproval{
				key:       key,
				nativeID:  record.NativeID,
				resolving: record.Resolving,
			})
			delete(a.pendingApprovals, key)
		}
	}
	return cleared
}

func (a *Adapter) closeEventDone(done chan struct{}) {
	if done == nil {
		return
	}
	a.mu.Lock()
	if a.eventDone == done {
		a.eventDoneOnce.Do(func() { close(done) })
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	select {
	case <-done:
	default:
		close(done)
	}
}

func (a *Adapter) flushTerminalErrors() {
	a.mu.Lock()
	pending := a.terminalErrors
	a.terminalErrors = nil
	emit := a.config.Emit
	agentID := a.config.AgentID
	closed := a.closed
	stderr := strings.TrimSpace(a.stderrBuf)
	a.mu.Unlock()
	if closed || emit == nil || len(pending) == 0 {
		return
	}
	for _, item := range pending {
		if stderr != "" && !strings.Contains(item.errMsg, stderr) {
			item.errMsg = fmt.Sprintf("%s (stderr: %s)", item.errMsg, stderr)
		}
		_ = emit(item.sessionID, "session.error", buildSessionErrorPayload(agentID, item), "error")
	}
}

// failTransport invalidates native identity without claiming that the process
// was killed. Error stays maintenance-blocking until explicit reconciliation.
func (a *Adapter) exitedForReattach() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.exitedForReattachLocked()
}

func (a *Adapter) exitedForReattachLocked() bool {
	if !a.failed || a.processDone == nil || a.cleanupErr != nil {
		return false
	}
	select {
	case <-a.processDone:
		if a.eventDone == nil {
			return true
		}
		select {
		case <-a.eventDone:
			return true
		default:
			return false
		}
	default:
		return false
	}
}

// resetExitedSSHTransportLocked clears a confirmed-exited remote SSH transport
// so the next startProcess call can establish a fresh SSH relay while keeping
// previously owned conversation sessions marked "error" until each session
// explicitly reconciles via session.resume or connectControl.
func (a *Adapter) resetExitedSSHTransportLocked() SSHSession {
	oldSess := a.sshSession
	a.sshSession = nil
	a.stdin = nil
	a.stdout = nil
	a.readyCh = nil
	a.processDone = nil
	a.stderrBuf = ""
	a.failed = false
	a.eventQueue = make(chan *rpcMessage, eventQueueCapacity)
	a.eventStop = make(chan struct{})
	a.eventDone = make(chan struct{})
	a.eventOnce = sync.Once{}
	a.eventStopOnce = sync.Once{}
	a.eventDoneOnce = sync.Once{}
	a.eventStarted = false
	a.terminalErrors = nil
	a.handleToSession = map[string]string{}
	a.pending = map[string]pendingRequest{}
	a.pendingApprovals = map[string]*approvalRecord{}
	return oldSess
}

// restoreExitedSSHTransportLocked restores the confirmed-exited failed state
// if re-launching the remote SSH transport fails before a new process starts,
// preserving fail-closed semantics while allowing subsequent reconnect retries.
func (a *Adapter) restoreExitedSSHTransportLocked() {
	a.failed = true
	if a.processDone == nil {
		a.processDone = make(chan struct{})
	}
	select {
	case <-a.processDone:
	default:
		close(a.processDone)
	}
	a.eventStopOnce.Do(func() { close(a.eventStop) })
	if a.eventDone == nil {
		a.eventDone = make(chan struct{})
	}
	a.eventDoneOnce.Do(func() { close(a.eventDone) })
}

func (a *Adapter) failTransport(err error) {
	a.failTransportWithReason(nil, "transport_failure", err)
}

func (a *Adapter) failTransportForSession(sshSess SSHSession, err error) {
	a.failTransportWithReason(sshSess, "transport_failure", err)
}

func (a *Adapter) failTransportWithReason(sshSess SSHSession, reason string, err error) {
	if err == nil {
		err = fmt.Errorf("hermes transport failed")
	}
	a.mu.Lock()
	if sshSess != nil && a.sshSession != sshSess {
		a.mu.Unlock()
		return
	}
	a.failed = true
	errMsg := strings.TrimSpace(err.Error())
	if stderr := strings.TrimSpace(a.stderrBuf); stderr != "" && !strings.Contains(errMsg, stderr) {
		errMsg = fmt.Sprintf("%s (stderr: %s)", errMsg, stderr)
	}
	var toEmit []terminalSessionError
	for _, session := range a.sessions {
		activeCmd := session.CommandID
		session.Handle = ""
		session.CommandID = ""
		session.StreamID = ""
		session.SubmissionID = ""
		session.AdmissionID = ""
		session.completions = nil
		if !a.closed {
			session.Status = "error"
			if session.Metadata == nil {
				session.Metadata = map[string]any{}
			}
			session.Metadata["transport_error"] = errMsg
			if !session.errorEmitted {
				session.errorEmitted = true
				toEmit = append(toEmit, terminalSessionError{
					sessionID: session.SessionID,
					commandID: activeCmd,
					errMsg:    errMsg,
					reason:    reason,
				})
			}
		}
	}
	a.handleToSession = map[string]string{}
	for id, request := range a.pending {
		delete(a.pending, id)
		close(request.ch)
	}
	a.pendingApprovals = map[string]*approvalRecord{}
	emitDirect := false
	var emitFn func(string, string, map[string]any, string) error
	agentID := a.config.AgentID
	eventStarted := a.eventStarted
	eventDone := a.eventDone
	if len(toEmit) > 0 && a.config.Emit != nil {
		if eventStarted {
			a.terminalErrors = append(a.terminalErrors, toEmit...)
		} else {
			emitDirect = true
			emitFn = a.config.Emit
		}
	}
	a.eventStopOnce.Do(func() { close(a.eventStop) })
	a.mu.Unlock()

	if emitDirect && emitFn != nil {
		for _, item := range toEmit {
			_ = emitFn(item.sessionID, "session.error", buildSessionErrorPayload(agentID, item), "error")
		}
	}
	if !eventStarted {
		a.closeEventDone(eventDone)
	}
}
