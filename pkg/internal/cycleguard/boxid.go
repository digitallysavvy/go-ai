package cycleguard

import (
	"math/bits"
	"reflect"
	"sync"
	"unsafe"
)

// Identity of boxed values (round 116, finding M1).
//
// A struct or array VALUE held by an interface lives in a heap box that every
// copy of the interface shares: "any(v)" copied into two places is one box, and
// a value that holds the same box twice (level k = {a: below, b: below} with
// struct values) is a ladder with no map, slice or pointer for Budget.Enter or
// a done memo to see twice. reflect exposes no address for such a box, so this
// file is the only place that reads it.
//
// Layout assumption (the one thing this file relies on): a non-nil interface
// value is two machine words, and the SECOND one is the data word: for a type
// that is not stored directly in it, the address of the box. This holds for the
// empty interface (eface: type, data) and the non-empty one (iface: itab, data)
// alike, on every architecture and word size the gc toolchain supports. A
// type whose size is at most one word may be stored in the data word itself (a
// pointer-shaped struct) or boxed from a shared static table (a byte-sized
// value), so it never gets an identity here. boxid_test.go compares the word
// with reflect.Value.InterfaceData and with pointer equality, and fails loudly
// if the layout ever changes.

// wordSize is the size of a machine word in bytes (4 on 32-bit platforms).
const wordSize = bits.UintSize / 8

// boxIdentity returns the identity of the box that the interface value x
// holds: its data word together with the dynamic type. ok is false when x has
// no identity worth tracking:
//
//	(a) its dynamic kind is not struct or array (pointers, maps and slices have
//	    their own identities; a scalar or string cannot contain a container),
//	(b)(c) its size is at most one machine word (a zero-size value shares one
//	    address; a pointer-shaped value is stored in the data word itself, a
//	    byte-sized one is boxed from a static table: unrelated equal values share
//	    an address, and so small a type holds no ladder that is not visible
//	    through its pointer field),
//	(d) its type holds no pointer, map, slice or interface at all (it cannot
//	    reach a container; a constant one is stored once in read-only data, so
//	    equal values at one source line share an address),
//	(f) its own memory holds nothing live: every pointer, map, slice and
//	    interface field in it is nil or empty (the compiler stores such a value,
//	    a zero value for instance, once and every conversion of it shares the
//	    box; it has nothing to repeat).
//
// The box must stay alive while the identity is in use (the address is the
// identity): the Budget keeps x for as long as it holds the identity.
func boxIdentity(x any) (Ref, bool) {
	t := reflect.TypeOf(x)
	if t == nil {
		return Ref{}, false
	}
	if k := t.Kind(); k != reflect.Struct && k != reflect.Array {
		return Ref{}, false
	}
	if t.Size() <= wordSize || !typeMayReach(t) || !boxLive(reflect.ValueOf(x)) {
		return Ref{}, false
	}
	return Ref{ptr: boxWord(x), typ: t}, true
}

// boxIdentityOf is boxIdentity for a value of interface kind (a field, an
// element, a map value): the walker passes the interface value BEFORE calling
// Elem, so the box is the one the interface holds, not a copy. x is the value
// to keep alive with the identity. ok is false when rv is nil, has no
// interface kind, or was reached through an unexported field (Interface is not
// allowed there; encoding/json does not write such a field either).
func boxIdentityOf(rv reflect.Value) (x any, ref Ref, ok bool) {
	if rv.Kind() != reflect.Interface || rv.IsNil() {
		return nil, Ref{}, false
	}
	if k := rv.Elem().Kind(); k != reflect.Struct && k != reflect.Array {
		return nil, Ref{}, false
	}
	if !rv.CanInterface() {
		return nil, Ref{}, false
	}
	// Interface on a value of interface kind returns the dynamic value without
	// boxing it again: the data word is the one the interface holds (for a
	// non-empty interface it is converted to the empty one, the word is kept).
	x = rv.Interface()
	ref, ok = boxIdentity(x)
	return x, ref, ok
}

// BoxIdentity is the identity of the box held by the interface value rv (a
// value of interface kind, passed before Elem): ok is false for any value
// without one (see boxIdentity for the rules). A caller that keeps the Ref
// beyond the lifetime of the value it came from must keep the returned value
// too, so the box is not freed and its address reused.
func BoxIdentity(rv reflect.Value) (ref Ref, keep any, ok bool) {
	keep, ref, ok = boxIdentityOf(rv)
	return ref, keep, ok
}

// boxWord is the data word of x.
func boxWord(x any) uintptr {
	// unsafe: reads the second word of the interface (see the layout above).
	return uintptr((*[2]unsafe.Pointer)(unsafe.Pointer(&x))[1])
}

// typeMayReach reports whether a value of type t can hold a pointer, map,
// slice, interface, channel or function (a string cannot reach a container).
// The answer is computed once per type.
func typeMayReach(t reflect.Type) bool {
	if v, ok := mayReachCache.Load(t); ok {
		return v.(bool)
	}
	v := computeMayReach(t, 0)
	mayReachCache.Store(t, v)
	return v
}

var mayReachCache sync.Map // reflect.Type -> bool

func computeMayReach(t reflect.Type, depth int) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Chan, reflect.Func, reflect.UnsafePointer:
		return true
	case reflect.Array:
		return t.Len() > 0 && computeMayReach(t.Elem(), depth+1)
	case reflect.Struct:
		if depth > 64 { // not reachable for a real type; keep the answer safe
			return true
		}
		for i := 0; i < t.NumField(); i++ {
			if computeMayReach(t.Field(i).Type, depth+1) {
				return true
			}
		}
	}
	return false
}

// boxLive reports whether the memory of v (the value inside a box) holds a
// non-nil pointer, a non-empty map or slice, a non-nil interface, channel or
// function: something a re-entry could repeat. It looks at the fields of the
// value itself and at nothing it points to.
func boxLive(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Chan, reflect.Func, reflect.UnsafePointer, reflect.Interface:
		return !v.IsNil()
	case reflect.Map, reflect.Slice:
		return v.Len() > 0
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if f := v.Field(i); typeMayReach(f.Type()) && boxLive(f) {
				return true
			}
		}
	case reflect.Array:
		if typeMayReach(v.Type().Elem()) {
			for i := 0; i < v.Len(); i++ {
				if boxLive(v.Index(i)) {
					return true
				}
			}
		}
	}
	return false
}
