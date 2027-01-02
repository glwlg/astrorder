package codex

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

// failTransport reports a lost channel as an error, never as native completion.
// Queue behind existing notifications so stale output cannot follow the error.
func (runtime *Runtime) failTransport(err error) {
	runtime.mu.Lock()
	first := !runtime.transportFailed && !runtime.closed
	runtime.transportFailed, runtime.status = true, "error"
	sid := runtime.sessionID
	runtime.signalTurnChangedLocked()
	runtime.mu.Unlock()
	runtime.failPending(err)
	if !first {
		return
	}
	n := Notification{SessionID: sid, Method: "runtime/closed", Status: "error"}
	select {
	case runtime.notifications <- n:
	case <-runtime.done:
	}
}

func (runtime *Runtime) finishProcess(confirmed bool) {
	runtime.mu.Lock()
	runtime.exitConfirmed = confirmed
	done := runtime.processDone
	runtime.mu.Unlock()
	close(done)
}

// Recovery requires both confirmed native process exit and a retired event
// dispatcher. Losing SSH alone proves neither remote exit nor safe rebinding.
func (runtime *Runtime) recoverable() bool {
	runtime.mu.Lock()
	failed, confirmed, processDone := runtime.closed || runtime.transportFailed, runtime.exitConfirmed, runtime.processDone
	runtime.mu.Unlock()
	if !failed || !confirmed || processDone == nil {
		return false
	}
	select {
	case <-processDone:
	default:
		return false
	}
	select {
	case <-runtime.eventDone:
		return true
	default:
		return false
	}
}

// isRemoteFailed reports an SSH runtime whose local transport has already
// failed or closed, even when remote process exit was not confirmed.
func (runtime *Runtime) isRemoteFailed() bool {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.sshStarter != nil && (runtime.closed || runtime.transportFailed)
}

// retiredUnconfirmedRemote reports an SSH runtime whose local transport failed
// or exited and drained its notification dispatcher, leaving only remote exit
// unconfirmed (e.g. SSH keepalive timeout or exit code 255).
func (runtime *Runtime) retiredUnconfirmedRemote() bool {
	runtime.mu.Lock()
	remote := runtime.sshStarter != nil
	failed := runtime.closed || runtime.transportFailed
	confirmed := runtime.exitConfirmed
	processDone := runtime.processDone
	runtime.mu.Unlock()
	if !remote || !failed || confirmed || processDone == nil {
		return false
	}
	select {
	case <-processDone:
	default:
		return false
	}
	select {
	case <-runtime.eventDone:
		return true
	default:
		return false
	}
}

// waitRetiredRemote waits briefly for a failed SSH transport's local process
// and notification dispatcher to finish draining.
func (runtime *Runtime) waitRetiredRemote(ctx context.Context) bool {
	runtime.mu.Lock()
	remote := runtime.sshStarter != nil
	failed := runtime.closed || runtime.transportFailed
	processDone := runtime.processDone
	runtime.mu.Unlock()
	if !remote || !failed {
		return false
	}
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if processDone != nil {
		select {
		case <-processDone:
		case <-waitCtx.Done():
			return false
		}
	}
	select {
	case <-runtime.eventDone:
	case <-waitCtx.Done():
		return false
	}
	return runtime.recoverable() || runtime.retiredUnconfirmedRemote()
}

// confirmRemoteRecovery marks an already-failed transport as safe to retire
// after an out-of-band remote probe (or explicit force recovery) confirmed no
// conflicting remote turn is running.
func (runtime *Runtime) confirmRemoteRecovery() {
	runtime.mu.Lock()
	if runtime.closed || runtime.transportFailed {
		runtime.exitConfirmed = true
	}
	runtime.mu.Unlock()
}

func (runtime *Runtime) transportError() error {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.closed || runtime.transportFailed {
		return fmt.Errorf("codex runtime is closed; native outcome is unconfirmed")
	}
	return nil
}

type remoteThreadProbeState int

const (
	remoteProbeUnreachable remoteThreadProbeState = iota
	remoteProbeIdle
	remoteProbeNotFound
	remoteProbeActive
)

func isThreadNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	var rpcErr *nativeRPCError
	if !errors.As(err, &rpcErr) {
		return false
	}
	msg := strings.ToLower(strings.TrimSpace(rpcErr.message))
	for _, needle := range []string{"not found", "no such thread", "unknown thread", "does not exist"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func threadStatusActive(thread map[string]any) bool {
	if thread == nil {
		return false
	}
	checkStatus := func(raw string) bool {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "running", "inprogress", "in_progress", "active", "waiting_approval", "waitingapproval":
			return true
		}
		return false
	}
	switch status := thread["status"].(type) {
	case string:
		if checkStatus(status) {
			return true
		}
	case map[string]any:
		if typ, _ := status["type"].(string); checkStatus(typ) {
			return true
		}
	}
	return false
}

// probeRemoteThread opens a short-lived SSH Codex transport to read remote
// thread state without modifying or resuming the thread.
func (a *Adapter) probeRemoteThread(ctx context.Context, sid, cwd string) (remoteThreadProbeState, error) {
	if a.starter == nil {
		return remoteProbeUnreachable, fmt.Errorf("codex adapter has no SSH starter")
	}
	probeCfg := a.config
	probeCfg.OnNotification = nil
	probeCfg.OnNotifications = nil
	probeRT := NewWithSSHStarter(probeCfg, a.starter)
	defer probeRT.Close()

	workspace, err := probeRT.workspace(cwd)
	if err != nil {
		workspace, err = probeRT.workspace(a.config.Workspace)
	}
	if err != nil {
		workspace, err = probeRT.workspace("/")
	}
	if err != nil {
		return remoteProbeUnreachable, err
	}
	if err := probeRT.start(ctx, workspace, nil); err != nil {
		return remoteProbeUnreachable, err
	}
	resp, err := probeRT.request(ctx, "thread/read", map[string]any{"threadId": sid, "includeTurns": true})
	if err != nil {
		if isThreadNotFoundError(err) {
			return remoteProbeNotFound, nil
		}
		if emptyHistoryUnsupported(err) {
			resp, err = probeRT.request(ctx, "thread/read", map[string]any{"threadId": sid, "includeTurns": false})
			if err != nil {
				if isThreadNotFoundError(err) {
					return remoteProbeNotFound, nil
				}
				return remoteProbeUnreachable, err
			}
		} else {
			return remoteProbeUnreachable, err
		}
	}
	thread, _ := resp["thread"].(map[string]any)
	if thread == nil {
		return remoteProbeUnreachable, fmt.Errorf("remote thread probe returned no thread")
	}
	if id, _ := thread["id"].(string); id != "" && id != sid {
		return remoteProbeUnreachable, fmt.Errorf("remote thread probe returned mismatched thread %q", id)
	}
	if threadStatusActive(thread) || threadHasActiveWork(thread, sid) {
		return remoteProbeActive, core.ErrRuntimeBusy
	}
	return remoteProbeIdle, nil
}

// deleteRemoteThread runs thread/delete over a short-lived SSH Codex transport
// when the previous session transport died unconfirmed.
func (a *Adapter) deleteRemoteThread(ctx context.Context, sid, cwd string) error {
	if a.starter == nil {
		return fmt.Errorf("codex adapter has no SSH starter")
	}
	delCfg := a.config
	delCfg.OnNotification = nil
	delCfg.OnNotifications = nil
	delRT := NewWithSSHStarter(delCfg, a.starter)
	defer delRT.Close()

	workspace, err := delRT.workspace(cwd)
	if err != nil {
		workspace, err = delRT.workspace(a.config.Workspace)
	}
	if err != nil {
		workspace, err = delRT.workspace("/")
	}
	if err != nil {
		return err
	}
	if err := delRT.start(ctx, workspace, nil); err != nil {
		return err
	}
	if _, err := delRT.request(ctx, "thread/delete", map[string]any{"threadId": sid}); err != nil {
		if isThreadNotFoundError(err) {
			return nil
		}
		return err
	}
	return nil
}
