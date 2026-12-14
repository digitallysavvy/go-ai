package provider

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR121ProviderJSONDoor(t *testing.T) {
	assertCycle := func(t *testing.T, marshaler json.Marshaler) {
		t.Helper()
		data, err := marshaler.MarshalJSON()
		var cycle *json.UnsupportedValueError
		if data != nil || !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
			t.Fatalf("MarshalJSON() = %q, %v, want a JSON cycle error", data, err)
		}
	}
	loop := new(any)
	*loop = loop
	options := map[string]any{"custom": map[string]any{"nested": loop}}
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "decision-state-json-value", Run: func(t *testing.T) {
			assertCycle(t, DecisionJSONPart(loop))
		}},
		{Name: "decision-state-text-options", Run: func(t *testing.T) {
			assertCycle(t, DecisionStatePart{Type: "text", Text: "example", ProviderOptions: options})
		}},
		{Name: "decision-state-file-options", Run: func(t *testing.T) {
			assertCycle(t, DecisionFilePart(types.FileContent{ProviderOptions: options}))
		}},
		{Name: "extraction-answer-value", Run: func(t *testing.T) {
			assertCycle(t, ExtractionAnswer{Type: "list", Value: []any{loop}})
		}},
		{Name: "extraction-answer-guess", Run: func(t *testing.T) {
			assertCycle(t, ExtractionAnswer{Type: "text", Value: "example", Guess: loop})
		}},
	})
}
