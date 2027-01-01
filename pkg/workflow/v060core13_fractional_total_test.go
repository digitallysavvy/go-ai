package workflow

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > rounds a fractional total timeout up
//
// Ruling 41: TS toDeadlineMs passes Math.ceil(totalMs) to
// AbortSignal.timeout, so 100.5 ms is a 101 ms deadline. Go checks the model
// call's context deadline (virtual time, so exact), for the call's timeout and
// for the agent's.
func TestV060core13WorkflowFractionalTotalRoundsUp(t *testing.T) {
	for _, onAgent := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			total := 100*time.Millisecond + 500*time.Microsecond
			m := &wf2CtxModel{wf2Model: wf2Model{steps: [][]provider.StreamChunk{wf2ToolStep(wf2Call("call-1", "testTool", map[string]interface{}{}))}}}
			agent := WorkflowAgent{Model: m, Tools: wf2Tools("testTool")}
			opts := WorkflowStreamOptions{}
			if onAgent {
				agent.Timeout = &ai.TimeoutConfig{Total: &total}
			} else {
				opts.Timeout = &ai.TimeoutConfig{Total: &total}
			}
			start := time.Now()
			wf2MustRun(t, agent, opts)
			m.mu.Lock()
			defer m.mu.Unlock()
			if len(m.ctxs) == 0 {
				t.Fatal("model not called")
			}
			for i, c := range m.ctxs {
				if d, ok := c.Deadline(); !ok || !d.Equal(start.Add(101*time.Millisecond)) {
					t.Fatalf("agent timeout %v: call %d deadline = start+%v (set %v), want start+101ms", onAgent, i+1, d.Sub(start), ok)
				}
			}
			if total != 100*time.Millisecond+500*time.Microsecond {
				t.Fatalf("caller's timeout changed to %v", total)
			}
		})
	}
}

// A whole-millisecond total is unchanged (differential check).
func TestV060core13WorkflowWholeMillisecondTotalUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		total := 250 * time.Millisecond
		m := &wf2CtxModel{wf2Model: wf2Model{steps: [][]provider.StreamChunk{wf2ToolStep(wf2Call("call-1", "testTool", map[string]interface{}{}))}}}
		start := time.Now()
		wf2MustRun(t, WorkflowAgent{Model: m, Tools: wf2Tools("testTool")}, WorkflowStreamOptions{Timeout: &ai.TimeoutConfig{Total: &total}})
		m.mu.Lock()
		defer m.mu.Unlock()
		for i, c := range m.ctxs {
			if d, ok := c.Deadline(); !ok || !d.Equal(start.Add(total)) {
				t.Fatalf("call %d deadline = start+%v, want start+%v", i+1, d.Sub(start), total)
			}
		}
	})
}
