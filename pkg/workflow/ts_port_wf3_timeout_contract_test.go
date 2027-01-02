package workflow

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/workflow/src/workflow-agent-timeout-contract.test.ts. TS
// runs WorkflowAgent and ToolLoopAgent on one scripted provider stream and
// compares both. Every test runs in a testing/synctest bubble, so the 100 ms
// timeouts and the scripted delays are fake time: the model helper is the
// scheduled stream model of port_carry-wf_timeout_test.go (its timers and the
// agents' timeouts both follow the bubble clock), and TS's "elapsed below
// 1500 ms" checks read the bubble clock.
//
// Go differences used below: the TS `timeout: 100` shorthand and non-numeric
// values (NaN, Infinity, strings) do not exist for a time.Duration; those
// inputs are split into their own na-proposed rows. ToolLoopAgent's
// `await result.steps` rejection is result.Err() in Go.

const (
	wf3tmoPrompt = "What is the weather in London?"
	wf3tmoTick   = time.Millisecond
	// wf3tmoElapsedMax is the TS upper bound on elapsed time (1500 ms).
	wf3tmoElapsedMax = 1500 * wf3tmoTick
)

func wf3tmoDur(ms float64) *time.Duration {
	d := time.Duration(ms * float64(time.Millisecond))
	return &d
}

// wf3tmoHello is the TS stream start, a response-metadata part, a text start
// and a non-empty delta, then silence.
func wf3tmoHello() []portcarrywfSegment {
	return []portcarrywfSegment{{chunks: []provider.StreamChunk{
		portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "Hello"),
	}}}
}

// wf3tmoNoRetries is maxRetries: 0.
func wf3tmoNoRetries() *int { z := 0; return &z }

// wf3tmoWithin runs f and fails the test at the hang net (fake time in a
// bubble): a broken timeout blocks f for ever.
func wf3tmoWithin(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(portcarrywfHangNet):
		t.Fatalf("%s did not end within the %v hang net", what, portcarrywfHangNet)
	}
}

// wf3tmoCoreRun is one ToolLoopAgent stream: the result after it has been
// consumed, the onAbort count and the elapsed bubble time.
type wf3tmoCoreRun struct {
	res     *ai.StreamTextResult
	aborts  int
	elapsed time.Duration
}

func wf3tmoCoreStream(t *testing.T, model provider.LanguageModel, timeout *ai.TimeoutConfig, maxRetries int, tools []types.Tool) wf3tmoCoreRun {
	t.Helper()
	var mu sync.Mutex
	var run wf3tmoCoreRun
	a := agent.NewToolLoopAgent(agent.AgentConfig{
		Model: model, Tools: tools, MaxRetries: &maxRetries,
		AbortHandler: func(context.Context, []types.StepResult) { mu.Lock(); run.aborts++; mu.Unlock() },
	})
	start := time.Now()
	res, err := a.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout}})
	if err != nil {
		t.Fatalf("core stream: %v", err)
	}
	wf3tmoWithin(t, "the core stream", func() { _ = res.ConsumeStream() })
	run.elapsed = time.Since(start)
	mu.Lock()
	defer mu.Unlock()
	run.res = res
	return run
}

// wf3tmoWantTimeout asserts TS expectTimeoutError: a TimeoutError with the
// exact message.
func wf3tmoWantTimeout(t *testing.T, what string, err error, message string) {
	t.Helper()
	var te *ai.TimeoutError
	if !errors.As(err, &te) || err.Error() != message {
		t.Fatalf("%s = %v (%T), want a TimeoutError with message %q", what, err, err, message)
	}
}

func wf3tmoWantCause(t *testing.T, ctxs []context.Context, idx int, message string) {
	t.Helper()
	if len(ctxs) <= idx {
		t.Fatalf("model calls = %d, want a call %d", len(ctxs), idx)
	}
	wf3tmoWantTimeout(t, "model call context cause", context.Cause(ctxs[idx]), message)
}

