package guard

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

// Proof of Inspect (r121 contract I1 to I7, I9, I11): a model with seeded random
// schedules, a child-process test, blocking cells, nil / unbounded contexts, the
// allocation bound and the ErrorText / ErrorIs conveniences.

// method is the method of the caller's error that carries the fault.
type method int

const (
	mError method = iota + 1
	mIs
	mAs
	mUnwrap
	mCount
)

var methodNames = [...]string{"", "Error", "Is", "As", "Unwrap"}

func (m method) String() string { return methodNames[m] }

type asTarget struct{}

func (*asTarget) Error() string { return "as target" }

var errSentinel = errors.New("sentinel")

// probeErr is a caller error whose method m commits fault k. calls counts the
// calls of m (atomic: the inspections of one shared error run at once).
type probeErr struct {
	m     method
	k     fk
	calls atomic.Int32
}

func (e *probeErr) hit(m method) {
	if m == e.m {
		e.calls.Add(1)
		fire(e.k)
	}
}

func (e *probeErr) Error() string        { e.hit(mError); return "probe" }
func (e *probeErr) Is(target error) bool { e.hit(mIs); return target == errSentinel }
func (e *probeErr) As(target any) bool   { e.hit(mAs); return true }
func (e *probeErr) Unwrap() error        { e.hit(mUnwrap); return nil }
func (e *probeErr) readCode(err error) int { // what a site learns by calling method m
	switch e.m {
	case mError:
		if err.Error() == "probe" {
			return 11
		}
	case mIs:
		if errors.Is(err, errSentinel) {
			return 12
		}
	case mAs:
		var t *asTarget
		if errors.As(err, &t) {
			return 13
		}
	case mUnwrap:
		if errors.Unwrap(err) == nil {
			return 14
		}
	}
	return -1
}

const inspectWhat = "caller error"

type ctxTiming int

const (
	tNone   ctxTiming = iota // nil ctx
	tBg                      // context.Background()
	tBefore                  // ended before Inspect
	tDuring                  // ends while read runs (read waits for it)
	tAfter                   // ends after Inspect returned
	tCount
)

var timingNames = [...]string{"nil", "background", "before", "during", "after"}

func (c ctxTiming) String() string { return timingNames[c] }

// inspectCoverage counts (fault, method, timing) cells reached.
type inspectCoverage [fkCount][mCount][tCount]int

func (c *inspectCoverage) merge(d *inspectCoverage) {
	for i := range c {
		for j := range c[i] {
			for k := range c[i][j] {
				c[i][j][k] += d[i][j][k]
			}
		}
	}
}

// inspectOne runs ONE inspection of the shared error e under timing tm and
// checks the outcome against the model of the contract. It returns a failure
// text ("" when it holds) and how many times the method of e should have been
// called by this inspection (once the helper has ended).
func inspectOne(e *probeErr, tm ctxTiming) (string, int32) {
	ctx := noCtx
	var cancel context.CancelFunc = func() {}
	switch tm {
	case tBg:
		ctx = context.Background()
	case tBefore, tDuring, tAfter:
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
	}
	if tm == tBefore {
		cancel()
	}
	started := make(chan struct{})
	var ran atomic.Bool
	end := make(chan struct{})
	read := func(err error) int {
		defer close(end) // the helper's end, for the test's accounting only
		ran.Store(true)
		if tm == tDuring {
			close(started)
			<-ctx.Done() // the ctx ends while read is running; read then goes on
		}
		return e.readCode(err)
	}
	if tm == tDuring {
		go func() { <-started; cancel() }()
	}
	got, f := Inspect(ctx, inspectWhat, e, read)
	if tm == tAfter {
		cancel()
	}
	if tm != tBefore {
		defer func() { <-end }() // the helper, an abandoned one included, ended
	}
	var want int32 = 1
	switch tm {
	case tBefore:
		want = 0
		if ran.Load() {
			return "read ran with a context that had ended", want
		}
		fallthrough
	case tDuring:
		if f == nil || f.Kind != Abandoned || f.What != inspectWhat || !errors.Is(f, context.Canceled) {
			return fmt.Sprintf("want an Abandoned fault wrapping context.Canceled, got %v", f), want
		}
		if got != 0 {
			return fmt.Sprintf("an abandoned inspection returned the value %d", got), want
		}
		if s := f.Error(); strings.Contains(s, "probe") || s == "" {
			return "Abandoned fault text: " + s, want
		}
		return "", want
	}
	if e.k == fkNone {
		if f != nil || got != int(11+e.m-mError) {
			return fmt.Sprintf("got (%d, %v), want (%d, nil)", got, f, 11+e.m-mError), want
		}
		return "", want
	}
	if got != 0 {
		return fmt.Sprintf("a faulted inspection returned the value %d", got), want
	}
	if msg := matches(f, e.k, inspectWhat); msg != "" {
		return msg, want
	}
	return "", want
}

