package middleware

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func core21Obj(props map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": props}
}

func core21Weather(desc string, examples ...map[string]interface{}) types.Tool {
	tl := types.Tool{
		Name:        "weather",
		Description: desc,
		Parameters:  core21Obj(map[string]interface{}{"location": map[string]interface{}{"type": "string"}}),
	}
	for _, e := range examples {
		tl.InputExamples = append(tl.InputExamples, types.ToolInputExample{Input: e})
	}
	return tl
}

func core21ToolsTransform(t *testing.T, opts *AddToolInputExamplesOptions, tools []types.Tool) *provider.GenerateOptions {
	t.Helper()
	p := core21BaseParams()
	p.Tools = tools
	got, err := AddToolInputExamplesMiddleware(opts).TransformParams(context.Background(), "generate", p, &testutil.MockLanguageModel{})
	if err != nil {
		t.Fatalf("TransformParams: %v", err)
	}
	return got
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > transformParams > should append examples to tool description
func TestTSPortCore21AddToolInputExamplesAppend(t *testing.T) {
	got := core21ToolsTransform(t, nil, []types.Tool{core21Weather("Get the weather in a location",
		map[string]interface{}{"location": "San Francisco"}, map[string]interface{}{"location": "London"})})
	want := core21Weather("Get the weather in a location\n\nInput Examples:\n{\"location\":\"San Francisco\"}\n{\"location\":\"London\"}")
	if !reflect.DeepEqual(got.Tools, []types.Tool{want}) {
		t.Fatalf("tools = %#v, want %#v", got.Tools, []types.Tool{want})
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > transformParams > should handle tool without existing description
func TestTSPortCore21AddToolInputExamplesNoDescription(t *testing.T) {
	got := core21ToolsTransform(t, nil, []types.Tool{core21Weather("", map[string]interface{}{"location": "Berlin"})})
	want := core21Weather("Input Examples:\n{\"location\":\"Berlin\"}")
	if !reflect.DeepEqual(got.Tools, []types.Tool{want}) {
		t.Fatalf("tools = %#v, want %#v", got.Tools, []types.Tool{want})
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > examplesPrefix > should use provided examplesPrefix as header
func TestTSPortCore21AddToolInputExamplesPrefix(t *testing.T) {
	got := core21ToolsTransform(t, &AddToolInputExamplesOptions{Prefix: "Here are some example inputs:"},
		[]types.Tool{core21Weather("Get the weather", map[string]interface{}{"location": "Paris"})})
	if want := "Get the weather\n\nHere are some example inputs:\n{\"location\":\"Paris\"}"; got.Tools[0].Description != want {
		t.Fatalf("description = %q, want %q", got.Tools[0].Description, want)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > formatExample > should use default JSON.stringify format
func TestTSPortCore21AddToolInputExamplesDefaultFormat(t *testing.T) {
	// Go encodes map keys sorted (query, limit would be limit, query); the TS input is an object with
	// insertion order query then limit. Go's JSON form therefore orders the keys alphabetically.
	tl := types.Tool{Name: "search", Description: "Search for items", Parameters: core21Obj(map[string]interface{}{
		"query": map[string]interface{}{"type": "string"}, "limit": map[string]interface{}{"type": "number"},
	}), InputExamples: []types.ToolInputExample{{Input: map[string]interface{}{"query": "test", "limit": 10}}}}
	got := core21ToolsTransform(t, nil, []types.Tool{tl})
	want := "Search for items\n\nInput Examples:\n" + `{"limit":10,"query":"test"}`
	if got.Tools[0].Description != want {
		t.Fatalf("description = %q, want %q (TS: key order query, limit; Go: sorted keys)", got.Tools[0].Description, want)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > formatExample > should use custom format function
func TestTSPortCore21AddToolInputExamplesCustomFormat(t *testing.T) {
	opts := &AddToolInputExamplesOptions{Format: func(ex types.ToolInputExample, i int) string {
		b, _ := json.Marshal(ex.Input)
		return fmt.Sprintf("%d. %s", i+1, b)
	}}
	got := core21ToolsTransform(t, opts, []types.Tool{core21Weather("Get the weather",
		map[string]interface{}{"location": "Paris"}, map[string]interface{}{"location": "Tokyo"})})
	if want := "Get the weather\n\nInput Examples:\n1. {\"location\":\"Paris\"}\n2. {\"location\":\"Tokyo\"}"; got.Tools[0].Description != want {
		t.Fatalf("description = %q, want %q", got.Tools[0].Description, want)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > removeInputExamples > should remove inputExamples by default
func TestTSPortCore21AddToolInputExamplesRemoveByDefault(t *testing.T) {
	got := core21ToolsTransform(t, nil, []types.Tool{core21Weather("Get the weather", map[string]interface{}{"location": "NYC"})})
	if got.Tools[0].InputExamples != nil {
		t.Fatalf("inputExamples = %#v, want unset", got.Tools[0].InputExamples)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > removeInputExamples > should keep inputExamples when remove is false
func TestTSPortCore21AddToolInputExamplesKeepWhenRemoveFalse(t *testing.T) {
	no := false
	got := core21ToolsTransform(t, &AddToolInputExamplesOptions{Remove: &no}, []types.Tool{core21Weather("Get the weather", map[string]interface{}{"location": "NYC"})})
	want := []types.ToolInputExample{{Input: map[string]interface{}{"location": "NYC"}}}
	if !reflect.DeepEqual(got.Tools[0].InputExamples, want) {
		t.Fatalf("inputExamples = %#v, want %#v", got.Tools[0].InputExamples, want)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should pass through tools without inputExamples
func TestTSPortCore21AddToolInputExamplesNoExamples(t *testing.T) {
	in := core21Weather("Get the weather")
	got := core21ToolsTransform(t, nil, []types.Tool{in})
	if !reflect.DeepEqual(got.Tools, []types.Tool{core21Weather("Get the weather")}) {
		t.Fatalf("tools = %#v", got.Tools)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should pass through tools with empty inputExamples array
func TestTSPortCore21AddToolInputExamplesEmptyExamples(t *testing.T) {
	in := core21Weather("Get the weather")
	in.InputExamples = []types.ToolInputExample{}
	got := core21ToolsTransform(t, nil, []types.Tool{in})
	if got.Tools[0].Description != "Get the weather" {
		t.Fatalf("description = %q", got.Tools[0].Description)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should pass through provider tools unchanged
func TestTSPortCore21AddToolInputExamplesProviderToolUnchanged(t *testing.T) {
	mk := func() types.Tool {
		return types.Tool{Name: "web_search", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20250305", ProviderArgs: map[string]interface{}{"maxUses": 5}}
	}
	got := core21ToolsTransform(t, nil, []types.Tool{mk()})
	if !reflect.DeepEqual(got.Tools, []types.Tool{mk()}) {
		t.Fatalf("tools = %#v, want %#v", got.Tools, []types.Tool{mk()})
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should handle multiple tools with mixed examples
func TestTSPortCore21AddToolInputExamplesMixed(t *testing.T) {
	timeTool := func() types.Tool {
		return types.Tool{Name: "time", Description: "Get the current time", Parameters: core21Obj(map[string]interface{}{"timezone": map[string]interface{}{"type": "string"}})}
	}
	got := core21ToolsTransform(t, nil, []types.Tool{core21Weather("Get the weather", map[string]interface{}{"location": "NYC"}), timeTool()})
	want := []types.Tool{core21Weather("Get the weather\n\nInput Examples:\n{\"location\":\"NYC\"}"), timeTool()}
	if !reflect.DeepEqual(got.Tools, want) {
		t.Fatalf("tools = %#v, want %#v", got.Tools, want)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should handle empty tools array
func TestTSPortCore21AddToolInputExamplesEmptyTools(t *testing.T) {
	got := core21ToolsTransform(t, nil, []types.Tool{})
	if got.Tools == nil || len(got.Tools) != 0 {
		t.Fatalf("tools = %#v, want empty non-nil", got.Tools)
	}
}

// TS: packages/ai/src/middleware/add-tool-input-examples-middleware.test.ts :: addToolInputExamplesMiddleware > edge cases > should handle undefined tools
func TestTSPortCore21AddToolInputExamplesUndefinedTools(t *testing.T) {
	got := core21ToolsTransform(t, nil, nil)
	if got.Tools != nil {
		t.Fatalf("tools = %#v, want nil (undefined)", got.Tools)
	}
}
