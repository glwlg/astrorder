//go:build darwin

package pty

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

type darwinTerminal struct {
	ptm     *os.File
	cmd     *exec.Cmd
	closeMu sync.Mutex
	closed  bool
}

func defaultPlatformTerminal(shell string, cwd string, env []string, cols, rows int) (Terminal, error) {
	return defaultCommandTerminal(shell, nil, cwd, env, cols, rows)
}

func defaultCommandTerminal(shell string, args []string, cwd string, env []string, cols, rows int) (Terminal, error) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}

	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open ptmx: %w", err)
	}

	if err := darwinIoctl(ptm.Fd(), uintptr(unix.TIOCPTYGRANT), 0); err != nil {
		ptm.Close()
		return nil, fmt.Errorf("grantpt: %w", err)
	}

	if err := darwinIoctl(ptm.Fd(), uintptr(unix.TIOCPTYUNLK), 0); err != nil {
		ptm.Close()
		return nil, fmt.Errorf("unlockpt: %w", err)
	}

	ptsPath, err := darwinPtsName(ptm.Fd())
	if err != nil {
		ptm.Close()
		return nil, fmt.Errorf("ptsname: %w", err)
	}

	pts, err := os.OpenFile(ptsPath, os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		ptm.Close()
		return nil, fmt.Errorf("open pts %s: %w", ptsPath, err)
	}
	defer pts.Close()

	_ = unix.IoctlSetWinsize(int(ptm.Fd()), unix.TIOCSWINSZ, &unix.Winsize{
		Col: uint16(cols),
		Row: uint16(rows),
	})

	cmd := exec.Command(shell, args...)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = pts
	cmd.Stdout = pts
	cmd.Stderr = pts
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0,
	}

	if err := cmd.Start(); err != nil {
		ptm.Close()
		return nil, fmt.Errorf("start pty process: %w", err)
	}

	return &darwinTerminal{
		ptm: ptm,
		cmd: cmd,
	}, nil
}

func darwinIoctl(fd, req, arg uintptr) error {
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, fd, req, arg)
	if errno != 0 {
		return errno
	}
	return nil
}

func darwinPtsName(fd uintptr) (string, error) {
	// macOS TIOCPTYGNAME writes a NUL-terminated 128-byte buffer (/dev/ttysXXX).
	var buf [128]byte
	if err := darwinIoctl(fd, uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&buf[0]))); err != nil {
		return "", err
	}
	end := bytes.IndexByte(buf[:], 0)
	if end < 0 {
		end = len(buf)
	}
	name := string(buf[:end])
	if name == "" {
		return "", errors.New("empty pty slave name")
	}
	return name, nil
}

func (t *darwinTerminal) Read(p []byte) (n int, err error) {
	n, err = t.ptm.Read(p)
	if err != nil {
		if pathErr, ok := err.(*os.PathError); ok {
			err = pathErr.Err
		}
		if errors.Is(err, syscall.EIO) || errors.Is(err, io.EOF) {
			return n, io.EOF
		}
		return n, err
	}
	return n, nil
}

func (t *darwinTerminal) Write(p []byte) (n int, err error) {
	return t.ptm.Write(p)
}

func (t *darwinTerminal) PID() int {
	if t.cmd == nil || t.cmd.Process == nil {
		return 0
	}
	return t.cmd.Process.Pid
}

func (t *darwinTerminal) Resize(cols, rows int) error {
	return unix.IoctlSetWinsize(int(t.ptm.Fd()), unix.TIOCSWINSZ, &unix.Winsize{
		Col: uint16(cols),
		Row: uint16(rows),
	})
}

func (t *darwinTerminal) Close() error {
	t.closeMu.Lock()
	defer t.closeMu.Unlock()
	if t.closed {
		return nil
	}
	t.closed = true

	if t.cmd != nil && t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
		_ = t.cmd.Wait()
	}
	return t.ptm.Close()
}

func findDefaultShell() string {
	if envShell := strings.TrimSpace(os.Getenv("SHELL")); envShell != "" {
		if info, err := os.Stat(envShell); err == nil && !info.IsDir() {
			return envShell
		}
	}
	for _, sh := range []string{"zsh", "bash", "sh"} {
		if path, err := exec.LookPath(sh); err == nil {
			return path
		}
	}
	return "/bin/zsh"
}
