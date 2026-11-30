package schema

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/schema: every walker entry point (rows of
// pkg/internal/registrylint/walkers.tsv whose entry is "schema.<name>") over
// every adversarial value kind, in a child process. See kindsmatrix for the
// golden and clone checks. The schema wrapper kinds of schemakinds cannot be
// used here (that package imports pkg/schema); the entries below take the kind
// both as the value and as the schema (a map kind), which reaches the same
// $ref / properties / items walkers with a cyclic schema.

// matrixSchema is a schema that exercises every keyword family the validator
// walks (properties, items, anyOf, enum, uniqueItems, $ref, additionalProperties).
func matrixSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "default": "x"},
			"tags": map[string]any{"type": "array", "uniqueItems": true, "items": map[string]any{"type": "string"}},
			"kind": map[string]any{"enum": []any{"a", "b"}},
			"item": map[string]any{"$ref": "#/$defs/item"},
			"any":  map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "object"}}},
		},
		"additionalProperties": map[string]any{"type": []any{"object", "string", "array", "number", "boolean", "null"}},
		"$defs":                map[string]any{"item": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer", "default": 1}}}},
	}
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "schema.ApplyDefaults",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			out := map[string]any{"value": ApplyDefaults(v, NewSimpleJSONSchema(matrixSchema()))}
			if m, ok := v.(map[string]any); ok {
				// the kind as the schema (a cyclic schema must end too)
				out["asSchema"] = ApplyDefaults(map[string]any{"name": "n"}, NewSimpleJSONSchema(m))
			}
			return out, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "schema.Validate",
		OnCycle: adversarial.CycleTerminates,
		Skip: map[string]string{
			"cyclic-schema-anyof":   "known defect: TH-H1-1, see cr-th-H1.md (a schema whose anyOf holds itself: validation does not end; same on v0.5.2)",
			"km-cyclic-enum-schema": "known defect: TH-H1-6, see cr-th-H1.md (a schema whose enum member holds itself: fatal stack overflow; same on v0.5.2)",
		},
		Call: func(v any) (any, error) {
			out := map[string]any{"value": errText(NewJSONSchema(matrixSchema()).Validate(v))}
			if m, ok := v.(map[string]any); ok {
				out["asSchema"] = errText(NewJSONSchema(m).Validate(map[string]any{"name": "n", "tags": []any{"a", "a"}}))
			}
			return out, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "schema.canonicalUniqueItemsKey",
		OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) {
			return canonicalUniqueItemsKey(v)
		},
	})
	adversarial.Register(adversarial.Entry{
		Name: "schema.normalizeForCanonicalKey",
		// Maps and slices that hold themselves are an error here; a pointer,
		// struct or marshaler is a leaf for the normalizer and the
		// json.Marshal in canonicalUniqueItemsKey reports its cycle.
		OnCycle: adversarial.CycleTerminates,
		Check:   kindsmatrix.ErrorOnCycleIn("", adversarial.GroupMap, adversarial.GroupSlice),
		Call: func(v any) (any, error) {
			return normalizeForCanonicalKey(v, cycleguard.New())
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "schema.cloneJSONValue",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneJSONValue(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "schema.cloneJSONValuePath",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return cloneJSONValuePath(v, cycleguard.New()), nil },
	})
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// selfPointer is a pointer type that points to itself (type P *P).
type selfPointer *selfPointer

// TestSelfReferencingPointerTypes: derefType follows a caller's type through
// pointers without a bound (ruling 4 of R110_CARRYIN). Not a walker (no
// recursion). v0.5.2 returned.
func TestSelfReferencingPointerTypes(t *testing.T) {
	t.Run("NewStructSchema_selfPointer", func(t *testing.T) {
		kindsmatrix.KnownDefectHang(t, "TH-H1-4", func() { _ = NewStructSchema(reflect.TypeOf(selfPointer(nil))).JSONSchema() })
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

var references = map[string]string{
	"schema.ApplyDefaults":            kindsmatrix.ReferenceCommit,
	"schema.Validate":                 kindsmatrix.ReferenceCommit,
	"schema.canonicalUniqueItemsKey":  kindsmatrix.ReferenceCommit,
	"schema.normalizeForCanonicalKey": kindsmatrix.ReferenceCommit,
	"schema.cloneJSONValue":           kindsmatrix.ReferenceCommit,
	"schema.cloneJSONValuePath":       "none: Path variant added in round 105 (cloneJSONValue is the reference)",
}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }

// jsonFixtures are the values a JSON copier accepts (maps and slices of any).
func jsonFixtures() map[string]any {
	all := kindsmatrix.AnyFixtures()
	return map[string]any{"map-nested": all["map-nested"], "slice-of-maps": all["slice-of-maps"], "empty-containers": all["empty-containers"]}
}

// Every clone / copy function of the package (clones.tsv rows pkg/schema.*).
func TestCloneNoAliasing(t *testing.T) {
	kindsmatrix.CheckCopies(t, []kindsmatrix.Clone{
		{Row: "pkg/schema.cloneJSONValue", Fixtures: jsonFixtures, Copy: cloneJSONValue},
		{Row: "pkg/schema.cloneJSONValuePath", Fixtures: jsonFixtures, Copy: func(v any) any { return cloneJSONValuePath(v, cycleguard.New()) }},
	})
}
