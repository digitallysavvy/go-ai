package adversarial

import (
	"encoding/json"
	"fmt"
	"strings"
)

// The typed values of the alphabet. Exported fields are what encoding/json
// writes; every container-holding field is an interface, so any kid fits.

type recP struct{ A, B, C any }
type recSlice []any
type recMap map[string]any
type recBase struct{ A any }
type recHid struct{ A any }
type recEmbed struct {
	recBase
	X any
}
type recEmbedPtr struct {
	*recHid
	X any
}
type recHidden struct {
	hidden any
	X      any
}
type recBox struct{ V any }
type recElem struct{ A any }

// The boxed kinds added in round 116 (identity of boxed values).
//
// recM is a NON-EMPTY interface: a box held by it sits in an iface (itab, data)
// rather than an eface (type, data). recNE and recW implement it by value.
type recM interface{ recM() }
type recW struct{ V any } // wraps a kid that is not itself a recNE
type recNE struct{ A, B recM }
type recZP struct{ P *struct{} } // one word holding a pointer to a zero-size value (every one is the same address)
type recSmall struct{ P *any }   // one word, pointer-shaped: stored in the interface word itself
type recPtrs struct{ P, Q *any }
type recNilBox struct {
	P *recP
	M map[string]any
	S []any
	I any
}

func (recW) recM()  {}
func (recNE) recM() {}

// pointer-free values of every size class (BoxFreeSizes)
type recFree1 struct{ B uint8 }
type recFree8 struct{ A int64 }
type recFree16 struct{ A, B int64 }
type recFree24 struct{ A, B, C int64 }
type recFree128 struct{ A, B, C, D, E, F, G, H, I, J, K, L, M, N, O, P int64 }
type recFreeStr struct{ S string } // a string reaches no container either

// BoxFreeSizes are the size classes of RkBoxFree: the size of the value in
// bytes (on a 64-bit platform) and the number of units one costs (the value, then
// one per field or element).
var BoxFreeSizes = [...]struct{ Bytes, Units int }{{1, 2}, {8, 2}, {16, 3}, {24, 4}, {128, 17}, {512, 65}, {16, 2}}

// recMV has a value-receiver MarshalJSON, recMP a pointer-receiver one.
type recMV struct{ V int }

func (recMV) MarshalJSON() ([]byte, error) { return []byte(`{"mv":1}`), nil }

type recMP struct{ V int }

func (*recMP) MarshalJSON() ([]byte, error) { return []byte(`{"mp":1}`), nil }

type recTV struct{ V int }

func (recTV) MarshalText() ([]byte, error) { return []byte("tv"), nil }

type recTP struct{ V int }

func (*recTP) MarshalText() ([]byte, error) { return []byte("tp"), nil }

// asM is x as a recM: a recNE is one already (the same box, in an iface), any
// other value is wrapped.
func asM(x any) recM {
	if m, ok := x.(recM); ok {
		return m
	}
	return recW{x}
}

// pad returns a string of n bytes.
func pad(n int) string { return strings.Repeat("a", n) }

// MapKey is the key of the i-th entry of an RkMap of key class n.
func MapKey(n, i int) string {
	l := KeyLens[n]
	k := fmt.Sprintf("k%d", i)
	return k + pad(max(0, l-len(k)))
}

