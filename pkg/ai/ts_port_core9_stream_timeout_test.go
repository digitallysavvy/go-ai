package ai

import (
	"context"
	"errors"
	"io"
	"iter"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stream-text-timeout.test.ts. TS runs the cases on fake timers; Go runs each
// one in a synctest bubble, whose virtual clock advances only when every
// goroutine of the case is blocked, so the TS budgets and delays are exact
// and a slow machine cannot move a chunk past a budget. A model-call ctx
// stands for the TS abortSignal:
// context.Cause(ctx) is the signal's reason (a *TimeoutError, whose Error()
// is the TS message). "Not aborted" is read from the cause, as a finished
// step's ctx is cancelled by cleanup.

type tstoStep struct {
	delay  time.Duration
	chunk  *provider.StreamChunk
	err    error
	hang   bool   // wait for the ctx to end, then fail with its cause
	before func() // runs just before this step is delivered
}

type tstoStream struct {
	ctx   context.Context
	steps []tstoStep
	i     int
}

func (s *tstoStream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.steps) {
		return nil, io.EOF
	}
	st := s.steps[s.i]
	s.i++
	if st.hang {
		<-s.ctx.Done()
		return nil, context.Cause(s.ctx)
	}
	if st.delay > 0 {
		select {
		case <-time.After(st.delay):
		case <-s.ctx.Done():
			return nil, context.Cause(s.ctx)
		}
	}
	if st.before != nil {
		st.before()
	}
	if st.err != nil {
		return nil, st.err
	}
	return st.chunk, nil
}
func (s *tstoStream) Err() error   { return nil }
func (s *tstoStream) Close() error { return nil }

func tstoChunks(cs ...provider.StreamChunk) []tstoStep {
	var out []tstoStep
	for i := range cs {
		c := cs[i]
		out = append(out, tstoStep{chunk: &c})
	}
	return out
}

// tstoDelayed is tstoChunks whose first chunk arrives after d.
func tstoDelayed(d time.Duration, cs ...provider.StreamChunk) []tstoStep {
	steps := tstoChunks(cs...)
	steps[0].delay = d
	return steps
}

func tstoFinish(r types.FinishReason) provider.StreamChunk {
	out := int64(10)
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: r, Usage: &types.Usage{InputTokens: int64Ptr(3), OutputTokens: &out}}
}

func tstoText(id, text string) []provider.StreamChunk {
	return []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: id}, {Type: provider.ChunkTypeText, ID: id, Text: text}, {Type: provider.ChunkTypeTextEnd, ID: id}}
}

func tstoToolCall(name string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: name, Arguments: map[string]interface{}{}}}
}

// tstoModel records the ctx of every doStream call.
type tstoModel struct {
	mu   sync.Mutex
	ctxs []context.Context
}

func (m *tstoModel) model(call func(n int, ctx context.Context) (provider.TextStream, error)) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{ProviderName: "p", ModelName: "m", ToolSupport: true,
		DoStreamFunc: func(ctx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			m.mu.Lock()
			m.ctxs = append(m.ctxs, ctx)
			n := len(m.ctxs)
			m.mu.Unlock()
			return call(n, ctx)
		}}
}

func (m *tstoModel) ctx(i int) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ctxs[i]
}

func (m *tstoModel) calls() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.ctxs)
}

func tstoCauseMessage(ctx context.Context) string {
	c := context.Cause(ctx)
	var te *TimeoutError
	if !errors.As(c, &te) {
		return ""
	}
	return te.Error()
}

func tstoMs(n int) *time.Duration { d := time.Duration(n) * time.Millisecond; return &d }

func tstoRun(t *testing.T, o StreamTextOptions) (*StreamTextResult, []string) {
	t.Helper()
	res, err := StreamText(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	s := res.FullStream()
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		parts = append(parts, string(c.Type))
	}
	return res, parts
}

