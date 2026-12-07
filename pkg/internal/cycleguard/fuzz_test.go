package cycleguard

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

var guardLeaf = []string{"marshaler-hides-cycle", "marshaler-ptr-hides-cycle", "marshaler-in-slice-hides-cycle", "marshaler-in-map-hides-cycle"}

// FuzzCheck: Check rejects every named cyclic kind (a marshaler is a leaf, as
// for encoding/json callers) and never panics or overflows on any decoded value.
func FuzzCheck(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name:        "internal/cycleguard.Check",
		Call:        func(v any) (any, error) { return nil, Check(v) },
		OnCycle:     adversarial.CycleError,
		ErrContains: "reference cycle",
	}, fuzzkit.Options{Leaf: guardLeaf})
}

// FuzzHasCycle: HasCycle and Check always give the same verdict.
func FuzzHasCycle(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/cycleguard.HasCycle",
		Call: func(v any) (any, error) {
			if HasCycle(v) != (Check(v) != nil) {
				return nil, fmt.Errorf("HasCycle and Check disagree")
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

// FuzzSprint: Sprint never panics or overflows, and for an acyclic value it
// prints exactly what fmt.Sprint prints.
func FuzzSprint(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "internal/cycleguard.Sprint",
		Call: func(v any) (any, error) { return Sprint(v), nil },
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
		if HasCycle(v) {
			return // a struct cycle encoding/json does not see
		}
		if got, want := Sprint(v), fmt.Sprint(v); got != want {
			t.Fatalf("Sprint differs from fmt.Sprint for an acyclic value\n got: %.200s\nwant: %.200s\n  input bytes: %q", got, want, data)
		}
	})
}
