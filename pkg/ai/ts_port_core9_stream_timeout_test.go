package ai

import (
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stream-text-timeout.test.ts. TS runs most cases on fake timers; Go uses real
// time with the TS budgets. A model-call ctx stands for the TS abortSignal:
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
	}
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should re-arm firstChunkMs for each model-call step
func TestTSPortCore9_FirstChunkRearmsEachStep(t *testing.T) {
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
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should clear firstChunkMs when the provider stream errors
func TestTSPortCore9_FirstChunkClearedWhenProviderStreamErrors(t *testing.T) {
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
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText first chunk timeout > should clear firstChunkMs when the registered step stream is cancelled
func TestTSPortCore9_FirstChunkClearedWhenStepStreamStopped(t *testing.T) {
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
}

// TS: packages/ai/src/generate-text/stream-text-timeout.test.ts :: streamText chunk timeout > should not reset chunkMs for non-output %s chunks
func TestTSPortCore9_ChunkTimeoutNotResetByNonOutputChunks(t *testing.T) {
	for _, heartbeat := range []string{"raw", "ping"} {
		t.Run(heartbeat, func(t *testing.T) {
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
	}
}
