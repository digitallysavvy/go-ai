package ai

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/prompt/prepare-tools.test.ts (ai@7.0.187).
// prepareTools has no standalone Go function: GenerateText resolves the step
// tools (resolveStepTools, orderStepTools) and hands them to the model, so each
// case runs GenerateText with a mock model and reads GenerateOptions.Tools.
// The TS input schemas come from zod; Go tools carry the JSON schema itself, so
// the schema in each snapshot is the Parameters value and the assertion is that
// it reaches the model unchanged (the zod-to-JSON-schema conversion is not
// asserted).

func tsPC16Schema(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{
		"$schema":              "http://json-schema.org/draft-07/schema#",
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		list := make([]interface{}, len(required))
		for i, name := range required {
			list[i] = name
		}
		schema["required"] = list
	}
	return schema
}

func tsPC16ModelTools(t *testing.T, opts GenerateTextOptions) []types.Tool {
	t.Helper()
	var got []types.Tool
	opts.Model = &testutil.MockLanguageModel{
		DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			got = o.Tools
			return &types.GenerateResult{Text: "ok", FinishReason: types.FinishReasonStop}, nil
		},
	}
	opts.Prompt = "hi"
	if _, err := GenerateText(context.Background(), opts); err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	return got
}

func tsPC16Names(tools []types.Tool) []string {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return names
}

func tsPC16MockTools() []types.Tool {
	return []types.Tool{
		{Name: "tool1", Description: "Tool 1 description", Parameters: tsPC16Schema(map[string]interface{}{})},
		{Name: "tool2", Description: "Tool 2 description", Parameters: tsPC16Schema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "city")},
	}
}

func tsPC16ProviderTool() types.Tool {
	return types.Tool{Name: "providerTool", Type: types.ToolTypeProviderDefined, ProviderID: "provider.tool-id", ProviderArgs: map[string]interface{}{"key": "value"}}
}

