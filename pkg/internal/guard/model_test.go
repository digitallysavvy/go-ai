package guard

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// The reference model of the contract (C1 to C9) and a seeded random schedule
// test against the real package.
//
// A schedule is 1 to 4 actors running at once, each running 1 to 3 ops in
// program order. An op is one guarded run: a form (Go, Call hosted by a Go,
// CallIsolated, Worker.Do on the ONE Worker the actors share), a fault kind in
// the guarded function, a fault in done (Go) or in report (Worker), a re-entry
// kind (a nested guarded call of every form, a nested Do on the Worker's own
// goroutine, Close from inside) and a context timing (CallIsolated: none,
// done before, ended while fn runs, ended after). The model predicts, for one
// op, the fault every observer must see and how many reports it makes; the
// schedule checks the real outcome of every op against it, and the shared
// state (the Worker's reports as a multiset, no overlap, per-actor order,
// every worker op ran once, every done once) after all actors ended.

type form int

const (
	fmGo form = iota
	fmCall
	fmIso
	fmWorker
	fmCount
)

var formNames = [...]string{"go", "call", "iso", "worker"}

type reentry int

const (
	reNone reentry = iota
	reCall
	reIso
	reGo
	reDo
	reClose
	reCount
)

var reNames = [...]string{"none", "call", "iso", "go", "do", "close"}

type ctxT int

const (
	ctxNone ctxT = iota
	ctxPre
	ctxDuring
	ctxAfter
	ctxCount
)

var ctxNames = [...]string{"none", "pre", "during", "after"}

type op struct {
	form   form
	fault  fk // in the guarded function
	done   fk // in done (Go) after it recorded the fault
	report fk // in the Worker's report (the Worker op; report sees every fault of that op)
	re     reentry
	nested fk // fault of the nested call
	ctx    ctxT
	stop   bool // Worker: stop by a channel (DoUntil) instead of a context
	after  bool // Worker: an earlier op of the actor closed the Worker (a model input set by the schedule)
}

func (o op) String() string {
	return fmt.Sprintf("{%s fault=%v done=%v report=%v re=%s nested=%v ctx=%s stop=%v}", formNames[o.form], o.fault, o.done, o.report, reNames[o.re], o.nested, ctxNames[o.ctx], o.stop)
}

// ---- the reference model ----------------------------------------------

type expect struct {
	eff      fk // the fault the guarded function ends with
	canceled bool
	ran      bool // fn runs (now or late)
	reports  []string
}

// repText is the text the contract gives for a fault of kind k.
func repText(k fk) string {
	switch k {
	case fkGoexit, fkPanicThenDeferGoexit, fkPanicDeferGoexitPanics:
		return "goexit:"
	case fkGoexitThenDeferPanic:
		return "panic:deferred"
	case fkGoexitDeferPanicTwice:
		return "panic:deferred twice"
	case fkPanicErr:
		return "panic:boom"
	case fkPanicString:
		return "panic:a string"
	case fkPanicNil:
		var r any
		func() { defer func() { r = recover() }(); panic(nil) }()
		return "panic:" + cycleguard.PanicText(r)
	case fkPanicErrorPanics:
		return "panic:" + cycleguard.PanicText(errorPanics{})
	}
	return "panic:[panic value could not be printed]"
}

func model(o op) expect {
	e := expect{eff: o.fault, ran: true}
	// A nested Call or inline Do that ends the goroutine ends the enclosing
	// run with a Goexit, whatever the run was going to do (the contract's
	// Call / Worker rule).
	if (o.re == reCall || o.re == reDo) && o.nested.goexits() {
		e.eff = fkGoexit
	}
	if o.form == fmWorker && o.after { // a closed Worker does not run fn
		e.canceled, e.ran = true, false
	} else if o.form == fmIso || o.form == fmWorker {
		switch o.ctx {
		case ctxPre:
			e.canceled, e.ran = true, false
		case ctxDuring:
			e.canceled = true
		}
	}
	if o.form == fmWorker && e.ran {
		if o.re == reDo && o.nested != fkNone {
			e.reports = append(e.reports, repText(o.nested))
		}
		if e.eff != fkNone {
			e.reports = append(e.reports, repText(e.eff))
		}
	}
	return e
}

