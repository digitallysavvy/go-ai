//go:build unix

package adversarial_test

import (
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup/proctest"
)

// r120pgDirEnv names the directory of the script the model defect starts; when
// it is unset the entry does nothing, so the other tests that run every
// selftest entry are not affected.
const r120pgDirEnv = "R120_PG_DIR"

func init() {
	adversarial.Register(adversarial.Entry{
		// A call that starts a process of its own and then blocks: the runner
		// stops the child process, and what the child started must not outlive it.
		Name: "selftest/r120spawn.Hang", Kinds: []string{"cyclic-map"},
		Call: func(v any) (any, error) {
			dir := os.Getenv(r120pgDirEnv)
			if dir == "" {
				return nil, nil
			}
			shapes := proctest.Shapes()
			cmd := exec.Command("sh", "-c", shapes[0].Script(dir))
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			<-make(chan struct{})
			return nil, nil
		},
	})
}

// Contract (P1 / P3): the child process of Run is stopped with its whole
// process group, whether the overall limit ends it or the child ends by itself
// (the hang net) and leaves a process of the call behind.
func TestR120RunStopsTheWholeGroupOfTheChild(t *testing.T) {
	shape := proctest.Shapes()[0]
	for name, opts := range map[string]adversarial.RunOptions{
		"overall-limit": {PerKind: 20 * time.Second, WallNet: 40 * time.Second, Overall: 3 * time.Second},
		"child-exits":   {PerKind: 3 * time.Second, WallNet: 3 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			proctest.Cleanup(t, dir)
			t.Setenv(r120pgDirEnv, dir)
			e, _ := adversarial.Lookup("selftest/r120spawn.Hang")
			_, _ = adversarial.Run(e, opts) // the report / error is not the subject
			shape.Expect(t, dir)
		})
	}
}
