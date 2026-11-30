// Package fuzzkit wires adversarial entries to testing.F targets (work item W2).
//
// Target adds a seed for every light base kind of pkg/internal/adversarial plus
// the round 108 shapes below, and fuzzes the entry with the same policy checks
// the kind matrices use (no panic; a CycleError entry must reject a cyclic
// value). A fatal stack overflow or a hang kills the fuzz process; the engine
// then writes the input to testdata/fuzz/<Target>/ (commit it with the fix).
//
// Input encoding: bytes starting with 0xFF followed by a kind name select that
// kind by name (stable when kinds are added); every other input goes to
// adversarial.Decode.
//
// Known defects: a seed whose kind is in Options.Skip is skipped with the
// reason, so the committed corpus stays green on a tree that still has the
// defect and the integrator un-skips by deleting the map entry.
package fuzzkit

import (
	"flag"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Options tunes Target.
type Options struct {
	// Skip maps a kind name to "known defect: <id>, see cr-th-G.md".
	Skip map[string]string
	// Leaf lists kinds the entry treats as leaves on purpose (for example a
	// json.Marshaler that hides a cycle: the guard hands it to json.Marshal).
	// They are checked for panics only, never against the cycle verdict.
	Leaf []string
	// ExtraKinds are additional named kinds (wrapper kinds registered by the
	// caller) added as seeds; unknown names fail the target.
	ExtraKinds []string
}

// Unhashable shapes of round 108 (comparable by the Go spec, panic as map keys).
type unhashableStruct struct{ V any }

var round108 = []adversarial.Kind{
	{Name: "r108-unhashable-array", Group: "r108", JSON: adversarial.VerdictOK,
		Build: func() any { return [2]any{map[string]any{"a": 1}, 1} }},
	{Name: "r108-unhashable-struct", Group: "r108", JSON: adversarial.VerdictOK,
		Build: func() any { return unhashableStruct{V: map[string]any{"a": 1}} }},
	{Name: "r108-unhashable-array-in-map", Group: "r108", JSON: adversarial.VerdictOK,
		Build: func() any { return map[string]any{"x": [1]any{[]any{1}}} }},
	{Name: "r108-cyclic-enum-schema", Group: "r108", Cyclic: true, JSON: adversarial.VerdictCycle,
		Build: func() any {
			m := map[string]any{"name": "x"}
			m["self"] = m
			return map[string]any{"type": "string", "enum": []any{m}}
		}},
}

func kindByName(name string) (adversarial.Kind, bool) {
	for _, k := range round108 {
		if k.Name == name {
			return k, true
		}
	}
	return adversarial.KindByName(name)
}

// raceDeferred are the seed kinds that cost most of a target's replay time
// under the race detector (about 0.3 to 0.9 s each per target, 5.4 s of the
// 6.8 s of pkg/providerutils' three targets): 10,000-deep chains at and past
// the guard cap, the 10,000-key map and the 2^14-path ladder. They exercise
// one goroutine, so -race adds nothing to them. A plain -race test run skips
// them; a run without -race and every fuzzing run (the CI "Fuzz" job replays
// the seed corpus before it mutates) still run them, so no ledger shape is
// dropped from the per-PR gate.
var raceDeferred = map[string]bool{
	"wide-map-10k":         true,
	"deep-chain-map-10k":   true,
	"deep-chain-slice-10k": true,
	"deep-chain-ptr-10k":   true,
	"deep-chain-map-20k":   true,
	"shared-dag-ladder-14": true,
}

// deferUnderRace is the one rule that skips a replay: only a -race run
// without -fuzz, and only the raceDeferred kinds. Every other run (no -race,
// or any -fuzz run, which is what the CI Fuzz job executes) replays them.
func deferUnderRace(race, fuzz bool, name string) bool {
	return race && !fuzz && raceDeferred[name]
}

// fuzzing reports whether the test binary runs with -fuzz (mutation mode).
func fuzzing() bool {
	f := flag.Lookup("test.fuzz")
	return f != nil && f.Value.String() != ""
}

// SeedFor returns the fuzz input that selects the named kind.
func SeedFor(name string) []byte { return append([]byte{0xFF}, name...) }

var seedNames = func() map[string]string {
	m := map[string]string{}
	for _, k := range adversarial.BaseKinds() {
		if b := adversarial.Seed(k.Name); b != nil {
			m[string(b)] = k.Name
		}
	}
	return m
}()

func decode(data []byte) (any, string) {
	if n, ok := seedNames[string(data)]; ok {
		return adversarial.Decode(data), n
	}
	if len(data) > 1 && data[0] == 0xFF {
		name := string(data[1:])
		if k, ok := kindByName(name); ok && !k.Heavy {
			return k.Build(), name
		}
	}
	return adversarial.Decode(data), ""
}

// seedInputs is the seed corpus of a target: the base kinds, the round-108
// kinds (the raceDeferred ones among them) and the extra kinds of the entry.
func seedInputs(o Options) ([][]byte, error) {
	var out [][]byte
	out = append(out, adversarial.Seeds()...)
	for _, k := range round108 {
		out = append(out, SeedFor(k.Name))
	}
	for _, n := range o.ExtraKinds {
		if _, ok := kindByName(n); !ok {
			return nil, fmt.Errorf("fuzzkit: unknown extra kind %q (register wrapper kinds, for example schemakinds.Register(), before the target runs)", n)
		}
		out = append(out, SeedFor(n))
	}
	return out, nil
}

// Target registers the seeds and the fuzz body of one entry on f. Call it as
// the whole body of a FuzzXxx function. The entry is not registered with
// adversarial.Register (the package's kind matrix does that).
func Target(f *testing.F, e adversarial.Entry, o Options) {
	seeds, err := seedInputs(o)
	if err != nil {
		f.Fatalf("%v", err)
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, name := decode(data)
		if reason, ok := o.Skip[name]; ok && name != "" {
			t.Skip(reason)
		}
		if deferUnderRace(raceEnabled, fuzzing(), name) {
			t.Skip("deep / wide shape: replayed without -race (the Fuzz job runs the seed corpus of every target on every PR, and so does every non-race test run)")
		}
		label := name
		if label == "" {
			label = "fuzz-decoded"
		}
		// A named kind has a known verdict. A value decoded from arbitrary bytes
		// may hold a marshaler that hides a cycle (a leaf for the guards), so
		// only the no-panic / no-overflow / no-hang policy applies to it.
		cyc := false
		if name != "" {
			if k, ok := kindByName(name); ok {
				cyc = k.Cyclic
			}
			for _, l := range o.Leaf {
				if l == name {
					cyc = false
				}
			}
		}
		kd := adversarial.Kind{Name: label, Group: "fuzz", Cyclic: cyc, JSON: adversarial.VerdictOK, Build: func() any { return v }}
		if testing.Verbose() {
			// A fatal stack overflow cannot be recovered: with -v the last line names the kind.
			fmt.Fprintf(os.Stderr, "fuzzkit: %s on kind %q (input %q)\n", e.Name, label, data)
		}
		done := make(chan adversarial.Outcome, 1)
		go func() { done <- adversarial.Invoke(e, kd) }()
		select {
		case out := <-done:
			if err := adversarial.Verify(e, kd, out); err != nil {
				t.Fatalf("%v\n  input bytes: %q", err, data)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("%s did not return within 30 s on kind %q (hang)\n  input bytes: %q", e.Name, label, data)
		}
	})
}
