package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// stream-text-with-minimal-retention.test.ts ports. The TS describe.each runs
// every "%s behavior" case on streamText and on streamTextLowMemory; here each
// of those cases runs as a subtest per facade (StreamText, StreamTextLowMemory).
// Go idiom: results are values read after the stream ends (no promises), and
// the low-memory result exposes Stream() (all parts) instead of textStream.

type tsp8Facade struct {
	Name    string
	Result  *StreamTextResult // the engine result (inner of the low-memory facade)
	Stream  func() provider.TextStream
	UI      func(opts UIMessageStreamResultOptions) (<-chan UIMessageChunk, <-chan error)
	Pipe    func(w *bytes.Buffer) error
	Consume func() error
	Elems   func(schema schema.Schema) (<-chan ElementStreamResult[map[string]float64], error)
}

func tsp8Each(t *testing.T, mk func() StreamTextOptions, run func(t *testing.T, f tsp8Facade)) {
	t.Helper()
	t.Run("StreamText", func(t *testing.T) {
		r, err := StreamText(context.Background(), mk())
		if err != nil {
			t.Fatal(err)
		}
		run(t, tsp8Facade{Name: "StreamText", Result: r,
			Stream:  r.FullStream,
			Consume: r.ConsumeStream,
			UI: func(o UIMessageStreamResultOptions) (<-chan UIMessageChunk, <-chan error) {
				return r.ToUIMessageStream(context.Background(), o)
			},
			Pipe: func(w *bytes.Buffer) error { return r.PipeTextStreamToResponse(context.Background(), w) },
			Elems: func(s schema.Schema) (<-chan ElementStreamResult[map[string]float64], error) {
				return ElementStream(r, ElementStreamOptions[map[string]float64]{ElementSchema: s}), nil
			}})
	})
	t.Run("StreamTextLowMemory", func(t *testing.T) {
		s, err := StreamTextLowMemory(context.Background(), mk())
		if err != nil {
			t.Fatal(err)
		}
		run(t, tsp8Facade{Name: "StreamTextLowMemory", Result: s.r,
			Stream: func() provider.TextStream {
				st, err := s.Stream()
				if err != nil {
					t.Fatal(err)
				}
				return st
			},
			Consume: s.ConsumeStream,
			UI: func(o UIMessageStreamResultOptions) (<-chan UIMessageChunk, <-chan error) {
				c, e, err := s.ToUIMessageStream(context.Background(), o)
				if err != nil {
					t.Fatal(err)
				}
				return c, e
			},
			Pipe: func(w *bytes.Buffer) error { return s.PipeTextStreamToResponse(context.Background(), w) },
			Elems: func(sc schema.Schema) (<-chan ElementStreamResult[map[string]float64], error) {
				return ElementStreamSingleConsumer[map[string]float64](s, ElementStreamOptions[map[string]float64]{ElementSchema: sc})
			}})
	})
}

func tsp8Drain(s provider.TextStream) []provider.StreamChunk {
	var out []provider.StreamChunk
	for {
		c, err := s.Next()
		if err != nil {
			return out
		}
		out = append(out, *c)
	}
}

func tsp8TextOnly(parts []provider.StreamChunk) []string {
	var out []string
	for _, p := range parts {
		if p.Type == provider.ChunkTypeText {
			out = append(out, p.Text)
		}
	}
	return out
}

// tsp8MRModel returns one step per call: the usage of the TS file is
// 3 in / 2 out.
var tsp8MRUsage = &types.Usage{InputTokens: r71streamInt64(3), OutputTokens: r71streamInt64(2)}

func tsp8MRFinish(r types.FinishReason) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: r, RawFinishReason: string(r), Usage: tsp8MRUsage}
}

func tsp8MRText(text string) []provider.StreamChunk {
	return []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text"}, {Type: provider.ChunkTypeText, ID: "text", Text: text}, {Type: provider.ChunkTypeTextEnd, ID: "text"}}
}

