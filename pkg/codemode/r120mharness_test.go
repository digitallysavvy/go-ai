package codemode

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/third_party/qjs"
)

// r120mharnessErrGoexit is an error whose own text method ends the goroutine
// that asks it (classifySandboxFailure asks every failure for its text).
type r120mharnessErrGoexit struct{}

func (r120mharnessErrGoexit) Error() string { runtime.Goexit(); return "" }

// Round 120: the sandbox goroutine is rooted in the guard. A drive that ends the
// goroutine (runtime.Goexit: a host callback calling t.Fatal) or panics is the
// invocation's error. Before round 120 the deferred send of the outcome ran for a
// Goexit with the zero outcome in hand: an empty result that looked like success.
func TestR120mharnessSandboxGoroutineFaultIsAnError(t *testing.T) {
	faults := map[string]struct {
		do   func() error
		want string
	}{
		"panic":             {func() error { panic("r120 drive boom") }, "r120 drive boom"},
		"goexit":            {func() error { runtime.Goexit(); return nil }, "ended its goroutine"},
		"panic-nil":         {func() error { panic(nil) }, ""},
		"goexit-in-error":   {func() error { return r120mharnessErrGoexit{} }, "ended its goroutine"},
		"goexit-in-wrapped": {func() error { return errors.Join(errors.New("a"), r120mharnessErrGoexit{}) }, "ended its goroutine"},
	}
	policy, err := resolveExecutionPolicy(&ExecutionPolicy{TimeoutMs: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	for name, f := range faults {
		t.Run(name, func(t *testing.T) {
			snap := gosnap.Take()
			result, undefined, interrupted, err := runInSandbox(context.Background(), policy, func(*qjs.Context) (string, bool, bool, error) {
				return "", false, false, f.do()
			})
			if err == nil {
				t.Fatalf("a faulted sandbox goroutine looked successful: result=%q undefined=%v interrupted=%v", result, undefined, interrupted)
			}
			if !strings.Contains(err.Error(), f.want) {
				t.Fatalf("err = %v, want it to contain %q", err, f.want)
			}
			snap.Settled(t)
		})
	}
}
