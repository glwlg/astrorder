package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"astrorder.dev/session-daemon/internal/process"
	core "astrorder.dev/session-daemon/internal/runtime"
	"astrorder.dev/session-daemon/internal/transport/ssh"
)

const maxACPStderrCaptureBytes = 8192

type cappedBuffer struct {
	mu    sync.Mutex
	limit int
	buf   bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return len(p), nil
	}
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	if b == nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type acpStartError struct {
	cause       error
	launched    bool
	exitedEarly bool
	stderr      string
}

func (e *acpStartError) Error() string {
	if e == nil || e.cause == nil {
		return ""
	}
	return e.cause.Error()
}

func (e *acpStartError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

type acpRPCError struct {
	Code    int
	Message string
}

func (e *acpRPCError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("Antigravity ACP error (%d): %s", e.Code, e.Message)
	}
	return fmt.Sprintf("Antigravity ACP error (%d)", e.Code)
}

type acpCallResult struct {
	result map[string]any
	err    error
}

type acpClient struct {
	adapter *Adapter

	cmd               *exec.Cmd
	owner             *process.CommandOwner
	ssh               SSHSession
	stderr            *cappedBuffer
	perSession        bool
	binaryFingerprint string
	stdin             io.WriteCloser
	done              chan struct{}
	doneOnce          sync.Once

	writeMu sync.Mutex

	mu            sync.Mutex
	nextID        int64
	pending       map[string]chan acpCallResult
	closed        bool
	stopRequested bool
	staleBinary   bool
	failedReason  string
	exitConfirmed bool
	exitErr       error

	promptImage    bool
	promptEmbedded bool
	hasResume      bool
	hasLoad        bool
	hasClose       bool
	hasList        bool
}

func explicitPerSessionOption(raw []string) (enabled bool, explicit bool) {
	for _, arg := range raw {
		switch {
		case arg == "--process-per-session" || arg == "-process-per-session":
			enabled = true
			explicit = true
		case strings.HasPrefix(arg, "--process-per-session=") || strings.HasPrefix(arg, "-process-per-session="):
			_, val, _ := strings.Cut(arg, "=")
			if parsed, err := strconv.ParseBool(strings.TrimSpace(val)); err == nil {
				enabled = parsed
				explicit = true
			}
		}
	}
	return enabled, explicit
}

func cleanACPArgs(raw []string) []string {
	out := make([]string, 0, len(raw)+1)
	for i := 0; i < len(raw); i++ {
		arg := raw[i]
		switch {
		case arg == "--dangerously-skip-permissions",
			strings.HasPrefix(arg, "--dangerously-skip-permissions="),
			arg == "--process-per-session",
			arg == "-process-per-session",
			strings.HasPrefix(arg, "--process-per-session="),
			strings.HasPrefix(arg, "-process-per-session="),
			strings.HasPrefix(arg, "--input-format="),
			strings.HasPrefix(arg, "--output-format="),
			strings.HasPrefix(arg, "--csrf_token="),
			strings.HasPrefix(arg, "--conversation="),
			strings.HasPrefix(arg, "--model="),
			strings.HasPrefix(arg, "--effort="):
			continue
		case arg == "--input-format",
			arg == "--output-format",
			arg == "--csrf_token",
			arg == "--conversation",
			arg == "--model",
			arg == "--effort":
			i++
			continue
		default:
			out = append(out, arg)
		}
	}
	if len(out) == 0 || out[len(out)-1] != "acp" {
		out = append(out, "acp")
	}
	return out
}

func buildACPStartArgs(raw []string, perSession bool) []string {
	args := cleanACPArgs(raw)
	if perSession {
		args = append(args, "--process-per-session")
	}
	return args
}

