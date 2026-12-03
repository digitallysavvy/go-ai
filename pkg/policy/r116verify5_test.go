package policy

import (
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// switchClient hangs (ignoring its context) while `hang` is set, else allows.
type r116v5Client struct {
	hang    atomic.Bool
	release chan struct{}
	calls   atomic.Int64
}

func (c *r116v5Client) Evaluate(context.Context, string, any) (any, error) {
	c.calls.Add(1)
	if c.hang.Load() {
		<-c.release
	}
	return map[string]any{"decision": "allow"}, nil
}

func r116v5Decide(ap types.GenericToolApprovalFunc) types.ToolApprovalStatus {
	return ap(r116v3Args("t")).Status
}

// Item 5: after a transient outage in which the client returns LATE, the object
// recovers (the late count drops); with a client that never returns, the
// object denies for good once maxLate calls hang (precondition for the docs).
func TestR116verify5LimiterRecoversWhenLateCallsReturn(t *testing.T) {
	c := &r116v5Client{release: make(chan struct{})}
	c.hang.Store(true)
	o := NewOPAPolicy(c, OPAPolicyOptions{Path: "p", Timeout: 5 * time.Millisecond, MaxLateEvaluations: 4})
	ap := o.Func()
	for i := 0; i < 12; i++ {
		if got := r116v5Decide(ap); got != types.ToolApprovalStatusDenied {
			t.Fatalf("call %d: %v", i, got)
		}
	}
	if n := c.calls.Load(); n != 4 {
		t.Fatalf("client started %d times, want 4", n)
	}
	c.hang.Store(false)
	// still hung goroutines: a healthy server is denied (the documented precondition)
	if got := r116v5Decide(ap); got != types.ToolApprovalStatusDenied {
		t.Fatalf("expected the over-limit denial while 4 calls hang, got %v", got)
	}
	close(c.release) // the late calls return
	deadline := time.Now().Add(5 * time.Second)
	for o.caller.late.Load() != 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if got := r116v5Decide(ap); got != types.ToolApprovalStatusApproved {
		t.Fatalf("after the late calls returned the policy still denies: %v", got)
	}
}

// Two policy objects over one hung client: the bound is per object.
func TestR116verify5LimiterIsPerObject(t *testing.T) {
	c := &r116v5Client{release: make(chan struct{})}
	c.hang.Store(true)
	defer close(c.release)
	a, b := NewOPAPolicy(c, OPAPolicyOptions{Path: "p", Timeout: 5 * time.Millisecond, MaxLateEvaluations: 4}).Func(), NewOPAPolicy(c, OPAPolicyOptions{Path: "p", Timeout: 5 * time.Millisecond, MaxLateEvaluations: 4}).Func()
	for i := 0; i < 20; i++ {
		r116v5Decide(a)
		r116v5Decide(b)
	}
	t.Logf("two objects, one hung client: client started %d times (bound is per object: 2 x 4)", c.calls.Load())
	if c.calls.Load() != 8 {
		t.Fatalf("started %d", c.calls.Load())
	}
}

// Item 4: OnDecision runs on another goroutine; the event's input must not
// alias the live tool arguments (run under -race).
func TestR116verify5ShadowEventInputIsACopy(t *testing.T) {
	var wg sync.WaitGroup
	wg.Add(1)
	started := make(chan struct{})
	sh := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
		defer wg.Done()
		<-started
		m, _ := e.ToolCall.Input.(map[string]any)
		for k := range m {
			_ = m[k]
		}
	}})
	args := r116v3Args("t")
	args.ToolCall.Arguments = map[string]any{"a": 1, "b": map[string]any{"c": 2}}
	sh(args)
	for i := 0; i < 1000; i++ {
		args.ToolCall.Arguments["a"] = i
		args.ToolCall.Arguments["b"].(map[string]any)["c"] = i
	}
	close(started)
	wg.Wait()
}

// A zero-value OPAApproval (a struct literal from outside the package) has no
// caller: v0.5.3 denied ("policy client is nil"); it must not panic.
func TestR116verify5ZeroValueOPAApprovalDenies(t *testing.T) {
	for name, a := range map[string]*OPAApproval{"literal": &OPAApproval{}, "new": new(OPAApproval)} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panicked: %v", r)
				}
			}()
			if got := a.Func()(r116v3Args("t")); got.Status != types.ToolApprovalStatusDenied {
				t.Fatalf("got %v", got)
			}
		})
	}
}
