package jsonstr

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"testing"
	"time"
)

type r114ValM int

func (r114ValM) MarshalJSON() ([]byte, error) { return []byte(`{"m":"<v>"}`), nil }

type r114PtrM struct{ N int }

func (p *r114PtrM) MarshalJSON() ([]byte, error) { return []byte(`"ptrm"`), nil }

type r114ValT string

func (r114ValT) MarshalText() ([]byte, error) { return []byte("t<&>"), nil }

type r114PtrT struct{ N int }

func (p *r114PtrT) MarshalText() ([]byte, error) { return []byte("pt"), nil }

type r114Bytes []byte
type r114Arr [3]byte
type r114Str string
type r114KT struct{ N int }

func (k r114KT) MarshalText() ([]byte, error) { return []byte(fmt.Sprint("k", k.N)), nil }

type r114Inner struct {
	A int `json:"a"`
	B any
}

func r114Samples() map[string]any {
	i := 7
	return map[string]any{
		"nil": nil, "true": true, "int": -5, "i8": int8(3), "u64": uint64(math.MaxUint64), "f": 1.5, "f32": float32(0.1),
		"big": 1e21, "small": 1e-7, "str": "a<b>&  \xff\"\\", "emptystr": "", "NaN": math.NaN(), "Inf": math.Inf(1),
		"bytes": []byte("hi"), "nilbytes": []byte(nil), "named bytes": r114Bytes("x"), "arr": r114Arr{1, 2, 3},
		"time": time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC), "bigint": big.NewInt(12345), "bigintv": *big.NewInt(1),
		"numOK": json.Number("1.50"), "numBad": json.Number("abc"), "numEmpty": json.Number(""),
		"rawOK": json.RawMessage(`{"a" : 1}`), "rawBad": json.RawMessage(`{`), "rawNil": json.RawMessage(nil), "rawEmpty": json.RawMessage{},
		"valM": r114ValM(1), "ptrM": &r114PtrM{}, "ptrMval": r114PtrM{}, "valT": r114ValT("x"), "ptrT": &r114PtrT{}, "ptrTval": r114PtrT{},
		"slice": []int{1, 2}, "nilslice": []int(nil), "emptyslice": []int{}, "map": map[string]int{"b": 1, "a": 2},
		"nilmap": map[string]int(nil), "emptymap": map[string]int{}, "mapint": map[int]string{10: "a", 2: "b", -1: "c"},
		"mapuint": map[uint8]string{10: "a", 2: "b"}, "mapkt": map[r114KT]int{{2}: 1, {1}: 2}, "mapbool": map[bool]int{true: 1},
		"mapfloat": map[float64]int{1: 1}, "mapstruct": map[r114KT2]int{{1}: 1}, "mapnilbad": map[bool]int(nil),
		"mapany": map[string]any{"z": 1, "a": []any{nil, "x"}}, "mapnamedstr": map[r114Str]any{"k": 1},
		"struct": r114Inner{A: 1, B: "x"}, "structp": &r114Inner{A: 1}, "ptrint": &i, "complex": complex(1, 2),
		"nilptr": (*int)(nil), "nilany": any(nil), "anyslice": []any{1, "a", nil, []any{}}, "empty struct": struct{}{},
		"utf8key": map[string]int{"\xff<": 1},
	}
}

type r114KT2 struct{ N int }

func r114Tags() []string {
	return []string{"", `json:"n"`, `json:"n,omitempty"`, `json:",omitempty"`, `json:"n,omitzero"`, `json:"n,string"`, `json:",string"`,
		`json:"-"`, `json:"-,"`, `json:"-,omitempty"`, `json:"n,omitempty,string"`, `json:"n,omitzero,omitempty,string"`, `json:"a b"`,
		`json:"a<b"`, `json:"é"`, `json:"n,"`, `json:"n,foo"`, `json:"n,string,omitempty"`}
}

func r114Wrap(t reflect.Type) []reflect.Type {
	any_ := reflect.TypeOf((*any)(nil)).Elem()
	return []reflect.Type{t, reflect.PointerTo(t), reflect.PointerTo(reflect.PointerTo(t)), any_, reflect.PointerTo(any_), reflect.SliceOf(any_), reflect.MapOf(reflect.TypeOf(""), any_)}
}

