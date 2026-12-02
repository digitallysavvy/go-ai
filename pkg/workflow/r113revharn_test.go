package workflow

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The Appendix A row "WorkflowAgent.stream abort while tool calls are being
// written > rejects with the abort and finishes the stream" is covered by
// TestR114revwfFullStreamAndAgentCallbacks (stream and generate: the error is
// the cause, the second tool does not run) and TestR114revwfAbortWireGolden
// (the UI wire ends with `finish`).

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

// TS model-call-iterator.test.ts > "tool set passed to model steps" > "follows
// the active tools and tools context of each step": step 0 limits the tools to
// weather with a celsius context, step 1 only changes the context (so every
// tool is sent again: an activeTools override does not carry over) and the
// description function sees the new context.
func TestR113revharnToolSetFollowsActiveToolsAndToolsContextOfEachStep(t *testing.T) {
	var mu sync.Mutex
	var seen [][]types.Tool
	call := 0
	m := &testutil.MockLanguageModel{ProviderName: "mock", ModelName: "m", ToolSupport: true}
	m.DoGenerateFunc = func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, append([]types.Tool(nil), o.Tools...))
		call++
		if call == 1 {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: []types.ToolCall{{ID: "call-1", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}}}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}
	weather := types.Tool{
		Name:       "weather",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}},
		DescriptionFunc: func(_ context.Context, o types.ToolDescriptionOptions) string {
			ctx, _ := o.Context.(map[string]interface{})
			return fmt.Sprint("Weather, unit ", ctx["unit"])
		},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "sunny", nil
		},
	}
	search := types.Tool{Name: "search", Description: "Search", Parameters: map[string]interface{}{"type": "object"}}
	a, err := NewWorkflowAgent(WorkflowAgent{Model: m, Tools: []types.Tool{weather, search}, PrepareStep: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		if len(o.PreviousSteps) == 0 {
			o.ActiveTools = []string{"weather"}
			o.ToolsContext = map[string]interface{}{"weather": map[string]interface{}{"unit": "celsius"}}
		} else {
			o.ToolsContext = map[string]interface{}{"weather": map[string]interface{}{"unit": "fahrenheit"}}
		}
		return o, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "go"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 {
		t.Fatalf("model calls = %d, want 2", len(seen))
	}
	names := func(ts []types.Tool) string {
		var n []string
		for _, x := range ts {
			n = append(n, x.Name)
		}
		return strings.Join(n, ",")
	}
	if names(seen[0]) != "weather" || names(seen[1]) != "weather,search" {
		t.Fatalf("tools per step = %q, %q; want weather, then weather,search", names(seen[0]), names(seen[1]))
	}
	if seen[0][0].Description != "Weather, unit celsius" || seen[1][0].Description != "Weather, unit fahrenheit" {
		t.Fatalf("descriptions = %q, %q", seen[0][0].Description, seen[1][0].Description)
	}
}