func wf3tmoModel(segments func(int) []portcarrywfSegment, honorAbort bool) *portcarrywfScheduledModel {
	return portcarrywfScheduledStreamModel(segments, honorAbort)
}

func wf3tmoConst(segs []portcarrywfSegment) func(int) []portcarrywfSegment {
	return func(int) []portcarrywfSegment { return segs }
}

// wf3tmoBothAbort runs the workflow agent and the tool loop agent on the same
// script and asserts what TS asserts for both: no workflow steps, exactly one
// onAbort in each, no onError and no onEnd in the workflow agent, the timeout
// reason on the model call of each, and the core result's timeout error.
func wf3tmoBothAbort(t *testing.T, segs []portcarrywfSegment, timeout *ai.TimeoutConfig, message string, checkElapsed bool) {
	t.Helper()
	wm := wf3tmoModel(wf3tmoConst(segs), true)
	w := portcarrywfStreamWithTimeout(t, wm, timeout, 0, nil)
	if checkElapsed && w.elapsed >= wf3tmoElapsedMax {
		t.Fatalf("workflow elapsed %v, want below %v", w.elapsed, wf3tmoElapsedMax)
	}
	if len(w.steps) != 0 || w.aborts != 1 || w.errs != 0 || w.ends != 0 {
		t.Fatalf("workflow steps/aborts/errors/ends = %d/%d/%d/%d, want 0/1/0/0", len(w.steps), w.aborts, w.errs, w.ends)
	}
	wf3tmoWantCause(t, wm.contexts(), 0, message)

	cm := wf3tmoModel(wf3tmoConst(segs), true)
	c := wf3tmoCoreStream(t, cm, timeout, 0, nil)
	if checkElapsed && c.elapsed >= wf3tmoElapsedMax {
		t.Fatalf("core elapsed %v, want below %v", c.elapsed, wf3tmoElapsedMax)
	}
	wf3tmoWantTimeout(t, "core result error", c.res.Err(), message)
	if c.aborts != 1 {
		t.Fatalf("core onAbort calls = %d, want 1", c.aborts)
	}
	wf3tmoWantCause(t, cm.contexts(), 0, message)
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > stream() with chunkMs aborts both agents when the model goes quiet after output
func TestTSPortWf3TimeoutChunkMsAbortsBothAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wf3tmoBothAbort(t, wf3tmoHello(), &ai.TimeoutConfig{PerChunk: wf3tmoDur(100)}, "Chunk timeout of 100ms exceeded", true)
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > stream() with firstChunkMs aborts both agents when only non-output parts arrive
func TestTSPortWf3TimeoutFirstChunkMsAbortsBothAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// An empty delta is not model output and does not start a timer.
		segs := []portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "")}}}
		wf3tmoBothAbort(t, segs, &ai.TimeoutConfig{FirstChunk: wf3tmoDur(100)}, "First chunk timeout of 100ms exceeded", false)
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > stream() with stepMs aborts both agents during the model call
func TestTSPortWf3TimeoutStepMsAbortsBothAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wf3tmoBothAbort(t, wf3tmoHello(), &ai.TimeoutConfig{PerStep: wf3tmoDur(100)}, "Step timeout of 100ms exceeded", false)
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > stream() with totalMs behaves like a numeric timeout
//
// TS loops over {totalMs: 100} and the number 100; Go has the first form only
// (the second is split off as #numeric).
func TestTSPortWf3TimeoutTotalMsEndsTheStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := wf3tmoModel(wf3tmoConst([]portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1"), portcarrywfTextDelta("text-1", "Hello")}}}), true)
		w := portcarrywfStreamWithTimeout(t, m, &ai.TimeoutConfig{Total: wf3tmoDur(100)}, 0, nil)
		if w.elapsed >= wf3tmoElapsedMax {
			t.Fatalf("elapsed %v, want below %v", w.elapsed, wf3tmoElapsedMax)
		}
		if len(w.steps) != 0 || w.aborts != 1 || w.ends != 0 {
			t.Fatalf("steps/aborts/ends = %d/%d/%d, want 0/1/0", len(w.steps), w.aborts, w.ends)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > does not reset the chunk timer for empty text deltas
func TestTSPortWf3TimeoutEmptyTextDeltasDoNotResetTheChunkTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		segs := wf3tmoHello()
		for i := 0; i < 20; i++ {
			segs = append(segs, portcarrywfSegment{after: 20 * wf3tmoTick, chunks: []provider.StreamChunk{portcarrywfTextDelta("text-1", "")}})
		}
		wf3tmoBothAbort(t, segs, &ai.TimeoutConfig{PerChunk: wf3tmoDur(100)}, "Chunk timeout of 100ms exceeded", false)
	})
}

