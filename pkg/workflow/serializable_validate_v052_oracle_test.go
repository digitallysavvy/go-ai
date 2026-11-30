// FROZEN REFERENCE. Do not edit.
//
// This file is a mechanical copy of the v0.5.2 JSON Schema validator that
// ValidateSerializableToolInput called in v0.5.2 (git tag v0.5.2, commit
// a0f9d3f923439db493cbc16742db1cdbacbd6c63): pkg/schema/{validator,keywords,
// refs,format}.go with every top-level identifier renamed with a v052 prefix
// and the struct validator removed. v0.5.2's ValidateSerializableToolInput
// itself is the 15 lines in v052ValidateSerializableToolInput below. It exists
// so r110wfv tests can run the same input through v0.5.2 and through the
// current ajvWalker. Fix the current code, never this file.

package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/intsafe"
)

// v052ValidateSerializableToolInput is v0.5.2 pkg/workflow
// ValidateSerializableToolInput (serializable_schema.go:148), verbatim.
func v052ValidateSerializableToolInput(def SerializableToolDef, input interface{}) (interface{}, error) {
	params := def.InputSchema
	if params == nil {
		params = def.Parameters
	}
	if params == nil {
		return input, nil
	}
	s := v052NewSimpleJSONSchema(params)
	defaulted := v052ApplyDefaults(input, s)
	if err := s.Validator().Validate(defaulted); err != nil {
		name := def.Name
		if name == "" {
			name = "tool"
		}
		return nil, fmt.Errorf("workflow: invalid input for %s: %w", name, err)
	}
	return defaulted, nil
}

// v052errCircularRef is wrapped into the error returned when a $ref cycle is
// detected (see v052refGuard). "not"/"anyOf"/"oneOf" ordinarily treat a failed
// subschema validation as "did not match" and keep going (trying the next
// branch, or reporting success for "not"); a circular-reference error must
// instead propagate immediately; it is a malformed schema, not a value that
// legitimately failed one branch.
var v052errCircularRef = errors.New("circular reference") //nolint:staticcheck // ST1012: the frozen v0.5.2 name errCircularRef with the v052 prefix

// v052Validator validates data against a schema
type v052Validator interface {
	// Validate validates data against the schema
	// Returns an error if validation fails
	Validate(data interface{}) error

	// JSONSchema returns the JSON v052Schema representation of this validator
	// This is used when sending schemas to AI providers
	JSONSchema() map[string]interface{}
}

// v052Schema represents a validation schema
// Can be implemented as JSON v052Schema or Go struct-based schema
type v052Schema interface {
	// v052Validator returns the validator for this schema
	Validator() v052Validator
}

// v052ApplyDefaults returns a copy of value with JSON v052Schema object defaults applied.
// It is intentionally conservative: unsupported schema constructs leave the
// original value unchanged, while object properties and array items are handled
// recursively. This mirrors TypeScript schema parsers that can normalize context
// before callbacks receive it.
func v052ApplyDefaults(value interface{}, schema v052Schema) interface{} {
	if schema == nil {
		return value
	}
	root := schema.Validator().JSONSchema()
	return v052applyDefaultsWithRoot(value, root, root, v052newRefGuard())
}

// v052JSONSchemaValidator validates using JSON v052Schema
type v052JSONSchemaValidator struct {
	schema map[string]interface{}
}

// v052NewJSONSchema creates a new JSON v052Schema validator
func v052NewJSONSchema(schema map[string]interface{}) *v052JSONSchemaValidator {
	return &v052JSONSchemaValidator{schema: schema}
}

// Validate validates data against the JSON v052Schema
func (v *v052JSONSchemaValidator) Validate(data interface{}) error {
	return v052validateJSONSchemaValue(data, v.schema, "$")
}

// JSONSchema returns the JSON v052Schema
func (v *v052JSONSchemaValidator) JSONSchema() map[string]interface{} {
	return v.schema
}

// output.go's ResponseFormat and object.go's hoistSchemaDefs).
func v052validateJSONSchemaValue(value interface{}, schema map[string]interface{}, path string) error {
	return v052validateSchemaValue(value, schema, path, schema, v052newRefGuard())
}

// v052refGuard detects a $ref cycle that never consumes any data. JSON v052Schema
// permits (and go-ai must keep supporting) recursive schemas that recurse
// through actual data -- e.g. a tree node whose "children" items $ref back
// to the node schema -- and those terminate naturally because each
// recursive step consumes a node of the (finite) value being validated. But
// a $ref that loops back to itself purely through schema combinators
// (allOf/anyOf/oneOf/not) without ever passing through a "properties" or
// "items" edge never consumes data and would otherwise recurse forever.
// Because that recursion has no data-dependent base case, Go's recover()
// cannot catch it either -- unbounded recursion overflows the goroutine
// stack and crashes the whole process with an unrecoverable fatal error, so
// this must be prevented up front rather than merely caught.
//
// A v052refGuard tracks which $ref values are currently "on the stack" for the
// value at the current data position: entering a ref already active is a
// cycle. It is reset to a fresh, empty guard at every edge that consumes
// data (a property value, an array/tuple element, a pattern/additional
// property value, a property name) and carried through unchanged across
// edges that revalidate the very same value (a $ref resolution, or an
// allOf/anyOf/oneOf/not branch).
type v052refGuard struct {
	active map[string]bool
}

