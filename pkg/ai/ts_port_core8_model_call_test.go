package ai

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stream-language-model-call.test.ts is a TS-internal unit with no exported Go
// twin: the Go per-step model call lives inside StreamText. Each case is
// ported at StreamText level: the TS `model-call-*` parts are observed through
// OnLanguageModelCallStart / OnLanguageModelCallEnd (events) and the content
// parts through FullStream. TS drives time with a mocked now(); Go uses the
// InternalOptions.now fake clock, set per chunk (ms since the clock base).

type tsp8Clock struct {
	mu   sync.Mutex
	base time.Time
	t    time.Time
}

func newTSP8Clock() *tsp8Clock {
	b := time.Unix(1_700_000_000, 0)
	return &tsp8Clock{base: b, t: b}
}
func (c *tsp8Clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *tsp8Clock) set(ms int64) {
	c.mu.Lock()
	c.t = c.base.Add(time.Duration(ms) * time.Millisecond)
	c.mu.Unlock()
}

// tsp8At is a chunk delivered when the fake clock reads At ms (At < 0 leaves
// the clock unchanged).
type tsp8At struct {
	At    int64
	Chunk provider.StreamChunk
}

type tsp8Stream struct {
	clock *tsp8Clock
	items []tsp8At
	i     int
}

func (s *tsp8Stream) Next() (*provider.StreamChunk, error) {
	if s.i >= len(s.items) {
		return nil, io.EOF
	}
	it := s.items[s.i]
	s.i++
	if it.At >= 0 {
		s.clock.set(it.At)
	}
	c := it.Chunk
	return &c, nil
}
func (s *tsp8Stream) Err() error   { return nil }
func (s *tsp8Stream) Close() error { return nil }

type tsp8Run struct {
	Result *StreamTextResult
	Parts  []provider.StreamChunk
	Starts []LanguageModelCallStartEvent
	Ends   []LanguageModelCallEndEvent
	Order  []string
}

// tsp8Go runs StreamText over one model step. The clock reads startAt when
// doStream is called (TS: first now()).
func tsp8Go(t *testing.T, opts StreamTextOptions, startAt int64, items []tsp8At) *tsp8Run {
	t.Helper()
	run := &tsp8Run{}
	clock := newTSP8Clock()
	var mu sync.Mutex
	opts.Model = &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		run.Order = append(run.Order, "doStream")
		mu.Unlock()
		clock.set(startAt)
		return &tsp8Stream{clock: clock, items: items}, nil
	}}
	if opts.Prompt == "" && opts.Messages == nil {
		opts.Prompt = "test prompt"
	}
	clock.set(startAt)
	if opts.Internal == nil {
		opts.Internal = &InternalOptions{}
	}
	opts.Internal.now = clock.now
	userStart, userEnd := opts.OnLanguageModelCallStart, opts.OnLanguageModelCallEnd
	opts.OnLanguageModelCallStart = func(ctx context.Context, e LanguageModelCallStartEvent) {
		mu.Lock()
		run.Order = append(run.Order, "onLanguageModelCallStart")
		run.Starts = append(run.Starts, e)
		mu.Unlock()
		if userStart != nil {
			userStart(ctx, e)
		}
	}
	opts.OnLanguageModelCallEnd = func(ctx context.Context, e LanguageModelCallEndEvent) {
		mu.Lock()
		run.Ends = append(run.Ends, e)
		mu.Unlock()
		if userEnd != nil {
			userEnd(ctx, e)
		}
	}
	if opts.OnError == nil {
		opts.OnError = func(context.Context, error) {}
	}
	r, parts := r73streamParts(t, opts)
	run.Result, run.Parts = r, parts
	mu.Lock()
	defer mu.Unlock()
	return run
}

func tsp8Chunks(cs ...provider.StreamChunk) []tsp8At {
	out := make([]tsp8At, len(cs))
	for i, c := range cs {
		out[i] = tsp8At{At: -1, Chunk: c}
	}
	return out
}

var tsp8Usage = &types.Usage{InputTokens: r71streamInt64(3), OutputTokens: r71streamInt64(10), TotalTokens: r71streamInt64(13),
	InputDetails: &types.InputTokenDetails{NoCacheTokens: r71streamInt64(3)}, OutputDetails: &types.OutputTokenDetails{TextTokens: r71streamInt64(10)}}

func tsp8Finish(reason types.FinishReason, raw string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: reason, RawFinishReason: raw, Usage: tsp8Usage}
}

func tsp8Weather() types.Tool {
	return types.Tool{Name: "testTool", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}, "additionalProperties": false},
		Execute: func(_ context.Context, a map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return a["value"].(string) + "-result", nil
		}}
}

