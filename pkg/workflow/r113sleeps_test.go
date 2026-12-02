package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r113sleepsToolsModel answers its first stream with a weather tool call and
// the next one with text, and records the tools each step sent to the model.
type r113sleepsToolsModel struct {
	wfMockModel
	mu    sync.Mutex
	steps [][]types.Tool
}

func (m *r113sleepsToolsModel) DoStream(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	m.mu.Lock()
	m.steps = append(m.steps, append([]types.Tool(nil), o.Tools...))
	n := len(m.steps)
	m.mu.Unlock()
	if n == 1 {
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
		}), nil
	}
	return testutil.NewMockTextStream([]provider.StreamChunk{
		{Type: provider.ChunkTypeText, Text: "done"},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	}), nil
}

// TS model-call-iterator.test.ts "tool set passed to model steps > follows the
// active tools and tools context of each step": step 0 sends only the active
// tool with its description resolved from step 0's tools context; step 1 has no
// activeTools so it sends every tool, with the description resolved from step
// 1's tools context; the input schema of a tool is the same in both steps.
func TestR113sleepsToolSetFollowsActiveToolsAndToolsContextOfEachStep(t *testing.T) {
	m := &r113sleepsToolsModel{}
	weather := types.Tool{
		Name:       "weather",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}},
		DescriptionFunc: func(_ context.Context, o types.ToolDescriptionOptions) string {
			c, _ := o.Context.(map[string]interface{})
			return fmt.Sprintf("Weather, unit %v", c["unit"])
		},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		},
	}
	search := types.Tool{Name: "search", Description: "Search", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}}}
	a, err := NewWorkflowAgent(WorkflowAgent{
		Model: m, Tools: []types.Tool{weather, search},
		PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			switch o.StepNumber {
			case 0:
				o.ActiveTools = []string{"weather"}
				o.ToolsContext = map[string]interface{}{"weather": map[string]interface{}{"unit": "celsius"}}
			case 1:
				o.ActiveTools = nil
				o.ToolsContext = map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}
			}
			return o, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := res.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	if len(m.steps) != 2 {
		t.Fatalf("model steps = %d", len(m.steps))
	}
	names := func(ts []types.Tool) string {
		var n []string
		for _, x := range ts {
			n = append(n, x.Name)
		}
		return strings.Join(n, ",")
	}
	desc := func(ts []types.Tool, name string) string {
		for _, x := range ts {
			if x.Name == name {
				return x.Description
			}
		}
		return "<missing>"
	}
	if names(m.steps[0]) != "weather" || desc(m.steps[0], "weather") != "Weather, unit celsius" {
		t.Fatalf("step 0 tools = %s / %q", names(m.steps[0]), desc(m.steps[0], "weather"))
	}
	if names(m.steps[1]) != "weather,search" || desc(m.steps[1], "weather") != "Weather, unit fahrenheit" {
		t.Fatalf("step 1 tools = %s / %q", names(m.steps[1]), desc(m.steps[1], "weather"))
	}
	js := func(v interface{}) string { b, _ := json.Marshal(v); return string(b) }
	if js(m.steps[0][0].Parameters) != js(m.steps[1][0].Parameters) || !strings.Contains(js(m.steps[1][0].Parameters), `"required":["city"]`) {
		t.Fatalf("schemas: %s vs %s", js(m.steps[0][0].Parameters), js(m.steps[1][0].Parameters))
	}
	if !strings.Contains(js(m.steps[1][1].Parameters), `"query"`) {
		t.Fatalf("search schema = %s", js(m.steps[1][1].Parameters))
	}
}
