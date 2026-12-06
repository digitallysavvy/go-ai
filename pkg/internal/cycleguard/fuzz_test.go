package cycleguard_test

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

var guardLeaf = []string{"marshaler-hides-cycle", "marshaler-ptr-hides-cycle", "marshaler-in-slice-hides-cycle", "marshaler-in-map-hides-cycle"}

// FuzzCheck: cycleguard.Check rejects every named cyclic kind (a marshaler is a leaf, as
// for encoding/json callers) and never panics or overflows on any decoded value.
func FuzzCheck(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name:        "internal/cycleguard.Check",
		Call:        func(v any) (any, error) { return nil, cycleguard.Check(v) },
		OnCycle:     adversarial.CycleError,
		ErrContains: "reference cycle",
	}, fuzzkit.Options{Leaf: guardLeaf})
}

// FuzzHasCycle: cycleguard.HasCycle and cycleguard.Check always give the same verdict.
func FuzzHasCycle(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/cycleguard.HasCycle",
		Call: func(v any) (any, error) {
			if cycleguard.HasCycle(v) != (cycleguard.Check(v) != nil) {
				return nil, fmt.Errorf("HasCycle and cycleguard.Check disagree")
			}
			return nil, nil
		},
		Check: func(k adversarial.Kind, o adversarial.Outcome) error {
			if o.Err != "" {
				return fmt.Errorf("%s", o.Err)
			}
			return nil
		},
	}, fuzzkit.Options{})
}

// FuzzSprint: cycleguard.Sprint never panics or overflows, and for an acyclic value it
// prints exactly what fmt.Sprint prints.
func FuzzSprint(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/cycleguard.Sprint",
		Call: func(v any) (any, error) { return cycleguard.Sprint(v), nil },
	}, fuzzkit.Options{})
}

// FuzzSprintMatchesFmt compares against fmt.Sprint directly on acyclic values.
func FuzzSprintMatchesFmt(f *testing.F) {
	for _, s := range adversarial.Seeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v := adversarial.Decode(data)
		if adversarial.Oracle(v) == adversarial.VerdictCycle {
			return
		}
		if cycleguard.HasCycle(v) {
			return // a struct cycle encoding/json does not see
		}
		if got, want := cycleguard.Sprint(v), fmt.Sprint(v); got != want {
			t.Fatalf("Sprint differs from fmt.Sprint for an acyclic value\n got: %.200s\nwant: %.200s\n  input bytes: %q", got, want, data)
		}
	})
}
