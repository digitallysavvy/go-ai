//go:build !unix && !windows

package procgroup

import "os/exec"

type platformState struct{}

// Setup: no process groups on this platform.
func Setup(*exec.Cmd) {}

func (p *Proc) attach()  { _ = p.plat }
func (p *Proc) release() {}
func (p *Proc) killJob() {}

func killTree(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

// sigchldIgnoredNow: no SIGCHLD here.
func sigchldIgnoredNow() bool { return false }

// killLeftovers: no process groups here; nothing to do.
func killLeftovers(*exec.Cmd) {}

// waitExitUnreaped: no way to wait for the exit without reaping here.
func waitExitUnreaped(int) bool { return false }