// inspectSchedule runs the schedule of seed: 1 to 4 concurrent inspections of
// one shared error, each with its own timing.
func inspectSchedule(seed uint64, cov *inspectCoverage) []string {
	r := rand.New(rand.NewPCG(seed, 0x1217))
	e := &probeErr{m: method(1 + r.IntN(int(mCount)-1)), k: fk(r.IntN(int(fkCount)))}
	n := 1 + r.IntN(4)
	tms := make([]ctxTiming, n)
	for i := range tms {
		tms[i] = ctxTiming(r.IntN(int(tCount)))
		cov[e.k][e.m][tms[i]]++
	}
	var bad []string
	var mu sync.Mutex
	var run sync.WaitGroup
	var wantCalls atomic.Int32
	for i := range tms {
		run.Add(1)
		go func() {
			defer run.Done()
			msg, calls := inspectOne(e, tms[i])
			wantCalls.Add(calls)
			if msg != "" {
				mu.Lock()
				bad = append(bad, fmt.Sprintf("seed %d inspection %d (%v, %v, %v): %s", seed, i, e.k, e.m, tms[i], msg))
				mu.Unlock()
			}
		}()
	}
	run.Wait() // every inspection returned and its helper, an abandoned one included, ended
	if got := e.calls.Load(); got != wantCalls.Load() {
		bad = append(bad, fmt.Sprintf("seed %d: %v of the error called %d times, want %d", seed, e.m, got, wantCalls.Load()))
	}
	return bad
}

const inspectScheduleCount = 20000

