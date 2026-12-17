package telemetry_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/codes"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// l4Usage2 is streamTextTestUsage2: cache read and write 0, reasoning 10.
func l4Usage2() types.Usage {
	in, out, total, zero := int64(3), int64(10), int64(13), int64(0)
	return types.Usage{InputTokens: &in, OutputTokens: &out, TotalTokens: &total,
		InputDetails:  &types.InputTokenDetails{NoCacheTokens: &in, CacheReadTokens: &zero, CacheWriteTokens: &zero},
		OutputDetails: &types.OutputTokenDetails{TextTokens: &out, ReasoningTokens: &out}}
}

// l4TwoStepModel is the model of the two stopWhen rows: step 1 reasons and
// calls tool1, step 2 answers.
func l4TwoStepModel() *testutil.MockLanguageModel {
	model := l3Model()
	calls := 0
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		calls++
		u1, u2 := l4Usage(), l4Usage2()
		switch calls {
		case 1:
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}},
				{Type: provider.ChunkTypeReasoningStart, ID: "0"}, {Type: provider.ChunkTypeReasoning, ID: "0", Reasoning: "thinking"}, {Type: provider.ChunkTypeReasoningEnd, ID: "0"},
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: &u1}}), nil
		case 2:
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-1", ModelID: "mock-model-id", Timestamp: time.UnixMilli(1000)}},
				{Type: provider.ChunkTypeText, ID: "1", Text: "Hello, "}, {Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &u2}}), nil
		}
		return nil, context.DeadlineExceeded
	}
	return model
}

func l4RunTwoSteps(t *testing.T, name string, transforms []ai.StreamTransformFunc) {
	t.Helper()
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	l4Consume(t, ai.StreamTextOptions{Model: l4TwoStepModel(), Prompt: "test-input", Telemetry: tel, StopWhen: []ai.StopCondition{ai.IsStepCount(3)},
		ExperimentalTransform: transforms,
		Tools: l4StreamTool(func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "result1", nil
		})})
	l4Check(t, rec, l4Snapshot(t, name), nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText stopWhen (2 steps) > should record telemetry data for each step
func TestTSPortH4LegacyStreamTextTwoSteps(t *testing.T) {
	l4RunTwoSteps(t, "streamText stopWhen (2 steps) > should record telemetry data for each step", nil)
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry integration with streamText stopWhen (2 steps with transformed tool results) > should record telemetry data for each step
func TestTSPortH4LegacyStreamTextTwoStepsTransformedToolResults(t *testing.T) {
	upper := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil {
			r := *c.ToolResult
			if s, ok := r.Result.(string); ok {
				r.Result = strings.ToUpper(s)
			}
			in := map[string]interface{}{}
			for k, v := range r.Input {
				in[k] = v
			}
			if s, ok := in["value"].(string); ok {
				in["value"] = strings.ToUpper(s)
			}
			r.Input = in
			c.ToolResult = &r
		}
		return []provider.StreamChunk{c}
	}
	l4RunTwoSteps(t, "streamText stopWhen (2 steps with transformed tool results) > should record telemetry data for each step", []ai.StreamTransformFunc{upper})
}

func TestH4LegacyStreamTextTransformSpans(t *testing.T) {
	rec, tel := l4Run(t, func(o *telemetry.Options) { o.IsEnabled = telemetry.Bool(true) })
	model := l4StreamModel(l4StreamMeta(),
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "value"}, RawArguments: `{ "value": "value" }`}},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "world!"}, l4StreamFinish(`{"testProvider":{"testKey":"testValue"}}`))
	upper := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		switch {
		case c.Type == provider.ChunkTypeText:
			c.Text = strings.ToUpper(c.Text)
		case c.Type == provider.ChunkTypeReasoning:
			c.Reasoning = strings.ToUpper(c.Reasoning)
		case c.Type == provider.ChunkTypeToolCall && c.ToolCall != nil && !c.ToolCall.Dynamic:
			tc := *c.ToolCall
			tc.Arguments = map[string]interface{}{"value": strings.ToUpper(tc.Arguments["value"].(string))}
			c.ToolCall = &tc
		case c.Type == provider.ChunkTypeToolResult && c.ToolResult != nil:
			r := *c.ToolResult
			if s, ok := r.Result.(string); ok {
				r.Result = strings.ToUpper(s)
			}
			c.ToolResult = &r
		}
		return []provider.StreamChunk{c}
	}
	l4Consume(t, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, ExperimentalTransform: []ai.StreamTransformFunc{upper},
		Tools: l4StreamTool(func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return in["value"].(string) + "-result", nil
		})})
	// Everything but the tool input and result, which the red test
	// TestTSPortH4LegacyStreamTextTransformRed pins (Go runs the tool with the
	// untransformed arguments).
	l4Check(t, rec, l4Snapshot(t, "streamText transform > telemetry should record transformed data when enabled"), map[int]map[string]interface{}{
		2: {"ai.toolCall.args": l4Ignore, "ai.toolCall.result": l4Ignore}})
}

// l4AbortStream yields one text chunk, then fails with context.Canceled, as
// the TS mock stream errors with an AbortError after the abort.
type l4AbortStream struct {
	chunks []provider.StreamChunk
	abort  func()
	err    error
}

func (s *l4AbortStream) Next() (*provider.StreamChunk, error) {
	if len(s.chunks) > 0 {
		c := s.chunks[0]
		s.chunks = s.chunks[1:]
		return &c, nil
	}
	s.abort() // the TS mock calls abortController.abort() then errors the stream
	return nil, s.err
}
func (s *l4AbortStream) Read(p []byte) (int, error) { return 0, s.err }
func (s *l4AbortStream) Close() error               { return nil }
func (s *l4AbortStream) Err() error                 { return s.err }

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry > onAbort > closes streamText spans when AbortController aborts the stream
func TestTSPortH4LegacyAbortClosesStreamSpans(t *testing.T) {
	rec, tel := l4Run(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	model := l3Model()
	model.DoStreamFunc = func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return &l4AbortStream{chunks: []provider.StreamChunk{{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}}, abort: cancel, err: context.Canceled}, nil
	}
	res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: "test-input", Telemetry: tel, OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.ConsumeStream()
	type row struct {
		Name   string
		Ended  bool
		Status codes.Code
	}
	var got []row
	for _, s := range rec.Started() {
		got = append(got, row{s.Name(), !s.EndTime().IsZero(), s.Status().Code})
	}
	want := []row{{"ai.streamText", true, codes.Unset}, {"ai.streamText.doStream", true, codes.Unset}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spans = %+v, want %+v", got, want)
	}
}
