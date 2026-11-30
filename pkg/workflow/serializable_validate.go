package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// collectActionableErrors reports the schema violations of value the way TS
// does for tools without their own validator: Ajv with allErrors, each error
// run through formatAjvError and joined by ", " (#22392). Errors come out in
// Ajv's evaluation order: the type check (up front, or after the type-less
// keywords when the schema has rules for that single type), then const, enum,
// not, anyOf, oneOf, allOf, if/then/else, then the number, string, array and
// object keyword groups; properties follow the schema's key order (hint is the
// ordered tree of the schema, or nil for sorted order). Keywords this walker
// does not know are left to the generic validator text.
//
// Why the walk ends (the invariant; r110wfv tests it directly):
//
//  1. The walk sees JSON: ajvInputView turns every Go value that is not a
//     generic JSON value (a struct, a typed map or slice, a pointer, a
//     json.Marshaler) into its encoding/json form first (each such subtree is
//     encoded once), leaves what does not encode (a func, a chan, NaN) as a
//     leaf, and reports a MarshalJSON / MarshalText that panics as an issue at
//     its path. The view shares the caller's generic maps and slices and is
//     never written to. The input has no reference
//     cycle (cycleguard.Check ran before this) and nests at most
//     cycleguard.MaxDepth levels, so the value tree is finite.
//  2. A step either moves to a child of the current value (a data edge: the
//     tree gets smaller) or stays on the same value (a "$ref", allOf, anyOf,
//     oneOf, not, if/then/else: a schema edge). A run of schema edges on one
//     value repeats a (schema node, value) pair or ends: w.active holds the
//     pairs on the current path, keyed by the schema's map identity and the
//     value's container identity (a map or slice: pointer, length, type; a
//     leaf has none, so a leaf pair is the schema alone: no value of any kind
//     is hashed). A repeated pair is a loop that adds no constraint and is
//     skipped.
//  3. Backstops that fail closed (one "too complex" issue, never a silent
//     accept): w.steps is capped at ajvBaseSteps + ajvStepsPerValue per value
//     of the input (a schema DAG that doubles at every level has no loop and
//     takes 2^n steps), and the hop depth at ajvMaxDepth (stack size).
//
// A "$ref" pointer into the document that does not resolve is an issue, as
// Ajv fails to compile such a schema (MissingRefError) and v0.5.2 rejected the
// input.
func collectActionableErrors(value interface{}, sch map[string]interface{}, hint interface{}, path string) []string {
	view, n, err := ajvInputView(value)
	if err != nil {
		var mp *ajvMarshalPanicError
		if errors.As(err, &mp) {
			return []string{mp.issue(path)}
		}
		if errors.Is(err, cycleguard.ErrTooDeep) {
			return []string{path + " must not be nested more than 10000 levels deep"}
		}
		return []string{path + " must not contain a reference cycle"}
	}
	w := &ajvWalker{root: sch, rootHint: hint, budget: ajvBaseSteps + ajvStepsPerValue*n}
	if d, ok := sch["$schema"].(string); ok && strings.TrimSuffix(d, "#") == "https://json-schema.org/draft/2020-12/schema" {
		w.draft2020 = true
	}
	out := w.errors(view, sch, hint, path, nil, 0)
	if w.missingRef != "" {
		out = append(out, fmt.Sprintf("can't resolve reference %s from id #", w.missingRef))
	}
	if w.exceeded {
		// The issues so far are a partial walk (an exponential schema DAG
		// repeats one issue thousands of times): report the backstop alone.
		return []string{path + " is too deeply nested or too complex to validate"}
	}
	return out
}

type ajvWalker struct {
	root      map[string]interface{}
	rootHint  interface{}
	draft2020 bool
	// active is the set of (schema, value) pairs being evaluated on the
	// current path. A pair that comes up again before it is done depends on
	// itself (a "$ref" loop that never consumes the value), which Ajv would
	// follow until the stack overflows: it adds nothing here. A depth cap
	// alone does not stop a loop with two branches (2^64 steps).
	active map[ajvKey]struct{}
	// steps counts schema applications; budget is the most one call may make.
	steps, budget int
	// exceeded is set when the step or depth backstop ended the walk.
	exceeded bool
	// missingRef is the first local "$ref" pointer that did not resolve.
	missingRef string
}

