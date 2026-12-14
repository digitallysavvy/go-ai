package toolshapes

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestToolShapeMatrixDistinguishesHostedToolsFromCallerFunctions(t *testing.T) {
	const id = "anthropic.computer_20251124"
	var base types.Tool
	for _, tool := range RealToolsWithPrefix("anthropic.") {
		if IDOf(tool) == id {
			base = tool
			break
		}
	}
	if IDOf(base) != id || len(base.ProviderArgs) == 0 {
		t.Fatalf("missing configured constructor for %s: %+v", id, base)
	}

	type coordinates struct{ kind, name, providerID string }
	known := map[string]bool{id: true}
	byShape := make(map[coordinates]Shape)
	for _, shape := range Generate(base, known) {
		key := coordinates{shape.Tool.Type, shape.Tool.Name, shape.Tool.ProviderID}
		if _, exists := byShape[key]; exists {
			t.Fatalf("duplicate matrix entry: %+v", key)
		}
		if shape.ID != id || shape.Label == "" {
			t.Fatalf("missing source ID or diagnostic label for %+v", key)
		}
		byShape[key] = shape
	}
	if len(byShape) != 31 {
		t.Fatalf("matrix contains %d entries, want 31", len(byShape))
	}

	for _, kind := range []string{"", types.ToolTypeFunction, types.ToolTypeDynamic, types.ToolTypeProviderExecuted} {
		for _, name := range []string{"my_tool", id, "computer_20251124"} {
			for _, providerID := range []string{"", id} {
				key := coordinates{kind, name, providerID}
				shape, exists := byShape[key]
				if !exists || !shape.IsFunction() || shape.Hosted || shape.ProviderTypeUnknownID {
					t.Errorf("caller shape %+v must remain a function: %+v", key, shape)
				}
				if shape.Tool.ProviderArgs != nil || shape.Tool.ProviderOptions != nil || shape.Tool.ProviderExecuted {
					t.Errorf("caller shape %+v retains provider configuration", key)
				}
			}
		}
	}

	for _, tc := range []struct {
		name, providerID string
		hosted           bool
	}{
		{"my_tool", "", false},
		{"my_tool", id, true},
		{id, "", true},
		{id, id, true},
		{"computer_20251124", "", false},
		{"computer_20251124", id, true},
		{"", id, true},
	} {
		key := coordinates{types.ToolTypeProviderDefined, tc.name, tc.providerID}
		shape, exists := byShape[key]
		if !exists || shape.IsFunction() || shape.Hosted != tc.hosted || shape.ProviderTypeUnknownID != !tc.hosted {
			t.Errorf("provider shape %+v has wrong classification: %+v", key, shape)
		}
		if tc.hosted && !reflect.DeepEqual(shape.Tool.ProviderArgs, base.ProviderArgs) {
			t.Errorf("hosted shape %+v lost its constructor arguments", key)
		}
	}
	for _, shape := range GenerateNone([]types.Tool{base}) {
		if shape.Hosted || shape.ProviderTypeUnknownID != !shape.IsFunction() {
			t.Errorf("unexpected classification without built-ins: %+v", shape)
		}
	}
}
