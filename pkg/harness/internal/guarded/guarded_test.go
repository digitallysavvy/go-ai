package guarded

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

type badErr struct{}

func (badErr) Error() string { panic("Error method panics") }

func TestRunCallerOutcomes(t *testing.T) {
	cyc := map[string]any{}
	cyc["self"] = cyc
	sentinel := errors.New("plain")
	for _, c := range []struct {
		name string
		fn   func() (int, error)
		want string // substring of the error; "" none
		val  int
	}{
		{"ok", func() (int, error) { return 7, nil }, "", 7},
		{"error passes through", func() (int, error) { return 0, sentinel }, "plain", 0},
		{"panic string", func() (int, error) { panic("boom") }, "x panicked: boom", 0},
		{"panic nil", func() (int, error) { panic(nil) }, "x panicked:", 0},
		{"panic error whose Error panics", func() (int, error) { panic(badErr{}) }, "x panicked:", 0},
		{"panic cyclic value", func() (int, error) { panic(cyc) }, "x panicked:", 0},
		{"goexit", func() (int, error) { runtime.Goexit(); return 1, nil }, "x ended its goroutine (runtime.Goexit)", 0},
	} {
		v, err := RunCaller("x", c.fn)
		if c.want == "" {
			if err != nil || v != c.val {
				t.Errorf("%s: got (%d, %v)", c.name, v, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) || v != 0 {
			t.Errorf("%s: got (%d, %v), want error containing %q", c.name, v, err, c.want)
		}
	}
	if err := Run("y", func() { runtime.Goexit() }); err == nil || !strings.Contains(err.Error(), "Goexit") {
		t.Errorf("Run goexit: %v", err)
	}
}