func v052newRefGuard() *v052refGuard {
	return &v052refGuard{}
}

// enter marks ref as being expanded against the current value and reports
// whether that is new (true) or already active, i.e. a cycle (false). Every
// successful enter must be paired with a leave once the recursive
// validation of ref returns, so that sibling branches (e.g. separate anyOf
// arms) are not falsely flagged as cycles.
func (g *v052refGuard) enter(ref string) bool {
	if g.active == nil {
		g.active = make(map[string]bool)
	}
	if g.active[ref] {
		return false
	}
	g.active[ref] = true
	return true
}

func (g *v052refGuard) leave(ref string) {
	delete(g.active, ref)
}

// v052validateSchemaValue is the recursive validator. root is the top-level
// schema document (constant across a single Validate call) used to resolve
// $ref; sch is the (sub)schema being applied at path. guard is the active
// $ref cycle guard for value's current data position (see v052refGuard).
func v052validateSchemaValue(value interface{}, sch map[string]interface{}, path string, root map[string]interface{}, guard *v052refGuard) error {
	if sch == nil {
		return nil
	}
	if guard == nil {
		guard = v052newRefGuard()
	}

	// $ref: resolve (following chained local refs) and validate against the
	// resolved schema. Keywords alongside $ref in sch are still evaluated
	// below (draft 2020-12 semantics); draft-07 schemas rarely mix $ref with
	// siblings, so this is a superset-compatible behavior.
	if refVal, ok := sch["$ref"].(string); ok && refVal != "" {
		if !guard.enter(refVal) {
			return fmt.Errorf("%s: $ref: circular reference %q without consuming input: %w", path, refVal, v052errCircularRef)
		}
		resolved, err := v052resolveRefChain(root, refVal)
		if err != nil {
			guard.leave(refVal)
			return fmt.Errorf("%s: $ref: %s", path, err.Error())
		}
		if resolved != nil {
			err := v052validateSchemaValue(value, resolved, path, root, guard)
			guard.leave(refVal)
			if err != nil {
				return err
			}
		} else {
			guard.leave(refVal)
		}
	}

	if constVal, hasConst := sch["const"]; hasConst {
		if !v052jsonValuesEqual(value, constVal) {
			return fmt.Errorf("%s: const: value %v does not equal %v", path, value, constVal)
		}
	}

	if enumVals, ok := v052interfaceSlice(sch["enum"]); ok {
		matched := false
		for _, enumVal := range enumVals {
			if v052jsonValuesEqual(value, enumVal) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: enum: value %v is not one of %v", path, value, enumVals)
		}
	}

	if required, ok := v052stringSlice(sch["required"]); ok {
		obj, ok := v052asMap(value)
		if !ok {
			return fmt.Errorf("%s: required: expected object for required properties", path)
		}
		for _, key := range required {
			if _, exists := obj[key]; !exists {
				return fmt.Errorf("%s.%s: required: property is missing", path, key)
			}
		}
	}

	if types, ok := v052schemaTypes(sch["type"]); ok {
		var lastErr error
		for _, typ := range types {
			if err := v052validateJSONType(value, typ, path); err == nil {
				lastErr = nil
				break
			} else {
				lastErr = err
			}
		}
		if lastErr != nil {
			return lastErr
		}
	}

	if props, ok := sch["properties"].(map[string]interface{}); ok {
		obj, ok := v052asMap(value)
		if !ok {
			return fmt.Errorf("%s: properties: expected object", path)
		}
		for key, rawPropSchema := range props {
			propValue, exists := obj[key]
			if !exists {
				continue
			}
			propSchema, ok := rawPropSchema.(map[string]interface{})
			if !ok {
				continue
			}
			if err := v052validateSchemaValue(propValue, propSchema, path+"."+key, root, v052newRefGuard()); err != nil {
				return err
			}
		}
	}

	if obj, ok := v052asMap(value); ok {
		if err := v052validateObjectConstraints(obj, sch, path, root); err != nil {
			return err
		}
	}

	if s, ok := value.(string); ok {
		if err := v052validateStringConstraints(s, sch, path); err != nil {
			return err
		}
	}

	if v052isNumber(value) {
		if err := v052validateNumberConstraints(value, sch, path); err != nil {
			return err
		}
	}

	if rv := reflect.ValueOf(value); rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
		if err := v052validateArrayConstraints(value, sch, path, root); err != nil {
			return err
		}
	}

	if allOf, ok := v052interfaceSlice(sch["allOf"]); ok {
		for i, rawSubschema := range allOf {
			subschema, ok := rawSubschema.(map[string]interface{})
			if !ok {
				continue
			}
			if err := v052validateSchemaValue(value, subschema, fmt.Sprintf("%s.allOf[%d]", path, i), root, guard); err != nil {
				return err
			}
		}
	}

	if anyOf, ok := v052interfaceSlice(sch["anyOf"]); ok && len(anyOf) > 0 {
		matched := false
		var lastErr error
		for i, rawSubschema := range anyOf {
			subschema, ok := rawSubschema.(map[string]interface{})
			if !ok {
				continue
			}
			if err := v052validateSchemaValue(value, subschema, fmt.Sprintf("%s.anyOf[%d]", path, i), root, guard); err != nil {
				if errors.Is(err, v052errCircularRef) {
					return err
				}
				lastErr = err
				continue
			}
			matched = true
			break
		}
		if !matched {
			if lastErr != nil {
				return fmt.Errorf("%s: anyOf: value does not match any subschema (last error: %s)", path, lastErr.Error())
			}
			return fmt.Errorf("%s: anyOf: value does not match any subschema", path)
		}
	}

	if oneOf, ok := v052interfaceSlice(sch["oneOf"]); ok && len(oneOf) > 0 {
		matches := 0
		for i, rawSubschema := range oneOf {
			subschema, ok := rawSubschema.(map[string]interface{})
			if !ok {
				continue
			}
			if err := v052validateSchemaValue(value, subschema, fmt.Sprintf("%s.oneOf[%d]", path, i), root, guard); err == nil {
				matches++
			} else if errors.Is(err, v052errCircularRef) {
				return err
			}
		}
		if matches != 1 {
			return fmt.Errorf("%s: oneOf: value must match exactly one subschema, matched %d", path, matches)
		}
	}

	if notSchema, ok := sch["not"].(map[string]interface{}); ok {
		if err := v052validateSchemaValue(value, notSchema, path, root, guard); err == nil {
			return fmt.Errorf("%s: not: value must not match the schema", path)
		} else if errors.Is(err, v052errCircularRef) {
			return err
		}
	}

	return nil
}

