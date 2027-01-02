package grok

import (
	"fmt"
	"strings"
)

func (c *client) stderrTailLocked() string {
	tail := strings.TrimSpace(c.stderrBuf)
	if tail == "" && c.stderrFn != nil {
		tail = strings.TrimSpace(c.stderrFn())
	}
	if len(tail) > 500 {
		tail = tail[len(tail)-500:]
	}
	return tail
}

func (c *client) fail(err error) {
	if err == nil {
		err = fmt.Errorf("grok transport failed")
	}
	c.mu.Lock()
	if c.transportFailed || c.closed {
		c.mu.Unlock()
		return
	}
	c.transportFailed = true
	stderr := c.stderrTailLocked()
	failure := c.onFailure
	c.mu.Unlock()

	if stderr != "" && !strings.Contains(err.Error(), stderr) {
		err = fmt.Errorf("%s (stderr: %s)", err.Error(), stderr)
	}
	var emitFn func()
	if failure != nil {
		emitFn = failure(err)
	}
	if emitFn != nil {
		c.mu.Lock()
		if !c.closed {
			c.terminalEmit = emitFn
		}
		c.mu.Unlock()
	}
	c.failPending(err)
	c.stopOnce.Do(func() { close(c.eventStop) })
}

func (a *Adapter) failSession(owned *ownedSession, err error) func() {
	if err == nil {
		err = fmt.Errorf("grok session transport failed")
	}
	errMsg := strings.TrimSpace(err.Error())
	if len(errMsg) > 1000 {
		errMsg = errMsg[:1000]
	}

	owned.mu.Lock()
	if owned.closed || owned.failed {
		owned.mu.Unlock()
		return nil
	}
	owned.failed = true
	owned.status = "error"
	owned.lastError = errMsg
	activeCmdID := owned.activeCommandID
	owned.activeCommandID = ""
	owned.promptRunning = false
	cancel := owned.promptCancel
	owned.promptCancel = nil
	owned.pendingApprovals = map[string]*pendingApproval{}
	owned.approvalKinds = map[string]string{}
	registered := owned.registered
	sessionID := owned.sessionID
	owned.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	a.invalidateHistoryCache(sessionID)

	emit := a.config.Emit
	agentID := a.config.AgentID
	if !registered || emit == nil || sessionID == "" {
		return nil
	}
	return func() {
		if activeCmdID != "" {
			_ = emit(sessionID, "grok.completed", map[string]any{
				"agent_id":   agentID,
				"session_id": sessionID,
				"command_id": activeCmdID,
				"error":      errMsg,
			}, "error")
		}
		errPayload := map[string]any{
			"agent_id":   agentID,
			"session_id": sessionID,
			"error":      errMsg,
		}
		if activeCmdID != "" {
			errPayload["command_id"] = activeCmdID
		}
		_ = emit(sessionID, "session.error", errPayload, "error")
	}
}
