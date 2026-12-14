package gemini

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/internal/toolshapes"
)

// The one rule, generated over every tool shape: a tool is sent as the Google
// built-in tool, and its response name mapped, if and only if its Type is
// "provider" (google-prepare-tools.ts:71-86). Any other Type is a function
// declaration under its own name whatever the name or ProviderID looks like.
func TestToolDecisionGenerated(t *testing.T) {
	bases := []types.Tool{
		GoogleSearchTool(), EnterpriseWebSearchTool(), GoogleMapsTool(), UrlContextTool(), FileSearchTool(map[string]interface{}{"fileSearchStoreNames": []interface{}{"s"}}),
		CodeExecutionTool(), VertexRagStoreTool("corpus"),
	} // google.mcp_server is Interactions-only (google package test)
	known := map[string]bool{}
	for _, b := range bases {
		known[toolshapes.IDOf(b)] = true
	}
	cells := 0
	for _, sh := range toolshapes.GenerateAll(bases) {
		cells++
		t.Run(sh.Label, func(t *testing.T) {
			tool := sh.Tool
			got := prepareTools([]types.Tool{tool}, types.ToolChoice{}, "gemini-2.5-flash", true)
			tnm := newToolNameMapping([]types.Tool{tool})
			b, _ := json.Marshal(got.tools)
			switch {
			case sh.Hosted:
				if len(got.tools) != 1 || got.tools[0]["functionDeclarations"] != nil {
					t.Fatalf("want the built-in tool, got %s (warnings %v)", b, got.warnings)
				}
				if sh.ID == "google.code_execution" && tool.Name != "" && tnm.ToCustomToolName("code_execution") != tool.Name {
					t.Errorf("response name maps to %q, want %q", tnm.ToCustomToolName("code_execution"), tool.Name)
				}
			case sh.ProviderTypeUnknownID:
				if len(got.tools) != 0 || len(got.warnings) != 1 {
					t.Fatalf("want one unsupported warning and no tool, got %s / %v", b, got.warnings)
				}
			default:
				if len(got.warnings) != 0 || len(got.tools) != 1 {
					t.Fatalf("function tool dropped or warned: %s / %v", b, got.warnings)
				}
				decls, _ := got.tools[0]["functionDeclarations"].([]map[string]interface{})
				if len(decls) != 1 || decls[0]["name"] != tool.Name {
					t.Fatalf("want a function declaration named %q, got %s", tool.Name, b)
				}
				if tnm.ToCustomToolName("code_execution") != "code_execution" {
					t.Errorf("function tool mapped the response name to %q", tnm.ToCustomToolName("code_execution"))
				}
			}
		})
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}
