package policy

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Contract: an answer that is only seen at or after the deadline (or after a
// cancel) is a denial, whichever of the answer and the deadline the select saw
// first. Ordering is by channel (the client waits for ctx.Done, then answers),
// not by wall clock: the test asserts the outcome only.
func TestR118infraPolicyCallLateAnswerIsDenial(t *testing.T) {
	allow := map[string]any{"decision": "allow"}
	for i := 0; i < 300; i++ {
		client := r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) {
			<-ctx.Done()
			return allow, nil // answers exactly when the deadline fires
		})
		c := newPolicyCaller(client, "p", time.Millisecond, 0)
		res, err := c.call(context.Background(), map[string]any{"a": 1})
		if err == nil {
			t.Fatalf("iteration %d: an answer at the deadline was returned as a result: %v", i, res)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("iteration %d: err = %v, want the deadline", i, err)
		}
	}
}

func TestR118infraPolicyCallCancelledCallerIsDenial(t *testing.T) {
	for i := 0; i < 300; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		client := r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) {
			close(started)
			<-ctx.Done()
			return map[string]any{"decision": "allow"}, nil
		})
		c := newPolicyCaller(client, "p", -1, 0) // no timeout: only the caller's cancel
		go func() { <-started; cancel() }()
		if res, err := c.call(ctx, 1); err == nil {
			t.Fatalf("iteration %d: a cancelled call returned %v", i, res)
		}
	}
}

// An already-cancelled context: a client that ignores it and answers allow is
// still denied.
func TestR118infraPolicyCallPreCancelledIsDenial(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := r117policyClient(func(context.Context, string, any) (any, error) {
		return map[string]any{"decision": "allow"}, nil
	})
	for _, timeout := range []time.Duration{-1, 0, time.Hour} {
		c := newPolicyCaller(client, "p", timeout, 0)
		if res, err := c.call(ctx, 1); err == nil {
			t.Errorf("timeout %v: pre-cancelled call returned %v", timeout, res)
		}
	}
}

// On time answers still count (the deadline fix must not deny everything).
func TestR118infraPolicyCallOnTimeAnswerIsHonoured(t *testing.T) {
	client := r117policyClient(func(context.Context, string, any) (any, error) {
		return map[string]any{"decision": "allow"}, nil
	})
	c := newPolicyCaller(client, "p", time.Hour, 0)
	for i := 0; i < 200; i++ {
		res, err := c.call(context.Background(), map[string]any{"i": i})
		if err != nil || res == nil {
			t.Fatalf("iteration %d: %v %v", i, res, err)
		}
	}
}

// The matrix of client outcomes x deadline state: nothing but an on-time,
// non-nil, error-free answer is a result.
func TestR118infraPolicyCallOutcomeMatrix(t *testing.T) {
	type outcome struct {
		name   string
		fn     func(ctx context.Context) (any, error)
		wantOK bool
	}
	outs := []outcome{
		{"ok", func(context.Context) (any, error) { return map[string]any{"decision": "allow"}, nil }, true},
		{"nil result", func(context.Context) (any, error) { return nil, nil }, false},
		{"error", func(context.Context) (any, error) { return nil, errors.New("down") }, false},
		{"result and error", func(context.Context) (any, error) { return map[string]any{"decision": "allow"}, errors.New("down") }, false},
		{"panic", func(context.Context) (any, error) { panic("boom") }, false},
		{"panic nil", func(context.Context) (any, error) { panic(nil) }, false},
		{"late ok", func(ctx context.Context) (any, error) { <-ctx.Done(); return map[string]any{"decision": "allow"}, nil }, false},
		{"late error-free nil", func(ctx context.Context) (any, error) { <-ctx.Done(); return nil, nil }, false},
	}
	for _, o := range outs {
		o := o
		// An answer that must count gets a deadline no loaded machine can miss
		// (a 2 ms one flaked on CI: the answer is denied when the scheduler
		// delays it past the deadline, by design); the outcomes that wait for the
		// deadline keep the short one.
		timeout := time.Hour
		if strings.HasPrefix(o.name, "late") {
			timeout = time.Millisecond * 2
		}
		for i := 0; i < 20; i++ {
			c := newPolicyCaller(r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) { return o.fn(ctx) }), "p", timeout, 0)
			res, err := c.call(context.Background(), 1)
			if (err == nil) != o.wantOK {
				t.Fatalf("%s: err=%v res=%v wantOK=%v", o.name, err, res, o.wantOK)
			}
		}
	}
}

