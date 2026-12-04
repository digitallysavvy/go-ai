package harnessutil

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r117crCap struct {
	providerutils.SandboxSession
	mu   *sync.Mutex
	logs *[]string
	err  string
}

func (r r117crCap) Run(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxRunResult, error) {
	opts.Command = strings.ReplaceAll(opts.Command, ") >/dev/null 2>&1 && probe_status=0", ") >/dev/null 2>>"+r.err+".$$ && probe_status=0")
	res, err := r.SandboxSession.Run(ctx, opts)
	if res.ExitCode != 0 {
		r.mu.Lock()
		*r.logs = append(*r.logs, fmt.Sprintf("exit %d stderr=%q", res.ExitCode, res.Stderr))
		r.mu.Unlock()
	}
	return res, err
}

func TestR117crdump(t *testing.T) {
	if os.Getenv("R117_DUMP") == "" {
		t.Skip()
	}
	r116revguardEach(t, func(t *testing.T, ts r115guardTools, e *r115guardEnv) {
		var mu sync.Mutex
		var logs []string
		errf := t.TempDir() + "/err"
		sb := r117crCap{SandboxSession: e.sb, mu: &mu, logs: &logs, err: errf}
		for round := 0; round < 120; round++ {
			dir := fmt.Sprintf("x%d", round)
			var wg sync.WaitGroup
			for _, n := range []string{"a", "b"} {
				n := n
				wg.Add(1)
				go func() {
					defer wg.Done()
					err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: sb, WorkDir: e.f.work, Path: e.f.p(dir + "/a/" + n), Content: n, WriteProtectedPaths: r113symlinkEntries}, false)
					if err != nil {
						mu.Lock()
						logs = append(logs, "ERR "+err.Error())
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
		}
		for _, l := range logs {
			t.Log(l)
		}
		m, _ := filepath.Glob(errf + ".*")
		for _, f := range m {
			b, _ := os.ReadFile(f)
			if len(b) > 0 {
				t.Logf("probe stderr %s:\n%s", f, b)
			}
		}
	})
}
