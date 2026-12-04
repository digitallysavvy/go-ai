package ai

// Round 116 lifecycle sweep 3 (helper P1), part c: ToolSearchState,
// toolCallEventCallbacks start gates and BatchResultsStream.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116sl3Visible(tools []types.Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func TestR116SweepLifecycle3ToolSearchState(t *testing.T) {
	boom := errors.New("rank failed")
	modes := []string{"builtin", "rank-ok", "rank-error", "rank-panic", "rank-unknown", "rank-dups", "rank-ctx", "desc-panic", "over-max"}
	for _, mode := range modes {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			base := gosnap.Take()
			search := ToolSearch(ToolSearchConfig{MaxResults: 1})
			switch mode {
			case "rank-ok":
				search.ToolSearchRank = func(ctx context.Context, q string, c []types.ToolSearchCandidate) ([]string, error) {
					return []string{"weather"}, nil
				}
			case "rank-error":
				search.ToolSearchRank = func(context.Context, string, []types.ToolSearchCandidate) ([]string, error) { return nil, boom }
			case "rank-panic":
				search.ToolSearchRank = func(context.Context, string, []types.ToolSearchCandidate) ([]string, error) { panic("rank blew up") }
			case "rank-unknown":
				search.ToolSearchRank = func(context.Context, string, []types.ToolSearchCandidate) ([]string, error) {
					return []string{"nope", "also-nope"}, nil
				}
			case "rank-dups":
				search.ToolSearchRank = func(context.Context, string, []types.ToolSearchCandidate) ([]string, error) {
					return []string{"weather", "weather", "stocks"}, nil
				}
			case "rank-ctx":
				search.ToolSearchRank = func(ctx context.Context, q string, c []types.ToolSearchCandidate) ([]string, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				}
			case "over-max":
				search.ToolSearchRank = func(context.Context, string, []types.ToolSearchCandidate) ([]string, error) {
					return []string{"stocks", "weather"}, nil
				}
			}
			weather := types.Tool{Name: "weather", Description: "get the weather", DeferLoading: true}
			stocks := types.Tool{Name: "stocks", Description: "get stock prices", DeferLoading: true}
			if mode == "desc-panic" {
				weather.DescriptionFunc = func(context.Context, types.ToolDescriptionOptions) string { panic("description blew up") }
			}
			all := []types.Tool{search, weather, stocks, {Name: "plain"}}
			state, err := NewToolSearchState(all, nil)
			if err != nil {
				t.Fatal(err)
			}
			step1 := state.Apply(all, nil, nil)
			if r116sl3Visible(step1, "weather") || r116sl3Visible(step1, "stocks") || !r116sl3Visible(step1, "plain") {
				t.Fatalf("step 1 tools = %v", step1)
			}
			var exec types.ToolExecutor
			for _, tl := range step1 {
				if tl.Name == search.Name {
					exec = tl.Execute
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type outcome struct {
				out      interface{}
				err      error
				panicked bool
			}
			done := make(chan outcome, 1)
			go func() {
				var o outcome
				defer func() {
					if r := recover(); r != nil {
						o.panicked = true
					}
					done <- o
				}()
				o.out, o.err = exec(ctx, map[string]interface{}{"query": "weather stock"}, types.ToolExecutionOptions{})
			}()
			if mode == "rank-ctx" {
				cancel()
			}
			var o outcome
			select {
			case o = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the search Execute never returned")
			}
			failed := o.err != nil || o.panicked
			step2 := state.Apply(all, nil, nil)
			w, s := r116sl3Visible(step2, "weather"), r116sl3Visible(step2, "stocks")
			switch mode {
			case "rank-error", "rank-panic", "rank-ctx", "desc-panic":
				if !failed {
					t.Fatalf("expected a failure, got %+v", o)
				}
				if w || s {
					t.Errorf("a failed search discovered tools: weather=%v stocks=%v", w, s)
				}
			case "rank-unknown":
				if failed || w || s {
					t.Errorf("unknown names must discover nothing: %+v w=%v s=%v", o, w, s)
				}
			case "builtin", "rank-ok":
				if failed || !w || s {
					t.Errorf("%+v weather=%v stocks=%v", o, w, s)
				}
			case "rank-dups":
				if failed || !w || s { // MaxResults 1: the duplicate does not take the second slot
					t.Errorf("%+v weather=%v stocks=%v", o, w, s)
				}
			case "over-max":
				if failed || w || !s {
					t.Errorf("%+v weather=%v stocks=%v", o, w, s)
				}
			}
			// The state is usable after any exit: a concurrent mix of Apply and
			// a second search finishes (no lock left held by a panic).
			var wg sync.WaitGroup
			for i := 0; i < 4; i++ {
				wg.Add(2)
				go func() { defer wg.Done(); _ = state.Apply(all, nil, nil) }()
				go func() {
					defer wg.Done()
					defer func() { _ = recover() }()
					c, cc := context.WithCancel(context.Background())
					cc()
					_, _ = exec(c, map[string]interface{}{"query": "stock"}, types.ToolExecutionOptions{})
				}()
			}
			r116s2Within(t, "concurrent Apply/Execute", wg.Wait)
			base.Settled(t)
		})
	}
	t.Run("nil-and-no-search-tools", func(t *testing.T) {
		var nilState *ToolSearchState
		in := []types.Tool{{Name: "a"}}
		if out := nilState.Apply(in, nil, nil); len(out) != 1 {
			t.Fatal(out)
		}
		st, err := NewToolSearchState(in, nil)
		if err != nil || len(st.Apply(in, nil, nil)) != 1 || st.Apply(nil, nil, nil) != nil {
			t.Fatal("no search tools: Apply must pass its input through", err)
		}
	})
	t.Run("invalid-state-is-refused-before-any-state-exists", func(t *testing.T) {
		s := ToolSearch()
		s.DeferLoading = true
		if st, err := NewToolSearchState([]types.Tool{s}, nil); err == nil || st != nil {
			t.Fatalf("search tool that defers itself: %v, %v", st, err)
		}
	})
}