// v052applyDefaultsWithRoot mirrors zod's .default()-filling during parse. root
// is the top-level schema document (constant across a single v052ApplyDefaults
// call), used to resolve $ref/$defs the same way v052validateSchemaValue does.
// guard is the active $ref cycle guard for value's current data position
// (see v052refGuard's doc comment on v052validateSchemaValue's identical use): a
// schema that cycles back to the same $ref without ever passing through a
// "properties"/"items"/"prefixItems" edge (this function does not evaluate
// allOf/anyOf/oneOf/not at all, so those never recurse here) leaves value
// unchanged rather than recursing forever.
func v052applyDefaultsWithRoot(value interface{}, sch map[string]interface{}, root map[string]interface{}, guard *v052refGuard) interface{} {
	if sch == nil {
		return value
	}
	if guard == nil {
		guard = v052newRefGuard()
	}

	if refVal, ok := sch["$ref"].(string); ok && refVal != "" {
		if !guard.enter(refVal) {
			return value
		}
		result := value
		if resolved, err := v052resolveRefChain(root, refVal); err == nil && resolved != nil {
			result = v052applyDefaultsWithRoot(value, resolved, root, guard)
		}
		guard.leave(refVal)
		return result
	}

	if props, ok := sch["properties"].(map[string]interface{}); ok {
		obj, ok := v052asMap(value)
		if !ok {
			return value
		}
		out := make(map[string]interface{}, intsafe.AddCap(len(obj), len(props)))
		for k, v := range obj {
			out[k] = v
		}
		for key, rawPropSchema := range props {
			propSchema, ok := rawPropSchema.(map[string]interface{})
			if !ok {
				continue
			}
			if existing, exists := out[key]; exists {
				out[key] = v052applyDefaultsWithRoot(existing, propSchema, root, v052newRefGuard())
				continue
			}
			if def, ok := v052schemaDefault(propSchema, root); ok {
				out[key] = v052cloneJSONValue(def)
			}
		}
		return out
	}

	if prefixItems, ok := v052interfaceSlice(sch["prefixItems"]); ok && len(prefixItems) > 0 {
		rv := reflect.ValueOf(value)
		if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
			restSchema, _ := sch["items"].(map[string]interface{})
			out := make([]interface{}, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				elem := rv.Index(i).Interface()
				switch {
				case i < len(prefixItems):
					if sub, ok := prefixItems[i].(map[string]interface{}); ok {
						out[i] = v052applyDefaultsWithRoot(elem, sub, root, v052newRefGuard())
					} else {
						out[i] = elem
					}
				case restSchema != nil:
					out[i] = v052applyDefaultsWithRoot(elem, restSchema, root, v052newRefGuard())
				default:
					out[i] = elem
				}
			}
			return out
		}
	}

	if items, ok := sch["items"].(map[string]interface{}); ok {
		rv := reflect.ValueOf(value)
		if rv.IsValid() && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
			out := make([]interface{}, rv.Len())
			for i := 0; i < rv.Len(); i++ {
				out[i] = v052applyDefaultsWithRoot(rv.Index(i).Interface(), items, root, v052newRefGuard())
			}
			return out
		}
	}

	return value
}

func v052cloneJSONValue(value interface{}) interface{} {
	switch v := value.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for key, val := range v {
			out[key] = v052cloneJSONValue(val)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, val := range v {
			out[i] = v052cloneJSONValue(val)
		}
		return out
	default:
		return v
	}
}

func v052schemaTypes(value interface{}) ([]string, bool) {
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil, false
		}
		return []string{v}, true
	default:
		return v052stringSlice(v)
	}
}

