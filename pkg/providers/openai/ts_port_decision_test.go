package openai

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports of cases of packages/openai/src/openai-decision.test.ts through the
// request body of the Decisions endpoint (helpers: decision_model_test.go).

// TS: packages/openai/src/openai-decision.test.ts :: falls back to input_text beyond input_json limits: $label
func TestTSPortDecisionFallsBackToInputTextBeyondInputJSONLimits(t *testing.T) {
	nested := func(levels int) interface{} {
		var v interface{} = map[string]interface{}{"leaf": true}
		for i := 1; i < levels; i++ {
			v = map[string]interface{}{"next": v}
		}
		return v
	}
	withKeys := func(n int) interface{} {
		m := map[string]interface{}{}
		for i := 0; i < n; i++ {
			m["k"+strconv.Itoa(i)] = float64(0)
		}
		return m
	}
	for _, tc := range []struct {
		label  string
		value  interface{}
		native bool
	}{
		{"32 container levels", nested(32), true},
		{"33 container levels", nested(33), false},
		{"9,000 values", withKeys(9000), true},
		{"10,000 keys plus the root", withKeys(10000), false},
		{"200 KiB of JSON", map[string]interface{}{"blob": strings.Repeat("x", 200*1024)}, true},
		{"more than 256 KiB of JSON", map[string]interface{}{"blob": strings.Repeat("x", 256*1024)}, false},
		{"more than 256 KiB of multibyte UTF-8", map[string]interface{}{"blob": strings.Repeat("é", 140*1024)}, false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			p, rec := newDecisionProvider(t, decisionFixture, 200)
			opts := decisionTestOptions()
			opts.State = []provider.DecisionStatePart{provider.DecisionJSONPart(tc.value)}
			if _, err := decide(t, p, opts); err != nil {
				t.Fatal(err)
			}
			content := rec.body["input"].([]interface{})[0].(map[string]interface{})["content"].([]interface{})
			if len(content) != 1 {
				t.Fatalf("content = %d parts", len(content))
			}
			part := content[0].(map[string]interface{})
			if tc.native {
				if part["type"] != "input_json" || !reflect.DeepEqual(part["data"], tc.value) {
					t.Fatalf("part type = %v, want input_json with the value", part["type"])
				}
				return
			}
			// Go idiom: JSON.stringify keeps insertion order, a Go map has none,
			// so the text is compared as JSON, not byte for byte.
			text, _ := part["text"].(string)
			var decoded interface{}
			if part["type"] != "input_text" || json.Unmarshal([]byte(text), &decoded) != nil || !reflect.DeepEqual(decoded, tc.value) {
				t.Fatalf("part type = %v, want input_text with the JSON of the value", part["type"])
			}
		})
	}
}
