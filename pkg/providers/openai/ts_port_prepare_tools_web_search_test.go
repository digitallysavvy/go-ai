package openai

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// Ports of the "web search" describe of openai-responses-prepare-tools.test.ts
// (the tool choice is mapped by the language model, so the test lives here).

type tsportPTWebSearch struct {
	name, typ string
	create    func(searchContextSize string, loc *openaitool.WebSearchLocation) types.Tool
}

func tsportPTWebSearches() []tsportPTWebSearch {
	return []tsportPTWebSearch{
		{"webSearch", "web_search", func(s string, l *openaitool.WebSearchLocation) types.Tool {
			return openaitool.WebSearch(openaitool.WebSearchConfig{SearchContextSize: s, UserLocation: l})
		}},
		{"webSearchPreview", "web_search_preview", func(s string, l *openaitool.WebSearchLocation) types.Tool {
			return openaitool.WebSearchPreview(openaitool.WebSearchPreviewConfig{SearchContextSize: s, UserLocation: l}) //nolint:staticcheck // SA1019: the deprecated web_search_preview tool is the subject of this TS case
		}},
	}
}

func tsportPTJSON(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > web search > $name > should prepare the tool without options
func TestTSPortPrepareToolsWebSearchWithoutOptions(t *testing.T) {
	for _, ws := range tsportPTWebSearches() {
		t.Run(ws.name, func(t *testing.T) {
			tool := ws.create("", nil)
			defs, err := responses.PrepareToolsWithError([]types.Tool{tool})
			if err != nil {
				t.Fatal(err)
			}
			if tool.ProviderID != "openai."+ws.typ {
				t.Fatalf("tool id = %q", tool.ProviderID)
			}
			if got, want := tsportPTJSON(t, defs), tsportPTJSON(t, []interface{}{map[string]interface{}{"type": ws.typ}}); !reflect.DeepEqual(got, want) {
				t.Fatalf("tools = %v, want %v", got, want)
			}
		})
	}
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > web search > $name > should preserve search options and support tool choice
func TestTSPortPrepareToolsWebSearchOptionsAndToolChoice(t *testing.T) {
	loc := map[string]interface{}{"type": "approximate", "country": "US", "city": "San Francisco", "region": "California", "timezone": "America/Los_Angeles"}
	for _, ws := range tsportPTWebSearches() {
		t.Run(ws.name, func(t *testing.T) {
			var userLocation openaitool.WebSearchLocation
			if err := json.Unmarshal(mustJSON(t, loc), &userLocation); err != nil {
				t.Fatal(err)
			}
			tool := ws.create("high", &userLocation)
			defs, err := responses.PrepareToolsWithError([]types.Tool{tool})
			if err != nil {
				t.Fatal(err)
			}
			want := []interface{}{map[string]interface{}{"type": ws.typ, "search_context_size": "high", "user_location": loc}}
			if got := tsportPTJSON(t, defs); !reflect.DeepEqual(got, tsportPTJSON(t, want)) {
				t.Fatalf("tools = %v, want %v", got, want)
			}
			choice := convertResponsesToolChoice(types.ToolChoice{Type: types.ToolChoiceTool, ToolName: tool.Name}, []types.Tool{tool})
			if got, want := tsportPTJSON(t, choice), tsportPTJSON(t, map[string]interface{}{"type": ws.typ}); !reflect.DeepEqual(got, want) {
				t.Fatalf("toolChoice = %v, want %v", got, want)
			}
		})
	}
}

func mustJSON(t *testing.T, v interface{}) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
