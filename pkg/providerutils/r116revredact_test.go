package providerutils

import (
	"math"
	"testing"
)

func TestR116revredactCheckProviderOptionsEncodable(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for name, v := range map[string]interface{}{"nan": map[string]interface{}{"x": math.NaN()}, "complex": complex(1, 2), "cycle": cyc} {
		if err := CheckProviderOptionsEncodable(map[string]interface{}{"k": v}, "k"); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	ok := map[string]interface{}{"k": map[string]interface{}{"f": func() {}, "c": make(chan int), "x": 1}, "n": nil}
	for _, key := range []string{"k", "n", "absent"} {
		if err := CheckProviderOptionsEncodable(ok, key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	if err := CheckProviderOptionsEncodable(nil, "k"); err != nil {
		t.Error(err)
	}
}
