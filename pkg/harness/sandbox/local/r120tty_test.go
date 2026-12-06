//go:build unix

package local

import (
	"context"
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// Contract (terminal): a command of the local sandbox has no controlling
// terminal; /dev/tty fails at once (it does not stop the command).
func TestR120LocalHasNoControllingTerminal(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	t.Run("Run", func(t *testing.T) {
		s := r116lNew(t)
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			res, err := s.Run(ctx, providerutils.SandboxProcessOptions{Command: script})
			return res.Stdout, err
		})
	})
	t.Run("Spawn", func(t *testing.T) {
		s := r116lNew(t)
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			p, err := s.Spawn(ctx, providerutils.SandboxProcessOptions{Command: script})
			if err != nil {
				return "", err
			}
			out, _ := io.ReadAll(p.Stdout())
			_, err = p.Wait()
			return string(out), err
		})
	})
}