// wf3tmoDeltaSegments is a start part, one delta every gap, then the end parts
// and a close: the deltas of TS 'resets the chunk timer for ...'.
func wf3tmoDeltaSegments(start provider.StreamChunk, deltas []provider.StreamChunk, gap time.Duration, end ...provider.StreamChunk) []portcarrywfSegment {
	segs := []portcarrywfSegment{{chunks: []provider.StreamChunk{start}}}
	for _, d := range deltas {
		segs = append(segs, portcarrywfSegment{after: gap, chunks: []provider.StreamChunk{d}})
	}
	return append(segs, portcarrywfSegment{chunks: end, close: true})
}

// wf3tmoBothSteps streams both agents with the chunk timeout and returns the
// steps of each (TS awaits the steps of both and expects one).
func wf3tmoBothSteps(t *testing.T, segs []portcarrywfSegment, timeout *ai.TimeoutConfig, tools []types.Tool) (workflow, core []types.StepResult) {
	t.Helper()
	w := portcarrywfStreamWithTimeout(t, wf3tmoModel(wf3tmoConst(segs), true), timeout, 0, tools)
	c := wf3tmoCoreStream(t, wf3tmoModel(wf3tmoConst(segs), true), timeout, 0, tools)
	return w.steps, c.res.Steps()
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > resets the chunk timer for text deltas
func TestTSPortWf3TimeoutTextDeltasResetTheChunkTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var deltas []provider.StreamChunk
		for _, d := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			deltas = append(deltas, portcarrywfTextDelta("text-1", d))
		}
		segs := wf3tmoDeltaSegments(portcarrywfTextStart("text-1"), deltas, 40*wf3tmoTick,
			provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"}, portcarrywfFinishStop())
		ws, cs := wf3tmoBothSteps(t, segs, &ai.TimeoutConfig{PerChunk: wf3tmoDur(150)}, nil)
		if len(ws) != 1 || len(cs) != 1 || ws[0].Text != "abcdefgh" || ws[0].Text != cs[0].Text {
			t.Fatalf("workflow steps %d, core steps %d, want one each with text abcdefgh (workflow %+v)", len(ws), len(cs), ws)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > resets the chunk timer for reasoning deltas
func TestTSPortWf3TimeoutReasoningDeltasResetTheChunkTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var deltas []provider.StreamChunk
		for _, d := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			deltas = append(deltas, provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Text: d, Reasoning: d})
		}
		segs := wf3tmoDeltaSegments(provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1"}, deltas, 40*wf3tmoTick,
			provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1"}, portcarrywfFinishStop())
		ws, cs := wf3tmoBothSteps(t, segs, &ai.TimeoutConfig{PerChunk: wf3tmoDur(150)}, nil)
		if len(ws) != 1 || len(cs) != 1 || ws[0].ReasoningText != "abcdefgh" || ws[0].ReasoningText != cs[0].ReasoningText {
			t.Fatalf("workflow steps %d, core steps %d, want one each with reasoning abcdefgh (workflow %+v)", len(ws), len(cs), ws)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > resets the chunk timer for tool input deltas
func TestTSPortWf3TimeoutToolInputDeltasResetTheChunkTimer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var deltas []provider.StreamChunk
		for _, d := range []string{`{"ci`, `ty":`, `"Lon`, `don"}`} {
			deltas = append(deltas, provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: d})
		}
		segs := wf3tmoDeltaSegments(
			provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather"}},
			deltas, 40*wf3tmoTick,
			provider.StreamChunk{Type: provider.ChunkTypeToolInputEnd, ID: "call-1"},
			portcarrywfCall("call-1", "weather", map[string]interface{}{"city": "London"}),
			provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: &types.Usage{InputTokens: portcarrywfInt(3), OutputTokens: portcarrywfInt(2)}},
		)
		// A tool without Execute ends the run after the first step.
		noExec := []types.Tool{{Name: "weather", Description: "w", Parameters: portcarrywfCitySchema()}}
		ws, cs := wf3tmoBothSteps(t, segs, &ai.TimeoutConfig{PerChunk: wf3tmoDur(150)}, noExec)
		if len(ws) != 1 || len(cs) != 1 {
			t.Fatalf("workflow steps %d, core steps %d, want one each", len(ws), len(cs))
		}
		for name, steps := range map[string][]types.StepResult{"workflow": ws, "core": cs} {
			calls := steps[0].ToolCalls
			if len(calls) != 1 || calls[0].ToolName != "weather" || calls[0].Arguments["city"] != "London" {
				t.Fatalf("%s tool calls = %+v, want weather {city: London}", name, calls)
			}
		}
	})
}