// ---- toolCallEventCallbacks: startGate / startDone chain ----

// Every exit of a call must release the next call's start gate: calls run in
// parallel, so a call that exits without firing its start callbacks (no
// Execute, a panic, an error, a cancelled ctx) must not leave a later call
// waiting.
func TestR116SweepLifecycle3ToolStartGate(t *testing.T) {
	kinds := []string{"ok", "no-execute", "error", "panic", "blocks-until-ctx"}
	for _, first := range kinds {
		for _, limit := range []int{0, 1, 2} {
			for _, second := range []string{"ok", "error"} {
				first, limit, second := first, limit, second
				t.Run(fmt.Sprintf("%s/limit%d/%s", first, limit, second), func(t *testing.T) {
					base := gosnap.Take()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					var mu sync.Mutex
					var order []string
					mk := func(name, kind string) types.Tool {
						tl := types.Tool{Name: name, Parameters: map[string]interface{}{"type": "object"}}
						if kind == "no-execute" {
							return tl
						}
						tl.Execute = func(c context.Context, in map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
							switch kind {
							case "error":
								return nil, errors.New(name + " failed")
							case "panic":
								panic(name + " panicked")
							case "blocks-until-ctx":
								<-c.Done()
								return nil, c.Err()
							}
							return "done", nil
						}
						return tl
					}
					tools := []types.Tool{mk("t0", first), mk("t1", second)}
					calls := []types.ToolCall{{ID: "c0", ToolName: "t0", Arguments: map[string]interface{}{}}, {ID: "c1", ToolName: "t1", Arguments: map[string]interface{}{}}}
					cb := toolCallEventCallbacks{
						onStart: func(_ context.Context, e OnToolCallStartEvent) {
							mu.Lock()
							order = append(order, e.ToolName)
							mu.Unlock()
						},
					}
					var usage types.Usage
					type outcome struct {
						err      error
						panicked bool
					}
					done := make(chan outcome, 1)
					go func() {
						var o outcome
						defer func() {
							if r := recover(); r != nil {
								o.panicked = true
							}
							done <- o
						}()
						_, o.err = executeToolsLimited(ctx, calls, tools, nil, nil, nil, &usage, cb, limit)
					}()
					if first == "blocks-until-ctx" {
						// the second call must still have fired its start
						// callbacks while the first one is blocked, unless the
						// limit serialises them
						if limit != 1 {
							deadline := time.Now().Add(10 * time.Second)
							for time.Now().Before(deadline) {
								mu.Lock()
								n := len(order)
								mu.Unlock()
								if n == 2 {
									break
								}
								runtime.Gosched()
							}
						}
						cancel()
					}
					select {
					case <-done:
					case <-time.After(10 * time.Second):
						t.Fatal("executeToolsLimited never returned")
					}
					mu.Lock()
					got := append([]string(nil), order...)
					mu.Unlock()
					// order: start callbacks fire in call order
					for i := 1; i < len(got); i++ {
						if got[i-1] > got[i] {
							t.Errorf("start callbacks out of order: %v", got)
						}
					}
					if first == "blocks-until-ctx" && limit != 1 && len(got) != 2 {
						t.Errorf("the second call never fired its start callbacks while the first blocked: %v", got)
					}
					cancel()
					base.Settled(t)
				})
			}
		}
	}
}

