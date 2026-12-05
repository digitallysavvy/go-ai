package cycleguard

import (
	"errors"
	"strings"
	"testing"
)

// The depth-cap error names the cap, so a caller that wraps it with %w does
// not read as a cycle.
func TestR106integErrTooDeepNamesTheCap(t *testing.T) {
	if strings.Contains(ErrTooDeep.Error(), "cycle") || !strings.Contains(ErrTooDeep.Error(), "10000") {
		t.Fatalf("ErrTooDeep = %q, want the depth cap named", ErrTooDeep)
	}
	var v interface{} = "leaf"
	for i := 0; i <= MaxDepth; i++ {
		v = map[string]interface{}{"a": v}
	}
	if err := Check(v); !errors.Is(err, ErrTooDeep) {
		t.Fatalf("Check(deep) = %v, want ErrTooDeep", err)
	}
}
