package jsonstr

import (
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