func v052interfaceSlice(value interface{}) ([]interface{}, bool) {
	switch v := value.(type) {
	case []interface{}:
		return v, true
	case nil:
		return nil, false
	default:
		rv := reflect.ValueOf(value)
		if !rv.IsValid() || rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			return nil, false
		}
		out := make([]interface{}, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			out = append(out, rv.Index(i).Interface())
		}
		return out, true
	}
}

func v052validateJSONType(value interface{}, typ, path string) error {
	if value == nil {
		if typ == "null" {
			return nil
		}
		return fmt.Errorf("%s: expected %s, got null", path, typ)
	}
	switch typ {
	case "object":
		if _, ok := v052asMap(value); !ok {
			return fmt.Errorf("%s: expected object, got %T", path, value)
		}
	case "array":
		k := reflect.TypeOf(value).Kind()
		if k != reflect.Slice && k != reflect.Array {
			return fmt.Errorf("%s: expected array, got %T", path, value)
		}
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s: expected string, got %T", path, value)
		}
	case "number":
		if !v052isNumber(value) {
			return fmt.Errorf("%s: expected number, got %T", path, value)
		}
	case "integer":
		if !v052isInteger(value) {
			return fmt.Errorf("%s: expected integer, got %T", path, value)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s: expected boolean, got %T", path, value)
		}
	case "null":
		if value != nil {
			return fmt.Errorf("%s: expected null, got %T", path, value)
		}
	default:
		if strings.Contains(typ, "|") {
			for _, part := range strings.Split(typ, "|") {
				if v052validateJSONType(value, strings.TrimSpace(part), path) == nil {
					return nil
				}
			}
		}
	}
	return nil
}

func v052asMap(value interface{}) (map[string]interface{}, bool) {
	switch v := value.(type) {
	case map[string]interface{}:
		return v, true
	}
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, false
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return out, true
	case reflect.Struct:
		out := make(map[string]interface{}, rv.NumField())
		rt := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			field := rt.Field(i)
			if field.PkgPath != "" {
				continue
			}
			name := field.Name
			if tag := field.Tag.Get("json"); tag != "" {
				tagName := strings.Split(tag, ",")[0]
				if tagName == "-" {
					continue
				}
				if tagName != "" {
					name = tagName
				}
			}
			out[name] = rv.Field(i).Interface()
		}
		return out, true
	default:
		return nil, false
	}
}

func v052stringSlice(value interface{}) ([]string, bool) {
	switch v := value.(type) {
	case []string:
		return v, true
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

func v052isNumber(value interface{}) bool {
	switch value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, json.Number:
		return true
	default:
		return false
	}
}

func v052isInteger(value interface{}) bool {
	switch v := value.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case float32:
		return v == float32(int64(v))
	case float64:
		return v == float64(int64(v))
	case json.Number:
		if _, err := v.Int64(); err == nil {
			return true
		}
		f, ok := v052toFloat64(v)
		return ok && f == float64(int64(f))
	default:
		return false
	}
}

// v052toFloat64 converts any JSON-decodable numeric Go type to float64. JSON
// numbers decode to float64 via encoding/json by default, but a decoder
// configured with UseNumber() (e.g. pkg/mcp's JSON-RPC decoding, which
// preserves precision for large integers) instead produces json.Number, and
// callers may also pass Go int/uint literals (schema maps built in Go
// code), so all three families are accepted.
func v052toFloat64(value interface{}) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// v052toInt converts a numeric schema keyword value (e.g. "minLength": 3) to an
// int, truncating any fractional component.
func v052toInt(value interface{}) (int, bool) {
	f, ok := v052toFloat64(value)
	if !ok {
		return 0, false
	}
	return int(f), true
}

// v052jsonValuesEqual compares two decoded JSON values for equality, treating
// numeric values by numeric equality regardless of their concrete Go type
// (matching JS/JSON's single "number" type, which const/enum comparisons
// rely on -- e.g. a schema literal built as `int(1)` must equal a decoded
// `float64(1)` tool-call argument).
func v052jsonValuesEqual(a, b interface{}) bool {
	if af, aok := v052toFloat64(a); aok {
		if bf, bok := v052toFloat64(b); bok {
			return af == bf
		}
	}
	return reflect.DeepEqual(a, b)
}

// v052SimpleJSONSchema is a simple implementation of v052Schema
type v052SimpleJSONSchema struct {
	validator *v052JSONSchemaValidator
}

// v052NewSimpleJSONSchema creates a simple JSON v052Schema
func v052NewSimpleJSONSchema(schema map[string]interface{}) *v052SimpleJSONSchema {
	return &v052SimpleJSONSchema{
		validator: v052NewJSONSchema(schema),
	}
}

// v052Validator returns the validator
func (s *v052SimpleJSONSchema) Validator() v052Validator {
	return s.validator
}

// v052regexCache memoizes compiled "pattern"/"patternProperties" regular
// expressions. Tool schemas are typically re-wrapped (schema.NewJSONSchema)
// on every tool call, so without a cache the same pattern would be
// recompiled on every validation.
var v052regexCache sync.Map // map[string]*regexp.Regexp

