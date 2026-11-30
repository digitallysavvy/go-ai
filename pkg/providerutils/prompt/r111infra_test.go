package prompt

import "testing"

// b76bcba2e: the merge keeps its frame set only from 32 levels on. A path
// shorter than that is scanned and allocates nothing beyond the merged maps
// (74db0c29d built a frame set on every merge; the middleware perfgate failed
// for the realistic shapes, the prompt copy of the code had no pin). The
// baselines are the allocations of the fixed code (2 per level plus 6); the
// unfixed code costs 23 and 67 (the set and its growth). Nothing here names
// mergeSetFrom, so the test compiles against the unfixed code too.
func TestR111infraShallowMergeAllocatesNoFrameSet(t *testing.T) {
	for _, tc := range []struct {
		depth int
		max   float64
	}{{8, 22}, {28, 64}} {
		a, b := r110integChain(tc.depth), r110integChain(tc.depth)
		got := testing.AllocsPerRun(50, func() { _ = mergeProviderOptionsDeepWith(a, b, nil) })
		if got > tc.max {
			t.Errorf("merge of two %d-level chains: %v allocations, baseline %v (a frame set is built on every merge)", tc.depth, got, tc.max)
		}
	}
}
