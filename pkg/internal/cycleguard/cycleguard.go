// Package cycleguard is the cycle and depth guard for a recursive walk over a
// value the caller built (map[string]interface{}, []interface{}, a pointer,
// or anything reached through reflect). A self-referencing map, slice or
// pointer sends an unguarded walk into infinite recursion, which Go reports as
// a fatal stack overflow that cannot be recovered; with the guard the walk
// gets an error (or cuts the cycle) instead.
//
// The guard keeps the containers on the current path, so a value that is
// shared twice without forming a cycle is walked twice, as encoding/json
// would write it twice.
package cycleguard

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

// MaxDepth bounds the nesting of a walk. A value nested deeper is reported as
// ErrTooDeep instead of being walked (an acyclic chain of a million maps
// would otherwise overflow the stack as well).
const MaxDepth = 10000

// ErrCycle reports a map, slice or pointer that contains itself.
var ErrCycle = errors.New("value contains a reference cycle")

// ErrTooDeep reports a value nested deeper than MaxDepth.
var ErrTooDeep = errors.New("value is nested too deeply")

// Ref identifies a map, slice or pointer on the current path. A sub-slice
// shares its parent's first element address, so the address alone would
// report a shorter slice inside its parent as a cycle; the length and the
// type tell them apart (a real cycle repeats all three).
type Ref struct {
	ptr uintptr
	len int
	typ reflect.Type
}

// Path is the set of containers on the current path of one walk. The zero
// value is ready to use. It is not safe for concurrent use.
type Path struct {
	active map[Ref]struct{}
}

// New returns an empty Path.
func New() *Path { return &Path{} }

// Enter marks the map, slice or pointer v as on the current path and returns
// the Ref to hand to Leave when the walk of v is done. Any other value
// (scalars, empty or nil containers, structs) needs no tracking: Enter
// returns a Ref that Leave ignores. err is ErrCycle when v is already on the
// path and ErrTooDeep when the path is MaxDepth long; the returned Ref must
// not be passed to Leave then.
func (p *Path) Enter(v interface{}) (Ref, error) {
	if v == nil {
		return Ref{}, nil
	}
	return p.EnterValue(reflect.ValueOf(v))
}

// EnterValue is Enter for a reflect.Value.
func (p *Path) EnterValue(rv reflect.Value) (Ref, error) {
	var ref Ref
	switch rv.Kind() {
	case reflect.Map, reflect.Slice:
		if rv.Len() == 0 {
			return Ref{}, nil
		}
		ref = Ref{ptr: rv.Pointer(), len: rv.Len(), typ: rv.Type()}
	case reflect.Pointer:
		if rv.IsNil() {
			return Ref{}, nil
		}
		ref = Ref{ptr: rv.Pointer(), typ: rv.Type()}
	default:
		return Ref{}, nil
	}
	if _, on := p.active[ref]; on {
		return Ref{}, ErrCycle
	}
	if len(p.active) >= MaxDepth {
		return Ref{}, ErrTooDeep
	}
	if p.active == nil {
		p.active = map[Ref]struct{}{}
	}
	p.active[ref] = struct{}{}
	return ref, nil
}

// Leave takes the container ref (from a successful Enter) off the path.
func (p *Path) Leave(ref Ref) {
	if ref.typ != nil {
		delete(p.active, ref)
	}
}

// Depth is the number of containers on the current path.
func (p *Path) Depth() int { return len(p.active) }

// HasCycle reports whether v, as encoding/json would see it, contains a
// container that contains itself or is nested past MaxDepth. It follows maps,
// slices, arrays, pointers, interfaces and the exported fields of structs,
// and skips what encoding/json skips (unexported fields, fields tagged
// `json:"-"`) and what it hands to a marshaler (a value with MarshalJSON or
// MarshalText is a leaf). A container already walked without finding a cycle
// is not walked again, so a value shared many times is cheap. Use it before
// handing a caller's value to code that recurses without a guard of its own.
func HasCycle(v interface{}) bool {
	return hasCycle(v, true)
}

func hasCycle(v interface{}, jsonView bool) bool {
	if v == nil {
		return false
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, json: jsonView}
	return w.walk(reflect.ValueOf(v))
}

type cycleWalk struct {
	path *Path
	done map[Ref]struct{}
	// json selects the encoding/json view of a struct (exported fields
	// only, marshalers are leaves); otherwise it is the fmt view (every
	// field, Error / String / Format methods are leaves).
	json bool
}

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
	errorType         = reflect.TypeOf((*error)(nil)).Elem()
	stringerType      = reflect.TypeOf((*fmt.Stringer)(nil)).Elem()
	formatterType     = reflect.TypeOf((*fmt.Formatter)(nil)).Elem()
)

// jsonWalksField reports whether encoding/json writes the struct field f: an
// exported field not tagged "-", or an embedded struct (or pointer to a
// struct) of an unexported type, whose exported fields json promotes.
func jsonWalksField(f reflect.StructField) bool {
	if f.Tag.Get("json") == "-" {
		return false
	}
	if f.IsExported() {
		return true
	}
	if !f.Anonymous {
		return false
	}
	t := f.Type
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// leaf reports whether the encoder (json or fmt) hands rv to a method of its
// own instead of walking into it.
func (w *cycleWalk) leaf(rv reflect.Value) bool {
	if !rv.IsValid() || !rv.CanInterface() {
		return false
	}
	t := rv.Type()
	if w.json {
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			return true
		}
		// encoding/json also calls a pointer-receiver marshaler on an
		// addressable value (a struct reached through a pointer).
		if t.Kind() != reflect.Pointer && rv.CanAddr() {
			pt := reflect.PointerTo(t)
			return pt.Implements(jsonMarshalerType) || pt.Implements(textMarshalerType)
		}
		return false
	}
	return t.Implements(errorType) || t.Implements(stringerType) || t.Implements(formatterType)
}

func (w *cycleWalk) walk(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return false
		}
		return w.walk(rv.Elem())
	case reflect.Struct:
		if w.leaf(rv) {
			return false
		}
		t := rv.Type()
		for i := 0; i < rv.NumField(); i++ {
			if w.json {
				if !jsonWalksField(t.Field(i)) {
					continue
				}
			}
			if w.walk(rv.Field(i)) {
				return true
			}
		}
		return false
	case reflect.Array:
		for i := 0; i < rv.Len(); i++ {
			if w.walk(rv.Index(i)) {
				return true
			}
		}
		return false
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if w.leaf(rv) {
			return false
		}
	default:
		return false
	}
	ref, err := w.path.EnterValue(rv)
	if err != nil {
		return true
	}
	if ref.typ == nil {
		return false
	}
	defer w.path.Leave(ref)
	if _, ok := w.done[ref]; ok {
		return false
	}
	switch rv.Kind() {
	case reflect.Pointer:
		if w.walk(rv.Elem()) {
			return true
		}
	case reflect.Map:
		iter := rv.MapRange()
		for iter.Next() {
			if w.walk(iter.Value()) {
				return true
			}
		}
	case reflect.Slice:
		for i := 0; i < rv.Len(); i++ {
			if w.walk(rv.Index(i)) {
				return true
			}
		}
	}
	w.done[ref] = struct{}{}
	return false
}

// Sprint is fmt.Sprint for a value the caller built, as the fallback text
// of a value that could not be encoded as JSON. fmt prints a map or slice
// that contains itself without end until the stack overflows, so such a value
// reads "[circular <type>]" instead.
func Sprint(v interface{}) string {
	if hasCycle(v, false) {
		return fmt.Sprintf("[circular %T]", v)
	}
	return fmt.Sprint(v)
}
