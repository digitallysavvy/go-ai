package codemode

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 120 closeout: the two approval sites of code mode (OnApprovalRequired
// and the tool's needs-approval function) are fail closed for a panic of any
// value (a denial naming the panic), for runtime.Goexit (a failure, the tool
// does not run) and when the run's context ends (aborted). The tool never runs
// and no hang.
func TestR120closeoutApprovalSitesFailClosed(t *testing.T) {
	type fault struct {
		name string
		fire func()
		exit bool
	}
	faults := []fault{
		{"panic-string", func() { panic("r120 boom") }, false},
		{"panic-error", func() { panic(errors.New("r120 boom")) }, false},
		{"panic-nil", func() { panic(nil) }, false}, //nolint:govet
		{"goexit", runtime.Goexit, true},
	}
	for _, pv := range panicvals.All() {
		pv := pv
		switch pv.Name {
		case "string", "error":
			continue
		}
		faults = append(faults, fault{"panic-" + pv.Name, func() { panic(pv.V) }, false})
	}
	sites := []struct {
		name  string
		build func(fire func(), ctxGate chan struct{}) (setting interface{}, opts *Options)
	}{
		{"OnApprovalRequired", func(fire func(), _ chan struct{}) (interface{}, *Options) {
			return true, &Options{Approval: &ApprovalOptions{OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
				fire()
				return Approved(), nil
			}}}
		}},
		{"needs-approval", func(fire func(), _ chan struct{}) (interface{}, *Options) {
			return types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
					fire()
					return false
				}),
				&Options{Approval: &ApprovalOptions{OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) { return Approved(), nil }}}
		}},
	}
	for _, site := range sites {
		for _, f := range faults {
			t.Run(site.name+"/"+f.name, func(t *testing.T) {
				t.Parallel()
				var ran atomic.Bool
				setting, opts := site.build(f.fire, nil)
				tools := ToolSet{"guarded": {
					Name: "guarded", Parameters: map[string]interface{}{"type": "object"}, NeedsApproval: setting,
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						ran.Store(true)
						return "ran", nil
					},
				}}
				type res struct {
					out interface{}
					err error
				}
				got := make(chan res, 1)
				go func() {
					out, err := RunCodeMode(context.Background(), RunInput{JS: "return await tools.guarded({});", Tools: tools, Options: opts})
					got <- res{out, err}
				}()
				var r res
				select {
				case r = <-got:
				case <-time.After(60 * time.Second): // failure net only
					t.Fatal("HANG")
				}
				if ran.Load() {
					t.Fatal("the tool ran although its approval function faulted")
				}
				if r.err == nil {
					t.Fatalf("the run succeeded: %v", r.out)
				}
				if !f.exit {
					var denied *ToolApprovalDeniedError
					if !errors.As(r.err, &denied) || !strings.Contains(r.err.Error(), "approval function panicked:") {
						t.Fatalf("err = %v (%T), want a denial naming the panic", r.err, r.err)
					}
				}
			})
		}
		t.Run(site.name+"/ctx-done", func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered := make(chan struct{})
			release := make(chan struct{})
			defer close(release)
			var ran atomic.Bool
			setting, opts := site.build(func() { close(entered); <-release }, nil)
			tools := ToolSet{"guarded": {
				Name: "guarded", Parameters: map[string]interface{}{"type": "object"}, NeedsApproval: setting,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					ran.Store(true)
					return "ran", nil
				},
			}}
			got := make(chan error, 1)
			go func() {
				_, err := RunCodeMode(ctx, RunInput{JS: "return await tools.guarded({});", Tools: tools, Options: opts})
				got <- err
			}()
			select {
			case <-entered:
			case <-time.After(60 * time.Second):
				t.Fatal("the approval function never ran")
			}
			cancel()
			select {
			case err := <-got:
				if err == nil {
					t.Fatal("the run succeeded after its context ended")
				}
			case <-time.After(60 * time.Second):
				t.Fatal("HANG: the run did not end with its context")
			}
			if ran.Load() {
				t.Fatal("the tool ran")
			}
		})
	}
}
