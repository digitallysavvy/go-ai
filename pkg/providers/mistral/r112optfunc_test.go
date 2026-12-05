package mistral

import "testing"

// R112 optfunc: a func or chan member of the provider options object is omitted
// (as JSON.stringify omits it) instead of failing the call or dropping the
// other options.
func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		o, err := parseMistralTranscriptionOptions(map[string]interface{}{"mistral": map[string]interface{}{"language": "fr", "zzzExtra": member}})
		if err != nil || o == nil || o.Language != "fr" {
			t.Errorf("%s: options = %+v, %v; want language fr", name, o, err)
		}
	}
}
