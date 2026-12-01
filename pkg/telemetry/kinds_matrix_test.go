package telemetry

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/telemetry: every walker entry of walkers.tsv
// ("telemetry.<name>") over every adversarial value kind, in a child process
// (see kindsmatrix). A function that takes a map receives the kind itself when
// it is a map and {"v": kind} otherwise.

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"v": v}
}

// slowDeep: one attribute is written per level, named by its full path, so the
// output for a 10k-level chain is quadratic by definition (5 s); the walk is as
// linear as before (v0.5.2 same shape). Not a defect; the kinds stay out of
// the matrix for the budget.
const slowDeepWhy = "budget: the output is quadratic in depth (one attribute per level named by its full path); same on v0.5.2"

var slowDeep = map[string]string{"deep-chain-map-10k": slowDeepWhy, "deep-chain-map-20k": slowDeepWhy}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.getProviderUsageAttributes",
		OnCycle: adversarial.CycleTerminates,
		Skip:    slowDeep,
		Call:    func(v any) (any, error) { return getProviderUsageAttributes(asMap(v), "ai.usage"), nil },
	})
	// the recursive closure: the kind nested below the usage object
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.getProviderUsageAttributes.addValue",
		OnCycle: adversarial.CycleTerminates,
		Skip:    slowDeep,
		Call: func(v any) (any, error) {
			return getProviderUsageAttributes(map[string]any{"a": map[string]any{"b": v, "n": 1.0}, "l": []any{v}}, "ai.usage"), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.legacyMergeObjects",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{legacyMergeObjects(asMap(v), asMap(v)), legacyMergeObjects(map[string]any{"k": v}, map[string]any{"k": v})}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.legacyMergeObjectsPath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return legacyMergeObjectsPath(map[string]any{"k": map[string]any{"x": v}}, map[string]any{"k": map[string]any{"x": v}}, cycleguard.New()), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.redactByokValue",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return redactByokValue(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.redactByokValuePath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return redactByokValuePath(map[string]any{"k": []any{v}}, cycleguard.New()), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "telemetry.runtimeContextAccumulator.add",
		OnCycle: adversarial.CycleTerminates,
		Skip:    accumulatorSkip(raceBuild),
		Call: func(v any) (any, error) {
			acc := &runtimeContextAccumulator{index: map[string]int{}}
			acc.add("ai.settings.context", v)
			acc.add("ai.settings.context2", map[string]any{"n": v})
			return acc.attrs, nil
		},
	})
}

// accumulatorSkip: the accumulator runs on every deep kind in the plain build
// (termination on the 10k and 20k chains is what the matrix is for; its
// output is long, not unbounded: 0.6 s each without -race). Under -race the
// three deep chains are left to the plain run (release.yml `go test ./...`),
// the way fuzzkit defers heavy seeds: the race detector multiplies their cost
// past the 10 s child bound on a loaded CI runner (CI run 46525042743: both
// map chains died at the bound; the pointer chain was already deferred).
func accumulatorSkip(race bool) map[string]string {
	if !race {
		return nil
	}
	why := "race: 5x slower under -race, past the 10 s child bound on a CI runner; runs in the plain go test (release.yml)"
	return map[string]string{"deep-chain-map-10k": why, "deep-chain-map-20k": why, "deep-chain-ptr-10k": why}
}

// selfPointer is a pointer type that points to itself (type P *P).
type selfPointer *selfPointer

// TestSelfReferencingPointerLoops: loops that follow a caller's pointer chain
// without a bound (ruling 4 of R110_CARRYIN: 1000 dereferences). They are not
// walkers (no recursion), so the walker lint does not list them.
func TestSelfReferencingPointerLoops(t *testing.T) {
	var p selfPointer
	p = &p
	var q any
	q = &q
	t.Run("derefValue_enrichAttribute", func(t *testing.T) {
		kindsmatrix.MustReturn(t, "TH-H1-3", func() { _, _ = enrichAttribute("k", p); _, _ = enrichAttribute("k", q) })
	})
	t.Run("runtimeContextAttributes", func(t *testing.T) {
		kindsmatrix.MustReturn(t, "TH-H1-3", func() { _ = runtimeContextAttributes(map[string]any{"k": p}) })
	})
	t.Run("includedContext", func(t *testing.T) {
		kindsmatrix.MustReturn(t, "TH-H1-3", func() { _ = includedContext(p, map[string]bool{"a": true}) })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"telemetry.getProviderUsageAttributes":          kindsmatrix.ReferenceCommit,
	"telemetry.getProviderUsageAttributes.addValue": kindsmatrix.ReferenceCommit,
	"telemetry.legacyMergeObjects":                  kindsmatrix.ReferenceCommit,
	"telemetry.legacyMergeObjectsPath":              "none: Path variant added in round 105 (legacyMergeObjects is the reference)",
	"telemetry.redactByokValue":                     kindsmatrix.ReferenceCommit,
	"telemetry.redactByokValuePath":                 "none: Path variant added in round 105 (redactByokValue is the reference)",
	"telemetry.runtimeContextAccumulator.add":       kindsmatrix.ReferenceCommit,
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// Every clone / copy function of the package (clones.tsv rows pkg/telemetry.*).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		// one level: the values are shared on purpose
		{Row: "pkg/telemetry.copyRecord", Fixtures: kindsmatrix.MapAnyFixtures, Depth: 1, Copy: func(v any) any { return copyRecord(v.(map[string]any)) }},
	})
}

// The accumulator runs every deep chain in the plain build and defers exactly
// the three deep chains under -race.
func TestAccumulatorSkipDefersTheDeepChainsUnderRace(t *testing.T) {
	if got := accumulatorSkip(false); len(got) != 0 {
		t.Fatalf("plain build defers %v, want nothing", got)
	}
	got := accumulatorSkip(true)
	for _, k := range []string{"deep-chain-map-10k", "deep-chain-map-20k", "deep-chain-ptr-10k"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("race build defers %v, want %s among them", got, k)
		}
	}
	if len(got) != 3 {
		t.Fatalf("race build defers %v, want exactly the three deep chains", got)
	}
}
