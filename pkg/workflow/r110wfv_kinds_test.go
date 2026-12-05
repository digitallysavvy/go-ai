package workflow

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r110wfvKind is one value kind of the r110wfv matrix.
type r110wfvKind struct {
	name string
	// cyclic: the value contains a reference cycle (or is built from one), so
	// v0.5.2 may overflow the stack or hang on it and the oracle is not run.
	cyclic bool
	// heavy kinds run against a reduced set of shapes.
	heavy bool
	build func() interface{}
}

type r110wfvUnhashable struct{ V interface{} }

type r110wfvTagged struct {
	Name    string `json:"name"`
	Skipped string `json:"-"`
	Omit    string `json:"omit,omitempty"`
	hidden  int
	Count   int `json:"count"`
}

type r110wfvEmbedBase struct{ Base string }
type r110wfvEmbedder struct {
	r110wfvEmbedBase
	*r110wfvEmbedBase2
	Own int
}
type r110wfvEmbedBase2 struct{ Other string }

type r110wfvOKMarshaler struct{ A int }

func (r110wfvOKMarshaler) MarshalJSON() ([]byte, error) { return []byte(`{"a":1}`), nil }

type r110wfvErrMarshaler struct{}

func (r110wfvErrMarshaler) MarshalJSON() ([]byte, error) {
	return nil, errors.New("r110wfv marshal failure")
}

type r110wfvPanicMarshaler struct{}

func (r110wfvPanicMarshaler) MarshalJSON() ([]byte, error) { panic("r110wfv marshal panic") }

type r110wfvTextKey struct{ A, B string }

func (k r110wfvTextKey) MarshalText() ([]byte, error) { return []byte(k.A + "|" + k.B), nil }

type r110wfvSelfStruct struct {
	Name string
	Next *r110wfvSelfStruct
}

type r110wfvPtrPtr *r110wfvPtrPtr

func r110wfvChainAny(n int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < n; i++ {
		v = map[string]interface{}{"x": v}
	}
	return v
}

func r110wfvSelfStructCycle() interface{} {
	a := &r110wfvSelfStruct{Name: "a"}
	a.Next = a
	return a
}

func r110wfvUnhashableArrayCycle() interface{} {
	m := map[string]interface{}{}
	arr := [1]interface{}{m}
	m["a"] = arr[:]
	return arr
}

