package jsonstr

import (
	"encoding/json"
	"testing"
	"time"
)

type r113Inner struct {
	A int
	B string `json:"b,omitempty"`
}
type r113PM struct{ X int }

func (p *r113PM) MarshalJSON() ([]byte, error) { return []byte(`"ptrm"`), nil }

type r113VM struct{ X int }

func (p r113VM) MarshalJSON() ([]byte, error) { return []byte(`"valm"`), nil }

type r113TM struct{ X int }

func (p r113TM) MarshalText() ([]byte, error) { return []byte("<t>"), nil }

type r113PZ struct{ X int }

func (p *r113PZ) IsZero() bool { return p.X == 0 }

type r113Hide struct {
	A int `json:"-"`
	r113HideIn
	Any any
}
type r113HideIn struct{ A string }

type r113Hide2 struct {
	A int `json:"a"`
	r113HideIn
	Any any
}
type r113BadTag struct {
	A   int  `json:"a b"`
	B   int  `json:"c,string"`
	P   *int `json:"p,string"`
	Q   *int `json:"q,string"`
	Any any
}
type r113Embed struct {
	r113Inner
	*r113PM
	Any any
}
type r113Zero struct {
	Z   r113PZ    `json:"z,omitzero"`
	T   time.Time `json:"t,omitzero"`
	PM  r113PM
	VM  r113VM
	TM  r113TM
	M   map[r113TM]int
	N   json.Number
	R   json.RawMessage
	S   string `json:"s,string"`
	H   string
	Any any
}

func TestR113revcoreDiff(t *testing.T) {
	one := 1
	cases := map[string]any{
		"hide":     r113Hide{A: 1, r113HideIn: r113HideIn{"x"}},
		"hide2":    r113Hide2{A: 1, r113HideIn: r113HideIn{"x"}},
		"badtag":   r113BadTag{A: 1, B: 2, P: &one},
		"embed":    r113Embed{r113Inner: r113Inner{1, "b"}, r113PM: &r113PM{2}},
		"embednil": r113Embed{},
		"zero":     r113Zero{N: "12", R: json.RawMessage(`{"a":1}`), S: "q", H: "<&>\u2028", M: map[r113TM]int{{1}: 1}},
		"zeroP":    &r113Zero{N: "12", R: json.RawMessage(`{"a":1}`), S: "q", H: "<&>", PM: r113PM{3}},
		"sl":       []r113Zero{{}, {PM: r113PM{1}}},
		"mp":       map[string]r113Zero{"a": {PM: r113PM{1}}},
	}
	for n, v := range cases {
		want, werr := json.Marshal(v)
		got, gerr := StdMarshalOmittingUnsupported(v)
		if (werr == nil) != (gerr == nil) || string(want) != string(got) {
			t.Errorf("%s:\n want %s %v\n got  %s %v", n, want, werr, got, gerr)
		}
	}
}

type r113Named int
type r113Un struct{ U int }
type r113More struct {
	r113Un
	*r113Un2
	Q   r113Named `json:",string"`
	F   float64   `json:",string"`
	B   bool      `json:",string"`
	PS  *string   `json:",string"`
	I   any       `json:",omitempty"`
	AR  [2]any
	MI  map[int]any
	MU  map[uint8]any
	By  []byte
	Ptr **int
	St  []r113Zero `json:",omitempty"`
	Z   r113PZ     `json:",omitzero"`
	ZP  *r113PZ    `json:",omitzero"`
	Em  struct{}   `json:",omitempty"`
	Any any
}
type r113Un2 struct{ V int }

func TestR113revcoreDiff2(t *testing.T) {
	s := "x"
	n := 3
	pn := &n
	cases := map[string]any{
		"more":   r113More{PS: &s, Q: 5, F: 1.5, B: true, I: 0, MI: map[int]any{3: 1, -1: "a", 10: nil}, MU: map[uint8]any{2: 1}, By: []byte("hi"), Ptr: &pn, r113Un: r113Un{1}, r113Un2: &r113Un2{2}},
		"more0":  r113More{},
		"nan":    r113More{F: 1},
		"nested": map[string]any{"a": []any{r113More{}, &r113Zero{}, nil, map[string]any{}}},
	}
	for n, v := range cases {
		want, werr := json.Marshal(v)
		got, gerr := StdMarshalOmittingUnsupported(v)
		if (werr == nil) != (gerr == nil) || string(want) != string(got) {
			t.Errorf("%s:\n want %s %v\n got  %s %v", n, want, werr, got, gerr)
		}
	}
}