// v052compileRegex compiles pattern using Go's RE2 engine (regexp package).
//
// Note: RE2 is not identical to the ECMA-262 regular expression dialect that
// JSON v052Schema (and TypeScript/zod) assumes. Most common patterns (character
// classes, anchors, quantifiers) behave the same, but RE2 does not support
// backreferences (e.g. `\1`) or lookaround (`(?=...)`, `(?!...)`,
// `(?<=...)`, `(?<!...)`). A schema that relies on those constructs will
// fail to compile here; v052compileRegex reports that as a validation error
// naming the pattern rather than panicking.
func v052compileRegex(pattern string) (*regexp.Regexp, error) {
	if cached, ok := v052regexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	v052regexCache.Store(pattern, re)
	return re, nil
}

// v052validateStringConstraints applies minLength/maxLength/pattern/format to a
// string value. Lengths are measured in Unicode code points, matching JSON
// v052Schema's definition of string length (not UTF-16 code units, and not
// bytes).
func v052validateStringConstraints(s string, sch map[string]interface{}, path string) error {
	length := utf8.RuneCountInString(s)
	if minLen, ok := v052toInt(sch["minLength"]); ok && length < minLen {
		return fmt.Errorf("%s: minLength: string length %d is less than %d", path, length, minLen)
	}
	if maxLen, ok := v052toInt(sch["maxLength"]); ok && length > maxLen {
		return fmt.Errorf("%s: maxLength: string length %d is greater than %d", path, length, maxLen)
	}
	if patternRaw, ok := sch["pattern"].(string); ok && patternRaw != "" {
		re, err := v052compileRegex(patternRaw)
		if err != nil {
			return fmt.Errorf("%s: pattern: invalid regular expression %q: %s", path, patternRaw, err.Error())
		}
		if !re.MatchString(s) {
			return fmt.Errorf("%s: pattern: string does not match pattern %q", path, patternRaw)
		}
	}
	if formatRaw, ok := sch["format"].(string); ok && formatRaw != "" {
		if err := v052validateFormat(s, formatRaw); err != nil {
			return fmt.Errorf("%s: format: %s", path, err.Error())
		}
	}
	return nil
}

// v052validateNumberConstraints applies minimum/maximum/exclusiveMinimum/
// exclusiveMaximum/multipleOf. exclusiveMinimum/exclusiveMaximum support both
// the draft-07 boolean form (paired with minimum/maximum) and the draft
// 2020-12 numeric form.
func v052validateNumberConstraints(value interface{}, sch map[string]interface{}, path string) error {
	n, ok := v052toFloat64(value)
	if !ok {
		return nil
	}

	if minRaw, ok := v052toFloat64(sch["minimum"]); ok && n < minRaw {
		return fmt.Errorf("%s: minimum: value %v is less than %v", path, n, minRaw)
	}
	if maxRaw, ok := v052toFloat64(sch["maximum"]); ok && n > maxRaw {
		return fmt.Errorf("%s: maximum: value %v is greater than %v", path, n, maxRaw)
	}

	switch exMin := sch["exclusiveMinimum"].(type) {
	case bool:
		if exMin {
			if minRaw, ok := v052toFloat64(sch["minimum"]); ok && n <= minRaw {
				return fmt.Errorf("%s: exclusiveMinimum: value %v must be greater than %v", path, n, minRaw)
			}
		}
	default:
		if exMinRaw, ok := v052toFloat64(sch["exclusiveMinimum"]); ok && n <= exMinRaw {
			return fmt.Errorf("%s: exclusiveMinimum: value %v must be greater than %v", path, n, exMinRaw)
		}
	}

	switch exMax := sch["exclusiveMaximum"].(type) {
	case bool:
		if exMax {
			if maxRaw, ok := v052toFloat64(sch["maximum"]); ok && n >= maxRaw {
				return fmt.Errorf("%s: exclusiveMaximum: value %v must be less than %v", path, n, maxRaw)
			}
		}
	default:
		if exMaxRaw, ok := v052toFloat64(sch["exclusiveMaximum"]); ok && n >= exMaxRaw {
			return fmt.Errorf("%s: exclusiveMaximum: value %v must be less than %v", path, n, exMaxRaw)
		}
	}

	if multRaw, ok := v052toFloat64(sch["multipleOf"]); ok && multRaw != 0 {
		quotient := n / multRaw
		if math.Abs(quotient-math.Round(quotient)) > 1e-9 {
			return fmt.Errorf("%s: multipleOf: value %v is not a multiple of %v", path, n, multRaw)
		}
	}

	return nil
}

