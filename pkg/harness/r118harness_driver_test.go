package harness

import (
	"context"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 harness: the turn driver (runPrompt) runs caller code on goroutines
// the SDK started: a host tool's Execute and ToModelOutput, the agent's
// lifecycle callbacks. A panic or runtime.Goexit (t.Fatal) in any of them must
// end the turn (or be logged) instead of hanging the caller's stream.

type r118dFault struct {
	name string
	do   func()
}

var r118dFaults = []r118dFault{
	{"panic", func() { panic("r118 driver fault") }},
	{"goexit", func() { runtime.Goexit() }},
}

func r118dRun(t *testing.T, name string, tool types.Tool, cb Callbacks) {
	t.Helper()
	snap := gosnap.Take()
	tools := map[string]types.Tool{"lookup": tool}
	mock := newScriptedHarness(
		func(emit func(StreamPart)) {
			emit(&StreamStartPart{})
			emit(&ToolCallPart{ToolCallID: "c1", ToolName: "lookup", Input: `{}`})
		},
		func(sub ToolResultSubmission, emit func(StreamPart)) {
			emit(&ToolResultPart{ToolCallID: sub.ToolCallID, ToolName: "lookup", IsError: sub.IsError, Result: sub.Output})
			emit(&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop}, Usage: stringUsage(1, 1)})
			emit(&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop}, TotalUsage: stringUsage(1, 1)})
		},
	)
	out := runPrompt(context.Background(), runPromptInput{
		Harness: mock.harness, Session: mock.session,
		Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools,
		SandboxSession: testSandbox(), Callbacks: cb,
	})
	finished := make(chan struct{})
	go func() {
		stream := out.Result.Stream()
		for {
			if _, err := stream.Next(); err != nil {
				break
			}
		}
		testwait.Recv(t, out.Done)
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(30 * time.Second): // failure net only
		t.Fatalf("%s: HANG: the stream / driver never ended", name)
	}
	snap.Settled(t)
}

func TestR118harnessDriverCallerFunctions(t *testing.T) {
	obj := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	ok := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "x", nil
	}
	for _, f := range r118dFaults {
		f := f
		t.Run("Execute/"+f.name, func(t *testing.T) {
			r118dRun(t, "Execute/"+f.name, types.Tool{Name: "lookup", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				f.do()
				return nil, nil
			}}, Callbacks{})
		})
		t.Run("ToModelOutput/"+f.name, func(t *testing.T) {
			r118dRun(t, "ToModelOutput/"+f.name, types.Tool{Name: "lookup", Parameters: obj, Execute: ok,
				ToModelOutput: func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) {
					f.do()
					return nil, nil
				}}, Callbacks{})
		})
		var once sync.Once
		for cbName, mk := range map[string]func() Callbacks{
			"OnStart":     func() Callbacks { return Callbacks{OnStart: func(context.Context, ai.OnStartEvent) { once.Do(f.do) }} },
			"OnStepStart": func() Callbacks { return Callbacks{OnStepStart: func(context.Context, ai.OnStepStartEvent) { f.do() }} },
			"OnToolExecutionStart": func() Callbacks {
				return Callbacks{OnToolExecutionStart: func(context.Context, ai.OnToolCallStartEvent) { f.do() }}
			},
			"OnToolExecutionEnd": func() Callbacks {
				return Callbacks{OnToolExecutionEnd: func(context.Context, ai.OnToolCallFinishEvent) { f.do() }}
			},
			"OnStepEnd": func() Callbacks { return Callbacks{OnStepEnd: func(context.Context, ai.OnStepFinishEvent) { f.do() }} },
			"OnEnd":     func() Callbacks { return Callbacks{OnEnd: func(context.Context, ai.OnFinishEvent) { f.do() }} },
		} {
			cbName, mk := cbName, mk
			t.Run(cbName+"/"+f.name, func(t *testing.T) {
				r118dRun(t, cbName+"/"+f.name, types.Tool{Name: "lookup", Parameters: obj, Execute: ok}, mk())
			})
		}
	}
	_ = provider.ChunkTypeToolResult
}
