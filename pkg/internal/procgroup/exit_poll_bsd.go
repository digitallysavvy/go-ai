//go:build freebsd || openbsd || netbsd || dragonfly

package procgroup

// pollExitUnreaped: no state poll here; when kqueue fails the caller uses
// only the os.Process handle (FreeBSD, NetBSD and DragonFly order that
// handle against the reap with wait6; OpenBSD does not).
func pollExitUnreaped(int) bool { return false }
