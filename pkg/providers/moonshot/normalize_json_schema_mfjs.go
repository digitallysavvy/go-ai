package moonshot

import (
	"fmt"
	"math"
	"reflect"
	"regexp"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// mfjsArrayKeys are schema keywords holding an array of subschemas.
var mfjsArrayKeys = []string{"allOf", "anyOf", "oneOf", "prefixItems"}

// mfjsMapKeys are schema keywords holding a map of subschemas.
var mfjsMapKeys = []string{"properties", "patternProperties", "$defs", "dependentSchemas"}

// mfjsSingleKeys are schema keywords holding a single subschema (or boolean).
var mfjsSingleKeys = []string{"additionalProperties", "propertyNames", "items", "contains", "not", "if", "then", "else"}

const mfjsRootError = `tool and response schemas must be a JSON Schema object with type "object" for moonshotai (MFJS)`

// NormalizeJSONSchemaForMFJS normalizes a JSON Schema to the subset Moonshot's
// MFJS validator accepts: an `object` root is required, tuple `items` become
// `prefixItems`, and a `type` keyword next to `anyOf` moves into each branch below the root. A root
// union of objects (anyOf/oneOf of object schemas, no root type) is sent with
// type "object".
// Everything else passes through unchanged. Mirrors TS
// normalizeJsonSchemaForMFJS exactly. A map schema gives a map; an ordered
// schema object (from the schema's JSON text) gives an ordered object whose
// keys are where the TS object spread and assignments put them.
//
// A schema that contains itself (a Go map or slice holding itself) is an
// error, not a walk until the stack overflows.
func NormalizeJSONSchemaForMFJS(schema interface{}) (interface{}, error) {
	if err := cycleguard.Check(schema); err != nil {
		return nil, fmt.Errorf("JSON schema: %w", err)
	}
	_, isMap := schema.(map[string]interface{})
	// The first copy is a probe: past mfjsProbeNodes the repeats are counted
	// (linear), so a shared ladder never builds more than the probe's nodes.
	budget := min(mfjsMaxNodes, mfjsProbeNodes)
	ordered := mfjsOrdered(schema, &budget)
	if budget < 0 {
		// Past the budget only a schema that repeats shared subschemas
		// fails; a large plain schema is copied in full.
		if mfjsRepeats(schema, mfjsMaxNodes) > mfjsMaxNodes {
			return nil, fmt.Errorf("JSON schema repeats shared subschemas more than %d times counting every path", mfjsMaxNodes)
		}
		budget = math.MaxInt
		ordered = mfjsOrdered(schema, &budget)
	}
	out, err := normalizeMFJSDefinition(ordered, true)
	if err != nil {
		return nil, err
	}
	if isMap {
		return mfjsPlain(out), nil
	}
	return out, nil
}

// mfjsMaxNodes bounds the repeated nodes of the copy of one schema (the copy
// is counted first; only past this size are the repeats counted). A schema that
// shares a subschema by many paths (a Go caller can build one) copies it once
// per path: 2^k nodes, which the three passes of the normalization turn into
// gigabytes. Past the bound the call fails closed with an error.
var mfjsMaxNodes = 1 << 22

// mfjsProbeNodes is the node count after which the copy stops to count the
// repeats of the schema before it goes on (a plain schema is then copied in
// full).
const mfjsProbeNodes = 1 << 16

// mfjsOrdered deep-copies a schema into ordered objects: a map's keys are
// sorted (its JSON order), an ordered object keeps its order. Other values
// are kept as they are.
func mfjsOrdered(v interface{}, budget *int) interface{} {
	if *budget--; *budget < 0 {
		return v // over budget: the caller reports it (the copy is abandoned)
	}
	switch x := v.(type) {
	case map[string]interface{}:
		if x == nil {
			return v
		}
		o := jsonorder.FromMap(x)
		for _, k := range o.Keys() {
			child, _ := o.Get(k)
			o.Set(k, mfjsOrdered(child, budget))
		}
		return o
	case *jsonorder.Object:
		if x == nil {
			return v
		}
		o := jsonorder.New()
		for _, k := range x.Keys() {
			child, _ := x.Get(k)
			o.Set(k, mfjsOrdered(child, budget))
		}
		return o
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = mfjsOrdered(e, budget)
		}
		return out
	}
	return v
}

