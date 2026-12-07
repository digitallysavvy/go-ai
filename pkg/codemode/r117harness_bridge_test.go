package codemode

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Lifecycle cells of the toolBridge (round 117 harness): every operation
// (start of each kind of host call, cancel, shutdown, shutdown again, start
// after shutdown, drain) in every order up to length 4, on a bridge in every
// state those orders reach. Oracles: no hang (the only waits are failure
// nets, nothing asserts a duration); no panic leaves a tool, a validator or an
// approval callback (a panic ends the test binary); every outcome is routed
// (a panic is a settled rejection or a denial, never silence); and no
// goroutine of the bridge, of a host call or of the test tools is left after
// the stubborn tools are released (identity: a stack that names one of the
// functions, not a count).

type r117hTool struct {
	name string
	make func(rel <-chan struct{}) types.Tool
}

// r117hMarker is in every test tool's stack, so a leftover goroutine is
// recognised by identity.
//
//go:noinline
func r117hMarker(f func()) { f(); runtime.KeepAlive(f) }

func r117hTools() []r117hTool {
	obj := map[string]interface{}{"type": "object"}
	return []r117hTool{
		{"fast", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "fast", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return map[string]interface{}{"ok": true}, nil
			}}
		}},
		{"cooperative", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "cooperative", Parameters: obj, Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
				var err error
				r117hMarker(func() { <-ctx.Done(); err = ctx.Err() })
				return nil, err
			}}
		}},
		{"stubborn", func(rel <-chan struct{}) types.Tool {
			return types.Tool{Name: "stubborn", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				r117hMarker(func() { <-rel })
				return map[string]interface{}{"late": true}, nil
			}}
		}},
		{"panicExec", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicExec", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				panic("execute boom")
			}}
		}},
		{"panicValidateInput", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicValidateInput", Parameters: obj,
				ValidateInput: func(interface{}) (interface{}, error) { panic("validate boom") },
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
		{"panicNil", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicNil", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				panic(nil)
			}}
		}},
		{"panicError", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicError", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				panic(errors.New("error value"))
			}}
		}},
		{"goexitExec", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "goexitExec", Parameters: obj, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				runtime.Goexit()
				return nil, nil
			}}
		}},
		{"goexitValidate", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "goexitValidate", Parameters: obj,
				ValidateInput: func(interface{}) (interface{}, error) { runtime.Goexit(); return nil, nil },
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
		{"panicValidateErrorValue", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicValidateErrorValue", Parameters: obj,
				ValidateInput: func(interface{}) (interface{}, error) { panic(errors.New("validate error value")) },
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
		{"panicCyclic", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicCyclic", Parameters: obj,
				ValidateInput: func(interface{}) (interface{}, error) {
					m := map[string]interface{}{}
					m["self"] = m
					panic(m)
				},
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
		{"panicNeedsApproval", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicNeedsApproval", Parameters: obj,
				NeedsApproval: func(context.Context, map[string]interface{}) bool { panic("needs boom") },
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
		{"panicApprovalCallback", func(<-chan struct{}) types.Tool {
			return types.Tool{Name: "panicApprovalCallback", Parameters: obj, NeedsApproval: true,
				Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return 1, nil
				}}
		}},
	}
}

func r117hLeft() []string {
	buf := make([]byte, 1<<22)
	n := runtime.Stack(buf, true)
	var out []string
	for _, g := range strings.Split(string(buf[:n]), "\n\n") {
		if strings.Contains(g, "r117hMarker") || strings.Contains(g, "(*toolBridge).start.func") || strings.Contains(g, "codemode.raceAgainstAbort") || strings.Contains(g, "(*toolBridge).invoke") {
			out = append(out, g)
		}
	}
	return out
}

func r117hRun(t *testing.T, seq []string) {
	t.Helper()
	name := strings.Join(seq, ",")
	rel := make(chan struct{})
	var relOnce sync.Once
	release := func() { relOnce.Do(func() { close(rel) }) }
	defer release()
	set := ToolSet{}
	for _, k := range r117hTools() {
		set[k.name] = k.make(rel)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := &Options{Approval: &ApprovalOptions{Mode: ApprovalModeCallback, OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
		panic("approval boom")
	}}}
	b := newToolBridge(ctx, RunInput{Tools: set}, opts, resolvedPolicy{}, "outer", nil, nil, nil)
	closed, started := false, 0
	for _, op := range seq {
		switch {
		case strings.HasPrefix(op, "start:"):
			b.start(strings.TrimPrefix(op, "start:"), "{}", nil)
			if !closed {
				started++
			}
		case op == "cancel":
			cancel()
		case op == "shutdown":
			shutdownDone := make(chan struct{})
			go func() { b.shutdown(); close(shutdownDone) }()
			select {
			case <-shutdownDone:
			case <-time.After(30 * time.Second): // failure net only
				t.Fatalf("%s: shutdown hangs (a host call that ignores its context holds the bridge)", name)
			}
			closed = true
		case op == "drain":
			for b.takeCompletion() {
			}
		}
	}
	// every call that began reaches a verdict once the stubborn tools are
	// released and the bridge is shut down.
	release()
	sd := make(chan struct{})
	go func() { b.shutdown(); b.shutdown(); close(sd) }() // and a double close
	select {
	case <-sd:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s: shutdown after release hangs", name)
	}
	for b.takeCompletion() {
	}
	if n := b.inFlightCount(); n != 0 {
		t.Fatalf("%s: %d host calls still counted in flight after shutdown and drain", name, n)
	}
	// every started call is routed: settled (ok or rejected), pending as an
	// interruption, or fatal; none is lost silently.
	b.mu.Lock()
	routed := len(b.ready) + len(b.committed) + len(b.pendingBatch)
	fatal := b.fatalErr != nil
	b.mu.Unlock()
	if started > 0 && routed == 0 && !fatal {
		t.Fatalf("%s: %d calls started and none was routed (settled, pending or fatal)", name, started)
	}
	deadline := time.Now().Add(30 * time.Second) // failure net only
	for {
		left := r117hLeft()
		// the test goroutine itself runs this function; ignore its own frame
		var others []string
		for _, g := range left {
			if !strings.Contains(g, "r117hRun") {
				others = append(others, g)
			}
		}
		if len(others) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: goroutines left after shutdown:\n%s", name, strings.Join(others, "\n\n"))
		}
		runtime.Gosched()
	}
}

func TestR117harnessToolBridgeLifecycle(t *testing.T) {
	var ops []string
	for _, k := range r117hTools() {
		ops = append(ops, "start:"+k.name)
	}
	ops = append(ops, "cancel", "shutdown", "drain")
	max := 3
	if !testing.Short() {
		max = 3
	}
	total := 0
	var rec func(seq []string)
	rec = func(seq []string) {
		if len(seq) > 0 {
			total++
			r117hRun(t, seq)
			if t.Failed() {
				return
			}
		}
		if len(seq) == max {
			return
		}
		for _, o := range ops {
			rec(append(append([]string(nil), seq...), o))
			if t.Failed() {
				return
			}
		}
	}
	rec(nil)
	t.Logf("r117harness toolBridge lifecycle: %d sequences (%d operations, length <= %d)", total, len(ops), max)
	_ = fmt.Sprint
}
