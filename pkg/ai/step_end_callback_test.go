package ai_test

import (
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
	"github.com/digitallysavvy/go-ai/pkg/workflow"
)

// Compile-time proof that one function value of the alias type assigns to
// every step-end field, and one of EndCallback to every end field, without a
// conversion.
var (
	_ = func(cb ai.StepEndCallback) {
		_ = ai.GenerateTextOptions{OnStepEndEvent: cb}
		_ = ai.StreamTextOptions{OnStepEndEvent: cb}
		_ = agent.AgentConfig{OnStepEndEvent: cb}
		_ = agent.AgentGenerateOptions{OnStepEnd: cb}
		_ = workflow.WorkflowAgent{OnStepEnd: cb}
		_ = workflow.WorkflowGenerateOptions{OnStepEnd: cb}
		_ = workflow.WorkflowStreamOptions{OnStepEnd: cb}
		_ = harness.Callbacks{OnStepEnd: cb}
		// The other direction: a field's value is a StepEndCallback.
		acceptStepEnd(ai.GenerateTextOptions{}.OnStepEndEvent)
		acceptStepEnd(ai.StreamTextOptions{}.OnStepEndEvent)
		acceptStepEnd(agent.AgentConfig{}.OnStepEndEvent)
		acceptStepEnd(agent.AgentGenerateOptions{}.OnStepEnd)
		acceptStepEnd(harness.Callbacks{}.OnStepEnd)
	}
	_ = func(cb ai.EndCallback) {
		_ = ai.GenerateTextOptions{OnEndEvent: cb}
		_ = ai.StreamTextOptions{OnEndEvent: cb}
		_ = agent.AgentConfig{OnEndEvent: cb}
		_ = agent.AgentGenerateOptions{OnEnd: cb}
		_ = workflow.WorkflowAgent{OnEnd: cb}
		_ = harness.Callbacks{OnEnd: cb}
		acceptEnd(ai.GenerateTextOptions{}.OnEndEvent)
		acceptEnd(ai.StreamTextOptions{}.OnEndEvent)
		acceptEnd(agent.AgentConfig{}.OnEndEvent)
		acceptEnd(agent.AgentGenerateOptions{}.OnEnd)
		acceptEnd(harness.Callbacks{}.OnEnd)
	}
)

func acceptStepEnd(ai.StepEndCallback) {}
func acceptEnd(ai.EndCallback)         {}

// TestStepEndCallbackIsAlias checks the alias is the unnamed function type
// (a defined type would have a name).
func TestStepEndCallbackIsAlias(t *testing.T) {
	t.Parallel()
	plain := reflect.TypeOf(func(context.Context, ai.OnStepFinishEvent) {})
	if got := reflect.TypeOf(ai.StepEndCallback(nil)); got != plain || got.Name() != "" {
		t.Fatalf("StepEndCallback type = %v (name %q), want the unnamed func type", got, got.Name())
	}
	plainEnd := reflect.TypeOf(func(context.Context, ai.OnFinishEvent) {})
	if got := reflect.TypeOf(ai.EndCallback(nil)); got != plainEnd || got.Name() != "" {
		t.Fatalf("EndCallback type = %v (name %q), want the unnamed func type", got, got.Name())
	}
}

func stepEvent() ai.OnStepFinishEvent {
	ts := time.Date(2026, 11, 29, 1, 2, 3, 0, time.UTC)
	in, out := int64(3), int64(4)
	msgs := []types.Message{{Role: types.RoleAssistant}}
	return ai.OnStepFinishEvent{
		CallID: "call-1", StepNumber: 2,
		Model: types.StepModel{Provider: "p", ModelID: "m"},
		Text:  "hello", ReasoningText: "think",
		Content:         []types.ContentPart{types.TextContent{Text: "hello"}},
		ToolCalls:       []types.ToolCall{{ID: "t1", ToolName: "x"}},
		StaticToolCalls: []types.ToolCall{{ID: "t1", ToolName: "x"}},
		ToolResults:     []types.ToolResult{{ToolCallID: "t1"}},
		FinishReason:    types.FinishReasonStop, RawFinishReason: "end_turn",
		Usage:            types.Usage{InputTokens: &in, OutputTokens: &out},
		Performance:      types.StepPerformance{StepTimeMs: 5},
		Warnings:         []types.Warning{{Type: "other", Message: "w"}},
		Sources:          []types.SourceContent{{ID: "s"}},
		Files:            []types.GeneratedFileContent{{MediaType: "text/plain"}},
		ProviderMetadata: map[string]interface{}{"p": map[string]interface{}{"k": "v"}},
		Request:          ai.GenerateStepRequest{URL: "https://h", Body: "req", Messages: msgs},
		Response: ai.GenerateStepResponse{
			ID: "r1", Timestamp: ts, ModelID: "m-1", Headers: map[string]string{"a": "b"},
			Messages: msgs, Body: "resp",
		},
		ExperimentalSteeringMessages: msgs,
		RuntimeContext:               "rt",
		ToolsContext:                 map[string]interface{}{"x": 1},
	}
}

