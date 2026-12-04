//go:build windows

package mcp

import (
	"os/exec"
	"strconv"
)

func setStdioProcessGroup(*exec.Cmd) {}

// killStdioProcessTree ends the child and its descendants with the system's
// taskkill /T (the standard library has no job-object API; adding one needs
// golang.org/x/sys/windows), then kills the child itself. Best effort: when
// taskkill is unavailable only the direct child is killed.
func killStdioProcessTree(cmd *exec.Cmd) {
	_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	_ = cmd.Process.Kill()
}

// killStdioProcessGroupLeftovers: no process groups here; nothing to do.
func killStdioProcessGroupLeftovers(*exec.Cmd) {}

// waitStdioExitUnreaped: no way to wait for the exit without reaping here.
func waitStdioExitUnreaped(int) bool { return false }
