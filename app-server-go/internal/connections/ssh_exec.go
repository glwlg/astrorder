package connections

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"

	"astrorder.dev/app-server/internal/targetfs"
)

func sshConfigForPool(sshConn map[string]any) (targetfs.SSHConfig, bool) {
	settings, _ := sshConn["settings"].(map[string]any)
	if settings == nil {
		settings = sshConn
	}
	host, _ := settings["host"].(string)
	alias, _ := settings["ssh_config_alias"].(string)
	user, _ := settings["user"].(string)
	identity, _ := settings["identity_file"].(string)
	configFile, _ := settings["config_file"].(string)
	port, err := sshPort(settings["port"])
	if err != nil {
		return targetfs.SSHConfig{}, false
	}
	return targetfs.SSHConfig{
		Host:         host,
		Alias:        alias,
		Port:         int(port),
		User:         user,
		IdentityFile: identity,
		ConfigFile:   configFile,
	}, true
}

// RunSSHCommand executes a bounded read-only remote command over SSH using the stored
// connection settings and hidden Windows child-process flags. When the connection is
// eligible for the persistent Go SSH pool, it multiplexes over an existing SSH session
// channel before falling back to spawning the system ssh binary.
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

	var stdinBuf []byte
	hasBufferedStdin := false
	if cfg, ok := sshConfigForPool(sshConn); ok {
		var poolStdin io.Reader
		if stdin != nil {
			// Buffer small stdin payloads so a pool fallback can still replay stdin to system ssh.
			limited := io.LimitReader(stdin, 8*1024*1024+1)
			raw, readErr := io.ReadAll(limited)
			if readErr == nil && len(raw) <= 8*1024*1024 {
				stdinBuf = raw
				hasBufferedStdin = true
				if len(stdinBuf) > 0 {
					poolStdin = bytes.NewReader(stdinBuf)
				}
			} else if readErr == nil {
				stdin = io.MultiReader(bytes.NewReader(raw), stdin)
			}
		}
		if stdin == nil || hasBufferedStdin {
			res, usedPool, poolErr := targetfs.RunPooledSSHCommand(cmdCtx, cfg, poolStdin, remoteCmd, maxOutputBytes)
			if usedPool {
				if poolErr != nil {
					if cmdCtx.Err() != nil {
						return nil, cmdCtx.Err()
					}
					return nil, poolErr
				}
				if res.ExitCode != 0 {
					return nil, fmt.Errorf("ssh command failed: exit status %d (%s)", res.ExitCode, string(res.Stderr))
				}
				return res.Stdout, nil
			}
		}
	}

	args := append(append([]string(nil), argv...), target, remoteCmd)
	cmd := exec.CommandContext(cmdCtx, "ssh", args...)
	configureChildProcess(cmd)
	if hasBufferedStdin {
		cmd.Stdin = bytes.NewReader(stdinBuf)
	} else if stdin != nil {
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