// mfjsRepeats returns how many nodes the copy of mfjsOrdered repeats because
// a map, slice or ordered object is reached by more than one path, saturated
// at limit+1, in time linear in the distinct containers (0 for a tree). The
// schema has passed cycleguard.Check, so the walk ends.
func mfjsRepeats(v interface{}, limit int) int {
	type key struct {
		ptr uintptr
		n   int
		obj bool
	}
	sizes := map[key]int{}
	repeats := 0
	sat := func(a, b int) int {
		if a > math.MaxInt/2-b {
			return math.MaxInt / 2
		}
		return a + b
	}
	var walk func(v interface{}) int
	walk = func(v interface{}) int {
		if repeats > limit {
			return 1
		}
		var k key
		switch x := v.(type) {
		case map[string]interface{}:
			if len(x) == 0 {
				return 1
			}
			k = key{ptr: reflect.ValueOf(x).Pointer(), n: len(x)}
		case *jsonorder.Object:
			if x == nil || x.Len() == 0 {
				return 1
			}
			k = key{ptr: reflect.ValueOf(x).Pointer(), n: x.Len(), obj: true}
		case []interface{}:
			if len(x) == 0 {
				return 1
			}
			k = key{ptr: reflect.ValueOf(x).Pointer(), n: len(x)}
		default:
			return 1
		}
		if n, ok := sizes[k]; ok {
			repeats = sat(repeats, n)
			return n
		}
		n := 1
		switch x := v.(type) {
		case map[string]interface{}:
			for _, child := range x {
				n = sat(n, walk(child))
			}
		case *jsonorder.Object:
			for _, key := range x.Keys() {
				child, _ := x.Get(key)
				n = sat(n, walk(child))
			}
		case []interface{}:
			for _, e := range x {
				n = sat(n, walk(e))
			}
		}
		sizes[k] = n
		return n
	}
	walk(v)
	if repeats > limit {
		return limit + 1
	}
	return repeats
}

// mfjsPlain turns the ordered objects of mfjsOrdered back into maps.
func mfjsPlain(v interface{}) interface{} {
	switch x := v.(type) {
	case *jsonorder.Object:
		m := make(map[string]interface{}, x.Len())
		for _, k := range x.Keys() {
			child, _ := x.Get(k)
			m[k] = mfjsPlain(child)
		}
		return m
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = mfjsPlain(e)
		}
		return out
	}
	return v
}

