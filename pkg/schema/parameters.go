package schema

import (
	"encoding/json"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// ParametersMap returns the JSON Schema of a tool's Parameters as a map, for
// every form Parameters may take: a map, a jsonorder.Hinted (a schema map that
// carries its source key order), an *OrderedSchema or any other Schema. ok is
// false for nil or an unsupported value. The map is shared, not copied; key
// order is not part of a map, so use OrderedParameters to keep it.
func ParametersMap(p interface{}) (map[string]interface{}, bool) {
	switch v := p.(type) {
	case nil:
		return nil, false
	case map[string]interface{}:
		// A nil map is no schema (IsNoneValue); an empty one is {}.
		return v, v != nil
	case jsonorder.Hinted:
		if m, ok := v.V.(map[string]interface{}); ok {
			return m, true
		}
		raw, err := marshalCaller("tool parameters", v.V)
		if err != nil {
			return nil, false
		}
		var m map[string]interface{}
		if json.Unmarshal(raw, &m) != nil || m == nil {
			return nil, false
		}
		return m, true
	case *jsonorder.Hinted:
		if v == nil {
			return nil, false
		}
		return ParametersMap(*v)
	case Schema:
		if IsNoneValue(v) {
			return nil, false
		}
		if val := v.Validator(); !isNilValue(val) {
			m := val.JSONSchema()
			return m, m != nil
		}
	}
	return nil, false
}

// isNilValue reports a nil interface or a typed nil pointer, map, slice,
// func, chan or interface: a schema value that is no schema (TS
// asSchema(undefined)), whose methods must not be called.
func isNilValue(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// IsNone reports whether s is no schema: a nil interface, a typed nil
// pointer, or a wrapper that holds no validator (a zero *SimpleJSONSchema).
// Validator() of such a value is nil or the nil value itself, so calling a
// method on what it returns must be guarded by this check. It is IsNoneValue
// for a Schema.
func IsNone(s Schema) bool {
	return IsNoneValue(s)
}

// IsNoneValue is the one definition of "no schema" for a schema value as
// callers pass it (a Schema, a Validator, a JSON Schema map: for example a
// ResponseFormat.Schema or a tool's Parameters). It is true for
//
//   - a nil interface, or a typed nil pointer, map, slice, func, chan or
//     interface (a nil *SimpleJSONSchema, a nil map[string]interface{});
//   - a Schema whose Validator() is nil (a zero *SimpleJSONSchema or
//     *SimpleStructSchema);
//   - a *JSONSchemaValidator that holds no schema map (a zero value, or
//     NewJSONSchema(nil)), alone or inside a *SimpleJSONSchema;
//   - a *StructValidator that describes no struct type (a zero value), alone
//     or inside a *SimpleStructSchema.
//
// A zero *OrderedSchema is not "no schema": it is the empty schema {} (see
// OrderedSchema.Validate and MarshalJSON). An empty, non-nil map is the
// empty schema {} as well. Validators of other types are judged only by
// the nil checks above.
func IsNoneValue(v interface{}) bool {
	if isNilValue(v) {
		return true
	}
	if _, self := v.(*OrderedSchema); !self {
		if s, ok := v.(Schema); ok {
			val := s.Validator()
			if isNilValue(val) {
				return true
			}
			v = val
		}
	}
	switch x := v.(type) {
	case *JSONSchemaValidator:
		return x.schema == nil
	case *StructValidator:
		return x.targetType == nil
	}
	return false
}

// OrderedParameters converts a jsonorder.Hinted Parameters value, or a
// struct schema (*SimpleStructSchema, *StructValidator; its fields in
// declaration order), to an *OrderedSchema, which every provider already
// sends in source key order. ok is false for any other value.
func OrderedParameters(p interface{}) (*OrderedSchema, bool) {
	var h jsonorder.Hinted
	switch v := p.(type) {
	case *SimpleStructSchema:
		if v == nil || v.validator == nil {
			return nil, false
		}
		return OrderedParameters(v.validator)
	case *StructValidator:
		raw := v.orderedJSONSchema()
		if raw == nil {
			return nil, false
		}
		s, err := NewOrderedSchema(raw)
		return s, err == nil
	case jsonorder.Hinted:
		h = v
	case *jsonorder.Hinted:
		if v == nil {
			return nil, false
		}
		h = *v
	default:
		return nil, false
	}
	raw, err := h.MarshalJSON()
	if err != nil {
		return nil, false
	}
	s, err := NewOrderedSchema(raw)
	if err != nil {
		return nil, false
	}
	return s, true
}

// OrderedToolParameters returns the schema of a tool whose Parameters is a map
// and whose ParameterKeyOrder carries the schema's source key order, as an
// *OrderedSchema that marshals in that order. ok is false when order is nil or
// not a key order, or parameters is not a schema map.
func OrderedToolParameters(parameters, order interface{}) (*OrderedSchema, bool) {
	if order == nil {
		return nil, false
	}
	m, ok := parameters.(map[string]interface{})
	if !ok || m == nil {
		return nil, false
	}
	if _, isObj := order.(*jsonorder.Object); !isObj {
		return nil, false
	}
	return OrderedParameters(jsonorder.Hinted{V: m, Hint: order})
}
