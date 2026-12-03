//go:build !unix && !windows

package mcp

import "os/exec"

func setStdioProcessGroup(*exec.Cmd) {}

func killStdioProcessTree(cmd *exec.Cmd) { _ = cmd.Process.Kill() }
