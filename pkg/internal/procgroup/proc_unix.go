//go:build unix

package procgroup

import (
	"errors"
	"os/exec"
	"syscall"
)

// platformState is the per-process state the platform needs (none on unix).
type platformState struct{}

// Setup puts the child in its own process group (call it before Start), so a
// stop can end the whole tree: a shell's children, or a server started
// through `npx`, keep running in grandchildren that Process.Kill never reaches.
func Setup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

func (p *Proc) attach()  { _ = p.plat }
func (p *Proc) release() {}
func (p *Proc) killJob() {}

// killTree kills the child's process group, then the child itself.
func killTree(cmd *exec.Cmd) {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
		return
	}
	_ = cmd.Process.Kill()
}

// killLeftovers ends what the child left behind in its process group. It must
// run while the child is exited but NOT yet reaped: the zombie leader keeps the
// group id reserved, so the kill can only reach the child's own group (after
// the reap the pid, and so the group id, could be reused).
func killLeftovers(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
