package workflow

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3: workflowApprovalResumeOptions.startGate /
// startDone. Generated over (tool behaviour of the failing call) x (which call
// fails) x (concurrency limit) x (ctx event): processWorkflowApprovalResume
// returns, no goroutine is left, and with a live ctx and no failure the start
// callbacks fire in call order.
func TestR116SweepLifecycle3ApprovalResumeStartGate(t *testing.T) {
	const n = 5
	ids := []string{"c0", "c1", "c2", "c3", "c4"}
	behaviours := []string{"ok", "error", "panic", "goexit", "start-callback-panics", "hang-until-ctx"}
	ctxEvents := []string{"live", "cancelled-before", "cancelled-in-call-2"}
	before := runtime.NumGoroutine()
	for _, behaviour := range behaviours {
		for failing := 0; failing < n; failing++ {
			if behaviour == "ok" && failing > 0 {
				continue
			}
			for _, limit := range []int{0, 1, 2} {
				for _, ev := range ctxEvents {
					behaviour, failing, limit, ev := behaviour, failing, limit, ev
					name := fmt.Sprintf("%s@%d/limit%d/%s", behaviour, failing, limit, ev)
					t.Run(name, func(t *testing.T) {
						ctx, cancel := context.WithCancel(context.Background())
						defer cancel()
						if ev == "cancelled-before" {
							cancel()
						}
						var mu sync.Mutex
						var startOrder []string
						tool := types.Tool{Name: "slow", ToolApproval: true,
							Execute: func(c context.Context, _ map[string]interface{}, o types.ToolExecutionOptions) (interface{}, error) {
								idx := -1
								for i, id := range ids {
									if id == o.ToolCallID {
										idx = i
									}
								}
								if ev == "cancelled-in-call-2" && idx == 2 {
									cancel()
								}
								if idx == failing {
									switch behaviour {
									case "error":
										return nil, errors.New("tool failed")
									case "panic":
										panic("tool panic")
									case "goexit":
										runtime.Goexit()
									case "hang-until-ctx":
										<-c.Done()
										return nil, c.Err()
									}
								}
								return "ok", nil
							}}
						opts := workflowApprovalResumeOptions{
							messages:            approvedResumeMessages(ids...),
							tools:               []types.Tool{tool},
							toolCallConcurrency: limit,
							onToolStart: func(_ context.Context, e ai.OnToolCallStartEvent) {
								mu.Lock()
								startOrder = append(startOrder, e.ToolCallID)
								mu.Unlock()
								if behaviour == "start-callback-panics" && e.ToolCallID == ids[failing] {
									panic("start callback panic")
								}
							},
						}
						done := make(chan error, 1)
						go func() {
							finished := false
							defer func() {
								if r := recover(); r != nil {
									done <- fmt.Errorf("recovered in the caller: %v", r)
								} else if !finished {
									done <- errors.New("runtime.Goexit reached the caller's goroutine") // sequential run: the tool's Goexit ends the caller, as Go defines
								}
							}()
							_, _, err := processWorkflowApprovalResume(ctx, opts)
							finished = true
							done <- err
						}()
						if behaviour == "hang-until-ctx" && ev != "cancelled-before" {
							time.AfterFunc(200*time.Millisecond, cancel) // the ctx event for the hanging tool
						}
						select {
						case <-done:
						case <-time.After(8 * time.Second):
							buf := make([]byte, 1<<20)
							t.Fatalf("processWorkflowApprovalResume blocked\n%s", buf[:runtime.Stack(buf, true)])
						}
						if ev == "live" && (behaviour == "ok" || behaviour == "start-callback-panics") {
							mu.Lock()
							defer mu.Unlock()
							// call order; a failing call may stop the later ones from starting (prefix)
							if !strings.HasPrefix(strings.Join(ids, ",")+",", strings.Join(startOrder, ",")+",") {
								t.Fatalf("start callbacks fired in order %v, want call order", startOrder)
							}
							if behaviour == "ok" && len(startOrder) != n {
								t.Fatalf("start callbacks fired for %v, want all %d", startOrder, n)
							}
						}
					})
				}
			}
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before+2 {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			t.Fatalf("goroutines left: %d -> %d\n%s", before, runtime.NumGoroutine(), buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// ChanHarnessWorkflowWriter (ch): Write after Close, Close twice, a Write
// blocked on a full channel when Close or ctx cancel comes, Write racing Close.
func TestR116SweepLifecycle3ChanWriter(t *testing.T) {
	chunk := ai.UIMessageChunk{"type": "text-delta"}
	within := func(t *testing.T, what string, fn func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); fn() }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s blocked", what)
		}
	}
	t.Run("write-after-close-errors-and-close-twice-is-nil", func(t *testing.T) {
		ch := make(chan ai.UIMessageChunk, 2)
		w := NewChanHarnessWorkflowWriter(ch)
		if err := w.Write(chunk); err != nil {
			t.Fatal(err)
		}
		within(t, "Close", func() {
			for i := 0; i < 3; i++ {
				if err := w.Close(); err != nil {
					t.Errorf("Close #%d: %v", i+1, err)
				}
			}
		})
		var err error
		within(t, "Write after Close", func() { err = w.Write(chunk) })
		if err == nil {
			t.Fatal("Write after Close succeeded")
		}
		if got := <-ch; got["type"] != "text-delta" {
			t.Fatalf("buffered chunk lost: %v", got)
		}
		if _, ok := <-ch; ok {
			t.Fatal("channel not closed")
		}
	})
	t.Run("full-channel-consumer-gone-close-unblocks-the-writer", func(t *testing.T) {
		ch := make(chan ai.UIMessageChunk)
		w := NewChanHarnessWorkflowWriter(ch)
		res := make(chan error, 1)
		go func() { res <- w.Write(chunk) }() // nobody reads: blocked
		time.Sleep(20 * time.Millisecond)     // let it reach the send; Close works either way
		within(t, "Close with a blocked Write", func() { _ = w.Close() })
		select {
		case err := <-res:
			if err == nil {
				t.Fatal("blocked Write returned nil after Close")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Write stayed blocked after Close")
		}
	})
	t.Run("full-channel-ctx-cancel-unblocks-the-writer", func(t *testing.T) {
		ch := make(chan ai.UIMessageChunk)
		ctx, cancel := context.WithCancel(context.Background())
		w := NewChanHarnessWorkflowWriterContext(ctx, ch)
		res := make(chan error, 1)
		go func() { res <- w.Write(chunk) }()
		cancel()
		select {
		case err := <-res:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Write = %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Write ignored the writer's ctx")
		}
		within(t, "Close after cancel", func() { _ = w.Close(); _ = w.Close() })
	})
	t.Run("writers-racing-close", func(t *testing.T) {
		for i := 0; i < 100; i++ {
			ch := make(chan ai.UIMessageChunk, 1)
			w := NewChanHarnessWorkflowWriter(ch)
			stop := make(chan struct{})
			go func() {
				for {
					select {
					case <-ch:
					case <-stop:
						return
					}
				}
			}()
			var wg sync.WaitGroup
			for j := 0; j < 4; j++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for k := 0; k < 20; k++ {
						_ = w.Write(chunk)
					}
				}()
			}
			wg.Add(1)
			go func() { defer wg.Done(); _ = w.Close() }()
			within(t, "writers racing Close", wg.Wait)
			close(stop)
		}
	})
}

// The four small per-run holders (stepCallSettings.set, stepPersistence.set,
// workflowFinalMessages.ok, workflowStepTools.set): mutex-only values with no
// goroutine, waiter or callback under their lock. Cell: nil receivers where the
// code allows them, unset reads fall back, a stored value is copied or replaced
// whole, and concurrent put/get is race free (run with -race).
func TestR116SweepLifecycle3PerRunHolders(t *testing.T) {
	var nilTools *workflowStepTools
	nilTools.put([]types.Tool{{Name: "x"}})
	fb := []types.Tool{{Name: "fb"}}
	if got := nilTools.get(fb); len(got) != 1 || got[0].Name != "fb" {
		t.Fatalf("nil workflowStepTools.get = %v", got)
	}
	var tools workflowStepTools
	if got := tools.get(fb); got[0].Name != "fb" {
		t.Fatal("unset get did not fall back")
	}
	tools.put(nil)
	if got := tools.get(fb); len(got) != 0 {
		t.Fatalf("an explicit empty set must win over the fallback: %v", got)
	}

	var nilPersist *stepPersistence
	in := LanguageModelCallOptions{System: "s"}
	nilPersist.record(in, in)
	if out := nilPersist.apply(in); out.System != "s" {
		t.Fatalf("nil stepPersistence.apply = %+v", out)
	}
	persist := &stepPersistence{}
	if out := persist.apply(in); out.System != "s" {
		t.Fatal("unset apply changed the options")
	}

	var fm workflowFinalMessages
	if _, ok := fm.get(); ok {
		t.Fatal("unset final messages reported ok")
	}
	src := []types.Message{{Role: types.RoleUser}}
	fm.set(src)
	src[0].Role = types.RoleAssistant
	if got, ok := fm.get(); !ok || got[0].Role != types.RoleUser {
		t.Fatalf("final messages not copied: %v %v", got, ok)
	}

	var cs stepCallSettings
	if _, _, set := cs.get(); set {
		t.Fatal("unset call settings reported set")
	}
	retries := 3
	cs.put(map[string]string{"a": "b"}, &retries)
	if h, r, set := cs.get(); !set || h["a"] != "b" || *r != 3 {
		t.Fatal("call settings not stored")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 300; j++ {
				tools.put(fb)
				_ = tools.get(nil)
				persist.record(in, LanguageModelCallOptions{System: fmt.Sprint(i, j)})
				_ = persist.apply(in)
				fm.set(src)
				_, _ = fm.get()
				cs.put(nil, nil)
				_, _, _ = cs.get()
			}
		}(i)
	}
	wg.Wait()
}