// ---- the world one schedule runs in -----------------------------------

type world struct {
	seed uint64
	wk   *Worker

	curReport fk // the report behaviour of the worker op in flight (guarded by exclusivity)
	running   atomic.Int32
	execLog   []int // worker ops in order of entry: actor<<8 | idx (guarded by exclusivity)

	mu      sync.Mutex
	reports []string
	bad     []string
}

func (w *world) fail(format string, args ...any) {
	w.mu.Lock()
	w.bad = append(w.bad, fmt.Sprintf(format, args...))
	w.mu.Unlock()
}

func newWorld(seed uint64) *world {
	w := &world{seed: seed}
	w.wk = NewWorker("w", func(f *Fault) {
		w.mu.Lock()
		w.reports = append(w.reports, f.Kind.String()+":"+f.Text)
		w.mu.Unlock()
		fire(w.curReport)
	})
	return w
}

func (w *world) check(f *Fault, k fk, what, where string) {
	if msg := matches(f, k, what); msg != "" {
		w.fail("%s: %s", where, msg)
	}
}

// body is the guarded function of op o (actor a, index i).
func (w *world) body(o op, tag string) func() {
	return func() {
		switch o.re {
		case reCall:
			w.check(Call("n-call", func() { fire(o.nested) }), o.nested, "n-call", tag+" nested Call")
		case reIso:
			w.check(CallIsolated(context.Background(), "n-iso", func() { fire(o.nested) }, nil), o.nested, "n-iso", tag+" nested CallIsolated")
		case reGo:
			got := make(chan *Fault, 2)
			Go("n-go", func() { fire(o.nested) }, func(f *Fault) { got <- f })
			w.check(<-got, o.nested, "n-go", tag+" nested Go")
		case reDo:
			saved := w.curReport
			w.curReport = fkNone
			defer func() { w.curReport = saved }()
			f := w.wk.Do(func() { fire(o.nested) })
			if f != nil {
				w.check(f, o.nested, "w", tag+" nested Do")
			} else if o.nested != fkNone {
				w.fail("%s nested Do returned no fault for %v", tag, o.nested)
			}
		case reClose:
			w.wk.Close()
		}
		fire(o.fault)
	}
}

