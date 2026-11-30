package middleware

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"sort"
	"testing"
	"time"
	"unsafe"
)

// Round 108 kind fuzz: a generator of ACYCLIC Go values covering every
// reflect.Kind a caller can hand to a guarded entry point. The same file is
// used in every package that has a guarded walker (package-level identifiers
// are prefixed r108kinds).

type r108kindsEmbedded struct{ X, Y int }

type r108kindsEmbPtr struct{ Z string }

type r108kindsStruct struct {
	A int
	B string
	C interface{}
	D *r108kindsStruct
	e int                    //nolint:unused // unexported field on purpose
	F map[string]interface{} `json:"f"`
	G []interface{}          `json:"-"`
	H interface{}            `json:"h,omitempty"`
	r108kindsEmbedded
	*r108kindsEmbPtr
}

type r108kindsMJ struct{ V interface{} }

func (m r108kindsMJ) MarshalJSON() ([]byte, error) { return []byte(`"mj"`), nil }

type r108kindsPMJ struct{ V interface{} }

func (m *r108kindsPMJ) MarshalJSON() ([]byte, error) { return []byte(`"pmj"`), nil }

type r108kindsMT struct{ V interface{} }

func (m r108kindsMT) MarshalText() ([]byte, error) { return []byte("mt"), nil }

type r108kindsStringer struct{ V interface{} }

func (s r108kindsStringer) String() string { return "stringer" }

type r108kindsErr struct{ V interface{} }

func (e *r108kindsErr) Error() string { return "boom" }

type r108kindsNamedMap map[string]interface{}
type r108kindsNamedSlice []interface{}
type r108kindsIntKeyMap map[int]interface{}
type r108kindsPtrKeyMap map[*int]string

type r108kindsGen struct {
	rng  *rand.Rand
	pool []interface{}
}

func r108kindsNew(seed int64) *r108kindsGen {
	return &r108kindsGen{rng: rand.New(rand.NewSource(seed))}
}

var (
	r108kindsInt   = 7
	r108kindsFloat = 1.5
	r108kindsStr   = "s"
	r108kindsBool  = true
	r108kindsZero  struct{}
	r108kindsZeroA [0]int
)

// value builds one acyclic value. depth bounds the nesting.
func (g *r108kindsGen) value(depth int) interface{} {
	n := 58
	if depth <= 0 {
		n = 40 // leaves only
	}
	v := g.make(g.rng.Intn(n), depth)
	if depth > 0 {
		switch v.(type) {
		case map[string]interface{}, []interface{}, *r108kindsStruct:
			g.pool = append(g.pool, v)
		}
	}
	return v
}

func (g *r108kindsGen) object(depth int) map[string]interface{} {
	m := map[string]interface{}{}
	for i, n := 0, g.rng.Intn(4); i < n; i++ {
		m[fmt.Sprintf("k%d", i)] = g.value(depth - 1)
	}
	return m
}

func (g *r108kindsGen) list(depth int) []interface{} {
	out := make([]interface{}, g.rng.Intn(4))
	for i := range out {
		out[i] = g.value(depth - 1)
	}
	return out
}

