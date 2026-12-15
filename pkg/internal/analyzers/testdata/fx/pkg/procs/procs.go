// Package procs holds the procstart fixtures.
package procs

import (
	"context"
	"os/exec"
	. "os/exec"

	"example.com/fx/pkg/internal/procgroup"
)

// grouped: the command flows into procgroup.Start through a helper.
func Grouped(ctx context.Context) error {
	cmd := build("ls")
	p, err := procgroup.Start(cmd)
	_ = p
	return err
}

func build(name string) *exec.Cmd { return exec.Command(name) }

// grouped through Run.
func RunIt(ctx context.Context) error {
	return procgroup.Run(ctx, exec.CommandContext(ctx, "ls"), 0)
}

// not grouped: plain Run.
func Plain() error {
	return exec.Command("ls").Run() // want procstart "does not reach"
}

// spellings: dot import, method value, new, var.
func Spellings() {
	_ = Command("a") // want procstart "does not reach"
	mk := exec.Command
	_ = mk("b")       // want procstart "does not reach"
	_ = new(exec.Cmd) // want procstart "does not reach"
	var c exec.Cmd    // want procstart "does not reach"
	_ = c
}

// listed: a row (na) in tables/procstart.tsv.
func Listed() { _ = exec.Command("c").Run() }
