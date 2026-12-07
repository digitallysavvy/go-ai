//go:build !unix

package local

// No process groups here: the group-kill cells of this package are Unix only.
func r116pidAlive(pid int) bool { return false }
func r116pidKill(pid int)       {}
