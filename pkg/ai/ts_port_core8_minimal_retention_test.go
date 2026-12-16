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
		if _, err := f.Result.ReadAll(); err != nil {
			t.Fatal(err)
		}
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
		if _, err := f.Result.ReadAll(); err != nil {
			t.Fatal(err)
		}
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

// tsp8Upstream is a model stream that counts pulls and closes, optionally
// blocking after its chunks until it is closed (a ReadableStream that never
// ends on its own).
type tsp8Upstream struct {
	mu       sync.Mutex
	chunks   []provider.StreamChunk // played first
	infinite *provider.StreamChunk  // then repeated up to limit pulls (0 = block)
	limit    int
	pulls    int
	closes   int
	done     chan struct{}
	once     sync.Once
}

func newTSP8Upstream(chunks []provider.StreamChunk, repeat *provider.StreamChunk, limit int) *tsp8Upstream {
	return &tsp8Upstream{chunks: chunks, infinite: repeat, limit: limit, done: make(chan struct{})}
}

func (u *tsp8Upstream) Next() (*provider.StreamChunk, error) {
	u.mu.Lock()
	u.pulls++
	if len(u.chunks) > 0 {
		c := u.chunks[0]
		u.chunks = u.chunks[1:]
		u.mu.Unlock()
		return &c, nil
	}
	if u.infinite != nil && (u.limit == 0 || u.pulls <= u.limit) {
		c := *u.infinite
		u.mu.Unlock()
		return &c, nil
	}
	u.mu.Unlock()
	if u.infinite == nil || u.limit == 0 {
		<-u.done
		return nil, context.Canceled
	}
	return nil, nil
}
func (u *tsp8Upstream) Err() error { return nil }
func (u *tsp8Upstream) Close() error {
	u.mu.Lock()
	u.closes++
	u.mu.Unlock()
	u.once.Do(func() { close(u.done) })
	return nil
}
func (u *tsp8Upstream) stats() (pulls, closes int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pulls, u.closes
}

