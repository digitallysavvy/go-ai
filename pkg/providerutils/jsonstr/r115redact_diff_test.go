package jsonstr

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Round 115 exhaustive differential of StdMarshalOmittingUnsupported against
// encoding/json. Type expressions are generated programmatically: leaves
// (scalars, byte slices, json.Number / RawMessage, time, types with value and
// pointer receiver MarshalJSON / MarshalText, big.Int) are composed by every
// constructor (pointer, slice, array, map with each key kind, interface-held
// value, struct with every tag shape, struct of two fields with every pair of
// tag shapes, struct with an embedded struct) up to three levels. Every
// expression is encoded as the root value, as the root pointer (addressable
// below), inside a struct behind a pointer, in a slice, in a map and in an
// interface, with zero and populated values. Output bytes and error-ness must
// equal encoding/json's. For func / chan members the oracle is encoding/json
// on a twin value from which they were removed (a twin type built beside the
// real one).

type r115Node struct {
	desc string
	typ  reflect.Type
	twin reflect.Type
	// build returns a value of typ and of twin, populated (sel 1) or zero (0).
	build func(sel int) (reflect.Value, reflect.Value)
}

type r115ValM int

func (r115ValM) MarshalJSON() ([]byte, error) { return []byte(`{"m":"v"}`), nil }

type r115PtrM struct{ N int }

func (*r115PtrM) MarshalJSON() ([]byte, error) { return []byte(`"p"`), nil }

type r115ValT string

func (r115ValT) MarshalText() ([]byte, error) { return []byte("t<&>"), nil }

type r115PtrT struct{ N int }

func (*r115PtrT) MarshalText() ([]byte, error) { return []byte("pt"), nil }

type r115KeyT struct{ N int }

func (k r115KeyT) MarshalText() ([]byte, error) { return []byte(fmt.Sprint("k", k.N)), nil }

type r115PtrKeyT struct{ N int }

func (k *r115PtrKeyT) MarshalText() ([]byte, error) { return []byte("pk"), nil }

type r115ErrM int

func (r115ErrM) MarshalJSON() ([]byte, error) { return nil, fmt.Errorf("marshal error") }

type r115BadM int

func (r115BadM) MarshalJSON() ([]byte, error) { return []byte(`{`), nil }

type r115PanicM int

func (r115PanicM) MarshalJSON() ([]byte, error) { panic("r115 marshaler panic") }

type r115ErrT string

func (r115ErrT) MarshalText() ([]byte, error) { return nil, fmt.Errorf("text error") }

type r115Named string
type r115Plain struct {
	A int    `json:"a"`
	B string `json:"b,omitempty"`
}

func r115Leaves() []r115Node {
	leaf := func(desc string, zero, full interface{}) r115Node {
		t := reflect.TypeOf(zero)
		return r115Node{desc: desc, typ: t, twin: t, build: func(sel int) (reflect.Value, reflect.Value) {
			v := reflect.ValueOf(zero)
			if sel == 1 {
				v = reflect.ValueOf(full)
			}
			return v, v
		}}
	}
	return []r115Node{
		leaf("bool", false, true), leaf("int", 0, -7), leaf("uint8", uint8(0), uint8(200)), leaf("float", 0.0, 1.5e21),
		leaf("nan", 0.0, math.NaN()), leaf("string", "", "a<b>& \xff\"\\"), leaf("named", r115Named(""), r115Named("n")),
		leaf("bytes", []byte(nil), []byte("hi")), leaf("number", json.Number(""), json.Number("1.50")),
		leaf("badnumber", json.Number(""), json.Number("abc")), leaf("raw", json.RawMessage(nil), json.RawMessage(`{"a" : 1}`)),
		leaf("badraw", json.RawMessage(nil), json.RawMessage(`{`)), leaf("time", time.Time{}, time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC)),
		leaf("valM", r115ValM(0), r115ValM(3)), leaf("ptrM", r115PtrM{}, r115PtrM{N: 2}), leaf("valT", r115ValT(""), r115ValT("x")),
		leaf("ptrT", r115PtrT{}, r115PtrT{N: 1}), leaf("bigint", big.Int{}, *big.NewInt(1 << 40)), leaf("plain", r115Plain{}, r115Plain{A: 1, B: "b"}),
		leaf("complex", complex(0, 0), complex(1, 2)), leaf("errM", r115ErrM(0), r115ErrM(1)), leaf("badM", r115BadM(0), r115BadM(1)),
		leaf("panicM", r115PanicM(0), r115PanicM(1)), leaf("errT", r115ErrT(""), r115ErrT("x")), leaf("uint64", uint64(0), uint64(math.MaxUint64)),
		leaf("float32", float32(0), float32(0.1)), leaf("emptystruct", struct{}{}, struct{}{}),
	}
}

