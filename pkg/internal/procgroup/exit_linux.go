//go:build linux

package procgroup

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitExitUnreaped blocks until the child pid has exited WITHOUT reaping
// it (waitid WNOWAIT) and reports whether it did.
func waitExitUnreaped(pid int) bool {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if err == nil {
			return true
		}
		if !errors.Is(err, syscall.EINTR) {
			return false
		}
	}
}
