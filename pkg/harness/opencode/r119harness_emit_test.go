package opencode

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Round 119: the turn's parts reach the caller's Emit through the delivery
// worker, in order; an Emit that panics or ends its goroutine on one part
// (runtime.Goexit, as t.Fatal does) does not stop the parts after it or the
// turn's end.
func TestR119harnessOpenCodeEmitFaultsKeepOrderAndEnd(t *testing.T) {
	for _, fault := range []string{"none", "panic", "goexit"} {
		for pos := 1; pos <= 3; pos++ {
			t.Run(fmt.Sprintf("%s/at=%d", fault, pos), func(t *testing.T) {
				s, conn := r116newSession(t, nil)
				var mu sync.Mutex
				var got []string
				n := 0
				pc := s.wireTurn(context.Background(), func(p harness.StreamPart) {
					mu.Lock()
					n++
					i := n
					got = append(got, string(p.PartType()))
					mu.Unlock()
					if i == pos {
						switch fault {
						case "panic":
							panic("r119 emit fault")
						case "goexit":
							runtime.Goexit()
						}
					}
				})
				for i := 1; i <= 3; i++ {
					conn.in <- []byte(fmt.Sprintf(`{"type":"text-delta","id":"t","delta":"x","seq":%d}`, i))
				}
				conn.in <- []byte(r116finishFrame)
				select {
				case <-pc.Done():
				case <-time.After(10 * time.Second):
					t.Fatal("the turn did not end")
				}
				mu.Lock()
				want := []string{"text-delta", "text-delta", "text-delta", "finish"}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Errorf("parts %v, want %v", got, want)
				}
				mu.Unlock()
			})
		}
	}
}
