package jsonexact

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A value that holds one container from many places is walked once, and a
// forbidden key under the shared container is still found.
func TestR116crcoreForbiddenPrototypeShared(t *testing.T) {
	for _, bad := range []bool{false, true} {
		var v any = map[string]any{"leaf": 1}
		if bad {
			v = map[string]any{"__proto__": 1}
		}
		for i := 0; i < 40; i++ {
			v = map[string]any{"a": v, "b": v}
		}
		if got := forbiddenPrototype(v, 0, &cycleguard.Done{}); got != bad {
			t.Errorf("bad=%v: forbiddenPrototype = %v", bad, got)
		}
	}
}
