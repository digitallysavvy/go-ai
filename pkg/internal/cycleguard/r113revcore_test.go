package cycleguard

import (
	"errors"
	"fmt"
	"testing"
)

type r113S struct{ A any }

func (r113S) String() string { return "S!" }

type r113G struct{ A any }

func (r113G) GoString() string { return "G!" }

type r113F struct{ A any }

func (r113F) Format(f fmt.State, c rune) { _, _ = fmt.Fprintf(f, "F<%c>", c) }

type r113E struct{ A any }

func (r113E) Error() string { return "E!" }

func TestR113revcoreFmtDiff(t *testing.T) {
	m := map[string]any{"a": []any{1, "x", nil}, "b": &r113S{1}}
	vals := []any{nil, 1, "s", 1.5, []int{1, 2}, m, &m, r113S{}, &r113S{}, r113G{}, r113F{}, &r113F{}, r113E{}, struct{ P *int }{}, [2]any{1, m}, errors.New("x"), []byte("ab"), map[int]string{2: "a", 1: "b"}}
	verbs := []string{"%v", "%+v", "%#v", "%T", "%s", "%q", "%d", "%x", "%p", "%5v", "%-5v|", "%[1]v", "%[2]v %[1]v", "%*d", "%.2v", "%%", "%v %v", "%T %v", "%v %T", "%[1]T %[1]v", "%!", "%z", "%[3]v", "%w", "%[1]*v", "%.*v", "%[2]*[1]d", "%6.2f"}
	for _, f := range verbs {
		for _, a := range vals {
			for _, b := range []any{nil, 3, a} {
				want := fmt.Sprintf(f, a, b)
				if got := Sprintf(f, a, b); got != want {
					t.Errorf("Sprintf(%q, %#v, %#v): %q != %q", f, a, b, got, want)
				}
				wE := fmt.Errorf(f, a, b)
				gE := Errorf(f, a, b)
				if wE.Error() != gE.Error() || errors.Unwrap(wE) != errors.Unwrap(gE) {
					t.Errorf("Errorf(%q,%v): %q != %q", f, a, gE, wE)
				}
			}
		}
	}
	inner := errors.New("in")
	e := Errorf("x %w y %v", inner, []any{1})
	if !errors.Is(e, inner) {
		t.Fatal("wrap lost")
	}
	// cyclic
	cm := map[string]any{}
	cm["self"] = cm
	for _, f := range []string{"%v", "%T %v", "%[1]v", "%*d %v", "%[2]*[1]v", "%d %w", "%v %[1]T", "%s"} {
		s := Sprintf(f, cm, 3)
		_ = s
		_ = Errorf(f, cm, errors.New("e"))
	}
	// %T-only with index
	for _, c := range []struct {
		f    string
		a    []any
		want string
	}{
		{"%[1]T", []any{cm}, "map[string]interface {}"},
		{"%[2]T %[1]d", []any{3, cm}, "map[string]interface {} 3"},
		{"%*d|%T", []any{3, 4, cm}, "  4|map[string]interface {}"},
		{"%[1]T %[1]T", []any{cm}, "map[string]interface {} map[string]interface {}"},
	} {
		if got := Sprintf(c.f, c.a...); got != c.want {
			t.Errorf("%q: %q != %q", c.f, got, c.want)
		}
	}
	_ = Sprintf("%T", cm)
	// Stringer holding cycle
	st := &r113S{}
	st.A = st
	t.Log(Sprintf("%v|%s|%+v", st, st, st))
	ft := &r113F{}
	ft.A = ft
	t.Log(Sprintf("%v", ft))
}
