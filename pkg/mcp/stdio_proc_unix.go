//go:build unix

package mcp

import (
	"errors"
	"os/exec"
	"syscall"
)

// setStdioProcessGroup puts the child in its own process group, so Close can
// end the whole tree (a server started through `npx` or a shell wrapper keeps
// running in a grandchild that Process.Kill never reaches).
func setStdioProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killStdioProcessTree kills the child's process group, then the child itself.
func killStdioProcessTree(cmd *exec.Cmd) {
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		_ = cmd.Process.Kill()
		return
	}
	_ = cmd.Process.Kill()
}

// killStdioProcessGroupLeftovers ends what the child left behind in its process
// group. It must run while the child is exited but NOT yet reaped: the zombie
// leader keeps the group id reserved, so the kill can only reach the child's own
// group (after the reap the pid, and so the group id, could be reused).
func killStdioProcessGroupLeftovers(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
