package cycleguard

import (
	"reflect"
	"strings"
	"sync"
)

// Marshalers that re-enter the encoder on caller data.
//
// A type with MarshalJSON (or MarshalText) is a leaf of the walk: the encoder
// hands it to the method. Most SDK marshalers do not write the value
// themselves; they encode the data they hold with the checked door again
// (jsonstr.Marshal) or with encoding/json. The nested call walks its own
// argument afresh, so a cycle that runs out of the nested data, back to the
// outer value and through its marshaler again, is never seen by one walk:
// every nesting level starts a new walk and the encode does not end (a hang up
// to Go 1.26, a fatal stack overflow on Go 1.27), whatever the depth bound.
//
// The mechanism: the walk looks through the marshalers listed in
// reentrantMarshalers, as if they had no method, at the data the method
// writes. The outer walk then meets the whole graph, with one path (cycle
// check), one depth bound (MaxDepth over the whole encode, nested marshalers
// included) and one memo, before the first marshaler runs; the nested walks
// find nothing new. Looking through is conservative: a listed marshaler that
// does not write one of its fields still has that field walked, so a cycle
// through a field it drops is reported where the encoder would have finished.
//
// A marshaler of a caller's own type is not in the table and stays a leaf (it
// is the caller's code; the SDK cannot know what it writes).

const (
	reentrantFields = 1 // every exported field, whatever its json tag (a marshaler may write a field the encoder alone would skip)
	reentrantAll    = 2 // every field, unexported ones too (the marshaler reads them)
)

var reentrantCache sync.Map // reflect.Type -> int

// reentrantMode returns how the walk looks through the marshaler type t (a
// listed type, a pointer to one, or a struct that embeds one and so has its
// marshaler promoted), or 0 when t is not a listed marshaler.
func reentrantMode(t reflect.Type) int {
	if v, ok := reentrantCache.Load(t); ok {
		return v.(int)
	}
	m := computeReentrant(t, 0)
	reentrantCache.Store(t, m)
	return m
}

func computeReentrant(t reflect.Type, depth int) int {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if m := reentrantMarshalers[typeName(t)]; m != 0 {
		return m
	}
	if t.Kind() == reflect.Struct && depth < 8 {
		for i := 0; i < t.NumField(); i++ {
			if sf := t.Field(i); sf.Anonymous {
				if m := computeReentrant(sf.Type, depth+1); m != 0 {
					return m
				}
			}
		}
	}
	return 0
}

func typeName(t reflect.Type) string {
	if t.Name() == "" {
		return ""
	}
	n := t.PkgPath() + "." + t.Name()
	if i := strings.IndexByte(n, '['); i >= 0 {
		n = n[:i] // a generic type: the name without its arguments
	}
	return n
}

// throughMarshaler is the mode the walk uses for rv, a value the encoder would
// hand to its own method, or 0 when it is a leaf.
func (w *cycleWalk) throughMarshaler(rv reflect.Value) int {
	if !w.json || w.decode || w.plain || w.tags {
		return 0
	}
	return reentrantMode(rv.Type())
}

// walkThrough walks the fields of the struct rv a listed marshaler may write:
// the exported ones whatever their json tag (the method, not the encoder,
// decides what is written), and the unexported ones too in mode all.
func (w *cycleWalk) walkThrough(rv reflect.Value, mode int) bool {
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		if sf := t.Field(i); mode != reentrantAll && !sf.IsExported() && !sf.Anonymous {
			continue // an embedded type promotes its exported fields, whatever its own name
		}
		if w.walk(rv.Field(i)) {
			return true
		}
	}
	return false
}

var reentrantReachCache sync.Map // reflect.Type -> bool

// reentrantReach reports whether a value of static type t can hold a listed
// marshaler: through its fields, elements and pointers as the encoder walks
// them, or through an interface (which can hold anything). It decides, on Go
// releases whose encoder ends a plain cycle itself, whether the walk is needed
// at all; a typed record without an interface or a listed marshaler costs one
// cached lookup.
func reentrantReach(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if v, ok := reentrantReachCache.Load(t); ok {
		return v.(bool)
	}
	r := reentrantReachWalk(t, map[reflect.Type]bool{}, 0)
	reentrantReachCache.Store(t, r)
	return r
}

