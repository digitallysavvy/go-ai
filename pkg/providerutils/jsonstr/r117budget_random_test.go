package jsonstr

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"strconv"
	"testing"
)

// Round 117: StdMarshalOmittingUnsupported against encoding/json over seeded
// random TYPES (r115redact_diff_test.go builds types by a fixed set of
// constructors; this one composes them freely). Every type is a struct made
// with reflect.StructOf (random field names, tags, anonymous exported struct
// members, a member that holds an interface so the walker runs) over scalars,
// the marshaler zoo (json.Marshaler and encoding.TextMarshaler on value and
// pointer receivers, as value, pointer, slice element, map value and map key),
// slices, arrays, maps, pointers and interfaces. The twin type adds nothing:
// the reference is json.Marshal of the same value; the variant with func / chan
// members adds exported func and chan fields (nil, or set) that the twin does
// not have. The value is encoded in every position (r115Contexts: root,
// pointer, interface, map value, slice and array element, struct field behind a
// pointer and by value): addressability decides which marshaler runs.

type r117MV struct{ N int }

func (m r117MV) MarshalJSON() ([]byte, error) { return []byte(`{"mv":` + strconv.Itoa(m.N) + `}`), nil }

type r117MP struct{ N int }

func (m *r117MP) MarshalJSON() ([]byte, error) {
	if m == nil {
		return []byte(`"nilmp"`), nil
	}
	return []byte(`{"mp":` + strconv.Itoa(m.N) + `}`), nil
}

type r117TV string

func (s r117TV) MarshalText() ([]byte, error) { return []byte("tv:" + string(s)), nil }

type r117TP string

func (s *r117TP) MarshalText() ([]byte, error) {
	if s == nil {
		return []byte("nil"), nil
	}
	return []byte("tp:" + string(*s)), nil
}

type r117IntV int

func (i r117IntV) MarshalJSON() ([]byte, error) {
	return []byte(`"i` + strconv.Itoa(int(i)) + `"`), nil
}

// method-free exported struct types that StructOf accepts as embedded fields
type R117EA struct {
	X int
	Y string `json:"y,omitempty"`
}
type R117EB struct {
	X int    `json:"X"`
	W string `json:"w,omitzero"`
}
type R117EC struct {
	Any any
	Q   *int `json:"q,omitempty"`
}

type r117Gen struct {
	rng *rand.Rand
	n   int
}

var r117Tags = []string{"", "", "", `json:"a"`, `json:"b,omitempty"`, `json:",omitempty"`, `json:"c,omitzero"`, `json:",omitzero"`, `json:"d,string"`, `json:"-"`, `json:"-,"`, `json:"X"`, `json:"y"`, `json:",string"`, `json:"e,omitempty,string"`}
var r117Scalars = []reflect.Type{
	reflect.TypeOf(0), reflect.TypeOf(""), reflect.TypeOf(true), reflect.TypeOf(1.5), reflect.TypeOf(uint8(0)), reflect.TypeOf(int64(0)),
	reflect.TypeOf(r117MV{}), reflect.TypeOf(r117MP{}), reflect.TypeOf(r117TV("")), reflect.TypeOf(r117TP("")), reflect.TypeOf(r117IntV(0)),
	reflect.TypeOf(&r117MV{}), reflect.TypeOf(&r117MP{}), reflect.TypeOf((*r117TV)(nil)), reflect.TypeOf((*r117TP)(nil)),
	reflect.TypeOf([]byte(nil)), reflect.TypeOf(json.RawMessage(nil)), reflect.TypeOf(json.Number("")),
}
var r117Embeds = []reflect.Type{reflect.TypeOf(R117EA{}), reflect.TypeOf(R117EB{}), reflect.TypeOf(R117EC{})}
var r117AnyT = reflect.TypeOf((*any)(nil)).Elem()

