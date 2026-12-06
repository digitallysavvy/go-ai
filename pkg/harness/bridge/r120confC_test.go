package bridge

import (
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

func confCPart(i int) harness.StreamPart {
	return &harness.TextDeltaPart{ID: "t", Delta: fmt.Sprint(i)}
}

func confCSeq(p harness.StreamPart) string { return p.(*harness.TextDeltaPart).Delta }

// Delivery on guard.Worker, generated: fault kind (every panicvals kind, a
// plain panic(nil) and Goexit) x position of the faulting part x re-entry of
// the faulting Emit (none, Part, Retire, Seal) x number of parts. Contract:
// every part reaches Emit exactly once and in order (a faulting Emit counts as
// its one delivery), one fault report per fault, nothing after Seal, no
// goroutine left.
func TestR120confCDeliveryFaultMatrix(t *testing.T) {
	type kind struct {
		name string
		do   func()
	}
	kinds := []kind{{"goexit", func() { runtime.Goexit() }}, {"nil", func() { panic(nil) }}}
	for _, v := range panicvals.All() {
		v := v
		kinds = append(kinds, kind{v.Name, func() { panic(v.V) }})
	}
	cells := 0
	for _, k := range kinds {
		for _, n := range []int{1, 2, 5} {
			for pos := 0; pos < n; pos++ {
				for _, re := range []string{"none", "part", "retire", "seal", "twice"} {
					cells++
					k, n, pos, re := k, n, pos, re
					t.Run(fmt.Sprintf("%s/n%d/p%d/%s", k.name, n, pos, re), func(t *testing.T) {
						snap := gosnap.Take()
						var reports atomic.Int64
						ch := NewChannel(ChannelOptions{OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) }})
						d := NewDelivery(ch)
						var mu sync.Mutex
						var got []string
						extra := 0
						var emit harness.EmitFunc
						emit = func(p harness.StreamPart) {
							s := confCSeq(p)
							mu.Lock()
							got = append(got, s)
							mu.Unlock()
							if s == fmt.Sprint(pos) {
								switch re {
								case "part":
									d.Part(emit, confCPart(100))
									extra = 1
								case "retire":
									d.Retire()
								case "seal":
									d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
								case "twice":
									d.Retire()
									d.Retire()
								}
								k.do()
							}
						}
						for i := 0; i < n; i++ {
							d.Part(emit, confCPart(i))
						}
						d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
						mu.Lock()
						defer mu.Unlock()
						want := n
						if re == "seal" {
							want = pos + 1
						}
						if re == "part" {
							want += extra
						}
						if len(got) != want {
							t.Fatalf("delivered %v, want %d parts", got, want)
						}
						exp := []string{}
						for i := 0; i < n && (re != "seal" || i <= pos); i++ {
							exp = append(exp, fmt.Sprint(i))
							if re == "part" && i == pos {
								exp = append(exp, "100") // queued behind the part that pushed it, ahead of later ones
							}
						}
						if fmt.Sprint(exp) != fmt.Sprint(got) {
							t.Fatalf("delivered %v, want %v", got, exp)
						}
						if reports.Load() != 1 {
							t.Fatalf("%d fault reports, want 1 (%v)", reports.Load(), got)
						}
						snap.Settled(t)
					})
				}
			}
		}
	}
	t.Logf("cells: %d", cells)
}

