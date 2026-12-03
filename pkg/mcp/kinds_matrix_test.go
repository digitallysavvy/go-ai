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
		Check:   kindsmatrix.ErrorOnCycleIn("", adversarial.GroupMap, adversarial.GroupSlice),
		Call: func(v any) (any, error) {
			fields := 0
			err := rejectUnsafeJSONWalk(v, 1, defaultJSONMaxDepth, defaultJSONMaxFields, &fields, true, newUnsafeJSONMemo())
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
		kindsmatrix.MustReturn(t, "TH-H1-3", func() { _, _ = genericMCPContentBlocks(p) })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"mcp.GetMCPToolHeaderBindings":       kindsmatrix.ReferenceCommit,
	"mcp.GetMCPToolHeaderBindings.visit": kindsmatrix.ReferenceCommit,
	"mcp.rejectUnsafeJSONWalk":           kindsmatrix.ReferenceCommit,
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// Every clone / copy function of the package (clones.tsv rows pkg/mcp.*).
func TestCloneNoAliasing(t *testing.T) {
	jsonMaps := func() map[string]any {
		all := kindsmatrix.AnyFixtures()
		return map[string]any{"map-nested": all["map-nested"], "empty-containers": all["empty-containers"]}
	}
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		// a JSON round trip: numbers and containers come back in decoded form
		{Row: "pkg/mcp.cloneJSONMap", Fixtures: jsonMaps, Normalizes: true, Copy: func(v any) any { return cloneJSONMap(v.(map[string]any)) }},
		{Row: "pkg/mcp.copyMap", Fixtures: kindsmatrix.MapAnyFixtures, Depth: 1, Copy: func(v any) any { return copyMap(v.(map[string]any)) }},
		{Row: "pkg/mcp.copyRawFields", Fixtures: func() map[string]any {
			return map[string]any{"raw": map[string]json.RawMessage{"a": json.RawMessage(`{"x":1}`), "b": json.RawMessage(`[1,2]`)}}
		}, Copy: func(v any) any { return copyRawFields(v.(map[string]json.RawMessage)) }},
	})
}
