package ai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116integUnencodable struct {
	Mode  string     `json:"mode"`
	Ratio complex128 `json:"ratio"` // encoding/json cannot encode a complex number
}

type r116integOrdinary struct {
	Mode string   `json:"mode"`
	Tags []string `json:"tags"`
}

// A provider-routed tool's typed provider options are read through their JSON
// form; options that cannot be encoded fail the call (zero requests) instead
// of being read as no options. Ordinary typed options, a plain map and nil
// still resolve (differential).
func TestR116integRoutedToolOptionsUnencodableIsAnError(t *testing.T) {
	caller := types.Tool{Name: "caller", ExperimentalToolCaller: &types.ToolCallerDefinition{Type: types.ToolCallerTypeProvider}}
	for _, tc := range []struct {
		name    string
		opts    interface{}
		wantErr bool
	}{
		{"typed struct with a complex member", r116integUnencodable{Mode: "x", Ratio: 1i}, true},
		{"pointer to it", &r116integUnencodable{Mode: "x", Ratio: 1i}, true},
		{"typed map holding it", map[string]r116integUnencodable{"p": {Ratio: 2i}}, true},
		{"ordinary typed struct", r116integOrdinary{Mode: "x", Tags: []string{"a"}}, false},
		{"plain map", map[string]interface{}{"p": map[string]interface{}{"mode": "x"}}, false},
		{"nil", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callee := types.Tool{Name: "callee", ProviderOptions: tc.opts}
			_, err := ResolveToolCallerConfiguration([]types.Tool{caller, callee}, ExperimentalToolCallers{"callee": {"caller"}})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "cannot be encoded") {
					t.Fatalf("err = %v, want a cannot-be-encoded error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