func (g *r108kindsGen) make(k, depth int) interface{} {
	switch k {
	case 0:
		return nil
	case 1:
		var p *int
		return p
	case 2:
		var m map[string]interface{}
		return m
	case 3:
		var s []interface{}
		return s
	case 4:
		var f func()
		return f
	case 5:
		var c chan int
		return c
	case 6:
		var e error
		return e
	case 7:
		return &r108kindsInt
	case 8:
		return &r108kindsFloat
	case 9:
		return &r108kindsStr
	case 10:
		return &r108kindsBool
	case 11:
		return g.rng.Int63()
	case 12:
		return g.rng.Float64()
	case 13:
		return "text"
	case 14:
		return g.rng.Intn(2) == 0
	case 15:
		return math.NaN()
	case 16:
		return math.Inf(1)
	case 17:
		return []byte("bytes")
	case 18:
		return json.RawMessage(`{"a":[1,2]}`)
	case 19:
		return json.Number("12.5")
	case 20:
		return time.Unix(1700000000, 0).UTC()
	case 21:
		return big.NewInt(1 << 40)
	case 22:
		return uintptr(12)
	case 23:
		return unsafe.Pointer(&r108kindsInt)
	case 24:
		return func() {}
	case 25:
		return make(chan int)
	case 26:
		return &r108kindsZero
	case 27:
		return [0]int{}
	case 28:
		return [3]int{1, 2, 3}
	case 29:
		return r108kindsMJ{}
	case 30:
		return &r108kindsPMJ{}
	case 31:
		return r108kindsPMJ{}
	case 32:
		return r108kindsMT{}
	case 33:
		return r108kindsStringer{}
	case 34:
		return &r108kindsErr{}
	case 35:
		return complex(1, 2)
	case 36:
		return float32(2.5)
	case 37:
		return errors.New("plain error")
	case 38:
		return &r108kindsZeroA
	case 39:
		return int8(-3)
	// containers (depth > 0)
	case 40:
		return g.object(depth)
	case 41:
		return g.list(depth)
	case 42:
		return r108kindsNamedMap(g.object(depth))
	case 43:
		return r108kindsNamedSlice(g.list(depth))
	case 44:
		return &r108kindsStruct{A: 1, B: "b", C: g.value(depth - 1), D: &r108kindsStruct{A: 2}, F: g.object(depth - 1), G: g.list(depth - 1), H: g.value(depth - 1),
			r108kindsEmbedded: r108kindsEmbedded{X: 1}, r108kindsEmbPtr: &r108kindsEmbPtr{Z: "z"}}
	case 45:
		return r108kindsStruct{C: g.value(depth - 1)}
	case 46:
		x := g.value(depth - 1)
		return []interface{}{x, x}
	case 47:
		a := g.list(depth)
		a = append(a, 1, "x", nil)
		return []interface{}{a[:1], a[:2], a}
	case 48:
		return map[string]interface{}{"a": &r108kindsInt, "b": &r108kindsInt, "c": &r108kindsZero, "d": &r108kindsZero}
	case 49:
		p := &r108kindsStruct{A: 3}
		return []*r108kindsStruct{p, p, nil}
	case 50:
		pp := &r108kindsFloat
		return &pp
	case 51:
		s := []interface{}{1, 2}
		return &s
	case 52:
		m := g.object(depth)
		return &m
	case 53:
		return [2]interface{}{g.value(depth - 1), g.value(depth - 1)}
	case 54:
		return r108kindsIntKeyMap{1: g.value(depth - 1), 2: "two"}
	case 55:
		return r108kindsPtrKeyMap{&r108kindsInt: "k"}
	case 56:
		if len(g.pool) > 0 {
			return g.pool[g.rng.Intn(len(g.pool))]
		}
		return "pool-empty"
	default:
		return map[string]interface{}{"type": "json", "value": g.value(depth - 1)}
	}
}

// r108kindsCall runs f and reports a panic (a fatal stack overflow cannot be
// recovered: it ends the binary, which is itself the finding).
func r108kindsCall(f func()) (panicked string) {
	defer func() {
		if r := recover(); r != nil {
			panicked = fmt.Sprint(r)
		}
	}()
	f()
	return ""
}

// r108kindsRender turns a result into stable text.
func r108kindsRender(v interface{}) string {
	if e, ok := v.(error); ok && e != nil {
		return "error: " + e.Error()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("(%T unencodable)", v)
	}
	return string(b)
}

// r108kindsRun feeds n seeded acyclic values (the first 58 cover one kind
// each) through f with recover, and fails the test on a panic. With
// R108_KINDS_OUT set it also appends "entry i: result" lines, so the same file
// can be run in a pre-sweep export and the outputs compared.
func r108kindsRun(t *testing.T, entry string, n int, f func(v interface{}) interface{}) {
	t.Helper()
	var out *os.File
	if path := os.Getenv("R108_KINDS_OUT"); path != "" {
		var err error
		if out, err = os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = out.Close() }()
	}
	panics := map[string]int{}
	for i := 0; i < n; i++ {
		g := r108kindsNew(int64(i)*7919 + 17)
		var v interface{}
		if i < 58 {
			v = g.make(i, 2)
		} else {
			v = g.value(3)
		}
		var res interface{}
		p := r108kindsCall(func() { res = f(v) })
		line := r108kindsRender(res)
		if p != "" {
			line = "PANIC"
			panics[fmt.Sprintf("%s (first at i=%d, %T)", p, i, v)]++
		}
		if out != nil {
			_, _ = fmt.Fprintf(out, "%s %d: %s\n", entry, i, line)
		}
	}
	if len(panics) > 0 {
		keys := make([]string, 0, len(panics))
		for k := range panics {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		t.Errorf("%s panicked on acyclic input: %v", entry, keys)
	}
}
