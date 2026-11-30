package provider

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/provider", []jsonrt.Case{
		{Key: "pkg/provider.DecisionStatePart", Type: reflect.TypeFor[DecisionStatePart](), OneWay: "telemetry shape (TS state part): no decoder, a file part is written as data / mediaType", Fix: func(v any) {
			// map order would give a mixed-leaf map different marker names in each Type run (cr-th-L2.md CR-1)
			p := v.(*DecisionStatePart)
			p.ProviderOptions, p.Value = map[string]interface{}{"k": "v"}, "v"
			if p.File != nil {
				p.File.ProviderOptions = map[string]interface{}{"k": "v"}
			}
		}, Alternatives: map[string]string{"File": "FileContent holds alternate spellings (MediaType / MimeType / FileData.MediaType, DataString / Data / URL): the part writes one of each, so only some markers appear"}, Discriminators: map[string][]string{"Type": {"text", "json", "file"}}},
		{Key: "pkg/provider.ExtractionAnswer", Type: reflect.TypeFor[ExtractionAnswer](), OneWay: "marshal-only (sig M): the answer is built by models and serialized to telemetry, nothing decodes it", Discriminators: map[string][]string{"Type": {"text", "refusal", "file"}}, Fix: func(v any) {
			// map order would give a mixed-leaf map different marker names in each Type run (cr-th-L2.md CR-1)
			a := v.(*ExtractionAnswer)
			a.Value, a.Guess = "v", "g"
		}},
		{Key: "pkg/provider.ExtractionSource", Type: reflect.TypeFor[ExtractionSource](), Discriminators: map[string][]string{"Type": {"text", "file"}}, Fix: func(v any) {
			// an absent type is not a valid member of the union
			if x := v.(*ExtractionSource); x.Type == "" {
				x.Type = "text"
			}
		}},
		{Key: "pkg/provider.RealtimeUsage", Type: reflect.TypeFor[RealtimeUsage]()},
	})
}