// Concurrent producers, a Retire spammer (it stops the idle Emit worker under
// the drainer: the part of a stopped worker is retried) and faulting Emits
// (Goexit / panic by seed): nothing is lost or duplicated, each producer's
// parts keep their order, one report per fault, no goroutine left. Without a
// Seal nothing may be dropped.
func TestR120confCDeliveryConcurrentRetire(t *testing.T) {
	const producers, perProducer = 3, 40
	runs := 0
	for seed := 0; seed < 300; seed++ {
		runs++
		snap := gosnap.Take()
		var reports atomic.Int64
		ch := NewChannel(ChannelOptions{OnBridgeError: func(*harness.ErrorPart) { reports.Add(1) }})
		d := NewDelivery(ch)
		var mu sync.Mutex
		seen := map[string]int{}
		last := map[int]int{}
		faults := 0
		var emit harness.EmitFunc = func(p harness.StreamPart) {
			s := confCSeq(p)
			var pr, i int
			_, _ = fmt.Sscanf(s, "%d:%d", &pr, &i)
			mu.Lock()
			seen[s]++
			if i < last[pr] {
				t.Errorf("order: producer %d part %d after %d", pr, i, last[pr])
			}
			last[pr] = i
			h := (seed*31 + pr*7 + i*13) % 11
			if h == 0 {
				faults++
			}
			mu.Unlock()
			switch h {
			case 0:
				runtime.Goexit()
			case 1:
				panic("r120 confC")
			}
		}
		var wg sync.WaitGroup
		stop := make(chan struct{})
		var rwg sync.WaitGroup
		rwg.Add(1)
		go func() {
			defer rwg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					d.Retire()
					runtime.Gosched()
				}
			}
		}()
		for pr := 0; pr < producers; pr++ {
			wg.Add(1)
			go func(pr int) {
				defer wg.Done()
				for i := 0; i < perProducer; i++ {
					d.Part(emit, &harness.TextDeltaPart{ID: "t", Delta: fmt.Sprintf("%d:%d", pr, i)})
				}
			}(pr)
		}
		wg.Wait()
		close(stop)
		rwg.Wait()
		d.Retire() // flushes behind everything queued
		mu.Lock()
		if len(seen) != producers*perProducer {
			t.Fatalf("seed %d: %d distinct parts delivered, want %d", seed, len(seen), producers*perProducer)
		}
		for k, n := range seen {
			if n != 1 {
				t.Fatalf("seed %d: part %s delivered %d times", seed, k, n)
			}
		}
		f := faults
		mu.Unlock()
		panics := 0
		for pr := 0; pr < producers; pr++ {
			for i := 0; i < perProducer; i++ {
				if (seed*31+pr*7+i*13)%11 == 1 {
					panics++
				}
			}
		}
		if int(reports.Load()) != f+panics {
			t.Fatalf("seed %d: %d reports, want %d", seed, reports.Load(), f+panics)
		}
		d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
		snap.Settled(t)
	}
	t.Logf("runs: %d", runs)
}

// An Emit that does not return: the producers pile up to the queue bound and
// wait (bounded: one worker goroutine, no more), Seal returns at once and
// releases every waiting Part, nothing begins after Seal returned, and once
// the Emit returns every goroutine ends.
func TestR120confCDeliveryHungEmitSealIsPrompt(t *testing.T) {
	for run := 0; run < 20; run++ {
		snap := gosnap.Take()
		ch := NewChannel(ChannelOptions{})
		d := NewDelivery(ch)
		entered := make(chan struct{})
		release := make(chan struct{})
		var sealed atomic.Bool
		var lateStart atomic.Int64
		var first atomic.Bool
		emit := func(harness.StreamPart) {
			if first.CompareAndSwap(false, true) {
				close(entered)
				testwait.Recv(t, release)
				return
			}
			if sealed.Load() {
				lateStart.Add(1)
			}
		}
		var wg sync.WaitGroup
		const producers = 4
		for p := 0; p < producers; p++ {
			wg.Add(1)
			go func(p int) {
				defer wg.Done()
				for i := 0; i < maxQueuedParts; i++ { // 4 x bound: most wait for room
					d.Part(emit, confCPart(i))
				}
			}(p)
		}
		testwait.Recv(t, entered)
		// let the queue fill: wait until the delivery holds the bound
		for {
			d.mu.Lock()
			n := len(d.q) - d.head
			d.mu.Unlock()
			if n >= maxQueuedParts {
				break
			}
			runtime.Gosched()
		}
		d.Seal(func(idle bool, _ func(harness.EmitFunc, harness.StreamPart)) {
			if idle {
				t.Error("Seal told the release it was idle during a running Emit")
			}
		})
		sealed.Store(true)
		d.mu.Lock()
		w := d.w
		d.mu.Unlock()
		if w == nil {
			t.Fatal("worker already gone during an in-flight Emit")
		}
		close(release)
		wg.Wait()
		if lateStart.Load() != 0 {
			t.Fatalf("%d parts began after Seal returned", lateStart.Load())
		}
		snap.Settled(t)
	}
}
