//go:build windows

package procgroup

import (
	"os/exec"

	"golang.org/x/sys/windows"
)

// platformState is the job object the child was assigned to.
type platformState struct {
	job windows.Handle
}

// Setup: nothing before Start; the job object is assigned right after it.
func Setup(*exec.Cmd) {}

// attach puts the started child in a job object of its own, so a stop can end
// its descendants by the job handle (never by a pid, so a reused pid cannot be
// hit). The assignment happens after the child started: a grandchild it
// created before that escapes the job. Best effort: without a job only the
// child itself is killed.
func (p *Proc) attach() {
	if p.cmd.Process == nil {
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	p.plat.job = job
}

// killJob ends every process of the job. The caller holds p.mu and the child
// is not reaped.
func (p *Proc) killJob() {
	if p.plat.job != 0 {
		_ = windows.TerminateJobObject(p.plat.job, 1)
	}
}

// release closes the job handle once the child is reaped (the processes left
// in the job keep running; they can no longer be targeted). The caller holds
// p.mu.
func (p *Proc) release() {
	if p.plat.job != 0 {
		_ = windows.CloseHandle(p.plat.job)
		p.plat.job = 0
	}
}

func killTree(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

// sigchldIgnoredNow: no SIGCHLD here.
func sigchldIgnoredNow() bool { return false }

// killLeftovers: the job handle is the only way to reach them; nothing to do.
func killLeftovers(*exec.Cmd) {}

// waitExitUnreaped: no way to wait for the exit without reaping here.
func waitExitUnreaped(int) bool { return false }