func tsp8MRSteps(prompts *[][]types.Message, steps ...[]provider.StreamChunk) *testutil.MockLanguageModel {
	var mu sync.Mutex
	n := 0
	return &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", ToolSupport: true,
		DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			mu.Lock()
			defer mu.Unlock()
			if prompts != nil {
				*prompts = append(*prompts, append([]types.Message(nil), o.Prompt.Messages...))
			}
			i := n
			n++
			return testutil.NewMockTextStream(append([]provider.StreamChunk(nil), steps[i]...)), nil
		}}
}

func tsp8Cat(parts ...[]provider.StreamChunk) []provider.StreamChunk {
	var out []provider.StreamChunk
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > executes tools and sends complete history into the next step
func TestTSPortCore8_MRExecutesToolsAndSendsHistory(t *testing.T) {
	var executes atomic.Int32
	var prompts [][]types.Message
	var mu sync.Mutex
	var stepTexts []string
	tsp8Each(t, func() StreamTextOptions {
		prompts = nil
		executes.Store(0)
		stepTexts = nil
		return StreamTextOptions{
			Model: tsp8MRSteps(&prompts,
				tsp8Cat(tsp8MRText("Checking."), []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call", ToolName: "weather", RawArguments: `{"city":"Paris"}`}}, tsp8MRFinish(types.FinishReasonToolCalls)}),
				tsp8Cat(tsp8MRText("It is sunny."), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})),
			Prompt: "Weather?", StopWhen: []StopCondition{IsStepCount(2)}, OnError: func(context.Context, error) {},
			Tools: []types.Tool{{Name: "weather", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
				Execute: func(_ context.Context, a map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
					executes.Add(1)
					return a["city"].(string) + ": sunny", nil
				}}},
			OnStepEnd: func(_ context.Context, s types.StepResult, _ interface{}) {
				mu.Lock()
				stepTexts = append(stepTexts, s.Text)
				mu.Unlock()
			},
		}
	}, func(t *testing.T, f tsp8Facade) {
		parts := tsp8Drain(f.Stream())
		var sawCall, sawResult bool
		for _, p := range parts {
			if p.Type == provider.ChunkTypeToolCall && p.ToolCall.ToolName == "weather" && reflect.DeepEqual(p.ToolCall.Arguments, map[string]interface{}{"city": "Paris"}) {
				sawCall = true
			}
			if p.Type == provider.ChunkTypeToolResult && p.ToolResult.Result == "Paris: sunny" {
				sawResult = true
			}
		}
		if executes.Load() != 1 || !sawCall || !sawResult {
			t.Fatalf("executes = %d, call = %v, result = %v", executes.Load(), sawCall, sawResult)
		}
		if len(prompts) != 2 {
			t.Fatalf("model calls = %d", len(prompts))
		}
		found := false
		for _, m := range prompts[1] {
			if m.Role == types.RoleAssistant {
				for _, c := range m.Content {
					if tc, ok := c.(types.TextContent); ok && tc.Text == "Checking." {
						found = true
					}
				}
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if !found || !reflect.DeepEqual(stepTexts, []string{"Checking.", "It is sunny."}) {
			t.Fatalf("assistant history has text = %v, step texts = %q", found, stepTexts)
		}
		u := f.Result.TotalUsage()
		if u.InputTokens == nil || *u.InputTokens != 6 || u.OutputTokens == nil || *u.OutputTokens != 4 || f.Result.FinishReason() != types.FinishReasonStop {
			t.Fatalf("total usage = %+v, finish = %q", u, f.Result.FinishReason())
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > preserves approval requests and does not execute an unapproved tool
func TestTSPortCore8_MRApprovalRequest(t *testing.T) {
	var executes atomic.Int32
	tsp8Each(t, func() StreamTextOptions {
		executes.Store(0)
		return StreamTextOptions{
			Model:  tsp8MRSteps(nil, []provider.StreamChunk{{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call", ToolName: "action", RawArguments: `{}`}}, tsp8MRFinish(types.FinishReasonToolCalls)}),
			Prompt: "Act", OnError: func(context.Context, error) {},
			Tools: []types.Tool{{Name: "action", Parameters: map[string]interface{}{"type": "object"}, ToolApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					executes.Add(1)
					return "done", nil
				}}},
		}
	}, func(t *testing.T, f tsp8Facade) {
		parts := tsp8Drain(f.Stream())
		found := false
		for _, p := range parts {
			if p.Type == provider.ChunkTypeToolApprovalRequest && p.ToolApprovalRequest != nil && p.ToolApprovalRequest.ToolCall.ToolName == "action" {
				found = true
			}
		}
		if !found || executes.Load() != 0 {
			t.Fatalf("approval request = %v, executes = %d", found, executes.Load())
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > delivers complete lifecycle callback content in order
func TestTSPortCore8_MRLifecycleCallbacks(t *testing.T) {
	var mu sync.Mutex
	var events []string
	var errs []string
	add := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	fail := func(s string) { mu.Lock(); errs = append(errs, s); mu.Unlock() }
	tsp8Each(t, func() StreamTextOptions {
		events, errs = nil, nil
		return StreamTextOptions{
			Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})), Prompt: "test",
			OnStart:                  func(context.Context, OnStartEvent) { add("start") },
			OnLanguageModelCallStart: func(context.Context, LanguageModelCallStartEvent) { add("model-start") },
			OnLanguageModelCallEnd: func(_ context.Context, e LanguageModelCallEndEvent) {
				ok := false
				for _, c := range e.Content {
					if tc, isText := c.(types.TextContent); isText && tc.Text == "hello" {
						ok = true
					}
				}
				if !ok {
					fail("model-end content lacks text hello")
				}
				add("model-end")
			},
			OnStepEnd: func(_ context.Context, s types.StepResult, _ interface{}) {
				if s.Text != "hello" {
					fail("step text " + s.Text)
				}
				add("step-end")
			},
			OnEndEvent: func(_ context.Context, e OnFinishEvent) {
				if e.Text != "hello" {
					fail("end text " + e.Text)
				}
				add("end")
			},
		}
	}, func(t *testing.T, f tsp8Facade) {
		if got := tsp8TextOnly(tsp8Drain(f.Stream())); !reflect.DeepEqual(got, []string{"hello"}) {
			t.Fatalf("text stream = %q", got)
		}
		f.Result.ReadAll()
		mu.Lock()
		defer mu.Unlock()
		if !reflect.DeepEqual(events, []string{"start", "model-start", "model-end", "step-end", "end"}) || len(errs) != 0 {
			t.Fatalf("events = %v, problems = %v", events, errs)
		}
	})
}

type tsp8MRIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu       sync.Mutex
	endText  []string
	callEnds [][]types.ContentPart
}

func (i *tsp8MRIntegration) OnFinish(_ context.Context, e telemetry.TelemetryFinishEvent) {
	i.mu.Lock()
	i.endText = append(i.endText, e.Text)
	i.mu.Unlock()
}

func (i *tsp8MRIntegration) OnLanguageModelCallEnd(_ context.Context, e telemetry.LanguageModelCallEndEvent) {
	i.mu.Lock()
	if c, ok := e.Content.([]types.ContentPart); ok {
		i.callEnds = append(i.callEnds, c)
	} else {
		i.callEnds = append(i.callEnds, nil)
	}
	i.mu.Unlock()
}

func tsp8HasText(parts []types.ContentPart, text string) bool {
	for _, c := range parts {
		if tc, ok := c.(types.TextContent); ok && tc.Text == text {
			return true
		}
	}
	return false
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > preserves per-call telemetry completion events and their content
func TestTSPortCore8_MRPerCallTelemetry(t *testing.T) {
	var integ *tsp8MRIntegration
	tsp8Each(t, func() StreamTextOptions {
		integ = &tsp8MRIntegration{}
		return StreamTextOptions{
			Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})), Prompt: "test",
			Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{integ}},
		}
	}, func(t *testing.T, f tsp8Facade) {
		if err := f.Consume(); err != nil {
			t.Fatal(err)
		}
		f.Result.ReadAll()
		integ.mu.Lock()
		defer integ.mu.Unlock()
		if len(integ.endText) != 1 || integ.endText[0] != "hello" {
			t.Fatalf("onEnd texts = %q", integ.endText)
		}
		if len(integ.callEnds) != 1 || !tsp8HasText(integ.callEnds[0], "hello") {
			t.Fatalf("model call end contents = %#v", integ.callEnds)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > supports structured partial output and parsed output in onEnd
func TestTSPortCore8_MRStructuredPartialOutput(t *testing.T) {
	// Go has no partialOutputStream: the partial output is observed through
	// PartialOutput() at every model chunk (r85streamPartialRecorder).
	for _, facade := range []string{"StreamText", "StreamTextLowMemory"} {
		t.Run(facade, func(t *testing.T) {
			var res *StreamTextResult
			rec := &r85streamPartialRecorder{chunks: tsp8Cat(tsp8MRText(`{"answer":42}`), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)}), ready: make(chan struct{}), res: &res}
			model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return rec, nil }}
			var mu sync.Mutex
			var end OnFinishEvent
			opts := StreamTextOptions{Model: model, Prompt: "test", Output: ObjectOutput[map[string]interface{}](ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"answer": map[string]interface{}{"type": "number"}}, "required": []interface{}{"answer"}})}),
				OnEndEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); end = e; mu.Unlock() }}
			if facade == "StreamText" {
				r, err := StreamText(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				res = r
				close(rec.ready)
				if err := r.ConsumeStream(); err != nil {
					t.Fatal(err)
				}
			} else {
				s, err := StreamTextLowMemory(context.Background(), opts)
				if err != nil {
					t.Fatal(err)
				}
				res = s.r
				close(rec.ready)
				if err := s.ConsumeStream(); err != nil {
					t.Fatal(err)
				}
			}
			rec.observe()
			rec.mu.Lock()
			partials := append([]interface{}{}, rec.partials...)
			rec.mu.Unlock()
			if !reflect.DeepEqual(partials, []interface{}{map[string]interface{}{"answer": float64(42)}}) {
				t.Fatalf("partial outputs = %#v", partials)
			}
			mu.Lock()
			defer mu.Unlock()
			if end.Text != `{"answer":42}` || !reflect.DeepEqual(end.Output, map[string]interface{}{"answer": float64(42)}) {
				t.Fatalf("onEnd text = %q, output = %#v", end.Text, end.Output)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > supports element streams
func TestTSPortCore8_MRElementStreams(t *testing.T) {
	tsp8Each(t, func() StreamTextOptions {
		return StreamTextOptions{Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText(`{"elements":[{"value":1},{"value":2}]}`), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})), Prompt: "test"}
	}, func(t *testing.T, f tsp8Facade) {
		ch, err := f.Elems(schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "number"}}, "required": []interface{}{"value"}}))
		if err != nil {
			t.Fatal(err)
		}
		var got []map[string]float64
		for e := range ch {
			got = append(got, e.Element)
		}
		if !reflect.DeepEqual(got, []map[string]float64{{"value": 1}, {"value": 2}}) {
			t.Fatalf("elements = %v", got)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > supports stream transforms and text responses
func TestTSPortCore8_MRTransformsAndTextResponse(t *testing.T) {
	tsp8Each(t, func() StreamTextOptions {
		return StreamTextOptions{Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})), Prompt: "test",
			ExperimentalTransform: []StreamTransformFunc{func(_ context.Context, c provider.StreamChunk) []provider.StreamChunk {
				if c.Type == provider.ChunkTypeText {
					c.Text = strings.ToUpper(c.Text)
				}
				return []provider.StreamChunk{c}
			}}}
	}, func(t *testing.T, f tsp8Facade) {
		var buf bytes.Buffer
		if err := f.Pipe(&buf); err != nil {
			t.Fatal(err)
		}
		if buf.String() != "HELLO" {
			t.Fatalf("text response = %q", buf.String())
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > supports UI message conversion and completion callbacks
func TestTSPortCore8_MRUIMessageConversion(t *testing.T) {
	tsp8Each(t, func() StreamTextOptions {
		return StreamTextOptions{Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})), Prompt: "test"}
	}, func(t *testing.T, f tsp8Facade) {
		var ends []map[string]interface{}
		ch, errCh := f.UI(UIMessageStreamResultOptions{OnEnd: func(e map[string]interface{}) { ends = append(ends, e) }})
		sawDelta := false
		for c := range ch {
			if c["type"] == "text-delta" && c["delta"] == "hello" {
				sawDelta = true
			}
		}
		if err := <-errCh; err != nil {
			t.Fatal(err)
		}
		if !sawDelta || len(ends) != 1 {
			t.Fatalf("text-delta = %v, onEnd calls = %d", sawDelta, len(ends))
		}
		var msg map[string]interface{}
		raw, _ := json.Marshal(ends[0]["responseMessage"])
		_ = json.Unmarshal(raw, &msg)
		parts, _ := msg["parts"].([]interface{})
		found := false
		for _, p := range parts {
			if m, ok := p.(map[string]interface{}); ok && m["type"] == "text" && m["text"] == "hello" {
				found = true
			}
		}
		if !found {
			t.Fatalf("responseMessage = %#v", msg)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > preserves stream error delivery and onError callbacks
func TestTSPortCore8_MRErrorDeliveryAndOnError(t *testing.T) {
	boom := errors.New("provider failed")
	var mu sync.Mutex
	var onErrors []error
	tsp8Each(t, func() StreamTextOptions {
		onErrors = nil
		return StreamTextOptions{Model: tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{{Type: provider.ChunkTypeError, Err: boom}})), Prompt: "test",
			OnError: func(_ context.Context, err error) { mu.Lock(); onErrors = append(onErrors, err); mu.Unlock() }}
	}, func(t *testing.T, f tsp8Facade) {
		parts := tsp8Drain(f.Stream())
		sawError := false
		for _, p := range parts {
			if p.Type == provider.ChunkTypeError && errors.Is(p.Err, boom) {
				sawError = true
			}
		}
		mu.Lock()
		defer mu.Unlock()
		if !sawError || len(onErrors) != 1 || !errors.Is(onErrors[0], boom) {
			t.Fatalf("error part = %v, onError = %v", sawError, onErrors)
		}
	})
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: %s behavior > preserves stream retries
func TestTSPortCore8_MRStreamRetries(t *testing.T) {
	var prompts [][]types.Message
	retries, status503 := 1, 503
	tsp8Each(t, func() StreamTextOptions {
		prompts = nil
		return StreamTextOptions{Model: tsp8MRSteps(&prompts,
			[]provider.StreamChunk{{Type: provider.ChunkTypeError, Err: &providererrors.StreamProviderError{Message: "overloaded", StatusCode: &status503, IsRetryable: true}}},
			tsp8Cat(tsp8MRText("recovered"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)})),
			Prompt: "test", StreamRetries: &retries, OnError: func(context.Context, error) {}}
	}, func(t *testing.T, f tsp8Facade) {
		if got := tsp8TextOnly(tsp8Drain(f.Stream())); !reflect.DeepEqual(got, []string{"recovered"}) {
			t.Fatalf("text = %q", got)
		}
		if len(prompts) != 2 {
			t.Fatalf("model calls = %d", len(prompts))
		}
	})
}

var _ = time.Second