func r115Tags() []string {
	return []string{"", `json:"n"`, `json:"n,omitempty"`, `json:",omitempty"`, `json:"n,omitzero"`, `json:"n,string"`, `json:",string"`,
		`json:"-"`, `json:"-,"`, `json:"n,omitempty,string"`, `json:"n,omitzero,string"`, `json:"é<"`}
}

func r115ShortTags() []string {
	return []string{"", `json:"n,string"`, `json:"n,omitempty"`, `json:"-"`}
}

var r115AnyT = reflect.TypeOf((*interface{})(nil)).Elem()

func r115Wrap(v reflect.Value, t reflect.Type) reflect.Value {
	if v.Type() == t {
		return v
	}
	o := reflect.New(t).Elem()
	o.Set(v)
	return o
}

// r115Constructors composes one level. tags limits the struct tag shapes.
func r115Constructors(n r115Node, tags []string, pairTags bool) []r115Node {
	var out []r115Node
	str := reflect.TypeOf("")
	add := func(desc string, typ, twin reflect.Type, build func(sel int) (reflect.Value, reflect.Value)) {
		out = append(out, r115Node{desc: desc + "(" + n.desc + ")", typ: typ, twin: twin, build: build})
	}
	// pointer (nil and set)
	add("ptr", reflect.PointerTo(n.typ), reflect.PointerTo(n.twin), func(sel int) (reflect.Value, reflect.Value) {
		if sel == 0 {
			return reflect.Zero(reflect.PointerTo(n.typ)), reflect.Zero(reflect.PointerTo(n.twin))
		}
		v, tv := n.build(1)
		p, tp := reflect.New(n.typ), reflect.New(n.twin)
		p.Elem().Set(v)
		tp.Elem().Set(tv)
		return p, tp
	})
	// interface-held value
	add("any", r115AnyT, r115AnyT, func(sel int) (reflect.Value, reflect.Value) {
		v, tv := n.build(sel)
		return r115Wrap(v, r115AnyT), r115Wrap(tv, r115AnyT)
	})
	// slice (nil / two elements), array of two
	add("slice", reflect.SliceOf(n.typ), reflect.SliceOf(n.twin), func(sel int) (reflect.Value, reflect.Value) {
		if sel == 0 {
			return reflect.Zero(reflect.SliceOf(n.typ)), reflect.Zero(reflect.SliceOf(n.twin))
		}
		s, ts := reflect.MakeSlice(reflect.SliceOf(n.typ), 2, 2), reflect.MakeSlice(reflect.SliceOf(n.twin), 2, 2)
		for i := 0; i < 2; i++ {
			v, tv := n.build(i)
			s.Index(i).Set(v)
			ts.Index(i).Set(tv)
		}
		return s, ts
	})
	add("array", reflect.ArrayOf(2, n.typ), reflect.ArrayOf(2, n.twin), func(sel int) (reflect.Value, reflect.Value) {
		a, ta := reflect.New(reflect.ArrayOf(2, n.typ)).Elem(), reflect.New(reflect.ArrayOf(2, n.twin)).Elem()
		for i := 0; i < 2; i++ {
			v, tv := n.build(sel * (1 - i%2 + i))
			a.Index(i).Set(v)
			ta.Index(i).Set(tv)
		}
		return a, ta
	})
	// maps: string key, int key, uint8 key, text-marshaler key (value and pointer receiver), bool key (an error)
	for _, kt := range []reflect.Type{str, reflect.TypeOf(0), reflect.TypeOf(uint8(0)), reflect.TypeOf(r115KeyT{}), reflect.TypeOf(&r115PtrKeyT{}), reflect.TypeOf(r115Named("")), reflect.TypeOf(true), reflect.TypeOf(1.5)} {
		kt := kt
		mt, mtw := reflect.MapOf(kt, n.typ), reflect.MapOf(kt, n.twin)
		add("map["+kt.String()+"]", mt, mtw, func(sel int) (reflect.Value, reflect.Value) {
			if sel == 0 {
				return reflect.Zero(mt), reflect.Zero(mtw)
			}
			m, tm := reflect.MakeMap(mt), reflect.MakeMap(mtw)
			for i, k := range r115Keys(kt) {
				v, tv := n.build(i % 2)
				m.SetMapIndex(k, v)
				tm.SetMapIndex(k, tv)
			}
			return m, tm
		})
	}
	// struct with one field per tag shape
	for _, tag := range tags {
		tag := tag
		st := func(ft reflect.Type) reflect.Type {
			return reflect.StructOf([]reflect.StructField{{Name: "F", Type: ft, Tag: reflect.StructTag(tag)}, {Name: "Z", Type: reflect.TypeOf(0), Tag: `json:"z,omitempty"`}, {Name: "Any", Type: r115AnyT}})
		}
		add("struct{"+tag+"}", st(n.typ), st(n.twin), func(sel int) (reflect.Value, reflect.Value) {
			v, tv := n.build(sel)
			s, ts := reflect.New(st(n.typ)).Elem(), reflect.New(st(n.twin)).Elem()
			s.Field(0).Set(v)
			ts.Field(0).Set(tv)
			return s, ts
		})
	}
	// struct of two fields, every pair of tag shapes (name conflicts and all)
	if pairTags {
		for _, t1 := range tags {
			for _, t2 := range tags {
				t1, t2 := t1, t2
				st := func(ft reflect.Type) reflect.Type {
					return reflect.StructOf([]reflect.StructField{{Name: "F", Type: ft, Tag: reflect.StructTag(t1)}, {Name: "G", Type: ft, Tag: reflect.StructTag(t2)}, {Name: "Any", Type: r115AnyT}})
				}
				add("struct2{"+t1+"|"+t2+"}", st(n.typ), st(n.twin), func(sel int) (reflect.Value, reflect.Value) {
					s, ts := reflect.New(st(n.typ)).Elem(), reflect.New(st(n.twin)).Elem()
					for i := 0; i < 2; i++ {
						v, tv := n.build(sel * (1 - i))
						s.Field(i).Set(v)
						ts.Field(i).Set(tv)
					}
					return s, ts
				})
			}
		}
	}
	// func / chan decorations: the twin lacks them.
	fn, ch := reflect.TypeOf(func() {}), reflect.TypeOf((chan int)(nil))
	pfn := reflect.PointerTo(fn)
	for _, tag := range []string{"", `json:"n,string"`, `json:"n,omitempty"`} {
		tag := tag
		st := reflect.StructOf([]reflect.StructField{{Name: "F", Type: n.typ, Tag: reflect.StructTag(tag)}, {Name: "Fn", Type: fn}, {Name: "Ch", Type: ch, Tag: `json:"c,omitempty"`}, {Name: "PF", Type: pfn}, {Name: "FS", Type: fn, Tag: `json:"fs,string"`}, {Name: "A", Type: r115AnyT, Tag: `json:"A,omitempty"`}})
		tw := reflect.StructOf([]reflect.StructField{{Name: "F", Type: n.twin, Tag: reflect.StructTag(tag)}, {Name: "A", Type: r115AnyT, Tag: `json:"A,omitempty"`}})
		add("funcstruct{"+tag+"}", st, tw, func(sel int) (reflect.Value, reflect.Value) {
			v, tv := n.build(sel)
			s, ts := reflect.New(st).Elem(), reflect.New(tw).Elem()
			s.Field(0).Set(v)
			ts.Field(0).Set(tv)
			f := func() {}
			s.Field(1).Set(reflect.ValueOf(f))
			s.Field(3).Set(reflect.ValueOf(&f))
			s.Field(4).Set(reflect.ValueOf(f))
			if sel == 1 {
				s.Field(2).Set(reflect.MakeChan(ch, 0))
				s.Field(5).Set(r115Wrap(reflect.ValueOf(f), r115AnyT))
			}
			return s, ts
		})
	}
	mapAny := reflect.TypeOf(map[string]interface{}{})
	add("funcmap", mapAny, mapAny, func(sel int) (reflect.Value, reflect.Value) {
		v, tv := n.build(sel)
		f := func() {}
		m := map[string]interface{}{"k": v.Interface(), "f": f, "c": make(chan int), "pf": &f}
		tm := map[string]interface{}{"k": tv.Interface()}
		return reflect.ValueOf(m), reflect.ValueOf(tm)
	})
	sliceAny := reflect.TypeOf([]interface{}{})
	add("funcslice", sliceAny, sliceAny, func(sel int) (reflect.Value, reflect.Value) {
		v, tv := n.build(sel)
		f := func() {}
		return reflect.ValueOf([]interface{}{v.Interface(), f, make(chan int), &f}), reflect.ValueOf([]interface{}{tv.Interface(), nil, nil, nil})
	})
	arrAny := reflect.TypeOf([2]interface{}{})
	add("funcarray", arrAny, arrAny, func(sel int) (reflect.Value, reflect.Value) {
		v, tv := n.build(sel)
		f := func() {}
		return reflect.ValueOf([2]interface{}{v.Interface(), f}), reflect.ValueOf([2]interface{}{tv.Interface(), nil})
	})
	return out
}

