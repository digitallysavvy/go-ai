package responses

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// Round 116 sweep (class: a guard answers "allow" for an input it does not
// recognise). An MCP tool's requireApproval / allowedTools filter that the
// converter does not recognise must be an error: it used to be dropped, which
// turned `{always: ...}` into "never" and `{tool_names: [...]}` into an
// unrestricted `{}`.
func TestR116sweepfailopenMCPFiltersRefuseUnknownShapes(t *testing.T) {
	prepare := func(cfg openaitool.MCPConfig) error {
		cfg.ServerLabel, cfg.ServerURL = "x", "https://mcp.example/sse"
		_, err := PrepareToolsWithError([]types.Tool{openaitool.MCP(cfg)})
		return err
	}
	prepareArgs := func(args map[string]interface{}) error {
		args["serverLabel"], args["serverUrl"] = "x", "https://mcp.example/sse"
		_, err := PrepareToolsWithError([]types.Tool{{Type: types.ToolTypeProviderDefined, ProviderID: "openai.mcp", Name: "mcp", ProviderArgs: args}})
		return err
	}
	bad := map[string]openaitool.MCPConfig{
		"always map":          {RequireApproval: map[string]interface{}{"always": map[string]interface{}{"toolNames": []string{"rm"}}}},
		"never snake_case":    {RequireApproval: map[string]interface{}{"never": map[string]interface{}{"tool_names": []string{"rm"}}}},
		"never not an object": {RequireApproval: map[string]interface{}{"never": "all"}},
		"string Always":       {RequireApproval: "Always"},
		"string unknown":      {RequireApproval: "ask"},
		"int":                 {RequireApproval: 1},
		"allowed snake_case":  {AllowedTools: map[string]interface{}{"tool_names": []string{"a"}}},
		"allowed int":         {AllowedTools: 3},
	}
	for name, cfg := range bad {
		if err := prepare(cfg); err == nil {
			t.Errorf("typed %s: accepted", name)
		}
	}
	for name, args := range map[string]map[string]interface{}{
		"args always":        {"requireApproval": map[string]interface{}{"always": map[string]interface{}{"toolNames": []interface{}{"rm"}}}},
		"args never snake":   {"requireApproval": map[string]interface{}{"never": map[string]interface{}{"tool_names": []interface{}{"rm"}}}},
		"args allowed snake": {"allowedTools": map[string]interface{}{"tool_names": []interface{}{"a"}}},
	} {
		if err := prepareArgs(args); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	good := map[string]openaitool.MCPConfig{
		"unset":         {},
		"always":        {RequireApproval: "always"},
		"never":         {RequireApproval: "never"},
		"typed never":   {RequireApproval: openaitool.MCPRequireApproval{Never: &openaitool.MCPApprovalFilter{ToolNames: []string{"a"}}}},
		"map never":     {RequireApproval: map[string]interface{}{"never": map[string]interface{}{"toolNames": []interface{}{"a"}}}},
		"allowed names": {AllowedTools: []string{"a"}},
		"allowed typed": {AllowedTools: openaitool.MCPAllowedTools{ToolNames: []string{"a"}}},
		"allowed map":   {AllowedTools: map[string]interface{}{"readOnly": true, "toolNames": []interface{}{"a"}}},
	}
	for name, cfg := range good {
		if err := prepare(cfg); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
