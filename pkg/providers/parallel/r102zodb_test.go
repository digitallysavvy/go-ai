package parallel

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TestR102zodbOptionsSchema twins parallelDecisionModelOptions:
// z.object({ includeExcerpts: z.boolean().optional() }). Unknown keys pass
// (z.object strips them), an explicit null fails (.optional() is not
// .nullish()), and a non-object value fails.
func TestR102zodbOptionsSchema(t *testing.T) {
	cases := []struct {
		name    string
		raw     interface{}
		wantErr bool
	}{
		{"true", map[string]interface{}{"includeExcerpts": true}, false},
		{"false", map[string]interface{}{"includeExcerpts": false}, false},
		{"absent", map[string]interface{}{}, false},
		{"unknown key", map[string]interface{}{"other": 1}, false},
		{"null", map[string]interface{}{"includeExcerpts": nil}, true},
		{"string", map[string]interface{}{"includeExcerpts": "true"}, true},
		{"number", map[string]interface{}{"includeExcerpts": 1}, true},
		{"object", map[string]interface{}{"includeExcerpts": map[string]interface{}{}}, true},
		{"array options", []interface{}{true}, true},
		{"string options", "x", true},
		{"typed struct", DecisionModelOptions{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := providerutils.ParseProviderOptions("parallel", map[string]interface{}{"parallel": tc.raw}, parallelOptionsSchema)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
