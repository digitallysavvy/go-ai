package opencode

import (
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func confCStacks() []string {
	buf := make([]byte, 1<<20)
	return strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n")
}

// The detector r116v4AbortGoroutineInSelect skips stacks inside
// guard.(*Worker).Do. Two goroutines can have wireTurn.func in their stack:
//   - the abort goroutine parked in its own select (the leak the detector is
//     for): its stack ends in the select, no Worker frame: still caught;
//   - the channel's dispatch goroutine parked in Worker.Do while the caller's
//     Emit is slow (a "chan receive" at a774400df, a select now): not the abort
//     goroutine, skipped.
func TestR120confCDetectorStillSeesTheAbortGoroutine(t *testing.T) {
	g := r116v4NewRig(t)
	inEmit, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	emit := func(p harness.StreamPart) {
		if _, ok := p.(*harness.FinishPart); ok {
			once.Do(func() { close(inEmit); <-release })
		}
	}
	if _, err := g.s.DoPromptTurn(g.ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: emit}); err != nil {
		t.Fatal(err)
	}
	// (1) the turn is wired, the context not cancelled: the abort goroutine waits in its select
	g.poll("the abort goroutine of a live turn to park in its select", r116v4AbortGoroutineInSelect)
	// (2) the dispatch goroutine blocked in Emit (a Worker.Do frame under a wireTurn closure)
	g.frame("finish")
	testwait.Recv(t, inEmit)
	hidden := 0
	for _, gr := range confCStacks() {
		if strings.Contains(gr, "(*session).wireTurn.func") && strings.Contains(gr, "guard.(*Worker).Do") {
			hidden++
			if strings.Contains(gr, "wireTurn.func1()") && !strings.Contains(gr, "bridge.") {
				t.Fatalf("a stack with the abort goroutine's own frame and a Worker frame:\n%s", gr)
			}
		}
	}
	if hidden == 0 {
		t.Fatal("the skip is never exercised: no dispatch goroutine parked in Worker.Do under a wireTurn closure")
	}
	g.cancel()
	g.poll("abort goroutine to decide", func() bool { return !r116v4AbortGoroutineInSelect() })
	close(release)
	g.settleAndCheck("detector", true)
}
