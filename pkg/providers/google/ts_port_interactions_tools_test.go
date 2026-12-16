package google

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the templated provider-defined tool cases of
// interactions/prepare-google-interactions-tools.test.ts (`maps ${title}` and
// `omits ${title} when toolChoice is none`), over the same eleven
// {title, id, args, expected} rows as the TS table.
var tsPortInteractionsToolCases = []struct {
	title, id, args, expected string
}{
	{"google.google_search (no args)", "google.google_search", `{}`, `{"type":"google_search"}`},
	{"google.google_search with searchTypes", "google.google_search", `{"searchTypes":{"webSearch":{},"imageSearch":{}}}`,
		`{"type":"google_search","search_types":["web_search","image_search"]}`},
	{"google.code_execution", "google.code_execution", `{}`, `{"type":"code_execution"}`},
	{"google.url_context", "google.url_context", `{}`, `{"type":"url_context"}`},
	{"google.file_search", "google.file_search",
		`{"fileSearchStoreNames":["fileSearchStores/foo"],"topK":4,"metadataFilter":"a = \"b\""}`,
		`{"type":"file_search","file_search_store_names":["fileSearchStores/foo"],"top_k":4,"metadata_filter":"a = \"b\""}`},
	{"google.google_maps", "google.google_maps", `{"latitude":37.7749,"longitude":-122.4194,"enableWidget":true}`,
		`{"type":"google_maps","latitude":37.7749,"longitude":-122.4194,"enable_widget":true}`},
	{"google.computer_use", "google.computer_use", `{}`, `{"type":"computer_use","environment":"browser"}`},
	{"google.mcp_server", "google.mcp_server",
		`{"name":"my-mcp","url":"https://example.com/mcp","headers":{"Authorization":"Bearer x"},"allowedTools":["foo"]}`,
		`{"type":"mcp_server","name":"my-mcp","url":"https://example.com/mcp","headers":{"Authorization":"Bearer x"},"allowed_tools":["foo"]}`},
	{"google.retrieval", "google.retrieval",
		`{"retrievalTypes":["vertex_ai_search"],"vertexAiSearchConfig":{"datastores":["projects/p/locations/l/dataStores/d"]}}`,
		`{"type":"retrieval","retrieval_types":["vertex_ai_search"],"vertex_ai_search_config":{"datastores":["projects/p/locations/l/dataStores/d"]}}`},
}

func tsPortProviderTool(t *testing.T, id, args string) types.Tool {
	t.Helper()
	return types.Tool{
		Type: types.ToolTypeProviderDefined, ProviderID: id, Name: id[strings.Index(id, ".")+1:],
		ProviderArgs: rtParse(t, args).(map[string]interface{}),
	}
}

// TS: packages/google/src/interactions/prepare-google-interactions-tools.test.ts :: prepareGoogleInteractionsTools > provider-defined tools > maps ${title}
func TestTSPortInteractionsToolsMapsProviderDefined(t *testing.T) {
	for _, c := range tsPortInteractionsToolCases {
		t.Run(c.title, func(t *testing.T) {
			tools, _, warnings := prepareInteractionsTools([]types.Tool{tsPortProviderTool(t, c.id, c.args)}, types.ToolChoice{})
			if len(warnings) != 0 {
				t.Fatalf("toolWarnings = %v, want none", warnings)
			}
			rtWantEqual(t, tools, "["+c.expected+"]")
		})
	}
}

// TS: packages/google/src/interactions/prepare-google-interactions-tools.test.ts :: prepareGoogleInteractionsTools > provider-defined tools > omits ${title} when toolChoice is none
func TestTSPortInteractionsToolsOmitsProviderDefinedWhenToolChoiceNone(t *testing.T) {
	for _, c := range tsPortInteractionsToolCases {
		t.Run(c.title, func(t *testing.T) {
			tools, choice, warnings := prepareInteractionsTools([]types.Tool{tsPortProviderTool(t, c.id, c.args)}, types.ToolChoice{Type: types.ToolChoiceNone})
			// TS: { tools: undefined, toolChoice: undefined, toolWarnings: [] }
			if tools != nil || choice != nil || len(warnings) != 0 {
				t.Fatalf("tools = %v choice = %v warnings = %v, want all empty", tools, choice, warnings)
			}
		})
	}
}