// wf3tmoDelayed wraps a scripted model so that each model call first waits
// the delay (TS delayedModel: generate sleeps before the response, stream
// before returning the stream).
func wf3tmoDelayed(m *testutil.MockLanguageModel, delay time.Duration) *testutil.MockLanguageModel {
	stream, generate := m.DoStreamFunc, m.DoGenerateFunc
	m.DoStreamFunc = func(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		time.Sleep(delay)
		return stream(ctx, o)
	}
	m.DoGenerateFunc = func(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		time.Sleep(delay)
		return generate(ctx, o)
	}
	return m
}

func wf3tmoWeatherResponses() *testutil.MockLanguageModel {
	return portcarrywfModel(
		portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"})),
		portcarrywfTextStep("It is 18°C."),
	)
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > starts the step timer again for every model call
func TestTSPortWf3TimeoutStepTimerStartsAgainForEveryModelCall(t *testing.T) {
	for _, mode := range []string{"generate", "stream"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				timeout := &ai.TimeoutConfig{PerStep: wf3tmoDur(150)}
				tools := []types.Tool{portcarrywfWeatherTool(nil)}
				zero := 0
				w, err := NewWorkflowAgent(WorkflowAgent{Model: wf3tmoDelayed(wf3tmoWeatherResponses(), 80*wf3tmoTick), Tools: tools, MaxRetries: &zero})
				if err != nil {
					t.Fatal(err)
				}
				core := agent.NewToolLoopAgent(agent.AgentConfig{Model: wf3tmoDelayed(wf3tmoWeatherResponses(), 80*wf3tmoTick), Tools: tools, MaxRetries: &zero})

				var wSteps, cSteps []types.StepResult
				var wText, cText string
				if mode == "generate" {
					wr, err := w.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
					if err != nil {
						t.Fatalf("workflow generate: %v", err)
					}
					cr, err := core.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
					if err != nil {
						t.Fatalf("core generate: %v", err)
					}
					wSteps, cSteps, wText, cText = wr.Steps, cr.Steps, wr.Text, cr.Text
				} else {
					wr, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
					if err != nil {
						t.Fatalf("workflow stream: %v", err)
					}
					wf3tmoWithin(t, "the workflow stream", func() { _, _ = wr.ReadAll() })
					cr, err := core.Stream(context.Background(), agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout}})
					if err != nil {
						t.Fatalf("core stream: %v", err)
					}
					wf3tmoWithin(t, "the core stream", func() { _ = cr.ConsumeStream() })
					wSteps, cSteps, cText = wr.Steps(), cr.Steps(), cr.Text()
					if len(wSteps) > 0 {
						wText = wSteps[len(wSteps)-1].Text
					}
				}
				if len(wSteps) != 2 || len(cSteps) != 2 {
					t.Fatalf("workflow steps %d, core steps %d, want 2 each", len(wSteps), len(cSteps))
				}
				if last := wSteps[1].Text; last != "It is 18°C." {
					t.Fatalf("workflow last step text = %q, want %q", last, "It is 18°C.")
				}
				if wText != "It is 18°C." || wText != cText {
					t.Fatalf("workflow text %q, core text %q, want equal and It is 18°C.", wText, cText)
				}
			})
		})
	}
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > applies the first-chunk timeout to every model call
func TestTSPortWf3TimeoutFirstChunkAppliesToEveryModelCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := wf3tmoModel(func(call int) []portcarrywfSegment {
			if call == 0 {
				return []portcarrywfSegment{{chunks: portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"})), close: true}}
			}
			return []portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1")}}}
		}, true)
		w := portcarrywfStreamWithTimeout(t, m, &ai.TimeoutConfig{FirstChunk: wf3tmoDur(100)}, 0, []types.Tool{portcarrywfWeatherTool(nil)})
		ctxs := m.contexts()
		if len(w.steps) != 1 || w.aborts != 1 || len(ctxs) != 2 {
			t.Fatalf("steps/aborts/model calls = %d/%d/%d, want 1/1/2", len(w.steps), w.aborts, len(ctxs))
		}
		wf3tmoWantCause(t, ctxs, 1, "First chunk timeout of 100ms exceeded")
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > ends when the provider ignores the abort signal
//
// TS loops over {chunkMs: 100} and the number 100; Go has the first form only
// (the second is split off as #numeric).
func TestTSPortWf3TimeoutEndsWhenTheProviderIgnoresTheAbort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timeout := &ai.TimeoutConfig{PerChunk: wf3tmoDur(100)}
		w := portcarrywfStreamWithTimeout(t, wf3tmoModel(wf3tmoConst(wf3tmoHello()), false), timeout, 0, nil)
		if w.elapsed >= wf3tmoElapsedMax || len(w.steps) != 0 || w.aborts != 1 {
			t.Fatalf("workflow elapsed %v steps %d aborts %d, want under %v, 0 and 1", w.elapsed, len(w.steps), w.aborts, wf3tmoElapsedMax)
		}
		c := wf3tmoCoreStream(t, wf3tmoModel(wf3tmoConst(wf3tmoHello()), false), timeout, 0, nil)
		if c.elapsed >= wf3tmoElapsedMax || c.aborts != 1 {
			t.Fatalf("core elapsed %v aborts %d, want under %v and 1", c.elapsed, c.aborts, wf3tmoElapsedMax)
		}
		if c.res.Err() == nil {
			t.Fatal("core result error is nil, want the rejection of steps")
		}
	})
}

