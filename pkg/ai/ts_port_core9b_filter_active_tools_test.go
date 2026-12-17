package ai

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// filter-active-tools.test.ts, remaining cases. The TS provider-defined tool
// is a Go tool whose provider options carry its id and args.

func tsp9bActiveTools() []types.Tool {
	return []types.Tool{
		{Name: "tool1", Description: "Tool 1 description", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}},
		{Name: "tool2", Description: "Tool 2 description", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}}},
		{Name: "providerTool", ProviderExecuted: false, Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
			ProviderOptions: map[string]interface{}{"id": "provider.tool-id", "args": map[string]interface{}{"key": "value"}}},
	}
}

func TestTSPortCore9b_FilterActiveTools(t *testing.T) {
	// TS: packages/ai/src/generate-text/filter-active-tools.test.ts :: filterActiveTools > should return no tools when activeTools is empty
	t.Run("empty activeTools", func(t *testing.T) {
		if got := FilterActiveTools(tsp9bActiveTools(), []string{}); len(got) != 0 {
			t.Fatalf("got %+v, want no tools", got)
		}
	})
	// TS: packages/ai/src/generate-text/filter-active-tools.test.ts :: filterActiveTools > should filter tools based on activeTools
	t.Run("filter by activeTools", func(t *testing.T) {
		all := tsp9bActiveTools()
		got := FilterActiveTools(all, []string{"tool1", "providerTool"})
		if want := []types.Tool{all[0], all[2]}; !reflect.DeepEqual(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})
}
