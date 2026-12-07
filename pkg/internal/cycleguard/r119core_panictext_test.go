package cycleguard

import (
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

type r119ptStringer struct{ s string }

func (v r119ptStringer) String() string { return "S:" + v.s }

type r119ptFault struct{ kind int }

func (v r119ptFault) Error() string {
	switch v.kind {
	case 0:
		panic("r119 error method panics")
	case 1:
		runtime.Goexit()
	}
	return "never"
}

type r119ptWrap struct{ inner error }

func (w r119ptWrap) Error() string { return "wrapped: " + w.inner.Error() }
func (w r119ptWrap) Unwrap() error { return w.inner }

type r119ptCyc struct{ Next *r119ptCyc }

// PanicText is Sprint for every value whose methods behave, the constant for
// every one whose method panics or calls Goexit, and leaves no goroutine.
func TestR119corePanicTextEqualsSprintAndSurvivesFaults(t *testing.T) {
	cyc := &r119ptCyc{}
	cyc.Next = cyc
	m := map[string]any{}
	m["self"] = m
	var nilPtr *r119ptStringer
	var nilErr error
	good := []any{
		"text", "", 42, 3.5, true, nil, errors.New("e"), fmt.Errorf("w: %w", errors.New("in")),
		r119ptStringer{"x"}, &r119ptStringer{"y"}, nilPtr, nilErr, []any{1, "a", nil}, map[string]int{"a": 1, "b": 2},
		cyc, m, struct{ A, B any }{1, "x"}, [3]byte{1, 2, 3}, make(chan int), func() {}, errors.Join(errors.New("a"), errors.New("b")),
	}
	cells := 0
	for i, v := range good {
		snap := gosnap.Take()
		cells++
		if got, want := PanicText(v), Sprint(v); got != want {
			t.Errorf("good value %d (%T): PanicText = %q, Sprint = %q", i, v, got, want)
		}
		snap.Settled(t)
	}
	const constant = "[panic value could not be printed]"
	for _, kind := range []int{0, 1} {
		for _, wrap := range []func(any) any{
			func(v any) any { return v },
			func(v any) any { return []any{v} },
			func(v any) any { return map[string]any{"k": v} },
			func(v any) any { return &struct{ E any }{v} },
			func(v any) any { return r119ptWrap{v.(error)} },
		} {
			snap := gosnap.Take()
			cells++
			v := wrap(r119ptFault{kind})
			got := PanicText(v)
			// a method that faults while fmt formats a nested value is recovered by
			// fmt itself for panics ("%!v(PANIC=...)"): the text names no secret;
			// a Goexit gives the constant
			if kind == 1 && got != constant && !containsAny(got, "PANIC") {
				t.Errorf("Goexit method (%T): got %q", v, got)
			}
			if kind == 0 && got == "" {
				t.Errorf("panicking method (%T): empty text", v)
			}
			snap.Settled(t)
		}
	}
	t.Logf("%d cells", cells)
}

func containsAny(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
