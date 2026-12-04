package prompt

import "testing"

// Round 117 CR (crprov item 4): a by-value tool addition whose optional
// members have the wrong type is rejected, never silently stripped; null and
// absent members are fine.
func TestR117crprovAnthropicInlineToolWrongTypedMembers(t *testing.T) {
	base := func(extra map[string]interface{}) map[string]interface{} {
		m := map[string]interface{}{"type": "function", "name": "t", "inputSchema": map[string]interface{}{"type": "object"}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	provider := func(extra map[string]interface{}) map[string]interface{} {
		m := map[string]interface{}{"type": "provider", "id": "anthropic.web_search_20250305", "name": "ws", "args": map[string]interface{}{}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	bad := []map[string]interface{}{
		base(map[string]interface{}{"description": 7.0}),
		base(map[string]interface{}{"description": true}),
		base(map[string]interface{}{"strict": "yes"}),
		base(map[string]interface{}{"strict": 1.0}),
		base(map[string]interface{}{"providerOptions": "x"}),
		base(map[string]interface{}{"providerOptions": []interface{}{}}),
		base(map[string]interface{}{"inputExamples": "x"}),
		base(map[string]interface{}{"inputExamples": []interface{}{7.0}}),
		base(map[string]interface{}{"inputExamples": []interface{}{map[string]interface{}{"input": "x"}}}),
		base(map[string]interface{}{"inputExamples": []interface{}{map[string]interface{}{}}}),
		provider(map[string]interface{}{"description": 7.0}),
		provider(map[string]interface{}{"providerOptions": "x"}),
	}
	for i, v := range bad {
		if tool, ok := anthropicInlineTool(v); ok {
			t.Errorf("bad[%d] %v accepted as %+v", i, v, tool)
		}
	}
	good := []map[string]interface{}{
		base(nil),
		base(map[string]interface{}{"description": nil, "strict": nil, "providerOptions": nil, "inputExamples": nil}),
		base(map[string]interface{}{"description": "d", "strict": true, "providerOptions": map[string]interface{}{"anthropic": map[string]interface{}{}}, "inputExamples": []interface{}{map[string]interface{}{"input": map[string]interface{}{"a": 1.0}}}}),
		provider(map[string]interface{}{"description": "d"}),
	}
	for i, v := range good {
		if _, ok := anthropicInlineTool(v); !ok {
			t.Errorf("good[%d] %v rejected", i, v)
		}
	}
}
