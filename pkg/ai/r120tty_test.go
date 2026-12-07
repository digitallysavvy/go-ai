//go:build unix

package ai

import (
	"context"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// Contract (terminal): a command of the shell sandbox has no controlling
// terminal; /dev/tty fails at once (it does not stop the command).
func TestR120ShellSandboxHasNoControllingTerminal(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	t.Run("Run", func(t *testing.T) {
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			res, err := NewShellSandbox().Run(ctx, SandboxProcessOptions{Command: script})
			return res.Stdout, err
		})
	})
	t.Run("Spawn", func(t *testing.T) {
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			p, err := NewShellSandbox().Spawn(ctx, SandboxProcessOptions{Command: script})
			if err != nil {
				return "", err
			}
			out, _ := io.ReadAll(p.Stdout())
			_, err = p.Wait()
			return string(out), err
		})
	})
}
