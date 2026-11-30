package workflow

import (
	"math"
	"testing"
	"time"
)

type r109coreHolder struct{ F any }

// A two-branch "$ref" loop that never consumes the value must end for a leaf
// of any kind, including one that cannot be a map key (a NaN is never equal
// to itself; a func and a struct holding a slice are unhashable). v0.5.2
// answered such a schema with a "circular reference" error; the walker ran to
// 2^maxRefDepth steps for these values.
func TestR109coreRefLoopEndsForEveryLeafKind(t *testing.T) {
	loop := map[string]any{"allOf": []any{
		map[string]any{"$ref": "#/definitions/l"},
		map[string]any{"$ref": "#/definitions/l"},
	}}
	def := SerializableToolDef{Parameters: map[string]any{
		"type":        "object",
		"definitions": map[string]any{"l": loop},
		"properties":  map[string]any{"x": map[string]any{"$ref": "#/definitions/l"}},
	}}
	ch := make(chan int)
	var np *int
	values := map[string]any{
		"nan":              math.NaN(),
		"func":             func() {},
		"unhashableStruct": r109coreHolder{F: []any{1}},
		"unhashableArray":  [1]any{map[string]any{}},
		"comparableStruct": struct{ A int }{1},
		"int":              1,
		"string":           "s",
		"chan":             ch,
		"nilPointer":       np,
		"nil":              nil,
		"map":              map[string]any{"a": 1},
		"slice":            []any{1, 2},
		"typedSlice":       []string{"a"},
	}
	for name, v := range values {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = ValidateSerializableToolInput(def, map[string]any{"x": v})
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			// The walk cannot be interrupted: end the binary rather than
			// leave it spinning.
			panic("r109core: $ref loop did not end for " + name)
		}
	}
}
