//go:build !unix && !windows

package mcp

import "os/exec"

func setStdioProcessGroup(*exec.Cmd) {}

func killStdioProcessTree(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

// killStdioProcessGroupLeftovers: no process groups here; nothing to do.
func killStdioProcessGroupLeftovers(*exec.Cmd) {}

// waitStdioExitUnreaped: no way to wait for the exit without reaping here.
func waitStdioExitUnreaped(int) bool { return false }
