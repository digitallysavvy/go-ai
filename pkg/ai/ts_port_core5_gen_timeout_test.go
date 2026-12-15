package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of generate-text.test.ts options.headers, providerOptions, reasoning,
// abortSignal and timeout cases. Go idiom: the AbortSignal the model or tool
// receives is the context.Context it is called with; "undefined signal" is a
// context without deadline whose Done channel never closes.

// tsp5CtxRecorder is a model that records the ctx of every DoGenerate call;
// answer picks the response of call n (default "Hello, world!").
type tsp5CtxRecorder struct {
	mu   sync.Mutex
	ctxs []context.Context
}

func (r *tsp5CtxRecorder) model(answer func(ctx context.Context, n int) (*types.GenerateResult, error)) provider.LanguageModel {
	return &testutil.MockLanguageModel{ModelName: "mock-model-id", ProviderName: "mock-provider", DoGenerateFunc: func(ctx context.Context, _ *provider.GenerateOptions) (*types.GenerateResult, error) {
		r.mu.Lock()
		r.ctxs = append(r.ctxs, ctx)
		n := len(r.ctxs) - 1
		r.mu.Unlock()
		if answer != nil {
			return answer(ctx, n)
		}
		return r87cgenResult(r87cgenText("Hello, world!")), nil
	}}
}

func (r *tsp5CtxRecorder) get() []context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]context.Context(nil), r.ctxs...)
}

func tsp5Dur(ms int) *time.Duration { d := time.Duration(ms) * time.Millisecond; return &d }

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.headers > should pass headers to model
func TestTSPortCore5_GenHeadersPassedToModel(t *testing.T) {
	var got map[string]string
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = o.Headers
			return r87cgenResult(r87cgenText("Hello, world!")), nil
		}),
		Prompt: "test-input", Headers: map[string]string{"custom-request-header": "request-header-value"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["custom-request-header"] != "request-header-value" || res.Text != "Hello, world!" {
		t.Fatalf("headers = %v, text = %q", got, res.Text)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.providerOptions > should pass provider options to model
func TestTSPortCore5_GenProviderOptionsPassedToModel(t *testing.T) {
	var got interface{}
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = o.ProviderOptions
			return r87cgenResult(r87cgenText("provider metadata test")), nil
		}),
		Prompt:          "test-input",
		ProviderOptions: map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}) || res.Text != "provider metadata test" {
		t.Fatalf("providerOptions = %#v, text = %q", got, res.Text)
	}
}

func TestTSPortCore5_GenReasoningPassedToModel(t *testing.T) {
	for name, level := range map[string]types.ReasoningLevel{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.reasoning > should pass reasoning to model doGenerate call
		"should pass reasoning to model doGenerate call": types.ReasoningHigh,
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.reasoning > should pass through provider-default
		"should pass through provider-default": types.ReasoningDefault,
	} {
		t.Run(name, func(t *testing.T) {
			var got *types.ReasoningLevel
			l := level
			_, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
					got = o.Reasoning
					return r87cgenResult(r87cgenText("test")), nil
				}),
				Prompt: "test-input", Reasoning: &l,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || *got != level {
				t.Errorf("reasoning %q: model got %v", level, got)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.abortSignal > should forward abort signal to tool execution
func TestTSPortCore5_GenAbortSignalForwardedToToolExecution(t *testing.T) {
	type key struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "caller"))
	defer cancel()
	var toolCtx context.Context
	var opts types.ToolExecutionOptions
	var in map[string]interface{}
	tool := r87cgenTool("tool1", func(i map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		in, opts = i, o
		return "tool result", nil
	}, "value")
	exec := tool.Execute
	tool.Execute = func(c context.Context, i map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
		toolCtx = c
		cancel() // TS aborts the controller while the call runs
		return exec(c, i, o)
	}
	_, err := GenerateText(ctx, GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return r87cgenToolCalls(r87cgenCall("call-1", "tool1", `{ "value": "value" }`)), nil
		}),
		Tools: []types.Tool{tool}, Prompt: "test-input", StopWhen: []StopCondition{IsStepCount(1)},
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if toolCtx == nil {
		t.Fatal("tool was not executed")
	}
	if toolCtx.Value(key{}) != "caller" || toolCtx.Err() == nil {
		t.Errorf("tool ctx does not follow the caller's: value %v err %v", toolCtx.Value(key{}), toolCtx.Err())
	}
	if !reflect.DeepEqual(in, map[string]interface{}{"value": "value"}) || opts.ToolCallID != "call-1" || len(opts.Messages) == 0 {
		t.Errorf("tool input %v options %+v", in, opts)
	}
}

