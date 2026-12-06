package guard

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// The sequential model of Inspect and the forced interleavings (r121, round 2).
//
// refInspect is the contract (I1 to I5) written as a pure function of the
// scenario, with no code of the package in it. The runner then drives the real
// Inspect into EACH scenario on purpose: the test build of the package can pause
// an isolated call at the points of isoEvent (see trace), so "the result arrives
// while ctx is already done" and "ctx ended while the helper is delivering" are
// reached thousands of times, not by luck. The schedule test counts the branches
// the isolated call took and asserts the counts.

type timing int

const (
	tmNil  timing = iota // nil ctx: waits for read
	tmLive               // a cancelable ctx that does not end before the result
	tmPre                // ctx ended before the call
	tmWon                // ctx ends while read runs: the caller leaves first
	tmBoth               // the result is ready and ctx is done when the caller waits
	tmLost               // ctx ends while the helper is delivering
	tmCount
)

var tmNames = [...]string{"nil", "live", "pre", "won", "both", "lost"}

func (t timing) String() string { return tmNames[t] }

type scenario struct {
	seed   uint64
	errNil bool
	tm     timing
	fault  fk
}

func (s scenario) String() string {
	return fmt.Sprintf("seed %d errNil=%v timing=%v fault=%v", s.seed, s.errNil, s.tm, s.fault)
}

// outcome is what the contract says Inspect does for a scenario.
type outcome struct {
	read      bool // read was called
	value     int  // the value returned (0 with a fault)
	abandoned bool
	fault     fk // the fault Kind returned (fkNone: none)
}

const readValue = 42

// refInspect is the reference model.
func refInspect(s scenario) outcome {
	if s.errNil { // I5
		return outcome{}
	}
	switch s.tm {
	case tmPre: // I3: the read never starts under a ctx that has ended
		return outcome{abandoned: true}
	case tmWon, tmBoth, tmLost: // I3: whatever read does, the caller gets Abandoned and nothing else
		return outcome{read: true, abandoned: true}
	}
	if s.fault != fkNone { // I2
		return outcome{read: true, fault: s.fault}
	}
	return outcome{read: true, value: readValue} // I1
}

// scenarioRun is the live state of the scenario the trace hook serves.
type scenarioRun struct {
	cancel context.CancelFunc
	gate   chan struct{} // read waits for it (won: the test; lost: the caller's await)
	lost   chan struct{} // closed when the caller took the stop branch with a lost CAS
	lostFn func()
	events [8]atomic.Int64
	tm     timing
}

const scenarioWhat = "r121-scenario"

var curScenario atomic.Pointer[scenarioRun]

// scenarioHook is the trace hook of the model test.
func scenarioHook(ev isoEvent, what string, c *isoCall) {
	if what != scenarioWhat {
		return // another test's helper, still running
	}
	sr := curScenario.Load()
	if sr == nil {
		return
	}
	sr.events[ev].Add(1)
	switch ev {
	case evAwait:
		switch sr.tm {
		case tmWon:
			sr.cancel() // read is blocked: only the stop branch is ready
		case tmBoth:
			for len(c.res) == 0 { // the result is ready, then ctx ends: both are ready for the select
				runtime.Gosched()
			}
			sr.cancel()
		case tmLost:
			close(sr.gate) // read may go on, to the hand-off
		}
	case evDeliver:
		if sr.tm == tmLost {
			sr.cancel()
			<-sr.lost // the caller takes the stop branch with the CAS lost, then the helper sends
		}
	case evStopLost:
		if sr.tm == tmLost {
			sr.lostFn()
		}
	}
}

// runScenario drives the real Inspect into scenario s and returns what it did.
func runScenario(s scenario) (out outcome, f *Fault, ctxErrIs bool) {
	sr := &scenarioRun{tm: s.tm, gate: make(chan struct{}), lost: make(chan struct{})}
	closed := false
	sr.lostFn = func() {
		if !closed {
			closed = true
			close(sr.lost)
		}
	}
	var ctx context.Context
	cancel := func() {}
	switch s.tm {
	case tmNil:
	default:
		ctx, cancel = context.WithCancel(context.Background())
	}
	sr.cancel = cancel
	if s.tm == tmPre {
		cancel()
	}
	curScenario.Store(sr)
	defer curScenario.Store(nil)

	var ran atomic.Bool
	end := make(chan struct{})
	read := func(error) int {
		defer close(end)
		ran.Store(true)
		switch s.tm {
		case tmWon:
			<-sr.gate
		case tmLost:
			<-sr.gate
		}
		fire(s.fault)
		return readValue
	}
	var err error
	if !s.errNil {
		err = errBoom
	}
	v, f := Inspect(ctx, scenarioWhat, err, read)
	out.value = v
	switch {
	case f == nil:
	case f.Kind == Abandoned:
		out.abandoned = true
		ctxErrIs = errors.Is(f, context.Canceled)
	default:
		out.fault = s.fault
		if msg := matches(f, s.fault, scenarioWhat); msg != "" {
			out.fault = -1 // the fault is not the one the model predicts
		}
	}
	if s.tm == tmWon {
		close(sr.gate)
	}
	if !s.errNil && s.tm != tmPre {
		<-end // the helper, an abandoned one included, ends (read always starts here)
	}
	out.read = ran.Load()
	if s.tm == tmWon || s.tm == tmBoth || s.tm == tmLost || s.tm == tmLive || s.tm == tmPre {
		cancel()
	}
	// event record for the branch counts
	branchCounts[s.tm][0] += int(sr.events[evEntryDone].Load())
	branchCounts[s.tm][1] += int(sr.events[evResLive].Load())
	branchCounts[s.tm][2] += int(sr.events[evResDone].Load())
	branchCounts[s.tm][3] += int(sr.events[evStopWon].Load())
	branchCounts[s.tm][4] += int(sr.events[evStopLost].Load())
	branchCounts[s.tm][5] += int(sr.events[evDeliver].Load())
	return out, f, ctxErrIs
}