func TestOnStepFinishEventStepResult(t *testing.T) {
	t.Parallel()
	e := stepEvent()
	got := e.StepResult()
	want := types.StepResult{
		CallID: "call-1", StepNumber: 2,
		Model: types.StepModel{Provider: "p", ModelID: "m"},
		Text:  "hello", ReasoningText: "think",
		Content:         e.Content,
		ToolCalls:       e.ToolCalls,
		StaticToolCalls: e.StaticToolCalls,
		ToolResults:     e.ToolResults,
		FinishReason:    types.FinishReasonStop, RawFinishReason: "end_turn",
		Usage: e.Usage, Performance: e.Performance, Warnings: e.Warnings,
		Sources: e.Sources, Files: e.Files, ProviderMetadata: e.ProviderMetadata,
		Request: types.StepRequest{URL: "https://h", Body: "req", Messages: e.Request.Messages},
		Response: types.StepResponse{
			ID: "r1", Timestamp: e.Response.Timestamp, ModelID: "m-1",
			Headers: e.Response.Headers, Messages: e.Response.Messages, Body: "resp",
		},
		ResponseMessages:             e.Response.Messages,
		ExperimentalSteeringMessages: e.ExperimentalSteeringMessages,
		RuntimeContext:               "rt",
		ToolsContext:                 e.ToolsContext,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StepResult() =\n%+v\nwant\n%+v", got, want)
	}
}

func TestOnStepFinishEventStepResultEdges(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		event  ai.OnStepFinishEvent
		assert func(t *testing.T, got types.StepResult)
	}{
		{"zero event gives zero result", ai.OnStepFinishEvent{}, func(t *testing.T, got types.StepResult) {
			if !reflect.DeepEqual(got, types.StepResult{}) {
				t.Fatalf("got %+v, want zero StepResult", got)
			}
		}},
		{"deprecated ResponseHeaders is not read", ai.OnStepFinishEvent{ResponseHeaders: map[string]string{"a": "b"}}, func(t *testing.T, got types.StepResult) {
			if got.Response.Headers != nil {
				t.Fatalf("Response.Headers = %v, want nil", got.Response.Headers)
			}
		}},
		{"deprecated ExperimentalContext is not read", ai.OnStepFinishEvent{ExperimentalContext: "x"}, func(t *testing.T, got types.StepResult) {
			if got.RuntimeContext != nil {
				t.Fatalf("RuntimeContext = %v, want nil", got.RuntimeContext)
			}
		}},
		{"deprecated ModelProvider and ModelID are not read", ai.OnStepFinishEvent{ModelProvider: "p", ModelID: "m"}, func(t *testing.T, got types.StepResult) {
			if got.Model != (types.StepModel{}) {
				t.Fatalf("Model = %+v, want zero", got.Model)
			}
		}},
		{"ResponseMessages mirrors Response.Messages", ai.OnStepFinishEvent{Response: ai.GenerateStepResponse{Messages: []types.Message{{Role: types.RoleUser}}}}, func(t *testing.T, got types.StepResult) {
			if len(got.ResponseMessages) != 1 || !reflect.DeepEqual(got.ResponseMessages, got.Response.Messages) {
				t.Fatalf("ResponseMessages = %v, Response.Messages = %v", got.ResponseMessages, got.Response.Messages)
			}
		}},
		{"nil slices stay nil", ai.OnStepFinishEvent{Text: "x"}, func(t *testing.T, got types.StepResult) {
			if got.Content != nil || got.ToolCalls != nil || got.Warnings != nil || got.Request.Messages != nil {
				t.Fatalf("nil slices became non-nil: %+v", got)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.assert(t, tt.event.StepResult())
		})
	}
}

