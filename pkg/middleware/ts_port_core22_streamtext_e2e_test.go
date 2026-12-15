package middleware_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The TS streaming middleware cases run `streamText({model: wrapLanguageModel(...)})` and compare
// result.stream / result.text. These end-to-end ports run the same wrapped model through ai.StreamText
// and compare the whole part sequence of the TS snapshot, including start, start-step, finish-step and finish.

func core22I64(v int64) *int64 { return &v }

// core22TestUsage is the TS testUsage of the three files (reasoning tokens 3 for extract-reasoning and
// simulate-streaming, 0 for extract-json).
func core22TestUsage(reasoning int64) *types.Usage {
	return &types.Usage{
		InputTokens:   core22I64(5),
		InputDetails:  &types.InputTokenDetails{NoCacheTokens: core22I64(5), CacheReadTokens: core22I64(0), CacheWriteTokens: core22I64(0)},
		OutputTokens:  core22I64(10),
		OutputDetails: &types.OutputTokenDetails{TextTokens: core22I64(10), ReasoningTokens: core22I64(reasoning)},
		TotalTokens:   core22I64(15),
	}
}

func core22UsageString(u *types.Usage) string {
	if u == nil {
		return "usage=nil"
	}
	p := func(v *int64) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprint(*v)
	}
	var in, out string
	if u.InputDetails != nil {
		in = fmt.Sprintf("noCache=%s,cacheRead=%s,cacheWrite=%s", p(u.InputDetails.NoCacheTokens), p(u.InputDetails.CacheReadTokens), p(u.InputDetails.CacheWriteTokens))
	}
	if u.OutputDetails != nil {
		out = fmt.Sprintf("text=%s,reasoning=%s", p(u.OutputDetails.TextTokens), p(u.OutputDetails.ReasoningTokens))
	}
	return fmt.Sprintf("in=%s(%s) out=%s(%s) total=%s", p(u.InputTokens), in, p(u.OutputTokens), out, p(u.TotalTokens))
}

// core22Parts runs the model through ai.StreamText and renders every part of the stream, with a watchdog.
func core22Parts(t *testing.T, model provider.LanguageModel, prompt string) ([]string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Prompt: prompt})
	if err != nil {
		t.Fatalf("StreamText: %v", err)
	}
	defer func() { _ = res.Close() }()
	var parts []string
	for c, err := range res.AllChunks(ctx) {
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
		switch c.Type {
		case provider.ChunkTypeStart, provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoningEnd:
			parts = append(parts, fmt.Sprintf("%s:%s", c.Type, c.ID))
		case provider.ChunkTypeStartStep:
			parts = append(parts, fmt.Sprintf("start-step warnings=%d", len(c.Warnings)))
		case provider.ChunkTypeText:
			parts = append(parts, fmt.Sprintf("text-delta:%s:%s", c.ID, c.Text))
		case provider.ChunkTypeReasoning:
			parts = append(parts, fmt.Sprintf("reasoning-delta:%s:%s", c.ID, c.Reasoning))
		case provider.ChunkTypeFinishStep:
			resp := "resp=nil"
			if c.Response != nil {
				resp = fmt.Sprintf("resp=%s/%s/%d", c.Response.ID, c.Response.ModelID, c.Response.Timestamp.Unix())
			}
			parts = append(parts, fmt.Sprintf("finish-step %s/%s %s %s performance=%v", c.FinishReason, c.RawFinishReason, resp, core22UsageString(c.Usage), c.Performance != nil))
		case provider.ChunkTypeFinish:
			parts = append(parts, fmt.Sprintf("finish %s/%s stoppedBy=%s %s", c.FinishReason, c.RawFinishReason, c.StoppedBy, core22UsageString(c.Usage)))
		default:
			parts = append(parts, "OTHER:"+string(c.Type))
		}
	}
	return parts, res.Text()
}

func core22StreamModel(chunks []provider.StreamChunk) provider.LanguageModel {
	return &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream(chunks), nil
	}}
}

func core22Meta() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.Unix(0, 0)}}
}

func core22Finish(reasoning int64) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: core22TestUsage(reasoning)}
}

