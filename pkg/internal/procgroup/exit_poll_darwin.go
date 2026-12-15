//go:build darwin

package procgroup

import (
	"time"

	"golang.org/x/sys/unix"
)

// sZOMB is darwin's p_stat value of a zombie (<sys/proc.h> SZOMB).
const sZOMB = 5

// procStat returns the p_stat of pid, or ok false when it cannot be read.
var procStat = func(pid int) (stat int8, ok bool) {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || kp == nil || int(kp.Proc.P_pid) != pid {
		return 0, false
	}
	return kp.Proc.P_stat, true
}

// pollExitUnreaped waits for the child pid to become a zombie by polling its
// state (sysctl kern.proc.pid), without reaping it, when kqueue failed. Only
// this package reaps the child, so until then the pid is the child's. It
// reports false (the caller then uses only the os.Process handle) when the
// state cannot be read or when SIGCHLD is ignored (no zombie would be left).
func pollExitUnreaped(pid int) bool {
	delay := time.Millisecond
	for {
		if sigchldIgnored() {
			return false
		}
		stat, ok := procStat(pid)
		if !ok {
			return false
		}
		if stat == sZOMB {
			return true
		}
		time.Sleep(delay)
		if delay < 50*time.Millisecond {
			delay *= 2
		}
	}
}