func TestTSPortCore16_PrepareTools(t *testing.T) {
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > returns undefined when tools are not provided
	t.Run("returns undefined when tools are not provided", func(t *testing.T) {
		if got := tsPC16ModelTools(t, GenerateTextOptions{}); len(got) != 0 {
			t.Errorf("tools = %v, want none", tsPC16Names(got))
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > returns all tools
	t.Run("returns all tools", func(t *testing.T) {
		tools := tsPC16MockTools()
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: tools})
		if len(got) != 2 {
			t.Fatalf("tools = %v, want tool1, tool2", tsPC16Names(got))
		}
		for i, want := range tools {
			if got[i].Name != want.Name || got[i].Description != want.Description || !reflect.DeepEqual(got[i].Parameters, want.Parameters) {
				t.Errorf("tool %d = %+v, want name %q description %q schema %v", i, got[i], want.Name, want.Description, want.Parameters)
			}
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > handles provider-defined tools
	t.Run("handles provider-defined tools", func(t *testing.T) {
		tools := append(tsPC16MockTools(), tsPC16ProviderTool())
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: tools})
		if !reflect.DeepEqual(tsPC16Names(got), []string{"tool1", "tool2", "providerTool"}) {
			t.Fatalf("tools = %v", tsPC16Names(got))
		}
		p := got[2]
		if p.Type != types.ToolTypeProviderDefined || p.ProviderID != "provider.tool-id" || !reflect.DeepEqual(p.ProviderArgs, map[string]interface{}{"key": "value"}) {
			t.Errorf("provider tool = %+v, want type provider, id provider.tool-id, args {key: value}", p)
		}
	})
	zero := func(name, description string) types.Tool {
		return types.Tool{Name: name, Description: description, Parameters: tsPC16Schema(map[string]interface{}{})}
	}
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > orders tools according to a partial toolOrder and appends omitted tools alphabetically
	t.Run("orders tools according to a partial toolOrder and appends omitted tools alphabetically", func(t *testing.T) {
		got := tsPC16ModelTools(t, GenerateTextOptions{
			Tools:     []types.Tool{zero("zebra", "Zebra tool"), zero("alpha", "Alpha tool"), tsPC16ProviderTool(), zero("middle", "Middle tool")},
			ToolOrder: []string{"middle"},
		})
		if want := []string{"middle", "alpha", "providerTool", "zebra"}; !reflect.DeepEqual(tsPC16Names(got), want) {
			t.Errorf("order = %v, want %v", tsPC16Names(got), want)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > preserves toolOrder entries before alphabetically sorting the remaining tools
	t.Run("preserves toolOrder entries before alphabetically sorting the remaining tools", func(t *testing.T) {
		got := tsPC16ModelTools(t, GenerateTextOptions{
			Tools:     []types.Tool{zero("zebra", "Zebra tool"), zero("alpha", "Alpha tool"), zero("middle", "Middle tool")},
			ToolOrder: []string{"zebra", "middle"},
		})
		if want := []string{"zebra", "middle", "alpha"}; !reflect.DeepEqual(tsPC16Names(got), want) {
			t.Errorf("order = %v, want %v", tsPC16Names(got), want)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > does not duplicate tools when toolOrder contains duplicate names
	t.Run("does not duplicate tools when toolOrder contains duplicate names", func(t *testing.T) {
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: tsPC16MockTools(), ToolOrder: []string{"tool2", "tool2"}})
		if want := []string{"tool2", "tool1"}; !reflect.DeepEqual(tsPC16Names(got), want) {
			t.Errorf("order = %v, want %v", tsPC16Names(got), want)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > passes through provider options
	t.Run("passes through provider options", func(t *testing.T) {
		tool := zero("tool1", "Tool 1 description")
		tool.ProviderOptions = map[string]interface{}{"aProvider": map[string]interface{}{"aSetting": "aValue"}}
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: []types.Tool{tool}})
		if len(got) != 1 || !reflect.DeepEqual(got[0].ProviderOptions, tool.ProviderOptions) {
			t.Errorf("tools = %+v, want providerOptions %v", got, tool.ProviderOptions)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > passes through strict mode settings
	t.Run("passes through strict mode settings", func(t *testing.T) {
		strict := true
		tool := zero("tool1", "Tool 1 description")
		tool.Strict = &strict
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: []types.Tool{tool}})
		if len(got) != 1 || got[0].Strict == nil || !*got[0].Strict {
			t.Errorf("tools = %+v, want strict true", got)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > passes through input examples
	t.Run("passes through input examples", func(t *testing.T) {
		tool := types.Tool{
			Name: "tool1", Description: "Tool 1 description",
			Parameters:    tsPC16Schema(map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "city"),
			InputExamples: []types.ToolInputExample{{Input: map[string]interface{}{"city": "New York"}}},
		}
		got := tsPC16ModelTools(t, GenerateTextOptions{Tools: []types.Tool{tool}})
		if len(got) != 1 || !reflect.DeepEqual(got[0].InputExamples, tool.InputExamples) {
			t.Errorf("tools = %+v, want input examples %v", got, tool.InputExamples)
		}
	})
	// TS: packages/ai/src/prompt/prepare-tools.test.ts :: prepareTools > resolves function descriptions from toolsContext and sandbox
	t.Run("resolves function descriptions from toolsContext and sandbox", func(t *testing.T) {
		// The Go sandbox is an opaque value; the stand-in carries the
		// description the TS SandboxSession has.
		type sandbox struct{ description string }
		session := sandbox{description: "test-sandbox"}
		contextual := zero("contextual", "")
		contextual.Type = "dynamic"
		contextual.DescriptionFunc = func(_ context.Context, o types.ToolDescriptionOptions) string {
			return fmt.Sprintf("User is %v", o.Context.(map[string]interface{})["userName"])
		}
		withSandbox := zero("withSandbox", "")
		withSandbox.Type = "dynamic"
		withSandbox.DescriptionFunc = func(_ context.Context, o types.ToolDescriptionOptions) string {
			if s, ok := o.ExperimentalSandbox.(sandbox); ok {
				return "Env: " + s.description
			}
			return "Env: none"
		}
		got := tsPC16ModelTools(t, GenerateTextOptions{
			Tools:               []types.Tool{contextual, withSandbox},
			ToolsContext:        map[string]interface{}{"contextual": map[string]interface{}{"userName": "Ada"}},
			ExperimentalSandbox: session,
		})
		if len(got) != 2 || got[0].Name != "contextual" || got[0].Description != "User is Ada" || got[1].Name != "withSandbox" || got[1].Description != "Env: test-sandbox" {
			t.Errorf("tools = %+v", got)
		}
	})
}
