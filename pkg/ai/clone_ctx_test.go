package ai

import (
	"fmt"
	"math/bits"
	"testing"
)

// naiveCloneJSON is the plain deep copy of a JSON-shaped value, with no cycle
// or depth tracking: the allocations a copy cannot avoid.
func naiveCloneJSON(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := make(map[string]interface{}, len(t))
		for k, e := range t {
			out[k] = naiveCloneJSON(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(t))
		for i, e := range t {
			out[i] = naiveCloneJSON(e)
		}
		return out
	}
	return v
}

// cloneCtxChain is a chain of depth maps, each holding a list with the next
// map and a scalar.
func cloneCtxChain(depth int) map[string]interface{} {
	root := map[string]interface{}{"leaf": "x"}
	for i := 0; i < depth; i++ {
		root = map[string]interface{}{"n": float64(i), "next": []interface{}{root, "s"}}
	}
	return root
}

// TestCloneCycleTrackingCostsNothingPerContainer holds the cycle-preserving
// copies of a value without a cycle to the allocations of a plain deep copy
// plus the walk state: the context, and the two stacks of the path (the
// containers entered, the copies being filled), which grow by doubling, so
// their cost is logarithmic in the depth. Tracking the copies being filled
// must not cost an allocation per container (CI perf gate ai/Clone*: a
// closure and a map entry per container doubled the allocations). The depths
// stay under the path's switch to a set (24 containers), which is
// cycleguard's own cost.
func TestCloneCycleTrackingCostsNothingPerContainer(t *testing.T) {
	for _, depth := range []int{2, 10} {
		chain := cloneCtxChain(depth)
		containers := 2*depth + 1
		walkState := 2 + 2*bits.Len(uint(containers))
		plain := testing.AllocsPerRun(50, func() { naiveCloneJSON(chain) })
		cases := map[string]func(){
			"approval": func() { cloneApprovalJSON(chain) },
			"ui":       func() { cloneUIValue(chain) },
			"chunk":    func() { cloneUIMessageChunk(UIMessageChunk(chain)) },
			"schema":   func() { cloneSchemaMap(chain) },
		}
		for name, f := range cases {
			t.Run(fmt.Sprintf("%s/depth%d", name, depth), func(t *testing.T) {
				got := testing.AllocsPerRun(50, f)
				if got > plain+float64(walkState) {
					t.Fatalf("%s copy of a %d-deep chain: %v allocs, a plain copy takes %v (allowed +%d)", name, depth, got, plain, walkState)
				}
			})
		}
	}
}

// TestCloneCycleBelowTheInlineStack checks that a container met again deeper
// than the context's inline stack of copies being filled is still replaced by
// its own copy.
func TestCloneCycleBelowTheInlineStack(t *testing.T) {
	root := map[string]interface{}{}
	cur := root
	for i := 0; i < 12; i++ {
		next := map[string]interface{}{}
		cur["next"] = []interface{}{next}
		cur = next
	}
	cur["back"] = root
	for name, clone := range map[string]func(interface{}) interface{}{
		"approval": cloneApprovalJSON,
		"ui":       cloneUIValue,
		"schema":   func(v interface{}) interface{} { return cloneSchemaMap(v.(map[string]interface{})) },
	} {
		t.Run(name, func(t *testing.T) {
			out := cloneCtxMap(t, clone(root))
			if fmt.Sprintf("%p", out) == fmt.Sprintf("%p", root) {
				t.Fatal("the copy is the caller's map")
			}
			c := out
			for i := 0; i < 12; i++ {
				c = cloneCtxMap(t, c["next"].([]interface{})[0])
			}
			back := cloneCtxMap(t, c["back"])
			if fmt.Sprintf("%p", back) != fmt.Sprintf("%p", out) {
				t.Fatal("the self-reference points outside the copy's root")
			}
		})
	}
}

// cloneCtxMap is v as a map (the UI copies are UIMessageChunk maps).
func cloneCtxMap(t *testing.T, v interface{}) map[string]interface{} {
	t.Helper()
	switch m := v.(type) {
	case map[string]interface{}:
		return m
	case UIMessageChunk:
		return m
	}
	t.Fatalf("not a map: %T", v)
	return nil
}
