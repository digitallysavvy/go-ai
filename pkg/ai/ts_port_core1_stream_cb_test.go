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
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStart > should pass runtimeContext
func TestTSPortCore1_StreamOnStartPassesRuntimeContext(t *testing.T) {
	var got OnStartEvent
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, r71streamHelloWorld), Prompt: "test-input",
		RuntimeContext: map[string]interface{}{"userId": "test-user", "sessionId": "123"},
		OnStart:        func(_ context.Context, e OnStartEvent) { got = e },
	})
	want := map[string]interface{}{"userId": "test-user", "sessionId": "123"}
	if !reflect.DeepEqual(got.RuntimeContext, want) {
		t.Fatalf("onStart runtimeContext = %#v, want %#v", got.RuntimeContext, want)
	}
}

// The TS events must not carry telemetry settings (isEnabled, functionId); in Go the
// event types have no such field, and the deprecated ExperimentalTelemetry option
// is accepted.
func TestTSPortCore1_StreamStartEventsHaveNoTelemetrySettings(t *testing.T) {
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStart > should accept deprecated experimental_telemetry as an alias for telemetry
	t.Run("should accept deprecated experimental_telemetry as an alias for telemetry", func(t *testing.T) {
		var start OnStartEvent
		r71streamRun(t, StreamTextOptions{
			Model: r71streamModel(nil, r71streamHelloWorld), Prompt: "test-input",
			ExperimentalTelemetry: &TelemetrySettings{IsEnabled: boolPtr(true), FunctionID: "deprecated-fn"},
			OnStart:               func(_ context.Context, e OnStartEvent) { start = e },
		})
		if start.CallID == "" {
			t.Fatalf("callback did not run: %#v", start)
		}
		tsPortCore1NoTelemetryFields(t, reflect.TypeOf(start))
	})
	// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStepStart > should not expose telemetry metadata in onStepStart
	t.Run("should not expose telemetry metadata in onStepStart", func(t *testing.T) {
		var step OnStepStartEvent
		r71streamRun(t, StreamTextOptions{
			Model: r71streamModel(nil, r71streamHelloWorld), Prompt: "test-input",
			Telemetry:   &TelemetrySettings{FunctionID: "test-function"},
			OnStepStart: func(_ context.Context, e OnStepStartEvent) { step = e },
		})
		if step.CallID == "" {
			t.Fatalf("callback did not run: %#v", step)
		}
		tsPortCore1NoTelemetryFields(t, reflect.TypeOf(step))
	})
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStepStart > should reflect model changes from prepareStep in step events and results
func TestTSPortCore1_StreamPrepareStepModelChange(t *testing.T) {
	var mu sync.Mutex
	var starts []types.StepModel
	var stepEndModels []types.StepModel
	var stepEndResponseIDs []string
	var end OnFinishEvent
	alternate := r71streamModel(nil, r73streamTextStep("Final answer."))
	alternate.ProviderName, alternate.ModelName = "alternate-provider", "alternate-model-id"
	tool := r71streamTool1(true, nil, nil)
	r := r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, r71streamToolCallStep([2]string{"call-1", "test"})), Tools: []types.Tool{tool},
		Prompt: "test-input", StopWhen: []StopCondition{IsStepCount(3)},
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			if o.StepNumber == 1 {
				return PrepareStepOptions{Model: alternate}
			}
			return PrepareStepOptions{}
		},
		OnStepStart: func(_ context.Context, e OnStepStartEvent) {
			mu.Lock()
			starts = append(starts, types.StepModel{Provider: e.Provider, ModelID: e.ModelID})
			mu.Unlock()
		},
		OnStepFinishEvent: func(_ context.Context, e OnStepFinishEvent) {
			mu.Lock()
			stepEndModels = append(stepEndModels, e.Model)
			stepEndResponseIDs = append(stepEndResponseIDs, e.Response.ModelID)
			mu.Unlock()
		},
		OnEndEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); end = e; mu.Unlock() },
	})
	want := []types.StepModel{{Provider: "mock-provider", ModelID: "mock-model-id"}, {Provider: "alternate-provider", ModelID: "alternate-model-id"}}
	wantIDs := []string{"mock-model-id", "alternate-model-id"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(starts, want) {
		t.Errorf("step start models = %v, want %v", starts, want)
	}
	if !reflect.DeepEqual(stepEndModels, want) || !reflect.DeepEqual(stepEndResponseIDs, wantIDs) {
		t.Errorf("step end models = %v ids %v", stepEndModels, stepEndResponseIDs)
	}
	var stepModels []types.StepModel
	var respIDs []string
	for _, s := range r.Steps() {
		stepModels = append(stepModels, s.Model)
		respIDs = append(respIDs, s.Response.ModelID)
	}
	if !reflect.DeepEqual(stepModels, want) || !reflect.DeepEqual(respIDs, wantIDs) {
		t.Errorf("result steps models = %v ids %v", stepModels, respIDs)
	}
	var endStepModels []types.StepModel
	for _, s := range end.Steps {
		endStepModels = append(endStepModels, s.Model)
	}
	if !reflect.DeepEqual(endStepModels, want) || end.Model != want[1] || end.Response.ModelID != "alternate-model-id" {
		t.Errorf("onEnd models = %v / %v / %q", endStepModels, end.Model, end.Response.ModelID)
	}
}