// v052validateArrayConstraints applies minItems/maxItems/uniqueItems plus
// per-element validation: 2020-12 "prefixItems" (positional schemas, with
// "items" constraining the remainder) or draft-07 tuple-form "items" (an
// array of schemas, with "additionalItems" constraining the remainder). A
// single-schema "items" (the pre-existing, common case) still applies to
// every element.
func v052validateArrayConstraints(value interface{}, sch map[string]interface{}, path string, root map[string]interface{}) error {
	rv := reflect.ValueOf(value)
	n := rv.Len()

	if minItems, ok := v052toInt(sch["minItems"]); ok && n < minItems {
		return fmt.Errorf("%s: minItems: array has %d items, fewer than %d", path, n, minItems)
	}
	if maxItems, ok := v052toInt(sch["maxItems"]); ok && n > maxItems {
		return fmt.Errorf("%s: maxItems: array has %d items, more than %d", path, n, maxItems)
	}
	if unique, ok := sch["uniqueItems"].(bool); ok && unique {
		if err := v052validateUniqueItems(rv, n, path); err != nil {
			return err
		}
	}

	if prefixItems, ok := v052interfaceSlice(sch["prefixItems"]); ok && len(prefixItems) > 0 {
		return v052validateTupleItems(rv, n, prefixItems, sch["items"], nil, path, root)
	}

	if tupleItems, ok := v052interfaceSlice(sch["items"]); ok {
		return v052validateTupleItems(rv, n, tupleItems, nil, sch["additionalItems"], path, root)
	}

	if items, ok := sch["items"].(map[string]interface{}); ok {
		for i := 0; i < n; i++ {
			if err := v052validateSchemaValue(rv.Index(i).Interface(), items, fmt.Sprintf("%s[%d]", path, i), root, v052newRefGuard()); err != nil {
				return err
			}
		}
	}

	return nil
}

// v052validateUniqueItems checks the JSON v052Schema "uniqueItems" keyword, which
// requires deep equality between elements (per spec, JSON numbers compare by
// mathematical value regardless of their representation -- see
// v052jsonValuesEqual). A naive pairwise comparison is O(n^2) and becomes a
// bottleneck on large arrays (e.g. a tool argument with thousands of
// elements), so elements are hashed into a canonical JSON encoding instead:
// encoding/json sorts object keys and normalizes numeric formatting
// (float64(1) and int(1) both marshal to "1"), so two deep-equal elements
// always produce the same key, giving amortized O(n) duplicate detection.
// Elements that fail to marshal (a decoded JSON value never does, but a
// hand-built schema.Schema Go value in principle could contain something
// exotic like a function) fall back to an O(n^2) DeepEqual-based scan so
// correctness never depends on marshaling success.
func v052validateUniqueItems(rv reflect.Value, n int, path string) error {
	seenKeys := make(map[string]int, n)
	var fallback []interface{}
	for i := 0; i < n; i++ {
		elem := rv.Index(i).Interface()
		key, err := v052canonicalUniqueItemsKey(elem)
		if err != nil {
			for _, prior := range fallback {
				if v052jsonValuesEqual(elem, prior) {
					return fmt.Errorf("%s: uniqueItems: duplicate item at index %d", path, i)
				}
			}
			fallback = append(fallback, elem)
			continue
		}
		if _, dup := seenKeys[key]; dup {
			return fmt.Errorf("%s: uniqueItems: duplicate item at index %d", path, i)
		}
		seenKeys[key] = i
	}
	return nil
}

// v052canonicalUniqueItemsKey encodes value as canonical JSON for use as a
// uniqueItems dedup key. All JSON-decodable numeric Go types are normalized
// to float64 first so that, e.g., int(1) and float64(1) (which JSON v052Schema
// treats as the equal number 1) produce the same key.
func v052canonicalUniqueItemsKey(value interface{}) (string, error) {
	normalized, err := v052normalizeForCanonicalKey(value)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(normalized)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func v052normalizeForCanonicalKey(value interface{}) (interface{}, error) {
	if f, ok := v052toFloat64(value); ok {
		return f, nil
	}
	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, nil
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		out := make([]interface{}, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			normalized, err := v052normalizeForCanonicalKey(rv.Index(i).Interface())
			if err != nil {
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("unsupported map key type %s", rv.Type().Key())
		}
		out := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			normalized, err := v052normalizeForCanonicalKey(iter.Value().Interface())
			if err != nil {
				return nil, err
			}
			out[iter.Key().String()] = normalized
		}
		return out, nil
	default:
		return value, nil
	}
}

// v052validateTupleItems validates the positional tuple schemas against the
// first len(tupleItems) elements, then validates any remaining elements
// against restItems (2020-12 "items" after "prefixItems") or additionalItems
// (draft-07: a schema, or `false` to forbid extra elements).
func v052validateTupleItems(rv reflect.Value, n int, tupleItems []interface{}, restItemsRaw interface{}, additionalItemsRaw interface{}, path string, root map[string]interface{}) error {
	for i := 0; i < n && i < len(tupleItems); i++ {
		sub, ok := tupleItems[i].(map[string]interface{})
		if !ok {
			continue
		}
		if err := v052validateSchemaValue(rv.Index(i).Interface(), sub, fmt.Sprintf("%s[%d]", path, i), root, v052newRefGuard()); err != nil {
			return err
		}
	}

	if n <= len(tupleItems) {
		return nil
	}

	if restSchema, ok := restItemsRaw.(map[string]interface{}); ok {
		for i := len(tupleItems); i < n; i++ {
			if err := v052validateSchemaValue(rv.Index(i).Interface(), restSchema, fmt.Sprintf("%s[%d]", path, i), root, v052newRefGuard()); err != nil {
				return err
			}
		}
		return nil
	}

	switch additional := additionalItemsRaw.(type) {
	case bool:
		if !additional {
			return fmt.Errorf("%s: items: array must not contain more than %d items", path, len(tupleItems))
		}
	case map[string]interface{}:
		for i := len(tupleItems); i < n; i++ {
			if err := v052validateSchemaValue(rv.Index(i).Interface(), additional, fmt.Sprintf("%s[%d]", path, i), root, v052newRefGuard()); err != nil {
				return err
			}
		}
	}

	return nil
}

