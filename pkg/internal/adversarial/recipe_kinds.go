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

// recMV has a value-receiver MarshalJSON, recMP a pointer-receiver one.
type recMV struct{ V int }

func (recMV) MarshalJSON() ([]byte, error) { return []byte(`{"mv":1}`), nil }

type recMP struct{ V int }

func (*recMP) MarshalJSON() ([]byte, error) { return []byte(`{"mp":1}`), nil }

type recTV struct{ V int }

func (recTV) MarshalText() ([]byte, error) { return []byte("tv"), nil }

type recTP struct{ V int }

func (*recTP) MarshalText() ([]byte, error) { return []byte("tp"), nil }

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
