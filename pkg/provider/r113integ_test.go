package provider

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Round 113 integrator: SerializableConfig drops a value past the node budget
// only when it repeats shared containers; a plain config larger than the
// budget is sanitized in full, as at 489b7b995.
func TestR113integSerializableConfigBudgetKeepsLargePlainConfigs(t *testing.T) {
	items := make([]interface{}, 1000)
	for i := range items {
		items[i] = map[string]interface{}{"name": "n", "size": i}
	}
	cfg := map[string]interface{}{"opts": items, "model": "m"}
	want := SerializableConfig(cfg)
	if len(want["opts"].([]interface{})) != 1000 {
		t.Fatalf("baseline: %v", want)
	}
	old := maxConfigNodes
	maxConfigNodes = 100
	defer func() { maxConfigNodes = old }()
	if got := SerializableConfig(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("plain config past the budget changed: %d entries", len(got))
	}
	out := SerializableConfig(map[string]interface{}{"opts": adversarial.LadderMap(30), "model": "m"})
	if _, kept := out["opts"]; kept {
		t.Fatal("a 2^30 ladder was kept")
	}
}
