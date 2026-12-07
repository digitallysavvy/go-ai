package deepgram

import (
	"errors"
	"fmt"
	"math"
	"testing"
)

type r106provStringer struct{ N int }

func (s r106provStringer) String() string { return fmt.Sprintf("stringer<%d>", s.N) }

type r106provPtrStringer struct{ N int }

func (s *r106provPtrStringer) String() string { return fmt.Sprintf("pstringer<%d>", s.N) }

type r106provNamedMap map[string]interface{}

type r106provNamedSlice []interface{}

type r106provInner struct{ V []interface{} }

type r106provStruct struct {
	A int
	B *int
	C map[string]interface{}
	d *r106provInner
	E *r106provInner
}

// r106provUnencodable returns acyclic Go values of every kind that can fail
// JSON encoding or reach a fmt fallback: they must print exactly as fmt does.
func r106provUnencodable() map[string]interface{} {
	n := 7
	shared := map[string]interface{}{"k": []interface{}{1, "a", nil}, "c": make(chan int)}
	inner := &r106provInner{V: []interface{}{shared, shared}}
	return map[string]interface{}{
		"nan":          math.NaN(),
		"inf":          math.Inf(-1),
		"complex":      complex(1, -2),
		"chan":         make(chan int),
		"nilchan":      (chan int)(nil),
		"func":         func() {},
		"mapChan":      map[string]interface{}{"a": make(chan int), "b": 1.5},
		"sliceChan":    []interface{}{make(chan int), "x", nil, true},
		"sharedTwice":  []interface{}{shared, shared, map[string]interface{}{"again": shared}},
		"namedMap":     r106provNamedMap{"f": func() {}, "s": "x"},
		"namedSlice":   r106provNamedSlice{make(chan int), r106provNamedMap{"a": 1}},
		"intKeyMap":    map[int]interface{}{2: make(chan int), 1: "a"},
		"boolKeyMap":   map[bool]string{true: "t", false: "f"},
		"struct":       r106provStruct{A: 1, B: &n, C: map[string]interface{}{"z": 1}, d: inner, E: inner},
		"structPtr":    &r106provStruct{A: 2, E: inner},
		"nilStructPtr": (*r106provStruct)(nil),
		"stringer":     r106provStringer{3},
		"ptrStringer":  &r106provPtrStringer{4},
		"stringerChan": []interface{}{r106provStringer{5}, &r106provPtrStringer{6}, make(chan int)},
		"error":        errors.New("boom"),
		"errorSlice":   []interface{}{errors.New("a"), fmt.Errorf("w: %w", errors.New("b")), func() {}},
		"bytes":        []byte("abc"),
		"array":        [3]interface{}{1, make(chan int), "x"},
		"nilMap":       map[string]interface{}(nil),
		"emptySlice":   []interface{}{},
		"ptrToSlice":   &[]interface{}{make(chan int)},
		"mixed":        []interface{}{math.NaN(), map[string]interface{}{"x": []float64{1, math.Inf(1)}}},
	}
}

func TestR106provDeepgramFallbackTextUnchanged(t *testing.T) {
	for name, v := range r106provUnencodable() {
		want := fmt.Sprint(v)
		if _, isFloat := v.(float64); isFloat {
			continue // JS number text, not the fallback
		}
		if _, isSlice := v.([]interface{}); isSlice {
			continue // joined element by element below
		}
		if got := jsStringOf(v); got != want {
			t.Errorf("%s: jsStringOf %q, want %q", name, got, want)
		}
		if got := deepgramJSString(v); got != want {
			t.Errorf("%s: deepgramJSString %q, want %q", name, got, want)
		}
		if got := deepgramQueryStringValue(v); got != want {
			t.Errorf("%s: deepgramQueryStringValue %q, want %q", name, got, want)
		}
		if got := deepgramQueryStringValue([]interface{}{v, v}); got != want+","+want {
			t.Errorf("%s: list %q", name, got)
		}
	}
}
