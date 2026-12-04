package bridge

import (
	"runtime"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// Delivery is one turn's ordered hand-off to the caller's Emit (round 119).
//
// Contract: parts reach Emit one at a time, in the order they were handed to
// Part; after Seal's step has run no part reaches Emit; and a Seal step (the
// turn's release / settle: closing Done) runs only after every part handed to
// Part before it has been delivered, so "Done is closed" means "no Emit is
// running and none will". The check "was the turn released" is made at the
// moment a part's turn comes (inside the queue), never before an unlock, so a
// release cannot land between the check and the Emit.
//
// No lock is held while the caller's Emit runs. Whoever finds the queue idle
// drains it; a call made while another goroutine drains (a release from the
// abort watcher, a settle from inside an Emit that called Close) queues its
// step and returns at once, and the drainer runs it in order after the Emit
// in flight returns. So an Emit that calls Cancel, Close or Destroy cannot
// deadlock the turn; an Emit that waits for the control's Done from inside
// itself waits for itself (an Emit must return).
//
// The caller's Emit runs on one worker goroutine of the delivery's own (not a
// goroutine per part): a panic of Emit is recovered there; a runtime.Goexit
// (t.Fatal in a test callback) ends that goroutine only, and a fresh worker
// takes over. Both are reported through the channel's error route. The worker
// stops with Seal (or, if the turn is never sealed, when the delivery is
// collected).
type Delivery struct {
	ch *Channel
	// before, when set, runs for every part at its turn, on the drainer, right
	// before it is delivered (not for a dropped part).
	before func(harness.StreamPart)

	mu      sync.Mutex
	q       []deliveryItem
	head    int
	running bool
	sealed  bool // read and written only by the drainer, in queue order
	w       *emitWorker
	fin     bool // the finalizer is set
}

type deliveryItem struct {
	emit harness.EmitFunc
	part harness.StreamPart
	fn   func()
	seal bool
}

// NewDelivery returns a delivery whose faults of Emit are routed through ch.
func NewDelivery(ch *Channel) *Delivery { return &Delivery{ch: ch} }

// NewDeliveryWithBefore is NewDelivery with a bookkeeping function the drainer
// runs right before each part is delivered (never for a dropped part); it is an
// SDK function, not a caller's.
func NewDeliveryWithBefore(ch *Channel, before func(harness.StreamPart)) *Delivery {
	return &Delivery{ch: ch, before: before}
}

// Part queues one part for emit, delivering it (and anything queued before it)
// unless another goroutine is already draining.
func (d *Delivery) Part(emit harness.EmitFunc, part harness.StreamPart) {
	if emit == nil {
		return
	}
	d.push(deliveryItem{emit: emit, part: part})
}

// Sealed reports whether the release step has run. Only a step (code the
// drainer runs) may call it: the flag has no other reader.
func (d *Delivery) Sealed() bool { return d.sealed }

// Emit hands part to emit through the worker. It is for a step that does its
// own bookkeeping around the delivery.
func (d *Delivery) Emit(emit harness.EmitFunc, part harness.StreamPart) {
	if emit != nil {
		d.callEmit(emit, part)
	}
}

// Step queues fn to run in order with the parts. It runs on the draining
// goroutine, never while an Emit is in flight, and even after Seal.
func (d *Delivery) Step(fn func()) { d.push(deliveryItem{fn: fn}) }

// Seal queues fn as the turn's release: parts queued after it are dropped and
// fn runs after every earlier part was delivered. Use it for closing Done.
func (d *Delivery) Seal(fn func()) { d.push(deliveryItem{fn: fn, seal: true}) }

// Retire stops the delivery's worker after the parts queued so far were
// delivered, without sealing it (a later part starts a worker again). For a
// control that settles without waiting for an Emit in flight (opencode).
func (d *Delivery) Retire() { d.push(deliveryItem{fn: d.stopWorker}) }

func (d *Delivery) push(it deliveryItem) {
	d.mu.Lock()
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
			d.mu.Unlock()
			clean = true
			return
		}
		it := d.q[d.head]
		d.q[d.head] = deliveryItem{}
		d.head++
		d.mu.Unlock()
		switch {
		case it.seal:
			d.sealed = true
			it.fn()
			d.stopWorker()
		case it.fn != nil:
			it.fn()
		case !d.sealed:
			if d.before != nil {
				d.before(it.part)
			}
			d.callEmit(it.emit, it.part)
		}
	}
}

func (d *Delivery) callEmit(emit harness.EmitFunc, part harness.StreamPart) {
	if d.w == nil {
		d.w = newEmitWorker()
		if !d.fin {
			d.fin = true
			runtime.SetFinalizer(d, func(d *Delivery) { d.stopWorker() })
		}
	}
	if err := d.w.call(emit, part); err != nil {
		d.ch.reportFault(err)
	}
}

func (d *Delivery) stopWorker() {
	if d.w != nil {
		d.w.stop()
		d.w = nil
	}
}

// emitWorker runs the caller's Emit one call at a time on its own goroutine.
type emitWorker struct {
	req  chan emitReq
	resp chan error
}

type emitReq struct {
	emit harness.EmitFunc
	part harness.StreamPart
}

func newEmitWorker() *emitWorker {
	w := &emitWorker{req: make(chan emitReq), resp: make(chan error, 1)}
	go w.loop()
	return w
}

func (w *emitWorker) stop() { close(w.req) }

// call runs one Emit and returns its fault, if any.
func (w *emitWorker) call(emit harness.EmitFunc, part harness.StreamPart) error {
	w.req <- emitReq{emit, part}
	return <-w.resp
}

func (w *emitWorker) loop() {
	for r := range w.req {
		w.one(r)
	}
}

func (w *emitWorker) one(r emitReq) {
	returned := false
	defer func() {
		if returned {
			w.resp <- nil
			return
		}
		p := recover()
		w.resp <- faultError("the Emit callback", p)
		if p == nil { // runtime.Goexit: this goroutine is ending; the next call needs a worker
			go w.loop()
		}
	}()
	r.emit(r.part)
	returned = true
}
