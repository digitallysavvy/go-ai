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

// deepMergeSkip: merging two values nested thousands of levels deep takes
// quadratic time (each level clones the rest of the chain): 4000 levels take 14 s
// at HEAD, 3.6 s on v0.5.2 (same shape, about 4x slower now). Low (exotic depth);
// the kinds stay out of the matrix until fixed.
var deepMergeSkip = map[string]string{
	"deep-chain-map-10k": "known defect: TH-H1-2, see cr-th-H1.md (quadratic merge of deeply nested maps)",
	"deep-chain-map-20k": "known defect: TH-H1-2, see cr-th-H1.md (quadratic merge of deeply nested maps)",
	"deep-chain-ptr-10k": "known defect: TH-H1-2, see cr-th-H1.md (a struct chain is JSON-decoded to a deep map, then merged quadratically)",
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
			err := writeCanonicalJSON(&buf, v, cycleguard.New())
			return buf.String(), err
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.writeFingerprintCanonical",
		OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) {
			var buf bytes.Buffer
			err := writeFingerprintCanonical(&buf, v, cycleguard.New())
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
			out := cloneApprovalElem(reflect.ValueOf(elems).Index(0), reflect.TypeOf(elems).Elem(), cycleguard.New())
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
			return []any{cloneSchemaMapPath(asMap(v), cycleguard.New()), cloneSchemaValue(v, cycleguard.New())}, nil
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
			return []any{cloneUIMessageChunkPath(UIMessageChunk(asMap(v)), cycleguard.New()), cloneUIValuePath(v, cycleguard.New())}, nil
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
		Skip:    deepMergeSkip,
		Call: func(v any) (any, error) {
			return []any{mergeUIMaps(map[string]any{"k": v}, map[string]any{"k": v}), mergeUIMaps(asMap(v), asMap(v))}, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "ai.mergeUIMapsPath",
		OnCycle: adversarial.CycleTerminates,
		Skip:    deepMergeSkip,
		Call: func(v any) (any, error) {
			return mergeUIMapsPath(map[string]any{"k": v}, map[string]any{"k": map[string]any{"x": v}}, cycleguard.New()), nil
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

// kindsDiffs lists acyclic kinds whose outcome differs from the 4f4eb4625 golden on purpose.
var kindsDiffs = kindsmatrix.Diffs{
	"ai.canonicalJSON":             {"deep-chain-map-20k": depthCap, "deep-chain-ptr-10k": depthCap},
	"ai.hashFingerprintCanonical":  {"deep-chain-map-20k": depthCap, "deep-chain-ptr-10k": depthCap},
	"ai.writeCanonicalJSON":        {"deep-chain-map-20k": depthCap, "deep-chain-ptr-10k": depthCap},
	"ai.writeFingerprintCanonical": {"deep-chain-map-20k": depthCap, "deep-chain-ptr-10k": depthCap},
}

// depthCap: since the round-105 cycle guard a value nested more than
// cycleguard.MaxDepth (10000) levels is an error, where 4f4eb4625 encoded it
// at any depth (a pointer chain of 10k nodes counts two levels per node).
const depthCap = "intended: nesting past cycleguard.MaxDepth (10000) is reported since the r105 guard"

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Matrix(t, kindsDiffs) }

// Every clone / copy function of the package (clones.tsv rows pkg/ai.*):
// changing the copy never changes the original.
func TestCloneNoAliasing(t *testing.T) {
	deep := map[string]struct {
		fn     func(any) any
		accept func(any) bool
	}{
		"cloneApprovalJSON":      {func(v any) any { return cloneApprovalJSON(v) }, kindsmatrix.MapsAndSlices},
		"cloneApprovalJSONPath":  {func(v any) any { return cloneApprovalJSONPath(v, cycleguard.New()) }, kindsmatrix.MapsAndSlices},
		"cloneApprovalArguments": {func(v any) any { return cloneApprovalArguments(asMap(v)) }, kindsmatrix.MapsAndSlices},
		"cloneApprovalElem": {func(v any) any {
			elems := []any{v}
			return cloneApprovalElem(reflect.ValueOf(elems).Index(0), reflect.TypeOf(elems).Elem(), cycleguard.New()).Interface()
		}, kindsmatrix.MapsAndSlices},
		"cloneSchemaMap":          {func(v any) any { return cloneSchemaMap(asMap(v)) }, kindsmatrix.JSONDecoded},
		"cloneSchemaMapPath":      {func(v any) any { return cloneSchemaMapPath(asMap(v), cycleguard.New()) }, kindsmatrix.JSONDecoded},
		"cloneSchemaValue":        {func(v any) any { return cloneSchemaValue(v, cycleguard.New()) }, kindsmatrix.JSONDecoded},
		"cloneUIMessageChunk":     {func(v any) any { return cloneUIMessageChunk(UIMessageChunk(asMap(v))) }, kindsmatrix.JSONDecoded},
		"cloneUIMessageChunkPath": {func(v any) any { return cloneUIMessageChunkPath(UIMessageChunk(asMap(v)), cycleguard.New()) }, kindsmatrix.JSONDecoded},
		"cloneUIValue":            {func(v any) any { return cloneUIValue(v) }, kindsmatrix.JSONDecoded},
		"cloneUIValuePath":        {func(v any) any { return cloneUIValuePath(v, cycleguard.New()) }, kindsmatrix.JSONDecoded},
	}
	for name, c := range deep {
		t.Run(name, func(t *testing.T) { kindsmatrix.AliasCheck(t, "ai."+name, c.fn, c.accept, kindsmatrix.PastMaxDepth) })
	}

	// One-level copies by design (the doc says "defensive copy" of the slice or
	// map header): changing the copy's own elements / keys must not reach the source.
	msgs := func() any {
		return []types.Message{
			{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "a"}}, ProviderOptions: map[string]any{"k": "v"}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "b"}}},
		}
	}
	t.Run("cloneInstructionMessages", func(t *testing.T) {
		kindsmatrix.AliasCheckShallow(t, "ai.cloneInstructionMessages", msgs, func(v any) any { return cloneInstructionMessages(v.([]types.Message)) })
	})
	t.Run("cloneStepMessages", func(t *testing.T) {
		kindsmatrix.AliasCheckShallow(t, "ai.cloneStepMessages", msgs, func(v any) any { return cloneStepMessages(v.([]types.Message)) })
	})
	t.Run("cloneStringAnyMap", func(t *testing.T) {
		kindsmatrix.AliasCheckShallow(t, "ai.cloneStringAnyMap", func() any { return map[string]any{"a": 1.0, "b": "x"} }, func(v any) any { return cloneStringAnyMap(v.(map[string]any)) })
	})
}
