package cycleguard

import (
	"strings"
	"testing"
)

func r111core2Chain(n int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < n; i++ {
		v = []interface{}{v}
	}
	return v
}

// A value nested past MaxDepth is not a cycle: HasCycle is true for it (do
// not walk), Check says which, and Sprint must not call it circular.
func TestR111core2DeepChainIsNotCircular(t *testing.T) {
	for _, tc := range []struct {
		n        int
		deep     bool
		circular bool
	}{{MaxDepth - 1, false, false}, {MaxDepth + 1, true, false}} {
		v := r111core2Chain(tc.n)
		if got := HasCycle(v); got != tc.deep {
			t.Errorf("n=%d HasCycle=%v want %v", tc.n, got, tc.deep)
		}
		if err := Check(v); (err != nil) != tc.deep {
			t.Errorf("n=%d Check=%v", tc.n, err)
		}
		if s := Sprint(v); strings.Contains(s, "circular") {
			t.Errorf("n=%d Sprint calls an acyclic value circular: %.60s", tc.n, s)
		}
	}
	if s := Sprint(r111core2Chain(MaxDepth + 1)); !strings.Contains(s, "deep") {
		t.Errorf("too-deep Sprint text = %.80s", s)
	}
	self := []interface{}{nil}
	self[0] = self
	if s := Sprint(self); !strings.HasPrefix(s, "[circular") {
		t.Errorf("cyclic Sprint = %q", s)
	}
}
