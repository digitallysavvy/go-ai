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

// ErrTooDeep reports a value nested deeper than MaxDepth. It is not a cycle,
// and its text names the cap so a caller that wraps it does not read as one.
var ErrTooDeep = errors.New("value is nested more than 10000 levels deep")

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
//
// The path is short in practice (a JSON value nests a few levels), so it is a
// stack searched linearly; only a path longer than smallPath containers gets
// a map as well, which keeps the common walk free of map operations.
type Path struct {
	stack []Ref
	set   map[Ref]struct{}
}

// smallPath is the path length up to which Enter scans the stack instead of
// using the set.
const smallPath = 24

// New returns an empty Path.
func New() *Path { return &Path{} }

// Enter marks the map, slice or pointer v as on the current path and returns
// the Ref to hand to Leave when the walk of v is done. Any other value
// (scalars, empty or nil containers, structs) needs no tracking: Enter
// returns a Ref that Leave ignores. err is ErrCycle when v is already on the
// path and ErrTooDeep when the path is MaxDepth long; the returned Ref must
// not be passed to Leave then.
func (p *Path) Enter(v interface{}) (Ref, error) {
	switch v.(type) {
	case nil, string, bool, float64, float32, int, int64, int32, uint, uint64, uint32:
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
	if p.on(ref) {
		return Ref{}, ErrCycle
	}
	if len(p.stack) >= MaxDepth {
		return Ref{}, ErrTooDeep
	}
	if p.stack == nil {
		p.stack = make([]Ref, 0, 8)
	}
	p.stack = append(p.stack, ref)
	if p.set != nil {
		p.set[ref] = struct{}{}
	} else if len(p.stack) > smallPath {
		p.set = make(map[Ref]struct{}, 2*smallPath)
		for _, r := range p.stack {
			p.set[r] = struct{}{}
		}
	}
	return ref, nil
}

func (p *Path) on(ref Ref) bool {
	if p.set != nil {
		_, on := p.set[ref]
		return on
	}
	for _, r := range p.stack {
		if r == ref {
			return true
		}
	}
	return false
}

// Leave takes the container ref (from a successful Enter) off the path.
func (p *Path) Leave(ref Ref) {
	if ref.typ == nil {
		return
	}
	if n := len(p.stack); n > 0 && p.stack[n-1] == ref {
		p.stack = p.stack[:n-1]
	} else {
		for i := n - 1; i >= 0; i-- {
			if p.stack[i] == ref {
				p.stack = append(p.stack[:i], p.stack[i+1:]...)
				break
			}
		}
	}
	if p.set != nil {
		delete(p.set, ref)
	}
}

// Depth is the number of containers on the current path.
func (p *Path) Depth() int { return len(p.stack) }

// HasCycle reports whether v, as encoding/json would see it, contains a
// container that contains itself or is nested past MaxDepth. It follows maps,
// slices, arrays, pointers, interfaces and the exported fields of structs,
// and skips what encoding/json skips (unexported fields, fields tagged
// `json:"-"`) and what it hands to a marshaler (a value with MarshalJSON or
// MarshalText is a leaf). A container already walked without finding a cycle
// is not walked again, so a value shared many times is cheap. Use it before
// handing a caller's value to code that recurses without a guard of its own.
func HasCycle(v interface{}) bool {
	return Check(v) != nil
}

// Check is HasCycle with the reason: ErrCycle when a container contains
// itself, ErrTooDeep when the value is nested past MaxDepth (not a cycle),
// nil otherwise.
func Check(v interface{}) error {
	_, err := check(v, true)
	return err
}

func hasCycle(v interface{}, jsonView bool) bool {
	_, err := check(v, jsonView)
	return err != nil
}

func check(v interface{}, jsonView bool) (bool, error) {
	if v == nil {
		return false, nil
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, json: jsonView}
	if w.walk(reflect.ValueOf(v)) {
		return true, w.err
	}
	return false, nil
}

type cycleWalk struct {
	path *Path
	done map[Ref]struct{}
	// json selects the encoding/json view of a struct (exported fields
	// only, marshalers are leaves); otherwise it is the fmt view (every
	// field, Error / String / Format methods are leaves).
	json bool
	// nested is set when the walk entered a container since it was last
	// cleared: the container being walked reads it after its children.
	nested bool
	// err is why the walk stopped: ErrCycle or ErrTooDeep.
	err error
}

// smallLeaf is the length up to which a container with no container inside
// it is walked again rather than remembered.
const smallLeaf = 8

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

// scalarKind reports whether a value of kind k holds no map, slice, pointer
// or interface (it is a number, bool or string).
func scalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
		return true
	}
	return false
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
		if scalarKind(rv.Type().Elem().Kind()) {
			return false
		}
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
		// A container of scalars (a []byte, a []float64 embedding, a
		// map[string]string) holds no reference and cannot be on a cycle:
		// walking its elements one by one costs ~10 ns per element.
		if rv.Kind() != reflect.Pointer && scalarKind(rv.Type().Elem().Kind()) {
			return false
		}
	default:
		return false
	}
	ref, err := w.path.EnterValue(rv)
	if err != nil {
		w.err = err
		return true
	}
	if ref.typ == nil {
		return false
	}
	defer w.path.Leave(ref)
	if _, ok := w.done[ref]; ok {
		w.nested = true
		return false
	}
	w.nested = false
	size := 0
	switch rv.Kind() {
	case reflect.Pointer:
		if w.walk(rv.Elem()) {
			return true
		}
	case reflect.Map:
		size = rv.Len()
		iter := rv.MapRange()
		for iter.Next() {
			if w.walk(iter.Value()) {
				return true
			}
		}
	case reflect.Slice:
		size = rv.Len()
		for i := 0; i < rv.Len(); i++ {
			if w.walk(rv.Index(i)) {
				return true
			}
		}
	}
	// Only a container with a container inside it, or a long one, is worth
	// remembering: that is what a value shared many times can make the walk
	// repeat exponentially, while a short list of scalars is cheaper to walk
	// again than to look up.
	if w.nested || size > smallLeaf {
		w.done[ref] = struct{}{}
	}
	w.nested = true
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