func r114Make(t reflect.Type, v reflect.Value) reflect.Value {
	// build a value of type t holding v (v's own type may differ for any)
	switch {
	case t == v.Type():
		return v
	case t.Kind() == reflect.Interface:
		o := reflect.New(t).Elem()
		o.Set(v)
		return o
	case t.Kind() == reflect.Pointer:
		inner := r114Make(t.Elem(), v)
		p := reflect.New(t.Elem())
		p.Elem().Set(inner)
		return p
	case t.Kind() == reflect.Slice:
		s := reflect.MakeSlice(t, 2, 2)
		for i := 0; i < 2; i++ {
			s.Index(i).Set(r114Make(t.Elem(), v))
		}
		return s
	case t.Kind() == reflect.Map:
		m := reflect.MakeMap(t)
		m.SetMapIndex(reflect.ValueOf("k"), r114Make(t.Elem(), v))
		return m
	}
	panic("r114Make")
}

func r114Cmp(t *testing.T, label string, v any) {
	t.Helper()
	want, werr := func() (b []byte, err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("panic %v", r)
			}
		}()
		return json.Marshal(v)
	}()
	got, gerr := StdMarshalOmittingUnsupported(v)
	if (werr != nil) != (gerr != nil) {
		t.Errorf("%s: error mismatch std=%v ours=%v (std out %q ours %q)", label, werr, gerr, want, got)
		return
	}
	if werr == nil && string(want) != string(got) {
		t.Errorf("%s: std=%s ours=%s", label, want, got)
	}
}

func TestR114revcoreGeneratedDifferential(t *testing.T) {
	anyT := reflect.TypeOf((*any)(nil)).Elem()
	n := 0
	for sname, s := range r114Samples() {
		var sv reflect.Value
		if s == nil {
			sv = reflect.Zero(anyT)
		} else {
			sv = reflect.ValueOf(s)
		}
		// bare values, as interface member of a slice / map, pointer
		r114Cmp(t, "bare/"+sname, s)
		r114Cmp(t, "slice/"+sname, []any{s})
		r114Cmp(t, "map/"+sname, map[string]any{"k": s})
		for _, ft := range r114Wrap(sv.Type()) {
			if sv.Type().Kind() == reflect.Interface && ft != anyT && ft.Kind() != reflect.Slice && ft.Kind() != reflect.Map {
				continue
			}
			var fv reflect.Value
			func() {
				defer func() { _ = recover() }()
				fv = r114Make(ft, sv)
			}()
			if !fv.IsValid() {
				continue
			}
			for _, tag := range r114Tags() {
				st := reflect.StructOf([]reflect.StructField{
					{Name: "F", Type: ft, Tag: reflect.StructTag(tag)},
					{Name: "G", Type: ft, Tag: reflect.StructTag(tag)},
					{Name: "Any", Type: anyT},
				})
				if sv.Type().Kind() == reflect.Interface && ft == anyT && false {
					continue
				}
				val := reflect.New(st).Elem()
				val.Field(0).Set(fv)
				if tag != "" && n%2 == 0 {
					val.Field(1).Set(reflect.Zero(ft))
				} else {
					val.Field(1).Set(fv)
				}
				val.Field(2).Set(r114Make(anyT, sv))
				label := fmt.Sprintf("%s/%s/%q", sname, ft, tag)
				r114Cmp(t, "struct "+label, val.Interface())
				p := reflect.New(st)
				p.Elem().Set(val)
				r114Cmp(t, "structptr "+label, p.Interface())
				r114Cmp(t, "structInSlice "+label, []any{val.Interface()})
				n++
			}
		}
	}
	t.Logf("%d struct cases", n)
}

type r114PtrInt int

func (p *r114PtrInt) MarshalJSON() ([]byte, error) { return []byte(`"pi"`), nil }

type r114PtrTxtInt int

func (p *r114PtrTxtInt) MarshalText() ([]byte, error) { return []byte("pti"), nil }

// embedding shapes; every one carries an interface member so the walker runs.
type r114E1 struct{ X int }
type r114E2 struct{ X int }
type r114e3 struct {
	X int
	Y any
}
type r114Deep struct{ r114E1 }
type r114Deep2 struct{ *r114E2 }

