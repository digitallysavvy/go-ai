package providerutils

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestR121ProviderUtilsJSONDoor(t *testing.T) {
	loop := new(any)
	*loop = loop
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "deserialize-extraction-language-model", Run: func(t *testing.T) {
			model, err := DeserializeExtractionLanguageModel(provider.SerializedModel{
				Provider: "example.extraction",
				Config: map[string]any{
					"model": map[string]any{"provider": "example", "modelId": "example-model", "config": loop},
				},
			})
			var cycle *json.UnsupportedValueError
			if model != nil || !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
				t.Fatalf("DeserializeExtractionLanguageModel() = %v, %v, want a JSON cycle error", model, err)
			}
		}},
		{Name: "arguments-json-text", Run: func(t *testing.T) {
			if got := ArgumentsJSONText(map[string]any{"arg": loop}, ""); got != "{}" {
				t.Fatalf("ArgumentsJSONText() = %q, want empty object fallback", got)
			}
		}},
	})
}
