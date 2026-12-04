//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package mcp

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitStdioExitUnreaped blocks until the child pid has exited WITHOUT reaping
// it (kqueue EVFILT_PROC NOTE_EXIT; wait4 has no WNOWAIT here) and reports
// whether it did. A registration that fails with ESRCH means the process is
// already gone; only this transport reaps it, so it is an unreaped zombie.
func waitStdioExitUnreaped(pid int) bool {
	kq, err := unix.Kqueue()
	if err != nil {
		return false
	}
	defer func() { _ = unix.Close(kq) }()
	// SetKevent, not a struct literal: Ident is uint32 on the 32-bit BSDs.
	change := make([]unix.Kevent_t, 1)
	unix.SetKevent(&change[0], pid, unix.EVFILT_PROC, unix.EV_ADD|unix.EV_ONESHOT)
	change[0].Fflags = unix.NOTE_EXIT
	out := make([]unix.Kevent_t, 1)
	for {
		n, err := unix.Kevent(kq, change, out, nil)
		if err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			return errors.Is(err, syscall.ESRCH)
		}
		if n == 0 {
			continue
		}
		if out[0].Flags&unix.EV_ERROR != 0 {
			return syscall.Errno(out[0].Data) == syscall.ESRCH
		}
		return out[0].Fflags&unix.NOTE_EXIT != 0
	}
}
