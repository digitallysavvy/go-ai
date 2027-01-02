package provider

import (
	"errors"
	"os"
	"reflect"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// r115budget invariant for SerializableConfig. Fallback where there is no
// error path: SerializableConfig returns nil (the whole config, never a part
// of it); SerializableConfigChecked returns ErrConfigTooShared. At 8c5fdb72b
// and at v0.5.2 there was no budget at all: such a config allocated until the
// process ran out of memory.

// At the real limit a rejected ladder costs about 1.7 GB (measured, round 115
// review); that is also what the accepted 1,000-map object from 1,000 places
// costs. The bound below is a net, not a target.
func TestR115budgetConfigLadderAtTheRealLimit(t *testing.T) {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	got, err := SerializableConfigChecked(map[string]interface{}{"x": adversarial.LadderMap(40)})
	runtime.ReadMemStats(&b)
	if !errors.Is(err, ErrConfigTooShared) || got != nil {
		t.Fatalf("err %v got %v", err, got)
	}
	if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 3000 {
		t.Fatalf("allocated %d MB before failing closed", mb)
	}
}

func TestR115budgetConfigPlainTreeKept(t *testing.T) {
	n := 100_000
	if os.Getenv("R115_BIG") != "" {
		n = 1_000_000
	}
	got, err := SerializableConfigChecked(map[string]interface{}{"tree": adversarial.PlainTree(n)})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := got["tree"].([]interface{})
	if len(list) != n {
		t.Fatalf("plain tree of %d maps: kept %d", n, len(list))
	}
	if !reflect.DeepEqual(list[n-1], map[string]interface{}{"k0": "v", "k1": "v", "k2": "v", "k3": "v", "k4": "v", "k5": "v", "k6": "v", "k7": "v", "k8": "v", "k9": "v"}) {
		t.Fatalf("last map changed: %v", list[n-1])
	}
}

// A 100-map object referenced from 1,000 places (4.3 MB of output) is kept,
// equal to the unshared form, as at v0.5.2 and 8c5fdb72b.
func TestR115budgetConfigModestSharingKept(t *testing.T) {
	obj := adversarial.SharedObject(100)
	got, err := SerializableConfigChecked(map[string]interface{}{"items": adversarial.Places(obj, 1000)})
	if err != nil || got == nil {
		t.Fatalf("100-map object from 1,000 places dropped: %v", err)
	}
	items := got["items"].([]interface{})
	if len(items) != 1000 {
		t.Fatalf("kept %d items", len(items))
	}
	one := SerializableConfig(map[string]interface{}{"o": obj})["o"]
	for i, it := range items {
		if !reflect.DeepEqual(it, one) {
			t.Fatalf("item %d differs from the unshared form", i)
		}
	}
	if SerializableConfig(map[string]interface{}{"items": adversarial.Places(obj, 1000)}) == nil {
		t.Fatal("SerializableConfig dropped it")
	}
}

func TestR115budgetConfigLaddersDroppedWholeAfterBoundedWork(t *testing.T) {
	// the memory of a failing call is linear in the limit (100 to 470 bytes a
	// unit): run the matrix at 1/8 of the limit (about 200 MB at worst) and the
	// real limit once below
	old := maxConfigWork
	maxConfigWork = cycleguard.WorkLimit / 8
	defer func() { maxConfigWork = old }()
	for _, l := range adversarial.Ladders {
		for _, k := range []int{24, 30, 40, 60} {
			cfg := map[string]interface{}{"x": l.Build(k), "model": "m"}
			var a, b runtime.MemStats
			runtime.ReadMemStats(&a)
			got, err := SerializableConfigChecked(cfg)
			runtime.ReadMemStats(&b)
			if !errors.Is(err, ErrConfigTooShared) || got != nil {
				t.Fatalf("%s %d levels: err %v, got %v", l.Name, k, err, got)
			}
			if SerializableConfig(cfg) != nil {
				t.Fatalf("%s %d levels: SerializableConfig must drop the whole config", l.Name, k)
			}
			if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 300 {
				t.Fatalf("%s %d levels: allocated %d MB before failing closed", l.Name, k, mb)
			}
		}
		adversarial.AssertLinearSteps(t, "configSanitizer", l.Name, 24, 2*cycleguard.WorkLimit, func(levels int) int {
			s := &configSanitizer{visiting: map[configVisit]bool{}, budget: cycleguard.NewBudget(maxConfigWork)}
			s.sanitize(reflect.ValueOf(map[string]interface{}{"x": l.Build(levels)}), "", true)
			if !s.tooShared {
				t.Fatalf("%s %d levels not too shared", l.Name, levels)
			}
			// ruling 43: the memo answers re-visits; the values visited
			// (Work calls) stay near the probe plus a few per level
			t.Logf("%s ladder of %d levels: %d values visited, %d units charged", l.Name, levels, s.budget.Steps(), s.budget.Total())
			if bound := 4*65536 + 64*levels; s.budget.Steps() > bound { // 65,536: the probe start
				t.Fatalf("%s ladder of %d levels: %d values visited, bound %d", l.Name, levels, s.budget.Steps(), bound)
			}
			return s.budget.Total()
		})
	}
}