func tsp8LowMem(t *testing.T, model provider.LanguageModel, mod func(*StreamTextOptions)) *StreamTextSingleConsumerResult {
	t.Helper()
	opts := StreamTextOptions{Model: model, Prompt: "test", OnError: func(context.Context, error) {}}
	if mod != nil {
		mod(&opts)
	}
	s, err := StreamTextLowMemory(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func tsp8StreamOf(t *testing.T, s *StreamTextSingleConsumerResult) provider.TextStream {
	t.Helper()
	st, err := s.Stream()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func tsp8Helloish() *testutil.MockLanguageModel {
	return tsp8MRSteps(nil, tsp8Cat(tsp8MRText("hello"), []provider.StreamChunk{tsp8MRFinish(types.FinishReasonStop)}))
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > rejects a duplicate consumeStream without corrupting metadata
func TestTSPortCore8_MROnlyDuplicateConsumeStream(t *testing.T) {
	s := tsp8LowMem(t, tsp8Helloish(), nil)
	st := tsp8StreamOf(t, s)
	if err := s.ConsumeStream(); !errors.Is(err, ErrStreamAlreadyConsumed) || !strings.Contains(err.Error(), "one stream consumer") {
		t.Fatalf("ConsumeStream err = %v", err)
	}
	if got := tsp8TextOnly(tsp8Drain(st)); !reflect.DeepEqual(got, []string{"hello"}) {
		t.Fatalf("text = %q", got)
	}
	if _, err := s.r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	if s.FinishReason() != types.FinishReasonStop {
		t.Fatalf("finish = %q", s.FinishReason())
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > cancels the upstream stream and rejects metadata when iteration stops early
func TestTSPortCore8_MROnlyEarlyStopCancelsUpstream(t *testing.T) {
	up := newTSP8Upstream([]provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text"}}, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text", Text: "hello"}, 0)
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return up, nil }}
	s := tsp8LowMem(t, model, nil)
	st := tsp8StreamOf(t, s)
	for {
		c, err := st.Next()
		if err != nil {
			t.Fatalf("stream ended before a text delta: %v", err)
		}
		if c.Type == provider.ChunkTypeText {
			if c.Text != "hello" {
				t.Fatalf("delta = %q", c.Text)
			}
			break
		}
	}
	_ = st.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, closes := up.stats(); closes >= 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, closes := up.stats(); closes != 1 {
		t.Fatalf("upstream closed %d times, want 1", closes)
	}
	// TS: totalUsage rejects with an AbortError. Go reports the cancelled
	// generation through Err().
	if err := s.Err(); !errors.Is(err, context.Canceled) {
		t.Fatalf("Err() = %v, want a cancellation", err)
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > honors abort signals and preserves onAbort lifecycle delivery
func TestTSPortCore8_MROnlyAbortSignal(t *testing.T) {
	up := newTSP8Upstream([]provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text"}, {Type: provider.ChunkTypeText, ID: "text", Text: "hello"}}, nil, 0)
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return up, nil }}
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var mu sync.Mutex
	var aborts []GenerateTextAbortEvent
	s, err := StreamTextLowMemory(ctx, StreamTextOptions{Model: model, Prompt: "test", OnError: func(context.Context, error) {},
		OnAbortEvent: func(_ context.Context, e GenerateTextAbortEvent) { mu.Lock(); aborts = append(aborts, e); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	st := tsp8StreamOf(t, s)
	var parts []provider.StreamChunk
	for {
		c, err := st.Next()
		if err != nil {
			break
		}
		parts = append(parts, *c)
		if c.Type == provider.ChunkTypeText {
			cancel(errors.New("stop"))
		}
	}
	var abortPart *provider.StreamChunk
	for i := range parts {
		if parts[i].Type == provider.ChunkTypeAbort {
			abortPart = &parts[i]
		}
	}
	if abortPart == nil || abortPart.AbortReason != "stop" {
		t.Fatalf("abort part = %+v; parts = %v", abortPart, tsp8Names(parts))
	}
	_, _ = s.r.ReadAll() // waits for the run to end; its error is the abort checked below
	mu.Lock()
	defer mu.Unlock()
	if len(aborts) != 1 || aborts[0].Reason == nil || aborts[0].Reason.Error() != "stop" {
		t.Fatalf("onAbort events = %+v", aborts)
	}
	if _, closes := up.stats(); closes != 1 {
		t.Fatalf("upstream closed %d times, want 1", closes)
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > applies backpressure to a slow consumer
func TestTSPortCore8_MROnlyBackpressure(t *testing.T) {
	up := newTSP8Upstream([]provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text"}}, &provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text", Text: "hello"}, 1000)
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return up, nil }}
	s := tsp8LowMem(t, model, nil)
	st := tsp8StreamOf(t, s)
	for {
		c, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if c.Type == provider.ChunkTypeText {
			break
		}
	}
	time.Sleep(10 * time.Millisecond)
	// TS bound: fewer than 30 upstream pulls for a slow consumer.
	if pulls, _ := up.stats(); pulls >= 30 {
		t.Fatalf("upstream pulls = %d, want < 30", pulls)
	}
	_ = st.Close()
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > allows metadata to be requested before, during, and after consumption without claiming a stream
func TestTSPortCore8_MROnlyMetadataBeforeDuringAfter(t *testing.T) {
	s := tsp8LowMem(t, tsp8Helloish(), nil)
	// Go reads metadata as values: asking early must not claim the stream.
	_ = s.TotalUsage()
	_ = s.FinishReason()
	st := tsp8StreamOf(t, s)
	for {
		c, err := st.Next()
		if err != nil {
			t.Fatal(err)
		}
		if c.Type == provider.ChunkTypeText && c.Text == "hello" {
			break
		}
	}
	_ = s.Usage()
	rest := tsp8Drain(st)
	_ = rest
	if _, err := s.r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	u := s.TotalUsage()
	if u.InputTokens == nil || *u.InputTokens != 3 || u.OutputTokens == nil || *u.OutputTokens != 2 || s.FinishReason() != types.FinishReasonStop {
		t.Fatalf("total usage = %+v, finish = %q", u, s.FinishReason())
	}
	// TS: 'text' and 'steps' are not on the result.
	for _, name := range []string{"Text", "Steps"} {
		if _, ok := reflect.TypeOf(s).MethodByName(name); ok {
			t.Fatalf("StreamTextSingleConsumerResult has a %s method", name)
		}
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > rejects a second projection without affecting the first
func TestTSPortCore8_MROnlySecondProjectionRejected(t *testing.T) {
	s := tsp8LowMem(t, tsp8Helloish(), nil)
	st := tsp8StreamOf(t, s)
	if _, err := s.Stream(); !errors.Is(err, ErrStreamAlreadyConsumed) || !strings.Contains(err.Error(), "one stream consumer") {
		t.Fatalf("second Stream err = %v", err)
	}
	if got := tsp8TextOnly(tsp8Drain(st)); !reflect.DeepEqual(got, []string{"hello"}) {
		t.Fatalf("text = %q", got)
	}
	if _, err := s.Stream(); !errors.Is(err, ErrStreamAlreadyConsumed) {
		t.Fatalf("Stream after drain err = %v", err)
	}
	if _, err := s.r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	if s.FinishReason() != types.FinishReasonStop {
		t.Fatalf("finish = %q", s.FinishReason())
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > supports cumulative text partials when explicitly requested
func TestTSPortCore8_MROnlyCumulativeTextPartials(t *testing.T) {
	var res *StreamTextResult
	step := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "text"}, {Type: provider.ChunkTypeText, ID: "text", Text: "a"}, {Type: provider.ChunkTypeText, ID: "text", Text: "b"}, {Type: provider.ChunkTypeTextEnd, ID: "text"}, tsp8MRFinish(types.FinishReasonStop)}
	rec := &r85streamPartialRecorder{chunks: step, ready: make(chan struct{}), res: &res}
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) { return rec, nil }}
	s := tsp8LowMem(t, model, func(o *StreamTextOptions) { o.Output = TextOutput() })
	res = s.r
	close(rec.ready)
	if err := s.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	rec.observe()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if !reflect.DeepEqual(rec.partials, []interface{}{"a", "ab"}) {
		t.Fatalf("partial outputs = %#v, want [a ab]", rec.partials)
	}
}

// TS: packages/ai/src/generate-text/stream-text-with-minimal-retention.test.ts :: streaming-only contract > retains content required by global telemetry
func TestTSPortCore8_MROnlyGlobalTelemetryRetainsContent(t *testing.T) {
	integ := &tsp8MRIntegration{}
	telemetry.RegisterTelemetryIntegration(integ)
	defer telemetry.RegisterTelemetryIntegration(telemetry.NoopTelemetryIntegration{})
	s := tsp8LowMem(t, tsp8Helloish(), nil)
	if err := s.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.r.ReadAll(); err != nil {
		t.Fatal(err)
	}
	integ.mu.Lock()
	defer integ.mu.Unlock()
	if len(integ.endText) != 1 || integ.endText[0] != "hello" {
		t.Fatalf("onEnd texts = %q", integ.endText)
	}
}