// normalizeMFJSDefinition is TS normalizeDefinition over a tree from
// mfjsOrdered (owned by the caller, so it is changed in place).
func normalizeMFJSDefinition(definition interface{}, isRoot bool) (interface{}, error) {
	result, ok := definition.(*jsonorder.Object)
	if !ok || result == nil {
		if isRoot {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: mfjsRootError,
			}
		}
		return definition, nil
	}

	// A root union of objects (Zod z.union / discriminatedUnion of objects) is
	// an object; MFJS only needs the root to say so ({ type: 'object', ...definition }).
	if _, hasType := result.Get("type"); isRoot && !hasType && isMFJSObjectUnion(result) {
		result = result.WithLead("type", "object")
	}

	if isRoot {
		if t, _ := result.Get("type"); t != "object" {
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: mfjsRootError,
			}
		}
	}

	// Existing prefixItems stay first (they are positional); a tuple `items`
	// array is appended after them and converted to prefixItems. Children
	// are normalized once, in the traversal below (TS c480f3f726).
	items, _ := result.Get("items")
	if tuple, ok := items.([]interface{}); ok {
		var prefix []interface{}
		if existing, ok := mfjsGet(result, "prefixItems").([]interface{}); ok {
			prefix = append(prefix, existing...)
		}
		prefix = append(prefix, tuple...)
		if prefix == nil {
			prefix = []interface{}{}
		}
		result.Set("prefixItems", prefix)
		result.Delete("items")
	}

	// MFJS requires type to live inside anyOf items, except at the root, which
	// must keep type "object" (moving it leaves a typeless root that 400s).
	if parentType, ok := mfjsGet(result, "type").(string); ok && !isRoot {
		if anyOf, ok := mfjsGet(result, "anyOf").([]interface{}); ok {
			result.Delete("type")
			newAnyOf := make([]interface{}, len(anyOf))
			for i, branch := range anyOf {
				// TS: isRecord(branch) && branch.type == null ? { type: parentType, ...branch } : branch
				if b, ok := branch.(*jsonorder.Object); ok && b != nil && mfjsGet(b, "type") == nil {
					newAnyOf[i] = b.WithLead("type", parentType)
					continue
				}
				newAnyOf[i] = branch
			}
			result.Set("anyOf", newAnyOf)
		}
	}

	for _, key := range mfjsArrayKeys {
		arr, ok := mfjsGet(result, key).([]interface{})
		if !ok {
			continue
		}
		newArr := make([]interface{}, len(arr))
		for i, item := range arr {
			normalized, err := normalizeMFJSDefinition(item, false)
			if err != nil {
				return nil, err
			}
			newArr[i] = normalized
		}
		result.Set(key, newArr)
	}

	for _, key := range mfjsMapKeys {
		m, ok := mfjsGet(result, key).(*jsonorder.Object)
		if !ok || m == nil {
			continue
		}
		for _, k := range m.Keys() {
			child, _ := m.Get(k)
			normalized, err := normalizeMFJSDefinition(child, false)
			if err != nil {
				return nil, err
			}
			m.Set(k, normalized)
		}
	}

	for _, key := range mfjsSingleKeys {
		// Booleans pass through unchanged (normalizeDefinition returns the
		// value as-is for non-object, non-root definitions).
		if m, ok := mfjsGet(result, key).(*jsonorder.Object); ok && m != nil {
			normalized, err := normalizeMFJSDefinition(m, false)
			if err != nil {
				return nil, err
			}
			result.Set(key, normalized)
		}
	}

	return result, nil
}

func mfjsGet(o *jsonorder.Object, key string) interface{} {
	v, _ := o.Get(key)
	return v
}

// isMFJSObjectUnion reports whether every anyOf/oneOf on the root is a
// non-empty union of object schemas. Local $refs (#/$defs/X, #/definitions/X)
// are resolved one hop. A nullable branch (type: ["object", "null"]) is not an
// object, so such unions keep failing the root check.
func isMFJSObjectUnion(def *jsonorder.Object) bool {
	found := false
	for _, key := range []string{"anyOf", "oneOf"} {
		value, exists := def.Get(key)
		if !exists {
			continue
		}
		found = true
		branches, ok := value.([]interface{})
		if !ok || len(branches) == 0 {
			return false
		}
		for _, branch := range branches {
			if !isMFJSObjectSchema(branch, def) {
				return false
			}
		}
	}
	return found
}

func isMFJSObjectSchema(branch interface{}, root *jsonorder.Object) bool {
	resolved, ok := resolveMFJSLocalRef(branch, root).(*jsonorder.Object)
	if !ok || resolved == nil {
		return false
	}
	t, hasType := resolved.Get("type")
	if hasType {
		return t == "object"
	}
	_, isObj := mfjsGet(resolved, "properties").(*jsonorder.Object)
	return isObj
}

var mfjsLocalRef = regexp.MustCompile(`^#/(\$defs|definitions)/([^/]+)$`)

func resolveMFJSLocalRef(branch interface{}, root *jsonorder.Object) interface{} {
	b, ok := branch.(*jsonorder.Object)
	if !ok || b == nil {
		return branch
	}
	ref, ok := mfjsGet(b, "$ref").(string)
	if !ok {
		return branch
	}
	m := mfjsLocalRef.FindStringSubmatch(ref)
	if m == nil {
		return branch
	}
	if defs, ok := mfjsGet(root, m[1]).(*jsonorder.Object); ok && defs != nil {
		return mfjsGet(defs, m[2])
	}
	return branch
}