// wf3tmoGenerateErrors runs generate on both agents with a model whose call
// waits for the abort, and returns both errors.
func wf3tmoGenerateErrors(t *testing.T, timeout *ai.TimeoutConfig) (workflow, core error) {
	t.Helper()
	zero := 0
	w, err := NewWorkflowAgent(WorkflowAgent{Model: portcarrywfHangingGenerateModel(), MaxRetries: &zero})
	if err != nil {
		t.Fatal(err)
	}
	wf3tmoWithin(t, "the workflow generate", func() {
		_, workflow = w.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
	})
	c := agent.NewToolLoopAgent(agent.AgentConfig{Model: portcarrywfHangingGenerateModel(), MaxRetries: &zero})
	wf3tmoWithin(t, "the core generate", func() {
		_, core = c.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
	})
	return workflow, core
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > rejects generate() with a step timeout in both agents
func TestTSPortWf3TimeoutGenerateRejectsWithStepTimeoutInBothAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		we, ce := wf3tmoGenerateErrors(t, &ai.TimeoutConfig{PerStep: wf3tmoDur(100)})
		wf3tmoWantTimeout(t, "workflow error", we, "Step timeout of 100ms exceeded")
		wf3tmoWantTimeout(t, "core error", ce, "Step timeout of 100ms exceeded")
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > rejects generate() with a total timeout in both agents
func TestTSPortWf3TimeoutGenerateRejectsWithTotalTimeoutInBothAgents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		we, ce := wf3tmoGenerateErrors(t, &ai.TimeoutConfig{Total: wf3tmoDur(100)})
		var te *ai.TimeoutError
		if !errors.As(we, &te) {
			t.Fatalf("workflow error = %v (%T), want a TimeoutError", we, we)
		}
		if !errors.As(ce, &te) {
			t.Fatalf("core error = %v (%T), want a TimeoutError", ce, ce)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > ignores firstChunkMs and chunkMs in generate()
func TestTSPortWf3TimeoutGenerateIgnoresChunkTimeouts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delayed := func() *testutil.MockLanguageModel {
			return wf3tmoDelayed(portcarrywfModel(portcarrywfTextStep("It is 18°C.")), 60*wf3tmoTick)
		}
		timeout := &ai.TimeoutConfig{FirstChunk: wf3tmoDur(10), PerChunk: wf3tmoDur(10)}
		zero := 0
		w, err := NewWorkflowAgent(WorkflowAgent{Model: delayed(), MaxRetries: &zero})
		if err != nil {
			t.Fatal(err)
		}
		wr, err := w.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
		if err != nil {
			t.Fatalf("workflow generate: %v", err)
		}
		cr, err := agent.NewToolLoopAgent(agent.AgentConfig{Model: delayed(), MaxRetries: &zero}).Generate(context.Background(), agent.AgentGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
		if err != nil {
			t.Fatalf("core generate: %v", err)
		}
		if len(wr.Steps) != 1 || wr.Text != "It is 18°C." || len(cr.Steps) != 1 || wr.Text != cr.Text {
			t.Fatalf("workflow steps %d text %q, core steps %d text %q, want one step each with It is 18°C.", len(wr.Steps), wr.Text, len(cr.Steps), cr.Text)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > ends stream() quickly when an external signal aborts before a long step timeout
func TestTSPortWf3TimeoutExternalAbortEndsStreamBeforeLongStepTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := wf3tmoModel(wf3tmoConst([]portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1")}}}), true)
		w, err := NewWorkflowAgent(WorkflowAgent{Model: m, MaxRetries: wf3tmoNoRetries()})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		time.AfterFunc(50*wf3tmoTick, cancel)
		var mu sync.Mutex
		aborts := 0
		start := time.Now()
		res, err := w.StreamWithOptions(ctx, WorkflowStreamOptions{
			Prompt: wf3tmoPrompt, Timeout: &ai.TimeoutConfig{PerStep: wf3tmoDur(5000)},
			OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborts++; mu.Unlock() },
		})
		if err != nil {
			t.Fatalf("stream: %v", err)
		}
		wf3tmoWithin(t, "the stream", func() { _, _ = res.ReadAll() })
		mu.Lock()
		defer mu.Unlock()
		if elapsed := time.Since(start); elapsed >= wf3tmoElapsedMax || len(res.Steps()) != 0 || aborts != 1 {
			t.Fatalf("elapsed %v steps %d aborts %d, want under %v, 0 and 1", elapsed, len(res.Steps()), aborts, wf3tmoElapsedMax)
		}
	})
}

// wf3tmoRetryThenStall fails the first stream call with a retryable 503 and
// returns a stream that stalls after its first part until the call context
// ends (TS retryThenStallModel).
func wf3tmoRetryThenStall() (*testutil.MockLanguageModel, func() []context.Context) {
	var mu sync.Mutex
	var ctxs []context.Context
	m := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			mu.Lock()
			ctxs = append(ctxs, ctx)
			n := len(ctxs)
			mu.Unlock()
			if n == 1 {
				failure := providererrors.NewProviderError("mock-provider", 503, "", "Retryable fixture failure", nil)
				failure.ResponseHeaders = map[string]string{"retry-after-ms": "0"}
				return nil, failure
			}
			s := &portcarrywfScheduledStream{ctx: ctx, honorAbort: true, out: make(chan provider.StreamChunk, 4), done: make(chan struct{})}
			s.out <- portcarrywfTextStart("text-1")
			return s, nil
		}}
	return m, func() []context.Context { mu.Lock(); defer mu.Unlock(); return append([]context.Context(nil), ctxs...) }
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > counts SDK retries inside the step timeout
func TestTSPortWf3TimeoutCountsSDKRetriesInsideTheStepTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const message = "Step timeout of 200ms exceeded"
		timeout := &ai.TimeoutConfig{PerStep: wf3tmoDur(200)}
		wm, wCalls := wf3tmoRetryThenStall()
		w := portcarrywfStreamWithTimeout(t, wm, timeout, 2, nil)
		if len(wCalls()) != 2 || len(w.steps) != 0 || w.aborts != 1 {
			t.Fatalf("workflow model calls/steps/aborts = %d/%d/%d, want 2/0/1", len(wCalls()), len(w.steps), w.aborts)
		}
		wf3tmoWantCause(t, wCalls(), 1, message)

		cm, cCalls := wf3tmoRetryThenStall()
		c := wf3tmoCoreStream(t, cm, timeout, 2, nil)
		if len(cCalls()) != 2 {
			t.Fatalf("core model calls = %d, want 2", len(cCalls()))
		}
		wf3tmoWantTimeout(t, "core result error", c.res.Err(), message)
		if c.aborts != 1 {
			t.Fatalf("core onAbort calls = %d, want 1", c.aborts)
		}
	})
}