func tstoNoop(context.Context, error) {}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should abort when only non-output chunks arrive before firstChunkMs
func TestTSPortCore9_FirstChunkAbortsOnNonOutputOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
			steps := tstoChunks(
				provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
				provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1"}},
				provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"},
				provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: ""},
				provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "2"},
				provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "2", Text: ""},
				provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}},
				provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}, Text: ""},
				provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: ": ping"},
				provider.StreamChunk{Type: provider.ChunkTypePing},
			)
			return &tstoStream{ctx: ctx, steps: append(steps, tstoStep{hang: true})}, nil
		})
		res, _ := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}, OnError: tstoNoop})
		if m.ctx(0).Err() == nil || tstoCauseMessage(m.ctx(0)) != "First chunk timeout of 50ms exceeded" {
			t.Fatalf("cause = %v", context.Cause(m.ctx(0)))
		}
		var te *TimeoutError
		if !errors.As(res.Err(), &te) || te.ErrorName() != "TimeoutError" {
			t.Fatalf("text error = %v", res.Err())
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should disarm firstChunkMs before forwarding the first ${name}
func TestTSPortCore9_FirstChunkDisarmsBeforeFirstOutput(t *testing.T) {
	file := types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "Hello World"}}
	rfile := types.ReasoningFileContent{MediaType: "text/plain", Data: []byte("Thinking")}
	cases := []struct {
		name   string
		chunks []provider.StreamChunk
	}{
		{"text delta", []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}}},
		{"reasoning delta", []provider.StreamChunk{{Type: provider.ChunkTypeReasoningStart, ID: "1"}, {Type: provider.ChunkTypeReasoning, ID: "1", Text: "Thinking"}}},
		{"tool input delta", []provider.StreamChunk{{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}}, {Type: provider.ChunkTypeToolInputDelta, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}, Text: `{"value":`}}},
		{"file", []provider.StreamChunk{{Type: provider.ChunkTypeFile, GeneratedFileContent: &file}}},
		{"reasoning file", []provider.StreamChunk{{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &rfile}}},
		{"tool call", []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "test"}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				var abortedAfter100 string
				model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
					steps := tstoChunks(c.chunks...)
					// the finish comes 100ms later (TS advances 100ms, then resolves finishStream)
					steps = append(steps, tstoStep{delay: 100 * time.Millisecond, chunk: func() *provider.StreamChunk { f := tstoFinish(types.FinishReasonStop); return &f }(),
						before: func() { abortedAfter100 = tstoCauseMessage(ctx) }})
					return &tstoStream{ctx: ctx, steps: steps}, nil
				})
				tool := types.Tool{Name: "tool1", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "r", nil
				}}
				_, _ = tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Tools: []types.Tool{tool}, Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}, OnError: tstoNoop})
				if abortedAfter100 != "" {
					t.Fatalf("firstChunkMs fired after the first output: %q", abortedAfter100)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should re-arm firstChunkMs for each model-call step
func TestTSPortCore9_FirstChunkRearmsEachStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
			if n == 1 {
				return &tstoStream{ctx: ctx, steps: tstoChunks(tstoToolCall("tool1"), tstoFinish(types.FinishReasonToolCalls))}, nil
			}
			return &tstoStream{ctx: ctx, steps: append(tstoChunks(
				provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-2"}},
				provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "2"}), tstoStep{hang: true})}, nil
		})
		tool := types.Tool{Name: "tool1", Parameters: map[string]interface{}{"type": "object"}, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "tool result", nil
		}}
		res, _ := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Tools: []types.Tool{tool}, StopWhen: []StopCondition{IsStepCount(2)},
			Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}, OnError: tstoNoop})
		if m.calls() < 2 {
			t.Fatalf("calls = %d, err = %v", m.calls(), res.Err())
		}
		if m.calls() != 2 || tstoCauseMessage(m.ctx(1)) != "First chunk timeout of 50ms exceeded" {
			t.Fatalf("calls = %d, second cause = %v", m.calls(), context.Cause(m.ctx(1)))
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should clear firstChunkMs when the provider stream errors
func TestTSPortCore9_FirstChunkClearedWhenProviderStreamErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		providerErr := errors.New("simulated provider stream error")
		model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
			return &tstoStream{ctx: ctx, steps: []tstoStep{{err: providerErr}}}, nil
		})
		res, _ := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}})
		if !errors.Is(res.Err(), providerErr) {
			t.Fatalf("Err() = %v, want the provider error", res.Err())
		}
		if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
			t.Fatalf("aborted by a timeout right after the error: %q", msg)
		}
		time.Sleep(100 * time.Millisecond)
		if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
			t.Fatalf("firstChunkMs fired after the stream errored: %q", msg)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should clear firstChunkMs when the registered step stream is cancelled