func r115Keys(kt reflect.Type) []reflect.Value {
	switch {
	case kt.Kind() == reflect.String:
		return []reflect.Value{reflect.ValueOf("b").Convert(kt), reflect.ValueOf("a<").Convert(kt)}
	case kt == reflect.TypeOf(r115KeyT{}):
		return []reflect.Value{reflect.ValueOf(r115KeyT{2}), reflect.ValueOf(r115KeyT{1})}
	case kt == reflect.TypeOf(&r115PtrKeyT{}):
		return []reflect.Value{reflect.ValueOf(&r115PtrKeyT{})}
	case kt.Kind() == reflect.Bool:
		return []reflect.Value{reflect.ValueOf(true)}
	case kt.Kind() == reflect.Float64:
		return []reflect.Value{reflect.ValueOf(1.5)}
	case kt.Kind() == reflect.Uint8:
		return []reflect.Value{reflect.ValueOf(uint8(10)), reflect.ValueOf(uint8(2))}
	}
	return []reflect.Value{reflect.ValueOf(10), reflect.ValueOf(-2)}
}

func r115Marshal(v interface{}) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return json.Marshal(v)
}

// r115Contexts gives the value in every position it can be reached from.
func r115Contexts(v, tv reflect.Value) []struct {
	name       string
	val, twinV interface{}
} {
	var out []struct {
		name       string
		val, twinV interface{}
	}
	add := func(name string, a, b interface{}) {
		out = append(out, struct {
			name       string
			val, twinV interface{}
		}{name, a, b})
	}
	add("root", v.Interface(), tv.Interface())
	p, tp := reflect.New(v.Type()), reflect.New(tv.Type())
	p.Elem().Set(v)
	tp.Elem().Set(tv)
	add("rootptr", p.Interface(), tp.Interface())
	add("inany", []interface{}{v.Interface()}, []interface{}{tv.Interface()})
	add("inmap", map[string]interface{}{"k": v.Interface()}, map[string]interface{}{"k": tv.Interface()})
	// a struct reached through a pointer holding the value as an addressable field
	st := reflect.StructOf([]reflect.StructField{{Name: "V", Type: v.Type()}, {Name: "A", Type: r115AnyT}})
	tst := reflect.StructOf([]reflect.StructField{{Name: "V", Type: tv.Type()}, {Name: "A", Type: r115AnyT}})
	sp, tsp := reflect.New(st), reflect.New(tst)
	sp.Elem().Field(0).Set(v)
	tsp.Elem().Field(0).Set(tv)
	add("structptr", sp.Interface(), tsp.Interface())
	add("structval", sp.Elem().Interface(), tsp.Elem().Interface())
	// slice / array elements are addressable
	sl, tsl := reflect.MakeSlice(reflect.SliceOf(v.Type()), 1, 1), reflect.MakeSlice(reflect.SliceOf(tv.Type()), 1, 1)
	sl.Index(0).Set(v)
	tsl.Index(0).Set(tv)
	add("typedslice", sl.Interface(), tsl.Interface())
	ap, tap := reflect.New(reflect.ArrayOf(1, v.Type())), reflect.New(reflect.ArrayOf(1, tv.Type()))
	ap.Elem().Index(0).Set(v)
	tap.Elem().Index(0).Set(tv)
	add("arrayptr", ap.Interface(), tap.Interface())
	add("arrayval", ap.Elem().Interface(), tap.Elem().Interface())
	return out
}