// wf3tmoStreamAndGenerate runs a workflow stream and a generate call with the
// timeout on a model that the test expects not to be called, and returns what
// TS reads: the stream's steps and onAbort count with the model's stream
// calls, and the generate error with the model's generate calls.
func wf3tmoInvalid(t *testing.T, mode string, timeout *ai.TimeoutConfig) (modelCalls int, err error) {
	t.Helper()
	m := wf3tmoModel(wf3tmoConst([]portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfFinishStop()}, close: true}}), true)
	w, werr := NewWorkflowAgent(WorkflowAgent{Model: m, MaxRetries: wf3tmoNoRetries()})
	if werr != nil {
		t.Fatal(werr)
	}
	if mode == "stream" {
		_, err = w.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
	} else {
		_, err = w.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
	}
	return len(m.contexts()) + len(m.GenerateCalls), err
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > timeout validation > ${mode}() rejects %s before the model call
//
// Expressed: a total and a chunkMs above the timer limit, a negative stepMs,
// in stream and generate. NaN, Infinity and non-number values are split off
// as #non-finite (type-level).
func TestTSPortWf3TimeoutValidationRejectsBeforeTheModelCall(t *testing.T) {
	over := time.Duration(1<<31) * wf3tmoTick
	negative := -wf3tmoTick
	cases := []struct {
		name      string
		timeout   ai.TimeoutConfig
		parameter string
	}{
		{"a value above the timer limit", ai.TimeoutConfig{Total: &over}, "timeout"},
		{"a negative stepMs", ai.TimeoutConfig{PerStep: &negative}, "timeout.stepMs"},
		{"a chunkMs above the timer limit", ai.TimeoutConfig{PerChunk: &over}, "timeout.chunkMs"},
	}
	for _, mode := range []string{"stream", "generate"} {
		for _, c := range cases {
			t.Run(mode+"/"+c.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					timeout := c.timeout
					calls, err := wf3tmoInvalid(t, mode, &timeout)
					var invalid *providererrors.InvalidArgumentError
					if !errors.As(err, &invalid) || !strings.Contains(err.Error(), c.parameter) {
						t.Fatalf("err = %v (%T), want an InvalidArgumentError containing %q", err, err, c.parameter)
					}
					if calls != 0 {
						t.Fatalf("model calls = %d, want 0", calls)
					}
				})
			})
		}
	}
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > timeout validation > treats %s as a deadline that has passed
//
// TS runs a negative number and {totalMs: -1}; Go has the second form only
// (the first is split off as #numeric).
func TestTSPortWf3TimeoutNegativeTotalIsADeadlineThatHasPassed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		timeout := &ai.TimeoutConfig{Total: wf3tmoDur(-1)}
		segs := []portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfFinishStop()}, close: true}}

		sm := wf3tmoModel(wf3tmoConst(segs), true)
		var mu sync.Mutex
		aborts := 0
		w, err := NewWorkflowAgent(WorkflowAgent{Model: sm, MaxRetries: wf3tmoNoRetries()})
		if err != nil {
			t.Fatal(err)
		}
		res, err := w.StreamWithOptions(context.Background(), WorkflowStreamOptions{
			Prompt: wf3tmoPrompt, Timeout: timeout,
			OnAbort: func(context.Context, []types.StepResult) { mu.Lock(); aborts++; mu.Unlock() },
		})
		if err == nil {
			wf3tmoWithin(t, "the stream", func() { _, err = res.ReadAll() })
		}
		var te *ai.TimeoutError
		if !errors.As(err, &te) {
			t.Fatalf("stream error = %v (%T), want a TimeoutError", err, err)
		}
		mu.Lock()
		if aborts != 1 || len(sm.contexts()) != 0 {
			t.Fatalf("aborts %d, stream calls %d, want 1 and 0", aborts, len(sm.contexts()))
		}
		mu.Unlock()
		if res != nil && len(res.Steps()) != 0 {
			t.Fatalf("steps = %d, want 0", len(res.Steps()))
		}

		gm := wf3tmoModel(wf3tmoConst(segs), true)
		gw, err := NewWorkflowAgent(WorkflowAgent{Model: gm, MaxRetries: wf3tmoNoRetries()})
		if err != nil {
			t.Fatal(err)
		}
		_, err = gw.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: wf3tmoPrompt, Timeout: timeout})
		if !errors.As(err, &te) {
			t.Fatalf("generate error = %v (%T), want a TimeoutError", err, err)
		}
		if len(gm.GenerateCalls) != 0 || len(gm.contexts()) != 0 {
			t.Fatalf("generate model calls = %d, stream calls = %d, want 0", len(gm.GenerateCalls), len(gm.contexts()))
		}
	})
}

// TS: packages/workflow/src/workflow-agent-timeout-contract.test.ts :: WorkflowAgent timeout configuration > timeout validation > accepts a fractional total timeout in stream()
func TestTSPortWf3TimeoutAcceptsAFractionalTotalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := wf3tmoModel(wf3tmoConst([]portcarrywfSegment{{chunks: []provider.StreamChunk{portcarrywfTextStart("text-1")}}}), true)
		w := portcarrywfStreamWithTimeout(t, m, &ai.TimeoutConfig{Total: wf3tmoDur(100.5)}, 0, nil)
		if len(w.steps) != 0 || w.aborts != 1 {
			t.Fatalf("steps/aborts = %d/%d, want 0/1", len(w.steps), w.aborts)
		}
	})
}