func TestTSPortCore9_FirstChunkClearedWhenStepStreamStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
			return &tstoStream{ctx: ctx, steps: append(tstoChunks(
				provider.StreamChunk{Type: provider.ChunkTypeStreamStart},
				provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1"}}), tstoStep{hang: true})}, nil
		})
		stopOnStartStep := func(ctx context.Context, chunk provider.StreamChunk) []provider.StreamChunk {
			if chunk.Type == provider.ChunkTypeStartStep {
				if stop, ok := StreamTransformStopFromContext(ctx); ok {
					stop()
				}
			}
			return []provider.StreamChunk{chunk}
		}
		_, _ = tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}, ExperimentalTransform: []StreamTransformFunc{stopOnStartStep}})
		if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
			t.Fatalf("aborted by a timeout after the stream stopped: %q", msg)
		}
		time.Sleep(100 * time.Millisecond)
		if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
			t.Fatalf("firstChunkMs fired after the step stream was stopped: %q", msg)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText chunk timeout > should not reset chunkMs for non-output %s chunks
func TestTSPortCore9_ChunkTimeoutNotResetByNonOutputChunks(t *testing.T) {
	for _, heartbeat := range []string{"raw", "ping"} {
		t.Run(heartbeat, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
					hb := provider.StreamChunk{Type: provider.ChunkTypePing}
					if heartbeat == "raw" {
						hb = provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: ": ping"}
					}
					steps := tstoChunks(tstoText("1", "Hello")[:2]...)
					steps = append(steps,
						tstoStep{delay: 20 * time.Millisecond, chunk: &provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1"}}},
						tstoStep{delay: 20 * time.Millisecond, chunk: &hb},
						tstoStep{hang: true})
					return &tstoStream{ctx: ctx, steps: steps}, nil
				})
				_, _ = tstoRun(t, StreamTextOptions{Model: model, Prompt: "test-input", Timeout: &TimeoutConfig{PerChunk: tstoMs(50)}, OnError: tstoNoop})
				var te *TimeoutError
				if !errors.As(context.Cause(m.ctx(0)), &te) || te.ErrorName() != "TimeoutError" {
					t.Fatalf("cause = %v", context.Cause(m.ctx(0)))
				}
			})
		})
	}
}

// ---- streamText model output timeout boundaries ----

func tstoInstantRetry() *InternalOptions {
	// TS advances fake timers over the 2 s retry delay; the wait is injected
	// so the cases keep the TS budgets without real 2 s sleeps.
	return &InternalOptions{retryWait: func(context.Context, time.Duration, <-chan struct{}, <-chan struct{}) retryWaitEnd {
		return retryWaitElapsed
	}}
}

func tstoSlowTool(name string, exec types.ToolExecutor) types.Tool {
	return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"}, Execute: exec}
}

func tstoLast(parts []string, n int) []string {
	if len(parts) < n {
		return parts
	}
	return parts[len(parts)-n:]
}

