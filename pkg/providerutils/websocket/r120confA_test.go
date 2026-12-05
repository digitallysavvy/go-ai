package websocket

import (
	"context"
	"sync/atomic"
	"testing"
)

// confA: a cleanup registered while the cleanups run (from a cleanup) or after
// the run ended is not silently dropped: it runs once.
func TestR120confAAtEndRegisteredByACleanupAndAfterTheEnd(t *testing.T) {
	s := NewSession[int](context.Background())
	var nested, late atomic.Int32
	s.Go("run", func() {
		s.AtEnd(func(error) { s.AtEnd(func(error) { nested.Add(1) }) })
	})
	for {
		if _, err := s.Next(); err != nil {
			break
		}
	}
	if nested.Load() != 1 {
		t.Fatalf("a cleanup registered by a cleanup ran %d times, want 1", nested.Load())
	}
	s.AtEnd(func(error) { late.Add(1) })
	if late.Load() != 1 {
		t.Fatalf("a cleanup registered after the end ran %d times, want 1", late.Load())
	}
}
