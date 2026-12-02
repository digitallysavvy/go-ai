package cycleguard

import (
	"encoding/json"
	"testing"
)

// Agreement of SharedRepeats with encoding/json: for every position of a
// ladder, the JSON text grows 2^k if and only if SharedRepeats reports the
// repeats. Each builder makes a typed k-level ladder with the children in one
// kind of position.

// Types written out one by one (a Go type cannot be generic over the position).
type r114jT1 struct{ L, R *r114jT1 } // exported pointers
type r114jT2 struct {
	l, r *r114jT2
	V    int
}                                         // unexported (not written)
type R114jT3Inner struct{ L, R *r114jT3 } // embedded exported value
type r114jT3 struct{ R114jT3Inner }       //
type r114jT3b struct{ L, R *r114jT3c }    //
type r114jT3c struct{ r114jT3b }          // embedded unexported value
type R114jT4Inner struct{ L, R *r114jT4 } //
type r114jT4 struct{ *R114jT4Inner }      // embedded exported pointer
type r114jT5Inner struct{ L, R *r114jT5 } //
type r114jT5 struct{ *r114jT5Inner }      // embedded unexported pointer
type r114jT6 struct {
	L *r114jT6 `json:"-"`
	R *r114jT6 `json:"-"`
	V int
}
type r114jT7 struct {
	L *r114jT7 `json:"l,omitempty"`
	R *r114jT7 `json:"r,omitempty"`
}
type r114jT8 struct{ L, R *r114jT8 }
type r114jT9 struct{ L, R interface{} }
type r114jT10 struct{ M map[string]*r114jT10 }
type r114jT11 struct{ S []*r114jT11 }
type r114jT12 struct{ A [2]*r114jT12 }
type r114jT13 struct{ L, R **r114jT13 }
type r114jT14 struct{ M map[int]*r114jT14 }
type r114jT15 struct{ M map[r114jKey]*r114jT15 }
type r114jT16 struct {
	L *r114jT16 `json:"left"`
	R *r114jT16 `json:"right,string"`
}
type r114jKey string

func (k r114jKey) MarshalText() ([]byte, error) { return []byte(k), nil }

// marshalers: the node is written by its method (one value, no ladder)
type r114jM1 struct{ L, R *r114jM1 }

func (r114jM1) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }

type r114jM2 struct{ L, R *r114jM2 }

func (*r114jM2) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }

type r114jM3 struct{ L, R *r114jM3 }

func (r114jM3) MarshalText() ([]byte, error) { return []byte(`x`), nil }

type r114jM4 struct{ L, R *r114jM4 }

func (*r114jM4) MarshalText() ([]byte, error) { return []byte(`x`), nil }

// a marshaler-typed field holding a plain ladder below it
type r114jW struct{ Inner *r114jWI }
type r114jWI struct{ L, R *r114jWI }

func r114jBuild[T any](k int, mk func(below *T) *T) *T {
	n := new(T)
	for i := 0; i < k; i++ {
		n = mk(n)
	}
	return n
}

