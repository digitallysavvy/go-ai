package jsonstr

import (
	"encoding/json"
	"testing"
)

type r113kText struct{ N int }

func (k r113kText) MarshalText() ([]byte, error) { return []byte("k<>"), nil }

type r113kPtr struct{ N int }

func (k *r113kPtr) MarshalText() ([]byte, error) { return []byte("kp"), nil }

type r113tagsAll struct {
	B   bool     `json:"b,string"`
	I   int      `json:"i,string"`
	I8  int8     `json:"i8,string"`
	I16 int16    `json:"i16,string"`
	I32 int32    `json:"i32,string"`
	I64 int64    `json:"i64,string"`
	U   uint     `json:"u,string"`
	U8  uint8    `json:"u8,string"`
	U16 uint16   `json:"u16,string"`
	U32 uint32   `json:"u32,string"`
	U64 uint64   `json:"u64,string"`
	UP  uintptr  `json:"up,string"`
	F32 float32  `json:"f32,string"`
	F64 float64  `json:"f64,string"`
	S   string   `json:"s,string"`
	PB  *bool    `json:"pb,string"`
	PI  *int     `json:"pi,string"`
	PF  *float64 `json:"pf,string"`
	PS  *string  `json:"ps,string"`
	NPI *int     `json:"npi,string"`
	Sl  []int    `json:"sl,string"` //nolint:staticcheck // the string option on a slice is part of the differential
	Any any
}

type r113names struct {
	unexp int
	Dash  int    `json:"-"`
	DashC int    `json:"-,"` //nolint:staticcheck // "-," names the field "-"
	Empty string `json:",omitempty"`
	Any   any
}
type r113dupA struct{ X int }
type r113dupB struct{ X int }
type r113dupEq struct {
	r113dupA
	r113dupB
	Any any
}
type r113dupTag struct {
	r113dupA
	r113dupB `json:"x"`
	Any      any
}
type r113dupTagged struct {
	r113dupA
	Y   int `json:"X"`
	Any any
}
type r113emb struct {
	*r113dupA
	Any any
}
type r113omit struct {
	S   []int           `json:"s,omitempty"`
	M   map[string]int  `json:"m,omitempty"`
	P   *int            `json:"p,omitempty"`
	St  struct{ A int } `json:"st,omitempty"`
	Zs  struct{ A int } `json:"zs,omitzero"`
	Zi  int             `json:"zi,omitzero"`
	Zm  map[string]int  `json:"zm,omitzero"`
	Zn  []int           `json:"zn,omitzero"`
	Ar  [0]int          `json:"ar,omitempty"`
	In  any             `json:"in,omitempty"`
	Any any
}
type r113maps struct {
	Mk  map[r113kText]int
	Mp  map[*r113kPtr]int
	Mi  map[int8]int
	Mu  map[uint64]string
	Mr  map[string]json.RawMessage
	Mn  map[string]json.Number
	Ms  map[string]string
	Ns  map[string]int
	Es  map[string]int
	Sl  []int
	Esl []int
	Any any
}

func TestR113revcoreDiff3(t *testing.T) {
	one, tr, f, s := 1, true, 1.5, "q"
	cases := map[string]any{
		"tags":   r113tagsAll{B: true, I: -1, I8: 2, I16: 3, I32: 4, I64: 5, U: 6, U8: 7, U16: 8, U32: 9, U64: 10, UP: 11, F32: 1.5, F64: 2.5, S: "x\"y", PB: &tr, PI: &one, PF: &f, PS: &s},
		"names":  r113names{unexp: 1, Dash: 2, DashC: 3},
		"dupeq":  r113dupEq{},
		"duptag": r113dupTag{},
		"dupT2":  r113dupTagged{},
		"emb":    r113emb{r113dupA: &r113dupA{4}},
		"embnil": r113emb{},
		"omit":   r113omit{},
		"omit2":  r113omit{S: []int{}, M: map[string]int{}, P: new(int), Zm: map[string]int{}, Zn: []int{}},
		"maps":   r113maps{Mk: map[r113kText]int{{1}: 1}, Mp: map[*r113kPtr]int{{1}: 2}, Mi: map[int8]int{-3: 1, 2: 2}, Mu: map[uint64]string{5: "a", 10: "<b>"}, Mr: map[string]json.RawMessage{"a": json.RawMessage(`{"x":"<"}`)}, Mn: map[string]json.Number{"a": "1.50"}, Ms: map[string]string{"<": "&"}, Es: map[string]int{}, Esl: []int{}},
		"nilmap": r113maps{},
	}
	for n, v := range cases {
		for _, wrap := range []string{"v", "ptr"} {
			x := v
			if wrap == "ptr" {
				x = &v
			}
			want, werr := json.Marshal(x)
			got, gerr := StdMarshalOmittingUnsupported(x)
			if (werr == nil) != (gerr == nil) || string(want) != string(got) {
				t.Errorf("%s/%s:\n want %s %v\n got  %s %v", n, wrap, want, werr, got, gerr)
			}
		}
	}
	// unsupported key kinds and nil maps of them: encoding/json errors on the type
	for n, v := range map[string]any{
		"bool key nil": struct{ M map[bool]any }{},
		"bool key":     struct{ M map[bool]any }{M: map[bool]any{true: 1}},
		"float key nil": struct {
			M map[float64]any
			A any
		}{},
		"struct key nil": struct{ M map[struct{ A int }]any }{},
	} {
		_, werr := json.Marshal(v)
		_, gerr := StdMarshalOmittingUnsupported(v)
		if (werr == nil) != (gerr == nil) {
			t.Errorf("%s: json err %v, ours %v", n, werr, gerr)
		}
	}
}