func TestStepEndFromStepResult(t *testing.T) {
	t.Parallel()
	t.Run("nil in, nil out", func(t *testing.T) {
		t.Parallel()
		if got := ai.StepEndFromStepResult(nil); got != nil {
			t.Fatal("want nil callback")
		}
	})
	t.Run("passes ctx and the event's step result", func(t *testing.T) {
		t.Parallel()
		type key struct{}
		ctx := context.WithValue(context.Background(), key{}, "v")
		var gotCtx context.Context
		var got types.StepResult
		calls := 0
		cb := ai.StepEndFromStepResult(func(c context.Context, s types.StepResult) {
			calls++
			gotCtx, got = c, s
		})
		e := stepEvent()
		cb(ctx, e)
		if calls != 1 || gotCtx.Value(key{}) != "v" {
			t.Fatalf("calls = %d, ctx value = %v", calls, gotCtx.Value(key{}))
		}
		if !reflect.DeepEqual(got, e.StepResult()) {
			t.Fatalf("got %+v, want %+v", got, e.StepResult())
		}
	})
	t.Run("assigns to a step-end field", func(t *testing.T) {
		t.Parallel()
		var seen int
		opts := ai.GenerateTextOptions{OnStepEndEvent: ai.StepEndFromStepResult(func(context.Context, types.StepResult) { seen++ })}
		opts.OnStepEndEvent(context.Background(), ai.OnStepFinishEvent{})
		if seen != 1 {
			t.Fatalf("seen = %d", seen)
		}
	})
}

// --- end to end ------------------------------------------------------

var weatherTool = types.Tool{
	Name:        "get_weather",
	Description: "weather",
	Parameters:  map[string]interface{}{"type": "object"},
	Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return map[string]interface{}{"temp": 72}, nil
	},
}

func toolLoopGenerateModel() *testutil.MockLanguageModel {
	in, out := int64(10), int64(5)
	var mu sync.Mutex
	calls := 0
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				return &types.GenerateResult{
					Text:              "checking",
					FinishReason:      types.FinishReasonToolCalls,
					ToolCalls:         []types.ToolCall{{ID: "c1", ToolName: "get_weather", Arguments: map[string]interface{}{"city": "NYC"}}},
					Warnings:          []types.Warning{{Type: "other", Message: "careful"}},
					Usage:             types.Usage{InputTokens: &in, OutputTokens: &out},
					ProviderMetadata:  map[string]interface{}{"mock": map[string]interface{}{"k": "v"}},
					ResponseHeaders:   map[string]string{"x-request-id": "r-1"},
					RawRequest:        map[string]interface{}{"req": 1},
					RawResponse:       map[string]interface{}{"resp": 1},
					RequestURL:        "https://api.example.com/v1/chat?key=secret",
					ResponseMetadata:  &types.ResponseMetadata{ID: "resp-1", ModelID: "mock-1", Timestamp: time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)},
					ContextManagement: map[string]interface{}{"cleared": 1},
					Content: []types.ContentPart{
						types.ReasoningContent{Text: "let me think"},
						types.TextContent{Text: "checking"},
						types.SourceContent{ID: "s1", SourceType: "url", URL: "https://example.com"},
					},
				}, nil
			}
			return &types.GenerateResult{Text: "72 and sunny", FinishReason: types.FinishReasonStop}, nil
		},
	}
}

func toolLoopStreamModel() *testutil.MockLanguageModel {
	in, out := int64(10), int64(5)
	var mu sync.Mutex
	calls := 0
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			mu.Lock()
			calls++
			n := calls
			mu.Unlock()
			if n == 1 {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "resp-1", ModelID: "mock-1"}},
					{Type: provider.ChunkTypeReasoning, Reasoning: "let me think"},
					{Type: provider.ChunkTypeText, Text: "checking"},
					{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{ID: "s1", SourceType: "url", URL: "https://example.com"}},
					{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "get_weather", Arguments: map[string]interface{}{"city": "NYC"}}},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: &types.Usage{InputTokens: &in, OutputTokens: &out}, ProviderMetadata: json.RawMessage(`{"mock":{"k":"v"}}`)},
				}), nil
			}
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeText, Text: "72 and sunny"},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			}), nil
		},
	}
}

// diffStepResults lists the top-level StepResult fields that differ.
func diffStepResults(a, b types.StepResult) []string {
	var out []string
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	for i := 0; i < va.NumField(); i++ {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			out = append(out, va.Type().Field(i).Name)
		}
	}
	return out
}

// stepPairs collects, per step, the StepResult the StepResult-shaped callback
// received and the event the event-shaped callback received.
type stepPairs struct {
	mu     sync.Mutex
	order  []string
	steps  []types.StepResult
	events []ai.OnStepFinishEvent
}

