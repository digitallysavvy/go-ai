package klingai

import "testing"

// R112 optfunc: a func or chan member of the provider options object is omitted
// (as JSON.stringify omits it) instead of failing the call or dropping the
// other options.
func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		o, err := extractProviderOptions(map[string]interface{}{"klingai": map[string]interface{}{"mode": "pro", "zzzExtra": member}})
		if err != nil || o == nil || o.Mode == nil || *o.Mode != "pro" {
			t.Errorf("%s: options = %+v, %v; want mode pro", name, o, err)
		}
		// typed ProviderOptions whose Additional member is a func
		if _, err := (ProviderOptions{Additional: map[string]interface{}{"zzzExtra": member}}).MarshalJSON(); err != nil {
			t.Errorf("%s: MarshalJSON: %v", name, err)
		}
	}
}