// v052validateObjectConstraints applies minProperties/maxProperties/
// patternProperties/propertyNames/additionalProperties (bool or schema-valued)
// to an object value. "properties" itself is validated by the caller
// (v052validateSchemaValue), which also needs the raw obj/props for its own
// error path; this function receives the already-decoded obj map.
func v052validateObjectConstraints(obj map[string]interface{}, sch map[string]interface{}, path string, root map[string]interface{}) error {
	if minProps, ok := v052toInt(sch["minProperties"]); ok && len(obj) < minProps {
		return fmt.Errorf("%s: minProperties: object has %d properties, fewer than %d", path, len(obj), minProps)
	}
	if maxProps, ok := v052toInt(sch["maxProperties"]); ok && len(obj) > maxProps {
		return fmt.Errorf("%s: maxProperties: object has %d properties, more than %d", path, len(obj), maxProps)
	}

	if propertyNamesSchema, ok := sch["propertyNames"].(map[string]interface{}); ok {
		for key := range obj {
			if err := v052validateSchemaValue(key, propertyNamesSchema, fmt.Sprintf("%s.%s (property name)", path, key), root, v052newRefGuard()); err != nil {
				return err
			}
		}
	}

	patternProps, _ := sch["patternProperties"].(map[string]interface{})
	type compiledPatternSchema struct {
		re     *regexp.Regexp
		schema map[string]interface{}
	}
	var compiled []compiledPatternSchema
	for pattern, rawSubschema := range patternProps {
		sub, ok := rawSubschema.(map[string]interface{})
		if !ok {
			continue
		}
		re, err := v052compileRegex(pattern)
		if err != nil {
			return fmt.Errorf("%s: patternProperties: invalid regular expression %q: %s", path, pattern, err.Error())
		}
		compiled = append(compiled, compiledPatternSchema{re: re, schema: sub})
	}
	matchesPattern := func(key string) bool {
		for _, cp := range compiled {
			if cp.re.MatchString(key) {
				return true
			}
		}
		return false
	}
	for _, cp := range compiled {
		for key, val := range obj {
			if cp.re.MatchString(key) {
				if err := v052validateSchemaValue(val, cp.schema, path+"."+key, root, v052newRefGuard()); err != nil {
					return err
				}
			}
		}
	}

	props, _ := sch["properties"].(map[string]interface{})
	switch additional := sch["additionalProperties"].(type) {
	case bool:
		if !additional {
			for key := range obj {
				if _, declared := props[key]; declared {
					continue
				}
				if matchesPattern(key) {
					continue
				}
				return fmt.Errorf("%s.%s: additionalProperties: property is not allowed", path, key)
			}
		}
	case map[string]interface{}:
		for key, val := range obj {
			if _, declared := props[key]; declared {
				continue
			}
			if matchesPattern(key) {
				continue
			}
			if err := v052validateSchemaValue(val, additional, path+"."+key, root, v052newRefGuard()); err != nil {
				return err
			}
		}
	}

	return nil
}

// v052resolveLocalRef resolves a single JSON Pointer of the form
// "#/$defs/Name" or "#/definitions/Name/nested/path" against root. Only
// local, in-document references are supported -- this mirrors the
// $defs/definitions hoisting pkg/ai performs when building tool/output
// schemas (see pkg/ai/output.go's ResponseFormat and pkg/ai/object.go's
// hoistSchemaDefs, both of which hoist $defs to the document root so
// "#/$defs/..." refs resolve correctly).
//
// A ref that does not start with "#/" (an external/remote reference) is not
// an error: found is false and validation for that node is skipped, since
// go-ai has no document to fetch it from and treating it as unconstrained is
// safer than hard-failing a schema we cannot fully understand.
func v052resolveLocalRef(root map[string]interface{}, ref string) (resolved map[string]interface{}, found bool, err error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false, nil
	}
	pointer := strings.TrimPrefix(ref, "#/")
	if root == nil {
		return nil, false, fmt.Errorf("%q: no document root to resolve against", ref)
	}

	var current interface{} = root
	if pointer != "" {
		for _, rawSegment := range strings.Split(pointer, "/") {
			segment := v052unescapeJSONPointerSegment(rawSegment)
			m, ok := current.(map[string]interface{})
			if !ok {
				return nil, false, fmt.Errorf("%q: %q is not an object", ref, segment)
			}
			next, exists := m[segment]
			if !exists {
				return nil, false, fmt.Errorf("%q: %q not found", ref, segment)
			}
			current = next
		}
	}

	m, ok := current.(map[string]interface{})
	if !ok {
		return nil, false, fmt.Errorf("%q does not resolve to an object schema", ref)
	}
	return m, true, nil
}