func (g *r117Gen) typ(depth int) reflect.Type {
	g.n++
	if depth <= 0 {
		return r117Scalars[g.rng.Intn(len(r117Scalars))]
	}
	switch g.rng.Intn(11) {
	case 0, 1:
		return r117Scalars[g.rng.Intn(len(r117Scalars))]
	case 2:
		return reflect.SliceOf(g.typ(depth - 1))
	case 3:
		return reflect.ArrayOf(1+g.rng.Intn(2), g.typ(depth-1))
	case 4:
		keys := []reflect.Type{reflect.TypeOf(""), reflect.TypeOf(0), reflect.TypeOf(r117TV("")), reflect.TypeOf(r117TP("")), reflect.TypeOf(uint8(0))}
		return reflect.MapOf(keys[g.rng.Intn(len(keys))], g.typ(depth-1))
	case 5:
		return reflect.PointerTo(g.typ(depth - 1))
	case 6:
		return r117AnyT
	default:
		return g.structT(depth-1, false)
	}
}

// structT builds a struct type; withFuncs adds func / chan members.
func (g *r117Gen) structT(depth int, withFuncs bool) reflect.Type {
	n := 1 + g.rng.Intn(4)
	var fs []reflect.StructField
	for i := 0; i < n; i++ {
		f := reflect.StructField{Name: "F" + strconv.Itoa(i), Type: g.typ(depth), Tag: reflect.StructTag(r117Tags[g.rng.Intn(len(r117Tags))])}
		fs = append(fs, f)
	}
	if g.rng.Intn(3) == 0 { // an anonymous exported struct (or pointer to one)
		e := r117Embeds[g.rng.Intn(len(r117Embeds))]
		tag := ""
		if g.rng.Intn(3) == 0 {
			tag = r117Tags[g.rng.Intn(len(r117Tags))]
		}
		if g.rng.Intn(2) == 0 {
			fs = append(fs, reflect.StructField{Name: e.Name(), Type: e, Anonymous: true, Tag: reflect.StructTag(tag)})
		} else {
			fs = append(fs, reflect.StructField{Name: e.Name(), Type: reflect.PointerTo(e), Anonymous: true, Tag: reflect.StructTag(tag)})
		}
	}
	fs = append(fs, reflect.StructField{Name: "Any", Type: r117AnyT}) // the walker runs
	return r117StructOf(fs)
}

// r117StructOf is reflect.StructOf for a field list that may be refused (a
// duplicate json name is allowed by reflect; an embedded pointer with methods is not).
func r117StructOf(fs []reflect.StructField) (t reflect.Type) {
	defer func() {
		if recover() != nil {
			t = reflect.TypeOf(struct{ Any any }{})
		}
	}()
	return reflect.StructOf(fs)
}

func (g *r117Gen) val(t reflect.Type, depth int) reflect.Value {
	v := reflect.New(t).Elem()
	if g.rng.Intn(5) == 0 || depth <= 0 { // the zero value: omitempty / omitzero
		return v
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(g.rng.Intn(5)))
	case reflect.Uint8:
		v.SetUint(uint64(g.rng.Intn(5)))
	case reflect.String:
		if t == reflect.TypeOf(json.Number("")) {
			v.SetString(strconv.Itoa(g.rng.Intn(100)))
		} else {
			v.SetString([]string{"", "a", "<b>&", " x", "é"}[g.rng.Intn(5)])
		}
	case reflect.Bool:
		v.SetBool(g.rng.Intn(2) == 0)
	case reflect.Float64:
		v.SetFloat([]float64{0, 1.5, -2, 1e21}[g.rng.Intn(4)])
	case reflect.Slice:
		if t == reflect.TypeOf(json.RawMessage(nil)) {
			v.SetBytes([]byte(`{"r":1}`))
			break
		}
		n := g.rng.Intn(3)
		s := reflect.MakeSlice(t, n, n)
		for i := 0; i < n; i++ {
			s.Index(i).Set(g.val(t.Elem(), depth-1))
		}
		v.Set(s)
	case reflect.Array:
		for i := 0; i < t.Len(); i++ {
			v.Index(i).Set(g.val(t.Elem(), depth-1))
		}
	case reflect.Map:
		m := reflect.MakeMap(t)
		for i, n := 0, g.rng.Intn(3); i < n; i++ {
			var k reflect.Value
			switch t.Key().Kind() {
			case reflect.Int:
				k = reflect.New(t.Key()).Elem()
				k.SetInt(int64(i))
			case reflect.Uint8:
				k = reflect.New(t.Key()).Elem()
				k.SetUint(uint64(i))
			default:
				k = reflect.New(t.Key()).Elem()
				k.SetString("k" + strconv.Itoa(i))
			}
			m.SetMapIndex(k, g.val(t.Elem(), depth-1))
		}
		v.Set(m)
	case reflect.Pointer:
		p := reflect.New(t.Elem())
		p.Elem().Set(g.val(t.Elem(), depth-1))
		v.Set(p)
	case reflect.Interface:
		inner := g.typ(1)
		if inner.Kind() == reflect.Interface {
			break
		}
		v.Set(g.val(inner, depth-1))
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			if t.Field(i).IsExported() {
				v.Field(i).Set(g.val(t.Field(i).Type, depth-1))
			}
		}
	}
	return v
}

