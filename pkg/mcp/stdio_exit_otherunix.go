//go:build unix && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package mcp

// waitStdioExitUnreaped: no way to wait for the exit without reaping on this
// platform; the leftovers of a child that exited by itself are then not killed.
func waitStdioExitUnreaped(int) bool { return false }
