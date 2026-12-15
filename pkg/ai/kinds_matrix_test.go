package ai

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// W4 kind matrix of pkg/ai: every walker entry of walkers.tsv ("ai.<name>")
// over every adversarial value kind, in a child process (see kindsmatrix).
// A function that takes a map receives the kind itself when it is a map and
// {"v": kind} otherwise, so every kind reaches it.

// asMap gives a map input for a function that only takes maps.
func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"v": v}
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "ai.canonicalJSON",
		OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) {
			b, err := canonicalJSON(v)
			return string(b), err
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.hashFingerprintCanonical",
		OnCycle: adversarial.CycleError,
		Call:    func(v any) (any, error) { return hashFingerprintCanonical(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.writeCanonicalJSON",
		OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) {
			var buf bytes.Buffer
			err := writeCanonicalJSON(&buf, v, cycleguard.New(), newCanonicalBudget())
			return buf.String(), err
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.writeFingerprintCanonical",
		OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) {
			var buf bytes.Buffer
			err := writeFingerprintCanonical(&buf, v, cycleguard.New(), newCanonicalBudget())
			return buf.String(), err
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneApprovalJSON",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneApprovalJSON(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneApprovalElem",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			elems := []any{v}
			out := cloneApprovalElem(reflect.ValueOf(elems).Index(0), reflect.TypeOf(elems).Elem(), newCloneCtx())
			return out.Interface(), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneSchemaMap",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneSchemaMap(asMap(v)), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneSchemaMapPath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{cloneSchemaMapPath(asMap(v), newCloneCtx()), cloneSchemaValue(v, newCloneCtx())}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneUIMessageChunk",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneUIMessageChunk(UIMessageChunk(asMap(v))), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneUIMessageChunkPath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{cloneUIMessageChunkPath(UIMessageChunk(asMap(v)), newCloneCtx()), cloneUIValuePath(v, newCloneCtx())}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.cloneUIValue",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneUIValue(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.mergeUIMaps",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return []any{mergeUIMaps(map[string]any{"k": v}, map[string]any{"k": v}), mergeUIMaps(asMap(v), asMap(v))}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.mergeUIMapsPath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return mergeUIMapsPath(map[string]any{"k": v}, map[string]any{"k": map[string]any{"x": v}}, newCloneCtx()), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.serializableDecisionJSON",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return serializableDecisionJSON(v, map[decisionJSONRef]bool{}), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.uiMessagesToJSONValue",
		OnCycle: adversarial.CycleError,
		Call:    func(v any) (any, error) { return uiMessagesToJSONValue(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.uiValueHasNonFinite",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return uiValueHasNonFinite(reflect.ValueOf(v), 0, cycleguard.New()), nil
		},
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"ai.canonicalJSON":             kindsmatrix.ReferenceCommit,
	"ai.hashFingerprintCanonical":  kindsmatrix.ReferenceCommit,
	"ai.writeCanonicalJSON":        kindsmatrix.ReferenceCommit,
	"ai.writeFingerprintCanonical": kindsmatrix.ReferenceCommit,
	"ai.cloneApprovalJSON":         kindsmatrix.ReferenceCommit,
	"ai.cloneApprovalElem":         kindsmatrix.ReferenceCommit,
	"ai.cloneSchemaMap":            kindsmatrix.ReferenceCommit,
	"ai.cloneSchemaMapPath":        "none: Path variant added in round 105 (cloneSchemaMap is the reference)",
	"ai.cloneUIMessageChunk":       kindsmatrix.ReferenceCommit,
	"ai.cloneUIMessageChunkPath":   "none: Path variant added in round 105 (cloneUIMessageChunk is the reference)",
	"ai.cloneUIValue":              kindsmatrix.ReferenceCommit,
	"ai.mergeUIMaps":               kindsmatrix.ReferenceCommit,
	"ai.mergeUIMapsPath":           "none: Path variant added in round 105 (mergeUIMaps is the reference)",
	"ai.serializableDecisionJSON":  kindsmatrix.ReferenceCommit,
	"ai.uiMessagesToJSONValue":     kindsmatrix.ReferenceCommit,
	"ai.uiValueHasNonFinite":       kindsmatrix.ReferenceCommit,
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// Every clone / copy function of the package (clones.tsv rows pkg/ai.*).
func TestCloneNoAliasing(t *testing.T) {
	// maps and slices of any element type are copied, everything else is returned as it is
	approval := func() map[string]any {
		all := kindsmatrix.AnyFixtures()
		out := map[string]any{}
		for _, n := range []string{"map-nested", "map-with-slices", "map-string-string", "map-string-strings", "slice-of-maps", "bytes", "bytes-in-map", "empty-containers"} {
			out[n] = all[n]
		}
		return out
	}
	// JSON-shaped values: map[string]any and []any
	jsonShaped := func() map[string]any {
		all := kindsmatrix.AnyFixtures()
		return map[string]any{"map-nested": all["map-nested"], "slice-of-maps": all["slice-of-maps"], "empty-containers": all["empty-containers"]}
	}
	jsonMaps := func() map[string]any {
		all := kindsmatrix.AnyFixtures()
		return map[string]any{"map-nested": all["map-nested"], "empty-containers": all["empty-containers"]}
	}
	asMapArg := func(f func(map[string]any) map[string]any) func(any) any {
		return func(v any) any { return f(v.(map[string]any)) }
	}
	messages := func() map[string]any {
		return map[string]any{"messages": []types.Message{
			{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "a"}}, ProviderOptions: map[string]any{"k": "v"}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "b"}}},
		}}
	}
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		{Row: "pkg/ai.cloneApprovalJSON", Fixtures: approval, Copy: func(v any) any { return cloneApprovalJSON(v) }},
		{Row: "pkg/ai.cloneApprovalJSONPath", Fixtures: approval, Copy: func(v any) any { return cloneApprovalJSONPath(v, newCloneCtx()) }},
		{Row: "pkg/ai.cloneApprovalArguments", Fixtures: kindsmatrix.MapAnyFixtures, Copy: asMapArg(cloneApprovalArguments), Skip: map[string]string{
			"map-ptr-value": "a pointer value is returned as it is (documented: only maps and slices are copied)",
		}},
		{Row: "pkg/ai.cloneApprovalElem", Fixtures: approval, Copy: func(v any) any {
			elems := []any{v}
			return cloneApprovalElem(reflect.ValueOf(elems).Index(0), reflect.TypeOf(elems).Elem(), newCloneCtx()).Interface()
		}},
		{Row: "pkg/ai.cloneSchemaMap", Fixtures: jsonMaps, Copy: asMapArg(cloneSchemaMap)},
		{Row: "pkg/ai.cloneSchemaMapPath", Fixtures: jsonMaps, Copy: func(v any) any { return cloneSchemaMapPath(v.(map[string]any), newCloneCtx()) }},
		{Row: "pkg/ai.cloneSchemaValue", Fixtures: jsonShaped, Copy: func(v any) any { return cloneSchemaValue(v, newCloneCtx()) }},
		{Row: "pkg/ai.cloneUIMessageChunk", Normalizes: true, Fixtures: jsonMaps, Copy: func(v any) any { return cloneUIMessageChunk(UIMessageChunk(v.(map[string]any))) }},
		{Row: "pkg/ai.cloneUIMessageChunkPath", Normalizes: true, Fixtures: jsonMaps, Copy: func(v any) any {
			return cloneUIMessageChunkPath(UIMessageChunk(v.(map[string]any)), newCloneCtx())
		}},
		{Row: "pkg/ai.cloneUIValue", Normalizes: true, Fixtures: jsonShaped, Copy: func(v any) any { return cloneUIValue(v) }},
		{Row: "pkg/ai.cloneUIValuePath", Normalizes: true, Fixtures: jsonShaped, Copy: func(v any) any { return cloneUIValuePath(v, newCloneCtx()) }},
		// one-level copies by design: the slice / map header is copied, the values are shared on purpose
		{Row: "pkg/ai.cloneInstructionMessages", Fixtures: messages, Depth: 1, Copy: func(v any) any {
			return cloneInstructionMessages(v.([]types.Message))
		}},
		{Row: "pkg/ai.cloneStepMessages", Fixtures: messages, Depth: 1, Copy: func(v any) any {
			return cloneStepMessages(v.([]types.Message))
		}},
		// deep copies (TS cloneModelMessages): every nested map, slice and byte slice is a new one
		{Row: "pkg/ai.CloneModelMessages", Fixtures: messages, Copy: func(v any) any { return CloneModelMessages(v.([]types.Message)) }},
		{Row: "pkg/ai.cloneModelStruct", Fixtures: messages, Copy: func(v any) any {
			in := v.([]types.Message)
			out := make([]types.Message, len(in))
			for i := range in {
				out[i] = cloneModelStruct(reflect.ValueOf(in[i]), newCloneCtx()).Interface().(types.Message)
			}
			return out
		}},
		{Row: "pkg/ai.cloneModelValue", Fixtures: messages, Copy: func(v any) any {
			return cloneModelValue(reflect.ValueOf(v.([]types.Message)), newCloneCtx()).Interface()
		}},
		{Row: "pkg/ai.cloneStringAnyMap", Fixtures: kindsmatrix.MapAnyFixtures, Depth: 1, Copy: asMapArg(cloneStringAnyMap)},
	})
	// the cyclic shape: a value that contains itself becomes a copy that contains
	// the copy, never a reference into the caller's value
	t.Run("cyclic", TestCloneCyclicNeverPointsIntoTheCaller)
	t.Run("cyclic messages", TestCloneModelMessagesCyclicShapes)
}
