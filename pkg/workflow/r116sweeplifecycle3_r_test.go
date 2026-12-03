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
			for _, limit := range []int{0, 1, 2, n} {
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
							defer func() {
								if r := recover(); r != nil {
									done <- fmt.Errorf("recovered in the caller: %v", r)
								}
							}()
							_, _, err := processWorkflowApprovalResume(ctx, opts)
							done <- err
						}()
						if behaviour == "hang-until-ctx" && ev == "live" {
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
							if strings.Join(startOrder, ",") != strings.Join(ids, ",") {
								t.Fatalf("start callbacks fired in order %v, want call order", startOrder)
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
