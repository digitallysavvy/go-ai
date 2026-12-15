package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of generate-text.test.ts onStepError, onStepEnd and model-call
// callback cases that had no Go test yet.

func tsp5FailingModel(err error) *testutil.MockLanguageModel {
	return r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) { return nil, err })
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepError > should be called when the provider call fails
func TestTSPortCore5_GenOnStepErrorWhenProviderCallFails(t *testing.T) {
	providerErr := errors.New("provider failure")
	var starts []OnStepStartEvent
	var errs []OnStepErrorEvent
	ends := 0
	zero := 0
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp5FailingModel(providerErr), Prompt: "test-input", MaxRetries: &zero,
		OnStepStart: func(_ context.Context, e OnStepStartEvent) { starts = append(starts, e) },
		OnStepError: func(_ context.Context, e OnStepErrorEvent) { errs = append(errs, e) },
		OnStepEnd:   func(context.Context, types.StepResult, interface{}) { ends++ },
	})
	if err != providerErr {
		t.Fatalf("err = %v, want the provider error itself", err)
	}
	if ends != 0 || len(errs) != 1 || len(starts) != 1 {
		t.Fatalf("onStepEnd %d, onStepError %d, onStepStart %d; want 0, 1, 1", ends, len(errs), len(starts))
	}
	if errs[0].Error != providerErr {
		t.Errorf("event error = %v", errs[0].Error)
	}
	want := OnStepErrorEvent{OnStepStartEvent: starts[0], Error: providerErr}
	if !reflect.DeepEqual(errs[0], want) {
		t.Errorf("onStepError event = %+v, want the onStepStart event plus the error: %+v", errs[0], want)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepError > should be called with the same wrapped gateway error that is thrown
func TestTSPortCore5_GenOnStepErrorSameGatewayErrorThatIsThrown(t *testing.T) {
	var errs []OnStepErrorEvent
	zero := 0
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp5FailingModel(gatewayerrors.NewGatewayAuthenticationError("", 0, nil, "")), Prompt: "test-input", MaxRetries: &zero,
		OnStepError: func(_ context.Context, e OnStepErrorEvent) { errs = append(errs, e) },
	})
	var auth *gatewayerrors.GatewayAuthenticationError
	if !errors.As(err, &auth) {
		t.Fatalf("err = %T %v, want GatewayAuthenticationError", err, err)
	}
	if len(errs) != 1 || errs[0].Error != err {
		t.Fatalf("onStepError events = %d; thrown %T %v; event %T %v", len(errs), err, err, errs[0].Error, errs[0].Error)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepError > should be called with the abort error when the call is aborted
func TestTSPortCore5_GenOnStepErrorWithAbortError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var errs []OnStepErrorEvent
	ends := 0
	zero := 0
	_, err := GenerateText(ctx, GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			cancel()
			return nil, context.Canceled // TS throws DOMException AbortError
		}),
		Prompt: "test-input", MaxRetries: &zero,
		OnStepEnd:   func(context.Context, types.StepResult, interface{}) { ends++ },
		OnStepError: func(_ context.Context, e OnStepErrorEvent) { errs = append(errs, e) },
	})
	if err == nil {
		t.Fatal("GenerateText succeeded, want an abort error")
	}
	if ends != 0 || len(errs) != 1 || !errors.Is(errs[0].Error, context.Canceled) {
		t.Fatalf("onStepEnd %d, onStepError %d, error %v", ends, len(errs), errs)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepEnd stepNumber > should call onStepEnd with step result
func TestTSPortCore5_GenOnStepEndStepNumber(t *testing.T) {
	var got []OnStepEndEvent
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello!"), Prompt: "test-input",
		OnStepEndEvent: func(_ context.Context, e OnStepEndEvent) { got = append(got, e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].StepNumber != 0 {
		t.Fatalf("onStepEnd events = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepEnd stepNumber > should prefer onStepEnd over deprecated onStepFinish
func TestTSPortCore5_GenOnStepEndPreferredOverOnStepFinish(t *testing.T) {
	var calls []string
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenHello("Hello!"), Prompt: "test-input",
		OnStepEnd:    func(context.Context, types.StepResult, interface{}) { calls = append(calls, "onStepEnd") },
		OnStepFinish: func(context.Context, types.StepResult, interface{}) { calls = append(calls, "onStepFinish") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"onStepEnd"}) {
		t.Fatalf("calls = %v, want [onStepEnd]", calls)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onLanguageModelCallStart and onLanguageModelCallEnd > should fire the model-call callbacks before tool execution and step finish
func TestTSPortCore5_GenModelCallCallbacksOrderAndStartEvent(t *testing.T) {
	var order []string
	var start LanguageModelCallStartEvent
	instr := "test-system"
	i, f := func(v int) *int { return &v }, func(v float64) *float64 { return &v }
	high := types.ReasoningHigh
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: r87cgenModel(func(int, *provider.GenerateOptions) (*types.GenerateResult, error) {
			r := r87cgenToolCalls(r87cgenCall("call-1", "tool1", `{ "value": "test" }`))
			return r, nil
		}),
		Tools:        []types.Tool{tsp5Tool1()},
		Instructions: &instr, Prompt: "test-input", MaxTokens: i(128), Temperature: f(0.7), TopP: f(0.9), TopK: i(40),
		PresencePenalty: f(0.2), FrequencyPenalty: f(0.1), StopSequences: []string{"stop"}, Seed: i(123), Reasoning: &high,
		StopWhen:    []StopCondition{IsStepCount(1)},
		OnStepStart: func(context.Context, OnStepStartEvent) { order = append(order, "onStepStart") },
		OnLanguageModelCallStart: func(_ context.Context, e LanguageModelCallStartEvent) {
			order = append(order, "onLanguageModelCallStart")
			start = e
		},
		OnLanguageModelCallEnd: func(context.Context, LanguageModelCallEndEvent) { order = append(order, "onLanguageModelCallEnd") },
		OnToolExecutionStart:   func(context.Context, OnToolCallStartEvent) { order = append(order, "onToolExecutionStart") },
		OnToolExecutionEnd:     func(context.Context, OnToolCallFinishEvent) { order = append(order, "onToolExecutionEnd") },
		OnStepFinish:           func(context.Context, types.StepResult, interface{}) { order = append(order, "onStepFinish") },
		Internal:               &InternalOptions{GenerateCallID: func() string { return "test-telemetry-call-id" }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"onStepStart", "onLanguageModelCallStart", "onLanguageModelCallEnd", "onToolExecutionStart", "onToolExecutionEnd", "onStepFinish"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
	if start.CallID != "test-telemetry-call-id" || start.Provider != "mock-provider" || start.ModelID != "mock-model-id" || start.Instructions != "test-system" {
		t.Errorf("start event = %+v", start)
	}
	if start.MaxOutputTokens == nil || *start.MaxOutputTokens != 128 || *start.Temperature != 0.7 || *start.TopP != 0.9 || *start.TopK != 40 ||
		*start.PresencePenalty != 0.2 || *start.FrequencyPenalty != 0.1 || !reflect.DeepEqual(start.StopSequences, []string{"stop"}) || *start.Seed != 123 || start.Reasoning == nil || *start.Reasoning != types.ReasoningHigh {
		t.Errorf("start event settings = %+v", start)
	}
	// Go idiom: a string message content is the one-part text content.
	r87cgenCheck(t, "messages", r87cgenMessagesView(t, start.Messages), `[{"role":"user","content":[{"type":"text","text":"test-input"}]}]`)
	r87cgenCheck(t, "tools", r87cgenToolsView(t, start.Tools), `[{"type":"function","name":"tool1","inputSchema":{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"value":{"type":"string"}},"required":["value"],"type":"object"}}]`)
}