func r117Marshal(v any) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return json.Marshal(v)
}

// r117WithFuncs returns the type with func and chan members added, and a value
// of it equal to v with those members set or nil.
func r117WithFuncs(g *r117Gen, v reflect.Value) (reflect.Value, bool) {
	t := v.Type()
	if t.Kind() != reflect.Struct {
		return v, false
	}
	var fs []reflect.StructField
	for i := 0; i < t.NumField(); i++ {
		fs = append(fs, t.Field(i))
	}
	fs = append(fs,
		reflect.StructField{Name: "ZFn", Type: reflect.TypeOf(func() {})},
		reflect.StructField{Name: "ZCh", Type: reflect.TypeOf(make(chan int)), Tag: `json:"zc,omitempty"`})
	nt := r117StructOf(fs)
	if nt.NumField() != len(fs) {
		return v, false
	}
	nv := reflect.New(nt).Elem()
	for i := 0; i < t.NumField(); i++ {
		nv.Field(i).Set(v.Field(i))
	}
	if g.rng.Intn(2) == 0 {
		nv.FieldByName("ZFn").Set(reflect.ValueOf(func() {}))
		nv.FieldByName("ZCh").Set(reflect.MakeChan(reflect.TypeOf(make(chan int)), 0))
	}
	return nv, true
}

func TestR117budgetRandomTypesDifferentialWithEncodingJSON(t *testing.T) {
	seeds, perSeed := 6, 1200
	if r115RaceOn {
		seeds, perSeed = 3, 300
	}
	cases, withFuncs, fails := 0, 0, 0
	for seed := 0; seed < seeds; seed++ {
		g := &r117Gen{rng: rand.New(rand.NewSource(int64(1170 + seed)))}
		for i := 0; i < perSeed; i++ {
			typ := g.structT(3, false)
			for rep := 0; rep < 2; rep++ {
				v := g.val(typ, 4)
				vf, hasF := r117WithFuncs(g, v)
				if hasF {
					withFuncs++
				}
				for _, c := range r115Contexts(vf, v) { // value with the func members, twin without
					cases++
					want, werr := r117Marshal(c.twinV)
					got, gerr := StdMarshalOmittingUnsupported(c.val)
					if (werr != nil) != (gerr != nil) || (werr == nil && string(want) != string(got)) {
						if fails++; fails <= 12 {
							t.Errorf("seed %d #%d %s %v: encoding/json=%q err=%v / ours=%q err=%v", seed, i, c.name, vf.Type(), want, werr, got, gerr)
						}
					}
				}
			}
		}
	}
	t.Logf("%d cases, %d with func / chan members, %d failures", cases, withFuncs, fails)
	if cases < 20000 && !r115RaceOn {
		t.Fatalf("generator too small: %d", cases)
	}
	_ = reflect.TypeOf
}