func TestR114revdagSharedRepeatsAgreesWithEncodingJSON(t *testing.T) {
	cases := map[string]func(k int) any{
		"exported":   func(k int) any { return r114jBuild(k, func(b *r114jT1) *r114jT1 { return &r114jT1{b, b} }) },
		"unexported": func(k int) any { return r114jBuild(k, func(b *r114jT2) *r114jT2 { return &r114jT2{l: b, r: b} }) },
		"embedded exported value": func(k int) any {
			return r114jBuild(k, func(b *r114jT3) *r114jT3 { return &r114jT3{R114jT3Inner{b, b}} })
		},
		"embedded unexported value": func(k int) any {
			return r114jBuild(k, func(b *r114jT3c) *r114jT3c { return &r114jT3c{r114jT3b{b, b}} })
		},
		"embedded exported pointer": func(k int) any {
			return r114jBuild(k, func(b *r114jT4) *r114jT4 { return &r114jT4{&R114jT4Inner{b, b}} })
		},
		"embedded unexported pointer": func(k int) any {
			return r114jBuild(k, func(b *r114jT5) *r114jT5 { return &r114jT5{&r114jT5Inner{b, b}} })
		},
		"json dash": func(k int) any { return r114jBuild(k, func(b *r114jT6) *r114jT6 { return &r114jT6{L: b, R: b} }) },
		"omitempty": func(k int) any { return r114jBuild(k, func(b *r114jT7) *r114jT7 { return &r114jT7{b, b} }) },
		"interface": func(k int) any { return r114jBuild(k, func(b *r114jT9) *r114jT9 { return &r114jT9{b, b} }) },
		"map string": func(k int) any {
			return r114jBuild(k, func(b *r114jT10) *r114jT10 { return &r114jT10{map[string]*r114jT10{"a": b, "b": b}} })
		},
		"map int key": func(k int) any {
			return r114jBuild(k, func(b *r114jT14) *r114jT14 { return &r114jT14{map[int]*r114jT14{1: b, 2: b}} })
		},
		"map text key": func(k int) any {
			return r114jBuild(k, func(b *r114jT15) *r114jT15 { return &r114jT15{map[r114jKey]*r114jT15{"a": b, "b": b}} })
		},
		"slice": func(k int) any {
			return r114jBuild(k, func(b *r114jT11) *r114jT11 { return &r114jT11{[]*r114jT11{b, b}} })
		},
		"array": func(k int) any {
			return r114jBuild(k, func(b *r114jT12) *r114jT12 { return &r114jT12{[2]*r114jT12{b, b}} })
		},
		"pointer pointer": func(k int) any {
			return r114jBuild(k, func(b *r114jT13) *r114jT13 { pb := &b; return &r114jT13{pb, pb} })
		},
		"renamed tags":               func(k int) any { return r114jBuild(k, func(b *r114jT16) *r114jT16 { return &r114jT16{b, b} }) },
		"marshaler value receiver":   func(k int) any { return r114jBuild(k, func(b *r114jM1) *r114jM1 { return &r114jM1{b, b} }) },
		"marshaler pointer receiver": func(k int) any { return r114jBuild(k, func(b *r114jM2) *r114jM2 { return &r114jM2{b, b} }) },
		"text marshaler value":       func(k int) any { return r114jBuild(k, func(b *r114jM3) *r114jM3 { return &r114jM3{b, b} }) },
		"text marshaler pointer":     func(k int) any { return r114jBuild(k, func(b *r114jM4) *r114jM4 { return &r114jM4{b, b} }) },
		"value struct holding ladder": func(k int) any {
			return r114jW{Inner: r114jBuild(k, func(b *r114jWI) *r114jWI { return &r114jWI{b, b} })}
		},
		"slice of struct values": func(k int) any {
			l := r114jBuild(k, func(b *r114jT1) *r114jT1 { return &r114jT1{b, b} })
			return []r114jT1{*l, *l}
		},
		"map of struct values": func(k int) any {
			l := r114jBuild(k, func(b *r114jT1) *r114jT1 { return &r114jT1{b, b} })
			return map[string]r114jT1{"a": *l, "b": *l}
		},
	}
	for name, build := range cases {
		small, err1 := json.Marshal(build(6))
		big, err2 := json.Marshal(build(10))
		if err1 != nil || err2 != nil {
			t.Errorf("%s: marshal: %v %v", name, err1, err2)
			continue
		}
		grows := len(big) > 8*len(small)
		repeats := SharedRepeats(build(10), 100) > 100
		if grows != repeats {
			t.Errorf("%s: json grows 2^k = %v (%d -> %d bytes) but SharedRepeats reports repeats = %v", name, grows, len(small), len(big), repeats)
		}
	}
}
