package hermes

import "sync"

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
	select {
	case <-a.eventDone:
	default:
		close(a.eventDone)
	}
}

func (a *Adapter) failTransport(err error) {
	a.failTransportForSession(nil, err)
}

func (a *Adapter) failTransportForSession(sshSess SSHSession, err error) {
	a.mu.Lock()
	if sshSess != nil && a.sshSession != sshSess {
		a.mu.Unlock()
		return
	}
	a.failed = true
	for _, session := range a.sessions {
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
			session.Metadata["transport_error"] = err.Error()
		}
	}
	a.handleToSession = map[string]string{}
	for id, request := range a.pending {
		delete(a.pending, id)
		close(request.ch)
	}
	a.pendingApprovals = map[string]*approvalRecord{}
	a.eventStopOnce.Do(func() { close(a.eventStop) })
	a.mu.Unlock()
}
