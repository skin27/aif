//go:build windows

package process

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// configure puts the runtime in a process group of its own. That keeps a
// Ctrl+C in the Factory's console away from it (the Factory decides when a
// runtime stops) and makes it a target for interrupt.
func configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// interrupt asks the runtime to drain and exit. Windows has no SIGTERM; the
// nearest thing is a Ctrl+Break event to the runtime's process group, which
// Go delivers to the runtime as os.Interrupt. It only reaches a process that
// shares the Factory's console: without a console it fails, and the caller
// kills instead.
func interrupt(p *os.Process) error {
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid)); err != nil {
		return fmt.Errorf("send Ctrl+Break: %w", err)
	}
	return nil
}

// kill ends the runtime at once.
func kill(p *os.Process) error {
	return p.Kill()
}

// group ties the life of the runtimes to the Factory's: a job object that
// kills its processes when its last handle closes, which the system does
// for the Factory however it ends.
type group struct {
	job windows.Handle
}

func newGroup() (*group, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job) // the first error is the one to report
		return nil, fmt.Errorf("configure job object: %w", err)
	}
	return &group{job: job}, nil
}

func (g *group) add(p *os.Process) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return fmt.Errorf("open process: %w", err)
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(g.job, h); err != nil {
		return fmt.Errorf("assign process to job object: %w", err)
	}
	return nil
}

func (g *group) close() error {
	if err := windows.CloseHandle(g.job); err != nil {
		return fmt.Errorf("close job object: %w", err)
	}
	return nil
}
