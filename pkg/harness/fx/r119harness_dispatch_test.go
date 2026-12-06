package fx

import (
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"math/rand"
	"runtime"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Model test of the fx dispatcher (round 119, seeded schedules): parts reach
// the caller's Emit one at a time in queue order; a panic or Goexit of Emit on
// any part loses nothing (the next parts still arrive, in order, once: the
// dispatcher re-spawns); Done closes only after every queued part was handed to
// Emit; the first fault is the turn's emitPanic; no goroutine is left.
func TestR119harnessFxDispatcherModel(t *testing.T) {
	schedules := 3000
	if testing.Short() {
		schedules = 300
	}
	snap := gosnap.Take() // goroutines of this module that THIS test starts (a count of all goroutines flaked on CI: 2 -> 3)
	for seed := int64(0); seed < int64(schedules); seed++ {
		rng := rand.New(rand.NewSource(seed))
		n := rng.Intn(12)
		faults := make([]string, n)
		for i := range faults {
			faults[i] = []string{"", "", "", "panic", "goexit"}[rng.Intn(5)]
		}
		burst := 1 + rng.Intn(4)
		s := &libfxSession{}
		var mu sync.Mutex
		var got []int
		inEmit, overlap := 0, false
		a := &activeTurn{s: s, emitSignal: make(chan struct{}, 1), wake: make(chan struct{}), done: make(chan struct{})}
		a.emitTarget = func(p harness.StreamPart) {
			mu.Lock()
			inEmit++
			if inEmit > 1 {
				overlap = true
			}
			i := int(p.(*harness.TextDeltaPart).Delta[0])
			got = append(got, i)
			mu.Unlock()
			defer func() { mu.Lock(); inEmit--; mu.Unlock() }()
			switch faults[i] {
			case "panic":
				panic("r119")
			case "goexit":
				runtime.Goexit()
			}
		}
		go a.dispatch()
		for i := 0; i < n; i += burst {
			s.mu.Lock()
			for j := i; j < i+burst && j < n; j++ {
				a.emitLocked(&harness.TextDeltaPart{ID: "t", Delta: string(rune(j))})
			}
			s.mu.Unlock()
			a.deliver()
			if rng.Intn(2) == 0 {
				runtime.Gosched()
			}
		}
		s.mu.Lock()
		a.emitClosed = true
		s.mu.Unlock()
		a.deliver()
		testwait.Recv(t, a.done)
		mu.Lock()
		if overlap {
			t.Fatalf("seed %d: overlapping Emits", seed)
		}
		if fmt.Sprint(got) != fmt.Sprint(seqTo(n)) {
			t.Fatalf("seed %d: delivered %v, want 0..%d once in order (faults %v)", seed, got, n-1, faults)
		}
		mu.Unlock()
		want := false
		for _, f := range faults {
			want = want || f != ""
		}
		s.mu.Lock()
		have := a.emitPanic != nil
		delivered := a.delivered
		s.mu.Unlock()
		if have != want || delivered != n {
			t.Fatalf("seed %d: emitPanic=%v want %v, delivered=%d want %d", seed, have, want, delivered, n)
		}
	}
	snap.Settled(t)
	t.Logf("r119harness fx dispatcher model: %d schedules", schedules)
}

func seqTo(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}
