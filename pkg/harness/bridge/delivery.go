package bridge

import (
	"sync"
	"sync/atomic"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// Delivery is one turn's ordered hand-off to the caller's Emit (round 119).
//
// Contract:
//   - parts reach Emit one at a time, in the order they were handed to Part;
//   - Seal (the turn's release / settle: closing Done) takes effect at once: it
//     never waits for an Emit to return, so an Emit that cancels the turn and
//     then waits for Done is not deadlocked (as at a774400df), but it does wait
//     until an Emit that was already chosen has ENTERED the caller's function,
//     so no part begins after Seal returned (the r117 gap: a part checked, then
//     the release, then the Emit);
//   - after Seal, parts not yet started are dropped and Part drops at once; an
//     Emit already running finishes (it may overlap Seal's function, never
//     another Emit);
//   - the release is the caller's (SDK-run) Seal function; it learns whether an
//     Emit was in flight (idle=false): then the open block cannot be closed in
//     order, and it must not emit.
//
// No lock is held while the caller's Emit runs. Whoever finds the queue idle
// drains it; a push made while another goroutine drains (a release from the
// abort watcher, a part pushed from inside an Emit) queues and returns, and the
// drainer delivers it in order after the Emit in flight returns. Part waits
// while more than maxQueuedParts parts are queued (backpressure: at a774400df
// the producer was throttled by Emit; an Emit that pushes that many parts from
// inside itself would wait for itself).
//
// The caller's Emit runs on one worker goroutine of the delivery's own (not a
// goroutine per part): a panic of Emit is recovered there; a runtime.Goexit
// (t.Fatal in a test callback) ends that goroutine only and a fresh worker
// takes over. Both are reported through the channel's error route and the
// parts queued behind the faulting one are still delivered, in order, once.
type Delivery struct {
	ch     *Channel
	before func(harness.StreamPart)

	mu       sync.Mutex
	cond     *sync.Cond
	q        []deliveryItem
	head     int
	running  bool
	sealed   bool
	emitting bool          // an Emit is chosen / running
	entered  bool          // ... and has entered the caller's function
	w        *guard.Worker // the Emit worker; nil while idle (a later part makes a new one)
	enter    func()
	report   func(*guard.Fault)
	free     atomic.Pointer[emitSlot] // one finished slot kept for the next call
}

// maxQueuedParts bounds the parts waiting behind a slow Emit.
const maxQueuedParts = 4096

type deliveryItem struct {
	emit harness.EmitFunc
	part harness.StreamPart
	fn   func()
}

// NewDelivery returns a delivery whose faults of Emit are routed through ch.
func NewDelivery(ch *Channel) *Delivery { return NewDeliveryWithBefore(ch, nil) }

// NewDeliveryWithBefore is NewDelivery with a bookkeeping function the drainer
// runs right before each part is delivered (never for a dropped part); it is an
// SDK function, not a caller's.
func NewDeliveryWithBefore(ch *Channel, before func(harness.StreamPart)) *Delivery {
	d := &Delivery{ch: ch, before: before}
	d.cond = sync.NewCond(&d.mu)
	d.enter = d.markEntered
	d.report = func(f *guard.Fault) { ch.reportFault(faultErr("the Emit callback", f)) }
	return d
}

func (d *Delivery) markEntered() {
	d.mu.Lock()
	d.entered = true
	d.cond.Broadcast()
	d.mu.Unlock()
}

// Part queues one part for emit, delivering it (and anything queued before it)
// unless another goroutine is already draining.
func (d *Delivery) Part(emit harness.EmitFunc, part harness.StreamPart) {
	if emit == nil {
		return
	}
	d.mu.Lock()
	for !d.sealed && len(d.q)-d.head >= maxQueuedParts {
		d.cond.Wait()
	}
	if d.sealed {
		d.mu.Unlock()
		return
	}
	d.pushLocked(deliveryItem{emit: emit, part: part})
}

// Step queues fn to run in order with the parts, on the draining goroutine,
// never while an Emit of that goroutine is in flight, and even after Seal.
func (d *Delivery) Step(fn func()) {
	d.mu.Lock()
	d.pushLocked(deliveryItem{fn: fn})
}

// Emit hands part to emit from inside a step (a bookkeeping step that closes a
// block): dropped once sealed.
func (d *Delivery) Emit(emit harness.EmitFunc, part harness.StreamPart) {
	if emit == nil {
		return
	}
	d.mu.Lock()
	if d.sealed {
		d.mu.Unlock()
		return
	}
	d.emitting, d.entered = true, false
	d.mu.Unlock()
	d.callEmit(emit, part)
	d.mu.Lock()
	d.emitting = false
	d.cond.Broadcast()
	d.mu.Unlock()
}

// Sealed reports whether the release has happened.
func (d *Delivery) Sealed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sealed
}

