package cycleguard

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

type r118ptPanics struct{}

func (r118ptPanics) Error() string { panic("inner") }

type r118ptGoexit struct{ secret string }

func (r118ptGoexit) Error() string { runtime.Goexit(); return "" }

type r118ptSelf map[string]any

// PanicText equals Sprint for every value fmt can print, and is a constant for
// one whose method panics or ends its goroutine (fmt itself recovers only the
// panic), without repeating anything of the value.
func TestR118infraPanicText(t *testing.T) {
	cyc := r118ptSelf{}
	cyc["me"] = cyc
	for _, v := range []any{"x", 5, errors.New("e: boom"), []any{1, "a"}, map[string]any{"k": 1}, nil, cyc, struct{ A, B string }{"a", "b"}} {
		if got, want := PanicText(v), Sprint(v); got != want {
			t.Errorf("%#v: %q, want %q", v, got, want)
		}
	}
	for _, v := range []any{r118ptGoexit{secret: "sk-SECRET"}} {
		got := PanicText(v)
		if got != "[panic value could not be printed]" || strings.Contains(got, "SECRET") {
			t.Errorf("Goexit value: %q", got)
		}
	}
	if got := PanicText(r118ptPanics{}); !strings.Contains(got, "PANIC") && got != "[panic value could not be printed]" {
		t.Errorf("panicking Error: %q", got)
	}
}