func isExplicitPerSessionFlagError(err error) bool {
	if err == nil {
		return false
	}
	var startErr *acpStartError
	combined := err.Error()
	if errors.As(err, &startErr) && startErr.stderr != "" {
		combined = startErr.stderr + "\n" + combined
	}
	lower := strings.ToLower(combined)
	for _, needle := range []string{
		"process-per-session",
		"flags provided but not defined",
		"flag provided but not defined",
		"unknown flag",
		"unrecognized option",
		"unrecognized flag",
		"invalid flag",
		"unexpected argument",
		"usage: agy acp",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func shouldFallbackFromPerSession(err error) bool {
	if err == nil {
		return false
	}
	if isExplicitPerSessionFlagError(err) {
		return true
	}
	var startErr *acpStartError
	if !errors.As(err, &startErr) || !startErr.launched || !startErr.exitedEarly {
		return false
	}
	lower := strings.ToLower(startErr.stderr + "\n" + startErr.cause.Error())
	for _, fatal := range []string{
		"command not found",
		"no such file or directory",
		"permission denied",
		"cannot execute",
		"status 126",
		"status 127",
		"exit status 126",
		"exit status 127",
	} {
		if strings.Contains(lower, fatal) {
			return false
		}
	}
	return true
}

func (a *Adapter) ensureClient(ctx context.Context) (*acpClient, error) {
	a.acpMu.Lock()
	defer a.acpMu.Unlock()

	a.mu.Lock()
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("Antigravity adapter closed")
	}

	if a.client != nil {
		a.client.mu.Lock()
		stopping := a.client.stopRequested
		a.client.mu.Unlock()
		if stopping {
			return nil, fmt.Errorf("Antigravity forced restart still requires confirmation of the old process exit")
		}
		if !a.client.exited() {
			return a.client, nil
		}
	}

	startDir := ""
	if a.sshStarter != nil {
		if ws, err := a.workspace(a.config.Workspace); err == nil {
			startDir = ws
		}
	} else if ws, err := a.workspace(""); err == nil {
		startDir = ws
	}

	wantPerSession := !a.perSessionUnsupported
	explicitPerSession := false
	if enabled, explicit := explicitPerSessionOption(a.config.Arguments); explicit {
		wantPerSession = enabled
		explicitPerSession = true
	}

	startWithDirFallback := func(perSession bool) (*acpClient, error) {
		c, err := a.startACPClientWithOptions(ctx, startDir, perSession)
		if err != nil && a.sshStarter != nil && startDir != "" && startDir != "/" && ctx.Err() == nil && !isExplicitPerSessionFlagError(err) {
			c, err = a.startACPClientWithOptions(ctx, "", perSession)
		}
		return c, err
	}

	c, err := startWithDirFallback(wantPerSession)
	if err != nil && wantPerSession && !explicitPerSession && ctx.Err() == nil && shouldFallbackFromPerSession(err) {
		if fbClient, fbErr := startWithDirFallback(false); fbErr == nil {
			a.perSessionUnsupported = true
			c = fbClient
			err = nil
		}
	}
	if err != nil {
		return nil, err
	}
	a.client = c
	return c, nil
}

// isStaleWorkerBinaryError detects when a long-lived `agy acp --process-per-session`
// router or worker cannot exec itself because `agy` self-updated on disk and
// /proc/self/exe now resolves to a renamed/deleted `.old` binary.
func isStaleWorkerBinaryError(err error) bool {
	if err == nil {
		return false
	}
	return isStaleWorkerBinaryText(err.Error())
}

func (c *acpClient) markStaleBinary() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.staleBinary = true
	c.mu.Unlock()
}

func (c *acpClient) isBinaryStale() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	stale := c.staleBinary
	c.mu.Unlock()
	return stale
}

func (a *Adapter) hasLiveSessionsForClientLocked(c *acpClient) bool {
	if c == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s == nil {
			continue
		}
		s.mu.Lock()
		live := s.client == c && !s.closed && !s.control && !s.readonly && !s.deleteOnly
		s.mu.Unlock()
		if live {
			return true
		}
	}
	return false
}

