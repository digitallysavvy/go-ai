//go:build unix

package subscription

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

func ttyHelper(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "helper.sh")
	if err := os.WriteFile(p, []byte(proctest.CredentialHelper), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

// Contract (terminal): the runners of the credential helpers start commands
// without a controlling terminal: /dev/tty fails at once, and a helper that
// would prompt there fails with its own message instead of hanging.
func TestR120SubscriptionRunnersHaveNoControllingTerminal(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	t.Run("RunCapped", func(t *testing.T) {
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			return RunCapped(ctx, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", script) })
		})
	})
	t.Run("ExecFile", func(t *testing.T) {
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			return ExecFile(ctx, "sh", []string{"-c", script}, nil)
		})
	})
	t.Run("ExecFileInput", func(t *testing.T) {
		// the error of the runner carries stderr: the cell prints there and fails
		proctest.RunTTYCells(t, func(ctx context.Context, script string) (string, error) {
			err := ExecFileInput(ctx, "sh", []string{"-c", "{ " + script + "\n} >&2; exit 1"}, "in", nil)
			if err == nil {
				return "", nil
			}
			if ctx.Err() != nil {
				return "", err
			}
			// the shell's own complaint about /dev/tty comes first: the cell's line is the last
			lines := strings.Split(strings.TrimSpace(err.Error()), "\n")
			return lines[len(lines)-1], nil
		})
	})
}

func TestR120SubscriptionCredentialHelperFailsFast(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	helper := ttyHelper(t)
	ctx, cancel := context.WithTimeout(context.Background(), proctest.TTYNet)
	defer cancel()
	if out, err := ExecFile(ctx, helper, nil, nil); err == nil || out != "" || ctx.Err() != nil {
		t.Fatalf("ExecFile: out=%q err=%v ctx=%v, want a prompt failure (exit status 1)", out, err, ctx.Err())
	}
	err := ExecFileInput(ctx, helper, nil, "", nil)
	if err == nil || !strings.Contains(err.Error(), "helper: no tty") || ctx.Err() != nil {
		t.Fatalf("ExecFileInput: err=%v ctx=%v, want the helper's own message", err, ctx.Err())
	}
}
