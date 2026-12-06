package policy

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 120 confB: the shadow event queue runs on a guard.Go goroutine whose
// done hands the queue to a new goroutine after a runtime.Goexit. Generated:
// N events are queued while the first delivery is held; the delivery of event
// k faults (every fault kind); every event is delivered exactly once, in
// decision order, and the queue still delivers events that come after.
func TestR120confBShadowQueueSurvivesAFaultAtEveryPosition(t *testing.T) {
	faults := []struct {
		name string
		do   func()
	}{{"goexit", runtime.Goexit}, {"panic-string", func() { panic("boom") }}}
	for _, pv := range panicvals.All() {
		pv := pv
		faults = append(faults, struct {
			name string
			do   func()
		}{"panic-" + pv.Name, func() { panic(pv.V) }})
	}
	const n = 6
	cells := 0
	for _, f := range faults {
		f := f
		for k := 0; k < n; k++ {
			k := k
			cells++
			t.Run(fmt.Sprintf("%s/at-%d", f.name, k), func(t *testing.T) {
				t.Parallel()
				gate := make(chan struct{})
				var mu sync.Mutex
				var got []string
				allSeen := make(chan struct{})
				record := func(id string) {
					mu.Lock()
					got = append(got, id)
					if len(got) == n+2 {
						close(allSeen)
					}
					mu.Unlock()
				}
				sh := Shadow(types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
					return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
				}), ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
					id := e.ToolCall.ToolCallID
					if id == "e0" {
						<-gate
					}
					record(id)
					if id == fmt.Sprintf("e%d", k) {
						f.do()
					}
				}})
				call := func(id string) {
					sh(types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: id, ToolName: "t", Arguments: map[string]interface{}{}}})
				}
				for i := 0; i < n; i++ {
					call(fmt.Sprintf("e%d", i))
				}
				close(gate)
				// two more events after the fault: the queue must still deliver
				call("late-a")
				call("late-b")
				select {
				case <-allSeen:
				case <-time.After(60 * time.Second): // failure net only
					mu.Lock()
					defer mu.Unlock()
					t.Fatalf("events lost: delivered %v", got)
				}
				mu.Lock()
				defer mu.Unlock()
				want := []string{}
				for i := 0; i < n; i++ {
					want = append(want, fmt.Sprintf("e%d", i))
				}
				want = append(want, "late-a", "late-b")
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("delivered %v, want %v", got, want)
				}
			})
		}
	}
	t.Logf("cells: %d", cells)
}