func (a *Adapter) clearDrainingClients() {
	a.drainingMu.Lock()
	a.drainingClients = nil
	a.drainingMu.Unlock()
}

func (a *Adapter) listAllClientsLocked() []*acpClient {
	a.drainingMu.Lock()
	out := make([]*acpClient, 0, 1+len(a.drainingClients))
	if a.client != nil {
		out = append(out, a.client)
	}
	for dc := range a.drainingClients {
		if dc != nil && dc != a.client {
			out = append(out, dc)
		}
	}
	a.drainingMu.Unlock()
	return out
}

func (a *Adapter) takeAllClientsLocked() []*acpClient {
	out := a.listAllClientsLocked()
	a.client = nil
	a.clearDrainingClients()
	return out
}

// rotateStaleClient retires a stale `--process-per-session` router whose on-disk
// binary was replaced by an agy self-update without killing already-running
// sessions attached to it, then launches a fresh router on the updated binary.
func (a *Adapter) rotateStaleClient(ctx context.Context, stale *acpClient) (*acpClient, error) {
	if stale == nil {
		return a.ensureClient(ctx)
	}
	var closeImmediately *acpClient
	a.acpMu.Lock()
	if a.client != nil && a.client != stale && !a.client.exited() {
		fresh := a.client
		a.acpMu.Unlock()
		return fresh, nil
	}
	if a.client == stale {
		a.client = nil
		a.perSessionUnsupported = false
		if !stale.exited() {
			if a.hasLiveSessionsForClientLocked(stale) {
				a.drainingMu.Lock()
				if a.drainingClients == nil {
					a.drainingClients = make(map[*acpClient]struct{})
				}
				a.drainingClients[stale] = struct{}{}
				a.drainingMu.Unlock()
			} else {
				closeImmediately = stale
			}
		}
	}
	a.acpMu.Unlock()

	if closeImmediately != nil {
		go func(target *acpClient) {
			cCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := target.closeIdle(cCtx); err != nil {
				_ = target.forceClose()
			}
		}(closeImmediately)
	}
	return a.ensureClient(ctx)
}

func (a *Adapter) maybeReapDrainingClient(c *acpClient) {
	if c == nil {
		return
	}
	a.drainingMu.Lock()
	_, draining := a.drainingClients[c]
	a.drainingMu.Unlock()
	if !draining {
		return
	}
	if a.hasLiveSessionsForClientLocked(c) {
		return
	}
	a.drainingMu.Lock()
	if _, stillDraining := a.drainingClients[c]; !stillDraining {
		a.drainingMu.Unlock()
		return
	}
	delete(a.drainingClients, c)
	a.drainingMu.Unlock()

	if !c.exited() {
		go func(target *acpClient) {
			cCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := target.closeIdle(cCtx); err != nil {
				_ = target.forceClose()
			}
		}(c)
	}
}

func (a *Adapter) startACPClient(ctx context.Context, dir string) (*acpClient, error) {
	return a.startACPClientWithOptions(ctx, dir, false)
}

