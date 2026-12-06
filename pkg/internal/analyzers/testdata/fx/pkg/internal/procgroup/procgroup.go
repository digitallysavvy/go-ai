// Package procgroup is a stub of pkg/internal/procgroup (branch oct27-r120-procgroup).
package procgroup

import (
	"context"
	"os/exec"
	"time"
)

type Proc struct{ cmd *exec.Cmd }

func Start(cmd *exec.Cmd) (*Proc, error)                                { return &Proc{cmd}, cmd.Start() }
func New(cmd *exec.Cmd) *Proc                                           { return &Proc{cmd} }
func Setup(cmd *exec.Cmd)                                               {}
func Run(ctx context.Context, cmd *exec.Cmd, grace time.Duration) error { return cmd.Run() }
