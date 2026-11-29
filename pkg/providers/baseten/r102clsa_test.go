package baseten

import (
	"context"
	"testing"
)

// Class A / B for the only provider option the Baseten decision model reads
// (providerOptions.baseten: every given key is an unsupported-option
// warning): a typed nil pointer, nil map or nil slice is no options; keys are
// reported exactly as given.
func TestR102clsaDecisionProviderOptions(t *testing.T) {
	type r102clsaOptions struct{ Foo string }
	warned := func(v interface{}) []string {
		_, m := portprovcSetup(t, portprovcFixture(t, "decisions.json"), 200)
		opts := portprovcOptions()
		opts.ProviderOptions = map[string]interface{}{"baseten": v}
		res, err := m.DoDecide(context.Background(), opts)
		if err != nil {
			t.Fatalf("DoDecide(%#v): %v", v, err)
		}
		var out []string
		for _, w := range res.Warnings {
			if w.Feature != "" && len(w.Feature) > len("providerOptions.baseten.") {
				out = append(out, w.Feature)
			}
		}
		return out
	}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*r102clsaOptions)(nil),
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"nil slice":     []string(nil),
	} {
		if got := warned(v); len(got) != 0 {
			t.Errorf("%s: warnings %v", name, got)
		}
	}
	got := warned(map[string]interface{}{"Foo": 1, "foo": 2})
	if len(got) != 2 || got[0] != "providerOptions.baseten.Foo" || got[1] != "providerOptions.baseten.foo" {
		t.Errorf("warnings = %v", got)
	}
}