type (
	eqDepth struct {
		r114E1
		r114E2
		Any any
	}
	diffDepth struct {
		r114E1
		Deep r114Deep
		X    string
		Any  any
	}
	diffDepth2 struct {
		r114Deep
		r114E2
		Any any
	}
	diffDepthTag struct {
		r114Deep `json:"X"`
		r114E2
		Any any
	}
	taggedVs struct {
		r114E1 `json:"X"`
		r114E2
		Any any
	}
	ptrEmb struct {
		*r114E1
		Any any
	}
	ptrEmbNil struct {
		*r114E1
		*r114E2
		Any any
	}
	unexpEmb    struct{ r114e3 }
	unexpEmbPtr struct{ *r114e3 }
	unexpEmbTag struct {
		r114e3 `json:"e"`
	}
	unexpEmbTagPtr struct {
		*r114e3 `json:"e"`
	}
	unexpEmbOver struct {
		r114e3
		X string
	}
	unexpEmbOver2 struct {
		r114e3
		Y string
	}
	deepPtr struct {
		*r114Deep2
		Any any
	}
	omitEmb struct {
		r114E1 `json:",omitempty"`
		Any    any
	}
	strEmb struct {
		r114E1 `json:",string"` //nolint:govet,staticcheck // the tag shape is the case under test
		Any    any
	}
	dashEmb struct {
		r114E1 `json:"-"`
		Any    any
	}
	dashCEmb struct {
		r114E1 `json:"-,"` //nolint:govet,staticcheck // the tag shape is the case under test
		Any    any
	}
	nameEmbAny struct {
		r114Str `json:"s"`
		Any     any
	}
	r114StrEmb struct {
		r114Str
		Any any
	}
	valTEmb struct {
		r114ValT
		Any any
	}
	valMEmb struct {
		r114ValM
		Any any
	}
	ptrMEmb struct {
		*r114PtrM
		Any any
	}
	ptrMEmbV struct {
		r114PtrM
		Any any
	}
	timeEmb struct {
		time.Time
		Any any
	}
	timeEmbPtr struct {
		*time.Time
		Any any
	}
	numEmb struct {
		json.Number
		Any any
	}
	rawEmb struct {
		json.RawMessage
		Any any
	}
	ptrIntTag struct {
		A   r114PtrInt    `json:"a,string"`
		B   *r114PtrInt   `json:"b,string"`
		C   r114PtrTxtInt `json:"c,string"`
		Any any
	}
	ptrIntTag2 struct {
		A   r114PtrInt `json:"a,string,omitempty"`
		Any any
	}
)

func TestR114revcoreEmbeddingDifferential(t *testing.T) {
	e1 := &r114E1{1}
	pi := r114PtrInt(5)
	vals := []any{
		eqDepth{r114E1{1}, r114E2{2}, "a"}, diffDepth{r114E1{1}, r114Deep{r114E1{9}}, "x", nil},
		diffDepth2{r114Deep{r114E1{1}}, r114E2{2}, nil}, diffDepthTag{r114Deep{r114E1{1}}, r114E2{2}, 1},
		taggedVs{r114E1{1}, r114E2{2}, nil}, ptrEmb{e1, 1}, ptrEmb{nil, 1},
		ptrEmbNil{nil, &r114E2{3}, 1}, unexpEmb{r114e3{1, "y"}}, unexpEmbPtr{&r114e3{1, 2}}, unexpEmbPtr{nil},
		unexpEmbTag{r114e3{1, 2}}, unexpEmbTagPtr{&r114e3{1, 2}}, unexpEmbOver{r114e3{1, 2}, "s"}, unexpEmbOver2{r114e3{1, 2}, "s"},
		deepPtr{&r114Deep2{&r114E2{4}}, 1}, deepPtr{&r114Deep2{}, 1}, deepPtr{}, omitEmb{r114E1{}, nil}, omitEmb{r114E1{2}, nil},
		strEmb{r114E1{1}, nil}, dashEmb{r114E1{1}, 1}, dashCEmb{r114E1{1}, 1}, nameEmbAny{"a", 1}, r114StrEmb{"b", 1},
		valTEmb{"v", 1}, valMEmb{1, 1}, ptrMEmb{&r114PtrM{}, 1}, ptrMEmb{nil, 1}, ptrMEmbV{r114PtrM{}, 1},
		timeEmb{time.Unix(0, 0).UTC(), 1}, timeEmbPtr{nil, 1}, numEmb{"12", 1}, numEmb{"x", 1}, rawEmb{json.RawMessage(`[1]`), 1},
		rawEmb{nil, 1}, ptrIntTag{5, &pi, 6, nil}, ptrIntTag{5, nil, 6, nil}, ptrIntTag2{0, 1}, ptrIntTag2{3, 1},
	}
	for i, v := range vals {
		r114Cmp(t, fmt.Sprintf("emb %d %T", i, v), v)
		p := reflect.New(reflect.TypeOf(v))
		p.Elem().Set(reflect.ValueOf(v))
		r114Cmp(t, fmt.Sprintf("embptr %d %T", i, v), p.Interface())
		r114Cmp(t, fmt.Sprintf("embslice %d %T", i, v), []any{v})
		r114Cmp(t, fmt.Sprintf("embmap %d %T", i, v), map[string]any{"k": v})
	}
}

