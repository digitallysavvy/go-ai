package harnessutil

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/harness/harnessutil", []jsonrt.Case{
		{Key: "pkg/harness/harnessutil.PromptContent", Type: reflect.TypeFor[PromptContent](), Discriminators: map[string][]string{"Type": {"text", "image"}}, NotSerialized: map[string]string{"Text": "the marker run fills both union members and the parts array wins; the string form is the \"field Parts absent\" round-trip variant"}, Fix: func(v any) {
			c := v.(*PromptContent)
			if c.Parts == nil {
				return
			}
			c.Text = ""
			for i := range c.Parts {
				if i%2 == 0 {
					c.Parts[i] = PromptContentPart{Type: "text", Text: c.Parts[i].Text}
				} else {
					c.Parts[i] = PromptContentPart{Type: "image", Data: c.Parts[i].Data, MediaType: c.Parts[i].MediaType}
				}
			}
		}},
	})
}
