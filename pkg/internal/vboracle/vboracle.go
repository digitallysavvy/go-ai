// Package vboracle is an independent oracle for the shared-value size limit
// (round 116 verifier). It shares no code with pkg/internal/adversarial: values
// are built directly in Go from a generator of its own, the expanded size is
// measured by encoding the value with encoding/json and by a reflect walk of
// its own, and aliasing is found by a pointer-identity walk of its own (boxes
// through reflect.Value.InterfaceData). Test code only.
package vboracle

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// Rung types (exported fields so encoding/json writes them).
type (
	N2    struct{ A, B any }
	N3    struct{ A, B, C any }
	TP    struct{ A, B *TP }
	TArr  [2]any
	TMap  map[string]any
	TSl   []any
	Emb   struct{ *Inner }
	Inner struct{ A, B any }
	Emb2  struct {
		*Inner
		X any
	}
	Tagged struct {
		A any `json:"a,omitempty"`
		B any `json:"b,omitzero"`
		C any `json:"-"`
		D any `json:"d,string"` //nolint:staticcheck // the tag option on an interface is the case
	}
	// SelfBox holds an interface that holds a pointer to the box owner
	SelfBox struct {
		Next any
		Val  any
	}
	Locked struct {
		A, B any
		mu   chan struct{} //nolint:unused // unexported, ignored by json
	}
	Gen[T any] struct {
		A, B T
	}
	NamedIface interface{ Name() string }
)

// ----- identity (own implementation) -----

type key struct {
	p uintptr
	t reflect.Type
}

// Aliased reports whether the value reaches one container twice as encoding/json
// would write it (hidden fields are not followed): the same non-empty map, the
// same slice backing array (any window), the same non-nil pointer, or the same
// live box (struct / array larger than one word held in an interface, equal data
// word, not all-zero). The walk records identities and does not descend again,
// so it ends on any acyclic value.
func Aliased(v any) bool {
	seen := map[key]bool{}
	var dup bool
	var walk func(rv reflect.Value, boxed bool)
	walk = func(rv reflect.Value, boxed bool) {
		if dup || !rv.IsValid() {
			return
		}
		switch rv.Kind() {
		case reflect.Interface:
			if rv.IsNil() {
				return
			}
			el := rv.Elem()
			if k := el.Kind(); (k == reflect.Struct || k == reflect.Array) && el.Type().Size() > 8 && !el.IsZero() {
				kk := key{rv.InterfaceData()[1], el.Type()} //nolint:staticcheck // the oracle's own box identity
				if seen[kk] {
					dup = true
					return
				}
				seen[kk] = true
			}
			walk(el, false)
		case reflect.Pointer:
			if rv.IsNil() {
				return
			}
			kk := key{rv.Pointer(), rv.Type()}
			if rv.Type().Elem().Size() == 0 {
				return
			}
			if seen[kk] {
				dup = true
				return
			}
			seen[kk] = true
			walk(rv.Elem(), false)
		case reflect.Map:
			if rv.Len() == 0 {
				return
			}
			kk := key{rv.Pointer(), rv.Type()}
			if seen[kk] {
				dup = true
				return
			}
			seen[kk] = true
			for it := rv.MapRange(); it.Next(); {
				walk(it.Value(), false)
			}
		case reflect.Slice:
			if rv.Len() == 0 || rv.Type().Elem().Size() == 0 {
				return
			}
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				return
			}
			kk := key{rv.Pointer(), rv.Type()}
			if seen[kk] {
				dup = true
				return
			}
			seen[kk] = true
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), false)
			}
		case reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				walk(rv.Index(i), false)
			}
		case reflect.Struct:
			t := rv.Type()
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if !f.IsExported() && !f.Anonymous {
					continue
				}
				if f.Tag.Get("json") == "-" {
					continue
				}
				walk(rv.Field(i), false)
			}
		}
	}
	walk(reflect.ValueOf(&v).Elem(), false)
	return dup
}

// ----- expanded size (own implementation) -----

// Units counts the values a walker that writes one copy per path visits: one for
// every value (an interface is transparent), the elements of a non-nil pointer,
// one more per 64 bytes of each string, map key or byte slice (rounded down per
// text). It stops at cap and reports ok=false.
func Units(v any, cap int) (n int, ok bool) { return UnitsShift(v, cap, 6) }

