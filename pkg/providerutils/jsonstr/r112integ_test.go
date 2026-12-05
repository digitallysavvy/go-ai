package jsonstr

import (
	"encoding/json"
	"runtime"
	"testing"
)

type r112integNode struct {
	Next  *r112integNode `json:"next,omitempty"`
	Extra interface{}    `json:"extra,omitempty"`
	N     int            `json:"n,string"`
}

func r112integMapChain(n int) interface{} {
	var v interface{} = map[string]interface{}{"leaf": 1, "f": func() {}}
	for i := 0; i < n; i++ {
		v = map[string]interface{}{"k": v, "f": func() {}}
	}
	return v
}

func r112integPtrChain(n int) interface{} {
	var cur *r112integNode
	for i := 0; i < n; i++ {
		cur = &r112integNode{Next: cur, Extra: "x", N: i}
	}
	return cur
}

func r112integAllocBytes(t *testing.T, v interface{}) uint64 {
	t.Helper()
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	if _, err := StdMarshalOmittingUnsupported(v); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// StdMarshalOmittingUnsupported is linear in the depth of a value: doubling
// a chain doubles the bytes allocated (a per-member buffer copied up to the
// parent made it quadratic: a 10,000-level pointer chain took seconds and
// failed the kinds-matrix CPU bound of middleware.deepMergeProviderOptions).
func TestR112integOmittingMarshalIsLinearInDepth(t *testing.T) {
	for name, build := range map[string]func(int) interface{}{"map": r112integMapChain, "pointer": r112integPtrChain} {
		small := r112integAllocBytes(t, build(2000))
		large := r112integAllocBytes(t, build(8000))
		if ratio := float64(large) / float64(small); ratio > 6 {
			t.Errorf("%s chain: 4x the depth allocated %.1fx the bytes (%d -> %d): super-linear", name, ratio, small, large)
		}
	}
}

// Differential: in-place writing gives the bytes encoding/json gives for
// values without func / chan members, ",string" fields included.
func TestR112integOmittingMarshalMatchesEncodingJSON(t *testing.T) {
	for _, v := range []interface{}{
		r112integPtrChain(5),
		map[string]interface{}{"a": 1, "b": []interface{}{"x", nil, 2.5}, "c": map[string]interface{}{}},
		&r112integNode{N: 7, Extra: map[string]interface{}{"z": "q"}},
		struct {
			S string `json:"s,string"`
			B bool   `json:"b,string"`
			I interface{}
		}{"v\"", true, []interface{}{map[string]interface{}{"k": 1}}},
	} {
		got, err := StdMarshalOmittingUnsupported(v)
		want, _ := json.Marshal(v)
		if err != nil || string(got) != string(want) {
			t.Errorf("got %s, %v; want %s", got, err, want)
		}
	}
	got, err := StdMarshalOmittingUnsupported(map[string]interface{}{"a": func() {}, "b": 1, "c": make(chan int)})
	if err != nil || string(got) != `{"b":1}` {
		t.Errorf("omitted members: got %s, %v", got, err)
	}
	got, err = StdMarshalOmittingUnsupported(struct {
		F func()      `json:"f"`
		A int         `json:"a"`
		C interface{} `json:"c"`
	}{func() {}, 1, make(chan int)})
	if err != nil || string(got) != `{"a":1}` {
		t.Errorf("omitted fields: got %s, %v", got, err)
	}
}
