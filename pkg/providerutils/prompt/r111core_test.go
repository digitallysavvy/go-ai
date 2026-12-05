package prompt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func r111coreChain(n int, leaf string) map[string]interface{} {
	var cur interface{} = map[string]interface{}{leaf: 1.0}
	for i := 0; i < n; i++ {
		cur = map[string]interface{}{"c": cur, fmt.Sprintf("s%d", i%3): float64(i)}
	}
	return cur.(map[string]interface{})
}

// The merge of shared acyclic values past the path-set threshold (32 levels)
// is the merge below it: a value shared by two branches is not a cycle.
func TestR111coreMergeSharedValueBeyondSetThreshold(t *testing.T) {
	for _, depth := range []int{5, 31, 32, 33, 64, 500} {
		shared := r111coreChain(depth, "leaf")
		base := map[string]interface{}{"o": map[string]interface{}{"a": shared, "b": shared}}
		over := map[string]interface{}{"o": map[string]interface{}{"a": shared, "b": r111coreChain(depth, "other")}}
		got := mergeProviderOptionsDeep(base, over)
		b := r111coreChain(depth, "other")
		// the "b" branch merges shared with b's chain: both leaves present
		want := map[string]interface{}{"o": map[string]interface{}{"a": shared, "b": mergeProviderOptionsDeep(shared, b)}}
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		if string(g) != string(w) {
			t.Fatalf("depth %d: merge differs", depth)
		}
		if depth >= 32 && !strings.Contains(string(g), `"other"`) {
			t.Fatalf("depth %d: the deep leaf of the override was lost", depth)
		}
	}
}
