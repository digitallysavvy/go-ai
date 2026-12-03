package google

import (
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116vSpell(camel string) []string {
	snake := ""
	for i, c := range camel {
		if c >= 'A' && c <= 'Z' && i > 0 {
			snake += "_"
		}
		snake += strings.ToLower(string(c))
	}
	return []string{camel, snake, strings.ToUpper(camel[:1]) + camel[1:], camel + "s"}
}

// Contract: a restriction on a google.* provider tool sent to the Interactions
// API is on the wire or the tool is dropped with a warning; never silently
// omitted.
func TestR116verifyfailopenInteractionsAllToolsRestrictions(t *testing.T) {
	type p struct {
		id, camel string
		val       interface{}
		wire      string
	}
	ps := []p{
		{"google.google_search", "searchTypes", map[string]interface{}{"webSearch": map[string]interface{}{}}, "search_types"},
		{"google.google_search", "timeRangeFilter", map[string]interface{}{"startTime": "a", "endTime": "b"}, "time_range_filter"},
		{"google.file_search", "fileSearchStoreNames", []interface{}{"s"}, "file_search_store_names"},
		{"google.file_search", "topK", float64(3), "top_k"},
		{"google.file_search", "metadataFilter", "a=b", "metadata_filter"},
		{"google.google_maps", "latitude", 1.5, "latitude"},
		{"google.google_maps", "longitude", 1.5, "longitude"},
		{"google.retrieval", "retrievalTypes", []interface{}{"vertex_ai_search"}, "retrieval_types"},
		{"google.mcp_server", "allowedTools", []interface{}{"a"}, "allowed_tools"},
		{"google.computer_use", "excludedPredefinedFunctions", []interface{}{"x"}, "excludedPredefinedFunctions"},
	}
	for _, x := range ps {
		for _, key := range r116vSpell(x.camel) {
			t.Run(fmt.Sprintf("%s/%s", x.id, key), func(t *testing.T) {
				tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: x.id, Name: "t", ProviderArgs: map[string]interface{}{key: x.val}}
				out, _, warnings := prepareInteractionsTools([]types.Tool{tool}, types.ToolChoice{})
				if len(out) == 0 {
					if len(warnings) == 0 {
						t.Errorf("dropped without a warning")
					}
					return
				}
				// sent: the value must be on the wire, whatever the wire key
				if _, ok := out[0][x.wire]; !ok {
					t.Errorf("restriction %s silently omitted: %v", key, out[0])
				}
			})
		}
	}
}

// Pass 2 (neighbour inside the same tool): google_search `searchTypes` narrows
// the search kinds. A value that is not an object or a key other than
// webSearch / imageSearch left every kind enabled.
func TestR116verifyfailopenInteractionsSearchTypesNested(t *testing.T) {
	for name, st := range map[string]interface{}{
		"snake web_search":   map[string]interface{}{"web_search": map[string]interface{}{}},
		"snake image_search": map[string]interface{}{"image_search": map[string]interface{}{}},
		"Pascal":             map[string]interface{}{"WebSearch": map[string]interface{}{}},
		"plural":             map[string]interface{}{"webSearches": map[string]interface{}{}},
		"list":               []interface{}{"web_search"},
		"string":             "web_search",
		"enterprise":         map[string]interface{}{"enterpriseWebSearch": map[string]interface{}{}},
		"mixed known+typo":   map[string]interface{}{"webSearch": map[string]interface{}{}, "image_search": map[string]interface{}{}},
	} {
		tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: "google.google_search", Name: "t", ProviderArgs: map[string]interface{}{"searchTypes": st}}
		out, _, warnings := prepareInteractionsTools([]types.Tool{tool}, types.ToolChoice{})
		if len(out) != 0 || len(warnings) == 0 {
			t.Errorf("%s: sent %v (warnings %v), want the tool dropped with a warning", name, out, warnings)
		}
	}
	for name, st := range map[string]map[string]interface{}{
		"web":   {"webSearch": map[string]interface{}{}},
		"image": {"imageSearch": map[string]interface{}{}},
		"both":  {"webSearch": map[string]interface{}{}, "imageSearch": map[string]interface{}{}},
		"empty": {},
	} {
		tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: "google.google_search", Name: "t", ProviderArgs: map[string]interface{}{"searchTypes": st}}
		out, _, _ := prepareInteractionsTools([]types.Tool{tool}, types.ToolChoice{})
		if len(out) != 1 {
			t.Errorf("%s: documented searchTypes dropped: %v", name, out)
		}
	}
}
