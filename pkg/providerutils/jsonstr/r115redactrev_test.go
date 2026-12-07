//nolint:staticcheck // malformed and unusual json tags are the point of this differential
package jsonstr

import (
	"encoding/json"
	"math"
	"math/big"
	"math/rand"
	"reflect"
	"testing"
	"time"
)

// Blind spots of the generated differential: each value X is wrapped in
// W{Val: X, F: <func>} (the func member forces the omitting walk) and compared
// with encoding/json on W{Val: X} (the twin without the func), passed by
// value, by pointer, inside an interface slice, inside a map and as a struct
// field of a pointer.

type r115revW struct {
	Val interface{}
	F   interface{} `json:",omitempty"`
}

// typed wrappers: a field of the exact type under test (not an interface)
type r115revT1 struct {
	V r115revBadTags
	F interface{} `json:",omitempty"`
}

type r115revBadTags struct {
	F2 interface{} `json:",omitempty"`
	A  int         `json:"a'b"`
	B  int         `json:"a\"b"`
	C  int         `json:"a b"`
	D  int         `json:"é"`
	E  int         `json:"-,"`
	F  int         `json:","`
	G  int         `json:",omitempty"`
	H  int         `json:"a\\b"`
	I  int         `json:"<x>"`
	J  string      `json:"j,string"`
	K  int         `json:"k,omitempty,string"`
	L  int         `json:"l;m"`
	M  int         `json:"n\u2028"`
	N  int         `json:"o,p"`
	O  int         `json:"q!#$%&()*+-./:;<=>?@[]^_{|}~"`
}

type r115revZeroP struct{ N int }

func (*r115revZeroP) IsZero() bool { return true }

type r115revZeroV struct{ N int }

func (r115revZeroV) IsZero() bool { return false }

type r115revZeroIface interface{ IsZero() bool }

type r115revIsZeroStruct struct {
	P  r115revZeroP          `json:"p,omitzero"`
	V  r115revZeroV          `json:"v,omitzero"`
	PP *r115revZeroP         `json:"pp,omitzero"`
	PV *r115revZeroV         `json:"pv,omitzero"`
	I  r115revZeroIface      `json:"i,omitzero"`
	I2 r115revZeroIface      `json:"i2,omitzero"`
	T  time.Time             `json:"t,omitzero"`
	A  [2]int                `json:"a,omitzero"`
	S  struct{ X int }       `json:"s,omitzero"`
	M  map[string]int        `json:"m,omitzero"`
	F  interface{}           `json:"f,omitempty"`
	Z  []r115revZeroP        `json:"z,omitzero"`
	E  struct{ T time.Time } `json:"e,omitzero"`
}

type r115revPtrZeroStruct struct {
	Z r115revZeroP `json:"z,omitzero"`
	V int
	F interface{} `json:",omitempty"`
}

type r115revInner struct{ X int }

type r115revEmbBadTag struct {
	r115revInner `json:"a'b"`
	Y            int
	F            interface{} `json:",omitempty"`
}

type r115revZeroDeref struct{ N int }

func (z *r115revZeroDeref) IsZero() bool { return z.N == 0 }

type r115revNilIfaceZero struct {
	I r115revZeroIface `json:"i,omitzero"`
	N int
	F interface{} `json:",omitempty"`
}

type r115revNamedPtr *int

type r115revStringOpt struct {
	NP r115revNamedPtr `json:"np,string"`
	P  *int            `json:"p,string"`
	PP **int           `json:"pp,string"`
	I  interface{}     `json:"i,string"`
	N  json.Number     `json:"n,string"`
	B  bool            `json:"b,string"`
	S  string          `json:"s,string"`
	F  float64         `json:"f,string"`
	T  time.Time       `json:"t,string"`
	F2 interface{}     `json:",omitempty"`
}

// both marshalers, pointer-receiver marshaler type with an interface member
type r115revBoth struct{ N int }

func (r115revBoth) MarshalJSON() ([]byte, error) { return []byte(`"json"`), nil }
func (r115revBoth) MarshalText() ([]byte, error) { return []byte("text"), nil }

type r115revPtrMWithIface struct {
	Any interface{}
	N   int
}

func (*r115revPtrMWithIface) MarshalJSON() ([]byte, error) { return []byte(`"ptr-marshaled"`), nil }

type r115revHolder struct {
	P r115revPtrMWithIface
	F interface{} `json:",omitempty"`
}

