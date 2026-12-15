package bedrock

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts.
// TS prepareTools({tools, toolChoice, modelId, modelFamily,
// disableParallelToolUse, rejectsForcedToolUse}) is prepareBedrockTools; the
// result's toolConfig / additionalTools / toolWarnings are ToolConfig /
// AdditionalTools / Warnings. A TS undefined toolChoice is hasToolChoice=false.

const (
	tsptAnthropicModel    = "anthropic.claude-sonnet-4-5-20250929-v1:0"
	tsptNonAnthropicModel = "meta.llama3-70b-instruct-v1:0"
	tsptCustomProfile     = "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/custom-profile"
)

func tsptFn(name, desc string, schema interface{}) types.Tool {
	return types.Tool{Type: types.ToolTypeFunction, Name: name, Description: desc, Parameters: schema}
}

func tsptProvider(id, name string) types.Tool {
	return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: name, ProviderArgs: map[string]interface{}{}}
}

func tsptSpecNames(t *testing.T, r preparedTools) []string {
	t.Helper()
	var out []string
	for _, tool := range r.ToolConfig.Tools {
		out = append(out, tool["toolSpec"].(map[string]interface{})["name"].(string))
	}
	return out
}

func TestTSPortPrepareTools(t *testing.T) {
	emptyObj := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
	weather := tsptFn("getWeather", "Get weather", map[string]interface{}{"type": "object"})
	timeTool := tsptFn("getTime", "Get time", map[string]interface{}{"type": "object"})

	for _, c := range []struct {
		title, desc string
	}{
		// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool description handling > should exclude description when it is empty string
		{"empty description", ""},
		// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool description handling > should exclude description when it is whitespace-only
		{"whitespace description", "   "},
	} {
		t.Run(c.title, func(t *testing.T) {
			r := prepareBedrockTools([]types.Tool{tsptFn("testFunction", c.desc, emptyObj)}, types.ToolChoice{}, false, tsptAnthropicModel, "", nil, nil, false)
			spec := r.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})
			if _, has := spec["description"]; has {
				t.Fatalf("description present: %v", spec)
			}
		})
	}

	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > unsupported provider-defined tools > should warn for unknown provider-defined tools on anthropic models
	t.Run("unknown provider tool on anthropic", func(t *testing.T) {
		r := prepareBedrockTools([]types.Tool{tsptProvider("anthropic.unknown_tool", "unknown_tool")}, types.ToolChoice{}, false, tsptAnthropicModel, "", nil, nil, false)
		if len(r.ToolConfig.Tools) != 0 || r.ToolConfig.ToolChoice != nil {
			t.Fatalf("toolConfig = %+v, want empty", r.ToolConfig)
		}
		// TS mocks the Anthropic prepareTools (vi.mock returns toolWarnings: []), so its list is exactly the bedrock
		// warning. Without the mock TS runs the real Anthropic prepareTools, whose default case adds
		// 'provider-defined tool anthropic.unknown_tool' first, then bedrock pushes 'tool anthropic.unknown_tool':
		// two warnings, in this order, which is what Go returns. The exact list is asserted.
		want := []types.Warning{
			{Type: "unsupported", Feature: "provider-defined tool anthropic.unknown_tool"},
			{Type: "unsupported", Feature: "tool anthropic.unknown_tool"},
		}
		if !reflect.DeepEqual(r.Warnings, want) {
			t.Fatalf("warnings = %#v", r.Warnings)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > unsupported provider-defined tools > should warn and filter out unsupported %s tool
	t.Run("unsupported web tools filtered", func(t *testing.T) {
		for _, c := range []struct{ id, name string }{{"anthropic.web_search_20260318", "web_search"}, {"anthropic.web_fetch_20260318", "web_fetch"}} {
			r := prepareBedrockTools([]types.Tool{tsptProvider(c.id, c.name)}, types.ToolChoice{}, false, tsptAnthropicModel, "", nil, nil, false)
			toolType := c.id[len("anthropic."):]
			want := []types.Warning{{Type: "unsupported", Feature: toolType + " tool", Details: "The " + toolType + " tool is not supported on Amazon Bedrock."}}
			if len(r.ToolConfig.Tools) != 0 || r.ToolConfig.ToolChoice != nil || !reflect.DeepEqual(r.Warnings, want) {
				t.Fatalf("%s: toolConfig = %+v warnings = %#v", c.id, r.ToolConfig, r.Warnings)
			}
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool choice > should use Anthropic tool choice fields when parallel tool use is disabled
	t.Run("anthropic tool choice with parallel disabled", func(t *testing.T) {
		yes := true
		for _, c := range []struct {
			has      bool
			choice   types.ToolChoice
			expected map[string]interface{}
		}{
			{false, types.ToolChoice{}, map[string]interface{}{"type": "auto", "disable_parallel_tool_use": true}},
			{true, types.ToolChoice{Type: types.ToolChoiceAuto}, map[string]interface{}{"type": "auto", "disable_parallel_tool_use": true}},
			{true, types.ToolChoice{Type: types.ToolChoiceRequired}, map[string]interface{}{"type": "any", "disable_parallel_tool_use": true}},
			{true, types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "testFunction"}, map[string]interface{}{"type": "tool", "name": "testFunction", "disable_parallel_tool_use": true}},
		} {
			r := prepareBedrockTools([]types.Tool{tsptFn("testFunction", "Test", map[string]interface{}{})}, c.choice, c.has, tsptAnthropicModel, "", nil, &yes, false)
			if !reflect.DeepEqual(r.AdditionalTools, map[string]interface{}{"tool_choice": c.expected}) || r.ToolConfig.ToolChoice != nil {
				t.Fatalf("choice %+v: additionalTools = %#v toolChoice = %v", c.choice, r.AdditionalTools, r.ToolConfig.ToolChoice)
			}
		}
	})

	named := types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "getWeather"}
	allToolsAndParallelOff := func(t *testing.T, r preparedTools) {
		t.Helper()
		if got := tsptSpecNames(t, r); !reflect.DeepEqual(got, []string{"getWeather", "getTime"}) {
			t.Fatalf("tools = %v", got)
		}
		want := map[string]interface{}{"tool_choice": map[string]interface{}{"type": "tool", "name": "getWeather", "disable_parallel_tool_use": true}}
		if !reflect.DeepEqual(r.AdditionalTools, want) || r.ToolConfig.ToolChoice != nil {
			t.Fatalf("additionalTools = %#v toolChoice = %v", r.AdditionalTools, r.ToolConfig.ToolChoice)
		}
	}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool choice > named tool choice > should send every function tool and disable parallel tool use on %s
	t.Run("named choice sends every tool on anthropic models", func(t *testing.T) {
		for _, id := range []string{tsptAnthropicModel, "us.anthropic.claude-haiku-4-5-20251001-v1:0", "us.anthropic.claude-opus-5", "anthropic.claude-3-haiku-20240307-v1:0"} {
			r := prepareBedrockTools([]types.Tool{weather, timeTool}, named, true, id, "", nil, nil, false)
			allToolsAndParallelOff(t, r)
			if len(r.Warnings) != 0 {
				t.Fatalf("%s: warnings = %#v", id, r.Warnings)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool choice > named tool choice > should send every function tool for a declared Anthropic application inference profile
	t.Run("named choice with declared anthropic profile", func(t *testing.T) {
		r := prepareBedrockTools([]types.Tool{weather, timeTool}, named, true, tsptCustomProfile, "anthropic", nil, nil, false)
		allToolsAndParallelOff(t, r)
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool choice > named tool choice > should only send the named function tool on %s
	t.Run("named choice sends only the named tool on other models", func(t *testing.T) {
		for _, id := range []string{"openai.gpt-oss-20b-1:0", "us.amazon.nova-pro-v1:0", "amazon.nova-2-lite-v1:0", tsptNonAnthropicModel, tsptCustomProfile} {
			r := prepareBedrockTools([]types.Tool{weather, timeTool}, named, true, id, "", nil, nil, false)
			if got := tsptSpecNames(t, r); !reflect.DeepEqual(got, []string{"getWeather"}) {
				t.Fatalf("%s: tools = %v", id, got)
			}
			if !reflect.DeepEqual(r.ToolConfig.ToolChoice, map[string]interface{}{"tool": map[string]interface{}{"name": "getWeather"}}) || r.AdditionalTools != nil {
				t.Fatalf("%s: toolChoice = %v additionalTools = %v", id, r.ToolConfig.ToolChoice, r.AdditionalTools)
			}
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > tool choice > models that reject forced tool use > should fall back to auto for tool choice "required" on %s
	t.Run("required falls back to auto when forced use is rejected", func(t *testing.T) {
		for _, id := range []string{"anthropic.claude-opus-5-5", "us.anthropic.claude-opus-5-5", "global.anthropic.claude-opus-5-5", "anthropic.claude-sonnet-5-5", "us.anthropic.claude-sonnet-5-5"} {
			r := prepareBedrockTools([]types.Tool{weather}, types.ToolChoice{Type: types.ToolChoiceRequired}, true, id, "", nil, nil, true)
			want := []types.Warning{{Type: "unsupported", Feature: "toolChoice", Details: "toolChoice 'required' is not supported by this model because it rejects forced tool use. " +
				"Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made."}}
			if !reflect.DeepEqual(r.ToolConfig.ToolChoice, map[string]interface{}{"auto": map[string]interface{}{}}) || !reflect.DeepEqual(r.Warnings, want) {
				t.Fatalf("%s: toolChoice = %v warnings = %#v", id, r.ToolConfig.ToolChoice, r.Warnings)
			}
		}
	})

	strictTool := func(name, desc string, strict bool, schema interface{}) types.Tool {
		tool := tsptFn(name, desc, schema)
		tool.Strict = &strict
		return tool
	}
	closedObj := map[string]interface{}{"type": "object", "properties": map[string]interface{}{}, "additionalProperties": false}
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > strict mode for function tools > should keep strict mode enabled for %s
	t.Run("strict kept", func(t *testing.T) {
		for _, id := range []string{"anthropic.claude-sonnet-4-6-v1", "us.anthropic.claude-haiku-4-5-20251001-v1:0"} {
			r := prepareBedrockTools([]types.Tool{strictTool("testFunction", "A test function", true, closedObj)}, types.ToolChoice{}, false, id, "", nil, nil, false)
			spec := r.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})
			if spec["strict"] != true || len(r.Warnings) != 0 {
				t.Fatalf("%s: strict = %v warnings = %#v", id, spec["strict"], r.Warnings)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > strict mode for function tools > should not include strict when strict is undefined
	t.Run("strict undefined omitted", func(t *testing.T) {
		r := prepareBedrockTools([]types.Tool{tsptFn("testFunction", "A test function", emptyObj)}, types.ToolChoice{}, false, tsptAnthropicModel, "", nil, nil, false)
		if _, has := r.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})["strict"]; has {
			t.Fatal("strict present")
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > strict mode for function tools > should pass strict: true for Claude 5 model %s
	t.Run("strict true on Claude 5", func(t *testing.T) {
		for _, id := range []string{"anthropic.claude-sonnet-5", "us.anthropic.claude-opus-5", "global.anthropic.claude-sonnet-5-5", "global.anthropic.claude-haiku-5-5"} {
			r := prepareBedrockTools([]types.Tool{strictTool("strictTool", "A strict tool", true, closedObj)}, types.ToolChoice{}, false, id, "", nil, nil, false)
			if r.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})["strict"] != true || len(r.Warnings) != 0 {
				t.Fatalf("%s: toolSpec = %v warnings = %#v", id, r.ToolConfig.Tools[0], r.Warnings)
			}
		}
	})
	// TS: packages/amazon-bedrock/src/amazon-bedrock-prepare-tools.test.ts :: prepareTools > strict mode for function tools > should warn when strict is omitted for %s
	t.Run("strict omitted with warning", func(t *testing.T) {
		for _, id := range []string{"us.anthropic.claude-opus-6-v1:0", "global.anthropic.claude-future-v1:0", "us.anthropic.claude-opus-4-7", "anthropic.claude-opus-4-8", "eu.anthropic.claude-fable-5",
			"anthropic.claude-fable-5-1", "anthropic.claude-fable-5-2", "us.anthropic.claude-fable-5-1", "us.anthropic.claude-fable-5-2", "global.anthropic.claude-fable-5-1", "global.anthropic.claude-fable-5-2"} {
			r := prepareBedrockTools([]types.Tool{strictTool("testFunction", "A test function", true, emptyObj)}, types.ToolChoice{}, false, id, "", nil, nil, false)
			if _, has := r.ToolConfig.Tools[0]["toolSpec"].(map[string]interface{})["strict"]; has {
				t.Fatalf("%s: strict present", id)
			}
			want := []types.Warning{{Type: "unsupported", Feature: "strict", Details: "Tool 'testFunction' has strict: true, but strict mode is not supported by this model on Amazon Bedrock. The strict property will be ignored."}}
			if !reflect.DeepEqual(r.Warnings, want) {
				t.Fatalf("%s: warnings = %#v", id, r.Warnings)
			}
		}
	})
}
