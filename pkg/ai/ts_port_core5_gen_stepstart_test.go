package ai

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of generate-text.test.ts "options.onStepStart" cases that had no Go
// test for GenerateText (the streamText equivalents live in r71_stream_test.go).

// tsp5ToolLoopModel answers calls 0..(n-1) with a tool1 call (id call-<n>, input
// {"value":"test"}) and then "Final answer.", like the TS responseCount switch.
func tsp5ToolLoopModel(toolSteps int, onCall func(*provider.GenerateOptions)) *testutil.MockLanguageModel {
	var mu sync.Mutex
	n := 0
	return r87cgenModel(func(_ int, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		mu.Lock()
		n++
		c := n
		mu.Unlock()
		if onCall != nil {
			onCall(o)
		}
		if c <= toolSteps {
			return r87cgenToolCalls(r87cgenCall("call-"+string(rune('0'+c)), "tool1", `{ "value": "test" }`)), nil
		}
		return r87cgenResult(r87cgenText("Final answer.")), nil
	})
}

func tsp5Tool1() types.Tool {
	return r87cgenTool("tool1", func(in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
		return in["value"].(string) + "-result", nil
	}, "value")
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepStart > should reflect model changes from prepareStep
func TestTSPortCore5_GenOnStepStartReflectsPrepareStepModel(t *testing.T) {
	alternate := &testutil.MockLanguageModel{ModelName: "alternate-model-id", ProviderName: "alternate-provider", DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return r87cgenResult(r87cgenText("Final answer.")), nil
	}}
	var events []OnStepStartEvent
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp5ToolLoopModel(5, nil), Tools: []types.Tool{tsp5Tool1()}, Prompt: "test-input",
		StopWhen: []StopCondition{IsStepCount(3)},
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			if s.StepNumber == 1 {
				return PrepareStepOptions{Model: alternate}
			}
			return PrepareStepOptions{}
		},
		OnStepStart: func(_ context.Context, e OnStepStartEvent) { events = append(events, e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 2 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0].Provider != "mock-provider" || events[0].ModelID != "mock-model-id" || events[1].Provider != "alternate-provider" || events[1].ModelID != "alternate-model-id" {
		t.Errorf("step 0 %s/%s, step 1 %s/%s", events[0].Provider, events[0].ModelID, events[1].Provider, events[1].ModelID)
	}
}

type tsp5CallSettings struct {
	MaxOutputTokens  *int
	Temperature      *float64
	TopP             *float64
	TopK             *int
	PresencePenalty  *float64
	FrequencyPenalty *float64
	StopSequences    []string
	Seed             *int
	Reasoning        *types.ReasoningLevel
}

type tsp5SettingsIntegration struct {
	telemetry.NoopTelemetryIntegration
	mu  sync.Mutex
	got []tsp5CallSettings
}

func (i *tsp5SettingsIntegration) OnLanguageModelCallStart(ctx context.Context, e telemetry.LanguageModelCallStartEvent) context.Context {
	i.mu.Lock()
	i.got = append(i.got, tsp5CallSettings{e.MaxOutputTokens, e.Temperature, e.TopP, e.TopK, e.PresencePenalty, e.FrequencyPenalty, e.StopSequences, e.Seed, nil})
	i.mu.Unlock()
	return ctx
}

// Covers generateText > options.onStepStart > should apply prepareStep model call settings only to the current step
// except the telemetry event's reasoning, which telemetry.LanguageModelCallStartEvent cannot carry (withheld).
func TestTSPortCore5_GenPrepareStepCallSettingsApplyToCurrentStepOnly(t *testing.T) {
	i, f, f64 := func(v int) *int { return &v }, func(v float64) *float64 { return &v }, types.ReasoningLevel("")
	_ = f64
	r := func(v types.ReasoningLevel) *types.ReasoningLevel { return &v }
	var modelCalls []tsp5CallSettings
	var starts []tsp5CallSettings
	integ := &tsp5SettingsIntegration{}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp5ToolLoopModel(2, func(o *provider.GenerateOptions) {
			modelCalls = append(modelCalls, tsp5CallSettings{o.MaxTokens, o.Temperature, o.TopP, o.TopK, o.PresencePenalty, o.FrequencyPenalty, o.StopSequences, o.Seed, o.Reasoning})
		}),
		Tools: []types.Tool{tsp5Tool1()}, Prompt: "test-input", StopWhen: []StopCondition{IsStepCount(3)},
		MaxTokens: i(100), Temperature: f(1), TopP: f(0.9), TopK: i(40), PresencePenalty: f(0.4), FrequencyPenalty: f(0.3),
		StopSequences: []string{"outer"}, Seed: i(123), Reasoning: r(types.ReasoningHigh),
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			switch s.StepNumber {
			case 1:
				return PrepareStepOptions{MaxOutputTokens: i(50), Temperature: f(0), TopP: f(0.5), TopK: i(10), PresencePenalty: f(0), FrequencyPenalty: f(-0.2),
					StopSequences: []string{}, Seed: i(0), Reasoning: r(types.ReasoningDefault)}
			}
			// TS step 2 returns {temperature: undefined}: nothing overridden.
			return PrepareStepOptions{}
		},
		OnLanguageModelCallStart: func(_ context.Context, e LanguageModelCallStartEvent) {
			starts = append(starts, tsp5CallSettings{e.MaxOutputTokens, e.Temperature, e.TopP, e.TopK, e.PresencePenalty, e.FrequencyPenalty, e.StopSequences, e.Seed, e.Reasoning})
		},
		Telemetry: &TelemetrySettings{IsEnabled: boolPtr(true), Integrations: []telemetry.TelemetryIntegration{integ}},
	})
	if err != nil {
		t.Fatal(err)
	}
	outer := tsp5CallSettings{i(100), f(1), f(0.9), i(40), f(0.4), f(0.3), []string{"outer"}, i(123), r(types.ReasoningHigh)}
	step := tsp5CallSettings{i(50), f(0), f(0.5), i(10), f(0), f(-0.2), []string{}, i(0), r(types.ReasoningDefault)}
	want := []tsp5CallSettings{outer, step, outer}
	// telemetry.LanguageModelCallStartEvent has no Reasoning field (finding):
	// the telemetry events are compared without it.
	for n := range integ.got {
		integ.got[n].Reasoning = want[n].Reasoning
	}
	for name, got := range map[string][]tsp5CallSettings{"model call options": modelCalls, "onLanguageModelCallStart events": starts, "telemetry model call start events": integ.got} {
		if len(got) != 3 {
			t.Errorf("%s = %d, want 3", name, len(got))
			continue
		}
		for n := range want {
			// An empty stop-sequence list is the step's explicit override.
			if got[n].StopSequences == nil && want[n].StopSequences != nil {
				got[n].StopSequences = []string{}
			}
			if !reflect.DeepEqual(got[n], want[n]) {
				t.Errorf("%s step %d = %+v, want %+v", name, n, got[n], want[n])
			}
		}
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepStart > should validate model call settings returned from prepareStep
func TestTSPortCore5_GenPrepareStepSettingsAreValidated(t *testing.T) {
	zero := 0
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: &testutil.MockLanguageModel{}, Prompt: "test-input",
		PrepareStep: func(context.Context, PrepareStepOptions) PrepareStepOptions {
			return PrepareStepOptions{MaxOutputTokens: &zero}
		},
	})
	if err == nil || !strings.Contains(err.Error(), "maxOutputTokens must be >= 1") {
		t.Fatalf("err = %v, want maxOutputTokens must be >= 1", err)
	}
}

