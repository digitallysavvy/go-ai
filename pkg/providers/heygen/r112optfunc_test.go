package heygen

import "testing"

// R112 optfunc: a func or chan member of providerOptions["heygen"] is omitted
// (as JSON.stringify omits it), not an error.
func TestR112optfuncFuncMemberIsOmitted(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		o, err := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{"zzzExtra": member}})
		if err != nil || o == nil {
			t.Errorf("%s: options = %+v, %v", name, o, err)
		}
	}
}