func (p *stepPairs) onStep(_ context.Context, s types.StepResult, _ interface{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.order = append(p.order, "stepresult")
	p.steps = append(p.steps, s)
}

func (p *stepPairs) onEvent(_ context.Context, e ai.OnStepFinishEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.order = append(p.order, "event")
	p.events = append(p.events, e)
}

func (p *stepPairs) check(t *testing.T, wantSteps int) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.steps) != wantSteps || len(p.events) != wantSteps {
		t.Fatalf("steps = %d, events = %d, want %d each", len(p.steps), len(p.events), wantSteps)
	}
	for i := range p.steps {
		got := p.events[i].StepResult()
		if d := diffStepResults(got, p.steps[i]); len(d) > 0 {
			t.Errorf("step %d: event.StepResult() differs from the StepResult callback in %v\n got: %+v\nwant: %+v", i, d, got, p.steps[i])
		}
		// Each pair runs StepResult-shaped first, then event-shaped.
		if p.order[2*i] != "stepresult" || p.order[2*i+1] != "event" {
			t.Errorf("callback order = %v, want StepResult-shaped first at each step", p.order)
		}
	}
}

func TestStepResultMatchesStepResultCallbackGenerateText(t *testing.T) {
	t.Parallel()
	p := &stepPairs{}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: toolLoopGenerateModel(), Prompt: "weather?", Tools: []types.Tool{weatherTool},
		StopWhen:       []ai.StopCondition{ai.StepCountIs(5)},
		Include:        &ai.IncludeOptions{RequestBody: true, RequestMessages: true, ResponseBody: true},
		OnStepEnd:      p.onStep,
		OnStepEndEvent: p.onEvent,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.check(t, 2)
	// Not vacuous: the first step carries the rich fields on both sides.
	s := p.steps[0]
	if s.Response.Headers["x-request-id"] != "r-1" || s.Response.ID != "resp-1" || s.ProviderMetadata == nil ||
		s.Request.Body == nil || s.Response.Body == nil || len(s.Warnings) == 0 || len(s.ToolResults) == 0 ||
		s.Reasoning == nil || len(s.Sources) == 0 || s.Request.URL == "" || s.Usage.InputTokens == nil {
		t.Fatalf("first step is missing fields the test relies on: %+v", s)
	}
}

func TestStepResultMatchesStepResultCallbackStreamText(t *testing.T) {
	t.Parallel()
	p := &stepPairs{}
	res, err := ai.StreamText(context.Background(), ai.StreamTextOptions{
		Model: toolLoopStreamModel(), Prompt: "weather?", Tools: []types.Tool{weatherTool},
		StopWhen:       []ai.StopCondition{ai.StepCountIs(5)},
		OnStepEnd:      p.onStep,
		OnStepEndEvent: p.onEvent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := res.ReadAll(); err != nil {
		t.Fatal(err)
	}
	p.check(t, 2)
	s := p.steps[0]
	if s.Response.ID != "resp-1" || s.ProviderMetadata == nil || len(s.ToolResults) == 0 ||
		s.Reasoning == nil || len(s.Sources) == 0 || s.Usage.InputTokens == nil {
		t.Fatalf("first step is missing fields the test relies on: %+v", s)
	}
}

// --- precedence ------------------------------------------------------

// recorder collects the names of the callbacks that ran, in order.
type recorder struct {
	mu   sync.Mutex
	runs []string
}

func (r *recorder) event(name string) ai.StepEndCallback {
	return func(context.Context, ai.OnStepFinishEvent) { r.add(name) }
}

func (r *recorder) add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs = append(r.runs, name)
}

func (r *recorder) want(t *testing.T, want ...string) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !reflect.DeepEqual(r.runs, want) {
		t.Fatalf("callbacks ran %v, want %v", r.runs, want)
	}
}

