package typesafeai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TestR102zodbFilePartOptionsSchema twins typesafeAiFilePartProviderOptions:
// reference is a string that is not blank after JS trim, insertReference is a
// boolean, both .optional() (null fails).
func TestR102zodbFilePartOptionsSchema(t *testing.T) {
	cases := []struct {
		name    string
		raw     interface{}
		wantErr bool
	}{
		{"valid", map[string]interface{}{"reference": "[a]", "insertReference": false}, false},
		{"empty object", map[string]interface{}{}, false},
		{"unknown key", map[string]interface{}{"x": 1}, false},
		{"blank reference", map[string]interface{}{"reference": "  \t"}, true},
		{"empty reference", map[string]interface{}{"reference": ""}, true},
		{"feff reference", map[string]interface{}{"reference": "\uFEFF"}, true},
		{"nel reference ok", map[string]interface{}{"reference": "\u0085"}, false},
		{"number reference", map[string]interface{}{"reference": 1}, true},
		{"null reference", map[string]interface{}{"reference": nil}, true},
		{"string insertReference", map[string]interface{}{"insertReference": "false"}, true},
		{"null insertReference", map[string]interface{}{"insertReference": nil}, true},
		{"array options", []interface{}{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := providerutils.ParseProviderOptions("typesafe", map[string]interface{}{"typesafe": tc.raw}, typesafeFilePartSchema)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

// TestR102zodbDecisionOptionsLongContext twins typesafeAiDecisionModelOptions:
// z.object({ longContext: z.boolean().optional() }).
func TestR102zodbDecisionOptionsLongContext(t *testing.T) {
	cases := []struct {
		name    string
		raw     interface{}
		want    bool
		wantErr bool
	}{
		{"true", map[string]interface{}{"longContext": true}, true, false},
		{"false", map[string]interface{}{"longContext": false}, false, false},
		{"absent", map[string]interface{}{}, false, false},
		{"null", map[string]interface{}{"longContext": nil}, false, true},
		{"string", map[string]interface{}{"longContext": "true"}, false, true},
		{"number", map[string]interface{}{"longContext": 1}, false, true},
		{"string options", "x", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseLongContext(map[string]interface{}{"typesafe": tc.raw})
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("got %v, err %v; want %v, wantErr %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}
