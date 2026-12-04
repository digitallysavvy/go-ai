package ai

// Round 119: goGuarded and readStreamNext, exactly-once delivery over fault
// kinds x faulting panic value (a value whose Error / String method panics,
// calls runtime.Goexit, or is fine). done / the result channel is called once,
// carries a non-nil error for any fault and none for a normal return, and no
// goroutine is left.

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r119gValue struct{ mode int }

func (v r119gValue) Error() string {
	switch v.mode {
	case 1:
		panic("r119 nested panic in Error")
	case 2:
		runtime.Goexit()
	}
	return "r119 fine"
}

type r119gStream struct {
	kind  string
	value r119gValue
}

func (s *r119gStream) Next() (*provider.StreamChunk, error) {
	switch s.kind {
	case "panic":
		panic(s.value)
	case "goexit":
		runtime.Goexit()
	}
	return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "t"}, nil
}
func (s *r119gStream) Err() error   { return nil }
func (s *r119gStream) Close() error { return nil }

func TestR119coreGoGuardedAndReadStreamNextExactlyOnce(t *testing.T) {
	cells := 0
	for _, kind := range []string{"return", "panic", "goexit"} {
		for mode := 0; mode < 3; mode++ {
			if kind != "panic" && mode > 0 {
				continue
			}
			cells += 2
			snap := gosnap.Take()
			var calls atomic.Int32
			got := make(chan error, 4)
			goGuarded("r119", func() {
				switch kind {
				case "panic":
					panic(r119gValue{mode})
				case "goexit":
					runtime.Goexit()
				}
			}, func(err error) { calls.Add(1); got <- err })
			select {
			case err := <-got:
				if (kind == "return") != (err == nil) {
					t.Errorf("goGuarded %s/%d: err = %v", kind, mode, err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("goGuarded %s/%d: done never called", kind, mode)
			}
			ch := make(chan streamNextResult, 4)
			go readStreamNext(&r119gStream{kind: kind, value: r119gValue{mode}}, ch)
			select {
			case r := <-ch:
				if (kind == "return") != (r.err == nil) {
					t.Errorf("readStreamNext %s/%d: err = %v", kind, mode, r.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("readStreamNext %s/%d: nothing sent", kind, mode)
			}
			if left := snap.Wait(5 * time.Second); len(left) > 0 {
				t.Errorf("%s/%d: %d goroutine(s) left:\n%s", kind, mode, len(left), left[0])
			}
			if n := calls.Load(); n != 1 {
				t.Errorf("goGuarded %s/%d: done called %d times", kind, mode, n)
			}
			if len(ch) != 0 || len(got) != 0 {
				t.Errorf("%s/%d: a second delivery is queued", kind, mode)
			}
		}
	}
	t.Logf("%d cells", cells)
}

// Sweep "terminal state published before the fault is recorded": the guarded
// body has its own defer (which publishes a terminal flag) and faults after its
// last real event; done / the result channel still carry an error, never a
// clean outcome.
type r119gDeferStream struct {
	kind      string
	published *atomic.Bool
}

func (s *r119gDeferStream) Next() (*provider.StreamChunk, error) {
	defer s.published.Store(true)
	if s.kind == "panic" {
		panic("r119")
	}
	runtime.Goexit()
	return nil, nil
}
func (s *r119gDeferStream) Err() error   { return nil }
func (s *r119gDeferStream) Close() error { return nil }

func TestR119coreGuardedBodyOwnDefersDoNotMaskTheFault(t *testing.T) {
	for _, kind := range []string{"panic", "goexit"} {
		var published atomic.Bool
		got := make(chan error, 1)
		goGuarded("r119", func() {
			defer published.Store(true)
			if kind == "panic" {
				panic("r119")
			}
			runtime.Goexit()
		}, func(err error) { got <- err })
		if err := <-got; err == nil || !published.Load() {
			t.Errorf("goGuarded %s: err=%v published=%v", kind, err, published.Load())
		}
		var pub2 atomic.Bool
		ch := make(chan streamNextResult, 2)
		go readStreamNext(&r119gDeferStream{kind, &pub2}, ch)
		if r := <-ch; r.err == nil || r.chunk != nil || !pub2.Load() {
			t.Errorf("readStreamNext %s: %+v published=%v", kind, r, pub2.Load())
		}
	}
}