const (
	// ajvBaseSteps and ajvStepsPerValue bound the schema applications of one
	// call: an ordinary input uses a few per value.
	ajvBaseSteps     = 20000
	ajvStepsPerValue = 200
	// ajvMaxDepth bounds the hops (data and schema edges) of one path: 10000
	// levels of data with a few schema edges each, within the goroutine stack.
	ajvMaxDepth = 100000
)

// spend counts one schema application and reports whether the walk must stop.
func (w *ajvWalker) spend(depth int) bool {
	if w.exceeded {
		return true
	}
	w.steps++
	if w.steps > w.budget || depth > ajvMaxDepth {
		w.exceeded = true
	}
	return w.exceeded
}

// ajvInputView returns value as the generic JSON value Ajv would see, and the
// number of values in it. A subtree of generic maps, slices and scalars is
// shared, not copied; only a path down to a non-generic value is rebuilt. err
// is a cycleguard error: the defaulted input can hold a cycle the caller's
// input did not show (schema.ApplyDefaults reads the fields of a struct that a
// MarshalJSON method hides from cycleguard.Check), and this walk must not
// follow it.
func ajvInputView(value interface{}) (view interface{}, n int, err error) {
	st := &ajvViewState{path: cycleguard.New()}
	view, _, err = st.view(value)
	var mp *ajvMarshalPanicError
	if errors.As(err, &mp) {
		// Walk again recording the instance path (only now: it costs a
		// string per level); keep the first error if the second walk does
		// not end at a panic.
		again := &ajvViewState{path: cycleguard.New(), track: true}
		if _, _, err2 := again.view(value); errors.As(err2, &mp) {
			err = err2
		}
	}
	return view, st.n, err
}

// ajvViewState is the state of one input-view walk: the value count, the
// cycle guard and the instance path down to the current value (segments,
// already escaped; the path text is only built for an issue).
type ajvViewState struct {
	n     int
	path  *cycleguard.Path
	track bool // record segs (the walk after a panic)
	segs  []string
}

// ajvMarshalPanicError reports a json.Marshaler (or encoding.TextMarshaler)
// in the input that panicked: the input cannot be serialized, so it is an
// issue at that path, not a crash and not a silently accepted leaf.
type ajvMarshalPanicError struct {
	at string // instance path below the root, "" or "/a/0"
	v  interface{}
}

func (e *ajvMarshalPanicError) Error() string { return e.issue("data") }

func (e *ajvMarshalPanicError) issue(root string) string {
	return fmt.Sprintf("%s%s must be JSON-encodable (encoding %T panicked)", root, e.at, e.v)
}

// ajvCount returns the number of values in a generic JSON value (the output of
// json.Unmarshal: a tree, at most 10000 levels deep).
func ajvCount(v interface{}) int {
	n := 1
	switch t := v.(type) {
	case map[string]interface{}:
		for _, e := range t {
			n += ajvCount(e)
		}
	case []interface{}:
		for _, e := range t {
			n += ajvCount(e)
		}
	}
	return n
}

// view returns the view of v and whether it differs from v.
func (st *ajvViewState) view(v interface{}) (interface{}, bool, error) {
	st.n++
	switch t := v.(type) {
	case nil, bool, string, float64, json.Number, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return v, false, nil
	case map[string]interface{}:
		if t == nil {
			return nil, true, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, err
		}
		defer st.path.Leave(ref)
		var out map[string]interface{}
		for k, e := range t {
			if st.track {
				st.segs = append(st.segs, escapeInstancePathKey(k))
			}
			ne, changed, err := st.view(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = make(map[string]interface{}, len(t))
					for k2, e2 := range t {
						out[k2] = e2
					}
				}
				out[k] = ne
			}
		}
		if out != nil {
			return out, true, nil
		}
		return v, false, nil
	case []interface{}:
		if t == nil {
			return nil, true, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, err
		}
		defer st.path.Leave(ref)
		var out []interface{}
		for i, e := range t {
			if st.track {
				st.segs = append(st.segs, strconv.Itoa(i))
			}
			ne, changed, err := st.view(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = append([]interface{}(nil), t...)
				}
				out[i] = ne
			}
		}
		if out != nil {
			return out, true, nil
		}
		return v, false, nil
	}
	b, ok, panicked := ajvMarshal(v)
	if panicked {
		at := ""
		if len(st.segs) > 0 {
			at = "/" + strings.Join(st.segs, "/")
		}
		return nil, false, &ajvMarshalPanicError{at: at, v: v}
	}
	if ok {
		var out interface{}
		if json.Unmarshal(b, &out) == nil {
			// The subtree is walked as the decoded value: count its values
			// for the step budget (one per value, as for a generic input).
			st.n += ajvCount(out) - 1
			return out, true, nil
		}
	}
	return v, false, nil
}

