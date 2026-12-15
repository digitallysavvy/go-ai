//go:build tsportred

package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// RED (finding): on the redo of an interrupted step Go passes prepareStep the
// instructions the first prepareStep call returned ("Answer briefly. Use
// Celsius."), TS passes the instructions the step started with ("Answer
// briefly."). Runtime and tools contexts already match TS. Build tag
// tsportred keeps the package green until the core owner fixes it.

// TS: packages/ai/src/generate-text/generate-text-steering-interrupt.test.ts :: generateText experimental_steering interrupt > should run prepareStep for the redo with the instructions and contexts that the step started with
func TestTSPortCore8_GenInterruptPrepareStepRedoStartState(t *testing.T) {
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
	p := h.calls[1].Prompt.Messages
	if len(p) == 0 || p[0].Role != types.RoleSystem || userText(p[0]) != "Answer briefly. Use Celsius." {
		t.Fatalf("redo prompt[0] = %+v", p[0])
	}
}