// UnitsShift is Units with a unit of text of 1<<shift bytes (the config
// sanitizer documents 16 bytes).
func UnitsShift(v any, cap, shift int) (n int, ok bool) {
	var walk func(rv reflect.Value) bool
	walk = func(rv reflect.Value) bool {
		if n > cap {
			return false
		}
		if !rv.IsValid() {
			n++
			return true
		}
		if rv.Kind() == reflect.Interface {
			if rv.IsNil() {
				n++
				return true
			}
			return walk(rv.Elem())
		}
		n++
		switch rv.Kind() {
		case reflect.String:
			n += rv.Len() >> shift
		case reflect.Pointer:
			if !rv.IsNil() {
				return walk(rv.Elem())
			}
		case reflect.Map:
			for it := rv.MapRange(); it.Next(); {
				if it.Key().Kind() == reflect.String {
					n += it.Key().Len() >> shift
				}
				if !walk(it.Value()) {
					return false
				}
			}
		case reflect.Slice:
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				n += rv.Len() >> shift
				return true
			}
			for i := 0; i < rv.Len(); i++ {
				if !walk(rv.Index(i)) {
					return false
				}
			}
		case reflect.Array:
			for i := 0; i < rv.Len(); i++ {
				if !walk(rv.Index(i)) {
					return false
				}
			}
		case reflect.Struct:
			t := rv.Type()
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if !f.IsExported() && !f.Anonymous {
					continue
				}
				if f.Tag.Get("json") == "-" {
					continue
				}
				if !walk(rv.Field(i)) {
					return false
				}
			}
		}
		return n <= cap
	}
	ok = walk(reflect.ValueOf(&v).Elem())
	return n, ok
}

