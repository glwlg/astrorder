//go:build darwin

package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	darwinCTLKern      = 1
	darwinKernProcArgs = 49 // KERN_PROCARGS2
	darwinProcZombie   = 5  // SZOMB
)

// IndependentProcessFlags returns the Windows independent-process flag bitmask for cross-platform API parity.
func IndependentProcessFlags() uint32 {
	return 0x08000000 | 0x01000000 | 0x00000200
}

func configureIndependentProcess(command *exec.Cmd) error {
	command.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	return nil
}

func startIndependentCommand(build func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := build()
	if err := configureIndependentProcess(cmd); err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

// InspectProcess reads the native executable path and process creation timestamp
// (Unix milliseconds) on macOS without requiring CGO.
func InspectProcess(pid int) (ProcessIdentity, error) {
	if pid <= 0 {
		return ProcessIdentity{}, os.ErrNotExist
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.EINVAL) {
			return ProcessIdentity{}, os.ErrNotExist
		}
		return ProcessIdentity{}, err
	}
	if kp == nil || kp.Proc.P_stat == 0 || kp.Proc.P_stat == darwinProcZombie {
		return ProcessIdentity{}, os.ErrNotExist
	}
	creationMs := uint64(kp.Proc.P_starttime.Sec)*1000 + uint64(kp.Proc.P_starttime.Usec)/1000
	if creationMs == 0 {
		creationMs = 1
	}

	execPath, err := darwinProcessExecutablePath(pid)
	if err != nil {
		if errors.Is(err, unix.ESRCH) {
			return ProcessIdentity{}, os.ErrNotExist
		}
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			return ProcessIdentity{}, &processAccessError{creationTime: creationMs, err: err}
		}
		return ProcessIdentity{}, err
	}
	if resolved, evalErr := filepath.EvalSymlinks(execPath); evalErr == nil && resolved != "" {
		execPath = resolved
	}
	return ProcessIdentity{
		PID:            pid,
		ExecutablePath: filepath.Clean(execPath),
		CreationTime:   creationMs,
	}, nil
}

func darwinProcessExecutablePath(pid int) (string, error) {
	mib := [3]int32{darwinCTLKern, darwinKernProcArgs, int32(pid)}
	var size uintptr
	_, _, errno := unix.Syscall6(
		unix.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])),
		uintptr(len(mib)),
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
		0,
	)
	if errno == 0 && size > 4 {
		buf := make([]byte, size)
		_, _, errno = unix.Syscall6(
			unix.SYS___SYSCTL,
			uintptr(unsafe.Pointer(&mib[0])),
			uintptr(len(mib)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			0,
		)
		if errno == 0 && size > 4 {
			raw := buf[4:size]
			if end := bytes.IndexByte(raw, 0); end > 0 {
				path := strings.TrimSpace(string(raw[:end]))
				if path != "" && filepath.IsAbs(path) {
					return path, nil
				}
			}
		}
	}
	if errno == unix.ESRCH {
		return "", unix.ESRCH
	}

	// Fallback to ps when KERN_PROCARGS2 fails transiently (e.g. ENOMEM/EINVAL).
	cmd := exec.Command("/bin/ps", "-p", strconv.Itoa(pid), "-o", "comm=")
	out, psErr := cmd.Output()
	if psErr != nil {
		if errno != 0 {
			return "", errno
		}
		return "", os.ErrNotExist
	}
	path := strings.TrimSpace(string(out))
	if path == "" {
		return "", os.ErrNotExist
	}
	return path, nil
}

// ListeningPIDs returns native owner PIDs for exact TCP listeners on port.
func ListeningPIDs(port int) ([]int, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("port must be between 1 and 65535")
	}
	lsofPath := "/usr/sbin/lsof"
	if _, err := os.Stat(lsofPath); err != nil {
		if looked, lookErr := exec.LookPath("lsof"); lookErr == nil {
			lsofPath = looked
		}
	}
	cmd := exec.Command(lsofPath, "-nP", fmt.Sprintf("-iTCP:%d", port), "-sTCP:LISTEN", "-F", "p")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		// lsof exits with status 1 and empty stdout when no matching sockets exist.
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && len(bytes.TrimSpace(out)) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("inspect listening TCP sockets via lsof: %w", err)
	}
	owners := make(map[int]struct{})
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "p") {
			continue
		}
		pid, parseErr := strconv.Atoi(strings.TrimPrefix(line, "p"))
		if parseErr == nil && pid > 0 {
			owners[pid] = struct{}{}
		}
	}
	result := make([]int, 0, len(owners))
	for pid := range owners {
		result = append(result, pid)
	}
	sort.Ints(result)
	return result, nil
}

func acquireLifecycleLock(ctx context.Context, stateDir string) (func(), error) {
	canonicalState, _, err := resolveExistingPath(stateDir)
	if err != nil {
		return nil, fmt.Errorf("resolve lifecycle state directory: %w", err)
	}
	if err := os.MkdirAll(canonicalState, 0o700); err != nil {
		return nil, fmt.Errorf("create lifecycle state directory: %w", err)
	}
	lockPath := filepath.Join(canonicalState, "app-lifecycle.lock")
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lifecycle lock: %w", err)
	}
	for {
		flockErr := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if flockErr == nil {
			return func() {
				_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
				_ = file.Close()
			}, nil
		}
		if !errors.Is(flockErr, syscall.EWOULDBLOCK) && !errors.Is(flockErr, syscall.EAGAIN) {
			_ = file.Close()
			return nil, fmt.Errorf("lock lifecycle state directory: %w", flockErr)
		}
		select {
		case <-ctx.Done():
			_ = file.Close()
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}