func (a *Adapter) startACPClientWithOptions(ctx context.Context, dir string, perSession bool) (*acpClient, error) {
	args := buildACPStartArgs(a.config.Arguments, perSession)
	binaryFP := a.probeBinaryFingerprint(ctx, true)
	c := &acpClient{
		adapter:           a,
		perSession:        perSession,
		binaryFingerprint: binaryFP,
		done:              make(chan struct{}),
		pending:           make(map[string]chan acpCallResult),
	}

	var stdout io.ReadCloser
	if a.sshStarter != nil {
		sshSess, err := a.sshStarter(context.WithoutCancel(ctx), ssh.CommandSpec{
			Environment: a.agySSHEnv(),
			Executable:  a.config.Executable,
			Args:        args,
			Dir:         dir,
		})
		if err != nil {
			return nil, &acpStartError{cause: err, launched: false}
		}
		c.ssh = sshSess
		c.stdin = sshSess.Stdin()
		stdout = sshSess.Stdout()
	} else {
		cmd := exec.Command(a.config.Executable, args...)
		if dir != "" {
			cmd.Dir = dir
		}
		cmd.Env = agyLocalEnv(a.config.Environment)
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, &acpStartError{cause: err, launched: false}
		}
		outPipe, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdin.Close()
			return nil, &acpStartError{cause: err, launched: false}
		}
		c.stderr = &cappedBuffer{limit: maxACPStderrCaptureBytes}
		cmd.Stderr = c.stderr
		owner, err := process.StartOwnedCommand(cmd)
		if err != nil {
			_ = stdin.Close()
			return nil, &acpStartError{cause: err, launched: false}
		}
		c.cmd = cmd
		c.owner = owner
		c.stdin = stdin
		stdout = outPipe
	}

	go c.readLoop(stdout)

	initResp, err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientInfo": map[string]any{
			"name":    "Astrorder",
			"version": "1.0",
		},
		"capabilities": map[string]any{},
	})
	if err != nil {
		var rpcErr *acpRPCError
		exitedEarly := ctx.Err() == nil && !errors.As(err, &rpcErr)
		if exitedEarly && !c.exited() {
			c.writeMu.Lock()
			if c.stdin != nil {
				_ = c.stdin.Close()
			}
			c.writeMu.Unlock()
			waitTimer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-c.done:
			case <-waitTimer.C:
			}
			waitTimer.Stop()
		}
		_ = c.forceClose()
		<-c.done
		return nil, &acpStartError{
			cause:       fmt.Errorf("Antigravity ACP initialize failed: %w", err),
			launched:    true,
			exitedEarly: exitedEarly,
			stderr:      c.stderrText(),
		}
	}

	c.applyInitializeCapabilities(initResp)
	return c, nil
}

func (c *acpClient) stderrText() string {
	if c == nil {
		return ""
	}
	if c.ssh != nil {
		return string(c.ssh.Stderr())
	}
	if c.stderr != nil {
		return c.stderr.String()
	}
	return ""
}

func (c *acpClient) applyInitializeCapabilities(initResp map[string]any) {
	caps, _ := initResp["agentCapabilities"].(map[string]any)
	if caps == nil {
		return
	}
	if loadVal, ok := caps["loadSession"].(bool); ok && loadVal {
		c.hasLoad = true
	}
	if promptCaps, ok := caps["promptCapabilities"].(map[string]any); ok {
		c.promptImage, _ = promptCaps["image"].(bool)
		c.promptEmbedded, _ = promptCaps["embeddedContext"].(bool)
	}
	if sessCaps, ok := caps["sessionCapabilities"].(map[string]any); ok {
		_, c.hasResume = sessCaps["resume"]
		if _, ok := sessCaps["load"]; ok {
			c.hasLoad = true
		}
		_, c.hasClose = sessCaps["close"]
		_, c.hasList = sessCaps["list"]
	}
}

func (c *acpClient) pid() int {
	if c != nil && c.cmd != nil && c.cmd.Process != nil {
		return c.cmd.Process.Pid
	}
	return 0
}

func (c *acpClient) exited() bool {
	if c == nil {
		return true
	}
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

func (c *acpClient) closeDone() {
	if c == nil || c.done == nil {
		return
	}
	c.doneOnce.Do(func() {
		close(c.done)
	})
}

func (c *acpClient) remoteExitConfirmed() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.exitConfirmed
}

func (c *acpClient) writeFrame(payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.stdin == nil {
		return fmt.Errorf("Antigravity ACP stdin unavailable")
	}
	_, err = c.stdin.Write(raw)
	return err
}

