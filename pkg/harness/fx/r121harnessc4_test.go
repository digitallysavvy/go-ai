package fx

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r121faultyErr struct {
	method string
	fire   func()
	inner  error
}

func (e *r121faultyErr) hit(m string) {
	if e.method == m {
		e.fire()
	}
}
func (e *r121faultyErr) Error() string { e.hit("Error"); return "caller error" }
func (e *r121faultyErr) Is(error) bool { e.hit("Is"); return false }
func (e *r121faultyErr) As(any) bool   { e.hit("As"); return false }
func (e *r121faultyErr) Unwrap() error { e.hit("Unwrap"); return e.inner }

// The error a caller's host tool returns is read (Is, As, Unwrap, Error) in the
// tool's own guarded run, before the session's lock is taken: a fault of any
// kind in any of those methods is the tool's failure, with a text, and the
// goroutine that reads the result goes on.
func TestR121harnessC4HostToolErrorMatrix(t *testing.T) {
	faults := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		faults = append(faults, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, f := range faults {
		for _, m := range []string{"Error", "Is", "As", "Unwrap"} {
			f, m := f, m
			cells = append(cells, faultcell.Cell{Name: f.Name + "/" + m, Run: func(t *testing.T) {
				bad := &r121faultyErr{method: m, fire: f.Fire}
				faultcell.Within(t, "callHostTool", func() {
					_, failure := callHostTool(func(context.Context, json.RawMessage) (any, error) { return nil, bad }, context.Background(), nil)
					if failure == nil || failure.err == nil {
						t.Error("no failure for a tool that returned an error")
						return
					}
					if failure.rich == nil && failure.text == "" {
						t.Error("the failure has no text")
					}
				})
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// The write-protection decision fails closed: a tool error that wraps the
// violation, or does not, and whose Is / As / Unwrap / Error faults in any way
// cancels the turn exactly when the decision could not be made or says violation.
func TestR121harnessC4ProtectionDecisionFailsClosed(t *testing.T) {
	faults := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		faults = append(faults, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, f := range faults {
		for _, m := range []string{"Error", "Is", "As", "Unwrap"} {
			for _, wrapsViolation := range []bool{true, false} {
				f, m, wraps := f, m, wrapsViolation
				name := f.Name + "/" + m + "/plain"
				if wraps {
					name = f.Name + "/" + m + "/wraps-violation"
				}
				cells = append(cells, faultcell.Cell{Name: name, Run: func(t *testing.T) {
					bad := &r121faultyErr{method: m, fire: f.Fire}
					if wraps {
						bad.inner = harnessutil.ErrWriteProtectionViolation
					}
					faultcell.Within(t, "callHostTool", func() {
						_, failure := callHostTool(func(context.Context, json.RawMessage) (any, error) { return nil, bad }, context.Background(), nil)
						if failure == nil {
							t.Error("no failure")
							return
						}
						// the decision reads Is and Unwrap; a fault there, or a real violation, cancels
						want := wraps || m == "Is" || m == "Unwrap"
						if failure.protected != want {
							t.Errorf("protected = %v, want %v", failure.protected, want)
						}
						if failure.text == "" && failure.rich == nil {
							t.Error("no text")
						}
					})
				}})
			}
		}
	}
	faultcell.RunAll(t, cells)
}

// A wrapper whose Is panics must not hide the violation behind it (verifier case).
type r121wrapIsPanics struct{ inner error }

func (z r121wrapIsPanics) Error() string        { return "caller wrap: " + z.inner.Error() }
func (z r121wrapIsPanics) Unwrap() error        { return z.inner }
func (z r121wrapIsPanics) Is(target error) bool { panic("Is boom") }

func TestR121harnessC4ProtectionViolationSurvivesFaultyIs(t *testing.T) {
	inner := harnessutil.ErrWriteProtectionViolation
	_, failure := callHostTool(func(context.Context, json.RawMessage) (any, error) { return nil, r121wrapIsPanics{inner} }, context.Background(), nil)
	if failure == nil || !failure.protected {
		t.Fatalf("protection violation not reported as protected: %+v", failure)
	}
}
