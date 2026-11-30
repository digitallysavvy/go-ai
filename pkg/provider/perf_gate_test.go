package provider

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
)

// perfConfigs is a list of n ordinary model configs (every placement a config
// holds a string in, the carrier of r106ser_test.go, with ordinary values).
func perfConfigs(n int) map[string]interface{} {
	list := make([]r106serCarrier, n)
	for i := range list {
		c := r106serCarrier{
			Notes: fmt.Sprint("note ", i), BaseURL: "https://api.example.com/v1", Lines: []string{"keep-me", "also"},
			Labels: map[string]string{"team": "core"}, Headers: map[string]string{"X-Trace": "abc"},
			Nested: map[string]interface{}{"note": "n", "list": []interface{}{"a", "b"}}, Keyed: map[string]string{"k": "v"},
		}
		c.Inner.Note = "inner"
		list[i] = c
	}
	return map[string]interface{}{"items": list}
}

// TestPerfGate holds SerializableConfig (run for every model serialized across
// a workflow boundary) to the baseline x 1.5 allocations and bytes.
func TestPerfGate(t *testing.T) {
	t.Run("SerializableConfig200", func(t *testing.T) {
		cfg := perfConfigs(200)
		perfgate.Check(t, "provider/SerializableConfig200", func() { _ = SerializableConfig(cfg) }, perfgate.RaceBytesUnstable("bytes per op drift 11% over 20 runs under -race"))
	})
	t.Run("SerializableConfigSmall", func(t *testing.T) {
		cfg := perfConfigs(1)
		perfgate.Check(t, "provider/SerializableConfigSmall", func() { _ = SerializableConfig(cfg) }, perfgate.RaceBytesUnstable("bytes per op 10 KB to 84 KB over 20 runs under -race"))
	})
}

// TestScaling holds SerializableConfig to linear in the size of the config.
func TestScaling(t *testing.T) {
	perfgate.CheckScaling(t, perfgate.Scale{ID: "provider/SerializableConfig", N: 25, Build: func(n int) func() {
		cfg := perfConfigs(n)
		return func() { _ = SerializableConfig(cfg) }
	}})
}