func tstoCount(parts []string, typ string) int {
	n := 0
	for _, p := range parts {
		if p == typ {
			n++
		}
	}
	return n
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should clear chunkMs before a long streaming tool (streamRetries: ${streamRetries})
func TestTSPortCore9_ChunkMsClearedBeforeLongStreamingTool(t *testing.T) {
	for _, retries := range []int{0, 1} {
		t.Run(string(rune('0'+retries)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
					return &tstoStream{ctx: ctx, steps: tstoChunks(tstoToolCall("slow"), tstoFinish(types.FinishReasonToolCalls))}, nil
				})
				slow := tstoSlowTool("slow", types.StreamingExecutor(func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
					return func(yield func(interface{}, error) bool) {
						for i := 0; i < 4; i++ {
							select {
							case <-time.After(40 * time.Millisecond):
							case <-ctx.Done():
								yield(nil, context.Cause(ctx))
								return
							}
							if !yield(i, nil) {
								return
							}
						}
					}
				}))
				_, parts := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test", Tools: []types.Tool{slow}, StreamRetries: &retries,
					Timeout: &TimeoutConfig{FirstChunk: tstoMs(50), PerChunk: tstoMs(50)}})
				if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
					t.Fatalf("model call aborted: %q", msg)
				}
				if n := tstoCount(parts, "tool-result"); n != 5 {
					t.Fatalf("tool-result parts = %d (%v)", n, parts)
				}
				if got := tstoLast(parts, 2); got[0] != "finish-step" || got[1] != "finish" {
					t.Fatalf("last parts = %v", got)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should keep ${budget} active during local tool execution
func TestTSPortCore9_BudgetActiveDuringLocalToolExecution(t *testing.T) {
	for _, budget := range []string{"stepMs", "totalMs"} {
		t.Run(budget, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
					return &tstoStream{ctx: ctx, steps: tstoChunks(tstoToolCall("slow"), tstoFinish(types.FinishReasonToolCalls))}, nil
				})
				slow := tstoSlowTool("slow", func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					select {
					case <-time.After(200 * time.Millisecond):
						return "done", nil
					case <-ctx.Done():
						return nil, context.Cause(ctx)
					}
				})
				tc := &TimeoutConfig{FirstChunk: tstoMs(50), PerChunk: tstoMs(50)}
				if budget == "stepMs" {
					tc.PerStep = tstoMs(100)
				} else {
					tc.Total = tstoMs(100)
				}
				_, parts := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test", Tools: []types.Tool{slow}, Timeout: tc, OnError: tstoNoop})
				var te *TimeoutError
				if !errors.As(context.Cause(m.ctx(0)), &te) {
					t.Fatalf("cause = %v", context.Cause(m.ctx(0)))
				}
				if budget == "stepMs" && te.Error() != "Step timeout of 100ms exceeded" {
					t.Fatalf("message = %q", te.Error())
				}
				if budget == "totalMs" && strings.Contains(te.Error(), "Chunk") {
					t.Fatalf("message = %q", te.Error())
				}
				if parts[len(parts)-1] != "abort" {
					t.Fatalf("last part = %q (%v)", parts[len(parts)-1], parts)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should keep toolMs active after the model finishes
func TestTSPortCore9_ToolMsActiveAfterModelFinishes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
			return &tstoStream{ctx: ctx, steps: tstoChunks(tstoToolCall("slow"), tstoFinish(types.FinishReasonToolCalls))}, nil
		})
		slow := tstoSlowTool("slow", func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			select {
			case <-time.After(200 * time.Millisecond):
				return "done", nil
			case <-ctx.Done():
				return nil, context.Cause(ctx)
			}
		})
		res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "test", Tools: []types.Tool{slow},
			Timeout: &TimeoutConfig{ToolMs: tstoMs(100), FirstChunk: tstoMs(50), PerChunk: tstoMs(50)}})
		if err != nil {
			t.Fatal(err)
		}
		_, chunks := r58FullStreamParts(t, res)
		if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
			t.Fatalf("model call aborted: %q", msg)
		}
		// Go carries a tool error as a tool-result part with ToolResult.Error set
		// (TS tool-error part).
		toolErrors := 0
		for _, c := range chunks {
			if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil && c.ToolResult.Error != nil {
				toolErrors++
			}
		}
		if toolErrors == 0 || chunks[len(chunks)-1].Type != provider.ChunkTypeFinish {
			t.Fatalf("tool errors = %d, last part = %v", toolErrors, chunks[len(chunks)-1].Type)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should clear output timers on ${terminal} before slow stream processing
func TestTSPortCore9_OutputTimersClearedOnTerminalBeforeSlowProcessing(t *testing.T) {
	for _, terminal := range []string{"finish", "error", "close"} {
		t.Run(terminal, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
					var steps []tstoStep
					switch terminal {
					case "finish":
						steps = tstoChunks(tstoFinish(types.FinishReasonStop))
					case "error":
						steps = tstoChunks(provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("provider error"), Text: "provider error"})
					default:
						steps = tstoChunks(tstoText("1", "Hello")...)
					}
					return &tstoStream{ctx: ctx, steps: steps}, nil
				})
				slow := func() { time.Sleep(100 * time.Millisecond) }
				res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "test",
					Timeout:   &TimeoutConfig{FirstChunk: tstoMs(50), PerChunk: tstoMs(50)},
					OnError:   func(context.Context, error) { slow() },
					OnStepEnd: func(context.Context, types.StepResult, interface{}) { slow() }})
				if err != nil {
					t.Fatal(err)
				}
				_ = res.ConsumeStream()
				if msg := tstoCauseMessage(m.ctx(0)); msg != "" {
					t.Fatalf("model call aborted by a timer: %q", msg)
				}
			})
		})
	}
}