// ---- BatchResultsStream ----

type r116sl3BatchInner struct {
	mu     sync.Mutex
	items  []*provider.BatchV4ItemResult
	errAt  int // return err instead of the item at this index (-1: never)
	err    error
	i      int
	closes int
	block  chan struct{} // when set, Next blocks on it after the items
}

func (s *r116sl3BatchInner) Next() (*provider.BatchV4ItemResult, error) {
	s.mu.Lock()
	i := s.i
	s.i++
	s.mu.Unlock()
	if i == s.errAt {
		return nil, s.err
	}
	if i < len(s.items) {
		return s.items[i], nil
	}
	if s.block != nil {
		<-s.block
	}
	return nil, io.EOF
}
func (s *r116sl3BatchInner) Err() error { return s.err }
func (s *r116sl3BatchInner) Close() error {
	s.mu.Lock()
	s.closes++
	s.mu.Unlock()
	if s.block != nil {
		select {
		case <-s.block:
		default:
			close(s.block)
		}
	}
	return nil
}

func TestR116SweepLifecycle3BatchResultsStream(t *testing.T) {
	item := func(id string) *provider.BatchV4ItemResult {
		return &provider.BatchV4ItemResult{ID: id, Type: provider.BatchRequestTypeText, Status: provider.BatchItemFailed, Error: &provider.BatchError{Message: "x"}}
	}
	boom := errors.New("transport failed")
	t.Run("drain-then-eof-releases-the-timeout-ctx", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		released := make(chan struct{})
		var relOnce sync.Once
		inner := &r116sl3BatchInner{items: []*provider.BatchV4ItemResult{item("a")}, errAt: -1}
		s := &BatchResultsStream{inner: inner, ctx: ctx, cancel: func() { cancel(); relOnce.Do(func() { close(released) }) }}
		if _, err := s.Next(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("Next = %v", err)
		}
		select {
		case <-released:
		default:
			t.Error("the timeout context is still live after the stream reached its end (Close not needed to release it)")
		}
		if _, err := s.Next(); !errors.Is(err, io.EOF) {
			t.Fatalf("Next after EOF = %v", err)
		}
		r116s2Within(t, "Close", func() { _ = s.Close(); _ = s.Close() })
	})
	t.Run("error-is-terminal-and-sticky", func(t *testing.T) {
		inner := &r116sl3BatchInner{items: []*provider.BatchV4ItemResult{item("a"), item("b"), item("c")}, errAt: 1, err: boom}
		s := &BatchResultsStream{inner: inner, ctx: context.Background()}
		if _, err := s.Next(); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Next(); err == nil || errors.Is(err, io.EOF) {
			t.Fatalf("Next = %v, want the error", err)
		}
		for k := 0; k < 2; k++ {
			if it, err := s.Next(); err == nil {
				t.Errorf("Next after a stream error served %+v (the failed item was skipped silently)", it)
			}
		}
		r116s2Within(t, "Close", func() { _ = s.Close(); _ = s.Close() })
	})
	t.Run("item-conversion-failure-is-terminal", func(t *testing.T) {
		bad := &provider.BatchV4ItemResult{ID: "bad", Type: provider.BatchRequestTypeImage, Status: provider.BatchItemSucceeded,
			ImageResult: &types.ImageResult{Image: []byte("x"), MimeType: ""}}
		inner := &r116sl3BatchInner{items: []*provider.BatchV4ItemResult{bad, item("after")}, errAt: -1}
		s := &BatchResultsStream{inner: inner, ctx: context.Background()}
		_, err := s.Next()
		if err != nil {
			if it, err2 := s.Next(); err2 == nil {
				t.Errorf("Next after a conversion error served %+v", it)
			}
		}
		_ = s.Close()
	})
	t.Run("close-releases-a-blocked-next", func(t *testing.T) {
		base := gosnap.Take()
		inner := &r116sl3BatchInner{errAt: -1, block: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		s := &BatchResultsStream{inner: inner, ctx: ctx, cancel: cancel}
		done := make(chan error, 1)
		go func() { _, err := s.Next(); done <- err }()
		r116s2Within(t, "Close", func() { _ = s.Close() })
		select {
		case err := <-done:
			if !errors.Is(err, io.EOF) {
				t.Errorf("Next cut by Close = %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("Close did not release the blocked Next")
		}
		r116s2Within(t, "second Close", func() { _ = s.Close() })
		base.Settled(t)
	})
}