func r115Check(t *testing.T, fails *int, label string, val, twin interface{}, hasFunc bool) {
	t.Helper()
	want, werr := r115Marshal(twin)
	got, gerr := StdMarshalOmittingUnsupported(val)
	if (werr != nil) != (gerr != nil) || (werr == nil && string(want) != string(got)) {
		if *fails++; *fails < 25 {
			t.Errorf("%s: std(twin)=%q err=%v / ours=%q err=%v", label, want, werr, got, gerr)
		}
	}
}

func TestR115redactGeneratedDifferential(t *testing.T) {
	cases, fails := 0, 0
	run := func(n r115Node) {
		for sel := 0; sel < 2; sel++ {
			v, tv := n.build(sel)
			hasFunc := n.typ != n.twin
			for _, c := range r115Contexts(v, tv) {
				cases++
				r115Check(t, &fails, fmt.Sprintf("%s sel=%d %s", n.desc, sel, c.name), c.val, c.twinV, hasFunc)
			}
		}
	}
	level1 := []r115Node{}
	for _, leaf := range r115Leaves() {
		run(leaf)
		for _, n := range r115Constructors(leaf, r115Tags(), true) {
			level1 = append(level1, n)
			run(n)
		}
	}
	level2 := []r115Node{}
	for i1, n1 := range level1 {
		// Every third node of the first level (every fifteenth under the race
		// detector, which makes the full set too slow; the plain run covers
		// it): the constructors repeat at each level.
		if i1%3 != 0 || (r115RaceOn && i1%15 != 0) {
			continue
		}
		// Pair tags only over interface-held values (the walker's field
		// resolution is exercised by any field type; the pairs multiply).
		for _, n := range r115Constructors(n1, r115ShortTags(), n1.typ.Kind() == reflect.Interface) {
			level2 = append(level2, n)
			run(n)
		}
	}
	// Third level: every constructor over a sample of the second level.
	for i, n2 := range level2 {
		if i%1500 != 0 {
			continue
		}
		for _, n := range r115Constructors(n2, []string{"", `json:"n,string"`}, false) {
			run(n)
		}
	}
	t.Logf("%d generated cases", cases)
	if cases < 100000 {
		t.Fatalf("generator too small: %d cases", cases)
	}
	_ = strings.Repeat
}

