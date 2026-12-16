package cycleguard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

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
	if !loopCapable(reflect.TypeOf(v)) {
		return nil
	}
	if budget := fastScanBudget; jsonShaped(v, 0, &budget) {
		return nil
	}
	return findJSONLoop(reflect.ValueOf(v))
}

func findJSONLoop(rv reflect.Value) error {
	var w cycleWalk
	w.path, w.json, w.bound = &w.pathv, true, int(stepBound.Load())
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
	if !jsontag.StdV2 && (!reentrantReach(reflect.TypeOf(v)) || !holdsListed(v)) {
		return nil
	}
	return FindJSONLoop(v)
}

// CheckRecoveringEncode combines the Go 1.27 loop check with a conservative
// answer about whether the encoder can invoke caller methods. The same fast
// scan answers both questions for ordinary JSON-shaped input. Go 1.26 needs
// neither check: its encoder handles loops and does not inspect marshaler
// errors internally.
func CheckRecoveringEncode(v any) (mayCall bool, err error) {
	if v == nil {
		return false, nil
	}
	if !jsontag.StdV2 {
		// the encoder ends a plain cycle itself and calls no method that
		// inspects errors; a value that can hold a marshaler of the SDK that
		// writes caller data is walked (reentrant.go)
		if !reentrantReach(reflect.TypeOf(v)) || !holdsListed(v) {
			return false, nil
		}
		return false, FindJSONLoop(v)
	}
	if budget := fastScanBudget; jsonShaped(v, 0, &budget) {
		return false, nil
	}
	t := reflect.TypeOf(v)
	if loopCapable(t) {
		if err := findJSONLoop(reflect.ValueOf(v)); err != nil {
			return false, err
		}
	}
	return encodeTypeMayCall(t), nil
}

var encodeMethodsCache sync.Map // reflect.Type -> bool

// OmissionEncodeMayCall is the method check for the omission encoder, which
// applies its own cycle and size checks.
func OmissionEncodeMayCall(v any) bool {
	if !jsontag.StdV2 || v == nil {
		return false
	}
	budget := fastScanBudget
	return !jsonShaped(v, 0, &budget) && encodeTypeMayCall(reflect.TypeOf(v))
}

func encodeTypeMayCall(t reflect.Type) bool {
	if v, ok := encodeMethodsCache.Load(t); ok {
		return v.(bool)
	}
	r := loopCapableWalk(t, map[reflect.Type]bool{}, 0, true)
	encodeMethodsCache.Store(t, r)
	return r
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
	if !loopCapable(reflect.TypeOf(target)) {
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

// loopCapable reports whether a value of static type t can hold something the
// encoder (or decoder) does not stop on: an interface (it may hold any
// pointer), a pointer to a pointer, a named pointer type (type P *P), or a map
// key of such a type. A type made of structs, slices, maps, arrays, plain
// pointers and scalars has loops only through containers, which both encoders
// end with their own cycle error: the walk is skipped for it, so a typed SDK
// record costs one cached lookup. Types the walk treats as leaves (marshalers)
// are not looked into; fields the encoder never reads are skipped as the walk
// skips them.
func loopCapable(t reflect.Type) bool {
	if v, ok := loopCapableCache.Load(t); ok {
		return v.(bool)
	}
	r := loopCapableWalk(t, map[reflect.Type]bool{}, 0, false)
	loopCapableCache.Store(t, r)
	return r
}

var loopCapableCache sync.Map // reflect.Type -> bool

func loopCapableWalk(t reflect.Type, seen map[reflect.Type]bool, depth int, methods bool) bool {
	if depth > 40 {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	if methods {
		// A method set is a conservative signal that covers JSON, text,
		// and omitzero methods, including pointer-receiver and v2 methods.
		if t.NumMethod() != 0 || reflect.PointerTo(t).NumMethod() != 0 {
			return true
		}
	} else if t.Kind() != reflect.Interface && (t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType)) &&
		t.Kind() != reflect.Struct && reentrantMode(t) == 0 {
		return false
	}
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer:
		if !methods && (t.Name() != "" || t.Elem().Kind() == reflect.Pointer) {
			return true
		}
		return loopCapableWalk(t.Elem(), seen, depth+1, methods)
	case reflect.Slice, reflect.Array:
		return loopCapableWalk(t.Elem(), seen, depth+1, methods)
	case reflect.Map:
		return loopCapableWalk(t.Key(), seen, depth+1, methods) || loopCapableWalk(t.Elem(), seen, depth+1, methods)
	case reflect.Struct:
		if methods {
			// Include fields the standard encoder may ignore: an embedded
			// field can also be reached by the SDK omission encoder.
			for i := 0; i < t.NumField(); i++ {
				if loopCapableWalk(t.Field(i).Type, seen, depth+1, methods) {
					return true
				}
			}
			return false
		}
		// a marshaler held by value: the encoder calls a value-receiver
		// method but descends into the fields for a pointer-receiver one
		mode := reentrantMode(t)
		if mode == 0 && (t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType)) {
			return false
		}
		if mode != 0 {
			for i := 0; i < t.NumField(); i++ {
				if (mode == reentrantAll || t.Field(i).IsExported() || t.Field(i).Anonymous) && loopCapableWalk(t.Field(i).Type, seen, depth+1, methods) {
					return true
				}
			}
			return false
		}
		for _, idx := range jsonFields(t) {
			if loopCapableWalk(t.FieldByIndex(idx).Type, seen, depth+1, methods) {
				return true
			}
		}
	}
	return false
}

// fastScanBudget bounds the pre-filter below (nodes visited).
const fastScanBudget = 4096

// jsonShaped reports whether v is made of map[string]any, []any and scalars
// alone (what a decoded JSON document is) and small enough to look at in full
// within the budget. Such a value has no pointer in it, so no loop the encoder
// does not stop on (a map or slice that contains itself ends in the encoder's
// own cycle error, at JSON depth 1000): it is accepted without the walk and
// without allocating. A value that is deeper than 1000 levels, larger than the
// budget, or holds anything else goes to the walk.
func jsonShaped(v any, depth int, budget *int) bool {
	if *budget--; *budget < 0 || depth > 1000 {
		return false
	}
	switch x := v.(type) {
	case nil, string, bool, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return true
	case map[string]any:
		for _, e := range x {
			if !jsonShaped(e, depth+1, budget) {
				return false
			}
		}
		return true
	case []any:
		for _, e := range x {
			if !jsonShaped(e, depth+1, budget) {
				return false
			}
		}
		return true
	}
	return false
}
