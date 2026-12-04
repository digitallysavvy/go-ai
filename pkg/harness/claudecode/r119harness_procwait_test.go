package claudecode

import (
	"runtime"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r119waitProc struct {
	providerutils.SandboxProcess
	do func()
}

func (p r119waitProc) Wait() (providerutils.SandboxProcessResult, error) {
	p.do()
	return providerutils.SandboxProcessResult{}, nil
}
func (p r119waitProc) Kill() error { return nil }

// Round 119 (typed scan): the process is the caller's; a Wait that panics or
// ends its goroutine must not end the process or hang the teardown.
func TestR119harnessProcWaitFaultsClaudecode(t *testing.T) {
	for name, do := range map[string]func(){"panic": func() { panic("r119") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { defer close(done); waitForProcOrTimeout(r119waitProc{do: do}, time.Minute) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatal("HANG")
			}
		})
	}
}