// run executes op o and checks the outcome against the model.
func (w *world) run(actor, idx int, o op, cov *coverage) {
	tag := fmt.Sprintf("seed %d actor %d op %d %v", w.seed, actor, idx, o)
	e := model(o)
	cov.add(o)
	switch o.form {
	case fmGo:
		var calls, inside atomic.Int32
		got := make(chan *Fault, 1)
		ran := false
		Go("go", func() { ran = true; w.body(o, tag)() }, func(f *Fault) {
			if inside.Add(1) != 1 || calls.Add(1) != 1 {
				w.fail("%s: done ran twice", tag)
			}
			got <- f
			inside.Add(-1)
			fire(o.done)
		})
		f := <-got
		w.check(f, e.eff, "go", tag)
		if !ran {
			w.fail("%s: body did not run", tag)
		}
	case fmCall:
		// Call runs on a goroutine that Go started: a Goexit ends it and the
		// host's done reports it.
		var inner *Fault
		reached := false
		got := make(chan *Fault, 1)
		Go("host", func() {
			inner = Call("call", w.body(o, tag))
			reached = true
		}, func(f *Fault) { got <- f })
		hf := <-got
		if e.eff.goexits() {
			if reached || inner != nil {
				w.fail("%s: Call survived a Goexit", tag)
			}
			w.check(hf, fkGoexit, "host", tag+" host")
		} else {
			if !reached {
				w.fail("%s: Call did not return", tag)
			}
			w.check(inner, e.eff, "call", tag)
			w.check(hf, fkNone, "host", tag+" host")
		}
	case fmIso:
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started, gate, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		var did atomic.Bool
		fn := w.body(o, tag)
		lateCh := make(chan *Fault, 4)
		late := func(f *Fault) { lateCh <- f; fire(o.done) }
		var f *Fault
		switch o.ctx {
		case ctxPre:
			cancel()
			f = CallIsolated(ctx, "iso", func() { did.Store(true); fn() }, late)
			close(finished)
		case ctxDuring:
			go func() { <-started; cancel() }()
			f = CallIsolated(ctx, "iso", func() {
				defer close(finished)
				close(started)
				<-gate
				did.Store(true)
				fn()
			}, late)
			close(gate)
		default:
			f = CallIsolated(ctx, "iso", func() { did.Store(true); fn() }, late)
			close(finished)
			if o.ctx == ctxAfter {
				cancel()
			}
		}
		<-finished
		if o.ctx == ctxDuring && e.eff != fkNone { // the late fault of an abandoned call goes to late, once
			w.check(<-lateCh, e.eff, "iso", tag+" late")
		}
		if len(lateCh) != 0 {
			w.fail("%s: late called when it must not be, or twice", tag)
		}
		if e.canceled {
			if f == nil || f.Kind != Canceled || !errors.Is(f, context.Canceled) || f.What != "iso" {
				w.fail("%s: want a Canceled fault, got %v", tag, f)
			}
		} else {
			w.check(f, e.eff, "iso", tag)
		}
		if did.Load() != e.ran {
			w.fail("%s: fn ran=%v want %v", tag, did.Load(), e.ran)
		}
	case fmWorker:
		fn := w.body(o, tag)
		ctx, cancelCtx := context.WithCancel(context.Background())
		defer cancelCtx()
		stopCh := make(chan struct{})
		var stopOnce sync.Once
		cancel := cancelCtx
		call := func(fn func()) *Fault { return w.wk.DoCtx(ctx, fn) }
		wantErr := context.Canceled
		if o.after {
			wantErr = ErrStopped
		}
		if o.stop {
			cancel = func() { stopOnce.Do(func() { close(stopCh) }) }
			call = func(fn func()) *Fault { return w.wk.DoUntil(noCtx, stopCh, fn) }
			wantErr = ErrStopped
		}
		started, gate, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
		entered := func() {
			if w.running.Add(1) != 1 {
				w.fail("%s: two worker calls overlapped", tag)
			}
			w.curReport = o.report
			w.execLog = append(w.execLog, actor<<8|idx)
		}
		var f *Fault
		switch {
		case o.after:
			f = call(func() { w.fail("%s: fn ran on a closed Worker", tag) })
		}
		switch o.ctx {
		case ctxNone:
			if o.after {
				break
			}
			f = w.wk.Do(func() { defer w.running.Add(-1); entered(); fn() })
		case ctxPre:
			cancel()
			f = call(func() { w.fail("%s: fn ran with a done ctx", tag) })
		case ctxDuring:
			go func() { <-started; cancel() }()
			f = call(func() {
				defer close(finished)
				defer w.running.Add(-1)
				entered()
				close(started)
				<-gate
				fn()
			})
			close(gate)
			<-finished
		case ctxAfter:
			f = call(func() { defer w.running.Add(-1); entered(); fn() })
			cancel()
		}
		if e.canceled {
			if f == nil || f.Kind != Canceled || !errors.Is(f, wantErr) || f.What != "w" {
				w.fail("%s: want a Canceled fault (%v), got %v", tag, wantErr, f)
			}
		} else {
			w.check(f, e.eff, "w", tag)
		}
	}
}

// ---- generator --------------------------------------------------------

func pick[T any](r *rand.Rand, xs ...T) T { return xs[r.IntN(len(xs))] }