// v052resolveRefChain resolves ref against root, following any further $ref
// found in the resolved schema until it reaches a ref-free schema. It
// returns (nil, nil) when the initial ref is external/unresolvable (see
// v052resolveLocalRef), and an error only for a malformed local pointer or a
// circular/too-deep $ref chain.
func v052resolveRefChain(root map[string]interface{}, ref string) (map[string]interface{}, error) {
	visited := make(map[string]bool)
	current := ref
	for {
		if visited[current] {
			return nil, fmt.Errorf("circular $ref chain at %q", current)
		}
		if len(visited) > 100 {
			return nil, fmt.Errorf("$ref chain exceeds maximum depth")
		}
		visited[current] = true

		resolved, found, err := v052resolveLocalRef(root, current)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, nil
		}
		nextRef, hasNext := resolved["$ref"].(string)
		if !hasNext || nextRef == "" {
			return resolved, nil
		}
		current = nextRef
	}
}

// v052schemaDefault returns the effective "default" value for sch, following a
// bare "$ref" schema (one with no sibling "default") to the referenced
// schema's own default. This lets a property declared as `{"$ref":
// "#/$defs/Region"}` pick up a default declared on the $defs.Region schema
// itself.
func v052schemaDefault(sch map[string]interface{}, root map[string]interface{}) (interface{}, bool) {
	if def, ok := sch["default"]; ok {
		return def, true
	}
	if refVal, ok := sch["$ref"].(string); ok && refVal != "" {
		if resolved, err := v052resolveRefChain(root, refVal); err == nil && resolved != nil {
			return v052schemaDefault(resolved, root)
		}
	}
	return nil, false
}

// v052unescapeJSONPointerSegment decodes the RFC 6901 escapes used inside a JSON
// Pointer segment: "~1" for "/" and "~0" for "~".
func v052unescapeJSONPointerSegment(segment string) string {
	segment = strings.ReplaceAll(segment, "~1", "/")
	segment = strings.ReplaceAll(segment, "~0", "~")
	return segment
}

// v052emailFormatRe is intentionally a pragmatic "looks like an email" check
// (single '@', at least one '.' in the domain part), not a full RFC 5322
// implementation -- the same level of strictness commonly used by JSON
// v052Schema validators for the "email" format.
var v052emailFormatRe = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// v052uuidFormatRe matches the canonical 8-4-4-4-12 hex UUID form (any version).
var v052uuidFormatRe = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// v052validateFormat performs best-effort validation for the JSON v052Schema
// "format" keywords go-ai treats as validating annotations (LLM tool
// schemas commonly rely on format for input guardrails, e.g. "uuid" record
// IDs or "date-time" timestamps). Per the JSON v052Schema spec "format" is
// advisory by default; unrecognized format names are treated as
// non-validating annotations (no error) rather than rejected.
func v052validateFormat(value, format string) error {
	switch format {
	case "date-time":
		// RFC 3339 section 5.6 notes that, per ABNF (RFC 5234) and ISO 8601,
		// the "T"/"Z" literals in the date-time production are matched
		// case-insensitively, so "t" and "z" are as valid as "T" and "Z"
		// (e.g. ajv-formats' date-time regex uses the "i" flag for exactly
		// this reason). time.Parse's reference layout treats "T"/"Z" as
		// literal, case-sensitive characters, so normalize the date/time
		// separator (always at index 10 in a well-formed date-time) and a
		// trailing lowercase "z" before parsing.
		normalized := value
		if len(normalized) > 10 && (normalized[10] == 't') {
			normalized = normalized[:10] + "T" + normalized[11:]
		}
		if len(normalized) > 0 && normalized[len(normalized)-1] == 'z' {
			normalized = normalized[:len(normalized)-1] + "Z"
		}
		if _, err := time.Parse(time.RFC3339Nano, normalized); err != nil {
			return fmt.Errorf("%q is not a valid date-time", value)
		}
	case "date":
		if _, err := time.Parse("2006-01-02", value); err != nil {
			return fmt.Errorf("%q is not a valid date", value)
		}
	case "time":
		// Same lowercase "z" allowance as "date-time" above.
		timeNormalized := value
		if len(timeNormalized) > 0 && timeNormalized[len(timeNormalized)-1] == 'z' {
			timeNormalized = timeNormalized[:len(timeNormalized)-1] + "Z"
		}
		if _, err := time.Parse("15:04:05.999999999Z07:00", timeNormalized); err != nil {
			if _, err2 := time.Parse("15:04:05Z07:00", timeNormalized); err2 != nil {
				return fmt.Errorf("%q is not a valid time", value)
			}
		}
	case "email":
		if !v052emailFormatRe.MatchString(value) {
			return fmt.Errorf("%q is not a valid email address", value)
		}
	case "uri":
		u, err := url.ParseRequestURI(value)
		if err != nil || u.Scheme == "" {
			return fmt.Errorf("%q is not a valid uri", value)
		}
	case "uuid":
		if !v052uuidFormatRe.MatchString(value) {
			return fmt.Errorf("%q is not a valid uuid", value)
		}
	case "ipv4":
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("%q is not a valid ipv4 address", value)
		}
	case "ipv6":
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() != nil || ip.To16() == nil {
			return fmt.Errorf("%q is not a valid ipv6 address", value)
		}
	}
	return nil
}