// TestGuardInspectScheduleModel (I1 to I5): 20,000 seeded schedules under -race
// over fault kind x method x ctx timing x concurrent inspections of one shared
// error. Every (fault, method, timing) cell must be reached.
func TestGuardInspectScheduleModel(t *testing.T) {
	snap := gosnap.Take()
	workers := runtime.GOMAXPROCS(0)
	var next atomic.Uint64
	var mu sync.Mutex
	var cov inspectCoverage
	var bad []string
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local inspectCoverage
			for {
				seed := next.Add(1)
				if seed > inspectScheduleCount {
					break
				}
				if b := inspectSchedule(seed, &local); len(b) > 0 {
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
	for i, b := range bad {
		if i == 20 {
			t.Errorf("... and %d more", len(bad)-i)
			break
		}
		t.Error(b)
	}
	for k := fk(0); k < fkCount; k++ {
		for m := mError; m < mCount; m++ {
			for tm := ctxTiming(0); tm < tCount; tm++ {
				if cov[k][m][tm] == 0 {
					t.Errorf("cell fault=%v method=%v ctx=%v never reached", k, m, tm)
				}
			}
		}
	}
	t.Logf("schedules=%d", inspectScheduleCount)
	snap.Settled(t)
}

// TestGuardInspectNilErrorDoesNotRead (I5).
func TestGuardInspectNilErrorDoesNotRead(t *testing.T) {
	for _, ctx := range []context.Context{noCtx, context.Background()} {
		called := false
		v, f := Inspect(ctx, "x", nil, func(error) int { called = true; return 7 })
		if called || v != 0 || f != nil {
			t.Errorf("ctx=%v: called=%v v=%d f=%v", ctx, called, v, f)
		}
	}
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if v, f := Inspect(done, "x", nil, func(error) int { return 7 }); v != 0 || f != nil {
		t.Errorf("nil error under an ended ctx: %d %v", v, f)
	}
	if got := ErrorText(noCtx, "x", nil, "fb"); got != "fb" {
		t.Errorf("ErrorText(nil) = %q", got)
	}
	if is, f := ErrorIs(noCtx, "x", nil, nil); is || f != nil {
		t.Errorf("ErrorIs(noCtx, nil) = %v %v", is, f)
	}
}

// TestGuardInspectUnboundedWaits (I4): a nil ctx and Background wait for read.
func TestGuardInspectUnboundedWaits(t *testing.T) {
	for _, ctx := range []context.Context{noCtx, context.Background()} {
		gate, entered := make(chan struct{}), make(chan struct{})
		res := make(chan int, 1)
		go func() {
			v, f := Inspect(ctx, "x", errBoom, func(error) int { close(entered); <-gate; return 5 })
			if f != nil {
				v = -1
			}
			res <- v
		}()
		<-entered
		select {
		case v := <-res:
			t.Fatalf("Inspect returned %d before read did", v)
		default:
		}
		close(gate)
		if v := <-res; v != 5 {
			t.Errorf("ctx=%v: got %d", ctx, v)
		}
	}
}

// TestGuardInspectBlockingIsReleasedByCtx (blocking cells): an Is that blocks
// for ever and an Unwrap that returns itself; the end of ctx releases the
// caller, and the helper is accounted for once it is unblocked.
func TestGuardInspectBlockingIsReleasedByCtx(t *testing.T) {
	t.Run("Is blocks", func(t *testing.T) {
		snap := gosnap.Take()
		release := make(chan struct{})
		e := &blockingIs{release: release, entered: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-e.entered; cancel() }()
		v, f := Inspect(ctx, "blocking Is", e, func(err error) bool { return errors.Is(err, errSentinel) })
		if v || f == nil || f.Kind != Abandoned || !errors.Is(f, context.Canceled) {
			t.Fatalf("got %v %v", v, f)
		}
		close(release) // the helper ends now
		snap.Settled(t)
	})
	t.Run("Unwrap returns itself", func(t *testing.T) {
		snap := gosnap.Take()
		e := &selfUnwrap{entered: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		go func() { <-e.entered; cancel() }()
		v, f := Inspect(ctx, "self Unwrap", e, func(err error) bool { return errors.Is(err, errSentinel) })
		if v || f == nil || f.Kind != Abandoned || !errors.Is(f, context.Canceled) {
			t.Fatalf("got %v %v", v, f)
		}
		e.stop.Store(true) // the walk ends: the helper ends
		snap.Settled(t)
	})
	t.Run("already ended ctx never starts the read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		ran := atomic.Bool{}
		_, f := Inspect(ctx, "x", errBoom, func(error) int { ran.Store(true); return 1 })
		if f == nil || f.Kind != Abandoned || ran.Load() {
			t.Fatalf("f=%v ran=%v", f, ran.Load())
		}
	})
	t.Run("cause", func(t *testing.T) {
		cause := errors.New("the cause")
		ctx, cancel := context.WithCancelCause(context.Background())
		cancel(cause)
		_, f := Inspect(ctx, "x", errBoom, func(error) int { return 1 })
		if f == nil || !errors.Is(f, cause) || errors.Unwrap(f) != cause {
			t.Fatalf("%v", f)
		}
	})
}

type blockingIs struct {
	release chan struct{}
	entered chan struct{}
	once    sync.Once
}

func (e *blockingIs) Error() string { return "blocking" }
func (e *blockingIs) Is(error) bool {
	e.once.Do(func() { close(e.entered) })
	<-e.release
	return false
}

type selfUnwrap struct {
	entered chan struct{}
	once    sync.Once
	stop    atomic.Bool
}

func (e *selfUnwrap) Error() string { return "self" }
func (e *selfUnwrap) Unwrap() error {
	e.once.Do(func() { close(e.entered) })
	if e.stop.Load() {
		return nil
	}
	runtime.Gosched()
	return e
}

// TestGuardInspectAbandonedResultIsNeverObserved (I3): the helper's result,
// written at the instant the caller leaves, is discarded; run under -race it
// also proves no unordered access to the result.
func TestGuardInspectAbandonedResultIsNeverObserved(t *testing.T) {
	snap := gosnap.Take()
	for i := 0; i < 2000; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		var end sync.WaitGroup
		end.Add(1)
		go func() { <-started; cancel() }()
		v, f := Inspect(ctx, "x", errBoom, func(error) [4]int {
			defer end.Done()
			close(started)
			<-ctx.Done()
			return [4]int{9, 9, 9, 9}
		})
		if f == nil || f.Kind != Abandoned || v != ([4]int{}) {
			t.Fatalf("round %d: %v %v", i, v, f)
		}
		end.Wait()
	}
	snap.Settled(t)
}

// TestGuardInspectAllocationBound (I7): each of the three costs at most the
// allocations of CallIsolated plus one: the cell. (Measured under -race, which
// adds none here: CallIsolated 4, Inspect 5, ErrorText 5, ErrorIs 5.)
func TestGuardInspectAllocationBound(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	read := func(error) int { return 1 }
	for _, c := range []struct {
		name string
		ctx  context.Context
	}{{"nil", noCtx}, {"background", context.Background()}, {"cancelable", ctx}} {
		iso := testing.AllocsPerRun(200, func() { _ = CallIsolated(c.ctx, "x", nop, nil) })
		for fn, run := range map[string]func(){
			"Inspect":   func() { _, _ = Inspect(c.ctx, "x", errBoom, read) },
			"ErrorText": func() { _ = ErrorText(c.ctx, "x", errBoom, "") },
			"ErrorIs":   func() { _, _ = ErrorIs(c.ctx, "x", errBoom, errSentinel) },
		} {
			n := testing.AllocsPerRun(200, run)
			t.Logf("%s %s: %v (CallIsolated %v)", c.name, fn, n, iso)
			if n > iso+1 {
				t.Errorf("%s %s allocates %v, CallIsolated %v (bound +1)", c.name, fn, n, iso)
			}
		}
	}
	if n := testing.AllocsPerRun(200, func() { _, _ = Inspect(noCtx, "x", nil, read) }); n != 0 {
		t.Errorf("Inspect of a nil error allocates %v", n)
	}
	if n := testing.AllocsPerRun(200, func() { _, _ = ErrorIs(noCtx, "x", nil, errSentinel) }); n != 0 {
		t.Errorf("ErrorIs of a nil error allocates %v", n)
	}
}

// TestGuardErrorText (I9): bounded text, the fallback on every fault.
func TestGuardErrorText(t *testing.T) {
	if got := ErrorText(noCtx, "x", errBoom, "fb"); got != "boom" {
		t.Errorf("got %q", got)
	}
	for k := fk(1); k < fkCount; k++ {
		e := &probeErr{m: mError, k: k}
		if got := ErrorText(noCtx, "x", e, "fb"); got != "fb" {
			t.Errorf("fault %v: got %q", k, got)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ErrorText(ctx, "x", errBoom, "fb"); got != "fb" {
		t.Errorf("ended ctx: got %q", got)
	}
	// the cut keeps a valid text: multi-byte characters straddle the limit
	for _, pad := range []string{"", "a", "ab", "abc"} {
		long := errors.New(pad + strings.Repeat("é€😀", MaxErrorText))
		got := ErrorText(noCtx, "x", long, "fb")
		// the marker "\n[Output truncated: N characters omitted.]" is inside the bound
		if len(got) > MaxErrorText || len(got) < MaxErrorText-64-utf8.UTFMax || !utf8.ValidString(got) ||
			!strings.HasSuffix(got, " characters omitted.]") {
			t.Errorf("pad %q: len=%d valid=%v", pad, len(got), utf8.ValidString(got))
		}
	}
	if got := ErrorText(noCtx, "x", errors.New(""), "fb"); got != "" {
		t.Errorf("an empty text is returned as is: %q", got)
	}
}

// TestGuardErrorIs (I9).
func TestGuardErrorIs(t *testing.T) {
	wrapped := fmt.Errorf("w: %w", errSentinel)
	if is, f := ErrorIs(noCtx, "x", wrapped, errSentinel); !is || f != nil {
		t.Errorf("wrapped: %v %v", is, f)
	}
	if is, f := ErrorIs(noCtx, "x", errBoom, errSentinel); is || f != nil {
		t.Errorf("unrelated: %v %v", is, f)
	}
	for k := fk(1); k < fkCount; k++ {
		e := &probeErr{m: mIs, k: k}
		is, f := ErrorIs(noCtx, "x", e, errSentinel)
		if is {
			t.Errorf("fault %v: is=true with a fault", k)
		}
		if msg := matches(f, k, "x"); msg != "" {
			t.Errorf("fault %v: %s", k, msg)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if is, f := ErrorIs(ctx, "x", errSentinel, errSentinel); is || f == nil || f.Kind != Abandoned {
		t.Errorf("ended ctx: %v %v", is, f)
	}
}

// TestGuardInspectNoFaultKillsTheProcess (child processes, faultcell): every
// fault kind in every method, and an abandoned helper that faults after the
// caller left, each in a process of its own with nothing above the guard.
func TestGuardInspectNoFaultKillsTheProcess(t *testing.T) {
	var cells []faultcell.Cell
	add := func(name string, run func(t *testing.T)) { cells = append(cells, faultcell.Cell{Name: name, Run: run}) }
	for k := fk(1); k < fkCount; k++ {
		for m := mError; m < mCount; m++ {
			e := &probeErr{m: m, k: k}
			add("inspect/"+k.String()+"/"+m.String(), func(t *testing.T) {
				v, f := Inspect(noCtx, "c", e, e.readCode)
				if v != 0 {
					t.Fatalf("value %d with a fault", v)
				}
				if msg := matches(f, k, "c"); msg != "" {
					t.Fatal(msg)
				}
			})
			add("abandoned/"+k.String()+"/"+m.String(), func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				started := make(chan struct{})
				fin := make(chan struct{})
				go func() { <-started; cancel() }()
				_, f := Inspect(ctx, "c", e, func(err error) int {
					defer close(fin)
					close(started)
					<-ctx.Done()
					return e.readCode(err) // the fault comes after the caller left
				})
				if f == nil || f.Kind != Abandoned {
					t.Fatalf("%v", f)
				}
				<-fin
			})
		}
	}
	for _, fc := range faultcell.Faults {
		add("faultcell/"+fc.Name, func(t *testing.T) {
			v, f := Inspect(noCtx, "c", errBoom, func(error) int { fc.Fire(); return 1 })
			if v != 0 || f == nil || (f.Kind != Panic && f.Kind != Goexit) {
				t.Fatalf("%d %v", v, f)
			}
		})
	}
	faultcell.RunAll(t, cells)
}

// TestGuardAbandonedIsCanceledWithCause (M1, I3): the fault of an ended context
// is errors.Is context.Canceled / DeadlineExceeded as ctx.Err() says, AND
// errors.Is the cause the context was ended with.
func TestGuardAbandonedIsCanceledWithCause(t *testing.T) {
	cause := errors.New("the turn was stopped by the user")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	_, f := Inspect(ctx, "x", errBoom, func(error) int { return 1 })
	if f == nil || f.Kind != Abandoned {
		t.Fatalf("want Abandoned, got %v", f)
	}
	if !errors.Is(f, context.Canceled) || !errors.Is(f, cause) || errors.Is(f, context.DeadlineExceeded) {
		t.Errorf("Canceled=%v cause=%v Deadline=%v", errors.Is(f, context.Canceled), errors.Is(f, cause), errors.Is(f, context.DeadlineExceeded))
	}
	tctx, tcancel := context.WithTimeoutCause(context.Background(), 0, cause)
	defer tcancel()
	<-tctx.Done()
	_, f = Inspect(tctx, "x", errBoom, func(error) int { return 1 })
	if !errors.Is(f, context.DeadlineExceeded) || !errors.Is(f, cause) || errors.Is(f, context.Canceled) {
		t.Errorf("deadline: Deadline=%v cause=%v Canceled=%v", errors.Is(f, context.DeadlineExceeded), errors.Is(f, cause), errors.Is(f, context.Canceled))
	}
	// the same through ErrorIs and CallIsolated (the Canceled fault)
	_, f = ErrorIs(ctx, "x", errBoom, errSentinel)
	if !errors.Is(f, context.Canceled) || !errors.Is(f, cause) {
		t.Errorf("ErrorIs fault: %v", f)
	}
	if f := CallIsolated(ctx, "x", nop, nil); f == nil || f.Kind != Canceled || !errors.Is(f, context.Canceled) || !errors.Is(f, cause) {
		t.Errorf("CallIsolated fault: %v", f)
	}
	// a fault that is not a context end is none of them
	if _, f := Inspect(noCtx, "x", errBoom, func(error) int { panic("x") }); errors.Is(f, context.Canceled) || errors.Is(f, errSentinel) {
		t.Errorf("a Panic fault is Is something it is not: %v", f)
	}
}

type loudCause struct{ called *atomic.Int32 }

func (c loudCause) Error() string { c.called.Add(1); return "loud" }

// TestGuardAbandonedFaultDoesNotCallTheCause (L9): the fault's Error, Unwrap and
// Is run no method of the context's cause (a cause can be caller code) beyond
// what errors.Is on the fault itself requires (comparing it, here: none).
func TestGuardAbandonedFaultDoesNotCallTheCause(t *testing.T) {
	var called atomic.Int32
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(loudCause{&called})
	_, f := Inspect(ctx, "x", errBoom, func(error) int { return 1 })
	_ = f.Error()
	_ = errors.Unwrap(f)
	_ = errors.Is(f, context.Canceled) // matched by the fault's own Is: the cause is not asked
	_ = errors.Is(f, errSentinel)      // walks to the cause: == only, loudCause has no Is method
	var ff *Fault
	if !errors.As(f, &ff) || ff != f {
		t.Error("errors.As does not find the fault")
	}
	if n := called.Load(); n != 0 {
		t.Errorf("a method of the cause was called %d times", n)
	}
}

// TestGuardErrorTextDoesNotPinTheCallersText (L5): the bounded result is a copy,
// valid UTF-8, cut at a character boundary.
func TestGuardErrorTextDoesNotPinTheCallersText(t *testing.T) {
	big := strings.Repeat("x", 64<<20)
	got := ErrorText(noCtx, "x", errors.New(big), "fb")
	if len(got) > MaxErrorText || len(got) < MaxErrorText-64 || !strings.HasSuffix(got, " characters omitted.]") {
		t.Fatalf("len %d", len(got))
	}
	if unsafe.StringData(got) == unsafe.StringData(big) {
		t.Errorf("the result shares the %d-byte backing array of the caller's text", len(big))
	}
	if got := ErrorText(noCtx, "x", errors.New("a\xffb\xc3"), "fb"); got != "a\uFFFDb\uFFFD" {
		t.Errorf("invalid UTF-8 is not made valid: %q", got)
	}
}

type pvErr struct {
	m method
	v any
}

func (e *pvErr) hit(m method) {
	if m == e.m {
		panic(e.v)
	}
}
func (e *pvErr) Error() string { e.hit(mError); return "pv" }
func (e *pvErr) Is(error) bool { e.hit(mIs); return false }
func (e *pvErr) As(any) bool   { e.hit(mAs); return false }
func (e *pvErr) Unwrap() error { e.hit(mUnwrap); return nil }

// TestGuardInspectPanicValueMatrix (L8): Goexit plus every value of
// panicvals.All() (8) x 4 methods of the caller's error, in child processes.
func TestGuardInspectPanicValueMatrix(t *testing.T) {
	var cells []faultcell.Cell
	read := func(err error) int {
		_ = err.Error()
		_ = errors.Is(err, errSentinel)
		var a *asTarget
		_ = errors.As(err, &a)
		_ = errors.Unwrap(err)
		return 7
	}
	for _, pv := range panicvals.All() {
		for m := mError; m < mCount; m++ {
			e := &pvErr{m: m, v: pv.V}
			cells = append(cells, faultcell.Cell{Name: "panic/" + pv.Name + "/" + m.String(), Run: func(t *testing.T) {
				v, f := Inspect(noCtx, "c", e, read)
				// the default GODEBUG: every panic value, a value whose text method
				// Goexits included, is a Panic fault (never a Goexit)
				if v != 0 || f == nil || f.Kind != Panic {
					t.Fatalf("got (%d, %v), want a Panic fault", v, f)
				}
				if len(f.Text) > 2<<20 {
					t.Fatalf("text %d bytes", len(f.Text))
				}
			}})
		}
	}
	for m := mError; m < mCount; m++ {
		e := &probeErr{m: m, k: fkGoexit}
		cells = append(cells, faultcell.Cell{Name: "goexit/" + m.String(), Run: func(t *testing.T) {
			v, f := Inspect(noCtx, "c", e, read)
			if v != 0 || f == nil || f.Kind != Goexit {
				t.Fatalf("got (%d, %v)", v, f)
			}
		}})
	}
	faultcell.RunAll(t, cells)
}

// TestGuardPanicNilUnderGODEBUG (L11): with GODEBUG=panicnil=1, recover() returns
// nil for panic(nil); the fault is still a Panic (and a Goexit still a Goexit),
// for every form. The children run with the setting.
func TestGuardPanicNilUnderGODEBUG(t *testing.T) {
	if os.Getenv(faultcell.Env) == "" {
		t.Setenv("GODEBUG", "panicnil=1") // the children inherit it
	}
	cells := []faultcell.Cell{
		{Name: "probe", Run: func(t *testing.T) {
			if !panicNilRecovers() {
				t.Fatal("GODEBUG=panicnil=1 is not in effect in the child")
			}
		}},
		{Name: "inspect", Run: func(t *testing.T) {
			if v, f := Inspect(noCtx, "x", errBoom, func(error) int { panic(nil) }); v != 0 || f == nil || f.Kind != Panic {
				t.Fatalf("panic(nil): (%d, %v)", v, f)
			}
			if v, f := Inspect(noCtx, "x", errBoom, func(error) int { runtime.Goexit(); return 1 }); v != 0 || f == nil || f.Kind != Goexit {
				t.Fatalf("Goexit: (%d, %v)", v, f)
			}
		}},
		{Name: "call-isolated", Run: func(t *testing.T) {
			if f := CallIsolated(noCtx, "x", func() { panic(nil) }, nil); f == nil || f.Kind != Panic {
				t.Fatalf("%v", f)
			}
			if f := CallIsolated(noCtx, "x", func() { runtime.Goexit() }, nil); f == nil || f.Kind != Goexit {
				t.Fatalf("%v", f)
			}
		}},
		{Name: "go-and-call", Run: func(t *testing.T) {
			got := make(chan *Fault, 1)
			Go("x", func() { panic(nil) }, func(f *Fault) { got <- f })
			if f := <-got; f == nil || f.Kind != Panic {
				t.Fatalf("Go: %v", f)
			}
			Go("x", func() { runtime.Goexit() }, func(f *Fault) { got <- f })
			if f := <-got; f == nil || f.Kind != Goexit {
				t.Fatalf("Go Goexit: %v", f)
			}
			if f := Call("x", func() { panic(nil) }); f == nil || f.Kind != Panic {
				t.Fatalf("Call: %v", f)
			}
		}},
		{Name: "worker", Run: func(t *testing.T) {
			w := NewWorker("w", nil)
			defer w.Close()
			if f := w.Do(func() { panic(nil) }); f == nil || f.Kind != Panic {
				t.Fatalf("Do: %v", f)
			}
			// the panic was recovered: the worker goroutine goes on, ONE of it
			if f := w.Do(func() {}); f != nil {
				t.Fatalf("next Do: %v", f)
			}
			if f := w.Do(func() { runtime.Goexit() }); f == nil || f.Kind != Goexit {
				t.Fatalf("Do Goexit: %v", f)
			}
			if f := w.Do(func() {}); f != nil {
				t.Fatalf("Do after Goexit: %v", f)
			}
		}},
	}
	faultcell.RunAll(t, cells)
}
