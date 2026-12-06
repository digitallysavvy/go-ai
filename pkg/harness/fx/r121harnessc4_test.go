package fx

import (
	"context"
	"encoding/json"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

type r121faultyErr struct {
	method string
	fire   func()
}

func (e *r121faultyErr) hit(m string) {
	if e.method == m {
		e.fire()
	}
}
func (e *r121faultyErr) Error() string { e.hit("Error"); return "caller error" }
func (e *r121faultyErr) Is(error) bool { e.hit("Is"); return false }
func (e *r121faultyErr) As(any) bool   { e.hit("As"); return false }
func (e *r121faultyErr) Unwrap() error { e.hit("Unwrap"); return nil }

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