func (c *acpClient) call(ctx context.Context, method string, params any) (map[string]any, error) {
	if params == nil {
		params = map[string]any{}
	}
	c.mu.Lock()
	if c.closed || c.exited() {
		c.mu.Unlock()
		return nil, fmt.Errorf("Antigravity ACP transport is closed")
	}
	c.nextID++
	id := c.nextID
	key := fmt.Sprint(id)
	ch := make(chan acpCallResult, 1)
	c.pending[key] = ch
	c.mu.Unlock()

	if err := c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  method,
		"params":  params,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case res := <-ch:
		return res.result, res.err
	case <-c.done:
		c.mu.Lock()
		reason := c.failedReason
		exitErr := c.exitErr
		c.mu.Unlock()
		if reason != "" {
			return nil, fmt.Errorf("%s", reason)
		}
		if exitErr != nil {
			return nil, fmt.Errorf("Antigravity ACP transport exited: %w", exitErr)
		}
		return nil, fmt.Errorf("Antigravity ACP transport exited unexpectedly")
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (c *acpClient) notify(method string, params any) error {
	if params == nil {
		params = map[string]any{}
	}
	return c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"method":  method,
		"params":  params,
	})
}

func (c *acpClient) respond(rawID any, result any) error {
	if result == nil {
		result = map[string]any{}
	}
	return c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"result":  result,
	})
}

func (c *acpClient) respondError(rawID any, code int, message string) error {
	return c.writeFrame(map[string]any{
		"jsonrpc": "2.0",
		"id":      rawID,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	})
}

func (c *acpClient) readLoop(stdout io.Reader) {
	defer c.closeDone()
	scan := bufio.NewScanner(stdout)
	scan.Buffer(make([]byte, 65536), 64_000_000)

	var protoErr error
	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			protoErr = fmt.Errorf("invalid Antigravity ACP JSON-RPC frame")
			_ = c.forceClose()
			break
		}

		method := str(msg, "method")
		rawID, hasID := msg["id"]
		switch {
		case method != "" && hasID && rawID != nil:
			params, _ := msg["params"].(map[string]any)
			c.adapter.routeServerRequest(c, rawID, method, params)
		case method != "":
			params, _ := msg["params"].(map[string]any)
			c.adapter.routeNotification(c, method, params)
		case hasID && rawID != nil:
			key := fmt.Sprint(rawID)
			var callRes acpCallResult
			if errObj, ok := msg["error"].(map[string]any); ok && errObj != nil {
				code, _ := intVal(errObj["code"])
				msgStr := str(errObj, "message")
				if dataStr := str(errObj, "data"); dataStr != "" && msgStr != "" {
					msgStr = msgStr + ": " + dataStr
				} else if dataMap, ok := errObj["data"].(map[string]any); ok {
					if detail := firstNonEmptyStr(dataMap, "details", "message", "error"); detail != "" {
						msgStr = msgStr + ": " + detail
					}
				}
				callRes.err = &acpRPCError{Code: code, Message: msgStr}
			} else {
				resMap, _ := msg["result"].(map[string]any)
				if resMap == nil {
					resMap = map[string]any{}
				}
				callRes.result = resMap
			}
			c.mu.Lock()
			ch := c.pending[key]
			delete(c.pending, key)
			c.mu.Unlock()
			if ch != nil {
				ch <- callRes
			}
		}
	}

	if scanErr := scan.Err(); scanErr != nil && protoErr == nil {
		protoErr = scanErr
	}

	exitConfirmed, waitErr := c.reapTransport()
	c.mu.Lock()
	c.exitConfirmed = exitConfirmed
	if protoErr != nil {
		c.failedReason = protoErr.Error()
		c.exitErr = protoErr
	} else {
		c.exitErr = waitErr
	}
	wasClosed := c.closed
	pending := c.pending
	c.pending = make(map[string]chan acpCallResult)
	c.mu.Unlock()

	failErr := protoErr
	if failErr == nil && waitErr != nil {
		failErr = waitErr
	}
	if failErr == nil {
		failErr = fmt.Errorf("Antigravity ACP transport ended")
	}
	for _, ch := range pending {
		ch <- acpCallResult{err: failErr}
	}

	// Mark transport exited before emitting failure events so immediate Spawn
	// reconnect attempts triggered by handleClientExit observe transportExited()==true.
	c.closeDone()

	if !wasClosed {
		reason := "Antigravity ACP transport closed"
		if protoErr != nil {
			reason = protoErr.Error()
		} else if waitErr != nil {
			reason = "Antigravity ACP transport ended without a confirmed idle session"
		}
		c.adapter.handleClientExit(c, reason)
	}
}

