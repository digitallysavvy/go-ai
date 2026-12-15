package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// A steering interrupt redoes the step. PrepareStep runs again and must see
// the state the step started with, not what the first PrepareStep call
// returned for the cancelled model call (TS restores the contexts in
// onInterrupt and keeps instructions for the next step out of the attempt).
// The table overrides one PrepareStep field at a time and checks the input of
// the second call equals the first, for GenerateText and StreamText.

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should run prepareStep for the redo with the instructions and contexts that the step started with
func TestTSPortCore9_GenInterruptPrepareStepRedoStartState(t *testing.T) {
	steering := NewSteering()
	h := &portgenHangingModel{}
	model := h.model(func() { steering.Steer("Use Paris, Texas instead.", WithSteerInterrupt()) },
		func(*provider.GenerateOptions) *types.GenerateResult {
			return portgenText("It is sunny in Paris, Texas.", 10)
		})
	type state struct {
		Instructions string
		Runtime      interface{}
		Tools        map[string]interface{}
	}
	var inputs []state
	instr := "Answer briefly."
	_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Instructions: &instr, Prompt: "What is the weather in Paris?",
		Tools:          []types.Tool{tsp8WeatherTool(func(string) string { return "72" })},
		RuntimeContext: map[string]interface{}{"prepareStepCalls": 0},
		ToolsContext:   map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}, ExperimentalSteering: steering,
		PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
			cur := ""
			if o.Instructions != nil {
				cur = *o.Instructions
			}
			inputs = append(inputs, state{cur, o.RuntimeContext, o.ToolsContext})
			next := cur + " Use Celsius."
			return PrepareStepOptions{Instructions: &next,
				RuntimeContext: map[string]interface{}{"prepareStepCalls": len(inputs)},
				ToolsContext:   map[string]interface{}{"weather": map[string]interface{}{"unit": "celsius"}}}
		}})
	if err != nil {
		t.Fatal(err)
	}
	start := state{"Answer briefly.", map[string]interface{}{"prepareStepCalls": 0}, map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}}
	if len(inputs) != 2 || !reflect.DeepEqual(inputs[0], start) || !reflect.DeepEqual(inputs[1], start) {
		t.Fatalf("prepareStep inputs = %+v, want two of %+v", inputs, start)
	}
	// Go carries the system instructions in Prompt.System, not as a leading
	// system message (TS calls[1].prompt[0]).
	if got := h.calls[1].Prompt.System; got != "Answer briefly. Use Celsius." {
		t.Fatalf("redo prompt system = %q", got)
	}
}

type redoCase struct {
	name     string
	override func(o PrepareStepOptions, alt provider.LanguageModel) PrepareStepOptions
	observe  func(o PrepareStepOptions) interface{}
}

func redoToolNames(ts []types.Tool) []string {
	var n []string
	for _, t := range ts {
		n = append(n, t.Name)
	}
	return n
}

func redoCases() []redoCase {
	f := func(v float64) *float64 { return &v }
	i := func(v int) *int { return &v }
	lvl := types.ReasoningLevel("high")
	return []redoCase{
		{"instructions", func(o PrepareStepOptions, _ provider.LanguageModel) PrepareStepOptions {
			s := "override"
			return PrepareStepOptions{Instructions: &s}
		}, func(o PrepareStepOptions) interface{} { return o.System }},
		{"system", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{System: "override"}
		}, func(o PrepareStepOptions) interface{} { return o.System }},
		{"instruction messages", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{InstructionMessages: []types.Message{{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "override"}}}}}
		}, func(o PrepareStepOptions) interface{} { return [2]interface{}{o.System, len(o.InstructionMessages)} }},
		{"messages", func(o PrepareStepOptions, _ provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{Messages: append(append([]types.Message(nil), o.Messages...), types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "injected"}}})}
		}, func(o PrepareStepOptions) interface{} {
			for _, m := range o.Messages {
				if userText(m) == "injected" {
					return true
				}
			}
			return false
		}},
		{"model", func(_ PrepareStepOptions, alt provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{Model: alt}
		}, func(o PrepareStepOptions) interface{} { return o.Model.ModelID() }},
		{"tool choice", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{ToolChoice: types.ToolChoice{Type: types.ToolChoiceNone}}
		}, func(o PrepareStepOptions) interface{} { return o.ToolChoice }},
		{"active tools", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{ActiveTools: []string{"other"}}
		}, func(o PrepareStepOptions) interface{} { return redoToolNames(o.Tools) }},
		{"tool order", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{ToolOrder: []string{"other", "weather"}}
		}, func(o PrepareStepOptions) interface{} { return [2]interface{}{o.ToolOrder, redoToolNames(o.Tools)} }},
		{"provider options", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{ProviderOptions: map[string]interface{}{"p": map[string]interface{}{"k": "v"}}}
		}, func(o PrepareStepOptions) interface{} { return o.ProviderOptions }},
		{"max output tokens", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{MaxOutputTokens: i(7)}
		}, func(o PrepareStepOptions) interface{} { return o.MaxOutputTokens }},
		{"temperature", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{Temperature: f(0.9)}
		}, func(o PrepareStepOptions) interface{} { return o.Temperature }},
		{"top p", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{TopP: f(0.5)}
		}, func(o PrepareStepOptions) interface{} { return o.TopP }},
		{"top k", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{TopK: i(3)}
		}, func(o PrepareStepOptions) interface{} { return o.TopK }},
		{"presence penalty", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{PresencePenalty: f(0.3)}
		}, func(o PrepareStepOptions) interface{} { return o.PresencePenalty }},
		{"frequency penalty", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{FrequencyPenalty: f(0.4)}
		}, func(o PrepareStepOptions) interface{} { return o.FrequencyPenalty }},
		{"stop sequences", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{StopSequences: []string{"STOP"}}
		}, func(o PrepareStepOptions) interface{} { return o.StopSequences }},
		{"seed", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{Seed: i(42)}
		}, func(o PrepareStepOptions) interface{} { return o.Seed }},
		{"reasoning", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{Reasoning: &lvl}
		}, func(o PrepareStepOptions) interface{} { return o.Reasoning }},
		{"runtime context", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{RuntimeContext: map[string]interface{}{"n": 1}}
		}, func(o PrepareStepOptions) interface{} { return o.RuntimeContext }},
		{"tools context", func(PrepareStepOptions, provider.LanguageModel) PrepareStepOptions {
			return PrepareStepOptions{ToolsContext: map[string]interface{}{"weather": "celsius"}}
		}, func(o PrepareStepOptions) interface{} { return o.ToolsContext }},
	}
}