func genOp(r *rand.Rand) op {
	o := op{form: form(r.IntN(int(fmCount)))}
	o.fault = fk(r.IntN(int(fkCount)))
	if r.IntN(3) == 0 {
		o.fault = fkNone
	}
	switch o.form {
	case fmGo:
		o.done = pick(r, fkNone, fkNone, fkPanicErr, fkPanicNil, fkPanicErrorPanics, fkGoexit, fkGoexitThenDeferPanic, fkPanicThenDeferGoexit, fkGoexitDeferPanicTwice, fkPanicDeferGoexitPanics)
	case fmWorker:
		o.report = pick(r, fkNone, fkNone, fkPanicErr, fkPanicNil, fkGoexit, fkGoexitThenDeferPanic, fkPanicThenDeferGoexit, fkGoexitDeferPanicTwice, fkPanicDeferGoexitPanics)
		o.ctx = ctxT(r.IntN(int(ctxCount)))
		o.stop = r.IntN(2) == 0
	case fmIso:
		o.ctx = ctxT(r.IntN(int(ctxCount)))
		o.done = pick(r, fkNone, fkNone, fkPanicErr, fkPanicNil, fkGoexit, fkGoexitThenDeferPanic, fkPanicThenDeferGoexit) // the fault of the late callback
	}
	if r.IntN(2) == 0 {
		o.re = reentry(1 + r.IntN(int(reCount)-1))
		if (o.re == reDo || o.re == reClose) && o.form != fmWorker {
			o.re = reCall + reentry(r.IntN(3))
		}
		if o.re == reClose && r.IntN(3) != 0 { // Close is rare: it changes the Worker for everybody
			o.re = reNone
		}
		o.nested = fk(r.IntN(int(fkCount)))
		if o.re == reDo && o.nested.goexits() && o.report.goexits() {
			o.nested = fkPanicErr // see the notes in the model: a Goexit in report inside a nested call is not modelled
		}
		if o.ctx == ctxPre {
			o.re = reNone
		}
	}
	return o
}

type coverage struct {
	forms  [fmCount][fkCount]int
	res    [reCount]int
	ctxs   [ctxCount]int
	dones  [fkCount]int
	repts  [fkCount]int
	nested [fkCount]int
	lates  int // abandoned CallIsolated whose fn then faulted (late is called)
	afters int // Worker ops after a Close
}

func (c *coverage) add(o op) {
	c.forms[o.form][o.fault]++
	c.res[o.re]++
	c.ctxs[o.ctx]++
	if o.form == fmGo {
		c.dones[o.done]++
	}
	if o.form == fmWorker {
		c.repts[o.report]++
	}
	if o.re != reNone {
		c.nested[o.nested]++
	}
	if o.form == fmIso && o.ctx == ctxDuring && model(o).eff != fkNone {
		c.lates++
	}
	if o.after {
		c.afters++
	}
}

func (c *coverage) merge(d *coverage) {
	c.lates += d.lates
	c.afters += d.afters
	for i := range c.forms {
		for j := range c.forms[i] {
			c.forms[i][j] += d.forms[i][j]
		}
	}
	for i := range c.res {
		c.res[i] += d.res[i]
	}
	for i := range c.ctxs {
		c.ctxs[i] += d.ctxs[i]
	}
	for i := range c.dones {
		c.dones[i] += d.dones[i]
		c.repts[i] += d.repts[i]
		c.nested[i] += d.nested[i]
	}
}

