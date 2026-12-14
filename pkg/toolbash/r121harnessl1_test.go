//go:build unix

package toolbash

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

type r121waitErr struct {
	method string
	fire   func()
}

func (e *r121waitErr) hit(m string) {
	if e.method == m {
		e.fire()
	}
}
func (e *r121waitErr) Error() string { e.hit("Error"); return "wait err" }
func (e *r121waitErr) Is(error) bool { e.hit("Is"); return false }
func (e *r121waitErr) As(any) bool   { e.hit("As"); return false }
func (e *r121waitErr) Unwrap() error { e.hit("Unwrap"); return nil }

type r121waitErrProcess struct {
	providerutils.SandboxProcess
	err error
}

func (p r121waitErrProcess) Wait() (providerutils.SandboxProcessResult, error) {
	res, _ := p.SandboxProcess.Wait()
	return res, p.err
}

type r121waitErrSandbox struct {
	providerutils.SandboxSession
	err error
}

func (s r121waitErrSandbox) Spawn(ctx context.Context, o providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	p, err := s.SandboxSession.Spawn(ctx, o)
	if err != nil {
		return nil, err
	}
	return r121waitErrProcess{p, s.err}, nil
}

// The error of the caller sandbox's Wait is read (As, Is, Unwrap) in an isolated
// call: a fault of any kind in any method is the tool's error, never a panic out
// of Execute (pkg/ai does not recover a tool's Execute on this path).
func TestR121harnessL1WaitErrorFaultMatrix(t *testing.T) {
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
				sb, _ := newSandbox(t)
				tool, err := CreateBashTool(context.Background(), Options{})
				if err != nil {
					t.Fatal(err)
				}
				faultcell.Within(t, "Execute", func() {
					_, err = tool.Execute(context.Background(), map[string]interface{}{"command": "true"}, types.ToolExecutionOptions{ToolCallID: "c", ExperimentalSandbox: r121waitErrSandbox{sb, &r121waitErr{method: m, fire: f.Fire}}})
				})
				if err == nil {
					t.Fatal("no error for a failed Wait")
				}
				if m != "Error" && !errors.Is(err, errWaitErrorUnreadable) {
					t.Fatalf("err = %v, want the fixed unreadable error", err)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