// The embedding matrix: every embedded type (exported / unexported struct,
// with and without value / pointer receiver MarshalJSON / MarshalText,
// scalars) as a value and as a pointer, with every tag shape on the embedded
// field, beside same-name fields (untagged / tagged), a second embedded
// struct at the same depth (untagged / tagged) and one a level deeper; zero
// and populated values, as the root, behind a pointer, in an interface slice
// and in a map. All carry an interface member so the walker runs.
func TestR115redactEmbeddingMatrix(t *testing.T) {
	cases, fails := 0, 0
	for i, v := range r115EmbeddingCases() {
		rv := reflect.ValueOf(v)
		for _, c := range r115Contexts(rv, rv) {
			cases++
			r115Check(t, &fails, fmt.Sprintf("%d %T %s", i, v, c.name), c.val, c.val, false)
		}
	}
	t.Logf("%d embedding cases", cases)
	if cases < 20000 {
		t.Fatalf("only %d cases", cases)
	}
}

// Embedded struct fields (StructOf allows those of method-free exported
// types) against sibling fields, every pair of tag shapes: the cases go vet
// does not let the generated source declare (same explicit name twice).
func TestR115redactEmbeddingTagPairs(t *testing.T) {
	cases, fails := 0, 0
	embeds := []reflect.Type{reflect.TypeOf(R115EA{}), reflect.TypeOf(R115EB{}), reflect.TypeOf(&R115EA{})}
	siblings := []reflect.Type{reflect.TypeOf(""), reflect.TypeOf(R115EB{}), reflect.TypeOf(&R115EB{}), r115AnyT}
	for _, et := range embeds {
		for _, t1 := range r115Tags() {
			for _, st := range siblings {
				for _, t2 := range r115Tags() {
					typ := reflect.StructOf([]reflect.StructField{
						{Name: et.String()[strings.LastIndex(et.String(), ".")+1:], Type: et, Anonymous: true, Tag: reflect.StructTag(t1)},
						{Name: "X", Type: st, Tag: reflect.StructTag(t2)},
						{Name: "Any", Type: r115AnyT},
					})
					v := reflect.New(typ).Elem()
					for pass := 0; pass < 2; pass++ {
						if pass == 1 {
							v.Field(0).Set(reflect.New(et).Elem())
							if et.Kind() == reflect.Pointer {
								v.Field(0).Set(reflect.New(et.Elem()))
							}
							v.Field(2).Set(reflect.ValueOf(5))
						}
						for _, c := range r115Contexts(v, v) {
							cases++
							r115Check(t, &fails, fmt.Sprintf("%s %q %s %q pass %d %s", et, t1, st, t2, pass, c.name), c.val, c.val, false)
						}
					}
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}
