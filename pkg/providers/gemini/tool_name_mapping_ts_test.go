package gemini

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS google-language-model.ts:347 createToolNameMapping with
// {'google.code_execution': 'code_execution'}: a provider tool maps
// code_execution to its name, whatever the name (an empty name too: JS `?? ` keeps
// an empty string); a tool with another id, or a tool of any other Type, maps nothing.
func TestToolNameMappingCodeExecutionEdgeCases(t *testing.T) {
	for _, tc := range []struct {
		name string
		tool types.Tool
		want string
	}{
		{"provider tool", types.Tool{Type: "provider", ProviderID: "google.code_execution", Name: "ce"}, "ce"},
		{"provider tool with an empty name", types.Tool{Type: "provider", ProviderID: "google.code_execution"}, ""},
		{"provider tool without ProviderID is identified by its Name", types.Tool{Type: "provider", Name: "google.code_execution"}, "google.code_execution"},
		{"typeless tool named like the id is a function tool", types.Tool{Name: "google.code_execution"}, "code_execution"},
		{"dynamic tool named like the id is a function tool", types.Tool{Type: "dynamic", Name: "google.code_execution"}, "code_execution"},
		{"typeless tool with the ProviderID is a function tool", types.Tool{Name: "ce", ProviderID: "google.code_execution"}, "code_execution"},
		{"another provider id", types.Tool{Type: "provider", ProviderID: "google.other", Name: "ce"}, "code_execution"},
		{"function tool named like the id", types.Tool{Type: "function", Name: "google.code_execution"}, "code_execution"},
		{"function tool", types.Tool{Type: "function", Name: "ce"}, "code_execution"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := newToolNameMapping([]types.Tool{tc.tool}).ToCustomToolName("code_execution"); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
