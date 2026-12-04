package workflow

// Round 117 core2: RunHarnessAgent (1) with a writer whose context ends: the
// run returns, never reports a finished turn when the writer refused chunks
// (a truncated stream passed off as a complete one), and leaves no goroutine;
// (2) resumed twice from the same state (sequentially and concurrently): the
// state is not changed by a run, both resumes give the same result.

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func r117c2LongScript(n int) func() []harness.StreamPart {
	return func() []harness.StreamPart {
		parts := []harness.StreamPart{&harness.StreamStartPart{}, &harness.TextStartPart{ID: "t1"}}
		for i := 0; i < n; i++ {
			parts = append(parts, &harness.TextDeltaPart{ID: "t1", Delta: fmt.Sprintf("d%d", i)})
		}
		return append(parts,
			&harness.TextEndPart{ID: "t1"},
			&harness.FinishStepPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, Usage: usageParts(1, 1)},
			&harness.FinishPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, TotalUsage: usageParts(1, 1)})
	}
}

func TestR117core2HarnessWriterContextCancel(t *testing.T) {
	const deltas = 40
	total := deltas + 6 // start, start-step, text-start, deltas, text-end, finish-step, finish
	cases := 0
	for _, buf := range []int{0, 1, 4} {
		for _, consumeN := range []int{0, 1, 5, total, -1} { // -1: consumes all
			for _, cancelWhen := range []string{"never", "before", "after-consumer"} {
				for _, destroy := range []bool{false, true} {
					buf, consumeN, cancelWhen, destroy := buf, consumeN, cancelWhen, destroy
					t.Run(fmt.Sprintf("buf%d/consume%d/cancel-%s/destroy%v", buf, consumeN, cancelWhen, destroy), func(t *testing.T) {
						cases++
						stops := consumeN >= 0 && consumeN < total
						if cancelWhen == "never" && stops {
							// the consumer stopped reading and nothing ends the writer's
							// context: the writer waits for a reader by design
							t.Skip("blocks by design: no reader and no context end")
						}
						base := runtime.NumGoroutine()
						a := newFakeHarnessAgent(t, fakeHarnessOptions{script: r117c2LongScript(deltas)})
						wctx, wcancel := context.WithCancel(context.Background())
						defer wcancel()
						ch := make(chan ai.UIMessageChunk, buf)
						w := NewChanHarnessWorkflowWriterContext(wctx, ch)
						if cancelWhen == "before" {
							wcancel()
						}
						received := 0
						consumerDone := make(chan struct{})
						go func() {
							defer close(consumerDone)
							for range ch {
								received++
								if stops && received >= consumeN {
									if cancelWhen == "after-consumer" {
										wcancel() // the consumer went away: it ends the writer's context
									}
									return // stops reading
								}
							}
						}()
						if consumeN == 0 && cancelWhen == "after-consumer" {
							go func() { time.Sleep(20 * time.Millisecond); wcancel() }()
						}
						state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
						type runRes struct {
							next HarnessWorkflowState
							err  error
						}
						resCh := make(chan runRes, 1)
						go func() {
							n, e := RunHarnessAgent(context.Background(), RunHarnessAgentOptions{Agent: a, State: state, Writable: w, DestroyOnFinish: destroy})
							resCh <- runRes{n, e}
						}()
						var rr runRes
						select {
						case rr = <-resCh:
						case <-time.After(30 * time.Second):
							wcancel()
							_ = w.Close()
							t.Fatalf("RunHarnessAgent did not return")
						}
						next, err := rr.next, rr.err
						_ = w.Close()
						<-consumerDone
						complete := received >= total
						if err == nil && next.Status == HarnessWorkflowStatusFinished && !complete && consumeN != 0 {
							// the writer refused chunks (its context ended or the consumer stopped):
							// a finished turn here is a truncated stream reported as complete
							if cancelWhen != "never" {
								t.Errorf("finished with %d of %d chunks delivered after the writer context ended", received, total)
							}
						}
						// no goroutine of this run is left
						deadline := time.Now().Add(10 * time.Second)
						for runtime.NumGoroutine() > base+3 && time.Now().Before(deadline) {
							time.Sleep(20 * time.Millisecond)
						}
						if n := runtime.NumGoroutine(); n > base+3 {
							buf := make([]byte, 1<<16)
							buf = buf[:runtime.Stack(buf, true)]
							if strings.Contains(string(buf), "go-ai/pkg/workflow") || strings.Contains(string(buf), "go-ai/pkg/ai") {
								t.Errorf("goroutines left: %d -> %d\n%s", base, n, buf[:min(len(buf), 3000)])
							}
						}
					})
				}
			}
		}
	}
}

