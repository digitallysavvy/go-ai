package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Ports of generate-text.test.ts callback cases (options.onStart,
// options.onToolExecutionStart/End and their ordering) that had no Go test.
// Go idiom: a TS callback that throws is a Go callback that panics.

func tsp4ToolStepModel() provider.LanguageModel {
	return r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return r87cgenToolCalls(r87cgenCall("call-1", "tool1", `{ "value": "test" }`)), nil
	})
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStart > should send correct information with text prompt
//
// Go leaves unset settings at their zero values (TS prints them as
// undefined); runtimeContext stays nil where TS defaults it to {}, as in the
// stream-text port.
func TestTSPortCore4_GenOnStartTextPrompt(t *testing.T) {
	var got OnStartEvent
	calls := 0
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello, World!"), Prompt: "test-input",
		Telemetry: &TelemetrySettings{FunctionID: "test-function"},
		Internal:  &InternalOptions{GenerateID: func() string { return "test-call-id" }, GenerateCallID: func() string { return "test-telemetry-call-id" }},
		OnStart:   func(_ context.Context, e OnStartEvent) { calls++; got = e },
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("onStart calls = %d", calls)
	}
	// TS snapshot headers {"user-agent": "ai/0.0.0-test"}: Go carries the SDK's
	// own version in the same header.
	if len(got.Headers) != 1 || !strings.HasPrefix(got.Headers["user-agent"], "ai/") {
		t.Fatalf("headers = %v, want only a user-agent ai/<version>", got.Headers)
	}
	want := OnStartEvent{
		Headers: got.Headers,
		CallID:  "test-telemetry-call-id", OperationID: "ai.generateText",
		Provider: "mock-provider", ModelProvider: "mock-provider", ModelID: "mock-model-id",
		Prompt: "test-input", Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test-input"}}}}, MaxRetries: 2,
		ToolsContext: map[string]interface{}{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("onStart event:\n got  %#v\n want %#v", got, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStart > should accept deprecated experimental_telemetry as an alias for telemetry
//
// Go idiom: the start event is a struct, so "has no isEnabled / functionId
// property" is checked as the struct having no such field; the alias is
// proven by its integration receiving the start event.
func TestTSPortCore4_GenDeprecatedExperimentalTelemetryAlias(t *testing.T) {
	var events r87cstreambEvents
	var got OnStartEvent
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello!"), Prompt: "test-input",
		ExperimentalTelemetry: &TelemetrySettings{FunctionID: "deprecated-fn",
			Integrations: []telemetry.TelemetryIntegration{&r87cstreambIntegration{rec: events.add, names: r87cstreambNames("onStart", "onStart")}}},
		OnStart: func(_ context.Context, e OnStartEvent) { got = e },
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"onStart"}; !reflect.DeepEqual(events.get(), want) {
		t.Fatalf("integration events = %v, want %v", events.get(), want)
	}
	for _, name := range []string{"IsEnabled", "FunctionID"} {
		if _, ok := reflect.TypeOf(got).FieldByName(name); ok {
			t.Errorf("start event has a %s field", name)
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStart > should reject system messages in messages by default
func TestTSPortCore4_GenRejectsSystemMessagesByDefault(t *testing.T) {
	model := r87cgenHello("Hello!")
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model:    model,
		Messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}}},
	})
	var invalid *providererrors.InvalidPromptError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), "System messages are not allowed") {
		t.Fatalf("err = %v, want InvalidPromptError about system messages", err)
	}
	if len(model.GenerateCalls) != 0 {
		t.Fatalf("model called %d times", len(model.GenerateCalls))
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStart > should allow system messages in messages when allowSystemInMessages is true
func TestTSPortCore4_GenAllowSystemInMessages(t *testing.T) {
	model := r87cgenHello("Hello!")
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: model, AllowSystemInMessages: true,
		Messages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(model.GenerateCalls) != 1 {
		t.Fatalf("model calls = %d", len(model.GenerateCalls))
	}
	msgs := model.GenerateCalls[0].Prompt.Messages
	if len(msgs) != 1 || msgs[0].Role != types.RoleSystem || !reflect.DeepEqual(msgs[0].Content, []types.ContentPart{types.TextContent{Text: "INSTRUCTIONS"}}) {
		t.Fatalf("prompt = %#v, want [system INSTRUCTIONS]", msgs)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStart > should not break generation when callback throws
func TestTSPortCore4_GenOnStartPanicDoesNotBreakGeneration(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello, World!"), Prompt: "test-input",
		OnStart: func(context.Context, OnStartEvent) { panic(errors.New("callback error")) },
	})
	if err != nil || res.Text != "Hello, World!" {
		t.Fatalf("text = %v, err = %v", res, err)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onToolExecutionStart > should not break generation when callback throws
func TestTSPortCore4_GenOnToolExecutionStartPanicDoesNotBreakGeneration(t *testing.T) {
	res, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp4ToolStepModel(), Tools: []types.Tool{r87cgenValueTool(nil)}, Prompt: "test-input",
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { panic(errors.New("callback error")) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ToolResults) != 1 || res.ToolResults[0].Result != "test-result" {
		t.Fatalf("toolResults = %+v", res.ToolResults)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onToolExecutionEnd > should not fire for tools without execute
func TestTSPortCore4_GenOnToolExecutionEndNotFiredWithoutExecute(t *testing.T) {
	noExecute := types.Tool{Name: "tool1", Parameters: r87cgenSchema("value")}
	var mu sync.Mutex
	ends := 0
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp4ToolStepModel(), Tools: []types.Tool{noExecute}, Prompt: "test-input",
		OnToolExecutionEnd: func(context.Context, OnToolCallFinishEvent) { mu.Lock(); ends++; mu.Unlock() },
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if ends != 0 {
		t.Fatalf("onToolExecutionEnd calls = %d, want 0", ends)
	}
}

func tsp4OrderRun(t *testing.T, withStepFinish bool) []string {
	t.Helper()
	var mu sync.Mutex
	var order []string
	add := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	opts := GenerateTextOptions{
		Model: tsp4ToolStepModel(), Tools: []types.Tool{r87cgenValueTool(nil)}, Prompt: "test-input",
		OnToolExecutionStart: func(context.Context, OnToolCallStartEvent) { add("onToolExecutionStart") },
		OnToolExecutionEnd:   func(context.Context, OnToolCallFinishEvent) { add("onToolExecutionEnd") },
	}
	if withStepFinish {
		opts.OnStepFinish = func(context.Context, types.StepResult, interface{}) { add("onStepFinish") }
	}
	if _, err := GenerateText(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), order...)
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onToolExecutionStart and onToolExecutionEnd ordering > should call start before finish
func TestTSPortCore4_GenToolExecutionStartBeforeEnd(t *testing.T) {
	if got, want := tsp4OrderRun(t, false), []string{"onToolExecutionStart", "onToolExecutionEnd"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onToolExecutionStart and onToolExecutionEnd ordering > should fire both tool call callbacks before onStepFinish
func TestTSPortCore4_GenToolExecutionCallbacksBeforeStepFinish(t *testing.T) {
	if got, want := tsp4OrderRun(t, true), []string{"onToolExecutionStart", "onToolExecutionEnd", "onStepFinish"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > logWarnings > should call logWarnings with warnings from a single step
func TestTSPortCore4_GenLogWarningsSingleStep(t *testing.T) {
	var mu sync.Mutex
	var calls []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) {
		if o.Model != "tsp4-single-step" {
			return
		}
		mu.Lock()
		calls = append(calls, o)
		mu.Unlock()
	})
	defer SetLogWarnings(nil)
	expected := []types.Warning{
		{Type: "other", Message: "Setting is not supported"},
		{Type: "unsupported", Feature: "temperature", Details: "Temperature parameter not supported"},
	}
	model := r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
		r := r87cgenResult(r87cgenText("Hello, world!"))
		r.Warnings = expected
		return r, nil
	})
	model.ModelName = "tsp4-single-step"
	if _, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "Hello"}); err != nil {
		t.Fatal(err)
	}
	want := []LogWarningsOptions{{Warnings: expected, Provider: "mock-provider", Model: "tsp4-single-step"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("logWarnings calls = %+v, want %+v", calls, want)
	}
}
