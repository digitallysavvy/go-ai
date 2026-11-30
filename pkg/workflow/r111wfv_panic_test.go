package workflow

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

type r111wfvPanicWith struct{ p interface{} }

func (m r111wfvPanicWith) MarshalJSON() ([]byte, error) { panic(m.p) }

type r111wfvPanicText struct{ p interface{} }

func (m r111wfvPanicText) MarshalText() ([]byte, error) { panic(m.p) }

type r111wfvNilDeref struct{ p *int }

func (m r111wfvNilDeref) MarshalJSON() ([]byte, error) { return []byte(fmt.Sprint(*m.p)), nil }

// r111wfvRun validates in and returns the issue text or the recovered panic.
func r111wfvRun(sch map[string]interface{}, in interface{}) (issues string, panicked interface{}) {
	defer func() { panicked = recover() }()
	_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t", Parameters: sch}, in)
	return strings.TrimPrefix(fmt.Sprint(err), r110wfvPrefix), nil
}

// TestR111wfvAbortHandlerPropagates: a caller marshaler that panics with
// http.ErrAbortHandler (or an error wrapping it) is not turned into an
// issue: the panic propagates, through every recover site (the view, an enum
// / const comparison, the issue text).
func TestR111wfvAbortHandlerPropagates(t *testing.T) {
	wrapped := fmt.Errorf("wrapped: %w", http.ErrAbortHandler)
	for _, p := range []interface{}{http.ErrAbortHandler, wrapped} {
		for _, in := range []interface{}{
			r111wfvPanicWith{p},
			map[string]interface{}{"x": []interface{}{r111wfvPanicWith{p}}},
			map[r111wfvPanicText]int{{p}: 1},
		} {
			for _, sch := range []map[string]interface{}{{}, {"enum": []interface{}{1}}} {
				_, got := r111wfvRun(sch, in)
				if got != p {
					t.Errorf("%v in %T: recovered %v, want the sentinel to propagate", p, in, got)
				}
			}
		}
	}
	for _, f := range []func(){
		func() { ajvJSONEqual(r111wfvPanicWith{http.ErrAbortHandler}, r111wfvPanicWith{1}) },
		func() { ajvJSONString(r111wfvPanicWith{http.ErrAbortHandler}) },
		func() { ajvPanicText(r111wfvErrPanics{}) },
	} {
		func() {
			defer func() {
				if p := recover(); p != http.ErrAbortHandler {
					t.Errorf("recovered %v, want http.ErrAbortHandler", p)
				}
			}()
			f()
		}()
	}
}

type r111wfvErrPanics struct{}

func (r111wfvErrPanics) Error() string { panic(http.ErrAbortHandler) }

type r111wfvLongErr struct{}

func (r111wfvLongErr) Error() string { return strings.Repeat("e", 1<<20) }

// TestR111wfvMarshalerPanicValueIsBounded: a caller marshaler that panics
// with a string, an error, a runtime error of its own (nil dereference) or a
// self-referencing value is one issue naming the path; the panic value is
// quoted through the bounded printer (strings and error text cut at 120
// bytes; other values by type only).
func TestR111wfvMarshalerPanicValueIsBounded(t *testing.T) {
	self := map[string]interface{}{}
	self["self"] = self
	cases := []struct {
		in   interface{}
		want string
	}{
		{r111wfvPanicWith{"boom"}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvPanicWith panicked: "boom")`},
		{r111wfvPanicWith{errors.New("bad")}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvPanicWith panicked: "bad")`},
		{r111wfvPanicWith{self}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvPanicWith panicked: a map[string]interface {})`},
		{r111wfvPanicWith{42}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvPanicWith panicked: 42)`},
		{r111wfvPanicWith{r111wfvErrPanicsOther{}}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvPanicWith panicked: a workflow.r111wfvErrPanicsOther)`},
		{r111wfvNilDeref{}, `data/a/0 must be JSON-encodable (encoding workflow.r111wfvNilDeref panicked: "runtime error: invalid memory address or nil pointer dereference")`},
	}
	for _, c := range cases {
		got, p := r111wfvRun(map[string]interface{}{}, map[string]interface{}{"a": []interface{}{c.in}})
		if p != nil || got != c.want {
			t.Errorf("%T: got %q (panic %v), want %q", c.in, got, p, c.want)
		}
	}
	got, _ := r111wfvRun(map[string]interface{}{}, []interface{}{r111wfvPanicWith{strings.Repeat("x", 1<<20)}, r111wfvPanicWith{r111wfvLongErr{}}})
	if len(got) > 400 || !strings.Contains(got, `panicked: "xxx`) || !strings.Contains(got, `..."`) {
		t.Errorf("long panic text: %d bytes: %.300q", len(got), got)
	}
}

type r111wfvErrPanicsOther struct{}

func (r111wfvErrPanicsOther) Error() string { panic("again") }

// TestR111wfvWalkerPanicPropagates: a runtime error in the walker's own code
// is not reported as an issue about the input: it propagates (the hook runs
// inside the walk, so a panic there stands for a walker defect).
func TestR111wfvWalkerPanicPropagates(t *testing.T) {
	ajvHook = func(ev ajvEvent) {
		var s []int
		_ = s[ev.steps] // index out of range: a runtime.Error in the walk
	}
	defer func() { ajvHook = nil }()
	got, p := r111wfvRun(map[string]interface{}{"type": "object"}, map[string]interface{}{"a": 1.0})
	if _, ok := p.(interface{ RuntimeError() }); !ok {
		t.Fatalf("walker runtime error: issues %q, recovered %v; want the runtime error to propagate", got, p)
	}
}