func r117c2StateJSON(t *testing.T, s HarnessWorkflowState) string {
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func r117c2Suspended(t *testing.T) HarnessWorkflowState {
	suspendReached := make(chan struct{})
	blockUntil := make(chan struct{})
	first := newFakeHarnessAgent(t, fakeHarnessOptions{
		script: func() []harness.StreamPart {
			return []harness.StreamPart{
				&harness.StreamStartPart{},
				&harness.TextStartPart{ID: "t1"},
				&harness.TextDeltaPart{ID: "t1", Delta: "first"},
				&harness.ReasoningStartPart{ID: "r1"},
				&harness.ReasoningDeltaPart{ID: "r1", Delta: "think"},
			}
		},
		promptDone: func() <-chan struct{} { return blockUntil },
		doSuspendTurn: func(context.Context) (*harness.ContinueTurnState, error) {
			close(suspendReached)
			close(blockUntil)
			return harness.NewContinueTurnState("fake", map[string]any{"tag": "suspended"})
		},
	})
	state := CreateHarnessWorkflowState(HarnessWorkflowInput{Prompt: harness.TextPrompt("hi"), SessionID: "ses_1"})
	s, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{Agent: first, State: state, TimeSliceSeconds: 0.05, Writable: &collectingWriter{}})
	if err != nil || s.Status != HarnessWorkflowStatusReadyForNextStep {
		t.Fatalf("first slice: %v %v", err, s.Status)
	}
	return s
}

func r117c2Continue(t *testing.T, from HarnessWorkflowState) (HarnessWorkflowState, string, error) {
	second := newFakeHarnessAgent(t, fakeHarnessOptions{
		continueScript: func() []harness.StreamPart {
			return []harness.StreamPart{
				&harness.StreamStartPart{},
				&harness.TextDeltaPart{ID: "t1", Delta: " second"},
				&harness.TextEndPart{ID: "t1"},
				&harness.ReasoningDeltaPart{ID: "r1", Delta: " more"},
				&harness.ReasoningEndPart{ID: "r1"},
				&harness.FinishStepPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, Usage: usageParts(120, 30)},
				&harness.FinishPart{FinishReason: harness.FinishReason{Unified: harness.FinishReasonStop}, TotalUsage: usageParts(120, 30)},
			}
		},
	})
	w := &collectingWriter{}
	next, err := RunHarnessAgentTimeSlice(context.Background(), RunHarnessAgentTimeSliceOptions{Agent: second, State: from, Writable: w})
	return next, strings.Join(w.types(), ","), err
}

func TestR117core2HarnessDoubleResume(t *testing.T) {
	first := r117c2Suspended(t)
	before := r117c2StateJSON(t, first)
	// sequential: the same state resumed twice gives the same result and is not changed
	a, ta, errA := r117c2Continue(t, first)
	if got := r117c2StateJSON(t, first); got != before {
		t.Fatalf("the state was changed by a resume:\nbefore %s\nafter  %s", before, got)
	}
	b, tb, errB := r117c2Continue(t, first)
	if errA != nil || errB != nil {
		t.Fatalf("resume errors: %v / %v", errA, errB)
	}
	if r117c2StateJSON(t, a) != r117c2StateJSON(t, b) || ta != tb {
		t.Fatalf("two resumes of the same state differ:\n%s\n%s\n%s\n%s", r117c2StateJSON(t, a), r117c2StateJSON(t, b), ta, tb)
	}
	// concurrent: under -race a shared map in the state would be reported
	var wg sync.WaitGroup
	results := make([]string, 6)
	for i := range results {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, types, err := r117c2Continue(t, first)
			if err != nil {
				results[i] = "error: " + err.Error()
				return
			}
			results[i] = r117c2StateJSON(t, n) + "|" + types
		}()
	}
	wg.Wait()
	for i := 1; i < len(results); i++ {
		if results[i] != results[0] {
			t.Errorf("concurrent resume %d differs:\n%s\n%s", i, results[0], results[i])
		}
	}
	if got := r117c2StateJSON(t, first); got != before {
		t.Fatalf("the state was changed by concurrent resumes")
	}
}