func tsp5OnlyCtx(t *testing.T, rec *tsp5CtxRecorder) context.Context {
	t.Helper()
	ctxs := rec.get()
	if len(ctxs) != 1 {
		t.Fatalf("model calls = %d, want 1", len(ctxs))
	}
	return ctxs[0]
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should warn before the model responds when $warning.feature is configured
func TestTSPortCore5_GenTimeoutWarnsBeforeModelResponds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout *TimeoutConfig
		warning types.Warning
	}{
		{"timeout.firstChunkMs", &TimeoutConfig{FirstChunk: tsp5Dur(5000)}, types.Warning{Type: "unsupported", Feature: "timeout.firstChunkMs", Details: "The firstChunkMs timeout is only supported by streaming functions."}},
		{"timeout.chunkMs", &TimeoutConfig{PerChunk: tsp5Dur(5000)}, types.Warning{Type: "unsupported", Feature: "timeout.chunkMs", Details: "The chunkMs timeout is only supported by streaming functions."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			var mu sync.Mutex
			var logged []LogWarningsOptions
			started := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				_, err := GenerateText(context.Background(), GenerateTextOptions{
					Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
						close(started)
						<-release
						return r87cgenResult(r87cgenText("Hello, world!")), nil
					}),
					Prompt: "test-input", Timeout: tc.timeout,
					OnWarning: func(o LogWarningsOptions) { mu.Lock(); logged = append(logged, o); mu.Unlock() },
				})
				done <- err
			}()
			<-started
			mu.Lock()
			got := append([]LogWarningsOptions(nil), logged...)
			mu.Unlock()
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0].Warnings, []types.Warning{tc.warning}) || got[0].Provider != "mock-provider" || got[0].Model != "mock-model-id" {
				t.Fatalf("warnings logged before the model responded = %+v", got)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should warn about both streaming-only timeouts in one call
func TestTSPortCore5_GenTimeoutWarnsAboutBothStreamingOnlyTimeouts(t *testing.T) {
	var logged []LogWarningsOptions
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello, world!"), Prompt: "test-input", Timeout: &TimeoutConfig{FirstChunk: tsp5Dur(5000), PerChunk: tsp5Dur(5000)},
		OnWarning: func(o LogWarningsOptions) { logged = append(logged, o) },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []types.Warning{
		{Type: "unsupported", Feature: "timeout.firstChunkMs", Details: "The firstChunkMs timeout is only supported by streaming functions."},
		{Type: "unsupported", Feature: "timeout.chunkMs", Details: "The chunkMs timeout is only supported by streaming functions."},
	}
	if len(logged) == 0 || !reflect.DeepEqual(logged[0].Warnings, want) || logged[0].Provider != "mock-provider" || logged[0].Model != "mock-model-id" {
		t.Fatalf("first logged warnings = %+v", logged)
	}
}

func TestTSPortCore5_GenTimeoutForwardedToModelAsDeadline(t *testing.T) {
	for name, cfg := range map[string]*TimeoutConfig{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should forward timeout as abort signal to model
		"options.timeout > should forward timeout as abort signal to model": {Total: tsp5Dur(5000)},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should support timeout object with totalMs
		"options.timeout > should support timeout object with totalMs": {Total: tsp5Dur(5000)},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should forward stepMs as abort signal to each step
		"options.timeout > should forward stepMs as abort signal to each step": {PerStep: tsp5Dur(5000)},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should support both totalMs and stepMs together
		"options.timeout > should support both totalMs and stepMs together": {Total: tsp5Dur(10000), PerStep: tsp5Dur(5000)},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &tsp5CtxRecorder{}
			if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: rec.model(nil), Prompt: "test-input", Timeout: cfg}); err != nil {
				t.Fatal(err)
			}
			if _, ok := tsp5OnlyCtx(t, rec).Deadline(); !ok {
				t.Fatal("the model call context has no deadline")
			}
		})
	}
}

func TestTSPortCore5_GenTimeoutMergedWithCallerAbort(t *testing.T) {
	for name, cfg := range map[string]*TimeoutConfig{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should merge timeout with abort signal
		"options.timeout > should merge timeout with abort signal": {Total: tsp5Dur(5000)},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should merge timeout object with abort signal
		"options.timeout > should merge timeout object with abort signal": {Total: tsp5Dur(5000)},
	} {
		t.Run(name, func(t *testing.T) {
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			rec := &tsp5CtxRecorder{}
			if _, err := GenerateText(parent, GenerateTextOptions{Model: rec.model(nil), Prompt: "test-input", Timeout: cfg}); err != nil {
				t.Fatal(err)
			}
			got := tsp5OnlyCtx(t, rec)
			if got == parent {
				t.Fatal("the model got the caller's context, want a merged one")
			}
			if _, ok := got.Deadline(); !ok {
				t.Error("merged context has no deadline")
			}
			cancel()
			if got.Err() == nil {
				t.Error("cancelling the caller's context does not cancel the merged context")
			}
		})
	}
}

