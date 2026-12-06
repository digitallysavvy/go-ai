package cycleguard

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

// The checked door to encoding/json for a value the caller built.
//
// Go 1.27 implements encoding/json on encoding/json/v2, whose cycle detection
// starts from the nesting depth of the JSON output; a value that reaches
// itself through pointers and interfaces writes no token, so Marshal (and
// Unmarshal into such a target) recurses until the stack is exhausted: a fatal
// error no caller can recover. Up to Go 1.26 the encoder reports every such
// cycle itself. The functions here are the one walker for it: the same
// traversal as Check (the encoder's own view of a struct, marshalers as
// leaves), plus the map keys the encoder writes.

// FindJSONLoop returns the error encoding/json reports up to Go 1.26 for a
// value that contains itself ("encountered a cycle via T", a
// *json.UnsupportedValueError), ErrTooDeep for a value nested past MaxDepth,
// and nil otherwise. It runs on every release; CheckEncode is the form for a
// call site. A walk that hits its limit is an error, never a pass.
func FindJSONLoop(v any) error {
	if v == nil {
		return nil
	}
	switch v.(type) {
	case string, bool, float64, float32, int, int64, int32, uint, uint64, uint32, json.Number:
		return nil
	}
	var w cycleWalk
	w.path, w.json, w.bound = &w.pathv, true, int(stepBound.Load())
	rv := reflect.ValueOf(v)
	if !w.walk(rv) {
		return nil
	}
	return w.jsonError(rv)
}

func (w *cycleWalk) jsonError(rv reflect.Value) error {
	if w.err == ErrCycle && w.cycType != nil {
		return &json.UnsupportedValueError{Value: rv, Str: "encountered a cycle via " + w.cycType.String()}
	}
	return w.err
}

// CheckEncode is FindJSONLoop where the running encoder would not stop on
// such a value (a build with goexperiment.jsonv2: Go 1.27), and nil elsewhere,
// where the encoder reports the cycle itself: the check then costs nothing.
func CheckEncode(v any) error {
	if !jsontag.StdV2 {
		return nil
	}
	return FindJSONLoop(v)
}

// CheckDecode is the check for a decode target the caller supplied (the
// argument of Unmarshal, Decode): a target that reaches itself through
// pointers and interfaces does not end on Go 1.27 (fatal) and does not end on
// Go 1.26 for a ring of two pointers (a hang), so it runs on every release. The
// error wraps ErrCycle (or is ErrTooDeep).
func CheckDecode(target any) error {
	if target == nil {
		return nil
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, json: true, decode: true, bound: int(stepBound.Load())}
	if !w.walk(reflect.ValueOf(target)) {
		return nil
	}
	if w.err == ErrCycle {
		return fmt.Errorf("json: cannot decode into a target that reaches itself: %w", ErrCycle)
	}
	return w.err
}
