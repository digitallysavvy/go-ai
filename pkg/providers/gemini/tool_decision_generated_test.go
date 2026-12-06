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
	ids := map[string]string{ // id -> wire key
		"google.code_execution": "codeExecution",
		"google.url_context":    "urlContext",
		"google.google_maps":    "googleMaps",
	}
	known := map[string]bool{"google.google_search": true, "google.enterprise_web_search": true, "google.url_context": true, "google.code_execution": true, "google.file_search": true, "google.vertex_rag_store": true, "google.google_maps": true}
	cells := 0
	for id, key := range ids {
		for _, sh := range toolshapes.Generate(id, known) {
			cells++
			t.Run(id+"/"+sh.Label, func(t *testing.T) {
				tool := sh.Tool
				got := prepareTools([]types.Tool{tool}, types.ToolChoice{}, "gemini-2.5-flash", false)
				tnm := newToolNameMapping([]types.Tool{tool})
				b, _ := json.Marshal(got.tools)
				switch {
				case sh.Hosted:
					if len(got.tools) != 1 || got.tools[0][key] == nil {
						t.Fatalf("want the built-in tool %q, got %s (warnings %v)", key, b, got.warnings)
					}
					if id == "google.code_execution" && tool.Name != "" && tnm.ToCustomToolName("code_execution") != tool.Name {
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
					if len(decls) != 1 || decls[0]["name"] != tool.Name || got.tools[0][key] != nil {
						t.Fatalf("want a function declaration named %q, got %s", tool.Name, b)
					}
					if tnm.ToCustomToolName("code_execution") != "code_execution" {
						t.Errorf("function tool mapped the response name to %q", tnm.ToCustomToolName("code_execution"))
					}
				}
			})
		}
	}
	if cells == 0 {
		t.Fatal("no cells generated")
	}
}
