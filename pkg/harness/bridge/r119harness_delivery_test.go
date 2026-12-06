package bridge

import (
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"math/rand"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Model test of Delivery (round 119): a seeded random schedule of ops from N
// goroutines, against the contract:
//   - Emit never overlaps another Emit and is entered at most once per part;
//   - per producer, delivered parts keep their push order;
//   - with no Seal every pushed part is delivered exactly once;
//   - no Emit BEGINS after Seal returned;
//   - a faulting Emit (panic / Goexit) is reported once and the parts behind it
//     are still delivered, in order, exactly once;
//   - a Seal from inside an Emit, or racing pushes, never deadlocks;
//   - no goroutine is left after the final Seal.
type r119hdPart struct {
	producer, seq int
	pushStart     int64
	delivered     int
	entry         int64
	fault         string
	reenterSeal   bool
	reenterPush   bool
}

func TestR119harnessDeliveryModel(t *testing.T) {
	schedules := 10000
	if testing.Short() {
		schedules = 500
	}
	base := runtime.NumGoroutine()
	for seed := 0; seed < schedules; seed++ {
		r119hdSchedule(t, int64(seed))
		if t.Failed() {
			t.Fatalf("seed %d failed", seed)
		}
	}
	for i := 0; i < 5000 && runtime.NumGoroutine() > base; i++ {
		runtime.Gosched()
	}
	if n := runtime.NumGoroutine(); n > base {
		t.Fatalf("goroutines %d -> %d after %d schedules", base, n, schedules)
	}
	t.Logf("r119harness delivery model: %d schedules", schedules)
}

func r119hdSchedule(t *testing.T, seed int64) {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	var tick atomic.Int64
	var faultReports atomic.Int64
	ch := NewChannel(ChannelOptions{OnBridgeError: func(*harness.ErrorPart) { faultReports.Add(1) }})
	d := NewDelivery(ch)
	var lastEnter atomic.Int64
	d.enter = func() { lastEnter.Store(tick.Add(1)); d.markEntered() }

	producers := 1 + rng.Intn(3)
	opsPer := 1 + rng.Intn(5)
	sealWanted := rng.Intn(3) == 0
	sealer := rng.Intn(producers)
	sealAt := rng.Intn(opsPer)

	var mu sync.Mutex
	var parts []*r119hdPart
	var inEmit atomic.Int32
	var overlap atomic.Bool
	var sealReturned atomic.Int64 // tick after the first Seal returned
	var late atomic.Bool          // an Emit began after Seal returned
	var delivered atomic.Int64
	var faulted atomic.Int64

	var emitFor func(p *r119hdPart) harness.EmitFunc
	pushPart := func(p *r119hdPart) {
		p.pushStart = tick.Add(1)
		mu.Lock()
		parts = append(parts, p)
		mu.Unlock()
		d.Part(emitFor(p), &harness.TextDeltaPart{ID: fmt.Sprint(p.producer, ".", p.seq)})
	}
	emitFor = func(p *r119hdPart) harness.EmitFunc {
		return func(harness.StreamPart) {
			if inEmit.Add(1) > 1 {
				overlap.Store(true)
			}
			defer inEmit.Add(-1)
			if s := sealReturned.Load(); s != 0 && lastEnter.Load() > s { // entered the delivery's worker after Seal returned
				late.Store(true)
			}
			mu.Lock()
			p.delivered++
			p.entry = tick.Add(1)
			mu.Unlock()
			delivered.Add(1)
			if p.reenterPush {
				pushPart(&r119hdPart{producer: 100 + p.producer, seq: p.seq})
			}
			if p.reenterSeal {
				d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
				sealReturned.CompareAndSwap(0, tick.Add(1))
			}
			if rng2 := (p.seq + p.producer) % 3; rng2 == 0 {
				runtime.Gosched()
			}
			switch p.fault {
			case "panic":
				faulted.Add(1)
				panic("r119 model")
			case "goexit":
				faulted.Add(1)
				runtime.Goexit()
			}
		}
	}

	// the schedule is drawn before any goroutine starts (rng is not shared)
	type op struct {
		p    *r119hdPart
		seal bool
		step bool
	}
	plan := make([][]op, producers)
	for g := 0; g < producers; g++ {
		for i := 0; i < opsPer; i++ {
			o := op{p: &r119hdPart{producer: g, seq: i}}
			switch rng.Intn(8) {
			case 0:
				o.p.fault = "panic"
			case 1:
				o.p.fault = "goexit"
			case 2:
				o.p.reenterPush = true
			case 3:
				o.p.reenterSeal = sealWanted && rng.Intn(2) == 0
			}
			if sealWanted && g == sealer && i == sealAt {
				o.seal = true
			}
			if rng.Intn(6) == 0 {
				o.step = true
			}
			plan[g] = append(plan[g], o)
		}
	}
	var stepRan atomic.Int64
	var wg sync.WaitGroup
	for g := 0; g < producers; g++ {
		wg.Add(1)
		go func(ops []op) {
			defer wg.Done()
			for _, o := range ops {
				if o.step {
					d.Step(func() { stepRan.Add(1) })
				}
				if o.seal {
					d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
					sealReturned.CompareAndSwap(0, tick.Add(1))
				}
				pushPart(o.p)
				if o.p.seq%2 == 0 {
					runtime.Gosched()
				}
			}
		}(plan[g])
	}
	wg.Wait()
	drained := make(chan struct{})
	d.Step(func() { close(drained) })
	testwait.Recv(t, drained)
	sealedAny := sealReturned.Load() != 0 || d.Sealed()
	d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})

	mu.Lock()
	defer mu.Unlock()
	if overlap.Load() {
		t.Errorf("seed %d: two Emits overlapped", seed)
	}
	if late.Load() {
		t.Errorf("seed %d: an Emit began after Seal returned", seed)
	}
	last := map[int]int{}
	for _, p := range parts {
		if p.delivered > 1 {
			t.Errorf("seed %d: part %d.%d delivered %d times", seed, p.producer, p.seq, p.delivered)
		}
		if p.delivered == 0 && !sealedAny {
			t.Errorf("seed %d: part %d.%d lost (no Seal)", seed, p.producer, p.seq)
		}
	}
	// order per producer: by push order, delivered entries increase
	byProd := map[int][]*r119hdPart{}
	for _, p := range parts {
		byProd[p.producer] = append(byProd[p.producer], p)
	}
	for g, ps := range byProd {
		var prev int64
		for _, p := range sortPartsBySeq(ps) {
			if p.delivered == 1 {
				if p.entry < prev {
					t.Errorf("seed %d: producer %d delivered out of order", seed, g)
				}
				prev = p.entry
				last[g] = p.seq
			}
		}
	}
	if got := faultReports.Load(); got != faulted.Load() {
		t.Errorf("seed %d: %d faults reported, %d happened", seed, got, faulted.Load())
	}
}

