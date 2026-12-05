//go:build unix

package process

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// configure puts the runtime in a process group of its own. That keeps a
// Ctrl+C in the Factory's terminal away from it (the Factory decides when a
// runtime stops) and lets kill take whatever the runtime started with it.
func configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// interrupt asks the runtime to drain and exit.
func interrupt(p *os.Process) error {
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("send SIGTERM: %w", err)
	}
	return nil
}

// kill ends the runtime's process group at once.
func kill(p *os.Process) error {
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("kill process group: %w", err)
	}
	return nil
}

// group is where a platform ties the life of the runtimes to the Factory's.
// Unix has nothing for it that works for every way a parent can end, so a
// Factory that is killed leaves its runtimes; an orderly exit stops them.
type group struct{}

func newGroup() (*group, error) { return &group{}, nil }

func (g *group) add(*os.Process) error { return nil }

func (g *group) close() error { return nil }
