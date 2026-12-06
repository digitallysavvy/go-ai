package jsonstr

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

type r120go127Tags struct {
	A  int    `json:"a b"`
	B  int    `json:"é"`
	C  int    `json:"x'y"` //nolint:staticcheck // a malformed tag is the case under test
	D  int    `json:"o,omitempty,string"`
	E  string `json:"e,string"`
	F  func() `json:"f"`
	G  *int   `json:"g,string"`
	Fn func()
}

// The walker that omits func and chan members writes fixed bytes on both
// releases where they agree, and the documented per-release bytes where
// encoding/json itself differs (Go 1.27: a tag name stops at a quote, float
// map keys are written, invalid UTF-8 is written as U+FFFD itself).
func TestR120go127GoldenBytesOfTheOmittingWalker(t *testing.T) {
	one := 1
	for _, c := range []struct {
		name    string
		v       any
		want    string // Go 1.26
		wantV2  string // Go 1.27 (empty: same as want)
		wantErr bool
	}{
		{name: "func members", v: map[string]any{"b": 1, "a": func() {}, "c": []any{1, func() {}}}, want: `{"b":1,"c":[1,null]}`},
		{name: "int keys", v: map[int]any{10: 1, 9: func() {}, 2: "x"}, want: `{"10":1,"2":"x"}`},
		{name: "tags", v: r120go127Tags{A: 1, B: 2, C: 3, D: 4, E: "s", G: &one},
			want:   `{"a b":1,"é":2,"C":3,"o":"4","e":"\"s\"","g":"1"}`,
			wantV2: `{"a b":1,"é":2,"x":3,"o":"4","e":"\"s\"","g":"1"}`},
		{name: "float key", v: map[float64]any{1.5: 1, 2: func() {}}, wantErr: true, wantV2: `{"1.5":1}`},
		{name: "invalid utf-8", v: map[string]any{"k": "a\xffb", "f": func() {}},
			want:   "{\"k\":\"a\\ufffdb\"}",
			wantV2: "{\"k\":\"a\xef\xbf\xbdb\"}"},
	} {
		got, err := StdMarshalOmittingUnsupported(c.v)
		want := c.want
		wantErr := c.wantErr
		if jsontag.StdV2 {
			if c.wantV2 != "" {
				want, wantErr = c.wantV2, false
			}
		}
		if (err != nil) != wantErr || (err == nil && string(got) != want) {
			t.Errorf("%s: got %q (%v), want %q (error %v)", c.name, got, err, want, wantErr)
		}
	}
}

// A nil or empty map with a key type the encoder cannot use, next to a func the
// walker omits: the walker answers as the running encoder answers for the same
// value without the func (an error up to Go 1.26, where the key type itself is
// rejected; null or {} on Go 1.27, which judges a key only when there is one).
func TestR121OmittingWalkerJudgesUnsupportedMapKeyTypesLikeTheEncoder(t *testing.T) {
	for name, c := range map[string]struct{ with, twin any }{
		"nil float key map":   {map[string]any{"f": func() {}, "m": map[float64]int(nil)}, map[string]any{"m": map[float64]int(nil)}},
		"empty bool key map":  {map[string]any{"f": func() {}, "m": map[bool]int{}}, map[string]any{"m": map[bool]int{}}},
		"nil chan key map":    {map[string]any{"f": func() {}, "m": map[chan int]int(nil)}, map[string]any{"m": map[chan int]int(nil)}},
		"float key with data": {map[string]any{"f": func() {}, "m": map[float64]int{1.5: 1}}, map[string]any{"m": map[float64]int{1.5: 1}}},
		"iface key with data": {map[string]any{"f": func() {}, "m": map[any]int{"a": 1}}, map[string]any{"m": map[any]int{"a": 1}}},
		"nil iface key map":   {map[string]any{"f": func() {}, "m": map[any]int(nil)}, map[string]any{"m": map[any]int(nil)}},
		// the walker's own path: the map type holds a func or chan, so it is walked, not delegated
		"nil float key map of funcs":     {map[string]any{"f": func() {}, "m": map[float64]func(){}}, map[string]any{"m": map[float64]func(){}}},
		"nil float key map of funcs (2)": {map[string]any{"f": func() {}, "m": (map[float64]func())(nil)}, map[string]any{"m": (map[float64]func())(nil)}},
		"empty bool key map of chans":    {map[string]any{"f": func() {}, "m": map[bool]chan int{}}, map[string]any{"m": map[bool]chan int{}}},
	} {
		want, werr := json.Marshal(c.twin)
		got, gerr := StdMarshalOmittingUnsupported(c.with)
		if (werr == nil) != (gerr == nil) || string(want) != string(got) {
			t.Errorf("%s: walker %s (%v), encoder on the twin %s (%v)", name, got, gerr, want, werr)
		}
	}
}