type r115revHolder2 struct {
	P []r115revPtrMWithIface
	A [1]r115revPtrMWithIface
	M map[string]r115revPtrMWithIface
	F interface{} `json:",omitempty"`
}

type r115revGen[T any] struct {
	V  T
	VS []T          `json:"vs,omitempty"`
	M  map[string]T `json:"m,omitempty"`
	F  interface{}  `json:",omitempty"`
}

type r115revEmbIface struct {
	json.Marshaler
	N int
	F interface{} `json:",omitempty"`
}

type r115revEmbPtrUnexp struct {
	*r115revUnexp
	N int
	F interface{} `json:",omitempty"`
}

type r115revUnexp struct{ X, y int }

type r115revAnon struct {
	A struct {
		X int `json:"x"`
	} `json:"a"`
	B struct {
		Y int
	} `json:"-"`
	C struct{ Z interface{} } `json:",inline"`
	F interface{}             `json:",omitempty"`
}

type r115revKeyNamed string

func (*r115revKeyNamed) MarshalText() ([]byte, error) { return []byte("never"), nil }

type r115revKeyInt int

func (k r115revKeyInt) MarshalText() ([]byte, error) { return []byte("ki"), nil }

type r115revMaps struct {
	A map[r115revKeyNamed]int
	B map[r115revKeyInt]int
	C map[*r115revPtrKey]int
	D map[r115revBoth]int
	E map[float64]int
	F interface{} `json:",omitempty"`
}

type r115revPtrKey struct{}

func (*r115revPtrKey) MarshalText() ([]byte, error) { return []byte("pk"), nil }

type r115revArrM struct {
	A [2]r115revBoth
	B [2]*r115revBoth
	C [2]r115revPtrMWithIface
	F interface{} `json:",omitempty"`
}