func tsp8Names(parts []provider.StreamChunk) []string { return r73streamNames(parts) }

func tsp8Near(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// The usage numbers of the TS case: 3 in, 10 out, fake clock start 1000, first
// output 1250, finish 1600.
func tsp8CheckTimed(t *testing.T, e LanguageModelCallEndEvent) {
	t.Helper()
	p := e.Performance
	if p.ResponseTimeMs != 600 || p.TimeToFirstOutputMs == nil || *p.TimeToFirstOutputMs != 250 {
		t.Fatalf("performance = %+v (ttfo %v), want responseTimeMs 600, timeToFirstOutputMs 250", p, p.TimeToFirstOutputMs)
	}
	tsp8Near(t, "effectiveOutputTokensPerSecond", &p.EffectiveOutputTokensPerSecond, 16.666666666666668)
	tsp8Near(t, "outputTokensPerSecond", p.OutputTokensPerSecond, 28.571428571428573)
	tsp8Near(t, "inputTokensPerSecond", p.InputTokensPerSecond, 12)
	tsp8Near(t, "effectiveTotalTokensPerSecond", &p.EffectiveTotalTokensPerSecond, 21.666666666666668)
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > model-call callbacks > should call onLanguageModelCallStart before doStream
func TestTSPortCore8_ModelCallStartBeforeDoStream(t *testing.T) {
	high := types.ReasoningHigh
	mt, temp, topP, topK, pp, fp, seed := 128, 0.7, 0.9, 40, 0.2, 0.1, 123
	run := tsp8Go(t, StreamTextOptions{
		MaxTokens: &mt, Temperature: &temp, TopP: &topP, TopK: &topK, PresencePenalty: &pp, FrequencyPenalty: &fp,
		StopSequences: []string{"stop"}, Seed: &seed, Reasoning: &high,
		Tools:    []types.Tool{tsp8Weather()},
		Internal: &InternalOptions{GenerateCallID: func() string { return "test-telemetry-call-id" }},
	}, 0, tsp8Chunks(tsp8Finish(types.FinishReasonStop, "stop")))
	if !reflect.DeepEqual(run.Order, []string{"onLanguageModelCallStart", "doStream"}) {
		t.Fatalf("order = %v", run.Order)
	}
	if len(run.Starts) != 1 {
		t.Fatalf("starts = %d", len(run.Starts))
	}
	e := run.Starts[0]
	if e.CallID != "test-telemetry-call-id" || e.Provider != "mock-provider" || e.ModelID != "mock-model-id" || e.Instructions != "" {
		t.Fatalf("event = %+v", e)
	}
	if e.MaxOutputTokens == nil || *e.MaxOutputTokens != 128 || e.Temperature == nil || *e.Temperature != 0.7 || e.TopP == nil || *e.TopP != 0.9 ||
		e.TopK == nil || *e.TopK != 40 || e.PresencePenalty == nil || *e.PresencePenalty != 0.2 || e.FrequencyPenalty == nil || *e.FrequencyPenalty != 0.1 ||
		e.Seed == nil || *e.Seed != 123 || e.Reasoning == nil || *e.Reasoning != types.ReasoningHigh || !reflect.DeepEqual(e.StopSequences, []string{"stop"}) {
		t.Fatalf("settings = %+v", e)
	}
	if len(e.Messages) != 1 || e.Messages[0].Role != types.RoleUser || userText(e.Messages[0]) != "test prompt" {
		t.Fatalf("messages = %+v", e.Messages)
	}
	if len(e.Tools) != 1 || e.Tools[0].Name != "testTool" {
		t.Fatalf("tools = %+v", e.Tools)
	}
	got, _ := json.Marshal(e.Tools[0].Parameters)
	if string(got) != `{"additionalProperties":false,"properties":{"value":{"type":"string"}},"required":["value"],"type":"object"}` {
		t.Fatalf("tool input schema = %s", got)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > model-call callbacks > should generate a consistent callId when one is not provided
func TestTSPortCore8_ModelCallGeneratedCallIDConsistent(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{
		Internal: &InternalOptions{GenerateID: func() string { return "aitxt-generated-response-id" }, GenerateCallID: func() string { return "call-generated-call-id" }},
	}, 0, tsp8Chunks(tsp8Finish(types.FinishReasonStop, "stop")))
	if len(run.Starts) != 1 || len(run.Ends) != 1 {
		t.Fatalf("starts = %d, ends = %d", len(run.Starts), len(run.Ends))
	}
	s, e := run.Starts[0], run.Ends[0]
	if s.CallID != "call-generated-call-id" || e.CallID != s.CallID || s.Instructions != "" || s.ModelID != "mock-model-id" || s.Provider != "mock-provider" || len(s.Tools) != 0 {
		t.Fatalf("start = %+v\nend callID = %q", s, e.CallID)
	}
	if len(s.Messages) != 1 || userText(s.Messages[0]) != "test prompt" {
		t.Fatalf("messages = %+v", s.Messages)
	}
	tsp8CheckEmptyEnd(t, e, "aitxt-generated-response-id")
}

func tsp8CheckEmptyEnd(t *testing.T, e LanguageModelCallEndEvent, responseID string) {
	t.Helper()
	p := e.Performance
	if len(e.Content) != 0 || e.FinishReason != types.FinishReasonStop || e.ModelID != "mock-model-id" || e.Provider != "mock-provider" || e.ResponseID != responseID {
		t.Fatalf("end = %+v", e)
	}
	if p.ResponseTimeMs != 0 || p.EffectiveOutputTokensPerSecond != 0 || p.EffectiveTotalTokensPerSecond != 0 || p.InputTokensPerSecond != nil || p.OutputTokensPerSecond != nil || p.TimeToFirstOutputMs != nil || p.TimeBetweenOutputChunksMs != nil {
		t.Fatalf("performance = %+v", p)
	}
	u := e.Usage
	if u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 10 || u.TotalTokens == nil || *u.TotalTokens != 13 ||
		u.InputDetails == nil || u.InputDetails.NoCacheTokens == nil || *u.InputDetails.NoCacheTokens != 3 || u.InputDetails.CacheReadTokens != nil || u.InputDetails.CacheWriteTokens != nil ||
		u.OutputDetails == nil || u.OutputDetails.TextTokens == nil || *u.OutputDetails.TextTokens != 10 || u.OutputDetails.ReasoningTokens != nil {
		t.Fatalf("usage = %+v", u)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > model-call callbacks > should generate a responseId when the provider does not send one
func TestTSPortCore8_ModelCallGeneratedResponseID(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{
		Internal: &InternalOptions{GenerateID: func() string { return "aitxt-generated-response-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
	}, 0, tsp8Chunks(tsp8Finish(types.FinishReasonStop, "stop")))
	if len(run.Ends) != 1 || run.Ends[0].CallID != "test-telemetry-call-id" {
		t.Fatalf("ends = %+v", run.Ends)
	}
	tsp8CheckEmptyEnd(t, run.Ends[0], "aitxt-generated-response-id")
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > model-call callbacks > should call onLanguageModelCallEnd with parsed model-call content
func TestTSPortCore8_ModelCallEndParsedContent(t *testing.T) {
	// TS times: 1000 (start), then each output chunk and the finish at 1000
	// would give 0 ms; the TS mock now() returns 0 throughout.
	run := tsp8Go(t, StreamTextOptions{
		Tools:    []types.Tool{tsp8Weather()},
		Internal: &InternalOptions{GenerateCallID: func() string { return "test-telemetry-call-id" }},
	}, 0, tsp8Chunks(
		provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1", Timestamp: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), ModelID: "response-model"}},
		provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text-1"},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "Hello "},
		provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "world"},
		provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1"},
		provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "hello" }`}},
		tsp8Finish(types.FinishReasonToolCalls, ""),
	))
	if len(run.Ends) != 1 {
		t.Fatalf("ends = %d", len(run.Ends))
	}
	e := run.Ends[0]
	if e.CallID != "test-telemetry-call-id" || e.FinishReason != types.FinishReasonToolCalls || e.ModelID != "response-model" || e.Provider != "mock-provider" || e.ResponseID != "response-1" {
		t.Fatalf("end = %+v", e)
	}
	if len(e.Content) != 2 {
		t.Fatalf("content = %#v", e.Content)
	}
	if tc, ok := e.Content[0].(types.TextContent); !ok || tc.Text != "Hello world" {
		t.Fatalf("content[0] = %#v", e.Content[0])
	}
	call, ok := e.Content[1].(types.ToolCallContent)
	if !ok || call.ToolCallID != "call-1" || call.ToolName != "testTool" || !reflect.DeepEqual(call.Arguments, map[string]interface{}{"value": "hello"}) || call.ProviderExecuted || call.Title != "" || call.ProviderMetadata != nil {
		t.Fatalf("content[1] = %#v", e.Content[1])
	}
	p := e.Performance
	if p.ResponseTimeMs != 0 || p.TimeToFirstOutputMs == nil || *p.TimeToFirstOutputMs != 0 || p.InputTokensPerSecond == nil || *p.InputTokensPerSecond != 0 || p.OutputTokensPerSecond == nil || *p.OutputTokensPerSecond != 0 ||
		p.EffectiveOutputTokensPerSecond != 0 || p.EffectiveTotalTokensPerSecond != 0 {
		t.Fatalf("performance = %+v", p)
	}
	if g := p.TimeBetweenOutputChunksMs; g == nil || *g != (types.OutputChunkTimingStats{}) {
		t.Fatalf("timeBetweenOutputChunksMs = %+v", g)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > text parts > should measure time to first output from text deltas
func TestTSPortCore8_TimeToFirstOutputFromTextDeltas(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 1000, []tsp8At{
		{-1, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}},
		{1250, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "text"}},
		{-1, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"}},
		{1600, tsp8Finish(types.FinishReasonStop, "stop")},
	})
	if len(run.Ends) != 1 {
		t.Fatalf("ends = %d", len(run.Ends))
	}
	tsp8CheckTimed(t, run.Ends[0])
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > text parts > should measure time between output chunks from text deltas
func TestTSPortCore8_TimeBetweenOutputChunksFromTextDeltas(t *testing.T) {
	d := func(at int64, s string) tsp8At {
		return tsp8At{at, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: s}}
	}
	run := tsp8Go(t, StreamTextOptions{}, 1000, []tsp8At{
		{-1, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}},
		d(1100, "a"), d(1200, "b"), d(1500, "c"), d(1600, "d"), d(2000, "e"), d(2500, "f"),
		{-1, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"}},
		{2500, tsp8Finish(types.FinishReasonStop, "stop")},
	})
	g := run.Ends[0].Performance.TimeBetweenOutputChunksMs
	want := types.OutputChunkTimingStats{Min: 100, P10: 100, Median: 300, Avg: 280, P90: 500, Max: 500}
	if g == nil || *g != want {
		t.Fatalf("timeBetweenOutputChunksMs = %+v, want %+v", g, want)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > text parts > should measure time between all output chunk types
func TestTSPortCore8_TimeBetweenAllOutputChunkTypes(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{{Name: "testTool", Parameters: tsp8Weather().Parameters}}}, 1000, []tsp8At{
		{-1, provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "1"}},
		{1100, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: "text"}},
		{1300, provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "ZmlsZQ=="}}}},
		{1600, provider.StreamChunk{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &types.ReasoningFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "cmVhc29uaW5n"}}}},
		{2000, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}}},
		{2500, tsp8Finish(types.FinishReasonToolCalls, "tool-calls")},
	})
	p := run.Ends[0].Performance
	want := types.OutputChunkTimingStats{Min: 200, P10: 200, Median: 300, Avg: 300, P90: 400, Max: 400}
	if p.TimeToFirstOutputMs == nil || *p.TimeToFirstOutputMs != 100 || p.TimeBetweenOutputChunksMs == nil || *p.TimeBetweenOutputChunksMs != want {
		t.Fatalf("ttfo = %v, timeBetweenOutputChunksMs = %+v, want 100 and %+v", p.TimeToFirstOutputMs, p.TimeBetweenOutputChunksMs, want)
	}
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > reasoning parts > should measure time to first output from reasoning-file parts
func TestTSPortCore8_TimeToFirstOutputFromReasoningFile(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 1000, []tsp8At{
		{1250, provider.StreamChunk{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &types.ReasoningFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "cmVhc29uaW5n"}}}},
		{1600, tsp8Finish(types.FinishReasonStop, "stop")},
	})
	tsp8CheckTimed(t, run.Ends[0])
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > file parts > should measure time to first output from file parts
func TestTSPortCore8_TimeToFirstOutputFromFile(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{}, 1000, []tsp8At{
		{1250, provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "SGVsbG8gV29ybGQ="}}}},
		{1600, tsp8Finish(types.FinishReasonStop, "stop")},
	})
	tsp8CheckTimed(t, run.Ends[0])
}

// TS: packages/ai/src/generate-text/stream-language-model-call.test.ts :: streamLanguageModelCall > tool-call parts > should measure time to first output from tool-call parts
func TestTSPortCore8_TimeToFirstOutputFromToolCall(t *testing.T) {
	run := tsp8Go(t, StreamTextOptions{Tools: []types.Tool{{Name: "testTool", Parameters: tsp8Weather().Parameters}}}, 1000, []tsp8At{
		{1250, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "testTool", RawArguments: `{ "value": "test" }`}}},
		{1600, tsp8Finish(types.FinishReasonToolCalls, "tool-calls")},
	})
	tsp8CheckTimed(t, run.Ends[0])
}

var _ = strings.TrimSpace
