//go:build unix

package toolbash

import (
	"context"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r120redFaultReader reads the real stream, then faults.
type r120redFaultReader struct {
	io.Reader
	fire func()
}

func (r r120redFaultReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err == io.EOF {
		r.fire()
	}
	return n, err
}

// r120redFaultProcess is a caller sandbox's process whose stdout reader, stderr
// reader or Wait faults.
type r120redFaultProcess struct {
	providerutils.SandboxProcess
	where string
	fire  func()
}

func (p r120redFaultProcess) Stdout() io.Reader {
	if p.where == "stdout" {
		return r120redFaultReader{p.SandboxProcess.Stdout(), p.fire}
	}
	return p.SandboxProcess.Stdout()
}

func (p r120redFaultProcess) Stderr() io.Reader {
	if p.where == "stderr" {
		return r120redFaultReader{p.SandboxProcess.Stderr(), p.fire}
	}
	return p.SandboxProcess.Stderr()
}

func (p r120redFaultProcess) Wait() (providerutils.SandboxProcessResult, error) {
	res, err := p.SandboxProcess.Wait()
	if p.where == "wait" {
		p.fire()
	}
	return res, err
}

type r120redFaultSandbox struct {
	providerutils.SandboxSession
	where string
	fire  func()
}

func (s r120redFaultSandbox) Spawn(ctx context.Context, opts providerutils.SandboxProcessOptions) (providerutils.SandboxProcess, error) {
	p, err := s.SandboxSession.Spawn(ctx, opts)
	if err != nil {
		return nil, err
	}
	return r120redFaultProcess{SandboxProcess: p, where: s.where, fire: s.fire}, nil
}

// Round 120 (class sweep): the bash tool reads the output of, and waits for, a
// process of the CALLER's sandbox on goroutines it starts. A panic of any value
// or runtime.Goexit in the sandbox's reader or Wait must be the tool's error,
// not the end of the process (before: bare goroutines) and not a hang.
func TestR120redBashToolSandboxFaultsAreTheToolsError(t *testing.T) {
	kinds := []faultcell.Fault{{Name: "goexit", Fire: func() { runtime.Goexit() }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, faultcell.Fault{Name: "panic-" + v.Name, Fire: func() { panic(v.V) }})
	}
	var cells []faultcell.Cell
	for _, where := range []string{"stdout", "stderr", "wait"} {
		for _, k := range kinds {
			where, k := where, k
			cells = append(cells, faultcell.Cell{Name: where + "-" + k.Name, Run: func(t *testing.T) {
				sb, _ := newSandbox(t)
				tool, err := CreateBashTool(context.Background(), Options{})
				if err != nil {
					t.Fatal(err)
				}
				_, err = tool.Execute(context.Background(), map[string]interface{}{"command": "echo hi"}, types.ToolExecutionOptions{ToolCallID: "c", ExperimentalSandbox: r120redFaultSandbox{SandboxSession: sb, where: where, fire: k.Fire}})
				if err == nil {
					t.Fatal("Execute returned no error for a faulting sandbox")
				}
				if !strings.Contains(err.Error(), "panicked") && !strings.Contains(err.Error(), "Goexit") {
					t.Fatalf("error %q does not name the fault", err)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