func TestR115redactrevBlindSpots(t *testing.T) {
	one := 1
	pone := &one
	var nilZ r115revZeroIface
	vals := map[string]interface{}{
		"bad tags":                 r115revT1{V: r115revBadTags{A: 1, B: 2, C: 3, D: 4, E: 5, F: 6, G: 7, H: 8, I: 9, J: "x", K: 3, L: 1, M: 2, N: 3, O: 4}},
		"bad tags twin":            r115revBadTags{A: 1, B: 2, C: 3, D: 4, E: 5, F: 6, G: 7, H: 8, I: 9, J: "x", K: 3, L: 1, M: 2, N: 3, O: 4},
		"nil ptr in iface isZero":  r115revNilIfaceZero{I: (*r115revZeroDeref)(nil), N: 1},
		"ptr isZero":               r115revPtrZeroStruct{Z: r115revZeroP{N: 5}, V: 3},
		"emb bad tag":              r115revEmbBadTag{r115revInner{X: 1}, 2, nil},
		"is zero":                  r115revIsZeroStruct{I: &r115revZeroP{}, I2: nilZ, PV: &r115revZeroV{}, PP: &r115revZeroP{}, Z: []r115revZeroP{{}}},
		"is zero nil ptr in iface": r115revIsZeroStruct{I: (*r115revZeroP)(nil)},
		"string opt":               r115revStringOpt{NP: &one, P: pone, PP: &pone, I: 3, N: "12", B: true, S: "a<b", F: 1.5, T: time.Unix(0, 0).UTC()},
		"string opt nil":           r115revStringOpt{},
		"both":                     r115revBoth{N: 1},
		"both in map":              map[string]r115revBoth{"a": {}},
		"ptrM with iface by value": r115revHolder{P: r115revPtrMWithIface{Any: 1, N: 2}},
		"ptrM with iface slice":    r115revHolder2{P: []r115revPtrMWithIface{{Any: 1}}, A: [1]r115revPtrMWithIface{{N: 1}}, M: map[string]r115revPtrMWithIface{"k": {N: 1}}},
		"generic int":              r115revGen[int]{V: 1, VS: []int{1}, M: map[string]int{"a": 1}},
		"generic any":              r115revGen[interface{}]{V: 1, VS: []interface{}{1, "a", nil}, M: map[string]interface{}{"a": nil}},
		"generic ptrM":             r115revGen[r115revPtrMWithIface]{V: r115revPtrMWithIface{}, VS: []r115revPtrMWithIface{{}}, M: map[string]r115revPtrMWithIface{"a": {}}},
		"generic time":             r115revGen[time.Time]{V: time.Unix(1, 0).UTC()},
		"generic big":              r115revGen[*big.Int]{V: big.NewInt(5), VS: []*big.Int{big.NewInt(1), nil}},
		"generic num":              r115revGen[json.Number]{V: "1e3", M: map[string]json.Number{"a": "2"}},
		"embedded iface":           r115revEmbIface{Marshaler: json.RawMessage(`{"a": 1}`), N: 1},
		"embedded nil iface":       r115revEmbIface{N: 1},
		"emb ptr unexp nil":        r115revEmbPtrUnexp{N: 1},
		"emb ptr unexp set":        r115revEmbPtrUnexp{r115revUnexp: &r115revUnexp{X: 1, y: 2}, N: 1},
		"anon structs":             r115revAnon{},
		"maps":                     r115revMaps{A: map[r115revKeyNamed]int{"b": 1, "a": 2}, B: map[r115revKeyInt]int{3: 1}, C: map[*r115revPtrKey]int{{}: 1, nil: 2}, D: map[r115revBoth]int{{}: 1}, E: nil},
		"array of marshalers":      r115revArrM{B: [2]*r115revBoth{nil, {}}},
		"nan":                      r115revGen[float64]{V: math.NaN()},
		"inf in slice":             r115revGen[float64]{VS: []float64{math.Inf(1)}},
		"complex":                  r115revGen[complex128]{V: 1i},
		"complex slice":            r115revGen[[]complex64]{V: nil},
		"html":                     r115revGen[string]{V: "<&>\u2028\u2029é", VS: []string{"</script>"}, M: map[string]string{"<k>": "&"}},
		"any of all":               r115revW{Val: []interface{}{r115revBoth{}, &r115revPtrMWithIface{}, r115revPtrMWithIface{}, time.Unix(0, 0).UTC(), big.NewInt(1), json.Number("3"), json.RawMessage(`[1, 2]`), r115revBadTags{A: 1}, map[r115revKeyInt]string{1: "a"}, [2]int{1, 2}, nil, (*int)(nil), uintptr(3), []byte("ab")}},
	}
	for name, v := range vals {
		// No func anywhere: encoding/json's own bytes, by construction.
		for _, mode := range []string{"value", "pointer", "iface slice", "map", "ptr field"} {
			a := r115revWrap(v, mode)
			got, gerr := StdMarshalOmittingUnsupported(a)
			want, werr, panicked := r115revStd(a)
			if panicked {
				continue
			}
			if (gerr == nil) != (werr == nil) || (werr == nil && string(got) != string(want)) {
				t.Errorf("%s/%s (no func): ours=%s %v std=%s %v", name, mode, got, gerr, want, werr)
			}
		}
		real, twin := r115revWithFunc(t, v)
		for _, mode := range []string{"value", "pointer", "iface slice", "map", "ptr field"} {
			a, b := r115revWrap(real, mode), r115revWrap(twin, mode)
			got, gerr := StdMarshalOmittingUnsupported(a)
			want, werr, panicked := r115revStd(b)
			if panicked {
				t.Logf("%s/%s: encoding/json panics (skipped)", name, mode)
				continue
			}
			if (gerr == nil) != (werr == nil) {
				t.Errorf("%s/%s: error-ness differs: ours=%v std=%v", name, mode, gerr, werr)
				continue
			}
			if werr == nil && string(got) != string(want) {
				t.Errorf("%s/%s:\n ours=%s\n std =%s", name, mode, got, want)
			}
			if werr != nil && reflect.TypeOf(gerr) != reflect.TypeOf(werr) {
				t.Errorf("%s/%s: error type %T vs %T", name, mode, gerr, werr)
			}
		}
	}
}

// r115revWithFunc returns v and a twin; v's struct gets its F field set to a
// func (omitted), the twin keeps F nil. Values without an F field are put in
// W{Val, F}.
func r115revWithFunc(t *testing.T, v interface{}) (real, twin interface{}) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Struct {
		if f, ok := rv.Type().FieldByName("F"); ok && f.Type.Kind() == reflect.Interface {
			cp := reflect.New(rv.Type()).Elem()
			cp.Set(rv)
			cp.FieldByName("F").Set(reflect.ValueOf(func() {}))
			return cp.Interface(), v
		}
	}
	return r115revW{Val: v, F: func() {}}, r115revW{Val: v}
}

func r115revWrap(v interface{}, mode string) interface{} {
	switch mode {
	case "pointer":
		p := reflect.New(reflect.TypeOf(v))
		p.Elem().Set(reflect.ValueOf(v))
		return p.Interface()
	case "iface slice":
		return []interface{}{v}
	case "map":
		return map[string]interface{}{"k": v}
	case "ptr field":
		return &struct{ P interface{} }{P: v}
	}
	return v
}

