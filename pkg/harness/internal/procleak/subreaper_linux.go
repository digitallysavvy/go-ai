//go:build linux

package procleak

import "syscall"

// becomeSubreaper makes orphaned descendants reparent to this process rather
// than to init, so a grandchild whose parent exited is still found.
func becomeSubreaper() {
	const prSetChildSubreaper = 36
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0)
}
