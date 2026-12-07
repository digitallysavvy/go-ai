//go:build unix

package adversarial_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

const r120ttyDirEnv = "R120_TTY_DIR"

func init() {
	adversarial.Register(adversarial.Entry{
		// A call that runs the terminal cells in a command of its own: the
		// child of the runner has no controlling terminal, nor has what it starts.
		Name: "selftest/r120tty.Cells", Kinds: []string{"cyclic-map"},
		Call: func(v any) (any, error) {
			dir := os.Getenv(r120ttyDirEnv)
			if dir == "" {
				return nil, nil
			}
			for _, c := range proctest.TTYCells() {
				out, _ := exec.Command("sh", "-c", c.Script).Output()
				if err := os.WriteFile(filepath.Join(dir, c.Name), out, 0o600); err != nil {
					return nil, err
				}
			}
			return nil, nil
		},
	})
}

func TestR120RunChildHasNoControllingTerminal(t *testing.T) {
	if !proctest.EnterPTY(t) {
		return
	}
	dir := t.TempDir()
	t.Setenv(r120ttyDirEnv, dir)
	e, _ := adversarial.Lookup("selftest/r120tty.Cells")
	start := time.Now()
	_, _ = adversarial.Run(e, adversarial.RunOptions{PerKind: 20 * time.Second, WallNet: 40 * time.Second, Overall: proctest.TTYNet * 2})
	for _, c := range proctest.TTYCells() {
		b, err := os.ReadFile(filepath.Join(dir, c.Name))
		if err != nil || strings.TrimSpace(string(b)) != c.Want {
			t.Errorf("cell %s: out=%q err=%v, want %q (after %v)", c.Name, b, err, c.Want, time.Since(start).Round(time.Millisecond))
		}
	}
}