func tstoErrChunk(msg string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New(msg), Text: msg}
}

func tstoTextAll(id, text string) []provider.StreamChunk {
	return append(tstoText(id, text), tstoFinish(types.FinishReasonStop))
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should give a ${retryKind} retry a fresh firstChunkMs budget
func TestTSPortCore9_RetryGetsFreshFirstChunkBudget(t *testing.T) {
	for _, kind := range []string{"stream", "callback"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
					if n == 1 {
						return &tstoStream{ctx: ctx, steps: tstoDelayed(40*time.Millisecond, tstoErrChunk("retryable stream error"))}, nil
					}
					return &tstoStream{ctx: ctx, steps: tstoDelayed(40*time.Millisecond, tstoTextAll("1", "Hello")...)}, nil
				})
				opts := StreamTextOptions{Model: model, Prompt: "test", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50), PerChunk: tstoMs(50)},
					Internal: tstoInstantRetry()}
				if kind == "stream" {
					opts.StreamRetries = intPtr(1)
					opts.OnError = tstoNoop
				} else {
					opts.StreamRetries = intPtr(0)
					opts.OnErrorRetry = func(context.Context, StreamTextOnErrorRetryEvent) bool { return true }
				}
				res, _ := tstoRun(t, opts)
				if m.calls() != 2 || tstoCauseMessage(m.ctx(1)) != "" || res.Text() != "Hello" {
					t.Fatalf("calls = %d, cause = %q, text = %q, err = %v", m.calls(), tstoCauseMessage(m.ctx(1)), res.Text(), res.Err())
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should start chunkMs only after output begins in the next ${continuation}
func TestTSPortCore9_ChunkMsStartsAfterOutputInNextContinuation(t *testing.T) {
	for _, continuation := range []string{"step", "retry"} {
		t.Run(continuation, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				var abortedAtOutput = "unset"
				model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
					if n == 1 {
						if continuation == "step" {
							return &tstoStream{ctx: ctx, steps: tstoChunks(tstoToolCall("slow"), tstoFinish(types.FinishReasonToolCalls))}, nil
						}
						return &tstoStream{ctx: ctx, steps: tstoChunks(append(tstoText("1", "Hello"), tstoErrChunk("retryable error"))...)}, nil
					}
					steps := []tstoStep{{delay: 100 * time.Millisecond, chunk: &provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "2"},
						before: func() { abortedAtOutput = tstoCauseMessage(ctx) }},
						{chunk: &provider.StreamChunk{Type: provider.ChunkTypeText, ID: "2", Text: "Next"}}, {hang: true}}
					return &tstoStream{ctx: ctx, steps: steps}, nil
				})
				slow := tstoSlowTool("slow", func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					select {
					case <-time.After(100 * time.Millisecond):
						return "done", nil
					case <-ctx.Done():
						return nil, context.Cause(ctx)
					}
				})
				retries := 0
				if continuation == "retry" {
					retries = 1
				}
				_, parts := tstoRun(t, StreamTextOptions{Model: model, Prompt: "test", Tools: []types.Tool{slow}, StopWhen: []StopCondition{IsStepCount(2)},
					Timeout: &TimeoutConfig{FirstChunk: tstoMs(150), PerChunk: tstoMs(50)}, StreamRetries: &retries, OnError: tstoNoop, Internal: tstoInstantRetry()})
				if m.calls() != 2 || abortedAtOutput != "" {
					t.Fatalf("calls = %d, aborted before the next output = %q", m.calls(), abortedAtOutput)
				}
				if got := tstoCauseMessage(m.ctx(1)); got != "Chunk timeout of 50ms exceeded" {
					t.Fatalf("cause = %q", got)
				}
				if parts[len(parts)-1] != "abort" {
					t.Fatalf("last part = %q (%v)", parts[len(parts)-1], parts)
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should re-arm firstChunkMs after retrying an attempt that produced output
func TestTSPortCore9_FirstChunkRearmedAfterRetryOfAttemptWithOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
			if n == 1 {
				return &tstoStream{ctx: ctx, steps: tstoChunks(append(tstoText("1", "Hello"), tstoErrChunk("retryable error"))...)}, nil
			}
			return &tstoStream{ctx: ctx, steps: []tstoStep{{hang: true}}}, nil
		})
		retries := 1
		tstoRun(t, StreamTextOptions{Model: model, Prompt: "test", Timeout: &TimeoutConfig{FirstChunk: tstoMs(50)}, StreamRetries: &retries, OnError: tstoNoop, Internal: tstoInstantRetry()})
		if m.calls() != 2 || tstoCauseMessage(m.ctx(1)) != "First chunk timeout of 50ms exceeded" {
			t.Fatalf("calls = %d, cause = %v", m.calls(), context.Cause(m.ctx(1)))
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should keep stepMs cumulative across ${retryKind} retries
func TestTSPortCore9_StepMsCumulativeAcrossRetries(t *testing.T) {
	for _, kind := range []string{"request", "stream"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &tstoModel{}
				retryable := &providererrors.ProviderError{Message: "retryable error", StatusCode: 429, ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
				model := m.model(func(n int, ctx context.Context) (provider.TextStream, error) {
					select {
					case <-time.After(40 * time.Millisecond):
					case <-ctx.Done():
						return nil, context.Cause(ctx)
					}
					if n == 1 {
						if kind == "request" {
							return nil, retryable
						}
						return &tstoStream{ctx: ctx, steps: tstoChunks(provider.StreamChunk{Type: provider.ChunkTypeError, Err: retryable, Text: "retryable error"})}, nil
					}
					return &tstoStream{ctx: ctx, steps: tstoChunks(tstoTextAll("1", "Hello")...)}, nil
				})
				opts := StreamTextOptions{Model: model, Prompt: "test", Timeout: &TimeoutConfig{PerStep: tstoMs(60), FirstChunk: tstoMs(50)},
					MaxRetries: intPtr(1), OnError: tstoNoop}
				if kind == "stream" {
					opts.StreamRetries = intPtr(1)
					opts.Internal = tstoInstantRetry()
				} else {
					opts.StreamRetries = intPtr(0)
				}
				tstoRun(t, opts)
				if m.calls() != 2 || tstoCauseMessage(m.ctx(1)) != "Step timeout of 60ms exceeded" {
					t.Fatalf("calls = %d, cause = %v", m.calls(), context.Cause(m.ctx(1)))
				}
			})
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText model output timeout boundaries > should keep chunkMs active during provider-executed tools without resetting on their results
func TestTSPortCore9_ChunkMsActiveDuringProviderExecutedTools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tstoModel{}
		model := m.model(func(_ int, ctx context.Context) (provider.TextStream, error) {
			call := tstoToolCall("slow")
			call.ToolCall.ProviderExecuted = true
			steps := tstoChunks(call)
			steps = append(steps,
				tstoStep{delay: 40 * time.Millisecond, chunk: &provider.StreamChunk{Type: provider.ChunkTypeToolResult,
					ToolResult: &types.ToolResult{ToolCallID: "call-1", ToolName: "slow", Result: "progress", Preliminary: true}}},
				tstoStep{hang: true})
			return &tstoStream{ctx: ctx, steps: steps}, nil
		})
		slow := types.Tool{Name: "slow", Parameters: map[string]interface{}{"type": "object"}, ProviderExecuted: true}
		tstoRun(t, StreamTextOptions{Model: model, Prompt: "test", Tools: []types.Tool{slow}, Timeout: &TimeoutConfig{PerChunk: tstoMs(50)}, OnError: tstoNoop})
		if got := tstoCauseMessage(m.ctx(0)); got != "Chunk timeout of 50ms exceeded" {
			t.Fatalf("cause = %q (%v)", got, context.Cause(m.ctx(0)))
		}
	})
}
