//go:build unix

package subscription

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

const r120pgBound = 15 * time.Second

// r120pgFlood writes more than MaxBuffer bytes to stdout.
const r120pgFlood = "head -c 2000000 /dev/zero | tr '\\0' x"

// r120pgOverflow puts the flood in front of the script's final wait (a script
// that does not wait gets one), so the pids are recorded before the output
// limit is hit.
func r120pgOverflow(script string) string {
	base := strings.TrimSuffix(script, "wait")
	if base == script {
		base += "; "
	}
	return base + r120pgFlood + "; wait"
}

// Contract (P1 / P3): a command run by RunCapped / ExecFile / ExecFileInput is
// stopped whole when ctx ends (cancel or deadline) or when it writes more than
// MaxBuffer: no process of its group is alive after the call returned, and the
// call returns promptly even when a process outside the group holds the pipes.
func TestR120SubscriptionRunnersStopTheWholeGroup(t *testing.T) {
	runners := map[string]func(ctx context.Context, script string) error{
		"RunCapped": func(ctx context.Context, script string) error {
			_, err := RunCapped(ctx, func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", script) })
			return err
		},
		"ExecFile": func(ctx context.Context, script string) error {
			_, err := ExecFile(ctx, "sh", []string{"-c", script}, nil)
			return err
		},
		"ExecFileInput": func(ctx context.Context, script string) error {
			return ExecFileInput(ctx, "sh", []string{"-c", script}, "", nil)
		},
	}
	for name, run := range runners {
		for _, sh := range proctest.Shapes() {
			for _, reason := range []string{"cancel", "deadline", "overflow"} {
				if reason == "overflow" && name == "ExecFileInput" {
					continue // stdout is not captured there
				}
				t.Run(name+"/"+sh.Name+"/"+reason, func(t *testing.T) {
					dir := t.TempDir()
					proctest.Cleanup(t, dir)
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					script := sh.Script(dir)
					switch reason {
					case "deadline":
						var c2 context.CancelFunc
						ctx, c2 = context.WithTimeout(ctx, 2*time.Second)
						defer c2()
					case "overflow":
						script = r120pgOverflow(script)
					}
					done := make(chan error, 1)
					go func() { done <- run(ctx, script) }()
					sh.WaitStarted(t, dir)
					if reason == "cancel" {
						cancel()
					}
					select {
					case <-done:
					case <-time.After(r120pgBound):
						t.Fatal("the call did not return after the stop")
					}
					sh.Expect(t, dir)
				})
			}
		}
	}
}