// TS: packages/ai/src/middleware/extract-reasoning-middleware.test.ts :: extractReasoningMiddleware > wrapStream > should extract reasoning from split <think> tags
func TestTSPortCore22ExtractReasoningSplitThinkStreamText(t *testing.T) {
	// Same chunks as the TS case, through ai.StreamText. The TS snapshot is normalized by
	// normalizeStreamPerformance (all timings 0); Go timings are real, so only the presence of the
	// performance object is checked. Parts the TS snapshot has that Go does not compare: none missing;
	// "providerMetadata: undefined" and "request: {body,messages}" of start-step are not compared.
	chunks := []provider.StreamChunk{
		core22Meta(),
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "<think>"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "ana"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "lyzing the request"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "</think>"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Here"},
		{Type: provider.ChunkTypeText, ID: "1", Text: " is the response"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		core22Finish(3),
	}
	model := middleware.WrapLanguageModel(core22StreamModel(chunks),
		[]*middleware.LanguageModelMiddleware{middleware.ExtractReasoningMiddleware(&middleware.ExtractReasoningOptions{TagName: "think"})}, nil, nil)
	got, _ := core22Parts(t, model, "Hello, how can I help?")
	usage := "in=5(noCache=5,cacheRead=0,cacheWrite=0) out=10(text=10,reasoning=3) total=15"
	want := []string{
		"start:",
		"start-step warnings=0",
		"reasoning-start:reasoning-0",
		"reasoning-delta:reasoning-0:ana",
		"reasoning-delta:reasoning-0:lyzing the request",
		"reasoning-end:reasoning-0",
		"text-start:1",
		"text-delta:1:Here",
		"text-delta:1: is the response",
		"text-end:1",
		"finish-step stop/stop resp=id-0/mock-model-id/0 " + usage + " performance=true",
		"finish stop/stop stoppedBy=model " + usage,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parts\n got  %q\n want %q", got, want)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle fence split across multiple deltas
func TestTSPortCore22ExtractJSONSplitFenceStreamText(t *testing.T) {
	// The TS case asserts only `await result.text` toBe '{"value": "test"}' (no part snapshot). The Go
	// port asserts that text and also the whole part sequence the TS "should verify stream output
	// matches expected structure" case relies on (start, text-start, text-delta, text-end, finish): the
	// text deltas joined are the JSON, and the framing parts surround them. The split of the cleaned
	// text into deltas is not specified by TS and is not asserted.
	chunks := []provider.StreamChunk{
		core22Meta(),
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "`"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "``"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "json\n"},
		{Type: provider.ChunkTypeText, ID: "1", Text: `{"value": "test"}`},
		{Type: provider.ChunkTypeText, ID: "1", Text: "\n`"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "``"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		core22Finish(0),
	}
	model := middleware.WrapLanguageModel(core22StreamModel(chunks),
		[]*middleware.LanguageModelMiddleware{middleware.ExtractJSONMiddleware(nil)}, nil, nil)
	got, text := core22Parts(t, model, "Generate JSON")
	if text != `{"value": "test"}` {
		t.Fatalf("result.Text = %q", text)
	}
	var shape []string
	var joined strings.Builder
	for _, p := range got {
		if strings.HasPrefix(p, "text-delta:1:") {
			joined.WriteString(strings.TrimPrefix(p, "text-delta:1:"))
			if len(shape) == 0 || shape[len(shape)-1] != "text-delta" {
				shape = append(shape, "text-delta")
			}
			continue
		}
		if strings.HasPrefix(p, "finish-step") {
			p = "finish-step"
		}
		if strings.HasPrefix(p, "finish ") {
			p = "finish"
		}
		shape = append(shape, p)
	}
	wantShape := []string{"start:", "start-step warnings=0", "text-start:1", "text-delta", "text-end:1", "finish-step", "finish"}
	if !reflect.DeepEqual(shape, wantShape) {
		t.Fatalf("parts %q (shape %q), want %q", got, shape, wantShape)
	}
	if joined.String() != `{"value": "test"}` {
		t.Fatalf("joined deltas = %q", joined.String())
	}
}