// ajvMarshal is json.Marshal that reports a panicking MarshalJSON (or
// MarshalText) instead of crashing; ok is false for a value that does not
// encode (a func, a chan, NaN, a MarshalJSON error).
func ajvMarshal(v interface{}) (b []byte, ok, panicked bool) {
	defer func() {
		if recover() != nil {
			b, ok, panicked = nil, false, true
		}
	}()
	b, err := json.Marshal(v)
	return b, err == nil, false
}

// ajvJSONString is jsonString that survives a panicking MarshalJSON.
func ajvJSONString(v interface{}) (s string) {
	defer func() {
		if recover() != nil {
			s = fmt.Sprintf("%T", v)
		}
	}()
	return jsonString(v)
}

// ajvJSONEqual is jsonEqual that survives a panicking MarshalJSON (such a
// value equals nothing).
func ajvJSONEqual(a, b interface{}) (eq bool) {
	defer func() {
		if recover() != nil {
			eq = false
		}
	}()
	return jsonEqual(a, b)
}

// ajvKey identifies a schema applied to a value: the schema's map, the value's
// container (a leaf has no identity of its own) and which walk (errors, evaluated items or
// evaluated properties) is applying it.
type ajvKey struct {
	kind   byte
	sch    uintptr
	ptr    uintptr
	n      int
	scalar interface{}
}

// enter marks sch applied to value as active and returns the function that
// takes it off again; ok is false when the pair is already active.
func (w *ajvWalker) enter(kind byte, sch map[string]interface{}, value interface{}) (leave func(), ok bool) {
	key := ajvKey{kind: kind, sch: reflect.ValueOf(sch).Pointer()}
	switch rv := reflect.ValueOf(value); rv.Kind() {
	case reflect.Invalid:
	case reflect.Map, reflect.Slice:
		key.ptr, key.n = rv.Pointer(), rv.Len()
		key.scalar = rv.Type()
	default:
		// Everything else is a leaf: the walk only descends into
		// []interface{} and map[string]interface{}, so a leaf has no
		// children and the same schema applied to a leaf again before it is
		// done is a loop whatever the leaf holds (and no value of any kind
		// is hashed: a float NaN is never equal to itself, and a func or a
		// struct holding a map or slice cannot be a map key, which left a
		// two-branch "$ref" loop to run to the depth cap).
	}
	if _, on := w.active[key]; on {
		return nil, false
	}
	if w.active == nil {
		w.active = map[ajvKey]struct{}{}
	}
	w.active[key] = struct{}{}
	return func() { delete(w.active, key) }, true
}

func hintChild(hint interface{}, key string) interface{} {
	o, _ := hint.(*jsonorder.Object)
	if o == nil {
		return nil
	}
	v, _ := o.Get(key)
	return v
}

func hintIndex(hint interface{}, i int) interface{} {
	arr, _ := hint.([]interface{})
	if i < 0 || i >= len(arr) {
		return nil
	}
	return arr[i]
}

