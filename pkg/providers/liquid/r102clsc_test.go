package liquid

import (
	"context"
	"testing"
)

// Classes A and C: TS reports `Object.keys(providerOptions?.liquid ?? {})`;
// a typed nil pointer, nil map, nil slice and an empty options struct have no
// keys, and a key is reported as spelled (exact).
func TestR102clscNilAndTypedOptionsHaveNoKeys(t *testing.T) {
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr": (*DecisionModelOptions)(nil),
		"nil map":       nilMap,
		"nil slice":     nilSlice,
		"untyped nil":   nil,
		"zero struct":   DecisionModelOptions{},
		"ptr to zero":   &DecisionModelOptions{},
		"empty map":     map[string]interface{}{},
	} {
		m, _, _ := newModel(t, baseBody(t), 200)
		opts := callOptions()
		opts.ProviderOptions = map[string]interface{}{"liquid": v}
		res, err := m.DoDecide(context.Background(), opts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.Warnings) != 0 {
			t.Errorf("%s: warnings %+v", name, res.Warnings)
		}
	}
	m, _, _ := newModel(t, baseBody(t), 200)
	opts := callOptions()
	opts.ProviderOptions = map[string]interface{}{"liquid": map[string]interface{}{"Temperature": 1}}
	res, err := m.DoDecide(context.Background(), opts)
	if err != nil || len(res.Warnings) != 1 || res.Warnings[0].Feature != "providerOptions.liquid.Temperature" {
		t.Fatalf("warnings = %+v err = %v", res.Warnings, err)
	}
}