// TS: packages/ai/src/generate-text/generate-text.test.ts :: generateText > options.onStepStart > should pass initialInstructions, initialMessages, and responseMessages to prepareStep
func TestTSPortCore5_GenPrepareStepInitialInstructionsAndResponseMessages(t *testing.T) {
	type call struct {
		instructions, initialInstructions *string
		initialMessages, responseMessages []types.Message
		messages                          []types.Message
	}
	var calls []call
	var prompts []types.Prompt
	instr := "test instructions"
	userMsg := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "test-input"}}}
	_, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: tsp5ToolLoopModel(1, func(o *provider.GenerateOptions) { prompts = append(prompts, o.Prompt) }), Tools: []types.Tool{tsp5Tool1()},
		Instructions: &instr, Messages: []types.Message{userMsg}, StopWhen: []StopCondition{IsStepCount(3)},
		PrepareStep: func(_ context.Context, s PrepareStepOptions) PrepareStepOptions {
			calls = append(calls, call{s.Instructions, s.InitialInstructions, append([]types.Message(nil), s.InitialMessages...), append([]types.Message(nil), s.ResponseMessages...), append([]types.Message(nil), s.Messages...)})
			if s.StepNumber == 0 {
				p := "prepared instructions"
				return PrepareStepOptions{Instructions: &p}
			}
			return PrepareStepOptions{}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 {
		t.Fatalf("prepareStep calls = %d, want 2", len(calls))
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	if str(calls[0].instructions) != "test instructions" || str(calls[0].initialInstructions) != "test instructions" {
		t.Errorf("call 0 instructions %s initial %s", str(calls[0].instructions), str(calls[0].initialInstructions))
	}
	// Go idiom: a string content is the one-part text content.
	wantUser := `[{"role":"user","content":[{"type":"text","text":"test-input"}]}]`
	r87cgenCheck(t, "call 0 initialMessages", r87cgenMessagesView(t, calls[0].initialMessages), wantUser)
	if len(calls[0].responseMessages) != 0 {
		t.Errorf("call 0 responseMessages = %v, want none", calls[0].responseMessages)
	}
	r87cgenCheck(t, "call 0 messages", r87cgenMessagesView(t, calls[0].messages), wantUser)
	if str(calls[1].instructions) != "prepared instructions" || str(calls[1].initialInstructions) != "test instructions" {
		t.Errorf("call 1 instructions %s initial %s", str(calls[1].instructions), str(calls[1].initialInstructions))
	}
	r87cgenCheck(t, "call 1 initialMessages", r87cgenMessagesView(t, calls[1].initialMessages), wantUser)
	r87cgenCheck(t, "call 1 responseMessages", r87cgenMessagesView(t, calls[1].responseMessages), `[{"role":"assistant","content":[{"type":"tool-call","toolCallId":"call-1","toolName":"tool1","input":{"value":"test"}}]},{"role":"tool","content":[{"type":"tool-result","toolCallId":"call-1","toolName":"tool1","output":{"type":"text","value":"test-result"}}]}]`)
	if want := append(append([]types.Message(nil), calls[1].initialMessages...), calls[1].responseMessages...); !reflect.DeepEqual(calls[1].messages, want) {
		t.Errorf("call 1 messages = %+v, want initialMessages + responseMessages", calls[1].messages)
	}
	if len(prompts) != 2 || prompts[1].System != "prepared instructions" {
		t.Errorf("model call 1 system prompt = %+v, want prepared instructions", prompts)
	}
}
