package policy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116crcoreClient struct {
	mu       sync.Mutex
	calls    int
	deadline bool
	until    time.Duration
	fn       func(ctx context.Context, path string, input any) (any, error)
}

func (c *r116crcoreClient) Evaluate(ctx context.Context, path string, input any) (any, error) {
	c.mu.Lock()
	c.calls++
	d, ok := ctx.Deadline()
	c.deadline = ok
	if ok {
		c.until = time.Until(d)
	}
	c.mu.Unlock()
	if c.fn != nil {
		return c.fn(ctx, path, input)
	}
	return map[string]any{"type": "approved"}, nil
}

// Mutation tests of policyCaller.call (round 116, ruling 7): each decision of
// the call that turns a failure into an error is pinned.
func TestR116crcoreCallErrorPaths(t *testing.T) {
	ctx := context.Background()

	t.Run("nil client is an error naming it", func(t *testing.T) {
		c := newPolicyCaller(nil, "p", time.Second, 0)
		_, err := c.call(ctx, map[string]any{})
		if err == nil || !strings.Contains(err.Error(), "policy client is nil") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a client error is the answer, whatever result comes with it", func(t *testing.T) {
		boom := errors.New("boom")
		cl := &r116crcoreClient{fn: func(context.Context, string, any) (any, error) {
			return map[string]any{"type": "approved"}, boom
		}}
		_, err := newPolicyCaller(cl, "p", time.Second, 0).call(ctx, map[string]any{})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v, want the client's error", err)
		}
	})

	t.Run("a client panic is an error", func(t *testing.T) {
		cl := &r116crcoreClient{fn: func(context.Context, string, any) (any, error) { panic("kaboom") }}
		_, err := newPolicyCaller(cl, "p", time.Second, 0).call(ctx, map[string]any{})
		if err == nil || !strings.Contains(err.Error(), "policy evaluation panicked") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("no result is the no-result error", func(t *testing.T) {
		cl := &r116crcoreClient{fn: func(context.Context, string, any) (any, error) { return nil, nil }}
		_, err := newPolicyCaller(cl, "p", time.Second, 0).call(ctx, map[string]any{})
		if !errors.Is(err, errNoPolicyResult) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestR116crcoreCallLateLimitAndDeadline(t *testing.T) {
	ctx := context.Background()
	newCaller := func(cl PolicyClient, timeout time.Duration, maxLate int64) *policyCaller {
		return &policyCaller{client: cl, path: "p", timeout: timeout, maxLate: maxLate, now: time.Now, late: map[uint64]time.Time{}}
	}

	t.Run("a limit of one refuses with one late evaluation", func(t *testing.T) {
		c := newCaller(&r116crcoreClient{}, time.Second, 1)
		c.late[1] = time.Now()
		if _, err := c.call(ctx, map[string]any{}); err == nil || !strings.Contains(err.Error(), "still running past their deadline") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("no limit never refuses", func(t *testing.T) {
		c := newCaller(&r116crcoreClient{}, time.Second, 0)
		c.late[1] = time.Now()
		if _, err := c.call(ctx, map[string]any{}); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("a zero timeout is the default deadline", func(t *testing.T) {
		cl := &r116crcoreClient{}
		if _, err := newCaller(cl, 0, 1).call(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		if !cl.deadline || cl.until <= 0 || cl.until > DefaultPolicyTimeout {
			t.Fatalf("deadline=%v until=%v, want one within %v", cl.deadline, cl.until, DefaultPolicyTimeout)
		}
	})
	t.Run("a negative timeout is no deadline", func(t *testing.T) {
		cl := &r116crcoreClient{}
		if _, err := newCaller(cl, -time.Second, 1).call(ctx, map[string]any{}); err != nil {
			t.Fatal(err)
		}
		if cl.deadline {
			t.Fatal("a negative timeout set a deadline")
		}
	})
}

// evaluateApprovalConfig reads a map[string]string with a "type" member as a
// decision for every call, and the stricter of that and the tool's own entry.
func TestR116crcoreStringMapApproval(t *testing.T) {
	eval := func(cfg map[string]string, tool string) (any, PolicyDecision) {
		args := types.ToolApprovalOptions{}
		args.ToolCall.ToolName = tool
		raw := evaluateApprovalConfig(cfg, args)
		return raw, decisionFromApproval(raw)
	}
	t.Run("a map of exactly the decision members is returned as it is", func(t *testing.T) {
		cfg := map[string]string{"type": "approved", "reason": "r"}
		raw, _ := eval(cfg, "t")
		if got, ok := raw.(map[string]string); !ok || !reflect.DeepEqual(got, cfg) {
			t.Fatalf("raw = %#v", raw)
		}
	})
	t.Run("a larger map: the tool's stricter own entry applies", func(t *testing.T) {
		_, d := eval(map[string]string{"type": "approved", "t": "denied"}, "t")
		if d.Type != types.ToolApprovalStatusDenied {
			t.Fatalf("decision = %+v", d)
		}
	})
	t.Run("a tool not listed keeps the map's decision", func(t *testing.T) {
		_, d := eval(map[string]string{"type": "approved", "reason": "r", "other": "denied"}, "zzz")
		if d.Type != types.ToolApprovalStatusApproved {
			t.Fatalf("decision = %+v", d)
		}
	})
	t.Run("the members type and reason are never a tool's own entry", func(t *testing.T) {
		cfg := map[string]string{"type": "approved", "reason": "denied", "extra": "x"}
		if _, d := eval(cfg, "reason"); d.Type != types.ToolApprovalStatusApproved {
			t.Fatalf("tool reason: decision = %+v", d)
		}
		if _, d := eval(map[string]string{"type": "approved", "reason": "denied", "extra": "x"}, "type"); d.Type != types.ToolApprovalStatusApproved {
			t.Fatalf("tool type: decision = %+v", d)
		}
	})
	t.Run("an equal rank keeps the map's own decision and reason", func(t *testing.T) {
		_, d := eval(map[string]string{"type": "denied", "reason": "A", "t": "denied"}, "t")
		if d.Type != types.ToolApprovalStatusDenied || d.Reason != "A" {
			t.Fatalf("decision = %+v", d)
		}
	})
}

type r116crcoreHidden struct {
	p  *int
	m  map[string]any
	i  any
	s  []any
	st struct{ q *int }
}
type r116crcoreEmbedded struct{ r116crcoreHidden }
type r116crcoreEmbeddedPtr struct{ *r116crcoreHidden }

// snapshotPolicyInput has no input it fails on: the recover in it is a guard
// for a panic of the copy, and the copy is reflect reads and Sets of values of
// the same type (no user code, no Interface on an unexported member). This
// pins that for the kinds a caller's input can hold; the mutant that ignores
// the error is allow-listed on that ground (pkg/policy/call.go:...:4).
func TestR116crcoreSnapshotNeverFailsOnKinds(t *testing.T) {
	x := 1
	self := map[string]any{}
	self["self"] = self
	for i, v := range []any{
		r116crcoreHidden{p: &x, st: struct{ q *int }{q: &x}, m: map[string]any{"a": 1}, i: map[string]any{}, s: []any{1}},
		&r116crcoreHidden{i: &r116crcoreHidden{}},
		r116crcoreEmbedded{r116crcoreHidden{m: map[string]any{"a": 1}}},
		r116crcoreEmbeddedPtr{&r116crcoreHidden{}},
		[1]r116crcoreHidden{{i: []any{1}}},
		map[string]any{"k": r116crcoreHidden{m: map[string]any{}}},
		make(chan int), func() {}, self, nil,
	} {
		if _, err := snapshotPolicyInput(v); err != nil {
			t.Errorf("case %d: %v", i, err)
		}
	}
}