func sortPartsBySeq(ps []*r119hdPart) []*r119hdPart {
	out := append([]*r119hdPart(nil), ps...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].pushStart > out[j].pushStart; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}

// Backpressure: a blocked Emit with a second producer pushing 1e5 parts: the
// producer is held at maxQueuedParts (memory is bounded), and everything pushed
// before the release is delivered after it in order.
func TestR119harnessDeliveryBackpressure(t *testing.T) {
	ch := NewChannel(ChannelOptions{})
	d := NewDelivery(ch)
	gate, entered := make(chan struct{}), make(chan struct{})
	go d.Part(func(harness.StreamPart) { close(entered); <-gate }, &harness.TextDeltaPart{})
	testwait.Recv(t, entered)
	var pushed atomic.Int64
	done := make(chan struct{})
	var got []int
	go func() {
		defer close(done)
		for i := 0; i < 100000; i++ {
			i := i
			d.Part(func(harness.StreamPart) { got = append(got, i) }, &harness.TextDeltaPart{})
			pushed.Add(1)
		}
	}()
	for i := 0; i < 2000 && pushed.Load() < maxQueuedParts+1; i++ {
		runtime.Gosched()
	}
	d.mu.Lock()
	queued := len(d.q) - d.head
	d.mu.Unlock()
	if queued > maxQueuedParts {
		t.Fatalf("%d parts queued behind a blocked Emit, bound %d", queued, maxQueuedParts)
	}
	close(gate)
	testwait.Recv(t, done)
	drained := make(chan struct{})
	d.Step(func() { close(drained) })
	testwait.Recv(t, drained)
	if len(got) != 100000 {
		t.Fatalf("delivered %d of 100000", len(got))
	}
	for i, v := range got {
		if v != i {
			t.Fatalf("out of order at %d: %d", i, v)
		}
	}
	d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) {})
}

// An Emit that cancels (Seal) and then waits for Done does not deadlock, and a
// Seal from inside Emit drops the parts already queued behind it.
func TestR119harnessDeliverySealFromInsideEmit(t *testing.T) {
	ch := NewChannel(ChannelOptions{})
	d := NewDelivery(ch)
	done := make(chan struct{})
	var after int
	first := true
	var mu sync.Mutex
	emit := func(harness.StreamPart) {
		mu.Lock()
		f := first
		first = false
		mu.Unlock()
		if f {
			d.Part(func(harness.StreamPart) { after++ }, &harness.TextDeltaPart{}) // queued behind this Emit
			d.Seal(func(bool, func(harness.EmitFunc, harness.StreamPart)) { close(done) })
			testwait.Recv(t, done) // waits for "Done" from inside itself
		}
	}
	d.Part(emit, &harness.TextDeltaPart{})
	d.Step(func() {})
	if after != 0 {
		t.Fatalf("%d parts delivered after the release", after)
	}
}
