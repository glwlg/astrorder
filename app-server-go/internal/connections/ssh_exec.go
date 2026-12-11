package connections

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"
)

// RunSSHCommand executes a bounded read-only remote command over SSH using the stored
// connection settings and hidden Windows child-process flags.
func RunSSHCommand(ctx context.Context, sshConn map[string]any, stdin io.Reader, remoteCmd string, timeout time.Duration, maxOutputBytes int) ([]byte, error) {
	target, argv, err := sshProbeTarget(sshConn)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	if maxOutputBytes <= 0 {
		maxOutputBytes = 4 * 1024 * 1024
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	args := append(append([]string(nil), argv...), target, remoteCmd)
	cmd := exec.CommandContext(cmdCtx, "ssh", args...)
	configureChildProcess(cmd)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	stdout := &boundedProbeOutput{limit: maxOutputBytes}
	stderr := &boundedProbeOutput{limit: 8192}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if cmdCtx.Err() != nil {
			return nil, cmdCtx.Err()
		}
		return nil, fmt.Errorf("ssh command failed: %w (%s)", err, stderr.buf.String())
	}
	if stdout.overflow {
		return nil, fmt.Errorf("ssh command output exceeded %d bytes", maxOutputBytes)
	}
	return stdout.buf.Bytes(), nil
}