func reentrantReachWalk(t reflect.Type, seen map[reflect.Type]bool, depth int) bool {
	if depth > 40 {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	if reentrantMode(t) != 0 {
		return true
	}
	switch t.Kind() {
	case reflect.Interface:
		return true
	case reflect.Pointer, reflect.Slice, reflect.Array:
		return reentrantReachWalk(t.Elem(), seen, depth+1)
	case reflect.Map:
		return reentrantReachWalk(t.Key(), seen, depth+1) || reentrantReachWalk(t.Elem(), seen, depth+1)
	case reflect.Struct:
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			return false // a caller's own marshaler: a leaf
		}
		for _, idx := range jsonFields(t) {
			if reentrantReachWalk(t.FieldByIndex(idx).Type, seen, depth+1) {
				return true
			}
		}
	}
	return false
}

// ReentrantMarshalers returns the table of listed marshalers (type name to
// "fields" or "all"), for the registry lint that keeps it in step with the
// marshalers of the module.
func ReentrantMarshalers() map[string]string {
	out := make(map[string]string, len(reentrantMarshalers))
	for k, m := range reentrantMarshalers {
		out[k] = map[int]string{reentrantFields: "fields", reentrantAll: "all"}[m]
	}
	return out
}

// holdsListed is the cheap question asked before the walk on the Go releases
// whose encoder ends a plain cycle itself: does v (as the encoder would reach
// it) hold a listed marshaler, or is it too big, too deep or too tangled to
// say? true sends the value to the walk; false skips it. It allocates nothing
// but a map iterator, and a JSON-shaped value is cleared by jsonShaped alone,
// so an ordinary value costs a few hundred nanoseconds, not the walk.
func holdsListed(v any) bool {
	if budget := fastScanBudget; jsonShaped(v, 0, &budget) {
		return false
	}
	steps := fastScanBudget
	return holdsListedWalk(reflect.ValueOf(v), 0, &steps)
}

var (
	mapStringAnyType = reflect.TypeFor[map[string]any]()
	sliceAnyType     = reflect.TypeFor[[]any]()
)

func holdsListedWalk(rv reflect.Value, depth int, steps *int) bool {
	if *steps--; *steps < 0 || depth > 64 {
		return true
	}
	if k := rv.Kind(); (k == reflect.Map || k == reflect.Slice) && rv.CanInterface() {
		// decoded JSON inside a typed value: cleared without reflection
		if t := rv.Type(); t == mapStringAnyType || t == sliceAnyType {
			budget := *steps
			if jsonShaped(rv.Interface(), 0, &budget) {
				*steps = budget
				return false
			}
		}
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return false
		}
		return holdsListedWalk(rv.Elem(), depth+1, steps)
	case reflect.Pointer:
		if rv.IsNil() {
			return false
		}
		if reentrantMode(rv.Type()) != 0 {
			return true
		}
		return holdsListedWalk(rv.Elem(), depth+1, steps)
	case reflect.Struct:
		t := rv.Type()
		if reentrantMode(t) != 0 {
			return true
		}
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			return false // a caller's own marshaler: a leaf
		}
		for i := 0; i < t.NumField(); i++ {
			if sf := t.Field(i); sf.IsExported() || sf.Anonymous {
				if holdsListedWalk(rv.Field(i), depth+1, steps) {
					return true
				}
			}
		}
	case reflect.Slice, reflect.Array:
		if reentrantMode(rv.Type()) != 0 {
			return true
		}
		if scalarKind(rv.Type().Elem().Kind()) {
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if holdsListedWalk(rv.Index(i), depth+1, steps) {
				return true
			}
		}
	case reflect.Map:
		if reentrantMode(rv.Type()) != 0 {
			return true
		}
		if scalarKind(rv.Type().Elem().Kind()) && scalarKind(rv.Type().Key().Kind()) {
			return false
		}
		iter := rv.MapRange()
		for iter.Next() {
			if holdsListedWalk(iter.Key(), depth+1, steps) || holdsListedWalk(iter.Value(), depth+1, steps) {
				return true
			}
		}
	}
	return false
}