// Static-entry race: concurrent WrapMCPTools over one shared configuration and
// concurrent calls of the wrapped approvals (run with -race).
func TestR118infraWrapMCPToolsConcurrent(t *testing.T) {
	tools := map[string]types.Tool{"a": {Name: "a"}, "b": {Name: "b"}, "c": {Name: "c"}}
	fn := types.GenericToolApprovalFunc(func(o types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
	})
	one := types.SingleToolApprovalFunc(func(map[string]any, types.SingleToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
	})
	client := r117policyClient(func(context.Context, string, any) (any, error) { return map[string]any{"decision": "allow"}, nil })
	opa := NewOPAPolicy(client, OPAPolicyOptions{Path: "p"})
	configs := []types.ToolApprovalConfig{
		map[string]any{"a": "approved", "b": fn, "c": one, "z": nil},
		map[string]types.ToolApprovalValue{"a": "denied", "b": one},
		fn, opa, NewShadow(fn, ShadowOptions{Enforce: true}), "approved",
		map[string]any{"a": (*types.ToolApprovalResult)(nil), "b": &types.ToolApprovalResult{Status: "approved"}},
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		for _, cfg := range configs {
			cfg := cfg
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 20; i++ {
					w := WrapMCPTools(tools, cfg)
					switch f := w.ToolApproval.(type) {
					case types.GenericToolApprovalFunc:
						_ = f(types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a", Arguments: map[string]any{"x": 1}}})
					case map[string]any:
						for _, v := range f {
							if g, ok := v.(types.GenericToolApprovalFunc); ok {
								_ = g(types.ToolApprovalOptions{ToolCall: types.ToolCall{ToolName: "b"}})
							}
						}
					}
				}
			}()
		}
	}
	wg.Wait()
}

// End to end: an OPA policy whose client answers allow exactly at the deadline
// is a denial for every entry point (the function, the object, WrapMCPTools,
// Shadow with enforcement), never an approval.
func TestR118infraOPAAnswerAtTheDeadlineIsDenied(t *testing.T) {
	late := r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) {
		<-ctx.Done()
		return map[string]any{"decision": "allow"}, nil
	})
	opts := OPAPolicyOptions{Path: "p", Timeout: time.Millisecond}
	args := types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: "1", ToolName: "a", Arguments: map[string]any{"x": 1}}}
	tools := map[string]types.Tool{"a": {Name: "a"}}
	entries := map[string]func() types.ToolApprovalResult{
		"OPAPolicy":         func() types.ToolApprovalResult { return OPAPolicy(late, opts)(args) },
		"NewOPAPolicy.Func": func() types.ToolApprovalResult { return NewOPAPolicy(late, opts).Func()(args) },
		"WrapMCPTools": func() types.ToolApprovalResult {
			return WrapMCPTools(tools, NewOPAPolicy(late, opts)).ToolApproval.(types.GenericToolApprovalFunc)(args)
		},
		"WrapMCPTools-approved-default": func() types.ToolApprovalResult {
			return WrapMCPTools(tools, OPAPolicy(late, opts), types.ToolApprovalStatusApproved).ToolApproval.(types.GenericToolApprovalFunc)(args)
		},
		"Shadow-enforce": func() types.ToolApprovalResult {
			return Shadow(OPAPolicy(late, opts), ShadowOptions{Enforce: true})(args)
		},
	}
	for name, f := range entries {
		for i := 0; i < 100; i++ {
			if got := f(); got.Status == types.ToolApprovalStatusApproved {
				t.Fatalf("%s: iteration %d: an answer at the deadline approved the call", name, i)
			}
		}
	}
}
