package anthropic

import "testing"

// Round 116 sweep: an MCP server's tool restriction must reach the wire as
// restrictive, or the call fails; never become broader.
func TestR116sweepfailopenAnthropicMCPToolConfiguration(t *testing.T) {
	decode := func(tc map[string]interface{}) (*ModelOptions, error) {
		return decodeAnthropicCallOptions(map[string]interface{}{"mcpServers": []interface{}{
			map[string]interface{}{"type": "url", "name": "s", "url": "https://x.example", "toolConfiguration": tc},
		}})
	}
	for name, tc := range map[string]map[string]interface{}{
		"allowedTools string":  {"allowedTools": "search"},
		"allowedTools number":  {"allowedTools": float64(1)},
		"allowedTools mixed":   {"allowedTools": []interface{}{"a", float64(1)}},
		"allowedTools nulls":   {"allowedTools": []interface{}{nil}},
		"allowedTools object":  {"allowedTools": map[string]interface{}{"a": true}},
		"enabled string false": {"enabled": "false"},
		"enabled zero":         {"enabled": float64(0)},
		"allowed_tools snake":  {"allowed_tools": []interface{}{"a"}},
		"disabledTools":        {"disabledTools": []interface{}{"a"}},
	} {
		o, err := decode(tc)
		if err != nil {
			continue
		}
		cfg := o.MCPServers[0].ToolConfiguration
		// no error: the server must still be restricted exactly as asked, or carry no configuration
		t.Errorf("%s: accepted as %+v", name, cfg)
	}
	o, err := decode(map[string]interface{}{"allowedTools": []interface{}{}})
	if err != nil || o.MCPServers[0].ToolConfiguration == nil || o.MCPServers[0].ToolConfiguration.AllowedTools == nil || len(o.MCPServers[0].ToolConfiguration.AllowedTools) != 0 {
		t.Errorf("explicit empty allowedTools must stay an empty (no tools) list: %+v, %v", o, err)
	}
}
