package revai

import "testing"

// R112 optfunc: a func or chan member of providerOptions["revai"] is omitted
// (as JSON.stringify omits it); the other options still apply (before: the
// whole object was dropped).
func TestR112optfuncFuncMemberKeepsOtherOptions(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		got := extractOptions(map[string]interface{}{"revai": map[string]interface{}{"language": "fr", "zzzExtra": member}})
		if got["language"] != "fr" {
			t.Errorf("%s: options = %v, want language fr", name, got)
		}
	}
}
