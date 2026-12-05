package responses

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r119Bool bool
type r119Str string

// Round 119: the function tool option kind checks of round 118 against the
// readers: a value the readers use (the JSON form is a bool / a list of strings)
// is never refused, a value the readers cannot use is refused (never dropped),
// for every Go spelling of the value.
func TestR119providersFunctionToolOptionSpellings(t *testing.T) {
	tr, fl := true, false
	var nilBool *bool
	var nilList []string
	spell := map[string][]interface{}{
		"bool": {true, false, r119Bool(true), &tr, &fl, nilBool, nil, json.RawMessage("true"), json.Number("1"), "true", 1, 0, 1.5, []interface{}{}, map[string]interface{}{}},
		"list": {[]string{"direct"}, []string{}, nilList, []interface{}{"direct"}, []interface{}{}, []r119Str{"direct"}, [1]string{"direct"}, []interface{}{"a", 1}, []interface{}{nil}, []int{1}, "direct", true, nil, map[string]interface{}{}, json.RawMessage(`["direct"]`), []byte(`["direct"]`)},
	}
	cells := 0
	for _, key := range []string{"deferLoading", "omitFromRequestTools", "async", "allowedCallers"} {
		pool := spell["bool"]
		if key == "allowedCallers" {
			pool = spell["list"]
		}
		for i, v := range pool {
			for _, shape := range []string{"map-iface", "map-typed"} {
				cells++
				var po interface{}
				switch shape {
				case "map-iface":
					po = map[string]interface{}{"openai": map[string]interface{}{key: v}}
				default:
					po = map[string]map[string]interface{}{"openai": {key: v}}
				}
				tool := types.Tool{Name: "t1", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: po}
				verr := validateFunctionToolOptions(tool)
				def := convertFunctionTool(tool)
				var used bool
				switch key {
				case "deferLoading":
					used = def.DeferLoading != nil
				case "async":
					used = def.Async != nil
				case "allowedCallers":
					used = def.AllowedCallers != nil
				case "omitFromRequestTools":
					used = functionToolOmitFromRequestTools(po)
				}
				label := fmt.Sprintf("%s #%d %T %v (%s)", key, i, v, v, shape)
				if verr == nil && key != "omitFromRequestTools" && v != nil && !r119IsNilish(v) && !used && key != "allowedCallers" {
					t.Errorf("%s: accepted but dropped by the reader", label)
				}
				if key == "allowedCallers" && r119HasJunkItem(v) {
					// by design (round 118): a list with a non-string item is refused, not cut down
					if verr == nil {
						t.Errorf("%s: a list with a non-string item is accepted", label)
					}
					continue
				}
				if verr != nil && used {
					t.Errorf("%s: refused although the reader uses it: %v", label, verr)
				}
				if key == "allowedCallers" && verr == nil && !used && !r119IsNilish(v) {
					t.Errorf("%s: accepted but dropped by the reader", label)
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}

func r119IsNilish(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return true
	case *bool:
		return x == nil
	case []string:
		return x == nil
	}
	return false
}

func r119HasJunkItem(v interface{}) bool {
	switch x := v.(type) {
	case []interface{}:
		for _, e := range x {
			if _, ok := e.(string); !ok {
				return true
			}
		}
	case []int:
		return len(x) > 0
	}
	return false
}
