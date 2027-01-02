package ssh

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"astrorder.dev/session-daemon/internal/process"
)

const defaultMaxExecuteStdoutBytes = 16 * 1024 * 1024

// Transport manages remote command execution over OpenSSH.
type Transport struct {
	config Config
}

// New creates a new Transport after validating configuration.
func New(config Config) (*Transport, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &Transport{config: config}, nil
}

// Start launches the remote command asynchronously and returns an active Session
// providing full-duplex stdin/stdout and bounded stderr.
func (t *Transport) Start(ctx context.Context, spec CommandSpec) (*Session, error) {
	remoteCmd, err := BuildRemoteCommand(spec)
	if err != nil {
		return nil, err
	}

	argv, err := t.config.BuildArgv(remoteCmd)
	if err != nil {
		return nil, err
	}

	bootstrap, err := environmentBootstrap(spec.Environment)
	if err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(ctx)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = process.NativeEnvironment(t.config.MockEnv)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}

	// Use explicit os.Pipe pairs instead of cmd.StdoutPipe / cmd.StderrPipe so
	// background cmd.Wait() never closes the read ends out from under active
	// stdout/stderr readers before buffered kernel pipe bytes drain to EOF.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		cancel()
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		cancel()
		return nil, err
	}
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	owner, err := process.StartOwnedCommand(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		cancel()
		return nil, err
	}
	// Close parent copies of write ends immediately so EOF is delivered as soon as the child exits.
	_ = stdoutW.Close()
	_ = stderrW.Close()

	maxStderr := t.config.MaxStderrBytes
	if maxStderr <= 0 {
		maxStderr = 64 * 1024
	}
	stderrBuf := NewBoundedBuffer(maxStderr)

	sess := &Session{
		cmd:        cmd,
		owner:      owner,
		stdin:      stdin,
		stdout:     stdoutR,
		stderrPipe: stderrR,
		stderr:     stderrBuf,
		stderrDone: make(chan struct{}),
		ctx:        childCtx,
		cancel:     cancel,
		done:       make(chan struct{}),
	}

	// Drain stderr in background to avoid pipe deadlocks and store bounded output.
	go func() {
		defer close(sess.stderrDone)
		defer stderrR.Close()
		buf := make([]byte, 4096)
		for {
			n, readErr := stderrR.Read(buf)
			if n > 0 {
				_, _ = stderrBuf.Write(buf[:n])
			}
			if readErr != nil {
				break
			}
		}
	}()

	// Monitor context cancellation and kill process tree via owner if context expires
	go func() {
		select {
		case <-childCtx.Done():
			sess.mu.Lock()
			sess.localKilled = true
			sess.mu.Unlock()
			_ = owner.Close()
		case <-sess.done:
		}
	}()

	// Wait loop in background to notify sess.done
	go func() {
		_, _ = sess.Wait()
		close(sess.done)
	}()

	if len(bootstrap) > 0 {
		written := make(chan error, 1)
		go func() { _, err := stdin.Write(bootstrap); written <- err }()
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case err := <-written:
			if err != nil {
				_ = sess.Close()
				return nil, fmt.Errorf("remote environment bootstrap failed")
			}
		case <-timer.C:
			_ = sess.Close()
			return nil, fmt.Errorf("remote environment bootstrap timed out")
		case <-ctx.Done():
			_ = sess.Close()
			return nil, ctx.Err()
		}
	}
	return sess, nil
}

// Execute is a convenience helper that runs a command to completion, returning
// captured bounded stdout, bounded stderr, and ExitStatus.
func (t *Transport) Execute(ctx context.Context, spec CommandSpec) ([]byte, []byte, ExitStatus, error) {
	sess, err := t.Start(ctx, spec)
	if err != nil {
		return nil, nil, ExitStatus{}, err
	}
	defer sess.Close()

	maxStdout := t.config.MaxStdoutBytes
	if maxStdout <= 0 {
		maxStdout = defaultMaxExecuteStdoutBytes
	}

	stdoutBytes, readErr := io.ReadAll(io.LimitReader(sess.Stdout(), int64(maxStdout)+1))
	if len(stdoutBytes) > maxStdout {
		_ = sess.Close()
		status, _ := sess.Wait()
		return stdoutBytes[:maxStdout], sess.Stderr(), status, fmt.Errorf("%w (%d bytes)", ErrStdoutLimitExceeded, maxStdout)
	}

	status, waitErr := sess.Wait()
	if readErr != nil && waitErr == nil {
		return stdoutBytes, sess.Stderr(), status, readErr
	}
	return stdoutBytes, sess.Stderr(), status, waitErr
}