// buildKind makes the value of node n from its built kids.
func buildKind(n *RNode, kids []any) any {
	kid := func(i int) any {
		if i < len(kids) {
			return kids[i]
		}
		return nil
	}
	switch n.K {
	case RkMap:
		m := make(map[string]any, len(kids))
		for i, k := range kids {
			m[MapKey(n.N, i)] = k
		}
		return m
	case RkSlice:
		return append([]any{}, kids...)
	case RkPtr:
		return &recP{kid(0), kid(1), kid(2)}
	case RkTSlice:
		return append(recSlice{}, kids...)
	case RkTMap:
		m := make(recMap, len(kids))
		for i, k := range kids {
			m[fmt.Sprintf("k%d", i)] = k
		}
		return m
	case RkEmbed:
		return &recEmbed{recBase{kid(0)}, kid(1)}
	case RkEmbedPtr:
		return recEmbedPtr{&recHid{kid(0)}, kid(1)}
	case RkHidden:
		return recHidden{kid(0), kid(1)}
	case RkBox:
		return recBox{kid(0)}
	case RkArr:
		return [3]recElem{{kid(0)}, {kid(1)}, {kid(2)}}
	case RkBoxMaps:
		return [2]map[string]any{{"k": kid(0)}, {"k": kid(1)}}
	case RkBoxSmall:
		p := new(any)
		*p = kid(0)
		return recSmall{p}
	case RkBoxPtrs:
		p, q := new(any), new(any)
		*p, *q = kid(0), kid(1)
		return recPtrs{p, q}
	case RkBoxNE:
		return recNE{asM(kid(0)), asM(kid(1))}
	case RkBoxZero:
		switch n.N {
		case 1:
			return [0]*recP{}
		case 2:
			return recZP{new(struct{})}
		}
		return struct{}{}
	case RkBoxFree:
		switch n.N {
		case 0:
			return recFree1{7}
		case 1:
			return recFree8{7}
		case 2:
			return recFree16{7, 8}
		case 3:
			return recFree24{7, 8, 9}
		case 4:
			return recFree128{A: 7, P: 9}
		case 5:
			var a [64]int64
			a[3] = 7
			return a
		}
		return recFreeStr{"ab"}
	case RkBoxNil:
		return recNilBox{}
	case RkBacking:
		return append(make([]any, 0, len(kids)+2), kids...)
	case RkMapInt:
		m := make(map[int]any, len(kids))
		for i, k := range kids {
			m[i] = k
		}
		return m
	case RkZeroPtr:
		return new(struct{})
	case RkZeroSlice:
		return make([]struct{}, n.N)
	case RkNilMap:
		return map[string]any(nil)
	case RkEmptyMap:
		return map[string]any{}
	case RkNilSlice:
		return []any(nil)
	case RkEmptySlice:
		return []any{}
	case RkNilPtr:
		return (*recP)(nil)
	case RkEmptyTMap:
		return recMap{}
	case RkMarshalV:
		return recMV{1}
	case RkMarshalP:
		return &recMP{1}
	case RkMarshalPNA:
		return recMP{1}
	case RkMarshalPSlice:
		return make([]recMP, n.N)
	case RkTextV:
		return recTV{1}
	case RkTextP:
		return &recTP{1}
	case RkRaw:
		return json.RawMessage(`"` + pad(StrLens[n.N]) + `"`)
	case RkNumber:
		return json.Number("12")
	case RkBytes:
		return []byte(pad(StrLens[n.N]))
	case RkStr:
		return pad(StrLens[n.N])
	case RkFloat:
		return 1.5
	case RkBool:
		return true
	case RkNull:
		return nil
	}
	panic("recipe: no recBuilder for " + n.K.String())
}

// Class orders the entry points by what they take; a kind declares the least
// class that can take it.
type Class int

const (
	// ClassJSON entry points take only JSON-like values (map[string]any, []any,
	// strings, numbers, bools, nil).
	ClassJSON Class = 1 + iota
	// ClassTyped entry points also take typed Go values (structs, pointers,
	// typed maps and slices, arrays).
	ClassTyped
	// ClassMarshal entry points also honour json.Marshaler / encoding.TextMarshaler,
	// json.RawMessage, json.Number and []byte.
	ClassMarshal
)

// KindClass is the least class of entry points that can take kind k.
func KindClass(k RK) Class {
	switch k {
	case RkMap, RkSlice, RkStr, RkFloat, RkBool, RkNull, RkNilMap, RkEmptyMap, RkNilSlice, RkEmptySlice, RkBacking, RkWindow, RkRef:
		return ClassJSON
	case RkMarshalV, RkMarshalP, RkMarshalPNA, RkMarshalPSlice, RkTextV, RkTextP, RkRaw, RkNumber, RkBytes:
		return ClassMarshal
	}
	return ClassTyped
}

// Accepts reports whether an entry point of class c takes every kind of r.
func Accepts(c Class, r *Recipe) bool {
	for _, n := range r.nodes {
		if KindClass(n.K) > c {
			return false
		}
	}
	return true
}
