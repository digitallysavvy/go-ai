package gateway

import (
	"encoding/json"
	"testing"
)

// R112 optfunc: a func or chan member of the provider options is omitted from
// the wire options (as JSON.stringify omits it), at any depth; in a list it is
// null. The other options are unchanged and the caller's maps are not modified.
func TestR112optfuncWireProviderOptionsOmitFuncAndChanMembers(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		in := map[string]interface{}{
			"gateway": map[string]interface{}{"order": []interface{}{"a"}, "f": member},
			"other":   map[string]interface{}{"n": map[string]interface{}{"x": 1, "f": member}, "l": []interface{}{1, member}},
		}
		out := gatewayWireProviderOptions(in)
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := `{"gateway":{"order":["a"]},"other":{"l":[1,null],"n":{"x":1}}}`; string(b) != want {
			t.Errorf("%s: wire options = %s, want %s", name, b, want)
		}
		if _, ok := in["gateway"].(map[string]interface{})["f"]; !ok {
			t.Errorf("%s: the caller's map was modified", name)
		}
	}
}
