package codemode

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 120 r1 (construction as in pkg/ai r120r1_approval_test.go): the
// bridge's host call asks the caller's approval (a needs-approval function or
// the approval callback) and then runs the tool under its own derived ctx. An
// approval that waited on the ctx the caller handed to the run and answered
// the moment it ended must not let the tool run, although the derived ctx is
// still live: the caller's ctx whose AfterFunc is held is done, toolCtx is
// live.

type r120r1Held struct {
	mu    sync.Mutex
	done  chan struct{}
	err   error
	after []func()
	ended atomic.Bool
}

func newR120r1Held() *r120r1Held { return &r120r1Held{done: make(chan struct{})} }

func (c *r120r1Held) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *r120r1Held) Done() <-chan struct{}       { return c.done }
func (c *r120r1Held) Value(any) any               { return nil }
func (c *r120r1Held) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}
func (c *r120r1Held) AfterFunc(f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.after = append(c.after, f)
	return func() bool { return true }
}
func (c *r120r1Held) end() {
	if !c.ended.CompareAndSwap(false, true) {
		return
	}
	c.mu.Lock()
	c.err = context.Canceled
	c.mu.Unlock()
	close(c.done)
}
func (c *r120r1Held) release() {
	c.end()
	c.mu.Lock()
	fs := c.after
	c.after = nil
	c.mu.Unlock()
	for _, f := range fs {
		f()
	}
}

func TestR120r1ApprovalChecksTheCallersCtx(t *testing.T) {
	type outcome struct {
		name  string
		fault func()
		allow bool
	}
	outcomes := []outcome{{name: "approve", allow: true}, {name: "deny"}}
	for _, pv := range panicvals.All() {
		pv := pv
		outcomes = append(outcomes, outcome{name: "panic-" + pv.Name, fault: func() { panic(pv.V) }})
	}
	for _, entry := range []string{"needsApproval", "approvalCallback"} {
		for _, o := range outcomes {
			entry, o := entry, o
			t.Run(entry+"/"+o.name, func(t *testing.T) {
				held := newR120r1Held()
				defer held.release()
				var ran, derivedLive atomic.Int32
				tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						ran.Add(1)
						return 1, nil
					}}
				var b *toolBridge
				decide := func() {
					held.end()
					if b.toolCtx.Err() == nil {
						derivedLive.Add(1)
					}
					if o.fault != nil {
						o.fault()
					}
				}
				opts := &Options{Approval: &ApprovalOptions{Mode: ApprovalModeCallback, OnApprovalRequired: func(context.Context, ApprovalRequest) (ApprovalDecision, error) {
					decide()
					return ApprovalDecision{Approved: o.allow}, nil
				}}}
				switch entry {
				case "needsApproval":
					// "no approval needed" lets the tool run: the answer "approve"
					tool.NeedsApproval = func(context.Context, map[string]interface{}) bool { decide(); return !o.allow }
				case "approvalCallback":
					tool.NeedsApproval = true
				}
				b = newToolBridge(held, RunInput{Tools: ToolSet{"t": tool}}, opts, resolvedPolicy{}, "outer", nil, nil, nil)
				_, err := b.invoke(1, "t", "{}")
				if derivedLive.Load() == 0 {
					t.Fatal("the bridge's derived ctx was already done when the caller's ended: the window was not built")
				}
				if got := ran.Load(); got != 0 {
					t.Fatalf("the tool ran %d time(s) after the caller's ctx was done (err=%v)", got, err)
				}
				if err == nil {
					t.Fatal("the call did not fail")
				}
				if o.allow {
					var aborted *AbortedError
					if !errors.As(err, &aborted) {
						t.Fatalf("an approved call after the caller's ctx ended gave %v (%T), want the aborted error", err, err)
					}
				}
			})
		}
	}
}