func redoTools() []types.Tool {
	a := tsp8WeatherTool(func(string) string { return "72" })
	b := tsp8WeatherTool(func(string) string { return "72" })
	b.Name = "other"
	return []types.Tool{a, b}
}

func redoAlt(base *testutil.MockLanguageModel) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{ProviderName: "p", ModelName: "alt", ToolSupport: true,
		DoGenerateFunc: base.DoGenerateFunc, DoStreamFunc: base.DoStreamFunc}
}

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should run prepareStep for the redo with the instructions and contexts that the step started with
func TestTSPortCore9_GenInterruptPrepareStepRedoEveryField(t *testing.T) {
	for _, c := range redoCases() {
		t.Run(c.name, func(t *testing.T) {
			steering := NewSteering()
			h := &portgenHangingModel{}
			model := h.model(func() { steering.Steer("Use Paris, Texas instead.", WithSteerInterrupt()) },
				func(*provider.GenerateOptions) *types.GenerateResult { return portgenText("done", 10) })
			alt := redoAlt(model)
			var seen []interface{}
			instr := "Answer briefly."
			_, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Instructions: &instr, Prompt: "What is the weather in Paris?",
				Tools: redoTools(), ExperimentalSteering: steering,
				RuntimeContext: map[string]interface{}{"n": 0}, ToolsContext: map[string]interface{}{"weather": "fahrenheit"},
				PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
					seen = append(seen, c.observe(o))
					return c.override(o, alt)
				}})
			if err != nil {
				t.Fatal(err)
			}
			if len(seen) != 2 || !reflect.DeepEqual(seen[0], seen[1]) {
				t.Fatalf("prepareStep inputs on first call and redo = %#v", seen)
			}
		})
	}
}

func TestTSPortCore9_StreamInterruptPrepareStepRedoEveryField(t *testing.T) {
	for _, c := range redoCases() {
		t.Run(c.name, func(t *testing.T) {
			steering := NewSteering()
			calls := &port2streamCalls{}
			model := port2streamModel(calls, func(n int, ctx context.Context) (provider.TextStream, error) {
				if n == 1 {
					stream := port2streamHang(ctx, nil, provider.StreamChunk{Type: provider.ChunkTypeStreamStart})
					steering.Steer("Use Paris, Texas instead.", WithSteerInterrupt())
					return stream, nil
				}
				return testutil.NewMockTextStream(port2streamTextChunks("done")), nil
			})
			alt := redoAlt(model)
			var seen []interface{}
			instr := "Answer briefly."
			result, err := StreamText(context.Background(), StreamTextOptions{Model: model, Instructions: &instr, Prompt: "What is the weather in Paris?",
				Tools: redoTools(), ExperimentalSteering: steering,
				RuntimeContext: map[string]interface{}{"n": 0}, ToolsContext: map[string]interface{}{"weather": "fahrenheit"},
				PrepareStep: func(_ context.Context, o PrepareStepOptions) PrepareStepOptions {
					seen = append(seen, c.observe(o))
					return c.override(o, alt)
				}})
			if err != nil {
				t.Fatal(err)
			}
			port2streamCollect(t, result)
			if len(seen) != 2 || !reflect.DeepEqual(seen[0], seen[1]) {
				t.Fatalf("prepareStep inputs on first call and redo = %#v", seen)
			}
		})
	}
}
