package bedrock

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: anthropic.taskBudget (round 117 validates its shape), generated.
// A value pool at total and remaining: a whole number in the int range reaches
// the wire as that integer; a fraction, NaN, Inf, an out-of-range number or
// any non-number is an error before any request (never a silently changed
// budget: int(NaN) is platform-dependent and a fraction was truncated).
func TestR118providersBedrockTaskBudgetNumbers(t *testing.T) {
	type D int
	m := NewLanguageModel(r102clsaProvider(), "anthropic.claude-sonnet-4-5-20250929-v1:0")
	type c struct {
		name string
		v    interface{}
		want int64 // when ok
		ok   bool
	}
	cases := []c{
		{"int", 30000, 30000, true}, {"int64", int64(30000), 30000, true}, {"uint", uint(30000), 30000, true}, {"float-whole", 30000.0, 30000, true},
		{"typed-int", D(30000), 30000, true}, {"json-number", json.Number("30000"), 30000, true}, {"json-number-whole-float", json.Number("30000.0"), 30000, true},
		{"fraction", 30000.5, 0, false}, {"float32-fraction", float32(1.5), 0, false}, {"json-number-fraction", json.Number("1.5"), 0, false},
		{"nan", math.NaN(), 0, false}, {"inf", math.Inf(1), 0, false}, {"huge", 1e300, 0, false}, {"json-number-huge", json.Number("1e300"), 0, false},
		{"string", "30000", 0, false}, {"bool", true, 0, false}, {"list", []interface{}{1}, 0, false},
	}
	for _, field := range []string{"total", "remaining"} {
		for _, cs := range cases {
			tb := map[string]interface{}{"type": "tokens", "total": 30000, "remaining": 100}
			tb[field] = cs.v
			args, err := m.getArgs(&provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"taskBudget": tb}}})
			if !cs.ok {
				if err == nil {
					t.Errorf("%s=%s: accepted (a changed budget would be sent)", field, cs.name)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s=%s: %v", field, cs.name, err)
				continue
			}
			b, _ := json.Marshal(args)
			want := fmt.Sprintf(`"%s":%d`, field, cs.want)
			if !strings.Contains(string(b), want) {
				t.Errorf("%s=%s: wire lacks %s", field, cs.name, want)
			}
		}
	}
}
