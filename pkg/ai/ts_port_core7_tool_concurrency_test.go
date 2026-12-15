package ai

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the tool-call-concurrency.test.ts mapWithConcurrency cases. Go
// runs the mapping inside executeToolsLimited (the TS mapWithConcurrency
// applied to tool execution), so each item is a tool call and "started" /
// "ended" are recorded by the tool's Execute.

type tsp7Conc struct {
	mu       sync.Mutex
	events   []string
	releases []chan struct{}
}

func newTSP7Conc(n int) *tsp7Conc {
	c := &tsp7Conc{}
	for i := 0; i < n; i++ {
		c.releases = append(c.releases, make(chan struct{}))
	}
	return c
}

func (c *tsp7Conc) snapshot() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.events...)
}

func (c *tsp7Conc) tool(ctx0 context.Context) []types.Tool {
	return []types.Tool{{
		Name:       "t",
		Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			item := int(in["item"].(float64))
			c.mu.Lock()
			c.events = append(c.events, string(rune('0'+item))+":start")
			c.mu.Unlock()
			<-c.releases[item]
			c.mu.Lock()
			c.events = append(c.events, string(rune('0'+item))+":end")
			c.mu.Unlock()
			return item, nil
		},
	}}
}

func tsp7ConcCalls() []types.ToolCall {
	var calls []types.ToolCall
	for i := 0; i < 3; i++ {
		calls = append(calls, types.ToolCall{ID: string(rune('a' + i)), ToolName: "t", Arguments: map[string]interface{}{"item": float64(i)}})
	}
	return calls
}

func (c *tsp7Conc) waitFor(t *testing.T, want []string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if reflect.DeepEqual(c.snapshot(), want) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("events = %v, want %v", c.snapshot(), want)
}

// startedOnly reports the order of ":start" events, ignoring ends.
func (c *tsp7Conc) waitStarted(t *testing.T, want []string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var got []string
		for _, e := range c.snapshot() {
			if len(e) > 6 && e[2:] == "start" {
				got = append(got, e[:1])
			}
		}
		if reflect.DeepEqual(got, want) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("events = %v, want starts %v", c.snapshot(), want)
}

func (c *tsp7Conc) run(ctx context.Context, limit int) chan struct {
	results []types.ToolResult
	err     error
} {
	ch := make(chan struct {
		results []types.ToolResult
		err     error
	}, 1)
	go func() {
		var usage types.Usage
		res, err := executeToolsLimited(ctx, tsp7ConcCalls(), c.tool(ctx), nil, nil, nil, &usage, toolCallEventCallbacks{toolExecutionMs: map[string]int64{}}, limit)
		ch <- struct {
			results []types.ToolResult
			err     error
		}{res, err}
	}()
	return ch
}

func tsp7ResultOutputs(t *testing.T, res []types.ToolResult) []interface{} {
	t.Helper()
	var out []interface{}
	for _, r := range res {
		out = append(out, r.Result)
	}
	return out
}

func TestTSPortCore7_MapWithConcurrency(t *testing.T) {
	// TS: packages/ai/src/generate-text/tool-call-concurrency.test.ts :: mapWithConcurrency > should execute all items concurrently by default
	t.Run("default concurrent", func(t *testing.T) {
		c := newTSP7Conc(3)
		done := c.run(context.Background(), 0)
		c.waitStarted(t, []string{"0", "1", "2"})
		for _, r := range c.releases {
			close(r)
		}
		out := <-done
		if out.err != nil || !reflect.DeepEqual(tsp7ResultOutputs(t, out.results), []interface{}{0, 1, 2}) {
			t.Fatalf("results = %v, err = %v", tsp7ResultOutputs(t, out.results), out.err)
		}
	})

	// TS: packages/ai/src/generate-text/tool-call-concurrency.test.ts :: mapWithConcurrency > should execute items sequentially in input order with concurrency 1
	t.Run("concurrency 1 is sequential", func(t *testing.T) {
		c := newTSP7Conc(3)
		done := c.run(context.Background(), 1)
		c.waitFor(t, []string{"0:start"})
		close(c.releases[0])
		c.waitFor(t, []string{"0:start", "0:end", "1:start"})
		close(c.releases[1])
		c.waitFor(t, []string{"0:start", "0:end", "1:start", "1:end", "2:start"})
		close(c.releases[2])
		out := <-done
		if out.err != nil || !reflect.DeepEqual(tsp7ResultOutputs(t, out.results), []interface{}{0, 1, 2}) {
			t.Fatalf("results = %v, err = %v", tsp7ResultOutputs(t, out.results), out.err)
		}
	})

	// TS: packages/ai/src/generate-text/tool-call-concurrency.test.ts :: mapWithConcurrency > should limit concurrent executions and preserve result order
	t.Run("limit 2 keeps result order", func(t *testing.T) {
		c := newTSP7Conc(3)
		done := c.run(context.Background(), 2)
		c.waitStarted(t, []string{"0", "1"})
		close(c.releases[1])
		c.waitStarted(t, []string{"0", "1", "2"})
		close(c.releases[2])
		close(c.releases[0])
		out := <-done
		if out.err != nil || !reflect.DeepEqual(tsp7ResultOutputs(t, out.results), []interface{}{0, 1, 2}) {
			t.Fatalf("results = %v, err = %v", tsp7ResultOutputs(t, out.results), out.err)
		}
	})

	// TS: packages/ai/src/generate-text/tool-call-concurrency.test.ts :: mapWithConcurrency > should not start queued items after abort
	t.Run("abort stops queued items", func(t *testing.T) {
		c := newTSP7Conc(3)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := c.run(ctx, 1)
		c.waitStarted(t, []string{"0"})
		cancel()
		close(c.releases[0])
		out := <-done
		if !errors.Is(out.err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled (TS rejects with the signal reason)", out.err)
		}
		for _, e := range c.snapshot() {
			if e == "1:start" || e == "2:start" {
				t.Fatalf("events = %v, queued items must not start", c.snapshot())
			}
		}
	})
}

// TS: packages/ai/src/generate-text/tool-call-concurrency.test.ts :: prepareToolCallConcurrency > should accept concurrency %s
func TestTSPortCore7_PrepareToolCallConcurrencyAccepts(t *testing.T) {
	one, two := 1, 2
	for name, tc := range map[string]struct {
		in   *int
		want int
	}{"undefined": {nil, 0}, "1": {&one, 1}, "2": {&two, 2}} {
		t.Run(name, func(t *testing.T) {
			got, err := prepareToolCallConcurrency(tc.in)
			if err != nil || got != tc.want {
				t.Fatalf("got %d, %v; want %d (0 = unset)", got, err, tc.want)
			}
		})
	}
}
