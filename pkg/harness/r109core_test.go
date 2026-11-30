package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// A typed nil or empty schema wrapper as the call options schema is no
// schema: the options pass through unchanged.
func TestR109coreCallOptionsNoSchemaWrapperPassesThrough(t *testing.T) {
	for name, s := range map[string]schema.Schema{
		"nil interface":     nil,
		"nil SimpleJSON":    (*schema.SimpleJSONSchema)(nil),
		"zero SimpleJSON":   &schema.SimpleJSONSchema{},
		"nil SimpleStruct":  (*schema.SimpleStructSchema)(nil),
		"zero SimpleStruct": &schema.SimpleStructSchema{},
		"nil Ordered":       (*schema.OrderedSchema)(nil),
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic %v", name, r)
				}
			}()
			got, err := validateHarnessCallOptions(s, map[string]any{"a": 1})
			if err != nil || got == nil {
				t.Errorf("%s: validateHarnessCallOptions = %v, %v", name, got, err)
			}
		}()
	}
}
