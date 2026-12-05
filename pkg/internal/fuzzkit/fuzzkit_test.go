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

// The six deferred kinds are skipped only by a -race run without -fuzz: a run
// without -race and every -fuzz run (the CI Fuzz job: go test -run '^$' -fuzz
// '^X$', see cichecks fuzzArgs) replay them, and no other kind is ever deferred.
func TestDeferUnderRaceRule(t *testing.T) {
	if len(raceDeferred) != 6 {
		t.Fatalf("raceDeferred has %d kinds, the rule is written for 6: %v", len(raceDeferred), raceDeferred)
	}
	names := []string{"", "fuzz-decoded", "nil", "map-self-cycle"}
	for n := range raceDeferred {
		names = append(names, n)
	}
	for _, name := range names {
		for _, race := range []bool{false, true} {
			for _, fuzz := range []bool{false, true} {
				want := race && !fuzz && raceDeferred[name]
				if got := deferUnderRace(race, fuzz, name); got != want {
					t.Errorf("deferUnderRace(race=%v, fuzz=%v, %q) = %v, want %v", race, fuzz, name, got, want)
				}
				if raceDeferred[name] && (!race || fuzz) && deferUnderRace(race, fuzz, name) {
					t.Errorf("deferred kind %q skipped in a non-race or fuzz run", name)
				}
			}
		}
	}
}

// Every target's seed corpus holds the six deferred kinds, and a seed that
// names one is decoded to that kind (so a fuzz or non-race replay runs it).
func TestSeedCorpusHoldsTheDeferredKinds(t *testing.T) {
	seeds, err := seedInputs(Options{})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, s := range seeds {
		if _, name := decode(s); name != "" {
			have[name] = true
		}
	}
	for n := range raceDeferred {
		if !have[n] {
			t.Errorf("the seed corpus does not replay kind %q", n)
		}
	}
	if _, err := seedInputs(Options{ExtraKinds: []string{"no-such-kind"}}); err == nil {
		t.Error("an unknown extra kind must be an error")
	}
}