// orderedKeys returns the keys of m: those the hint lists first in hint order,
// then the rest sorted.
func orderedKeys(m map[string]interface{}, hint interface{}) []string {
	keys := make([]string, 0, len(m))
	seen := make(map[string]bool, len(m))
	if o, _ := hint.(*jsonorder.Object); o != nil {
		for _, k := range o.Keys() {
			if _, ok := m[k]; ok && !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

// resolveRef follows a local reference. Only a JSON pointer into the document
// ("#/...") that leads nowhere is reported as missing (Ajv's MissingRefError);
// an external reference or an anchor is not followed and is not an error (like
// v0.5.2).
func (w *ajvWalker) resolveRef(ref string) (map[string]interface{}, interface{}) {
	m, hint, missing := w.lookupRef(ref)
	if missing && w.missingRef == "" {
		w.missingRef = ref
	}
	return m, hint
}

func (w *ajvWalker) lookupRef(ref string) (m map[string]interface{}, hint interface{}, missing bool) {
	if !strings.HasPrefix(ref, "#") {
		return nil, nil, false
	}
	var cur interface{} = w.root
	hint = w.rootHint
	frag := strings.TrimPrefix(ref, "#")
	if frag == "" {
		return w.root, w.rootHint, false
	}
	if !strings.HasPrefix(frag, "/") {
		return nil, nil, false
	}
	for _, part := range strings.Split(frag[1:], "/") {
		if dec, err := url.PathUnescape(part); err == nil {
			part = dec
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch c := cur.(type) {
		case map[string]interface{}:
			next, ok := c[part]
			if !ok {
				return nil, nil, true
			}
			cur = next
			hint = hintChild(hint, part)
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) {
				return nil, nil, true
			}
			cur = c[i]
			hint = hintIndex(hint, i)
		default:
			return nil, nil, true
		}
	}
	switch t := cur.(type) {
	case map[string]interface{}:
		return t, hint, false
	case bool:
		return nil, nil, false // a boolean schema adds no keyword to follow
	}
	return nil, nil, true
}

func hasAny(sch map[string]interface{}, keys ...string) bool {
	for _, k := range keys {
		if _, ok := sch[k]; ok {
			return true
		}
	}
	return false
}

var (
	numberKeys = []string{"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "multipleOf"}
	stringKeys = []string{"maxLength", "minLength", "pattern"}
	arrayKeys  = []string{"maxItems", "minItems", "additionalItems", "items", "prefixItems", "contains", "uniqueItems"}
	objectKeys = []string{"maxProperties", "minProperties", "required", "propertyNames", "additionalProperties", "dependencies", "properties", "patternProperties"}
	// Keywords only Ajv2020 registers.
	array2020Keys  = []string{"maxContains", "minContains", "unevaluatedItems"}
	object2020Keys = []string{"dependentRequired", "dependentSchemas", "unevaluatedProperties"}
)

func groupKeys(typeName string, draft2020 bool) []string {
	switch typeName {
	case "number":
		return numberKeys
	case "string":
		return stringKeys
	case "array":
		if draft2020 {
			return append(append([]string{}, arrayKeys...), array2020Keys...)
		}
		return arrayKeys
	case "object":
		if draft2020 {
			return append(append([]string{}, objectKeys...), object2020Keys...)
		}
		return objectKeys
	}
	return nil
}

func schemaTypeNames(sch map[string]interface{}) []string {
	switch t := sch["type"].(type) {
	case string:
		return []string{t}
	case []interface{}:
		var names []string
		for _, e := range t {
			if n, ok := e.(string); ok {
				names = append(names, n)
			}
		}
		return names
	case []string:
		return t
	}
	return nil
}

func (w *ajvWalker) errors(value interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	if sch == nil || w.spend(depth) {
		return out
	}
	leave, ok := w.enter(0, sch, value)
	if !ok {
		return out
	}
	defer leave()
	// Ajv checks a single type inside the keyword group of that type when the
	// schema has rules for it, and up front otherwise.
	names := schemaTypeNames(sch)
	deferred := false
	if len(names) == 1 {
		if keys := groupKeys(names[0], w.draft2020); keys != nil && hasAny(sch, keys...) {
			deferred = true
		}
	}
	typeMessage := ""
	typeOK := true
	if len(names) > 0 {
		typeOK = false
		for _, n := range names {
			if matchesJSONType(value, n) {
				typeOK = true
				break
			}
		}
		typeMessage = fmt.Sprintf("%s must be %s", path, strings.Join(names, ","))
	}
	if !typeOK && !deferred {
		out = append(out, typeMessage)
	}

	// Keywords without a type: $ref (core vocabulary), const, enum, not,
	// anyOf, oneOf, allOf, if. Ajv 8 evaluates $ref next to its siblings.
	if ref, ok := sch["$ref"].(string); ok {
		if resolved, rhint := w.resolveRef(ref); resolved != nil {
			out = w.errors(value, resolved, rhint, path, out, depth+1)
		}
	}
	if c, ok := sch["const"]; ok && !ajvJSONEqual(value, c) {
		out = append(out, fmt.Sprintf("%s must equal %s", path, ajvJSONString(c)))
	}
	if enum, ok := sch["enum"].([]interface{}); ok && len(enum) > 0 {
		matched := false
		for _, e := range enum {
			if ajvJSONEqual(value, e) {
				matched = true
				break
			}
		}
		if !matched {
			parts := make([]string, len(enum))
			for i, e := range enum {
				parts[i] = ajvJSONString(e)
			}
			out = append(out, fmt.Sprintf("%s must be one of %s", path, strings.Join(parts, ", ")))
		}
	}
	if not, ok := sch["not"]; ok {
		if len(w.errorsAny(value, not, hintChild(hint, "not"), path, nil, depth+1)) == 0 && isSchema(not) {
			out = append(out, path+" must NOT be valid")
		}
	}
	if anyOf, ok := sch["anyOf"].([]interface{}); ok {
		var branchErrs []string
		valid := false
		for i, b := range anyOf {
			errs := w.errorsAny(value, b, hintIndex(hintChild(hint, "anyOf"), i), path, nil, depth+1)
			if len(errs) == 0 {
				valid = true
				break
			}
			branchErrs = append(branchErrs, errs...)
		}
		if !valid {
			out = append(out, branchErrs...)
			out = append(out, path+" must match a schema in anyOf")
		}
	}
	if oneOf, ok := sch["oneOf"].([]interface{}); ok {
		var branchErrs []string
		passing := 0
		for i, b := range oneOf {
			errs := w.errorsAny(value, b, hintIndex(hintChild(hint, "oneOf"), i), path, nil, depth+1)
			if len(errs) == 0 {
				passing++
			} else {
				branchErrs = append(branchErrs, errs...)
			}
		}
		if passing != 1 {
			out = append(out, branchErrs...)
			out = append(out, path+" must match exactly one schema in oneOf")
		}
	}
	if allOf, ok := sch["allOf"].([]interface{}); ok {
		for i, b := range allOf {
			out = w.errorsAny(value, b, hintIndex(hintChild(hint, "allOf"), i), path, out, depth+1)
		}
	}
	if cond, ok := sch["if"]; ok && isSchema(cond) {
		branch := "else"
		if len(w.errorsAny(value, cond, hintChild(hint, "if"), path, nil, depth+1)) == 0 {
			branch = "then"
		}
		if bm, ok := sch[branch]; ok {
			if errs := w.errorsAny(value, bm, hintChild(hint, branch), path, nil, depth+1); len(errs) > 0 {
				out = append(out, errs...)
				out = append(out, fmt.Sprintf("%s must match %q schema", path, branch))
			}
		}
	}

	// Typed keyword groups, in Ajv's order.
	if f, ok := jsonNumber(value); ok {
		out = appendNumberErrors(f, sch, path, out)
	} else if len(names) == 1 && names[0] == "number" && !typeOK && deferred {
		out = append(out, typeMessage)
	}
	if str, ok := value.(string); ok {
		out = appendStringErrors(str, sch, path, out)
	} else if !typeOK && deferred && names[0] == "string" {
		out = append(out, typeMessage)
	}
	if arr, ok := value.([]interface{}); ok {
		out = w.appendArrayErrors(arr, sch, hint, path, out, depth)
	} else if !typeOK && deferred && names[0] == "array" {
		out = append(out, typeMessage)
	}
	if obj, ok := value.(map[string]interface{}); ok {
		out = w.appendObjectErrors(obj, sch, hint, path, out, depth)
	} else if !typeOK && deferred && names[0] == "object" {
		out = append(out, typeMessage)
	}
	return out
}

func schemaBound(sch map[string]interface{}, key string) (float64, bool) {
	v, ok := sch[key]
	if !ok {
		return 0, false
	}
	return jsonNumber(v)
}

func appendNumberErrors(f float64, sch map[string]interface{}, path string, out []string) []string {
	if m, has := schemaBound(sch, "maximum"); has && f > m {
		out = append(out, fmt.Sprintf("%s must be <= %s", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minimum"); has && f < m {
		out = append(out, fmt.Sprintf("%s must be >= %s", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "exclusiveMaximum"); has && f >= m {
		out = append(out, fmt.Sprintf("%s must be < %s", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "exclusiveMinimum"); has && f <= m {
		out = append(out, fmt.Sprintf("%s must be > %s", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "multipleOf"); has {
		// Ajv: multipleOf 0 never holds, and the quotient must equal
		// parseInt(quotient), which reads the number's string form: a quotient
		// of 1e21 or more prints in exponent form and fails.
		if q := f / m; m == 0 || q != math.Trunc(q) || math.Abs(q) >= 1e21 || math.IsInf(q, 0) {
			out = append(out, fmt.Sprintf("%s must be multiple of %s", path, formatJSNumber(m)))
		}
	}
	return out
}

func appendStringErrors(str string, sch map[string]interface{}, path string, out []string) []string {
	n := utf8.RuneCountInString(str)
	if m, has := schemaBound(sch, "maxLength"); has && float64(n) > m {
		out = append(out, fmt.Sprintf("%s must NOT have more than %s characters", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minLength"); has && float64(n) < m {
		out = append(out, fmt.Sprintf("%s must NOT have fewer than %s characters", path, formatJSNumber(m)))
	}
	if pat, ok := sch["pattern"].(string); ok {
		if re, err := compileAjvPattern(pat); err == nil && !re.MatchString(str) {
			out = append(out, fmt.Sprintf("%s must match pattern \"%s\"", path, pat))
		}
	}
	return out
}

func (w *ajvWalker) appendArrayErrors(arr []interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	if m, has := schemaBound(sch, "maxItems"); has && float64(len(arr)) > m {
		out = append(out, fmt.Sprintf("%s must NOT have more than %s items", path, formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minItems"); has && float64(len(arr)) < m {
		out = append(out, fmt.Sprintf("%s must NOT have fewer than %s items", path, formatJSNumber(m)))
	}
	out = w.appendItemsErrors(arr, sch, hint, path, out, depth)
	out = w.appendContainsError(arr, sch, hint, path, out, depth)
	out = appendUniqueItemsError(arr, sch, path, out)
	if w.draft2020 {
		out = w.appendUnevaluatedItemsErrors(arr, sch, hint, path, out, depth)
	}
	return out
}

// appendUniqueItemsError mirrors Ajv's uniqueItems keyword: one error per
// array, "must NOT have duplicate items (items ## j and i are identical)".
// Arrays whose items schema declares only scalar types take Ajv's indexed fast
// path (scanning from the end, j is the later index); anything else compares
// pairs (largest i first, j below it).
func appendUniqueItemsError(arr []interface{}, sch map[string]interface{}, path string, out []string) []string {
	if u, _ := sch["uniqueItems"].(bool); !u || len(arr) <= 1 {
		return out
	}
	msg := func(i, j int) string {
		return fmt.Sprintf("%s must NOT have duplicate items (items ## %d and %d are identical)", path, j, i)
	}
	var itemTypes []string
	if items, ok := sch["items"].(map[string]interface{}); ok {
		switch t := items["type"].(type) {
		case string:
			itemTypes = []string{t}
		case []interface{}:
			for _, e := range t {
				if name, ok := e.(string); ok {
					itemTypes = append(itemTypes, name)
				}
			}
		}
		if n, _ := items["nullable"].(bool); n {
			itemTypes = append(itemTypes, "null")
		}
	}
	optimize := len(itemTypes) > 0
	for _, t := range itemTypes {
		if t == "object" || t == "array" {
			optimize = false
		}
	}
	if optimize {
		seen := map[string]int{}
		for i := len(arr) - 1; i >= 0; i-- {
			wrong := true
			for _, t := range itemTypes {
				if matchesJSONType(arr[i], t) {
					wrong = false
					break
				}
			}
			if wrong {
				continue
			}
			key := ajvJSONString(arr[i])
			if j, dup := seen[key]; dup {
				return append(out, msg(i, j))
			}
			seen[key] = i
		}
		return out
	}
	for i := len(arr) - 1; i >= 0; i-- {
		for j := i - 1; j >= 0; j-- {
			if ajvJSONEqual(arr[i], arr[j]) {
				return append(out, msg(i, j))
			}
		}
	}
	return out
}

// isSchema reports whether v is a schema (an object or a boolean).
func isSchema(v interface{}) bool {
	switch v.(type) {
	case bool, map[string]interface{}:
		return true
	}
	return false
}
