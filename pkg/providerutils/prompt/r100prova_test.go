package prompt

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r100provaJSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func r100provaHas(betas []string, want string) bool {
	for _, b := range betas {
		if b == want {
			return true
		}
	}
	return false
}

// TS 55d9909f1c convert-to-anthropic-prompt.test.ts:862 'should put the cache
// control of a system message without text on its last tool change'.
func TestR100provaSystemCacheControlOnLastToolChange(t *testing.T) {
	result, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("initial", nil),
		userText("hi"),
		systemText("", anthropicOpt(
			"cacheControl", ephemeral,
			"toolChanges", []interface{}{
				map[string]interface{}{"type": "tool_addition", "toolName": "get_forecast"},
				map[string]interface{}{"type": "tool_removal", "toolName": "get_weather"},
			})),
	}, AnthropicPromptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	last := result.Messages[len(result.Messages)-1]
	want := `{"role":"system","content":[` +
		`{"type":"tool_addition","tool":{"type":"tool_reference","name":"get_forecast"}},` +
		`{"cache_control":{"type":"ephemeral"},"type":"tool_removal","tool":{"type":"tool_reference","name":"get_weather"}}]}`
	assertJSONEqual(t, "last message", last, want)
}

// TS 55d9909f1c convert-to-anthropic-prompt.test.ts:896 'should not add the
// cache control of a system message to a tool definition that has its own'.
func TestR100provaSystemCacheControlSkipsDefinitionWithOwn(t *testing.T) {
	definition := map[string]interface{}{
		"name":          "get_forecast",
		"description":   "Get forecast",
		"input_schema":  map[string]interface{}{"type": "object"},
		"cache_control": map[string]interface{}{"type": "ephemeral"},
	}
	validator := NewAnthropicCacheControlValidator()
	result, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("initial", nil),
		userText("hi"),
		systemText("", anthropicOpt(
			"cacheControl", ephemeral,
			"toolChanges", []interface{}{
				map[string]interface{}{"type": "tool_addition", "tool": map[string]interface{}{
					"type": "function", "name": "get_forecast", "description": "Get forecast",
					"inputSchema": map[string]interface{}{"type": "object"},
				}},
			})),
	}, AnthropicPromptOptions{
		CacheControlValidator: validator,
		ConvertInlineTool: func(types.Tool) (map[string]interface{}, []types.Warning, []string, error) {
			return definition, nil, nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	last := result.Messages[len(result.Messages)-1]
	assertJSONEqual(t, "last message", last, `{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"get_forecast","description":"Get forecast","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}}}}]}`)
	if _, ok := last["content"].([]map[string]interface{})[0]["cache_control"]; ok {
		t.Fatal("cache_control set next to a definition that has its own")
	}
	// The skipped marker does not count toward the breakpoint limit.
	for i := 0; i < 4; i++ {
		if got := validator.GetCacheControl(map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": ephemeral}}, "test", true); got == nil {
			t.Fatalf("breakpoint %d refused: the skipped marker was counted", i)
		}
	}
}

// A null cache_control on the definition does not count as its own (TS
// `cache_control != null`).
func TestR100provaSystemCacheControlNullDefinitionCacheControl(t *testing.T) {
	result, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("initial", nil),
		userText("hi"),
		systemText("", anthropicOpt(
			"cacheControl", ephemeral,
			"toolChanges", []interface{}{
				map[string]interface{}{"type": "tool_addition", "tool": map[string]interface{}{
					"type": "function", "name": "t", "inputSchema": map[string]interface{}{"type": "object"},
				}},
			})),
	}, AnthropicPromptOptions{
		ConvertInlineTool: func(types.Tool) (map[string]interface{}, []types.Warning, []string, error) {
			return map[string]interface{}{"name": "t", "cache_control": nil}, nil, nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	content := result.Messages[len(result.Messages)-1]["content"].([]map[string]interface{})
	if got := r100provaJSON(t, content[0]["cache_control"]); got != `{"type":"ephemeral"}` {
		t.Fatalf("cache_control = %s", got)
	}
}

// A system message with text keeps the cache control on the text block only
// (the tool changes carry none).
func TestR100provaSystemCacheControlStaysOnTextBlock(t *testing.T) {
	result, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("initial", nil),
		userText("hi"),
		systemText("note", anthropicOpt(
			"cacheControl", ephemeral,
			"toolChanges", []interface{}{
				map[string]interface{}{"type": "tool_addition", "toolName": "w"},
			})),
	}, AnthropicPromptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "last", result.Messages[len(result.Messages)-1], `{"role":"system","content":[{"type":"text","text":"note","cache_control":{"type":"ephemeral"}},{"type":"tool_addition","tool":{"type":"tool_reference","name":"w"}}]}`)
}

func r100provaTrailingSystem() []types.Message {
	return []types.Message{
		userText("hi"),
		systemText("be concise", anthropicOpt("cacheControl", ephemeral)),
	}
}

// TS 55d9909f1c convert-to-anthropic-prompt.test.ts:963 'should become the
// top-level system prompt by default'.
func TestR100provaTrailingSystemBecomesTopLevelByDefault(t *testing.T) {
	result, err := ConvertToAnthropicPrompt(r100provaTrailingSystem(), AnthropicPromptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "system", result.System, `[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]`)
	assertJSONEqual(t, "messages", result.Messages, `[{"role":"user","content":[{"type":"text","text":"hi"}]}]`)
}

// TS 55d9909f1c convert-to-anthropic-prompt.test.ts:984 'should stay in place
// with its cache control when keepMidConversationSystemMessages is set'.
func TestR100provaTrailingSystemStaysInPlaceWithKeep(t *testing.T) {
	result, err := ConvertToAnthropicPrompt(r100provaTrailingSystem(), AnthropicPromptOptions{KeepMidConversationSystemMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.System != nil {
		t.Fatalf("system = %v", result.System)
	}
	assertJSONEqual(t, "messages", result.Messages, `[
		{"role":"user","content":[{"type":"text","text":"hi"}]},
		{"role":"system","content":[{"type":"text","text":"be concise","cache_control":{"type":"ephemeral"}}]}
	]`)
	if !r100provaHas(result.Betas, AnthropicBetaMidConversationSystem) {
		t.Fatalf("betas = %v", result.Betas)
	}
}

// With a leading system message the option changes nothing (index 0 is the
// top-level prompt either way).
func TestR100provaKeepDoesNotMoveLeadingSystem(t *testing.T) {
	result, err := ConvertToAnthropicPrompt([]types.Message{
		systemText("lead", nil), userText("hi"),
	}, AnthropicPromptOptions{KeepMidConversationSystemMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	assertJSONEqual(t, "system", result.System, `[{"type":"text","text":"lead"}]`)
	assertJSONEqual(t, "messages", result.Messages, `[{"role":"user","content":[{"type":"text","text":"hi"}]}]`)
}
