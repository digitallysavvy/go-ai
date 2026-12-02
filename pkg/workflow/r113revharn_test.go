package workflow

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS workflow-agent-concurrency.test.ts > "WorkflowAgent.stream abort while
// tool calls are being written" > "rejects with the abort and finishes the
// stream": the context is cancelled from inside the only tool of a step with
// toolCallConcurrency 1; the call must end with the cancellation, never hang
// and never report success. (Go has no writable: the stream result carries the
// error; the tool that follows does not run.)
func TestR113revharnAbortInsideToolCall(t *testing.T) {
	for _, mode := range []string{"stream", "generate"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			one := 1
			ran := map[string]int{}
			mk := func(name string) types.Tool {
				return types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"},
					Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
						ran[name]++
						cancel()
						return name, nil
					}}
			}
			a, err := NewWorkflowAgent(WorkflowAgent{Model: &twoToolCallModel{}, Tools: []types.Tool{mk("first"), mk("second")}, ToolCallConcurrency: &one})
			if err != nil {
				t.Fatal(err)
			}
			var runErr error
			if mode == "stream" {
				res, err := a.StreamWithOptions(ctx, WorkflowStreamOptions{Prompt: "go"})
				if err == nil {
					_, err = res.ReadAll()
				}
				runErr = err
			} else {
				_, runErr = a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Prompt: "go"})
			}
			if !errors.Is(runErr, context.Canceled) {
				t.Fatalf("error = %v, want context.Canceled", runErr)
			}
			if ran["second"] != 0 {
				t.Fatalf("the second tool ran after the abort: %v", ran)
			}
		})
	}
}

// r113revharnOverlap measures how many tool calls run at once without relying
// on a sleep to make them overlap: while at most `limit` calls can run, each
// call that enters waits until `limit` calls are inside (a rendezvous, bounded
// by a generous hang net), so the peak is the limit exactly when the limit is
// honoured; a call beyond the limit that gets in is caught by a short hold
// after the rendezvous (a false pass is possible there, a false failure is
// not).
type r113revharnOverlap struct {
	limit   int32
	active  atomic.Int32
	peak    atomic.Int32
	once    sync.Once
	reached chan struct{}
}

func newR113revharnOverlap(limit int) *r113revharnOverlap {
	return &r113revharnOverlap{limit: int32(limit), reached: make(chan struct{})}
}

func (o *r113revharnOverlap) hold(t *testing.T) {
	n := o.active.Add(1)
	for {
		p := o.peak.Load()
		if n <= p || o.peak.CompareAndSwap(p, n) {
			break
		}
	}
	if n >= o.limit {
		o.once.Do(func() { close(o.reached) })
	}
	select {
	case <-o.reached:
	case <-time.After(30 * time.Second):
		t.Error("the tool calls never overlapped up to the limit")
	}
	time.Sleep(20 * time.Millisecond) // negative evidence only: lets a call that exceeds the limit show up
	o.active.Add(-1)
}

// r113revharnFinishOrder makes calls finish in the given order: call i waits
// until the previous one in the list has finished (hang net 30 s).
type r113revharnFinishOrder struct {
	done map[string]chan struct{}
	prev map[string]string
}

func newR113revharnFinishOrder(order ...string) *r113revharnFinishOrder {
	f := &r113revharnFinishOrder{done: map[string]chan struct{}{}, prev: map[string]string{}}
	for i, id := range order {
		f.done[id] = make(chan struct{})
		if i > 0 {
			f.prev[id] = order[i-1]
		}
	}
	return f
}

func (f *r113revharnFinishOrder) finish(t *testing.T, id string) {
	if p, ok := f.prev[id]; ok {
		select {
		case <-f.done[p]:
		case <-time.After(30 * time.Second):
			t.Errorf("call %s waited for %s, which never finished", id, p)
		}
	}
	close(f.done[id])
}
