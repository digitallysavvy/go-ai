package agent

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepError > should call onStepError when a generate step fails
func TestTSPortCore23AgentOnStepErrorGenerate(t *testing.T) {
	providerErr := errors.New("provider failure")
	var mu sync.Mutex
	var starts []ai.OnStepStartEvent
	var stepErrors []ai.OnStepErrorEvent
	var stepEnds int
	zero := 0
	a := NewToolLoopAgent(AgentConfig{
		Model: &functionalAgentLanguageModel{doGenerate: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return nil, providerErr
		}},
		MaxRetries:       &zero,
		OnStepStartEvent: func(_ context.Context, e ai.OnStepStartEvent) { mu.Lock(); starts = append(starts, e); mu.Unlock() },
		OnStepError: func(_ context.Context, e ai.OnStepErrorEvent) {
			mu.Lock()
			stepErrors = append(stepErrors, e)
			mu.Unlock()
		},
		OnStepEndEvent: func(context.Context, ai.OnStepFinishEvent) { mu.Lock(); stepEnds++; mu.Unlock() },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := a.Generate(ctx, AgentGenerateOptions{Prompt: "Hello, world!"})
	// TS rejects.toBe(providerError) (identity); Go errors.Is (the error may be wrapped).
	if !errors.Is(err, providerErr) {
		t.Fatalf("err = %v, want the provider error", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if stepEnds != 0 {
		t.Fatalf("onStepEnd calls = %d, want 0", stepEnds)
	}
	if len(stepErrors) != 1 || len(starts) == 0 {
		t.Fatalf("onStepError calls = %d, onStepStart calls = %d, want 1 and >= 1", len(stepErrors), len(starts))
	}
	// TS: called with {...onStepStart.mock.calls[0][0], error: providerError}.
	if !reflect.DeepEqual(stepErrors[0].OnStepStartEvent, starts[0]) {
		t.Fatalf("onStepError event start fields = %+v, want the onStepStart event %+v", stepErrors[0].OnStepStartEvent, starts[0])
	}
	if !errors.Is(stepErrors[0].Error, providerErr) {
		t.Fatalf("onStepError error = %v, want the provider error", stepErrors[0].Error)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onStepError > should call onStepError when a stream step ends without output
func TestTSPortCore23AgentOnStepErrorStreamNoOutput(t *testing.T) {
	var mu sync.Mutex
	var stepErrors []ai.OnStepErrorEvent
	var stepEnds int
	a := NewToolLoopAgent(AgentConfig{
		Model: &functionalAgentLanguageModel{doStream: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}), nil
		}},
		ErrorHandler: func(context.Context, error) {},
		OnStepError: func(_ context.Context, e ai.OnStepErrorEvent) {
			mu.Lock()
			stepErrors = append(stepErrors, e)
			mu.Unlock()
		},
		OnStepEndEvent: func(context.Context, ai.OnStepFinishEvent) { mu.Lock(); stepEnds++; mu.Unlock() },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := a.Stream(ctx, AgentStreamOptions{AgentGenerateOptions: AgentGenerateOptions{Prompt: "Hello, world!"}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Close() }()
	_ = res.ConsumeStream()
	if _, err := res.ReadAll(); err == nil {
		t.Fatal("result text succeeded, want an error")
	}
	mu.Lock()
	defer mu.Unlock()
	if stepEnds != 0 {
		t.Fatalf("onStepEnd calls = %d, want 0", stepEnds)
	}
	var noOutput *ai.NoOutputGeneratedError
	if len(stepErrors) != 1 || stepErrors[0].StepNumber != 0 || !errors.As(stepErrors[0].Error, &noOutput) {
		t.Fatalf("onStepError calls = %+v, want one with stepNumber 0 and NoOutputGeneratedError", stepErrors)
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onError > should not call onError for %s in generate()
func TestTSPortCore23AgentOnErrorNotCalledForAbortOrTimeoutGenerate(t *testing.T) {
	for _, setup := range []string{"an abort", "a timeout"} {
		t.Run(setup, func(t *testing.T) {
			var called int32
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			zero := 0
			a := NewToolLoopAgent(AgentConfig{
				Model: &functionalAgentLanguageModel{doGenerate: func(c context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
					if setup == "an abort" {
						cancel()
					}
					select {
					case <-c.Done():
						return nil, context.Cause(c)
					case <-time.After(20 * time.Second):
						return nil, errors.New("watchdog: model never saw the abort or timeout")
					}
				}},
				MaxRetries:   &zero,
				ErrorHandler: func(context.Context, error) { atomic.AddInt32(&called, 1) },
			})
			opts := AgentGenerateOptions{Prompt: "Hello, world!"}
			if setup == "a timeout" {
				total := 10 * time.Millisecond
				opts.Timeout = &ai.TimeoutConfig{Total: &total}
			}
			if _, err := a.Generate(ctx, opts); err == nil {
				t.Fatal("Generate succeeded, want an error")
			}
			if n := atomic.LoadInt32(&called); n != 0 {
				t.Fatalf("onError calls = %d, want 0", n)
			}
		})
	}
}

// TS: packages/ai/src/agent/tool-loop-agent.test.ts :: ToolLoopAgent > onAbort > should not call onAbort when generate() is aborted
func TestTSPortCore23AgentOnAbortNotCalledForGenerateAbort(t *testing.T) {
	var aborts, stepErrors int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	zero := 0
	a := NewToolLoopAgent(AgentConfig{
		Model: &functionalAgentLanguageModel{doGenerate: func(c context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
			cancel()
			select {
			case <-c.Done():
				return nil, context.Cause(c)
			case <-time.After(20 * time.Second):
				return nil, errors.New("watchdog: model never saw the abort")
			}
		}},
		MaxRetries:   &zero,
		AbortHandler: func(context.Context, []types.StepResult) { atomic.AddInt32(&aborts, 1) },
		OnStepError:  func(context.Context, ai.OnStepErrorEvent) { atomic.AddInt32(&stepErrors, 1) },
	})
	if _, err := a.Generate(ctx, AgentGenerateOptions{Prompt: "Hello, world!"}); err == nil {
		t.Fatal("Generate succeeded, want an error")
	}
	if n := atomic.LoadInt32(&aborts); n != 0 {
		t.Fatalf("onAbort calls = %d, want 0", n)
	}
	if n := atomic.LoadInt32(&stepErrors); n != 1 {
		t.Fatalf("onStepError calls = %d, want 1", n)
	}
}