// marshalChecked is json.Marshal behind the loop check (a value that reaches
// itself through pointers alone ends the Go 1.27 encoder in a fatal error).
func marshalChecked(v any) ([]byte, error) {
	if err := cycleguard.CheckEncode(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// EncodedLen is len(json.Marshal(v)) (-1 when it cannot be encoded).
func EncodedLen(v any) int {
	b, err := marshalChecked(v)
	if err != nil {
		return -1
	}
	return len(b)
}

// ----- twin (own deep copy with fresh allocation) -----

// Twin copies v with every map, slice, pointer and box allocated fresh, so no
// two containers alias.
func Twin(v any) any {
	if v == nil {
		return nil
	}
	return twin(reflect.ValueOf(v)).Interface()
}

func twin(rv reflect.Value) reflect.Value {
	out := reflect.New(rv.Type()).Elem()
	cp(out, rv)
	return out
}

func cp(dst, src reflect.Value) {
	switch src.Kind() {
	case reflect.Interface:
		if src.IsNil() {
			return
		}
		e := twin(src.Elem())
		dst.Set(e)
	case reflect.Pointer:
		if src.IsNil() {
			return
		}
		p := reflect.New(src.Type().Elem())
		cp(p.Elem(), src.Elem())
		dst.Set(p)
	case reflect.Map:
		if src.IsNil() {
			return
		}
		m := reflect.MakeMapWithSize(src.Type(), src.Len())
		for it := src.MapRange(); it.Next(); {
			m.SetMapIndex(it.Key(), twin(it.Value()))
		}
		dst.Set(m)
	case reflect.Slice:
		if src.IsNil() {
			return
		}
		s := reflect.MakeSlice(src.Type(), src.Len(), src.Len())
		for i := 0; i < src.Len(); i++ {
			cp(s.Index(i), src.Index(i))
		}
		dst.Set(s)
	case reflect.Array:
		for i := 0; i < src.Len(); i++ {
			cp(dst.Index(i), src.Index(i))
		}
	case reflect.Struct:
		for i := 0; i < src.NumField(); i++ {
			if dst.Field(i).CanSet() {
				cp(dst.Field(i), src.Field(i))
			}
		}
	default:
		dst.Set(src)
	}
}

// ----- generator -----

// Gen builds random values with real sharing. share=false never reuses a built
// container (every child is built fresh): the "no aliasing" case.
type Generator struct {
	R     *rand.Rand
	Share bool
	Nodes int // fresh nodes left
	pool  []any
}

func (g *Generator) scalar() any {
	switch g.R.Intn(6) {
	case 0:
		return nil
	case 1:
		return g.R.Float64()
	case 2:
		return g.R.Intn(2) == 0
	case 3:
		return strings.Repeat("s", []int{0, 1, 63, 64, 65, 200}[g.R.Intn(6)])
	case 4:
		return "k"
	}
	return json.Number("12")
}

func (g *Generator) kid(depth int) any {
	if g.Nodes <= 0 || depth <= 0 {
		return g.scalar()
	}
	r := g.R.Intn(100)
	switch {
	case r < 25:
		return g.scalar()
	case r < 50 && g.Share && len(g.pool) > 0:
		return g.pool[g.R.Intn(len(g.pool))]
	}
	return g.container(depth - 1)
}

func (g *Generator) container(depth int) any {
	g.Nodes--
	k := func() any { return g.kid(depth) }
	var v any
	switch g.R.Intn(22) {
	case 0:
		m := map[string]any{}
		for i, n := 0, g.R.Intn(4); i < n; i++ {
			m[fmt.Sprintf("k%d%s", i, strings.Repeat("x", []int{0, 62, 63}[g.R.Intn(3)]))] = k()
		}
		v = m
	case 1:
		s := make([]any, g.R.Intn(4))
		for i := range s {
			s[i] = k()
		}
		v = s
	case 2:
		v = &N2{k(), k()}
	case 3:
		v = N2{k(), k()}
	case 4:
		v = [2]any{k(), k()}
	case 5:
		v = [3]any{k(), k(), k()}
	case 6:
		v = TArr{k(), k()}
	case 7:
		v = TMap{"a": k(), "b": k()}
	case 8:
		v = TSl{k(), k()}
	case 9:
		v = []N2{{k(), k()}, {k(), k()}}
	case 10:
		v = [2]N2{{k(), k()}, {k(), k()}}
	case 11:
		v = map[string]N2{"a": {k(), k()}}
	case 12:
		v = map[string]*N2{"a": {k(), k()}, "b": {k(), k()}}
	case 13:
		v = Emb{&Inner{k(), k()}}
	case 14:
		v = Emb2{&Inner{k(), k()}, k()}
	case 15:
		v = struct{ A, B any }{k(), k()}
	case 16:
		v = Tagged{A: k(), B: k(), C: k(), D: k()}
	case 17:
		v = [2][1]any{{k()}, {k()}}
	case 18:
		v = map[string][]any{"a": {k()}, "b": {k(), k()}}
	case 19:
		v = [][]any{{k()}, {k()}}
	case 20:
		v = Gen[any]{k(), k()}
	case 21:
		v = Locked{A: k(), B: k()}
	}
	g.pool = append(g.pool, v)
	return v
}

// Value builds one random value.
func (g *Generator) Value() any { return g.container(8) }

// ----- ladders -----

// Rungs are the ladder kinds: each builds the level above from below (twice).
var Rungs = map[string]func(b any) any{
	"map":       func(b any) any { return map[string]any{"a": b, "b": b} },
	"slice":     func(b any) any { return []any{b, b} },
	"ptrN2":     func(b any) any { return &N2{b, b} },
	"boxN2":     func(b any) any { return N2{b, b} },
	"arr2":      func(b any) any { return [2]any{b, b} },
	"tarr":      func(b any) any { return TArr{b, b} },
	"tmap":      func(b any) any { return TMap{"a": b, "b": b} },
	"tsl":       func(b any) any { return TSl{b, b} },
	"sliceN2":   func(b any) any { return []N2{{b, b}} },
	"arrN2":     func(b any) any { return [1]N2{{b, b}} },
	"mapN2":     func(b any) any { return map[string]N2{"a": {b, b}} },
	"mapPN2":    func(b any) any { return map[string]*N2{"a": {b, b}} },
	"emb":       func(b any) any { return Emb{&Inner{b, b}} },
	"emb2":      func(b any) any { return Emb2{&Inner{b, b}, b} },
	"anon":      func(b any) any { return struct{ A, B any }{b, b} },
	"tagged":    func(b any) any { return Tagged{A: b, B: b} },
	"tagged1":   func(b any) any { return Tagged{A: b, D: b} },
	"arrarr":    func(b any) any { return [2][1]any{{b}, {b}} },
	"mapSl":     func(b any) any { return map[string][]any{"a": {b}, "b": {b}} },
	"slSl":      func(b any) any { return [][]any{{b}, {b}} },
	"gen":       func(b any) any { return Gen[any]{b, b} },
	"locked":    func(b any) any { return Locked{A: b, B: b} },
	"mapInt":    func(b any) any { return map[int]any{1: b, 2: b} },
	"selfbox":   func(b any) any { return SelfBox{Next: b, Val: b} },
	"ptrptr":    func(b any) any { x := &N2{b, b}; return &x },
	"ptrslice":  func(b any) any { s := []any{b, b}; return &s },
	"pptrslice": func(b any) any { s := []any{b, b}; p := &s; return &p },
	"mapAny": func(b any) any {
		return map[string]any{"a": []any{b}, "b": map[string]any{"c": b}}
	},
	"boxMaps": func(b any) any { return [2]map[string]any{{"k": b}, {"k": b}} },
	"boxNE":   func(b any) any { return struct{ A, B NamedIfaceHolder }{NamedIfaceHolder{b}, NamedIfaceHolder{b}} },
	"anyArrPtr": func(b any) any {
		return [2]*N2{{b, nil}, {b, nil}}
	},
}

// NamedIfaceHolder is a struct that holds an interface.
type NamedIfaceHolder struct{ V any }

// Ladder builds depth levels of fan references to the level below (fan 2 or 3
// by repeating the rung's reference: rungs write 2 references; fan 3 wraps the
// level in a slice of three).
func Ladder(rung string, depth, fan int) any {
	f := Rungs[rung]
	var cur any = "leaf"
	for i := 0; i < depth; i++ {
		cur = f(cur)
		if fan == 3 {
			cur = []any{cur, cur, cur}
		}
	}
	return cur
}

// TypedLadder is a ladder of *TP (no interface anywhere).
func TypedLadder(depth int) *TP {
	cur := &TP{}
	for i := 0; i < depth; i++ {
		cur = &TP{cur, cur}
	}
	return cur
}
