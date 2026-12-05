package assemblyai

import "testing"

// R112 optfunc: a func or chan member of providerOptions["assemblyai"] is omitted (as
// JSON.stringify omits it), not an encoding error; a cycle still is.
func TestR112optfuncFuncMemberIsNotAnEncodingError(t *testing.T) {
	for name, member := range map[string]interface{}{"func": func() {}, "chan": make(chan int), "nilfunc": (func())(nil)} {
		po := map[string]interface{}{"assemblyai": map[string]interface{}{"language": "fr", "zzzExtra": member}}
		if err := checkOptionsEncodable(po); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	cyc := map[string]interface{}{"f": func() {}}
	cyc["self"] = cyc
	if err := checkOptionsEncodable(map[string]interface{}{"assemblyai": cyc}); err == nil {
		t.Error("cycle accepted")
	}
}
