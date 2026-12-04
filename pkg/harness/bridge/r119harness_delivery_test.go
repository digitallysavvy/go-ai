package bridge

import (
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// The Delivery contract (round 119): parts reach Emit one at a time in order;
// none after the seal step; the seal step runs after every earlier part was
// delivered; pushes made from inside an Emit or from another goroutine while an
// Emit is in flight never block and are drained in order after it returns; a
// fault of Emit (panic, Goexit) neither stops the queue nor sticks it.

type r119hdOp struct {
	kind string // "part", "step", "seal"
	name string
}

func r119hdSeqs(n int) [][]r119hdOp {
	kinds := []string{"part", "step", "seal"}
	var out [][]r119hdOp
	var rec func(cur []r119hdOp)
	rec = func(cur []r119hdOp) {
		if len(cur) == n {
			out = append(out, append([]r119hdOp(nil), cur...))
			return
		}
		for _, k := range kinds {
			rec(append(cur, r119hdOp{k, fmt.Sprintf("%s%d", k, len(cur))}))
		}
	}
	rec(nil)
	return out
}

// model: the log the queue must produce for ops pushed in order after the lead
// part (the Emit that is in flight when they are pushed).
func r119hdModel(ops []r119hdOp) []string {
	log := []string{"lead"}
	sealed := false
	for _, o := range ops {
		switch o.kind {
		case "part":
			if !sealed {
				log = append(log, o.name)
			}
		case "step":
			log = append(log, o.name)
		case "seal":
			sealed = true
			log = append(log, o.name)
		}
	}
	return log
}

func TestR119harnessDeliveryOrderEveryInterleaving(t *testing.T) {
	total := 0
	for _, pushFrom := range []string{"inside-emit", "other-goroutine"} {
		for _, fault := range []string{"none", "panic", "goexit"} {
			for n := 0; n <= 4; n++ {
				for _, ops := range r119hdSeqs(n) {
					total++
					r119hdRun(t, pushFrom, fault, ops)
				}
			}
		}
	}
	t.Logf("r119harness delivery: %d cases", total)
}

func r119hdRun(t *testing.T, pushFrom, fault string, ops []r119hdOp) {
	t.Helper()
	name := fmt.Sprintf("%s/%s/%v", pushFrom, fault, ops)
	var errs []string
	ch := NewChannel(ChannelOptions{OnBridgeError: func(p *harness.ErrorPart) { errs = append(errs, fmt.Sprint(p.Error)) }})
	d := NewDelivery(ch)

	var mu sync.Mutex
	var log []string
	inEmit := 0
	record := func(s string) {
		mu.Lock()
		log = append(log, s)
		mu.Unlock()
	}
	emitFor := func(label string) harness.EmitFunc {
		return func(p harness.StreamPart) {
			mu.Lock()
			inEmit++
			if inEmit > 1 {
				log = append(log, "OVERLAP")
			}
			mu.Unlock()
			defer func() { mu.Lock(); inEmit--; mu.Unlock() }()
			record(label)
		}
	}
	push := func() {
		for _, o := range ops {
			o := o
			switch o.kind {
			case "part":
				d.Part(emitFor(o.name), &harness.TextDeltaPart{})
			case "step":
				d.Step(func() { record(o.name) })
			case "seal":
				d.Seal(func() { record(o.name) })
			}
		}
	}
	gate := make(chan struct{})
	entered := make(chan struct{})
	lead := func(harness.StreamPart) {
		mu.Lock()
		inEmit++
		mu.Unlock()
		defer func() { mu.Lock(); inEmit--; mu.Unlock() }()
		record("lead")
		if pushFrom == "inside-emit" {
			push() // re-entry: must queue and return, not wait for itself
		} else {
			close(entered)
			<-gate
		}
		switch fault {
		case "panic":
			panic("lead")
		case "goexit":
			runtime.Goexit()
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); d.Part(lead, &harness.TextDeltaPart{}) }()
	if pushFrom == "other-goroutine" {
		<-entered
		push() // while the lead Emit is in flight: queues, returns at once
		mu.Lock()
		if len(log) != 1 {
			t.Errorf("%s: a push ran before the in-flight Emit returned: %v", name, log)
		}
		mu.Unlock()
		close(gate)
	}
	<-done
	want := r119hdModel(ops)
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Errorf("%s: log %v, want %v", name, log, want)
	}
	if fault != "none" && len(errs) != 1 {
		t.Errorf("%s: fault reported %d times, want 1: %v", name, len(errs), errs)
	}
	if fault == "none" && len(errs) != 0 {
		t.Errorf("%s: unexpected fault report %v", name, errs)
	}
	// the queue is idle and usable again
	d.mu.Lock()
	idle := !d.running && len(d.q) == 0
	d.mu.Unlock()
	if !idle {
		t.Errorf("%s: queue not idle after the drain", name)
	}
}
