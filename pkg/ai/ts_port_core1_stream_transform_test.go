package ai

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func tsPortCore1TransformRun(t *testing.T, opts StreamTextOptions) *StreamTextResult {
	t.Helper()
	opts.Prompt = "test-input"
	if opts.Model == nil {
		opts.Model = r71streamModel(nil, r87cstreambDefaultStream())
	}
	if opts.ExperimentalTransform == nil {
		opts.ExperimentalTransform = []StreamTransformFunc{r72streamUpperTransform}
	}
	return r71streamRun(t, opts)
}

func tsPortCore1HelloToolCall() []provider.StreamChunk {
	return r87cstreambJoin(r87cstreambText("1", "Hello, ", "world!"),
		[]provider.StreamChunk{r87cstreambCall("call-1", "tool1", `{ "value": "value" }`), r87cstreambFinish(types.FinishReasonStop, "stop")})
}

func tsPortCore1Tool1() types.Tool {
	return types.Tool{Name: "tool1", Parameters: r71streamValueSchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "result1", nil
	}}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.text should be transformed
func TestTSPortCore1_TransformResultText(t *testing.T) {
	if got := tsPortCore1TransformRun(t, StreamTextOptions{}).Text(); got != "HELLO, WORLD!" {
		t.Fatalf("text = %q", got)
	}
}

func TestTSPortCore1_TransformFinishReasonAndTotalUsage(t *testing.T) {
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.totalUsage should be transformed
	t.Run("result.totalUsage should be transformed", func(t *testing.T) {
		in, out := int64(200), int64(300)
		r := tsPortCore1TransformRun(t, StreamTextOptions{
			Model: r71streamModel(nil, r87cstreambJoin(r87cstreambText("1", "Hello"), []provider.StreamChunk{r87cstreambFinish(types.FinishReasonStop, "stop")})),
			ExperimentalTransform: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeFinish {
					c.Usage = &types.Usage{InputTokens: &in, OutputTokens: &out,
						InputDetails:  &types.InputTokenDetails{NoCacheTokens: &in},
						OutputDetails: &types.OutputTokenDetails{TextTokens: &out}}
				}
				return []provider.StreamChunk{c}
			}},
		})
		// TS totalTokens is undefined here; Go leaves the unset field out.
		r87cstreambAssert(t, "totalUsage", r.TotalUsage(), `{"inputTokenDetails":{"noCacheTokens":200},"inputTokens":200,"outputTokenDetails":{"textTokens":300},"outputTokens":300}`)
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.finishReason should be transformed
	t.Run("result.finishReason should be transformed", func(t *testing.T) {
		r := tsPortCore1TransformRun(t, StreamTextOptions{
			Model: r71streamModel(nil, r87cstreambJoin(r87cstreambText("1", "Hello"), []provider.StreamChunk{r87cstreambFinish(types.FinishReasonLength, "raw-length")})),
			ExperimentalTransform: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeFinish {
					c.FinishReason = types.FinishReasonStop
				}
				return []provider.StreamChunk{c}
			}},
		})
		if got := r.FinishReason(); got != types.FinishReasonStop {
			t.Fatalf("finishReason = %q", got)
		}
	})
}

func TestTSPortCore1_TransformToolCallsAndResults(t *testing.T) {
	r := tsPortCore1TransformRun(t, StreamTextOptions{Model: r71streamModel(nil, tsPortCore1HelloToolCall()), Tools: []types.Tool{tsPortCore1Tool1()}})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.toolCalls should be transformed
	t.Run("result.toolCalls should be transformed", func(t *testing.T) {
		var calls []interface{}
		for i := range r.ToolCalls() {
			calls = append(calls, r87cstreambToolCall(&r.ToolCalls()[i]))
		}
		r87cstreambAssert(t, "toolCalls", calls, `[{"input":{"value":"VALUE"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]`)
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.toolResults should be transformed
	t.Run("result.toolResults should be transformed", func(t *testing.T) {
		var results []interface{}
		for _, tr := range r.ToolResults() {
			results = append(results, r87cstreambToolResult(tr))
		}
		r87cstreambAssert(t, "toolResults", results, `[{"dynamic":false,"input":{"value":"VALUE"},"output":"RESULT1","toolCallId":"call-1","toolName":"tool1","type":"tool-result"}]`)
	})
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with base transformation > result.providerMetadata should be transformed
func TestTSPortCore1_TransformProviderMetadata(t *testing.T) {
	fin := r87cstreambFinish(types.FinishReasonStop, "stop")
	fin.ProviderMetadata = r87cstreamRawMD(`{"testProvider":{"testKey":"testValue"}}`)
	r := tsPortCore1TransformRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambJoin([]provider.StreamChunk{r87cstreambMeta("id-0")}, r87cstreambText("1", "Hello"), []provider.StreamChunk{fin}))})
	if got := string(r.ProviderMetadata()); got != `{"testProvider":{"testKey":"TEST VALUE"}}` {
		t.Fatalf("providerMetadata = %s", got)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with multiple transformations > should transform the stream
func TestTSPortCore1_TransformMultiple(t *testing.T) {
	addComma := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeText {
			c.Text = strings.ToUpper(c.Text) + ","
		}
		return []provider.StreamChunk{c}
	}
	omitComma := func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type == provider.ChunkTypeText {
			c.Text = strings.ReplaceAll(c.Text, ",", "")
		}
		return []provider.StreamChunk{c}
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, r87cstreambDefaultStream()), Prompt: "test-input",
		ExperimentalTransform: []StreamTransformFunc{addComma, omitComma}})
	if err != nil {
		t.Fatal(err)
	}
	if got := r87cstreambTextStream(t, r); !reflect.DeepEqual(got, []string{"HELLO", " ", "WORLD!"}) {
		t.Fatalf("textStream = %q", got)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.transform > with transformation that aborts stream > stream should stop when STOP token is encountered
func TestTSPortCore1_TransformStopStream(t *testing.T) {
	stopWord := func(ctx context.Context, c provider.StreamChunk) []provider.StreamChunk {
		if c.Type != provider.ChunkTypeText || !strings.Contains(c.Text, "STOP") {
			return []provider.StreamChunk{c}
		}
		if stop, ok := StreamTransformStopFromContext(ctx); ok {
			stop()
		}
		return []provider.StreamChunk{
			{Type: provider.ChunkTypeFinishStep, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}, Response: &types.StepResponse{ID: "response-id", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0).UTC()}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}},
		}
	}
	nullUsage := &types.Usage{}
	r, err := StreamText(context.Background(), StreamTextOptions{Prompt: "test-input", ExperimentalTransform: []StreamTransformFunc{stopWord},
		Model: r71streamModel(nil, r87cstreambJoin([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}}, r87cstreambText("1", "Hello, ", "STOP", " World"),
			[]provider.StreamChunk{{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: nullUsage}}))})
	if err != nil {
		t.Fatal(err)
	}
	var parts []provider.StreamChunk
	s := r.Stream()
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		parts = append(parts, *c)
	}
	r87cstreambAssert(t, "stream", r87cstreambParts(parts), `[
		{"type":"start"},{"request":{},"type":"start-step","warnings":[]},{"id":"1","type":"text-start"},{"id":"1","text":"Hello, ","type":"text-delta"},
		{"finishReason":"stop","response":{"id":"response-id","modelId":"mock-model-id","timestamp":"1970-01-01T00:00:00.000Z"},"type":"finish-step","usage":{}},
		{"finishReason":"stop","totalUsage":{},"type":"finish"}]`)
}
