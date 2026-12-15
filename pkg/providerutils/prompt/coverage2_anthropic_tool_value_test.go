package prompt

import (
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A Go caller adds a tool by value as a types.Tool (the TS caller passes the
// tool object, which is what types.Tool is in Go). Both entry points that read
// the tool changes must hand the converter that same tool.
func TestCoverage2AnthropicToolChangeTakesTypesTool(t *testing.T) {
	schema := map[string]interface{}{"type": "object"}
	tool := types.Tool{Name: "lookup", Type: types.ToolTypeFunction, Description: "finds", Parameters: schema}
	provider := &types.Tool{Name: "search", Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.web_search_20250305", ProviderArgs: map[string]interface{}{"maxUses": 2.0}}
	messages := coverage2MidSystem("", map[string]interface{}{"anthropic": map[string]interface{}{
		"toolChanges": []interface{}{
			map[string]interface{}{"type": "tool_addition", "tool": tool},
			map[string]interface{}{"type": "tool_addition", "tool": provider},
		},
	}})

	got, err := AnthropicInlineTools(messages)
	if err != nil {
		t.Fatalf("AnthropicInlineTools: %v", err)
	}
	if !reflect.DeepEqual(got, []types.Tool{tool, *provider}) {
		t.Fatalf("tools = %#v", got)
	}

	var seen []string
	coverage2RunAnthropic(t, []coverage2AnthropicCase{{
		name:     "types.Tool values reach the converter",
		messages: messages,
		opts: AnthropicPromptOptions{ConvertInlineTool: func(tl types.Tool) (map[string]interface{}, []types.Warning, []string, error) {
			seen = append(seen, tl.Name+":"+tl.Description)
			return map[string]interface{}{"name": tl.Name}, nil, nil, nil
		}},
		wantMessages: `[` + coverage2MidPrefix + `,
			{"role":"system","content":[
				{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"lookup"}}},
				{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"search"}}}]},
			` + coverage2MidSuffix + `]`,
		wantSystem: `[{"type":"text","text":"initial"}]`,
		wantBetas:  []string{AnthropicBetaMidConversationSystem, AnthropicBetaInlineTools},
	}})
	if !reflect.DeepEqual(seen, []string{"lookup:finds", "search:"}) {
		t.Fatalf("converter saw %v", seen)
	}

	// A nil pointer or an unnamed tool is the invalid-input error.
	for name, bad := range map[string]interface{}{"nil pointer": (*types.Tool)(nil), "unnamed": types.Tool{Type: types.ToolTypeFunction}} {
		_, err := AnthropicInlineTools(coverage2MidSystem("", map[string]interface{}{"anthropic": map[string]interface{}{
			"toolChanges": []interface{}{map[string]interface{}{"type": "tool_addition", "tool": bad}},
		}}))
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Cause == nil || invalid.Cause.Error() != "toolChanges[0].tool: invalid input" {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}