// r110wfvKinds returns every kind of the matrix: the adversarial base kinds,
// then the kinds this slice adds.
func r110wfvKinds() []r110wfvKind {
	var out []r110wfvKind
	for _, k := range adversarial.BaseKinds() {
		k := k
		out = append(out, r110wfvKind{name: "adv/" + k.Name, cyclic: k.Cyclic, heavy: k.Heavy || k.Name == "deep-chain-map-20k", build: k.Build})
	}
	add := func(name string, f func() interface{}) {
		out = append(out, r110wfvKind{name: name, build: f})
	}
	addC := func(name string, f func() interface{}) {
		out = append(out, r110wfvKind{name: name, build: f, cyclic: true})
	}
	var np *int
	var nm map[string]int
	var ns []int
	var nf func()
	var nc chan int
	var ni interface{}
	var nu unsafe.Pointer
	x := 5
	px := &x
	add("nil", func() interface{} { return nil })
	add("bool-true", func() interface{} { return true })
	add("bool-false", func() interface{} { return false })
	add("int", func() interface{} { return int(3) })
	add("int8", func() interface{} { return int8(-3) })
	add("int16", func() interface{} { return int16(3) })
	add("int32", func() interface{} { return int32(3) })
	add("int64", func() interface{} { return int64(1) << 53 })
	add("uint", func() interface{} { return uint(3) })
	add("uint8", func() interface{} { return uint8(255) })
	add("uint16", func() interface{} { return uint16(3) })
	add("uint32", func() interface{} { return uint32(3) })
	add("uint64-max", func() interface{} { return uint64(math.MaxUint64) })
	add("uintptr", func() interface{} { return uintptr(3) })
	add("float32", func() interface{} { return float32(1.5) })
	add("float64", func() interface{} { return 1.5 })
	add("float64-integral", func() interface{} { return float64(4) })
	add("float64-1e300", func() interface{} { return 1e300 })
	add("float32-nan", func() interface{} { return float32(math.NaN()) })
	add("float64-nan", func() interface{} { return math.NaN() })
	add("inf-pos", func() interface{} { return math.Inf(1) })
	add("inf-neg", func() interface{} { return math.Inf(-1) })
	add("neg-zero", func() interface{} { return math.Copysign(0, -1) })
	add("json-number-int", func() interface{} { return json.Number("7") })
	add("json-number-exp", func() interface{} { return json.Number("1e3") })
	add("json-number-bad", func() interface{} { return json.Number("x") })
	add("string-empty", func() interface{} { return "" })
	add("string-a", func() interface{} { return "a" })
	add("string-invalid-utf8", func() interface{} { return "\xff\xfe\xc0" })
	add("string-email", func() interface{} { return "a@b.co" })
	add("string-1mb", func() interface{} { return strings.Repeat("a", 1<<20) })
	out[len(out)-1].heavy = true
	add("bytes", func() interface{} { return []byte("abc") })
	add("time", func() interface{} { return time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC) })
	add("func", func() interface{} { return func() {} })
	add("chan", func() interface{} { return make(chan int) })
	add("unsafe-pointer", func() interface{} { v := 1; return unsafe.Pointer(&v) })
	add("typed-nil-ptr", func() interface{} { return np })
	add("typed-nil-map", func() interface{} { return nm })
	add("typed-nil-slice", func() interface{} { return ns })
	add("typed-nil-func", func() interface{} { return nf })
	add("typed-nil-chan", func() interface{} { return nc })
	add("typed-nil-unsafe", func() interface{} { return nu })
	add("typed-nil-time-ptr", func() interface{} { var p *time.Time; return p })
	add("nil-iface-in-slice", func() interface{} { return []interface{}{ni, ni} })
	add("nil-iface-in-map", func() interface{} { return map[string]interface{}{"x": ni, "y": ni} })
	add("typed-nils-in-slice", func() interface{} { return []interface{}{np, nm, ns, nf, nc} })
	add("ptr-int", func() interface{} { return px })
	add("ptr-ptr-int", func() interface{} { return &px })
	add("ptr-ptr-ptr-int", func() interface{} { p2 := &px; return &p2 })
	add("ptr-to-nil-ptr", func() interface{} { return &np })
	add("slice-string", func() interface{} { return []string{"a", "b"} })
	add("slice-int", func() interface{} { return []int{1, 2} })
	add("array-int", func() interface{} { return [3]int{1, 2, 3} })
	add("map-string-string", func() interface{} { return map[string]string{"x": "a", "k1": "b"} })
	add("map-string-int", func() interface{} { return map[string]int{"x": 1} })
	add("map-textkey", func() interface{} { return map[r110wfvTextKey]int{{"a", "b"}: 1} })
	add("map-array-key", func() interface{} { return map[[2]int]string{{1, 2}: "a"} })
	add("map-bool-key", func() interface{} { return map[bool]string{true: "a"} })
	add("slice-of-slice", func() interface{} { return [][]int{{1}, {2, 3}} })
	add("unhashable-struct", func() interface{} { return r110wfvUnhashable{V: map[string]interface{}{"a": 1}} })
	add("unhashable-struct-slice", func() interface{} { return r110wfvUnhashable{V: []interface{}{1}} })
	add("unhashable-struct-func", func() interface{} { return r110wfvUnhashable{V: func() {}} })
	add("unhashable-array", func() interface{} { return [2]interface{}{map[string]interface{}{"a": 1}, 1} })
	add("unhashable-array-of-structs", func() interface{} {
		return [2]r110wfvUnhashable{{V: map[string]interface{}{}}, {V: []interface{}{}}}
	})
	add("unhashable-struct-in-slice", func() interface{} {
		return []interface{}{r110wfvUnhashable{V: map[string]interface{}{"a": 1}}, [1]interface{}{[]interface{}{1}}}
	})
	add("struct-tagged", func() interface{} { return r110wfvTagged{Name: "n", Skipped: "s", hidden: 1, Count: 2} })
	add("struct-ptr-tagged", func() interface{} { return &r110wfvTagged{Name: "n"} })
	add("struct-embedded", func() interface{} {
		return r110wfvEmbedder{r110wfvEmbedBase: r110wfvEmbedBase{Base: "b"}, r110wfvEmbedBase2: &r110wfvEmbedBase2{Other: "o"}, Own: 1}
	})
	add("struct-embedded-nil", func() interface{} { return r110wfvEmbedder{} })
	add("marshaler-ok", func() interface{} { return r110wfvOKMarshaler{A: 2} })
	add("marshaler-error", func() interface{} { return r110wfvErrMarshaler{} })
	add("marshaler-panic", func() interface{} { return r110wfvPanicMarshaler{} })
	add("marshaler-error-in-map", func() interface{} { return map[string]interface{}{"x": r110wfvErrMarshaler{}} })
	add("marshaler-panic-in-slice", func() interface{} { return []interface{}{r110wfvPanicMarshaler{}} })
	add("deep-chain-any-10k", func() interface{} { return r110wfvChainAny(10000) })
	out[len(out)-1].heavy = true
	// r111wfv: a typed slice of structs (one encoded subtree of 22,001 values).
	add("typed-structs-2k", func() interface{} { return make([]r110wfvRegItem, 2000) })
	add("deep-chain-any-100", func() interface{} { return r110wfvChainAny(100) })
	add("deep-chain-any-70", func() interface{} { return r110wfvChainAny(70) })
	add("wide-map-slices-10k", func() interface{} {
		s := make([]interface{}, 10000)
		for i := range s {
			s[i] = map[string]interface{}{"x": i}
		}
		return s
	})
	out[len(out)-1].heavy = true
	add("shared-map-three-ways", func() interface{} {
		m := map[string]interface{}{"x": "a"}
		return map[string]interface{}{"x": m, "k1": []interface{}{m, m}, "y": m}
	})
	add("shared-in-both-branches", func() interface{} {
		m := map[string]interface{}{"x": "a"}
		return []interface{}{m, m, m}
	})
	add("ordinary-nested-5", func() interface{} {
		return map[string]interface{}{"x": map[string]interface{}{"x": []interface{}{map[string]interface{}{"x": "a", "k1": 1}}}, "name": "n"}
	})
	add("ladder-8", func() interface{} {
		m := map[string]interface{}{"x": "leaf"}
		for i := 0; i < 8; i++ {
			m = map[string]interface{}{"x": m, "k1": m}
		}
		return m
	})
	addC("self-struct-cycle", r110wfvSelfStructCycle)
	addC("unhashable-array-cycle", r110wfvUnhashableArrayCycle)
	addC("self-ptrptr", func() interface{} { var p r110wfvPtrPtr; p = &p; return p })
	addC("cyclic-slice-in-struct", func() interface{} {
		s := make([]interface{}, 1)
		s[0] = s
		return r110wfvUnhashable{V: s}
	})
	addC("cyclic-map-three-places", func() interface{} {
		m := map[string]interface{}{}
		m["x"], m["y"], m["k1"] = m, m, m
		return m
	})
	return out
}
