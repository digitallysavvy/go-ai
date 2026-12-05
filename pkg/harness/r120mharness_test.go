package harness

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 120 (typed scan key suspendCurrentTurn): the adapter's DoSuspendTurn runs
// on a driver goroutine no caller can recover. A panic was already the call's
// error; a runtime.Goexit (t.Fatal in a test adapter) left call.done open for
// good (every waiter on the memoized suspension blocked). Both are the call's
// error now, and a second suspend of the same turn reads the same error.
func TestR120mharnessSuspendFaultIsTheCallsError(t *testing.T) {
	for name, want := range map[string]string{
		"panic":  "panicked while suspending the turn: r120 suspend boom",
		"goexit": "ended its goroutine (runtime.Goexit) while suspending the turn",
	} {
		t.Run(name, func(t *testing.T) {
			finish := make(chan struct{})
			var once sync.Once
			mock := newMockHarness(mockHarnessOptions{
				script: func(func(string, interface{})) []StreamPart {
					return []StreamPart{&StreamStartPart{}, &TextDeltaPart{ID: "t", Delta: "partial"}}
				},
				promptDone: func() <-chan struct{} {
					select {
					case <-finish:
						return nil
					default:
						return finish
					}
				},
				doSuspendTurn: func(context.Context) (*ContinueTurnState, error) {
					once.Do(func() { close(finish) })
					if name == "panic" {
						panic("r120 suspend boom")
					}
					runtime.Goexit()
					return nil, nil
				},
			})
			a, session := newTestAgent(t, mock, map[string]types.Tool{}, Callbacks{}, nil)
			res, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session}})
			if err != nil {
				t.Fatal(err)
			}
			_, serr := session.SuspendTurn(context.Background())
			if serr == nil || !strings.Contains(serr.Error(), want) {
				t.Fatalf("SuspendTurn error = %v, want one containing %q", serr, want)
			}
			stream := res.Stream()
			for {
				if _, nerr := stream.Next(); nerr != nil {
					break
				}
			}
		})
	}
}

// faultError keeps the wording the harness tests and docs quote: no "without
// returning" on the Goexit form (the guard's own text has it).
func TestR120mharnessFaultErrorWording(t *testing.T) {
	cases := []struct {
		f    *guard.Fault
		want string
	}{
		{&guard.Fault{Kind: guard.Panic, Text: "boom"}, "x panicked: boom"},
		{&guard.Fault{Kind: guard.Goexit}, "x ended its goroutine (runtime.Goexit)"},
	}
	for _, c := range cases {
		if got := faultError("x", c.f).Error(); got != c.want {
			t.Errorf("faultError = %q, want %q", got, c.want)
		}
	}
	cancel := &guard.Fault{What: "x", Kind: guard.Canceled, Err: context.Canceled}
	if got := faultError("x", cancel); !errors.Is(got, context.Canceled) {
		t.Errorf("a canceled fault must keep its cause: %v", got)
	}
}