// tsPortCore1ModelCallRecorder records the model-call settings the telemetry
// integration receives (telemetry events carry no reasoning level).
type tsPortCore1ModelCallRecorder struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	events []telemetry.LanguageModelCallStartEvent
}

func (r *tsPortCore1ModelCallRecorder) OnLanguageModelCallStart(ctx context.Context, e telemetry.LanguageModelCallStartEvent) context.Context {
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	return ctx
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onStepStart > should apply prepareStep model call settings only to the current step
func TestTSPortCore1_StreamPrepareStepSettingsOnlyCurrentStep(t *testing.T) {
	type settings struct {
		MaxOutputTokens                   int
		Temperature, TopP                 float64
		TopK                              int
		PresencePenalty, FrequencyPenalty float64
		StopSequences                     []string
		Seed                              int
		Reasoning                         types.ReasoningLevel
	}
	i, f := func(v int) *int { return &v }, func(v float64) *float64 { return &v }
	lvl := func(v types.ReasoningLevel) *types.ReasoningLevel { return &v }
	outer := settings{100, 1, 0.9, 40, 0.4, 0.3, []string{"outer"}, 123, "high"}
	stepS := settings{50, 0, 0.5, 10, 0, -0.2, []string{}, 0, "provider-default"}
	var mu sync.Mutex
	var calls []settings
	var starts []settings
	pick := func(maxT *int, temp, topP *float64, topK *int, pp, fp *float64, stop []string, seed *int, reasoning *types.ReasoningLevel) settings {
		s := settings{StopSequences: stop}
		if maxT != nil {
			s.MaxOutputTokens = *maxT
		}
		if temp != nil {
			s.Temperature = *temp
		}
		if topP != nil {
			s.TopP = *topP
		}
		if topK != nil {
			s.TopK = *topK
		}
		if pp != nil {
			s.PresencePenalty = *pp
		}
		if fp != nil {
			s.FrequencyPenalty = *fp
		}
		if seed != nil {
			s.Seed = *seed
		}
		if reasoning != nil {
			s.Reasoning = *reasoning
		}
		return s
	}
	n := 0
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		defer mu.Unlock()
		var lvlp *types.ReasoningLevel
		if o.Reasoning != nil {
			l := types.ReasoningLevel(*o.Reasoning)
			lvlp = &l
		}
		calls = append(calls, pick(o.MaxTokens, o.Temperature, o.TopP, o.TopK, o.PresencePenalty, o.FrequencyPenalty, o.StopSequences, o.Seed, lvlp))
		n++
		if n <= 2 {
			return testutil.NewMockTextStream(r71streamToolCallStep([2]string{"call-" + string(rune('0'+n-1)), "test"})), nil
		}
		return testutil.NewMockTextStream(r73streamTextStep("Final answer.")), nil
	}}
	rec := &tsPortCore1ModelCallRecorder{}
	r71streamRun(t, StreamTextOptions{
		Model: model, Tools: []types.Tool{r71streamTool1(true, nil, nil)}, Prompt: "test-input", StopWhen: []StopCondition{IsStepCount(3)},
		Telemetry: &TelemetrySettings{IsEnabled: boolPtr(true), Integrations: []telemetry.TelemetryIntegration{rec}},
		MaxTokens: i(100), Temperature: f(1), TopP: f(0.9), TopK: i(40), PresencePenalty: f(0.4), FrequencyPenalty: f(0.3),
		StopSequences: []string{"outer"}, Seed: i(123), Reasoning: lvl(types.ReasoningHigh),
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			if o.StepNumber == 1 {
				return PrepareStepOptions{MaxOutputTokens: i(50), Temperature: f(0), TopP: f(0.5), TopK: i(10), PresencePenalty: f(0), FrequencyPenalty: f(-0.2),
					StopSequences: []string{}, Seed: i(0), Reasoning: lvl(types.ReasoningDefault)}
			}
			return PrepareStepOptions{}
		},
		OnLanguageModelCallStart: func(_ context.Context, e LanguageModelCallStartEvent) {
			mu.Lock()
			starts = append(starts, pick(e.MaxOutputTokens, e.Temperature, e.TopP, e.TopK, e.PresencePenalty, e.FrequencyPenalty, e.StopSequences, e.Seed, e.Reasoning))
			mu.Unlock()
		},
	})
	want := []settings{outer, stepS, outer}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("provider call settings:\n got  %+v\n want %+v", calls, want)
	}
	if !reflect.DeepEqual(starts, want) {
		t.Errorf("onLanguageModelCallStart settings:\n got  %+v\n want %+v", starts, want)
	}
	var tel []settings
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, e := range rec.events {
		p := pick(e.MaxOutputTokens, e.Temperature, e.TopP, e.TopK, e.PresencePenalty, e.FrequencyPenalty, e.StopSequences, e.Seed, e.Reasoning)
		tel = append(tel, p)
	}
	if !reflect.DeepEqual(tel, want) {
		t.Errorf("telemetry onLanguageModelCallStart settings:\n got  %+v\n want %+v", tel, want)
	}
}