// Seal releases the turn: no part begins after it returns, fn runs at once (on
// this goroutine) and is told whether an Emit was in flight. fn may call
// the send function when idle. fn runs on every call (a release, then a settle).
func (d *Delivery) Seal(fn func(idle bool, sealEmit func(harness.EmitFunc, harness.StreamPart))) {
	d.mu.Lock()
	d.sealed = true
	for d.emitting && !d.entered { // every Seal returns only once no Emit can still begin
		d.cond.Wait()
	}
	idle := !d.emitting
	d.cond.Broadcast() // parts waiting for room are dropped now
	d.mu.Unlock()
	fn(idle, func(emit harness.EmitFunc, part harness.StreamPart) {
		if idle && emit != nil {
			d.callEmit(emit, part)
		}
	})
	d.mu.Lock()
	if !d.emitting && !d.running {
		d.stopWorkerLocked()
	}
	d.mu.Unlock()
}

// Retire stops the delivery's worker after the parts queued so far were
// delivered, without sealing it (a later part starts a worker again). For a
// control that settles without waiting for an Emit in flight (opencode).
func (d *Delivery) Retire() {
	d.mu.Lock()
	d.pushLocked(deliveryItem{fn: func() {
		d.mu.Lock()
		d.stopWorkerLocked()
		d.mu.Unlock()
	}})
}

// pushLocked appends it (d.mu held) and drains unless someone else does; it
// returns with d.mu released.
func (d *Delivery) pushLocked(it deliveryItem) {
	d.q = append(d.q, it)
	if d.running {
		d.mu.Unlock()
		return
	}
	d.running = true
	d.mu.Unlock()
	d.drain()
}

func (d *Delivery) drain() {
	clean := false
	defer func() {
		if !clean { // a step ended this goroutine (panic / Goexit): the next push drains the rest
			d.mu.Lock()
			d.running = false
			d.mu.Unlock()
		}
	}()
	for {
		d.mu.Lock()
		if d.head == len(d.q) {
			d.q, d.head = d.q[:0], 0
			d.running = false
			if d.sealed && !d.emitting {
				d.stopWorkerLocked()
			}
			d.mu.Unlock()
			clean = true
			return
		}
		it := d.q[d.head]
		d.q[d.head] = deliveryItem{}
		d.head++
		d.cond.Broadcast() // room for a waiting Part
		if it.fn != nil {
			d.mu.Unlock()
			it.fn()
			continue
		}
		if d.sealed { // released: the part is dropped
			d.mu.Unlock()
			continue
		}
		d.emitting, d.entered = true, false
		d.mu.Unlock()
		if d.before != nil {
			d.before(it.part)
		}
		d.callEmit(it.emit, it.part)
		d.mu.Lock()
		d.emitting = false
		d.cond.Broadcast()
		d.mu.Unlock()
	}
}

// emitSlot is one hand-off of a part to the worker: the part, its emit and the
// method value the worker runs, made once and reused (the delivery hands parts
// one at a time, but a Seal on another goroutine may make an idle emit while
// the drainer emits, so a slot is taken per call, never shared).
type emitSlot struct {
	d    *Delivery
	run  func() // s.runEmit, made once
	emit harness.EmitFunc
	part harness.StreamPart
}

// runEmit is the function the worker runs: the enter marker, then the caller's
// Emit. A fault is reported by the worker's report function (the channel's error
// route) exactly once; Do returns it too and nothing more is done with it.
func (s *emitSlot) runEmit() {
	emit, part := s.emit, s.part
	s.emit, s.part = nil, nil
	s.d.enter()
	emit(part)
}

func (d *Delivery) callEmit(emit harness.EmitFunc, part harness.StreamPart) {
	for {
		d.mu.Lock()
		if d.w == nil {
			d.w = guard.NewWorker("the Emit callback", d.report)
		}
		w := d.w
		d.mu.Unlock()
		// A slot is taken per call, never shared (a Seal on another goroutine may
		// make an idle emit while the drainer emits); one finished slot is kept
		// for the next call, so the steady state allocates nothing.
		s := d.free.Swap(nil)
		if s == nil {
			s = &emitSlot{d: d}
			s.run = s.runEmit
		}
		s.emit, s.part = emit, part
		f := w.Do(s.run)
		s.emit, s.part = nil, nil
		d.free.Store(s)
		if f != nil && f.Kind == guard.Canceled && f.Err == guard.ErrStopped {
			// The worker was stopped between taking it and the hand-off (a Seal
			// or Retire on another goroutine ended an idle worker): the part
			// never ran. Deliver it on a fresh worker (the hand-written worker
			// panicked sending on a closed channel here).
			d.mu.Lock()
			if d.w == w {
				d.w = nil
			}
			d.mu.Unlock()
			continue
		}
		return
	}
}

func (d *Delivery) stopWorkerLocked() {
	if d.w != nil {
		// Close never waits for caller code (it may be called with d.mu held);
		// nothing is in flight here (the worker is stopped only when no Emit is
		// chosen), and a late Do on it is a stopped fault that callEmit retries.
		d.w.Close()
		d.w = nil
	}
}