func r115revStd(v interface{}) (b []byte, err error, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	b, err = json.Marshal(v)
	return
}

// Random struct shapes (StructOf, random tags from an alphabet that includes
// every punctuation class encoding/json treats specially) holding a func
// member: output must equal encoding/json on the twin without it.
func TestR115redactrevRandomTags(t *testing.T) {
	rng := rand.New(rand.NewSource(115))
	alpha := []string{"a", "B", "z", "é", "1", "_", "-", ",", "'", `"`, `\`, " ", "<", ">", "&", ";", "/", "\u2028", "string", "omitempty", "omitzero", "x"}
	types := []reflect.Type{reflect.TypeOf(0), reflect.TypeOf(""), reflect.TypeOf(true), reflect.TypeOf(1.5), reflect.TypeOf((*int)(nil)), reflect.TypeOf((*interface{})(nil)).Elem(),
		reflect.TypeOf([]int(nil)), reflect.TypeOf(map[string]int(nil)), reflect.TypeOf(json.Number("")), reflect.TypeOf(time.Time{}), reflect.TypeOf(r115revZeroP{}), reflect.TypeOf(&r115revZeroDeref{}), reflect.TypeOf(r115revNamedPtr(nil))}
	n := 0
	for iter := 0; iter < 6000; iter++ {
		nf := 1 + rng.Intn(4)
		var fields, twinFields []reflect.StructField
		for i := 0; i < nf; i++ {
			tag := ""
			for k := rng.Intn(5); k > 0; k-- {
				tag += alpha[rng.Intn(len(alpha))]
			}
			f := reflect.StructField{Name: string(rune('A' + i)), Type: types[rng.Intn(len(types))]}
			if rng.Intn(5) > 0 {
				f.Tag = reflect.StructTag(`json:"` + tag + `"`)
				if reflect.StructTag(`json:"`+tag+`"`).Get("json") != tag {
					f.Tag = "" // tag text that cannot be written as a tag
				}
			}
			fields = append(fields, f)
			twinFields = append(twinFields, f)
		}
		fields = append(fields, reflect.StructField{Name: "Fn", Type: reflect.TypeOf((*interface{})(nil)).Elem(), Tag: `json:",omitempty"`})
		rt := reflect.StructOf(fields)
		tt := reflect.StructOf(append(twinFields, reflect.StructField{Name: "Fn", Type: reflect.TypeOf((*interface{})(nil)).Elem(), Tag: `json:",omitempty"`}))
		real, twin := reflect.New(rt).Elem(), reflect.New(tt).Elem()
		for i := 0; i < nf; i++ {
			if rng.Intn(2) == 0 {
				continue
			}
			var v reflect.Value
			switch ft := real.Field(i).Type(); ft.Kind() {
			case reflect.Int:
				v = reflect.ValueOf(rng.Intn(3))
			case reflect.String:
				if ft == reflect.TypeOf(json.Number("")) {
					v = reflect.ValueOf(json.Number("7"))
				} else {
					v = reflect.ValueOf("s<")
				}
			case reflect.Bool:
				v = reflect.ValueOf(true)
			case reflect.Float64:
				v = reflect.ValueOf(2.5)
			case reflect.Slice:
				v = reflect.ValueOf([]int{1})
			case reflect.Map:
				v = reflect.ValueOf(map[string]int{"a": 1})
			case reflect.Interface:
				v = reflect.ValueOf(3)
			default:
				continue
			}
			if v.Type() != real.Field(i).Type() {
				v = v.Convert(real.Field(i).Type())
			}
			real.Field(i).Set(v)
			twin.Field(i).Set(v)
		}
		real.Field(nf).Set(reflect.ValueOf(func() {}))
		for _, mode := range []string{"value", "pointer"} {
			a, b := r115revWrap(real.Interface(), mode), r115revWrap(twin.Interface(), mode)
			got, gerr := StdMarshalOmittingUnsupported(a)
			want, werr, panicked := r115revStd(b)
			if panicked {
				continue
			}
			n++
			if (gerr == nil) != (werr == nil) || (werr == nil && string(got) != string(want)) {
				t.Fatalf("%s/%s:\n ours=%s %v\n std =%s %v", rt, mode, got, gerr, want, werr)
			}
		}
	}
	t.Logf("%d cases", n)
}
