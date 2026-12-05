package youcom

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r102clsdTools() map[string]types.Tool {
	return map[string]types.Tool{
		"search":   YouSearch(YouToolsConfig{APIKey: "k"}),
		"research": YouResearch(YouToolsConfig{APIKey: "k"}),
		"contents": YouContents(YouToolsConfig{APIKey: "k"}),
	}
}

// Class A: nil tool input (map or marshalled typed nil) is "no arguments":
// an error for the missing required field, never a panic.
func TestR102clsdYouComNilInputIsAbsent(t *testing.T) {
	for name, tool := range r102clsdTools() {
		_, err := tool.Execute(context.Background(), nil, types.ToolExecutionOptions{})
		if err == nil {
			t.Errorf("%s: nil input accepted", name)
		}
		_, err2 := tool.Execute(context.Background(), map[string]interface{}{}, types.ToolExecutionOptions{})
		if err == nil || err2 == nil || err.Error() != err2.Error() {
			t.Errorf("%s: nil input %v vs empty input %v", name, err, err2)
		}
	}
	// A nil Tools slice and a nil APIKey pointer are the defaults.
	if u, err := youClientURL(YouClientConfig{Tools: []string(nil)}); err != nil || u == "" {
		t.Errorf("client url: %q, %v", u, err)
	}
}

// Class B: tool inputs are JSON objects matched by exact key.
func TestR102clsdYouComInputKeysAreCaseSensitive(t *testing.T) {
	tool := r102clsdTools()["search"]
	if _, err := tool.Execute(context.Background(), map[string]interface{}{"Query": "x"}, types.ToolExecutionOptions{}); err == nil {
		t.Error("search accepted a mis-cased query key")
	}
}

// Class C: each exported input struct marshals to keys the tool schema and
// validation read.
func TestR102clsdYouComInputStructsMatchSchemas(t *testing.T) {
	count := 5
	cases := map[string]struct {
		endpoint endpointKind
		in       interface{}
	}{
		"search":   {endpointSearch, YouSearchConfig{Query: "q", Count: &count}},
		"research": {endpointResearch, YouResearchConfig{Input: "q"}},
		"contents": {endpointContents, YouContentsConfig{URLs: []string{"https://example.com"}}},
	}
	for name, c := range cases {
		raw, err := json.Marshal(c.in)
		if err != nil {
			t.Fatal(err)
		}
		var asMap map[string]interface{}
		if err := json.Unmarshal(raw, &asMap); err != nil {
			t.Fatal(err)
		}
		if err := validateYouInput(c.endpoint, asMap); err != nil {
			t.Errorf("%s: typed struct input rejected: %v", name, err)
		}
	}
}
