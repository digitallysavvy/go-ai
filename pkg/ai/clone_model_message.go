package ai

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// CloneModelMessages deep-copies messages for a value the SDK hands to the
// caller (a step's request messages, Include.RequestMessages): TS
// cloneModelMessages. Changing the copy (a map, a byte slice, a nested option,
// a content part) never changes the caller's messages. Maps and slices of any
// element type are copied by cloneApprovalJSON, byte slices are copied, and
// structs and pointers to structs (content parts, tool calls, tool result
// output, messages inside metadata maps) are copied field by field. A value
// that contains itself becomes a value of the copy that contains the copy, and
// a reference to the outer message slice inside a message is the copy of that
// slice, never the caller's. Values with no exported fields (functions, channels, unexported
// members) are kept as they are.
func CloneModelMessages(messages []types.Message) []types.Message {
	if messages == nil {
		return nil
	}
	c := newCloneCtx()
	c.messages = true
	c.keepSharing = true
	out := make([]types.Message, len(messages))
	c.begin(messages, out)
	defer c.pop()
	for i := range messages {
		out[i] = cloneModelStruct(reflect.ValueOf(messages[i]), c).Interface().(types.Message)
	}
	return out
}

// cloneModelStruct returns a copy of the struct v (a ContentPart value, a
// Message): the same value with every exported reference field replaced by a
// deep copy.
func cloneModelStruct(v reflect.Value, c *cloneCtx) reflect.Value {
	out := reflect.New(v.Type()).Elem()
	out.Set(v)
	for i := 0; i < v.NumField(); i++ {
		if !v.Type().Field(i).IsExported() {
			continue
		}
		out.Field(i).Set(cloneModelValue(v.Field(i), c))
	}
	return out
}

// cloneModelValue copies one field value of a message (reflect.Value of any
// kind) and returns a value of the same type.
func cloneModelValue(v reflect.Value, c *cloneCtx) reflect.Value {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		inner := cloneModelValue(v.Elem(), c)
		out := reflect.New(v.Type()).Elem()
		out.Set(inner)
		return out
	case reflect.Struct:
		return cloneModelStruct(v, c)
	case reflect.Pointer:
		if v.IsNil() || v.Elem().Kind() != reflect.Struct {
			return v
		}
		if own, ok := c.pending(v.Interface()); ok {
			return reflect.ValueOf(own)
		}
		ref, err := c.Enter(v.Interface())
		if err != nil {
			return v
		}
		defer c.Leave(ref)
		out := reflect.New(v.Elem().Type())
		c.push(ref, out.Interface())
		defer c.pop()
		out.Elem().Set(cloneModelStruct(v.Elem(), c))
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			if v.CanInterface() {
				if done, ok := c.sharedCopy(v.Interface()); ok {
					return reflect.ValueOf(done)
				}
			}
			out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			reflect.Copy(out, v)
			if v.CanInterface() {
				c.recordShared(v.Interface(), out.Interface())
			}
			return out
		}
		if k := v.Type().Elem().Kind(); k == reflect.Struct || k == reflect.Interface || k == reflect.Pointer {
			if v.Type() == reflect.TypeOf([]interface{}(nil)) {
				break
			}
			if v.CanInterface() {
				if own, ok := c.pending(v.Interface()); ok {
					return reflect.ValueOf(own)
				}
			}
			out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			if v.CanInterface() {
				c.begin(v.Interface(), out.Interface())
				defer c.pop()
			}
			for i := 0; i < v.Len(); i++ {
				out.Index(i).Set(cloneModelValue(v.Index(i), c))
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
	cloned := cloneApprovalJSONPath(v.Interface(), c)
	if cloned == nil {
		return reflect.Zero(v.Type())
	}
	cv := reflect.ValueOf(cloned)
	if cv.Type().AssignableTo(v.Type()) {
		return cv
	}
	return v
}
