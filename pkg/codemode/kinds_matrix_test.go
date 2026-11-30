package codemode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/codemode: every walker entry of walkers.tsv
// ("codemode.<name>") over every adversarial value kind, in a child process
// (see kindsmatrix). The schema walkers take the kind as the schema (a map
// kind itself, otherwise a schema that holds it as items and as a property).

func asSchema(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"type": "object", "items": v, "properties": map[string]any{"p": v}, "anyOf": []any{v}}
}

func newCtx(root map[string]any) schemaContext {
	return schemaContext{root: root, seenRefs: map[string]bool{}}
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.arrayType",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			s := asSchema(v)
			arr := map[string]any{"type": "array", "items": s}
			return []any{
				arrayType(arr, newCtx(arr)),
				objectType(s, newCtx(s)),
				mapSchemaToType([]jsonSchemaMap{s, arr}, newCtx(s)),
				schemaToTypeInner(s, newCtx(s)),
			}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.sampleFromSchemaInner",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			s := asSchema(v)
			return sampleFromSchemaInner(s, newCtx(s)), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name: "codemode.jsCompatibleValue",
		// maps and slices that hold themselves are an error; a pointer or
		// marshaler is a leaf here and the jsonstr.Marshal that follows reports it
		OnCycle: adversarial.CycleTerminates,
		Check:   kindsmatrix.ErrorOnCycleIn("", adversarial.GroupMap, adversarial.GroupSlice),
		Call: func(v any) (any, error) {
			return jsCompatibleValue(v, map[uintptr]bool{})
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.jsOrderedExample",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return jsOrderedExample(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.jsOrderedExamplePath",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return jsOrderedExamplePath(v, cycleguard.New()), nil },
	})
	// A tool output that wraps itself ({type: "json", value: <itself>}) holds no interrupt.
	wrap := func(v any) any { return map[string]any{"type": "json", "value": v} }
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.readInterruptValue",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{readInterruptValue(v, ContinuationSecurityOptions{}), readInterruptValue(wrap(v), ContinuationSecurityOptions{})}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "codemode.readInterruptValuePath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return readInterruptValuePath(wrap(wrap(v)), ContinuationSecurityOptions{}, cycleguard.New()), nil
		},
	})
}

// selfPointer is a pointer type that points to itself (type P *P).
type selfPointer *selfPointer

// TestSelfReferencingPointerLoops: a loop that follows a caller's pointer chain
// without a bound (ruling 4 of R110_CARRYIN: 1000 dereferences). Not a walker
// (no recursion), so the walker lint does not list it.
func TestSelfReferencingPointerLoops(t *testing.T) {
	var p selfPointer
	p = &p
	t.Run("interruptResultParts", func(t *testing.T) {
		kindsmatrix.KnownDefectHang(t, "TH-H1-3", func() { _, _ = interruptResultParts(p, "content") })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"codemode.arrayType":              kindsmatrix.ReferenceCommit,
	"codemode.sampleFromSchemaInner":  kindsmatrix.ReferenceCommit,
	"codemode.jsCompatibleValue":      kindsmatrix.ReferenceCommit,
	"codemode.jsOrderedExample":       kindsmatrix.ReferenceCommit,
	"codemode.jsOrderedExamplePath":   "none: Path variant added in round 105 (jsOrderedExample is the reference)",
	"codemode.readInterruptValue":     kindsmatrix.ReferenceCommit,
	"codemode.readInterruptValuePath": "none: Path variant added in round 105 (readInterruptValue is the reference)",
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// pkg/codemode has no clone or copy function in clones.tsv.
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, nil)
}
