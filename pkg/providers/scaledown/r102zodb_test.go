package scaledown

import (
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TestR102zodbExtractionOptionsSchema twins
// scaledownExtractionModelOptionsSchema:
// z.object({ threshold: z.number().min(0).max(1).optional() }).
func TestR102zodbExtractionOptionsSchema(t *testing.T) {
	cases := []struct {
		name    string
		raw     interface{}
		wantErr bool
	}{
		{"zero", map[string]interface{}{"threshold": 0}, false},
		{"one", map[string]interface{}{"threshold": 1.0}, false},
		{"mid", map[string]interface{}{"threshold": 0.5}, false},
		{"absent", map[string]interface{}{}, false},
		{"below", map[string]interface{}{"threshold": -0.01}, true},
		{"above", map[string]interface{}{"threshold": 1.01}, true},
		{"null", map[string]interface{}{"threshold": nil}, true},
		{"string", map[string]interface{}{"threshold": "0.5"}, true},
		{"bool", map[string]interface{}{"threshold": true}, true},
		{"nan", map[string]interface{}{"threshold": math.NaN()}, true},
		{"inf", map[string]interface{}{"threshold": math.Inf(1)}, true},
		{"array options", []interface{}{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := providerutils.ParseProviderOptions("scaledown", map[string]interface{}{"scaledown": tc.raw}, extractionOptionsSchema)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
