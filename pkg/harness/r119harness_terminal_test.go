package harness

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Class "a faulted run publishes a clean end" (round 119): a fault of the
// adapter's control (Done / Err) after the last real event is reported on the
// stream; a fault of the sandbox setup is the error of every waiter, and a late
// operation retries instead of finding the gate done.
func TestR119harnessDriverControlFaultIsNeverACleanEnd(t *testing.T) {
	for _, target := range []string{"Done", "Err"} {
		for _, f := range r118dFaults {
			t.Run(target+"/"+f.name, func(t *testing.T) {
				mock := newScriptedHarness(
					func(emit func(StreamPart)) {
						emit(&StreamStartPart{})
						emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
						emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
					}, nil)
				ms := mock.session.(*mockSession)
				inner := ms.doPromptTurn
				tgt, do := target, f.do
				ms.doPromptTurn = func(ctx context.Context, o PromptTurnOptions) (PromptControl, error) {
					c, err := inner(ctx, o)
					if err != nil {
						return nil, err
					}
					return r118faultControl{PromptControl: c, target: tgt, do: do}, nil
				}
				out := runPrompt(context.Background(), runPromptInput{Harness: mock.harness, Session: mock.session, Prompt: TextPrompt("go"), SandboxSession: testSandbox()})
				sawError := make(chan bool, 1)
				go func() {
					stream := out.Result.Stream()
					bad := false
					for {
						_, err := stream.Next()
						if err != nil {
							bad = !errors.Is(err, io.EOF)
							break
						}
					}
					testwait.Recv(t, out.Done)
					sawError <- bad
				}()
				select {
				case bad := <-sawError:
					if !bad && out.Result.Err() == nil {
						t.Fatalf("a run whose control faulted (%s) ended cleanly", target)
					}
				case <-time.After(30 * time.Second): // failure net only
					t.Fatal("HANG")
				}
			})
		}
	}
}

func TestR119harnessSandboxSetupFaultIsNeverCleanForWaitingOrLateOperations(t *testing.T) {
	for _, f := range r118dFaults {
		t.Run(f.name, func(t *testing.T) {
			calls := 0
			release := make(chan struct{})
			var mu sync.Mutex
			g := &sandboxSetupGate{setup: func(context.Context) error {
				mu.Lock()
				calls++
				n := calls
				mu.Unlock()
				if n == 1 {
					testwait.Recv(t, release)
					f.do()
				}
				return nil
			}}
			errs := make(chan error, 1)
			go func() { errs <- g.ensure(context.Background()) }() // the waiting operation
			for {
				g.mu.Lock()
				started := g.inflight != nil
				g.mu.Unlock()
				if started {
					break
				}
				runtime.Gosched()
			}
			close(release)
			if err := <-errs; err == nil {
				t.Fatal("the waiting operation saw the faulted setup as success")
			}
			g.mu.Lock()
			done := g.done
			g.mu.Unlock()
			if done {
				t.Fatal("the gate is done after a faulted setup")
			}
			if err := g.ensure(context.Background()); err != nil { // late operation retries
				t.Fatalf("the retry failed: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			if calls != 2 {
				t.Fatalf("setup ran %d times, want 2", calls)
			}
		})
	}
}

type r119badError struct{ do func() }

func (e r119badError) Error() string { e.do(); return "bad" }

// The host tool's step runs more caller code than Execute: the error value it
// returned is printed (its Error method is the caller's), and a fault there is
// the tool's failure, not the end of the process or a hang (round 119).
func TestR119harnessHostToolErrorValueFaults(t *testing.T) {
	obj := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	for _, f := range r118dFaults {
		t.Run(f.name, func(t *testing.T) {
			r118dRun(t, "Error/"+f.name, types.Tool{Name: "lookup", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return nil, r119badError{f.do}
			}}, Callbacks{})
		})
	}
}
