package adversarial

import (
	"fmt"
	"testing"
)

// Shared-DAG ladders: k levels, every level holds the level below twice, so a
// walk that does not remember what it has seen makes 2^k visits to k+1 nodes.
// The CPU bound of the matrix runner cannot tell such a walk from a memoized
// one at the size of the shared-dag-ladder-14 kind (2^14 paths take
// milliseconds), so a walker that has a memo gets a step counter and
// AssertLinearSteps.

// LadderNode is the node of LadderPtr.
type LadderNode struct {
	A, B *LadderNode
	V    int
}

// LadderMap is k levels of map[string]any{"a": below, "b": below}.
func LadderMap(k int) map[string]any {
	m := map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	return m
}

// LadderSlice is k levels of []any{below, below}.
func LadderSlice(k int) []any {
	s := []any{1}
	for i := 0; i < k; i++ {
		s = []any{s, s}
	}
	return s
}

// LadderPtr is k levels of &LadderNode{A: below, B: below}.
func LadderPtr(k int) *LadderNode {
	n := &LadderNode{V: 1}
	for i := 0; i < k; i++ {
		n = &LadderNode{A: n, B: n}
	}
	return n
}

// LadderStruct is k levels of a LadderNode value holding the level below
// through both pointers (a struct at the top, pointers below).
func LadderStruct(k int) LadderNode {
	if k <= 0 {
		return LadderNode{V: 1}
	}
	below := LadderPtr(k - 1)
	return LadderNode{A: below, B: below}
}

// Ladders names every ladder shape; build takes the level count.
var Ladders = []struct {
	Name  string
	Build func(k int) any
}{
	{"map", func(k int) any { return LadderMap(k) }},
	{"slice", func(k int) any { return LadderSlice(k) }},
	{"pointer", func(k int) any { return LadderPtr(k) }},
	{"struct", func(k int) any { return LadderStruct(k) }},
}

// AssertLinearSteps fails unless a walker visits a shared DAG once per node.
// run builds the ladder with the given level count, walks it and returns the
// walker's own step count. cap is about twice the count measured with the
// memo at small levels (so the failure names an absolute number), and the
// count at 2*small levels may be at most twice the count at small levels plus
// a constant: linear growth. Without a memo the count at small levels is
// already 2^small, so the check stops before the larger run starts.
func AssertLinearSteps(t testing.TB, walker, ladder string, small, capAtSmall int, run func(levels int) int) {
	t.Helper()
	a := run(small)
	if a > capAtSmall {
		t.Fatalf("walker %s on %s ladder of %d levels: %d steps, bound %d (2x the count with the memo, %d nodes): the memo that visits a shared value once is missing or ineffective",
			walker, ladder, small, a, capAtSmall, small+1)
	}
	b := run(2 * small)
	t.Logf("%s on %s ladder: %d steps at %d levels, %d at %d levels (bound at %d levels: %d)", walker, ladder, a, small, b, 2*small, small, capAtSmall)
	if limit := 2*a + 8; b > limit {
		t.Fatalf("walker %s on %s ladder: %d steps at %d levels, %d at %d levels (limit %s): growth is not linear, the memo is missing or ineffective",
			walker, ladder, a, small, b, 2*small, fmt.Sprint(limit))
	}
}
