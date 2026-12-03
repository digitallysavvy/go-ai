//go:build unix

package local

import "syscall"

func r116pidAlive(pid int) bool { return syscall.Kill(pid, 0) == nil }
func r116pidKill(pid int)       { _ = syscall.Kill(pid, syscall.SIGKILL) }