func TestTSPortCore5_GenNoTimeoutNoDeadline(t *testing.T) {
	for name, cfg := range map[string]*TimeoutConfig{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should pass undefined when no timeout or abortSignal provided
		"options.timeout > should pass undefined when no timeout or abortSignal provided": nil,
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should pass undefined when timeout object has no totalMs
		"options.timeout > should pass undefined when timeout object has no totalMs": {},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &tsp5CtxRecorder{}
			if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: rec.model(nil), Prompt: "test-input", Timeout: cfg}); err != nil {
				t.Fatal(err)
			}
			got := tsp5OnlyCtx(t, rec)
			if d, ok := got.Deadline(); ok {
				t.Errorf("the model call context has deadline %v, want none", d)
			}
		})
	}
}

func tsp5ToolCallThenText(n int) *types.GenerateResult {
	if n == 0 {
		return r87cgenResult(r87cgenCall("call-1", "tool1", `{ "value": "value" }`))
	}
	return r87cgenResult(r87cgenText("Final response"))
}

func TestTSPortCore5_GenTimeoutForwardedToToolExecution(t *testing.T) {
	for name, cfg := range map[string]*TimeoutConfig{
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should forward timeout abort signal to tool execution
		"options.timeout > should forward timeout abort signal to tool execution": {Total: tsp5Dur(5000)},
		// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should forward stepMs abort signal to tool execution
		"options.timeout > should forward stepMs abort signal to tool execution": {PerStep: tsp5Dur(5000)},
	} {
		t.Run(name, func(t *testing.T) {
			var toolCtx context.Context
			var in map[string]interface{}
			var opts types.ToolExecutionOptions
			rec := &tsp5CtxRecorder{}
			_, err := GenerateText(context.Background(), GenerateTextOptions{
				Model: rec.model(func(_ context.Context, n int) (*types.GenerateResult, error) { return tsp5ToolCallThenText(n), nil }),
				Tools: []types.Tool{{Name: "tool1", Parameters: r87cgenSchema("value"), Execute: func(c context.Context, i map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
					toolCtx, in, opts = c, i, o
					return "tool result", nil
				}}},
				Prompt: "test-input", Timeout: cfg, StopWhen: []StopCondition{IsStepCount(1)},
			})
			if err != nil {
				t.Fatal(err)
			}
			if toolCtx == nil {
				t.Fatal("tool not executed")
			}
			if _, ok := toolCtx.Deadline(); !ok {
				t.Error("tool context has no deadline")
			}
			if !reflect.DeepEqual(in, map[string]interface{}{"value": "value"}) || opts.ToolCallID != "call-1" || len(opts.Messages) == 0 {
				t.Errorf("tool input %v options %+v", in, opts)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should reuse the same abort signal for all steps when stepMs is set
func TestTSPortCore5_GenStepTimeoutAppliesToEveryStep(t *testing.T) {
	rec := &tsp5CtxRecorder{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: rec.model(func(_ context.Context, n int) (*types.GenerateResult, error) { return tsp5ToolCallThenText(n), nil }),
		Tools: []types.Tool{r87cgenTool("tool1", func(map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "tool result", nil
		}, "value")},
		Prompt: "test-input", Timeout: &TimeoutConfig{PerStep: tsp5Dur(5000)}, StopWhen: []StopCondition{IsStepCount(2)},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctxs := rec.get()
	if len(ctxs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(ctxs))
	}
	// Go idiom: TS reuses one AbortSignal whose timer is reset per step; Go
	// derives a context with a fresh deadline for each step, so each step
	// call has a deadline and the second step's is later (reset).
	d0, ok0 := ctxs[0].Deadline()
	d1, ok1 := ctxs[1].Deadline()
	if !ok0 || !ok1 {
		t.Fatalf("deadlines: step 0 %v, step 1 %v", ok0, ok1)
	}
	if !d1.After(d0) {
		t.Errorf("step 1 deadline %v is not after step 0 deadline %v: the step timeout was not reset", d1, d0)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.timeout > should abort when step timeout expires
func TestTSPortCore5_GenStepTimeoutAbortsWithTimeoutError(t *testing.T) {
	rec := &tsp5CtxRecorder{}
	zero := 0
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: rec.model(func(ctx context.Context, _ int) (*types.GenerateResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}),
		Prompt: "test-input", Timeout: &TimeoutConfig{PerStep: tsp5Dur(50)}, MaxRetries: &zero,
	})
	if err == nil {
		t.Fatal("GenerateText succeeded, want a timeout error")
	}
	ctx := tsp5OnlyCtx(t, rec)
	if ctx.Err() == nil {
		t.Fatal("the model call context was not aborted")
	}
	var te *TimeoutError
	if !errors.As(err, &te) && !errors.As(context.Cause(ctx), &te) {
		t.Errorf("error %T %v, cause %v: want a TimeoutError", err, err, context.Cause(ctx))
	}
}
