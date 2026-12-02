package process

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const (
	winDetachedProcess        = 0x00000008
	winCreateBreakawayFromJob = 0x01000000
)

type Spec struct {
	Path string
	Args []string
	Env  []string
	Dir  string
}

type Process struct {
	command *exec.Cmd
}

func Start(ctx context.Context, spec Spec) (*Process, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	buildCmd := func(flags uint32) *exec.Cmd {
		command := exec.Command(spec.Path, spec.Args...)
		command.Dir = spec.Dir
		command.Env = append(os.Environ(), spec.Env...)
		command.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: flags,
		}
		return command
	}
	command := buildCmd(syscall.CREATE_NEW_PROCESS_GROUP | winDetachedProcess | winCreateBreakawayFromJob)
	if err := command.Start(); err != nil {
		if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			return nil, err
		}
		// Inside Windows Job Objects that disallow JOB_OBJECT_LIMIT_BREAKAWAY_OK
		// (e.g., CI runners, Task Scheduler, nested terminals), CreateProcessW
		// rejects CREATE_BREAKAWAY_FROM_JOB with ERROR_ACCESS_DENIED.
		command = buildCmd(syscall.CREATE_NEW_PROCESS_GROUP | winDetachedProcess)
		if retryErr := command.Start(); retryErr != nil {
			return nil, retryErr
		}
	}
	return &Process{command: command}, nil
}

func (process *Process) PID() int {
	if process.command.Process == nil {
		return 0
	}
	return process.command.Process.Pid
}

func (process *Process) Release() error {
	return nil
}

func Alive(pid int) bool {
	pidText := strconv.Itoa(pid)
	snapshot, err := exec.Command("tasklist", "/FI", "PID eq "+pidText, "/NH", "/FO", "CSV").Output()
	if err != nil {
		return false
	}
	return bytes.Contains(snapshot, []byte("\""+pidText+"\""))
}