// branchCounts[timing][event] counts the isolated-call branches reached (written
// by the sequential schedule runner only).
var branchCounts [tmCount][6]int

const modelSchedules = 20000

// TestGuardInspectForcedInterleavingsModel: 20,000 seeded scenarios, each
// compared with refInspect, each timing forced on purpose, with the branch counts
// of the isolated call asserted.
func TestGuardInspectForcedInterleavingsModel(t *testing.T) {
	snap := gosnap.Take()
	fn := isoTraceFn.Load()
	hook := scenarioHook
	isoTraceFn.Store(&hook)
	defer isoTraceFn.Store(fn)
	branchCounts = [tmCount][6]int{}

	var seen [tmCount][fkCount]int
	var nilErrs int
	for seed := uint64(1); seed <= modelSchedules; seed++ {
		r := rand.New(rand.NewPCG(seed, 0xa11))
		s := scenario{seed: seed, errNil: r.IntN(20) == 0, tm: timing(r.IntN(int(tmCount))), fault: fk(r.IntN(int(fkCount)))}
		want := refInspect(s)
		var got outcome
		var f *Fault
		var isCanceled bool
		faultcell.Within(t, s.String()+": Inspect did not return", func() { got, f, isCanceled = runScenario(s) })
		if s.errNil {
			nilErrs++
		} else {
			seen[s.tm][s.fault]++
		}
		if got != want {
			t.Errorf("%v: got %+v, want %+v (fault %v)", s, got, want, f)
			continue
		}
		if want.abandoned && !isCanceled {
			t.Errorf("%v: the Abandoned fault is not errors.Is context.Canceled", s)
		}
	}
	for tm := timing(0); tm < tmCount; tm++ {
		for k := fk(0); k < fkCount; k++ {
			if seen[tm][k] == 0 {
				t.Errorf("cell timing=%v fault=%v never reached", tm, k)
			}
		}
	}
	// The branches of the isolated call, by the timing that forces each. Totals of
	// the events over all scenarios of a timing (errNil scenarios record none).
	total := func(tm timing) (n int) {
		for k := fk(0); k < fkCount; k++ {
			n += seen[tm][k]
		}
		return n
	}
	bc := branchCounts
	if bc[tmPre][0] != total(tmPre) {
		t.Errorf("entry-done branch: %d, want %d", bc[tmPre][0], total(tmPre))
	}
	if bc[tmWon][3] != total(tmWon) || bc[tmWon][4] != 0 {
		t.Errorf("won: stop-won %d (want %d), stop-lost %d (want 0)", bc[tmWon][3], total(tmWon), bc[tmWon][4])
	}
	if bc[tmLost][4] != total(tmLost) || bc[tmLost][5] != total(tmLost) {
		t.Errorf("lost: stop-lost %d, deliver %d, want %d each", bc[tmLost][4], bc[tmLost][5], total(tmLost))
	}
	// both: the result and the ctx end are ready together; the select takes either
	if bc[tmBoth][2] != total(tmBoth) {
		t.Errorf("both: result-with-ctx-done %d, want %d", bc[tmBoth][2], total(tmBoth))
	}
	if bc[tmBoth][4] < 100 || bc[tmBoth][4] > total(tmBoth)-100 {
		t.Errorf("both: the select took the stop branch %d of %d times (want both branches many times)", bc[tmBoth][4], total(tmBoth))
	}
	if bc[tmLive][1] != total(tmLive) || bc[tmNil][1] != total(tmNil) {
		t.Errorf("live: result-with-live-ctx %d (want %d), nil ctx %d (want %d)", bc[tmLive][1], total(tmLive), bc[tmNil][1], total(tmNil))
	}
	if total(tmWon) < 1000 || total(tmBoth) < 1000 || total(tmLost) < 1000 {
		t.Errorf("too few forced scenarios: won=%d both=%d lost=%d", total(tmWon), total(tmBoth), total(tmLost))
	}
	t.Logf("schedules=%d nilErr=%d counts [entryDone resLive resDone stopWon stopLost deliver]: pre=%v won=%v both=%v lost=%v live=%v",
		modelSchedules, nilErrs, bc[tmPre], bc[tmWon], bc[tmBoth], bc[tmLost], bc[tmLive])
	snap.Settled(t)
}
