//go:build darwin

package process

import (
	"errors"
	"os/exec"

	"golang.org/x/sys/unix"
)

// WaitAndClose observes child exit via kqueue EVFILT_PROC/NOTE_EXIT without
// reaping the zombie first. Its PID remains reserved until the owned process
// group has been signalled, so teardown cannot hit a recycled unrelated group.
// This owner is the command's sole waiter.
func (o *CommandOwner) WaitAndClose(cmd *exec.Cmd) error {
	kq, err := unix.Kqueue()
	if err != nil {
		cleanup := o.Close()
		_ = cmd.Wait()
		if cleanup != nil {
			return cleanup
		}
		return err
	}
	defer unix.Close(kq)

	change := []unix.Kevent_t{{
		Ident:  uint64(o.pid),
		Filter: unix.EVFILT_PROC,
		Flags:  unix.EV_ADD | unix.EV_ONESHOT,
		Fflags: unix.NOTE_EXIT,
	}}
	events := make([]unix.Kevent_t, 1)

	for {
		n, keventErr := unix.Kevent(kq, change, events, nil)
		// Clear change list on EINTR retry only after registration succeeded;
		// before registration returns, retrying with change is idempotent.
		if errors.Is(keventErr, unix.EINTR) {
			continue
		}
		// ESRCH means the child has already exited and is waiting as a zombie
		// (still reserving its PID until cmd.Wait reaps it).
		if errors.Is(keventErr, unix.ESRCH) {
			break
		}
		if keventErr != nil {
			cleanup := o.Close()
			_ = cmd.Wait()
			if cleanup != nil {
				return cleanup
			}
			return keventErr
		}
		if n > 0 {
			if events[0].Flags&unix.EV_ERROR != 0 {
				errno := unix.Errno(events[0].Data)
				if errno != 0 && !errors.Is(errno, unix.ESRCH) {
					cleanup := o.Close()
					_ = cmd.Wait()
					if cleanup != nil {
						return cleanup
					}
					return errno
				}
			}
			break
		}
	}

	cleanup := o.Close()
	_ = cmd.Wait()
	return cleanup
}
