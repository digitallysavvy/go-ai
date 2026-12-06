// Package ptrloop finds a value that reaches itself through pointers and
// interfaces alone (a *any that points at itself, type P *P), the one cycle
// shape encoding/json does not stop on every Go release.
//
// Up to Go 1.26 encoding/json counts pointer levels and reports such a value
// as "encountered a cycle via T". Go 1.27 implements encoding/json on top of
// encoding/json/v2, which detects cycles from the nesting depth of the JSON
// output; a pointer or interface writes no token, so a pointer loop never gets
// deeper and Marshal recurses until the goroutine stack is exhausted: a fatal
// error no caller can recover. Every cycle that passes through a map, slice,
// array or struct still ends in an error, so this walk only has to follow
// pointer and interface chains.
package ptrloop

import (
	"encoding"
	"encoding/json"
	"reflect"
)

// maxDepth bounds the walk of a deeply nested value (encoding/json reports
// such a value itself: past 10000 levels on Go 1.27).
const maxDepth = 10000

// Find returns the error encoding/json reports for a cycle (a
// *json.UnsupportedValueError whose text is "encountered a cycle via T") when v
// reaches itself through pointers and interfaces alone, and nil otherwise.
// Values a type encodes itself (json.Marshaler, encoding.TextMarshaler) are
// not walked, as encoding/json does not walk them. The walk runs on every Go
// version; Check is the form for a call site.
func Find(v any) error {
	if v == nil {
		return nil
	}
	w := walker{}
	return w.any(v, 0)
}

// fastSteps is the number of containers walked without remembering them (a
// JSON-shaped value is small and acyclic in practice: no map to allocate for
// it); past it every container is remembered, which bounds a value that
// shares containers (2^k paths) or holds itself.
const fastSteps = 256

// any is walk for a value held in an interface: the JSON-shaped types (the
// scalars, map[string]any, []any) are walked without reflection, which keeps
// the walk of an ordinary option or schema allocation-free.
func (w *walker) any(v any, depth int) error {
	if depth > maxDepth {
		return nil
	}
	switch x := v.(type) {
	case nil, string, bool, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return nil
	case map[string]any:
		if len(x) == 0 || (w.remembering() && w.visited(reflect.ValueOf(x))) {
			return nil
		}
		for _, e := range x {
			if err := w.any(e, depth+1); err != nil {
				return err
			}
		}
		return nil
	case []any:
		if len(x) == 0 || (w.remembering() && w.visited(reflect.ValueOf(x))) {
			return nil
		}
		for _, e := range x {
			if err := w.any(e, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	rv := reflect.ValueOf(v)
	if !mayLoop(rv.Type()) {
		return nil
	}
	return w.walk(rv, nil, depth)
}

// remembering reports whether the containers of this walk are remembered
// (see fastSteps); it counts the container being entered.
func (w *walker) remembering() bool {
	if w.seen != nil {
		return true
	}
	w.steps++
	return w.steps > fastSteps
}

type ref struct {
	ptr uintptr
	typ reflect.Type
	n   int
}

type walker struct {
	seen  map[ref]struct{}
	steps int
}

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
	textAppenderType  = reflect.TypeFor[encoding.TextAppender]()
)

func selfEncoding(t reflect.Type) bool {
	for _, m := range [...]reflect.Type{jsonMarshalerType, textMarshalerType, textAppenderType} {
		if t.Implements(m) || (t.Kind() != reflect.Pointer && t.Kind() != reflect.Interface && reflect.PointerTo(t).Implements(m)) {
			return true
		}
	}
	return false
}

// mayLoop reports whether a value of type t can hold a pointer or an
// interface (a plain scalar, string or []byte cannot). A recursive slice
// type (type T []T) is answered after a few levels.
func mayLoop(t reflect.Type) bool {
	for range 8 {
		switch t.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Struct:
			return true
		case reflect.Slice, reflect.Array:
			t = t.Elem()
		default:
			return false
		}
	}
	return true
}

func (w *walker) walk(v reflect.Value, chain []ref, depth int) error {
	if depth > maxDepth {
		return nil
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return nil
		}
		e := v.Elem()
		if (e.Kind() == reflect.Struct || e.Kind() == reflect.Array) && w.sharedBox(v, e.Type()) {
			return nil
		}
		return w.walk(e, chain, depth+1)
	case reflect.Pointer:
		if v.IsNil() || selfEncoding(v.Type()) {
			return nil
		}
		r := ref{ptr: v.Pointer(), typ: v.Type()}
		for _, c := range chain {
			if c == r {
				return &json.UnsupportedValueError{Value: v, Str: "encountered a cycle via " + v.Type().String()}
			}
		}
		if _, ok := w.seen[r]; ok {
			// Walked already, or on the path through a container: a cycle
			// through a container ends in encoding/json's own error.
			return nil
		}
		if w.seen == nil {
			w.seen = map[ref]struct{}{}
		}
		w.seen[r] = struct{}{}
		return w.walk(v.Elem(), append(chain, r), depth+1)
	case reflect.Struct:
		if selfEncoding(v.Type()) {
			return nil
		}
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !mayLoop(f.Type) || (!f.IsExported() && !f.Anonymous) || f.Tag.Get("json") == "-" {
				continue
			}
			if err := w.walk(v.Field(i), nil, depth+1); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		if !mayLoop(v.Type().Elem()) || selfEncoding(v.Type()) {
			return nil
		}
		if v.Kind() == reflect.Slice && w.visited(v) {
			return nil
		}
		for i := range v.Len() {
			if err := w.walk(v.Index(i), nil, depth+1); err != nil {
				return err
			}
		}
	case reflect.Map:
		if !mayLoop(v.Type().Elem()) || selfEncoding(v.Type()) || w.visited(v) {
			return nil
		}
		it := v.MapRange()
		for it.Next() {
			if err := w.walk(it.Value(), nil, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

// visited reports whether the map or slice v (the same header: address, length
// and type) was walked or is being walked, and marks it. A value shared
// through many paths is walked once, so a shared value cannot make the walk
// exponential.
func (w *walker) visited(v reflect.Value) bool {
	if v.IsNil() || v.Len() == 0 {
		return true
	}
	r := ref{ptr: v.Pointer(), typ: v.Type(), n: v.Len()}
	if _, ok := w.seen[r]; ok {
		return true
	}
	if w.seen == nil {
		w.seen = map[ref]struct{}{}
	}
	w.seen[r] = struct{}{}
	return false
}

// sharedBox reports whether the struct or array held by the interface v (of
// the dynamic type t) is one that was walked or is being walked, and marks it.
// Such a value has no address of its own to remember; the interface's data
// word is the address of the box it sits in, shared by every copy of the
// interface. Without it a value that holds one boxed struct twice at every
// level would be walked once per path (2^k).
func (w *walker) sharedBox(v reflect.Value, t reflect.Type) bool {
	c := reflect.New(v.Type()).Elem()
	c.Set(v)
	data := (*[2]uintptr)(c.Addr().UnsafePointer())[1]
	r := ref{ptr: data, typ: t, n: -1}
	if _, ok := w.seen[r]; ok {
		return true
	}
	if w.seen == nil {
		w.seen = map[ref]struct{}{}
	}
	w.seen[r] = struct{}{}
	return false
}