// A deprecated field is ignored when its stable twin is set, on every entry
// point that has the pair.
func TestStepEndStableFieldWinsOverDeprecated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tests := []struct {
		name string
		run  func(t *testing.T, r *recorder)
	}{
		{"GenerateText", func(t *testing.T, r *recorder) {
			_, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
				Model: textModel("hi"), Prompt: "p",
				OnStepEndEvent: r.event("stable"), OnStepFinishEvent: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if err != nil {
				t.Fatal(err)
			}
		}},
		{"StreamText", func(t *testing.T, r *recorder) {
			res, err := ai.StreamText(ctx, ai.StreamTextOptions{
				Model: textModel("hi"), Prompt: "p",
				OnStepEndEvent: r.event("stable"), OnStepFinishEvent: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := res.ReadAll(); err != nil {
				t.Fatal(err)
			}
		}},
		{"agent config", func(t *testing.T, r *recorder) {
			a := agent.NewToolLoopAgent(agent.AgentConfig{
				Model:          textModel("hi"),
				OnStepEndEvent: r.event("stable"), OnStepFinishEvent: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "p"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"agent call options", func(t *testing.T, r *recorder) {
			a := agent.NewToolLoopAgent(agent.AgentConfig{Model: textModel("hi")})
			_, err := a.Generate(ctx, agent.AgentGenerateOptions{
				Prompt:    "p",
				OnStepEnd: r.event("stable"), OnStepFinish: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if err != nil {
				t.Fatal(err)
			}
		}},
		{"workflow agent", func(t *testing.T, r *recorder) {
			w, err := workflow.NewWorkflowAgent(workflow.WorkflowAgent{
				Model:     textModel("hi"),
				OnStepEnd: r.event("stable"), OnStepFinish: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.GenerateWithOptions(ctx, workflow.WorkflowGenerateOptions{Prompt: "p"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"workflow call options", func(t *testing.T, r *recorder) {
			w, err := workflow.NewWorkflowAgent(workflow.WorkflowAgent{Model: textModel("hi")})
			if err != nil {
				t.Fatal(err)
			}
			_, err = w.GenerateWithOptions(ctx, workflow.WorkflowGenerateOptions{
				Prompt:    "p",
				OnStepEnd: r.event("stable"), OnStepFinish: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
			})
			if err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &recorder{}
			tt.run(t, r)
			r.want(t, "stable")
		})
	}
}

// The deprecated field still works alone.
func TestStepEndDeprecatedFieldStillRunsAlone(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: textModel("hi"), Prompt: "p", OnStepFinishEvent: r.event("deprecated"), //nolint:staticcheck // SA1019: the deprecated twin is under test
	})
	if err != nil {
		t.Fatal(err)
	}
	r.want(t, "deprecated")
}

// The StepResult-shaped and the event-shaped callbacks are separate: both run
// for each step, the StepResult-shaped one first. A single-step call keeps
// the order check small; the tool-loop tests above check every step.
func TestStepEndBothShapesRunStepResultFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tests := []struct {
		name string
		run  func(r *recorder) error
	}{
		{"GenerateText", func(r *recorder) error {
			_, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
				Model: textModel("hi"), Prompt: "p",
				OnStepEnd:      func(context.Context, types.StepResult, interface{}) { r.add("stepresult") },
				OnStepEndEvent: r.event("event"),
			})
			return err
		}},
		{"StreamText", func(r *recorder) error {
			res, err := ai.StreamText(ctx, ai.StreamTextOptions{
				Model: textModel("hi"), Prompt: "p",
				OnStepEnd:      func(context.Context, types.StepResult, interface{}) { r.add("stepresult") },
				OnStepEndEvent: r.event("event"),
			})
			if err != nil {
				return err
			}
			_, err = res.ReadAll()
			return err
		}},
		{"adapter", func(r *recorder) error {
			_, err := ai.GenerateText(ctx, ai.GenerateTextOptions{
				Model: textModel("hi"), Prompt: "p",
				OnStepEnd:      func(context.Context, types.StepResult, interface{}) { r.add("stepresult") },
				OnStepEndEvent: ai.StepEndFromStepResult(func(context.Context, types.StepResult) { r.add("event") }),
			})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := &recorder{}
			if err := tt.run(r); err != nil {
				t.Fatal(err)
			}
			r.want(t, "stepresult", "event")
		})
	}
}

// Settings-level and per-call callbacks both run, settings first.
func TestStepEndSettingsAndPerCallBothRunSettingsFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("agent Generate", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		a := agent.NewToolLoopAgent(agent.AgentConfig{Model: textModel("hi"), OnStepEndEvent: r.event("settings")})
		if _, err := a.Generate(ctx, agent.AgentGenerateOptions{Prompt: "p", OnStepEnd: r.event("call")}); err != nil {
			t.Fatal(err)
		}
		r.want(t, "settings", "call")
	})
	t.Run("agent Stream", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		a := agent.NewToolLoopAgent(agent.AgentConfig{Model: textModel("hi"), OnStepEndEvent: r.event("settings")})
		res, err := a.Stream(ctx, agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Prompt: "p", OnStepEnd: r.event("call")}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := res.ReadAll(); err != nil {
			t.Fatal(err)
		}
		r.want(t, "settings", "call")
	})
	t.Run("workflow agent", func(t *testing.T) {
		t.Parallel()
		r := &recorder{}
		w, err := workflow.NewWorkflowAgent(workflow.WorkflowAgent{Model: textModel("hi"), OnStepEnd: r.event("settings")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.GenerateWithOptions(ctx, workflow.WorkflowGenerateOptions{Prompt: "p", OnStepEnd: r.event("call")}); err != nil {
			t.Fatal(err)
		}
		r.want(t, "settings", "call")
	})
}
