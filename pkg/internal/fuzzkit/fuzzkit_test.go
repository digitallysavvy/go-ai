package fuzzkit

import "testing"

// Every race-deferred name is a seed kind: a renamed kind must not silently
// return to the -race replay or vanish from the deferral list.
func TestRaceDeferredKindsAreSeedKinds(t *testing.T) {
	for name := range raceDeferred {
		k, ok := kindByName(name)
		if !ok {
			t.Errorf("raceDeferred names %q, which is not a kind", name)
			continue
		}
		if k.Heavy {
			t.Errorf("%q is Heavy: heavy kinds are never seeds, drop it from raceDeferred", name)
		}
	}
	if fuzzing() {
		t.Errorf("fuzzing() is true in a plain test run")
	}
}
