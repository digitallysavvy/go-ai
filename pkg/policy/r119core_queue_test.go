package policy

// Round 119 core: shadowEventQueue after runtime.Goexit in OnDecision. Every
// subset of 8 events that call Goexit (256 patterns) x burst / paced pushing:
// all events are delivered, in push order, none twice.

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR119coreShadowQueueGoexitPatterns(t *testing.T) {
	const n = 8
	cells := 0
	for mask := 0; mask < 1<<n; mask++ {
		for _, paced := range []bool{false, true} {
			cells++
			snap := gosnap.Take()
			var mu sync.Mutex
			var got []int
			delivered := make(chan struct{}, n)
			fn := Shadow(types.ToolApprovalStatusApproved, ShadowOptions{OnDecision: func(e PolicyDecisionEvent) {
				var id int
				_, _ = fmt.Sscanf(e.ToolCall.ToolCallID, "c%d", &id)
				mu.Lock()
				got = append(got, id)
				mu.Unlock()
				delivered <- struct{}{}
				if mask&(1<<id) != 0 {
					runtime.Goexit()
				}
			}})
			for i := 0; i < n; i++ {
				fn(types.ToolApprovalOptions{ToolCall: types.ToolCall{ID: fmt.Sprintf("c%d", i), ToolName: "t", Arguments: map[string]interface{}{}}})
				if paced {
					select {
					case <-delivered:
					case <-time.After(10 * time.Second):
						t.Fatalf("mask %b paced: event %d never delivered", mask, i)
					}
				}
			}
			if !paced {
				for i := 0; i < n; i++ {
					select {
					case <-delivered:
					case <-time.After(10 * time.Second):
						t.Fatalf("mask %b burst: only %d of %d events delivered", mask, i, n)
					}
				}
			}
			mu.Lock()
			for i, id := range got {
				if id != i {
					t.Fatalf("mask %b paced=%v: delivery %d is event %d (order or duplicate): %v", mask, paced, i, id, got)
				}
			}
			if len(got) != n {
				t.Fatalf("mask %b paced=%v: %d deliveries, want %d: %v", mask, paced, len(got), n, got)
			}
			mu.Unlock()
			snap.Settled(t)
		}
	}
	t.Logf("%d cells", cells)
}
