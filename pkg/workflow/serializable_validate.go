package workflow

import (
	"fmt"
	"math"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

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
func collectActionableErrors(value interface{}, sch map[string]interface{}, hint interface{}, path string) []string {
	w := &ajvWalker{root: sch, rootHint: hint}
	if d, ok := sch["$schema"].(string); ok && strings.TrimSuffix(d, "#") == "https://json-schema.org/draft/2020-12/schema" {
		w.draft2020 = true
	}
	return w.errors(value, sch, hint, path, nil, 0)
}

type ajvWalker struct {
	root      map[string]interface{}
	rootHint  interface{}
	draft2020 bool
	// active is the set of (schema, value) pairs being evaluated on the
	// current path. A pair that comes up again before it is done depends on
	// itself (a "$ref" loop that never consumes the value), which Ajv would
	// follow until the stack overflows: it adds nothing here. The depth cap
	// alone does not stop a loop with two branches (2^64 steps).
	active map[ajvKey]struct{}
}

// ajvKey identifies a schema applied to a value: the schema's map, the value's
// container (or the scalar itself) and which walk (errors, evaluated items or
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
	case reflect.Pointer:
		// A pointer has no length (Len panics on it).
		key.ptr = rv.Pointer()
		key.scalar = rv.Type()
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String,
		reflect.Chan, reflect.UnsafePointer:
		key.scalar = value
	default:
		// An array or struct is a valid map key only when everything it
		// holds is hashable: one with an interface element that holds a
		// map, slice or func still reports Comparable and then panics when
		// it is hashed. Such a value is not tracked (a pair that repeats on
		// it ends at maxRefDepth, as before the guard).
		if !rv.Type().Comparable() || !hashable(value) {
			return func() {}, true
		}
		key.scalar = value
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

// hashable reports whether v can be a map key: a comparable type can still
// hold an unhashable dynamic value (an interface field with a map in it).
func hashable(v interface{}) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	_ = map[interface{}]struct{}{v: {}}
	return true
}

const maxRefDepth = 64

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

func (w *ajvWalker) resolveRef(ref string) (map[string]interface{}, interface{}) {
	if !strings.HasPrefix(ref, "#") {
		return nil, nil
	}
	var cur interface{} = w.root
	hint := w.rootHint
	frag := strings.TrimPrefix(ref, "#")
	if frag == "" {
		return w.root, w.rootHint
	}
	if !strings.HasPrefix(frag, "/") {
		return nil, nil
	}
	for _, part := range strings.Split(frag[1:], "/") {
		if dec, err := url.PathUnescape(part); err == nil {
			part = dec
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch c := cur.(type) {
		case map[string]interface{}:
			cur = c[part]
			hint = hintChild(hint, part)
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) {
				return nil, nil
			}
			cur = c[i]
			hint = hintIndex(hint, i)
		default:
			return nil, nil
		}
	}
	m, _ := cur.(map[string]interface{})
	return m, hint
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
	if sch == nil || depth > maxRefDepth {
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
	if c, ok := sch["const"]; ok && !jsonEqual(value, c) {
		out = append(out, fmt.Sprintf("%s must equal %s", path, jsonString(c)))
	}
	if enum, ok := sch["enum"].([]interface{}); ok && len(enum) > 0 {
		matched := false
		for _, e := range enum {
			if jsonEqual(value, e) {
				matched = true
				break
			}
		}
		if !matched {
			parts := make([]string, len(enum))
			for i, e := range enum {
				parts[i] = jsonString(e)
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
			key := jsonString(arr[i])
			if j, dup := seen[key]; dup {
				return append(out, msg(i, j))
			}
			seen[key] = i
		}
		return out
	}
	for i := len(arr) - 1; i >= 0; i-- {
		for j := i - 1; j >= 0; j-- {
			if jsonEqual(arr[i], arr[j]) {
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
