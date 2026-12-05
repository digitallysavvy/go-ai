package mcp

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Round 120 r1 second pass: a regression pin, not a fix. No re-check was
// needed here (and none was added): every round derives its ctx afresh from the
// caller's, so after the handler answered, the next round's ctx is born done
// when the caller's is, and the loop's first check stops the call before the
// request is sent. The test pins that with the window built on purpose.
//
// (construction as in pkg/ai r120r1_approval_test.go): an elicitation handler that waited on the ctx the caller handed to the call and
// answered the moment it ended must not get its answers sent to the server
// (the next request is a side effect of the call), although the round's own
// derived ctx is still live: the caller's ctx, whose AfterFunc is held, is
// done, roundCtx is live.

type r120r1Held struct {
	parent context.Context
	mu     sync.Mutex
	done   chan struct{}
	err    error
	after  []func()
	ended  atomic.Bool
}

func (c *r120r1Held) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *r120r1Held) Done() <-chan struct{}       { return c.done }
func (c *r120r1Held) Value(k any) any             { return c.parent.Value(k) }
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

func TestR120r1ElicitationAnswerChecksTheCallersCtx(t *testing.T) {
	outcomes := []struct {
		name  string
		fault func()
	}{{name: "answer"}}
	for _, pv := range panicvals.All() {
		pv := pv
		outcomes = append(outcomes, struct {
			name  string
			fault func()
		}{"panic-" + pv.Name, func() { panic(pv.V) }})
	}
	for _, o := range outcomes {
		o := o
		t.Run(o.name, func(t *testing.T) {
			c, tr := r85toolsSetup(t, `{"resultType":"input_required","inputRequests":{"confirm":`+r85toolsElicitation+`}}`, r85toolsComplete)
			base := WithRequestOptions(context.Background(), RequestOptions{MaxTotalTimeoutMS: 60_000})
			held := &r120r1Held{parent: base, done: make(chan struct{})}
			defer held.release()
			var roundLive atomic.Int32
			c.OnElicitationRequest(func(ctx context.Context, _ ElicitationRequest) (ElicitResult, error) {
				held.end()
				if ctx.Err() == nil {
					roundLive.Add(1)
				}
				if o.fault != nil {
					o.fault()
				}
				return ElicitResult{Action: "accept", Content: map[string]interface{}{"ok": true}}, nil
			})
			_, err := c.CallTool(held, "deploy", nil)
			if roundLive.Load() == 0 {
				t.Fatal("the round's derived ctx was already done when the caller's ended: the window was not built")
			}
			if err == nil {
				t.Fatal("the call succeeded after the caller's ctx ended")
			}
			if n := len(tr.recorded()); n != 1 {
				t.Fatalf("%d requests were sent, want 1: the answers were sent after the caller's ctx ended (err=%v)", n, err)
			}
		})
	}
}