// schedule runs the schedule of one seed; it returns the problems found.
func schedule(seed uint64, cov *coverage) []string {
	r := rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15))
	w := newWorld(seed)
	actors := 1 + r.IntN(4)
	progs := make([][]op, actors)
	for a := range progs {
		n := 1 + r.IntN(3)
		for i := 0; i < n; i++ {
			progs[a] = append(progs[a], genOp(r))
		}
	}
	// A Close changes the Worker for everybody, and what a concurrent actor's op
	// meets (a run or a stopped fault) would depend on timing: a schedule with a
	// Close keeps one actor, so the ops after the Close are a fact of program
	// order.
	for _, p := range progs {
		for _, o := range p {
			if o.re == reClose {
				progs = progs[:1]
			}
		}
	}
	actors = len(progs)
	var wantReports []string
	wantWorkerOps := map[int]bool{}
	for a := range progs {
		closed := false
		for i := range progs[a] {
			o := &progs[a][i]
			if closed && o.form == fmWorker {
				o.after, o.ctx = true, ctxNone
			}
			if o.re == reClose && o.form == fmWorker {
				closed = true
			}
			if o.form == fmWorker && model(*o).ran {
				wantReports = append(wantReports, model(*o).reports...)
				wantWorkerOps[a<<8|i] = true
			}
		}
	}
	var wg sync.WaitGroup
	covs := make([]coverage, actors)
	for a := range progs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i, o := range progs[a] {
				w.run(a, i, o, &covs[a])
			}
		}()
	}
	wg.Wait()
	_ = w.wk.CloseWait(context.TODO()) // the barrier: an abandoned call has finished and reported when CloseWait returns
	for a := range covs {
		cov.merge(&covs[a])
	}
	// shared state
	w.mu.Lock()
	defer w.mu.Unlock()
	got := append([]string(nil), w.reports...)
	sort.Strings(got)
	sort.Strings(wantReports)
	if strings.Join(got, "|") != strings.Join(wantReports, "|") {
		w.bad = append(w.bad, fmt.Sprintf("seed %d: reports %q, want %q", seed, got, wantReports))
	}
	if len(w.execLog) != len(wantWorkerOps) {
		w.bad = append(w.bad, fmt.Sprintf("seed %d: %d worker ops ran, want %d (log %v)", seed, len(w.execLog), len(wantWorkerOps), w.execLog))
	}
	last := map[int]int{}
	for _, e := range w.execLog {
		a, i := e>>8, e&0xff
		if !wantWorkerOps[e] {
			w.bad = append(w.bad, fmt.Sprintf("seed %d: unexpected worker op %d.%d", seed, a, i))
		}
		if prev, ok := last[a]; ok && i <= prev {
			w.bad = append(w.bad, fmt.Sprintf("seed %d: actor %d ops out of order: %v", seed, a, w.execLog))
		}
		last[a] = i
	}
	return w.bad
}

const (
	scheduleCount = 20000
	firstSeed     = 1
)

// TestGuardScheduleModel: 20,000 seeded schedules (seeds 1..20000) of the
// contract against the reference model.
func TestGuardScheduleModel(t *testing.T) {
	snap := gosnap.Take()
	var next atomic.Uint64
	next.Store(firstSeed)
	var mu sync.Mutex
	var cov coverage
	var bad []string
	var wg sync.WaitGroup
	for p := 0; p < runtime.GOMAXPROCS(0); p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local coverage
			for {
				seed := next.Add(1) - 1
				if seed >= firstSeed+scheduleCount {
					break
				}
				if b := schedule(seed, &local); len(b) > 0 {
					mu.Lock()
					bad = append(bad, b...)
					mu.Unlock()
				}
			}
			mu.Lock()
			cov.merge(&local)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(bad) > 0 {
		sort.Strings(bad)
		if len(bad) > 12 {
			bad = bad[:12]
		}
		t.Fatalf("%d problems, first:\n%s", len(bad), strings.Join(bad, "\n"))
	}
	// the generator must reach the whole cross product
	for f := form(0); f < fmCount; f++ {
		for k := fk(0); k < fkCount; k++ {
			if cov.forms[f][k] == 0 {
				t.Errorf("never generated: form %s fault %v", formNames[f], k)
			}
		}
	}
	for i := range cov.res {
		if cov.res[i] == 0 {
			t.Errorf("never generated: re-entry %s", reNames[i])
		}
	}
	if cov.lates == 0 || cov.afters == 0 {
		t.Errorf("never generated: late=%d ops after a Close=%d", cov.lates, cov.afters)
	}
	for i := range cov.ctxs {
		if cov.ctxs[i] == 0 {
			t.Errorf("never generated: ctx %s", ctxNames[i])
		}
	}
	for k := fk(0); k < fkCount; k++ {
		if k == fkNone {
			continue
		}
		if cov.dones[k] == 0 && k != fkPanicString && k != fkPanicStringGoexit {
			t.Errorf("never generated: done fault %v", k)
		}
		if cov.nested[k] == 0 {
			t.Errorf("never generated: nested fault %v", k)
		}
	}
	t.Logf("schedules=%d seeds=%d..%d forms/faults=%v reentry=%v ctx=%v done=%v report=%v lateCalls=%d afterClose=%d", scheduleCount, firstSeed, firstSeed+scheduleCount-1, cov.forms, cov.res, cov.ctxs, cov.dones, cov.repts, cov.lates, cov.afters)
	snap.Settled(t)
}