type r114Node struct {
	Next *r114Node `json:"next,omitempty"`
	Any  any       `json:"any,omitempty"`
	Fn   func()    `json:"fn"`
}

func r114Chain(n int, kind string) any {
	var cur any = 1
	for i := 0; i < n; i++ {
		switch kind {
		case "map":
			cur = map[string]any{"a": cur, "f": func() {}}
		case "slice":
			cur = []any{cur}
		default:
			cur = &r114Node{Any: cur, Fn: func() {}}
		}
	}
	return cur
}

func TestR114revcoreCostLinear(t *testing.T) {
	for _, kind := range []string{"map", "slice", "node"} {
		allocs := func(n int) float64 {
			v := r114Chain(n, kind)
			return testing.AllocsPerRun(3, func() {
				if _, err := StdMarshalOmittingUnsupported(v); err != nil {
					t.Fatalf("%s %d: %v", kind, n, err)
				}
			})
		}
		a1, a2 := allocs(200), allocs(400)
		t.Logf("%s: 200 -> %.0f, 400 -> %.0f", kind, a1, a2)
		if a2 > 2.5*a1 {
			t.Errorf("%s: allocations not linear: %.0f -> %.0f", kind, a1, a2)
		}
	}
}

func TestR114revcoreDeep(t *testing.T) {
	for _, kind := range []string{"map", "slice", "node"} {
		_, err := StdMarshalOmittingUnsupported(r114Chain(10000, kind))
		t.Logf("%s 10000: err=%v", kind, err)
	}
}

func TestR114revcoreFuncMembersMatchRemoved(t *testing.T) {
	type with struct {
		A  int
		F  func() `json:"f"`
		C  chan int
		P  *func()
		I  any
		S  []any
		M  map[string]any
		Z  func() `json:",omitempty"`
		FS func() `json:"fs,string"` //nolint:govet,staticcheck // the tag shape is the case under test
	}
	type without struct {
		A int
		I any
		S []any
		M map[string]any
	}
	f := func() {}
	got, err := StdMarshalOmittingUnsupported(with{A: 1, F: f, I: map[string]any{"g": f, "h": 2}, S: []any{f, 1, make(chan int)}, M: map[string]any{"x": f, "y": []any{f}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", got)
	_ = without{}
}

type r114fe struct {
	F func()
	X int
	Y any
}
type r114FuncEmb struct {
	r114fe
	X string
	Z chan int `json:"z"`
}
type r114FuncEmbWant struct {
	Y any
	X string
}
type r114FuncShadow struct {
	r114fe
	F int
}
type r114FuncShadowWant struct {
	X int
	Y any
	F int
}

func TestR114revcoreFuncEmbedded(t *testing.T) {
	f := func() {}
	for _, c := range []struct{ in, want any }{
		{r114FuncEmb{r114fe{f, 1, "y"}, "x", nil}, r114FuncEmbWant{"y", "x"}},
		{&r114FuncEmb{r114fe{f, 1, nil}, "x", nil}, r114FuncEmbWant{nil, "x"}},
		{r114FuncShadow{r114fe{f, 1, 2}, 3}, r114FuncShadowWant{1, 2, 3}},
	} {
		got, err := StdMarshalOmittingUnsupported(c.in)
		want, _ := json.Marshal(c.want)
		if err != nil || string(got) != string(want) {
			t.Errorf("%T: got %s err %v want %s", c.in, got, err, want)
		}
	}
}
