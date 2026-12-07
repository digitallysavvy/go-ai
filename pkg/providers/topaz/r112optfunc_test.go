package topaz

import "testing"

// R112 optfunc: a func or chan member of the provider options object is omitted
// (as JSON.stringify omits it) instead of failing the call or dropping the
// other options.
func TestR112optfuncFuncMemberIsOmitted(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		po := map[string]interface{}{"topaz": map[string]interface{}{"zzzExtra": member}}
		if o, err := parseImageModelOptionsErr(po); err != nil || o == nil {
			t.Errorf("%s: image options = %+v, %v", name, o, err)
		}
		if o, err := parseVideoModelOptionsErr(po); err != nil || o == nil {
			t.Errorf("%s: video options = %+v, %v", name, o, err)
		}
	}
}
