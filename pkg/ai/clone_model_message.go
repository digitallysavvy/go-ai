package ai

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// CloneModelMessages deep-copies messages for a value the SDK hands to the
// caller (a step's request messages, Include.RequestMessages): TS
// cloneModelMessages. Changing the copy (a map, a byte slice, a nested option,
// a content part) never changes the caller's messages. Maps and slices of any
// element type are copied by cloneApprovalJSON (a shared container stays shared
// in the copy; a container that contains itself ends the copy there, as that
// function documents), byte slices are copied, and structs and pointers to
// structs (content parts, tool calls, tool result output) are copied field by
// field. Values with no exported fields (functions, channels, unexported
// members) are kept as they are.
func CloneModelMessages(messages []types.Message) []types.Message {
	if messages == nil {
		return nil
	}
	path := cycleguard.New()
	out := make([]types.Message, len(messages))
	for i := range messages {
		out[i] = cloneModelStruct(reflect.ValueOf(messages[i]), path).Interface().(types.Message)
	}
	return out
}

// cloneModelStruct returns a copy of the struct v (a ContentPart value, a
// Message): the same value with every exported reference field replaced by a
// deep copy.
func cloneModelStruct(v reflect.Value, path *cycleguard.Path) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	out.Set(v)
	for i := 0; i < v.NumField(); i++ {
		if !v.Type().Field(i).IsExported() {
			continue
		}
		out.Field(i).Set(cloneModelValue(v.Field(i), path))
	}
	return out
}

// cloneModelValue copies one field value of a message (reflect.Value of any
// kind) and returns a value of the same type.
func cloneModelValue(v reflect.Value, path *cycleguard.Path) reflect.Value {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		inner := cloneModelValue(v.Elem(), path)
		out := reflect.New(v.Type()).Elem()
		out.Set(inner)
		return out
	case reflect.Struct:
		return cloneModelStruct(v, path)
	case reflect.Pointer:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return v
		}
		ref, err := path.Enter(v.Interface())
		if err != nil {
			return v
		}
		defer path.Leave(ref)
		out := reflect.New(v.Elem().Type())
		out.Elem().Set(cloneModelStruct(v.Elem(), path))
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			reflect.Copy(out, v)
			return out
		}
		if k := v.Type().Elem().Kind(); k == reflect.Struct || k == reflect.Interface || k == reflect.Pointer {
			if v.Type() == reflect.TypeOf([]interface{}(nil)) {
				break
			}
			out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			for i := 0; i < v.Len(); i++ {
				out.Index(i).Set(cloneModelValue(v.Index(i), path))
			}
			return out
		}
	}
	// Maps and slices of JSON-like values, and everything else (strings,
	// numbers, funcs): cloneApprovalJSON copies containers and returns other
	// values as they are.
	if !v.IsValid() || !v.CanInterface() {
		return v
	}
	cloned := cloneApprovalJSONPath(v.Interface(), path)
	if cloned == nil {
		return reflect.Zero(v.Type())
	}
	cv := reflect.ValueOf(cloned)
	if cv.Type().AssignableTo(v.Type()) {
		return cv
	}
	return v
}