func (c *acpClient) reapTransport() (bool, error) {
	if c.ssh != nil {
		st, err := c.ssh.Wait()
		confirmed := st.ConfirmedRemoteExit && !st.LocalKilled
		if err != nil {
			return confirmed, err
		}
		if !st.ConfirmedRemoteExit {
			return false, fmt.Errorf("Antigravity remote ACP transport ended without confirmed exit")
		}
		if st.ExitCode != 0 {
			return confirmed, fmt.Errorf("Antigravity remote ACP process exited with status %d", st.ExitCode)
		}
		return confirmed, nil
	}
	if c.cmd != nil {
		return true, c.cmd.Wait()
	}
	return true, nil
}

func (c *acpClient) forceClose() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.writeMu.Lock()
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	c.writeMu.Unlock()
	if c.ssh != nil {
		return c.ssh.Close()
	}
	if c.owner != nil {
		return c.owner.Close()
	}
	return nil
}

func (c *acpClient) closeIdle(ctx context.Context) error {
	if c == nil || c.exited() {
		return nil
	}
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()

	if c.ssh != nil {
		c.writeMu.Lock()
		var stdinErr error
		if c.stdin != nil {
			stdinErr = c.stdin.Close()
		}
		c.writeMu.Unlock()
		if stdinErr != nil {
			_ = c.ssh.Close()
			return fmt.Errorf("Antigravity remote ACP stdin EOF failed: %w", stdinErr)
		}
		select {
		case <-c.done:
		case <-ctx.Done():
			_ = c.ssh.Close()
			return ctx.Err()
		}
		if !c.remoteExitConfirmed() {
			_ = c.ssh.Close()
			return fmt.Errorf("Antigravity remote ACP exit was not confirmed")
		}
		_ = c.ssh.Close()
		return nil
	}

	c.writeMu.Lock()
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	c.writeMu.Unlock()
	if c.owner != nil {
		if err := c.owner.Close(); err != nil {
			return err
		}
		select {
		case <-c.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (c *acpClient) stopActive(ctx context.Context) error {
	c.mu.Lock()
	c.closed = true
	c.stopRequested = true
	c.mu.Unlock()

	if !c.exited() {
		if c.ssh == nil && c.owner != nil {
			if err := c.owner.Close(); err != nil {
				return err
			}
		}
		// Send EOF to the ACP worker even if a conversation is still active.
		// Closing the local SSH process cannot prove the worker exited.
		c.writeMu.Lock()
		if c.stdin != nil {
			_ = c.stdin.Close()
		}
		c.writeMu.Unlock()
		select {
		case <-c.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if !c.remoteExitConfirmed() {
		return fmt.Errorf("Antigravity ACP process exit was not confirmed")
	}
	return nil
}

func mapRPCErrorToPreDispatch(err error) error {
	var rpcErr *acpRPCError
	if err != nil {
		if ok := asACPRPCError(err, &rpcErr); ok {
			return core.RejectBeforeDispatch(rpcErr.Message)
		}
	}
	return err
}

func asACPRPCError(err error, target **acpRPCError) bool {
	if e, ok := err.(*acpRPCError); ok {
		*target = e
		return true
	}
	return false
}
