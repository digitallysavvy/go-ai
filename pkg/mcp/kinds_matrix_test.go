package mcp

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/mcp: every walker entry of walkers.tsv ("mcp.<name>")
// over every adversarial value kind, in a child process (see kindsmatrix). The
// header-binding walker takes the kind as the input schema (the kind itself
// when it is a map, otherwise a schema that holds it as a property).

func asSchema(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"type": "object", "properties": map[string]any{"p": v}}
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "mcp.GetMCPToolHeaderBindings",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return GetMCPToolHeaderBindings(v) },
	})
	// the recursive closure: the kind below a property
	adversarial.Register(adversarial.Entry{
		Name:    "mcp.GetMCPToolHeaderBindings.visit",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return GetMCPToolHeaderBindings(map[string]any{
				"type":       "object",
				"properties": map[string]any{"a": map[string]any{"type": "string", "x-mcp-header": "X-A"}, "b": asSchema(v)},
			})
		},
	})
	adversarial.Register(adversarial.Entry{
		Name: "mcp.rejectUnsafeJSONWalk",
		// decoded JSON only: maps and slices that hold themselves end at the
		// depth limit with an error; pointers, structs and marshalers are
		// not JSON values and are not walked
		OnCycle: adversarial.CycleTerminates,
		Check:   kindsmatrix.ErrorOnGroups(adversarial.GroupMap, adversarial.GroupSlice),
		Call: func(v any) (any, error) {
			fields := 0
			err := rejectUnsafeJSONWalk(v, 1, defaultJSONMaxDepth, defaultJSONMaxFields, &fields, true)
			// the field count at the point of an error depends on map iteration order
			if err != nil {
				return nil, err
			}
			return fields, nil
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
	t.Run("genericMCPContentBlocks", func(t *testing.T) {
		kindsmatrix.KnownDefectHang(t, "TH-H1-3", func() { _, _ = genericMCPContentBlocks(p) })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

// kindsDiffs lists acyclic kinds whose outcome differs from the 4f4eb4625 golden on purpose.
var kindsDiffs = kindsmatrix.Diffs{}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Matrix(t, kindsDiffs) }

// Every clone / copy function of the package (clones.tsv rows pkg/mcp.*):
// changing the copy never changes the original. copyMap and copyRawFields copy
// one level (copyRawFields also the bytes); cloneJSONMap is a JSON round trip.
func TestCloneNoAliasing(t *testing.T) {
	t.Run("cloneJSONMap", func(t *testing.T) {
		// Past the safe-JSON depth limit the JSON round trip fails and
		// cloneJSONMap returns the source map itself (documented fallback).
		beyondDepth := "returns its source past the safe-JSON depth limit (fallback by design)"
		kindsmatrix.AliasCheck(t, "mcp.cloneJSONMap", func(v any) any { return cloneJSONMap(asSchema(v)) }, nil, map[string]string{
			"deep-chain-map-10k": beyondDepth, "deep-chain-map-20k": beyondDepth, "deep-chain-ptr-10k": beyondDepth, "deep-chain-slice-10k": beyondDepth,
		})
	})
	t.Run("copyMap", func(t *testing.T) {
		kindsmatrix.AliasCheckShallow(t, "mcp.copyMap", func() any { return map[string]any{"a": 1.0, "b": map[string]any{"c": 1.0}} }, func(v any) any { return copyMap(v.(map[string]any)) })
	})
	t.Run("copyRawFields", func(t *testing.T) {
		kindsmatrix.AliasCheck(t, "mcp.copyRawFields", func(v any) any {
			return copyRawFields(map[string]json.RawMessage{"a": json.RawMessage(`{"x":1}`), "b": json.RawMessage(`[1,2]`)})
		}, nil, nil)
	})
}
