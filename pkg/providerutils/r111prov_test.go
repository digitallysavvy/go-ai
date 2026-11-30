package providerutils

import (
	"strings"
	"testing"
)

type r111provBoom struct{ A string }

func (r111provBoom) MarshalJSON() ([]byte, error) { panic(map[string]interface{}{"secret": "x"}) }

// A typed option value whose MarshalJSON panics must not crash the option
// walkers: they marshal typed values only to read them (v0.5.2 never marshaled
// a member the call does not send).
func TestR111provPanickingMarshalerDoesNotCrashOptionWalkers(t *testing.T) {
	forms := map[string]interface{}{
		"member":    map[string]interface{}{"zzz": r111provBoom{}, "k": "v"},
		"memberptr": map[string]interface{}{"zzz": &r111provBoom{}},
		"nested":    map[string]interface{}{"a": map[string]interface{}{"b": []interface{}{r111provBoom{}}}},
		"top":       r111provBoom{},
		"topptr":    &r111provBoom{},
	}
	for name, v := range forms {
		po := map[string]interface{}{"p": v}
		t.Run(name, func(t *testing.T) {
			_ = CheckOptionCycle("p", v)
			_ = NormalizeOptionsJSON(map[string]interface{}{"p": v})
			_, _ = ParseProviderOptions("p", po, nil)
			err := ValidateMapProviderOptions("p", po, nil)
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Fatalf("panic value leaked into the error: %v", err)
			}
		})
	}
}