func tsPortCore1SourcesStep() []provider.StreamChunk {
	return []provider.StreamChunk{
		{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "url", ID: "123", URL: "https://example.com", Title: "Example", ProviderMetadata: r72streamRawMD(`{"provider":{"custom":"value"}}`)}},
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "url", ID: "456", URL: "https://example.com/2", Title: "Example 2", ProviderMetadata: r72streamRawMD(`{"provider":{"custom":"value2"}}`)}},
		r87cstreambFinish(types.FinishReasonStop, "stop"),
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onEnd > should send sources
func TestTSPortCore1_StreamOnEndSendsSources(t *testing.T) {
	var mu sync.Mutex
	var got OnFinishEvent
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, tsPortCore1SourcesStep()), Prompt: "prompt", Internal: r87cstreambIDs(),
		OnFinishEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); got = e; mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	const s1 = `{"id":"123","providerMetadata":{"provider":{"custom":"value"}},"sourceType":"url","title":"Example","type":"source","url":"https://example.com"}`
	const s2 = `{"id":"456","providerMetadata":{"provider":{"custom":"value2"}},"sourceType":"url","title":"Example 2","type":"source","url":"https://example.com/2"}`
	content := `[` + s1 + `,{"text":"Hello!","type":"text"},` + s2 + `]`
	msgs := `[{"content":[{"text":"Hello!","type":"text"}],"role":"assistant"}]`
	step := `{"callId":"test-telemetry-call-id","content":` + content + `,"finishReason":"stop",
		"model":{"modelId":"mock-model-id","provider":"mock-provider"},"toolExecutionMsKeys":[],"rawFinishReason":"stop","request":{},
		"response":{"id":"id-0","messages":` + msgs + `,"modelId":"mock-model-id","timestamp":"<now>"},
		"runtimeContext":{},"stepNumber":0,"toolsContext":{},"usage":` + r87cstreambUsageJSON + `,"warnings":[]}`
	r87cstreambAssert(t, "onFinish", r87cstreambEnd(t, got), `{
		"callId":"test-telemetry-call-id","content":`+content+`,
		"dynamicToolCalls":[],"dynamicToolResults":[],"files":[],"finalStep":`+step+`,"finishReason":"stop",
		"model":{"modelId":"mock-model-id","provider":"mock-provider"},
		"rawFinishReason":"stop","reasoning":[],"request":{},
		"response":{"id":"id-0","messages":`+msgs+`,"modelId":"mock-model-id","timestamp":"<now>"},
		"responseMessages":`+msgs+`,"runtimeContext":{},"sources":[`+s1+`,`+s2+`],"staticToolCalls":[],"staticToolResults":[],"stepNumber":0,
		"steps":[`+step+`],"text":"Hello!","toolCalls":[],"toolResults":[],"toolsContext":{},
		"totalUsage":`+r87cstreambUsageJSON+`,"usage":`+r87cstreambUsageJSON+`,"warnings":[]}`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onEnd > should send custom parts
func TestTSPortCore1_StreamOnEndSendsCustomParts(t *testing.T) {
	var mu sync.Mutex
	var got OnFinishEvent
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeCustom, CustomContent: &types.CustomContent{Kind: "openai.compaction", ProviderMetadata: r87cstreamRawMD(`{"openai":{"itemId":"cmp_123"}}`)}},
			r87cstreambFinish(types.FinishReasonStop, "stop"),
		}), Prompt: "prompt", Internal: r87cstreambIDs(),
		OnFinishEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); got = e; mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	r87cstreambAssert(t, "onFinish content", r87cstreambNorm(t, got.Content),
		`[{"text":"Hello!","type":"text"},{"kind":"openai.compaction","providerMetadata":{"openai":{"itemId":"cmp_123"}},"type":"custom"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onChunk > should continue stream processing when onChunk throws
// A TS throw in a callback is a panic in Go.
func TestTSPortCore1_StreamOnChunkPanicContinues(t *testing.T) {
	var mu sync.Mutex
	stepFinish, finish := 0, 0
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, []provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
			{Type: provider.ChunkTypeTextEnd, ID: "1"},
			r87cstreambFinish(types.FinishReasonStop, "stop"),
		}), Prompt: "test-input",
		OnChunk: func(c provider.StreamChunk) {
			if c.Type == provider.ChunkTypeText {
				panic("callback error")
			}
		},
		OnStepFinish: func(context.Context, types.StepResult, interface{}) { mu.Lock(); stepFinish++; mu.Unlock() },
		OnFinish:     func(*StreamTextResult) { mu.Lock(); finish++; mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	var deltas []string
	for d, err := range r.TextDeltas(context.Background()) {
		if err != nil {
			t.Fatal(err)
		}
		deltas = append(deltas, d)
	}
	if !reflect.DeepEqual(deltas, []string{"Hello"}) {
		t.Fatalf("textStream = %q", deltas)
	}
	if r.FinishReason() != types.FinishReasonStop || len(r.Steps()) != 1 {
		t.Fatalf("finishReason %q steps %d", r.FinishReason(), len(r.Steps()))
	}
	mu.Lock()
	defer mu.Unlock()
	if stepFinish != 1 || finish != 1 {
		t.Fatalf("onStepFinish = %d, onFinish = %d, want 1 each", stepFinish, finish)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onToolExecutionEnd > should pass context on error
func TestTSPortCore1_StreamToolExecutionEndContextOnError(t *testing.T) {
	toolErr := errors.New("Tool execution failed")
	var mu sync.Mutex
	var ends []OnToolCallFinishEvent
	tool := r71streamTool1(true, toolErr, nil)
	tool.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"context": map[string]interface{}{"type": "string"}}, "required": []interface{}{"context"}})
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, r71streamToolCallStep([2]string{"call-1", "test"})), Prompt: "prompt", Tools: []types.Tool{tool},
		ToolsContext: map[string]interface{}{"tool1": map[string]interface{}{"context": "test"}}, Internal: r71streamInternal,
		OnToolExecutionEnd: func(_ context.Context, e OnToolCallFinishEvent) { mu.Lock(); ends = append(ends, e); mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	if len(ends) != 1 {
		t.Fatalf("ends = %d", len(ends))
	}
	e := ends[0]
	wantCall := types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "test"}, RawArguments: `{ "value": "test" }`}
	if e.CallID != "test-telemetry-call-id" || !reflect.DeepEqual(e.ToolCall, wantCall) || !reflect.DeepEqual(e.Messages, r71streamUserMessages("prompt")) || e.ToolExecutionMs < 0 {
		t.Fatalf("end = %#v", e)
	}
	if !reflect.DeepEqual(e.ToolContext, map[string]interface{}{"context": "test"}) {
		t.Fatalf("toolContext = %#v", e.ToolContext)
	}
	out := e.ToolOutput
	if !errors.Is(out.Error, toolErr) || out.ToolCallID != "call-1" || out.ToolName != "tool1" || out.Dynamic || !reflect.DeepEqual(out.Input, map[string]interface{}{"value": "test"}) {
		t.Fatalf("toolOutput = %#v", out)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.onLanguageModelCallStart and onLanguageModelCallEnd > should fire the model-call callbacks before tool execution and step finish
// Go idiom: the TS snapshot's performance block comes from a mocked clock (all
// zeros); Go measures real time, so only the usage and identity fields are compared.
func TestTSPortCore1_StreamModelCallCallbacksBeforeToolExecution(t *testing.T) {
	var mu sync.Mutex
	var order []string
	var ends []LanguageModelCallEndEvent
	push := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, append(append([]provider.StreamChunk{
			{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "response-1", ModelID: "response-model", Timestamp: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)}}},
			r87cstreambText("1", "Before tool.")...),
			r87cstreambCall("call-1", "tool1", `{ "value": "test-arg" }`), r87cstreambFinish(types.FinishReasonToolCalls, ""))),
		Prompt: "test-input", Tools: []types.Tool{r71streamTool1(true, nil, nil)},
		OnStepStart:              func(context.Context, OnStepStartEvent) { push("onStepStart") },
		OnLanguageModelCallStart: func(context.Context, LanguageModelCallStartEvent) { push("onLanguageModelCallStart") },
		OnLanguageModelCallEnd: func(_ context.Context, e LanguageModelCallEndEvent) {
			push("onLanguageModelCallEnd")
			mu.Lock()
			ends = append(ends, e)
			mu.Unlock()
		},
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { push("onToolExecutionStart") },
		OnToolExecutionEnd:   func(context.Context, OnToolCallFinishEvent) { push("onToolExecutionEnd") },
		OnStepFinish:         func(context.Context, types.StepResult, interface{}) { push("onStepFinish") },
		Internal:             &InternalOptions{GenerateCallID: func() string { return "test-telemetry-call-id" }},
	})
	mu.Lock()
	defer mu.Unlock()
	want := []string{"onStepStart", "onLanguageModelCallStart", "onLanguageModelCallEnd", "onToolExecutionStart", "onToolExecutionEnd", "onStepFinish"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("callback order = %v, want %v", order, want)
	}
	if len(ends) != 1 {
		t.Fatalf("model-call end events = %d", len(ends))
	}
	e := ends[0]
	r87cstreambAssert(t, "model call end", map[string]interface{}{
		"callId": e.CallID, "finishReason": string(e.FinishReason), "modelId": e.ModelID, "provider": e.Provider, "responseId": e.ResponseID,
		"usage": e.Usage, "content": r87cstreambContent(t, e.Content),
	}, `{"callId":"test-telemetry-call-id","finishReason":"tool-calls","modelId":"response-model","provider":"mock-provider","responseId":"response-1",
		"usage":`+r87cstreambUsageJSON+`,
		"content":[{"text":"Before tool.","type":"text"},{"input":{"value":"test-arg"},"toolCallId":"call-1","toolName":"tool1","type":"tool-call"}]}`)
}

func tsPortCore1NoTelemetryFields(t *testing.T, typ reflect.Type) {
	t.Helper()
	for _, name := range []string{"IsEnabled", "FunctionID", "FunctionId", "Telemetry"} {
		if _, ok := typ.FieldByName(name); ok {
			t.Errorf("%s has a telemetry settings field %s", typ, name)
		}
	}
}
