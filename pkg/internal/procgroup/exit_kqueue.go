//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package procgroup

import (
	"errors"
	"syscall"

	"golang.org/x/sys/unix"
)

// waitExitUnreaped blocks until the child pid has exited WITHOUT reaping
// it (kqueue EVFILT_PROC NOTE_EXIT; wait4 has no WNOWAIT here) and reports
// whether it did. A registration that fails with ESRCH means the process is
// already gone; only this transport reaps it, so it is an unreaped zombie.
// When kqueue itself fails, the exit is awaited by polling the process state
// where the platform allows it (pollExitUnreaped; kill-audit-2 L-2).
func waitExitUnreaped(pid int) bool {
	if exited, ok := kqueueExitUnreaped(pid); ok {
		return exited
	}
	return pollExitUnreaped(pid)
}

// kqueueExitUnreaped is the kqueue wait; ok is false when kqueue could not
// give an answer (no kqueue, or an error other than ESRCH).
func kqueueExitUnreaped(pid int) (exited, ok bool) {
	kq, err := unix.Kqueue()
	if err != nil {
		return false, false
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
			if errors.Is(err, syscall.ESRCH) {
				return true, true
			}
			return false, false
		}
		if n == 0 {
			continue
		}
		if out[0].Flags&unix.EV_ERROR != 0 {
			if syscall.Errno(out[0].Data) == syscall.ESRCH {
				return true, true
			}
			return false, false
		}
		return out[0].Fflags&unix.NOTE_EXIT != 0, true
	}
}
